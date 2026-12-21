package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The SPEC-057 / SPEC-045 CDT-888 AC1 proof: a correction the host session
// receives closes `injected` with no JSON-RPC answer to the steer frame's
// request id. The seam is the CDT-855 fake Grok ACP child — a temp root, an
// ephemeral httptest port, and a scripted child — never a live chiefd.
//
// acpUserEchoAnswer echoes the frame the child just read back as a live
// `user_message_chunk`, the frame the CDT-884 probe recorded as the session's
// own print of a prompt it took. The child lifts the frame's text with the same
// sed the CDT-855 echo uses, so the correction's tag rides along.
const acpUserEchoAnswer = `msg=$(printf '%s' "$s" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
	`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` +
	grokSeamSessionID + `","update":{"sessionUpdate":"user_message_chunk","content":` +
	`{"type":"text","text":"'"$msg"'"}}}}'; `

// cdt888SteerOutcome reads the run's steer outcome row off the journal: the
// decoded payload, the row's seq, and the raw payload text — the raw text is
// what the no-fabricated-answer rule reads.
func cdt888SteerOutcome(t *testing.T, eng *journal.Engine, runID string) (
	payload struct {
		Delivered *bool  `json:"delivered"`
		Injected  bool   `json:"injected"`
		At        string `json:"at"`
		RequestID int    `json:"request_id"`
		Error     string `json:"error"`
	}, seq int64, raw string) {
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
			Effect    string          `json:"effect"`
			IntentSeq int64           `json:"intent_seq"`
			Outcome   json.RawMessage `json:"outcome"`
		}
		if json.Unmarshal(ev.Payload, &ef) != nil || ef.Effect != agent.EffectSteer ||
			ef.IntentSeq == 0 {
			continue
		}
		if err := json.Unmarshal(ef.Outcome, &payload); err != nil {
			t.Fatalf("steer outcome %s does not decode: %v", ef.Outcome, err)
		}
		seq, raw = ev.Seq, string(ef.Outcome)
	}
	if seq == 0 {
		t.Fatal("the run carries no steer outcome row")
	}
	return payload, seq, raw
}

// AC1 on the echo witness: a session that prints the correction's own text —
// tag and all — in a live `user_message_chunk` closes the pair `injected`,
// before the answer-wait bound, at the witness stamp, and with the steer
// frame's request id. Nothing ever answers the frame's request id.
func TestCorrectionWitnessedOnTheSessionEchoClosesInjected(t *testing.T) {
	const runID = "grok-cdt-888-echo"
	const message = "STEER-888-ECHO fold the changelog first"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	premiseOut := filepath.Join(dir, "premise.txt")
	steerOut := filepath.Join(dir, "steer.txt")
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", premiseOut)
	t.Setenv("CDT855_STEER_OUT", steerOut)
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	// The child reads the steer frame, echoes it as the session's own user
	// message, and answers nothing — the shape the live run showed.
	script := cdt855Prelude("2.0") +
		`read s; printf '%s\n' "$s" > "$CDT855_STEER_OUT"; ` +
		acpUserEchoAnswer +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, 2*time.Second)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`); status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)[0]
	if got.At == "" {
		t.Errorf("the witnessed correction carries no landing stamp: %+v", got)
	}
	if strings.Contains(got.Error, "no host answer") {
		t.Errorf("the witnessed correction closed on the answer bound: %+v", got)
	}

	rawSteer, err := os.ReadFile(steerOut)
	if err != nil {
		t.Fatal(err)
	}
	steerID := cdt855FrameID(t, firstLine(string(rawSteer)))
	payload, _, raw := cdt888SteerOutcome(t, eng, runID)
	if payload.Delivered == nil || !*payload.Delivered || !payload.Injected {
		t.Errorf("steer outcome = %s, want delivered and injected", raw)
	}
	if payload.RequestID != steerID {
		t.Errorf("steer outcome request_id = %d, want the steer frame's id %d",
			payload.RequestID, steerID)
	}
	if payload.At != got.At {
		t.Errorf("steer outcome at = %q, want the served witness stamp %q", payload.At, got.At)
	}
	// AC1's no-fabricated-answer rule: the payload names the witness stamp and
	// the request id, and carries no answer of any kind.
	for _, banned := range []string{`"answer"`, `"answer_ts"`, `"stop_reason"`} {
		if strings.Contains(raw, banned) {
			t.Errorf("the witnessed close fabricated %s in the outcome %s", banned, raw)
		}
	}
}

// AC1(b): with no echo at all, the turn-begin witness that lands after the
// frame's write closes the pair `injected`.
func TestCorrectionWitnessedOnATurnBeginClosesInjected(t *testing.T) {
	const runID = "grok-cdt-888-turnbegin"
	const message = "STEER-888-TURN begin the next turn"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT855_STEER_OUT", filepath.Join(dir, "steer.txt"))
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	// No echo and no prompt answer: a second turn-begin witness, stamped after
	// the steer frame's write.
	script := cdt855Prelude("2.0") +
		`read s; printf '%s\n' "$s" > "$CDT855_STEER_OUT"; ` +
		acpTurnBeginAnswer +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, 2*time.Second)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`); status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)[0]
	if got.At == "" {
		t.Errorf("the turn-begin witness left the correction unstamped: %+v", got)
	}
}

