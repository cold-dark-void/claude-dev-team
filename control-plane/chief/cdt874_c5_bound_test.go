package chief

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/shim"
)

// SPEC-058 AC3 (CDT-874-C5): the bounded close of a correction the ADOPTED
// supervision cannot deliver. C4 proved the bound on one chiefd
// (cdt874_c4_test.go); these siblings prove it across a takeover — the
// population the CDT-867 incident left with no supervision at all. The
// correction rides the resume door onto a parked run, the run is taken over on
// the live shim, and the session it lands on is busy: a tool call opened and
// never completed, so neither a boundary frame at/after the queue stamp nor an
// idle reading ever opens the gate. Past SteerQueueWait the adopted
// supervision closes the pair failed, names the bound, pages the operator, and
// writes nothing to the session.
//
// These proofs name the C3/C4 symbols (the queue bound, the shim report's idle
// reading), so they live in their own file: cdt874_c5_test.go is the file that
// has to compile at the epic baseline.

// cdt874C5BoundRunID is the run both bounded siblings drive: each test owns its
// own temp root, journal, and shim, so the ids never meet.
const cdt874C5BoundRunID = "grok-cdt-874-c5-qbnd"

// cdt874C5Bound is the queue bound these siblings pin, and cdt874C5BoundClose
// the reason the close journals at it.
const (
	cdt874C5Bound      = 500 * time.Millisecond
	cdt874C5BoundClose = "no delivery within 500ms: the queued correction was never " +
		"written to the session"
)

// cdt874C5NilIdleConn is an old shim's reading: the fresh Status answer carries
// no idle key at all, so the adoption gets no seed (SPEC-058 AC2's nil case —
// the shim this build shipped before C3).
type cdt874C5NilIdleConn struct{ agent.ShimConn }

func (c *cdt874C5NilIdleConn) Status() (shim.Reply, error) {
	rep, err := c.ShimConn.Status()
	rep.Idle = nil
	return rep, err
}

// cdt874C5BoundTakeover is the sequence both bounded siblings share: a Grok run
// blocked mid-tool-call, parked at the workflow gate, its chiefd's process
// ended on a quiet shutdown, the correction posted through the old chiefd's own
// surface, and the run taken over on the live shim by a fresh chiefd the
// configure step has pinned its queue bound on.
//
// The order is load-bearing (Q4): a parked run's supervisor keeps its lease and
// keeps ticking, so a live chiefd #1 would deliver the intent itself and the
// bound would never be reached.
func cdt874C5BoundTakeover(t *testing.T, msg string,
	configure func(next *Chief, seam *cdt874C5Seam, runnerPID int)) (*Chief, *cdt874C5Seam,
	*cdt874C5Harness, cdt874C5Files, *httptest.Server, int, func()) {
	t.Helper()
	const runID = cdt874C5BoundRunID
	eng := cdt874C5Engine(t)
	files := cdt874C5SetEnv(t)
	h := cdt874C5NewHarness(t, eng, runID)
	hostCLI := cdt874C5HostCLI(t, cdt874C5BlockedScript())

	// Chiefd #1 runs the session into its open tool call, parks, and ends.
	old, oldSeam, cancelOld := cdt874C5Chief(t, eng, runID, hostCLI, files, h)
	oldSeam.A.SteerQueueWait = cdt874C5Bound
	defer cancelOld()
	oldSrv := httptest.NewServer(old.Handler())
	t.Cleanup(oldSrv.Close)
	cdt874C5Start(t, eng, old, runID, files.block)
	cdt874C5AwaitCaptureIdle(t, oldSeam.supervisedCap(), false)

	cdt874C5Park(t, eng, runID, "render-review gate")
	runnerPID := h.cdt874C5RunnerPID(t)
	cancelOld()
	h.cdt874C5AwaitReleased(t)

	// The owed correction: the resume door moves the parked run back to running
	// and the intent row lands, with no supervision left to write it.
	status, body := postStatus(t, oldSrv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+msg+`"}`)
	if status != 202 {
		t.Fatalf("POST the pre-takeover correction = %d %s, want 202", status, body)
	}
	if got := cdt874C5RunState(t, eng, runID); got != "running" {
		t.Fatalf("state after the pre-takeover correction = %q, want running", got)
	}
	if got := cdt874C5SteerOutcomes(t, eng, runID); len(got) != 0 {
		t.Fatalf("steer outcome rows before the takeover = %v, want none", got)
	}
	beforeIntents := startIntents(t, eng, runID)
	cdt855TMarkSupervisorGone(t, runID)

	// Chiefd #2 takes the run over.
	next, seam, cancelNext := cdt874C5Chief(t, eng, runID, hostCLI, files, h)
	next.Now = takeoverClock(cdt855TScanClock)
	configure(next, seam, runnerPID)
	srv := httptest.NewServer(next.Handler())
	t.Cleanup(srv.Close)
	restore := cdt855TOwnerGone(t)
	rep, err := next.TakeoverScan(t.Context())
	restore()
	if err != nil {
		t.Fatalf("TakeoverScan: %v", err)
	}
	if got := runIDsOf(rep.Taken); strings.Join(got, ",") != runID {
		t.Fatalf("taken = %v, want the run with the live shim (%s)", got, joinReport(rep))
	}
	if got := startIntents(t, eng, runID); got != beforeIntents {
		t.Errorf("spawn intents = %d, want %d: the reattach spends no attempt",
			got, beforeIntents)
	}
	return next, seam, h, files, srv, runnerPID, cancelNext
}

