package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// SPEC-044 ### CDT-884: a Grok ACP premise closes on a turn-begin witness, never
// on the frame write. Every proof rides the pinned probe P-GK-PREMISE recording
// (hostadapter/testdata/grok-acp-premise-frames.jsonl and
// grok-acp-premise-slash-hint-frames.jsonl): the fake session streams the host's
// own frames and the test reads the client's journal rows.
//
// The recording's frame layout, in sed's 1-based numbering:
//
//	 4  initialize answer          15 session/new answer (the session id)
//	22  _x.ai/mcp_initialized      23 the premise session/prompt (the client's)
//	24  session_summary_generated  25 session_info_update — the turn-begin witness
//	26  turn_completed             27 prompt_complete    28 the prompt response
const (
	premiseFrameFirstServer = 4
	premiseFrameMCPInit     = 22
	premiseFrameWitness     = 25
	premiseFrameLastServer  = 28

	// The hint recording's local-reply frames, the shape that is not a turn-begin.
	hintFrameFirstReply = 24
	hintFrameLastReply  = 27
)

// The pinned recordings' file names: hostadapter owns both files and imports this
// package, so the probe's bytes have one home for both lanes (the CDT-679 shape),
// read through this package's fixturePath/fixtureLines helpers.
const (
	premiseFramesFile     = "grok-acp-premise-frames.jsonl"
	premiseHintFramesFile = "grok-acp-premise-slash-hint-frames.jsonl"
)

// premiseEnv points the fake session at the pinned recordings, names the frame
// indexes it streams, and answers the file it records every received frame in.
// Every CDT-884 proof that spawns the fake session starts here.
func premiseEnv(t *testing.T) string {
	t.Helper()
	reads := filepath.Join(t.TempDir(), "reads.txt")
	t.Setenv("CDT884_TEST_TRANSCRIPT", fixturePath(t, premiseFramesFile))
	t.Setenv("CDT884_TEST_HINT", fixturePath(t, premiseHintFramesFile))
	t.Setenv("CDT884_TEST_READS", reads)
	t.Setenv("PREMISE_FIRST", fmt.Sprint(premiseFrameFirstServer))
	t.Setenv("PREMISE_MCP", fmt.Sprint(premiseFrameMCPInit))
	t.Setenv("PREMISE_WITNESS", fmt.Sprint(premiseFrameWitness))
	t.Setenv("PREMISE_LAST", fmt.Sprint(premiseFrameLastServer))
	t.Setenv("HINT_FIRST", fmt.Sprint(hintFrameFirstReply))
	t.Setenv("HINT_LAST", fmt.Sprint(hintFrameLastReply))
	return reads
}

// premiseSeam is the fake session's agent, capture, and start request: a native
// runner over the CDT-884 capture, the run's premise, and the ACP handshake, with
// the witness bound the proof asks for (0 is the production default).
func premiseSeam(t *testing.T, runID, mode string, bound time.Duration) (
	*Agent, *premiseCapture, StartRequest, string) {
	t.Helper()
	reads := premiseEnv(t)
	cap := &premiseCapture{acpCapture: &acpCapture{}}
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard},
		PremiseTurnBeginWait: bound}
	req := startReq(runID, premiseChildScript(mode))
	req.Ticket = runID
	req.Premise = premiseText
	req.PremiseFrame = acpPremiseFrame
	req.Handshake = acpHandshakeFrames
	return a, cap, req, reads
}

