package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/supabase/cli/pkg/api"
)

func testRetryClient(t *testing.T, serverURL string) *api.Client {
	t.Helper()

	client, err := api.NewClient(
		serverURL,
		api.WithHTTPClient(newRetryableClient(nil)),
		api.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer test")
			req.Header.Set("User-Agent", "TFProvider/test")
			return nil
		}),
	)
	if err != nil {
		t.Fatalf("failed to create retry client: %v", err)
	}

	return client
}

// Closes the connection without writing a response to simulate a transport error.
func dropConnection(t *testing.T, w http.ResponseWriter) {
	t.Helper()

	hj, ok := w.(http.Hijacker)
	if !ok {
		t.Error("response writer does not support hijacking")
		return
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		t.Errorf("failed to hijack connection: %v", err)
		return
	}
	_ = conn.Close()
}

func TestRetry_GetSucceedsAfter502(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("error code: 502"))
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	client := testRetryClient(t, server.URL)
	resp, err := client.V1GetProject(context.Background(), "project-ref")
	if err != nil {
		t.Fatalf("expected success after retry, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
}

func TestRetry_GetSucceedsAfterTransportError(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			dropConnection(t, w)
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	client := testRetryClient(t, server.URL)
	resp, err := client.V1GetProject(context.Background(), "project-ref")
	if err != nil {
		t.Fatalf("expected success after retry, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
}

func TestRetry_PostDoesNotRetry(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("error code: 502"))
	}))
	defer server.Close()

	client := testRetryClient(t, server.URL)
	resp, err := client.V1CreateAProjectWithBody(context.Background(), "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("expected HTTP response without retry, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected status 502, got %d", resp.StatusCode)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt, got %d", got)
	}
}

// checkRequest fails the test unless the request has the given method and path.
func checkRequest(t *testing.T, r *http.Request, method, path string) {
	t.Helper()

	if r.Method != method || r.URL.Path != path {
		t.Errorf("expected %s %s, got %s %s", method, path, r.Method, r.URL.Path)
	}
}

func TestRetry_WriteSucceedsAfter429(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		method, path string
		send         func(*api.Client) (*http.Response, error)
	}{
		"post": {http.MethodPost, "/v1/projects", func(c *api.Client) (*http.Response, error) {
			return c.V1CreateAProjectWithBody(context.Background(), "application/json", strings.NewReader(`{"name":"test"}`))
		}},
		"patch": {http.MethodPatch, "/v1/projects/project-ref", func(c *api.Client) (*http.Response, error) {
			return c.V1UpdateAProjectWithBody(context.Background(), "project-ref", "application/json", strings.NewReader(`{"name":"test"}`))
		}},
		"put": {http.MethodPut, "/v1/projects/project-ref/config/database/postgres", func(c *api.Client) (*http.Response, error) {
			return c.V1UpdatePostgresConfigWithBody(context.Background(), "project-ref", "application/json", strings.NewReader(`{"name":"test"}`))
		}},
		"delete": {http.MethodDelete, "/v1/projects/project-ref", func(c *api.Client) (*http.Response, error) {
			return c.V1DeleteAProject(context.Background(), "project-ref")
		}},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			var bodies []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				checkRequest(t, r, tt.method, tt.path)
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				bodies = append(bodies, string(body))
				if len(bodies) == 1 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			resp, err := tt.send(testRetryClient(t, server.URL))
			if err != nil {
				t.Fatalf("expected success after retry, got error: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("expected status 200, got %d", resp.StatusCode)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(bodies) != 2 {
				t.Fatalf("expected 2 attempts, got %d", len(bodies))
			}
			if bodies[0] != bodies[1] {
				t.Fatalf("expected the retry to send the same body, got %q then %q", bodies[0], bodies[1])
			}
		})
	}
}

