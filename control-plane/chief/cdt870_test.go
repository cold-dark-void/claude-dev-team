package chief

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-056 ### CDT-870 AC6: chiefd serves the run's decision cards read-only.
// The cards come from the ticket's ledger set — its own ledger plus every
// nested child ledger — filtered to the run that wrote them, through the same
// walk the ship and phase readings use. No ledger, an unreadable ledger, and a
// corrupt line all answer a smaller list at 200; an unsafe ticket id answers
// 400 and an unknown run 404; the read writes nothing.

// cardLine is one ledger line in the writer's own shape
// (skills/autopilot/append-card.sh): the run key the filter reads, plus the
// fields the decisions tab serves. ticket is the ledger's own ticket, so one
// test can plant a neighbour's ledger beside the run's.
func cardLine(ts, ticket, runID, gate, decision, decidedBy, actor, rationale string,
	blocking string) string {
	return `{"schema_version":1,"type":"autopilot_decision","ts":"` + ts +
		`","run_id":"` + runID + `","workflow":"orchestrate","ticket_id":"` + ticket +
		`","gate":"` + gate + `","decision":"` + decision + `","decided_by":"` + decidedBy +
		`","bump":null,"confidence":90,"blocking_condition":` + blocking +
		`,"council_tier":null,"grading_reason":null,"max_loc":null,"rationale":"` +
		rationale + `","budget":null,"actor":"` + actor + `","advisor":null}` + "\n"
}

// decisionFixture is one seeded run, the server over the chief that serves it,
// and the journal engine its rows live in.
type decisionFixture struct {
	srv *httptest.Server
	eng *journal.Engine
}

// decisionsFixture seeds one run of the named ticket under the record root
// newEngine plants, and answers the server over the chief that serves it.
func decisionsFixture(t *testing.T, runID, ticket string) *decisionFixture {
	t.Helper()
	eng := newEngine(t)
	phaseSeedRun(t, eng, runID, ticket, "running")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: runID},
		&fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return &decisionFixture{srv: srv, eng: eng}
}

