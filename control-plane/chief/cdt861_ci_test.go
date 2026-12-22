package chief

import (
	"errors"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// SPEC-063 ### CDT-861 AC2, AC3, AC4 — the CI watch, the one rerun, the
// classification
// ---------------------------------------------------------------------------

// cdt861GoLog is a failed Go suite log: the `--- FAIL: TestX` line and the
// package path the test lives in.
const cdt861GoLog = "=== RUN   TestTheBoardFoldsTheRelease\n" +
	"--- FAIL: TestTheBoardFoldsTheRelease (0.11s)\n" +
	"    board_test.go:42: the fold lost a row\n" +
	"FAIL\tgithub.com/cold-dark-void/dev-team/control-plane/chief\t0.913s\nFAIL\n"

// cdt861ShLog is a failed shell-suite lane: the test-*.sh path the lane failed in.
const cdt861ShLog = "ok  1 - the board lane\nnot ok 2 - control-plane/cmd/chiefd/web/test-agent-suite.sh\n"

// The three fixtures below are the shape `gh run view --job <id> --log-failed`
// really writes: every line carries the job name, the step name, and the
// record's timestamp, tab-separated, ahead of the suite's own output. The
// markers a suite anchors at a line start survive only under that prefix, so
// these are the logs the derivation has to read.

// cdt861GhPrefixedGoLog is a prefixed Go suite: the `FAIL\t<pkg>` package line
// the answer rides.
const cdt861GhPrefixedGoLog = "Go tests\tRun go test\t2026-12-20T12:00:04.1134567Z\t=== RUN   TestTheBoardFoldsTheRelease\n" +
	"Go tests\tRun go test\t2026-12-20T12:00:05.0200001Z\t--- FAIL: TestTheBoardFoldsTheRelease (0.11s)\n" +
	"Go tests\tRun go test\t2026-12-20T12:00:05.0211111Z\t    board_test.go:42: the fold lost a row\n" +
	"Go tests\tRun go test\t2026-12-20T12:00:06.4412233Z\tFAIL\tgithub.com/cold-dark-void/claude-dev-team/control-plane/chief\t0.913s\n" +
	"Go tests\tRun go test\t2026-12-20T12:00:06.5000000Z\tFAIL\n"

// cdt861GhPrefixedBuildLog is a prefixed compile failure: the `# <pkg>` line.
const cdt861GhPrefixedBuildLog = "Build\tRun go build\t2026-12-20T11:58:01.0000000Z\tgo build ./...\n" +
	"Build\tRun go build\t2026-12-20T11:58:09.4000001Z\t# github.com/cold-dark-void/claude-dev-team/control-plane/queue\n" +
	"Build\tRun go build\t2026-12-20T11:58:09.4000002Z\tqueue/slot.go:12:2: undefined: thing\n" +
	"Build\tRun go build\t2026-12-20T11:58:09.5000000Z\t##[error]Process completed with exit code 1.\n"

// cdt861GhPrefixedShLog is a prefixed shell lane that passed one suite and
// failed another: the FAIL verdict names `tools/check-chief-ui-mockups-test.sh`
// and the PASS line names `docs/mockups/chief-journey/test-journey-mockups.sh`.
const cdt861GhPrefixedShLog = "Chief shell lanes\tRun control-plane/test.sh\t2026-12-20T12:02:00.0000000Z\tPASS — docs/mockups/chief-journey/test-journey-mockups.sh: the journey lane holds\n" +
	"Chief shell lanes\tRun control-plane/test.sh\t2026-12-20T12:02:03.0000000Z\tchief-shell: PASS — 202 lanes, 0 failures\n" +
	"Chief shell lanes\tRun control-plane/test.sh\t2026-12-20T12:02:07.0000000Z\tFAIL — tools/check-chief-ui-mockups-test.sh: 1 of 12 checks failed\n" +
	"Chief shell lanes\tRun control-plane/test.sh\t2026-12-20T12:02:07.1000000Z\t##[error]Process completed with exit code 1.\n"

// cdt861GhPassingShLog is the same lane with nothing failing: a passing suite's
// path is no failure to derive.
const cdt861GhPassingShLog = "Chief shell lanes\tRun control-plane/test.sh\t2026-12-20T12:02:00.0000000Z\tPASS — docs/mockups/chief-journey/test-journey-mockups.sh: the journey lane holds\n" +
	"Chief shell lanes\tRun control-plane/test.sh\t2026-12-20T12:02:03.0000000Z\tchief-shell: PASS — 202 lanes, 0 failures\n"

// green pins the CI seam to the release commit's positive all-success reading.
func (f *cdt861Fix) green() {
	f.ci.mu.Lock()
	defer f.ci.mu.Unlock()
	f.ci.runsErr = nil
	f.ci.runs = []CiRun{{DatabaseID: "5001", HeadSHA: cdt861SHA, Status: "completed",
		Conclusion: "success", URL: cdt861RunURL}}
}

// failedRun pins the CI seam to one failed run with the jobs and logs it names.
func (f *cdt861Fix) failedRun(conclusion string, jobs []CiJob, logs map[string]string) {
	f.ci.mu.Lock()
	defer f.ci.mu.Unlock()
	f.ci.runsErr = nil
	f.ci.runs = []CiRun{{DatabaseID: "5001", HeadSHA: cdt861SHA, Status: "completed",
		Conclusion: conclusion, URL: cdt861RunURL}}
	f.ci.jobs = map[string][]CiJob{"5001": jobs}
	f.ci.logs = logs
}

// AC2: the watch waits while a release CI run is queued or in progress, reads a
// gh error and an empty run list as not green, reads a non-success conclusion
// with no derivable cause as not green — and starts no deploy until the CI
// answered success across every run.
func TestTheReleaseCIWatchNeverReadsAGreenItDidNotSee(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(f *cdt861Fix)
		step    string
		outcome string
	}{
		{"a queued run is a wait", func(f *cdt861Fix) {
			f.ci.mu.Lock()
			f.ci.runs = []CiRun{{DatabaseID: "5001", HeadSHA: cdt861SHA,
				Status: "queued", Conclusion: "", URL: cdt861RunURL}}
			f.ci.mu.Unlock()
		}, stepCI, "in_progress"},
		{"an in-progress run is a wait", func(f *cdt861Fix) {
			f.ci.mu.Lock()
			f.ci.runs = []CiRun{{DatabaseID: "5001", HeadSHA: cdt861SHA,
				Status: "in_progress", Conclusion: "", URL: cdt861RunURL}}
			f.ci.mu.Unlock()
		}, stepCI, "in_progress"},
		{"a gh error is not green", func(f *cdt861Fix) {
			f.ci.mu.Lock()
			f.ci.runs = nil
			f.ci.runsErr = errCDT861Gh
			f.ci.mu.Unlock()
		}, stepCI, "gh_error"},
		{"an empty run list is not green", func(f *cdt861Fix) {
			f.ci.mu.Lock()
			f.ci.runs = []CiRun{}
			f.ci.mu.Unlock()
		}, stepCI, "no_runs"},
		{"a neutral conclusion names no cause", func(f *cdt861Fix) {
			f.failedRun("neutral", []CiJob{{DatabaseID: "777", Name: "build",
				Status: "completed", Conclusion: "success"}}, nil)
		}, stepClassify, "blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := cdt861Release(t)
			tc.setup(f)
			f.scan()
			detail, ok := f.stepDetail(cdt861Episode, tc.step, tc.outcome)
			if !ok {
				t.Fatalf("the episode carried no %s/%s step", tc.step, tc.outcome)
			}
			if !strings.Contains(detail, "not green") && tc.step == stepCI &&
				tc.outcome != "in_progress" {
				t.Errorf("step detail = %q, want it to say the release is not green", detail)
			}
			// AC2: nothing downstream of the CI leg ran.
			if n := f.deploy.spawnCalls(); n != 0 {
				t.Errorf("setup.sh spawns = %d, want none until CI is green", n)
			}
			if _, updates := f.plugin.calls(); updates != 0 {
				t.Errorf("plugin update calls = %d, want none until CI is green", updates)
			}
			if _, ok := f.stepDetail(cdt861Episode, stepHygiene, "clean"); ok {
				t.Error("the hygiene leg ran on a release the CI did not certify")
			}

			// The CI goes green: the walk moves on the next tick.
			f.green()
			f.move(stepTickCDT861)
			f.scan()
			if _, ok := f.stepDetail(cdt861Episode, stepCI, "green"); !ok {
				t.Error("the CI leg journaled no green step once every run succeeded")
			}
			if n := f.deploy.spawnCalls(); n != 1 {
				t.Errorf("setup.sh spawns = %d, want the deploy once CI is green", n)
			}
		})
	}
}

