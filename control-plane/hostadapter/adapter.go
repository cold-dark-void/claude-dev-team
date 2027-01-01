package hostadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// NodeAgent is the node agent contract the adapter calls — the four verbs
// start, stop, status, and steer (CDT-644 AC1). The adapter realizes the
// host layer only through this contract: it never execs a host CLI, never
// opens a host session, and never touches Docker (AC1).
//
// Supervise carries one extra argument next to the agent's own start verb:
// sessionOut, the sink the runner's session output is drained into. The
// adapter reads the session id out of that stream at start (AC2); the agent
// itself does not parse host output.
type NodeAgent interface {
	Supervise(ctx context.Context, eng *journal.Engine, req agent.StartRequest, sessionOut io.Writer) error
	Stop(ctx context.Context, eng *journal.Engine, runID string, grace time.Duration) error
	Steer(ctx context.Context, eng *journal.Engine, runID, message string) error
	Status(ctx context.Context, eng *journal.Engine, runID string) (agent.StatusReport, error)
}

// FinishedCompleter is the optional close verb an agent implements when a run's
// finished workflow can be closed by a reader outside its supervision loop
// (SPEC-044 ### CDT-859 AC3): the Chief proves from the run's host session that
// the workflow is over and hands the close to the agent, which owns the close
// order. An agent that carries no such verb leaves the run running — the finding
// is all that lands.
type FinishedCompleter interface {
	CompleteFinished(ctx context.Context, eng *journal.Engine, runID string,
		res agent.FinishedSignal) error
}

// FrameSteerer is the optional steer verb an agent implements when it can
// render the injected frame from the journal seq of the intent row it just
// journaled (SPEC-044 ### CDT-854 AC1). The adapter prefers it: the seq is only
// knowable inside the agent, and the frame must carry it so a card the session
// writes can name it. An agent that implements only Steer keeps working — the
// frame is built from the message as given, and its card carries no link.
type FrameSteerer interface {
	SteerFrame(ctx context.Context, eng *journal.Engine, runID, message string,
		render func(intentSeq int64) string) error
}

// Client binds the seam to the node agent's *agent.Agent. Every verb is the
// agent's own; Supervise additionally names the agent's native runner for that
// one run and points its output drain at sessionOut. One Client drives many
// runs at once, the way chiefd supervises parallel runs: each start names its
// own runner, so no run's capture is ever a field the next start overwrites
// (SPEC-044 CDT-805 AC3).
type Client struct{ A *agent.Agent }

// CompleteFinished is the finished-run close, taken through the agent that
// carries the verb — the FrameSteerer shape: the adapter prefers the agent's own
// verb and names its absence. An agent with no verb is the fail-closed answer:
// the caller records the refusal and closes nothing.
func (a *Adapter) CompleteFinished(ctx context.Context, eng *journal.Engine,
	runID string, res agent.FinishedSignal) error {
	fc, ok := a.Agent.(FinishedCompleter)
	if !ok {
		return fmt.Errorf("%w: %T carries no finished-run close verb",
			ErrNoFinishedClose, a.Agent)
	}
	return fc.CompleteFinished(ctx, eng, runID, res)
}

// NewClient returns the seam over one node agent.
func NewClient(a *agent.Agent) *Client { return &Client{A: a} }

// CorrectionDeliveryWait reports the configured correction-delivery bound so
// the Chief's post-restart readiness wait uses the same deadline.
func (c *Client) CorrectionDeliveryWait() time.Duration {
	if c.A != nil && c.A.SteerAnswerWait > 0 {
		return c.A.SteerAnswerWait
	}
	return agent.DefaultSteerAnswerWait
}

// CorrectionRunnerReady reads the live runner registration's capture.
func (c *Client) CorrectionRunnerReady(runID, expectedSession string) bool {
	return c.A != nil && c.A.CorrectionRunnerReady(runID, expectedSession)
}

// CompleteFinished is the node agent's finished-run close verb (SPEC-044
// ### CDT-859 AC3), carried by the built client the same way AdoptSupervise is:
// `New` binds the seam to this client, so the finished close a reader outside the
// supervision loop proves reaches `*agent.Agent` and is never the seam's
// "carries no verb" refusal.
func (c *Client) CompleteFinished(ctx context.Context, eng *journal.Engine,
	runID string, res agent.FinishedSignal) error {
	return c.A.CompleteFinished(ctx, eng, runID, res)
}

// Supervise is the agent's start verb with the native runner selected for this
// run: one host-CLI process on the node's own OS, spawned and supervised by the
// agent (CDT-644 AC2). The session output is the runner's stdout; the adapter
// scans it for the session id.
//
// The runner travels with the run (SPEC-044 CDT-805 AC3): the agent registers
// it for req.RunID for the life of that supervision and reads every capture —
// the session id, the progress time, and the session-text tail the completion
// banner is scanned from — through it. The adapter's per-run Capture is
// therefore reachable for its own run alone, and a start of a second run leaves
// the first run's tail where that run can read it.
func (c *Client) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	return c.A.SuperviseWithRunner(ctx, eng, req, c.runnerFor(sessionOut))
}

// runnerFor names the runner of one run (SPEC-044 CDT-829 AC1): the node's
// shim-backed runner over this run's own session sink, so the run's host
// process and stdio live in the run's shim while the capture stays this run's.
// A node whose selection is not shim-backed gets the plain native runner —
// byte-for-byte the runner every start rode before CDT-829.
func (c *Client) runnerFor(sessionOut io.Writer) agent.Runner {
	if base, ok := c.A.Runner.(*agent.ShimRunner); ok {
		runShim := *base
		runShim.Native = agent.Native{Stdout: sessionOut}
		return &runShim
	}
	return agent.Native{Stdout: sessionOut}
}

