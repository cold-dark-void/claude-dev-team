package chief

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// cdt958RestartScript is the fake Grok host for the correction-restart proof.
// The first runner never reads the correction. The second runner either reads,
// witnesses, and answers it or stays silent for the failed-restart arm.
func cdt958RestartScript(deliver bool) string {
	answer := ""
	if deliver {
		answer = `msg=$(printf '%s' "$s" | sed 's/.*"text":"\([^"]*\)".*/\1/'); ` +
			`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSeamSessionID + `","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"'"$msg"'"}}}}'; ` +
			`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
			`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; `
	}
	return `n=0; if [ -f "$CDT860_SPAWNS" ]; then n=$(wc -l < "$CDT860_SPAWNS"); fi; ` +
		`n=$((n+1)); printf 'spawn %s\n' "$n" >> "$CDT860_SPAWNS"; ` +
		acpHandshakeDrain +
		`sid=1; if [ "$n" != 1 ]; then sid=2; fi; ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"` + grokSeamSessionID + `"}}\n' "$sid"; ` +
		acpMCPInitAnswer +
		`read p; printf '%s\n' "$p" >> "$CDT860_FRAMES"; ` +
		`if [ "$n" = 1 ]; then ` + acpTurnBeginAnswer +
		`printf '%s\n' '` + cdt874IdleTurnEnd + `'; fi; ` +
		`if [ "$n" = 2 ]; then ` + acpTurnBeginAnswer +
		`id=$(printf '%s' "$p" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; fi; ` +
		`printf 'ready %s\n' "$n" >> "$CDT860_PHASE"; ` +
		`if [ "$n" = 1 ]; then sleep 20; else ` +
		`while IFS= read -r s; do printf '%s\n' "$s" >> "$CDT860_FRAMES"; ` +
		`case "$s" in *QUEUED-CORRECTION-958*) ` + answer + `break;; esac; done; sleep 20; fi`
}

type cdt958RestartHarness struct {
	c             *Chief
	seam          *cdt860Seam
	srv           *httptest.Server
	files         cdt860S118Files
	eng           *journal.Engine
	runID         string
	before        *journal.State
	beforeSession string
}

func cdt958NewRestartHarness(t *testing.T, runID string, deliver bool) *cdt958RestartHarness {
	t.Helper()
	eng := newEngineWideStall(t)
	files := cdt860S118Env(t)
	cdt860MidTurnTree(t, time.Now().UTC())
	hostCLI := cdt860S118HostCLI(t, cdt958RestartScript(deliver))
	c, seam := cdt860S118Chief(t, eng, runID, hostCLI, time.Second)
	c.CorrectionDeliveryWait = 5 * time.Second
	seam.A.SteerQueueWait = 250 * time.Millisecond
	seam.A.SteerAnswerWait = 250 * time.Millisecond
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "defect", Title: "CDT-958 correction restart", Text: "the defect premise",
		Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	cdt860AwaitPhase(t, files, 1)
	awaitJournaledSession(t, c, res.RunID)
	return &cdt958RestartHarness{c: c, seam: seam, srv: srv, files: files, eng: eng,
		runID: res.RunID, before: stateOfRun(t, eng, res.RunID),
		beforeSession: SessionIDFromEvents(eventsOf(t, eng, res.RunID))}
}

func (h *cdt958RestartHarness) correct(t *testing.T, message string) {
	t.Helper()
	if err := h.c.Correct(context.Background(), CorrectRequest{RunID: h.runID, Message: message}); err != nil {
		t.Fatalf("queue correction: %v", err)
	}
	cdt855WaitCorrections(t, h.srv, h.runID, 1, CorrectionFailed)
}

func (h *cdt958RestartHarness) scan(t *testing.T) {
	t.Helper()
	if err := h.c.ScanCorrectionRestarts(context.Background()); err != nil {
		t.Fatalf("ScanCorrectionRestarts: %v", err)
	}
}

func (h *cdt958RestartHarness) restartRows(t *testing.T) int {
	t.Helper()
	n := 0
	for _, repair := range stateOfRun(t, h.eng, h.runID).Repairs {
		if repair.Target == cdt958CorrectionRestartTarget+"restart" {
			n++
		}
	}
	return n
}

