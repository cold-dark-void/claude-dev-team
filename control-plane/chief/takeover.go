package chief

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/reconcile"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// stalledState is the replayed name of the only halt state the takeover
// selects (SPEC-044 M1).
var stalledState = string(journal.StatusHalted) + ":" + run.ReasonStalled

// takeoverCandidate is one run the takeover scan selects (SPEC-044 M1). It
// carries what the takeover path needs to re-supervise the run through the
// host adapter: the run id, the replayed state it was found in, the
// journaled work (the run_claimed payload), the caps the run's own
// run_started row journaled (SPEC-046 M7), and the lease owner the records
// name — the node the Runner lives on (M12).
type takeoverCandidate struct {
	RunID    string
	State    string
	Owner    string
	Ticket   string
	Workflow string
	Model    string
	// WallclockCapS and IterationCapS are the run's journaled budget caps:
	// 0 for a run that carries none. The re-spawn re-injects them, because the
	// takeover reconstructs the run from the journal alone (SPEC-046 AC8).
	WallclockCapS int64
	IterationCapS int64
	// SupersededBy names the family winner when this selected attempt must
	// only produce a recovery skip row.
	SupersededBy string
	superseded   bool
	replay       *journal.State
}

// takeoverSet folds every run's replayed state and returns the closed
// selection set (SPEC-044 M1, AC1): `running` or `claimed` (spawn-pending: a
// claim row, no run_started) whose lease has expired, or `halted:stalled`.
// CDT-972 adds a takeable-lease parked halt only when a live shim proves its
// adopted runner can be reattached; every other state stays unselected.
//
// The read folds each run's replayed state once through the shared attempt
// read model, then reads only the lease row: no queue or slot read (P4). The
// selection itself is a pure read — it writes no row.
//
// The fold is a snapshot, not a lock. A run that is live by the time the scan
// executor reaches it is refused by the lease itself
// (run.Machine.Claim → journal.ErrLeaseHeld), which is M4's mechanism; the
// scan never claims a run is takeable.
func (c *Chief) takeoverSet(ctx context.Context) ([]takeoverCandidate, error) {
	allIDs, err := c.runIDs(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(allIDs))
	for _, id := range allIDs {
		if id != reconcile.JournalRun {
			ids = append(ids, id)
		}
	}
	states := make(map[string]*journal.State, len(ids))
	for _, id := range ids {
		st, readErr := c.runState(ctx, id)
		if readErr != nil {
			// Only a replay failure suppresses a candidate. Other read errors
			// fail the scan rather than hiding them as an empty selection.
			if errors.Is(readErr, journal.ErrReplayInconsistent) {
				continue
			}
			return nil, readErr
		}
		if st != nil {
			states[id] = st
		}
	}
	now := c.now()
	var out []takeoverCandidate
	for _, id := range ids {
		st := states[id]
		if st == nil {
			// Replay failures were omitted above; no state means no candidate.
			continue
		}
		lease, hasLease, err := c.leaseFor(ctx, id)
		if err != nil {
			// M6: an unreadable lease row stops this run's takeover only.
			// A lease that cannot be read proves no expiry, so the run is
			// left alone and the next tick reads it again.
			continue
		}
		cand, ok := takeoverSelect(st, lease, hasLease, now)
		if !ok && st.Status == journal.StatusHalted && st.IsParked() &&
			(!hasLease || lease.Takeable(now)) {
			host, hostErr := c.hostFromJournal(ctx, id)
			if hostErr == nil && host != "" {
				if _, adoptable := c.shimAdoptable(id, host); adoptable {
					cand = takeoverCandidate{RunID: id, State: st.Name(), Owner: st.Owner,
						Ticket: st.Ticket, Workflow: st.Workflow, Model: st.Model,
						WallclockCapS: st.WallclockCapS, IterationCapS: st.IterationCapS}
					ok = true
				}
			}
		}
		if !ok {
			continue
		}
		cand.replay = st
		if newer, superseded := supersededByAt(states, st, now,
			c.attemptShipReadings(ctx, states, st)); superseded {
			cand.SupersededBy = newer
			cand.superseded = true
		}
		out = append(out, cand)
	}
	return out, nil
}

