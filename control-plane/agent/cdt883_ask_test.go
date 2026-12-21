package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-059 ### CDT-883: a Grok ACP session that calls ask_user_question parks as
// an operator_ask halt carrying its question, the turn stays open, and the
// operator's answer is written as that request's response on the same session.
// Every proof rides the pinned probe P-GK-ASK-2 recording
// (hostadapter/testdata/grok-acp-ask-frames.jsonl): the fake session emits the
// host's own frames and the test asserts the client's own bytes.

// The recording's frame layout, in sed's 1-based numbering: the host's answers,
// the ask tool call, the question the host asked its client, the client's answer
// the probe recorded, and the three frames the host streamed after it.
const (
	askFrameInitializeAnswer   = 4
	askFrameSessionAnswer      = 5
	askFrameToolCall           = 7
	askFramePendingInteraction = 8
	askFrameToolCallUpdate     = 9
	askFrameAskRequest         = 10
	askFrameClientAnswer       = 11
	askFrameResolved           = 12
	askFrameCompleted          = 13
	askFrameTurnEnd            = 14
)

// askChildScript is the fake Grok ACP session: it takes the three handshake
// frames, answers with the recorded session id, streams the ask tool call and
// the question, then blocks on read until this client writes the answer — which
// it records — and streams the host's own tool result and the ended turn.
//
// Each frame goes out through its own sed process, whose exit flushes it: the
// question frame is 351 bytes and would sit in a shared buffer, and a question
// that never reaches the capture parks nothing.
//
// Every read ends the script on stdin EOF (`|| exit 0`, SPEC-061 AC1): a
// session whose client closed its stdin must not block forever on a read that
// will never arrive — the fake host ends on EOF, and the run's cleanup kills
// the process group whatever remains of the script.
func askChildScript() string {
	return `T="$CDT883_TEST_TRANSCRIPT"; R="$CDT883_TEST_READS"; : > "$R"
read a || exit 0; printf '%s\n' "$a" >> "$R"
read b || exit 0; printf '%s\n' "$b" >> "$R"
read c || exit 0; printf '%s\n' "$c" >> "$R"
sed -n '4p' "$T"; sed -n '5p' "$T"; sed -n '7p' "$T"; sed -n '8p' "$T"
sed -n '9p' "$T"; sed -n '10p' "$T"
read ans || exit 0; printf '%s\n' "$ans" >> "$R"
sed -n '12p' "$T"; sed -n '13p' "$T"; sed -n '14p' "$T"
sleep 30`
}

// askFixturePath is the pinned recording, read across the package boundary the
// way the CDT-679 fixture is: hostadapter owns the file and imports this
// package, so the recording is the one home of the probe's bytes for both lanes.
func askFixturePath() string {
	p, _ := filepath.Abs(filepath.Join("..", "hostadapter", "testdata",
		"grok-acp-ask-frames.jsonl"))
	return p
}

// askFixtureLines reads the pinned recording, and the env the fake child reads.
func askFixture(t *testing.T) []string {
	t.Helper()
	lines := fixtureLines(t, "grok-acp-ask-frames.jsonl")
	t.Setenv("CDT883_TEST_TRANSCRIPT", askFixturePath())
	return lines
}

// askCapture is the session capture of the production Grok ACP launch path for
// the ask channel: it reads the question the host asks its client and holds it
// open, closes it on the host's own `interaction_resolved` witness, and answers
// the halt-stop seam only once the question is answered.
// Divergence-expected copy, waived in the ticket's plan under ## Copy-extract:
// hostadapter.Capture owns the production reading (Capture.CapturedAsk and the
// ask-open guard in CapturedToolStop); hostadapter imports this package, so the
// real capture cannot be imported here. It reads the same frames the production
// decoder reads; the byte-for-byte proof of both is hostadapter's
// recorded-fixture suite (cdt883_ask_test.go).
type askCapture struct {
	*acpCapture
	mu   sync.Mutex
	line []byte

	// ask is the question the stream asked and askOpen reports the client has
	// not answered it. The open flag is the sentinel, never the request id: the
	// probe's ask carries id 0 (SPEC-044 CDT-854 review 2).
	ask     acpwire.AskRequest
	askOpen bool
	// toolOpen is the tool boundary the stream carried and the client has not
	// stopped; stops counts the cancel frames it wrote.
	toolOpen bool
	stops    int
}

