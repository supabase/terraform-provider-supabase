package retry

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

const permissionMessage = "missing required permission"

var (
	errTransient = errors.New(`unable to delete project, got status 403: {"message":"Missing required permission(s): project_admin_write"}`)
	errFatal     = errors.New("boom")
)

func TestWhenErrMessageContains(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		messages  []string // Defaults to permissionMessage alone.
		results   []error  // Results of successive calls; the last one repeats.
		timeout   time.Duration
		wantCalls int32 // Exact number of calls; 0 means at least two.
		wantErr   error
	}{
		"succeeds on first call": {
			results:   []error{nil},
			wantCalls: 1,
		},
		"retries until success": {
			results:   []error{errTransient, errTransient, nil},
			wantCalls: 3,
		},
		"match ignores case": {
			messages:  []string{"MISSING REQUIRED PERMISSION"},
			results:   []error{errTransient, nil},
			wantCalls: 2,
		},
		"matches any message": {
			messages:  []string{"not ready for deletion", permissionMessage},
			results:   []error{errTransient, nil},
			wantCalls: 2,
		},
		"no messages retries nothing": {
			messages:  []string{},
			results:   []error{errTransient},
			wantCalls: 1,
			wantErr:   errTransient,
		},
		"stops at error without message": {
			results:   []error{errFatal},
			wantCalls: 1,
			wantErr:   errFatal,
		},
		"stops at error without message after retrying": {
			results:   []error{errTransient, errFatal},
			wantCalls: 2,
			wantErr:   errFatal,
		},
		"returns last error after timeout": {
			results: []error{errTransient},
			timeout: 1200 * time.Millisecond,
			wantErr: errTransient,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			messages := tc.messages
			if messages == nil {
				messages = []string{permissionMessage}
			}
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Minute
			}
			// fn runs on RetryContext's goroutine, so the count is atomic.
			var calls atomic.Int32
			err := WhenErrMessageContains(t.Context(), timeout, func(context.Context) error {
				call := int(calls.Add(1)) - 1
				return tc.results[min(call, len(tc.results)-1)]
			}, messages...)

			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want %v", err, tc.wantErr)
			}
			got := calls.Load()
			if tc.wantCalls > 0 && got != tc.wantCalls {
				t.Errorf("calls = %d, want %d", got, tc.wantCalls)
			}
			if tc.wantCalls == 0 && got < 2 {
				t.Errorf("calls = %d, want at least 2", got)
			}
		})
	}
}

func TestWhenErrMessageContains_cancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	var calls atomic.Int32
	err := WhenErrMessageContains(ctx, time.Minute, func(context.Context) error {
		calls.Add(1)
		return nil
	}, permissionMessage)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want %v", err, context.Canceled)
	}
	// Leave time for a call RetryContext might start late, which the check in WhenErrMessageContains prevents.
	time.Sleep(50 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Errorf("calls = %d, want 0", got)
	}
}

// A call still in flight at the deadline is cancelled instead of being left running, and the error returned is the
// last one that was retried, not the cancelled call's context error.
func TestWhenErrMessageContains_deadlineCancelsCallInFlight(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	inFlightDone := make(chan struct{})
	err := WhenErrMessageContains(t.Context(), 1200*time.Millisecond, func(ctx context.Context) error {
		if calls.Add(1) == 1 {
			return errTransient
		}
		// Stands in for an API call that is still running at the deadline.
		defer close(inFlightDone)
		<-ctx.Done()
		return ctx.Err()
	}, permissionMessage)

	if !errors.Is(err, errTransient) {
		t.Errorf("error = %v, want %v", err, errTransient)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}
	select {
	case <-inFlightDone:
	case <-time.After(2 * time.Second):
		t.Error("the call in flight at the deadline is still running")
	}
}

// The context fn gets ends when WhenErrMessageContains returns, so nothing fn started outlives it.
func TestWhenErrMessageContains_contextEndsOnReturn(t *testing.T) {
	t.Parallel()

	var fnCtx atomic.Pointer[context.Context]
	err := WhenErrMessageContains(t.Context(), time.Minute, func(ctx context.Context) error {
		fnCtx.Store(&ctx)
		return nil
	}, permissionMessage)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	ctx := fnCtx.Load()
	if ctx == nil {
		t.Fatal("fn was not called")
	}
	if (*ctx).Err() == nil {
		t.Error("fn's context is still live after WhenErrMessageContains returned")
	}
}
