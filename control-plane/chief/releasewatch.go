package chief

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// modulePathSegment is the repo-relative root a CI log's package path and
// absolute checkout path both cut back to (deriveFailedTest, repoRelPath).
const modulePathSegment = "control-plane/"

// The post-release watch (SPEC-063 ### CDT-861): the pass that, after a release
// tag lands on origin/master, watches CI for the release commit, reruns a
// cancelled job once, classifies a failed test against the release diff, checks
// release hygiene, updates the plugin, and deploys chiefd itself. Every step is
// one `repair` journal row on a dedicated episode run id — the closed event-kind
// set is unchanged, no schema bump, and a restarted chiefd folds the whole
// episode from the journal. Nothing here is process memory.
//
// The episode identity is the release, not a ticket: a shipped ticket's run is
// terminal and replay refuses any row after terminal except slot.release, so the
// episode rides its own run id (`postrelease:<version>`) and the ticket's own
// history stays untouched. Every step carries an idempotency key over the release
// SHA, the step, and the detail (a run id, a job id, an attempt), so a watch tick
// and a chiefd restart never repeat a journaled step, an external action, or a
// page.

// ReleaseTargetPrefix opens the `target` of every post-release step row, so an
// episode row is one prefix test away from every other repair row the journal
// carries — the recovery ladder's `recovery:` prefix is the precedent.
const ReleaseTargetPrefix = "postrelease:"

// releaseEpisodeRunID is the episode's run id: one release is one episode, and
// the version names it.
func releaseEpisodeRunID(version string) string {
	return ReleaseTargetPrefix + tagVersion(version)
}

// releaseKey names one step of one release: the key AppendChecked makes
// idempotent. The detail is the step's own identity — a run database id, a job
// database id, a plugin attempt, a suspended run — and the empty detail is the
// step with no sub-identity.
func releaseKey(sha, step, detail string) string {
	key := ReleaseTargetPrefix + sha + ":" + step
	if detail != "" {
		key += ":" + detail
	}
	return key
}

// The closed post-release step set, in the order the pass walks it. Every name
// is a journaled step and a UI word (SPEC-063 ### CDT-861 AC8): the page words
// every one of them, and the closed-map test pins the pair.
const (
	stepEpisode        = "episode"
	stepCI             = "ci"
	stepRerun          = "rerun"
	stepClassify       = "classify"
	stepHygiene        = "hygiene"
	stepPlugin         = "plugin"
	stepDeploy         = "deploy"
	stepVersionCheck   = "version_check"
	stepResume         = "resume"
	stepLiveness       = "liveness"
	stepClear          = "clear"
	stepSupersede      = "supersede"
	stepWaitingRelease = "waiting_release"
)

// The deploy row sub-identities the fold reads. A block row carries its
// condition (`blocked:checkout`), and the row that clears it carries the same
// name under `unblocked:` — the pair the standing question is closed by (AC8).
// The per-run families — the suspend intent, park, and refusal, the resume and
// its refusal, and the liveness moved, stalled, and stayed-suspended verdicts —
// are keyed stably by (condition, run id), never per tick (CDT-861 round 4): a
// standing deploy question appends no repeat row of these families, because the
// idempotency key answers the same seq for the same pair forever.
const (
	deployBlockedKey        = "blocked"
	deployUnblockedKey      = "unblocked"
	deployIntentKey         = "intent"
	deploySpawnKey          = "spawned"
	deployToolsKey          = "tools"
	deployExternalKey       = "external"
	deployExitKey           = "exit"
	deploySuspendKey        = "suspend:"
	deploySuspendIntentKey  = "suspend-intent:"
	deploySuspendRefusedKey = "suspend-refused:"
	resumeRowKey            = "resumed:"
	resumeRefusedKey        = "resume-refused:"
	resumeSkippedKey        = "resume-skipped:"
	livenessMovedKey        = "moved:"
	livenessStalledKey      = "stalled:"
	livenessRefusedKey      = "stayed-suspended:"
)

// The deploy outcomes the fold reads: the spawn act and its refusal, the suspend
// intent that precedes the verb, and the CDT-908 readings — the tool preflight
// that answers it, the deploy the watch did not spawn, and the child's exit code.
const (
	deploySpawnOutcome         = "spawned"
	deploySpawnFailedOutcome   = "failed"
	deploySuspendOutcome       = "suspended"
	deploySuspendIntentOutcome = "suspend-intent"
	deployResumeOutcome        = "resumed"
	deployMovedOutcome         = "moved"
	deployUnblockedOutcome     = "unblocked"
	deployToolsOutcome         = "tools"
	deployExternalOutcome      = "external"
	deployExitOutcome          = "exit"
	deployCheckoutOutcome      = "checkout"
	deployFastForwardOutcome   = "fast-forwarded"
	deployWaitingOutcome       = "waiting_version"
	deployBlockedOutcome       = "blocked"
	deployRefusedOutcome       = "refused"
	deployIntentOutcome        = "intent"
)

// DeployOutcomes is the closed set of outcomes the deploy step journals, in the
// order the leg walks them (SPEC-063 ### CDT-908 AC6): every new deploy reading
// rides the closed `repair` kind and the closed `deploy` step, and the Chief UI's
// outcome word map pairs this list exactly — the web_test pin.
var DeployOutcomes = []string{
	deployToolsOutcome, deployCheckoutOutcome, deployFastForwardOutcome,
	deploySuspendIntentOutcome, deploySuspendOutcome, deployRefusedOutcome,
	deployIntentOutcome, deploySpawnOutcome, deploySpawnFailedOutcome,
	deployExternalOutcome, deployWaitingOutcome, deployExitOutcome,
	deployBlockedOutcome, deployUnblockedOutcome,
}

// The deploy blocking conditions (AC7, AC8, ### CDT-908 AC4): each names the
// check the replay re-runs under the standing question, and the row that answers
// it.
const (
	blockCheckout = "checkout"
	blockSpawn    = "spawn"
	blockSuspend  = "suspend"
	blockVersion  = "version"
	blockResume   = "resume"
	blockLiveness = "liveness"
	blockTools    = "tools"
	blockChild    = "child"
)

// ReleaseSteps is the closed post-release step set, in walk order.
var ReleaseSteps = []string{
	stepEpisode, stepCI, stepRerun, stepClassify, stepHygiene, stepPlugin,
	stepDeploy, stepVersionCheck, stepResume, stepLiveness, stepQuestion,
	stepClear, stepSupersede, stepWaitingRelease,
}

// The named bounds of the pass (SPEC-063 ### CDT-861 AC3, AC6, AC7). Each has a
// Chief seam of the same name so a test pins the boundary without sleeping.
const (
	// DefaultReleaseWatchInterval is the pass's cadence: a release watch is
	// minutes-long work, so it runs far less often than the 5 s halt cadence.
	DefaultReleaseWatchInterval = 30 * time.Second
	// DefaultPluginUpdateTries is AC6's ceiling: three plugin-update attempts
	// in total, every one of them journaled.
	DefaultPluginUpdateTries = 3
	// DefaultDeployLiveness is AC7's bound: a resumed run's last_output_ts must
	// move within three minutes of the deploy.
	DefaultDeployLiveness = 3 * time.Minute
	// deployStartBound is SPEC-063 ### CDT-908 AC4's bound: the reads that decide
	// whether a deploy child can start at all — the tool resolution and the
	// checkout — are bounded so a deploy that cannot start asks its question
	// inside one minute, never at the setup child's 900 s bound.
	deployStartBound = 60 * time.Second
)

// releaseTicketRE is the ticket token a release-fold subject carries
// (CDT-893, SPEC-063): the tracker id in its own words, so the episode names the
// tickets the release shipped.
var releaseTicketRE = regexp.MustCompile(`\b[A-Z][A-Z0-9]+-\d+\b`)

// ReleaseEpisode is the served reading of one post-release episode: the release
// it watches, the tickets its subject names, its journaled steps oldest first,
// and the operator question that stands open.
type ReleaseEpisode struct {
	Version string        `json:"version"`
	SHA     string        `json:"sha"`
	Tickets []string      `json:"tickets,omitempty"`
	Steps   []ReleaseStep `json:"steps,omitempty"`
	// Question is the open question's own sentence; empty when none stands.
	Question string `json:"operator_question,omitempty"`
	// Superseded is the newer release's reading: an episode a newer release
	// journaled over asks nothing of the operator.
	Superseded bool `json:"superseded,omitempty"`
}

