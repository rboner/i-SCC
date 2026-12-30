package testbroker

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Drop closes connections to the virtual host of amqpURL from the side of the
// broker, as an operator does in the management UI, with the given reason. It
// waits until the broker lists at least atLeast connections, which takes some
// seconds after they were opened, and closes all it lists.
func Drop(t *testing.T, amqpURL string, atLeast int, reason string) {
	t.Helper()
	m := newManagement(t, amqpURL)
	var names []string
	for deadline := time.Now().Add(30 * time.Second); len(names) < atLeast; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the broker lists %d connections to the virtual host, want %d", len(names), atLeast)
		}
		names = m.connections()
	}
	for _, name := range names {
		m.close(name, reason)
	}
}

// management is the HTTP API of the broker, for one virtual host.
type management struct {
	t                        *testing.T
	api, user, pass, virtual string
}

func newManagement(t *testing.T, amqpURL string) management {
	t.Helper()
	u, err := url.Parse(amqpURL)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	return management{
		t:       t,
		api:     "http://" + u.Hostname() + ":" + managementPort + "/api",
		user:    u.User.Username(),
		pass:    password,
		virtual: strings.TrimPrefix(u.Path, "/"),
	}
}

func (m management) call(method, path, reason string) *http.Response {
	m.t.Helper()
	request, err := http.NewRequest(method, m.api+path, nil)
	if err != nil {
		m.t.Fatal(err)
	}
	request.SetBasicAuth(m.user, m.pass)
	request.Header.Set("X-Reason", reason)
	response, err := (&http.Client{Timeout: 30 * time.Second}).Do(request)
	if err != nil {
		m.t.Fatalf("%s %s: %v", method, path, err)
	}
	return response
}

// connections returns the names of the connections the broker lists.
func (m management) connections() []string {
	m.t.Helper()
	response := m.call(http.MethodGet, "/vhosts/"+m.virtual+"/connections", "")
	defer func() { _ = response.Body.Close() }()
	var listed []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(response.Body).Decode(&listed); err != nil || response.StatusCode != http.StatusOK {
		m.t.Fatalf("list the connections: status %d, %v", response.StatusCode, err)
	}
	var names []string
	for _, connection := range listed {
		names = append(names, connection.Name)
	}
	return names
}

func (m management) close(name, reason string) {
	m.t.Helper()
	response := m.call(http.MethodDelete, "/connections/"+url.PathEscape(name), reason)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		m.t.Fatalf("close the connection %s: status %d", name, response.StatusCode)
	}
}
