package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-860 AC4 and AC5: the dead-runner reconciliation and the
// per-boot handshake allowance. The fixtures are a temp record root (the pidfile
// lives under $MROOT/.claude/runs/agent, which newEngine points at a temp dir),
// a real dead child, the slot ledger, and the resume seam — never a live chiefd.

// cdt860DeadPID starts one child, waits for it, and returns its reaped pid: a
// pid this machine provably does not have.
func cdt860DeadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start true: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait true: %v", err)
	}
	return pid
}

// cdt860PidFile writes one run's pidfile in the shape the node agent writes it.
func cdt860PidFile(t *testing.T, runID string, rec map[string]any) {
	t.Helper()
	root := os.Getenv("DEVTEAM_MROOT")
	dir := filepath.Join(root, ".claude", "runs", "agent")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runID+".pid"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// cdt860RunnerChief seeds one running run that holds its slot, with the journaled
// host command and session the resume route reads, and the chief carries the slot
// ledger.
func cdt860RunnerChief(t *testing.T, eng *journal.Engine, runID string) (
	*Chief, *actionsAgent, int) {
	t.Helper()
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	seedTakeoverRunning(t, eng, runID, takeoverOwner, "grok")
	seedSessionRow(t, eng, runID, "sess-860", true)
	granted, err := c.Queue.Grant(context.Background(), takeoverOwner, 1,
		queue.Request{RunID: runID, Runner: runID, Model: takeoverModel, Host: "grok"})
	if err != nil || !granted {
		t.Fatalf("grant the run its slot: granted=%v err=%v", granted, err)
	}
	// A second live-runner run keeps the boot pass from reading as a host
	// restart (SPEC-080 CDT-962 AC6): these fixtures exercise the ordinary
	// dead-runner ladder.
	cdt860LiveRunner(t, eng, runID+"-live")
	return c, ag, heldSlots(t, c, runID)
}

// cdt860LiveRunner seeds one running run whose recorded runner PID is alive,
// so the boot pass's every-recorded-PID-dead reading is false.
func cdt860LiveRunner(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, takeoverOwner, runID+"-ticket", "orchestrate", takeoverModel)
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, takeoverOwner, token, takeoverModel); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	seedStartIntent(t, eng, runID, "grok")
	cdt860PidFile(t, runID, map[string]any{
		"runner_pid": os.Getpid(), "supervisor_pid": os.Getpid(), "started_unix": 1,
	})
}

