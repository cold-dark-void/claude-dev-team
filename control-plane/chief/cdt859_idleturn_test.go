package chief

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-859 AC2/AC4/AC5: the idle-turn finding. The fixtures are the
// fixture session tree (cdt859_liveness_test.go) and a temp record root; the
// clock is injected, so the ten-minute bound is pinned at 9m59s and 10m with no
// sleeping. No nudge, retry, question, halt, or state change is allowed here —
// CDT-860 owns the action.

// idleChief builds a Chief whose clock is fixed and whose idle bound is the named
// production default.
func idleChief(t *testing.T, eng *journal.Engine, now time.Time) *Chief {
	t.Helper()
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Now = func() time.Time { return now }
	c.idleBound = DefaultIdleTurnBound
	c.gitRun = func(_ context.Context, _ string, _ ...string) (string, error) {
		return "", fmt.Errorf("test: no git in this fixture")
	}
	return c
}

// seedIdleRun seeds one running Grok run whose session ended a completed turn at
// the given stamp.
func seedIdleRun(t *testing.T, eng *journal.Engine, runID, ticket string,
	turnEnd time.Time) *cdt859Session {
	t.Helper()
	f := cdt859FixSession(t, "sess-"+runID)
	f.turnEndedIdle(turnEnd)
	seedHostedRun(t, eng, runID, ticket, "grok", f.sid, "the premise")
	return f
}

// idleTurnRows folds the finding rows out of one run's replay.
func idleTurnRows(t *testing.T, eng *journal.Engine, runID string) []journal.Repair {
	t.Helper()
	st := stateOfRun(t, eng, runID)
	var out []journal.Repair
	for _, r := range st.Repairs {
		if r.Target == idleTurnTarget {
			out = append(out, r)
		}
	}
	return out
}