// AdoptSupervise is the node agent's reattach verb (SPEC-044 CDT-829 AC2): the
// run keeps the host process its shim owns, and this client becomes the
// session's client again over the shim's socket.
func (c *Client) AdoptSupervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, sessionOut io.Writer) error {
	return c.A.AdoptWithRunner(ctx, eng, req, c.runnerFor(sessionOut))
}

// Stop is the agent's stop verb, unchanged.
func (c *Client) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return c.A.Stop(ctx, eng, runID, grace)
}

// Steer is the agent's steer verb, unchanged: the frame the adapter encoded
// is the message, and the delivery stays the agent's step-boundary mechanic.
func (c *Client) Steer(ctx context.Context, eng *journal.Engine,
	runID, message string) error {
	return c.A.Steer(ctx, eng, runID, message)
}

// Status is the agent's status verb, unchanged.
func (c *Client) Status(ctx context.Context, eng *journal.Engine,
	runID string) (agent.StatusReport, error) {
	return c.A.Status(ctx, eng, runID)
}

// Adapter is the host adapter of control plane Option C+ (CDT-626): the
// per-host driver that starts, resumes, steers, and observes a host session
// (CONTEXT.md § Host adapter), for the hosts and paths the capability matrix
// names.
type Adapter struct {
	// Agent is the node agent every host action goes through (AC1).
	Agent NodeAgent

	// Now is the clock, passed through to the agent when it is set.
	Now func() time.Time

	// versionProbe is the host-version seam. nil executes <command> --version
	// with a bounded context; tests inject the probe result and failure.
	versionProbe func(context.Context, string, ...string) (string, error)

	// runs is the per-run record of this adapter process: the host, the
	// session-id capture, and the steer request-id counter. The mutex
	// serializes the map and the counters.
	mu    sync.Mutex
	runs  map[string]*runRecord
	seqMu sync.Mutex
	seqs  map[string]int
}

// runRecord is one run the adapter started: its host and its session-id
// capture.
type runRecord struct {
	Host Host
	Cap  *Capture
}

// New returns an adapter over one node agent.
func New(a *agent.Agent) *Adapter {
	return &Adapter{Agent: NewClient(a), runs: map[string]*runRecord{}, seqs: map[string]int{}}
}

// StartRequest is one start verb for one host.
type StartRequest struct {
	RunID    string
	Ticket   string
	Workflow string
	Model    string
	Host     Host

	// Credentials are the env-var injections the run carries into the
	// runner's environment. Each resolves against the B7 proven-name table
	// before anything is written: an unproven name refuses the start
	// fail-closed (AC5/B7).
	Credentials []InjectCredential

	// RunCaps are the operator's per-run budget caps (SPEC-046 M5). They
	// ride the run-scoped non-credential channel beside the credential
	// entries — into that run's runner environment only, never the premise
	// command line, the chiefd unit environment, or another run's
	// environment. Zero means unset.
	RunCaps RunCaps

	// Premise is the run's work premise — the ticket record's text — which
	// the node agent delivers as the session's first turn (SPEC-044
	// CDT-665). The adapter renders it through the host's first-turn frame;
	// a host with no steerable route refuses the start (AC5). Empty leaves
	// premise resolution to the node agent's durable claim fallback.
	Premise string
}

// Start begins one host session for a run. The matrix gates the route
// first — a host × headless-streaming cell that is not supported returns the
// cell verdict as a refusal (AC6) and no journal row is written — then the
// adapter hands the host's launch argv to the node agent's start verb. The
// returned Capture records the session id as the host names it in the
// session output (AC2: captured at start). A start that carries a Premise
// gates the host's first-turn frame as well, and every start carries the
// renderer the host's spec names (SPEC-044 CDT-665 M16/AC5).
func (a *Adapter) Start(ctx context.Context, eng *journal.Engine,
	req StartRequest) (*Capture, error) {
	sp, err := a.launchOf(req.Host, req.Credentials, req.RunCaps)
	if err != nil {
		return nil, err
	}
	// CDT-763-C3: the run carries its own id in its environment, so the
	// workflow's write point journals its title against the run it belongs
	// to. The entry rides the same fail-closed channel as the caps — the
	// gate refuses before the node agent sees the start and before any
	// journal row is written.
	runEnv, err := runEnvEntry(EnvRunID, req.RunID)
	if err != nil {
		return nil, err
	}
	sp.Env = append(sp.Env, runEnv)
	// CDT-665 AC1/AC5: the renderer travels with the spawn on the host's
	// spec, so a takeover re-spawn with no premise text of its own can still
	// perform the run's pending premise row. A start that carries a premise
	// is matrix-gated first, so a host with no steerable route refuses the
	// start and writes no row.
	premiseFrame, err := premiseFrameOf(req.Host, req.Premise)
	if err != nil {
		return nil, err
	}
	cap := NewCapture(req.Host)
	err = a.supervise(ctx, eng, req.RunID, req.Host, cap, agent.StartRequest{
		RunID: req.RunID, Ticket: req.Ticket, Workflow: req.Workflow,
		Model: req.Model, Command: sp.Command, Args: sp.Args, Env: sp.Env,
		Premise: req.Premise, PremiseFrame: premiseFrame,
		Handshake:             handshakeFramesOf(req.Host),
		LaunchFrames:          launchFramesOf(req.Host),
		HostVersionUnverified: a.hostVersionUnverified(ctx, req.Host),
		// SPEC-044 CDT-721-C4: the host names the queue's per-host run
		// limit, so the admission gate and the slot ledger key on it.
		Host: string(req.Host),
		// SPEC-046 M7: the caps that ride this runner's environment are
		// journaled on the same start, so a retry and a takeover re-spawn
		// read the run's own values back from the journal.
		WallclockCapS: req.RunCaps.WallclockCapS,
		IterationCapS: req.RunCaps.IterationCapS,
	})
	return cap, err
}

