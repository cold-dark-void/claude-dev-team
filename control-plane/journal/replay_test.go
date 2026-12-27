package journal

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// seed builds a full lifecycle through the engine and returns the rows back, so
// every replay test runs on real journal rows.
func seed(t *testing.T, runID string) []Event {
	t.Helper()
	e, err := OpenPath(context.Background(), filepath.Join(t.TempDir(), "run.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })

	add := func(kind Kind, payload any) {
		t.Helper()
		if _, _, err := e.AppendChecked(context.Background(), mustEvent(t, runID, kind, payload)); err != nil {
			t.Fatalf("append %s: %v", kind, err)
		}
	}
	addKey := func(kind Kind, payload any, key string) {
		t.Helper()
		ev := mustEvent(t, runID, kind, payload)
		ev.IdempotencyKey = key
		if _, _, err := e.AppendChecked(context.Background(), ev); err != nil {
			t.Fatalf("append %s: %v", kind, err)
		}
	}

	add(KindRunClaimed, ClaimPayload{Owner: "w1", Token: 1, Ticket: runID,
		Workflow: "orchestrate", Model: "opus"})
	add(KindRunStarted, StartPayload{StallLimitS: 270, Model: "opus",
		WallclockCapS: 3600, IterationCapS: 7200})
	add(KindStintStarted, StintPayload{Stint: 1, Label: "wave 1"})
	add(KindHeartbeat, HeartbeatPayload{Owner: "w1", Token: 1})

	// A side effect that closed, and one that did not (the crash window).
	intent := mustEvent(t, runID, KindSideEffect, Effect{Effect: "push",
		Intent: json.RawMessage(`{"sha":"abc123"}`)})
	intent.IdempotencyKey = runID + ":push:abc123"
	if _, _, err := e.AppendChecked(context.Background(), intent); err != nil {
		t.Fatalf("append intent: %v", err)
	}
	pushSeq := intent.Seq
	outcome := mustEvent(t, runID, KindSideEffect, Effect{Effect: "push",
		Outcome:   json.RawMessage(`{"pushed":true}`),
		IntentSeq: pushSeq})
	// AppendChecked fills nothing in: read the seq back from the journal.
	rows, err := e.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.IdempotencyKey == intent.IdempotencyKey {
			outcome.Payload = mustJSON(t, Effect{Effect: "push",
				Outcome: json.RawMessage(`{"pushed":true}`), IntentSeq: r.Seq})
		}
	}
	if _, _, err := e.AppendChecked(context.Background(), outcome); err != nil {
		t.Fatalf("append outcome: %v", err)
	}
	addKey(KindSideEffect, Effect{Effect: "pr",
		Intent: json.RawMessage(`{"title":"ship"}`)}, runID+":pr:ship")

	add(KindStintStarted, StintPayload{Stint: 2, Label: "wave 2"})
	add(KindRepair, RepairPayload{Target: "branch feat/x",
		Observation: "branch ahead of the journal", Action: "reset worktree to HEAD"})

	// Two halts of the same reason, each resumed inside the budget.
	add(KindRunHalted, HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 2})
	add(KindRunResumed, ResumePayload{Reason: "stalled"})
	add(KindRunHalted, HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 1})
	add(KindRunResumed, ResumePayload{Reason: "stalled"})

	// A takeover, then completion with a card reference.
	add(KindLeaseAcquire, LeasePayload{Owner: "w2", Token: 2, Reason: "takeover"})
	done := mustEvent(t, runID, KindRunCompleted, CompletePayload{
		Result: json.RawMessage(`{"sha":"abc123"}`)})
	done.Card = &CardRef{Path: ".claude/autopilot/" + runID + ".jsonl",
		TS: "2026-11-16T00:00:00Z", RunID: runID}
	if _, _, err := e.AppendChecked(context.Background(), done); err != nil {
		t.Fatalf("append completed: %v", err)
	}

	events, err := e.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("seed wrote no rows")
	}
	return events
}

func mustEvent(t *testing.T, runID string, kind Kind, payload any) Event {
	t.Helper()
	ev, err := NewEvent(runID, kind, payload)
	if err != nil {
		t.Fatalf("NewEvent(%s): %v", kind, err)
	}
	return ev
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// AC1: state is pure replay, and a mid-replay snapshot replays forward to the
// same state as the full log.
func TestReplayDeterminism(t *testing.T) {
	events := seed(t, "CDT-643")

	first, err := Replay(events)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	second, err := Replay(events)
	if err != nil {
		t.Fatalf("Replay (second): %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("two replays of one journal differ:\n%+v\n%+v", first, second)
	}
	if a, b := mustJSON(t, first), mustJSON(t, second); string(a) != string(b) {
		t.Fatalf("state JSON differs:\n%s\n%s", a, b)
	}

	// Mutating the input order must not produce a state at all: replay is
	// seq-ordered, and a log out of order is a corrupt journal.
	reversed := append([]Event(nil), events...)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	if _, err := Replay(reversed); err == nil {
		t.Fatal("Replay accepted a reversed log")
	}

	// Snapshot property: replay(prefix), then replay the rest forward, equals
	// the full replay — at every split point.
	for k := 0; k <= len(events); k++ {
		base, err := Replay(events[:k])
		if err != nil {
			t.Fatalf("Replay(prefix %d): %v", k, err)
		}
		// base must not be modified by the continuation.
		before := string(mustJSON(t, base))
		got, err := ReplayFrom(base, events[k:])
		if err != nil {
			t.Fatalf("ReplayFrom(from %d): %v", k, err)
		}
		if after := string(mustJSON(t, base)); after != before {
			t.Fatalf("ReplayFrom mutated the snapshot at split %d:\nbefore %s\nafter  %s", k, before, after)
		}
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("ReplayFrom from split %d != full replay:\n%+v", k, got)
		}
	}
}

// AC1, AC3, AC5, AC6 in one state: the projection is complete and total over
// every kind the schema allows.
func TestReplayProjectsEveryKind(t *testing.T) {
	events := seed(t, "CDT-643")
	st, err := Replay(events)
	if err != nil {
		t.Fatal(err)
	}

	if st.RunID != "CDT-643" || st.Name() != "completed" || !st.IsTerminal() {
		t.Fatalf("state = %+v name %s", st, st.Name())
	}
	if st.Owner != "w2" || st.Token != 2 {
		t.Fatalf("owner/token = %q/%d, want w2/2", st.Owner, st.Token)
	}
	if st.Ticket != "CDT-643" || st.Workflow != "orchestrate" || st.Model != "opus" {
		t.Fatalf("identity = %+v", st)
	}
	if st.Stint != 2 {
		t.Errorf("stint = %d, want 2", st.Stint)
	}
	if st.StallLimitS != 270 {
		t.Errorf("stall limit = %d, want 270", st.StallLimitS)
	}
	if st.WallclockCapS != 3600 || st.IterationCapS != 7200 {
		t.Errorf("caps = %d/%d, want 3600/7200", st.WallclockCapS, st.IterationCapS)
	}
	// SPEC-044 CDT-719 AC1, as extended by CDT-731 AC3 and CDT-751 AC2: the
	// attempt boundary is the last run_resumed row's ts — every resume opens
	// the next attempt (applyResume). The seed carries two resumes, so read
	// the boundary row back from the journal: stamps are RFC3339 second
	// precision and the seed appends in one burst, so no wall-clock constant
	// can name the row (CDT-820 AC1).
	lastResume := ""
	for _, ev := range events {
		if ev.Kind == KindRunResumed {
			lastResume = ev.TS
		}
	}
	if lastResume == "" {
		t.Fatal("seed carried no run_resumed row")
	}
	if st.AttemptTS == "" || st.AttemptTS != lastResume {
		t.Errorf("attempt boundary = %q, want the last run_resumed ts %q", st.AttemptTS, lastResume)
	}
	if len(st.Halts) != 2 || st.Halt != nil {
		t.Errorf("halts = %+v, halt = %+v", st.Halts, st.Halt)
	}
	if len(st.Repairs) != 1 {
		t.Errorf("repairs = %+v, want 1", st.Repairs)
	}
	if st.LeaseTakeovers != 1 {
		t.Errorf("takeovers = %d, want 1", st.LeaseTakeovers)
	}
	if st.EventCount != int64(len(seed(t, "CDT-643"))) {
		t.Errorf("event count = %d, want %d", st.EventCount, len(seed(t, "CDT-643")))
	}
	if st.Result == nil || string(st.Result) != `{"sha":"abc123"}` {
		t.Errorf("result = %s", st.Result)
	}

	// The resolved effect and the pending effect (AC3 + AC5).
	if len(st.Effects) != 2 {
		t.Fatalf("effects = %+v, want 2", st.Effects)
	}
	if st.Effects[0].Pending() {
		t.Errorf("the push effect must be resolved: %+v", st.Effects[0])
	}
	if st.Effects[0].OutcomeSeq == 0 || st.Effects[0].OutcomeTS == "" {
		t.Errorf("push outcome not recorded: %+v", st.Effects[0])
	}
	pending := st.PendingEffects()
	if len(pending) != 1 || pending[0].Effect != "pr" {
		t.Fatalf("pending effects = %+v, want the open pr intent", pending)
	}
	if _, ok := st.EffectByKey("CDT-643:pr:ship"); !ok {
		t.Error("EffectByKey missed the pr intent")
	}

	// The card reference rode through the round trip.
	if st.Effects[1].Card != nil {
		t.Error("a card reference appeared on an event that carried none")
	}
}

func TestReplayRefusesIllegalJournals(t *testing.T) {
	base := seed(t, "CDT-643")

	cases := []struct {
		name  string
		event Event
		want  error
	}{
		{"event after terminal", Event{
			TS: "2026-11-16T00:00:00Z", RunID: "CDT-643", Kind: KindHeartbeat,
			Payload: mustJSON(t, HeartbeatPayload{Owner: "w2", Token: 2}),
		}, ErrTerminalState},
		{"second completion", Event{
			TS: "2026-11-16T00:00:00Z", RunID: "CDT-643", Kind: KindRunCompleted,
			Payload: mustJSON(t, CompletePayload{}),
		}, ErrTerminalState},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := append(append([]Event(nil), base...), tc.event)
			_, err := Replay(events)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Replay err = %v, want %v", err, tc.want)
			}
		})
	}
}

