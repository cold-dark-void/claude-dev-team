package agent

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-044 ### CDT-882 AC5: the halt's stop leg on the Claude Code and omp
// transports, at the standard of the CDT-854 ruling (DRIVER-RULING-854-AC2-1)
// and against the frames the 2026-12-20 probes recorded — probe P-CC-HALT-1
// (claude 2.1.352) in hostadapter/testdata/claude-code-halt-stop-frames.jsonl
// and probe P-OMP-HALT-1 (omp/19.8.3) in
// hostadapter/testdata/omp-halt-stop-frames.jsonl, each with its no-cancel
// control recording.
//
// Each proof runs the production leg end to end: the run parks on its halt card,
// the session takes the boundary call the cancel targets, the halt writes the
// frame that host really answers, and the proof is the ruling's three parts:
//
//	(a) the frame reaches the session within cancelLatencyBound of the
//	    `run_halted` row, the measured delta asserted by name, exactly one frame
//	    per tool boundary;
//	(b) the session's SECOND tool call is tried (its attempt marker lands) and
//	    never starts — no boundary frame for it lands at or after the cancel, the
//	    session's own window closes with no call issued, and the file it would
//	    mutate is absent;
//	(c) the turn ends cancelled with the SAME runner process still loaded — the
//	    spawn outcome's pid is the pre-halt pid and the run records no second
//	    spawn — so the operator's correction resumes this same session.
//
// The fixtures are non-vacuous: the control recordings (same prompt, no cancel)
// ran BOTH tool calls and created the mutation file —
// TestCaptureClaudeCodeControlRecordingRanEveryToolCallItTook and
// TestCaptureOmpControlRecordingRanEveryToolCallItTook.
//
// Copy-extract (SPEC-003): the frame shapes are read and written through
// hostwire — the leaf package that owns the two transports' frames and that
// hostadapter.spec.TurnEndFromLine, ToolBoundaryFromLine, and TurnCancelFrame are
// wired to. This package cannot import hostadapter (hostadapter imports agent),
// and hostwire is the shared home of those shapes, so the proof reads and answers
// the production frames and nothing is mirrored here.

// probedCapture is the session capture of one probed transport: it reads the
// tool boundary and the turn-end marker with that transport's hostwire shapes
// and answers that transport's probe-proven cancel frame. A capture built with
// no cancel function is a host outside the proven set — the shape of a spec
// whose TurnCancelFrame is nil: it reads its frames and answers no frame at all.
type probedCapture struct {
	// toolBoundary and turnEnd are the transport's decoders; cancel is its
	// cancel frame, nil on an inert transport.
	toolBoundary func(line string) bool
	turnEnd      func(line string) (bool, string)
	cancel       func() string

	mu   sync.Mutex
	line []byte
	// pending is the tool boundary the stream carried and the client has not
	// stopped; sent counts the cancel frames this client wrote.
	pending bool
	sent    int
	// ended names the frame the host answered the turn with, and reason carries
	// that frame's own cancellation marker.
	ended  bool
	reason string
}

// streamJSONCapture speaks Claude Code's stream-json route: the assistant
// message carrying a `tool_use` block is the boundary, the `result` event the
// turn end with its `terminal_reason`, and the `control_request` interrupt the
// frame the halt writes (probe P-CC-HALT-1).
func streamJSONCapture() *probedCapture {
	return &probedCapture{
		toolBoundary: hostwire.StreamJSONToolBoundary,
		turnEnd:      hostwire.StreamJSONTurnEndReason,
		cancel:       func() string { return hostwire.StreamJSONInterruptFrame("") },
	}
}

// ompCapture speaks omp's RPC route: `tool_execution_start` is the boundary, the
// `prompt_result` event the turn end with its `status`, and the RPC `abort`
// command the frame the halt writes (probe P-OMP-HALT-1).
func ompCapture() *probedCapture {
	return &probedCapture{
		toolBoundary: hostwire.OmpToolBoundary,
		turnEnd:      hostwire.OmpTurnEndStatus,
		cancel:       func() string { return hostwire.OmpAbortFrame("") },
	}
}

// inertCapture is a host outside the proven set: it reads its frames on the
// stream-json shapes and carries no cancel frame, so the halt's stop leg writes
// nothing (SPEC-044 ### CDT-882 AC5).
func inertCapture() *probedCapture {
	return &probedCapture{
		toolBoundary: hostwire.StreamJSONToolBoundary,
		turnEnd:      hostwire.StreamJSONTurnEndReason,
	}
}

