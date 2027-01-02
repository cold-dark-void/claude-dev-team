package chief

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// MUST/CDT-967 AC3: an exit-at-once episode waits for the existing retry
// backoff before its one further restart instead of looping on watch ticks.
func TestCDT967ExitAtOnceHonorsHandshakeBackoff(t *testing.T) {
	const runID = "grok-cdt-967-exit-backoff"
	h := cdt958NewRestartHarness(t, runID, false)
	ctx := context.Background()
	st := stateOfRun(t, h.eng, runID)
	m := run.New(h.eng, runID)
	oldSeq, _, err := m.Intent(ctx, st.Owner, st.Token, "agent:steer:"+runID+"#old", agent.EffectSteer,
		map[string]any{"message": "old delivered correction"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, st.Owner, st.Token, oldSeq, agent.EffectSteer,
		map[string]any{"delivered": true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"restart",
		"old correction restart", "cdt967:old-restart:"+runID,
		cdt958RestartObservation{CorrectionSeq: oldSeq, Message: "old delivered correction"}); err != nil {
		t.Fatal(err)
	}
	const message = "QUEUED-CORRECTION-967 exit at once"
	cdt963SeedFailedCorrection(t, h, message, "no delivery within 5m0s: queued correction was never written")
	st = stateOfRun(t, h.eng, runID)
	corrections := correctionReports(st, ackSet{}, "", "", "")
	if len(corrections) == 0 {
		t.Fatal("seeded correction has no report")
	}
	latest := corrections[len(corrections)-1]
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"restart",
		"automatic runner restart for an undelivered correction",
		"cdt967:initial-restart:"+runID,
		cdt958RestartObservation{CorrectionSeq: latest.Seq, Message: message, Wire: latest.Message}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"exit",
		"replacement runner exited at once", "cdt967:exit:"+runID,
		map[string]any{"correction_seq": latest.Seq, "exit_code": 23,
			"stderr_tail": "fatal replacement", "exit_cause": "runner exited (code 23): fatal replacement"}); err != nil {
		t.Fatal(err)
	}
	st = stateOfRun(t, h.eng, runID)
	if err := run.New(h.eng, runID).SuspendClose(ctx, st.Owner, st.Token, 0, "", nil,
		journal.SuspendPayload{Detail: "replacement exited"}); err != nil {
		t.Fatal(err)
	}
	h.c.handshakeBackoff = time.Hour
	before := cdt860SpawnCount(t, h.files)
	if err := h.c.ScanCorrectionRestarts(ctx); err != nil {
		t.Fatalf("ScanCorrectionRestarts inside backoff: %v", err)
	}
	if got := cdt860SpawnCount(t, h.files); got != before {
		t.Fatalf("runner spawned inside backoff: before=%d after=%d", before, got)
	}
	if got := h.restartRows(t); got != 2 {
		t.Fatalf("restart rows inside backoff = %d, want the old and initial rows only", got)
	}
	if got := len(stateOfRun(t, h.eng, runID).Halts); got != 0 {
		t.Fatalf("halt landed inside backoff: %+v", stateOfRun(t, h.eng, runID).Halts)
	}
}

// MUST/CDT-967 AC3: after the one further restart, the next immediate exit
// lands one halt with its exit cause and later scans write nothing else.
func TestCDT967ExitAtOnceLandsOneHaltAfterFurtherRestart(t *testing.T) {
	const runID = "grok-cdt-967-exit-final-halt"
	h := cdt958NewRestartHarness(t, runID, false)
	const message = "QUEUED-CORRECTION-967 final exit"
	cdt963SeedFailedCorrection(t, h, message, "no host answer within 5m0s: request id was never answered")
	st := stateOfRun(t, h.eng, runID)
	corrections := correctionReports(st, ackSet{}, "", "", "")
	latest := corrections[len(corrections)-1]
	ctx := context.Background()
	for i, further := range []bool{false, true} {
		obs := cdt958RestartObservation{CorrectionSeq: latest.Seq, Message: message, Wire: latest.Message,
			FurtherRestart: further}
		key := "cdt967:initial-restart:" + runID
		if further {
			key = "cdt967:further-restart:" + runID
		}
		if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"restart",
			"correction restart", key, obs); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	for i, cause := range []string{"runner exited (code 23): first fatal", "runner exited (code 24): second fatal"} {
		if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"exit",
			"replacement runner exited at once", "cdt967:exit:"+runID+string(rune('a'+i)),
			map[string]any{"correction_seq": latest.Seq, "exit_code": 23 + i,
				"stderr_tail": cause, "exit_cause": cause}); err != nil {
			t.Fatal(err)
		}
	}
	st = stateOfRun(t, h.eng, runID)
	if err := run.New(h.eng, runID).SuspendClose(ctx, st.Owner, st.Token, 0, "", nil,
		journal.SuspendPayload{Detail: "replacement exited"}); err != nil {
		t.Fatal(err)
	}
	beforeRepairs := len(stateOfRun(t, h.eng, runID).Repairs)
	if err := h.c.ScanCorrectionRestarts(ctx); err != nil {
		t.Fatalf("ScanCorrectionRestarts after further exit: %v", err)
	}
	st = stateOfRun(t, h.eng, runID)
	if len(st.Halts) != 1 || st.Halt == nil || st.Halt.Reason != run.ReasonStalled ||
		st.Halt.Detail != "runner exited (code 24): second fatal" {
		t.Fatalf("final state = %s halts=%+v, want one exit-cause halt", st.Name(), st.Halts)
	}
	if len(st.Repairs) != beforeRepairs || h.restartRows(t) != 2 {
		t.Fatalf("final scan wrote more rows: repairs=%d restartRows=%d", len(st.Repairs), h.restartRows(t))
	}
	if err := h.c.ScanCorrectionRestarts(ctx); err != nil {
		t.Fatal(err)
	}
	after := stateOfRun(t, h.eng, runID)
	if len(after.Halts) != 1 || len(after.Repairs) != beforeRepairs {
		t.Fatalf("later watch tick repeated the episode: halts=%d repairs=%d", len(after.Halts), len(after.Repairs))
	}
}