// The API's per-endpoint cooldowns, such as the one on API key changes, send a 429 without Retry-After.
func TestRetry_WriteSucceedsAfter429WithoutRetryAfter(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkRequest(t, r, http.MethodDelete, "/v1/projects/project-ref")
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"Please wait a few seconds before retrying"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	resp, err := testRetryClient(t, server.URL).V1DeleteAProject(context.Background(), "project-ref")
	if err != nil {
		t.Fatalf("expected success after retry, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
}

// roundTripFunc answers requests without a network, so a test can run on synctest's fake clock.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// A request that keeps getting 429s is retried for the whole rate limit budget, however short the waits are. Then
// the caller gets the API's 429 as it was sent.
func TestRetry_RateLimitBudgetSpentReturns429(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		const message = `{"message":"Please wait a few seconds before retrying"}`
		attempts := 0
		base := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			checkRequest(t, req, http.MethodDelete, "/v1/projects/project-ref")
			attempts++
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": {"0"}},
				Body:       io.NopCloser(strings.NewReader(message)),
				Request:    req,
			}, nil
		})}
		client, err := api.NewClient("http://api.test", api.WithHTTPClient(newRetryableClient(base)))
		if err != nil {
			t.Fatalf("failed to create retry client: %v", err)
		}

		start := time.Now()
		resp, err := client.V1DeleteAProject(t.Context(), "project-ref")
		if err != nil {
			t.Fatalf("expected the 429 response, got error: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("expected status 429, got %d", resp.StatusCode)
		}
		if body, _ := io.ReadAll(resp.Body); string(body) != message {
			t.Fatalf("expected the API's body %q, got %q", message, body)
		}
		// The first attempt, then one every minRateLimitWait until the budget is spent.
		assertDurationInRange(t, time.Since(start), rateLimitRetryBudget, rateLimitRetryBudget+minRateLimitWait)
		if want := int(rateLimitRetryBudget/minRateLimitWait) + 1; attempts != want {
			t.Fatalf("expected %d attempts, got %d", want, attempts)
		}
	})
}

func TestRetry_ContextCancelledDuringRateLimitWait(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkRequest(t, r, http.MethodPatch, "/v1/projects/project-ref")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	resp, err := testRetryClient(t, server.URL).V1UpdateAProjectWithBody(ctx, "project-ref", "application/json", strings.NewReader(`{}`))
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline exceeded, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("expected the wait to stop when the context ended, took %s", elapsed)
	}
}

// A write answered with a redirect to a GET has taken effect, so it isn't sent again whatever the GET returns.
func TestRetry_RedirectedWriteIsNotResent(t *testing.T) {
	t.Parallel()

	tests := map[string]func(http.ResponseWriter){
		"redirect gets 429": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		},
		"redirect gets 502": func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) },
	}

	for name, redirected := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					checkRequest(t, r, http.MethodPost, "/v1/projects")
					posts.Add(1)
					http.Redirect(w, r, "/v1/projects/project-ref", http.StatusSeeOther)
					return
				}
				checkRequest(t, r, http.MethodGet, "/v1/projects/project-ref")
				redirected(w)
			}))
			defer server.Close()

			resp, err := testRetryClient(t, server.URL).V1CreateAProjectWithBody(context.Background(), "application/json", strings.NewReader(`{}`))
			if err != nil {
				t.Fatalf("expected the redirect's response, got error: %v", err)
			}
			resp.Body.Close()
			if got := posts.Load(); got != 1 {
				t.Fatalf("expected the POST to be sent once, got %d", got)
			}
		})
	}
}

