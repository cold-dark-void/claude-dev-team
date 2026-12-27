package chief

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt920SeedParked(t *testing.T, eng *journal.Engine, runID, ticket, sessionID string) {
	t.Helper()
	cdt918SeedRunning(t, eng, runID, ticket, cdt918Premise, sessionID)
	st := stateOfRun(t, eng, runID)
	if err := run.New(eng, runID).SuspendClose(context.Background(), st.Owner, st.Token,
		0, "", nil, journal.SuspendPayload{Detail: "CDT-920 fixture suspend"}); err != nil {
		t.Fatalf("suspend %s: %v", runID, err)
	}
}

func TestCDT920DeployResumeSelectsOnlyHighestSuspendedAttempt(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const (
		older = "CDT-920-DEPLOY"
		newer = "CDT-920-DEPLOY-r2"
	)
	cdt920SeedParked(t, eng, older, "CDT-920-DEPLOY", "sess-older")
	cdt920SeedParked(t, eng, newer, "CDT-920-DEPLOY", "sess-newer")
	rel := releaseRef{Version: "v9.9.9", SHA: "0123456789abcdef"}

	_ = c.resumeDeployRuns(context.Background(), rel, []string{older, newer}, nil)
	if got := stateOfRun(t, eng, older).Name(); got != string(journal.StatusSuspended) {
		t.Fatalf("older attempt = %s, want suspended", got)
	}
	if got := stateOfRun(t, eng, newer).Name(); got != string(journal.StatusRunning) {
		t.Fatalf("newer attempt = %s, want running", got)
	}
	for _, call := range ag.recorded() {
		if call.RunID != newer {
			t.Fatalf("deploy resumed %s, want only %s", call.RunID, newer)
		}
	}
	steps := releaseStepsOf(stateOfRun(t, eng, releaseEpisodeRunID(rel.Version)))
	found := false
	for _, step := range steps {
		if step.Step == stepResume && step.Outcome == "skipped" &&
			strings.Contains(step.Detail, newer) && strings.Contains(step.KeyDetail, older) {
			found = true
		}
	}
	if !found {
		t.Fatalf("release episode has no older-attempt skip naming %s: %+v", newer, steps)
	}
}

func TestCDT920DeployResumeSelectsFromAllSuspendedAttempts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		parked  []string
		version string
	}{
		{name: "older outside ids", parked: []string{"CDT-920-ALL-r2"}, version: "v9.9.11"},
		{name: "winner outside ids", parked: []string{"CDT-920-ALL"}, version: "v9.9.12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			ag := &actionsAgent{}
			c := newActionsChief(t, eng, ag)
			const ticket = "CDT-920-ALL"
			const older = ticket
			const newer = ticket + "-r2"
			cdt920SeedParked(t, eng, older, ticket, "sess-older")
			cdt920SeedParked(t, eng, newer, ticket, "sess-newer")
			rel := releaseRef{Version: tc.version, SHA: "0123456789abcdef"}

			_ = c.resumeDeployRuns(context.Background(), rel, tc.parked, nil)
			if got := stateOfRun(t, eng, older).Name(); got != string(journal.StatusSuspended) {
				t.Fatalf("older attempt = %s, want suspended", got)
			}
			if got := stateOfRun(t, eng, newer).Name(); got != string(journal.StatusRunning) {
				t.Fatalf("highest suspended attempt = %s, want running", got)
			}
			for _, call := range ag.recorded() {
				if call.RunID != newer {
					t.Fatalf("deploy resumed %s, want only %s", call.RunID, newer)
				}
			}
			steps := releaseStepsOf(stateOfRun(t, eng, releaseEpisodeRunID(rel.Version)))
			found := false
			for _, step := range steps {
				if step.Step == stepResume && step.Outcome == "skipped" &&
					strings.Contains(step.Detail, newer) && strings.Contains(step.KeyDetail, older) {
					found = true
				}
			}
			if !found {
				t.Fatalf("release episode has no skip for the older suspended attempt: %+v", steps)
			}
		})
	}
}

func TestCDT920DeployResumeSkipsSuspendedBehindLiveAttempt(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const ticket = "CDT-920-LIVE"
	const older = "CDT-920-LIVE"
	const newer = "CDT-920-LIVE-r2"
	cdt920SeedParked(t, eng, older, ticket, "sess-older")
	cdt918SeedRunning(t, eng, newer, ticket, cdt918Premise, "sess-live")
	rel := releaseRef{Version: "v9.9.10", SHA: "0123456789abcdef"}

	_ = c.resumeDeployRuns(context.Background(), rel, []string{older}, nil)
	if got := stateOfRun(t, eng, older).Name(); got != string(journal.StatusSuspended) {
		t.Fatalf("older attempt = %s, want suspended", got)
	}
	if got := len(ag.recorded()); got != 0 {
		t.Fatalf("deploy resume spawned %d calls beside a live attempt", got)
	}
	steps := releaseStepsOf(stateOfRun(t, eng, releaseEpisodeRunID(rel.Version)))
	found := false
	for _, step := range steps {
		if step.Step == stepResume && step.Outcome == "skipped" &&
			strings.Contains(step.Detail, newer) && strings.Contains(step.KeyDetail, older) {
			found = true
		}
	}
	if !found {
		t.Fatalf("release episode has no skip behind the live attempt: %+v", steps)
	}
}

