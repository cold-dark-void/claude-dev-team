package chief

// The snapshot lane (SPEC-045 ### CDT-788 AC7, restored by ### CDT-789 AC6).
//
// The in-tree lane is synthetic-only. testdata/synthetic-journal.jsonl is a
// hand-written journal: 276 rows over 34 runs, every run id, timestamp,
// owner, pid, detail, and payload invented for this file
// (`cdt-789-synthetic-…`, `synth-owner-…`, `synthetic-session-1`). It carries
// the row kinds and edge cases the lane proves: untitled runs — no ticket.title
// row anywhere, the shape CDT-806 AC3 backfills — and a ticketless probe run,
// lease takeovers, multi-stint runs, halt/resume cycles, the
// parked workflow halt, the handshake halt, the operator's halt, a running row
// that goes quiet past its journaled stall bound, and the terminal completed
// and failed rows.
//
// No live run-journal data lands in the tree, in any form. The driver's
// live-data proof lane renders from a read-only snapshot of the node's journal
// kept OUTSIDE the repo (the orchestrator's scratchpad) and the renders are
// never committed — the driver's standing notice bans any copy of the node's
// run-journal data in the repo, text included. This lane reads nothing
// outside the repo tree: the fixture is its only input, and the engine it
// replays into is a fresh one in the test's temp dir (chief_test.go:newEngine).
//
// The fixture mirrors the journal's own write contract, so the rows replay
// through the engine's write path:
//
//   - seq is dense (1..276) and every side_effect outcome row names its
//     intent row's seq. The engine numbers its own rows, so the fixture's
//     counter has to be the dense one the replay reproduces.
//   - every side_effect intent row carries a unique idempotency key (AC3).
//
// A frozen fixture has no single clock that shows a clean inbox with live
// running work: R4's 7-day bound falls days after the newest halt, and each
// running row passes its own stall bound minutes after it. The lane therefore
// names the two clocks the fixture proves — the archive clock and the live
// clock — plus the quiet reading past the live clock.

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// snapshotFile is the committed synthetic fixture. It is the lane's only
// input, and it names no live run.
const snapshotFile = "testdata/synthetic-journal.jsonl"

// snapshotRow is one journal row of the fixture — the events table's columns,
// in the JSON-lines shape the lane reads.
type snapshotRow struct {
	Seq     int64           `json:"seq"`
	TS      string          `json:"ts"`
	RunID   string          `json:"run_id"`
	Kind    journal.Kind    `json:"kind"`
	Payload json.RawMessage `json:"payload"`
	Key     string          `json:"key"`
}

// loadSnapshot reads the committed fixture. The fixture is the lane's only
// input.
func loadSnapshot(t *testing.T) []snapshotRow {
	t.Helper()
	raw, err := os.ReadFile(snapshotFile)
	if err != nil {
		t.Fatalf("the snapshot fixture is unreadable: %v", err)
	}
	var rows []snapshotRow
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	// The side_effect rows are the wide ones; keep the token bound generous.
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for line := 0; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var row snapshotRow
		if err := json.Unmarshal([]byte(text), &row); err != nil {
			t.Fatalf("snapshot line %d is not a journal row: %v", line+1, err)
		}
		rows = append(rows, row)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("the snapshot fixture is truncated: %v", err)
	}
	if len(rows) == 0 {
		t.Fatal("the snapshot fixture carries no rows")
	}
	return rows
}

// replaySnapshot opens a fresh journal in the temp root and appends the
// fixture in seq order. The append is the engine's own write path: the
// fixture's rows carry unique idempotency keys, so a replay finds the row it
// already recorded.
func replaySnapshot(t *testing.T, rows []snapshotRow) *journal.Engine {
	t.Helper()
	eng := newEngine(t)
	for _, row := range rows {
		ev := journal.Event{
			TS: row.TS, RunID: row.RunID, Kind: row.Kind, Payload: row.Payload,
			IdempotencyKey: row.Key,
		}
		if _, err := eng.Append(context.Background(), ev); err != nil {
			t.Fatalf("replay seq %d (%s/%s): %v", row.Seq, row.RunID, row.Kind, err)
		}
	}
	return eng
}

