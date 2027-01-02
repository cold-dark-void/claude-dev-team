package chief

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/acpwire"
	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/lifecycle"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// Surface is one existing plugin Surface the Chief routes to. The Chief
// invokes the Surface — it never reimplements one: the ticket record is
// written by the plugin's own ticket verbs, and the run executes the Surface
// through the C6 host adapter and the node agent.
type Surface struct {
	// Kind is the route kind the API accepts.
	Kind string `json:"kind"`
	// Name is the Surface's name as a caller says it.
	Name string `json:"name"`
	// Path is the plugin file the Surface lives at.
	Path string `json:"path"`
}

// surfaces is the closed route set: the three routes of CDT-650 AC1 plus the
// existing-ticket route SPEC-045 M1 adds by amendment. Every path is a real
// plugin file.
var surfaces = map[string]Surface{
	"defect": {"defect", "debug", "skills/debug/SKILL.md"},
	"idea":   {"idea", "brainstorm", "skills/brainstorm/SKILL.md"},
	"epic":   {"epic", "epic", "skills/epic/SKILL.md"},
	"ticket": {"ticket", "orchestrate", "skills/orchestrate/SKILL.md"},
}

// RouteKinds is the closed route-kind set, in AC order.
var RouteKinds = []string{"defect", "idea", "epic", "ticket"}

// RunWorkflows is the closed workflow set of a ticket route, in the order the
// Run a ticket dialog lists it (SPEC-056 ### CDT-869 AC4). Each name is a real
// plugin Surface the Chief invokes; the field is the operator's choice of
// which one a ticket rides.
var RunWorkflows = []string{"orchestrate", "kickoff", "epic", "debug"}

// defaultRunWorkflow is the workflow a ticket route rides when the request
// names none — today's answer, byte for byte: SPEC-045 M1's /orchestrate.
const defaultRunWorkflow = "orchestrate"

// workflowSurfaces maps each workflow name of RunWorkflows to the Surface it
// runs. Three are the Surfaces the route kinds already ride; /kickoff is the
// one the dialog's choice adds. The Kind stays the route kind of the request
// that names the workflow.
var workflowSurfaces = map[string]Surface{
	"orchestrate": surfaces["ticket"],
	"kickoff":     {"ticket", "kickoff", "skills/kickoff/SKILL.md"},
	"epic":        surfaces["epic"],
	"debug":       surfaces["defect"],
}

// ticketIDRE is the run-id grammar SPEC-045 M2 pins for a ticket id: the id
// becomes both a run id and the backlog item's file name, so a path
// separator or a `..` segment never reaches either.
var ticketIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// defaultAutopilot is the token a ticket route composes when the request
// names none (SPEC-045 M3).
const defaultAutopilot = "auto"

// autopilotOff is the Run a ticket dialog's attended choice
// (SPEC-056 ### CDT-869 AC4): the run rides its Surface with the gates
// answering to the operator, so the command composes no --autopilot flag at
// all. Every other token is the plugin parser's vocabulary (SPEC-045 M3);
// "off" is the Chief's word for the absent flag, so the seam is skipped for it.
const autopilotOff = "off"

// modelSourceRequest is the model_source of a run whose model the request
// named (SPEC-056 ### CDT-869 AC4). The Model map's own sources are "map" and
// "tier-default"; a third name keeps the override answerable to its origin.
const modelSourceRequest = "request"

// advisorOn is the with_advisor value that composes the valueless
// --with-advisor flag; any other non-empty value is the model token
// (SPEC-046 M1).
const advisorOn = "true"

// SurfaceFor returns the Surface one route kind names.
func SurfaceFor(kind string) (Surface, bool) {
	s, ok := surfaces[kind]
	return s, ok
}

// DefaultStartWait is how long a route waits for the run it starts to reach
// the journal (the claim row) or the start verb to refuse, so the common
// refusals — an unsupported matrix cell, a node with no runner selected —
// come back on the route response instead of only in the run's journal.
const DefaultStartWait = 10 * time.Second

// DefaultVersion is the version an unstamped binary serves on
// GET /v1/version (SPEC-043 CDT-678 AC1): the build stamp is the only source
// of a release name, so a binary built without it says "dev" and names no
// commit.
const DefaultVersion = "dev"

// Chief is the single point of contact of control plane Option C+ (CDT-626):
// it routes work to the existing Surfaces and reports from run state. It
// holds no state of its own beyond the runs it started in this process: the
// run state is the journal's replay (AC1), the queue state is the C5 slot
// ledger, and the phone-channel record is .claude/runs/chief/notified.jsonl.
type Chief struct {
	// eng is the journal every report folds and every run rides.
	eng *journal.Engine
	// Adapter is the C6 host adapter every run starts and every correction
	// rides. The Chief adds no second path to the host session.
	Adapter *hostadapter.Adapter
	// Queue is the C5 run queue over the same journal; the reports read its
	// slot ledger.
	Queue *queue.Queue

	// Now is the clock of the checks reading. Defaults to time.Now.
	Now func() time.Time

	// StartWait bounds the route's wait for the run's first journal row.
	StartWait time.Duration

	// CorrectionDeliveryWait overrides the five-minute correction-delivery
	// bound for hermetic restart proofs. Zero uses the agent's configured bound.
	CorrectionDeliveryWait time.Duration
	// CorrectionReady is the test seam for the replacement runner's
	// session-loaded + idle ready reading. Nil reads the live capture.
	CorrectionReady func(runID string) bool

	// SID is the Intercom session id of the operator the halt pages name.
	// Empty lets the intercom CLI resolve its own sid (INTERCOM_SID, then
	// CLAUDE_SESSION_ID, then the newest transcript). chiefd never takes this
	// arm: Chief.New reads the phone channel from the record root and its
	// setting is the sid (SPEC-064 AC1).
	SID string

	// channel is the phone channel Chief.New resolved from the record root's
	// project config (SPEC-064 AC1): a configured channel pages with its sid,
	// the off arm calls nothing and records nothing, and a broken one is named
	// once. nil is a chief assembled by hand, which keeps the plain seam.
	channel *phoneChannel

	// hostname is the node this chiefd runs on, read once at construction
	// (os.Hostname): GET /v1/version serves it and the rail's foot words it
	// (CDT-763-F2 ruling T5.7, the started_unix_ms precedent — the process
	// the page talks to, never a name the page guesses).
	hostname string

	// version and commit are the build identity this Chief serves: the
	// control-plane/VERSION and short commit the binary was built from,
	// stamped in at build time (SPEC-043 CDT-678 AC1). An unstamped binary
	// keeps DefaultVersion and the empty commit — it never claims a release
	// it is not.
	version string
	commit  string

	// started is the moment this Chief was built. GET /v1/version serves it
	// as started_unix_ms so the Console's status bar can print an honest
	// uptime (CDT-763-C8 ruling H2) — the process the page is talking to,
	// never a clock the page guesses.
	started time.Time

	// baseCtx is the context the supervision of a routed run lives under —
	// the chiefd lifetime, never one HTTP request. Defaults to
	// context.Background.
	baseCtx context.Context

	// mroot resolves the record root. Defaults to journal.MROOT.
	mroot func() (string, error)

	// provMu guards provServed — the provenance pass's refusals that the journal
	// cannot carry (a terminal run's card, a card naming no run of its ledger),
	// kept for the run row and run detail until the next pass replaces them
	// (SPEC-044 ### CDT-854 AC3 review 5).
	provMu     sync.RWMutex
	provServed map[string][]CardViolation

	// Liveness is the host-session liveness seam the idle-turn scan reads
	// (SPEC-044 ### CDT-859 AC1). nil is the built-in reader: the Grok session
	// tree, and the explicit no-reading result for every other host.
	Liveness SessionLiveness

	// FinishRun is the close of a run the idle scan proved finished
	// (SPEC-044 ### CDT-859 AC3): the node agent's own close order, reached
	// through the adapter. nil closes nothing — the finding is then all that
	// lands, which is the shape of a Chief with no node agent.
	FinishRun func(ctx context.Context, runID string, res agent.FinishedSignal) error

	// Report is where the watch names what an operator must see and the journal
	// records nothing: a finished-run close the run's own record refused is the
	// one case (SPEC-044 ### CDT-859 AC3 — the finding is silent by design, a
	// close that keeps failing is not). NewWithAdapter defaults it to the
	// process's own stderr, which is chiefd's operator channel; a nil writer
	// writes nothing, so WithReport(nil) and a Chief assembled by hand stay
	// silent (the silence arm cdt859_idleturn_test.go pins).
	Report io.Writer

	// idleBound overrides DefaultIdleTurnBound for the idle-turn scan
	// (SPEC-044 ### CDT-859 AC2's test seam). 0 is the named default.
	idleBound time.Duration
	// brokenToolChainIdleBound overrides the zero-default broken-chain bound
	// for hermetic proofs. Zero uses the named immediate-scan default.
	brokenToolChainIdleBound time.Duration

	// idleMu guards idleServed — the idle-turn findings of the last pass, the
	// serve GET /v1/checks reads. An episode the last pass did not re-prove is
	// gone from it, which is what clears the flag when the session resumes.
	idleMu     sync.RWMutex
	idleServed map[string]IdleTurn
	// idleReported counts the close refusals already named on the operator
	// writer, so a standing refusal is one line (reportIdleCloses).
	idleReported map[string]bool

	// The recovery-ladder seams (SPEC-044 ### CDT-860 AC1): the named defaults
	// in recovery.go, each overridable by a test. A zero value is the default.
	//
	// ladderCeilings overrides one ladder's step ceiling; idleSecondNudge is
	// AC2's gap between the two nudges; modelProbeEvery is AC6's probe cadence;
	// modelOutageAsk is AC6's question bound; handshakeBootAllowance is the
	// per-boot handshake retry allowance (SPEC-080 CDT-962 AC1).
	ladderCeilings         map[string]int
	idleSecondNudge        time.Duration
	modelProbeEvery        time.Duration
	modelOutageAsk         time.Duration
	handshakeBootAllowance int
	// handshakeBackoff is the injected test seam for the halt-row floors;
	// zero selects the DefaultHandshakeRetryBackoffs handshake schedule and
	// DefaultCorrectionRestartBackoff (60 s) for the CDT-967 correction-restart
	// ladder.
	handshakeBackoff time.Duration

	// hostRestartMu guards the boot pass's host-restart reading and the runs
	// this boot already claimed for their one host-restart dead-runner halt
	// (SPEC-080 CDT-962 AC6).
	hostRestartMu       sync.Mutex
	hostRestartEligible map[string]bool
	hostRestartClaimed  map[string]bool

	// ModelProbe is the read-only model-server seam the outage ladder polls
	// (SPEC-044 ### CDT-860 AC6). nil is the built-in health/models reader. It
	// issues GET requests only: chiefd makes no model call, never unlocks, and
	// never restarts a model server.
	ModelProbe ModelProbe

	// modelProbeOnce and modelProbeState carry the probe cadence's memory: the
	// last time each model server was probed and what it answered. Guarded by
	// modelMu. A chiefd restart re-probes at once, which is the fail-open-toward
	// -reading arm: the outage's own identity is its journaled step row.
	modelMu         sync.Mutex
	modelProbeState map[string]modelProbeState
	// reportNamed records that WithReport chose the operator writer, so its
	// nil is the named silence arm and only an unnamed chief takes the
	// process's stderr.
	reportNamed bool

	// pluginRoot resolves the plugin root the seams exec the plugin's own
	// CLIs from. Defaults to $MROOT — the repository checkout the service
	// runs against.
	pluginRoot func() (string, error)

	// Seams over the plugin's own CLIs — files and CLI calls only, the ADR
	// 0001 boundary. Tests inject fakes.
	tickets TicketCreator
	models  ModelResolver
	phone   Phone

	// cards is the decision-card writer seam (SPEC-056 ### CDT-871 AC4): the
	// Chief records an operator's ruling on a halt through the plugin's own
	// writer and never appends a ledger line itself.
	cards CardWriter

	// openTickets is the read-only seam of the ticket store that
	// GET /v1/tickets serves (SPEC-056 ### CDT-869 AC3). It reads the store
	// and writes nothing: the control plane owns no ticket record.
	openTickets TicketReader

	// slug is the model-slug grammar seam of the ticket route's model
	// override (SPEC-056 ### CDT-869 AC4).
	slug ModelSlugValidator

	// autopilot is the autopilot-token seam of the ticket route
	// (SPEC-045 M3): the vocabulary is the plugin's flag parser, never a
	// chief copy.
	autopilot AutopilotValidator

	// options is the run-options seam of the ticket route (SPEC-046 M3): the
	// tier, council-tier, and max-loc vocabularies are the plugin's own flag
	// parser, never a chief copy.
	options OptionsValidator

	// advisor is the advisor-token seam of the ticket route (SPEC-046 M3):
	// the model-token grammar is the plugin's own advisor parser
	// (SPEC-039 M37), never a chief copy of the charset.
	advisor AdvisorValidator

	// The post-release watch seams (SPEC-063 ### CDT-861): the CI reader, the
	// plugin updater, and the self-deployer. The built-ins are `gh`, the plugin
	// CLI with the plugin install record, and setup.sh with the served
	// /v1/version; tests inject the readings. A zero Chief keeps the built-ins.
	ci             CIWatch
	plugin         PluginUpdate
	deploy         SelfDeploy
	pluginTries    int
	deployLiveness time.Duration
	deploySetup    time.Duration
	// deployStart overrides AC4's bound (SPEC-063 ### CDT-908): the one budget
	// the checkout reads and the tool probes share. Zero is the shipped bound.
	deployStart     time.Duration
	releaseInterval time.Duration
	// deployTools is the deploy child's tool-resolution preflight (SPEC-063
	// ### CDT-908 AC4): it answers the required tools that resolve in no
	// directory of the child's environment. The built-in is a filesystem
	// lookup over the login-equivalent PATH; tests inject the reading.
	deployTools func() []string
	// deployNamedTools is the non-blocking half of the same preflight: the AC1
	// tools setup.sh names a documented fallback for (SPEC-063 ### CDT-908 AC1).
	deployNamedTools func() []string
	// deployLogTail reads the tail of one deploy log for a failed deploy's
	// question (SPEC-063 ### CDT-908 AC2). Tests inject the reading.
	deployLogTail func(path string) (string, error)

	// releaseMu guards the release watch's process memory: lastReleaseAt — the
	// cadence's cost bound — and lastReleaseWatch, the last pass's report the
	// version endpoint serves (SPEC-063 ### CDT-906 AC2). The cadence is a cost
	// bound, never a record: every durable step of the episode is journaled, so
	// a restart starts the cadence fresh and re-runs nothing the record already
	// carries.
	releaseMu        sync.Mutex
	lastReleaseAt    time.Time
	lastReleaseWatch ReleaseWatchReport

	// runnerOnce and runner resolve the node's runner selection once, so
	// every board row names the same runner.
	runnerOnce sync.Once
	runner     string

	// graphOnce, graphVal, and graphErr load the committed C3 lifecycle
	// graph once — the graph the board draws, never a second copy of it.
	graphOnce sync.Once
	graphVal  *lifecycle.Graph
	graphErr  error

	mu   sync.Mutex
	runs map[string]*runRecord

	// streams is the registry of open GET /v1/stream clients and the tail
	// cursor their fan-out reads from (SPEC-047 M1/M6). streamHub builds it on
	// first use under mu.
	streams *streamHub

	// takeoverSeen holds the takeover report lines this process already put
	// on stdout, so the repeating scan (SPEC-044 M2) does not write the same
	// skip or refusal to journald on every tick.
	takeoverSeen map[string]bool

	// Shims is the live-shim reading the takeover scan prefers: a run whose
	// shim answers is reattached through its socket, so the turn rides a
	// chiefd restart with no new attempt (SPEC-044 CDT-829 AC2). It also
	// answers the startup sweep that stops orphan shims (AC5). nil is no
	// shims at all — the pre-CDT-829 scan, which only re-spawns.
	Shims Shims

	// SuspendReport is SPEC-054 AC4's boundary-report seam: what the run's
	// live runner says the unload ends — the subagents and background shells
	// `session/load` cannot restore. The real reader is the runner's own
	// boundary reading, reached through its shim (control-plane/agent). nil is
	// D4's vacuous check: a host whose boundary exposes no such reading names
	// nothing to lose, and the host-capability matrix records that limitation.
	SuspendReport func(ctx context.Context, runID string) ([]journal.Blocker, error)

	// titleMemo memoizes the store reading for one record root: the H1 the
	// backlog item carries, and the empty string for a ticket the store names
	// no titled item for. The fold reads it on every serve (CDT-789 AC1) and
	// the store is the plugin's, so the read happens once per ticket per store
	// change, not once per serve. Guarded by mu.
	titleMemo *titleMemo

	// masterLog memoizes the master log the shipped reading matches over: the
	// record root and the master ref's on-disk state it was read under, plus
	// the per-ticket release answers resolved against it. The board reads it
	// once per halted run (SPEC-044 ### CDT-822 AC2), so it is read once per ref
	// change, never once per row. Guarded by masterMu.
	masterLog *masterLogCache

	// masterMu guards the master-log cache and serializes its refresh, so a
	// fleet of concurrent board reads starts one git process per ref change.
	masterMu sync.Mutex

	// board is the derived board cache the board reads serve from (SPEC-044
	// ### CDT-822 AC7): per run, the replayed state and the readings the
	// board folds, refreshed through the journal engine's read-side cursor on
	// every serve. Guarded by board.mu; boardcache.go owns the rules.
	board boardCache
	// boardMaxSeqFn is the test seam for a failed board refresh.
	boardMaxSeqFn func(context.Context) (int64, error)

	// rm is the read model (SPEC-062 AC4): the derived answers a serve folds —
	// the ledger cards with their provenance verdicts, the acknowledgment set,
	// the page record's delivered set, the stored terminal-run snapshots — keyed
	// on the on-disk state and the journal seq they were folded under, and
	// updated on every committed append through the engine's commit hook.
	// Guarded by rm.mu; readmodel.go and snapshot.go own the rules.
	rm readModel

	// gitRun is the master-log subprocess seam: it runs one git command over a
	// record root and answers stdout. Tests count the processes through it
	// (SPEC-044 ### CDT-822 AC4). Defaults to gitOutput.
	gitRun func(ctx context.Context, root string, args ...string) (string, error)

	// takeoverRep is the last takeover scan's report: the skips (M5) and
	// refusals (M6) it named. Checks projects it per run so a run the scan
	// did not take over is named on GET /v1/checks (AC5). Guarded by mu.
	takeoverRep TakeoverReport

	// notifyMu serializes the halt scan and its pages: two scans must not
	// page the same halt twice.
	notifyMu sync.Mutex

	// correctionRestartMu serializes correction-repair ticks for one chiefd.
	correctionRestartMu      sync.Mutex
	correctionRestartWaiting map[string]bool

	// pageMu guards pageHook — the page record's read-byte seam (SPEC-062
	// ### CDT-897 AC1). It is a separate lock because the reader counts bytes
	// while it holds no other.
	pageMu   sync.Mutex
	pageHook PageReadHook

	// answeredRead is the takeover-answered reading of the halt scan —
	// takeoverAnswered itself. It is a seam like the others: a test drives it
	// to land a re-spawn between the scan's first read and its pre-page
	// re-read, the one-shot page window CDT-664 closes.
	answeredRead func(context.Context, HaltReport) (bool, error)
}

