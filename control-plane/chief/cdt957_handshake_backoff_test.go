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

// MUST: SPEC-070 CDT-957 AC5 (amended by SPEC-080 CDT-962 AC1) — the
// handshake ladder retries three times per boot with growing backoff measured
// from the halt row: no step inside 30 s, 2 min, 5 min, one retry at each
// boundary, then the operator question once.
func TestCDT957HandshakeRetryBackoff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	eng := newEngineWideStall(t)
	const runID = "CDT-957-BACKOFF"
	ag := &actionsAgent{}
	c := newActionsChief(t, eng, ag)
	c.Queue = queue.New(eng)
	seedResumableStallReason(t, eng, runID, "grok", "sess-957", run.ReasonHandshakeFailed)
	ctx := context.Background()
	haltAt := cdt957HaltTS(t, eng, runID)
	if run.RetryBudgets[run.ReasonHandshakeFailed] != 3 {
		t.Errorf("RetryBudgets[handshake_failed] = %d, want 3",
			run.RetryBudgets[run.ReasonHandshakeFailed])
	}
	wants := []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute}
	halts := []time.Time{haltAt}
	for i, wait := range wants {
		inside := halts[i].Add(wait - time.Second)
		beforeRows := len(recoveryRowsOf(t, eng, runID))
		c.Now = func() time.Time { return inside }
		steps, err := c.ScanHandshakes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 0 || len(ag.recorded()) != i {
			t.Fatalf("retry %d inside backoff: steps=%+v spawns=%d, want no action",
				i+1, steps, len(ag.recorded()))
		}
		if after := len(recoveryRowsOf(t, eng, runID)); after != beforeRows {
			t.Errorf("inside backoff journaled %d step rows, want none", after-beforeRows)
		}
		at := halts[i].Add(wait)
		c.Now = func() time.Time { return at }
		steps, err = c.ScanHandshakes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 1 || steps[0].Step != stepRetry || steps[0].Outcome != "resumed" {
			t.Fatalf("retry %d at the %s boundary: steps=%+v, want one retry", i+1, wait, steps)
		}
		if len(ag.recorded()) != i+1 {
			t.Fatalf("spawns = %d, want the retry's %d", len(ag.recorded()), i+1)
		}
		// The retry failed again: the next halt row opens the next backoff.
		halts = append(halts, cdt957HaltAt(t, eng, runID, at.Add(time.Second)))
	}
	// Three retries this boot are spent: the fourth failure waits the last
	// bound and then asks the operator once.
	fourth := halts[3]
	c.Now = func() time.Time { return fourth.Add(5*time.Minute - time.Second) }
	if steps, err := c.ScanHandshakes(ctx); err != nil {
		t.Fatal(err)
	} else if len(steps) != 0 {
		t.Fatalf("question inside the last backoff: %+v", steps)
	}
	questionAt := fourth.Add(5 * time.Minute)
	c.Now = func() time.Time { return questionAt }
	steps, err := c.ScanHandshakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Step != stepQuestion {
		t.Fatalf("after the third retry: steps=%+v, want one question", steps)
	}
	if len(ag.recorded()) != 3 {
		t.Errorf("spawns = %d, want the three retries only", len(ag.recorded()))
	}
	if steps, err = c.ScanHandshakes(ctx); err != nil {
		t.Fatal(err)
	} else if len(steps) != 0 {
		t.Errorf("the ladder spoke past its question: %+v", steps)
	}

	// The seam replaces the schedule, and the 5 s override expires before the
	// shipped thirty second first bound.
	seamAt := time.Now().UTC().Truncate(time.Second)
	seam := &Chief{
		Now:              func() time.Time { return seamAt.Add(4 * time.Second) },
		handshakeBackoff: 5 * time.Second,
	}
	seamState := &journal.State{Halt: &journal.Halt{TS: journal.FormatTS(seamAt)}}
	if seam.handshakeBackoffElapsed(seamState, 1) {
		t.Error("the injected backoff did not hold inside its five second bound")
	}
	seam.Now = func() time.Time { return seamAt.Add(5 * time.Second) }
	if !seam.handshakeBackoffElapsed(seamState, 1) {
		t.Error("the injected backoff did not expire at its five second bound")
	}
	// The shipped schedule grows 30 s, 2 min, 5 min and saturates at the last.
	def := &Chief{Now: func() time.Time { return seamAt }}
	defState := &journal.State{Halt: &journal.Halt{TS: journal.FormatTS(seamAt)}}
	for i, want := range []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		if got := def.handshakeRetryBackoff(i + 1); got != want {
			t.Errorf("handshake backoff %d = %s, want %s", i+1, got, want)
		}
		def.Now = func() time.Time { return seamAt.Add(want - time.Second) }
		if def.handshakeBackoffElapsed(defState, i+1) {
			t.Errorf("step %d elapsed inside its %s bound", i+1, want)
		}
		def.Now = func() time.Time { return seamAt.Add(want) }
		if !def.handshakeBackoffElapsed(defState, i+1) {
			t.Errorf("step %d did not elapse at its %s bound", i+1, want)
		}
	}
}

// cdt957HaltTS reads one run's newest halt stamp, current or resumed.
func cdt957HaltTS(t *testing.T, eng *journal.Engine, runID string) time.Time {
	t.Helper()
	st := stateOfRun(t, eng, runID)
	if st == nil || len(st.Halts) == 0 {
		t.Fatalf("run %s carries no halt", runID)
	}
	at, err := journal.ParseTS(st.Halts[len(st.Halts)-1].TS)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// cdt957HaltAt lands one controlled-time handshake failure on the run.
func cdt957HaltAt(t *testing.T, eng *journal.Engine, runID string, at time.Time) time.Time {
	t.Helper()
	m := run.New(eng, runID)
	m.Now = func() time.Time { return at }
	if err := m.Halt(context.Background(), takeoverOwner, 1, run.ReasonHandshakeFailed,
		"the handshake failed again"); err != nil {
		t.Fatalf("halt %s: %v", runID, err)
	}
	return cdt957HaltTS(t, eng, runID)
}
