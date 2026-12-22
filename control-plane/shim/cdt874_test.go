package shim

import (
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// The frames the fake Grok ACP script streams for the CDT-874 idle proof.
func cdt874TurnEndFrameLine() string {
	return `{"jsonrpc":"2.0","method":"` + acpwire.TurnEndChannel + `",` +
		`"params":{"update":{"sessionUpdate":"` + acpwire.TurnEndUpdate + `"}}}`
}

const cdt874PromptEndLine = `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`

func cdt874ToolFrameLine() string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"` +
		acpwire.ToolCallOpen + `"}}}`
}

// cdt874ShimScript is the fake Grok ACP session of the shim idle proof: one
// ready line, then one stdin line per command — TURNEND prints the extension
// channel's turn_completed frame, PROMPTEND the prompt-response stopReason
// frame, TOOL a tool_call frame — and nothing for any other line.
func cdt874ShimScript() string {
	return `printf 'ready\n'; ` +
		`while IFS= read -r line; do ` +
		`case "$line" in ` +
		`*CDT874TURNEND*) printf '%s\n' '` + cdt874TurnEndFrameLine() + `' ;; ` +
		`*CDT874PROMPTEND*) printf '%s\n' '` + cdt874PromptEndLine + `' ;; ` +
		`*CDT874TOOL*) printf '%s\n' '` + cdt874ToolFrameLine() + `' ;; ` +
		`esac; ` +
		`done; sleep 30`
}

func cdt874Bool(v bool) *bool { return &v }

func cdt874IdleText(v *bool) string {
	if v == nil {
		return "nil"
	}
	if *v {
		return "true"
	}
	return "false"
}

func cdt874IdleEq(got, want *bool) bool {
	if (got == nil) != (want == nil) {
		return false
	}
	if got == nil {
		return true
	}
	return *got == *want
}

// cdt874IdleIs reads the shim's reading once, after the event that sets it: a
// frame the test has just observed on a stream (the stdout pump feeds the
// reading before it publishes) or a write reply that returned after the clear.
// One read, no poll, no deadline (SPEC-060 CDT-891 AC3).
func cdt874IdleIs(t *testing.T, c *Client, want *bool) {
	t.Helper()
	rep, err := c.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !cdt874IdleEq(rep.Idle, want) {
		t.Fatalf("status idle = %s, want %s", cdt874IdleText(rep.Idle), cdt874IdleText(want))
	}
}

// cdt874StreamText reads a stream until it carries want, or until the stream
// ends: the frame is the event, so the read carries no wall-clock bound
// (SPEC-060 CDT-891 AC3).
func cdt874StreamText(t *testing.T, r io.Reader, want string) string {
	t.Helper()
	buf := make([]byte, 0, 4096)
	one := make([]byte, 1)
	for {
		n, err := r.Read(one)
		if n > 0 {
			buf = append(buf, one[0])
			if strings.Contains(string(buf), want) {
				return string(buf)
			}
		}
		if err != nil {
			t.Fatalf("stream carried %q, want %q (err %v)", buf, want, err)
		}
	}
}

// cdt874AttachStdout attaches the stdout stream. While the shim still holds the
// slot of a client that just left, the test waits on that slot's release event
// — the channel is closed when the client departs and when the runner's exit
// closes the stream, so every path ends (SPEC-060 CDT-891 AC3).
func cdt874AttachStdout(t *testing.T, c *Client, st *stream) *Stream {
	t.Helper()
	for {
		released := st.slotReleased()
		s, err := c.Attach(streamStdout)
		if err == nil {
			return s
		}
		if released == nil {
			t.Fatalf("attach: %v", err)
		}
		<-released
	}
}