// snapshotChief is the shipped chief over the replayed fixture, frozen at one
// clock. The record root is the temp dir, so the fold's store read answers
// nothing the developer's backlog carries.
func snapshotChief(t *testing.T, rows []snapshotRow, clock time.Time) *Chief {
	t.Helper()
	c := NewWithAdapter(replaySnapshot(t, rows),
		&hostadapter.Adapter{Agent: &fakeAgent{}},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}),
		WithNow(func() time.Time { return clock }))
	c.StartWait = 5 * time.Second
	return c
}

// newestPerRun is each run's newest journal timestamp.
func newestPerRun(rows []snapshotRow) map[string]string {
	newest := map[string]string{}
	for _, row := range rows {
		if newest[row.RunID] < row.TS {
			newest[row.RunID] = row.TS
		}
	}
	return newest
}

// newestTS is the fixture's newest event — the live clock.
func newestTS(rows []snapshotRow) string {
	newest := ""
	for _, ts := range newestPerRun(rows) {
		if ts > newest {
			newest = ts
		}
	}
	return newest
}

// mustClock parses one journal timestamp.
func mustClock(t *testing.T, ts string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		t.Fatalf("the fixture carries a timestamp the journal's own CHECK rejects (%q): %v", ts, err)
	}
	return at.UTC()
}

// needsOperatorIDs is the board's Needs-you set: the rows that still page the
// operator after R1–R4.
func needsOperatorIDs(t *testing.T, c *Chief) []string {
	t.Helper()
	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatalf("the board over the fixture: %v", err)
	}
	var out []string
	for _, rs := range runs {
		if rs.NeedsOperator {
			out = append(out, rs.RunID)
		}
	}
	sort.Strings(out)
	return out
}

// snapshotState is the pre-fold reading the tests name their bounds with: the
// replayed state of one run, and whether its halt is the operator's own.
type snapshotState struct {
	RunID        string
	State        string
	OperatorHalt bool
}

// snapshotStates replays the fixture and reports each run's replayed state and
// whether its halt is the operator's own. It is the journal's own reading,
// taken before the board's fold, so the clocks the tests name come from the
// rows and never from the fold's output.
func snapshotStates(t *testing.T, rows []snapshotRow) []snapshotState {
	t.Helper()
	eng := replaySnapshot(t, rows)
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.RunID] = true
	}
	var out []snapshotState
	for id := range seen {
		st, err := eng.RunState(context.Background(), id)
		if err != nil {
			t.Fatalf("state of %s: %v", id, err)
		}
		out = append(out, snapshotState{
			RunID: id, State: st.Name(),
			OperatorHalt: st.Halt != nil && st.Halt.Reason == journal.ReasonOperatorHalt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RunID < out[j].RunID })
	return out
}

// haltedStates is the fixture's halt census: every halted run, and the halts that
// ask (R5's Active set before R1, R2, and R4 clear anything).
func haltedStates(t *testing.T, rows []snapshotRow) (all []snapshotState, asked []string) {
	t.Helper()
	for _, st := range snapshotStates(t, rows) {
		if !strings.HasPrefix(st.State, "halted:") {
			continue
		}
		all = append(all, st)
		if !st.OperatorHalt {
			asked = append(asked, st.RunID)
		}
	}
	return all, asked
}

// archiveClock is the first serve instant past R4's 7 days for every halt the
// fixture carries, so the halted history is fully spent history.
func archiveClock(t *testing.T, rows []snapshotRow) time.Time {
	t.Helper()
	newest := newestPerRun(rows)
	halted, _ := haltedStates(t, rows)
	bound := time.Time{}
	for _, st := range halted {
		at := mustClock(t, newest[st.RunID]).Add(archiveAge)
		if at.After(bound) {
			bound = at
		}
	}
	if bound.IsZero() {
		t.Fatal("the fixture carries no halt: the archive clock has no bound")
	}
	return bound.Add(time.Second)
}

