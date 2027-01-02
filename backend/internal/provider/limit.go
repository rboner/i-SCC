package provider

import (
	"slices"
	"sync"
	"time"
)

// window holds the moments at which requests that were accepted arrived, for
// one channel, and keeps them to the provider's limit: so many in any second,
// wherever that second starts. A second that starts at each full second would
// let twice the limit through around the turn of a second.
//
// Requests are answered at the same time, so they can get here in another
// order than they arrived. A request is therefore put between the moments that
// are kept, and those on both sides of it are looked at: with it, no limit and
// one neighbouring moments may lie within a second. A request that is late is
// not refused for being late.
//
// That only holds while the moments around a request are still kept, for two
// seconds. A request that gets here more than a second behind a later one,
// because its body came slowly or the database made it wait, can no longer be
// checked and is refused.
type window struct {
	mu     sync.Mutex
	limit  int
	times  []time.Time // in their order
	newest time.Time
}

// take asks for room for a request that arrived at the given moment. With
// room, the moment is kept and ok is true. Without, wait says how long it is
// until a request that arrives then finds room.
func (w *window) take(arrived time.Time) (ok bool, wait time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.limit < 1 {
		return false, MaxRetryAfter // there never is any
	}
	if arrived.Before(w.newest.Add(-time.Second)) {
		return false, time.Second
	}
	if arrived.After(w.newest) {
		w.newest = arrived
	}
	forget := w.newest.Add(-2 * time.Second)
	w.times = slices.DeleteFunc(w.times, func(moment time.Time) bool { return !moment.After(forget) })

	at, _ := slices.BinarySearchFunc(w.times, arrived, time.Time.Compare)
	times := slices.Insert(slices.Clone(w.times), at, arrived)
	for i := max(0, at-w.limit); i <= at && i+w.limit < len(times); i++ {
		// A moment that is a full second away no longer counts.
		if times[i+w.limit].Sub(times[i]) < time.Second {
			return false, w.times[len(w.times)-w.limit].Add(time.Second).Sub(arrived)
		}
	}
	w.times = times
	return true, 0
}

// giveBack frees the room of a request that was not accepted after all:
// another request with its key was accepted first, or the database failed.
func (w *window) giveBack(arrived time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, moment := range w.times {
		if moment.Equal(arrived) {
			w.times = append(w.times[:i], w.times[i+1:]...)
			return
		}
	}
}
