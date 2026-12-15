package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// upgradeRideWindow is SPEC-044 CDT-832 AC1/AC2's bound: the install's own ride
// wait (skills/control-plane/setup.sh CP_RIDE_WAIT, 90 s). The upgrade proof is
// judged inside the window the installer judges it in, so a fix that only makes
// the adoption land later is no fix.
const upgradeRideWindow = 90 * time.Second

// SPEC-044 CDT-832 AC1/AC2: the 2026-12-14 21:26Z incident, reproduced on a test
// unit with fixture runs — never the live dev-team-chiefd unit, never the live
// run.db. Two fixture runs ride shims that build A's chiefd supervises; the unit
// upgrades to build B while both are mid-turn; build B adopts BOTH inside the
// install's own 90 s ride window — no new attempt, no new host session, no
// runner killed, each turn continues.
//
// The stall limit is the live one: unsetting $DEVTEAM_STALL_LIMIT leaves
// control-plane/run's map (sonnet: 2700/25 = 108 s), which is what the live
// lease rows carry. The previous chiefd heartbeats up to its stop, so the
// clock's rule alone makes a run ineligible for takeover until ~108 s after the
// restart — past this window. The restarted chiefd takes the lease of an owner
// process that is gone (run.Lease.Takeable), which is the CDT-832 fix.
//
// This test drives real chiefd processes and real chief-shim scopes, so it keeps
// SPEC-051's rule for the live-process lane: it is serial by construction — one
// test binary, one fixture walk at a time, and the runs it starts are the
// fixture's own in a temp MROOT.
func TestTwoShimRunsRideTheUpgrade(t *testing.T) {
	dir := rideRoot(t)
	db := filepath.Join(dir, "run.db")
	const marks = 600
	const adoptedLabel = "adopted attempt 1"

	// The test process is the seeding writer, so its MROOT is the run store the
	// child chiefds read: one root for the sockets, the pidfiles, and the leases.
	t.Setenv(journal.EnvMROOT, dir)

	launcher := &shim.Launcher{Bin: shimBinary(t)}
	if ok, why := launcher.Available(); !ok {
		t.Skipf("SPEC-044 CDT-829 AC1: this host scopes no shim process, so the run rides "+
			"chiefd's cgroup and takes the takeover re-spawn: %s", why)
	}

	eng := openStreamJournal(t, db)

	type ride struct {
		runID     string
		log       string
		conn      *shim.Client
		runnerPID int
	}
	// Two hosts: the shipped per-host ceiling is one concurrent run for
	// claude-code and grok (queue/caps.go § defaultHostCaps), so a node that
	// rides two runs at once names two hosts. Both carry the matrix's
	// headless-streaming cell, which is the reattach's gate (SPEC-044 CDT-829
	// AC6).
	var runs []*ride
	for _, r := range []struct{ runID, host string }{{"UP1", "claude"}, {"UP2", "omp"}} {
		runID := r.runID
		hostCLI := writeRideHostNamed(t, dir, r.host)
		logPath := filepath.Join(dir, runID+".log")
		conn, err := launcher.Launch(shim.Spec{
			RunID:   runID,
			Command: hostCLI,
			Dir:     dir,
			Env: []string{
				"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
				fmt.Sprintf("RIDE_LOG=%s", logPath),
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
		// The record of a run build A spawned before this chiefd: the claim, the
		// start, and the spawn intent that names the host CLI. Its lease carries
		// the map's stall limit, the live shape.
		seedRideRun(t, eng, runID, "node-agent-4242", hostCLI)
		runs = append(runs, &ride{runID: runID, log: logPath, conn: conn, runnerPID: rep.PID})
	}

	// No $DEVTEAM_STALL_LIMIT: the map's 108 s, the value the live lease rows
	// carry. The lease of a run whose owner process is gone is takeable at once.
	rideEnv := []string{
		"DEVTEAM_RUNNER=native",
		"DEVTEAM_CHIEF_SHIM=" + shimBinary(t),
		"DEVTEAM_STALL_LIMIT=",
	}
	addr := freeLoopbackAddr(t)

	// Build A: the chiefd that supervises both runs through their shims.
	first := startChiefdWithEnv(t, dir, db, addr, "build-a", rideEnv...)
	for _, r := range runs {
		waitForStint(t, eng, r.runID, adoptedLabel, 1, 60*time.Second)
		assertStartIntents(t, eng, r.runID, 1)
	}

	// Mid-turn, both running on the pids their shims reported.
	before := map[string]int{}
	for _, r := range runs {
		waitForRideMarks(t, r.log, 3, 30*time.Second)
		before[r.runID] = countRideMarks(t, r.log)
		assertRidePID(t, r.log, r.runnerPID)
	}
	sessions := map[string]int{}
	for _, r := range runs {
		sessions[r.runID] = countEffect(t, eng, r.runID, agent.EffectSession)
	}

	// The upgrade: SIGTERM is the unit's quiet shutdown (SPEC-044 M8), and build
	// B is the new binary the install just wrote.
	stopChiefd(t, first, chiefdWait)

	second := startChiefdWithEnv(t, dir, db, addr, "build-b", rideEnv...)

	// AC2 inside AC1's window: build B adopts both runs. Pre-fix this is where
	// the incident lands — the runs stay outside the takeover set until their
	// leases expire ~108 s after the restart, the window closes at 90 s, and
	// setup.sh rolls the unit back.
	for _, r := range runs {
		waitForStint(t, eng, r.runID, adoptedLabel, 2, upgradeRideWindow)
	}
	for _, r := range runs {
		if n := countEffect(t, eng, r.runID, agent.EffectKill); n != 0 {
			t.Errorf("run %s carries %d %s rows, want none: the upgrade stopped the runner "+
				"that was already working", r.runID, n, agent.EffectKill)
		}
		if n := countKind(t, eng, r.runID, journal.KindRunHalted); n != 0 {
			t.Errorf("run %s carries %d run_halted rows, want none (SPEC-044 M8/AC15)",
				r.runID, n)
		}
		if n := countEffect(t, eng, r.runID, agent.EffectSession); n != sessions[r.runID] {
			t.Errorf("run %s carries %d %s rows after the upgrade, %d before: the upgrade "+
				"opened a second host session and the run lost its context",
				r.runID, n, agent.EffectSession, sessions[r.runID])
		}
		assertStartIntents(t, eng, r.runID, 1)
	}

	// Each turn continues on the process it had: the same runner, writing on.
	for _, r := range runs {
		rep, err := shim.NewClient(r.conn.Path()).Status()
		if err != nil {
			t.Fatalf("the shim of run %s answered nothing after the upgrade: %v", r.runID, err)
		}
		if rep.PID != r.runnerPID {
			t.Fatalf("run %s rides pid %d after the upgrade, want its own pid %d",
				r.runID, rep.PID, r.runnerPID)
		}
		grew := waitForRideMarksGrown(t, r.log, before[r.runID], 60*time.Second)
		if grew <= before[r.runID] {
			t.Fatalf("run %s wrote %d markers before the upgrade and %d after: the turn stopped",
				r.runID, before[r.runID], grew)
		}
		assertRidePID(t, r.log, r.runnerPID)
		t.Logf("run %s was adopted by build B on pid %d: %d markers before the upgrade, %d after",
			r.runID, r.runnerPID, before[r.runID], grew)
	}

	// The rollback direction (AC2): the verify table FAILs, the install restores
	// build A's binary, and that chiefd — the one that saved nothing about these
	// shims — adopts the runs build B was supervising. The adoption is the third
	// stint, the attempt count stays 1, and no session opens.
	stopChiefd(t, second, chiefdWait)
	rolledBack := startChiefdWithEnv(t, dir, db, addr, "build-a-rolled-back", rideEnv...)
	for _, r := range runs {
		waitForStint(t, eng, r.runID, adoptedLabel, 3, upgradeRideWindow)
	}
	for _, r := range runs {
		assertStartIntents(t, eng, r.runID, 1)
		if n := countEffect(t, eng, r.runID, agent.EffectSession); n != sessions[r.runID] {
			t.Errorf("run %s carries %d %s rows after the rollback, %d before: the rolled-back "+
				"chiefd opened a second host session", r.runID, n, agent.EffectSession,
				sessions[r.runID])
		}
		rep, err := shim.NewClient(r.conn.Path()).Status()
		if err != nil {
			t.Fatalf("the shim of run %s answered nothing after the rollback: %v", r.runID, err)
		}
		if rep.PID != r.runnerPID {
			t.Fatalf("run %s rides pid %d after the rollback, want its own pid %d",
				r.runID, rep.PID, r.runnerPID)
		}
		grew := waitForRideMarksGrown(t, r.log, before[r.runID], 60*time.Second)
		if grew <= before[r.runID] {
			t.Fatalf("run %s wrote %d markers before the upgrade and %d after the rollback: "+
				"the turn stopped", r.runID, before[r.runID], grew)
		}
		t.Logf("run %s was adopted by the rolled-back build A on pid %d: %d markers in all",
			r.runID, r.runnerPID, grew)
	}

	// The quiet shutdown of the adopted runs: the rolled-back chiefd detaches them
	// (SPEC-044 CDT-829 AC6), so it exits inside the harness's window and each
	// shim is still standing with its own runner when it does.
	stopChiefd(t, rolledBack, chiefdWait)
	for _, r := range runs {
		rep, err := shim.NewClient(r.conn.Path()).Status()
		if err != nil {
			t.Fatalf("the shim of run %s answered nothing after build B's shutdown: %v",
				r.runID, err)
		}
		if !rep.Running || rep.PID != r.runnerPID {
			t.Fatalf("build B's shutdown left run %s on pid %d (running %t), want its own pid %d",
				r.runID, rep.PID, rep.Running, r.runnerPID)
		}
	}
}

// countEffect counts a run's side_effect rows that name one effect — the intent
// row and its outcome row each carry the name, so a closed pair counts two
// (SPEC-044 CDT-661 AC1: the session record is one pair per attempt).
func countEffect(t *testing.T, eng *journal.Engine, runID, effect string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect {
			continue
		}
		if strings.Contains(string(r.Payload), `"`+effect+`"`) {
			n++
		}
	}
	return n
}

// waitForRideMarksGrown blocks until a run's turn log carries more markers than
// it held, and answers the count it grew to: the proof that the turn kept
// writing under the chiefd that adopted it. The bound is the deadline — a turn
// that stays quiet is a failure, never a hang.
func waitForRideMarksGrown(t *testing.T, path string, had int, bound time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(bound)
	for {
		got := countRideMarks(t, path)
		if got > had {
			return got
		}
		if time.Now().After(deadline) {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
}
