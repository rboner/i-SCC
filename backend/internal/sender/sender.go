// Package sender makes the call to the provider and says what its answer
// means for a delivery. It relies on docs/provider-contract.md and on nothing
// else about the provider.
package sender

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rboner/i-SCC/backend/internal/delivery"
)

// Timeout is how long a call may take, from the connection to the last byte
// of the answer.
const Timeout = 5 * time.Second

// Longest is the wait of a Retry-After that is too large to count. Such a
// header is obeyed as far as a duration reaches. It is not taken for a header
// that cannot be read, which would make a second out of it.
const Longest = time.Duration(math.MaxInt64)

// fallback is the wait after a 429 whose Retry-After is missing, cannot be
// read or names a moment that has passed.
const fallback = time.Second

// Message is what the provider is asked to deliver.
type Message struct {
	Channel string `json:"channel"`
	Address string `json:"address"`
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text"`
}

// Client calls one provider.
type Client struct {
	endpoint string
	http     *http.Client
	now      func() time.Time
	log      *slog.Logger
}

// New returns a client for the provider at baseURL, for example
// http://provider:8080.
func New(baseURL string, timeout time.Duration, log *slog.Logger) (*Client, error) {
	return newClient(baseURL, timeout, log, (&net.Dialer{Timeout: timeout}).DialContext)
}

// newClient is New with the way a connection is made, which a test replaces.
func newClient(baseURL string, timeout time.Duration, log *slog.Logger, dial func(ctx context.Context, network, address string) (net.Conn, error)) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("the address of the provider is %q, want one like http://provider:8080", baseURL)
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("a call to the provider with a time limit of %v", timeout)
	}
	transport := &http.Transport{
		// Every call gets a connection of its own. Go's client repeats a
		// request by itself when a connection it had used before fails, and
		// it counts a request with an Idempotency-Key among those it may
		// repeat. Here only the retry rule repeats a call, and it counts
		// every call it makes.
		DisableKeepAlives: true,
		// No proxy from the environment between the worker and the provider.
		Proxy:       nil,
		DialContext: dial,
	}
	return &Client{
		endpoint: strings.TrimRight(baseURL, "/") + "/v1/messages",
		http: &http.Client{
			Transport: transport,
			Timeout:   timeout,
			// An answer that sends the client elsewhere is not followed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now: time.Now,
		log: log,
	}, nil
}

// Send makes one call for a delivery and returns what it means. The id of the
// delivery is the idempotency key: every repeat carries the same one.
//
// It does not return an error. Whatever goes wrong is one of the results the
// retry rule knows: the provider did not accept the message (retryable), will
// never accept it (permanent), asks to slow down (rate limited), or nobody
// can say whether it has the message (unknown).
func (c *Client) Send(ctx context.Context, deliveryID string, m Message) delivery.Result {
	// Whether the call got a connection at all: without one, nothing was sent.
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	request, err := c.request(httptrace.WithClientTrace(ctx, trace), deliveryID, m)
	if err != nil {
		return delivery.Result{Kind: delivery.Permanent, Error: err.Error()}
	}
	response, err := c.http.Do(request)
	switch {
	case err != nil && !connected.Load():
		// No connection, so no request: the provider did not get it. That is
		// so when the connection is refused, and also when the address does
		// not answer and the time of the call runs out on the way.
		return delivery.Result{Kind: delivery.Retryable, Error: "no connection to the provider: " + cause(err)}
	case err != nil:
		// The request may have arrived, and the provider may have accepted
		// it: a timeout, an answer that was cut off.
		return delivery.Result{Kind: delivery.Unknown, Error: "no answer from the provider: " + cause(err)}
	}
	defer func() { _ = response.Body.Close() }()
	return c.meaning(response, deliveryID)
}

func (c *Client) request(ctx context.Context, deliveryID string, m Message) (*http.Request, error) {
	body, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("the message cannot be written as JSON: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("the request cannot be built: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", deliveryID)
	return request, nil
}

// meaning says what an answer is for the retry rule. The status is the answer:
// a body that breaks off changes nothing.
func (c *Client) meaning(response *http.Response, deliveryID string) delivery.Result {
	said, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
	text := strconv.Itoa(response.StatusCode) + " " + word(response.StatusCode, said)
	switch status := response.StatusCode; {
	case status >= 200 && status <= 299:
		return delivery.Result{Kind: delivery.Accepted}
	case status == http.StatusTooManyRequests:
		header := response.Header.Get("Retry-After")
		wait, ok := retryAfter(header, c.now())
		if !ok {
			c.log.Warn("a 429 without a Retry-After that can be used; waiting a second", "delivery", deliveryID, "retry_after", header)
			wait = fallback
		}
		return delivery.Result{Kind: delivery.RateLimited, Error: text, RetryAfter: wait}
	case status >= 400 && status <= 499:
		return delivery.Result{Kind: delivery.Permanent, Error: text}
	case status >= 500 && status <= 599:
		return delivery.Result{Kind: delivery.Retryable, Error: text}
	default:
		// The contract has no such answer. Nobody can say what the provider
		// did with the message.
		return delivery.Result{Kind: delivery.Unknown, Error: "an answer the contract does not have: " + text}
	}
}

// cause returns the error without the method and the address that Go's
// client puts in front of it.
func cause(err error) string {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		return wrapped.Err.Error()
	}
	return err.Error()
}

// word returns what the provider said about an answer that is not a 2xx, or
// the name of the status when the body does not say. It is only kept as the
// text of the last error: what the answer means is decided by the status.
func word(status int, body []byte) string {
	var answer struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &answer) == nil && answer.Error != "" {
		return answer.Error
	}
	return http.StatusText(status)
}

// retryAfter reads the header of a 429: a number of seconds, or an HTTP date.
// ok is false when the header is missing, is neither of the two, or is a date
// that has passed.
func retryAfter(header string, now time.Time) (wait time.Duration, ok bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if strings.Trim(header, "0123456789") == "" {
		seconds, err := strconv.ParseInt(header, 10, 64)
		// Digits only, so an error means a number too large for 64 bits.
		if err != nil || seconds > int64(Longest/time.Second) {
			return Longest, true
		}
		return time.Duration(seconds) * time.Second, true
	}
	at, err := http.ParseTime(header)
	if err != nil || !at.After(now) {
		return 0, false
	}
	// Sub stops at the longest duration by itself.
	return at.Sub(now), true
}
