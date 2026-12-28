package chief

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// shAgent is the NodeAgent seam of the C6 steer proof: the supervised
// process is a real child of this node — it prints the session frame, then
// blocks on a line of stdin, which is exactly the step boundary a steer
// delivers at — and the agent supervises it for real.
//
// CDT-665 and CDT-952 widened the seam to the session's whole frame order: the
// child discards the launch get_state, reads the work premise's prompt frame into
// $CDT650_TEST_PREMISE_OUT and only then reads the steer frame into
// $CDT650_TEST_STEER_OUT. The premise file appends, so a re-adoption that
// re-sent the premise shows up as a second line.
type shAgent struct {
	A *agent.Agent
	// seam, when set, replaces the default two-frame child script with one
	// the test pins.
	seam string
}

func (s *shAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	script := steerSeamScript
	if s.seam != "" {
		script = s.seam
	}
	req.Command, req.Args = "sh", []string{"-c", script}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

// ompToolFrameLine is omp's tool boundary on the RPC route (SPEC-044
// ### CDT-882 AC3, probe P-OMP-HALT-1: `tool_execution_start`).
const ompToolFrameLine = `{"type":"tool_execution_start","toolCallId":"c1","toolName":"bash"}`

// ompBoundaryStream is the seam child's work loop: it streams its tool frame
// every 0.2 s, the way a session taking calls does, and closes when the child
// exits. With the CDT-882 decoder wired, the CDT-828 AC1 queue gate is live on
// this route — the correction waits for the boundary instead of the fail-open
// write — so a stream that names no tool frame would never deliver. The trap is
// the child's own cleanup: on exit the loop dies and stdout closes, so the
// runner's drain ends with the child.
const ompBoundaryStream = `( while :; do printf '%s\n' '` + ompToolFrameLine + `'; ` +
	`sleep 0.2; done ) & omp_loop=$!; ` +
	`trap 'kill $omp_loop 2>/dev/null' EXIT INT TERM; `

// ompAbortAnswer is the child's answer to the halt's stop frame: the frames
// probe P-OMP-HALT-1 recorded for the RPC `abort` command — the closed tool
// call, the answered command, the aborted prompt, and the settle. A parked
// omp run now receives that frame (SPEC-044 ### CDT-882 AC4), so the seam that
// asserts the operator's frames has to record it somewhere of its own.
const ompAbortAnswer = `: "${CDT650_TEST_STOP_OUT:=/dev/null}"; ` +
	`printf '%s\n' "$l" >> "$CDT650_TEST_STOP_OUT"; ` +
	`printf '%s\n' '{"type":"tool_execution_end","toolCallId":"c1","isError":true}'; ` +
	`printf '%s\n' '{"id":"chiefd-halt-abort","type":"response","command":"abort","success":true}'; ` +
	`printf '%s\n' '{"type":"prompt_result","id":"p1","status":"aborted","sessionSettled":true}'`

// steerSeamScript is the three-frame child of the steer seam: launch get_state,
// premise frame into $CDT650_TEST_PREMISE_OUT, steer frame into
// $CDT650_TEST_STEER_OUT. The halt's stop frame is not a correction, so the
// read loop answers it and keeps waiting for the steer.
const steerSeamScript = `printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'; ` +
	ompBoundaryStream +
	`read l; read l; printf '%s\n' "$l" >> "$CDT650_TEST_PREMISE_OUT"; ` +
	`while IFS= read -r l || [ -n "$l" ]; do ` +
	`case "$l" in *'"type":"abort"'*) ` + ompAbortAnswer + `;; ` +
	`*) printf '%s' "$l" > "$CDT650_TEST_STEER_OUT"; break;; esac; done`

func (s *shAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return s.A.Stop(ctx, eng, runID, grace)
}

func (s *shAgent) Steer(ctx context.Context, eng *journal.Engine, runID, message string) error {
	return s.A.Steer(ctx, eng, runID, message)
}

func (s *shAgent) Status(ctx context.Context, eng *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return s.A.Status(ctx, eng, runID)
}

// premiseShAgent is the CDT-665 e2e seam: the child prints the session frame,
// discards the launch get_state when the adapter attaches one, reads the premise
// prompt into $CDT650_TEST_PREMISE_OUT, and exits.
// Nothing steers it — the work premise alone must carry the run to
// completed, which is the shipped contract the steer seam never proved.
// It records the request it was handed, so a test can name what the caller
// supplied and what the host adapter attached.
type premiseShAgent struct {
	A *agent.Agent

	mu   sync.Mutex
	reqs []agent.StartRequest
}

// lastStart is the request of the most recent Supervise, as the adapter
// handed it over.
func (s *premiseShAgent) lastStart() agent.StartRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reqs) == 0 {
		return agent.StartRequest{}
	}
	return s.reqs[len(s.reqs)-1]
}

