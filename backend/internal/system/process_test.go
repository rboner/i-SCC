package system

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// binary is the program, built once for all tests of this package.
var binary string

func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "scc")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binary = filepath.Join(folder, "scc")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/scc")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if said, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build the binary: %v\n%s", err, said)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.Remove(binary)
	_ = os.Remove(folder)
	os.Exit(code)
}

// process is one running part.
type process struct {
	t    *testing.T
	name string
	cmd  *exec.Cmd
	mu   sync.Mutex
	said bytes.Buffer
	done chan struct{}
}

func (p *process) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.said.Write(b)
}

func (p *process) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.said.String()
}

// kill ends a process as a crash does: at once, and without a word to it.
func (p *process) kill() {
	p.t.Helper()
	if err := p.cmd.Process.Kill(); err != nil {
		p.t.Errorf("kill %s: %v", p.name, err)
	}
	<-p.done
}

// address waits until a process says where it listens.
func (p *process) address() string {
	p.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, rest, found := strings.Cut(p.output(), ": listening on "); found {
			if at, _, whole := strings.Cut(rest, "\n"); whole {
				return "http://" + at
			}
		}
		select {
		case <-p.done:
			p.t.Fatalf("%s ended before it listened: %s", p.name, p.output())
		default:
		}
	}
	p.t.Fatalf("%s did not say where it listens: %s", p.name, p.output())
	return ""
}