// ResumeRequest is one resume of a dead host session along the matrix AC-4
// named path of its host (AC2).
type ResumeRequest struct {
	RunID    string
	Ticket   string
	Workflow string
	Model    string
	Host     Host
	// SessionID is the id captured at start. The by-id resume path needs
	// it; the Continue path (newest session in the working directory)
	// does not.
	SessionID string
	// Continue resumes the newest session in the cwd (omp `-c/--continue`)
	// instead of by id. Grok refuses it: its resume rides the ACP transport,
	// which names no continue-resume (SPEC-044 CDT-760 AC1) — the by-id load
	// is the one ACP resume, and it is the takeover's path.
	Continue bool
	// Fork resumes into a new session id (the headless `--fork-session`
	// route). Grok refuses it for the same reason as Continue.
	Fork bool
	// OperatorResume passes the chief's operator-resume switch through to the
	// node agent (SPEC-045 M5): the supervision gate then resumes the run's
	// current halt reason. It adds no verb, no capability, and no event kind.
	OperatorResume bool
	// CorrectionResume marks an operator correction's halted-run resume. It
	// spends no automatic-resume retry budget.
	CorrectionResume bool
	// ContinuePrompt is the continue prompt of SPEC-054 AC8: the one turn the
	// parent gets after a resume that loaded its session back, naming every
	// subagent and background shell the unload ended. It rides the loaded-session
	// route alone: a headless argv resume replays the session inside the host
	// CLI, and a route that opens a fresh session has nothing that ended.
	ContinuePrompt string
	// Premise is the journaled work premise a resume of a run halted
	// premise_undelivered re-sends as the loaded session's first turn
	// (SPEC-054 ### CDT-912 AC2): the session that comes back never took its
	// premise, so it is owed the premise frame, not the continue prompt, and
	// the two ride one resume never together. A resume that carries a premise
	// gates the host's first-turn frame as a start does. Empty on every other
	// resume.
	Premise string
	// Idle is the session's idle reading at the moment of the resume
	// (SPEC-044 ### CDT-860 AC3): the loaded session whose turn the host ended
	// mid-turn streams no boundary frame of its own, so a fresh capture would
	// read no boundary and a queued correction would sit unwritten past the
	// queue bound. nil seeds nothing (the reading is then frame-derived, exactly
	// as shipped); true seeds the idle reading the reattach route seeds with the
	// shim's own (SPEC-058 AC2), and the steer gate opens at the idle leg.
	Idle *bool
	// CompletedIdle is the additive completed-turn half of the loaded
	// session's reading. It is set only when the session tree proves a
	// completed turn; a generic idle seed leaves it nil.
	CompletedIdle *bool

	// Credentials is C8 wiring scope (review N5): a resumed session whose
	// host CLI reads an env-var credential needs the proven-name injection
	// re-applied on the re-spawn. No encoded host needs it today — the omp
	// rows read the auth store, and the others read their own login files —
	// so Resume does not carry the field yet; wire it when one does.
}

// Resume re-spawns the host session of a dead run along its AC-4 named path.
// The invocation is one host transport: for the hosts that open their session
// on their own transport it is the distinct headless resume command (review
// B1); for a host whose steerable transport is the client's it is that
// transport — the launch argv plus the handshake that loads the captured
// session, so the argv and the frames never come from two transports
// (SPEC-044 CDT-760 AC1). resumeSpawnOf is the single builder of that pair.
// The machine side is the existing run_resumed path: the node agent's
// recovery resumes a halted:stalled run and re-spawns the
// runner as the next attempt (the CDT-626 adoption policy), so the adapter
// adds no run state and no event kind — no lifecycle-graph change. C8
// wiring scope: on a halted run this verb must ride the machine's
// run_resumed recovery (the takeover re-spawn), not a fresh claim; the
// dead-run path lands with the C8 run orchestration. The matrix gates the
// route first: an unsupported resume cell returns the verdict as a refusal
// (AC6), a resume by id without the captured session id refuses with
// ErrNoSessionID, and a request setting both Continue and Fork refuses with
// ErrResumeAmbiguous.
func (a *Adapter) Resume(ctx context.Context, eng *journal.Engine,
	req ResumeRequest) (*Capture, error) {
	if req.Continue && req.Fork {
		return nil, fmt.Errorf("%w: continue and fork are mutually exclusive",
			ErrResumeAmbiguous)
	}
	if err := route(req.Host, CapResume); err != nil {
		return nil, err
	}
	// The load verdict travels into the route as this record (SPEC-044
	// CDT-807 AC4): the matrix is read here, once, and read-only.
	spawn, err := resumeSpawnOf(req, acpLoadVerdict(req.Host))
	if err != nil {
		return nil, err
	}
	cap := NewCaptureRoute(req.Host, spawn.SessionIDFromLine, spawn.SessionFrame)
	if req.Idle != nil {
		// The reading the caller proved on the loaded session seeds the fresh
		// capture (SPEC-044 ### CDT-860 AC3). It rides the seed lane, not the
		// reattach lane's NoteIdle: this route writes the prompt frames that
		// session never answers, and a reading cleared by this client's own
		// write is how S118's corrections stayed unwritten. A host whose spec
		// names no boundary source ignores the seed.
		cap.NoteIdleSeed(*req.Idle)
	}
	if req.CompletedIdle != nil {
		cap.NoteCompletedTurnIdleSeed(*req.CompletedIdle)
	}
	// CDT-665 M16: an ordinary resume carries no premise text of its own — the
	// resumed session continues a session that already opened — yet it carries
	// the host's first-turn renderer, because this verb is also a takeover
	// re-adoption (SPEC-044 AC3/CDT-661): a premise row the dead stint left
	// PENDING is performed by the re-spawn, from the text that row carries.
	// The premise_undelivered re-send of SPEC-054 ### CDT-912 AC2 is the
	// exception, and req.Premise gates its first-turn frame as a start's does.
	premiseFrame, err := premiseFrameOf(req.Host, req.Premise)
	if err != nil {
		return nil, err
	}
	start := agent.StartRequest{
		RunID: req.RunID, Ticket: req.Ticket, Workflow: req.Workflow,
		Model: req.Model, Command: spawn.Command, Args: spawn.Args,
		Premise: req.Premise, PremiseFrame: premiseFrame,
		OperatorResume: req.OperatorResume, CorrectionResume: req.CorrectionResume,
		ResumeSuppressesPremiseFallback: true,
		// The re-spawn's child is a new agent on the host's transport, so the
		// handshake rides it too (SPEC-044 CDT-679 AC1) — the handshake of
		// the transport this argv starts, never the host's start handshake on
		// top of another argv (CDT-760 AC1).
		Handshake: spawn.Handshake,
		// The resume rides the same admission gate as the start: one slot
		// is one runner, and the run id is stable across the re-spawn, so
		// the replay-grant re-derives the held slot (SPEC-044 CDT-721-C4).
		Host: string(req.Host),
		// SPEC-044 ### CDT-889 AC1: the session frame this route sends and the
		// journaled session it reloads travel with the spawn, so the agent
		// sizes the captured-session-id wait from the session on disk. A
		// route that names no frame is a start route and rides 30 s.
		SessionRoute:    spawn.SessionFrame.method,
		ResumeSessionID: req.SessionID,
	}
	// The continue prompt rides the loaded-session route alone (SPEC-054 AC8):
	// the session that comes back over session/load is the one whose subagents
	// and background shells the unload ended. A headless argv resume replays the
	// session inside the host CLI, and CDT-760 AC1's fallback opens a session
	// that never had them, so neither carries a prompt.
	//
	// A resume that carries a premise carries no prompt (SPEC-054 ### CDT-912
	// AC2): the session that never took its premise is owed the premise, and the
	// two ride one resume never together — the premise wins the seam.
	if spawn.loadsSession() && req.Premise == "" {
		start.Continue = req.ContinuePrompt
		start.ContinueFrame = premiseFrame
	}
	err = a.supervise(ctx, eng, req.RunID, req.Host, cap, start)
	return cap, err
}

