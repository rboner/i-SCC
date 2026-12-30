// Package testbroker gives a test a RabbitMQ virtual host of its own, on the
// broker that `make test` starts. The names of the queues are fixed, and the
// tests of different packages run at the same time: in one shared virtual
// host they would read and empty each other's queues.
package testbroker

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// managementPort is where the image of this project, rabbitmq with the tag
// "management", serves its HTTP API. AMQP itself cannot make a virtual host.
const managementPort = "15672"

// New creates an empty virtual host and returns the URL to connect to it. The
// virtual host is deleted when the test ends, with everything in it. Without a
// broker the test fails. It does not skip: a skipped test looks like a passed
// one.
func New(t *testing.T) string {
	t.Helper()
	server := os.Getenv("TEST_AMQP_URL")
	if server == "" {
		t.Fatal("TEST_AMQP_URL is not set. These tests need a real RabbitMQ; `make test` starts one.")
	}
	u, err := url.Parse(server)
	if err != nil {
		t.Fatalf("TEST_AMQP_URL is not a URL: %v", err)
	}
	user := u.User.Username()
	password, _ := u.User.Password()

	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("make a name for the virtual host: %v", err)
	}
	// Letters and digits only, so the name needs no quoting in a URL.
	name := "t_" + hex.EncodeToString(random)

	client := &http.Client{Timeout: 30 * time.Second}
	call := func(method, path, body string) error {
		request, err := http.NewRequest(method, "http://"+u.Hostname()+":"+managementPort+"/api"+path, strings.NewReader(body))
		if err != nil {
			return err
		}
		request.SetBasicAuth(user, password)
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode < 200 || response.StatusCode > 299 {
			text, _ := io.ReadAll(io.LimitReader(response.Body, 500))
			return fmt.Errorf("%s %s: status %d: %s", method, path, response.StatusCode, text)
		}
		return nil
	}
	if err := call(http.MethodPut, "/vhosts/"+name, "{}"); err != nil {
		t.Fatalf("create the virtual host %s: %v", name, err)
	}
	t.Cleanup(func() {
		if err := call(http.MethodDelete, "/vhosts/"+name, ""); err != nil {
			t.Errorf("delete the virtual host %s: %v", name, err)
		}
	})
	everything := `{"configure": ".*", "write": ".*", "read": ".*"}`
	if err := call(http.MethodPut, "/permissions/"+name+"/"+url.PathEscape(user), everything); err != nil {
		t.Fatalf("let %s use the virtual host %s: %v", user, name, err)
	}

	u.Path = "/" + name
	return u.String()
}

// Dial opens a connection that is closed when the test ends. A test that has
// closed it already, or whose broker closed it, is not failed for that.
func Dial(t *testing.T, amqpURL string) *amqp.Connection {
	t.Helper()
	conn, err := amqp.Dial(amqpURL)
	if err != nil {
		t.Fatalf("connect to RabbitMQ: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil && !conn.IsClosed() {
			t.Errorf("close the connection to RabbitMQ: %v", err)
		}
	})
	return conn
}

// Deaf puts a stand-in between a client and the broker at amqpURL. It passes
// on what the broker says, and what the client says until it is made deaf:
// from then on it reads nothing from the client, as a broker does that is
// short of memory or disk. It returns the URL to connect to, the switch, and
// a function that ends the stand-in and every connection through it, which
// also ends a write of a client that waits. Any number of connections can go
// through it, and the switch is for all of them.
//
// The switch works within a few hundredths of a second. A test waits that
// long after it has set it.
func Deaf(t *testing.T, amqpURL string) (address string, deaf *atomic.Bool, hangUp func()) {
	t.Helper()
	u, err := url.Parse(amqpURL)
	if err != nil {
		t.Fatal(err)
	}
	real := u.Host // of the broker; u gets the address of the stand-in below
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deaf = &atomic.Bool{}
	closed := make(chan struct{})
	var once sync.Once
	hangUp = func() {
		once.Do(func() {
			close(closed)
			_ = listener.Close()
		})
	}
	t.Cleanup(hangUp)
	serve := func(client net.Conn) {
		server, err := net.Dial("tcp", real)
		if err != nil {
			_ = client.Close()
			return
		}
		go func() {
			<-closed
			_ = client.Close()
			_ = server.Close()
		}()
		go func() { _, _ = io.Copy(client, server) }()
		buf := make([]byte, 32<<10)
		for {
			if deaf.Load() {
				select {
				case <-closed:
					return
				case <-time.After(10 * time.Millisecond):
				}
				continue
			}
			// A read that does not wait for long, so that the switch is seen.
			_ = client.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			n, err := client.Read(buf)
			if n > 0 {
				if _, err := server.Write(buf[:n]); err != nil {
					return
				}
			}
			// A read that only ran into its limit is tried again.
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() {
				continue
			}
			if err != nil {
				return
			}
		}
	}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(client)
		}
	}()
	u.Host = listener.Addr().String()
	return u.String(), deaf, hangUp
}

// Drop closes connections to the virtual host of amqpURL from the side of the
// broker, as an operator does in the management UI, with the given reason. It
// waits until the broker lists at least atLeast connections, which takes some
// seconds after they were opened, and closes all it lists.
func Drop(t *testing.T, amqpURL string, atLeast int, reason string) {
	t.Helper()
	u, err := url.Parse(amqpURL)
	if err != nil {
		t.Fatal(err)
	}
	user := u.User.Username()
	password, _ := u.User.Password()
	api := "http://" + u.Hostname() + ":" + managementPort + "/api"
	client := &http.Client{Timeout: 30 * time.Second}
	call := func(method, address string) (*http.Response, error) {
		request, err := http.NewRequest(method, address, nil)
		if err != nil {
			return nil, err
		}
		request.SetBasicAuth(user, password)
		request.Header.Set("X-Reason", reason)
		return client.Do(request)
	}
	var names []string
	for deadline := time.Now().Add(30 * time.Second); len(names) < atLeast; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the broker lists %d connections to the virtual host, want %d", len(names), atLeast)
		}
		response, err := call(http.MethodGet, api+"/vhosts/"+strings.TrimPrefix(u.Path, "/")+"/connections")
		if err != nil {
			t.Fatalf("list the connections: %v", err)
		}
		var listed []struct {
			Name string `json:"name"`
		}
		err = json.NewDecoder(response.Body).Decode(&listed)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("list the connections: status %d, %v", response.StatusCode, err)
		}
		names = names[:0]
		for _, connection := range listed {
			names = append(names, connection.Name)
		}
	}
	for _, name := range names {
		response, err := call(http.MethodDelete, api+"/connections/"+url.PathEscape(name))
		if err != nil {
			t.Fatalf("close the connection %s: %v", name, err)
		}
		_ = response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode > 299 {
			t.Fatalf("close the connection %s: status %d", name, response.StatusCode)
		}
	}
}