// A rate-limited GET keeps retrying past the limit on transient failures.
func TestRetry_GetRetries429PastTransientLimit(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkRequest(t, r, http.MethodGet, "/v1/projects/project-ref")
		if attempts.Add(1) <= maxTransientRetries+2 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	resp, err := testRetryClient(t, server.URL).V1GetProject(context.Background(), "project-ref")
	if err != nil {
		t.Fatalf("expected success after retries, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if got, want := attempts.Load(), int32(maxTransientRetries+3); got != want {
		t.Fatalf("expected %d attempts, got %d", want, got)
	}
}

// A GET's retries after 429s don't make its wait after a transport error longer.
func TestRetry_TransportErrorWaitIgnoresRateLimitRetries(t *testing.T) {
	t.Parallel()

	const rateLimited = 6
	var mu sync.Mutex
	var attempts []time.Time
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkRequest(t, r, http.MethodGet, "/v1/projects/project-ref")
		mu.Lock()
		attempts = append(attempts, time.Now())
		attempt := len(attempts)
		mu.Unlock()
		switch {
		case attempt <= rateLimited:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		case attempt == rateLimited+1:
			dropConnection(t, w)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	// On a connection it has used before, the client's transport resends a GET that got no answer without telling
	// anyone. Without keep-alives, every attempt has a new connection, so the dropped one is a transport error.
	server.Config.SetKeepAlivesEnabled(false)
	server.Start()
	defer server.Close()

	resp, err := testRetryClient(t, server.URL).V1GetProject(context.Background(), "project-ref")
	if err != nil {
		t.Fatalf("expected success after retries, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	mu.Lock()
	defer mu.Unlock()
	if got, want := len(attempts), rateLimited+2; got != want {
		t.Fatalf("expected %d attempts, got %d", want, got)
	}
	// The first retry after a transport error waits 0.5 to 1.5 seconds. If it counted the retries after 429s too,
	// it would wait at least 3.5 seconds. The limit between the two leaves room for a slow machine.
	if wait := attempts[rateLimited+1].Sub(attempts[rateLimited]); wait > 2500*time.Millisecond {
		t.Fatalf("expected the retry after the transport error within 1.5s, took %s", wait)
	}
}

func TestRetry_PostDoesNotRetryTransportError(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkRequest(t, r, http.MethodPost, "/v1/projects")
		attempts.Add(1)
		dropConnection(t, w)
	}))
	defer server.Close()

	resp, err := testRetryClient(t, server.URL).V1CreateAProjectWithBody(context.Background(), "application/json", strings.NewReader(`{}`))
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected the transport error to be returned")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt, got %d", got)
	}
}

func TestRetry_ExhaustedGetReturnsResponse(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("error code: 502"))
	}))
	defer server.Close()

	client := testRetryClient(t, server.URL)
	resp, err := client.V1GetProject(context.Background(), "project-ref")
	if err != nil {
		t.Fatalf("expected final HTTP response, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected status 502, got %d", resp.StatusCode)
	}
	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		t.Fatalf("failed to read response body: %v", readErr)
	}
	if got := string(body); got != "error code: 502" {
		t.Fatalf("expected response body to be preserved, got %q", got)
	}
	if got := attempts.Load(); got != 4 {
		t.Fatalf("expected 4 attempts, got %d", got)
	}
}

func TestRetry_ExhaustedTransportErrorReturnsError(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		dropConnection(t, w)
	}))
	defer server.Close()

	client := testRetryClient(t, server.URL)
	resp, err := client.V1GetProject(context.Background(), "project-ref")
	if err == nil {
		if resp != nil {
			resp.Body.Close()
		}
		t.Fatal("expected transport error after retries are exhausted")
	}
	if resp != nil {
		defer resp.Body.Close()
		t.Fatalf("expected nil response on transport error, got status %d", resp.StatusCode)
	}
	if got := attempts.Load(); got != 4 {
		t.Fatalf("expected 4 attempts, got %d", got)
	}
}

func TestRetry_ContextCancelledStopsRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Never respond: cancel, then wait for the client to abort so the
	// cancellation always wins over a response reaching the client.
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()

	client := testRetryClient(t, server.URL)
	resp, err := client.V1GetProject(ctx, "project-ref")
	if resp != nil {
		resp.Body.Close()
		t.Fatalf("expected nil response after cancellation, got status %d", resp.StatusCode)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled error, got %v", err)
	}
}

