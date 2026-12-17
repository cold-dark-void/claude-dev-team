package queue

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-055 CDT-846 — the derived slot ledger. Slots rolls the ledger forward
// through the journal's read-side cursor instead of decoding the whole journal
// per read; these tests pin the contract the cache must never break: the
// served rows are the rows the full fold answers, a failed roll-forward
// rebuilds from the journal, and a regressed seq (a fresh journal under the
// same engine) never folds onto the holds of the journal that is gone.

// slotsFromFullFold is the read the derived fold replaced: decode every row,
// fold it, and project the status surface.
func slotsFromFullFold(t *testing.T, eng *journal.Engine) []Slot {
	t.Helper()
	events, err := eng.AllEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	l := fold(events)
	out := make([]Slot, 0, len(l))
	for _, id := range sortedHolds(l) {
		h := l[id]
		runID, runner, _ := strings.Cut(id, "\x00")
		out = append(out, Slot{
			RunID: runID, Runner: runner, State: h.state,
			Model: h.model, GrantKey: h.grantKey, ModelCap: h.modelCap,
			Host: h.host,
		})
	}
	return out
}

// grantRunner admits one runner, the way the node agent's admission gate does.
func grantRunner(t *testing.T, q *Queue, eng *journal.Engine, runID, runner string) {
	t.Helper()
	token := claim(t, eng, runID)
	granted, err := q.Grant(context.Background(), "runner-a", token, request(runID, runner, "sonnet"))
	if err != nil {
		t.Fatalf("Grant %s/%s: %v", runID, runner, err)
	}
	if !granted {
		t.Fatalf("Grant %s/%s was refused", runID, runner)
	}
}

// AC4: the tail fold answers what the full fold answers — after the cold read,
// after each appended row, and after a read that appended nothing.
func TestSlotsServesTheRolledForwardLedger(t *testing.T) {
	q, eng, _ := newTestQueue(t)
	ctx := context.Background()

	grantRunner(t, q, eng, "R1", "r1")
	first, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := slotsFromFullFold(t, eng); !reflect.DeepEqual(first, want) {
		t.Fatalf("cold Slots = %+v, want the full fold %+v", first, want)
	}
	if q.slots.cursor == 0 {
		t.Fatal("the cold read left the cursor at 0: the read did not fold to the tail")
	}

	// A second runner, then a release: each lands after the cursor, so each
	// read is a tail fold, and the served rows stay the full fold's rows.
	grantRunner(t, q, eng, "R2", "r2")
	second, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := slotsFromFullFold(t, eng); !reflect.DeepEqual(second, want) {
		t.Fatalf("Slots after a grant = %+v, want the full fold %+v", second, want)
	}
	if len(second) < 2 {
		t.Fatalf("Slots served %d rows, want at least 2", len(second))
	}

	token := claimedToken(t, eng, "R1")
	if err := q.Release(ctx, "runner-a", token, request("R1", "r1", "sonnet")); err != nil {
		t.Fatalf("Release R1: %v", err)
	}
	third, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := slotsFromFullFold(t, eng); !reflect.DeepEqual(third, want) {
		t.Fatalf("Slots after a release = %+v, want the full fold %+v", third, want)
	}
	if state := stateOf(t, q, "R1", "r1"); state != SlotReleased {
		t.Errorf("the released runner reads %q, want %q", state, SlotReleased)
	}

	// A read over an unchanged journal answers the same rows from the cache.
	fourth, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fourth, third) {
		t.Errorf("an unchanged journal answered %+v, want %+v", fourth, third)
	}
}

// claimedToken reads the run's current lease token, the fence a release needs.
func claimedToken(t *testing.T, eng *journal.Engine, runID string) int64 {
	t.Helper()
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return st.Token
}

// A parked run is a free run (SPEC-054 AC1/AC5): its park lands the release in
// the same fold, so the tail fold moves the holder to released and the served
// rows stay the full fold's rows.
func TestAParkRollsTheSlotLedgerForward(t *testing.T) {
	q, eng, _ := newTestQueue(t)
	ctx := context.Background()

	grantRunner(t, q, eng, "R1", "r1")
	if _, err := q.Slots(ctx); err != nil {
		t.Fatal(err)
	}
	parkRun(t, q, eng, "R1", claimedToken(t, eng, "R1"))

	got, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := slotsFromFullFold(t, eng); !reflect.DeepEqual(got, want) {
		t.Fatalf("Slots after the park = %+v, want the full fold %+v", got, want)
	}
	if state := stateOf(t, q, "R1", "r1"); state != SlotReleased {
		t.Errorf("the parked run's slot reads %q, want %q", state, SlotReleased)
	}
}

// AC4: a roll-forward that fails resets the ledger and the served answer comes
// from the journal — the cache never answers a half-folded ledger and never
// keeps a cursor it cannot trust.
func TestAFailedRollForwardResetsTheSlotLedger(t *testing.T) {
	q, eng, _ := newTestQueue(t)
	ctx := context.Background()
	path := eng.Path()

	grantRunner(t, q, eng, "R1", "r1")
	if _, err := q.Slots(ctx); err != nil {
		t.Fatal(err)
	}
	if q.slots.cursor == 0 || q.slots.holds == nil {
		t.Fatal("the warm read left no ledger to reset")
	}

	// A closed engine: the high-water check fails, the full read fails, and
	// Slots says so — it never serves a stale ledger as if it were current.
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Slots(ctx); err == nil {
		t.Fatal("Slots answered off a closed journal, want the read's error")
	}
	if q.slots.cursor != 0 || q.slots.holds != nil {
		t.Errorf("the failed read left cursor %d and %d holds, want the reset cache",
			q.slots.cursor, len(q.slots.holds))
	}

	// The same journal reopened: the ledger rebuilds from its rows.
	reopened, err := journal.OpenPath(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	q.eng = reopened
	got, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := slotsFromFullFold(t, reopened); !reflect.DeepEqual(got, want) {
		t.Errorf("Slots after the rebuild = %+v, want the full fold %+v", got, want)
	}
	if len(got) == 0 {
		t.Error("the rebuilt ledger served no runner")
	}
}

// AC4: a fresh journal under the same engine regressed the seq. The cached
// holds describe the journal that is gone — they reset, and the new journal's
// rows stand alone. The board cache's analogue is
// TestARegressedJournalSeqResetsTheBoardCache.
func TestARegressedJournalSeqResetsTheSlotLedger(t *testing.T) {
	q, eng, _ := newTestQueue(t)
	ctx := context.Background()

	grantRunner(t, q, eng, "R1", "r1")
	grantRunner(t, q, eng, "R2", "r2")
	if _, err := q.Slots(ctx); err != nil {
		t.Fatal(err)
	}
	before := q.slots.cursor

	// A new file, a runner of its own, seqs from 1 again.
	fresh, err := journal.OpenPath(ctx, eng.Path()+"-fresh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	q.eng = fresh
	grantRunner(t, q, fresh, "R9", "r9")

	got, err := q.Slots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := slotsFromFullFold(t, fresh); !reflect.DeepEqual(got, want) {
		t.Fatalf("Slots after the swap = %+v, want the fresh journal's full fold %+v", got, want)
	}
	for _, s := range got {
		if s.RunID == "R1" || s.RunID == "R2" {
			t.Errorf("the swapped-out journal still served a holder: %+v", s)
		}
	}
	if q.slots.cursor >= before {
		t.Errorf("cursor = %d, want the fresh journal's seq space (below %d)",
			q.slots.cursor, before)
	}
}