// ReleaseStep is one journaled post-release step: the served reading of one
// `repair` row of the post-release family.
type ReleaseStep struct {
	Step    string `json:"step"`
	Episode string `json:"episode,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// KeyDetail is the step's idempotency sub-identity as the row carried it —
	// the run id of a rerun, the job id of a classification, the attempt number
	// of a plugin try, the run id of a suspend. The fold reads the step's
	// identity off this field, so a step the record carries is refused exactly.
	KeyDetail string `json:"key_detail,omitempty"`
	TS        string `json:"ts"`
	Seq       int64  `json:"seq"`
}

// releaseObservation is the step inside the row's Observation field: the release
// the step belongs to, the step, its outcome, and the detail the operator reads.
// The release identity travels in the row so the record names the episode the
// step walked with no session read.
type releaseObservation struct {
	Version string   `json:"version"`
	SHA     string   `json:"sha"`
	Tickets []string `json:"tickets,omitempty"`
	Step    string   `json:"step"`
	Outcome string   `json:"outcome,omitempty"`
	Detail  string   `json:"detail,omitempty"`
	// Key is the step's idempotency sub-identity, carried in the row so the
	// fold reads the step's identity off the record.
	Key string `json:"key,omitempty"`
}

// ReleaseStepRequest is one step a pass wants to take.
type ReleaseStepRequest struct {
	Episode releaseRef
	Step    string
	Outcome string
	Detail  string
	// KeyDetail is the step's idempotency sub-identity: the run id of a rerun,
	// the job id of a classification, the attempt number of a plugin try, the
	// run id of a suspend. Empty is the step with no sub-identity.
	KeyDetail string
}

// releaseRef is one resolved release: the tag's version, the full commit SHA the
// tag stands on, and the ticket tokens the commit's subject names.
type releaseRef struct {
	Version string
	SHA     string
	Tickets []string
}

// The plain reasons the tag lookup finds no release (SPEC-063 ### CDT-906 AC2).
// The watch records one of them on every pass that resolves no release, so a
// watch that finds nothing says why instead of falling silent.
const (
	reasonNoVersionCommit = "no version-bearing commit on " + originMasterRefPath
	reasonUnreadableRoot  = "the record root is unreadable, so the release is unreadable"
)

// newestRelease resolves the newest release tag `vX.Y.Z` whose commit stands on
// origin/master (AC1). The master log of the remote-tracking ref is the newest-
// first list, and a release only stands when the local tag `refs/tags/vX.Y.Z`
// peels to that very commit (SPEC-063 ### CDT-906 AC1) — every read is offline,
// the finished close's rule (SPEC-044 ### CDT-859 AC3a). No tag, no
// origin/master, a git refusal, and a timeout are all no release: the pass runs
// nothing on a release it cannot read, and the reason it read is the second
// answer, so the pass's report names it (AC2).
func (c *Chief) newestRelease(ctx context.Context) (releaseRef, string, bool) {
	root, err := c.mroot()
	if err != nil {
		return releaseRef{}, reasonUnreadableRoot, false
	}
	callCtx, cancel := context.WithTimeout(ctx, masterCommitTimeout)
	log, err := c.masterLogOf(callCtx, root, originMasterRefPath)
	cancel()
	if err != nil {
		return releaseRef{}, fmt.Sprintf("the git read of %s is unreadable: %v",
			originMasterRefPath, err), false
	}
	reason := reasonNoVersionCommit
	for _, cm := range log {
		version := masterVersionRE.FindString(cm.Subject)
		if version == "" || cm.SHA == "" {
			continue
		}
		tagCtx, tagCancel := context.WithTimeout(ctx, masterCommitTimeout)
		_, why, ok := c.localTagOnMaster(tagCtx, root, version, cm.SHA)
		tagCancel()
		if ok {
			return releaseRef{
				Version: version,
				SHA:     cm.SHA,
				Tickets: releaseTickets(cm.Subject),
			}, "", true
		}
		// The newest version-bearing commit's own refusal is the report's
		// reason; an older release that failed the same way says nothing new.
		if reason == reasonNoVersionCommit {
			reason = why
		}
	}
	return releaseRef{}, reason, false
}

// releaseTickets answers the tracker tokens a release subject names, in the
// order they appear, deduped.
func releaseTickets(subject string) []string {
	var out []string
	seen := map[string]bool{}
	for _, tok := range releaseTicketRE.FindAllString(subject, -1) {
		if seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

// changedPaths reads the release commit's full changed-path list
// (`git diff-tree --no-commit-id --name-only -r <sha>`). The full list is the
// hygiene and classification input: `--stat` abbreviates long paths, and an
// abbreviated path is a path the predicate cannot read (SPEC-063 Scope notes).
// An unreadable list is an error, never the empty list: a leg that cannot read
// the diff cannot call a failure foreign, and hygiene cannot call a release clean.
func (c *Chief) changedPaths(ctx context.Context, sha string) ([]string, error) {
	if strings.TrimSpace(sha) == "" {
		return nil, fmt.Errorf("chief: the release commit is empty, so its diff is unreadable")
	}
	root, err := c.mroot()
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, masterCommitTimeout)
	defer cancel()
	out, err := c.gitRun(callCtx, root,
		"diff-tree", "--no-commit-id", "--name-only", "-r", sha)
	if err != nil {
		return nil, fmt.Errorf("chief: git diff-tree %s: %w", shortSHA(sha), err)
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		paths = append(paths, line)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("chief: the release commit %s names no changed path",
			shortSHA(sha))
	}
	return paths, nil
}

// releaseRowsOf decodes one episode's post-release rows out of its replayed
// state, oldest first: the one decode every reader of the episode rides. A repair
// row whose observation is not the post-release shape is not a step and is
// skipped — the fold fails closed and invents no step.
type releaseRow struct {
	obs releaseObservation
	TS  string
	Seq int64
}

// step is the served reading of one post-release row.
func (r releaseRow) step() ReleaseStep {
	return ReleaseStep{
		Step:      r.obs.Step,
		Episode:   r.obs.Version,
		Outcome:   r.obs.Outcome,
		Detail:    r.obs.Detail,
		KeyDetail: r.obs.Key,
		TS:        r.TS,
		Seq:       r.Seq,
	}
}

func releaseRowsOf(st *journal.State) []releaseRow {
	rows := repairRowsOf(st, ReleaseTargetPrefix,
		func(o releaseObservation) bool { return o.Step != "" })
	out := make([]releaseRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, releaseRow{obs: r.Observation, TS: r.TS, Seq: r.Seq})
	}
	return out
}

// releaseStepsOf folds one episode's post-release step rows out of its replayed
// state, oldest first.
func releaseStepsOf(st *journal.State) []ReleaseStep {
	rows := releaseRowsOf(st)
	if len(rows) == 0 {
		return nil
	}
	out := make([]ReleaseStep, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.step())
	}
	return out
}

// releaseHasStep reports whether the episode already ran one step with one
// sub-identity. The match is the row's own carried key, exact: a step the record
// carries costs no action and no second page (AC1).
func releaseHasStep(steps []ReleaseStep, step, keyDetail string) bool {
	for _, s := range steps {
		if s.Step != step {
			continue
		}
		if keyDetail == "" || s.KeyDetail == keyDetail {
			return true
		}
	}
	return false
}

// releaseNewestStep answers the newest row of one step, and whether the episode
// carries one.
func releaseNewestStep(steps []ReleaseStep, step string) (ReleaseStep, bool) {
	best, found := ReleaseStep{}, false
	for _, s := range steps {
		if s.Step == step && (!found || s.Seq > best.Seq) {
			best, found = s, true
		}
	}
	return best, found
}

// releaseClearingOutcomes are the outcomes that mean a step's own condition
// cleared: the CI that answered after a failure was reported (green, and the
// green-with-foreign-jobs reading that names what it saw), the deploy that
// answered, a run that moved. A journaled clearing row of the same step, newer
// than the question that asked, is the record's word that the condition is over.
var releaseClearingOutcomes = map[string]bool{
	"green": true, "green_foreign": true, "clean": true, "verified": true,
	"foreign": true, "resumed": true, "moved": true, "ok": true, "complete": true,
}

// releaseClearingStep names the step whose clearing row ends a question asked
// about a step that has no clearing outcome of its own: a CI classification and
// a rerun are ended by the CI going green, a version check and a resume by a
// resumed run moving; a plugin block clears on its own `plugin/verified` row.
var releaseClearingStep = map[string]string{
	stepClassify:     stepCI,
	stepRerun:        stepCI,
	stepVersionCheck: stepLiveness,
	stepResume:       stepLiveness,
}

// deployConditionClearing names, per deploy blocking condition, the row the
// replay journals when it answers it. A deploy question is closed by its OWN
// condition — the checkout ask by the checkout, the spawn ask by the spawn, the
// served-identity ask by `version_check/ok`, the parked-run ask by the resume,
// the stalled-run ask by the move — so a newer reading of a condition the
// question never asked about never closes it (AC8).
var deployConditionClearing = map[string]struct {
	step     string
	outcomes []string
}{
	blockCheckout: {stepDeploy, []string{deployCheckoutOutcome,
		deployFastForwardOutcome}},
	blockSpawn:    {stepDeploy, []string{deploySpawnOutcome}},
	blockSuspend:  {stepDeploy, []string{deploySpawnOutcome}},
	blockVersion:  {stepVersionCheck, []string{"ok"}},
	blockResume:   {stepResume, []string{deployResumeOutcome}},
	blockLiveness: {stepLiveness, []string{deployMovedOutcome}},
	// CDT-908 AC4: the tool ask is answered by the preflight that passes; AC2:
	// a child that failed is answered by the release identity landing, which is
	// the only proof a re-run of setup.sh outside the watch installed it.
	blockTools: {stepDeploy, []string{deployToolsOutcome}},
	blockChild: {stepVersionCheck, []string{"ok"}},
}

// releaseQuestionClearing names the row that ends one question: the step to read
// and the outcomes that answer it. A nil outcome list is the generic rule — any
// clearing outcome of that step.
func releaseQuestionClearing(q ReleaseStep) (string, []string) {
	if q.Outcome == stepDeploy {
		if c, ok := deployConditionClearing[deployConditionOf(q.KeyDetail)]; ok {
			return c.step, c.outcomes
		}
	}
	step := q.Outcome
	if s, ok := releaseClearingStep[step]; ok {
		step = s
	}
	return step, nil
}

// releaseQuestionOf is the episode's open operator question (AC8): the newest
// question row. The clearing rule is the recovery ladder's shape: a newer row of
// the step that clears the asked condition, with a clearing outcome, ends the
// question, and a newer release supersedes the whole episode.
func releaseQuestionOf(steps []ReleaseStep) (ReleaseStep, bool) {
	question, best := ReleaseStep{}, int64(0)
	for _, s := range steps {
		if s.Step != stepQuestion || s.Seq <= best {
			continue
		}
		question, best = s, s.Seq
	}
	if best == 0 {
		return ReleaseStep{}, false
	}
	clearStep, clearOutcomes := releaseQuestionClearing(question)
	for _, s := range steps {
		if s.Seq <= question.Seq || s.Step != clearStep {
			continue
		}
		if clearOutcomes == nil {
			if releaseClearingOutcomes[s.Outcome] {
				return ReleaseStep{}, false
			}
			continue
		}
		for _, o := range clearOutcomes {
			if s.Outcome == o {
				return ReleaseStep{}, false
			}
		}
	}
	if _, superseded := releaseNewestStep(steps, stepSupersede); superseded {
		return ReleaseStep{}, false
	}
	return question, true
}

// releaseEpisodeStopped reports the release-watch episode the operator stopped
// (CDT-920 AC6): the run is halted:operator_halt. A stopped episode serves no
// open question, and the watch never walks its legs again.
func releaseEpisodeStopped(st *journal.State) bool {
	return st != nil && st.Status == journal.StatusHalted && st.Halt != nil &&
		st.Halt.Reason == journal.ReasonOperatorHalt
}

// releaseStateOf keeps a replay-failing release episode readable for the watch;
// ordinary runs retain the fail-closed stateOf reading.
func (c *Chief) releaseStateOf(ctx context.Context, runID string) *journal.State {
	if st := c.stateOf(ctx, runID); st != nil {
		return st
	}
	raw, _ := run.New(c.eng, runID).RawState(ctx)
	if raw == nil || raw.EventCount == 0 {
		return nil
	}
	return raw
}

// releaseEpisodeOf is the one fold every reader of the post-release readings
// calls — the board row, the run detail, the full-read fallback — so all three
// answer the same release, tickets, steps, and open question off the same
// replayed state. The release identity is the first row that carries one, read on
// the same walk that builds the step list. nil is a run the record carries no
// episode for.
func releaseEpisodeOf(st *journal.State) *ReleaseEpisode {
	rows := releaseRowsOf(st)
	if len(rows) == 0 {
		return nil
	}
	steps := make([]ReleaseStep, 0, len(rows))
	var first releaseObservation
	for _, r := range rows {
		steps = append(steps, r.step())
		if first.Version == "" && r.obs.Version != "" {
			first = r.obs
		}
	}
	ep := &ReleaseEpisode{
		Version: first.Version,
		SHA:     first.SHA,
		Tickets: first.Tickets,
		Steps:   steps,
	}
	if _, ok := releaseNewestStep(steps, stepSupersede); ok {
		ep.Superseded = true
	}
	if q, ok := releaseQuestionOf(steps); ok && !releaseEpisodeStopped(st) {
		ep.Question = q.Detail
	}
	return ep
}

// journalReleaseStep writes one post-release step row (AC1, AC8): the `repair`
// kind, the target naming the step, the observation naming the release, the
// step, and its outcome. AppendChecked is the legality gate and the idempotency
// gate — the same key answers the same seq on every later tick and every boot.
func (c *Chief) journalReleaseStep(ctx context.Context, req ReleaseStepRequest) (
	int64, bool, error) {
	return c.journalStepRow(ctx, releaseEpisodeRunID(req.Episode.Version),
		ReleaseTargetPrefix+req.Step,
		"the post-release watch ran "+req.Step+" (SPEC-063 ### CDT-861)",
		releaseKey(req.Episode.SHA, req.Step, req.KeyDetail),
		releaseObservation{
			Version: req.Episode.Version, SHA: req.Episode.SHA,
			Tickets: req.Episode.Tickets,
			Step:    req.Step, Outcome: req.Outcome, Detail: req.Detail,
			Key: req.KeyDetail,
		})
}

// advanceReleaseStep is a leg's whole step: refuse the step the record already
// carries, perform the caller's action, and journal what it answered. The action
// runs between the two, so the row's outcome is the act's answer and a step the
// record already carries costs no action.
func (c *Chief) advanceReleaseStep(ctx context.Context, steps []ReleaseStep,
	req ReleaseStepRequest, act func() (outcome string, detail string)) (
	step ReleaseStep, landed bool, reason string, err error) {
	if releaseHasStep(steps, req.Step, req.KeyDetail) {
		return ReleaseStep{}, false, fmt.Sprintf("the episode already ran %s for %s",
			req.Step, orNone(req.KeyDetail)), nil
	}
	// The action answers the outcome; an empty detail keeps the step's own
	// sentence, so a step that ran answers what it ran (AC8). The fold is the
	// recovery ladder's own (recovery.go).
	req.Outcome, req.Detail = foldStepAnswer(req.Outcome, req.Detail, act)
	seq, _, err := c.journalReleaseStep(ctx, req)
	if err != nil {
		return ReleaseStep{}, false, "", err
	}
	return ReleaseStep{
		Step: req.Step, Episode: req.Episode.Version, Outcome: req.Outcome,
		Detail: req.Detail, KeyDetail: req.KeyDetail,
		TS:  journal.FormatTS(c.now()),
		Seq: seq,
	}, true, "", nil
}

// askReleaseOperator lands the episode's question row (AC4–AC8): one `question`
// row whose detail is the sentence the operator reads and whose outcome names the
// step whose condition cleared it — the pair the fold reads to close the question
// when that step later answers clean. A question that stands open is asked once;
// a condition that returns after its question cleared asks again.
func (c *Chief) askReleaseOperator(ctx context.Context, ep releaseRef,
	step, cond, text string) (int64, bool, error) {
	steps := releaseStepsOf(c.releaseStateOf(ctx, releaseEpisodeRunID(ep.Version)))
	if _, open := releaseQuestionOf(steps); open {
		// One standing question per episode: the newest ask is the operator's
		// reading, and a second ask of the same condition is the same page.
		return 0, false, nil
	}
	req := ReleaseStepRequest{Episode: ep, Step: stepQuestion, Outcome: step,
		Detail:    text,
		KeyDetail: questionKeyOf(step, cond, questionAsksOf(steps, step, cond)+1)}
	seq, _, err := c.journalReleaseStep(ctx, req)
	if err != nil {
		return 0, false, err
	}
	return seq, true, nil
}

// questionKeyOf is one ask's sub-identity: the step that asked, the condition it
// asked about when the step's condition has a name, and the count of that pair's
// asks.
func questionKeyOf(step, cond string, n int) string {
	key := step
	if cond != "" {
		key += ":" + cond
	}
	return fmt.Sprintf("%s#%d", key, n)
}

// questionAsksOf counts the question rows one step has already asked about one
// condition, so a condition that returns after its question cleared asks under
// its own key and pages again (AC8).
func questionAsksOf(steps []ReleaseStep, step, cond string) int {
	n := 0
	for _, s := range steps {
		if s.Step == stepQuestion && s.Outcome == step &&
			deployConditionOf(s.KeyDetail) == cond {
			n++
		}
	}
	return n
}

// takeStep is a leg's one static step: journal the row the record does not carry
// and collect it into the leg's list. `landed` is false for the step the record
// already ran, so a tick repeats nothing (AC1).
func (c *Chief) takeStep(ctx context.Context, steps []ReleaseStep,
	out *[]ReleaseStep, req ReleaseStepRequest) (bool, error) {
	st, landed, _, err := c.advanceReleaseStep(ctx, steps, req, nil)
	if err != nil {
		return false, err
	}
	if landed && out != nil {
		*out = append(*out, st)
	}
	return landed, nil
}

// askAndPage lands one blocking condition (AC4–AC8): the episode's question row
// and the page the phone channel answers once. A condition that already has a
// standing question asks nothing and pages nothing.
func (c *Chief) askAndPage(ctx context.Context, ep releaseRef,
	step, cond, detail string) (ReleaseStep, error) {
	q, asked, err := c.askReleaseOperator(ctx, ep, step, cond, detail)
	if err != nil || !asked {
		return ReleaseStep{}, err
	}
	st := ReleaseStep{Step: stepQuestion, Episode: ep.Version, Outcome: step,
		Detail: detail, TS: journal.FormatTS(c.now()), Seq: q}
	return st, c.pageReleaseQuestion(ctx, ep, q, detail)
}

// pageReleaseQuestion pages the episode's open question once through the phone
// channel (AC8). The record is the phone-channel record (record-ownership.md
// row 15), keyed by the episode run id and the question row's seq, so a watch
// tick and a chiefd restart page a question never more than once.
//
// The pair lands through the halt page scan's writer (appendNotifyPair): one
// append for the intent and the outcome, so the read model's page memo rolls
// over it, and the delivered check reads the record through that memo — an
// unchanged record costs no read of it (SPEC-062 ### CDT-897 AC1/AC2).
func (c *Chief) pageReleaseQuestion(ctx context.Context, ep releaseRef,
	seq int64, text string) error {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	key := notifyKey{RunID: releaseEpisodeRunID(ep.Version), Seq: seq}
	// The phone channel's gate (SPEC-064 AC1/AC6): an off channel appends
	// nothing for the question, and a broken one reports once and pages
	// nothing. The journal's question row is the record the operator reads.
	if !c.phoneOpen() {
		return nil
	}
	delivered, err := c.deliveredKeysMemoized()
	if err != nil {
		return err
	}
	if delivered[key] {
		return nil
	}
	intent := notifyRecord{
		Kind: "intent", RunID: key.RunID, HaltSeq: seq, Reason: stepQuestion,
	}
	pageErr := ""
	if err := c.phone.Page(ctx, key.RunID,
		fmt.Sprintf("release %s needs the operator: %s", ep.Version, text)); err != nil {
		pageErr = err.Error()
		c.notePhonePageFailure(err)
	}
	return c.appendNotifyPair(intent, notifyRecord{
		Kind: "outcome", RunID: key.RunID, HaltSeq: seq,
		Delivered: pageErr == "", Error: pageErr,
	})
}

// ReleaseReport is one post-release watch pass: the release it watched, the
// episode it opened, and the steps it journaled.
type ReleaseReport struct {
	RunID   string        `json:"run_id"`
	Release releaseRef    `json:"release"`
	Steps   []ReleaseStep `json:"steps,omitempty"`
	Reason  string        `json:"reason,omitempty"`
}

// ReleaseWatchReport is the last post-release watch pass, kept in Chief and
// served by GET /v1/version under `release_watch` (SPEC-063 ### CDT-906 AC2):
// the release the pass found (version and SHA) or the plain reason it found
// none, any error the pass returned, and the pass's stamp. A watch that finds
// nothing is visible in it, so a silent watch is a failed AC.
type ReleaseWatchReport struct {
	Found   bool   `json:"found"`
	Version string `json:"version,omitempty"`
	SHA     string `json:"sha,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Error   string `json:"error,omitempty"`
	TS      string `json:"ts"`
}

// reasonNoWatchPass is the served reading before the first pass has run.
const reasonNoWatchPass = "the post-release watch has run no pass yet"

// LastReleaseWatch answers the last post-release watch pass's report
// (SPEC-063 ### CDT-906 AC2). No pass has run is the honest empty reading, never
// a fabricated one.
func (c *Chief) LastReleaseWatch() ReleaseWatchReport {
	c.releaseMu.Lock()
	defer c.releaseMu.Unlock()
	if c.lastReleaseWatch.TS == "" {
		return ReleaseWatchReport{Reason: reasonNoWatchPass}
	}
	return c.lastReleaseWatch
}

// recordReleaseWatch keeps one pass's report as Chief's last reading. Every pass
// lands here — the found pass, the pass that found no release, and the pass that
// returned an error — so no watch-pass error is discarded unrecorded (AC2).
func (c *Chief) recordReleaseWatch(rep ReleaseReport, passErr error) {
	rec := ReleaseWatchReport{
		Found:   rep.Release.Version != "",
		Version: rep.Release.Version,
		SHA:     rep.Release.SHA,
		Reason:  rep.Reason,
		TS:      journal.FormatTS(c.now()),
	}
	if rec.Found && rec.Reason == "" {
		rec.Reason = fmt.Sprintf("release %s stands on %s", rec.Version,
			originMasterRefPath)
	}
	if !rec.Found && rec.Reason == "" {
		rec.Reason = reasonNoVersionCommit
	}
	if passErr != nil {
		rec.Error = passErr.Error()
	}
	c.releaseMu.Lock()
	defer c.releaseMu.Unlock()
	c.lastReleaseWatch = rec
}

