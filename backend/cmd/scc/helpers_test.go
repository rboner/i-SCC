package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// env is the environment of a command: what a test sets, and nothing else.
func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

// lines is where a command writes, read by the test while the command runs.
type lines struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// asMain starts scc in a process of its own: this test binary once more, which
// runs main when it finds SCC_TEST_MAIN. The test that calls it has to begin
// with isMain.
func asMain(t *testing.T, args string, environment ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(append(os.Environ(), "SCC_TEST_MAIN="+args), environment...)
	return cmd
}

// isMain runs main when this process was started by asMain, and says so.
func isMain() bool {
	args := os.Getenv("SCC_TEST_MAIN")
	if args == "" {
		return false
	}
	os.Args = append([]string{"scc"}, strings.Fields(args)...)
	main()
	return true
}
