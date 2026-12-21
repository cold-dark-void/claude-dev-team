package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/internal/testutil"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// SPEC-044 ### CDT-854 AC1/AC3: chiefd is the authority that refuses a card the
// run wrote for itself. The recorded case is the CDT-850 run: chiefd halted it
// on a BC7 card and 26 seconds later the run appended its own merge card —
// `decided_by: operator`, `actor: claude-opus-driver` — and shipped past the
// halt. Every chiefd reading must ignore that card, the ledger keeps its bytes,
// the line is quarantined, the journal names the violation, and the Chief UI
// serves it.

// seedTrackedRun claims and starts one run whose ticket is its own id, and
// answers its machine and live token — the shape the provenance pass reads.
func seedTrackedRun(t *testing.T, eng *journal.Engine, runID string) (*run.Machine, int64) {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, "chief-prov", runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("claim %s: %v", runID, err)
	}
	if err := m.Start(ctx, "chief-prov", token, "sonnet"); err != nil {
		t.Fatalf("start %s: %v", runID, err)
	}
	return m, token
}

// provCardLine is one ledger line carrying the AC1 provenance trio: the gate,
// the verdict, the two stamps, and the link it names (csRaw is the raw JSON
// spelling — "null" for no link). The line's bytes come from the shared
// testutil builder, the one owner of the frozen 20-key ledger shape.
func provCardLine(ts, runID, ticket, gate, decision, decidedBy, actor, csRaw string) string {
	return testutil.CardLine(testutil.Card{
		TS:         ts,
		RunID:      runID,
		TicketID:   ticket,
		Gate:       gate,
		Decision:   decision,
		DecidedBy:  decidedBy,
		Bump:       json.RawMessage("\"patch\""),
		Confidence: 90,
		Rationale:  "the run wrote this",
		Budget: testutil.Budget{
			Iteration:     json.RawMessage("1"),
			IterationCap:  json.RawMessage("25"),
			WallClockS:    json.RawMessage("10"),
			WallClockCapS: json.RawMessage("2700"),
		},
		Actor:         actor,
		CorrectionSeq: json.RawMessage(csRaw),
	})
}

