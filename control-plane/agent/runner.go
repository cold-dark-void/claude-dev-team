package agent

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
)

// Spec is one runner process to spawn: the host CLI command and its argv. The
// values arrive as argv entries only — never as assembled shell text
// (AGENTS.md § Code Conventions).
type Spec struct {
	// Command is the executable on the node's own PATH.
	Command string
	// Args are the argv entries after the command.
	Args []string
	// Env carries extra environment entries for the child, on top of the
	// agent's own environment the child inherits. The caller owns the
	// entries — the host adapter's proven-name table is the only writer —
	// and the runner carries them as given, never assembling them into a
	// shell string. Empty means inherit only.
	Env []string
	// Dir is the working directory, empty meaning inherit.
	Dir string
	// Name is the per-run session name the container runner names its
	// container after; the native runner ignores it. Empty means the
	// container runner refuses the start.
	Name string
	// RunID is the run this process supervises. The shim-backed runner names
	// its socket with it (SPEC-044 CDT-829 AC7: one socket per run, under the
	// run store's per-run directory); the native and container runners
	// ignore it.
	RunID string
	// JournalPath is the absolute path of the journal the run rides: the
	// ownership record the shim-backed runner stamps on its spawn spec so the
	// shim can answer which journal owns it (SPEC-052 CDT-841 AC2). The native
	// and container runners ignore it.
	JournalPath string
}

// Process is one runner process the agent supervises. The native runner
// implements it with a child process of this agent; a later runner type
// (container) implements it against its own runtime, which the contract never
// names here.
type Process interface {
	// PID is the OS process id.
	PID() int
	// Done returns a channel that yields the wait result once the process
	// exits.
	Done() <-chan error
	// Wait blocks until the process exits and returns its result.
	Wait() error
	// Steer delivers one control message to the process at a step boundary.
	Steer(message string) error
	// Stop signals the process: SIGTERM, then SIGKILL after the grace. A
	// grace of zero means SIGKILL immediately.
	Stop(grace time.Duration) error
	// Signal sends one signal without the stop sequence.
	Signal(sig syscall.Signal) error
}

// Runner starts one agent session. The native runner is the first built and
// the default once a node selects a runner.
type Runner interface {
	// Name is the selection token of this runner.
	Name() RunnerType
	// Start spawns one agent session process.
	Start(spec Spec) (Process, error)
}

// Native is the native runner: one process on the node's own OS, running the
// installed host CLI with its own logins. It has no Docker dependency — the
// runner contract never names a container runtime.
type Native struct {
	// Stdout and Stderr are the child's output sinks, nil meaning the
	// agent's own.
	Stdout io.Writer
	Stderr io.Writer
}

// Name is the runner's selection token.
func (Native) Name() RunnerType { return RunnerNative }

// CapturedSessionID reports the session id the runner's stdout sink has
// captured (SPEC-044 CDT-661 AC1): the sink read through SessionSource. A
// nil sink, io.Discard, and any plain writer carry no capture and report "".
func (n Native) CapturedSessionID() string {
	src, ok := n.Stdout.(SessionSource)
	if !ok {
		return ""
	}
	return src.SessionID()
}

// RequestIDSink is the capture contract for the frames this process writes
// (SPEC-044 CDT-829 AC2): the request id of every frame that leaves for the
// runner, so the capture matches the response that answers it. The hostadapter
// capture is its only production implementation.
type RequestIDSink interface {
	NoteRequestID(int)
}

// CaptureRequestID hands the request id of one frame the supervision loop
// writes to the capture this runner drains (SPEC-044 CDT-829 AC2). A sink that
// reads no ids — io.Discard, a plain writer, a capture-less start — takes it
// and remembers nothing.
func (n Native) CaptureRequestID(id int) {
	sink, ok := n.Stdout.(RequestIDSink)
	if !ok {
		return
	}
	sink.NoteRequestID(id)
}

// HandshakeError reports the session refusal the runner's stdout sink captured
// (SPEC-044 CDT-679 AC3): the JSON-RPC error on the host's session/new
// response. A nil sink, io.Discard, and any plain writer carry no reading and
// report "".
func (n Native) HandshakeError() string {
	src, ok := n.Stdout.(HandshakeSource)
	if !ok {
		return ""
	}
	return src.HandshakeError()
}

