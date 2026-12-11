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
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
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

// --- CDT-789 AC1: chiefd records the title at route time -----------------

// plantTicketH1 writes one backlog item whose H1 is the words it carries —
// the shape the store holds when a ticket's title differs from its slug
// (SPEC-045 ### CDT-789 AC1).
func plantTicketH1(t *testing.T, slug, frontmatter, h1 string) string {
	t.Helper()
	return plantTicketItem(t, slug, frontmatter, h1, "PENDING")
}

// plantTicketItem writes one backlog item with the H1 and the **Status** line it
// carries — the shape the store holds when a ticket's title differs from its
// slug (SPEC-045 ### CDT-789 AC1) and the tracker-state mirror the fold reads
// (SPEC-045 ### CDT-806 AC3, ### CDT-809 AC2).
func plantTicketItem(t *testing.T, slug, frontmatter, h1, status string) string {
	t.Helper()
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "backlog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("# %s\n\n**Status**: %s\n\n## Goal\n\ndo the work\n", h1, status)
	if frontmatter != "" {
		body = "---\n" + frontmatter + "\n---\n\n" + body
	}
	if err := os.WriteFile(filepath.Join(dir, slug+".md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return slug
}

// titleRows are a run's ticket.title rows in journal order.
func titleRows(t *testing.T, eng *journal.Engine, runID string) []journal.Event {
	t.Helper()
	events, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []journal.Event
	for _, ev := range events {
		if ev.Kind != journal.KindSideEffect {
			continue
		}
		var ef journal.Effect
		if json.Unmarshal(ev.Payload, &ef) != nil {
			continue
		}
		if ef.Effect == journal.EffectTicketTitle {
			out = append(out, ev)
		}
	}
	return out
}

// servedTitle reads the title the board list carries for one run, and the
// detail doc's title beside it — the two served rows every surface renders.
func servedTitle(t *testing.T, c *Chief, runID string) (string, string) {
	t.Helper()
	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	board := ""
	for _, rs := range runs {
		if rs.RunID == runID {
			board = rs.Title
		}
	}
	detail, err := c.Detail(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return board, detail.Title
}

// AC1: the ticket route journals the store item's H1 at route time. The seam
// agent writes no title row of its own, so the one row the journal carries is
// chiefd's, keyed for the run it routes, and every served row names the H1
// before the workflow's Step-1 row can land.
func TestTheTicketRouteJournalsTheStoreTitle(t *testing.T) {
	eng := newEngine(t)
	plantTicketH1(t, "CDT-789", "", "Chief shows real ticket titles")
	root, _ := plantAutopilotParser(t, 0)
	c := newTicketChief(t, eng, &fakeTickets{slug: "CDT-789"}, &fakeModels{},
		&fakeAgent{}, root)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-789", Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	rows := titleRows(t, eng, res.RunID)
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows = %d, want the route's one row", len(rows))
	}
	if want := "ticket.title:" + res.RunID; rows[0].IdempotencyKey != want {
		t.Errorf("the row's key = %q, want %q", rows[0].IdempotencyKey, want)
	}
	if !strings.Contains(string(rows[0].Payload), "Chief shows real ticket titles") {
		t.Errorf("the row names no store H1: %s", rows[0].Payload)
	}

	board, detail := servedTitle(t, c, res.RunID)
	if board != "Chief shows real ticket titles" {
		t.Errorf("the board row title = %q, want the store H1", board)
	}
	if detail != "Chief shows real ticket titles" {
		t.Errorf("the detail title = %q, want the store H1", detail)
	}
	// Serving the board is not a second write: the fold's key is taken.
	if rows := titleRows(t, eng, res.RunID); len(rows) != 1 {
		t.Errorf("ticket.title rows after a serve = %d, want one", len(rows))
	}
}

// AC1: a run the journal leaves untitled backfills once. The item the mirror
// syncs after the route is the case the fold answers: the first serve that
// resolves a title appends the one row, the second serve writes nothing, and a
// ticket that resolves to no titled item is served with no title — the row
// reads the key alone.
func TestTheFoldBackfillsAnUntitledRunOnce(t *testing.T) {
	eng := newEngine(t)
	root, _ := plantAutopilotParser(t, 0)
	c := newTicketChief(t, eng, &fakeTickets{slug: "CDT-714"}, &fakeModels{},
		&fakeAgent{}, root)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-714", Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if rows := titleRows(t, eng, res.RunID); len(rows) != 0 {
		t.Fatalf("ticket.title rows = %d, want none for a ticket with no item", len(rows))
	}
	if board, _ := servedTitle(t, c, res.RunID); board != "" {
		t.Errorf("the board row title = %q, want the key-alone reading", board)
	}

	plantTicketH1(t, "CDT-714", "", "Ship the live board only")
	board, detail := servedTitle(t, c, res.RunID)
	if board != "Ship the live board only" {
		t.Errorf("the board row title = %q, want the backfilled H1", board)
	}
	if detail != "Ship the live board only" {
		t.Errorf("the detail title = %q, want the backfilled H1", detail)
	}
	rows := titleRows(t, eng, res.RunID)
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows = %d, want the fold's one row", len(rows))
	}
	if want := "ticket.title:" + res.RunID; rows[0].IdempotencyKey != want {
		t.Errorf("the row's key = %q, want %q", rows[0].IdempotencyKey, want)
	}

	// A second serve is idempotent: the row is there, so the fold writes
	// nothing and the journal stays append-only.
	if board, _ = servedTitle(t, c, res.RunID); board != "Ship the live board only" {
		t.Errorf("the board row title after a second serve = %q", board)
	}
	if rows := titleRows(t, eng, res.RunID); len(rows) != 1 {
		t.Errorf("ticket.title rows after a second serve = %d, want one", len(rows))
	}
}

