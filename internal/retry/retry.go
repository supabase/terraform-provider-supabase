// Package retry sends an API call again when it fails with an error that is known to be transient.
//
// The provider's HTTP client already retries rate limits, and GETs that fail with a timeout or a 5xx. Use this package
// for the errors the client can't know are safe to repeat: a write that the API rejects with a specific message
// that goes away on its own, such as a permission that hasn't taken effect yet.
package retry

import (
	"context"
	"strings"
	"time"

	sdkretry "github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
)

// WhenErrMessageContains calls fn until it returns nil, returns an error whose text contains none of messages, or
// timeout passes. The match ignores case, so pass the stable part of each API message, without IDs or other values
// that vary. It returns nil on success, and otherwise the last error fn returned, unwrapped, so errors.Is and
// errors.As still work on it. If fn never returned an error, which happens only when ctx is done before the first
// call, it returns the wait's error.
//
// Retry only errors that mean the request had no effect. A write that failed any other way may have taken effect, so
// sending it again could do it twice.
func WhenErrMessageContains(ctx context.Context, timeout time.Duration, fn func() error, messages ...string) error {
	return sdkretry.RetryContext(ctx, timeout, func() *sdkretry.RetryError {
		err := fn()
		switch {
		case err == nil:
			return nil
		case containsAny(err.Error(), messages):
			return sdkretry.RetryableError(err)
		default:
			return sdkretry.NonRetryableError(err)
		}
	})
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