func (s *premiseShAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	launchRead := ""
	if req.LaunchFrames != nil {
		launchRead = "read l; "
	}
	req.Command, req.Args = "sh", []string{"-c",
		`printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'; ` +
			launchRead + `read l; printf '%s' "$l" > "$CDT650_TEST_PREMISE_OUT"`}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

func (s *premiseShAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return s.A.Stop(ctx, eng, runID, grace)
}

func (s *premiseShAgent) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	return s.A.Steer(ctx, eng, runID, message)
}

func (s *premiseShAgent) Status(ctx context.Context, eng *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return s.A.Status(ctx, eng, runID)
}

// premiseFrameRows counts the run's side_effect rows of the premise effect,
// split by half. The effect name is spelled out: the chief package names no
// agent effect of its own, and the wire name is what the AC pins.
func premiseFrameRows(t *testing.T, eng *journal.Engine, runID string) (intents, outcomes int) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect {
			continue
		}
		var ef struct {
			Effect    string          `json:"effect"`
			Intent    json.RawMessage `json:"intent"`
			Outcome   json.RawMessage `json:"outcome"`
			IntentSeq int64           `json:"intent_seq"`
		}
		if json.Unmarshal(r.Payload, &ef) != nil || ef.Effect != "agent.premise" {
			continue
		}
		if ef.IntentSeq != 0 {
			outcomes++
			continue
		}
		intents++
	}
	return intents, outcomes
}

// premisePairPayload is the run's premise pair: the intent payload and its
// outcome payload, as the journal carries them.
func premisePairPayload(t *testing.T, eng *journal.Engine, runID string) (json.RawMessage, json.RawMessage) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var intent, outcome json.RawMessage
	for _, r := range rows {
		if r.Kind != journal.KindSideEffect {
			continue
		}
		var ef struct {
			Effect    string          `json:"effect"`
			Intent    json.RawMessage `json:"intent"`
			Outcome   json.RawMessage `json:"outcome"`
			IntentSeq int64           `json:"intent_seq"`
		}
		if json.Unmarshal(r.Payload, &ef) != nil || ef.Effect != "agent.premise" {
			continue
		}
		if ef.IntentSeq != 0 {
			outcome = ef.Outcome
			continue
		}
		intent = ef.Intent
	}
	return intent, outcome
}

// CDT-665 AC4, unmasked: a takeover re-adoption performs the run's PENDING
// premise row with the renderer the host adapter attaches from the host's
// spec. The caller supplies no premise text and no frame — the chief stores
// no ticket text, and the takeover request carries none — so the frame the
// re-spawned child reads can only be the row's own text through the product's
// own wiring.
func TestTakeoverRedeliversThePendingPremiseRowFromTheJournal(t *testing.T) {
	_ = captureTakeoverLog(t)
	// The wide env limit covers the RE-ADOPTION's own lease, so the real
	// child's beats never race a 1 s watchdog (the CDT-669 lesson). The dead
	// stint's lease is seeded at 1 s on purpose: the agent's takeover claim
	// compares the lease at the real clock, so a wide seeded limit leaves the
	// live owner in place and refuses the claim.
	eng := newEngineWideStall(t)
	premise := filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT650_TEST_PREMISE_OUT", premise)
	t.Setenv("CDT650_TEST_STEER_OUT", filepath.Join(t.TempDir(), "steered.txt"))

	const rowText = "the premise of the dead attempt, carried by its own row"
	ctx := context.Background()
	m := run.New(eng, "premise-run")
	m.Getenv = func(string) string { return "1" }
	token, err := m.Claim(ctx, takeoverOwner, takeoverTicket, takeoverWorkflow, takeoverModel)
	if err != nil {
		t.Fatalf("seed claim: %v", err)
	}
	if err := m.Start(ctx, takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("seed start: %v", err)
	}
	seedStartIntent(t, eng, "premise-run", "claude")
	seedPendingPremiseRow(t, eng, "premise-run", rowText)
	time.Sleep(2200 * time.Millisecond) // the 1 s lease ages past its limit + the stamp window

	seam := &premiseShAgent{A: &agent.Agent{Runner: agent.Native{Stderr: io.Discard}}}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: "premise-run"}),
		WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	c.Now = takeoverClock(30 * time.Second)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := strings.Join(runIDsOf(rep.Taken), ","); got != "premise-run" {
		t.Fatalf("taken = %v, want premise-run (%s)", got, joinReport(rep))
	}

	// The mask is gone: the re-spawn carried no premise and no frame of the
	// caller's — the renderer is the adapter's, from the host's spec.
	req := seam.lastStart()
	if req.Premise != "" {
		t.Errorf("the takeover spawn carried premise %q, want none (the row carries the text)",
			req.Premise)
	}
	if req.PremiseFrame == nil {
		t.Fatal("the takeover spawn carries no premise frame renderer: the pending row " +
			"cannot be performed and would close undelivered")
	}

	// The row's text reached the re-spawned child as its first turn, and the
	// run closed on it.
	deadline := time.Now().Add(15 * time.Second)
	for {
		st, err := eng.RunState(context.Background(), "premise-run")
		if err != nil {
			t.Fatal(err)
		}
		if st.Name() == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the re-adoption never closed the run, last state %q", st.Name())
		}
		time.Sleep(25 * time.Millisecond)
	}
	raw, err := os.ReadFile(premise)
	if err != nil {
		t.Fatalf("premise output: %v", err)
	}
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatalf("premise frame is not JSON: %v (%q)", err, raw)
	}
	if len(frame.Message.Content) != 1 || frame.Message.Content[0].Text != rowText {
		t.Errorf("first frame = %q, want the journaled premise %q", raw, rowText)
	}

	// One pair, closed delivered:true, naming one attempt in both halves.
	if n, o := premiseFrameRows(t, eng, "premise-run"); n != 1 || o != 1 {
		t.Errorf("agent.premise rows = %d intents, %d outcomes, want the seeded pair closed",
			n, o)
	}
	intent, outcome := premisePairPayload(t, eng, "premise-run")
	var ih, oh struct {
		Premise   string `json:"premise"`
		Attempt   int    `json:"attempt"`
		Delivered *bool  `json:"delivered"`
	}
	if json.Unmarshal(intent, &ih) != nil || json.Unmarshal(outcome, &oh) != nil {
		t.Fatalf("premise pair is not the payload shape: intent %s, outcome %s", intent, outcome)
	}
	if ih.Premise != rowText {
		t.Errorf("the intent row carries %q, want the seeded text", ih.Premise)
	}
	if oh.Delivered == nil || !*oh.Delivered {
		t.Errorf("outcome %s does not close the delivery", outcome)
	}
	if ih.Attempt != oh.Attempt {
		t.Errorf("the pair names attempt %d (intent) / %d (outcome), want one attempt",
			ih.Attempt, oh.Attempt)
	}
}

