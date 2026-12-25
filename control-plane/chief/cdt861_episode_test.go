package chief

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-861 — the chiefd post-release watch
// ---------------------------------------------------------------------------
//
// The fixtures are seam-only: the git reads, the `gh` CI reads, the plugin CLI,
// and the self-deploy child are all injected, the clock is injected, and nothing
// here starts a gh process, a network call, or skills/control-plane/setup.sh.
// Every fixture writes its rows into a temp journal and reads them back through
// the shipped fold, so the journal is the record the tests prove.

var cdt861Base = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

const (
	// cdt861Version is the release the fixtures tag, in the tag's own spelling.
	cdt861Version = "v2.10.19"
	// cdt861SHA is the release commit the tag stands on.
	cdt861SHA = "abcdef0123456789abcdef0123456789abcdef01"
	// cdt861PrevVersion and cdt861PrevSHA are the previous cut — the release
	// origin/master carries while the next cut is still on local master.
	cdt861PrevVersion = "v2.10.18"
	cdt861PrevSHA     = "beef0123abcdef0123456789abcdef0123456789"
	// cdt861Episode is the episode's run id (SPEC-063 Scope notes).
	cdt861Episode = "postrelease:v2.10.19"
	// cdt861Subject is a release-fold subject: the version token and the
	// tickets the release shipped.
	cdt861Subject = "fix: v2.10.19 — Chief watches its own release (CDT-861, CDT-893)."
	// cdt861RunURL is one Actions run's URL, the base of AC4's job link.
	cdt861RunURL = "https://github.com/cold-dark-void/dev-team/actions/runs/5001"
)

// errCDT861Gh is the gh refusal a CI-seam fixture answers, and stepTickCDT861 is
// the clock move between two watch ticks.
var errCDT861Gh = errors.New("gh: HTTP 502, bad gateway")

const stepTickCDT861 = time.Minute

// cdt861SetupBound is the fixtures' post-restart identity window: the deploy
// seam's `timeout 900` shortened so a test moves the injected clock across it
// instead of sleeping (SPEC-063 ### CDT-861 AC7).
const cdt861SetupBound = 90 * time.Second

// cdt861Commit is one master-log row the git seam answers.
type cdt861Commit struct {
	SHA     string
	Subject string
}

// cdt861Git is the git seam of the post-release watch: the two master logs the
// readings take (the remote-tracking ref the release resolves on, the local
// branch the shipped reading takes), the remote-tracking tag refs, the release
// commit's full changed-path list, and the build checkout's HEAD, its working
// state, its ancestry, and the fast-forward the deploy asks for. Every argv is
// answered offline (SPEC-063 Scope notes: the full path list, never `--stat`).
type cdt861Git struct {
	origin []cdt861Commit
	local  []cdt861Commit
	tags   map[string]string
	paths  []string
	// pathsErr is the diff refusal the classification and hygiene legs read as
	// an unreadable release diff.
	pathsErr error
	head     string
	// status is `git status --porcelain`'s answer: empty is a clean checkout.
	status string
	// statusErr is the refusal of that read.
	statusErr error
	// notAncestor is the reading of `merge-base --is-ancestor` — true is the
	// diverged checkout AC7 refuses to build from.
	notAncestor bool
	// ancestorErr is the refusal of the ancestry read.
	ancestorErr error
	// mergeErr is the fast-forward's refusal, and ff names the sha the leg
	// asked to fast-forward to.
	mergeErr error
	ff       []string
}

func (g *cdt861Git) run(_ context.Context, _ string, args ...string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("cdt861 git seam: empty argv")
	}
	switch args[0] {
	case "log":
		rows := g.local
		if args[len(args)-1] == originMasterRefPath {
			rows = g.origin
		}
		var b strings.Builder
		for _, c := range rows {
			fmt.Fprintf(&b, "%s\t2026-12-20T12:00:00+00:00\t%s\n", c.SHA, c.Subject)
		}
		return b.String(), nil
	case "rev-parse":
		if len(args) > 1 && args[1] == "HEAD" {
			return g.head + "\n", nil
		}
		// The release-tag lookup: `rev-parse --verify --quiet
		// refs/tags/vX.Y.Z^{commit}` answers the peeled commit, and a tag that
		// does not stand answers git's exit 1 with no output.
		if len(args) > 3 && args[1] == "--verify" {
			ref := strings.TrimSuffix(args[len(args)-1], "^{commit}")
			if sha, ok := g.tags[ref]; ok {
				return sha + "\n", nil
			}
			return "", exitOneCDT861{}
		}
	case "diff-tree":
		if g.pathsErr != nil {
			return "", g.pathsErr
		}
		return strings.Join(g.paths, "\n"), nil
	case "status":
		if g.statusErr != nil {
			return "", g.statusErr
		}
		return g.status, nil
	case "merge-base":
		if g.ancestorErr != nil {
			return "", g.ancestorErr
		}
		if g.notAncestor {
			// git answers the ancestry with its exit code: 1 is "no".
			return "", exitOneCDT861{}
		}
		return "", nil
	case "merge":
		if g.mergeErr != nil {
			return "", g.mergeErr
		}
		g.ff = append(g.ff, args[len(args)-1])
		return "Updating " + g.head + ".." + args[len(args)-1], nil
	}
	return "", fmt.Errorf("cdt861 git seam: unhandled argv %q", strings.Join(args, " "))
}

