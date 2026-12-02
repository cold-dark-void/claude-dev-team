package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The one-second stall limit is the C2 kill test's own number
// (killtest.StallLimitSeconds): the smallest legal value, the env layer of
// the run-budget chain, not a tuned number.
const stallLimit = "1"

// takeoverWait is how long a test waits for a dead owner's lease to age past
// its stall limit before the takeover is legal.
const takeoverWait = 1300 * time.Millisecond

// deadOwner is the lease identity of a supervisor that no longer exists — a
// pid no process carries (the "node-agent-<pid>" owner shape).
const deadOwner = "node-agent-999999"

// newEngine opens one journal file in a private directory and points the
// agent's node state at it.
func newEngine(t *testing.T) *journal.Engine {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DEVTEAM_MROOT", dir)
	t.Setenv("DEVTEAM_RUN_DB", filepath.Join(dir, "run.db"))
	t.Setenv("DEVTEAM_STALL_LIMIT", stallLimit)
	t.Setenv(EnvRunner, string(RunnerNative))
	eng, err := journal.OpenPath(context.Background(), os.Getenv("DEVTEAM_RUN_DB"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

// nativeAgent is an agent whose runner children write nowhere the test output
// reads.
func nativeAgent() *Agent {
	return &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard}}
}

// state is the replayed state of one run.
func state(t *testing.T, eng *journal.Engine, runID string) *journal.State {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatalf("replay %s: %v", runID, err)
	}
	return st
}

// waitFor polls a condition on the replayed state.
func waitFor(t *testing.T, eng *journal.Engine, runID string,
	cond func(*journal.State) bool, what string) *journal.State {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := state(t, eng, runID)
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; state is %s", what, st.Name())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitRunner waits for the run to be running and the supervisor's handover
// record (the pidfile) to exist: the state turns running one journal write
// before the pidfile lands, and a verb that races that window would see a
// run with no recorded process.
func waitRunner(t *testing.T, eng *journal.Engine, runID string) *journal.State {
	t.Helper()
	return waitFor(t, eng, runID, func(st *journal.State) bool {
		if st.Status != journal.StatusRunning {
			return false
		}
		rec, err := readPIDFile(runID)
		return err == nil && rec.RunnerPID > 0
	}, "the runner to start")
}

// startReq is a start request whose host CLI is the given sh script.
func startReq(runID, script string) StartRequest {
	return StartRequest{
		RunID: runID, Ticket: "CDT-644", Workflow: "orchestrate", Model: "sonnet",
		Command: "sh", Args: []string{"-c", script},
	}
}

// supervise runs the supervisor and delivers its terminal error.
func supervise(t *testing.T, a *Agent, eng *journal.Engine, req StartRequest) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- a.Supervise(context.Background(), eng, req) }()
	return done
}

// rowsByKind counts the journal rows of one kind.
func rowsByKind(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Kind == kind {
			n++
		}
	}
	return n
}

// AC: the four-verb contract on a fresh run — start journals the spawn before
// it spawns, a clean exit of the host CLI completes the run exactly once, and
// the lease and the pidfile leave with it.
func TestSuperviseFreshRunCompletesOnce(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	a := nativeAgent()

	if err := a.Supervise(context.Background(), eng, startReq(runID, "exit 0")); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	st := state(t, eng, runID)
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	for kind, want := range map[journal.Kind]int{
		journal.KindRunClaimed:   1,
		journal.KindRunStarted:   1,
		journal.KindRunCompleted: 1,
	} {
		if got := rowsByKind(t, eng, runID, kind); got != want {
			t.Errorf("%s rows = %d, want %d", kind, got, want)
		}
	}
	st1 := state(t, eng, runID)
	if n := len(st1.Effects); n != 1 {
		t.Fatalf("effects = %d, want the one spawn intent with its outcome", n)
	}
	if st1.Effects[0].Effect != EffectStart || st1.Effects[0].Pending() {
		t.Errorf("spawn effect = %+v, want a closed agent.start", st1.Effects[0])
	}
	if st1.Effects[0].Intent == nil || !strings.Contains(string(st1.Effects[0].Intent), `"command":"sh"`) {
		t.Errorf("intent row does not carry the command: %s", st1.Effects[0].Intent)
	}
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID != 0 {
		t.Errorf("pidfile survived a completed run: %+v (err %v)", rec, err)
	}
	if _, err := run.New(eng, runID).ReadLease(context.Background()); !errors.Is(err, journal.ErrNoLease) {
		t.Errorf("lease after completion: err = %v, want journal.ErrNoLease", err)
	}
}

// journalPIDErr is gone: readPIDFile answers an empty record and a nil error
// for a missing file, which is the assertion shape above.

// AC: fail-closed. A node with no selection starts no run, and nothing is
// written.
func TestStartWithoutSelectionRefusesAndWritesNothing(t *testing.T) {
	eng := newEngine(t)
	t.Setenv(EnvRunner, "")
	runID := "CDT-644"

	a, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.Runner != nil {
		t.Fatal("a node with no selection built a runner anyway")
	}
	err = a.Supervise(context.Background(), eng, startReq(runID, "exit 0"))
	if !errors.Is(err, ErrNoRunnerSelected) {
		t.Fatalf("supervise err = %v, want ErrNoRunnerSelected", err)
	}
	if rows, err := eng.Events(context.Background(), runID); err != nil || len(rows) != 0 {
		t.Errorf("a refused start wrote %d rows (err %v), want none", len(rows), err)
	}
}

// AC: steer is a control message delivered to the runner process at a step
// boundary, journaled intent first; stop is SIGTERM, then SIGKILL after the
// grace, landing the run in the named halt halted:operator_halt.
func TestSuperviseSteerThenOperatorStop(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	out := filepath.Join(t.TempDir(), "steered.txt")
	t.Setenv("CDT644_TEST_STEER_OUT", out)
	script := `read l; printf '%s' "$l" > "$CDT644_TEST_STEER_OUT"; sleep 30`
	a := nativeAgent()

	// CDT-656: a wide stall limit makes the steer clock-independent. The
	// heartbeat is half the stall limit (clamped by heartbeatFloor), so no
	// beat can go stale between waitRunner and the Steer call — a loaded CI
	// runner can no longer race the 1 s default limit into ErrSteerLost.
	// The C2 kill semantics below are unchanged: the stop still SIGTERMs,
	// then SIGKILLs past the grace, and lands halted:operator_halt.
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")

	done := supervise(t, a, eng, startReq(runID, script))
	waitRunner(t, eng, runID)

	if err := a.Steer(context.Background(), eng, runID, "steer-one"); err != nil {
		t.Fatalf("steer: %v", err)
	}
	waitFor(t, eng, runID, func(st *journal.State) bool {
		e, ok := st.EffectByKey("agent:steer:" + runID + "#1")
		return ok && !e.Pending()
	}, "the steer outcome")
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("steered output: %v", err)
	}
	if string(raw) != "steer-one" {
		t.Errorf("the runner received %q, want steer-one", raw)
	}

	if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("supervisor exit: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("supervisor did not exit after the stop")
	}

	st := state(t, eng, runID)
	if st.Name() != "halted:operator_halt" {
		t.Errorf("state = %s, want halted:operator_halt", st.Name())
	}
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID != 0 {
		t.Errorf("pidfile survived the stop: %+v (err %v)", rec, err)
	}
	if err := a.Stop(context.Background(), eng, runID, time.Second); !errors.Is(err, ErrNotRunning) {
		t.Errorf("second stop err = %v, want ErrNotRunning", err)
	}
}

// AC15 (SPEC-044 M8): a cancelled supervision context is a quiet shutdown. The
// child stops, the pidfile and the lease stay for the next supervisor, and the
// journal gains no row at all — halted:operator_halt belongs to the stop verb,
// so a restart journals no run event.
func TestSuperviseCancelledContextIsQuietShutdown(t *testing.T) {
	eng := newEngine(t)
	// A wide stall limit keeps the heartbeat out of the window the row count is
	// measured across: the beat is half the stall limit (clamped), so no beat
	// fires before the cancel lands.
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	runID := "CDT-660"
	a := nativeAgent()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Supervise(ctx, eng, startReq(runID, "sleep 30")) }()
	waitRunner(t, eng, runID)

	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID <= 0 {
		t.Fatalf("pidfile before the cancel: %+v (err %v)", rec, err)
	}
	before, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervisor exit = %v, want context.Canceled", err)
	}

	if got := probePID(rec.RunnerPID); got != processDead {
		t.Errorf("runner pid %d reads %s, want %s", rec.RunnerPID, got, processDead)
	}
	if after, err := readPIDFile(runID); err != nil || after.RunnerPID != rec.RunnerPID ||
		after.SupervisorPID != rec.SupervisorPID {
		t.Errorf("pidfile after the shutdown = %+v (err %v), want the handover record kept", after, err)
	}
	if st := state(t, eng, runID); st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want running", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("run_halted rows = %d, want none", n)
	}
	after, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("journal rows went %d → %d across the shutdown, want no write", len(before), len(after))
	}
	lease, err := run.New(eng, runID).ReadLease(context.Background())
	if err != nil {
		t.Fatalf("lease after the shutdown: %v", err)
	}
	if lease.Owner != a.owner() || lease.Token == 0 {
		t.Errorf("lease after the shutdown = %q token %d, want %q and the live token",
			lease.Owner, lease.Token, a.owner())
	}
}

// AC: the CDT-626 reboot contract — every in-flight run continues without a
// human. The first agent died after it closed its spawn (the closed intent and
// the dead pidfile are its whole trail); the restarting agent takes over the
// expired lease, re-spawns as the next attempt, and completes the run exactly
// once.
func TestSuperviseTakeoverAfterAgentDeathCompletesOnce(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	ctx := context.Background()

	// The dead agent's trail: claim, start, one closed spawn, a dead runner
	// pid recorded, no pidfile supervisor alive.
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	seq, _, err := m.Intent(ctx, deadOwner, token, fmt.Sprintf("agent:start:%s#1", runID),
		EffectStart, map[string]any{"command": "sh", "attempt": 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, deadOwner, token, seq, EffectStart,
		map[string]any{"pid": 999999, "attempt": 1}); err != nil {
		t.Fatal(err)
	}
	if err := m.Stint(ctx, deadOwner, token, "attempt 1"); err != nil {
		t.Fatal(err)
	}
	if err := writePIDFile(runID, 999999, 999999); err != nil {
		t.Fatal(err)
	}
	time.Sleep(takeoverWait) // the dead lease ages past its stall limit

	a := nativeAgent()
	if err := a.Supervise(ctx, eng, startReq(runID, "exit 0")); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	st := state(t, eng, runID)
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly once", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindLeaseAcquire); n != 1 {
		t.Errorf("lease_acquired rows = %d, want the one takeover", n)
	}
	starts := 0
	for _, e := range st.Effects {
		if e.Effect == EffectStart {
			starts++
			if e.Pending() {
				t.Errorf("spawn intent %s left pending", e.Key)
			}
		}
	}
	if starts != 2 {
		t.Errorf("agent.start effects = %d, want the dead attempt and the recovery attempt", starts)
	}
}