// AdoptRequest is one reattachment to a run's live shim (SPEC-044 CDT-829 AC2).
// It names no argv, no handshake, and no session id: the run's host process and
// its open session are already there, and this verb takes the client side of
// the transport again.
type AdoptRequest struct {
	RunID    string
	Ticket   string
	Workflow string
	Model    string
	Host     Host
	// InflightRequestID is the newest ACP request id the run's shim reported, 0
	// when it named none. The steer counter continues from it so a correction
	// after the reattach never reuses an id the host still owes an answer for
	// (SPEC-044 CDT-829 AC2).
	InflightRequestID int
	// Idle is the sticky idle reading the run's shim reported at the takeover
	// (SPEC-058 AC2): nil when the shim named none (the pre-C3 shim shape),
	// true when the session was idle, false when it was not. It seeds the
	// reattached capture before the first tick — nil seeds nothing.
	Idle *bool
	// OperatorResume and CorrectionResume carry the existing resume gates to
	// the node agent when a halted run is reattached rather than spawned.
	OperatorResume   bool
	CorrectionResume bool
}

// Adopter is the node agent's optional reattach verb. The adapter asks for it
// through the seam, so a node agent with no shim route is unchanged and the
// existing fakes keep their shape.
type Adopter interface {
	AdoptSupervise(ctx context.Context, eng *journal.Engine,
		req agent.StartRequest, sessionOut io.Writer) error
}

// Adopt reattaches to a live run through its shim: no spawn, no new attempt, no
// host transport, no journal verb of its own (SPEC-044 CDT-829 AC2). The capture
// is the start's capture — the transport this session opened on — seeded with the
// in-flight id the shim reported, so the response that ends the turn is matched
// and the run's turn continues.
//
// It is the takeover's preferred road; a node agent that carries no reattach
// route refuses with the named error, and the caller takes the CDT-660 re-spawn
// (AC5).
func (a *Adapter) Adopt(ctx context.Context, eng *journal.Engine,
	req AdoptRequest) (*Capture, error) {
	adopter, ok := a.Agent.(Adopter)
	if !ok {
		return nil, fmt.Errorf("hostadapter: the node agent carries no shim reattach route, "+
			"so run %s takes the takeover re-spawn (SPEC-044 CDT-829 AC2/AC5)", req.RunID)
	}
	cap := NewCapture(req.Host)
	cap.NoteInflight(req.InflightRequestID)
	// The shim-reported idle reading seeds the capture before the streams
	// attach and the first tick reads it (SPEC-058 AC2). nil is unknown: the
	// capture stays frame-derived (the pre-C3 shim behavior).
	if req.Idle != nil {
		cap.NoteIdle(*req.Idle)
	}
	a.seedSeq(req.RunID, req.InflightRequestID)
	// The re-adoption carries no premise text of its own: the run's PENDING
	// premise row carries it, and the renderer is the host's (CDT-665 M16) —
	// the same pairing the resume rides.
	premiseFrame, err := premiseFrameOf(req.Host, "")
	if err != nil {
		return nil, err
	}
	err = adopter.AdoptSupervise(ctx, eng, agent.StartRequest{
		RunID: req.RunID, Ticket: req.Ticket, Workflow: req.Workflow,
		Model: req.Model, PremiseFrame: premiseFrame,
		Host: string(req.Host), OperatorResume: req.OperatorResume,
		CorrectionResume: req.CorrectionResume,
	}, cap)
	return cap, err
}

