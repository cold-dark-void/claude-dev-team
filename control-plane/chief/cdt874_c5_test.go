package chief

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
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
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// SPEC-058 AC1 (CDT-874-C5): the hermetic end-to-end regression proof. A run
// parked at halted:workflow_halt whose fake Grok session sits idle is taken
// over on the REAL shim reattach route (shim.Serve's socket, Probe → adopt →
// the reattached capture seeded from the shim's own reading), and the
// correction it was owed before the takeover is written on the adopted
// supervision's first tick — the state the CDT-867 incident left undelivered
// forever.
//
// This file is the epic's regression proof, so it is written to compile at the
// epic baseline (21a049c6) and fail there on behavior alone: it names no C2/C3/
// C4 production symbol. The shim's idle reading is read off the wire as a raw
// status frame decoded into a map, and the capture's reading is asked of
// Capture.Idle, which the baseline already carries (C1).
//
// The cdt855/cdt874 fixtures are reused, never edited; every new symbol here is
// cdt874C5*-prefixed. Hermetic: a short temp root for the shim's socket,
// ephemeral httptest servers, a /bin/sh fake Grok, one journal — never a live
// chiefd, a live journal, or ~/.chiefd.

// cdt874C5SocketRootPrefix is the temp root's prefix. The shim's socket path
// carries the sockaddr_un limit (108 bytes), so the root stays short and every
// run id stays short; cdt874C5Engine asserts the bound it binds.
const cdt874C5SocketRootPrefix = "c5-"

// cdt874C5TurnEnd is the prompt answer that ends the premise turn: a response
// with a stopReason and no method is Grok's turn-end frame, and with no tool
// frame on the stream it leaves the session idle.
const cdt874C5TurnEnd = `{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`

// cdt874C5Files names the seam files the proofs read: every frame the fake Grok
// session consumes (one line, in order), the marker that says the premise turn
// ended, the marker that says a tool call opened, and the echo file the session
// writes each consumed correction's text into.
type cdt874C5Files struct{ frames, turnEnd, block, echo string }

// cdt874C5SetEnv names the seam files and hands their names to the child
// through the environment the shim passes on.
func cdt874C5SetEnv(t *testing.T) cdt874C5Files {
	t.Helper()
	dir := t.TempDir()
	f := cdt874C5Files{
		frames:  filepath.Join(dir, "frames.txt"),
		turnEnd: filepath.Join(dir, "turn_end.marker"),
		block:   filepath.Join(dir, "block.marker"),
		echo:    filepath.Join(dir, "echo.txt"),
	}
	t.Setenv("CDT874C5_FRAMES", f.frames)
	t.Setenv("CDT874C5_TURNEND", f.turnEnd)
	t.Setenv("CDT874C5_BLOCK", f.block)
	t.Setenv("CDT874C5_ECHO", f.echo)
	return f
}

// cdt874C5Prelude is the handshake, the session/new answer, the premise read,
// and the turn-end frame: the idle shape the CDT-867 journal recorded, with no
// boundary frame after it. The marker lands in the same breath as the frame.
func cdt874C5Prelude() string {
	return acpHandshakeDrain +
		`printf '%s\n' '` + cdt855SessionResp + `'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT874C5_FRAMES"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt874C5TurnEnd + `'; ` +
		`: > "$CDT874C5_TURNEND"; `
}

// cdt874C5Tail is the idle session taking corrections: every stdin line is
// appended to the frames file, its text is echoed as an agent_message_chunk
// (also appended to the echo file), and the frame's own request id is answered
// with the turn-end frame — the injected witness, which re-arms the idle
// reading for the next correction.
func cdt874C5Tail() string {
	return `while IFS= read -r s; do printf '%s\n' "$s" >> "$CDT874C5_FRAMES"; ` +
		`msg=$(printf '%s' "$s" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
		`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID +
		`","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ECHO '"$msg"'\n"}}}}'` +
		` | tee -a "$CDT874C5_ECHO"; ` +
		`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; ` +
		`done; sleep 20`
}

// cdt874C5IdleScript is the takeover proof's session: an idle session that
// answers every correction it is handed and streams nothing on its own.
func cdt874C5IdleScript() string { return cdt874C5Prelude() + cdt874C5Tail() }

// cdt874C5BusyScript is AC2's session: the premise turn ends, then a tool_call
// frame opens an open tool call (which clears the idle reading), the completion
// boundary lands 2.5 s later, and only then does the session read its stdin.
func cdt874C5BusyScript() string {
	return cdt874C5Prelude() +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`: > "$CDT874C5_BLOCK"; ` +
		`sleep 2.5; ` +
		`printf '%s\n' '` + cdt855ToolDone + `'; ` +
		cdt874C5Tail()
}

// cdt874C5BlockedScript is the never-delivered session: the turn ends, a tool
// call opens, and no completion frame and no further turn end ever land. The
// session never reads its stdin again.
func cdt874C5BlockedScript() string {
	return cdt874C5Prelude() +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`: > "$CDT874C5_BLOCK"; ` +
		`sleep 20`
}