// AC: a crash between the spawn intent and the spawn itself is the pending
// effect the recovery performs — once, not twice.
func TestRecoveryPerformsThePendingSpawn(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	ctx := context.Background()

	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Intent(ctx, deadOwner, token, fmt.Sprintf("agent:start:%s#1", runID),
		EffectStart, map[string]any{"command": "sh", "attempt": 1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(takeoverWait)

	a := nativeAgent()
	if err := a.Supervise(ctx, eng, startReq(runID, "exit 0")); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	st := state(t, eng, runID)
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly once", n)
	}
	if n := len(st.Effects); n != 1 {
		t.Errorf("agent.start effects = %d, want the one pending intent, performed and closed", n)
	} else if st.Effects[0].Pending() {
		t.Error("the performed spawn intent is still pending")
	}
}

// AC: start refuses a run parked in halted:operator_halt — only the operator
// moves it — but resumes a watchdog halt: the restarting agent is the
// liveness coming back.
func TestSuperviseHaltStates(t *testing.T) {
	t.Run("operator_halt is refused", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		ctx := context.Background()
		m := run.New(eng, runID)
		m.Getenv = func(string) string { return stallLimit }
		token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
			t.Fatal(err)
		}
		if err := m.Halt(ctx, deadOwner, token, run.ReasonOperatorHalt, "operator stop"); err != nil {
			t.Fatal(err)
		}
		a := nativeAgent()
		err = a.Supervise(ctx, eng, startReq(runID, "exit 0"))
		if !errors.Is(err, ErrHaltState) {
			t.Fatalf("supervise err = %v, want ErrHaltState", err)
		}
	})

	t.Run("halted:stalled resumes and completes", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		ctx := context.Background()
		m := run.New(eng, runID)
		m.Getenv = func(string) string { return stallLimit }
		token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
			t.Fatal(err)
		}
		if err := m.Halt(ctx, deadOwner, token, run.ReasonStalled, "the probe died"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(takeoverWait) // the dead lease ages past its stall limit

		a := nativeAgent()
		if err := a.Supervise(ctx, eng, startReq(runID, "exit 0")); err != nil {
			t.Fatalf("supervise: %v", err)
		}
		st := state(t, eng, runID)
		if st.Name() != "completed" {
			t.Fatalf("state = %s, want completed through the resume", st.Name())
		}
		if n := rowsByKind(t, eng, runID, journal.KindRunResumed); n != 1 {
			t.Errorf("run_resumed rows = %d, want 1", n)
		}
	})
}

// AC: steer past the stall limit cannot be guaranteed a delivery. The intent
// is still recorded — the recovery agent resolves it — and the verb answers
// ErrSteerLost.
func TestSteerPastTheStallLimitIsRecordedAndRefused(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	ctx := context.Background()

	// A run whose heartbeat is ten seconds old, under a one-second limit,
	// and whose dead supervisor left a recorded runner pid behind.
	past := time.Now().UTC().Add(-10 * time.Second)
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	m.Now = func() time.Time { return past }
	token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := writePIDFile(runID, 999999, 999999); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	err = a.Steer(context.Background(), eng, runID, "into the quiet")
	if !errors.Is(err, ErrSteerLost) {
		t.Fatalf("steer err = %v, want ErrSteerLost", err)
	}
	st := state(t, eng, runID)
	e, ok := st.EffectByKey("agent:steer:" + runID + "#1")
	if !ok || !e.Pending() {
		t.Fatalf("steer intent = %+v, want one pending agent.steer", e)
	}
	lines, err := readSteerLines(runID)
	if err != nil || len(lines) != 1 || lines[0].Message != "into the quiet" {
		t.Fatalf("steer lines = %+v (err %v), want the one recorded message", lines, err)
	}
}

// AC: status reads; on a running run the reading is itself journaled, on any
// other state it is a pure read and says so.
func TestStatusReadsAndJournals(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	a := nativeAgent()

	// A completed run: the reading is pure.
	if err := a.Supervise(context.Background(), eng, startReq(runID, "exit 0")); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	rep, err := a.Status(context.Background(), eng, runID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if rep.State != "completed" || rep.Journaled {
		t.Errorf("status of a completed run = %+v, want a pure read of completed", rep)
	}

	// A running run: the reading lands in the journal as intent + outcome.
	done := supervise(t, a, eng, startReq(runID+"-b", "sleep 30"))
	waitRunner(t, eng, runID+"-b")
	rep, err = a.Status(context.Background(), eng, runID+"-b")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !rep.Journaled || rep.PIDState != processAlive {
		t.Errorf("status of a running run = %+v, want a journaled read of a live pid", rep)
	}
	st := state(t, eng, runID+"-b")
	e, ok := st.EffectByKey("agent:status:" + runID + "-b#1")
	if !ok || e.Pending() {
		t.Errorf("status effect = %+v, want closed", e)
	}

	if err := a.Stop(context.Background(), eng, runID+"-b", time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
	<-done
}

// AC: a node whose selection reverted to native cannot read a run whose
// pidfile records a container run — the container outlives its client
// process and only the container runner can probe it. Status fails closed
// like Stop and Supervise instead of reporting the client pid's state.
func TestStatusOfAContainerRunOnANativeNodeFailsClosed(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-647"
	ctx := context.Background()

	// A running run whose supervisor recorded a container run.
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-647", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := writePIDRecord(runID, pidRecord{
		RunnerPID: os.Getpid(), SupervisorPID: os.Getpid(),
		StartedTS: time.Now().Unix(), RunnerType: RunnerContainer,
		Container: containerName(runID),
	}); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	_, err = a.Status(ctx, eng, runID)
	if !errors.Is(err, ErrNoRunnerSelected) {
		t.Fatalf("status err = %v, want ErrNoRunnerSelected", err)
	}
}

// AC: one supervisor per run. A live supervisor and a live lease refuse a
// second start; a record whose supervisor is dead is a stale handover, not a
// live run.
func TestOneSupervisorPerRun(t *testing.T) {
	t.Run("live supervisor refuses a second start", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		a := nativeAgent()
		done := supervise(t, a, eng, startReq(runID, "sleep 30"))
		waitRunner(t, eng, runID)

		err := a.Supervise(context.Background(), eng, startReq(runID, "exit 0"))
		if !errors.Is(err, ErrRunning) {
			t.Fatalf("second supervise err = %v, want ErrRunning", err)
		}
		if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
			t.Fatalf("stop: %v", err)
		}
		<-done
	})

	t.Run("stale handover is not a live run", func(t *testing.T) {
		eng := newEngine(t) // the node state environment; no run is driven
		_ = eng
		runID := "CDT-644"
		if err := writePIDFile(runID, 999999, 999999); err != nil {
			t.Fatal(err)
		}
		rec, err := readPIDFile(runID)
		if err != nil {
			t.Fatal(err)
		}
		if rec.live() {
			t.Fatal("a record of dead pids reported a live supervisor")
		}
	})
}

// AC: the adoption policy's orphan kill. A dead supervisor's recorded runner
// is still alive: the takeover stops the orphan before it re-spawns, journals
// the kill as an intent-then-outcome row, and exactly one live runner remains.
func TestSuperviseTakeoverKillsTheLiveOrphan(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	ctx := context.Background()

	// The dead supervisor's lease, expired by the wait below.
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}

	// A live orphan: a sleep that outlives its (exiting) parent shell.
	orphanFile := filepath.Join(t.TempDir(), "orphan.pid")
	cmd := exec.Command("sh", "-c", `sleep 30 & printf '%s\n' "$!" > "$1"`, "sh", orphanFile)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(orphanFile)
	if err != nil {
		t.Fatal(err)
	}
	orphanPID, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if probePID(orphanPID) != processAlive {
		t.Fatalf("orphan pid %d did not survive its parent", orphanPID)
	}
	if err := writePIDFile(runID, orphanPID, 999999); err != nil {
		t.Fatal(err)
	}
	time.Sleep(takeoverWait) // the dead lease ages past its stall limit

	a := nativeAgent()
	done := supervise(t, a, eng, startReq(runID, "sleep 30"))
	waitRunner(t, eng, runID)
	// The stale handover record still names the orphan; wait for the
	// takeover's own runner record to replace it.
	waitFor(t, eng, runID, func(st *journal.State) bool {
		rec, err := readPIDFile(runID)
		return err == nil && rec.RunnerPID > 0 && rec.RunnerPID != orphanPID
	}, "the takeover's own runner record")

	// Exactly one live runner remains: the takeover's own, not the orphan.
	rec, err := readPIDFile(runID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.RunnerPID <= 0 || rec.RunnerPID == orphanPID {
		t.Fatalf("pidfile runner = %d, want a fresh pid, not the orphan %d",
			rec.RunnerPID, orphanPID)
	}
	if probePID(rec.RunnerPID) != processAlive {
		t.Errorf("the takeover runner pid %d is not alive", rec.RunnerPID)
	}
	if probePID(orphanPID) != processDead {
		t.Errorf("the orphan pid %d survived the takeover", orphanPID)
	}
	st := state(t, eng, runID)
	e, ok := st.EffectByKey("agent:kill:" + runID + "#1")
	if !ok || e.Pending() {
		t.Fatalf("kill effect = %+v (found %v), want one closed agent.kill", e, ok)
	}
	if e.Intent == nil || !strings.Contains(string(e.Intent), `"pid":`+strconv.Itoa(orphanPID)) {
		t.Errorf("kill intent %s does not carry the orphan pid %d", e.Intent, orphanPID)
	}
	if e.Outcome == nil || !strings.Contains(string(e.Outcome), `"stopped":true`) {
		t.Errorf("kill outcome %s does not record the stop", e.Outcome)
	}

	if err := a.Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("supervisor exit: %v", err)
	}
}

// AC: the window between the run's start and the pidfile write is
// fail-closed. Stop and steer refuse a running run with no recorded runner
// pid (typed error, nothing journaled that implies a signal was sent), and
// FindProcess refuses pid 0 outright — a signal(0) there would reach this
// agent's own process group.
func TestStopAndSteerRefuseBeforeThePidfile(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	ctx := context.Background()

	// A running run whose supervisor has not written the pidfile yet.
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	if err := a.Stop(ctx, eng, runID, time.Second); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stop in the pre-pidfile window err = %v, want ErrNotRunning", err)
	}
	if err := a.Steer(ctx, eng, runID, "no pid yet"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("steer in the pre-pidfile window err = %v, want ErrNotRunning", err)
	}

	// No signal side effect: not one side_effect row exists, and no pidfile
	// was created by the refused verbs.
	rows, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Kind == journal.KindSideEffect {
			t.Errorf("a refused verb wrote the side_effect row %s (%s)", r.IdempotencyKey, r.Kind)
		}
	}
	if _, err := os.Stat(pidPath(runID)); !os.IsNotExist(err) {
		t.Errorf("pidfile stat err = %v, want not exist", err)
	}

	if _, err := FindProcess(0); !errors.Is(err, ErrNotRunning) {
		t.Errorf("FindProcess(0) err = %v, want ErrNotRunning", err)
	}
}

