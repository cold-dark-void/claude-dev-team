package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// The SPEC-057 CDT-855-C2 proof (CDT-857): the corrections state surface is
// read-only. GET /v1/runs/{run}/corrections answers 200 with the projection the
// detail array already serves, a GET writes no journal row, and a terminal run
// never serves queued — the closed reading lands without a read-side write.

// cdt857Surface is the shape GET /v1/runs/{run}/corrections answers: the run's
// id and the same correction projection the detail array carries.
type cdt857Surface struct {
	RunID       string          `json:"run_id"`
	Corrections []apiCorrection `json:"corrections"`
}

// cdt857RouteCorrections reads the corrections route, failing on a non-200 —
// the 405 the ticket names is what this read refuses.
func cdt857RouteCorrections(t *testing.T, srv *httptest.Server, runID string) []apiCorrection {
	t.Helper()
	status, body := getStatus(t, srv, "/v1/runs/"+runID+"/corrections")
	if status != 200 {
		t.Fatalf("GET /v1/runs/%s/corrections = %d %s, want 200 (AC5: the route answers)",
			runID, status, body)
	}
	var got cdt857Surface
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.RunID != runID {
		t.Errorf("corrections route run_id = %q, want %q", got.RunID, runID)
	}
	return got.Corrections
}

// cdt857ListCorrections reads the corrections array of one run's row on
// GET /v1/runs.
func cdt857ListCorrections(t *testing.T, srv *httptest.Server, runID string) []apiCorrection {
	t.Helper()
	var list struct {
		Runs []struct {
			RunID       string          `json:"run_id"`
			Corrections []apiCorrection `json:"corrections"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &list); err != nil {
		t.Fatal(err)
	}
	for _, r := range list.Runs {
		if r.RunID == runID {
			return r.Corrections
		}
	}
	t.Fatalf("GET /v1/runs carries no row for %s", runID)
	return nil
}

// cdt857AssertFieldsMatch compares two correction queues field by field — the
// projection parity AC5 names: state, at, queued_ts, error, n, seq, message.
func cdt857AssertFieldsMatch(t *testing.T, runID, from string, route, array []apiCorrection) {
	t.Helper()
	if len(route) != len(array) {
		t.Fatalf("%s carries %d corrections, the detail array carries %d (run %s)",
			from, len(route), len(array), runID)
	}
	for i := range route {
		got, want := route[i], array[i]
		for _, f := range []struct{ name, got, want string }{
			{"state", got.State, want.State},
			{"at", got.At, want.At},
			{"queued_ts", got.QueuedTS, want.QueuedTS},
			{"error", got.Error, want.Error},
			{"message", got.Message, want.Message},
			{"seq", strconv.FormatInt(got.Seq, 10), strconv.FormatInt(want.Seq, 10)},
			{"n", strconv.Itoa(got.Number), strconv.Itoa(want.Number)},
		} {
			if f.got != f.want {
				t.Errorf("correction %d %s on %s = %q, the detail array reads %q (run %s)",
					i+1, f.name, from, f.got, f.want, runID)
			}
		}
	}
}

// cdt857JournalSnapshot is the whole journal as one string: every row, in seq
// order, with its payload. A read that wrote a row moves this string.
func cdt857JournalSnapshot(t *testing.T, eng *journal.Engine) string {
	t.Helper()
	rows, err := eng.AllEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, ev := range rows {
		fmt.Fprintf(&b, "%d|%s|%s|%s|%s|%s\n", ev.Seq, ev.TS, ev.RunID, ev.Kind,
			ev.IdempotencyKey, ev.Payload)
	}
	return b.String()
}

// cdt857SteerSnapshot is the correction half of the journal: every agent.steer
// row with its payload, plus the replayed effects. A supervised run keeps
// journalling liveness rows, so the live proof scopes the comparison to the
// rows the corrections surface could write.
func cdt857SteerSnapshot(t *testing.T, eng *journal.Engine, runID string) string {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, ev := range rows {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef struct {
			Effect    string          `json:"effect"`
			Outcome   json.RawMessage `json:"outcome"`
			IntentSeq int64           `json:"intent_seq"`
		}
		if json.Unmarshal(ev.Payload, &ef) != nil || ef.Effect != agent.EffectSteer {
			continue
		}
		fmt.Fprintf(&b, "%d|%s|%s|%s\n", ev.Seq, ev.TS, ev.IdempotencyKey, ev.Payload)
	}
	st, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&b, "effects=%+v", correctionReports(st, nil, "", "", ""))
	return b.String()
}

// cdt857ReadsWriteNothing serves every corrections surface repeatedly and
// proves the journal, the served queue, and the replayed state come back
// identical — AC5's "the GET writes no journal row and no correction state".
func cdt857ReadsWriteNothing(t *testing.T, eng *journal.Engine, srv *httptest.Server,
	runID string) {
	t.Helper()
	before := cdt857JournalSnapshot(t, eng)
	beforeSeq, err := journal.MaxSeq(context.Background(), eng)
	if err != nil {
		t.Fatal(err)
	}
	beforeQueue := correctionsOf(t, srv, runID)
	beforeState, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		cdt857RouteCorrections(t, srv, runID)
		correctionsOf(t, srv, runID)
		cdt857ListCorrections(t, srv, runID)
	}
	after := cdt857JournalSnapshot(t, eng)
	if after != before {
		t.Errorf("the corrections GETs wrote to the journal:\nbefore=%safter=%s", before, after)
	}
	afterSeq, err := journal.MaxSeq(context.Background(), eng)
	if err != nil {
		t.Fatal(err)
	}
	if afterSeq != beforeSeq {
		t.Errorf("journal seq = %d after the GETs, was %d", afterSeq, beforeSeq)
	}
	if got := correctionsOf(t, srv, runID); !reflect.DeepEqual(got, beforeQueue) {
		t.Errorf("the served queue moved across the GETs: before=%+v after=%+v", beforeQueue, got)
	}
	afterState, err := eng.RunState(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterState.Effects, beforeState.Effects) {
		t.Errorf("the replayed effects moved across the GETs:\nbefore=%+v\nafter=%+v",
			beforeState.Effects, afterState.Effects)
	}
}

// cdt857ReadsWriteNothingLive is the live-run form of the proof: the journal
// comparison is scoped to the correction rows and the replayed effects, so the
// supervisor's own liveness rows cannot turn it red.
func cdt857ReadsWriteNothingLive(t *testing.T, eng *journal.Engine, srv *httptest.Server,
	runID string) {
	t.Helper()
	before := cdt857SteerSnapshot(t, eng, runID)
	beforeQueue := correctionsOf(t, srv, runID)
	for i := 0; i < 3; i++ {
		cdt857RouteCorrections(t, srv, runID)
		correctionsOf(t, srv, runID)
		cdt857ListCorrections(t, srv, runID)
	}
	if after := cdt857SteerSnapshot(t, eng, runID); after != before {
		t.Errorf("the corrections GETs wrote correction rows:\nbefore=%safter=%s", before, after)
	}
	if got := correctionsOf(t, srv, runID); !reflect.DeepEqual(got, beforeQueue) {
		t.Errorf("the served queue moved across the GETs: before=%+v after=%+v", beforeQueue, got)
	}
}

// cdt857SteeredRun builds one running run whose journal carries the three
// correction states the projection names: queued (an open pair), injected (the
// host answered), and failed (a closed write).
func cdt857SteeredRun(t *testing.T, runID string) (*journal.Engine, *Chief) {
	t.Helper()
	eng := newEngineWideStall(t)
	ctx := context.Background()
	const owner = "chief-cdt857"
	m := run.New(eng, runID)
	token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
		t.Fatal(err)
	}
	key := func(n int) string { return "agent:steer:" + runID + "#" + strconv.Itoa(n) }
	if _, _, err := m.Intent(ctx, owner, token, key(1), agent.EffectSteer,
		map[string]any{"message": "queued, not dropped"}); err != nil {
		t.Fatal(err)
	}
	seq, _, err := m.Intent(ctx, owner, token, key(2), agent.EffectSteer,
		map[string]any{"message": "injected one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, agent.EffectSteer, map[string]any{
		"delivered": true, "injected": true, "at": "2026-12-17T10:00:02Z",
		"request_id": 9}); err != nil {
		t.Fatal(err)
	}
	seq, _, err = m.Intent(ctx, owner, token, key(3), agent.EffectSteer,
		map[string]any{"message": "failed one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Outcome(ctx, owner, token, seq, agent.EffectSteer, map[string]any{
		"delivered": false, "error": "write: broken pipe"}); err != nil {
		t.Fatal(err)
	}
	c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(
		&agent.Agent{Runner: agent.Native{Stderr: io.Discard}})})
	return eng, c
}

// TestCorrectionsRouteAnswers200WithTheDetailProjection proves AC5's parity:
// the route answers 200 (today's 405 is the defect) and every field of every
// entry matches the corrections array on GET /v1/runs/{run} and GET /v1/runs.
// The served states stay inside the closed queue vocabulary.
func TestCorrectionsRouteAnswers200WithTheDetailProjection(t *testing.T) {
	const runID = "CDT-857-parity"
	eng, c := cdt857SteeredRun(t, runID)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	route := cdt857RouteCorrections(t, srv, runID)
	array := correctionsOf(t, srv, runID)
	if len(array) != 3 {
		t.Fatalf("the detail array carries %d corrections, want the three pairs: %+v",
			len(array), array)
	}
	if len(route) != 3 {
		t.Fatalf("the corrections route carries %d corrections, want the three pairs: %+v",
			len(route), route)
	}
	cdt857AssertFieldsMatch(t, runID, "GET /v1/runs/{run}/corrections", route, array)
	cdt857AssertFieldsMatch(t, runID, "GET /v1/runs", cdt857ListCorrections(t, srv, runID), array)

	// The projection names the states the pairs reached, in the closed vocabulary.
	wantState := []string{CorrectionQueued, CorrectionInjected, CorrectionFailed}
	for i, w := range wantState {
		if route[i].State != w {
			t.Errorf("route correction %d state = %q, want %q", i+1, route[i].State, w)
		}
	}
	for _, cs := range [][]apiCorrection{route, array} {
		for i, cs1 := range cs {
			switch cs1.State {
			case CorrectionQueued, CorrectionInjected, CorrectionFailed:
			default:
				t.Errorf("correction %d reads state %q, outside the closed vocabulary",
					i+1, cs1.State)
			}
		}
	}
	// The injected pair carries its landing stamp; the failed pair its cause.
	if route[1].At != "2026-12-17T10:00:02Z" || route[1].QueuedTS == "" {
		t.Errorf("injected correction on the route = %+v, want the answer stamp and the queue stamp",
			route[1])
	}
	if route[2].Error != "write: broken pipe" || route[2].At == "" {
		t.Errorf("failed correction on the route = %+v, want the cause and the close stamp",
			route[2])
	}
	cdt857ReadsWriteNothing(t, eng, srv, runID)
}

// TestTerminalRunNeverServesQueuedCorrections proves AC5's closed reading on a
// journal that carries an open pair under a terminal row — the CDT-834 shape.
// Both run surfaces read failed with the run-end reason, and the reads write
// nothing: no outcome row lands, so no write rides the GET.
func TestTerminalRunNeverServesQueuedCorrections(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(t *testing.T, m *run.Machine, ctx context.Context, owner string, token int64)
	}{
		{"completed", func(t *testing.T, m *run.Machine, ctx context.Context, owner string, token int64) {
			t.Helper()
			if err := m.Complete(ctx, owner, token, "the run shipped", nil); err != nil {
				t.Fatal(err)
			}
		}},
		{"failed", func(t *testing.T, m *run.Machine, ctx context.Context, owner string, token int64) {
			t.Helper()
			if err := m.Fail(ctx, owner, token, "the runner exited"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runID := "CDT-857-terminal-" + tc.name
			eng := newEngineWideStall(t)
			ctx := context.Background()
			const owner = "chief-cdt857"
			m := run.New(eng, runID)
			token, err := m.Claim(ctx, owner, runID, "orchestrate", "sonnet")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Start(ctx, owner, token, "sonnet"); err != nil {
				t.Fatal(err)
			}
			// The incident's row: an agent.steer intent the run ended on with
			// no outcome of its own.
			if _, _, err := m.Intent(ctx, owner, token,
				"agent:steer:"+runID+"#1", agent.EffectSteer,
				map[string]any{"message": "queued at the run end"}); err != nil {
				t.Fatal(err)
			}
			tc.close(t, m, ctx, owner, token)

			st, err := eng.RunState(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			if !st.IsTerminal() {
				t.Fatalf("state = %s, want a terminal run", st.Name())
			}

			c := NewWithAdapter(eng, &hostadapter.Adapter{Agent: hostadapter.NewClient(
				&agent.Agent{Runner: agent.Native{Stderr: io.Discard}})})
			srv := httptest.NewServer(c.Handler())
			defer srv.Close()

			route := cdt857RouteCorrections(t, srv, runID)
			array := correctionsOf(t, srv, runID)
			if len(route) != 1 || len(array) != 1 {
				t.Fatalf("route=%+v array=%+v, want one queued-under-terminal pair",
					route, array)
			}
			for _, got := range []apiCorrection{route[0], array[0]} {
				if got.State == CorrectionQueued {
					t.Errorf("a terminal run serves a queued correction: %+v", got)
				}
				if got.State != CorrectionFailed || got.Error != agent.SteerRunEndedReason {
					t.Errorf("terminal correction = %+v, want failed with %q",
						got, agent.SteerRunEndedReason)
				}
			}
			cdt857AssertFieldsMatch(t, runID, "GET /v1/runs/{run}/corrections", route, array)
			cdt857AssertFieldsMatch(t, runID, "GET /v1/runs",
				cdt857ListCorrections(t, srv, runID), array)

			// The closed reading is a read-side fold: it writes no outcome row.
			cdt857ReadsWriteNothing(t, eng, srv, runID)
			rows, err := eng.Events(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			for _, ev := range rows {
				if ev.Kind == journal.KindRunHalted {
					t.Errorf("a corrections read halted the run: %s %s", ev.Kind, ev.Payload)
				}
				if !knownKind(ev.Kind) {
					t.Errorf("the journal carries the unknown kind %q", ev.Kind)
				}
			}
		})
	}
}

// knownKind reports whether a row's kind is in the journal's closed event set —
// the corrections surface adds no kind (AC5).
func knownKind(k journal.Kind) bool {
	for _, one := range journal.AllKinds {
		if one == k {
			return true
		}
	}
	return false
}

// cdt857AwaitParity waits for the live queue to reach n entries in wantState
// with all three surfaces answering the same projection.
func cdt857AwaitParity(t *testing.T, srv *httptest.Server, runID string,
	n int, wantState string) []apiCorrection {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	var route, array, list []apiCorrection
	for {
		array = correctionsOf(t, srv, runID)
		route = cdt857RouteCorrections(t, srv, runID)
		list = cdt857ListCorrections(t, srv, runID)
		if len(array) == n && array[n-1].State == wantState &&
			reflect.DeepEqual(route, array) && reflect.DeepEqual(list, array) {
			return array
		}
		if time.Now().After(deadline) {
			t.Fatalf("the surfaces never agreed on n=%d state=%s:\narray=%+v\nroute=%+v\nlist=%+v",
				n, wantState, array, route, list)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

// TestCorrectionsSurfaceParitySurvivesTheLiveSteerPath proves the same AC5
// reading on a live run: the route answers 200 where the incident read 405, the
// three surfaces agree through queued, injected, and the terminal reading, and
// the GETs write no journal row.
func TestCorrectionsSurfaceParitySurvivesTheLiveSteerPath(t *testing.T) {
	const runID = "grok-cdt-857-surface"
	const message = "STEER-ECHO-857 read the surface"
	eng := newEngineWideStall(t)
	dir := t.TempDir()
	blockOut := filepath.Join(dir, "block.marker")
	t.Setenv("CDT855_PREMISE_OUT", filepath.Join(dir, "premise.txt"))
	t.Setenv("CDT855_STEER_OUT", filepath.Join(dir, "steer.txt"))
	t.Setenv("CDT855_ECHO_OUT", filepath.Join(dir, "echo.txt"))
	t.Setenv("CDT855_BLOCK_OUT", blockOut)

	script := cdt855Prelude("2.0") +
		`read s; printf '%s\n' "$s" > "$CDT855_STEER_OUT"; ` +
		`id=$(printf '%s' "$s" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
		`printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"; ` +
		`sleep 0.6; ` +
		`printf '%s\n' '` + cdt855ToolOpen + `'; printf '%s\n' '` + cdt855ToolDone + `'; ` +
		`sleep 0.3; ` +
		`printf '%s\n' '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` +
		grokSeamSessionID + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Orchestration complete for ` +
		runID + `\n"}}}}'; ` +
		`sleep 20`

	c := cdt855Chief(t, eng, runID, script, 0)
	cdt855Start(t, eng, c, runID, blockOut)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	// The 405 of the incident: a route that answers with the projection.
	if status, body := getStatus(t, srv, "/v1/runs/"+runID+"/corrections"); status != 200 {
		t.Fatalf("GET /v1/runs/%s/corrections = %d %s, want 200", runID, status, body)
	}
	if status, body := postStatus(t, srv, "/v1/runs/"+runID+"/corrections",
		`{"message":"`+message+`"}`); status != 202 {
		t.Fatalf("POST corrections = %d %s, want 202", status, body)
	}

	// Queued: the three surfaces agree and the reads write no row.
	cdt857AwaitParity(t, srv, runID, 1, CorrectionQueued)
	cdt857ReadsWriteNothingLive(t, eng, srv, runID)

	// Injected on the host's answer: the same projection on all three.
	cdt857AwaitParity(t, srv, runID, 1, CorrectionInjected)
	cdt857ReadsWriteNothingLive(t, eng, srv, runID)

	// The terminal reading: no surface serves queued, none writes.
	cdt855WaitCompleted(t, c, eng, runID)
	after := cdt857AwaitParity(t, srv, runID, 1, CorrectionInjected)
	if after[0].State == CorrectionQueued {
		t.Errorf("the terminal run serves a queued correction: %+v", after[0])
	}
	cdt857ReadsWriteNothingLive(t, eng, srv, runID)
}
