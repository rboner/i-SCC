package worker

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"
)

// still is a clock that a test moves, and a sleep that only notes how long
// it was asked to wait.
type still struct {
	mu    sync.Mutex
	t     time.Time
	slept []time.Duration
}

func (s *still) now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.t
}

func (s *still) add(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.t = s.t.Add(d)
}

func (s *still) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slept = append(s.slept, d)
	return ctx.Err()
}

func stillLimiter(t *testing.T, perSecond float64, hold time.Duration) (*limiter, *still) {
	t.Helper()
	l, err := newLimiter(perSecond, hold)
	if err != nil {
		t.Fatal(err)
	}
	clock := &still{t: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}
	l.now, l.sleep = clock.now, clock.sleep
	return l, clock
}

func equal(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Callers that come together go one interval apart.
func TestOneCallerPerInterval(t *testing.T) {
	l, clock := stillLimiter(t, 20, 0)
	for range 4 {
		if err := l.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	want := []time.Duration{0, 50 * time.Millisecond, 100 * time.Millisecond, 150 * time.Millisecond}
	if !equal(clock.slept, want) {
		t.Errorf("four callers at one moment waited %v, want %v", clock.slept, want)
	}
}

// Nothing is saved up. After ten quiet seconds two callers do not go
// together: the second waits a whole interval.
func TestAQuietTimeSavesNothingUp(t *testing.T) {
	l, clock := stillLimiter(t, 20, 0)
	_ = l.wait(context.Background())
	clock.add(10 * time.Second)
	_ = l.wait(context.Background())
	_ = l.wait(context.Background())
	want := []time.Duration{0, 0, 50 * time.Millisecond}
	if !equal(clock.slept, want) {
		t.Errorf("the waits are %v, want %v", clock.slept, want)
	}
}

// A caller that comes a little after the last one waits for the rest of the
// interval, not for a whole one.
func TestTheRestOfAnInterval(t *testing.T) {
	l, clock := stillLimiter(t, 20, 0)
	_ = l.wait(context.Background())
	clock.add(30 * time.Millisecond)
	_ = l.wait(context.Background())
	want := []time.Duration{0, 20 * time.Millisecond}
	if !equal(clock.slept, want) {
		t.Errorf("the waits are %v, want %v", clock.slept, want)
	}
}

// The first caller of all waits for the hold, and the others behind it: a
// consumer that has just taken a queue over makes no call in its first
// second. Later the hold is over for good.
func TestTheFirstCallerIsHeld(t *testing.T) {
	l, clock := stillLimiter(t, 20, time.Second)
	_ = l.wait(context.Background())
	_ = l.wait(context.Background())
	clock.add(time.Minute)
	_ = l.wait(context.Background())
	want := []time.Duration{time.Second, 1050 * time.Millisecond, 0}
	if !equal(clock.slept, want) {
		t.Errorf("the waits are %v, want %v", clock.slept, want)
	}
}

// A caller that gives up does not hand its turn on: the limit holds also when
// callers come and go.
func TestACallerThatGivesUp(t *testing.T) {
	l, clock := stillLimiter(t, 20, 0)
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	_ = l.wait(context.Background())
	if err := l.wait(gone); err == nil {
		t.Error("a caller whose context is over was let through")
	}
	_ = l.wait(context.Background())
	want := []time.Duration{0, 50 * time.Millisecond, 100 * time.Millisecond}
	if !equal(clock.slept, want) {
		t.Errorf("the waits are %v, want %v", clock.slept, want)
	}
}

func TestALimiterNeedsARate(t *testing.T) {
	for _, rate := range []float64{0, -1, 1e-10, 1e10} {
		if _, err := newLimiter(rate, 0); err == nil {
			t.Errorf("a limiter for %v calls a second was made", rate)
		}
	}
	if _, err := newLimiter(20, -time.Second); err == nil {
		t.Error("a limiter with a hold of less than nothing was made")
	}
}

// The measurement, with the real clock and twenty callers at once, as a
// consumer has them: in no window of a second are there more calls than the
// rate allows, and the limiter is not much slower than its rate either.
func TestTheRateWithARealClock(t *testing.T) {
	const perSecond, callers, calls = 200, 20, 300
	l, err := newLimiter(perSecond, 0)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var passed []time.Time
	var wg sync.WaitGroup
	started := time.Now()
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				done := len(passed) >= calls
				mu.Unlock()
				if done {
					return
				}
				if err := l.wait(context.Background()); err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				passed = append(passed, time.Now())
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	took := time.Since(started)
	sort.Slice(passed, func(i, j int) bool { return passed[i].Before(passed[j]) })

	// The most calls in any second that starts at a call. A turn is never
	// early, but a caller can be late after its turn, and when one is later
	// than those behind it, they come closer together than their turns were.
	// On a busy machine a second has held two more than the rate. So the
	// limit is not exact to the call, and a worker keeps its rate well under
	// what the provider takes. A tenth is what this test allows.
	most := 0
	for i := range passed {
		n := 0
		for j := i; j < len(passed) && passed[j].Sub(passed[i]) < time.Second; j++ {
			n++
		}
		if n > most {
			most = n
		}
	}
	if most > perSecond+perSecond/10 {
		t.Errorf("%d calls in one second with a limit of %d", most, perSecond)
	}
	// The callers stop a little after the number that was asked for.
	shortest := time.Duration(len(passed)-1) * time.Second / perSecond
	if took < shortest {
		t.Errorf("%d calls took %v, less than the %v the limit allows", len(passed), took, shortest)
	}
	if took > 2*shortest {
		t.Errorf("%d calls took %v, more than twice the %v of the limit", len(passed), took, shortest)
	}
	t.Logf("%d calls through a limit of %d a second took %v; the most in one second was %d", len(passed), perSecond, took, most)
}