// HandshakeSessionFrame reports the session frame the runner's stdout sink says
// its route sent (SPEC-044 CDT-807 AC1): "session/new" on the start transport,
// "session/load" on the resume's load transport. The sink reads through
// HandshakeFrameSource. A nil sink, io.Discard, and any plain writer carry no
// reading and report "".
func (n Native) HandshakeSessionFrame() string {
	src, ok := n.Stdout.(HandshakeFrameSource)
	if !ok {
		return ""
	}
	return src.HandshakeSessionFrame()
}

// CapturedOutputTS reports the last output time the runner's stdout sink has
// stamped (SPEC-044 CDT-671 AC2): the time the capture saw the host's stream,
// read through ProgressSource. A nil sink, io.Discard, and any plain writer
// carry no capture and report "" — no progress time, never a guess.
func (n Native) CapturedOutputTS() string {
	src, ok := n.Stdout.(ProgressSource)
	if !ok {
		return ""
	}
	return src.LastOutputTS()
}

// CapturedSessionTail reports the session-text tail the runner's stdout sink
// holds (CDT-690 AC2): the completed lines of the session's visible text, read
// through BannerSource. A nil sink, io.Discard, and any plain writer carry no
// capture and report nil — no tail, never a guess.
func (n Native) CapturedSessionTail() []string {
	src, ok := n.Stdout.(BannerSource)
	if !ok {
		return nil
	}
	return src.SessionTail()
}

// CapturedTurnEnded reports the ended turn the runner's stdout sink has seen
// (SPEC-044 CDT-812 AC1c): the reading through TurnEndSource, the same capture
// the banner tail rides. A nil sink, io.Discard, and any plain writer carry no
// capture and report false — no ended turn, never a guess.
func (n Native) CapturedTurnEnded() bool {
	src, ok := n.Stdout.(TurnEndSource)
	if !ok {
		return false
	}
	return src.TurnEnded()
}

// CapturedTurnEndTS reports the stamp of the last ended turn the runner's
// stdout sink decoded (SPEC-044 CDT-826 AC2): the reading through
// TurnEndTSSource, the same capture the banner tail rides. A nil sink,
// io.Discard, and any plain writer carry no capture and report "" — no ended
// turn, never a guess.
func (n Native) CapturedTurnEndTS() string {
	src, ok := n.Stdout.(TurnEndTSSource)
	if !ok {
		return ""
	}
	return src.TurnEndTS()
}

// CapturedToolBoundary reports the tool boundary the runner's stdout sink
// decoded (SPEC-044 CDT-828 AC1): the reading through ToolBoundarySource, the
// same capture the banner tail rides. A nil sink, io.Discard, any plain writer,
// and a sink whose host names no tool frame report named=false — the boundary
// gate's fail-open answer, so the correction is delivered on the tick.
func (n Native) CapturedToolBoundary() (string, bool) {
	src, ok := n.Stdout.(ToolBoundarySource)
	if !ok {
		return "", false
	}
	return src.ToolBoundary()
}

// CapturedIdle reports the session's idle reading the runner's stdout sink
// holds (SPEC-058 AC1): the reading through IdleSource, the same capture the
// banner tail rides. A nil sink, io.Discard, any plain writer, and a sink
// whose host names no idle frame report named=false — the gate's idle leg
// stays silent, so the boundary gate is unchanged for that transport.
func (n Native) CapturedIdle() (bool, bool) {
	return capturedIdleReading(n.Stdout, false)
}

// CapturedWorkingTurn reports a structured working-turn source when the sink
// provides one. Host output captures without that contract use the session tree.
func (n Native) CapturedWorkingTurn() (bool, bool) {
	return capturedWorkingTurnReading(n.Stdout)
}

// CapturedCompletedTurnIdle reports the completed-turn reading through the
// additive sink seam. Sinks without it keep the legacy idle-only gate.
func (n Native) CapturedCompletedTurnIdle() (bool, bool) {
	return capturedIdleReading(n.Stdout, true)
}

// CapturedSteerAnswer reports the stamp of the answer the runner's stdout sink
// read for one request id this client wrote, and the host's JSON-RPC error
// message when that answer was a refusal (SPEC-044 CDT-828 AC2, SPEC-057
// CDT-855-C1 AC3): the reading through SteerAnswerSource. A sink that reads no
// answers reports "" — the frame's consumption is not observable on that
// transport.
func (n Native) CapturedSteerAnswer(requestID int) (string, string) {
	src, ok := n.Stdout.(SteerAnswerSource)
	if !ok {
		return "", ""
	}
	return src.SteerAnswer(requestID)
}