// exitOneCDT861 is a git exit-1 refusal — the answer `merge-base --is-ancestor`
// gives for "not an ancestor" and no other.
type exitOneCDT861 struct{}

func (exitOneCDT861) Error() string { return "exit status 1" }

func (exitOneCDT861) ExitCode() int { return 1 }

// cdt861CI is the CIWatch seam: canned run rows, canned job rows, canned failed
// logs, and the rerun verbs it recorded.
type cdt861CI struct {
	mu       sync.Mutex
	runs     []CiRun
	runsErr  error
	jobs     map[string][]CiJob
	jobsErr  error
	logs     map[string]string
	reruns   []string
	rerunErr error
}

func (f *cdt861CI) Runs(context.Context, string) ([]CiRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs, f.runsErr
}

func (f *cdt861CI) Jobs(_ context.Context, runID string) ([]CiJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.jobsErr != nil {
		return nil, f.jobsErr
	}
	return f.jobs[runID], nil
}

func (f *cdt861CI) FailedLog(_ context.Context, jobID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logs[jobID], nil
}

func (f *cdt861CI) Rerun(_ context.Context, runID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reruns = append(f.reruns, runID)
	return f.rerunErr
}

func (f *cdt861CI) rerunCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reruns...)
}

// cdt861Plugin is the PluginUpdate seam: the two CLI verbs and the installed
// record. updateErrs is consumed one entry per update call; an exhausted list
// answers success.
type cdt861Plugin struct {
	mu             sync.Mutex
	marketplaceErr error
	marketplace    int
	updateErrs     []error
	updates        int
	installed      string
	installedErr   error
}

func (f *cdt861Plugin) MarketplaceUpdate(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marketplace++
	return f.marketplaceErr
}

func (f *cdt861Plugin) UpdatePlugin(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates++
	if len(f.updateErrs) == 0 {
		return nil
	}
	err := f.updateErrs[0]
	f.updateErrs = f.updateErrs[1:]
	return err
}

func (f *cdt861Plugin) InstalledVersion(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.installedErr != nil {
		return "", f.installedErr
	}
	return f.installed, nil
}

func (f *cdt861Plugin) calls() (marketplace, updates int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.marketplace, f.updates
}

// cdt861Deploy is the SelfDeploy seam: the detached setup child, the served
// identity the restarted service answers, and the child's exit stamp.
type cdt861Deploy struct {
	mu       sync.Mutex
	spawns   int
	spawnErr error
	// rel is the release the last spawn was asked to deploy, rec its record.
	rel []DeployRelease
	rec DeployChildRecord
	// spawned gates the served identity: the release is installed only from the
	// spawn on, so a fixture that never spawns reads the pre-deploy service
	// (SPEC-063 ### CDT-908 AC5's external-deploy pair).
	spawned bool
	// preVer is the identity the service answers before the deploy child starts.
	preVer DeployVersion
	ver    DeployVersion
	verErr error
	// exit is the child's stamped exit code; exitErr is the refusal of a stamp
	// that reads as no integer (SPEC-063 ### CDT-908 AC2).
	exit    DeployExit
	exitErr error
}

func (f *cdt861Deploy) Spawn(_ context.Context, rel DeployRelease) (DeployChildRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spawns++
	f.rel = append(f.rel, rel)
	if f.spawnErr != nil {
		return DeployChildRecord{}, f.spawnErr
	}
	f.spawned = true
	rec := f.rec
	if rec.LogPath == "" {
		rec = DeployChildRecord{
			LogPath:  "/record/.claude/runs/chief/deploy/" + rel.Version + ".log",
			ExitPath: "/record/.claude/runs/chief/deploy/" + rel.Version + ".exit",
			Unit:     "dev-team-chief-deploy-" + rel.Version,
		}
	}
	return rec, nil
}

func (f *cdt861Deploy) Version(context.Context) (DeployVersion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.verErr != nil {
		return DeployVersion{}, f.verErr
	}
	// The release is installed only from the deploy child's spawn on: before it,
	// the service answers the build it is running (SPEC-063 ### CDT-908 AC5).
	if !f.spawned {
		return f.preVer, nil
	}
	return f.ver, nil
}

func (f *cdt861Deploy) Exit(context.Context, string) (DeployExit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.exit, f.exitErr
}

