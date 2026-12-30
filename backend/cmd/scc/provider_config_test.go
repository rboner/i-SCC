package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rboner/i-SCC/backend/internal/provider"
)

func TestTheProviderReadsItsSettings(t *testing.T) {
	defaults := provider.DefaultConfig()
	if cfg, err := providerConfig(env(nil)); err != nil || cfg != defaults {
		t.Errorf("with nothing set: %+v, %v; want the defaults", cfg, err)
	}
	if cfg, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "on"})); err != nil || cfg != defaults {
		t.Errorf("with the faults on: %+v, %v; want the defaults", cfg, err)
	}

	// Off: no fault and no delay, and the limit stays.
	off, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "off"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := (provider.Config{Limit: defaults.Limit, RetryAfter: defaults.RetryAfter, SlowDelay: defaults.SlowDelay}); off != want {
		t.Errorf("with the faults off: %+v, want %+v", off, want)
	}

	// Each setting reaches its own field, also with the faults off.
	set, err := providerConfig(env(map[string]string{
		"PROVIDER_FAULTS":         "off",
		"PROVIDER_RETRYABLE_RATE": "0.5",
		"PROVIDER_PERMANENT_RATE": "0.25",
		"PROVIDER_THROTTLE_RATE":  "0.125",
		"PROVIDER_LOST_RATE":      "1",
		"PROVIDER_SLOW_RATE":      "0",
		"PROVIDER_RETRY_AFTER":    "date",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := provider.Config{
		Limit: defaults.Limit, RetryableRate: 0.5, PermanentRate: 0.25, ThrottleRate: 0.125, LostRate: 1,
		RetryAfter: provider.RetryAfterDate, SlowDelay: defaults.SlowDelay,
	}
	if set != want {
		t.Errorf("with every setting: %+v, want %+v", set, want)
	}
	for _, form := range []string{provider.RetryAfterSeconds, provider.RetryAfterDate, provider.RetryAfterMixed} {
		if cfg, err := providerConfig(env(map[string]string{"PROVIDER_RETRY_AFTER": form})); err != nil || cfg.RetryAfter != form {
			t.Errorf("PROVIDER_RETRY_AFTER=%s: %q, %v", form, cfg.RetryAfter, err)
		}
	}
}

func TestTheProviderRefusesSettingsItCannotRead(t *testing.T) {
	for name, value := range map[string]string{
		"PROVIDER_FAULTS":         "some",
		"PROVIDER_RETRYABLE_RATE": "2",
		"PROVIDER_LOST_RATE":      "often",
		"PROVIDER_THROTTLE_RATE":  "NaN",
		"PROVIDER_SLOW_RATE":      "-0.1",
		"PROVIDER_RETRY_AFTER":    "minutes",
	} {
		var out bytes.Buffer
		err := run(context.Background(), []string{"provider"}, env(map[string]string{
			"PROVIDER_DATABASE_URL": "postgres://nobody@127.0.0.1:1/none",
			name:                    value,
		}), &out)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: %v, want an error that names the setting", name, value, err)
		}
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"provider"}, env(nil), &out); err == nil || !strings.Contains(err.Error(), "PROVIDER_DATABASE_URL") {
		t.Errorf("without PROVIDER_DATABASE_URL: %v", err)
	}
}

// With the faults off, one of them can be switched on again by its own
// setting, and a slow answer is then as slow as it is by default.
func TestASlowAnswerWithTheOtherFaultsOff(t *testing.T) {
	cfg, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "off", "PROVIDER_SLOW_RATE": "1"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SlowRate != 1 || cfg.SlowDelay != provider.DefaultConfig().SlowDelay || cfg.SlowDelay == 0 {
		t.Errorf("slow rate %v and a slow answer of %v", cfg.SlowRate, cfg.SlowDelay)
	}
}

// One roll of the dice decides between a 429, a retryable and a permanent
// error. Rates that add up to more than 1 would leave the last one out.
func TestRatesThatAddUpToMoreThanOneAreRefused(t *testing.T) {
	_, err := providerConfig(env(map[string]string{"PROVIDER_RETRYABLE_RATE": "1", "PROVIDER_PERMANENT_RATE": "0.5"}))
	if err == nil || !strings.Contains(err.Error(), "PROVIDER_PERMANENT_RATE") {
		t.Errorf("a retryable rate of 1 and a permanent rate of 0.5: %v, want an error that names the settings", err)
	}
	if _, err := providerConfig(env(map[string]string{"PROVIDER_FAULTS": "off", "PROVIDER_RETRYABLE_RATE": "0.5", "PROVIDER_PERMANENT_RATE": "0.5"})); err != nil {
		t.Errorf("rates that add up to exactly 1: %v", err)
	}
}
