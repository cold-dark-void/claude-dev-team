package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-058 AC3 (CDT-874-C4): the bounded failed close of a correction this
// supervision never wrote. The bound is DefaultSteerQueueWait (seam
// Agent.SteerQueueWait, production default unchanged), its clock is the intent
// row's own queue stamp, and it is checked in deliverSteers for pending
// agent.steer rows NOT in sd.written, after steerBoundaryOpen — an open gate
// writes, a closed gate (or a row with no control line) past the bound closes
// failed with an outcome error naming the condition. Written rows stay
// governed by SteerAnswerWait; the close is outcome text only — no halt
// reason, no new kind, no halt row.

// cdt874C4Proc is the Process of the queue-bound proofs: it records every
// frame handed to Steer, so a proof can show the child received nothing.
type cdt874C4Proc struct {
	mu     sync.Mutex
	frames []string
	done   chan error
}

func (p *cdt874C4Proc) PID() int           { return 4247 }
func (p *cdt874C4Proc) Done() <-chan error { return p.done }
func (p *cdt874C4Proc) Wait() error        { return <-p.done }
func (p *cdt874C4Proc) Steer(message string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frames = append(p.frames, message)
	return nil
}
func (p *cdt874C4Proc) Stop(time.Duration) error    { return nil }
func (p *cdt874C4Proc) Signal(syscall.Signal) error { return nil }

func (p *cdt874C4Proc) got() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.frames...)
}

// cdt874C4OutcomeRows counts the agent.steer outcome rows one run carries —
// the at-least-once proof: one intent closes with exactly one outcome.
func cdt874C4OutcomeRows(t *testing.T, eng *journal.Engine, runID string) int {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range rows {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef struct {
			Effect    string          `json:"effect"`
			IntentSeq int64           `json:"intent_seq"`
			Outcome   json.RawMessage `json:"outcome"`
		}
		if json.Unmarshal(ev.Payload, &ef) == nil && ef.Effect == EffectSteer &&
			ef.IntentSeq != 0 && len(ef.Outcome) > 0 {
			n++
		}
	}
	return n
}

// cdt874C4OpenRun starts one running machine and agent pair for the
// deliverSteers proofs: claim, start, the closed-gate capture, and an
// injectable clock on both sides.
func cdt874C4OpenRun(t *testing.T, runID string) (*journal.Engine, *run.Machine, *Agent, *int64) {
	t.Helper()
	eng := newEngine(t)
	ctx := context.Background()
	m := run.New(eng, runID)
	m.Getenv = func(string) string { return stallLimit }
	a := nativeAgent()
	token, err := m.Claim(ctx, a.owner(), runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, a.owner(), token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	return eng, m, a, &token
}

// Q1: the bound, the seam, and the accessor mirror the SteerAnswerWait shape.
func TestSteerQueueWaitDefaultAndSeam(t *testing.T) {
	if DefaultSteerQueueWait != 5*time.Minute {
		t.Errorf("DefaultSteerQueueWait = %s, want 5m0s (production default unchanged)",
			DefaultSteerQueueWait)
	}
	if got := nativeAgent().steerQueueWait(); got != DefaultSteerQueueWait {
		t.Errorf("steerQueueWait() with the zero seam = %s, want the default", got)
	}
	a := nativeAgent()
	a.SteerQueueWait = 450 * time.Millisecond
	if got := a.steerQueueWait(); got != 450*time.Millisecond {
		t.Errorf("steerQueueWait() with the seam = %s, want 450ms", got)
	}
}

// Q3: the named reason lives in the outcome error text and names the
// condition — the bound and the fact that the frame never reached the session.
func TestSteerQueueBoundReasonNamesCondition(t *testing.T) {
	got := steerQueueBoundReason(900 * time.Millisecond)
	want := "no delivery within 900ms: the queued correction was never written to the session"
	if got != want {
		t.Errorf("steerQueueBoundReason(900ms) = %q, want %q", got, want)
	}
	if !strings.HasPrefix(got, SteerQueueBoundPrefix) {
		t.Errorf("reason %q does not start with SteerQueueBoundPrefix %q",
			got, SteerQueueBoundPrefix)
	}
	if !strings.Contains(got, "never written to the session") {
		t.Errorf("reason %q must name the condition: the correction was never written", got)
	}
}

// Q2: the due test runs on the intent row's queue stamp — due at exactly the
// bound, not due one nanosecond before it; a missing or unparsable stamp is
// never due (the close never guesses), and a non-positive wait never closes.
func TestSteerQueueExpiredAtQueueStamp(t *testing.T) {
	const ts = "2026-12-18T10:00:00Z"
	at, err := journal.ParseTS(ts)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		ts      string
		now     time.Time
		wait    time.Duration
		wantDue bool
	}{
		{"due at the bound", ts, at.Add(5 * time.Minute), 5 * time.Minute, true},
		{"not due at bound-1ns", ts, at.Add(5*time.Minute - time.Nanosecond), 5 * time.Minute, false},
		{"unparsable stamp is never due", "not-a-stamp", at.Add(time.Hour), time.Second, false},
		{"empty stamp is never due", "", at.Add(time.Hour), time.Second, false},
		{"zero wait never closes", ts, at.Add(time.Hour), 0, false},
		{"negative wait never closes", ts, at.Add(time.Hour), -time.Second, false},
	}
	for _, tc := range cases {
		if got := steerQueueExpired(tc.ts, tc.now, tc.wait); got != tc.wantDue {
			t.Errorf("%s: steerQueueExpired = %v, want %v", tc.name, got, tc.wantDue)
		}
	}
}