// releaseWatchDue reports whether the pass's bounded cadence has come round
// (SPEC-063 ### CDT-861 AC1). The bound is process memory — a cost cap on the
// git and gh reads the pass starts — never a record: the episode's durable state
// is the journal, so a chiefd restart simply starts the cadence fresh.
func (c *Chief) releaseWatchDue(now time.Time) bool {
	interval := c.releaseInterval
	if interval <= 0 {
		interval = DefaultReleaseWatchInterval
	}
	c.releaseMu.Lock()
	defer c.releaseMu.Unlock()
	if !c.lastReleaseAt.IsZero() && now.Before(c.lastReleaseAt.Add(interval)) {
		return false
	}
	c.lastReleaseAt = now
	return true
}

// ScanReleaseWatch is the post-release pass (SPEC-063 ### CDT-861 AC1–AC7): the
// bounded walk of one release episode, one journaled step at a time, run on the
// watch cadence. Each leg refuses the step the record already carries, so a tick
// advances the episode by at most the steps the record has not seen, and a
// restarted chiefd resumes the walk from the journal.
//
// Every pass records its report as Chief's last reading on its way out
// (SPEC-063 ### CDT-906 AC2) — the release it found, the reason it found none,
// and any error it returns — so GET /v1/version and the Chief UI always show
// what the watch last read, and no pass is silent.
func (c *Chief) ScanReleaseWatch(ctx context.Context) (ReleaseReport, error) {
	report, err := c.scanReleaseWatchPass(ctx)
	c.recordReleaseWatch(report, err)
	return report, err
}

// scanReleaseWatchPass walks one release episode.
//
// The legs in order: the episode itself, the CI watch (which reruns a cancelled
// job once and classifies a failure against the release diff), the hygiene
// check, the plugin update, and the self-deploy. A blocking condition stops the
// walk: the pass asks the operator and runs no further leg for the episode.
func (c *Chief) scanReleaseWatchPass(ctx context.Context) (ReleaseReport, error) {
	rel, reason, ok := c.newestRelease(ctx)
	if !ok {
		return ReleaseReport{Reason: reason}, nil
	}
	ep := releaseEpisodeRunID(rel.Version)
	st := c.releaseStateOf(ctx, ep)
	steps := releaseStepsOf(st)
	if st != nil && st.Terminal {
		return ReleaseReport{RunID: ep, Release: rel, Steps: steps}, nil
	}
	if releaseEpisodeStopped(st) {
		return ReleaseReport{RunID: ep, Release: rel, Steps: steps,
			Reason: "the operator stopped the release watch for release " + rel.Version}, nil
	}

	// AC1: open the episode once per release SHA.
	if !releaseHasStep(steps, stepEpisode, "") {
		seq, _, err := c.journalReleaseStep(ctx, ReleaseStepRequest{
			Episode: rel, Step: stepEpisode, Outcome: "watching",
			Detail: fmt.Sprintf("release %s at %s", rel.Version, shortSHA(rel.SHA)),
		})
		if err != nil {
			return ReleaseReport{RunID: ep, Release: rel}, err
		}
		steps = append(steps, ReleaseStep{Step: stepEpisode, Outcome: "watching",
			Detail: fmt.Sprintf("release %s at %s", rel.Version, shortSHA(rel.SHA)),
			TS:     journal.FormatTS(c.now()),
			Seq:    seq})
	}

	// AC1: a newer release supersedes an older episode. Every older episode
	// row is a `postrelease:` run the journal carries; the newest release is
	// the only one the pass walks.
	if err := c.supersedeOlderEpisodes(ctx, rel); err != nil {
		return ReleaseReport{RunID: ep, Release: rel}, err
	}
	steps = releaseStepsOf(c.releaseStateOf(ctx, ep))

	// A standing question is the operator's: no leg runs past it. The leg the
	// question names is the condition it asked about, so that leg alone is
	// re-run: the condition re-reads, and a condition that has cleared journals
	// its clearing row — the record's word that the question is over (AC8).
	if q, open := releaseQuestionOf(steps); open {
		asked, blocked, err := c.replayQuestionLeg(ctx, rel, steps, q.Outcome)
		if err != nil {
			return ReleaseReport{RunID: ep, Release: rel, Steps: asked}, err
		}
		steps = append(releaseStepsOf(c.releaseStateOf(ctx, ep)), asked...)
		if _, open := releaseQuestionOf(steps); open {
			if err := c.pageReleaseQuestion(ctx, rel, q.Seq, q.Detail); err != nil {
				return ReleaseReport{RunID: ep, Release: rel}, err
			}
			return ReleaseReport{RunID: ep, Release: rel, Steps: asked,
				Reason: "a question stands open for release " + rel.Version}, nil
		}
		if blocked {
			return ReleaseReport{RunID: ep, Release: rel, Steps: asked}, nil
		}
		steps = releaseStepsOf(c.releaseStateOf(ctx, ep))
	}

	// AC2–AC4: the CI leg.
	ciSteps, blocked, err := c.watchReleaseCI(ctx, rel, steps)
	steps = append(steps, ciSteps...)
	if err != nil || blocked {
		return ReleaseReport{RunID: ep, Release: rel, Steps: ciSteps}, err
	}

	// AC5: hygiene.
	hygieneSteps, blocked, err := c.checkReleaseHygiene(ctx, rel, steps)
	steps = append(steps, hygieneSteps...)
	if err != nil || blocked {
		return ReleaseReport{RunID: ep, Release: rel, Steps: hygieneSteps}, err
	}

	// AC6: the plugin update.
	pluginSteps, blocked, err := c.updateReleasePlugin(ctx, rel, steps)
	steps = append(steps, pluginSteps...)
	if err != nil || blocked {
		return ReleaseReport{RunID: ep, Release: rel, Steps: pluginSteps}, err
	}

	// AC7: the self-deploy.
	deploySteps, err := c.deployRelease(ctx, rel, steps)
	if err != nil {
		return ReleaseReport{RunID: ep, Release: rel,
			Steps: append(steps, deploySteps...)}, err
	}

	// AC8: the record's word that the episode ran every leg to the end.
	steps = c.releaseSteps(ctx, rel)
	if err := c.clearReleaseEpisode(ctx, rel, steps, &deploySteps); err != nil {
		return ReleaseReport{RunID: ep, Release: rel,
			Steps: append(steps, deploySteps...)}, err
	}
	return ReleaseReport{RunID: ep, Release: rel,
		Steps: append(steps, deploySteps...)}, nil
}

// replayQuestionLeg re-runs the one leg a standing question names and nothing
// else: the question asked about that leg's condition, so the watch re-reads
// exactly that, and the leg journals its clearing row when the condition has
// cleared (AC8). The deploy leg re-runs its whole AC7 check under the standing
// question, condition by condition (replayDeployBlock), and the child that
// started is never spawned twice (AC7's one attempt per episode).
func (c *Chief) replayQuestionLeg(ctx context.Context, rel releaseRef,
	steps []ReleaseStep, step string) ([]ReleaseStep, bool, error) {
	switch step {
	case stepCI, stepClassify, stepRerun:
		return c.watchReleaseCI(ctx, rel, steps)
	case stepHygiene:
		return c.checkReleaseHygiene(ctx, rel, steps)
	case stepPlugin:
		return c.updateReleasePlugin(ctx, rel, steps)
	case stepDeploy, stepVersionCheck:
		return c.replayDeployBlock(ctx, rel, steps)
	}
	return nil, true, nil
}

// replayDeployBlock re-reads a standing deploy question's condition by re-running
// the whole leg (AC8): the checkout, the suspend set, the spawn, the served
// identity, the resume, and the liveness. The record's idempotency keys make the
// replay cheap — every step it carries costs no verb, no page, and no second
// spawn of a child that started — and each condition answers with its own row:
// the checkout with `deploy/checkout` or `deploy/fast-forwarded`, the spawn and
// the suspend set with `deploy/spawned`, the served identity with
// `version_check/ok`, the parked run with `resume/resumed`, and a stalled run
// with `liveness/moved`. When the leg runs to the end of the asked condition
// without a new block, the replay journals the condition's clearing row
// (`deploy/unblocked:<cond>`), which is the row `releaseQuestionOf` reads to
// close the question.
func (c *Chief) replayDeployBlock(ctx context.Context, rel releaseRef,
	steps []ReleaseStep) ([]ReleaseStep, bool, error) {
	cond, seq, standing := deployBlockStanding(steps)
	if !standing {
		return nil, true, nil
	}
	if _, err := c.runDeployLeg(ctx, rel); err != nil {
		return nil, true, err
	}
	after := c.releaseSteps(ctx, rel)
	if !deployConditionAnswered(after, cond, seq) {
		// The asked condition has not answered — the leg blocked again, or it is
		// still waiting on the same reading. The block row stands, and the
		// question stands with it.
		return nil, true, nil
	}
	// The asked condition answered. The clearing row is the record's word that the
	// question is over, and it consumes the block row so the same condition can
	// block, ask, and page again if it ever returns (AC8).
	if err := c.journalDeployClear(ctx, rel, after, cond,
		deployClearDetail(cond, rel)); err != nil {
		return nil, true, err
	}
	return nil, false, nil
}

// deployClearDetail is the sentence the clearing row carries: what answered the
// condition the question asked about.
func deployClearDetail(cond string, rel releaseRef) string {
	switch cond {
	case blockCheckout:
		return "the build checkout stands at the release commit " + shortSHA(rel.SHA)
	case blockSpawn:
		return "setup.sh detached for the release deploy"
	case blockSuspend:
		return "the deploy's suspend set answered and the child detached"
	case blockVersion:
		return "the served identity answers the release commit and plugin version"
	case blockResume:
		return "every run the deploy parked is resumed"
	case blockLiveness:
		return "every run the deploy parked moved its last_output_ts"
	case blockTools:
		return "every tool the deploy child needs resolves in the environment it " +
			"starts with"
	case blockChild:
		return "the served identity answers the release commit and plugin version, " +
			"so the release is installed"
	}
	return "the deploy condition " + cond + " answered"
}