func TestRetryPolicy(t *testing.T) {
	t.Parallel()

	ctxCanceled, cancel := context.WithCancel(context.Background())
	cancel()

	response := func(method string, status int) *http.Response {
		return &http.Response{StatusCode: status, Request: httptest.NewRequest(method, "http://example.com", nil)}
	}

	tests := map[string]struct {
		// ctx is the call's context. The default is one that isn't done.
		ctx       context.Context
		state     *retryState
		resp      *http.Response
		err       error
		wantRetry bool
		wantErr   error
	}{
		"context canceled without response returns ctx error": {
			ctx:     ctxCanceled,
			state:   &retryState{method: http.MethodGet},
			wantErr: context.Canceled,
		},
		"context canceled with existing response returns no error": {
			ctx:   ctxCanceled,
			state: &retryState{method: http.MethodGet},
			resp:  response(http.MethodGet, http.StatusBadGateway),
		},
		"get retries on 502": {
			state:     &retryState{method: http.MethodGet},
			resp:      response(http.MethodGet, http.StatusBadGateway),
			wantRetry: true,
		},
		"get stops retrying 502 after the transient retries are used": {
			state: &retryState{method: http.MethodGet, transientRetries: maxTransientRetries},
			resp:  response(http.MethodGet, http.StatusBadGateway),
		},
		"get does not retry on 404": {
			state: &retryState{method: http.MethodGet},
			resp:  response(http.MethodGet, http.StatusNotFound),
		},
		"post does not retry on 502": {
			state: &retryState{method: http.MethodPost},
			resp:  response(http.MethodPost, http.StatusBadGateway),
		},
		"get retries on 429": {
			state:     &retryState{method: http.MethodGet},
			resp:      response(http.MethodGet, http.StatusTooManyRequests),
			wantRetry: true,
		},
		"post retries on 429": {
			state:     &retryState{method: http.MethodPost},
			resp:      response(http.MethodPost, http.StatusTooManyRequests),
			wantRetry: true,
		},
		"patch retries on 429": {
			state:     &retryState{method: http.MethodPatch},
			resp:      response(http.MethodPatch, http.StatusTooManyRequests),
			wantRetry: true,
		},
		"put retries on 429": {
			state:     &retryState{method: http.MethodPut},
			resp:      response(http.MethodPut, http.StatusTooManyRequests),
			wantRetry: true,
		},
		"delete retries on 429": {
			state:     &retryState{method: http.MethodDelete},
			resp:      response(http.MethodDelete, http.StatusTooManyRequests),
			wantRetry: true,
		},
		"429 is retried regardless of the transient retries used": {
			state:     &retryState{method: http.MethodGet, transientRetries: maxTransientRetries},
			resp:      response(http.MethodGet, http.StatusTooManyRequests),
			wantRetry: true,
		},
		"429 is not retried once the rate limit budget is spent": {
			state: &retryState{method: http.MethodPost, rateLimitDeadline: time.Now().Add(-time.Second)},
			resp:  response(http.MethodPost, http.StatusTooManyRequests),
		},
		"429 with Retry-After is not retried once the rate limit budget is spent": {
			state: &retryState{method: http.MethodPost, rateLimitDeadline: time.Now().Add(-time.Second)},
			resp: func() *http.Response {
				resp := response(http.MethodPost, http.StatusTooManyRequests)
				resp.Header = http.Header{"Retry-After": {"5"}}
				return resp
			}(),
		},
		"post redirected to a get is not retried on 429": {
			state: &retryState{method: http.MethodPost},
			resp:  response(http.MethodGet, http.StatusTooManyRequests),
		},
		"get redirected to a get retries on 502": {
			state:     &retryState{method: http.MethodGet},
			resp:      response(http.MethodGet, http.StatusBadGateway),
			wantRetry: true,
		},
		"get retries recoverable transport error": {
			state:     &retryState{method: http.MethodGet},
			err:       &url.Error{Op: "Get", URL: "http://example.com", Err: io.EOF},
			wantRetry: true,
		},
		"post does not retry transport error": {
			state: &retryState{method: http.MethodPost},
			err:   &url.Error{Op: "Post", URL: "http://example.com", Err: io.EOF},
		},
		"get does not retry permanent transport error": {
			state:   &retryState{method: http.MethodGet},
			err:     &url.Error{Op: "Get", URL: "http://example.com", Err: errors.New(`unsupported protocol scheme "ftp"`)},
			wantErr: &url.Error{},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx := tt.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			gotRetry, gotErr := tt.state.retryPolicy(ctx, tt.resp, tt.err)
			if gotRetry != tt.wantRetry {
				t.Fatalf("expected retry=%t, got %t", tt.wantRetry, gotRetry)
			}
			if tt.wantErr == nil && gotErr != nil {
				t.Fatalf("expected nil error, got %v", gotErr)
			}
			if tt.wantErr != nil {
				switch want := tt.wantErr.(type) {
				case *url.Error:
					var gotURL *url.Error
					if !errors.As(gotErr, &gotURL) {
						t.Fatalf("expected url.Error, got %v", gotErr)
					}
				default:
					if !errors.Is(gotErr, want) {
						t.Fatalf("expected error %v, got %v", want, gotErr)
					}
				}
			}
		})
	}
}