// AC4: a running run whose recorded runner PID is dead halts `lease_lost` through
// the state machine, releases its slot in the same transaction, and journals the
// ladder's halt step — on the watch cadence, through the runner PID the run's own
// pidfile names.
func TestDeadRunnerHaltsLeaseLostAndReleasesItsSlot(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-DEAD"
	c, ag, held := cdt860RunnerChief(t, eng, runID)
	if held != 1 {
		t.Fatalf("the seeded run holds %d slots, want 1", held)
	}
	cdt860PidFile(t, runID, map[string]any{
		"runner_pid": cdt860DeadPID(t), "supervisor_pid": os.Getpid(), "started_unix": 1,
	})

	steps, err := c.ScanRunners(context.Background())
	if err != nil {
		t.Fatalf("ScanRunners: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepHalt || steps[0].Outcome != "halted" {
		t.Fatalf("ScanRunners = %+v, want the one halt step", steps)
	}
	st := stateOfRun(t, eng, runID)
	if st.Name() != "halted:lease_lost" {
		t.Errorf("state = %s, want halted:lease_lost", st.Name())
	}
	if st.Halt == nil || st.Halt.Reason != run.ReasonLeaseLost {
		t.Fatalf("the halt row = %+v, want the lease_lost halt", st.Halt)
	}
	if st.Halt.Remaining != 1 {
		t.Errorf("the lease_lost halt's remaining budget = %d, want the reason's 1",
			st.Halt.Remaining)
	}
	// The slot left with the halt, in the same transaction.
	if n := heldSlots(t, c, runID); n != 0 {
		t.Errorf("the halted run holds %d slots, want none", n)
	}
	rows := recoveryRowsOf(t, eng, runID)
	if len(rows) != 1 || rows[0].Ladder != LadderLeaseLost || rows[0].Step != stepHalt {
		t.Fatalf("the record carries %+v, want the lease_lost halt step", rows)
	}
	if rows[0].Episode != haltEpisode(st.Halt.Seq) {
		t.Errorf("the episode = %q, want it keyed on the halt row's seq", rows[0].Episode)
	}
	// The halt is the machine's own: the reason is the shipped one, and no new
	// kind rode with it.
	if n := countRows(t, eng, runID, journal.KindRunHalted, ""); n != 1 {
		t.Errorf("run_halted rows = %d, want one", n)
	}
	if len(ag.recorded()) != 0 {
		t.Error("the halt re-spawned the run: the halt halts, the retry retries")
	}
}

// AC4's negative arms: a live runner PID, an unreadable record, a run with no
// pidfile, and a container run all keep the run running — the probe is the
// recorded runner PID and nothing else.
func TestDeadRunnerProbeHaltsNothingOnItsNegativeArms(t *testing.T) {
	cases := []struct {
		name string
		rec  map[string]any
		why  string
	}{
		{"a live runner pid", map[string]any{"runner_pid": os.Getpid(),
			"supervisor_pid": os.Getpid(), "started_unix": 1},
			"the runner process is alive"},
		{"no runner pid", map[string]any{"runner_pid": 0,
			"supervisor_pid": os.Getpid(), "started_unix": 1},
			"the record names no runner"},
		{"a container run", map[string]any{"runner_pid": cdt860DeadPID(t),
			"supervisor_pid": os.Getpid(), "started_unix": 1, "container": "ctr-860"},
			"a container outlives its client process"},
		{"an unreadable record", nil, "the pidfile is not a record"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			const runID = "CDT-860-NEG"
			c, ag, _ := cdt860RunnerChief(t, eng, runID)
			if tc.rec == nil {
				dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "runs", "agent")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, runID+".pid"),
					[]byte("not a record"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				cdt860PidFile(t, runID, tc.rec)
			}
			steps, err := c.ScanRunners(context.Background())
			if err != nil {
				t.Fatalf("ScanRunners: %v", err)
			}
			if len(steps) != 0 {
				t.Errorf("the ladder acted on a run whose runner is %s: %+v", tc.why, steps)
			}
			if got := stateOfRun(t, eng, runID).Name(); got != "running" {
				t.Errorf("state = %s, want running", got)
			}
			if n := heldSlots(t, c, runID); n != 1 {
				t.Errorf("the run holds %d slots, want the one it held", n)
			}
			if len(ag.recorded()) != 0 {
				t.Error("the pass spawned the run")
			}
		})
	}

	// A run with no pidfile at all is the same answer: nothing to probe.
	t.Run("no pidfile at all", func(t *testing.T) {
		eng := newEngine(t)
		const runID = "CDT-860-NOPID"
		c, _, _ := cdt860RunnerChief(t, eng, runID)
		steps, err := c.ScanRunners(context.Background())
		if err != nil {
			t.Fatalf("ScanRunners: %v", err)
		}
		if len(steps) != 0 {
			t.Errorf("the ladder acted on a run with no pidfile: %+v", steps)
		}
		if got := stateOfRun(t, eng, runID).Name(); got != "running" {
			t.Errorf("state = %s, want running", got)
		}
	})
}