// AC4: a correction sent through the Chief reaches the running session at
// its next step boundary and does not interrupt a turn — the C6 steer path
// end-to-end on a live run: route → run → correction → the host frame the
// child consumed.
func TestCorrectionRidesTheSteerPathEndToEnd(t *testing.T) {
	// Real-child supervision: the wide stall limit keeps a loaded runner from
	// racing newEngine's 1 s limit into a stall answer on the correction
	// (newEngineWideStall, the SPEC-044 ### CDT-656 AC A class).
	eng := newEngineWideStall(t)
	out := filepath.Join(t.TempDir(), "steered.txt")
	premise := filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT650_TEST_STEER_OUT", out)
	t.Setenv("CDT650_TEST_PREMISE_OUT", premise)

	ad := &hostadapter.Adapter{Agent: &shAgent{A: &agent.Agent{
		Runner: agent.Native{Stderr: io.Discard}}}}
	tickets := &fakeTickets{slug: "run-steer"}
	c := NewWithAdapter(eng, ad, WithTickets(tickets), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second

	const premiseText = "the defect premise"
	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "Steer me", Text: premiseText,
		Host: hostadapter.HostOmp})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	// The run runs and its runner is recorded before the correction is
	// handed over: the delivery waits for the boundary, it never interrupts
	// a turn.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if isRunning(t, eng, res.RunID) && runReady(res.RunID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}
	const message = "Steer: include the exact token STEER-RECEIVED-47 in your final reply."
	if err := c.Correct(context.Background(), CorrectRequest{
		RunID: res.RunID, Message: message}); err != nil {
		t.Fatalf("correct: %v", err)
	}

	// The child consumed the frame and exited; the agent completed the run.
	deadline = time.Now().Add(10 * time.Second)
	for {
		st, err := eng.RunState(context.Background(), res.RunID)
		if err == nil && st.IsTerminal() && st.Status == journal.StatusCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never completed")
		}
		time.Sleep(25 * time.Millisecond)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("steered output: %v", err)
	}
	var frame struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatalf("delivered frame is not JSON: %v (%q)", err, raw)
	}
	if frame.Type != "steer" || frame.Message != message {
		t.Errorf("delivered frame = %q, want the omp steer frame", raw)
	}

	// CDT-665 and CDT-952: after the launch get_state, the route's premise rode
	// the prompt frame and the correction rode the following steer frame.
	praw, err := os.ReadFile(premise)
	if err != nil {
		t.Fatalf("premise output: %v", err)
	}
	var pframe struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(praw, &pframe); err != nil {
		t.Fatalf("premise frame is not JSON: %v (%q)", err, praw)
	}
	if pframe.Type != "prompt" || pframe.Message != premiseText {
		t.Errorf("premise frame = %q, want the omp prompt carrying %q", praw, premiseText)
	}
	if n, o := premiseFrameRows(t, eng, res.RunID); n != 1 || o != 1 {
		t.Errorf("agent.premise rows = %d intents, %d outcomes, want one closed pair", n, o)
	}

	// The route added no event kind and no run state: every row the run
	// carries is one of the machine's closed kinds (CDT-642).
	rows, err := eng.Events(context.Background(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("the run carried no journal rows")
	}
	known := map[journal.Kind]bool{}
	for _, k := range journal.AllKinds {
		known[k] = true
	}
	for _, e := range rows {
		if !known[e.Kind] {
			t.Errorf("row kind %q is not a machine event kind", e.Kind)
		}
	}
}

