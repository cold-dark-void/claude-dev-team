package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

type cdt972StartRunner struct {
	proc Process
	err  error
}

type cdt972SequencedProc struct {
	*cdt874C4Proc
	seq int64
}

func (p *cdt972SequencedProc) RunSeq() int64 { return p.seq }

type cdt972StopProc struct {
	*cdt874C4Proc
	stopped bool
}

func (p *cdt972StopProc) Stop(time.Duration) error {
	p.stopped = true
	return nil
}

func (r cdt972StartRunner) Name() RunnerType { return RunnerNative }
func (r cdt972StartRunner) Start(Spec) (Process, error) {
	return r.proc, r.err
}

type cdt972AdoptRunner struct {
	proc Process
}

func (r cdt972AdoptRunner) Name() RunnerType { return RunnerNative }
func (r cdt972AdoptRunner) Start(Spec) (Process, error) {
	return r.proc, nil
}
func (r cdt972AdoptRunner) Adopt(string) (Process, error) { return r.proc, nil }

// MUST/CDT-972 AC3/AC4: a runner that cannot start closes its start intent
// and takes the admitted run off running instead of leaving a ghost slot.
func TestCDT972FailedStartClosesOutcomeAndReleasesRunning(t *testing.T) {
	const runID = "CDT-972-START-FAIL"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	a.registerRunner(runID, cdt972StartRunner{err: errors.New("fake runner start failed")})
	if _, _, _, err := a.spawn(context.Background(), m, *token, runID, "sh", nil, nil, ""); err == nil {
		t.Fatal("spawn succeeded with a failing runner")
	}
	st := state(t, eng, runID)
	var start *journal.RecordedEffect
	for i := range st.Effects {
		if st.Effects[i].Effect == EffectStart {
			start = &st.Effects[i]
		}
	}
	if start == nil || start.Pending() {
		t.Fatalf("agent.start = %+v, want a closed outcome", start)
	}
	if !strings.Contains(string(start.Outcome), "fake runner start failed") {
		t.Fatalf("agent.start outcome = %s, want the start cause", start.Outcome)
	}
	if st.Status == journal.StatusRunning {
		t.Fatalf("failed spawn left running without a runner: %+v", st)
	}
}

// MUST/CDT-972 AC3/AC4: a runner that returns both a process and an error is
// stopped by the failed-spawn leg.
func TestCDT972StartErrorStopsReturnedProcess(t *testing.T) {
	const runID = "CDT-972-START-ERROR-PROC"
	_, m, a, token := cdt874C4OpenRun(t, runID)
	proc := &cdt972StopProc{cdt874C4Proc: &cdt874C4Proc{done: make(chan error)}}
	a.registerRunner(runID, cdt972StartRunner{proc: proc, err: errors.New("start returned a process")})
	if _, _, _, err := a.spawn(context.Background(), m, *token, runID, "sh", nil, nil, ""); err == nil {
		t.Fatal("spawn succeeded with a process and an error")
	}
	if !proc.stopped {
		t.Fatal("failed spawn did not stop the returned process")
	}
}

