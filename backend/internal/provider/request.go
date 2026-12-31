package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxBody is the longest body the provider reads, in bytes. What is longer
// is not read, so the provider does not know its channel either.
const MaxBody = 1 << 20

// MaxKey is the longest key the provider takes, in bytes; the id of a
// delivery has 36. The key is indexed, in the keys and in the record, and
// PostgreSQL refuses an index entry of more than about 2,700 bytes: without
// a limit a long key would be a 500 on every try and leave no line behind.
const MaxKey = 255

// message is the body of a request to send one message.
type message struct {
	Channel string `json:"channel"`
	Address string `json:"address"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// values returns the parts of a message in a fixed order.
func (m message) values() []string {
	return []string{m.Channel, m.Address, m.Subject, m.Text}
}

func (m message) fingerprint() string { return Fingerprint(m.Channel, m.Address, m.Subject, m.Text) }

// Fingerprint is what "the same message" means for a key. The record has it
// in the place of the text.
func Fingerprint(channel, address, subject, text string) string {
	var whole strings.Builder
	for _, part := range []string{channel, address, subject, text} {
		// The length in front keeps two parts from running into each other.
		whole.WriteString(strconv.Itoa(len(part)))
		whole.WriteByte(':')
		whole.WriteString(part)
	}
	sum := sha256.Sum256([]byte(whole.String()))
	return hex.EncodeToString(sum[:])
}

// isText says whether the decoder could read every value. What is not text it
// replaces without a word, by the sign for "here was something I could not
// read": a byte that is not UTF-8, and half of a pair of escapes. Two
// different texts would become the same one, and the request would look like
// one the provider can read. Nobody sends that sign on purpose, so a value
// that holds it is not read.
func (m message) isText() bool {
	for _, value := range m.values() {
		if strings.ContainsRune(value, utf8.RuneError) {
			return false
		}
	}
	return true
}

// request is one request to send a message, as far as it could be read.
type request struct {
	arrived    time.Time
	key        string
	message    message
	hasChannel bool // the request names one of the two channels
	readable   bool
}

// read takes a request apart. The moment of arrival is taken before anything
// else: the limit and the record use it, not the moment of the answer.
func (s *Server) read(w http.ResponseWriter, r *http.Request) request {
	req := request{arrived: s.now(), key: r.Header.Get("Idempotency-Key")}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	// A body that is longer than the provider reads is not decoded at all:
	// its first part could look like a whole message. A body with one field
	// of the wrong kind still gives the other fields.
	req.readable = err == nil && json.Unmarshal(body, &req.message) == nil && req.message.isText()
	// Before the cleaning, which could turn another word into a channel.
	req.hasChannel = req.message.Channel == SMS || req.message.Channel == Email
	req.clean()
	return req
}

// clean makes a request fit for the record, so that there is a line for one
// the provider cannot read as well. What had to be changed for that was not
// readable.
func (r *request) clean() {
	// Cut before the cleaning, which also mends a letter the cut went through.
	if len(r.key) > MaxKey {
		r.key, r.readable = r.key[:MaxKey], false
	}
	m := &r.message
	for _, value := range []*string{&r.key, &m.Channel, &m.Address, &m.Subject, &m.Text} {
		if clean := storable(*value); clean != *value {
			*value, r.readable = clean, false
		}
	}
}

// storable returns a text as PostgreSQL can hold it: without a NUL, and with
// every byte that is not UTF-8 replaced.
func storable(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "\uFFFD")
}

// isComplete says whether the provider can work with a request.
func (r request) isComplete() bool {
	m := r.message
	return r.readable && r.hasChannel && r.key != "" && m.Address != "" && m.Text != "" && (m.Channel != Email || m.Subject != "")
}
