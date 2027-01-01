package chief

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// MUST AC2: the runs snapshot names the journal sequence its fold reached.
func TestCDT959RunsSnapshotCarriesFoldedSequence(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	first := appendRow(t, eng, "CDT-959-snapshot", journal.KindRunClaimed,
		map[string]any{"owner": "node-agent-1", "token": 1, "ticket": "CDT-959",
			"workflow": "orchestrate", "model": "sonnet"})
	second := appendRow(t, eng, "CDT-959-snapshot", journal.KindRunStarted,
		map[string]any{"stall_limit_s": 3600})
	if second <= first {
		t.Fatalf("test rows are not ascending: %d, %d", first, second)
	}

	for _, want := range []int64{second} {
		var doc struct {
			Seq  int64             `json:"seq"`
			Runs []json.RawMessage `json:"runs"`
		}
		if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Seq != want {
			t.Errorf("GET /v1/runs seq = %d, want the folded journal seq %d", doc.Seq, want)
		}
		if len(doc.Runs) == 0 {
			t.Error("GET /v1/runs carried no run rows")
		}
	}

	third := appendRow(t, eng, "CDT-959-snapshot", journal.KindHeartbeat,
		map[string]any{"n": 3})
	var doc struct {
		Seq int64 `json:"seq"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Seq != third {
		t.Errorf("the next snapshot seq = %d, want the new folded seq %d", doc.Seq, third)
	}
}

// MUST AC2: a full-read fallback with rows never opens the stream at seq 0.
func TestCDT959RunsSnapshotFallbackNeverServesSeqZero(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	appendRow(t, eng, "CDT-959-fallback", journal.KindRunClaimed,
		map[string]any{"owner": "node-agent-1", "token": 1, "ticket": "CDT-959"})
	c.boardMaxSeqFn = func(ctx context.Context) (int64, error) {
		return 0, errors.New("injected board read failure")
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	var doc struct {
		Seq  int64             `json:"seq"`
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Runs) == 0 {
		t.Fatal("the fallback served no rows")
	}
	if doc.Seq == 0 {
		t.Error("GET /v1/runs served rows with seq 0; the page would replay the whole journal")
	}
}

// MUST AC2: a fold during the row read cannot move the response cursor past
// the rows that read served.
func TestCDT959RunsSnapshotCapturesCursorBeforeRowCopy(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	first := appendRow(t, eng, "CDT-959-race", journal.KindRunClaimed,
		map[string]any{"owner": "node-agent-1", "token": 1, "ticket": "CDT-959"})
	if _, err := c.Details(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	c.Now = func() time.Time {
		calls++
		if calls == 2 {
			appendRow(t, eng, "CDT-959-race", journal.KindHeartbeat, map[string]any{"n": 2})
		}
		return time.Now().UTC()
	}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	var doc struct {
		Seq int64 `json:"seq"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Seq != first {
		t.Errorf("GET /v1/runs seq = %d, want the pre-row cursor %d", doc.Seq, first)
	}
}

// MUST AC2: the baseline new EventSource("/v1/stream") had no header, so
// parseLastEventIDIn returned the seq-0 cursor and replayed the whole journal.
func TestCDT959MissingStreamCursorStartsAtSeqZero(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/v1/stream", nil)
	got, err := parseLastEventIDIn(req, "journal seq")
	if err != nil {
		t.Fatal(err)
	}
	if got != 0 {
		t.Errorf("missing Last-Event-ID cursor = %d, want 0", got)
	}
}
