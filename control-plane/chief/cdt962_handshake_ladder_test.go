package chief

import (
	"context"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt962HandshakeHost is the fake host of the handshake-ladder proofs: it
// mirrors the node agent's start/resume verbs through actionsAgent, then
// answers the handshake as configured — refusing the attempt with a
// handshake_failed halt, or capturing the configured session row. A host with
// no session never answers: every attempt fails its handshake.
type cdt962HandshakeHost struct {
	*actionsAgent
	mu         sync.Mutex
	refuseLeft int
	sessionID  string
	now        func() time.Time
}

func (f *cdt962HandshakeHost) Supervise(ctx context.Context, eng *journal.Engine,
	req agent.StartRequest, out io.Writer) error {
	if err := f.actionsAgent.Supervise(ctx, eng, req, out); err != nil {
		return err
	}
	m := run.New(eng, req.RunID)
	if f.now != nil {
		m.Now = f.now
	}
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	f.mu.Lock()
	refuse := f.sessionID == ""
	if !refuse && f.refuseLeft > 0 {
		f.refuseLeft--
		refuse = true
	}
	session := f.sessionID
	f.mu.Unlock()
	if !refuse {
		return seedSessionRowErr(ctx, eng, req.RunID, session, true)
	}
	return m.Halt(ctx, st.Owner, st.Token, run.ReasonHandshakeFailed,
		"no captured session id within 2m0s: no output from the child")
}

// cdt962HostChief wires one fake-host Chief over the chief's base context.
func cdt962HostChief(t *testing.T, eng *journal.Engine, host *cdt962HandshakeHost) *Chief {
	t.Helper()
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: host},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 5 * time.Second
	c.baseCtx = context.WithValue(context.Background(), actionsBaseKey, true)
	return c
}

