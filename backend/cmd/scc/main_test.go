package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestACallItCannotMakeSenseOfIsAUsageError(t *testing.T) {
	for _, args := range [][]string{
		nil, {"serve"}, {"migrate", "now"}, {"provider", "now"}, {"worker", "now"}, {"api", "now"}, {"api-health", "now"}, {"llm-mock", "now"},
		{"outage"}, {"outage", "sms"}, {"outage", "sms", "soon"}, {"outage", "sms", "-1"},
		{"outage", "push", "10"}, {"throttle", "sms", "10", "20"},
	} {
		var out bytes.Buffer
		if err := run(context.Background(), args, env(nil), &out); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want the usage error", args, err)
		}
	}
}

func TestWithoutADatabaseAddressItSaysSo(t *testing.T) {
	for _, command := range []string{"migrate", "seed"} {
		var out bytes.Buffer
		err := run(context.Background(), []string{command}, env(nil), &out)
		if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("run(%q) without DATABASE_URL = %v, want an error that names DATABASE_URL", command, err)
		}
	}
}

// main itself, in a process of its own: a failure has to end with exit code 1.
// With 0, compose would take a failed migrate for a finished one and start
// the seed after it. The test is the Go reviewer's.
func TestAFailureExitsWithOne(t *testing.T) {
	if isMain() {
		return
	}
	err := asMain(t, "migrate", "DATABASE_URL=").Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("scc migrate without DATABASE_URL ended with %v, want exit code 1", err)
	}
}