func (c *askCapture) Write(p []byte) (int, error) {
	n, err := c.acpCapture.Write(p)
	c.mu.Lock()
	for _, b := range p {
		if b == '\n' {
			c.consumeLine()
			c.line = c.line[:0]
			continue
		}
		c.line = append(c.line, b)
	}
	c.mu.Unlock()
	return n, err
}

func (c *askCapture) consumeLine() {
	line := strings.TrimSpace(string(c.line))
	if line == "" || line[0] != '{' {
		return
	}
	if ask, ok := acpwire.AskRequestFrame(line); ok {
		c.ask, c.askOpen = ask, true
	}
	if id, ok := acpwire.AskResolvedToolCallID(line); ok {
		c.closedResolved(id, line)
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(line), &frame) == nil &&
		frame.Params.Update.SessionUpdate == "tool_call" {
		c.toolOpen = true
	}
}

// closedResolved closes the ask the host resolved and records the answer the
// armed request id drew — the witness that closes the steer pair `injected`,
// read off the stream the way the production capture reads it.
func (c *askCapture) closedResolved(toolCallID, line string) {
	if !c.askOpen || c.ask.ToolCallID != toolCallID {
		return
	}
	c.askOpen = false
	c.acpCapture.mu.Lock()
	defer c.acpCapture.mu.Unlock()
	if c.acpCapture.armed[c.ask.RequestID] {
		if c.acpCapture.answered == nil {
			c.acpCapture.answered = map[int]string{}
		}
		var frame struct {
			TS string `json:"ts"`
		}
		_ = json.Unmarshal([]byte(line), &frame)
		stamp := frame.TS
		if stamp == "" {
			stamp = journal.FormatTS(time.Now().UTC())
		}
		c.acpCapture.answered[c.ask.RequestID] = stamp
	}
}

// CapturedAsk is the agent's park reading: the question the host asked its
// client and has not been answered (SPEC-059 ### CDT-883 AC1).
func (c *askCapture) CapturedAsk() (acpwire.AskRequest, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ask, c.askOpen
}

// CapturedToolStop is the halt-stop seam with the ask's guard: while the
// question is open the turn the call runs in is the turn the operator's answer
// continues, so no `session/cancel` frame leaves the client (SPEC-059 ###
// CDT-883 AC1/AC4). Once the question is answered, the CDT-854 seam is the
// shipped one.
func (c *askCapture) CapturedToolStop(string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.askOpen || !c.toolOpen {
		return "", false
	}
	session := c.acpCapture.SessionID()
	if session == "" {
		return "", false
	}
	return `{"jsonrpc":"2.0","method":"session/cancel","params":` +
		`{"sessionId":"` + session + `"}}`, true
}

// NoteToolStopSent closes the boundary, so one call is stopped once.
func (c *askCapture) NoteToolStopSent() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.toolOpen = false
	c.stops++
}

func (c *askCapture) toolStops() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stops
}

// askRun is one supervised Grok ACP run whose session asked its operator a
// question: the journal engine, the agent, the sink, the file every frame the
// session received is recorded in, and the supervise channel.
type askRun struct {
	eng   *journal.Engine
	a     *Agent
	cap   *askCapture
	reads string
	done  <-chan error
}