func TestCDT920SuspendClosesSlotWaitAndStaysSuspended(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.Queue = queue.New(eng)
	root, err := journal.MROOT()
	if err != nil {
		t.Fatal(err)
	}
	writeModelMap(t, root, `{"version":1,"concurrency":2,"host_run_limit":{"grok":1}}`)
	ctx := context.Background()

	holder, holderToken := claimAs(t, eng, "CDT-920-HOLDER", "node-agent-1")
	if err := holder.Start(ctx, "node-agent-1", holderToken, takeoverModel); err != nil {
		t.Fatal(err)
	}
	if granted, err := c.Queue.Grant(ctx, "node-agent-1", holderToken, queue.Request{
		RunID: "CDT-920-HOLDER", Runner: "CDT-920-HOLDER", Model: takeoverModel, Host: "grok",
	}); err != nil || !granted {
		t.Fatalf("holder grant = %v, %v", granted, err)
	}

	waiter, waiterToken := claimAs(t, eng, "CDT-920-WAITER", "node-agent-2")
	if err := waiter.Start(ctx, "node-agent-2", waiterToken, takeoverModel); err != nil {
		t.Fatal(err)
	}
	if granted, err := c.Queue.Grant(ctx, "node-agent-2", waiterToken, queue.Request{
		RunID: "CDT-920-WAITER", Runner: "CDT-920-WAITER", Model: takeoverModel, Host: "grok",
	}); err != nil || granted {
		t.Fatalf("waiter grant = %v, %v, want a slot wait", granted, err)
	}
	if got := slotOf(t, eng, "CDT-920-WAITER"); got != queue.SlotWaiting {
		t.Fatalf("waiter slot = %s, want waiting", got)
	}

	if _, err := c.Suspend(ctx, "CDT-920-WAITER", false); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if got := stateOfRun(t, eng, "CDT-920-WAITER").Name(); got != string(journal.StatusSuspended) {
		t.Fatalf("state = %s, want suspended", got)
	}
	if got := slotOf(t, eng, "CDT-920-WAITER"); got != queue.SlotReleased {
		t.Fatalf("slot = %s, want released with the open wait closed", got)
	}
	// A later admission read cannot resurrect the suspended run or its wait.
	_, _ = c.Queue.Grant(ctx, "node-agent-2", waiterToken, queue.Request{
		RunID: "CDT-920-WAITER", Runner: "CDT-920-WAITER", Model: takeoverModel, Host: "grok",
	})
	if got := stateOfRun(t, eng, "CDT-920-WAITER").Name(); got != string(journal.StatusSuspended) {
		t.Fatalf("state after admission = %s, want suspended", got)
	}
	if got := slotOf(t, eng, "CDT-920-WAITER"); got == queue.SlotWaiting || got == queue.SlotHeld {
		t.Fatalf("slot after admission = %s, want no open wait or held slot", got)
	}

	rs, err := c.Run(ctx, "CDT-920-WAITER")
	if err != nil {
		t.Fatal(err)
	}
	if rs.State != string(journal.StatusSuspended) || rs.Slot != queue.SlotReleased {
		t.Fatalf("run status = %s slot %s, want suspended with a released slot", rs.State, rs.Slot)
	}
	runs, err := c.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range runs {
		if row.RunID == "CDT-920-WAITER" && row.State == string(journal.StatusSuspended) {
			found = true
		}
	}
	if !found {
		t.Fatalf("board does not show the suspended waiter: %+v", runs)
	}
	detail, err := c.Detail(ctx, "CDT-920-WAITER")
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != string(journal.StatusSuspended) || detail.Suspend == nil {
		t.Fatalf("detail = %s with suspension %+v, want the suspended row", detail.State, detail.Suspend)
	}
	if _, err := c.TakeoverScan(ctx); err != nil {
		t.Fatalf("next watch tick: %v", err)
	}
	if got := stateOfRun(t, eng, "CDT-920-WAITER").Name(); got != string(journal.StatusSuspended) {
		t.Fatalf("state after watch tick = %s, want suspended", got)
	}
}

func TestCDT920DeployResumeSkipsSupersededHaltedRun(t *testing.T) {
	eng := newEngine(t)
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	const ticket = "CDT-920-UPGRADE"
	cdt918SeedRunning(t, eng, ticket, ticket, cdt918Premise, "sess-old")
	cdt918Halt(t, eng, ticket, run.ReasonPremiseUndelivered)
	cdt920SeedParked(t, eng, ticket+"-r8", ticket, "sess-live")

	_, _ = c.ScanPremiseUndelivered(context.Background())
	if got := stateOfRun(t, eng, ticket).Name(); got != "halted:premise_undelivered" {
		t.Fatalf("older halted attempt = %s, want no resend", got)
	}
	if !cdt920RepairNamed(t, eng, ticket, recoveryTarget(LadderPremiseUndelivered), ticket+"-r8") {
		t.Fatalf("superseded halt was not journaled with the live attempt id")
	}
}

func TestCDT920DeployResumeTestClockIsBounded(t *testing.T) {
	// Keep the release-watch fixtures from depending on a real clock while the
	// resume selection is exercised synchronously.
	c := &Chief{Now: func() time.Time { return time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC) }}
	if c.now().IsZero() {
		t.Fatal("injected clock is zero")
	}
}