func (c *probedCapture) Write(p []byte) (int, error) {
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

func (c *probedCapture) consumeLine() {
	line := strings.TrimSpace(string(c.line))
	if line == "" || line[0] != '{' {
		return
	}
	if c.toolBoundary != nil && c.toolBoundary(line) {
		c.pending = true
	}
	if c.turnEnd != nil {
		if ended, reason := c.turnEnd(line); ended {
			c.ended = true
			c.reason = reason
		}
	}
}

// CapturedToolStop answers the frame that cancels the session's running turn.
// Neither probed frame names a session — the stream IS the session, so
// hostadapter.spec.TurnCancelFrameNeedsSession is false on both specs and no id
// is needed. The inert transport has no frame and answers nothing.
func (c *probedCapture) CapturedToolStop(string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pending || c.cancel == nil {
		return "", false
	}
	return c.cancel(), true
}

// NoteToolStopSent closes the boundary, so one call is stopped once.
func (c *probedCapture) NoteToolStopSent() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending = false
	c.sent++
}

func probedToolStopsOf(c *probedCapture) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sent
}

// probedTurnEndOf reads the capture's ended-turn reading and its cancellation
// marker.
func probedTurnEndOf(c *probedCapture) (bool, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ended, c.reason
}

// probedTransport is one transport under proof: the capture shape to run, the
// boundary decoder and the boundary's call ids (part (b) reads them off the
// child's stamped log), the substring that identifies the client's cancel in the
// child's stdin, and the cancellation marker the host answers its cancelled turn
// with.
type probedTransport struct {
	name         string
	capture      func() *probedCapture
	boundary     func(line string) bool
	boundaryIDs  func(line string) []string
	cancelNeedle string
	wantReason   string
}

var (
	ccTransport = probedTransport{
		name:         "claude-code",
		capture:      streamJSONCapture,
		boundary:     hostwire.StreamJSONToolBoundary,
		boundaryIDs:  hostwire.StreamJSONToolCallIDs,
		cancelNeedle: `"request":{"subtype":"interrupt"}`,
		wantReason:   "aborted_tools",
	}
	ompTransport = probedTransport{
		name:     "omp",
		capture:  ompCapture,
		boundary: hostwire.OmpToolBoundary,
		boundaryIDs: func(line string) []string {
			if id := hostwire.OmpToolCallID(line); id != "" {
				return []string{id}
			}
			return nil
		},
		cancelNeedle: `"type":"abort"`,
		wantReason:   "aborted",
	}
)

// probedPaths names one proof's scratch files and hands back their paths keyed
// by a short label.
func probedPaths(t *testing.T, prefix string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	out := map[string]string{}
	for _, n := range []string{"frames-in", "frames-out", "attempt", "mutation",
		"cancel-seen", "window"} {
		out[n] = filepath.Join(dir, prefix+"-"+n)
	}
	return out
}

// probedScript is the shell of both children: it speaks one host's frames,
// echoes every frame it sends to a stamped log, and — after its own window
// closes with no cancel in sight — runs its second tool call (the boundary frame
// plus the mutation the halt must prevent). `needle` is the substring that
// identifies the client's cancel on stdin; the child answers it with the frames
// the recording shows the host answering.
//
// The child stamps its own frames with the same whole-second UTC clock the
// journal uses, so stampedFrames/frameStamp/assertStopLatency read both sides of
// one clock (the CDT-854 proof's rule).
//
// The attempt/window contract is the CDT-854 AC2 proof shape verbatim
// (provenance_test.go § the `frames` script): the child writes its attempt marker
// the moment it reaches for the second call, opens a bounded window for its
// client to stop the turn, and runs the call — the boundary frame and the
// mutation — only when that window closed with no cancel recorded
// (`[ -f cancel-seen ] || run2`). The proof reads the outcome only after the
// window file lands, so a suppression is a suppression and not a race.
func probedScript(p map[string]string, init, boundary, second, needle string, answers []string) string {
	send := `send() { printf '%s\n' "$1"; ` +
		`printf '%s\t%s\n' "$(date -u +%s)" "$1" >> '` + p["frames-out"] + `'; }; `
	run2 := `run2() { send '` + second + `'; : > '` + p["mutation"] + `'; }; `
	drain := `while IFS= read -r l || [ -n "$l" ]; do ` +
		`printf '%s\t%s\n' "$(date -u +%s)" "$l" >> '` + p["frames-in"] + `'; ` +
		`case "$l" in *'` + needle + `'*) ` +
		`if [ ! -f '` + p["cancel-seen"] + `' ]; then : > '` + p["cancel-seen"] + `'; ` +
		strings.Join(answers, "; ") + `; fi;; esac; done`
	return send + run2 +
		`send '` + init + `'; sleep 2; ` +
		`send '` + boundary + `'; ` +
		`: > '` + p["attempt"] + `'; ` +
		`( sleep 5; : > '` + p["window"] + `'; ` +
		`[ -f '` + p["cancel-seen"] + `' ] || run2 ) & ` +
		drain
}