// runRecord is one run the chief started: the host its session rides and the
// session-id capture from the start.
type runRecord struct {
	Host hostadapter.Host
	Cap  *hostadapter.Capture
}

// Option configures a chief.
type Option func(*Chief)

// WithNow sets the checks clock.
func WithNow(now func() time.Time) Option { return func(c *Chief) { c.Now = now } }

// WithBaseContext sets the context the supervision of a routed run lives
// under — the service lifetime, never one HTTP request.
func WithBaseContext(ctx context.Context) Option {
	return func(c *Chief) { c.baseCtx = ctx }
}

// WithVersion stamps the build identity GET /v1/version serves (SPEC-043
// CDT-678 AC1) — the values chiefd carries in from -ldflags -X. An empty
// version is the unstamped build: it answers DefaultVersion and the commit it
// carries, never a release name.
func WithVersion(version, commit string) Option {
	return func(c *Chief) {
		if version == "" {
			version = DefaultVersion
		}
		c.version = version
		c.commit = commit
	}
}

// WithPluginRoot points the plugin-CLI seams at one plugin root. The
// default is defaultPluginRoot: the $MROOT checkout itself, refused unless
// it carries the dev-team manifest.
func WithPluginRoot(dir string) Option {
	return func(c *Chief) {
		c.pluginRoot = func() (string, error) { return dir, nil }
	}
}

// WithStreamClientsCap sets the open-stream ceiling of GET /v1/stream
// (SPEC-047 M6): a stream request that arrives at the cap answers 503 before
// any stream byte. A non-positive value keeps DefaultStreamClientsCap.
func WithStreamClientsCap(n int) Option {
	return func(c *Chief) {
		if n <= 0 {
			n = DefaultStreamClientsCap
		}
		c.streamHub().cap = n
	}
}

// WithStreamPoll sets the journal tail interval of GET /v1/stream
// (SPEC-047 M2): one EventsAfter per tick serves every open stream. A
// non-positive value keeps DefaultStreamPoll.
func WithStreamPoll(d time.Duration) Option {
	return func(c *Chief) {
		if d <= 0 {
			d = DefaultStreamPoll
		}
		c.streamHub().poll = d
	}
}

// defaultPluginRoot resolves the plugin root from $MROOT and refuses a
// non-dev-team checkout: chiefd is deployed on a dev-team checkout and the
// seams exec the plugin's own CLIs from it. The refusal is typed and
// visible — on a foreign checkout the pages fail and retry (the AC5 phone
// channel), they never fail silently.
func defaultPluginRoot() (string, error) {
	root, err := journal.MROOT()
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
	if err != nil {
		return "", fmt.Errorf("%w: %s carries no dev-team plugin manifest: %v",
			ErrNoPluginRoot, root, err)
	}
	var manifest struct {
		Name string `json:"name"`
	}
	if err := jsonUnmarshal(raw, &manifest); err != nil || manifest.Name != "dev-team" {
		return "", fmt.Errorf("%w: %s is not a dev-team checkout", ErrNoPluginRoot, root)
	}
	return root, nil
}

// WithTickets replaces the ticket seam.
func WithTickets(t TicketCreator) Option { return func(c *Chief) { c.tickets = t } }

// WithModelMap replaces the Model map seam.
func WithModelMap(m ModelResolver) Option { return func(c *Chief) { c.models = m } }

// WithPhone replaces the phone seam.
func WithPhone(p Phone) Option { return func(c *Chief) { c.phone = p } }

// WithAutopilot replaces the autopilot-token seam.
func WithAutopilot(v AutopilotValidator) Option {
	return func(c *Chief) { c.autopilot = v }
}

// WithOptionValidator replaces the run-options seam (SPEC-046 M3).
func WithOptionValidator(v OptionsValidator) Option {
	return func(c *Chief) { c.options = v }
}

// WithAdvisorValidator replaces the advisor-token seam (SPEC-046 M3).
func WithAdvisorValidator(v AdvisorValidator) Option {
	return func(c *Chief) { c.advisor = v }
}

// WithTicketReader replaces the read-only ticket-store seam of
// GET /v1/tickets (SPEC-056 ### CDT-869 AC3).
func WithTicketReader(r TicketReader) Option {
	return func(c *Chief) { c.openTickets = r }
}

// WithModelSlugValidator replaces the model-slug grammar seam of the ticket
// route's model override (SPEC-056 ### CDT-869 AC4).
func WithModelSlugValidator(v ModelSlugValidator) Option {
	return func(c *Chief) { c.slug = v }
}

// WithSID pins the Intercom session id of the operator channel.
func WithSID(sid string) Option { return func(c *Chief) { c.SID = sid } }

// WithCIWatch replaces the CI seam of the post-release watch
// (SPEC-063 ### CDT-861 AC2–AC4).
func WithCIWatch(w CIWatch) Option { return func(c *Chief) { c.ci = w } }

// WithPluginUpdate replaces the plugin-update seam (SPEC-063 ### CDT-861 AC6).
func WithPluginUpdate(p PluginUpdate) Option { return func(c *Chief) { c.plugin = p } }

// WithSelfDeploy replaces the self-deploy seam (SPEC-063 ### CDT-861 AC7).
func WithSelfDeploy(d SelfDeploy) Option { return func(c *Chief) { c.deploy = d } }

// WithPluginTries overrides AC6's plugin-update attempt ceiling for a test.
// A non-positive value is no override.
func WithPluginTries(n int) Option { return func(c *Chief) { c.pluginTries = n } }

// WithDeployLiveness overrides AC7's liveness bound for a test. A non-positive
// value is no override.
func WithDeployLiveness(d time.Duration) Option { return func(c *Chief) { c.deployLiveness = d } }

// WithDeploySetupBound overrides the window the post-restart /v1/version read
// gets (SPEC-063 ### CDT-861 AC7): the setup child's own `timeout` bound by
// default. A non-positive value is no override.
func WithDeploySetupBound(d time.Duration) Option {
	return func(c *Chief) { c.deploySetup = d }
}

// WithDeployStartBound overrides SPEC-063 ### CDT-908 AC4's bound: the one budget
// the deploy leg's checkout reads and its tool probes share before the question.
// A non-positive value keeps the shipped bound.
func WithDeployStartBound(d time.Duration) Option {
	return func(c *Chief) { c.deployStart = d }
}

// WithReleaseInterval overrides the post-release pass's cadence (SPEC-063
// ### CDT-861 AC1). A non-positive value keeps DefaultReleaseWatchInterval.
func WithReleaseInterval(d time.Duration) Option { return func(c *Chief) { c.releaseInterval = d } }

// WithReport points the watch's operator line at one writer, so a finished close
// that keeps being refused reaches the operator while the finding itself stays
// silent (SPEC-044 ### CDT-859 AC3). nil is the explicit silence arm: the built
// chief writes nothing, the way a chief assembled by hand writes nothing.
func WithReport(w io.Writer) Option {
	return func(c *Chief) {
		c.Report = w
		c.reportNamed = true
	}
}

// New returns a chief over one journal, its C5 queue, and the C6 host
// adapter built on one node agent.
func New(eng *journal.Engine, a *agent.Agent, opts ...Option) *Chief {
	return NewWithAdapter(eng, hostadapter.New(a), opts...)
}

// NewWithAdapter is New over a caller-built adapter — the seam tests drive
// the node agent through.
func NewWithAdapter(eng *journal.Engine, ad *hostadapter.Adapter, opts ...Option) *Chief {
	// The node name is the process's own host reading, taken once: an OS that
	// refuses it leaves the field empty, and the foot prints no name (D3).
	hostname, _ := os.Hostname()
	c := &Chief{
		eng:          eng,
		Adapter:      ad,
		Queue:        queue.New(eng),
		Now:          time.Now,
		StartWait:    DefaultStartWait,
		version:      DefaultVersion,
		started:      time.Now(),
		hostname:     hostname,
		baseCtx:      context.Background(),
		mroot:        journal.MROOT,
		runs:         map[string]*runRecord{},
		takeoverSeen: map[string]bool{},
	}
	for _, opt := range opts {
		opt(c)
	}
	// The read model's write-through (SPEC-062 AC4): every row this engine
	// commits — the node agent's liveness rows included, since chiefd runs the
	// agent in its own process — moves the model at the commit, not on the next
	// read. The engine carries one hook; a Chief built second over the same
	// journal owns it, and the first keeps answering from its own tail reads.
	eng.SetCommitHook(c.observeCommit)
	if c.Report == nil && !c.reportNamed {
		// chiefd's own operator channel is its stderr. WithReport(nil) names the
		// silence arm and a chief assembled by hand (no NewWithAdapter) stays
		// quiet with its zero value.
		c.Report = os.Stderr
	}
	if c.pluginRoot == nil {
		c.pluginRoot = defaultPluginRoot
	}
	if c.answeredRead == nil {
		c.answeredRead = c.takeoverAnswered
	}
	if c.gitRun == nil {
		c.gitRun = gitOutput
	}
	if c.tickets == nil {
		c.tickets = &ticketCLI{root: c.pluginRoot, store: c.mroot}
	}
	if c.models == nil {
		c.models = &bashModelMap{root: c.pluginRoot}
	}
	if c.phone == nil {
		// SPEC-064 AC1: chiefd resolves its phone channel from the record
		// root's project config at startup — never INTERCOM_SID, never
		// CLAUDE_SESSION_ID, never a transcript directory.
		c.channel = readPhoneChannel(c.mroot)
		c.phone = &intercomPhone{root: c.pluginRoot, sid: c.SID, ch: c.channel}
	}
	if c.autopilot == nil {
		c.autopilot = &bashAutopilotFlags{root: c.pluginRoot}
	}
	if c.options == nil {
		c.options = &bashOptionFlags{root: c.pluginRoot}
	}
	if c.advisor == nil {
		c.advisor = &bashAdvisorFlags{root: c.pluginRoot}
	}
	if c.slug == nil {
		c.slug = &bashModelSlug{root: c.pluginRoot}
	}
	if c.cards == nil {
		c.cards = &appendCardCLI{root: c.pluginRoot}
	}
	if c.openTickets == nil {
		c.openTickets = &sweepOpenTickets{root: c.pluginRoot, store: c.mroot}
	}
	if c.Shims == nil {
		c.Shims = newShimSockets(c.mroot)
	}
	if c.ci == nil {
		c.ci = &ghCIWatch{gh: ghCLI}
	}
	if c.plugin == nil {
		c.plugin = &pluginCLI{home: defaultHome, run: execEnv}
	}
	if c.deploy == nil {
		c.deploy = &setupDeploy{root: c.pluginRoot, mroot: c.mroot,
			httpURL: versionURLOf(), start: startDetachedUnit, serve: servedVersion}
	}
	if c.deployTools == nil {
		c.deployTools = deployToolPreflight
	}
	if c.deployNamedTools == nil {
		c.deployNamedTools = deployNamedToolPreflight
	}
	if c.deployLogTail == nil {
		c.deployLogTail = deployLogTail
	}
	if c.FinishRun == nil {
		c.FinishRun = c.adapterFinishRun
	}
	return c
}

// phoneOpen reports whether a page may go out now (SPEC-064 AC1/AC6): a
// configured channel pages, the off arm is silent, and a broken one names
// itself on the operator channel once per chiefd process. A chief assembled by
// hand — no New, no setting read — keeps its plain seam and pages as before.
func (c *Chief) phoneOpen() bool {
	if c.channel == nil {
		return true
	}
	allow, report := c.channel.gate()
	if report != "" {
		c.reportPhoneUnconfigured(report)
	}
	return allow
}

// notePhonePageFailure closes the phone channel when one page failed for a
// configuration reason (SPEC-064 AC6): the CLI's exit 2 naming no session id
// or a sid it refuses is a standing condition, so the paging stops — no
// per-halt call, no per-tick retry, and no record pair beyond the one that
// named the failure.
func (c *Chief) notePhonePageFailure(err error) {
	if c.channel == nil || !phoneConfigFailure(err) {
		return
	}
	if report := c.channel.stop(err.Error()); report != "" {
		c.reportPhoneUnconfigured(report)
	}
}

// reportPhoneUnconfigured writes the one line a phone channel that cannot page
// owes the operator (SPEC-064 AC6): the exact phrase, once per process, never
// per halt and never per tick.
func (c *Chief) reportPhoneUnconfigured(cause string) {
	if c.Report == nil {
		return
	}
	fmt.Fprintf(c.Report, "chief: phone channel not configured — %s (SPEC-064)\n", cause)
}

