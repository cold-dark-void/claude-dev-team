package chief

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt962SeedBootRun leaves one running run with a journaled session and the
// Grok start record the resume route reads.
func cdt962SeedBootRun(t *testing.T, eng *journal.Engine, runID, sessionID string) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, runID, "orchestrate", takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, "grok")
	seedSessionRow(t, eng, runID, sessionID, true)
}

// cdt962BootChief wires one booted Chief over the shared record.
func cdt962BootChief(t *testing.T, eng *journal.Engine, ag *actionsAgent, started time.Time) *Chief {
	t.Helper()
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	c.started = started
	return c
}

// MUST: SPEC-080 CDT-962 AC6 — a boot pass that finds every recorded runner PID
// dead at once treats the deaths as a host restart: each run resumes on its own
// journaled session, claims no new -rN attempt, and spends none of its
// lease_lost budget. Two boots over the same record behave the same, and a
// later death in the same boot is an ordinary dead-runner halt.
func TestCDT962HostRestartBootResumesBothRunsOnOwnSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngine(t)
	ctx := context.Background()
	const runA, runB = "CDT-962-A", "CDT-962-B"
	cdt962SeedBootRun(t, eng, runA, "sess-962-a")
	cdt962SeedBootRun(t, eng, runB, "sess-962-b")
	dead := cdt860DeadPID(t)
	for _, id := range []string{runA, runB} {
		cdt860PidFile(t, id, map[string]any{
			"runner_pid": dead, "supervisor_pid": 999999, "started_unix": 1,
		})
	}

	bootAt := time.Now().UTC().Truncate(time.Second)
	ag1 := &actionsAgent{}
	c1 := cdt962BootChief(t, eng, ag1, bootAt)
	if steps, err := c1.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 1 halt pass: %v", err)
	} else if len(steps) != 2 {
		t.Fatalf("boot 1 halt pass = %+v, want two halts", steps)
	}
	assertBootHalts := func(label string, eng *journal.Engine, id string, hostRestart bool, remaining int) {
		t.Helper()
		st := stateOfRun(t, eng, id)
		if st.Halt == nil || st.Halt.Reason != run.ReasonLeaseLost {
			t.Fatalf("%s %s: halt = %+v, want lease_lost", label, id, st.Halt)
		}
		if st.Halt.HostRestart != hostRestart {
			t.Errorf("%s %s: host_restart = %v, want %v", label, id, st.Halt.HostRestart, hostRestart)
		}
		if st.Halt.Remaining != remaining {
			t.Errorf("%s %s: retry_remaining = %d, want %d", label, id, st.Halt.Remaining, remaining)
		}
	}
	for _, id := range []string{runA, runB} {
		assertBootHalts("boot 1", eng, id, true, 1)
	}
	if n := len(ag1.recorded()); n != 0 {
		t.Fatalf("boot 1 halt pass spawned %d runs, want none", n)
	}
	if steps, err := c1.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 1 retry pass: %v", err)
	} else if len(steps) != 2 {
		t.Fatalf("boot 1 retry pass = %+v, want two retries", steps)
	}
	assertBootResumes := func(label string, ag *actionsAgent, wantSpawns int) {
		t.Helper()
		calls := ag.recorded()
		if len(calls) != wantSpawns {
			t.Fatalf("%s spawns = %d, want %d", label, len(calls), wantSpawns)
		}
		want := map[string]string{runA: "sess-962-a", runB: "sess-962-b"}
		for _, call := range calls {
			if call.RunID != runA && call.RunID != runB {
				t.Fatalf("%s claimed a new attempt %q, want the same run id", label, call.RunID)
			}
			if call.Request.ResumeSessionID != want[call.RunID] {
				t.Errorf("%s %s resumed session %q, want %q", label, call.RunID,
					call.Request.ResumeSessionID, want[call.RunID])
			}
		}
	}
	assertBootResumes("boot 1", ag1, 2)
	for _, id := range []string{runA, runB} {
		if got := stateOfRun(t, eng, id).Name(); got != "running" {
			t.Fatalf("boot 1 %s state = %s, want running", id, got)
		}
	}

	// Boot 2 over the same dead pidfiles: the lease_lost budget window is still
	// unspent (remaining 1) and every run resumes on its own session again.
	ag2 := &actionsAgent{}
	c2 := cdt962BootChief(t, eng, ag2, bootAt.Add(time.Hour))
	if steps, err := c2.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 2 halt pass: %v", err)
	} else if len(steps) != 2 {
		t.Fatalf("boot 2 halt pass = %+v, want two halts", steps)
	}
	for _, id := range []string{runA, runB} {
		assertBootHalts("boot 2", eng, id, true, 1)
		st := stateOfRun(t, eng, id)
		if len(st.Halts) != 2 || !st.Halts[0].HostRestart || !st.Halts[1].HostRestart {
			t.Errorf("boot 2 %s halts = %+v, want both host-restart halts", id, st.Halts)
		}
	}
	if steps, err := c2.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 2 retry pass: %v", err)
	} else if len(steps) != 2 {
		t.Fatalf("boot 2 retry pass = %+v, want two retries", steps)
	}
	assertBootResumes("boot 2", ag2, 2)
	for _, id := range []string{runA, runB} {
		if got := stateOfRun(t, eng, id).Name(); got != "running" {
			t.Fatalf("boot 2 %s state = %s, want running", id, got)
		}
		if events, err := eng.Events(ctx, id+"-r2"); err != nil || len(events) != 0 {
			t.Errorf("boot 2 allocated %s-r2: events=%d err=%v", id, len(events), err)
		}
	}

	// A later death in the same boot is an ordinary dead-runner halt: the
	// once-per-boot host-restart mark is spent, and its budget spends as shipped.
	if steps, err := c2.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 2 second-death pass: %v", err)
	} else if len(steps) != 2 {
		t.Fatalf("boot 2 second-death pass = %+v, want two halts", steps)
	}
	for _, id := range []string{runA, runB} {
		st := stateOfRun(t, eng, id)
		if st.Halt == nil || st.Halt.HostRestart {
			t.Errorf("boot 2 later death %s halt = %+v, want an ordinary lease_lost halt", id, st.Halt)
		}
		if st.Halt.Remaining != 1 {
			t.Errorf("boot 2 later death %s retry_remaining = %d, want 1 as shipped",
				id, st.Halt.Remaining)
		}
	}
	// The ordinary halt retries once; the next ordinary death spends the
	// reason's budget of 1 and the ladder asks the operator.
	if _, err := c2.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 2 ordinary retry pass: %v", err)
	}
	if _, err := c2.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 2 third-death pass: %v", err)
	}
	for _, id := range []string{runA, runB} {
		st := stateOfRun(t, eng, id)
		if st.Halt == nil || st.Halt.HostRestart || st.Halt.Remaining != 0 {
			t.Errorf("boot 2 third death %s halt = %+v, want ordinary with remaining 0", id, st.Halt)
		}
	}
	if _, err := c2.ScanRunners(ctx); err != nil {
		t.Fatalf("boot 2 question pass: %v", err)
	}
	for _, id := range []string{runA, runB} {
		var asked bool
		for _, row := range recoveryRowsOf(t, eng, id) {
			if row.Ladder == LadderLeaseLost && row.Step == stepQuestion {
				asked = true
			}
		}
		if !asked {
			t.Errorf("%s asked no operator question after the ordinary budget spent", id)
		}
	}
}