// The fixture is a whole journal shape: 34 runs, the row kinds the lane
// proves, and it is text. A committed `.db` is banned by the journal ignore
// rule (.gitignore) and the driver's notice bans any copy of the node's run
// journal in the tree, so the testdata tree carries no database at all and no
// live run id.
func TestTheSyntheticFixtureIsAWholeJournal(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatalf("the snapshot lane ships no testdata: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".db") || strings.HasSuffix(e.Name(), ".db-wal") {
			t.Errorf("testdata carries the database %s: the fixture is journal-free text (AC6)", e.Name())
		}
	}
	if !strings.HasSuffix(snapshotFile, ".jsonl") {
		t.Errorf("the fixture is %s: the committed snapshot is a text file", snapshotFile)
	}

	rows := loadSnapshot(t)
	runs := map[string]bool{}
	kinds := map[journal.Kind]int{}
	beats := map[string]int{}
	for _, row := range rows {
		runs[row.RunID] = true
		kinds[row.Kind]++
		if row.Kind == journal.KindHeartbeat {
			beats[row.RunID]++
		}
	}
	if len(runs) != 34 {
		t.Errorf("the fixture carries %d runs: the synthetic lane is written to the journal's 34-run shape", len(runs))
	}
	// Every run id is invented for this file: the lane names no live run, and
	// no row of the node's journal is in the tree (the driver's notice).
	for id := range runs {
		if !strings.HasPrefix(id, "cdt-789-synthetic-") {
			t.Errorf("the fixture carries the run %s: every in-tree run id is synthetic", id)
		}
	}
	// The fixture gives each run one beat: the row the archive clock and the
	// stall bound read. Two runs carry none, the ticketless probe and c-r2.
	for id, n := range beats {
		if n > 1 {
			t.Errorf("%s carries %d beats: the fixture gives the run one beat", id, n)
		}
	}
	if len(beats) != len(runs)-2 {
		t.Errorf("the fixture carries beats for %d of %d runs: only cdt-789-synthetic-probe and cdt-789-synthetic-c-r2 carry none",
			len(beats), len(runs))
	}
	if kinds[journal.KindRunHalted] < 30 {
		t.Errorf("the fixture carries %d halt rows: the lane's reading needs the halted history",
			kinds[journal.KindRunHalted])
	}
	if _, ok := runs["CDT-789"]; ok {
		t.Error("the fixture carries the in-flight ticket's own run: the lane replays invented runs only")
	}
	if newest := newestTS(rows); newest <= "2026-12-10" {
		t.Errorf("the fixture's newest event is %s: the synthetic journal runs past 2026-12-10", newest)
	}
	// The census the lane argues with: 30 of the 34 runs sit in a halt, and
	// the fixture replays through the engine's own write path (replaySnapshot).
	halted, asked := haltedStates(t, rows)
	if len(halted) != 30 {
		t.Errorf("the fixture has %d halted runs: the lane's census is the halted history of 34", len(halted))
	}
	if len(asked) != 13 {
		t.Errorf("the fixture has %d halts that ask: R5's set is the halts that are not the operator's own", len(asked))
	}
}

