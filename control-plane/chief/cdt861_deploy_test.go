package chief

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-861 AC7 — the chiefd self-deploy
// ---------------------------------------------------------------------------

// cdt861DeployFixture is the release fixture with the journal-mirroring node
// agent, so the deploy leg's suspend and resume verbs are the shipped ones, and
// one running run the deploy must park and move.
func cdt861DeployFixture(t *testing.T, runIDs ...string) *cdt861Fix {
	t.Helper()
	f := cdt861Release(t)
	f.nodeAgent = &actionsAgent{}
	f.c = f.newChief()
	for i, id := range runIDs {
		f.seedRun(id, []string{"CDT-870", "CDT-871", "CDT-872"}[i])
	}
	return f
}

// stateOf answers one run's served state name.
func (f *cdt861Fix) stateOf(runID string) string {
	f.t.Helper()
	st := f.episodeState(runID)
	return st.Name()
}

// AC7: the deploy suspends every active run, journals the intent before it spawns
// setup.sh detached, reads /v1/version on the release identity, resumes every run
// it parked, and proves each resumed run's last_output_ts moves — one deploy
// attempt per episode.
func TestThePostReleaseDeploySuspendsEveryRunSpawnsSetupAndResumesThem(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870", "CDT-871")

	// The pre-restart half: the intent, the suspends, the detached spawn.
	f.scan()
	detail, ok := f.stepDetail(cdt861Episode, stepDeploy, "intent")
	if !ok || !strings.Contains(detail, "timeout 900") {
		t.Fatalf("deploy intent step = %q, want it to name the detached 900 s bound (AC7)",
			detail)
	}
	if !strings.Contains(detail, "2 runs suspended") {
		t.Errorf("deploy intent step = %q, want it to name the suspended set", detail)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "spawned"); !ok {
		t.Error("the deploy journaled no spawned step (AC7)")
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Fatalf("setup.sh spawns = %d, want exactly one", n)
	}
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "suspended" {
			t.Errorf("run %s = %s after the deploy intent, want suspended (AC7)", id, got)
		}
		if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "suspended"); !ok {
			t.Fatal("the deploy journaled no suspend row (AC7)")
		}
	}
	// The intent row precedes the spawn: the journal carries it when the child
	// starts, so a chiefd that dies mid-deploy reads the attempt.

	// The restart: a new chiefd folds the post-deploy half from the journal.
	f.reboot()
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
		t.Error("the restarted chiefd journaled no version check (AC7)")
	}
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "running" {
			t.Errorf("run %s = %s after the deploy, want resumed (AC7)", id, got)
		}
	}
	if n := f.stepCount(cdt861Episode, stepResume, "resumed"); n != 2 {
		t.Errorf("resume rows = %d, want one per suspended run (AC7)", n)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns after the restart = %d, want one attempt per episode (AC7)",
			n)
	}

	// The liveness proof: each resumed run moves its last_output_ts.
	f.move(30 * time.Second)
	for _, id := range []string{"CDT-870", "CDT-871"} {
		f.progress(id)
	}
	f.scan()
	if n := f.stepCount(cdt861Episode, stepLiveness, "moved"); n != 2 {
		t.Errorf("liveness rows = %d, want one per resumed run (AC7)", n)
	}
	// AC8: the record's word that the episode ran every leg to the end.
	if _, ok := f.stepDetail(cdt861Episode, stepClear, "complete"); !ok {
		t.Error("the finished episode journaled no clear row (AC8)")
	}
	if _, ok := f.stepDetail(cdt861Episode, stepQuestion, ""); ok {
		t.Error("a clean deploy opened a question (AC7)")
	}
	rs, _ := f.runRow(cdt861Episode)
	if rs.NeedsOperator {
		t.Error("the finished deploy episode still serves needs_operator (AC8)")
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want one across every tick (AC7)", n)
	}
}

