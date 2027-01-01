package chief

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// notifyRelPath is the phone-channel record of the chief: one line per page
// intent and outcome, so a restart never pages a halt twice and a crash
// between the intent and the page re-pages once (at-least-once — the
// operator phone channel prefers a repeat over a lost page). It lives under
// the git-ignored run-state tree .claude/runs/, next to the journal, and
// enters record-ownership.md as its own row.
const notifyRelPath = ".claude/runs/chief/notified.jsonl"

// notifyRecord is one line of the phone-channel record.
type notifyRecord struct {
	// Kind is "intent" — written before the page — or "outcome", written
	// after it.
	Kind  string `json:"kind"`
	TS    string `json:"ts"`
	RunID string `json:"run_id"`
	// HaltSeq is the seq of the run_halted row the page answers; the key
	// the re-scan dedupes on.
	HaltSeq int64  `json:"halt_seq"`
	Reason  string `json:"reason,omitempty"`
	// Delivered and Error close the intent with what the channel did.
	Delivered bool   `json:"delivered,omitempty"`
	Error     string `json:"error,omitempty"`
}

// notifyKey names one halt: the run and the run_halted row's seq.
type notifyKey struct {
	RunID string
	Seq   int64
}

// suppressedByTakeover is the outcome error that closes the intent row of a
// page the pre-page re-read suppressed (CDT-664): the takeover answered the
// halt between the scan's two reads, so the page never went out.
const suppressedByTakeover = "suppressed: the takeover answered the halt"

func (h HaltReport) key() notifyKey { return notifyKey{RunID: h.RunID, Seq: h.Seq} }

// notifyPath is the phone-channel record path under the record root.
func (c *Chief) notifyPath() (string, error) {
	root, err := c.mroot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(notifyRelPath)), nil
}

// deliveredKeys reads the record: only a halt whose page closed with a
// `delivered: true` outcome counts as answered. A pending intent — a page
// that never went out, or one that failed — re-pages on the next scan
// (at-least-once; the channel prefers a repeat over a lost page).
func (c *Chief) deliveredKeys() (map[notifyKey]bool, error) {
	path, err := c.notifyPath()
	if err != nil {
		return nil, err
	}
	return c.readDeliveredKeys(path)
}

// readDeliveredKeys reads the record at path. The rule is deliveredKeys': only a
// halt whose page closed with a delivered outcome counts.
func (c *Chief) readDeliveredKeys(path string) (map[notifyKey]bool, error) {
	out := map[notifyKey]bool{}
	recs, err := readJSONL[notifyRecord](path)
	if err != nil {
		return nil, fmt.Errorf("chief: read %s: %w", notifyRelPath, err)
	}
	for _, rec := range recs {
		if rec.Kind == "outcome" && rec.Delivered {
			out[notifyKey{RunID: rec.RunID, Seq: rec.HaltSeq}] = true
		}
	}
	return out, nil
}

// appendNotifyPair writes the intent line and the outcome line that closes it as
// one append, so a page's record pair lands together or not at all. It is the
// page scan's writer (SPEC-062 ### CDT-897 AC4): a retry whose outcome is
// unchanged appends nothing, which is what keeps a standing failure off the
// record.
//
// O_APPEND and one write keep concurrent scans line-atomic. The record's size
// before and after the write bounds the appended pair's byte length, which is
// what rolls the read model's page memo forward (SPEC-062 ### CDT-897 AC2) so
// the next serve sees the outcome with no read of the record. A record that
// does not exist yet has no size to state: it is the empty record read to
// offset 0, so the first pair is measured from 0 and the memo the model stored
// at offset 0 rolls forward over it (AC2's rule is every page-record append).
func (c *Chief) appendNotifyPair(intent, outcome notifyRecord) error {
	path, err := c.notifyPath()
	if err != nil {
		return err
	}
	now := journal.FormatTS(c.now())
	intent.TS, outcome.TS = now, now
	before := notifySize(path)
	if before < 0 {
		before = 0
	}
	if err := appendJSONL(path, []notifyRecord{intent, outcome}); err != nil {
		return recordWriteError("chief", err)
	}
	// The memo rolls over the pair's outcome; the intent line moves no answer.
	if after := notifySize(path); after >= 0 {
		c.observePageAppend(path, outcome, int(after-before))
	}
	return nil
}