// AC1/AC3 (a): a pending pair this supervision has not written — here with a
// missing steer control line, the shape the busy/adopted population leaves —
// closes failed at the queue stamp + bound with the named reason and the
// intent's request id, writes nothing to the child, and leaves a row inside
// the bound queued. The run stays running; one outcome row closes the pair.
func TestSteerQueueBoundClosesUnwrittenAtQueueStamp(t *testing.T) {
	const runID = "CDT-874-QUEUE"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	ctx := context.Background()
	const wait = 900 * time.Millisecond
	a.SteerQueueWait = wait

	base := time.Now().UTC().Truncate(time.Second)
	m.Now = func() time.Time { return base }
	clock := base.Add(wait)
	a.Now = func() time.Time { return clock }

	// The closed-gate capture: named host, no boundary stamps, no idle.
	a.registerRunner(runID, Native{Stdout: &cdt874IdleSink{named: true}, Stderr: io.Discard})

	// Pair #1: an id-bearing frame with NO steer control line — the row can
	// never be written, so the bound must govern it.
	if _, _, err := m.Intent(ctx, a.owner(), *token,
		fmt.Sprintf("agent:steer:%s#1", runID), EffectSteer,
		map[string]any{"message": acpPromptFrame(7, "sess-cdt874", "the unwritten correction")}); err != nil {
		t.Fatal(err)
	}

	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v,%v), want (false,nil)", done, err)
	}

	e := steerPair(t, eng, runID, 1)
	if e.Pending() {
		t.Fatal("the past-bound unwritten pair stayed pending: the queue bound never fired")
	}
	out := decodeSteerOutcome(t, e)
	if out.Delivered == nil || *out.Delivered {
		t.Errorf("steer outcome = %+v, want delivered:false", out)
	}
	if want := steerQueueBoundReason(wait); out.Error != want {
		t.Errorf("steer outcome error = %q, want %q", out.Error, want)
	}
	if out.RequestID != 7 {
		t.Errorf("steer outcome request_id = %d, want 7 — the id the intent message carries",
			out.RequestID)
	}
	if n := len(proc.got()); n != 0 {
		t.Errorf("the child received %d frames, want 0 — the bound closes, it never writes", n)
	}
	if got := state(t, eng, runID).Name(); got != "running" {
		t.Errorf("state = %s, want running — the bound close never halts the run", got)
	}
	if n := cdt874C4OutcomeRows(t, eng, runID); n != 1 {
		t.Errorf("outcome rows = %d, want exactly 1 (at-least-once, no retry)", n)
	}

	// Pair #2, queued one second later, sits 1ns inside the bound: pending.
	base2 := base.Add(time.Second)
	m.Now = func() time.Time { return base2 }
	if _, _, err := m.Intent(ctx, a.owner(), *token,
		fmt.Sprintf("agent:steer:%s#2", runID), EffectSteer,
		map[string]any{"message": acpPromptFrame(8, "sess-cdt874", "the in-bound correction")}); err != nil {
		t.Fatal(err)
	}
	clock = base2.Add(wait - time.Nanosecond)
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v,%v), want (false,nil)", done, err)
	}
	if e2 := steerPair(t, eng, runID, 2); !e2.Pending() {
		t.Errorf("the in-bound pair closed with %s, want queued (pending)", e2.Outcome)
	}
	if n := cdt874C4OutcomeRows(t, eng, runID); n != 1 {
		t.Errorf("outcome rows = %d after the in-bound tick, want the pair #1 close alone", n)
	}
}

