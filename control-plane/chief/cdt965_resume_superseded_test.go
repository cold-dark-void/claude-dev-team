package chief

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt965ResumeRefusalCount(t *testing.T, eng *journal.Engine, older, newer string) int {
	t.Helper()
	events, err := eng.AllEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	key := "cdt965:superseded:resume:" + older + ":" + newer
	n := 0
	for _, ev := range events {
		if ev.Kind == journal.KindRepair && ev.IdempotencyKey == key {
			n++
		}
	}
	return n
}

func TestCDT965ResumeRefusesSupersededHaltedAttempt(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-RESUME-HALT"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt965SeedStalled(t, eng, older, ticket, "sess-old")
	cdt965SeedCompleted(t, eng, newer, ticket)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	before := cdt965NonRepairCounts(t, eng, older)

	_, err := c.Resume(context.Background(), older)
	if !errors.Is(err, ErrSupersededAttempt) {
		t.Fatalf("resume err = %v, want ErrSupersededAttempt", err)
	}
	if !strings.Contains(err.Error(), newer) {
		t.Fatalf("resume err = %v, want newer attempt %s", err, newer)
	}
	if got := statusOf(err); got != http.StatusConflict {
		t.Fatalf("status = %d, want 409", got)
	}
	if got := stateOfRun(t, eng, older).Name(); got != stalledState {
		t.Fatalf("older state = %s, want halted:stalled", got)
	}
	if calls := ag.recorded(); len(calls) != 0 {
		t.Fatalf("agent calls = %+v, want none", calls)
	}
	if after := cdt965NonRepairCounts(t, eng, older); !reflectDeepEqual(after, before) {
		t.Fatalf("non-repair rows changed: before=%v after=%v", before, after)
	}
	cdt965AssertNoOpenSlot(t, eng, older)
	if got := cdt965ResumeRefusalCount(t, eng, older, newer); got != 1 {
		t.Fatalf("refusal rows = %d, want 1", got)
	}
	if _, err := c.Resume(context.Background(), older); !errors.Is(err, ErrSupersededAttempt) {
		t.Fatalf("second resume err = %v, want ErrSupersededAttempt", err)
	}
	if got := cdt965ResumeRefusalCount(t, eng, older, newer); got != 1 {
		t.Fatalf("refusal rows after retry = %d, want 1", got)
	}
}

func TestCDT965ResumeRefusesSupersededSuspendedAttempt(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-RESUME-SUSPENDED"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt920SeedParked(t, eng, older, ticket, "sess-old")
	cdt965SeedCompleted(t, eng, newer, ticket)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)

	_, err := c.Resume(context.Background(), older)
	if !errors.Is(err, ErrSupersededAttempt) || !strings.Contains(err.Error(), newer) {
		t.Fatalf("resume err = %v, want named superseded refusal naming %s", err, newer)
	}
	if got := stateOfRun(t, eng, older).Name(); got != string(journal.StatusSuspended) {
		t.Fatalf("older state = %s, want suspended", got)
	}
	if calls := ag.recorded(); len(calls) != 0 {
		t.Fatalf("agent calls = %+v, want none", calls)
	}
	if got := cdt965ResumeRefusalCount(t, eng, older, newer); got != 1 {
		t.Fatalf("refusal rows = %d, want 1", got)
	}
	cdt965AssertNoOpenSlot(t, eng, older)
}

func TestCDT965ResumeRefusesTerminalSupersededAttempt(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-RESUME-TERMINAL"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt965SeedCompleted(t, eng, older, ticket)
	cdt965SeedCompleted(t, eng, newer, ticket)
	c := newActionsChief(t, eng, &actionsAgent{})

	_, err := c.Resume(context.Background(), older)
	if !errors.Is(err, ErrSupersededAttempt) || !strings.Contains(err.Error(), newer) {
		t.Fatalf("resume err = %v, want superseded refusal naming %s", err, newer)
	}
}

func TestCDT965ResumeKeepsLiveSiblingRefusalFirst(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-RESUME-LIVE"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt965SeedStalled(t, eng, older, ticket, "sess-old")
	cdt918SeedRunning(t, eng, newer, ticket, cdt918Premise, "sess-live")
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)

	_, err := c.Resume(context.Background(), older)
	if !errors.Is(err, ErrLiveAttempt) || errors.Is(err, ErrSupersededAttempt) {
		t.Fatalf("resume err = %v, want shipped ErrLiveAttempt only", err)
	}
	if !strings.Contains(err.Error(), newer) {
		t.Fatalf("resume err = %v, want live attempt %s", err, newer)
	}
	if got := cdt965ResumeRefusalCount(t, eng, older, newer); got != 0 {
		t.Fatalf("superseded refusal rows = %d, want none", got)
	}
}

