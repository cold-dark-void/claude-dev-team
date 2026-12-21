package chief

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// ---------------------------------------------------------------------------
// SPEC-057 CDT-855-C1 AC2 — the steer request-id space survives a takeover
// with a reattach: a frame the host still owes an answer for never has its id
// reused by the chiefd that took the run over.
// ---------------------------------------------------------------------------

// cdt855TakeoverRunID is the run the takeover proof drives. The id shape must
// stay the agent's safe one (agent.validRunID) — it names files under
// .claude/runs/agent/.
const cdt855TakeoverRunID = "grok-cdt-855-takeover"

// cdt855TOwedMarker names the correction the fake session consumes and never
// answers: its frame's request id is the in-flight id owed across the takeover,
// the one the shim report names and the counter must be seeded above.
const cdt855TOwedMarker = "STEER-T-OWED-855"

// cdt855TScanClock is the takeover scan's clock. The lease row the run carries
// names the wide stall limit newEngineWideStall pins (270 s), so the scan's
// clock arm needs more than that; the takeover's own lease compare-and-set
// rides the CDT-832 AC1 owner-gone arm on the real clock (cdt855TOwnerGone),
// which keeps every journal stamp the boundary gate compares honest.
const cdt855TScanClock = 6 * time.Minute

// cdt855TFiles names the seam files the takeover proof reads: every frame the
// fake Grok session consumes, in the order it took it, and one line per spawn
// that opened its session and reached its tool boundary.
type cdt855TFiles struct{ frames, phase string }

func cdt855TSetEnv(t *testing.T) cdt855TFiles {
	t.Helper()
	dir := t.TempDir()
	f := cdt855TFiles{
		frames: filepath.Join(dir, "frames.txt"),
		phase:  filepath.Join(dir, "phase.txt"),
	}
	t.Setenv("CDT855T_FRAMES", f.frames)
	t.Setenv("CDT855T_PHASE", f.phase)
	return f
}

// cdt855TScript is the fake Grok ACP session of the takeover proof: the
// handshake in, the session answer, the premise frame appended to
// $CDT855T_FRAMES, a tool-boundary stream that keeps the injection gate open,
// then one stdin frame line per correction — appended to the same file and
// answered on its own request id, except a frame carrying cdt855TOwedMarker,
// which the session consumes and never answers. That frame is the in-flight
// request the run's shim reports at the takeover.
func cdt855TScript() string {
	return acpHandshakeDrain +
		`printf '{"jsonrpc":"2.0","id":1,"result":{"sessionId":"` + grokSeamSessionID + `"}}\n'; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT855T_FRAMES"; ` +
		acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt855ToolOpen + `'; ` +
		`printf 'ready\n' >> "$CDT855T_PHASE"; ` +
		`( while :; do printf '%s\n' '` + cdt855ToolDone + `'; sleep 0.2; done ) & ` +
		`while read s; do printf '%s\n' "$s" >> "$CDT855T_FRAMES"; ` +
		`case "$s" in *` + cdt855TOwedMarker + `*) continue;; esac; ` +
		`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; ` +
		`done; sleep 20`
}

// cdt855TLive is the shim-owned transport: the run's host process and its
// stdio, with the one reader of the child's stdout that the test process keeps
// while both chiefds come and go. The session sink swaps at every (re)attach,
// so the client that reattaches gets the stream from its own moment and the
// child never notices the handover — SPEC-044 CDT-829 AC6's turn that survives
// a chiefd restart.
type cdt855TLive struct {
	mu    sync.Mutex
	sink  io.Writer // the current client's session sink; nil drops the stream
	cmd   *exec.Cmd
	stdin io.WriteCloser
	pid   int
	done  chan error
}

// cdt855TLiveStart spawns the host CLI and starts the reader of its stdout.
// The child inherits this process's environment plus the entries the adapter
// resolved for the run — the native runner's rule (agent.childEnv).
func (l *cdt855TLive) start(command string, env []string) error {
	cmd := exec.Command(command)
	cmd.Env = append(os.Environ(), env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = outW, io.Discard
	if err := cmd.Start(); err != nil {
		_ = outR.Close()
		_ = outW.Close()
		return err
	}
	_ = outW.Close()
	l.mu.Lock()
	l.cmd, l.stdin, l.pid = cmd, stdin, cmd.Process.Pid
	l.done = make(chan error, 1)
	done := l.done
	l.mu.Unlock()

	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			l.write(sc.Bytes())
		}
		_ = outR.Close()
	}()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return nil
}

