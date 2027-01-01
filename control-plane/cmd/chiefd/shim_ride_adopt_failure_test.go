package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// SPEC-044 CDT-840 AC1/AC3: the 2026-12-15 upgrade incident, reproduced on a test
// unit with fixture runs — never the live dev-team-chiefd unit, never the live
// run.db. A restarted chiefd's adoption reaches its own bookkeeping leg, that leg
// fails, and the runner it reattached must survive: an adoption ends nothing it
// did not spawn. The pass must also name the run in its report — the 2026-12-15
// pass reported CDT-828 and CDT-742-r3 as "taken" from their claim rows alone,
// and "taken" is the bucket that writes no report line (SPEC-044 S1).
//
// Hermetic by the CDT-832 AC2 rule: the fixture MROOT is a temp root, the chiefds
// are the test binary's own helper mode on a free loopback address, and the
// shims are the launcher's launches for the fixture runs — the systemd manager
// is the fixture's stand-in (fixtureSystemdRun), so the walk needs no scoped
// host and skips nowhere. The lane is serial by construction, as SPEC-051
// requires of the live-process tests.
func TestAdoptionFailureLeavesTheShimRiderRunning(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	const marks = 400
	const runID = "AF1"

	t.Setenv(journal.EnvMROOT, dir)
	// The takeover's clock: each chiefd's lease, and the seeded one, expires two
	// seconds after its last heartbeat, so build B reaches the adoption inside
	// the fixture's turn.
	t.Setenv("DEVTEAM_STALL_LIMIT", "2")
	launcher := &shim.Launcher{Bin: shimBinary(t), SystemdRun: fixtureSystemdRun(t)}

	eng := openStreamJournal(t, db)
	hostCLI := writeRideHostNamed(t, dir, "claude")
	logPath := filepath.Join(dir, runID+".log")
	conn, err := launcher.Launch(shim.Spec{
		RunID:   runID,
		Command: hostCLI,
		Dir:     dir,
		Env: []string{
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			fmt.Sprintf("RIDE_LOG=%s", logPath),
			fmt.Sprintf("RIDE_MARKS=%d", marks),
			"RIDE_DELAY=0.2",
		},
	})
	if err != nil {
		t.Fatalf("launch the shim of run %s: %v", runID, err)
	}
	t.Cleanup(func() {
		_, _ = shim.NewClient(conn.Path()).Stop(2 * time.Second)
		shim.RemoveRunDir(runID)
	})
	rep, err := conn.Status()
	if err != nil {
		t.Fatalf("status of the shim of run %s: %v", runID, err)
	}
	if !rep.Running {
		t.Fatalf("the shim of run %s reports an exited runner (code %d)", runID, rep.Code)
	}
	runnerPID := rep.PID
	seedRideRun(t, eng, runID, "node-agent-4242", hostCLI)

	rideEnv := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=" + shimBinary(t),
		"DEVTEAM_STALL_LIMIT=2",
	}
	addr := freeLoopbackAddr(t)

	// Build A adopts the rider, so its record of the run is the live one.
	first := startChiefdWithEnv(t, dir, db, addr, "build-a", rideEnv...)
	waitForStint(t, eng, runID, "adopted attempt 1", 1, 60*time.Second)
	waitForRideMarks(t, logPath, 3, 30*time.Second)
	before := countRideMarks(t, logPath)
	assertRidePID(t, logPath, runnerPID)
	stopChiefd(t, first, chiefdWait)

	// The leg build B cannot complete: the run store accepts no new record, so
	// the adoption fails on its own pidfile write — after the claim row landed
	// and after it reattached the live shim. This is the shape the 2026-12-15
	// upgrade reached for CDT-828 and CDT-742-r3: claim, then a failed leg. The
	// pid record lives in `.claude/runs/agent` (agent.agentRunsRelPath); the
	// injection closes that write for every uid, so it holds under the root of
	// the G-02 CI container as well as a dev user (SPEC-044 CDT-850 AC5).
	closeAdoptionRecordLeg(t, dir)

	second := startChiefdWithEnv(t, dir, db, addr, "build-b", rideEnv...)
	outPath := filepath.Join(dir, "chiefd-build-b.out")
	errPath := filepath.Join(dir, "chiefd-build-b.err")
	// The takeover reached the run: its claim row lands, and the leg's note names
	// the failure. The note is what the 2026-12-15 incident never wrote.
	note := "the adoption of run " + runID + " failed to record the adopted runner"
	if !waitForFileContains(t, errPath, note, upgradeRideWindow) {
		t.Errorf("build B never named the failed adoption leg on its diagnostics: stdout:%s\nstderr:%s",
			tailFile(t, outPath), tailFile(t, errPath))
	}
	// The report line names the run in a bucket the operator reads: a claim row
	// is not a takeover.
	reported := waitForAnyFileContains(t, outPath, []string{
		"takeover refused: run " + runID,
		"takeover unconfirmed: run " + runID,
	}, upgradeRideWindow)
	if reported == "" {
		t.Errorf("build B's takeover pass swallowed run %s: no refused or unconfirmed report "+
			"line names it: stdout:%s\nstderr:%s", runID, tailFile(t, outPath), tailFile(t, errPath))
	}

	// AC1: the rider survives its own adoption. The shim answers for the runner
	// it owns, on the pid it launched, and the turn keeps writing.
	deadline := time.Now().Add(upgradeRideWindow)
	for {
		rep, err := shim.NewClient(conn.Path()).Status()
		if err != nil {
			t.Fatalf("the shim of run %s answered nothing after the failed adoption: %v — "+
				"the takeover ended its scope", runID, err)
		}
		if !rep.Running {
			t.Fatalf("the takeover ended the shim scope of run %s: its shim reports an exited "+
				"runner (code %d) on pid %d, want the runner it launched (pid %d) running",
				runID, rep.Code, rep.PID, runnerPID)
		}
		if rep.PID != runnerPID {
			t.Fatalf("run %s rides pid %d after the failed adoption, want its own pid %d",
				runID, rep.PID, runnerPID)
		}
		if grew := countRideMarks(t, logPath); grew > before {
			assertRidePID(t, logPath, runnerPID)
			t.Logf("run %s survived build B's failed adoption on pid %d: %d markers before, "+
				"%d after", runID, runnerPID, before, grew)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s wrote %d markers before the adoption and %d after: the turn "+
				"stopped (SPEC-044 CDT-840 AC1)", runID, before, countRideMarks(t, logPath))
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The stop signal the takeover never owns: no kill effect, no halt row.
	if n := countEffect(t, eng, runID, agent.EffectKill); n != 0 {
		t.Errorf("run %s carries %d %s rows, want none: a failed adoption stopped the runner "+
			"it reattached", runID, n, agent.EffectKill)
	}
	if n := countKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("run %s carries %d run_halted rows, want none (SPEC-044 M8/AC15)", runID, n)
	}
	if n := countEffectIntents(t, eng, runID, agent.EffectStart); n != 1 {
		t.Errorf("run %s carries %d %s intents, want the seed's one: the adoption's failure "+
			"re-spawned the run", runID, n, agent.EffectStart)
	}

	stopChiefd(t, second, chiefdWait)
	// The runner outlives build B's shutdown the way an adopted run does.
	rep, err = shim.NewClient(conn.Path()).Status()
	if err != nil {
		t.Fatalf("the shim of run %s answered nothing after build B's shutdown: %v", runID, err)
	}
	if !rep.Running || rep.PID != runnerPID {
		t.Fatalf("build B's shutdown left run %s on pid %d (running %t), want its own pid %d",
			runID, rep.PID, rep.Running, runnerPID)
	}
}