func TestCDT965ResumeKeepsHighestAttemptPositiveArm(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-RESUME-HIGHEST"
	older := ticket + "-r3"
	cdt965SeedStalled(t, eng, older, ticket, "sess-high")
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)

	res, err := c.Resume(context.Background(), older)
	if err != nil || !res.Resumed {
		t.Fatalf("resume = %+v, %v; want the highest attempt resumed", res, err)
	}
	if calls := ag.recorded(); len(calls) != 1 || calls[0].RunID != older {
		t.Fatalf("agent calls = %+v, want only %s", calls, older)
	}
}

func TestCDT965RetryGainsNoSupersededArm(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-RETRY"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt918SeedRunning(t, eng, older, ticket, cdt918Premise, "sess-old")
	st := stateOfRun(t, eng, older)
	if err := run.New(eng, older).Fail(context.Background(), st.Owner, st.Token, "fixture"); err != nil {
		t.Fatal(err)
	}
	cdt965SeedCompleted(t, eng, newer, ticket)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)

	res, err := c.Retry(context.Background(), older, "")
	if err != nil {
		t.Fatalf("retry gained a superseded refusal: %v", err)
	}
	if errors.Is(err, ErrSupersededAttempt) || res.RunID == older {
		t.Fatalf("retry = %+v, %v; want a new attempt", res, err)
	}
}

func TestCDT965DeployResumeSkipsSupersededSuspendedAttempt(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-DEPLOY"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt920SeedParked(t, eng, older, ticket, "sess-old")
	cdt965SeedCompleted(t, eng, newer, ticket)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	rel := releaseRef{Version: "v9.9.65", SHA: "0123456789abcdef"}

	_ = c.resumeDeployRuns(context.Background(), rel, []string{older}, nil)
	if got := stateOfRun(t, eng, older).Name(); got != string(journal.StatusSuspended) {
		t.Fatalf("older state = %s, want suspended", got)
	}
	if calls := ag.recorded(); len(calls) != 0 {
		t.Fatalf("agent calls = %+v, want none", calls)
	}
	steps := releaseStepsOf(stateOfRun(t, eng, releaseEpisodeRunID(rel.Version)))
	found := false
	for _, step := range steps {
		if step.Step == stepResume && step.Outcome == "skipped" &&
			strings.Contains(step.Detail, newer) && strings.Contains(step.KeyDetail, older) {
			found = true
		}
	}
	if !found {
		t.Fatalf("release steps = %+v, want resume-skipped naming %s", steps, newer)
	}
}

func TestCDT965ResumeRefusesSupersededOperatorHalt(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-OPERATOR-HALT"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt918SeedRunning(t, eng, older, ticket, cdt918Premise, "sess-old")
	cdt918Halt(t, eng, older, run.ReasonOperatorHalt)
	cdt918SeedRunning(t, eng, newer, ticket, cdt918Premise, "sess-new")
	cdt918Halt(t, eng, newer, run.ReasonOperatorHalt)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)

	_, err := c.Resume(context.Background(), older)
	if !errors.Is(err, ErrSupersededAttempt) || !strings.Contains(err.Error(), newer) {
		t.Fatalf("resume err = %v, want superseded refusal naming %s", err, newer)
	}
	if got := stateOfRun(t, eng, older).Name(); got != "halted:"+run.ReasonOperatorHalt {
		t.Fatalf("older state = %s, want its operator halt", got)
	}
	if calls := ag.recorded(); len(calls) != 0 {
		t.Fatalf("agent calls = %+v, want none", calls)
	}
	if got := cdt965ResumeRefusalCount(t, eng, older, newer); got != 1 {
		t.Fatalf("refusal rows = %d, want 1", got)
	}
}

func TestCDT965DeployResumeR3R8ResumesOnlyLiveAttempt(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-R3-R8"
	const older, newer = ticket + "-r3", ticket + "-r8"
	cdt918SeedRunning(t, eng, older, ticket, cdt918Premise, "sess-old")
	cdt918Halt(t, eng, older, run.ReasonPremiseUndelivered)
	cdt920SeedParked(t, eng, newer, ticket, "sess-live")
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	rel := releaseRef{Version: "v9.9.66", SHA: "0123456789abcdef"}

	_, _ = c.ScanPremiseUndelivered(context.Background())
	_ = c.resumeDeployRuns(context.Background(), rel, []string{newer}, nil)
	if got := stateOfRun(t, eng, older).Name(); got != "halted:"+run.ReasonPremiseUndelivered {
		t.Fatalf("older state = %s, want its original halt", got)
	}
	if got := stateOfRun(t, eng, newer).Name(); got != string(journal.StatusRunning) {
		t.Fatalf("newer state = %s, want running", got)
	}
	calls := ag.recorded()
	if len(calls) != 1 || calls[0].RunID != newer {
		t.Fatalf("agent calls = %+v, want only %s", calls, newer)
	}
	if !cdt920RepairNamed(t, eng, older, recoveryTarget(LadderPremiseUndelivered), newer) {
		t.Fatalf("older attempt was not skipped with the live %s named", newer)
	}
}

// Keep the assertion helper local to this file's test imports small.
func reflectDeepEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}