// SPEC-044 CDT-671 AC2: the last session output time is its own row, never a
// heartbeat row. Replay carries it on the state and leaves the liveness
// reading alone, so the watchdog cannot ride on it.
func TestReplayCarriesTheProgressTime(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	beat := Event{Seq: 3, TS: "2026-11-16T00:01:00Z", RunID: "A", Kind: KindHeartbeat,
		Payload: mustJSON(t, HeartbeatPayload{Owner: "w", Token: 1})}
	prog := Event{Seq: 4, TS: "2026-11-16T00:02:00Z", RunID: "A", Kind: KindRunProgress,
		Payload: mustJSON(t, ProgressPayload{LastOutputTS: "2026-11-16T00:01:30Z"})}

	st, err := Replay([]Event{claim, start, beat, prog})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if st.ProgressTS != "2026-11-16T00:01:30Z" {
		t.Errorf("progress time = %q, want the captured output time", st.ProgressTS)
	}
	if st.HeartbeatTS != "2026-11-16T00:01:00Z" {
		t.Errorf("heartbeat time = %q, want the beat's own row: a progress row is "+
			"never liveness", st.HeartbeatTS)
	}
	now := time.Date(2026, 11, 16, 0, 3, 0, 0, time.UTC)
	if got := st.SinceProgress(now); got != 90*time.Second {
		t.Errorf("SinceProgress = %s, want 90s", got)
	}
	if got := st.SinceHeartbeat(now); got != 120*time.Second {
		t.Errorf("SinceHeartbeat = %s, want 120s — unchanged by the progress row", got)
	}

	// The row is progress from running only: a claimed run has no session.
	early := Event{Seq: 2, TS: "2026-11-16T00:01:00Z", RunID: "A", Kind: KindRunProgress,
		Payload: mustJSON(t, ProgressPayload{LastOutputTS: "2026-11-16T00:01:00Z"})}
	if _, err := Replay([]Event{claim, early}); !errors.Is(err, ErrTransition) {
		t.Errorf("run_progress from claimed: err = %v, want %v", err, ErrTransition)
	}
	// A timestamp outside the canonical shape is refused, never guessed at.
	bad := Event{Seq: 3, TS: "2026-11-16T00:02:00Z", RunID: "A", Kind: KindRunProgress,
		Payload: mustJSON(t, ProgressPayload{LastOutputTS: "2026-11-16 00:01:30"})}
	if _, err := Replay([]Event{claim, start, bad}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("run_progress with a loose ts: err = %v, want %v",
			err, ErrReplayInconsistent)
	}
	// A journal written before CDT-671 carries no progress row and replays with
	// no progress time — the reading names the absence, never a guess.
	old, err := Replay([]Event{claim, start, beat})
	if err != nil {
		t.Fatalf("Replay of a pre-CDT-671 log: %v", err)
	}
	if old.ProgressTS != "" {
		t.Errorf("progress time = %q, want empty for a run that carries none",
			old.ProgressTS)
	}
	if d := old.SinceProgress(now); d != 0 {
		t.Errorf("SinceProgress of a run with no progress time = %s, want 0", d)
	}
}

// SPEC-044 CDT-671 AC3: the no-progress bound rides the run_started payload and
// replays onto the state, so the flag is judged from the journal. A row written
// before the knob exists carries no bound, and the reading says so.
func TestReplayCarriesTheNoProgressBound(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted,
		StartPayload{StallLimitS: 60, ProgressLimitS: 90}), 2)
	st, err := Replay([]Event{claim, start})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if st.ProgressLimitS != 90 {
		t.Errorf("no-progress bound = %d, want 90", st.ProgressLimitS)
	}
	if st.StallLimitS != 60 {
		t.Errorf("stall limit = %d, want 60 — the two limits stay separate", st.StallLimitS)
	}

	// The knob is optional and 0 is the unset encoding, so only a negative one
	// is inconsistent, and the knob-free payload keeps its pre-CDT-671 bytes.
	if got := string(mustJSON(t, StartPayload{StallLimitS: 60, Model: "opus"})); got !=
		`{"stall_limit_s":60,"model":"opus"}` {
		t.Fatalf("bound-free payload = %s, want the pre-CDT-671 bytes", got)
	}
	old := Event{Seq: 2, TS: "2026-11-16T00:00:00Z", RunID: "A", Kind: KindRunStarted,
		Payload: json.RawMessage(`{"stall_limit_s":60,"model":"opus"}`)}
	unset, err := Replay([]Event{claim, old})
	if err != nil {
		t.Fatalf("Replay of a bound-free start: %v", err)
	}
	if unset.ProgressLimitS != 0 {
		t.Errorf("no-progress bound = %d, want unset", unset.ProgressLimitS)
	}
	neg := mustSeq(t, mustEvent(t, "A", KindRunStarted,
		StartPayload{StallLimitS: 60, ProgressLimitS: -1}), 2)
	if _, err := Replay([]Event{claim, neg}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("negative bound: err = %v, want %v", err, ErrReplayInconsistent)
	}
}

