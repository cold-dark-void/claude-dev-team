package chief

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt965SeedCompleted(t *testing.T, eng *journal.Engine, runID, ticket string) {
	t.Helper()
	cdt918SeedRunning(t, eng, runID, ticket, cdt918Premise, "")
	st := stateOfRun(t, eng, runID)
	if err := run.New(eng, runID).Complete(context.Background(), st.Owner, st.Token, nil, nil); err != nil {
		t.Fatalf("complete %s: %v", runID, err)
	}
}

func cdt965SeedStalled(t *testing.T, eng *journal.Engine, runID, ticket, sessionID string) {
	t.Helper()
	cdt918SeedRunning(t, eng, runID, ticket, cdt918Premise, sessionID)
	cdt918Halt(t, eng, runID, run.ReasonStalled)
}

func cdt965SeedClaimed(t *testing.T, eng *journal.Engine, runID, ticket string) {
	t.Helper()
	m := run.New(eng, runID)
	if _, err := m.ClaimWithPremise(context.Background(), takeoverOwner, ticket,
		"orchestrate", takeoverModel, cdt918Premise); err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
}

func cdt965NonRepairCounts(t *testing.T, eng *journal.Engine, runID string) map[string]int {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, ev := range events {
		if ev.Kind == journal.KindRepair {
			continue
		}
		key := string(ev.Kind)
		if ev.Kind == journal.KindSideEffect {
			var effect journal.Effect
			if json.Unmarshal(ev.Payload, &effect) == nil {
				key += ":" + effect.Effect
			}
		}
		out[key]++
	}
	return out
}

func cdt965TakeoverSkipSteps(t *testing.T, eng *journal.Engine, runID string) []RecoveryStep {
	t.Helper()
	var out []RecoveryStep
	for _, step := range recoveryStepsOf(stateOfRun(t, eng, runID)) {
		if step.Ladder == "takeover" && step.Step == stepSuperseded &&
			step.Outcome == "skipped" && step.Episode == "superseded:"+runID {
			out = append(out, step)
		}
	}
	return out
}

func cdt965TakeoverLine(lines []TakeoverRun, runID string) (TakeoverRun, bool) {
	for _, line := range lines {
		if line.RunID == runID {
			return line, true
		}
	}
	return TakeoverRun{}, false
}

func cdt965AssertNoOpenSlot(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	if slot := slotOf(t, eng, runID); slot == "held" || slot == "waiting" {
		t.Fatalf("%s slot = %s, want no held or waiting slot", runID, slot)
	}
}

func TestCDT965TakeoverSkipsSupersededStalledAttemptOnce(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	const ticket = "CDT-965-BOOT"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt965SeedStalled(t, eng, older, ticket, "")
	cdt965SeedCompleted(t, eng, newer, ticket)
	ag := &takeoverAgent{}
	phone := &fakePhone{}
	c := newTakeoverChief(t, eng, ag, phone)
	clock := takeoverClock(30 * time.Second)
	c.Now, ag.now = clock, clock
	before := cdt965NonRepairCounts(t, eng, older)

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	line, ok := cdt965TakeoverLine(rep.Skipped, older)
	if !ok || !strings.Contains(line.Reason, newer) {
		t.Fatalf("skipped report = %+v, want %s superseded by %s", rep.Skipped, older, newer)
	}
	if got := stateOfRun(t, eng, older).Name(); got != stalledState {
		t.Fatalf("older state = %s, want %s", got, stalledState)
	}
	if after := cdt965NonRepairCounts(t, eng, older); !reflect.DeepEqual(after, before) {
		t.Fatalf("non-repair rows changed: before=%v after=%v", before, after)
	}
	cdt965AssertNoOpenSlot(t, eng, older)
	steps := cdt965TakeoverSkipSteps(t, eng, older)
	if len(steps) != 1 || !strings.Contains(steps[0].Detail, newer) {
		t.Fatalf("takeover skip steps = %+v, want one naming %s", steps, newer)
	}
	checks, err := c.Checks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	foundCheck := false
	for _, check := range checks {
		if check.RunID == older && strings.Contains(strings.Join(check.Takeover, " "), newer) {
			foundCheck = true
		}
	}
	if !foundCheck {
		t.Fatalf("GET checks has no superseded takeover line for %s: %+v", older, checks)
	}

	if _, err := c.TakeoverScan(context.Background()); err != nil {
		t.Fatal(err)
	}
	restarted := newTakeoverChief(t, eng, ag, phone)
	restarted.Now = clock
	if _, err := restarted.TakeoverScan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := len(cdt965TakeoverSkipSteps(t, eng, older)); got != 1 {
		t.Fatalf("skip rows after retick and restart = %d, want 1", got)
	}
}

