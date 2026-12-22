package chief

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The CDT-892 firing-instant proofs (SPEC-062 ### CDT-892 AC3).
//
// AC3 names four readings — the watchdog's Stalled verdict, the quiet/no-progress
// reading, the CDT-888 failed-correction clearing, and the CDT-859 `idle_turn`
// finding — and requires each to fire at the same injected-clock instant as the
// pre-fix journal-driven reading. Each proof below runs two runs side by side on
// one journal and one pinned clock:
//
//   - the pre-fix shape: the liveness rows land at the true stamps, one per tick;
//   - the coalesced shape: the newest row lags by one cadence and the resident
//     supervisor publishes the in-memory pair, which every reading judges.
//
// The pair must fire at one instant. Each proof also names the drift the overlay
// prevents: the same coalesced rows with no publication fire early.

// cdt892Pair is one pre-fix run and one coalesced run beside it: one journal, one
// clock, one Chief, so a reading is compared at the same instant on both shapes.
type cdt892Pair struct {
	t     *testing.T
	eng   *journal.Engine
	c     *Chief
	ctx   context.Context
	at    time.Time
	base  time.Time
	owner string
	// clk is the one clock the machines, the Chief, and the sweep share.
	clk func() time.Time
	// pre and post are the journal-driven run and the coalesced run. The machine
	// of each is the writer; `live` is the post run's published pair, refreshed by
	// tick so a reader inside LiveStampWindow trusts it.
	pre, post *cdt892RunSide
}

// cdt892RunSide is one side of the pair: its run, its machine, and its token.
type cdt892RunSide struct {
	runID string
	m     *run.Machine
	token int64
	// liveHB and liveProgress are the in-memory stamps the resident supervisor
	// holds; empty answers a side with no publication — the journal is the reading.
	liveHB, liveProgress string
	published            bool
}

// cdt892Lag is the coalescing lag every firing-instant proof seeds: the newest
// journaled row of the coalesced side trails its in-memory stamp by this much,
// which is the shape the 60 s cadence produces.
const cdt892Lag = 45 * time.Second

// cdt892InstantBase is the pinned day the firing-instant fixtures stamp on.
var cdt892InstantBase = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// cdt892NewPair seeds the two runs. stallLimitS and progressLimitS are the bounds
// the start rows journal; livenessAt is the true last-beat and last-output instant.
func cdt892NewPair(t *testing.T, stallLimitS, progressLimitS int,
	livenessAt time.Time) *cdt892Pair {
	t.Helper()
	eng := newEngine(t)
	t.Setenv("DEVTEAM_STALL_LIMIT", itoa(stallLimitS))
	t.Setenv("DEVTEAM_NO_PROGRESS_LIMIT", itoa(progressLimitS))
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt892"},
		&fakeModels{model: "sonnet", source: "map"}, &fakePhone{})
	p := &cdt892Pair{t: t, eng: eng, c: c, ctx: context.Background(),
		base: cdt892InstantBase, at: cdt892InstantBase, owner: "chief-cdt892-instants"}
	p.clk = func() time.Time { return p.at }
	c.Now = p.clk
	for _, side := range []struct {
		runID     string
		coalesced bool
	}{
		{"CDT-892-prefix", false},
		{"CDT-892-coalesced", true},
	} {
		m := run.New(eng, side.runID)
		m.Now = p.clk
		// Each side claims at the fixture's own base: the lease's CHECK refuses a
		// liveness row older than the claim, and both sides must start from the
		// same instant for the sweep to compare one clock.
		p.at = p.base
		token, err := m.Claim(p.ctx, p.owner, side.runID, "orchestrate", "sonnet")
		if err != nil {
			t.Fatalf("claim %s: %v", side.runID, err)
		}
		if err := m.Start(p.ctx, p.owner, token, "sonnet"); err != nil {
			t.Fatalf("start %s: %v", side.runID, err)
		}
		s := &cdt892RunSide{runID: side.runID, m: m, token: token}
		if side.coalesced {
			// The coalesced shape: the newest liveness row landed one cadence
			// early, the lease beat kept its per-tick instant, and the in-memory
			// pair holds the truth.
			p.at = livenessAt.Add(-cdt892Lag)
			if err := m.Heartbeat(p.ctx, p.owner, token); err != nil {
				t.Fatalf("seed the coalesced heartbeat row: %v", err)
			}
			if err := m.Progress(p.ctx, p.owner, token, journal.FormatTS(p.at)); err != nil {
				t.Fatalf("seed the coalesced progress row: %v", err)
			}
			p.at = livenessAt
			if err := m.Beat(p.ctx, p.owner, token); err != nil {
				t.Fatalf("seed the coalesced lease beat: %v", err)
			}
			s.liveHB, s.liveProgress = journal.FormatTS(livenessAt), journal.FormatTS(livenessAt)
			m.LiveStamps = s.stamps
		} else {
			// The pre-fix shape: a row at the reading, every tick.
			p.at = livenessAt
			if err := m.Heartbeat(p.ctx, p.owner, token); err != nil {
				t.Fatalf("seed the pre-fix heartbeat row: %v", err)
			}
			if err := m.Progress(p.ctx, p.owner, token, journal.FormatTS(p.at)); err != nil {
				t.Fatalf("seed the pre-fix progress row: %v", err)
			}
		}
		if side.coalesced {
			p.post = s
			p.publish(s)
		} else {
			p.pre = s
		}
	}
	t.Cleanup(func() { agent.ClearLiveStamps(p.post.runID) })
	return p
}