// AC1's fail-toward-failure arm: a frame the session never echoes and whose
// request id nothing answers keeps its existing closure — `failed` at the
// answer-wait bound, naming the bound.
func TestUnwitnessedCorrectionClosesFailedAtTheAnswerBound(t *testing.T) {
	const runID = "grok-cdt-888-unwitnessed"
	const message = "STEER-888-DEAF the session took nothing"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT855_STEER_OUT", filepath.Join(dir, "steer.txt"))
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	// The child reads the frame into its file and then says nothing at all: no
	// echo, no turn begin, no prompt answer.
	script := cdt855Prelude("2.0") +
		`read s; printf '%s\n' "$s" > "$CDT855_STEER_OUT"; ` +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, 2*time.Second)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`); status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionFailed)[0]
	if !strings.Contains(got.Error, "no host answer within") {
		t.Errorf("unwitnessed correction error = %q, want the answer-wait bound", got.Error)
	}
}

// AC1 at the terminal close: a witnessed pair still open when the run completes
// closes `injected` at the witness stamp, never the run-end reason. The
// answer-wait bound sits far outside the test, so only the terminal close can
// close the pair.
func TestWitnessedCorrectionClosesInjectedAtRunEnd(t *testing.T) {
	const runID = "grok-cdt-888-runend"
	const message = "STEER-888-RUNEND the last correction"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT855_STEER_OUT", filepath.Join(dir, "steer.txt"))
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	// The session echoes the correction and completes on its banner without
	// ever answering the steer frame's request id.
	script := cdt855Prelude("2.0") +
		`read s; printf '%s\n' "$s" > "$CDT855_STEER_OUT"; ` +
		acpUserEchoAnswer +
		`sleep 0.5; ` +
		`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` +
		grokSeamSessionID + `","update":{"sessionUpdate":"agent_message_chunk","content":` +
		`{"type":"text","text":"Orchestration complete for ` + runID + `\n"}}}}'; ` +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, time.Hour)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`); status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)[0]
	if got.At == "" {
		t.Errorf("the witnessed pair closed with no witness stamp: %+v", got)
	}
	cdt855WaitCompleted(t, c, eng, runID)

	payload, _, raw := cdt888SteerOutcome(t, eng, runID)
	if payload.Delivered == nil || !*payload.Delivered || !payload.Injected {
		t.Errorf("terminal steer outcome = %s, want delivered and injected", raw)
	}
	if payload.Error == agent.SteerRunEndedReason {
		t.Errorf("the run-end close overrode the witness: %s", raw)
	}
	if after := correctionsOf(t, srv, runID); len(after) != 1 ||
		after[0].State != CorrectionInjected {
		t.Errorf("terminal corrections = %+v, want injected", after)
	}
}
