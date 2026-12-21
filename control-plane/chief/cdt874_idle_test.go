package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-058 AC1 (CDT-874-C2): the correction a halted, idle Grok ACP session is
// owed. The cdt855 seam pattern carries this proof: the same fake ACP child,
// the same temp-root engine (newEngineWideStall), the same ephemeral httptest
// surface — never the live journal. New symbols are cdt874Idle*-prefixed; the
// cdt855 fixtures are reused, not edited.

// cdt874IdleTurnEnd is the prompt answer that ends the premise turn: a
// response with a stopReason and no method is Grok's turn-end frame, and with
// no tool frame on the stream it leaves the capture reading (true,true).
const cdt874IdleTurnEnd = `{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`

// cdt874IdlePrelude is the handshake, the session/new answer, the premise
// read, and the turn end: the premise is answered with stopReason and the
// stream carries NO tool frame — the idle shape the CDT-867 journal recorded.
// The idle marker lands in the same breath as the turn-end frame.
func cdt874IdlePrelude() string {
	return acpHandshakeDrain +
		`printf '%s\n' '` + cdt855SessionResp + `'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT874_PREMISE_OUT"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt874IdleTurnEnd + `'; ` +
		`: > "$CDT874_IDLE_OUT"; `
}

// cdt874IdleTail is the idle session taking the correction: the frame into
// $CDT874_STEER_OUT, the agent_message_chunk echo of its text, and the prompt
// answer with the frame's own request id — the injected witness.
func cdt874IdleTail() string {
	return `read s; printf '%s\n' "$s" > "$CDT874_STEER_OUT"; ` +
		`msg=$(printf '%s' "$s" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
		`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ECHO '"$msg"'\n"}}}}' | tee -a "$CDT874_ECHO_OUT"; ` +
		`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; ` +
		`sleep 20`
}

// cdt874IdleSeam is the cdt855 seam plus the live capture record: the adapter
// hands each run's session capture to the node agent as sessionOut, and the
// chief's runRecord carries that capture only after the spawn returns (the
// run's end), so the gate's idle reading is polled off the seam's record.
type cdt874IdleSeam struct {
	hostadapter.Client
	script string
	mu     sync.Mutex
	caps   map[string]*hostadapter.Capture
}

func (s *cdt874IdleSeam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		s.mu.Lock()
		if s.caps == nil {
			s.caps = map[string]*hostadapter.Capture{}
		}
		s.caps[req.RunID] = cap
		s.mu.Unlock()
	}
	req.Command, req.Args = "sh", []string{"-c", s.script}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

func (s *cdt874IdleSeam) capture(runID string) *hostadapter.Capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps[runID]
}

// cdt874IdleChief builds one chief over the idle-seam script and hands back
// the seam, mirroring cdt855Chief.
func cdt874IdleChief(t *testing.T, eng *journal.Engine, runID, script string) (*Chief, *cdt874IdleSeam) {
	t.Helper()
	a := &agent.Agent{Runner: agent.Native{Stderr: io.Discard}}
	seam := &cdt874IdleSeam{Client: hostadapter.Client{A: a}, script: script}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	return c, seam
}