// MUST/CDT-958 AC1 and AC4: a cancelled-turn session whose correction closes
// undelivered is restarted on the same session, and the replacement correction
// is delivered without an operator suspend or resume.
func TestCDT958RestartsUndeliveredCorrectionOnSameSession(t *testing.T) {
	const runID = "grok-cdt-958-restart"
	const message = "QUEUED-CORRECTION-958 apply the queued correction"
	h := cdt958NewRestartHarness(t, runID, true)
	h.correct(t, message)

	h.scan(t)
	cdt860AwaitPhase(t, h.files, 2)
	got := cdt855WaitCorrections(t, h.srv, h.runID, 2, CorrectionInjected)
	if !strings.Contains(got[1].Message, message) {
		t.Errorf("replacement correction = %+v, want it to carry %q", got[1], message)
	}
	after := stateOfRun(t, h.eng, h.runID)
	if after.RunID != h.before.RunID || after.ClaimCount != h.before.ClaimCount {
		t.Errorf("restart changed run identity: before=%+v after=%+v", h.before, after)
	}
	if h.beforeSession != grokSeamSessionID {
		t.Errorf("session id = %q, want the original %q", h.beforeSession, grokSeamSessionID)
	}
	afterSession := SessionIDFromEvents(eventsOf(t, h.eng, h.runID))
	if afterSession != h.beforeSession {
		t.Errorf("restart changed session id: before=%q after=%q", h.beforeSession, afterSession)
	}
	if n := h.restartRows(t); n != 1 {
		t.Errorf("restart repair rows = %d, want one", n)
	}
	if n := cdt860SpawnCount(t, h.files); n != 2 {
		t.Errorf("runner spawns = %d, want exactly one automatic restart", n)
	}
}

// MUST/CDT-958 AC1 and AC3: a suspend refusal retries without a premature halt.
func TestCDT958SuspendBlockDefersRestartWithoutHalt(t *testing.T) {
	const runID = "grok-cdt-958-suspend-blocked"
	h := cdt958NewRestartHarness(t, runID, true)
	h.correct(t, "QUEUED-CORRECTION-958 retry after the blocker clears")
	h.c.SuspendReport = func(_ context.Context, id string) ([]journal.Blocker, error) {
		if id != runID {
			return nil, nil
		}
		return []journal.Blocker{{Kind: journal.BlockerSubagent, Name: "ic5-impl"}}, nil
	}

	err := h.c.ScanCorrectionRestarts(context.Background())
	if !errors.Is(err, ErrSuspendBlocked) {
		t.Fatalf("ScanCorrectionRestarts with a blocker = %v, want ErrSuspendBlocked", err)
	}
	if st := stateOfRun(t, h.eng, runID); st.Halt != nil {
		t.Fatalf("a refused suspend landed a halt before any restart: %+v", st.Halt)
	}
	if n := cdt860SpawnCount(t, h.files); n != 1 {
		t.Fatalf("runner spawns after refused suspend = %d, want no restart", n)
	}

	h.c.SuspendReport = nil
	h.scan(t)
	cdt860AwaitPhase(t, h.files, 2)
	cdt855WaitCorrections(t, h.srv, h.runID, 2, CorrectionInjected)
	if n := cdt860SpawnCount(t, h.files); n != 2 {
		t.Fatalf("runner spawns after the blocker cleared = %d, want one retry", n)
	}
}

// MUST/CDT-958 AC3: the one redelivery also missing its deadline lands one
// stalled halt with the exact operator detail and stays idempotent.
func TestCDT958FailedRestartLandsOneHalt(t *testing.T) {
	const runID = "grok-cdt-958-failed-restart"
	const message = "QUEUED-CORRECTION-958 correction that still misses"
	h := cdt958NewRestartHarness(t, runID, false)
	h.correct(t, message)

	h.scan(t)
	cdt860AwaitPhase(t, h.files, 2)
	cdt855WaitCorrections(t, h.srv, h.runID, 2, CorrectionFailed)
	h.scan(t)

	st := stateOfRun(t, h.eng, h.runID)
	if st.Name() != "halted:"+run.ReasonStalled || st.Halt == nil ||
		st.Halt.Detail != "correction not delivered after runner restart" {
		t.Fatalf("state = %s halt = %+v, want one exact stalled halt", st.Name(), st.Halt)
	}
	if len(st.Halts) != 1 {
		t.Errorf("halt rows = %d, want exactly one", len(st.Halts))
	}
	if got := servedRuns(t, h.c)[h.runID]; !got.NeedsOperator {
		t.Errorf("halted run needs_operator = false, want true: %+v", got)
	}
	if n := h.restartRows(t); n != 1 {
		t.Errorf("restart repair rows = %d, want one", n)
	}
	if n := cdt860SpawnCount(t, h.files); n != 2 {
		t.Errorf("runner spawns = %d, want no second restart", n)
	}

	h.scan(t)
	after := stateOfRun(t, h.eng, h.runID)
	if len(after.Halts) != 1 || h.restartRows(t) != 1 || cdt860SpawnCount(t, h.files) != 2 {
		t.Errorf("later tick repeated the repair: halts=%d repairs=%d spawns=%d",
			len(after.Halts), h.restartRows(t), cdt860SpawnCount(t, h.files))
	}
	for _, row := range recoveryRowsOf(t, h.eng, h.runID) {
		if row.Step == stepQuestion && strings.Contains(row.Detail, "correction") {
			t.Errorf("failed restart opened a second question row: %+v", row)
		}
	}
}