// AC2: every run of the release commit must answer success — one success and one
// failure is not green.
func TestTheReleaseCIGreensOnlyWhenEveryRunSucceeded(t *testing.T) {
	f := cdt861Release(t)
	f.ci.mu.Lock()
	f.ci.runs = []CiRun{
		{DatabaseID: "5001", HeadSHA: cdt861SHA, Status: "completed",
			Conclusion: "success", URL: cdt861RunURL},
		{DatabaseID: "5002", HeadSHA: cdt861SHA, Status: "completed",
			Conclusion: "failure", URL: cdt861RunURL + "-2"},
	}
	f.ci.jobs = map[string][]CiJob{"5002": {{DatabaseID: "888", Name: "vet",
		Status: "completed", Conclusion: "failure"}}}
	f.ci.logs = map[string]string{"888": "go vet ./...\n"}
	f.ci.mu.Unlock()

	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepCI, "green"); ok {
		t.Error("the CI leg read green with one failed run on the release commit (AC2)")
	}
	if _, ok := f.stepDetail(cdt861Episode, stepClassify, "blocked"); !ok {
		t.Error("the failed run journaled no blocking classification (AC4)")
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none", n)
	}
}

// AC3: a cancelled run gets exactly one `gh run rerun <run database id> --failed`,
// journaled once, and the watch re-reads the run until the rerun concludes; a job
// cancelled again after that one rerun is a failure under AC4.
func TestTheReleaseCIRerunsACancelledRunExactlyOnce(t *testing.T) {
	f := cdt861Release(t)
	f.failedRun("cancelled", []CiJob{{DatabaseID: "777", Name: "test",
		Status: "completed", Conclusion: "cancelled"}}, map[string]string{
		"777": "##[error]The operation was canceled.\n",
	})

	f.scan()
	calls := f.ci.rerunCalls()
	if strings.Join(calls, ",") != "5001" {
		t.Fatalf("rerun calls = %v, want exactly one rerun of run 5001 (AC3)", calls)
	}
	detail, ok := f.stepDetail(cdt861Episode, stepRerun, "rerun")
	if !ok || !strings.Contains(detail, "gh run rerun 5001 --failed") {
		t.Errorf("rerun step = %q, want it to name the rerun verb (AC3)", detail)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepQuestion, ""); ok {
		t.Error("the first rerun opened a question, want the watch to wait (AC3)")
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none while the rerun runs", n)
	}

	// The rerun concludes cancelled again: the leg treats it as a failure (AC4)
	// and asks, and the episode never reruns twice.
	for i := 0; i < 3; i++ {
		f.move(stepTickCDT861)
		f.scan()
	}
	if calls := f.ci.rerunCalls(); len(calls) != 1 {
		t.Errorf("rerun calls = %v, want one across every tick (AC3)", calls)
	}
	if n := f.stepCount(cdt861Episode, stepRerun, ""); n != 1 {
		t.Errorf("rerun rows = %d, want one journaled rerun (AC3)", n)
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator after the second cancel", rs)
	}
	if !strings.Contains(rs.OperatorQuestion, "job test") ||
		!strings.Contains(rs.OperatorQuestion, cdt861RunURL+"/job/777") {
		t.Errorf("question = %q, want the job name and its log link (AC4)",
			rs.OperatorQuestion)
	}
	if !strings.Contains(rs.OperatorQuestion, "cancelled again") {
		t.Errorf("question = %q, want it to name the second cancel (AC3)",
			rs.OperatorQuestion)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want none on a standing question", n)
	}
}