// AC4: the dead runner's ladder retries once inside the reason's budget of 1,
// through the chief's resume route (the re-spawn that carries the premise), and
// a spent budget asks the operator once and stops.
func TestDeadRunnerLadderRetriesOnceThenAsksTheOperator(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-RETRY"
	c, ag, _ := cdt860RunnerChief(t, eng, runID)
	cdt860PidFile(t, runID, map[string]any{
		"runner_pid": cdt860DeadPID(t), "supervisor_pid": os.Getpid(), "started_unix": 1,
	})
	ctx := context.Background()

	if _, err := c.ScanRunners(ctx); err != nil {
		t.Fatalf("the halt pass: %v", err)
	}
	// The retry leg: the ladder resumes the run through the same route the
	// operator's resume rides, premise carried.
	steps, err := c.ScanRunners(ctx)
	if err != nil {
		t.Fatalf("the retry pass: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "resumed" {
		t.Fatalf("the retry pass = %+v, want the one resumed retry", steps)
	}
	if got := stateOfRun(t, eng, runID).Name(); got != "running" {
		t.Fatalf("state = %s, want the resumed run running", got)
	}
	calls := ag.recorded()
	if len(calls) != 1 {
		t.Fatalf("spawns = %d, want the one re-spawn", len(calls))
	}
	call := calls[0]
	if call.Request.Command != "grok" {
		t.Errorf("the re-spawn command = %q, want the host the start record names",
			call.Request.Command)
	}
	if call.Request.Handshake == nil {
		t.Fatal("the re-spawn carried no client handshake: the resume loads the session")
	}
	method, sessionID := acpLoadFrame(t, call.Request.Handshake(t.TempDir()))
	if method != "session/load" || sessionID != "sess-860" {
		t.Errorf("the re-spawn loads %q of %q, want session/load of the journaled session",
			method, sessionID)
	}

	// The re-spawned runner dies again on the next tick: the same dead pidfile is
	// the record's answer, and the ladder halts the run a second time. The
	// reason's budget of 1 is now spent, so the pass after it asks the operator.
	steps, err = c.ScanRunners(ctx)
	if err != nil {
		t.Fatalf("the second-halt pass: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepHalt {
		t.Fatalf("the second-halt pass = %+v, want the second halt step", steps)
	}
	if got := stateOfRun(t, eng, runID).Name(); got != "halted:lease_lost" {
		t.Fatalf("state = %s, want the second lease_lost halt", got)
	}
	steps, err = c.ScanRunners(ctx)
	if err != nil {
		t.Fatalf("the spent-budget pass: %v", err)
	}
	var question bool
	for _, s := range steps {
		if s.Step == stepQuestion {
			question = true
		}
		if s.Step == stepRetry {
			t.Errorf("the ladder spent a retry it did not have: %+v", s)
		}
	}
	if !question {
		t.Fatalf("the spent-budget pass = %+v, want the operator question", steps)
	}
	if len(ag.recorded()) != 1 {
		t.Errorf("spawns = %d, want the one retry: the spent budget spawns nothing",
			len(ag.recorded()))
	}
	// Served: the run needs the operator and names the sentence; the timeline and
	// the run row carry both steps of the episode.
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs/"+runID))
	for _, want := range []string{`"needs_operator":true`, `"operator_question"`,
		`"ladder":"lease_lost"`} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /v1/runs/{run} carries no %s: %s", want, body)
		}
	}
	// The question is the episode's last word: a re-tick writes nothing more.
	if steps, err = c.ScanRunners(ctx); err != nil {
		t.Fatalf("the re-tick: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("the ladder spoke past its question: %+v", steps)
	}
}

// AC8: a chiefd restart keeps the ladder's memory in the record — the fresh
// Chief over a halted lease_lost run with a spent budget asks the question, it
// never re-runs the retry the record already carries.
func TestDeadRunnerLadderSurvivesARestart(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-RS"
	c, ag, _ := cdt860RunnerChief(t, eng, runID)
	ag2 := &actionsAgent{}
	cdt860PidFile(t, runID, map[string]any{
		"runner_pid": cdt860DeadPID(t), "supervisor_pid": os.Getpid(), "started_unix": 1,
	})
	ctx := context.Background()
	if _, err := c.ScanRunners(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ScanRunners(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(ag.recorded()); n != 1 {
		t.Fatalf("spawns = %d, want the one retry", n)
	}
	// The runner dies again, spending the reason's budget.
	if _, err := c.ScanRunners(ctx); err != nil {
		t.Fatal(err)
	}

	// The restart: a new Chief over the same record — the run halted lease_lost
	// with its budget spent, and the same dead pidfile.
	c2 := newActionsChief(t, eng, ag2)
	c2.Queue = c.Queue
	c2.started = c.started.Add(time.Hour)
	steps, err := c2.ScanRunners(ctx)
	if err != nil {
		t.Fatalf("the restarted pass: %v", err)
	}
	var question bool
	for _, s := range steps {
		if s.Step == stepQuestion {
			question = true
		}
		if s.Step == stepRetry {
			t.Errorf("the restarted chief spent a retry the record already spent: %+v", s)
		}
	}
	if !question {
		t.Errorf("the restarted pass = %+v, want the operator question", steps)
	}
	if n := len(ag2.recorded()); n != 0 {
		t.Errorf("the restarted chief spawned %d runners, want none", n)
	}
	// The record carries the two halts' episodes: each halt keys its own episode
	// and the spent budget writes one question, never a second retry.
	rows := recoveryRowsOf(t, eng, runID)
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Step]++
	}
	if counts[stepHalt] != 2 || counts[stepRetry] != 1 || counts[stepQuestion] != 1 {
		t.Errorf("the record carries %+v, want two halts, one retry, one question", counts)
	}
}

// AC5 + SCOPE-Q-4 (amended by SPEC-080 CDT-962 AC1/AC3): a handshake_failed
// run gets three automatic retries per chiefd boot with growing backoff
// (30 s, 2 min, 5 min) and the operator question only after the third; a new
// boot grants a fresh allowance and the machine's budget admits the three
// resumes.
func TestHandshakeLadderGrantsThreeRetriesPerBoot(t *testing.T) {
	eng := newEngineWideStall(t)
	const runID = "CDT-860-HS"
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	seedResumableStallReason(t, eng, runID, "grok", "sess-hs", run.ReasonHandshakeFailed)
	ctx := context.Background()
	if run.RetryBudgets[run.ReasonHandshakeFailed] != 3 {
		t.Fatalf("RetryBudgets[handshake_failed] = %d, want 3",
			run.RetryBudgets[run.ReasonHandshakeFailed])
	}

	for i := 0; i < 3; i++ {
		cdt957PastHandshakeBackoff(t, c, runID)
		steps, err := c.ScanHandshakes(ctx)
		if err != nil {
			t.Fatalf("retry %d: %v", i+1, err)
		}
		if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "resumed" {
			t.Fatalf("retry %d pass = %+v, want the automatic retry", i+1, steps)
		}
		if len(ag.recorded()) != i+1 {
			t.Fatalf("spawns = %d, want %d", len(ag.recorded()), i+1)
		}
		at := c.now().Add(time.Second)
		m := run.New(eng, runID)
		m.Now = func() time.Time { return at }
		if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonHandshakeFailed,
			"the handshake failed again"); err != nil {
			t.Fatalf("handshake halt %d: %v", i+2, err)
		}
	}
	// Three retries this boot are spent: the next failure asks once.
	cdt957PastHandshakeBackoff(t, c, runID)
	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatalf("question pass: %v", err)
	}
	if len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Fatalf("question pass = %+v, want the operator question", steps)
	}
	if len(ag.recorded()) != 3 {
		t.Errorf("spawns = %d, want none past the third retry", len(ag.recorded()))
	}
	if n := countRows(t, eng, runID, journal.KindRunResumed, ""); n != 3 {
		t.Fatalf("run_resumed rows = %d, want the three retries", n)
	}
	// Served, and it is the boot's last word.
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/runs/"+runID))
	for _, want := range []string{`"needs_operator":true`, `"operator_question"`,
		`"ladder":"handshake_failed"`} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /v1/runs/{run} carries no %s: %s", want, body)
		}
	}
	if steps, err = c.ScanHandshakes(ctx); err != nil {
		t.Fatal(err)
	} else if len(steps) != 0 {
		t.Errorf("the ladder spoke past its question: %+v", steps)
	}

	// The machine's lifetime budget of 3 is paired with the ladder's three
	// retries: the next halt is refused as spent.
	m := run.New(eng, runID)
	if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonHandshakeFailed,
		"a fourth handshake failure"); err == nil {
		t.Error("the machine granted a fourth handshake_failed halt: its 3-resume " +
			"budget is spent")
	}
	const runB = "CDT-860-HS-B"
	seedResumableStallReason(t, eng, runB, "grok", "sess-hb", run.ReasonHandshakeFailed)
	ag2 := &actionsAgent{}
	c2 := newActionsChief(t, eng, ag2)
	c2.Queue = queue.New(eng)
	c2.started = c.started.Add(time.Hour)
	cdt957PastHandshakeBackoff(t, c2, runID, runB)
	steps, err = c2.ScanHandshakes(ctx)
	if err != nil {
		t.Fatalf("the new boot's pass: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("the new boot = %+v, want run A's refused retry and run B's fresh retry", steps)
	}
	byRun := map[string]HandshakeStep{}
	for _, s := range steps {
		byRun[s.RunID] = s
	}
	if s := byRun[runB]; s.Step != stepRetry || s.Outcome != "resumed" {
		t.Errorf("the new boot's fresh run = %+v, want its own automatic retry", s)
	}
	if s := byRun[runID]; s.Step != stepRetry || s.Outcome != "refused" {
		t.Errorf("the new boot on the budget-spent run = %+v, want the machine's refusal", s)
	}
	if n := len(ag2.recorded()); n != 1 {
		t.Errorf("the new boot spawned %d runners, want the fresh run's one retry", n)
	}
	if !strings.HasPrefix(byRun[runB].Episode, "boot:"+c2.bootStamp()) {
		t.Errorf("the new boot's episode = %q, want it keyed on its own boot stamp",
			byRun[runB].Episode)
	}
	if run.RetryBudgets[run.ReasonHandshakeFailed] != 3 {
		t.Errorf("RetryBudgets[handshake_failed] = %d, want 3",
			run.RetryBudgets[run.ReasonHandshakeFailed])
	}
}