// leaseFor reads a run's lease row. hasLease is false when the run holds no
// lease row at all.
func (c *Chief) leaseFor(ctx context.Context, runID string) (run.Lease, bool, error) {
	l, err := run.New(c.eng, runID).ReadLease(ctx)
	if errors.Is(err, journal.ErrNoLease) {
		return run.Lease{}, false, nil
	}
	if err != nil {
		return run.Lease{}, false, err
	}
	return l, true, nil
}

// takeoverSelect is AC1's closed set as one decision over the replayed state,
// the lease row, and the scan clock.
//
// A `running`/`claimed` run is selected only when its own lease is takeable
// (run.Lease.Takeable): the stall limit has passed, or the owner process is
// gone. A run with no lease row is treated as takeable: no owner can prove
// liveness, which is Lease.Expired's own rule for a lease whose liveness it
// cannot read.
//
// The owner-process arm is SPEC-044 CDT-832 AC1. A chiefd that restarts meets
// the runs of the process it replaced still inside their stall limit — the
// previous chiefd heartbeats right up to its stop, so the lease expires ~108 s
// after the restart, past the install's 90 s ride window (skills/control-plane
// AC3). Waiting the clock out makes the adoption structurally impossible inside
// the window the ride row judges it in, which is the 21:26Z incident. The
// outgoing chiefd's process is gone the moment systemd stops it, so the
// restarted chiefd takes the lease at once and reattaches to the live shim.
func takeoverSelect(st *journal.State, lease run.Lease, hasLease bool,
	now time.Time) (takeoverCandidate, bool) {
	if st == nil {
		return takeoverCandidate{}, false
	}
	name := st.Name()
	switch name {
	case stalledState:
		// The stalled halt is the watchdog's finding: the takeover is the
		// response and the resume spends the stalled budget (M10).
		// Both selected states fall through to the one candidate return.
	case string(journal.StatusRunning), string(journal.StatusClaimed):
		if hasLease && !lease.Takeable(now) {
			return takeoverCandidate{}, false
		}
	default:
		// halted:<lease_lost|reconcile_failed|budget_exhausted|operator_halt|
		// handshake_failed|premise_undelivered|workflow_halt>, completed,
		// failed, and new (M1's refuse list).
		// The handshake halt names the transport, not a dead owner: an
		// unattended re-spawn would idle on the same refusal (CDT-679 AC3).
		// The workflow halt names the plugin's own decision-card verdict for
		// the same reason (CDT-690 AC3).
		return takeoverCandidate{}, false
	}
	return takeoverCandidate{RunID: st.RunID, State: name, Owner: st.Owner,
		Ticket: st.Ticket, Workflow: st.Workflow, Model: st.Model,
		WallclockCapS: st.WallclockCapS, IterationCapS: st.IterationCapS}, true
}

// TakeoverOutcome is what one takeover pass did with one selected run
// (SPEC-044 S1): taken, skipped (M5), refused (M6), or unconfirmed — a start
// whose journal proof never landed.
type TakeoverOutcome string

// The report outcomes of one takeover.
const (
	TakeoverTaken       TakeoverOutcome = "taken"
	TakeoverSkipped     TakeoverOutcome = "skipped"
	TakeoverRefused     TakeoverOutcome = "refused"
	TakeoverUnconfirmed TakeoverOutcome = "unconfirmed"
)