// RouteRequest is one request the Chief turns into work.
type RouteRequest struct {
	// Kind is the route: one of RouteKinds.
	Kind string `json:"kind"`
	// Title is the ticket title the route writes; its slug becomes the
	// run id of a defect or idea route.
	Title string `json:"title"`
	// Text is the premise: it rides the ticket record the Surface reads.
	// On a ticket route it is the operator's free text, composed after the
	// command (SPEC-045 ### CDT-742 AC1).
	Text string `json:"text"`
	// Agent optionally names a mappable agent (SPEC-037) whose Model map
	// row resolves the run's model. Empty is the Tier default (AC3); there
	// is no flag for this.
	Agent string `json:"agent,omitempty"`
	// Host is the matrix host the run rides — required for a defect or
	// idea route, the frame encoder of a correction.
	Host hostadapter.Host `json:"host,omitempty"`
	// Children are the child tickets of an epic route (AC1: an epic routes
	// to child tickets).
	Children []ChildRequest `json:"children,omitempty"`
	// TicketID is the existing backlog slug a ticket route runs (SPEC-045
	// M1). The route writes no record: the id names an item the store
	// already holds.
	TicketID string `json:"ticket_id,omitempty"`
	// Autopilot is the ship-intent token of a ticket route — bare, auto,
	// patch, minor, major, or master — validated by the plugin's own flag
	// parser. Empty is auto.
	Autopilot string `json:"autopilot,omitempty"`
	// Workflow is the Surface a ticket route rides: one of RunWorkflows.
	// Empty is the route's own answer — /orchestrate, and /epic for an epic
	// id (SPEC-056 ### CDT-869 AC4). The field is the Run a ticket dialog's
	// single-choice control.
	Workflow string `json:"workflow,omitempty"`
	// Model is the optional model override of a ticket route
	// (SPEC-056 ### CDT-869 AC4). Empty is the Model map resolution; a value
	// the plugin's own model-slug grammar admits wins the run's model, with
	// model_source "request". It is a ticket-route field: every other kind
	// refuses it by name.
	Model string `json:"model,omitempty"`
	// The run options of a ticket route (SPEC-046 M1). Every field is a
	// string so "empty composes nothing" is one rule and the numeric fields
	// keep the text form the validation seams pass to the plugin's parsers.
	// An empty field composes nothing; a non-ticket kind refuses every one
	// of them.
	// WithAdvisor is off when empty, the bare --with-advisor when "true",
	// and the --with-advisor=<model> token for any other non-empty value.
	WithAdvisor string `json:"with_advisor,omitempty"`
	// Tier is the pipeline cost tier: light, standard, or full.
	Tier string `json:"tier,omitempty"`
	// CouncilTier is the council tier: skip, light, or full.
	CouncilTier string `json:"council_tier,omitempty"`
	// MaxLoc is the per-run LOC cap: a positive integer or "unbound".
	MaxLoc string `json:"max_loc,omitempty"`
	// Concurrency is the spawn concurrency cap: a positive integer.
	Concurrency string `json:"concurrency,omitempty"`
	// WallclockCap and IterationCap are the run-budget caps, in seconds and
	// stints. They never reach the command line (SPEC-046 M5): they ride the
	// run's runner environment as AUTOPILOT_WALLCLOCK_CAP /
	// AUTOPILOT_ITERATION_CAP.
	WallclockCap string `json:"wallclock_cap,omitempty"`
	IterationCap string `json:"iteration_cap,omitempty"`
}

// routeOptions are a ticket route's run options in the SPEC-046 M2
// composition order — the order the fields are declared in. Every field
// carries the request's own text; empty composes nothing. The route resolves
// the autopilot token (its default is auto) before it fills Autopilot.
type routeOptions struct {
	Tier         string
	CouncilTier  string
	MaxLoc       string
	Concurrency  string
	WithAdvisor  string
	Autopilot    string
	WallclockCap string
	IterationCap string
}

// runOptions reads the request's option fields, trimmed, into the
// composition order. The autopilot token is the caller's — the route applies
// its default before it composes.
func (r RouteRequest) runOptions() routeOptions {
	return routeOptions{
		Tier:         strings.TrimSpace(r.Tier),
		CouncilTier:  strings.TrimSpace(r.CouncilTier),
		MaxLoc:       strings.TrimSpace(r.MaxLoc),
		Concurrency:  strings.TrimSpace(r.Concurrency),
		WithAdvisor:  strings.TrimSpace(r.WithAdvisor),
		WallclockCap: strings.TrimSpace(r.WallclockCap),
		IterationCap: strings.TrimSpace(r.IterationCap),
	}
}

// optionField is one request option a refusal names: epicApplicable is false
// for the options /orchestrate owns alone (SPEC-046 M4). The caps are
// applicable to an epic route — they ride the run's environment, never the
// command line (SPEC-046 M5).
type optionField struct {
	name           string
	value          string
	epicApplicable bool
}

// optionFields names the option fields the request carries, in M1 order, for
// the refusal text of a kind that accepts none of them.
func (r RouteRequest) optionFields() []string {
	return r.presentOptionFields(false)
}

// orchestrateOnlyFields names the present fields that apply to /orchestrate
// alone: the options an epic id refuses by name (SPEC-046 M4).
func (r RouteRequest) orchestrateOnlyFields() []string {
	return r.presentOptionFields(true)
}

// presentOptionFields lists the present option fields in M1 order. With
// epicOnly set it keeps only the options an epic id does not apply
// (SPEC-046 M4).
func (r RouteRequest) presentOptionFields(epicOnly bool) []string {
	fields := []optionField{
		{"with_advisor", r.WithAdvisor, false}, {"tier", r.Tier, false},
		{"council_tier", r.CouncilTier, false}, {"max_loc", r.MaxLoc, false},
		{"concurrency", r.Concurrency, false},
		{"wallclock_cap", r.WallclockCap, true}, {"iteration_cap", r.IterationCap, true},
	}
	var present []string
	for _, f := range fields {
		if strings.TrimSpace(f.value) == "" {
			continue
		}
		if epicOnly && f.epicApplicable {
			continue
		}
		present = append(present, f.name)
	}
	return present
}

// dialogFields names the present fields the Run a ticket dialog adds
// (SPEC-056 ### CDT-869 AC4). They are a ticket route's alone, so the refusal
// text names them the way the run options' does.
func (r RouteRequest) dialogFields() []string {
	var present []string
	if strings.TrimSpace(r.Workflow) != "" {
		present = append(present, "workflow")
	}
	if strings.TrimSpace(r.Model) != "" {
		present = append(present, "model")
	}
	return present
}

// ticketWorkflow answers the workflow a ticket route rides: the request's
// named value from RunWorkflows, or the default with named false when the
// field is empty. A value outside the closed set is the named refusal, and it
// lands in the syntax layer — before any seam execs.
func ticketWorkflow(raw string) (string, bool, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return defaultRunWorkflow, false, nil
	}
	for _, wf := range RunWorkflows {
		if wf == name {
			return wf, true, nil
		}
	}
	return "", false, fmt.Errorf("%w: %q is not one of %s", ErrIllegalWorkflow,
		strings.TrimSpace(raw), strings.Join(RunWorkflows, ", "))
}

// ChildRequest is one child ticket of an epic route.
type ChildRequest struct {
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
}

// TicketRecord is one ticket record the route wrote through the plugin's
// ticket verbs.
type TicketRecord struct {
	Slug  string `json:"slug"`
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
}

// RouteResult is what one route did.
type RouteResult struct {
	Kind        string         `json:"kind"`
	Surface     Surface        `json:"surface"`
	Ticket      *TicketRecord  `json:"ticket,omitempty"`
	Children    []TicketRecord `json:"children,omitempty"`
	RunID       string         `json:"run_id,omitempty"`
	Model       string         `json:"model"`
	ModelSource string         `json:"model_source"`
	// Command is the premise a ticket route composes — the command line the
	// run executes (SPEC-045 M3), with the route's trimmed operator text
	// appended when the request carries one (SPEC-045 ### CDT-742 AC1).
	// Empty for the new-work kinds, whose premise is the request's text.
	Command string `json:"command,omitempty"`
}

// Route turns one request into work (AC1): it writes the ticket record
// through the plugin's own ticket verbs, resolves the model through the
// Model map (AC3), and — for a defect or an idea — starts the run whose
// workflow names the Surface. An epic route ends at the child-ticket
// records; a child run starts when the operator routes it.
//
// A ticket route (SPEC-045 M1) writes no record: the request names an
// existing backlog id, the composed command is the run's premise, and the
// run is the next attempt of that ticket.
//
// The run is started through the C6 host adapter — the Chief adds no second
// path to the host session. The route waits, bounded by StartWait, for the
// run's first journal row or the start verb's refusal, so an unsupported
// matrix cell or a node with no runner selection refuses the route instead
// of leaving a silent ticket.
func (c *Chief) Route(ctx context.Context, req RouteRequest) (*RouteResult, error) {
	surface, ok := surfaces[req.Kind]
	if !ok {
		return nil, fmt.Errorf("%w: %q is not one of %s", ErrUnknownRoute, req.Kind,
			strings.Join(RouteKinds, ", "))
	}
	// A ticket route names an id, not new work: its premise is the composed
	// command, so the title and premise checks are the new-work kinds'.
	// The run options are the ticket route's alone (SPEC-046 M1): every
	// other kind refuses them before it writes a record.
	if req.Kind != "ticket" {
		// The dialog's two fields ride a ticket route alone
		// (SPEC-056 ### CDT-869 AC4): the workflow is a ticket's Surface
		// choice and the model override names a run of an existing ticket.
		if fields := req.dialogFields(); len(fields) > 0 {
			return nil, fmt.Errorf("%w: the %s route carries no run dialog fields (%s)",
				ErrInvalid, req.Kind, strings.Join(fields, ", "))
		}
		if fields := req.optionFields(); len(fields) > 0 {
			return nil, fmt.Errorf("%w: the %s route carries no run options (%s)",
				ErrInvalid, req.Kind, strings.Join(fields, ", "))
		}
		if strings.TrimSpace(req.Title) == "" {
			return nil, fmt.Errorf("%w: a route needs a title", ErrInvalid)
		}
		if strings.TrimSpace(req.Text) == "" {
			return nil, fmt.Errorf("%w: a route needs a premise", ErrInvalid)
		}
	}
	model, source, err := c.models.Resolve(ctx, req.Agent)
	if err != nil {
		return nil, err
	}

	res := &RouteResult{Kind: req.Kind, Surface: surface, Model: model, ModelSource: source}

	switch req.Kind {
	case "epic":
		if len(req.Children) == 0 {
			return nil, fmt.Errorf("%w: an epic route carries at least one child", ErrInvalid)
		}
		epic, err := c.tickets.Create(ctx, TicketRequest{
			Kind: "epic", Title: req.Title, Problem: req.Text})
		if err != nil {
			return nil, err
		}
		res.Ticket = &epic
		for i, ch := range req.Children {
			rec, err := c.tickets.Create(ctx, TicketRequest{
				Kind: "child", Title: ch.Title, Problem: ch.Text,
				EpicParent: epic.Slug, ChildID: fmt.Sprintf("C%d", i+1)})
			if err != nil {
				return nil, err
			}
			res.Children = append(res.Children, rec)
		}
		return res, nil

	case "ticket":
		id, err := ticketRouteID(req.TicketID)
		if err != nil {
			return nil, err
		}
		// The dialog's workflow field joins the syntax layer, beside the id
		// and the numeric options: a name outside the closed set is refused
		// before any seam execs (SPEC-056 ### CDT-869 AC4).
		workflow, named, err := ticketWorkflow(req.Workflow)
		if err != nil {
			return nil, err
		}
		opts := req.runOptions()
		// The SPEC-046 M3 refusal order: syntax, then the parser seams, then
		// the item read, then the M4 epic refusal — every refusal lands
		// before any journal row. The numeric options are the syntax layer:
		// the plugin owns no parser for them, and the check answers the caps
		// the spawn carries (M5).
		caps, err := validateRunOptionNumbers(opts)
		if err != nil {
			return nil, err
		}
		token := strings.TrimSpace(req.Autopilot)
		if token == "" {
			token = defaultAutopilot
		}
		// "off" names the absent flag, so the plugin parser has no token of it
		// to read (SPEC-056 ### CDT-869 AC4).
		if token != autopilotOff {
			if err := c.autopilot.Validate(ctx, token); err != nil {
				return nil, err
			}
		}
		if err := c.options.Validate(ctx, opts); err != nil {
			return nil, err
		}
		if opts.WithAdvisor != "" {
			if err := c.advisor.Validate(ctx, opts.WithAdvisor); err != nil {
				return nil, err
			}
		}
		// The dialog's model override joins the seam layer: the grammar is the
		// plugin's own (skills/model-map/slug-grammar.sh, SPEC-037 M37). A model
		// the request names wins the map resolution, and the source names where
		// it came from — the dialog's result region renders both
		// (SPEC-056 ### CDT-869 AC4/AC7). An empty field composes nothing.
		if override := strings.TrimSpace(req.Model); override != "" {
			if err := c.slug.ValidateSlug(ctx, override); err != nil {
				return nil, err
			}
			res.Model, res.ModelSource = override, modelSourceRequest
		}
		opts.Autopilot = token
		if !hostadapter.ValidHost(req.Host) {
			return nil, fmt.Errorf("%w: %q is not one of %s", hostadapter.ErrUnknownHost,
				req.Host, hostList())
		}
		// The item read is the SPEC-046 M8 lookup order: a local slug, then a
		// frontmatter linear_id match, then the tracker-id passthrough. It
		// refuses nothing — a grammar-valid id always routes.
		item, err := c.ticketItem(id)
		if err != nil {
			return nil, err
		}
		// An unnamed workflow follows the item, today's rule: an epic id rides
		// /epic, every other id /orchestrate. A named one is the operator's
		// choice and it stands (SPEC-056 ### CDT-869 AC4).
		if !named && item.Kind == "epic" {
			workflow = surfaces["epic"].Name
		}
		surface = workflowSurfaces[workflow]
		res.Surface = surface
		// The SPEC-046 M4 refusal, extended from the epic id to every workflow
		// that rides another Surface: the tier, council-tier, max-loc,
		// concurrency, and advisor options are /orchestrate's vocabulary, so a
		// route that names another Surface refuses them by name.
		if workflow != defaultRunWorkflow {
			if fields := req.orchestrateOnlyFields(); len(fields) > 0 {
				return nil, fmt.Errorf("%w: the %s route carries no orchestrate options (%s)",
					ErrOrchestrateOnlyOption, workflow, strings.Join(fields, ", "))
			}
		}
		res.Command = composeRunCommand(workflow, id, opts)
		// The operator's free text rides after the pinned option order
		// (SPEC-045 ### CDT-742 AC1): one space and the trimmed text, so the
		// premise the run is sent is the command plus the text. Absent or
		// whitespace-only text composes the SPEC-046 command byte for byte.
		// The plugin gains no flag for it — the workflow surface reads the
		// trailing text as it does from a terminal.
		if text := strings.TrimSpace(req.Text); text != "" {
			res.Command += " " + text
		}
		if res.RunID, err = c.nextAttempt(ctx, id); err != nil {
			return nil, err
		}
		if err := c.startRun(ctx, req, res, id, res.Command, caps); err != nil {
			return nil, err
		}
		// The title is journaled at route time from the store read this route
		// already performed (SPEC-045 ### CDT-789 AC1): the run's own row
		// carries the ticket's H1 before the workflow's Step-1 row can land,
		// so no surface has to fall back to the composed command. The writer
		// is the first non-empty of that H1 and the route request's own title
		// (SPEC-045 ### CDT-806 AC1): a store item with no H1, and the M8
		// passthrough that names no item at all, take the title the operator
		// routed with; a titled store item stands, and a route with neither
		// journals nothing.
		title := item.Title
		if title == "" {
			title = strings.TrimSpace(req.Title)
		}
		c.journalTicketTitle(ctx, res.RunID, title)
		return res, nil

	default:
		if !hostadapter.ValidHost(req.Host) {
			return nil, fmt.Errorf("%w: %q is not one of %s", hostadapter.ErrUnknownHost,
				req.Host, hostList())
		}
		ticket, err := c.tickets.Create(ctx, TicketRequest{
			Kind: "ticket", Title: req.Title, Problem: req.Text})
		if err != nil {
			return nil, err
		}
		res.Ticket = &ticket
		res.RunID = ticket.Slug
		if exists, err := c.runExists(ctx, ticket.Slug); err != nil {
			return nil, err
		} else if exists {
			return nil, fmt.Errorf("%w: %s", ErrRunExists, ticket.Slug)
		}
		// A new-work kind carries no run options (SPEC-046 M1), so its start
		// names no caps.
		if err := c.startRun(ctx, req, res, ticket.Slug, req.Text,
			hostadapter.RunCaps{}); err != nil {
			return nil, err
		}
		return res, nil
	}
}