// TestRetryBackoff checks the wait before a retry, given the state of the call before the failure.
func TestRetryBackoff(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		// status is the status of the response. Without one, the attempt fails with a transport error.
		status     int
		retryAfter string
		// state is called in the subtest, so a deadline it sets doesn't depend on when the subtest runs.
		// Without one, the call hasn't been retried yet.
		state    func() *retryState
		min, max time.Duration
	}{
		"uses Retry-After": {
			status: http.StatusTooManyRequests, retryAfter: "2",
			min: 2 * time.Second, max: 2 * time.Second,
		},
		"waits a little for Retry-After 0": {
			status: http.StatusTooManyRequests, retryAfter: "0",
			min: minRateLimitWait, max: minRateLimitWait,
		},
		"caps a long Retry-After": {
			status: http.StatusTooManyRequests, retryAfter: "600",
			min: maxRateLimitWait, max: maxRateLimitWait,
		},
		"caps a Retry-After that would overflow": {
			status: http.StatusTooManyRequests, retryAfter: "9223372037",
			min: maxRateLimitWait, max: maxRateLimitWait,
		},
		"caps a Retry-After too large to parse as an int": {
			status: http.StatusTooManyRequests, retryAfter: "99999999999999999999",
			min: maxRateLimitWait, max: maxRateLimitWait,
		},
		// Retry-After applies to the whole rate limit, so it isn't capped by the per-wait backoff limit.
		"Retry-After longer than a backoff wait": {
			status: http.StatusTooManyRequests, retryAfter: "45",
			min: 45 * time.Second, max: 45 * time.Second,
		},
		"Retry-After longer than the budget left": {
			status: http.StatusTooManyRequests, retryAfter: "30",
			state: func() *retryState {
				return &retryState{rateLimitRetries: 4, rateLimitDeadline: time.Now().Add(3 * time.Second)}
			},
			min: 30 * time.Second, max: 30 * time.Second,
		},
		"backs off from about a second without Retry-After": {
			status: http.StatusTooManyRequests,
			min:    rateLimitBackoffMin / 2, max: rateLimitBackoffMin,
		},
		"backs off exponentially without Retry-After": {
			status: http.StatusTooManyRequests,
			state: func() *retryState {
				return &retryState{rateLimitRetries: 3, rateLimitDeadline: time.Now().Add(time.Minute)}
			},
			min: 4 * time.Second, max: 8 * time.Second,
		},
		"caps a backoff wait without Retry-After": {
			status: http.StatusTooManyRequests,
			state: func() *retryState {
				return &retryState{rateLimitRetries: 10, rateLimitDeadline: time.Now().Add(time.Minute)}
			},
			min: rateLimitBackoffMax / 2, max: rateLimitBackoffMax,
		},
		"negative Retry-After falls back to backoff": {
			status: http.StatusTooManyRequests, retryAfter: "-5",
			min: rateLimitBackoffMin / 2, max: rateLimitBackoffMin,
		},
		"invalid Retry-After falls back to backoff": {
			status: http.StatusTooManyRequests, retryAfter: "not-a-number",
			min: rateLimitBackoffMin / 2, max: rateLimitBackoffMin,
		},
		"backoff waits no longer than the budget left": {
			status: http.StatusTooManyRequests,
			state: func() *retryState {
				return &retryState{rateLimitRetries: 10, rateLimitDeadline: time.Now().Add(3 * time.Second)}
			},
			min: 2 * time.Second, max: 3 * time.Second,
		},
		// Retries after 429s don't make the waits after a 5xx or a transport error longer.
		"5xx backoff counts only transient retries": {
			status: http.StatusBadGateway,
			state:  func() *retryState { return &retryState{rateLimitRetries: 10} },
			min:    transientBackoffMin, max: transientBackoffMax,
		},
		"transport error backoff counts only transient retries": {
			state: func() *retryState { return &retryState{rateLimitRetries: 10} },
			min:   transientBackoffMin, max: transientBackoffMax,
		},
		"transport error backoff grows with the transient retries": {
			state: func() *retryState { return &retryState{transientRetries: 2, rateLimitRetries: 10} },
			min:   3 * transientBackoffMin, max: 3 * transientBackoffMax,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			state := &retryState{}
			if tt.state != nil {
				state = tt.state()
			}
			state.method = http.MethodGet
			var resp *http.Response
			var err error
			if tt.status == 0 {
				err = &url.Error{Op: "Get", URL: "http://example.com", Err: io.EOF}
			} else {
				resp = &http.Response{
					StatusCode: tt.status,
					Header:     http.Header{},
					Request:    httptest.NewRequest(http.MethodGet, "http://example.com", nil),
				}
				if tt.retryAfter != "" {
					resp.Header.Set("Retry-After", tt.retryAfter)
				}
			}

			if retry, _ := state.retryPolicy(context.Background(), resp, err); !retry {
				t.Fatal("expected a retry")
			}
			// retryablehttp passes its own wait limits and its count of every retry of the call. The wait must not
			// depend on them.
			wait := state.retryBackoff(time.Hour, time.Hour, 20, resp)
			assertDurationInRange(t, wait, tt.min, tt.max)
		})
	}
}

