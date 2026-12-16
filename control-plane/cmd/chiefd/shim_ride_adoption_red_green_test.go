package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// The SPEC-044 CDT-840 AC3 red/green proof: reverting only the AC1 fix on the
// fixed build shows the takeover ending a rider's shim scope — the 2026-12-15
// incident shape, where the pass claimed the lease and no runner followed — and
// restoring it shows the adoption: the same shim scope, the same host session,
// the same attempt. Both arms run on the upgrade (A→B) and on the rollback
// (B→A).
//
// The pre-fix build is reproduced in-binary, not by reverting the tree. The
// seam is $DEVTEAM_CDT840_REVERT (agent.EnvTakeoverRevert): armed, the takeover
// confirms a taken run from its claim row alone (chief.takeoverConfirmed) and
// an adoption leg that cannot record the runner stops the runner it reattached
// (the pre-fix attachShim legs) — the two behaviors the incident rode, exactly
// as the pre-fix build had them. The seam is an environment variable, not a
// build tag or a fixture build, because the takeover's road runs inside the
// child chiefd the harness re-execs from this binary: one build carries both
// behaviors, the arms choose per child with one env entry, and no second
// module build exists. It is set by these arms and by no product path.
//
// Hermetic by the CDT-832 AC2 rule: a test unit and fixture runs — never the
// live dev-team-chiefd unit, never the live run.db. The two builds are two
// child chiefd processes on one journal, and the rider's shim is a real
// chief-shim process whose systemd manager is the fixture's stand-in
// (fixtureSystemdRun), so the proof needs no scoped host and skips nowhere.
// The CI lane that runs it is the `control-plane` job of
// .github/workflows/smoke.yml (ubuntu-latest, `go test ./...` in the pinned
// G-02 image): the container scopes no shim process and carries no systemd
// user session, and the proof passes there unchanged because the fixture
// stands in for systemd-run.
// The lane is serial by construction, as SPEC-051 requires of the
// live-process tests.
func TestTakeoverAdoptionRedGreen(t *testing.T) {
	t.Run("CDT-840 AC3 red: the upgrade takeover ends a rider's shim scope",
		testAdoptionRedGreenRed("RG-UP", "build-b", "upgrade"))
	t.Run("CDT-840 AC3 green: the upgrade takeover adopts the rider, same shim, same session, same attempt",
		testAdoptionRedGreenGreen("RG-UP", false))
	t.Run("CDT-840 AC3 red: the rollback takeover ends a rider's shim scope",
		testAdoptionRedGreenRed("RG-DOWN", "build-a-rolled-back", "rollback"))
	t.Run("CDT-840 AC3 green: the rollback takeover adopts the rider, same shim, same session, same attempt",
		testAdoptionRedGreenGreen("RG-DOWN", true))
}

