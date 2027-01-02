package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/lifecycle"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/sessiontree"
)

// Owner is the owner-name prefix of the agent's lease identity. The full
// name carries the supervising agent's PID — "node-agent-4321" — the shape
// control-plane/reconcile reads the pid out of
// (control-plane/reconcile/reality.go § The lease record). The PID in the
// name is what makes a restarted agent a different owner: the takeover
// raises the fencing token, and a zombie of the dead agent writes nothing.
const Owner = "node-agent"

// owner is the lease identity of this agent process.
func (a *Agent) owner() string {
	return fmt.Sprintf("%s-%d", Owner, os.Getpid())
}

// Effect names of the agent's journal-first verbs. Each intent row lands
// before the verb acts; each outcome row closes it after.
const (
	EffectStart  = "agent.start"
	EffectStop   = "agent.stop"
	EffectSteer  = "agent.steer"
	EffectStatus = "agent.status"
	// EffectKill is the takeover's orphan kill: a live runner recorded by a
	// dead supervisor, stopped before the re-spawn (the adoption policy).
	EffectKill = "agent.kill"
	// EffectSession is the capture-time record of the host session id
	// (SPEC-044 CDT-661 AC1): the id the runner's session capture holds,
	// journaled once per attempt as an intent row and its outcome row, both
	// carrying the id. The row IS the record — no external reality re-proves
	// it — so control-plane/reconcile closes a pending one from its own
	// payload, and the chief's takeover reads the id from either row.
	EffectSession = "agent.session"
	// EffectPremise is the work premise's delivery as the session's first
	// turn (SPEC-044 CDT-665): the intent row carries the premise text and
	// the attempt, the outcome row says whether the frame reached the
	// child's stdin. Keyed "agent:premise:<run>#<attempt>". A closed pair
	// means the session got its first turn, so a takeover re-adoption sends
	// no second one; a pending intent is the crash window the re-adoption
	// performs.
	EffectPremise = "agent.premise"
	// EffectHandshake is the client half of a transport the client opens
	// (SPEC-044 CDT-679 AC1): the frames the agent wrote on the child's
	// stdin, journaled intent-then-outcome per attempt, keyed
	// "agent:handshake:<run>#<attempt>". The rows record a delivery of frames
	// whose encoding the host's spec owns — the agent writes frames, it never
	// builds one.
	EffectHandshake = "agent.handshake"
	// EffectSuspend is the operator's park of a running run (SPEC-054 AC1):
	// the intent row is the request the supervision loop delivers to the
	// runner at its next step boundary — the same boundary a correction
	// rides — and its outcome closes with the unload. Keyed
	// "agent:suspend:<run>#<n>", one pair per park. The row that parks the
	// run is run_suspended, journaled in the same transaction as the slot
	// release that frees the run (SPEC-044 CDT-838 AC1's shape).
	EffectSuspend = "agent.suspend"
	// EffectContinue is the resume's continue prompt (SPEC-054 AC8): the one
	// turn the parent gets after a `session/load` resume off an unload, naming
	// every subagent and background shell the restart ended — the S41 idle
	// shape (a loaded session with no turn for hours) is what it closes. Keyed
	// "agent:continue:<run>#<attempt>", one pair per spawn: the pair a spawn
	// opened is the pair its own supervision closes, and a closed pair means the
	// parent already has its turn.
	EffectContinue = "agent.continue"
)

// agentRunsRelPath is where the agent records its live processes, under the
// run-state tree .gitignore already ignores (.claude/runs/).
const agentRunsRelPath = ".claude/runs/agent"

// DefaultGrace is the stop grace: SIGTERM first, SIGKILL after this long.
const DefaultGrace = 10 * time.Second

// DefaultPremiseSessionWait bounds the premise delivery's poll for the
// captured session id (SPEC-044 CDT-665 AC1): the id arrives in the host's
// session/new response (probe P-GK-ACP-1), so the first turn rides the tick
// that captures it. Past the bound the frame is unrenderable and the row
// pair closes undelivered — the run is never halted for it.
const DefaultPremiseSessionWait = 30 * time.Second

// DefaultPremiseTurnBeginWait bounds the premise delivery's turn-witness window
// (SPEC-044 ### CDT-884 AC1/AC9, SPEC-065 ### CDT-909): the whole of it, one bound
// on one clock — the hold on the first prompt while the host's MCP init runs
// (arm (a), AC2) and the wait for the host's turn-begin witness past the write
// (AC1/AC4) both count from the tick the frame became renderable, so a host that
// names MCP init and never emits it costs the run one bound. Probe P-GK-PREMISE
// pinned the turn beginning 2–3 s after the write on a bare session; on the shipped
// launch (the 156-tool Linear MCP plus the orchestrate skill text) the same host
// needs 7–10 s, and the 2026-12-23 routes halted healthy runs at the old 10 s
// bound with a turn that had already begun. Past the bound the premise closes
// `delivered: false` with a named cause and the run gets its halt, instead of
// reading `running` on a session that never took its premise for the 45–50 minutes
// the stall watcher needs. chiefd sets the bound from the project config's
// `premise_turn_begin_wait_s` (config.go); the agent's own
// Agent.PremiseTurnBeginWait is the test seam.
const DefaultPremiseTurnBeginWait = 120 * time.Second

// DefaultSteerAnswerWait bounds how long a written steer frame waits for the
// host's answer before its pair closes failed with a cause naming this bound
// (SPEC-057 CDT-855-C1 AC5). The clock starts at the frame-write stamp.
const DefaultSteerAnswerWait = 5 * time.Minute

// DefaultSteerQueueWait bounds how long a queued correction this supervision
// has not written waits for a delivery boundary before its pair closes failed
// with a cause naming this bound (SPEC-058 CDT-874-C4 AC3). The clock starts
// at the intent row's queue stamp; a written frame stays governed by
// DefaultSteerAnswerWait.
const DefaultSteerQueueWait = 5 * time.Minute

// killConfirmWait is how long an orphan stop polls after SIGKILL before it
// declares the process un-killable (only a D-state process survives it).
const killConfirmWait = 5 * time.Second

// pollInterval is how often the supervisor reads the steer control file and
// the journal.
const pollInterval = 100 * time.Millisecond

// heartbeatFloor is the smallest heartbeat interval: half the stall limit,
// but never faster than this (a one-second test stall limit is the C2 kill
// test's own number).
const heartbeatFloor = 250 * time.Millisecond

// progressRowBound and heartbeatRowBound are the coalescing ceilings of the two
// liveness row kinds (SPEC-062 AC3): at most one `run_progress` row and one
// `heartbeat` row per run per minute, whichever bound is shorter deciding
// beneath them. The lease beat keeps its own cadence.
const (
	progressRowBound  = 60 * time.Second
	heartbeatRowBound = 60 * time.Second
)