// stamps is the coalesced side's liveness seam — the pair the machine's readings
// judge (run.Machine.LiveStamps, agent/livestamps.go).
func (s *cdt892RunSide) stamps() (heartbeatTS, progressTS string) {
	return s.liveHB, s.liveProgress
}

// publish refreshes the coalesced side's publication at the current clock, the way
// a resident supervisor's every-tick publish does.
func (p *cdt892Pair) publish(s *cdt892RunSide) {
	if s.liveHB == "" && s.liveProgress == "" {
		return
	}
	agent.PublishLiveStamps(s.runID, agent.LiveStamps{
		ProgressTS:  s.liveProgress,
		HeartbeatTS: s.liveHB,
		PublishedTS: journal.FormatTS(p.at),
	})
	s.published = true
}

// move sets the shared clock — the machine's stamps, the Chief's serve time, and
// every reading below judge this one instant.
func (p *cdt892Pair) move(d time.Duration) {
	p.at = p.base.Add(d)
	p.publish(p.post)
}

// stopSupervisor ends the coalesced side's supervision: the publication is cleared
// and the machine's liveness seam goes nil, so every reading falls back to the
// journaled rows. It is the shape a supervisor's crash leaves behind within one
// LiveStampWindow (agent/livestamps.go), and the drift arm of every proof here.
func (p *cdt892Pair) stopSupervisor() {
	agent.ClearLiveStamps(p.post.runID)
	p.post.liveHB, p.post.liveProgress = "", ""
	p.post.m.LiveStamps = nil
	p.post.published = false
}

// settle moves the shared clock with the supervisor stopped, so the coalesced side
// reads its own rows.
func (p *cdt892Pair) settle(d time.Duration) { p.at = p.base.Add(d) }

// stallVerdicts answers each side's watchdog reading at the shared clock, write
// free: the machine's own state read plus the one stall reading it judges
// (run.Machine.Watchdog's first arm).
func (p *cdt892Pair) stallVerdicts() (pre, post bool) {
	p.t.Helper()
	for _, s := range []*cdt892RunSide{p.pre, p.post} {
		st, err := s.m.State(p.ctx)
		if err != nil {
			p.t.Fatal(err)
		}
		_, _, stalled := st.StallReading(p.at)
		if s == p.pre {
			pre = stalled
		} else {
			post = stalled
		}
	}
	return pre, post
}

// quietFlags answers the two quiet readings of both sides at the shared clock: the
// board row's quiet reading and the checks reading's Stalled and NoProgress flags.
type quietFlags struct {
	quiet      bool
	stalled    bool
	noProgress bool
}