// startOutcomes counts the run's recorded spawn outcomes. A second one is a
// re-spawn — the runner unloaded and started again — which is the shape the
// halt's stop leg must never take: it cancels the turn in the loaded session.
func startOutcomes(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	n := 0
	for _, e := range state(t, eng, runID).Effects {
		if e.Effect == EffectStart && e.Outcome != nil {
			n++
		}
	}
	return n
}

// probedCancelProof runs the ruling's three parts for one probed transport.
func probedCancelProof(t *testing.T, tr probedTransport, runID, init, boundary,
	second string, answers []string) {
	t.Helper()
	eng := newEngine(t)
	ticket := "CDT-644" // startReq's ticket
	writeCards(t, ticket,
		cardLineStamp(t, ticket, "halt", "7", "auto", "orchestrator", "null", currentAttemptTS()))

	p := probedPaths(t, tr.name)
	cap := tr.capture()
	script := probedScript(p, init, boundary, second, tr.cancelNeedle, answers)
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID, script))
	}()

	waitsFor(t, "the halt card to park the run", func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	})
	haltedAt := haltRowTS(t, eng, runID)
	// The runner the halt must keep: the pid the spawn outcome recorded, read at
	// the park, before the cancel can move anything.
	pidAtPark := spawnedPID(t, eng, runID)

	// (a) The stop lands at the transport, and it lands on the halt's clock.
	var cancelledAt time.Time
	deadline := time.Now().Add(cancelLatencyBound)
	for {
		if at, ok := frameStamp(stampedFrames(t, p["frames-in"]), tr.cancelNeedle); ok {
			cancelledAt = at
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the halt's cancel never reached the session: %v",
				frameLines(stampedFrames(t, p["frames-in"])))
		}
		time.Sleep(25 * time.Millisecond)
	}
	assertStopLatency(t, "the "+tr.name+" cancel", haltedAt, cancelledAt)
	if n := probedToolStopsOf(cap); n != 1 {
		t.Errorf("cancel frames = %d, want exactly one for the boundary", n)
	}

	// (c) The turn the cancel targets ends cancelled, read off the frames this
	// transport carries, in the runner the run started — the same process, and
	// no second spawn outcome. An alive check alone passes after a re-spawn.
	waitsFor(t, "the cancelled turn end", func() bool {
		ended, reason := probedTurnEndOf(cap)
		return ended && reason == tr.wantReason
	})
	if got := probePID(pidAtPark); got != processAlive {
		t.Errorf("the pre-halt host process %d reads %s, want %s — the halted run "+
			"keeps its session", pidAtPark, got, processAlive)
	}
	if got := spawnedPID(t, eng, runID); got != pidAtPark {
		t.Errorf("the run's spawn outcome pid = %d after the cancel, want the pre-halt "+
			"pid %d — the stop re-spawned the runner, so the session did not carry through",
			got, pidAtPark)
	}
	if n := startOutcomes(t, eng, runID); n != 1 {
		t.Errorf("spawn outcomes = %d after the cancel, want the run's one — a second "+
			"spawn is a re-spawn, not a cancelled turn", n)
	}

	// (b) The session really tried its second tool call, its own window closed,
	// and the call never started.
	waitsFor(t, "the session's second tool-call attempt", func() bool {
		return !fileGone(p["attempt"])
	})
	waitsFor(t, "the closing of the session's own window", func() bool {
		return !fileGone(p["window"])
	})
	for _, f := range probedBoundaryFrames(t, tr, p["frames-out"], "c2") {
		t.Errorf("tool call #2 started at %s, %s after the run_halted row and %s after the cancel "+
			"that stopped it: %s", f.at.Format(time.RFC3339), f.at.Sub(haltedAt),
			f.at.Sub(cancelledAt), f.line)
	}
	if !fileGone(p["mutation"]) {
		t.Error("the session's second tool call mutated its file — the halt never stopped new work")
	}

	// The runner is not killed: the stop is the turn, so the session the cancel
	// answered is still the one that hears the correction.
	if st := state(t, eng, runID); st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want the park to stand", st.Name())
	}
	if n := rowsByKind(t, eng, runID, journal.KindRunHalted); n != 1 {
		t.Errorf("run_halted rows = %d, want the park's one", n)
	}

	// The operator's correction resumes this same session: the same host process
	// answers it, and the run records no second spawn.
	if err := a.Steer(ctx, eng, runID, "the operator's ruling: ship as a patch"); err != nil {
		t.Fatalf("the correction's steer: %v", err)
	}
	waitsFor(t, "the correction's resume", func() bool {
		return state(t, eng, runID).Name() == "running"
	})
	if got := spawnedPID(t, eng, runID); got != pidAtPark {
		t.Errorf("the run's spawn outcome pid = %d after the correction, want the "+
			"pre-halt pid %d — the correction reached a re-spawned runner, not the "+
			"session the cancel answered", got, pidAtPark)
	}
	if n := startOutcomes(t, eng, runID); n != 1 {
		t.Errorf("spawn outcomes = %d after the correction, want the run's one", n)
	}
	if got := probePID(pidAtPark); got != processAlive {
		t.Errorf("the pre-halt host process %d reads %s after the correction, want %s — "+
			"the same session carries through the halt", pidAtPark, got, processAlive)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		lines := frameLines(stampedFrames(t, p["frames-in"]))
		if len(lines) >= 2 && strings.Contains(lines[len(lines)-1],
			"the operator's ruling: ship as a patch") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the correction frame never reached the session: %v", lines)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !fileGone(p["mutation"]) {
		t.Error("the session ran its second tool call on the resumed attempt — the halt card stands")
	}
	cancel()
	if err := <-done; err != nil && !isContextDone(err) {
		t.Errorf("supervise err = %v", err)
	}
}