// AC: the run id names a file under .claude/runs/agent/, so a path separator
// or a .. segment never reaches one.
func TestRunIDShape(t *testing.T) {
	cases := []struct {
		runID string
		want  bool
	}{
		{"CDT-644", true}, {"run.1", true}, {"a_b-c", true},
		{"", false}, {"../escape", false}, {"a/b", false}, {".hidden", false},
		{"leadingspace x", false},
	}
	for _, tc := range cases {
		err := validRunID(tc.runID)
		if got := err == nil; got != tc.want {
			t.Errorf("validRunID(%q) err = %v, want valid=%v", tc.runID, err, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-661 AC1 — capture-time journaling of the host session id
// ---------------------------------------------------------------------------

// sessionCapture is the test shape of hostadapter.Capture: an io.Writer the
// runner's stdout drains into that records the first stream line as the
// session id. It satisfies SessionSource exactly the way the real capture
// does.
type sessionCapture struct {
	mu sync.Mutex
	id string
}

func (c *sessionCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.id == "" {
		for _, line := range strings.Split(string(p), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				c.id = line
				break
			}
		}
	}
	return len(p), nil
}

func (c *sessionCapture) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

// progressCapture is the test shape of hostadapter.Capture's output reading
// (SPEC-044 CDT-671 AC2): it stamps every stream write it sees and answers the
// last one through the seam, so the agent asks for the reading and never parses
// host output.
type progressCapture struct {
	mu   sync.Mutex
	last time.Time
}

func (c *progressCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(p) > 0 {
		c.last = time.Now().UTC()
	}
	return len(p), nil
}

func (c *progressCapture) LastOutputTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last.IsZero() {
		return ""
	}
	return journal.FormatTS(c.last)
}

// progressRows returns one run's run_progress payloads, in seq order.
func progressRows(t *testing.T, eng *journal.Engine, runID string) []journal.ProgressPayload {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []journal.ProgressPayload
	for _, r := range rows {
		if r.Kind != journal.KindRunProgress {
			continue
		}
		var p journal.ProgressPayload
		if err := json.Unmarshal(r.Payload, &p); err != nil {
			t.Fatalf("run_progress payload %s: %v", r.Payload, err)
		}
		out = append(out, p)
	}
	return out
}

// AC2: the supervision loop journals the capture's last output time as its own
// run_progress row — never a heartbeat row — so the replay carries the progress
// time on the state beside the heartbeat reading.
func TestSuperviseJournalsTheProgressTime(t *testing.T) {
	eng := newEngine(t)
	// The 1 s stall limit newEngine pins makes the beat fire every 500 ms; a
	// starved beat on a loaded runner would halt this run (CDT-656 precedent).
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	runID := "CDT-671"
	pc := &progressCapture{}
	a := &Agent{Runner: Native{Stdout: pc, Stderr: io.Discard}}

	// The host writes its stream, then goes quiet.
	if err := a.Supervise(context.Background(), eng,
		startReq(runID, `printf 'hello\n'; sleep 0.5`)); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	rows := progressRows(t, eng, runID)
	if len(rows) < 1 {
		t.Fatalf("run_progress rows = %d, want the row the capture fed", len(rows))
	}
	want := pc.LastOutputTS()
	for _, p := range rows {
		if p.LastOutputTS == "" {
			t.Fatalf("run_progress row %+v carries no output time", p)
		}
	}
	if got := rows[len(rows)-1].LastOutputTS; got != want {
		t.Errorf("last progress row = %q, want the capture's %q", got, want)
	}
	st := state(t, eng, runID)
	if st.ProgressTS != want {
		t.Errorf("state progress time = %q, want %q", st.ProgressTS, want)
	}
	// The row is its own kind: this run's child lives half a second, so the
	// 270 s stall limit keeps the beat out of the window and no heartbeat row
	// exists to confuse with it.
	if n := rowsByKind(t, eng, runID, journal.KindHeartbeat); n != 0 {
		t.Errorf("heartbeat rows = %d, want 0: the progress rows are not liveness rows", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunProgress); n != len(rows) {
		t.Errorf("run_progress rows = %d, want %d", n, len(rows))
	}
}

// AC2 boundary: a runner with no output capture — the container runner, and a
// native start whose sink is a plain writer — journals no progress row and
// carries no progress time. The reading names the absence, never a guess.
func TestSuperviseWithNoCaptureJournalsNoProgressRow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-671"
	a := nativeAgent() // Stdout is io.Discard: no ProgressSource behind it

	if err := a.Supervise(context.Background(), eng,
		startReq(runID, `printf 'hello\n'; sleep 0.2`)); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if n := len(progressRows(t, eng, runID)); n != 0 {
		t.Errorf("run_progress rows = %d, want 0: a capture-less runner has no "+
			"progress time to report", n)
	}
	if st := state(t, eng, runID); st.ProgressTS != "" {
		t.Errorf("state progress time = %q, want the empty reading, never a guess",
			st.ProgressTS)
	}
	if got := (Native{Stdout: io.Discard}).CapturedOutputTS(); got != "" {
		t.Errorf("CapturedOutputTS on a plain writer = %q, want \"\"", got)
	}
}

// lateSessionRunner reports its capture id only after a delay: the poll
// loop must retry on the tick that names the id and treat the earlier
// unnamed ticks as nothing at all.
type lateSessionRunner struct {
	Native
	mu    sync.Mutex
	id    string
	since time.Time
	late  time.Duration
}

func (r *lateSessionRunner) CapturedSessionID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.since) < r.late {
		return ""
	}
	return r.id
}

// effectByKey is the record of one effect key on the replayed state.
func effectByKey(t *testing.T, eng *journal.Engine, runID, key string) journal.RecordedEffect {
	t.Helper()
	for _, e := range state(t, eng, runID).Effects {
		if e.Key == key {
			return e
		}
	}
	t.Fatalf("run %s carries no effect keyed %s", runID, key)
	return journal.RecordedEffect{}
}

// countKeyRows counts the journal rows carrying one idempotency key. Only
// the intent half of a side effect carries the key, so this is the count of
// times the intent landed: a replay answers with the recorded row, never a
// second one.
func countKeyRows(t *testing.T, eng *journal.Engine, runID, key string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.IdempotencyKey == key {
			n++
		}
	}
	return n
}

// countEffectRows counts one run's side_effect rows of one effect name,
// both halves.
func countEffectRows(t *testing.T, eng *journal.Engine, runID, effect string) int {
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
		var ef journal.Effect
		if json.Unmarshal(r.Payload, &ef) == nil && ef.Effect == effect {
			n++
		}
	}
	return n
}

// AC1: a supervised run whose runner's capture names a session id lands
// exactly one closed agent.session row pair keyed to the live attempt, both
// rows carrying the id, and the run rides on unchanged.
func TestSuperviseJournalsTheCapturedSessionID(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-661"
	sc := &sessionCapture{}
	a := &Agent{Runner: Native{Stdout: sc, Stderr: io.Discard}}

	// The host CLI names its session, then lives across several poll ticks.
	req := startReq(runID, `printf 'sess-abc\n'; sleep 1`)
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if sc.SessionID() != "sess-abc" {
		t.Fatalf("capture = %q, want sess-abc: the sink must pass the stream through",
			sc.SessionID())
	}
	key := "agent:session:" + runID + "#1"
	e := effectByKey(t, eng, runID, key)
	if e.Effect != EffectSession || e.Pending() {
		t.Fatalf("session effect = %+v, want a closed agent.session row pair", e)
	}
	for _, raw := range [][]byte{e.Intent, e.Outcome} {
		if !strings.Contains(string(raw), `"session_id":"sess-abc"`) ||
			!strings.Contains(string(raw), `"attempt":1`) {
			t.Errorf("row %s does not carry the id and the attempt", raw)
		}
	}
	if n := countKeyRows(t, eng, runID, key); n != 1 {
		t.Errorf("rows keyed %s = %d, want the one intent", key, n)
	}
	if n := countEffectRows(t, eng, runID, EffectSession); n != 2 {
		t.Errorf("agent.session rows = %d, want the intent and its outcome", n)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed", st.Name())
	}
}

// AC1 boundary: a start whose runner carries no capture journals no session
// row — the adoption fallback covers that run.
func TestSuperviseWithNoCaptureJournalsNoSessionRow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-661"
	a := nativeAgent() // Stdout is io.Discard: no SessionSource behind it

	if err := a.Supervise(context.Background(), eng,
		startReq(runID, `printf 'sess-abc\n'; sleep 0.3`)); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if n := countEffectRows(t, eng, runID, EffectSession); n != 0 {
		t.Errorf("agent.session rows = %d, want 0: a capture-less start journals none", n)
	}
}

// The retry rule: the id named late is journaled when it lands, the run is
// never harmed by the earlier unnamed ticks, and the pair lands exactly
// once.
func TestSuperviseSessionJournalRetriesUntilTheIDIsNamed(t *testing.T) {
	eng := newEngine(t)
	// CDT-656 precedent: a wide stall limit makes the run clock-independent.
	// The beat is half the stall limit (clamped), so the 1 s default fires a
	// watchdog check every 500 ms for the whole 5 s child, and a starved beat
	// halts the run on a loaded runner. 270 s keeps the watchdog out of the
	// window; the late-id retry rides the 100 ms poll tick, not the beat.
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	runID := "CDT-661"
	r := &lateSessionRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		id:     "sess-late", since: time.Now(), late: 350 * time.Millisecond,
	}
	a := &Agent{Runner: r}

	// sleep 5 (not 1): the tick that journals the late id needs headroom
	// after the 350 ms capture under package parallelism. The test runs ~5 s.
	if err := a.Supervise(context.Background(), eng, startReq(runID, `sleep 5`)); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	key := "agent:session:" + runID + "#1"
	e := effectByKey(t, eng, runID, key)
	if e.Effect != EffectSession || e.Pending() {
		t.Fatalf("session effect = %+v, want the closed pair the retry landed", e)
	}
	if !strings.Contains(string(e.Outcome), `"session_id":"sess-late"`) {
		t.Errorf("outcome %s does not carry the late id", e.Outcome)
	}
	if n := countEffectRows(t, eng, runID, EffectSession); n != 2 {
		t.Errorf("agent.session rows = %d, want one closed pair", n)
	}
}

