package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-859 AC3: the close of a finished run whose session went idle
// rides the supervision loop's own close order, reached from outside that loop.
// These pins run the new verb against the real queue, the real lease fence, and a
// real child process, so the close is proven end to end: slot released,
// run_completed with its signal and evidence, host stopped, run files gone, no
// halt row.

// pidFileOf is the run's pidfile path — the file the close removes.
func pidFileOf(t *testing.T, runID string) string {
	t.Helper()
	path := pidPath(runID)
	if path == "" {
		t.Fatal("the record root is unreadable: no pidfile path")
	}
	return path
}

// ownerHere is the lease owner name the agent presents: Owner with the pid of
// this test process (Agent.owner).
func ownerHere() string { return fmt.Sprintf("%s-%d", Owner, os.Getpid()) }

// runningAdmittedRun seeds one running, host-admitted run with a held slot and
// answers its machine, its live token, and the queue.
func runningAdmittedRun(t *testing.T, eng *journal.Engine, runID, ticket string,
	q *queue.Queue) int64 {
	t.Helper()
	ctx := context.Background()
	owner := ownerHere()
	m := run.New(eng, runID)
	m.Slots = q
	token, err := m.Claim(ctx, owner, ticket, "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	granted, err := q.Grant(ctx, owner, token,
		queue.Request{RunID: runID, Runner: runID, Model: "sonnet", Host: admissionHost})
	if err != nil || !granted {
		t.Fatalf("grant %s: granted=%v err=%v", runID, granted, err)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Fatalf("slot after the grant = %q, want held", got)
	}
	return token
}

// haltRowsOf counts the run_halted rows a run carries.
func haltRowsOf(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range events {
		if ev.Kind == journal.KindRunHalted {
			n++
		}
	}
	return n
}