// MUST/CDT-967 AC3: an older exit row does not hide a new suspend refusal.
func TestCDT967OldExitDoesNotHideSuspendRefusal(t *testing.T) {
	const runID = "grok-cdt-967-old-exit-refusal"
	h := cdt958NewRestartHarness(t, runID, false)
	const message = "QUEUED-CORRECTION-967 old exit refusal"
	cdt963SeedFailedCorrection(t, h, message, "no delivery within 5m0s: queued correction was never written")
	st := stateOfRun(t, h.eng, runID)
	corrections := correctionReports(st, ackSet{}, "", "", "")
	latest := corrections[len(corrections)-1]
	ctx := context.Background()
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"exit",
		"older replacement runner exited", "cdt967:old-exit:"+runID,
		map[string]any{"correction_seq": latest.Seq, "exit_code": 23,
			"stderr_tail": "old fatal", "exit_cause": "runner exited (code 23): old fatal"}); err != nil {
		t.Fatal(err)
	}
	h.c.SuspendReport = func(_ context.Context, id string) ([]journal.Blocker, error) {
		if id != runID {
			return nil, nil
		}
		return []journal.Blocker{{Kind: journal.BlockerSubagent, Name: "ic5-impl"}}, nil
	}
	if err := h.c.ScanCorrectionRestarts(ctx); !errors.Is(err, ErrSuspendBlocked) {
		t.Fatalf("ScanCorrectionRestarts = %v, want ErrSuspendBlocked", err)
	}
	if got := stateOfRun(t, h.eng, runID).Halts; len(got) != 0 {
		t.Fatalf("suspend refusal landed a halt: %+v", got)
	}
}

// MUST/CDT-967 AC3: an existing further-restart step is the other Chief's
// claim. This scan must not restart again after the idempotency check loses.
func TestCDT967ExitFurtherRestartDoesNotActOnExistingStepRow(t *testing.T) {
	const runID = "grok-cdt-967-existing-further-restart"
	h := cdt958NewRestartHarness(t, runID, false)
	const message = "QUEUED-CORRECTION-967 existing further restart"
	cdt963SeedFailedCorrection(t, h, message, "no delivery within 5m0s: queued correction was never written")
	st := stateOfRun(t, h.eng, runID)
	corrections := correctionReports(st, ackSet{}, "", "", "")
	latest := corrections[len(corrections)-1]
	ctx := context.Background()
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"restart",
		"initial correction restart", "cdt967:initial-restart:"+runID,
		cdt958RestartObservation{CorrectionSeq: latest.Seq, Message: message, Wire: latest.Message}); err != nil {
		t.Fatal(err)
	}
	exitSeq, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"exit",
		"replacement runner exited at once", "cdt967:exit:"+runID,
		map[string]any{"correction_seq": latest.Seq, "exit_code": 23,
			"stderr_tail": "fatal replacement", "exit_cause": "runner exited (code 23): fatal replacement"})
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("cdt958:correction-restart:%s:%d:further:%d", runID, latest.Seq, exitSeq)
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"restart",
		"another Chief claimed the further restart", key,
		cdt958RestartObservation{CorrectionSeq: latest.Seq, Message: "another episode", FurtherRestart: true}); err != nil {
		t.Fatal(err)
	}
	st = stateOfRun(t, h.eng, runID)
	if err := run.New(h.eng, runID).SuspendClose(ctx, st.Owner, st.Token, 0, "", nil,
		journal.SuspendPayload{Detail: "replacement exited"}); err != nil {
		t.Fatal(err)
	}
	st = stateOfRun(t, h.eng, runID)
	corrections = correctionReports(st, ackSet{}, "", "", "")
	latest = corrections[len(corrections)-1]
	h.c.handshakeBackoff = -time.Second
	before := cdt860SpawnCount(t, h.files)
	handled, err := h.c.cdt967ScanExit(ctx, st, latest, message, corrections)
	if !handled || err != nil {
		t.Fatalf("cdt967ScanExit = (%v, %v), want a handled no-op", handled, err)
	}
	if got := cdt860SpawnCount(t, h.files); got != before {
		t.Fatalf("existing step row caused another restart: before=%d after=%d", before, got)
	}
}