// supersedeOlderEpisodes journals the supersede row of every episode older than
// the newest release (AC1). The order is the version order, so a pre-release arc
// suffix never reads as newer than the release it precedes.
func (c *Chief) supersedeOlderEpisodes(ctx context.Context, rel releaseRef) error {
	ids, err := c.runIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, ReleaseTargetPrefix) {
			continue
		}
		version := strings.TrimPrefix(id, ReleaseTargetPrefix)
		if version == "" || !releaseVersionOlder(version, rel.Version) {
			continue
		}
		st := c.releaseStateOf(ctx, id)
		if st == nil || st.Terminal || releaseEpisodeStopped(st) {
			continue
		}
		steps := releaseStepsOf(st)
		if releaseHasStep(steps, stepSupersede, "") {
			if err := c.closeReleaseEpisode(ctx, id); err != nil {
				return err
			}
			continue
		}
		old := releaseRef{Version: version}
		for _, r := range releaseRowsOf(st) {
			if r.obs.SHA != "" {
				old.SHA, old.Tickets = r.obs.SHA, r.obs.Tickets
				break
			}
		}
		if _, _, err := c.journalReleaseStep(ctx, ReleaseStepRequest{
			Episode: old, Step: stepSupersede, Outcome: "superseded",
			Detail:    "release " + rel.Version + " is the newest release on origin/master",
			KeyDetail: rel.Version,
		}); err != nil {
			return err
		}
		if err := c.closeReleaseEpisode(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// releaseVersionOlder reports whether one version precedes another in the
// release ladder: the numeric core first, then the arc's pre-release suffix,
// which ranks below the bare release it precedes (SPEC-010) and compares
// identifier by identifier, numerically where the identifier is a number — so
// `v2.0.0-pre.2` is older than `v2.0.0-pre.10`, and both are older than
// `v2.0.0`. An unparseable version never reads as older: the pass keeps the
// episode it cannot order.
func releaseVersionOlder(a, b string) bool {
	pa, okA := parseReleaseVersion(a)
	pb, okB := parseReleaseVersion(b)
	if !okA || !okB {
		return false
	}
	for i := 0; i < 3; i++ {
		if pa.core[i] != pb.core[i] {
			return pa.core[i] < pb.core[i]
		}
	}
	return comparePreRelease(pa.pre, pb.pre) < 0
}

// releaseVersion is one parsed release version: the numeric core and the
// pre-release identifiers of the arc's suffix (empty for a bare release).
type releaseVersion struct {
	core [3]int
	pre  []string
}

// parseReleaseVersion reads the core and the pre-release identifiers. The
// build metadata (`+…`) is not part of the ladder's order and is dropped, per
// the version's own grammar.
func parseReleaseVersion(v string) (releaseVersion, bool) {
	var out releaseVersion
	text := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexByte(text, '+'); i >= 0 {
		text = text[:i]
	}
	if i := strings.IndexByte(text, '-'); i >= 0 {
		out.pre = strings.Split(text[i+1:], ".")
		text = text[:i]
	}
	parts := strings.Split(text, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out.core[i] = n
	}
	return out, true
}

// comparePreRelease orders two pre-release identifier lists in the ladder's
// order: a bare release (no identifiers) ranks above every pre-release of the
// same core, a numeric identifier compares numerically and below an
// alphanumeric one, and a prefix of the other is the older one.
func comparePreRelease(a, b []string) int {
	if len(a) == 0 {
		if len(b) == 0 {
			return 0
		}
		return 1
	}
	if len(b) == 0 {
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		na, aNum := strconv.Atoi(a[i])
		nb, bNum := strconv.Atoi(b[i])
		switch {
		case aNum == nil && bNum == nil:
			if na != nb {
				return cmpSign(na, nb)
			}
		case aNum == nil:
			return -1
		case bNum == nil:
			return 1
		default:
			if c := strings.Compare(a[i], b[i]); c != 0 {
				return c
			}
		}
	}
	return cmpSign(len(a), len(b))
}

func cmpSign(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// --- CI leg (AC2, AC3, AC4) -------------------------------------------------

// CiRun is one Actions run on the release commit, read with
// `gh run list --commit <sha> --json headSha,status,conclusion,databaseId,attempt,url`.
type CiRun struct {
	DatabaseID string `json:"databaseId"`
	HeadSHA    string `json:"headSha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Attempt    int    `json:"attempt"`
	URL        string `json:"url"`
}

// Completed reports whether the run has finished: a queued or in-progress run is
// the watch's "wait" reading (AC2).
func (r CiRun) Completed() bool { return strings.EqualFold(r.Status, "completed") }

// CiJob is one job of a run, read with `gh run view <id> --json jobs`.
type CiJob struct {
	DatabaseID string `json:"databaseId"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// watchReleaseCI is the CI leg (AC2–AC4). A `gh` error and an empty run list are
// never green; a queued or in-progress run is a wait; every run of the release
// commit must answer a positive `success` conclusion before the walk moves on.
//
// A cancelled run gets exactly one `gh run rerun <run-database-id> --failed` per
// run per release, journaled once. A run cancelled after that rerun is a failure,
// and a failed job is classified against the release diff: a failure the diff
// touches, and one whose test cannot be derived, block the deploy and ask the
// operator; a foreign failure is journaled on the episode for the ticket and
// stands in the way of nothing.
func (c *Chief) watchReleaseCI(ctx context.Context, rel releaseRef,
	steps []ReleaseStep) ([]ReleaseStep, bool, error) {
	out := make([]ReleaseStep, 0, 4)
	runs, err := c.ci.Runs(ctx, rel.SHA)
	if err != nil {
		// AC2: a gh error is never green. The step is journaled per attempt,
		// so a standing gh error is visible and the deploy never starts.
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepCI, Outcome: "gh_error", KeyDetail: "gh",
			Detail: "the CI read is unreadable, so the release is not green",
		}); err != nil {
			return out, true, err
		}
		return out, true, nil
	}
	if len(runs) == 0 {
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepCI, Outcome: "no_runs", KeyDetail: "empty",
			Detail: "the release commit carries no CI run, so the release is not green",
		}); err != nil {
			return out, true, err
		}
		return out, true, nil
	}
	for _, r := range runs {
		if r.Completed() {
			continue
		}
		// AC2: a queued or in-progress run is the watch's wait.
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepCI, Outcome: "in_progress",
			KeyDetail: "waiting", Detail: "the release CI is still running: " + r.Status,
		}); err != nil {
			return out, true, err
		}
		return out, true, nil
	}
	for _, r := range runs {
		if !isCancelledConclusion(r.Conclusion) {
			continue
		}
		// AC3: exactly one rerun per run per release, journaled once.
		if releaseHasStep(steps, stepRerun, r.DatabaseID) {
			jobs, err := c.ci.Jobs(ctx, r.DatabaseID)
			if err != nil {
				return out, true, nil
			}
			cancelled, job := cancelledJob(jobs)
			if cancelled {
				blocked, steps2, err := c.blockOnJob(ctx, rel, r, job,
					"the job was cancelled again after the episode's one rerun", steps)
				out = append(out, steps2...)
				return out, blocked, err
			}
			continue
		}
		st, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
			Episode: rel, Step: stepRerun, KeyDetail: r.DatabaseID,
			Detail: "the release CI run " + r.DatabaseID + " was " + r.Conclusion,
		}, func() (string, string) {
			if rerr := c.ci.Rerun(ctx, r.DatabaseID); rerr != nil {
				return "refused", rerr.Error()
			}
			return "rerun", "gh run rerun " + r.DatabaseID + " --failed"
		})
		if err != nil {
			return out, true, err
		}
		if landed {
			out = append(out, st)
		}
		// AC3: the watch re-reads the run until the rerun concludes.
		return out, true, nil
	}
	// The release diff is the classification input for every failed job, so it
	// is read once. An unreadable diff classifies nothing: no failed test can be
	// called foreign on a diff the watch cannot read (AC4).
	var changed []string
	diffErr := error(nil)
	diffRead := false
	for _, r := range runs {
		if strings.EqualFold(r.Conclusion, "success") {
			continue
		}
		jobs, err := c.ci.Jobs(ctx, r.DatabaseID)
		if err != nil {
			blocked, steps2, err := c.blockOnJob(ctx, rel, r, CiJob{},
				"the job detail is unreadable, so the failure has no derivable cause", steps)
			out = append(out, steps2...)
			return out, blocked, err
		}
		var failed []CiJob
		for _, j := range jobs {
			if isFailureConclusion(j.Conclusion) {
				failed = append(failed, j)
			}
		}
		if len(failed) == 0 {
			// AC2/AC4: a run that concluded anything short of success and names
			// no failed job has no derivable cause — never green, always a
			// question.
			blocked, steps2, err := c.blockOnJob(ctx, rel, r, CiJob{},
				fmt.Sprintf("the run concluded %s and names no failed job, so the failure "+
					"has no derivable cause", r.Conclusion), steps)
			out = append(out, steps2...)
			return out, blocked, err
		}
		if !diffRead {
			changed, diffErr = c.changedPaths(ctx, rel.SHA)
			diffRead = true
		}
		if diffErr != nil {
			blocked, steps2, err := c.blockOnJob(ctx, rel, r, CiJob{},
				"the release diff is unreadable, so no failed test can be read as "+
					"foreign: "+diffErr.Error(), steps)
			out = append(out, steps2...)
			return out, blocked, err
		}
		for _, j := range failed {
			log, logErr := c.ci.FailedLog(ctx, j.DatabaseID)
			if logErr != nil {
				log = ""
			}
			test, ok := deriveFailedTest(log)
			if !ok {
				blocked, steps2, err := c.blockOnJob(ctx, rel, r, j,
					"the failed job has no derivable test", steps)
				out = append(out, steps2...)
				return out, blocked, err
			}
			if releaseTouchesPath(changed, test) {
				blocked, steps2, err := c.blockOnJob(ctx, rel, r, j,
					"the failed test "+test+" is in the release diff", steps)
				out = append(out, steps2...)
				return out, blocked, err
			}
			// AC4: a foreign failure is journaled on the episode for the
			// release ticket and shown in the Chief UI, and blocks nothing.
			if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
				Episode: rel, Step: stepClassify, Outcome: "foreign",
				KeyDetail: j.DatabaseID,
				Detail: fmt.Sprintf("ticket %s: job %s failed the test %s, which the "+
					"release diff does not touch: %s", ticketOfRelease(rel), j.Name,
					test, c.jobLink(r, j)),
			}); err != nil {
				return out, true, err
			}
		}
	}
	// AC2: the walk moves on positive all-success conclusions across every run
	// of the release commit. A run that concluded failure and whose every failed
	// job was foreign is recorded as what it observed — the record never claims
	// success it did not read, and the deploy proceeds on the non-blocking reading.
	foreign := 0
	for _, s := range append(append([]ReleaseStep(nil), steps...), out...) {
		if s.Step == stepClassify && s.Outcome == "foreign" {
			foreign++
		}
	}
	if foreign > 0 {
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepCI, Outcome: "green_foreign", KeyDetail: "green-foreign",
			Detail: fmt.Sprintf("%d release CI runs concluded, %d of them with a failed "+
				"test the release diff does not touch (journaled for %s, non-blocking)",
				len(runs), foreign, ticketOfRelease(rel)),
		}); err != nil {
			return out, true, err
		}
		return out, false, nil
	}
	if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
		Episode: rel, Step: stepCI, Outcome: "green", KeyDetail: "green",
		Detail: fmt.Sprintf("%d release CI runs concluded success", len(runs)),
	}); err != nil {
		return out, true, err
	}
	return out, false, nil
}

// ticketOfRelease names the release ticket the episode reports a foreign failure
// for: the first ticket the release subject named, and the release version when
// the subject names none.
func ticketOfRelease(rel releaseRef) string {
	if len(rel.Tickets) > 0 {
		return rel.Tickets[0]
	}
	return "release " + rel.Version
}

// blockOnJob journals the blocking classification and the needs-operator
// question naming the failed job and its log link (AC4).
func (c *Chief) blockOnJob(ctx context.Context, rel releaseRef, r CiRun, j CiJob,
	cause string, steps []ReleaseStep) (bool, []ReleaseStep, error) {
	out := make([]ReleaseStep, 0, 2)
	link := c.jobLink(r, j)
	detail := fmt.Sprintf("job %s (%s): %s — %s", orNone(j.Name), link, cause,
		"the deploy is blocked until the failure clears")
	if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
		Episode: rel, Step: stepClassify, Outcome: "blocked",
		KeyDetail: orNone(j.DatabaseID), Detail: detail,
	}); err != nil {
		return true, out, err
	}
	q, err := c.askAndPage(ctx, rel, stepClassify, "",
		"a release CI failure blocks the deploy: "+detail)
	if err != nil {
		return true, out, err
	}
	if q.Seq > 0 {
		out = append(out, q)
	}
	return true, out, nil
}

// jobLink is the job's log link (AC4): `<run url>/job/<job databaseId>`.
func (c *Chief) jobLink(r CiRun, j CiJob) string {
	if j.DatabaseID == "" {
		return r.URL
	}
	return strings.TrimSuffix(r.URL, "/") + "/job/" + j.DatabaseID
}

func isCancelledConclusion(conc string) bool {
	c := strings.ToLower(strings.TrimSpace(conc))
	return c == "cancelled" || c == "canceled" || c == "timed_out"
}

func isFailureConclusion(conc string) bool {
	c := strings.ToLower(strings.TrimSpace(conc))
	return c == "failure" || c == "cancelled" || c == "canceled" || c == "timed_out"
}

// cancelledJob answers the run's cancelled job, and whether it carries one.
func cancelledJob(jobs []CiJob) (bool, CiJob) {
	for _, j := range jobs {
		if isCancelledConclusion(j.Conclusion) {
			return true, j
		}
	}
	return false, CiJob{}
}

// The log readings deriveFailedTest rides. `gh run view --job <id> --log-failed`
// prefixes every line with the job name, the step name, and the record's
// timestamp, tab-separated, so the log is normalized to bare lines first: each
// pattern then reads the line the suite itself wrote, anchored at its own line
// start — `--- FAIL: TestX` and `FAIL\t<pkg>` (the Go suite), `# <pkg>` (the
// compile-error line), and a shell lane's failing verdict for its suite path.
var (
	goFailRE    = regexp.MustCompile(`--- FAIL: (Test\w+)`)
	goPkgLineRE = regexp.MustCompile(`(?m)^FAIL[ \t]+(\S+)`)
	goBuildRE   = regexp.MustCompile(`(?m)^#[ \t]+(\S+)`)
	goFileRE    = regexp.MustCompile(`[\w./-]+\.go\b`)
	// ghLogFieldPrefix is the CI log's per-line prefix: three tab-separated
	// fields (job, step, timestamp) and the separator before the content. A bare
	// `FAIL\t<pkg>\t0.9s` line is three fields with no separator, so a
	// prefix-free log is left exactly as it stands.
	ghLogFieldPrefix = regexp.MustCompile(`^[^\t]*\t[^\t]*\t[^\t]*[\t ]`)
	// shSuitePathRE names a shell suite in either of the repo's two conventions:
	// `test-*.sh` (a suite of its own) and `*-test.sh` (a suite's test lane).
	shSuitePathRE = regexp.MustCompile(`([\w./-]*(?:test-[\w.+-]+|[\w.+-]+-test)\.sh)`)
	// shFailMarkerRE is what a shell suite writes when it fails: its own FAIL
	// verdict, a TAP harness's `not ok`, the runner's error annotation, the
	// shell's own diagnostic for a line it could not run, and a non-zero exit.
	// A PASS line is no marker, so a suite that passed names no failure.
	shFailMarkerRE = regexp.MustCompile(`(?:^|[ \t])FAIL(?:$|[ \t:.!-])|not ok\b|` +
		`##\[error\]|: line \d+:|command not found|No such file or directory|` +
		`exit status [1-9]\d*|Error [1-9]\d*\b`)
)

// normalizeGhLog cuts the CI log's per-line prefix, so every marker a suite
// anchors at a line start is one again: a Go log's `FAIL\t<pkg>` and `# <pkg>`
// lines, and a lane's `FAIL — <suite>` verdict.
func normalizeGhLog(log string) string {
	lines := strings.Split(log, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(ghLogFieldPrefix.ReplaceAllString(line, ""), "\t ")
	}
	return strings.Join(lines, "\n")
}

// deriveShellSuite maps the normalized log lines to the shell suite that failed:
// the suite a failing marker names on its own line. With no marker naming a
// path, the log's single distinct suite is the answer — a lane that ran one
// suite and died inside it names it nowhere else. A log with no failing marker
// names no suite, so a suite that passed never reads as a failure.
func deriveShellSuite(lines []string) (string, bool) {
	fail := false
	var paths []string
	for _, line := range lines {
		marked := shFailMarkerRE.MatchString(line)
		fail = fail || marked
		for _, m := range shSuitePathRE.FindAllStringSubmatch(line, -1) {
			if marked {
				if p := repoRelPath(m[0]); p != "" {
					return p, true
				}
			}
			paths = append(paths, m[0])
		}
	}
	if !fail {
		return "", false
	}
	distinct := make([]string, 0, len(paths))
	for _, p := range paths {
		seen := false
		for _, d := range distinct {
			if d == p {
				seen = true
				break
			}
		}
		if !seen {
			distinct = append(distinct, p)
		}
	}
	if len(distinct) != 1 {
		return "", false
	}
	p := repoRelPath(distinct[0])
	return p, p != ""
}

// deriveFailedTest maps a failed job's log to the test that failed
// (SPEC-063 Scope notes): a shell suite maps to its `test-*.sh`/`*-test.sh`
// path, and a Go failure maps to its package — read from the log's own
// `FAIL`/`#` package line, and, with no such line, from the directory of the
// `.go` file the log names. Every answer is the repo-relative directory form the
// changed-path list carries (a Go log prints the import path and an absolute CI
// path; the diff prints the file), and a stack frame's file path is answered as
// its directory, never as itself. A log with none of these is the underivable
// arm, which blocks.
func deriveFailedTest(log string) (string, bool) {
	lines := strings.Split(normalizeGhLog(log), "\n")
	if p, ok := deriveShellSuite(lines); ok {
		return p, true
	}
	norm := strings.Join(lines, "\n")
	if !goFailRE.MatchString(norm) && !goBuildRE.MatchString(norm) {
		return "", false
	}
	for _, re := range []*regexp.Regexp{goPkgLineRE, goBuildRE} {
		if m := re.FindStringSubmatch(norm); m != nil {
			if p := repoRelPath(m[1]); p != "" {
				return p, true
			}
		}
	}
	for _, m := range goFileRE.FindAllString(norm, -1) {
		if p := repoRelPath(m); p != "" {
			return p, true
		}
	}
	return "", false
}

// repoRelPath cuts one log path to the repo-relative form the changed-path list
// carries: a Go import path and an absolute CI checkout path are both cut at
// their last `control-plane/` segment, and a `.go` file answers the directory
// its package lives in, which is the unit releaseTouchesPath matches. A path the
// cut leaves empty answers "".
func repoRelPath(p string) string {
	p = strings.TrimSuffix(strings.TrimSpace(filepath.ToSlash(p)), "/")
	if p == "" {
		return ""
	}
	if i := strings.LastIndex(p, modulePathSegment); i >= 0 {
		p = p[i:]
	}
	p = strings.TrimSuffix(p, "/")
	if strings.HasSuffix(p, ".go") {
		dir := path.Dir(p)
		// A bare file name carries no package: it answers nothing, so the caller
		// reads the next path the log names.
		if dir == "." || dir == "/" {
			return ""
		}
		p = dir
	}
	return p
}

// releaseTouchesPath reports whether the release diff touches one test
// (AC4): the exact path, or any file in the package directory the test lives in.
func releaseTouchesPath(changed []string, test string) bool {
	test = filepath.ToSlash(strings.TrimSpace(test))
	if test == "" {
		return false
	}
	for _, p := range changed {
		p = filepath.ToSlash(p)
		if p == test || strings.HasPrefix(p, strings.TrimSuffix(test, "/")+"/") {
			return true
		}
	}
	return false
}

// --- Hygiene leg (AC5) ------------------------------------------------------