// The archive clock: the first serve instant past R4's 7 days for every halt in
// the fixture. There the halted history reads Needs you 0 — no halted row carries
// needs_operator, every halted row is archived, and the Needs-you set carries
// no halted row (the Board's card is that set).
func TestTheArchiveClockReadsNoHaltedRunAsNeedingYou(t *testing.T) {
	rows := loadSnapshot(t)
	archive := archiveClock(t, rows)

	c := snapshotChief(t, rows, archive)
	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatalf("the board over the fixture: %v", err)
	}
	halted, asked, cards := 0, []string{}, []string{}
	for _, rs := range runs {
		if !strings.HasPrefix(rs.State, "halted:") {
			continue
		}
		halted++
		if rs.NeedsOperator {
			asked = append(asked, rs.RunID)
		}
		if !rs.Archived {
			cards = append(cards, rs.RunID)
		}
	}
	if halted == 0 {
		t.Fatal("the fixture carries no halted row: the archive clock proves nothing")
	}
	if len(asked) != 0 {
		t.Errorf("at the archive clock %d halted rows carry needs_operator (%s): the halted history still pages",
			len(asked), strings.Join(asked, ", "))
	}
	if len(cards) != 0 {
		t.Errorf("at the archive clock %d halted rows are unarchived (%s): the 7 days are not spent",
			len(cards), strings.Join(cards, ", "))
	}
	// The Needs-you card carries no halted row: at this clock the card is the
	// fixture's one running row, read quiet past its stall bound.
	got := needsOperatorIDs(t, c)
	want := runningIDs(t, c)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("at the archive clock the Needs-you set is %s: the halted history is out, the live work is %s",
			strings.Join(got, ", "), strings.Join(want, ", "))
	}
}

// runningIDs is the board's set of rows the journal still calls running.
func runningIDs(t *testing.T, c *Chief) []string {
	t.Helper()
	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatalf("the board over the fixture: %v", err)
	}
	var out []string
	for _, rs := range runs {
		if rs.State == string(journal.StatusRunning) {
			out = append(out, rs.RunID)
		}
	}
	sort.Strings(out)
	return out
}

// The live clock — the fixture's newest event: the inbox is exactly the two
// unshipped handshake halts, cdt-789-synthetic-e and cdt-789-synthetic-f-r6,
// the halts whose tickets carry no completed attempt. The fold answers 2, not
// the 13 halts that ask and the 30 halted runs the census names, and every
// halt the operator chose is history.
func TestTheLiveClockInboxIsTheTwoUnshippedHandshakeHalts(t *testing.T) {
	rows := loadSnapshot(t)
	live := mustClock(t, newestTS(rows))

	c := snapshotChief(t, rows, live)
	got := needsOperatorIDs(t, c)
	want := []string{"cdt-789-synthetic-e", "cdt-789-synthetic-f-r6"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("at the live clock the inbox is %s: the fixture's unshipped handshake halts are %s",
			strings.Join(got, ", "), strings.Join(want, ", "))
	}

	// The census's scale, on the same fixture: 30 of the 34 runs sit in a halt
	// and 13 of those ask before R1–R4 clear them, so the fold answers 2, not
	// 13.
	halted, asked := haltedStates(t, rows)
	if len(halted) != 30 || len(asked) != 13 {
		t.Fatalf("the fixture's halt census is %d halted / %d asking: the lane reads 30 of 34 and 13 asking",
			len(halted), len(asked))
	}

	// Every halt the operator chose is history: no operator halt pages, on any
	// ticket, at any position in the attempt chain (R3, AC4).
	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatalf("the board over the fixture: %v", err)
	}
	stopped := 0
	for _, rs := range runs {
		if rs.Halt == nil || rs.Halt.Reason != journal.ReasonOperatorHalt {
			continue
		}
		stopped++
		if rs.NeedsOperator {
			t.Errorf("the operator's halt %s pages the operator at the live clock", rs.RunID)
		}
	}
	if stopped != 17 {
		t.Errorf("the fixture carries %d halts the operator chose: the census reads 17, so R3 clears 17", stopped)
	}
}