type cdt967FailingAgent struct {
	fakeAgent
	err error
}

func (a *cdt967FailingAgent) Supervise(context.Context, *journal.Engine, agent.StartRequest, io.Writer) error {
	return a.err
}

// MUST/CDT-967 AC3: a refused further restart stays visible to the watch caller
// instead of being mistaken for a successful replacement runner.
func TestCDT967ExitRestartFailureIsReturned(t *testing.T) {
	const runID = "grok-cdt-967-exit-restart-error"
	h := cdt958NewRestartHarness(t, runID, false)
	const message = "QUEUED-CORRECTION-967 restart refusal"
	cdt963SeedFailedCorrection(t, h, message, "no host answer within 5m0s: request id was never answered")
	st := stateOfRun(t, h.eng, runID)
	corrections := correctionReports(st, ackSet{}, "", "", "")
	latest := corrections[len(corrections)-1]
	ctx := context.Background()
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"restart",
		"initial correction restart", "cdt967:initial-restart:"+runID,
		cdt958RestartObservation{CorrectionSeq: latest.Seq, Message: message, Wire: latest.Message}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.c.journalStepRow(ctx, runID, cdt958CorrectionRestartTarget+"exit",
		"replacement runner exited at once", "cdt967:exit:"+runID,
		map[string]any{"correction_seq": latest.Seq, "exit_code": 23,
			"stderr_tail": "fatal replacement", "exit_cause": "runner exited (code 23): fatal replacement"}); err != nil {
		t.Fatal(err)
	}
	st = stateOfRun(t, h.eng, runID)
	if err := run.New(h.eng, runID).SuspendClose(ctx, st.Owner, st.Token, 0, "", nil,
		journal.SuspendPayload{Detail: "replacement exited"}); err != nil {
		t.Fatal(err)
	}
	st = stateOfRun(t, h.eng, runID)
	corrections = correctionReports(st, ackSet{}, "", "", "")
	latest = corrections[len(corrections)-1]
	h.c.handshakeBackoff = -time.Second
	sentinel := errors.New("resume refused")
	h.c.Adapter = &hostadapter.Adapter{Agent: &cdt967FailingAgent{err: sentinel}}
	handled, err := h.c.cdt967ScanExit(ctx, st, latest, message, corrections)
	if !handled || !errors.Is(err, sentinel) {
		t.Fatalf("cdt967ScanExit = (%v, %v), want the resume refusal", handled, err)
	}
	home, err := outputRoots.home()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := outputRoots.cwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".grok", "sessions", urlPathEscape(cwd), h.beforeSession)
	writeFile(t, filepath.Join(dir, "events.jsonl"),
		cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(time.Now().UTC()), "")+"\n")
	writeFile(t, filepath.Join(dir, "subagents", "helper", "meta.json"),
		`{"status":"running"}`+"\n")
	err = h.c.ScanCorrectionRestarts(ctx)
	if !errors.Is(err, sentinel) {
		t.Fatalf("retry after the refusal = %v, want the same refusal", err)
	}
	if got := stateOfRun(t, h.eng, runID).Halts; len(got) != 0 {
		t.Fatalf("a refused further restart landed a halt: %+v", got)
	}
}

// MUST/CDT-967 AC3 + SPEC-076: the default correction-restart backoff stays
// 60 s with no seam override, independent of the handshake ladder's 30 s.
func TestCDT967CorrectionRestartDefaultBackoffIsSixtySeconds(t *testing.T) {
	if DefaultCorrectionRestartBackoff != 60*time.Second {
		t.Fatalf("DefaultCorrectionRestartBackoff = %s, want 60s",
			DefaultCorrectionRestartBackoff)
	}
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	stamp := journal.FormatTS(at)
	c := &Chief{Now: func() time.Time { return at.Add(59 * time.Second) }}
	if !c.cdt967ExitBackoffActive(stamp) {
		t.Errorf("59s after the exit row: backoff inactive, want active until 60s")
	}
	c.Now = func() time.Time { return at.Add(60 * time.Second) }
	if c.cdt967ExitBackoffActive(stamp) {
		t.Errorf("60s after the exit row: backoff still active, want elapsed")
	}
}
