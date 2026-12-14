package acctest

import (
	"regexp"
	"strings"
	"testing"
)

func TestRandomName(t *testing.T) {
	tests := map[string]struct {
		runID   string
		pattern string
	}{
		"without a run ID": {"", `^acc-test-[0-9a-f]{12}$`},
		"with a run ID":    {"123-1", `^acc-test-123-1-[0-9a-f]{12}$`},
		"blank run ID":     {"  ", `^acc-test-[0-9a-f]{12}$`},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv(RunIDEnvVar, tt.runID)

			got := RandomName()
			if !regexp.MustCompile(tt.pattern).MatchString(got) {
				t.Errorf("RandomName() = %q, want a match for %s", got, tt.pattern)
			}
		})
	}
}

func TestSweepPrefix(t *testing.T) {
	tests := map[string]struct {
		runID string
		want  string
	}{
		"without a run ID": {"", "acc-test-"},
		"with a run ID":    {"123-1", "acc-test-123-1-"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv(RunIDEnvVar, tt.runID)

			if got := SweepPrefix(); got != tt.want {
				t.Errorf("SweepPrefix() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSweepPrefixMatchesOnlyOwnRun checks that a sweeper for one run never matches the names of
// another, even when one run ID starts with the other.
func TestSweepPrefixMatchesOnlyOwnRun(t *testing.T) {
	t.Setenv(RunIDEnvVar, "123-1")
	own := RandomName()

	t.Setenv(RunIDEnvVar, "123-10")
	other := RandomName()
	laterAttempt := SweepPrefix()

	t.Setenv(RunIDEnvVar, "123-1")
	prefix := SweepPrefix()

	if !strings.HasPrefix(own, prefix) {
		t.Errorf("%q should match prefix %q", own, prefix)
	}
	if strings.HasPrefix(other, prefix) {
		t.Errorf("%q should not match prefix %q", other, prefix)
	}
	if strings.HasPrefix(own, laterAttempt) {
		t.Errorf("%q should not match prefix %q", own, laterAttempt)
	}
}