// notifySize is the page record's size, or -1 for a record that cannot be
// stated — the pair of readings that bounds one append's byte length.
func notifySize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return -1
	}
	return st.Size()
}

// takeoverAnswered reports whether the takeover scan answered one halt row
// (SPEC-044 M9/AC9). The scan answers exactly one shape: the watchdog's
// stalled finding on a run whose replayed state has moved past
// `halted:stalled` — the re-spawn landed and the run runs again, so the
// stall is behind it and the phone stays silent.
//
// A superseded stalled run is also answered: its family winner has already
// taken over the ticket, so the skip is the answer and the phone stays silent.
// Every other answer is false, so the page stands: a halt the scan refused
// (the spent stalled budget, a foreign-node runner, a matrix refusal) leaves
// the run in `halted:stalled`, a skipped run has no host to re-spawn, and a
// halt of any other reason is outside the M1 selection set (AC8).
func (c *Chief) takeoverAnswered(ctx context.Context, h HaltReport) (bool, error) {
	if h.Reason != run.ReasonStalled {
		return false, nil
	}
	st, err := c.runState(ctx, h.RunID)
	if err != nil {
		return false, err
	}
	if st.Name() != stalledState {
		return true, nil
	}
	states, err := c.attemptStates(ctx)
	if err != nil {
		return false, err
	}
	_, superseded := supersededByAt(states, st, c.now(), c.attemptShipReadings(ctx, states, st))
	return superseded, nil
}

// pageRetryEvery bounds the page scan's retry (SPEC-062 ### CDT-897 AC4): an
// unchanged failing page is retried at most once per 60 s per halt, not on every
// watch tick. The 2026-12-22 incident paged every undelivered halt on every 5 s
// tick and appended two record lines with it, which is how the record reached
// 1.26 GB and 2,841,174 lines over 54 halts.
const pageRetryEvery = 60 * time.Second

// pageDue reports whether one halt's page is due on the scan clock (AC4).
//
// A halt the record carries no outcome for is due at once: that is the crash
// window between the intent and the page, and the channel prefers a repeat over
// a lost page. A halt whose page failed is due again once the cadence has
// passed, and a halt whose page closed delivered never is — the delivered arm
// is the record's dedupe and is answered before this reads.
func pageDue(last map[notifyKey]pageOutcome, key notifyKey, now time.Time) bool {
	outcome, has := last[key]
	if !has {
		return true
	}
	if outcome.ts.IsZero() {
		return true
	}
	return !now.Before(outcome.ts.Add(pageRetryEvery))
}

// outcomeSame reports whether one page closed with the outcome the record
// already carries: the same delivered flag and the same channel error. The pair
// is appended only when it moved (SPEC-062 ### CDT-897 AC4), so a failing
// channel that stands for hours adds two record lines, not one pair per tick.
func outcomeSame(last pageOutcome, delivered bool, err string) bool {
	return last.delivered == delivered && last.err == err
}