// ResumeRoute reports whether the matrix names a supported resume cell for a
// host (CDT-661 AC4). It is the pre-check a caller runs before it asks for a
// resume — the takeover's adoption path uses it to choose between
// Adapter.Resume and a fresh Start. A false answer is the cell's verdict, never
// an error: an unknown host has no route either.
func ResumeRoute(h Host) bool { return route(h, CapResume) == nil }

// StreamRoute reports whether the matrix names a supported
// headless-streaming cell for a host (SPEC-044 CDT-829 AC6). It is the
// pre-check a caller runs before it asks for a shim reattach: a run whose
// host streams its session over the pipe the shim owns can be reattached,
// and one whose cell is documentation-only cannot. The matrix gains no cell
// for the reattach — the existing stream capability is the gate. A false
// answer is the cell's verdict, never an error: an unknown host has no route
// either.
func StreamRoute(h Host) bool { return route(h, CapHeadlessStream) == nil }

// PremiseRoute returns the first-turn frame renderer of one host — the frame
// that carries a run's work premise into the session as its first turn
// (SPEC-044 CDT-665 AC1). It is the pre-check a caller runs before it asks
// for a premise delivery. The matrix gates the route first: a host with no
// steerable route answers with its cell verdict as a refusal (AC5), and an
// unknown host is a named error. The renderer answers ok=false for as long as
// the frame has no session id to name — the ACP transport names the session
// in the frame (probe P-GK-ACP-1) — so a premise is never rendered blind.
func PremiseRoute(h Host) (func(sessionID, premise string, seq int) (string, bool), error) {
	if err := route(h, CapSteer); err != nil {
		return nil, err
	}
	sp, err := specOf(h)
	if err != nil {
		return nil, err
	}
	if sp.PremiseFrame == nil {
		return nil, refusalOf(h, CapSteer,
			fmt.Sprintf("%s names no first-turn frame: the premise needs the steerable "+
				"route the matrix (c) cell records", h))
	}
	return sp.PremiseFrame, nil
}

// PremiseWitnessNamed reports whether the host spec names a turn-begin witness
// for premise delivery. Hosts without one keep the write-side closure and are
// not candidates for the CDT-918 running-run resend ladder.
func PremiseWitnessNamed(h Host) bool {
	sp, err := specOf(h)
	return err == nil && sp.TurnBeginFromLine != nil
}

// premiseFrameOf resolves the first-turn renderer one spawn carries (SPEC-044
// CDT-665 M16). It is gated on the host's SPEC, never on the caller's text.
//
// A start that carries a premise is gated by PremiseRoute: a host with no
// steerable route refuses with its matrix cell (AC5) before any row lands.
//
// A spawn that carries no premise text attaches the renderer whenever the
// host's spec names one. That is the takeover re-adoption: the run's PENDING
// premise row carries the text (the chief stores no ticket text, M16), so the
// renderer must travel with a re-spawn that has no premise of its own — with
// nil here the re-adoption closes the row undelivered and the crash window is
// never performed.
//
// A host whose spec names no first-turn frame answers nil, never a refusal: a
// premise-less mini-swe re-spawn behaves exactly as it did before CDT-665
// (its start refusal is the matrix (b) cell, which launchOf owns), and the
// agent journals no premise row when it has neither a row nor text.
func premiseFrameOf(h Host, premise string) (agent.PremiseFrame, error) {
	if premise != "" {
		render, err := PremiseRoute(h)
		if err != nil {
			return nil, err
		}
		return render, nil
	}
	sp, err := specOf(h)
	if err != nil {
		return nil, err
	}
	if sp.PremiseFrame == nil {
		return nil, nil
	}
	return agent.PremiseFrame(sp.PremiseFrame), nil
}

// handshakeFramesOf resolves the client handshake one spawn carries (SPEC-044
// CDT-679 AC1). It is gated on the host's SPEC, never on the caller's request:
// a host that opens its session on its own transport — Claude Code, omp,
// mini-swe — answers nil and its start is byte-unchanged. Every spawn of a
// host that names frames carries them, so a takeover re-spawn writes the
// handshake its new child needs. An unknown host is refused by launchOf or the
// route check before this runs; its nil answer travels nothing.
func handshakeFramesOf(h Host) agent.HandshakeFrames {
	sp, err := specOf(h)
	if err != nil || sp.HandshakeFrames == nil {
		return nil
	}
	return agent.HandshakeFrames(sp.HandshakeFrames)
}

func launchFramesOf(h Host) func() []string {
	sp, err := specOf(h)
	if err != nil {
		return nil
	}
	return sp.LaunchFrames
}

// SteerRequest is one correction for one running host session.
type SteerRequest struct {
	RunID string
	Host  Host
	// SessionID is the session the correction rides (the ACP transport
	// names it in the frame; the other hosts ignore it).
	SessionID string
	// Message is the correction. Untrusted text: it travels as data inside
	// the host's control-message frame, never as a command line.
	Message string
}