// premiseChildScript is the fake Grok ACP session. It takes the three handshake
// frames and records them, streams the recorded answers through the MCP-init
// frame (frames 4–22, each through its own sed process so its exit flushes the
// frame), then reads the client's premise frame and records it. What it streams
// next is the mode:
//
//	witness — the recorded turn, beginning with the turn-begin witness
//	silent  — nothing: the session took the prompt and never began a turn
//	hint    — the recorded local slash-command reply (the hint recording's frames)
//	no-mcp  — the stream stops one frame short of the MCP-init frame: the session
//	          names MCP init and never completes it, and takes the prompt the gate
//	          writes when the hold expires
//	exit    — nothing, and the child exits: the window where the premise frame was
//	          accepted and the witness could not land because the session died
//
// Each frame goes out through its own sed process, whose exit flushes it: the
// MCP-init frame and the witness must reach the capture when the child writes
// them, not when its buffer drains.
func premiseChildScript(mode string) string {
	// gateLast is the last frame the session streams before it takes the client's
	// prompt: the MCP-init frame, one short of it in the mode where it never lands.
	gateLast := "$PREMISE_MCP"
	if mode == "no-mcp" {
		gateLast = "$((PREMISE_MCP-1))"
	}
	head := `T="$CDT884_TEST_TRANSCRIPT"; R="$CDT884_TEST_READS"; : > "$R"
read a; printf '%s\n' "$a" >> "$R"
read b; printf '%s\n' "$b" >> "$R"
read c; printf '%s\n' "$c" >> "$R"
i=$PREMISE_FIRST; while [ "$i" -le ` + gateLast + ` ]; do sed -n "${i}p" "$T"; i=$((i+1)); done
read p; printf '%s\n' "$p" >> "$R"
`
	switch mode {
	case "witness":
		return head + `i=$PREMISE_WITNESS; while [ "$i" -le $PREMISE_LAST ]; do sed -n "${i}p" "$T"; i=$((i+1)); done
sleep 30`
	case "silent", "no-mcp":
		return head + "sleep 30"
	case "hint":
		return head + `H="$CDT884_TEST_HINT"; i=$HINT_FIRST; while [ "$i" -le $HINT_LAST ]; do sed -n "${i}p" "$H"; i=$((i+1)); done
sleep 30`
	case "exit":
		return head + "exit 0"
	}
	panic("unknown premise child mode: " + mode)
}