// The status is 503 because it's the only status reaching cappedJitterBackoff whose Retry-After retryablehttp
// honours: 429s go to rateLimitBackoff, and their Retry-After cases are in TestRetryBackoff.
func TestCappedJitterBackoff_503UsesRetryAfter(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header:     http.Header{"Retry-After": {"3"}},
	}

	wait := cappedJitterBackoff(0, resp)
	if wait != 3*time.Second {
		t.Fatalf("expected Retry-After wait of 3s, got %s", wait)
	}
}

// The status is 503 because it's the only status reaching cappedJitterBackoff whose Retry-After retryablehttp
// honours: 429s go to rateLimitBackoff, and their Retry-After cases are in TestRetryBackoff.
func TestCappedJitterBackoff_CapsLargeRetryAfter(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header:     http.Header{"Retry-After": {"120"}},
	}

	wait := cappedJitterBackoff(0, resp)
	if wait != maxRetryAfterWait {
		t.Fatalf("expected capped wait of %s, got %s", maxRetryAfterWait, wait)
	}
}

// The status is 503 because it's the only status reaching cappedJitterBackoff whose Retry-After retryablehttp
// honours: 429s go to rateLimitBackoff, and their Retry-After cases are in TestRetryBackoff.
func TestCappedJitterBackoff_InvalidRetryAfterFallsBackToJitter(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header:     http.Header{"Retry-After": {"not-a-number"}},
	}

	wait := cappedJitterBackoff(0, resp)
	assertDurationInRange(t, wait, 500*time.Millisecond, 1500*time.Millisecond)
}

func TestCappedJitterBackoff_NonRateLimitedStatusIgnoresRetryAfter(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusBadGateway,
		Header:     http.Header{"Retry-After": {"120"}},
	}

	wait := cappedJitterBackoff(0, resp)
	assertDurationInRange(t, wait, 500*time.Millisecond, 1500*time.Millisecond)
}

func TestCappedJitterBackoff_AttemptScalingFallbackRange(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusBadGateway}

	wait := cappedJitterBackoff(2, resp)
	assertDurationInRange(t, wait, 1500*time.Millisecond, 4500*time.Millisecond)
}

func assertDurationInRange(t *testing.T, got, minWait, maxWait time.Duration) {
	t.Helper()

	if got < minWait || got > maxWait {
		t.Fatalf("expected duration in range [%s, %s], got %s", minWait, maxWait, got)
	}
}
