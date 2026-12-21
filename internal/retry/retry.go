// Package retry sends an API call again when it fails with an error that is known to be transient.
//
// The provider's HTTP client already retries rate limits, and GETs that fail with a timeout or a 5xx. Use this package
// for the errors the client can't know are safe to repeat: a write that the API rejects with a specific message
// that goes away on its own, such as a permission that hasn't taken effect yet.
package retry

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	sdkretry "github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
)

// WhenErrMessageContains calls fn until it returns nil, returns an error whose text contains none of messages, or
// timeout passes. The match ignores case, so pass the stable part of each API message, without IDs or other values
// that vary. It returns nil on success, and otherwise the last error fn returned, unwrapped, so errors.Is and
// errors.As still work on it. If fn never returned an error, which happens only when ctx is done before the first
// call, it returns the wait's error.
//
// fn must make its API calls with the context it's given. That context ends at the deadline and when this function
// returns, so a call still in flight is cancelled rather than left running after the caller has been told it failed.
// A call cancelled at the deadline fails with the context's error, so in that case this function returns the last
// error that was retried instead, which says why the call never succeeded.
//
// Retry a write only when the error means the request had no effect, or when the write leaves the same result however
// many times it is sent, such as setting a value. A write that failed any other way may have taken effect, so sending
// it again could do it twice.
func WhenErrMessageContains(ctx context.Context, timeout time.Duration, fn func(ctx context.Context) error, messages ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// RetryContext calls fn from a goroutine of its own, so the last retried error is shared under a lock.
	var mu sync.Mutex
	var lastRetried error

	err := sdkretry.RetryContext(ctx, timeout, func() *sdkretry.RetryError {
		// RetryContext can start a call after ctx is done. Checking here means no call starts once this function has
		// returned, because ctx is always done by then.
		if err := ctx.Err(); err != nil {
			return sdkretry.NonRetryableError(err)
		}

		err := fn(ctx)
		switch {
		case err == nil:
			return nil
		case containsAny(err.Error(), messages):
			mu.Lock()
			lastRetried = err
			mu.Unlock()
			return sdkretry.RetryableError(err)
		default:
			return sdkretry.NonRetryableError(err)
		}
	})

	mu.Lock()
	defer mu.Unlock()
	if lastRetried != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return lastRetried
	}
	return err
}

// containsAny reports whether text contains any of messages, ignoring case.
func containsAny(text string, messages []string) bool {
	text = strings.ToLower(text)
	for _, message := range messages {
		if strings.Contains(text, strings.ToLower(message)) {
			return true
		}
	}
	return false
}
