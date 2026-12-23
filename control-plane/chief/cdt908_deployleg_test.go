package chief

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-908 AC2/AC4/AC5/AC6 — the deploy leg's readings
// ---------------------------------------------------------------------------
//
// Seam-only fixtures (the cdt861 pair): the tool preflight, the deploy child,
// the served identity, and the log tail are all injected, the clock is injected,
// and nothing here starts systemd-run, a gh process, a network call, or
// skills/control-plane/setup.sh.

// AC4: a deploy that cannot start fails fast. An unresolved tool in the child's
// environment asks inside the pass that reads it — no setup.sh spawns, no run is
// suspended, and the leg never reaches the setup child's `timeout 900` bound.
func TestThePostReleaseDeployFailsFastWhenTheDeployChildCannotStart(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870", "CDT-871")
	f.deployMissing = []string{"docker"}
	f.namedMissing = []string{"go", "curl"}
	f.scan()

	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none for a child that cannot start (AC4)", n)
	}
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "running" {
			t.Errorf("run %s = %s, want it untouched by a deploy that never started (AC4)",
				id, got)
		}
		if n := f.stepKeyCount(cdt861Episode, stepDeploy, deploySuspendKey+id); n != 0 {
			t.Errorf("suspend rows for %s = %d, want none (AC4)", id, n)
		}
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, deployWaitingOutcome); ok {
		t.Error("the leg waited on the served identity for a child it never spawned (AC4)")
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "blocked:"+blockTools); n != 1 {
		t.Errorf("blocked:tools rows = %d, want one (AC4)", n)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want the standing question (AC4)", rs)
	}
	for _, want := range []string{"docker", "setup.sh is not spawned"} {
		if !strings.Contains(rs.OperatorQuestion, want) {
			t.Errorf("question = %q, want it to name %q (AC4)", rs.OperatorQuestion, want)
		}
	}
	// The fast reading: the ask lands on the pass's own tick. The clock never
	// moves, so no bound — the 900 s one included — has opened at all.
	ep := f.episode()
	if ep == nil || len(ep.Steps) == 0 {
		t.Fatal("the pass journaled no episode steps")
	}
	asked, _ := f.row(cdt861Episode, stepQuestion)
	if asked.TS != ep.Steps[0].TS {
		t.Errorf("the question row is stamped %s, want the pass's own tick %s (AC4)",
			asked.TS, ep.Steps[0].TS)
	}

	// AC8: the operator installs docker. The preflight re-reads under the
	// standing ask, journals its own answer, closes the question, and runs the
	// deploy the question was waiting for.
	f.deployMissing = nil
	f.move(stepTickCDT861)
	f.scan()
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "unblocked:"+blockTools); n != 1 {
		t.Errorf("clearing rows for %s = %d, want one (AC8)", blockTools, n)
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, deployToolsKey); n != 1 {
		t.Errorf("tool-preflight rows = %d, want the answer the question waited for (AC4)",
			n)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy the question cleared (AC4)", n)
	}
	// AC1: the passing row names every required tool AND the AC1 tools with no
	// lookup, each with the fallback setup.sh runs on.
	detail, ok := f.stepDetail(cdt861Episode, stepDeploy, deployToolsOutcome)
	if !ok {
		t.Fatal("the passing preflight journaled no row (AC1)")
	}
	for _, want := range []string{
		strings.Join(deployRequiredTools, ", "),
		"no lookup for go, curl",
		"pinned image",
		"wget",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("the tool-preflight row = %q, want it to name %q (AC1)",
				detail, want)
		}
	}

	// (replay) The fresh pass had nothing parked; a replay can. A chiefd that
	// crashed after suspending leaves a parked run, and the tool question must
	// find it running: no question is served with a run still parked.
	t.Run("a run an earlier tick parked is resumed before the tool question",
		func(t *testing.T) {
			g := cdt861DeployFixture(t, "CDT-870")
			g.seedRows(append(cdt861PreSpawnRows(),
				cdt861Row{stepDeploy, deploySuspendOutcome,
					deploySuspendKey + "CDT-870"})...)
			if _, err := g.c.Suspend(g.ctx, "CDT-870", true); err != nil {
				t.Fatalf("park CDT-870: %v", err)
			}
			g.deployMissing = []string{"docker"}
			g.reboot()
			g.scan()
			if got := g.stateOf("CDT-870"); got != "running" {
				t.Errorf("run CDT-870 = %s, want the parked run resumed before the "+
					"question (AC4/AC7)", got)
			}
			if n := g.stepKeyCount(cdt861Episode, stepResume, resumeRowKey+"CDT-870"); n != 1 {
				t.Errorf("resume rows = %d, want the one the parked run is owed (AC7)", n)
			}
			if n := g.stepKeyCount(cdt861Episode, stepDeploy, "blocked:"+blockTools); n != 1 {
				t.Errorf("blocked:tools rows = %d, want the question (AC4)", n)
			}
			if n := g.deploy.spawnCalls(); n != 0 {
				t.Errorf("setup.sh spawns = %d, want none (AC4)", n)
			}
		})
}

