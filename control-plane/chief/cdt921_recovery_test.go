package chief

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt921CorruptRunningRun(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	cdt921CorruptRunningRunForTicket(t, eng, runID, runID)
}

func cdt921CorruptRunningRunForTicket(t *testing.T, eng *journal.Engine, runID, ticket string) {
	t.Helper()
	ctx := context.Background()
	cdt918SeedRunning(t, eng, runID, ticket, cdt918Premise, "sess-921")
	m := run.New(eng, runID)
	st, err := m.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seq, _, err := m.Intent(ctx, st.Owner, st.Token, "cdt921:intent:"+runID, "cdt921.effect", map[string]any{"x": 1})
	if err != nil {
		t.Fatal(err)
	}
	_ = seq
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.effect", IntentSeq: 999999, Outcome: json.RawMessage(`{"unknown":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, ev); err != nil {
		t.Fatal(err)
	}
}

func cdt921RawRows(t *testing.T, eng *journal.Engine, runID string, kind journal.Kind) []journal.Event {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []journal.Event
	for _, ev := range events {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

func TestCDT921ReplayFailingSiblingDoesNotRefuseResume(t *testing.T) {
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	const ticket = "CDT-921-SIBLING"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-old")
	cdt918Halt(t, eng, ticket, run.ReasonPremiseUndelivered)
	cdt921CorruptRunningRunForTicket(t, eng, ticket+"-r8", ticket)
	if _, err := c.Resume(context.Background(), ticket); err != nil {
		t.Fatalf("Resume with replay-failing sibling: %v", err)
	}
}

func TestCDT921ReplayFailingSiblingDoesNotRefuseRetry(t *testing.T) {
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	const ticket = "CDT-921-RETRY-SIBLING"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-old")
	cdt918Halt(t, eng, ticket, run.ReasonPremiseUndelivered)
	cdt921CorruptRunningRunForTicket(t, eng, ticket+"-r8", ticket)
	res, err := c.Retry(context.Background(), ticket, "")
	if err != nil {
		t.Fatalf("Retry with replay-failing sibling: %v", err)
	}
	if res.RunID != ticket+"-r9" {
		t.Fatalf("retry run = %s, want the next attempt after the raw r8", res.RunID)
	}
}

func TestCDT921SessionBearingHaltedResumeIgnoresSessionlessSibling(t *testing.T) {
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	const ticket = "CDT-921-SESSION"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-old")
	cdt918Halt(t, eng, ticket, run.ReasonPremiseUndelivered)
	cdt918SeedRunning(t, eng, ticket+"-r8", ticket, cdt918Premise, "")
	if _, err := c.Resume(context.Background(), ticket); err != nil {
		t.Fatalf("Resume session-bearing halted run beside sessionless sibling: %v", err)
	}
}

func TestCDT921StopAndSuspendUseRawRecoveryWrites(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
	}{{"stop", true}, {"suspend", false}} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newActionsChief(t, eng, &actionsAgent{})
			runID := "CDT-921-RAW-" + tc.name
			cdt921CorruptRunningRun(t, eng, runID)
			if tc.stop {
				res, err := c.Stop(context.Background(), runID)
				if err != nil || res.Halted != run.ReasonOperatorHalt {
					t.Fatalf("Stop = %+v, %v", res, err)
				}
				rows := cdt921RawRows(t, eng, runID, journal.KindRunHalted)
				if len(rows) != 1 {
					t.Fatalf("halt rows = %d, want one", len(rows))
				}
				var p journal.HaltPayload
				if err := json.Unmarshal(rows[0].Payload, &p); err != nil {
					t.Fatal(err)
				}
				if p.Reason != run.ReasonOperatorHalt || p.RetryBudget != 0 || p.RetryRemaining != 0 {
					t.Fatalf("halt payload = %+v", p)
				}
				if _, err := c.Stop(context.Background(), runID); err != nil {
					t.Fatalf("re-stop: %v", err)
				}
				if got := len(cdt921RawRows(t, eng, runID, journal.KindRunHalted)); got != 1 {
					t.Fatalf("re-stop wrote %d halt rows", got)
				}
			} else {
				res, err := c.Suspend(context.Background(), runID, true)
				if err != nil || !res.Suspended {
					t.Fatalf("Suspend = %+v, %v", res, err)
				}
				if got := len(cdt921RawRows(t, eng, runID, journal.KindRunSuspended)); got != 1 {
					t.Fatalf("suspend rows = %d, want one", got)
				}
			}
		})
	}
}