func (f *cdt861Deploy) spawnCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spawns
}

// cdt861Fix is one release on origin/master over one journal, with every leg's
// seam and one injected clock the chief, the run machine, and the test share.
type cdt861Fix struct {
	t      *testing.T
	eng    *journal.Engine
	c      *Chief
	git    *cdt861Git
	ci     *cdt861CI
	plugin *cdt861Plugin
	deploy *cdt861Deploy
	phone  *fakePhone
	// nodeAgent is the host adapter's node agent: the plain seam by default,
	// the journal-mirroring actionsAgent where a test needs the real
	// suspend/resume verbs.
	nodeAgent hostadapter.NodeAgent
	// setupBound is the fixture's post-restart identity window (the deploy
	// seam's `timeout 900`, shortened so a test moves the clock, not sleeps).
	setupBound time.Duration
	// startBound is the fixture's AC4 start budget (SPEC-063 ### CDT-908); zero
	// is the shipped 60 s.
	startBound time.Duration
	// deployMissing is the deploy child's tool-preflight reading, and logTail
	// the tail of its log (SPEC-063 ### CDT-908 AC1/AC2/AC4).
	deployMissing []string
	// namedMissing is the fallback-tool reading (SPEC-063 ### CDT-908 AC1): the
	// AC1 tools with a documented fallback that resolve in no directory.
	namedMissing []string
	logTail      string
	at           time.Time
	ctx          context.Context
}

// cdt861Release seeds the newest release: the tagged commit on origin/master, a
// clean changed-path list, the checkout at the release commit, one green CI run,
// the installed plugin at the release version, and a service that answers the
// release identity. A test overrides the leg it is pinning.
func cdt861Release(t *testing.T) *cdt861Fix {
	t.Helper()
	eng := newEngine(t)
	git := &cdt861Git{
		origin: []cdt861Commit{{SHA: cdt861SHA, Subject: cdt861Subject}},
		tags:   map[string]string{releaseTagRefPrefix + cdt861Version: cdt861SHA},
		paths:  []string{"control-plane/chief/board.go", "skills/release/SKILL.md"},
		head:   cdt861SHA,
	}
	f := &cdt861Fix{t: t, eng: eng, git: git, ctx: context.Background(), at: cdt861Base,
		setupBound: cdt861SetupBound,
		ci: &cdt861CI{runs: []CiRun{{
			DatabaseID: "5001", HeadSHA: cdt861SHA, Status: "completed",
			Conclusion: "success", URL: cdt861RunURL,
		}}},
		plugin: &cdt861Plugin{installed: "2.10.19"},
		deploy: &cdt861Deploy{
			// The service answers the previous build until the deploy child
			// installs the release (SPEC-063 ### CDT-908 AC5).
			preVer: DeployVersion{Commit: cdt861PrevSHA, PluginVersion: "2.10.18"},
			ver:    DeployVersion{Commit: cdt861SHA, PluginVersion: cdt861Version},
		},
		phone:     &fakePhone{},
		nodeAgent: &fakeAgent{}}
	f.c = f.newChief()
	return f
}

// newChief builds a chief over the fixture's seams; a rebooted chiefd is the
// same construction over the same journal.
func (f *cdt861Fix) newChief() *Chief {
	opts := []Option{
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(f.phone),
		WithCIWatch(f.ci), WithPluginUpdate(f.plugin), WithSelfDeploy(f.deploy),
		WithNow(f.clock()),
	}
	if f.setupBound > 0 {
		opts = append(opts, WithDeploySetupBound(f.setupBound))
	}
	if f.startBound > 0 {
		opts = append(opts, WithDeployStartBound(f.startBound))
	}
	c := NewWithAdapter(f.eng, &hostadapter.Adapter{Agent: f.nodeAgent}, opts...)
	c.gitRun = f.git.run
	// The deploy child's tool environment and its log tail are seams too: the
	// fixtures name the reading, they never read the host's PATH (SPEC-063
	// ### CDT-908 AC1/AC4 pins own the real lookups).
	c.deployTools = func() []string { return f.deployMissing }
	c.deployNamedTools = func() []string { return f.namedMissing }
	c.deployLogTail = func(string) (string, error) { return f.logTail, nil }
	c.StartWait = 5 * time.Second
	return c
}

func (f *cdt861Fix) clock() func() time.Time { return func() time.Time { return f.at } }

// move advances the shared clock.
func (f *cdt861Fix) move(d time.Duration) { f.at = f.at.Add(d) }

// reboot is a restarted chiefd: a new chief over the same journal and seams.
func (f *cdt861Fix) reboot() { f.c = f.newChief() }

// scan runs one post-release pass and fails the test on its error.
func (f *cdt861Fix) scan() ReleaseReport {
	f.t.Helper()
	rep, err := f.c.ScanReleaseWatch(f.ctx)
	if err != nil {
		f.t.Fatalf("post-release pass: %v", err)
	}
	return rep
}