// acpPremiseFrame renders the test premise onto the ACP prompt frame the recorded
// session expects — the shape hostadapter's Grok spec renders in production; the
// agent writes frames, it never builds one.
func acpPremiseFrame(sessionID, premise string, seq int) (string, bool) {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"session/prompt","params":`+
		`{"sessionId":%q,"prompt":[{"type":"text","text":%q}]}}`, seq+2, sessionID, premise), true
}

// premiseCapture is the session capture of the production Grok ACP launch path
// for the CDT-884 pair: it reads the MCP-init completion frame and the turn-begin
// witness off the stream and holds both as stamps.
//
// COPY-ACCEPTED: divergence-expected (the ticket's plan, ## Copy-extract) —
// hostadapter.Capture owns the production reading (Capture.PremiseWitness) and
// imports this package, so the real capture cannot be imported here: an agent
// test double is the only shape that closes the cycle. It decodes the same frames
// with the same acpwire decoders the production capture runs, and answers the same
// PremiseWitnessSource contract; the byte-for-byte proof of those decoders and of
// the production capture's stamps is hostadapter's recorded-fixture suite
// (cdt884_test.go).
type premiseCapture struct {
	*acpCapture
	mu   sync.Mutex
	line []byte

	mcpInitTS   string
	turnBeginTS string
}

func (c *premiseCapture) Write(p []byte) (int, error) {
	n, err := c.acpCapture.Write(p)
	c.mu.Lock()
	for _, b := range p {
		if b == '\n' {
			c.consumePremiseLine()
			c.line = c.line[:0]
			continue
		}
		c.line = append(c.line, b)
	}
	c.mu.Unlock()
	return n, err
}

func (c *premiseCapture) consumePremiseLine() {
	line := strings.TrimSpace(string(c.line))
	if line == "" || line[0] != '{' {
		return
	}
	ts := journal.FormatTS(time.Now().UTC())
	if acpwire.MCPInitFrame(line) && c.mcpInitTS == "" {
		c.mcpInitTS = ts
	}
	if acpwire.TurnBeginFrame(line) {
		c.turnBeginTS = ts
	}
}

// PremiseWitness is the agent's CDT-884 reading (agent.PremiseWitnessSource):
// this host names the witness pair (ACP), so named is always true and the stamps
// are what moves.
func (c *premiseCapture) PremiseWitness() (mcpInitTS, turnBeginTS string, named bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mcpInitTS, c.turnBeginTS, true
}

// premiseRun is one supervised Grok ACP run: the journal engine, the agent, the
// capture, the file every frame the session received is recorded in, and the
// supervise channel.
type premiseRun struct {
	eng   *journal.Engine
	a     *Agent
	cap   *premiseCapture
	reads string
	done  <-chan error
}

// premiseText is the run's work premise: the orchestrate command the session must
// take as its first turn.
const premiseText = "/orchestrate CDT-884 --tier=light: the premise the turn must carry"

// startPremiseRun supervises one run on the fake session in the given mode, with
// the witness bound the test asks for (0 is the production default).
func startPremiseRun(t *testing.T, runID, mode string, bound time.Duration) *premiseRun {
	t.Helper()
	a, cap, req, reads := premiseSeam(t, runID, mode, bound)
	eng := newEngine(t)
	return &premiseRun{eng: eng, a: a, cap: cap, reads: reads,
		done: supervise(t, a, eng, req)}
}

// received reads every frame the fake session received, in order.
func (r *premiseRun) received(t *testing.T) []string {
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

// prompts counts the session/prompt frames the session received.
func (r *premiseRun) prompts(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, l := range r.received(t) {
		if strings.Contains(l, `"method":"session/prompt"`) {
			out = append(out, l)
		}
	}
	return out
}

// close stops the child and collects the supervision loop's verdict, in the order
// that makes the cleanup race-free: the non-blocking drain first, so a run that
// ended on its own — the premise halt stops its own child, the `exit` session dies,
// a completed supervision returns — is never handed to Stop at all. Stop is issued
// only at a run that is still supervised, and even then the supervision can reach
// its terminal journal append between Stop's state read and its own run_halted row,
// which the journal refuses as an invalid transition. That refusal, like
// ErrNotRunning, names a run that ended; the proofs assert on the halt row, so it is
// not a stop failure. Anything else is.
func (r *premiseRun) close(t *testing.T, runID string) {
	t.Helper()
	select {
	case err := <-r.done:
		premiseSuperviseErr(t, err)
		return
	default:
	}
	if err := r.a.Stop(context.Background(), r.eng, runID, 2*time.Second); err != nil &&
		!errors.Is(err, ErrNotRunning) && !r.ended(runID) {
		t.Errorf("stop the run: %v", err)
	}
	select {
	case err := <-r.done:
		premiseSuperviseErr(t, err)
	case <-time.After(10 * time.Second):
		t.Error("the supervision loop did not close after the stop")
	}
}

// ended reports the run's journal state having reached its end: completed (or
// failed), or halted — a halt stays resumable, so IsTerminal is false for it. That
// is the answer which reads a Stop refused by the supervision's own run_halted
// append as a clean cleanup.
func (r *premiseRun) ended(runID string) bool {
	st, err := r.eng.RunState(context.Background(), runID)
	if err != nil {
		return false
	}
	return st.IsTerminal() || st.Status == journal.StatusHalted
}

// premiseSuperviseErr reports a supervision loop's terminal error, tolerating the
// two verdicts these proofs expect: the context teardown of a stopped run and the
// premise-undelivered halt.
func premiseSuperviseErr(t *testing.T, err error) {
	t.Helper()
	if err != nil && !isContextDone(err) && !isPremiseHalt(err) {
		t.Errorf("supervise err = %v", err)
	}
}

// isPremiseHalt reports the terminal error of a supervision that halted the run
// for an undelivered premise (SPEC-044 ### CDT-884 AC9) — the outcome the
// undelivered-premise proofs assert on.
func isPremiseHalt(err error) bool {
	return errors.Is(err, ErrPremiseUndelivered)
}

// premisePair reads the run's premise pair.
func premisePair(t *testing.T, eng *journal.Engine, runID string) journal.RecordedEffect {
	t.Helper()
	return effectByKey(t, eng, runID, premisePairKey(runID))
}

func premisePairKey(runID string) string { return "agent:premise:" + runID + "#1" }

// premisePairClosed reports whether the run's premise pair is closed and answers
// `want` on its outcome. A pair whose intent has not landed reads as not closed —
// the shape a waitsFor condition needs, since effectByKey refuses a missing key.
func premisePairClosed(t *testing.T, eng *journal.Engine, runID, want string) bool {
	t.Helper()
	for _, e := range state(t, eng, runID).Effects {
		if e.Key != premisePairKey(runID) {
			continue
		}
		return !e.Pending() && strings.Contains(string(e.Outcome), want)
	}
	return false
}

// AC1/AC2 (arm (a), probe-pinned): the premise's first prompt rides the tick the
// host names its MCP init completed on, is written once, and carries the premise;
// the pair closes `delivered: true` on the turn-begin witness, with the witness's
// stamp on the row.
func TestThePremisePromptRidesTheMCPInitFrameAndClosesOnTheTurnBeginWitness(t *testing.T) {
	const runID = "CDT-884"
	r := startPremiseRun(t, runID, "witness", 0)
	t.Cleanup(func() { r.close(t, runID) })

	waitsFor(t, "the premise pair closing on the witness", func() bool {
		return premisePairClosed(t, r.eng, runID, `"delivered":true`)
	})
	e := premisePair(t, r.eng, runID)
	if !strings.Contains(string(e.Outcome), `"turn_begin_ts":"`) {
		t.Errorf("outcome %s closes delivered:true with no turn-begin stamp", e.Outcome)
	}
	if _, beginTS, named := r.cap.PremiseWitness(); !named || beginTS == "" {
		t.Errorf("the stream carried no turn-begin witness: (%q, %v)", beginTS, named)
	}
	if mcpTS, _, named := r.cap.PremiseWitness(); !named || mcpTS == "" {
		t.Errorf("the stream carried no MCP-init frame: (%q, %v)", mcpTS, named)
	}
	// The arm writes the prompt once, and it carries the premise's exact command
	// text: the agent hands the frame renderer the premise it was given, whole.
	// (The production renderer's namespacing of a bare plugin command is proven in
	// hostadapter — TestTheIntegrationPremiseFrameCarriesTheNamespacedCommand.)
	got := r.prompts(t)
	if len(got) != 1 {
		t.Fatalf("the session received %d prompt frames, want the one the arm wrote: %v",
			len(got), got)
	}
	if text := promptText(t, got[0]); text != premiseText {
		t.Errorf("the prompt frame carries %q, want the premise text exactly: %q",
			text, premiseText)
	}
	if n := countEffectRows(t, r.eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want the intent and its outcome", n)
	}
}