// AC2: an idle turn raises the finding once, journals one `repair` row keyed on
// the run and the turn-end stamp, serves idle_turn on GET /v1/checks beside
// stalled and no_progress, and a re-tick of the same episode writes nothing new.
func TestScanIdleTurnsRaisesOneRowPerEpisodeAndServesIt(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	ctx := context.Background()

	found, err := c.ScanIdleTurns(ctx)
	if err != nil {
		t.Fatalf("ScanIdleTurns: %v", err)
	}
	if len(found) != 1 || found[0].RunID != "CDT-859" {
		t.Fatalf("findings = %+v, want the one idle run", found)
	}
	if found[0].Seq == 0 {
		t.Error("the finding carries no journal seq")
	}
	if found[0].TurnEndTS != journal.FormatTS(turnEnd) {
		t.Errorf("turn_end_ts = %q, want the turn-end stamp", found[0].TurnEndTS)
	}
	if found[0].QuietS < 600 {
		t.Errorf("quiet_s = %d, want at least the 600 s bound", found[0].QuietS)
	}
	rows := idleTurnRows(t, eng, "CDT-859")
	if len(rows) != 1 {
		t.Fatalf("idle_turn rows = %d, want one", len(rows))
	}
	var obs idleTurnObservation
	if err := json.Unmarshal([]byte(rows[0].Observation), &obs); err != nil {
		t.Fatalf("observation %q: %v", rows[0].Observation, err)
	}
	if obs.TurnEndTS != journal.FormatTS(turnEnd) {
		t.Errorf("observation stamp = %q, want the turn-end stamp the episode is keyed on",
			obs.TurnEndTS)
	}
	if rows[0].Action == "" {
		t.Error("the row names no action")
	}

	// The record's closed kind set is unchanged: the finding rides an existing
	// kind, the `repair` row, and no run_halted row rides with it.
	events, err := eng.Events(ctx, "CDT-859")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[journal.Kind]int{}
	for _, ev := range events {
		kinds[ev.Kind]++
	}
	if kinds[journal.KindRepair] != 1 {
		t.Errorf("repair rows = %d, want the one finding row", kinds[journal.KindRepair])
	}
	if kinds[journal.KindRunHalted] != 0 {
		t.Errorf("run_halted rows = %d, want none", kinds[journal.KindRunHalted])
	}
	if st := stateOfRun(t, eng, "CDT-859"); st.Status != journal.StatusRunning {
		t.Errorf("state = %s, want the run to stay running: the finding acts on nothing",
			st.Name())
	}
	if st := stateOfRun(t, eng, "CDT-859"); st.Halt != nil {
		t.Errorf("halt = %+v, want none", st.Halt)
	}

	// The checks reading serves it, and the API carries it beside the other two.
	checks, err := c.Checks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Check{}
	for _, ck := range checks {
		byID[ck.RunID] = ck
	}
	if got := byID["CDT-859"]; !got.IdleTurn || got.State != "running" {
		t.Errorf("check = %+v, want idle_turn on the running run", got)
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	body := string(get(t, srv, "/v1/checks"))
	if !strings.Contains(body, `"idle_turn":true`) {
		t.Errorf("GET /v1/checks carries no idle_turn flag: %s", body)
	}
	if !strings.Contains(body, `"no_progress"`) || !strings.Contains(body, `"stalled"`) {
		t.Errorf("GET /v1/checks lost a flag it served beside idle_turn: %s", body)
	}

	// A re-tick of the same episode is idempotent: the same seq, one row.
	again, err := c.ScanIdleTurns(ctx)
	if err != nil {
		t.Fatalf("re-tick: %v", err)
	}
	if len(again) != 1 || again[0].Seq != found[0].Seq {
		t.Errorf("re-tick findings = %+v, want the same row at seq %d",
			again, found[0].Seq)
	}
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 1 {
		t.Errorf("idle_turn rows after the re-tick = %d, want one per episode", len(rows))
	}
}

// AC5: the bound is pinned by the injected clock — 9m59s of quiet raises nothing,
// 10m raises the finding.
func TestScanIdleTurnsBoundIsTenMinutes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		quiet time.Duration
		want  bool
	}{
		{"9m59s is inside the bound", DefaultIdleTurnBound - time.Second, false},
		{"10m is the bound", DefaultIdleTurnBound, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			turnEnd := cdt859Stamp(0)
			seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
			c := idleChief(t, eng, turnEnd.Add(tc.quiet))

			found, err := c.ScanIdleTurns(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(found) != 0 && tc.want == false {
				t.Errorf("findings = %+v, want none inside the bound", found)
			}
			if len(found) != 1 && tc.want {
				t.Errorf("findings = %+v, want the finding at the bound", found)
			}
			if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != len(found) {
				t.Errorf("rows = %d, findings = %d, want them equal", len(rows), len(found))
			}
			if DefaultIdleTurnBound != 600*time.Second {
				t.Errorf("DefaultIdleTurnBound = %v, want the named 600 s default",
					DefaultIdleTurnBound)
			}
		})
	}
}

