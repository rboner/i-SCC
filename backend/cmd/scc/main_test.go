package main

import (
	"bytes"
	"context"
	"errors"
	"os"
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

// A call that makes no sense ends with 2 and says how the binary is used, and
// before that what was wrong, when there is more to say than that.
func TestAWrongCallSaysWhatIsWrong(t *testing.T) {
	if args := os.Getenv("SCC_TEST_ARGS"); args != "" {
		os.Args = append([]string{"scc"}, strings.Fields(args)...)
		main()
		return
	}
	for args, says := range map[string]string{"republish-overdue 1 5m": `scc: usage: "5m" is no number of seconds from 1 to 1000000` + "\nusage: scc <command>\n", "nonsense": "usage: scc <command>\n"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAWrongCallSaysWhatIsWrong$") //nolint:gosec // this test
		cmd.Env = append(os.Environ(), "SCC_TEST_ARGS="+args)
		var said bytes.Buffer
		cmd.Stderr = &said
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.HasPrefix(said.String(), says) {
			t.Errorf("scc %s ended with %v and said %q", args, err, said.String())
		}
	}
}
