package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-058 AC3/AC4 (CDT-874-C4): the bounded failed close of a queued
// correction the supervision never writes. The cdt855/cdt874Idle harness
// carries these proofs — the same fake ACP child, the temp-root engine
// (newEngineWideStall), the ephemeral httptest surface, never the live
// journal. New symbols are cdt874C4*-prefixed; the existing fixtures are
// reused, not edited.

// cdt874C4IntentRequestID decodes the top-level request id of the frame the
// run's first agent.steer intent row carries.
func cdt874C4IntentRequestID(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range rows {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef struct {
			Effect    string `json:"effect"`
			IntentSeq int64  `json:"intent_seq"`
			Intent    struct {
				Message string `json:"message"`
			} `json:"intent"`
		}
		if json.Unmarshal(ev.Payload, &ef) != nil || ef.Effect != agent.EffectSteer ||
			ef.IntentSeq != 0 {
			continue
		}
		var frame struct {
			ID int `json:"id"`
		}
		if json.Unmarshal([]byte(ef.Intent.Message), &frame) != nil {
			return 0
		}
		return frame.ID
	}
	t.Fatalf("run %s carries no agent.steer intent row", runID)
	return 0
}

// TestCdt874C4UnwrittenCorrectionClosesFailedAtQueueBoundAndPagesOperator
// proves AC3 (a) with AC4's needs_operator reading: a correction POSTed into
// an open tool call (the gate never opens — no boundary at/after the queue
// stamp, no idle) is never written; at SteerQueueWait past the intent row's
// queue stamp the supervision closes the pair failed with the named reason,
// the child receives no frame, one outcome row lands carrying the intent's
// request id, no halt row lands, and both run surfaces read
// needs_operator:true while the state stays running.
func TestCdt874C4UnwrittenCorrectionClosesFailedAtQueueBoundAndPagesOperator(t *testing.T) {
	const runID = "grok-cdt-874-qbound"
	const wait = 450 * time.Millisecond
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	steerOut := filepath.Join(dir, "steer.txt")
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT874_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT874_STEER_OUT", steerOut)
	t.Setenv("CDT874_ECHO_OUT", filepath.Join(dir, "echo.txt"))
	t.Setenv("CDT874_IDLE_OUT", filepath.Join(dir, "idle.marker"))
	t.Setenv("CDT874_BLOCK_OUT", blockOut)

	// The idle prelude, then the open tool call: no completion frame, no
	// turn end, the child never reads stdin — the gate stays closed forever.
	script := cdt874IdlePrelude() +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`: > "$CDT874_BLOCK_OUT"; ` +
		`sleep 20`

	c, seam := cdt874IdleChief(t, eng, runID, script)
	seam.A.SteerQueueWait = wait
	cdt855Start(t, eng, c, runID, blockOut)
	cdt874IdleAwaitWanted(t, seam, runID, false)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	postedAt := time.Now()
	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-QBOUND-874"}`)
	if status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}

	// The bounded close: the bound starts at the queue stamp (second
	// precision), so the failed reading lands well inside bound+1s+margin.
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionFailed)[0]
	if d := time.Since(postedAt); d > 5*time.Second {
		t.Errorf("the queue-bound close took %s after the POST, want within the bound+margin", d)
	}
	wantErr := "no delivery within 450ms: the queued correction was never written to the session"
	if got.Error != wantErr {
		t.Errorf("failed correction error = %q, want %q", got.Error, wantErr)
	}
	if !strings.HasPrefix(got.Error, agent.SteerQueueBoundPrefix) {
		t.Errorf("error %q does not start with SteerQueueBoundPrefix %q",
			got.Error, agent.SteerQueueBoundPrefix)
	}
	if !strings.Contains(got.Error, "450ms") ||
		!strings.Contains(got.Error, "never written to the session") {
		t.Errorf("error %q must name the bound and the condition", got.Error)
	}
	if got.At == "" || got.QueuedTS == "" || got.At < got.QueuedTS {
		t.Errorf("failed correction = %+v, want at >= queued_ts", got)
	}

	// The journal pair: one outcome row, delivered:false, the named reason,
	// the id the intent message carries.
	outcome := cdt874IdleSteerOutcome(t, eng, runID)
	if outcome == nil {
		t.Fatal("the steer outcome row carries no JSON object")
	}
	if outcome["delivered"] != false {
		t.Errorf("steer outcome = %v, want delivered:false", outcome)
	}
	if outcome["error"] != wantErr {
		t.Errorf("steer outcome error = %v, want %q", outcome["error"], wantErr)
	}
	wantID := cdt874C4IntentRequestID(t, eng, runID)
	if rid, _ := outcome["request_id"].(float64); int(rid) != wantID || wantID <= 2 {
		t.Errorf("outcome request_id = %v, want the intent frame id %d",
			outcome["request_id"], wantID)
	}

	// needs_operator:true on both GET surfaces while the run stays running.
	var detail struct {
		State         string          `json:"state"`
		NeedsOperator bool            `json:"needs_operator"`
		Corrections   []apiCorrection `json:"corrections"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.State != "running" {
		t.Errorf("detail state = %q, want running — the bound close never ends the run",
			detail.State)
	}
	if !detail.NeedsOperator {
		t.Error("detail needs_operator = false, want true: a live run with a failed " +
			"correction pages the operator")
	}
	if len(detail.Corrections) != 1 || detail.Corrections[0].State != CorrectionFailed {
		t.Errorf("detail corrections = %+v, want the one failed pair", detail.Corrections)
	}
	var list struct {
		Runs []struct {
			RunID         string `json:"run_id"`
			State         string `json:"state"`
			NeedsOperator bool   `json:"needs_operator"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range list.Runs {
		if r.RunID != runID {
			continue
		}
		found = true
		if r.State != "running" {
			t.Errorf("list row state = %q, want running", r.State)
		}
		if !r.NeedsOperator {
			t.Error("list row needs_operator = false, want true (GET /v1/runs)")
		}
	}
	if !found {
		t.Fatalf("GET /v1/runs carries no row for %s", runID)
	}

	// The closed vocabulary is unchanged: no halt row, and the child never
	// received a frame.
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range rows {
		if ev.Kind == journal.KindRunHalted {
			t.Errorf("the queue-bound close wrote a halt row: %s", ev.Payload)
		}
	}
	if _, err := os.Stat(steerOut); err == nil {
		t.Error("the bounded close wrote the correction to the child; the bound only closes")
	}
}