// runIDRE is the safe run-id shape. It names files under
// .claude/runs/agent/, so a path separator or a .. segment never reaches one.
var runIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// releaseEpisodeIDRE is the post-release watch episode's run-id shape
// (CDT-920 AC6): `postrelease:` and the tag version. An episode carries repair
// rows on that run id and never spawns a container, so the colon the container
// name regex refuses is safe in the run-id check.
var releaseEpisodeIDRE = regexp.MustCompile(`^postrelease:[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Agent is one node agent over one journal. It reuses control-plane/run and
// control-plane/journal; it forks neither.
type Agent struct {
	// Runner is the selected runner. Start refuses a run when no runner is
	// selected (fail-closed). It is the node's selection, shared by every run
	// this process supervises: a supervised run carries its own runner through
	// runRunners instead, so a start never overwrites a live run's capture
	// (SPEC-044 CDT-805 AC3).
	Runner Runner

	// Now is the clock, injected so a test can move time instead of sleeping.
	Now func() time.Time

	// PollTick is the supervision loop's poll seam, injected so a test can
	// count the poll evaluations a close consumed (SPEC-044 CDT-826 AC3's
	// one-poll-tick bound). It fires at the end of every poll tick's
	// evaluation, including the tick that closes the run. nil runs unchanged.
	PollTick func()

	// PremiseSessionWait overrides DefaultPremiseSessionWait for the
	// premise delivery's bounded poll for the captured session id, and also
	// overrides Grok's DefaultGrokSessionWait on the fresh-start path. An
	// explicit value takes precedence over the Model-map wait override. Zero is
	// the default.
	PremiseSessionWait time.Duration

	// PremiseTurnBeginWait overrides DefaultPremiseTurnBeginWait for the
	// premise's MCP-init hold and its turn-begin witness wait (SPEC-044
	// ### CDT-884 AC9). Zero is the default.
	PremiseTurnBeginWait time.Duration

	// SteerAnswerWait overrides DefaultSteerAnswerWait for a written steer
	// frame's host answer (SPEC-057 CDT-855-C1 AC5). Zero is the default.
	SteerAnswerWait time.Duration

	// SteerQueueWait overrides DefaultSteerQueueWait for a queued correction
	// this supervision has not written (SPEC-058 CDT-874-C4 AC3). Zero is the
	// default.
	SteerQueueWait time.Duration

	// Tripwire releases a stopped session's in-flight subagent rows on the
	// host's spawn-tripwire ledger (SPEC-044 CDT-721). nil means no release:
	// a host with no hook runs unchanged.
	Tripwire TripwireReleaser

	// Diagnostics is the agent's note channel — the `agent: …` lines that
	// surface a refused record-store write a run must not die for
	// (SPEC-044 CDT-824 AC3). nil is os.Stderr.
	Diagnostics io.Writer

	// NewQueue builds the admission queue over the run journal (SPEC-044
	// CDT-721-C4). nil selects queue.New — production self-wires. Tests
	// inject a stub Admitter, or leave the real queue pointed at the
	// fixture root the journal's EnvMROOT names.
	NewQueue func(*journal.Engine) Admitter

	// steerMu serializes the steer verb: two concurrent steers must not
	// derive the same sequence number n.
	steerMu sync.Mutex

	// runMu guards runRunners, the per-run runner registry (SPEC-044 CDT-805
	// AC3): every supervised run carries the runner its start named, so the
	// run's captures — session id, output time, session-text tail — are
	// reachable for that run alone. Parallel runs are supervised concurrently
	// by one Agent, so the map is guarded, and a registration is removed when
	// its supervision returns.
	runMu      sync.Mutex
	runRunners map[string]registeredRunner
	// runEpoch counts registrations, so only the newest one removes an entry.
	runEpoch int64

	// steerLiveMu guards steerLive, the per-run steer delivery memory of the
	// live supervision loop (SPEC-057 CDT-855-C1 AC5/AC6): the completion
	// guard and the bounded-wait close read the frames this supervision
	// wrote from it.
	steerLiveMu sync.Mutex
	steerLive   map[string]*steerDelivery

	// ReloadSessionWait overrides the computed reload bound for a test
	// (SPEC-044 ### CDT-889 AC1). Zero sizes the bound from the session.
	ReloadSessionWait time.Duration

	// SessionRoots points the session-size read at a fixture home (SPEC-044
	// ### CDT-889 AC1). Zero is the process home and cwd.
	SessionRoots sessiontree.Roots

	// readFile is the transcript-read seam used by the correction hot loop.
	readFile func(string) ([]byte, error)
	// correctionHeldMu guards the per-correction transcript read cache.
	correctionHeldMu sync.Mutex
	correctionHeld   map[correctionHeldCacheKey]correctionHeldCacheEntry

	// reloadMu guards reloadWaits, the per-run reload bounds of the live
	// supervision loops (SPEC-044 ### CDT-889 AC1): a `session/load` reload
	// carries the bound of the session it reloads, and the handshake halt and
	// the prompt render poll read it off the run.
	reloadMu    sync.Mutex
	reloadWaits map[string]time.Duration
	// sessionWaits holds the fresh session/new bound registered for each live
	// supervision; reloadWaits above remains the session/load-only bound.
	sessionWaits map[string]time.Duration

	// sessionNoteMu guards the one best-effort Model-map wait diagnostic.
	sessionNoteMu sync.Mutex
	sessionNote   string

	// askAnswerMu guards askAnswered, the per-run mark of the ask request id
	// whose answer this agent has accepted (SPEC-059 ### CDT-883 AC2). The steer
	// verb sets it whenever it resolves an open ask — before the resume row and
	// before the intent row — so it covers the whole window from the verb to the
	// frame write, and the supervision loop's ask park reads it on every tick:
	// the frame leaves at a later tick's boundary, so a question whose answer
	// this agent already took is not a question to park on again. The mark keys
	// on the request id, so the next question of the same session parks on its
	// own, and the journal's `agent.steer` intent row binds the same request id
	// (`ask_request_id`), which carries the reading to a takeover whose loop
	// owns no mark.
	askAnswerMu sync.Mutex
	askAnswered map[string]int

	// steerResumeHook, when set, runs at the steer verb between the resume row
	// and the intent row — the test seam for the supervision tick that lands in
	// the verb's own window (SPEC-059 ### CDT-883 AC2). Production leaves it nil.
	steerResumeHook func(runID string)
}

// noteAskAnswered marks one run's ask request id as answered, from the steer
// verb, before the resume row lands (SPEC-059 ### CDT-883 AC2).
func (a *Agent) noteAskAnswered(runID string, requestID int) {
	a.askAnswerMu.Lock()
	defer a.askAnswerMu.Unlock()
	if a.askAnswered == nil {
		a.askAnswered = map[string]int{}
	}
	a.askAnswered[runID] = requestID
}

// askAnswerQueued reports the supervision's reading: the mark the steer verb set
// for this run's request id, a pending steer intent row bound to that id, or
// both. Either half says the operator answered this question (SPEC-059
// ### CDT-883 AC2): the verb's mark covers the ticks between the verb and the
// frame write, and the journal's bound rows cover a takeover, whose new
// supervision carries no mark of its own. The journal half is bound to this ask
// and scans the whole pending set — the steer verb writes `ask_request_id` into
// the intent payload when it answers an open ask, so an unrelated queued
// correction never suppresses the park on a live question, and never hides the
// answer that stands behind it.
func (a *Agent) askAnswerQueued(runID string, requestID int, st *journal.State) bool {
	a.askAnswerMu.Lock()
	// The presence of the key is the mark: a Grok ask id starts at 0, so a
	// missing entry must not read as the zero id.
	marked, ok := a.askAnswered[runID]
	a.askAnswerMu.Unlock()
	if ok && marked == requestID {
		return true
	}
	// Every pending row is scanned, not the oldest alone: the delivery leg
	// writes several queued rulings at one boundary, so an older unbound row
	// can stand beside the answer's bound row, and the takeover owns no mark.
	for _, e := range st.Effects {
		if e.Effect != EffectSteer || !e.Pending() {
			continue
		}
		// The pointer distinguishes a bound row from a plain correction: the
		// request id 0 is a live ask id, not a missing marker.
		var bound struct {
			AskRequestID *int `json:"ask_request_id"`
		}
		if json.Unmarshal(e.Intent, &bound) == nil &&
			bound.AskRequestID != nil && *bound.AskRequestID == requestID {
			return true
		}
	}
	return false
}

// clearAskAnswered drops the mark — when the ask's pair closes and when the
// supervision ends — so the next question of this run parks on its own answer
// state.
func (a *Agent) clearAskAnswered(runID string) {
	a.askAnswerMu.Lock()
	defer a.askAnswerMu.Unlock()
	delete(a.askAnswered, runID)
}

type correctionHeldCacheKey struct {
	runID string
	tag   string
	text  string
}

type correctionHeldCacheEntry struct {
	path  string
	info  os.FileInfo
	stamp string
	held  bool
}

// registeredRunner is one entry of the per-run runner registry: the runner that
// start named, and the registration that owns it. A re-start of the same run id
// (the takeover's re-spawn) replaces the entry; the older supervision's exit
// then leaves the new one standing.
type registeredRunner struct {
	runner Runner
	host   string
	epoch  int64
	// legStop is where the shipped close leg stopped for this run on the tick
	// that last asked, and legStopChanges counts how many times it changed
	// (SPEC-044 CDT-823 AC3).
	legStop        string
	legStopChanges int
	// progressNote is the refusal this run's last progress write met, "" when it
	// landed. It keys the diagnostic so a persistently refused write is noted
	// once, never once per poll tick (SPEC-044 CDT-824 AC3).
	progressNote string
}

// New returns an agent. It resolves the runner selection first: a node with
// no selection returns a nil runner, and Start refuses every run until the
// node names one.
//
// It also resolves the premise's turn-witness window from the project config
// beside node.json (SPEC-065 ### CDT-909 AC1). A value it cannot use is the
// shipped default plus one diagnostic line naming the key — never a refused
// start.
func New() (*Agent, error) {
	cfg, err := Load(nil, nil)
	if err != nil {
		return nil, err
	}
	// One construction path: the Agent is built once and the selected runner
	// lands on it, so the project-config reading is applied in one place.
	a := &Agent{PremiseTurnBeginWait: cfg.PremiseTurnBeginWait}
	if cfg.Selected() {
		switch cfg.Runner {
		case RunnerNative:
			// The native runner rides the per-run shim wherever the host can scope a
			// process, so a chiefd restart leaves the run's host process alive
			// (SPEC-044 CDT-829 AC1); $DEVTEAM_CHIEF_SHIM=off and a host with no
			// scope answer the plain child spawn.
			a.Runner = NewShimRunner(Native{})
		case RunnerContainer:
			a.Runner = Container{}
		default:
			return nil, fmt.Errorf("%w: %q is not one of %s", ErrNoRunnerSelected,
				cfg.Runner, strings.Join(RunnerTypeList(), ", "))
		}
		a.Tripwire = newBashTripwire()
	}
	a.noteConfigReading(cfg)
	a.noteSessionWaitConfig()
	return a, nil
}

// noteConfigReading prints the one diagnostic a project-config reading that
// resolved to the shipped default owes the operator (SPEC-065 ### CDT-909 AC1),
// on the agent's note channel. A clean reading prints nothing.
func (a *Agent) noteConfigReading(cfg Config) {
	if cfg.PremiseTurnBeginWaitNote == "" {
		return
	}
	out := a.Diagnostics
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintln(out, cfg.PremiseTurnBeginWaitNote)
}

// StartRequest is one start verb: the run to drive and the host CLI to spawn
// in its slot.
type StartRequest struct {
	RunID    string
	Ticket   string
	Workflow string
	Model    string
	// Command and Args name the host CLI. Command overrides the node config;
	// with neither, start refuses.
	Command string
	Args    []string
	// Env carries extra environment entries for the runner process, on top
	// of the agent's own environment the child inherits. The host adapter
	// is the only writer of these entries (the CDT-648 B7 proven-name rule:
	// only a proven credential name reaches a run); the agent itself injects
	// nothing.
	Env []string
	// Premise is the run's work premise — the ticket record's text — which
	// the supervision loop delivers as the session's first turn
	// (SPEC-044 CDT-665). Like Command and Args it travels with the spawn:
	// the agent holds no ticket store. Empty lets a fresh start use the durable
	// claim premise; resume and adoption requests suppress that fallback.
	Premise string
	// PremiseFrame renders Premise into the host's first-turn wire frame.
	// The host adapter resolves it from the host's spec (the agent never
	// parses or builds host frames); nil means this start names no
	// first-turn route, and the loop journals nothing.
	PremiseFrame PremiseFrame
	// Continue is the resume's continue prompt (SPEC-054 AC8): the one turn the
	// parent gets after a `session/load` resume off an unload, naming every
	// subagent and background shell the restart ended and telling it to carry
	// on. Empty means this spawn has no prompt to send — every plain start, and
	// any resume whose route opens no loaded session.
	Continue string
	// ContinueFrame renders Continue into the host's prompt frame. It is the
	// renderer of one prompt frame, the shape the premise row already rides;
	// the agent assembles no host frame of its own. nil with a non-empty
	// Continue is a start that names a prompt it cannot render: the pair closes
	// undelivered and the run rides on.
	ContinueFrame PremiseFrame
	// Handshake renders the client frames the host's transport needs before it
	// answers anything (SPEC-044 CDT-679 AC1). The host adapter resolves it
	// from the host's spec, so a takeover re-spawn — a fresh start whose child
	// is a new agent on a client-driven transport — carries it as well. nil
	// means this host opens its session on its own transport: Claude Code and
	// omp name no handshake and their starts are unchanged.
	Handshake HandshakeFrames
	// LaunchFrames are written once at spawn to open or name the session. They
	// carry no handshake journal or halt contract.
	LaunchFrames func() []string
	// HostVersionUnverified is the launch probe observation for an unverified
	// host. Empty means the probed range verified the host or no probe applies.
	HostVersionUnverified string
	// OperatorResume is the operator-resume switch (SPEC-045 M5): this spawn
	// is the chief's operator resume of a halted run, so the supervision gate
	// accepts the run's CURRENT halt reason and not only the watchdog's
	// stalled finding. The resume itself stays the one machine call
	// (run.Machine.Resume) and the closed run_resumed kind.
	OperatorResume bool
	// CorrectionResume marks an operator correction's halted-run resume. It
	// spends no automatic-resume retry budget.
	CorrectionResume bool
	// ResumeSuppressesPremiseFallback suppresses the durable claim fallback and
	// missing-premise halt for a resume that owns the first turn. An explicit
	// premise still delivers.
	ResumeSuppressesPremiseFallback bool
	// WallclockCapS and IterationCapS are the operator's per-run budget caps
	// (SPEC-046 M7), journaled on this start's run_started row so a retry and
	// a takeover re-spawn read them back from the journal. They are not
	// credentials and the agent writes nothing from them into the runner's
	// environment — the host adapter's run-scoped channel owns that
	// (SPEC-046 M5). Zero means unset. A resume carries neither: the resumed
	// session is re-used by id and the caps of its own start row stand.
	WallclockCapS int64
	IterationCapS int64
	// Host names the host CLI this start spawns (SPEC-044 CDT-721-C4): the
	// key of the queue's per-host run limit. The host adapter fills it on
	// every start and resume; a start that names no host (the standalone
	// node-agent verb) runs ungated — the queue's Request refuses an empty
	// host, and an unnamed host has no per-host cap to bind.
	Host string
	// SessionRoute names the session frame this spawn's handshake sends —
	// "session/new" on a start, "session/load" on a reload (SPEC-044
	// ### CDT-889 AC1). The host adapter fills it from the route it built;
	// the agent reads it to decide which captured-session-id bound the run
	// rides. Empty is a start route.
	SessionRoute string
	// ResumeSessionID is the journaled host session this spawn reloads
	// (SPEC-044 ### CDT-889 AC1): the session whose on-disk tree sizes the
	// reload bound. Empty on a start, which opens a new session.
	ResumeSessionID string
}

// PremiseFrame renders the work premise into one host wire frame — the
// per-host first-turn shape the host adapter's spec owns (SPEC-044 CDT-665
// AC1). It answers ok=false when the frame cannot be rendered yet: the ACP
// transport names the session in the frame, and the id arrives in the host's
// session/new response, so a Grok premise waits for the capture. seq is the
// frame's request id (the attempt number): the transport echoes it back and
// nothing on this side correlates on it.
type PremiseFrame func(sessionID, premise string, seq int) (frame string, ok bool)

// HandshakeFrames renders the client frames of one host transport — the closed
// list its host adapter's spec owns (SPEC-044 CDT-679 AC1). cwd is the working
// directory the child inherits at spawn, which the frame names. The agent
// writes the frames in order on the child's stdin; it never assembles a host
// wire frame itself, the same seam the premise frame rides.
type HandshakeFrames func(cwd string) []string

// handshake is one spawn's client-handshake contract as the supervision loop
// holds it: the frames to write, the working directory the child inherited, and
// the stamp the bounded wait for the captured session id runs from.
type handshake struct {
	frames HandshakeFrames
	launch func() []string
	dir    string

	// route names the session frame these frames send (SPEC-044 ### CDT-889
	// AC1): "session/load" on a reload, "" on a start.
	route string

	// since stamps the write; the bounded session-id wait (AC3) runs from it.
	since time.Time
}

// active reports whether this spawn has a client handshake to complete. A
// false answer leaves the supervision exactly as CDT-665 left it.
func (h *handshake) active() bool { return h != nil && h.frames != nil }

// loadsSession reports whether this handshake reloads a journaled session over
// `session/load` (SPEC-044 ### CDT-889 AC1) — the route that rides the reload
// bound.
func (h *handshake) loadsSession() bool {
	return h != nil && h.route == sessionLoadFrameName
}

// premiseDelivery is one attempt's first-turn contract as the supervision
// loop holds it: what to deliver, how to render it, and the loop's own
// bookkeeping for the bounded session-id poll.
type premiseDelivery struct {
	text  string
	frame PremiseFrame
	// resumeSuppressesPremiseFallback suppresses the claim fallback and missing-
	// premise halt; explicit premise text still delivers.
	resumeSuppressesPremiseFallback bool

	// since stamps the first delivery attempt; done settles the effect for
	// the rest of this supervision.
	since time.Time
	done  bool
	// wroteAt stamps the premise frame this supervision wrote to the child's
	// stdin (SPEC-044 ### CDT-884 AC4). A non-zero value is the write leg done:
	// the pair now waits on the host's turn-begin witness and this supervision
	// writes no second prompt.
	wroteAt time.Time
	// witnessClock starts the one turn-witness window this premise is measured on
	// (SPEC-044 ### CDT-884 AC2/AC4/AC9): the tick the frame became renderable.
	// The MCP-init hold and the witness wait share it, so the pair never waits
	// the bound twice. The zero time is "the window never opened".
	witnessClock time.Time
	// undelivered names the bounded-wait cause once the pair has closed with
	// the premise never reaching the child (SPEC-044 CDT-671 AC1). The empty
	// string means nothing to halt for: a delivered turn, a frame with no
	// renderer, and a write failure are all records, not this halt.
	undelivered string
	// noTurn arms the premise pair the turn-begin bound passed on, with what the
	// halt leg needs to close it after one last witness read (SPEC-065
	// ### CDT-909 AC5). nil is nothing armed: a pair closed on the witness, a
	// frame that never reached the child, and a session-id-poll cause all have no
	// begun turn to honour.
	noTurn *premiseNoTurn
}

// premiseNoTurn is one premise pair's armed no-turn close: the prompt delivery
// that carries the pair (its effect, its witness reading, and the bound the cause
// names), the intent row to close, the attempt and session the close carries, and
// the bounded cause. The journal closes one pair with one outcome, so the close
// belongs to the halt leg, which reads the witness once more before it stops the
// child (SPEC-065 ### CDT-909 AC5).
type premiseNoTurn struct {
	p         *promptDelivery
	seq       int64
	attempt   int
	sessionID string
	cause     string
}

// steerDelivery is one supervision's memory of the corrections it has written
// into the child (SPEC-044 CDT-828 AC1/AC2).
//
// written maps one steer intent row's seq to the frame written for it and the
// request id that frame carried. A frame that names no id carries no answer to
// watch — steerWrite's hasID flag is that reading, never the id's value.
//
// The map keeps the 100 ms poll from writing one queued correction twice. A
// chiefd restart drops it and the takeover re-performs the open pair the way it
// re-performs an open premise pair: at-least-once, never dropped.
type steerDelivery struct {
	written map[int64]steerWrite
}

// steerWrite is one frame this supervision wrote: the request id it carried
// and the frame-write stamp the bounded answer wait runs from
// (SPEC-057 CDT-855-C1 AC5).
//
// hasID is the sentinel that keeps id 0 a real id (SPEC-044 CDT-854 review 2,
// SPEC-059 ### CDT-883 AC2): the Grok host asks its `ask_user_question` with id 0
// (probe P-GK-ASK-2), and the frame that answers it has that id's witness to
// watch. hasID false is the frame that names no id at all — a plain-text
// correction, an RPC line — the only frame with no answer channel.
type steerWrite struct {
	requestID int
	hasID     bool
	at        time.Time
	frame     string
}

// noteSteerWrite records the frame this supervision wrote for one intent row.
func (d *steerDelivery) noteSteerWrite(seq int64, requestID int, hasID bool, at time.Time) {
	d.noteSteerWriteFrame(seq, requestID, hasID, at, "")
}

func (d *steerDelivery) noteSteerWriteFrame(seq int64, requestID int, hasID bool, at time.Time, frame string) {
	if d.written == nil {
		d.written = map[int64]steerWrite{}
	}
	d.written[seq] = steerWrite{requestID: requestID, hasID: hasID, at: at, frame: frame}
}

// steerRequestShared reports another written correction waiting on the same
// request id. A resume prompt can carry several corrections on one frame; one
// row's close must not disarm the witness the others still need.
func steerRequestShared(d *steerDelivery, requestID int, seq int64) bool {
	if d == nil {
		return false
	}
	for otherSeq, w := range d.written {
		if otherSeq != seq && w.hasID && w.requestID == requestID {
			return true
		}
	}
	return false
}

// Admitter is the run-queue admission seam (SPEC-044 CDT-721-C4): the
// queue verbs one supervision drives. control-plane/queue.Queue satisfies
// it; the seam is the Agent.Tripwire shape — injected through
// Agent.NewQueue, nil-safe at every call.
type Admitter interface {
	// Preflight is the pre-claim config check: it refuses a request whose
	// caps configuration fails closed, before any journal row lands.
	Preflight(req queue.Request) error
	// Grant decides one runner's slot request under the live lease.
	Grant(ctx context.Context, owner string, token int64, req queue.Request) (bool, error)
	// Release gives one held runner's slot back under the live lease.
	Release(ctx context.Context, owner string, token int64, req queue.Request) error
	// Slots is the slot ledger read. The stop verb derives its release
	// request from the ledger's own row: Stop carries only a run id, and
	// the queue refuses a release that names no host.
	Slots(ctx context.Context) ([]queue.Slot, error)
}

// admission carries one supervision's slot contract (SPEC-044 CDT-721-C4):
// the queue, the request the gate and the ledger key on, and the fencing
// token the grant presents. A nil *admission means the start names no host
// and no slot binds it — every method below is nil-safe.
type admission struct {
	adm   Admitter
	req   queue.Request
	token int64
}

// admits reports whether this start carries the host the queue caps on.
func (req StartRequest) admits() bool { return req.Host != "" }

// releaser is the slot ledger seam the run machine folds its release through
// (SPEC-044 CDT-838 AC1): the halt, complete, and fail verbs close the held
// slot inside their own transaction. The real queue answers it; an admitter
// that carries no in-transaction release seam leaves the machine's slot writes
// off, and the takeover sweep (SPEC-044 CDT-838 AC2) is the backstop.
func (ad *admission) releaser() run.SlotReleaser {
	if ad == nil {
		return nil
	}
	r, _ := ad.adm.(run.SlotReleaser)
	return r
}

// queueRequest is the admission request for one start: one slot is one
// runner and one run has exactly one runner on its node, so the runner
// identity is the run id — stable across a takeover re-spawn, which is what
// the replay-grant path needs (SPEC-044 CDT-721-C4).
func (req StartRequest) queueRequest() queue.Request {
	return queue.Request{RunID: req.RunID, Runner: req.RunID, Model: req.Model, Host: req.Host}
}

// admitter resolves this agent's admission queue: the real queue over the
// run journal unless a test injects one.
func (a *Agent) admitter(eng *journal.Engine) Admitter {
	if a.NewQueue != nil {
		return a.NewQueue(eng)
	}
	return queue.New(eng)
}

// freeSlot gives the run's slot back, best-effort: a release failure never
// changes a halt, complete, or fail outcome (the C1 fail-open rule). It is the
// order CDT-721-C4 fixed — the release ahead of the state row it precedes — and
// it is no longer the guarantee: the machine's own fold closes the slot inside
// the state transaction (SPEC-044 CDT-838 AC1), and a release this call loses is
// swept by the takeover scan (SPEC-044 CDT-838 AC2). The stalled run's
// re-admission re-grants through the queue; it no longer re-derives a held grant.
func (a *Agent) freeSlot(ctx context.Context, ad *admission) {
	if ad == nil {
		return
	}
	_ = ad.adm.Release(ctx, a.owner(), ad.token, ad.req)
}

// Supervise drives one run to its end and journals every step of it
// (journal-first). It claims or takes over the lease, moves the run to
// running, journals the spawn intent, spawns the host CLI, records the PID,
// and then supervises: heartbeats inside the stall limit, steers delivered at
// step boundaries, a clean exit completed, a failing exit failed, and — on a
// steerable host that stays alive after its turn — the workflow's own end
// signals: the plugin's success banner completes the run, and the terminal
// decision-card halts the run by name and parks it there (CDT-690; SPEC-044
// CDT-731) — the session stays alive beside the halted state, the host slot
// stays held, and the supervision loop keeps ticking from the halted state
// until the operator's close lands.
//
// The returned error carries the terminal reason when the run ends failed, so
// a caller (and the systemd unit's Restart=on-failure) can react.
//
// A cancelled ctx is a quiet shutdown (SPEC-044 M8): this verb registers no
// process signal of its own, so the caller owns the reason. The child is
// stopped, the pidfile and the lease stay, and no halt row is written — the
// operator halt belongs to the stop verb alone.
//
// Supervise runs on the node's selected runner. A caller that drives one
// session capture per run — the host adapter — uses SuperviseWithRunner, which
// gives the run a runner of its own (SPEC-044 CDT-805 AC3).
func (a *Agent) Supervise(ctx context.Context, eng *journal.Engine, req StartRequest) error {
	return a.SuperviseWithRunner(ctx, eng, req, a.Runner)
}

// SuperviseWithRunner is the start verb with the runner of this run alone
// (SPEC-044 CDT-805 AC3). The caller names the runner the run is supervised
// with — the host adapter names the native runner over that run's session
// capture — and the Agent keeps it for the life of the supervision: every
// capture the loop reads (the session id, the output time, the session-text
// tail) is that runner's own, and nothing is written to the shared Agent.Runner.
// A second start therefore never re-points a run that is already supervised,
// which is the shape of the 2026-12-10 incident.
//
// A nil r is the node's unselected runner: the same fail-closed refusal
// Supervise makes before any row lands.
func (a *Agent) SuperviseWithRunner(ctx context.Context, eng *journal.Engine,
	req StartRequest, r Runner) error {
	if err := validRunID(req.RunID); err != nil {
		return err
	}
	epoch := a.registerRunnerHost(req.RunID, r, req.Host)
	defer a.releaseRunner(req.RunID, epoch)
	if r == nil {
		return fmt.Errorf("%w: set $%s or the runner key of the node config",
			ErrNoRunnerSelected, EnvRunner)
	}
	return a.superviseRun(ctx, eng, req)
}

// registerRunner records one run's runner and answers its registration epoch.
func (a *Agent) registerRunner(runID string, r Runner) int64 {
	return a.registerRunnerHost(runID, r, "")
}

func (a *Agent) registerRunnerHost(runID string, r Runner, host string) int64 {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.runRunners == nil {
		a.runRunners = map[string]registeredRunner{}
	}
	a.runEpoch++
	rec := registeredRunner{runner: r, host: host, epoch: a.runEpoch}
	a.runRunners[runID] = rec
	return a.runEpoch
}

func (a *Agent) runHost(runID string) string {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.runRunners[runID].host
}

// releaseRunner removes one registration, and nothing when a later start of the
// same run id replaced it.
func (a *Agent) releaseRunner(runID string, epoch int64) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if rec, ok := a.runRunners[runID]; ok && rec.epoch == epoch {
		delete(a.runRunners, runID)
	}
}

// runRunner is the runner of one run: the one its start named while that
// supervision lives, and the node's selection otherwise — a verb that runs
// outside a supervision (the stop verb, the status verb) and a start that
// carried the node's own runner both read the shared field.
func (a *Agent) runRunner(runID string) Runner {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if rec, ok := a.runRunners[runID]; ok {
		return rec.runner
	}
	return a.Runner
}

// superviseRun is the start verb on the run's registered runner.
func (a *Agent) superviseRun(ctx context.Context, eng *journal.Engine, req StartRequest) (retErr error) {
	if err := validRunID(req.RunID); err != nil {
		return err
	}
	if a.runRunner(req.RunID) == nil {
		return fmt.Errorf("%w: set $%s or the runner key of the node config",
			ErrNoRunnerSelected, EnvRunner)
	}
	command, args, err := a.resolveCommand(req)
	if err != nil {
		return err
	}
	m := run.New(eng, req.RunID)
	if a.Now != nil {
		m.Now = a.Now
	}
	// The pidfile check comes before any write: one supervisor per run.
	pidRec, pidErr := readPIDFile(req.RunID)
	if pidErr == nil {
		if err := a.refuseLiveSupervisor(ctx, m, req, pidRec); err != nil {
			return err
		}
	}
	if pidErr != nil {
		return pidErr
	}
	// A dead supervisor's recorded runner that is still alive is an orphan
	// (the adoption policy's kill): the takeover stops it before the
	// re-spawn, so the run never carries two live runners. A container run
	// is probed by container name: the container outlives the client process
	// the pidfile recorded, so the PID probe alone would miss it.
	orphanPID := 0
	orphanContainer := ""
	if pidRec.Container != "" {
		cs, ok := a.Runner.(containerStopper)
		if !ok {
			return fmt.Errorf("%w: run %s recorded container %q but this node does not select the container runner",
				ErrNoRunnerSelected, req.RunID, pidRec.Container)
		}
		live, err := cs.ContainerRunning(pidRec.Container)
		if err != nil {
			return err
		}
		if live {
			orphanContainer = pidRec.Container
		}
	} else if pidRec.RunnerPID > 0 && probePID(pidRec.RunnerPID) == processAlive {
		orphanPID = pidRec.RunnerPID
	}

	// A run parked in a halt the agent does not resume is refused before any
	// lease write: halted:stalled resumes on the takeover below, and so does
	// the operator's resume of the run's current halt reason (SPEC-045 M5).
	if st0, err := m.State(ctx); err != nil {
		return err
	} else if st0.Status == journal.StatusHalted && !resumesHalt(st0, req.OperatorResume) {
		return fmt.Errorf("%w: %s", ErrHaltState, st0.Name())
	} else if st0.IsSuspended() && !req.OperatorResume {
		// A parked run moves only on an operator resume (SPEC-054 D6): the
		// refusal lands before any lease write, so a stray start leaves the run
		// parked with its record untouched.
		return fmt.Errorf("%w: %s", ErrSuspendedState, st0.Name())
	}

	// The admission config is pre-flighted before any journal row (SPEC-044
	// CDT-721-C4, the SPEC-046 M3 refusal-order shape): a host_run_limit
	// the operator wrote wrong refuses the run here — a pure config read,
	// no journal write — and the start verb's caller sees the error.
	var adm Admitter
	if req.admits() {
		adm = a.admitter(eng)
		if err := adm.Preflight(req.queueRequest()); err != nil {
			return err
		}
	}

	var token int64
	claimed := false
	spawnEntered := false
	var supervisedProc Process
	// failSpawn is idempotent: spawn may already have closed the intent and
	// rollback, so this second close is a no-op rather than an intentional retry.
	defer func() {
		if retErr == nil || !claimed || errors.Is(retErr, context.Canceled) {
			return
		}
		if spawnEntered && supervisedProc != nil {
			_ = a.failSpawn(context.Background(), m, token, req.RunID, 0, 0, supervisedProc, retErr)
		} else {
			_ = a.failSpawn(context.Background(), m, token, req.RunID, 0, 0, nil, retErr)
		}
	}()
	token, err = a.claim(ctx, m, req)
	if err != nil {
		return err
	}
	claimed = true

	// The operator's resume of a parked run moves it back to running on the
	// no-budget edge (SPEC-054 AC2, D3): the same attempt, no retry budget, and
	// no claim row — Machine.Claim writes none for a run that is not new. It
	// rides ahead of the orphan kill and of admission for the same reason the
	// halt's resume leg does: the kill's rows and the queue's rows are
	// side-effect rows, legal from running only (SPEC-044 CDT-721-C4), and a
	// park leaves a stale pidfile behind when its unit restarted before the
	// boundary ran — the resume that kills that orphan is the resumed attempt,
	// not a row on the parked state. The admission below is the park's slot
	// request afresh: it waits in the open when the host is full (AC5).
	if st, err := m.State(ctx); err == nil && st.IsSuspended() && req.OperatorResume {
		if err := m.ResumeSuspended(ctx, a.owner(), token); err != nil {
			return err
		}
	}

	// A watchdog halt names an owner that stopped proving liveness. The
	// restarting agent is the liveness coming back, so it resumes and spends
	// the reason's retry budget; an operator resume spends one retry of the
	// run's current halt reason the same way (SPEC-045 M5). Every other halt
	// belongs elsewhere. The resume rides ahead of orphan cleanup and admission
	// because their rows are side effects, legal from running only (SPEC-044
	// CDT-721-C4).
	if st, err := m.State(ctx); err == nil && st.Status == journal.StatusHalted &&
		resumesHalt(st, req.OperatorResume) {
		if req.CorrectionResume {
			if err := m.ResumeCorrection(ctx, a.owner(), token); err != nil {
				return err
			}
		} else if err := m.Resume(ctx, a.owner(), token); err != nil {
			return err
		}
	}

	if orphanPID > 0 || orphanContainer != "" || pidRec.ShimSocket != "" {
		if err := a.killOrphan(ctx, m, token, req.RunID, orphanPID, orphanContainer,
			pidRec.ShimSocket); err != nil {
			return err
		}
	}

	// Admission: the run holds a host slot before it spawns (SPEC-044
	// CDT-721-C4). The claim row landed above, so a start verb's proof is
	// answered while the run waits; the run never spawns a process over
	// the host cap.
	var ad *admission
	if adm != nil {
		ad = &admission{adm: adm, req: req.queueRequest(), token: token}
		// The halt, complete, and fail verbs close the run's held slot in their own
		// transaction (SPEC-044 CDT-838 AC1).
		m.Slots = ad.releaser()
		proceed, err := a.admit(ctx, m, ad)
		if err != nil || !proceed {
			return err
		}
	}

	spawnEntered = true
	proc, dir, spawnSeq, err := a.spawn(ctx, m, token, req.RunID, command, args, req.Env, eng.Path())
	if err != nil {
		return err
	}
	supervisedProc = proc
	if err := a.journalHostVersionUnverified(ctx, m, token, req); err != nil {
		return err
	}
	// A `session/load` reload rides the AC1 reload bound, sized from the session
	// it reloads (SPEC-044 ### CDT-889 AC1). It is registered for the whole of
	// this supervision and cleared when it returns; a fresh start registers its
	// per-host session/new bound instead.
	a.setReloadWait(req.RunID, a.reloadBoundOf(req))
	defer a.setReloadWait(req.RunID, 0)
	a.setSessionWait(req.RunID, a.startSessionWait(req))
	defer a.setSessionWait(req.RunID, 0)
	return a.supervise(ctx, m, token, req.RunID, proc,
		&premiseDelivery{text: req.Premise, frame: req.PremiseFrame,
			resumeSuppressesPremiseFallback: req.ResumeSuppressesPremiseFallback ||
				((req.OperatorResume || req.Continue != "") && req.Premise == "")},
		&continueDelivery{text: req.Continue, frame: req.ContinueFrame},
		&handshake{frames: req.Handshake, launch: req.LaunchFrames, dir: dir, route: req.SessionRoute},
		ad, false, spawnSeq)
}

// admit holds the spawn until the queue grants the run's slot (SPEC-044
// CDT-721-C4). A refused grant IS the waiting state — the queue's pending
// slot.wait row, the C5 queue's waiting slot, not a run state (CDT-642).
// The retry rides the supervision poll cadence and heartbeats the lease on
// every tick, so the takeover scan never races a live waiter.
//
// proceed=true means the run holds its slot and the spawn follows.
// proceed=false with a nil error is the quiet end: a cancelled ctx is the
// M8 shutdown (the pending wait pair is the takeover's replay-grant to
// close), and a halt that lands while the run waits (the stop verb of a
// queued run) closes the slot and ends the supervision quietly — the verb
// that wrote the halt owns the close. A lost lease exits with the named
// cause.
func (a *Agent) admit(ctx context.Context, m *run.Machine, ad *admission) (bool, error) {
	if st, err := m.State(ctx); err == nil && st.IsSuspended() {
		a.freeSlot(ctx, ad)
		return false, nil
	}
	granted, err := ad.adm.Grant(ctx, a.owner(), ad.token, ad.req)
	if err == nil && granted {
		return true, nil
	}
	if err != nil {
		return a.admissionExit(ctx, ad, err)
	}
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	// The waiter's liveness rides the same coalescing as the supervision loop's
	// (SPEC-062 AC3): the lease beats on every tick, the `heartbeat` row lands on
	// the first tick and at its cadence, so a run that waits ten minutes for a
	// slot costs rows at the cadence and not one per tick.
	live := &liveRun{}
	defer ClearLiveStamps(m.RunID())
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-tick.C:
		}
		st, err := m.State(ctx)
		if err != nil {
			return false, fmt.Errorf("agent: admission state: %w", err)
		}
		if st.IsTerminal() {
			return false, nil
		}
		if st.Status == journal.StatusHalted || st.IsSuspended() {
			a.freeSlot(ctx, ad)
			return false, nil
		}
		if err := a.beatRun(ctx, m, ad.token, m.RunID(), live, heartbeatRowBound); err != nil {
			return false, fmt.Errorf("agent: admission heartbeat: %w", err)
		}
		granted, err := ad.adm.Grant(ctx, a.owner(), ad.token, ad.req)
		if err != nil {
			return a.admissionExit(ctx, ad, err)
		}
		if granted {
			return true, nil
		}
	}
}

// admissionExit names why a Grant refused to answer. A terminal run and a
// halt that moved under this supervisor end the supervision quietly (the
// verb that wrote them owns the close, and the slot the run never got to
// use is closed best-effort); a lost lease exits with the named cause, the
// way the heartbeat leg does.
func (a *Agent) admissionExit(ctx context.Context, ad *admission, err error) (bool, error) {
	switch {
	case errors.Is(err, journal.ErrStaleToken):
		return false, fmt.Errorf("agent: admission lease lost: %w", err)
	case errors.Is(err, journal.ErrTerminalState):
		return false, nil
	case errors.Is(err, journal.ErrTransition):
		a.freeSlot(ctx, ad)
		return false, nil
	}
	return false, fmt.Errorf("agent: admission grant: %w", err)
}

// resumesHalt is the supervision gate's one decision (SPEC-045 M5): a watchdog
// halt always resumes — the restarting agent is the liveness coming back — and
// any other named halt resumes only under the operator-resume switch. The
// retry budget is not read here: run.Machine.Resume and journal replay fence
// it, so a spent budget refuses the resume row and writes nothing.
func resumesHalt(st *journal.State, operator bool) bool {
	return st.Halt != nil && (st.Halt.Reason == run.ReasonStalled || operator)
}

// killOrphan stops the live runner a dead supervisor recorded, journaled
// intent-then-outcome under the fresh token, before the takeover re-spawns
// (the adoption policy). It runs after the claim, so the trail carries the
// new owner's token. A native orphan is named by pid; a container orphan by
// its container name; a shim orphan by the socket its shim serves — that one
// is stopped through the shim, so the runner, its transient scope, and the
// socket file all end together (SPEC-044 CDT-829 AC5).
func (a *Agent) killOrphan(ctx context.Context, m *run.Machine, token int64,
	runID string, pid int, container, socket string) error {
	var (
		stop   func() error
		target any
	)
	switch {
	case socket != "":
		live, err := shimRunnerLive(socket)
		if err != nil {
			return err
		}
		if !live {
			// The shim's runner died with it: nothing to stop.
			return nil
		}
		target = map[string]any{"shim": socket}
		stop = func() error { return stopViaShim(socket, DefaultGrace) }
	case container != "":
		cs, ok := a.Runner.(containerStopper)
		if !ok {
			return fmt.Errorf("%w: run %s recorded container %q but this node does not select the container runner",
				ErrNoRunnerSelected, runID, container)
		}
		target = map[string]any{"container": container}
		live, err := cs.ContainerRunning(container)
		if err != nil {
			return err
		}
		if !live {
			// The orphan died between the probe and the kill: nothing to stop.
			return nil
		}
		stop = func() error { return cs.StopContainer(container, DefaultGrace) }
	default:
		p, err := FindProcess(pid)
		switch {
		case err == nil:
		case errors.Is(err, ErrNotRunning):
			// The orphan died between the probe and the kill: nothing to stop.
			return nil
		default:
			return err
		}
		target = map[string]any{"pid": pid}
		stop = func() error { return p.Stop(DefaultGrace) }
	}
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("agent:kill:%s#%d", runID, countEffects(st, EffectKill)+1)
	seq, _, err := m.Intent(ctx, a.owner(), token, key, EffectKill, target)
	if err != nil {
		return err
	}
	stopErr := stop()
	outcome := map[string]any{"stopped": stopErr == nil}
	switch {
	case socket != "":
		outcome["shim"] = socket
	case container != "":
		outcome["container"] = container
	default:
		outcome["pid"] = pid
	}
	if _, oerr := m.Outcome(ctx, a.owner(), token, seq, EffectKill, outcome); oerr != nil {
		return oerr
	}
	return stopErr
}

// claim takes the lease for the run: a fresh claim, a self-claim after a
// crash between claim and start, or a takeover of an expired owner.
func (a *Agent) claim(ctx context.Context, m *run.Machine, req StartRequest) (int64, error) {
	token, err := m.ClaimWithPremise(ctx, a.owner(), req.Ticket, req.Workflow, req.Model, req.Premise)
	if err != nil {
		return 0, err
	}
	// claimed -> running. A takeover of a running run skips this: the run is
	// already running, and the takeover is journaled by Claim itself.
	if st, err := m.State(ctx); err == nil && st.Status == journal.StatusClaimed {
		if err := m.StartWithCaps(ctx, a.owner(), token, req.Model,
			req.WallclockCapS, req.IterationCapS); err != nil {
			return 0, err
		}
	}
	return token, nil
}

// spawn journals the spawn intent, spawns the host CLI, records the PID in
// the pidfile, and closes the intent with the outcome row.
//
// The attempt number is the count of prior spawn intents plus one. A pending
// spawn intent is the crash window of this very verb — an agent that died
// between its intent row and the spawn — and the recovery performs that
// pending effect instead of repeating it (the C2 kill-test rule: the
// recovery completes the work, it does not duplicate it).
//
// It also answers the working directory the child inherits, which is the
// directory a client-opened transport names in its session/new frame
// (SPEC-044 CDT-679 AC1) — the one read here, at the spawn, never a per-run
// setting the agent invents.
//
// journalPath is the open journal's own path: the shim-backed runner stamps it
// as the run's ownership record (SPEC-052 CDT-841 AC2).
func (a *Agent) spawn(ctx context.Context, m *run.Machine, token int64,
	runID, command string, args, extraEnv []string,
	journalPath string) (Process, string, int64, error) {
	unlockAttempt, err := lockRunAttemptExclusive(runID)
	if err != nil {
		return nil, "", 0, err
	}
	defer unlockAttempt()
	st, err := m.State(ctx)
	if err != nil {
		return nil, "", 0, err
	}
	// The spawn's journal position is the state before its own rows: a park
	// that lands after the spawn begins is after this seq, and a resume's
	// replayed park sits at or below it (SPEC-054 AC1).
	spawnSeq := st.LastSeq
	var (
		seq     int64
		attempt int
	)
	if e, found := pendingIntent(st, EffectStart); found {
		seq, attempt = e.Seq, countEffects(st, EffectStart)
	} else {
		attempt = countEffects(st, EffectStart) + 1
		key := fmt.Sprintf("agent:start:%s#%d", runID, attempt)
		intent := map[string]any{"command": command, "args": args, "attempt": attempt}
		var err error
		seq, _, err = m.Intent(ctx, a.owner(), token, key, EffectStart, intent)
		if err != nil {
			return nil, "", 0, err
		}
	}

	dir := inheritedDir()
	// The spawn rides the run's own runner (SPEC-044 CDT-805 AC3): this is where
	// the child's session output is wired, so the capture it drains is this
	// run's and no later start re-points it.
	runner := a.runRunner(runID)
	proc, err := runner.Start(Spec{Command: command, Args: args, Env: extraEnv,
		Name: containerName(runID), RunID: runID, JournalPath: journalPath})
	setRunSeq(proc, seq)
	if err != nil {
		return nil, "", 0, a.failSpawn(ctx, m, token, runID, seq, attempt, proc, err)
	}
	rec := pidRecord{RunnerPID: proc.PID(), SupervisorPID: os.Getpid(),
		StartedTS: time.Now().Unix(), RunSeq: seq}
	rec.RunnerType = runner.Name()
	if rec.RunnerType == RunnerContainer {
		rec.Container = containerName(runID)
	}
	// A shim-owned run records the socket its shim serves, so a later stop,
	// an orphan kill, and a restarted chiefd's scan all reach the runner
	// through the shim (SPEC-044 CDT-829 AC5).
	if socketed, ok := proc.(shimSocketed); ok {
		rec.ShimSocket = socketed.ShimSocket()
	}
	if err := writePIDRecordSerialized(runID, rec); err != nil {
		return nil, "", 0, a.failSpawn(ctx, m, token, runID, seq, attempt, proc, err)
	}
	outcome := map[string]any{"pid": proc.PID(), "attempt": attempt}
	if _, err := m.Outcome(ctx, a.owner(), token, seq, EffectStart, outcome); err != nil {
		return nil, "", 0, a.failSpawn(ctx, m, token, runID, seq, attempt, proc, err)
	}
	// Progress is liveness: a stint journals the attempt that just began.
	if err := m.Stint(ctx, a.owner(), token, fmt.Sprintf("attempt %d", attempt)); err != nil {
		return nil, "", 0, a.failSpawn(ctx, m, token, runID, seq, attempt, proc, err)
	}
	return proc, dir, spawnSeq, nil
}

// failSpawn closes the start pair and folds a failed spawn off running. The
// outcome write and the halt are best-effort under a lost lease; the original
// cause remains the error returned to the caller.
func (a *Agent) failSpawn(ctx context.Context, m *run.Machine, token int64,
	runID string, seq int64, attempt int, proc Process, cause error) error {
	if proc != nil {
		_ = proc.Stop(0)
		a.removeRunFilesOwned(runID, proc)
	}
	st, stateErr := m.State(context.Background())
	var outcomeErr error
	if stateErr == nil {
		for _, e := range st.Effects {
			if e.Effect == EffectStart && (seq == 0 || e.Seq == seq) && e.Pending() {
				_, outcomeErr = m.Outcome(context.Background(), a.owner(), token, e.Seq, EffectStart,
					map[string]any{"pid": 0, "attempt": attempt, "error": cause.Error()})
				break
			}
		}
	}
	var rollbackErr error
	if stateErr == nil && (st.Status == journal.StatusRunning || st.Status == journal.StatusClaimed) {
		rollbackErr = m.Halt(context.Background(), a.owner(), token, run.ReasonStalled,
			"agent start failed: "+cause.Error())
		if rollbackErr != nil {
			rollbackErr = m.Fail(context.Background(), a.owner(), token, "agent-start-failed")
		}
	}
	if stateErr != nil {
		return errors.Join(cause, stateErr)
	}
	return errors.Join(cause, outcomeErr, rollbackErr)
}

// inheritedDir is the working directory a runner child inherits from this
// agent process: the native runner passes no Spec.Dir and the container
// runner mounts this same path at itself, so the child runs here. An
// unreadable cwd answers "" — the frames still carry the transport, and the
// host falls back to its own directory.
func inheritedDir() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}

// supervise is the supervision loop: the client handshake that opens the
// session, the work premise delivered as that session's first turn,
// heartbeats, steers, and the terminal exit. It returns when the run ends, the
// lease is lost, the handshake is proven dead (SPEC-044 CDT-679 AC3), the
// operator's park moves the run to suspended (SPEC-054 AC1), or the caller
// cancels the supervision context for a quiet shutdown. The adopted flag
// marks a runner this agent reattached rather than spawned: an entry leg that
// fails stops the child this agent spawned and releases an adopted runner, which
// this agent never owns (SPEC-044 CDT-840 AC1).
func (a *Agent) supervise(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, pd *premiseDelivery, cd *continueDelivery,
	hs *handshake, ad *admission, adopted bool, spawnSeq int64) (retErr error) {
	adoptedReleaseLeg := ""
	defer func() {
		if !errors.Is(retErr, journal.ErrNoLease) {
			return
		}
		if suspendedLeaseLoss(m, token, &spawnSeq) {
			// SuspendClose released the lease after a delivery leg began. Finish
			// the park's runner unload and live-process records.
			a.unloadParkedRunner(runID, proc)
			retErr = nil
			return
		}
		if adoptedReleaseLeg != "" {
			a.releaseAdopted(runID, proc, adoptedReleaseLeg, retErr)
		}
	}()
	st, err := m.State(ctx)
	if err != nil {
		a.releaseEntryLeg(runID, proc, adopted, "read the run state", err)
		return err
	}
	limit, _, err := run.ResolveStallLimit(st.Model, m.Getenv)
	if err != nil {
		a.releaseEntryLeg(runID, proc, adopted, "resolve the stall limit", err)
		return err
	}
	beat := time.NewTicker(clamp(limit/2, heartbeatFloor, 30*time.Second))
	defer beat.Stop()
	poll := time.NewTicker(pollInterval)
	defer poll.Stop()
	// The in-memory liveness reading (SPEC-062 AC3): the stamps this supervision
	// holds, the cadence its rows coalesce to, and the seam every reading of this
	// run judges them on — the watchdog's stall verdict above all, so coalescing
	// the rows moves no reading's instant. The pair seeds from the newest
	// journaled row and the first live tick refreshes it.
	live := &liveRun{capTS: st.ProgressTS, rowProgressTS: st.ProgressTS}
	m.LiveStamps = live.stamps
	defer func() {
		m.LiveStamps = nil
		ClearLiveStamps(runID)
	}()
	live.publish(runID, nowOr(a.Now))
	progressEvery := progressRowCadence(st.ProgressLimitS)
	heartbeatEvery := heartbeatRowCadence(limit)
	// sessionID names the capture id this attempt has already journaled
	// (SPEC-044 CDT-661 AC1); the empty string means nothing has landed.
	sessionID := ""
	// progressTS names the last output time this supervision has journaled
	// (SPEC-044 CDT-671 AC2); the empty string means the runner carries no
	// capture, or nothing has landed yet.
	progressTS := ""
	// consumed is this supervision's memory of the halt card its park consumed
	// (SPEC-044 CDT-814 AC2). It rides the loop, which stays resident across a
	// park and the correction's resume, so the resumed attempt never reads the
	// card the park answered as its own verdict.
	var consumed parkConsumed
	// sd is this supervision's memory of the corrections it has written into
	// the child (SPEC-044 CDT-828 AC1). It rides the loop, which stays resident
	// across a park and a resume, so a queued ruling is written once and its
	// answer is watched from the tick it landed on.
	var sd steerDelivery
	a.setSteerDelivery(runID, &sd)
	defer a.setSteerDelivery(runID, nil)
	// The ask-answer mark is this supervision's memory too
	// (SPEC-059 ### CDT-883 AC2): a takeover's loop carries none of it and reads
	// the journal's pending answer row instead.
	defer a.clearAskAnswered(runID)
	// Launch frames name or open the session without starting a turn. They are
	// write-only: the response's capture journals agent.session on the first
	// poll, ahead of the premise and without a handshake effect or halt.
	if hs.launch != nil && ctx.Err() == nil {
		// A short-lived headless child may exit before the probe write. Its exit
		// path owns that outcome; the launch probe is best effort.
		_ = a.writeFrames(runID, proc, hs.launch())
	}
	// A transport the client opens gets its handshake before the loop turns:
	// the host answers nothing until the frames land, so the capture, the
	// premise, and the steers all speak to the session these frames open
	// (SPEC-044 CDT-679 AC1). A cancelled context is the quiet shutdown of
	// M8 — it writes no row, so the write is skipped and the loop exits below.
	if hs.active() && ctx.Err() == nil {
		if err := a.deliverHandshake(ctx, m, token, runID, proc, hs); err != nil {
			if a.releaseLoopCancel(ctx, runID, proc, err) {
				return ctx.Err()
			}
			a.stopQuiet(runID, proc, 0)
			return err
		}
		hs.since = nowOr(a.Now)
	}
	// A fresh start's premise poll uses the handshake write as its fallback
	// anchor. Reloads keep their first-render stamp and reload-bound timing.
	if pd != nil && a.sessionWaitOf(runID) > 0 && !hs.since.IsZero() {
		pd.since = hs.since
	}

	for {
		select {
		case <-ctx.Done():
			// Quiet shutdown (SPEC-044 M8): the caller cancelled the
			// supervision context — chiefd's restart, not an operator stop.
			// Write nothing: the ctx is gone, so no journal write on it is
			// trustworthy, and the closed event set has no live-lease release
			// verb. The pidfile and the lease stay for the next supervisor —
			// its orphan probe reads the recorded pid and its takeover rides
			// the fencing token once the lease expires. The child is released
			// the way a restart allows: a shim-supervised run rides the
			// restart with its turn (SPEC-044 CDT-829 AC6).
			a.releaseQuiet(runID, proc, DefaultGrace)
			return ctx.Err()
		case <-beat.C:
			if err := a.beatRun(ctx, m, token, runID, live, heartbeatEvery); err != nil {
				// The lease moved or the state moved: this supervisor is no
				// longer the fenced owner. When an operator stop closed the
				// run, the stop verb owns the close and this exit is quiet.
				// A suspended run is the same quiet case: the park's fold
				// released the lease with its row (SPEC-054 AC1), so a
				// supervision that missed the park on its poll leg lands here,
				// unloads the runner, and writes nothing. A replay failure is
				// not falsified into a read: the supervisor exits with the
				// named cause.
				st, stateErr := m.State(ctx)
				if stateErr != nil {
					if a.releaseLoopCancel(ctx, runID, proc, stateErr) {
						return ctx.Err()
					}
					a.stopQuiet(runID, proc, 0)
					return fmt.Errorf("agent: state after heartbeat failure: %w", stateErr)
				}
				if pendingEffect(st, EffectStop) || st.IsTerminal() || closedByOperator(st) {
					a.removeRunFilesOwned(runID, proc)
					return nil
				}
				if st.IsSuspended() && parkedAfter(st, spawnSeq) {
					a.unloadParkedRunner(runID, proc)
					return nil
				}
				if a.releaseLoopCancel(ctx, runID, proc, err) {
					return ctx.Err()
				}
				a.stopQuiet(runID, proc, 0)
				return fmt.Errorf("agent: heartbeat: %w", err)
			}
			if halted, err := m.Watchdog(ctx, a.owner(), token); err != nil {
				if a.releaseLoopCancel(ctx, runID, proc, err) {
					return ctx.Err()
				}
				a.stopQuiet(runID, proc, 0)
				return fmt.Errorf("agent: watchdog: %w", err)
			} else if halted {
				// The stalled halt closed the slot inside its own transaction
				// (SPEC-044 CDT-838 AC1, which amends this note's CDT-721-C4
				// shape): the takeover's re-admission re-enters the queue gate
				// and re-grants, and a re-admission that finds no capacity
				// waits the way any run waits.
				a.stopQuiet(runID, proc, DefaultGrace)
				return fmt.Errorf("agent: watchdog halted the run")
			}
		case <-poll.C:
			if sessionID == "" {
				sessionID = a.journalSessionID(ctx, m, token, runID)
			}
			// The progress time rides the capture seam the session id rides: the
			// loop asks for the reading and journals it as its own row, never a
			// heartbeat row, so the replay carries it on the state (SPEC-044
			// CDT-671 AC2).
			progressTS = a.journalProgress(ctx, m, token, runID, progressTS, live, progressEvery)
			// A handshake that cannot complete ends the supervision here: an
			// ACP child whose session never opened idles forever, so the run
			// lands in the named halt instead of riding on (SPEC-044
			// CDT-679 AC3). The check is after the capture read, so a session
			// id that landed on this tick closes the handshake.
			if hs.active() {
				if cause := a.handshakeHaltCause(runID, hs, sessionID, proc); cause != "" {
					return a.haltHandshake(ctx, m, token, runID, proc, cause, ad)
				}
			}
			// The operator's park ends this supervision at the same boundary a
			// correction rides (SPEC-054 AC1). The park's rows are the verb's
			// own — the intent, its outcome, run_suspended, and the slot
			// release in one transaction — so this leg unloads the runner and
			// writes nothing: a park names no failure. A leg that cannot read
			// the state is this agent's own reading, so it releases the way an
			// entry leg does: a child it spawned stops, an adopted runner goes
			// back to its shim (SPEC-044 CDT-840 AC1).
			if parked, err := a.deliverSuspend(ctx, m, runID, proc, spawnSeq); parked {
				return err
			} else if err != nil {
				if a.releaseLoopCancel(ctx, runID, proc, err) {
					return ctx.Err()
				}
				adoptedReleaseLeg = a.releaseLoopLeg(runID, proc, adopted, "read the park", err)
				return err
			}
			// The premise is the session's first turn, so it rides ahead of
			// the steers on the same tick (SPEC-044 CDT-665).
			if !pd.done {
				settled, err := a.deliverPremise(ctx, m, token, runID, proc, pd, sessionID)
				if err != nil {
					if a.releaseLoopCancel(ctx, runID, proc, err) {
						return ctx.Err()
					}
					a.stopQuiet(runID, proc, 0)
					return err
				}
				pd.done = settled
				if pd.undelivered != "" {
					// SPEC-065 ### CDT-909 AC5: the witness wins the race with the
					// stop. A turn-begin that landed after the tick that read the
					// capture is a turn that began, so the pair closes on it, no
					// stop goes to the child, no `premise_undelivered` halt is
					// written, and this leg never stops that turn again.
					begun, err := a.settlePremiseAtHalt(ctx, m, token, pd)
					if err != nil {
						if a.releaseLoopCancel(ctx, runID, proc, err) {
							return ctx.Err()
						}
						a.stopQuiet(runID, proc, 0)
						return err
					}
					if begun {
						pd.undelivered = ""
						continue
					}
					// A premise the bounded wait closed undelivered never reaches
					// this child: the run gets its name instead of riding on, the
					// same narrowing CDT-679 AC3 made for the handshake
					// (SPEC-044 CDT-671 AC1). The closed pair is journaled first,
					// so the record stands under the halt.
					return a.haltPremise(ctx, m, token, runID, proc, pd.undelivered, ad)
				}
			}
			// The resume's continue prompt rides the tick the session id lands
			// on (SPEC-054 AC8): a loaded session that no one speaks to is the
			// S41 idle shape this prompt closes. A spawn that names no prompt
			// settles on its first tick and writes nothing. The leg releases the
			// way an entry leg does — a child it spawned stops, an adopted
			// runner goes back to its shim (SPEC-044 CDT-840 AC1).
			if !cd.done {
				settled, err := a.deliverContinue(ctx, m, token, runID, proc, cd, sessionID)
				if err != nil {
					if a.releaseLoopCancel(ctx, runID, proc, err) {
						return ctx.Err()
					}
					adoptedReleaseLeg = a.releaseLoopLeg(runID, proc, adopted, "deliver the continue prompt", err)
					return err
				}
				cd.done = settled
			}
			if done, err := a.deliverSteers(ctx, m, token, runID, proc, &sd); done {
				// A stop intent without an outcome means the stop verb owns
				// the close: it kills the child and journals the halt.
				return nil
			} else if err != nil {
				if a.releaseLoopCancel(ctx, runID, proc, err) {
					return ctx.Err()
				}
				a.stopQuiet(runID, proc, 0)
				return err
			}
			// The workflow's own end signals ride the same tick (CDT-690): the
			// plugin's success banner closes the run and the terminal
			// decision-card names the halt. A steerable host stays alive after
			// its turn on both transports, so its exit is never the signal.
			done, werr := a.workflowEnd(ctx, m, token, runID, proc, ad, &consumed)
			// The tick's reading is published whole: every stamp this tick moved
			// stands for the readers of the run until the next one
			// (SPEC-062 AC3).
			live.publish(runID, nowOr(a.Now))
			if a.PollTick != nil {
				a.PollTick()
			}
			if done {
				return werr
			}
		case exitErr := <-proc.Done():
			return a.runnerExit(ctx, m, token, runID, proc, exitErr, hs, ad)
		}
	}
}

// SessionSource is the capture contract the agent asks its runner's stdout
// sink through (SPEC-044 CDT-661 AC1): the capture records the session id
// from the host's output, the agent only asks for the id and journals it —
// it never parses host output (adapter seam, AC1). hostadapter.Capture
// satisfies it import-free: the agent package never imports hostadapter
// (hostadapter imports the agent).
type SessionSource interface {
	SessionID() string
}

// capturedRunner is the runner shape that carries a session-id capture: the
// native runner over a SessionSource stdout sink. The container runner and a
// capture-less start carry none and journal nothing.
type capturedRunner interface {
	CapturedSessionID() string
}

// ProgressSource is the capture contract for the run's progress signal
// (SPEC-044 CDT-671 AC2): the time the capture last saw the host's output
// stream — the same stream the transcript tail reads — in the journal's
// timestamp shape, and "" when it has seen nothing. The capture stamps the
// bytes; the agent only asks, so no second parser of host output appears on
// this side. hostadapter.Capture satisfies it, the same writer the session id
// rides.
type ProgressSource interface {
	LastOutputTS() string
}

// capturedProgress is the runner shape that carries an output capture: the
// native runner over a ProgressSource stdout sink. The container runner and a
// capture-less start carry none, report no progress time, and journal no row.
type capturedProgress interface {
	CapturedOutputTS() string
}

// HandshakeSource is the reading of a transport the client opens (SPEC-044
// CDT-679 AC3): it reports the JSON-RPC error the host's session/new response
// carried, and "" while the handshake can still land. The capture parses the
// host's frames — the agent asks for the reading and never parses host output
// itself, the same seam SessionSource holds.
//
// It is the one shape for both ends of that seam: the stdout sink satisfies it
// (Native.HandshakeError reads through it) and the agent asks the runner, which
// carries no reading (the container runner, a capture-less start) and answers
// "", so only the bounded wait names its halt.
type HandshakeSource interface {
	HandshakeError() string
}

// HandshakeFrameSource is the reading of which session frame a client-opened
// transport sent (SPEC-044 CDT-807 AC1): "session/new" on the start route,
// "session/load" on the resume's load route, and "" from a sink that carries no
// reading. The refusal the halt names belongs to that frame, so the halt detail
// names the frame the route really sent. The agent asks for the name and never
// parses host output — the same seam HandshakeSource holds.
type HandshakeFrameSource interface {
	HandshakeSessionFrame() string
}

// sessionNewFrameName is the session frame of a start, and the name the halt
// detail falls back to when the sink carries no reading of its own (SPEC-044
// CDT-807 AC1). Like the load frame's name it is acpwire's, so the name this
// package quotes is the method the adapter's frame sends (SPEC-003 copy-extract).
const sessionNewFrameName = acpwire.SessionNewFrame

// handshakeFrameName names the session frame one run's route sent, and the
// start's frame when that runner carries no reading (SPEC-044 CDT-807 AC1).
func (a *Agent) handshakeFrameName(runID string) string {
	src, ok := a.runRunner(runID).(HandshakeFrameSource)
	if !ok {
		return sessionNewFrameName
	}
	if name := src.HandshakeSessionFrame(); name != "" {
		return name
	}
	return sessionNewFrameName
}

// capturedID reports the session id one run's runner capture holds right now, ""
// when that runner carries no capture. The handshake's judgements ask this and
// never the loop's tick snapshot: the snapshot only advances when a journal
// write lands, so a capture that already holds the id must not read as an open
// handshake (SPEC-044 CDT-661 AC1, CDT-679 AC3).
func (a *Agent) capturedID(runID string) string {
	src, ok := a.runRunner(runID).(capturedRunner)
	if !ok {
		return ""
	}
	return src.CapturedSessionID()
}

// capturedRequestID is the runner shape that records the request id of a frame
// the supervision loop writes (SPEC-044 CDT-829 AC2).
type capturedRequestID interface {
	CaptureRequestID(int)
}

// noteFrameID hands the request id of one outbound frame to the run's capture
// seam before the frame is written: the response that answers it — the
// `session/prompt` answer that ends the turn — is then a frame this client
// knows, across a chiefd restart included. The id is read from the frame this
// process wrote; host output never reaches here. A frame with no id (a plain
// text correction, a notification) names nothing; id 0 names the frame the Grok
// host asked its question with (probe P-GK-ASK-2), so the flag decides, not the
// number.
func (a *Agent) noteFrameID(runID, frame string) {
	id, ok := frameRequestID(frame)
	if !ok {
		return
	}
	if w, ok := a.runRunner(runID).(capturedRequestID); ok {
		w.CaptureRequestID(id)
	}
}

func (a *Agent) writeFrames(runID string, proc Process, frames []string) error {
	for _, frame := range frames {
		a.noteFrameID(runID, frame)
		if err := proc.Steer(frame); err != nil {
			return err
		}
	}
	return nil
}

// capturedOutputTS reports the last output time one run's runner capture holds,
// "" when that runner carries no output capture — the container runner and a
// capture-less start (SPEC-044 CDT-671 AC2).
func (a *Agent) capturedOutputTS(runID string) string {
	src, ok := a.runRunner(runID).(capturedProgress)
	if !ok {
		return ""
	}
	return src.CapturedOutputTS()
}

// sessionIDAnchor is the liveness clock for a captured-session-id wait. The
// capture's newest host-byte stamp wins when it has one; the caller's handshake
// or first-delivery write stamp is the fallback when the host has written
// nothing (or the stamp cannot be parsed).
func (a *Agent) sessionIDAnchor(runID string, fallback time.Time) time.Time {
	// A reload's bound and expiry stay on its original write/render stamps;
	// the capture-liveness anchor belongs only to a registered fresh start.
	// Adoption has no session/new handshake and keeps its legacy premise clock.
	if a.reloadWaitOf(runID) > 0 || a.sessionWaitOf(runID) <= 0 {
		return fallback
	}
	if ts := a.capturedOutputTS(runID); ts != "" {
		if at, err := journal.ParseTS(ts); err == nil {
			return at
		}
	}
	return fallback
}

// BannerSource is the capture contract for the session's own end signal
// (CDT-690 AC2): the completed lines of the session's visible text, oldest
// first, each trimmed, capped at the tail the capture retains. The capture
// decodes the host's frames — the agent asks for the lines and never parses
// host output itself, the same seam the session id, the progress time, and the
// handshake refusal ride. hostadapter.Capture satisfies it for both
// transports: the ACP chunks and the RPC deltas land in the one tail.
type BannerSource interface {
	SessionTail() []string
}

// capturedBanner is the runner shape that carries a session-text tail: the
// native runner over a BannerSource stdout sink. The container runner and a
// capture-less start carry none, report no tail, and complete on the banner
// never — the exit path stays their only success signal.
type capturedBanner interface {
	CapturedSessionTail() []string
}

// capturedTail reports the session-text tail one run's runner capture holds, nil
// when that runner carries no output capture. This is the banner scan's whole
// source (SPEC-044 CDT-805 AC3): the run's own capture alone, never a field a
// later start re-points and never a transcript file.
func (a *Agent) capturedTail(runID string) []string {
	src, ok := a.runRunner(runID).(capturedBanner)
	if !ok {
		return nil
	}
	return src.CapturedSessionTail()
}

// TurnEndSource is the capture contract for the session's ended turn
// (SPEC-044 CDT-812 AC1c): true once the stream named the host's turn-end
// frame. The capture decodes the host's frames — the agent asks for the reading
// and never parses host output itself, the same seam the session id, the
// progress time, the handshake refusal, and the banner tail ride. A host whose
// spec names no turn-end frame reports none, so the shipped close leg stays
// silent for it — the CDT-671 capture-less fail-closed shape.
type TurnEndSource interface {
	TurnEnded() bool
}

// capturedTurnEnd is the runner shape that carries the ended-turn reading: the
// native runner over a TurnEndSource stdout sink. The container runner and a
// capture-less start carry none and report no ended turn.
type capturedTurnEnd interface {
	CapturedTurnEnded() bool
}

// capturedTurnEnd reports the ended-turn latch one run's runner capture holds,
// false when that runner carries no output capture. Like the banner scan, this
// is the run's own capture alone — never a newest-session read and never a
// transcript file (SPEC-044 CDT-805 AC3's rule, applied to the turn).
//
// The shipped close leg reads the stamp (capturedTurnEndTS), not this latch:
// the latch is sticky, and the sticky latch closed CDT-816 mid-release
// (SPEC-044 CDT-826 AC2).
func (a *Agent) capturedTurnEnd(runID string) bool {
	src, ok := a.runRunner(runID).(capturedTurnEnd)
	if !ok {
		return false
	}
	return src.CapturedTurnEnded()
}

// TurnEndTSSource is the capture contract for the stamp of the session's last
// ended turn (SPEC-044 CDT-826 AC2): the moment the capture decoded its last
// turn-end frame, and "" when it has decoded none. The capture owns the clock
// and the decoding; the agent asks for the reading, the same seam the session
// id, the progress time, and the banner tail ride.
type TurnEndTSSource interface {
	TurnEndTS() string
}

// capturedTurnEndTS is the runner shape that carries the ended-turn stamp: the
// native runner over a TurnEndTSSource stdout sink. The container runner and a
// capture-less start carry none and report no stamp.
type capturedTurnEndTS interface {
	CapturedTurnEndTS() string
}

// capturedTurnEndTS reports the ended-turn stamp one run's runner capture
// holds, "" when that runner carries no output capture or the stream has named
// no turn-end frame. The shipped close leg requires it at or after both the
// terminal ship card and the release commit (SPEC-044 CDT-826 AC2), so an
// absent stamp is the fail-closed shape, never a guess.
func (a *Agent) capturedTurnEndTS(runID string) string {
	src, ok := a.runRunner(runID).(capturedTurnEndTS)
	if !ok {
		return ""
	}
	return src.CapturedTurnEndTS()
}

// IdleSource is the capture contract for the session's idle reading
// (SPEC-058 AC1): whether the newest event the capture decoded is the host's
// turn-end frame with no tool call open, and whether the host names the
// reading at all. The capture decodes the host's frames and maintains the
// reading — the agent asks for it and never parses host output itself, the
// same seam the session id, the progress time, and the banner tail ride. A
// host whose spec names no turn-end or tool-boundary frame answers
// (false,false), so the idle leg stays silent for it — the CDT-671
// capture-less fail-closed shape. It is a current-state reading, never a
// sticky latch.
type IdleSource interface {
	Idle() (bool, bool)
}

// CompletedTurnIdleSource is the additive completed-turn reading. It survives
// client request-id writes and ends at a tool boundary or a new turn-begin.
type CompletedTurnIdleSource interface {
	CompletedTurnIdle() (bool, bool)
}

// capturedCompletedIdle is the runner shape that carries the additive reading.
type capturedCompletedIdle interface {
	CapturedCompletedTurnIdle() (bool, bool)
}

// capturedIdle is the runner shape that carries the idle reading: the native
// runner over an IdleSource stdout sink. The container runner and a
// capture-less start carry none and report (false,false).
type capturedIdle interface {
	CapturedIdle() (bool, bool)
}

// capturedIdleReading reads either the runner or stdout capture seam through
// one guard and return path.
func capturedIdleReading(src any, completed bool) (bool, bool) {
	if completed {
		if s, ok := src.(capturedCompletedIdle); ok {
			return s.CapturedCompletedTurnIdle()
		}
		if s, ok := src.(CompletedTurnIdleSource); ok {
			return s.CompletedTurnIdle()
		}
		return false, false
	}
	if s, ok := src.(capturedIdle); ok {
		return s.CapturedIdle()
	}
	if s, ok := src.(IdleSource); ok {
		return s.Idle()
	}
	return false, false
}

func (a *Agent) capturedCompletedIdle(runID string) (bool, bool) {
	completed, named := capturedIdleReading(a.runRunner(runID), true)
	if named {
		return completed, true
	}
	return a.capturedIdle(runID)
}

// capturedIdle reports the current idle reading, using the session's
// structured turn records when the capture's own writes cleared its latch.
func (a *Agent) capturedIdle(runID string) (bool, bool) {
	idle, named := capturedIdleReading(a.runRunner(runID), false)
	working, workingNamed := capturedWorkingTurnReading(a.runRunner(runID))
	if workingNamed && working {
		return false, named
	}
	if named && !idle {
		toolTS, toolNamed := a.capturedToolBoundary(runID)
		turnTS := a.capturedTurnEndTS(runID)
		if toolNamed && toolTS != "" && (turnTS == "" || toolTS >= turnTS) {
			// A newer open tool boundary is more current than a stale session
			// tree; only a newer turn end can reopen the structured idle leg.
			return false, named
		}
	}
	structuredIdle, structuredNamed := SessionIdleTurnSignalsAt(a.runHost(runID), a.capturedID(runID),
		a.sessionTreeRoots(), nowOr(a.Now))
	if structuredNamed && structuredIdle && (!workingNamed || !working) {
		return true, true
	}
	if named {
		return idle, true
	}
	return structuredIdle, structuredNamed
}

// WorkingTurnSource is the structured current-turn capture contract. The
// second answer is false when the host names no turn/tool frame for it.
type WorkingTurnSource interface {
	WorkingTurn() (bool, bool)
}

type capturedWorkingTurn interface {
	CapturedWorkingTurn() (bool, bool)
}

func capturedWorkingTurnReading(src any) (bool, bool) {
	if s, ok := src.(capturedWorkingTurn); ok {
		return s.CapturedWorkingTurn()
	}
	if s, ok := src.(WorkingTurnSource); ok {
		return s.WorkingTurn()
	}
	return false, false
}

// CorrectionRunnerReady reads the live registration's session-loaded + idle
// state, rather than a Chief record that can still name the previous spawn.
func (a *Agent) CorrectionRunnerReady(runID, expectedSession string) bool {
	sessionID := a.capturedID(runID)
	if sessionID == "" || expectedSession != "" && sessionID != expectedSession {
		return false
	}
	idle, named := a.capturedIdle(runID)
	return named && idle
}

func (a *Agent) completedTurnIdleOpen(runID string) bool {
	completed, named := a.capturedCompletedIdle(runID)
	return named && completed
}

// ToolBoundarySource is the capture contract for the session's tool boundary
// (SPEC-044 CDT-828 AC1): the stamp of the last tool frame the stream decoded,
// which is the mid-turn boundary the client can read off the ACP stream. The
// second answer is false for a host whose spec names no tool frame at all —
// that transport has no boundary to wait for, so the queue fails open and
// delivers on the tick.
type ToolBoundarySource interface {
	ToolBoundary() (string, bool)
}

// capturedPermissionAsk is the runner shape that carries the session's open
// tool-call permission request (SPEC-044 ### CDT-854 AC2): the refusal frame the
// transport answers it with, and the close that stops a repeat refusal. The
// native runner over a hostadapter capture is its only production shape; the
// container runner, io.Discard, and a host that asks no permission carry none,
// so the halted run's stop leg writes nothing there.
type capturedPermissionAsk interface {
	CapturedPermissionRefusal() (frame, tool string, ok bool)
	NotePermissionRefused()
}

// capturedToolStop is the runner shape that carries the session's open tool
// boundary on the transport that auto-approves every call and so asks nothing
// (SPEC-044 ### CDT-854 AC2): the frame that stops the turn the call runs in,
// and the close that stops a repeat. The native runner over a Grok capture is
// its production shape (probe P-GK-ACP-5); the container runner, io.Discard, and
// a host whose spec names no cancel frame carry none.
type capturedToolStop interface {
	CapturedToolStop(haltTS string) (string, bool)
	NoteToolStopSent()
}

// capturedAsk is the runner shape that carries the question the host asked its
// client and left open (SPEC-059 ### CDT-883 AC1): the ask request, its tool-call
// binding, and every option the host offered. The native runner over a Grok
// capture is its production shape (probe P-GK-ASK-2); the container runner,
// io.Discard, and a host that asks no question carry none, so nothing parks
// there.
type capturedAsk interface {
	CapturedAsk() (acpwire.AskRequest, bool)
}

// capturedAsk reports the question one run's runner capture holds open, and
// whether it holds one: (acpwire.AskRequest{}, false) when that runner carries no
// output capture, the host asks no question, or the client answered it.
func (a *Agent) capturedAsk(runID string) (acpwire.AskRequest, bool) {
	src, ok := a.runRunner(runID).(capturedAsk)
	if !ok {
		return acpwire.AskRequest{}, false
	}
	return src.CapturedAsk()
}

// capturedPremiseWitness is the runner shape that carries the two readings a
// premise's delivery is measured against (SPEC-044 ### CDT-884 AC1/AC2): the
// moment the host named its MCP init completed, and the stamp of the newest
// turn-begin witness the stream carried. The native runner over a Grok capture is
// its production shape (probe P-GK-PREMISE); the container runner, io.Discard, and
// a host whose spec names neither frame carry none, and their premise keeps the
// write-side closure CDT-665 shipped (AC8's fail-open).
type capturedPremiseWitness interface {
	CapturedPremiseWitness() (mcpInitTS, turnBeginTS string, named bool)
}

// capturedPremiseWitness reads one run's two premise-delivery readings off the
// runner that run is supervised with (SPEC-044 ### CDT-884 AC1/AC2):
// ("", "", false) when that runner carries no capture, or a capture whose host
// names neither frame — the shape the write-side close fails open on.
func (a *Agent) capturedPremiseWitness(runID string) (mcpInitTS, turnBeginTS string, named bool) {
	src, ok := a.runRunner(runID).(capturedPremiseWitness)
	if !ok {
		return "", "", false
	}
	return src.CapturedPremiseWitness()
}

// stopParkedToolCall is the halt's enforcement point (SPEC-044 ### CDT-854 AC2):
// a session that keeps working past its own halt card is stopped at the host
// transport, by the seam that transport really answers.
//
// The permission ask is the seam of the host that asks before executing: the
// ask is refused, and the tool call never runs. The production Grok argv is not
// that host — `grok agent --always-approve stdio` answers its own tool
// permissions and sends the client no ask at all, with the flag and without it
// (probes P-GK-ACP-5, P-GK-ASK-1, recorded in
// hostadapter/testdata/grok-acp-halt-stop-frames.jsonl) — so on that transport
// the stop cancels the turn the call runs in, which the probe shows answering
// `stopReason: "cancelled"` and issuing the session's next tool call never.
// haltTS, the stamp of the halt the run is parked on, keeps the leg off the turn
// the halt card itself landed in.
//
// Either way the runner is never killed — the stop is the tool call, never the
// process — so the operator's correction resumes this same session. It returns
// true when a stop frame landed.
func (a *Agent) stopParkedToolCall(runID string, proc Process, haltTS string) bool {
	if a.workingTurn(runID) {
		return false
	}
	runner := a.runRunner(runID)
	if src, ok := runner.(capturedPermissionAsk); ok {
		frame, _, asked := src.CapturedPermissionRefusal()
		if asked && frame != "" {
			if err := proc.Steer(frame); err != nil {
				return false
			}
			src.NotePermissionRefused()
			return true
		}
	}
	src, ok := runner.(capturedToolStop)
	if !ok {
		return false
	}
	frame, asked := src.CapturedToolStop(haltTS)
	if !asked || frame == "" {
		return false
	}
	if err := proc.Steer(frame); err != nil {
		return false
	}
	src.NoteToolStopSent()
	return true
}

// parkedHaltTS is the stamp of the halt a parked run sits on — the newest halt
// row no resume closed, falling back to the newest halt of any kind (SPEC-044
// ### CDT-854 AC2: the stop leg acts on the work that follows this stamp). ""
// for a state the journal carries no halt in: the leg then stops on any open
// tool boundary, the fail-closed reading of a run with a halt card on disk.
func parkedHaltTS(st *journal.State) string {
	if st == nil {
		return ""
	}
	for i := len(st.Halts) - 1; i >= 0; i-- {
		if !st.Halts[i].Resumed {
			return st.Halts[i].TS
		}
	}
	if n := len(st.Halts); n > 0 {
		return st.Halts[n-1].TS
	}
	return ""
}

// SteerAnswerSource is the capture contract for a written correction's answer
// (SPEC-044 CDT-828 AC2, SPEC-057 CDT-855-C1 AC3): the stamp of the response
// frame that answered one request id this client wrote, and the host's JSON-RPC
// error message when that answer was a refusal ("" for a successful answer or
// no answer). A transport that carries no per-request answer reports "" for
// every id.
type SteerAnswerSource interface {
	SteerAnswer(int) (stamp, errText string)
}

// capturedToolBoundary is the runner shape that carries the tool boundary: the
// native runner over a ToolBoundarySource stdout sink. The container runner and
// a capture-less start carry neither reading.
type capturedToolBoundary interface {
	CapturedToolBoundary() (string, bool)
}

// capturedSteerAnswer is the runner shape that carries written-frame answers.
type capturedSteerAnswer interface {
	CapturedSteerAnswer(int) (string, string)
}

// capturedSteerWitness is the runner shape that carries a written frame's
// delivery witness (SPEC-057 ### CDT-888 AC1): the stamp of the first live
// stream frame that named the session taking the frame, and the request id it
// witnesses.
type capturedSteerWitness interface {
	CapturedSteerWitness(int) (string, int)
}

// armSteerWitness is the runner shape that opens the delivery watch on the
// frame this loop is about to write (SPEC-057 ### CDT-888 AC1).
type armSteerWitness interface {
	ArmSteerWitness(requestID int, frame string)
}

// markSteerWrittenMarker is the runner shape that stamps one steer frame's
// completed write (SPEC-057 ### CDT-888 AC1(b)): the watch needs the stamp to
// tell a turn-begin the write caused from one that was already beginning.
type markSteerWrittenMarker interface {
	MarkSteerWritten(requestID int)
}

// steerAnswerDisarmer is the runner shape that ends the watch on one request
// id after its pair closed (SPEC-057 CDT-855-C1 AC5).
type steerAnswerDisarmer interface {
	DisarmSteerAnswer(int)
}

// armSteerAnswer is the runner shape that starts the watch on one request id.
type armSteerAnswer interface {
	ArmSteerAnswer(int)
}

// capturedToolBoundary reports the tool boundary one run's runner capture
// holds. The first answer is the boundary stamp ("" when the stream has named
// no tool frame yet); the second is false when the host names no tool-boundary
// frame at all, which the delivery gate reads as "no boundary exists here".
func (a *Agent) capturedToolBoundary(runID string) (string, bool) {
	src, ok := a.runRunner(runID).(capturedToolBoundary)
	if !ok {
		return "", false
	}
	return src.CapturedToolBoundary()
}

// capturedSteerAnswer reports the stamp of the answer the host sent for one
// request id this client wrote, "" when nothing answered it. This is the
// witness that a correction frame reached the host session; a bare stdin write
// is never one (SPEC-044 CDT-828 AC2).
func (a *Agent) capturedSteerAnswer(runID string, requestID int) (string, string) {
	src, ok := a.runRunner(runID).(capturedSteerAnswer)
	if !ok {
		return "", ""
	}
	return src.CapturedSteerAnswer(requestID)
}

// disarmSteerAnswer ends the capture's watch on one request id after its pair
// closed without a usable answer (SPEC-057 CDT-855-C1 AC5): a late answer is
// inert.
func (a *Agent) disarmSteerAnswer(runID string, requestID int) {
	if w, ok := a.runRunner(runID).(steerAnswerDisarmer); ok {
		w.DisarmSteerAnswer(requestID)
	}
}

// armSteerAnswer starts the capture's watch on the request id of a frame this
// loop is about to write (SPEC-044 CDT-828 AC2). Request ids are reused on the
// ACP transport, so an answer the route's own handshake drew under the same id
// is never the witness that a later correction was consumed. The arm runs
// before the write: this supervision is the pipe's only writer, so the frame
// that id names after the arm is this one.
func (a *Agent) armSteerAnswer(runID string, requestID int) {
	if w, ok := a.runRunner(runID).(armSteerAnswer); ok {
		w.ArmSteerAnswer(requestID)
	}
}

// capturedSteerWitness reports the delivery witness of one written steer frame
// (SPEC-057 ### CDT-888 AC1): the stamp of the first live frame that named the
// session taking it — the echoed `user_message_chunk` carrying the correction,
// or the model turn that began after the write — and the request id it
// witnesses. A runner that carries no capture, and a host whose stream names no
// witness, answer ("", 0): the pair keeps the answer-channel closure.
func (a *Agent) capturedSteerWitness(runID string, requestID int) (string, int) {
	src, ok := a.runRunner(runID).(capturedSteerWitness)
	if !ok {
		return "", 0
	}
	return src.CapturedSteerWitness(requestID)
}

// armSteerWitness opens the delivery watch on the frame this loop is about to
// write (SPEC-057 ### CDT-888 AC1), naming the frame whose text the session's
// echo carries. It pairs with armSteerAnswer and runs before the write, for the
// same reason: this supervision is the pipe's only writer.
func (a *Agent) armSteerWitness(runID string, requestID int, frame string) {
	if w, ok := a.runRunner(runID).(armSteerWitness); ok {
		w.ArmSteerWitness(requestID, frame)
	}
}

// markSteerWritten stamps on the capture that one steer frame's write completed
// (SPEC-057 ### CDT-888 AC1(b)). The loop calls it only after the frame verb
// returned nil, so a model turn that began while the write was still in flight
// is no witness for the frame.
func (a *Agent) markSteerWritten(runID string, requestID int) {
	if w, ok := a.runRunner(runID).(markSteerWrittenMarker); ok {
		w.MarkSteerWritten(requestID)
	}
}

const (
	SessionEventTurnStarted    = "turn_started"
	SessionEventToolStarted    = "tool_started"
	SessionEventToolCompleted  = "tool_completed"
	SessionEventTurnEnded      = "turn_ended"
	SessionUpdateTurnCompleted = acpwire.TurnEndUpdate
	SubagentStatusRunning      = "running"

	// MaxSubagents bounds the fresh helper rows read from one session tree.
	MaxSubagents = 200

	workingTurnTailBytes    = 64 << 10
	workingTurnTailLines    = 1000
	workingTurnSignalMaxAge = 30 * time.Minute
)

// readWorkingTurnTail reads only the newest structured session records. The
// partial first line is dropped when the byte window starts inside one.
func readWorkingTurnTail(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return nil
	}
	start := int64(0)
	if info.Size() > workingTurnTailBytes {
		start = info.Size() - workingTurnTailBytes
	}
	buf := make([]byte, info.Size()-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	buf = buf[:n]
	if start > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil
		}
		buf = buf[i+1:]
	}
	lines := strings.Split(string(buf), "\n")
	if len(lines) > workingTurnTailLines {
		lines = lines[len(lines)-workingTurnTailLines:]
	}
	return lines
}

type workingTurnReading struct {
	working  bool
	ended    bool
	readable bool
	at       time.Time
}

type workingTurnEvent struct {
	Type          string          `json:"type"`
	TS            string          `json:"ts"`
	Timestamp     json.RawMessage `json:"timestamp"`
	TimestampUs   json.RawMessage `json:"timestamp_us"`
	SessionUpdate string          `json:"sessionUpdate"`
	Update        struct {
		SessionUpdate string `json:"sessionUpdate"`
	} `json:"update"`
	Params struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
		} `json:"update"`
	} `json:"params"`
}

func workingTurnRawInt(raw json.RawMessage) int64 {
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		n, _ = strconv.ParseInt(s, 10, 64)
	}
	return n
}

func (e workingTurnEvent) stamp() time.Time {
	if e.TS != "" {
		if at, err := journal.ParseTS(e.TS); err == nil {
			return at
		}
	}
	if us := workingTurnRawInt(e.TimestampUs); us > 0 {
		return time.Unix(us/1_000_000, (us%1_000_000)*1000).UTC()
	}
	if sec := workingTurnRawInt(e.Timestamp); sec > 0 {
		return time.Unix(sec, 0).UTC()
	}
	return time.Time{}
}

// workingTurnLines reads turn/tool kinds, never assistant or model text. The
// newest structured stamp decides between the event and update logs.
func workingTurnLines(lines []string, updates bool) workingTurnReading {
	type stampedEvent struct {
		kind string
		at   time.Time
	}
	var events []stampedEvent
	for _, line := range lines {
		var ev workingTurnEvent
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		kind := ev.Type
		if updates {
			kind = ev.SessionUpdate
			if kind == "" {
				kind = ev.Update.SessionUpdate
			}
			if kind == "" {
				kind = ev.Params.Update.SessionUpdate
			}
		}
		switch kind {
		case SessionEventTurnStarted, SessionEventToolStarted, acpwire.ToolCallOpen, acpwire.ToolCallUpdate, "turn_begin",
			SessionEventToolCompleted, SessionEventTurnEnded, SessionUpdateTurnCompleted, "agent_message_chunk",
			"agent_thought_chunk", acpwire.UserMessageUpdate:
			events = append(events, stampedEvent{kind: kind, at: ev.stamp()})
		}
	}
	allStamped := len(events) > 0
	for _, ev := range events {
		if ev.at.IsZero() {
			allStamped = false
			break
		}
	}
	if allStamped {
		sort.SliceStable(events, func(i, j int) bool { return events[i].at.Before(events[j].at) })
	}

	var reading workingTurnReading
	last := ""
	toolSeen := false
	turnStartedSeen := false
	for _, ev := range events {
		switch ev.kind {
		case SessionEventTurnStarted:
			last = "working"
			toolSeen = false
			turnStartedSeen = true
		case SessionEventToolStarted, acpwire.ToolCallOpen, acpwire.ToolCallUpdate, "turn_begin":
			last = "working"
			toolSeen = true
		case "agent_message_chunk", "agent_thought_chunk", acpwire.UserMessageUpdate:
			last = "working"
		case SessionEventToolCompleted:
			if toolSeen || !turnStartedSeen && last == "working" {
				last = "working"
			} else if last == "working" {
				last = "ended"
			}
		case SessionEventTurnEnded, SessionUpdateTurnCompleted:
			last = "ended"
			toolSeen = false
			turnStartedSeen = false
		}
		reading.working = last == "working"
		reading.ended = last == "ended"
		reading.readable = true
		if !ev.at.IsZero() || reading.at.IsZero() {
			reading.at = ev.at
		}
	}
	return reading
}

func newestWorkingTurnReading(events, updates workingTurnReading) workingTurnReading {
	if !events.readable {
		return updates
	}
	if !updates.readable {
		return events
	}
	switch {
	case events.at.IsZero() && updates.at.IsZero():
		if events.working {
			return events
		}
		return updates
	case events.at.IsZero():
		return updates
	case updates.at.IsZero():
		return events
	case updates.at.After(events.at):
		return updates
	default:
		return events
	}
}

// SubagentRunning reads fresh host helper rows. An unreadable fresh tree or
// row is running, not idle: the caller cannot prove that the session has no helper.
func SubagentRunning(dir string) (bool, error) {
	return SubagentRunningAt(dir, time.Now())
}

// SubagentRunningAt applies the same freshness and lexical row bound as the
// session-tree working-turn read. The stat and content come from one open file.
func SubagentRunningAt(dir string, now time.Time) (bool, error) {
	entries, err := os.ReadDir(filepath.Join(dir, "subagents"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return true, err
	}
	var named []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, "subagents", entry.Name(), "meta.json")
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return true, err
		}
		named = append(named, entry.Name())
	}
	if len(named) > MaxSubagents {
		named = named[len(named)-MaxSubagents:]
	}
	for _, name := range named {
		path := filepath.Join(dir, "subagents", name, "meta.json")
		f, err := os.Open(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return true, err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return true, err
		}
		if !now.Before(info.ModTime().Add(workingTurnSignalMaxAge)) {
			_ = f.Close()
			continue
		}
		raw, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			return true, err
		}
		var meta struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			return true, err
		}
		if strings.EqualFold(strings.TrimSpace(meta.Status), SubagentStatusRunning) {
			return true, nil
		}
	}
	return false, nil
}

// sessionTurnReading scans the structured session and helper signals once.
// helperUnreadable preserves the fail-closed helper reading separately from an
// unreadable session tree.
func sessionTurnReading(host, sessionID string, roots sessiontree.Roots, now time.Time) (workingTurnReading, bool, bool) {
	if host == "" || sessionID == "" {
		return workingTurnReading{}, false, false
	}
	if roots.Home == nil || roots.Cwd == nil {
		roots = sessiontree.Default
	}
	dir, reason := sessiontree.GrokSessionDir(host, sessionID, roots)
	if reason != "" {
		return workingTurnReading{}, false, false
	}
	if _, reason := sessiontree.TreeStat(dir, "session tree", "session path"); reason != "" {
		return workingTurnReading{}, false, false
	}
	subagentRunning, err := SubagentRunningAt(dir, now)
	if err != nil {
		return workingTurnReading{}, subagentRunning, true
	}
	events := workingTurnLines(readWorkingTurnTail(filepath.Join(dir, "events.jsonl")), false)
	updates := workingTurnLines(readWorkingTurnTail(filepath.Join(dir, "updates.jsonl")), true)
	reading := newestWorkingTurnReading(events, updates)
	if reading.working && !reading.at.IsZero() &&
		!now.Before(reading.at.Add(workingTurnSignalMaxAge)) {
		reading.working = false
	}
	return reading, subagentRunning, false
}

// SessionWorkingTurnSignalsAt reads structured session signals at one clock
// instant. The two answers let the Chief carry working and helper status from
// one scan instead of reading the helper tree twice.
func SessionWorkingTurnSignalsAt(host, sessionID string, roots sessiontree.Roots, now time.Time) (bool, bool) {
	reading, subagentRunning, helperUnreadable := sessionTurnReading(host, sessionID, roots, now)
	if helperUnreadable {
		return true, true
	}
	return reading.working || subagentRunning, subagentRunning
}

// SessionIdleTurnSignalsAt reports a current turn_ended reading from the
// session's structured event/update logs and helper rows. The second answer
// is false when those records cannot prove either idle or working state.
func SessionIdleTurnSignalsAt(host, sessionID string, roots sessiontree.Roots, now time.Time) (bool, bool) {
	reading, subagentRunning, helperUnreadable := sessionTurnReading(host, sessionID, roots, now)
	if helperUnreadable {
		return false, true
	}
	if !reading.readable || subagentRunning || reading.working || !reading.ended {
		return false, reading.readable || subagentRunning
	}
	return true, true
}

// SessionWorkingTurn reads only the host session's structured event, update,
// and subagent signals. It never parses assistant/model output.
func SessionWorkingTurn(host, sessionID string, roots sessiontree.Roots) bool {
	working, _ := SessionWorkingTurnSignalsAt(host, sessionID, roots, time.Now())
	return working
}

func (a *Agent) workingTurn(runID string) bool {
	working, named := capturedWorkingTurnReading(a.runRunner(runID))
	if named {
		return working
	}
	working, _ = SessionWorkingTurnSignalsAt(a.runHost(runID), a.capturedID(runID),
		a.sessionTreeRoots(), nowOr(a.Now))
	return working
}

// SessionCorrectionHeld reports whether a user/received-prompt transcript
// record holds a correction's unique tag or text. Assistant and model records
// are deliberately ignored; no model output is parsed as a delivery signal.
func SessionCorrectionHeld(host, sessionID string, roots sessiontree.Roots, tag, text string) (string, bool) {
	return sessionCorrectionHeldWithClock(host, sessionID, roots, tag, text, time.Now)
}

func sessionCorrectionHeldWithClock(host, sessionID string, roots sessiontree.Roots, tag, text string, clock func() time.Time) (string, bool) {
	if host == "" || sessionID == "" {
		return "", false
	}
	if roots.Home == nil || roots.Cwd == nil {
		roots = sessiontree.Default
	}
	path, reason := sessiontree.TranscriptPath(host, sessionID, roots)
	if reason != "" {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	if clock == nil {
		clock = time.Now
	}
	return sessionCorrectionHeldBytes(raw, tag, text, clock)
}

func sessionCorrectionHeldBytes(raw []byte, tag, text string, clock func() time.Time) (string, bool) {
	for _, line := range strings.Split(string(raw), "\n") {
		var record struct {
			Type      string          `json:"type"`
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			Message   json.RawMessage `json:"message"`
			Timestamp json.RawMessage `json:"timestamp"`
			TS        json.RawMessage `json:"ts"`
		}
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		var message struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			Timestamp json.RawMessage `json:"timestamp"`
		}
		hasMessage := len(record.Message) > 0 && json.Unmarshal(record.Message, &message) == nil
		role := record.Role
		if hasMessage && message.Role != "" {
			role = message.Role
		}
		if role != "" && role != "user" {
			continue
		}
		if record.Type == "message" && role != "user" {
			continue
		}
		if record.Type != "user" && record.Type != "message" {
			continue
		}
		content := record.Content
		stamp := correctionTimestamp(record.Timestamp)
		if stamp == "" {
			stamp = correctionTimestamp(record.TS)
		}
		if hasMessage {
			content = message.Content
			if nested := correctionTimestamp(message.Timestamp); nested != "" {
				stamp = nested
			}
		}
		contentText := correctionContentText(content)
		if tag != "" && strings.Contains(contentText, tag) || text != "" && strings.Contains(contentText, text) {
			if stamp == "" {
				stamp = journal.FormatTS(clock().UTC())
			}
			return stamp, true
		}
	}
	return "", false
}

func correctionTimestamp(raw json.RawMessage) string {
	var stamp string
	if json.Unmarshal(raw, &stamp) == nil {
		return stamp
	}
	return ""
}

func correctionContentText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return acpwire.ContentText(raw)
}

func correctionTagInText(text string) string {
	return acpwire.CorrectionTag(text)
}

func correctionFrameSignature(frame string) (string, string) {
	return acpwire.SteerFrameSignature(frame)
}

func (a *Agent) sessionCorrectionHeld(runID, frame string) (string, bool) {
	host := a.runHost(runID)
	sessionID := a.capturedID(runID)
	if host == "" || sessionID == "" {
		return "", false
	}
	tag, text := correctionFrameSignature(frame)
	return a.sessionCorrectionHeldCached(runID, host, sessionID, a.sessionTreeRoots(), tag, text)
}

// sessionCorrectionHeldCached avoids re-reading an unchanged transcript on
// every 100 ms steer tick. A file identity, size, or mtime change invalidates
// the entry; each correction keeps its own cached reading.
func (a *Agent) sessionCorrectionHeldCached(runID, host, sessionID string, roots sessiontree.Roots, tag, text string) (string, bool) {
	path, reason := sessiontree.TranscriptPath(host, sessionID, roots)
	if reason != "" {
		return "", false
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	key := correctionHeldCacheKey{runID: runID, tag: tag, text: text}
	a.correctionHeldMu.Lock()
	entry, ok := a.correctionHeld[key]
	if ok && entry.path == path && sameCorrectionFile(entry.info, info) {
		a.correctionHeldMu.Unlock()
		return entry.stamp, entry.held
	}
	a.correctionHeldMu.Unlock()

	read := a.readFile
	if read == nil {
		read = os.ReadFile
	}
	raw, err := read(path)
	if err != nil {
		return "", false
	}
	clock := a.Now
	if clock == nil {
		clock = time.Now
	}
	stamp, held := sessionCorrectionHeldBytes(raw, tag, text, clock)
	a.correctionHeldMu.Lock()
	if a.correctionHeld == nil {
		a.correctionHeld = map[correctionHeldCacheKey]correctionHeldCacheEntry{}
	}
	a.correctionHeld[key] = correctionHeldCacheEntry{path: path, info: info, stamp: stamp, held: held}
	a.correctionHeldMu.Unlock()
	return stamp, held
}

func sameCorrectionFile(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) &&
		before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

// steerTerminalSignal picks the signal that closed one written steer frame
// (SPEC-057 ### CDT-888 AC1): the delivery witness and the host's answer to the
// frame's request id are the two ways this transport proves the session took a
// prompt, and the EARLIER stamp is the terminal one. A successful answer and a
// witness agree on the close, so the witness stamp rides it; a host error answer
// that landed before the witness closes the pair failed with the host's message,
// and one that landed after it changes nothing.
//
// Both stamps are the journal's canonical UTC RFC3339 shape, so the order is a
// string compare. An equal second reads as the witness: a session that printed
// the correction took it, and AC1's rule is that a received correction never
// closes failed.
func steerTerminalSignal(answerAt, answerErr, witness string) (injectedAt, failedErr string) {
	if witness != "" && (answerAt == "" || witness <= answerAt) {
		return witness, ""
	}
	if answerErr != "" {
		return "", answerErr
	}
	return answerAt, ""
}

// journalProgress moves the run's in-memory output stamp to the capture's newest
// reading and journals it as a `run_progress` row at the coalesced cadence
// (SPEC-062 AC3): one row per run per `cadence`, an immediate row on the tick the
// quiet/active reading flips, and no row in between. The reading is returned as
// the newest time this supervision has journaled, so the caller's "has it
// advanced" test is the journal's, not the capture's.
//
// The row is the reading and nothing else: it is run_progress, never a
// heartbeat, so it carries no liveness and spends no stall limit
// (SPEC-044 CDT-671 AC2). The in-memory stamp is what every reading judges —
// the journaled row lags it by up to one cadence, and the instants the readings
// fire at do not move (the run's LiveStamps seam, livestamps.go).
//
// An empty reading — no capture, nothing seen yet — journals nothing, so the
// journal never carries a guessed time. A failed write is never a new failure
// mode for the run: the reading returns unchanged and the next tick retries it,
// the way the session row does. Its death is surfaced on the diagnostics channel
// (SPEC-044 CDT-824 AC3) — a store whose events CHECK refuses run_progress killed
// this signal silently from 2026-11-19 to 2026-12-13.
func (a *Agent) journalProgress(ctx context.Context, m *run.Machine, token int64,
	runID, journaled string, live *liveRun, cadence time.Duration) string {
	ts := a.capturedOutputTS(runID)
	at := nowOr(a.Now)
	flipped := live.observe(ts, cadence, at)
	live.publish(runID, at)
	if ts == "" || ts == journaled {
		return journaled
	}
	if !live.progressRowDue(cadence, at, flipped) {
		return journaled
	}
	if err := m.Progress(ctx, a.owner(), token, ts); err != nil {
		a.noteProgressRefusal(runID, err)
		return journaled
	}
	live.noteProgressRow(ts, at)
	return ts
}

// beatRun keeps the run's lease live and journals the liveness row at its
// coalesced cadence (SPEC-062 AC3): the in-memory heartbeat stamp and the lease
// move on every beat, the `heartbeat` row only when its cadence is due (and on
// the loop's first beat, the row a supervisor's liveness has always opened with).
//
// The refusals are Heartbeat's, unchanged: a lease that moved answers
// ErrStaleToken and the supervision exits on the named cause.
func (a *Agent) beatRun(ctx context.Context, m *run.Machine, token int64, runID string,
	live *liveRun, cadence time.Duration) error {
	at := nowOr(a.Now)
	live.beat(at)
	live.publish(runID, at)
	if live.heartbeatRowDue(cadence, at) {
		if err := m.Heartbeat(ctx, a.owner(), token); err != nil {
			return err
		}
		live.noteHeartbeatRow(at)
		return nil
	}
	return m.Beat(ctx, a.owner(), token)
}

// noteProgressRefusal surfaces a refused progress write, keyed to change: the
// loop asks every poll tick, and a store that refuses the kind refuses every
// one of them. One note per distinct refusal, never one per 100 ms tick
// (SPEC-044 CDT-824 AC3). The note is the whole remedy — the reading stays
// unchanged so the next tick retries, and a refused progress row is never a run
// failure (CDT-671 AC2's rule stands).
func (a *Agent) noteProgressRefusal(runID string, err error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	rec, ok := a.runRunners[runID]
	if !ok || rec.progressNote == err.Error() {
		// A run this process does not supervise has no registration to key the
		// note on, and the same refusal already stands noted.
		return
	}
	rec.progressNote = err.Error()
	a.runRunners[runID] = rec
	out := a.Diagnostics
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, "agent: progress write refused for %s: %v\n", runID, err)
}

// journalSessionID journals the session id the runner's capture holds —
// once per attempt (SPEC-044 CDT-661 AC1): the intent row and its outcome
// row, both carrying the id and the attempt number, keyed
// "agent:session:<run>#<attempt>" under the live token. A crash between the
// two back-to-back appends leaves the one pending intent the reconciler
// closes from the row's own payload (control-plane/reconcile § effects), and
// the takeover reads the id from either row.
//
// It answers the id it journaled, and "" for the poll loop to retry on the
// next tick: no capture, no id yet, and a failed write (the idempotency key
// replays the intent safely) are never a new failure mode for the run — the
// adoption fallback covers a run whose host never named an id.
func (a *Agent) journalSessionID(ctx context.Context, m *run.Machine, token int64,
	runID string) string {
	id := a.capturedID(runID)
	if id == "" {
		return ""
	}
	st, err := m.State(ctx)
	if err != nil {
		return ""
	}
	attempt := countEffects(st, EffectStart)
	if attempt < 1 {
		return ""
	}
	payload := map[string]any{"session_id": id, "attempt": attempt}
	key := fmt.Sprintf("agent:session:%s#%d", runID, attempt)
	seq, _, err := m.Intent(ctx, a.owner(), token, key, EffectSession, payload)
	if err != nil {
		return ""
	}
	if _, err := m.Outcome(ctx, a.owner(), token, seq, EffectSession, payload); err != nil {
		return ""
	}
	return id
}

// journalHostVersionUnverified records an unverified launch probe once per run.
// The durable key makes retries and takeover re-spawns idempotent; a verified
// or non-probed host writes nothing and never changes run state.
func (a *Agent) journalHostVersionUnverified(ctx context.Context, m *run.Machine,
	token int64, req StartRequest) error {
	if req.HostVersionUnverified == "" {
		return nil
	}
	return m.RepairKeyed(ctx, a.owner(), token, req.RunID, req.HostVersionUnverified,
		"host_version_unverified", "repair:host_version_unverified:"+req.RunID)
}

// deliverHandshake writes the client handshake frames on the child's stdin,
// journaled intent-then-outcome under the live lease token (SPEC-044
// CDT-679 AC1, the CDT-661/CDT-665 side-effect pattern). The frames come from
// the host's spec through HandshakeFrames: the agent writes them and never
// builds one.
//
// The pair is keyed to the attempt that spawned the child, so a takeover
// re-spawn — a fresh ACP agent, which needs its own handshake — writes its own
// frames and journals its own pair under the next attempt's key: the handshake
// rides every spawn, and no spawn re-performs a pair for a child that is gone.
//
// A crash between the two appends leaves the one pending intent the reconciler
// cannot re-prove: the frames went to the stdin of a child that died with them,
// and the re-spawn performs no replay. The row is self-evidencing instead — the
// reconciler adopts it from its own payload and the run keeps running
// (control-plane/reconcile § effects, the CDT-661 AC1 rule for agent.session).
//
// A frame the child never read is the closed row with delivered false: the
// exit path names the run's cause (the handshake halt, AC3), so the write
// error is a record here, never a second failure mode.
func (a *Agent) deliverHandshake(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, hs *handshake) error {
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	attempt := countEffects(st, EffectStart)
	if attempt < 1 {
		attempt = 1
	}
	key := fmt.Sprintf("agent:handshake:%s#%d", runID, attempt)
	seq, _, err := m.Intent(ctx, a.owner(), token, key, EffectHandshake,
		map[string]any{"attempt": attempt, "cwd": hs.dir})
	if err != nil {
		return err
	}
	frames := hs.frames(hs.dir)
	writeErr := a.writeFrames(runID, proc, frames)
	outcome := map[string]any{"delivered": writeErr == nil, "attempt": attempt,
		"frames": len(frames)}
	if writeErr != nil {
		outcome["error"] = writeErr.Error()
	}
	if _, err := m.Outcome(ctx, a.owner(), token, seq, EffectHandshake, outcome); err != nil {
		return err
	}
	return nil
}

// handshakeHaltCause names why a client handshake cannot complete, and ""
// while it can still land (SPEC-044 CDT-679 AC3): the host answered the
// session request with a JSON-RPC error, or the bounded wait for the
// captured session id ran out with nothing captured. The bound is the run's
// session-id bound — the per-host fresh-start bound on a `session/new` start,
// the AC1 reload bound on a `session/load` reload (SPEC-044 ### CDT-889 AC1),
// the same host answer both the premise and this halt wait for. The id is the
// capture's reading as well as the loop's: an id the host named is an open
// session, whatever this tick journaled.
//
// The refusal detail names the session frame the route sent (SPEC-044
// CDT-807 AC1): a refused `session/load` names `session/load`, never
// `session/new`. The capture reads that refusal by the id its own route sent,
// so the two frames cannot be confused.
func (a *Agent) handshakeHaltCause(runID string, hs *handshake, sessionID string,
	proc Process) string {
	if sessionID != "" || a.capturedID(runID) != "" {
		return ""
	}
	if src, ok := a.runRunner(runID).(HandshakeSource); ok {
		if msg := src.HandshakeError(); msg != "" {
			return fmt.Sprintf("the host's %s response carries a "+
				"JSON-RPC error frame (%s)", a.handshakeFrameName(runID), msg)
		}
	}
	if !hs.since.IsZero() {
		anchor := a.sessionIDAnchor(runID, hs.since)
		if wait := a.sessionIDWait(runID); nowOr(a.Now).Sub(anchor) >= wait {
			cause := handshakeTimeoutCause(proc)
			if hs.loadsSession() {
				// The reload's halt names the reload bound it expired
				// (SPEC-044 ### CDT-889 AC1) — the number the operator and the
				// CDT-860 ladder both read.
				return fmt.Sprintf("no captured session id within the reload bound %s: "+
					"%s (the host never answered the %s frame)", wait, cause, sessionLoadFrameName)
			}
			return fmt.Sprintf("no captured session id within %s: %s "+
				"(the host never answered the client handshake)", wait, cause)
		}
	}
	return ""
}

// handshakeTimeoutCause names the observed cause of a handshake wait that ran
// out of bound, from the closed reading set (SPEC-080 CDT-962 AC4): process
// exited (status), no output, or output but no session id. "Output" spans both
// child streams (stdout and stderr), so a stderr line that landed is never
// reported as no output.
func handshakeTimeoutCause(proc Process) string {
	readings := readingsOf(proc)
	switch {
	case readings.Exited:
		return fmt.Sprintf("process exited (%d)", readings.ExitCode)
	case readings.StdoutBytes == 0 && readings.StderrBytes == 0:
		return "no output from the child"
	default:
		return "output landed but no session id was captured"
	}
}

// haltHandshake stops the child and lands the run in the named halt
// halted:handshake_failed (SPEC-044 CDT-679 AC3): an ACP child that never
// opened its session idles forever, so the run gets a name instead of riding
// on. The machine call presents the live lease token, so a supervisor whose
// lease moved writes nothing and leaves the run to its real owner.
func (a *Agent) haltHandshake(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, cause string, ad *admission) error {
	diagErr := a.recordHandshakeDiagnostics(ctx, m, token, runID, proc)
	a.stopQuiet(runID, proc, DefaultGrace)
	// The slot goes back before the halt row: the queue's rows are
	// side-effect rows, legal from running only (SPEC-044 CDT-721-C4).
	a.freeSlot(ctx, ad)
	if err := m.Halt(ctx, a.owner(), token, run.ReasonHandshakeFailed, cause); err != nil {
		return fmt.Errorf("%w: %s (halt refused: %w)", ErrHandshakeFailed, cause, err)
	}
	a.removeRunFilesOwned(runID, proc)
	if diagErr != nil {
		return fmt.Errorf("%w: %s (diagnostics refused: %w)", ErrHandshakeFailed, cause, diagErr)
	}
	return fmt.Errorf("%w: %s", ErrHandshakeFailed, cause)
}

// handshakeDiagTarget is the repair row target of one failed handshake
// attempt's bounded child reading (SPEC-080 CDT-962 AC4).
const handshakeDiagTarget = "handshake:diagnostics"

// handshakeDiagObservation is the structured reading one failed handshake
// attempt records in its repair row: what the child's two streams carried, the
// total stdout bytes, and its exit reading (SPEC-080 CDT-962 AC4). No model
// output is parsed and no model-specific string is matched.
type handshakeDiagObservation struct {
	Attempt int `json:"attempt"`
	ProcessReadings
}

// recordHandshakeDiagnostics journals one repair row for a failed handshake
// attempt (SPEC-080 CDT-962 AC4), keyed to the attempt so it lands once. The
// reading is taken before the child is stopped, so the tails and the exit
// reading are what the host did during the handshake wait.
func (a *Agent) recordHandshakeDiagnostics(ctx context.Context, m *run.Machine,
	token int64, runID string, proc Process) error {
	readings := readingsOf(proc)
	attempt := 1
	if st, err := m.State(ctx); err == nil && st != nil {
		if n := countEffects(st, EffectStart); n > 0 {
			attempt = n
		}
	}
	raw, err := json.Marshal(handshakeDiagObservation{
		Attempt: attempt, ProcessReadings: readings,
	})
	if err != nil {
		return err
	}
	key := fmt.Sprintf("repair:handshake_diagnostics:%s#%d", runID, attempt)
	return m.RepairKeyed(ctx, a.owner(), token, handshakeDiagTarget, string(raw),
		"handshake failed: recorded the child's bounded output and exit readings", key)
}

// haltPremise stops the child and lands the run in the named halt
// halted:premise_undelivered (SPEC-044 CDT-671 AC1). It runs after the
// undelivered premise pair has closed, so the record stands and only the
// ride-on ends: a session that never took its premise never started work, and
// the run gets a name instead of looking healthy forever. The machine call
// presents the live lease token, so a supervisor whose lease moved writes
// nothing and leaves the run to its real owner.
func (a *Agent) haltPremise(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, cause string, ad *admission) error {
	a.stopQuiet(runID, proc, DefaultGrace)
	// The slot goes back before the halt row: the queue's rows are
	// side-effect rows, legal from running only (SPEC-044 CDT-721-C4).
	a.freeSlot(ctx, ad)
	if err := m.Halt(ctx, a.owner(), token, run.ReasonPremiseUndelivered, cause); err != nil {
		return fmt.Errorf("%w: %s (halt refused: %w)", ErrPremiseUndelivered, cause, err)
	}
	a.removeRunFilesOwned(runID, proc)
	return fmt.Errorf("%w: %s", ErrPremiseUndelivered, cause)
}

// completionBannerRE is the plugin's success banner, the contract
// skills/orchestrate/steps/12-wrap.md § Print fixes: the line is exactly
// "Orchestration complete for <ISSUE-ID>" — the fixed words, one space, the
// issue id, and nothing else on the line. The capture group is that id.
// It is the grammar CompletionBanner matches, the one copy in the plane.
var completionBannerRE = regexp.MustCompile(`^Orchestration complete for (\S+)$`)

// CompletionBanner answers the banner line of a captured session tail
// (CDT-690 AC2): the newest tail line that is the plugin's banner, and whose
// issue id equals this run's ticket, and false when the tail carries none. The
// scan is bounded by the tail the capture retains — the agent never reads a
// transcript.
//
// SPEC-044 CDT-805 AC1 amends the CDT-690 AC2 rule that "the issue id the banner
// names is not compared with the run's ticket": that non-comparison is the
// CDT-805 defect. The id IS compared, with the run's ticket (st.Ticket), and the
// line is matched whole — a banner that names another ticket, quoted, echoed, or
// summarised anywhere in this session's visible text, completes nothing. A run
// with no ticket has no banner: the words alone are never the signal.
//
// It is exported as the plane's one banner grammar: the chief's finished-workflow
// reading (SPEC-044 ### CDT-859 AC3b) matches the same grammar over the session's
// transcript, so the two close legs never carry two regexes.
func CompletionBanner(tail []string, ticket string) (string, bool) {
	if ticket == "" {
		return "", false
	}
	for i := len(tail) - 1; i >= 0; i-- {
		line := strings.TrimSpace(tail[i])
		if m := completionBannerRE.FindStringSubmatch(line); m != nil && m[1] == ticket {
			return line, true
		}
	}
	return "", false
}

// originMasterRef is the ref the shipped close leg reads: the remote-tracking
// ref the release push moves (SPEC-044 CDT-826 AC1). The plugin's fold lands on
// local master first, so the local ref is not the release: reading it closed
// CDT-816's run mid-release, on a commit no tag, push, CI run, or Linear close
// had followed.
const originMasterRef = "origin/master"

// masterLogDepth bounds the master log the shipped close leg reads — the
// recent fold history a shipped ticket's commit rides in. The bound keeps the
// poll tick's reading cheap on a long-lived repository.
const masterLogDepth = 500

// masterCommitTimeout bounds one master log read: a git read that hangs is a
// missing reading, never a hung supervision tick.
const masterCommitTimeout = 3 * time.Second

// commitLineRE is one line of the log the shipped close leg reads: the subject
// git's %s writes, with the committer date git's %cI glues to its end — strict
// ISO 8601 with the offset (SPEC-044 CDT-826 AC1's format). The subject group is
// greedy, so a subject that carries a date names its own, and the tail is the
// commit's.
var commitLineRE = regexp.MustCompile(
	`^(.*)(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:Z|[+-]\d{2}:\d{2}))$`)

// masterCommitForTicket answers the newest commit on origin/master whose subject
// names the ticket, its sha, and that commit's committer date (SPEC-044 CDT-826
// AC1, which supersedes the CDT-812 AC1b read of local master). The id is
// untrusted text, so it passes the ticketRE guard first and is matched on a word
// boundary — the CDT-805 ticket-comparison lesson: CDT-717 must not match
// CDT-7171.
//
// The read is `git -C $MROOT log --format=%H%x09%s%cI` over origin/master,
// bounded to masterLogDepth commits, newest first, so the first match is the
// newest released fold that names the ticket. Every failure is no commit: no
// repository, no origin/master (no remote, a fresh clone), an empty ref, a git
// refusal, a timeout, an unsafe ticket, a line whose tail names no committer
// date. The leg that reads no commit completes nothing, so a failed read is the
// fail-closed shape.
func masterCommitForTicket(ticket string) (sha, date string, ok bool) {
	if ticket == "" || !ticketRE.MatchString(ticket) {
		return "", "", false
	}
	mroot, err := journal.MROOT()
	if err != nil {
		return "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), masterCommitTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", mroot, "log",
		"--format=%H%x09%s%cI", "-n", strconv.Itoa(masterLogDepth), originMasterRef).Output()
	if err != nil {
		return "", "", false
	}
	named := regexp.MustCompile(`\b` + regexp.QuoteMeta(ticket) + `\b`)
	for _, line := range strings.Split(string(out), "\n") {
		lineSha, rest, cut := strings.Cut(line, "\t")
		if !cut || strings.TrimSpace(lineSha) == "" {
			continue
		}
		m := commitLineRE.FindStringSubmatch(rest)
		if m == nil {
			continue
		}
		if named.MatchString(m[1]) {
			return strings.TrimSpace(lineSha), m[2], true
		}
	}
	return "", "", false
}

// turnEndClosesRelease reports whether the capture's ended-turn stamp belongs to
// the turn that shipped the ticket (SPEC-044 CDT-826 AC2): it stands at or after
// both the terminal ship card's stamp and the matched commit's committer date.
// A turn end that arrived before the ship card, or before the release commit
// was written, closes nothing — the CDT-816 sticky latch is gone. Stamps are
// second-granularity (the CDT-814 lesson), so a tie counts as after: within one
// second the order is unknowable and every signal stands. An unparseable stamp
// on any side fails closed.
func turnEndClosesRelease(turnEndTS, cardTS, commitTS string) bool {
	turn, err := journal.ParseTS(turnEndTS)
	if err != nil {
		return false
	}
	card, err := journal.ParseTS(cardTS)
	if err != nil {
		return false
	}
	commit, err := time.Parse(time.RFC3339, commitTS)
	if err != nil {
		return false
	}
	return !turn.Before(card) && !turn.Before(commit.UTC())
}

// shippedEvidence is the run_completed result.matched text of the shipped close
// leg: the card it matched, named by its ticket, gate, verdict, and stamp
// (SPEC-044 CDT-812 AC1). The keys of the row are stable, so the board reads
// the signal, the card, and the commit from it.
func shippedEvidence(ticket string, card shipCard) string {
	return fmt.Sprintf("the terminal autopilot card of ticket %s is a ship "+
		"(terminal autopilot card) gate=%s decision=%s ts=%s",
		ticket, card.gate, card.decision, card.ts)
}

// completeRun closes a running run on a signal the plugin wrote: the slot goes
// back, the run_completed row lands, and only then the host process and the run
// files go (CDT-690 AC1's close order). The row lands before the process is
// touched, so a completion the machine refuses touches nothing: the answer is
// false and the next tick's guard reads the state the refusal left.
//
// The slot goes back before the completion because m.Complete releases the
// lease in the same transaction, and a Release after it would fail the fencing
// check (SPEC-044 CDT-721-C4).
func (a *Agent) completeRun(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, ad *admission, result map[string]any) bool {
	a.freeSlot(ctx, ad)
	if err := m.Complete(ctx, a.owner(), token, result, nil); err != nil {
		// The refusal says the state moved under this supervisor — the stop
		// verb closed the run, a halt landed, the lease moved. Nothing is
		// touched: the next tick's guard reads the state and writes nothing,
		// and an end signal the capture still holds is retried.
		return false
	}
	// The record stands; now the host process goes, which is the other half of
	// AC1. The child's exit lands in runnerExit, and its guard leaves a
	// completed run alone — this path returns first.
	a.stopQuiet(runID, proc, DefaultGrace)
	a.removeRunFilesOwned(runID, proc)
	return true
}

// workflowEnd reads the signals that end a Chief-routed workflow
// (CDT-690 AC1/AC2/AC3) on the supervision poll tick, beside the progress
// reading: the plugin's success banner in this run's own captured session tail
// (SPEC-044 CDT-805 AC3 — the tail of the run's own runner, never a field a
// later start re-points), the terminal decision-card of the run's ticket, and
// the machine-readable ship the CDT-812 leg reads (the ship card, the ticket's
// commit released on origin/master, and the session's ended turn stamped after
// both — SPEC-044 CDT-826).
// It answers done=true when the supervision ends, with the error the
// supervision returns. The card halt is
// the exception since SPEC-044 CDT-731: it parks the run and the supervision
// stays resident, so the card leg answers done=false once the halt landed —
// and done=true only when the halt was refused. From the parked state the
// card leg re-reads the terminal card every tick (SPEC-044 CDT-751 AC2): a
// halt still standing keeps the park (AC4), and a halt a later card
// superseded resumes the run and answers done=false — the next tick reads
// against the resume row's fresh boundary. The clear never completes the run
// in the same tick: the banner leg stays a running-state leg, so a banner
// the capture holds from the parked stretch is read against the fresh
// boundary like any other end signal.
//
// consumed is the loop's park memory (SPEC-044 CDT-814 AC2): the halt leg's
// running-state read skips the card the loop's own park consumed, so the
// correction's resume reaches running inside the card's own second, and a card
// the resumed attempt writes after it still parks. The parked run's clear read
// passes no memory — the halt still standing is the park keeping its question
// (CDT-751 AC4).
//
// A steerable host does not exit after its turn — Grok idles in ACP stdio mode
// and omp in RPC mode — so runnerExit never fires for a run that finished.
// No leg is a timeout: each needs a signal the plugin or the host writes, and
// each journals its row before it touches the process (completeRun).
//
// The guard is runnerExit's guard set. The run must stand running: a stop in
// flight is the stop verb's close, a terminal run is closed, and a named halt
// is the close the halt already made — except the park (CDT-731), whose
// supervision stays resident: the parked run's card read is the leg's third
// signal. Nothing here runs on a claimed run.
func (a *Agent) workflowEnd(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, ad *admission, consumed *parkConsumed) (bool, error) {
	st, err := m.State(ctx)
	if err != nil {
		// A replay failure is not a new failure mode for the run: the next tick
		// reads the state again, the way the progress reading does.
		return false, nil
	}
	if st.IsTerminal() || pendingEffect(st, EffectStop) {
		return false, nil
	}
	if st.IsParkedWorkflow() {
		// The park's clear leg (SPEC-044 CDT-751 AC2): the parked run's
		// terminal card is re-read every tick from the state that parks —
		// heartbeats and progress never un-park, only this read moves the
		// state. A halt still standing is the park keeping its question
		// (AC4): no second halt row lands behind the re-read. A superseded
		// halt resumes the run (one run_resumed row, budget 0, reason
		// workflow_halt — CDT-731 AC3's closed vocabulary), and the host
		// session, its run files, and the held slot carry through.
		link := NewCardLink(st)
		if _, _, ok := terminalHaltCard(st.Ticket, st.AttemptTS, nil, link); ok {
			// The halt's enforcement point (SPEC-044 ### CDT-854 AC2) waits for
			// turn_ended: a working turn keeps its slot and sends no cancel. Once
			// ended, the permission ask is refused or the turn cancelled; the
			// runner stays alive so the operator's correction resumes this session.
			if !a.workingTurn(runID) {
				a.freeSlot(ctx, ad)
			}
			a.stopParkedToolCall(runID, proc, parkedHaltTS(st))
			return false, nil
		}
		if err := m.Resume(ctx, a.owner(), token); err != nil {
			// A refusal says the state moved under this supervisor — the
			// operator stop closed the run or the lease moved. Nothing is
			// forced and nothing is retried here: the next tick's guards
			// read the state and act on what stands.
			return false, nil
		}
		if ad != nil {
			proceed, err := a.admit(ctx, m, ad)
			if err != nil {
				return false, err
			}
			if !proceed {
				return false, nil
			}
		}
		return false, nil
	}
	if st.IsParkedAsk() {
		// The ask park (SPEC-059 ### CDT-883 AC1/AC4): the session's question is
		// the run's own open door, and it stays open — nothing here cancels the
		// turn, refuses a call, or closes a file. A terminal halt card that lands
		// while the question is parked composes with it: the halt row lands, the
		// park moves to the card, and the ask stays unanswered at the transport
		// (the capture's turn-cancel leg is shut while an ask is open), so the
		// operator's answer still injects on the same session. No card stands:
		// the park keeps its question, and the answer is the run's only resume.
		link := NewCardLink(st)
		if halt, at, ok := terminalHaltCard(st.Ticket, st.AttemptTS, consumed, link); ok {
			if err := a.haltWorkflow(ctx, m, token, runID, st.Ticket, halt); err != nil {
				return true, err
			}
			consumed.note(at.path, at.index)
			return false, nil
		}
		return false, nil
	}
	if st.Status != journal.StatusRunning {
		return false, nil
	}
	// The provenance reading the two card legs share (SPEC-044 ### CDT-854 AC1):
	// the run's own `agent.steer` intent rows and its `run_halted` rows, off the
	// replayed state this tick already read. An operator/actor card the journal
	// cannot link moves nothing on either leg.
	link := NewCardLink(st)
	// The halt card is read first, so a run whose session both halted and
	// printed a banner on the same tick lands on the halt (AC3). The read is
	// scoped to this attempt: a card the previous attempt wrote halts nothing
	// (SPEC-044 CDT-719 AC1), and neither does the card this loop's own park
	// consumed (SPEC-044 CDT-814 AC2 — the correction's resume reaches running
	// inside that card's second).
	if halt, at, ok := terminalHaltCard(st.Ticket, st.AttemptTS, consumed, link); ok {
		if err := a.haltWorkflow(ctx, m, token, runID, st.Ticket, halt); err != nil {
			return true, err
		}
		// The park landed on this card, so it is the card the run's halt row
		// stands on: the next attempt this loop supervises reads it as the
		// prior attempt's verdict (SPEC-044 CDT-814 AC2).
		consumed.note(at.path, at.index)
		// The halt landed and the run parks (SPEC-044 CDT-731 AC1): the
		// session stays alive beside the halted state, so the supervision
		// loop stays resident and keeps ticking from it — heartbeats, the
		// progress reading, and the fold the parked rows ride. The close
		// belongs to the operator stop or the operator's correction, never
		// to this leg.
		return false, nil
	}
	// The ask park leg (SPEC-059 ### CDT-883 AC1): the session asked its operator
	// a question and the host left the tool call open waiting for the answer, so
	// the run parks on the question — the row carries the text, every option
	// label, and the request binding the answer must echo. The session, the run
	// files, and the host slot all stay (the park holds D8's slot the way the
	// card park does), the supervision stays resident, and the turn is NOT
	// cancelled: no `session/cancel` frame leaves this leg, so the operator's
	// answer arrives as that tool call's result on the same session (AC2). The
	// halt card is read first, so a session that both halted and asked on the
	// same tick lands on the card, the order the halt leg already states.
	ask, asked := a.capturedAsk(runID)
	if !asked {
		a.clearAskAnswered(runID)
	} else if a.askAnswerQueued(runID, ask.RequestID, st) {
		// The operator answered: the steer verb marked the request id before it
		// resumed the run, and the pair's intent row stands until the host
		// witnesses the frame. The turn is continuing with that answer as its
		// tool result, so the run keeps running and no second ask halt lands
		// (AC2 — the answered halt leaves the open set).
		return false, nil
	} else {
		if err := a.haltAsk(ctx, m, token, st.Ticket, ask); err != nil {
			return true, err
		}
		// The park landed: like the card park, the supervision stays resident
		// beside the halted state and the turn stays open.
		return false, nil
	}
	line, ok := CompletionBanner(a.capturedTail(runID), st.Ticket)
	if ok {
		result := map[string]any{"exit_code": 0, "signal": "banner", "matched": line}
		// No correction stays open across a terminal row (SPEC-057 CDT-855-C1
		// AC6): its outcome lands before the banner's run_completed.
		if err := a.closeOpenSteers(ctx, m, token, runID); err != nil {
			return false, nil
		}
		if !a.completeRun(ctx, m, token, runID, proc, ad, result) {
			return false, nil
		}
		return true, nil
	}
	// The shipped leg (SPEC-044 CDT-812 AC1, amended by CDT-826): the ticket's
	// terminal card is a ship, a commit naming the ticket is released on
	// origin/master, and the session's current turn has ended — its end stamped
	// at or after both the ship card and that commit. All of it stands on this
	// tick — a missing card, a halt terminal card, no released commit, and a turn
	// that never ends or ended before the release complete nothing, and no timer
	// joins the set (the CDT-690 AC2 no-timeout rule). The banner leg above is
	// unchanged and stays first in reading order after the halt leg, so a session
	// that shipped and printed its banner journals the banner's signal.
	card, ok := terminalShipCard(st.Ticket, st.AttemptTS, link)
	if !ok {
		a.noteLegStop(runID, legStopShipCard)
		return false, nil
	}
	if !a.capturedTurnEnd(runID) {
		a.noteLegStop(runID, legStopTurn)
		return false, nil
	}
	sha, commitTS, ok := masterCommitForTicket(st.Ticket)
	if !ok {
		a.noteLegStop(runID, legStopCommit)
		return false, nil
	}
	// The signals are one release, not three facts from three moments: the ended
	// turn that closes the run is the turn the release happened in, so a latch
	// from an earlier turn — the CDT-816 shape — closes nothing.
	if !turnEndClosesRelease(a.capturedTurnEndTS(runID), card.ts, commitTS) {
		a.noteLegStop(runID, legStopTurn)
		return false, nil
	}
	a.noteLegStop(runID, legStopAll)
	result := map[string]any{"exit_code": 0, "signal": "shipped",
		"matched": shippedEvidence(st.Ticket, card), "commit": sha}
	if err := a.closeOpenSteers(ctx, m, token, runID); err != nil {
		return false, nil
	}
	if !a.completeRun(ctx, m, token, runID, proc, ad, result) {
		return false, nil
	}
	return true, nil
}

// The shipped close leg reads its signals in order and stops at the first that
// does not stand. legStop names where it stopped on the tick that last asked,
// and legStopAll is the leg standing on all of them — the close is then the
// machine's to refuse and the run's terminal row carries that (SPEC-044 CDT-823
// AC3). A leg that refuses is silent, and a driver debugging a run that will not
// close reads heartbeats and nothing else; this reading names the signal that
// refused, so the run explains itself. An ended turn that predates the ship card
// or the released commit is an ended turn that does not stand (CDT-826 AC2).
//
// The reading is in-process and journaled nowhere. The kind that would carry it
// (run_progress) is refused by the events CHECK of the record store this install
// created, and every write there dies silently (SPEC-044 CDT-823's verified
// constraint, CDT-824): a missing-signal reading whose write is refused names
// nothing, so this one travels the status verb the run's own supervision answers
// through, which touches no store at all.
const (
	legStopShipCard = "ship card"
	legStopTurn     = "ended turn"
	legStopCommit   = "master commit"
	legStopAll      = ""
)

// noteLegStop stores where the leg stopped for one run and counts the change. The
// store is keyed to change: a signal that stays missing across the loop's 100 ms
// ticks costs one note, never one per tick. A run with no registration (a verb
// that runs outside a supervision) notes nothing.
func (a *Agent) noteLegStop(runID, stop string) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	rec, ok := a.runRunners[runID]
	if !ok || rec.legStop == stop {
		return
	}
	rec.legStop = stop
	rec.legStopChanges++
	a.runRunners[runID] = rec
}

// legStopOf is one run's last shipped-leg stop, how many times it changed, and
// whether this process supervises the run that computes it. A run this agent does
// not supervise answers ok=false: the reading belongs to the supervision that
// reads the leg, and no surface reports a guessed answer for a run it never
// watched (SPEC-044 CDT-823 AC3).
func (a *Agent) legStopOf(runID string) (string, int, bool) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	rec, ok := a.runRunners[runID]
	if !ok {
		return "", 0, false
	}
	return rec.legStop, rec.legStopChanges, true
}

// haltWorkflow lands the run in the named halt halted:workflow_halt
// (CDT-690 AC3) and parks it there (SPEC-044 CDT-731 AC1): the row is the
// question the card asked, so the host session stays alive beside it — no
// stop, no run-file removal, and the host slot stays held (D8), because the
// session it parks is live and a released slot would let the host admit past
// its cap while parked sessions live. A working host turn defers the halt's
// slot release and cancel enforcement until turn_ended. The close belongs to
// the operator stop or the operator's correction; the slot frees at the run's close.
//
// The row lands before anything else is touched (AC2), and the machine call
// presents the live lease token: a refusal means this supervisor is no longer
// the fenced owner, so it parks nothing — the run's real owner owns it. That
// is the deliberate divergence from haltPremise's stop-then-halt order, which
// stops first because its record was already closed.
func (a *Agent) haltWorkflow(ctx context.Context, m *run.Machine, token int64,
	runID string, ticket string, halt terminalHalt) error {
	cause := workflowHaltCause(ticket, halt)
	var options []run.HaltOption
	if a.workingTurn(runID) {
		options = append(options, run.WithDeferSlotRelease())
	}
	if err := m.Halt(ctx, a.owner(), token, run.ReasonWorkflowHalt, cause, options...); err != nil {
		return fmt.Errorf("%w: %s (halt refused: %w)", ErrWorkflowHalt, cause, err)
	}
	// Parked: the session, the run files, and the host slot stay (D8). The
	// supervision loop keeps ticking from the halted state.
	return nil
}

// haltAsk lands the run in the named halt halted:operator_ask
// (SPEC-059 ### CDT-883 AC1) and parks it there: the row carries the question the
// session asked — every question's text, each option's label and description, and
// the tool-call/request binding the answer must echo — so the Needs-you read
// words the operator's card off the journal alone. The session stays alive beside
// the halt with its turn open: this leg writes no frame of any kind, because the
// tool call is waiting on the answer and a cancel would answer it with
// `mid_turn_abort` (AC4). The slot stays held (D8, the same rule the card park
// holds), and the close belongs to the operator's answer, which rides the
// correction path onto the same session, or to the operator's stop.
//
// The row lands before anything else is touched, and the machine call presents
// the live lease token: a refusal means this supervisor is not the fenced owner,
// so it parks nothing.
func (a *Agent) haltAsk(ctx context.Context, m *run.Machine, token int64,
	ticket string, ask acpwire.AskRequest) error {
	detail, err := acpwire.EncodeAskHaltDetail(ask)
	if err != nil {
		// A question the row cannot carry parks nothing: the run keeps running
		// and asks again on the next tick, the way a halt row that will not land
		// keeps the run live — never a park with no question recorded.
		return fmt.Errorf("%w: ticket %s asked a question the halt row cannot carry: %w",
			ErrOperatorAsk, ticket, err)
	}
	if err := m.Halt(ctx, a.owner(), token, run.ReasonOperatorAsk, detail); err != nil {
		return fmt.Errorf("%w: ticket %s asked %q (halt refused: %w)",
			ErrOperatorAsk, ticket, boundRunes(ask.Questions[0].Question, rationaleBound), err)
	}
	// Parked: the session, its open question, the run files, and the host slot
	// stay. The supervision loop keeps ticking from the halted state.
	return nil
}

// terminalHalt is the terminal card's verdict the halt leg parks a run on:
// the blocking condition it names and the gate and rationale it asked its
// question at (SPEC-044 CDT-731 AC4).
type terminalHalt struct {
	bc        string
	gate      string
	rationale string
}

// rationaleBound is the run_halted detail's bound on the card's free-text
// rationale (SPEC-044 CDT-731 AC4): the row carries the question, not the
// whole card.
const rationaleBound = 240

// workflowHaltCause is the run_halted detail: the BC the halt names, the gate
// the card asked at, and the card's rationale bounded to rationaleBound —
// the question the parked session waits on (SPEC-044 CDT-731 AC4). The keys
// are stable, so the board can word the reading from the row.
func workflowHaltCause(ticket string, halt terminalHalt) string {
	return fmt.Sprintf("the last autopilot card of ticket %s is a halt: bc=%s "+
		"(terminal autopilot card) gate=%s rationale=%s",
		ticket, halt.bc, halt.gate, boundRunes(halt.rationale, rationaleBound))
}

// boundRunes cuts s to at most n runes, so a card rationale past the bound
// never carries more than the row's question needs.
func boundRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// autopilotRelPath is the plugin's decision-card ledger directory under $MROOT
// (SPEC-033 M13). The ledger is plugin-side and skills/autopilot/append-card.sh
// is its only writer: the agent reads the file and never writes one, the
// files-and-CLI-calls boundary of docs/adr/0001 § "The narrow-interface
// boundary", which names this very path among the files the control plane reads.
const autopilotRelPath = ".claude/autopilot"

// ticketRE is the safe ticket-id shape — the pattern append-card.sh enforces on
// its own ticket_id argument for the same reason: the id names a file under
// .claude/autopilot/, so a path separator or a .. segment never reaches one.
var ticketRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// cardPath is the decision-card ledger of one ticket. The project root is the
// seam the run's live-process records already use — journal.MROOT, the
// repository root that anchors every plugin state record (see pidPath) — so the
// agent reads the ledger of the project the run belongs to and derives no path
// of its own. The ticket id is untrusted text that names a file, so it carries
// the same shape guard the card reader applies.
func cardPath(ticket string) (string, error) {
	if !ticketRE.MatchString(ticket) {
		return "", fmt.Errorf("%w: %q must match %s", ErrTicketID, ticket, ticketRE)
	}
	mroot, err := journal.MROOT()
	if err != nil {
		return "", err
	}
	return filepath.Join(mroot, autopilotRelPath, ticket+".jsonl"), nil
}

// cardLedgerPaths is the set of ledgers the halt leg reads (SPEC-044 CDT-731
// AC1): the ticket's own ledger and every nested child ledger the epic walker
// writes beside it — the <ticket>-*.jsonl prefix shape, the
// CDT-716-C3.jsonl-under-CDT-716 shape. The set never widens past the prefix,
// so a neighbouring ticket's ledger — CDT-714 beside CDT-716, whose BC6 card
// the CDT-716-r3 boundary would have read as its own — is never in it.
//
// The order is pinned (SPEC-044 CDT-751 AC5b), not the directory read's
// incidental one: the child ledgers in lexicographic name order, the ticket's
// own ledger last. newerCard's rule — the last card read wins an equal-ts tie —
// then resolves a cross-file tie in favour of the ticket's own file, the
// driver's verdict that answers the child. In-file ties keep append order.
//
// The set is built by ledgerSet, which carries the rules below and names each
// file's on-disk state beside its path so terminalCard reads through the ledger
// memo (SPEC-062 AC2/AC3) instead of parsing the set on every poll tick.
func cardLedgerPaths(ticket string) ([]string, error) {
	set, err := ledgerSet(ticket)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(set))
	for _, f := range set {
		paths = append(paths, f.Path)
	}
	return paths, nil
}

// autopilotCard is the part of a decision-card this reading takes: the
// writer's stamp, the verdict, the blocking condition, and the gate and
// rationale the halt parks the run on (SPEC-044 CDT-731 AC4). SPEC-033 M13's
// frozen key order carries all of them; every other key is data this package
// never reads.
type autopilotCard struct {
	TS                string          `json:"ts"`
	Decision          string          `json:"decision"`
	BlockingCondition json.RawMessage `json:"blocking_condition"`
	Gate              string          `json:"gate"`
	Rationale         string          `json:"rationale"`
	// DecidedBy, Actor, and CorrectionSeq are the SPEC-044 ### CDT-854 AC1
	// provenance fields: the two stamps an operator ruling carries and the
	// seq of the `agent.steer` intent row that links it to a correction the
	// operator really posted. A card written before CDT-854 carries none, and
	// an absent key answers the zero value — no stamp, no link.
	DecidedBy     string `json:"decided_by"`
	Actor         string `json:"actor"`
	CorrectionSeq int64  `json:"correction_seq"`
}

// cardDecisionHalt is the card verdict that ends a run — SPEC-033 M6's guard
// outcome, written by the plugin's writer as decision "halt".
const cardDecisionHalt = "halt"

// cardGateShipChoice is the ship gate the ship-choice cards ask at, and
// cardDecisionProceed and cardDecisionMerge are its two ship verdicts — the
// vocabulary skills/autopilot/append-card.sh writes for a ship ruling. A
// ship-choice card with any other decision is no ship (SPEC-044 CDT-812 AC1a).
const (
	cardGateShipChoice  = "ship-choice"
	cardDecisionProceed = "proceed"
	cardDecisionMerge   = "merge"
)

// terminalCard answers the terminal decision-card of the run's ticket ledger
// set: the newest card at or after the boundary, over the whole set
// (CDT-690 AC3, run-scoped by SPEC-044 CDT-719, widened to the nested child
// ledgers by SPEC-044 CDT-731). The close legs read this one card and each
// asks its own question of it — the halt leg its blocking condition
// (terminalHaltCard), the shipped leg its ship verdict (terminalShipCard).
//
// The set is the ticket's own ledger plus every <ticket>-*.jsonl child ledger
// (cardLedgerPaths) — the epic walker's children write their own cards beside
// the ticket's ledger, and CDT-716-r3 carried three BC6 cards its own-file
// read never saw. The cards of the set merge into one verdict: the newest card
// at or after the boundary is the terminal card, and a later card in any file
// of the set supersedes the earlier one.
//
// The ledgers are the plugin's record: no file, no verdict. A run whose ticket
// is empty, unreadable, malformed as a whole, or outside the safe ticket shape
// reads nothing, and a corrupt line is skipped rather than fatal
// (control-plane/chief/halts.go's torn-last-line rule) — a corrupt line never
// becomes a card of the set. That same rule is what makes a superseded halt
// harmless: an appeal, a reroute, a ship card, or any later card is the
// terminal card, so the run keeps running.
//
// boundary is the run's attempt boundary (journal.State.AttemptTS, the
// run_started row's ts). A card stamped before it is an earlier attempt's
// verdict and moves nothing (CDT-719 AC1), so a retry after a blocking-
// condition halt is not halted by the card that halted the attempt it retries.
// A card stamped at or after it is this attempt's (AC2). Every guard holds per
// card and no card is matched on its run_id: the CDT-716-C3 card the walker's
// own run_id wrote would still have been missed by a run_id match — the writer
// names the file the ticket's id picks.
//
// consumed is the halt leg's memory of the card its park already consumed
// (SPEC-044 CDT-814 AC2), and the read answers for the attempt that memory
// names: a consumed card is that attempt's verdict, so it is skipped beside the
// prior-attempt cards. It is nil for a read that parks nothing — the parked
// run's clear leg (the CDT-751 AC4 read of a halt still standing) keeps its
// card.
//
// link is the SPEC-044 ### CDT-854 AC1 provenance reading of this run: an
// operator/actor card the journal cannot link to an `agent.steer` intent row is
// skipped here, on every leg that reads a card — the halt leg, the ship leg,
// and the clear leg. A run that writes its own operator ruling is worth nothing
// to this reading, and the card it forged does not become the terminal card:
// the newest standing card is.
func terminalCard(ticket, boundary string,
	consumed *parkConsumed, link CardLink) (*autopilotCard, ledgerCard, bool) {
	if ticket == "" || !ticketRE.MatchString(ticket) {
		return nil, ledgerCard{}, false
	}
	set, err := ledgerSet(ticket)
	if err != nil {
		return nil, ledgerCard{}, false
	}
	var terminal *autopilotCard
	var at ledgerCard
	for _, f := range set {
		// The lines come through the ledger memo (SPEC-062 AC2/AC3): a file the
		// plugin has not appended to since the last tick carries the same lines
		// and costs no read and no parse. Each line keeps the position it has in
		// the file, which is the identity the consumed memory keys on (CDT-814).
		for _, cl := range f.cards() {
			card := cl.card
			if fromPriorAttempt(card.TS, boundary) || consumed.holds(f.Path, cl.line) {
				continue
			}
			if !link.CardStands(card.DecidedBy, card.Actor, card.TS, card.CorrectionSeq) {
				continue
			}
			if next := newerCard(terminal, &card); next == &card {
				terminal, at = &card, ledgerCard{path: f.Path, index: cl.line}
			}
		}
	}
	return terminal, at, terminal != nil
}

// terminalHaltCard reports whether the run's terminal card is a halt at a
// named blocking condition, and carries the condition as BC<n> beside the gate
// and rationale the card asked its question at (CDT-690 AC3). A terminal card
// that names no readable blocking condition halts nothing — the CDT-690 guard
// that keeps a malformed card from ending a run. link is the run's provenance
// reading (SPEC-044 ### CDT-854 AC1): an unlinked operator/actor card is no
// card here.
func terminalHaltCard(ticket, boundary string,
	consumed *parkConsumed, link CardLink) (terminalHalt, ledgerCard, bool) {
	card, at, ok := terminalCard(ticket, boundary, consumed, link)
	if !ok || card.Decision != cardDecisionHalt {
		return terminalHalt{}, ledgerCard{}, false
	}
	bc, ok := blockingConditionLabel(card.BlockingCondition)
	if !ok {
		return terminalHalt{}, ledgerCard{}, false
	}
	return terminalHalt{bc: bc, gate: card.Gate, rationale: card.Rationale}, at, true
}

// shipCard is the terminal card read as a ship: the gate it was answered at,
// the ship verdict, and the writer's stamp — the evidence the shipped close leg
// journals beside the matched commit (SPEC-044 CDT-812 AC1a).
type shipCard struct {
	gate     string
	decision string
	ts       string
}

// terminalShipCard reports whether the run's terminal card is a ship: the
// card of the ticket's ledger set that the current attempt wrote last
// (terminalCard) at gate "ship-choice" with decision "proceed" or "merge",
// the vocabulary skills/autopilot/append-card.sh writes for a ship ruling
// (SPEC-044 CDT-812 AC1a). A ledger whose terminal card is a halt answers no
// ship, so the CDT-690 AC3 halt keeps its win; a ship card the operator's BC7
// ruling appended after a halt is exactly the ship this reading answers — when
// the journal links it (SPEC-044 ### CDT-854 AC1: the ship that shipped past
// the CDT-850 halt was an unlinked `decided_by: operator` card this reading
// now refuses).
func terminalShipCard(ticket, boundary string, link CardLink) (shipCard, bool) {
	card, _, ok := terminalCard(ticket, boundary, nil, link)
	if !ok || card.Gate != cardGateShipChoice {
		return shipCard{}, false
	}
	if card.Decision != cardDecisionProceed && card.Decision != cardDecisionMerge {
		return shipCard{}, false
	}
	return shipCard{gate: card.Gate, decision: card.Decision, ts: card.TS}, true
}

// ledgerCard is one card's position in the decision-card ledger set: the ledger
// file and the card's 0-based line in it. The ledger is append-only
// (SPEC-033 M13), so a card keeps its position for the life of the run and
// every card before it in that file is at or before it.
//
// The position, not the stamp, is the identity the halt leg needs: journal
// stamps are RFC3339 seconds (journal.FormatTS), so a card the park consumed,
// the park's own row, and the correction's run_resumed row all carry one stamp
// when they land in one wall-clock second — the normal case, because the park
// leg lands within one poll tick of the card. The stamp cannot order them
// (SPEC-044 CDT-814).
type ledgerCard struct {
	path  string
	index int
}

// parkConsumed is one supervision's memory of the halt card its park consumed —
// the card the run's own halt row stands on (SPEC-044 CDT-814 AC2). The
// resumed attempt reads the ledger through it, so the consumed card is the
// prior attempt's verdict by construction and never by clock luck, and a card
// the resumed attempt writes after it keeps its power to halt.
//
// The memory is the resident supervision's, the shape SPEC-044 CDT-731 AC1
// draws: a parked run's supervision loop stays open beside the halted state and
// the operator's correction lands on that same loop. A nil *parkConsumed reads
// every card.
type parkConsumed struct {
	card *ledgerCard
}

// holds reports whether the card at path line index is the consumed one, or an
// earlier card of the same append-only ledger.
func (p *parkConsumed) holds(path string, index int) bool {
	return p != nil && p.card != nil && p.card.path == path && index <= p.card.index
}

// note records the card a park just consumed. The newest park's card stands:
// it is the newest verdict the run answered, and every card before it in that
// ledger is older than the park that answered it.
func (p *parkConsumed) note(path string, index int) {
	if p == nil {
		return
	}
	if p.card == nil || p.card.path != path || index > p.card.index {
		p.card = &ledgerCard{path: path, index: index}
	}
}

// newerCard returns the card that stands as the terminal one. A card whose
// stamp the writer failed to imprint cannot be shown to precede the boundary
// or another card, so it wins over any readable stamp — the CDT-719 fail-closed
// rule. Two readable stamps order by time; equal stamps order by the scan's
// read order — append order inside one ledger, the pinned set order across
// the ledger set (cardLedgerPaths returns the children lexicographically and
// the ticket's own ledger last) — so the last card read stands as the verdict.
func newerCard(a, b *autopilotCard) *autopilotCard {
	if a == nil {
		return b
	}
	ta, aerr := journal.ParseTS(a.TS)
	tb, berr := journal.ParseTS(b.TS)
	switch {
	case aerr != nil:
		return a
	case berr != nil:
		return b
	case !tb.Before(ta):
		return b
	default:
		return a
	}
}

// fromPriorAttempt reports whether a halt card predates the run's current
// attempt: both stamps parse as journal timestamps and the card's precedes the
// boundary. An absent or unparseable card stamp — and a boundary that does not
// parse — answers false, so the guard stays decorative for a card the operator
// wrote by hand: it differentiates old attempts and never swallows an explicit
// verdict (SPEC-044 CDT-719 AC3).
func fromPriorAttempt(cardTS, boundary string) bool {
	card, err := journal.ParseTS(cardTS)
	if err != nil {
		return false
	}
	start, err := journal.ParseTS(boundary)
	if err != nil {
		return false
	}
	return card.Before(start)
}

// blockingConditionLabel names a card's blocking condition as BC<n>. The card
// writer emits the number (append-card.sh: literal null or a single digit
// 1..8); the "BC7" and "7" spellings are accepted beside it so a hand-written
// ledger names the same condition. The closed set is lifecycle.GuardBCs, which
// this package borrows and never copies. A null, absent, zero, or out-of-range
// value is not a blocking condition: a halt card that names no condition is not
// the signal this leg reads.
func blockingConditionLabel(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	digits := ""
	if n, err := strconv.Atoi(strings.Trim(string(raw), `"`)); err == nil {
		digits = strconv.Itoa(n)
	} else {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", false
		}
		s = strings.ToUpper(strings.TrimSpace(s))
		digits = strings.TrimPrefix(s, "BC")
	}
	for _, bc := range lifecycle.GuardBCs {
		if digits == strings.TrimPrefix(bc, "BC") {
			return bc, true
		}
	}
	return "", false
}