// testAdoptionRedGreenRed builds one red arm: the rider rides a shim under the
// supervising build, the direction's chiefd restarts with the pre-fix seam
// armed and the run store closed to the adoption's own record leg, and the
// takeover ends the rider's scope — the observed end the incident named, with
// the claim row and none of the road behind it.
//
// direction names the road the arm proves ("upgrade" re-starts build B over
// build A's rider; "rollback" re-starts the rolled-back build A over build B's
// rider), and nextTag is the restart chiefd's harness tag.
func testAdoptionRedGreenRed(runID, nextTag, direction string) func(*testing.T) {
	return func(t *testing.T) {
		dir := rideRoot(t)
		db := filepath.Join(dir, "run.db")
		const marks = 500

		t.Setenv(journal.EnvMROOT, dir)
		// The takeover's clock: each chiefd's lease expires two seconds after
		// its last heartbeat, so the restart reaches the adoption inside the
		// fixture's turn.
		t.Setenv("DEVTEAM_STALL_LIMIT", "2")

		launcher := &shim.Launcher{Bin: shimBinary(t), SystemdRun: fixtureSystemdRun(t)}
		hostCLI := writeRideHostNamed(t, dir, "claude")
		logPath := filepath.Join(dir, runID+".log")
		conn, runnerPID := launchRider(t, launcher, dir, runID, hostCLI, logPath, marks)
		eng := openStreamJournal(t, db)
		seedRideRun(t, eng, runID, "node-agent-4242", hostCLI)

		// The supervising build adopts the rider first: the scope the restart
		// meets is one a chiefd supervises, the shape the incident's shims had.
		addr := freeLoopbackAddr(t)
		first := startChiefdWithEnv(t, dir, db, addr, "build-a", rideFixtureEnv(t, false)...)
		waitForStint(t, eng, runID, "adopted attempt 1", 1, 60*time.Second)
		waitForRideMarks(t, logPath, 3, 30*time.Second)
		stopChiefd(t, first, chiefdWait)

		// The record leg of the adoption cannot land: the run store accepts no
		// new record, so the reattached runner cannot be recorded after the
		// claim. This is the mechanical stand-in for the leg failure the
		// incident's build met after its own claim.
		runs := filepath.Join(dir, ".claude", "runs", "agent")
		if err := os.Chmod(runs, 0o500); err != nil {
			t.Fatalf("close %s to writes: %v", runs, err)
		}
		t.Cleanup(func() { _ = os.Chmod(runs, 0o755) })

		// The direction's restart on the pre-fix seam: the takeover reattaches
		// to the live shim, claims the lease, fails its own record leg — and
		// the pre-fix build answers a failed leg by stopping the runner it
		// reattached. The scope end is the arm's observation.
		restarted := startChiefdWithEnv(t, dir, db, addr, nextTag,
			rideFixtureEnv(t, true)...)
		waitForScopeEnd(t, conn.Path(), upgradeRideWindow)
		t.Logf("CDT-840 AC3 red (%s): the takeover of %s ended the shim scope of run %s "+
			"on the rider it reattached (pid %d) — the observed end the 2026-12-15 incident rode",
			direction, nextTag, runID, runnerPID)
		// Stop the restart chiefd inside its own pass window, before the next
		// five-second tick can write anything behind the ended scope.
		stopChiefd(t, restarted, chiefdWait)

		// The incident's record: the takeover's claim row landed and no road
		// row followed it — no adopted stint, no new attempt, no halt row, no
		// kill row naming the end. The scope ended in silence.
		if got := countTakeoverClaims(t, eng, runID); got < 2 {
			t.Errorf("run %s carries %d lease_acquired takeover rows, want the supervising "+
				"build's and the restart's (the restart never claimed the lease)", runID, got)
		}
		if got := countStintLabel(t, eng, runID, "adopted attempt 1"); got != 1 {
			t.Errorf("run %s carries %d adopted stints, want the supervising build's one: "+
				"the failed leg journaled a road the takeover never proved", runID, got)
		}
		assertStartIntents(t, eng, runID, 1)
		if n := countKind(t, eng, runID, journal.KindRunHalted); n != 0 {
			t.Errorf("run %s carries %d run_halted rows, want none: the ended scope is the "+
				"shape the record never named (SPEC-044 CDT-840 AC1)", runID, n)
		}
		if n := countEffect(t, eng, runID, agent.EffectKill); n != 0 {
			t.Errorf("run %s carries %d %s rows, want none: the pre-fix leg stopped the "+
				"runner with no row and no line", runID, n, agent.EffectKill)
		}
		// The turn was cut mid-flight: the scope ended on a rider that was
		// still working, not on one that had finished its own turn.
		if got := countRideMarks(t, logPath); got >= marks {
			t.Errorf("run %s wrote all %d markers before the scope ended: the turn finished "+
				"on its own and proves nothing about the takeover", runID, got)
		}
	}
}

// testAdoptionRedGreenGreen builds one green arm: the same takeover road with
// the fix in place adopts the rider — the same shim scope, the same host
// session, the same attempt. rollback rides the arm through the B→A rollback
// restart as well, so both directions carry the green.
func testAdoptionRedGreenGreen(runID string, rollback bool) func(*testing.T) {
	return func(t *testing.T) {
		dir := rideRoot(t)
		db := filepath.Join(dir, "run.db")
		const marks = 500

		t.Setenv(journal.EnvMROOT, dir)
		t.Setenv("DEVTEAM_STALL_LIMIT", "2")

		launcher := &shim.Launcher{Bin: shimBinary(t), SystemdRun: fixtureSystemdRun(t)}
		hostCLI := writeRideHostNamed(t, dir, "claude")
		logPath := filepath.Join(dir, runID+".log")
		conn, runnerPID := launchRider(t, launcher, dir, runID, hostCLI, logPath, marks)
		eng := openStreamJournal(t, db)
		seedRideRun(t, eng, runID, "node-agent-4242", hostCLI)

		addr := freeLoopbackAddr(t)
		rideEnv := rideFixtureEnv(t, false)

		// Build A supervises the rider; its takeover read is the green the
		// red arm is measured against.
		first := startChiefdWithEnv(t, dir, db, addr, "build-a", rideEnv...)
		waitForStint(t, eng, runID, "adopted attempt 1", 1, 60*time.Second)
		waitForRideMarks(t, logPath, 3, 30*time.Second)
		before := countRideMarks(t, logPath)
		sessions := countEffect(t, eng, runID, agent.EffectSession)
		stopChiefd(t, first, chiefdWait)

		// The upgrade restart: build B's takeover reattaches to the same shim.
		second := startChiefdWithEnv(t, dir, db, addr, "build-b", rideEnv...)
		waitForStint(t, eng, runID, "adopted attempt 1", 2, upgradeRideWindow)
		assertRideAdopted(t, eng, runID, conn.Path(), logPath, runnerPID, sessions, before)
		stopChiefd(t, second, chiefdWait)

		if !rollback {
			return
		}

		// The rollback restart: the rolled-back build A — the build that saved
		// nothing about this shim — adopts the rider build B was supervising.
		rolledBack := startChiefdWithEnv(t, dir, db, addr, "build-a-rolled-back", rideEnv...)
		waitForStint(t, eng, runID, "adopted attempt 1", 3, upgradeRideWindow)
		assertRideAdopted(t, eng, runID, conn.Path(), logPath, runnerPID, sessions, before)
		stopChiefd(t, rolledBack, chiefdWait)
	}
}