// ScanHalts reports every halt (AC5) and pages the operator through the
// Intercom for each halt whose page has not closed delivered: the reason
// and the remaining retry budget are the page's content. The page is one
// intent row in the record, then the channel call, then one outcome row —
// and a page that failed re-pages on the next scan, so a transiently
// failing channel loses no halt.
//
// The retry is bounded (SPEC-062 ### CDT-897 AC4): an unchanged failing page is
// retried at most once per pageRetryEvery per halt on the Chief's clock, and a
// page whose outcome is unchanged appends no record line. The cadence reads the
// record's own outcome stamps, so a restart inherits it.
//
// The takeover answers a stalled halt (SPEC-044 M9/AC9): a
// `halted:stalled` row whose run the scan has taken over or whose attempt
// family is superseded pages nothing — the re-spawn or skip is the response.
// A halt the scan does not answer keeps its
// page: a refusal, a skip, a spent stalled budget, and every halt of
// another reason (AC8) all stay on the record's at-least-once rules.
//
// The scan reads the answer twice: once before the intent row and once before
// the channel call. A re-spawn that lands in that window closes the intent
// with a suppressed outcome and pages nothing (CDT-664).
func (c *Chief) ScanHalts(ctx context.Context) ([]HaltReport, error) {
	c.notifyMu.Lock()
	defer c.notifyMu.Unlock()

	halts, err := c.haltModelRows(ctx)
	if err != nil {
		return nil, err
	}
	page, err := c.pageRecordMemoized()
	if err != nil {
		return nil, err
	}
	delivered, last := page.delivered, page.last
	out := make([]HaltReport, 0, len(halts))
	for _, h := range halts {
		key := h.key()
		if delivered[key] {
			// The record answers it: a delivered halt reads Notified true off
			// the record, whatever the phone channel does next — the gate below
			// speaks to a page this halt no longer needs.
			h.Notified = true
			out = append(out, h)
			continue
		}
		// The phone channel's gate (SPEC-064 AC1/AC6): an off channel calls
		// nothing and appends nothing, and a broken one reports once and pages
		// nothing. The halt rows stand — the report of a halt is the journal's.
		if !c.phoneOpen() {
			out = append(out, h)
			continue
		}
		answered, err := c.answeredRead(ctx, h)
		if err != nil {
			return nil, err
		}
		if answered {
			// No intent row, no page, no record: the journal is the proof
			// this halt was answered, and the row stays readable.
			out = append(out, h)
			continue
		}
		if !pageDue(last, key, c.now()) {
			// The cadence: a page that failed inside the last 60 s is not due,
			// so the pass calls the channel nothing and appends nothing
			// (SPEC-062 ### CDT-897 AC4).
			out = append(out, h)
			continue
		}
		// The record's pair: a halt with no outcome line opens its pair with
		// the intent row, exactly the shape the crash window reads. A retry of
		// a halt whose pair is already closed appends no intent row, so an
		// unchanged outcome grows the record by nothing at all.
		prev, closed := last[key]
		openPair := !closed
		intent := notifyRecord{
			Kind: "intent", RunID: h.RunID, HaltSeq: h.Seq, Reason: h.Reason,
		}
		// The one-shot page window (CDT-664): a takeover start rides the
		// chief's base context and can land after the read above. One bounded
		// re-read before the page keeps an answered stall off the phone, and
		// the intent row closes with the suppressed outcome so the record
		// shows the page never went out. The next scan's answered read skips
		// the halt — the journal is the proof, as it is for the pass above.
		answered, err = c.answeredRead(ctx, h)
		if err != nil {
			return nil, err
		}
		if answered {
			outcome := notifyRecord{
				Kind: "outcome", RunID: h.RunID, HaltSeq: h.Seq,
				Error: suppressedByTakeover,
			}
			if err := c.writePageOutcome(intent, outcome, openPair, prev); err != nil {
				return nil, err
			}
			out = append(out, h)
			continue
		}
		page := fmt.Sprintf("run %s halted: %s — %s (retry budget %d, %d remaining)",
			h.RunID, h.Reason, orNone(h.Detail), h.Budget, h.Remaining)
		pageErr := c.phone.Page(ctx, h.RunID, page)
		c.notePhonePageFailure(pageErr)
		outcome := notifyRecord{
			Kind: "outcome", RunID: h.RunID, HaltSeq: h.Seq,
			Delivered: pageErr == nil,
		}
		if pageErr != nil {
			outcome.Error = pageErr.Error()
		}
		if err := c.writePageOutcome(intent, outcome, openPair, prev); err != nil {
			return nil, err
		}
		h.Notified = pageErr == nil
		out = append(out, h)
	}
	return out, nil
}

// writePageOutcome lands one page's record pair under the AC4 suppression rule
// (SPEC-062 ### CDT-897 AC4): an unclosed halt writes its intent row and its
// outcome row; a retry writes the pair only when the outcome moved (a new
// delivered flag, a new channel error), and writes nothing at all when it did
// not — the attempt stamp then moves in the model, not on the record. An
// existing line is never rewritten (record-ownership row 15).
func (c *Chief) writePageOutcome(intent, outcome notifyRecord,
	openPair bool, prev pageOutcome) error {
	if !openPair && outcomeSame(prev, outcome.Delivered, outcome.Error) {
		c.notePageAttempt(intent.RunID, intent.HaltSeq, c.now())
		return nil
	}
	return c.appendNotifyPair(intent, outcome)
}

