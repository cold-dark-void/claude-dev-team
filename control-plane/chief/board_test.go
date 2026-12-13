package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
	"github.com/cold-dark-void/claude-dev-team/control-plane/spool"
)

// AC2: the board shows, per run, state, current phase, halt reason, retry
// budget, queue position, node, and runner type — every field from journal,
// queue, spool, and node state, never prose. A waiting runner ranks in the
// queue; a held one does not. The node column is the replayed owner — the
// node agent that holds the run.
func TestBoardCarriesStatePhaseHaltBudgetQueueNodeAndRunner(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "board-run"},
		&fakeModels{}, &fakePhone{})

	// The C3 phase-event read: the fixture spool the fold rides — the
	// default spool of the fixture root, the C3 contract's own path.
	sp, err := spool.OpenDefault()
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range []spool.Record{
		{RunID: "board-run", Phase: "claim", Kind: spool.KindStart},
		{RunID: "board-run", Phase: "claim", Kind: spool.KindEnd},
		{RunID: "board-run", Phase: "plan", Kind: spool.KindStart},
	} {
		if _, _, err := sp.Emit(spool.Record{
			TS: "2026-11-18T12:00:00Z", RunID: rec.RunID,
			Phase: rec.Phase, Kind: rec.Kind,
		}); err != nil {
			t.Fatalf("spool %s/%s: %v", rec.Phase, rec.Kind, err)
		}
	}

	// A run on a capped model: one held slot, then a waiter. The cap comes
	// from the Model map's local layer (SPEC-037 M11), the C5 chain.
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	writeModelMap(t, mroot, `{"version":1,"concurrency":2,"model_slots":{"sonnet":1}}`)
	m1 := run.New(eng, "board-run")
	token1, err := m1.Claim(context.Background(), "node-agent-1", "board-run", "debug", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m1.Start(context.Background(), "node-agent-1", token1, "sonnet"); err != nil {
		t.Fatal(err)
	}
	granted, err := c.Queue.Grant(context.Background(), "node-agent-1", token1,
		queue.Request{RunID: "board-run", Runner: "node-agent-1", Model: "sonnet", Host: "grok"})
	if err != nil || !granted {
		t.Fatalf("grant: granted=%v err=%v", granted, err)
	}
	m2 := run.New(eng, "board-run-2")
	token2, err := m2.Claim(context.Background(), "node-agent-2", "T", "debug", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Start(context.Background(), "node-agent-2", token2, "sonnet"); err != nil {
		t.Fatal(err)
	}
	granted, err = c.Queue.Grant(context.Background(), "node-agent-2", token2,
		queue.Request{RunID: "board-run-2", Runner: "node-agent-2", Model: "sonnet", Host: "grok"})
	if err != nil || granted {
		t.Fatalf("overflow grant: granted=%v err=%v, want a wait", granted, err)
	}

	// A halt row: the reason and the remaining retry budget land on the
	// board from the C2 halt row.
	if err := m2.Halt(context.Background(), "node-agent-2", token2,
		run.ReasonStalled, "no heartbeat for 1s"); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	var doc struct {
		Runs []RunStatus `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]RunStatus{}
	for _, rs := range doc.Runs {
		byID[rs.RunID] = rs
	}

	helping := byID["board-run"]
	if helping.State != "running" || helping.Phase != "plan" || helping.Owner != "node-agent-1" ||
		helping.RunnerType != "native" || helping.Slot != queue.SlotHeld ||
		helping.QueuePosition != 0 {
		t.Errorf("board-run = %+v, want running in plan on node-agent-1, held, native, no queue", helping)
	}
	waiting := byID["board-run-2"]
	if waiting.State != "halted:stalled" || waiting.Halt == nil ||
		waiting.Halt.Reason != "stalled" ||
		waiting.Halt.Budget != run.RetryBudgets["stalled"] ||
		waiting.Halt.Remaining != waiting.Halt.Budget ||
		waiting.QueuePosition != 1 || waiting.Owner != "node-agent-2" {
		t.Errorf("board-run-2 = %+v (halt %+v), want halted:stalled at queue position 1 with the budget",
			waiting, waiting.Halt)
	}
	// No phase event for the second run: the fold fails closed to an empty
	// phase, and the state still says where the machine is.
	if waiting.Phase != "" {
		t.Errorf("phase = %q, want empty without a phase event", waiting.Phase)
	}
}

// CDT-721-C5 AC3: the served board payload names the spawn-slot wait. A
// limit-blocked run carries the waiting marker — slot "waiting" and
// slot_host naming the host the refused grant named — and an admitted run
// carries slot "held" with no slot_host at all. The assertions run on the
// served document (the JSON contract the page reads), never the Go struct.
func TestTheBoardPayloadNamesTheWaitingSpawnSlot(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "slot-run"},
		&fakeModels{}, &fakePhone{})

	// One concurrent run on grok (the Model map's local layer, SPEC-037
	// M11): the first grant is admitted, the second is the C4 wait.
	mroot, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	writeModelMap(t, mroot, `{"version":1,"concurrency":2,"host_run_limit":{"grok":1}}`)
	m1 := run.New(eng, "slot-run")
	token1, err := m1.Claim(context.Background(), "node-agent-1", "slot-run", "debug", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m1.Start(context.Background(), "node-agent-1", token1, "sonnet"); err != nil {
		t.Fatal(err)
	}
	granted, err := c.Queue.Grant(context.Background(), "node-agent-1", token1,
		queue.Request{RunID: "slot-run", Runner: "node-agent-1", Model: "sonnet", Host: "grok"})
	if err != nil || !granted {
		t.Fatalf("grant: granted=%v err=%v", granted, err)
	}
	m2 := run.New(eng, "slot-run-2")
	token2, err := m2.Claim(context.Background(), "node-agent-2", "T", "debug", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Start(context.Background(), "node-agent-2", token2, "sonnet"); err != nil {
		t.Fatal(err)
	}
	granted, err = c.Queue.Grant(context.Background(), "node-agent-2", token2,
		queue.Request{RunID: "slot-run-2", Runner: "node-agent-2", Model: "sonnet", Host: "grok"})
	if err != nil || granted {
		t.Fatalf("overflow grant: granted=%v err=%v, want a wait", granted, err)
	}

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	raw := get(t, srv, "/v1/runs")
	var doc struct {
		Runs []RunStatus `json:"runs"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]RunStatus{}
	for _, rs := range doc.Runs {
		byID[rs.RunID] = rs
	}

	// The limit-blocked run: its journal state is running (C4 AC2 — it
	// keeps its claim and start rows), so the payload marker is the page's
	// only waiting fact: slot "waiting" with the refused grant's host.
	waiting := byID["slot-run-2"]
	if waiting.State != "running" {
		t.Errorf("slot-run-2 state = %q, want running: a limit-blocked run keeps its claim and start rows",
			waiting.State)
	}
	if waiting.Slot != queue.SlotWaiting || waiting.SlotHost != "grok" {
		t.Errorf("slot-run-2 = slot %q slot_host %q, want the waiting marker on grok",
			waiting.Slot, waiting.SlotHost)
	}
	// The admitted run: a held slot and no host marker — the marker is
	// the wait, never the admission.
	admitted := byID["slot-run"]
	if admitted.Slot != queue.SlotHeld || admitted.SlotHost != "" {
		t.Errorf("slot-run = slot %q slot_host %q, want held with no host marker",
			admitted.Slot, admitted.SlotHost)
	}
	var rows struct {
		Runs []map[string]json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows.Runs {
		if string(row["run_id"]) != `"slot-run"` {
			continue
		}
		found = true
		if _, present := row["slot_host"]; present {
			t.Errorf("the admitted run's served row carries a slot_host key: the marker is waiting-only")
		}
	}
	if !found {
		t.Error("the served document carries no slot-run row")
	}
}

// AC11: a taken-over run reads running on the board with the halt cell
// clear, with no operator action. The run needs no board special case — the
// cell is the replayed state and the takeover's resume clears the halt. The
// halt record stays readable: the cell is the now, the halt rows are the
// history, and the takeover lease at token+1 is the trail that proves it.
func TestBoardShowsATakenOverRunRunningWithTheHaltCellClear(t *testing.T) {
	_ = captureTakeoverLog(t)
	eng := newEngine(t)
	// The two shapes the scan takes over: the watchdog halt (the resume
	// path, whose halt cell must clear) and the stale lease (no halt row).
	seedTakeoverStalled(t, eng, "r-stalled", takeoverOwner, "claude")
	seedTakeoverRunning(t, eng, "r-stale", takeoverOwner, "grok")

	clock := takeoverClock(30 * time.Second)
	c := newTakeoverChief(t, eng, &takeoverAgent{now: clock}, &fakePhone{})
	c.Now = clock
	rep, err := c.TakeoverScan(context.Background())
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != "r-stalled,r-stale" {
		t.Fatalf("taken = %v, want both selected runs (%s)", got, joinReport(rep))
	}

	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	var doc struct {
		Runs []RunStatus `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]RunStatus{}
	for _, rs := range doc.Runs {
		byID[rs.RunID] = rs
	}
	owner := takeoverOwnerOf()
	for _, id := range []string{"r-stalled", "r-stale"} {
		rs := byID[id]
		if rs.State != "running" || rs.Halt != nil || rs.Owner != owner || rs.Stint != 1 {
			t.Errorf("%s board row = %+v, want running with a clear halt cell on %q at stint 1",
				id, rs, owner)
		}
	}

	// The stalled run's halt row stays in the record the halts surface
	// reads — the board cell clears, the history does not vanish.
	halts, err := c.Halts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(halts) != 1 || halts[0].RunID != "r-stalled" ||
		halts[0].Reason != run.ReasonStalled {
		t.Errorf("halts = %+v, want r-stalled's stalled halt row", halts)
	}

	// M11's proof: the takeover lease at token+1, reason takeover.
	for _, id := range []string{"r-stalled", "r-stale"} {
		row := leaseAcquired(t, eng, id)
		if row.Reason != "takeover" || row.Token != 2 || row.Owner != owner {
			t.Errorf("%s lease_acquired = %+v, want reason takeover at token 2 on %q",
				id, row, owner)
		}
	}
}

// AC3: the lifecycle graph serves from the committed graph JSON through
// control-plane/lifecycle — the same file the loader validates, never a
// second copy of it.
func TestGraphEndpointServesTheLifecycleJSON(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	raw := get(t, srv, "/v1/graph")
	var g struct {
		Graph         string `json:"graph"`
		SchemaVersion string `json:"schema_version"`
		Vertices      []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"vertices"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatalf("graph = %s: %v", raw, err)
	}
	if g.Graph != "control-plane-lifecycle" || g.SchemaVersion != "1" {
		t.Errorf("graph identity = %s/%s, want control-plane-lifecycle/1", g.Graph, g.SchemaVersion)
	}
	var phases, states int
	for _, v := range g.Vertices {
		switch v.Kind {
		case "workflow-phase":
			phases++
		case "run-state":
			states++
		}
	}
	// 12 run-states: claimed, running, the eight named halts (incl.
	// handshake_failed, CDT-679, premise_undelivered, CDT-671, and
	// workflow_halt, CDT-690), completed, failed.
	if phases != 7 || states != 12 {
		t.Errorf("vertices = %d phases, %d states, want 7 and 12", phases, states)
	}
}

// writeModelMap plants the Model map's local layer in the fixture root —
// the C5 caps chain, local layer first.
func writeModelMap(t *testing.T, dir, doc string) {
	t.Helper()
	dirPath := filepath.Join(dir, ".claude", "dev-team")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirPath, "models.local.json"),
		[]byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
}

// AC5: every existing Surface still works standalone in a terminal — one
// check per Surface. The check is hermetic: the Surface's own plugin file
// exists at the checkout, still names its frontmatter (it is a terminal
// command/skill on its own), and the Chief's route names that same file —
// the UI added no copy of any Surface and no endpoint of its own.
func TestSurfacesStillWorkStandaloneInTheTerminal(t *testing.T) {
	// The checkout root: two levels above the package directory.
	root := "../.."

	// The closed route-kind set, in AC order (SPEC-045 M9 widened it to
	// four kinds).
	kinds := []struct {
		kind    string
		surface string
		path    string
	}{
		{"defect", "debug", "skills/debug/SKILL.md"},
		{"idea", "brainstorm", "skills/brainstorm/SKILL.md"},
		{"epic", "epic", "skills/epic/SKILL.md"},
		{"ticket", "orchestrate", "skills/orchestrate/SKILL.md"},
	}
	var listed []string
	for _, tc := range kinds {
		listed = append(listed, tc.kind)
		t.Run(tc.surface, func(t *testing.T) {
			// The Surface is a real plugin file that works in a terminal.
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(tc.path)))
			if err != nil {
				t.Fatalf("the %s Surface is not at %s: %v", tc.surface, tc.path, err)
			}
			text := string(raw)
			if !strings.HasPrefix(text, "---\n") ||
				!strings.Contains(text, "name:") || !strings.Contains(text, "description:") {
				t.Errorf("%s carries no Surface frontmatter", tc.path)
			}

			// The Chief routes to that file by name — no copy of the
			// Surface behind the UI.
			surface, ok := SurfaceFor(tc.kind)
			if !ok || surface.Name != tc.surface || surface.Path != tc.path {
				t.Errorf("SurfaceFor(%q) = %+v, want the standalone Surface at %s",
					tc.kind, surface, tc.path)
			}
		})
	}

	// The table is the closed set: no kind routes without a standalone
	// Surface and none exists here that the Chief cannot route to.
	if strings.Join(RouteKinds, " ") != strings.Join(listed, " ") {
		t.Errorf("RouteKinds = %v, want the closed set %v", RouteKinds, listed)
	}
}

// --- CDT-788: the board shows live work (SPEC-045 ### CDT-788) ----------
//
// The live-work rules (R1–R5) are the server's, computed once on the served
// board payload: `superseded_by` (R1), `resolved_by` (R2), `archived` (R4),
// and `needs_operator` (R3, R5). Every assertion below runs on the served
// document — the JSON contract the page reads — because the page must fold
// these fields and never reimplement the rules.

// seedLiveWorkRun drives one run from claim to one named end on the ticket
// the run belongs to. end is "halted", "completed", "failed", or "running";
// reason names the halt or the failure. clock, when set, is the machine's
// clock, so a fixture stamps its journal rows in the past (AC5).
func seedLiveWorkRun(t *testing.T, eng *journal.Engine, runID, ticket, end, reason string,
	clock func() time.Time) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	if clock != nil {
		m.Now = clock
	}
	token, err := m.Claim(ctx, "node-agent-1", ticket, "debug", "sonnet")
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, "node-agent-1", token, "sonnet"); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	switch end {
	case "halted":
		if err := m.Halt(ctx, "node-agent-1", token, reason, "the test halt"); err != nil {
			t.Fatalf("halt %s: %v", runID, err)
		}
	case "completed":
		if err := m.Complete(ctx, "node-agent-1", token, map[string]string{"sha": "deadbeef"}, nil); err != nil {
			t.Fatalf("complete %s: %v", runID, err)
		}
	case "failed":
		if err := m.Fail(ctx, "node-agent-1", token, reason); err != nil {
			t.Fatalf("fail %s: %v", runID, err)
		}
	case "running":
	default:
		t.Fatalf("seed %s: unknown end %q", runID, end)
	}
}

// servedRuns serves GET /v1/runs through the shipped handler and keys the
// rows by run id. The decode is the served shape, so a field the payload
// omits reads as its zero value.
func servedRuns(t *testing.T, c *Chief) map[string]RunStatus {
	t.Helper()
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	var doc struct {
		Runs []RunStatus `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	byID := map[string]RunStatus{}
	for _, rs := range doc.Runs {
		byID[rs.RunID] = rs
	}
	return byID
}

// servedRunsRaw serves the same document as the untyped rows, so a test can
// name the keys the payload carries — an omitted field has no key at all.
func servedRunsRaw(t *testing.T, c *Chief) []map[string]json.RawMessage {
	t.Helper()
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	var doc struct {
		Runs []map[string]json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Runs
}

// jsonKey reads one string key off an untyped served row.
func jsonKey(t *testing.T, row map[string]json.RawMessage, key string) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(row[key], &s); err != nil {
		t.Fatalf("row key %q: %v", key, err)
	}
	return s
}

// AC1, AC2, AC3 (R1, R2): a ticket of six halted attempts and one later
// completed attempt folds under the newest attempt, and the completion
// resolves every older halt. The halted rows keep their state in the payload
// — the fold adds flags, it rewrites nothing.
func TestTheBoardFoldsATicketsAttemptsUnderTheNewestAttempt(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	// Six halted attempts (the plain slug is attempt 1), then the seventh
	// attempt, journaled after them all, ships the ticket.
	for _, id := range []string{"fold-run", "fold-run-r2", "fold-run-r3",
		"fold-run-r4", "fold-run-r5", "fold-run-r6"} {
		seedLiveWorkRun(t, eng, id, "fold-run", "halted", run.ReasonStalled, nil)
	}
	seedLiveWorkRun(t, eng, "fold-run-r7", "fold-run", "completed", "", nil)

	byID := servedRuns(t, c)
	if len(byID) != 7 {
		t.Fatalf("served %d rows, want all 7 attempts of the ticket", len(byID))
	}
	newest := byID["fold-run-r7"]
	if newest.State != "completed" || newest.SupersededBy != "" ||
		newest.ResolvedBy != "" || newest.NeedsOperator {
		t.Errorf("newest attempt = %+v, want completed with no fold flags", newest)
	}
	for _, id := range []string{"fold-run", "fold-run-r2", "fold-run-r3",
		"fold-run-r4", "fold-run-r5", "fold-run-r6"} {
		rs := byID[id]
		if rs.State != "halted:stalled" || rs.Halt == nil {
			t.Errorf("%s = %s, want the halted state kept: the fold is derived", id, rs.State)
		}
		if rs.SupersededBy != "fold-run-r7" {
			t.Errorf("%s superseded_by = %q, want fold-run-r7 (R1: the newest attempt is r7)",
				id, rs.SupersededBy)
		}
		if rs.ResolvedBy != "fold-run-r7" {
			t.Errorf("%s resolved_by = %q, want fold-run-r7 (R2: the completed attempt resolves it)",
				id, rs.ResolvedBy)
		}
		if rs.NeedsOperator {
			t.Errorf("%s needs_operator = true, want false: a resolved halt asks nothing", id)
		}
	}

	// The flags are served: the newest row carries no superseded_by key at
	// all, and an older row names the run that superseded it.
	raw := servedRunsRaw(t, c)
	for _, row := range raw {
		id := jsonKey(t, row, "run_id")
		_, hasSuperseded := row["superseded_by"]
		if want := id != "fold-run-r7"; hasSuperseded != want {
			t.Errorf("%s served superseded_by present=%v, want %v", id, hasSuperseded, want)
		}
	}
}

// AC1, AC6 (Q1, Q2): a failed run is terminal history. It never carries
// needs_operator, and a later failed attempt resolves nothing — R2's scope
// is run_completed alone.
func TestAFailedRunNeverNeedsTheOperatorAndResolvesNothing(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	seedLiveWorkRun(t, eng, "fail-run", "fail-run", "halted", run.ReasonStalled, nil)
	seedLiveWorkRun(t, eng, "fail-run-r2", "fail-run", "halted", run.ReasonWorkflowHalt, nil)
	seedLiveWorkRun(t, eng, "fail-run-r3", "fail-run", "failed", run.ReasonBudgetExhausted, nil)

	byID := servedRuns(t, c)
	failed := byID["fail-run-r3"]
	if failed.State != "failed" {
		t.Fatalf("fail-run-r3 state = %q, want failed", failed.State)
	}
	if failed.NeedsOperator {
		t.Error("the failed row carries needs_operator: a failed run is terminal history")
	}
	if failed.SupersededBy != "" || failed.ResolvedBy != "" || failed.Archived {
		t.Errorf("the failed row carries fold flags: %+v", failed)
	}
	// The two halts the failure follows stay unresolved: R2's scope is
	// run_completed alone (Step-5 ruling Q1), so neither names a resolver.
	for _, id := range []string{"fail-run", "fail-run-r2"} {
		rs := byID[id]
		if rs.ResolvedBy != "" {
			t.Errorf("%s resolved_by = %q, want empty: a later run_failed does not resolve (Q1)",
				id, rs.ResolvedBy)
		}
		if rs.SupersededBy != "fail-run-r3" {
			t.Errorf("%s superseded_by = %q, want fail-run-r3", id, rs.SupersededBy)
		}
		if rs.NeedsOperator {
			t.Errorf("%s needs_operator = true, want false: R1 gives the ticket to its newest attempt", id)
		}
	}
}

// AC4 (R3): the run the operator stopped is Done-side history. It never
// carries needs_operator, whatever its position in the ticket's chain, and
// it stays on the payload as a row.
func TestARunTheOperatorStoppedNeverNeedsTheOperator(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	seedLiveWorkRun(t, eng, "stop-run", "stop-run", "halted", run.ReasonStalled, nil)
	seedLiveWorkRun(t, eng, "stop-run-r2", "stop-run", "halted", run.ReasonOperatorHalt, nil)
	seedLiveWorkRun(t, eng, "stop-alone", "stop-alone", "halted", run.ReasonOperatorHalt, nil)

	byID := servedRuns(t, c)
	for _, id := range []string{"stop-run-r2", "stop-alone"} {
		rs := byID[id]
		if rs.State != "halted:operator_halt" {
			t.Fatalf("%s state = %q, want halted:operator_halt", id, rs.State)
		}
		if rs.NeedsOperator {
			t.Errorf("%s needs_operator = true, want false: a halt you chose is history (R3)", id)
		}
		if rs.Archived {
			t.Errorf("%s archived = true at seed time", id)
		}
	}
	if byID["stop-run-r2"].SupersededBy != "" {
		t.Error("stop-run-r2 is the newest attempt and reads superseded")
	}
	if byID["stop-run"].NeedsOperator {
		t.Error("stop-run needs_operator = true, want false: an older attempt is superseded (R1)")
	}
	if byID["stop-run"].SupersededBy != "stop-run-r2" {
		t.Errorf("stop-run superseded_by = %q, want stop-run-r2", byID["stop-run"].SupersededBy)
	}
}

// AC1, AC5 (R4, R5): the 7-day archive clock reads the journal's own
// timestamps at serve time through the injected clock. The same journal is
// live work one day after the halt and archived history eight days after it,
// and a running run whose watchdog reading says the session went quiet is
// the row that needs the operator.
func TestAHaltIdleForSevenDaysArchivesOnTheServedBoard(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	seedLiveWorkRun(t, eng, "idle-run", "idle-run", "halted", run.ReasonStalled, nil)
	seedLiveWorkRun(t, eng, "live-run", "live-run", "running", "", nil)

	base := time.Now().UTC()
	c.Now = func() time.Time { return base.Add(24 * time.Hour) }
	byID := servedRuns(t, c)
	idle := byID["idle-run"]
	if idle.Archived {
		t.Errorf("idle-run archived one day after the halt, want live work (R4 is 7 days)")
	}
	if !idle.NeedsOperator {
		t.Error("idle-run needs_operator = false one day after a stalled halt, want true")
	}
	// The running run's stall reading (DEVTEAM_STALL_LIMIT=1, one day of
	// quiet) is the server's needs-operator fold, not a page rule (AC1).
	if live := byID["live-run"]; !live.NeedsOperator {
		t.Errorf("live-run = %+v, want needs_operator: the watchdog reading says it went quiet", live)
	}

	c.Now = func() time.Time { return base.Add(8 * 24 * time.Hour) }
	byID = servedRuns(t, c)
	idle = byID["idle-run"]
	if !idle.Archived {
		t.Errorf("idle-run archived = false eight days after the halt, want true (R4)")
	}
	if idle.NeedsOperator {
		t.Error("idle-run needs_operator = true after it archived, want false")
	}
	if idle.State != "halted:stalled" {
		t.Errorf("idle-run state = %q, want the halted state kept in the journal reading", idle.State)
	}
}

// AC1 (SPEC-045 ### CDT-809): the fold's backfill widens to the ticket's newest
// titled attempt. An attempt the journal leaves untitled reads the newest title
// its own ticket carries — outranking the store's H1, which stays the fallback
// only when the ticket names no titled attempt.
func TestAnUntitledAttemptBackfillsFromTheNewestTitledAttempt(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	seedAttemptRun(t, eng, "wide-run", "wide-run", "The first attempt's title", "completed")
	seedAttemptRun(t, eng, "wide-run-r2", "wide-run", "The newest titled attempt", "completed")
	seedAttemptRun(t, eng, "wide-run-r3", "wide-run", "", "")
	plantTicketH1(t, "wide-run", "", "The store H1 the attempt outranks")

	board, detail := servedTitle(t, c, "wide-run-r3")
	if board != "The newest titled attempt" {
		t.Errorf("the board row title = %q, want the ticket's newest titled attempt", board)
	}
	if detail != "The newest titled attempt" {
		t.Errorf("the detail title = %q, want the ticket's newest titled attempt", detail)
	}
	rows := titleRows(t, eng, "wide-run-r3")
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows = %d, want the fold's one row", len(rows))
	}
	if want := "ticket.title:wide-run-r3"; rows[0].IdempotencyKey != want {
		t.Errorf("the row's key = %q, want %q", rows[0].IdempotencyKey, want)
	}

	// The store read stays the fallback: a ticket no attempt titled serves the
	// store's H1 (CDT-806 AC3 unchanged).
	seedAttemptRun(t, eng, "wide-solo", "wide-solo", "", "")
	plantTicketH1(t, "wide-solo", "", "The store H1 is the fallback")
	if board, _ := servedTitle(t, c, "wide-solo"); board != "The store H1 is the fallback" {
		t.Errorf("the untitled ticket's board title = %q, want the store read's fallback", board)
	}
}

// plantTicketStatus writes one backlog item whose **Status** line carries the
// words it names, in the shape skills/backlog/close.sh leaves behind (SPEC-045
// ### CDT-806 AC3). It returns the slug, which is the item's id. The shipped
// reading reads no store item (SPEC-044 ### CDT-812 AC3), so this helper proves
// the store stays inert.
func plantTicketStatus(t *testing.T, slug, status string) string {
	t.Helper()
	return plantTicketItem(t, slug, "", slug, status)
}

// AC2 (SPEC-045 ### CDT-809): a shipped ticket leaves Needs you. The halt whose
// ticket carries the ship card and the master fold joins the R2/R4 Done-side
// fold — the state row, the halt, and the journal are untouched, and
// needs_operator is false. A ticket with no ship card, a ticket with no master
// commit, and a ledger the read cannot open all leave the halt where the
// journal puts it.
func TestAShippedTicketLeavesNeedsYou(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	masterRepoWithFolds(t, foldSubject("ship-run"), foldSubject("fixed-run"),
		foldSubject("half-run"))

	seedLiveWorkRun(t, eng, "ship-run", "ship-run", "halted", run.ReasonWorkflowHalt, nil)
	plantShipCard(t, "ship-run", "ship-choice", "merge")
	seedLiveWorkRun(t, eng, "fixed-run", "fixed-run", "halted", run.ReasonStalled, nil)
	plantShipCard(t, "fixed-run", "ship-choice", "proceed")
	seedLiveWorkRun(t, eng, "open-run", "open-run", "halted", run.ReasonStalled, nil)
	// The half-signal: the master fold landed and no ship card did. One signal
	// is not the shipped reading, so the halt keeps the reading the journal gives it.
	seedLiveWorkRun(t, eng, "half-run", "half-run", "halted", run.ReasonStalled, nil)
	// The unreadable ledger: a path the read cannot open where the ticket's
	// ledger would be. The fold reads no card, so the halt stays put.
	seedLiveWorkRun(t, eng, "badledger-run", "badledger-run", "halted", run.ReasonStalled, nil)
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "autopilot")
	if err := os.MkdirAll(filepath.Join(dir, "badledger-run.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}

	byID := servedRuns(t, c)
	for _, tc := range []struct {
		id    string
		state string
		needs bool
	}{
		{"ship-run", "halted:workflow_halt", false},
		{"fixed-run", "halted:stalled", false},
		{"open-run", "halted:stalled", true},
		{"half-run", "halted:stalled", true},
		{"badledger-run", "halted:stalled", true},
	} {
		rs := byID[tc.id]
		if rs.State != tc.state {
			t.Errorf("%s state = %q, want %q: the fold moves no journal row",
				tc.id, rs.State, tc.state)
		}
		if rs.NeedsOperator != tc.needs {
			t.Errorf("%s needs_operator = %v, want %v (AC2)", tc.id, rs.NeedsOperator, tc.needs)
		}
		if rs.ResolvedBy != "" || rs.SupersededBy != "" || rs.Archived {
			t.Errorf("%s carries a R1/R2/R4 fold flag: %+v — the shipped reading is its own",
				tc.id, rs)
		}
	}
}

// AC2 (SPEC-045 ### CDT-809): the R2 reading is unchanged — a later
// run_completed attempt still resolves the halts it follows, whatever the
// ticket's store item says. The store item is inert for the shipped reading
// (SPEC-044 ### CDT-812 AC3), so this row proves the store read stays the
// title's alone.
func TestAShippedStoreItemLeavesTheR2ReadingUnchanged(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	seedLiveWorkRun(t, eng, "r2-run", "r2-run", "halted", run.ReasonStalled, nil)
	seedLiveWorkRun(t, eng, "r2-run-r2", "r2-run", "completed", "", nil)
	plantTicketStatus(t, "r2-run", "COMPLETED")

	byID := servedRuns(t, c)
	halt := byID["r2-run"]
	if halt.ResolvedBy != "r2-run-r2" {
		t.Errorf("the halted attempt resolved_by = %q, want r2-run-r2 (R2 unchanged)",
			halt.ResolvedBy)
	}
	if halt.NeedsOperator {
		t.Error("the resolved halt needs the operator")
	}
}

// AC3 (SPEC-044 ### CDT-812): the operator's Stop on a ticket that shipped
// serves the shipped reading. The journal row stays run_halted with reason
// operator_halt — the record is not rewritten — and the served state keeps
// saying so; the row carries the shipped flag so the page words the run Shipped
// beside the Completed icon. The reading is AC1's own signal: a ship-choice card
// with a ship verdict in the ticket's ledger and a commit that names the ticket
// on master. An operator stop with no ship card, one with no master commit, a
// halt the operator did not choose, a closed store item with neither signal, and
// a run the journal already closed all serve no shipped flag — the reading is
// the operator halt on a ticket that shipped, and nothing wider.
func TestTheStopAfterAShipServesTheShippedReading(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	masterRepoWithFolds(t, foldSubject("ship-stop"), foldSubject("gate-ship"),
		foldSubject("nocard-stop"), foldSubject("done-run"))

	seedLiveWorkRun(t, eng, "ship-stop", "ship-stop", "halted", run.ReasonOperatorHalt, nil)
	plantShipCard(t, "ship-stop", "ship-choice", "merge")
	seedLiveWorkRun(t, eng, "open-stop", "open-stop", "halted", run.ReasonOperatorHalt, nil)
	seedLiveWorkRun(t, eng, "gate-ship", "gate-ship", "halted", run.ReasonWorkflowHalt, nil)
	plantShipCard(t, "gate-ship", "ship-choice", "proceed")
	// The master fold alone is no ship: the card is the operator's verdict.
	seedLiveWorkRun(t, eng, "nocard-stop", "nocard-stop", "halted",
		run.ReasonOperatorHalt, nil)
	// The ship card alone is no ship: the fold is the release that landed.
	seedLiveWorkRun(t, eng, "nocommit-stop", "nocommit-stop", "halted",
		run.ReasonOperatorHalt, nil)
	plantShipCard(t, "nocommit-stop", "ship-choice", "merge")
	seedLiveWorkRun(t, eng, "done-run", "done-run", "completed", "", nil)
	plantShipCard(t, "done-run", "ship-choice", "merge")
	// The store is inert for this reading (the driver's ruling): a backlog item
	// that reads COMPLETED with neither signal serves no shipped flag.
	plantTicketStatus(t, "store-stop", "COMPLETED (CDT-741) — shipped in v2.9.23")
	seedLiveWorkRun(t, eng, "store-stop", "store-stop", "halted", run.ReasonOperatorHalt, nil)

	for _, tc := range []struct {
		id      string
		state   string
		shipped bool
	}{
		{"ship-stop", "halted:operator_halt", true},
		{"open-stop", "halted:operator_halt", false},
		{"gate-ship", "halted:workflow_halt", false},
		{"nocard-stop", "halted:operator_halt", false},
		{"nocommit-stop", "halted:operator_halt", false},
		{"done-run", "completed", false},
		{"store-stop", "halted:operator_halt", false},
	} {
		rs := servedRuns(t, c)[tc.id]
		if rs.State != tc.state {
			t.Errorf("%s state = %q, want %q — the fold rewrites no journal row",
				tc.id, rs.State, tc.state)
		}
		if rs.Shipped != tc.shipped {
			t.Errorf("%s shipped = %v, want %v (AC3)", tc.id, rs.Shipped, tc.shipped)
		}
		// The single-run doc rides the same fold (CDT-812 AC3): the detail
		// page and the Today chip read /v1/runs/<id>, so the shipped flag the
		// board row carries lands on this answer too.
		single, err := c.Run(context.Background(), tc.id)
		if err != nil {
			t.Fatalf("Run(%s): %v", tc.id, err)
		}
		if single.Shipped != tc.shipped {
			t.Errorf("Run(%s) shipped = %v, want %v — the single doc misses the fold",
				tc.id, single.Shipped, tc.shipped)
		}
	}
}

// AC3 (SPEC-044 ### CDT-812): the reading needs no backlog item. A
// chiefd-routed ticket — routed through the API, never through /kickoff — has
// no local store item at all, which is exactly how CDT-815 and CDT-811 shipped
// and then showed a red Stopped. The ship card and the master commit are the
// whole signal, so the stopped run serves the shipped reading with no store
// item, no Linear dependency, and no network read.
func TestAShippedTicketWithNoStoreItemServesTheShippedReading(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	masterRepoWithFolds(t, foldSubject("CDT-815"))
	plantShipCard(t, "CDT-815", "ship-choice", "merge")
	seedLiveWorkRun(t, eng, "CDT-815", "CDT-815", "halted", run.ReasonOperatorHalt, nil)

	if _, err := os.Stat(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "backlog", "CDT-815.md")); !os.IsNotExist(err) {
		t.Fatalf("the fixture planted a backlog item: the proof needs a store-less ticket")
	}

	rs := servedRuns(t, c)["CDT-815"]
	if rs.State != "halted:operator_halt" {
		t.Errorf("state = %q, want the halt the journal names", rs.State)
	}
	if !rs.Shipped {
		t.Errorf("shipped = false on a ticket with the ship card and the master fold: %+v", rs)
	}
	if rs.NeedsOperator {
		t.Error("the shipped stop pages the operator, want it in the Done-side fold")
	}
	single, err := c.Run(context.Background(), "CDT-815")
	if err != nil {
		t.Fatal(err)
	}
	if !single.Shipped {
		t.Error("Run(CDT-815) shipped = false, want the same reading on the detail doc")
	}
}