// AC1: the first non-empty title wins (the CDT-763-C3 re-claim rule). A run
// whose journal already names a title — the workflow's own Step-1 write — keeps
// it: the fold's append lands under the key the row already carries, so it
// writes nothing and no row is rewritten (ADR 0001).
func TestTheFirstJournaledTitleWinsTheFold(t *testing.T) {
	eng := newEngine(t)
	root, _ := plantAutopilotParser(t, 0)
	c := newTicketChief(t, eng, &fakeTickets{slug: "CDT-751"}, &fakeModels{},
		&fakeAgent{}, root)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-751", Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	// The workflow's Step-1 write, the CDT-763-C3 write point's shape.
	if err := c.appendTicketTitle(context.Background(), res.RunID,
		"The workflow named this run"); err != nil {
		t.Fatal(err)
	}
	plantTicketH1(t, "CDT-751", "", "The store H1 that arrives later")

	board, detail := servedTitle(t, c, res.RunID)
	if board != "The workflow named this run" {
		t.Errorf("the board row title = %q, want the journaled title", board)
	}
	if detail != "The workflow named this run" {
		t.Errorf("the detail title = %q, want the journaled title", detail)
	}
	rows := titleRows(t, eng, res.RunID)
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows = %d, want the one row the workflow wrote", len(rows))
	}
	if !strings.Contains(string(rows[0].Payload), "The workflow named this run") {
		t.Errorf("the fold rewrote the recorded title: %s", rows[0].Payload)
	}
}

// --- CDT-806 AC1: the route's own title fills a store read that names none --

// AC1: the route-time writer is the first non-empty of the store H1 and the
// request title. A Linear-only id is the SPEC-046 M8 passthrough — the store
// names no item and no linear_id match — so the route request carries the only
// title the run can read, and the route journals it under the run's key.
func TestTheTicketRouteJournalsTheRequestTitle(t *testing.T) {
	eng := newEngine(t)
	root, _ := plantAutopilotParser(t, 0)
	c := newTicketChief(t, eng, &fakeTickets{slug: "CDT-806"}, &fakeModels{},
		&fakeAgent{}, root)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-806", Host: hostadapter.HostGrok,
		Title: "Chief shows the Linear title for every ticket run"})
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	rows := titleRows(t, eng, res.RunID)
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows = %d, want the route's one row", len(rows))
	}
	if want := "ticket.title:" + res.RunID; rows[0].IdempotencyKey != want {
		t.Errorf("the row's key = %q, want %q", rows[0].IdempotencyKey, want)
	}
	if !strings.Contains(string(rows[0].Payload),
		"Chief shows the Linear title for every ticket run") {
		t.Errorf("the row names no request title: %s", rows[0].Payload)
	}
	board, detail := servedTitle(t, c, res.RunID)
	if board != "Chief shows the Linear title for every ticket run" {
		t.Errorf("the board row title = %q, want the request title", board)
	}
	if detail != "Chief shows the Linear title for every ticket run" {
		t.Errorf("the detail title = %q, want the request title", detail)
	}
}

