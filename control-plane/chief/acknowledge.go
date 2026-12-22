package chief

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// ackRelPath is the Chief's acknowledgment record (SPEC-045 ### CDT-888 AC4):
// one line per failed correction the operator acknowledged in Chief, so a
// reading that stopped paging stays stopped across a restart. It lives under the
// git-ignored run-state tree .claude/runs/, beside the phone-channel record
// (row 15), and enters record-ownership.md as row 16 — control-plane-only,
// append-only-merge. Chiefd reads the record and is its only writer: no plugin
// Surface appends to it.
const ackRelPath = ".claude/runs/chief/acknowledged.jsonl"

// ackRecord is one line of the acknowledgment record: the pair the operator
// read, named by its run and the seq of its agent.steer intent row — the pair's
// identity, the same key the correction queue serves.
type ackRecord struct {
	RunID         string `json:"run_id"`
	CorrectionSeq int64  `json:"correction_seq"`
	TS            string `json:"ts"`
}

// ackKey names one acknowledged correction: the run and the pair's seq.
type ackKey struct {
	RunID string
	Seq   int64
}

// ackSet is one read's view of the record: every pair the operator acknowledged.
// A nil set acknowledges nothing, which is the shape a record the Chief cannot
// read takes — the smaller answer, so the reading fails toward paging (AC4).
type ackSet map[ackKey]bool

// has reports whether the set acknowledges one pair.
func (s ackSet) has(runID string, seq int64) bool {
	_, ok := s[ackKey{RunID: runID, Seq: seq}]
	return ok
}

// ackPath is the acknowledgment record's path under the record root.
func (c *Chief) ackPath() (string, error) {
	root, err := c.mroot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(ackRelPath)), nil
}

// ackedKeys reads the acknowledgment record. Every failure answers the smaller
// set: a missing record acknowledges nothing, a torn last line is the crash
// window the record's design tolerates, and a record that cannot be read at all
// acknowledges nothing — so a correction the Chief cannot prove acknowledged
// keeps paging (SPEC-045 ### CDT-888 AC4). One read serves one board read, so
// the record costs a board poll one file read (the ### CDT-822 AC2 cost law).
func (c *Chief) ackedKeys() ackSet {
	path, err := c.ackPath()
	if err != nil {
		return ackSet{}
	}
	set := c.readAckedKeys(path)
	if set == nil {
		return ackSet{}
	}
	return set
}

// readAckedKeys reads the record at path. A nil answer is the refusal — the
// record exists and cannot be read — which the memoized reader answers uncached
// so the next serve reads it again; a missing record is the empty set.
func (c *Chief) readAckedKeys(path string) ackSet {
	recs, err := readJSONL[ackRecord](path)
	if err != nil {
		return nil
	}
	out := ackSet{}
	for _, rec := range recs {
		out[ackKey{RunID: rec.RunID, Seq: rec.CorrectionSeq}] = true
	}
	return out
}

// appendAcks writes the record lines through the shared record writer: one open
// with O_APPEND, the whole batch built into one buffer and written once, so one
// correction that cannot be written leaves none of the batch appended. A failed
// write is the typed refusal the caller answers, and the corrections it names
// stay unacknowledged.
func (c *Chief) appendAcks(recs []ackRecord) error {
	path, err := c.ackPath()
	if err != nil {
		return err
	}
	if err := appendJSONL(path, recs); err != nil {
		return fmt.Errorf("%w: %v", ErrCantWriteAckRecord, err)
	}
	return nil
}

// Acknowledge is POST /v1/runs/{run}/acknowledge (SPEC-045 ### CDT-888 AC4): the
// run-level verb that acknowledges every currently failed, unacknowledged
// correction of one run and answers their seqs. The read that selects the pairs
// is the queue's own projection, served off the read model — the entry the board
// carries with its live liveness stamps overlaid (SPEC-062 AC3/AC4) — so the verb
// and the board agree on what stands: an open pair is queued and an injected pair
// is injected, and neither is a failed correction.
//
// A run with none stands answers no seqs and writes nothing. An unknown run
// answers the typed ErrUnknownRun. The journal is untouched — the verb writes
// its record line and no row, so the correction's state stays failed.
func (c *Chief) Acknowledge(ctx context.Context, runID string) ([]int64, error) {
	e, err := c.servedEntry(ctx, runID)
	if err != nil {
		return nil, err
	}
	st := c.liveOverlay(e.st)
	acked := c.ackedKeysMemoized()
	var out []int64
	var recs []ackRecord
	ts := journal.FormatTS(c.now())
	// The verb selects on state and the record alone: every failed,
	// unacknowledged correction of the run is acknowledged, including one the
	// run's progress has already cleared. The stamps ride the served replay so
	// the projection's `open` flag reads the same way it does on the board.
	for _, cr := range correctionReports(st, ackSet{}, st.ProgressTS, st.AttemptTS, "") {
		if cr.State != CorrectionFailed || acked.has(runID, cr.Seq) {
			continue
		}
		out = append(out, cr.Seq)
		recs = append(recs, ackRecord{RunID: runID, CorrectionSeq: cr.Seq, TS: ts})
	}
	if len(recs) == 0 {
		return nil, nil
	}
	if err := c.appendAcks(recs); err != nil {
		return nil, err
	}
	return out, nil
}