// AC7 (operator answer 2): a run in its own release step is never suspended — the
// deploy waits for its push. `/release` writes the fold on local master and
// pushes last, so the gate reads the remote-tracking ref: a fold that stands on
// local master and nowhere on origin/master is a run mid-push.
func TestThePostReleaseDeployWaitsForARunInItsOwnReleaseStep(t *testing.T) {
	f := cdt861Release(t)
	f.nodeAgent = &actionsAgent{}
	f.c = f.newChief()
	// The newest release on origin/master is the previous cut; the run of the
	// ticket the next cut ships is on its ship rung, its fold commit written on
	// local master and not pushed.
	f.git.origin = []cdt861Commit{{SHA: cdt861PrevSHA,
		Subject: "fix: " + cdt861PrevVersion + " — the previous cut (CDT-893)."}}
	f.git.tags = map[string]string{releaseTagRefPrefix + cdt861PrevVersion: cdt861PrevSHA}
	f.git.local = []cdt861Commit{{SHA: cdt861SHA, Subject: foldSubject("CDT-861")}}
	// The previous cut's own legs concluded: the walk reaches the deploy leg.
	f.git.head = cdt861PrevSHA
	f.ci.runs = []CiRun{{DatabaseID: "5000", HeadSHA: cdt861PrevSHA, Status: "completed",
		Conclusion: "success", URL: cdt861RunURL}}
	f.plugin.installed = "2.10.18"
	plantShipCard(t, "CDT-861", "ship-choice", "proceed")
	f.seedRun("CDT-861", "CDT-861")
	ep := "postrelease:" + cdt861PrevVersion

	f.scan()
	detail, ok := f.stepDetail(ep, stepWaitingRelease, "")
	if !ok || !strings.Contains(detail, "CDT-861") {
		t.Fatalf("waiting step = %q, want it to name the run in its release step (AC7)",
			detail)
	}
	if got := f.stateOf("CDT-861"); got != "running" {
		t.Errorf("the release-step run = %s, want it left running (AC7)", got)
	}
	if n := f.stepCount(ep, stepDeploy, "suspended"); n != 0 {
		t.Errorf("suspend rows = %d, want none while the release step runs (AC7)", n)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy to wait for the push (AC7)", n)
	}

	// The push lands: the fold commit and its tag stand on origin/master, so the
	// run is out of its release step and the deploy proceeds.
	f.git.origin = []cdt861Commit{{SHA: cdt861SHA, Subject: cdt861Subject}}
	f.git.tags[releaseTagRefPrefix+cdt861Version] = cdt861SHA
	f.git.head = cdt861SHA
	f.ci.runs = []CiRun{{DatabaseID: "5001", HeadSHA: cdt861SHA, Status: "completed",
		Conclusion: "success", URL: cdt861RunURL}}
	f.plugin.installed = "2.10.19"
	f.move(stepTickCDT861)
	f.scan()
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy after the push (AC7)", n)
	}
	if got := f.stateOf("CDT-861"); got != "suspended" {
		t.Errorf("the released run = %s, want it suspended for the deploy (AC7)", got)
	}
}

// AC7: a /v1/version that answers another commit or plugin version blocks the
// deploy with a question — after every suspended run is resumed. The mismatch is
// AC7's reading once the setup child's own bound has closed: inside it, the old
// identity is the not-yet answer.
func TestThePostReleaseDeployBlocksOnAVersionMismatchAndResumesFirst(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870", "CDT-871")
	f.scan()
	f.deploy.mu.Lock()
	f.deploy.ver = DeployVersion{Commit: strings.Repeat("9", 40), PluginVersion: "2.10.18"}
	f.deploy.mu.Unlock()

	f.reboot()
	f.move(2 * cdt861SetupBound)
	f.scan()

	// Every parked run moved first.
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "running" {
			t.Errorf("run %s = %s, want resumed before the question (AC7)", id, got)
		}
	}
	if n := f.stepCount(cdt861Episode, stepResume, "resumed"); n != 2 {
		t.Errorf("resume rows = %d, want both runs resumed before the question (AC7)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "blocked"); !ok {
		t.Error("the version mismatch journaled no blocked deploy (AC7)")
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator (AC7)", rs)
	}
	for _, want := range []string{"2.10.18", shortSHA(cdt861SHA), cdt861Version} {
		if !strings.Contains(rs.OperatorQuestion, want) {
			t.Errorf("question = %q, want it to name %s (AC7)", rs.OperatorQuestion, want)
		}
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one (AC8)", pages)
	}
	// One attempt: a later tick re-asks nothing and spawns nothing.
	f.move(stepTickCDT861)
	f.scan()
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want one attempt per episode (AC7)", n)
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one (AC8)", pages)
	}
}

// AC8: the deploy block clears when its condition clears. The standing question
// asked what `/v1/version` answers, so the leg re-reads it under the question —
// the served identity that answers the release journals `version_check/ok`, the
// clearing row the record reads — and setup.sh is never spawned a second time.
func TestThePostReleaseDeployBlockClearsWhenTheVersionAnswers(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.scan()
	f.deploy.mu.Lock()
	f.deploy.ver = DeployVersion{Commit: strings.Repeat("9", 40), PluginVersion: "2.10.18"}
	f.deploy.mu.Unlock()

	f.reboot()
	f.move(2 * cdt861SetupBound)
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "blocked"); !ok {
		t.Fatal("the mismatch journaled no blocked deploy (AC7)")
	}
	rs, _ := f.runRow(cdt861Episode)
	if !rs.NeedsOperator {
		t.Fatal("the deploy block served no needs_operator row (AC7)")
	}

	// The operator rebuilds and installs the release: the service now answers it.
	f.deploy.mu.Lock()
	f.deploy.ver = DeployVersion{Commit: cdt861SHA, PluginVersion: "2.10.19"}
	f.deploy.mu.Unlock()
	f.move(stepTickCDT861)
	f.scan()

	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
		t.Fatal("the repaired service journaled no version check (AC8)")
	}
	if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); open {
		t.Error("the deploy question stood open after the version answered (AC8)")
	}
	rs, _ = f.runRow(cdt861Episode)
	if rs.NeedsOperator {
		t.Error("the cleared deploy question still serves needs_operator (AC8)")
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want the resumed reading (AC7)", got)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the one attempt across the clear (AC7)", n)
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one across the clear (AC8)", pages)
	}
}