// AC4: one budget, every read. The checkout reads and the tool probe share it, so
// a slow checkout leaves the probe only what remains — the question lands inside
// the bound, not after a fresh full window behind the checkout.
func TestThePostReleaseDeployAsksInsideTheBudgetTheCheckoutLeft(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870", "CDT-871")
	f.startBound = time.Second
	f.reboot()
	// The deploy checkout spends 800 ms of the 1 s budget. The leg's other git
	// reads (the release tag, the diff, the master commit) stay fast, so the
	// window measured below is the probe's own.
	inner := f.c.gitRun
	f.c.gitRun = func(ctx context.Context, root string, args ...string) (string, error) {
		if cdt908CheckoutRead(args) {
			time.Sleep(800 * time.Millisecond)
		}
		return inner(ctx, root, args...)
	}
	// The tool probe would answer in 10 s: only the budget's remaining window can
	// end it, since the probe's own bound is the full budget.
	var probeStart time.Time
	f.c.deployTools = func() []string {
		probeStart = time.Now()
		time.Sleep(10 * time.Second)
		return nil
	}

	started := time.Now()
	f.scan()
	took := time.Since(started)
	if probeStart.IsZero() {
		t.Fatal("the tool preflight never ran, so the remaining window is unmeasured (AC4)")
	}
	remaining := time.Since(probeStart)
	if remaining > 500*time.Millisecond {
		t.Errorf("the probe ran %s after the checkout had spent 800 ms of a 1 s budget, "+
			"want the question served on the window the budget left (AC4)", remaining)
	}
	if took > 3*time.Second {
		t.Errorf("the pass took %s with a 1 s budget, want the probe cut by the deadline, "+
			"not run to its 10 s answer (AC4)", took)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none for a probe the budget closed (AC4)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, deployToolsOutcome); ok {
		t.Error("a probe the budget closed journaled a passing tool row (AC4)")
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want the standing question (AC4)", rs)
	}
	for _, tool := range deployRequiredTools {
		if !strings.Contains(rs.OperatorQuestion, tool) {
			t.Errorf("question = %q, want it to name the unreadable %q (AC4)",
				rs.OperatorQuestion, tool)
		}
	}
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "running" {
			t.Errorf("run %s = %s, want it untouched (AC4)", id, got)
		}
	}
}

// cdt908CheckoutRead reports the argv the deploy checkout step runs, so a test can
// price the checkout alone and leave the leg's other git reads fast.
func cdt908CheckoutRead(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "status", "merge", "merge-base":
		return true
	case "rev-parse":
		return len(args) > 1 && args[1] == "HEAD"
	}
	return false
}