// SPEC-044 CDT-719 AC1: the run's attempt boundary rides the replay — the ts of
// the run_started row — and run_resumed moves it, so the continuation of a
// resumed run is a new attempt with its own boundary.
func TestReplayCarriesTheAttemptBoundary(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1}), 1)
	start := Event{Seq: 2, TS: "2026-11-16T00:00:00Z", RunID: "A", Kind: KindRunStarted,
		Payload: mustJSON(t, StartPayload{StallLimitS: 60})}
	halt := Event{Seq: 3, TS: "2026-11-16T00:05:00Z", RunID: "A", Kind: KindRunHalted,
		Payload: mustJSON(t, HaltPayload{Reason: "workflow_halt",
			RetryBudget: 1, RetryRemaining: 1})}
	resume := Event{Seq: 4, TS: "2026-11-16T00:10:00Z", RunID: "A", Kind: KindRunResumed,
		Payload: mustJSON(t, ResumePayload{Reason: "workflow_halt"})}

	st, err := Replay([]Event{claim, start})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if st.AttemptTS != "2026-11-16T00:00:00Z" {
		t.Errorf("attempt boundary = %q, want the run_started row's ts", st.AttemptTS)
	}
	if !strings.Contains(string(mustJSON(t, st)), `"attempt_ts":"2026-11-16T00:00:00Z"`) {
		t.Errorf("state JSON carries no attempt boundary: %s", mustJSON(t, st))
	}

	// A halt leaves the boundary alone: the halt is the same attempt's.
	st, err = Replay([]Event{claim, start, halt})
	if err != nil {
		t.Fatalf("Replay through the halt: %v", err)
	}
	if st.AttemptTS != "2026-11-16T00:00:00Z" {
		t.Errorf("attempt boundary = %q, want the run_started ts — a halt row is "+
			"not a new attempt", st.AttemptTS)
	}

	// run_resumed opens the next attempt: the boundary moves to the resume row,
	// so a card the earlier stint wrote can no longer halt the continuation.
	st, err = Replay([]Event{claim, start, halt, resume})
	if err != nil {
		t.Fatalf("Replay through the resume: %v", err)
	}
	if st.AttemptTS != "2026-11-16T00:10:00Z" {
		t.Errorf("attempt boundary = %q, want the run_resumed row's ts", st.AttemptTS)
	}

	// A run that never started has no boundary to read: the leg reads no verdict
	// from a claimed run, so the absence is never a guess at one.
	claimed, err := Replay([]Event{claim})
	if err != nil {
		t.Fatalf("Replay of a claimed run: %v", err)
	}
	if claimed.AttemptTS != "" {
		t.Errorf("attempt boundary = %q, want empty before run_started", claimed.AttemptTS)
	}
	if strings.Contains(string(mustJSON(t, claimed)), "attempt_ts") {
		t.Errorf("a boundary-free state serialises the key: %s", mustJSON(t, claimed))
	}
}

// SPEC-044 CDT-731 AC2: the fold tolerates the parked session's rows from
// halted:workflow_halt — the heartbeat refreshes the liveness reading, the
// stint and the progress row move their own fields, and none of them moves
// the state or resets the halt row. Every other halt keeps today's refusal,
// and a second run_halted from the parked state is still refused — the
// Stop-close transition site belongs to the stop verb.
func TestReplayFoldsTheParkedRunRows(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	stintOne := Event{Seq: 3, TS: "2026-11-16T00:01:00Z", RunID: "A", Kind: KindStintStarted,
		Payload: mustJSON(t, StintPayload{Stint: 1})}
	halt := Event{Seq: 4, TS: "2026-11-16T00:05:00Z", RunID: "A", Kind: KindRunHalted,
		Payload: mustJSON(t, HaltPayload{Reason: ReasonWorkflowHalt,
			RetryBudget: 0, RetryRemaining: 0})}
	beat := Event{Seq: 5, TS: "2026-11-16T00:06:00Z", RunID: "A", Kind: KindHeartbeat,
		Payload: mustJSON(t, HeartbeatPayload{Owner: "w", Token: 1})}
	stintTwo := Event{Seq: 6, TS: "2026-11-16T00:07:00Z", RunID: "A", Kind: KindStintStarted,
		Payload: mustJSON(t, StintPayload{Stint: 2})}
	prog := Event{Seq: 7, TS: "2026-11-16T00:08:00Z", RunID: "A", Kind: KindRunProgress,
		Payload: mustJSON(t, ProgressPayload{LastOutputTS: "2026-11-16T00:07:30Z"})}

	st, err := Replay([]Event{claim, start, stintOne, halt, beat, stintTwo, prog})
	if err != nil {
		t.Fatalf("Replay through the parked run's rows: %v", err)
	}
	if st.Name() != "halted:workflow_halt" {
		t.Errorf("state = %s, want halted:workflow_halt — the rows move no state", st.Name())
	}
	if st.HeartbeatTS != "2026-11-16T00:07:00Z" {
		t.Errorf("heartbeat time = %q, want the parked liveness rows' last stamp — "+
			"a stint is a heartbeat", st.HeartbeatTS)
	}
	if st.Stint != 2 {
		t.Errorf("stint = %d, want 2 — the parked stint moves its own count", st.Stint)
	}
	if st.ProgressTS != "2026-11-16T00:07:30Z" {
		t.Errorf("progress time = %q, want the parked session's output time", st.ProgressTS)
	}
	if st.Halt == nil || st.Halt.Reason != ReasonWorkflowHalt || st.Halt.Remaining != 0 {
		t.Errorf("the halt row did not stand: %+v", st.Halt)
	}

	// Every other halt keeps the closed fold: the rows are the parked
	// session's alone.
	for _, reason := range []string{"stalled", "operator_halt"} {
		// The halt row itself must be valid: the budget is the reason's, so
		// the arithmetic check does not fire before the fold's refusal.
		haltPayload := HaltPayload{Reason: reason, RetryBudget: 2, RetryRemaining: 2}
		if reason == "operator_halt" {
			haltPayload = HaltPayload{Reason: reason, RetryBudget: 0, RetryRemaining: 0}
		}
		other := Event{Seq: 4, TS: "2026-11-16T00:05:00Z", RunID: "A", Kind: KindRunHalted,
			Payload: mustJSON(t, haltPayload)}
		rows := []Event{
			{Seq: 5, TS: "2026-11-16T00:06:00Z", RunID: "A", Kind: KindHeartbeat,
				Payload: mustJSON(t, HeartbeatPayload{Owner: "w", Token: 1})},
			{Seq: 5, TS: "2026-11-16T00:06:00Z", RunID: "A", Kind: KindStintStarted,
				Payload: mustJSON(t, StintPayload{Stint: 2})},
			{Seq: 5, TS: "2026-11-16T00:06:00Z", RunID: "A", Kind: KindRunProgress,
				Payload: mustJSON(t, ProgressPayload{LastOutputTS: "2026-11-16T00:05:30Z"})},
		}
		for _, row := range rows {
			_, err := Replay([]Event{claim, start, other, row})
			if !errors.Is(err, ErrTransition) {
				t.Errorf("%s from halted:%s: err = %v, want %v",
					row.Kind, reason, err, ErrTransition)
			}
		}
	}

	// A second run_halted from the parked state is refused: the state's close
	// belongs to the stop verb's own transition (Task 6), not to this fold.
	again := Event{Seq: 5, TS: "2026-11-16T00:09:00Z", RunID: "A", Kind: KindRunHalted,
		Payload: mustJSON(t, HaltPayload{Reason: ReasonWorkflowHalt,
			RetryBudget: 0, RetryRemaining: 0})}
	if _, err := Replay([]Event{claim, start, stintOne, halt, again}); !errors.Is(err, ErrTransition) {
		t.Errorf("run_halted from halted:workflow_halt: err = %v, want %v", err, ErrTransition)
	}
}