// AC1: a route that carries neither title journals nothing — the run keeps the
// key-alone reading, and the fold backfills only from a record that names one.
func TestTheTicketRouteWithNoTitleJournalsNothing(t *testing.T) {
	eng := newEngine(t)
	root, _ := plantAutopilotParser(t, 0)
	c := newTicketChief(t, eng, &fakeTickets{slug: "CDT-807"}, &fakeModels{},
		&fakeAgent{}, root)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-807", Host: hostadapter.HostGrok,
		Title: "   "})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if rows := titleRows(t, eng, res.RunID); len(rows) != 0 {
		t.Fatalf("ticket.title rows = %d, want none for a title-less route: %s",
			len(rows), rows[0].Payload)
	}
	if board, _ := servedTitle(t, c, res.RunID); board != "" {
		t.Errorf("the board row title = %q, want the key-alone reading", board)
	}
}

// AC1: a titled store item stands — the store H1 is first in the writer's
// order, so the request title is ignored and the first title wins.
func TestTheStoreTitleStandsOverTheRequestTitle(t *testing.T) {
	eng := newEngine(t)
	plantTicketH1(t, "CDT-808", "", "The store H1 stands")
	root, _ := plantAutopilotParser(t, 0)
	c := newTicketChief(t, eng, &fakeTickets{slug: "CDT-808"}, &fakeModels{},
		&fakeAgent{}, root)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-808", Host: hostadapter.HostGrok,
		Title: "The request title that loses"})
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	rows := titleRows(t, eng, res.RunID)
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows = %d, want the route's one row", len(rows))
	}
	if !strings.Contains(string(rows[0].Payload), "The store H1 stands") {
		t.Errorf("the row names no store H1: %s", rows[0].Payload)
	}
	if strings.Contains(string(rows[0].Payload), "The request title that loses") {
		t.Errorf("the route overwrote the store H1: %s", rows[0].Payload)
	}
	if board, _ := servedTitle(t, c, res.RunID); board != "The store H1 stands" {
		t.Errorf("the board row title = %q, want the store H1", board)
	}
}

// --- CDT-806 AC3: the mirror is the backfill's source ----------------------

// plantMirroredTicket writes the record the plugin mirrors in for a tracker
// ticket: skills/backlog/add.sh --linear-id <ID> --title <title> — a slug file
// whose frontmatter carries the tracker id and whose H1 is the tracker title.
// The M8 read resolves it; chiefd reads no tracker.
func plantMirroredTicket(t *testing.T, slug, linearID, title string) string {
	t.Helper()
	return plantTicketH1(t, slug, "id: "+linearID+"\nlinear_id: "+linearID, title)
}

// AC3: an existing untitled run gains its title from the mirror. The run routes
// with no title anywhere, the plugin mirrors its ticket into the store after
// the route, and the fold's backfill serves the tracker title and writes the
// run's one ticket.title row.
func TestTheFoldBackfillsAnUntitledRunFromTheMirror(t *testing.T) {
	eng := newEngine(t)
	root, _ := plantAutopilotParser(t, 0)
	c := newTicketChief(t, eng, &fakeTickets{slug: "CDT-806"}, &fakeModels{},
		&fakeAgent{}, root)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-806", Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if rows := titleRows(t, eng, res.RunID); len(rows) != 0 {
		t.Fatalf("ticket.title rows = %d, want none before the mirror", len(rows))
	}

	plantMirroredTicket(t, "chief-linear-title", "CDT-806",
		"Chief shows the Linear title for every ticket run")
	board, detail := servedTitle(t, c, res.RunID)
	if board != "Chief shows the Linear title for every ticket run" {
		t.Errorf("the board row title = %q, want the mirrored tracker title", board)
	}
	if detail != "Chief shows the Linear title for every ticket run" {
		t.Errorf("the detail title = %q, want the mirrored tracker title", detail)
	}
	rows := titleRows(t, eng, res.RunID)
	if len(rows) != 1 {
		t.Fatalf("ticket.title rows = %d, want the fold's one row", len(rows))
	}
	if want := "ticket.title:" + res.RunID; rows[0].IdempotencyKey != want {
		t.Errorf("the row's key = %q, want %q", rows[0].IdempotencyKey, want)
	}
}