// AC4/AC7: a replay with a parked run and a dirty checkout. The question about the
// checkout is served only after the run the earlier tick parked is running again.
func TestThePostReleaseDeployResumesAParkedRunBeforeACheckoutQuestion(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.seedRows(append(cdt861PreSpawnRows(),
		cdt861Row{stepDeploy, deploySuspendOutcome, deploySuspendKey + "CDT-870"})...)
	if _, err := f.c.Suspend(f.ctx, "CDT-870", true); err != nil {
		t.Fatalf("park CDT-870: %v", err)
	}
	// The checkout the leg must refuse: a foreign HEAD with uncommitted changes.
	f.git.head = strings.Repeat("7", 40)
	f.git.status = " M control-plane/chief/chief.go\n"
	f.reboot()
	f.scan()

	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want the parked run resumed before the question "+
			"(AC4/AC7)", got)
	}
	if n := f.stepKeyCount(cdt861Episode, stepResume, resumeRowKey+"CDT-870"); n != 1 {
		t.Errorf("resume rows = %d, want the one the parked run is owed (AC7)", n)
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "blocked:"+blockCheckout); n != 1 {
		t.Errorf("blocked:checkout rows = %d, want the checkout question (AC4)", n)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want the standing checkout question (AC4)", rs)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none for a refused checkout (AC4)", n)
	}
}

// AC5: a deploy the watch did not spawn is an external deployment. The episode
// carries no spawn row, `/v1/version` already answers the release commit and the
// plugin version, and the watch journals the reading — it suspends no run,
// spawns no setup.sh, resumes nothing, and asks nothing.
func TestThePostReleaseDeployTreatsAnAlreadyServedReleaseAsExternal(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870", "CDT-871")
	f.deploy.mu.Lock()
	// The driver's own setup.sh landed the release before this watch's pass.
	f.deploy.preVer = DeployVersion{Commit: cdt861SHA, PluginVersion: cdt861Version}
	f.deploy.mu.Unlock()

	f.scan()

	detail, ok := f.stepDetail(cdt861Episode, stepDeploy, deployExternalOutcome)
	if !ok {
		t.Fatal("the watch journaled no external deploy (AC5)")
	}
	for _, want := range []string{cdt861Version, shortSHA(cdt861SHA),
		"no run is suspended"} {
		if !strings.Contains(detail, want) {
			t.Errorf("the external row = %q, want it to name %q (AC5)", detail, want)
		}
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none for an external deploy (AC5)", n)
	}
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "running" {
			t.Errorf("run %s = %s, want it never suspended (AC5)", id, got)
		}
		if n := f.stepKeyCount(cdt861Episode, stepDeploy, deploySuspendKey+id); n != 0 {
			t.Errorf("suspend rows for %s = %d, want none (AC5)", id, n)
		}
		if n := f.stepKeyCount(cdt861Episode, stepResume, resumeRowKey+id); n != 0 {
			t.Errorf("resume rows for %s = %d, want none (AC5)", id, n)
		}
	}
	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
		t.Error("the served release identity journaled no version check (AC5)")
	}
	if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); open {
		t.Error("an external deploy opened a question (AC5)")
	}
	// AC6: the reading rides the closed `repair` kind on the episode's deploy
	// step — no new event kind, and no new step name.
	ev, ok := f.row(cdt861Episode, stepDeploy)
	if !ok {
		t.Fatal("the episode carries no deploy row")
	}
	if ev.Kind != journal.KindRepair {
		t.Errorf("the external row's kind = %q, want the closed repair kind (AC6)",
			ev.Kind)
	}

	// A restarted chiefd reads the same record and repeats nothing: the episode
	// is answered, and the episode's own clear row closes it.
	f.reboot()
	f.scan()
	if n := f.stepCount(cdt861Episode, stepDeploy, deployExternalOutcome); n != 1 {
		t.Errorf("external rows after a restart = %d, want one (AC1/AC5)", n)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns after the restart = %d, want none (AC5)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepClear, "complete"); !ok {
		t.Error("the externally deployed episode journaled no clear row (AC5/AC8)")
	}

	// (a) An intent row is no proof the child started: AC5 keys on the spawn row
	// alone, so a record that carries the intent and no spawn row is external too.
	t.Run("an intent row with no spawn row is an external deploy", func(t *testing.T) {
		g := cdt861DeployFixture(t, "CDT-870", "CDT-871")
		g.seedRows(cdt861PreSpawnRows()...)
		g.seedRows(cdt861Row{stepDeploy, deployIntentOutcome, deployIntentKey})
		g.deploy.mu.Lock()
		g.deploy.preVer = DeployVersion{Commit: cdt861SHA, PluginVersion: cdt861Version}
		g.deploy.mu.Unlock()
		g.reboot()
		g.scan()
		cdt908AssertExternalDeploy(t, g)
	})

	// (b) An installed release answers the leg over a checkout that stands
	// elsewhere: AC5 runs before the checkout check, so no checkout block opens.
	t.Run("a checkout that stands elsewhere yields to the installed release",
		func(t *testing.T) {
			g := cdt861DeployFixture(t, "CDT-870", "CDT-871")
			g.git.head = strings.Repeat("7", 40)
			g.git.status = " M control-plane/chief/chief.go\n"
			g.deploy.mu.Lock()
			g.deploy.preVer = DeployVersion{Commit: cdt861SHA, PluginVersion: cdt861Version}
			g.deploy.mu.Unlock()
			g.scan()
			cdt908AssertExternalDeploy(t, g)
			if _, ok := g.stepDetail(cdt861Episode, stepDeploy, deployCheckoutOutcome); ok {
				t.Error("the external reading journaled a checkout step (AC5)")
			}
			if n := g.stepKeyCount(cdt861Episode, stepDeploy, "blocked:"+blockCheckout); n != 0 {
				t.Errorf("blocked:checkout rows = %d, want no block over an installed "+
					"release (AC5)", n)
			}
		})
}