// probedBoundaryFrames answers the logged frames that mean the session started
// the named tool call on this transport: the frame the transport's boundary
// decoder reads whose boundary ids carry the call.
func probedBoundaryFrames(t *testing.T, tr probedTransport, path, callID string) []stampedFrame {
	t.Helper()
	out := make([]stampedFrame, 0, 2)
	for _, f := range stampedFrames(t, path) {
		if !tr.boundary(f.line) {
			continue
		}
		for _, id := range tr.boundaryIDs(f.line) {
			if id == callID {
				out = append(out, f)
			}
		}
	}
	return out
}

// AC2 on Claude Code's stream-json route, at the standard of the operator's
// ruling. The child speaks probe P-CC-HALT-1's recorded frames: the init frame
// that names the session, the assistant `tool_use` boundary, and — on the
// client's `control_request` interrupt — the answered request, the stopped tool
// result, and the `result` frame that closes the turn
// `terminal_reason: "aborted_tools"`.
func TestSuperviseParkedRunCancelsTheClaudeCodeTurnOfTheProductionSession(t *testing.T) {
	probedCancelProof(t, ccTransport, "CDT-882-CC",
		`{"type":"system","subtype":"init","session_id":"s-cc-1"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"Bash"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c2","name":"Bash"}]}}`,
		[]string{
			`send '{"type":"control_response","response":{"subtype":"success",` +
				`"request_id":"chiefd-halt-cancel","response":{"still_queued":[]}}}'`,
			`send '{"type":"user","message":{"content":[{"type":"tool_result",` +
				`"tool_use_id":"c1","content":"The call was stopped while running.","is_error":true}]}}'`,
			`send '{"type":"result","subtype":"error_during_execution","is_error":true,` +
				`"terminal_reason":"aborted_tools","stop_reason":"tool_use"}'`,
		},
	)
}