// AC4/AC9: a frame the child's stdin accepted is not a delivered premise. With no
// turn-begin witness on the stream, the pair stays open past the write, then
// closes `delivered: false` with the cause naming the bound — never
// `delivered: true` — and the run gets its named halt instead of reading
// `running` on a session that never took its premise.
func TestAPremiseFrameWriteWithNoTurnBeginClosesDeliveredFalse(t *testing.T) {
	const runID = "CDT-884"
	const bound = 300 * time.Millisecond
	r := startPremiseRun(t, runID, "silent", bound)
	t.Cleanup(func() { r.close(t, runID) })

	waitsFor(t, "the premise pair closing undelivered", func() bool {
		return premisePairClosed(t, r.eng, runID, `"delivered":false`)
	})
	e := premisePair(t, r.eng, runID)
	if strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Errorf("outcome %s closes the write as delivered", e.Outcome)
	}
	if !strings.Contains(string(e.Outcome), `"no_turn_begin":true`) ||
		!strings.Contains(string(e.Outcome), `"turn_begin_wait_s":1`) {
		// The bound is 300 ms; the row's seconds field is a ceiling with a floor
		// of 1, so a sub-second bound never reads as "waited zero seconds".
		t.Errorf("outcome %s names no no-turn reading with its bound", e.Outcome)
	}
	if !strings.Contains(string(e.Outcome), "no model turn began within 300ms") {
		t.Errorf("outcome %s names no cause naming the witness bound", e.Outcome)
	}
	if n := countEffectRows(t, r.eng, runID, EffectPremise); n != 2 {
		t.Errorf("agent.premise rows = %d, want one closed pair", n)
	}
	// The arm wrote one prompt: a premise the session never took is not answered
	// with a second frame on the same bound.
	if got := r.prompts(t); len(got) != 1 {
		t.Errorf("the session received %d prompt frames, want the one write: %v",
			len(got), got)
	}
	// The halt row lands on the tick after the pair closes, so the state is waited
	// for, not read beside the row.
	waitsFor(t, "the run halting on the undelivered premise", func() bool {
		return state(t, r.eng, runID).Name() == "halted:"+run.ReasonPremiseUndelivered
	})
	st := state(t, r.eng, runID)
	if st.Name() != "halted:"+run.ReasonPremiseUndelivered {
		t.Errorf("state = %s, want halted:%s", st.Name(), run.ReasonPremiseUndelivered)
	}
	// AC9's reading: the checks surface names the no-turn stall and its bound.
	cause, waitS, ok := st.PremiseNoTurn()
	if !ok || waitS != 1 || !strings.Contains(cause, "no model turn") {
		t.Errorf("PremiseNoTurn = (%q, %d, %v), want the named cause and the bound's "+
			"ceiling second", cause, waitS, ok)
	}
}