func TestCDT965TakeoverAdoptsOnlyLiveNewerAttempt(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	const ticket = "CDT-965-LIVE"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt965SeedStalled(t, eng, older, ticket, "")
	cdt918SeedRunning(t, eng, newer, ticket, cdt918Premise, "")
	ag := &takeoverAgent{}
	c := newTakeoverChief(t, eng, ag, &fakePhone{})
	clock := takeoverClock(30 * time.Second)
	c.Now, ag.now = clock, clock

	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cdt965TakeoverLine(rep.Taken, newer); !ok {
		t.Fatalf("taken = %+v, want %s", rep.Taken, newer)
	}
	if _, ok := cdt965TakeoverLine(rep.Skipped, older); !ok {
		t.Fatalf("skipped = %+v, want %s", rep.Skipped, older)
	}
	calls := ag.recorded()
	if len(calls) != 1 || calls[0].RunID != newer {
		t.Fatalf("agent calls = %+v, want only %s", calls, newer)
	}
	if got := stateOfRun(t, eng, older).Name(); got != stalledState {
		t.Fatalf("older state = %s, want halted:stalled", got)
	}
	if got := stateOfRun(t, eng, newer).Name(); got != string(journal.StatusRunning) {
		t.Fatalf("newer state = %s, want running", got)
	}
	if steps := cdt965TakeoverSkipSteps(t, eng, older); len(steps) != 1 ||
		!strings.Contains(steps[0].Detail, newer) {
		t.Fatalf("older skip steps = %+v, want one naming %s", steps, newer)
	}
}

func TestCDT965TakeoverSkipsSupersededRunningAndClaimed(t *testing.T) {
	for _, tc := range []struct {
		name string
		seed func(*testing.T, *journal.Engine, string, string)
	}{
		{name: "running", seed: func(t *testing.T, eng *journal.Engine, id, ticket string) {
			cdt918SeedRunning(t, eng, id, ticket, cdt918Premise, "")
		}},
		{name: "claimed", seed: cdt965SeedClaimed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = captureTakeoverLog(t)
			eng := newEngine(t)
			ticket := "CDT-965-" + strings.ToUpper(tc.name)
			older, newer := ticket+"-r3", ticket+"-r4"
			tc.seed(t, eng, older, ticket)
			cdt965SeedCompleted(t, eng, newer, ticket)
			ag := &takeoverAgent{}
			c := newTakeoverChief(t, eng, ag, &fakePhone{})
			clock := takeoverClock(30 * time.Second)
			c.Now, ag.now = clock, clock
			before := cdt965NonRepairCounts(t, eng, older)

			rep, err := c.TakeoverScan(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			line, ok := cdt965TakeoverLine(rep.Skipped, older)
			if !ok || !strings.Contains(line.Reason, newer) {
				t.Fatalf("report = %+v, want %s skipped by %s", rep, older, newer)
			}
			if after := cdt965NonRepairCounts(t, eng, older); !reflect.DeepEqual(after, before) {
				t.Fatalf("non-repair rows changed: before=%v after=%v", before, after)
			}
			if len(ag.recorded()) != 0 {
				t.Fatalf("agent calls = %+v, want none", ag.recorded())
			}
			cdt965AssertNoOpenSlot(t, eng, older)
			if steps := cdt965TakeoverSkipSteps(t, eng, older); len(steps) != 1 ||
				!strings.Contains(steps[0].Detail, newer) {
				t.Fatalf("skip steps = %+v, want one naming %s", steps, newer)
			}
		})
	}
}

func TestCDT965TakeoverOneRechecksSupersededBeforeActing(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	const ticket = "CDT-965-RECHECK"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt965SeedStalled(t, eng, older, ticket, "")
	ag := &takeoverAgent{}
	c := newTakeoverChief(t, eng, ag, &fakePhone{})
	clock := takeoverClock(30 * time.Second)
	c.Now, ag.now = clock, clock
	cands, err := c.takeoverSet(context.Background())
	if err != nil || len(cands) != 1 {
		t.Fatalf("initial candidates = %+v, %v; want only the older attempt", cands, err)
	}
	cdt965SeedCompleted(t, eng, newer, ticket)
	before := cdt965NonRepairCounts(t, eng, older)

	line := c.takeoverOne(context.Background(), cands[0])
	if line.Outcome != TakeoverSkipped || !strings.Contains(line.Reason, newer) {
		t.Fatalf("takeoverOne = %+v, want skipped by %s", line, newer)
	}
	if calls := ag.recorded(); len(calls) != 0 {
		t.Fatalf("agent calls = %+v, want none", calls)
	}
	if after := cdt965NonRepairCounts(t, eng, older); !reflect.DeepEqual(after, before) {
		t.Fatalf("non-repair rows changed: before=%v after=%v", before, after)
	}
	if steps := cdt965TakeoverSkipSteps(t, eng, older); len(steps) != 1 ||
		!strings.Contains(steps[0].Detail, newer) {
		t.Fatalf("skip steps = %+v, want one naming %s", steps, newer)
	}
}