// AC7: a failed setup.sh spawn blocks the deploy, and the runs the leg parked are
// resumed before the question — from the parked set the leg carries, not only the
// rows the record has (a suspend journaled this tick is in both).
func TestThePostReleaseDeployASksWhenSetupShRefuses(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.deploy.mu.Lock()
	f.deploy.spawnErr = errors.New("setup.sh: build failed")
	f.deploy.mu.Unlock()

	f.scan()
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want it resumed after the failed spawn (AC7)", got)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "blocked"); !ok {
		t.Error("the refused spawn journaled no blocked deploy (AC7)")
	}
	rs, _ := f.runRow(cdt861Episode)
	if !rs.NeedsOperator || !strings.Contains(rs.OperatorQuestion, "setup.sh") {
		t.Errorf("episode row = %+v, want a question naming the setup.sh failure (AC7)", rs)
	}
}

// AC7: a resumed run whose last_output_ts does not move inside the bound opens a
// needs-operator question, with every parked run resumed first.
func TestThePostReleaseDeployAsksWhenAResumedRunStopsMoving(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870", "CDT-871")
	f.c.deployLiveness = 3 * time.Minute
	f.scan()
	f.reboot()
	f.scan()
	if n := f.stepCount(cdt861Episode, stepResume, "resumed"); n != 2 {
		t.Fatalf("resume rows = %d, want two", n)
	}
	// Inside the bound: no verdict yet.
	if n := f.stepCount(cdt861Episode, stepLiveness, ""); n != 0 {
		t.Errorf("liveness rows inside the bound = %d, want none (AC7)", n)
	}

	// The bound passes with no output from either run.
	f.move(4 * time.Minute)
	f.scan()
	if n := f.stepCount(cdt861Episode, stepLiveness, "stalled"); n != 1 {
		t.Errorf("stalled rows = %d, want the first stalled run (AC7)", n)
	}
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "running" {
			t.Errorf("run %s = %s, want it resumed before the question (AC7)", id, got)
		}
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator (AC7)", rs)
	}
	if !strings.Contains(rs.OperatorQuestion, "last_output_ts") {
		t.Errorf("question = %q, want it to name the liveness reading (AC7)",
			rs.OperatorQuestion)
	}
	if !strings.Contains(rs.OperatorQuestion, "3m0s") {
		t.Errorf("question = %q, want it to name the 3-minute bound (AC7)",
			rs.OperatorQuestion)
	}
}

// AC7: the build checkout must reach the release commit. A checkout that
// diverged from the release is a question, and it ships nothing and suspends
// nothing.
func TestThePostReleaseDeployRequiresTheCheckoutAtTheReleaseCommit(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.git.head = strings.Repeat("7", 40)
	f.git.notAncestor = true

	f.scan()
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none off the release commit (AC7)", n)
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want it left running (AC7)", got)
	}
	if n := f.stepCount(cdt861Episode, stepDeploy, "suspended"); n != 0 {
		t.Errorf("suspend rows = %d, want none (AC7)", n)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator (AC7)", rs)
	}
	if !strings.Contains(rs.OperatorQuestion, "checkout") {
		t.Errorf("question = %q, want it to name the checkout (AC7)", rs.OperatorQuestion)
	}
}

// AC7: a clean checkout whose HEAD is an ancestor of the release commit
// fast-forwards to it, and the deploy proceeds on the release build.
func TestThePostReleaseDeployFastForwardsACleanAncestorCheckout(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.git.head = strings.Repeat("7", 40)

	f.scan()
	if strings.Join(f.git.ff, ",") != cdt861SHA {
		t.Errorf("fast-forward requests = %v, want the release commit (AC7)", f.git.ff)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "fast-forwarded"); !ok {
		t.Error("the deploy journaled no fast-forward row (AC7)")
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy after the fast-forward (AC7)", n)
	}
	if got := f.stateOf("CDT-870"); got != "suspended" {
		t.Errorf("run CDT-870 = %s, want it parked for the deploy (AC7)", got)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepQuestion, ""); ok {
		t.Error("a clean fast-forward opened a question (AC7)")
	}
}

// AC7: a checkout with uncommitted changes is never merged under the deploy —
// a question, no `git merge`, no setup.sh, and no run parked.
func TestThePostReleaseDeployBlocksOnADirtyCheckout(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.git.head = strings.Repeat("7", 40)
	f.git.status = " M control-plane/chief/chief.go\n"

	f.scan()
	if len(f.git.ff) != 0 {
		t.Errorf("fast-forward requests = %v, want none on a dirty checkout (AC7)", f.git.ff)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none on a dirty checkout (AC7)", n)
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want it left running (AC7)", got)
	}
	rs, _ := f.runRow(cdt861Episode)
	if !rs.NeedsOperator || !strings.Contains(rs.OperatorQuestion, "uncommitted") {
		t.Errorf("episode row = %+v, want a question naming the dirty checkout (AC7)", rs)
	}
}

