// Package testbroker gives a test a RabbitMQ virtual host of its own, on the
// broker that `make test` starts. The names of the queues are fixed, and the
// tests of different packages run at the same time: in one shared virtual
// host they would read and empty each other's queues.
package testbroker

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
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