// cdt962Await polls one run's replayed state until cond holds, with a 5 s
// deadline; fail words the timeout against the last reading.
func cdt962Await(t *testing.T, eng *journal.Engine, runID string,
	cond func(*journal.State) bool, fail func(*journal.State) string) *journal.State {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := eng.RunState(context.Background(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatal(fail(st))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// cdt962AwaitNewHalt blocks until the run lands a handshake_failed halt row
// past afterSeq and answers its stamp.
func cdt962AwaitNewHalt(t *testing.T, eng *journal.Engine, runID string, afterSeq int64) time.Time {
	t.Helper()
	st := cdt962Await(t, eng, runID,
		func(s *journal.State) bool {
			return s.Status == journal.StatusHalted && s.Halt != nil &&
				s.Halt.Reason == run.ReasonHandshakeFailed && s.Halt.Seq > afterSeq
		},
		func(s *journal.State) string {
			return fmt.Sprintf("run %s landed no handshake_failed halt past seq %d within 5s: %+v",
				runID, afterSeq, s.Halt)
		})
	at, err := journal.ParseTS(st.Halt.TS)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// cdt962AwaitSession blocks until the run is running with the named journaled
// session captured.
func cdt962AwaitSession(t *testing.T, eng *journal.Engine, runID, want string) {
	t.Helper()
	cdt962Await(t, eng, runID,
		func(s *journal.State) bool {
			return s.Status == journal.StatusRunning && premiseSessionFromState(s).id == want
		},
		func(s *journal.State) string {
			return fmt.Sprintf("run %s did not start with session %q within 5s: %s session=%q",
				runID, want, s.Name(), premiseSessionFromState(s).id)
		})
}

// cdt962CountRecoveryStep counts one ladder step across the named runs.
func cdt962CountRecoveryStep(t *testing.T, eng *journal.Engine, step string, runIDs ...string) int {
	t.Helper()
	n := 0
	for _, runID := range runIDs {
		for _, row := range recoveryRowsOf(t, eng, runID) {
			if row.Ladder == LadderHandshakeFailed && row.Step == step {
				n++
			}
		}
	}
	return n
}

// MUST: SPEC-080 CDT-962 AC1 — a handshake_failed run gets up to three
// automatic retries per chiefd boot with growing backoff measured from the
// halt row (30 s, 2 min, 5 min), one journaled retry row each, and one
// operator question after the third; RetryBudgets admits the three resumes.
func TestCDT962HandshakeLadderRetriesThreeTimesThenAsks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngineWideStall(t)
	const runID = "CDT-962-LADDER"
	base := &actionsAgent{}
	host := &cdt962HandshakeHost{actionsAgent: base}
	c := cdt962HostChief(t, eng, host)
	c.Queue = queue.New(eng)
	host.now = c.now
	seedResumableStallReason(t, eng, runID, "grok", "sess-962", run.ReasonHandshakeFailed)
	ctx := context.Background()

	if DefaultHandshakeRetriesPerBoot != 3 {
		t.Fatalf("DefaultHandshakeRetriesPerBoot = %d, want 3", DefaultHandshakeRetriesPerBoot)
	}
	if run.RetryBudgets[run.ReasonHandshakeFailed] != 3 {
		t.Fatalf("RetryBudgets[handshake_failed] = %d, want 3",
			run.RetryBudgets[run.ReasonHandshakeFailed])
	}
	st := stateOfRun(t, eng, runID)
	haltSeq := st.Halt.Seq
	haltAt := cdt957HaltTS(t, eng, runID)
	wants := []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute}
	for i, wait := range wants {
		// No step inside the backoff.
		inside := haltAt.Add(wait - time.Second)
		c.Now = func() time.Time { return inside }
		steps, err := c.ScanHandshakes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 0 {
			t.Fatalf("retry %d inside backoff: steps = %+v, want none", i+1, steps)
		}
		// One retry row at the boundary; the fake host refuses the retry at
		// the same injected instant, opening the next halt row.
		at := haltAt.Add(wait)
		c.Now = func() time.Time { return at }
		steps, err = c.ScanHandshakes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 1 || steps[0].RunID != runID || steps[0].Step != stepRetry ||
			steps[0].Outcome != "resumed" {
			t.Fatalf("retry %d at the %s boundary: steps = %+v, want one retry", i+1, wait, steps)
		}
		if n := cdt962CountRecoveryStep(t, eng, stepRetry, runID); n != i+1 {
			t.Fatalf("retry rows = %d, want %d", n, i+1)
		}
		if n := cdt962CountRecoveryStep(t, eng, stepQuestion, runID); n != 0 {
			t.Fatalf("question rows before the third retry = %d, want none", n)
		}
		haltAt = cdt962AwaitNewHalt(t, eng, runID, haltSeq)
		haltSeq = stateOfRun(t, eng, runID).Halt.Seq
	}
	if n := len(base.recorded()); n != 3 {
		t.Fatalf("spawns = %d, want the three retries", n)
	}
	// After the third retry fails, the operator question lands once past the
	// last bound and stops.
	fourth := haltAt
	c.Now = func() time.Time { return fourth.Add(5*time.Minute - time.Second) }
	if steps, err := c.ScanHandshakes(ctx); err != nil {
		t.Fatal(err)
	} else if len(steps) != 0 {
		t.Fatalf("question inside the last backoff: steps = %+v, want none", steps)
	}
	c.Now = func() time.Time { return fourth.Add(5 * time.Minute) }
	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].RunID != runID || steps[0].Step != stepQuestion {
		t.Fatalf("after the third retry: steps = %+v, want one question", steps)
	}
	if n := cdt962CountRecoveryStep(t, eng, stepQuestion, runID); n != 1 {
		t.Errorf("question rows = %d, want one", n)
	}
	if n := cdt962CountRecoveryStep(t, eng, stepRetry, runID); n != 3 {
		t.Errorf("retry rows = %d, want three", n)
	}
	if n := len(base.recorded()); n != 3 {
		t.Errorf("spawns past the question = %d, want the three retries only", n)
	}
	if steps, err = c.ScanHandshakes(ctx); err != nil {
		t.Fatal(err)
	} else if len(steps) != 0 {
		t.Errorf("the ladder spoke past its question: %+v", steps)
	}
}

// cdt962AwaitStarted blocks until the retry's fake supervision has journaled
// the start intent and stint, so the next halt and the session seed land on a
// run whose spawn is complete.
func cdt962AwaitStarted(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	cdt962Await(t, eng, runID,
		func(s *journal.State) bool {
			return s.Status == journal.StatusRunning && s.Stint >= 1 &&
				startIntents(t, eng, runID) >= 1
		},
		func(s *journal.State) string {
			return fmt.Sprintf("run %s did not reach its started stint within 5s: %s stint=%d",
				runID, s.Name(), s.Stint)
		})
}

// MUST: SPEC-080 CDT-962 AC1 — a session-less failure starts a fresh -rN
// attempt, and the boot's allowance and growing 30 s / 2 min / 5 min backoff
// span that fresh-attempt chain: three retries, then one operator question.
func TestCDT962HandshakeLadderFreshChainSharesBootAllowance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngineWideStall(t)
	const ticket = "CDT-962-CHAIN"
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	ctx := context.Background()

	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "")
	halts := []time.Time{cdt957HaltAt(t, eng, ticket, c.now())}
	wants := []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute}
	for i, wait := range wants {
		next := fmt.Sprintf("%s-r%d", ticket, i+2)
		c.Now = func() time.Time { return halts[i].Add(wait) }
		steps, err := c.ScanHandshakes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "retried" {
			t.Fatalf("retry %d pass = %+v, want one fresh retry", i+1, steps)
		}
		if got := ag.recorded(); len(got) != i+1 || got[i].RunID != next {
			t.Fatalf("spawns = %+v, want %s", got, next)
		}
		cdt962AwaitStarted(t, eng, next)
		halts = append(halts, cdt957HaltAt(t, eng, next, halts[i].Add(wait+time.Second)))
	}
	if n := cdt962CountRecoveryStep(t, eng, stepRetry, ticket, ticket+"-r2", ticket+"-r3"); n != 3 {
		t.Errorf("retry rows = %d, want the three fresh retries", n)
	}
	last := ticket + "-r4"
	c.Now = func() time.Time { return halts[3].Add(5*time.Minute - time.Second) }
	if steps, err := c.ScanHandshakes(ctx); err != nil || len(steps) != 0 {
		t.Fatalf("question inside the last backoff: steps = %+v err = %v", steps, err)
	}
	c.Now = func() time.Time { return halts[3].Add(5 * time.Minute) }
	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].RunID != last || steps[0].Step != stepQuestion {
		t.Fatalf("after the third fresh retry: steps = %+v, want the one question on %s",
			steps, last)
	}
	if n := len(recoveryRowsOf(t, eng, last)); n == 0 {
		t.Errorf("%s carries no recovery row", last)
	}
	if n := len(ag.recorded()); n != 3 {
		t.Errorf("spawns past the question = %d, want the three retries", n)
	}
}