// AC4: nothing that is not an idle running session raises the finding.
func TestScanIdleTurnsSkipsEveryExclusion(t *testing.T) {
	turnEnd := cdt859Stamp(0)
	late := turnEnd.Add(DefaultIdleTurnBound + time.Minute)

	t.Run("a live subagent is work in flight", func(t *testing.T) {
		eng := newEngine(t)
		f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		f.subagent("sub-live", subagentStatusRunning)
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a tool call as the last event", func(t *testing.T) {
		eng := newEngine(t)
		f := cdt859FixSession(t, "sess-tool")
		f.events(
			cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(turnEnd), ""),
			cdt859EventLine(sessionEventToolStarted, journal.FormatTS(turnEnd), ""),
		)
		seedHostedRun(t, eng, "CDT-859", "CDT-859", "grok", f.sid, "")
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a turn start as the last event", func(t *testing.T) {
		eng := newEngine(t)
		f := cdt859FixSession(t, "sess-turn")
		f.events(cdt859EventLine(sessionEventTurnStarted, journal.FormatTS(turnEnd), ""))
		seedHostedRun(t, eng, "CDT-859", "CDT-859", "grok", f.sid, "")
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a cancelled turn end is no completed turn", func(t *testing.T) {
		eng := newEngine(t)
		f := cdt859FixSession(t, "sess-cancel")
		f.events(cdt859EventLine(sessionEventTurnEnded, journal.FormatTS(turnEnd), "cancelled"))
		seedHostedRun(t, eng, "CDT-859", "CDT-859", "grok", f.sid, "")
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a host with no wired reader", func(t *testing.T) {
		eng := newEngine(t)
		f := cdt859FixSession(t, "sess-cc")
		f.turnEndedIdle(turnEnd)
		seedHostedRun(t, eng, "CDT-859", "CDT-859", "claude", f.sid, "")
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("no readable session tree", func(t *testing.T) {
		eng := newEngine(t)
		cdt859FixSession(t, "sess-unused")
		seedHostedRun(t, eng, "CDT-859", "CDT-859", "grok", "sess-absent", "")
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a halted run", func(t *testing.T) {
		eng := newEngine(t)
		f := cdt859FixSession(t, "sess-halted")
		f.turnEndedIdle(turnEnd)
		seedHaltedRun(t, eng, "CDT-859", "CDT-859", run.ReasonStalled, "the watchdog named it")
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a suspended run", func(t *testing.T) {
		eng := newEngine(t)
		f := cdt859FixSession(t, "sess-parked")
		f.turnEndedIdle(turnEnd)
		seedPark(t, eng, "CDT-859", "grok", f.sid, nil)
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a claimed run", func(t *testing.T) {
		eng := newEngine(t)
		cdt859FixSession(t, "sess-claimed")
		m := run.New(eng, "CDT-859")
		if _, err := m.Claim(context.Background(), "node-agent-1", "CDT-859",
			"orchestrate", "sonnet"); err != nil {
			t.Fatal(err)
		}
		if st := stateOfRun(t, eng, "CDT-859"); st.Name() != "claimed" {
			t.Fatalf("state = %s, want claimed", st.Name())
		}
		c := idleChief(t, eng, late)
		assertNoIdleFinding(t, eng, c)
	})

	t.Run("a run waiting for a slot", func(t *testing.T) {
		eng := newEngine(t)
		seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
		st := stateOfRun(t, eng, "CDT-859")
		m := run.New(eng, "CDT-859")
		if _, _, err := m.Intent(context.Background(), st.Owner, st.Token,
			"slot.wait:CDT-859#1", queue.EffectWait,
			map[string]any{"runner": "CDT-859", "model": "sonnet",
				"grant_key": "tier-default", "host": "grok"}); err != nil {
			t.Fatalf("seed the waiting slot: %v", err)
		}
		c := idleChief(t, eng, late)
		if slots, err := c.Queue.Slots(context.Background()); err != nil {
			t.Fatal(err)
		} else if len(slots) != 1 || slots[0].State != queue.SlotWaiting {
			t.Fatalf("slots = %+v, want the waiting row the guard reads", slots)
		}
		assertNoIdleFinding(t, eng, c)
	})
}

// assertNoIdleFinding proves the scan raised nothing: no finding, no row, and no
// idle_turn on the checks reading.
func assertNoIdleFinding(t *testing.T, eng *journal.Engine, c *Chief) {
	t.Helper()
	ctx := context.Background()
	found, err := c.ScanIdleTurns(ctx)
	if err != nil {
		t.Fatalf("ScanIdleTurns: %v", err)
	}
	if len(found) != 0 {
		t.Fatalf("findings = %+v, want none", found)
	}
	for _, id := range []string{"CDT-859"} {
		if rows := idleTurnRows(t, eng, id); len(rows) != 0 {
			t.Errorf("%s: idle_turn rows = %d, want none", id, len(rows))
		}
	}
	checks, err := c.Checks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range checks {
		if ck.IdleTurn {
			t.Errorf("check %s carries idle_turn, want none", ck.RunID)
		}
	}
}

// AC2: a newer session event ends the episode — the flag clears on the next tick,
// the record keeps its one row, and the run's next quiet turn is its own episode.
func TestScanIdleTurnsEpisodeEndsOnANewerEvent(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	ctx := context.Background()

	if found, err := c.ScanIdleTurns(ctx); err != nil || len(found) != 1 {
		t.Fatalf("first pass: findings = %+v err = %v", found, err)
	}
	// The session starts working again: a new turn begins after the finding.
	resume := journal.FormatTS(turnEnd.Add(11 * time.Minute))
	c.Now = func() time.Time { return turnEnd.Add(12 * time.Minute) }
	f.appendEvent(cdt859EventLine(sessionEventTurnStarted, resume, ""))

	found, err := c.ScanIdleTurns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Errorf("findings after the new turn = %+v, want none", found)
	}
	checks, err := c.Checks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range checks {
		if ck.IdleTurn {
			t.Errorf("check %s still carries idle_turn after the session resumed", ck.RunID)
		}
	}
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 1 {
		t.Errorf("idle_turn rows = %d, want the one row the episode wrote", len(rows))
	}

	// The next quiet turn is the next episode: a second row, keyed on its stamp.
	second := turnEnd.Add(20 * time.Minute)
	f.appendEvent(cdt859EventLine(sessionEventTurnEnded,
		journal.FormatTS(second), sessionOutcomeCompleted))
	c.Now = func() time.Time { return second.Add(DefaultIdleTurnBound) }
	found, err = c.ScanIdleTurns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].TurnEndTS != journal.FormatTS(second) {
		t.Fatalf("findings = %+v, want the new episode keyed on %s",
			found, journal.FormatTS(second))
	}
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 2 {
		t.Errorf("idle_turn rows = %d, want one per episode", len(rows))
	}
}