// episodeState replays the episode run.
func (f *cdt861Fix) episodeState(runID string) *journal.State {
	f.t.Helper()
	st, err := f.eng.RunState(f.ctx, runID)
	if err != nil {
		f.t.Fatalf("replay %s: %v", runID, err)
	}
	return st
}

// episode is the served reading of the fixture's release episode.
func (f *cdt861Fix) episode() *ReleaseEpisode {
	return releaseEpisodeOf(f.episodeState(cdt861Episode))
}

// stepsOf reads one episode's journaled post-release steps.
func (f *cdt861Fix) stepsOf(runID string) []ReleaseStep {
	return releaseStepsOf(f.episodeState(runID))
}

// stepCount counts the episode's rows of one step with one outcome — the proof
// a step landed exactly once across ticks and restarts.
func (f *cdt861Fix) stepCount(runID, step, outcome string) int {
	f.t.Helper()
	n := 0
	for _, ev := range eventsOf(f.t, f.eng, runID) {
		if ev.Kind != journal.KindRepair {
			continue
		}
		var p journal.RepairPayload
		if jsonUnmarshal(ev.Payload, &p) != nil ||
			p.Target != ReleaseTargetPrefix+step {
			continue
		}
		var obs releaseObservation
		if jsonUnmarshal([]byte(p.Observation), &obs) != nil {
			continue
		}
		if outcome == "" || obs.Outcome == outcome {
			n++
		}
	}
	return n
}

// stepKeyCount counts the episode's rows of one step with one sub-identity — the
// proof one named attempt landed exactly once.
func (f *cdt861Fix) stepKeyCount(runID, step, keyDetail string) int {
	f.t.Helper()
	n := 0
	for _, s := range f.stepsOf(runID) {
		if s.Step == step && s.KeyDetail == keyDetail {
			n++
		}
	}
	return n
}

// stepDetail answers the detail of the episode's newest row of one step with one
// outcome, and whether the episode carries one.
func (f *cdt861Fix) stepDetail(runID, step, outcome string) (string, bool) {
	f.t.Helper()
	detail, found := "", false
	for _, s := range f.stepsOf(runID) {
		if s.Step == step && (outcome == "" || s.Outcome == outcome) {
			detail, found = s.Detail, true
		}
	}
	return detail, found
}

// row is the episode's journal row of one step: the idempotency key and the kind
// the spec pins (AC1, AC8).
func (f *cdt861Fix) row(runID, step string) (journal.Event, bool) {
	f.t.Helper()
	var found journal.Event
	ok := false
	for _, ev := range eventsOf(f.t, f.eng, runID) {
		var p journal.RepairPayload
		if ev.Kind != journal.KindRepair || jsonUnmarshal(ev.Payload, &p) != nil ||
			p.Target != ReleaseTargetPrefix+step {
			continue
		}
		found, ok = ev, true
	}
	return found, ok
}

// rowOfRun answers one run's newest row of one kind.
func (f *cdt861Fix) rowOfRun(runID string, kind journal.Kind) journal.Event {
	f.t.Helper()
	last := journal.Event{}
	for _, ev := range eventsOf(f.t, f.eng, runID) {
		if ev.Kind == kind {
			last = ev
		}
	}
	return last
}