const (
	cdt967CorrectionRestartTarget = "correction_restart:runner/restart"
	cdt967CorrectionExitTarget    = "correction_restart:runner/exit"
)

type cdt967ExitObservation struct {
	CorrectionSeq int64  `json:"correction_seq"`
	ExitCode      int    `json:"exit_code"`
	StderrTail    string `json:"stderr_tail"`
	ExitCause     string `json:"exit_cause"`
}

// CorrectionRestartRecord is one restart observation in the shared episode
// counter; the wire and message fields retain their journal representation.
type CorrectionRestartRecord struct {
	CorrectionSeq int64  `json:"correction_seq"`
	Message       string `json:"message"`
	Wire          string `json:"wire"`
}

type cdt967RestartObservation = CorrectionRestartRecord

// CorrectionRestartDelivery is one delivery projection of a steer effect.
type CorrectionRestartDelivery struct {
	Seq       int64
	Message   string
	Delivered bool
}

func cdt967CorrectionText(message string) string {
	_, text := correctionFrameSignature(message)
	return text
}

func cdt967RawIntentText(intent json.RawMessage) string {
	var in struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(intent, &in) != nil {
		return ""
	}
	return in.Message
}

func cdt967IntentText(intent json.RawMessage) string {
	return cdt967CorrectionText(cdt967RawIntentText(intent))
}