// cdt874IdleAwaitWanted polls the run's capture idle reading.
func cdt874IdleAwaitWanted(t *testing.T, seam *cdt874IdleSeam, runID string, wantIdle bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	idle, named, turnTS := false, false, ""
	for {
		if cap := seam.capture(runID); cap != nil {
			idle, named = cap.Idle()
			turnTS = cap.TurnEndTS()
			if named && idle == wantIdle {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the capture never read idle=%v for %s (last reading idle=%v named=%v turnEndTS=%q)",
				wantIdle, runID, idle, named, turnTS)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cdt874IdleSteerOutcome reads the run's single agent.steer outcome payload.
func cdt874IdleSteerOutcome(t *testing.T, eng *journal.Engine, runID string) map[string]any {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var outcome map[string]any
	n := 0
	for _, ev := range rows {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef struct {
			Effect    string          `json:"effect"`
			IntentSeq int64           `json:"intent_seq"`
			Outcome   json.RawMessage `json:"outcome"`
		}
		if json.Unmarshal(ev.Payload, &ef) != nil || ef.Effect != "agent.steer" || ef.IntentSeq == 0 {
			continue
		}
		n++
		if json.Unmarshal(ef.Outcome, &outcome) != nil {
			outcome = nil
		}
	}
	if n != 1 {
		t.Fatalf("steer outcome rows = %d, want 1 for %s", n, runID)
	}
	return outcome
}

// TestCorrectionOnIdleSessionDeliversOnNextTick proves SPEC-058 AC1: a
// correction POSTed to an idle Grok session (turn-end frame decoded, no tool
// frame, and a queue stamp strictly after the turn-end stamp so the pre-fix
// gate stays closed) is written as the next tick's session/prompt, closes
// injected on the host's answer with a request id above the handshake ids and
// distinct from the premise's, echoes, and journals the matching outcome row.
func TestCorrectionOnIdleSessionDeliversOnNextTick(t *testing.T) {
	const runID = "grok-cdt-874-idle"
	const message = "STEER-ECHO-874 ship the fix now"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	premiseOut := filepath.Join(dir, "premise.txt")
	steerOut := filepath.Join(dir, "steer.txt")
	echoOut := filepath.Join(dir, "echo.txt")
	idleOut := filepath.Join(dir, "idle.marker")
	t.Setenv("CDT874_PREMISE_OUT", premiseOut)
	t.Setenv("CDT874_STEER_OUT", steerOut)
	t.Setenv("CDT874_ECHO_OUT", echoOut)
	t.Setenv("CDT874_IDLE_OUT", idleOut)

	// The child holds the idle session for two and a half seconds — past the
	// queue and the next-tick write into its stdin — then takes the frame.
	script := cdt874IdlePrelude() + `sleep 2.5; ` + cdt874IdleTail()

	c, seam := cdt874IdleChief(t, eng, runID, script)
	// cdt855Start waits for the marker, then crosses a second: the queue stamp
	// lands strictly after the turn-end stamp, so no boundary frame at/after
	// the queue stamp exists — the shape that kept CDT-867's corrections
	// queued forever.
	cdt855Start(t, eng, c, runID, idleOut)
	cdt874IdleAwaitWanted(t, seam, runID, true)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	postedAt := time.Now()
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

	// AC1 "next tick": the frame reaches the child's stdin within the
	// bounded window — no boundary frame is awaited (idle sessions emit none).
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
	if d := writtenAt.Sub(postedAt); d > 3*time.Second {
		t.Errorf("idle write took %s after the POST, want next-tick (within 3s)", d)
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
	if steerID <= 2 {
		t.Errorf("steer request id = %d, want above the handshake ids 0/1/2 (Q9)", steerID)
	}
	if steerID == premiseID {
		t.Errorf("steer request id %d collides with the premise frame id %d (AC1)", steerID, premiseID)
	}
	rawEcho, err := os.ReadFile(echoOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawEcho), message) {
		t.Errorf("session echo = %q, want the correction %q", rawEcho, message)
	}

	outcome := cdt874IdleSteerOutcome(t, eng, runID)
	if outcome == nil {
		t.Fatal("the steer outcome row carries no JSON object")
	}
	if outcome["delivered"] != true || outcome["injected"] != true {
		t.Errorf("steer outcome = %v, want delivered+injected", outcome)
	}
	if rid, _ := outcome["request_id"].(float64); int(rid) != steerID {
		t.Errorf("outcome request_id = %v, want the frame id %d (journal parity)", outcome["request_id"], steerID)
	}
	if at, _ := outcome["at"].(string); at == "" || at < got.QueuedTS {
		t.Errorf("outcome at = %q, want the answer stamp at/after the queue stamp %q", at, got.QueuedTS)
	}
}

// TestCorrectionQueuedBehindOpenToolCallStillWaitsForBoundary is AC1's
// non-regression sibling: the turn ends, then a tool_call frame opens — the
// open tool call clears the idle reading (the subagent wait stays on the
// boundary gate) — so a correction queued inside the block stays queued, is
// NOT written mid-block, and lands at the completion boundary.
func TestCorrectionQueuedBehindOpenToolCallStillWaitsForBoundary(t *testing.T) {
	const runID = "grok-cdt-874-busy"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	steerOut := filepath.Join(dir, "steer.txt")
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT874_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT874_STEER_OUT", steerOut)
	t.Setenv("CDT874_ECHO_OUT", filepath.Join(dir, "echo.txt"))
	t.Setenv("CDT874_IDLE_OUT", filepath.Join(dir, "idle.marker"))
	t.Setenv("CDT874_BLOCK_OUT", blockOut)

	script := cdt874IdlePrelude() +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`: > "$CDT874_BLOCK_OUT"; ` +
		`sleep 2.5; ` +
		`printf '%s\n' '` + cdt855ToolDone + `'; ` +
		cdt874IdleTail()

	c, seam := cdt874IdleChief(t, eng, runID, script)
	cdt855Start(t, eng, c, runID, blockOut)
	cdt874IdleAwaitWanted(t, seam, runID, false)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-BUSY-874"}`)
	if status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}
	// Mid-block: the correction is queued, not written. The completion
	// boundary lands ~1.3s later; this window sits inside the block.
	time.Sleep(600 * time.Millisecond)
	if _, err := os.Stat(steerOut); err == nil {
		t.Fatal("the steer frame reached the child mid-tool-call; the idle gate injected mid-block")
	}
	if got := correctionsOf(t, srv, runID); len(got) != 1 ||
		got[0].State != CorrectionQueued || got[0].At != "" {
		t.Fatalf("corrections mid-block = %+v, want one queued entry with no landing stamp", got)
	}

	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)[0]
	if got.At == "" || got.At < got.QueuedTS {
		t.Errorf("injected correction = %+v, want at >= queued_ts", got)
	}
	rawSteer, err := os.ReadFile(steerOut)
	if err != nil {
		t.Fatal(err)
	}
	if steerID := cdt855FrameID(t, string(rawSteer)); steerID <= 2 {
		t.Errorf("steer request id = %d, want above the handshake ids 0/1/2 (Q9)", steerID)
	}
	outcome := cdt874IdleSteerOutcome(t, eng, runID)
	if outcome == nil || outcome["delivered"] != true || outcome["injected"] != true {
		t.Errorf("steer outcome = %v, want delivered+injected", outcome)
	}
}