// seedRun seeds one running run on its own ticket, with the host its start
// record names and the session row a resume loads — the shape the deploy leg
// suspends and resumes.
func (f *cdt861Fix) seedRun(runID, ticket string) {
	f.t.Helper()
	m := run.New(f.eng, runID)
	m.Now = f.clock()
	token, err := m.Claim(f.ctx, takeoverOwner, ticket, "orchestrate", takeoverModel)
	if err != nil {
		f.t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.StartWithCaps(f.ctx, takeoverOwner, token, takeoverModel, 0, 0); err != nil {
		f.t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(f.t, f.eng, runID, "grok")
	seedSessionRow(f.t, f.eng, runID, "sess-"+runID, true)
}

// progress journals one run_progress row on the shared clock — the move AC7's
// liveness reading reads.
func (f *cdt861Fix) progress(runID string) {
	f.t.Helper()
	st := f.episodeState(runID)
	m := run.New(f.eng, runID)
	m.Now = f.clock()
	if err := m.Progress(f.ctx, st.Owner, st.Token, journal.FormatTS(f.at)); err != nil {
		f.t.Fatalf("progress %s: %v", runID, err)
	}
}

// runRow answers one run's served board row.
func (f *cdt861Fix) runRow(runID string) (RunStatus, bool) {
	f.t.Helper()
	runs, err := f.c.Runs(f.ctx)
	if err != nil {
		f.t.Fatalf("board: %v", err)
	}
	for _, rs := range runs {
		if rs.RunID == runID {
			return rs, true
		}
	}
	return RunStatus{}, false
}

// AC1: the watch resolves the newest release tag on origin/master and opens
// exactly one episode keyed by the release commit SHA. A second tick, and a
// restarted chiefd, journal nothing new and repeat no external action.
func TestThePostReleaseWatchOpensOneEpisodePerReleaseSHA(t *testing.T) {
	f := cdt861Release(t)
	rep := f.scan()
	if rep.RunID != cdt861Episode {
		t.Errorf("episode run id = %q, want %q", rep.RunID, cdt861Episode)
	}
	ep := f.episode()
	if ep == nil {
		t.Fatal("the pass opened no episode")
	}
	if ep.Version != cdt861Version || ep.SHA != cdt861SHA {
		t.Errorf("episode = %s at %s, want %s at %s", ep.Version, ep.SHA,
			cdt861Version, cdt861SHA)
	}
	want := []string{"CDT-861", "CDT-893"}
	if strings.Join(ep.Tickets, ",") != strings.Join(want, ",") {
		t.Errorf("episode tickets = %v, want %v", ep.Tickets, want)
	}
	if n := f.stepCount(cdt861Episode, stepEpisode, ""); n != 1 {
		t.Errorf("episode rows = %d, want exactly one", n)
	}
	// AC1/AC8: the row is the closed `repair` kind, keyed by the release SHA
	// and the step.
	ev, ok := f.row(cdt861Episode, stepEpisode)
	if !ok {
		t.Fatal("the episode carried no episode row")
	}
	if want := releaseKey(cdt861SHA, stepEpisode, ""); ev.IdempotencyKey != want {
		t.Errorf("idempotency key = %q, want %q", ev.IdempotencyKey, want)
	}
	if ev.Kind != journal.KindRepair {
		t.Errorf("episode row kind = %q, want the closed repair kind", ev.Kind)
	}

	// A second tick on the same release moves nothing that is already recorded.
	first := f.stepCount(cdt861Episode, stepCI, "green")
	f.scan()
	f.move(time.Minute)
	f.scan()
	if n := f.stepCount(cdt861Episode, stepEpisode, ""); n != 1 {
		t.Errorf("episode rows after three ticks = %d, want one (AC1)", n)
	}
	if n := f.stepCount(cdt861Episode, stepCI, "green"); n != first {
		t.Errorf("ci/green rows after three ticks = %d, want %d (AC1)", n, first)
	}
	if _, updates := f.plugin.calls(); updates != 1 {
		t.Errorf("plugin update calls = %d, want one across three ticks (AC1)", updates)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want one across three ticks (AC7)", n)
	}

	// A restarted chiefd folds the episode from the journal and re-runs no step.
	f.reboot()
	f.scan()
	if n := f.stepCount(cdt861Episode, stepEpisode, ""); n != 1 {
		t.Errorf("episode rows after a reboot = %d, want one (AC1)", n)
	}
	if n := f.stepCount(cdt861Episode, stepPlugin, "verified"); n != 1 {
		t.Errorf("plugin/verified rows after a reboot = %d, want one (AC1)", n)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns after a reboot = %d, want one (AC1, AC7)", n)
	}
}

// AC1: a release tag that does not stand on origin/master is no release, and the
// pass runs nothing on it. Every fail-closed arm is the same answer.
func TestThePostReleaseWatchRunsNothingWithNoReleaseTag(t *testing.T) {
	cases := []struct {
		name string
		git  func(g *cdt861Git)
	}{
		{"no tag stands", func(g *cdt861Git) { g.tags = nil }},
		{"the tag stands on another commit",
			func(g *cdt861Git) {
				g.tags[releaseTagRefPrefix+cdt861Version] = strings.Repeat("9", 40)
			}},
		{"the master log carries no version",
			func(g *cdt861Git) {
				g.origin = []cdt861Commit{{SHA: cdt861SHA,
					Subject: "fix: Chief watches the release (CDT-861)."}}
			}},
		{"origin/master is unreadable", func(g *cdt861Git) { g.origin = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cdt861Release(t)
			tc.git(f.git)
			rep := f.scan()
			if rep.RunID != "" || rep.Reason == "" {
				t.Errorf("report = %+v, want no episode and the reason", rep)
			}
			if n := countRows(t, f.eng, cdt861Episode, journal.KindRepair, ""); n != 0 {
				t.Errorf("episode rows = %d, want none", n)
			}
			if n := len(f.ci.rerunCalls()); n != 0 {
				t.Errorf("rerun calls = %d, want none", n)
			}
			if _, updates := f.plugin.calls(); updates != 0 {
				t.Errorf("plugin update calls = %d, want none", updates)
			}
			if n := f.deploy.spawnCalls(); n != 0 {
				t.Errorf("setup.sh spawns = %d, want none", n)
			}
		})
	}
}

// AC1: a newer release supersedes an older episode, and the superseded episode
// asks nothing of the operator.
func TestANewerReleaseSupersedesTheOlderEpisode(t *testing.T) {
	f := cdt861Release(t)
	f.git.paths = []string{"control-plane/chief/journal.db"} // AC5 opens the question
	f.scan()
	old, ok := f.stepDetail(cdt861Episode, stepQuestion, "")
	if !ok || !strings.Contains(old, "journal.db") {
		t.Fatalf("the episode carried no hygiene question, got %q", old)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator", rs)
	}

	// The next release lands: a newer tag on a newer commit.
	const nextSHA = "beef0000000000000000000000000000000000ff"
	f.git.origin = []cdt861Commit{
		{SHA: nextSHA, Subject: "fix: v2.11.0 — Chief ships the next arc (CDT-900)."},
		{SHA: cdt861SHA, Subject: cdt861Subject},
	}
	f.git.tags[releaseTagRefPrefix+"v2.11.0"] = nextSHA
	f.move(time.Minute)
	f.scan()

	if n := f.stepCount(cdt861Episode, stepSupersede, ""); n != 1 {
		t.Errorf("supersede rows on the old episode = %d, want one (AC1)", n)
	}
	ep := f.episode()
	if !ep.Superseded || ep.Question != "" {
		t.Errorf("the old episode = %+v, want superseded with no open question (AC8)", ep)
	}
	rs, ok = f.runRow(cdt861Episode)
	if !ok || rs.NeedsOperator {
		t.Errorf("the superseded episode row = %+v, want needs_operator cleared", rs)
	}
	// The new release is the one the pass walks.
	if _, ok := f.stepDetail("postrelease:v2.11.0", stepEpisode, ""); !ok {
		t.Error("the newer release opened no episode")
	}
}

// AC1: the ladder's order. The arc's pre-release ranks below the bare release it
// precedes (SPEC-010), its numeric identifiers compare numerically — so
// `-pre.2` is older than `-pre.10` — a numeric identifier ranks below an
// alphanumeric one, build metadata is no part of the order, and an unparseable
// version orders against nothing.
func TestTheReleaseVersionOrderingRanksTheArcsPreReleases(t *testing.T) {
	cases := []struct {
		a, b  string
		older bool
	}{
		{"v2.0.0-pre.1", "v2.0.0", true},
		{"v2.0.0", "v2.0.0-pre.1", false},
		{"v2.0.0-pre.2", "v2.0.0-pre.10", true},
		{"v2.0.0-pre.10", "v2.0.0-pre.2", false},
		{"v2.0.0-pre.1", "v2.0.0-pre.1", false},
		{"v2.0.0-pre.1", "v2.0.0-rc.1", true},
		{"v2.0.0-rc.1", "v2.0.0-pre.1", false},
		{"v2.0.0-pre.10", "v2.0.1-pre.1", true},
		{"v2.10.18", "v2.10.19", true},
		{"v2.10.19", "v2.10.18", false},
		{"2.10.18", "v2.10.19", true},
		{"v2.0.0+build.5", "v2.0.0", false},
		{"v2.0.0", "v2.0.0+build.5", false},
		{"v2.0.0-pre.1", "the latest", false},
		{"the latest", "v2.0.0-pre.1", false},
	}
	for _, tc := range cases {
		if got := releaseVersionOlder(tc.a, tc.b); got != tc.older {
			t.Errorf("releaseVersionOlder(%q, %q) = %v, want %v (AC1)",
				tc.a, tc.b, got, tc.older)
		}
	}
}

// AC1: a newer arc pre-release supersedes the older episode, the numeric suffix
// ranks numerically, and the bare release supersedes every pre-release of the
// same core — the release the pass walks is the ladder's newest, never the last
// tag the log happens to print.
func TestANewerArcPreReleaseSupersedesTheOlderEpisode(t *testing.T) {
	const (
		pre1SHA  = "a100000000000000000000000000000000000001"
		pre10SHA = "a100000000000000000000000000000000000010"
		bareSHA  = "b000000000000000000000000000000000000000"
	)
	f := cdt861Release(t)
	f.git.paths = []string{"control-plane/chief/journal.db"} // AC5 opens the question
	f.git.origin = []cdt861Commit{{SHA: pre1SHA,
		Subject: "fix: v2.10.19-pre.1 — the arc's first cut (CDT-861)."}}
	f.git.tags = map[string]string{releaseTagRefPrefix + "v2.10.19-pre.1": pre1SHA}

	f.scan()
	const pre1 = "postrelease:v2.10.19-pre.1"
	if _, ok := f.stepDetail(pre1, stepQuestion, ""); !ok {
		t.Fatal("the arc pre-release opened no episode with a question")
	}

	// The arc's next cut: -pre.10, numerically newer than -pre.1.
	f.git.origin = []cdt861Commit{{SHA: pre10SHA,
		Subject: "fix: v2.10.19-pre.10 — the arc's tenth cut (CDT-861)."}}
	f.git.tags[releaseTagRefPrefix+"v2.10.19-pre.10"] = pre10SHA
	f.move(time.Minute)
	f.scan()
	if n := f.stepCount(pre1, stepSupersede, ""); n != 1 {
		t.Errorf("supersede rows on -pre.1 = %d, want one (AC1)", n)
	}
	ep := releaseEpisodeOf(f.episodeState(pre1))
	if !ep.Superseded || ep.Question != "" {
		t.Errorf("the -pre.1 episode = %+v, want superseded with no open question (AC8)",
			ep)
	}
	if _, ok := f.stepDetail("postrelease:v2.10.19-pre.10", stepEpisode, ""); !ok {
		t.Error("the newer arc pre-release opened no episode (AC1)")
	}

	// The bare release lands: it ranks above every pre-release of its core, so
	// the -pre.10 episode is the one that closes.
	f.git.origin = []cdt861Commit{{SHA: bareSHA,
		Subject: "fix: v2.10.19 — the arc's final cut (CDT-861)."}}
	f.git.tags[releaseTagRefPrefix+"v2.10.19"] = bareSHA
	f.move(time.Minute)
	f.scan()
	if n := f.stepCount("postrelease:v2.10.19-pre.10", stepSupersede, ""); n != 1 {
		t.Errorf("supersede rows on -pre.10 = %d, want one (AC1)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepEpisode, ""); !ok {
		t.Error("the bare release opened no episode (AC1)")
	}
	// The first episode stays closed: later releases add no second supersede
	// row, including the bare release that superseded the intermediate episode.
	if n := f.stepCount(pre1, stepSupersede, "superseded"); n != 1 {
		t.Errorf("supersede rows on -pre.1 = %d, want one (AC1)", n)
	}
	if n := f.stepKeyCount(pre1, stepSupersede, "v2.10.19"); n != 0 {
		t.Errorf("later supersede rows naming v2.10.19 on -pre.1 = %d, want zero (AC1)", n)
	}
	if ep := releaseEpisodeOf(f.episodeState(pre1)); !ep.Superseded || ep.Question != "" {
		t.Errorf("the -pre.1 episode = %+v, want it closed after the bare release (AC1)",
			ep)
	}
}

// AC8: the episode row serves the release version, the ticket names, every step,
// the open question, and needs_operator while it stands; the question pages once
// through the phone channel and clears when the condition clears.
func TestTheEpisodeRowServesTheReleaseStepsAndOnePage(t *testing.T) {
	f := cdt861Release(t)
	f.git.paths = []string{"control-plane/chief/board.go", "shots/Home.PNG",
		".claude/Runs/chief/journal.db"}
	f.scan()

	rs, ok := f.runRow(cdt861Episode)
	if !ok {
		t.Fatal("the board carries no episode row")
	}
	if rs.Release == nil || rs.Release.Version != cdt861Version {
		t.Fatalf("episode row serves no release: %+v", rs)
	}
	if strings.Join(rs.Release.Tickets, ",") != "CDT-861,CDT-893" {
		t.Errorf("served tickets = %v, want the release's two tickets", rs.Release.Tickets)
	}
	var names []string
	for _, s := range rs.Release.Steps {
		names = append(names, s.Step)
	}
	for _, want := range []string{stepEpisode, stepCI, stepHygiene, stepQuestion} {
		if !strings.Contains(strings.Join(names, ","), want) {
			t.Errorf("served steps = %v, want %s among them (AC8)", names, want)
		}
	}
	if !rs.NeedsOperator {
		t.Error("the episode row served needs_operator=false with a question open (AC8)")
	}
	if !strings.Contains(rs.OperatorQuestion, "shots/Home.PNG") ||
		!strings.Contains(rs.OperatorQuestion, ".claude/Runs/chief/journal.db") {
		t.Errorf("served question = %q, want it to name every residue path (AC5)",
			rs.OperatorQuestion)
	}

	// The page: exactly one, through the phone seam, keyed by the episode run
	// id and the question row's seq.
	pages := f.phone.recorded()
	if len(pages) != 1 {
		t.Fatalf("pages = %v, want exactly one (AC8)", pages)
	}
	if !strings.Contains(pages[0], "release "+cdt861Version) ||
		!strings.Contains(pages[0], "shots/Home.PNG") {
		t.Errorf("page = %q, want the release and the offending paths", pages[0])
	}
	q, _ := f.stepDetail(cdt861Episode, stepQuestion, "")
	seq, _ := releaseNewestStep(f.stepsOf(cdt861Episode), stepQuestion)
	notified := readNotifyLog(t)
	if len(notified) != 2 {
		t.Fatalf("notified.jsonl records = %d, want the intent and the outcome", len(notified))
	}
	for _, rec := range notified {
		if rec.RunID != cdt861Episode || rec.HaltSeq != seq.Seq {
			t.Errorf("notify record = %+v, want the episode run id and seq %d",
				rec, seq.Seq)
		}
	}

	// Every later tick keeps one page and one ask.
	for i := 0; i < 3; i++ {
		f.move(time.Minute)
		f.scan()
	}
	if len(f.phone.recorded()) != 1 {
		t.Errorf("pages after five ticks = %d, want one (AC8)", len(f.phone.recorded()))
	}
	if n := f.stepCount(cdt861Episode, stepQuestion, ""); n != 1 {
		t.Errorf("question rows = %d, want one standing question (AC8)", n)
	}

	// The condition clears: the release is re-cut clean and the hygiene leg
	// answers clean on the same episode.
	f.git.paths = []string{"control-plane/chief/board.go"}
	f.move(time.Minute)
	f.scan()
	rs, _ = f.runRow(cdt861Episode)
	if rs.OperatorQuestion != "" {
		t.Errorf("served question = %q, want the question cleared", rs.OperatorQuestion)
	}
	if rs.NeedsOperator {
		t.Error("the episode row still serves needs_operator after the clear (AC8)")
	}
	// The cleared episode keeps one page for its one question.
	if len(f.phone.recorded()) != 1 {
		t.Errorf("pages after the clear = %d, want one (AC8)", len(f.phone.recorded()))
	}
	if q == "" {
		t.Error("the question row carried no text")
	}
}

// AC1: the pass is bounded — it runs on its own cadence, far less often than the
// 5 s watch tick, and the cadence is a cost bound only.
func TestThePostReleaseWatchRunsOnItsOwnCadence(t *testing.T) {
	eng := newEngine(t)
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: &fakeAgent{}},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}),
		WithReleaseInterval(30*time.Second), WithNow(func() time.Time { return cdt861Base }))
	if !c.releaseWatchDue(cdt861Base) {
		t.Fatal("the first tick is not due")
	}
	if c.releaseWatchDue(cdt861Base.Add(29 * time.Second)) {
		t.Error("a tick inside the interval is due, want the cadence to hold it")
	}
	if !c.releaseWatchDue(cdt861Base.Add(31 * time.Second)) {
		t.Error("a tick past the interval is not due")
	}
	if DefaultReleaseWatchInterval != 30*time.Second {
		t.Errorf("the default cadence = %s, want 30s", DefaultReleaseWatchInterval)
	}
}