// CorrectionRestartCount applies the shared episode loop and completion
// predicate to neutral journal projections from either supervisor.
func CorrectionRestartCount(records []CorrectionRestartRecord, deliveries []CorrectionRestartDelivery,
	latestSeq int64, message string) int {
	count := 0
	for _, record := range records {
		raw := record.Message
		if raw == "" {
			raw = record.Wire
		}
		_, restartMessage := acpwire.SteerFrameSignature(raw)
		if restartMessage != message || record.CorrectionSeq > latestSeq {
			continue
		}
		completed := false
		for _, delivery := range deliveries {
			if delivery.Seq <= record.CorrectionSeq || delivery.Seq >= latestSeq || !delivery.Delivered {
				continue
			}
			_, deliveryMessage := acpwire.SteerFrameSignature(delivery.Message)
			if deliveryMessage == message {
				completed = true
				break
			}
		}
		if !completed {
			count++
		}
	}
	return count
}

func cdt967Delivered(effect journal.RecordedEffect) bool {
	if effect.OutcomeSeq == 0 {
		return false
	}
	var outcome struct {
		Delivered bool `json:"delivered"`
	}
	return json.Unmarshal(effect.Outcome, &outcome) == nil && outcome.Delivered
}

func cdt967CorrectionRestartEpisode(st *journal.State) (restarts int, correctionSeq int64, active bool) {
	if st == nil {
		return 0, 0, false
	}
	var records []CorrectionRestartRecord
	for _, repair := range st.Repairs {
		if repair.Target != cdt967CorrectionRestartTarget {
			continue
		}
		var obs cdt967RestartObservation
		if json.Unmarshal([]byte(repair.Observation), &obs) != nil || obs.CorrectionSeq == 0 {
			continue
		}
		records = append(records, obs)
		if obs.CorrectionSeq > correctionSeq {
			correctionSeq = obs.CorrectionSeq
		}
	}
	var latest *journal.RecordedEffect
	for i := range st.Effects {
		effect := &st.Effects[i]
		if effect.Effect == EffectSteer && (latest == nil || effect.Seq > latest.Seq) {
			latest = effect
		}
	}
	if latest == nil {
		return len(records), correctionSeq, len(records) > 0
	}
	if latest.Seq > correctionSeq {
		correctionSeq = latest.Seq
	}
	message := cdt967IntentText(latest.Intent)
	if message == "" {
		return 0, correctionSeq, false
	}
	deliveries := make([]CorrectionRestartDelivery, 0, len(st.Effects))
	for _, effect := range st.Effects {
		if effect.Effect != EffectSteer {
			continue
		}
		deliveries = append(deliveries, CorrectionRestartDelivery{
			Seq: effect.Seq, Message: cdt967RawIntentText(effect.Intent), Delivered: cdt967Delivered(effect),
		})
	}
	restarts = CorrectionRestartCount(records, deliveries, latest.Seq, message)
	if restarts == 0 || cdt967Delivered(*latest) {
		return restarts, correctionSeq, false
	}
	return restarts, correctionSeq, true
}

