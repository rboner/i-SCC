package provider

import (
	"sync"
	"time"
)

// window holds the moments at which requests that were accepted arrived, for
// one channel, and keeps them to the provider's limit: so many in any second,
// wherever that second starts. A second that starts at each full second would
// let twice the limit through around the turn of a second.
type window struct {
	mu    sync.Mutex
	limit int
	times []time.Time
}

// take asks for room for a request that arrived at the given moment. With
// room, the moment is kept and ok is true. Without, wait says how long it is
// until the oldest of the kept moments is a second old.
func (w *window) take(arrived time.Time) (ok bool, wait time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A moment that is a full second old no longer counts.
	cut := arrived.Add(-time.Second)
	first := 0
	for first < len(w.times) && !w.times[first].After(cut) {
		first++
	}
	w.times = w.times[first:]
	if len(w.times) < w.limit {
		w.times = append(w.times, arrived)
		return true, 0
	}
	return false, w.times[0].Add(time.Second).Sub(arrived)
}