// MUST/CDT-972 AC4: a failed admitted spawn releases the held slot in the
// same rollback that closes the start intent.
func TestCDT972FailedAdmittedSpawnReleasesSlot(t *testing.T) {
	const runID = "CDT-972-ADMITTED-START-FAIL"
	eng := newEngine(t)
	q := admissionQueue(t, eng)
	token := runningAdmittedRun(t, eng, runID, "CDT-972", q)
	m := run.New(eng, runID)
	m.Slots = q
	m.Getenv = func(string) string { return stallLimit }
	a := nativeAgent()
	a.registerRunner(runID, cdt972StartRunner{err: errors.New("admitted start failed")})
	if _, _, _, err := a.spawn(context.Background(), m, token, runID, "sh", nil, nil, ""); err == nil {
		t.Fatal("admitted spawn succeeded with a failing runner")
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotReleased {
		t.Fatalf("slot after failed spawn = %q, want released", got)
	}
	if st := state(t, eng, runID); st.Status == journal.StatusRunning {
		t.Fatalf("failed admitted spawn left running without a runner: %+v", st)
	}
}

// MUST/CDT-972 AC3: the pidfile leg also closes the intent and stops the
// process it started before the record could be written.
func TestCDT972PIDFileFailureClosesStartOutcome(t *testing.T) {
	const runID = "CDT-972-PID-FAIL"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	root := os.Getenv("DEVTEAM_MROOT")
	if err := os.MkdirAll(filepath.Join(root, ".claude", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "runs", "agent"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.registerRunner(runID, cdt972StartRunner{proc: &cdt874C4Proc{done: make(chan error)}})
	if _, _, _, err := a.spawn(context.Background(), m, *token, runID, "sh", nil, nil, ""); err == nil {
		t.Fatal("spawn succeeded with an unwritable pidfile")
	}
	st := state(t, eng, runID)
	for _, e := range st.Effects {
		if e.Effect != EffectStart {
			continue
		}
		if e.Pending() || len(e.Outcome) == 0 {
			t.Fatalf("agent.start after pidfile failure = %+v, want a closed failure", e)
		}
	}
	if st.Status == journal.StatusRunning {
		t.Fatalf("pidfile failure left running without a runner: %+v", st)
	}
}

// MUST/CDT-972 AC3/AC5: reattaching a live runner also completes a pending
// start intent instead of leaving its crash window open.
func TestCDT972AdoptionClosesPendingStartOutcome(t *testing.T) {
	const runID = "CDT-972-ADOPT-PENDING"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	proc := &cdt874C4Proc{done: make(chan error)}
	a.registerRunner(runID, cdt972AdoptRunner{proc: proc})
	seq, _, err := m.Intent(context.Background(), a.owner(), *token, "agent:start:"+runID+"#1", EffectStart,
		map[string]any{"command": "old", "attempt": 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.attachShim(context.Background(), m, *token, runID); err != nil {
		t.Fatalf("attachShim: %v", err)
	}
	st := state(t, eng, runID)
	for _, e := range st.Effects {
		if e.Effect != EffectStart || e.Seq != seq {
			continue
		}
		if e.Pending() {
			t.Fatalf("adopted start intent remains pending: %+v", e)
		}
		var outcome struct {
			PID int `json:"pid"`
		}
		if err := json.Unmarshal(e.Outcome, &outcome); err != nil || outcome.PID != proc.PID() {
			t.Fatalf("adopted start outcome = %s, want pid %d", e.Outcome, proc.PID())
		}
	}
}

// MUST/CDT-972 AC5: the real adoptRun path makes the parked-halt boot
// takeover resume explicit; the chief fake-adoption test cannot prove it.
func TestCDT972RealAdoptionResumesParkedHalt(t *testing.T) {
	const runID = "CDT-972-REAL-ADOPT-PARKED"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	if err := m.Halt(context.Background(), a.owner(), *token, run.ReasonWorkflowHalt, "parked before takeover"); err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	a.registerRunner(runID, cdt972AdoptRunner{proc: proc})
	req := startReq(runID, "never spawned")
	req.OperatorResume = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.adoptRun(ctx, eng, req) }()
	waitFor(t, eng, runID, func(st *journal.State) bool {
		if st.Status != journal.StatusRunning || st.Halt != nil {
			return false
		}
		rec, err := readPIDFile(runID)
		return err == nil && rec.RunnerPID == proc.PID()
	}, "the real adoption to resume and attach")
	if got := rowsByKind(t, eng, runID, journal.KindRunResumed); got != 1 {
		t.Fatalf("run_resumed rows = %d, want the parked-halt resume", got)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("real adoption ended with %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("real adoption did not end after cancellation")
	}
}

// MUST/CDT-972 AC4: attempt serialization is per run; one slow spawn must not
// hold every other run's exit and supervision path.
func TestCDT972AttemptLockDoesNotBlockAnotherRun(t *testing.T) {
	newEngine(t)
	unlockA, err := lockRunAttemptExclusive("CDT-972-LOCK-A")
	if err != nil {
		t.Fatal(err)
	}
	defer unlockA()
	done := make(chan error, 1)
	go func() {
		unlockB, err := lockRunAttemptExclusive("CDT-972-LOCK-B")
		if err == nil {
			unlockB()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second run lock: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("one run's attempt lock blocked another run")
	}
}

// MUST/CDT-972 AC2/AC5: an old supervision's unload cannot remove the
// replacement's pidfile or steer queue.
func TestCDT972OldUnloadPreservesReplacementRunFiles(t *testing.T) {
	const runID = "CDT-972-OLD-UNLOAD"
	_, _, a, _ := cdt874C4OpenRun(t, runID)
	if err := writePIDRecord(runID, pidRecord{RunnerPID: 999, SupervisorPID: os.Getpid(), StartedTS: 1, RunSeq: 1}); err != nil {
		t.Fatal(err)
	}
	if err := appendSteerLine(runID, 1, "replacement correction"); err != nil {
		t.Fatal(err)
	}
	a.unloadParkedRunner(runID, &cdt874C4Proc{done: make(chan error)})
	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID != 999 {
		t.Fatalf("replacement pidfile after old unload = %+v, %v", rec, err)
	}
	lines, err := readSteerLines(runID)
	if err != nil || len(lines) != 1 {
		t.Fatalf("replacement steer lines after old unload = %+v, %v", lines, err)
	}
}

// MUST/CDT-972 AC2: the exit observation names the structured SIGTERM source
// as well as the numeric exit code.
func TestCDT972ExitCauseNamesSIGTERMSource(t *testing.T) {
	_, _, cause := cdt967ExitCause(&shimExitError{code: 143}, &cdt874C4Proc{})
	if !strings.Contains(cause, "143") || !strings.Contains(cause, "SIGTERM") ||
		!strings.Contains(cause, "stop") || !strings.Contains(cause, "restart") {
		t.Fatalf("exit cause = %q, want code 143 and our stop/restart SIGTERM source", cause)
	}
}

// MUST/CDT-972 AC2/AC4: an exit from an older process cannot close the
// replacement's running attempt or remove its records.
func TestCDT972OldRunnerExitDoesNotCloseReplacement(t *testing.T) {
	const runID = "CDT-972-OLD-EXIT"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	if err := writePIDRecord(runID, pidRecord{RunnerPID: 999, SupervisorPID: os.Getpid(), StartedTS: 1, RunSeq: 1}); err != nil {
		t.Fatal(err)
	}
	if err := appendSteerLine(runID, 1, "replacement correction"); err != nil {
		t.Fatal(err)
	}
	old := &cdt874C4Proc{done: make(chan error)}
	if err := a.runnerExit(context.Background(), m, *token, runID, old, errors.New("old exit"), &handshake{}, nil); err != nil {
		t.Fatal(err)
	}
	if st := state(t, eng, runID); st.Status != journal.StatusRunning {
		t.Fatalf("old exit changed replacement state to %s", st.Name())
	}
	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID != 999 {
		t.Fatalf("old exit removed replacement pidfile: %+v, %v", rec, err)
	}
	lines, err := readSteerLines(runID)
	if err != nil || len(lines) != 1 {
		t.Fatalf("old exit removed replacement steer lines: %+v, %v", lines, err)
	}
}

// MUST/CDT-972 AC4: a dead recorded runner cannot back a correction resume.
func TestCDT972DeadRecordedRunnerRefusesCorrectionResume(t *testing.T) {
	const runID = "CDT-972-DEAD-RESUME"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	if err := writePIDFile(runID, cdt860DeadPID(t), os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(context.Background(), a.owner(), *token, "operator_halt", "dead runner fixture"); err != nil {
		t.Fatal(err)
	}
	sink := &cdt885CompletedIdleSink{
		cdt874IdleSink: cdt874IdleSink{named: true, idleName: true},
		completed:      true, completedNamed: true,
	}
	a.registerRunner(runID, Native{Stdout: sink})
	if err := a.SteerFrame(context.Background(), eng, runID, "correction", nil); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("SteerFrame with a dead runner = %v, want ErrNotRunning", err)
	}
	st := state(t, eng, runID)
	if st.Status != journal.StatusHalted {
		t.Fatalf("dead-runner correction resumed to %s", st.Name())
	}
	for _, e := range st.Effects {
		if e.Effect == EffectSteer {
			t.Fatalf("dead-runner correction wrote a steer intent: %+v", e)
		}
	}
}

// MUST/CDT-972 AC2/AC4: a missing pidfile cannot make an older attempt's exit
// close a newer start intent's running run.
func TestCDT972OldRunnerExitWithoutPidfileDoesNotCloseReplacement(t *testing.T) {
	const runID = "CDT-972-OLD-EXIT-NO-PID"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	ctx := context.Background()
	oldSeq, _, err := m.Intent(ctx, a.owner(), *token, "agent:start:"+runID+"#1", EffectStart,
		map[string]any{"command": "old", "attempt": 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Intent(ctx, a.owner(), *token, "agent:start:"+runID+"#2", EffectStart,
		map[string]any{"command": "replacement", "attempt": 2}); err != nil {
		t.Fatal(err)
	}
	old := &cdt972SequencedProc{cdt874C4Proc: &cdt874C4Proc{done: make(chan error)}, seq: oldSeq}
	if err := a.runnerExit(ctx, m, *token, runID, old, &shimExitError{code: 1}, &handshake{}, nil); err != nil {
		t.Fatal(err)
	}
	if st := state(t, eng, runID); st.Status != journal.StatusRunning {
		t.Fatalf("old exit without a pidfile changed replacement state to %s", st.Name())
	}
}

// MUST/CDT-972 AC2: the exit that closes a correction-restart episode carries
// the numeric status and the structured SIGTERM source into the halt detail.
func TestCDT972RunnerExit143RecordsSignalSource(t *testing.T) {
	const runID = "CDT-972-EXIT-143"
	eng, m, a, token := cdt967ExitRun(t, runID, 2)
	proc := &cdt874C4Proc{done: make(chan error)}
	if err := a.runnerExit(context.Background(), m, *token, runID, proc,
		&shimExitError{code: 143}, &handshake{}, nil); err != nil {
		t.Fatal(err)
	}
	st := state(t, eng, runID)
	if st.Status == journal.StatusRunning || st.Halt == nil {
		t.Fatalf("exit 143 left running without a runner: %+v", st)
	}
	for _, want := range []string{"143", "SIGTERM", "our own suspend/stop/restart step"} {
		if !strings.Contains(st.Halt.Detail, want) {
			t.Errorf("exit halt detail = %q, want %q", st.Halt.Detail, want)
		}
	}
}

// MUST/CDT-972 AC2/AC5: a replacement cannot write its pidfile between an
// old supervisor's ownership read and removal.
func TestCDT972RunFileWriteHonorsExternalLock(t *testing.T) {
	newEngine(t)
	const runID = "CDT-972-RUN-FILES-LOCK"
	lockPath := filepath.Join(filepath.Dir(filepath.Dir(pidPath(runID))), runID+".files.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	t.Cleanup(func() {
		if locked {
			_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		}
		_ = lock.Close()
	})
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- writePIDRecordSerialized(runID, pidRecord{RunnerPID: 123, SupervisorPID: os.Getpid(), StartedTS: 1})
	}()
	select {
	case err := <-done:
		t.Fatalf("pidfile write completed while the run-file lock was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	locked = false
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("pidfile write after lock release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pidfile write did not finish after lock release")
	}
	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID != 123 {
		t.Fatalf("pidfile after locked write = %+v, %v", rec, err)
	}
}

// MUST/CDT-972 AC2/AC4: an old exit cannot close a replacement between its
// ownership read and its terminal journal write.
func TestCDT972RunnerExitWaitsForReplacementAttempt(t *testing.T) {
	const runID = "CDT-972-EXIT-ATTEMPT-LOCK"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	ctx := context.Background()
	oldSeq, _, err := m.Intent(ctx, a.owner(), *token, "agent:start:"+runID+"#1", EffectStart,
		map[string]any{"command": "old", "attempt": 1})
	if err != nil {
		t.Fatal(err)
	}
	old := &cdt972SequencedProc{cdt874C4Proc: &cdt874C4Proc{done: make(chan error)}, seq: oldSeq}
	if err := writePIDRecord(runID, pidRecord{RunnerPID: old.PID(), SupervisorPID: os.Getpid(), StartedTS: 1, RunSeq: oldSeq}); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(filepath.Dir(filepath.Dir(pidPath(runID))), runID+".attempt.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	t.Cleanup(func() {
		if locked {
			_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		}
		_ = lock.Close()
	})
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	newSeq, _, err := m.Intent(ctx, a.owner(), *token, "agent:start:"+runID+"#2", EffectStart,
		map[string]any{"command": "replacement", "attempt": 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := writePIDRecord(runID, pidRecord{RunnerPID: 999, SupervisorPID: os.Getpid(), StartedTS: 2, RunSeq: newSeq}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- a.runnerExit(ctx, m, *token, runID, old, errors.New("old exit"), &handshake{}, nil)
	}()
	select {
	case err := <-done:
		t.Fatalf("old exit finished while the replacement attempt lock was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	locked = false
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("old exit after lock release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("old exit did not finish after lock release")
	}
	if st := state(t, eng, runID); st.Status != journal.StatusRunning {
		t.Fatalf("old exit closed the replacement state to %s", st.Name())
	}
	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID != 999 || rec.RunSeq != newSeq {
		t.Fatalf("replacement pidfile after old exit = %+v, %v", rec, err)
	}
}