// Steer delivers one correction at the next step boundary (AC3). The
// glossary Steer term is written unchanged and the six probes hold it —
// mid-stream injection consumed at the next step boundary, never a separate
// turn — so the adapter encodes the correction into the host's
// control-message frame and hands it to the node agent's steer verb, whose
// delivery is the step-boundary mechanic. The frame's request id is allocated
// from a per-run space disjoint from the handshake ids (0/1/2), the premise
// and continue frame ids (the attempt), every prior steer id, and any
// reattach-owed in-flight id (SPEC-057 CDT-855-C1 AC2). The matrix gates the
// route first: an unsupported steer cell returns the verdict as a refusal
// (AC6).
//
// The frame carries the seq of its own journaled intent row
// (SPEC-044 ### CDT-854 AC1): the agent journals the row, renders the frame
// from that seq, and the session reads the number out of the frame it is
// handed. That is the only link that makes an operator/actor card stand, and
// the number travels as data inside the host's own frame, never as a second
// channel.
func (a *Adapter) Steer(ctx context.Context, eng *journal.Engine,
	req SteerRequest) error {
	if err := route(req.Host, CapSteer); err != nil {
		return err
	}
	sp, err := specOf(req.Host)
	if err != nil {
		return err
	}
	// A run parked on a question is answered, not steered (SPEC-059 ### CDT-883
	// AC2): the open ask decides the frame, so the operator's ruling lands as the
	// tool result of the call that asked, on the session that is still open.
	if ask, asked := a.capturedAsk(req.RunID); asked && sp.AskAnswerFrame != nil {
		return a.steerAskAnswer(ctx, eng, req, sp, ask)
	}
	seq := a.nextSeq(ctx, eng, req.RunID)
	// The capture registers this frame's request id on the write path
	// (noteFrameID → Native.CaptureRequestID → Capture.NoteRequestID, before
	// proc.Steer); registering it here at queue time cleared the run's idle
	// reading, stranding a correction queued to an idle session (SPEC-058 AC1
	// Q1, the CDT-867 stall).
	return a.dispatchSteer(ctx, eng, req.RunID, req.Message,
		sp.SteerFrame(req.SessionID, req.Message, seq),
		func(intentSeq int64) string {
			return sp.SteerFrame(req.SessionID, req.Message+correctionTag(intentSeq), seq)
		})
}

// dispatchSteer is the hand-off of one correction to the node agent
// (SPEC-044 ### CDT-854 AC1, SPEC-059 ### CDT-883 AC2): the frame verb when the
// agent has one, with `render` drawing the host frame from the intent row's own
// seq, and the plain-message verb with `legacyFrame` — the frame the adapter
// built itself, carrying no link — when it does not (the CDT-648 shape, where a
// card the session writes from the correction names no `correction_seq` and
// chiefd refuses it). Every frame shape the adapter knows rides this one
// dispatch: the host's steer frame and the answer to an open ask.
func (a *Adapter) dispatchSteer(ctx context.Context, eng *journal.Engine,
	runID, message, legacyFrame string, render func(intentSeq int64) string) error {
	fs, ok := a.Agent.(FrameSteerer)
	if !ok {
		return a.Agent.Steer(ctx, eng, runID, legacyFrame)
	}
	return fs.SteerFrame(ctx, eng, runID, message, render)
}

// steerAskAnswer delivers the operator's ruling to a run parked on a question
// (SPEC-059 ### CDT-883 AC2): the frame is the answer to the ask's own request
// id, so the ruling is that tool call's result on the SAME session and the turn
// the question blocked continues. It is never the host's steer frame — a
// `session/prompt` is a new turn, not the result the blocked call waits for — and
// it carries no correction link: the ask request is the agent's own, and the
// intent row keeps the operator's text, so the corrections surface reads the
// ruling, never its wire frame (AC2).
func (a *Adapter) steerAskAnswer(ctx context.Context, eng *journal.Engine,
	req SteerRequest, sp spec, ask acpwire.AskRequest) error {
	frame, ok := sp.AskAnswerFrame(ask, req.Message)
	if !ok {
		return fmt.Errorf("%w: run %s is parked on a question and the answer carries "+
			"no text: the run never answers its own ask", journal.ErrInvalid, req.RunID)
	}
	// The answer rides the same dispatch as the steer frame, and the render
	// ignores the intent seq: the ask request is the agent's own, so the frame
	// is the pinned response to that id and nothing else.
	return a.dispatchSteer(ctx, eng, req.RunID, req.Message, frame,
		func(int64) string { return frame })
}

// capturedAsk returns the question ask one run's capture holds open, and whether
// it holds one (SPEC-059 ### CDT-883 AC1). A run the adapter never started, a
// host that asks no question, and an ask this client answered name none.
func (a *Adapter) capturedAsk(runID string) (acpwire.AskRequest, bool) {
	var ask acpwire.AskRequest
	found := false
	a.withCapture(runID, func(cap *Capture) {
		ask, found = cap.CapturedAsk()
	})
	return ask, found
}

// correctionTag is the trailer a steer frame's message carries: the journal seq
// of the intent row behind the correction, plus the one line that tells the
// session what to do with it. A card the session writes from an operator
// correction names that seq as its `correction_seq` (through
// skills/autopilot/append-card.sh --correction-seq), and chiefd's link law is
// what makes it stand (SPEC-044 ### CDT-854 AC1).
func correctionTag(intentSeq int64) string {
	return fmt.Sprintf("\n\n[correction_seq=%d] chiefd: the ruling above is journaled at "+
		"seq %d; a decision card written from it names --correction-seq %d.",
		intentSeq, intentSeq, intentSeq)
}

// Observation is one observe reading: the node agent's status report and the
// session id the run's capture holds (empty before the host named one).
type Observation struct {
	Report    agent.StatusReport `json:"report"`
	SessionID string             `json:"session_id,omitempty"`
}

// Observe reads a run through the node agent's status verb. The reading is
// the agent's own: on a running run the agent journals it (intent, then
// outcome), on any other state it is a pure read and the report says so.
func (a *Adapter) Observe(ctx context.Context, eng *journal.Engine,
	runID string) (Observation, error) {
	rep, err := a.Agent.Status(ctx, eng, runID)
	if err != nil {
		return Observation{}, err
	}
	return Observation{Report: rep, SessionID: a.sessionID(runID)}, nil
}