// HygieneResidue is the hygiene predicate (SPEC-063 AC5): a path that must never
// ship in a release commit. Every arm is case-insensitive and reads a substring,
// exactly as the AC words it — `.db`, `.claude/runs`, `.png` — so a SQLite side
// file (`run.db-wal`), a renamed render (`shot.png.bak`), and a run journal under
// `.claude/runs/` are all residue.
var hygieneResidue = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\.db`),
	regexp.MustCompile(`(?i)\.claude/runs`),
	regexp.MustCompile(`(?i)\.png`),
}

// hygieneViolations answers every changed path that matches the predicate. The
// input is the full changed-path list, never a `--stat` rendering, which
// abbreviates long paths.
func hygieneViolations(paths []string) []string {
	var out []string
	for _, p := range paths {
		for _, re := range hygieneResidue {
			if re.MatchString(filepath.ToSlash(p)) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// checkReleaseHygiene is the hygiene leg (AC5): the release commit's full
// changed-path list against the predicate. A match opens a needs-operator
// question naming the paths and blocks the deploy; an unreadable list blocks the
// same way, because a release whose paths cannot be read is not a clean release.
func (c *Chief) checkReleaseHygiene(ctx context.Context, rel releaseRef,
	steps []ReleaseStep) ([]ReleaseStep, bool, error) {
	out := make([]ReleaseStep, 0, 2)
	changed, readErr := c.changedPaths(ctx, rel.SHA)
	if readErr != nil {
		detail := "the release hygiene read is unreadable, so the deploy is blocked: " +
			readErr.Error()
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepHygiene, Outcome: "unreadable", KeyDetail: "unreadable",
			Detail: detail,
		}); err != nil {
			return out, true, err
		}
		q, err := c.askAndPage(ctx, rel, stepHygiene, "", detail)
		if q.Seq > 0 {
			out = append(out, q)
		}
		return out, true, err
	}
	bad := hygieneViolations(changed)
	if len(bad) > 0 {
		detail := "the release commit ships " + strings.Join(bad, ", ")
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepHygiene, Outcome: "residue", KeyDetail: "residue",
			Detail: detail,
		}); err != nil {
			return out, true, err
		}
		q, err := c.askAndPage(ctx, rel, stepHygiene, "",
			"release hygiene blocks the deploy: "+detail)
		if q.Seq > 0 {
			out = append(out, q)
		}
		return out, true, err
	}
	if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
		Episode: rel, Step: stepHygiene, Outcome: "clean", KeyDetail: "clean",
		Detail: fmt.Sprintf("%d changed paths, no residue", len(changed)),
	}); err != nil {
		return out, true, err
	}
	return out, false, nil
}

// --- Plugin leg (AC6) -------------------------------------------------------

// updateReleasePlugin is the plugin leg (AC6): the marketplace update, then the
// plugin update with the clone-timeout env, then the installed-version check
// against the release version. Clone errors retry at most
// DefaultPluginUpdateTries times in total, every attempt journaled; a non-clone
// error and a third failure both open a needs-operator question.
func (c *Chief) updateReleasePlugin(ctx context.Context, rel releaseRef,
	steps []ReleaseStep) ([]ReleaseStep, bool, error) {
	out := make([]ReleaseStep, 0, 4)
	if releaseHasStep(steps, stepPlugin, "blocked") {
		q, open := releaseQuestionOf(steps)
		if !open || q.Outcome != stepPlugin {
			// The record's blocked row is the standing reading and the episode
			// asks nothing more of this leg (AC6): no CLI verb on a later tick.
			return out, false, nil
		}
		// The standing question's condition re-reads: the installed record. The
		// install the operator repaired clears the question with the same
		// `plugin/verified` row a fresh leg writes (AC8).
		installed, ierr := c.plugin.InstalledVersion(ctx)
		if ierr == nil && tagVersion(installed) == tagVersion(rel.Version) {
			if err := c.journalPluginVerified(ctx, rel, steps, &out, installed); err != nil {
				return out, true, err
			}
			return out, false, nil
		}
		return out, true, nil
	}
	if releaseHasStep(steps, stepPlugin, "verified") {
		return out, false, nil
	}
	if !releaseHasStep(steps, stepPlugin, "marketplace") {
		st, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
			Episode: rel, Step: stepPlugin, KeyDetail: "marketplace",
			Detail: "claude plugin marketplace update " + pluginMarketplaceName,
		}, func() (string, string) {
			if merr := c.plugin.MarketplaceUpdate(ctx); merr != nil {
				return "refused", merr.Error()
			}
			return "updated", ""
		})
		if err != nil {
			return out, true, err
		}
		if landed {
			out = append(out, st)
			if st.Outcome == "refused" {
				// The plugin update never runs on a marketplace the record did
				// not refresh (AC6).
				return out, true, c.askPluginBlock(ctx, rel, steps,
					"the marketplace update refused: "+st.Detail)
			}
		}
	}
	steps = append(steps, out...)
	limit := c.pluginUpdateTries()
	for attempt := 1; attempt <= limit; attempt++ {
		key := "attempt:" + strconv.Itoa(attempt)
		if releaseHasStep(steps, stepPlugin, key) {
			continue
		}
		st, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
			Episode: rel, Step: stepPlugin, KeyDetail: key,
			Detail: fmt.Sprintf("plugin update attempt %d of %d", attempt, limit),
		}, func() (string, string) {
			if uerr := c.plugin.UpdatePlugin(ctx); uerr != nil {
				return "refused", uerr.Error()
			}
			return "updated", ""
		})
		if err != nil {
			return out, true, err
		}
		if landed {
			out = append(out, st)
			steps = append(steps, st)
		}
		if landed && st.Outcome == "refused" {
			if !isCloneError(st.Detail) {
				return out, true, c.askPluginBlock(ctx, rel, steps,
					"the plugin update failed with a non-clone error: "+st.Detail)
			}
			if attempt == limit {
				return out, true, c.askPluginBlock(ctx, rel, steps,
					fmt.Sprintf("the plugin update failed %d times on clone errors: %s",
						limit, st.Detail))
			}
			continue
		}
		installed, err := c.plugin.InstalledVersion(ctx)
		if err != nil {
			return out, true, c.askPluginBlock(ctx, rel, steps,
				"the installed plugin version is unreadable: "+err.Error())
		}
		if tagVersion(installed) != tagVersion(rel.Version) {
			return out, true, c.askPluginBlock(ctx, rel, steps,
				fmt.Sprintf("the installed plugin version %s is not the release %s",
					installed, rel.Version))
		}
		if err := c.journalPluginVerified(ctx, rel, steps, &out, installed); err != nil {
			return out, true, err
		}
		return out, false, nil
	}
	// Every attempt of the record is a clone failure and none answered: the
	// ceiling is spent.
	return out, true, c.askPluginBlock(ctx, rel, steps,
		fmt.Sprintf("the plugin update spent its %d clone retries", limit))
}

// journalPluginVerified lands the leg's `plugin/verified` row: the record's
// word that the installed plugin answers the release version — the row the
// fresh leg writes and the standing question's re-read writes alike (AC6, AC8).
func (c *Chief) journalPluginVerified(ctx context.Context, rel releaseRef,
	steps []ReleaseStep, out *[]ReleaseStep, installed string) error {
	_, err := c.takeStep(ctx, steps, out, ReleaseStepRequest{
		Episode: rel, Step: stepPlugin, Outcome: "verified", KeyDetail: "verified",
		Detail: "installed plugin version " + installed,
	})
	return err
}

// askPluginBlock journals the plugin blocking question and pages it once (AC6).
// The question clears the AC8 way: a later `plugin/verified` row of the same
// episode is the record's word that the condition cleared.
func (c *Chief) askPluginBlock(ctx context.Context, rel releaseRef,
	steps []ReleaseStep, detail string) error {
	detail = "the plugin update blocks the deploy: " + detail
	if _, err := c.takeStep(ctx, steps, nil, ReleaseStepRequest{
		Episode: rel, Step: stepPlugin, Outcome: "blocked", KeyDetail: "blocked",
		Detail: detail,
	}); err != nil {
		return err
	}
	_, err := c.askAndPage(ctx, rel, stepPlugin, "", detail)
	return err
}

// cloneErrorPhrases are the clone-family readings AC6 buys a retry for: the
// marketplace clone and the git timeout that kills it. Every other refusal — an
// unrelated HTTP timeout, a bad manifest, a permission — is a non-clone error and
// spends no retry.
var cloneErrorPhrases = []string{"clone", "cloning", "cloned", "git timeout"}

// isCloneError reports whether a plugin-update failure names a clone error.
func isCloneError(detail string) bool {
	d := strings.ToLower(detail)
	for _, phrase := range cloneErrorPhrases {
		if strings.Contains(d, phrase) {
			return true
		}
	}
	return false
}

func (c *Chief) pluginUpdateTries() int {
	if c.pluginTries > 0 {
		return c.pluginTries
	}
	return DefaultPluginUpdateTries
}

func (c *Chief) deployLivenessBound() time.Duration {
	if c.deployLiveness > 0 {
		return c.deployLiveness
	}
	return DefaultDeployLiveness
}

// --- Deploy leg (AC7) -------------------------------------------------------

// deployRelease is the self-deploy leg (AC7): the proven suspend-and-resume
// procedure, journaled step by step on the episode.
//
// The order is the operator's answer: a run in its own release step is waited out
// (never suspended); the build checkout is put on the release commit (a clean
// checkout whose HEAD is an ancestor fast-forwards, every other reading is a
// question and no setup.sh); every other active run is suspended; the intent is
// journaled before `setup.sh` is spawned detached, so the restart of chiefd's own
// unit survives and a restarted chiefd folds the rest of the leg from the journal;
// `/v1/version` must answer the release commit and plugin version, with the
// setup child's own bound as the window that reading gets; every run the leg
// suspended is resumed; and each resumed run's `last_output_ts` must move inside
// the liveness bound. One deploy attempt per episode: a second boot of the same
// episode folds the record, and only a spawn that refused to start is ever
// spawned again — under the standing question its block opened (AC8).
func (c *Chief) deployRelease(ctx context.Context, rel releaseRef,
	steps []ReleaseStep) ([]ReleaseStep, error) {
	if cond, seq, standing := deployBlockStanding(steps); standing {
		if !deploySpawnRecorded(steps) {
			// The record's unanswered block is the standing reading: no leg verb
			// runs past it. The standing question's own condition re-reads the
			// whole leg (replayDeployBlock, AC8).
			return nil, nil
		}
		// The deploy child started after the block row landed: the spawn answered
		// the blocked step, so the post-deploy half still folds and the block
		// clears once its condition answers (CDT-920 AC6, a completed deploy
		// never leaves the watch stuck on a stale block).
		out, err := c.runDeployLeg(ctx, rel)
		if err != nil {
			return out, err
		}
		after := c.releaseSteps(ctx, rel)
		if deployConditionAnswered(after, cond, seq) {
			if cerr := c.journalDeployClear(ctx, rel, after, cond,
				deployClearDetail(cond, rel)); cerr != nil {
				return out, cerr
			}
		}
		return out, nil
	}
	return c.runDeployLeg(ctx, rel)
}

// runDeployLeg runs the deploy leg from the record's current state. The fresh
// walk and the replay of a standing question take this one route, so the whole
// AC7 check — checkout, suspend set, spawn, served identity, resume, liveness —
// is one function the replay cannot half-run (AC8). Every step the record
// carries costs no verb, so a replay repeats nothing; the spawn of a child that
// refused to start is the one act it retries, under its own key.
func (c *Chief) runDeployLeg(ctx context.Context, rel releaseRef) ([]ReleaseStep, error) {
	if st := c.releaseStateOf(ctx, releaseEpisodeRunID(rel.Version)); st != nil && st.Terminal {
		return nil, nil
	}
	steps := c.releaseSteps(ctx, rel)
	out := make([]ReleaseStep, 0, 8)
	// The wait for a run in its own release step (version bump to tag push).
	if pending, runID := c.releaseStepRunPending(ctx, rel); pending {
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepWaitingRelease, KeyDetail: runID,
			Detail: "run " + runID + " is in its own release step, so the deploy waits " +
				"for its push",
		}); err != nil {
			return out, err
		}
		return out, nil
	}
	// The record already started the child: fold the post-deploy steps, deploy
	// once. Every other deploy row is a step BEFORE the child — the checkout,
	// the fast-forward, a suspend, the intent, a wait — so a chiefd that
	// restarts there reaches the spawn instead of asking a version question
	// about a build that never started (AC7).
	if deploySpawnRecorded(steps) {
		return c.foldPostDeploy(ctx, rel, steps)
	}
	// AC5 (CDT-908): the record already read this deploy as an external one. The
	// leg is answered: no suspend, no spawn, no resume, no second reading.
	if releaseHasStep(steps, stepDeploy, deployExternalKey) {
		return out, nil
	}
	// AC5 (CDT-908): a deploy the watch did not spawn. The episode carries no
	// spawn row and the service already answers the release commit and plugin
	// version — the driver ran setup.sh itself. Journal the external deployment
	// and its version answer, and run no leg verb: nothing is suspended, spawned,
	// or resumed for a deploy that has already happened. The reading keys on the
	// spawn row ALONE (an intent row is no proof the child started) and runs
	// BEFORE the checkout check: an installed release answers the leg, and a
	// checkout that stands elsewhere names no block over it.
	if ver, verr := c.deploy.Version(ctx); verr == nil &&
		shaEqualsCommit(ver.Commit, rel.SHA) &&
		tagVersion(ver.PluginVersion) == tagVersion(rel.Version) {
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepDeploy, Outcome: deployExternalOutcome,
			KeyDetail: deployExternalKey,
			Detail: fmt.Sprintf("the service already answers the release commit %s and "+
				"plugin %s with no deploy this watch spawned — an external deploy: "+
				"no run is suspended, no setup.sh starts, nothing is resumed",
				shortSHA(rel.SHA), tagVersion(ver.PluginVersion)),
		}); err != nil {
			return out, err
		}
		_, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepVersionCheck, Outcome: "ok", KeyDetail: "ok",
			Detail: fmt.Sprintf("/v1/version answers commit %s and plugin %s",
				ver.Commit, ver.PluginVersion),
		})
		return out, err
	}
	root, err := c.mroot()
	if err != nil {
		// AC7: a replay can find runs parked by an earlier tick (the crash that
		// landed the suspend and no resume row). No question is served with a run
		// still parked, so the set the record names is resumed first.
		c.resumeDeployRuns(ctx, rel, nil, out)
		return out, c.blockDeploy(ctx, rel, steps, blockCheckout,
			"the record root is unreadable, so the deploy cannot check the checkout")
	}
	// AC4 (CDT-908): the reads that decide whether a child can start at all —
	// every checkout read and the tool resolution — run under ONE overall
	// deadline, so a deploy that cannot start asks its question inside AC4's
	// bound (never at the setup child's 900 s one) and has suspended nothing to
	// resume.
	startCtx, cancelStart := context.WithTimeout(ctx, c.startBudget())
	checkoutReason, checkoutBlocked := c.prepareBuildCheckout(ctx, startCtx, root,
		rel, steps, &out)
	toolsReason, toolsBlocked := "", false
	if !checkoutBlocked {
		toolsReason, toolsBlocked = c.preflightDeployTools(ctx, startCtx, rel,
			steps, &out)
	}
	cancelStart()
	if checkoutBlocked {
		c.resumeDeployRuns(ctx, rel, nil, out)
		return out, c.blockDeploy(ctx, rel, steps, blockCheckout, checkoutReason)
	}
	if toolsBlocked {
		c.resumeDeployRuns(ctx, rel, nil, out)
		return out, c.blockDeploy(ctx, rel, steps, blockTools, toolsReason)
	}
	// Suspend every active run, and journal the intent before the spawn.
	suspended, err := c.suspendActiveRuns(ctx, rel, steps)
	if err != nil {
		// Every run the leg parked is resumed before the question.
		c.resumeDeployRuns(ctx, rel, suspended, out)
		return out, c.blockDeploy(ctx, rel, steps, blockSuspend,
			"the deploy suspended no run set it could resume: "+err.Error())
	}
	// AC7: the intent lands in the journal before the child starts, so a chiefd
	// that dies mid-deploy reads the attempt from the record. A restart that finds
	// the intent and no spawn row spawns the child — setup.sh is idempotent, so
	// the attempt converges on one installed release (SPEC-043).
	if !releaseHasStep(steps, stepDeploy, deployIntentKey) {
		st, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
			Episode: rel, Step: stepDeploy, Outcome: deployIntentOutcome,
			KeyDetail: deployIntentKey,
			Detail: fmt.Sprintf("setup.sh detached in the transient unit %s "+
				"(timeout %d s), %d runs suspended",
				deployUnitName(rel.Version), detachedSetupTimeout, len(suspended)),
		}, nil)
		if err != nil {
			c.resumeDeployRuns(ctx, rel, suspended, out)
			return out, err
		}
		if landed {
			out = append(out, st)
			steps = append(steps, st)
		}
	}
	// AC7: the spawn row is journaled as the child starts. A spawn that refused
	// started nothing, so the replay of its question spawns again under its own
	// key (`spawned#2`), and a child that started is never spawned twice.
	// AC2 (CDT-908): the row names the log the child's output rides, so the
	// record carries where to read the deploy from the moment it starts.
	st, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
		Episode: rel, Step: stepDeploy, Outcome: deploySpawnOutcome,
		KeyDetail: stepAskKey(steps, stepDeploy, deploySpawnKey),
		Detail: fmt.Sprintf("setup.sh detached (timeout %d s), %d runs suspended",
			detachedSetupTimeout, len(suspended)),
	}, func() (string, string) {
		rec, derr := c.deploy.Spawn(ctx, DeployRelease{Version: rel.Version, SHA: rel.SHA})
		if derr != nil {
			return deploySpawnFailedOutcome, derr.Error()
		}
		return deploySpawnOutcome, fmt.Sprintf(
			"setup.sh detached in the transient unit %s (timeout %d s), %d runs "+
				"suspended; stdout and stderr: %s", rec.Unit, detachedSetupTimeout,
			len(suspended), rec.LogPath)
	})
	if err != nil {
		c.resumeDeployRuns(ctx, rel, suspended, out)
		return out, err
	}
	if landed {
		out = append(out, st)
	}
	if !landed || st.Outcome == deploySpawnFailedOutcome {
		detail := "the deploy child refused to spawn"
		if landed {
			detail = st.Detail
		}
		c.resumeDeployRuns(ctx, rel, suspended, out)
		return out, c.blockDeploy(ctx, rel, steps, blockSpawn, detail)
	}
	// The post-deploy reading runs on the next boot, after the restart: the
	// spawn of setup.sh restarts this very process.
	return out, nil
}