// ticketRouteID validates the id a ticket route names: it is a run-safe id
// before it reaches the store path or a run id (SPEC-045 M2).
func ticketRouteID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if !ticketIDRE.MatchString(id) {
		return "", fmt.Errorf("%w: ticket id %q must match %s", ErrInvalid, raw, ticketIDRE)
	}
	return id, nil
}

// positiveIntRE is the integer grammar SPEC-046 M3 cites from CDT-573: an
// integer of at least 1 — no sign, no leading zero, no fractional part.
var positiveIntRE = regexp.MustCompile(`^[1-9][0-9]*$`)

// validateRunOptionNumbers is the syntax layer of the ticket route's M3 order:
// concurrency is the CDT-573 grammar, cited not copied, and the two caps are
// positive integers with no upper ceiling (SPEC-033 N14). The plugin owns no
// parser for these, so the check is mechanical here and it refuses before any
// seam execs. It is also the route's only reader of the cap text: it answers
// the values the spawn carries (SPEC-046 M5/M7), so no caller re-parses them.
func validateRunOptionNumbers(opts routeOptions) (hostadapter.RunCaps, error) {
	var caps hostadapter.RunCaps
	// Concurrency composes onto the command line, so its value is checked and
	// not carried; the two caps are the payload this returns.
	if opts.Concurrency != "" {
		if _, err := positiveIntField("concurrency", opts.Concurrency); err != nil {
			return hostadapter.RunCaps{}, err
		}
	}
	if opts.WallclockCap != "" {
		n, err := positiveIntField("wallclock_cap", opts.WallclockCap)
		if err != nil {
			return hostadapter.RunCaps{}, err
		}
		caps.WallclockCapS = n
	}
	if opts.IterationCap != "" {
		n, err := positiveIntField("iteration_cap", opts.IterationCap)
		if err != nil {
			return hostadapter.RunCaps{}, err
		}
		caps.IterationCapS = n
	}
	return caps, nil
}

// positiveIntField checks one numeric option against positiveIntRE and answers
// its value. The only ceiling is int64: a cap the journal cannot carry refuses
// here, never at the spawn (SPEC-046 M3).
func positiveIntField(name, raw string) (int64, error) {
	if !positiveIntRE.MatchString(raw) {
		return 0, fmt.Errorf("%w: %s must be an integer of at least 1, got %q",
			ErrIllegalOptionNumber, name, raw)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %s %s is out of range: %v",
			ErrIllegalOptionNumber, name, raw, err)
	}
	return n, nil
}

// ticketItem is one backlog item the local store holds. The read is the
// store file the plugin's own ticket verbs own —
// $MROOT/.claude/backlog/<id>.md (SPEC-045 M1) — and the ticket route only
// reads it: the store gains no row from routing an existing id (AC8).
type ticketItem struct {
	// Kind is the item's frontmatter kind: epic, child, or empty for a
	// plain ticket. The tracker-id passthrough has no item, so it answers
	// the empty Kind: the route composes /orchestrate <ID> and neither the
	// kind-epic switch nor the M4 epic refusal applies to it (SPEC-046 M8).
	Kind string
	// Title is the item's H1 — the ticket title the ticket route journals as
	// the run's title (SPEC-045 ### CDT-789 AC1). Empty when the store names
	// no item for the id, or the item carries no H1: the run then reads the
	// ticket key alone.
	Title string
}

// ticketItem resolves one ticket-route id against the local store in the
// SPEC-046 M8 lookup order: (1) the id is a slug and names
// $MROOT/.claude/backlog/<id>.md; (2) the id is a tracker id one item's
// frontmatter carries as linear_id; (3) neither — the passthrough. The scan
// is read-only and stays inside the store directory: chiefd gains no Linear
// dependency and makes no network read (M8).
func (c *Chief) ticketItem(id string) (ticketItem, error) {
	root, err := c.mroot()
	if err != nil {
		return ticketItem{}, err
	}
	dir := filepath.Join(root, ".claude", "backlog")
	raw, err := os.ReadFile(filepath.Join(dir, id+".md"))
	if err == nil {
		return ticketItem{Kind: frontmatterKind(raw), Title: itemH1(raw)}, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		// Only a missing item is a passthrough; a store the process cannot
		// read is a visible failure, never a silent loss of the item's kind.
		return ticketItem{}, fmt.Errorf("chief: cannot read the store item for %s: %w", id, err)
	}
	return linearIDItem(dir, id)
}

// itemH1 returns a store item's H1 — the first "# " line after its
// frontmatter header — as the ticket title the route journals (SPEC-045
// ### CDT-789 AC1). A file with no H1 answers the empty string, and the run
// keeps the key-alone reading.
func itemH1(raw []byte) string {
	lines := strings.Split(string(raw), "\n")
	if len(lines) > 0 && strings.TrimRight(lines[0], "\r") == "---" {
		for i, line := range lines[1:] {
			if frontmatterFence(strings.TrimRight(line, "\r")) {
				lines = lines[i+2:]
				break
			}
			if i+2 >= len(lines) {
				return ""
			}
		}
	}
	for _, line := range lines {
		text, found := strings.CutPrefix(strings.TrimRight(line, "\r"), "# ")
		if found {
			return strings.TrimSpace(text)
		}
	}
	return ""
}

// linearIDItem answers the item the store holds for one tracker id: the kind
// of the item whose frontmatter carries the id as linear_id — the bridge
// skills/backlog/add.sh --linear-id writes and skills/backlog/close.sh reads —
// and its H1. No item carries the id: the passthrough, both fields empty. It
// reads each item's frontmatter header, and the whole of the one item that
// matches. os.ReadDir hands the names in sorted order, so a store that carries
// the id twice resolves the same item every time.
func linearIDItem(dir, id string) (ticketItem, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ticketItem{}, nil
		}
		return ticketItem{}, fmt.Errorf("chief: cannot read the backlog store %s: %w", dir, err)
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, ent.Name())
		lines, err := frontmatterLines(path)
		if err != nil {
			// An item this process cannot read matches nothing; the entry the
			// listing named can already be gone (the plugin owns the store).
			continue
		}
		value := frontmatterValue(lines, "linear_id")
		if value != "" && value == id {
			raw, err := os.ReadFile(path)
			if err != nil {
				return ticketItem{Kind: frontmatterValue(lines, "kind")}, nil
			}
			return ticketItem{Kind: frontmatterValue(lines, "kind"),
				Title: itemH1(raw)}, nil
		}
	}
	return ticketItem{}, nil
}

// frontmatterHeaderLines bounds the header read: an item's frontmatter is the
// short key block skills/backlog/add.sh writes, so a block longer than this is
// not frontmatter and the scan stops rather than reading the item's body.
const frontmatterHeaderLines = 64

// frontmatterLines returns the lines of a file's YAML frontmatter block, and
// reads no further: the read stops at the closing fence. A file in the
// plain-ticket shape (no frontmatter) answers nil.
func frontmatterLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var lines []string
	opened := false
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if !opened {
			if !frontmatterFence(line) {
				// Plain-ticket shape: no header, so nothing to read of it.
				return nil, nil
			}
			opened = true
			continue
		}
		if frontmatterFence(line) {
			return lines, nil
		}
		lines = append(lines, line)
		if len(lines) >= frontmatterHeaderLines {
			break
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}

func frontmatterFence(line string) bool {
	return strings.TrimRight(line, " \t") == "---"
}

// frontmatterValue returns the first value of a top-level frontmatter key, in
// the shape skills/backlog/sweep.sh's fm_value reads: the key at column 1, the
// value stripped of surrounding spaces.
func frontmatterValue(lines []string, key string) string {
	for _, line := range lines {
		if value, found := strings.CutPrefix(line, key+":"); found {
			return strings.Trim(value, " \t")
		}
	}
	return ""
}

// frontmatterKind reads the kind key of an item's YAML frontmatter — the key
// order skills/backlog/add.sh writes. Empty is the plain-ticket shape: those
// records carry no frontmatter.
func frontmatterKind(raw []byte) string {
	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], "\r") != "---" {
		return ""
	}
	var header []string
	for _, line := range lines[1:] {
		line = strings.TrimRight(line, "\r")
		if line == "---" {
			break
		}
		header = append(header, line)
	}
	return frontmatterValue(header, "kind")
}

// parserTokens are the option flags of skills/autopilot/parse-flags.sh's own
// vocabulary — the tokens of the SPEC-046 M2 composition the plugin's flag
// parser reads. One spelling serves the composition and the validation seam,
// so no vocabulary is copied into the control plane. Only present fields
// compose.
func parserTokens(opts routeOptions) []string {
	var tokens []string
	if opts.Tier != "" {
		tokens = append(tokens, "--tier="+opts.Tier)
	}
	if opts.CouncilTier != "" {
		tokens = append(tokens, "--council-tier="+opts.CouncilTier)
	}
	if opts.MaxLoc != "" {
		tokens = append(tokens, "--max-loc="+opts.MaxLoc)
	}
	return tokens
}

// composeRunCommand is the premise a ticket route sends: the Surface's
// command line, then the run options in the SPEC-046 M2 pinned order — id
// first, then --tier, --council-tier, --max-loc, --concurrency N,
// --with-advisor[=<model>], and --autopilot[=<token>] last. Only a present
// option composes, so an empty option set composes the SPEC-045 command byte
// for byte. The caps are never part of the command (M5). A bare token names
// the valueless flag (SPEC-045 M3).
func composeRunCommand(workflow, id string, opts routeOptions) string {
	args := append([]string{"/" + workflow, id}, parserTokens(opts)...)
	if opts.Concurrency != "" {
		// The plugin's own grammar is the two-token space form.
		args = append(args, "--concurrency", opts.Concurrency)
	}
	if opts.WithAdvisor != "" {
		flag := "--with-advisor"
		if opts.WithAdvisor != advisorOn {
			flag += "=" + opts.WithAdvisor
		}
		args = append(args, flag)
	}
	switch opts.Autopilot {
	case autopilotBare:
		args = append(args, "--autopilot")
	case autopilotOff:
		// The attended run composes no flag at all — the Surface's gates
		// answer to the operator (SPEC-056 ### CDT-869 AC4).
	case "":
	default:
		args = append(args, "--autopilot="+opts.Autopilot)
	}
	return strings.Join(args, " ")
}

// rawReplayState is the shared read-model fallback after a failed full replay.
func rawReplayState(events []journal.Event, replayErr error) (*journal.State, error) {
	st, _ := journal.ReplayRaw(events)
	if st == nil {
		return nil, replayErr
	}
	return st, nil
}

// nextAttempt answers the run id of one ticket's next attempt (SPEC-045 M2):
// the plain slug for its first run, then `<slug>-r<N>` where N is one past
// the highest attempt the journal already carries for the ticket. The
// journal's ticket field is the grouping key, so a restarted chief re-reads
// the same answer and an allocation is never doubled.
func (c *Chief) nextAttempt(ctx context.Context, ticket string) (string, error) {
	ids, err := c.runIDsFull(ctx)
	if err != nil {
		return "", err
	}
	highest := 0
	for _, id := range ids {
		st, err := c.eng.RunState(ctx, id)
		if err != nil {
			// A replay-failing attempt still occupies its attempt number.
			// Read its raw ticket so retry allocation can advance past it.
			events, eventsErr := c.eng.Events(ctx, id)
			if eventsErr != nil {
				return "", eventsErr
			}
			st, err = rawReplayState(events, err)
			if err != nil {
				return "", err
			}
		}
		if st.Ticket != ticket {
			continue
		}
		if n, ok := attemptOf(ticket, id); ok && n > highest {
			highest = n
		}
	}
	if highest == 0 {
		return ticket, nil
	}
	return fmt.Sprintf("%s-r%d", ticket, highest+1), nil
}

// attemptOf derives a ticket run's attempt from its id: the plain slug is
// attempt 1 and `<slug>-r<N>` is attempt N.
func attemptOf(ticket, runID string) (int, bool) {
	if runID == ticket {
		return 1, true
	}
	rest, found := strings.CutPrefix(runID, ticket+attemptSuffix)
	if !found {
		return 0, false
	}
	n := attemptFromTail(rest)
	if n == 0 {
		return 0, false
	}
	return n, true
}

// startSupervised is the one spawn path of the chief's own starts — a routed
// run (startRun) and a takeover re-spawn (takeoverSpawn). It records the run,
// starts it through the host adapter on the chief's base context (the service
// lifetime, never the caller's), and answers with the start's channel: nil
// when the supervision is running, a refusal when the start wrote no row.
// Proving the start is the caller's read of the journal.
func (c *Chief) startSupervised(runID string, req hostadapter.StartRequest) <-chan error {
	return c.superviseRun(runID, req.Host, func(ctx context.Context) (*hostadapter.Capture, error) {
		return c.Adapter.Start(ctx, c.eng, req)
	})
}

// startSupervisedResume is startSupervised's resume twin (SPEC-044 CDT-661
// AC3): the run's capture is recorded exactly like a start's, so Correct
// keeps steering the resumed session, and the spawn rides Adapter.Resume —
// the host's by-id resume invocation — on the chief's base context.
func (c *Chief) startSupervisedResume(runID string, req hostadapter.ResumeRequest) <-chan error {
	return c.superviseRun(runID, req.Host, func(ctx context.Context) (*hostadapter.Capture, error) {
		return c.Adapter.Resume(ctx, c.eng, req)
	})
}

// startSupervisedAdopt is startSupervised's reattach twin (SPEC-044 CDT-829
// AC2): the run's capture is recorded exactly like a start's, so Correct keeps
// steering the session, and the verb is Adapter.Adopt — reconnect to the live
// shim, spawn nothing — on the chief's base context.
func (c *Chief) startSupervisedAdopt(runID string, req hostadapter.AdoptRequest) <-chan error {
	return c.superviseRun(runID, req.Host, func(ctx context.Context) (*hostadapter.Capture, error) {
		return c.Adapter.Adopt(ctx, c.eng, req)
	})
}

// superviseRun is the body of both: record the run, run the adapter verb on
// the base context, store the returned capture so Correct can steer it, and
// answer on the start's channel. A refused start wrote no row: the chief's
// record of the run goes with it — when that record is still unconfirmed.
// Two starts for one run id share one record (CDT-664), so the record carries
// one start's confirmation while the other answers: registration keeps the
// record a confirmed start is carrying, an errored start owns no confirmation
// and never deletes a record that holds a capture, and a confirmed start
// re-creates the record a refused sibling removed.
func (c *Chief) superviseRun(runID string, host hostadapter.Host,
	spawn func(ctx context.Context) (*hostadapter.Capture, error)) <-chan error {
	c.mu.Lock()
	if c.runs == nil {
		c.runs = map[string]*runRecord{}
	}
	if rec, ok := c.runs[runID]; ok {
		rec.Host = host
	} else {
		c.runs[runID] = &runRecord{Host: host}
	}
	c.mu.Unlock()

	base := c.baseCtx
	if base == nil {
		base = context.Background()
	}
	errc := make(chan error, 1)
	go func() {
		cap, err := spawn(base)
		if err != nil {
			c.mu.Lock()
			if rec, ok := c.runs[runID]; ok && rec.Cap == nil {
				delete(c.runs, runID)
			}
			c.mu.Unlock()
			errc <- err
			return
		}
		if cap != nil {
			c.mu.Lock()
			if rec, ok := c.runs[runID]; ok {
				rec.Cap = cap
			} else {
				c.runs[runID] = &runRecord{Host: host, Cap: cap}
			}
			c.mu.Unlock()
		}
		errc <- nil
	}()
	return errc
}