func cdt967ExitCount(st *journal.State) int {
	if st == nil {
		return 0
	}
	n := 0
	for _, repair := range st.Repairs {
		if repair.Target == cdt967CorrectionExitTarget {
			n++
		}
	}
	return n
}

const ownStopSource = "our own suspend/stop/restart step"

func cdt967ExitCause(exitErr error, proc Process) (code int, tail, cause string) {
	code = exitCode(exitErr)
	signal := syscall.Signal(0)
	var exitErrOS *exec.ExitError
	if errors.As(exitErr, &exitErrOS) {
		if status, ok := exitErrOS.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			signal = status.Signal()
			if code < 0 {
				code = 128 + int(signal)
			}
		}
	}
	if p, ok := proc.(interface{ StderrTail() string }); ok {
		tail = strings.TrimSpace(p.StderrTail())
	}
	var source interface{ StderrTail() string }
	if tail == "" && errors.As(exitErr, &source) {
		tail = strings.TrimSpace(source.StderrTail())
	}
	if len(tail) > shimStderrTailBytes {
		tail = tail[len(tail)-shimStderrTailBytes:]
	}
	if code == 143 || signal == syscall.SIGTERM {
		cause = fmt.Sprintf("runner exited (code %d; SIGTERM from %s)", code, ownStopSource)
	} else {
		cause = fmt.Sprintf("runner exited (code %d)", code)
	}
	if tail != "" {
		cause += ": " + tail
	}
	return code, tail, cause
}

