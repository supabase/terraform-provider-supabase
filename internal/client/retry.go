package client

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// DefaultAPIEndpoint is the Management API endpoint used when none is configured.
const DefaultAPIEndpoint = "https://api.supabase.com"

// retryState decides the retries of one call to the API, and how long to wait before each. retryStateTransport makes
// one for each call and gives retryablehttp its methods as callbacks.
type retryState struct {
	// method is the HTTP method of the request as sent. After a redirect, the response can be for another method.
	method string
	// transientRetries counts retries of a GET after a timeout, a 5xx or a transport error.
	transientRetries int
	// rateLimitRetries counts retries after a 429.
	rateLimitRetries int
	// rateLimitDeadline is when to stop retrying 429s. It's set at the first 429.
	rateLimitDeadline time.Time
	// wait is how long to wait before the next attempt. retryPolicy sets it whenever it decides to retry.
	wait time.Duration
}

const (
	// maxTransientRetries is how many times a GET is retried after a timeout, a 5xx or a transport error.
	maxTransientRetries = 3
	// transientBackoffMin and transientBackoffMax bound the jitter of the wait before the first of those retries.
	// The wait before each later one is as many times longer.
	transientBackoffMin = 500 * time.Millisecond
	transientBackoffMax = 1500 * time.Millisecond
	// maxRetryAfterWait caps the Retry-After of a 503, so refresh doesn't stall for too long.
	maxRetryAfterWait = 10 * time.Second
	// rateLimitRetryBudget is how long a request that gets 429s is retried for, counted from the first 429.
	// Applies run unattended in CI, where a slower run is better than a failed one.
	rateLimitRetryBudget = 120 * time.Second
	// minRateLimitWait is the shortest wait for a 429 with Retry-After: a Retry-After of 0 doesn't say how long to wait.
	minRateLimitWait = 300 * time.Millisecond
	// maxRateLimitWait caps one wait for a 429 with Retry-After. The API's rate limit window is 60 seconds.
	maxRateLimitWait = 60 * time.Second
	// rateLimitBackoffMin and rateLimitBackoffMax bound the exponential backoff for a 429 without Retry-After,
	// which the API sends for its per-endpoint cooldowns.
	rateLimitBackoffMin = 1 * time.Second
	rateLimitBackoffMax = 30 * time.Second
	// maxRetries is retryablehttp's limit on the retries of one call, which counts 429s and other failures together.
	// retryPolicy decides when to stop. This is the most retries it can ask for, a 429 every minRateLimitWait of the
	// budget and the transient retries, so the limit only stops a call if retryPolicy fails to.
	maxRetries = int(rateLimitRetryBudget/minRateLimitWait) + maxTransientRetries
)

// retryStateTransport sends each call through retryablehttp with a retryState of its own, shared by all its retries.
// retryablehttp's callbacks belong to its client, and its backoff callback gets neither the call's context nor, after
// a transport error, a response. A client for each call is how both callbacks always reach the call's state.
type retryStateTransport struct {
	// client sends every attempt, so calls share its connections.
	client *http.Client
}

// RoundTrip sends one API call, retries included. It makes the call's retryState, and a retryablehttp client whose
// CheckRetry and Backoff are that state's methods, so each decision sees only this call's counters and deadline. The
// client is discarded after the call; the connections stay in t.client, which every call shares.
func (t retryStateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	state := &retryState{method: req.Method}
	retrying := retryablehttp.RoundTripper{Client: &retryablehttp.Client{
		HTTPClient:   t.client,
		RetryMax:     maxRetries,
		CheckRetry:   state.retryPolicy,
		Backoff:      state.retryBackoff,
		ErrorHandler: retryablehttp.PassthroughErrorHandler,
	}}
	return retrying.RoundTrip(req)
}

// retryPolicy retries any request that gets a 429: the API rejects it before doing anything, so it's safe to send
// again. It retries only GETs after a 408, a 500, 502, 503 or 504, or a transport error that retryablehttp considers
// recoverable, because a write may already have taken effect. When it retries, it also sets the wait, so the decision
// and its timing come from the same counts.
func (state *retryState) retryPolicy(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if ctx.Err() != nil {
		// A response arrived, return nil so the body reaches the caller.
		// Returning ctx.Err() causes the generated helpers to discard it.
		if resp != nil {
			return false, nil
		}
		return false, ctx.Err()
	}

	// A write that was redirected to another method, such as a POST answered with 303 See Other, has taken effect.
	if state.method != http.MethodGet && resp != nil && resp.Request != nil && resp.Request.Method != state.method {
		return false, nil
	}

	if err == nil && resp.StatusCode == http.StatusTooManyRequests {
		if !rateLimitRetryPolicy(state) {
			return false, nil
		}
		state.rateLimitRetries++
		state.wait = rateLimitBackoff(state, resp)
		state.logRetry(ctx, state.rateLimitRetries, resp, nil)
		return true, nil
	}

	if state.method != http.MethodGet || state.transientRetries >= maxTransientRetries {
		return false, nil
	}
	retry, checkErr := transientRetryPolicy(ctx, resp, err)
	if retry {
		// 429s and other failures back off separately, each counting only its own retries.
		state.wait = cappedJitterBackoff(state.transientRetries, resp)
		state.transientRetries++
		state.logRetry(ctx, state.transientRetries, resp, err)
	}
	return retry, checkErr
}

