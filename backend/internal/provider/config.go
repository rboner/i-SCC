package provider

import "time"

// The ways to write Retry-After.
const (
	RetryAfterSeconds = "seconds"
	RetryAfterDate    = "date"
	RetryAfterMixed   = "mixed"
)

// Config is what can be set on the mock.
type Config struct {
	// Limit is how many requests the provider accepts in any second, for
	// each channel.
	Limit int
	// Rates between 0 and 1 of requests that get an injected answer.
	RetryableRate float64 // a 500
	PermanentRate float64 // a 400
	ThrottleRate  float64 // a 429 with a Retry-After of one second
	LostRate      float64 // accepted, and the answer never arrives
	SlowRate      float64 // answered after SlowDelay
	// Every answer but that of an outage waits between DelayMin and DelayMax.
	DelayMin, DelayMax time.Duration
	SlowDelay          time.Duration
	// RetryAfter is seconds, date or mixed.
	RetryAfter string
}

// DefaultConfig is the provider of the brief: 100 a second, a few faults, and
// answers that take between 20 and 150 milliseconds.
func DefaultConfig() Config {
	return Config{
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
}

// config returns what is set on the mock at this moment.
func (s *Server) config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// roll returns a number from 0 up to 1.
func (s *Server) roll() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.random.Float64()
}
