package acctest

import (
	"testing"
	"time"
)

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