// startAskRun supervises one run on the fake ask session and waits for its
// stream to carry the pinned question.
func startAskRun(t *testing.T, runID string) *askRun {
	t.Helper()
	askFixture(t)
	reads := filepath.Join(t.TempDir(), "reads.txt")
	t.Setenv("CDT883_TEST_READS", reads)
	cap := &askCapture{acpCapture: &acpCapture{}}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	req := startReq(runID, askChildScript())
	req.Ticket = runID
	req.Handshake = acpHandshakeFrames
	eng := newEngine(t)
	done := supervise(t, a, eng, req)
	r := &askRun{eng: eng, a: a, cap: cap, reads: reads, done: done}
	waitsFor(t, "the question on the stream", func() bool {
		_, ok := cap.CapturedAsk()
		return ok
	})
	waitsFor(t, "the park on the question", func() bool {
		st, err := eng.RunState(context.Background(), runID)
		return err == nil && st.Name() == "halted:operator_ask"
	})
	return r
}

// received reads every frame the fake session received, one per line.
func (r *askRun) received(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(r.reads)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// close stops the child and collects the supervision loop's verdict.
func (r *askRun) close(t *testing.T, runID string) {
	t.Helper()
	if err := r.a.Stop(context.Background(), r.eng, runID, 2*time.Second); err != nil {
		t.Errorf("stop the run: %v", err)
	}
	select {
	case err := <-r.done:
		if err != nil && !isContextDone(err) {
			t.Errorf("supervise err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the supervision loop did not close after the stop")
	}
}

// AC1/AC2/AC3: the question parks the run as an operator_ask halt that carries
// the question, its options, and the binding the answer echoes; nothing is
// written to the session in the meantime, and the operator's answer lands as the
// response frame to that request id on the same session — the pair closes
// injected, the turn continues, and no session/cancel frame leaves the client.
func TestTheAskParksTheRunAndTheOperatorAnswerContinuesTheSameSession(t *testing.T) {
	const runID = "CDT-883"
	lines := askFixture(t)
	r := startAskRun(t, runID)
	ctx := context.Background()

	st, err := r.eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Halts) != 1 {
		t.Fatalf("halt rows = %+v, want the one ask halt", st.Halts)
	}
	h := st.Halts[0]
	if h.Reason != run.ReasonOperatorAsk || h.Budget != 0 || h.Remaining != 0 {
		t.Fatalf("halt = %+v, want operator_ask with budget 0 and remaining 0", h)
	}
	ask, ok := acpwire.DecodeAskHaltDetail(h.Detail)
	if !ok {
		t.Fatalf("halt detail = %q, want the encoded ask", h.Detail)
	}
	if ask.RequestID != 0 || ask.ToolCallID == "" || ask.SessionID == "" {
		t.Errorf("halt ask = %+v, want the request, session, and tool-call binding", ask)
	}
	if len(ask.Questions) != 1 || ask.Questions[0].Question != "Red or blue?" {
		t.Fatalf("halt ask questions = %+v, want the probe's question, whole", ask.Questions)
	}
	opts := ask.Questions[0].Options
	if len(opts) != 2 || opts[0].Label != "Red" || opts[1].Label != "Blue" ||
		opts[0].Description != "the warm color" {
		t.Errorf("halt ask options = %+v, want both labels and descriptions, whole", opts)
	}
	if r.cap.SessionID() != ask.SessionID {
		t.Errorf("the session id the capture holds = %q, want the ask's own session %q",
			r.cap.SessionID(), ask.SessionID)
	}

	// AC3: the run answered nothing itself — the session has received the
	// handshake frames and no answer.
	if got := r.received(t); len(got) != acpClientFrameCount {
		t.Fatalf("the session received %d frames, want the %d handshake frames and nothing "+
			"else (the run never answers its own ask): %v",
			len(got), acpClientFrameCount, got)
	}
	if _, cancel := readSteerLinesNoFail(t, r, "session/cancel"); cancel {
		t.Fatal("a session/cancel frame reached the session while its question is parked")
	}

	// AC2: the operator's ruling. The frame is the pinned accepted-answer
	// response for the ask's own request id, rendered by the writer hostadapter
	// pins (TestTheAskAnswerFrameIsThePinnedAcceptedResponse); the agent's job
	// here is to deliver it and close the pair on the host's witness.
	if err := r.a.SteerFrame(ctx, r.eng, runID, "Red",
		func(int64) string { return lines[askFrameClientAnswer-1] }); err != nil {
		t.Fatalf("the operator's answer: %v", err)
	}
	waitsFor(t, "the answer reaching the session", func() bool {
		for _, l := range r.received(t) {
			if l == lines[askFrameClientAnswer-1] {
				return true
			}
		}
		return false
	})
	key := "agent:steer:" + runID + "#1"
	waitsFor(t, "the correction closing injected", func() bool {
		e, err := effectByKeyIfPresent(r.eng, runID, key)
		return err == nil && e.Effect == EffectSteer && !e.Pending()
	})
	e := effectByKey(t, r.eng, runID, key)
	if !strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Errorf("steer outcome %s, want delivered true on the host's own witness", e.Outcome)
	}
	if !strings.Contains(string(e.Intent), `"message":"Red"`) {
		t.Errorf("steer intent %s, want the operator's ruling, not its wire frame", e.Intent)
	}

	// The turn continued on the same session: the host streamed the tool result
	// and the ended turn, the ask is closed, and no cancel frame was written.
	waitsFor(t, "the session ending its turn", func() bool {
		return r.cap.acpCapture.TurnEnded()
	})
	if _, asked := r.cap.CapturedAsk(); asked {
		t.Error("the capture still reports the ask open after the answer")
	}
	if r.cap.toolStops() != 0 {
		t.Errorf("the client wrote %d stop frames, want none", r.cap.toolStops())
	}
	for _, l := range r.received(t) {
		if strings.Contains(l, "session/cancel") {
			t.Errorf("a session/cancel frame reached the session: %s", l)
		}
	}
	st, err = r.eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "running" {
		t.Errorf("state after the answer = %s, want the resumed run", st.Name())
	}
	if len(st.Halts) != 1 {
		t.Errorf("halt rows = %+v, want the ask's one row", st.Halts)
	}
	r.close(t, runID)
}