// closeAdoptionRecordLeg closes the adoption's record leg — the pid record
// agent.writePIDRecord lands in `.claude/runs/agent` — to every writer, root
// included. Permission bits are not enough: the `control-plane` CI job runs
// `go test ./...` as UID 0 in the pinned G-02 image and UID 0 writes straight
// through 0o500, which is the CDT-850 CI failure (SPEC-044 CDT-850 AC5). The
// path shape defeats it: the record directory is replaced by a symlink whose
// target does not exist, so writePIDRecord's MkdirAll answers EEXIST and its
// CreateTemp answers ENOENT for every uid. Nothing else moves: the shim
// reattach leg dials `.claude/runs/shim/<run>/shim.sock`, and readPIDFile
// answers ENOENT — a missing record, the adoption's "no live supervisor" case.
//
// The two probes are the fail-fast (SPEC-044 CDT-850 AC5): they prove from this
// process that the leg cannot land, so a fixture whose injection did not hold
// fails here in milliseconds instead of waiting out the takeover window.
func closeAdoptionRecordLeg(t *testing.T, dir string) {
	t.Helper()
	runs := filepath.Join(dir, ".claude", "runs", "agent")
	if err := os.RemoveAll(runs); err != nil {
		t.Fatalf("remove the pid-record dir %s: %v", runs, err)
	}
	if err := os.Symlink(filepath.Join(dir, "pid-record-store-gone"), runs); err != nil {
		t.Fatalf("close %s to writes: %v", runs, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runs) })
	if err := os.MkdirAll(runs, 0o755); err == nil {
		t.Fatalf("the adoption record leg is still open: mkdir %s succeeded under uid %d — the "+
			"fixture cannot inject the leg failure (SPEC-044 CDT-850 AC5)", runs, os.Getuid())
	}
	f, err := os.OpenFile(filepath.Join(runs, "probe.pid"),
		os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err == nil {
		_ = f.Close()
		t.Fatalf("the adoption record leg is still open: a pid record write landed under %s "+
			"under uid %d — the fixture cannot inject the leg failure (SPEC-044 CDT-850 AC5)",
			runs, os.Getuid())
	}
}

// waitForFileContains blocks until a growing log file carries a substring. The
// bound is a failure, never a hang.
func waitForFileContains(t *testing.T, path, needle string, bound time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		if strings.Contains(readFileOrEmpty(t, path), needle) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitForAnyFileContains blocks until a growing log file carries any of needles,
// and answers the needle it found.
func waitForAnyFileContains(t *testing.T, path string, needles []string,
	bound time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		text := readFileOrEmpty(t, path)
		for _, n := range needles {
			if strings.Contains(text, n) {
				return n
			}
		}
		if time.Now().After(deadline) {
			return ""
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func readFileOrEmpty(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(raw)
}

// tailFile answers the last lines of a log for a failure message.
func tailFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("(%s unreadable: %v)", path, err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return "\n" + strings.Join(lines, "\n")
}