// AC7 (the restart race): the old chiefd's next tick reads /v1/version while the
// detached setup child is still building. The release identity inside the child's
// own bound is the not-yet answer — the leg waits, deploys nothing twice, parks
// nothing new, and asks nothing.
func TestThePostReleaseDeployWaitsForTheServedIdentityInsideTheSetupBound(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.scan()
	f.deploy.mu.Lock()
	f.deploy.ver = DeployVersion{Commit: strings.Repeat("9", 40), PluginVersion: "2.10.18"}
	f.deploy.mu.Unlock()

	f.reboot()
	for i := 0; i < 3; i++ {
		f.move(20 * time.Second)
		f.scan()
	}
	detail, ok := f.stepDetail(cdt861Episode, stepDeploy, "waiting_version")
	if !ok || !strings.Contains(detail, "2.10.18") {
		t.Fatalf("waiting row = %q, want it to name the old identity it read (AC7)",
			detail)
	}
	if n := f.stepCount(cdt861Episode, stepDeploy, "waiting_version"); n != 1 {
		t.Errorf("waiting rows = %d, want one across the ticks (AC7)", n)
	}
	if n := f.stepCount(cdt861Episode, stepResume, ""); n != 0 {
		t.Errorf("resume rows = %d, want none while the build is pending (AC7)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "blocked"); ok {
		t.Error("the pending build blocked the deploy (AC7)")
	}
	if pages := f.phone.recorded(); len(pages) != 0 {
		t.Errorf("pages = %v, want none while the build is pending (AC8)", pages)
	}
	if got := f.stateOf("CDT-870"); got != "suspended" {
		t.Errorf("run CDT-870 = %s, want it parked until the new build answers (AC7)", got)
	}

	// The new build answers: the episode folds the version check and resumes.
	f.deploy.mu.Lock()
	f.deploy.ver = DeployVersion{Commit: cdt861SHA, PluginVersion: cdt861Version}
	f.deploy.mu.Unlock()
	f.move(20 * time.Second)
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
		t.Error("the release identity journaled no version check (AC7)")
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want it resumed (AC7)", got)
	}
	// The resumed run moves, and the pass ends the episode with no question.
	f.move(20 * time.Second)
	f.progress("CDT-870")
	f.scan()
	if n := f.stepCount(cdt861Episode, stepLiveness, "moved"); n != 1 {
		t.Errorf("liveness rows = %d, want the resumed run proved (AC7)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepQuestion, ""); ok {
		t.Error("the late identity opened a question (AC7)")
	}
	if _, ok := f.stepDetail(cdt861Episode, stepClear, "complete"); !ok {
		t.Error("the finished episode journaled no clear row (AC8)")
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want one attempt per episode (AC7)", n)
	}
}

// AC7: an identity that stays old past the setup child's bound is the mismatch —
// every suspended run is resumed first, then the question names what was served.
func TestThePostReleaseDeployAsksWhenTheServedIdentityStaysOld(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.scan()
	f.deploy.mu.Lock()
	f.deploy.ver = DeployVersion{Commit: strings.Repeat("9", 40), PluginVersion: "2.10.18"}
	f.deploy.mu.Unlock()

	f.reboot()
	f.move(cdt861SetupBound)
	f.scan()
	f.move(cdt861SetupBound)
	f.scan()

	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want it resumed before the question (AC7)", got)
	}
	if n := f.stepCount(cdt861Episode, stepResume, "resumed"); n != 1 {
		t.Errorf("resume rows = %d, want the parked run resumed (AC7)", n)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator (AC7)", rs)
	}
	for _, want := range []string{"2.10.18", cdt861Version} {
		if !strings.Contains(rs.OperatorQuestion, want) {
			t.Errorf("question = %q, want it to name %s (AC7)", rs.OperatorQuestion, want)
		}
	}
}

// AC7: a run the resume verb refuses is never left parked behind a served
// question — the leg asks about it by name.
func TestThePostReleaseDeployAsksWhenARunRefusesToResume(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	ag := f.nodeAgent.(*actionsAgent)
	f.scan()
	ag.mu.Lock()
	ag.errs = map[string]error{"CDT-870": errors.New("the host is gone")}
	ag.mu.Unlock()

	f.reboot()
	f.scan()

	if got := f.stateOf("CDT-870"); got != "suspended" {
		t.Fatalf("run CDT-870 = %s, want the park the refusal left", got)
	}
	detail, ok := f.stepDetail(cdt861Episode, stepLiveness, "refused")
	if !ok || !strings.Contains(detail, "CDT-870") {
		t.Fatalf("liveness step = %q, want it to name the run the resume refused (AC7)",
			detail)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator (AC7)", rs)
	}
	if !strings.Contains(rs.OperatorQuestion, "CDT-870") {
		t.Errorf("question = %q, want it to name the parked run (AC7)", rs.OperatorQuestion)
	}
}