// SPEC-058 AC1/AC2 (CDT-874-C3 Q1/Q2/Q5): the shim's status frame carries a
// sticky tri-state idle reading decoded off the runner's own stdout: nil before
// any boundary frame, &true after a decoded turn-end frame, &false after a
// decoded tool frame or a successful stdin write; a later turn-end re-arms it.
func TestCdt874ShimIdleStatusTriStateAndWriteClear(t *testing.T) {
	path := startShim(t, Spec{RunID: "run-cdt874-idle",
		Command: "/bin/sh", Args: []string{"-c", cdt874ShimScript()}})
	c := dialPath(t, path)
	defer func() { _, _ = c.Stop(0) }()

	// Before any boundary frame the shim names no reading — nil, never false.
	rep, err := c.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if rep.Idle != nil {
		t.Fatalf("idle before any boundary frame = %s, want nil", cdt874IdleText(rep.Idle))
	}

	s, err := c.Attach(streamStdout)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer s.Close()
	cdt874StreamText(t, s.Conn, "ready")

	// A decoded turn-end frame arms the reading: the frame observed on the
	// stream is the event, and the pump feeds the reading before it publishes.
	if _, err := c.Write("CDT874TURNEND\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	cdt874StreamText(t, s.Conn, acpwire.TurnEndUpdate)
	cdt874IdleIs(t, c, cdt874Bool(true))

	// A successful write clears it: the session is being worked, and the fake
	// session prints nothing for the plain line. The write reply returns after
	// the clear, so it is the event this reading is read behind.
	if _, err := c.Write("CDT874PLAIN\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	cdt874IdleIs(t, c, cdt874Bool(false))

	// A later decoded turn-end re-arms it.
	if _, err := c.Write("CDT874TURNEND\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	cdt874StreamText(t, s.Conn, acpwire.TurnEndUpdate)
	cdt874IdleIs(t, c, cdt874Bool(true))

	// A decoded tool frame clears it.
	if _, err := c.Write("CDT874TOOL\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	cdt874StreamText(t, s.Conn, acpwire.ToolCallOpen)
	cdt874IdleIs(t, c, cdt874Bool(false))

	// The prompt-response turn-end arm arms it too.
	if _, err := c.Write("CDT874PROMPTEND\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	cdt874StreamText(t, s.Conn, "stopReason")
	cdt874IdleIs(t, c, cdt874Bool(true))
}

// SPEC-058 AC2 (CDT-874-C3 Q5): the idle reading lives on the shim's own
// server, not on a connection — it survives a detach, keeps decoding the frames
// that land in the gap, and still answers after a reattach. Each gap frame is
// observed on the reattached stream, which hands over the gap's replay ahead of
// any live byte.
func TestCdt874ShimIdleSurvivesDetachGapAndReattach(t *testing.T) {
	streams := map[string]*stream{}
	path := startShimConfig(t, Config{Spec: Spec{RunID: "run-cdt874-sticky",
		Command: "/bin/sh", Args: []string{"-c", cdt874ShimScript()}}, streams: streams})
	out := streams[streamStdout]
	c := dialPath(t, path)
	defer func() { _, _ = c.Stop(0) }()

	// Arm the reading through a live frame on an attached stream, then detach it.
	s := cdt874AttachStdout(t, c, out)
	cdt874StreamText(t, s.Conn, "ready")
	if _, err := c.Write("CDT874TURNEND\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	cdt874StreamText(t, s.Conn, acpwire.TurnEndUpdate)
	cdt874IdleIs(t, c, cdt874Bool(true))
	_ = s.Close()

	// A different connection reads the same sticky reading: the reading lives on
	// the server, not on the connection that armed it.
	cdt874IdleIs(t, c, cdt874Bool(true))

	// A tool frame written while no client is attached clears the reading, and
	// the reattach's stream — the gap's replay ahead of any live byte — carries
	// it. The frame on that stream is the event; the replay count is not, since
	// a frame published after the attach arrives live (the counts are pinned by
	// the gap tests in shim_test.go).
	if _, err := c.Write("CDT874TOOL\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	s2 := cdt874AttachStdout(t, c, out)
	defer s2.Close()
	cdt874StreamText(t, s2.Conn, acpwire.ToolCallOpen)
	cdt874IdleIs(t, c, cdt874Bool(false))

	// A turn-end written into the second gap re-arms the reading, observed the
	// same way through the third attach.
	_ = s2.Close()
	if _, err := c.Write("CDT874TURNEND\n", 0); err != nil {
		t.Fatalf("write: %v", err)
	}
	s3 := cdt874AttachStdout(t, c, out)
	defer s3.Close()
	cdt874StreamText(t, s3.Conn, acpwire.TurnEndUpdate)
	cdt874IdleIs(t, c, cdt874Bool(true))
}

// SPEC-058 AC2 (CDT-874-C3 Q1/Q2/Q9): the wire shape is additive on protocol
// version 1 — an old shim's reply with no idle key decodes to nil (unknown),
// nil omits the key, and an explicit false is written `"idle":false`.
func TestCdt874ReplyIdleWireShape(t *testing.T) {
	var old Reply
	if err := json.Unmarshal([]byte(`{"ok":true,"version":1,"run_id":"r","running":true}`),
		&old); err != nil {
		t.Fatalf("decode an old shim reply: %v", err)
	}
	if old.Idle != nil {
		t.Fatalf("old shim reply idle = %s, want nil", cdt874IdleText(old.Idle))
	}
	if ProtocolVersion != 1 {
		t.Errorf("ProtocolVersion = %d, want 1: Reply.Idle is additive (Q1)", ProtocolVersion)
	}

	noReading, err := json.Marshal(Reply{OK: true, Version: ProtocolVersion, Running: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(noReading), `"idle"`) {
		t.Errorf("nil idle serialized a key: %s", noReading)
	}
	withFalse, err := json.Marshal(Reply{OK: true, Running: true, Idle: cdt874Bool(false)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withFalse), `"idle":false`) {
		t.Errorf("false idle did not serialize explicitly: %s", withFalse)
	}
	withTrue, err := json.Marshal(Reply{OK: true, Running: true, Idle: cdt874Bool(true)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withTrue), `"idle":true`) {
		t.Errorf("true idle did not serialize: %s", withTrue)
	}
	var round Reply
	if err := json.Unmarshal(withFalse, &round); err != nil || round.Idle == nil || *round.Idle {
		t.Errorf("explicit false round trip = %s (err %v), want a non-nil false",
			cdt874IdleText(round.Idle), err)
	}
}

// SPEC-058 AC1/AC2 (CDT-874-C3 Q5): idleReading decodes a frame split across
// stdout chunks, keeps its partial line bounded, and never holds a reading on
// an unfinished line.
func TestCdt874IdleReadingChunkBoundariesAndBound(t *testing.T) {
	var r idleReading
	if got := r.snapshot(); got != nil {
		t.Fatalf("fresh reading = %s, want nil", cdt874IdleText(got))
	}
	turn := cdt874TurnEndFrameLine()
	cut := len(turn) / 2
	r.feed([]byte(turn[:cut]))
	if got := r.snapshot(); got != nil {
		t.Fatalf("a partial line named a reading: %s", cdt874IdleText(got))
	}
	r.feed([]byte(turn[cut:]))
	if got := r.snapshot(); got != nil {
		t.Fatalf("a frame without its newline named a reading: %s", cdt874IdleText(got))
	}
	r.feed([]byte("\n"))
	if got := r.snapshot(); got == nil || !*got {
		t.Fatalf("armed reading = %s, want true", cdt874IdleText(got))
	}

	// The prompt-response turn-end arm arms it too, split across chunks.
	prompt := cdt874PromptEndLine
	r.clear()
	r.feed([]byte(prompt[:7]))
	r.feed([]byte(prompt[7:20]))
	r.feed([]byte(prompt[20:] + "\n"))
	if got := r.snapshot(); got == nil || !*got {
		t.Fatalf("prompt-response turn end = %s, want true", cdt874IdleText(got))
	}

	// A tool frame clears it, split across chunks and behind another frame.
	tool := cdt874ToolFrameLine()
	r.clear()
	r.feed([]byte(turn + "\n" + tool[:10]))
	r.feed([]byte(tool[10:] + "\n"))
	if got := r.snapshot(); got == nil || *got {
		t.Fatalf("tool frame reading = %s, want false", cdt874IdleText(got))
	}

	// clear() on an unknown reading leaves it nil — unknown is not false.
	var fresh idleReading
	fresh.clear()
	if got := fresh.snapshot(); got != nil {
		t.Fatalf("clear on unknown = %s, want nil", cdt874IdleText(got))
	}

	// The partial line is bounded: an oversized line loses its excess bytes and
	// a later boundary frame still decodes.
	var bounded idleReading
	bounded.feed([]byte(strings.Repeat("x", idleLineCap+1000)))
	if len(bounded.line) != idleLineCap {
		t.Fatalf("partial line = %d bytes, want bounded at %d", len(bounded.line), idleLineCap)
	}
	bounded.feed([]byte("\n" + turn + "\n"))
	if got := bounded.snapshot(); got == nil || !*got {
		t.Fatalf("frame after an oversized line = %s, want true", cdt874IdleText(got))
	}
}

// gatedStdin is a runner stdin the test releases: Write blocks inside the write,
// which is the window a reply frame lands in under CPU load.
type gatedStdin struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *gatedStdin) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return len(p), nil
}

func (w *gatedStdin) Close() error { return nil }

// SPEC-060 AC2 (CDT-891): the clear of a successful stdin write is ordered
// before any frame the runner prints in response to those bytes. The pin blocks
// the write, feeds the reply frame that write provokes through the window, and
// releases the write: the clear-after-write ordering wipes that frame's arm.
func TestCdt874IdleWriteClearIsOrderedBeforeTheReplyFrame(t *testing.T) {
	s := &server{}
	gate := &gatedStdin{entered: make(chan struct{}), release: make(chan struct{})}
	s.stdin = gate

	done := make(chan Reply, 1)
	go func() { done <- s.write("CDT874TURNEND\n", 0) }()

	<-gate.entered
	s.idle.feed([]byte(cdt874TurnEndFrameLine() + "\n"))
	close(gate.release)

	if rep := <-done; !rep.OK {
		t.Fatalf("the write reply = %+v, want OK", rep)
	}
	if got := s.idle.snapshot(); got == nil || !*got {
		t.Fatalf("idle after the reply frame and the write's clear = %s, want true: "+
			"the write's clear wiped the runner's answer (SPEC-060 AC2)", cdt874IdleText(got))
	}
}
