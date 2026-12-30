package provider

import (
	"net/http"
	"strings"
	"testing"
)

// Bytes that are not UTF-8 inside the body. Go's decoder replaces each of
// them with the same sign and says nothing: the provider would accept the
// message, and another text under the same key would look like a repeat of
// it. Such a body is one the provider cannot read.
func TestBytesThatAreNotUTF8InsideTheBody(t *testing.T) {
	h := start(t, quiet())
	for _, text := range []string{"\xff", "\xfe"} {
		body := `{"channel": "sms", "address": "905321110001", "text": "` + text + `"}`
		if status := h.post("k", body); status != http.StatusBadRequest {
			t.Errorf("a text of the byte %x: status %d, want 400", text, status)
		}
	}
	h.expectRecord("two requests that were not read", "k", PermanentError, PermanentError)
	h.expectAccepted("two requests that were not read", 0)
	// The channel is still seen: in an outage the answer is that of an outage.
	h.control("outage", SMS, 60)
	if status := h.post("k2", "{\"channel\": \"sms\", \"address\": \"905321110001\", \"text\": \"\xff\"}"); status != http.StatusServiceUnavailable {
		t.Errorf("such a body in an outage: status %d, want 503", status)
	}
}

// The same through the back door: half of a pair of escapes is plain ASCII
// in the body, and the decoder makes the same sign of it.
func TestHalfAPairOfEscapesInsideTheBody(t *testing.T) {
	h := start(t, quiet())
	for _, text := range []string{`\ud800`, `\ud801`, `a\udc00b`} {
		body := `{"channel": "sms", "address": "905321110001", "text": "` + text + `"}`
		if status := h.post("k", body); status != http.StatusBadRequest {
			t.Errorf("a text of %s: status %d, want 400", text, status)
		}
	}
	h.expectRecord("three requests that were not read", "k", PermanentError, PermanentError, PermanentError)
	// A whole pair is a letter like any other.
	h.expect("a pair of escapes", "k2", sms("\U0001F600"), http.StatusOK, Accepted)
	if status := h.post("k2", `{"channel": "sms", "address": "905321110001", "text": "\ud83d\ude00"}`); status != http.StatusOK {
		t.Errorf("the same letter written as a pair of escapes: status %d, want the 200 of a repeat", status)
	}
}

// The provider reads a body up to its limit and no further. A longer one is
// a 400, also in an outage and also when its first part is a whole message:
// the provider did not read it, so it does not know the channel.
func TestABodyThatIsTooLong(t *testing.T) {
	h := start(t, quiet())
	padded := func(length int) string { return helloSMS + strings.Repeat(" ", length-len(helloSMS)) }
	post := func(what, key string, length, want int) {
		t.Helper()
		if status := h.post(key, padded(length)); status != want {
			t.Errorf("%s: status %d, want %d", what, status, want)
		}
	}
	post("a body of exactly the limit", "k1", MaxBody, http.StatusOK)
	post("a body one byte over the limit", "k2", MaxBody+1, http.StatusBadRequest)
	h.control("outage", SMS, 60)
	post("a body over the limit in an outage", "k3", MaxBody+1, http.StatusBadRequest)
	post("a body of exactly the limit in an outage", "k4", MaxBody, http.StatusServiceUnavailable)
	h.expectAccepted("the one body that was read", 1)
}