// The crash-window shape a failed half of the pair leaves — a session
// intent with no outcome: the next write replays the intent under the same
// idempotency key and closes it, never a second row.
func TestJournalSessionIDReplaysThePendingIntent(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-661"
	ctx := context.Background()
	a := &Agent{Runner: &lateSessionRunner{
		Native: Native{Stdout: io.Discard}, id: "sess-x", late: -time.Second,
	}}
	m := run.New(eng, runID)
	owner, model := a.owner(), "sonnet"
	token, err := m.Claim(ctx, owner, "CDT-661", "debug", model)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, model); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Intent(ctx, owner, token, "agent:start:"+runID+"#1",
		EffectStart, map[string]any{"attempt": 1}); err != nil {
		t.Fatal(err)
	}
	key := "agent:session:" + runID + "#1"
	if _, _, err := m.Intent(ctx, owner, token, key, EffectSession,
		map[string]any{"session_id": "sess-x", "attempt": 1}); err != nil {
		t.Fatal(err)
	}

	if got := a.journalSessionID(ctx, m, token, runID); got != "sess-x" {
		t.Fatalf("journalSessionID = %q, want sess-x", got)
	}
	e := effectByKey(t, eng, runID, key)
	if e.Pending() {
		t.Errorf("the pending intent survived the write: %+v", e)
	}
	if n := countKeyRows(t, eng, runID, key); n != 1 {
		t.Errorf("rows keyed %s = %d, want the replayed intent, never a duplicate", key, n)
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-665 — the work premise reaches the session's first turn
// ---------------------------------------------------------------------------

// premiseTestFrame is the test host's first-turn frame — the shape a host
// adapter's per-host spec owns. It names the session, so a frame rendered
// before the capture names the id is visible in the bytes the child read.
func premiseTestFrame(sessionID, premise string, seq int) (string, bool) {
	if sessionID == "" {
		return "", false
	}
	return fmt.Sprintf(`{"type":"prompt","session_id":%q,"premise":%q,"id":%d}`,
		sessionID, premise, seq), true
}

// firstFrameFile points the seam child's stdin capture at a file of its own.
// The child scripts below read one line of stdin — the session's first frame —
// and write it out, the step the shipped contract never proved.
func firstFrameFile(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT665_TEST_FIRST_FRAME_OUT", out)
	return out
}

// premiseAttemptPair reads the attempt number out of both halves of one
// premise pair. A re-delivery closes the pair the dead attempt opened, so the
// two numbers must agree.
func premiseAttemptPair(t *testing.T, eng *journal.Engine, runID, key string) (int, int) {
	t.Helper()
	at := func(raw []byte) int {
		var p struct {
			Attempt int `json:"attempt"`
		}
		if json.Unmarshal(raw, &p) != nil {
			return 0
		}
		return p.Attempt
	}
	e := effectByKey(t, eng, runID, key)
	return at(e.Intent), at(e.Outcome)
}

// readFirstFrame decodes the frame the seam child read from its stdin.
func readFirstFrame(t *testing.T, out string) (sessionID, premise string) {
	t.Helper()
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("first-frame output: %v", err)
	}
	var f struct {
		SessionID string `json:"session_id"`
		Premise   string `json:"premise"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("first frame is not JSON: %v (%q)", err, raw)
	}
	return f.SessionID, f.Premise
}

// seedDeadAttempt is a dead supervisor's trail for a takeover: claim, start,
// the closed attempt-1 spawn, the premise rows the dead agent left, and the
// handover pidfile that names a dead runner. closed picks the shape: the
// premise pair that landed, or the crash window's pending intent. The dead
// lease is aged past its stall limit, so the takeover is legal.
func seedDeadAttempt(t *testing.T, eng *journal.Engine, runID string, closed bool) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	seq, _, err := m.Intent(ctx, deadOwner, token, fmt.Sprintf("agent:start:%s#1", runID),
		EffectStart, map[string]any{"command": "sh", "attempt": 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, deadOwner, token, seq, EffectStart,
		map[string]any{"pid": 999999, "attempt": 1}); err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("agent:premise:%s#1", runID)
	intent := map[string]any{"premise": "the seeded premise", "attempt": 1}
	ps, _, err := m.Intent(ctx, deadOwner, token, key, EffectPremise, intent)
	if err != nil {
		t.Fatal(err)
	}
	if closed {
		if _, err := m.Outcome(ctx, deadOwner, token, ps, EffectPremise,
			map[string]any{"delivered": true, "attempt": 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := writePIDFile(runID, 999999, 999999); err != nil {
		t.Fatal(err)
	}
	time.Sleep(takeoverWait)
}

// AC1/AC2: the premise of a start is the session's first turn. The frame the
// child read carries the text and the captured session id, and the journal
// carries one closed pair for the attempt — the intent row and its outcome.
func TestSuperviseDeliversThePremiseAsTheFirstTurn(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-665"
	out := firstFrameFile(t)
	sc := &sessionCapture{}
	a := &Agent{Runner: Native{Stdout: sc, Stderr: io.Discard}}

	const premise = "Fix the redirect: the premise reaches the first turn."
	req := startReq(runID,
		`printf 'sess-1\n'; read l; printf '%s\n' "$l" > "$CDT665_TEST_FIRST_FRAME_OUT"`)
	req.Premise = premise
	req.PremiseFrame = premiseTestFrame
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	sessionID, delivered := readFirstFrame(t, out)
	if sessionID != "sess-1" || delivered != premise {
		t.Errorf("first frame = (%q, %q), want the captured id and the premise",
			sessionID, delivered)
	}

	key := "agent:premise:" + runID + "#1"
	e := effectByKey(t, eng, runID, key)
	if e.Effect != EffectPremise || e.Pending() {
		t.Fatalf("premise effect = %+v, want a closed agent.premise row pair", e)
	}
	if !strings.Contains(string(e.Intent), `"premise":"`+premise+`"`) ||
		!strings.Contains(string(e.Intent), `"attempt":1`) {
		t.Errorf("intent %s does not carry the premise and the attempt", e.Intent)
	}
	if !strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Errorf("outcome %s does not close the delivery", e.Outcome)
	}
	if n := countKeyRows(t, eng, runID, key); n != 1 {
		t.Errorf("rows keyed %s = %d, want the one intent", key, n)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want the intent and its outcome", n)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed", st.Name())
	}
}

// The ACP dependency: the premise frame names the session, and the id arrives
// in the host's session/new response. The delivery rides the tick that names
// the id — it never renders a frame with an empty session, and the earlier
// unnamed ticks harm nothing.
func TestSupervisePremiseWaitsForTheCapturedSessionID(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-665"
	out := firstFrameFile(t)
	r := &lateSessionRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		id:     "sess-late", since: time.Now(), late: 350 * time.Millisecond,
	}
	a := &Agent{Runner: r}

	const premise = "The premise waits for the session it names."
	req := startReq(runID,
		`sleep 0.4; read l; printf '%s\n' "$l" > "$CDT665_TEST_FIRST_FRAME_OUT"`)
	req.Premise = premise
	req.PremiseFrame = premiseTestFrame
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	sessionID, delivered := readFirstFrame(t, out)
	if sessionID != "sess-late" || delivered != premise {
		t.Errorf("first frame = (%q, %q), want the late id and the premise",
			sessionID, delivered)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want one closed pair", n)
	}
}

// SPEC-044 CDT-671 AC1 narrows CDT-665 AC6's ride-on rule: the bounded poll
// still closes the pair undelivered with its reason (M17's record rule holds),
// and the run now lands in the named halt instead of riding on — a session
// that never took its premise never starts work.
func TestSupervisePremiseClosesUndeliveredPastTheSessionWait(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-665"
	a := &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond}

	req := startReq(runID, "sleep 1")
	req.Premise = "A premise no frame can carry."
	req.PremiseFrame = premiseTestFrame
	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrPremiseUndelivered) {
		t.Fatalf("supervise err = %v, want %v", err, ErrPremiseUndelivered)
	}

	key := "agent:premise:" + runID + "#1"
	e := effectByKey(t, eng, runID, key)
	if e.Pending() {
		t.Fatalf("the premise intent is pending: %+v", e)
	}
	if !strings.Contains(string(e.Outcome), `"delivered":false`) {
		t.Errorf("outcome %s, want delivered false", e.Outcome)
	}
	if !strings.Contains(string(e.Outcome), "session") {
		t.Errorf("outcome %s names no cause for the undelivered premise", e.Outcome)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want one closed pair", n)
	}
	h := haltedRow(t, eng, runID)
	if h.Reason != run.ReasonPremiseUndelivered {
		t.Errorf("halt reason = %q, want %q", h.Reason, run.ReasonPremiseUndelivered)
	}
	if !strings.Contains(h.Detail, "session") {
		t.Errorf("halt detail %q names no cause", h.Detail)
	}
}

// AC1/AC4: the CDT-600 dogfood shape. A runner that starts and stays silent —
// agent.start, then heartbeats only, stalled: false — halts by name past the
// premise bound instead of looking healthy forever. The closed undelivered
// pair stays the record, and the halt carries its retry budget.
func TestSuperviseSilentSessionHaltsPremiseUndelivered(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-671"
	// The bound is wider than the beat (half the 1 s stall limit), so the
	// journal carries the dogfood's shape before the halt: agent.start, then
	// heartbeats only.
	a := &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard},
		PremiseSessionWait: 1200 * time.Millisecond}

	// The child idles: the host opened no session and writes nothing. The
	// supervisor's own heartbeats keep the stall limit met, so nothing else
	// can name this run.
	req := startReq(runID, "sleep 30")
	req.Premise = "A premise the silent session never takes."
	req.PremiseFrame = premiseTestFrame
	done := supervise(t, a, eng, req)

	waitFor(t, eng, runID, func(st *journal.State) bool {
		return st.Status == journal.StatusHalted
	}, "the premise halt")
	if err := <-done; !errors.Is(err, ErrPremiseUndelivered) {
		t.Fatalf("supervise err = %v, want %v", err, ErrPremiseUndelivered)
	}

	st := state(t, eng, runID)
	if st.Name() != "halted:"+run.ReasonPremiseUndelivered {
		t.Fatalf("state = %s, want halted:%s", st.Name(), run.ReasonPremiseUndelivered)
	}
	if st.Halt.Budget != 1 || st.Halt.Remaining != 1 {
		t.Errorf("halt budget = %d/%d, want 1/1", st.Halt.Remaining, st.Halt.Budget)
	}
	// The ride-on journal shape stands: agent.start and heartbeats landed, and
	// the premise pair closed undelivered — the record, not a pending intent.
	if s := effectByKey(t, eng, runID, "agent:start:"+runID+"#1"); s.Pending() {
		t.Errorf("spawn pair = %+v, want the closed agent.start record", s)
	}
	if n := rowsByKind(t, eng, runID, journal.KindHeartbeat); n < 1 {
		t.Errorf("heartbeat rows = %d, want the heartbeats of a live supervisor", n)
	}
	e := effectByKey(t, eng, runID, "agent:premise:"+runID+"#1")
	if e.Pending() || !strings.Contains(string(e.Outcome), `"delivered":false`) {
		t.Errorf("premise pair = %+v, want the closed undelivered record", e)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want one closed pair", n)
	}
}

// AC1 boundary: a start that carries no premise journals no premise row and
// never halts under this AC — the silent session of a premise-less start rides
// on exactly as before.
func TestSuperviseSilentSessionWithNoPremiseNeverHaltsPremiseUndelivered(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-671"
	a := &Agent{Runner: Native{Stdout: io.Discard, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond}

	if err := a.Supervise(context.Background(), eng, startReq(runID, "sleep 1")); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 0 {
		t.Errorf("agent.premise rows = %d, want 0: a premise-less start journals none", n)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed: a premise-less start halts under no premise AC",
			st.Name())
	}
}

// AC3: a takeover re-adoption of a run whose premise pair landed sends no
// second turn. The child sits reading stdin — the 0-CPU shape of the defect —
// and the re-adoption writes it nothing at all, and journals no new row.
func TestSuperviseTakeoverSkipsAClosedPremiseRow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-665"
	seedDeadAttempt(t, eng, runID, true)
	out := firstFrameFile(t)
	sc := &sessionCapture{}
	a := &Agent{Runner: Native{Stdout: sc, Stderr: io.Discard}}
	ctx := context.Background()

	req := startReq(runID, `printf 'sess-1\n'; cat > "$CDT665_TEST_FIRST_FRAME_OUT"`)
	req.Premise = "the seeded premise"
	req.PremiseFrame = premiseTestFrame
	done := supervise(t, a, eng, req)
	// waitRunner's record check passes on the dead attempt's handover record
	// (it names pid 999999), so wait for the re-adoption's own runner record
	// before stopping it — the way the orphan-kill test does.
	waitFor(t, eng, runID, func(st *journal.State) bool {
		if st.Status != journal.StatusRunning {
			return false
		}
		rec, err := readPIDFile(runID)
		return err == nil && rec.RunnerPID > 0 && rec.RunnerPID != 999999
	}, "the re-adoption's own runner record")

	if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want the dead attempt's pair and no new row", n)
	}
	// End the run: the child blocks on stdin, which is what the delivery
	// would have written to.
	if err := a.Stop(ctx, eng, runID, 0); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("supervise: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("first-frame output: %v", err)
	}
	if strings.TrimSpace(string(raw)) != "" {
		t.Errorf("the re-adoption re-sent the premise: %q", raw)
	}
}

// AC4: the crash window is the pending premise row the takeover performs. The
// frame the child read carries the journaled text — the re-spawn carries no
// premise of its own — and it lands exactly once, closing the row.
func TestSuperviseTakeoverRedeliversThePendingPremiseRow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-665"
	seedDeadAttempt(t, eng, runID, false)
	out := firstFrameFile(t)
	sc := &sessionCapture{}
	a := &Agent{Runner: Native{Stdout: sc, Stderr: io.Discard}}

	req := startReq(runID,
		`printf 'sess-1\n'; read l; printf '%s\n' "$l" > "$CDT665_TEST_FIRST_FRAME_OUT"`)
	req.PremiseFrame = premiseTestFrame
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	_, delivered := readFirstFrame(t, out)
	if delivered != "the seeded premise" {
		t.Errorf("first frame carries %q, want the premise of the pending row", delivered)
	}
	key := "agent:premise:" + runID + "#1"
	e := effectByKey(t, eng, runID, key)
	if e.Pending() {
		t.Fatalf("the pending premise row survived the re-delivery: %+v", e)
	}
	if !strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Errorf("outcome %s does not close the delivery", e.Outcome)
	}
	if n := countKeyRows(t, eng, runID, key); n != 1 {
		t.Errorf("rows keyed %s = %d, want the replayed intent, never a duplicate", key, n)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want the seeded intent and its outcome", n)
	}
	// The trail names one attempt in both halves: the outcome closes the pair
	// the dead attempt opened, not the re-spawn's own count.
	if ia, oa := premiseAttemptPair(t, eng, runID, key); ia != 1 || oa != 1 {
		t.Errorf("premise pair carries attempt %d (intent) / %d (outcome), want 1/1 under %s",
			ia, oa, key)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed", st.Name())
	}
}

// A start that carries no premise journals nothing and writes nothing: the
// premise row belongs to the start that has a premise.
func TestSuperviseWithNoPremiseJournalsNoPremiseRow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-665"
	a := nativeAgent()

	if err := a.Supervise(context.Background(), eng, startReq(runID, "sleep 0.2")); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if n := countEffectRows(t, eng, runID, EffectPremise); n != 0 {
		t.Errorf("agent.premise rows = %d, want 0: a start with no premise journals none", n)
	}
}

// haltForResume leaves a run parked in one named halt, its dead owner's lease
// aged past the stall limit — the shape a re-supervision meets.
func haltForResume(t *testing.T, eng *journal.Engine, runID, reason string) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(ctx, deadOwner, token, reason, "fixture"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(takeoverWait)
}

// SPEC-045 M5: the supervision gate widens in place for the operator resume.
// Under the switch the run's current halt reason resumes through the one
// machine call; a start without it keeps refusing every halt but the watchdog's;
// and a spent budget (operator_halt, budget 0) stays fenced by the machine —
// the gate names no budget of its own.
func TestSuperviseOperatorResumeWidensTheGate(t *testing.T) {
	t.Run("the switch resumes the run's current halt", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		haltForResume(t, eng, runID, run.ReasonLeaseLost)
		req := startReq(runID, "exit 0")
		req.OperatorResume = true
		if err := nativeAgent().Supervise(context.Background(), eng, req); err != nil {
			t.Fatalf("supervise: %v", err)
		}
		if got := state(t, eng, runID).Name(); got != "completed" {
			t.Fatalf("state = %s, want completed through the operator resume", got)
		}
		if n := rowsByKind(t, eng, runID, journal.KindRunResumed); n != 1 {
			t.Errorf("run_resumed rows = %d, want 1", n)
		}
	})

	t.Run("without the switch the halt is refused", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		haltForResume(t, eng, runID, run.ReasonLeaseLost)
		err := nativeAgent().Supervise(context.Background(), eng, startReq(runID, "exit 0"))
		if !errors.Is(err, ErrHaltState) {
			t.Fatalf("supervise err = %v, want ErrHaltState", err)
		}
		if n := rowsByKind(t, eng, runID, journal.KindRunResumed); n != 0 {
			t.Errorf("run_resumed rows = %d, want none", n)
		}
	})

	t.Run("a spent budget stays fenced by the machine", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		haltForResume(t, eng, runID, run.ReasonOperatorHalt)
		req := startReq(runID, "exit 0")
		req.OperatorResume = true
		err := nativeAgent().Supervise(context.Background(), eng, req)
		if !errors.Is(err, journal.ErrBudgetExhausted) {
			t.Fatalf("supervise err = %v, want journal.ErrBudgetExhausted", err)
		}
		if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
			t.Errorf("state = %s, want the halt a spent budget leaves", got)
		}
	})
}

// SPEC-045 M4: a claimed run takes the stop verb. It holds no recorded runner,
// so the stop is the journal trail alone — the named halt, no signal, and no
// agent.stop row that would imply one.
func TestStopAClaimedRunJournalsTheHaltAlone(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-644"
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	if _, err := m.Claim(ctx, deadOwner, "CDT-644", "orchestrate", "sonnet"); err != nil {
		t.Fatal(err)
	}

	if err := nativeAgent().Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("stop a claimed run: %v", err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
		t.Errorf("state = %s, want halted:operator_halt", got)
	}
	if n := countEffectRows(t, eng, runID, EffectStop); n != 0 {
		t.Errorf("agent.stop rows = %d, want none — nothing is signalled", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want exactly one", n)
	}
	if _, err := os.Stat(pidPath(runID)); !os.IsNotExist(err) {
		t.Errorf("pidfile stat err = %v, want not exist", err)
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-679 — the client handshake opens a Grok ACP session
// ---------------------------------------------------------------------------

// acpCapture is the test shape of hostadapter.Capture for the ACP transport:
// it reads result.sessionId off a response frame and the JSON-RPC error off
// the session/new answer, satisfying SessionSource and HandshakeSource the way
// the real capture does. The real parser and its recorded transcript live in
// control-plane/hostadapter — the agent asks for the readings and never parses
// host output itself.
// COPY-ACCEPTED: divergence-expected — a capture-less agent test needs the
// source shape locally; hostadapter imports this package, so the real parser
// cannot be imported here. It reads the same frame fields as
// hostadapter.Capture; the frames it parses come from the shared fixture.
type acpCapture struct {
	mu      sync.Mutex
	line    []byte
	id      string
	handErr string
}

// Write consumes the stream byte by byte and parses each complete line: a
// frame arrives split across writes (the runner drains in 32 KB chunks and the
// probe's response frames are larger than that), so a partial frame is
// buffered, never parsed.
func (c *acpCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			c.consumeLine()
			c.line = c.line[:0]
			continue
		}
		c.line = append(c.line, b)
	}
	return len(p), nil
}

func (c *acpCapture) consumeLine() {
	line := strings.TrimSpace(string(c.line))
	if line == "" || line[0] != '{' {
		return
	}
	var frame struct {
		ID     *int `json:"id"`
		Result struct {
			SessionID string `json:"sessionId"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return
	}
	switch {
	case frame.Result.SessionID != "" && c.id == "":
		c.id = frame.Result.SessionID
	case c.id == "" && frame.ID != nil && *frame.ID == 1 && frame.Error != nil:
		c.handErr = fmt.Sprintf("code %d: %s", frame.Error.Code, frame.Error.Message)
	}
}