// AC4: a failed test the release diff touches blocks the deploy and opens a
// needs-operator question naming the failed job and its job log link.
func TestAReleaseCIFailureTheDiffTouchesBlocksAndAsks(t *testing.T) {
	f := cdt861Release(t)
	f.failedRun("failure", []CiJob{{DatabaseID: "777", Name: "Go tests",
		Status: "completed", Conclusion: "failure"}}, map[string]string{
		"777": cdt861GoLog,
	})

	f.scan()
	detail, ok := f.stepDetail(cdt861Episode, stepClassify, "blocked")
	if !ok {
		t.Fatal("the touched failure journaled no blocking classification (AC4)")
	}
	if want := cdt861RunURL + "/job/777"; !strings.Contains(detail, want) {
		t.Errorf("classification = %q, want the job log link %s", detail, want)
	}
	if !strings.Contains(detail, "control-plane/chief") {
		t.Errorf("classification = %q, want the derived test's package", detail)
	}
	rs, _ := f.runRow(cdt861Episode)
	if !rs.NeedsOperator {
		t.Error("the touched failure served no needs_operator row (AC4)")
	}
	if !strings.Contains(rs.OperatorQuestion, "Go tests") ||
		!strings.Contains(rs.OperatorQuestion, cdt861RunURL+"/job/777") {
		t.Errorf("question = %q, want the job name and its log link (AC4)",
			rs.OperatorQuestion)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy blocked (AC4)", n)
	}
	if _, ok := f.stepDetail(cdt861Episode, stepHygiene, "clean"); ok {
		t.Error("the walk ran past a blocking classification")
	}
	// One page for the one question, across every later tick.
	for i := 0; i < 3; i++ {
		f.move(stepTickCDT861)
		f.scan()
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one (AC8)", pages)
	}
}