// Past the live clock the fixture's running row goes quiet: the stall bound the
// run_started row journaled (108 s) is spent by more than the stamp's arrival
// window, so the board flags it as the watchdog reading requires and the inbox
// holds it beside the two halts. A live chiefd reads the same rule on a live
// journal.
func TestTheRunningRowsGoQuietPastTheLiveClock(t *testing.T) {
	rows := loadSnapshot(t)
	live := mustClock(t, newestTS(rows))

	c := snapshotChief(t, rows, live.Add(109*time.Second+journal.StampResolution))
	checks, err := c.Checks(context.Background())
	if err != nil {
		t.Fatalf("the checks document over the fixture: %v", err)
	}
	running := 0
	for _, chk := range checks {
		if chk.State != string(journal.StatusRunning) {
			continue
		}
		running++
		if !chk.Stalled {
			t.Errorf("the running row %s is not flagged past the live clock: the stall bound is spent",
				chk.RunID)
		}
	}
	if running != 1 {
		t.Fatalf("the fixture carries %d running rows: the synthetic journal carries cdt-789-synthetic-live", running)
	}
	// The quiet run is live work: it pages the operator, and it joins the two
	// halts the live clock already holds.
	got := needsOperatorIDs(t, c)
	want := []string{"cdt-789-synthetic-e", "cdt-789-synthetic-f-r6", "cdt-789-synthetic-live"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("past the live clock the inbox is %s: the quiet run joins the two unshipped halts %s",
			strings.Join(got, ", "), strings.Join(want, ", "))
	}
}

// CDT-806 AC3/AC4: the lane carries the untitled-run shapes. Every fixture run
// is a run whose journal names no ticket.title row — the live shape this ticket
// fixes — so the board serves the key-alone reading for all of them, and the
// probe run names no ticket at all. The mirror record the plugin writes for a
// tracker ticket (skills/backlog/add.sh --linear-id, the SPEC-046 M8 read) is
// the lane's backfill input: plant one and the fold names that run from that
// serve on.
func TestTheSnapshotLaneCarriesTheUntitledRunShapes(t *testing.T) {
	rows := loadSnapshot(t)
	for _, row := range rows {
		var ef journal.Effect
		if json.Unmarshal(row.Payload, &ef) == nil && ef.Effect == journal.EffectTicketTitle {
			t.Fatalf("the fixture carries a ticket.title row at seq %d: the lane is the untitled shape",
				row.Seq)
		}
	}

	c := snapshotChief(t, rows, mustClock(t, newestTS(rows)))
	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatalf("the board over the fixture: %v", err)
	}
	if len(runs) != 34 {
		t.Fatalf("the board serves %d rows: the fixture is the 34-run shape", len(runs))
	}
	ticketed := 0
	for _, rs := range runs {
		if rs.Title != "" {
			t.Errorf("the board row %s serves title %q: the fixture names no title row", rs.RunID, rs.Title)
		}
		if rs.Ticket != "" {
			ticketed++
		}
	}
	if ticketed != 33 {
		t.Errorf("the board carries %d ticketed rows: 33 runs name a ticket, the probe run names none",
			ticketed)
	}

	// The mirror titles one run and only that run, and a second serve reads the
	// same title (the fold's append is keyed, so the first title stands).
	plantMirroredTicket(t, "shots-mirror", "cdt-789-synthetic-g01",
		"The snapshot lane titles its runs")
	for serve := 1; serve <= 2; serve++ {
		runs, err = c.Runs(context.Background())
		if err != nil {
			t.Fatalf("the board over the fixture (serve %d): %v", serve, err)
		}
		found, titled := false, 0
		for _, rs := range runs {
			if rs.RunID == "cdt-789-synthetic-g01" {
				found = true
				if rs.Title != "The snapshot lane titles its runs" {
					t.Errorf("serve %d: the mirrored run serves title %q, want the mirrored H1",
						serve, rs.Title)
				}
			}
			if rs.Title != "" {
				titled++
			}
		}
		if !found {
			t.Fatal("the board list omits cdt-789-synthetic-g01")
		}
		if titled != 1 {
			t.Errorf("serve %d: %d rows carry a title, want the mirrored run alone", serve, titled)
		}
	}
}