func (c *acpCapture) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

func (c *acpCapture) HandshakeError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handErr
}

// The probe transcript's layout: the frames the agent answered with, then the
// three frames the probe's client sent, with acpCWDToken where the probe named
// its scratch directory.
const (
	acpServerFrameCount = 4
	acpClientFrameCount = 3
	acpCWDToken         = "__CWD__"
)

// acpFixturePath is the recorded probe transcript, read across the package
// boundary: the fake child answers from it and the client frames come from it
// (SPEC-044 CDT-679 AC4). control-plane/hostadapter owns the file and imports
// this package, so no test helper crosses that way — the fixture is the one
// home of the probe's bytes for both lanes.
func acpFixturePath() string {
	p, err := filepath.Abs(filepath.Join("..", "hostadapter", "testdata",
		"grok-acp-session-frames.jsonl"))
	if err != nil {
		panic(err)
	}
	return p
}

// acpFixture is acpFixturePath with the suite's own failure verb.
func acpFixture(t *testing.T) string {
	t.Helper()
	p := acpFixturePath()
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("the recorded probe transcript: %v", err)
	}
	return p
}

// acpFixtureClientFrames is the transcript's client half, read once. A missing
// or reshaped fixture is a broken suite, so it fails loudly from a renderer the
// product calls with no *testing.T in hand.
var acpFixtureClientFrames = sync.OnceValue(func() []string {
	raw, err := os.ReadFile(acpFixturePath())
	if err != nil {
		panic("read the recorded probe transcript: " + err.Error())
	}
	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) != acpServerFrameCount+acpClientFrameCount {
		panic(fmt.Sprintf("the probe transcript carries %d frames, want the %d recorded "+
			"answers and the %d client frames",
			len(lines), acpServerFrameCount, acpClientFrameCount))
	}
	return lines[acpServerFrameCount:]
})

// acpHandshakeFrames is the P-GK-ACP-1 client handshake — the shapes the suite
// feeds a fake child (SPEC-044 CDT-679 AC4) — read from the transcript
// hostadapter owns, naming the directory this test's child inherits.
// control-plane/hostadapter owns the encoder and pins these bytes in
// TestGrokHandshakeFramesAreTheProbeShapes; reading them from the fixture is
// what keeps the two lanes from drifting.
func acpHandshakeFrames(cwd string) []string {
	out := make([]string, acpClientFrameCount)
	for i, l := range acpFixtureClientFrames() {
		out[i] = strings.ReplaceAll(l, acpCWDToken, cwd)
	}
	return out
}

// acpFiles points the seam child's stdin capture and frame outputs at a
// directory of its own.
func acpFiles(t *testing.T) (framesOut, promptOut string) {
	t.Helper()
	dir := t.TempDir()
	framesOut = filepath.Join(dir, "handshake.txt")
	promptOut = filepath.Join(dir, "prompt.txt")
	t.Setenv("CDT679_TEST_HANDSHAKE_OUT", framesOut)
	t.Setenv("CDT679_TEST_PROMPT_OUT", promptOut)
	t.Setenv("CDT679_TEST_TRANSCRIPT", acpFixture(t))
	return framesOut, promptOut
}

// readFramesLines returns the frames one child read, in order.
func readFramesLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("frames output: %v", err)
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
}

// haltedRow reads the run's halt record.
func haltedRow(t *testing.T, eng *journal.Engine, runID string) journal.Halt {
	t.Helper()
	st := state(t, eng, runID)
	if st.Halt == nil {
		t.Fatalf("run %s carries no halt (state %s)", runID, st.Name())
	}
	return *st.Halt
}

// AC1/AC2: the handshake rides the spawn in order, the session id is captured
// off the transcript's session/new response on the CDT-661 path, and the
// premise renders as the frame that names it — the delivery rides the tick
// that captured the id, and the pair lands once under the live attempt.
func TestSuperviseWritesTheHandshakeThenDeliversThePremise(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-679"
	framesOut, promptOut := acpFiles(t)
	const wantSession = "01a20e68-d7e1-7bc0-9eb8-915deef0e64b"

	cap := &acpCapture{}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	req := startReq(runID,
		`read a; read b; read c; `+
			`printf '%s\n%s\n%s\n' "$a" "$b" "$c" > "$CDT679_TEST_HANDSHAKE_OUT"; `+
			`sed -n '1p;4p' "$CDT679_TEST_TRANSCRIPT"; `+
			`read p; printf '%s\n' "$p" > "$CDT679_TEST_PROMPT_OUT"`)
	req.Premise = "Fix the redirect: the handshake opens the session."
	req.PremiseFrame = premiseTestFrame
	req.Handshake = acpHandshakeFrames

	if err := a.Supervise(context.Background(), eng, req); err != nil {
		raw, _ := os.ReadFile(framesOut)
		t.Fatalf("supervise: %v (capture id %q, handshake error %q, frames read: %q)",
			err, cap.SessionID(), cap.HandshakeError(), raw)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got := readFramesLines(t, framesOut)
	want := acpHandshakeFrames(wd)
	if len(got) != len(want) {
		t.Fatalf("the child read %d frames, want the three the probe sent: %v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("frame %d = %s\n            want %s", i, got[i], want[i])
		}
	}

	key := "agent:handshake:" + runID + "#1"
	e := effectByKey(t, eng, runID, key)
	if e.Effect != EffectHandshake || e.Pending() {
		t.Fatalf("handshake effect = %+v, want a closed agent.handshake row pair", e)
	}
	if !strings.Contains(string(e.Intent), `"cwd":"`+wd+`"`) {
		t.Errorf("intent %s does not carry the directory the child inherited", e.Intent)
	}
	for _, raw := range [][]byte{e.Intent, e.Outcome} {
		if !strings.Contains(string(raw), `"attempt":1`) {
			t.Errorf("row %s does not carry the attempt", raw)
		}
	}
	if !strings.Contains(string(e.Outcome), `"frames":3`) {
		t.Errorf("outcome %s does not record the frames written", e.Outcome)
	}
	if !strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Errorf("outcome %s does not close the delivery", e.Outcome)
	}
	if n := countKeyRows(t, eng, runID, key); n != 1 {
		t.Errorf("rows keyed %s = %d, want the one intent", key, n)
	}
	if n := countEffectRows(t, eng, runID, EffectHandshake); n != 2 {
		t.Errorf("agent.handshake rows = %d, want the intent and its outcome", n)
	}

	// AC2: the capture path is CDT-661's, unchanged — the id off the
	// session/new response, journaled once for the attempt.
	sess := effectByKey(t, eng, runID, "agent:session:"+runID+"#1")
	if !strings.Contains(string(sess.Outcome), `"session_id":"`+wantSession+`"`) {
		t.Errorf("session outcome %s, want the transcript's session id", sess.Outcome)
	}

	praw, err := os.ReadFile(promptOut)
	if err != nil {
		t.Fatalf("premise output: %v", err)
	}
	sessionID, delivered := readFirstFrame(t, promptOut)
	if sessionID != wantSession || delivered != req.Premise {
		t.Errorf("premise frame = (%q, %q), want the captured id and the premise (%q) — got %s",
			sessionID, delivered, req.Premise, praw)
	}
	premise := effectByKey(t, eng, runID, "agent:premise:"+runID+"#1")
	if !strings.Contains(string(premise.Outcome), `"delivered":true`) {
		t.Errorf("premise outcome %s, want delivered true on the capture tick", premise.Outcome)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed", st.Name())
	}
}