// SPEC-044 CDT-731 AC7: the operator's close folds from the parked state.
// The stop verb releases the slot before it lands the halt (the CDT-721-C4
// order), so the close's rows reach the fold as slot.release rows from
// halted:workflow_halt and then the one new transition edge,
// halted:workflow_halt → halted:operator_halt. Every other run_halted from
// a halt state keeps today's refusal, and a liveness row after the close is
// refused — the loop that ends on the close writes nothing past it.
func TestReplayFoldsTheParkedClose(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	park := Event{Seq: 3, TS: "2026-11-16T00:05:00Z", RunID: "A", Kind: KindRunHalted,
		Payload: mustJSON(t, HaltPayload{Reason: ReasonWorkflowHalt,
			RetryBudget: 0, RetryRemaining: 0})}
	release := Event{Seq: 4, TS: "2026-11-16T00:06:00Z", RunID: "A", Kind: KindSideEffect,
		Payload: mustJSON(t, Effect{Effect: EffectSlotRelease,
			Intent: json.RawMessage(`{"runner":"A"}`)})}
	release.IdempotencyKey = "slot.release\x00A\x00A\x000"
	released := Event{Seq: 5, TS: "2026-11-16T00:06:01Z", RunID: "A", Kind: KindSideEffect,
		Payload: mustJSON(t, Effect{Effect: EffectSlotRelease, IntentSeq: 4,
			Outcome: json.RawMessage(`{"runner":"A"}`)})}
	beat := Event{Seq: 6, TS: "2026-11-16T00:06:02Z", RunID: "A", Kind: KindHeartbeat,
		Payload: mustJSON(t, HeartbeatPayload{Owner: "w", Token: 1})}
	closed := Event{Seq: 7, TS: "2026-11-16T00:06:03Z", RunID: "A", Kind: KindRunHalted,
		Payload: mustJSON(t, HaltPayload{Reason: ReasonOperatorHalt,
			Detail:      "stopped by the operator (pid 4321) while the run waited on its halt card",
			RetryBudget: 0, RetryRemaining: 0})}

	st, err := Replay([]Event{claim, start, park, release, released, beat, closed})
	if err != nil {
		t.Fatalf("Replay through the parked close: %v", err)
	}
	if st.Name() != "halted:operator_halt" {
		t.Errorf("state = %s, want halted:operator_halt — the close landed on the park", st.Name())
	}
	if st.Halt == nil || st.Halt.Reason != ReasonOperatorHalt || st.Halt.Remaining != 0 {
		t.Errorf("the close did not stand: %+v", st.Halt)
	}
	if len(st.Halts) != 2 {
		t.Errorf("halts = %d, want the park and the close", len(st.Halts))
	}

	// A liveness row after the close is refused: the run's close is the last
	// word, and the loop that ends on it writes nothing past it.
	after := Event{Seq: 8, TS: "2026-11-16T00:07:00Z", RunID: "A", Kind: KindHeartbeat,
		Payload: mustJSON(t, HeartbeatPayload{Owner: "w", Token: 1})}
	if _, err := Replay([]Event{claim, start, park, release, released, beat, closed,
		after}); !errors.Is(err, ErrTransition) {
		t.Errorf("heartbeat from halted:operator_halt: err = %v, want %v", err, ErrTransition)
	}

	// A second run_halted from the closed state is refused: the close is the
	// only transition edge the fold gains.
	again := Event{Seq: 8, TS: "2026-11-16T00:07:00Z", RunID: "A", Kind: KindRunHalted,
		Payload: mustJSON(t, HaltPayload{Reason: ReasonWorkflowHalt,
			RetryBudget: 0, RetryRemaining: 0})}
	if _, err := Replay([]Event{claim, start, park, release, released, beat, closed,
		again}); !errors.Is(err, ErrTransition) {
		t.Errorf("run_halted from halted:operator_halt: err = %v, want %v", err, ErrTransition)
	}

	// The close edge is operator_halt's alone: a workflow halt riding on the
	// parked state keeps today's refusal (the T3 shape, on the closed trail).
	if _, err := Replay([]Event{claim, start, park, release, released, beat,
		again}); !errors.Is(err, ErrTransition) {
		t.Errorf("run_halted workflow_halt from the parked trail: err = %v, want %v",
			err, ErrTransition)
	}

	// CDT-920 AC6: operator_halt is the close from every named halt.
	stalled := Event{Seq: 3, TS: "2026-11-16T00:05:00Z", RunID: "A", Kind: KindRunHalted,
		Payload: mustJSON(t, HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 2})}
	if st, err := Replay([]Event{claim, start, stalled, closed}); err != nil {
		t.Errorf("run_halted from halted:stalled: %v", err)
	} else if st.Name() != "halted:operator_halt" || st.Halt.Remaining != 0 {
		t.Errorf("close from halted:stalled = %+v, want operator_halt with zero remaining", st)
	}

	// SPEC-044 CDT-838 AC2: the release row is not the parked close's alone.
	// It closes the node's slot ledger and moves no state of the run, so the
	// takeover sweep can land it on a run whose state already moved — the
	// halted run the watchdog stopped, and the run that finished.
	stalledRelease := release
	stalledRelease.Seq = 4
	stalledPair := released
	stalledPair.Seq = 5
	if _, err := Replay([]Event{claim, start, stalled, stalledRelease,
		stalledPair}); err != nil {
		t.Errorf("slot.release from halted:stalled: err = %v, want the pair to fold", err)
	}
	done := mustSeq(t, mustEvent(t, "A", KindRunCompleted, CompletePayload{}), 3)
	termRelease := release
	termRelease.Seq = 4
	termPair := released
	termPair.Seq = 5
	if _, err := Replay([]Event{claim, start, done, termRelease,
		termPair}); err != nil {
		t.Errorf("slot.release from completed: err = %v, want the pair to fold", err)
	}

	// Before the run runs there is no slot to close: a release row on a new or
	// claimed run stays refused, the shape CDT-763-C3 F1 refuses a poison row
	// in.
	claimOnly := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1}), 1)
	earlyRelease := release
	earlyRelease.Seq = 2
	if _, err := Replay([]Event{claimOnly,
		earlyRelease}); !errors.Is(err, ErrTransition) {
		t.Errorf("slot.release from claimed: err = %v, want %v", err, ErrTransition)
	}
}

func TestReplayStateChecks(t *testing.T) {
	t.Run("unknown kind is refused by validation", func(t *testing.T) {
		ev := Event{TS: "2026-11-16T00:00:00Z", RunID: "r", Kind: "made_up",
			Payload: json.RawMessage(`{}`), Seq: 1}
		if _, err := Replay([]Event{ev}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
	})

	t.Run("two runs in one log is refused", func(t *testing.T) {
		a := mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1})
		b := mustEvent(t, "B", KindRunStarted, StartPayload{StallLimitS: 60})
		a.Seq, b.Seq = 1, 2
		if _, err := Replay([]Event{a, b}); !errors.Is(err, ErrReplayInconsistent) {
			t.Fatalf("err = %v, want ErrReplayInconsistent", err)
		}
	})

	t.Run("out-of-order seq is refused", func(t *testing.T) {
		a := mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1})
		b := mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60})
		a.Seq, b.Seq = 2, 1
		if _, err := Replay([]Event{a, b}); !errors.Is(err, ErrReplayInconsistent) {
			t.Fatalf("err = %v, want ErrReplayInconsistent", err)
		}
	})

	t.Run("start from running is refused", func(t *testing.T) {
		evs := []Event{
			mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 3),
		}
		if _, err := Replay(evs); !errors.Is(err, ErrTransition) {
			t.Fatalf("err = %v, want ErrTransition", err)
		}
	})

	t.Run("stint numbers must be sequential", func(t *testing.T) {
		evs := []Event{
			mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
			mustSeq(t, mustEvent(t, "A", KindStintStarted, StintPayload{Stint: 3}), 3),
		}
		if _, err := Replay(evs); !errors.Is(err, ErrReplayInconsistent) {
			t.Fatalf("err = %v, want ErrReplayInconsistent", err)
		}
	})

	t.Run("heartbeat with a stale token is refused", func(t *testing.T) {
		evs := []Event{
			mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 2}), 1),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
			mustSeq(t, mustEvent(t, "A", KindHeartbeat, HeartbeatPayload{Owner: "w", Token: 1}), 3),
		}
		if _, err := Replay(evs); !errors.Is(err, ErrStaleToken) {
			t.Fatalf("err = %v, want ErrStaleToken", err)
		}
	})

	t.Run("unknown halt reason is refused", func(t *testing.T) {
		evs := []Event{
			mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
			mustSeq(t, mustEvent(t, "A", KindRunHalted,
				HaltPayload{Reason: "exploded", RetryBudget: 1, RetryRemaining: 1}), 3),
		}
		if _, err := Replay(evs); !errors.Is(err, ErrReplayInconsistent) {
			t.Fatalf("err = %v, want ErrReplayInconsistent", err)
		}
	})

	t.Run("halt arithmetic is checked", func(t *testing.T) {
		evs := []Event{
			mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
			mustSeq(t, mustEvent(t, "A", KindRunHalted,
				HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 1}), 3),
		}
		if _, err := Replay(evs); !errors.Is(err, ErrReplayInconsistent) {
			t.Fatalf("err = %v, want ErrReplayInconsistent", err)
		}
	})

	t.Run("an outcome for an unknown intent is refused", func(t *testing.T) {
		evs := []Event{
			mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
			mustSeq(t, mustEvent(t, "A", KindSideEffect, Effect{Effect: "push",
				Outcome: json.RawMessage(`{}`), IntentSeq: 99}), 3),
		}
		if _, err := Replay(evs); !errors.Is(err, ErrReplayInconsistent) {
			t.Fatalf("err = %v, want ErrReplayInconsistent", err)
		}
	})

	t.Run("an intent row needs a key", func(t *testing.T) {
		evs := []Event{
			mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
			mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
			mustSeq(t, mustEvent(t, "A", KindSideEffect, Effect{Effect: "push"}), 3),
		}
		if _, err := Replay(evs); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
	})
}