// DisarmSteerAnswer ends the capture's watch on one request id after its pair
// closed without a usable answer (SPEC-057 CDT-855-C1 AC5). A sink that reads
// no answers takes it and remembers nothing.
func (n Native) DisarmSteerAnswer(requestID int) {
	src, ok := n.Stdout.(SteerAnswerDisarmer)
	if !ok {
		return
	}
	src.DisarmSteerAnswer(requestID)
}

// SteerAnswerDisarmer is the capture contract for ending the watch on one
// request id after its pair closed (SPEC-057 CDT-855-C1 AC5): a late answer
// records nothing.
type SteerAnswerDisarmer interface {
	DisarmSteerAnswer(int)
}

// SteerAnswerArmer is the capture contract for starting the watch on one
// request id (SPEC-044 CDT-828 AC2): the writer arms the id as it writes the
// frame, so only an answer that lands after the write is a witness.
type SteerAnswerArmer interface {
	ArmSteerAnswer(int)
}

// ArmSteerAnswer arms one request id the supervision loop is about to write a
// frame for (SPEC-044 CDT-828 AC2). A sink that reads no answers takes it and
// remembers nothing.
func (n Native) ArmSteerAnswer(requestID int) {
	src, ok := n.Stdout.(SteerAnswerArmer)
	if !ok {
		return
	}
	src.ArmSteerAnswer(requestID)
}

// SteerWitnessSource is the capture contract for a written steer frame's
// delivery witness (SPEC-057 ### CDT-888 AC1): the stamp of the first live
// stream frame that named the session taking the frame — its echoed user
// message, or the model turn that began after the write — and the request id it
// witnesses, 0 when the frame carries none. A transport that names no witness
// reports ("", 0) for every id.
type SteerWitnessSource interface {
	SteerWitness(int) (stamp string, requestID int)
}

// SteerWitnessArmer is the capture contract for starting the delivery watch on
// one steer frame as it is written (SPEC-057 ### CDT-888 AC1): the frame's
// request id and the frame itself, whose text the echo is matched against.
type SteerWitnessArmer interface {
	ArmSteerWitness(requestID int, frame string)
}

// CapturedSteerWitness reports the delivery witness of one written steer frame
// (SPEC-057 ### CDT-888 AC1) through SteerWitnessSource. A sink that names no
// witness — the container runner, io.Discard, a host with no echo frame —
// reports ("", 0), and the pair keeps the answer-channel closure.
func (n Native) CapturedSteerWitness(requestID int) (string, int) {
	src, ok := n.Stdout.(SteerWitnessSource)
	if !ok {
		return "", 0
	}
	return src.SteerWitness(requestID)
}

// ArmSteerWitness opens the delivery watch on the frame the supervision loop is
// about to write (SPEC-057 ### CDT-888 AC1). A sink that names no witness takes
// it and remembers nothing.
func (n Native) ArmSteerWitness(requestID int, frame string) {
	src, ok := n.Stdout.(SteerWitnessArmer)
	if !ok {
		return
	}
	src.ArmSteerWitness(requestID, frame)
}

// SteerWrittenMarker is the capture contract for stamping that one steer frame's
// write completed (SPEC-057 ### CDT-888 AC1(b)): the writer calls it only when
// the frame verb returned nil, so a turn-begin that lands between the arm and
// the write names no delivery.
type SteerWrittenMarker interface {
	MarkSteerWritten(requestID int)
}

// MarkSteerWritten stamps one steer frame's completed write on the capture
// (SPEC-057 ### CDT-888 AC1(b)). A sink that names no witness takes it and
// remembers nothing.
func (n Native) MarkSteerWritten(requestID int) {
	src, ok := n.Stdout.(SteerWrittenMarker)
	if !ok {
		return
	}
	src.MarkSteerWritten(requestID)
}

// capEnvKeys are the two budget-cap names the run-scoped environment channel
// owns. hostadapter's proven-name table (hostadapter.EnvCapWallclock and
// EnvCapIteration) is the source of truth; these literals mirror it because
// hostadapter imports this package and this one cannot import it back.
var capEnvKeys = [...]string{"AUTOPILOT_WALLCLOCK_CAP=", "AUTOPILOT_ITERATION_CAP="}