// AC3: the mirror serves a terminal run too. A run the journal closed carries
// no title row; the journal admits no side effect for a terminal state, so the
// fold names the mirrored title in the served row and writes nothing.
func TestTheTerminalRunServesTheMirroredTitle(t *testing.T) {
	eng := newEngine(t)
	plantMirroredTicket(t, "chief-linear-title", "CDT-789",
		"Chief shows real ticket titles")
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})

	m := run.New(eng, "cdt-789-shipped")
	token, err := m.Claim(context.Background(), "node-agent-1", "CDT-789", "orchestrate", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), "node-agent-1", token, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Complete(context.Background(), "node-agent-1", token,
		map[string]any{"summary": "shipped"}, nil); err != nil {
		t.Fatal(err)
	}

	runs, err := c.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rs := range runs {
		if rs.RunID == "cdt-789-shipped" {
			found = true
			if rs.Title != "Chief shows real ticket titles" {
				t.Errorf("the terminal row title = %q, want the mirrored tracker title", rs.Title)
			}
		}
	}
	if !found {
		t.Fatal("the board list omits the completed run")
	}
	// The terminal journal admits no side effect: the fold names the title and
	// writes no row (ADR 0001 — the journal keeps the rows it has).
	if rows := titleRows(t, eng, "cdt-789-shipped"); len(rows) != 0 {
		t.Errorf("ticket.title rows = %d, want none for a terminal run", len(rows))
	}
}

// --- CDT-806 AC2: the Step-1 title fence is env-sourced and one fence -------

// stepFileText reads one /orchestrate step file. The fence the workflow execs
// is where every run's title row comes from, so the Go lane pins its shape
// (SPEC-045 ### CDT-806 AC2).
func stepFileText(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "orchestrate", "steps", name))
	if err != nil {
		t.Fatalf("the /orchestrate step file %s is unreadable: %v", name, err)
	}
	return string(raw)
}

// bashFences returns the body of every ```bash fence in one markdown file, in
// file order. Each fence is a fresh shell, so the fence body is the unit the
// pins read.
func bashFences(text string) []string {
	var out []string
	rest := text
	for {
		open := strings.Index(rest, "```bash")
		if open < 0 {
			return out
		}
		body := rest[open+len("```bash"):]
		end := strings.Index(body, "\n```")
		if end < 0 {
			return out
		}
		out = append(out, body[:end])
		rest = body[end+len("\n```"):]
	}
}

// AC2: the title fence fires on every fetch. The run id is the environment
// variable the host adapter exports — never a constructed id — and the title
// plus the append pair ride one fence, because each bash fence is a fresh
// shell. The step text carries both rules for the agent that runs the step.
func TestTheStepOneTitleFenceIsEnvSourcedAndOneFence(t *testing.T) {
	text := stepFileText(t, "01-fetch.md")
	var fences []string
	for _, f := range bashFences(text) {
		if strings.Contains(f, "ticket.title") {
			fences = append(fences, f)
		}
	}
	if len(fences) != 1 {
		t.Fatalf("the step carries %d bash fences that journal a ticket.title row: "+
			"the title and the append ride ONE fence", len(fences))
	}
	fence := fences[0]

	// The title rides the same fence as the append: the block names RUN_TITLE
	// itself, so no previous fence has to have set it.
	if !regexp.MustCompile(`(?m)^RUN_TITLE=`).MatchString(fence) {
		t.Error("the title fence carries no RUN_TITLE= assignment: the title arrives from another fence")
	}
	if strings.Contains(fence, "${RUN_TITLE:-}") {
		t.Error("the title fence reads RUN_TITLE as a carried variable: every bash fence is a fresh shell")
	}

	// The run id is the environment variable alone: the read leg and both
	// appends name it, and the block builds no id of its own.
	ids := regexp.MustCompile(`--run-id\s+(\S+)`).FindAllStringSubmatch(fence, -1)
	if len(ids) < 3 {
		t.Fatalf("the fence names %d --run-id arguments, want the read leg and the append pair", len(ids))
	}
	for _, m := range ids {
		if m[1] != `"$AUTOPILOT_RUN_ID"` {
			t.Errorf("the fence passes --run-id %s: the run id is $AUTOPILOT_RUN_ID alone", m[1])
		}
	}
	for _, bad := range []string{"RUN_ID=", "$RUN_ID", "${RUN_ID", "orchestrate-"} {
		if strings.Contains(fence, bad) {
			t.Errorf("the fence builds a run id (%s): the id is the host adapter's environment variable", bad)
		}
	}

	// The step text carries the rule, not only the block.
	prose := strings.ReplaceAll(text, fence, "")
	for _, want := range []string{
		"`$AUTOPILOT_RUN_ID`, alone",
		"Never build an id from the ticket",
		"The title and the append ride one fence",
		"orchestrate-CDT-806-…",
	} {
		if !strings.Contains(prose, want) {
			t.Errorf("the step text carries no %q", want)
		}
	}
}