// cdt874C5HostCLI writes the fake Grok host executable: it is named grok, so
// the spawn record names a host the adapter can launch and reattach to, and its
// body is the script handed through the environment.
func cdt874C5HostCLI(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "grok")
	body := "#!/bin/sh\nexec sh -c \"$CDT874C5_SCRIPT\"\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CDT874C5_SCRIPT", script)
	return path
}

// cdt874C5Engine is newEngine over a short record root: the shim's socket path
// is <root>/.claude/runs/shim/<run id>/shim.sock and the unix-socket limit is
// 108 bytes, which a t.TempDir() root can pass.
func cdt874C5Engine(t *testing.T) *journal.Engine {
	t.Helper()
	root, err := os.MkdirTemp("", cdt874C5SocketRootPrefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	t.Setenv("DEVTEAM_MROOT", root)
	t.Setenv("DEVTEAM_RUN_DB", filepath.Join(root, "run.db"))
	t.Setenv("DEVTEAM_RUNNER", "native")
	eng, err := journal.OpenPath(context.Background(), os.Getenv("DEVTEAM_RUN_DB"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	t.Setenv("DEVTEAM_STALL_LIMIT", "270")
	return eng
}

// cdt874C5Harness owns one run's in-process shim: the Serve goroutine, its
// context, and the client the harness keeps for its own probes (the wire status
// reading, the runner pid, the stream-free gate, and the stop that ends the
// test). The shim, not the test, owns the host process — the whole point of the
// route this file proves.
type cdt874C5Harness struct {
	t     *testing.T
	eng   *journal.Engine
	runID string

	mu       sync.Mutex
	launches int
	lastSpec shim.Spec
	path     string
	client   *shim.Client
	cancel   context.CancelFunc
	done     chan error
}

// cdt874C5NewHarness returns the harness of one run and registers the cleanup
// that ends the runner through its shim, so no shim, runner, or socket
// outlives the test.
func cdt874C5NewHarness(t *testing.T, eng *journal.Engine, runID string) *cdt874C5Harness {
	t.Helper()
	if fits, path := shim.SocketPathFits(runID); !fits {
		t.Fatalf("the shim socket path of run %s is not bindable: %s", runID, path)
	}
	h := &cdt874C5Harness{t: t, eng: eng, runID: runID}
	t.Cleanup(h.shutdown)
	return h
}

// cdt874C5Launch is the shimLaunch seam: it serves the run's shim in this
// process over the spec the runner was handed, then dials the socket it bound.
// The spec is the runner's own — the shim's owner record is the journal that
// spawned it (SPEC-052 CDT-841 AC2), which is the record the takeover's probe
// reads before it reattaches.
func (h *cdt874C5Harness) cdt874C5Launch(spec shim.Spec) (agent.ShimConn, error) {
	h.mu.Lock()
	h.launches++
	h.lastSpec = spec
	h.mu.Unlock()
	if spec.Owner != h.eng.Path() {
		h.t.Errorf("the shim spec names owner %q, want the journal that spawned it %q",
			spec.Owner, h.eng.Path())
	}
	path, err := shim.SocketPath(spec.RunID)
	if err != nil {
		return nil, err
	}
	serveCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- shim.Serve(serveCtx, shim.Config{Spec: spec, Logf: h.t.Logf})
	}()
	h.mu.Lock()
	h.path, h.cancel, h.done = path, cancel, done
	h.mu.Unlock()
	client, err := shim.DialBound(spec.RunID, 10*time.Second)
	if err != nil {
		cancel()
		return nil, err
	}
	h.mu.Lock()
	h.client = client
	h.mu.Unlock()
	return client, nil
}

// cdt874C5Attach is the shimAttach seam: reconnect to the run's live shim with
// no spawn, over a connection that rides out the quiet shutdown's detach race.
func (h *cdt874C5Harness) cdt874C5Attach(runID string) (agent.ShimConn, error) {
	client, err := shim.DialBound(runID, 5*time.Second)
	if err != nil {
		return nil, err
	}
	return &cdt874C5RetryConn{ShimConn: client}, nil
}

// cdt874C5Status reads the shim's raw status frame off the wire.
func (h *cdt874C5Harness) cdt874C5Status() map[string]any {
	h.mu.Lock()
	path := h.path
	h.mu.Unlock()
	if path == "" {
		return nil
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		return nil
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte(`{"version":1,"op":"status"}` + "\n")); err != nil {
		return nil
	}
	var rep map[string]any
	if json.NewDecoder(bufio.NewReader(conn)).Decode(&rep) != nil {
		return nil
	}
	return rep
}

// cdt874C5RunnerPID is the runner pid the shim answers for.
func (h *cdt874C5Harness) cdt874C5RunnerPID(t *testing.T) int {
	t.Helper()
	rep := h.cdt874C5Status()
	if rep == nil {
		t.Fatal("the run's shim answers no status")
	}
	pid, _ := rep["pid"].(float64)
	if pid <= 0 {
		t.Fatalf("the shim's status answers runner pid %v: %v", rep["pid"], rep)
	}
	return int(pid)
}

// cdt874C5AwaitReleased gates the takeover sequence on the quiet shutdown:
// chiefd #1's Detach closes its two streams and the shim learns of it by
// reading each stream's EOF. Attaching the stderr stream succeeds only once
// that slot is free, which is the reading that says no supervision of the old
// chiefd is left to deliver a correction. The probe stream is closed at once:
// the taking-over chiefd needs the slot.
func (h *cdt874C5Harness) cdt874C5AwaitReleased(t *testing.T) {
	t.Helper()
	h.mu.Lock()
	client := h.client
	h.mu.Unlock()
	if client == nil {
		t.Fatal("the run has no shim to await")
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		s, err := client.Attach(shim.OpStderr)
		if err == nil {
			_ = s.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the first chiefd never released the shim's streams: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// shutdown ends the run's runner through its shim, ends the shim, and waits for
// it: the shim ends with its runner and removes its own socket.
func (h *cdt874C5Harness) shutdown() {
	h.mu.Lock()
	client, cancel, done := h.client, h.cancel, h.done
	h.client = nil
	h.mu.Unlock()
	if client != nil {
		if _, err := client.Stop(2 * time.Second); err != nil {
			h.t.Logf("the harness's stop of the run's shim: %v", err)
		}
	}
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			h.t.Errorf("the run's shim never ended after the stop")
		}
	}
}

// cdt874C5AttachBound bounds one reattach's ride over the detach window.
const cdt874C5AttachBound = 5 * time.Second

// cdt874C5RetryConn is the reattach's connection. The quiet shutdown's Detach
// closes the streams and the shim frees each slot only when it reads that
// stream's EOF, so an attach that lands inside the window is refused ("a client
// is already attached to this stream"); the reattach rides it out.
type cdt874C5RetryConn struct{ agent.ShimConn }

func (c *cdt874C5RetryConn) Attach(name string) (*shim.Stream, error) {
	deadline := time.Now().Add(cdt874C5AttachBound)
	for {
		s, err := c.ShimConn.Attach(name)
		if err == nil {
			return s, nil
		}
		if !strings.Contains(err.Error(), "already attached") || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cdt874C5Seam is the node-agent seam of both chiefds over the real shim. The
// embedded hostadapter.Client selects the runner for each verb — the production
// runnerFor clones the ShimRunner with the run's own capture as its stdout sink,
// which is what lets the adoption's fresh status seed that capture — and this
// seam keeps the capture each verb was handed, plus the record of the reattach.
type cdt874C5Seam struct {
	hostadapter.Client
	hostCLI string
	runner  *agent.ShimRunner
	frames  string

	mu         sync.Mutex
	launches   int
	adopts     []agent.StartRequest
	supervised *hostadapter.Capture
	entry      cdt874C5Entry
}

// cdt874C5Entry is what the reattach's verb was handed, and what the session
// had consumed, at the moment the adopted supervision took over: the readings
// before its first tick can move any of them.
type cdt874C5Entry struct {
	cap    *hostadapter.Capture
	idle   bool
	named  bool
	turnTS string
	frames []string
}

func (s *cdt874C5Seam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	s.mu.Lock()
	s.launches++
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		s.supervised = cap
	}
	s.mu.Unlock()
	req.Command, req.Args = s.hostCLI, nil
	return s.Client.Supervise(ctx, eng, req, sessionOut)
}

// AdoptSupervise records the reattach — the request it carries, the capture it
// was handed with the readings it carried, and the frames the session had
// consumed — at the entry moment, before the adopted supervision's first tick
// can move any of them; then it rides the embedded client's own reattach verb.
func (s *cdt874C5Seam) AdoptSupervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	s.mu.Lock()
	s.adopts = append(s.adopts, req)
	s.entry.frames = cdt874C5ReadLines(s.frames)
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		s.entry.cap = cap
		s.entry.idle, s.entry.named = cap.Idle()
		s.entry.turnTS = cap.TurnEndTS()
	}
	s.mu.Unlock()
	return s.Client.AdoptSupervise(ctx, eng, req, sessionOut)
}

// cdt874C5ReadLines is one seam file's trimmed non-empty lines, read from a
// supervision goroutine: an absent file is no lines, never a failure.
func cdt874C5ReadLines(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}

func (s *cdt874C5Seam) adopted() []agent.StartRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agent.StartRequest(nil), s.adopts...)
}