// runReady reports whether the run has a recorded runner process: the
// handover the steer verb needs before it can record an intent.
func runReady(runID string) bool {
	raw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "runs", "agent", runID+".pid"))
	if err != nil {
		return false
	}
	var rec struct {
		RunnerPID int `json:"runner_pid"`
	}
	return json.Unmarshal(raw, &rec) == nil && rec.RunnerPID > 0
}

// isRunning reports whether a run's replayed state is running.
func isRunning(t *testing.T, eng *journal.Engine, runID string) bool {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		return false
	}
	return st.Status == journal.StatusRunning
}

// ---------------------------------------------------------------------------
// SPEC-044 CDT-695 — the session id a correction addresses (AC4–AC7)
// ---------------------------------------------------------------------------

// grokSeamSessionID is the session id the Grok seam's session/new response
// names — the id the node agent journals as the run's agent.session row
// (CDT-661 AC1) and the id a correction has to address.
const grokSeamSessionID = "01a20e68-d7e1-4cd0-9eb8-915deef00695"

// acpHandshakeDrain is the client half of the ACP transport the node agent
// writes before the session opens — initialize, notifications/initialized,
// session/new (CDT-679 AC1). The Grok child reads these three frames first.
// Each read ends the fake host on stdin EOF (`|| exit 0`, SPEC-061 AC1): a
// client that closed its stdin must not leave the session shell blocked
// forever on a read that will never arrive.
const acpHandshakeDrain = `read a || exit 0; read b || exit 0; read c || exit 0; `

// The two frames probe P-GK-PREMISE pins on a live Grok session (SPEC-044
// ### CDT-884 AC1/AC2): MCP init completed, then the `session_info_update` witness
// that begins a model turn. The premise's first prompt rides the first and its
// pair closes delivered on the second, so every seam here that reads a premise
// answers with both, in the recording's order.
const (
	cdt884MCPInitFrame = `{"jsonrpc":"2.0","method":"_x.ai/mcp_initialized","params":` +
		`{"sessionId":"` + grokSeamSessionID + `","mcpToolCount":74,"elapsedMs":530}}`
	cdt884TurnBeginFrame = `{"jsonrpc":"2.0","method":"session/update","params":` +
		`{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"session_info_update"}}}`
)

// acpMCPInitAnswer / acpTurnBeginAnswer print those two frames, one printf each.
const (
	acpMCPInitAnswer   = `printf '%s\n' '` + cdt884MCPInitFrame + `'; `
	acpTurnBeginAnswer = `printf '%s\n' '` + cdt884TurnBeginFrame + `'; `
)

// grokSteerSeamScript is the Grok twin of steerSeamScript: handshake, the
// session/new response that names the session, the premise frame into
// $CDT650_TEST_PREMISE_OUT, then the steer frame into
// $CDT650_TEST_STEER_OUT. The emitter is the running session taking tools —
// SPEC-044 ### CDT-828 AC1 injects a correction at the next tool boundary, so
// a Grok session that streams no tool frame is never handed one.
const grokSteerSeamScript = acpHandshakeDrain +
	`printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"sessionId":"` + grokSeamSessionID + `"}}'; ` +
	acpMCPInitAnswer +
	`( while :; do printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{` +
	`"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"tool_call"}}}'; ` +
	`sleep 0.2; done ) & ` +
	`read p; printf '%s\n' "$p" >> "$CDT650_TEST_PREMISE_OUT"; ` +
	acpTurnBeginAnswer +
	`read s; printf '%s' "$s" > "$CDT650_TEST_STEER_OUT"`

// grokNoSessionSeamScript is the pre-capture window: the child answers no
// frame that names a session id, so the premise frame — which addresses one
// session — never renders and the run keeps running.
const grokNoSessionSeamScript = acpHandshakeDrain + `read p`

// grokShAgent is the Grok ACP seam of the CDT-695 proofs: real supervision of
// a child that speaks the ACP client half, so the frame under test is the one
// the session consumed. sessionFrame=false is the pre-capture window.
type grokShAgent struct {
	A            *agent.Agent
	sessionFrame bool
}

func (s *grokShAgent) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	script := grokNoSessionSeamScript
	if s.sessionFrame {
		script = grokSteerSeamScript
	}
	req.Command, req.Args = "sh", []string{"-c", script}
	return s.A.SuperviseWithRunner(ctx, eng, req, agent.Native{Stdout: sessionOut})
}

func (s *grokShAgent) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return s.A.Stop(ctx, eng, runID, grace)
}

func (s *grokShAgent) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	return s.A.Steer(ctx, eng, runID, message)
}

