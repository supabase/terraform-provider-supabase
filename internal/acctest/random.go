package acctest

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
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

// SweepPrefix returns the name prefix that sweepers delete. It is "acc-test" unless
// ACC_TEST_RUN_ID is set, in which case it is the prefix that RandomName uses for that run.
func SweepPrefix() string {
	if id := runID(); id != "" {
		return runPrefix()
	}
	return NamePrefix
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