// cdt874C5AssertBoundClose is AC3's reading, proved the same way for the seeded
// busy session and the old-shim nil case: the pair closed failed at the bound
// with the named reason, one outcome row carries the intent's own request id,
// both run surfaces page the operator over a run that stays running, no halt
// row lands beyond the run's own park, and the child received no frame at all.
func cdt874C5AssertBoundClose(t *testing.T, c *Chief, srv *httptest.Server,
	files cdt874C5Files, msg string, postedAt time.Time) {
	t.Helper()
	const runID = cdt874C5BoundRunID
	eng := c.eng

	got := cdt855WaitCorrections(t, srv, runID, 1, CorrectionFailed)[0]
	if d := time.Since(postedAt); d > 5*time.Second {
		t.Errorf("the queue-bound close took %s after the POST, want within the bound+margin", d)
	}
	if got.Error != cdt874C5BoundClose {
		t.Errorf("failed correction error = %q, want %q", got.Error, cdt874C5BoundClose)
	}
	if !strings.HasPrefix(got.Error, agent.SteerQueueBoundPrefix) {
		t.Errorf("error %q does not start with SteerQueueBoundPrefix %q",
			got.Error, agent.SteerQueueBoundPrefix)
	}
	if got.At == "" || got.QueuedTS == "" || got.At < got.QueuedTS {
		t.Errorf("failed correction = %+v, want at >= queued_ts", got)
	}

	// The journal pair: one outcome row, delivered:false, the named reason, and
	// the request id the intent's own frame carries.
	intents := cdt874C5SteerIntents(t, eng, runID)
	if len(intents) != 1 {
		t.Fatalf("steer intents = %+v, want the one owed intent", intents)
	}
	outcomes := cdt874C5SteerOutcomes(t, eng, runID)
	if len(outcomes) != 1 {
		t.Fatalf("steer outcome rows = %v, want exactly one for the owed intent", outcomes)
	}
	payload := outcomes[intents[0].Seq]
	if payload == nil {
		t.Fatalf("the outcome rows %v do not pair with intent %d", outcomes, intents[0].Seq)
	}
	if payload["delivered"] != false {
		t.Errorf("steer outcome = %v, want delivered:false", payload)
	}
	if payload["error"] != cdt874C5BoundClose {
		t.Errorf("steer outcome error = %v, want %q", payload["error"], cdt874C5BoundClose)
	}
	if rid, _ := payload["request_id"].(float64); int(rid) != intents[0].FrameID ||
		intents[0].FrameID <= cdt855HeldFloor {
		t.Errorf("outcome request_id = %v, want the intent frame id %d",
			payload["request_id"], intents[0].FrameID)
	}

	// Both run surfaces page the operator; the run stays running.
	var detail struct {
		State         string          `json:"state"`
		NeedsOperator bool            `json:"needs_operator"`
		Corrections   []apiCorrection `json:"corrections"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs/"+runID), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.State != "running" {
		t.Errorf("detail state = %q, want running: the bound closes a correction, never a run",
			detail.State)
	}
	if !detail.NeedsOperator {
		t.Error("detail needs_operator = false, want true: a live run with a failed " +
			"correction pages the operator")
	}
	if len(detail.Corrections) != 1 || detail.Corrections[0].State != CorrectionFailed {
		t.Errorf("detail corrections = %+v, want the one failed pair", detail.Corrections)
	}
	var list struct {
		Runs []struct {
			RunID         string `json:"run_id"`
			State         string `json:"state"`
			NeedsOperator bool   `json:"needs_operator"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range list.Runs {
		if r.RunID != runID {
			continue
		}
		found = true
		if r.State != "running" {
			t.Errorf("list row state = %q, want running", r.State)
		}
		if !r.NeedsOperator {
			t.Error("list row needs_operator = false, want true (GET /v1/runs)")
		}
	}
	if !found {
		t.Fatalf("GET /v1/runs carries no row for %s", runID)
	}

	// The closed vocabulary is unchanged and the session was never spoken to: no
	// halt row beyond the run's own park, and no frame carrying the correction.
	if n := cdt874C5HaltRows(t, eng, runID); n != 0 {
		t.Errorf("the queue-bound close wrote %d halt rows, want none", n)
	}
	lines := cdt855RLines(t, files.frames)
	for _, l := range lines {
		if strings.Contains(l, msg) {
			t.Errorf("the bounded close wrote the correction to the child: %q", l)
		}
	}
	if len(lines) != 1 {
		t.Errorf("the session consumed %v, want the premise alone", lines)
	}
}

// TestCdt874C5AdoptedBusySessionCorrectionClosesAtShortBound is SPEC-058 AC3 on
// the adopted supervision: the shim's own reading says the session is not idle
// (a tool call stands open), that reading rides the reattach as the seed, the
// gate never opens, and SteerQueueWait past the queue stamp closes the pair
// failed — the correction CDT-867 left queued forever now names its bound and
// pages the operator inside seconds.
func TestCdt874C5AdoptedBusySessionCorrectionClosesAtShortBound(t *testing.T) {
	const msg = "STEER-C5-QBND-874 the correction the adopted run cannot deliver"
	next, seam, h, files, srv, _, stop := cdt874C5BoundTakeover(t, msg,
		func(n *Chief, s *cdt874C5Seam, _ int) {
			s.A.SteerQueueWait = cdt874C5Bound
		})
	defer stop()

	// The reattach rode the real probe: the shim's reading is a named false, and
	// the adopted capture carries it with no turn-end stamp of its own.
	entry := seam.entryReading()
	if entry.cap == nil {
		t.Fatal("the reattach handed AdoptSupervise no capture")
	}
	if !entry.named || entry.idle {
		t.Errorf("the adopted capture read idle=(%v,%v) at entry, want (false,true): the "+
			"shim's reading for a blocked session was not seeded", entry.idle, entry.named)
	}
	if entry.turnTS != "" {
		t.Errorf("the adopted capture's turn-end stamp at entry = %q, want \"\"", entry.turnTS)
	}
	if rep := h.cdt874C5Status(); rep["idle"] != false {
		t.Errorf("the shim reads idle=%v for the blocked session, want false", rep["idle"])
	}

	cdt874C5AssertBoundClose(t, next, srv, files, msg, time.Now())
}

// TestCdt874C5OldShimNilIdleClosesQueuedCorrectionAtShortBound is the fidelity
// case for a shim this build shipped before C3 (SPEC-058 AC2's nil reading):
// the probe names no idle reading and the adoption's fresh Status names none
// either, so the reattached capture gets no seed. The reading stays unnamed and
// not-idle, the gate stays closed for a blocked session, and the owed
// correction takes the same bounded failed close — an old shim is never a worse
// outcome than the pre-shim build, and never a fabricated delivery.
func TestCdt874C5OldShimNilIdleClosesQueuedCorrectionAtShortBound(t *testing.T) {
	const msg = "STEER-C5-NILIDLE-874 the correction an old shim cannot deliver"
	next, seam, _, files, srv, _, stop := cdt874C5BoundTakeover(t, msg,
		func(n *Chief, s *cdt874C5Seam, runnerPID int) {
			s.A.SteerQueueWait = cdt874C5Bound
			// The pre-C3 shim: its probe report carries no idle reading, and the
			// reattach's fresh Status answer strips the key as well.
			n.Shims = newFakeShims(map[string]ShimReport{
				cdt874C5BoundRunID: {Version: ShimProtocolVersion, PID: runnerPID,
					Owner: n.journalPath()},
			})
			s.runner.Attach = func(id string) (agent.ShimConn, error) {
				c, err := shim.DialBound(id, 5*time.Second)
				if err != nil {
					return nil, err
				}
				return &cdt874C5NilIdleConn{
					ShimConn: &cdt874C5RetryConn{ShimConn: c},
				}, nil
			}
		})
	defer stop()

	// No seed reached the reattached capture: the reading it carries is the
	// capture's own start, with no stamp of any frame it decoded.
	entry := seam.entryReading()
	if entry.cap == nil {
		t.Fatal("the reattach handed AdoptSupervise no capture")
	}
	if entry.idle {
		t.Errorf("the adopted capture reads idle at entry with no shim reading to seed it: %+v",
			entry)
	}
	if entry.turnTS != "" {
		t.Errorf("the adopted capture's turn-end stamp at entry = %q, want \"\"", entry.turnTS)
	}

	cdt874C5AssertBoundClose(t, next, srv, files, msg, time.Now())
}