// AC4: a failed test the release diff does not touch is journaled on the episode
// for the release ticket, is served in the Chief UI, and blocks nothing.
func TestAForeignReleaseCIFailureIsJournaledAndDoesNotBlock(t *testing.T) {
	f := cdt861Release(t)
	f.failedRun("failure", []CiJob{{DatabaseID: "888", Name: "agent suite",
		Status: "completed", Conclusion: "failure"}}, map[string]string{
		"888": cdt861ShLog,
	})

	f.scan()
	detail, ok := f.stepDetail(cdt861Episode, stepClassify, "foreign")
	if !ok {
		t.Fatal("the foreign failure journaled no classification (AC4)")
	}
	for _, want := range []string{"ticket CDT-861", "agent suite",
		"control-plane/cmd/chiefd/web/test-agent-suite.sh", cdt861RunURL + "/job/888"} {
		if !strings.Contains(detail, want) {
			t.Errorf("classification = %q, want it to name %s", detail, want)
		}
	}
	if _, ok := f.stepDetail(cdt861Episode, stepQuestion, ""); ok {
		t.Error("a foreign failure opened a question, want it reported only (AC4)")
	}
	rs, _ := f.runRow(cdt861Episode)
	if rs.NeedsOperator {
		t.Error("the foreign failure served needs_operator, want the deploy unblocked (AC4)")
	}
	var names []string
	for _, s := range rs.Release.Steps {
		names = append(names, s.Step+":"+s.Outcome)
	}
	if !strings.Contains(strings.Join(names, ","), "classify:foreign") {
		t.Errorf("served steps = %v, want the foreign classification among them (AC8)",
			names)
	}
	if n := f.deploy.spawnCalls(); n != 1 {
		t.Errorf("setup.sh spawns = %d, want the deploy to proceed (AC4)", n)
	}
	// AC2/AC4: the record states what it observed. The run concluded failure on
	// a test the release does not touch, so the CI's word is `green_foreign`,
	// never the all-success `green` it did not read.
	if _, ok := f.stepDetail(cdt861Episode, stepCI, "green"); ok {
		t.Error("the CI journaled an all-success green over a failed run (AC2)")
	}
	detail, ok = f.stepDetail(cdt861Episode, stepCI, "green_foreign")
	if !ok {
		t.Fatal("the CI journaled no green_foreign outcome (AC2)")
	}
	for _, want := range []string{"1 release CI runs concluded",
		"1 of them with a failed test the release diff does not touch", "non-blocking"} {
		if !strings.Contains(detail, want) {
			t.Errorf("the CI's green_foreign detail = %q, want it to name %s (AC2)",
				detail, want)
		}
	}
	f.move(stepTickCDT861)
	f.scan()
	if n := f.stepCount(cdt861Episode, stepCI, "green_foreign"); n != 1 {
		t.Errorf("green_foreign rows = %d, want one across the ticks (AC1)", n)
	}
}

