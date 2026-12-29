package testutil

import (
	"testing"
	"time"
)

// WaitsForWithin polls until cond or bound, optionally naming the last readings.
func WaitsForWithin(t *testing.T, what string, bound time.Duration, cond func() bool, last func() string) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			if last == nil {
				t.Fatalf("timed out waiting for %s", what)
			}
			t.Fatalf("timed out waiting for %s: %s", what, last())
		}
		time.Sleep(25 * time.Millisecond)
	}
}