// MUST: SPEC-080 CDT-962 AC3 — a host that fails the handshake twice and
// answers on the third attempt starts the run on the ladder alone: two retry
// rows (a fresh -r2 and -r3), no operator question, and the third attempt
// carries its captured session.
func TestCDT962HandshakeLadderFailTwiceThenAnswer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngineWideStall(t)
	const ticket = "CDT-962-TRY"
	base := &actionsAgent{}
	host := &cdt962HandshakeHost{
		actionsAgent: base,
		refuseLeft:   1,
		sessionID:    "sess-962-r3",
	}
	c := cdt962HostChief(t, eng, host)
	c.Queue = queue.New(eng)
	host.now = c.now
	ctx := context.Background()

	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "")
	cdt918Halt(t, eng, ticket, run.ReasonHandshakeFailed)

	// Attempt 1 fails session-less: the ladder starts the fresh -r2 attempt,
	// and the fake host refuses that second attempt's handshake too.
	cdt957PastHandshakeBackoff(t, c, ticket)
	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "retried" {
		t.Fatalf("attempt 1 pass = %+v, want one fresh retry", steps)
	}
	second := ticket + "-r2"
	if calls := base.recorded(); len(calls) != 1 || calls[0].RunID != second {
		t.Fatalf("spawns = %+v, want %s", calls, second)
	}
	cdt962AwaitNewHalt(t, eng, second, 0)

	// Attempt 2 fails session-less at its own halt row: the ladder starts -r3.
	cdt957PastHandshakeBackoff(t, c, second)
	steps, err = c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].RunID != second || steps[0].Step != stepRetry ||
		steps[0].Outcome != "retried" {
		t.Fatalf("attempt 2 pass = %+v, want the fresh -r3 retry (rows %+v)",
			steps, recoveryRowsOf(t, eng, second))
	}
	third := ticket + "-r3"
	calls := base.recorded()
	if len(calls) != 2 || calls[1].RunID != third {
		t.Fatalf("spawns = %+v, want %s after %s", calls, third, second)
	}

	// Attempt 3 answers: the fake host captures its session and the run starts
	// with no operator action.
	cdt962AwaitSession(t, eng, third, "sess-962-r3")
	if n := cdt962CountRecoveryStep(t, eng, stepRetry, ticket, second, third); n != 2 {
		t.Errorf("retry rows = %d, want two", n)
	}
	if n := cdt962CountRecoveryStep(t, eng, stepQuestion, ticket, second, third); n != 0 {
		t.Errorf("question rows = %d, want none: the third attempt started", n)
	}
	if events, err := eng.Events(ctx, ticket+"-r4"); err != nil || len(events) != 0 {
		t.Errorf("a fourth attempt was allocated: events=%d err=%v", len(events), err)
	}
}