// AC1/AC2's gate leg: a host that names MCP init and never completes it gets the
// write when the hold expires, and the whole turn-witness window — the hold on the
// first prompt plus the wait for the witness past the write — is one bound on one
// clock (prompt.go's premiseDelivery.witnessClock). The pair closes within the
// bound of the start plus the poll ticks that read it, so a host that names the
// frame and never emits it costs the run one bound.
func TestTheMCPInitGateAndTheWitnessWaitShareOneBound(t *testing.T) {
	const runID = "CDT-884"
	const bound = 1 * time.Second
	start := time.Now()
	r := startPremiseRun(t, runID, "no-mcp", bound)
	t.Cleanup(func() { r.close(t, runID) })

	waitsFor(t, "the premise pair closing undelivered past the expired hold", func() bool {
		return premisePairClosed(t, r.eng, runID, `"delivered":false`)
	})
	el := time.Since(start)
	// The whole window is one bound from the tick the frame became renderable: the
	// write lands at the bound's expiry and the close rides the next poll tick.
	// Two bounds would be the double-bound clock this pin refuses, so the ceiling is
	// the bound plus the ticks the supervision loop needs to see it.
	if ceiling := bound + 8*pollInterval; el > ceiling {
		t.Errorf("the pair closed %s after the start, past the %s bound plus %d poll "+
			"ticks (%s): the gate and the witness wait ran on separate clocks",
			el, bound, 8, ceiling)
	}
	e := premisePair(t, r.eng, runID)
	if !strings.Contains(string(e.Outcome), `"no_turn_begin":true`) {
		t.Errorf("outcome %s closes the expired hold with no no-turn reading", e.Outcome)
	}
	// The halt row lands on the tick after the pair closes, so the halted state is
	// waited for (a halt is resumable, hence the named state, not IsTerminal):
	// cleanup never stops a run out from under its own halt.
	waitsFor(t, "the run halting on the premise the gate wrote", func() bool {
		return state(t, r.eng, runID).Name() == "halted:"+run.ReasonPremiseUndelivered
	})
	if got := r.prompts(t); len(got) != 1 {
		t.Errorf("the session received %d prompt frames, want the one the gate wrote: %v",
			len(got), got)
	}
}

// CDT-665's crash window, widened by the witness: a child that takes the premise
// frame and dies before any witness leaves the pair pending, and a pending pair is
// the takeover's cue (AC8, proven by
// TestTheTakeoverPerformsAnOpenPremisePairOnceAndAClosedPairNever). The write is
// never a close, so nothing here writes `delivered` on the crashed attempt: the
// premise's text is the re-adoption's to deliver, exactly once.
func TestAPremiseFrameTakenByADyingChildLeavesThePairPending(t *testing.T) {
	const runID = "CDT-884"
	r := startPremiseRun(t, runID, "exit", 30*time.Second)
	t.Cleanup(func() { r.close(t, runID) })

	waitsFor(t, "the dying session taking the premise frame", func() bool {
		return len(r.prompts(t)) == 1
	})
	time.Sleep(4 * pollInterval)
	e := premisePair(t, r.eng, runID)
	if !e.Pending() {
		t.Errorf("premise pair closed %s on a child that died with no witness: the "+
			"pair is the takeover's to perform", e.Outcome)
	}
	if _, _, ok := state(t, r.eng, runID).PremiseNoTurn(); ok {
		t.Errorf("the run reads a no-turn stall on a pair the takeover still owns")
	}
}