// childEnv builds one child environment: the inherited base, minus the
// budget-cap keys, plus that run's own entries. The cap channel is per run and
// the adapter's proven-name table owns it, so an inherited cap is a leak, not
// a default (SPEC-046 AC3): SPEC-033 exports the caps in the orchestrator's own
// environment, and a parent's cap must not stamp a run that asked for none.
// Every other inherited entry stays — logins, PATH, and credentials are
// legitimately the child's (credentials.md § AC-9 native rows).
func childEnv(base, extra []string) []string {
	env := make([]string, 0, len(base)+len(extra))
	for _, e := range base {
		if !isCapEnvKey(e) {
			env = append(env, e)
		}
	}
	return append(env, extra...)
}

func isCapEnvKey(entry string) bool {
	for _, k := range capEnvKeys {
		if strings.HasPrefix(entry, k) {
			return true
		}
	}
	return false
}

// Start spawns spec.Command as a child process of this agent. The child
// inherits the agent's environment — its logins, its PATH, its credential
// files (docs/internal/control-plane/credentials.md § AC-9 native rows) —
// except the two budget-cap keys, which only this run's spec.Env entries set.
//
// The child's output goes through pipes this runner drains itself, not
// through exec's copier: a grandchild that outlives its parent holds the
// write end, and exec's Wait would block on the drain — an agent session
// must be supervisable the moment its own process exits.
func (n Native) Start(spec Spec) (Process, error) {
	if spec.Command == "" {
		return nil, ErrNoCommand
	}
	cmd := exec.Command(spec.Command, spec.Args...)
	cmd.Dir = spec.Dir
	// The child leads its own process group (SPEC-061 AC1): Stop and Signal
	// signal the group, so the grandchildren a host CLI spawns (sleep, sh -c)
	// die with it instead of surviving as orphans that hold a run's scope
	// loaded.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The base is the agent's own environment on every spawn, so an empty
	// spec.Env still inherits it — minus the cap keys, which a run with no
	// caps must not pick up from a parent that exported them.
	cmd.Env = childEnv(os.Environ(), spec.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("agent: stdin pipe: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("agent: stdout pipe: %w", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("agent: stderr pipe: %w", err)
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("agent: spawn %s: %w", spec.Command, err)
	}
	// The agent holds no write end: the child owns the stream. Wait is done
	// the moment the child's own process exits.
	_ = outW.Close()
	_ = errW.Close()
	diag := newProcessDiag()
	var pumps sync.WaitGroup
	pumps.Add(2)
	go func() {
		defer pumps.Done()
		drain(outR, io.MultiWriter(&diag.stdout, sink(n.Stdout, os.Stdout)))
	}()
	go func() {
		defer pumps.Done()
		drain(errR, io.MultiWriter(&diag.stderr, sink(n.Stderr, os.Stderr)))
	}()
	drained := make(chan struct{})
	go func() {
		pumps.Wait()
		close(drained)
	}()

	p := &nativeProcess{cmd: cmd, stdin: stdin, done: make(chan error, 1), diag: diag,
		drained: drained}
	go func() {
		p.doneOnce.Do(func() {
			p.waitErr = cmd.Wait()
			p.diag.setExited(exitCode(p.waitErr))
		})
		close(p.done)
	}()
	return p, nil
}

// drain copies one output stream until every writer of it is gone.
func drain(r *os.File, w io.Writer) {
	_, _ = io.Copy(w, r)
	_ = r.Close()
}

// sink resolves a configured writer, nil meaning the agent's own stream: the
// runner session's output is the run's output.
func sink(w, fallback io.Writer) io.Writer {
	if w == nil {
		return fallback
	}
	return w
}

// outputTailBytes bounds each per-process stream tail (SPEC-080 CDT-962 AC4).
const outputTailBytes = 4096

// ProcessReadings is the bounded, structured reading of what one child process
// did during the handshake wait (SPEC-080 CDT-962 AC4): whether it exited, its
// exit status, the total stdout bytes that landed, and the bounded stdout and
// stderr tails. It carries readings only: no parsed output, no model strings.
type ProcessReadings struct {
	Exited      bool   `json:"exited"`
	ExitCode    int    `json:"exit_code"`
	StdoutBytes int64  `json:"stdout_bytes"`
	StderrBytes int64  `json:"stderr_bytes"`
	StdoutTail  string `json:"stdout_tail"`
	StderrTail  string `json:"stderr_tail"`
}

// readingsSource is the bounded diagnostic reading a Process carries.
type readingsSource interface {
	Readings() ProcessReadings
}

// outputDrainSettle bounds the wait for a process's output pumps to empty the
// pipes after the child's exit (SPEC-080 CDT-962 AC2/AC4): cmd.Wait reaps the
// child, not its pumps, so a burst-then-exit child's tail can still be in the
// pipe when the reading is taken. The bound keeps a grandchild holding a write
// end from delaying the halt.
const outputDrainSettle = 100 * time.Millisecond

// drainSettler is the bounded-settle seam readingsOf honors before it snapshots
// a process's pumps.
type drainSettler interface {
	settleReadings()
}

func settleReadings(proc Process) {
	if s, ok := proc.(drainSettler); ok {
		s.settleReadings()
	}
}

func awaitDrained(drained <-chan struct{}) {
	if drained == nil {
		return
	}
	timer := time.NewTimer(outputDrainSettle)
	defer timer.Stop()
	select {
	case <-drained:
	case <-timer.C:
	}
}

// outputTap keeps a bounded tail and the total byte count of one child stream
// (SPEC-080 CDT-962 AC4): the diagnostic record's structured reading.
type outputTap struct {
	mu    sync.Mutex
	buf   []byte
	total int64
}

func (t *outputTap) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.total += int64(len(p))
	if len(p) >= outputTailBytes {
		t.buf = append(t.buf[:0], p[len(p)-outputTailBytes:]...)
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	if len(t.buf) > outputTailBytes {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-outputTailBytes:]...)
	}
	return len(p), nil
}

