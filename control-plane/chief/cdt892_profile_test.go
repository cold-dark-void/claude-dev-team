package chief

import (
	"context"
	"os"
	"path/filepath"
	"runtime/pprof"
	"testing"
	"time"
)

// The AC7 profiling harness (SPEC-062 ### CDT-892 AC7).
//
// The 2026-12-21 incident (chiefd 0.9.59, v2.10.16, 48 runs, 3 active) burned
// about 2 cores between requests because every GET /v1/runs and GET /v1/halts
// re-folded every row. This test runs the incident-shape journal (the same
// generator the read-cost proofs use: ≥48 runs, 3 active, three deep
// progress-heavy runs) under repeated 20-request /v1/runs and /v1/halts loops
// for a full 30 s inside a Go pprof CPU profile.
//
// The profile is the driver's reading, never a repo artifact: it is written
// only when CDT892_CPUPROFILE names an absolute path under $TMPDIR, and unset
// the test skips, so `go test ./...` never writes a profile into the tree
// (SPEC-062 AC9: no profile file is committed). The driver reads it with
// `go tool pprof -top <path>`; the post-change summary is what names the hot
// path the profile showed.

// cdt892ProfileSeconds is AC7's profile duration.
const cdt892ProfileSeconds = 30

func TestCDT892CPUProfile(t *testing.T) {
	path := os.Getenv("CDT892_CPUPROFILE")
	if path == "" {
		t.Skip("CDT892_CPUPROFILE is unset: the profile is the driver's reading")
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("CDT892_CPUPROFILE must be an absolute path under $TMPDIR, got %q", path)
	}

	// AC7's shape: the incident journal at 3 active runs — 60 runs (≥48), three
	// deep progress-heavy runs, exactly 3 left running. The source is the AC1
	// seam: the copy CDT892_RUN_DB names when it names one, the generated
	// incident shape when it does not.
	h := newCDT892Harness(t, cdt892ReadIncident)
	ctx := context.Background()
	if _, err := h.chef.Details(ctx); err != nil {
		t.Fatalf("warm the board read: %v", err)
	}
	if _, err := h.chef.Halts(ctx); err != nil {
		t.Fatalf("warm the halts read: %v", err)
	}

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := pprof.StartCPUProfile(f); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(cdt892ProfileSeconds * time.Second)
	rounds := 0
	for time.Now().Before(deadline) {
		// A round is the AC7 shape: 20 GET /v1/runs and 20 GET /v1/halts.
		for i := 0; i < 20; i++ {
			h.warmGet("/v1/runs")
		}
		for i := 0; i < 20; i++ {
			h.warmHaltRows()
		}
		rounds++
	}
	pprof.StopCPUProfile()
	t.Logf("CPU profile written to %s over %d rounds of 20 /v1/runs + 20 /v1/halts "+
		"in %ds", path, rounds, cdt892ProfileSeconds)
}