// AC3: a session/new response that carries a JSON-RPC error stops the child and
// lands the run in the named halt, on the tick that read the refusal — never
// idle as running.
func TestSuperviseHandshakeHaltsOnTheSessionNewError(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-679"
	acpFiles(t)
	cap := &acpCapture{}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}

	// The child answers the handshake with the refusal, then idles: an ACP
	// child that never opened its session waits forever, which is the defect.
	req := startReq(runID,
		`read a; read b; read c; `+
			`printf '%s\n' '{"jsonrpc":"2.0","id":1,"error":{"code":-32603,`+
			`"message":"session load was superseded"}}'; `+
			`sleep 30`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	st := state(t, eng, runID)
	if st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want the named halt", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if h.Reason != run.ReasonHandshakeFailed ||
		!strings.Contains(h.Detail, "session/new") ||
		!strings.Contains(h.Detail, "session load was superseded") {
		t.Errorf("halt = %+v, want a reason that names the handshake failure", h)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want exactly one", n)
	}
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID != 0 {
		t.Errorf("pidfile survived the halt: %+v (err %v)", rec, err)
	}
}

// AC3: a child that dies before the session id lands is the same named halt —
// not the exit code, and never a run left running on a dead host.
func TestSuperviseHandshakeHaltsWhenTheChildDiesBeforeTheSessionID(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-679"
	acpFiles(t)
	cap := &acpCapture{}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}

	req := startReq(runID, `read a; read b; read c; exit 3`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	st := state(t, eng, runID)
	if st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want the named halt, not the exit code's failure", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if !strings.Contains(h.Detail, "exited") || !strings.Contains(h.Detail, "session/new") {
		t.Errorf("halt = %+v, want a detail that names the early child death", h)
	}
	if n := countEffectRows(t, eng, runID, EffectHandshake); n != 2 {
		t.Errorf("agent.handshake rows = %d, want the closed pair the write landed", n)
	}
}

// AC3: a capture that is still empty at the bounded wait is the named halt. The
// child answered initialize and nothing else — the shape of a host that waits
// for a client that already spoke.
func TestSuperviseHandshakeHaltsPastTheBoundedWait(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-679"
	acpFiles(t)
	cap := &acpCapture{}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard},
		PremiseSessionWait: 250 * time.Millisecond}

	req := startReq(runID,
		`read a; read b; read c; sed -n '1p' "$CDT679_TEST_TRANSCRIPT"; sleep 30`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	st := state(t, eng, runID)
	if st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want the named halt, never an idle running run", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if !strings.Contains(h.Detail, "no captured session id within 250ms") {
		t.Errorf("halt = %+v, want a detail that names the bounded wait", h)
	}
	if cap.SessionID() != "" {
		t.Errorf("capture = %q, want empty: the initialize response names no session",
			cap.SessionID())
	}
	if cap.HandshakeError() != "" {
		t.Errorf("HandshakeError = %q, want empty: no response refused", cap.HandshakeError())
	}
}

// AC1 boundary: a start that names no handshake writes no frames to the child
// and journals no handshake row — Claude Code and omp open their sessions on
// their own transports, and their starts are unchanged.
func TestSuperviseWithNoHandshakeJournalsNoHandshakeRow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-679"
	a := nativeAgent()

	if err := a.Supervise(context.Background(), eng,
		startReq(runID, `printf 'sess-1\n'; sleep 0.2`)); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if n := countEffectRows(t, eng, runID, EffectHandshake); n != 0 {
		t.Errorf("agent.handshake rows = %d, want 0: this start names no handshake", n)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed", st.Name())
	}
}

// AC3 boundary: an exit is judged from the capture, never from the loop's tick
// snapshot. The capture names the session id from the first moment and the
// child exits before the 100 ms poll tick ever turns, so the loop's snapshot is
// still empty when the exit lands — the run completes, it is not labelled a
// handshake failure (SPEC-044 CDT-679).
func TestSuperviseHandshakeExitWithACapturedIDCompletesTheRun(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-679"
	acpFiles(t)
	a := &Agent{Runner: &lateSessionRunner{
		Native: Native{Stdout: io.Discard, Stderr: io.Discard},
		id:     "sess-race", since: time.Now(), late: -time.Second,
	}}

	req := startReq(runID, `exit 0`)
	req.Handshake = acpHandshakeFrames

	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Fatalf("state = %s, want completed: the capture already held the session id, "+
			"so the exit is the run's own, not the handshake's", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Errorf("run_halted rows = %d, want none", n)
	}
}

// ---------------------------------------------------------------------------
// SPEC-045 CDT-675 — a late child exit cannot overwrite an operator halt
// ---------------------------------------------------------------------------

// CDT-675 (TL review P3 d): the stop verb closes its own pair — intent,
// signal, outcome — and then journals the named halt, so the state the exit
// races is halted:operator_halt. That state is not terminal and its budget is
// spent, and run_failed is legal from a spent halt, so an unfenced late exit
// from the SIGTERM'd child flips the run the operator just stopped to failed.
func TestRunnerExitAfterOperatorHaltLeavesTheHalt(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-675"
	ctx := context.Background()
	a := nativeAgent()
	owner := a.owner()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, owner, "CDT-675", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	// The stop verb's trail in its own order (Agent.Stop): journal the intent,
	// signal the child, close the outcome, journal the halt. The pair is closed
	// by the time the halt lands, so pendingEffect(EffectStop) is false on the
	// exit's read — the fence the halt reason has to supply. The verbs carry the
	// lease owner, which is this supervisor's own identity: the exit that follows
	// is its own, so it rides the same token.
	seq, _, err := m.Intent(ctx, owner, token, "agent:stop:"+runID+"#1", EffectStop,
		map[string]any{"grace_s": 1, "pid": 1234})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, EffectStop,
		map[string]any{"stopped": true}); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(ctx, owner, token, run.ReasonOperatorHalt,
		"stopped by the operator (pid 1234)"); err != nil {
		t.Fatal(err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
		t.Fatalf("state after the stop verb = %s, want halted:operator_halt", got)
	}
	if err := writePIDFile(runID, 1234, os.Getpid()); err != nil {
		t.Fatal(err)
	}

	// The late exit: a real child that exits nonzero, the shape of the wait
	// result the SIGTERM'd runner carries.
	proc, err := nativeAgent().Runner.Start(Spec{Command: "sh", Args: []string{"-c", "exit 3"}})
	if err != nil {
		t.Fatal(err)
	}
	exitErr := proc.Wait()

	if err := a.runnerExit(ctx, m, token, runID, proc, exitErr, &handshake{}); err != nil {
		t.Fatalf("runnerExit: %v", err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
		t.Errorf("state = %s, want halted:operator_halt — the halt the operator named stands", got)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunFailed); n != 0 {
		t.Errorf("run_failed rows = %d, want none — the exit does not fail a halted run", n)
	}
	if _, err := os.Stat(pidPath(runID)); !os.IsNotExist(err) {
		t.Errorf("pidfile stat err = %v, want not exist", err)
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-690 — a Chief run closes when its own workflow ends
// ---------------------------------------------------------------------------

// sessionBanner is the plugin's success banner
// (skills/orchestrate/steps/12-wrap.md § Print) as one session line.
const sessionBanner = "Orchestration complete for CDT-690"

// tailCapture is the test shape of hostadapter.Capture for the two steerable
// transports: it decodes the session's visible text out of the host's frames
// and keeps the completed lines, so it satisfies BannerSource the way the real
// capture does. The real parser lives in control-plane/hostadapter and the
// agent asks for the reading — it never parses host output itself.
// COPY-ACCEPTED: divergence-expected — hostadapter imports this package, so the
// real capture cannot be imported here. It reads the same frame fields as
// hostadapter.Capture and keeps the same tail bound.
type tailCapture struct {
	mu      sync.Mutex
	decode  func(line string) string
	line    []byte
	pending []byte
	lines   []string
}

func (c *tailCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			c.consumeLine()
			continue
		}
		c.line = append(c.line, b)
	}
	return len(p), nil
}

func (c *tailCapture) consumeLine() {
	if len(c.line) > 0 {
		c.appendText(c.decode(strings.TrimSpace(string(c.line))))
	}
	c.line = c.line[:0]
}

// appendText joins streamed chunks and keeps the lines they complete, newest
// sessionTailLimit lines only — the bound the node agent's scan is capped to.
func (c *tailCapture) appendText(s string) {
	if s == "" {
		return
	}
	c.pending = append(c.pending, s...)
	for {
		i := bytes.IndexByte(c.pending, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(c.pending[:i]))
		c.pending = append(c.pending[:0], c.pending[i+1:]...)
		if line == "" {
			continue
		}
		c.lines = append(c.lines, line)
		if n := len(c.lines); n > sessionTailLimit {
			c.lines = append(c.lines[:0], c.lines[n-sessionTailLimit:]...)
		}
	}
}

func (c *tailCapture) SessionTail() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.lines) == 0 {
		return nil
	}
	return append([]string(nil), c.lines...)
}

// sessionTailLimit is the capture's own tail bound, restated for the local copy
// (control-plane/hostadapter/capture.go § sessionTailLines).
const sessionTailLimit = 128

// acpChunkText reads the message text of one Grok ACP agent_message_chunk
// notification. COPY-ACCEPTED: divergence-expected — the same frame fields as
// hostadapter.acpMessageText, which owns the decoder.
func acpChunkText(line string) string {
	if line == "" || line[0] != '{' {
		return ""
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
				Content       struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return ""
	}
	if frame.Method != "session/update" ||
		frame.Params.Update.SessionUpdate != "agent_message_chunk" ||
		frame.Params.Update.Content.Type != "text" {
		return ""
	}
	return frame.Params.Update.Content.Text
}

// ompDeltaText reads the delta of one omp streamed text_delta event.
// COPY-ACCEPTED: divergence-expected — the same frame fields as
// hostadapter.ompTextDelta, which owns the decoder.
func ompDeltaText(line string) string {
	if line == "" || line[0] != '{' {
		return ""
	}
	var frame struct {
		Type                  string `json:"type"`
		AssistantMessageEvent struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
		} `json:"assistantMessageEvent"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return ""
	}
	if frame.Type != "message_update" || frame.AssistantMessageEvent.Type != "text_delta" {
		return ""
	}
	return frame.AssistantMessageEvent.Delta
}

// marshalText JSON-encodes session text so a payload quote can never break a
// frame. Text is a plain string, so the encode cannot fail.
func marshalText(text string) string {
	raw, err := json.Marshal(text)
	if err != nil {
		panic("marshal session text: " + err.Error())
	}
	return string(raw)
}

// grokACPFrame is one Grok ACP session/update notification carrying text —
// the transport shape of probe P-GK-ACP-1's stream (ACP stdio).
func grokACPFrame(text string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":` +
		`"01a20e68-d7e1-7bc0-9eb8-915deef0e64b","update":{"sessionUpdate":` +
		`"agent_message_chunk","content":{"type":"text","text":` + marshalText(text) + `}}}}`
}

// ompRPCFrame is one omp streamed text_delta event — the transport shape of
// matrix (b) P-OMP-C-B (RPC JSONL).
func ompRPCFrame(text string) string {
	return `{"type":"message_update","assistantMessageEvent":{"type":"text_delta",` +
		`"contentIndex":0,"delta":` + marshalText(text) + `}}`
}