func (p *cdt892Pair) flags() (pre, post quietFlags) {
	p.t.Helper()
	rows, err := p.c.Runs(p.ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	checks, err := p.c.Checks(p.ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	byRun := map[string]Check{}
	for _, ck := range checks {
		byRun[ck.RunID] = ck
	}
	for _, rs := range rows {
		f := quietFlags{quiet: rs.quietNow}
		if ck, ok := byRun[rs.RunID]; ok {
			f.stalled, f.noProgress = ck.Stalled, ck.NoProgress
		}
		switch rs.RunID {
		case p.pre.runID:
			pre = f
		case p.post.runID:
			post = f
		}
	}
	return pre, post
}

// AC3: the Stalled reading fires at the same injected-clock instant, judged by the
// run machine's own watchdog (`Machine.Watchdog` and the halt gate `stallGate`).
func TestCDT892StalledReadingKeepsItsInstantThroughTheWatchdog(t *testing.T) {
	const limitS = 60
	// The stall reading passes at limit + the stamp's arrival window
	// (journal.LivenessPastLimit), so the verdict's own tick is limit+2s.
	const fireS = limitS + 2
	liveness := cdt892InstantBase.Add(2 * time.Minute)
	p := cdt892NewPair(t, limitS, 600, liveness)

	// Sweep the reading, write free, second by second across the bound. The two
	// shapes must answer the same verdict at the same instant on every tick, and
	// the flip must land on the bound's own tick.
	first := ""
	for step := int64(1); step <= int64(fireS)+5; step++ {
		p.move(2*time.Minute + time.Duration(step)*time.Second)
		pre, post := p.stallVerdicts()
		if pre != post {
			t.Fatalf("the stall reading diverged %ds after the liveness stamp (limit %ds): "+
				"pre-fix %v, coalesced %v — SPEC-062 AC3: one instant for both shapes",
				step, limitS, pre, post)
		}
		if pre && first == "" {
			first = fmt.Sprintf("%ds", step)
			if step != fireS {
				t.Fatalf("the stall reading fired at +%ds past the liveness stamp, want the "+
					"bound's own tick +%ds", step, fireS)
			}
		}
	}
	if first == "" {
		t.Fatal("neither shape read stalled inside the sweep: the fixture seeds no stall")
	}

	// Through the halt itself, on a fresh pair: the tick before the bound halts
	// neither run, and the bound's tick halts both — the same instant, and the halt
	// gate (`stallGate`) re-checks the same reading inside its transaction.
	q := cdt892NewPair(t, limitS, 600, liveness)
	q.move(2*time.Minute + (fireS-1)*time.Second)
	for label, s := range map[string]*cdt892RunSide{"pre-fix": q.pre, "coalesced": q.post} {
		halted, err := s.m.Watchdog(q.ctx, q.owner, s.token)
		if err != nil {
			t.Fatalf("%s watchdog one tick before the bound: %v", label, err)
		}
		if halted {
			t.Fatalf("%s halted one tick before the bound: the reading fires early", label)
		}
	}
	q.move(2*time.Minute + fireS*time.Second)
	for label, s := range map[string]*cdt892RunSide{"pre-fix": q.pre, "coalesced": q.post} {
		halted, err := s.m.Watchdog(q.ctx, q.owner, s.token)
		if err != nil {
			t.Fatalf("%s watchdog at the bound: %v", label, err)
		}
		if !halted {
			t.Fatalf("%s did not halt at the bound: the %s shape never reads stalled",
				label, label)
		}
		st, err := s.m.State(q.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Halt == nil || st.Halt.Reason != run.ReasonStalled {
			t.Errorf("%s halted without the named stalled reason: %+v", label, st.Halt)
		}
	}

	// The drift the overlay prevents, on a third pair: with the supervisor gone the
	// coalesced side's lagged row reads stalled one cadence early, at the instant
	// the published pair reads alive.
	d := cdt892NewPair(t, limitS, 600, liveness)
	d.move(2*time.Minute + 20*time.Second)
	if _, livePost := d.stallVerdicts(); livePost {
		t.Error("the published pair reads stalled 40s before its bound: the overlay is " +
			"not the reading")
	}
	d.stopSupervisor()
	d.settle(2*time.Minute + 20*time.Second)
	earlyPre, earlyPost := d.stallVerdicts()
	if earlyPre {
		t.Error("the pre-fix row reads stalled 40s before its bound: the fixture is not " +
			"a running run")
	}
	if !earlyPost {
		t.Fatal("the lagged row does not read stalled at the instant the published pair " +
			"reads alive: the rows are not lagged, so the parity above proves nothing")
	}
}

// AC3: the quiet reading and the checks reading's Stalled and NoProgress flags
// fire at the same injected-clock instants on both shapes, served through the
// Chief's read model (the board row's live overlay).
func TestCDT892QuietAndNoProgressFlagsKeepTheirInstant(t *testing.T) {
	const (
		stallS   = 120
		quietS   = 30
		liveness = 3 * time.Minute
	)
	p := cdt892NewPair(t, stallS, quietS, cdt892InstantBase.Add(liveness))

	// Sweep past the no-progress bound and up to the stall bound. The quiet and
	// NoProgress readings must flip at the same instant on both shapes, and the
	// stall must stay silent on both.
	flips := map[string]time.Time{}
	for step := int64(1); step <= int64(quietS)+20; step++ {
		p.move(liveness + time.Duration(step)*time.Second)
		pre, post := p.flags()
		if pre != post {
			t.Errorf("the readings diverged %ds after the liveness stamp: pre-fix %+v, "+
				"coalesced %+v — SPEC-062 AC3: one instant for both shapes", step, pre, post)
		}
		if pre.stalled || post.stalled {
			t.Fatalf("the stall fired %ds past the liveness stamp with a %ds limit", step, stallS)
		}
		if pre.quiet && flips["quiet"].IsZero() {
			flips["quiet"] = p.at
		}
		if pre.noProgress && flips["noProgress"].IsZero() {
			flips["noProgress"] = p.at
		}
	}
	if flips["quiet"].IsZero() || flips["noProgress"].IsZero() {
		t.Fatalf("the sweep named no flip: %+v — the fixture seeds no quiet run", flips)
	}
	// The bound is the run's own: the journal stamps to the second, so the flag
	// lands on the tick past it.
	want := cdt892InstantBase.Add(liveness + (quietS+1)*time.Second)
	for name, at := range flips {
		if !at.Equal(want) {
			t.Errorf("%s fired at %s, want the tick past the %ds bound (%s)",
				name, at, quietS, want)
		}
	}

	// The drift: with the supervisor stopped the coalesced rows read quiet at the
	// lagged row, quietS+1 seconds before the reading's own instant.
	p.stopSupervisor()
	p.settle(liveness + time.Second)
	pre, post := p.flags()
	if pre.quiet || pre.noProgress {
		t.Errorf("the pre-fix row reads quiet at the drift instant: %+v — the fixture is "+
			"no running run", pre)
	}
	if !post.quiet || !post.noProgress {
		t.Error("the lagged rows do not read quiet at the reading's own instant: the overlay " +
			"is what keeps the instants and the proof is vacuous")
	}
}

// AC3: a failed correction clears on the board row and on GET /v1/runs/{id}/corrections
// at the same instant on both shapes (CDT-888 AC2's reading, carried by the
// supervisor's in-memory progress stamp).
func TestCDT892FailedCorrectionClearsAtOneInstantOnBothShapes(t *testing.T) {
	const liveness = 2 * time.Minute
	p := cdt892NewPair(t, 270, 600, cdt892InstantBase.Add(liveness))

	// One failed correction per side, closed at the shared clock: the failure stamp
	// is the instant the progress readings are compared against.
	p.move(liveness + 10*time.Second)
	for _, s := range []*cdt892RunSide{p.pre, p.post} {
		seq, _, err := s.m.Intent(p.ctx, p.owner, s.token, "agent:steer:"+s.runID+"#1",
			agent.EffectSteer, map[string]any{"message": "the ruling the host never took"})
		if err != nil {
			t.Fatalf("intent on %s: %v", s.runID, err)
		}
		if _, err := s.m.Outcome(p.ctx, p.owner, s.token, seq, agent.EffectSteer,
			map[string]any{"delivered": false, "error": cdt888Failure}); err != nil {
			t.Fatalf("outcome on %s: %v", s.runID, err)
		}
	}
	// The failure is paged on both shapes at the failure's own instant.
	for label, s := range map[string]*cdt892RunSide{"pre-fix": p.pre, "coalesced": p.post} {
		if open := p.correctionsOpen(s); !open {
			t.Fatalf("the %s side's failed correction is not open at its own failure stamp", label)
		}
	}

	// The run works on: the pre-fix shape journals a row at the reading, the
	// coalesced shape moves only its in-memory stamp (its newest row lags). Both
	// clear the reading at the same instant.
	p.move(liveness + 40*time.Second)
	if err := p.pre.m.Progress(p.ctx, p.owner, p.pre.token, journal.FormatTS(p.at)); err != nil {
		t.Fatal(err)
	}
	p.post.liveProgress = journal.FormatTS(p.at)
	p.publish(p.post)

	for _, label := range []string{"board", "route"} {
		preOpen := p.correctionsOpen(p.pre)
		postOpen := p.correctionsOpen(p.post)
		if preOpen || postOpen {
			t.Errorf("the %s reading still pages the correction after progress at %s: "+
				"pre-fix open %v, coalesced open %v — AC3: the clearing fires at the same instant",
				label, p.at, preOpen, postOpen)
		}
	}

	// The drift: with no publication the coalesced side's newest row is the lagged
	// one, so its reading keeps paging at the instant the row-driven reading cleared.
	agent.ClearLiveStamps(p.post.runID)
	if !p.correctionsOpen(p.post) {
		t.Error("the lagged progress row clears the reading as fast as the live stamp: "+
			"the row is not lagged and the proof is vacuous", p.post.runID)
	}
}

// correctionsOpen answers the served `open` flag of one side's failed correction
// on both surfaces — the board row's array and GET /v1/runs/{id}/corrections — and
// asserts the two agree: the one fold the plan's AC3 proof names.
func (p *cdt892Pair) correctionsOpen(s *cdt892RunSide) bool {
	p.t.Helper()
	rows, err := p.c.Runs(p.ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	var board *CorrectionReport
	for _, rs := range rows {
		if rs.RunID != s.runID {
			continue
		}
		for i := range rs.Corrections {
			if rs.Corrections[i].State == CorrectionFailed {
				board = &rs.Corrections[i]
			}
		}
	}
	if board == nil {
		p.t.Fatalf("%s carries no failed correction on the board row", s.runID)
	}
	route, err := p.c.Corrections(p.ctx, s.runID)
	if err != nil {
		p.t.Fatal(err)
	}
	var served *CorrectionReport
	for i := range route {
		if route[i].State == CorrectionFailed {
			served = &route[i]
		}
	}
	if served == nil {
		p.t.Fatalf("%s carries no failed correction on the route", s.runID)
	}
	if board.Open != served.Open {
		p.t.Errorf("%s: the board row says open=%v and GET /v1/runs/%s/corrections says "+
			"open=%v — CDT-888 AC2 and SPEC-062 AC3: one reading, one instant",
			s.runID, board.Open, s.runID, served.Open)
	}
	return board.Open
}

// AC3: the CDT-859 `idle_turn` finding lands at the same injected-clock instant on
// both shapes, and the run it lands on is still the running run the scan reads.
func TestCDT892IdleTurnFiresAtOneInstantOnBothShapes(t *testing.T) {
	const (
		stallS = 60
		boundS = 30
	)
	liveness := cdt892InstantBase.Add(4 * time.Minute)
	p := cdt892NewPair(t, stallS, 600, liveness)
	p.c.idleBound = boundS * time.Second
	// The session's newest event is a completed turn that ended at the liveness
	// stamp: the finding counts the bound from it.
	p.c.Liveness = stubLiveness{live: Liveness{
		Host: "grok", SessionID: "sess-cdt892", Readable: true,
		LastEventTS: journal.FormatTS(liveness), LastEventKind: sessionEventTurnEnded,
		LastEventOutcome: sessionOutcomeCompleted, TurnEnded: true,
	}}

	// Sweep the bound. The finding must appear for both runs at the same tick, and
	// the two runs' quiet readings must agree at every tick.
	firstPre, firstPost := "", ""
	for step := int64(1); step <= boundS+10; step++ {
		p.move(4*time.Minute + time.Duration(step)*time.Second)
		found, err := p.c.ScanIdleTurns(p.ctx)
		if err != nil {
			t.Fatalf("idle scan at +%ds: %v", step, err)
		}
		seen := map[string]bool{}
		for _, f := range found {
			seen[f.RunID] = true
		}
		pre, post := p.flags()
		if pre != post {
			t.Errorf("at +%ds past the turn end the readings diverged: pre-fix %+v, "+
				"coalesced %+v — SPEC-062 AC3", step, pre, post)
		}
		if seen[p.pre.runID] && firstPre == "" {
			firstPre = p.at.String()
		}
		if seen[p.post.runID] && firstPost == "" {
			firstPost = p.at.String()
		}
		if seen[p.pre.runID] != seen[p.post.runID] {
			t.Fatalf("the idle finding landed on one shape only at +%ds past the turn end "+
				"(pre-fix %v, coalesced %v) — AC3: one instant for both", step,
				seen[p.pre.runID], seen[p.post.runID])
		}
	}
	if firstPre == "" || firstPost == "" {
		t.Fatalf("the sweep named no idle finding: pre-fix %q, coalesced %q", firstPre, firstPost)
	}
	if firstPre != firstPost {
		t.Errorf("the idle finding landed at %s on the rows and %s on the published pair",
			firstPre, firstPost)
	}
	// The finding is the whole action, and it names the run the journal still calls
	// running on both shapes.
	for _, s := range []*cdt892RunSide{p.pre, p.post} {
		st, err := s.m.State(p.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Status != journal.StatusRunning {
			t.Errorf("%s reads %s after the idle pass, want running: the finding halts nothing",
				s.runID, st.Name())
		}
	}
}

// itoa pins an env bound: the run machine resolves the stall limit and the
// no-progress bound from the environment at Start.
func itoa(n int) string { return strconv.Itoa(n) }

// AC3: the Chief serves the in-memory pair — `liveOverlay` is the read model's one
// overlay — and a run with no fresh publication answers its own journaled rows.
func TestCDT892ChiefLiveOverlayServesTheMemoryPair(t *testing.T) {
	const (
		stallS = 600
		quietS = 600
	)
	liveness := cdt892InstantBase.Add(2 * time.Minute)
	p := cdt892NewPair(t, stallS, quietS, liveness)
	lagStamp := journal.FormatTS(liveness.Add(-cdt892Lag))
	liveStamp := journal.FormatTS(liveness)

	// The resident supervisor publishes every tick: the served stamps are the
	// in-memory pair on every surface that carries them.
	row := p.servedBoard(p.post)
	if row.LastHeartbeatTS != liveStamp {
		t.Errorf("the board row serves last_heartbeat_ts %s with a resident supervisor, want "+
			"the published pair's %s (the journaled row lags at %s)",
			row.LastHeartbeatTS, liveStamp, lagStamp)
	}
	if ck := p.servedCheck(p.post); ck.LastProgressTS != liveStamp {
		t.Errorf("/v1/checks serves last_progress_ts %s with a resident supervisor, want %s",
			ck.LastProgressTS, liveStamp)
	}
	// The journal-driven side serves its rows, so the pair's answer is the
	// overlay's doing and not the row's.
	if pre := p.servedBoard(p.pre); pre.LastHeartbeatTS != liveStamp {
		t.Errorf("the pre-fix board row serves last_heartbeat_ts %s, want its row at %s",
			pre.LastHeartbeatTS, liveStamp)
	}

	// The crash bound: a publication the window has passed is no reading, and the
	// journaled rows are the answer again — the lagged row, which is the drift the
	// resident supervisor prevents.
	agent.ClearLiveStamps(p.post.runID)
	agent.PublishLiveStamps(p.post.runID, agent.LiveStamps{
		ProgressTS:  liveStamp,
		HeartbeatTS: liveStamp,
		PublishedTS: journal.FormatTS(p.at.Add(-agent.LiveStampWindow - time.Second)),
	})
	stale := p.servedBoard(p.post)
	if stale.LastHeartbeatTS != lagStamp {
		t.Errorf("the board row serves last_heartbeat_ts %s with a publication past the "+
			"window, want the journaled row at %s (agent.LiveStampWindow is the crash bound)",
			stale.LastHeartbeatTS, lagStamp)
	}
	if ck := p.servedCheck(p.post); ck.LastProgressTS != lagStamp {
		t.Errorf("/v1/checks serves last_progress_ts %s with a publication past the window, "+
			"want the journaled row at %s", ck.LastProgressTS, lagStamp)
	}

	// A live stamp older than the journaled row is history: `WithLiveness` moves a
	// stamp forward only, so the replay's own stamp stands.
	agent.PublishLiveStamps(p.post.runID, agent.LiveStamps{
		ProgressTS:  journal.FormatTS(liveness.Add(-90 * time.Second)),
		HeartbeatTS: journal.FormatTS(liveness.Add(-90 * time.Second)),
		PublishedTS: journal.FormatTS(p.at),
	})
	older := p.servedBoard(p.post)
	if older.LastHeartbeatTS != lagStamp {
		t.Errorf("the board row serves last_heartbeat_ts %s for a live stamp older than the "+
			"row, want the row at %s", older.LastHeartbeatTS, lagStamp)
	}
}

// servedBoard answers one side's board row from the Chief's read model.
func (p *cdt892Pair) servedBoard(s *cdt892RunSide) RunStatus {
	p.t.Helper()
	rows, err := p.c.Runs(p.ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, rs := range rows {
		if rs.RunID == s.runID {
			return rs
		}
	}
	p.t.Fatalf("%s is on no board row", s.runID)
	return RunStatus{}
}

// servedCheck answers one side's /v1/checks row.
func (p *cdt892Pair) servedCheck(s *cdt892RunSide) Check {
	p.t.Helper()
	checks, err := p.c.Checks(p.ctx)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, ck := range checks {
		if ck.RunID == s.runID {
			return ck
		}
	}
	p.t.Fatalf("%s is on no checks row", s.runID)
	return Check{}
}