// Watch is the chief's background loop: the dead-runner reconciliation, the
// takeover scan, the finding scans, the recovery ladders they feed, and the halt
// pages, on one cadence, until ctx ends (SPEC-044 M2/AC2, AC5). It is the loop
// the service runs; the API's Halts report stays a pure read.
//
// The reconciliation runs first on every turn (SPEC-044 ### CDT-860 AC4) so a
// running run whose recorded runner died lands the lease_lost ladder before the
// takeover scan can re-spawn it. The takeover pass follows, then the finding
// scans, so the pages are read after the scans have had their say and a stall the
// scan answers is suppressed by the pass that answered it. A stall whose re-spawn
// is still unproven keeps its page: the page record is at-least-once and the
// channel prefers a repeat over a lost page.
func (c *Chief) Watch(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultWatchInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		now := c.now()
		// The journal self-check precedes every takeover and recovery reader.
		// Clean runs use the model; unchanged raw halts need only a seq check.
		_, _ = c.ScanJournalConsistency(ctx)
		// A failed pass must not stop the watch: the next tick retries, the
		// journal stays the record, and the record's delivered outcomes keep
		// the page at-least-once. The scan's per-run failures are report
		// lines, never an error that ends the loop.
		//
		// The dead-runner reconciliation runs ahead of the takeover scan
		// (SPEC-044 ### CDT-860 AC4): the run whose recorded runner PID is
		// dead halts lease_lost here, so takeover never silently re-spawns it.
		_, _ = c.ScanRunners(ctx)
		_, _ = c.TakeoverScan(ctx)
		// SPEC-073 CDT-958: run correction restarts after takeover and before the
		// provenance and recovery passes so their findings see the restarted run.
		// A failed pass is isolated to this tick; the next tick retries without
		// stopping Watch.
		_ = c.ScanCorrectionRestarts(ctx)
		// The provenance pass runs beside the pages (SPEC-044 ### CDT-854 AC3):
		// an operator card the journal cannot link is quarantined and named on
		// the run, and a pass that fails on one ledger is a smaller pass, never
		// a stopped watch.
		_, _ = c.ScanCardProvenance(ctx)
		// The idle-turn pass runs beside the pages on the same cadence
		// (SPEC-044 ### CDT-859 AC2): it reads the host session, journals one
		// finding row per idle episode, closes a run whose workflow finished,
		// and a pass that fails on one run never stops the watch.
		idle, _ := c.ScanIdleTurns(ctx)
		c.reportIdleCloses(idle)
		// The recovery ladders act on the findings the passes above proved
		// (SPEC-044 ### CDT-860 AC1–AC7): the idle-turn nudge ladder on this
		// tick's idle findings, the handshake and premise ladders, the
		// read-only model-outage poll, and the turn-error resume ladder. Each
		// is bounded by its step ceiling, journals one row per step, and asks
		// the operator as its last step; none of them halts a run, spends a
		// retry budget, or calls a model.
		_, _ = c.RunIdleTurnLadder(ctx)
		_, _ = c.ScanHandshakes(ctx)
		_, _ = c.ScanPremiseUndelivered(ctx)
		_, _ = c.ScanModelOutage(ctx)
		_, _ = c.ScanTurnErrors(ctx)
		_, _ = c.ScanHalts(ctx)
		// The post-release pass runs beside the pages on the release cadence
		// (SPEC-063 ### CDT-861 AC1): the CI watch, the cancelled-job rerun, the
		// failure classification, the hygiene read, the plugin update, and the
		// self-deploy, one journaled step at a time. A pass that fails on one
		// release is a report line, never a stopped watch.
		if c.releaseWatchDue(now) {
			_, _ = c.ScanReleaseWatch(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// DefaultWatchInterval is the watch's cadence — the takeover scan's and the
// halt pages' (SPEC-044 M2). It is the only takeover cadence: no knob exists.
const DefaultWatchInterval = 5 * time.Second

// orNone names an empty detail, so a page never carries a dangling dash.
func orNone(detail string) string {
	if strings.TrimSpace(detail) == "" {
		return "no detail"
	}
	return detail
}