func mustSeq(t *testing.T, ev Event, seq int64) Event {
	t.Helper()
	ev.Seq = seq
	return ev
}

// AC6: the retry budget stops a resume once it is spent.
func TestReplayRetryBudget(t *testing.T) {
	evs := []Event{
		mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
		mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
	}
	seq := int64(3)
	halt := func(remaining int) Event {
		ev := mustEvent(t, "A", KindRunHalted,
			HaltPayload{Reason: "stalled", RetryBudget: 1, RetryRemaining: remaining})
		ev.Seq = seq
		seq++
		return ev
	}
	resume := func() Event {
		ev := mustEvent(t, "A", KindRunResumed, ResumePayload{Reason: "stalled"})
		ev.Seq = seq
		seq++
		return ev
	}

	evs = append(evs, halt(1))
	st, err := Replay(evs)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "halted:stalled" {
		t.Fatalf("state = %s, want halted:stalled", st.Name())
	}
	if st.Halt.Remaining != 1 || st.Halt.Budget != 1 {
		t.Fatalf("halt = %+v, want budget 1 remaining 1", st.Halt)
	}

	evs = append(evs, resume())
	if _, err := Replay(evs); err != nil {
		t.Fatal(err)
	}

	// Second halt: budget spent (remaining 0) → the resume is refused.
	evs = append(evs, halt(0))
	st, err = Replay(evs)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name() != "halted:stalled" || st.Halt.Remaining != 0 {
		t.Fatalf("state = %s halt %+v", st.Name(), st.Halt)
	}
	if _, err := Replay(append(evs, resume())); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("resume after budget err = %v, want ErrBudgetExhausted", err)
	}

	// With the budget spent there is no resume left, so a third halt of the same
	// reason cannot be reached: it is refused as an invalid transition.
	if _, err := Replay(append(evs, halt(0))); !errors.Is(err, ErrTransition) {
		t.Fatalf("halt with no resume behind it err = %v, want ErrTransition", err)
	}
}

// The budget of a repeated halt reason decrements, and the journal refuses a
// writer that reports the old number.
func TestReplayHaltBudgetDecrements(t *testing.T) {
	evs := []Event{
		mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
		mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
		mustSeq(t, mustEvent(t, "A", KindRunHalted,
			HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 2}), 3),
		mustSeq(t, mustEvent(t, "A", KindRunResumed, ResumePayload{Reason: "stalled"}), 4),
	}
	stale := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 2}), 5)
	if _, err := Replay(append(append([]Event(nil), evs...), stale)); !errors.Is(err, ErrReplayInconsistent) {
		t.Fatalf("second halt reporting the old budget err = %v, want ErrReplayInconsistent", err)
	}

	correct := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 1}), 5)
	st, err := Replay(append(append([]Event(nil), evs...), correct))
	if err != nil {
		t.Fatalf("second halt with the decremented budget: %v", err)
	}
	if st.Halt.Remaining != 1 || len(st.Halts) != 2 {
		t.Fatalf("halt = %+v halts %+v, want remaining 1 after two halts", st.Halt, st.Halts)
	}
}

// AC1: AppendChecked is the append-time form of the same rules, and it writes
// nothing when it refuses.
func TestAppendCheckedWritesNothingOnIllegalTransition(t *testing.T) {
	e, err := OpenPath(context.Background(), filepath.Join(t.TempDir(), "run.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	ctx := context.Background()

	if _, _, err := e.AppendChecked(ctx,
		mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60})); err == nil {
		t.Fatal("run_started with no claim was accepted")
	}
	rows, err := e.Events(ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("refused append wrote %d rows", len(rows))
	}

	if _, _, err := e.AppendChecked(ctx,
		mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1})); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.AppendChecked(ctx,
		mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1})); !errors.Is(err, ErrStaleToken) {
		t.Fatalf("re-claim with the same token err = %v, want ErrStaleToken", err)
	}
	rows, _ = e.Events(ctx, "A")
	if len(rows) != 1 {
		t.Fatalf("journal = %d rows, want 1", len(rows))
	}
}

// SPEC-046 M7: the run_started payload carries the operator's budget caps and
// State carries them, so the API, retry, and takeover read them from the journal.
func TestReplayCarriesTheJournaledCaps(t *testing.T) {
	evs := []Event{
		mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
		mustSeq(t, mustEvent(t, "A", KindRunStarted,
			StartPayload{StallLimitS: 60, WallclockCapS: 3600, IterationCapS: 7200}), 2),
	}
	st, err := Replay(evs)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if st.WallclockCapS != 3600 || st.IterationCapS != 7200 {
		t.Fatalf("caps = %d/%d, want 3600/7200", st.WallclockCapS, st.IterationCapS)
	}
	if st.StallLimitS != 60 {
		t.Errorf("stall limit = %d, want 60", st.StallLimitS)
	}
}

// CDT-763-C3 QA F1: a side_effect row appended before the run's claim leaves
// the journal permanently unreplayable — the append-only trigger forbids the
// repair, and every read of the run fails. The check refuses it at append:
// a side_effect from state new writes nothing, the same fail-closed shape
// run_started's own pre-claim refusal takes, and a post-claim append lands.
// The idempotent key replay still answers first: a key that is already
// recorded is the replay case even for a run id whose state is new, so the
// replayed key answers without a state check and never writes twice.
func TestAppendCheckedRefusesASideEffectBeforeTheClaim(t *testing.T) {
	e, err := OpenPath(context.Background(), filepath.Join(t.TempDir(), "run.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	ctx := context.Background()

	title := mustEvent(t, "A", KindSideEffect, Effect{Effect: EffectTicketTitle,
		Intent: json.RawMessage(`{"title":"Run records carry the ticket title"}`)})
	title.IdempotencyKey = "ticket.title:A"
	if _, _, err := e.AppendChecked(ctx, title); !errors.Is(err, ErrTransition) {
		t.Fatalf("side_effect with no claim err = %v, want %v", err, ErrTransition)
	}
	rows, err := e.Events(ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("refused append wrote %d rows", len(rows))
	}

	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1, Ticket: "A", Workflow: "orchestrate"}), 1)
	if _, _, err := e.AppendChecked(ctx, claim); err != nil {
		t.Fatal(err)
	}
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	if _, _, err := e.AppendChecked(ctx, start); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.AppendChecked(ctx, title); err != nil {
		t.Fatalf("side_effect after the claim: %v", err)
	}
	rows, err = e.Events(ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("journal = %d rows, want claim + start + the closed pair", len(rows))
	}

	// The replay case answers before the state check where the key lives on
	// the same run: a re-claim re-running Step 1 gets the recorded row's seq
	// back and writes nothing (AC3).
	seq, created, err := e.AppendChecked(ctx, title)
	if err != nil {
		t.Fatalf("replayed key on the recorded run: %v", err)
	}
	if created || seq != 3 {
		t.Fatalf("replayed key = seq %d created %v, want the recorded seq 3, false", seq, created)
	}

	// On a run id whose state is new the refusal stands — the replay case is
	// the key on its own run, never a licence to write into a run that has
	// not claimed.
	other := mustEvent(t, "B", KindSideEffect, Effect{Effect: EffectTicketTitle,
		Intent: json.RawMessage(`{"title":"the replayed key"}`)})
	other.IdempotencyKey = "ticket.title:A"
	if _, _, err := e.AppendChecked(ctx, other); !errors.Is(err, ErrTransition) {
		t.Fatalf("keyed append to a new run err = %v, want %v", err, ErrTransition)
	}
	rowsB, err := e.Events(ctx, "B")
	if err != nil {
		t.Fatal(err)
	}
	if len(rowsB) != 0 {
		t.Fatalf("the refused keyed append wrote %d rows", len(rowsB))
	}
}