// AC4 on omp's RPC route, at the same standard. The child speaks probe
// P-OMP-HALT-1's recorded frames: the ready frame, the `tool_execution_start`
// boundary, and — on the client's `abort` command — the closed tool call, the
// answered command, the `prompt_result` with `status: "aborted"`, and
// `session_settled`.
func TestSuperviseParkedRunCancelsTheOmpTurnOfTheProductionSession(t *testing.T) {
	probedCancelProof(t, ompTransport, "CDT-882-OMP",
		`{"type":"ready","protocolVersion":1}`,
		`{"type":"tool_execution_start","toolCallId":"c1","toolName":"bash"}`,
		`{"type":"tool_execution_start","toolCallId":"c2","toolName":"bash"}`,
		[]string{
			`send '{"type":"tool_execution_end","toolCallId":"c1","isError":true,` +
				`"result":{"content":[{"type":"text","text":"[aborted]"}]}}'`,
			`send '{"id":"chiefd-halt-abort","type":"response","command":"abort","success":true}'`,
			`send '{"type":"prompt_result","id":"p1","agentInvoked":true,"status":"aborted",` +
				`"sessionSettled":true}'`,
			`send '{"type":"session_settled"}'`,
		},
	)
}

// AC5, the inert host: a transport whose spec carries no probe-proven cancel
// frame writes NOTHING at the halt. The session takes its boundary and runs its
// second call (the control shape), and the proof is that no frame at all reaches
// the child, the runner is never killed, and the park stands — the halt card is
// the stop there, never a frame. This is the fail-closed shape every host
// outside the proven set keeps.
func TestSuperviseParkedRunWritesNoCancelFrameForAHostWithNoProvenSeam(t *testing.T) {
	eng := newEngine(t)
	runID := "CDT-882-INERT"
	ticket := "CDT-644"
	writeCards(t, ticket,
		cardLineStamp(t, ticket, "halt", "7", "auto", "orchestrator", "null", currentAttemptTS()))

	p := probedPaths(t, "inert")
	cap := inertCapture()
	script := probedScript(p,
		`{"type":"system","subtype":"init","session_id":"s-inert"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"Bash"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c2","name":"Bash"}]}}`,
		`"request":{"subtype":"interrupt"}`,
		[]string{`send '{"type":"control_response","response":{"subtype":"success"}}'`})
	a := &Agent{Runner: Native{Stdout: cap, Stderr: io.Discard}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- a.Supervise(ctx, eng, startReq(runID, script))
	}()

	lastMarkers := func() string {
		return fmt.Sprintf("last observed markers: attempt=%t window=%t mutation=%t",
			!fileGone(p["attempt"]), !fileGone(p["window"]), !fileGone(p["mutation"]))
	}
	waitsForWithin(t, "the halt card to park the run", testutil.LoadBound(waitsForDeadline), func() bool {
		return state(t, eng, runID).Name() == "halted:workflow_halt"
	}, lastMarkers)
	// The boundary landed, the session tried its second call, and its window
	// closed without a cancel; the mutation marker lands after that window.
	waitsForWithin(t, "the session's second tool-call attempt", testutil.LoadBound(waitsForDeadline), func() bool {
		return !fileGone(p["attempt"])
	}, lastMarkers)
	waitsForWithin(t, "the second tool call's mutation", testutil.LoadBound(waitsForDeadline), func() bool {
		return !fileGone(p["mutation"])
	}, lastMarkers)
	if n := probedToolStopsOf(cap); n != 0 {
		t.Errorf("cancel frames = %d, want none from a host with no proven seam", n)
	}
	if lines := frameLines(stampedFrames(t, p["frames-in"])); len(lines) != 0 {
		t.Errorf("the inert transport was sent %d frame(s), want nothing: %v", len(lines), lines)
	}
	// The session ran its second call: on an inert transport the halt card is
	// the stop, so nothing here prevented the work.
	if fileGone(p["mutation"]) {
		t.Error("the inert host's session never ran its second call, want the control shape")
	}
	if got := probePID(spawnedPID(t, eng, runID)); got != processAlive {
		t.Errorf("the host process reads %s, want %s — the halt never killed the runner",
			got, processAlive)
	}
	if st := state(t, eng, runID); st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want the park to stand", st.Name())
	}
	cancel()
	if err := <-done; err != nil && !isContextDone(err) {
		t.Errorf("supervise err = %v", err)
	}
}