// write forwards one stream line to the client that holds the session now.
func (l *cdt855TLive) write(line []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sink != nil {
		_, _ = l.sink.Write(append(line, '\n'))
	}
}

// attach points the session stream at a new client's sink.
func (l *cdt855TLive) attach(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sink = w
}

// attached is the sink the stream points at now: nil when no chiefd holds the
// session, which is the reading that says the previous chiefd left.
func (l *cdt855TLive) attached() io.Writer {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sink
}

// runnerPID is the pid the run's shim answers for.
func (l *cdt855TLive) runnerPID() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pid
}

// exited reports whether the host process is gone.
func (l *cdt855TLive) exited() bool {
	l.mu.Lock()
	done := l.done
	l.mu.Unlock()
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// kill ends the child at the test's end: the test owns the process the shim
// would own, so nothing outlives the test.
func (l *cdt855TLive) kill() {
	l.mu.Lock()
	cmd, stdin := l.cmd, l.stdin
	l.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// cdt855TProc is the runner process of the shim-owned transport: a process this
// agent supervises but never owns. Stop and Signal are therefore detaches —
// the quiet shutdown of SPEC-044 M8 leaves a shim-supervised run's turn running
// (CDT-829 AC6), which is the state a takeover reattaches to.
type cdt855TProc struct{ live *cdt855TLive }

func (p *cdt855TProc) PID() int { return p.live.runnerPID() }

func (p *cdt855TProc) Done() <-chan error {
	p.live.mu.Lock()
	defer p.live.mu.Unlock()
	return p.live.done
}

func (p *cdt855TProc) Wait() error {
	p.live.mu.Lock()
	done := p.live.done
	p.live.mu.Unlock()
	return <-done
}

// Steer writes one frame line to the child's stdin: the premise, the
// correction, and the reattached client's corrections all ride this pipe.
func (p *cdt855TProc) Steer(message string) error {
	p.live.mu.Lock()
	stdin := p.live.stdin
	p.live.mu.Unlock()
	if stdin == nil {
		return fmt.Errorf("cdt855: the shim transport has no stdin")
	}
	if _, err := io.WriteString(stdin, message+"\n"); err != nil {
		return fmt.Errorf("cdt855: write to pid %d: %w", p.live.runnerPID(), err)
	}
	return nil
}

func (p *cdt855TProc) Stop(time.Duration) error { p.live.attach(nil); return nil }

func (p *cdt855TProc) Signal(syscall.Signal) error { return nil }

// Detach is the leg the quiet shutdown takes (agent.shimDetacher): release the
// connection, leave the runner running.
func (p *cdt855TProc) Detach() { p.live.attach(nil) }

// cdt855TPipe is the seam runner over the shim-owned transport. The embedded
// agent.Native carries every capture reading (the session id, the tool
// boundary, the steer answer, the frame-id recorder) through this supervision's
// own session sink, so the node agent asks its readings of the capture the
// adapter handed this (re)attach.
type cdt855TPipe struct {
	agent.Native
	live *cdt855TLive
}

func (p *cdt855TPipe) Name() agent.RunnerType { return agent.RunnerNative }

func (p *cdt855TPipe) Start(spec agent.Spec) (agent.Process, error) {
	p.live.attach(p.Native.Stdout)
	if err := p.live.start(spec.Command, spec.Env); err != nil {
		return nil, fmt.Errorf("cdt855: spawn %s: %w", spec.Command, err)
	}
	return &cdt855TProc{live: p.live}, nil
}

// Adopt is the shim's reattach route (agent.adopter): the run keeps the host
// process it already has and this client's sink takes the stream.
func (p *cdt855TPipe) Adopt(string) (agent.Process, error) {
	if p.live.exited() {
		return nil, fmt.Errorf("cdt855: the runner pid %d is gone", p.live.runnerPID())
	}
	p.live.attach(p.Native.Stdout)
	return &cdt855TProc{live: p.live}, nil
}

// cdt855TSeam is the node-agent seam of both chiefds: the start verb spawns
// through the shim transport, and the reattach verb is the real node-agent
// adoption (agent.AdoptWithRunner), so the takeover's journal work — the lease
// takeover, the adopted-attempt stint — and the supervision loop that writes
// the corrections are production code.
type cdt855TSeam struct {
	hostadapter.Client
	live    *cdt855TLive
	hostCLI string

	mu       sync.Mutex
	adopts   []agent.StartRequest
	inflight []int
}

func (s *cdt855TSeam) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	req.Command, req.Args = s.hostCLI, nil
	return s.A.SuperviseWithRunner(ctx, eng, req, s.pipe(sessionOut))
}

// AdoptSupervise records the reattach the adapter asked for — the request it
// carries and the in-flight id the capture it handed the reattach holds — and
// rides the node agent's own adoption verb.
func (s *cdt855TSeam) AdoptSupervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	s.mu.Lock()
	s.adopts = append(s.adopts, req)
	if cap, ok := sessionOut.(*hostadapter.Capture); ok {
		s.inflight = append(s.inflight, cap.InflightRequestID())
	}
	s.mu.Unlock()
	return s.A.AdoptWithRunner(ctx, eng, req, s.pipe(sessionOut))
}