// startWait is the start-wait budget: how long a caller watches the journal
// for the proof of a start before it answers unconfirmed.
func (c *Chief) startWait() time.Duration {
	if c.StartWait <= 0 {
		return DefaultStartWait
	}
	return c.StartWait
}

// startRun journals the route onto a run: the run's claim payload carries
// the ticket, the Surface as the workflow, and the resolved model — the
// route's own trail in the closed event set, never a new kind. The
// supervision lives under the chief's base context, not the caller's.
//
// The route's premise rides the start as the run's work premise
// (SPEC-044 CDT-665): the host adapter renders it into the session's
// first-turn frame, so a routed run reaches work without an operator
// correction. For a ticket route the premise is the composed command and the
// ticket is the existing id, which the attempt ladder keeps distinct from
// the run id (SPEC-045 M1/M2).
//
// caps are the run's own budget caps (SPEC-046 M5/M7): they ride the
// run-scoped environment channel and the run_started row, never the premise
// command line. The host adapter is the one writer of the environment; the
// chief hands it validated values — from the route's syntax check, or read
// back from the journaled state by a retry. The zero value means no cap.
func (c *Chief) startRun(ctx context.Context, req RouteRequest, res *RouteResult,
	ticket, premise string, caps hostadapter.RunCaps) error {
	errc := c.startSupervised(res.RunID, hostadapter.StartRequest{
		RunID: res.RunID, Ticket: ticket, Workflow: res.Surface.Name,
		Model: res.Model, Host: req.Host, Premise: premise, RunCaps: caps,
	})

	wait := c.startWait()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case err := <-errc:
			return err
		case <-ctx.Done():
			return c.unconfirmedStart(ctx, res, fmt.Errorf("route %s abandoned while run %s starts: %v",
				res.Surface.Name, res.RunID, ctx.Err()))
		case <-timer.C:
			return c.unconfirmedStart(ctx, res, fmt.Errorf("run %s reached no journal row within %s",
				res.RunID, wait))
		default:
			if exists, err := c.runExists(ctx, res.RunID); err == nil && exists {
				return nil
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// ticketTitleKey is the idempotency key of a run's title row: the row kind
// the journal already names, qualified by the run.
func ticketTitleKey(runID string) string {
	return journal.EffectTicketTitle + ":" + runID
}

// appendTicketTitle appends one ticket.title intent row naming the title,
// under ticketTitleKey. The key is the whole first-title-wins rule (the
// CDT-763-C3 re-claim rule, SPEC-045 ### CDT-789 AC1): a key the journal
// already carries writes nothing, so the first non-empty title recorded for
// the run stands and no row is rewritten (ADR 0001). AppendChecked is the
// legality gate: a run whose state admits no side_effect row refuses with
// journal.ErrTransition and the journal keeps its shape.
func (c *Chief) appendTicketTitle(ctx context.Context, runID, title string) error {
	intent, err := jsonMarshal(map[string]string{"title": title})
	if err != nil {
		return err
	}
	payload, err := jsonMarshal(journal.Effect{
		Effect: journal.EffectTicketTitle, Intent: intent})
	if err != nil {
		return err
	}
	ev := journal.Event{
		TS:             journal.FormatTS(c.now()),
		RunID:          runID,
		Kind:           journal.KindSideEffect,
		Payload:        payload,
		IdempotencyKey: ticketTitleKey(runID),
	}
	_, _, err = c.eng.AppendChecked(ctx, ev)
	return err
}

// journalTicketTitle is the route's write of the title (SPEC-045 ### CDT-789
// AC1). The start's rows land on the chief's base context, so a route whose
// start-wait answered while the claim row was still in flight watches for the
// state that admits a side_effect row for startWait, then stops: the row is a
// late write, never a lost one, because the fold backfills it on the next
// serve. A run with no title in the store writes nothing — it keeps the
// key-alone reading.
func (c *Chief) journalTicketTitle(ctx context.Context, runID, title string) {
	if strings.TrimSpace(title) == "" {
		return
	}
	bound := time.NewTimer(c.startWait())
	defer bound.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		err := c.appendTicketTitle(ctx, runID, title)
		if err == nil {
			return
		}
		// Only the state machine's refusal is worth waiting on. Every other
		// failure — a journal the process cannot write, a run that vanished —
		// ends the write, and the fold's backfill is its recovery.
		if !errors.Is(err, journal.ErrTransition) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-bound.C:
			return
		case <-tick.C:
		}
	}
}

// backfillTitle is the fold's reading for a run the journal leaves untitled
// (SPEC-045 ### CDT-789 AC1, widened by CDT-809 AC1): the title its ticket's
// newest titled attempt carries, and — when the ticket names no titled
// attempt — the store's H1 (the CDT-806 AC3 read stays the fallback). The
// append is keyed, so a serve that finds the row already there writes nothing
// and the first title recorded stands — the journal stays append-only and no
// row is rewritten (ADR 0001).
//
// The append rides the running state alone. A ticket.title row is a
// running-only side effect (journal.applySideEffect), so on a run the journal
// has claimed, halted, parked, or closed the row is refused — and the checked
// append decodes that run's whole history to learn it, every serve, for a row
// that can never land. The served row keeps the title reading either way: the
// fold names the work, it does not invent it (SPEC-055 AC4).
//
// The fill flag is the write permission (titleBackfill): the reading is the
// same with and without it, so a read that stands in front of a refusal answers
// the identical row and appends nothing (SPEC-056 ### CDT-871 AC4).
func (c *Chief) backfillTitle(ctx context.Context, st *journal.State, runID string,
	fill titleBackfill) string {
	title := c.newestAttemptTitle(ctx, st.Ticket, runID)
	if title == "" {
		title = c.storeTitle(st.Ticket)
	}
	if title == "" {
		return ""
	}
	if fill == backfillOn && st.Status == journal.StatusRunning {
		// The refusal is not the reader's business: the served row names the
		// title either way, and a journal that will not take the row keeps its
		// rows.
		_ = c.appendTicketTitle(ctx, runID, title)
	}
	return title
}

// newestAttemptTitle is the ticket's newest attempt that carries a journaled
// title (SPEC-045 ### CDT-809 AC1): the copy a retry hands its new attempt and
// the source an untitled attempt backfills from. Attempts rank by the number
// the run id names (M2), so the newest titled attempt answers whatever an
// older untitled one carries; an attempt whose rows name no title is skipped,
// and a scan that reads nothing answers the empty string — the store read
// stays the fallback. runID names the attempt to leave out: a retry's new run
// is not its own source.
func (c *Chief) newestAttemptTitle(ctx context.Context, ticket, runID string) string {
	if ticket == "" {
		return ""
	}
	ids, err := c.runIDs(ctx)
	if err != nil {
		return ""
	}
	best, title := 0, ""
	for _, id := range ids {
		at, ok := attemptOf(ticket, id)
		if !ok || id == runID || at <= best {
			continue
		}
		// The board cache carries the title each attempt's rows fold, so the
		// scan decodes nothing on a warm serve (SPEC-055 AC4); an attempt the
		// cache does not carry reads its own rows, the read it replaced.
		t, ok := c.cachedTitle(id)
		if !ok {
			events, err := c.eng.Events(ctx, id)
			if err != nil {
				continue
			}
			_, _, t = detailFold(events)
		}
		if t != "" {
			best, title = at, t
		}
	}
	return title
}

// cachedTitle is one run's journaled title as the board cache folds it — the
// same detail fold the detail view reads. A false is a run the cache does not
// carry.
func (c *Chief) cachedTitle(runID string) (string, bool) {
	e, ok := c.boardSnapshot(runID)
	if !ok {
		return "", false
	}
	return e.detail.title, true
}

// storeRecord is one ticket's memoized store reading: the H1 the fold serves
// as a title. The store's **Status** line is not read here — the shipped
// reading is the ship card and the master commit (SPEC-044 ### CDT-812 AC3).
// A ticket the store names nothing for is the zero record.
type storeRecord struct {
	title string
}

// titleMemo is the store-reading memo: the record root and store mtime it was
// read under, and the ticket readings resolved since.
type titleMemo struct {
	root  string
	stamp time.Time
	items map[string]storeRecord
}

// storeRecordFor resolves one ticket key against the local store through the
// same M8 lookup the ticket route performs. The fold reads it on every serve
// and the store is the plugin's, so the answer is memoized per record root and
// dropped when the store directory's mtime moves — the one cheap signal that
// the plugin wrote an item since the last read. An id the store names nothing
// for answers the zero record: the row reads the key alone and the halt stays
// where the journal puts it, never a guess.
func (c *Chief) storeRecordFor(ticket string) storeRecord {
	root, err := c.mroot()
	if err != nil {
		return storeRecord{}
	}
	stamp := storeStampTime(filepath.Join(root, ".claude", "backlog"))

	c.mu.Lock()
	memo := c.titleMemo
	if memo == nil || memo.root != root || !memo.stamp.Equal(stamp) {
		memo = &titleMemo{root: root, stamp: stamp, items: map[string]storeRecord{}}
		c.titleMemo = memo
	}
	rec, seen := memo.items[ticket]
	c.mu.Unlock()
	if seen {
		return rec
	}
	if item, err := c.ticketItem(ticket); err == nil {
		rec = storeRecord{title: item.Title}
	}
	c.mu.Lock()
	memo.items[ticket] = rec
	c.mu.Unlock()
	return rec
}

// storeTitle resolves one ticket key's store H1 through the memoized store
// read. An id the store names nothing for answers the empty string and the row
// reads the key alone, never a guess.
func (c *Chief) storeTitle(ticket string) string {
	return c.storeRecordFor(ticket).title
}