// AC7: the deploy seam's own contract — setup.sh started under `timeout 900`, and
// the served identity read from the running service. CDT-908 AC2/AC3 add the
// child's record: the transient unit it runs under and the log its output rides.
func TestTheSetupDeploySeamSpawnsDetachedWithTheTimeout(t *testing.T) {
	root := t.TempDir()
	mroot := t.TempDir()
	var child deployChild
	served := DeployVersion{Commit: cdt861SHA, PluginVersion: cdt861Version}
	var seen string
	d := &setupDeploy{
		root:    func() (string, error) { return root, nil },
		mroot:   func() (string, error) { return mroot, nil },
		httpURL: "http://127.0.0.1:8090/v1/version",
		start:   func(_ context.Context, c deployChild) error { child = c; return nil },
		serve: func(ctx context.Context, url string) (DeployVersion, error) {
			seen = url
			// The read rides a bounded context: a hung service is an error the
			// leg folds on the next boot, never a hung pass (AC7).
			if _, ok := ctx.Deadline(); !ok {
				return DeployVersion{}, errors.New("the version read carries no deadline")
			}
			return served, nil
		},
		// No login dir exists on this fixture's host: the child's PATH is the
		// parent's, unextended (the AC1 pin owns the extension).
		dirIs: func(string) bool { return false },
	}
	rec, err := d.Spawn(context.Background(),
		DeployRelease{Version: cdt861Version, SHA: cdt861SHA})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	want := []string{"timeout", "900", "bash",
		root + "/skills/control-plane/setup.sh"}
	if strings.Join(child.argv, " ") != strings.Join(want, " ") {
		t.Errorf("spawn argv = %v, want %v (AC7)", child.argv, want)
	}
	if wantLog := filepath.Join(mroot, ".claude", "runs", "chief", "deploy",
		"v2.10.19.log"); child.log != wantLog || rec.LogPath != wantLog {
		t.Errorf("deploy log = %q / %q, want %q (CDT-908 AC2)", child.log,
			rec.LogPath, wantLog)
	}
	if child.unit != "dev-team-chief-deploy-v2.10.19" || rec.Unit != child.unit {
		t.Errorf("transient unit = %q / %q, want the release's own unit "+
			"(CDT-908 AC3)", child.unit, rec.Unit)
	}
	if child.exit != deployExitPath(mroot, cdt861Version) {
		t.Errorf("exit stamp = %q, want %q (CDT-908 AC2)", child.exit,
			deployExitPath(mroot, cdt861Version))
	}
	// The exit stamp is the record the leg reads after its own unit restarts.
	if err := os.WriteFile(child.exit, []byte("0\n"), 0o644); err != nil {
		t.Fatalf("stamp: %v", err)
	}
	if exit, err := d.Exit(context.Background(), cdt861Version); err != nil ||
		!exit.Recorded || exit.Code != 0 {
		t.Errorf("exit = %+v, %v, want the stamped code (CDT-908 AC2)", exit, err)
	}
	ver, err := d.Version(context.Background())
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if seen != "http://127.0.0.1:8090/v1/version" {
		t.Errorf("version read = %q, want the served address", seen)
	}
	if ver.Commit != cdt861SHA || ver.PluginVersion != cdt861Version {
		t.Errorf("served identity = %+v, want the release commit and version (AC7)", ver)
	}
	// The served address follows the install's own keys: CP_VERSION_URL names it
	// outright, and CP_HTTP_URL's origin composes it (setup.sh's own default).
	t.Setenv("CP_VERSION_URL", "")
	t.Setenv("CP_HTTP_URL", "http://127.0.0.1:9191/v1/runs")
	if got := versionURLOf(); got != "http://127.0.0.1:9191/v1/version" {
		t.Errorf("versionURLOf() = %q, want the served address under /v1/version", got)
	}
	t.Setenv("CP_VERSION_URL", "http://127.0.0.1:9191/v1/version")
	if got := versionURLOf(); got != "http://127.0.0.1:9191/v1/version" {
		t.Errorf("versionURLOf() = %q, want the install's own version URL", got)
	}
	t.Setenv("CP_VERSION_URL", "")
	t.Setenv("CP_HTTP_URL", "")
	if got := versionURLOf(); got != defaultVersionURL {
		t.Errorf("versionURLOf() = %q, want the loopback default", got)
	}
}

// AC7: the served identity is read as the release's, on the two spellings the
// build writes (the full SHA, and git's short stamp).
func TestTheDeployReleaseCommitReadingAcceptsBothSpellings(t *testing.T) {
	if !shaEqualsCommit(cdt861SHA, cdt861SHA) {
		t.Error("the full SHA read as another commit")
	}
	if !shaEqualsCommit(cdt861SHA[:12], cdt861SHA) {
		t.Error("the short stamp read as another commit")
	}
	if shaEqualsCommit("", cdt861SHA) || shaEqualsCommit(cdt861SHA, "") {
		t.Error("an empty answer read as the release commit")
	}
	if shaEqualsCommit(strings.Repeat("9", 40), cdt861SHA) {
		t.Error("another commit read as the release commit")
	}
}

// AC7: the deploy intent's journal row is a `repair` row on the episode, keyed by
// the release SHA and the step.
func TestTheDeployIntentRowIsTheClosedKindOnTheEpisode(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.scan()
	ev, ok := f.row(cdt861Episode, stepDeploy)
	if !ok {
		t.Fatal("the episode carries no deploy row")
	}
	if ev.Kind != journal.KindRepair {
		t.Errorf("deploy row kind = %q, want the closed repair kind (AC8)", ev.Kind)
	}
	if !strings.HasPrefix(ev.IdempotencyKey, releaseKey(cdt861SHA, stepDeploy, "")) {
		t.Errorf("deploy row key = %q, want the postrelease prefix form",
			ev.IdempotencyKey)
	}
	if ev.RunID != cdt861Episode {
		t.Errorf("deploy row run id = %q, want the episode", ev.RunID)
	}
}

// cdt861Row is one episode row a restart test seeds: the step, its outcome, and
// its sub-identity.
type cdt861Row struct {
	step    string
	outcome string
	key     string
}

