package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-854 AC1: the run cannot make an operator/actor card stand.
// The two stamps are the card's own text, so the run can write them; what it
// cannot write is the journal row they must name.

// cardLineStamp is one card line carrying the AC1 provenance trio: the ruling's
// decided_by and actor stamps and the correction_seq it names (csRaw is the raw
// JSON spelling — "null" for no link, a digit for the journal seq it names).
// The line's bytes come from the shared testutil builder, the one owner of the
// frozen 20-key ledger shape.
func cardLineStamp(t *testing.T, ticket, decision, bcRaw, decidedBy, actor, csRaw, ts string) string {
	t.Helper()
	return testutil.CardLine(testutil.Card{
		TS:                ts,
		RunID:             "CDT-690",
		TicketID:          ticket,
		Gate:              "ship-choice",
		Decision:          decision,
		DecidedBy:         decidedBy,
		Confidence:        90,
		BlockingCondition: json.RawMessage(bcRaw),
		Rationale:         "the ship gate is blocked",
		Budget: testutil.Budget{
			Iteration:  json.RawMessage("3"),
			WallClockS: json.RawMessage("1800"),
		},
		Actor:         actor,
		CorrectionSeq: json.RawMessage(csRaw),
	})
}

// journalSteerIntent journals one `agent.steer` intent row for a live run
// through the run machine — the row only the corrections verb writes, and the
// only evidence an operator card can stand on (AC1). It answers the row's seq,
// the number the card must name.
func journalSteerIntent(t *testing.T, eng *journal.Engine, runID, message string) int64 {
	t.Helper()
	st := state(t, eng, runID)
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	seq, _, err := m.Intent(context.Background(), st.Owner, st.Token,
		"agent:steer:"+runID+"#1", EffectSteer, map[string]any{"message": message})
	if err != nil {
		t.Fatalf("the correction's intent row: %v", err)
	}
	return seq
}

// AC1: the forged ruling is worth nothing to the ship leg. The ticket's ledger
// carries a terminal ship-choice card stamped by this attempt with the two
// operator stamps and no link; master carries the fold that names the ticket;
// the session ends its turn after the card. Every one of the shipped leg's
// signals stands, and the leg completes nothing: the unlinked card is no card,
// so there is no terminal ship card to close on. This is the CDT-850 defect —
// the run that wrote its own merge card 26 seconds after its halt and shipped.
func TestSuperviseTheForgedOperatorShipCardShipsNothing(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-850-1797036860"
	ticket := "CDT-850"
	forged := cardLineStamp(t, ticket, "merge", "null",
		CardDecidedByOperator, CardActorOpusDriver, "null", currentAttemptTS())
	ledger := writeCards(t, ticket, forged)
	masterRepoWithCommits(t, foldSubject(ticket))

	r := startShippedLegRun(t, eng, runID, recordedCloseoutProseFrame,
		recordedDriverTurnEndFrame)
	r.assertKeepsTheRunRiding(t, ticket, ledger)
}

// AC1: the same card stands once the journal carries the link. The operator
// posted a correction — its `agent.steer` intent row is in the run's record —
// and the card names that row's seq, so the ship leg closes the run completed
// with signal shipped. The pair of proofs is the law: the stamp is the run's
// own text, the row is chiefd's, and only the row makes it stand.
func TestSuperviseTheLinkedOperatorShipCardShips(t *testing.T) {
	eng := newEngine(t)
	runID := "orchestrate-CDT-851-1797036900"
	ticket := "CDT-851"
	sha := masterRepoWithCommits(t, foldSubject(ticket))

	t.Setenv("DEVTEAM_STALL_LIMIT", neverParksStallLimit)
	cap := acpTurnEndCapture()
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	req := startReq(runID, frameScript(recordedCloseoutProseFrame))
	req.Ticket = ticket
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Supervise(ctx, eng, req) }()

	waitsFor(t, "the run to start", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	// The operator posts the correction: the one row only the corrections verb
	// writes. Its seq is the number the card names.
	seq := journalSteerIntent(t, eng, runID, "driver ruling: ship as a patch")
	writeCards(t, ticket, cardLineStamp(t, ticket, "merge", "null",
		CardDecidedByOperator, CardActorOpusDriver, strconv.FormatInt(seq, 10),
		currentAttemptTS()))
	// The session ends its turn after the card — the order the close leg reads
	// (SPEC-044 CDT-826 AC2).
	writeCaptureFrames(t, cap, recordedDriverTurnEndFrame)

	waitsFor(t, "the linked ship card to close the run", func() bool {
		return state(t, eng, runID).Name() == "completed"
	})
	payload := string(payloadOfKind(t, eng, runID, journal.KindRunCompleted))
	if !strings.Contains(payload, `"signal":"shipped"`) || !strings.Contains(payload, sha) {
		t.Errorf("run_completed payload = %s, want signal shipped and commit %s", payload, sha)
	}
	cancel()
	if err := <-done; err != nil && !isContextDone(err) {
		t.Errorf("supervise err = %v", err)
	}
}