// AC9's scope: the no-turn reading is the run's newest `agent.premise` effect. A
// stall that a later premise supersedes — the re-spawn's premise took its turn, or
// one is still in flight — is history, and the checks row goes quiet on a run that
// is delivering again.
func TestTheNoTurnReadingIsTheNewestPremiseEffect(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later string
		want  bool
	}{
		{name: "a later premise took its turn", later: "delivered", want: false},
		{name: "a later premise is still open", later: "pending", want: false},
		{name: "the newest premise is the stalled one", later: "no-turn", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			const runID = "CDT-884"
			ctx := context.Background()
			m := run.New(eng, runID)
			m.Getenv = func(string) string { return stallLimit }
			token, err := m.Claim(ctx, "node-agent", runID, "orchestrate", "sonnet")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Start(ctx, "node-agent", token, "sonnet"); err != nil {
				t.Fatal(err)
			}
			seedPremiseRow(t, ctx, m, "node-agent", token, runID, 1, "no-turn")
			seedPremiseRow(t, ctx, m, "node-agent", token, runID, 2, tc.later)
			cause, waitS, ok := state(t, eng, runID).PremiseNoTurn()
			if ok != tc.want {
				t.Errorf("PremiseNoTurn = (%q, %d, %v), want ok=%v with the newest row "+
					"shaped %q", cause, waitS, ok, tc.want, tc.later)
			}
		})
	}
}

// seedPremiseRow journals one `agent.premise` pair for an attempt, shaped as the
// test names: the no-turn reading, the witness close, or the crash window's open
// intent.
func seedPremiseRow(t *testing.T, ctx context.Context, m *run.Machine, owner string,
	token int64, runID string, attempt int, shape string) {
	t.Helper()
	key := fmt.Sprintf("agent:premise:%s#%d", runID, attempt)
	seq, _, err := m.Intent(ctx, owner, token, key, EffectPremise,
		map[string]any{"premise": premiseText, "attempt": attempt})
	if err != nil {
		t.Fatalf("premise intent for attempt %d: %v", attempt, err)
	}
	var outcome map[string]any
	switch shape {
	case "no-turn":
		outcome = map[string]any{"delivered": false, "no_turn_begin": true,
			"error":             "no model turn began within 10s of the premise frame write",
			"turn_begin_wait_s": int64(10)}
	case "delivered":
		outcome = map[string]any{"delivered": true,
			"turn_begin_ts": journal.FormatTS(time.Now().UTC())}
	case "pending":
		return
	default:
		t.Fatalf("unknown premise row shape: %q", shape)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, EffectPremise, outcome); err != nil {
		t.Fatalf("premise outcome for attempt %d: %v", attempt, err)
	}
}

// premise with the recorded hint shape — a message chunk, the extension channel's
// turn_completed, and the prompt response with a stopReason — and none of it
// closes `agent.premise delivered: true`.
func TestTheLocalSlashHintReplyLeavesThePremiseOpenAndClosesItUndelivered(t *testing.T) {
	const runID = "CDT-884"
	const bound = 300 * time.Millisecond
	r := startPremiseRun(t, runID, "hint", bound)
	t.Cleanup(func() { r.close(t, runID) })

	waitsFor(t, "the hint reply on the stream", func() bool {
		return r.cap.TurnEnded()
	})
	if _, beginTS, _ := r.cap.PremiseWitness(); beginTS != "" {
		t.Fatalf("the local reply decoded as a turn-begin witness: %s", beginTS)
	}
	waitsFor(t, "the premise pair closing undelivered", func() bool {
		return premisePairClosed(t, r.eng, runID, `"delivered":false`)
	})
	e := premisePair(t, r.eng, runID)
	if strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Errorf("outcome %s closes a local reply as delivered: AC7 is the "+
			"slash-hint reply is no turn-begin", e.Outcome)
	}
	if !strings.Contains(string(e.Outcome), `"no_turn_begin":true`) {
		t.Errorf("outcome %s names no missing turn-begin", e.Outcome)
	}
	// As in the silent-mode proofs: the halt row lands on the tick after the pair
	// closes, so the halted state is waited for before cleanup runs.
	waitsFor(t, "the run halting on the premise the local reply never took", func() bool {
		return state(t, r.eng, runID).Name() == "halted:"+run.ReasonPremiseUndelivered
	})
}