// AC4: an unreadable release diff classifies nothing. The leg blocks with a
// needs-operator question that names the refusal, journals no foreign reading,
// and starts no deploy.
func TestAnUnreadableReleaseDiffBlocksAndAsks(t *testing.T) {
	f := cdt861Release(t)
	f.failedRun("failure", []CiJob{{DatabaseID: "888", Name: "agent suite",
		Status: "completed", Conclusion: "failure"}}, map[string]string{
		"888": cdt861ShLog,
	})
	f.git.pathsErr = errors.New("git diff-tree: bad object")

	f.scan()
	detail, ok := f.stepDetail(cdt861Episode, stepClassify, "blocked")
	if !ok {
		t.Fatal("the unreadable release diff journaled no blocked classification (AC4)")
	}
	for _, want := range []string{"release diff is unreadable", "bad object"} {
		if !strings.Contains(detail, want) {
			t.Errorf("classification = %q, want it to name %s (AC4)", detail, want)
		}
	}
	if _, ok := f.stepDetail(cdt861Episode, stepClassify, "foreign"); ok {
		t.Error("an unreadable diff read a failed test as foreign (AC4)")
	}
	if _, ok := f.stepDetail(cdt861Episode, stepCI, "green"); ok {
		t.Error("the CI went green on an unreadable release diff (AC2)")
	}
	rs, ok := f.runRow(cdt861Episode)
	if !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want needs_operator (AC4)", rs)
	}
	if !strings.Contains(rs.OperatorQuestion, "release diff is unreadable") {
		t.Errorf("question = %q, want it to name the unreadable diff (AC4)",
			rs.OperatorQuestion)
	}
	if pages := f.phone.recorded(); len(pages) != 1 {
		t.Errorf("pages = %v, want exactly one (AC8)", pages)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy blocked (AC4)", n)
	}

	// The diff becomes readable and the failed test is foreign: the classification
	// lands and the walk moves on.
	f.git.pathsErr = nil
	f.move(stepTickCDT861)
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepClassify, "foreign"); !ok {
		t.Error("the readable diff classified nothing (AC4)")
	}
	rs, _ = f.runRow(cdt861Episode)
	if rs.NeedsOperator {
		t.Error("the question stood open after the diff became readable (AC8)")
	}
}

// AC4: a failure whose test cannot be derived from the job log blocks the deploy.
func TestAnUnderivableReleaseCIFailureBlocksAndAsks(t *testing.T) {
	f := cdt861Release(t)
	f.failedRun("failure", []CiJob{{DatabaseID: "999", Name: "smoke",
		Status: "completed", Conclusion: "failure"}}, map[string]string{
		"999": "make: *** [Makefile:12: smoke] Error 1\n",
	})

	f.scan()
	detail, ok := f.stepDetail(cdt861Episode, stepClassify, "blocked")
	if !ok || !strings.Contains(detail, "no derivable test") {
		t.Fatalf("classification = %q, want the underivable cause (AC4)", detail)
	}
	rs, _ := f.runRow(cdt861Episode)
	if !rs.NeedsOperator || !strings.Contains(rs.OperatorQuestion, "smoke") {
		t.Errorf("episode row = %+v, want a question naming the smoke job (AC4)", rs)
	}
	if n := f.deploy.spawnCalls(); n != 0 {
		t.Errorf("setup.sh spawns = %d, want the deploy blocked", n)
	}
}