// storeStampTime is the backlog directory's modification time — the plugin
// owns the store and writes items into it, so the mtime is the signal that a
// title the fold could not resolve a moment ago may now exist. A directory the
// process cannot read stamps the zero time, and the memo starts fresh.
func storeStampTime(dir string) time.Time {
	info, err := os.Stat(dir)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// unconfirmedStart answers a route whose start wait expired or whose
// caller left, honestly about the run: the start goroutine rides the base
// context, so its rows may land after the answer — the error names whether
// the journal already carries the run.
func (c *Chief) unconfirmedStart(ctx context.Context, res *RouteResult, cause error) error {
	state := "may still start under the chief's base context"
	if exists, err := c.runExists(ctx, res.RunID); err == nil && exists {
		state = "started despite the wait"
	}
	return fmt.Errorf("%w: run %s %s (%v)", ErrStartUnconfirmed, res.RunID, state, cause)
}

// CorrectRequest is one correction the Chief sends to a running session.
type CorrectRequest struct {
	RunID string `json:"run_id"`
	// Message is the correction. It travels as data inside the host's
	// control-message frame, never as a command line (AC3 of CDT-648).
	Message string `json:"message"`
	// Host, when the chief holds no record of the run's start — a chief
	// restarted between the start and the correction — names the frame
	// encoder. Empty derives the host from the run's recorded start argv.
	Host hostadapter.Host `json:"host,omitempty"`
	// SessionID overrides the captured session id (the ACP transport names
	// the session in the frame; the other hosts ignore it).
	SessionID string `json:"session_id,omitempty"`
}

func (c *Chief) adoptCorrectionResume(ctx context.Context, st *journal.State, host hostadapter.Host) (bool, error) {
	rep, ok := c.shimAdoptable(st.RunID, host)
	if !ok {
		return false, nil
	}
	errc := c.startSupervisedAdopt(st.RunID, hostadapter.AdoptRequest{
		RunID: st.RunID, Ticket: st.Ticket, Workflow: st.Workflow, Model: st.Model, Host: host,
		InflightRequestID: rep.RequestID, Idle: rep.Idle,
		OperatorResume: true, CorrectionResume: true,
	})
	if err := c.resumeWatch(ctx, st.RunID, st.LastSeq, errc); err != nil {
		return true, err
	}
	return true, nil
}

// correctionNeedsSupervision reports whether a halted run's lease no longer
// proves a resident supervision. A direct steer can queue the correction, but
// the resume must then adopt or spawn a runner before it reads running.
func (c *Chief) correctionNeedsSupervision(ctx context.Context, st *journal.State) bool {
	if st.Status != journal.StatusHalted || st.Halt == nil {
		return false
	}
	lease, err := run.New(c.eng, st.RunID).ReadLease(ctx)
	if errors.Is(err, journal.ErrNoLease) {
		return true
	}
	if err != nil {
		return false
	}
	return lease.Takeable(c.now())
}

// Correct queues one correction (AC4 of CDT-648, SPEC-044 ### CDT-828 AC1): the
// C6 steer path — the host adapter encodes the host's control-message frame and
// hands it to the node agent's steer verb, which records the intent row and
// injects the frame at the next boundary the client can observe. The verb
// returns once the correction is queued; the state it reaches reads on
// RunStatus.corrections.
//
// The session id the frame addresses resolves in this order (SPEC-044
// CDT-695 AC1/AC4): the request's session_id verbatim, then the in-memory
// capture, then the run's journaled agent.session rows through
// takeoverSessionID — the same fold the takeover reads, reused, never forked,
// so a correction reaches a run a restarted chief holds no record of. When no
// id resolves and the host's steer frame names the session it addresses,
// Correct refuses with ErrNoSessionForSteer before the steer verb runs, so
// the journal never carries an intent for an unaddressable frame (AC2). A
// host whose frame names no session is unchanged (AC3).
func (c *Chief) Correct(ctx context.Context, req CorrectRequest) error {
	if req.RunID == "" || req.Message == "" {
		return fmt.Errorf("%w: a correction needs a run and a message", ErrInvalid)
	}
	host, session := req.Host, req.SessionID
	c.mu.Lock()
	rec, ok := c.runs[req.RunID]
	c.mu.Unlock()
	if ok {
		if host == "" {
			host = rec.Host
		}
		if session == "" && rec.Cap != nil {
			session = rec.Cap.SessionID()
		}
	}
	if host == "" {
		h, err := c.hostFromJournal(ctx, req.RunID)
		if err != nil {
			return err
		}
		host = h
	}
	if session == "" {
		// AC1: the journal names the id the request and the capture do not —
		// the fold is the takeover's, so the restarted-chief path resolves it.
		id, err := c.takeoverSessionID(ctx, req.RunID)
		if err != nil {
			return err
		}
		session = id
	}
	if session == "" && hostadapter.SteerFrameNeedsSession(host) {
		// AC2: this frame addresses one session, so an empty id is an
		// unaddressable frame — CDT-673's defect shape. Refuse before the verb
		// appends its intent.
		return fmt.Errorf("%w: run %s on host %s has no session id to address the frame",
			ErrNoSessionForSteer, req.RunID, host)
	}
	st, err := c.actionState(ctx, req.RunID)
	if err != nil {
		return err
	}
	if st.Status == journal.StatusHalted && st.Halt != nil {
		// A live supervision keeps the direct steer-resume door. When the lease
		// no longer proves one, adopt or spawn before resuming; otherwise try
		// the agent's structured idle door before replacing the session.
		needsSupervision := c.correctionNeedsSupervision(ctx, st)
		direct := st.IsParked() && !needsSupervision
		if !direct && !needsSupervision && c.Adapter != nil {
			direct = c.Adapter.CorrectionCompletedTurnIdle(req.RunID)
		}
		if !direct && !needsSupervision && c.Adapter != nil {
			steerCount := func(state *journal.State) int {
				n := 0
				for _, effect := range state.Effects {
					if effect.Effect == agent.EffectSteer {
						n++
					}
				}
				return n
			}
			before := steerCount(st)
			err := c.Adapter.Steer(ctx, c.eng, hostadapter.SteerRequest{
				RunID: req.RunID, Host: host, SessionID: session, Message: req.Message,
			})
			if err == nil {
				fresh, stateErr := c.eng.RunState(ctx, req.RunID)
				if stateErr != nil {
					return stateErr
				}
				if fresh.Status == journal.StatusRunning || steerCount(fresh) > before {
					return nil
				}
			} else if !errors.Is(err, agent.ErrNotRunning) && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if !direct {
			adopted, err := c.adoptCorrectionResume(ctx, st, host)
			if err != nil {
				return err
			}
			direct = adopted
		}
		if !direct {
			resumeHost, sessionID, premise, err := c.resumeRoute(ctx, req.RunID, haltedResumeWording)
			if err != nil {
				return err
			}
			if _, err := c.spawnResume(ctx, st, resumeHost, sessionID, premise, true); err != nil {
				return err
			}
		}
	}
	return c.Adapter.Steer(ctx, c.eng, hostadapter.SteerRequest{
		RunID: req.RunID, Host: host, SessionID: session, Message: req.Message,
	})
}

// The correction states one agent.steer pair reads (SPEC-044 ### CDT-828 AC2).
// The set is closed: a pair is queued (its outcome row has not landed),
// injected (the host session took the frame at a boundary), or failed (the
// write errored).
const (
	CorrectionQueued   = "queued"
	CorrectionInjected = "injected"
	CorrectionFailed   = "failed"
)

// CorrectionReport is one correction's queue reading: the message the driver
// posted and the state the pair reached.
type CorrectionReport struct {
	// Seq is the journal seq of the intent row — the pair's identity.
	Seq int64 `json:"seq"`
	// Number is the correction's position in the run's steer queue: the #n of
	// the pair's idempotency key. 0 when the key names none.
	Number int `json:"n,omitempty"`
	// Message is the correction as the intent row recorded it.
	Message string `json:"message,omitempty"`
	// State is one of CorrectionQueued, CorrectionInjected, CorrectionFailed.
	State string `json:"state"`
	// At is the landing stamp: the boundary at which an injected frame reached
	// the session, and the failure stamp of a failed write. Empty while the
	// correction is queued.
	At string `json:"at,omitempty"`
	// QueuedTS is the intent row's stamp — when the correction entered the
	// queue.
	QueuedTS string `json:"queued_ts,omitempty"`
	// Error names the write failure of a failed correction.
	Error string `json:"error,omitempty"`
	// Acknowledged is the CDT-888 reading (SPEC-045 ### CDT-888 AC4): the
	// operator read this correction in Chief, off the Chief's acknowledgment
	// record. It is additive — State keeps its value, so an acknowledged
	// correction stays failed — and it is the reading that stops a failed
	// correction making a live run need the operator (AC2).
	Acknowledged bool `json:"acknowledged,omitempty"`
	// Open is the served cleared flag (SPEC-045 ### CDT-888 AC2/AC4): the
	// correction still asks the operator. It is true exactly when the
	// correction is failed, unacknowledged, and the run has made no durable
	// progress strictly newer than its failure stamp. It is additive, like
	// Acknowledged: State and Acknowledged keep their own meanings, and the page
	// reads this one flag instead of re-deriving the rule.
	Open bool `json:"open,omitempty"`
}

// correctionReports folds a run's correction queue off its replayed state
// (SPEC-044 ### CDT-828 AC2), oldest first. The state is the journal's own
// projection, so the reading costs no second read and a chiefd restart changes
// nothing: an intent row with no outcome row is queued, and the takeover still
// owns it — a queued correction is never a dropped one.
//
// The outcome payload decides the rest. `delivered: true` reads injected: the
// agent journals it only where the frame's consumption is observable — on the
// ACP transport at the host's answer to the frame's own request id, and on a
// transport that carries no per-frame answer at the write, which the host's
// probe proved (P-CC-C, P-OMP-C-C). A bare stdin write on a transport that has
// an answer channel never closes a pair. `delivered: false` reads failed and
// names the cause. A pair the journal leaves open under a terminal row reads
// failed with the run-end reason too (SPEC-057 CDT-855-C2 AC5), so a terminal
// run never serves queued — a reading of the replayed rows, never a write.
//
// acked is the read's acknowledgment set (SPEC-045 ### CDT-888 AC4): a pair the
// operator acknowledged serves `acknowledged: true` with its state kept. The set
// is one file read the caller took once for the whole read, never a row of the
// journal.
//
// The three stamp arguments are the run's durable progress readings — the last
// session output time, the attempt boundary, and the newest mapped card stamp
// the served phase accepts (SPEC-045 ### CDT-888 AC2). They drive the served
// `open` flag: a caller that reads the queue for selection alone, where the flag
// decides nothing, passes the stamps it has.
func correctionReports(st *journal.State, acked ackSet,
	progressTS, attemptTS, cardTS string) []CorrectionReport {
	var out []CorrectionReport
	for _, e := range st.Effects {
		if e.Effect != agent.EffectSteer {
			continue
		}
		c := CorrectionReport{Seq: e.Seq, Number: correctionNumber(e.Key),
			State: CorrectionQueued, QueuedTS: e.TS,
			Acknowledged: acked.has(st.RunID, e.Seq)}
		var intent struct {
			Message string `json:"message"`
		}
		if len(e.Intent) > 0 && json.Unmarshal(e.Intent, &intent) == nil {
			c.Message = intent.Message
		}
		if e.Pending() {
			// A terminal run never serves queued (SPEC-057 CDT-855-C2 AC5): a
			// pair the journal left open under a terminal row reads closed with
			// the run-end reason — the same closed reading the completion path
			// journals (SPEC-057 CDT-855-C1 AC6). The fold is a reading of the
			// terminal row the replay already carries: it writes nothing.
			if st.IsTerminal() {
				c.State = CorrectionFailed
				c.Error = agent.SteerRunEndedReason
			}
			c.Open = correctionOpen(c, progressTS, attemptTS, cardTS)
			out = append(out, c)
			continue
		}
		var outcome struct {
			Delivered *bool  `json:"delivered"`
			At        string `json:"at"`
			Boundary  string `json:"boundary"`
			Error     string `json:"error"`
		}
		if len(e.Outcome) > 0 {
			// A payload that does not decode answers failed with no cause:
			// the pair closed and said nothing the reader can trust.
			json.Unmarshal(e.Outcome, &outcome)
		}
		c.At = e.OutcomeTS
		if outcome.Delivered != nil && *outcome.Delivered {
			c.State = CorrectionInjected
			if at := outcome.At; at != "" {
				c.At = at
			} else if outcome.Boundary != "" {
				c.At = outcome.Boundary
			}
		} else {
			c.State = CorrectionFailed
			c.Error = outcome.Error
		}
		c.Open = correctionOpen(c, progressTS, attemptTS, cardTS)
		out = append(out, c)
	}
	return out
}

// correctionOpen is the served cleared flag (SPEC-045 ### CDT-888 AC2/AC4): a
// failed correction stands open while it is unacknowledged and the run has made
// no durable progress strictly newer than its failure stamp. A correction that
// is not failed asks nothing, and an acknowledged or progress-followed one stops
// asking with its state kept.
func correctionOpen(c CorrectionReport, progressTS, attemptTS, cardTS string) bool {
	return c.State == CorrectionFailed && !c.Acknowledged &&
		!progressMovesOn(progressTS, attemptTS, cardTS, c.At)
}

// correctionNumber reads the #n of one steer pair's idempotency key
// (`agent:steer:<run>#<n>`). A key that names no number answers 0.
func correctionNumber(key string) int {
	i := strings.LastIndex(key, "#")
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(key[i+1:])
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// Corrections reports one run's correction queue (SPEC-057 CDT-855-C2 AC5): the
// projection GET /v1/runs/{run} serves in its corrections array, folded off the
// run's replayed state by the one source, correctionReports. The read writes
// nothing — no title backfill, no slot ledger, no close — so POST
// /v1/runs/{run}/corrections stays the only correction write, and a terminal run
// answers the closed reading, never queued. The acknowledgment flag rides the
// record read (SPEC-045 ### CDT-888 AC4), so the route and the board array agree
// on it too.
//
// The queue is served from the read model (SPEC-062 AC3/AC4): the entry the
// board carries, its live liveness stamps overlaid, and the memoized
// acknowledgment record. entryCorrections runs the fold the board row runs
// (boardRow sets its progress, attempt, and card stamps the same way), so a
// run's failed correction clears on the board and on this route at the same
// instant, and a warm serve of the route decodes no journal row.
func (c *Chief) Corrections(ctx context.Context, runID string) ([]CorrectionReport, error) {
	e, err := c.servedEntry(ctx, runID)
	if err != nil {
		return nil, err
	}
	return c.entryCorrections(ctx, e, c.ackedKeysMemoized()), nil
}

// entryCorrections is the one correction-queue fold the board row and GET
// /v1/runs/{run}/corrections share: the entry's replayed state with the live
// liveness stamps overlaid (SPEC-062 AC3), the run's durable progress readings,
// and the newest mapped card stamp the served phase accepts (SPEC-045
// ### CDT-888 AC2). Both readers take it, so the served `open` flag of a failed
// correction flips at one instant for both.
func (c *Chief) entryCorrections(ctx context.Context, e boardEntry, acked ackSet) []CorrectionReport {
	st := c.liveOverlay(e.st)
	_, cardTS := c.currentPhase(ctx, e)
	return correctionReports(st, acked, st.ProgressTS, st.AttemptTS, cardTS)
}

// servedEntry answers one run's board entry — the replayed state and the folded
// readings every serve is built from. The model is refreshed first, so a row
// appended before this request stands in this answer (SPEC-062 AC4), and the
// entry the board carries is the entry every other reading of the run serves.
// A model that will not refresh, and a run it does not carry, fold the entry
// from the run's own rows: the smaller walk every reader took before the model
// existed, never a wider answer, and a run with no rows keeps the typed
// ErrUnknownRun.
func (c *Chief) servedEntry(ctx context.Context, runID string) (boardEntry, error) {
	if err := c.refreshBoard(ctx); err == nil {
		if e, ok := c.boardSnapshot(runID); ok && e.st != nil {
			return e, nil
		}
	}
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return boardEntry{}, err
	}
	if len(events) == 0 {
		return boardEntry{}, fmt.Errorf("%w: %s", ErrUnknownRun, runID)
	}
	st, err := journal.Replay(events)
	if err != nil {
		return boardEntry{}, err
	}
	e := boardEntry{st: st}
	e.fold(events)
	return e, nil
}

// hostFromJournal derives the host of a run from its recorded start argv —
// the spawn intent carries the command the adapter launched. The fold is the
// detail view's (detailFold): one host fold for both readers, and its
// newest-start-row-wins rule is the one a correction needs, so a taken-over
// run is steered on the host of its current attempt. The reading rides the
// model's detail fold (SPEC-062 AC4); a run the model does not carry folds its
// own rows.
func (c *Chief) hostFromJournal(ctx context.Context, runID string) (hostadapter.Host, error) {
	if d, ok := c.cachedDetail(runID); ok && d.host != "" {
		return d.host, nil
	}
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return "", err
	}
	if len(events) == 0 {
		return "", fmt.Errorf("%w: %s", ErrUnknownRun, runID)
	}
	host, _, _ := detailFold(events)
	if host == "" {
		return "", fmt.Errorf("%w: %s names no known host command in its start record; pass host on the correction",
			ErrNotSteerable, runID)
	}
	return host, nil
}

// hostByCommand maps the adapter's launch commands back to their hosts —
// the same commands the adapter's per-host specs launch.
// adapterFinishRun is FinishRun's default: the node agent's finished-run close,
// reached through the adapter the Chief was built with (SPEC-044 ### CDT-859
// AC3). An agent with no such verb is a Chief that closes nothing: the finding
// stands and the next tick asks again.
func (c *Chief) adapterFinishRun(ctx context.Context, runID string,
	res agent.FinishedSignal) error {
	if c.Adapter == nil {
		return fmt.Errorf("chief: no node agent to close run %s", runID)
	}
	return c.Adapter.CompleteFinished(ctx, c.eng, runID, res)
}

func hostByCommand(command string) (hostadapter.Host, bool) {
	switch command {
	case "claude":
		return hostadapter.HostClaudeCode, true
	case "grok":
		return hostadapter.HostGrok, true
	case "omp":
		return hostadapter.HostOmp, true
	default:
		return "", false
	}
}

// RunStatus is one run the Chief reports: the replayed journal state plus
// the queue state of its runner.
type RunStatus struct {
	RunID           string      `json:"run_id"`
	State           string      `json:"state"`
	Ticket          string      `json:"ticket,omitempty"`
	Workflow        string      `json:"workflow,omitempty"`
	Model           string      `json:"model,omitempty"`
	Owner           string      `json:"owner,omitempty"`
	Stint           int         `json:"stint,omitempty"`
	LastHeartbeatTS string      `json:"last_heartbeat_ts,omitempty"`
	Halt            *HaltReport `json:"halt,omitempty"`
	// Slot is the runner's queue state — held, waiting, or released (the
	// C5 vocabulary); empty when the run holds no slot.
	Slot string `json:"slot,omitempty"`
	// SlotHost is the host the refused grant named — the CDT-721-C5
	// waiting marker the board renders as "waiting for a spawn slot on
	// <host>". It is set only when the strongest slot state is waiting:
	// an admitted (held) run carries no host marker.
	SlotHost string `json:"slot_host,omitempty"`
	// Host is the matrix host the run rides (CDT-763-C4): the board's
	// Host column, read off the newest agent.start intent's command
	// (chief.hostByCommand, detail.detailFold). A run that waits for a
	// spawn slot keeps the host its refused grant named. Empty when the
	// journal names no start the rule recognizes.
	Host string `json:"host,omitempty"`
	// Title is the ticket title the run's journal names (CDT-763-C4):
	// the store H1 the ticket.title rows carry. Empty when the journal
	// names none — the board's fallback reading covers the gap.
	Title string `json:"title,omitempty"`
	// Phase is the run's current phase (the board's AC): the rung of the
	// Chief UI's stage bar that the replayed journal state and the ticket's
	// decision-card ledger set fold onto at serve time (SPEC-044 ### CDT-816
	// AC1). Empty when the run carries no phase data — no claim row and no
	// mapped card — the reading fails closed, and the state field still says
	// where the machine is.
	Phase string `json:"phase,omitempty"`
	// QueuePosition is the run's waiting runner's position in the queue:
	// 1-based among the waiting slots, in ledger order. 0 means the run
	// holds no waiting runner (a held or released slot queues no one).
	QueuePosition int `json:"queue_position,omitempty"`
	// RunnerType is the node's runner selection (the C4 closed set) — the
	// runner every run on this node rides. Empty when the node has no
	// selection.
	RunnerType string `json:"runner_type,omitempty"`
	// SupersededBy names the ticket's carrying attempt (CDT-788 R1, AC1, amended
	// by CDT-956): the newest live-or-result attempt, falling back to the newest
	// attempt when none qualifies. Every other attempt names that carrier; the
	// carrier carries none, and the other attempts live on its detail under
	// "Earlier attempts" (AC2).
	SupersededBy string `json:"superseded_by,omitempty"`
	// ResolvedBy names the completed attempt that resolved this halted
	// attempt (CDT-788 R2, AC3): a later run_completed on the same ticket
	// ships the ticket, so the halt asks nothing. A later run_failed
	// resolves nothing (Step-5 ruling Q1).
	ResolvedBy string `json:"resolved_by,omitempty"`
	// Archived is the idle-halt reading (CDT-788 R4, AC5): the run's state
	// is a halt and its newest journal event is older than archiveAge at
	// serve time. The clock is the journal's own timestamp, never the page's
	// wall clock.
	Archived bool `json:"archived,omitempty"`
	// NeedsOperator is the live-work reading (CDT-788 R3/R5, AC1/AC6): the
	// run still pages the operator after R1–R4 — a stalled run, or a halt
	// the operator did not choose, that is neither superseded, resolved,
	// nor archived. A failed run never carries it: it is terminal history
	// (Step-5 ruling Q2).
	NeedsOperator bool `json:"needs_operator"`
	// Shipped is the Stop-after-ship reading (SPEC-044 CDT-812 AC3): the run
	// sits in the halt the operator chose and its ticket carries AC1's ship
	// signals — a ship-choice card in its ledger and a commit naming it on
	// master — served so the page can word the run Shipped beside the Completed
	// icon. The journal row stays run_halted with reason operator_halt and State
	// keeps naming it: this is a serve-time reading, and it never rewrites the
	// record.
	Shipped bool `json:"shipped,omitempty"`
	// ShippedVersion is the ticket's release version, read from the subject of
	// the release commit on master that names it (SPEC-056 ### CDT-872 AC2): the
	// Today digest's ship row names the version, and it is absent when no release
	// commit names the ticket or its subject carries no version token. Served
	// beside the shipped reading and costs no second git process — the same
	// cached master log (SPEC-044 ### CDT-822 AC2).
	ShippedVersion string `json:"shipped_version,omitempty"`
	// ShippedTS is that release commit's own stamp in the record's UTC form
	// (SPEC-056 ### CDT-872 AC2): the day the ship landed is the day the release
	// commit is dated, not the row's last heartbeat. Absent when the log carries
	// no readable date; the ship row then prints no time and stays a ship row.
	ShippedTS string `json:"shipped_ts,omitempty"`
	// Lifecycle is the run's own lifecycle rows — the run_claimed, run_started,
	// run_halted, run_resumed, run_suspended, run_completed, and run_failed rows
	// the journal carries, oldest first, with the journal's timestamps (SPEC-056
	// ### CDT-872 AC2). The Today digest's day counts fold from these; the page
	// counts the rows it is served and prints no figure of its own. The set rides
	// the board cache's fold, so the read costs no second decode.
	Lifecycle []LifecycleRow `json:"lifecycle,omitempty"`
	// TodayCards are the ticket's decision cards whose stamp names the day the
	// digest reads (SPEC-056 ### CDT-872 AC2): the card's gate, its decision
	// verb, its decider, and its time. They ride the runs read only for a read
	// that asks for the digest (GET /v1/runs?digest=today), so the plain board
	// read pays no ledger walk.
	TodayCards []DecisionCard `json:"today_cards,omitempty"`
	// Corrections is the correction queue (SPEC-044 ### CDT-828 AC2): one entry
	// per agent.steer pair the journal carries, oldest first, each naming the
	// state that correction reached — queued, injected (with the landing
	// timestamp), or failed. This is the reading surface the corrections POST
	// points at: GET /v1/runs and GET /v1/runs/{run} both serve it, and
	// GET /v1/runs/{run}/corrections answers the same projection on its own
	// (SPEC-057 CDT-855-C2 AC5). Empty when the run carries no correction.
	Corrections []CorrectionReport `json:"corrections,omitempty"`
	// CardViolations is the card-provenance reading (SPEC-044 ### CDT-854 AC3):
	// one entry per operator/actor card the journal cannot link, oldest first,
	// each naming the ledger it came from, the file its line was quarantined to,
	// and the `card_provenance_violation` row that records the refusal. Served on
	// GET /v1/runs and GET /v1/runs/{run}; empty when the run carries none.
	CardViolations []CardViolation `json:"card_violations,omitempty"`
	// Suspend is the parked run's record (SPEC-054 AC1, AC4): the row that put
	// the run in `suspended`, whether the operator forced past the boundary
	// report, and every subagent and background shell the unload ended. nil on
	// every row the journal does not park.
	Suspend *journal.Suspension `json:"suspension,omitempty"`
	// Recovery is the recovery-ladder reading (SPEC-044 ### CDT-860 AC1): one
	// entry per ladder step row the journal carries, oldest first, naming the
	// ladder, the step, its episode, and what the step answered. The Chief UI's
	// run timeline words these rows; the read costs no second decode.
	Recovery []RecoveryStep `json:"recovery,omitempty"`
	// OperatorQuestion is the sentence the ladder's open operator question asks
	// (SPEC-044 ### CDT-860 AC2, SCOPE-Q-3): the question step's own words,
	// served beside needs_operator. Empty when no ladder question stands —
	// durable progress newer than the question's stamp clears it.
	OperatorQuestion string `json:"operator_question,omitempty"`
	// WaitingModel is the model-outage reading (SPEC-044 ### CDT-860 AC6): the
	// run's newest model_outage ladder step is a wait, so the run sits on a
	// model server chiefd is polling read-only. The flag halts nothing and
	// spends no retry budget.
	WaitingModel bool `json:"waiting_model,omitempty"`
	// Release is the post-release episode reading (SPEC-063 ### CDT-861 AC8):
	// the release the episode watches, the tickets its subject names, every
	// journaled step, and the operator question that stands open. nil on every
	// row the journal carries no episode for.
	Release *ReleaseEpisode `json:"release,omitempty"`

	// The journal readings the live-work fold rides, carried from the replay
	// so the fold needs no second read. They are unexported: the payload is
	// the four fields above, and these never reach the page.
	status       journal.Status
	haltSeq      int64
	completedSeq int64
	newestTS     string
	quietNow     bool
	// shippedNow is the ship reading the fold rides for a ticket that shipped
	// without the journal seeing it (SPEC-044 ### CDT-812 AC3): the halt whose
	// ticket carries the ship card and the master fold. The page reads the
	// served needs_operator reading it folds, so it carries no field of its own.
	shippedNow bool
	// progressTS, attemptTS, and cardTS are the run's progress readings — the
	// durable stamps a failed correction is compared against (SPEC-045
	// ### CDT-888 AC2): the last session output time, the attempt boundary, and
	// the newest mapped decision-card stamp the served phase fold accepts. They
	// ride the same replay and the same ledger walk the row is built off, so the
	// open-predicate reading costs no second read. Unexported: the page reads the
	// needs_operator reading they fold, never the stamps.
	progressTS string
	attemptTS  string
	cardTS     string
	// questionTS is the stamp of the ladder's open operator question row
	// (SPEC-044 ### CDT-860 SCOPE-Q-3): the stamp durable progress must pass to
	// clear the needs-operator reading. Unexported — the page reads the served
	// needs_operator and operator_question fields.
	questionTS string
	// releaseOpen is the post-release episode's open-question reading
	// (SPEC-063 ### CDT-861 AC8): the episode row's own needs-operator signal,
	// served off the episode's row and not folded away by the release ticket's
	// attempt group. Unexported — the page reads needs_operator and
	// operator_question.
	releaseOpen bool
}

// HaltReport is one named halt: its reason and its remaining retry budget
// (AC5), plus whether the operator channel has been paged for it.
type HaltReport struct {
	RunID string `json:"run_id"`
	// Seq is the seq of the run_halted row — the key the phone channel
	// records answer.
	Seq       int64  `json:"seq"`
	Reason    string `json:"reason"`
	Detail    string `json:"detail,omitempty"`
	Budget    int    `json:"retry_budget"`
	Remaining int    `json:"retry_remaining"`
	TS        string `json:"ts"`
	Notified  bool   `json:"notified"`
	// Gate and Rationale are the card question the run is parked on
	// (SPEC-044 CDT-731 AC4): the gate the terminal halt card asked at and
	// the bounded rationale it gave, parsed out of the workflow halt's
	// detail. Empty on every halt no card wrote.
	Gate      string `json:"gate,omitempty"`
	Rationale string `json:"rationale,omitempty"`
	// BlockingCondition is the card's own BC token (SPEC-056 ### CDT-871 AC2):
	// the `bc=` the terminal halt card wrote into the same sentence, parsed by
	// the one detail reader beside the gate and the rationale. Empty on every
	// halt no card wrote — the explicit absence reading the card renders.
	// The field rides GET /v1/halts with the run reads, as gate and rationale
	// have since CDT-731 AC4: AC7 is additive, so a reader of the shipped
	// shape keeps every key it reads and sees one more on a card halt only.
	// TestHaltsSurfaceKeepsItsShapeWithTheAdditiveField pins both key sets.
	BlockingCondition string `json:"blocking_condition,omitempty"`
	// Ask is the question a parked ask names (SPEC-059 ### CDT-883 AC1): every
	// question's text with each option's label and description, plus the
	// tool-call/request binding and the session id the operator's answer must
	// echo. Decoded off the halt row's own detail by the one ask codec, so the
	// card words the question from the journal alone — across a chiefd restart
	// included. nil on every halt no ask asked — the same additive law as gate,
	// rationale, and blocking_condition, pinned by
	// TestHaltsSurfaceKeepsItsShapeWithTheAdditiveField.
	Ask *acpwire.AskRequest `json:"ask,omitempty"`
}

// workflowHaltQuestion parses the card question out of a workflow halt's
// detail — the format the agent's park writes: the terminal card's BC, its
// gate, and its bounded rationale. A detail that is not that sentence — any
// other halt's row — parses to no question.
//
// COPY-ACCEPTED: divergence-expected — one pair, across runtimes: this RE2
// literal and the board's JavaScript reader (web/halt-question.js
// HALT_QUESTION_RE, the one sentence reader every script on the page uses).
// Two runtimes share no regex literal, so the pair is pinned in the suites:
// the chief tests parse the sentence here, and web_test.go pins the shipped
// bytes there and proves the page carries no second copy.
var workflowHaltQuestionRE = regexp.MustCompile(
	`^the last autopilot card of ticket \S+ is a halt: bc=(\S+) ` +
		`\(terminal autopilot card\) gate=(.*) rationale=(.*)$`)

// haltQuestion splits the card question out of a run_halted detail. The
// greedy gate group meets the last ` rationale=` in the sentence, so a
// rationale that repeats the key stays whole.
func haltQuestion(detail string) (blocking, gate, rationale string) {
	m := workflowHaltQuestionRE.FindStringSubmatch(detail)
	if m == nil {
		return "", "", ""
	}
	return m[1], m[2], m[3]
}

// haltReport builds one HaltReport from a replayed halt row. The two detail
// readers are the closed pair: the card-sentence reader for a workflow halt,
// the ask codec for a parked ask (SPEC-059 ### CDT-883 AC1). A detail neither
// reader claims serves its reason alone.
func haltReport(runID string, h journal.Halt) HaltReport {
	blocking, gate, rationale := haltQuestion(h.Detail)
	rep := HaltReport{
		RunID: runID, Seq: h.Seq, Reason: h.Reason, Detail: h.Detail,
		Gate: gate, Rationale: rationale, BlockingCondition: blocking,
		Budget: h.Budget, Remaining: h.Remaining, TS: h.TS,
	}
	if ask, asked := acpwire.DecodeAskHaltDetail(h.Detail); asked {
		rep.Ask = &ask
	}
	return rep
}

// Runs reports every run in the journal (AC2): the replayed state of each,
// with its queue slot. The answer is the fold of the rows, never prose. The
// rows serve from the board cache (SPEC-044 ### CDT-822 AC7) and the
// live-work rules (CDT-788 R1–R5) fold last, over the whole set, so one row
// per ticket and one needs-operator reading reach every reader.
func (c *Chief) Runs(ctx context.Context) ([]RunStatus, error) {
	return c.boardRuns(ctx)
}

// runsFull is the board read the cache replaced: the replayed state of every
// run, decoded from the journal per read. The cache falls back to it — the
// fail-closed path AC7 names. acked is the read's acknowledgment set, read once
// by the caller (SPEC-045 ### CDT-888 AC4).
func (c *Chief) runsFull(ctx context.Context, acked ackSet) ([]RunStatus, error) {
	ids, err := c.runIDsFull(ctx)
	if err != nil {
		return nil, err
	}
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RunStatus, 0, len(ids))
	for _, id := range ids {
		rs, err := c.statusFull(ctx, id, slots, backfillOn, acked)
		if err != nil {
			return nil, err
		}
		out = append(out, rs)
	}
	c.foldLiveWork(out, c.now())
	return out, nil
}