// cdt908AssertExternalDeploy is the AC5 reading every external-deploy case must
// leave: the external row, the version answer, and no leg verb at all.
func cdt908AssertExternalDeploy(t *testing.T, f *cdt861Fix) {
	t.Helper()
	detail, ok := f.stepDetail(cdt861Episode, stepDeploy, deployExternalOutcome)
	if !ok {
		t.Fatal("the watch journaled no external deploy (AC5)")
	}
	if !strings.Contains(detail, "no run is suspended") {
		t.Errorf("the external row = %q, want it to name the verbs it ran (AC5)", detail)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none for an external deploy (AC5)", n)
	}
	for _, id := range []string{"CDT-870", "CDT-871"} {
		if got := f.stateOf(id); got != "running" {
			t.Errorf("run %s = %s, want it never suspended (AC5)", id, got)
		}
		if n := f.stepKeyCount(cdt861Episode, stepDeploy, deploySuspendKey+id); n != 0 {
			t.Errorf("suspend rows for %s = %d, want none (AC5)", id, n)
		}
		if n := f.stepKeyCount(cdt861Episode, stepResume, resumeRowKey+id); n != 0 {
			t.Errorf("resume rows for %s = %d, want none (AC5)", id, n)
		}
	}
	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
		t.Error("the served release identity journaled no version check (AC5)")
	}
	if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); open {
		t.Error("an external deploy opened a question (AC5)")
	}
}

// AC2: a stamp that reads as no integer proves nothing about the deploy, so the
// leg fails closed on it — every parked run is resumed first, and the question
// names the unreadable stamp and the log. It never falls through to the setup
// child's own bound.
func TestThePostReleaseDeployFailsClosedOnAnUnreadableExitStamp(t *testing.T) {
	const logPath = ".claude/runs/chief/deploy/" + cdt861Version + ".log"
	f := cdt861DeployFixture(t, "CDT-870")
	f.logTail = "control-plane: install started | truncated write"
	f.deploy.mu.Lock()
	f.deploy.exit = DeployExit{Code: 0, Recorded: true}
	f.deploy.exitErr = errors.New("the deploy exit stamp " + logPath +
		" is no integer: strconv.Atoi: parsing \"1\": invalid syntax")
	f.deploy.mu.Unlock()
	f.scan()
	f.reboot()
	f.scan()

	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want the standing question (AC2)", rs)
	}
	for _, want := range []string{"exit stamp is unreadable", logPath,
		"truncated write"} {
		if !strings.Contains(rs.OperatorQuestion, want) {
			t.Errorf("question = %q, want it to name %q (AC2)", rs.OperatorQuestion, want)
		}
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want it resumed before the question (AC2)", got)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepDeploy, deployExitOutcome); ok {
		t.Error("an unreadable stamp journaled an exit row (AC2)")
	}
}