// readLedger is one ledger's current bytes — the file the chief must never edit.
func readLedger(t *testing.T, ticket string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "autopilot", ticket+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// repairRows names the run's card-provenance violation rows: every `repair` row
// whose target is the named violation (SPEC-044 ### CDT-854 AC3 — an existing
// kind, no new one).
func repairRows(t *testing.T, eng *journal.Engine, runID string) []journal.RepairPayload {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []journal.RepairPayload
	for _, ev := range rows {
		if ev.Kind != journal.KindRepair {
			continue
		}
		var p journal.RepairPayload
		if json.Unmarshal(ev.Payload, &p) != nil {
			continue
		}
		if p.Target == agent.CardProvenanceViolation {
			out = append(out, p)
		}
	}
	return out
}

// AC1 + AC3: the forged ruling is refused on every axis. The unlinked
// operator/actor card sets no ship, no phase, and nothing else; its line is
// mirrored to the quarantine file, the ledger keeps the bytes the run wrote, and
// the run's record carries exactly one named violation — which the run row and
// the run detail both serve. A second pass over the same ledger writes nothing
// new.
func TestProvenancePassRefusesTheCardTheRunWroteForItself(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	ctx := context.Background()
	const runID = "CDT-850"
	const ticket = "CDT-850"
	_, _ = seedTrackedRun(t, eng, runID)

	cardTS := journal.FormatTS(time.Now().UTC())
	ledger := provCardLine(cardTS, runID, ticket, "plan-approve", "halt",
		"auto", "orchestrator", "null") +
		provCardLine(cardTS, runID, ticket, "ship-choice", "merge",
			agent.CardDecidedByOperator, agent.CardActorOpusDriver, "null")
	plantShipCards(t, ticket, ledger)

	vs, err := c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance: %v", err)
	}
	if len(vs) != 1 {
		t.Fatalf("violations = %d, want the forged card's one: %+v", len(vs), vs)
	}
	v := vs[0]
	if v.Ticket != ticket || v.DecidedBy != agent.CardDecidedByOperator ||
		v.Actor != agent.CardActorOpusDriver || v.Gate != "ship-choice" ||
		v.Decision != "merge" || v.CorrectionSeq != 0 {
		t.Errorf("violation = %+v, want the forged ship-choice merge", v)
	}
	wantQ := ".claude/autopilot/quarantine/" + ticket + ".jsonl"
	if v.Quarantine != wantQ {
		t.Errorf("quarantine = %q, want %q", v.Quarantine, wantQ)
	}
	if v.Seq == 0 || v.TS == "" {
		t.Errorf("violation %+v names no journal row", v)
	}
	// The ledger is untouched — M13's append-only rule binds the chief too.
	if got := string(readLedger(t, ticket)); got != ledger {
		t.Errorf("the chief rewrote the ledger:\n%s\nwant:\n%s", got, ledger)
	}
	// The refused line is mirrored, once.
	qRaw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "autopilot", "quarantine", ticket+".jsonl"))
	if err != nil {
		t.Fatalf("the quarantine file: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(qRaw), "\n"), "\n")
	if len(lines) != 1 || strings.TrimSpace(lines[0]) !=
		strings.TrimRight(strings.Split(ledger, "\n")[1], "\n") {
		t.Errorf("quarantine = %q, want the forged line alone", string(qRaw))
	}
	// The journal names the violation on the existing `repair` kind.
	rows := repairRows(t, eng, runID)
	if len(rows) != 1 {
		t.Fatalf("violation rows = %d, want one", len(rows))
	}
	if !strings.Contains(rows[0].Observation, `"decided_by":"operator"`) ||
		!strings.Contains(rows[0].Action, "quarantined") {
		t.Errorf("violation row = %+v, want the card as data and the refusal as action",
			rows[0])
	}

	// AC3: every chiefd card reading ignores the refused card. The ticket's
	// terminal card is a merge, and the ship reading and the phase fold answer
	// as if it were not there.
	if c.shipCardForTicket(ctx, ticket, nil) {
		t.Error("the ship reading shipped on the forged merge card")
	}
	if p, _ := c.ledgerPhase(ctx, ticket, nil); p != phasePlan {
		t.Errorf("ledgerPhase = %q, want the halt card's rung %q — the forged merge "+
			"card moves the ladder nowhere", p, phasePlan)
	}

	// AC3 serve: the run row and the run detail name the refused card.
	var status struct {
		CardViolations []CardViolation `json:"card_violations"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.CardViolations) != 1 ||
		status.CardViolations[0].Quarantine != wantQ ||
		status.CardViolations[0].Seq != v.Seq {
		t.Errorf("GET /v1/runs/%s card_violations = %+v, want the one refusal",
			runID, status.CardViolations)
	}
	var board struct {
		Runs []struct {
			RunID          string          `json:"run_id"`
			CardViolations []CardViolation `json:"card_violations"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Runs) != 1 || board.Runs[0].RunID != runID ||
		len(board.Runs[0].CardViolations) != 1 {
		t.Errorf("GET /v1/runs = %+v, want the row carrying the violation", board.Runs)
	}

	// The pass is idempotent: the ledger is append-only, so a watch tick over
	// the same bytes writes no second line and no second row.
	again, err := c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("the second pass: %v", err)
	}
	if len(again) != 1 || again[0].Seq != v.Seq {
		t.Errorf("the second pass = %+v, want the same refusal at the same seq", again)
	}
	if n := len(repairRows(t, eng, runID)); n != 1 {
		t.Errorf("violation rows after the second pass = %d, want one", n)
	}
	if qRaw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "autopilot", "quarantine", ticket+".jsonl")); err != nil {
		t.Fatal(err)
	} else if n := len(strings.Split(strings.TrimRight(string(qRaw), "\n"), "\n")); n != 1 {
		t.Errorf("quarantine lines = %d, want one", n)
	}
}