func TestCDT921StopDoesNotMaskAdapterFailure(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-921-STOP-ERROR"
	cdt921CorruptRunningRun(t, eng, runID)
	want := errors.New("stop failed")
	ag := &actionsAgent{stopErrs: map[string]error{runID: want}}
	c := newActionsChief(t, eng, ag)
	if _, err := c.Stop(context.Background(), runID); !errors.Is(err, want) {
		t.Fatalf("Stop = %v, want adapter error %v", err, want)
	}
	if got := len(cdt921RawRows(t, eng, runID, journal.KindRunHalted)); got != 0 {
		t.Fatalf("adapter refusal wrote %d halt rows, want none", got)
	}
}

func TestCDT921RawStopAndSuspendCloseWaitingSlot(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
	}{{"stop", true}, {"suspend", false}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			eng := newEngine(t)
			c := newActionsChief(t, eng, &actionsAgent{})
			q := queue.New(eng)
			c.Queue = q
			root, err := journal.MROOT()
			if err != nil {
				t.Fatal(err)
			}
			writeModelMap(t, root, `{"version":1,"concurrency":1}`)

			holder := "CDT-921-HOLDER-" + tc.name
			cdt918SeedRunning(t, eng, holder, holder, cdt918Premise, "sess-holder")
			hst := stateOfRun(t, eng, holder)
			if granted, err := q.Grant(ctx, hst.Owner, hst.Token, queue.Request{
				RunID: holder, Runner: holder, Model: "sonnet", Host: "grok",
			}); err != nil || !granted {
				t.Fatalf("holder grant = %v, %v", granted, err)
			}

			runID := "CDT-921-WAIT-" + tc.name
			cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-wait")
			st := stateOfRun(t, eng, runID)
			if granted, err := q.Grant(ctx, st.Owner, st.Token, queue.Request{
				RunID: runID, Runner: runID, Model: "sonnet", Host: "grok",
			}); err != nil || granted {
				t.Fatalf("waiting grant = %v, %v", granted, err)
			}
			ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
				Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := eng.Append(ctx, ev); err != nil {
				t.Fatal(err)
			}

			if tc.stop {
				res, err := c.Stop(ctx, runID)
				if err != nil || res.Halted != run.ReasonOperatorHalt {
					t.Fatalf("Stop = %+v, %v", res, err)
				}
			} else if res, err := c.Suspend(ctx, runID, true); err != nil || !res.Suspended {
				t.Fatalf("Suspend = %+v, %v", res, err)
			}
			slots, err := q.Slots(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, slot := range slots {
				if slot.RunID == runID && slot.State != queue.SlotReleased {
					t.Fatalf("slot after raw recovery = %+v, want released", slot)
				}
			}
			events, err := eng.Events(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			closed := false
			for _, ev := range events {
				var ef journal.Effect
				if ev.Kind != journal.KindSideEffect || json.Unmarshal(ev.Payload, &ef) != nil ||
					ef.Effect != queue.EffectWait || ef.IntentSeq == 0 {
					continue
				}
				var outcome struct {
					Granted  bool `json:"granted"`
					Released bool `json:"released"`
				}
				if json.Unmarshal(ef.Outcome, &outcome) == nil && outcome.Released && !outcome.Granted {
					closed = true
				}
			}
			if !closed {
				t.Fatal("raw recovery left no released wait outcome")
			}
		})
	}
}