// The caps are optional. A payload that carries neither key replays green and
// leaves both unset, and the payload for a caps-free start keeps its old bytes.
func TestReplayOfAnOldStartRowLeavesTheCapsUnset(t *testing.T) {
	if got := string(mustJSON(t, StartPayload{StallLimitS: 60, Model: "opus"})); got !=
		`{"stall_limit_s":60,"model":"opus"}` {
		t.Fatalf("caps-free payload = %s, want the pre-SPEC-046 bytes", got)
	}

	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1, Ticket: "A", Workflow: "orchestrate"}), 1)
	// The stored row shape every journal written before SPEC-046 has.
	start := Event{Seq: 2, TS: "2026-11-16T00:00:00Z", RunID: "A", Kind: KindRunStarted,
		Payload: json.RawMessage(`{"stall_limit_s":60,"model":"opus"}`)}
	st, err := Replay([]Event{claim, start})
	if err != nil {
		t.Fatalf("Replay of an old row: %v", err)
	}
	if st.WallclockCapS != 0 || st.IterationCapS != 0 {
		t.Fatalf("caps = %d/%d, want 0/0 (unset)", st.WallclockCapS, st.IterationCapS)
	}
	// State stays JSON-stable: unset caps add no keys, so an old state reader
	// sees the same JSON as before.
	raw := string(mustJSON(t, st))
	for _, needle := range []string{`"wallclock_cap_s"`, `"iteration_cap_s"`} {
		if strings.Contains(raw, needle) {
			t.Errorf("state JSON carries %s for unset caps:\n%s", needle, raw)
		}
	}
}

// CDT-763-C3: the ticket.title pair moves no state. A journal that carries
// one replays green with the pair among its closed effects, and a journal
// written before the effect existed replays with the same state shape it
// always had — no title field anywhere, no effect appended.
func TestReplayFoldsTheTicketTitlePairWithoutStateChange(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1, Ticket: "A", Workflow: "orchestrate"}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	title := mustSeq(t, mustEvent(t, "A", KindSideEffect, Effect{
		Effect: EffectTicketTitle,
		Intent: json.RawMessage(`{"title":"Run records carry the ticket title"}`)}), 3)
	title.IdempotencyKey = "ticket.title:A"
	out := mustSeq(t, mustEvent(t, "A", KindSideEffect, Effect{
		Effect:    EffectTicketTitle,
		Outcome:   json.RawMessage(`{"named":true}`),
		IntentSeq: 3}), 4)
	st, err := Replay([]Event{claim, start, title, out})
	if err != nil {
		t.Fatalf("Replay of the title pair: %v", err)
	}
	if st.Name() != "running" {
		t.Fatalf("state = %s, want running: the title pair moves no state", st.Name())
	}
	e, found := st.EffectByKey("ticket.title:A")
	if !found || e.Pending() {
		t.Fatalf("the ticket.title effect = %+v (found %v), want one closed effect", e, found)
	}

	// A journal written before the effect existed: no title rows anywhere,
	// and the state keeps its old shape — no title field on the state.
	before, err := Replay([]Event{claim})
	if err != nil {
		t.Fatalf("Replay of an old journal: %v", err)
	}
	if raw := string(mustJSON(t, before)); strings.Contains(raw, `"title"`) {
		t.Errorf("a title-less journal's state carries a title field:\n%s", raw)
	}
	if len(before.Effects) != 0 {
		t.Fatalf("an old journal grows effects: %+v", before.Effects)
	}
}

// An explicit zero is the unset encoding (State: 0 = unset). The route refuses a
// zero cap before any row is written (SPEC-046 M3); replay reads it as unset.
func TestReplayTreatsAZeroCapAsUnset(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1)
	start := Event{Seq: 2, TS: "2026-11-16T00:00:00Z", RunID: "A", Kind: KindRunStarted,
		Payload: json.RawMessage(`{"stall_limit_s":60,"wallclock_cap_s":0,"iteration_cap_s":0}`)}
	st, err := Replay([]Event{claim, start})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if st.WallclockCapS != 0 || st.IterationCapS != 0 {
		t.Fatalf("caps = %d/%d, want 0/0", st.WallclockCapS, st.IterationCapS)
	}
}

