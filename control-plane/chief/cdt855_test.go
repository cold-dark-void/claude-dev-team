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
)

// cdt855Seam is the fake Grok ACP seam of the SPEC-057 CDT-855-C1 proof: a
// child that speaks the ACP client half and drives the session shape the
// incident recorded. The agent is handed in so the sibling cases can pin
// Agent.SteerAnswerWait.
type cdt855Seam struct {
	hostadapter.Client
	script string
}

func (s *cdt855Seam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = "sh", []string{"-c", s.script}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

// The ACP frames the CDT-855 proof seam prints: the session/new answer, the
// open tool_call block, its tool_call_update completion boundary, and the
// agent_message_chunk the session echoes the correction in.
const (
	cdt855SessionResp = `{"jsonrpc":"2.0","id":1,"result":{"sessionId":"` + grokSeamSessionID + `"}}`
	cdt855ToolOpen    = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"tool_call"}}}`
	cdt855ToolDone    = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"tool_call_update"}}}`
)

// cdt855Prelude is the handshake, the session/new answer, the premise read,
// and the blocking tool call: the tool_call frame opens before the block, no
// tool frame lands during it, and the completion boundary follows the sleep.
func cdt855Prelude(blockSleep string) string {
	return acpHandshakeDrain +
		`printf '%s\n' '` + cdt855SessionResp + `'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT855_PREMISE_OUT"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`: > "$CDT855_BLOCK_OUT"; ` +
		`sleep ` + blockSleep + `; ` +
		`printf '%s\n' '` + cdt855ToolDone + `'; `
}

// cdt855FrameID reads the top-level id of one JSON-RPC frame.
func cdt855FrameID(t *testing.T, frame string) int {
	t.Helper()
	var f struct {
		ID *int `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(frame)), &f); err != nil || f.ID == nil {
		t.Fatalf("frame %q carries no integer id (err=%v)", frame, err)
	}
	return *f.ID
}

// cdt855Chief builds one chief over a fake ACP seam script.
func cdt855Chief(t *testing.T, eng *journal.Engine, runID, script string,
	wait time.Duration) *Chief {
	t.Helper()
	a := &agent.Agent{Runner: agent.Native{Stderr: io.Discard}, SteerAnswerWait: wait}
	seam := &cdt855Seam{Client: hostadapter.Client{A: a}, script: script}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	return c
}