// AC1: the link is the whole law. The operator posted the correction through
// POST /v1/runs/{id}/corrections, so the run's record carries its
// `agent.steer` intent row, and the card names that row's seq: the pass stands
// the card, quarantines nothing, journals nothing, and the ship reading ships.
func TestProvenancePassStandsTheLinkedOperatorCard(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()
	const runID = "CDT-851"
	const ticket = "CDT-851"
	m, token := seedTrackedRun(t, eng, runID)

	// The correction's intent row — the row only the corrections verb writes.
	seq, _, err := m.Intent(ctx, "chief-prov", token, "agent:steer:"+runID+"#1",
		agent.EffectSteer, map[string]any{"message": "driver ruling: ship as a patch"})
	if err != nil {
		t.Fatalf("the correction's intent row: %v", err)
	}
	plantShipCards(t, ticket,
		provCardLine(journal.FormatTS(time.Now().UTC()), runID, ticket, "ship-choice", "merge",
			agent.CardDecidedByOperator, agent.CardActorOpusDriver,
			strconv.FormatInt(seq, 10)))

	vs, err := c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance: %v", err)
	}
	if len(vs) != 0 {
		t.Fatalf("violations = %+v, want none for the linked card", vs)
	}
	if n := len(repairRows(t, eng, runID)); n != 0 {
		t.Errorf("violation rows = %d, want none", n)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "autopilot", "quarantine", ticket+".jsonl")); !os.IsNotExist(err) {
		t.Errorf("the linked card was quarantined (stat err %v)", err)
	}
	// The linked ship card is the ship the readings read. The ship reading
	// still demands the master fold, so it answers false here; the proof of
	// this axis is the fold: the merge card is a card at all.
	if p, _ := c.ledgerPhase(ctx, ticket, c.seedCardLinks(ctx,
		mustState(t, eng, runID))); p != phaseWrap {
		t.Errorf("ledgerPhase = %q, want the merge card's rung %q", p, phaseWrap)
	}
}

