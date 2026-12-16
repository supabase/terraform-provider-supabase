package retry

import (
	"context"
	"errors"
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
		wantCalls int // Exact number of calls; 0 means at least two.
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
			timeout: 700 * time.Millisecond,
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
			calls := 0
			err := WhenErrMessageContains(t.Context(), timeout, func() error {
				result := tc.results[min(calls, len(tc.results)-1)]
				calls++
				return result
			}, messages...)

			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantCalls > 0 && calls != tc.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tc.wantCalls)
			}
			if tc.wantCalls == 0 && calls < 2 {
				t.Errorf("calls = %d, want at least 2", calls)
			}
		})
	}
}

func TestWhenErrMessageContains_cancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	calls := 0
	err := WhenErrMessageContains(ctx, time.Minute, func() error {
		calls++
		return nil
	}, permissionMessage)
	if err == nil {
		t.Error("error = nil, want an error for the cancelled context")
	}
	if calls != 0 {
		t.Errorf("calls = %d, want 0", calls)
	}
}