// seedRows writes episode rows through the shipped journal seam: the record a
// chiefd that died at that step leaves, keyed exactly as the leg keys it.
func (f *cdt861Fix) seedRows(rows ...cdt861Row) {
	f.t.Helper()
	rel, _, ok := f.c.newestRelease(f.ctx)
	if !ok {
		f.t.Fatal("the fixture carries no release to seed")
	}
	for _, r := range rows {
		if _, _, err := f.c.journalReleaseStep(f.ctx, ReleaseStepRequest{
			Episode: rel, Step: r.step, Outcome: r.outcome, KeyDetail: r.key,
			Detail: "seeded " + r.step + "/" + r.outcome,
		}); err != nil {
			f.t.Fatalf("seed %s/%s: %v", r.step, r.outcome, err)
		}
	}
}

// cdt861PreSpawnRows are the episode rows through the legs that precede the
// deploy, and the deploy's own checkout row: the record every restart point
// below shares.
func cdt861PreSpawnRows() []cdt861Row {
	return []cdt861Row{
		{stepEpisode, "watching", ""},
		{stepCI, "green", "green"},
		{stepHygiene, "clean", "clean"},
		{stepPlugin, "verified", "verified"},
		{stepDeploy, "checkout", "checkout"},
	}
}

// AC7 (the pre-spawn restart race): a chiefd that dies at any deploy step before
// the child starts — the checkout, the suspend, the intent — leaves a record whose
// deploy has NOT run. The restarted watch reaches the spawn; it never folds the
// post-deploy half or asks a version question about a build that never started.
func TestThePostReleaseDeployResumesFromEveryPreSpawnRestartPoint(t *testing.T) {
	cases := []struct {
		name string
		tail []cdt861Row
		// parks is the set of runs the record carries as suspended at the crash.
		parks bool
	}{
		{"restart at the checkout", nil, false},
		{"restart after the suspend", []cdt861Row{
			{stepDeploy, deploySuspendOutcome, "suspend:CDT-870"},
		}, true},
		{"restart between the intent and the spawn", []cdt861Row{
			{stepDeploy, deploySuspendOutcome, "suspend:CDT-870"},
			{stepDeploy, "intent", "intent"},
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cdt861DeployFixture(t, "CDT-870")
			rows := append(cdt861PreSpawnRows(), tc.tail...)
			if tc.parks {
				if _, err := f.c.Suspend(f.ctx, "CDT-870", true); err != nil {
					t.Fatalf("suspend CDT-870: %v", err)
				}
			}
			f.seedRows(rows...)
			f.reboot()
			f.scan()

			if n := f.deploy.spawnCalls(); n != 1 {
				t.Errorf("setup.sh spawns = %d, want the deploy the record had not run (AC7)",
					n)
			}
			if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "spawned"); !ok {
				t.Error("the restarted leg journaled no spawned step (AC7)")
			}
			if _, ok := f.stepDetail(cdt861Episode, stepDeploy, "blocked"); ok {
				t.Error("the restarted leg asked about a deploy that had not run (AC7)")
			}
			if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); ok {
				t.Error("the restarted leg read the served identity before the spawn (AC7)")
			}

			// The post-deploy half folds on the next boot: the identity, the
			// resume of the parked run, and no question.
			f.reboot()
			f.scan()
			if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
				t.Error("the post-deploy fold journaled no version check (AC7)")
			}
			if got := f.stateOf("CDT-870"); got != "running" {
				t.Errorf("run CDT-870 = %s, want it resumed after the deploy (AC7)", got)
			}
			if n := f.deploy.spawnCalls(); n != 1 {
				t.Errorf("setup.sh spawns = %d, want one attempt per episode (AC7)", n)
			}
		})
	}
}

// AC7 (the crash window inside the suspend): the intent row lands before the verb,
// so a chiefd that dies after the suspend and before its row leaves a record the
// resume reads. The restarted deploy spawns once and resumes the parked run — a
// suspended run is never left behind the episode.
func TestThePostReleaseDeployResumesARunTheCrashLeftUnrecorded(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	rows := append(cdt861PreSpawnRows(),
		cdt861Row{stepDeploy, deploySuspendIntentOutcome, "suspend-intent:CDT-870"})
	f.seedRows(rows...)
	// The verb ran and its row never did: the node parks the run, the record
	// carries only the intent.
	if _, err := f.c.Suspend(f.ctx, "CDT-870", true); err != nil {
		t.Fatalf("suspend CDT-870: %v", err)
	}
	f.reboot()
	f.scan()
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "suspend-intent:CDT-870"); n != 1 {
		t.Errorf("intent rows = %d, want the one row the crash left (AC7)", n)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Fatalf("setup.sh spawns = %d, want the deploy once (AC7)", n)
	}

	f.reboot()
	f.scan()
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want the parked run resumed (AC7)", got)
	}
	if n := f.stepCount(cdt861Episode, stepResume, deployResumeOutcome); n != 1 {
		t.Errorf("resume rows = %d, want one for the run the crash left unrecorded (AC7)", n)
	}
}

// AC7: the intent row without the verb is no park. The restarted leg runs the
// suspend it journaled, so the node and the record agree before the child starts.
func TestThePostReleaseDeploySuspendsARunTheIntentRowLeftUnparked(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	rows := append(cdt861PreSpawnRows(),
		cdt861Row{stepDeploy, deploySuspendIntentOutcome, "suspend-intent:CDT-870"})
	f.seedRows(rows...)
	f.reboot()
	f.scan()
	if got := f.stateOf("CDT-870"); got != "suspended" {
		t.Errorf("run CDT-870 = %s, want it parked for the deploy (AC7)", got)
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "suspend:CDT-870"); n != 1 {
		t.Errorf("suspend rows = %d, want the verb the intent row asked for (AC7)", n)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy once (AC7)", n)
	}
}