// AC8, AC10: the closed set. The post-release steps ride the existing `repair`
// kind, the schema's version and kind set are untouched, and chiefd keeps no
// Linear client.
func TestThePostReleaseStepsRideTheClosedKindSetAndNoLinearClient(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile(filepath.Join(root, "journal", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(schema)
	if !strings.Contains(text, "('schema_version', '3')") {
		t.Error("schema.sql no longer stamps schema_version 3 (AC8)")
	}
	for _, kind := range []string{"run_claimed", "lease_acquired", "run_started",
		"stint_started", "heartbeat", "run_progress", "side_effect", "run_halted",
		"run_resumed", "run_suspended", "repair", "run_completed", "run_failed"} {
		if !strings.Contains(text, "'"+kind+"'") {
			t.Errorf("schema.sql lost the closed kind %q (AC8)", kind)
		}
	}
	// No post-release step became an event kind.
	for _, step := range ReleaseSteps {
		if strings.Contains(text, "'"+step+"'") {
			t.Errorf("schema.sql carries the post-release step %q as a kind (AC8)", step)
		}
	}

	// No Linear client: the module's shipped Go sources name no Linear host,
	// key, endpoint, or import. The local backlog store's `linear_id`
	// frontmatter read is the record's field, not a client (chief.go).
	needles := []string{"linear.app", "api.linear", "linear_api_key",
		"linear/linear"}
	var hits []string
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for i, line := range strings.Split(string(raw), "\n") {
			l := strings.ToLower(line)
			for _, n := range needles {
				if strings.Contains(l, strings.ToLower(n)) {
					hits = append(hits, fmt.Sprintf("%s:%d: %s",
						filepath.Base(path), i+1, strings.TrimSpace(line)))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Errorf("the module names a Linear client in shipped code:\n%s",
			strings.Join(hits, "\n"))
	}
}

// readNotifyLog reads the phone channel's record the fixture wrote.
func readNotifyLog(t *testing.T) []notifyRecord {
	t.Helper()
	path := filepath.Join(os.Getenv("DEVTEAM_MROOT"), notifyRelPath)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	var out []notifyRecord
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec notifyRecord
		if jsonUnmarshal([]byte(line), &rec) != nil {
			t.Fatalf("notify record %q is unreadable", line)
		}
		out = append(out, rec)
	}
	return out
}