// AC3, the shipped signal: the slot goes back, run_completed carries
// signal "shipped" with its evidence and its commit, the live host process is
// stopped, the run files are removed, and no halt row lands.
func TestCompleteFinishedClosesARunningRunInOrder(t *testing.T) {
	eng := newEngine(t)
	q := admissionQueue(t, eng)
	ctx := context.Background()
	const runID = "CDT-859-SHIP"
	runningAdmittedRun(t, eng, runID, "CDT-859", q)

	// The host is a real child, so "the host process is stopped" is a proof
	// about a process and not about a fake.
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skipf("no child process to stop: %v", err)
	}
	pid := cmd.Process.Pid
	// The test owns the child, so the test reaps it: the exit lands on this
	// channel, which is the proof the close stopped the host.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		select {
		case <-exited:
		default:
			_ = cmd.Process.Kill()
		}
	})
	if err := writePIDRecord(runID, pidRecord{
		RunnerPID: pid, SupervisorPID: os.Getpid(), StartedTS: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	a := nativeAgent()
	if err := a.CompleteFinished(ctx, eng, runID, FinishedSignal{
		Signal:  SignalShipped,
		Matched: "ticket CDT-859 shipped: ship-choice decision=merge ts=2026-12-20T10:00:00Z",
		Commit:  "0123456789abcdef0123456789abcdef01234567",
	}); err != nil {
		t.Fatalf("CompleteFinished: %v", err)
	}

	st := state(t, eng, runID)
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	var result map[string]any
	if err := json.Unmarshal(st.Result, &result); err != nil {
		t.Fatalf("run_completed result %s: %v", st.Result, err)
	}
	if result["signal"] != "shipped" {
		t.Errorf("result.signal = %v, want shipped", result["signal"])
	}
	if !strings.Contains(toStr(result["matched"]), "ship-choice decision=merge") {
		t.Errorf("result.matched = %v, want the matched card evidence", result["matched"])
	}
	if result["commit"] != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("result.commit = %v, want the release commit", result["commit"])
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotReleased {
		t.Errorf("slot = %q, want released: the close carries its own release", got)
	}
	if n := haltRowsOf(t, eng, runID); n != 0 {
		t.Errorf("run_halted rows = %d, want none: a finished run completes", n)
	}
	select {
	case <-exited:
	case <-time.After(30 * time.Second):
		t.Errorf("the host process %d is alive after the close", pid)
	}
	if _, err := os.Stat(pidFileOf(t, runID)); !os.IsNotExist(err) {
		t.Errorf("the run's pidfile stands (err %v): the close removes the run files", err)
	}
	if _, err := os.Stat(steerPath(runID)); !os.IsNotExist(err) {
		t.Errorf("the run's steer file stands (err %v)", err)
	}
}

// AC3, the banner signal: the terminal row names the run's own banner as the
// evidence it matched.
func TestCompleteFinishedCarriesTheBannerSignal(t *testing.T) {
	eng := newEngine(t)
	q := admissionQueue(t, eng)
	ctx := context.Background()
	const runID = "CDT-859-BANNER"
	runningAdmittedRun(t, eng, runID, "CDT-859", q)

	a := nativeAgent()
	if err := a.CompleteFinished(ctx, eng, runID, FinishedSignal{
		Signal:  SignalBanner,
		Matched: "the session's final output carries the completion banner of ticket CDT-859",
	}); err != nil {
		t.Fatalf("CompleteFinished: %v", err)
	}
	st := state(t, eng, runID)
	if st.Name() != "completed" {
		t.Fatalf("state = %s, want completed", st.Name())
	}
	var result map[string]any
	if err := json.Unmarshal(st.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result["signal"] != "banner" {
		t.Errorf("result.signal = %v, want banner", result["signal"])
	}
	if _, ok := result["commit"]; ok {
		t.Errorf("result %s carries a commit: the banner leg matched no release", st.Result)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotReleased {
		t.Errorf("slot = %q, want released", got)
	}
}

// AC3's negative guard at the state edge: a run the journal does not call running
// closes on nothing, and nothing is touched. A signal word the close does not
// know, and a close with no evidence, are refusals that write no row.
func TestCompleteFinishedRefusesEveryOtherStateAndSignal(t *testing.T) {
	eng := newEngine(t)
	q := admissionQueue(t, eng)
	ctx := context.Background()
	a := nativeAgent()

	const haltedID = "CDT-859-HALTED"
	m := run.New(eng, haltedID)
	m.Slots = q
	token, err := m.Claim(ctx, ownerHere(), "CDT-859", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, ownerHere(), token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := m.Halt(ctx, ownerHere(), token, run.ReasonStalled, "the watchdog named it"); err != nil {
		t.Fatal(err)
	}
	before := allRowsOf(t, eng, haltedID)
	if err := a.CompleteFinished(ctx, eng, haltedID, FinishedSignal{
		Signal: SignalShipped, Matched: "x",
	}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("CompleteFinished on a halted run = %v, want ErrNotRunning", err)
	}
	if got := allRowsOf(t, eng, haltedID); got != before {
		t.Errorf("rows = %d, want %d: a refusal writes nothing", got, before)
	}
	if got := state(t, eng, haltedID).Name(); got != "halted:stalled" {
		t.Errorf("state = %s, want the halt to stand", got)
	}

	const claimedID = "CDT-859-CLAIMED"
	cm := run.New(eng, claimedID)
	if _, err := cm.Claim(ctx, ownerHere(), "CDT-859", "orchestrate", "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := a.CompleteFinished(ctx, eng, claimedID, FinishedSignal{
		Signal: SignalBanner, Matched: "x",
	}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("CompleteFinished on a claimed run = %v, want ErrNotRunning", err)
	}

	const runID = "CDT-859-SIGNAL"
	runningAdmittedRun(t, eng, runID, "CDT-859", q)
	if err := a.CompleteFinished(ctx, eng, runID, FinishedSignal{
		Signal: "halted", Matched: "x",
	}); !errors.Is(err, journal.ErrInvalid) {
		t.Errorf("an unknown signal = %v, want journal.ErrInvalid", err)
	}
	if err := a.CompleteFinished(ctx, eng, runID,
		FinishedSignal{Signal: SignalShipped}); err == nil {
		t.Error("a close with no evidence was accepted: the row must name what it matched")
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want the run to stay running", got)
	}
	if got := slotStateOf(t, q, runID); got != queue.SlotHeld {
		t.Errorf("slot = %q, want the held slot to stand", got)
	}
}

// allRowsOf counts a run's journal rows.
func allRowsOf(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

// toStr is the string reading of one result field.
func toStr(v any) string {
	s, _ := v.(string)
	return s
}

// A shim-owned run is stopped through its shim: the close never signals past the
// shim (CDT-829 AC5), so the handle the close uses dials the recorded socket.
func TestCompleteFinishedStopsAShimOwnedRunThroughTheShim(t *testing.T) {
	eng := newEngine(t)
	q := admissionQueue(t, eng)
	ctx := context.Background()
	const runID = "CDT-859-SHIM"
	runningAdmittedRun(t, eng, runID, "CDT-859", q)

	dir := t.TempDir()
	socket := filepath.Join(dir, "shim.sock")
	if err := writePIDRecord(runID, pidRecord{
		RunnerPID: os.Getpid(), SupervisorPID: os.Getpid(), ShimSocket: socket,
	}); err != nil {
		t.Fatal(err)
	}
	// No shim listens: stopViaShim answers a missing socket as a stopped runner,
	// which is the contract the stop verb rides, and the close completes.
	a := nativeAgent()
	if err := a.CompleteFinished(ctx, eng, runID, FinishedSignal{
		Signal: SignalBanner, Matched: "the banner of CDT-859",
	}); err != nil {
		t.Fatalf("CompleteFinished: %v", err)
	}
	if got := state(t, eng, runID).Name(); got != "completed" {
		t.Fatalf("state = %s, want completed", got)
	}
	if _, err := os.Stat(pidFileOf(t, runID)); !os.IsNotExist(err) {
		t.Errorf("the pidfile stands (err %v)", err)
	}
}