// deploySpawnRecorded reports whether the record carries the spawn act itself:
// the detached child that started. A spawn that refused started nothing, and the
// block row its leg journaled is what stops the next tick from spawning again —
// so the replay of that question is free to spawn once, under its own key (AC7).
func deploySpawnRecorded(steps []ReleaseStep) bool {
	for _, s := range steps {
		if s.Step == stepDeploy && s.Outcome == deploySpawnOutcome {
			return true
		}
	}
	return false
}

// checkoutTimeout bounds the checkout reads and the fast-forward: a merge over a
// large working tree is slower than a log read, and a hung git must never hold
// the watch pass.
const checkoutTimeout = 60 * time.Second

// prepareBuildCheckout puts the build checkout on the release commit (AC7) and
// answers the blocking reason, if any. A checkout that already stands at the
// release commit is ready; a clean checkout whose HEAD is an ancestor of the
// release commit fast-forwards to it (`git merge --ff-only`, the release fold's
// own shape); every other reading — a dirty tree, a HEAD that diverged or is not
// an ancestor, an unreadable state, a refused merge — is the leg's question, and
// setup.sh is never spawned on a checkout the watch had to guess about.
// prepareBuildCheckout reads the build checkout with readCtx — AC4's budget, so
// every git read shares one deadline — and journals its answer on ctx, the leg's
// own context: a spent budget bounds the reads, never the record.
func (c *Chief) prepareBuildCheckout(ctx context.Context, readCtx context.Context,
	root string, rel releaseRef, steps []ReleaseStep, out *[]ReleaseStep) (string, bool) {
	head, err := c.gitCheckout(readCtx, root, "rev-parse", "HEAD")
	if err != nil {
		return "the build checkout's HEAD is unreadable: " + err.Error(), true
	}
	head = strings.TrimSpace(head)
	if shaEqualsCommit(head, rel.SHA) {
		if _, err := c.takeStep(ctx, steps, out, ReleaseStepRequest{
			Episode: rel, Step: stepDeploy, Outcome: deployCheckoutOutcome,
			KeyDetail: "checkout",
			Detail:    "the build checkout stands at the release commit " + shortSHA(rel.SHA),
		}); err != nil {
			return "the checkout step is unjournalable: " + err.Error(), true
		}
		return "", false
	}
	state, err := c.gitCheckout(readCtx, root, "status", "--porcelain")
	if err != nil {
		return "the build checkout's state is unreadable: " + err.Error(), true
	}
	if strings.TrimSpace(state) != "" {
		return fmt.Sprintf("the build checkout is at %s with uncommitted changes, not the "+
			"release commit %s, so setup.sh is not spawned",
			shortSHA(head), shortSHA(rel.SHA)), true
	}
	ancestor, err := c.gitAncestor(readCtx, root, head, rel.SHA)
	if err != nil {
		return "the build checkout's ancestry is unreadable: " + err.Error(), true
	}
	if !ancestor {
		return fmt.Sprintf("the build checkout is at %s, which is no ancestor of the "+
			"release commit %s, so setup.sh is not spawned",
			shortSHA(head), shortSHA(rel.SHA)), true
	}
	if _, err := c.gitCheckout(readCtx, root, "merge", "--ff-only", rel.SHA); err != nil {
		// The clean-read, merge-act pair is git's own race to close: a tree that
		// went dirty between the two refuses the merge, and the leg asks.
		return "the clean build checkout refused to fast-forward to the release commit: " +
			err.Error(), true
	}
	if _, err := c.takeStep(ctx, steps, out, ReleaseStepRequest{
		Episode: rel, Step: stepDeploy, Outcome: deployFastForwardOutcome,
		KeyDetail: "fast-forward",
		Detail: fmt.Sprintf("the clean build checkout fast-forwarded from %s to the "+
			"release commit %s", shortSHA(head), shortSHA(rel.SHA)),
	}); err != nil {
		return "the checkout step is unjournalable: " + err.Error(), true
	}
	return "", false
}

// preflightDeployTools answers the deploy child's tool environment before a run
// is suspended and before setup.sh is spawned (SPEC-063 ### CDT-908 AC4). The
// preflight is a bounded, process-free lookup, so the leg's question lands inside
// the 60 s bound and never at the setup child's 900 s one; a child that cannot
// start starts nothing. A passing preflight journals its own row, which is the
// row that clears the ask under the standing question.
// preflightDeployTools probes the child's environment on readCtx (the leg's
// remaining AC4 budget) and journals its answer on ctx.
func (c *Chief) preflightDeployTools(ctx context.Context, readCtx context.Context,
	rel releaseRef, steps []ReleaseStep, out *[]ReleaseStep) (string, bool) {
	cond, _, standing := deployBlockStanding(steps)
	if releaseHasStep(steps, stepDeploy, deployToolsKey) &&
		!(standing && cond == blockTools) {
		return "", false
	}
	budget := c.startBudget()
	missing := deployToolsUnderBound(readCtx, c.deployTools, budget,
		deployRequiredTools)
	if len(missing) > 0 {
		return fmt.Sprintf("%s resolve in no directory of the environment the deploy "+
			"child starts with, so setup.sh is not spawned: %s",
			deployToolList(missing), strings.Join(missing, ", ")), true
	}
	// The AC1-named tools with a documented fallback are no part of the block:
	// each resolves through a path the script carries. The row names the ones
	// with no lookup, with the fallback that covers them (AC1).
	unnamed := deployToolsUnderNamed(readCtx, c.deployNamedTools, budget)
	named := "so does every tool the script names a fallback for (" +
		strings.Join(deployFallbackTools, ", ") + ")"
	if len(unnamed) > 0 {
		named = "no lookup for " + strings.Join(unnamed, ", ") + ": " +
			deployFallbackNotes(unnamed)
	}
	// The record's older pass is no answer to the standing ask: the replay
	// re-reads the probe and journals it under its own key (`tools#2`), the row
	// that clears the question (AC8).
	if _, err := c.takeStep(ctx, steps, out, ReleaseStepRequest{
		Episode: rel, Step: stepDeploy, Outcome: deployToolsOutcome,
		KeyDetail: stepAskKey(steps, stepDeploy, deployToolsKey),
		Detail: fmt.Sprintf("every tool the deploy child needs (%s) resolves in the "+
			"login-equivalent PATH it starts with; %s",
			strings.Join(deployRequiredTools, ", "), named),
	}); err != nil {
		return "the tool-preflight step is unjournalable: " + err.Error(), true
	}
	return "", false
}

// deployFallbackNotes words each fallback-named tool that has no lookup with the
// fallback that covers it.
func deployFallbackNotes(tools []string) string {
	parts := make([]string, 0, len(tools))
	for _, t := range tools {
		parts = append(parts, t+" runs on "+deployFallbackFor(t))
	}
	return strings.Join(parts, "; ")
}

// deployToolsUnderNamed runs the fallback-tool probe under the same shared budget
// (AC4): a reading that outlives it names no tool, since nothing blocks on it.
func deployToolsUnderNamed(ctx context.Context, probe func() []string,
	bound time.Duration) []string {
	missing, _ := toolProbe(ctx, probe, bound)
	return missing
}

// startBudget answers AC4's bound: the injected one when a proof named a shorter
// budget, the shipped 60 s otherwise.
func (c *Chief) startBudget() time.Duration {
	if c.deployStart > 0 {
		return c.deployStart
	}
	return deployStartBound
}

// deployToolsUnderBound is AC4's bound under its own argument, so a proof can
// name a bound far shorter than the shipped 60 s. Past the reading the answer is
// the unreadable one: every required tool is named, so the leg asks and starts no
// child.
func deployToolsUnderBound(ctx context.Context, probe func() []string,
	bound time.Duration, required []string) []string {
	missing, late := toolProbe(ctx, probe, bound)
	if late {
		return append([]string(nil), required...)
	}
	return missing
}

// toolProbe runs one preflight probe under the LESSER of its own bound and the
// caller's remaining deadline (SPEC-063 ### CDT-908 AC4): the leg's reads share
// one budget, so a probe the checkout started late answers inside what is left.
// A probe that outlives the reading is the unreadable answer it is — timedOut
// names it, and the caller decides what an unreadable reading costs.
func toolProbe(ctx context.Context, probe func() []string,
	bound time.Duration) ([]string, bool) {
	if probe == nil {
		return nil, false
	}
	if d, ok := ctx.Deadline(); ok {
		if left := time.Until(d); left < bound {
			bound = left
		}
	}
	if bound < 0 {
		bound = 0
	}
	done := make(chan []string, 1)
	go func() { done <- probe() }()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case missing := <-done:
		return missing, false
	case <-timer.C:
		return nil, true
	case <-ctx.Done():
		// The leg's own budget closed: the reading is no longer readable in time.
		return nil, true
	}
}

// deployToolList words the missing-tool count for the question's sentence.
func deployToolList(missing []string) string {
	if len(missing) == 1 {
		return missing[0] + " resolves"
	}
	return "none of " + strings.Join(missing, ", ") + " resolve"
}

// deployLogReference words the deploy child's log for a question's sentence: the
// path, and the last lines of the log when it is readable (AC2). No child output
// is discarded: the log is the record, and this is the sentence that names it.
func (c *Chief) deployLogReference(root, version string) string {
	path := deployLogPath(root, version)
	if c.deployLogTail == nil {
		return path
	}
	tail, err := c.deployLogTail(path)
	if err != nil || strings.TrimSpace(tail) == "" {
		return fmt.Sprintf("%s (its tail is unreadable)", path)
	}
	return fmt.Sprintf("%s — last lines: %s", path, tail)
}

// gitCheckout runs one checkout command under its own bound.
func (c *Chief) gitCheckout(ctx context.Context, root string,
	args ...string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, checkoutTimeout)
	defer cancel()
	out, err := c.gitRun(callCtx, root, args...)
	if err != nil {
		return out, fmt.Errorf("chief: git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// gitAncestor answers git's reading of one commit's ancestry. `merge-base
// --is-ancestor` names the answer with its exit code: 0 is yes, 1 is no, and
// every other code is a refusal.
func (c *Chief) gitAncestor(ctx context.Context, root, head, sha string) (bool, error) {
	_, err := c.gitCheckout(ctx, root, "merge-base", "--is-ancestor", head, sha)
	if err == nil {
		return true, nil
	}
	if exitCodeOf(err) == 1 {
		return false, nil
	}
	return false, err
}

// foldPostDeploy is the post-restart half of the deploy leg: the child's exit
// code, `/v1/version`, the resume of every run the leg suspended, and the
// liveness check.
func (c *Chief) foldPostDeploy(ctx context.Context, rel releaseRef,
	steps []ReleaseStep) ([]ReleaseStep, error) {
	out := make([]ReleaseStep, 0, 4)
	// AC2 (CDT-908): the child's own record — the log it wrote and the exit code
	// it stamped. The stamp is what survives the restart of the unit that spawned
	// the child, so this is where the leg reads it.
	root, rootErr := c.mroot()
	logRef := "the record root is unreadable, so the deploy log is unreadable"
	if rootErr == nil {
		logRef = c.deployLogReference(root, rel.Version)
	}
	cond, _, standing := deployBlockStanding(steps)
	exit, exitErr := c.deploy.Exit(ctx, rel.Version)
	if exitErr == nil && exit.Recorded &&
		!releaseHasStep(steps, stepDeploy, deployExitKey) {
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepDeploy, Outcome: deployExitOutcome,
			KeyDetail: deployExitKey,
			Detail: fmt.Sprintf("the deploy child exited %d; its stdout and stderr: %s",
				exit.Code, logRef),
		}); err != nil {
			return out, err
		}
	}
	// A stamp that reads as no integer proves nothing about the deploy. The leg
	// fails closed on it: every parked run is resumed and the question names the
	// unreadable stamp and the log, rather than falling through to a wait that
	// only the setup child's own bound can end.
	if exitErr != nil && !(standing && cond == blockChild) {
		c.resumeDeployRuns(ctx, rel, nil, out)
		return out, c.blockDeploy(ctx, rel, steps, blockChild,
			"the deploy child's exit stamp is unreadable: "+exitErr.Error()+
				"; its stdout and stderr: "+logRef)
	}
	// The stamp of a failed attempt never changes, so under its own standing ask
	// the reading that answers is the served identity: the repair is an install
	// that landed the release. Read it first and run no second child block.
	if !(standing && cond == blockChild) && exitErr == nil && exit.Recorded &&
		exit.Code != 0 {
		// A non-zero exit — a build failure, `timeout`'s 124, a refused restart —
		// is a failed deploy: every parked run is resumed, then the question names
		// the code, the log, and the log's tail.
		detail := fmt.Sprintf("the deploy child exited %d; %s", exit.Code, logRef)
		c.resumeDeployRuns(ctx, rel, nil, out)
		return out, c.blockDeploy(ctx, rel, steps, blockChild, detail)
	}
	if _, ok := releaseNewestStep(steps, stepVersionCheck); !ok {
		ver, err := c.deploy.Version(ctx)
		// A served identity that answers nothing, and one that answers the old
		// build, are the same reading inside the setup child's own bound: the
		// service is still being built, installed, and restarted. The leg waits
		// for the next tick and never deploys twice. Past the bound the same
		// answer is the mismatch AC7 asks about.
		if err != nil || !shaEqualsCommit(ver.Commit, rel.SHA) ||
			tagVersion(ver.PluginVersion) != tagVersion(rel.Version) {
			if c.deployBuildPending(ctx, steps) {
				if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
					Episode: rel, Step: stepDeploy, Outcome: deployWaitingOutcome,
					KeyDetail: "waiting",
					Detail: fmt.Sprintf("the served /v1/version is not the release identity "+
						"yet (commit %s, plugin %s), inside the setup child's %s bound",
						ver.Commit, ver.PluginVersion, c.deploySetupBound()),
				}); err != nil {
					return out, err
				}
				return out, nil
			}
			detail := "/v1/version is unreadable after the restart: "
			if err == nil {
				detail = fmt.Sprintf("/v1/version answers commit %s and plugin %s, want "+
					"the release commit %s and plugin %s", ver.Commit,
					ver.PluginVersion, shortSHA(rel.SHA), rel.Version)
			}
			// AC2 (CDT-908): the mismatch is a failed deploy too, so the question
			// names where the child's output is and what its last lines said.
			detail += "; the deploy child's log: " + logRef
			c.resumeDeployRuns(ctx, rel, nil, out)
			return out, c.blockDeploy(ctx, rel, steps, blockVersion, detail)
		}
		if _, err := c.takeStep(ctx, steps, &out, ReleaseStepRequest{
			Episode: rel, Step: stepVersionCheck, Outcome: "ok", KeyDetail: "ok",
			Detail: fmt.Sprintf("/v1/version answers commit %s and plugin %s",
				ver.Commit, ver.PluginVersion),
		}); err != nil {
			return out, err
		}
	}
	return c.resumeDeployRuns(ctx, rel, nil, out), nil
}

