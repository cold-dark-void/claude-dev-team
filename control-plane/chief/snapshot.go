package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The terminal-run snapshot store (SPEC-062 AC5).
//
// A run the journal closed is finished: its rows can never move again except
// for the `slot.release` row the queue's sweep appends, and journal.Replay
// refuses every other kind past a terminal state (ADR 0001's closed set). The
// 2026-12-21 box carried 48 such runs and replayed every one of them from its
// rows on each cold start.
//
// The store keeps one file per closed run under
// `$MROOT/.claude/runs/chief/readmodel/<run>.json`: the run's replayed state,
// the detail and caps folds, the lifecycle rows, and the seq of the newest row
// the snapshot was folded at. A snapshot is reused only while the run's newest
// journal seq equals the stored one, so a `slot.release` that lands after the
// close invalidates it and the run folds from its rows again. A missing,
// unreadable, or mismatched snapshot is no answer at all: the run is rebuilt
// from the full fold.
//
// This is a read-side record — record-ownership.md row 17, `control-plane-only`
// with `derived-rebuild`. It stores no fact the journal does not carry, and
// deleting the whole directory changes no answer, only the cost of the first
// one. No journal row is added, deleted, updated, or rewritten (ADR 0001); the
// event-kind set and `journal_meta('schema_version')` are untouched.

// snapshotRelDir is the store's directory under the record root, inside the
// git-ignored `.claude/runs/` block the Chief's other records live under
// (rows 15 and 16).
const snapshotRelDir = ".claude/runs/chief/readmodel"

// runSnapshot is one closed run's stored final rows.
type runSnapshot struct {
	// RunID is the run the snapshot describes; it must equal the file's key.
	RunID string `json:"run_id"`
	// Seq is the newest journal seq the snapshot folded: the validity condition.
	Seq int64 `json:"seq"`
	// State is the run's replayed state.
	State *journal.State `json:"state"`
	// Detail and Caps are the two folds the board row and the detail view read;
	// their fold states are unexported, so the snapshot carries them by field.
	Detail    snapshotDetail `json:"detail"`
	Caps      snapshotCaps   `json:"caps"`
	Lifecycle []LifecycleRow `json:"lifecycle,omitempty"`
	Completed int64          `json:"completed_seq,omitempty"`
}