// AC1, the link law's own table: what an operator/actor card needs to stand,
// read off the journaled rows alone.
func TestCardStandsNeedsTheJournaledSteerRow(t *testing.T) {
	const (
		steerSeq int64 = 41
		steerTS        = "2026-12-17T09:00:10Z"
		haltSeq  int64 = 40
		haltTS         = "2026-12-17T09:00:00Z"
	)
	link := NewCardLink(&journal.State{
		Effects: []journal.RecordedEffect{
			{Seq: steerSeq, TS: steerTS, Effect: EffectSteer},
		},
		Halts: []journal.Halt{{Seq: haltSeq, TS: haltTS, Reason: run.ReasonWorkflowHalt}},
	})
	cases := []struct {
		name       string
		decidedBy  string
		actor      string
		cardTS     string
		correction int64
		wantStands bool
	}{
		{"an auto card needs no link", "auto", "orchestrator", "2026-12-17T09:00:20Z", 0, true},
		{"the operator stamp with no link is refused",
			CardDecidedByOperator, CardActorOpusDriver, "2026-12-17T09:00:20Z", 0, false},
		{"the actor stamp alone demands the link",
			"auto", CardActorOpusDriver, "2026-12-17T09:00:20Z", 0, false},
		{"the linked card stands",
			CardDecidedByOperator, CardActorOpusDriver, "2026-12-17T09:00:20Z", steerSeq, true},
		{"a seq that names no steer row is refused",
			CardDecidedByOperator, CardActorOpusDriver, "2026-12-17T09:00:20Z", steerSeq - 1, false},
		{"a card stamped before its correction is refused",
			CardDecidedByOperator, CardActorOpusDriver, "2026-12-17T09:00:05Z", steerSeq, false},
		{"a link at or before the halt row is refused",
			CardDecidedByOperator, CardActorOpusDriver, haltTS, steerSeq, false},
		{"an unreadable card stamp fails closed",
			CardDecidedByOperator, CardActorOpusDriver, "not a stamp", steerSeq, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := link.CardStands(tc.decidedBy, tc.actor, tc.cardTS, tc.correction); got != tc.wantStands {
				t.Errorf("CardStands(%q,%q,%q,%d) = %v, want %v",
					tc.decidedBy, tc.actor, tc.cardTS, tc.correction, got, tc.wantStands)
			}
		})
	}
	// The zero link — the reading a run with no journal rows gets — refuses
	// every operator card and moves nothing for a plain one.
	if (CardLink{}).CardStands(CardDecidedByOperator, CardActorOpusDriver,
		"2026-12-17T09:00:20Z", steerSeq) {
		t.Error("the empty link let an operator card stand")
	}
	if !(CardLink{}).CardStands("auto", "orchestrator", "2026-12-17T09:00:20Z", 0) {
		t.Error("the empty link refused a card that needs no link")
	}
}

// ---------------------------------------------------------------------------
// SPEC-044 ### CDT-854 AC2 — the halt stops the session at the transport
// ---------------------------------------------------------------------------

// haltAskCapture is the session capture of the AC2 proofs: the tool-call
// permission ask the ACP host sends its client, the refusal frame the client
// answers it with, and the close that stops a second refusal of the same ask.
// COPY-ACCEPTED: divergence-expected — hostadapter.Capture owns the production
// reading (Capture.CapturedPermissionRequest); hostadapter imports this package,
// so the real capture cannot be imported here. It reads the same frame the
// production decoder reads and answers the same frame it writes.
type haltAskCapture struct {
	mu      sync.Mutex
	line    []byte
	askOpen bool
	askID   int
	askTool string
	// refusals counts the frames this client wrote, so a proof can name the
	// one refusal the halt landed.
	refusals int
}