// MUST: SPEC-080 CDT-962 AC7 — an operator /resume of a halted:lease_lost run
// whose journaled session is intact is allowed whatever the remaining budget;
// a run with no journaled session keeps ErrNoJournaledSession.
func TestCDT962ResumeOfLeaseLostAllowedWhateverBudget(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()

	t.Run("intact session with spent budget", func(t *testing.T) {
		eng := newEngine(t)
		const runID = "CDT-962-RESUME"
		ag := &actionsAgent{}
		c := newActionsChief(t, eng, ag)
		c.Queue = queue.New(eng)
		cdt962SeedBootRun(t, eng, runID, "sess-962-resume")

		m := run.New(eng, runID)
		if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonLeaseLost, "dead runner"); err != nil {
			t.Fatal(err)
		}
		if err := m.Resume(ctx, takeoverOwner, 1); err != nil {
			t.Fatal(err)
		}
		if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonLeaseLost, "dead again"); err != nil {
			t.Fatal(err)
		}
		st := stateOfRun(t, eng, runID)
		if st.Halt == nil || st.Halt.Remaining != 0 {
			t.Fatalf("fixture halt = %+v, want a spent lease_lost budget", st.Halt)
		}

		res, err := c.Resume(ctx, runID)
		if err != nil {
			t.Fatalf("resume of a spent lease_lost run with a session: %v", err)
		}
		if res.RunID != runID || !res.Resumed {
			t.Fatalf("resume = %+v, want the same run resumed", res)
		}
		if got := stateOfRun(t, eng, runID).Name(); got != "running" {
			t.Fatalf("state after resume = %s, want running", got)
		}
		calls := ag.recorded()
		if len(calls) != 1 || calls[0].RunID != runID {
			t.Fatalf("resume spawns = %+v, want the one same-run resume", calls)
		}
		if calls[0].Request.ResumeSessionID != "sess-962-resume" {
			t.Errorf("resume session = %q, want the journaled session",
				calls[0].Request.ResumeSessionID)
		}
		if !calls[0].Request.CorrectionResume {
			t.Errorf("resume request = %+v, want the no-budget correction resume", calls[0].Request)
		}
	})

	t.Run("no journaled session keeps the refusal", func(t *testing.T) {
		eng := newEngine(t)
		const runID = "CDT-962-NOSESS"
		ag := &actionsAgent{}
		c := newActionsChief(t, eng, ag)
		c.Queue = queue.New(eng)
		seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")

		m := run.New(eng, runID)
		if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonLeaseLost, "dead runner"); err != nil {
			t.Fatal(err)
		}
		if err := m.Resume(ctx, takeoverOwner, 1); err != nil {
			t.Fatal(err)
		}
		if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonLeaseLost, "dead again"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Resume(ctx, runID); !errors.Is(err, ErrNoJournaledSession) {
			t.Fatalf("resume err = %v, want %v", err, ErrNoJournaledSession)
		}
		if n := len(ag.recorded()); n != 0 {
			t.Errorf("spawns = %d, want none without a journaled session", n)
		}
		if got := stateOfRun(t, eng, runID).Name(); got != "halted:lease_lost" {
			t.Errorf("state = %s, want the halt to stand", got)
		}
	})
}