// AC8 (the clearing arms): a deploy question is answered by the condition it
// asked about. Each arm blocks the leg, the operator repairs that condition, and
// the watch re-runs the whole check under the standing question — the leg journals
// the condition's clearing row, closes the question, and runs the deploy the
// question was waiting for.
func TestThePostReleaseDeployQuestionClearsOnItsOwnCondition(t *testing.T) {
	cases := []struct {
		name   string
		block  func(f *cdt861Fix)
		repair func(f *cdt861Fix)
		cond   string
		// postDeploy is the arm whose block lives in the post-restart half of
		// the leg: the spawn restarts chiefd, so the test restarts it too.
		postDeploy bool
		want       func(t *testing.T, f *cdt861Fix)
	}{
		{
			name: "the dirty checkout",
			block: func(f *cdt861Fix) {
				f.git.head = strings.Repeat("7", 40)
				f.git.status = " M control-plane/chief/chief.go\n"
			},
			repair: func(f *cdt861Fix) { f.git.status = "" },
			cond:   blockCheckout,
			want: func(t *testing.T, f *cdt861Fix) {
				if n := f.deploy.spawnCalls(); n != 1 {
					t.Errorf("setup.sh spawns = %d, want the deploy the question waited for (AC7)", n)
				}
			},
		},
		{
			name: "the diverged checkout",
			block: func(f *cdt861Fix) {
				f.git.head = strings.Repeat("7", 40)
				f.git.notAncestor = true
			},
			repair: func(f *cdt861Fix) { f.git.notAncestor = false },
			cond:   blockCheckout,
			want: func(t *testing.T, f *cdt861Fix) {
				if n := f.deploy.spawnCalls(); n != 1 {
					t.Errorf("setup.sh spawns = %d, want the deploy the question waited for (AC7)", n)
				}
			},
		},
		{
			name: "the refused spawn",
			block: func(f *cdt861Fix) {
				f.deploy.mu.Lock()
				defer f.deploy.mu.Unlock()
				f.deploy.spawnErr = errors.New("setup.sh: build failed")
			},
			repair: func(f *cdt861Fix) {
				f.deploy.mu.Lock()
				defer f.deploy.mu.Unlock()
				f.deploy.spawnErr = nil
			},
			cond: blockSpawn,
			want: func(t *testing.T, f *cdt861Fix) {
				// A child that never started deployed nothing: the replay spawns
				// it once more, and the record carries both attempts.
				if n := f.deploy.spawnCalls(); n != 2 {
					t.Errorf("setup.sh spawns = %d, want the retried spawn (AC7)", n)
				}
				if n := f.stepKeyCount(cdt861Episode, stepDeploy, "spawned#2"); n != 1 {
					t.Errorf("spawn rows = %d, want the retry under its own key (AC8)", n)
				}
			},
		},
		{
			name: "the parked run",
			block: func(f *cdt861Fix) {
				ag := f.nodeAgent.(*actionsAgent)
				ag.mu.Lock()
				defer ag.mu.Unlock()
				ag.errs = map[string]error{"CDT-870": errors.New("the host is gone")}
			},
			repair: func(f *cdt861Fix) {
				ag := f.nodeAgent.(*actionsAgent)
				ag.mu.Lock()
				defer ag.mu.Unlock()
				ag.errs = nil
			},
			cond:       blockResume,
			postDeploy: true,
			want: func(t *testing.T, f *cdt861Fix) {
				if got := f.stateOf("CDT-870"); got != "running" {
					t.Errorf("run CDT-870 = %s, want the parked run resumed (AC7)", got)
				}
			},
		},
		{
			name:       "the stalled run",
			block:      func(f *cdt861Fix) { f.c.deployLiveness = 3 * time.Minute },
			repair:     func(f *cdt861Fix) { f.progress("CDT-870") },
			cond:       blockLiveness,
			postDeploy: true,
			want: func(t *testing.T, f *cdt861Fix) {
				if n := f.stepCount(cdt861Episode, stepLiveness, deployMovedOutcome); n != 1 {
					t.Errorf("moved rows = %d, want the run the question asked about (AC7)", n)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cdt861DeployFixture(t, "CDT-870")
			tc.block(f)
			f.scan()
			if tc.postDeploy {
				// The spawn restarts this chiefd: a restarted one folds the rest
				// of the leg from the journal (AC7).
				f.reboot()
				f.scan()
			}
			if tc.cond == blockLiveness {
				// The stall verdict needs the liveness bound to close first.
				f.move(4 * time.Minute)
				f.scan()
			}
			if n := f.stepKeyCount(cdt861Episode, stepDeploy, "blocked:"+tc.cond); n != 1 {
				t.Fatalf("blocked rows keyed %s = %d, want one (AC7)", tc.cond, n)
			}
			rs, ok := f.runRow(cdt861Episode)
			if !ok || !rs.NeedsOperator {
				t.Fatalf("episode row = %+v, want the standing question (AC7)", rs)
			}

			tc.repair(f)
			f.move(stepTickCDT861)
			f.scan()

			if n := f.stepKeyCount(cdt861Episode, stepDeploy, "unblocked:"+tc.cond); n != 1 {
				t.Errorf("clearing rows for %s = %d, want one (AC8)", tc.cond, n)
			}
			if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); open {
				t.Error("the question stood open after its own condition answered (AC8)")
			}
			rs, _ = f.runRow(cdt861Episode)
			if rs.NeedsOperator {
				t.Error("the cleared question still served needs_operator (AC8)")
			}
			tc.want(t, f)
		})
	}
}