// TestCdt874C4WrittenFrameIgnoresQueueBoundUsesAnswerWait proves the written
// population is untouched: the idle gate writes the frame (queue bound 3s,
// answer bound 2s), the written row stays queued past the write, and the
// close arrives from the answer wait — "no host answer", never the queue-bound
// prefix. SteerQueueWait never overrides SteerAnswerWait.
func TestCdt874C4WrittenFrameIgnoresQueueBoundUsesAnswerWait(t *testing.T) {
	const runID = "grok-cdt-874-answerbound"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	steerOut := filepath.Join(dir, "steer.txt")
	t.Setenv("CDT874_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT874_STEER_OUT", steerOut)
	t.Setenv("CDT874_ECHO_OUT", filepath.Join(dir, "echo.txt"))
	t.Setenv("CDT874_IDLE_OUT", filepath.Join(dir, "idle.marker"))

	// The idle session takes the frame into its file and never answers it.
	script := cdt874IdlePrelude() +
		`read s; printf '%s\n' "$s" > "$CDT874_STEER_OUT"; ` +
		`sleep 20`

	c, seam := cdt874IdleChief(t, eng, runID, script)
	seam.A.SteerQueueWait = 3 * time.Second
	seam.A.SteerAnswerWait = 2 * time.Second
	cdt855Start(t, eng, c, runID, filepath.Join(dir, "idle.marker"))
	cdt874IdleAwaitWanted(t, seam, runID, true)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-ANSWERBOUND-874"}`)
	if status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}

	// The idle gate writes the frame (the queue bound must not pre-close it).
	deadline := time.Now().Add(3 * time.Second)
	var writtenAt time.Time
	for {
		if _, err := os.Stat(steerOut); err == nil {
			writtenAt = time.Now()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the idle-session correction was never written to the child")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// +1s after the write: still queued — neither the answer bound (write
	// +2s) nor a queue-bound close on a written row has fired.
	for time.Now().Before(writtenAt.Add(time.Second)) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := correctionsOf(t, srv, runID); len(got) != 1 ||
		got[0].State != CorrectionQueued {
		t.Fatalf("the written row reads %+v at write+1s, want queued", got)
	}

	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionFailed)[0]
	if !strings.Contains(got.Error, "no host answer within 2s") {
		t.Errorf("failed correction error = %q, want the written-frame answer-wait close",
			got.Error)
	}
	if strings.HasPrefix(got.Error, agent.SteerQueueBoundPrefix) {
		t.Errorf("error %q: SteerQueueWait overrode SteerAnswerWait on a written row",
			got.Error)
	}
	if got.At == "" || got.QueuedTS == "" || got.At < got.QueuedTS {
		t.Errorf("failed correction = %+v, want at >= queued_ts", got)
	}
}

// TestCdt874C4TerminalPendingCorrectionNeverServesQueued pins AC3's terminal
// suppression (Q5): a pair left open under a terminal row reads failed with
// the run-end reason on every surface — /corrections, the list row, and the
// detail array — never queued, and the reads write no outcome row.
func TestCdt874C4TerminalPendingCorrectionNeverServesQueued(t *testing.T) {
	const runID = "CDT-874-C4-TERMINAL"
	eng := newEngineWideStall(t)
	ctx := context.Background()
	const owner = "chief-cdt874c4"
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Intent(ctx, owner, token,
		"agent:steer:"+runID+"#1", agent.EffectSteer,
		map[string]any{"message": "queued at the run end"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Complete(ctx, owner, token, "the run shipped", nil); err != nil {
		t.Fatal(err)
	}

	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(
		&agent.Agent{Runner: agent.Native{Stderr: io.Discard}})})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	route := cdt857RouteCorrections(t, srv, runID)
	array := correctionsOf(t, srv, runID)
	list := cdt857ListCorrections(t, srv, runID)
	if len(route) != 1 || len(array) != 1 || len(list) != 1 {
		t.Fatalf("route=%+v array=%+v list=%+v, want the one queued-under-terminal pair",
			route, array, list)
	}
	for _, got := range []apiCorrection{route[0], array[0], list[0]} {
		if got.State == CorrectionQueued {
			t.Errorf("a terminal run serves a queued correction: %+v", got)
		}
		if got.State != CorrectionFailed || got.Error != agent.SteerRunEndedReason {
			t.Errorf("terminal correction = %+v, want failed with %q",
				got, agent.SteerRunEndedReason)
		}
	}
	cdt857ReadsWriteNothing(t, eng, srv, runID)
}