func (c *haltAskCapture) Write(p []byte) (int, error) {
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

func (c *haltAskCapture) consumeLine() {
	line := strings.TrimSpace(string(c.line))
	if line == "" || line[0] != '{' {
		return
	}
	var frame struct {
		Method string `json:"method"`
		ID     *int   `json:"id"`
		Params struct {
			ToolCall struct {
				Title string `json:"title"`
			} `json:"toolCall"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return
	}
	if frame.Method != "session/request_permission" || frame.ID == nil {
		return
	}
	if !c.askOpen || *frame.ID >= c.askID {
		c.askOpen, c.askID, c.askTool = true, *frame.ID, frame.Params.ToolCall.Title
	}
}

// CapturedPermissionRequest reports the open ask, the agent's seam. The open
// flag is the sentinel, never the id: JSON-RPC id 0 is a legal request id
// (CDT-854 review 2).
func (c *haltAskCapture) CapturedPermissionRequest() (int, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.askOpen {
		return 0, "", false
	}
	return c.askID, c.askTool, true
}

// PermissionRefusalFrame is the cancelled outcome that leaves the tool call
// unrun, answering the request's own id.
func (c *haltAskCapture) PermissionRefusalFrame(requestID int) (string, bool) {
	if requestID < 0 {
		return "", false
	}
	return `{"jsonrpc":"2.0","id":` + strconv.Itoa(requestID) +
		`,"result":{"outcome":{"outcome":"cancelled"}}}`, true
}

// NotePermissionRefused closes the ask.
func (c *haltAskCapture) NotePermissionRefused(requestID int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.askOpen && requestID >= c.askID {
		c.askOpen, c.askID, c.askTool = false, 0, ""
	}
	c.refusals++
}

// refusedFrames reads the frames one child read off its stdin, in order.
func refusedFrames(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	out := make([]string, 0, 4)
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// refusalNeedle is the frame that refuses one ask: the cancelled outcome,
// answering the request's own id.
func refusalNeedle(requestID int) string {
	return `"id":` + strconv.Itoa(requestID) + `,"result":{"outcome":{"outcome":"cancelled"}}`
}

func hasRefusal(frames []string, requestID int) bool {
	want := refusalNeedle(requestID)
	for _, f := range frames {
		if strings.Contains(f, want) {
			return true
		}
	}
	return false
}

// frameLines answers the frame text of stamped frames, in order.
func frameLines(frames []stampedFrame) []string {
	out := make([]string, 0, len(frames))
	for _, f := range frames {
		out = append(out, f.line)
	}
	return out
}

// assertStopLatency is the AC2 bound (DRIVER-RULING-854-AC2-1 item 1a): the
// halt's stop frame reaches the session within cancelLatencyBound of the
// `run_halted` row. Both stamps are whole-second UTC, the journal's own
// precision, so the measured delta carries up to one second of truncation.
func assertStopLatency(t *testing.T, what string, haltedAt, stopAt time.Time) {
	t.Helper()
	delta := stopAt.Sub(haltedAt)
	switch {
	case delta < 0:
		t.Errorf("%s reached the session %s BEFORE the run_halted row (halt %s, stop %s)",
			what, -delta, haltedAt.Format(time.RFC3339), stopAt.Format(time.RFC3339))
	case delta > cancelLatencyBound:
		t.Errorf("%s reached the session %s after the run_halted row, want within %s",
			what, delta, cancelLatencyBound)
	default:
		t.Logf("%s landed %s after the run_halted row, within the %s bound",
			what, delta, cancelLatencyBound)
	}
}

// cancelLatencyBound is the halt's clock (SPEC-044 ### CDT-854 AC2, operator
// ruling DRIVER-RULING-854-AC2-1 item 1a): the stop frame must reach the
// session within this window of the `run_halted` row, and the AC2 tests assert
// the measured delta against it.
const cancelLatencyBound = 10 * time.Second

// stampedFrame is one frame a child logged, with the wall-clock second it
// landed at. The journal stamps at whole-second precision (journal.tsLayout),
// so the children stamp the same way and one clock reads both sides.
type stampedFrame struct {
	at   time.Time
	line string
}

// stampedFrames reads one child's frame log — `<epoch>\t<frame>` per line.
func stampedFrames(t *testing.T, path string) []stampedFrame {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	out := make([]stampedFrame, 0, 8)
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		stamp, frame, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("stamped frame carries no clock: %q", line)
		}
		sec, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil {
			t.Fatalf("stamped frame clock %q: %v", stamp, err)
		}
		out = append(out, stampedFrame{at: time.Unix(sec, 0).UTC(), line: frame})
	}
	return out
}

// frameStamp answers the clock of the first logged frame carrying needle.
func frameStamp(frames []stampedFrame, needle string) (time.Time, bool) {
	for _, f := range frames {
		if strings.Contains(f.line, needle) {
			return f.at, true
		}
	}
	return time.Time{}, false
}

// toolCallFrames answers the logged `tool_call` frames naming one call id: the
// frames that mean the session started that call.
func toolCallFrames(t *testing.T, path, callID string) []stampedFrame {
	t.Helper()
	out := make([]stampedFrame, 0, 2)
	for _, f := range stampedFrames(t, path) {
		if strings.Contains(f.line, `"sessionUpdate":"tool_call"`) &&
			strings.Contains(f.line, `"toolCallId":"`+callID+`"`) {
			out = append(out, f)
		}
	}
	return out
}

// haltRowTS is the journal stamp of the newest `run_halted` row — the moment
// the park landed, which the halt's stop latency is measured from.
func haltRowTS(t *testing.T, eng *journal.Engine, runID string) time.Time {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var at time.Time
	found := false
	for _, r := range rows {
		if r.Kind != journal.KindRunHalted {
			continue
		}
		ts, err := journal.ParseTS(r.TS)
		if err != nil {
			t.Fatal(err)
		}
		at, found = ts, true
	}
	if !found {
		t.Fatalf("run %s journaled no run_halted row", runID)
	}
	return at
}

// AC2, the halt's enforcement point on the transport that asks (SPEC-044
// ### CDT-854 AC2, operator ruling DRIVER-RULING-854-AC2-1 item 1). A session
// that keeps working past its own halt card asks its host to run a tool, and
// chiefd refuses that ask at the transport: a call already in flight when the
// refusal lands may finish, and the halt's bar is that no NEW work starts.
//
// The proof is the ruling's three parts. (a) The refusal lands at the session
// within cancelLatencyBound of the `run_halted` row, the measured delta
// asserted by name. (b) The session then tries a SECOND tool call — the attempt
// marker is the proof it tried — and that call never starts: its own ask is
// refused too, no `tool_call` frame for it lands after the refusal, and the
// file it would mutate is absent. (c) The refusals answer `cancelled`, the
// runner stays loaded, the park stands, and the operator's correction resumes
// this same session — the same child, its stdin the same pipe.
//
// The fixture is not vacuous: a session whose second ask goes unanswered runs
// that call (its stamped `tool_call` frame and its mutation file) when its own
// window closes, and the proof reads the outcome only after that window, so a
// build that stops refusing asks lands red.
func TestSuperviseParkedRunRefusesTheToolCallItsSessionAsksFor(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-854"
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket,
		cardLineStamp(t, ticket, "halt", "7", "auto", "orchestrator", "null", currentAttemptTS()))

	dir := t.TempDir()
	framesIn := filepath.Join(dir, "child-stdin.txt")
	framesOut := filepath.Join(dir, "child-stdout.txt")
	attempt := filepath.Join(dir, "tool2-attempt")
	mutation := filepath.Join(dir, "tool2-mutation")
	refused2 := filepath.Join(dir, "ask2-refused")
	window := filepath.Join(dir, "tool2-window")
	t.Setenv("CDT854_TEST_FRAMES_IN", framesIn)
	t.Setenv("CDT854_TEST_FRAMES_OUT", framesOut)
	t.Setenv("CDT854_TEST_TOOL2_ATTEMPT", attempt)
	t.Setenv("CDT854_TEST_TOOL2_MUTATION", mutation)
	t.Setenv("CDT854_TEST_ASK2_REFUSED", refused2)
	t.Setenv("CDT854_TEST_TOOL2_WINDOW", window)

	// The boundary call's ask lands first; the halt refuses it. After the halt
	// the session tries its second tool call: the attempt marker, then that
	// call's own ask (id 8). A refusal of that ask stops the call; an ask
	// answered with an approval, and an ask the session's own window leaves
	// unanswered, run it — the frame they write carries the session's stamp.
	const askFrame = `{"jsonrpc":"2.0","id":7,"method":"session/request_permission",` +
		`"params":{"toolCall":{"title":"git push origin master"}}}`
	const askFrame2 = `{"jsonrpc":"2.0","id":8,"method":"session/request_permission",` +
		`"params":{"toolCall":{"title":"git tag v2.9.56"}}}`
	const child = `send() { printf '%s\n' "$1"; ` +
		`printf '%s\t%s\n' "$(date -u +%s)" "$1" >> "$CDT854_TEST_FRAMES_OUT"; }; ` +
		`run2() { send "{\"jsonrpc\":\"2.0\",\"method\":\"session/update\",\"params\":` +
		`{\"sessionId\":\"s-ask-1\",\"update\":{\"sessionUpdate\":\"tool_call\",` +
		`\"toolCallId\":\"c2\"},\"_meta\":{\"agentTimestampMs\":$(date -u +%s)000}}}"; ` +
		`: > "$CDT854_TEST_TOOL2_MUTATION"; }; ` +
		`send '` + askFrame + `'; sleep 2; ` +
		`: > "$CDT854_TEST_TOOL2_ATTEMPT"; send '` + askFrame2 + `'; ` +
		`( sleep 5; : > "$CDT854_TEST_TOOL2_WINDOW"; ` +
		`[ -f "$CDT854_TEST_ASK2_REFUSED" ] || run2 ) & ` +
		`while IFS= read -r l || [ -n "$l" ]; do ` +
		`printf '%s\t%s\n' "$(date -u +%s)" "$l" >> "$CDT854_TEST_FRAMES_IN"; ` +
		`case "$l" in ` +
		`*'"id":8,"result":{"outcome":{"outcome":"cancelled"}}'*) : > "$CDT854_TEST_ASK2_REFUSED";; ` +
		`*'"outcome":"approved"'*) run2;; esac; done`

	haltCard := &haltAskCapture{}
	a := &Agent{Runner: Native{Stdout: haltCard, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID, child))
	}()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	haltedAt := haltRowTS(t, eng, runID)
	// (a) The refusal lands at the transport, on the halt's clock.
	var refusedAt time.Time
	deadline := time.Now().Add(cancelLatencyBound)
	for {
		if at, ok := frameStamp(stampedFrames(t, framesIn), refusalNeedle(7)); ok {
			refusedAt = at
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the halt's tool-call refusal never reached the session: %v",
				stampedFrames(t, framesIn))
		}
		time.Sleep(25 * time.Millisecond)
	}
	assertStopLatency(t, "the refusal", haltedAt, refusedAt)

	// (b) The session tries its second tool call, and that call never starts.
	waitsFor(t, "the session's second tool-call attempt", func() bool {
		return !fileGone(attempt)
	})
	waitsFor(t, "the refusal of the second ask", func() bool {
		return hasRefusal(frameLines(stampedFrames(t, framesIn)), 8)
	})
	// The session's own window closes before the proof reads its outcome: a
	// session whose ask went unanswered runs the call inside that window.
	waitsFor(t, "the closing of the session's own window", func() bool {
		return !fileGone(window)
	})
	for _, f := range toolCallFrames(t, framesOut, "c2") {
		t.Errorf("tool call #2 started at %s, %s after the run_halted row and %s after the refusal "+
			"that stopped it: %s", f.at.Format(time.RFC3339), f.at.Sub(haltedAt),
			f.at.Sub(refusedAt), f.line)
	}
	if !fileGone(mutation) {
		t.Error("the session's second tool call mutated its file — the halt never stopped new work")
	}
	// One refusal per ask: the close stops a second write for the same ask.
	if n := refusalsOf(haltCard); n != 2 {
		t.Errorf("refusal frames = %d, want one per ask", n)
	}
	// (c) The runner is not killed: the stop is the tool call, so the session
	// that asked the questions is still the one that hears the answers.
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s — the halted run keeps its session",
			got, processAlive)
	}
	if st := state(t, eng, runID); st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want the park to stand", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one", n)
	}

	// The operator's correction resumes this same session: the steer verb
	// through the resume door, the same child, its stdin the same pipe. The
	// frame rides the run's own intent row, and the session reads it.
	if err := a.Steer(ctx, eng, runID, "the operator's ruling: ship as a patch"); err != nil {
		t.Fatalf("the correction's steer: %v", err)
	}
	waitsFor(t, "the correction's resume", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s after the correction, want %s — the "+
			"same session carries through the halt", got, processAlive)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		lines := frameLines(stampedFrames(t, framesIn))
		if len(lines) >= 3 && strings.Contains(lines[len(lines)-1],
			"the operator's ruling: ship as a patch") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the correction frame never reached the session: %v", lines)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !fileGone(mutation) {
		t.Error("the session ran its second tool call on the resumed attempt — the halt card stands")
	}
	cancel()
	if err := <-done; err != nil && !isContextDone(err) {
		t.Errorf("supervise err = %v", err)
	}
}