func (a *Agent) cdt967RunnerExit(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, exitErr error, hs *handshake, ad *admission,
	st *journal.State, restarts int, correctionSeq int64) error {
	code, tail, cause := cdt967ExitCause(exitErr, proc)
	observation, err := json.Marshal(cdt967ExitObservation{
		CorrectionSeq: correctionSeq, ExitCode: code, StderrTail: tail, ExitCause: cause,
	})
	if err != nil {
		return err
	}
	key := fmt.Sprintf("cdt967:correction-exit:%s:%d", runID, cdt967ExitCount(st)+1)
	if err := m.RepairKeyed(ctx, a.owner(), token, cdt967CorrectionExitTarget,
		string(observation), "replacement runner exited at once", key); err != nil {
		return err
	}
	if err := a.closeOpenSteers(ctx, m, token, runID, cause); err != nil {
		return err
	}
	if restarts <= 1 {
		a.freeSlot(ctx, ad)
		if err := m.SuspendClose(ctx, a.owner(), token, 0, "", nil,
			journal.SuspendPayload{Detail: cause}); err != nil {
			return err
		}
		a.removeRunFilesOwned(runID, proc)
		return nil
	}
	reason := run.ReasonStalled
	if hs.active() && a.capturedID(runID) == "" {
		reason = run.ReasonHandshakeFailed
	}
	a.freeSlot(ctx, ad)
	if err := m.Halt(ctx, a.owner(), token, reason, cause); err != nil {
		return err
	}
	a.removeRunFilesOwned(runID, proc)
	return nil
}

// runnerExit is the terminal step: the host CLI exited on its own. A clean
// exit completes the run; a failing exit fails it with the reason the exit
// code names.
//
// On a transport the client opens, an exit before the session id landed is the
// handshake's failure, not the exit code: the child died with no session, so
// it never ran the run's work (SPEC-044 CDT-679 AC3). "Landed" is the capture's
// own reading, not the loop's tick snapshot — an exit that races the tick must
// not label a run whose capture already holds the id.
func (a *Agent) runnerExit(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, exitErr error, hs *handshake, ad *admission) error {
	unlockAttempt, err := lockRunAttemptExclusive(runID)
	if err != nil {
		return err
	}
	defer unlockAttempt()
	// A stop in flight owns the close (the stop verb journals the outcome and
	// the halt); a completion in flight means the run is already closed; and a
	// named halt is the close the stop verb already made — halted:<reason> is
	// not terminal, so a child that exits after the halt row would otherwise
	// journal run_failed over the operator's halt, which a spent budget allows
	// (CDT-675). A replay failure is not falsified into a read: the error
	// carries up. These reads are the filter, not the fence: a halt that lands
	// after them is folded by the close's own transaction, which replays the
	// state it writes into (SPEC-044 CDT-830 AC2).
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	if runAttemptDiffers(st, proc) || runRecordDiffers(runID, proc) {
		return nil
	}
	if pendingEffect(st, EffectStop) || st.IsTerminal() {
		a.removeRunFilesOwned(runID, proc)
		return nil
	}
	// A parked halt whose session exits on its own is the park's premise
	// dying, not the run's end: the hold premise — the session the park
	// keeps is still live (D8) — is gone once the session is not, so the
	// slot goes back through the close-side release the fold already
	// tolerates from the parked state, the run files stay for the close
	// door, and the halt row stands for the operator's reading. Every other
	// halt keeps CDT-675's fence: the halt is the close, and a child that
	// exits after it journals no run_failed over it.
	if st.IsParked() {
		a.freeSlot(ctx, ad)
		return nil
	}
	if st.Status == journal.StatusHalted {
		a.removeRunFilesOwned(runID, proc)
		return nil
	}
	code := exitCode(exitErr)
	if code != 0 {
		if restarts, correctionSeq, active := cdt967CorrectionRestartEpisode(st); active {
			return a.cdt967RunnerExit(ctx, m, token, runID, proc, exitErr, hs, ad, st, restarts, correctionSeq)
		}
	}
	if hs.active() && a.capturedID(runID) == "" {
		// The exit status is the child's structured reading (SPEC-080 CDT-962
		// AC2/AC4): the process diagnostics carry it even when the wait result
		// itself names no exit error.
		exitStatus := code
		if readings := readingsOf(proc); exitErr == nil && readings.Exited {
			exitStatus = readings.ExitCode
		}
		cause := fmt.Sprintf("the %s child's process exited (%d) before its session/new "+
			"response named a session id", a.runRunner(runID).Name(), exitStatus)
		return a.haltHandshake(ctx, m, token, runID, proc, cause, ad)
	}
	// Every open correction closes before the terminal row (SPEC-057
	// CDT-855-C1 AC6): injected when the capture holds the answer, else failed
	// with "run ended". A halt that landed inside the guard leaves the close
	// to Complete's ErrHaltOwnsTheClose fold (SPEC-044 CDT-830 AC2).
	if err := a.closeOpenSteers(ctx, m, token, runID); err != nil {
		if errors.Is(err, journal.ErrNoLease) {
			// SuspendClose can land after the entry read; re-read before
			// deciding that the released lease belongs to a suspended run.
			if suspendedLeaseLoss(m, token, nil) {
				a.removeRunFilesOwned(runID, proc)
				return nil
			}
		}
		return err
	}
	// The slot goes back before the terminal write: Complete and Fail
	// release the lease in their transactions, and a Release after them
	// would fail the fencing check (SPEC-044 CDT-721-C4).
	a.freeSlot(ctx, ad)
	if code == 0 {
		err := m.Complete(ctx, a.owner(), token, map[string]any{"exit_code": 0}, nil)
		if errors.Is(err, run.ErrHaltOwnsTheClose) {
			// The halt landed inside the close's fence: the close's own replayed
			// state names it, so the fold below is the reading — no exit error,
			// no row (SPEC-044 CDT-830 AC2).
			return a.haltOwnedClose(ctx, m, ad, runID, proc)
		}
		a.removeRunFilesOwned(runID, proc)
		return err
	}
	err = m.Fail(ctx, a.owner(), token, fmt.Sprintf("runner-exited:%d", code))
	a.removeRunFilesOwned(runID, proc)
	return err
}

// haltOwnedClose is the completion close's fold on a halt the run carries: the
// halt is the close, so the exit answers nil. A parked workflow halt keeps the
// run files and gives the host slot back, the shape the guard read folds for a
// park (SPEC-044 CDT-731 AC7); every other halt is the stop verb's close, so the
// run files go with it (SPEC-044 CDT-830 AC2).
func (a *Agent) haltOwnedClose(ctx context.Context, m *run.Machine, ad *admission, runID string, proc Process) error {
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	if st.IsParked() {
		a.freeSlot(ctx, ad)
		return nil
	}
	a.removeRunFilesOwned(runID, proc)
	return nil
}

// releaseEntryLeg is the supervision loop's entry-leg release: the leg runs
// before the loop turns, so a failure there is this agent's own setup, not the
// runner's. A child this agent spawned stops, as it always has. An adopted
// runner is released and named instead — an adoption that cannot finish its
// setup must leave the runner, its shim scope, and its socket standing
// (SPEC-044 CDT-840 AC1).
func (a *Agent) releaseEntryLeg(runID string, proc Process, adopted bool,
	leg string, err error) {
	if adopted {
		a.releaseAdopted(runID, proc, leg, err)
		return
	}
	_ = proc.Stop(0)
}

// releaseLoopLeg is a supervision-loop leg's release: the leg could not read the
// journal, so nothing it reports about the runner is trustworthy. The child this
// agent spawned stops, as every in-loop leg has. An adopted runner is released
// to its shim and named instead: a leg of this agent's own reading must never
// signal a runner it does not own, which is CDT-840 AC1's rule for an adoption
// that cannot finish, read on the loop's legs (SPEC-044 CDT-840 AC1).
// A missing lease on an adopted runner returns the leg name for the supervision
// boundary to defer until its suspended-unload decision; other failures release
// immediately and return an empty name.
func (a *Agent) releaseLoopLeg(runID string, proc Process, adopted bool,
	leg string, err error) string {
	if adopted && errors.Is(err, journal.ErrNoLease) {
		return leg
	}
	if adopted {
		a.releaseAdopted(runID, proc, leg, err)
		return ""
	}
	a.stopQuiet(runID, proc, 0)
	return ""
}

// releaseQuiet is the quiet shutdown's release of the supervised process
// (SPEC-044 M8). A plain child belongs to this process's cgroup and this agent
// holds its stdio pipes, so it cannot outlive a restart: it stops and the next
// chiefd re-spawns a fresh attempt. A shim-supervised run is the exception
// (SPEC-044 CDT-829 AC6): the runner lives in its own scope with its shim
// holding the stdio, so this agent releases its socket and streams and the
// runner keeps working — the restarted chiefd adopts the same runner through
// the same socket, on the same attempt. The tripwire keeps its slots on that
// path: the host session is still working, which is the parked-session rule
// (SPEC-044 CDT-731 AC1).
func (a *Agent) releaseQuiet(runID string, proc Process, grace time.Duration) {
	if d, ok := proc.(shimDetacher); ok {
		d.Detach()
		return
	}
	a.stopQuiet(runID, proc, grace)
}

// releaseLoopCancel is a supervision leg's cancellation reading: the leg's
// write failed because the caller closed the supervision context — chiefd's
// quiet shutdown (SPEC-044 M8), which the loop's own ctx.Done case answers with
// the restart's release. A SIGTERM and the loop's tick land on the same instant
// and the select splits the two, so a leg can wake to find its first write
// answering context.Canceled: that cause is the restart, not a lost lease, not
// the runner's, and never a reason to signal a runner this agent only
// reattached. The release is the quiet shutdown's own: a shim-supervised run
// rides the restart with its turn (SPEC-044 CDT-829 AC6), a plain child stops
// (M8), and the adopted runner is in no leg's hands at all (SPEC-044 CDT-840
// AC1). ok is true when the cause is the cancellation, and the caller returns
// the context's error.
func (a *Agent) releaseLoopCancel(ctx context.Context, runID string, proc Process,
	err error) bool {
	if ctx.Err() == nil || !errors.Is(err, context.Canceled) {
		return false
	}
	a.releaseQuiet(runID, proc, DefaultGrace)
	return true
}

// stopQuiet stops a child and reports nothing: the exit that follows carries
// the reason.
//
// The child is gone when proc.Stop returns, so this is where a halted session's
// host tripwire slots are released: the host's own SubagentStop hook never
// fires for a session the agent stops under it (SPEC-044 CDT-721 AC1).
func (a *Agent) stopQuiet(runID string, proc Process, grace time.Duration) {
	_ = proc.Stop(grace)
	if a.Tripwire != nil {
		a.Tripwire.Release(a.capturedID(runID))
	}
}

// TripwireReleaser is the host spawn-tripwire seam (SPEC-044 CDT-721): the
// release of one session's in-flight subagent rows. The real implementation is
// the host's own hook (~/.claude/hooks/spawn-tripwire.sh, SPEC-013 CDT-607);
// the ledger is the host's record and the agent never edits it directly.
type TripwireReleaser interface {
	// Release drops the rows of one session id. An empty id releases nothing,
	// and a release that cannot run is recorded and never returned: the
	// halt's outcome never depends on it (AC3).
	Release(sessionID string)
}

// EnvTripwireHook overrides the host hook path, the per-invocation override
// beside DEVTEAM_RUNNER.
const EnvTripwireHook = "DEVTEAM_TRIPWIRE_HOOK"

// tripwireHookRelPath is the host hook under the agent's own home.
const tripwireHookRelPath = ".claude/hooks/spawn-tripwire.sh"

// tripwireReleaseWait bounds one release: the hook takes its own lock with a
// bounded wait, so a host that cannot answer the release never holds a halt.
const tripwireReleaseWait = 5 * time.Second

// bashTripwire is the seam over the host's spawn-tripwire hook. The script is
// exec'd as argv with its `stop` verb, and the session id travels as the
// hook's own stdin JSON — the hook reads no positional id.
type bashTripwire struct{}

// newBashTripwire returns the host seam.
func newBashTripwire() TripwireReleaser { return bashTripwire{} }

// Release runs `spawn-tripwire.sh stop` for one session. Fail-open on every
// path: no id, no hook on this host (host portability), and a failed exec are
// all silence, because a broken release must never deny a later spawn or
// change a halt.
func (bashTripwire) Release(sessionID string) {
	if sessionID == "" {
		return
	}
	script, err := tripwireHookPath()
	if err != nil || script == "" {
		return
	}
	payload, err := json.Marshal(map[string]string{"sessionId": sessionID})
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: tripwire release: %v\n", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), tripwireReleaseWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script, "stop")
	cmd.Stdin = bytes.NewReader(payload)
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "agent: tripwire release for %s: %v: %s\n",
			sessionID, err, strings.TrimSpace(string(out)))
	}
}

