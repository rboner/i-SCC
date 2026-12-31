package provider

import (
	"sync"
	"time"
)

// window holds the moments at which requests that were accepted arrived, for
// one channel, and keeps them to the provider's limit: so many in any second,
// wherever that second starts. A second that starts at each full second would
// let twice the limit through around the turn of a second.
//
// Requests are answered at the same time, so they can get here in another
// order than they arrived. A request is therefore compared with the moments
// on both sides of its own, and a moment is kept for two seconds. If every
// accepted request had fewer than the limit within a second of it when it
// was taken, no second holds more than the limit: of the requests in any one
// second, the one that was taken last saw all the others.
//
// That only holds while the moments around a request are still kept. A
// request that gets here more than a second behind a later one, because its
// body came slowly or the database made it wait, can no longer be checked
// and is refused.
type window struct {
	mu     sync.Mutex
	limit  int
	times  []time.Time
	newest time.Time
}

// take asks for room for a request that arrived at the given moment. With
// room, the moment is kept and ok is true. Without, wait says how long it is
// until the oldest of the moments that stand in the way is a second old.
func (w *window) take(arrived time.Time) (ok bool, wait time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if arrived.Before(w.newest.Add(-time.Second)) {
		return false, time.Second
	}
	if arrived.After(w.newest) {
		w.newest = arrived
	}
	forget := w.newest.Add(-2 * time.Second)
	kept := w.times[:0]
	near := 0
	var oldest time.Time
	for _, moment := range w.times {
		if !moment.After(forget) {
			continue
		}
		kept = append(kept, moment)
		// A moment that is a full second away no longer counts.
		if apart := arrived.Sub(moment); apart < time.Second && apart > -time.Second {
			near++
			if oldest.IsZero() || moment.Before(oldest) {
				oldest = moment
			}
		}
	}
	w.times = kept
	if near < w.limit {
		w.times = append(w.times, arrived)
		return true, 0
	}
	return false, oldest.Add(time.Second).Sub(arrived)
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