// deployBuildPending reports whether the detached setup child's own bound
// (timeout 900, counted from the row that spawned it) is still open. A record
// with no readable spawn stamp is no window: the reading takes the mismatch arm.
func (c *Chief) deployBuildPending(ctx context.Context, steps []ReleaseStep) bool {
	spawn, ok := releaseNewestStep(steps, stepDeploy)
	for _, s := range steps {
		if s.Step == stepDeploy && s.Outcome == deploySpawnOutcome {
			spawn, ok = s, true
		}
	}
	if !ok {
		return false
	}
	at, err := journal.ParseTS(spawn.TS)
	if err != nil {
		return false
	}
	return c.now().Before(at.Add(c.deploySetupBound()))
}

// deploySetupBound is the window the post-restart identity read gets: the setup
// child's own `timeout` bound by default, seam-settable for a test.
func (c *Chief) deploySetupBound() time.Duration {
	if c.deploySetup > 0 {
		return c.deploySetup
	}
	return time.Duration(detachedSetupTimeout) * time.Second
}

// releaseSteps is the episode's step list as the journal carries it right now.
// The deploy leg's failure arms read the suspended set from the record, not from
// the pass's memory: a suspend journaled this very tick is in the record and is
// not in the list the leg was handed (AC7: every run the leg parked is resumed
// before the question).
func (c *Chief) releaseSteps(ctx context.Context, rel releaseRef) []ReleaseStep {
	return releaseStepsOf(c.releaseStateOf(ctx, releaseEpisodeRunID(rel.Version)))
}

// suspendActiveRuns suspends every active run the deploy must not upgrade
// mid-turn (operator answer 1: do not wait for idle) and answers the run ids it
// parked. A run in its own release step is not suspended (answer 2); a run the
// record carries as parked costs no second verb; a run the record leaves
// running and the verb refuses is the leg's failure, and the ids it parked come
// back so the caller resumes them.
//
// The intent, park, and refusal rows are keyed stably by (condition, run id)
// (CDT-861 round 4): one row per pair forever, so a standing question appends
// no repeat row. The verb runs when the record's newest answer about the run
// leaves it parked, refused, or unanswered on a fresh leg. Under a standing
// block whose condition is not the suspend itself, a refused run stays refused
// and a resumed run stays running — the leg blocks again at the same refusal,
// so re-parking is verb churn the record already answers (AC8). The block's own
// condition replays its verbs: the leg must be able to run to the spawn once
// the operator repairs what the question asked about.
func (c *Chief) suspendActiveRuns(ctx context.Context, rel releaseRef,
	steps []ReleaseStep) ([]string, error) {
	runs, err := c.Runs(ctx)
	if err != nil {
		return nil, err
	}
	cond, _, standing := deployBlockStanding(steps)
	var suspended []string
	for _, rs := range runs {
		if rs.status != journal.StatusRunning ||
			strings.HasPrefix(rs.RunID, ReleaseTargetPrefix) {
			continue
		}
		if c.runInReleaseStep(ctx, rs) {
			continue
		}
		park := deploySuspendKey + rs.RunID
		intent := deploySuspendIntentKey + rs.RunID
		refused := deploySuspendRefusedKey + rs.RunID
		// The record's newest answer about this run among the suspend family and
		// the deploy resume: the newest seq names the state the record left it in.
		newest, newestSeq := "", int64(-1)
		note := func(kind string, seq int64) {
			if seq > newestSeq {
				newest, newestSeq = kind, seq
			}
		}
		for _, s := range steps {
			switch {
			case s.Step == stepDeploy && s.KeyDetail == intent:
				note("intent", s.Seq)
			case s.Step == stepDeploy && s.KeyDetail == park:
				note("park", s.Seq)
			case s.Step == stepDeploy && s.KeyDetail == refused:
				note("refused", s.Seq)
			case s.Step == stepResume && s.KeyDetail == resumeRowKey+rs.RunID:
				note("resumed", s.Seq)
			}
		}
		if newest == "park" {
			continue
		}
		if standing && cond != blockSuspend && (newest == "refused" ||
			newest == "resumed") {
			continue
		}
		// AC7: the intent lands before the verb. A chiefd that dies between the
		// row and the suspend — or between the suspend and its row — leaves a row
		// the resume reads, so a parked run is never left behind a restart.
		if newest == "" {
			if _, _, ierr := c.journalReleaseStep(ctx, ReleaseStepRequest{
				Episode: rel, Step: stepDeploy, Outcome: deploySuspendIntentOutcome,
				KeyDetail: intent,
				Detail:    "run " + rs.RunID + " is next in the deploy's suspend set",
			}); ierr != nil {
				return suspended, ierr
			}
		}
		if _, serr := c.Suspend(ctx, rs.RunID, true); serr != nil {
			// The verb refused: the record says so, and the run is no part of the
			// set the resume reads.
			if _, _, jerr := c.journalReleaseStep(ctx, ReleaseStepRequest{
				Episode: rel, Step: stepDeploy, Outcome: deployRefusedOutcome,
				KeyDetail: refused,
				Detail:    "the deploy cannot suspend run " + rs.RunID + ": " + serr.Error(),
			}); jerr != nil {
				return suspended, jerr
			}
			return suspended, fmt.Errorf("suspend %s: %w", rs.RunID, serr)
		}
		suspended = append(suspended, rs.RunID)
		if _, _, err := c.journalReleaseStep(ctx, ReleaseStepRequest{
			Episode: rel, Step: stepDeploy, Outcome: deploySuspendOutcome,
			KeyDetail: park,
			Detail:    "run " + rs.RunID + " suspended for the deploy",
		}); err != nil {
			return suspended, err
		}
	}
	return suspended, nil
}

// skipDeployRun journals one deploy skip and adds a newly landed row to both
// the current record and the pass's output.
func (c *Chief) skipDeployRun(ctx context.Context, rel releaseRef, steps, out *[]ReleaseStep,
	runID, detail string) error {
	key := resumeSkippedKey + runID
	if releaseHasStep(*steps, stepResume, key) {
		return nil
	}
	step, landed, _, err := c.advanceReleaseStep(ctx, *steps, ReleaseStepRequest{
		Episode: rel, Step: stepResume, Outcome: "skipped", KeyDetail: key, Detail: detail,
	}, nil)
	if err != nil {
		return err
	}
	if landed {
		*out = append(*out, step)
		*steps = append(*steps, step)
	}
	return nil
}

// resumeDeployRuns resumes the runs the deploy parked — every run the record
// carries as suspended, plus the runs the leg parked this tick whose rows the
// caller handed in (AC7: a parked run is never left behind a question) — and
// then checks each resumed run's liveness. The resume row is keyed stably by
// (condition, run id): `resumed:<run>` for the run the verb resumed and
// `resume-refused:<run>` for the run it refused, so a standing question appends
// no repeat row (CDT-861 round 4). A run the record carries as resumed costs no
// verb and no row; a refused run's verb is re-read on the replay, because the
// replay is the record's only chance to answer the question the refusal asked.
func (c *Chief) resumeDeployRuns(ctx context.Context, rel releaseRef,
	parked []string, out []ReleaseStep) []ReleaseStep {
	steps := c.releaseSteps(ctx, rel)
	ids := suspendedRunIDs(steps)
	for _, id := range parked {
		if id == "" || containsString(ids, id) {
			continue
		}
		ids = append(ids, id)
	}
	states, err := c.attemptStates(ctx)
	if err != nil {
		return out
	}
	shipReadings := c.attemptShipReadings(ctx, states, nil)
	selected, skipped := deploySuspendedSelectionAt(states, ids, c.now(), shipReadings)
	var extra []string
	for id := range selected {
		if !containsString(ids, id) {
			extra = append(extra, id)
		}
	}
	for id := range skipped {
		if !containsString(ids, id) {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	ids = append(ids, extra...)
	for _, runID := range ids {
		if newer, ok := skipped[runID]; ok {
			if err := c.skipDeployRun(ctx, rel, &steps, &out, runID,
				"run "+runID+" skipped; live attempt "+newer+" is selected"); err != nil {
				return out
			}
			continue
		}
		if releaseHasStep(steps, stepResume, resumeRowKey+runID) {
			continue
		}
		st := states[runID]
		if st == nil {
			st, err = c.actionState(ctx, runID)
			if errors.Is(err, journal.ErrReplayInconsistent) {
				// A replay-failing run is not live; its skip row answers the
				// deploy's suspended set without resuming it (CDT-921 AC3).
				if err := c.skipDeployRun(ctx, rel, &steps, &out, runID,
					"run "+runID+" skipped; journal replay failed: "+err.Error()); err != nil {
					return out
				}
				continue
			}
			if err != nil {
				return out
			}
		}
		// A refusal the record carries for a run that now runs is answered by
		// the run itself: the deploy's resume refused, and the run came back
		// anyway (a later tick, the takeover). The refused condition is over
		// (CDT-920 AC6).
		if releaseHasStep(steps, stepResume, resumeRefusedKey+runID) &&
			(st.Status == journal.StatusRunning || st.Status == journal.StatusClaimed) {
			step, landed, _, rerr := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
				Episode: rel, Step: stepResume, Outcome: deployResumeOutcome,
				KeyDetail: resumeRowKey + runID,
				Detail:    "run " + runID + " is running after the deploy",
			}, nil)
			if rerr != nil {
				return out
			}
			if landed {
				out = append(out, step)
				steps = append(steps, step)
			}
			continue
		}
		allowSuspended := st.IsSuspended() && selected[runID]
		key, outcome := resumeRowKey+runID, deployResumeOutcome
		detail := "run " + runID + " resumed after the deploy"
		var rerr error
		if allowSuspended {
			_, rerr = c.resumeSuspended(ctx, st)
		} else {
			_, rerr = c.Resume(ctx, runID)
		}
		if rerr != nil {
			key, outcome = resumeRefusedKey+runID, "refused"
			detail = "the deploy resume refused run " + runID + ": " + rerr.Error()
		}
		releaseStep, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
			Episode: rel, Step: stepResume, Outcome: outcome,
			KeyDetail: key, Detail: detail,
		}, nil)
		if err != nil {
			return out
		}
		if landed {
			out = append(out, releaseStep)
			steps = append(steps, releaseStep)
		}
	}
	return c.checkDeployLiveness(ctx, rel, steps, out)
}

// suspendedRunIDs answers the run ids the record carries as parked for the
// deploy, in the order the rows landed: every run it suspended, and every run it
// journaled the suspend intent for and never refused — the row a chiefd that died
// mid-suspend leaves (AC7). A run the verb refused is no part of the set.
func suspendedRunIDs(steps []ReleaseStep) []string {
	refusedAt := map[string]int64{}
	for _, s := range steps {
		base := keyBase(s.KeyDetail)
		if s.Step == stepDeploy && strings.HasPrefix(base, deploySuspendRefusedKey) {
			id := strings.TrimPrefix(base, deploySuspendRefusedKey)
			if s.Seq > refusedAt[id] {
				refusedAt[id] = s.Seq
			}
		}
	}
	var ids []string
	for _, s := range steps {
		if s.Step != stepDeploy {
			continue
		}
		base := keyBase(s.KeyDetail)
		id := ""
		switch {
		case strings.HasPrefix(base, deploySuspendKey):
			id = strings.TrimPrefix(base, deploySuspendKey)
		case strings.HasPrefix(base, deploySuspendIntentKey):
			id = strings.TrimPrefix(base, deploySuspendIntentKey)
		default:
			continue
		}
		// A refuse row answers only the suspend attempts before it: a suspend
		// row that landed after the refusal is the record's proof the run
		// parked, so the set keeps it (CDT-920 AC2).
		if id == "" || s.Seq < refusedAt[id] || containsString(ids, id) {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// checkDeployLiveness is AC7's last reading: every run the leg resumed must move
// its `last_output_ts` inside the liveness bound. The stamp each run was resumed
// at is the record's baseline, the injected clock answers the bound, and a run
// that has moved journals `moved`. A run whose bound expires unmoved is the
// leg's failure — and every run the leg suspended is already resumed by then.
// The verdict rows are keyed stably by (condition, run id) — `moved:<run>`,
// `stalled:<run>`, `stayed-suspended:<run>` — so a standing question re-reads
// the same verdict every tick and appends no repeat row (CDT-861 round 4).
func (c *Chief) checkDeployLiveness(ctx context.Context, rel releaseRef,
	steps []ReleaseStep, out []ReleaseStep) []ReleaseStep {
	now := c.now()
	bound := c.deployLivenessBound()
	// A run the verb refused to resume stays parked: the leg asks about it, so a
	// suspended run is never left behind a served question (AC7).
	for _, s := range steps {
		if s.Step != stepResume || s.Outcome != "refused" ||
			!strings.HasPrefix(s.KeyDetail, resumeRefusedKey) {
			continue
		}
		runID := strings.TrimPrefix(s.KeyDetail, resumeRefusedKey)
		if runID == "" ||
			releaseHasStep(steps, stepResume, resumeRowKey+runID) ||
			releaseHasStep(steps, stepLiveness, livenessRefusedKey+runID) {
			continue
		}
		detail := fmt.Sprintf("run %s stayed suspended: the deploy resume refused — %s",
			runID, s.Detail)
		if st, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
			Episode: rel, Step: stepLiveness, Outcome: "refused",
			KeyDetail: livenessRefusedKey + runID,
			Detail:    detail,
		}, nil); err != nil {
			return out
		} else if landed {
			out = append(out, st)
		}
		_ = c.blockDeploy(ctx, rel, append(append([]ReleaseStep(nil), steps...), out...),
			blockResume, detail)
		return out
	}
	for _, s := range steps {
		if s.Step != stepResume || s.Outcome != deployResumeOutcome ||
			!strings.HasPrefix(s.KeyDetail, resumeRowKey) {
			continue
		}
		runID := strings.TrimPrefix(s.KeyDetail, resumeRowKey)
		// The move is the verdict that settles a run; a stalled reading is re-read
		// on every pass, so a run that starts moving answers after the bound closed.
		if runID == "" ||
			releaseHasStep(steps, stepLiveness, livenessMovedKey+runID) {
			continue
		}
		st := c.stateOf(ctx, runID)
		if st == nil {
			continue
		}
		// The run's durable progress newer than this episode's resume row is
		// the move AC7 asks for.
		if st.ProgressTS != "" && st.ProgressTS > s.TS {
			if mv, landed, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
				Episode: rel, Step: stepLiveness, Outcome: deployMovedOutcome,
				KeyDetail: livenessMovedKey + runID,
				Detail:    "run " + runID + " moved its last_output_ts to " + st.ProgressTS,
			}, nil); err != nil {
				return out
			} else if landed {
				out = append(out, mv)
			}
			continue
		}
		at, err := journal.ParseTS(s.TS)
		if err != nil || now.Before(at.Add(bound)) {
			continue
		}
		detail := fmt.Sprintf("run %s has not moved its last_output_ts within %s of the "+
			"deploy resume", runID, bound)
		if _, _, _, err := c.advanceReleaseStep(ctx, steps, ReleaseStepRequest{
			Episode: rel, Step: stepLiveness, Outcome: "stalled",
			KeyDetail: livenessStalledKey + runID,
			Detail:    detail,
		}, nil); err != nil {
			return out
		}
		_ = c.blockDeploy(ctx, rel, append(append([]ReleaseStep(nil), steps...), out...),
			blockLiveness, detail)
		return out
	}
	return out
}