// SPEC-046 M7: replay refuses a cap that is present and negative. A present
// zero is the unset encoding, not a refusal (SPEC-046 M7).
func TestReplayRefusesANegativeCap(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"negative wallclock cap", `{"stall_limit_s":60,"wallclock_cap_s":-1}`},
		{"negative iteration cap", `{"stall_limit_s":60,"iteration_cap_s":-1}`},
		{"both caps negative", `{"stall_limit_s":60,"wallclock_cap_s":-3600,"iteration_cap_s":-2}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
				ClaimPayload{Owner: "w", Token: 1}), 1)
			start := Event{Seq: 2, TS: "2026-11-16T00:00:00Z", RunID: "A",
				Kind: KindRunStarted, Payload: json.RawMessage(tc.payload)}
			_, err := Replay([]Event{claim, start})
			if !errors.Is(err, ErrReplayInconsistent) {
				t.Fatalf("Replay err = %v, want ErrReplayInconsistent", err)
			}
		})
	}
}

// AppendChecked takes the extended payload through the real write path.
func TestAppendCheckedAcceptsTheJournaledCaps(t *testing.T) {
	e, err := OpenPath(context.Background(), filepath.Join(t.TempDir(), "run.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	ctx := context.Background()

	for _, ev := range []Event{
		mustEvent(t, "A", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1,
			Ticket: "A", Workflow: "orchestrate"}),
		mustEvent(t, "A", KindRunStarted,
			StartPayload{StallLimitS: 60, WallclockCapS: 5400, IterationCapS: 12}),
	} {
		if _, _, err := e.AppendChecked(ctx, ev); err != nil {
			t.Fatalf("append %s: %v", ev.Kind, err)
		}
	}
	rows, err := e.Events(ctx, "A")
	if err != nil {
		t.Fatal(err)
	}
	st, err := Replay(rows)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if st.WallclockCapS != 5400 || st.IterationCapS != 12 {
		t.Fatalf("caps = %d/%d, want 5400/12", st.WallclockCapS, st.IterationCapS)
	}
}

// The caps survive a takeover and a re-claim, which is how retry and takeover
// recover them (SPEC-046 M7/M10). The re-claim consistency check is unchanged:
// a re-claim that moves the ticket or the workflow is still refused.
func TestReplayCapsSurviveATakeoverReclaim(t *testing.T) {
	evs := []Event{
		mustSeq(t, mustEvent(t, "A", KindRunClaimed,
			ClaimPayload{Owner: "w1", Token: 1, Ticket: "A", Workflow: "orchestrate"}), 1),
		mustSeq(t, mustEvent(t, "A", KindRunStarted,
			StartPayload{StallLimitS: 60, WallclockCapS: 3600, IterationCapS: 4}), 2),
		mustSeq(t, mustEvent(t, "A", KindLeaseAcquire,
			LeasePayload{Owner: "w2", Token: 2, Reason: "takeover"}), 3),
	}
	st, err := Replay(evs)
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if st.WallclockCapS != 3600 || st.IterationCapS != 4 {
		t.Fatalf("caps after takeover = %d/%d, want 3600/4", st.WallclockCapS, st.IterationCapS)
	}

	reclaim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w2", Token: 3, Ticket: "A", Workflow: "orchestrate"}), 4)
	st, err = Replay(append(append([]Event(nil), evs...), reclaim))
	if err != nil {
		t.Fatalf("re-claim: %v", err)
	}
	if st.WallclockCapS != 3600 || st.IterationCapS != 4 {
		t.Fatalf("caps after re-claim = %d/%d, want 3600/4", st.WallclockCapS, st.IterationCapS)
	}

	sameToken := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w2", Token: 2, Ticket: "A", Workflow: "orchestrate"}), 4)
	if _, err := Replay(append(append([]Event(nil), evs...), sameToken)); !errors.Is(err, ErrStaleToken) {
		t.Fatalf("re-claim with a stale token err = %v, want ErrStaleToken", err)
	}
	moved := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w2", Token: 3, Ticket: "A", Workflow: "epic"}), 4)
	if _, err := Replay(append(append([]Event(nil), evs...), moved)); !errors.Is(err, ErrReplayInconsistent) {
		t.Fatalf("re-claim that moves the workflow err = %v, want ErrReplayInconsistent", err)
	}
}

// SPEC-044 CDT-731 AC3: the resume refusal excepts the parked halt — a
// run_resumed from halted:workflow_halt with zero remaining is the
// correction's resume, the resume opens the next attempt boundary, and the
// halt–resume–halt cycle replays cleanly with retry_remaining 0 on every
// halt row. Every other spent halt keeps its refusal, and a writer that
// fabricates a nonzero remaining on a parked halt is refused as
// inconsistent.
func TestReplayResumesTheSpentParkedHalt(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	park := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: ReasonWorkflowHalt, RetryBudget: 0, RetryRemaining: 0}), 3)
	resume := mustSeq(t, mustEvent(t, "A", KindRunResumed,
		ResumePayload{Reason: ReasonWorkflowHalt}), 4)

	st, err := Replay([]Event{claim, start, park, resume})
	if err != nil {
		t.Fatalf("resume from halted:workflow_halt with no remaining: %v", err)
	}
	if st.Name() != "running" {
		t.Fatalf("state after the resume = %s, want running", st.Name())
	}
	if st.AttemptTS != resume.TS {
		t.Errorf("attempt boundary = %q, want the resume row's own stamp %q",
			st.AttemptTS, resume.TS)
	}

	// The cycle: a later halt card re-parks the resumed run, and every halt
	// row carries retry_remaining 0 — the budget governs the automatic
	// resume, never the operator's correction.
	parkTwo := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: ReasonWorkflowHalt, RetryBudget: 0, RetryRemaining: 0}), 5)
	resumeTwo := mustSeq(t, mustEvent(t, "A", KindRunResumed,
		ResumePayload{Reason: ReasonWorkflowHalt}), 6)
	parkThree := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: ReasonWorkflowHalt, RetryBudget: 0, RetryRemaining: 0}), 7)
	rows := []Event{claim, start, park, resume, parkTwo, resumeTwo, parkThree}
	st, err = Replay(rows)
	if err != nil {
		t.Fatalf("halt–resume–halt cycle: %v", err)
	}
	if st.Name() != "halted:workflow_halt" {
		t.Fatalf("state after the cycle = %s, want halted:workflow_halt", st.Name())
	}
	for i, h := range st.Halts {
		if h.Reason != ReasonWorkflowHalt || h.Remaining != 0 || h.Budget != 0 {
			t.Errorf("halt row %d = %+v, want workflow_halt with budget 0 remaining 0", i, h)
		}
	}

	// A run_resumed the resumed state just left cannot repeat: one resume
	// opens one attempt, and the second is a transition refusal.
	double := mustSeq(t, mustEvent(t, "A", KindRunResumed,
		ResumePayload{Reason: ReasonWorkflowHalt}), 8)
	again := mustSeq(t, mustEvent(t, "A", KindRunResumed,
		ResumePayload{Reason: ReasonWorkflowHalt}), 9)
	if _, err := Replay(append(append(append([]Event(nil), rows...), double), again)); !errors.Is(err, ErrTransition) {
		t.Errorf("second run_resumed from the resumed attempt: err = %v, want %v", err, ErrTransition)
	}

	// A writer that reports a nonzero remaining on a parked halt fabricates a
	// budget the reason never had: the replay refuses it.
	fabricated := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: ReasonWorkflowHalt, RetryBudget: 0, RetryRemaining: 1}), 5)
	if _, err := Replay([]Event{claim, start, park, resume, fabricated}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("parked halt reporting remaining 1: err = %v, want %v", err, ErrReplayInconsistent)
	}

	// halted:operator_halt joins the no-budget exception (SPEC-044 CDT-840 AC5):
	// the reason carries budget 0, so a resume of it spends nothing and lands.
	opHalt := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: "operator_halt", RetryBudget: 0, RetryRemaining: 0}), 3)
	opResume := mustSeq(t, mustEvent(t, "A", KindRunResumed,
		ResumePayload{Reason: "operator_halt"}), 4)
	opState, err := Replay([]Event{claim, start, opHalt, opResume})
	if err != nil {
		t.Fatalf("resume from halted:operator_halt: %v", err)
	}
	if opState.Name() != "running" {
		t.Errorf("state after the operator resume = %s, want running", opState.Name())
	}

	// Every halt whose budget is spent keeps the refusal: budget_exhausted
	// names the exhausted budget itself, and no operator verb lifts it.
	spentHalt := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: "budget_exhausted", RetryBudget: 0, RetryRemaining: 0}), 3)
	spentResume := mustSeq(t, mustEvent(t, "A", KindRunResumed,
		ResumePayload{Reason: "budget_exhausted"}), 4)
	if _, err := Replay([]Event{claim, start, spentHalt, spentResume}); !errors.Is(err,
		ErrBudgetExhausted) {
		t.Errorf("resume from a spent halted:budget_exhausted: err = %v, want %v",
			err, ErrBudgetExhausted)
	}
}

// SPEC-054 AC1: the suspend edge. run_suspended folds running -> suspended and
// records what the unload ended; every other source state refuses the row, so
// the verb's named refusals have a fold to stand on.
func TestReplayFoldsTheSuspendedRun(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1, Ticket: "A", Workflow: "orchestrate"}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	suspend := mustSeq(t, mustEvent(t, "A", KindRunSuspended, SuspendPayload{
		Forced: true,
		Detail: "suspended by the operator with force",
		Lost:   []Blocker{{Kind: BlockerSubagent, Name: "ic4-impl"}, {Kind: BlockerShell, Name: "go test"}},
	}), 3)

	st, err := Replay([]Event{claim, start, suspend})
	if err != nil {
		t.Fatalf("suspend a running run: %v", err)
	}
	if st.Name() != string(StatusSuspended) {
		t.Fatalf("state after the suspend = %s, want suspended", st.Name())
	}
	if st.IsTerminal() {
		t.Error("a suspended run is not terminal: it is the operator's park")
	}
	if st.Suspend == nil {
		t.Fatal("the suspended state carries no suspension record")
	}
	if !st.Suspend.Forced || st.Suspend.Seq != suspend.Seq || st.Suspend.TS != suspend.TS {
		t.Errorf("the suspension record = %+v, want forced on the row's own seq/ts", st.Suspend)
	}
	want := []Blocker{{Kind: BlockerSubagent, Name: "ic4-impl"}, {Kind: BlockerShell, Name: "go test"}}
	if !reflect.DeepEqual(st.Suspend.Lost, want) {
		t.Errorf("the record's lost items = %+v, want %+v (AC4)", st.Suspend.Lost, want)
	}

	// The fold is stable: a mid-replay snapshot yields the same state, which is
	// what makes the parked state survive a chiefd restart (AC3).
	base, err := Replay([]Event{claim, start})
	if err != nil {
		t.Fatal(err)
	}
	again, err := ReplayFrom(base, []Event{suspend})
	if err != nil {
		t.Fatalf("replay from the snapshot: %v", err)
	}
	if !reflect.DeepEqual(again, st) {
		t.Errorf("mid-replay snapshot = %+v, want %+v", again, st)
	}
	// The snapshot's record is a copy: ReplayFrom never mutates the caller's
	// state, so the lost items a surface holds cannot change under it.
	snapshot, err := ReplayFrom(st, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Suspend.Lost[0].Name = "mutated"
	if st.Suspend.Lost[0].Name != "ic4-impl" {
		t.Error("the snapshot shares the caller's lost-item slice")
	}

	// Every other source state refuses the row.
	claimed := mustSeq(t, mustEvent(t, "B", KindRunSuspended, SuspendPayload{}), 2)
	if _, err := Replay([]Event{
		mustSeq(t, mustEvent(t, "B", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
		claimed,
	}); !errors.Is(err, ErrTransition) {
		t.Errorf("suspend from claimed: err = %v, want %v", err, ErrTransition)
	}
	halted := mustSeq(t, mustEvent(t, "A", KindRunSuspended, SuspendPayload{}), 4)
	park := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: ReasonOperatorHalt, RetryBudget: 0, RetryRemaining: 0}), 3)
	if _, err := Replay([]Event{claim, start, park, halted}); !errors.Is(err, ErrTransition) {
		t.Errorf("suspend from a halt: err = %v, want %v", err, ErrTransition)
	}
	twice := mustSeq(t, mustEvent(t, "A", KindRunSuspended, SuspendPayload{}), 4)
	if _, err := Replay([]Event{claim, start, suspend, twice}); !errors.Is(err, ErrTransition) {
		t.Errorf("suspend an already-suspended run: err = %v, want %v", err, ErrTransition)
	}
	done := mustSeq(t, mustEvent(t, "A", KindRunCompleted, CompletePayload{}), 4)
	after := mustSeq(t, mustEvent(t, "A", KindRunSuspended, SuspendPayload{}), 5)
	if _, err := Replay([]Event{claim, start, done, after}); !errors.Is(err, ErrTerminalState) {
		t.Errorf("suspend after the close: err = %v, want %v", err, ErrTerminalState)
	}

	// A blocker row with no name cannot land: AC4 names every item of the loss.
	nameless := mustSeq(t, mustEvent(t, "A", KindRunSuspended,
		SuspendPayload{Forced: true, Lost: []Blocker{{Kind: BlockerSubagent}}}), 4)
	if _, err := Replay([]Event{claim, start, suspend, nameless}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("a lost item with no name: err = %v, want %v", err, ErrReplayInconsistent)
	}
	unknownKind := mustSeq(t, mustEvent(t, "A", KindRunSuspended,
		SuspendPayload{Lost: []Blocker{{Kind: "cron", Name: "nightly"}}}), 4)
	if _, err := Replay([]Event{claim, start, suspend, unknownKind}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("a lost item of an unknown kind: err = %v, want %v", err, ErrReplayInconsistent)
	}
}

// SPEC-054 AC2 and D3: the resume from suspended continues the same attempt. It
// carries the no-budget marker, spends nothing, writes no claim, and moves the
// attempt boundary so the parked time never counts against a cap.
func TestReplayResumeFromSuspendedSpendsNoBudget(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1, Ticket: "A", Workflow: "orchestrate"}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	suspend := mustSeq(t, mustEvent(t, "A", KindRunSuspended,
		SuspendPayload{Lost: []Blocker{{Kind: BlockerSubagent, Name: "ic4"}}}), 3)
	resume := mustSeq(t, mustEvent(t, "A", KindRunResumed, ResumePayload{NoBudget: true}), 4)

	st, err := Replay([]Event{claim, start, suspend, resume})
	if err != nil {
		t.Fatalf("resume from suspended: %v", err)
	}
	if st.Name() != "running" {
		t.Fatalf("state after the resume = %s, want running", st.Name())
	}
	if st.Suspend != nil {
		t.Errorf("the resume left the suspension record: %+v", st.Suspend)
	}
	if st.AttemptTS != resume.TS {
		t.Errorf("attempt boundary = %q, want the resume row's stamp %q (D3)", st.AttemptTS, resume.TS)
	}
	if st.ClaimCount != 1 {
		t.Errorf("claims = %d, want 1: the resume is the same attempt (AC2)", st.ClaimCount)
	}
	if len(st.Halts) != 0 {
		t.Errorf("the resume wrote halts: %+v, want none (D1)", st.Halts)
	}

	// The marker is required, and a halt reason cannot ride it.
	bare := mustSeq(t, mustEvent(t, "A", KindRunResumed, ResumePayload{}), 4)
	if _, err := Replay([]Event{claim, start, suspend, bare}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("resume from suspended with no marker: err = %v, want %v", err, ErrReplayInconsistent)
	}
	reasoned := mustSeq(t, mustEvent(t, "A", KindRunResumed,
		ResumePayload{Reason: "stalled", NoBudget: true}), 4)
	if _, err := Replay([]Event{claim, start, suspend, reasoned}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("resume from suspended naming a halt reason: err = %v, want %v",
			err, ErrReplayInconsistent)
	}

	// The marker belongs to this edge alone: a resume that leaves a named halt
	// spends that reason's budget and cannot claim the marker.
	park := mustSeq(t, mustEvent(t, "B", KindRunHalted,
		HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 2}), 3)
	marker := mustSeq(t, mustEvent(t, "B", KindRunResumed,
		ResumePayload{Reason: "stalled", NoBudget: true}), 4)
	if _, err := Replay([]Event{
		mustSeq(t, mustEvent(t, "B", KindRunClaimed, ClaimPayload{Owner: "w", Token: 1}), 1),
		mustSeq(t, mustEvent(t, "B", KindRunStarted, StartPayload{StallLimitS: 60}), 2),
		park, marker,
	}); !errors.Is(err, ErrReplayInconsistent) {
		t.Errorf("the marker on a halt resume: err = %v, want %v", err, ErrReplayInconsistent)
	}
}

// SPEC-054 D6 and SPEC-068 CDT-921 AC4: a suspended run has no live session.
// The operator close and every named halt leave it; liveness rows are refused.
func TestReplaySuspendedRunTakesOperatorCloseOrNamedHalt(t *testing.T) {
	claim := mustSeq(t, mustEvent(t, "A", KindRunClaimed,
		ClaimPayload{Owner: "w", Token: 1, Ticket: "A", Workflow: "orchestrate"}), 1)
	start := mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 2)
	suspend := mustSeq(t, mustEvent(t, "A", KindRunSuspended, SuspendPayload{}), 3)
	base := []Event{claim, start, suspend}

	stop := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: ReasonOperatorHalt, RetryBudget: 0, RetryRemaining: 0}), 4)
	st, err := Replay(append(append([]Event(nil), base...), stop))
	if err != nil {
		t.Fatalf("stop a suspended run: %v", err)
	}
	if st.Name() != "halted:operator_halt" {
		t.Fatalf("state after the close = %s, want halted:operator_halt (D5)", st.Name())
	}
	other := mustSeq(t, mustEvent(t, "A", KindRunHalted,
		HaltPayload{Reason: "stalled", RetryBudget: 2, RetryRemaining: 2}), 4)
	st, err = Replay(append(append([]Event(nil), base...), other))
	if err != nil {
		t.Errorf("a named halt from suspended: err = %v, want the transition", err)
	} else if st.Name() != "halted:stalled" {
		t.Errorf("state after a named halt from suspended = %s, want halted:stalled", st.Name())
	}

	// Nothing is alive to read: the liveness rows are transition refusals, so
	// the watchdog and the takeover have nothing to select (D6).
	for _, ev := range []Event{
		mustSeq(t, mustEvent(t, "A", KindHeartbeat, HeartbeatPayload{Owner: "w", Token: 1}), 4),
		mustSeq(t, mustEvent(t, "A", KindStintStarted, StintPayload{Stint: 1}), 4),
		mustSeq(t, mustEvent(t, "A", KindRunProgress,
			ProgressPayload{LastOutputTS: "2026-12-15T12:00:00Z"}), 4),
		mustSeq(t, mustEvent(t, "A", KindRunStarted, StartPayload{StallLimitS: 60}), 4),
	} {
		if _, err := Replay(append(append([]Event(nil), base...), ev)); !errors.Is(err, ErrTransition) {
			t.Errorf("%s from suspended: err = %v, want %v", ev.Kind, err, ErrTransition)
		}
	}

	// The queue's release row is the one side effect a parked run still
	// accepts — the sweep's shape (SPEC-044 CDT-838 AC2) on a suspended run.
	release := mustSeq(t, mustEvent(t, "A", KindSideEffect, Effect{
		Effect: EffectSlotRelease, Outcome: json.RawMessage(`{"released":true}`), IntentSeq: 1}), 4)
	if _, err := Replay(append(append([]Event(nil), base...), release)); errors.Is(err, ErrTransition) {
		t.Errorf("slot.release from suspended: %v, want the row accepted", err)
	}
}