// AC5: a handshake_failed run the ladder halts nothing else — the pass acts only
// on its own reason, and a run on any other state is untouched.
func TestHandshakeLadderIgnoresEveryOtherState(t *testing.T) {
	eng := newEngineWideStall(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	seedResumableStallReason(t, eng, "CDT-860-HS-STALL", "grok", "sess-1",
		run.ReasonStalled)
	seedTakeoverRunning(t, eng, "CDT-860-HS-LIVE", takeoverOwner, "grok")
	ctx := context.Background()

	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatalf("ScanHandshakes: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("the handshake ladder acted on other states: %+v", steps)
	}
	if len(ag.recorded()) != 0 {
		t.Error("the handshake ladder spawned a run it does not own")
	}
	if got := stateOfRun(t, eng, "CDT-860-HS-STALL").Name(); got != "halted:stalled" {
		t.Errorf("state = %s, want the stall halt it had", got)
	}
}

// probeRunner arms: the record the probe answers, including the container arm
// the caller must fail closed on.
func TestProbeRunnerAnswersAreTheRecordedRunner(t *testing.T) {
	eng := newEngine(t)
	const runID = "CDT-860-PROBE"
	_ = eng
	cdt860PidFile(t, runID, map[string]any{
		"runner_pid": os.Getpid(), "supervisor_pid": 999999, "started_unix": 1})
	if rec := agent.ProbeRunner(runID); rec.State != agent.ProcessAlive ||
		rec.PID != os.Getpid() || rec.Reason != "" {
		t.Errorf("the live probe = %+v, want the recorded runner pid alive", rec)
	}
	cdt860PidFile(t, runID, map[string]any{
		"runner_pid": cdt860DeadPID(t), "supervisor_pid": os.Getpid(), "started_unix": 1,
		"container": "ctr-1"})
	rec := agent.ProbeRunner(runID)
	if rec.State != agent.ProcessDead || rec.Container != "ctr-1" {
		t.Errorf("the container probe = %+v, want a dead client that names its container", rec)
	}
	if err := os.Remove(filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "runs",
		"agent", runID+".pid")); err != nil {
		t.Fatal(err)
	}
	if rec = agent.ProbeRunner(runID); rec.State != agent.ProcessUnknown ||
		rec.Reason == "" {
		t.Errorf("the no-pidfile probe = %+v, want ProcessUnknown with its reason", rec)
	}
}