// blockDeploy journals the deploy blocking condition and asks the operator (AC7).
// Every run the leg suspended is resumed by the caller before this runs. The row
// names the condition it asks about (`blocked:checkout`, `blocked:spawn`,
// `blocked:suspend`, `blocked:version`, `blocked:resume`, `blocked:liveness`) and
// so does the question, which is how the question is cleared condition-first: the
// replay re-runs the leg and the row that answers the asked condition closes it
// (replayDeployBlock, AC8). setup.sh is never spawned twice: the spawn act is
// journaled as the child starts, and only a spawn that refused is retried.
func (c *Chief) blockDeploy(ctx context.Context, rel releaseRef,
	steps []ReleaseStep, cond, detail string) error {
	detail = "the chiefd deploy blocks: " + detail
	key := deployBlockedKey + ":" + cond
	if _, _, standing := deployBlockStanding(steps); !standing &&
		releaseHasStep(steps, stepDeploy, key) {
		// The block row this condition already carried was cleared; a later
		// failure of the same condition is a new block with its own row, so the
		// standing check and the clearing pair it with its own question (AC8).
		key = stepAskKey(steps, stepDeploy, key)
	}
	if _, err := c.takeStep(ctx, steps, nil, ReleaseStepRequest{
		Episode: rel, Step: stepDeploy, Outcome: deployBlockedOutcome,
		KeyDetail: key, Detail: detail,
	}); err != nil {
		return err
	}
	_, err := c.askAndPage(ctx, rel, stepDeploy, cond, detail)
	return err
}

// journalDeployClear is the condition-specific clearing row (AC8): the record's
// word that the check a deploy question asked about now answers, and the row
// `releaseQuestionOf` reads to close the question.
func (c *Chief) journalDeployClear(ctx context.Context, rel releaseRef,
	steps []ReleaseStep, cond, detail string) error {
	_, err := c.takeStep(ctx, steps, nil, ReleaseStepRequest{
		Episode: rel, Step: stepDeploy, Outcome: deployUnblockedOutcome,
		KeyDetail: deployUnblockedKey + ":" + cond,
		Detail:    "the release deploy cleared its question: " + detail,
	})
	return err
}

// deployBlockStanding answers the deploy condition the record blocks on and has
// not cleared — the newest `blocked:<cond>` row whose own `unblocked:<cond>` row
// the replay has not journaled — with that row's seq, so a replay can tell a
// standing block from a fresh one of the same condition.
func deployBlockStanding(steps []ReleaseStep) (string, int64, bool) {
	cond, seq := "", int64(0)
	for _, s := range steps {
		if s.Step != stepDeploy || !strings.HasPrefix(s.KeyDetail, deployBlockedKey+":") {
			continue
		}
		if s.Seq >= seq {
			cond, seq = keyBase(strings.TrimPrefix(s.KeyDetail, deployBlockedKey+":")), s.Seq
		}
	}
	if cond == "" {
		return "", 0, false
	}
	for _, s := range steps {
		if s.Step != stepDeploy || !strings.HasPrefix(s.KeyDetail, deployUnblockedKey+":") {
			continue
		}
		if keyBase(strings.TrimPrefix(s.KeyDetail, deployUnblockedKey+":")) == cond && s.Seq > seq {
			return "", 0, false
		}
	}
	return cond, seq, true
}

// deployConditionOf answers the condition a deploy row names: the `checkout` of a
// `blocked:checkout` row and of a `deploy:checkout#1` question key, and "" for a
// row that names none.
func deployConditionOf(key string) string {
	key = keyBase(key)
	const prefix = stepDeploy + ":"
	if !strings.HasPrefix(key, prefix) {
		return ""
	}
	return strings.TrimPrefix(key, prefix)
}

// stepAskKey is the sub-identity of the next row of one step for one subject: the
// record's count of that pair, +1, after `#`. The first row keeps the bare
// subject, so a step the record never ran is unchanged, and a retried spawn of a
// child that refused to start lands under its own key (`spawned#2`), so the
// replay is never deduped away and the record carries every spawn attempt (AC8).
// The liveness, resume, and suspend families do not use it — they key stably by
// (condition, run id) (CDT-861 round 4).
func stepAskKey(steps []ReleaseStep, step, subject string) string {
	n := 0
	for _, s := range steps {
		if s.Step == step && keyBase(s.KeyDetail) == subject {
			n++
		}
	}
	if n == 0 {
		return subject
	}
	return fmt.Sprintf("%s#%d", subject, n+1)
}

// keyBase cuts the ask suffix off a step sub-identity: the subject a row names.
func keyBase(key string) string {
	if i := strings.LastIndexByte(key, '#'); i > 0 {
		return key[:i]
	}
	return key
}

// deployConditionAnswered is the record's word that a deploy question's own
// condition answered: a row of the condition's clearing step and outcome, newer
// than the block row the question asked about (AC8).
func deployConditionAnswered(steps []ReleaseStep, cond string, seq int64) bool {
	c, ok := deployConditionClearing[cond]
	if !ok {
		return false
	}
	for _, s := range steps {
		if s.Seq <= seq || s.Step != c.step {
			continue
		}
		for _, o := range c.outcomes {
			if s.Outcome == o {
				return true
			}
		}
	}
	return false
}

// clearReleaseEpisode journals AC8's clearing row: the record's word that the
// episode ran every leg to the end, so nothing stands open for it. The reading is
// the record alone — CI answered, hygiene clean, the plugin verified, the deploy
// answered with its version check, every suspended run resumed, every resumed run
// moved, no question standing, and no supersede row.
func (c *Chief) clearReleaseEpisode(ctx context.Context, rel releaseRef,
	steps []ReleaseStep, out *[]ReleaseStep) error {
	if !releaseEpisodeComplete(steps) {
		return nil
	}
	if _, err := c.takeStep(ctx, steps, out, ReleaseStepRequest{
		Episode: rel, Step: stepClear, Outcome: "complete", KeyDetail: "complete",
		Detail: fmt.Sprintf("release %s watched to the end: the CI, the hygiene read, "+
			"the plugin update, and the chiefd deploy all answered", rel.Version),
	}); err != nil {
		return err
	}
	return c.closeReleaseEpisode(ctx, releaseEpisodeRunID(rel.Version))
}

// releaseEpisodeComplete is the record's word that the episode has nothing left
// to run and nothing left to ask.
func releaseEpisodeComplete(steps []ReleaseStep) bool {
	if _, open := releaseQuestionOf(steps); open {
		return false
	}
	green := false
	for _, s := range steps {
		if s.Step == stepCI && (s.Outcome == "green" || s.Outcome == "green_foreign") {
			green = true
		}
	}
	if !green {
		return false
	}
	for _, step := range []string{stepHygiene, stepPlugin, stepVersionCheck} {
		s, ok := releaseNewestStep(steps, step)
		if !ok {
			return false
		}
		want := map[string]string{
			stepHygiene:      "clean",
			stepPlugin:       "verified",
			stepVersionCheck: "ok",
		}[step]
		if s.Outcome != want {
			return false
		}
	}
	for _, runID := range suspendedRunIDs(steps) {
		// A run the resume skipped behind a live attempt stays parked by design
		// (CDT-920 AC2): the skip row is its answer, and it needs no move.
		if releaseHasStep(steps, stepResume, resumeSkippedKey+runID) {
			continue
		}
		if !releaseHasStep(steps, stepResume, resumeRowKey+runID) {
			return false
		}
	}
	// Every run the deploy resumed must move — the suspended set the deploy
	// parked, and the selected attempt it resumed outside that set.
	for _, s := range steps {
		if s.Step != stepResume || s.Outcome != deployResumeOutcome ||
			!strings.HasPrefix(s.KeyDetail, resumeRowKey) {
			continue
		}
		runID := strings.TrimPrefix(s.KeyDetail, resumeRowKey)
		if runID == "" || !releaseHasStep(steps, stepLiveness, livenessMovedKey+runID) {
			return false
		}
	}
	return true
}

// releaseCloseOutcome is the finished record's terminal outcome. Supersede
// wins when both finished rows are present.
func releaseCloseOutcome(steps []ReleaseStep) (string, bool) {
	for _, step := range steps {
		if step.Step == stepSupersede && step.Outcome == "superseded" {
			return "superseded", true
		}
	}
	for _, step := range steps {
		if step.Step == stepClear && step.Outcome == "complete" {
			return "complete", true
		}
	}
	return "", false
}

// closeReleaseEpisode completes one finished post-release episode. The replay
// and all lifecycle appends share one IMMEDIATE transaction, so another watch
// or scanner can only read the episode before the close or after it is terminal.
func (c *Chief) closeReleaseEpisode(ctx context.Context, runID string) error {
	return c.eng.Transact(ctx, func(tx *journal.Tx) error {
		events, err := tx.Events(ctx, runID)
		if err != nil {
			return err
		}
		st, err := journal.Replay(events)
		if err != nil {
			return err
		}
		if st == nil || st.Terminal || releaseEpisodeStopped(st) {
			return nil
		}
		steps := releaseStepsOf(st)
		outcome, finished := releaseCloseOutcome(steps)
		if !finished {
			return nil
		}
		if outcome == "complete" {
			if _, open := releaseQuestionOf(steps); open {
				return nil
			}
		}

		ts := journal.FormatTS(c.now())
		appendEvent := func(kind journal.Kind, payload any, suffix string) error {
			raw, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			_, _, err = tx.AppendChecked(ctx, journal.Event{
				TS: ts, RunID: runID, Kind: kind, Payload: raw,
				IdempotencyKey: runID + ":close:" + suffix,
			})
			return err
		}
		switch st.Status {
		case journal.StatusNew:
			if err := appendEvent(journal.KindRunClaimed, journal.ClaimPayload{
				Owner: run.ReleaseWatchOwner, Token: 1,
			}, "claim"); err != nil {
				return err
			}
			if err := appendEvent(journal.KindRunStarted, journal.StartPayload{
				StallLimitS: 1,
			}, "start"); err != nil {
				return err
			}
		case journal.StatusClaimed:
			if err := appendEvent(journal.KindRunStarted, journal.StartPayload{
				StallLimitS: 1,
			}, "start"); err != nil {
				return err
			}
		case journal.StatusRunning:
			// A pre-existing running episode needs only its completion row.
		default:
			return fmt.Errorf("chief: cannot close %s from %s", runID, st.Name())
		}
		result, err := json.Marshal(struct {
			Outcome string `json:"outcome"`
		}{Outcome: outcome})
		if err != nil {
			return err
		}
		return appendEvent(journal.KindRunCompleted, journal.CompletePayload{
			Result: result,
		}, "complete")
	})
}

// RepairReleaseEpisodes is chiefd's one-time boot repair for episodes finished
// before the terminal-close path existed.
func (c *Chief) RepairReleaseEpisodes(ctx context.Context) error {
	ids, err := c.runIDsFull(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, ReleaseTargetPrefix) {
			continue
		}
		if err := c.closeReleaseEpisode(ctx, id); err != nil {
			return fmt.Errorf("chief: repair release episode %s: %w", id, err)
		}
	}
	return nil
}

// releaseStepRunPending reports any active run in its own release step (AC7's
// first gate): the leg waits for its push, so no run is suspended between the
// version bump and the tag push. Every running row is read, not only the rows of
// the newest release's tickets: `/release` pushes master and the tag last, so the
// run cutting the new release belongs to a commit origin/master does not carry
// yet — the release the watch resolves is the previous cut.
func (c *Chief) releaseStepRunPending(ctx context.Context, rel releaseRef) (bool, string) {
	runs, err := c.Runs(ctx)
	if err != nil {
		return false, ""
	}
	for _, rs := range runs {
		if strings.HasPrefix(rs.RunID, ReleaseTargetPrefix) {
			continue
		}
		if c.runInReleaseStep(ctx, rs) {
			return true, rs.RunID
		}
	}
	return false, ""
}

// runInReleaseStep reports the run that is between the version bump and the tag
// push (operator answer 2): the newest row of a release ticket, running, with the
// ship card the release cut writes and no commit naming it on origin/master yet.
// The push is the last thing that leg does, and the deploy must not suspend it —
// so the gate reads the remote-tracking ref, the finished close's reading
// (SPEC-044 ### CDT-859 AC3a): `/release` writes the fold on local master first,
// and a local read ends the release step before the push exists.
func (c *Chief) runInReleaseStep(ctx context.Context, rs RunStatus) bool {
	if rs.status != journal.StatusRunning || rs.Ticket == "" {
		return false
	}
	if rs.Phase != phaseShip && rs.Phase != phaseWrap {
		return false
	}
	st := c.stateOf(ctx, rs.RunID)
	if st == nil || !c.shipCardForTicket(ctx, rs.Ticket, c.seedCardLinks(ctx, st)) {
		return false
	}
	return !c.pushedReleaseForTicket(ctx, rs.Ticket)
}

// pushedReleaseForTicket is the push-complete reading of one ticket's release
// fold: the commit that names the ticket stands on the remote-tracking master
// ref — the same reading the finished close makes, through readMasterLog on
// originMasterRefPath (ship.go, SPEC-044 ### CDT-859 AC3a). Every failure — no
// repository, no remote-tracking ref, a git refusal, a timeout, an unsafe
// ticket — is "not pushed", so the deploy keeps waiting rather than suspending
// a run mid-push. The read bounds itself (masterCommitTimeout inside
// readMasterLog).
func (c *Chief) pushedReleaseForTicket(ctx context.Context, ticket string) bool {
	if !ticketIDRE.MatchString(ticket) {
		return false
	}
	root, err := c.mroot()
	if err != nil {
		return false
	}
	return releaseNamedIn(c.readMasterLog(root, originMasterRefPath), ticket).Named
}

// shaEqualsCommit reports whether one git commit answer names one SHA: the full
// form, and the short stamp the build writes (`git rev-parse --short HEAD`).
func shaEqualsCommit(commit, sha string) bool {
	commit = strings.TrimSpace(commit)
	sha = strings.TrimSpace(sha)
	if commit == "" || sha == "" {
		return false
	}
	if commit == sha {
		return true
	}
	return len(commit) >= 4 && strings.HasPrefix(sha, commit)
}
