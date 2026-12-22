package agent

import (
	"sync"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The in-memory liveness stamps (SPEC-062 AC3).
//
// The supervision loop used to journal the run's liveness readings as fast as
// it read them: one `run_progress` row per output second and one `heartbeat`
// row per beat. On the 2026-12-21 box that shape of record was 94% of the
// journal — 435,527 `run_progress` rows of 464,038 — and every reading on the
// read side paid for it.
//
// The fix moves the reading to memory: the supervisor holds the run's
// last-output time and its last beat time, refreshes them on every poll and
// beat tick, and publishes them here. New rows land at a coalesced cadence
// (`progressRowCadence`, `heartbeatRowCadence`), and every reading — the
// watchdog's stall verdict, the board's quiet reading, the CDT-888
// failed-correction clearing, and the CDT-859 idle-turn finding — judges the
// live stamp, so the readings fire at the instants they fired at before the
// rows were coalesced.
//
// The registry is process-wide and keyed by run id: chiefd runs the node agent
// in its own process, so the serving side of the same process reads what the
// supervision loop published. A run supervised by another process, a run whose
// supervisor exited, and a run whose publication went stale all answer no
// stamps, and the reader's journaled rows are the whole reading.

// LiveStamps is one supervised run's in-memory liveness reading.
type LiveStamps struct {
	// ProgressTS is the newest output time the runner's capture has reported
	// (SPEC-044 CDT-671 AC2's reading), refreshed on every poll tick.
	ProgressTS string
	// HeartbeatTS is the time of the run's last lease beat, refreshed on every
	// beat tick. It is the liveness stamp the stall limit judges (AC6).
	HeartbeatTS string
	// PublishedTS is the supervisor's clock at the tick that published: the
	// freshness signal a reader judges the pair on.
	PublishedTS string
}

// LiveStampWindow bounds how stale a published reading may be for a reader to
// trust it. A resident supervisor publishes on every 100 ms poll tick, so the
// window is never reached by a live loop; it is the crash bound — a supervisor
// that died stops publishing, and its run's journaled rows are the reading
// again within one window. It is a multiple of the journal's second precision
// (journal.StampResolution), never a tuned fraction of a poll interval.
const LiveStampWindow = 5 * time.Second

var (
	liveMu     sync.Mutex
	liveStamps = map[string]LiveStamps{}
)

// PublishLiveStamps records the run's live reading. It is a whole-snapshot
// write, so the publisher owns every field.
func PublishLiveStamps(runID string, s LiveStamps) {
	if runID == "" {
		return
	}
	liveMu.Lock()
	defer liveMu.Unlock()
	liveStamps[runID] = s
}

// LiveStampsFor answers the run's published reading, whatever its age.
func LiveStampsFor(runID string) (LiveStamps, bool) {
	liveMu.Lock()
	defer liveMu.Unlock()
	s, ok := liveStamps[runID]
	return s, ok
}

// LiveStampsAt answers the run's published reading when it is fresh at `now`:
// published at or after now minus LiveStampWindow. A run with no publication,
// one the window has passed, and one whose stamp does not parse all answer
// false — the journaled rows are the reading.
func LiveStampsAt(runID string, now time.Time) (LiveStamps, bool) {
	s, ok := LiveStampsFor(runID)
	if !ok {
		return LiveStamps{}, false
	}
	pub, err := journal.ParseTS(s.PublishedTS)
	if err != nil {
		return LiveStamps{}, false
	}
	d := now.UTC().Sub(pub)
	if d < 0 {
		d = 0
	}
	if d > LiveStampWindow {
		return LiveStamps{}, false
	}
	return s, true
}

// ClearLiveStamps drops the run's published reading: the supervision loop that
// published it has exited.
func ClearLiveStamps(runID string) {
	liveMu.Lock()
	defer liveMu.Unlock()
	delete(liveStamps, runID)
}

// progressRowCadence is the coalescing window of new `run_progress` rows
// (SPEC-062 AC3): 60 s, shortened when the run's own no-progress bound halves
// below it, floored at the heartbeat floor so a bound of a second asks for one
// row per half-second and never one per tick. A row is written immediately on a
// quiet/active flip, which is what keeps a run that goes silent from carrying a
// 60-second-old output stamp.
func progressRowCadence(progressLimitS int64) time.Duration {
	cadence := progressRowBound
	if progressLimitS > 0 {
		if half := time.Duration(progressLimitS/2) * time.Second; half < cadence {
			cadence = half
		}
	}
	return clamp(cadence, heartbeatFloor, progressRowBound)
}

// heartbeatRowCadence is the coalescing window of new `heartbeat` rows
// (SPEC-062 AC3): min(60 s, stallLimit/2), floored at heartbeatFloor. The lease
// beat itself keeps its per-tick cadence — Machine.Beat refreshes the lease with
// no row — so the stall watchdog's liveness gate is untouched.
func heartbeatRowCadence(stallLimit time.Duration) time.Duration {
	return clamp(stallLimit/2, heartbeatFloor, heartbeatRowBound)
}

// liveRun is one supervision's memory of the run's liveness: the in-memory
// stamps, the last row written for each, and the quiet/active reading that
// coalescing interrupts on a flip. Guarded by mu: the poll leg and the beat leg
// both move it, and the machine's liveness seam reads it.
type liveRun struct {
	mu sync.Mutex

	// capTS is the newest output time the capture has reported — the last seen
	// value the quiet/active reading compares against. advancedAt is the tick
	// that stamp last moved on, and active is the reading of the last tick: did
	// the output stand past it.
	capTS      string
	advancedAt time.Time
	active     bool

	// hbTS is the last lease beat's stamp.
	hbTS string

	// rowProgressTS and rowProgressAt name the newest progress row and when this
	// supervision wrote it; rowHeartbeatAt names the last heartbeat row.
	rowProgressTS  string
	rowProgressAt  time.Time
	rowHeartbeatAt time.Time
}

// observe folds the capture's newest reading into the in-memory stamp and
// reports the quiet/active flip: the tick the run's output went from advancing
// to standing still, or from standing still to advancing.
//
// The reading compares against the last seen stamp, never against the previous
// poll. The capture is second-precise (journal.StampResolution) while the poll
// runs every 100 ms, so the same stamp arrives several ticks in a row: a
// repeated stamp is not a change of reading, the current state stands, and the
// tick reports no flip. Reading "changed since the last poll" instead flipped
// the run quiet and active on every second boundary and landed a `run_progress`
// row per second instead of one per cadence (CDT-892 round 2).
//
// The run is active while its stamp stands within the cadence of `now` — the
// output advanced recently — and quiet from the tick it has stood past the
// cadence: the flip that writes the row for a run that went silent, so a silent
// run never carries a stamp older than one cadence in the journal.
func (l *liveRun) observe(capTS string, cadence time.Duration, now time.Time) (flipped bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if capTS == "" {
		// No capture, nothing seen: there is no reading to move.
		return false
	}
	if capTS > l.capTS {
		l.capTS = capTS
		l.advancedAt = now
	}
	active := now.Sub(l.advancedAt) < cadence
	flipped = active != l.active
	l.active = active
	return flipped
}

// beat records the lease beat's stamp.
func (l *liveRun) beat(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hbTS = journal.FormatTS(now)
}

// progressRowDue reports whether a new `run_progress` row is due: nothing has
// been journaled for this supervision yet, the cadence has passed, or the
// quiet/active reading just flipped.
func (l *liveRun) progressRowDue(cadence time.Duration, now time.Time, flipped bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rowProgressTS == "" || flipped {
		return true
	}
	return now.Sub(l.rowProgressAt) >= cadence
}

// noteProgressRow records that a row carrying capTS landed at now.
func (l *liveRun) noteProgressRow(capTS string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rowProgressTS, l.rowProgressAt = capTS, now
	if capTS > l.capTS {
		l.capTS = capTS
	}
}

// heartbeatRowDue reports whether a new `heartbeat` row is due: the loop's first
// beat always journals one, after that the cadence decides.
func (l *liveRun) heartbeatRowDue(cadence time.Duration, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rowHeartbeatAt.IsZero() {
		return true
	}
	return now.Sub(l.rowHeartbeatAt) >= cadence
}

// noteHeartbeatRow records that a heartbeat row landed at now.
func (l *liveRun) noteHeartbeatRow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rowHeartbeatAt = now
}

// publish answers the reading to publish and publishes it.
func (l *liveRun) publish(runID string, now time.Time) LiveStamps {
	l.mu.Lock()
	s := LiveStamps{
		ProgressTS:  l.capTS,
		HeartbeatTS: l.hbTS,
		PublishedTS: journal.FormatTS(now),
	}
	l.mu.Unlock()
	PublishLiveStamps(runID, s)
	return s
}

// stamps is the pair the machine's liveness seam answers (SPEC-062 AC3).
func (l *liveRun) stamps() (heartbeatTS, progressTS string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hbTS, l.capTS
}