// readSteerLinesNoFail scans what the fake session received for a marker,
// without failing the test when the file has no lines yet.
func readSteerLinesNoFail(t *testing.T, r *askRun, marker string) ([]string, bool) {
	t.Helper()
	var out []string
	found := false
	for _, l := range r.received(t) {
		if strings.Contains(l, marker) {
			found = true
		}
		out = append(out, l)
	}
	return out, found
}

// effectByKeyIfPresent reads one effect pair off the replayed state by its
// idempotency key, and answers an error while the pair has no row yet — the
// reading a wait loop needs, where effectByKey's own failure is a test failure.
func effectByKeyIfPresent(eng *journal.Engine, runID, key string) (journal.RecordedEffect, error) {
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		return journal.RecordedEffect{}, err
	}
	for _, e := range st.Effects {
		if e.Key == key && e.Effect == EffectSteer {
			return e, nil
		}
	}
	return journal.RecordedEffect{}, errNoSteerRow
}

// errNoSteerRow names the wait loop's reading: the pair's intent row has not
// landed yet.
var errNoSteerRow = errors.New("agent: no steer row yet")

// AC4: a workflow halt that lands while the question is parked composes with it
// — the halt row lands, the park moves to the card, the turn is never cancelled
// and the ask stays unanswered — and the operator's answer afterwards still
// injects on the same session.
func TestAWorkflowHaltOnTheParkedAskKeepsTheQuestionOpen(t *testing.T) {
	const runID = "CDT-883-r2"
	lines := askFixture(t)
	r := startAskRun(t, runID)
	ctx := context.Background()

	writeCards(t, runID, cardLineTS(t, runID, "halt", `"BC6"`, 90, currentAttemptTS()))
	waitsFor(t, "the halt card's row", func() bool {
		st, err := r.eng.RunState(ctx, runID)
		return err == nil && st.Name() == "halted:workflow_halt"
	})

	st, err := r.eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Halts) != 2 || st.Halts[1].Reason != run.ReasonWorkflowHalt {
		t.Fatalf("halt rows = %+v, want the ask then the card's halt", st.Halts)
	}
	if st.Halts[0].Reason != run.ReasonOperatorAsk {
		t.Errorf("the run's first halt = %q, want the ask it parked on", st.Halts[0].Reason)
	}
	if _, asked := r.cap.CapturedAsk(); !asked {
		t.Error("the card's halt closed the parked question, want it open at the transport")
	}
	for _, l := range r.received(t) {
		if strings.Contains(l, "session/cancel") {
			t.Fatalf("the halt cancelled the parked ask's turn: %s", l)
		}
	}
	if r.cap.toolStops() != 0 {
		t.Errorf("the halt wrote %d stop frames, want none (no mid_turn_abort)",
			r.cap.toolStops())
	}

	// The answer the operator sends afterwards reaches the same session.
	if err := r.a.SteerFrame(ctx, r.eng, runID, "Blue",
		func(int64) string { return lines[askFrameClientAnswer-1] }); err != nil {
		t.Fatalf("the answer after the card's halt: %v", err)
	}
	waitsFor(t, "the answer reaching the session", func() bool {
		for _, l := range r.received(t) {
			if strings.Contains(l, `"answers"`) {
				return true
			}
		}
		return false
	})
	st, err = r.eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "running" {
		t.Errorf("state after the answer = %s, want the resumed run", st.Name())
	}
	for _, l := range r.received(t) {
		if strings.Contains(l, "session/cancel") {
			t.Errorf("the resumed turn was cancelled: %s", l)
		}
	}
	r.close(t, runID)
}

