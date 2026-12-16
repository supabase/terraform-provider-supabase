package acctest

import (
	"regexp"
	"strings"
	"testing"
	"time"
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

func TestSweepMinAge(t *testing.T) {
	tests := map[string]struct {
		value   string
		want    time.Duration
		wantErr bool
	}{
		"unset":      {"", 0, false},
		"blank":      {"  ", 0, false},
		"hours":      {"4h", 4 * time.Hour, false},
		"mixed":      {"1h30m", 90 * time.Minute, false},
		"no unit":    {"4", 0, true},
		"not a time": {"soon", 0, true},
		"zero":       {"0s", 0, true},
		"negative":   {"-1h", 0, true},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv(SweepMinAgeEnvVar, tt.value)

			got, err := SweepMinAge()
			if (err != nil) != tt.wantErr {
				t.Fatalf("SweepMinAge() error = %v, wantErr %t", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("SweepMinAge() = %v, want %v", got, tt.want)
			}
		})
	}
}
