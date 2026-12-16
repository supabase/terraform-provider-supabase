package acctest

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// SweepMinAgeEnvVar names the environment variable that sets how old a project must be before a
// sweeper deletes it. Unset, a sweeper deletes matching projects of any age.
const SweepMinAgeEnvVar = "ACC_TEST_SWEEP_MIN_AGE"

// SweepMinAge returns the minimum age of the projects that sweepers delete, read from
// ACC_TEST_SWEEP_MIN_AGE as a Go duration such as "4h". It returns zero when the variable is unset or
// blank, and an error when it is not a positive duration, so a typo cannot widen a sweep.
func SweepMinAge() (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(SweepMinAgeEnvVar))
	if value == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", SweepMinAgeEnvVar, value, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid %s %q: must be greater than zero", SweepMinAgeEnvVar, value)
	}
	return d, nil
}