// AC8: a deploy question is closed by its OWN condition. A served identity that
// answers the release — the clearing row of the version condition — closes no
// liveness question: a run the deploy parked stays the operator's business until
// it moves.
func TestTheVersionAnswerClearsNoLivenessQuestion(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.scan()
	f.reboot()
	f.scan()
	f.move(4 * time.Minute)
	f.scan()
	if n := f.stepCount(cdt861Episode, stepLiveness, "stalled"); n != 1 {
		t.Fatalf("stalled rows = %d, want the run that stopped moving (AC7)", n)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator (AC7)", rs)
	}

	// Every later tick answers the release identity: the version row the leg
	// already carries, and a fresh read that matches. Neither is the answer the
	// liveness question asked for.
	for i := 0; i < 3; i++ {
		f.deploy.mu.Lock()
		f.deploy.ver = DeployVersion{Commit: cdt861SHA, PluginVersion: cdt861Version}
		f.deploy.mu.Unlock()
		f.move(stepTickCDT861)
		f.scan()
	}
	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
		t.Fatal("the fixture lost its version check")
	}
	if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); !open {
		t.Error("the liveness question cleared on a version reading it never asked about (AC8)")
	}
	rs, _ = f.runRow(cdt861Episode)
	if !rs.NeedsOperator {
		t.Error("the stalled run's question stopped serving needs_operator (AC8)")
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "unblocked:"+blockLiveness); n != 0 {
		t.Errorf("liveness clearing rows = %d, want none while the run stands still (AC8)", n)
	}
}

// CDT-861 round 4 (the driver's count rule): the liveness, resume, and suspend
// rows are keyed stably by (condition, run id), never per tick. Under a standing
// deploy question the record is stable: repeated ticks append no journal row of
// the verdict families, repeat no Resume/Suspend verb, spawn setup.sh no second
// time, and page no second message.
func TestTheStandingDeployQuestionAppendsNoRowsAndRepeatsNoVerbs(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870", "CDT-871")
	f.scan() // the pre-restart half: the suspends, the intent, the detached spawn
	f.reboot()
	f.scan() // the served identity, the resumes: both runs run again
	// The standing question: CDT-871 moves inside the bound, CDT-870 stops
	// moving, and the liveness bound closes.
	f.move(time.Second)
	f.progress("CDT-871")
	f.move(4 * time.Minute)
	f.scan()
	if n := f.stepKeyCount(cdt861Episode, stepLiveness, "stalled:CDT-870"); n != 1 {
		t.Fatalf("stalled rows keyed stalled:CDT-870 = %d, want the one verdict (AC7)", n)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want the standing liveness question (AC8)", rs)
	}
	ag := f.nodeAgent.(*actionsAgent)
	rows := len(f.episodeState(cdt861Episode).Repairs)
	resumes, suspends := len(ag.recorded()), len(ag.stopCalls())
	spawns := f.deploy.spawnCalls()
	pages := len(f.phone.recorded())

	for i := 0; i < 3; i++ {
		f.move(stepTickCDT861)
		f.scan()
	}

	if n := len(f.episodeState(cdt861Episode).Repairs); n != rows {
		t.Errorf("episode rows = %d after three standing ticks, want the stable %d (AC8)",
			n, rows)
	}
	if n := len(ag.recorded()); n != resumes {
		t.Errorf("resume verbs = %d, want the stable %d: a standing question repeats "+
			"no Resume verb", n, resumes)
	}
	if n := len(ag.stopCalls()); n != suspends {
		t.Errorf("suspend verbs = %d, want the stable %d: a standing question repeats "+
			"no Suspend verb", n, suspends)
	}
	if n := f.deploy.spawnCalls(); n != spawns {
		t.Errorf("setup.sh spawns = %d, want the stable %d (AC7)", n, spawns)
	}
	if n := len(f.phone.recorded()); n != pages {
		t.Errorf("pages = %d, want the stable %d (AC8: one page per question)", n, pages)
	}
	// The named families carry exactly one row per (condition, run id): the
	// verdict, the block, the resumes, and the suspends never grew ask suffixes.
	for _, tc := range []struct{ step, key string }{
		{stepLiveness, "stalled:CDT-870"},
		{stepDeploy, "blocked:" + blockLiveness},
		{stepDeploy, "suspend:CDT-870"},
		{stepDeploy, "suspend-intent:CDT-870"},
		{stepResume, "resumed:CDT-870"},
	} {
		if n := f.stepKeyCount(cdt861Episode, tc.step, tc.key); n != 1 {
			t.Errorf("rows keyed %s at %s = %d, want exactly one (the stable pair key)",
				tc.step, tc.key, n)
		}
	}
}