func TestCDT965TakeoverKeepsCarrierAndHighestAttempt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		newerEnd string
	}{
		{name: "highest attempt"},
		{name: "failed higher attempt", newerEnd: "failed"},
		{name: "operator halt higher attempt", newerEnd: "operator_halt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = captureTakeoverLog(t)
			eng := newEngine(t)
			ticket := "CDT-965-CARRIER-" + strings.ReplaceAll(strings.ToUpper(tc.name), " ", "-")
			older := ticket + "-r3"
			cdt965SeedStalled(t, eng, older, ticket, "")
			if tc.newerEnd != "" {
				newer := ticket + "-r4"
				cdt918SeedRunning(t, eng, newer, ticket, cdt918Premise, "")
				st := stateOfRun(t, eng, newer)
				m := run.New(eng, newer)
				var err error
				if tc.newerEnd == "failed" {
					err = m.Fail(context.Background(), st.Owner, st.Token, "fixture")
				} else {
					err = m.Halt(context.Background(), st.Owner, st.Token, run.ReasonOperatorHalt, "fixture")
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			ag := &takeoverAgent{}
			c := newTakeoverChief(t, eng, ag, &fakePhone{})
			clock := takeoverClock(30 * time.Second)
			c.Now, ag.now = clock, clock
			rep, err := c.TakeoverScan(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := cdt965TakeoverLine(rep.Taken, older); !ok {
				t.Fatalf("taken = %+v, want carrier %s", rep.Taken, older)
			}
			if _, ok := cdt965TakeoverLine(rep.Skipped, older); ok {
				t.Fatalf("carrier was skipped: %+v", rep.Skipped)
			}
			if calls := ag.recorded(); len(calls) != 1 || calls[0].RunID != older {
				t.Fatalf("agent calls = %+v, want only %s", calls, older)
			}
		})
	}
}

func TestCDT965SupersededStalledHaltDoesNotPage(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-HALT"
	const older, newer = ticket + "-r3", ticket + "-r4"
	cdt965SeedStalled(t, eng, older, ticket, "")
	cdt965SeedCompleted(t, eng, newer, ticket)
	phone := &fakePhone{}
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, phone)
	if _, err := c.ScanHalts(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pages := phone.recorded(); len(pages) != 0 {
		t.Fatalf("pages = %v, want none", pages)
	}
	path, err := c.notifyPath()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(raw) != 0 {
		t.Fatalf("notify record = %s, want no pair", raw)
	}
	rows := servedRuns(t, c)
	if rows[older].SupersededBy != newer || rows[older].NeedsOperator {
		t.Fatalf("board row = %+v, want superseded by %s without needs_operator", rows[older], newer)
	}
}

func TestCDT965UnsupersededStalledHaltStillPagesOnce(t *testing.T) {
	eng := newEngine(t)
	const ticket = "CDT-965-PAGE"
	older := ticket + "-r3"
	cdt965SeedStalled(t, eng, older, ticket, "")
	phone := &fakePhone{}
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, phone)
	for i := 0; i < 2; i++ {
		if _, err := c.ScanHalts(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if pages := phone.recorded(); len(pages) != 1 {
		t.Fatalf("pages after two scans = %d, want one", len(pages))
	}
}

func TestCDT965TakeoverPropagatesStateReadErrors(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	const ticket = "CDT-965-READ-ERROR"
	cdt965SeedStalled(t, eng, ticket+"-r3", ticket, "")
	cdt965SeedCompleted(t, eng, ticket+"-r4", ticket)
	ag := &takeoverAgent{}
	c := newTakeoverChief(t, eng, ag, &fakePhone{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.SetReadHook(func(stat journal.ReadStat) {
		if stat.RunID != "" {
			cancel()
		}
	})
	defer eng.SetReadHook(nil)

	_, err := c.takeoverSet(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("takeoverSet err = %v, want the state read error", err)
	}
}
