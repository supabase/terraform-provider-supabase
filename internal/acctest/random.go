package acctest

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	NamePrefix = "acc-test"

	// RunIDEnvVar names the environment variable that ties test resources to one test run. CI sets
	// it so a cleanup step can delete the projects of its own run without touching other runs.
	RunIDEnvVar = "ACC_TEST_RUN_ID"
)

// RandomName returns a random resource name prefixed with "acc-test",
// e.g. "acc-test-1a2b3c4d5e6f". When ACC_TEST_RUN_ID is set, the run ID follows the
// prefix, e.g. "acc-test-123-1-1a2b3c4d5e6f".
func RandomName() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return runPrefix() + hex.EncodeToString(b)
}

// SweepPrefix returns the name prefix that sweepers delete. It is "acc-test-" unless
// ACC_TEST_RUN_ID is set, in which case it is the prefix that RandomName uses for that run.
func SweepPrefix() string {
	return runPrefix()
}

// runPrefix returns the start of every name that RandomName produces, including the dash before
// the random part. The dash after the run ID keeps one run's prefix from matching another's.
func runPrefix() string {
	if id := runID(); id != "" {
		return NamePrefix + "-" + id + "-"
	}
	return NamePrefix + "-"
}

func runID() string {
	return strings.TrimSpace(os.Getenv(RunIDEnvVar))
}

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