func (s *cdt874C5Seam) spawnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.launches
}

// entryReading is the reattach's entry moment. A nil capture says no reattach
// handed the verb a capture.
func (s *cdt874C5Seam) entryReading() cdt874C5Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entry
}

func (s *cdt874C5Seam) supervisedCap() *hostadapter.Capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.supervised
}

// cdt874C5Chief builds one chiefd over the run's shim: its own node agent, its
// own adapter, its own base context — the chiefd lifetime the takeover ends —
// and a shim-backed runner whose launch and attach ride the harness. Shims stays
// nil, so the takeover scan reads the real socket directory.
func cdt874C5Chief(t *testing.T, eng *journal.Engine, runID, hostCLI string,
	files cdt874C5Files, h *cdt874C5Harness) (*Chief, *cdt874C5Seam, context.CancelFunc) {
	t.Helper()
	runner := &agent.ShimRunner{
		Native:    agent.Native{Stderr: io.Discard},
		Launch:    h.cdt874C5Launch,
		Attach:    h.cdt874C5Attach,
		Available: func() (bool, string) { return true, "" },
		Warn:      io.Discard,
	}
	a := &agent.Agent{Runner: runner}
	seam := &cdt874C5Seam{Client: hostadapter.Client{A: a}, hostCLI: hostCLI,
		runner: runner, frames: files.frames}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 20 * time.Second
	base, cancel := context.WithCancel(context.Background())
	c.baseCtx = base
	return c, seam, cancel
}