// frameScript is the fake host CLI: it prints the frames on stdout, one per
// line, and then idles. A steerable host does exactly this — it never exits
// after its turn (CDT-690), so only the agent's stop ends the child.
//
// The frames travel as single-quoted printf arguments: they are untrusted-shaped
// data, never part of the command word, and the test frames carry no quote.
func frameScript(frames ...string) string {
	args := make([]string, len(frames))
	for i, f := range frames {
		if strings.ContainsRune(f, '\'') {
			panic("a frame script argument carries a single quote")
		}
		args[i] = "'" + f + "'"
	}
	return "printf '%s\\n' " + strings.Join(args, " ") + "; sleep 30"
}

// payloadOfKind is the payload of the run's last row of one kind.
func payloadOfKind(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) json.RawMessage {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var last json.RawMessage
	found := false
	for _, r := range rows {
		if r.Kind == kind {
			last, found = r.Payload, true
		}
	}
	if !found {
		t.Fatalf("run %s carries no %s row", runID, kind)
	}
	return last
}

// spawnedPID is the runner pid the run's closed spawn outcome records. The
// journal is the record to read after the run closed: the pidfile is one of the
// run files the close removes.
func spawnedPID(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	pid := 0
	for _, e := range state(t, eng, runID).Effects {
		if e.Effect != EffectStart || e.Outcome == nil {
			continue
		}
		var rec struct {
			PID int `json:"pid"`
		}
		if json.Unmarshal(e.Outcome, &rec) != nil {
			t.Fatalf("spawn outcome %s does not parse", e.Outcome)
		}
		if rec.PID > 0 {
			pid = rec.PID
		}
	}
	if pid == 0 {
		t.Fatalf("run %s records no spawned pid", runID)
	}
	return pid
}

// assertRunFilesGone is the close's file trail: the handover record and the
// steer file both leave with the run.
func assertRunFilesGone(t *testing.T, runID string) {
	t.Helper()
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID != 0 {
		t.Errorf("pidfile survived the close: %+v (err %v)", rec, err)
	}
	if _, err := os.Stat(steerPath(runID)); !os.IsNotExist(err) {
		t.Errorf("steer file stat err = %v, want not exist", err)
	}
}

// cardFixture is one decision-card of the frozen SPEC-033 M13 key order, the
// shape skills/autopilot/append-card.sh writes. json.Marshal emits struct fields
// in declaration order, so the marshalled line carries that order.
type cardFixture struct {
	SchemaVersion int             `json:"schema_version"`
	Type          string          `json:"type"`
	TS            string          `json:"ts"`
	RunID         string          `json:"run_id"`
	Workflow      string          `json:"workflow"`
	TicketID      string          `json:"ticket_id"`
	Gate          string          `json:"gate"`
	Decision      string          `json:"decision"`
	DecidedBy     string          `json:"decided_by"`
	Bump          json.RawMessage `json:"bump"`
	Confidence    int             `json:"confidence"`
	// BlockingCondition is the card's own spelling: a number, null, or a string.
	BlockingCondition json.RawMessage `json:"blocking_condition"`
	CouncilTier       json.RawMessage `json:"council_tier"`
	GradingReason     json.RawMessage `json:"grading_reason"`
	MaxLOC            json.RawMessage `json:"max_loc"`
	Rationale         string          `json:"rationale"`
	Budget            cardBudget      `json:"budget"`
	Actor             string          `json:"actor"`
	Advisor           json.RawMessage `json:"advisor"`
}

// cardBudget is the card's nested budget block. The reading never takes these
// keys, so they carry their card spellings.
type cardBudget struct {
	Iteration     json.RawMessage `json:"iteration"`
	IterationCap  json.RawMessage `json:"iteration_cap"`
	WallClockS    json.RawMessage `json:"wall_clock_s"`
	WallClockCapS json.RawMessage `json:"wall_clock_cap_s"`
	Tier          json.RawMessage `json:"tier"`
	Source        json.RawMessage `json:"source"`
	Signals       json.RawMessage `json:"signals"`
}

// cardLine is one card line as the ledger carries it, newline-terminated, with
// the fixture's own stamp. bcRaw is the blocking_condition value in its raw
// JSON spelling.
func cardLine(t *testing.T, ticket, decision, bcRaw string, confidence int) string {
	t.Helper()
	return cardLineTS(t, ticket, decision, bcRaw, confidence, "2026-11-28T09:00:00Z")
}