// MUST: SPEC-080 CDT-962 AC1 — two chiefd boots inside one wall-clock second
// carry distinct boot identity, so the second boot's handshake allowance is
// fresh instead of reading the first boot's spent count.
func TestCDT962HandshakeLadderSameSecondRebootGetsFreshAllowance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngineWideStall(t)
	const ticket = "CDT-962-SAMESEC"
	base := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	ag1 := &actionsAgent{}
	c1 := newActionsChief(t, eng, ag1)
	c1.Queue = queue.New(eng)
	c1.started = base.Add(100 * time.Millisecond)
	ag2 := &actionsAgent{}
	c2 := newActionsChief(t, eng, ag2)
	c2.Queue = queue.New(eng)
	c2.started = base.Add(100*time.Millisecond + time.Nanosecond)
	if journal.FormatTS(c1.started) != journal.FormatTS(c2.started) {
		t.Fatalf("fixture boots are not in the same second: %q vs %q",
			journal.FormatTS(c1.started), journal.FormatTS(c2.started))
	}
	if c1.bootStamp() == c2.bootStamp() {
		t.Fatalf("same-second boots share one stamp %q, want distinct boot identity",
			c1.bootStamp())
	}

	ctx := context.Background()
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "")
	halts := []time.Time{cdt957HaltAt(t, eng, ticket, base)}
	wants := []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute}
	for i, wait := range wants {
		next := fmt.Sprintf("%s-r%d", ticket, i+2)
		c1.Now = func() time.Time { return halts[i].Add(wait) }
		steps, err := c1.ScanHandshakes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "retried" {
			t.Fatalf("boot 1 retry %d = %+v, want one fresh retry", i+1, steps)
		}
		if calls := ag1.recorded(); len(calls) != i+1 || calls[i].RunID != next {
			t.Fatalf("boot 1 spawns = %+v, want %s", calls, next)
		}
		cdt962AwaitStarted(t, eng, next)
		halts = append(halts, cdt957HaltAt(t, eng, next, halts[i].Add(wait+time.Second)))
	}
	if n := len(ag1.recorded()); n != 3 {
		t.Fatalf("boot 1 spawns = %d, want three", n)
	}
	last := ticket + "-r4"
	// Boot 1's allowance is spent: past the last backoff it asks the operator.
	c1.Now = func() time.Time { return halts[3].Add(5 * time.Minute) }
	steps, err := c1.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].RunID != last || steps[0].Step != stepQuestion {
		t.Fatalf("boot 1 past its third retry = %+v, want the operator question on %s",
			steps, last)
	}

	// Boot 2 started inside the same wall-clock second; its own identity grants
	// a fresh allowance measured from the latest halt.
	c2.Now = func() time.Time { return halts[3].Add(30 * time.Second) }
	steps, err = c2.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].RunID != last || steps[0].Step != stepRetry ||
		steps[0].Outcome != "retried" {
		t.Fatalf("same-second reboot = %+v, want one fresh retry on %s", steps, last)
	}
	calls := ag2.recorded()
	if len(calls) != 1 || calls[0].RunID != ticket+"-r5" {
		t.Fatalf("boot 2 spawns = %+v, want the fresh %s-r5 attempt", calls, ticket)
	}
}