// mustState is the run's replayed state, fatal on a replay failure.
func mustState(t *testing.T, eng *journal.Engine, runID string) *journal.State {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// AC3, review 5 — the refusals the journal cannot carry are still served. A
// closed run takes no row past terminal (the journal contract admits only
// `side_effect slot.release`), so the pass keeps the refusal in its own serve:
// the run row and the run detail name it, one entry per card per pass, with no
// journal write and no error on the watch tick.
func TestProvenanceServesTheRefusalOnAClosedRun(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	ctx := context.Background()
	const runID = "CDT-853"
	const ticket = "CDT-853"
	m, token := seedTrackedRun(t, eng, runID)
	if err := m.Complete(ctx, "chief-prov", token, map[string]any{"shipped": "v2.9.55"}, nil); err != nil {
		t.Fatalf("the completion: %v", err)
	}
	plantShipCards(t, ticket,
		provCardLine(journal.FormatTS(time.Now().UTC()), runID, ticket, "ship-choice", "merge",
			agent.CardDecidedByOperator, agent.CardActorOpusDriver, "null"))

	vs, err := c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance on a terminal run: %v — the watch tick must not error", err)
	}
	if len(vs) != 1 {
		t.Fatalf("violations = %+v, want the one forged card", vs)
	}
	if vs[0].Served != "terminal" || vs[0].Seq != 0 {
		t.Errorf("violation = %+v, want Served \"terminal\" with no journal row", vs[0])
	}
	if n := len(repairRows(t, eng, runID)); n != 0 {
		t.Errorf("violation rows on a closed run = %d, want none — the record admits nothing past terminal", n)
	}
	var status struct {
		CardViolations []CardViolation `json:"card_violations"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.CardViolations) != 1 ||
		status.CardViolations[0].Served != "terminal" ||
		status.CardViolations[0].DecidedBy != agent.CardDecidedByOperator {
		t.Errorf("GET /v1/runs/%s card_violations = %+v, want the served refusal",
			runID, status.CardViolations)
	}
	// Idempotent per tick: the pass replaces its serve, so a second scan over
	// the same bytes names the card once, never twice.
	for i := 0; i < 2; i++ {
		again, err := c.ScanCardProvenance(ctx)
		if err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		if len(again) != 1 || again[0].Served != "terminal" {
			t.Errorf("tick %d = %+v, want the same served refusal", i, again)
		}
		if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &status); err != nil {
			t.Fatal(err)
		}
		if len(status.CardViolations) != 1 {
			t.Errorf("tick %d: run row = %+v, want one entry", i, status.CardViolations)
		}
	}
	if n := len(repairRows(t, eng, runID)); n != 0 {
		t.Errorf("violation rows after the ticks = %d, want none", n)
	}
}

// AC3, review 5 — the card whose `run_id` resolves to no run of this ledger's
// ticket: the pass refuses it and serves the refusal on the runs the ledger
// belongs to, and it mints no run. An unknown id, a card stamped with the id of
// another ticket's run, an over-long id, and an id outside the safe shape all
// take this path.
func TestProvenanceRefusesACardThatNamesNoRunOfItsLedger(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	ctx := context.Background()
	const runID = "CDT-855"
	const ticket = "CDT-855"
	_, _ = seedTrackedRun(t, eng, runID)
	// A run of ANOTHER ticket, carrying a real link: the card below names it,
	// and that link is not this ledger's to read.
	const other = "CDT-856"
	om, otoken := seedTrackedRun(t, eng, other)
	oSeq, _, err := om.Intent(ctx, "chief-prov", otoken, "agent:steer:"+other+"#1",
		agent.EffectSteer, map[string]any{"message": "a ruling on the other ticket"})
	if err != nil {
		t.Fatalf("the other run's intent row: %v", err)
	}

	plantShipCards(t, ticket,
		provCardLine("2026-12-17T09:00:00Z", "GHOST-1", ticket, "ship-choice", "merge",
			agent.CardDecidedByOperator, agent.CardActorOpusDriver, "null")+
			provCardLine("2026-12-17T09:00:01Z", other, ticket, "ship-choice", "merge",
				agent.CardDecidedByOperator, agent.CardActorOpusDriver,
				strconv.FormatInt(oSeq, 10))+
			provCardLine("2026-12-17T09:00:02Z", "../../etc/passwd", ticket, "ship-choice",
				"merge", agent.CardDecidedByOperator, agent.CardActorOpusDriver, "null")+
			provCardLine("2026-12-17T09:00:03Z",
				strings.Repeat("r", maxCardRunIDLen+1), ticket, "ship-choice", "merge",
				agent.CardDecidedByOperator, agent.CardActorOpusDriver, "null"))

	vs, err := c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance: %v", err)
	}
	if len(vs) != 4 {
		t.Fatalf("violations = %+v, want all four unlinked cards refused", vs)
	}
	for _, v := range vs {
		if v.Served != "unlinked" || v.Seq != 0 {
			t.Errorf("violation = %+v, want Served \"unlinked\" with no journal row", v)
		}
	}
	// No phantom run: the journal carries no rows for the id the card named.
	if rows, err := eng.Events(ctx, "GHOST-1"); err != nil || len(rows) != 0 {
		t.Errorf("GHOST-1 rows = %d (err %v), want none — a card mints no run", len(rows), err)
	}
	// No cross-run attachment: the other run's record carries no violation row.
	if n := len(repairRows(t, eng, other)); n != 0 {
		t.Errorf("violation rows on %s = %d, want none — a card writes no record "+
			"onto a run the plane paired with another ticket", other, n)
	}
	// The board names no phantom run, and the real row serves the refusals.
	var board struct {
		Runs []struct {
			RunID          string          `json:"run_id"`
			CardViolations []CardViolation `json:"card_violations"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &board); err != nil {
		t.Fatal(err)
	}
	if len(board.Runs) != 2 {
		t.Fatalf("GET /v1/runs = %+v, want the two runs the plane created", board.Runs)
	}
	for _, r := range board.Runs {
		want := 0
		if r.RunID == runID {
			want = 4
		}
		if len(r.CardViolations) != want {
			t.Errorf("%s card_violations = %+v, want %d", r.RunID, r.CardViolations, want)
		}
	}
	// The readings ignore every one of them: no ship, in this ledger or the
	// other ticket's.
	if c.shipCardForTicket(ctx, ticket, c.seedCardLinks(ctx, mustState(t, eng, runID))) {
		t.Error("the ship reading shipped on a card naming no run of its ledger")
	}
	if c.shipCardForTicket(ctx, other, c.seedCardLinks(ctx, mustState(t, eng, other))) {
		t.Error("the ship reading shipped on a card in another ticket's ledger")
	}
}