func (t *outputTap) reading() (total int64, tail string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total, string(t.buf)
}

// processDiag is the per-process diagnostic record both runners feed from their
// output pumps and their exit wait (SPEC-080 CDT-962 AC4).
type processDiag struct {
	mu       sync.Mutex
	exited   bool
	exitCode int
	stdout   outputTap
	stderr   outputTap
}

func newProcessDiag() *processDiag {
	return &processDiag{exitCode: -1}
}

func (d *processDiag) setExited(code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.exited = true
	d.exitCode = code
}

func (d *processDiag) Readings() ProcessReadings {
	d.mu.Lock()
	exited, code := d.exited, d.exitCode
	d.mu.Unlock()
	total, outTail := d.stdout.reading()
	errTotal, errTail := d.stderr.reading()
	return ProcessReadings{
		Exited:      exited,
		ExitCode:    code,
		StdoutBytes: total,
		StderrBytes: errTotal,
		StdoutTail:  outTail,
		StderrTail:  errTail,
	}
}

// readingsOf answers a process's bounded diagnostic reading, or the alive-zero
// reading for a process that carries none. A process whose pumps can outlive
// the child's exit wait settles them first, bounded by outputDrainSettle.
func readingsOf(proc Process) ProcessReadings {
	settleReadings(proc)
	if src, ok := proc.(readingsSource); ok {
		return src.Readings()
	}
	return ProcessReadings{ExitCode: -1}
}

// runMeta is the attempt metadata shared by native and shim processes.
type runMeta struct {
	runSeq atomic.Int64
}

func (m *runMeta) SetRunSeq(seq int64) { m.runSeq.Store(seq) }
func (m *runMeta) RunSeq() int64       { return m.runSeq.Load() }

// nativeProcess is one child of this agent.
type nativeProcess struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	runMeta
	diag     *processDiag
	drained  chan struct{}
	doneOnce sync.Once
	done     chan error
	waitErr  error
}

// Readings is the bounded per-process handshake diagnostic reading (SPEC-080
// CDT-962 AC4).
func (p *nativeProcess) Readings() ProcessReadings {
	if p == nil || p.diag == nil {
		return ProcessReadings{ExitCode: -1}
	}
	return p.diag.Readings()
}

func (p *nativeProcess) settleReadings() {
	if p == nil {
		return
	}
	awaitDrained(p.drained)
}

// PID is the child's OS process id.
func (p *nativeProcess) PID() int { return p.cmd.Process.Pid }

// Done yields the wait result once the process exits.
func (p *nativeProcess) Done() <-chan error { return p.done }