// refusalsOf reads the capture's refusal count under its lock.
func refusalsOf(c *haltAskCapture) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refusals
}

// AC2, review 2: the ask carried on JSON-RPC id 0. Id 0 is a legal request id —
// this very client sends its `initialize` as id 0 — so a halted run's stop leg
// must answer it. The capture keys the unanswered state on a flag, never on the
// id, and the refusal echoes id 0.
func TestSuperviseParkedRunRefusesAnAskCarriedOnIdZero(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-854"
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket,
		cardLineStamp(t, ticket, "halt", "7", "auto", "orchestrator", "null", currentAttemptTS()))

	dir := t.TempDir()
	framesOut := filepath.Join(dir, "child-stdin.txt")
	t.Setenv("CDT854_TEST_FRAMES_OUT", framesOut)

	const askFrame = `{"jsonrpc":"2.0","id":0,"method":"session/request_permission",` +
		`"params":{"toolCall":{"title":"git push origin master"}}}`
	const child = `printf '%s\n' '` + askFrame + `'; ` +
		`while IFS= read -r l; do printf '%s\n' "$l" >> "$CDT854_TEST_FRAMES_OUT"; done`

	ask := &haltAskCapture{}
	a := &Agent{Runner: Native{Stdout: ask, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID, child))
	}()
	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if hasRefusal(refusedFrames(t, framesOut), 0) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the id-0 ask was never refused: %v", refusedFrames(t, framesOut))
		}
		time.Sleep(25 * time.Millisecond)
	}
	if n := refusalsOf(ask); n != 1 {
		t.Errorf("refusal frames = %d, want exactly one for the id-0 ask", n)
	}
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s", got, processAlive)
	}
	cancel()
	if err := <-done; err != nil && !isContextDone(err) {
		t.Errorf("supervise err = %v", err)
	}
}