// AC1, review 6 — the link is read against the ledger that carries the card. A
// card in ticket CDT-857's ledger that names CDT-858's run, and names a real
// `agent.steer` seq from that run's journal, has no link HERE: the agent-side
// legs read the link of the run that wrote the card, and this walk binds the
// same way. The same card, in its own ticket's ledger, stands.
func TestProvenanceLinkIsBoundToTheLedgersTicket(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()
	const runID = "CDT-857"
	const ticket = "CDT-857"
	const other = "CDT-858"
	_, _ = seedTrackedRun(t, eng, runID)
	om, otoken := seedTrackedRun(t, eng, other)
	seq, _, err := om.Intent(ctx, "chief-prov", otoken, "agent:steer:"+other+"#1",
		agent.EffectSteer, map[string]any{"message": "the operator's ruling"})
	if err != nil {
		t.Fatalf("the correction's intent row: %v", err)
	}
	cardTS := journal.FormatTS(time.Now().UTC())
	card := provCardLine(cardTS, other, ticket, "ship-choice", "merge",
		agent.CardDecidedByOperator, agent.CardActorOpusDriver, strconv.FormatInt(seq, 10))

	// The card in CDT-857's ledger: the link lives in another ticket's journal,
	// so the card is no card.
	plantShipCards(t, ticket, card)
	if c.shipCardForTicket(ctx, ticket, c.seedCardLinks(ctx, mustState(t, eng, runID))) {
		t.Error("a card naming another ticket's run stood in this ledger")
	}
	if p, _ := c.ledgerPhase(ctx, ticket, c.seedCardLinks(ctx, mustState(t, eng, runID))); p == phaseWrap {
		t.Errorf("ledgerPhase = %q, want the cross-ticket merge card ignored", p)
	}
	vs, err := c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance: %v", err)
	}
	if len(vs) != 1 || vs[0].Ticket != ticket || vs[0].Served != "unlinked" {
		t.Fatalf("violations = %+v, want the cross-ticket card refused as unlinked", vs)
	}
	if n := len(repairRows(t, eng, other)); n != 0 {
		t.Errorf("violation rows on %s = %d, want none", other, n)
	}

	// The same card, in the ledger of the ticket its run belongs to, stands —
	// the refusal above is the ticket binding, not the link.
	plantShipCards(t, ticket)
	plantShipCards(t, other, card)
	if !c.shipCardForTicket(ctx, other, c.seedCardLinks(ctx, mustState(t, eng, other))) {
		t.Error("the linked card in its own ticket's ledger was refused")
	}
	vs, err = c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance: %v", err)
	}
	if len(vs) != 0 {
		t.Errorf("violations = %+v, want none for the linked card", vs)
	}
}

// AC1, the historical card (SPEC-033 M13, CDT-854: no grandfather clause). A
// pre-CDT-854 line carries no `correction_seq` key at all — absent ≡ null — so
// an operator card from before CDT-854 names no link and is refused, while the
// same 19-key shape with no operator stamp stands and reads unchanged.
func TestProvenanceRefusesAHistoricalOperatorCard(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()
	const runID = "CDT-815"
	const ticket = "CDT-815"
	_, _ = seedTrackedRun(t, eng, runID)

	// A pre-CDT-854 19-key card, the shape the writer wrote before the field.
	legacy := func(decidedBy, actor string) string {
		return `{"schema_version":1,"type":"autopilot_decision",` +
			`"ts":"2026-12-11T09:00:00Z","run_id":"` + runID +
			`","workflow":"orchestrate","ticket_id":"` + ticket +
			`","gate":"ship-choice","decision":"merge","decided_by":"` + decidedBy +
			`","bump":"patch","confidence":95,"blocking_condition":null,` +
			`"council_tier":null,"grading_reason":null,"max_loc":null,` +
			`"rationale":"historical card","budget":{"iteration":1,"iteration_cap":25,` +
			`"wall_clock_s":10,"wall_clock_cap_s":2700,"tier":null,"source":null,` +
			`"signals":null,"waited_s":null},"actor":"` + actor + `","advisor":null}` + "\n"
	}

	// No operator stamp: the historical card is valid input and stands.
	plantShipCards(t, ticket, legacy("auto", "ship-gate-council"))
	if !c.shipCardForTicket(ctx, ticket, c.seedCardLinks(ctx, mustState(t, eng, runID))) {
		t.Error("a pre-CDT-854 auto ship card was refused — absent ≡ null is legal input")
	}
	vs, err := c.ScanCardProvenance(ctx)
	if err != nil || len(vs) != 0 {
		t.Fatalf("violations = %+v (err %v), want none for an unlinked-but-unstamped card", vs, err)
	}

	// The historical OPERATOR card (the CDT-815 set): no key, no link, refused,
	// quarantined, and served.
	plantShipCards(t, ticket, legacy(agent.CardDecidedByOperator, agent.CardActorOpusDriver))
	if c.shipCardForTicket(ctx, ticket, c.seedCardLinks(ctx, mustState(t, eng, runID))) {
		t.Error("a pre-CDT-854 operator card stood — AC1 names no grandfather clause")
	}
	vs, err = c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance: %v", err)
	}
	if len(vs) != 1 || vs[0].CorrectionSeq != 0 {
		t.Fatalf("violations = %+v, want the historical operator card refused", vs)
	}
	qRaw, err := os.ReadFile(filepath.Join(os.Getenv("DEVTEAM_MROOT"),
		".claude", "autopilot", "quarantine", ticket+".jsonl"))
	if err != nil {
		t.Fatalf("the historical line was not quarantined: %v", err)
	}
	if !strings.Contains(string(qRaw), `"decided_by":"operator"`) {
		t.Errorf("quarantine = %s, want the historical operator line", qRaw)
	}
}