// Wait blocks until the process exits, exactly once.
func (p *nativeProcess) Wait() error {
	<-p.done
	return p.waitErr
}

// PermissionAsk is the capture contract for the tool-call permission request
// the host asked and its client has not answered (SPEC-044 ### CDT-854 AC2):
// the id the refusal must echo, the tool it names, the refusal frame itself,
// and the close that stops a second refusal of the same ask. The hostadapter
// capture is its only production implementation; a host whose spec names no
// permission ask — Claude Code, omp, mini-swe — answers no request and no
// frame, so the halt's stop leg writes nothing on those transports.
type PermissionAsk interface {
	CapturedPermissionRequest() (int, string, bool)
	PermissionRefusalFrame(int) (string, bool)
	NotePermissionRefused(int)
}

// CapturedPermissionRefusal reports the frame that refuses the session's open
// tool-call permission request (SPEC-044 ### CDT-854 AC2), read through the
// runner's stdout sink. ok is false for a capture-less start, a host that asks
// no permission, and a stream with no open ask.
func (n Native) CapturedPermissionRefusal() (frame string, tool string, ok bool) {
	src, ok := n.Stdout.(PermissionAsk)
	if !ok {
		return "", "", false
	}
	id, tool, asked := src.CapturedPermissionRequest()
	if !asked {
		return "", "", false
	}
	frame, encodable := src.PermissionRefusalFrame(id)
	if !encodable {
		return "", "", false
	}
	return frame, tool, true
}

// NotePermissionRefused closes the permission ask this runner's capture recorded
// (SPEC-044 ### CDT-854 AC2), so the halted run's stop leg answers one tool call
// once. A capture that reads no asks takes nothing.
func (n Native) NotePermissionRefused() {
	src, ok := n.Stdout.(PermissionAsk)
	if !ok {
		return
	}
	if id, _, asked := src.CapturedPermissionRequest(); asked {
		src.NotePermissionRefused(id)
	}
}

// ToolStop is the capture contract for the session's open tool call on the
// transport that auto-approves and so asks nothing (SPEC-044 ### CDT-854 AC2):
// the frame that stops it and the close that stops a repeat. The hostadapter
// capture over the Grok spec is its production shape (probe P-GK-ACP-5); a host
// whose spec names no cancel frame carries none, and the halt's stop leg writes
// nothing there.
type ToolStop interface {
	CapturedToolStop(haltTS string) (frame string, ok bool)
	NoteToolStopSent()
}

// CapturedToolStop reports the frame that stops the session's unstopped tool
// boundary (SPEC-044 ### CDT-854 AC2), read through the runner's stdout sink:
// the transport's turn-cancel frame for the boundary the stream carried after
// haltTS. ok is false for a capture-less start, a transport with no cancel
// frame, a stream with no unstopped boundary, and a session the host named no
// id for.
func (n Native) CapturedToolStop(haltTS string) (string, bool) {
	src, ok := n.Stdout.(ToolStop)
	if !ok {
		return "", false
	}
	return src.CapturedToolStop(haltTS)
}

// NoteToolStopSent closes the tool boundary this runner's capture recorded
// (SPEC-044 ### CDT-854 AC2) so the stop leg stops one call once.
func (n Native) NoteToolStopSent() {
	src, ok := n.Stdout.(ToolStop)
	if !ok {
		return
	}
	src.NoteToolStopSent()
}

// AskSource is the capture contract for the question the host asked its client
// and left open (SPEC-059 ### CDT-883 AC1): the ask request with its tool-call
// and session binding, and every option the host offered. The hostadapter capture
// over the Grok spec is its production implementation (probe P-GK-ASK-2); a host
// that asks no question answers none, so nothing parks on its transport.
type AskSource interface {
	CapturedAsk() (acpwire.AskRequest, bool)
}

// CapturedAsk reports the question the runner's stdout sink holds open
// (SPEC-059 ### CDT-883 AC1), read through the runner's sink. ok is false for a
// capture-less start, a host that asks no question, and an ask this client
// answered.
func (n Native) CapturedAsk() (acpwire.AskRequest, bool) {
	src, ok := n.Stdout.(AskSource)
	if !ok {
		return acpwire.AskRequest{}, false
	}
	return src.CapturedAsk()
}