// AC6: the run's own cards, in ledger-set order, with the seven served fields.
// A sibling run's card in the same ticket's ledger is never in the list.
func TestRunDecisionsServesTheRunsOwnCardsInLedgerOrder(t *testing.T) {
	f := decisionsFixture(t, "cdt-870", "CDT-870")
	plantLedger(t, "CDT-870.jsonl",
		cardLine("2026-12-17T09:00:00Z", "CDT-870", "cdt-870", "scope-confirm",
			"proceed", "auto", "claude-opus-driver", "Scope confirmed.", "null"),
		cardLine("2026-12-17T10:00:00Z", "CDT-870", "cdt-870-r1", "plan-approve",
			"approve", "user", "operator", "The plan is approved.", "null"),
		cardLine("2026-12-17T11:00:00Z", "CDT-870", "cdt-870", "ship-choice",
			"halt", "auto", "claude-opus-driver", "Ship gate blocked.", "5"))
	plantLedger(t, "CDT-870-child.jsonl",
		cardLine("2026-12-17T08:00:00Z", "CDT-870-child", "cdt-870", "plan-approve",
			"approve", "operator", "claude-opus-driver", "The child's plan is approved.",
			"null"))
	// A neighbouring ticket's ledger is never in the set.
	plantLedger(t, "CDT-8705.jsonl",
		cardLine("2026-12-17T07:00:00Z", "CDT-8705", "cdt-870", "ship-choice",
			"merge", "auto", "claude-opus-driver", "Neighbour.", "null"))

	status, raw := getStatus(t, f.srv, "/v1/runs/cdt-870/decisions")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/runs/cdt-870/decisions = %d %s, want 200", status, raw)
	}
	var body struct {
		RunID     string         `json:"run_id"`
		Decisions []DecisionCard `json:"decisions"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if body.RunID != "cdt-870" {
		t.Errorf("run_id = %q, want the run the path names", body.RunID)
	}
	if len(body.Decisions) != 3 {
		t.Fatalf("decisions = %+v, want the run's three cards, its sibling excluded",
			body.Decisions)
	}
	want := []struct{ ts, gate, decision string }{
		{"2026-12-17T08:00:00Z", "plan-approve", "approve"},
		{"2026-12-17T09:00:00Z", "scope-confirm", "proceed"},
		{"2026-12-17T11:00:00Z", "ship-choice", "halt"},
	}
	for i, w := range want {
		got := body.Decisions[i]
		if got.TS != w.ts || got.Gate != w.gate || got.Decision != w.decision {
			t.Errorf("decision %d = %+v, want %s/%s/%s in ledger-set order",
				i, got, w.ts, w.gate, w.decision)
		}
	}
	last := body.Decisions[2]
	if last.DecidedBy != "auto" || last.Actor != "claude-opus-driver" ||
		last.Rationale != "Ship gate blocked." {
		t.Errorf("the ship card serves %+v, want the ledger's decided_by, actor, "+
			"and rationale verbatim", last)
	}
	if bc, ok := last.BlockingCondition.(float64); !ok || bc != 5 {
		t.Errorf("blocking_condition = %#v, want the ledger's own 5", last.BlockingCondition)
	}
	if body.Decisions[0].BlockingCondition != nil {
		t.Errorf("blocking_condition = %#v on a null card, want null",
			body.Decisions[0].BlockingCondition)
	}
}

// AC6: a torn line and a non-JSON line are skipped — the reading answers the
// cards it can read, at 200.
func TestRunDecisionsSkipsACorruptLine(t *testing.T) {
	f := decisionsFixture(t, "cdt-870", "CDT-870")
	plantLedger(t, "CDT-870.jsonl",
		`{"ts":"2026-12-17T09:00:00Z","gate":"scope-confirm"`,
		"not json at all\n",
		cardLine("2026-12-17T10:00:00Z", "CDT-870", "cdt-870", "plan-approve",
			"approve", "auto", "claude-opus-driver", "The plan is approved.", "null"))

	status, raw := getStatus(t, f.srv, "/v1/runs/cdt-870/decisions")
	if status != http.StatusOK {
		t.Fatalf("GET decisions = %d %s, want 200 over a torn ledger", status, raw)
	}
	var body struct {
		Decisions []DecisionCard `json:"decisions"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if len(body.Decisions) != 1 || body.Decisions[0].Gate != "plan-approve" {
		t.Errorf("decisions = %+v, want the one readable card", body.Decisions)
	}
}

// AC6: no ledger directory at all answers the empty list as JSON's [], never
// null, and never as an error.
func TestRunDecisionsAnswersTheEmptyListForNoLedger(t *testing.T) {
	f := decisionsFixture(t, "cdt-871", "CDT-871")
	status, raw := getStatus(t, f.srv, "/v1/runs/cdt-871/decisions")
	if status != http.StatusOK {
		t.Fatalf("GET decisions with no ledger = %d %s, want 200", status, raw)
	}
	got := strings.TrimSpace(string(raw))
	if !json.Valid([]byte(got)) || !contains([]string{
		`{"decisions":[],"run_id":"cdt-871"}`,
		`{"run_id":"cdt-871","decisions":[]}`,
	}, got) {
		t.Errorf("the empty reading is %s, want the empty list, never null", got)
	}
}

// AC6: the API's typed refusals. An unknown run answers 404, and a ticket
// outside the safe shape answers 400 — the walk's own refusal, never a path.
func TestRunDecisionsRefusesAnUnknownRunAndAnUnsafeTicket(t *testing.T) {
	eng := newEngine(t)
	seedBoardEvent(t, eng, "cdt-870-bad", journal.KindRunClaimed,
		journal.ClaimPayload{Owner: "node-agent-1", Token: 1,
			Ticket: "-escape", Workflow: "orchestrate", Model: "sonnet"})
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "cdt-870-bad"},
		&fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	if status, raw := getStatus(t, srv, "/v1/runs/cdt-9999/decisions"); status != http.StatusNotFound {
		t.Errorf("an unknown run = %d %s, want 404", status, raw)
	}
	if status, raw := getStatus(t, srv, "/v1/runs/cdt-870-bad/decisions"); status != http.StatusBadRequest {
		t.Errorf("an unsafe ticket id = %d %s, want 400", status, raw)
	}
}

// AC6: the read writes nothing — no ledger line, no new ledger file, and no
// journal row.
func TestRunDecisionsWritesNothing(t *testing.T) {
	f := decisionsFixture(t, "cdt-870", "CDT-870")
	plantLedger(t, "CDT-870.jsonl",
		cardLine("2026-12-17T09:00:00Z", "CDT-870", "cdt-870", "scope-confirm",
			"proceed", "auto", "claude-opus-driver", "Scope confirmed.", "null"))
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "autopilot")
	before, err := os.ReadFile(filepath.Join(dir, "CDT-870.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	rowsBefore, err := f.eng.Events(context.Background(), "cdt-870")
	if err != nil {
		t.Fatal(err)
	}

	get(t, f.srv, "/v1/runs/cdt-870/decisions")
	get(t, f.srv, "/v1/runs/cdt-870/decisions")

	after, err := os.ReadFile(filepath.Join(dir, "CDT-870.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("the read changed the ledger:\n before %q\n  after %q", before, after)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the ledger directory holds %d files, want the one the test planted",
			len(entries))
	}
	rowsAfter, err := f.eng.Events(context.Background(), "cdt-870")
	if err != nil {
		t.Fatal(err)
	}
	if len(rowsAfter) != len(rowsBefore) {
		t.Errorf("the read journalled %d rows, want none", len(rowsAfter)-len(rowsBefore))
	}
}

func contains(set []string, want string) bool {
	for _, s := range set {
		if s == want {
			return true
		}
	}
	return false
}
