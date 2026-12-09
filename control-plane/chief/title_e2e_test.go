package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// titleJctlBin is the journal CLI, built once per suite run: the write point
// is the CLI by path (the narrow-interface boundary), so the e2e proves the
// append pair through the same binary a workflow step execs.
var titleJctlBin string

func TestMain(m *testing.M) {
	os.Exit(setupTitleE2E(m))
}

// setupTitleE2E builds ./cmd/journalctl before any test runs. A suite that
// cannot build its own CLI is not an e2e, so a build failure fails the run —
// the killtest shape (control-plane/killtest): the build lives in TestMain,
// and no test in this package runs `go build`.
func setupTitleE2E(m *testing.M) int {
	dir, err := os.MkdirTemp("", "cdt763-title-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "title e2e: temp dir:", err)
		return 1
	}
	defer os.RemoveAll(dir)

	pkg, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "title e2e: work dir:", err)
		return 1
	}
	titleJctlBin = filepath.Join(dir, "journalctl")
	cmd := exec.Command(goToolForTitle(), "build", "-o", titleJctlBin,
		filepath.Join("..", "cmd", "journalctl"))
	cmd.Dir = pkg
	cmd.Env = os.Environ()
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "title e2e: build ./cmd/journalctl: %v\n%s\n", err, out)
		return 1
	}
	return m.Run()
}