// PremiseWitnessSource is the capture contract for the two readings a premise's
// delivery is measured against (SPEC-044 ### CDT-884 AC1/AC2): the moment the host
// named its MCP init completed, and the stamp of the newest turn-begin witness the
// stream carried. The hostadapter capture over the Grok spec is its production
// shape (probe P-GK-PREMISE); a host whose spec names neither — Claude Code, omp,
// mini-swe — answers named=false, and the premise keeps the write-side closure
// CDT-665 shipped (AC8's fail-open).
type PremiseWitnessSource interface {
	PremiseWitness() (mcpInitTS, turnBeginTS string, named bool)
}

// CapturedPremiseWitness reads the two premise-delivery readings off the runner's
// stdout sink: the MCP-init stamp the first premise prompt waits for (AC2), and
// the turn-begin witness the pair closes delivered on (AC1). named=false is a
// capture-less start and a host that names neither frame — the reading the
// premise's write-side close fails open on.
func (n Native) CapturedPremiseWitness() (mcpInitTS, turnBeginTS string, named bool) {
	src, ok := n.Stdout.(PremiseWitnessSource)
	if !ok {
		return "", "", false
	}
	return src.PremiseWitness()
}

// Steer writes one control message to the child's stdin. The message is
// untrusted text: it travels as data through a pipe, never as a command line.
// A child that has exited answers the write with EPIPE, which surfaces as the
// returned error.
func (p *nativeProcess) Steer(message string) error {
	if _, err := io.WriteString(p.stdin, message+"\n"); err != nil {
		return fmt.Errorf("agent: steer pid %d: %w", p.PID(), err)
	}
	return nil
}

// Stop signals the child: SIGTERM, then SIGKILL after the grace. A grace of
// zero skips the SIGTERM and kills immediately, so a zero-grace stop is
// deterministic. Stop waits for the exit either way, so no child is left
// unreaped.
func (p *nativeProcess) Stop(grace time.Duration) error {
	if grace < 0 {
		return fmt.Errorf("%w: %s", ErrGraceInvalid, grace)
	}
	if grace == 0 {
		if err := p.Signal(syscall.SIGKILL); err != nil && !processGone(err) {
			return fmt.Errorf("agent: kill pid %d: %w", p.PID(), err)
		}
		return p.Wait()
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		// A child that already exited cannot be signalled; report its wait
		// result instead of a signal error. The group sweep below still runs:
		// the child's exit leaves the group (its grandchildren) alive.
		if !processGone(err) {
			return fmt.Errorf("agent: stop pid %d: %w", p.PID(), err)
		}
		p.killGroupSweep()
		return p.Wait()
	}
	select {
	case <-p.done:
		// The direct child exited within the grace; a grandchild it left in
		// the group must not outlive the stop (SPEC-061 AC2).
		p.killGroupSweep()
		return p.waitErr
	case <-time.After(grace):
	}
	if err := p.Signal(syscall.SIGKILL); err != nil && !processGone(err) {
		return fmt.Errorf("agent: kill pid %d: %w", p.PID(), err)
	}
	return p.Wait()
}

// killGroupSweep SIGKILLs the child's process group and ignores every error:
// the direct child exiting does not end the group, so the sweep is the stop's
// last word on any survivor (SPEC-061 AC2). An empty group answers ESRCH; a
// daemon that re-setid'd leads a group this sweep does not own — the shim's
// scope-end kill covers that shape.
func (p *nativeProcess) killGroupSweep() {
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
}

// Signal sends one signal to the child and its whole process group
// (SPEC-061 AC1): the stop reaches the grandchildren the child spawned, not
// the direct child alone. A child that exec'd setsid (a daemon) leads no
// group this signal can deliver — ESRCH there falls back to the direct
// process, whose exit Stop still proves with the wait.
func (p *nativeProcess) Signal(sig syscall.Signal) error {
	if err := syscall.Kill(-p.cmd.Process.Pid, sig); err == nil {
		return nil
	} else if !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return p.cmd.Process.Signal(sig)
}

// processGone reports whether a signal error means the process already
// exited. Such a stop is not a failure: the outcome is the wait result.
func processGone(err error) bool {
	if err == nil {
		return false
	}
	for _, cause := range []error{os.ErrProcessDone, syscall.ESRCH} {
		if errors.Is(err, cause) {
			return true
		}
	}
	return false
}