func (s *cdt855TSeam) pipe(sessionOut io.Writer) *cdt855TPipe {
	return &cdt855TPipe{
		Native: agent.Native{Stdout: sessionOut, Stderr: io.Discard},
		live:   s.live,
	}
}

func (s *cdt855TSeam) adopted() []agent.StartRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agent.StartRequest(nil), s.adopts...)
}

func (s *cdt855TSeam) inflightIDs() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.inflight...)
}

// cdt855TChief builds one chiefd over the shim transport. Each call carries its
// own adapter and node agent, as two chiefd processes on one journal do, and its
// own base context — the chiefd lifetime the takeover ends.
func cdt855TChief(t *testing.T, eng *journal.Engine, runID, hostCLI string,
	live *cdt855TLive) (*Chief, *cdt855TSeam, context.CancelFunc) {
	t.Helper()
	a := &agent.Agent{Runner: agent.Native{Stderr: io.Discard}}
	seam := &cdt855TSeam{Client: hostadapter.Client{A: a}, hostCLI: hostCLI, live: live}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: seam},
		WithTickets(&fakeTickets{slug: runID}), WithModelMap(&fakeModels{}),
		WithPhone(&fakePhone{}))
	c.StartWait = 20 * time.Second
	base, cancel := context.WithCancel(context.Background())
	c.baseCtx = base
	return c, seam, cancel
}

// cdt855TAwaitPhase waits for the run's session to open, record its runner, and
// reach its tool boundary. The takeover proof has one spawn, so the phase file
// needs no per-spawn line (the restart seam's spawn counter is what its
// cdt855RAwaitPhase counts).
func cdt855TAwaitPhase(t *testing.T, f cdt855TFiles, runID string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if len(cdt855RLines(t, f.phase)) >= 1 && runReady(runID) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s never reached its tool boundary: phase=%q ready=%v",
				runID, cdt855RLines(t, f.phase), runReady(runID))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// cdt855TMarkerIDs returns the request id of every frame line the session
// consumed whose text carries marker. The takeover re-performs an open steer
// pair, so the owed frame may land twice — with the id it already had.
func cdt855TMarkerIDs(t *testing.T, frames string, marker string) []int {
	t.Helper()
	var ids []int
	for _, l := range cdt855RLines(t, frames) {
		if strings.Contains(l, marker) {
			ids = append(ids, cdt855FrameID(t, l))
		}
	}
	return ids
}

// cdt855TAwaitMarker waits until the session has consumed n frames carrying the
// marker and returns their request ids.
func cdt855TAwaitMarker(t *testing.T, frames, marker string, n int) []int {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		ids := cdt855TMarkerIDs(t, frames, marker)
		if len(ids) >= n {
			return ids
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session consumed %d frame(s) carrying %q, want %d",
				len(ids), marker, n)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// cdt855TDeadPID is a pid the kernel has no record of: the supervisor of the
// chiefd whose process this test has ended.
func cdt855TDeadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatalf("spawn the pid to reap: %v", err)
	}
	return cmd.ProcessState.Pid()
}