// cdt874C5Start routes one Grok defect run and waits for the phase the proofs
// start from: the runner recorded, the session id journaled, and the named
// marker landed. It then crosses a second boundary, so a correction queued after
// this point carries a queue stamp strictly later than the boundary frames the
// capture holds — the CDT-867 shape, where nothing at/after the stamp exists.
func cdt874C5Start(t *testing.T, eng *journal.Engine, c *Chief, runID, marker string) {
	t.Helper()
	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "CDT-874-C5 idle takeover", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.RunID != runID {
		t.Fatalf("run id = %q, want %q", res.RunID, runID)
	}
	deadline := time.Now().Add(20 * time.Second)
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
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session never reached %s", marker)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(1100 * time.Millisecond)
}

// cdt874C5Park journals the workflow halt under the run's live lease: the
// operator's gate, the state the CDT-867 run sat in. The supervisor keeps its
// lease and keeps ticking on a parked run, which is why the pre-takeover
// correction is posted only after the old chiefd is gone.
func cdt874C5Park(t *testing.T, eng *journal.Engine, runID, detail string) {
	t.Helper()
	ctx := context.Background()
	st, err := eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	m := run.New(eng, runID)
	if err := m.Halt(ctx, st.Owner, st.Token, run.ReasonWorkflowHalt, detail); err != nil {
		t.Fatalf("park the run: %v", err)
	}
	st, err = eng.RunState(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != journal.StatusHalted || st.Halt.Reason != run.ReasonWorkflowHalt {
		t.Fatalf("parked run = %s (%+v), want halted:workflow_halt", st.Name(), st.Halt)
	}
}

// cdt874C5WireIdle reads the shim's idle reading off the wire: one raw status
// frame, decoded as a map, so the reading is named without a typed field the
// baseline build does not carry. The second answer is the key's presence — the
// absent key is the pre-C3 shim's shape.
func cdt874C5WireIdle(t *testing.T, h *cdt874C5Harness) (idle *bool, present bool) {
	t.Helper()
	rep := h.cdt874C5Status()
	if rep == nil {
		return nil, false
	}
	v, ok := rep["idle"]
	if !ok {
		return nil, false
	}
	b, ok := v.(bool)
	if !ok {
		return nil, true
	}
	return &b, true
}

// cdt874C5AwaitIdle waits for the shim to name the wanted idle reading on the
// wire — the reading a restarted chiefd's probe reads.
func cdt874C5AwaitIdle(t *testing.T, h *cdt874C5Harness, want bool) *bool {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var last string
	for {
		idle, present := cdt874C5WireIdle(t, h)
		if present && idle != nil && *idle == want {
			return idle
		}
		switch {
		case !present:
			last = `the "idle" key is absent`
		case idle == nil:
			last = `the "idle" key is not a bool`
		default:
			last = fmt.Sprintf("idle=%v", *idle)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shim never named idle=%v on the wire: %s", want, last)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// cdt874C5AwaitCaptureIdle polls one capture for a named idle reading.
func cdt874C5AwaitCaptureIdle(t *testing.T, cap *hostadapter.Capture, want bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	idle, named := false, false
	for {
		if cap != nil {
			idle, named = cap.Idle()
			if named && idle == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the capture never read idle=%v (last idle=%v named=%v)", want, idle, named)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// cdt874C5Intent is one agent.steer intent row: the journal seq that pairs it
// with its outcome, the frame's request id, the correction text, and the queue
// stamp.
type cdt874C5Intent struct {
	Seq      int64
	FrameID  int
	Message  string
	QueuedTS string
}

// cdt874C5SteerIntents is one run's agent.steer intent rows, oldest first.
func cdt874C5SteerIntents(t *testing.T, eng *journal.Engine, runID string) []cdt874C5Intent {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []cdt874C5Intent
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
		out = append(out, cdt874C5Intent{Seq: ev.Seq, FrameID: agent.FrameRequestID(ef.Intent.Message),
			Message: ef.Intent.Message, QueuedTS: ev.TS})
	}
	return out
}

// cdt874C5SteerOutcomes is one run's agent.steer outcome rows, keyed by the
// intent seq each one names.
func cdt874C5SteerOutcomes(t *testing.T, eng *journal.Engine,
	runID string) map[int64]map[string]any {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[int64]map[string]any{}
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
			ef.IntentSeq == 0 || len(ef.Outcome) == 0 {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(ef.Outcome, &payload) != nil {
			payload = map[string]any{}
		}
		payload["__at"] = ev.TS
		out[ef.IntentSeq] = payload
	}
	return out
}

// cdt874C5RoadRows counts one run's stint_started rows whose label carries the
// given text — the road the takeover proved itself on.
func cdt874C5RoadRows(t *testing.T, eng *journal.Engine, runID, label string) int {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range events {
		if ev.Kind != journal.KindStintStarted {
			continue
		}
		var p journal.StintPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil &&
			strings.Contains(p.Label, label) {
			n++
		}
	}
	return n
}

// cdt874C5HaltRows counts one run's run_halted rows: the vocabulary SPEC-058
// AC3 keeps closed — a bounded close pages the operator, it never halts a run.
func cdt874C5HaltRows(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range events {
		if ev.Kind == journal.KindRunHalted &&
			!strings.Contains(string(ev.Payload), run.ReasonWorkflowHalt) {
			n++
		}
	}
	return n
}

// cdt874C5RunState is one run's replayed state name.
func cdt874C5RunState(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return st.Name()
}

// ---------------------------------------------------------------------------
// AC1 — the owed correction crosses the takeover
// ---------------------------------------------------------------------------

// TestCdt874C5TakeoverIdleSessionDeliversBeforeAndAfterAdoption is the epic's
// end-to-end proof (SPEC-058 AC1, the CDT-867 incident shape):
//
//  1. a Grok run answers its premise with a turn-end frame and streams no
//     boundary frame after it — the session is idle, and the shim, which owns
//     the process, decodes that reading and keeps it;
//  2. the run is parked at halted:workflow_halt, its chiefd's process ends on a
//     quiet shutdown (the shim and its runner keep running, same pid), and only
//     then is correction #1 posted: the resume door moves the parked run back
//     to running and the agent.steer intent row lands — unwritten, because no
//     supervision is left to write it;
//  3. chiefd #2, a fresh Chief over the same journal with the real socket
//     probe, takes the run over on the reattach road; the shim's idle reading
//     rides the reattach into the adopted capture, whose first tick writes the
//     owed frame;
//  4. correction #2, posted after the adoption on a session that answered #1
//     and went idle again, is written on a later tick.
//
// Both corrections close injected with distinct request ids above the handshake
// ids, the premise's id, and every id the journal and the shim carried at the
// takeover; both texts echo exactly once; the pre-takeover intent is delivered
// exactly once — one consumed frame, one outcome row, no second handshake and
// no premise re-delivery.
func TestCdt874C5TakeoverIdleSessionDeliversBeforeAndAfterAdoption(t *testing.T) {
	const runID = "grok-cdt-874-c5-idle"
	const preMsg = "STEER-C5-PRE-874 the pre-takeover correction"
	const postMsg = "STEER-C5-POST-874 the post-adoption correction"
	eng := cdt874C5Engine(t)
	files := cdt874C5SetEnv(t)
	h := cdt874C5NewHarness(t, eng, runID)
	hostCLI := cdt874C5HostCLI(t, cdt874C5IdleScript())
	ctx := context.Background()

	// Chiefd #1: the process that opened the session and ran it idle.
	old, oldSeam, cancelOld := cdt874C5Chief(t, eng, runID, hostCLI, files, h)
	defer cancelOld()
	oldSrv := httptest.NewServer(old.Handler())
	defer oldSrv.Close()

	cdt874C5Start(t, eng, old, runID, files.turnEnd)
	cdt874C5AwaitIdle(t, h, true)
	cdt874C5AwaitCaptureIdle(t, oldSeam.supervisedCap(), true)
	premiseID := cdt855RAwaitFrames(t, files.frames, 1)[0]

	// Park the run at the workflow gate, then end chiefd #1's process. The
	// shim owns the runner, so it outlives the chiefd that spawned it.
	cdt874C5Park(t, eng, runID, "render-review gate")
	runnerPID := h.cdt874C5RunnerPID(t)
	cancelOld()
	h.cdt874C5AwaitReleased(t)
	if rep := h.cdt874C5Status(); rep == nil || rep["running"] != true {
		t.Fatalf("the shim's runner did not outlive the chiefd: %v", rep)
	}
	if pid := h.cdt874C5RunnerPID(t); pid != runnerPID {
		t.Fatalf("the runner pid moved across the chiefd's end: %d, want %d", pid, runnerPID)
	}

	// Correction #1, posted to the parked run through the old chiefd's own
	// surface: the resume door answers it and the intent row lands. No
	// supervision is left, so nothing is written.
	status, body := postStatus(t, oldSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+preMsg+`"}`)
	if status != 202 {
		t.Fatalf("POST the pre-takeover correction = %d %s, want 202", status, body)
	}
	if got := cdt874C5RunState(t, eng, runID); got != "running" {
		t.Errorf("state after the pre-takeover correction = %q, want running: "+
			"a correction on a parked run resumes it", got)
	}
	preIntents := cdt874C5SteerIntents(t, eng, runID)
	if len(preIntents) != 1 {
		t.Fatalf("steer intents = %+v, want the one pre-takeover intent", preIntents)
	}
	if got := cdt874C5SteerOutcomes(t, eng, runID); len(got) != 0 {
		t.Errorf("steer outcome rows before the takeover = %v, want none: the intent is "+
			"owed, not delivered", got)
	}
	if got := correctionsOf(t, oldSrv, runID); len(got) != 1 ||
		got[0].State != CorrectionQueued {
		t.Fatalf("corrections before the takeover = %+v, want one queued entry", got)
	}
	if lines := cdt855RLines(t, files.frames); len(lines) != 1 {
		t.Errorf("the session consumed %+v before the takeover, want the premise alone: "+
			"the owed frame must not reach the child pre-takeover", lines)
	}

	// The takeover moment: every id the journal carries, the id the shim was
	// told about, and the live runner the shim answers for.
	journaled := cdt855RJournalIDs(t, eng, runID)
	cdt855RMarkHandshake(journaled)
	maxJournaled := 0
	for id := range journaled {
		if id > maxJournaled {
			maxJournaled = id
		}
	}
	shimInflight := 0
	if rep := h.cdt874C5Status(); rep != nil {
		if v, ok := rep["request_id"].(float64); ok {
			shimInflight = int(v)
		}
	}
	beforeIntents := startIntents(t, eng, runID)
	t.Logf("at the takeover: journaled ids max %d of %v, shim in-flight %d, premise id %d, "+
		"runner pid %d", maxJournaled, journaled, shimInflight, premiseID, runnerPID)
	cdt855TMarkSupervisorGone(t, runID)

	// Chiefd #2: a fresh Chief, adapter, and node agent over the same journal,
	// reading the real socket directory (Shims stays nil).
	next, seam, cancelNext := cdt874C5Chief(t, eng, runID, hostCLI, files, h)
	defer cancelNext()
	next.Now = takeoverClock(cdt855TScanClock)
	if _, ok := runRecordOf(next, runID); ok {
		t.Fatal("the taking-over chief holds an in-memory record of the run")
	}
	nextSrv := httptest.NewServer(next.Handler())
	defer nextSrv.Close()

	restore := cdt855TOwnerGone(t)
	rep, err := next.TakeoverScan(ctx)
	restore()
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Fatalf("taken = %v, want the run with the live shim (%s)", got, joinReport(rep))
	}
	if reason := rep.Taken[0].Reason; !strings.Contains(reason, "reattached to the live shim") ||
		!strings.Contains(reason, fmt.Sprint(runnerPID)) {
		t.Errorf("the report names no reattach to the live runner: %q", reason)
	}
	if got := seam.adopted(); len(got) != 1 || got[0].Host != string(hostadapter.HostGrok) {
		t.Fatalf("adopted requests = %+v, want the one Grok reattach", got)
	}
	if got := seam.spawnCount(); got != 0 {
		t.Errorf("the taking-over chief spawned %d runners, want none: the reattach "+
			"rides the shim's process", got)
	}
	if got := startIntents(t, eng, runID); got != beforeIntents {
		t.Errorf("spawn intents = %d, want %d: the reattach spends no attempt",
			got, beforeIntents)
	}
	if got := cdt874C5RoadRows(t, eng, runID, "adopted attempt"); got != 1 {
		t.Errorf("the adoption's road rows = %d, want the one adopted-attempt stint", got)
	}

	// The shim's reading rode the reattach: at the verb's entry the adopted
	// capture is named idle and carries no turn-end stamp — the reading is the
	// seed, not a frame this capture decoded — and the session had consumed the
	// premise alone: the reattach writes no handshake, re-delivers no premise,
	// and writes the owed frame only from its first tick.
	entry := seam.entryReading()
	cap := entry.cap
	if cap == nil {
		t.Fatal("the reattach handed AdoptSupervise no capture")
	}
	if !entry.idle || !entry.named {
		t.Errorf("the adopted capture read idle=(%v,%v) at entry, want (true,true): the "+
			"shim's reading was not seeded (SPEC-058 AC2)", entry.idle, entry.named)
	}
	if entry.turnTS != "" {
		t.Errorf("the adopted capture's turn-end stamp at entry = %q, want \"\": the reading "+
			"is the seed, no frame was decoded by this capture", entry.turnTS)
	}
	if len(entry.frames) != 1 || !strings.Contains(entry.frames[0], "the defect premise") {
		t.Errorf("the session had consumed %q at the reattach, want the premise alone",
			entry.frames)
	}

	// The seed survives the ticks: several 100 ms polls with no frame arriving
	// from the session, and the reading stands.
	time.Sleep(500 * time.Millisecond)
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("the adopted capture read idle=(%v,%v) after several ticks, want (true,true)",
			idle, named)
	}
	preID := cdt855RAwaitFrames(t, files.frames, 2)[1]
	preGot := cdt855WaitCorrections(t, nextSrv, runID, 1, CorrectionInjected)[0]
	t.Logf("the owed correction crossed the takeover: frame id %d, queue stamp %s, at %s",
		preID, preGot.QueuedTS, preGot.At)

	// Q5: the session answered the owed frame — that answer is a turn-end frame,
	// so the adopted capture's own stream re-arms the reading. Cross the
	// stamp's second, so the next queue stamp is strictly later than the
	// turn-end stamp: the delivery can then only ride the idle leg.
	cdt874C5AwaitCaptureIdle(t, cap, true)
	deadline := time.Now().Add(15 * time.Second)
	for {
		if cap.TurnEndTS() != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the adopted capture never stamped a turn-end frame")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(1100 * time.Millisecond)
	turnTS := cap.TurnEndTS()

	// Correction #2, posted after the adoption: written on a later tick.
	status, body = postStatus(t, nextSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+postMsg+`"}`)
	if status != 202 {
		t.Fatalf("POST the post-adoption correction = %d %s, want 202", status, body)
	}
	postGot := cdt855WaitCorrections(t, nextSrv, runID, 2, CorrectionInjected)[1]
	postID := cdt855RAwaitFrames(t, files.frames, 3)[2]
	t.Logf("the post-adoption correction: frame id %d, queue stamp %s, at %s (turn-end stamp %s)",
		postID, postGot.QueuedTS, postGot.At, turnTS)

	if postGot.QueuedTS <= turnTS {
		t.Errorf("the post-adoption queue stamp %q is not strictly after the turn-end stamp "+
			"%q: the sequence did not cross a second", postGot.QueuedTS, turnTS)
	}

	// AC1's id space: both ids above the handshake floor, distinct from the
	// premise's, and the post-adoption id above every id the journal and the
	// shim carried at the takeover.
	floor := max(maxJournaled, shimInflight)
	if preID <= cdt855HeldFloor || postID <= cdt855HeldFloor {
		t.Errorf("steer ids %d/%d: want above the handshake ids 0/1/2 (AC1)", preID, postID)
	}
	if preID == premiseID || postID == premiseID {
		t.Errorf("steer ids %d/%d collide with the premise frame id %d (AC1)",
			preID, postID, premiseID)
	}
	if preID == postID {
		t.Errorf("both corrections carry request id %d (AC1)", preID)
	}
	if postID <= floor {
		t.Errorf("the post-adoption steer id %d is not above every id the takeover carried "+
			"(journal max %d, shim in-flight %d) (AC1)", postID, maxJournaled, shimInflight)
	}

	// Both pairs closed injected, each outcome naming its own intent's id.
	intents := cdt874C5SteerIntents(t, eng, runID)
	if len(intents) != 2 {
		t.Fatalf("steer intents = %+v, want the pre- and post-takeover pair", intents)
	}
	outcomes := cdt874C5SteerOutcomes(t, eng, runID)
	if len(outcomes) != 2 {
		t.Fatalf("steer outcome rows = %v, want one per intent", outcomes)
	}
	wantIDs := map[int64]int{intents[0].Seq: preID, intents[1].Seq: postID}
	for _, in := range intents {
		got := outcomes[in.Seq]
		if got == nil {
			t.Errorf("intent row %d carries no outcome row: %+v", in.Seq, outcomes)
			continue
		}
		if got["delivered"] != true || got["injected"] != true {
			t.Errorf("intent %d outcome = %v, want delivered+injected", in.Seq, got)
		}
		if rid, _ := got["request_id"].(float64); int(rid) != wantIDs[in.Seq] {
			t.Errorf("intent %d outcome request_id = %v, want the id its own intent frame "+
				"carries (%d)", in.Seq, got["request_id"], wantIDs[in.Seq])
		}
		if at, _ := got["at"].(string); at == "" || at < in.QueuedTS {
			t.Errorf("intent %d outcome at = %q, want at/after its queue stamp %q",
				in.Seq, got["at"], in.QueuedTS)
		}
	}

	// Delivered exactly once: the owed frame reached the session once and
	// echoed once, and the adoption wrote no handshake and no second premise.
	lines := cdt855RLines(t, files.frames)
	if len(lines) != 3 {
		t.Errorf("the session consumed %d frames %v, want the premise and the two "+
			"corrections", len(lines), lines)
	}
	for _, marker := range []string{preMsg, postMsg} {
		n := 0
		for _, l := range lines {
			if strings.Contains(l, marker) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%q reached the session %d times, want once", marker, n)
		}
	}
	for _, l := range lines {
		if strings.Contains(l, `"initialize"`) || strings.Contains(l, "session/new") {
			t.Errorf("the reattach wrote a handshake frame to the session: %q", l)
		}
	}
	rawEcho, err := os.ReadFile(files.echo)
	if err != nil {
		t.Fatalf("read the echo file: %v", err)
	}
	for _, marker := range []string{preMsg, postMsg} {
		if n := strings.Count(string(rawEcho), marker); n != 1 {
			t.Errorf("the session echoed %q %d times, want exactly once: %s",
				marker, n, rawEcho)
		}
	}

	// The session streamed no boundary frame of its own: the corrections rode
	// the idle leg, never a fabricated boundary.
	if idle, named := cap.Idle(); !idle || !named {
		t.Errorf("the adopted capture ends at idle=(%v,%v), want (true,true)", idle, named)
	}
	if got := cdt874C5RunState(t, eng, runID); got != "running" {
		t.Errorf("run state = %q, want running", got)
	}
}

// ---------------------------------------------------------------------------
// AC2 — the mid-tool-call sibling: the idle gate never injects mid-block
// ---------------------------------------------------------------------------

// TestCdt874C5MidToolCallCorrectionWaitsForBoundary is AC1's non-regression
// sibling on the real-shim harness (SPEC-058 AC1's open tool call, the subagent
// wait): the premise turn ends, a tool_call frame opens a block — which clears
// the idle reading — and a correction queued inside the block is NOT written
// mid-block. It lands at the first boundary at/after its queue stamp, the
// tool_call_update completion frame. The single-supervision shape of this proof
// is cdt874_idle_test.go's TestCorrectionQueuedBehindOpenToolCallStillWaitsForBoundary
// and cdt874_c4_test.go's queue-bound pair; this one proves the same rule over
// the shim's own stdio.
func TestCdt874C5MidToolCallCorrectionWaitsForBoundary(t *testing.T) {
	const runID = "grok-cdt-874-c5-busy"
	const msg = "STEER-C5-BUSY-874 mid-block correction"
	eng := cdt874C5Engine(t)
	files := cdt874C5SetEnv(t)
	h := cdt874C5NewHarness(t, eng, runID)
	hostCLI := cdt874C5HostCLI(t, cdt874C5BusyScript())

	c, seam, cancel := cdt874C5Chief(t, eng, runID, hostCLI, files, h)
	defer cancel()
	cdt874C5Start(t, eng, c, runID, files.block)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	// The open tool call cleared the idle reading: this is the session the
	// correction must queue behind.
	cdt874C5AwaitCaptureIdle(t, seam.supervisedCap(), false)
	idle, named := seam.supervisedCap().Idle()
	if idle {
		t.Fatalf("the capture reads idle with an open tool call: (%v,%v)", idle, named)
	}
	// The shim's own reading says the same thing, asserted of a shim that names
	// one: the absent key is the pre-C3 shim's shape, whose delivery outcome the
	// nil-idle sibling in cdt874_c5_bound_test.go covers.
	if idle, present := cdt874C5WireIdle(t, h); present && idle != nil && *idle {
		t.Errorf("the shim reads idle=%v with an open tool call, want false", *idle)
	}

	status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+msg+`"}`)
	if status != 202 {
		t.Fatalf("POST the mid-block correction = %d %s, want 202", status, body)
	}

	// Mid-block: the completion boundary lands ~1.4 s after this window, so a
	// frame in the child's file now means the idle gate injected mid-block.
	time.Sleep(600 * time.Millisecond)
	if lines := cdt855RLines(t, files.frames); len(lines) != 1 {
		t.Fatalf("the correction reached the child mid-tool-call: %v", lines)
	}
	if got := correctionsOf(t, srv, runID); len(got) != 1 ||
		got[0].State != CorrectionQueued || got[0].At != "" {
		t.Fatalf("corrections mid-block = %+v, want one queued entry with no landing stamp", got)
	}

	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionInjected)[0]
	if got.At == "" || got.QueuedTS == "" || got.At < got.QueuedTS {
		t.Errorf("injected correction = %+v, want at >= queued_ts", got)
	}
	lines := cdt855RLines(t, files.frames)
	if len(lines) != 2 {
		t.Fatalf("the session consumed %v, want the premise and the one boundary frame", lines)
	}
	if id := cdt855FrameID(t, lines[1]); id <= cdt855HeldFloor {
		t.Errorf("steer request id = %d, want above the handshake ids 0/1/2", id)
	}
	if outcome := cdt874C5SteerOutcomes(t, eng, runID); len(outcome) != 1 {
		t.Errorf("steer outcome rows = %v, want the one injected pair", outcome)
	} else {
		for _, payload := range outcome {
			if payload["delivered"] != true || payload["injected"] != true {
				t.Errorf("steer outcome = %v, want delivered+injected", payload)
			}
		}
	}
}