// Q2: the written population and the open-gate population keep their shipped
// paths. A written row past the queue bound stays on the answer-wait branch
// (SteerQueueWait never overrides SteerAnswerWait, and its close names the
// no-host-answer reason, never the queue-bound prefix); a row whose gate is
// open at the bound tick is written, not closed.
func TestSteerQueueBoundLeavesWrittenAndOpenGateRows(t *testing.T) {
	const runID = "CDT-874-WRITTEN"
	eng, m, a, token := cdt874C4OpenRun(t, runID)
	ctx := context.Background()
	a.SteerQueueWait = 100 * time.Millisecond
	a.SteerAnswerWait = 10 * time.Minute

	base := time.Now().UTC().Truncate(time.Second)
	m.Now = func() time.Time { return base }
	clock := base.Add(100 * time.Millisecond) // the queue bound is due
	a.Now = func() time.Time { return clock }
	a.registerRunner(runID, Native{Stdout: steerAnswerStub{}, Stderr: io.Discard})

	seq1, _, err := m.Intent(ctx, a.owner(), *token,
		fmt.Sprintf("agent:steer:%s#1", runID), EffectSteer,
		map[string]any{"message": acpPromptFrame(8, "sess-cdt874", "the written correction")})
	if err != nil {
		t.Fatal(err)
	}
	proc := &cdt874C4Proc{done: make(chan error)}
	var sd steerDelivery
	sd.noteSteerWrite(seq1, 8, true, clock) // this supervision wrote the frame at `clock`

	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v,%v), want (false,nil)", done, err)
	}
	if e := steerPair(t, eng, runID, 1); !e.Pending() {
		t.Fatalf("the written pair closed past the queue bound with %s — SteerQueueWait "+
			"must never override SteerAnswerWait", e.Outcome)
	}
	if n := len(proc.got()); n != 0 {
		t.Errorf("the written row was written again: %d frames, want 0", n)
	}

	// Past the answer bound the same row closes with the no-host-answer
	// reason — the existing branch governs, not the queue bound.
	clock = clock.Add(10 * time.Minute)
	if done, err := a.deliverSteers(ctx, m, *token, runID, proc, &sd); done || err != nil {
		t.Fatalf("deliverSteers = (%v,%v), want (false,nil)", done, err)
	}
	out := decodeSteerOutcome(t, steerPair(t, eng, runID, 1))
	if out.Delivered == nil || *out.Delivered {
		t.Errorf("steer outcome = %+v, want delivered:false", out)
	}
	if !strings.Contains(out.Error, "no host answer within 10m0s") {
		t.Errorf("steer outcome error = %q, want the written-frame no-host-answer reason",
			out.Error)
	}
	if strings.HasPrefix(out.Error, SteerQueueBoundPrefix) {
		t.Errorf("steer outcome error = %q, want no queue-bound close for a written row",
			out.Error)
	}

	// The open-gate row at a past-bound tick: the write path runs unchanged.
	const runID2 = "CDT-874-OPEN"
	eng2, m2, a2, token2 := cdt874C4OpenRun(t, runID2)
	a2.SteerQueueWait = 100 * time.Millisecond
	baseB := time.Now().UTC().Truncate(time.Second)
	m2.Now = func() time.Time { return baseB }
	a2.Now = func() time.Time { return baseB.Add(time.Hour) }
	sink := &cdt874IdleSink{named: true,
		toolTS: baseB.Add(time.Second).UTC().Format(time.RFC3339)}
	a2.registerRunner(runID2, Native{Stdout: sink, Stderr: io.Discard})
	if _, _, err := m2.Intent(ctx, a2.owner(), *token2,
		fmt.Sprintf("agent:steer:%s#1", runID2), EffectSteer,
		map[string]any{"message": acpPromptFrame(9, "sess-cdt874", "the open-gate correction")}); err != nil {
		t.Fatal(err)
	}
	msg := acpPromptFrame(9, "sess-cdt874", "the open-gate correction")
	if err := appendSteerLine(runID2, 1, msg); err != nil {
		t.Fatal(err)
	}
	proc2 := &cdt874C4Proc{done: make(chan error)}
	var sd2 steerDelivery
	if done, err := a2.deliverSteers(ctx, m2, *token2, runID2, proc2, &sd2); done || err != nil {
		t.Fatalf("deliverSteers = (%v,%v), want (false,nil)", done, err)
	}
	frames := proc2.got()
	if len(frames) != 1 || frames[0] != msg {
		t.Errorf("the open gate wrote %q, want the correction frame — the bound runs "+
			"only on the closed-gate path", frames)
	}
	if e := steerPair(t, eng2, runID2, 1); !e.Pending() {
		t.Errorf("the written row closed with %s, want the answer-wait pending shape",
			e.Outcome)
	}
}