// cdt855Start routes one Grok defect run, waits for its runner, session id,
// and the tool-call block marker, then moves past the block frame's stamp
// second so the correction's queue stamp is strictly later.
func cdt855Start(t *testing.T, eng *journal.Engine, c *Chief, runID, blockOut string) {
	t.Helper()
	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "CDT-855 correction", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %q, want %q", res.RunID, runID)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if isRunning(t, eng, runID) && runReady(runID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	awaitJournaledSession(t, c, runID)
	// The open tool_call frame stamps before the queue row: wait for it to
	// land on the capture, then cross a second boundary.
	for {
		if _, err := os.Stat(blockOut); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the child never opened its blocking tool call")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(1100 * time.Millisecond)
}

// cdt855WaitCorrections waits for the served correction queue to reach n
// entries whose state matches want on the last entry.
func cdt855WaitCorrections(t *testing.T, srv *httptest.Server, runID string,
	n int, wantState string) []apiCorrection {
	t.Helper()
	deadline := time.Now().Add(cdtTestLoadBound(12 * time.Second))
	for {
		got := correctionsOf(t, srv, runID)
		if len(got) == n && got[n-1].State == wantState {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("corrections never read n=%d state=%s: %+v", n, wantState, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// cdt855WaitCompleted waits for a run's completed state.
func cdt855WaitCompleted(t *testing.T, c *Chief, eng *journal.Engine, runID string) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for {
		st, err := eng.RunState(context.Background(), runID)
		if err == nil && st.IsTerminal() && st.Status == journal.StatusCompleted {
			return
		}
		if time.Now().After(deadline) {
			rows, _ := eng.Events(context.Background(), runID)
			st, _ := eng.RunState(context.Background(), runID)
			c.mu.Lock()
			rec := c.runs[runID]
			c.mu.Unlock()
			tail := []string(nil)
			if rec != nil && rec.Cap != nil {
				tail = rec.Cap.SessionTail()
			}
			var kinds []string
			for _, r := range rows {
				kinds = append(kinds, string(r.Kind)+":"+string(r.Payload))
			}
			t.Fatalf("the run never completed: state=%s ticket=%q rows=%d tail=%q rec=%v kinds=%q", st.Name(), st.Ticket, len(rows), tail, rec != nil && rec.Cap != nil, kinds)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestCorrectionBlockingToolCallInjectsAtBoundaryAndCompletesClean proves the
// AC1/AC2/AC6 spine: a correction queued mid-block stays queued, is written at
// the tool-completion boundary with a request id distinct from the premise and
// handshake ids, closes injected on the host's answer, echoes the text, and
// the run_completed row lands only after the correction's outcome row.
func TestCorrectionBlockingToolCallInjectsAtBoundaryAndCompletesClean(t *testing.T) {
	const runID = "grok-cdt-855-inject"
	const message = "STEER-ECHO-855 ship the fix"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	premiseOut := filepath.Join(dir, "premise.txt")
	steerOut := filepath.Join(dir, "steer.txt")
	echoOut := filepath.Join(dir, "echo.txt")
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", premiseOut)
	t.Setenv("CDT855_STEER_OUT", steerOut)
	t.Setenv("CDT855_ECHO_OUT", echoOut)
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	script := cdt855Prelude("2.5") +
		`read s; printf '%s\n' "$s" > "$CDT855_STEER_OUT"; ` +
		`msg=$(printf '%s' "$s" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
		`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ECHO '"$msg"'\n"}}}}' | tee -a "$CDT855_ECHO_OUT"; ` +
		`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; ` +
		`sleep 0.6; ` +
		`printf '%s\n' '` + cdt855ToolOpen + `'; printf '%s\n' '` + cdt855ToolDone + `'; ` +
		`sleep 0.3; ` +
		`printf '%s\n' '` + cdt855ToolOpen + `'; printf '%s\n' '` + cdt855ToolDone + `'; ` +
		`sleep 0.2; ` +
		`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Orchestration complete for ` + runID + `\n"}}}}'; ` +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, 0)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`)
	if status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	var posted struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(body, &posted); err != nil || posted.State != CorrectionQueued {
		t.Fatalf("POST corrections body = %s, want state queued", body)
	}
	// Inside the block: queued, no landing stamp, and the frame never reached
	// the child's stdin.
	if got := correctionsOf(t, srv, runID); len(got) != 1 ||
		got[0].State != CorrectionQueued || got[0].At != "" {
		t.Fatalf("corrections mid-block = %+v, want one queued entry with no landing stamp", got)
	}
	if _, err := os.Stat(steerOut); err == nil {
		t.Fatal("the steer frame reached the child mid-block; the boundary gate did not hold")
	}

	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)[0]
	if got.At == "" || got.QueuedTS == "" || got.At < got.QueuedTS {
		t.Errorf("injected correction = %+v, want at >= queued_ts", got)
	}
	rawPremise, err := os.ReadFile(premiseOut)
	if err != nil {
		t.Fatal(err)
	}
	premiseID := cdt855FrameID(t, firstLine(string(rawPremise)))
	rawSteer, err := os.ReadFile(steerOut)
	if err != nil {
		t.Fatal(err)
	}
	steerID := cdt855FrameID(t, string(rawSteer))
	if steerID == premiseID {
		t.Errorf("steer request id %d collides with the premise frame id %d (AC2)", steerID, premiseID)
	}
	if steerID <= 2 {
		t.Errorf("steer request id = %d, want above the handshake ids 0/1/2 (AC2)", steerID)
	}
	rawEcho, err := os.ReadFile(echoOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawEcho), message) {
		t.Errorf("session echo = %q, want the correction %q", rawEcho, message)
	}

	cdt855WaitCompleted(t, c, eng, runID)
	// AC6: the correction's outcome row precedes run_completed, and the
	// terminal run reads the injected state (never queued).
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var completedSeq, outcomeSeq int64
	var outcomePayload struct {
		Delivered bool   `json:"delivered"`
		Injected  bool   `json:"injected"`
		At        string `json:"at"`
		RequestID int    `json:"request_id"`
	}
	for _, ev := range rows {
		switch ev.Kind {
		case journal.KindRunCompleted:
			completedSeq = ev.Seq
		case journal.KindSideEffect:
			var ef struct {
				Effect    string          `json:"effect"`
				IntentSeq int64           `json:"intent_seq"`
				Outcome   json.RawMessage `json:"outcome"`
			}
			if json.Unmarshal(ev.Payload, &ef) != nil || ef.Effect != agent.EffectSteer || ef.IntentSeq == 0 {
				continue
			}
			outcomeSeq = ev.Seq
			_ = json.Unmarshal(ef.Outcome, &outcomePayload)
		}
	}
	if completedSeq == 0 || outcomeSeq == 0 {
		t.Fatalf("rows = completedSeq %d, outcomeSeq %d, want both", completedSeq, outcomeSeq)
	}
	if outcomeSeq >= completedSeq {
		t.Errorf("steer outcome seq %d >= run_completed seq %d (AC6)", outcomeSeq, completedSeq)
	}
	if !outcomePayload.Delivered || !outcomePayload.Injected || outcomePayload.RequestID != steerID {
		t.Errorf("steer outcome = %+v, want delivered/injected with request_id %d", outcomePayload, steerID)
	}
	if after := correctionsOf(t, srv, runID); len(after) != 1 || after[0].State != CorrectionInjected {
		t.Errorf("terminal corrections = %+v, want injected (never queued)", after)
	}
}

// TestErrorAnswerFailsCorrectionAndReadsNeedsOperator proves AC3 and AC7: a
// JSON-RPC error answer closes the pair failed with the host's message and
// code, and the running run reads needs_operator: true on both run surfaces.
func TestErrorAnswerFailsCorrectionAndReadsNeedsOperator(t *testing.T) {
	const runID = "grok-cdt-855-error"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	t.Setenv("CDT855_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT855_STEER_OUT", filepath.Join(dir, "steer.txt"))
	t.Setenv("CDT855_BLOCK_OUT", filepath.Join(dir, "block.marker"))

	script := cdt855Prelude("2.0") +
		`read s; printf '%s\n' "$s" > "$CDT855_STEER_OUT"; ` +
		`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"session busy"}}\n' "$id"; ` +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, 0)
	cdt855Start(t, eng, c, runID, filepath.Join(dir, "block.marker"))
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-ERROR-855"}`)
	if status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionFailed)[0]
	if !strings.Contains(got.Error, "session busy") || !strings.Contains(got.Error, "-32603") {
		t.Errorf("failed correction error = %q, want the host message and code (AC3)", got.Error)
	}
	if got.At == "" {
		t.Error("failed correction names no failure stamp")
	}
	// AC7: the live run reads needs_operator true on the detail and the list.
	var detail struct {
		NeedsOperator bool   `json:"needs_operator"`
		State         string `json:"state"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.NeedsOperator {
		t.Errorf("GET /v1/runs/%s needs_operator = false, want true for a running run with a failed correction", runID)
	}
	var list struct {
		Runs []struct {
			RunID         string `json:"run_id"`
			NeedsOperator bool   `json:"needs_operator"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range list.Runs {
		if r.RunID == runID {
			found = true
			if !r.NeedsOperator {
				t.Errorf("GET /v1/runs row %s needs_operator = false, want true", runID)
			}
		}
	}
	if !found {
		t.Errorf("GET /v1/runs carries no row for %s", runID)
	}
}

// TestUnansweredSteerClosesAtBoundLateAnswerInertAndDoesNotStarveNext proves
// AC5 with AC2/AC7: an unanswered written frame closes failed past the seam
// bound with a reason naming the bound, the next correction still delivers at
// its own first boundary with a distinct id, the failed live run reads
// needs_operator, and the late answer changes nothing.
func TestUnansweredSteerClosesAtBoundLateAnswerInertAndDoesNotStarveNext(t *testing.T) {
	const runID = "grok-cdt-855-bound"
	const bound = 700 * time.Millisecond
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	steer1Out := filepath.Join(dir, "steer1.txt")
	steer2Out := filepath.Join(dir, "steer2.txt")
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT855_STEER1_OUT", steer1Out)
	t.Setenv("CDT855_STEER2_OUT", steer2Out)
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	script := cdt855Prelude("2.0") +
		`read s1; printf '%s\n' "$s1" > "$CDT855_STEER1_OUT"; ` +
		`( while :; do printf '%s\n' '` + cdt855ToolOpen + `'; sleep 0.15; done ) & ` +
		`read s2; printf '%s\n' "$s2" > "$CDT855_STEER2_OUT"; ` +
		`id2=$(printf '%s' "$s2" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id2"; ` +
		`sleep 1.5; ` +
		`id1=$(printf '%s' "$s1" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id1"; ` +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, bound)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-FIRST-855"}`); status != 202 {
		t.Fatalf("POST correction 1 = %d %s, want 202", status, body)
	}
	// Wait for the first frame to be written, then queue the second while the
	// first is still unanswered.
	var writtenAt time.Time
	deadline := time.Now().Add(8 * time.Second)
	for {
		if _, err := os.Stat(steer1Out); err == nil {
			writtenAt = time.Now()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first steer frame was never written")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-SECOND-855"}`); status != 202 {
		t.Fatalf("POST correction 2 = %d %s, want 202", status, body)
	}

	// AC5: the first closes failed at the bound within bound + one poll
	// interval, with a reason naming the duration and "no host answer".
	var first apiCorrection
	deadline = time.Now().Add(5 * time.Second)
	for {
		got := correctionsOf(t, srv, runID)
		if len(got) >= 1 && got[0].State == CorrectionFailed {
			first = got[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the unanswered correction never closed at the bound: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	elapsed := time.Since(writtenAt)
	if elapsed > bound+2*time.Second {
		t.Errorf("bound close took %s, want within bound %s + one poll interval", elapsed, bound)
	}
	if !strings.Contains(first.Error, bound.String()) || !strings.Contains(first.Error, "no host answer") {
		t.Errorf("bound close error = %q, want the duration %q and \"no host answer\"", first.Error, bound.String())
	}
	if first.State == CorrectionInjected {
		t.Error("an unanswered correction read injected")
	}

	// The second correction's own first-boundary delivery is not starved by
	// the first's unanswered frame, and the two steer ids differ.
	got := cdt855WaitCorrections(t, srv, runID, 2, CorrectionInjected)
	raw1, err := os.ReadFile(steer1Out)
	if err != nil {
		t.Fatal(err)
	}
	raw2, err := os.ReadFile(steer2Out)
	if err != nil {
		t.Fatal(err)
	}
	id1, id2 := cdt855FrameID(t, string(raw1)), cdt855FrameID(t, string(raw2))
	if id1 == id2 {
		t.Errorf("two queued steers reuse request id %d (AC2)", id1)
	}
	if id1 <= 2 || id2 <= 2 {
		t.Errorf("steer ids = %d, %d, want above handshake ids 0/1/2", id1, id2)
	}
	rawPremise, err := os.ReadFile(filepath.Join(dir, "premise.txt"))
	if err != nil {
		t.Fatal(err)
	}
	premiseID := cdt855FrameID(t, firstLine(string(rawPremise)))
	if id1 == premiseID || id2 == premiseID {
		t.Errorf("steer ids %d, %d collide with the premise frame id %d (AC2)", id1, id2, premiseID)
	}
	if got[0].State != CorrectionFailed || got[1].State != CorrectionInjected {
		t.Errorf("corrections = %+v, want [failed, injected]", got)
	}
	// AC7 on the live run.
	var detail struct {
		NeedsOperator bool `json:"needs_operator"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.NeedsOperator {
		t.Error("running run with a failed correction reads needs_operator false, want true")
	}

	// AC5 late answer: the child answers the first (already failed) id after
	// its bound. The state stays failed, the error stands, and no second
	// outcome row lands.
	time.Sleep(2500 * time.Millisecond)
	after := correctionsOf(t, srv, runID)
	if len(after) != 2 || after[0].State != CorrectionFailed || after[0].Error != first.Error {
		t.Errorf("late answer flipped the closed correction: %+v", after)
	}
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	outcomes := 0
	for _, ev := range rows {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef struct {
			Effect    string `json:"effect"`
			IntentSeq int64  `json:"intent_seq"`
		}
		if json.Unmarshal(ev.Payload, &ef) == nil && ef.Effect == agent.EffectSteer && ef.IntentSeq != 0 {
			outcomes++
		}
	}
	if outcomes != 2 {
		t.Errorf("steer outcome rows = %d, want 2 (one per correction; the late answer wrote none)", outcomes)
	}
}

// TestSteerWriteFailureClosesFailed proves AC4: a frame write to a child whose
// stdin is gone closes the pair failed with the write error, never injected,
// and the live run reads needs_operator: true.
func TestSteerWriteFailureClosesFailed(t *testing.T) {
	const runID = "grok-cdt-855-write"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	// The child closes its stdin before printing the completion boundary, so
	// the supervisor's frame write lands on a closed pipe.
	script := acpHandshakeDrain +
		`printf '%s\n' '` + cdt855SessionResp + `'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT855_PREMISE_OUT"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`: > "$CDT855_BLOCK_OUT"; ` +
		`sleep 2.0; ` +
		`exec 0<&-; ` +
		`printf '%s\n' '` + cdt855ToolDone + `'; ` +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, 0)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-WRITE-855"}`); status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionFailed)[0]
	if got.Error == "" {
		t.Error("write failure closed the pair with no error text (AC4)")
	}
	if strings.Contains(got.Error, "no host answer") {
		t.Errorf("write failure error = %q, want the write error, not the bound", got.Error)
	}
	var detail struct {
		NeedsOperator bool `json:"needs_operator"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.NeedsOperator {
		t.Error("running run with a failed correction reads needs_operator false, want true")
	}
}

// firstLine is the first non-empty line of a text.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			return l
		}
	}
	return s
}