// retryBackoff returns the wait that retryPolicy set. It uses none of what retryablehttp passes: the attempt number
// counts every retry of the call, whatever it followed, and there's no response after a transport error.
func (state *retryState) retryBackoff(_, _ time.Duration, _ int, _ *http.Response) time.Duration {
	return state.wait
}

// logRetry logs a retry at Debug, as the AWS, Google, AzureRM and Datadog providers log theirs. attempt is the retry's
// number among the call's retries of the same kind: 429s, or other failures.
func (state *retryState) logRetry(ctx context.Context, attempt int, resp *http.Response, err error) {
	fields := map[string]any{"method": state.method, "attempt": attempt, "wait": state.wait.String()}
	if resp != nil {
		fields["status"] = resp.StatusCode
		if resp.Request != nil {
			fields["path"] = resp.Request.URL.Path
		}
	}
	if err != nil {
		fields["error"] = err.Error()
	}
	tflog.Debug(ctx, "Retrying Supabase API request", fields)
}

// rateLimitRetryPolicy reports whether to retry a 429: until rateLimitRetryBudget after the first 429. The wait
// before the last retry can run past that, when Retry-After asks for it.
func rateLimitRetryPolicy(state *retryState) bool {
	if state.rateLimitDeadline.IsZero() {
		state.rateLimitDeadline = time.Now().Add(rateLimitRetryBudget)
	}
	return time.Now().Before(state.rateLimitDeadline)
}

// transientRetryPolicy reports whether a GET should be retried after a transport error or a 408 or 5xx.
func transientRetryPolicy(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if err != nil {
		return retryablehttp.ErrorPropagatedRetryPolicy(ctx, nil, err)
	}

	switch resp.StatusCode {
	case http.StatusRequestTimeout,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true, nil
	}

	return false, nil
}

// rateLimitBackoff waits for Retry-After when the 429 has it, even past the rate limit deadline: the server says when
// it will accept the request. Otherwise it backs off exponentially with jitter, up to the deadline.
func rateLimitBackoff(state *retryState, resp *http.Response) time.Duration {
	if wait, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
		return min(max(wait, minRateLimitWait), maxRateLimitWait)
	}

	wait := rateLimitBackoffMax
	if attempt := state.rateLimitRetries - 1; attempt < 5 {
		wait = min(rateLimitBackoffMin<<max(attempt, 0), rateLimitBackoffMax)
	}
	// Wait between half and all of it, so clients rate-limited together don't retry together.
	wait = wait/2 + rand.N(wait/2+1) //nolint:gosec // G404: jitter for retry timing, not security
	if !state.rateLimitDeadline.IsZero() {
		wait = max(min(wait, time.Until(state.rateLimitDeadline)), 0)
	}
	return wait
}

// parseRetryAfter parses a Retry-After header, in seconds or as an HTTP date. It rejects negative seconds, and caps
// the result at maxRateLimitWait.
func parseRetryAfter(value string) (time.Duration, bool) {
	if value == "" {
		return 0, false
	}
	seconds, err := strconv.Atoi(value)
	if err == nil {
		if seconds < 0 {
			return 0, false
		}
		return min(time.Duration(min(seconds, math.MaxInt32))*time.Second, maxRateLimitWait), true
	}
	// A number of seconds too large for an int still asks for the longest wait.
	if errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(value, "-") {
		return maxRateLimitWait, true
	}
	if date, err := http.ParseTime(value); err == nil {
		return min(max(time.Until(date), 0), maxRateLimitWait), true
	}
	return 0, false
}

// cappedJitterBackoff returns the wait before a transient retry of a GET (after a 408 or 5xx), given how many came
// before it. 429s never reach it: retryPolicy sends them to rateLimitBackoff. Of the statuses it sees, retryablehttp
// honours Retry-After only on a 503, and that wait is capped so refresh does not stall for too long.
func cappedJitterBackoff(attemptNum int, resp *http.Response) time.Duration {
	wait := retryablehttp.RateLimitLinearJitterBackoff(transientBackoffMin, transientBackoffMax, attemptNum, resp)
	if wait > maxRetryAfterWait {
		return maxRetryAfterWait
	}
	return wait
}

// NewRetryableClient returns an HTTP client for the Management API that retries rate-limited calls, and GETs that
// fail with a timeout, a 5xx or a transport error. A nil base gets a connection pool of its own.
func NewRetryableClient(base *http.Client) *http.Client {
	if base == nil {
		// retryablehttp's default: a client with a connection pool of its own.
		base = retryablehttp.NewClient().HTTPClient
	}
	return &http.Client{Transport: retryStateTransport{client: base}}
}