// AC8: a host whose spec names no turn-begin decoder keeps the shipped write-side
// closure — the pair closes `delivered: true` on the frame write, with no witness
// stamp, no no-turn reading, and no new wait.
func TestAPremiseOnAHostThatNamesNoWitnessClosesOnTheFrameWrite(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-884"
	out := firstFrameFile(t)
	// sessionCapture is a capture that names neither reading: the container
	// runner, io.Discard, and a non-ACP host all answer ("", false).
	sc := &sessionCapture{}
	a := &Agent{Runner: Native{Stdout: sc, Stderr: io.Discard},
		PremiseTurnBeginWait: 300 * time.Millisecond}
	const premise = "Fix the redirect: the premise reaches the first turn."
	req := startReq(runID,
		`printf 'sess-1\n'; read l; printf '%s\n' "$l" > "$CDT665_TEST_FIRST_FRAME_OUT"`)
	req.Premise = premise
	req.PremiseFrame = premiseTestFrame
	if err := a.Supervise(context.Background(), eng, req); err != nil {
		t.Fatalf("supervise: %v", err)
	}
	_, delivered := readFirstFrame(t, out)
	if delivered != premise {
		t.Errorf("first frame carries %q, want the premise", delivered)
	}
	e := premisePair(t, eng, runID)
	if e.Pending() || !strings.Contains(string(e.Outcome), `"delivered":true`) {
		t.Fatalf("premise pair = %+v, want the closed write-side record", e)
	}
	if strings.Contains(string(e.Outcome), "turn_begin_ts") ||
		strings.Contains(string(e.Outcome), "no_turn_begin") {
		t.Errorf("outcome %s names a witness reading the host never named", e.Outcome)
	}
	if st := state(t, eng, runID); st.Name() != "completed" {
		t.Errorf("state = %s, want completed: the fail-open host halts nothing", st.Name())
	}
}

// AC8 (CDT-665's rule, re-pinned): the takeover performs a premise pair left
// pending between the frame write and the turn-begin exactly once — the re-spawn
// carries no premise of its own and writes the row's text, closing it on the
// witness — and a pair closed on the witness writes no second premise prompt.
func TestTheTakeoverPerformsAnOpenPremisePairOnceAndAClosedPairNever(t *testing.T) {
	for _, tc := range []struct {
		name   string
		closed bool
		want   int
	}{
		{name: "pending", closed: false, want: 1},
		{name: "closed", closed: true, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			runID := "CDT-884"
			seedDeadAttempt(t, eng, runID, tc.closed)
			a, _, req, reads := premiseSeam(t, runID, "witness", 0)
			// The re-spawn names a premise of its own: the journal's pending row
			// decides what the child is handed, never the start request.
			req.Premise = "the re-adoption's own premise text"
			key := "agent:premise:" + runID + "#1"
			ctx := context.Background()
			done := supervise(t, a, eng, req)
			t.Cleanup(func() {
				if err := a.Stop(ctx, eng, runID, 2*time.Second); err != nil {
					t.Errorf("stop: %v", err)
				}
				<-done
			})

			if tc.closed {
				// The pair the dead attempt closed is closed for good: give the
				// re-adoption several ticks, then read the child's stdin.
				time.Sleep(6 * pollInterval)
			} else {
				waitsFor(t, "the re-adoption closing the pending pair", func() bool {
					e := effectByKey(t, eng, runID, key)
					return !e.Pending() &&
						strings.Contains(string(e.Outcome), `"delivered":true`)
				})
			}

			// Both cases are read the same way: the frames on the child's stdin
			// and the rows on the journal. The pending pair is performed once, the
			// closed pair never, and neither case adds a row to the journal.
			got := (&premiseRun{reads: reads}).prompts(t)
			if len(got) != tc.want {
				t.Fatalf("the re-adoption wrote %d prompts, want %d: %v", len(got), tc.want, got)
			}
			if n := countKeyRows(t, eng, runID, key); n != 1 {
				t.Errorf("rows keyed %s = %d, want the seeded intent, never a duplicate",
					key, n)
			}
			if n := countEffectRows(t, eng, runID, EffectPremise); n != 2 {
				t.Errorf("agent.premise rows = %d, want the seeded pair and nothing new", n)
			}
			e := effectByKey(t, eng, runID, key)
			if tc.closed {
				if e.Pending() || !strings.Contains(string(e.Outcome), `"delivered":true`) {
					t.Errorf("the closed pair read back %s, want the dead attempt's close",
						e.Outcome)
				}
				return
			}
			if !strings.Contains(string(e.Outcome), `"turn_begin_ts":"`) {
				t.Errorf("outcome %s closes the re-performed pair with no witness stamp",
					e.Outcome)
			}
			if text := promptText(t, got[0]); text != "the seeded premise" {
				t.Errorf("the re-adoption wrote %q, want the pending row's premise text",
					text)
			}
		})
	}
}