// cdt855TMarkSupervisorGone rewrites the run's pid record so the supervisor it
// names is a process that no longer exists — the handover a restarted chiefd
// finds. The runner pid stays: the shim owns that process and it is still
// working.
func cdt855TMarkSupervisorGone(t *testing.T, runID string) {
	t.Helper()
	path := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "runs", "agent", runID+".pid")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the run's pid record: %v", err)
	}
	var rec map[string]any
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("the pid record is not a record: %v (%q)", err, raw)
	}
	rec["supervisor_pid"] = cdt855TDeadPID(t)
	out, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// cdt855TOwnerGone arms the SPEC-044 CDT-832 AC1 arm for the takeover: the
// lease owner's process is gone, so the takeover has nothing to wait for and
// takes the lease at once on the real clock. run.OwnerLive is the probe seam
// the package names for tests. The returned func restores the real probe.
func cdt855TOwnerGone(t *testing.T) func() {
	t.Helper()
	prev := run.OwnerLive
	run.OwnerLive = func(int) bool { return false }
	return func() { run.OwnerLive = prev }
}

// cdt855TRoadRows counts one run's stint_started rows whose label carries the
// given text — the road row the takeover's proof reads (takeoverRoadRow), here
// named so the test says which road the run took.
func cdt855TRoadRows(t *testing.T, eng *journal.Engine, runID, label string) int {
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

// TestSteerIDSpaceSurvivesTheTakeoverReattach proves the AC2 takeover/reattach
// clause (SPEC-057 CDT-855-C1 AC2: the steer frame's id is distinct from "any
// in-flight id owed after takeover/reattach (counter seeded above them)"):
//
//  1. a Grok run journals its premise frame and one steer frame whose request
//     id the fake session consumes and never answers — an in-flight frame owed
//     when the chiefd dies;
//  2. chiefd #1's process ends (its supervision context is cancelled, its
//     pidfile left as a dead supervisor's handover) while the run's host
//     process, owned by its shim, keeps streaming its tool frames;
//  3. chiefd #2 — a fresh Chief over a fresh host adapter and a fresh node
//     agent on the SAME journal, with a shim report that names the owed request
//     id — takes the run over on the reattach road (adopt, no spawn intent),
//     so its counter can only be seeded from the shim report, the capture, and
//     the replayed journal;
//  4. the first correction written after the takeover carries an id above that
//     owed id and above every frame id the journal carried at the takeover
//     moment, and the second carries an id above the first: two later steers,
//     distinct, none of them the id the host still owes an answer for.
//
// Hermetic: the fake Grok ACP seam, a temp root, and ephemeral HTTP servers —
// never a live chiefd, a live journal, or ~/.chiefd.
func TestSteerIDSpaceSurvivesTheTakeoverReattach(t *testing.T) {
	const runID = cdt855TakeoverRunID
	eng := newEngineWideStall(t)
	files := cdt855TSetEnv(t)
	hostCLI := cdt855RHostCLI(t, cdt855TScript())
	live := &cdt855TLive{}
	t.Cleanup(live.kill)
	ctx := context.Background()

	// Chiefd #1: the process that ran the session before the takeover.
	old, _, cancelOld := cdt855TChief(t, eng, runID, hostCLI, live)
	oldSrv := httptest.NewServer(old.Handler())
	defer oldSrv.Close()

	res, err := old.Route(ctx, RouteRequest{
		Kind: "defect", Title: "CDT-855 takeover id space", Text: "the defect premise",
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
	awaitJournaledSession(t, old, runID)
	cdt855TAwaitPhase(t, files, runID)
	premiseID := cdt855RAwaitFrames(t, files.frames, 1)[0]
	// Cross the stamp second of the frames journaled so far, so a later intent
	// row stamps strictly after the boundary frames the capture holds.
	time.Sleep(1100 * time.Millisecond)

	// The owed frame: the session takes it and answers nothing, so its request
	// id is in flight at the takeover — the capture's in-flight reading, the
	// journal's steer intent row, and the shim's report all carry it.
	if status, body := postStatus(t, oldSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+cdt855TOwedMarker+`"}`); status != 202 {
		t.Fatalf("POST the owed correction = %d %s, want 202", status, body)
	}
	owed := cdt855TAwaitMarker(t, files.frames, cdt855TOwedMarker, 1)
	owedID := owed[0]
	if owedID <= cdt855HeldFloor || owedID == premiseID {
		t.Fatalf("the owed frame carries request id %d, want a steer id above the "+
			"handshake ids and distinct from the premise id %d", owedID, premiseID)
	}
	// Unanswered: the pair stays open, which is the state the takeover inherits.
	if got := correctionsOf(t, oldSrv, runID); len(got) != 1 ||
		got[0].State != CorrectionQueued {
		t.Fatalf("the owed correction = %+v, want one queued entry", got)
	}
	time.Sleep(1100 * time.Millisecond)

	// The takeover moment: every frame id the journal carries, and the live
	// runner the shim answers for.
	journaled := cdt855RJournalIDs(t, eng, runID)
	cdt855RMarkHandshake(journaled)
	maxJournaled := 0
	for id := range journaled {
		if id > maxJournaled {
			maxJournaled = id
		}
	}
	beforeIntents := startIntents(t, eng, runID)
	runnerPID := live.runnerPID()
	t.Logf("journaled frame ids at the takeover = %v (max %d), owed id %d, runner pid %d",
		journaled, maxJournaled, owedID, runnerPID)

	// Chief #1's process ends. Its supervision context is the chiefd lifetime;
	// the child is the shim's and outlives it, streaming its tool frames on.
	cancelOld()
	deadline = time.Now().Add(20 * time.Second)
	for {
		if live.attached() == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first chiefd never released the session stream")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if live.exited() {
		t.Fatal("the run's host process died with the chiefd that spawned it: " +
			"the shim owns it, so a takeover has a live runner to reattach to")
	}
	cdt855TMarkSupervisorGone(t, runID)

	// Chiefd #2: a fresh Chief, a fresh adapter, and a fresh node agent over the
	// same journal. It holds no in-memory record of the run's id space.
	next, seam, cancelNext := cdt855TChief(t, eng, runID, hostCLI, live)
	defer cancelNext()
	if _, ok := runRecordOf(next, runID); ok {
		t.Fatal("the taking-over chief holds an in-memory record of the run: " +
			"the counter's seed would not be the takeover's")
	}
	nextSrv := httptest.NewServer(next.Handler())
	defer nextSrv.Close()
	next.Shims = newFakeShims(map[string]ShimReport{
		runID: {Version: ShimProtocolVersion, PID: runnerPID,
			Owner: eng.Path(), RequestID: owedID}})
	next.Now = takeoverClock(cdt855TScanClock)

	restore := cdt855TOwnerGone(t)
	rep, err := next.TakeoverScan(ctx)
	restore()
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}

	// The reattach road: the run is taken over on the shim, not re-spawned.
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Fatalf("taken = %v, want the run with the live shim (%s)", got, joinReport(rep))
	}
	if reason := rep.Taken[0].Reason; !strings.Contains(reason, "reattached to the live shim") ||
		!strings.Contains(reason, fmt.Sprint(runnerPID)) {
		t.Errorf("the report line names no reattach to the live runner: %q", reason)
	}
	if got := len(seam.adopted()); got != 1 {
		t.Fatalf("adopts = %d, want the one reattach", got)
	}
	if got := seam.adopted()[0].Host; got != string(hostadapter.HostGrok) {
		t.Errorf("the reattach carried host %q, want the journaled host", got)
	}
	if got := startIntents(t, eng, runID); got != beforeIntents {
		t.Errorf("spawn intents = %d, want %d: the reattach spends no attempt",
			got, beforeIntents)
	}
	// The road row the takeover proves itself on: the adoption's own stint. The
	// lease_acquired row stays absent here for a test-process reason, not a
	// production one — both chiefds run in one process, so they share the lease
	// owner identity (node-agent-<pid>) and the reattach's claim is a self-claim
	// (run.acquireLease leaseSelf), which is silent by design.
	if got := cdt855TRoadRows(t, eng, runID, "adopted attempt"); got != 1 {
		t.Errorf("the adoption's road rows = %d, want the one adopted-attempt stint", got)
	}

	// The owed id rode the reattach: the shim report named it, and the capture
	// the adapter handed the reattach holds it. (The chief records the capture
	// when the reattach verb returns, so it is read at the seam, which takes it
	// as its session sink.)
	if got := seam.inflightIDs(); len(got) != 1 || got[0] != owedID {
		t.Errorf("the reattach's capture holds in-flight id %v, want the shim's %d (AC2)",
			got, owedID)
	}

	// The reattached client sees the tool stream, so a queued correction has a
	// boundary to inject at.
	time.Sleep(1100 * time.Millisecond)

	// Correction 2: the first frame the taking-over chiefd writes.
	if status, body := postStatus(t, nextSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-T-1-855"}`); status != 202 {
		t.Fatalf("POST correction 2 = %d %s, want 202", status, body)
	}
	cdt855WaitCorrections(t, nextSrv, runID, 2, CorrectionInjected)
	steer1 := cdt855TAwaitMarker(t, files.frames, "STEER-T-1-855", 1)[0]

	// Correction 3: the second frame it writes.
	if status, body := postStatus(t, nextSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"STEER-T-2-855"}`); status != 202 {
		t.Fatalf("POST correction 3 = %d %s, want 202", status, body)
	}
	cdt855WaitCorrections(t, nextSrv, runID, 3, CorrectionInjected)
	steer2 := cdt855TAwaitMarker(t, files.frames, "STEER-T-2-855", 1)[0]

	t.Logf("ids: premise=%d owed(in flight)=%d; post-takeover steers=%d,%d",
		premiseID, owedID, steer1, steer2)

	if steer1 <= owedID {
		t.Errorf("the first steer after the takeover carries request id %d, want above the "+
			"in-flight id %d the host still owes an answer for (AC2 takeover/reattach)",
			steer1, owedID)
	}
	if steer1 <= maxJournaled {
		t.Errorf("the first steer after the takeover carries request id %d, want above every "+
			"journaled frame id (max %d of %v) (AC2)", steer1, maxJournaled, journaled)
	}
	if steer2 <= owedID || steer2 <= maxJournaled || steer2 <= steer1 {
		t.Errorf("the second steer after the takeover carries request id %d, want above the "+
			"owed id %d, every journaled frame id (max %d), and the first post-takeover "+
			"steer (%d) (AC2)", steer2, owedID, maxJournaled, steer1)
	}
	if steer1 == steer2 {
		t.Errorf("the two steers after the takeover reuse request id %d (AC2)", steer1)
	}
	for _, id := range []int{steer1, steer2} {
		if id <= cdt855HeldFloor {
			t.Errorf("post-takeover steer id %d: want above the handshake ids 0/1/2 (AC2)", id)
		}
	}

	// The ids the session consumed are ids the journal records, and the owed
	// frame kept its own id when the takeover re-performed its open pair.
	after := cdt855RJournalIDs(t, eng, runID)
	for _, id := range []int{premiseID, owedID, steer1, steer2} {
		if _, ok := after[id]; !ok {
			t.Errorf("frame id %d is not carried by the run's journal rows: %v", id, after)
		}
	}
	for _, id := range cdt855TMarkerIDs(t, files.frames, cdt855TOwedMarker) {
		if id != owedID {
			t.Errorf("the re-performed owed frame carries id %d, want the owed id %d: "+
				"the takeover minted a second in-flight id (AC2)", id, owedID)
		}
	}

	// The queue survived the takeover: the owed correction is still open (its
	// bound owns the close, not the takeover) and never blocked the two that
	// followed it, both of which read injected.
	got := correctionsOf(t, nextSrv, runID)
	if len(got) != 3 {
		t.Fatalf("corrections = %+v, want the owed entry and the two injected ones", got)
	}
	if !strings.Contains(got[0].Message, cdt855TOwedMarker) {
		t.Fatalf("the oldest correction = %+v, want the owed one", got[0])
	}
	if got[0].State != CorrectionQueued {
		t.Errorf("the owed correction reads %q, want queued: an unanswered frame is closed "+
			"at its bound, never by the takeover (AC2/AC5)", got[0].State)
	}
	for _, c := range got[1:] {
		if c.State != CorrectionInjected {
			t.Errorf("post-takeover correction %+v, want injected", c)
		}
	}
}
