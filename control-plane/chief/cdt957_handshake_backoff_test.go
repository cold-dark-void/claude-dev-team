package chief

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/queue"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

func cdt957ChiefWriteMap(t *testing.T, root, body string) {
	t.Helper()
	path := filepath.Join(root, ".claude", "dev-team", "models.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// MUST: SPEC-070 CDT-957 AC3 — GET /v1/version serves every known host's
// bound in force, including defaults and the single invalid-value note.
func TestCDT957VersionServesHostSessionWaits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		name     string
		body     string
		wantGrok int
		wantNote bool
	}{
		{name: "absent", body: `{"version":1}`, wantGrok: 120},
		{name: "override", body: `{"version":1,"host_session_wait_s":{"grok":90}}`, wantGrok: 90},
		{name: "invalid", body: `{"version":1,"host_session_wait_s":{"grok":0}}`, wantGrok: 120, wantNote: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			root := t.TempDir()
			cdt957ChiefWriteMap(t, root, tc.body)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
			c.mroot = func() (string, error) { return root, nil }
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)
			var doc struct {
				Waits map[string]int `json:"session_wait_s"`
				Note  string         `json:"session_wait_note"`
			}
			if err := json.Unmarshal(get(t, srv, "/v1/version"), &doc); err != nil {
				t.Fatal(err)
			}
			for host, want := range map[string]int{
				"claude-code": 30, "grok": tc.wantGrok, "omp": 30, "mini-swe": 30,
			} {
				if doc.Waits[host] != want {
					t.Errorf("%s bound = %d, want %d (all waits %+v)", host, doc.Waits[host], want, doc.Waits)
				}
			}
			if tc.wantNote && !strings.Contains(doc.Note, "host_session_wait_s") {
				t.Errorf("note = %q, want the keyed diagnostic", doc.Note)
			}
			if !tc.wantNote && doc.Note != "" {
				t.Errorf("note = %q, want clean", doc.Note)
			}
		})
	}
}

// MUST: SPEC-070 CDT-957 AC5 — no retry or operator question is journaled
// inside 60 s of the halt row; the one per-boot retry lands at the boundary.
func TestCDT957HandshakeRetryBackoff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngineWideStall(t)
	const runID = "CDT-957-BACKOFF"
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	seedResumableStallReason(t, eng, runID, "grok", "sess-957", run.ReasonHandshakeFailed)
	st := stateOfRun(t, eng, runID)
	haltAt, err := journal.ParseTS(st.Halt.TS)
	if err != nil {
		t.Fatal(err)
	}
	at := haltAt.Add(59 * time.Second)
	c.Now = func() time.Time { return at }
	ctx := context.Background()

	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 || len(ag.recorded()) != 0 {
		t.Fatalf("inside backoff: steps=%+v spawns=%d, want no action", steps, len(ag.recorded()))
	}
	for _, row := range recoveryRowsOf(t, eng, runID) {
		if row.Step == stepRetry || row.Step == stepQuestion {
			t.Errorf("inside backoff journaled %s row: %+v", row.Step, row)
		}
	}

	at = haltAt.Add(60 * time.Second)
	steps, err = c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "resumed" {
		t.Fatalf("at backoff boundary: steps=%+v, want one retry", steps)
	}
	if run.RetryBudgets[run.ReasonHandshakeFailed] != 1 {
		t.Errorf("RetryBudgets[handshake_failed] = %d, want 1", run.RetryBudgets[run.ReasonHandshakeFailed])
	}

	// A second failure also waits before the operator question.
	m := run.New(eng, runID)
	if err := m.Halt(ctx, takeoverOwner, 1, run.ReasonHandshakeFailed, "second failure"); err != nil {
		t.Fatal(err)
	}
	st = stateOfRun(t, eng, runID)
	secondAt, err := journal.ParseTS(st.Halt.TS)
	if err != nil {
		t.Fatal(err)
	}
	at = secondAt.Add(59 * time.Second)
	steps, err = c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 {
		t.Errorf("second failure inside backoff: steps=%+v, want no question", steps)
	}
	at = secondAt.Add(60 * time.Second)
	steps, err = c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Errorf("second failure past backoff: steps=%+v, want one question", steps)
	}

	// The injected seam is a real test knob, not dead configuration: a five
	// second override expires before the shipped sixty second default.
	seamAt := time.Now().UTC().Truncate(time.Second)
	seam := &Chief{
		Now:              func() time.Time { return seamAt.Add(4 * time.Second) },
		handshakeBackoff: 5 * time.Second,
	}
	seamState := &journal.State{Halt: &journal.Halt{TS: journal.FormatTS(seamAt)}}
	if !seam.handshakeBackoffActive(seamState) {
		t.Error("the injected backoff did not hold inside its five second bound")
	}
	seam.Now = func() time.Time { return seamAt.Add(5 * time.Second) }
	if seam.handshakeBackoffActive(seamState) {
		t.Error("the injected backoff did not expire at its five second bound")
	}
}
