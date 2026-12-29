// Package testhttp answers a test's API requests in memory, without a network or a server.
//
// A real httptest server's keep-alive connections block the fake clock of testing/synctest, so a test that polls,
// such as one that waits until a timeout, uses this package instead. Tests that don't need fake time can use
// httptest.NewServer.
package testhttp

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// RoundTripFunc is an http.RoundTripper that calls the function, so a test can answer requests without a network.
type RoundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip calls f.
func (f RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// NewClient returns an API client whose requests are answered by handler in memory, so the test can run inside
// synctest.Test. The handler should check the method and path of each request and fail the test on anything
// unexpected.
func NewClient(t testing.TB, handler http.HandlerFunc) *api.ClientWithResponses {
	t.Helper()
	transport := RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler(rec, req)
		resp := rec.Result()
		resp.Request = req
		return resp, nil
	})
	client, err := api.NewClientWithResponses("http://api.test", api.WithHTTPClient(&http.Client{Transport: transport}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// Reply is an HTTP status and JSON body for a test handler to send.
type Reply struct {
	Status int
	Body   string
}

// Write sends the reply.
func (r Reply) Write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(r.Status)
	_, _ = w.Write([]byte(r.Body))
}

// Sequence hands out replies in order and repeats the last one. Code that polls often does so from its own
// goroutine, so a Sequence is safe for concurrent use.
type Sequence struct {
	mu      sync.Mutex
	replies []Reply
	calls   int
}

// NewSequence returns a Sequence of replies. It needs at least one.
func NewSequence(replies ...Reply) *Sequence {
	return &Sequence{replies: replies}
}

// Next returns the next reply, or the last one once all have been handed out.
func (s *Sequence) Next() Reply {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.replies[min(s.calls, len(s.replies)-1)]
	s.calls++
	return r
}

// Used returns how many replies have been handed out.
func (s *Sequence) Used() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}