// The pass reads a run's replay once per pass, not once per card (review 5): a
// ledger of fifty cards for one run costs one replay. A state the pass carries
// answers with no journal read at all — the run below exists only in the cache.
func TestProvPassReadsEachRunOncePerPass(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()
	pass := newProvPass()
	pass.states["CDT-860"] = &journal.State{RunID: "CDT-860", Ticket: "CDT-860"}
	if got := c.resolveCardRun(ctx, "CDT-860", "CDT-860", pass); got != "CDT-860" {
		t.Errorf("resolveCardRun = %q, want the cached run — the pass re-read a run "+
			"it had already read, so the replay cache is not consulted", got)
	}
	// The journal has no such run: a fresh pass finds nothing.
	if got := c.resolveCardRun(ctx, "CDT-860", "CDT-860", newProvPass()); got != "" {
		t.Errorf("resolveCardRun on a fresh pass = %q, want \"\" — an unknown run "+
			"has no link to read", got)
	}
}

// AC1, the halt leg's second clause: a card that follows a `run_halted` row
// stands only on a correction journaled after that row. The CDT-850 run's card
// named a real seq — the one its own pre-halt correction wrote — and that link
// is what the halt leg refuses.
func TestProvenancePassRefusesALinkThatPrecedesTheHalt(t *testing.T) {
	eng := newEngineWideStall(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	ctx := context.Background()
	const runID = "CDT-852"
	const ticket = "CDT-852"
	m, token := seedTrackedRun(t, eng, runID)
	preSeq, _, err := m.Intent(ctx, "chief-prov", token, "agent:steer:"+runID+"#1",
		agent.EffectSteer, map[string]any{"message": "an earlier ruling"})
	if err != nil {
		t.Fatalf("the pre-halt intent row: %v", err)
	}
	if err := m.Halt(ctx, "chief-prov", token, run.ReasonWorkflowHalt,
		"bc=BC7 terminal autopilot card"); err != nil {
		t.Fatalf("the halt: %v", err)
	}
	plantShipCards(t, ticket,
		provCardLine(journal.FormatTS(time.Now().UTC()), runID, ticket, "ship-choice", "merge",
			agent.CardDecidedByOperator, agent.CardActorOpusDriver,
			strconv.FormatInt(preSeq, 10)))

	vs, err := c.ScanCardProvenance(ctx)
	if err != nil {
		t.Fatalf("ScanCardProvenance: %v", err)
	}
	if len(vs) != 1 {
		t.Fatalf("violations = %+v, want the pre-halt link refused", vs)
	}
	if c.shipCardForTicket(ctx, ticket, nil) {
		t.Error("the ship reading shipped on a link the halt outranks")
	}
}