// Stop stops a run through the node agent's stop verb: the intent row, then
// SIGTERM, then SIGKILL after the grace, then the outcome row and the named
// halt halted:operator_halt.
func (a *Adapter) Stop(ctx context.Context, eng *journal.Engine,
	runID string, grace time.Duration) error {
	return a.Agent.Stop(ctx, eng, runID, grace)
}

// supervise hands one start to the node agent and records the run. The
// agent's own verb refuses an invalid run id or a refused state before any
// row is written; the adapter only routes.
func (a *Adapter) supervise(ctx context.Context, eng *journal.Engine,
	runID string, host Host, cap *Capture, req agent.StartRequest) error {
	a.mu.Lock()
	if a.runs == nil {
		a.runs = map[string]*runRecord{}
	}
	a.runs[runID] = &runRecord{Host: host, Cap: cap}
	a.mu.Unlock()
	return a.Agent.Supervise(ctx, eng, req, cap)
}

// hostVersionUnverified probes only hosts that carry a recorded version
// range. Probe failure never refuses the launch; it returns the observation
// the agent journals once per run.
func (a *Adapter) hostVersionUnverified(ctx context.Context, h Host) string {
	sp, err := specOf(h)
	if err != nil || sp.ProbedVersionMin == "" {
		return ""
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var output string
	var probeErr error
	if a.versionProbe != nil {
		output, probeErr = a.versionProbe(probeCtx, sp.LaunchCommand, "--version")
	} else {
		var raw []byte
		raw, probeErr = exec.CommandContext(probeCtx, sp.LaunchCommand, "--version").CombinedOutput()
		output = string(raw)
	}
	return ompVersionObservation(sp, output, probeErr)
}

// launchOf resolves one host's launch argv and environment. The matrix
// gates the route first (AC6); the credentials resolve against the B7
// proven-name table (AC5) — an unproven name refuses the launch; the run
// caps resolve against the closed non-credential allowlist (SPEC-046 M5) —
// any other name refuses the launch the same way. Every refusal lands here,
// before the node agent sees the start and before any journal row is
// written.
func (a *Adapter) launchOf(h Host, creds []InjectCredential, caps RunCaps) (agentLaunch, error) {
	if err := route(h, CapHeadlessStream); err != nil {
		return agentLaunch{}, err
	}
	sp, err := specOf(h)
	if err != nil {
		return agentLaunch{}, err
	}
	capEnv, err := caps.EnvEntries()
	if err != nil {
		return agentLaunch{}, err
	}
	env := make([]string, 0, len(creds)+len(capEnv))
	for _, c := range creds {
		entry, err := c.EnvEntry()
		if err != nil {
			return agentLaunch{}, err
		}
		env = append(env, entry)
	}
	env = append(env, capEnv...)
	return agentLaunch{Command: sp.LaunchCommand,
		Args: append([]string(nil), sp.LaunchArgs...), Env: env}, nil
}

// agentLaunch is one resolved start: the host CLI command, its argv, and the
// launch environment — the proven credential env entries with the run's
// cap entries appended.
type agentLaunch struct {
	Command string
	Args    []string
	Env     []string
}

// ---------------------------------------------------------------------------
// SPEC-046 CDT-677 M5 — the run-scoped non-credential environment channel
// ---------------------------------------------------------------------------

// The run-scoped environment names, written exactly as the plugin names them:
// the autopilot engine reads both caps from the session environment
// (skills/autopilot/budget-check.sh), and the run's write point reads its own
// id from the session environment (CDT-763-C3, the ticket.title journal
// append). The channel adds no plugin flag and changes no name
// (SPEC-033 N12/N14, SPEC-046 M6).
const (
	EnvCapWallclock = "AUTOPILOT_WALLCLOCK_CAP"
	EnvCapIteration = "AUTOPILOT_ITERATION_CAP"
	EnvRunID        = "AUTOPILOT_RUN_ID"
)

// runEnvAllowlist is the channel's closed name set: the two cap names and the
// run's own id. A start that asks the channel for any other name refuses
// fail-closed — the same shape as the B7 credential gate, and the reason the
// run environment never carries a name through a guess.
var runEnvAllowlist = []string{EnvCapWallclock, EnvCapIteration, EnvRunID}

// The channel's typed refusals. They live with the channel; the package's
// other refusals are in errors.go.
var (
	// ErrRunEnvNameNotAllowed is the SPEC-046 M5 fail-closed rule: a name
	// outside the closed run-env allowlist never enters the run environment.
	// The caps and the run id are not credentials, so this gate is separate
	// from ErrCredentialNameUnproven and the B7 table.
	ErrRunEnvNameNotAllowed = errors.New("hostadapter: environment name is not on the run-scoped allowlist")

	// ErrRunCapsInvalid refuses a cap that is set to a non-positive value
	// (SPEC-046 M3/M7: positive integers, zero means unset).
	ErrRunCapsInvalid = errors.New("hostadapter: run budget cap is not a positive integer")
)

// RunEnvAllowlist is the channel's closed name set, for tests and surfaces.
// The copy keeps the package's set closed to a caller.
func RunEnvAllowlist() []string {
	out := make([]string, len(runEnvAllowlist))
	copy(out, runEnvAllowlist)
	return out
}

// RunCaps are one run's operator-set budget caps (SPEC-046 M5). They ride
// that run's runner environment and nothing else: not the premise command
// line, not the chiefd unit environment, not another run's environment. Zero
// means unset — the run keeps the budget the plugin derives for itself.
type RunCaps struct {
	WallclockCapS int64
	IterationCapS int64
}

// EnvEntries composes the channel entries in allowlist order. A cap that is
// set must be positive; a negative value is a caller defect and refuses
// fail-closed. The rendering goes through runEnvEntry, so the allowlist gates
// every entry the adapter writes.
func (c RunCaps) EnvEntries() ([]string, error) {
	set := []struct {
		name  string
		value int64
	}{
		{EnvCapWallclock, c.WallclockCapS},
		{EnvCapIteration, c.IterationCapS},
	}
	var out []string
	for _, e := range set {
		if e.value == 0 {
			continue
		}
		if e.value < 0 {
			return nil, fmt.Errorf("%w: %s = %d", ErrRunCapsInvalid, e.name, e.value)
		}
		entry, err := runEnvEntry(e.name, strconv.FormatInt(e.value, 10))
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

// runEnvEntry is the channel gate: it validates one name against the closed
// allowlist and renders the NAME=value entry. The name is matched exactly —
// a near-miss, a lowercase spelling, or a credential name is a refusal, never
// a coercion onto an allowed name. An empty value is a refusal too: a cap
// entry with no value is not the plugin's "unset" signal.
func runEnvEntry(name, value string) (string, error) {
	if !allowedRunEnvName(name) {
		return "", fmt.Errorf("%w: %q is not one of %s",
			ErrRunEnvNameNotAllowed, name, strings.Join(runEnvAllowlist, ", "))
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%w: %s carries an empty value",
			ErrRunEnvNameNotAllowed, name)
	}
	return name + "=" + value, nil
}

// allowedRunEnvName reports whether a name is on the closed allowlist.
func allowedRunEnvName(name string) bool {
	for _, n := range runEnvAllowlist {
		if n == name {
			return true
		}
	}
	return false
}

// sessionID returns the session id a run's capture holds.
func (a *Adapter) sessionID(runID string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if rec, ok := a.runs[runID]; ok {
		return rec.Cap.SessionID()
	}
	return ""
}

// steerHandshakeFloor is the highest request id the ACP client handshake sends
// (initialize 0, session/new 1, session/load 2 — the constants above): the
// steer id space starts above it (SPEC-057 CDT-855-C1 AC2).
const steerHandshakeFloor = acpSessionLoadRequestID

// nextSeq reserves the next per-run steer request id (SPEC-057 CDT-855-C1
// AC2). It is recomputed against the run's replayed state on every allocation
// — above the handshake floor, the current attempt (the premise/continue
// frame id), every prior steer frame id and outcome request_id, and any
// in-flight id the run's capture was handed across a reattach — so the space
// survives a chiefd restart and a counter seeded in an earlier process.
func (a *Adapter) nextSeq(ctx context.Context, eng *journal.Engine, runID string) int {
	floor := steerHandshakeFloor
	if eng != nil {
		if st, err := eng.RunState(ctx, runID); err == nil && st != nil {
			starts := 0
			for _, e := range st.Effects {
				if e.Effect == agent.EffectStart {
					starts++
					continue
				}
				if e.Effect != agent.EffectSteer {
					continue
				}
				if len(e.Outcome) > 0 {
					var out struct {
						RequestID int `json:"request_id"`
					}
					if json.Unmarshal(e.Outcome, &out) == nil && out.RequestID > floor {
						floor = out.RequestID
					}
				}
				if len(e.Intent) > 0 {
					var intent struct {
						Message string `json:"message"`
					}
					if json.Unmarshal(e.Intent, &intent) == nil {
						if id := agent.FrameRequestID(intent.Message); id > floor {
							floor = id
						}
					}
				}
			}
			if starts > floor {
				floor = starts
			}
		}
	}
	a.mu.Lock()
	if rec, ok := a.runs[runID]; ok && rec.Cap != nil {
		if id := rec.Cap.InflightRequestID(); id > floor {
			floor = id
		}
	}
	a.mu.Unlock()
	a.seqMu.Lock()
	defer a.seqMu.Unlock()
	if a.seqs == nil {
		a.seqs = map[string]int{}
	}
	if cur := a.seqs[runID]; cur > floor {
		floor = cur
	}
	a.seqs[runID] = floor + 1
	return a.seqs[runID]
}

// seedSeq raises one run's request-id counter to the id the run's shim reported
// as in flight (SPEC-044 CDT-829 AC2, SPEC-057 CDT-855-C1 AC2). A restarted
// chiefd continues the id space of the client that ran before it, so a
// correction after the reattach never reuses an id the host still owes an
// answer for.
func (a *Adapter) seedSeq(runID string, id int) {
	if id <= 0 {
		return
	}
	a.seqMu.Lock()
	defer a.seqMu.Unlock()
	if a.seqs == nil {
		a.seqs = map[string]int{}
	}
	if id > a.seqs[runID] {
		a.seqs[runID] = id
	}
}

// withCapture runs one reading over the capture a run's start recorded. A run
// the adapter never started carries none.
func (a *Adapter) withCapture(runID string, fn func(*Capture)) {
	a.mu.Lock()
	rec, ok := a.runs[runID]
	a.mu.Unlock()
	if ok && rec.Cap != nil {
		fn(rec.Cap)
	}
}

// CorrectionCompletedTurnIdle reports the live capture's completed-turn
// reading for the existing direct correction-resume door.
func (a *Adapter) CorrectionCompletedTurnIdle(runID string) bool {
	completed, named := false, false
	a.withCapture(runID, func(cap *Capture) {
		completed, named = cap.CompletedTurnIdle()
	})
	return named && completed
}

// refusalOf builds the AC6 refusal of an unsupported shape inside an
// otherwise supported cell.
func refusalOf(h Host, c Capability, why string) error {
	cell, err := cell(h, c)
	if err != nil {
		return err
	}
	return Refusal{Cell: Cell{
		Host: h, Capability: c, Verdict: cell.Verdict, Citation: why,
	}}
}