// askTickRunner is the runner registration of the tick test: the capture that
// holds the pinned question open, on a runner that starts no session.
type askTickRunner struct{ cap *askCapture }

func (askTickRunner) Name() RunnerType { return RunnerNative }

func (askTickRunner) Start(Spec) (Process, error) {
	return nil, errors.New("the tick test starts no session")
}

func (r askTickRunner) CapturedAsk() (acpwire.AskRequest, bool) { return r.cap.CapturedAsk() }

// AC2, the resume-before-write tick, driven through the verb: the operator's
// answer resumes the parked run at SteerFrame and its frame leaves at a later
// tick's boundary, so a supervision tick that reads the resumed state with the
// question still open at the transport must park nothing. Every leg calls the
// real verb — and the tick that lands inside the verb, between its resume row
// and its intent row, fires from the verb's own clock call, the exact production
// window. The verb marks the request id before the resume and binds the same id
// into the intent payload: the mark covers this loop's ticks, the bound row is
// the takeover's reading, and a queued correction with no binding suppresses
// nothing. The card park AC4 leaves behind is exercised from the verb too,
// where the park state is no longer the ask. Only when the pair closes and no
// answer stands does the live question park again.
func TestTheAnsweredAskLeavesTheOpenSetOnTheResumeTick(t *testing.T) {
	const runID = "CDT-883-tick"
	lines := askFixture(t)
	cap := &askCapture{acpCapture: &acpCapture{}}
	if _, err := cap.Write([]byte(lines[askFrameAskRequest-1] + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, ok := cap.CapturedAsk(); !ok {
		t.Fatal("the pinned question did not open on the capture")
	}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	a.registerRunner(runID, askTickRunner{cap: cap})
	eng := newEngine(t)
	ctx := context.Background()
	owner := a.owner()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	proc, err := nativeAgent().Runner.Start(Spec{Command: "sh", Args: []string{"-c", "sleep 30"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Stop(0) }()
	if err := writePIDFile(runID, proc.PID(), 999999); err != nil {
		t.Fatal(err)
	}

	// consumed rides the harness the way it rides the resident loop
	// (SPEC-044 CDT-814 AC2): the card the park consumed stays consumed across
	// the resume.
	var consumed parkConsumed
	ticks := func(n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			done, err := a.workflowEnd(ctx, m, token, runID, proc, nil, &consumed)
			if done || err != nil {
				t.Fatalf("workflowEnd tick = (%v, %v), want (false, nil)", done, err)
			}
		}
	}
	halts := func() int { return rowsByKind(t, eng, runID, journal.KindRunHalted) }
	answer := func(int64) string { return lines[askFrameClientAnswer-1] }

	// The mid-verb tick: the verb's seam runs between its resume row and its
	// intent row — the window where the run reads running, the question stands
	// open at the capture, and no steer row exists yet.
	armed := false
	a.steerResumeHook = func(string) {
		if !armed {
			return
		}
		armed = false
		if got := state(t, eng, runID).Name(); got != "running" {
			t.Errorf("mid-verb state = %s, want running — the seam stands in the verb's window", got)
		}
		if done, err := a.workflowEnd(ctx, m, token, runID, proc, nil, &consumed); done || err != nil {
			t.Errorf("the mid-verb tick = (%v, %v), want (false, nil)", done, err)
		}
	}

	// The question parks the run: the park leg is live on this harness.
	ticks(1)
	if got := state(t, eng, runID).Name(); got != "halted:operator_ask" {
		t.Fatalf("state = %s, want halted:operator_ask — the question parks the run", got)
	}
	if n := halts(); n != 1 {
		t.Fatalf("run_halted rows = %d, want the one ask halt", n)
	}

	// The answer verb, from the ask park, with a supervision tick landing in its
	// own resume-to-intent window: the mark the verb set before the resume keeps
	// the tick from parking the answered halt, and the verb completes.
	armed = true
	if err := a.SteerFrame(ctx, eng, runID, "Red", answer); err != nil {
		t.Fatalf("the answer verb from the ask park: %v", err)
	}
	if _, asked := cap.CapturedAsk(); !asked {
		t.Fatal("the question closed at the capture — the ticks must run with it open")
	}
	ticks(3)
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — the answered halt leaves the open set", got)
	}
	if n := halts(); n != 1 {
		t.Errorf("run_halted rows = %d, want the one ask halt — the resumed ask parks no second time", n)
	}

	// The takeover's reading: the mark is this supervision's memory, so the
	// journal's bound intent row is what a new loop sees.
	a.clearAskAnswered(runID)
	ticks(2)
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — the bound answer row is the takeover's reading", got)
	}

	// Close the answer's pair.
	p1, err := effectByKeyIfPresent(eng, runID, "agent:steer:"+runID+"#1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, p1.Seq, EffectSteer,
		map[string]any{"injected": true}); err != nil {
		t.Fatal(err)
	}

	// An unrelated queued correction is no answer: with no mark, the live
	// question parks its run on the next tick.
	if _, _, err := m.Intent(ctx, owner, token, "agent:steer:"+runID+"#2", EffectSteer,
		map[string]any{"message": "an unrelated ruling"}); err != nil {
		t.Fatal(err)
	}
	ticks(1)
	if got := state(t, eng, runID).Name(); got != "halted:operator_ask" {
		t.Errorf("state = %s, want halted:operator_ask — a correction bound to no ask answers no question", got)
	}
	if n := halts(); n != 2 {
		t.Errorf("run_halted rows = %d, want the ask halt and its re-park", n)
	}
	p2, err := effectByKeyIfPresent(eng, runID, "agent:steer:"+runID+"#2")
	if err != nil {
		t.Fatal(err)
	}
	// The re-parked run takes the operator's resume before the fake row's
	// outcome can land: an outcome row writes on a running attempt.
	if err := m.Resume(ctx, owner, token); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, p2.Seq, EffectSteer,
		map[string]any{"delivered": false}); err != nil {
		t.Fatal(err)
	}

	// AC4's state, from the verb: the workflow halt moves the park to the card
	// while the question stays open, and the answer verb resumes from a park
	// whose state is no longer the ask. The mid-verb tick must park nothing
	// here too.
	writeCards(t, runID, cardLineTS(t, runID, "halt", `"BC6"`, 90, currentAttemptTS()))
	for i := 0; i < 3 && state(t, eng, runID).Name() != "halted:workflow_halt"; i++ {
		ticks(1)
	}
	if got := state(t, eng, runID).Name(); got != "halted:workflow_halt" {
		t.Fatalf("state = %s, want halted:workflow_halt — the card moves the ask's park", got)
	}
	armed = true
	if err := a.SteerFrame(ctx, eng, runID, "Red", answer); err != nil {
		t.Fatalf("the answer verb from the card park: %v", err)
	}
	ticks(2)
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — the card-parked answer leaves the open set too", got)
	}
	if n := halts(); n != 3 {
		t.Errorf("run_halted rows = %d, want the ask, its re-park, and the card — no park from the answered card-park verb", n)
	}

	// The takeover's reading of the card-park verb's row, then the control: the
	// pair closes and no answer stands, so the question still open at the
	// transport parks its run once more — the guard is the answer's, not a dead
	// leg.
	a.clearAskAnswered(runID)
	ticks(2)
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — the card-park verb's bound row is the takeover's reading", got)
	}
	p3, err := effectByKeyIfPresent(eng, runID, "agent:steer:"+runID+"#3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, p3.Seq, EffectSteer,
		map[string]any{"injected": true}); err != nil {
		t.Fatal(err)
	}

	// The takeover's row order: the delivery leg writes several queued rulings
	// at one boundary, so an older unbound row can stand beside the answer's
	// bound row. With no local mark, the bound row deeper in the pending set
	// is the takeover's reading — the scan is not the oldest row's alone.
	if _, _, err := m.Intent(ctx, owner, token, "agent:steer:"+runID+"#4", EffectSteer,
		map[string]any{"message": "an older ruling"}); err != nil {
		t.Fatal(err)
	}
	boundAsk, asked := cap.CapturedAsk()
	if !asked {
		t.Fatal("the question closed at the capture — the bound row must bind a live ask")
	}
	p5, _, err := m.Intent(ctx, owner, token, "agent:steer:"+runID+"#5", EffectSteer,
		map[string]any{"message": "Red", "ask_request_id": boundAsk.RequestID})
	if err != nil {
		t.Fatal(err)
	}
	a.clearAskAnswered(runID)
	ticks(2)
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — the bound answer row behind an older ruling is the takeover's reading", got)
	}
	if n := halts(); n != 3 {
		t.Errorf("run_halted rows = %d, want the ask, the re-park, and the card — the answered halt leaves the open set", n)
	}
	if _, err := m.Outcome(ctx, owner, token, p5, EffectSteer,
		map[string]any{"injected": true}); err != nil {
		t.Fatal(err)
	}
	if p4, err := effectByKeyIfPresent(eng, runID, "agent:steer:"+runID+"#4"); err != nil {
		t.Fatal(err)
	} else if _, err := m.Outcome(ctx, owner, token, p4.Seq, EffectSteer,
		map[string]any{"delivered": false}); err != nil {
		t.Fatal(err)
	}

	a.clearAskAnswered(runID)
	ticks(1)
	if got := state(t, eng, runID).Name(); got != "halted:operator_ask" {
		t.Errorf("state = %s, want halted:operator_ask — the closed pair's question parks again", got)
	}
	if n := halts(); n != 4 {
		t.Errorf("run_halted rows = %d, want the ask, the re-park, the card, and the final re-park", n)
	}
}
