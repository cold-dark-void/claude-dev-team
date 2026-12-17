package queue

import (
	"context"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// parkRun parks a held run through the machine's own fold, the shape
// Chief.Suspend uses: the slot release lands inside the same transaction as
// the run_suspended row (SPEC-054 AC5, SPEC-044 CDT-838 AC1).
func parkRun(t *testing.T, q *Queue, eng *journal.Engine, runID string, token int64) {
	t.Helper()
	m := run.New(eng, runID)
	m.Slots = q
	err := m.SuspendClose(context.Background(), "runner-a", token, 0, "", nil,
		journal.SuspendPayload{Detail: "suspended by the operator"})
	if err != nil {
		t.Fatalf("SuspendClose %s: %v", runID, err)
	}
}

// resumeRun moves a parked run back to running the way the resume verb does:
// a fresh lease through Claim (which writes no run_claimed row for a run that
// is not new) and the no-budget resume edge (SPEC-054 AC2). It returns the
// fresh token the queue's verbs are checked against.
func resumeRun(t *testing.T, eng *journal.Engine, runID string) int64 {
	t.Helper()
	ctx := context.Background()
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, "runner-a", "T-"+runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatalf("Claim %s: %v", runID, err)
	}
	if err := m.ResumeSuspended(ctx, "runner-a", token); err != nil {
		t.Fatalf("ResumeSuspended %s: %v", runID, err)
	}
	st, err := m.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != journal.StatusRunning {
		t.Fatalf("state after the resume = %q, want running", st.Name())
	}
	return token
}

// intentRowOf is the newest intent row of one effect, decoded into the
// queue's own intent payload.
func intentRowOf(t *testing.T, eng *journal.Engine, runID, effect string, into any) {
	t.Helper()
	ev, ef := lastEffectRow(t, eng, runID, effect)
	if err := jsonUnmarshal(ef.Intent, into); err != nil {
		t.Fatalf("decode the %s intent of %s: %v (row %d)", effect, runID, err, ev.Seq)
	}
}

// AC5 (SPEC-054): a suspended run is a free run. The park's own transaction
// gave its slot back, so the resumed run asks for a slot afresh — and when a
// cap refuses it, the wait is the queue's own waiting row: journaled as
// slot.wait and carried by the status surface the /v1/queue verb serves.
func TestResumeFromSuspendedAsksForASlotAndWaits(t *testing.T) {
	q, eng, root := newTestQueue(t)
	ctx := context.Background()
	writeMap(t, root, ".claude/dev-team/models.local.json",
		`{"version":1,"host_run_limit":{"testhost":1}}`)

	parked, other := "RES-1", "RES-2"
	_, tokA := heldRun(t, q, eng, parked)

	// The park releases the held slot in its own fold: the parked run is a
	// free run, so the host's one slot is open for the next requester.
	parkRun(t, q, eng, parked, tokA)
	if got := stateOf(t, q, parked, parked); got != SlotReleased {
		t.Fatalf("parked run slot = %q, want released", got)
	}
	tokB := claim(t, eng, other)
	granted, err := q.Grant(ctx, "runner-a", tokB, hostRequest(other, "sonnet", "testhost"))
	if err != nil || !granted {
		t.Fatalf("Grant %s on the freed slot: granted %v err %v, want granted", other, granted, err)
	}

	// The resume takes the no-budget edge, then asks for a slot as a fresh
	// requester. The host cap of 1 is full, so the grant refuses.
	tokA2 := resumeRun(t, eng, parked)
	granted, err = q.Grant(ctx, "runner-a", tokA2, hostRequest(parked, "sonnet", "testhost"))
	if err != nil {
		t.Fatalf("the resumed run's Grant: %v", err)
	}
	if granted {
		t.Fatal("the resumed run's Grant: want refused by the host cap")
	}
	if got := stateOf(t, q, parked, parked); got != SlotWaiting {
		t.Fatalf("resumed run slot = %q, want waiting", got)
	}

	// The wait is a journaled row naming the runner, the model, and the host
	// the resumed run waits on.
	var wi waitIntent
	intentRowOf(t, eng, parked, EffectWait, &wi)
	if wi.Runner != parked || wi.Model != "sonnet" || wi.Host != "testhost" {
		t.Fatalf("slot.wait intent = %+v, want %s/sonnet/testhost", wi, parked)
	}

	// The other run gives its slot back: the resumed run's next grant is
	// admitted, and its open wait pair closes with granted true.
	if err := q.Release(ctx, "runner-a", tokB, hostRequest(other, "sonnet", "testhost")); err != nil {
		t.Fatalf("Release %s: %v", other, err)
	}
	granted, err = q.Grant(ctx, "runner-a", tokA2, hostRequest(parked, "sonnet", "testhost"))
	if err != nil || !granted {
		t.Fatalf("the resumed run after the release: granted %v err %v, want granted", granted, err)
	}
	if got := stateOf(t, q, parked, parked); got != SlotHeld {
		t.Fatalf("resumed run slot = %q, want held", got)
	}
	st, err := eng.RunState(ctx, parked)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.PendingEffects()) != 0 {
		t.Fatalf("the resumed run carries %d pending effects, want the wait closed",
			len(st.PendingEffects()))
	}
}

// AC5 (SPEC-054): the park never advances a cap. The rows a parked run leaves
// behind count zero held slots on its host, so every later requester on that
// host is admitted in turn — the ledger folds the park's release.
func TestParkedRunCountsNoSlotOnItsHost(t *testing.T) {
	q, eng, root := newTestQueue(t)
	ctx := context.Background()
	writeMap(t, root, ".claude/dev-team/models.local.json",
		`{"version":1,"host_run_limit":{"testhost":1}}`)

	first := "PARK-1"
	_, tok1 := heldRun(t, q, eng, first)
	parkRun(t, q, eng, first, tok1)

	for _, runID := range []string{"PARK-2", "PARK-3"} {
		tok := claim(t, eng, runID)
		granted, err := q.Grant(ctx, "runner-a", tok, hostRequest(runID, "sonnet", "testhost"))
		if err != nil || !granted {
			t.Fatalf("Grant %s: granted %v err %v, want granted", runID, granted, err)
		}
		if err := q.Release(ctx, "runner-a", tok, hostRequest(runID, "sonnet", "testhost")); err != nil {
			t.Fatalf("Release %s: %v", runID, err)
		}
	}
}
