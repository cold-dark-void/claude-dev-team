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
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The one-second stall limit is the C2 kill test's own number
// (killtest.StallLimitSeconds): the smallest legal value, the env layer of
// the run-budget chain, not a tuned number.
const stallLimit = "1"

// takeoverWait is how long a test waits for a dead owner's lease to age past
// its stall limit before the takeover is legal. The bound is the limit plus the
// stamp's arrival window (journal.StampResolution, SPEC-044 CDT-830 AC1) — the
// same reading Lease.Expired applies — plus a margin for the write.
const takeoverWait = 2300 * time.Millisecond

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

// supervise runs the supervisor and delivers its terminal error. The
// t.Cleanup (SPEC-061 AC1) stops the run on every exit path — a test that
// fails on the way to its own stop leaves no fake host, no `sleep`
// grandchild, and no unreaped child behind: the agent's stop kills the
// runner's whole process group.
func supervise(t *testing.T, a *Agent, eng *journal.Engine, req StartRequest) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- a.Supervise(context.Background(), eng, req) }()
	t.Cleanup(func() { _ = a.Stop(context.Background(), eng, req.RunID, time.Second) })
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
	// The steer effect closes on the runner's pipe write, which lands in the
	// kernel buffer before the child reaches `read l` — a loaded box
	// schedules the child's exec tens of milliseconds later (the M14
	// eight-way concurrent run caught exactly this). The message is already
	// in the pipe at effect close, so the bounded poll cannot mask a lost
	// steer: either the child consumes it and writes the file, or the poll
	// times out fail-closed.
	waitForMount(t, 10*time.Second, func() bool {
		_, err := os.Stat(out)
		return err == nil
	})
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
	if err := a.Stop(context.Background(), eng, runID, time.Second); err != nil {
		t.Errorf("idempotent second stop err = %v, want success", err)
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

// AC: the window between the run's start and the pidfile write is the
// admission queue's shape (SPEC-044 CDT-721-C4). Stop halts a running run
// that has no recorded runner pid — halted:operator_halt plus the slot
// release, and nothing journaled that implies a signal was sent — because a
// queued run is stoppable (AC4). Steer keeps refusing with ErrNotRunning: a
// correction has no stdin to reach. FindProcess refuses pid 0 outright — a
// signal(0) there would reach this agent's own process group.
func TestStopHaltsBeforeThePidfileAndSteerRefuses(t *testing.T) {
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
	// CDT-721-C4: the pre-pidfile window is the admission queue's shape,
	// and a queued run is stoppable — the named halt alone, nothing that
	// implies a signal is journaled. Steer stays refused: a correction has
	// no stdin to reach.
	if err := a.Stop(ctx, eng, runID, time.Second); err != nil {
		t.Fatalf("stop in the pre-pidfile window err = %v, want the named halt", err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
		t.Fatalf("state after the pre-pidfile stop = %s, want halted:operator_halt", got)
	}
	if err := a.Steer(ctx, eng, runID, "no pid yet"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("steer in the pre-pidfile window err = %v, want ErrNotRunning", err)
	}

	// No signal side effect: not one side_effect row exists (no grant was
	// open, so the stop's release is a no-op), and no pidfile was created.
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
// and a spent budget stays fenced by the machine — the gate names no budget of
// its own. halted:operator_halt is the reason that owns no budget (0), so the
// operator resume answers it and spends nothing (SPEC-044 CDT-840 AC5).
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

	t.Run("an operator halt carries no budget to spend", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		haltForResume(t, eng, runID, run.ReasonOperatorHalt)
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

	t.Run("a spent budget stays fenced by the machine", func(t *testing.T) {
		eng := newEngine(t)
		runID := "CDT-644"
		haltForResume(t, eng, runID, run.ReasonBudgetExhausted)
		req := startReq(runID, "exit 0")
		req.OperatorResume = true
		err := nativeAgent().Supervise(context.Background(), eng, req)
		if !errors.Is(err, journal.ErrBudgetExhausted) {
			t.Fatalf("supervise err = %v, want journal.ErrBudgetExhausted", err)
		}
		if got := state(t, eng, runID).Name(); got != "halted:"+run.ReasonBudgetExhausted {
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

	// sessionFrame names the session frame this capture's route sent and
	// refusedID the request id its answer carries (SPEC-044 CDT-807 AC1). The
	// zero values are the start's: `session/new`, answered under id 1.
	sessionFrame string
	refusedID    int

	// The CDT-828 readings (SPEC-044 ### CDT-828 AC1/AC2), decoded from the
	// recorded fixture frames the same way hostadapter.Capture decodes them:
	// toolTS is the stamp of the last tool frame, turnEndTS the stamp of the
	// last ended-turn frame, and answered the stamp of the answer to each
	// request id this client wrote through NoteRequestID.
	toolTS    string
	turnEnded bool
	turnEndTS string
	noted     map[int]bool
	armed     map[int]bool
	answered  map[int]string
}

// The request ids of the two session frames: the start's session/new (probe
// P-GK-ACP-1) and the resume load route's own id (SPEC-044 CDT-807 AC1).
const (
	acpStartRequestID = 1
	acpLoadRequestID  = 2
)

// refuseID is the request id this capture's route sent.
func (c *acpCapture) refuseID() int {
	if c.refusedID != 0 {
		return c.refusedID
	}
	return acpStartRequestID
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
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Result struct {
			SessionID  string `json:"sessionId"`
			StopReason string `json:"stopReason"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return
	}
	switch {
	case frame.Result.SessionID != "" && c.id == "":
		c.id = frame.Result.SessionID
	case c.id == "" && frame.ID != nil && *frame.ID == c.refuseID() && frame.Error != nil:
		c.handErr = fmt.Sprintf("code %d: %s", frame.Error.Code, frame.Error.Message)
	}
	// The CDT-828 readings (SPEC-044 ### CDT-828 AC1/AC2), mirroring the real
	// capture's decodes: the tool boundary, the ended turn, and the answer to
	// one request id this client wrote.
	ts := journal.FormatTS(time.Now().UTC())
	if frame.Method == "session/update" &&
		(frame.Params.Update.SessionUpdate == "tool_call" ||
			frame.Params.Update.SessionUpdate == "tool_call_update") {
		c.toolTS = ts
	}
	if (frame.Method == "_x.ai/session/update" &&
		frame.Params.Update.SessionUpdate == "turn_completed") ||
		(frame.Method == "" && frame.ID != nil && frame.Result.StopReason != "") {
		c.turnEnded = true
		c.turnEndTS = ts
	}
	if frame.Method == "" && frame.ID != nil && c.noted[*frame.ID] && c.armed[*frame.ID] {
		// The witness decode, the way the real capture runs it as its own
		// pass: a response that carries a result and no error answered the id.
		var answer struct {
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(line), &answer) == nil &&
			len(answer.Result) > 0 && len(answer.Error) == 0 {
			if c.answered == nil {
				c.answered = map[int]string{}
			}
			c.answered[*frame.ID] = ts
		}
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

// HandshakeSessionFrame names the session frame this capture's route sent,
// satisfying HandshakeFrameSource the way hostadapter.Capture does (SPEC-044
// CDT-807 AC1). A capture that names none is the start's `session/new`.
func (c *acpCapture) HandshakeSessionFrame() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sessionFrame == "" {
		return sessionNewFrameName
	}
	return c.sessionFrame
}

// NoteRequestID records one request id this client wrote (SPEC-044 CDT-829
// AC2), so the capture recognises the response that answers it.
func (c *acpCapture) NoteRequestID(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.noted == nil {
		c.noted = map[int]bool{}
	}
	c.noted[id] = true
}

// ToolBoundary answers the CDT-828 AC1 boundary reading the way
// hostadapter.Capture does: the stamp of the last tool frame the stream
// decoded, and true — the host names tool frames. ACP is such a host, so the
// second answer is never false here.
func (c *acpCapture) ToolBoundary() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.toolTS, true
}

// ArmSteerAnswer starts the watch on one request id, dropping any answer the
// id drew before the arm (SPEC-044 CDT-828 AC2), the way hostadapter.Capture
// does.
func (c *acpCapture) ArmSteerAnswer(requestID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.armed == nil {
		c.armed = map[int]bool{}
	}
	c.armed[requestID] = true
	delete(c.answered, requestID)
}

// SteerAnswer answers the CDT-828 AC2 witness: the stamp of the answer to one
// request id this client wrote, "" when nothing answered it (SPEC-057
// CDT-855-C1 AC3 carries the error message beside the stamp; this fixture
// records successful answers alone).
func (c *acpCapture) SteerAnswer(requestID int) (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.answered[requestID], ""
}

// DisarmSteerAnswer ends the watch on one request id after its pair closed
// (SPEC-057 CDT-855-C1 AC5).
func (c *acpCapture) DisarmSteerAnswer(requestID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.armed, requestID)
	delete(c.answered, requestID)
}

// TurnEnded reports the session's own end signal (CDT-690 AC2).
func (c *acpCapture) TurnEnded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnEnded
}

// TurnEndTS reports the stamp of the last ended-turn frame (SPEC-044 CDT-826
// AC2), "" when the stream has named none.
func (c *acpCapture) TurnEndTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnEndTS
}

// feed writes recorded fixture lines through the capture's own byte path, so
// the mirror decodes the fixture's bytes and nothing synthesised for the test.
func (c *acpCapture) feed(t *testing.T, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if _, err := c.Write([]byte(l + "\n")); err != nil {
			t.Fatalf("feed %q: %v", l, err)
		}
	}
}

// fixtureLines reads one recorded ACP frame fixture out of
// control-plane/hostadapter/testdata — the file's home — as its frame lines,
// in recording order.
func fixtureLines(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(fixturePath(t, name))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s carries no frames", name)
	}
	return out
}

// The probe transcript's layout: the frames the agent answered with, then the
// three frames the probe's client sent, with acpCWDToken where the probe named
// its scratch directory.
const (
	acpServerFrameCount = 4
	acpClientFrameCount = 3
	acpCWDToken         = "__CWD__"
)

// fixturePath is one recorded fixture's absolute path — the form a child script
// takes in its environment, and the file fixtureLines reads.
func fixturePath(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "hostadapter", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("the recorded fixture %s: %v", name, err)
	}
	return p
}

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
		strings.Contains(h.Detail, "session/load") ||
		!strings.Contains(h.Detail, "session load was superseded") {
		t.Errorf("halt = %+v, want a reason that names the handshake failure "+
			"and the start's session/new frame (SPEC-044 CDT-807 AC1)", h)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want exactly one", n)
	}
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID != 0 {
		t.Errorf("pidfile survived the halt: %+v (err %v)", rec, err)
	}
}

// AC1 (CDT-807): a refused `session/load` is named by its own frame. The
// resume's handshake sends `session/load` under a request id of its own, and
// the capture reads the refusal by that id, so the halt detail names
// `session/load` and never `session/new` — the start's wording above is
// unchanged.
func TestSuperviseHandshakeHaltsOnTheSessionLoadError(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-807"
	acpFiles(t)
	cap := &acpCapture{sessionFrame: "session/load", refusedID: acpLoadRequestID}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}

	// The child answers the load handshake with the refusal and idles: the
	// resumed session never opened, so the run gets a name, not a ride.
	req := startReq(runID,
		`read a; read b; read c; `+
			`printf '%s\n' '{"jsonrpc":"2.0","id":2,"error":{"code":-32603,`+
			`"message":"session load was superseded"}}'; `+
			`sleep 30`)
	req.Handshake = acpHandshakeFrames

	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, ErrHandshakeFailed) {
		t.Fatalf("supervise err = %v, want ErrHandshakeFailed", err)
	}
	if st := state(t, eng, runID); st.Name() != "halted:handshake_failed" {
		t.Fatalf("state = %s, want the named halt", st.Name())
	}
	h := haltedRow(t, eng, runID)
	if !strings.Contains(h.Detail, "session/load") ||
		strings.Contains(h.Detail, "session/new") ||
		!strings.Contains(h.Detail, "session load was superseded") {
		t.Errorf("halt = %+v, want a detail that names the refused session/load "+
			"frame and carries its message", h)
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

	if err := a.runnerExit(ctx, m, token, runID, proc, exitErr, &handshake{}, nil); err != nil {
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

// bannerTicket is the ticket sessionBanner names. Since SPEC-044 CDT-805 AC1
// the banner is this run's end signal only when the run carries that ticket, so
// a test that wants its banner leg to fire names it in its start request.
const bannerTicket = "CDT-690"

// bannerFor is the plugin's banner line for one ticket.
func bannerFor(ticket string) string { return "Orchestration complete for " + ticket }

// tailCapture is the test shape of hostadapter.Capture for the two steerable
// transports: it decodes the session's visible text out of the host's frames
// and keeps the completed lines, so it satisfies BannerSource the way the real
// capture does. The real parser lives in control-plane/hostadapter and the
// agent asks for the reading — it never parses host output itself.
// COPY-ACCEPTED: divergence-expected — hostadapter imports this package, so the
// real capture cannot be imported here. It reads the same frame fields as
// hostadapter.Capture and keeps the same tail bound.
type tailCapture struct {
	mu     sync.Mutex
	decode func(line string) string
	// turnEnd is the capture's turn-end decoder, the SPEC-044 CDT-812 AC1c
	// mirror of the host spec's TurnEndFromLine. nil is a host that names no
	// turn-end frame: the capture reports no ended turn for it.
	turnEnd     func(line string) bool
	line        []byte
	pending     []byte
	lines       []string
	turnEndSeen bool
	// turnEndTS is the stamp of the LAST ended-turn frame the mirror decoded —
	// the TurnEndTS mirror of control-plane/hostadapter/capture.go (SPEC-044
	// CDT-826 AC2).
	turnEndTS time.Time
	// turnEndAt is the mirror's clock for that stamp; nil is time.Now. A proof
	// that orders the ended turn beside the ship card names its own clock.
	turnEndAt func() time.Time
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
		line := string(c.line)
		if c.turnEnd != nil && c.turnEnd(line) {
			c.turnEndSeen = true
			c.turnEndTS = c.clock()
		}
		c.appendText(c.decode(strings.TrimSpace(line)))
	}
	c.line = c.line[:0]
}

// clock is the mirror's stamp clock: the named clock when the proof brought one,
// the wall clock otherwise — the capture's own stamping shape (SPEC-044
// CDT-826 AC2).
func (c *tailCapture) clock() time.Time {
	if c.turnEndAt != nil {
		return c.turnEndAt()
	}
	return time.Now().UTC()
}

// stampTurnEndAt pins the mirror's stamp clock to one instant, so a proof orders
// the ended turn beside the ship card and the release commit by stamp and not by
// clock luck (SPEC-044 CDT-826 AC2).
func (c *tailCapture) stampTurnEndAt(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turnEndAt = func() time.Time { return at }
}

// TurnEnded reports the ended-turn reading (SPEC-044 CDT-812 AC1c) — the
// TurnEnded mirror of control-plane/hostadapter/capture.go.
func (c *tailCapture) TurnEnded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnEndSeen
}

// TurnEndTS reports the stamp of the last ended-turn frame the mirror decoded,
// "" when it has decoded none (SPEC-044 CDT-826 AC2) — the TurnEndTS mirror of
// control-plane/hostadapter/capture.go.
func (c *tailCapture) TurnEndTS() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turnEndTS.IsZero() {
		return ""
	}
	return journal.FormatTS(c.turnEndTS)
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

// rowOfKind is the run's last journal row of one kind — the row a proof reads
// its payload or its stamp from.
func rowOfKind(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) journal.Event {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var last journal.Event
	found := false
	for _, r := range rows {
		if r.Kind == kind {
			last, found = r, true
		}
	}
	if !found {
		t.Fatalf("run %s carries no %s row", runID, kind)
	}
	return last
}

// payloadOfKind is the payload of the run's last row of one kind.
func payloadOfKind(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) json.RawMessage {
	t.Helper()
	return rowOfKind(t, eng, runID, kind).Payload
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
//
// The read is bounded, not immediate. The close journals the terminal row first
// and takes the host process and its records after it (Agent.completeRun:
// Machine.Complete → stopQuiet → removeRunFiles), so a test that watches for the
// row and reads the trail at once races the removal. The removal lands after
// stopQuiet, which grants the child DefaultGrace, so the bound covers that grace
// plus slack. The CDT-832 lane run caught the unbounded read under load.
func assertRunFilesGone(t *testing.T, runID string) {
	t.Helper()
	deadline := time.Now().Add(DefaultGrace + 5*time.Second)
	for {
		rec, pidErr := readPIDFile(runID)
		_, statErr := os.Stat(steerPath(runID))
		pidGone := pidErr != nil || rec.RunnerPID == 0
		if pidGone && os.IsNotExist(statErr) {
			return
		}
		if time.Now().After(deadline) {
			if !pidGone {
				t.Errorf("pidfile survived the close: %+v (err %v)", rec, pidErr)
			}
			if !os.IsNotExist(statErr) {
				t.Errorf("steer file stat err = %v, want not exist", statErr)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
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
// The line's bytes come from the shared testutil builder, the one owner of the
// frozen 20-key ledger shape skills/autopilot/append-card.sh writes.
func cardLineTS(t *testing.T, ticket, decision, bcRaw string, confidence int, ts string) string {
	t.Helper()
	return testutil.CardLine(testutil.Card{
		TS:                ts,
		RunID:             "CDT-690",
		TicketID:          ticket,
		Gate:              "ship-choice",
		Decision:          decision,
		DecidedBy:         "autopilot",
		Confidence:        confidence,
		BlockingCondition: json.RawMessage(bcRaw),
		Rationale:         "the ship gate is blocked",
		Budget: testutil.Budget{
			Iteration:  json.RawMessage("3"),
			WallClockS: json.RawMessage("1800"),
		},
		Actor: "autopilot",
	})
}

// currentAttemptTS is a card stamp the run's own attempt writes: a stamp at or
// after any run's attempt boundary (SPEC-044 CDT-719 AC2). The supervision tests
// run on the real clock, so a fixed stamp is a race with the run's start.
func currentAttemptTS() string { return journal.FormatTS(currentAttemptClock()) }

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

// writeChildCards lays down one nested child ledger (<ticket>-<child>.jsonl)
// under the test's $MROOT — the file an epic walker's child writes beside the
// ticket's own ledger (SPEC-044 CDT-731 AC1).
func writeChildCards(t *testing.T, ticket, child string, cards ...string) []byte {
	t.Helper()
	return writeCards(t, ticket+"-"+child, cards...)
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
	// decision-card is needed for a run that finished. The run carries the
	// ticket the banner names — the CDT-805 AC1 pin.
	req := startReq(runID, frameScript(
		frame("Shipping the release.\n"),
		frame(sessionBanner+"\n"),
		frame("Timeline:\n"),
	))
	req.Ticket = bannerTicket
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

// --- SPEC-044 CDT-805: a completion banner ends only the run that printed it ---

// twinRun is one run of the CDT-805 two-run fixture: its own session capture,
// its own host child, and the channel its supervision returns on.
type twinRun struct {
	cap    *tailCapture
	done   chan error
	cancel context.CancelFunc
}

// startTwinRun supervises one fixture run on the shared agent with a native
// runner of its own — the shape the host adapter drives, where one
// Adapter.Start carries one capture. The run's ticket is its run id, so
// bannerFor(runID) is that run's own banner line.
func startTwinRun(t *testing.T, a *Agent, eng *journal.Engine, runID string,
	frames ...string) *twinRun {
	t.Helper()
	cap := &tailCapture{decode: acpChunkText}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req := startReq(runID, frameScript(frames...))
	req.Ticket = runID
	req.Host = admissionHost
	r := &twinRun{cap: cap, done: make(chan error, 1), cancel: cancel}
	go func() {
		r.done <- a.SuperviseWithRunner(ctx, eng, req,
			Native{Stdout: cap, Stderr: io.Discard})
	}()
	waitRunner(t, eng, runID)
	return r
}

// writeHostRunCap raises the fixture host's run limit so both fixture runs are
// admitted at once — the parallel shape of the incident.
func writeHostRunCap(t *testing.T, limit int) {
	t.Helper()
	path := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "dev-team")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"version":1,"host_run_limit":{%q:%d}}`, admissionHost, limit)
	if err := os.WriteFile(filepath.Join(path, "models.local.json"),
		[]byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// completedMatched is the run's run_completed result.matched line.
func completedMatched(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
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
	if row.Result.Signal != "banner" || row.Result.ExitCode != 0 {
		t.Errorf("run_completed result = %+v, want exit_code 0, signal banner", row.Result)
	}
	return row.Result.Matched
}

// bannerIsolatesTwoRuns is the CDT-805 AC2 regression: one agent supervises two
// runs at once, each over its own capture. The carrier's session carries the
// printer's banner line — a banner naming a ticket this run does not supervise —
// and the printer's session prints its own banner, then both idle. Exactly one
// run closes: the printer. The carrier keeps running with its host process
// alive, its session and slot intact, and its supervision loop resident. Then
// the carrier's own banner lands in its own capture — after the sibling's start —
// and the carrier closes on it: the scan reads that run's tail alone, and a
// later start moves nothing (AC1/AC3).
//
// carrierFirst names the start order. True is the incident's shape (the
// banner's run starts last, so the shared seam of the defect fed its tail to
// the other run's tick); false is the reverse, which proves the first-started
// run still reads its own tail once the second run has started.
func bannerIsolatesTwoRuns(t *testing.T, carrierFirst bool) {
	t.Helper()
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir()) // no global layer: the shipped caps stand
	writeHostRunCap(t, 2)         // both fixture runs are admitted at once
	q := admissionQueue(t, eng)
	a := nativeAgent() // the node's runner selection; each run brings its own

	carrier, printer := "CDT-805-A", "CDT-805-B"
	if !carrierFirst {
		carrier, printer = printer, carrier
	}
	line := bannerFor(printer) // the printer's banner, echoed by the carrier
	first, second := carrier, printer
	if !carrierFirst {
		first, second = printer, carrier
	}
	carrierFrames := []string{
		grokACPFrame("Reading the sibling wrap output.\n"),
		grokACPFrame(line + "\n"),
	}
	printerFrames := []string{
		grokACPFrame("Shipping the release.\n"),
		grokACPFrame(line + "\n"),
	}
	runs := map[string]*twinRun{}
	for _, id := range []string{first, second} {
		frames := printerFrames
		if id == carrier {
			frames = carrierFrames
		}
		runs[id] = startTwinRun(t, a, eng, id, frames...)
	}

	// The printer closes on its own banner and nothing else does.
	waitsFor(t, "the printer's completion on its own banner", func() bool {
		return state(t, eng, printer).Name() == "completed"
	})
	if n := rowsByKind(t, eng, printer, journal.KindRunCompleted); n != 1 {
		t.Errorf("printer run_completed rows = %d, want exactly one", n)
	}
	if got := completedMatched(t, eng, printer); got != line {
		t.Errorf("printer matched = %q, want %q", got, line)
	}
	if got := slotStateOf(t, q, printer); got != queue.SlotReleased {
		t.Errorf("printer's slot = %q, want released — the completion frees it", got)
	}
	if err := <-runs[printer].done; err != nil {
		t.Fatalf("printer supervise err = %v, want nil", err)
	}

	// The carrier is untouched by its sibling's banner.
	if got := state(t, eng, carrier).Name(); got != "running" {
		t.Fatalf("carrier state = %s, want running — a sibling's banner ends nothing", got)
	}
	for _, kind := range []journal.Kind{
		journal.KindRunCompleted, journal.KindRunHalted, journal.KindRunFailed,
	} {
		if n := rowsByKind(t, eng, carrier, kind); n != 0 {
			t.Errorf("carrier %s rows = %d, want none", kind, n)
		}
	}
	for _, effect := range []string{journal.EffectSlotRelease, EffectStop} {
		if n := countEffectRows(t, eng, carrier, effect); n != 0 {
			t.Errorf("carrier %s rows = %d, want none — no stop, no slot release", effect, n)
		}
	}
	if got := probePID(spawnedPID(t, eng, carrier)); got != processAlive {
		t.Errorf("carrier host process reads %s, want %s — the session is untouched",
			got, processAlive)
	}
	if rec, err := readPIDFile(carrier); err != nil || rec.RunnerPID == 0 {
		t.Errorf("carrier handover record = %+v (err %v), want its runner pid", rec, err)
	}
	if got := slotStateOf(t, q, carrier); got != queue.SlotHeld {
		t.Errorf("carrier's slot = %q, want held", got)
	}
	select {
	case err := <-runs[carrier].done:
		t.Fatalf("the carrier's supervision ended: %v", err)
	default:
	}

	// The carrier's own banner lands in its own capture, after the sibling's
	// start: this run's tail is the scan's only source.
	if _, err := runs[carrier].cap.Write(
		[]byte(grokACPFrame(bannerFor(carrier)+"\n") + "\n")); err != nil {
		t.Fatal(err)
	}
	waitsFor(t, "the carrier's completion on its own tail", func() bool {
		return state(t, eng, carrier).Name() == "completed"
	})
	if n := rowsByKind(t, eng, carrier, journal.KindRunCompleted); n != 1 {
		t.Errorf("carrier run_completed rows = %d, want exactly one", n)
	}
	if got := completedMatched(t, eng, carrier); got != bannerFor(carrier) {
		t.Errorf("carrier matched = %q, want %q — the run's own banner",
			got, bannerFor(carrier))
	}
	runs[carrier].cancel()
	if err := <-runs[carrier].done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("carrier supervise err = %v", err)
	}
}

// AC2, the incident's order: the run that prints its banner starts last.
func TestSuperviseABannerCompletesOnlyItsOwnRun(t *testing.T) {
	bannerIsolatesTwoRuns(t, true)
}

// AC2, the reverse order: the run that prints its banner starts first, so the
// run that started last is the one the shared seam used to read.
func TestSuperviseABannerCompletesOnlyItsOwnRunInReverseStartOrder(t *testing.T) {
	bannerIsolatesTwoRuns(t, false)
}

// terminalCardHaltsTheRun is the halt leg on one steerable transport
// (CDT-690 AC3, run-scoped by CDT-719 AC2): the ticket's ledger ends in a
// decision-card halt at BC7 that this attempt wrote, so the run lands in the
// named halt halted:workflow_halt and parks there (SPEC-044 CDT-731 AC1/D8)
// — the host session stays alive, the run files stay, and the supervision
// loop keeps ticking from the halted state. The session also prints the
// success banner: the halt wins, and the run is never completed. The ledger
// is the plugin's record — the agent reads it and writes nothing.
//
// child names the nested child ledger the halt card lands in instead of the
// ticket's own file (SPEC-044 CDT-731 AC1): the epic walker's child writes
// its cards beside the ticket's ledger — the CDT-716 shape the own-file read
// missed — and the union read must still halt on it. Empty reads the own
// ledger, the pre-CDT-731 shape.
func terminalCardHaltsTheRun(t *testing.T, decode func(string) string, frame func(string) string, child string) {
	t.Helper()
	eng := newEngine(t)
	runID := "CDT-690"
	ticket := bannerTicket // reqWithFrames' ticket — the banner's ticket (CDT-805 AC1)
	own := []string{cardLine(t, ticket, "proceed", "null", 92)}
	var before []byte
	var childBefore []byte
	if child == "" {
		before = writeCards(t, ticket, append(own,
			cardLineTS(t, ticket, "halt", "7", 70, currentAttemptTS()))...)
	} else {
		before = writeCards(t, ticket, own...)
		childBefore = writeChildCards(t, ticket, child,
			cardLineTS(t, ticket+"-"+child, "halt", "7", 70, currentAttemptTS()))
	}

	cap := &tailCapture{decode: decode}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, reqWithFrames(frame))
	}()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	h := haltedRow(t, eng, runID)
	if h.Reason != run.ReasonWorkflowHalt {
		t.Errorf("halt reason = %q, want %q", h.Reason, run.ReasonWorkflowHalt)
	}
	if !strings.Contains(h.Detail, "bc=BC7") || !strings.Contains(h.Detail, "terminal autopilot card") {
		t.Errorf("halt detail = %q, want the blocking condition and the card it names", h.Detail)
	}
	if !strings.Contains(h.Detail, "gate=ship-choice") ||
		!strings.Contains(h.Detail, "rationale=the ship gate is blocked") {
		t.Errorf("halt detail = %q, want the gate and the rationale the card asked at", h.Detail)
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
	// Parked: the host session stays alive and the run files stay — the
	// session that asked the question is the one that hears the answer.
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s — a parked run keeps its session",
			got, processAlive)
	}
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID == 0 {
		t.Errorf("the park removed the handover record: %+v (err %v)", rec, err)
	}
	// The supervision loop keeps ticking from the halted state: the parked
	// run's heartbeats keep landing past the halt (AC2).
	beats := rowsByKind(t, eng, runID, journal.KindHeartbeat)
	waitsFor(t, "a heartbeat from the parked run", func() bool {
		return rowsByKind(t, eng, runID, journal.KindHeartbeat) > beats
	})
	if got := state(t, eng, runID).Name(); got != "halted:workflow_halt" {
		t.Errorf("state after the parked beat = %s, want halted:workflow_halt", got)
	}

	// The park ends on the run's close, not on the halt: the cancelled ctx is
	// the M8 quiet shutdown, which writes no row.
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervise err = %v, want context.Canceled", err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:workflow_halt" {
		t.Errorf("state after the shutdown = %s, want the park to stand", got)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 0 {
		t.Errorf("run_completed rows = %d, want none — a halted workflow is not completed", n)
	}
	if after := readCards(t, ticket); string(after) != string(before) {
		t.Error("the agent wrote to the ticket's decision-card ledger")
	}
	if child != "" {
		if after := readCards(t, ticket+"-"+child); string(after) != string(childBefore) {
			t.Error("the agent wrote to the nested child's decision-card ledger")
		}
	}
}

// reqWithFrames is the halting run's start: a session that reports the blocked
// gate, prints the banner the wrap step prints on a ship stop, and idles. The
// run carries the banner's ticket, so the halt leg wins over a banner that is
// this run's own end signal (CDT-690 AC3, CDT-805 AC1).
func reqWithFrames(frame func(string) string) StartRequest {
	req := startReq("CDT-690", frameScript(
		frame("The ship gate is blocked at the confidence floor.\n"),
		frame(sessionBanner+"\n"),
	))
	req.Ticket = bannerTicket
	return req
}

// AC3 on Grok ACP stdio: the terminal halt card halts the run, banner and all.
func TestSuperviseTerminalHaltCardHaltsTheRunOverGrokACP(t *testing.T) {
	terminalCardHaltsTheRun(t, acpChunkText, grokACPFrame, "")
}

// AC3 on omp RPC: the same halt on the JSONL stream's deltas.
func TestSuperviseTerminalHaltCardHaltsTheRunOverOmpRPC(t *testing.T) {
	terminalCardHaltsTheRun(t, ompDeltaText, ompRPCFrame, "")
}

// CDT-731 AC1 on Grok ACP stdio: the halt card lands in the epic walker's
// nested child ledger — the CDT-716 shape — and the union read halts the run
// on it within the same tick, banner and all.
func TestSuperviseTerminalHaltCardInANestedChildLedgerHaltsTheRunOverGrokACP(t *testing.T) {
	terminalCardHaltsTheRun(t, acpChunkText, grokACPFrame, "C3")
}

// CDT-731 AC1 on omp RPC: the same halt from the nested child ledger's cards.
func TestSuperviseTerminalHaltCardInANestedChildLedgerHaltsTheRunOverOmpRPC(t *testing.T) {
	terminalCardHaltsTheRun(t, ompDeltaText, ompRPCFrame, "C3")
}

// SPEC-044 CDT-731 AC2: a parked run stays parked. The still-open session's
// heartbeats and progress rows keep landing from halted:workflow_halt and
// move nothing but their own readings — the state and the halt row stand, and
// no completion or failure follows the park.
func TestSuperviseParkedRunKeepsItsRows(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-731"
	ticket := "CDT-644" // startReq's ticket
	// The `run_progress` row lands at the coalesced cadence (SPEC-062 AC3):
	// 60 s, shortened by the run's own no-progress half-bound. The suite's stall
	// limit is 1 s, so the test pins a 1 s bound too and gets the 500 ms cadence
	// inside its own wait window.
	t.Setenv(run.EnvNoProgressLimit, "1")
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))

	pc := &progressCapture{}
	a := &Agent{Runner: Native{Stdout: pc, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID,
			`while :; do printf 'working\n'; sleep 0.05; done`))
	}()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	beats := rowsByKind(t, eng, runID, journal.KindHeartbeat)
	progress := len(progressRows(t, eng, runID))
	waitsFor(t, "heartbeats past the park", func() bool {
		return rowsByKind(t, eng, runID, journal.KindHeartbeat) >= beats+2
	})
	waitsFor(t, "progress rows past the park", func() bool {
		return len(progressRows(t, eng, runID)) > progress
	})

	st := state(t, eng, runID)
	if st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want halted:workflow_halt — the rows move no state", st.Name())
	}
	if st.Halt == nil || st.Halt.Reason != run.ReasonWorkflowHalt {
		t.Errorf("the halt row did not stand: %+v", st.Halt)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted) +
		rowsByKind(t, eng, runID, journal.KindRunFailed); n != 0 {
		t.Errorf("terminal rows = %d, want none — the parked run waits", n)
	}
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s — the parked session stays open",
			got, processAlive)
	}
}

// SPEC-044 CDT-751 AC2: a later override clears a parked run. The run parks
// on a genuine halt card, the override card lands in the ledger after the
// park, and the supervision loop's poll tick re-reads the terminal card from
// the parked state, finds no halt, and journals run_resumed (reason
// workflow_halt) — the run carries back to running within a tick, the host
// session and its run files carrying through, and the loop keeps ticking
// against the resume row's fresh boundary. Heartbeats and progress never
// un-park: the state stays parked until the override lands.
func TestSuperviseParkedRunResumesWhenTheTerminalCardStopsBeingAHalt(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-751"
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))

	r := startCardLegRun(t, eng, runID)
	r.waitParked(t)
	// The parked rows move only their own fields: a heartbeat past the park
	// while the state stands is the loop ticking from the parked state, and
	// it must not have un-parked anything.
	if st := r.ticksPast(t, 1); st.Name() != "halted:workflow_halt" {
		t.Fatalf("a parked beat moved the state to %s, want the park to stand", st.Name())
	}

	// The override card lands in the ledger after the park: a later non-halt
	// card is the set's terminal one, so the halt the run parked on no longer
	// stands. The append is the plugin's write — the agent touches nothing.
	before := readCards(t, ticket)
	override := cardLineTS(t, ticket, "proceed", "null", 91,
		journal.FormatTS(time.Now().UTC().Add(2*time.Hour)))
	writeCards(t, ticket, string(before)+override)

	waitsFor(t, "the override to clear the park", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	if n := resumedRows(t, eng, runID); n != 1 {
		t.Errorf("run_resumed rows = %d, want exactly one", n)
	}
	if got := resumedReason(t, eng, runID); got != run.ReasonWorkflowHalt {
		t.Errorf("resume reason = %q, want %q", got, run.ReasonWorkflowHalt)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one — the clear adds no halt row", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 0 {
		t.Errorf("run_completed rows = %d, want none — the resumed run carries on", n)
	}
	// The session, its run files, and the loop carry through the clear.
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s — the clear keeps the session",
			got, processAlive)
	}
	if rec, err := readPIDFile(runID); err != nil || rec.RunnerPID == 0 {
		t.Errorf("the clear removed the handover record: %+v (err %v)", rec, err)
	}
	if st := r.ticksPast(t, 2); st.Name() != "running" {
		t.Errorf("state past the resumed beats = %s, want running", st.Name())
	}
	if after := readCards(t, ticket); string(after) != string(before)+override {
		t.Error("the agent wrote to the ticket's decision-card ledger")
	}
	r.quietShutdown(t)
}

// SPEC-044 CDT-751 AC4 / CDT-731 AC2 amended: a parked run stays parked
// while the set's terminal card is a halt. The poll tick re-reads the card
// from the parked state every tick, and the standing halt moves nothing —
// the park's one run_halted row stands, no second halt lands behind the
// re-read, and the state stays parked across the ticks.
func TestSuperviseParkedRunStaysParkedWhileTheHaltCardStands(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-751"
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))

	r := startCardLegRun(t, eng, runID)
	r.waitParked(t)
	// Several ticks of the resident loop past the park: heartbeats land from
	// the parked state and each tick re-reads the standing halt card.
	st := r.ticksPast(t, 3)
	if st.Name() != "halted:workflow_halt" {
		t.Errorf("state past the parked beats = %s, want the park to stand", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want exactly one — the re-read re-halts nothing", n)
	}
	if n := resumedRows(t, eng, runID); n != 0 {
		t.Errorf("run_resumed rows = %d, want none while the halt stands", n)
	}
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s — the parked session stays open",
			got, processAlive)
	}
	r.quietShutdown(t)
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-814 — the card a park consumed is the prior attempt's verdict
// ---------------------------------------------------------------------------

// SPEC-044 CDT-814 AC1/AC2: the same-second boundary. Journal stamps carry
// seconds (journal.FormatTS), so when the halt card, the park, and the
// correction's run_resumed row land in one wall-clock second — the normal case,
// because the park lands within one poll tick of the card — the consumed card
// carries the resumed attempt's own boundary stamp and CDT-719 AC1's
// card.Before(boundary) guard is false on equal stamps. The fixture pins that
// shape by construction: the card is re-stamped to the resume row's own stamp
// after the resume lands, so the seconds are equal by the fixture, not by clock
// luck. The consumed card is the prior attempt's verdict, so the resumed run
// reaches running and stays there and journals no second halt row; a card the
// resumed attempt writes after it — the same stamp, the next position of the
// append-only ledger — still parks (AC2's other side).
func TestSuperviseTheConsumedHaltCardNeverReHaltsTheResumedAttempt(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-814"
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))

	r := startCardLegRun(t, eng, runID)
	r.waitParked(t)

	// The operator's correction: the one machine call the corrections verb
	// makes, on the loop's live owner and token.
	st := state(t, eng, runID)
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	if err := m.Resume(context.Background(), st.Owner, st.Token); err != nil {
		t.Fatalf("the correction's resume: %v", err)
	}
	// The same-second trigger, pinned: the consumed card re-stamped to the
	// resume row's own stamp, so the card and the boundary are one second.
	resumeTS := state(t, eng, runID).AttemptTS
	if resumeTS == "" {
		t.Fatal("the resume row left no attempt boundary")
	}
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, resumeTS))

	// The resumed attempt reads the ledger over several poll ticks: the card
	// its park consumed halts nothing, and the run keeps running.
	time.Sleep(parkWindow)
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — the card the park consumed is the "+
			"prior attempt's verdict, whatever journal second it shares with the "+
			"resume row (attempt boundary %q)", got, resumeTS)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one — the consumed card "+
			"re-halts nothing", n)
	}
	if n := resumedRows(t, eng, runID); n != 1 {
		t.Errorf("run_resumed rows = %d, want the correction's one", n)
	}

	// AC2's other side: a genuinely new halt card of the resumed attempt —
	// the same stamp, the next position of the append-only ledger — parks.
	before := readCards(t, ticket)
	writeCards(t, ticket, string(before)+cardLineTS(t, ticket, "halt", "7", 70, resumeTS))
	r.waitParked(t)
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 2 {
		t.Errorf("run_halted rows = %d, want the park and the re-park — a card "+
			"the resumed attempt writes after the consumed one still halts", n)
	}
	r.quietShutdown(t)
}

// SPEC-044 CDT-814 AC2: the read's identity rule. The consumed card is named by
// its position in the append-only ledger (SPEC-033 M13) — file and line —
// because its stamp is the boundary's own second and orders nothing. Every card
// at or before that position of that ledger is the prior attempt's verdict; a
// card after it keeps its power to halt, at the same stamp.
func TestTerminalHaltCardSkipsTheCardAParkConsumed(t *testing.T) {
	eng := newEngine(t)
	_ = eng
	const ticket = "CDT-814"
	const boundary = "2026-11-28T08:00:00Z" // cardLine's stamp is an hour after it
	own, err := cardPath(ticket)
	if err != nil {
		t.Fatal(err)
	}
	writeCards(t, ticket,
		cardLine(t, ticket, "proceed", "null", 92),
		cardLine(t, ticket, "halt", "7", 70))

	halt, at, ok := terminalHaltCard(ticket, boundary, nil, CardLink{})
	if !ok || halt.bc != "BC7" {
		t.Fatalf("terminalHaltCard = (%q, %v), want the BC7 halt", halt.bc, ok)
	}
	if at.path != own || at.index != 1 {
		t.Fatalf("the terminal card is %s line %d, want %s line 1 — the halt's "+
			"position in the ledger", at.path, at.index, own)
	}

	var consumed parkConsumed
	consumed.note(at.path, at.index)
	if _, _, ok := terminalHaltCard(ticket, boundary, &consumed, CardLink{}); ok {
		t.Error("the consumed card answered a halt — the card a park consumed is the " +
			"prior attempt's verdict for the attempt it resumed")
	}

	// A card the resumed attempt appends after the consumed one carries the
	// same stamp and is the verdict.
	before := readCards(t, ticket)
	writeCards(t, ticket, string(before)+cardLine(t, ticket, "halt", "3", 70))
	halt, at, ok = terminalHaltCard(ticket, boundary, &consumed, CardLink{})
	if !ok || halt.bc != "BC3" {
		t.Fatalf("terminalHaltCard after the append = (%q, %v), want the BC3 halt",
			halt.bc, ok)
	}
	if at.path != own || at.index != 2 {
		t.Errorf("the terminal card is %s line %d, want %s line 2", at.path, at.index, own)
	}

	// The newest park's card stands: every card at or before it in that
	// append-only ledger is older than the park that answered it.
	consumed.note(at.path, at.index)
	if _, _, ok := terminalHaltCard(ticket, boundary, &consumed, CardLink{}); ok {
		t.Error("a card at or before the newest consumed card answered a halt")
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-751 — the equal-stamp order parks nothing, and the park clears
// ---------------------------------------------------------------------------

// resumedReason is the reason the run's last run_resumed row carries.
func resumedReason(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	var p journal.ResumePayload
	if err := json.Unmarshal(payloadOfKind(t, eng, runID, journal.KindRunResumed), &p); err != nil {
		t.Fatal(err)
	}
	return p.Reason
}

// clearKeepsTheLeaseInsideTheWindow is the park-clear proofs' AC8 cadence check
// read from the journal's rows (SPEC-044 CDT-830 AC3). The rows up to the
// clear's own run_resumed row are replayed and read with the one stall reading
// every reader uses, so the proof names the property the wall-clock budget stood
// for: the lease the parked loop keeps heartbeating never ages into the
// takeover's window while the park waits for the override. The budget it
// replaces (5 × pollInterval of wall clock) measured the scheduler instead — a
// loaded runner spends it in the deschedule between the card write and the
// loop's read, which says nothing about the lease.
func clearKeepsTheLeaseInsideTheWindow(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var resume journal.Event
	found := false
	for _, r := range rows {
		if r.Kind == journal.KindRunResumed {
			resume, found = r, true
		}
	}
	if !found {
		t.Fatal("the clear journaled no run_resumed row")
	}
	var upto []journal.Event
	for _, r := range rows {
		if r.Seq > resume.Seq {
			break
		}
		upto = append(upto, r)
	}
	st, err := journal.Replay(upto)
	if err != nil {
		t.Fatal(err)
	}
	at, err := journal.ParseTS(resume.TS)
	if err != nil {
		t.Fatalf("run_resumed row ts %q: %v", resume.TS, err)
	}
	if _, quiet, stalled := st.StallReading(at); stalled {
		t.Errorf("the run read stalled (%s quiet past the limit) on the state the clear's row lands on — "+
			"the lease the parked loop keeps heartbeating aged into the takeover's window before the clear", quiet)
	}
}

// cardLegRun is one CDT-751 proof run: a supervision loop over a session that
// prints and never exits, so the decision-card leg is the only signal the loop
// can act on — no banner, no handshake, no exit. Its fixtures are laid down
// before it starts, so the card leg's first read sees the whole ledger set and
// no write/read race is inside the fixture.
type cardLegRun struct {
	eng    *journal.Engine
	runID  string
	cancel context.CancelFunc
	done   <-chan error
}

func startCardLegRun(t *testing.T, eng *journal.Engine, runID string) *cardLegRun {
	t.Helper()
	pc := &progressCapture{}
	a := &Agent{Runner: Native{Stdout: pc, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID,
			`while :; do printf 'working\n'; sleep 0.05; done`))
	}()
	return &cardLegRun{eng: eng, runID: runID, cancel: cancel, done: done}
}

// beats is the run's heartbeat count. The loop's poll tick is pollInterval
// (100 ms) and its heartbeat is half the one-second test stall limit
// (500 ms), so one heartbeat counted is five of the loop's poll ticks.
func (r *cardLegRun) beats(t *testing.T) int {
	t.Helper()
	return rowsByKind(t, r.eng, r.runID, journal.KindHeartbeat)
}

// ticksPast waits for n more heartbeats from the resident loop — n × five of
// its poll ticks — and returns the state they left behind.
func (r *cardLegRun) ticksPast(t *testing.T, n int) *journal.State {
	t.Helper()
	from := r.beats(t)
	waitsFor(t, fmt.Sprintf("%d heartbeats past the mark", n), func() bool {
		return r.beats(t) >= from+n
	})
	return state(t, r.eng, r.runID)
}

// waitParked waits for the card leg to park the run.
func (r *cardLegRun) waitParked(t *testing.T) {
	t.Helper()
	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, r.eng, r.runID).Name() == "halted:workflow_halt"
	})
}

// quietShutdown ends the run the way chiefd's restart does: the cancelled
// supervision context, which writes no row.
func (r *cardLegRun) quietShutdown(t *testing.T) {
	t.Helper()
	r.cancel()
	if err := <-r.done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervise err = %v, want context.Canceled", err)
	}
}

// parkWindow is the never-parks proof window: ten of the loop's 100 ms poll
// ticks (SPEC-044 CDT-808 AC1) — the interval the two-heartbeat clock it
// replaces stood for (2 × the 500 ms beat the 1 s stall limit pins). The park
// leg reads the terminal card on this tick, so this is the cadence the proof
// tests. It is a wall-clock span, not a row count: the heartbeat leg can stop
// advancing (watchdog halt, loop exit) under a loaded runner, and then the
// verdict the test exists to check is never evaluated.
const parkWindow = 10 * pollInterval

// neverParksStallLimit is the never-parks fixtures' stall limit, the CDT-656
// precedent. The watchdog halts by design when the lease goes quiet past the
// limit and the beat is half the limit, so the 1 s limit newEngine pins leaves
// one missed beat of margin: a starved beat on a loaded CI runner halts the
// run inside the proof window. The park leg rides the 100 ms poll tick, so
// these proofs need no heartbeat and the watchdog stays out of the window.
const neverParksStallLimit = "270"

// startNeverParksRun starts a never-parks proof run. The wide stall limit is
// set before the loop starts, so run_started journals it and the loop's
// watchdog rides it.
func startNeverParksRun(t *testing.T, eng *journal.Engine, runID string) *cardLegRun {
	t.Helper()
	t.Setenv("DEVTEAM_STALL_LIMIT", neverParksStallLimit)
	return startCardLegRun(t, eng, runID)
}

// waitsForRun is waitsFor for one proof run. A timeout names the run's state
// and its halt, resume, completion row counts, and heartbeat count, so a
// future failure names the exit path it hit — the CI job runs `go test ./...`
// without -v, so the loop's own cause is not in the log (SPEC-044 CDT-808 AC1).
func (r *cardLegRun) waitsForRun(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitsForDeadline)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			st := state(t, r.eng, r.runID)
			t.Fatalf("timed out waiting for %s: state %s, halt rows %d, resume rows %d, "+
				"completion rows %d, heartbeats %d",
				what, st.Name(),
				rowsByKind(t, r.eng, r.runID, journal.KindRunHalted),
				resumedRows(t, r.eng, r.runID),
				rowsByKind(t, r.eng, r.runID, journal.KindRunCompleted),
				r.beats(t))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// assertNeverParks proves a pre-written card pair parks nothing: the run
// reaches running, stays running across the poll-tick window (ten 100 ms
// ticks), and journals no halt, no resume, and no terminal row. ledgers maps
// each ledger the leg read to the bytes it was handed: the agent reads the
// ledger and writes nothing (docs/adr/0001 § "The narrow-interface boundary").
func (r *cardLegRun) assertNeverParks(t *testing.T, ledgers map[string][]byte) {
	t.Helper()
	r.waitsForRun(t, "the run to start", func() bool {
		return state(t, r.eng, r.runID).Name() == "running"
	})
	time.Sleep(parkWindow)
	// The window's liveness proof: the loop is still supervising, so the
	// running state below is a ticked state, not a stale reading. The cancel
	// in quietShutdown never sees this channel once the loop has reported.
	select {
	case err := <-r.done:
		t.Fatalf("the supervision loop exited inside the park window: %v", err)
	default:
	}
	st := state(t, r.eng, r.runID)
	if st.Name() != "running" {
		t.Errorf("state past the poll-tick window = %s, want running — "+
			"the override is the set's terminal card", st.Name())
	}
	for kind, want := range map[journal.Kind]int{
		journal.KindRunHalted:    0,
		journal.KindRunResumed:   0,
		journal.KindRunCompleted: 0,
		journal.KindRunFailed:    0,
	} {
		if n := rowsByKind(t, r.eng, r.runID, kind); n != want {
			t.Errorf("%s rows = %d, want %d", kind, n, want)
		}
	}
	r.quietShutdown(t)
	for ticket, before := range ledgers {
		if after := readCards(t, ticket); string(after) != string(before) {
			t.Errorf("the agent wrote to the %s decision-card ledger", ticket)
		}
	}
}

// SPEC-044 CDT-751 AC1: a same-tick override never parks. The plugin appended
// the halt card and then the driver's override card into the ticket's own
// ledger inside one second — both lines on disk before the halt leg's first
// read — so the set's terminal card is the override, by AC5's append order,
// and a non-halt terminal card parks nothing. The CDT-719 guards are unchanged:
// the pair is stamped at or after the attempt boundary, the halt names BC7 in
// the closed set, and every line parses.
func TestSuperviseHaltAndOverrideAtOneStampNeverParksTheRun(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-751"
	ticket := "CDT-644" // startReq's ticket
	ts := currentAttemptTS()
	before := writeCards(t, ticket,
		cardLineTS(t, ticket, "halt", "7", 70, ts),
		cardLineTS(t, ticket, "proceed", "null", 91, ts))
	// The fixture is one second wide: the stamp cannot order the pair, so the
	// file's line order is what decides the terminal card.
	if n := strings.Count(string(before), `"ts":"`+ts+`"`); n != 2 {
		t.Fatalf("fixture carries %d cards stamped %s, want both cards at one stamp", n, ts)
	}

	startNeverParksRun(t, eng, runID).assertNeverParks(t, map[string][]byte{ticket: before})
}

// SPEC-044 CDT-751 AC3: a child halt the epic answered does not park the
// parent. The epic walker's child wrote its ship-choice halt into its nested
// ledger and the driver's override merge landed in the epic's own ledger in the
// same second — the CDT-715 shape. The pinned set order (AC5b) reads the child
// first and the epic's own file last, so the epic's card is the set's terminal
// one and the epic run never parks.
func TestSuperviseChildLedgerHaltAnsweredByTheEpicAtOneStampNeverParksTheRun(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-751"
	ticket := "CDT-644"
	ts := currentAttemptTS()
	own := writeCards(t, ticket, cardLineTS(t, ticket, "proceed", "null", 91, ts))
	child := writeChildCards(t, ticket, "C3",
		cardLineTS(t, ticket+"-C3", "halt", "7", 70, ts))

	startNeverParksRun(t, eng, runID).assertNeverParks(t,
		map[string][]byte{ticket: own, ticket + "-C3": child})
}

// SPEC-044 CDT-751 AC7: the boundary is unchanged — the override pair obeys it.
// A halt card stamped before the current attempt's boundary is out of scope,
// and it halts nothing whether the card that answers it is pre-boundary with it
// (nothing in scope at all) or this attempt's (a non-halt card is the only one
// in scope). The run survives its first ticks running — CDT-719 AC1 with the
// pairs added.
func TestSupervisePreBoundaryHaltWithAnOverrideKeepsTheRunRunning(t *testing.T) {
	tests := []struct {
		name     string
		haltTS   string
		override string
	}{
		{"the override is pre-boundary with the halt", priorAttemptTS(), priorAttemptTS()},
		{"the override is this attempt's and the halt is not", priorAttemptTS(), currentAttemptTS()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			runID := "CDT-751"
			ticket := "CDT-644"
			before := writeCards(t, ticket,
				cardLineTS(t, ticket, "halt", "7", 70, tc.haltTS),
				cardLineTS(t, ticket, "proceed", "null", 91, tc.override))

			startNeverParksRun(t, eng, runID).assertNeverParks(t, map[string][]byte{ticket: before})
		})
	}
}

// SPEC-044 CDT-751 AC2/AC3: the park clears on an override that lands in the
// nested child ledger. The run parks on its own ledger's halt card; the
// driver's answer lands after the park in the epic walker's child ledger — the
// CDT-716-C8-beside-CDT-716 shape — and the next poll tick's re-read finds that
// card as the set's terminal one. The clear is one run_resumed row and nothing
// else: no second halt row, no completion.
func TestSuperviseParkedRunClearsWhenTheOverrideLandsInAChildLedger(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-751"
	ticket := "CDT-644"
	own := writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))
	// The child ledger exists and has written no card: the halt the run parks
	// on is the epic's own card, so the park is genuine.
	child := writeChildCards(t, ticket, "C3")

	r := startCardLegRun(t, eng, runID)
	r.waitParked(t)
	halted := rowsByKind(t, eng, runID, journal.KindRunHalted)

	// The driver's answer appends to the child ledger the way the plugin's
	// append-only write does (SPEC-033 M13): read the ledger, write it back with
	// the new card. card carries its own trailing newline, the way cardLineTS
	// writes it.
	override := cardLineTS(t, ticket+"-C3", "proceed", "null", 91,
		journal.FormatTS(time.Now().UTC().Add(2*time.Hour)))
	child = writeCards(t, ticket+"-C3", string(readCards(t, ticket+"-C3"))+override)
	waitsFor(t, "the child ledger's override to clear the park", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	// AC8: the lease the parked loop keeps heartbeating never aged into the
	// takeover's window while the park waited for the override.
	clearKeepsTheLeaseInsideTheWindow(t, eng, runID)
	if n := resumedRows(t, eng, runID); n != 1 {
		t.Errorf("run_resumed rows = %d, want exactly one", n)
	}
	if got := resumedReason(t, eng, runID); got != run.ReasonWorkflowHalt {
		t.Errorf("resume reason = %q, want %q", got, run.ReasonWorkflowHalt)
	}
	if got := rowsByKind(t, eng, runID, journal.KindRunHalted); got != halted {
		t.Errorf("run_halted rows = %d after the clear, want the park's %d", got, halted)
	}
	if st := r.ticksPast(t, 2); st.Name() != "running" {
		t.Errorf("state past the clear = %s, want running", st.Name())
	}
	if after := readCards(t, ticket); string(after) != string(own) {
		t.Error("the agent wrote to the ticket's decision-card ledger")
	}
	if after := readCards(t, ticket+"-C3"); string(after) != string(child) {
		t.Error("the agent wrote to the nested child's decision-card ledger")
	}
	r.quietShutdown(t)
}

// parkedCapture is the CDT-751 AC8 stdout sink: the sessionCapture's session id
// and the progressCapture's stream stamp together, so a clear's tick keeps the
// run's one session and its progress reading on the capture the run started
// with. It satisfies SessionSource and ProgressSource the way
// hostadapter.Capture does.
type parkedCapture struct {
	sessionCapture
	progressCapture
}

// Write composes the two embedded captures: the session capture takes the first
// stream line as the session id, the progress capture stamps the write.
func (c *parkedCapture) Write(p []byte) (int, error) {
	if _, err := c.sessionCapture.Write(p); err != nil {
		return 0, err
	}
	return c.progressCapture.Write(p)
}

// SPEC-044 CDT-751 AC6/AC8: the clear spends no budget and takes nothing with
// it. The parked run's session is the one that asked the question, so the clear
// must not move the run: the host pid, the attempt, the captured session id,
// and the run files carry through, and no takeover, second spawn, or second
// session appears. The journal side of the clear is exactly one run_resumed
// row — reason workflow_halt, the park's halt row its only halt row, and the
// workflow_halt budget window re-opened unspent (CDT-731 AC3). The resume row's
// ts becomes the boundary the next tick reads against (CDT-719 AC1).
func TestSuperviseParkedRunClearKeepsTheSessionAndSpendsNoBudget(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-751"
	ticket := "CDT-644" // startReq's ticket
	const sessionID = "sess-751"
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))

	cap := &parkedCapture{}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID,
			`printf 'sess-751\n'; while :; do printf 'working\n'; sleep 0.05; done`))
	}()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	waitsFor(t, "the session pair under the live attempt", func() bool {
		return countEffectRows(t, eng, runID, EffectSession) == 2
	})
	sessionKey := "agent:session:" + runID + "#1"
	haltBefore := haltedRow(t, eng, runID)
	pidBefore := spawnedPID(t, eng, runID)
	boundaryBefore := state(t, eng, runID).AttemptTS
	if boundaryBefore == "" {
		t.Fatal("the parked run carries no attempt boundary")
	}

	before := readCards(t, ticket)
	override := cardLineTS(t, ticket, "proceed", "null", 91,
		journal.FormatTS(time.Now().UTC().Add(2*time.Hour)))
	writeCards(t, ticket, string(before)+override)
	waitsFor(t, "the override to clear the park", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	// AC8: the lease the parked loop keeps heartbeating never aged into the
	// takeover's window while the park waited for the override.
	clearKeepsTheLeaseInsideTheWindow(t, eng, runID)

	// AC6: one resume row, the closed kind, at the reason's budget — the park's
	// halt row stands as the run's only halt row and its budget window is
	// unspent.
	if n := resumedRows(t, eng, runID); n != 1 {
		t.Errorf("run_resumed rows = %d, want exactly one", n)
	}
	if got := resumedReason(t, eng, runID); got != run.ReasonWorkflowHalt {
		t.Errorf("resume reason = %q, want %q", got, run.ReasonWorkflowHalt)
	}
	st := state(t, eng, runID)
	if st.Halt != nil {
		t.Errorf("the clear left halt %+v on the state, want none", st.Halt)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one — the clear adds no halt row", n)
	}
	if n := len(st.Halts); n != 1 {
		t.Fatalf("halt records = %d, want the park's one", n)
	}
	h := st.Halts[0]
	if h.Reason != run.ReasonWorkflowHalt || h.Budget != haltBefore.Budget ||
		h.Remaining != haltBefore.Remaining || !h.Resumed {
		t.Errorf("the clear moved the halt record: %+v, want the park's %+v marked resumed",
			h, haltBefore)
	}
	if got, want := h.Budget, run.RetryBudgets[run.ReasonWorkflowHalt]; got != want {
		t.Errorf("halt retry_budget = %d, want %d — the budget map is unchanged", got, want)
	}
	if got := st.HaltPriorCount(run.ReasonWorkflowHalt); got != 0 {
		t.Errorf("workflow_halt prior halts = %d after the clear, want 0 — the budget is unspent", got)
	}
	// AC2: the next tick reads against the resume row's fresh boundary. Card
	// stamps are second-precise, so the boundary is compared to the resume row
	// itself, never widened to a finer precision to make the proof pass.
	if want := rowOfKind(t, eng, runID, journal.KindRunResumed).TS; st.AttemptTS != want {
		t.Errorf("attempt boundary after the clear = %s, want the run_resumed row's %s (parked at %s)",
			st.AttemptTS, want, boundaryBefore)
	}

	// AC8 / ruling Q5: the same session, the same attempt, no takeover.
	if pid := spawnedPID(t, eng, runID); pid != pidBefore {
		t.Errorf("runner pid after the clear = %d, want the parked session's %d", pid, pidBefore)
	}
	if got := probePID(pidBefore); got != processAlive {
		t.Errorf("the host process reads %s, want %s — the clear keeps the session",
			got, processAlive)
	}
	if n := countEffectRows(t, eng, runID, EffectStart); n != 2 {
		t.Errorf("agent.start rows = %d, want the one pair — the clear spawns no second session", n)
	}
	if n := countEffectRows(t, eng, runID, EffectSession); n != 2 {
		t.Errorf("agent.session rows = %d, want the one pair", n)
	}
	if n := countKeyRows(t, eng, runID, sessionKey); n != 1 {
		t.Errorf("rows keyed %s = %d, want the one intent — the id is journaled once", sessionKey, n)
	}
	if e := effectByKey(t, eng, runID, sessionKey); e.Pending() ||
		!strings.Contains(string(e.Outcome), `"session_id":"`+sessionID+`"`) {
		t.Errorf("the session pair after the clear = %+v, want it closed carrying %q", e, sessionID)
	}
	if got := cap.SessionID(); got != sessionID {
		t.Errorf("the capture's session id = %q, want %q — the run keeps its session", got, sessionID)
	}
	for kind, want := range map[journal.Kind]int{
		journal.KindRunClaimed:   1,
		journal.KindRunStarted:   1,
		journal.KindLeaseAcquire: 0,
	} {
		if n := rowsByKind(t, eng, runID, kind); n != want {
			t.Errorf("%s rows = %d, want %d — the clear takes no takeover", kind, n, want)
		}
	}
	if st.LeaseTakeovers != 0 {
		t.Errorf("lease takeovers = %d, want 0", st.LeaseTakeovers)
	}
	// The parked run's handover record carries through the clear: the loop's
	// next tick, the stop verb, and the takeover door all read it.
	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID != pidBefore {
		t.Errorf("the clear changed the handover record: %+v (err %v), want runner pid %d",
			rec, err, pidBefore)
	}
	if _, err := os.Stat(pidPath(runID)); err != nil {
		t.Errorf("the pidfile did not survive the clear: %v, want the run files present", err)
	}
	beats := rowsByKind(t, eng, runID, journal.KindHeartbeat)
	waitsFor(t, "heartbeats past the clear", func() bool {
		return rowsByKind(t, eng, runID, journal.KindHeartbeat) >= beats+2
	})
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state past the clear's ticks = %s, want running", got)
	}
	if got := readCards(t, ticket); string(got) != string(append(before, []byte(override)...)) {
		t.Error("the agent wrote to the ticket's decision-card ledger")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervise err = %v, want context.Canceled", err)
	}
}

// SPEC-044 CDT-731 D8: the card-halt leg keeps the run's host slot held. The
// session it parks is still live, so a released slot would let the host admit
// runs past its cap while parked sessions live — the queued sibling stays
// queued until the parked run's close. The other halt legs' releases are the
// contrasts TestStoppedRunningRunFreesTheHostSlot and the completion fold
// already prove.
func TestWorkflowHaltKeepsTheHostSlotHeld(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir()) // no global layer: the shipped default stands
	dir := t.TempDir()
	bSpawn := filepath.Join(dir, "b-spawn")
	q := admissionQueue(t, eng)

	a := nativeAgent()
	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	doneA := make(chan error, 1)
	reqA := startReq("ADMIT-P", "sh")
	reqA.Host = admissionHost
	reqA.Args = []string{"-c", "while :; do sleep 0.05; done"}
	go func() { doneA <- a.Supervise(ctxA, eng, reqA) }()
	waitRunner(t, eng, "ADMIT-P")

	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()
	doneB := make(chan error, 1)
	reqB := startReq("ADMIT-Q", "sh")
	reqB.Host = admissionHost
	reqB.Args = []string{"-c", fmt.Sprintf("touch '%s'", bSpawn)}
	go func() { doneB <- a.Supervise(ctxB, eng, reqB) }()
	waitsFor(t, "ADMIT-Q's waiting slot", func() bool {
		return slotStateOf(t, q, "ADMIT-Q") == queue.SlotWaiting
	})

	// The card halts the run and parks it. The slot stays held: the parked
	// session is live, so the queued run stays queued.
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))
	waitsFor(t, "the parked halt", func() bool {
		return state(t, eng, "ADMIT-P").Name() == "halted:workflow_halt"
	})
	time.Sleep(400 * time.Millisecond) // several poll ticks past the card
	if got := slotStateOf(t, q, "ADMIT-P"); got != queue.SlotReleased {
		t.Errorf("parked run's slot = %q, want released (CDT-920 AC5)", got)
	}
	waitsFor(t, "the queued run admitted after the park released its slot", func() bool {
		return fileExists(bSpawn)
	})
	if got := slotStateOf(t, q, "ADMIT-Q"); got == queue.SlotWaiting {
		t.Errorf("queued run slot = %q, want no open wait after admission", got)
	}
}

// SPEC-044 CDT-731 AC7: the operator can close a parked run. The stop verb
// takes the parked state, stops the live host session on the CDT-660 signal
// path, lands halted:operator_halt on the parked state, and releases the
// host slot the card-halt leg held (D8's close-side release). The resident
// supervision loop ends on the close, and the close journals no stop intent
// or outcome row — the fold refuses side-effect rows from a halt state, and
// the close's only rows are the release and the halt.
func TestStopClosesAParkedRun(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir()) // no global layer: the shipped default stands
	q := admissionQueue(t, eng)

	a := nativeAgent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	req := startReq("CLOSE-P", "sh")
	req.Host = admissionHost
	req.Args = []string{"-c", "while :; do sleep 0.05; done"}
	go func() { done <- a.Supervise(ctx, eng, req) }()
	waitRunner(t, eng, "CLOSE-P")

	// The card halts the run and parks it, session and slot alive.
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))
	waitsFor(t, "the parked halt", func() bool {
		return state(t, eng, "CLOSE-P").Name() == "halted:workflow_halt"
	})
	if got := slotStateOf(t, q, "CLOSE-P"); got != queue.SlotReleased {
		t.Fatalf("parked run's slot = %q, want released before the close (CDT-920 AC5)", got)
	}
	pid := spawnedPID(t, eng, "CLOSE-P")
	if got := probePID(pid); got != processAlive {
		t.Fatalf("parked session reads %s, want alive before the close", got)
	}

	// The operator closes the parked run.
	if err := a.Stop(context.Background(), eng, "CLOSE-P", DefaultGrace); err != nil {
		t.Fatalf("stop of the parked run: %v", err)
	}
	st := state(t, eng, "CLOSE-P")
	if st.Name() != "halted:operator_halt" {
		t.Errorf("state after the close = %s, want halted:operator_halt", st.Name())
	}
	if n := rowsByKind(t, eng, "CLOSE-P", journal.KindRunHalted); n != 2 {
		t.Errorf("run_halted rows = %d, want the park and the close", n)
	}
	for _, e := range st.Effects {
		if e.Effect == EffectStop {
			t.Errorf("the close journaled a %s row (%s), want none — "+
				"the fold refuses side-effect rows from a halt state", e.Effect, e.Key)
		}
	}
	if got := slotStateOf(t, q, "CLOSE-P"); got != queue.SlotReleased {
		t.Errorf("parked run's slot after the close = %q, want released (D8)", got)
	}
	if got := probePID(pid); got != processDead {
		t.Errorf("parked session after the close reads %s, want dead — "+
			"the CDT-660 signal path stopped it", got)
	}
	if !fileGone(pidPath("CLOSE-P")) {
		t.Error("the pidfile survived the close, want the run files gone")
	}

	// The resident loop ends on the close.
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the resident loop ended with %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the resident loop did not end on the close")
	}
}

// SPEC-044 CDT-751 AC4: a genuine halt still parks, and the operator can still
// close it, with the park's clear leg in the loop. Nothing answers the card, so
// the resident loop's tick re-reads the standing halt every 100 ms and the run
// stays parked across two heartbeats (ten poll ticks) with the slot held and no
// resume row; the operator stop then lands halted:operator_halt, stops the
// session, releases the slot, and ends the loop — CDT-731 AC7 and D8 unchanged.
func TestStopClosesAParkedRunTheClearLegKeptTicking(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir()) // no global layer: the shipped default stands
	q := admissionQueue(t, eng)

	a := nativeAgent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	req := startReq("CLOSE-Q", "sh")
	req.Host = admissionHost
	req.Args = []string{"-c", "while :; do sleep 0.05; done"}
	go func() { done <- a.Supervise(ctx, eng, req) }()
	waitRunner(t, eng, "CLOSE-Q")

	// The card parks the run: a halt at a named BC at or after the boundary
	// with no later card in the ledger set.
	ticket := "CDT-644" // startReq's ticket
	before := writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))
	waitsFor(t, "the parked halt", func() bool {
		return state(t, eng, "CLOSE-Q").Name() == "halted:workflow_halt"
	})

	// The clear leg runs on every tick of the resident loop: two heartbeats of
	// re-reads past the park, and the standing halt moves nothing.
	beats := rowsByKind(t, eng, "CLOSE-Q", journal.KindHeartbeat)
	waitsFor(t, "two heartbeats past the park", func() bool {
		return rowsByKind(t, eng, "CLOSE-Q", journal.KindHeartbeat) >= beats+2
	})
	if got := state(t, eng, "CLOSE-Q").Name(); got != "halted:workflow_halt" {
		t.Fatalf("state past the parked ticks = %s, want the park to stand", got)
	}
	if n := resumedRows(t, eng, "CLOSE-Q"); n != 0 {
		t.Fatalf("run_resumed rows = %d, want none — no card answered the halt", n)
	}
	if got := slotStateOf(t, q, "CLOSE-Q"); got != queue.SlotReleased {
		t.Fatalf("parked run's slot = %q, want released after the clear leg's ticks (CDT-920 AC5)", got)
	}
	pid := spawnedPID(t, eng, "CLOSE-Q")
	if got := probePID(pid); got != processAlive {
		t.Fatalf("parked session reads %s, want alive before the close", got)
	}

	// The operator closes the parked run.
	if err := a.Stop(context.Background(), eng, "CLOSE-Q", DefaultGrace); err != nil {
		t.Fatalf("stop of the parked run: %v", err)
	}
	st := state(t, eng, "CLOSE-Q")
	if st.Name() != "halted:operator_halt" {
		t.Errorf("state after the close = %s, want halted:operator_halt", st.Name())
	}
	if n := rowsByKind(t, eng, "CLOSE-Q", journal.KindRunHalted); n != 2 {
		t.Errorf("run_halted rows = %d, want the park and the close", n)
	}
	if got := slotStateOf(t, q, "CLOSE-Q"); got != queue.SlotReleased {
		t.Errorf("parked run's slot after the close = %q, want released (D8)", got)
	}
	if got := probePID(pid); got != processDead {
		t.Errorf("parked session after the close reads %s, want dead", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the resident loop ended with %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the resident loop did not end on the operator close")
	}
	if after := readCards(t, ticket); string(after) != string(before) {
		t.Error("the agent wrote to the ticket's decision-card ledger")
	}
}

// The rework's finding 1: a parked run whose host session dies on its own
// must not brick the close door or leak the D8-held slot. The hold premise —
// the session the park keeps is still live — is gone once the session is
// not: the exit releases the slot through the close-side release the fold
// already tolerates, keeps the run files the close door reads, and leaves
// the halt row standing for the operator's reading. The close then lands
// without a live pid to signal.
func TestParkedRunsDeadSessionFreesTheSlotAndKeepsTheCloseDoor(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir()) // no global layer: the shipped default stands
	q := admissionQueue(t, eng)

	a := nativeAgent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	req := startReq("PARK-D", "sh")
	req.Host = admissionHost
	req.Args = []string{"-c", "while :; do sleep 0.05; done"}
	go func() { done <- a.Supervise(ctx, eng, req) }()
	waitRunner(t, eng, "PARK-D")

	// The card parks the run: session and slot alive (D8).
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket, cardLineTS(t, ticket, "halt", "6", 70, currentAttemptTS()))
	waitsFor(t, "the parked halt", func() bool {
		return state(t, eng, "PARK-D").Name() == "halted:workflow_halt"
	})
	pid := spawnedPID(t, eng, "PARK-D")
	if got := probePID(pid); got != processAlive {
		t.Fatalf("parked session reads %s, want alive", got)
	}
	if got := slotStateOf(t, q, "PARK-D"); got != queue.SlotReleased {
		t.Fatalf("parked run's slot = %q, want released before the exit (CDT-920 AC5)", got)
	}

	// The parked session dies on its own — the host crash the close never
	// ordered.
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("kill of the parked session: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the resident loop ended with %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the resident loop did not end on the parked session's exit")
	}

	// The slot is released, the close door's run files survive, and the halt
	// row stands for the operator's reading.
	if got := slotStateOf(t, q, "PARK-D"); got != queue.SlotReleased {
		t.Errorf("parked run's slot after the session's exit = %q, want released", got)
	}
	if fileGone(pidPath("PARK-D")) {
		t.Error("the pidfile died with the session, want it kept — the close door reads it")
	}
	st := state(t, eng, "PARK-D")
	if st.Name() != "halted:workflow_halt" {
		t.Errorf("state after the session's exit = %s, want the park still standing", st.Name())
	}
	if st.Halt == nil || st.Halt.Reason != run.ReasonWorkflowHalt {
		t.Errorf("the halt row did not stand: %+v", st.Halt)
	}
	if n := rowsByKind(t, eng, "PARK-D", journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one", n)
	}
	if n := rowsByKind(t, eng, "PARK-D", journal.KindRunFailed) +
		rowsByKind(t, eng, "PARK-D", journal.KindRunCompleted); n != 0 {
		t.Errorf("terminal rows = %d, want none — the exit is not the run's end", n)
	}

	// The close door still works: the operator closes the dead parked run
	// with no live pid to signal.
	if err := a.Stop(context.Background(), eng, "PARK-D", DefaultGrace); err != nil {
		t.Fatalf("stop of the dead parked run: %v", err)
	}
	if st := state(t, eng, "PARK-D"); st.Name() != "halted:operator_halt" {
		t.Errorf("state after the close = %s, want halted:operator_halt", st.Name())
	}
	if !fileGone(pidPath("PARK-D")) {
		t.Error("the pidfile survived the close, want the run files gone")
	}
	if got := slotStateOf(t, q, "PARK-D"); got != queue.SlotReleased {
		t.Errorf("parked run's slot after the close = %q, want released", got)
	}
}

// The rework's finding 2 (steer door): the resume must never land unbacked. A
// parked run whose pidfile is gone refuses the correction before the
// run_resumed row — the old order resumed first and failed on the pidfile
// read, leaving a supervisor-less running run the takeover scan selects
// mid-answer.
func TestSteerOnAParkedRunWithoutAPidfileRefusesBeforeItResumes(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-731-STEER"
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
	// The park, with the run files already gone: the shape a dead host leaves
	// behind when no close ever landed.
	cause := "the last autopilot card of ticket CDT-731 is a halt: " +
		"bc=BC6 (terminal autopilot card) gate=ship-choice rationale=the ship gate is blocked"
	if err := m.Halt(ctx, deadOwner, token, run.ReasonWorkflowHalt, cause); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	if err := a.Steer(ctx, eng, runID, "the answer"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("steer on a parked run with no pidfile: err = %v, want %v", err, ErrNotRunning)
	}
	if st := state(t, eng, runID); st.Name() != "halted:workflow_halt" {
		t.Errorf("state after the refused steer = %s, want the park still standing", st.Name())
	}
	if n := resumedRows(t, eng, runID); n != 0 {
		t.Errorf("run_resumed rows = %d, want none — the resume never lands unbacked", n)
	}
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
		done, err := a.workflowEnd(ctx, m, token, runID, proc, nil, nil)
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
		// siblings are the other ledgers of the set, keyed by their file
		// stem — "CDT-690-C3" is the nested child ledger the epic walker's
		// child writes, "CDT-714" a neighbouring ticket's ledger the set
		// must never reach.
		siblings map[string][]string
	}{
		{"the last card is a halt at BC7", []string{
			cardLine(t, ticket, "proceed", "null", 92),
			cardLine(t, ticket, "halt", "7", 70)}, ticket, boundary, "BC7", true, nil},
		{"the card spells BC7 as a string", []string{
			cardLine(t, ticket, "halt", `"BC7"`, 70)}, ticket, boundary, "BC7", true, nil},
		{"the card spells 7 as a string", []string{
			cardLine(t, ticket, "halt", `"7"`, 70)}, ticket, boundary, "BC7", true, nil},
		{"a lower-case bc spelling names the same condition", []string{
			cardLine(t, ticket, "halt", `"bc3"`, 85)}, ticket, boundary, "BC3", true, nil},
		{"the last card proceeds", []string{
			cardLine(t, ticket, "halt", "7", 70),
			cardLine(t, ticket, "proceed", "null", 91)}, ticket, boundary, "", false, nil},
		{"the last card is a reroute past the halt", []string{
			cardLine(t, ticket, "halt", "7", 70),
			cardLine(t, ticket, "reroute-epic", "null", 88)}, ticket, boundary, "", false, nil},
		{"a halt card names no blocking condition", []string{
			cardLine(t, ticket, "halt", "null", 70)}, ticket, boundary, "", false, nil},
		{"a halt card names a condition outside the closed set", []string{
			cardLine(t, ticket, "halt", "9", 70)}, ticket, boundary, "", false, nil},
		{"a corrupt last line is skipped, the halt stands", []string{
			cardLine(t, ticket, "halt", "7", 70),
			`{"decision":"halt","blocking_cond` + "\n"}, ticket, boundary, "BC7", true, nil},
		{"every line is corrupt", []string{`not json` + "\n"}, ticket, boundary, "", false, nil},
		{"an empty ledger", nil, ticket, boundary, "", false, nil},
		{"a blank line after the halt", []string{
			cardLine(t, ticket, "halt", "7", 70), "\n"}, ticket, boundary, "BC7", true, nil},
		{"a run with no ticket", []string{
			cardLine(t, ticket, "halt", "7", 70)}, "", boundary, "", false, nil},
		{"a ticket id that is not a file name", []string{
			cardLine(t, ticket, "halt", "7", 70)}, "../evil", boundary, "", false, nil},
		// CDT-719: the halt leg is run-scoped.
		{"a halt card the previous attempt wrote", []string{
			cardLine(t, ticket, "proceed", "null", 92),
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T07:00:00Z")},
			ticket, boundary, "", false, nil},
		{"the previous attempt's halt, superseded by a proceed", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T07:00:00Z"),
			cardLine(t, ticket, "proceed", "null", 91)}, ticket, boundary, "", false, nil},
		{"a halt card stamped at the boundary is this attempt's", []string{
			cardLineTS(t, ticket, "halt", "7", 70, boundary)}, ticket, boundary, "BC7", true, nil},
		{"a halt card stamped after the boundary is this attempt's", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T09:30:00Z")},
			ticket, boundary, "BC7", true, nil},
		{"a halt card that names no ts fails closed", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "")}, ticket, boundary, "BC7", true, nil},
		// CDT-731: the halt leg reads the ticket's ledger and every nested
		// child ledger beside it — never the whole directory.
		{"a halt in a nested child ledger halts", []string{
			cardLine(t, ticket, "proceed", "null", 92)},
			ticket, boundary, "BC7", true,
			map[string][]string{"CDT-690-C3": {
				cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28T09:30:00Z")}}},
		{"a later non-halt card in a child ledger supersedes the own halt", []string{
			cardLine(t, ticket, "halt", "7", 70)},
			ticket, boundary, "", false,
			map[string][]string{"CDT-690-C3": {
				cardLineTS(t, ticket+"-C3", "proceed", "null", 91, "2026-11-28T09:30:00Z")}}},
		{"the newest card across the set is the terminal card", []string{
			cardLineTS(t, ticket, "proceed", "null", 91, "2026-11-28T09:30:00Z")},
			ticket, boundary, "", false,
			map[string][]string{"CDT-690-C3": {
				cardLine(t, ticket+"-C3", "halt", "7", 70)}}},
		{"a halt in another ticket's ledger is outside the set (CDT-714)", []string{
			cardLine(t, ticket, "proceed", "null", 92)},
			ticket, boundary, "", false,
			map[string][]string{"CDT-714": {
				cardLine(t, "CDT-714", "halt", "6", 70)}}},
		{"an at-or-after card in a child ledger is not hidden by a later pre-boundary card", []string{
			cardLine(t, ticket, "proceed", "null", 92)},
			ticket, boundary, "BC7", true,
			map[string][]string{"CDT-690-C3": {
				// CDT-751 AC5b: the own ledger wins an equal-ts tie, so this
				// child halt is stamped past the own proceed — the case's
				// subject is the pre-boundary skip, not the tie.
				cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28T09:30:00Z"),
				cardLineTS(t, ticket+"-C3", "proceed", "null", 91, "2026-11-28T07:00:00Z")}}},
		{"a pre-boundary card in a child ledger halts nothing", []string{
			cardLine(t, ticket, "proceed", "null", 92)},
			ticket, boundary, "", false,
			map[string][]string{"CDT-690-C3": {
				cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28T07:00:00Z")}}},
		{"a corrupt line in a child ledger is skipped, the child's halt stands", nil,
			ticket, boundary, "BC7", true,
			map[string][]string{"CDT-690-C3": {
				`{"decision":"halt","blocking_cond` + "\n",
				cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28T09:30:00Z")}}},
		{"a child ledger of only corrupt lines contributes nothing, the own halt stands", []string{
			cardLine(t, ticket, "halt", "7", 70)},
			ticket, boundary, "BC7", true,
			map[string][]string{"CDT-690-C3": {`not json` + "\n"}}},
		// CDT-751 AC5: the equal-ts order is defined. Inside one file the
		// append (line) order decides; across the set the order
		// cardLedgerPaths returns decides — the children lexicographically,
		// the ticket's own ledger last — so the last card read stands as
		// the terminal one. Every card here carries the same second stamp.
		{"equal ts in one file: the override appended after the halt wins", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T09:00:00Z"),
			cardLineTS(t, ticket, "proceed", "null", 91, "2026-11-28T09:00:00Z")},
			ticket, boundary, "", false, nil},
		{"equal ts in one file: the halt appended after the override wins", []string{
			cardLineTS(t, ticket, "proceed", "null", 91, "2026-11-28T09:00:00Z"),
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T09:00:00Z")},
			ticket, boundary, "BC7", true, nil},
		{"equal ts across files: the own ledger's override answers the child's halt", []string{
			cardLineTS(t, ticket, "proceed", "null", 91, "2026-11-28T09:00:00Z")},
			ticket, boundary, "", false,
			map[string][]string{"CDT-690-C3": {
				cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28T09:00:00Z")}}},
		{"equal ts across files: the own ledger's halt answers the child's override", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28T09:00:00Z")},
			ticket, boundary, "BC7", true,
			map[string][]string{"CDT-690-C3": {
				cardLineTS(t, ticket+"-C3", "proceed", "null", 91, "2026-11-28T09:00:00Z")}}},
		{"equal ts across two child ledgers: the later name is read last", nil,
			ticket, boundary, "", false,
			map[string][]string{
				"CDT-690-C3": {cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28T09:00:00Z")},
				"CDT-690-C4": {cardLineTS(t, ticket+"-C4", "proceed", "null", 91, "2026-11-28T09:00:00Z")}}},
		// AC5c: the CDT-719 fail-closed stamp rule outranks the set order.
		{"a child card with an unparseable stamp beats a readable stamp in the own ledger", []string{
			cardLineTS(t, ticket, "proceed", "null", 91, "2026-11-28T09:30:00Z")},
			ticket, boundary, "BC7", true,
			map[string][]string{"CDT-690-C3": {
				cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28 07:00")}}},
		{"an own card with an unparseable stamp beats a readable stamp in a child ledger", []string{
			cardLineTS(t, ticket, "proceed", "null", 91, "2026-11-28 07:00")},
			ticket, boundary, "", false,
			map[string][]string{"CDT-690-C3": {
				cardLineTS(t, ticket+"-C3", "halt", "7", 70, "2026-11-28T09:30:00Z")}}},
		{"a halt card with a loose ts fails closed", []string{
			cardLineTS(t, ticket, "halt", "7", 70, "2026-11-28 07:00")},
			ticket, boundary, "BC7", true, nil},
		{"a run with no boundary fails closed", []string{
			cardLine(t, ticket, "halt", "7", 70)}, ticket, "", "BC7", true, nil},
		{"a boundary outside the canonical shape fails closed", []string{
			cardLine(t, ticket, "halt", "7", 70)}, ticket, "not-a-time", "BC7", true, nil},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t) // the per-test $MROOT
			_ = eng
			if tc.cards != nil {
				writeCards(t, ticket, tc.cards...)
			}
			for stem, cards := range tc.siblings {
				writeCards(t, stem, cards...)
			}
			halt, _, ok := terminalHaltCard(tc.ticket, tc.boundary, nil, CardLink{})
			if ok != tc.wantHalt || halt.bc != tc.wantBC {
				t.Errorf("terminalHaltCard(%q, %q) = (%q, %v), want (%q, %v)",
					tc.ticket, tc.boundary, halt.bc, ok, tc.wantBC, tc.wantHalt)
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
		if halt, _, ok := terminalHaltCard(ticket, boundary, nil, CardLink{}); ok {
			t.Errorf("terminalHaltCard = (%q, true), want no verdict from a directory", halt.bc)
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

	// CDT-731 AC1/AC6: the union read is the ticket's own ledger plus the
	// nested child ledgers the epic walker writes beside it — the
	// <ticket>-*.jsonl prefix shape, never the whole directory.
	t.Run("the ledger set is the ticket's file and its nested children", func(t *testing.T) {
		eng := newEngine(t)
		_ = eng
		mroot, err := journal.MROOT()
		if err != nil {
			t.Fatal(err)
		}
		writeCards(t, ticket, cardLine(t, ticket, "proceed", "null", 92))
		writeChildCards(t, ticket, "C3", cardLine(t, ticket+"-C3", "halt", "6", 70))
		writeChildCards(t, ticket, "C4", cardLine(t, ticket+"-C4", "halt", "6", 70))
		writeCards(t, "CDT-714", cardLine(t, "CDT-714", "halt", "6", 70))
		dir := filepath.Join(mroot, ".claude", "autopilot")
		if err := os.WriteFile(filepath.Join(dir, ticket+"-notes.txt"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		paths, err := cardLedgerPaths(ticket)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			filepath.Join(dir, ticket+"-C3.jsonl"),
			filepath.Join(dir, ticket+"-C4.jsonl"),
			filepath.Join(dir, ticket+".jsonl"),
		}
		if !reflect.DeepEqual(paths, want) {
			t.Errorf("cardLedgerPaths = %q, want %q", paths, want)
		}
		if _, err := cardLedgerPaths("../evil"); !errors.Is(err, ErrTicketID) {
			t.Errorf("cardLedgerPaths for a ticket id that is not a file name = err %v, want ErrTicketID", err)
		}
	})

	// CDT-751 AC5b: the set's order is pinned, not the directory read's
	// incidental one — the children in lexicographic name order, the ticket's
	// own ledger last, so the own ledger's card wins an equal-ts tie.
	t.Run("the ledger set order is the children lexicographically then the own ledger", func(t *testing.T) {
		eng := newEngine(t)
		_ = eng
		mroot, err := journal.MROOT()
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(mroot, ".claude", "autopilot")
		// Written newest-name first: the returned order is by name, not by
		// write order. "C10" precedes "C9" lexicographically.
		for _, child := range []string{"C9", "C10", "C2"} {
			writeChildCards(t, ticket, child, cardLine(t, ticket+"-"+child, "proceed", "null", 91))
		}
		writeCards(t, ticket, cardLine(t, ticket, "proceed", "null", 91))
		paths, err := cardLedgerPaths(ticket)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			filepath.Join(dir, ticket+"-C10.jsonl"),
			filepath.Join(dir, ticket+"-C2.jsonl"),
			filepath.Join(dir, ticket+"-C9.jsonl"),
			filepath.Join(dir, ticket+".jsonl"),
		}
		if !reflect.DeepEqual(paths, want) {
			t.Errorf("cardLedgerPaths = %q, want %q", paths, want)
		}
	})

	// CDT-751 AC5b: with no ledger directory the set is the own ledger alone.
	t.Run("an absent ledger directory leaves the set the own ledger alone", func(t *testing.T) {
		eng := newEngine(t)
		_ = eng
		mroot, err := journal.MROOT()
		if err != nil {
			t.Fatal(err)
		}
		paths, err := cardLedgerPaths(ticket)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{filepath.Join(mroot, ".claude", "autopilot", ticket+".jsonl")}
		if !reflect.DeepEqual(paths, want) {
			t.Errorf("cardLedgerPaths = %q, want %q", paths, want)
		}
	})
}

// AC2 (CDT-690), the ticket pin of SPEC-044 CDT-805 AC1/AC3: the banner is the
// plugin's line for this run's ticket — the words, then the ticket, and nothing
// else on the line. A tail line that merely mentions the words, quotes them,
// carries trailing text, names a near-miss ticket, or names another ticket is
// not this run's signal, and the newest line that names this ticket is the one
// that is named.
func TestCompletionBannerNamesOnlyALineThatOpensWithIt(t *testing.T) {
	cases := []struct {
		name   string
		ticket string
		tail   []string
		want   string
		found  bool
	}{
		{"the banner line", bannerTicket,
			[]string{"Timeline:", sessionBanner}, sessionBanner, true},
		{"the newest banner for this ticket wins", bannerTicket, []string{
			"Orchestration complete for CDT-1", "work", sessionBanner}, sessionBanner, true},
		{"leading whitespace is trimmed", bannerTicket,
			[]string{"   " + sessionBanner + "  "}, sessionBanner, true},
		{"a line that quotes it mid-sentence", bannerTicket, []string{
			"the wrap step prints: " + sessionBanner}, "", false},
		{"a near miss", bannerTicket, []string{"orchestration complete for CDT-690"}, "", false},
		{"a truncated banner", bannerTicket, []string{"Orchestration complete"}, "", false},
		{"a chunk mid-stream", bannerTicket, []string{"Orches"}, "", false},
		{"an empty tail", bannerTicket, nil, "", false},
		{"a blank tail line", bannerTicket, []string{"", "  "}, "", false},
		// CDT-805 AC1: the issue id the banner names is compared with the run's
		// ticket — the CDT-690 non-comparison is amended.
		{"a banner for another ticket", bannerTicket,
			[]string{"work", bannerFor("CDT-789")}, "", false},
		{"a newer banner for another ticket does not hide this run's", bannerTicket, []string{
			sessionBanner, "work", bannerFor("CDT-789")}, sessionBanner, true},
		{"a banner with trailing text", bannerTicket,
			[]string{sessionBanner + " — the ship gate is clear"}, "", false},
		{"a banner quoted inside a longer line", bannerTicket,
			[]string{`the sibling run printed "Orchestration complete for CDT-690" at its wrap`},
			"", false},
		{"a banner naming a prefix of this ticket", bannerTicket,
			[]string{bannerFor("CDT-69")}, "", false},
		{"a banner naming a ticket this one prefixes", bannerTicket,
			[]string{bannerFor("CDT-6905")}, "", false},
		{"a run with no ticket", "", []string{sessionBanner}, "", false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, ok := CompletionBanner(tc.tail, tc.ticket)
			if got != tc.want || ok != tc.found {
				t.Errorf("CompletionBanner(%q, %q) = (%q, %v), want (%q, %v)",
					tc.tail, tc.ticket, got, ok, tc.want, tc.found)
			}
		})
	}
}

// childPIDEnv names the file the CDT-721 fixtures' host child writes its own
// pid to, so the fake host hook can report whether that child is gone at the
// moment the release runs.
const childPIDEnv = "DEVTEAM_TEST_CHILD_PIDFILE"

// fakeTripwireHook is the release builder for a marker hook: the script it
// writes appends the argv it received, its stdin, and whether the recorded
// child pid is alive, then exits with code.
func fakeTripwireHook(code int) func(dir, marker, childPID string) string {
	return func(_, marker, childPID string) string {
		path := filepath.Join(filepath.Dir(marker), "spawn-tripwire.sh")
		script := "#!/usr/bin/env bash\n" +
			"{\n" +
			"  printf 'argv=%s\\n' \"$*\"\n" +
			"  printf 'stdin=%s\\n' \"$(cat)\"\n" +
			"  pid=$(cat '" + childPID + "' 2>/dev/null || true)\n" +
			"  if [ -n \"$pid\" ] && kill -0 \"$pid\" 2>/dev/null; then\n" +
			"    printf 'child=alive\\n'\n" +
			"  else\n" +
			"    printf 'child=gone\\n'\n" +
			"  fi\n" +
			"} >> '" + marker + "'\n" +
			"exit " + strconv.Itoa(code) + "\n"
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			panic(err)
		}
		return path
	}
}

// readLines is a file's non-empty lines, and false when the file is absent —
// the trail of a release that ran, or never ran.
func readLines(t *testing.T, path string) ([]string, bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false
		}
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines, true
}

// markerValue reads one "key=value" line of the release marker.
func markerValue(t *testing.T, lines []string, key string) string {
	t.Helper()
	for _, line := range lines {
		if rest, found := strings.CutPrefix(line, key+"="); found {
			return rest
		}
	}
	t.Fatalf("marker carries no %s= line: %q", key, lines)
	return ""
}

// haltingTripwireRun drives the CDT-690 AC3 halt leg on a host child that
// records its own pid, with a capture naming sessionID — the id the tripwire
// release reads. hook builds the release script the agent carries; nil keeps
// the EnvTripwireHook the caller set, for a run against the host's real hook.
// The card halt parks the run (SPEC-044 CDT-731 AC1): the park releases no
// tripwire slots while the session lives — its spawn rows are still in
// flight — so the run also closes the supervision the M8 way, and the close
// that stops the process is where the release rides. It returns the marker
// lines a hook wrote, and whether it wrote any.
func haltingTripwireRun(t *testing.T, eng *journal.Engine, runID, sessionID string,
	hook func(dir, marker, childPID string) string) ([]string, bool) {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "calls")
	childPID := filepath.Join(dir, "child.pid")
	if hook != nil {
		t.Setenv(EnvTripwireHook, hook(dir, marker, childPID))
	}
	t.Setenv(childPIDEnv, childPID)

	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket,
		cardLine(t, ticket, "proceed", "null", 92),
		cardLineTS(t, ticket, "halt", "7", 70, currentAttemptTS()))

	cap := &idTailCapture{tailCapture: &tailCapture{decode: acpChunkText}, id: sessionID}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}, Tripwire: newBashTripwire()}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng,
			startReq(runID, "echo $$ > '"+childPID+"'; "+frameScript(
				grokACPFrame("The ship gate is blocked at the confidence floor.\n"))))
	}()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	if _, ok := readLines(t, marker); ok {
		t.Fatal("the park released tripwire slots: the parked session's rows are in flight")
	}

	// The close that stops the process carries the release: the M8 shutdown
	// leg stops the child, and the release rides after it.
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("supervise err = %v, want context.Canceled", err)
	}
	return readLines(t, marker)
}

// idTailCapture is the halt test's stdout sink: the session-text tail the
// banner and card legs read, beside the session id the CDT-661 seam reports —
// the id the tripwire release names.
type idTailCapture struct {
	mu sync.Mutex
	*tailCapture
	id string
}

func (c *idTailCapture) Write(p []byte) (int, error) { return c.tailCapture.Write(p) }

func (c *idTailCapture) SessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

// AC1: the close that stops a run's session releases the host tripwire slots
// of the session it stopped (CDT-721-C1). The card halt parks the run
// (SPEC-044 CDT-731 AC1) and releases nothing while the session lives; the
// M8 shutdown leg stops the child, and the release rides after it — the hook
// gets its plugin verb (`stop`), the session id travels as the hook's own
// stdin JSON, and the release lands after the child is gone.
func TestStopQuietReleasesTripwireForTheHaltedSession(t *testing.T) {
	eng := newEngine(t)
	lines, ok := haltingTripwireRun(t, eng, "CDT-721", "sess-721-halted", fakeTripwireHook(0))
	if !ok {
		t.Fatal("the host hook ran never: the halt released no tripwire slots")
	}

	if got := markerValue(t, lines, "argv"); got != "stop" {
		t.Errorf("hook argv = %q, want the stop verb", got)
	}
	if got, want := markerValue(t, lines, "stdin"), `{"sessionId":"sess-721-halted"}`; got != want {
		t.Errorf("hook stdin = %s, want %s", got, want)
	}
	if got := markerValue(t, lines, "child"); got != "gone" {
		t.Errorf("the host child reads %s at release time, want gone — the "+
			"release rides after the runner process is gone", got)
	}
	if st := state(t, eng, "CDT-721"); st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want halted:workflow_halt", st.Name())
	}
}

// AC2: against the host's real hook, the release prunes the halted session's
// ledger rows and leaves every live session's rows alone.
func TestTripwireReleasePrunesOnlyTheHaltedSessionRows(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home to resolve the host hook: %v", err)
	}
	hook := filepath.Join(home, ".claude", "hooks", "spawn-tripwire.sh")
	if _, err := os.Stat(hook); err != nil {
		t.Skipf("the host carries no spawn-tripwire hook: %v", err)
	}

	eng := newEngine(t)
	stateDir := t.TempDir()
	t.Setenv("SPAWN_TRIPWIRE_STATE_DIR", stateDir)

	const halted, live = "sess-721-halted", "sess-721-live"
	// The host's liveness probe reads the parent session's transcript root by
	// mtime (SPEC-013 CDT-721-C2): the live session has a fresh transcript,
	// the halted host has none.
	sessions := filepath.Join(t.TempDir(), "enc-cwd")
	if err := os.MkdirAll(filepath.Join(sessions, live), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessions, live, "events.jsonl"),
		[]byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPAWN_TRIPWIRE_SESSIONS_DIR", filepath.Dir(sessions))

	epoch := time.Now().Unix()
	ledger := filepath.Join(stateDir, ".spawn-count")
	seed := fmt.Sprintf("%d|%s|ic4\n%d|%s|qa\n%d|%s|ic5\n",
		epoch-30, halted, epoch-20, halted, epoch-10, live)
	if err := os.WriteFile(ledger, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvTripwireHook, hook)
	haltingTripwireRun(t, eng, "CDT-721", halted, nil)

	lines, _ := readLines(t, ledger)
	for _, line := range lines {
		if strings.Contains(line, "|"+halted+"|") {
			t.Errorf("the halted session's row survived the release: %s", line)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "|"+live+"|") {
		t.Errorf("ledger after the release = %q, want the live session's row alone", lines)
	}
}

// AC3: a release that fails is nothing to the run. The hook exits 1, and the
// parked halt and its file trail land exactly as they do on a healthy hook.
func TestTripwireReleaseFailureLeavesTheHaltUnchanged(t *testing.T) {
	eng := newEngine(t)
	if _, ok := haltingTripwireRun(t, eng, "CDT-721", "sess-721-hook-fails",
		fakeTripwireHook(1)); !ok {
		t.Fatal("the failing host hook ran never: the halt released no tripwire slots")
	}

	if st := state(t, eng, "CDT-721"); st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want halted:workflow_halt", st.Name())
	}
	// The park keeps the run files, and the M8 close leaves them for the
	// next supervisor: the handover record stands through both.
	if rec, err := readPIDFile("CDT-721"); err != nil || rec.RunnerPID == 0 {
		t.Errorf("the handover record did not survive the park: %+v (err %v)", rec, err)
	}
}

// AC3: the release is a no-op where there is nothing to release — no id, and
// no hook on this host — and it never raises.
func TestTripwireReleaseIsANoOpWithNoIDAndNoHook(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "calls")
	hook := fakeTripwireHook(0)(dir, marker, filepath.Join(dir, "child.pid"))

	for _, tc := range []struct{ name, env, id string }{
		{"no session id", hook, ""},
		{"no hook on this host", filepath.Join(dir, "absent.sh"), "sess-721"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvTripwireHook, tc.env)
			newBashTripwire().Release(tc.id)
			if _, ok := readLines(t, marker); ok {
				t.Error("the host hook ran, want a no-op")
			}
		})
	}
}

// --- CDT-721-C4: admission gates run starts on the per-host run limit ---

// admissionHost is the host the admission tests run on: the shipped default
// caps it at one concurrent run with no Model-map layer written (AC1).
const admissionHost = "grok"

// admissionQueue opens the real queue over the test journal — the same
// queue the agent self-wires through journal.MROOT, which newEngine points
// at the fixture root.
func admissionQueue(t *testing.T, eng *journal.Engine) *queue.Queue {
	t.Helper()
	return queue.New(eng)
}

// slotStateOf is the C5 ledger state of one run's runner (the runner
// identity is the run id, CDT-721-C4).
func slotStateOf(t *testing.T, q *queue.Queue, runID string) string {
	t.Helper()
	slots, err := q.Slots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range slots {
		if s.RunID == runID && s.Runner == runID {
			return s.State
		}
	}
	return ""
}

// waitsForDeadline is the deadline every test-side wait rides. SPEC-044
// CDT-808 AC1: it is not the fix for the never-parks flake and stays at 15 s.
const waitsForDeadline = 15 * time.Second

// waitsFor polls a condition on the test's own cadence.
func waitsFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	waitsForWithin(t, what, waitsForDeadline, cond, nil)
}

// waitsForWithin polls until cond or bound, optionally naming the last readings.
func waitsForWithin(t *testing.T, what string, bound time.Duration, cond func() bool, last func() string) {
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

// fileGone reports whether a path does not exist.
func fileGone(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}

// fileExists reports whether a path exists.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// unspawned reports whether the run has no recorded runner pid: the queued
// shape (the run is running and its process was never started).
func unspawned(t *testing.T, runID string) bool {
	t.Helper()
	rec, err := readPIDFile(runID)
	return err == nil && rec.RunnerPID <= 0
}

// effectIntentSeq is the journal seq of one effect's intent row, 0 when the
// run carries none.
func effectIntentSeq(t *testing.T, eng *journal.Engine, runID, effect string) int64 {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect {
			continue
		}
		var ef journal.Effect
		if json.Unmarshal(r.Payload, &ef) != nil || ef.Effect != effect || ef.IntentSeq != 0 {
			continue
		}
		seq = r.Seq
	}
	return seq
}

// kindSeq is the journal seq of one row kind, 0 when the run carries none.
func kindSeq(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) int64 {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	for _, r := range rows {
		if r.Kind == kind {
			seq = r.Seq
		}
	}
	return seq
}

// AC2/AC3/AC4: two runs, one host, limit 1. The first spawns; the second
// claims, stays unspawned, and shows a waiting slot in the C5 ledger; the
// first completes (its slot release lands before the run_completed row),
// and the second is granted and spawns. The completed run's host slot is
// freed by the completion (AC4).
func TestAdmissionQueuesSecondRunAndStartsItWhenTheSlotFrees(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir()) // no global layer: the shipped default stands
	dir := t.TempDir()
	aDone := filepath.Join(dir, "a-done")
	bSpawn := filepath.Join(dir, "b-spawn")
	q := admissionQueue(t, eng)

	a := nativeAgent()
	reqA := startReq("ADMIT-A", "sh")
	reqA.Host = admissionHost
	reqA.Args = []string{"-c", fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.05; done", aDone)}
	doneA := supervise(t, a, eng, reqA)
	waitRunner(t, eng, "ADMIT-A")

	reqB := startReq("ADMIT-B", "sh")
	reqB.Host = admissionHost
	reqB.Args = []string{"-c", fmt.Sprintf("touch '%s'", bSpawn)}
	doneB := supervise(t, a, eng, reqB)

	// The second run claims (the route's proof row lands) and waits
	// unspawned behind the host cap: a waiting slot, no process.
	waitsFor(t, "ADMIT-B's waiting slot", func() bool {
		return slotStateOf(t, q, "ADMIT-B") == queue.SlotWaiting
	})
	if st := state(t, eng, "ADMIT-B"); st.Status != journal.StatusRunning {
		t.Fatalf("queued run status = %s, want running (the claim+start rows precede admission)", st.Name())
	}
	if !unspawned(t, "ADMIT-B") {
		t.Fatal("queued run recorded a runner pid: it spawned over the cap")
	}
	if fileExists(bSpawn) {
		t.Fatal("queued run's process started: the host cap did not bind")
	}
	if slotStateOf(t, q, "ADMIT-A") != queue.SlotHeld {
		t.Fatalf("ADMIT-A slot = %q, want held", slotStateOf(t, q, "ADMIT-A"))
	}
	// The waiter keeps its lease warm: heartbeats land on the poll ticks,
	// so the takeover scan never selects a live waiter.
	waitsFor(t, "a heartbeat on the waiting run", func() bool {
		return rowsByKind(t, eng, "ADMIT-B", journal.KindHeartbeat) >= 1
	})

	// The completed run frees its host slot: the release row lands before
	// run_completed (the fencing rule — Complete releases the lease).
	if err := os.WriteFile(aDone, []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitsFor(t, "ADMIT-A's completion", func() bool {
		return state(t, eng, "ADMIT-A").IsTerminal()
	})
	relSeq, doneSeq := effectIntentSeq(t, eng, "ADMIT-A", "slot.release"),
		kindSeq(t, eng, "ADMIT-A", journal.KindRunCompleted)
	if relSeq == 0 || doneSeq == 0 || relSeq >= doneSeq {
		t.Fatalf("fold order: slot.release seq=%d run_completed seq=%d, want release before completion",
			relSeq, doneSeq)
	}
	if slotStateOf(t, q, "ADMIT-A") != queue.SlotReleased {
		t.Fatalf("ADMIT-A slot = %q, want released", slotStateOf(t, q, "ADMIT-A"))
	}

	// The freed slot starts the queued run: its wait closes granted true,
	// it spawns, and it completes.
	waitsFor(t, "ADMIT-B's spawn", func() bool { return fileExists(bSpawn) })
	if err := <-doneB; err != nil {
		t.Fatalf("ADMIT-B supervise: %v", err)
	}
	if err := <-doneA; err != nil {
		t.Fatalf("ADMIT-A supervise: %v", err)
	}
	waitsFor(t, "ADMIT-B's completion", func() bool {
		return state(t, eng, "ADMIT-B").IsTerminal()
	})
	if slotStateOf(t, q, "ADMIT-B") != queue.SlotReleased {
		t.Fatalf("ADMIT-B slot = %q, want released at its end", slotStateOf(t, q, "ADMIT-B"))
	}
	if pending := state(t, eng, "ADMIT-B").PendingEffects(); len(pending) != 0 {
		t.Fatalf("waiting run kept a pending effect: %+v", pending)
	}
}

// AC6: the cap is a per-host constant — a claude-code run is admitted
// independently while the grok host is full.
func TestAdmissionAdmitsASecondHostIndependently(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	aHold := filepath.Join(dir, "a-hold")
	cSpawn := filepath.Join(dir, "c-spawn")
	q := admissionQueue(t, eng)

	a := nativeAgent()
	reqA := startReq("ADMIT-A2", "sh")
	reqA.Host = admissionHost
	reqA.Args = []string{"-c", fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.05; done", aHold)}
	doneA := supervise(t, a, eng, reqA)
	waitRunner(t, eng, "ADMIT-A2")

	reqC := startReq("ADMIT-C", "sh")
	reqC.Host = "claude-code"
	reqC.Args = []string{"-c", fmt.Sprintf("touch '%s'", cSpawn)}
	doneC := supervise(t, a, eng, reqC)

	waitsFor(t, "the claude-code run's spawn", func() bool { return fileExists(cSpawn) })
	if slotStateOf(t, q, "ADMIT-C") == queue.SlotWaiting {
		t.Fatal("the grok host cap bound a claude-code run")
	}
	if err := os.WriteFile(aHold, []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-doneC; err != nil {
		t.Fatalf("ADMIT-C supervise: %v", err)
	}
	if err := <-doneA; err != nil {
		t.Fatalf("ADMIT-A2 supervise: %v", err)
	}
}

// AC4: the halt frees the host slot, not only the completion: the stopped
// run's slot releases and the queued run starts.
func TestStoppedRunningRunFreesTheHostSlot(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	bSpawn := filepath.Join(dir, "b-spawn")
	q := admissionQueue(t, eng)

	a := nativeAgent()
	reqA := startReq("ADMIT-A3", "sh")
	reqA.Host = admissionHost
	reqA.Args = []string{"-c", "while :; do sleep 0.05; done"}
	doneA := supervise(t, a, eng, reqA)
	waitRunner(t, eng, "ADMIT-A3")

	reqB := startReq("ADMIT-B3", "sh")
	reqB.Host = admissionHost
	reqB.Args = []string{"-c", fmt.Sprintf("touch '%s'", bSpawn)}
	doneB := supervise(t, a, eng, reqB)
	waitsFor(t, "ADMIT-B3's waiting slot", func() bool {
		return slotStateOf(t, q, "ADMIT-B3") == queue.SlotWaiting
	})

	if err := a.Stop(context.Background(), eng, "ADMIT-A3", time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := state(t, eng, "ADMIT-A3").Name(); got != "halted:operator_halt" {
		t.Fatalf("stopped run state = %s, want halted:operator_halt", got)
	}
	if err := <-doneA; err != nil {
		t.Fatalf("ADMIT-A3 supervise: %v", err)
	}
	waitsFor(t, "ADMIT-B3's spawn after the halt", func() bool { return fileExists(bSpawn) })
	if err := <-doneB; err != nil {
		t.Fatalf("ADMIT-B3 supervise: %v", err)
	}
	waitsFor(t, "ADMIT-B3's completion", func() bool {
		return state(t, eng, "ADMIT-B3").IsTerminal()
	})
}

// AC2: a queued run is stoppable. The stop halts it (nothing implies a
// signal) and closes its open wait pair granted false, released true.
func TestStopOfQueuedRunClosesTheWaitReleased(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	aHold := filepath.Join(dir, "a-hold")
	bSpawn := filepath.Join(dir, "b-spawn")
	q := admissionQueue(t, eng)

	a := nativeAgent()
	reqA := startReq("ADMIT-A4", "sh")
	reqA.Host = admissionHost
	reqA.Args = []string{"-c", fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.05; done", aHold)}
	doneA := supervise(t, a, eng, reqA)
	waitRunner(t, eng, "ADMIT-A4")

	reqB := startReq("ADMIT-B4", "sh")
	reqB.Host = admissionHost
	reqB.Args = []string{"-c", fmt.Sprintf("touch '%s'", bSpawn)}
	doneB := supervise(t, a, eng, reqB)
	waitsFor(t, "ADMIT-B4's waiting slot", func() bool {
		return slotStateOf(t, q, "ADMIT-B4") == queue.SlotWaiting
	})

	if err := a.Stop(context.Background(), eng, "ADMIT-B4", time.Second); err != nil {
		t.Fatalf("Stop of the queued run: %v", err)
	}
	if got := state(t, eng, "ADMIT-B4").Name(); got != "halted:operator_halt" {
		t.Fatalf("stopped queued run state = %s, want halted:operator_halt", got)
	}
	// The waiter exits quietly on the halt, and the ledger closes the
	// wait granted false, released true: a released slot, no pending pair.
	if err := <-doneB; err != nil {
		t.Fatalf("ADMIT-B4 supervise: %v", err)
	}
	waitsFor(t, "ADMIT-B4's release", func() bool {
		return slotStateOf(t, q, "ADMIT-B4") == queue.SlotReleased
	})
	if pending := state(t, eng, "ADMIT-B4").PendingEffects(); len(pending) != 0 {
		t.Fatalf("the stopped queued run kept a pending effect: %+v", pending)
	}
	if fileExists(bSpawn) {
		t.Fatal("the stopped queued run spawned")
	}
	if slotStateOf(t, q, "ADMIT-A4") != queue.SlotHeld {
		t.Fatalf("the running run lost its slot to the stop of a sibling: %q",
			slotStateOf(t, q, "ADMIT-A4"))
	}
	if err := os.WriteFile(aHold, []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-doneA; err != nil {
		t.Fatalf("ADMIT-A4 supervise: %v", err)
	}
}

// AC5: a junk host_run_limit refuses the run through Preflight before any
// journal row lands — the fail-closed cap-parse rule, the refusal order
// with no row to unwind.
func TestPreflightRefusesBeforeAnyJournalRow(t *testing.T) {
	eng := newEngine(t)
	root := os.Getenv("DEVTEAM_MROOT")
	path := filepath.Join(root, ".claude", "dev-team")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "models.local.json"),
		[]byte(`{"version":1,"host_run_limit":{"grok":0}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	req := startReq("ADMIT-JUNK", "true")
	req.Host = admissionHost
	err := a.Supervise(context.Background(), eng, req)
	if !errors.Is(err, queue.ErrConfig) {
		t.Fatalf("Supervise with a junk host_run_limit err = %v, want queue.ErrConfig", err)
	}
	rows, err := eng.Events(context.Background(), "ADMIT-JUNK")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("%d journal rows after the refused preflight, want none", len(rows))
	}
}

// stubAdmitter is the CDT-721-C4 stub queue: it grants everything, its
// Release always fails, and its Slots answers the rows the test names —
// the fail-open leg: a release failure never changes a halt outcome.
type stubAdmitter struct {
	releases int
	slots    []queue.Slot
}

func (s *stubAdmitter) Preflight(queue.Request) error { return nil }

func (s *stubAdmitter) Grant(context.Context, string, int64, queue.Request) (bool, error) {
	return true, nil
}

func (s *stubAdmitter) Release(context.Context, string, int64, queue.Request) error {
	s.releases++
	return errors.New("stub: release refused")
}

func (s *stubAdmitter) Slots(context.Context) ([]queue.Slot, error) { return s.slots, nil }

// AC4 (fail-open): a release that fails changes nothing the halt outcome
// carries: the stop verb lands halted:operator_halt exactly as it does on
// a healthy ledger, and Supervise exits with no release error.
func TestAdmissionReleaseFailureLeavesTheHaltUnchanged(t *testing.T) {
	eng := newEngine(t)
	stub := &stubAdmitter{slots: []queue.Slot{{
		RunID: "ADMIT-FAIL", Runner: "ADMIT-FAIL", State: queue.SlotHeld,
		Model: "sonnet", Host: admissionHost,
	}}}
	a := nativeAgent()
	a.NewQueue = func(*journal.Engine) Admitter { return stub }

	req := startReq("ADMIT-FAIL", "sh")
	req.Host = admissionHost
	req.Args = []string{"-c", "while :; do sleep 0.05; done"}
	done := supervise(t, a, eng, req)
	waitRunner(t, eng, "ADMIT-FAIL")

	if err := a.Stop(context.Background(), eng, "ADMIT-FAIL", time.Second); err != nil {
		t.Fatalf("Stop with a failing release: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("supervise with a failing release: %v", err)
	}
	if got := state(t, eng, "ADMIT-FAIL").Name(); got != "halted:operator_halt" {
		t.Fatalf("state = %s, want halted:operator_halt — the named halt stands", got)
	}
	if stub.releases == 0 {
		t.Fatal("the stop released nothing: the release seam never ran")
	}
}

// The takeover re-spawn rides the same gate and re-derives its held slot
// (the replay-grant): a Supervise that takes over a dead supervisor's run
// with a held slot is admitted without a second grant row.
func TestTakeoverRespawnReDerivesTheHeldGrant(t *testing.T) {
	eng := newEngine(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	spawn2 := filepath.Join(dir, "spawn-2")
	q := admissionQueue(t, eng)
	ctx := context.Background()
	runID := "ADMIT-TO"

	// The crash shape: a dead supervisor's run, running under the dead
	// owner, with a live runner recorded and the slot held by a grant the
	// dead supervisor recorded.
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-721", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	proc, err := nativeAgent().Runner.Start(Spec{Command: "sh",
		Args: []string{"-c", "while :; do sleep 0.05; done"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Stop(0) }()
	if err := writePIDFile(runID, proc.PID(), 999999); err != nil {
		t.Fatal(err)
	}
	areq := queue.Request{RunID: runID, Runner: runID, Model: "sonnet", Host: admissionHost}
	if granted, err := q.Grant(ctx, deadOwner, token, areq); err != nil || !granted {
		t.Fatalf("plant the dead supervisor's grant: granted=%v err=%v", granted, err)
	}
	if slotStateOf(t, q, runID) != queue.SlotHeld {
		t.Fatal("the planted slot is not held")
	}
	time.Sleep(takeoverWait) // the lease ages past its one-second stall limit

	// The takeover: the orphan dies, the lease moves, and admission
	// re-derives the slot the dead supervisor held.
	takeover := nativeAgent()
	req := startReq(runID, "sh")
	req.Host = admissionHost
	req.Args = []string{"-c", fmt.Sprintf("touch '%s'; while :; do sleep 0.05; done", spawn2)}
	done := supervise(t, takeover, eng, req)
	waitsFor(t, "the re-spawn's runner", func() bool { return fileExists(spawn2) })

	// The replay-grant: one grant intent for the run — the takeover
	// re-derived the held slot and recorded nothing.
	if n := grantIntentCount(t, eng, runID); n != 1 {
		t.Fatalf("%d grant intents after the takeover, want exactly 1 (the replay-grant)", n)
	}
	if slotStateOf(t, q, runID) != queue.SlotHeld {
		t.Fatalf("slot after the takeover = %q, want held", slotStateOf(t, q, runID))
	}
	if err := takeover.Stop(context.Background(), eng, runID, time.Second); err != nil {
		t.Fatalf("stop the re-spawned run: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("takeover supervise: %v", err)
	}
}

// grantIntentCount counts one run's slot.grant intent rows.
func grantIntentCount(t *testing.T, eng *journal.Engine, runID string) int {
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
		if json.Unmarshal(r.Payload, &ef) == nil && ef.Effect == "slot.grant" && ef.IntentSeq == 0 {
			n++
		}
	}
	return n
}

// SPEC-044 CDT-731 AC3: a correction resumes before it steers. A steer on a
// run parked at halted:workflow_halt journals run_resumed first — under the
// live lease token the steer verb already carries — then records the steer
// line, and the run stands running again. The park's halt row keeps
// retry_remaining 0: the budget governs the automatic resume, never the
// operator's correction, so the halt–resume–halt cycle parks and resumes
// again without a refusal, while a steer on every other halt stays refused.
func TestSteerOnAParkedRunResumesBeforeItSteers(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-731"
	ctx := context.Background()

	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, deadOwner, "CDT-731", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := writePIDFile(runID, 999999, 999999); err != nil {
		t.Fatal(err)
	}
	cause := "the last autopilot card of ticket CDT-731 is a halt: " +
		"bc=BC6 (terminal autopilot card) gate=ship-choice rationale=the ship gate is blocked"
	if err := m.Halt(ctx, deadOwner, token, run.ReasonWorkflowHalt, cause); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	const answer = "the answer to the gate's question"
	if err := a.Steer(ctx, eng, runID, answer); err != nil {
		t.Fatalf("steer on the parked run: %v", err)
	}
	assertResumedBeforeEachSteer(t, eng, runID, 1)

	st := state(t, eng, runID)
	if st.Name() != "running" {
		t.Fatalf("state after the correction = %s, want running", st.Name())
	}
	if len(st.Halts) != 1 || st.Halts[0].Remaining != 0 || st.Halts[0].Budget != 0 {
		t.Fatalf("halt rows after the resume = %+v, want one parked row with budget 0 remaining 0",
			st.Halts)
	}
	lines, err := readSteerLines(runID)
	if err != nil || len(lines) != 1 || lines[0].Message != answer {
		t.Fatalf("steer lines = %+v (err %v), want the correction's message", lines, err)
	}

	// The cycle: a later halt card re-parks the resumed run and the next
	// correction resumes it again — the halt–resume–halt cycle neither
	// exhausts a budget the correction never had nor refuses a replay.
	for i := 2; i <= 3; i++ {
		if err := m.Halt(ctx, deadOwner, token, run.ReasonWorkflowHalt, cause); err != nil {
			t.Fatalf("re-park %d: %v", i, err)
		}
		if st := state(t, eng, runID); st.Name() != "halted:workflow_halt" ||
			st.Halt.Remaining != 0 {
			t.Fatalf("after re-park %d: state = %s halt %+v, want halted:workflow_halt with remaining 0",
				i, st.Name(), st.Halt)
		}
		if err := a.Steer(ctx, eng, runID, fmt.Sprintf("the answer, round %d", i)); err != nil {
			t.Fatalf("steer on re-parked run %d: %v", i, err)
		}
		assertResumedBeforeEachSteer(t, eng, runID, i)
		if st := state(t, eng, runID); st.Name() != "running" {
			t.Fatalf("after correction %d: state = %s, want running", i, st.Name())
		}
	}

	// The door is the parked halt's alone: a steer on another named halt
	// keeps today's refusal, and it writes nothing.
	if err := m.Halt(ctx, deadOwner, token, run.ReasonOperatorHalt, "stopped by the operator"); err != nil {
		t.Fatal(err)
	}
	if err := a.Steer(ctx, eng, runID, "no stdin to reach"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("steer on halted:operator_halt: err = %v, want %v", err, ErrNotRunning)
	}
	if n := resumedRows(t, eng, runID); n != 3 {
		t.Errorf("run_resumed rows after the refusal = %d, want the three corrections' 3", n)
	}
}

// assertResumedBeforeEachSteer reads the run's journal and checks the resume
// door's order: every steer intent lands behind the run_resumed row that
// opened its attempt, one pair per correction.
func assertResumedBeforeEachSteer(t *testing.T, eng *journal.Engine, runID string, want int) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var resumed, steers []int64
	for _, ev := range rows {
		if ev.Kind == journal.KindRunResumed {
			resumed = append(resumed, ev.Seq)
			continue
		}
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var eff journal.Effect
		if json.Unmarshal(ev.Payload, &eff) != nil {
			t.Fatalf("side_effect row %d is not the payload shape: %s", ev.Seq, ev.Payload)
		}
		if eff.Effect == EffectSteer {
			steers = append(steers, ev.Seq)
		}
	}
	if len(resumed) != want || len(steers) != want {
		t.Fatalf("rows: %d run_resumed, %d steer intents; want %d pairs", len(resumed), len(steers), want)
	}
	for i := 0; i < want; i++ {
		if steers[i] <= resumed[i] {
			t.Errorf("steer intent seq %d did not land behind its resume seq %d", steers[i], resumed[i])
		}
		if i > 0 && resumed[i] <= steers[i-1] {
			t.Errorf("resume seq %d did not land behind the prior steer intent seq %d",
				resumed[i], steers[i-1])
		}
	}
}

// resumedRows counts the run's run_resumed rows.
func resumedRows(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	return rowsByKind(t, eng, runID, journal.KindRunResumed)
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-812 — a shipped ticket closes the run it shipped
// ---------------------------------------------------------------------------
//
// The four frames below are verbatim lines of the recorded CDT-810 driver
// session — the run this ticket's defect names (shipped v2.9.24, journal
// run_halted operator_halt 2026-12-12T05:50:15Z):
// ~/.grok/sessions/%2Fhome%2Fmalcolm%2Fvibes%2Fclaude-dev-team/
// 01a267bd-108e-7613-b920-43f91a4a2e87/updates.jsonl lines 2319-2322. They are
// the session's last turn: the CI monitor's verdict read inside the turn, the
// closeout prose, the stop hook, and the turn-end frame. AC4 pins recorded
// frames — a fixture the host never produced is refused. The recorder's
// timestamp envelope rides the recorded bytes; the capture decodes the ACP
// frame inside it and ignores the rest.
const recordedCIResultFrame = `{"timestamp":1797054358,"timestamp_us":1797054358566619,"method":"session/update","params":{"sessionId":"01a267bd-108e-7613-b920-43f91a4a2e87","update":{"sessionUpdate":"tool_call_update","toolCallId":"call_73d125ea0c1cc8fa32eb0658","status":"completed","content":[{"type":"content","content":{"type":"text","text":"CI RESULT: completed:success\n"}}],"rawOutput":{"type":"Bash","output":[67,73,32,82,69,83,85,76,84,58,32,99,111,109,112,108,101,116,101,100,58,115,117,99,99,101,115,115,10],"output_for_prompt":"exit: 0\nCI RESULT: completed:success\n","exit_code":0,"command":"tail -3 /home/malcolm/.grok/sessions/%2Fhome%2Fmalcolm%2Fvibes%2Fclaude-dev-team/01a267bd-108e-7613-b920-43f91a4a2e87/terminal/monitor-call_a6c13c4c0c41cd31eeb04529.log","truncated":false,"signal":null,"timed_out":false,"description":"Read CI monitor final output","current_dir":"/home/malcolm/vibes/claude-dev-team","output_file":"/home/malcolm/.grok/sessions/%2Fhome%2Fmalcolm%2Fvibes%2Fclaude-dev-team/01a267bd-108e-7613-b920-43f91a4a2e87/terminal/call_73d125ea0c1cc8fa32eb0658.log","total_bytes":29}},"_meta":{"totalTokens":236636,"requestTrimmedTokens":17258,"eventId":"01a267bd-108e-7613-b920-43f91a4a2e87-91516","agentTimestampMs":1797054354651,"promptId":"task-completed-b706605c-3ff9-4b6d-a27b-de446a05005b","streamStartMs":1797054344364,"turnStartMs":1797054183300,"updateType":"ToolCallUpdate","updateParams":{"toolCallId":"call_73d125ea0c1cc8fa32eb0658","status":"Completed"}}}}`

const recordedCloseoutProseFrame = `{"timestamp":1797054365,"timestamp_us":1797054365379376,"method":"session/update","params":{"sessionId":"01a267bd-108e-7613-b920-43f91a4a2e87","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"The CI monitor confirms what you reported: **run 48934762089 completed success** (` + "`" + `completed:success` + "`" + `) — the smoke lane is green on the v2.9.24 fold ` + "`" + `d1815e7f` + "`" + `.\n\nThat was the last open item. Everything is closed: Linear Done, worktree released, ledger final at 7 cards, plugin 2.9.24 deployed. No further action pending on CDT-810."}},"_meta":{"totalTokens":236645,"requestTrimmedTokens":17258,"eventId":"01a267bd-108e-7613-b920-43f91a4a2e87-91558","agentTimestampMs":1797054365327,"promptId":"task-completed-b706605c-3ff9-4b6d-a27b-de446a05005b","streamStartMs":1797054354837,"turnStartMs":1797054183300,"updateType":"AgentMessageChunk","chunkId":40}}}`

const recordedStopHookFrame = `{"timestamp":1797054365,"timestamp_us":1797054365523550,"method":"_x.ai/session/update","params":{"sessionId":"01a267bd-108e-7613-b920-43f91a4a2e87","update":{"sessionUpdate":"hook_execution","event_name":"stop","prompt_id":"task-completed-b706605c-3ff9-4b6d-a27b-de446a05005b","runs":[{"name":"project/settings:stop[0].hooks[0]","status":{"status":"success","elapsed_ms":13}},{"name":"plugin/ralph-loop/hooks:stop[0].hooks[0]","status":{"status":"success","elapsed_ms":2}},{"name":"plugin/security-guidance/hooks:stop[0].hooks[0]","status":{"status":"success","elapsed_ms":109}}]},"_meta":{"eventId":"01a267bd-108e-7613-b920-43f91a4a2e87-91562","agentTimestampMs":1797054365523}}}`

const recordedDriverTurnEndFrame = `{"timestamp":1797054365,"timestamp_us":1797054365595406,"method":"_x.ai/session/update","params":{"sessionId":"01a267bd-108e-7613-b920-43f91a4a2e87","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-b706605c-3ff9-4b6d-a27b-de446a05005b","stop_reason":"end_turn","usage":{"inputTokens":709489,"outputTokens":246,"totalTokens":709735,"cachedReadTokens":479232,"cacheCreationTokens":0,"reasoningTokens":3,"modelCalls":3,"apiDurationMs":181108,"modelUsage":{"glm5.3-flash-320b-a18b-8x512k-exl3-kv8-dflash2-tp2":{"inputTokens":709489,"outputTokens":246,"totalTokens":709735,"cachedReadTokens":479232,"cacheCreationTokens":0,"reasoningTokens":3,"modelCalls":3,"apiDurationMs":181108}},"numTurns":3},"elapsed_ms":182295},"_meta":{"eventId":"01a267bd-108e-7613-b920-43f91a4a2e87-91563","agentTimestampMs":1797054365595}}}`

// The two frames below are verbatim lines of the other two live sessions AC4
// names — the last turn-end frame each streamed. They ride beside the CDT-810
// frames above so the suite proves the close leg over the shapes of all three
// live sessions, not one (SPEC-044 CDT-812 AC4).
//
// CDT-717-r2 — session 01a26b0a-06e0-7d93-902b-f3ae85d347f6, line 84 of
// ~/.grok/sessions/%2Fhome%2Fmalcolm%2Fvibes%2Fclaude-dev-team/01a26b0a-06e0-7d93-902b-f3ae85d347f6/updates.jsonl.
// Its final turn ends on an error (stop_reason "error", error_kind
// max_tokens_truncation) — the negative shape of the same frame.
//
// CDT-741 — session 01a2674b-f8ab-77e2-94ec-04d1a2bb8985, the tail line (286) of
// ~/.grok/sessions/%2Fhome%2Fmalcolm%2Fvibes%2Fclaude-dev-team%2F.worktrees%2FCDT-741/01a2674b-f8ab-77e2-94ec-04d1a2bb8985/updates.jsonl.
// Its one turn_completed frame, stop_reason end_turn.
const recordedR717TurnEndFrame = `{"timestamp":1797092788,"timestamp_us":1797092788281910,"method":"_x.ai/session/update","params":{"sessionId":"01a26b0a-06e0-7d93-902b-f3ae85d347f6","update":{"sessionUpdate":"turn_completed","prompt_id":"01a26b0a-0d2d-7080-875b-cb654431f896","stop_reason":"error","agent_result":"response truncated by max_tokens","error_kind":"max_tokens_truncation","error":{"code":-32603,"message":"Internal error","data":{"message":"response truncated by max_tokens","error_kind":"max_tokens_truncation","promptUsage":{"inputTokens":1314591,"outputTokens":1658,"totalTokens":1316249,"cachedReadTokens":1166091,"cacheCreationTokens":0,"reasoningTokens":774,"modelCalls":13,"apiDurationMs":232577,"modelUsage":{"swift1.5-flash-next-125b-a6b-6x256k-oq4e-kv8-mtp":{"inputTokens":1314591,"outputTokens":1658,"totalTokens":1316249,"cachedReadTokens":1166091,"cacheCreationTokens":0,"reasoningTokens":774,"modelCalls":13,"apiDurationMs":232577}},"numTurns":13}}},"usage":{"inputTokens":1314591,"outputTokens":1658,"totalTokens":1316249,"cachedReadTokens":1166091,"cacheCreationTokens":0,"reasoningTokens":774,"modelCalls":13,"apiDurationMs":232577,"modelUsage":{"swift1.5-flash-next-125b-a6b-6x256k-oq4e-kv8-mtp":{"inputTokens":1314591,"outputTokens":1658,"totalTokens":1316249,"cachedReadTokens":1166091,"cacheCreationTokens":0,"reasoningTokens":774,"modelCalls":13,"apiDurationMs":232577}},"numTurns":13},"elapsed_ms":637626},"_meta":{"eventId":"01a26b0a-06e0-7d93-902b-f3ae85d347f6-212047","agentTimestampMs":1797092788200}}}`

const recordedR741TurnEndFrame = `{"timestamp":1797030578,"timestamp_us":1797030578987260,"method":"_x.ai/session/update","params":{"sessionId":"01a2674b-f8ab-77e2-94ec-04d1a2bb8985","update":{"sessionUpdate":"turn_completed","prompt_id":"01a2674b-f9d2-7e02-8060-9bf77a67cae7","stop_reason":"end_turn","usage":{"inputTokens":2272514,"outputTokens":21801,"totalTokens":2294315,"cachedReadTokens":2109440,"cacheCreationTokens":0,"reasoningTokens":13437,"modelCalls":40,"apiDurationMs":1164100,"modelUsage":{"glm5.3-flash-320b-a18b-8x512k-exl3-kv8-dflash2-tp2":{"inputTokens":2272514,"outputTokens":21801,"totalTokens":2294315,"cachedReadTokens":2109440,"cacheCreationTokens":0,"reasoningTokens":13437,"modelCalls":40,"apiDurationMs":1164100}},"numTurns":40},"elapsed_ms":1216856},"_meta":{"eventId":"01a2674b-f8ab-77e2-94ec-04d1a2bb8985-9288","agentTimestampMs":1797030578987}}}`

// The ids of the four live sessions AC4 names — the closed provenance set of
// the suite's recorded fixtures. Each id is the sessionId its recorded frames
// carry: CDT-810 (the driver session this ticket's defect names), CDT-717-r2,
// CDT-741, and CDT-819 (the run CDT-823's defect names, added by CDT-823 AC2).
const (
	cdt810LiveSession   = "01a267bd-108e-7613-b920-43f91a4a2e87"
	cdt717r2LiveSession = "01a26b0a-06e0-7d93-902b-f3ae85d347f6"
	cdt741LiveSession   = "01a2674b-f8ab-77e2-94ec-04d1a2bb8985"
	cdt819LiveSession   = "01a26d98-33e1-7761-b0a9-0eb6fc235a80"
)

// liveSessions is that set keyed by session id, valued by the ticket the session
// ran. A frame whose sessionId is not a key of this map is a fixture the host
// never produced (SPEC-044 CDT-812 AC4).
var liveSessions = map[string]string{
	cdt810LiveSession:   "CDT-810",
	cdt717r2LiveSession: "CDT-717-r2",
	cdt741LiveSession:   "CDT-741",
	cdt819LiveSession:   "CDT-819",
}

// The CDT-819 run's final turn, as that session recorded it — the first run
// chiefd 0.9.22 launched, whose shipped close leg never fired (SPEC-044
// CDT-823). Read verbatim out of
// ~/.grok/sessions/%2Fhome%2Fmalcolm%2Fvibes%2Fclaude-dev-team/01a26d98-33e1-7761-b0a9-0eb6fc235a80/updates.jsonl
// (lines 1189, 1203, 1204, captured 2026-12-13): the last visible-text chunk of
// the turn that wrote the ship-choice merge card, its stop hook, and its
// turn_completed frame. CDT-812 AC4 fixes the fixture's source; CDT-823 AC2
// extends the closed provenance set with the session the defect names.
const recordedCdt819MessageChunkFrame = `{"timestamp":1797150223,"timestamp_us":1797150223283456,"method":"session/update","params":{"sessionId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Card written. Verifying the ledger sequence and that the earlier cards are untouched."}},"_meta":{"totalTokens":182162,"requestTrimmedTokens":60305,"eventId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80-37022","agentTimestampMs":1797150218059,"promptId":"6b330d95-4120-4324-ae5e-186f4f466853","streamStartMs":1797150214629,"turnStartMs":1797150016372,"updateType":"AgentMessageChunk","chunkId":23}}}`

const recordedCdt819StopHookFrame = `{"timestamp":1797150251,"timestamp_us":1797150251336762,"method":"_x.ai/session/update","params":{"sessionId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80","update":{"sessionUpdate":"hook_execution","event_name":"stop","prompt_id":"6b330d95-4120-4324-ae5e-186f4f466853","runs":[{"name":"project/settings:stop[0].hooks[0]","status":{"status":"success","elapsed_ms":13}},{"name":"plugin/ralph-loop/hooks:stop[0].hooks[0]","status":{"status":"success","elapsed_ms":2}},{"name":"plugin/security-guidance/hooks:stop[0].hooks[0]","status":{"status":"success","elapsed_ms":98}}]},"_meta":{"eventId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80-37170","agentTimestampMs":1797150251336}}}`

const recordedCdt819TurnEndFrame = `{"timestamp":1797150251,"timestamp_us":1797150251410946,"method":"_x.ai/session/update","params":{"sessionId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80","update":{"sessionUpdate":"turn_completed","prompt_id":"6b330d95-4120-4324-ae5e-186f4f466853","stop_reason":"end_turn","usage":{"inputTokens":729832,"outputTokens":1119,"totalTokens":730951,"cachedReadTokens":540672,"cacheCreationTokens":0,"reasoningTokens":191,"modelCalls":4,"apiDurationMs":232514,"modelUsage":{"glm5.3-flash-320b-a18b-8x512k-exl3-kv8-dflash2-tp2":{"inputTokens":729832,"outputTokens":1119,"totalTokens":730951,"cachedReadTokens":540672,"cacheCreationTokens":0,"reasoningTokens":191,"modelCalls":4,"apiDurationMs":232514}},"numTurns":4},"elapsed_ms":235038},"_meta":{"eventId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80-37171","agentTimestampMs":1797150251410}}}`

// The CDT-819 run's ACP wire frames — the bytes its capture's stream carried, the
// recorder file names none of them. The session/new answer carries the session id
// the run journaled at 04:10:21Z (the agent.session row); the prompt answer is the
// response that ended the turn the 08:20:16Z steer opened, and that steer's
// request — id 4, naming session 01a26d98 — is the run's own agent.steer row.
// ACP v1 requires stopReason on that response, and probe P-GK-ACP-1 fixes the
// wire envelope (jsonrpc "2.0", the id the client sent).
const (
	recordedCdt819SessionNewAnswer = `{"jsonrpc":"2.0","id":1,"result":{"sessionId":"01a26d98-33e1-7761-b0a9-0eb6fc235a80"}}`
	recordedCdt819PromptAnswer     = `{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`
)

// acpFrameIDs reads the two identity fields a recorded Grok frame carries: the
// sessionId of its params and the recorder's _meta.eventId. An empty answer is
// a frame that names none, so the caller's provenance check refuses it.
func acpFrameIDs(line string) (sessionID, eventID string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return "", ""
	}
	// The recorder stamps _meta inside params, beside the update it describes.
	var frame struct {
		Params struct {
			SessionID string `json:"sessionId"`
			Meta      struct {
				EventID string `json:"eventId"`
			} `json:"_meta"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return "", ""
	}
	return frame.Params.SessionID, frame.Params.Meta.EventID
}

// recordedFixtureProvenance is AC4's refusal of an invented fixture. A frame the
// suite feeds a run must ride one of the four live sessions, its sessionId
// being wantSession, and carry that session's own eventId — the recorder stamps
// it `<sessionId>-<n>`. A frame naming a session the host never produced is not
// a recorded frame, whatever its shape says.
func recordedFixtureProvenance(frame, wantSession string) error {
	session, event := acpFrameIDs(frame)
	if session != wantSession {
		return fmt.Errorf("the fixture names session %q, want the recorded session %q",
			session, wantSession)
	}
	if _, ok := liveSessions[session]; !ok {
		return fmt.Errorf("session %q is not one of the four live sessions", session)
	}
	if !strings.HasPrefix(event, session+"-") {
		return fmt.Errorf("the fixture's eventId %q is not the %q shape the recorder stamps",
			event, session+"-…")
	}
	return nil
}

// unproducedTurnEndFrame is a fixture the host never produced: the recorded
// CDT-741 turn-end bytes with both identity fields — the sessionId and the
// eventId, which is the sessionId with a counter suffix — swapped for a session
// no live session carries. The frame stays well-formed and names an ended turn;
// only its provenance is invented.
func unproducedTurnEndFrame(t *testing.T) string {
	t.Helper()
	const unproduced = "00000000-0000-0000-0000-000000000000"
	if n := strings.Count(recordedR741TurnEndFrame, cdt741LiveSession); n != 2 {
		t.Fatalf("the recorded frame carries its session id %d times, want twice "+
			"(the sessionId and the eventId) — the swap names both", n)
	}
	return strings.ReplaceAll(recordedR741TurnEndFrame, cdt741LiveSession, unproduced)
}

// acpTurnEndFrame reads the ended turn out of one Grok ACP line — the frame
// the host streams on the _x.ai/session/update extension channel when the
// session's turn ends (SPEC-044 CDT-812 AC1c).
// COPY-ACCEPTED: divergence-expected — hostadapter.acpTurnEndFrame owns the
// decoder; this is the test's mirror of the same frame fields.
func acpTurnEndFrame(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return false
	}
	return frame.Method == "_x.ai/session/update" &&
		frame.Params.Update.SessionUpdate == "turn_completed"
}

// acpPromptTurnEndFrame is the ACP wire's own turn-end frame: the response that
// answers the client's session/prompt request. ACP v1 requires stopReason on that
// response (the protocol's PromptResponse), and the frame carries the probe wire's
// envelope — jsonrpc "2.0" and the id the client sent. The CDT-819 run's journal
// records the prompt requests it sent: the premise answered id 1
// (agent.premise intent) and its steers ids 2, 3, and 4 (agent.steer intents), all
// naming session 01a26d98. This is the frame a live ACP run's stdout carries when
// its turn ends.
// COPY-ACCEPTED: divergence-expected — the mirror of the response arm of
// hostadapter.acpTurnEndFrame; acpTurnEndFrame above mirrors its turn_completed arm.
func acpPromptTurnEndFrame(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || trimmed[0] != '{' {
		return false
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Result *struct {
			StopReason string `json:"stopReason"`
		} `json:"result"`
	}
	if json.Unmarshal([]byte(trimmed), &frame) != nil {
		return false
	}
	return frame.Method == "" && frame.ID != nil && frame.Result != nil &&
		frame.Result.StopReason != ""
}

// acpRecordedTurnEndFrame is the shipped leg's turn-end reading with AC4's
// provenance guard on it: the frame must name the host's ended turn and ride one
// of the four live sessions, stamped with that session's own eventId. A
// well-formed turn_completed frame from a session the host never produced names
// no ended turn — the leg stays silent, fail-closed, the CDT-671 capture-less
// shape.
//
// The prompt-response frame is the guard's one exception, because it names no
// session at all: a JSON-RPC response carries the id of the request it answers
// and nothing else, so its provenance is the prompt request the run's journal
// recorded (acpPromptTurnEndFrame's note). AC4 refuses an invented provenance;
// a frame with no session field to invent has nothing to refuse.
// COPY-ACCEPTED: divergence-expected — hostadapter.acpTurnEndFrame owns the
// production decoder and reads the frame's shape only; the provenance guard is
// the suite's AC4 rule about fixtures, not a reading of the host.
func acpRecordedTurnEndFrame(line string) bool {
	if acpPromptTurnEndFrame(line) {
		return true
	}
	if !acpTurnEndFrame(line) {
		return false
	}
	session, event := acpFrameIDs(line)
	if _, ok := liveSessions[session]; !ok {
		return false
	}
	return strings.HasPrefix(event, session+"-")
}

// acpTurnEndCapture is the session capture of the CDT-812 proofs: the banner
// tail plus the ended-turn reading, the two signals the shipped close leg
// shares (SPEC-044 CDT-812 AC1c). Its turn-end reading carries AC4's provenance
// guard, so a fixture the host never produced ends nothing. Its stamp clock
// rides the ship cards' fixture clock (currentAttemptTS), so the ended turn
// stands at or after the card it closes on (SPEC-044 CDT-826 AC2).
func acpTurnEndCapture() *tailCapture {
	return &tailCapture{decode: acpChunkText, turnEnd: acpRecordedTurnEndFrame,
		turnEndAt: currentAttemptClock}
}

// currentAttemptClock is currentAttemptTS's clock — a stamp this attempt writes,
// one hour ahead of the wall clock the fixtures lay down.
func currentAttemptClock() time.Time { return time.Now().UTC().Add(time.Hour) }

// shipCardLineFor is the terminal ship-choice card the ship gate appends: gate
// "ship-choice" with the ship ruling's decision, stamped in this attempt
// (SPEC-044 CDT-812 AC1a, the vocabulary skills/autopilot/append-card.sh writes).
func shipCardLineFor(t *testing.T, ticket, decision string) string {
	t.Helper()
	return shipCardLineAt(t, ticket, decision, currentAttemptTS())
}

// shipCardLineAt is the terminal ship-choice card stamped at a named instant —
// the card a release appended at a moment the proof names (SPEC-044 CDT-826 AC3).
func shipCardLineAt(t *testing.T, ticket, decision, ts string) string {
	t.Helper()
	return cardLineTS(t, ticket, decision, "null", 90, ts)
}

// appendCaptureFrames streams frames into a test capture the way the host's
// stdout stream does — the proof's way to land a frame in the middle of a run
// (SPEC-044 CDT-826 AC3). It answers the write's error, so a proof can land a
// frame from the supervision loop's own goroutine, where t.Fatal has no place.
func appendCaptureFrames(cap *tailCapture, frames ...string) error {
	for _, f := range frames {
		if _, err := cap.Write([]byte(f + "\n")); err != nil {
			return err
		}
	}
	return nil
}

// writeCaptureFrames is appendCaptureFrames for a proof that writes from its own
// goroutine.
func writeCaptureFrames(t *testing.T, cap *tailCapture, frames ...string) {
	t.Helper()
	if err := appendCaptureFrames(cap, frames...); err != nil {
		t.Fatal(err)
	}
}

// cardGateLineTS is one card of the frozen SPEC-033 M13 key order carrying a
// named gate — a gate the shipped leg must not read as a ship card.
func cardGateLineTS(t *testing.T, ticket, gate, decision, ts string) string {
	t.Helper()
	return testutil.CardLine(testutil.Card{
		TS:         ts,
		RunID:      "CDT-690",
		TicketID:   ticket,
		Gate:       gate,
		Decision:   decision,
		DecidedBy:  "autopilot",
		Confidence: 90,
		Rationale:  "the ship gate is blocked",
		Budget: testutil.Budget{
			Iteration:  json.RawMessage("3"),
			WallClockS: json.RawMessage("1800"),
		},
		Actor: "autopilot",
	})
}

// cardGateLineBC is one card of a named gate that also carries a blocking
// condition — the plan-approve halt card the recorded CDT-819 ledger carries
// (gate "plan-approve", decision "halt", blocking_condition 1, the spelling
// skills/autopilot/append-card.sh writes).
func cardGateLineBC(t *testing.T, ticket, gate, decision, bcRaw, ts string) string {
	t.Helper()
	return testutil.CardLine(testutil.Card{
		TS:                ts,
		RunID:             "CDT-690",
		TicketID:          ticket,
		Gate:              gate,
		Decision:          decision,
		DecidedBy:         "autopilot",
		Confidence:        95,
		BlockingCondition: json.RawMessage(bcRaw),
		Rationale:         "the ship gate is blocked",
		Budget: testutil.Budget{
			Iteration:  json.RawMessage("3"),
			WallClockS: json.RawMessage("1800"),
		},
		Actor: "autopilot",
	})
}

// gitIn runs git in one directory and fails the test on any refusal.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{"-C", dir, "-c", "user.name=CDT-812",
		"-c", "user.email=cdt812@test.invalid", "-c", "commit.gpgsign=false"}
	cmd := exec.Command("git", append(base, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// masterRepoWithCommits makes the test's $MROOT a git repository whose master
// branch carries one commit per subject, newest last, each pushed to the
// repository's origin remote, and answers the newest commit's sha. The push is
// what makes origin/master — the ref the shipped close leg reads — carry the
// fold (SPEC-044 CDT-826 AC1). The subjects are the release-fold shape the live
// master carries: "fix: v2.9.24 — <prose> (CDT-810). <body>" (SPEC-044
// CDT-812 AC1b).
func masterRepoWithCommits(t *testing.T, subjects ...string) string {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, mroot, "init", "-q", "-b", "master")
	addOriginRemote(t)
	sha := ""
	for _, subject := range subjects {
		sha = commitOnMaster(t, subject)
	}
	return sha
}

// addOriginRemote gives the test's $MROOT an origin remote — a bare repository
// beside it — so origin/master is the remote-tracking ref a push moves
// (SPEC-044 CDT-826 AC1).
func addOriginRemote(t *testing.T) {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	remote := mroot + "-origin.git"
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, remote, "init", "-q", "--bare", "-b", "master")
	gitIn(t, mroot, "remote", "add", "origin", remote)
}

// pushMasterToOrigin pushes local master to origin, moving origin/master to the
// released tip (SPEC-044 CDT-826 AC1's push).
func pushMasterToOrigin(t *testing.T) {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, mroot, "push", "-q", "origin", "master")
}

// commitOnMaster writes one release-fold commit on master and pushes it, so the
// commit is released, and answers its sha.
func commitOnMaster(t *testing.T, subject string) string {
	t.Helper()
	sha := commitOnLocalMaster(t, subject)
	pushMasterToOrigin(t)
	return sha
}

// commitOnLocalMaster writes one release-fold commit on LOCAL master and leaves
// origin/master where it was — the CDT-816 shape: the fold landed, the push has
// not moved the ref (SPEC-044 CDT-826 AC1). It answers the commit's sha.
func commitOnLocalMaster(t *testing.T, subject string) string {
	t.Helper()
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(mroot, fmt.Sprintf("cdt812-commit-%d", time.Now().UnixNano()))
	if err := os.WriteFile(path, []byte(subject+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, mroot, "add", "--", path)
	gitIn(t, mroot, "commit", "-q", "-m", subject)
	return gitIn(t, mroot, "rev-parse", "HEAD")
}

// foldSubject is the master subject a shipped ticket's release fold writes.
func foldSubject(ticket string) string {
	return fmt.Sprintf("fix: v2.9.24 — Chief closes a run whose ticket shipped (%s). "+
		"The close leg reads the ship card, the master fold, and the ended turn.", ticket)
}

// shippedRunStart supervises one CDT-812 proof run over a Grok ACP session
// that prints its frames and then idles, the way the steerable host does. The
// capture carries the banner tail and the ended-turn reading.
func shippedRunStart(t *testing.T, eng *journal.Engine, runID, ticket string,
	frames ...string) error {
	t.Helper()
	a := &Agent{Runner: Native{Stdout: acpTurnEndCapture(), Stderr: io.Discard}}
	req := startReq(runID, frameScript(frames...))
	req.Ticket = ticket
	return a.Supervise(context.Background(), eng, req)
}

// startShippedLegRun starts a shipped-leg proof run that keeps riding: the
// session streams its frames and never exits, so the close legs are the only
// signals the loop can act on. Its fixtures are laid down before it starts.
func startShippedLegRun(t *testing.T, eng *journal.Engine, runID string,
	frames ...string) *cardLegRun {
	t.Helper()
	t.Setenv("DEVTEAM_STALL_LIMIT", neverParksStallLimit)
	a := &Agent{Runner: Native{Stdout: acpTurnEndCapture(), Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID, frameScript(frames...)))
	}()
	return &cardLegRun{eng: eng, runID: runID, cancel: cancel, done: done}
}

// assertKeepsTheRunRiding proves the shipped leg completes nothing: the run
// reaches running, stays running across the poll-tick window (parkWindow, ten
// 100 ms ticks), writes no terminal row, and leaves the ledger untouched.
func (r *cardLegRun) assertKeepsTheRunRiding(t *testing.T, ticket string, ledger []byte) {
	t.Helper()
	r.waitsForRun(t, "the run to start", func() bool {
		return state(t, r.eng, r.runID).Name() == "running"
	})
	time.Sleep(parkWindow)
	select {
	case err := <-r.done:
		t.Fatalf("the supervision loop exited inside the poll-tick window: %v", err)
	default:
	}
	st := state(t, r.eng, r.runID)
	if st.Name() != "running" {
		t.Errorf("state past the poll-tick window = %s, want running", st.Name())
	}
	for kind, want := range map[journal.Kind]int{
		journal.KindRunCompleted: 0,
		journal.KindRunHalted:    0,
		journal.KindRunResumed:   0,
		journal.KindRunFailed:    0,
	} {
		if n := rowsByKind(t, r.eng, r.runID, kind); n != want {
			t.Errorf("%s rows = %d, want %d", kind, n, want)
		}
	}
	r.quietShutdown(t)
	if ticket != "" {
		if after := readCards(t, ticket); string(after) != string(ledger) {
			t.Errorf("the agent wrote to the %s decision-card ledger", ticket)
		}
	}
}

// AC1 + AC4: the shipped close leg over the recorded CDT-810 session. The
// ticket's terminal card is the ship card, master carries the fold that names
// the ticket, and the session ends its turn after the closeout prose. The run
// closes completed on that tick — one run_completed naming result.signal
// "shipped", the matched card, and the matched commit — the host process is
// stopped, and the run files are gone, all with no operator action.
func TestSuperviseShippedTicketCompletesTheRunOnRecordedGrokFrames(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-810-1797036860"
	ticket := "CDT-810"
	writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	sha := masterRepoWithCommits(t, foldSubject(ticket))

	if err := shippedRunStart(t, eng, runID, ticket,
		recordedCIResultFrame, recordedCloseoutProseFrame,
		recordedStopHookFrame, recordedDriverTurnEndFrame); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	st := state(t, eng, runID)
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed — a shipped ticket ends its run", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly one", n)
	}
	for kind, want := range map[journal.Kind]int{
		journal.KindRunHalted:  0,
		journal.KindRunResumed: 0,
		journal.KindRunFailed:  0,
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
			Commit   string `json:"commit"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payloadOfKind(t, eng, runID, journal.KindRunCompleted), &row); err != nil {
		t.Fatal(err)
	}
	if row.Result.Signal != "shipped" || row.Result.ExitCode != 0 {
		t.Errorf("run_completed result = %+v, want exit_code 0 and signal shipped",
			row.Result)
	}
	for _, want := range []string{ticket, "ship-choice", "merge"} {
		if !strings.Contains(row.Result.Matched, want) {
			t.Errorf("run_completed result.matched = %q, want the matched card naming %s",
				row.Result.Matched, want)
		}
	}
	if row.Result.Commit != sha {
		t.Errorf("run_completed result.commit = %q, want the matched master commit %q",
			row.Result.Commit, sha)
	}
	if got := probePID(spawnedPID(t, eng, runID)); got != processDead {
		t.Errorf("the host process reads %s, want %s — a shipped run stops its host",
			got, processDead)
	}
	assertRunFilesGone(t, runID)
}

// AC1: the ship card's other ship verdict, "proceed", closes the run the same
// way (the vocabulary skills/autopilot/append-card.sh writes for a ship ruling).
func TestSuperviseShippedTicketWithAProceedCardCompletesTheRun(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-741-1797029000"
	ticket := "CDT-741"
	writeCards(t, ticket, shipCardLineFor(t, ticket, "proceed"))
	masterRepoWithCommits(t, foldSubject(ticket))

	if err := shippedRunStart(t, eng, runID, ticket,
		recordedCloseoutProseFrame, recordedDriverTurnEndFrame); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly one", n)
	}
	assertRunFilesGone(t, runID)
}

// AC2 + AC4: the idle-wait shape, on recorded frames. CDT-810's closeout left
// its CI monitor running across the turn boundary and idled: the monitor
// started 2026-12-12T05:14:55Z and exited when CI finished (~05:37Z), and the
// host delivered its end frame at 05:43:03Z only inside the turn the driver's
// 05:37:59Z steer opened. The shape the fix produces is below: the closeout
// reads the CI verdict inside the turn (recordedCIResultFrame — the monitor
// log read as a tool result), the ship card and the master fold stand, and the
// turn ends. No operator steer is in the frames and none is needed — the run
// ends completed on AC1's leg, with zero steer intents recorded.
func TestSuperviseCIVerdictReadInsideTheTurnClosesTheRunWithNoSteer(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-810-1797054183300"
	ticket := "CDT-810"
	writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	sha := masterRepoWithCommits(t, foldSubject(ticket))

	frames := []string{recordedCIResultFrame, recordedCloseoutProseFrame,
		recordedStopHookFrame, recordedDriverTurnEndFrame}
	for _, f := range frames {
		var fr struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal([]byte(f), &fr); err != nil {
			t.Fatalf("recorded frame is not a record: %v", err)
		}
		if fr.Method == "session/prompt" {
			t.Fatalf("the frame set carries an operator steer: %s", fr.Method)
		}
	}
	if !strings.Contains(recordedCIResultFrame, "CI RESULT: completed:success") {
		t.Fatal("the CI verdict frame is not the recorded in-turn verdict")
	}

	if err := shippedRunStart(t, eng, runID, ticket, frames...); err != nil {
		t.Fatalf("supervise: %v", err)
	}

	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Fatalf("state = %s, want completed — a shipped ticket with a CI verdict ends its run",
			st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly one", n)
	}
	var row struct {
		Result struct {
			Signal string `json:"signal"`
			Commit string `json:"commit"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payloadOfKind(t, eng, runID, journal.KindRunCompleted), &row); err != nil {
		t.Fatal(err)
	}
	if row.Result.Signal != "shipped" || row.Result.Commit != sha {
		t.Errorf("run_completed result = %+v, want signal shipped and commit %q",
			row.Result, sha)
	}

	// No operator steer: no steer intent in the journal, none in the control file.
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var eff journal.Effect
		if json.Unmarshal(ev.Payload, &eff) != nil {
			t.Fatalf("side_effect row %d is not the payload shape: %s", ev.Seq, ev.Payload)
		}
		if eff.Effect == EffectSteer {
			t.Errorf("steer intent seq %d landed — the close needed no operator steer", ev.Seq)
		}
	}
	if lines, err := readSteerLines(runID); err != nil || len(lines) != 0 {
		t.Errorf("steer control file: %d lines (err %v), want none", len(lines), err)
	}
	assertRunFilesGone(t, runID)
}

// AC1: the halt card keeps its win. A ledger whose terminal card is a halt
// fires the CDT-690 AC3 halt leg, not the shipped leg — with a master commit
// and an ended turn both standing, the run parks on workflow_halt and no
// run_completed row lands.
func TestSuperviseHaltTerminalCardBeatsTheShippedLeg(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-812-1797060000"
	ticket := "CDT-644" // startReq's ticket
	ledger := writeCards(t, ticket,
		shipCardLineFor(t, ticket, "merge"),
		cardLineTS(t, ticket, "halt", "7", 60, currentAttemptTS()))
	masterRepoWithCommits(t, foldSubject(ticket))

	r := startShippedLegRun(t, eng, runID,
		recordedCloseoutProseFrame, recordedDriverTurnEndFrame)
	r.waitsForRun(t, "the halt card to park the run", func() bool {
		return state(t, r.eng, r.runID).Name() == "halted:workflow_halt"
	})
	time.Sleep(parkWindow)
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 0 {
		t.Errorf("run_completed rows = %d, want none — a halt terminal card ships nothing", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want exactly one", n)
	}
	r.quietShutdown(t)
	if after := readCards(t, ticket); string(after) != string(ledger) {
		t.Errorf("the agent wrote to the %s decision-card ledger", ticket)
	}
}

// AC1: a master without a commit naming the ticket completes nothing. The ship
// card stands and the turn has ended; the fold is the missing leg, so the run
// keeps riding.
func TestSuperviseShippedLegWithNoMasterCommitKeepsTheRunRiding(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-812-1797060100"
	ticket := "CDT-644"
	ledger := writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	// master exists and carries ships — of other tickets only.
	masterRepoWithCommits(t, foldSubject("CDT-717"), foldSubject("CDT-741"))

	startShippedLegRun(t, eng, runID,
		recordedCloseoutProseFrame, recordedDriverTurnEndFrame).
		assertKeepsTheRunRiding(t, ticket, ledger)
}

// AC1 (the CDT-805 word-boundary lesson): a master commit that names CDT-7171
// is no evidence for CDT-717.
func TestSuperviseShippedLegWithALongerTicketIdOnMasterKeepsTheRunRiding(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-717-1797060200"
	ticket := "CDT-644"
	ledger := writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	masterRepoWithCommits(t, "fix: v2.9.20 — Widen the guard (CDT-7171). "+
		"The sibling ticket's fold is not this ticket's ship.")

	startShippedLegRun(t, eng, runID,
		recordedCloseoutProseFrame, recordedDriverTurnEndFrame).
		assertKeepsTheRunRiding(t, ticket, ledger)
}

// AC1: a session that never ends its turn completes nothing. The ship card
// stands and the fold is on master; with no turn-end frame the leg stays
// silent, fail-closed, and the run keeps riding.
func TestSuperviseShippedLegWithNoTurnEndFrameKeepsTheRunRiding(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-812-1797060300"
	ticket := "CDT-644"
	ledger := writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	masterRepoWithCommits(t, foldSubject(ticket))

	startShippedLegRun(t, eng, runID,
		recordedCIResultFrame, recordedCloseoutProseFrame, recordedStopHookFrame).
		assertKeepsTheRunRiding(t, ticket, ledger)
}

// AC1c: a hook frame on the same extension channel is no turn end. The stop
// hook rides _x.ai/session/update beside the turn-end frame; the hook alone
// completes nothing.
func TestShippedLegReadsNoTurnEndFromAHookFrame(t *testing.T) {
	cap := acpTurnEndCapture()
	if _, err := cap.Write([]byte(recordedStopHookFrame + "\n")); err != nil {
		t.Fatal(err)
	}
	if cap.TurnEnded() {
		t.Error("the stop hook frame read as an ended turn, want no turn end")
	}
	if _, err := cap.Write([]byte(recordedDriverTurnEndFrame + "\n")); err != nil {
		t.Fatal(err)
	}
	if !cap.TurnEnded() {
		t.Error("the recorded turn_completed frame read as no turn end")
	}
}

// AC4: the captured frames come from the live sessions' real shapes. Each
// session's own turn-end frame ends the turn of the suite's capture, and each
// fixture's sessionId and eventId name the session it was recorded from.
// CDT-717-r2's frame is the negative shape: its turn ends on an error
// (stop_reason "error", error_kind max_tokens_truncation) and the capture still
// reports the turn as ended — the frame shape is what the close leg reads.
func TestRecordedTurnEndFramesSpanTheFourLiveSessions(t *testing.T) {
	cases := []struct {
		name           string
		fixture        string
		session        string
		wantStopReason string
		wantErrorKind  string
	}{
		{"the CDT-810 driver session ends its turn",
			recordedDriverTurnEndFrame, cdt810LiveSession, "end_turn", ""},
		{"the CDT-717-r2 session ends its turn on a truncation error",
			recordedR717TurnEndFrame, cdt717r2LiveSession, "error", "max_tokens_truncation"},
		{"the CDT-741 session ends its turn",
			recordedR741TurnEndFrame, cdt741LiveSession, "end_turn", ""},
		{"the CDT-819 session ends its turn",
			recordedCdt819TurnEndFrame, cdt819LiveSession, "end_turn", ""},
	}
	spanned := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var frame struct {
				Method string `json:"method"`
				Params struct {
					Update struct {
						SessionUpdate string `json:"sessionUpdate"`
						StopReason    string `json:"stop_reason"`
						ErrorKind     string `json:"error_kind"`
					} `json:"update"`
				} `json:"params"`
			}
			if err := json.Unmarshal([]byte(tc.fixture), &frame); err != nil {
				t.Fatalf("the fixture is not a record: %v", err)
			}
			if frame.Method != "_x.ai/session/update" ||
				frame.Params.Update.SessionUpdate != "turn_completed" {
				t.Fatalf("the fixture is not the host's turn-end frame: %s / %s",
					frame.Method, frame.Params.Update.SessionUpdate)
			}
			if frame.Params.Update.StopReason != tc.wantStopReason {
				t.Errorf("stop_reason = %q, want %q",
					frame.Params.Update.StopReason, tc.wantStopReason)
			}
			if frame.Params.Update.ErrorKind != tc.wantErrorKind {
				t.Errorf("error_kind = %q, want %q",
					frame.Params.Update.ErrorKind, tc.wantErrorKind)
			}
			if err := recordedFixtureProvenance(tc.fixture, tc.session); err != nil {
				t.Error(err)
			}
			cap := acpTurnEndCapture()
			if _, err := cap.Write([]byte(tc.fixture + "\n")); err != nil {
				t.Fatal(err)
			}
			if !cap.TurnEnded() {
				t.Error("the capture read no ended turn from the recorded turn-end frame")
			}
			spanned[tc.session] = true
		})
	}
	for session, ticket := range liveSessions {
		if !spanned[session] {
			t.Errorf("no turn-end fixture rides the live session %s (%s)", session, ticket)
		}
	}
	// The whole recorded set rides those sessions — no fixture names a session
	// the host never produced.
	for name, fixture := range map[string]string{
		"recordedCIResultFrame":           recordedCIResultFrame,
		"recordedCloseoutProseFrame":      recordedCloseoutProseFrame,
		"recordedStopHookFrame":           recordedStopHookFrame,
		"recordedDriverTurnEndFrame":      recordedDriverTurnEndFrame,
		"recordedR717TurnEndFrame":        recordedR717TurnEndFrame,
		"recordedR741TurnEndFrame":        recordedR741TurnEndFrame,
		"recordedCdt819MessageChunkFrame": recordedCdt819MessageChunkFrame,
		"recordedCdt819StopHookFrame":     recordedCdt819StopHookFrame,
		"recordedCdt819TurnEndFrame":      recordedCdt819TurnEndFrame,
	} {
		session, _ := acpFrameIDs(fixture)
		if _, ok := liveSessions[session]; !ok {
			t.Errorf("%s names session %q, which is not one of the live sessions", name, session)
		}
	}
}

// AC4: a fixture the host never produced is refused. The ship card stands, the
// master fold stands, and the session streams a well-formed turn_completed frame
// whose sessionId and eventId name a session none of the four live sessions
// carries. The frame's shape is the close leg's own signal, so the refusal can
// only be the provenance guard: the capture reads no ended turn, the shipped leg
// stays silent, fail-closed, and the run keeps riding — the shape of the
// halt-card and no-master-commit guards.
func TestSuperviseShippedLegRefusesATurnEndFrameTheHostNeverProduced(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-812-1797060500"
	ticket := "CDT-644"
	ledger := writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	masterRepoWithCommits(t, foldSubject(ticket))

	invented := unproducedTurnEndFrame(t)
	if !acpTurnEndFrame(invented) {
		t.Fatal("the planted fixture names no ended turn — the guard must refuse an " +
			"invented provenance, not an invented frame shape")
	}
	if err := recordedFixtureProvenance(invented, cdt741LiveSession); err == nil {
		t.Fatal("the planted fixture passed the provenance check it must fail")
	}
	cap := acpTurnEndCapture()
	if _, err := cap.Write([]byte(invented + "\n")); err != nil {
		t.Fatal(err)
	}
	if cap.TurnEnded() {
		t.Error("the capture read an ended turn from a frame of an unproduced session")
	}

	startShippedLegRun(t, eng, runID, recordedCloseoutProseFrame, invented).
		assertKeepsTheRunRiding(t, ticket, ledger)
}

// AC2 (SPEC-044 CDT-823): the CDT-819 shape closes. The first run chiefd 0.9.22
// launched carried every signal the shipped close leg reads and stayed running
// until the operator's stop. The shape the CDT-812 proofs never drove: a gate
// halt card parks the run, the operator's correction answers it through the
// steer door (which journals run_resumed first and moves the attempt boundary),
// steers land after the resume, and the terminal card is the ship-choice merge
// — over the ACP wire frames of that run's session and the fold that names its
// ticket. The leg names no reason when it refuses, so the failure path names the
// guard that refused.
func TestSuperviseTheShippedLegClosesTheCDT819Shape(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-819"
	const ticket = "CDT-819"
	ts := currentAttemptTS()
	// The recorded ledger up to the park: scope-confirm proceed, plan-approve
	// approve, then the plan-approve BC1 halt card that parked the run.
	writeCards(t, ticket,
		cardGateLineBC(t, ticket, "scope-confirm", "proceed", "null", ts),
		cardGateLineBC(t, ticket, "plan-approve", "approve", "null", ts),
		cardGateLineBC(t, ticket, "plan-approve", "halt", "1", ts))
	// master carries the fold that names the ticket (CDT-819 landed as v2.9.32).
	sha := masterRepoWithCommits(t, foldSubject(ticket))

	t.Setenv("DEVTEAM_STALL_LIMIT", neverParksStallLimit)
	a := &Agent{Runner: Native{Stdout: acpTurnEndCapture(), Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := startReq(runID, frameScript(recordedCdt819SessionNewAnswer,
		recordedCdt819MessageChunkFrame, recordedCdt819PromptAnswer))
	req.Ticket = ticket
	done := make(chan error, 1)
	go func() { done <- a.Supervise(ctx, eng, req) }()
	r := &cardLegRun{eng: eng, runID: runID, cancel: cancel, done: done}
	waitRunner(t, eng, runID)

	// 1. The gate halt card parks the run.
	r.waitParked(t)
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one", n)
	}

	// 2. The operator's correction answers it through the steer door: the
	// resume row lands first and the steer rides the resumed attempt.
	if err := a.Steer(ctx, eng, runID,
		"driver render review: rerun the slow lane, then halt for review"); err != nil {
		t.Fatalf("the correction's steer: %v", err)
	}
	if n := resumedRows(t, eng, runID); n != 1 {
		t.Fatalf("run_resumed rows = %d, want the correction's one", n)
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Fatalf("state after the correction = %s, want running", got)
	}

	// 3. Steers on the resumed attempt.
	if err := a.Steer(ctx, eng, runID,
		"ship: patch bump, close CDT-819 Done on master"); err != nil {
		t.Fatalf("the ship steer: %v", err)
	}

	// 4. The ship-choice cards, the merge card terminal (the recorded rework,
	// approve, and merge of 06:51:49Z, 07:16:43Z, and 08:23:34Z).
	before := readCards(t, ticket)
	writeCards(t, ticket, string(before)+
		cardGateLineBC(t, ticket, "ship-choice", "rework", "null", ts)+
		cardGateLineBC(t, ticket, "ship-choice", "approve", "null", ts)+
		cardGateLineBC(t, ticket, "ship-choice", "merge", "null", ts))

	// 5. The shipped leg closes the run on the poll tick, with no operator stop.
	deadline := time.Now().Add(5 * time.Second)
	for state(t, eng, runID).Name() != "completed" {
		if time.Now().After(deadline) {
			st := state(t, eng, runID)
			card, cardOK := terminalShipCard(ticket, st.AttemptTS, CardLink{})
			_, _, commitOK := masterCommitForTicket(ticket)
			_, bannerOK := CompletionBanner(a.capturedTail(runID), ticket)
			t.Fatalf("state = %s with the ship card, the master fold, and the recorded "+
				"turn-end frame all standing (attempt boundary %q): the shipped close leg "+
				"refused — terminal ship card ok=%v %+v, master commit ok=%v, capture "+
				"turn-end ok=%v, banner ok=%v, run_halted rows=%d",
				st.Name(), st.AttemptTS, cardOK, card, commitOK,
				a.capturedTurnEnd(runID), bannerOK,
				rowsByKind(t, eng, runID, journal.KindRunHalted))
		}
		time.Sleep(25 * time.Millisecond)
	}

	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly one", n)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one — no operator stop closed it", n)
	}
	var row struct {
		Result struct {
			Signal  string `json:"signal"`
			Matched string `json:"matched"`
			Commit  string `json:"commit"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payloadOfKind(t, eng, runID, journal.KindRunCompleted), &row); err != nil {
		t.Fatal(err)
	}
	if row.Result.Signal != "shipped" || row.Result.Commit != sha {
		t.Errorf("run_completed result = %+v, want signal shipped and commit %q",
			row.Result, sha)
	}
	if !strings.Contains(row.Result.Matched, "gate=ship-choice") ||
		!strings.Contains(row.Result.Matched, "decision=merge") {
		t.Errorf("run_completed matched = %q, want the ship-choice merge card it matched",
			row.Result.Matched)
	}
	assertRunFilesGone(t, runID)
}

// AC3 (SPEC-044 CDT-826): the CDT-816 shape closes nothing, and the released
// commit beside a current turn end closes within one tick. The live failure:
// chiefd 0.9.25 journaled run_completed signal shipped on the release fold's
// LOCAL master commit, after the ship-choice merge card and on an ended-turn
// reading that had latched on an earlier turn of the same session — local master
// ahead of origin/master by one, no tag, no push, no CI run, Linear open. The
// leg's own reading names each refusal, and the negative guard (a turn end that
// predates the release commit) rides the same proof.
func TestSuperviseShippedLegWaitsForThePushAndTheCurrentTurnEnd(t *testing.T) {
	eng := newEngine(t)
	const runID = "orchestrate-CDT-816-1797100308"
	const ticket = "CDT-816"
	attempt := time.Now().UTC().Truncate(time.Second)
	cardTS := journal.FormatTS(attempt.Add(time.Hour))

	// origin/master carries the previous release only; the fold that names this
	// ticket landed on LOCAL master and the push has not moved the ref
	// (SPEC-044 CDT-826 AC1).
	masterRepoWithCommits(t, foldSubject("CDT-741"))
	fold := commitOnLocalMaster(t, foldSubject(ticket))

	t.Setenv("DEVTEAM_STALL_LIMIT", neverParksStallLimit)
	cap := acpTurnEndCapture()
	// The ended turn the capture latched on an earlier turn of this session: it
	// predates the ship card and the release commit (CDT-826 AC2).
	cap.stampTurnEndAt(attempt.Add(-time.Hour))
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	// The tick counter rides the supervisor from its first tick; installing it
	// after the run starts races the poll loop's read of the seam. The fresh
	// ended turn lands INSIDE the seam: the seam fires at the end of a tick's
	// evaluation, on the poll goroutine, so the frame lands between two
	// evaluations and the count's base is taken in the same critical section as
	// the write. A write from the test goroutine leaves a preemption window
	// where a tick is evaluated before the write and its seam call is counted
	// after the base reading — the 2-tick reading this proof refused
	// (SPEC-044 CDT-826 AC3, SPEC-060 CDT-866 AC3).
	var tickMu sync.Mutex
	tickCount := 0
	baseTicks := 0
	armTurnEnd := false
	var writeErr error
	a.PollTick = func() {
		tickMu.Lock()
		tickCount++
		if armTurnEnd {
			// The base is this tick, the last one that cannot see the frame:
			// the count rises once more on the tick that closes.
			armTurnEnd = false
			baseTicks = tickCount
			cap.stampTurnEndAt(attempt.Add(2 * time.Hour))
			writeErr = appendCaptureFrames(cap, recordedDriverTurnEndFrame)
		}
		tickMu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	req := startReq(runID, "sleep 30")
	req.Ticket = ticket
	go func() { done <- a.Supervise(ctx, eng, req) }()
	waitRunner(t, eng, runID)

	writeCaptureFrames(t, cap, recordedCloseoutProseFrame, recordedDriverTurnEndFrame)
	writeCards(t, ticket, shipCardLineAt(t, ticket, "merge", cardTS))

	// 1. The CDT-816 tick: the ship card stands, the session has ended a turn,
	// and master carries the fold — the leg reads no released commit, and the
	// turn end predates the card. Nothing closes.
	time.Sleep(parkWindow)
	if stop, _, ok := a.legStopOf(runID); !ok || stop != legStopCommit {
		t.Errorf("shipped-leg stop = %q ok=%v, want %q — the leg names the local-only "+
			"fold as the missing signal (CDT-823 AC3)", stop, ok, legStopCommit)
	}
	assertKeepsRunning(t, eng, runID)

	// 2. The push moves origin/master, so the commit signal stands. The run keeps
	// riding: its ended turn predates the release commit, and a turn end from an
	// earlier turn is not the release's turn end (CDT-826 AC2, AC3's guard).
	pushMasterToOrigin(t)
	time.Sleep(parkWindow)
	if stop, _, ok := a.legStopOf(runID); !ok || stop != legStopTurn {
		t.Errorf("shipped-leg stop = %q ok=%v, want %q — after the push the stale turn "+
			"end is the signal that refuses", stop, ok, legStopTurn)
	}
	assertKeepsRunning(t, eng, runID)

	// 3. The turn that did the release ends, after the card and the commit, on
	// the tick the seam arms. The frame write and the count's base are one
	// critical section inside the seam, on the poll goroutine, so the write
	// lands between two evaluations and the tick that observes it is the next
	// one: no clock read, no tick evaluated before the write counted, and no
	// window for a tick to straddle the write (SPEC-044 CDT-826 AC3,
	// SPEC-060 CDT-866 AC3).
	tickMu.Lock()
	armTurnEnd = true
	tickMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for state(t, eng, runID).Name() != "completed" {
		if time.Now().After(deadline) {
			st := state(t, eng, runID)
			_, _, commitOK := masterCommitForTicket(ticket)
			t.Fatalf("state = %s with the merge card at %s, the released fold %s, and an "+
				"ended turn stamped after both: the shipped close leg refused (attempt "+
				"boundary %q, released commit ok=%v, leg stop %q)",
				st.Name(), cardTS, fold[:8], st.AttemptTS, commitOK, stopOf(a, runID))
		}
		time.Sleep(25 * time.Millisecond)
	}

	// The seam call follows the tick's evaluation — completeRun lands inside
	// workflowEnd and the seam call comes after it — so the completed row can
	// land before the closing tick is counted. Wait for that tick's seam call:
	// the count rising above the base the seam took at the write.
	deadline = time.Now().Add(2 * time.Second)
	for {
		tickMu.Lock()
		now, base := tickCount, baseTicks
		tickMu.Unlock()
		if now > base {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the poll seam never ran the tick that closed the run")
		}
		time.Sleep(time.Millisecond)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 1 {
		t.Errorf("run_completed rows = %d, want exactly one", n)
	}
	tickMu.Lock()
	ticksAfter := tickCount - baseTicks
	frameErr := writeErr
	tickMu.Unlock()
	if frameErr != nil {
		t.Fatalf("the seam's ended-turn frame never landed: %v", frameErr)
	}
	// The run output exhibits the bound itself: the log line prints the tick
	// count the close consumed, so the passing run names the number and the
	// assertion behind it (SPEC-044 CDT-826 AC3's one-poll-tick bound).
	t.Logf("the shipped close consumed %d poll tick(s) after the ended turn stood",
		ticksAfter)
	if ticksAfter != 1 {
		t.Errorf("poll ticks between the seam's ended-turn write and the close = %d, want "+
			"exactly one — the close rides the poll loop's next evaluation "+
			"(SPEC-044 CDT-826 AC3, SPEC-060 CDT-866 AC3)", ticksAfter)
	}
	var row struct {
		Result struct {
			Signal  string `json:"signal"`
			Matched string `json:"matched"`
			Commit  string `json:"commit"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payloadOfKind(t, eng, runID, journal.KindRunCompleted), &row); err != nil {
		t.Fatal(err)
	}
	if row.Result.Signal != "shipped" || row.Result.Commit != fold {
		t.Errorf("run_completed result = %+v, want signal shipped and the released "+
			"commit %q", row.Result, fold)
	}
	if !strings.Contains(row.Result.Matched, "gate=ship-choice") ||
		!strings.Contains(row.Result.Matched, "decision=merge") {
		t.Errorf("run_completed matched = %q, want the ship-choice merge card",
			row.Result.Matched)
	}
	assertRunFilesGone(t, runID)
}

// stopOf is the leg stop for a failure message.
func stopOf(a *Agent, runID string) string {
	stop, _, _ := a.legStopOf(runID)
	return stop
}

// assertKeepsRunning proves the shipped leg completed nothing on this stretch:
// the run stands running with no terminal row.
func assertKeepsRunning(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	st := state(t, eng, runID)
	if st.Name() != "running" {
		t.Fatalf("state = %s, want running — the shipped close leg closed a run it must "+
			"leave riding (SPEC-044 CDT-826 AC3)", st.Name())
	}
	for kind, want := range map[journal.Kind]int{
		journal.KindRunCompleted: 0,
		journal.KindRunHalted:    0,
		journal.KindRunResumed:   0,
		journal.KindRunFailed:    0,
	} {
		if n := rowsByKind(t, eng, runID, kind); n != want {
			t.Errorf("%s rows = %d, want %d", kind, n, want)
		}
	}
}

// AC2 (SPEC-044 CDT-826): the ended-turn stamp orders the close. It must stand
// at or after the ship card and the released commit, a tie counts as after (the
// CDT-814 lesson), and any unparseable stamp fails closed.
func TestTurnEndClosesReleaseStampRule(t *testing.T) {
	const card = "2026-12-13T18:07:04Z"
	const commit = "2026-12-13T18:18:28Z"
	cases := []struct {
		name   string
		turn   string
		card   string
		commit string
		want   bool
	}{
		{"the turn end after both closes", "2026-12-13T18:18:29Z", card, commit, true},
		{"a tie with the card counts as after", card, card, "2026-12-13T18:07:00Z", true},
		{"a tie with the card that predates the commit closes nothing", card, card,
			commit, false},
		{"a tie with the commit counts as after", commit, card, commit, true},
		{"the turn end predates the card", "2026-12-13T18:07:03Z", card, commit, false},
		{"the turn end predates the commit", "2026-12-13T18:18:27Z", card, commit, false},
		{"a commit date in another zone is ordered in time", "2026-12-13T18:18:29Z",
			card, "2026-12-13T13:18:28-05:00", true},
		{"a commit in another zone that ties the card stands", commit, card,
			"2026-12-13T13:07:04-05:00", true},
		{"no turn-end stamp", "", card, commit, false},
		{"an unparseable turn-end stamp", "yesterday", card, commit, false},
		{"an unparseable card stamp", commit, "not-a-stamp", commit, false},
		{"an unparseable commit date", commit, card, "18:18", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := turnEndClosesRelease(tc.turn, tc.card, tc.commit); got != tc.want {
				t.Errorf("turnEndClosesRelease(%q, %q, %q) = %v, want %v",
					tc.turn, tc.card, tc.commit, got, tc.want)
			}
		})
	}
}

// AC3 (SPEC-044 CDT-823): a poll tick whose shipped-close signals do not all
// stand names the missing signal, keyed to change. The leg stops at the first
// signal that does not stand, in its reading order — ship card, ended turn,
// master commit — and the reading moves only when that stop moves: parkWindow is
// ten of the loop's 100 ms ticks, and a signal that stays missing across them
// costs one note. The reading rides the status verb, so it depends on no record
// store: the events CHECK of the store this install created refuses run_progress
// and every write there dies silently (CDT-824), and a missing-signal reading
// whose write is refused names nothing.
func TestShippedLegNamesTheMissingSignalOncePerChange(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-812"
	const ticket = "CDT-644" // startReq's ticket
	// A terminal card that is no ship, and the master fold that does stand: the
	// leg's first stop is the card.
	writeCards(t, ticket, cardGateLineTS(t, ticket, "plan-approve", "proceed",
		currentAttemptTS()))
	masterRepoWithCommits(t, foldSubject(ticket))

	t.Setenv("DEVTEAM_STALL_LIMIT", neverParksStallLimit)
	a := &Agent{Runner: Native{Stdout: acpTurnEndCapture(), Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID, frameScript(recordedCIResultFrame,
			recordedCloseoutProseFrame, recordedStopHookFrame)))
	}()
	r := &cardLegRun{eng: eng, runID: runID, cancel: cancel, done: done}
	waitRunner(t, eng, runID)

	assertLegStop := func(what string, changes int) {
		t.Helper()
		time.Sleep(parkWindow)
		stop, n, ok := a.legStopOf(runID)
		if !ok {
			t.Fatal("the supervision carries no shipped-leg reading — a run that will " +
				"not close has nothing to say about why (CDT-823 AC3)")
		}
		if stop != what {
			t.Errorf("shipped-leg stop = %q, want %q — the leg names the signal that "+
				"refused it", stop, what)
		}
		if n != changes {
			t.Errorf("shipped-leg stop changes = %d, want %d — over %d poll ticks a "+
				"signal that stays missing is noted once, never once per tick",
				n, changes, parkWindow/pollInterval)
		}
		rep, err := a.Status(ctx, eng, runID)
		if err != nil {
			t.Fatal(err)
		}
		if rep.ShippedLegStop != what {
			t.Errorf("status shipped_leg_stop = %q, want %q — the board reads the "+
				"missing signal from the run's own status verb", rep.ShippedLegStop, what)
		}
	}
	assertLegStop(legStopShipCard, 1)

	// The ship card lands. The session streamed a stop hook and no turn-end
	// frame, so the reading moves once more and stays there.
	writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	assertLegStop(legStopTurn, 2)
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 0 {
		t.Errorf("run_completed rows = %d, want none — naming the missing signal "+
			"closes nothing", n)
	}
	r.quietShutdown(t)
}

// AC1a: the ship card reading is the CDT-690 AC3 terminal reading narrowed to
// the ship vocabulary, run-scoped by the attempt boundary.
func TestTerminalShipCardReading(t *testing.T) {
	const ticket = "CDT-812"
	const boundary = "2026-11-28T08:00:00Z" // cardLine's stamp is an hour after it
	const inAttempt = "2026-11-28T09:00:00Z"
	const priorAttempt = "2026-11-28T07:00:00Z"
	cases := []struct {
		name  string
		cards []string
		want  bool
	}{
		{"the ship card's proceed verdict", []string{cardGateLineTS(t, ticket,
			"ship-choice", "proceed", inAttempt)}, true},
		{"the ship card's merge verdict", []string{cardGateLineTS(t, ticket,
			"ship-choice", "merge", inAttempt)}, true},
		{"the ship card stamped at the boundary", []string{cardGateLineTS(t, ticket,
			"ship-choice", "merge", boundary)}, true},
		{"a halt card is no ship", []string{cardLine(t, ticket, "halt", "6", 70)}, false},
		{"a halt card after the ship card is no ship", []string{
			cardGateLineTS(t, ticket, "ship-choice", "merge", priorAttempt),
			cardLine(t, ticket, "halt", "6", 70)}, false},
		{"a ship card after a halt card is the ship", []string{
			cardLineTS(t, ticket, "halt", "6", 70, priorAttempt),
			cardGateLineTS(t, ticket, "ship-choice", "proceed", inAttempt)}, true},
		{"an earlier gate's proceed card is no ship", []string{cardGateLineTS(t, ticket,
			"plan-approve", "proceed", inAttempt)}, false},
		{"a ship card at a non-ship verdict is no ship", []string{cardGateLineTS(t, ticket,
			"ship-choice", "reroute-epic", inAttempt)}, false},
		{"a ship card the previous attempt wrote", []string{cardGateLineTS(t, ticket,
			"ship-choice", "merge", priorAttempt)}, false},
		{"no card at all", nil, false},
		{"an empty ledger", []string{"\n"}, false},
		{"a corrupt last line is skipped, the ship stands", []string{
			cardGateLineTS(t, ticket, "ship-choice", "merge", inAttempt),
			`{"decision":"merge","gate":` + "\n"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DEVTEAM_MROOT", t.TempDir())
			if tc.cards != nil {
				writeCards(t, ticket, tc.cards...)
			}
			_, got := terminalShipCard(ticket, boundary, CardLink{})
			if got != tc.want {
				t.Errorf("terminalShipCard = %v, want %v", got, tc.want)
			}
		})
	}
}

// AC1a: the ship card is read from the ledger set, so a nested child's ship
// card counts (SPEC-044 CDT-731's set), and a ticket outside the safe shape
// reads no card.
func TestTerminalShipCardReadsTheLedgerSetAndGuardsTheTicket(t *testing.T) {
	ticket := "CDT-716"
	t.Setenv("DEVTEAM_MROOT", t.TempDir())
	writeChildCards(t, ticket, "c1", shipCardLineFor(t, ticket+"-c1", "merge"))
	if _, ok := terminalShipCard(ticket, priorAttemptTS(), CardLink{}); !ok {
		t.Error("the child ledger's ship card read as no ship, want the set read")
	}
	for _, bad := range []string{"", "CDT-716/../x", "CDT 716"} {
		if _, ok := terminalShipCard(bad, priorAttemptTS(), CardLink{}); ok {
			t.Errorf("terminalShipCard(%q) read a ship, want the ticketRE guard", bad)
		}
	}
}

// AC1b (CDT-826 AC1): the released-commit reading is word-bounded and fails
// closed.
func TestMasterCommitForTicket(t *testing.T) {
	cases := []struct {
		name     string
		ticket   string
		subjects []string
		want     bool
	}{
		{"the fold subject names the ticket", "CDT-810",
			[]string{foldSubject("CDT-717"), foldSubject("CDT-810")}, true},
		{"the bare id in parentheses", "CDT-810",
			[]string{"feat: v2.9.24 — Ship the leg (CDT-810)."}, true},
		{"a longer id is no match", "CDT-810",
			[]string{"feat: v2.9.24 — Ship the leg (CDT-8101)."}, false},
		{"a glued id is no match", "CDT-810",
			[]string{"feat: v2.9.24 — Ship XCDT-810 today."}, false},
		{"a subject with no id", "CDT-810",
			[]string{"feat: v2.9.24 — Ship the leg."}, false},
		{"an id glued to a path segment is no match", "CDT-810",
			[]string{"chore: touch .claude/autopilot/CDT-810x.jsonl"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DEVTEAM_MROOT", dir)
			masterRepoWithCommits(t, tc.subjects...)
			_, _, got := masterCommitForTicket(tc.ticket)
			if got != tc.want {
				t.Errorf("masterCommitForTicket(%q) = %v, want %v", tc.ticket, got, tc.want)
			}
		})
	}
	t.Run("no repository fails closed", func(t *testing.T) {
		t.Setenv("DEVTEAM_MROOT", t.TempDir())
		if sha, _, ok := masterCommitForTicket("CDT-810"); ok {
			t.Errorf("masterCommitForTicket = %q ok, want no commit with no repo", sha)
		}
	})
	t.Run("an empty master fails closed", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DEVTEAM_MROOT", dir)
		gitIn(t, dir, "init", "-q", "-b", "master")
		if _, _, ok := masterCommitForTicket("CDT-810"); ok {
			t.Error("masterCommitForTicket read a commit on an empty master")
		}
	})
	t.Run("no origin/master fails closed", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DEVTEAM_MROOT", dir)
		gitIn(t, dir, "init", "-q", "-b", "master")
		commitOnLocalMaster(t, foldSubject("CDT-810"))
		if _, _, ok := masterCommitForTicket("CDT-810"); ok {
			t.Error("masterCommitForTicket read a commit with no origin/master — a " +
				"repository with no remote is the fail-closed shape (CDT-826 AC1)")
		}
	})
	t.Run("a commit on local master only reads no commit", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DEVTEAM_MROOT", dir)
		masterRepoWithCommits(t, foldSubject("CDT-717"))
		// The CDT-816 shape: the fold landed on local master and the push has
		// not moved origin/master, so nothing has been released.
		commitOnLocalMaster(t, foldSubject("CDT-810"))
		if sha, _, ok := masterCommitForTicket("CDT-810"); ok {
			t.Errorf("masterCommitForTicket = %q, want no commit: local master ahead "+
				"of origin/master is an unpushed fold, not a ship (CDT-826 AC1)", sha)
		}
		pushMasterToOrigin(t)
		sha, _, ok := masterCommitForTicket("CDT-810")
		if !ok {
			t.Fatal("the same commit read no commit after the push moved origin/master")
		}
		if want := gitIn(t, dir, "rev-parse", "HEAD"); sha != want {
			t.Errorf("masterCommitForTicket = %q, want the released commit %q", sha, want)
		}
	})
	t.Run("a ticket outside the safe shape reads no commit", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DEVTEAM_MROOT", dir)
		masterRepoWithCommits(t, foldSubject("CDT-810"))
		for _, bad := range []string{"", "CDT-810 --output", "CDT.810"} {
			if _, _, ok := masterCommitForTicket(bad); ok {
				t.Errorf("masterCommitForTicket(%q) read a commit, want the ticketRE guard", bad)
			}
		}
	})
	t.Run("the newest matching commit is the match", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DEVTEAM_MROOT", dir)
		older := masterRepoWithCommits(t, foldSubject("CDT-810"))
		want := commitOnMaster(t, "test: CDT-810 follow-up")
		sha, _, ok := masterCommitForTicket("CDT-810")
		if !ok || sha != want {
			t.Errorf("masterCommitForTicket = %q ok=%v, want the newest match %q "+
				"(the older match %q is the older fold)", sha, ok, want, older)
		}
	})
	t.Run("the match carries the committer date", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("DEVTEAM_MROOT", dir)
		masterRepoWithCommits(t, foldSubject("CDT-810"))
		_, date, ok := masterCommitForTicket("CDT-810")
		if !ok {
			t.Fatal("masterCommitForTicket read no commit")
		}
		// The leg orders the close on this stamp, so it parses as the RFC3339
		// date git's %cI writes (SPEC-044 CDT-826 AC1/AC2).
		if _, err := time.Parse(time.RFC3339, date); err != nil {
			t.Errorf("committer date = %q, want the RFC3339 shape git's %%cI writes: %v",
				date, err)
		}
	})
}

// AC1: the shipped leg runs behind the banner leg in reading order — a session
// that printed the banner AND shipped journals the banner's signal, the leg
// that stays first after the halt leg.
func TestSuperviseBannerLegStaysFirstBeforeTheShippedLeg(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-810-1797060400"
	ticket := "CDT-810"
	writeCards(t, ticket, shipCardLineFor(t, ticket, "merge"))
	masterRepoWithCommits(t, foldSubject(ticket))

	a := &Agent{Runner: Native{Stdout: acpTurnEndCapture(), Stderr: io.Discard}}
	req := startReq(runID, frameScript(
		grokACPFrame(bannerFor(ticket)+"\n"),
		recordedCloseoutProseFrame, recordedDriverTurnEndFrame))
	req.Ticket = ticket
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	var row struct {
		Result struct {
			Signal string `json:"signal"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payloadOfKind(t, eng, runID, journal.KindRunCompleted), &row); err != nil {
		t.Fatal(err)
	}
	if row.Result.Signal != "banner" {
		t.Errorf("run_completed result.signal = %q, want banner — the banner leg "+
			"is read first, and the shipped leg adds one signal to the set", row.Result.Signal)
	}
	assertRunFilesGone(t, runID)
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-830 — the stall reading's stamp window, and the close's fence
// ---------------------------------------------------------------------------

// SPEC-044 CDT-830 AC1: the watchdog cannot manufacture a stall from the
// heartbeat stamp's own truncation. CI run 49298098525 halted a run this loop
// was actively beating: at this fixture's 1 s limit the beat fires every 500 ms,
// a beat written in the tail of second X is stamped X (journal tsLayout carries
// no fractional field), and the watchdog's reading inside second X+1 measures
// more than 1 s of quiet on a run beaten 0.6 s ago. The reading is bounded by the
// stamp's arrival window, so the run stays running and spends no retry budget.
func TestStallReadingNeverManufacturesAStallFromTheStampWindow(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-830"
	ctx := context.Background()
	a := nativeAgent()
	owner := a.owner()

	clk := time.Date(2026, 12, 14, 9, 30, 0, 900_000_000, time.UTC)
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit } // the fixture's 1 s limit
	m.Now = func() time.Time { return clk }
	token, err := m.Claim(ctx, owner, "CDT-830", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}

	// The beat leg: the row the loop writes at 9:30:00.9, stamped "9:30:00".
	if err := m.Heartbeat(ctx, owner, token); err != nil {
		t.Fatal(err)
	}
	if want := "2026-12-14T09:30:00Z"; state(t, eng, runID).HeartbeatTS != want {
		t.Fatalf("heartbeat stamp = %s, want the truncated %s", state(t, eng, runID).HeartbeatTS, want)
	}

	// The watchdog leg, 600 ms later: 0.6 s of true elapsed quiet under a 1 s
	// limit, 1.5 s on the truncated stamp.
	clk = clk.Add(600 * time.Millisecond)
	halted, err := m.Watchdog(ctx, owner, token)
	if err != nil || halted {
		t.Fatalf("watchdog on a run beaten inside the limit: halted=%v err=%v, want false, nil — "+
			"the reading halted a live run", halted, err)
	}
	st := state(t, eng, runID)
	if st.Name() != "running" {
		t.Fatalf("state = %s, want running", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 0 {
		t.Fatalf("run_halted rows = %d, want none — the cancelled stall spends no budget", n)
	}

	// Past the window the run is stalled for real: the bound is the stamp
	// precision, so detection lands within one window of the limit.
	clk = clk.Add(2 * time.Second)
	if halted, err := m.Watchdog(ctx, owner, token); err != nil || !halted {
		t.Fatalf("watchdog past the window: halted=%v err=%v, want true, nil", halted, err)
	}
	if got := state(t, eng, runID).Name(); got != "halted:stalled" {
		t.Fatalf("state past the window = %s, want halted:stalled", got)
	}
}

// SPEC-044 CDT-830 AC1: the steer-lost reading is the same vocabulary. A run
// beaten 0.6 s ago under a 1 s limit is not a run whose delivery cannot be
// guaranteed, so the steer is accepted; a run quiet past the limit's window
// still answers ErrSteerLost.
func TestSteerReadingInsideTheStampWindowIsNotLost(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-830"
	ctx := context.Background()

	clk := time.Date(2026, 12, 14, 9, 30, 0, 900_000_000, time.UTC)
	now := func() time.Time { return clk }
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	m.Now = now
	token, err := m.Claim(ctx, deadOwner, "CDT-830", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, deadOwner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := m.Heartbeat(ctx, deadOwner, token); err != nil {
		t.Fatal(err)
	}
	if err := writePIDFile(runID, 999999, 999999); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	a.Now = now
	clk = clk.Add(600 * time.Millisecond) // 1.5 s on the stamp, 0.6 s of true quiet
	if err := a.Steer(ctx, eng, runID, "inside the window"); err != nil {
		t.Fatalf("steer inside the window: %v, want it accepted — the run is live", err)
	}

	clk = clk.Add(2 * time.Second) // past the limit's window: no delivery guarantee
	if err := a.Steer(ctx, eng, runID, "past the window"); !errors.Is(err, ErrSteerLost) {
		t.Fatalf("steer past the window: err = %v, want ErrSteerLost", err)
	}
}

// haltOnReleaseAdmitter is the CDT-830 interleaving barrier. The completion close
// releases the slot between its guard read and m.Complete (agent.runnerExit), so
// a Release that lands the stop verb's halt row puts that halt inside the close's
// own transaction — the window CI run 49298098525 opened.
type haltOnReleaseAdmitter struct {
	stubAdmitter
	m      *run.Machine
	owner  string
	token  int64
	landed bool
}

func (h *haltOnReleaseAdmitter) Release(ctx context.Context, _ string, _ int64, _ queue.Request) error {
	if h.landed {
		return nil
	}
	h.landed = true
	return h.m.Halt(ctx, h.owner, h.token, run.ReasonOperatorHalt, "stopped by the operator (pid 1234)")
}

// SPEC-044 CDT-830 AC2: the supervisor's completion close never races the operator
// stop. The stop verb's halt row lands inside the close's fence: the close folds
// the stop-owns-the-close doctrine there — the exit is nil, the run files go, and
// no run_completed row is journaled over the halt.
func TestRunnerExitCloseFoldsOnAHaltThatLandsAfterTheGuardRead(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-830"
	ctx := context.Background()
	a := nativeAgent()
	owner := a.owner()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, owner, "CDT-830", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	// The stop verb's trail in Agent.Stop's own order: intent, signal, outcome.
	// The pair is closed, so pendingEffect(EffectStop) is false on the guard read
	// — the state the guard reads is running. The halt row is the barrier's.
	seq, _, err := m.Intent(ctx, owner, token, "agent:stop:"+runID+"#1", EffectStop,
		map[string]any{"grace_s": 1, "pid": 1234})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, EffectStop,
		map[string]any{"stopped": true}); err != nil {
		t.Fatal(err)
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Fatalf("state before the close = %s, want running", got)
	}
	if err := writePIDFile(runID, 1234, os.Getpid()); err != nil {
		t.Fatal(err)
	}

	// The clean exit of the SIGTERM'd runner: the completion close.
	proc, err := nativeAgent().Runner.Start(Spec{Command: "sh", Args: []string{"-c", "exit 0"}})
	if err != nil {
		t.Fatal(err)
	}
	exitErr := proc.Wait()

	barrier := &haltOnReleaseAdmitter{m: m, owner: owner, token: token}
	ad := &admission{adm: barrier, token: token}
	if err := a.runnerExit(ctx, m, token, runID, proc, exitErr, &handshake{}, ad); err != nil {
		t.Fatalf("runnerExit: %v, want nil — the halt the stop verb owns wins the close", err)
	}
	if !barrier.landed {
		t.Fatal("the barrier never fired: the halt row did not land inside the close's window")
	}
	if got := state(t, eng, runID).Name(); got != "halted:operator_halt" {
		t.Errorf("state = %s, want halted:operator_halt — the halt the operator named stands", got)
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunCompleted); n != 0 {
		t.Errorf("run_completed rows = %d, want none — a completion cannot stand on a halt", n)
	}
	if _, err := os.Stat(pidPath(runID)); !os.IsNotExist(err) {
		t.Errorf("pidfile stat err = %v, want not exist — the close takes the run files", err)
	}
}

// --- CDT-828: the correction queue injects at a boundary ------------------

// steerPair reads one run's nth steer pair off the replayed state, failing the
// test when the journal carries none.
func steerPair(t *testing.T, eng *journal.Engine, runID string, n int) journal.RecordedEffect {
	t.Helper()
	e, ok := state(t, eng, runID).EffectByKey(fmt.Sprintf("agent:steer:%s#%d", runID, n))
	if !ok {
		t.Fatalf("run %s carries no agent.steer pair #%d", runID, n)
	}
	return e
}

// queuedWindow is the proof window for "queued, not written": it spans several
// supervision ticks (pollInterval is 100 ms), so a loop that writes on the tick
// is caught inside it.
const queuedWindow = 700 * time.Millisecond

// assertSteerQueued asserts the pair is still open and the child's stdin has
// taken nothing for the window: the correction is queued on its journal row —
// never dropped, and never written on a boundary the session has not reached
// (SPEC-044 ### CDT-828 AC1).
func assertSteerQueued(t *testing.T, eng *journal.Engine, runID, childIn string) {
	t.Helper()
	for deadline := time.Now().Add(queuedWindow); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if e := steerPair(t, eng, runID, 1); !e.Pending() {
			t.Fatalf("the pair closed on %s with outcome %s — a stdin write is no witness "+
				"that the session took the frame (SPEC-044 ### CDT-828 AC2)", e.OutcomeTS, e.Outcome)
		}
		if _, err := os.Stat(childIn); err == nil {
			t.Fatalf("the frame reached the child's stdin with no boundary after the queue row " +
				"(SPEC-044 ### CDT-828 AC1)")
		}
	}
}

// steerOutcome is one closed pair's outcome payload.
type steerOutcome struct {
	Delivered *bool  `json:"delivered"`
	Injected  bool   `json:"injected"`
	At        string `json:"at"`
	Boundary  string `json:"boundary"`
	RequestID int    `json:"request_id"`
	Error     string `json:"error"`
}

// decodeSteerOutcome decodes one pair's outcome payload.
func decodeSteerOutcome(t *testing.T, e journal.RecordedEffect) steerOutcome {
	t.Helper()
	var out steerOutcome
	if err := json.Unmarshal(e.Outcome, &out); err != nil {
		t.Fatalf("steer outcome %s: %v", e.Outcome, err)
	}
	return out
}

// waitForSteerInjected waits for one pair to close as injected and checks the
// payload: delivered on the host's answer, the landing stamp, and the request
// id of the frame the answer answered (SPEC-044 ### CDT-828 AC2).
func waitForSteerInjected(t *testing.T, eng *journal.Engine, runID string, wantRequestID int) {
	t.Helper()
	st := waitFor(t, eng, runID, func(st *journal.State) bool {
		eff, ok := st.EffectByKey("agent:steer:" + runID + "#1")
		return ok && !eff.Pending()
	}, "the injected steer outcome")
	e, _ := st.EffectByKey("agent:steer:" + runID + "#1")
	out := decodeSteerOutcome(t, e)
	if out.Delivered == nil || !*out.Delivered {
		t.Fatalf("steer outcome = %+v, want delivered:true", out)
	}
	if !out.Injected {
		t.Errorf("steer outcome = %+v, want injected:true — the answer to the frame's "+
			"request id is the witness that the session took it", out)
	}
	if out.At == "" {
		t.Errorf("steer outcome = %+v, want a landing timestamp", out)
	}
	if out.RequestID != wantRequestID {
		t.Errorf("steer outcome request_id = %d, want %d — the answer that closes the pair "+
			"is the answer to the frame this client wrote", out.RequestID, wantRequestID)
	}
}

// acpPromptFrame is the host adapter's Grok steer frame: the `session/prompt`
// request that opens a turn, naming the session and carrying the correction as
// data. The agent receives it from the adapter already encoded, so the test
// hands over the same shape.
// COPY-ACCEPTED: divergence-expected — hostadapter imports this package, so the
// encoder cannot be shared. The same waiver covers the near-mirror fixture
// builders chief.acpToolFrameLine and hostadapter.toolUpdateFrameLine: each
// package's test encodes the same tool frame locally.
func acpPromptFrame(requestID int, session, text string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"session/prompt",`+
		`"params":{"sessionId":%q,"prompt":[{"type":"text","text":%q}]}}`, requestID, session, text)
}

// AC4 shape (a) (SPEC-044 ### CDT-828): the long single turn. The fixture is the
// recorded S29 shape — one turn, the handshake, the premise as the session's one
// user message, and tool frames streaming with no turn end. A correction posted
// while that turn is open queues on its intent row, is written at the next tool
// boundary, and closes injected on the host's answer to the frame's own request
// id.
//
// Pre-fix this proof fails: the shipped loop wrote the frame on the next 100 ms
// tick and closed the pair `delivered: true` on the bare stdin write — the S21
// record and the S29 note that never reached the session.
func TestMidTurnCorrectionIsQueuedThenInjectedAtAToolBoundary(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-828"
	childIn := filepath.Join(t.TempDir(), "injected.txt")
	t.Setenv("CDT828_TEST_STEER_OUT", childIn)
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")

	const session = "01a2702e-89f2-72a0-aac8-76e9fe74c6f3"
	frames := fixtureLines(t, "grok-acp-long-turn-frames.jsonl")
	cap := &acpCapture{}
	// The turn is open: the session is id-bearing, the premise landed as the
	// user message, and no tool frame has been named since.
	cap.feed(t, frames[:7]...)

	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID,
			`read l; printf '%s' "$l" > "$CDT828_TEST_STEER_OUT"; sleep 30`))
	}()
	waitRunner(t, eng, runID)

	if err := a.Steer(ctx, eng, runID,
		acpPromptFrame(7, session, "stop the sweep and ship the fix")); err != nil {
		t.Fatalf("steer: %v", err)
	}
	assertSteerQueued(t, eng, runID, childIn)

	// The session takes its next tool: the boundary the client can read.
	cap.feed(t, frames[7:]...)
	waitsFor(t, "the frame to reach the child at the tool boundary", func() bool {
		_, err := os.Stat(childIn)
		return err == nil
	})
	if e := steerPair(t, eng, runID, 1); !e.Pending() {
		t.Fatalf("the pair closed on the write with outcome %s (SPEC-044 ### CDT-828 AC2)", e.Outcome)
	}

	// The host answers the frame's own request id: the session took the prompt.
	cap.feed(t, `{"jsonrpc":"2.0","id":7,"result":{"stopReason":"end_turn"}}`)
	waitForSteerInjected(t, eng, runID, 7)

	raw, err := os.ReadFile(childIn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "stop the sweep and ship the fix") {
		t.Errorf("the frame the child read = %q, want the correction", raw)
	}
	shutdownSupervise(t, cancel, done)
}

// shutdownSupervise is the M8 quiet shutdown a test ends with: the cancelled
// context stops the loop, the child goes with it, and no row is written.
func shutdownSupervise(t *testing.T, cancel context.CancelFunc, done <-chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("supervise err = %v, want context.Canceled or nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the supervision loop did not exit on the shutdown")
	}
}

// AC4 shape (b) with AC3 (SPEC-044 ### CDT-828): the run parked on a halt whose
// session self-started a drain turn. The fixture is the recorded S30 shape — the
// premise's turn answered, then the host's own `task_backgrounded` /
// `task_completed` (will_wake) frames, its tool frames, and the drain turn's
// `turn_completed`. A ruling posted while that turn is open is injected when
// the turn ends: the park's live session and the supervision loop that keeps
// ticking beside the halt (CDT-731) are the delivery path, so the driver never
// polls the session's event log and resends by hand.
//
// Pre-fix this proof fails: the shipped loop wrote the ruling on the tick after
// the resume and closed the pair on the write, so the frame landed on a session
// mid-turn and the pair read delivered:true.
func TestRulingOnASelfStartedDrainTurnIsInjectedWhenTheTurnEnds(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-690"
	ticket := bannerTicket
	writeCards(t, ticket, cardLine(t, ticket, "proceed", "null", 92),
		cardLineTS(t, ticket, "halt", "7", 70, currentAttemptTS()))
	childIn := filepath.Join(t.TempDir(), "ruling.txt")
	t.Setenv("CDT828_TEST_RULING_OUT", childIn)
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")

	const session = "01a2702e-89f2-72a0-aac8-76e9fe74c6f3"
	frames := fixtureLines(t, "grok-acp-drain-turn-frames.jsonl")
	cap := &acpCapture{}
	// The drain turn is open: its backgrounded task, its wake, its tool frames.
	// Its end frame (line 12) and the ruling's answer (line 13) stay unfed.
	cap.feed(t, frames[:11]...)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	req := startReq(runID, `read l; printf '%s' "$l" > "$CDT828_TEST_RULING_OUT"; sleep 30`)
	req.Ticket = ticket
	done := make(chan error, 1)
	go func() { done <- a.Supervise(ctx, eng, req) }()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	// The stamps are second precision: the queue row must land in a later
	// second than the boundary it has to wait past.
	time.Sleep(1100 * time.Millisecond)

	if err := a.Steer(ctx, eng, runID,
		acpPromptFrame(3, session, "ship it, the gate ruling is merge")); err != nil {
		t.Fatalf("steer on the parked run: %v", err)
	}
	if st := state(t, eng, runID); st.Name() != "running" {
		t.Fatalf("state after the ruling = %s, want running — the correction resumes the park (CDT-731 AC3)", st.Name())
	}
	assertSteerQueued(t, eng, runID, childIn)

	// The drain turn ends: that is the boundary this ruling waits for.
	cap.feed(t, frames[11])
	waitsFor(t, "the ruling to reach the child at the turn end", func() bool {
		_, err := os.Stat(childIn)
		return err == nil
	})
	cap.feed(t, frames[12])
	waitForSteerInjected(t, eng, runID, 3)
	raw, err := os.ReadFile(childIn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "ship it, the gate ruling is merge") {
		t.Errorf("the frame the child read = %q, want the ruling", raw)
	}
	shutdownSupervise(t, cancel, done)
}

// --- CDT-855-C1 AC6: the terminal close ------------------------------------

// steerAnswerStub is the minimal answer capture the terminal-close proof hands
// the native runner: the per-id success stamp or host error text of
// SteerAnswerSource (SPEC-057 CDT-855-C1 AC3/AC6).
type steerAnswerStub map[int][2]string

func (s steerAnswerStub) SteerAnswer(id int) (string, string) {
	a, ok := s[id]
	if !ok {
		return "", ""
	}
	return a[0], a[1]
}

// Write discards the child's output: the stub is a capture for the close, not
// a stream parser.
func (s steerAnswerStub) Write(p []byte) (int, error) { return len(p), nil }

// steerCloseCapture is the terminal-close capture with the delivery witness:
// the per-id answer stamp and host error text, and the per-id witness stamp
// (SPEC-057 CDT-855-C1 AC3/AC6, SPEC-057 ### CDT-888 AC1).
type steerCloseCapture struct {
	answers   map[int][2]string
	witnesses map[int]string
}

func (s steerCloseCapture) SteerAnswer(id int) (string, string) {
	a, ok := s.answers[id]
	if !ok {
		return "", ""
	}
	return a[0], a[1]
}

func (s steerCloseCapture) SteerWitness(id int) (string, int) {
	at, ok := s.witnesses[id]
	if !ok || at == "" {
		return "", 0
	}
	return at, id
}

// Write discards the child's output: the stub is a capture for the close, not
// a stream parser.
func (s steerCloseCapture) Write(p []byte) (int, error) { return len(p), nil }

// TestCloseOpenSteersClosesOnTheFirstTerminalSignal proves AC6 at the close
// itself with AC1's ordering: every open agent.steer closes before the terminal
// row on the FIRST terminal signal it carries — the delivery witness when it is
// the earlier of the two, the host's refusal when the refusal landed first, the
// host's answer stamp when it answered, and the literal error "run ended" only
// for a pair that carries neither. Each outcome keeps the frame's own request
// id.
func TestCloseOpenSteersClosesOnTheFirstTerminalSignal(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-855-END"
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	a := nativeAgent()
	token, err := m.Claim(ctx, a.owner(), "CDT-855", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, a.owner(), token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	// Five open steers: #1 a host error answer and no witness, #2 a host
	// success answer, #3 no answer at all, #4 a witness that landed before the
	// refusal, #5 a refusal that landed before the witness.
	for _, s := range []struct {
		n   int
		msg string
	}{
		{1, acpPromptFrame(7, "sess-cdt855", "refused by the host")},
		{2, acpPromptFrame(8, "sess-cdt855", "answered by the host")},
		{3, acpPromptFrame(9, "sess-cdt855", "never answered")},
		{4, acpPromptFrame(10, "sess-cdt855", "witnessed, then refused")},
		{5, acpPromptFrame(11, "sess-cdt855", "refused, then witnessed")},
	} {
		key := fmt.Sprintf("agent:steer:%s#%d", runID, s.n)
		if _, _, err := m.Intent(ctx, a.owner(), token, key, EffectSteer,
			map[string]any{"message": s.msg}); err != nil {
			t.Fatal(err)
		}
	}
	const answerAt = "2026-12-17T00:00:00Z"
	const witnessAt = "2026-12-16T23:59:59Z"
	a.registerRunner(runID, Native{Stdout: steerCloseCapture{
		answers: map[int][2]string{
			7:  {"", "host refused: session busy"},
			8:  {answerAt, ""},
			10: {answerAt, "host refused: session busy"},
			11: {witnessAt, "host refused: session busy"},
		},
		witnesses: map[int]string{
			10: witnessAt,
			11: answerAt,
		},
	}})
	if err := a.closeOpenSteers(ctx, m, token, runID); err != nil {
		t.Fatalf("closeOpenSteers: %v", err)
	}
	st := state(t, eng, runID)
	for _, w := range []struct {
		n         int
		delivered bool
		injected  bool
		at        string
		errText   string
		requestID int
	}{
		// The refusal is #1's only terminal signal, so the close names the host.
		{1, false, false, "", "host refused: session busy", 7},
		{2, true, true, answerAt, "", 8},
		{3, false, false, "", "run ended", 9},
		// The witness came first: the session took the frame, so #4 is injected
		// at the witness stamp and the later refusal changes nothing.
		{4, true, true, witnessAt, "", 10},
		// The refusal came first: it is #5's terminal signal.
		{5, false, false, "", "host refused: session busy", 11},
	} {
		e, ok := st.EffectByKey(fmt.Sprintf("agent:steer:%s#%d", runID, w.n))
		if !ok || e.Pending() {
			t.Fatalf("steer #%d = %+v (present %v), want closed", w.n, e, ok)
		}
		got := decodeSteerOutcome(t, e)
		if got.Delivered == nil || *got.Delivered != w.delivered || got.Injected != w.injected ||
			got.At != w.at || got.Error != w.errText || got.RequestID != w.requestID {
			t.Errorf("steer #%d outcome = %+v, want delivered=%v injected=%v at=%q error=%q request_id=%d",
				w.n, got, w.delivered, w.injected, w.at, w.errText, w.requestID)
		}
	}
}

// TestSteerTerminalSignal is the ordering rule of AC1 in one table: the EARLIER
// of the delivery witness and the host's answer is the pair's terminal signal,
// and a pair with neither has nothing to close on.
func TestSteerTerminalSignal(t *testing.T) {
	const at = "2026-12-17T00:00:00Z"
	const earlier = "2026-12-16T23:59:59Z"
	for _, tc := range []struct {
		name          string
		answerAt      string
		answerErr     string
		witness       string
		wantInjected  string
		wantFailedErr string
	}{
		{"witness only", "", "", at, at, ""},
		{"success answer only", at, "", "", at, ""},
		{"error answer only", at, "host refused: session busy", "", "", "host refused: session busy"},
		{"error before witness", at, "host refused: session busy", answerLater(at), "",
			"host refused: session busy"},
		{"witness before error", at, "host refused: session busy", earlier, earlier, ""},
		// The tie rule: one second carries both readings, and the witness wins —
		// a session that printed the correction took it, and AC1 refuses to close
		// a received correction failed.
		{"equal second", at, "host refused: session busy", at, at, ""},
		{"all empty", "", "", "", "", ""},
	} {
		injected, failedErr := steerTerminalSignal(tc.answerAt, tc.answerErr, tc.witness)
		if injected != tc.wantInjected || failedErr != tc.wantFailedErr {
			t.Errorf("%s: steerTerminalSignal(%q, %q, %q) = (%q, %q), want (%q, %q)",
				tc.name, tc.answerAt, tc.answerErr, tc.witness, injected, failedErr,
				tc.wantInjected, tc.wantFailedErr)
		}
	}
}

// answerLater is the stamp one second after the answer's own — the shape of a
// witness that lands after the host refused.
func answerLater(at string) string {
	tm, err := journal.ParseTS(at)
	if err != nil {
		panic(err)
	}
	return journal.FormatTS(tm.Add(time.Second))
}

// TestFailingRunnerExitClosesOpenSteersWithRunEnded proves AC6 on the failing
// runnerExit path: a child that exits non-zero with an open steer (queued, no
// boundary) closes the pair failed with the literal error "run ended" before
// run_failed lands, carrying the frame's request id.
func TestFailingRunnerExitClosesOpenSteersWithRunEnded(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-855-EXIT"
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	a := nativeAgent()
	token, err := m.Claim(ctx, a.owner(), "CDT-855", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, a.owner(), token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	key := "agent:steer:" + runID + "#1"
	if _, _, err := m.Intent(ctx, a.owner(), token, key, EffectSteer,
		map[string]any{"message": acpPromptFrame(7, "sess-cdt855", "the failing exit must close this")}); err != nil {
		t.Fatal(err)
	}
	// A real child exits nonzero, the wait result a failing runner carries
	// into runnerExit.
	proc, err := a.Runner.Start(Spec{Command: "sh", Args: []string{"-c", "exit 3"}})
	if err != nil {
		t.Fatal(err)
	}
	exitErr := proc.Wait()
	if err := a.runnerExit(ctx, m, token, runID, proc, exitErr, &handshake{}, nil); err != nil {
		t.Fatalf("runnerExit: %v", err)
	}
	st := state(t, eng, runID)
	if st.Status != journal.StatusFailed {
		t.Fatalf("state = %s, want failed", st.Name())
	}
	rows, err := eng.Events(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var outcomeSeq, failedSeq int64
	var out steerOutcome
	for _, ev := range rows {
		switch ev.Kind {
		case journal.KindRunFailed:
			failedSeq = ev.Seq
			var fp journal.FailPayload
			if err := json.Unmarshal(ev.Payload, &fp); err != nil {
				t.Fatalf("run_failed payload: %v", err)
			}
			if fp.Reason != "runner-exited:3" {
				t.Errorf("run_failed reason = %q, want runner-exited:3", fp.Reason)
			}
		case journal.KindSideEffect:
			var ef struct {
				Effect    string          `json:"effect"`
				IntentSeq int64           `json:"intent_seq"`
				Outcome   json.RawMessage `json:"outcome"`
			}
			if json.Unmarshal(ev.Payload, &ef) != nil || ef.Effect != EffectSteer || ef.IntentSeq == 0 {
				continue
			}
			outcomeSeq = ev.Seq
			if err := json.Unmarshal(ef.Outcome, &out); err != nil {
				t.Fatalf("steer outcome %s: %v", ef.Outcome, err)
			}
		}
	}
	if failedSeq == 0 || outcomeSeq == 0 {
		t.Fatalf("journal = failed seq %d, steer outcome seq %d, want both", failedSeq, outcomeSeq)
	}
	if outcomeSeq >= failedSeq {
		t.Errorf("steer outcome seq %d >= run_failed seq %d (AC6)", outcomeSeq, failedSeq)
	}
	if out.Delivered == nil || *out.Delivered || out.Injected || out.Error != "run ended" || out.RequestID != 7 {
		t.Errorf("terminal steer outcome = %+v, want delivered:false, error %q, request_id 7", out, "run ended")
	}
}