// AC2: the scan runs on the watch cadence, beside the takeover, provenance, and
// halt passes — one tick of Watch reads the session and journals the finding.
func TestWatchRunsTheIdleTurnPassOnItsTick(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Watch(ctx, 20*time.Millisecond)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(idleTurnRows(t, eng, "CDT-859")) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not stop with its context")
	}
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 1 {
		t.Errorf("idle_turn rows after the watch tick = %d, want one", len(rows))
	}
}

// The scan reads the session through the one seam, so a host the Chief was built
// with an explicit reader for is read through it (AC1's interface, AC4's
// no-reader host).
func TestScanIdleTurnsReadsThroughTheLivenessSeam(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	c.Liveness = stubLiveness{live: noLiveness("claude-code", "sess-x",
		"claude-code carries no session-liveness reader here")}

	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Errorf("findings = %+v, want none from a no-reading seam", found)
	}
	calls := 0
	c.Liveness = stubLiveness{live: Liveness{
		Host: "grok", SessionID: "sess-x", Readable: true,
		LastEventKind:    sessionEventTurnEnded,
		LastEventOutcome: sessionOutcomeCompleted,
		LastEventTS:      journal.FormatTS(turnEnd), TurnEnded: true,
	}, calls: &calls}
	found, err = c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 {
		t.Fatalf("findings = %+v, want the finding the seam proved", found)
	}
	if calls == 0 {
		t.Error("the seam was never read")
	}
}

// stubLiveness is the liveness seam with one canned answer.
type stubLiveness struct {
	live  Liveness
	calls *int
}

func (s stubLiveness) Liveness(context.Context, *journal.State) (Liveness, error) {
	if s.calls != nil {
		*s.calls++
	}
	return s.live, nil
}

// The finding row never lands on a run the journal has closed: the record's own
// legality gate is the guard, so a run that completed between the passes keeps a
// clean record.
func TestScanIdleTurnsWritesNoRowOnATerminalRun(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	st := stateOfRun(t, eng, "CDT-859")
	m := run.New(eng, "CDT-859")
	if err := m.Complete(context.Background(), st.Owner, st.Token,
		map[string]any{"exit_code": 0, "signal": "banner"}, nil); err != nil {
		t.Fatal(err)
	}
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))

	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Errorf("findings = %+v, want none: the scan reads running runs", found)
	}
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 0 {
		t.Errorf("idle_turn rows = %d, want none past terminal", len(rows))
	}
}