// The host-restart halt's detail names the boot reading without changing the
// lease_lost reason or adding an event kind.
func TestCDT962HostRestartHaltDetailNamesTheReading(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngine(t)
	ctx := context.Background()
	const runID = "CDT-962-DETAIL"
	cdt962SeedBootRun(t, eng, runID, "sess-962-detail")
	cdt860PidFile(t, runID, map[string]any{
		"runner_pid": cdt860DeadPID(t), "supervisor_pid": 999999, "started_unix": 1,
	})
	ag := &actionsAgent{}
	c := cdt962BootChief(t, eng, ag, time.Now().UTC())
	steps, err := c.ScanRunners(ctx)
	if err != nil {
		t.Fatalf("ScanRunners: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepHalt {
		t.Fatalf("steps = %+v, want the one halt step", steps)
	}
	st := stateOfRun(t, eng, runID)
	if st.Halt == nil || !strings.Contains(st.Halt.Detail, "host restart") {
		t.Errorf("halt detail = %+v, want it to name the host-restart reading", st.Halt)
	}
	if n := countRows(t, eng, runID, journal.KindRunHalted, ""); n != 1 {
		t.Errorf("run_halted rows = %d, want one", n)
	}
	if rec := agent.ProbeRunner(runID); rec.State != agent.ProcessDead {
		t.Errorf("probe reading = %+v, want the recorded dead runner", rec)
	}
}

// MUST: SPEC-080 CDT-962 AC6/AC9 — host-restart classification is fixed on the
// boot pass: a mixed live/dead boot is not a host restart, and a runner that
// was live at the boot pass and dies later in the same boot gets an ordinary
// lease_lost halt that keeps its budget.
func TestCDT962HostRestartMixedBootKeepsLaterDeathOrdinary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngine(t)
	ctx := context.Background()
	const deadRun, liveRun = "CDT-962-BOOT-DEAD", "CDT-962-BOOT-LIVE"
	cdt962SeedBootRun(t, eng, deadRun, "sess-962-dead")
	cdt962SeedBootRun(t, eng, liveRun, "sess-962-live")
	dead := cdt860DeadPID(t)
	cdt860PidFile(t, deadRun, map[string]any{
		"runner_pid": dead, "supervisor_pid": 999999, "started_unix": 1,
	})
	cdt860PidFile(t, liveRun, map[string]any{
		"runner_pid": os.Getpid(), "supervisor_pid": 999999, "started_unix": 1,
	})

	ag := &actionsAgent{}
	c := cdt962BootChief(t, eng, ag, time.Now().UTC().Truncate(time.Second))
	steps, err := c.ScanRunners(ctx)
	if err != nil {
		t.Fatalf("boot pass: %v", err)
	}
	if len(steps) != 1 || steps[0].RunID != deadRun || steps[0].Step != stepHalt {
		t.Fatalf("boot pass = %+v, want the dead run's halt alone", steps)
	}
	st := stateOfRun(t, eng, deadRun)
	if st.Halt == nil || st.Halt.Reason != run.ReasonLeaseLost {
		t.Fatalf("boot pass %s halt = %+v, want lease_lost", deadRun, st.Halt)
	}
	if st.Halt.HostRestart {
		t.Errorf("mixed live/dead boot %s halt marked host_restart, want ordinary", deadRun)
	}
	if st.Halt.Remaining != 1 {
		t.Errorf("boot pass %s retry_remaining = %d, want 1 (budget unexempt)", deadRun,
			st.Halt.Remaining)
	}
	if got := stateOfRun(t, eng, liveRun).Name(); got != "running" {
		t.Fatalf("boot pass %s state = %s, want running", liveRun, got)
	}

	// The previously live runner dies later in the same boot. Its death is an
	// ordinary dead-runner halt: the boot pass fixed the host-restart set and
	// this run was not in it.
	cdt860PidFile(t, liveRun, map[string]any{
		"runner_pid": dead, "supervisor_pid": 999999, "started_unix": 1,
	})
	steps, err = c.ScanRunners(ctx)
	if err != nil {
		t.Fatalf("later-death pass: %v", err)
	}
	var haltedLive bool
	for _, s := range steps {
		if s.RunID == liveRun && s.Step == stepHalt {
			haltedLive = true
		}
	}
	if !haltedLive {
		t.Fatalf("later-death pass = %+v, want %s's halt", steps, liveRun)
	}
	st = stateOfRun(t, eng, liveRun)
	if st.Halt == nil || st.Halt.Reason != run.ReasonLeaseLost {
		t.Fatalf("later death %s halt = %+v, want lease_lost", liveRun, st.Halt)
	}
	if st.Halt.HostRestart {
		t.Errorf("later death %s marked host_restart, want ordinary", liveRun)
	}
	if st.Halt.Remaining != 1 {
		t.Errorf("later death %s retry_remaining = %d, want 1 (ordinary budget)", liveRun,
			st.Halt.Remaining)
	}
}