// tripwireHookPath resolves the host hook: DEVTEAM_TRIPWIRE_HOOK first, else
// the home path. It answers "" when no hook exists, which is the no-op.
func tripwireHookPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv(EnvTripwireHook)); p != "" {
		return tripwireHookFile(p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return tripwireHookFile(filepath.Join(home, filepath.FromSlash(tripwireHookRelPath)))
}

func tripwireHookFile(path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	return path, nil
}

// deliverPremise delivers the work premise as the session's first turn
// (SPEC-044 CDT-665) through the one journal-first prompt pipeline
// (Agent.deliverPrompt): render, journal the intent, write the frame to the
// child's stdin, close the outcome.
//
// The re-delivery rule is the AC: a premise pair that CLOSED for this run
// means the session already got its turn, so a takeover re-adoption writes
// nothing and journals no new row (no duplicate turn); a premise intent left
// PENDING is the crash between the row and the frame, and the re-adoption
// performs it exactly once, from the text the row itself carries — a
// re-spawn needs no ticket store.
//
// An unrenderable premise is a record, never a hang and never the
// reconciler's pending intent. Past the bounded session wait
// (Agent.premiseSessionWait) the record also ends the ride-on — pd.undelivered
// names the cause and the supervision halts the run (SPEC-044 CDT-671 AC1). A
// start that names no first-turn route keeps CDT-665 AC6's ride-on.
//
// The close is the host's turn-begin witness, never the frame write (SPEC-044
// ### CDT-884 AC1/AC4): the premise's first prompt rides the tick the host names
// its MCP init completed on (arm (a), AC2, bounded by the same named wait), the
// pair stays PENDING after the write until the witness lands, and a witness that
// never lands closes it `delivered: false` with the cause naming that bound — the
// halt this leg already halts for. A host whose spec names no witness, and a
// runner with no capture to read one from, keep the shipped write-side close
// (AC8's fail-open).
func (a *Agent) deliverPremise(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, pd *premiseDelivery, sessionID string) (bool, error) {
	if pd.text == "" && pd.frame != nil && !pd.resumeSuppressesPremiseFallback {
		st, err := m.State(ctx)
		if err != nil {
			return false, err
		}
		pd.text = st.Premise
	}
	p := &promptDelivery{
		effect:     EffectPremise,
		keyKind:    "premise",
		text:       pd.text,
		frame:      pd.frame,
		since:      &pd.since,
		noRenderer: "the start carries no premise frame renderer",
		noSession: "no captured session id within %s: the host's " +
			"first-turn frame names the session",
		pending: func(st *journal.State, _ string) *journal.RecordedEffect {
			return premisePending(st)
		},
		closed: func(st *journal.State, key string) bool {
			return premiseClosed(st, key)
		},
		rowParts: func(row *journal.RecordedEffect, text string, attempt int) (string, int) {
			rowText, rowAttempt := premiseRowParts(row.Intent)
			if rowText != "" {
				text = rowText
			}
			if rowAttempt > 0 {
				attempt = rowAttempt
			}
			return text, attempt
		},
		payload: premisePayload,
		undelivered: func(_ string, _ int64, cause string, bounded bool) {
			if bounded {
				pd.undelivered = cause
			}
		},
		// SPEC-044 ### CDT-884: this premise rides the host's turn-begin witness.
		// Both readings come from the run's own capture (probe P-GK-PREMISE's two
		// frames); a runner that carries no capture, and a host whose spec names
		// neither frame, answer named=false, and the pair keeps CDT-665's
		// write-side closure (AC8's fail-open).
		premise:                         pd,
		resumeSuppressesPremiseFallback: pd.resumeSuppressesPremiseFallback,
		// The one reading of the run's capture, read once per tick: the MCP-init
		// stamp the first prompt waits for, and the turn-begin witness the pair
		// closes on.
		witness:      a.premiseWitnessReader(runID),
		witnessBound: a.premiseTurnBeginWait(),
		noTurnBegin: "no model turn began within %s of the premise frame write: " +
			"the host streamed no turn-begin witness",
	}
	return a.deliverPrompt(ctx, m, token, runID, proc, p, sessionID)
}

// premiseWitnessReader is the delivery's one-per-tick read of one run's capture
// (SPEC-044 ### CDT-884 AC1/AC2): the closure the prompt pipeline calls, bound to
// the run whose capture it reads.
func (a *Agent) premiseWitnessReader(runID string) func() (string, string, bool) {
	return func() (string, string, bool) { return a.capturedPremiseWitness(runID) }
}

// premiseTurnBeginWait is this agent's bound on the premise's turn-witness window
// — the MCP-init hold on the first prompt and the witness wait past the write,
// one clock and one bound for both (SPEC-044 ### CDT-884 AC9).
func (a *Agent) premiseTurnBeginWait() time.Duration {
	if a.PremiseTurnBeginWait > 0 {
		return a.PremiseTurnBeginWait
	}
	return DefaultPremiseTurnBeginWait
}

// premiseSessionWait is this agent's bound on the session-id poll.
func (a *Agent) premiseSessionWait() time.Duration {
	if a.PremiseSessionWait > 0 {
		return a.PremiseSessionWait
	}
	return DefaultPremiseSessionWait
}

// premisePayload is the row's record: the premise text, the attempt it opens,
// and the session the frame names when the capture held one.
func premisePayload(text string, attempt int, sessionID string) map[string]any {
	payload := map[string]any{"premise": text, "attempt": attempt}
	if sessionID != "" {
		payload["session_id"] = sessionID
	}
	return payload
}

// premiseClosed reports whether a premise pair already closed for this run —
// the session's first turn landed, so no attempt sends a second one.
//
// Only a delivered close closes an attempt. A close that names the premise
// undelivered — the no-turn record (SPEC-044 ### CDT-884 AC4) and the bare
// `delivered: false` of the bounded session-id settle (prompt.go's
// settlePrompt) alike — says the session never took the premise, so it closes
// its own key only and the resumed attempt re-delivers past it
// (SPEC-054 ### CDT-912 AC2).
func premiseClosed(st *journal.State, key string) bool {
	for _, e := range st.Effects {
		if e.Effect != EffectPremise || e.Pending() {
			continue
		}
		if e.Key != key && !premiseDelivered(e.Outcome) {
			continue
		}
		return true
	}
	return false
}

// premiseDelivered reports the close of a closed agent.premise outcome as a
// turn the session took. The write-side close names it `delivered: true`;
// every `delivered: false` close — the no-turn record and the session-id
// settle — names no delivery. An empty or unparsable outcome stands as
// delivered: it is not a record of a premise that went undelivered, and the
// shipped rule never re-sends past it.
func premiseDelivered(outcome []byte) bool {
	if len(outcome) == 0 {
		return true
	}
	var o struct {
		Delivered bool `json:"delivered"`
	}
	if json.Unmarshal(outcome, &o) != nil {
		return true
	}
	return o.Delivered
}

// premisePending returns the run's unanswered premise intent: the crash
// window the recovery performs. At most one can be pending — the verb records,
// acts, and closes in order.
func premisePending(st *journal.State) *journal.RecordedEffect {
	for i := range st.Effects {
		if e := st.Effects[i]; e.Effect == EffectPremise && e.Pending() {
			return &st.Effects[i]
		}
	}
	return nil
}

// premiseRowParts reads the premise text and the attempt out of a premise
// row's payload. A row that carries neither answers the zero values, so the
// caller keeps its own count.
func premiseRowParts(raw []byte) (text string, attempt int) {
	if len(raw) == 0 {
		return "", 0
	}
	var p struct {
		Premise string `json:"premise"`
		Attempt int    `json:"attempt"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return "", 0
	}
	return p.Premise, p.Attempt
}

// deliverSteers delivers every steer intent whose outcome has not landed. It
// returns done=true when it finds an unanswered stop intent: the stop verb is
// killing the child and owns the close.
//
// The queue is journal-first and injects at a boundary (SPEC-044 CDT-828 AC1).
// The named cause of the S21/S29 failures is in the frame shape: on the ACP
// transport a correction is a JSON-RPC request whose answer is the prompt
// response carrying `stopReason` — the end of the turn that request opens. The
// live S29 recording of the run that ran one turn from 16:13:48Z to 16:59:10Z
// carries exactly one `user_message_chunk`: the premise. The mid-turn note the
// driver sent at 18:5xZ entered the child's stdin, was journaled
// `delivered: true`, and never reached the session — P-GK-CTR-3c's premise that
// the host merges a mid-turn prompt into the running turn is contradicted by the
// capture. The shipped code made that invisible: it wrote on the 100 ms tick and
// closed the pair on the write, whose only failure mode is EPIPE.
//
// So the write waits for a boundary the client can actually observe on the
// stream, and the pair closes on the host's own answer, never on the write:
//   - write: at the next tool boundary inside the turn, or the next turn end,
//     whichever comes first (steerBoundaryOpen). Nothing is dropped: an open
//     pair is this loop's job on a later tick, and a chiefd restart leaves the
//     intent row for the takeover.
//   - close delivered: when the host answers the frame's own request id
//     (capturedSteerAnswer) or when the session itself witnesses the frame
//     (capturedSteerWitness: its echoed `user_message_chunk`, or a model turn
//     that began after the write — SPEC-057 ### CDT-888 AC1), each of which is a
//     witness that the session took the frame. A transport whose frame names no
//     request id has no answer channel; there the write stays the delivery its
//     host probe proved (P-CC-C, P-OMP-C-C) and closes the pair, as shipped.
//   - close failed: a write error lands `delivered: false` with the cause.
func (a *Agent) deliverSteers(ctx context.Context, m *run.Machine, token int64,
	runID string, proc Process, sd *steerDelivery) (bool, error) {
	st, err := m.State(ctx)
	if err != nil {
		return false, err
	}
	if pendingEffect(st, EffectStop) {
		return true, nil
	}
	lines, err := readSteerLines(runID)
	if err != nil {
		return false, err
	}
	byN := make(map[int]string, len(lines))
	for _, l := range lines {
		byN[l.N] = l.Message
	}
	now := nowOr(a.Now)
	// The idle reading is snapshotted once per tick (SPEC-058 AC1 Q3): this
	// leg runs after the tick's premise/continue legs, and a frame written
	// this tick clears the reading as it lands, so per-correction reads would
	// strand every correction behind the first. One reading covers the whole
	// tick's queue.
	idle, named := a.capturedIdle(runID)
	idleOpen := idle && named
	working, workingRead := false, false
	workingTurn := func() bool {
		if !workingRead {
			working = a.workingTurn(runID)
			workingRead = true
		}
		return working
	}
	queueWait := a.steerQueueWait()
	if a.completedTurnIdleOpen(runID) {
		// AC4 gives a correction owed to a completed turn one SPEC-065
		// turn-begin window. Keep an earlier explicit queue bound authoritative.
		if turnBeginWait := a.premiseTurnBeginWait(); turnBeginWait < queueWait {
			queueWait = turnBeginWait
		}
	}
	for _, e := range st.Effects {
		if e.Effect != EffectSteer || !e.Pending() {
			continue
		}
		n, ok := steerSeq(e.Key)
		if !ok {
			continue
		}
		msg, haveLine := byN[n]
		if w, ok := sd.written[e.Seq]; ok {
			// Written by this supervision: the answer — or the bound — is what
			// remains. A frame that names no request id has no answer to
			// watch; the write already closed its pair.
			if !w.hasID {
				continue
			}
			frame := w.frame
			if frame == "" {
				frame = msg
			}
			if heldAt, held := a.sessionCorrectionHeld(runID, frame); held {
				if !steerRequestShared(sd, w.requestID, e.Seq) {
					a.disarmSteerAnswer(runID, w.requestID)
				}
				if _, err := m.Outcome(ctx, a.owner(), token, e.Seq, EffectSteer,
					steerInjectedPayload(w.requestID, heldAt)); err != nil {
					return false, err
				}
				delete(sd.written, e.Seq)
				continue
			}
			at, errText := a.capturedSteerAnswer(runID, w.requestID)
			// The session's own witness of the frame — its echoed user message,
			// or the model turn that began after the write (SPEC-057 ### CDT-888
			// AC1). The earlier of the witness and the host's answer is the
			// signal that closed the pair.
			witness, _ := a.capturedSteerWitness(runID, w.requestID)
			injectedAt, failedErr := steerTerminalSignal(at, errText, witness)
			if failedErr != "" {
				// The host refused the frame before any witness landed
				// (SPEC-057 CDT-855-C1 AC3): close failed with its message.
				if !steerRequestShared(sd, w.requestID, e.Seq) {
					a.disarmSteerAnswer(runID, w.requestID)
				}
				if err := a.closeSteerFailedReason(ctx, m, token, e.Seq, w.requestID, failedErr); err != nil {
					return false, err
				}
				delete(sd.written, e.Seq)
				continue
			}
			if injectedAt != "" {
				if witness != "" && !steerRequestShared(sd, w.requestID, e.Seq) {
					// The witness closed the pair with no answer to the frame's
					// request id, so the answer watch ends here: a late answer
					// changes nothing (AC1). A shared resume frame keeps the
					// witness armed for its other corrections.
					a.disarmSteerAnswer(runID, w.requestID)
				}
				if _, err := m.Outcome(ctx, a.owner(), token, e.Seq, EffectSteer,
					steerInjectedPayload(w.requestID, injectedAt)); err != nil {
					return false, err
				}
				delete(sd.written, e.Seq)
				continue
			}
			// The bounded wait runs from the frame-write stamp
			// (SPEC-057 CDT-855-C1 AC5): no answer past the bound closes the
			// pair failed with a reason naming the bound.
			wait := a.steerAnswerWait()
			if now.Sub(w.at) >= wait && !workingTurn() {
				if !steerRequestShared(sd, w.requestID, e.Seq) {
					a.disarmSteerAnswer(runID, w.requestID)
				}
				reason := fmt.Sprintf(SteerAnswerBoundPrefix+"%s: the steer frame's request id %d was never answered",
					wait, w.requestID)
				if err := a.closeSteerFailedReason(ctx, m, token, e.Seq, w.requestID, reason); err != nil {
					return false, err
				}
				delete(sd.written, e.Seq)
			}
			continue
		}
		if haveLine {
			tag, _ := correctionFrameSignature(msg)
			if tag != "" {
				if heldAt, held := a.sessionCorrectionHeld(runID, msg); held {
					requestID := steerIntentRequestID(e.Intent)
					if _, err := m.Outcome(ctx, a.owner(), token, e.Seq, EffectSteer,
						steerInjectedPayload(requestID, heldAt)); err != nil {
						return false, err
					}
					continue
				}
			}
		}
		boundary, open := a.steerBoundaryOpen(runID, e.TS, idleOpen)
		if workingTurn() {
			open = false
		}
		if !open || !haveLine {
			// No boundary yet (SPEC-058 CDT-874-C4 AC3): an unwritten
			// correction past the queue bound closes failed with a reason
			// naming the bound; inside it, the row stays queued on the
			// intent row. A row with no control line to write is bound-
			// governed the same way — this supervision can never write it.
			// Rows this supervision wrote (sd.written) keep the answer-wait
			// branch above: the queue bound never overrides it.
			if steerQueueExpired(e.TS, now, queueWait) && !workingTurn() {
				if err := a.closeSteerFailedReason(ctx, m, token, e.Seq,
					steerIntentRequestID(e.Intent),
					steerQueueBoundReason(queueWait)); err != nil {
					return false, err
				}
			}
			continue
		}
		// The supervising process holds the stdin pipe: it is the only
		// writer of a control message to the runner process.
		frame := msg
		requestID, hasID := frameRequestID(msg)
		if hasID {
			a.noteFrameID(runID, frame)
			a.armSteerAnswer(runID, requestID)
			a.armSteerWitness(runID, requestID, frame)
		}
		if err := proc.Steer(frame); err != nil {
			// The pipe is gone: the child is dying and the run's own exit
			// path owns the close. The pair closes as failed first, so the
			// record names the correction that never reached the session
			// (SPEC-044 CDT-828 AC2, SPEC-057 CDT-855-C1 AC4).
			if hasID {
				a.disarmSteerAnswer(runID, requestID)
			}
			if err2 := a.closeSteerFailed(ctx, m, token, e.Seq, err); err2 != nil {
				return false, err2
			}
			return false, err
		}
		if hasID {
			// The frame is on the transport: from here a model turn that
			// begins is a turn this write caused
			// (SPEC-057 ### CDT-888 AC1(b)).
			a.markSteerWritten(runID, requestID)
		}
		sd.noteSteerWriteFrame(e.Seq, requestID, hasID, now, frame)
		if !hasID {
			// No answer channel: the write is the delivery the host probe
			// proved, closed at the boundary it was written at.
			if _, err := m.Outcome(ctx, a.owner(), token, e.Seq, EffectSteer,
				steerWritePayload(boundary)); err != nil {
				return false, err
			}
		}
	}
	return false, nil
}

// setSteerDelivery registers the live supervision's steer memory for one run
// (SPEC-057 CDT-855-C1 AC5/AC6). nil clears it when the supervision returns.
func (a *Agent) setSteerDelivery(runID string, sd *steerDelivery) {
	a.steerLiveMu.Lock()
	defer a.steerLiveMu.Unlock()
	if sd == nil {
		delete(a.steerLive, runID)
		return
	}
	if a.steerLive == nil {
		a.steerLive = map[string]*steerDelivery{}
	}
	a.steerLive[runID] = sd
}

// steerDeliveryOf is one run's live supervision steer memory, nil when this
// agent supervises no run of that id.
func (a *Agent) steerDeliveryOf(runID string) *steerDelivery {
	a.steerLiveMu.Lock()
	defer a.steerLiveMu.Unlock()
	return a.steerLive[runID]
}

// steerAnswerWait is the bound a written frame waits for the host's answer
// (SPEC-057 CDT-855-C1 AC5): Agent.SteerAnswerWait when set, else the five
// minute production default.
func (a *Agent) steerAnswerWait() time.Duration {
	if a.SteerAnswerWait > 0 {
		return a.SteerAnswerWait
	}
	return DefaultSteerAnswerWait
}

// steerQueueWait is the bound a queued correction this supervision has not
// written waits for a delivery boundary (SPEC-058 CDT-874-C4 AC3):
// Agent.SteerQueueWait when set, else the five minute production default.
func (a *Agent) steerQueueWait() time.Duration {
	if a.SteerQueueWait > 0 {
		return a.SteerQueueWait
	}
	return DefaultSteerQueueWait
}

// SteerQueueBoundPrefix opens the closed reading of a queued correction the
// supervision never wrote: the literal the queue-bound close journals
// (SPEC-058 CDT-874-C4 AC3), parallel to SteerRunEndedReason. The close is
// outcome text only — the vocabulary of halt reasons and event kinds is
// unchanged.
const SteerQueueBoundPrefix = "no delivery within "

// SteerAnswerBoundPrefix opens the closed reading of a written correction the
// host never answered: the literal the answer-bound close journals
// (SPEC-057 CDT-855-C1 AC5).
const SteerAnswerBoundPrefix = "no host answer within "

// steerQueueBoundReason names the queue-bound close: the bound and the fact
// that the frame never reached the session.
func steerQueueBoundReason(wait time.Duration) string {
	return SteerQueueBoundPrefix + wait.String() +
		": the queued correction was never written to the session"
}

// steerQueueExpired reports whether an unwritten queued correction has passed
// its delivery bound. The clock is the intent row's own queue stamp, due when
// now is at least wait past it. A missing or unparsable stamp is never due —
// the close never guesses a queue time — and a non-positive wait never closes.
func steerQueueExpired(queuedTS string, now time.Time, wait time.Duration) bool {
	if wait <= 0 {
		return false
	}
	queuedAt, err := journal.ParseTS(queuedTS)
	if err != nil {
		return false
	}
	return now.Sub(queuedAt) >= wait
}

// SteerRunEndedReason is the closed reading of a steer pair the run ended on:
// the literal the terminal close journals (SPEC-057 CDT-855-C1 AC6) and the
// reading the chief's corrections surface serves for a pair a terminal run left
// open (SPEC-057 CDT-855-C2 AC5). One copy, so the write and the reading never
// drift apart.
const SteerRunEndedReason = "run ended"

// steerFailedPayload is the outcome of a correction closed without delivery:
// delivered false, the reason, and the request id when the frame carried one
// (SPEC-057 CDT-855-C1 AC3–AC6).
func steerFailedPayload(requestID int, reason string) map[string]any {
	p := map[string]any{"delivered": false, "error": reason}
	if requestID > 0 {
		p["request_id"] = requestID
	}
	return p
}

// closeSteerFailedReason closes one steer pair as not delivered, carrying the
// host's refusal message, the unnamed bound, or the run-end reason.
func (a *Agent) closeSteerFailedReason(ctx context.Context, m *run.Machine, token, seq int64,
	requestID int, reason string) error {
	_, err := m.Outcome(ctx, a.owner(), token, seq, EffectSteer,
		steerFailedPayload(requestID, reason))
	return err
}

// steerIntentRequestID is the request id of the frame an agent.steer intent
// row carries: the top-level "id" of the row's message, 0 when the row names
// none (a plain-text correction, an undecodable row).
func steerIntentRequestID(intent json.RawMessage) int {
	if len(intent) == 0 {
		return 0
	}
	var in struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(intent, &in) != nil {
		return 0
	}
	return FrameRequestID(in.Message)
}

// closeOpenSteers closes every open agent.steer intent before a terminal row
// lands (SPEC-057 CDT-855-C1 AC6): injected with the host's answer stamp when
// the capture already holds a successful answer, injected with the delivery
// witness stamp when the capture holds a witness and the answer refused it later
// or never came (SPEC-057 ### CDT-888 AC1), failed with the host's own refusal
// text when the host refused the frame before any witness, and failed with the
// literal error "run ended" only when the host answered nothing and the session
// witnessed nothing. The FIRST terminal signal of the pair closes it, and a host
// refusal is one that lands before the run ends. A halt that lands inside the
// close leaves the close to Complete's own ErrHaltOwnsTheClose fold.
func (a *Agent) closeOpenSteers(ctx context.Context, m *run.Machine, token int64,
	runID string, terminalReason ...string) error {
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	sd := a.steerDeliveryOf(runID)
	for _, e := range st.Effects {
		if e.Effect != EffectSteer || !e.Pending() {
			continue
		}
		requestID, hasID := 0, false
		if sd != nil {
			if w, ok := sd.written[e.Seq]; ok {
				requestID, hasID = w.requestID, w.hasID
			}
		}
		if !hasID {
			requestID = steerIntentRequestID(e.Intent)
			hasID = requestID > 0
		}
		at, errText := "", ""
		witness := ""
		if hasID {
			at, errText = a.capturedSteerAnswer(runID, requestID)
			witness, _ = a.capturedSteerWitness(runID, requestID)
		}
		// A frame the session witnessed closes injected at the witness stamp
		// even at the terminal close (SPEC-057 ### CDT-888 AC1): the earlier of
		// the witness and the host's answer is the signal that closed the pair.
		// A host refusal that landed first is that signal, and its own message
		// is what the close names — the run ending later says nothing about
		// whether the session took the frame.
		injectedAt, failedErr := steerTerminalSignal(at, errText, witness)
		if injectedAt != "" {
			if _, err := m.Outcome(ctx, a.owner(), token, e.Seq, EffectSteer,
				steerInjectedPayload(requestID, injectedAt)); err != nil {
				if a.steerCloseRace(err) {
					return nil
				}
				return err
			}
			if sd != nil {
				delete(sd.written, e.Seq)
			}
			continue
		}
		if hasID {
			a.disarmSteerAnswer(runID, requestID)
		}
		reason := SteerRunEndedReason
		if len(terminalReason) > 0 && terminalReason[0] != "" {
			reason = terminalReason[0]
		}
		if failedErr != "" {
			reason = failedErr
		}
		if _, err := m.Outcome(ctx, a.owner(), token, e.Seq, EffectSteer,
			steerFailedPayload(requestID, reason)); err != nil {
			if a.steerCloseRace(err) {
				return nil
			}
			return err
		}
		if sd != nil {
			delete(sd.written, e.Seq)
		}
	}
	return nil
}

// steerCloseRace reports whether a steer outcome refusal means the run moved
// under the completion guard (a halt owns the close, or the run closed), so
// the completion path's own fence surfaces the real answer — never a second
// error over the halt's fold.
func (a *Agent) steerCloseRace(err error) bool {
	return errors.Is(err, journal.ErrTransition) ||
		errors.Is(err, journal.ErrTerminalState) ||
		errors.Is(err, journal.ErrStaleToken)
}

// steerBoundaryOpen reports whether a correction queued at queuedTS may be
// written to the child now, and the boundary stamp it is written at
// (SPEC-044 CDT-828 AC1).
//
// The boundary is the next tool frame on the stream, or the next turn end,
// whichever comes first. Both readings are stamps the capture decoded off the
// child's own output, so the agent never parses host output to answer this. The
// S29 recording names the tool frame as the only mid-turn boundary a client can
// see: that single 45-minute turn carried 219 `tool_call` frames and 437
// `tool_call_update` frames, and no other client-visible event between them.
//
// A host whose spec names no tool-boundary frame, and a runner that carries no
// capture at all, answer named=false: that transport has no boundary to wait
// for, so the gate fails open and the write stays the delivery on this tick
// (P-CC-C, P-OMP-C-C). A stamp at or after the intent row's stamp is the
// boundary: both stamps are canonical UTC RFC3339 seconds, so the comparison is
// a string compare.
//
// The idle leg (SPEC-058 AC1) rides after both stamp checks: an idle session
// emits no boundary frame, so a correction queued inside the idle window has
// no stamp to wait for and the gate opens with no stamp — the write payload
// stays the stampless {"delivered": true} shape (Q6). idle is the tick's
// snapshot of Capture.Idle() (idle && named), so an unnamed host always
// carries idle=false and its path is unchanged (Q5).
func (a *Agent) steerBoundaryOpen(runID, queuedTS string, idle bool) (string, bool) {
	toolTS, named := a.capturedToolBoundary(runID)
	if !named {
		return "", true
	}
	if toolTS != "" && toolTS >= queuedTS {
		return toolTS, true
	}
	if turnTS := a.capturedTurnEndTS(runID); turnTS != "" && turnTS >= queuedTS {
		return turnTS, true
	}
	if a.completedTurnIdleOpen(runID) {
		return "", true
	}
	if idle {
		return "", true
	}
	if _, asked := a.capturedAsk(runID); asked {
		// The open question is itself a boundary (SPEC-059 ### CDT-883 AC2): the
		// host sits mid-turn waiting for the answer, so the answer frame is that
		// tool call's result and rides now — a queued answer would sit past the
		// queue bound on a host that streams nothing while it waits.
		return "", true
	}
	return "", false
}

// steerInjectedPayload is the outcome of a correction the host session took:
// the frame's request id, the landing stamp, and the answer stamp — the
// transport's own witness that the session consumed the frame
// (SPEC-044 CDT-828 AC2).
func steerInjectedPayload(requestID int, at string) map[string]any {
	return map[string]any{
		"delivered":  true,
		"injected":   true,
		"at":         at,
		"request_id": requestID,
	}
}

// steerWritePayload is the outcome of a correction written on a transport with
// no per-frame answer. The payload stays the shipped shape, so the
// probe-proven hosts record exactly what they recorded before; boundary is the
// CDT-828 AC2 landing stamp and rides only when the stream named one.
func steerWritePayload(boundary string) map[string]any {
	if boundary == "" {
		return map[string]any{"delivered": true}
	}
	return map[string]any{"delivered": true, "boundary": boundary}
}

// closeSteerFailed closes one steer pair as not delivered, naming the write
// failure (SPEC-044 CDT-828 AC2: an errored write reads failed).
func (a *Agent) closeSteerFailed(ctx context.Context, m *run.Machine, token, seq int64,
	cause error) error {
	_, err := m.Outcome(ctx, a.owner(), token, seq, EffectSteer,
		map[string]any{"delivered": false, "error": cause.Error()})
	return err
}

// stopAdmission rebuilds the release contract for the stop verb (SPEC-044
// CDT-721-C4): the queue refuses a release that names no host, and Stop
// carries only a run id, so the host and model ride the ledger's own row —
// the release names what the grant recorded. nil means the ledger carries
// nothing to release (the start named no host, or the run never reached
// the gate).
func (a *Agent) stopAdmission(ctx context.Context, eng *journal.Engine, st *journal.State) *admission {
	adm := a.admitter(eng)
	slots, err := adm.Slots(ctx)
	if err != nil {
		return nil
	}
	for _, s := range slots {
		if s.RunID != st.RunID || s.Runner != st.RunID || s.Host == "" {
			continue
		}
		model := s.Model
		if model == "" {
			model = st.Model
		}
		return &admission{adm: adm, token: st.Token,
			req: queue.Request{RunID: st.RunID, Runner: st.RunID, Model: model, Host: s.Host}}
	}
	return nil
}

// Stop stops a run: the intent row first, then SIGTERM, then SIGKILL after
// the grace, then the outcome row and the named halt operator_halt. It is the
// only producer of halted:operator_halt (SPEC-044 M8). It usually runs in a
// process other than the supervisor — the pidfile is the handover between the
// two — and the supervising process, on seeing the unanswered stop intent,
// steps aside. The `node-agent start` signal path calls it in-process for the
// same result.
//
// A claimed run takes the verb too (SPEC-045 M4): it holds no recorded runner
// yet, so nothing is signalled and nothing that implies a signal is journaled —
// the stop is the named halt alone.
//
// A run parked on its halt card takes the verb too (SPEC-044 CDT-731 AC7):
// the same signal path stops the live session the park kept, the close
// releases the slot the card-halt leg held (D8), and the operator halt lands
// on the parked state — the fold's one halt-to-halt edge. No intent or
// outcome row rides: the fold refuses side-effect rows from a halt state, so
// the close's only rows are the release and the halt, and the resident
// supervision loop ends on the close.
func (a *Agent) Stop(ctx context.Context, eng *journal.Engine, runID string, grace time.Duration) error {
	if grace < 0 {
		return fmt.Errorf("%w: %s", ErrGraceInvalid, grace)
	}
	if err := validRunID(runID); err != nil {
		return err
	}
	m := run.New(eng, runID)
	if a.Now != nil {
		m.Now = a.Now
	}
	st, replayErr := m.State(ctx)
	if replayErr != nil {
		raw, rawErr := m.RawState(ctx)
		if raw == nil {
			if rawErr != nil {
				return rawErr
			}
			return replayErr
		}
		st = raw
		if st.IsTerminal() {
			return fmt.Errorf("%w: %s is %s", ErrNotRunning, runID, st.Name())
		}
		if st.Status == journal.StatusHalted && st.Halt != nil &&
			st.Halt.Reason == run.ReasonOperatorHalt {
			removeRunFiles(runID)
			return nil
		}
		ad := a.stopAdmission(ctx, eng, st)
		m.Slots = ad.releaser()
		if rec, err := readPIDFile(runID); err == nil && rec.RunnerPID > 0 {
			if proc, err := a.stopHandle(rec, runID, true); err == nil {
				_ = proc.Stop(grace)
			}
		}
		owner := run.RawRecoveryOwner(st, st.Owner, a.owner())
		if err := m.HaltWithoutReplay(ctx, owner, st.Token, run.ReasonOperatorHalt,
			"stopped by the operator during replay recovery"); err != nil {
			return err
		}
		removeRunFiles(runID)
		return nil
	}
	if st.IsTerminal() {
		return fmt.Errorf("%w: %s is %s", ErrNotRunning, runID, st.Name())
	}
	if st.Status == journal.StatusHalted && st.Halt != nil &&
		st.Halt.Reason == run.ReasonOperatorHalt {
		removeRunFiles(runID)
		return nil
	}
	ad := a.stopAdmission(ctx, eng, st)
	m.Slots = ad.releaser()
	if st.Status == journal.StatusNew {
		// A run with rows and no claim — the release-watch episode shape — is
		// stopped by claiming it and landing the named halt (CDT-920 AC6).
		token, err := m.Claim(ctx, a.owner(), st.Ticket, st.Workflow, st.Model)
		if err != nil {
			return err
		}
		if err := m.Halt(ctx, a.owner(), token, run.ReasonOperatorHalt,
			"stopped by the operator before the run started"); err != nil {
			return err
		}
		a.freeSlot(ctx, ad)
		removeRunFiles(runID)
		return nil
	}
	if st.Status == journal.StatusClaimed {
		if err := m.Halt(ctx, st.Owner, st.Token, run.ReasonOperatorHalt,
			"stopped by the operator before the run recorded a runner"); err != nil {
			return err
		}
		a.freeSlot(ctx, ad)
		removeRunFiles(runID)
		return nil
	}
	parked := st.IsParked()
	askPark := st.IsParkedAsk()
	if st.IsSuspended() {
		token, err := m.Claim(ctx, a.owner(), st.Ticket, st.Workflow, st.Model)
		if err != nil {
			return err
		}
		if err := m.Halt(ctx, a.owner(), token, run.ReasonOperatorHalt,
			"stopped by the operator while suspended"); err != nil {
			return err
		}
		removeRunFiles(runID)
		return nil
	}
	halted := st.Status == journal.StatusHalted
	if st.Status != journal.StatusRunning && !halted {
		return fmt.Errorf("%w: %s is %s", ErrNotRunning, runID, st.Name())
	}
	// States handled above: new, claimed, suspended, halted, and running.
	owner, token := st.Owner, st.Token
	if halted {
		if err := m.Beat(ctx, owner, token); err != nil {
			owner = a.owner()
			token, err = m.Claim(ctx, owner, st.Ticket, st.Workflow, st.Model)
			if err != nil {
				return err
			}
		}
	}
	rec, recErr := readPIDFile(runID)
	if recErr != nil {
		return recErr
	}
	if rec.RunnerPID <= 0 {
		a.freeSlot(ctx, ad)
		if err := m.Halt(ctx, owner, token, run.ReasonOperatorHalt,
			"stopped by the operator before the run recorded a runner"); err != nil {
			return err
		}
		removeRunFiles(runID)
		return nil
	}
	stopIntent := map[string]any{"grace_s": int64(grace / time.Second), "pid": rec.RunnerPID}
	proc, err := a.stopHandle(rec, runID, parked || halted)
	if err != nil {
		return err
	}
	if rec.ShimSocket != "" {
		stopIntent["shim"] = rec.ShimSocket
	}
	if rec.Container != "" {
		stopIntent["container"] = rec.Container
	}
	stop := func() error { return proc.Stop(grace) }
	if !halted {
		seq, _, err := m.Intent(ctx, owner, token, fmt.Sprintf("agent:stop:%s#1", runID),
			EffectStop, stopIntent)
		if err != nil {
			return err
		}
		_ = stop()
		outcome := map[string]any{"stopped": true}
		if rec.Container != "" {
			outcome["container"] = rec.Container
		}
		if _, err := m.Outcome(ctx, owner, token, seq, EffectStop, outcome); err != nil {
			return err
		}
	} else {
		_ = stop()
	}
	a.freeSlot(ctx, ad)
	detail := fmt.Sprintf("stopped by the operator (pid %d)", rec.RunnerPID)
	if parked {
		waited := "halt card"
		if askPark {
			waited = "open question"
		}
		detail = fmt.Sprintf("stopped by the operator (pid %d) while the run waited on its %s",
			rec.RunnerPID, waited)
	}
	if err := m.Halt(ctx, owner, token, run.ReasonOperatorHalt, detail); err != nil {
		return err
	}
	removeRunFiles(runID)
	return nil
}

// stopHandle is the plane's one stop-handle selection: the seam a recorded run's
// host is reached through, named by the run's own pidfile — the shim socket that
// owns the runner and its transient scope, the container stopped by name, the
// runner's own pid, or no runner at all. The operator stop and the finished-run
// close select it here, so the two never carry two dispatches of the same three
// arms (SPEC-044 CDT-829 AC5, ### CDT-859 AC3).
//
// tolerateDead is the arm a close that outlives its host needs: a pid the OS no
// longer knows is nothing-to-stop, not a refusal — the parked close (CDT-731 AC7)
// and the finished close (CDT-859 AC3, the ACP host that never exits) both land
// on it. A stop of a live run keeps the refusal: a runner that vanished under it
// is the takeover's case, never a silent no-op.
func (a *Agent) stopHandle(rec pidRecord, runID string, tolerateDead bool) (Process, error) {
	switch {
	case rec.ShimSocket != "":
		// SPEC-044 CDT-829 AC5: a shim-owned run stops through its shim, which
		// ends the runner and its transient scope and removes the socket. A
		// signal past the shim would orphan both.
		return &shimHandle{socket: rec.ShimSocket, pid: rec.RunnerPID}, nil
	case rec.Container != "":
		// A container run is stopped by name: the container outlives its
		// client process, so the recorded pid reaches only the client.
		cs, ok := a.Runner.(containerStopper)
		if !ok {
			return nil, fmt.Errorf("%w: run %s recorded container %q but this node does not select the container runner",
				ErrNoRunnerSelected, runID, rec.Container)
		}
		return &containerHandle{cs: cs, container: rec.Container, pid: rec.RunnerPID}, nil
	case rec.RunnerPID > 0:
		p, err := FindProcess(rec.RunnerPID)
		if err != nil {
			if tolerateDead && errors.Is(err, ErrNotRunning) {
				return &noRunnerHandle{}, nil
			}
			return nil, err
		}
		return p, nil
	default:
		return &noRunnerHandle{}, nil
	}
}

// Steer records a control message for a run and hands it to the supervising
// process, which delivers it to the runner process at its next step boundary
// and closes the intent with the outcome row. When the run's heartbeat is
// past its stall limit the delivery cannot be guaranteed: the intent stays
// recorded for the recovery agent, and ErrSteerLost is returned.
func (a *Agent) Steer(ctx context.Context, eng *journal.Engine, runID, message string) error {
	return a.SteerFrame(ctx, eng, runID, message, nil)
}

// recordedRunnerLive proves the pidfile can back a resume. A container's
// client can exit while its container remains live, so Docker answers that case.
func (a *Agent) recordedRunnerLive(runID string, rec pidRecord) (bool, error) {
	if rec.Container != "" {
		cs, ok := a.runRunner(runID).(containerStopper)
		if !ok {
			return false, ErrNoRunnerSelected
		}
		return cs.ContainerRunning(rec.Container)
	}
	return rec.RunnerPID > 0 && probePID(rec.RunnerPID) == processAlive, nil
}

// SteerFrame is the steer verb with the journaled seq in hand
// (SPEC-044 ### CDT-854 AC1): render turns the message into the host's wire
// frame and receives the seq of the `agent.steer` intent row this verb journals
// for the correction, so the injected frame can carry the seq the session needs
// to link the card it writes from that correction. render is nil for a plain
// control message, whose frame is the message itself.
//
// The seq is the journal's, never a counter this process keeps: the link law
// reads the row, so the number the session writes into its card has to be the
// row's own seq.
func (a *Agent) SteerFrame(ctx context.Context, eng *journal.Engine, runID, message string,
	render func(seq int64) string) error {
	if message == "" {
		return fmt.Errorf("%w: steer needs a message", journal.ErrInvalid)
	}
	if render != nil {
		if render(1) == "" {
			return fmt.Errorf("%w: steer frame renderer produced an empty frame", journal.ErrInvalid)
		}
	}
	if err := validRunID(runID); err != nil {
		return err
	}
	// The whole record-then-append sequence is serialized: two concurrent
	// steers must not derive the same sequence number n.
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	m := run.New(eng, runID)
	if a.Now != nil {
		m.Now = a.Now
	}
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	// The pidfile read rides ahead of the resume door: a resume must never
	// land unbacked. A correction on a run whose recorded runner is already
	// gone refuses here, before the run_resumed row moves the state to a
	// running no supervisor carries.
	rec, err := readPIDFile(runID)
	if err != nil {
		return err
	}
	if rec.RunnerPID <= 0 {
		// The pre-pidfile window: no recorded process, nothing to deliver to.
		return fmt.Errorf("%w: %s has no recorded runner pid yet", ErrNotRunning, runID)
	}
	if st.Status != journal.StatusRunning {
		live, liveErr := a.recordedRunnerLive(runID, rec)
		if liveErr != nil {
			return liveErr
		}
		if !live {
			return fmt.Errorf("%w: %s has no live runner process", ErrNotRunning, runID)
		}
	}
	// The answer mark (SPEC-059 ### CDT-883 AC2): a steer that arrives while the
	// run's capture holds a question open IS that question's answer — from the
	// ask park, from the card park AC4 leaves behind (the workflow halt moved
	// the park, the question stayed open at the capture), and from a running
	// read that shows the ask in needs_operator. The verb marks the request id
	// here, before the resume row and before the intent row, and binds the same
	// id into the intent payload, so no supervision tick between the verb and
	// the frame write parks the run on the superseded ask. The mark rides the
	// request id, so the session's next question parks on its own. A verb that
	// dies between this mark and its intent row leaves the run running with the
	// question open at the host, which is the stalled/no-progress reading's own
	// close, never a second park of the answered halt.
	ask, asked := a.capturedAsk(runID)
	if asked {
		a.noteAskAnswered(runID, ask.RequestID)
	}
	if st.Status != journal.StatusRunning {
		// The resume door (SPEC-044 CDT-731 AC3): a correction on a run
		// parked at halted:workflow_halt resumes before it steers — the run
		// is the operator's question, and the answer is a steer. The live
		// lease token the steer verb already carries journals the
		// run_resumed row first, so the order is the CDT-679 AC1
		// journal-first order and the fold replays the resumed attempt. The
		// resume spends no retry budget: workflow_halt stays a budget-0
		// reason. A non-parked halt with a completed-turn session is also a
		// resume door: the correction must reach that live session rather than
		// sit queued until the five-minute bound.
		idle, idleNamed := a.capturedIdle(runID)
		completedIdle := a.completedTurnIdleOpen(runID)
		if !st.IsParked() && !((idleNamed && idle || completedIdle) && !asked) {
			return fmt.Errorf("%w: %s is %s", ErrNotRunning, runID, st.Name())
		}
		if st.Status == journal.StatusHalted {
			if err := m.ResumeCorrection(ctx, st.Owner, st.Token); err != nil {
				return err
			}
		} else if err := m.Resume(ctx, st.Owner, st.Token); err != nil {
			return err
		}
		if ad := a.stopAdmission(ctx, eng, st); ad != nil {
			proceed, err := a.admit(ctx, m, ad)
			if err != nil {
				return err
			}
			if !proceed {
				return fmt.Errorf("%w: run %s did not re-enter admission", ErrNotRunning, runID)
			}
		}
		// The resume moved the state: the steer proceeds on the resumed
		// attempt — its fresh boundary and heartbeat age, and the recorded
		// effects the steer count derives from.
		if st, err = m.State(ctx); err != nil {
			return err
		}
		if a.steerResumeHook != nil {
			a.steerResumeHook(runID)
		}
	}
	_, _, lost := st.StallReading(nowOr(a.Now))

	n := countEffects(st, EffectSteer) + 1
	key := fmt.Sprintf("agent:steer:%s#%d", runID, n)
	// The intent row keeps the plain message, so RunStatus.corrections reads the
	// operator's ruling, not its wire frame. When the verb answers an open ask
	// it also binds the request id, so a takeover's supervision reads this row
	// as THIS ask's answer (askAnswerQueued), not any queued correction.
	intent := map[string]any{"message": message}
	if asked {
		intent["ask_request_id"] = ask.RequestID
	}
	seq, _, err := m.Intent(ctx, st.Owner, st.Token, key, EffectSteer, intent)
	if err != nil {
		return err
	}
	// The frame is rendered from the row's own seq: the seq the session reads
	// out of the injected frame is the seq its card must name to stand
	// (SPEC-044 ### CDT-854 AC1).
	frame := message
	if render != nil {
		frame = render(seq)
		if frame == "" {
			// The same close the steer-line failure below makes: a pair with no
			// frame to write is a pair that will never be delivered.
			_, _ = m.Outcome(ctx, st.Owner, st.Token, seq, EffectSteer,
				map[string]any{"delivered": false, "error": "empty steer frame"})
			return fmt.Errorf("%w: steer frame renderer produced an empty frame",
				journal.ErrInvalid)
		}
	}
	if err := appendSteerLine(runID, n, frame); err != nil {
		// Close the intent: a steer whose line never reached the control
		// file must not stay pending — the delivery loop would wait on it
		// forever.
		_, _ = m.Outcome(ctx, st.Owner, st.Token, seq, EffectSteer,
			map[string]any{"delivered": false, "error": err.Error()})
		return err
	}
	if lost {
		return ErrSteerLost
	}
	return nil
}

// StatusReport is one status reading.
type StatusReport struct {
	RunID    string `json:"run_id"`
	State    string `json:"state"`
	Owner    string `json:"owner,omitempty"`
	Token    int64  `json:"token,omitempty"`
	Model    string `json:"model,omitempty"`
	Stint    int    `json:"stint,omitempty"`
	BeatTS   string `json:"last_heartbeat_ts,omitempty"`
	BeatAgeS int64  `json:"heartbeat_age_s,omitempty"`

	// Runner and its selection source; empty when the node has none.
	Runner string `json:"runner,omitempty"`
	Source string `json:"runner_source,omitempty"`

	// PID is the live runner process recorded for the run, and PIDState its
	// liveness (alive, dead, or unknown), from the record-ownership reality
	// probe (control-plane/reconcile/reality.go § ProcessState). On a
	// container run the pid is the Docker client's; Container carries the
	// session container's name and PIDState its liveness.
	PID       int    `json:"pid,omitempty"`
	PIDState  string `json:"pid_state,omitempty"`
	Container string `json:"container,omitempty"`

	// ShippedLegStop names where the shipped close leg stopped on the run's last
	// poll tick (SPEC-044 CDT-823 AC3): "ship card", "ended turn", or "master
	// commit" — the signal that refused. Empty is a leg standing on all three,
	// and a run this process does not supervise answers empty too: the reading
	// lives with the supervision that computes it, so it never depends on a
	// record store that can refuse the write.
	ShippedLegStop string `json:"shipped_leg_stop,omitempty"`

	// Journaled reports whether this reading was itself recorded in the
	// journal: true only on a running run, the one state where a side_effect
	// row is replayable.
	Journaled bool `json:"journaled"`
}

// Status reads a run. On a running run it journals its reading first —
// intent, then the read, then the outcome row — so even a status surface
// leaves its trail in order; on any other state it is a pure read and
// Journaled says so.
func (a *Agent) Status(ctx context.Context, eng *journal.Engine, runID string) (StatusReport, error) {
	if err := validRunID(runID); err != nil {
		return StatusReport{}, err
	}
	m := run.New(eng, runID)
	if a.Now != nil {
		m.Now = a.Now
	}
	st, err := m.State(ctx)
	if err != nil {
		return StatusReport{}, err
	}
	cfg, err := Load(nil, nil)
	if err != nil {
		return StatusReport{}, err
	}
	rep := StatusReport{
		RunID:  runID,
		State:  st.Name(),
		Owner:  st.Owner,
		Token:  st.Token,
		Model:  st.Model,
		Stint:  st.Stint,
		BeatTS: st.HeartbeatTS,
		Source: cfg.Source,
	}
	if cfg.Raw != "" && !cfg.Selected() {
		// A selection that does not name a known runner is reported as read,
		// so a typo is visible on the status surface.
		rep.Runner = cfg.Raw
	} else if cfg.Selected() {
		rep.Runner = string(cfg.Runner)
	}
	// The shipped close leg's own reading, from the supervision that owns the run
	// (SPEC-044 CDT-823 AC3): a run that will not close names its missing signal
	// here, keyed to the tick that changed it.
	if stop, _, ok := a.legStopOf(runID); ok {
		rep.ShippedLegStop = stop
	}
	if rec, err := readPIDFile(runID); err == nil && rec.RunnerPID > 0 {
		rep.PID = rec.RunnerPID
		rep.PIDState = probePID(rec.RunnerPID)
		if rec.Container != "" {
			// A container outlives its client process; Docker's own liveness
			// reading is the state that matters. A node whose selection
			// reverted to native cannot read it — fail closed like Stop and
			// Supervise instead of reporting the client process's state.
			cs, ok := a.Runner.(containerStopper)
			if !ok {
				return StatusReport{}, fmt.Errorf("%w: run %s recorded container %q but this node does not select the container runner",
					ErrNoRunnerSelected, runID, rec.Container)
			}
			rep.Container = rec.Container
			if live, err := cs.ContainerRunning(rec.Container); err == nil {
				if live {
					rep.PIDState = processAlive
				} else {
					rep.PIDState = processDead
				}
			}
		}
	}
	if st.Status == journal.StatusRunning {
		n := countEffects(st, EffectStatus) + 1
		key := fmt.Sprintf("agent:status:%s#%d", runID, n)
		seq, _, err := m.Intent(ctx, st.Owner, st.Token, key, EffectStatus,
			map[string]any{"state": st.Name()})
		if err != nil {
			return rep, err
		}
		if _, err := m.Outcome(ctx, st.Owner, st.Token, seq, EffectStatus,
			map[string]any{"state": st.Name(), "pid": rep.PID}); err != nil {
			return rep, err
		}
		rep.Journaled = true
	}
	if st.HeartbeatTS != "" {
		if t, err := journal.ParseTS(st.HeartbeatTS); err == nil {
			rep.BeatAgeS = int64(nowOr(a.Now).Sub(t) / time.Second)
		}
	}
	return rep, nil
}

// resolveCommand takes the host CLI from the verb when given, else from the
// node config. Nowhere means refuse.
func (a *Agent) resolveCommand(req StartRequest) (string, []string, error) {
	if req.Command != "" {
		return req.Command, req.Args, nil
	}
	cfg, err := Load(nil, nil)
	if err != nil {
		return "", nil, err
	}
	if cfg.Command == "" {
		return "", nil, fmt.Errorf("%w: set --command or the command key of the node config", ErrNoCommand)
	}
	return cfg.Command, req.Args, nil
}

// pidRecord is the live-process record of one run: the runner process and the
// agent supervising it. RunnerType and Container record which runner owns
// the run — a container outlives its client process, so the adoption policy
// and the stop verb need the container name to reach it. Records written
// before CDT-647 carry neither field and read as native runs.
type pidRecord struct {
	RunnerPID     int        `json:"runner_pid"`
	SupervisorPID int        `json:"supervisor_pid"`
	StartedTS     int64      `json:"started_unix"`
	RunSeq        int64      `json:"run_seq,omitempty"`
	RunnerType    RunnerType `json:"runner_type,omitempty"`
	Container     string     `json:"container,omitempty"`
	// ShimSocket is the socket of the shim that owns this runner
	// (SPEC-044 CDT-829 AC5): the stop verb and the orphan kill reach the
	// runner through it, never as a signal past the shim, which would orphan
	// the runner and its transient scope. Empty is a run the shim does not
	// own — the native child spawn, the container runner, and every record
	// written before CDT-829.
	ShimSocket string `json:"shim_socket,omitempty"`
}

// live reports whether the recorded supervisor is alive. A dead supervisor's
// record is a stale handover, not a live run.
func (r pidRecord) live() bool { return probePID(r.SupervisorPID) == processAlive }

func (a *Agent) refuseLiveSupervisor(ctx context.Context, m *run.Machine, req StartRequest, rec pidRecord) error {
	if !rec.live() {
		return nil
	}
	if rec.SupervisorPID == os.Getpid() {
		st, err := m.State(ctx)
		if err != nil {
			return err
		}
		if st.Status == journal.StatusHalted {
			return nil
		}
	}
	return fmt.Errorf("%w: pid %d supervises %s", ErrRunning, rec.SupervisorPID, req.RunID)
}

func probePID(pid int) string {
	if pid <= 0 {
		return processUnknown
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return processDead
	}
	switch err := p.Signal(syscall.Signal(0)); {
	case err == nil:
		return processAlive
	case errors.Is(err, os.ErrProcessDone), errors.Is(err, syscall.ESRCH):
		return processDead
	default:
		return processAlive
	}
}

// The liveness vocabulary of control-plane/reconcile/reality.go § ProcessState.
const (
	processAlive   = "alive"
	processDead    = "dead"
	processUnknown = "unknown"
)

// The exported form of the same vocabulary, for the readers that probe a
// recorded process through this package (SPEC-044 ### CDT-860 AC4).
const (
	ProcessAlive   = processAlive
	ProcessDead    = processDead
	ProcessUnknown = processUnknown
)

// pidPath is the pidfile of one run.
func pidPath(runID string) string {
	mroot, err := journal.MROOT()
	if err != nil {
		return ""
	}
	return filepath.Join(mroot, agentRunsRelPath, runID+".pid")
}

// steerPath is the steer control file of one run: one JSON line per message,
// consumed by the supervising agent.
func steerPath(runID string) string {
	mroot, err := journal.MROOT()
	if err != nil {
		return ""
	}
	return filepath.Join(mroot, agentRunsRelPath, runID+".steer")
}

type runSequenced interface {
	RunSeq() int64
}

type runSeqSetter interface {
	SetRunSeq(int64)
}

func setRunSeq(proc Process, seq int64) {
	if setter, ok := proc.(runSeqSetter); ok {
		setter.SetRunSeq(seq)
	}
}

func recordNamesProcess(rec pidRecord, proc Process) bool {
	if proc == nil || proc.PID() <= 0 || rec.RunnerPID <= 0 {
		return false
	}
	if rec.RunnerPID != proc.PID() {
		return false
	}
	if sequenced, ok := proc.(runSequenced); ok && sequenced.RunSeq() > 0 && rec.RunSeq > 0 {
		return rec.RunSeq == sequenced.RunSeq()
	}
	return true
}

func runRecordDiffers(runID string, proc Process) bool {
	if proc == nil || proc.PID() <= 0 {
		return false
	}
	rec, err := readPIDFile(runID)
	if err != nil || rec.RunnerPID <= 0 {
		return false
	}
	return !recordNamesProcess(rec, proc)
}

func latestEffectSeq(st *journal.State, effect string) int64 {
	var seq int64
	for _, e := range st.Effects {
		if e.Effect == effect && e.Seq > seq {
			seq = e.Seq
		}
	}
	return seq
}

// runAttemptDiffers fences an exit when a newer start intent exists even if
// the replacement has not written its pidfile yet.
func runAttemptDiffers(st *journal.State, proc Process) bool {
	sequenced, ok := proc.(runSequenced)
	if !ok || sequenced.RunSeq() <= 0 {
		return false
	}
	latest := latestEffectSeq(st, EffectStart)
	return latest > 0 && sequenced.RunSeq() != latest
}

// runFilesMu serializes goroutines in this process; the flock pairs also
// exclude another chiefd or node-agent process across ownership reads/writes.
// Attempt exclusion is the per-run flock alone.
var runFilesMu sync.Mutex

const runLockWait = 5 * time.Second

func lockRunRecord(runID, kind string) (func(), error) {
	path := pidPath(runID)
	if path == "" {
		return nil, fmt.Errorf("agent: pidfile path unavailable for %s", runID)
	}
	lockPath := filepath.Join(filepath.Dir(filepath.Dir(path)), runID+"."+kind+".lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(runLockWait)
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
				_ = file.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = file.Close()
			return nil, err
		}
		if !time.Now().Before(deadline) {
			_ = file.Close()
			return nil, fmt.Errorf("agent: lock run %s for %s: %w", kind, runID, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func lockRunFiles(runID string) (func(), error) {
	return lockRunRecord(runID, "files")
}

func lockRunAttempt(runID string) (func(), error) {
	return lockRunRecord(runID, "attempt")
}

func lockRunAttemptExclusive(runID string) (func(), error) {
	return lockRunAttempt(runID)
}

func writePIDRecordSerialized(runID string, rec pidRecord) error {
	runFilesMu.Lock()
	defer runFilesMu.Unlock()
	unlock, err := lockRunFiles(runID)
	if err != nil {
		return err
	}
	defer unlock()
	return writePIDRecord(runID, rec)
}

// removeRunFiles removes the live-process records of a finished run: the
// pidfile and the steer control file.
func removeRunFiles(runID string) {
	_ = os.Remove(pidPath(runID))
	_ = os.Remove(steerPath(runID))
}

// removeRunFilesOwned removes records only when they still name this
// supervision's runner. A later spawn's pidfile and steer queue are untouched.
func (a *Agent) removeRunFilesOwned(runID string, proc Process) {
	if proc == nil || proc.PID() <= 0 {
		return
	}
	runFilesMu.Lock()
	defer runFilesMu.Unlock()
	unlock, err := lockRunFiles(runID)
	if err != nil {
		return
	}
	defer unlock()
	rec, err := readPIDFile(runID)
	if err != nil || !recordNamesProcess(rec, proc) {
		return
	}
	if socketed, ok := proc.(shimSocketed); ok && rec.ShimSocket != socketed.ShimSocket() {
		return
	}
	removeRunFiles(runID)
}

// validRunID checks the safe run-id shape.
func validRunID(runID string) error {
	if !runIDRE.MatchString(runID) && !releaseEpisodeIDRE.MatchString(runID) {
		return fmt.Errorf("%w: %q must match %s", ErrRunID, runID, runIDRE)
	}
	return nil
}

// steerLine is one control message in the steer file.
type steerLine struct {
	N       int    `json:"n"`
	Message string `json:"message"`
}

// writePIDRecord records the runner and the supervisor of a run. The write
// is tmp + rename, so a reader never sees a partial record.
func writePIDRecord(runID string, rec pidRecord) error {
	path := pidPath(runID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("agent: create %s: %w", filepath.Dir(path), err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("agent: pid record: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pid-*")
	if err != nil {
		return fmt.Errorf("agent: pidfile tmp: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("agent: pidfile write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("agent: pidfile close: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}

// writePIDFile records a plain pid pair — the shape the tests and the
// pre-CDT-647 records carry.
func writePIDFile(runID string, runnerPID, supervisorPID int) error {
	return writePIDRecord(runID, pidRecord{RunnerPID: runnerPID,
		SupervisorPID: supervisorPID, StartedTS: time.Now().Unix()})
}

// readPIDFile reads the live-process record of a run. A missing record is a
// run with no recorded process.
func readPIDFile(runID string) (pidRecord, error) {
	data, err := os.ReadFile(pidPath(runID))
	if err != nil {
		if os.IsNotExist(err) {
			return pidRecord{}, nil
		}
		return pidRecord{}, fmt.Errorf("agent: read pidfile: %w", err)
	}
	var rec pidRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return pidRecord{}, fmt.Errorf("agent: pidfile is not a record: %w", err)
	}
	return rec, nil
}

// RunnerRecord is the recorded host runner of one run, read from its pidfile
// (SPEC-044 ### CDT-860 AC4). It is the runner process the run's own record
// names: not the supervisor heartbeat (`live`) and not the lease owner's
// `node-agent-<pid>`. State is the reconcile vocabulary — ProcessAlive,
// ProcessDead, ProcessUnknown — and a record this read cannot read, a run with
// no pidfile, and a record naming no runner PID all answer ProcessUnknown,
// which is never a basis for halting a run.
type RunnerRecord struct {
	RunID     string
	PID       int
	State     string
	Container string
	// Reason names why the record answers nothing: no pidfile, no runner PID,
	// an unreadable record. Empty when State is a reading of a real PID.
	Reason string
}

// ProbeRunner reads one run's pidfile and probes the runner PID it records
// (SPEC-044 ### CDT-860 AC4). The probe is the signal-0 read probePID gives —
// the same liveness reading Stop and Status take — and nothing else: no /proc
// walk, no supervisor probe, no signal.
//
// A container run answers State of the client process and names its Container:
// a container outlives its client, so a dead client process is no proof the
// runner is dead, and the caller must not halt on this reading alone.
func ProbeRunner(runID string) RunnerRecord {
	rec, err := readPIDFile(runID)
	if err != nil {
		return RunnerRecord{RunID: runID, State: processUnknown, Reason: err.Error()}
	}
	if rec.RunnerPID <= 0 {
		return RunnerRecord{RunID: runID, State: processUnknown, Container: rec.Container,
			Reason: "the run's pidfile names no runner process"}
	}
	return RunnerRecord{RunID: runID, PID: rec.RunnerPID,
		State: probePID(rec.RunnerPID), Container: rec.Container}
}

// appendSteerLine appends one control message. O_APPEND and one write keep
// concurrent verbs line-atomic.
func appendSteerLine(runID string, n int, message string) error {
	path := steerPath(runID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("agent: create %s: %w", filepath.Dir(path), err)
	}
	raw, err := json.Marshal(steerLine{N: n, Message: message})
	if err != nil {
		return fmt.Errorf("agent: steer line: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("agent: open %s: %w", path, err)
	}
	defer f.Close()
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("agent: steer append: %w", err)
	}
	return f.Sync()
}

// readSteerLines returns every control message recorded for a run. A missing
// file is no messages, not an error.
func readSteerLines(runID string) ([]steerLine, error) {
	data, err := os.ReadFile(steerPath(runID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("agent: read steer file: %w", err)
	}
	var out []steerLine
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var l steerLine
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			return nil, fmt.Errorf("agent: steer line is not a record: %w", err)
		}
		out = append(out, l)
	}
	return out, nil
}

// steerSeq reads the attempt number out of a steer intent key.
func steerSeq(key string) (int, bool) {
	_, suffix, found := strings.Cut(key, "#")
	if !found {
		return 0, false
	}
	n, err := strconv.Atoi(suffix)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// countEffects counts the intent rows of one effect name, pending or closed.
func countEffects(st *journal.State, effect string) int {
	n := 0
	for _, e := range st.Effects {
		if e.Effect == effect {
			n++
		}
	}
	return n
}

// pendingEffect reports whether an effect name has an unanswered intent.
func pendingEffect(st *journal.State, effect string) bool {
	_, found := pendingIntent(st, effect)
	return found
}

// closedByOperator reports whether the state moved to the operator halt the
// stop verb wrote — the parked run's close (SPEC-044 CDT-731 AC7). The
// resident loop ends on the close: the stop verb owns the host signal, the
// files, and the slot, so the loop steps aside without writing a row.
func closedByOperator(st *journal.State) bool {
	return st != nil && st.Status == journal.StatusHalted && st.Halt != nil &&
		st.Halt.Reason == run.ReasonOperatorHalt
}

// pendingIntent returns one unanswered intent of an effect name, the oldest
// first. At most one of each can be pending: the verbs record, act, and close
// in order, and a second stop refuses on the state.
func pendingIntent(st *journal.State, effect string) (journal.RecordedEffect, bool) {
	for _, e := range st.Effects {
		if e.Effect == effect && e.Pending() {
			return e, true
		}
	}
	return journal.RecordedEffect{}, false
}

// FindProcess returns a live process interface for pid. A dead pid answers
// ErrNotRunning: there is nothing to stop, steer, or record. pid <= 0 is
// refused outright: signal(0) would reach this agent's own process group.
func FindProcess(pid int) (Process, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("%w: pid %d", ErrNotRunning, pid)
	}
	switch probePID(pid) {
	case processDead:
		return nil, fmt.Errorf("%w: pid %d", ErrNotRunning, pid)
	default:
		return &orphanProcess{pid: pid}, nil
	}
}

// orphanProcess is a runner process this agent did not spawn — the handover
// case where the stop verb signals a process the supervising agent owns. It
// can be signalled, not steered: the stdin pipe belongs to the supervising
// agent.
type orphanProcess struct{ pid int }

func (p *orphanProcess) PID() int           { return p.pid }
func (p *orphanProcess) Done() <-chan error { return nil }
func (p *orphanProcess) Wait() error        { return nil }
func (p *orphanProcess) Steer(string) error {
	return fmt.Errorf("%w: pid %d was not spawned here", ErrNotRunning, p.pid)
}
func (p *orphanProcess) Signal(sig syscall.Signal) error {
	proc, err := os.FindProcess(p.pid)
	if err != nil {
		return err
	}
	return proc.Signal(sig)
}

// Stop on an orphan signals SIGTERM, waits a bounded grace for the exit, and
// escalates to SIGKILL. A grace of zero skips the SIGTERM, matching the
// native runner's stop. It cannot Wait the child (another process reaps it),
// so the death is confirmed by bounded polling on the liveness probe — both
// after the grace and after the SIGKILL.
func (p *orphanProcess) Stop(grace time.Duration) error {
	if grace != 0 {
		if err := p.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return fmt.Errorf("agent: stop pid %d: %w", p.pid, err)
		}
		deadline := time.Now().Add(grace)
		for time.Now().Before(deadline) {
			if probePID(p.pid) == processDead {
				return nil
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if err := p.Signal(syscall.SIGKILL); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("agent: kill pid %d: %w", p.pid, err)
	}
	deadline := time.Now().Add(killConfirmWait)
	for time.Now().Before(deadline) {
		if probePID(p.pid) == processDead {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("agent: pid %d survived SIGKILL", p.pid)
}

// nowOr is the injectable clock or the real one.
func nowOr(now func() time.Time) time.Time {
	if now != nil {
		return now().UTC()
	}
	return time.Now().UTC()
}

// clamp keeps d inside [lo, hi].
func clamp(d, lo, hi time.Duration) time.Duration {
	if d < lo {
		return lo
	}
	if d > hi {
		return hi
	}
	return d
}

// exitCode reads the exit code out of a wait result.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	// The shim-backed runner reports the runner's code through its own exit
	// error (SPEC-044 CDT-829): any carrier of the code answers, so the
	// supervision loop reads one exit vocabulary for both runners.
	var coder interface{ ExitCode() int }
	if errors.As(err, &coder) {
		return coder.ExitCode()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}
