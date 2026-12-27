package chief

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// CDT-920 AC6 (driver evidence, item 2): the release-watch episode runs in
// state `new` (repair rows and no claim). Stop accepts it, clears the standing
// question from the reading, and the watch never replays it.
func TestCDT920StopAcceptsNewReleaseWatchEpisodeAndClearsQuestion(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.git.head = strings.Repeat("7", 40)
	f.git.status = " M control-plane/chief/chief.go\n"
	f.scan()

	rs, ok := f.runRow(cdt861Episode)
	if !ok || rs.State != "new" || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want state new with needs_operator", rs)
	}
	if ep := f.episode(); ep == nil || ep.Question == "" {
		t.Fatalf("episode = %+v, want the standing deploy question", ep)
	}

	res, err := f.c.Stop(f.ctx, cdt861Episode)
	if err != nil || res.Halted != run.ReasonOperatorHalt {
		t.Fatalf("Stop new episode = %+v, %v", res, err)
	}
	st := f.episodeState(cdt861Episode)
	if st.Name() != "halted:operator_halt" {
		t.Fatalf("episode state = %s, want halted:operator_halt", st.Name())
	}
	if rs, _ := f.runRow(cdt861Episode); rs.NeedsOperator {
		t.Errorf("stopped episode still serves needs_operator: %+v", rs)
	}
	if ep := f.episode(); ep == nil || ep.Question != "" {
		t.Errorf("stopped episode still serves a question: %+v", ep)
	}

	// A later watch tick neither replays the stopped episode nor asks again.
	repairs := len(st.Repairs)
	f.move(stepTickCDT861)
	rep := f.scan()
	if n := len(f.episodeState(cdt861Episode).Repairs); n != repairs {
		t.Errorf("stopped episode rows = %d, want the stable %d", n, repairs)
	}
	if !strings.Contains(rep.Reason, "stopped") {
		t.Errorf("scan reason = %q, want the stopped episode named", rep.Reason)
	}

	// Stop is idempotent: no second halt row.
	if res, err := f.c.Stop(f.ctx, cdt861Episode); err != nil ||
		res.Halted != run.ReasonOperatorHalt {
		t.Errorf("second Stop = %+v, %v", res, err)
	}
	haltRows := 0
	for _, ev := range eventsOf(t, f.eng, cdt861Episode) {
		if ev.Kind == journal.KindRunHalted {
			haltRows++
		}
	}
	if haltRows != 1 {
		t.Errorf("halt rows = %d, want one", haltRows)
	}
}

// CDT-920 AC6 (driver evidence, item 2): a deploy resume the record refused is
// answered once the run runs anyway — the refused condition clears, the
// question closes, and the completed deploy closes its episode.
func TestCDT920RefusedDeployResumeClearsWhenTheRunRuns(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	ag := f.nodeAgent.(*actionsAgent)
	ag.mu.Lock()
	ag.errs = map[string]error{"CDT-870": errors.New("admission grant refused")}
	ag.mu.Unlock()

	f.scan() // the pre-restart half: suspend, intent, detached spawn
	f.reboot()
	f.scan() // the post-deploy half: version check, refused resume, question
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "blocked:"+blockResume); n != 1 {
		t.Fatalf("blocked:resume rows = %d, want one", n)
	}
	if n := f.stepKeyCount(cdt861Episode, stepResume, resumeRefusedKey+"CDT-870"); n != 1 {
		t.Fatalf("refused resume rows = %d, want one", n)
	}
	if rs, ok := f.runRow(cdt861Episode); !ok || !rs.NeedsOperator {
		t.Fatalf("episode row = %+v, want the standing resume question", rs)
	}
	if got := f.stateOf("CDT-870"); got != "suspended" {
		t.Fatalf("run CDT-870 = %s, want it still parked", got)
	}

	// The run comes back anyway: a later tick, or the takeover re-spawn.
	ag.mu.Lock()
	ag.errs = nil
	ag.mu.Unlock()
	if _, err := f.c.Resume(f.ctx, "CDT-870"); err != nil {
		t.Fatalf("Resume CDT-870: %v", err)
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Fatalf("run CDT-870 = %s, want running", got)
	}

	f.move(stepTickCDT861)
	f.scan()
	if n := f.stepKeyCount(cdt861Episode, stepResume, resumeRowKey+"CDT-870"); n != 1 {
		t.Fatalf("resumed rows = %d, want one for the running run", n)
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, "unblocked:"+blockResume); n != 1 {
		t.Fatalf("unblocked:resume rows = %d, want one", n)
	}
	if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); open {
		t.Fatal("the refused-resume question stayed open after the run ran")
	}
	if rs, _ := f.runRow(cdt861Episode); rs.NeedsOperator {
		t.Fatalf("episode still serves needs_operator: %+v", rs)
	}

	// The completed deploy closes its episode once the resumed run moves.
	f.move(30 * time.Second)
	f.progress("CDT-870")
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepClear, "complete"); !ok {
		t.Fatalf("the episode carried no clear row: %+v", f.stepsOf(cdt861Episode))
	}
	if got := f.episodeState(cdt861Episode).Name(); got != "completed" {
		t.Fatalf("episode state = %s, want completed", got)
	}
}