// promptText is the prompt text one session/prompt frame carries: the exact
// command the session consumed, never a substring match.
func promptText(t *testing.T, frame string) string {
	t.Helper()
	var f struct {
		Method string `json:"method"`
		Params struct {
			Prompt []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"prompt"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(frame)), &f); err != nil {
		t.Fatalf("the prompt frame is not JSON: %v (%q)", err, frame)
	}
	if f.Method != "session/prompt" || len(f.Params.Prompt) != 1 {
		t.Fatalf("frame is not one session/prompt: %s", frame)
	}
	return f.Params.Prompt[0].Text
}

// AC9 (SPEC-044 ### CDT-884, bound amended by SPEC-065 ### CDT-909): the bound is
// a named constant at the 120 s production default, and the agent's seam is what
// the tests drive.
func TestTheTurnBeginBoundIsNamedAndShort(t *testing.T) {
	if DefaultPremiseTurnBeginWait != 120*time.Second {
		t.Errorf("DefaultPremiseTurnBeginWait = %s, want the 120 s default the host's "+
			"7–10 s start-up needs (SPEC-065 ### CDT-909)", DefaultPremiseTurnBeginWait)
	}
	if got := (&Agent{}).premiseTurnBeginWait(); got != DefaultPremiseTurnBeginWait {
		t.Errorf("the unset seam answers %s, want the named default", got)
	}
	a := &Agent{PremiseTurnBeginWait: 250 * time.Millisecond}
	if got := a.premiseTurnBeginWait(); got != 250*time.Millisecond {
		t.Errorf("the set seam answers %s, want the test bound", got)
	}
}

// The witness decode is stamped by the capture's clock, so a witness the stream
// carried before the frame write is no witness for it. The JSON shape the pair
// closes on is the fixture's own frame, asserted here against the agent's seam.
func TestTheWitnessStampIsReadOffThePinnedFrame(t *testing.T) {
	cap := &premiseCapture{acpCapture: &acpCapture{}}
	lines := fixtureLines(t, "grok-acp-premise-frames.jsonl")
	for _, l := range lines[premiseFrameFirstServer-1 : premiseFrameMCPInit] {
		if _, err := cap.Write([]byte(l + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	if mcpTS, beginTS, _ := cap.PremiseWitness(); mcpTS == "" {
		t.Fatal("the pinned recording's MCP-init frame stamped nothing")
	} else if beginTS != "" {
		t.Fatalf("the witness landed before its frame: %s", beginTS)
	}
	var frame struct {
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(lines[premiseFrameWitness-1]), &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Params.Update.SessionUpdate != acpwire.TurnBeginUpdate {
		t.Fatalf("fixture frame %d is %q, want the pinned witness frame",
			premiseFrameWitness, frame.Params.Update.SessionUpdate)
	}
	if _, err := cap.Write([]byte(lines[premiseFrameWitness-1] + "\n")); err != nil {
		t.Fatal(err)
	}
	if _, beginTS, _ := cap.PremiseWitness(); beginTS == "" {
		t.Error("the pinned witness frame stamped no turn begin")
	}
}