// AC3's operator line: a finished close the run's record refuses is named once on
// the chief's operator writer. The finding is silent by design; a close that keeps
// failing is not, and the watch's five-second cadence must not turn it into a
// stream.
func TestIdleTurnCloseRefusalIsNamedOnceOnTheOperatorWriter(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	// The banner is the finish signal the refused close was asked for.
	f.chatOutput(assistantText("Orchestration complete for CDT-859"))
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	c.FinishRun = func(context.Context, string, agent.FinishedSignal) error {
		return fmt.Errorf("the run's record refused the close")
	}
	var out bytes.Buffer
	c.Report = &out

	ctx := context.Background()
	var found []IdleTurn
	for i := 0; i < 3; i++ {
		var err error
		found, err = c.ScanIdleTurns(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c.reportIdleCloses(found)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("operator lines = %q, want one named refusal", out.String())
	}
	for _, want := range []string{"idle_turn", "CDT-859", "refused"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the operator line %q names no %s", out.String(), want)
		}
	}
	// The dedupe key carries the episode: the same run, a newer turn-end stamp,
	// and the same refusal is a new episode and a new line.
	c.reportIdleCloses([]IdleTurn{{RunID: found[0].RunID, TurnEndTS: "later",
		FinishError: found[0].FinishError}})
	lines = strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || lines[1] == "" {
		t.Fatalf("operator lines = %q, want one line per episode", out.String())
	}
}

// The operator writer's default and its silence arm (SPEC-044 ### CDT-859 AC3):
// a chief built for the service names the process's own stderr, and the writer
// named nil — or a chief assembled by hand, whose zero value is nil — writes
// nothing.
func TestTheOperatorWriterDefaultsToStderrAndNilStaysSilent(t *testing.T) {
	eng := newEngine(t)
	if got := NewWithAdapter(eng, hostadapter.New(&agent.Agent{})).Report; got != io.Writer(os.Stderr) {
		t.Errorf("the built chief's Report = %v, want the process's stderr", got)
	}
	if got := NewWithAdapter(eng, hostadapter.New(&agent.Agent{}),
		WithReport(nil)).Report; got != nil {
		t.Errorf("WithReport(nil) Report = %v, want nil: the named silence arm", got)
	}
	var out bytes.Buffer
	c := NewWithAdapter(eng, hostadapter.New(&agent.Agent{}), WithReport(&out))
	c.reportIdleCloses([]IdleTurn{{RunID: "CDT-859", TurnEndTS: "now",
		FinishError: "refused"}})
	if !strings.Contains(out.String(), "the finished close was refused") {
		t.Errorf("the named writer got %q, want the refusal line", out.String())
	}
}

// A Chief with no operator writer writes nothing: the finding stays silent and the
// scan never fails on the missing writer.
func TestIdleTurnCloseRefusalWritesNothingWithoutAnOperatorWriter(t *testing.T) {
	eng := newEngine(t)
	turnEnd := cdt859Stamp(0)
	f := seedIdleRun(t, eng, "CDT-859", "CDT-859", turnEnd)
	f.chatOutput(assistantText("Orchestration complete for CDT-859"))
	c := idleChief(t, eng, turnEnd.Add(DefaultIdleTurnBound))
	c.Report = nil
	c.FinishRun = func(context.Context, string, agent.FinishedSignal) error {
		return fmt.Errorf("the run's record refused the close")
	}
	found, err := c.ScanIdleTurns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c.reportIdleCloses(found)
	if rows := idleTurnRows(t, eng, "CDT-859"); len(rows) != 1 {
		t.Errorf("idle_turn rows = %d, want one", len(rows))
	}
}

// AC4's slot guard fails open: a slot ledger this read cannot read is the empty
// skip list and no error, so the pass runs to the end and swaps its serve
// snapshot. An error here aborted the pass and left the last pass's idle_turn
// flags standing.
func TestSlotWaitingRunsFailsOpenToTheEmptySet(t *testing.T) {
	eng := newEngine(t)
	c := idleChief(t, eng, cdt859Stamp(10))
	if got := c.slotWaitingRuns(context.Background()); len(got) != 0 {
		t.Fatalf("empty ledger = %+v, want the empty set", got)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	if got := c.slotWaitingRuns(context.Background()); got == nil {
		t.Fatal("an unreadable ledger answered nil: the caller indexes it")
	}
}