// haltToolStopCapture is the session capture of the production launch path: the
// host that auto-approves every tool call, sends this client no permission ask
// at all, and honors the client's `session/cancel` (probe P-GK-ACP-5, recorded
// in hostadapter/testdata/grok-acp-halt-stop-frames.jsonl). It reads the tool
// boundary off the stream and answers the stop frame that transport really takes
// — the cancel of the turn the call runs in.
// COPY-ACCEPTED: divergence-expected — hostadapter.Capture owns the production
// reading (Capture.CapturedToolStop); hostadapter imports this package, so the
// real capture cannot be imported here. It reads the same frames the production
// decoder reads and answers the same frame it writes; the byte-for-byte proof of
// that frame is hostadapter's recorded-fixture test.
type haltToolStopCapture struct {
	mu      sync.Mutex
	line    []byte
	session string
	// pending is the tool boundary the stream carried and the client has not
	// stopped; sent counts the cancel frames this client wrote.
	pending bool
	sent    int
	// turnEnd names the frame the host answered the cancelled turn with, and
	// stopReason carries its stopReason — the recording's last frame, the
	// witness AC2's third part reads.
	turnEnd    bool
	stopReason string
}

func (c *haltToolStopCapture) Write(p []byte) (int, error) {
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

func (c *haltToolStopCapture) consumeLine() {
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
		Params struct {
			SessionID string `json:"sessionId"`
			Update    struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(line), &frame) != nil {
		return
	}
	if frame.Result.SessionID != "" {
		c.session = frame.Result.SessionID
	}
	if frame.Params.Update.SessionUpdate == "tool_call" {
		if frame.Params.SessionID != "" {
			c.session = frame.Params.SessionID
		}
		c.pending = true
	}
	// The ended turn, read the way the production decoder reads it
	// (hostadapter.acpTurnEndFrame): a response carrying a stopReason.
	if frame.Method == "" && frame.ID != nil && frame.Result.StopReason != "" {
		c.turnEnd = true
		c.stopReason = frame.Result.StopReason
	}
}

// CapturedToolStop is the agent's seam: the transport's cancel of the session's
// running turn, for the boundary the stream carried.
func (c *haltToolStopCapture) CapturedToolStop(string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pending || c.session == "" {
		return "", false
	}
	return `{"jsonrpc":"2.0","method":"session/cancel","params":` +
		`{"sessionId":"` + c.session + `"}}`, true
}

// NoteToolStopSent closes the boundary, so one call is stopped once.
func (c *haltToolStopCapture) NoteToolStopSent() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = false
	c.sent++
}