// titleBackfill is one status read's permission to write the title row the fold
// backfills (SPEC-045 ### CDT-789 AC1: a run the journal leaves untitled whose
// ticket resolves to a titled item gains its one ticket.title row on the serve
// that reads it). The board and every page read take backfillOn; the one read
// that stands in front of a refusal takes backfillOff and answers the identical
// row, because the title reading itself never depends on the write (the fold
// names the work, it does not invent it — SPEC-055 AC4).
type titleBackfill bool

const (
	backfillOn  titleBackfill = true
	backfillOff titleBackfill = false
)

// Run reports one run (AC2). The live-work flags ride it too: they are a
// ticket's reading, so the row folds with the attempts of its own ticket —
// the same answer the board gives for it.
func (c *Chief) Run(ctx context.Context, runID string) (RunStatus, error) {
	return c.runRead(ctx, runID, backfillOn)
}

// runReadOnly is the Chief's non-writing read of one run. The board's serve
// backfills the title row a run's ticket resolves to (SPEC-045 ### CDT-789 AC1);
// a read that stands in front of a refusal takes this path, so the answer verb's
// refusals leave the journal exactly as they found it (SPEC-056 ### CDT-871 AC4:
// a refusal writes no card and no journal row). Every other reading of one run
// is Chief.Run.
func (c *Chief) runReadOnly(ctx context.Context, runID string) (RunStatus, error) {
	return c.runRead(ctx, runID, backfillOff)
}

// runRead is one run's read: the replayed row, the family's live-work fold, and
// the title backfill's write permission (titleBackfill). The acknowledgment
// record is read once for the read (SPEC-045 ### CDT-888 AC4).
func (c *Chief) runRead(ctx context.Context, runID string, fill titleBackfill) (RunStatus, error) {
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		return RunStatus{}, err
	}
	acked := c.ackedKeysMemoized()
	rs, err := c.status(ctx, runID, slots, fill, acked)
	if err != nil {
		return RunStatus{}, err
	}
	ids, err := c.runIDs(ctx)
	if err != nil {
		return RunStatus{}, err
	}
	// The attempt grammar (M2) names the family the allocator writes — the
	// plain slug and its `<slug>-rN` attempts — so one detail read costs the
	// ticket's attempts and nothing more. The replayed key confirms the pair,
	// which is the ticket field the journal carries.
	key := liveWorkKey(rs)
	group := []RunStatus{rs}
	for _, id := range ids {
		if id == runID {
			continue
		}
		if _, ok := attemptOf(key, id); !ok {
			continue
		}
		other, err := c.status(ctx, id, slots, fill, acked)
		if err != nil {
			return RunStatus{}, err
		}
		if liveWorkKey(other) == key {
			group = append(group, other)
		}
	}
	c.foldLiveWork(group, c.now())
	for _, g := range group {
		if g.RunID == runID {
			rs.SupersededBy, rs.ResolvedBy = g.SupersededBy, g.ResolvedBy
			rs.Archived, rs.NeedsOperator = g.Archived, g.NeedsOperator
			// The shipped reading rides the same fold (SPEC-044 CDT-812 AC3):
			// the detail page and the Today chip read this doc, so the flag
			// the fold derived for the row lands on the served answer too.
			rs.Shipped = g.Shipped
		}
	}
	return rs, nil
}

// status builds one run's status from its replay and the slot ledger. The
// board cache serves the replay when the serve refreshed it (SPEC-044
// ### CDT-822 AC7); an unknown run or a failed refresh takes the full read.
// The fill flag is the title backfill's write permission, threaded to the one
// fold that writes (finishStatus), and acked is the read's acknowledgment set,
// read once for the read (SPEC-045 ### CDT-888 AC4).
func (c *Chief) status(ctx context.Context, runID string, slots []queue.Slot,
	fill titleBackfill, acked ackSet) (RunStatus, error) {
	if err := c.refreshBoard(ctx); err != nil {
		return c.statusFull(ctx, runID, slots, fill, acked)
	}
	e, ok := c.boardSnapshot(runID)
	if !ok {
		return c.statusFull(ctx, runID, slots, fill, acked)
	}
	return c.boardRow(ctx, e, slots, c.now(), fill, acked), nil
}