// The classification mapping the Scope notes pin: a Go suite maps to its package
// directory read off the log's own package line (or, with no such line, off the
// `.go` file named), a shell lane to its `test-*.sh` path, every answer in the
// repo-relative form the changed-path list carries, and an unparseable log to
// nothing derivable.
func TestTheFailedTestDerivationMapsLogsToTests(t *testing.T) {
	cases := []struct {
		name string
		log  string
		want string
		ok   bool
	}{
		{"a go suite maps to its package", cdt861GoLog, "control-plane/chief", true},
		{"a shell lane maps to its script", cdt861ShLog,
			"control-plane/cmd/chiefd/web/test-agent-suite.sh", true},
		{"a shell lane cut from an absolute CI path",
			"2026-12-20T12:00:05.1234567Z lane running\n" +
				"/home/runner/work/dev-team/dev-team/control-plane/chief/test-chief-shell.sh: line 41: assert: command not found\n",
			"control-plane/chief/test-chief-shell.sh", true},
		{"the FAIL package line answers the package",
			"--- FAIL: TestEngineAppends (0.01s)\n" +
				"FAIL\tgithub.com/cold-dark-void/claude-dev-team/control-plane/journal\t0.41s\n" +
				"FAIL\n", "control-plane/journal", true},
		{"the build line answers the package",
			"go build ./...\n# github.com/cold-dark-void/claude-dev-team/control-plane/queue\n" +
				"queue/slot.go:12: undefined: thing\n", "control-plane/queue", true},
		{"a prefixed go log answers its package", cdt861GhPrefixedGoLog,
			"control-plane/chief", true},
		{"a prefixed build line answers its package", cdt861GhPrefixedBuildLog,
			"control-plane/queue", true},
		{"a prefixed lane verdict answers the suite that failed", cdt861GhPrefixedShLog,
			"tools/check-chief-ui-mockups-test.sh", true},
		{"a prefixed lane with nothing failing derives no suite", cdt861GhPassingShLog,
			"", false},
		{"a stack file answers its package directory",
			"2026-12-20T12:00:05Z --- FAIL: TestBoardFolds (0.02s)\n" +
				"    board_test.go:88: the row is missing\n" +
				"goroutine 14 [running]:\n" +
				"\t/home/runner/work/dev-team/dev-team/control-plane/chief/board_test.go:88 +0x1c\n" +
				"exit status 1\n", "control-plane/chief", true},
		{"a build failure in a foreign package answers that package",
			"go build ./...\n# github.com/x/y\nsyntax\n", "github.com/x/y", true},
		{"a suite line with no package anywhere is underivable",
			"--- FAIL: TestX (0.00s)\npanic: the test process died\n", "", false},
		{"an empty log names no test", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := deriveFailedTest(tc.log)
			if ok != tc.ok || got != tc.want {
				t.Errorf("deriveFailedTest = (%q, %v), want (%q, %v)",
					got, ok, tc.want, tc.ok)
			}
		})
	}
	// The touched predicate: the exact file, and any file of the package dir.
	touched := []string{"control-plane/chief/board.go"}
	if !releaseTouchesPath(touched, "control-plane/chief") {
		t.Error("the package directory read as untouched by its own file")
	}
	if !releaseTouchesPath([]string{"control-plane/chief/board_test.go"},
		"control-plane/chief/board_test.go") {
		t.Error("the exact test path read as untouched")
	}
	if releaseTouchesPath(touched, "control-plane/journal/engine.go") {
		t.Error("another package read as touched")
	}
	// The gh prefix is the normalizer's work: under the
	// `<job>\t<step>\t<timestamp>` prefix the FAIL lines are still found, and a
	// suite that passed names no failure — the passing path never answers.
	if got := normalizeGhLog(cdt861GhPrefixedGoLog); strings.Contains(got, "Go tests\t") {
		t.Errorf("normalized log %q still carries the CI prefix", got)
	}
	if got, _ := deriveFailedTest(cdt861GhPrefixedShLog); strings.Contains(got,
		"test-journey-mockups.sh") {
		t.Errorf("deriveFailedTest = %q, want the failing suite, never the passing one", got)
	}
	if got, ok := deriveFailedTest(cdt861GhPassingShLog); ok {
		t.Errorf("deriveFailedTest = (%q, true), want a passing lane to derive nothing", got)
	}
}

// AC4: the classification reads a real prefixed job log. The failing suite the
// lane names is the path the release diff is checked against, so a suite the
// release does not touch is journaled foreign and blocks nothing.
func TestTheReleaseCIClassifiesARealPrefixedJobLog(t *testing.T) {
	f := cdt861Release(t)
	f.failedRun("failure", []CiJob{{DatabaseID: "888", Name: "Chief shell lanes",
		Status: "completed", Conclusion: "failure"}}, map[string]string{
		"888": cdt861GhPrefixedShLog,
	})

	f.scan()
	detail, ok := f.stepDetail(cdt861Episode, stepClassify, "foreign")
	if !ok {
		t.Fatalf("the prefixed lane failure journaled no classification, got %q", detail)
	}
	if !strings.Contains(detail, "tools/check-chief-ui-mockups-test.sh") {
		t.Errorf("classification = %q, want the failing suite by name (AC4)", detail)
	}
	if strings.Contains(detail, "test-journey-mockups.sh") {
		t.Errorf("classification = %q, want the passing suite named nowhere (AC4)", detail)
	}
}