func TestCDT921StoppedReplayFailingReleaseEpisodeStaysDismissed(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	f.git.head = strings.Repeat("7", 40)
	f.git.status = " M control-plane/chief/chief.go\n"
	f.scan()
	bad, err := journal.NewEvent(cdt861Episode, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.Append(f.ctx, bad); err != nil {
		t.Fatal(err)
	}
	if res, err := f.c.Stop(f.ctx, cdt861Episode); err != nil || res.Halted != run.ReasonOperatorHalt {
		t.Fatalf("Stop replay-failing episode = %+v, %v", res, err)
	}
	raw, replayErr := run.New(f.eng, cdt861Episode).RawState(f.ctx)
	if replayErr == nil || raw == nil || raw.Name() != "halted:operator_halt" {
		t.Fatalf("raw episode = %+v, %v; want halted:operator_halt", raw, replayErr)
	}
	before := len(cdt921RawRows(t, f.eng, cdt861Episode, journal.KindRepair))
	f.reboot()
	f.move(stepTickCDT861)
	rep := f.scan()
	if !strings.Contains(rep.Reason, "stopped") {
		t.Fatalf("scan after stopped replay-failing episode = %+v, want stopped reason", rep)
	}
	if after := len(cdt921RawRows(t, f.eng, cdt861Episode, journal.KindRepair)); after != before {
		t.Fatalf("stopped episode repair rows = %d, want stable %d", after, before)
	}
	if ep := releaseEpisodeOf(raw); ep == nil || ep.Question != "" {
		t.Fatalf("stopped replay-failing episode still serves a question: %+v", ep)
	}
	if rs, ok := f.runRow(cdt861Episode); !ok || rs.NeedsOperator {
		t.Fatalf("stopped replay-failing episode board row = %+v, %v; want no needs_operator", rs, ok)
	}
}

func TestCDT921DeploySelectionSkipsReplayFailingAttempt(t *testing.T) {
	ctx := context.Background()
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const ticket = "CDT-921-DEPLOY"
	older, newer := ticket, ticket+"-r8"
	cdt920SeedParked(t, eng, older, ticket, "sess-older")
	cdt920SeedParked(t, eng, newer, ticket, "sess-newer")
	ev, err := journal.NewEvent(newer, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, ev); err != nil {
		t.Fatal(err)
	}
	rel := releaseRef{Version: "v9.9.21", SHA: "0123456789abcdef"}

	_ = c.resumeDeployRuns(ctx, rel, []string{newer, older}, nil)
	if got := stateOfRun(t, eng, older).Name(); got != string(journal.StatusRunning) {
		t.Fatalf("healthy suspended attempt = %s, want running", got)
	}
	raw, replayErr := run.New(eng, newer).RawState(ctx)
	if replayErr == nil || raw == nil {
		t.Fatalf("raw recovery = %+v, %v; want a replay error beside suspended state", raw, replayErr)
	}
	if !raw.IsSuspended() {
		t.Fatalf("replay-failing attempt = %s, want suspended", raw.Name())
	}
	for _, call := range ag.recorded() {
		if call.RunID != older {
			t.Fatalf("deploy resumed %s, want only %s", call.RunID, older)
		}
	}
}

// CDT-920 AC2/AC6 + CDT-921 AC3/AC5: a run the deploy suspended before its
// journal broke is answered as skipped, while its startup halt stays visible.
func TestCDT921ReplayFailingSuspendedAttemptDoesNotBlockEpisodeClose(t *testing.T) {
	f := cdt861DeployFixture(t, "CDT-870")
	const bad = "CDT-870-r3"
	f.seedRun(bad, "CDT-870")
	f.scan() // the deploy suspends both attempts and records its spawn

	ev, err := journal.NewEvent(bad, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.unknown", IntentSeq: 999999, Outcome: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.Append(f.ctx, ev); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.ScanJournalConsistency(f.ctx); err != nil {
		t.Fatalf("startup self-check: %v", err)
	}
	f.reboot()
	f.scan()

	if n := f.stepKeyCount(cdt861Episode, stepResume, resumeSkippedKey+bad); n != 1 {
		t.Fatalf("skip rows for replay-failing suspended attempt = %d, want one: %+v",
			n, f.stepsOf(cdt861Episode))
	}
	if got := f.stateOf("CDT-870"); got != "running" {
		t.Fatalf("healthy attempt = %s, want running", got)
	}
	raw, replayErr := run.New(f.eng, bad).RawState(f.ctx)
	if replayErr == nil || raw == nil || raw.Name() != "halted:journal_inconsistent" {
		t.Fatalf("replay-failing attempt = %+v, %v; want its startup halt", raw, replayErr)
	}
	if rs, ok := f.runRow(bad); !ok || !rs.NeedsOperator {
		t.Fatalf("replay-failing attempt board row = %+v, %v; want needs_operator", rs, ok)
	}

	f.move(30 * time.Second)
	f.progress("CDT-870")
	f.scan()
	if _, ok := f.stepDetail(cdt861Episode, stepClear, "complete"); !ok {
		t.Fatalf("the replay-failing skipped attempt blocked the episode close: %+v",
			f.stepsOf(cdt861Episode))
	}
	if got := f.episodeState(cdt861Episode).Name(); got != "completed" {
		t.Fatalf("episode state = %s, want completed", got)
	}
}