// snapshotDetail is the stored detail fold: the host the start record names, the
// premise, the ticket title, and the host session id.
type snapshotDetail struct {
	Host      string `json:"host,omitempty"`
	Premise   string `json:"premise,omitempty"`
	Title     string `json:"title,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// snapshotCaps is the stored caps fold: the budget caps the run_started row
// journaled.
type snapshotCaps struct {
	Wallclock int64 `json:"wallclock_cap_s,omitempty"`
	Iteration int64 `json:"iteration_cap_s,omitempty"`
}

// snapshotOf projects one board entry onto its stored snapshot.
func snapshotOf(runID string, e *boardEntry) runSnapshot {
	return runSnapshot{
		RunID: runID,
		Seq:   e.st.LastSeq,
		State: e.st,
		Detail: snapshotDetail{
			Host:      string(e.detail.host),
			Premise:   e.detail.premise,
			Title:     e.detail.title,
			SessionID: e.detail.sessionID,
		},
		Caps:      snapshotCaps{Wallclock: e.caps.wallclockCapS, Iteration: e.caps.iterationCapS},
		Lifecycle: e.lifecycle,
		Completed: e.completedSeq,
	}
}

// entry is the snapshot's board entry: the stored answers, no fold and no decode.
func (s runSnapshot) entry() (*boardEntry, error) {
	if s.State == nil || s.RunID == "" {
		return nil, fmt.Errorf("chief: snapshot of %s carries no state", s.RunID)
	}
	return &boardEntry{
		st:           s.State,
		completedSeq: s.Completed,
		detail: detailState{host: hostadapter.Host(s.Detail.Host),
			premise: s.Detail.Premise, title: s.Detail.Title,
			sessionID: s.Detail.SessionID},
		caps:      capsState{wallclockCapS: s.Caps.Wallclock, iterationCapS: s.Caps.Iteration},
		lifecycle: append([]LifecycleRow(nil), s.Lifecycle...),
	}, nil
}

// snapshotDirFor is the store's directory under the record root.
func (c *Chief) snapshotDirFor() (string, error) {
	root, err := c.mroot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(snapshotRelDir)), nil
}

// snapshotPathFor is one run's snapshot path. A run id outside the safe shape
// names no file: the id is untrusted text the journal carries.
func (c *Chief) snapshotPathFor(runID string) (string, error) {
	if runID == "" || !ticketIDRE.MatchString(runID) {
		return "", fmt.Errorf("%w: %q is not a run id", ErrInvalid, runID)
	}
	dir, err := c.snapshotDirFor()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, runID+".json"), nil
}

// loadSnapshot reads one run's snapshot. Any failure — no file, a file that is
// not a snapshot, a snapshot of another run — answers false: the run folds from
// its rows, the read the store exists to avoid.
func (c *Chief) loadSnapshot(runID string) (runSnapshot, bool) {
	path, err := c.snapshotPathFor(runID)
	if err != nil {
		return runSnapshot{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return runSnapshot{}, false
	}
	var s runSnapshot
	if json.Unmarshal(raw, &s) != nil || s.RunID != runID || s.Seq <= 0 {
		return runSnapshot{}, false
	}
	return s, true
}

// storeSnapshot writes one run's snapshot through a temp file and a rename, so a
// reader never sees half a snapshot. It records the seq stored, so a terminal
// run is written once per seq and not once per serve. A failure is recorded as
// unstored: the next serve tries again, and until then the run answers from its
// rows exactly as it did before the store existed.
func (c *Chief) storeSnapshot(s runSnapshot) bool {
	path, err := c.snapshotPathFor(s.RunID)
	if err != nil {
		return false
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return false
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	tmp, err := os.CreateTemp(dir, ".write-*.json")
	if err != nil {
		return false
	}
	tmpName := tmp.Name()
	written := false
	defer func() {
		_ = tmp.Close()
		if !written {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		return false
	}
	if err := tmp.Close(); err != nil {
		return false
	}
	if err := os.Rename(tmpName, path); err != nil {
		return false
	}
	written = true
	c.rm.mu.Lock()
	if c.rm.snapshots == nil {
		c.rm.snapshots = map[string]int64{}
	}
	c.rm.snapshots[s.RunID] = s.Seq
	c.rm.mu.Unlock()
	return true
}

// snapshotStored reports whether the run's snapshot at seq is already on disk.
func (c *Chief) snapshotStored(runID string, seq int64) bool {
	c.rm.mu.Lock()
	defer c.rm.mu.Unlock()
	return c.rm.snapshots[runID] == seq
}

// runListing is the journal's run set as the index answers it: every run id in
// first-appearance order, and each run's newest seq. MIN(seq) and MAX(seq) over
// idx_events_run_seq are index walks — no event row is decoded, which is what
// lets a cold model ask the journal "which runs are there, and how deep is
// each" before it reads a single row (SPEC-062 AC5).
type runListing struct {
	ids  []string
	seqs map[string]int64
}

func (c *Chief) listRuns(ctx context.Context) (runListing, error) {
	out := runListing{seqs: map[string]int64{}}
	rows, err := c.eng.QueryContext(ctx,
		`SELECT run_id, MIN(seq), MAX(seq) FROM events GROUP BY run_id ORDER BY MIN(seq)`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id   string
			minS int64
			maxS int64
		)
		if err := rows.Scan(&id, &minS, &maxS); err != nil {
			return out, err
		}
		out.ids = append(out.ids, id)
		out.seqs[id] = maxS
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, nil
}

// buildFromSnapshots fills an empty board cache from the snapshot store
// (SPEC-062 AC5). The caller holds the cache's lock and has read the journal's
// seq high-water.
//
// Every run the store covers at its newest seq is served with no read of its
// rows. Every run it does not cover — an open run, a run the store has never
// seen, a run whose snapshot went stale — is folded from its own rows, and no
// other run's rows are decoded. The answer is false when the listing itself
// failed, which leaves the caller on the tail read the cache has always taken.
func (c *Chief) buildFromSnapshots(ctx context.Context, bc *boardCache, max int64) bool {
	list, err := c.listRuns(ctx)
	if err != nil {
		return false
	}
	bc.entries = map[string]*boardEntry{}
	for _, id := range list.ids {
		if s, ok := c.loadSnapshot(id); ok && s.Seq == list.seqs[id] && s.Seq <= max {
			if e, err := s.entry(); err == nil && e.st != nil && e.st.LastSeq == s.Seq {
				bc.entries[id] = e
				bc.order = append(bc.order, id)
				continue
			}
		}
		// Uncovered: fold this run from its own rows — the read the store
		// replaced for the runs it does cover, and for this one it has not.
		// Rows appended after the caller's high-water belong to the tail fold;
		// including them here would replay them again at the next refresh.
		events, err := c.eng.Events(ctx, id)
		if err != nil {
			bc.resetLocked()
			return false
		}
		for len(events) > 0 && events[len(events)-1].Seq > max {
			events = events[:len(events)-1]
		}
		if len(events) == 0 {
			continue
		}
		e, err := newBoardEntry(events)
		if err != nil {
			bc.resetLocked()
			return false
		}
		bc.entries[id] = e
		bc.order = append(bc.order, id)
	}
	bc.cursor = max
	return true
}

// compactTerminal stores the final rows of every terminal run the model carries
// that has no snapshot at its newest seq (SPEC-062 AC5). Halted, parked, and
// suspended runs are not terminal and keep replaying: a halt is a state the run
// leaves, not a close.
//
// The writes happen outside the cache's lock; the entries are the serve's own
// copies. A write that fails leaves the run unstored and it answers from its
// rows until a later serve stores it.
func (c *Chief) compactTerminal() {
	for _, s := range c.terminalSnapshots() {
		if c.snapshotStored(s.RunID, s.Seq) {
			continue
		}
		c.storeSnapshot(s)
	}
}

// terminalSnapshots projects the cache's closed runs onto their snapshots.
func (c *Chief) terminalSnapshots() []runSnapshot {
	bc := &c.board
	bc.mu.Lock()
	defer bc.mu.Unlock()
	var out []runSnapshot
	for _, id := range bc.order {
		e := bc.entries[id]
		if e == nil || e.st == nil || !e.st.IsTerminal() {
			continue
		}
		out = append(out, snapshotOf(id, e))
	}
	// A stable order keeps a serve's writes deterministic, which is what makes
	// the store's own test readable.
	sort.Slice(out, func(i, j int) bool { return out[i].RunID < out[j].RunID })
	return out
}