// statusFull builds one run's status from its replay and the slot ledger —
// the read the cache replaced. The cache falls back to it: an unknown run
// and a failed refresh both take this path (SPEC-044 ### CDT-822 AC7). The
// row builds off the same fold the cache carries — the replayed state, the
// last-wins readings, and the detail — so the two reads answer identically
// by construction, and the serve-time readings (the shipped reading among
// them, SPEC-044 ### CDT-812 AC3) still read at serve time. The fill flag is the
// title backfill's write permission (titleBackfill), and acked is the read's
// acknowledgment set, read once for the read (SPEC-045 ### CDT-888 AC4).
func (c *Chief) statusFull(ctx context.Context, runID string, slots []queue.Slot,
	fill titleBackfill, acked ackSet) (RunStatus, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return RunStatus{}, err
	}
	if len(events) == 0 {
		return RunStatus{}, fmt.Errorf("%w: %s", ErrUnknownRun, runID)
	}
	st, err := c.eng.RunState(ctx, runID)
	if err != nil {
		st, err = rawReplayState(events, err)
		if err != nil {
			return RunStatus{}, err
		}
	}
	e := &boardEntry{st: st}
	e.fold(events)
	return c.boardRow(ctx, *e, slots, c.now(), fill, acked), nil
}

// slotState picks the strongest queue state a run's runners carry: a runner
// waiting on a cap outranks one holding its slot. The second result is the
// host that strongest state's slot named (the CDT-721-C5 waiting marker):
// the refused grant's host for a waiting state, empty for every other.
func slotState(slots []queue.Slot, runID string) (state, host string) {
	for _, s := range slots {
		if s.RunID != runID {
			continue
		}
		switch s.State {
		case queue.SlotWaiting:
			return queue.SlotWaiting, s.Host
		case queue.SlotHeld:
			state = queue.SlotHeld
		case queue.SlotReleased:
			if state == "" {
				state = queue.SlotReleased
			}
		}
	}
	return state, ""
}

// Check is one run of the checks reading (AC2): the run's integrity as the
// journal carries it — the effects with no outcome yet, the reconciler
// repairs, and the watchdog reading.
type Check struct {
	RunID string `json:"run_id"`
	State string `json:"state"`
	// Stalled is the watchdog reading: the heartbeat is past the stall
	// limit the run_started row journaled.
	Stalled bool `json:"stalled"`
	// LastProgressTS is the last session output time the run's run_progress
	// rows journaled (SPEC-044 CDT-671 AC2): a reading beside Stalled, never a
	// substitute for it. The empty string is the reading for a run whose runner
	// carries no output capture — the container runner — and for one whose
	// session has written nothing yet. It is never filled in from the
	// heartbeat.
	LastProgressTS string `json:"last_progress_ts"`
	// NoProgress is the progress reading, not the watchdog's: the run is
	// running, it carries a progress time, and the quiet since that time passes
	// the no-progress bound its own run_started row journaled (SPEC-044
	// CDT-671 AC3). The flag halts nothing and spends no retry budget, and a run
	// with no progress time is never flagged.
	NoProgress bool `json:"no_progress"`
	// IdleTurn is the host-session reading, not the journal's: the run is
	// running, its session's newest event is a completed turn end, no helper
	// agent is running, and the idle bound has passed since that stamp
	// (SPEC-044 ### CDT-859 AC2). It is served from the last watch pass's
	// findings, so it clears on the tick the session starts working again. The
	// flag halts nothing and spends no budget.
	IdleTurn bool `json:"idle_turn"`
	// ProgressLimitS is the no-progress bound the run's own run_started row
	// journaled, in seconds (SPEC-044 CDT-671 AC3). It rides the row so the
	// Stalled badge can name the bound beside the quiet it passed
	// (SPEC-045 ### CDT-836 AC4) — the page needs no second read for it. 0 is
	// the reading for a run that carries no bound, and the badge names none.
	ProgressLimitS int64 `json:"progress_limit_s,omitempty"`
	// PendingEffects are the recorded effects with no outcome row — an
	// effect whose outcome never landed is the reconciler's work list.
	PendingEffects []string `json:"pending_effects,omitempty"`
	// NoTurnBegin is the premise's turn-begin reading (SPEC-044 ### CDT-884 AC9):
	// the run's premise frame reached the child and the host streamed no
	// turn-begin witness within the named bound, so the premise closed
	// `delivered: false`. It is the reading the driver observes without waiting
	// for the 45–50-minute stall watcher; the flag halts nothing — the closed
	// premise row and its halt are the record.
	NoTurnBegin bool `json:"no_turn_begin,omitempty"`
	// NoTurnBeginCause is the named cause that reading carries (AC4), and
	// NoTurnBeginWaitS the witness bound in seconds it passed (AC9). Both are
	// empty/0 for a run that names no such reading.
	NoTurnBeginCause string `json:"no_turn_begin_cause,omitempty"`
	NoTurnBeginWaitS int64  `json:"no_turn_begin_wait_s,omitempty"`
	Repairs          int    `json:"repairs"`
	// Recovery is the ladder-step reading (SPEC-044 ### CDT-860 AC1): the run's
	// journaled ladder steps, oldest first. The count of repair rows a run carries
	// no longer says what the ladder did; these rows do.
	Recovery []RecoveryStep `json:"recovery,omitempty"`
	// WaitingModel is AC6's model-outage reading: the run's newest model_outage
	// step is a wait. It halts nothing and spends no budget.
	WaitingModel bool `json:"waiting_model,omitempty"`
	// OperatorQuestion is the open ladder question's own sentence
	// (SPEC-044 ### CDT-860 SCOPE-Q-3), served beside the needs-operator reading
	// the same row raises. Empty when no ladder question stands.
	OperatorQuestion string `json:"operator_question,omitempty"`
	// Takeover is the last takeover scan's report line for this run — the
	// run it skipped (SPEC-044 M5) or refused (M6), named on the reading so
	// an operator sees why a selected run never came back (AC5). Empty for a
	// run the scan took over, and for one it never selected.
	Takeover []string `json:"takeover,omitempty"`
}

// Checks reports every run's integrity reading (AC2): the journal state,
// plus the last takeover scan's reading for the run (SPEC-044 AC5).
func (c *Chief) Checks(ctx context.Context) ([]Check, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	now := c.now()
	out := make([]Check, 0, len(ids))
	for _, id := range ids {
		st, err := c.eng.RunState(ctx, id)
		if err != nil {
			return nil, err
		}
		// The watchdog's and the progress readings judge the supervisor's
		// in-memory stamps, not the coalesced rows (SPEC-062 AC3).
		st = c.liveOverlay(st)
		chk := Check{RunID: id, State: st.Name(), Repairs: len(st.Repairs),
			LastProgressTS: st.ProgressTS, ProgressLimitS: st.ProgressLimitS}
		if _, _, stalled := st.StallReading(now); stalled {
			chk.Stalled = true
		}
		// The progress flag is a reading beside the stall, never an action: no
		// halt, no retry budget, and a run with no progress time has nothing to
		// judge (SPEC-044 CDT-671 AC3).
		if st.Status == journal.StatusRunning && st.ProgressLimitS > 0 && st.ProgressTS != "" &&
			st.SinceProgress(now) > time.Duration(st.ProgressLimitS)*time.Second {
			chk.NoProgress = true
		}
		// The premise's no-turn reading (SPEC-044 ### CDT-884 AC9): the named cause
		// its closed row carries, read off the journal like every other flag here —
		// never a guess, never a second halt.
		if cause, waitS, noTurn := st.PremiseNoTurn(); noTurn {
			chk.NoTurnBegin = true
			chk.NoTurnBeginCause, chk.NoTurnBeginWaitS = cause, waitS
		}
		for _, e := range st.PendingEffects() {
			chk.PendingEffects = append(chk.PendingEffects, e.Effect+" "+e.Key)
		}
		// The idle reading is a running-session reading: the scan's own snapshot
		// is swapped every pass, and a run the finished-workflow close just
		// completed is named by its terminal state, never by the flag it wore
		// while it was running (SPEC-044 ### CDT-859 AC2).
		if st.Status == journal.StatusRunning {
			chk.IdleTurn = c.servedIdleTurn(id)
		}
		// The recovery-ladder readings (SPEC-044 ### CDT-860 AC1, AC6) fold off
		// the same replayed state the other flags here read, so the checks
		// reading, the board row, and the run detail name one ladder state.
		chk.Recovery, chk.OperatorQuestion, _, chk.WaitingModel =
			recoveryReadings(st, st.ProgressTS, st.AttemptTS, "")
		chk.Takeover = c.takeoverReading(id)
		out = append(out, chk)
	}
	return out, nil
}

// Standup is the stand-up report (AC2): the active and the finished runs,
// their halts, and the queue — one composition of journal and queue state,
// never prose.
type Standup struct {
	GeneratedAt string       `json:"generated_at"`
	Active      []RunStatus  `json:"active"`
	Finished    []RunStatus  `json:"finished"`
	Halts       []HaltReport `json:"halts"`
	Slots       []queue.Slot `json:"slots"`
}

// Standup builds the stand-up report (AC2).
func (c *Chief) Standup(ctx context.Context) (*Standup, error) {
	runs, err := c.Runs(ctx)
	if err != nil {
		return nil, err
	}
	halts, err := c.Halts(ctx)
	if err != nil {
		return nil, err
	}
	slots, err := c.Queue.Slots(ctx)
	if err != nil {
		return nil, err
	}
	up := &Standup{
		GeneratedAt: journal.FormatTS(c.now()),
		Active:      []RunStatus{},
		Finished:    []RunStatus{},
		Halts:       halts,
		Slots:       slots,
	}
	for _, rs := range runs {
		if isTerminalState(rs.State) {
			up.Finished = append(up.Finished, rs)
		} else {
			up.Active = append(up.Active, rs)
		}
	}
	return up, nil
}

// isTerminalState reports whether a state name is one of the two terminal
// states.
func isTerminalState(state string) bool {
	return state == string(journal.StatusCompleted) || state == string(journal.StatusFailed)
}

// Graph serves the C3 lifecycle graph (the board's AC): the committed
// graph file, loaded once through control-plane/lifecycle — the only
// reader that validates it. The answer is the graph data itself, never a
// second copy of it and never a rendering of it.
func (c *Chief) Graph() (*lifecycle.Graph, error) {
	c.graphOnce.Do(func() {
		c.graphVal, c.graphErr = lifecycle.LoadDefault()
	})
	return c.graphVal, c.graphErr
}

// Halts reports every named halt in the journal (AC5): the reason and the
// remaining retry budget the halt row carries, and whether the page
// actually reached the operator — only a delivered outcome answers it.
//
// The report is the read model's (SPEC-062 ### CDT-897 AC1/AC2): the halt rows
// come off the board fold the memo carries and the `Notified` flag off the page
// record tailed at its last-read offset, so a warm serve decodes no journal row
// and reads no byte of an unchanged record. A fold or a record read the model
// cannot prove answers the full fold — the fail-closed arm SPEC-062 MUST names.
func (c *Chief) Halts(ctx context.Context) ([]HaltReport, error) {
	halts, err := c.haltModelRows(ctx)
	if err != nil {
		return nil, err
	}
	delivered, err := c.deliveredKeysMemoized()
	if err != nil {
		return nil, err
	}
	out := make([]HaltReport, 0, len(halts))
	for _, h := range halts {
		h.Notified = delivered[h.key()]
		out = append(out, h)
	}
	return out, nil
}

// haltsFull is the report the read model replaced: every halt row decoded from
// the journal, each answered by a whole read of the page record. It is the
// golden reference of the served report and the fail-closed arm every reader
// that cannot prove its memo takes.
func (c *Chief) haltsFull(ctx context.Context) ([]HaltReport, error) {
	halts, err := c.haltRowsFull(ctx)
	if err != nil {
		return nil, err
	}
	delivered, err := c.deliveredKeys()
	if err != nil {
		return nil, err
	}
	out := make([]HaltReport, 0, len(halts))
	for _, h := range halts {
		h.Notified = delivered[h.key()]
		out = append(out, h)
	}
	return out, nil
}

// haltRows folds every halt row of the journal, in (run id, seq) order. The
// halts ride each run's replayed state, so the board cache answers the list
// (SPEC-055 AC1/AC2): runIDs refreshes the cache, and a journal that has not
// moved since the last serve decodes no row at all. A run the cache does not
// carry — a serve on the fail-closed path — takes the per-run replay the
// cache replaced, so the served set is the set the full fold answers.
func (c *Chief) haltRows(ctx context.Context) ([]HaltReport, error) {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	var out []HaltReport
	for _, id := range ids {
		halts, ok := c.cachedHalts(id)
		if !ok {
			st, err := c.eng.RunState(ctx, id)
			if err != nil {
				events, eventsErr := c.eng.Events(ctx, id)
				if eventsErr != nil {
					return nil, eventsErr
				}
				st, err = rawReplayState(events, err)
				if err != nil {
					return nil, err
				}
			}
			halts = st.Halts
		}
		out = appendHaltReports(out, id, halts)
	}
	sortHaltReports(out)
	return out, nil
}

// appendHaltReports folds one run's halts onto the halt set — the fold every
// halt reader shares: the board fold, the board-cached fold, and the full fold.
func appendHaltReports(out []HaltReport, runID string, halts []journal.Halt) []HaltReport {
	for _, h := range halts {
		out = append(out, haltReport(runID, h))
	}
	return out
}

// sortHaltReports orders a halt set by (run id, seq), the order every halt
// surface serves.
func sortHaltReports(out []HaltReport) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].RunID != out[j].RunID {
			return out[i].RunID < out[j].RunID
		}
		return out[i].Seq < out[j].Seq
	})
}

// cachedHalts is one run's halt list as the board cache replays it — the same
// state Engine.RunState projects. A false is a run the cache does not carry.
func (c *Chief) cachedHalts(runID string) ([]journal.Halt, bool) {
	e, ok := c.boardSnapshot(runID)
	if !ok {
		return nil, false
	}
	return e.st.Halts, true
}

// haltRowsFull folds every halt row of the journal by the read the model
// replaced: every run id read from the journal's rows, every run decoded, its
// halts collected, (run id, seq) order. The halt memo and the board-cached fold
// fall back to it — the fail-closed arm SPEC-062 MUST names, never a stale set.
func (c *Chief) haltRowsFull(ctx context.Context) ([]HaltReport, error) {
	ids, err := c.runIDsFull(ctx)
	if err != nil {
		return nil, err
	}
	var out []HaltReport
	for _, id := range ids {
		st, err := c.eng.RunState(ctx, id)
		if err != nil {
			events, eventsErr := c.eng.Events(ctx, id)
			if eventsErr != nil {
				return nil, eventsErr
			}
			st, err = rawReplayState(events, err)
			if err != nil {
				return nil, err
			}
		}
		out = appendHaltReports(out, id, st.Halts)
	}
	sortHaltReports(out)
	return out, nil
}

// runIDs lists the run ids the journal carries, in first-appearance order.
// The board cache serves the order when the serve refreshed it (SPEC-044
// ### CDT-822 AC7); a failed refresh takes the full read.
func (c *Chief) runIDs(ctx context.Context) ([]string, error) {
	if err := c.refreshBoard(ctx); err != nil {
		return c.runIDsFull(ctx)
	}
	return c.boardIDs(), nil
}

// runIDsFull lists the run ids the journal carries, in first-appearance
// order — the read the cache replaced (SPEC-044 ### CDT-822 AC7).
func (c *Chief) runIDsFull(ctx context.Context) ([]string, error) {
	events, err := c.eng.AllEvents(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ids []string
	for _, ev := range events {
		if !seen[ev.RunID] {
			seen[ev.RunID] = true
			ids = append(ids, ev.RunID)
		}
	}
	return ids, nil
}

// runExists reports whether the journal holds any row for a run id.
func (c *Chief) runExists(ctx context.Context, runID string) (bool, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return false, err
	}
	return len(events) > 0, nil
}

// now is the clock of the checks and the stand-up reading.
func (c *Chief) now() time.Time {
	if c.Now == nil {
		return time.Now().UTC()
	}
	return c.Now().UTC()
}

// hostList is the closed host set, for error text.
func hostList() string {
	parts := make([]string, 0, len(hostadapter.Hosts))
	for _, h := range hostadapter.Hosts {
		parts = append(parts, string(h))
	}
	return strings.Join(parts, ", ")
}