// launchRider launches the fixture run's shim through the production launcher
// and answers the client and the runner pid it rides.
func launchRider(t *testing.T, launcher *shim.Launcher, dir, runID, hostCLI,
	logPath string, marks int) (*shim.Client, int) {
	t.Helper()
	conn, err := launcher.Launch(shim.Spec{
		RunID:   runID,
		Command: hostCLI,
		Dir:     dir,
		Env: []string{
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			"RIDE_LOG=" + logPath,
			fmt.Sprintf("RIDE_MARKS=%d", marks),
			"RIDE_DELAY=0.3",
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
	return conn, rep.PID
}

// rideFixtureEnv is the child chiefd environment the ride walks run under: the
// native runner through the suite's own chief-shim and the two-second stall
// limit as the takeover's clock. revert arms the CDT-840 AC3 red seam, so the
// child chiefd runs the pre-fix takeover.
func rideFixtureEnv(t *testing.T, revert bool) []string {
	t.Helper()
	env := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=" + shimBinary(t),
		"DEVTEAM_STALL_LIMIT=2",
	}
	if revert {
		env = append(env, agent.EnvTakeoverRevert+"=1")
	}
	return env
}

// waitForScopeEnd blocks until the run's shim socket stops answering — the
// shim ends with the runner its scope lost. The bound is a failure, never a
// hang: a scope that never ends is the red arm's missing observation.
func waitForScopeEnd(t *testing.T, path string, bound time.Duration) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		if _, err := shim.NewClient(path).Status(); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the rider's shim never stopped answering within %s: the takeover "+
				"never ended the scope, so the red arm observes nothing (SPEC-044 CDT-840 AC3)",
				bound)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// assertRideAdopted pins a green arm's adoption: the rider's own shim still
// answers for the pid it launched, the attempt count did not move, no new host
// session opened, no halt or kill row named the takeover, and the turn kept
// writing on the same process.
func assertRideAdopted(t *testing.T, eng *journal.Engine, runID, socket, logPath string,
	runnerPID, sessions, before int) {
	t.Helper()
	rep, err := shim.NewClient(socket).Status()
	if err != nil {
		t.Fatalf("the rider's shim answered nothing after the takeover: %v — the scope "+
			"did not survive (SPEC-044 CDT-840 AC3)", err)
	}
	if !rep.Running || rep.PID != runnerPID {
		t.Fatalf("the takeover left run %s on pid %d (running %t), want its own pid %d: "+
			"the scope ended", runID, rep.PID, rep.Running, runnerPID)
	}
	assertStartIntents(t, eng, runID, 1)
	if got := countEffect(t, eng, runID, agent.EffectSession); got != sessions {
		t.Errorf("run %s carries %d session rows after the takeover, %d before: the "+
			"takeover opened a host session and the run lost its context",
			runID, got, sessions)
	}
	if n := countKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("run %s carries %d run_halted rows, want none (SPEC-044 M8/AC15)", runID, n)
	}
	if n := countEffect(t, eng, runID, agent.EffectKill); n != 0 {
		t.Errorf("run %s carries %d %s rows, want none: the takeover stopped the rider "+
			"it reattached", runID, n, agent.EffectKill)
	}
	grew := waitForRideMarksGrown(t, logPath, before, 30*time.Second)
	if grew <= before {
		t.Fatalf("run %s wrote %d markers before the takeover and %d after: the turn stopped",
			runID, before, grew)
	}
	assertRidePID(t, logPath, runnerPID)
	t.Logf("CDT-840 AC3 green: run %s rides its own shim on pid %d — %d markers before "+
		"the takeover, %d after", runID, runnerPID, before, grew)
}

// countTakeoverClaims counts a run's lease_acquired rows that name the
// takeover reason — the takeover's own first write on every road.
func countTakeoverClaims(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Kind != journal.KindLeaseAcquire {
			continue
		}
		var p journal.LeasePayload
		if json.Unmarshal(r.Payload, &p) == nil && p.Reason == "takeover" {
			n++
		}
	}
	return n
}