func (s *grokShAgent) Status(ctx context.Context, eng *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return s.A.Status(ctx, eng, runID)
}

// grokSeamRun is the AC5/AC7 harness: a live Grok run on the ACP seam, and a
// second chief over the same journal that holds no record of it — the
// restarted chief whose only session-id source is the journal. It returns the
// journal, both chiefs, and the files the child writes the steer frame and the
// premise frame to.
func grokSeamRun(t *testing.T, runID string, sessionFrame bool) (
	eng *journal.Engine, live, restarted *Chief, steerOut, premiseOut string) {
	t.Helper()
	eng = newEngineWideStall(t)
	steerOut = filepath.Join(t.TempDir(), "steered.txt")
	premiseOut = filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT650_TEST_STEER_OUT", steerOut)
	t.Setenv("CDT650_TEST_PREMISE_OUT", premiseOut)

	// Each chief carries its own adapter and node-agent seam, as two chiefd
	// processes on one journal do.
	seam := func() *hostadapter.Adapter {
		return &hostadapter.Adapter{Agent: &grokShAgent{
			A:            &agent.Agent{Runner: agent.Native{Stderr: io.Discard}},
			sessionFrame: sessionFrame}}
	}
	live = NewWithAdapter(eng, seam(), WithTickets(&fakeTickets{slug: runID}),
		WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	live.StartWait = 10 * time.Second
	res, err := live.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "Steer the Grok run", Text: "the defect premise",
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
	// The agent journals the agent.session row when the child names the id,
	// after the claim row the route answered on. The pre-capture seam journals
	// none, so only the sessionFrame shape waits for one.
	if sessionFrame {
		awaitJournaledSession(t, live, runID)
	}
	restarted = NewWithAdapter(eng, seam(), WithTickets(&fakeTickets{slug: runID}),
		WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	return eng, live, restarted, steerOut, premiseOut
}

// grokPrompt is the encoded ACP session/prompt frame: params.sessionId is the
// field CDT-695 pins.
type grokPrompt struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	} `json:"params"`
}

// readGrokPrompt decodes the frame the Grok seam's child consumed.
func readGrokPrompt(t *testing.T, path string) grokPrompt {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("steered output: %v", err)
	}
	var frame grokPrompt
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatalf("delivered frame is not JSON: %v (%q)", err, raw)
	}
	return frame
}