// CDT-920 AC2/AC6: a suspended attempt the resume skipped behind a newer live
// attempt is answered by its skip row. It stays parked by design and never
// blocks the episode's close.
func TestCDT920SkippedSuspendedAttemptDoesNotBlockEpisodeClose(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	cdt920SeedParked(t, f.eng, "CDT-870-r3", "CDT-870", "sess-r3")

	f.scan() // the pre-restart half: suspend CDT-870, detached spawn
	f.reboot()
	f.scan() // the post-deploy half: skip the older attempt, resume r3
	if n := f.stepKeyCount(cdt861Episode, stepResume, resumeSkippedKey+"CDT-870"); n != 1 {
		t.Fatalf("skip rows = %d, want one for the older suspended attempt", n)
	}
	if got := f.stateOf("CDT-870-r3"); got != "running" {
		t.Fatalf("newer attempt = %s, want running", got)
	}
	if got := f.stateOf("CDT-870"); got != "suspended" {
		t.Fatalf("older attempt = %s, want parked by the skip", got)
	}

	f.move(30 * time.Second)
	f.progress("CDT-870-r3")
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepClear, "complete"); !ok {
		t.Fatalf("the skipped older attempt blocked the episode close: %+v",
			f.stepsOf(cdt861Episode))
	}
	if got := f.episodeState(cdt861Episode).Name(); got != "completed" {
		t.Fatalf("episode state = %s, want completed", got)
	}
}

// CDT-920 AC6: a deploy that already recorded its spawn still folds its
// post-deploy half and clears a standing block row once the condition answers.
// The episode never stalls on a block whose question is no longer open.
func TestCDT920StandingDeployBlockWithRecordedSpawnStillFoldsAndClears(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.scan() // the pre-restart half: suspend, intent, detached spawn
	f.seedRows(cdt861Row{step: stepDeploy, outcome: deployBlockedOutcome,
		key: deployBlockedKey + ":" + blockResume})
	f.reboot()
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepVersionCheck, "ok"); !ok {
		t.Fatalf("the standing block stopped the post-deploy fold: %+v",
			f.stepsOf(cdt861Episode))
	}
	if n := f.stepKeyCount(cdt861Episode, stepResume, resumeRowKey+"CDT-870"); n != 1 {
		t.Fatalf("resume rows = %d, want one for the parked run", n)
	}
	if n := f.stepKeyCount(cdt861Episode, stepDeploy, deployUnblockedKey+":"+blockResume); n != 1 {
		t.Fatalf("unblocked:resume rows = %d, want one", n)
	}
	if _, open := releaseQuestionOf(f.stepsOf(cdt861Episode)); open {
		t.Fatal("a standing deploy block stayed open after the deploy completed")
	}
	f.move(30 * time.Second)
	f.progress("CDT-870")
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepClear, "complete"); !ok {
		t.Fatalf("the episode carried no clear row: %+v", f.stepsOf(cdt861Episode))
	}
	if got := f.episodeState(cdt861Episode).Name(); got != "completed" {
		t.Fatalf("episode state = %s, want completed", got)
	}
}

// CDT-920 AC2: a suspend row that landed after an earlier refusal keeps the run
// in the deploy's suspended set; the refusal row answers only the attempts
// before it.
func TestCDT920SuspendedSetKeepsARunParkedAfterAnEarlierRefusal(t *testing.T) {
	steps := []ReleaseStep{
		{Step: stepDeploy, Outcome: deploySuspendIntentOutcome,
			KeyDetail: deploySuspendIntentKey + "CDT-845-r2", Seq: 10},
		{Step: stepDeploy, Outcome: deployRefusedOutcome,
			KeyDetail: deploySuspendRefusedKey + "CDT-845-r2", Seq: 11},
		{Step: stepDeploy, Outcome: deploySuspendOutcome,
			KeyDetail: deploySuspendKey + "CDT-845-r2", Seq: 20},
		{Step: stepDeploy, Outcome: deploySuspendIntentOutcome,
			KeyDetail: deploySuspendIntentKey + "CDT-870", Seq: 21},
		{Step: stepDeploy, Outcome: deployRefusedOutcome,
			KeyDetail: deploySuspendRefusedKey + "CDT-870", Seq: 22},
	}
	got := suspendedRunIDs(steps)
	if len(got) != 1 || got[0] != "CDT-845-r2" {
		t.Fatalf("suspended set = %v, want [CDT-845-r2]", got)
	}
}