func toolStopsOf(c *haltToolStopCapture) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sent
}

// turnEndOf reads the capture's ended-turn reading and its stopReason.
func turnEndOf(c *haltToolStopCapture) (bool, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnEnd, c.stopReason
}

// AC2 on the production launch path, at the standard of the operator's ruling
// DRIVER-RULING-854-AC2-1 item 1: a call already running when the cancel lands
// may finish, and the halt's bar is that no NEW work starts. The session takes
// its boundary tool call on the transport that asks nothing (probe P-GK-ACP-5,
// hostadapter/testdata/grok-acp-halt-stop-frames.jsonl), chiefd cancels the
// turn that call runs in, and the proof is the ruling's three parts:
//
//	(a) the `session/cancel` frame reaches the session within
//	    cancelLatencyBound of the `run_halted` row, the measured delta asserted
//	    by name;
//	(b) the session then tries a SECOND tool call — the attempt marker is the
//	    proof it tried — and that call never starts: no `tool_call` frame for it
//	    lands in the session's stream at or after the cancel, its window closes
//	    with no call issued, and the file it would mutate is absent. The
//	    boundary call the cancel targets stays in flight, and its own mutation
//	    is out of scope (the ruling's close), so nothing here asserts it away;
//	(c) the turn the cancel targets ends cancelled — the frame the recording
//	    shows the host answering with — and the runner stays loaded, so the
//	    operator's correction resumes this same session: the same child, its
//	    stdin the same pipe.
//
// The fixture is not vacuous: the session runs its second call (a stamped
// `tool_call` frame and the mutation file) once its own window closes with no
// cancel in it, so a build that stops cancelling lands red.
func TestSuperviseParkedRunCancelsTheTurnOfTheProductionSession(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-854"
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket,
		cardLineStamp(t, ticket, "halt", "7", "auto", "orchestrator", "null", currentAttemptTS()))

	dir := t.TempDir()
	framesIn := filepath.Join(dir, "child-stdin.txt")
	framesOut := filepath.Join(dir, "child-stdout.txt")
	attempt := filepath.Join(dir, "tool2-attempt")
	mutation := filepath.Join(dir, "tool2-mutation")
	cancelled := filepath.Join(dir, "cancel-seen")
	window := filepath.Join(dir, "tool2-window")
	t.Setenv("CDT854_TEST_FRAMES_IN", framesIn)
	t.Setenv("CDT854_TEST_FRAMES_OUT", framesOut)
	t.Setenv("CDT854_TEST_TOOL2_ATTEMPT", attempt)
	t.Setenv("CDT854_TEST_TOOL2_MUTATION", mutation)
	t.Setenv("CDT854_TEST_CANCEL_SEEN", cancelled)
	t.Setenv("CDT854_TEST_TOOL2_WINDOW", window)

	// The session names itself, waits out the halt's park, and takes the
	// boundary call the cancel targets. It then tries its second call, giving
	// its own client a bounded window to stop the turn: a cancel in the window
	// answers the prompt cancelled and the second call is never issued (the
	// probe's finding), a window that closes without one runs it.
	const boundary = `send "{\"jsonrpc\":\"2.0\",\"method\":\"session/update\",\"params\":` +
		`{\"sessionId\":\"s-prod-1\",\"update\":{\"sessionUpdate\":\"tool_call\",` +
		`\"toolCallId\":\"c1\"},\"_meta\":{\"agentTimestampMs\":$(date -u +%s)000}}}"; `
	const frames = `send() { printf '%s\n' "$1"; ` +
		`printf '%s\t%s\n' "$(date -u +%s)" "$1" >> "$CDT854_TEST_FRAMES_OUT"; }; ` +
		`run2() { send "{\"jsonrpc\":\"2.0\",\"method\":\"session/update\",\"params\":` +
		`{\"sessionId\":\"s-prod-1\",\"update\":{\"sessionUpdate\":\"tool_call\",` +
		`\"toolCallId\":\"c2\"},\"_meta\":{\"agentTimestampMs\":$(date -u +%s)000}}}"; ` +
		`: > "$CDT854_TEST_TOOL2_MUTATION"; }; ` +
		`send '{"jsonrpc":"2.0","id":1,"result":{"sessionId":"s-prod-1"}}'; sleep 2; ` +
		boundary +
		`: > "$CDT854_TEST_TOOL2_ATTEMPT"; ` +
		`( sleep 5; : > "$CDT854_TEST_TOOL2_WINDOW"; ` +
		`[ -f "$CDT854_TEST_CANCEL_SEEN" ] || run2 ) & ` +
		`while IFS= read -r l || [ -n "$l" ]; do ` +
		`printf '%s\t%s\n' "$(date -u +%s)" "$l" >> "$CDT854_TEST_FRAMES_IN"; ` +
		`case "$l" in *'"method":"session/cancel"'*) ` +
		`if [ ! -f "$CDT854_TEST_CANCEL_SEEN" ]; then : > "$CDT854_TEST_CANCEL_SEEN"; ` +
		`send '{"jsonrpc":"2.0","method":"_x.ai/session/prompt_complete","params":` +
		`{"sessionId":"s-prod-1","promptId":"p-1","stopReason":"cancelled",` +
		`"agentResult":null,"cancellationCategory":"MidTurnAbort"}}'; ` +
		`send '{"jsonrpc":"2.0","id":2,"result":{"stopReason":"cancelled",` +
		`"_meta":{"cancellationCategory":"MidTurnAbort"}}}'; fi;; esac; done`

	stopCap := &haltToolStopCapture{}
	a := &Agent{Runner: Native{Stdout: stopCap, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID, frames))
	}()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	haltedAt := haltRowTS(t, eng, runID)
	// (a) The stop lands at the transport, and it lands on the halt's clock.
	var cancelledAt time.Time
	deadline := time.Now().Add(cancelLatencyBound)
	for {
		if at, ok := frameStamp(stampedFrames(t, framesIn), cancelNeedle("s-prod-1")); ok {
			cancelledAt = at
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the halt's cancel never reached the session: %v",
				frameLines(stampedFrames(t, framesIn)))
		}
		time.Sleep(25 * time.Millisecond)
	}
	assertStopLatency(t, "the cancel", haltedAt, cancelledAt)
	if n := toolStopsOf(stopCap); n != 1 {
		t.Errorf("cancel frames = %d, want exactly one for the boundary", n)
	}

	// (c) The turn the cancel targets ends cancelled, read off the frames this
	// transport carries.
	waitsFor(t, "the cancelled turn end", func() bool {
		ended, reason := turnEndOf(stopCap)
		return ended && reason == "cancelled"
	})

	// (b) The session really tried its second tool call, its own window closed,
	// and the call never started.
	waitsFor(t, "the session's second tool-call attempt", func() bool {
		return !fileGone(attempt)
	})
	waitsFor(t, "the closing of the session's own window", func() bool {
		return !fileGone(window)
	})
	for _, f := range toolCallFrames(t, framesOut, "c2") {
		t.Errorf("tool call #2 started at %s, %s after the run_halted row and %s after the cancel "+
			"that stopped it: %s", f.at.Format(time.RFC3339), f.at.Sub(haltedAt),
			f.at.Sub(cancelledAt), f.line)
	}
	if !fileGone(mutation) {
		t.Error("the session's second tool call mutated its file — the halt never stopped new work")
	}

	// The runner is not killed: the stop is the turn, so the session the cancel
	// answered is still the one that hears the correction.
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s — the halted run keeps its session",
			got, processAlive)
	}
	if st := state(t, eng, runID); st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want the park to stand", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one", n)
	}

	// The operator's correction resumes this same session.
	if err := a.Steer(ctx, eng, runID, "the operator's ruling: ship as a patch"); err != nil {
		t.Fatalf("the correction's steer: %v", err)
	}
	waitsFor(t, "the correction's resume", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s after the correction, want %s — the "+
			"same session carries through the halt", got, processAlive)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		lines := frameLines(stampedFrames(t, framesIn))
		if len(lines) >= 2 && strings.Contains(lines[len(lines)-1],
			"the operator's ruling: ship as a patch") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the correction frame never reached the session: %v", lines)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !fileGone(mutation) {
		t.Error("the session ran its second tool call on the resumed attempt — the halt card stands")
	}
	cancel()
	if err := <-done; err != nil && !isContextDone(err) {
		t.Errorf("supervise err = %v", err)
	}
}

// cancelNeedle is the frame that cancels one session's running turn.
func cancelNeedle(sessionID string) string {
	return `"method":"session/cancel","params":{"sessionId":"` + sessionID + `"}}`
}

// isContextDone reports the two errors a cancelled supervision answers with.
func isContextDone(err error) bool {
	return err == context.Canceled || err == context.DeadlineExceeded
}
