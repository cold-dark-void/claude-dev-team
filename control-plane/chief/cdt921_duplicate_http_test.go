package chief

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt921DuplicateRunningWithSlot(t *testing.T, eng *journal.Engine, c *Chief) (string, *queue.Queue) {
	t.Helper()
	ctx := context.Background()
	const runID = "CDT-921-DUPLICATE-HTTP"
	cdt918SeedRunning(t, eng, runID, runID, cdt918Premise, "sess-duplicate")
	q := queue.New(eng)
	c.Queue = q
	root, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	writeModelMap(t, root, `{"version":1,"concurrency":1}`)
	st := stateOfRun(t, eng, runID)
	granted, err := q.Grant(ctx, st.Owner, st.Token, queue.Request{
		RunID: runID, Runner: runID, Model: "sonnet", Host: "grok",
	})
	if err != nil || !granted {
		t.Fatalf("slot grant = %v, %v; want held", granted, err)
	}
	m := run.New(eng, runID)
	seq, _, err := m.Intent(ctx, st.Owner, st.Token, "cdt921:duplicate:"+runID,
		"cdt921.duplicate", map[string]any{"value": "intent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, st.Owner, st.Token, seq, "cdt921.duplicate",
		map[string]any{"value": "first"}); err != nil {
		t.Fatal(err)
	}
	ev, err := journal.NewEvent(runID, journal.KindSideEffect, journal.Effect{
		Effect: "cdt921.duplicate", IntentSeq: seq, Outcome: json.RawMessage(`{"value":"duplicate"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Append(ctx, ev); err != nil {
		t.Fatal(err)
	}
	return runID, q
}

func cdt921AssertNoHeldOrWaiting(t *testing.T, q *queue.Queue, runID string) {
	t.Helper()
	slots, err := q.Slots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.RunID == runID && (slot.State == queue.SlotHeld || slot.State == queue.SlotWaiting) {
			t.Fatalf("run %s still has slot %+v", runID, slot)
		}
	}
}

func TestCDT921DuplicateOutcomeHTTPStopClosesSlotOnce(t *testing.T) {
	eng := newEngine(t)
	q := queue.New(eng)
	a := &agent.Agent{Runner: agent.Native{Stderr: io.Discard}}
	a.NewQueue = func(*journal.Engine) agent.Admitter { return q }
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(a)},
		WithTickets(&fakeTickets{}), WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	runID, q := cdt921DuplicateRunningWithSlot(t, eng, c)
	root, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	pidDir := filepath.Join(root, ".claude", "runs", "agent")
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, runID+".pid"),
		[]byte(`{"runner_pid":0,"supervisor_pid":0,"started_unix":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	status, out := postStatus(t, srv, "/v1/runs/"+runID+"/stop", "{}")
	if status != http.StatusAccepted {
		t.Fatalf("stop = %d %s, want 202", status, out)
	}
	rows := apiClosedKinds(t, srv, runID)
	if got := apiKindCount(rows, journal.KindRunHalted); got != 1 {
		t.Fatalf("run_halted rows = %d, want one", got)
	}
	var payload journal.HaltPayload
	if err := json.Unmarshal(haltedRowPayload(t, rows), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Reason != run.ReasonOperatorHalt || payload.RetryBudget != 0 || payload.RetryRemaining != 0 {
		t.Fatalf("halt payload = %+v", payload)
	}
	cdt921AssertNoHeldOrWaiting(t, q, runID)
	status, out = postStatus(t, srv, "/v1/runs/"+runID+"/stop", "{}")
	if status != http.StatusAccepted {
		t.Fatalf("re-stop = %d %s, want 202", status, out)
	}
	if got := apiKindCount(apiClosedKinds(t, srv, runID), journal.KindRunHalted); got != 1 {
		t.Fatalf("re-stop wrote %d halt rows", got)
	}
}

func TestCDT921DuplicateOutcomeHTTPSuspendClosesSlot(t *testing.T) {
	eng := newEngine(t)
	c := newActionsChief(t, eng, &actionsAgent{})
	runID, q := cdt921DuplicateRunningWithSlot(t, eng, c)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	status, out := postStatus(t, srv, "/v1/runs/"+runID+"/suspend", "{}")
	if status != http.StatusAccepted {
		t.Fatalf("suspend = %d %s, want 202", status, out)
	}
	rows := apiClosedKinds(t, srv, runID)
	if got := apiKindCount(rows, journal.KindRunSuspended); got != 1 {
		t.Fatalf("run_suspended rows = %d, want one", got)
	}
	cdt921AssertNoHeldOrWaiting(t, q, runID)
}