// cardLineTS is one card line carrying the writer's ts — the stamp the
// run-scoped halt leg reads (SPEC-044 CDT-719 AC1). An empty ts is the card
// that names no stamp: json.Marshal emits `"ts":""`, the absence the leg reads.
func cardLineTS(t *testing.T, ticket, decision, bcRaw string, confidence int, ts string) string {
	t.Helper()
	card := cardFixture{
		SchemaVersion:     1,
		Type:              "autopilot_decision",
		TS:                ts,
		RunID:             "CDT-690",
		Workflow:          "orchestrate",
		TicketID:          ticket,
		Gate:              "ship-choice",
		Decision:          decision,
		DecidedBy:         "autopilot",
		Bump:              json.RawMessage("null"),
		Confidence:        confidence,
		BlockingCondition: json.RawMessage(bcRaw),
		CouncilTier:       json.RawMessage("null"),
		GradingReason:     json.RawMessage("null"),
		MaxLOC:            json.RawMessage("null"),
		Rationale:         "the ship gate is blocked",
		Budget: cardBudget{
			Iteration:     json.RawMessage("3"),
			IterationCap:  json.RawMessage("null"),
			WallClockS:    json.RawMessage("1800"),
			WallClockCapS: json.RawMessage("null"),
			Tier:          json.RawMessage("null"),
			Source:        json.RawMessage("null"),
			Signals:       json.RawMessage("null"),
		},
		Actor:   "autopilot",
		Advisor: json.RawMessage("null"),
	}
	raw, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

// currentAttemptTS is a card stamp the run's own attempt writes: a stamp at or
// after any run's attempt boundary (SPEC-044 CDT-719 AC2). The supervision tests
// run on the real clock, so a fixed stamp is a race with the run's start.
func currentAttemptTS() string { return journal.FormatTS(time.Now().UTC().Add(time.Hour)) }

// priorAttemptTS is a card stamp an earlier attempt wrote: a stamp before any
// run's attempt boundary (SPEC-044 CDT-719 AC1).
func priorAttemptTS() string { return journal.FormatTS(time.Now().UTC().Add(-time.Hour)) }

// writeCards lays down one ticket's decision-card ledger under the test's
// $MROOT and returns its bytes.
func writeCards(t *testing.T, ticket string, cards ...string) []byte {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(mroot, ".claude", "autopilot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := strings.Join(cards, "")
	if err := os.WriteFile(filepath.Join(dir, ticket+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return []byte(body)
}

// readCards is the ledger's current bytes — the file the node agent must leave
// untouched.
func readCards(t *testing.T, ticket string) []byte {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(mroot, ".claude", "autopilot", ticket+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// bannerCompletesTheRun is the success leg on one steerable transport
// (CDT-690 AC1/AC2): the session prints the workflow's banner and then idles,
// and the run closes completed on that signal — one run_completed row naming the
// banner, the host process stopped, the run files gone, and no halt and no
// failure written. The child never exits, so runnerExit is not what closes it.
func bannerCompletesTheRun(t *testing.T, decode func(string) string, frame func(string) string) {
	t.Helper()
	eng := newEngine(t)
	runID := "CDT-690"
	cap := &tailCapture{decode: decode}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}

	// The ticket's ledger is absent: the banner alone is the signal, and no
	// decision-card is needed for a run that finished.
	req := startReq(runID, frameScript(
		frame("Shipping the release.\n"),
		frame(sessionBanner+"\n"),
		frame("Timeline:\n"),
	))
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	st := state(t, eng, runID)
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly one", n)
	}
	for kind, want := range map[journal.Kind]int{
		journal.KindRunHalted: 0,
		journal.KindRunFailed: 0,
	} {
		if got := rowsByKind(t, eng, runID, kind); got != want {
			t.Errorf("%s rows = %d, want %d", kind, got, want)
		}
	}
	var row struct {
		Result struct {
			ExitCode int    `json:"exit_code"`
			Signal   string `json:"signal"`
			Matched  string `json:"matched"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payloadOfKind(t, eng, runID, journal.KindRunCompleted), &row); err != nil {
		t.Fatal(err)
	}
	if row.Result.Signal != "banner" || row.Result.ExitCode != 0 ||
		row.Result.Matched != sessionBanner {
		t.Errorf("run_completed result = %+v, want exit_code 0, signal banner, matched %q",
			row.Result, sessionBanner)
	}
	if got := probePID(spawnedPID(t, eng, runID)); got != processDead {
		t.Errorf("the host process reads %s, want %s — a finished run stops its host",
			got, processDead)
	}
	assertRunFilesGone(t, runID)
}

// AC1/AC2 on Grok ACP stdio: the banner closes the run and the host is stopped.
func TestSuperviseBannerCompletesTheRunOverGrokACP(t *testing.T) {
	bannerCompletesTheRun(t, acpChunkText, grokACPFrame)
}

// AC1/AC2 on omp RPC: the same close on the JSONL stream's deltas.
func TestSuperviseBannerCompletesTheRunOverOmpRPC(t *testing.T) {
	bannerCompletesTheRun(t, ompDeltaText, ompRPCFrame)
}

// terminalCardHaltsTheRun is the halt leg on one steerable transport
// (CDT-690 AC3, run-scoped by CDT-719 AC2): the ticket's ledger ends in a
// decision-card halt at BC7 that this attempt wrote, so the run lands in the
// named halt halted:workflow_halt, the host is stopped, and the run files go.
// The session also prints the success banner: the halt wins, and the run is
// never completed. The ledger is the plugin's record — the agent reads it and
// writes nothing.
func terminalCardHaltsTheRun(t *testing.T, decode func(string) string, frame func(string) string) {
	t.Helper()
	eng := newEngine(t)
	runID := "CDT-690"
	ticket := "CDT-644" // startReq's ticket
	before := writeCards(t, ticket,
		cardLine(t, ticket, "proceed", "null", 92),
		cardLineTS(t, ticket, "halt", "7", 70, currentAttemptTS()))

	cap := &tailCapture{decode: decode}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	err := a.Supervise(context.Background(), eng, reqWithFrames(frame))

	if !errors.Is(err, ErrWorkflowHalt) {
		t.Fatalf("supervise err = %v, want ErrWorkflowHalt", err)
	}
	st := state(t, eng, runID)
	if st.Name() != "halted:workflow_halt" {
		t.Fatalf("state = %s, want halted:workflow_halt", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if h.Reason != run.ReasonWorkflowHalt {
		t.Errorf("halt reason = %q, want %q", h.Reason, run.ReasonWorkflowHalt)
	}
	if !strings.Contains(h.Detail, "bc=BC7") || !strings.Contains(h.Detail, "terminal autopilot card") {
		t.Errorf("halt detail = %q, want the blocking condition and the card it names", h.Detail)
	}
	if h.Budget != 0 || h.Remaining != 0 {
		t.Errorf("halt budget = %d (remaining %d), want 0 — the plugin's verdict needs no re-spawn",
			h.Budget, h.Remaining)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want exactly one", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 0 {
		t.Errorf("run_completed rows = %d, want none — a halted workflow is not completed", n)
	}
	if got := probePID(spawnedPID(t, eng, runID)); got != processDead {
		t.Errorf("the host process reads %s, want %s — a halted run stops its host", got, processDead)
	}
	assertRunFilesGone(t, runID)
	if after := readCards(t, ticket); string(after) != string(before) {
		t.Error("the agent wrote to the ticket's decision-card ledger")
	}
}

// reqWithFrames is the halting run's start: a session that reports the blocked
// gate, prints the banner the wrap step prints on a ship stop, and idles.
func reqWithFrames(frame func(string) string) StartRequest {
	return startReq("CDT-690", frameScript(
		frame("The ship gate is blocked at the confidence floor.\n"),
		frame(sessionBanner+"\n"),
	))
}

// AC3 on Grok ACP stdio: the terminal halt card halts the run, banner and all.
func TestSuperviseTerminalHaltCardHaltsTheRunOverGrokACP(t *testing.T) {
	terminalCardHaltsTheRun(t, acpChunkText, grokACPFrame)
}

// AC3 on omp RPC: the same halt on the JSONL stream's deltas.
func TestSuperviseTerminalHaltCardHaltsTheRunOverOmpRPC(t *testing.T) {
	terminalCardHaltsTheRun(t, ompDeltaText, ompRPCFrame)
}

// AC3: a halt card the workflow moved past is not the terminal card. The run
// keeps running, and no halt and no completion is written.
func TestSuperviseSupersededHaltCardKeepsTheRunRunning(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-690"
	ticket := "CDT-644"
	writeCards(t, ticket,
		cardLine(t, ticket, "halt", "7", 70),
		cardLine(t, ticket, "reroute-epic", "null", 88))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cap := &tailCapture{decode: acpChunkText}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID,
			frameScript(grokACPFrame("Decomposing into an epic.\n"))))
	}()
	waitRunner(t, eng, runID)
	time.Sleep(400 * time.Millisecond) // several poll ticks past the card

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervisor exit = %v, want context.Canceled", err)
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — a superseded card halts nothing", got)
	}
	for _, kind := range []journal.Kind{journal.KindRunHalted, journal.KindRunCompleted} {
		if n := rowsByKind(t, eng, runID, kind); n != 0 {
			t.Errorf("%s rows = %d, want none", kind, n)
		}
	}
}

// SPEC-044 CDT-719 AC1/AC4: a retry does not inherit the previous attempt's halt
// card. The ticket's ledger ends in a halt card stamped before the run's attempt
// boundary — the CDT-716 shape, where the operator answered the BC1 question and
// retried — so the new run survives its first supervision ticks: the state
// carries the boundary, no run_halted row names workflow_halt, and the run keeps
// running. The ledger is the plugin's record and stays untouched.
func TestSuperviseHaltCardFromAPriorAttemptKeepsTheRunRunning(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-716"
	ticket := "CDT-644"
	before := writeCards(t, ticket,
		cardLine(t, ticket, "proceed", "null", 92),
		cardLineTS(t, ticket, "halt", "7", 70, priorAttemptTS()))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cap := &tailCapture{decode: acpChunkText}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID,
			frameScript(grokACPFrame("Resuming the run the BC1 answer unblocked.\n"))))
	}()
	waitRunner(t, eng, runID)
	if st := state(t, eng, runID); st.AttemptTS == "" {
		t.Error("state carries no attempt boundary — the replay must project one")
	}
	time.Sleep(400 * time.Millisecond) // several poll ticks past the card

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervisor exit = %v, want context.Canceled", err)
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — a prior attempt's halt card halts nothing", got)
	}
	for _, kind := range []journal.Kind{journal.KindRunHalted, journal.KindRunCompleted} {
		if n := rowsByKind(t, eng, runID, kind); n != 0 {
			t.Errorf("%s rows = %d, want none — the retry survives its first ticks", kind, n)
		}
	}
	if after := readCards(t, ticket); string(after) != string(before) {
		t.Error("the agent wrote to the ticket's decision-card ledger")
	}
}

// AC3: a banner that lands on a run that already carries a named halt completes
// nothing. The guard is runnerExit's: the close the halt made stands, and the
// tick writes no row and signals no process.
func TestWorkflowEndWritesNothingToAHaltedRun(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-690"
	ctx := context.Background()
	ticket := "CDT-644"
	writeCards(t, ticket, cardLine(t, ticket, "halt", "7", 70))

	cap := &tailCapture{decode: acpChunkText}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	owner := a.owner()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, owner, ticket, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	seq, _, err := m.Intent(ctx, owner, token, "agent:stop:"+runID+"#1", EffectStop,
		map[string]any{"grace_s": 1, "pid": 1234})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, EffectStop,
		map[string]any{"stopped": true}); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(ctx, owner, token, run.ReasonOperatorHalt, "stopped by the operator"); err != nil {
		t.Fatal(err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
		t.Fatalf("state = %s, want halted:operator_halt", got)
	}

	// Both signals are present for the tick: the banner in the tail, the halt
	// card in the ledger — and the run is already halted by the operator.
	if _, err := cap.Write([]byte(grokACPFrame(sessionBanner+"\n") + "\n")); err != nil {
		t.Fatal(err)
	}
	proc, err := nativeAgent().Runner.Start(Spec{Command: "sh", Args: []string{"-c", "sleep 30"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Stop(0) }()

	for i := 0; i < 3; i++ {
		done, err := a.workflowEnd(ctx, m, token, runID, proc)
		if done || err != nil {
			t.Fatalf("workflowEnd tick %d = (%v, %v), want (false, nil)", i+1, done, err)
		}
	}
	if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
		t.Errorf("state = %s, want halted:operator_halt — the named halt stands", got)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 0 {
		t.Errorf("run_completed rows = %d, want none", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the operator's one", n)
	}
	if got := probePID(proc.PID()); got != processAlive {
		t.Errorf("the guard signalled the process (%s) — a halted run's tick touches nothing", got)
	}
}

// AC3: the card reading. The last card is the verdict, a corrupt line never
// breaks it, and a halt that names no blocking condition is not this signal.
// CDT-719 AC1/AC2/AC3 add the attempt boundary: a card stamped before it belongs
// to a prior attempt, a card at or after it is this attempt's verdict, and a
// card that names no readable stamp fails closed.
func TestTerminalHaltCardReading(t *testing.T) {
	const ticket = "CDT-690"
	const boundary = "2026-11-28T08:00:00Z" // cardLine's stamp is an hour after it
	cases := []struct {
		name     string
		cards    []string
		ticket   string
		boundary string
		wantBC   string
		wantHalt bool
	}{
		{"the last card is a halt at BC7", []string{
			cardLine(t, ticket, "proceed", "null", 92),
			cardLine(t, ticket, "halt", "7", 70)}, ticket, boundary, "BC7", true},
		{"the card spells BC7 as a string", []string{
			cardLine(t, ticket, "halt", `"BC7"`, 70)}, ticket, boundary, "BC7", true},
		{"the card spells 7 as a string", []string{
			cardLine(t, ticket, "halt", `"7"`, 70)}, ticket, boundary, "BC7", true},
		{"a lower-case bc spelling names the same condition", []string{
			cardLine(t, ticket, "halt", `"bc3"`, 85)}, ticket, boundary, "BC3", true},
		{"the last card proceeds", []string{
			cardLine(t, ticket, "halt", "7", 70),
			cardLine(t, ticket, "proceed", "null", 91)}, ticket, boundary, "", false},
		{"the last card is a reroute past the halt", []string{
			cardLine(t, ticket, "halt", "7", 70),
			cardLine(t, ticket, "reroute-epic", "null", 88)}, ticket, boundary, "", false},
		{"a halt card names no blocking condition", []string{
			cardLine(t, ticket, "halt", "null", 70)}, ticket, boundary, "", false},
		{"a halt card names a condition outside the closed set", []string{
			cardLine(t, ticket, "halt", "9", 70)}, ticket, boundary, "", false},
		{"a corrupt last line is skipped, the halt stands", []string{
			cardLine(t, ticket, "halt", "7", 70),
			`{"decision":"halt","blocking_cond` + "\n"}, ticket, boundary, "BC7", true},
		{"every line is corrupt", []string{`not json` + "\n"}, ticket, boundary, "", false},
		{"an empty ledger", nil, ticket, boundary, "", false},
		{"a blank line after the halt", []string{
			cardLine(t, ticket, "halt", "7", 70), "\n"}, ticket, boundary, "BC7", true},
		{"a run with no ticket", []string{
			cardLine(t, ticket, "halt", "7", 70)}, "", boundary, "", false},
		{"a ticket id that is not a file name", []string{
			cardLine(t, ticket, "halt", "7", 70)}, "../evil", boundary, "", false},
		// CDT-719: the halt leg is run-scoped.
		{"a halt card the previous attempt wrote", []string{
			cardLine(t, ticket, "proceed", "null", 92),
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T07:00:00Z")},
			ticket, boundary, "", false},
		{"the previous attempt's halt, superseded by a proceed", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T07:00:00Z"),
			cardLine(t, ticket, "proceed", "null", 91)}, ticket, boundary, "", false},
		{"a halt card stamped at the boundary is this attempt's", []string{
			cardLineTS(t, ticket, "halt", "7", 70, boundary)}, ticket, boundary, "BC7", true},
		{"a halt card stamped after the boundary is this attempt's", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T09:30:00Z")},
			ticket, boundary, "BC7", true},
		{"a halt card that names no ts fails closed", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "")}, ticket, boundary, "BC7", true},
		{"a halt card with a loose ts fails closed", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28 07:00")},
			ticket, boundary, "BC7", true},
		{"a run with no boundary fails closed", []string{
			cardLine(t, ticket, "halt", "7", 70)}, ticket, "", "BC7", true},
		{"a boundary outside the canonical shape fails closed", []string{
			cardLine(t, ticket, "halt", "7", 70)}, ticket, "not-a-time", "BC7", true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t) // the per-test $MROOT
			_ = eng
			if tc.cards != nil {
				writeCards(t, ticket, tc.cards...)
			}
			bc, ok := terminalHaltCard(tc.ticket, tc.boundary)
			if ok != tc.wantHalt || bc != tc.wantBC {
				t.Errorf("terminalHaltCard(%q, %q) = (%q, %v), want (%q, %v)",
					tc.ticket, tc.boundary, bc, ok, tc.wantBC, tc.wantHalt)
			}
		})
	}

	t.Run("a ledger that is a directory is not a verdict", func(t *testing.T) {
		eng := newEngine(t)
		_ = eng
		mroot, err := journal.MROOT()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(mroot, ".claude", "autopilot", ticket+".jsonl"), 0o755); err != nil {
			t.Fatal(err)
		}
		if bc, ok := terminalHaltCard(ticket, boundary); ok {
			t.Errorf("terminalHaltCard = (%q, true), want no verdict from a directory", bc)
		}
	})

	t.Run("the ledger path is the ticket's own file", func(t *testing.T) {
		eng := newEngine(t)
		_ = eng
		p, err := cardPath(ticket)
		if err != nil {
			t.Fatal(err)
		}
		mroot, err := journal.MROOT()
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(mroot, ".claude", "autopilot", ticket+".jsonl"); p != want {
			t.Errorf("cardPath = %q, want %q", p, want)
		}
		if _, err := cardPath("../evil"); !errors.Is(err, ErrTicketID) {
			t.Errorf("cardPath for a ticket id that is not a file name = err %v, want ErrTicketID", err)
		}
	})
}

// AC2: the banner is a line that opens with the plugin's words. A tail line that
// merely mentions them, quotes them, or is a chunk of them is not the signal,
// and the newest banner line is the one that is named.
func TestCompletionBannerNamesOnlyALineThatOpensWithIt(t *testing.T) {
	cases := []struct {
		name  string
		tail  []string
		want  string
		found bool
	}{
		{"the banner line", []string{"Timeline:", sessionBanner}, sessionBanner, true},
		{"the newest banner wins", []string{
			"Orchestration complete for CDT-1", "work", sessionBanner}, sessionBanner, true},
		{"leading whitespace is trimmed", []string{"   " + sessionBanner + "  "}, sessionBanner, true},
		{"a line that quotes it mid-sentence", []string{
			"the wrap step prints: " + sessionBanner}, "", false},
		{"a near miss", []string{"orchestration complete for CDT-690"}, "", false},
		{"a truncated banner", []string{"Orchestration complete"}, "", false},
		{"a chunk mid-stream", []string{"Orches"}, "", false},
		{"an empty tail", nil, "", false},
		{"a blank tail line", []string{"", "  "}, "", false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, ok := completionBanner(tc.tail)
			if got != tc.want || ok != tc.found {
				t.Errorf("completionBanner(%q) = (%q, %v), want (%q, %v)",
					tc.tail, got, ok, tc.want, tc.found)
			}
		})
	}
}