// awaitJournaledSession waits for the seam's child to name its session id and
// returns the id the run journaled.
func awaitJournaledSession(t *testing.T, c *Chief, runID string) string {
	t.Helper()
	deadline := time.Now().Add(cdtTestLoadBound(10 * time.Second))
	for {
		id, err := c.takeoverSessionID(context.Background(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if id != "" {
			return id
		}
		if time.Now().After(deadline) {
			t.Fatal("the child never journaled a session id")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// awaitCompleted waits for the steered run to close: the seam's child exits
// after it consumes the steer frame, and the supervisor completes the run.
func awaitCompleted(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := eng.RunState(context.Background(), runID)
		if err == nil && st.IsTerminal() && st.Status == journal.StatusCompleted {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never completed")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// steerRows counts the run's agent.steer side-effect rows, split by half. The
// effect name is spelled out, as premiseFrameRows spells its own.
func steerRows(t *testing.T, eng *journal.Engine, runID string) (intents, outcomes int) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return apiCountEffect(rows, "agent.steer")
}

// assertNoSteerTrail pins the unjournaled half of the refusal: the steer verb
// never ran, so the run carries no agent.steer row of either half and no
// frame reached a seam.
func assertNoSteerTrail(t *testing.T, eng *journal.Engine, runID string, frames []string) {
	t.Helper()
	if n, o := steerRows(t, eng, runID); n != 0 || o != 0 {
		t.Errorf("agent.steer rows = %d intents, %d outcomes, want none "+
			"(the refusal lands before the verb appends its intent)", n, o)
	}
	if len(frames) != 0 {
		t.Errorf("the seam was handed frames %q, want none", frames)
	}
}

// AC5: the journaled agent.session row is the correction's session-id source
// for a run a restarted chief holds no record of. The proof is the frame the
// live session consumed, on the seam of
// TestCorrectionRidesTheSteerPathEndToEnd.
func TestCorrectionRidesTheJournaledSessionIDOnARestartedChief(t *testing.T) {
	const runID = "grok-journaled-steer"
	eng, live, restarted, steerOut, _ := grokSeamRun(t, runID, true)
	ctx := context.Background()

	// The restarted-chief path: no in-memory record, so the capture cannot be
	// the id's source.
	if _, ok := runRecordOf(restarted, runID); ok {
		t.Fatal("the restarted chief holds a record of the run: the journaled path is not proven")
	}
	journaled, err := restarted.takeoverSessionID(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if journaled != grokSeamSessionID {
		t.Fatalf("the journaled agent.session row names %q, want the captured id %q",
			journaled, grokSeamSessionID)
	}
	// The durable row is the live session's own id, read off the running run.
	ob, err := live.Adapter.Observe(ctx, eng, runID)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	if ob.SessionID != journaled {
		t.Errorf("the live capture names %q, want the journaled id %q", ob.SessionID, journaled)
	}

	// The seam's child is sh, so the run's start record names no host command;
	// the correction names the frame encoder the way a restarted chief does.
	const message = "Steer: name the journaled session, token STEER-695-JOURNAL."
	if err := restarted.Correct(ctx, CorrectRequest{
		RunID: runID, Message: message, Host: hostadapter.HostGrok}); err != nil {
		t.Fatalf("correct: %v", err)
	}
	awaitCompleted(t, eng, runID)

	frame := readGrokPrompt(t, steerOut)
	if frame.JSONRPC != "2.0" || frame.Method != "session/prompt" {
		t.Errorf("delivered frame = %+v, want the ACP session/prompt frame", frame)
	}
	if frame.Params.SessionID != journaled {
		t.Errorf("params.sessionId = %q, want the journaled id %q",
			frame.Params.SessionID, journaled)
	}
	if len(frame.Params.Prompt) != 1 || frame.Params.Prompt[0].Text != message {
		t.Errorf("prompt = %+v, want the correction %q", frame.Params.Prompt, message)
	}
}

// AC4 guard: a request-carried session_id is used verbatim, including when it
// differs from the journaled id.
func TestCorrectionUsesTheRequestSessionIDVerbatim(t *testing.T) {
	const runID = "grok-override-steer"
	const requestID = "override-9f3c-session-695"
	eng, _, restarted, steerOut, _ := grokSeamRun(t, runID, true)
	ctx := context.Background()

	journaled, err := restarted.takeoverSessionID(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if journaled == "" || journaled == requestID {
		t.Fatalf("the journaled id = %q, want an id the override differs from", journaled)
	}

	const message = "Steer: the request names the session, token STEER-695-OVERRIDE."
	if err := restarted.Correct(ctx, CorrectRequest{
		RunID: runID, Message: message, Host: hostadapter.HostGrok,
		SessionID: requestID}); err != nil {
		t.Fatalf("correct: %v", err)
	}
	awaitCompleted(t, eng, runID)

	frame := readGrokPrompt(t, steerOut)
	if frame.Params.SessionID != requestID {
		t.Errorf("params.sessionId = %q, want the request id %q unchanged (the journal names %q)",
			frame.Params.SessionID, requestID, journaled)
	}
	if len(frame.Params.Prompt) != 1 || frame.Params.Prompt[0].Text != message {
		t.Errorf("prompt = %+v, want the correction %q", frame.Params.Prompt, message)
	}
}

// AC6: a correction with no resolvable session id is a named refusal — the
// typed error, HTTP 409 through statusOf, and no agent.steer intent row.
func TestCorrectionWithoutASessionIDRefusesAsATypedConflict(t *testing.T) {
	const runID = "grok-no-session"
	eng := newEngine(t)
	seam := &fakeAgent{}
	c := newTestChief(t, eng, seam, &fakeTickets{slug: runID}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()

	res, err := c.Route(ctx, RouteRequest{
		Kind: "defect", Title: "No session to steer", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %q, want %q", res.RunID, runID)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !isRunning(t, eng, runID) {
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rec, ok := runRecordOf(c, runID); !ok || rec.Cap == nil || rec.Cap.SessionID() != "" {
		t.Fatal("the run is not the no-id shape: the chief holds a capture that names an id")
	}
	if id, err := c.takeoverSessionID(ctx, runID); err != nil || id != "" {
		t.Fatalf("the journal names session id %q (err %v), want no agent.session row", id, err)
	}

	err = c.Correct(ctx, CorrectRequest{RunID: runID, Message: "Steer me"})
	if !errors.Is(err, ErrNoSessionForSteer) {
		t.Fatalf("correct = %v, want ErrNoSessionForSteer", err)
	}
	if got := statusOf(err); got != http.StatusConflict {
		t.Errorf("statusOf = %d, want %d", got, http.StatusConflict)
	}
	if !strings.Contains(err.Error(), runID) ||
		!strings.Contains(err.Error(), string(hostadapter.HostGrok)) {
		t.Errorf("the refusal %q does not name both the run and the host", err)
	}

	// The same refusal over the API: 409 with the named error, not a frame.
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"Steer me"}`)
	if status != http.StatusConflict ||
		!strings.Contains(string(body), "no host session id to steer") {
		t.Errorf("POST corrections = %d %s, want 409 with the named refusal", status, body)
	}
	assertNoSteerTrail(t, eng, runID, seam.steered())
}

// AC7: the pre-capture window — a Grok run that has started and has printed no
// session id, and carries no agent.session row — gets the same named 409.
// Never an empty-session frame, never a journaled-delivered row.
func TestCorrectionRefusesInThePreCaptureWindow(t *testing.T) {
	const runID = "grok-pre-capture"
	eng, live, restarted, steerOut, premiseOut := grokSeamRun(t, runID, false)
	ctx := context.Background()

	// The window from both sides: the child printed nothing that names a
	// session, so the premise frame — which addresses one — never rendered; the
	// journal carries no agent.session row; and the live chief's record names
	// no id (it records the capture when the start verb returns, which for a
	// supervised run is when the session ends).
	rec, ok := runRecordOf(live, runID)
	if !ok {
		t.Fatal("the live chief holds no record of the run")
	}
	if rec.Cap != nil && rec.Cap.SessionID() != "" {
		t.Fatalf("the chief's capture names %q: the run is past the pre-capture window",
			rec.Cap.SessionID())
	}
	if id, err := restarted.takeoverSessionID(ctx, runID); err != nil || id != "" {
		t.Fatalf("the journal names session id %q (err %v), want no agent.session row", id, err)
	}
	if _, err := os.Stat(premiseOut); !os.IsNotExist(err) {
		t.Fatalf("the premise frame rendered (stat: %v): the run is past the pre-capture window",
			err)
	}

	err := restarted.Correct(ctx, CorrectRequest{
		RunID: runID, Message: "Steer me early", Host: hostadapter.HostGrok})
	if !errors.Is(err, ErrNoSessionForSteer) {
		t.Fatalf("correct = %v, want ErrNoSessionForSteer", err)
	}
	if got := statusOf(err); got != http.StatusConflict {
		t.Errorf("statusOf = %d, want %d", got, http.StatusConflict)
	}
	if _, err := os.Stat(steerOut); !os.IsNotExist(err) {
		t.Errorf("the session consumed a steer frame (stat: %v), want no frame at all", err)
	}
	assertNoSteerTrail(t, eng, runID, nil)
	if !isRunning(t, eng, runID) {
		t.Errorf("the run left the running state: the refusal refuses the correction, not the run")
	}
}

// parkSeamScript is the steer seam's parked child: session frame, launch
// get_state, premise frame, then it waits on the steer frame, writes it out, and lingers two
// seconds before its exit — long enough for the test to read the resumed
// run's state between the delivery and the close. The parked run streams its
// tool boundary, so the halt's stop leg reaches it (SPEC-044 ### CDT-882 AC4):
// the loop answers that frame and keeps waiting for the correction.
const parkSeamScript = `printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'; ` +
	ompBoundaryStream +
	`read l; read l; printf '%s\n' "$l" >> "$CDT650_TEST_PREMISE_OUT"; ` +
	`while IFS= read -r l || [ -n "$l" ]; do ` +
	`case "$l" in *'"type":"abort"'*) ` + ompAbortAnswer + `;; ` +
	`*) printf '%s' "$l" > "$CDT650_TEST_STEER_OUT"; break;; esac; done; sleep 2`

// SPEC-044 CDT-731 AC3/AC4: a correction on a run parked at
// halted:workflow_halt resumes before it steers — through the chief's route
// path the row order is run_halted, run_resumed, the steer intent, and the
// run stands running again while the parked session is still the one that
// hears the answer. The HaltReport the board reads carries the card question
// the park wrote — the gate and the bounded rationale beside the BC — and a
// halt that is no card's question carries neither.
func TestCorrectionResumesAParkedRunBeforeItSteers(t *testing.T) {
	eng := newEngineWideStall(t)
	out := filepath.Join(t.TempDir(), "steered.txt")
	premise := filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT650_TEST_STEER_OUT", out)
	t.Setenv("CDT650_TEST_PREMISE_OUT", premise)

	ad := &hostadapter.Adapter{Agent: &shAgent{A: &agent.Agent{
		Runner: agent.Native{Stderr: io.Discard}}, seam: parkSeamScript}}
	tickets := &fakeTickets{slug: "run-steer"}
	c := NewWithAdapter(eng, ad, WithTickets(tickets), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second

	const premiseText = "the defect premise"
	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "Answer me", Text: premiseText,
		Host: hostadapter.HostOmp})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if isRunning(t, eng, res.RunID) && runReady(res.RunID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run never started")
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Park: the card halt's run_halted row — the detail the park writes, the
	// question the board words (SPEC-044 CDT-731 AC4).
	const cause = "the last autopilot card of ticket run-steer is a halt: " +
		"bc=BC6 (terminal autopilot card) gate=ship-choice rationale=the ship gate is blocked"
	if err := parkOnTheCardQuestion(t, eng, res.RunID, cause); err != nil {
		t.Fatal(err)
	}
	if st := replayedState(t, eng, res.RunID); st.Name() != "halted:workflow_halt" {
		t.Fatalf("state after the park = %s, want halted:workflow_halt", st.Name())
	}

	// The board's halt report carries the card question the park wrote: the
	// gate and the bounded rationale beside the BC (AC4).
	rs, err := c.Run(context.Background(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if rs.Halt == nil || rs.Halt.Reason != run.ReasonWorkflowHalt {
		t.Fatalf("run halt report = %+v, want a workflow_halt", rs.Halt)
	}
	if rs.Halt.Gate != "ship-choice" || rs.Halt.Rationale != "the ship gate is blocked" {
		t.Errorf("halt report = gate %q rationale %q, want the card's question",
			rs.Halt.Gate, rs.Halt.Rationale)
	}
	halts, err := c.Halts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var row *HaltReport
	for i := range halts {
		if halts[i].RunID == res.RunID && halts[i].Reason == run.ReasonWorkflowHalt {
			row = &halts[i]
		}
	}
	if row == nil {
		t.Fatalf("halts = %+v, want the parked run's row", halts)
	}
	if row.Gate != "ship-choice" || row.Rationale != "the ship gate is blocked" {
		t.Errorf("halts row = gate %q rationale %q, want the card's question",
			row.Gate, row.Rationale)
	}

	const message = "the answer to the gate's question"
	if err := c.Correct(context.Background(), CorrectRequest{
		RunID: res.RunID, Message: message}); err != nil {
		t.Fatalf("correct: %v", err)
	}

	// The resume lands before the steer intent, and the state stands running
	// again before the live session has heard the frame.
	deadline = time.Now().Add(10 * time.Second)
	for {
		st := replayedState(t, eng, res.RunID)
		if st.Status == journal.StatusRunning {
			break
		}
		if st.IsTerminal() {
			t.Fatalf("the run ended at %s before the resume was observed running", st.Name())
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never resumed; state is %s", replayedState(t, eng, res.RunID).Name())
		}
		time.Sleep(25 * time.Millisecond)
	}
	assertTheResumeLeadsTheSteer(t, eng, res.RunID, 1)

	// The parked session is the one that hears the answer: the steer frame
	// the child consumed carries the correction's message.
	deadline = time.Now().Add(10 * time.Second)
	for {
		raw, err := os.ReadFile(out)
		if err == nil && len(raw) > 0 {
			var frame struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if json.Unmarshal(raw, &frame) != nil {
				t.Fatalf("delivered frame is not JSON: %q", raw)
			}
			if frame.Type != "steer" || frame.Message != message {
				t.Errorf("delivered frame = %q, want the omp steer frame with the correction", raw)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session never consumed the steer frame")
		}
		time.Sleep(25 * time.Millisecond)
	}

	// The child exits after the frame and the run completes: the resident
	// supervision loop kept reading from the resumed attempt.
	deadline = time.Now().Add(10 * time.Second)
	for {
		st := replayedState(t, eng, res.RunID)
		if st.IsTerminal() && st.Status == journal.StatusCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run never completed; state is %s", replayedState(t, eng, res.RunID).Name())
		}
		time.Sleep(25 * time.Millisecond)
	}

	// A halt whose row is no card's question carries neither field: the
	// question is the workflow halt's alone.
	op := run.New(eng, "CDT-731-op")
	opToken, err := op.Claim(context.Background(), "runner-op", "CDT-731-op", "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := op.Start(context.Background(), "runner-op", opToken, "sonnet"); err != nil {
		t.Fatal(err)
	}
	if err := op.Halt(context.Background(), "runner-op", opToken,
		run.ReasonOperatorHalt, "stopped by the operator (pid 4242)"); err != nil {
		t.Fatal(err)
	}
	ors, err := c.Run(context.Background(), "CDT-731-op")
	if err != nil {
		t.Fatal(err)
	}
	if ors.Halt == nil || ors.Halt.Reason != run.ReasonOperatorHalt {
		t.Fatalf("operator halt report = %+v, want halted:operator_halt", ors.Halt)
	}
	if ors.Halt.Gate != "" || ors.Halt.Rationale != "" {
		t.Errorf("operator halt report = gate %q rationale %q, want neither — "+
			"no card asked it a question", ors.Halt.Gate, ors.Halt.Rationale)
	}
}

// parkOnTheCardQuestion journals the card halt's run_halted row under the
// run's live lease — the state the correction meets. The ledger itself is the
// plugin's record; the park's row is the machine's.
func parkOnTheCardQuestion(t *testing.T, eng *journal.Engine, runID, detail string) error {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		return err
	}
	m := run.New(eng, runID)
	return m.Halt(context.Background(), st.Owner, st.Token, run.ReasonWorkflowHalt, detail)
}

// replayedState is the run's replayed state.
func replayedState(t *testing.T, eng *journal.Engine, runID string) *journal.State {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatalf("replay %s: %v", runID, err)
	}
	return st
}

// assertTheResumeLeadsTheSteer reads the run's journal and checks the resume
// door's order: every steer intent lands behind the run_resumed row that
// opened its attempt, one pair per correction.
func assertTheResumeLeadsTheSteer(t *testing.T, eng *journal.Engine, runID string, want int) {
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
		if eff.Effect == agent.EffectSteer {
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