// goToolForTitle locates the Go binary that built this test.
func goToolForTitle() string {
	if root := os.Getenv("GOROOT"); root != "" {
		if p := filepath.Join(root, "bin", "go"); isExecutableFile(p) {
			return p
		}
	}
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	fmt.Fprintln(os.Stderr, "title e2e: no go tool to build the journal CLI with")
	os.Exit(1)
	return ""
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// titleSeamScript is the e2e seam's child: the session frame first, then the
// T4-shaped append pair against its own run — the run id from
// $AUTOPILOT_RUN_ID (the run env channel, CDT-763-C3) and the journal path
// from $DEVTEAM_RUN_DB — and finally the premise frame read that lets the
// premise close, after which the child exits and the run completes. The
// append pair is the write point's shape: an intent keyed
// "ticket.title:<run>", the outcome closing it from the intent's seq.
const titleSeamScript = `printf '%s\n' '{"type":"session","version":3,"id":"01a1ddda-7a27"}'; ` +
	`out=$("$CDT763_TEST_JCTL" append --run-id "$AUTOPILOT_RUN_ID" --kind side_effect ` +
	`--payload '{"effect":"ticket.title","intent":{"title":"Run records carry the ticket title"}}' ` +
	`--idempotency-key "ticket.title:$AUTOPILOT_RUN_ID") || exit 1; ` +
	`case "$out" in "ok "*) ;; *) exit 1;; esac; ` +
	`seq=${out#ok }; ` +
	`"$CDT763_TEST_JCTL" append --run-id "$AUTOPILOT_RUN_ID" --kind side_effect ` +
	`--payload "{\"effect\":\"ticket.title\",\"intent_seq\":$seq,\"outcome\":{\"named\":true}}" ` +
	`>/dev/null || exit 1; ` +
	`read l; printf '%s' "$l" > "$CDT650_TEST_PREMISE_OUT"`

// CDT-763-C3 AC5: the title is present end to end. A defect routes through
// the UI's /v1/route; the run's own child journals its title as the
// ticket.title pair through the built journalctl — the run's id reaching the
// child through the run env channel ($AUTOPILOT_RUN_ID) and the journal
// through $DEVTEAM_RUN_DB — and the API serves the title back to every view
// that renders run rows. A second append under the same idempotency key is
// refused: the title a run recorded stands.
func TestTheRoutedRunCarriesItsJournaledTitleEndToEnd(t *testing.T) {
	eng := newEngineWideStall(t)
	premise := filepath.Join(t.TempDir(), "first-frame.txt")
	t.Setenv("CDT650_TEST_PREMISE_OUT", premise)
	t.Setenv("CDT763_TEST_JCTL", titleJctlBin)

	ad := &hostadapter.Adapter{Agent: &shAgent{A: &agent.Agent{
		Runner: agent.Native{Stderr: io.Discard}}, seam: titleSeamScript}}
	c := NewWithAdapter(eng, ad, WithTickets(&fakeTickets{slug: "title-run"}),
		WithModelMap(&fakeModels{}), WithPhone(&fakePhone{}))
	c.StartWait = 10 * time.Second
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	var routed RouteResult
	if err := json.Unmarshal(post(t, srv, "/v1/route", `{"kind":"defect",
		"title":"Carry the title","text":"the defect premise","host":"omp"}`),
		&routed); err != nil {
		t.Fatal(err)
	}
	if routed.RunID != "title-run" {
		t.Fatalf("route = %s, want the title-run run", routed.RunID)
	}

	// The child appends the pair and exits on its premise: completed.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if state := apiState(t, srv, routed.RunID); state == "completed" {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the run never closed, last state %q", state)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// The journal carries the closed pair: one intent keyed
	// "ticket.title:<run>" naming the title, one outcome closing it.
	events, err := eng.Events(context.Background(), routed.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var intentSeq int64
	intent, outcome := 0, 0
	for _, ev := range events {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef journal.Effect
		if err := json.Unmarshal(ev.Payload, &ef); err != nil {
			t.Fatal(err)
		}
		if ef.Effect != journal.EffectTicketTitle {
			continue
		}
		if ef.IntentSeq == 0 {
			intent++
			intentSeq = ev.Seq
			var payload struct {
				Title string `json:"title"`
			}
			if err := json.Unmarshal(ef.Intent, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Title != "Run records carry the ticket title" {
				t.Errorf("the intent names title %q, want the run's title", payload.Title)
			}
			if ev.IdempotencyKey != "ticket.title:"+routed.RunID {
				t.Errorf("the intent key = %q, want ticket.title:%s", ev.IdempotencyKey, routed.RunID)
			}
			continue
		}
		outcome++
		if ef.IntentSeq != intentSeq {
			t.Errorf("the outcome closes intent seq %d, want %d", ef.IntentSeq, intentSeq)
		}
		if string(ef.Outcome) != `{"named":true}` {
			t.Errorf("the outcome payload = %s, want {\"named\":true}", ef.Outcome)
		}
	}
	if intent != 1 || outcome != 1 {
		t.Errorf("ticket.title rows = %d intents, %d outcomes, want one closed pair", intent, outcome)
	}

	// The API serves the title back to every view that renders run rows.
	raw := get(t, srv, "/v1/runs/"+routed.RunID)
	var detail RunDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Run records carry the ticket title" {
		t.Errorf("the served detail carries title %q, want the journaled title", detail.Title)
	}
	if !strings.Contains(string(raw), `"title":"Run records carry the ticket title"`) {
		t.Errorf("the served row carries no title field: %s", raw)
	}

	// CDT-763-C4: the board row — GET /v1/runs, the list every board
	// renders — carries the host and the title, not just the detail doc.
	var runsDoc struct {
		Runs []RunStatus `json:"runs"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/runs"), &runsDoc); err != nil {
		t.Fatal(err)
	}
	var board *RunStatus
	for i := range runsDoc.Runs {
		if runsDoc.Runs[i].RunID == routed.RunID {
			board = &runsDoc.Runs[i]
		}
	}
	if board == nil {
		t.Fatalf("the board list omits the routed run: %+v", runsDoc.Runs)
	}
	if board.Host != string(hostadapter.HostOmp) {
		t.Errorf("the board row host = %q, want %q", board.Host, hostadapter.HostOmp)
	}
	if board.Title != "Run records carry the ticket title" {
		t.Errorf("the board row title = %q, want the journaled title", board.Title)
	}

	// The idempotency holds at the CLI a re-claim would use: a second append
	// under the same key writes nothing and exits 1.
	cmd := exec.Command(titleJctlBin, "append", "--run-id", routed.RunID,
		"--kind", "side_effect",
		"--payload", `{"effect":"ticket.title","intent":{"title":"a second title"}}`,
		"--idempotency-key", "ticket.title:"+routed.RunID)
	cmd.Env = append(os.Environ(), "DEVTEAM_RUN_DB="+os.Getenv("DEVTEAM_RUN_DB"))
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Errorf("the second append under the same key succeeded: %s", out)
	}
	if !strings.Contains(string(out), "already recorded") {
		t.Errorf("the second append refused for the wrong reason: %v: %s", err, out)
	}
	// The recorded title stands: the refused append named nothing.
	if after, err := eng.RunState(context.Background(), routed.RunID); err != nil {
		t.Fatal(err)
	} else if e, found := after.EffectByKey("ticket.title:" + routed.RunID); !found ||
		!strings.Contains(string(e.Intent), "Run records carry the ticket title") {
		t.Errorf("the refused append moved the recorded title: %+v (found %v)", e, found)
	}
}