// TakeoverRun is one report line of the takeover scan: the run, the state it
// was found in, what the scan did, and why. It is the operator's first
// reading after a reboot (S1); the journal stays the record.
type TakeoverRun struct {
	RunID   string          `json:"run_id"`
	State   string          `json:"state"`
	Outcome TakeoverOutcome `json:"outcome"`
	// Host is the host the re-spawn rides — the command the run's own start
	// record named. Empty on a run the scan never spawned.
	Host   string `json:"host,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Line renders the report line chiefd writes to stdout, which journald
// captures (S1).
func (r TakeoverRun) Line() string {
	if r.Reason == "" {
		return fmt.Sprintf("takeover %s: run %s (%s)", r.Outcome, r.RunID, r.State)
	}
	return fmt.Sprintf("takeover %s: run %s (%s): %s",
		r.Outcome, r.RunID, r.State, r.Reason)
}

// TakeoverReport is the outcome of one scan pass, bucketed by outcome.
type TakeoverReport struct {
	Taken       []TakeoverRun `json:"taken,omitempty"`
	Skipped     []TakeoverRun `json:"skipped,omitempty"`
	Refused     []TakeoverRun `json:"refused,omitempty"`
	Unconfirmed []TakeoverRun `json:"unconfirmed,omitempty"`
}

func (r *TakeoverReport) add(line TakeoverRun) {
	switch line.Outcome {
	case TakeoverTaken:
		r.Taken = append(r.Taken, line)
	case TakeoverSkipped:
		r.Skipped = append(r.Skipped, line)
	case TakeoverRefused:
		r.Refused = append(r.Refused, line)
	case TakeoverUnconfirmed:
		r.Unconfirmed = append(r.Unconfirmed, line)
	}
}

// buckets is the report's non-taken buckets, in report-line order: what the
// operator has to read (S1). A taken run reports nothing.
func (r TakeoverReport) buckets() [][]TakeoverRun {
	return [][]TakeoverRun{r.Skipped, r.Refused, r.Unconfirmed}
}

// Lines is one report line per M5 skip, per M6 refusal, and per unconfirmed
// start — never a swallowed run (S1).
func (r TakeoverReport) Lines() []string {
	var out []string
	for _, bucket := range r.buckets() {
		for _, line := range bucket {
			out = append(out, line.Line())
		}
	}
	return out
}

// LinesFor is the report's lines for one run — the reading GET /v1/checks
// carries for it (AC5). A run the pass took over, or never selected, has
// none.
func (r TakeoverReport) LinesFor(runID string) []string {
	var out []string
	for _, bucket := range r.buckets() {
		for _, line := range bucket {
			if line.RunID == runID {
				out = append(out, line.Line())
			}
		}
	}
	return out
}

// skipSupersededTakeover records the recovery answer without claiming the
// run or deriving a host. The keyed repair row makes reticks and restarts
// idempotent.
func (c *Chief) skipSupersededTakeover(ctx context.Context, cand takeoverCandidate,
	newer string) TakeoverRun {
	line := TakeoverRun{RunID: cand.RunID, State: cand.State}
	st := cand.replay
	if st == nil {
		var err error
		st, err = c.runState(ctx, cand.RunID)
		if err != nil {
			line.Outcome = TakeoverRefused
			line.Reason = err.Error()
			return line
		}
	}
	if err := c.journalSupersededSkip(ctx, st, "takeover", "superseded:"+cand.RunID, newer); err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	line.Outcome = TakeoverSkipped
	if newer == "" {
		line.Reason = "superseded terminal attempt"
	} else {
		line.Reason = "superseded by attempt " + newer
	}
	return line
}

// TakeoverScan is the takeover's one entry point (SPEC-044 M2/M3): it takes
// every run of the M1 selection set over through the host adapter's Start —
// the same spawn path a routed run rides — serially, one run at a time
// (S2, DRI OQ4), and reports what each one did. A tick that finds more
// selected runs than it finishes leaves the rest to the next tick.
//
// Apart from the idempotent superseded-skip repair, the pass writes no
// run_halted or projected state. Every action row a takeover carries is the
// machine's own, journaled by the start verb behind Adapter.Start.
//
// One run's failure never ends the pass (M6): a skip, a refusal, or an
// unconfirmed start is a report line, and the scan moves to the next run.
// The only error returned is the pass's own — the selection read, or the
// caller ending the scan.
//
// Before the selection, the pass sweeps the orphan shims — the supervisors of
// runs the journal already closed (SPEC-044 CDT-829 AC5). Like the takeover
// itself, the sweep writes no journal row.
//
// After the selection, the pass sweeps the slot ledger (SPEC-044 CDT-838 AC2):
// a held slot whose run has halted (unparked) or finished is released, and a
// run the pass is about to re-supervise keeps its own.
func (c *Chief) TakeoverScan(ctx context.Context) (TakeoverReport, error) {
	c.sweepShims()
	cands, err := c.takeoverSet(ctx)
	if err != nil {
		return TakeoverReport{}, fmt.Errorf("chief: takeover scan: %w", err)
	}
	var rep TakeoverReport
	// Superseded candidates are answered before the slot sweep or any action
	// road. They are not re-supervised and therefore cannot keep a slot.
	resupervised := make(map[string]bool, len(cands))
	for _, cand := range cands {
		if cand.superseded {
			if err := ctx.Err(); err != nil {
				c.recordTakeover(rep)
				c.logTakeover(rep)
				return rep, err
			}
			rep.add(c.skipSupersededTakeover(ctx, cand, cand.SupersededBy))
			continue
		}
		resupervised[cand.RunID] = true
	}
	// The slot sweep (SPEC-044 CDT-838 AC2) runs on the selection set: a run
	// this pass re-supervises keeps its held slot, because its re-admission is
	// the pass's own act.
	c.logSlotSweep(c.sweepSlots(ctx, resupervised))
	for _, cand := range cands {
		if cand.superseded {
			continue
		}
		if err := ctx.Err(); err != nil {
			c.recordTakeover(rep)
			c.logTakeover(rep)
			return rep, err
		}
		rep.add(c.takeoverOne(ctx, cand))
	}
	c.recordTakeover(rep)
	c.logTakeover(rep)
	return rep, nil
}

// recordTakeover keeps the pass's report as the chief's takeover reading:
// GET /v1/checks projects it, so a run the scan skipped (M5) or refused (M6)
// is named to the UI and not on journald alone (AC5). The last pass wins —
// the scan repeats (M2) and a run the next pass takes over reads clean
// again.
func (c *Chief) recordTakeover(rep TakeoverReport) {
	c.mu.Lock()
	c.takeoverRep = rep
	c.mu.Unlock()
}

// takeoverReading is the last scan's report lines for one run (AC5).
func (c *Chief) takeoverReading(runID string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.takeoverRep.LinesFor(runID)
}

// takeoverLog is where the scan's report lines go: chiefd's stdout, which
// journald captures (S1). Tests swap it.
var takeoverLog io.Writer = os.Stdout

// logTakeover writes the pass's report lines to chiefd's stdout, each one
// only the first time the process sees it: the scan repeats every tick (M2),
// and a run that stays skipped would otherwise write the same line forever.
// The report itself is the journal's truth on every pass — the dedup covers
// the log line, never the reading.
func (c *Chief) logTakeover(rep TakeoverReport) {
	w := takeoverLog
	if w == nil {
		return
	}
	c.mu.Lock()
	if c.takeoverSeen == nil {
		c.takeoverSeen = map[string]bool{}
	}
	var fresh []string
	for _, line := range rep.Lines() {
		if !c.takeoverSeen[line] {
			c.takeoverSeen[line] = true
			fresh = append(fresh, line)
		}
	}
	c.mu.Unlock()
	for _, line := range fresh {
		fmt.Fprintln(w, line)
	}
}

// takeoverOne takes one selected run over. Every refusal it can name comes
// back as a report line, never as an error the pass would swallow.
func (c *Chief) takeoverOne(ctx context.Context, cand takeoverCandidate) TakeoverRun {
	line := TakeoverRun{RunID: cand.RunID, State: cand.State}
	states, err := c.attemptStates(ctx)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	st := states[cand.RunID]
	if st == nil {
		line.Outcome = TakeoverRefused
		line.Reason = "the run replay is unavailable, so the takeover re-check fails closed"
		return line
	}
	if newer, superseded := supersededByAt(states, st, c.now(),
		c.attemptShipReadings(ctx, states, st)); superseded {
		cand.replay = st
		return c.skipSupersededTakeover(ctx, cand, newer)
	}
	if !takeoverNodeLocal(cand.Owner) {
		line.Outcome = TakeoverRefused
		line.Reason = fmt.Sprintf("the takeover is node-local: the lease owner %q names a "+
			"runner on another node, and chiefd spawns only on its own node (SPEC-044 M12)",
			cand.Owner)
		return line
	}
	command, recorded, err := c.takeoverStartCommand(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	if !recorded {
		// M5: the run died between its claim and its spawn intent. There is
		// no host to derive, so the takeover spawns nothing and says so.
		line.Outcome = TakeoverSkipped
		line.Reason = fmt.Sprintf("the run records no %s intent, so no host is derivable; "+
			"the takeover spawns nothing", agent.EffectStart)
		return line
	}
	host, ok := hostByCommand(filepath.Base(command))
	if !ok {
		line.Outcome = TakeoverRefused
		line.Reason = fmt.Sprintf("the run's start record launches %q, which names no host "+
			"the adapter can launch (%s)", command, hostList())
		return line
	}
	line.Host = string(host)
	if rep, ok := c.shimAdoptable(cand.RunID, host); ok {
		// SPEC-044 CDT-829 AC2: a live shim answers for this run, so the
		// takeover reconnects to the runner that is already working. No spawn,
		// no attempt increment, no new event kind — the turn continues.
		line.Reason = fmt.Sprintf("reattached to the live shim (runner pid %d): "+
			"the turn continues with no new attempt", rep.PID)
		return c.takeoverAdopt(ctx, cand, host, rep, line)
	}
	note := c.shimRefusal(cand.RunID, host)
	sessionID, err := c.takeoverSessionID(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	if sessionID != "" && hostadapter.ResumeRoute(host) {
		// SPEC-044 CDT-661 AC3: the journal names the host session and the
		// host names a supported resume cell, so the same host session
		// continues across the crash. The reason line tells the operator
		// resume from re-spawn on first reading (S1).
		line.Reason = fmt.Sprintf("resumed host session %s", sessionID)
		return takeoverRoad(c.takeoverResume(ctx, cand, host, sessionID, line), note)
	}
	// CDT-661 AC4: no captured id (before-capture hosts, capture-less
	// starts) or no resume cell (mini-swe) — CDT-660's fresh re-spawn,
	// byte-identical.
	return takeoverRoad(c.takeoverSpawn(ctx, cand, host, line), note)
}

// shimAdoptable is the takeover's reattach decision (SPEC-044 CDT-829
// AC2/AC6/AC7): the run's host must carry the stream capability — the shim
// owns the pipe that stream rides, so the matrix's stream cell is the gate
// and the matrix gains no cell for the reattach — and the run's shim socket
// must answer with the version this chiefd speaks. A socket that answers
// nothing, a socket of another version, and a host with no stream cell all
// answer false: the run takes the CDT-660 road.
//
// The ownership record gates it too (SPEC-052 CDT-841 AC5): a shim that names
// another journal belongs to a run that chiefd supervises, so this chiefd never
// reattaches to it and the run takes the CDT-660 road. An ownerless shim is
// not foreign — the pre-CDT-841 reattach stands (AC3).
func (c *Chief) shimAdoptable(runID string, host hostadapter.Host) (ShimReport, bool) {
	if c.Shims == nil || !hostadapter.StreamRoute(host) {
		return ShimReport{}, false
	}
	rep, ok := c.Shims.Probe(runID)
	if !ok || rep.Version != ShimProtocolVersion {
		return ShimReport{}, false
	}
	if shimForeignOwner(rep.Owner, c.journalPath()) {
		return ShimReport{}, false
	}
	return rep, true
}

// shimRefusal is the one report line a shim that cannot be reattached earns
// (SPEC-044 CDT-829 AC7): a socket that answers a version this chiefd does
// not speak is named, then the run takes the fallback below. The line names a
// shim of another journal the same way (SPEC-052 CDT-841 AC5). Every other
// answer is silence — a run with no shim is the pre-CDT-829 shape, and the
// takeover has always re-spawned it without comment.
func (c *Chief) shimRefusal(runID string, host hostadapter.Host) string {
	if c.Shims == nil {
		return ""
	}
	rep, ok := c.Shims.Probe(runID)
	if !ok {
		return ""
	}
	if rep.Version != ShimProtocolVersion {
		return fmt.Sprintf("its shim speaks socket version %d and this chiefd speaks %d: "+
			"the reattach is refused (SPEC-044 CDT-829 AC7)", rep.Version, ShimProtocolVersion)
	}
	if shimForeignOwner(rep.Owner, c.journalPath()) {
		return fmt.Sprintf("its shim belongs to journal %s and this chiefd reads %s: "+
			"the reattach is refused (SPEC-052 CDT-841 AC5)", rep.Owner, c.journalPath())
	}
	return ""
}

// takeoverRoad names the road the run took when a shim was there to
// reattach to and was not taken: the fallback line carries the reason the
// reattach was skipped, so the report says which road the run rode and why
// (SPEC-044 CDT-829 AC5/AC7).
func takeoverRoad(out TakeoverRun, note string) TakeoverRun {
	if note == "" {
		return out
	}
	if out.Reason == "" {
		out.Reason = note
	} else {
		out.Reason = out.Reason + "; the shim reattach was skipped — " + note
	}
	return out
}

// takeoverAdopt is the reattach branch (SPEC-044 CDT-829 AC2): it re-supervises
// the run through chief.startSupervisedAdopt — the shim reattach, which spawns
// nothing — and proves the takeover with takeoverSpawn's proof loop. The
// in-flight request id the shim names rides the reattach so the turn the run
// was mid-way through closes normally.
func (c *Chief) takeoverAdopt(ctx context.Context, cand takeoverCandidate,
	host hostadapter.Host, rep ShimReport, line TakeoverRun) TakeoverRun {
	since, err := c.takeoverSeq(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	errc := c.startSupervisedAdopt(cand.RunID, hostadapter.AdoptRequest{
		RunID: cand.RunID, Ticket: cand.Ticket, Workflow: cand.Workflow,
		Model: cand.Model, Host: host, InflightRequestID: rep.RequestID,
		OperatorResume: strings.HasPrefix(cand.State, string(journal.StatusHalted)+":"),
		// The shim's sticky idle reading seeds the reattached capture
		// (SPEC-058 AC2): nil stays nil, and the capture stays frame-derived.
		Idle: rep.Idle,
	})
	return c.takeoverWatch(ctx, cand, since, errc, line)
}

// takeoverSessionID reads the run's journaled host session id (SPEC-044
// CDT-661 AC3): the newest agent.session row that names one, its outcome
// payload first and its intent payload after — a pending intent is the crash
// window between two back-to-back appends, and the id must survive it. The
// newest row wins: a resumed attempt supersedes its predecessor. Empty means
// the run carries no captured id — the CDT-660 fresh re-spawn fallback.
func (c *Chief) takeoverSessionID(ctx context.Context, runID string) (string, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return "", err
	}
	return SessionIDFromEvents(events), nil
}

// SessionIDFromEvents is takeoverSessionID's fold over rows the caller already
// read. A reader that reads the run's rows for its other folds — the output
// stream's one journal read per tick (SPEC-047 M4) — takes the session id from
// the same rows and runs no second query, and a test that reads the journal to
// check the id rides the same fold the takeover does. The fold is the one
// above: newest agent.session row wins, outcome payload first, intent payload
// after.
func SessionIDFromEvents(events []journal.Event) string {
	id := ""
	for _, ev := range events {
		p, ok := effectPayloadsFromEvent(ev)
		if !ok || p.effect != agent.EffectSession {
			continue
		}
		if sessionID := sessionIDFromPayloads(p); sessionID != "" {
			id = sessionID
		}
	}
	return id
}

// takeoverStartCommand reads the command of the run's newest recorded
// spawn intent. recorded is false when the run carries no agent.start intent
// at all — M5's no-host shape.
//
// The newest intent is the one to re-spawn from: a run that was taken over
// once already carries one row per attempt. hostFromJournal answers a
// correction, so it names the host that is steerable today.
func (c *Chief) takeoverStartCommand(ctx context.Context, runID string) (string, bool, error) {
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return "", false, err
	}
	command, recorded := "", false
	for _, ev := range events {
		if ev.Kind != journal.KindSideEffect || !ev.IntentRow() {
			continue
		}
		var ef journal.Effect
		if err := jsonUnmarshal(ev.Payload, &ef); err != nil || ef.Effect != agent.EffectStart {
			continue
		}
		var intent struct {
			Command string `json:"command"`
		}
		if err := jsonUnmarshal(ef.Intent, &intent); err != nil || intent.Command == "" {
			continue
		}
		command, recorded = intent.Command, true
	}
	return command, recorded, nil
}

// takeoverSpawn re-supervises one run through chief.startSupervised — the
// same spawn path a routed run rides — and answers what the journal proves.
//
// The proof is a row the takeover wrote: a journal position past the pass's
// snapshot on a run the machine moved to running. Refusals (the matrix, no
// runner selection, a held lease, a terminal state, a spent budget) return
// on errc with nothing written, which is what keeps the run untouched.
func (c *Chief) takeoverSpawn(ctx context.Context, cand takeoverCandidate,
	host hostadapter.Host, line TakeoverRun) TakeoverRun {
	since, err := c.takeoverSeq(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	events, err := c.eng.Events(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	_, premise, premiseRow := takeoverDetailFold(events)
	if premiseRow {
		premise = ""
	}
	errc := c.startSupervised(cand.RunID, hostadapter.StartRequest{
		RunID: cand.RunID, Ticket: cand.Ticket, Workflow: cand.Workflow,
		Model: cand.Model, Host: host, Premise: premise,
		// The caps the run's own run_started row journaled ride the re-spawn
		// (SPEC-046 M7/AC8): the takeover rebuilds the run from the journal,
		// so a run the operator capped keeps its cap across the crash. A run
		// that carried none re-spawns with none — the takeover invents no
		// budget. The resume branch carries neither: it re-uses the session by
		// id and re-execs nothing.
		RunCaps: hostadapter.RunCaps{WallclockCapS: cand.WallclockCapS,
			IterationCapS: cand.IterationCapS},
		// With no premise row, the folded durable run_claimed payload supplies
		// the text (SPEC-067 ### CDT-918). A row is left for the agent to perform
		// or suppress, avoiding a duplicate turn.
	})
	return c.takeoverWatch(ctx, cand, since, errc, line)
}

// takeoverResume re-supervises one run through chief.startSupervisedResume
// — the by-id resume of the journaled host session (SPEC-044 CDT-661 AC3).
// The resume rides the node agent's Supervise unchanged (the stalled resume
// for halted:stalled, the lease takeover for an expired-lease running run)
// and journals the spawn intent with the host's resume argv at attempt
// N+1: intent-then-outcome exactly like a start, no new verb, no new effect
// name for the resume itself. The proof loop is takeoverSpawn's.
//
// The adapter owns which argv that is, on one transport (SPEC-044 CDT-760
// AC1): for Grok it is the ACP launch argv and the spawn's handshake loads
// the session id named here. The takeover's machine side — this selection,
// the newest-row session id, the proof loop — is unchanged.
func (c *Chief) takeoverResume(ctx context.Context, cand takeoverCandidate,
	host hostadapter.Host, sessionID string, line TakeoverRun) TakeoverRun {
	since, err := c.takeoverSeq(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	_, premise, err := c.resumeWork(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	st, err := c.eng.RunState(ctx, cand.RunID)
	if err != nil {
		line.Outcome = TakeoverRefused
		line.Reason = err.Error()
		return line
	}
	idle, completed := c.resumeIdleSeeds(ctx, st)
	errc := c.startSupervisedResume(cand.RunID, hostadapter.ResumeRequest{
		RunID: cand.RunID, Ticket: cand.Ticket, Workflow: cand.Workflow,
		Model: cand.Model, Host: host, SessionID: sessionID,
		Idle: idle, CompletedIdle: completed,
		// The takeover's re-spawn is a session/load resume off an unload the
		// journal did not plan, so it carries the AC8 prompt with the class
		// named and no list to name (SPEC-054 AC8), opened by the run's own
		// id, ticket, and journaled premise (SPEC-054 ### CDT-912 AC1).
		ContinuePrompt: continuePrompt(nil, cand.RunID, cand.Ticket, premise),
	})
	return c.takeoverWatch(ctx, cand, since, errc, line)
}

// takeoverWatch is the takeover's proof loop, shared by the fresh re-spawn
// and the resume: it answers taken when the journal proves the takeover,
// refused when the start refuses, and unconfirmed when the pass ends or the
// wait expires before the proof lands.
func (c *Chief) takeoverWatch(ctx context.Context, cand takeoverCandidate,
	since int64, errc <-chan error, line TakeoverRun) TakeoverRun {
	wait := c.startWait()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case err := <-errc:
			if err != nil {
				line.Outcome = TakeoverRefused
				line.Reason = err.Error()
				return line
			}
			line.Outcome = TakeoverTaken
			return line
		case <-ctx.Done():
			// The pass ended; the start rides the base context and may still
			// land. The report says exactly that — it never claims a takeover
			// the journal does not prove (M7).
			line.Outcome = TakeoverUnconfirmed
			line.Reason = fmt.Sprintf("the takeover pass ended while %s started: %v",
				cand.RunID, ctx.Err())
			return line
		case <-timer.C:
			line.Outcome = TakeoverUnconfirmed
			line.Reason = fmt.Sprintf("run %s recorded no takeover row within %s; the start "+
				"rides the chief's base context and may still land", cand.RunID, wait)
			return line
		default:
			done, err := c.takeoverConfirmed(ctx, cand.RunID, since)
			if err != nil {
				line.Outcome = TakeoverRefused
				line.Reason = err.Error()
				return line
			}
			if done {
				line.Outcome = TakeoverTaken
				return line
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// takeoverSeq is the run's journal position at the moment the scan reaches
// it — the snapshot the takeover's proof is measured against.
func (c *Chief) takeoverSeq(ctx context.Context, runID string) (int64, error) {
	st, err := c.eng.RunState(ctx, runID)
	if err != nil {
		return 0, err
	}
	return st.LastSeq, nil
}

// takeoverConfirmed reports whether the journal carries the takeover: the row
// that names the road the run took, past the snapshot, on a run the machine
// moved to running.
//
// The claim row is not the proof. `lease_acquired reason=takeover` is the
// takeover's own first write on every road, so a pass that only reads LastSeq
// calls a run taken at the moment it claims it. The 2026-12-15 upgrade lost
// CDT-828 and CDT-742-r3 exactly there: the pass reported "taken" — a bucket
// that writes no report line — the adoption then failed after its claim, and the
// runs rode on with no road row, no report line, and no log line (SPEC-044 S1
// "never a swallowed run", CDT-840 AC1). The proof is the row the road itself
// writes.
func (c *Chief) takeoverConfirmed(ctx context.Context, runID string, since int64) (bool, error) {
	st, err := c.eng.RunState(ctx, runID)
	if err != nil {
		return false, err
	}
	// The CDT-840 AC3 red seam: the pre-fix build confirmed the takeover from
	// its claim row alone, so a pass called a run taken at the moment it claimed
	// it — the 2026-12-15 upgrade reported CDT-828 and CDT-742-r3 taken exactly
	// there, while the adoption that followed had already lost their runners.
	if agent.TakeoverReverted() {
		return st.LastSeq > since && st.Name() == string(journal.StatusRunning), nil
	}
	if st.LastSeq <= since || st.Name() != string(journal.StatusRunning) {
		return false, nil
	}
	events, err := c.eng.Events(ctx, runID)
	if err != nil {
		return false, err
	}
	return takeoverRoadRow(events, since), nil
}

// takeoverRoadRow reports whether a run's rows past seq since name the road a
// takeover took. The adoption stint and fresh start use spawnProved; a resume
// additionally carries run_resumed, the resume verb's own road row.
func takeoverRoadRow(events []journal.Event, since int64) bool {
	if spawnProved(events, since) {
		return true
	}
	for _, ev := range events {
		if ev.Seq > since && ev.Kind == journal.KindRunResumed {
			return true
		}
	}
	return false
}

// localOwnerRE is the lease-owner shape this node's own agent writes
// (agent.Owner plus the supervisor pid, "node-agent-4321").
var localOwnerRE = regexp.MustCompile(`^` + regexp.QuoteMeta(agent.Owner) + `-[1-9][0-9]*$`)

// takeoverNodeLocal is the M12 boundary as one decision over the records.
// Phase 1 has one node, so the boundary is structural: the takeover's
// re-spawn is executed by chiefd's own in-process agent on its local node,
// and it can only own a lease whose owner is that agent's own shape. An
// owner that names a node (the phase-4 shape, CDT-631) is not this node's
// runner. An owner the records leave empty names no other node.
func takeoverNodeLocal(owner string) bool {
	return owner == "" || localOwnerRE.MatchString(owner)
}