// AC2: the child's output and exit code are the deploy's record. The spawn row
// names the log, the exit row names the code and the log, and a failed child
// asks a question that names the log path and its last lines — after every run
// the leg parked is resumed.
func TestThePostReleaseDeployRecordsTheChildLogAndExitCode(t *testing.T) {
	const logPath = ".claude/runs/chief/deploy/" + cdt861Version + ".log"
	f := cdt861DeployFixture(t, "CDT-870")
	f.logTail = "control-plane: build FAILED for chiefd (rc 2) | no such tool: docker"
	f.scan()

	detail, ok := f.stepDetail(cdt861Episode, stepDeploy, deploySpawnOutcome)
	if !ok {
		t.Fatal("the deploy journaled no spawn row")
	}
	if !strings.Contains(detail, logPath) {
		t.Errorf("the spawn row = %q, want it to name the deploy log %s (AC2)",
			detail, logPath)
	}

	// The child dies in the build: exit 2, stamped in its own unit.
	f.deploy.mu.Lock()
	f.deploy.exit = DeployExit{Code: 2, Recorded: true}
	f.deploy.mu.Unlock()
	f.reboot()
	f.scan()

	detail, ok = f.stepDetail(cdt861Episode, stepDeploy, deployExitOutcome)
	if !ok {
		t.Fatal("the deploy journaled no exit-code row (AC2)")
	}
	for _, want := range []string{"2", logPath} {
		if !strings.Contains(detail, want) {
			t.Errorf("the exit row = %q, want it to name %s (AC2)", detail, want)
		}
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Errorf("run CDT-870 = %s, want it resumed before the question (AC2)", got)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want the standing question (AC2)", rs)
	}
	for _, want := range []string{logPath, "build FAILED for chiefd", "exited 2"} {
		if !strings.Contains(rs.OperatorQuestion, want) {
			t.Errorf("question = %q, want it to name %q (AC2)", rs.OperatorQuestion, want)
		}
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "blocked:"+blockChild); n != 1 {
		t.Errorf("blocked:child rows = %d, want one (AC2)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); ok {
		t.Error("a failed deploy child journaled the release as served (AC2)")
	}
	// AC6: the new readings ride the closed step set and the closed kind.
	ev, ok := f.row(cdt861Episode, stepDeploy)
	if !ok || ev.Kind != journal.KindRepair {
		t.Errorf("the exit row's kind = %+v, want the closed repair kind (AC6)", ev.Kind)
	}
}

// AC6: the new deploy outcomes add no step, no event kind, and no schema bump —
// the closed sets are the ones the UI pairs.
func TestTheNewDeployOutcomesAddNoStepNoKindAndNoSchemaBump(t *testing.T) {
	for _, s := range ReleaseSteps {
		switch s {
		case deployExternalOutcome, deployExitOutcome, deployToolsOutcome:
			t.Errorf("the closed step set gained the step %q (AC6)", s)
		}
	}
	if journal.SchemaVersion != "3" {
		t.Errorf("journal.SchemaVersion = %q, want the unchanged %q (AC6)",
			journal.SchemaVersion, "3")
	}
	// Every deploy outcome the leg journals is in the closed set the word map
	// pairs, and the closed set words no outcome the leg never journals.
	for _, o := range []string{deployExternalOutcome, deployExitOutcome,
		deployToolsOutcome, deploySpawnOutcome, deploySpawnFailedOutcome,
		deploySuspendOutcome, deploySuspendIntentOutcome, deployRefusedOutcome,
		deployIntentOutcome, deployCheckoutOutcome, deployFastForwardOutcome,
		deployWaitingOutcome, deployBlockedOutcome, deployUnblockedOutcome} {
		found := false
		for _, w := range DeployOutcomes {
			if w == o {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("the closed deploy outcome set names no %q (AC6)", o)
		}
	}
	if len(DeployOutcomes) != 14 {
		t.Errorf("the closed deploy outcome set has %d entries, want 14 (AC6)",
			len(DeployOutcomes))
	}
}
