package provider

import (
	"testing"
	"time"
)

// The provider that compose starts is the one of the brief: a hundred a
// second, and the fault rates the README names. A test that sets its own
// limit does not notice another default.
func TestTheDefaults(t *testing.T) {
	want := Config{
		Limit:         100,
		RetryableRate: 0.02,
		PermanentRate: 0.005,
		ThrottleRate:  0.001,
		LostRate:      0.002,
		SlowRate:      0.001,
		DelayMin:      20 * time.Millisecond,
		DelayMax:      150 * time.Millisecond,
		SlowDelay:     5500 * time.Millisecond,
		RetryAfter:    RetryAfterMixed,
	}
	if got := DefaultConfig(); got != want {
		t.Errorf("the defaults are %+v, want %+v", got, want)
	}
}
