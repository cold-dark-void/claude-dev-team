package chief

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// SPEC-056 ### CDT-869: the Run a ticket dialog's server contract. The dialog
// rides the one route home (AC4/AC9), so /v1/route gains the two fields the
// dialog's form carries — the workflow the run rides and an optional model
// override — and the store gains one read-only verb, GET /v1/tickets (AC3).

// plantDialogSeams plants the parser files the ticket route's seams exec at
// one fixture plugin root and records each call's argv: the two
// parse-flags.sh parsers of plantAutopilotParser, plus
// skills/model-map/slug-grammar.sh, the model-slug grammar seam. Each script
// exits its own code, so a test pins one verdict at a time; the planting is
// plantSeamScripts' (Copy-extract, SPEC-003).
func plantDialogSeams(t *testing.T, parserCode, advisorCode, slugCode int) (string, string) {
	t.Helper()
	return plantSeamScripts(t, map[string]int{
		"skills/autopilot/parse-flags.sh":  parserCode,
		"skills/advisor/parse-flags.sh":    advisorCode,
		"skills/model-map/slug-grammar.sh": slugCode,
	})
}

// AC4: the dialog names the workflow the run rides. The closed set is
// orchestrate, kickoff, epic, debug; each names its own Surface and the run
// carries it — the Chief names the Surface, it never copies one.
func TestTicketRouteNamesTheWorkflowOfTheRun(t *testing.T) {
	paths := map[string]string{
		"orchestrate": "skills/orchestrate/SKILL.md",
		"kickoff":     "skills/kickoff/SKILL.md",
		"epic":        "skills/epic/SKILL.md",
		"debug":       "skills/debug/SKILL.md",
	}
	if len(RunWorkflows) != len(paths) {
		t.Errorf("RunWorkflows = %v, want the dialog's four", RunWorkflows)
	}
	for _, wf := range RunWorkflows {
		if _, ok := paths[wf]; !ok {
			t.Errorf("RunWorkflows carries %q outside the dialog's set", wf)
		}
	}
	for _, wf := range RunWorkflows {
		t.Run(wf, func(t *testing.T) {
			eng := newEngine(t)
			plantTicket(t, "CDT-600", "")
			pluginRoot, _ := plantDialogSeams(t, 0, 0, 0)
			c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

			res, err := c.Route(context.Background(), RouteRequest{
				Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
				Workflow: wf})
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if res.Surface.Name != wf || res.Surface.Path != paths[wf] {
				t.Errorf("surface = %+v, want %s (%s)", res.Surface, wf, paths[wf])
			}
			if want := "/" + wf + " CDT-600 --autopilot=auto"; res.Command != want {
				t.Errorf("command = %q, want %q", res.Command, want)
			}
			st, err := eng.RunState(context.Background(), res.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if st.Workflow != wf {
				t.Errorf("run state workflow = %q, want %s", st.Workflow, wf)
			}
		})
	}
}

// AC4: the empty workflow keeps today's answer — a plain id routes
// /orchestrate and an epic id routes /epic, byte for byte as before the
// dialog. A whitespace-padded name is the same token the other fields take.
func TestTicketRouteWorkflowDefaultIsTodayAnswer(t *testing.T) {
	t.Run("a plain id defaults to orchestrate", func(t *testing.T) {
		eng := newEngine(t)
		plantTicket(t, "CDT-600", "")
		pluginRoot, _ := plantDialogSeams(t, 0, 0, 0)
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

		res, err := c.Route(context.Background(), RouteRequest{
			Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok})
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if res.Surface.Name != "orchestrate" {
			t.Errorf("surface = %q, want the default orchestrate", res.Surface.Name)
		}
	})
	t.Run("an epic id defaults to epic", func(t *testing.T) {
		eng := newEngine(t)
		plantTicket(t, "CDT-628", "kind: epic")
		pluginRoot, _ := plantDialogSeams(t, 0, 0, 0)
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

		res, err := c.Route(context.Background(), RouteRequest{
			Kind: "ticket", TicketID: "CDT-628", Host: hostadapter.HostClaudeCode})
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if res.Surface.Name != "epic" {
			t.Errorf("surface = %q, want the epic item's surface", res.Surface.Name)
		}
	})
	t.Run("a padded name is the same token", func(t *testing.T) {
		eng := newEngine(t)
		plantTicket(t, "CDT-600", "")
		pluginRoot, _ := plantDialogSeams(t, 0, 0, 0)
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

		res, err := c.Route(context.Background(), RouteRequest{
			Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
			Workflow: "  kickoff  "})
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if res.Surface.Name != "kickoff" {
			t.Errorf("surface = %q, want kickoff", res.Surface.Name)
		}
	})
}

// AC4: a workflow outside the closed set refuses with a named error that
// names the whole set, before any seam execs and before any run row.
func TestTicketRouteRefusesAWorkflowOutsideTheSet(t *testing.T) {
	for _, bad := range []string{"ship", "ORCHESTRATE", "/orchestrate", "orchestrate,debug", "debug; ls"} {
		t.Run(bad, func(t *testing.T) {
			eng := newEngine(t)
			plantTicket(t, "CDT-600", "")
			pluginRoot, logPath := plantDialogSeams(t, 0, 0, 0)
			c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

			_, err := c.Route(context.Background(), RouteRequest{
				Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
				Workflow: bad})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v, want the typed 400", err)
			}
			for _, wf := range RunWorkflows {
				if !strings.Contains(err.Error(), wf) {
					t.Errorf("refusal %q names not %s of the closed set", err, wf)
				}
			}
			if raw, err := os.ReadFile(logPath); err == nil && strings.TrimSpace(string(raw)) != "" {
				t.Errorf("the refusal execed a seam first: %q", raw)
			}
			assertNoRunRows(t, eng, "CDT-600")
		})
	}
}

// AC4: the run options are /orchestrate's vocabulary. A workflow that names
// another Surface refuses them by name — the SPEC-046 M4 rule, extended from
// the epic id to every non-orchestrate workflow.
func TestTicketRouteRefusesOrchestrateOptionsOffTheOrchestrateWorkflow(t *testing.T) {
	for _, wf := range []string{"kickoff", "debug", "epic"} {
		t.Run(wf, func(t *testing.T) {
			eng := newEngine(t)
			plantTicket(t, "CDT-600", "")
			pluginRoot, _ := plantDialogSeams(t, 0, 0, 0)
			c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

			_, err := c.Route(context.Background(), RouteRequest{
				Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
				Workflow: wf, Tier: "standard"})
			if !errors.Is(err, ErrOrchestrateOnlyOption) {
				t.Fatalf("error = %v, want the named orchestrate-option refusal", err)
			}
			if !strings.Contains(err.Error(), wf) || !strings.Contains(err.Error(), "tier") {
				t.Errorf("refusal %q names neither the workflow nor the field", err)
			}
			assertNoRunRows(t, eng, "CDT-600")
		})
	}
	t.Run("the orchestrate workflow keeps them", func(t *testing.T) {
		eng := newEngine(t)
		plantTicket(t, "CDT-600", "")
		pluginRoot, _ := plantDialogSeams(t, 0, 0, 0)
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

		res, err := c.Route(context.Background(), RouteRequest{
			Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
			Workflow: "orchestrate", Tier: "standard"})
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if want := "/orchestrate CDT-600 --tier=standard --autopilot=auto"; res.Command != want {
			t.Errorf("command = %q, want %q", res.Command, want)
		}
	})
}

// AC4: the model override rides the run. The Model map answer stays the
// default; a model the request names wins, and the source says so — the
// dialog's result region shows the model and where it came from (AC7).
func TestTicketRouteModelOverrideRidesTheRun(t *testing.T) {
	eng := newEngine(t)
	plantTicket(t, "CDT-600", "")
	pluginRoot, logPath := plantDialogSeams(t, 0, 0, 0)
	c := newTicketChief(t, eng, &fakeTickets{},
		&fakeModels{model: "sonnet", source: "map"}, &fakeAgent{}, pluginRoot)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
		Model: "anthropic/claude-opus-4-5"})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.Model != "anthropic/claude-opus-4-5" {
		t.Errorf("model = %q, want the request's override", res.Model)
	}
	if res.ModelSource != "request" {
		t.Errorf("model source = %q, want %q", res.ModelSource, "request")
	}
	st, err := eng.RunState(context.Background(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Model != "anthropic/claude-opus-4-5" {
		t.Errorf("run state model = %q, want the override", st.Model)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("the slug seam never ran: %v", err)
	}
	if !strings.Contains(string(raw), "--check anthropic/claude-opus-4-5") {
		t.Errorf("slug seam argv %q lacks the checked token", raw)
	}
}

// AC4: an absent override composes nothing and execs nothing — the Model map
// answer stands, byte for byte as before the dialog.
func TestTicketRouteWithoutAnOverrideKeepsTheMapAnswer(t *testing.T) {
	eng := newEngine(t)
	plantTicket(t, "CDT-600", "")
	pluginRoot, logPath := plantDialogSeams(t, 0, 0, 0)
	c := newTicketChief(t, eng, &fakeTickets{},
		&fakeModels{model: "sonnet", source: "map"}, &fakeAgent{}, pluginRoot)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if res.Model != "sonnet" || res.ModelSource != "map" {
		t.Errorf("model = %q/%q, want the map resolution", res.Model, res.ModelSource)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("the autopilot seam never ran: %v", err)
	}
	if got := strings.TrimSpace(string(raw)); got != "--autopilot=auto" {
		t.Errorf("seam argv = %q, want only the default autopilot token", got)
	}
}

// AC4: the model-slug grammar is the plugin's own seam
// (skills/model-map/slug-grammar.sh). Its reject class (exit 1, and bad argv)
// is a named 400 that starts no run; its warn class (exit 2 — a well-formed
// slug whose prefix the roster does not know) is the caller's decision, so
// the run rides it.
func TestTicketRouteModelOverrideRidesThePluginSlugGrammar(t *testing.T) {
	t.Run("the reject class refuses", func(t *testing.T) {
		for _, code := range []int{1, 64} {
			eng := newEngine(t)
			plantTicket(t, "CDT-600", "")
			pluginRoot, _ := plantDialogSeams(t, 0, 0, code)
			c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

			_, err := c.Route(context.Background(), RouteRequest{
				Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
				Model: "bad model; rm -rf"})
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("exit %d: error = %v, want the typed 400", code, err)
			}
			if !strings.Contains(err.Error(), "model") {
				t.Errorf("exit %d: refusal %q names not the model", code, err)
			}
			assertNoRunRows(t, eng, "CDT-600")
		}
	})
	t.Run("the warn class is accepted", func(t *testing.T) {
		eng := newEngine(t)
		plantTicket(t, "CDT-600", "")
		pluginRoot, _ := plantDialogSeams(t, 0, 0, 2)
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

		res, err := c.Route(context.Background(), RouteRequest{
			Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
			Model: "acme/brand-new-model"})
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if res.Model != "acme/brand-new-model" {
			t.Errorf("model = %q, want the warn-class override to ride", res.Model)
		}
	})
	t.Run("the real grammar admits its own vocabulary", func(t *testing.T) {
		eng := newEngine(t)
		plantTicket(t, "CDT-600", "")
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, "../..")

		res, err := c.Route(context.Background(), RouteRequest{
			Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
			Model: "anthropic/claude-opus-4-5"})
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if res.Model != "anthropic/claude-opus-4-5" {
			t.Errorf("model = %q, want the override", res.Model)
		}
	})
	t.Run("the real grammar refuses a shell metacharacter", func(t *testing.T) {
		eng := newEngine(t)
		plantTicket(t, "CDT-600", "")
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, "../..")

		_, err := c.Route(context.Background(), RouteRequest{
			Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
			Model: "opus; touch " + pwnPath})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("error = %v, want the typed 400", err)
		}
		if _, statErr := os.Stat(pwnPath); statErr == nil {
			t.Errorf("the model token reached a shell as code")
			_ = os.Remove(pwnPath)
		}
	})
}

// pwnPath is the file the shell-metacharacter probe must never create.
const pwnPath = "/tmp/cdt869-seam-pwned"

// assertNoRunRows proves a refusal wrote no journal row: the run's event
// stream is empty. RunState is no witness — a replay of no rows answers a
// zero state and a nil error.
func assertNoRunRows(t *testing.T, eng *journal.Engine, runID string) {
	t.Helper()
	rows, err := eng.Events(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("%s carries %d journal rows, want none", runID, len(rows))
	}
}

// AC4/AC9: the workflow and the model are the ticket route's fields. Every
// other kind refuses them by name — the SPEC-046 M1 rule the dialog extends
// rather than forks.
func TestNewWorkKindsRefuseTheDialogFields(t *testing.T) {
	cases := []struct{ field, body string }{
		{"workflow", `{"kind":"defect","title":"T","text":"p","host":"omp","workflow":"kickoff"}`},
		{"model", `{"kind":"defect","title":"T","text":"p","host":"omp","model":"opus"}`},
	}
	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{slug: "x"},
				&fakeModels{}, &fakePhone{})
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)

			status, body := postStatus(t, srv, "/v1/route", tc.body)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d %s, want 400", status, body)
			}
			if !strings.Contains(string(body), tc.field) {
				t.Errorf("refusal %q names not the field %q", body, tc.field)
			}
		})
	}
}

// AC9: the API refuses a workflow outside the set with the named 400 and the
// verbatim message the dialog renders in its status region (AC7).
func TestAPIRefusesAWorkflowOutsideTheSet(t *testing.T) {
	eng := newEngine(t)
	plantTicket(t, "CDT-600", "")
	pluginRoot, _ := plantDialogSeams(t, 0, 0, 0)
	c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	status, body := postStatus(t, srv, "/v1/route",
		`{"kind":"ticket","ticket_id":"CDT-600","host":"grok","workflow":"ship"}`)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d %s, want 400", status, body)
	}
	if !strings.Contains(string(body), "chief: invalid input: illegal run workflow") {
		t.Errorf("body = %s, want the named refusal verbatim", body)
	}
	for _, wf := range RunWorkflows {
		if !strings.Contains(string(body), wf) {
			t.Errorf("body = %s lacks %s of the closed set", body, wf)
		}
	}
}

// AC4: the dialog's "off" chip is the attended run — the command composes no
// --autopilot flag at all, and the plugin parser is asked nothing of it.
func TestTicketRouteOffAutopilotComposesNoFlag(t *testing.T) {
	eng := newEngine(t)
	plantTicket(t, "CDT-600", "")
	pluginRoot, logPath := plantDialogSeams(t, 64, 0, 0)
	c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

	res, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
		Autopilot: "off"})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if want := "/orchestrate CDT-600"; res.Command != want {
		t.Errorf("command = %q, want %q", res.Command, want)
	}
	raw, err := os.ReadFile(logPath)
	if err == nil && strings.Contains(string(raw), "autopilot") {
		t.Errorf("seam argv %q reads the absent flag", raw)
	}
	// The attended choice reaches no parser at all: an absent log is the
	// strongest reading of "the plugin parser is asked nothing of it".
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read the seam log: %v", err)
	}
}

// AC4: every other token stays the plugin parser's vocabulary — the stub's
// exit-64 refusal is a typed 400.
func TestTicketRouteKeepsTheParserOnEveryOtherAutopilotToken(t *testing.T) {
	eng := newEngine(t)
	plantTicket(t, "CDT-600", "")
	pluginRoot, _ := plantDialogSeams(t, 64, 0, 0)
	c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, pluginRoot)

	_, err := c.Route(context.Background(), RouteRequest{
		Kind: "ticket", TicketID: "CDT-600", Host: hostadapter.HostGrok,
		Autopilot: "hotdog"})
	if !errors.Is(err, ErrIllegalAutopilot) {
		t.Fatalf("error = %v, want the parser's verdict", err)
	}
}

// --- AC3: GET /v1/tickets, the read-only store verb ----------------------

// fakeTicketReader is the store's read seam: canned rows, and the count of
// reads so a test can prove the verb writes nothing.
type fakeTicketReader struct {
	tickets []TicketSummary
	err     error
	calls   int
}

func (f *fakeTicketReader) Open(_ context.Context) ([]TicketSummary, error) {
	f.calls++
	return f.tickets, f.err
}

// AC3: the dialog's suggestions are served data — id, title, state, from the
// store read, never a list the page hardcodes.
func TestAPIListsTheOpenStoreTickets(t *testing.T) {
	eng := newEngine(t)
	reader := &fakeTicketReader{tickets: []TicketSummary{
		{ID: "CDT-847", Title: "Run a ticket dialog", State: "PENDING"},
		{ID: "CDT-848", Title: "Ship the render gate", State: "In Progress"},
	}}
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.openTickets = reader
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	got := get(t, srv, "/v1/tickets")
	var out struct {
		Tickets []TicketSummary `json:"tickets"`
	}
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatalf("body = %s: %v", got, err)
	}
	if len(out.Tickets) != 2 {
		t.Fatalf("tickets = %s, want the two open items", got)
	}
	if out.Tickets[0].ID != "CDT-847" || out.Tickets[0].Title != "Run a ticket dialog" ||
		out.Tickets[0].State != "PENDING" {
		t.Errorf("row 0 = %+v, want the served id, title, and state", out.Tickets[0])
	}
	if reader.calls != 1 {
		t.Errorf("store reads = %d, want one", reader.calls)
	}
}

// AC3: an empty store answers an empty set, never a null and never a 500 —
// the form stays submittable with no suggestions.
func TestAPIListsNoTicketsAsAnEmptySet(t *testing.T) {
	cases := []struct {
		name   string
		reader *fakeTicketReader
	}{
		{"no open items", &fakeTicketReader{}},
		{"an unreadable store", &fakeTicketReader{err: fmt.Errorf("store gone")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t)
			c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
			c.openTickets = tc.reader
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)

			status, got := getStatus(t, srv, "/v1/tickets")
			if status != http.StatusOK {
				t.Fatalf("status = %d %s, want 200", status, got)
			}
			if !strings.Contains(string(got), `"tickets":[]`) {
				t.Errorf("body = %s, want the empty set", got)
			}
		})
	}
}

// AC3: the verb is read-only. GET is the only verb the route answers, so the
// control plane gains no write path to the plugin-owned store.
func TestTheTicketsVerbIsReadOnly(t *testing.T) {
	eng := newEngine(t)
	c := newTestChief(t, eng, &fakeAgent{}, &fakeTickets{}, &fakeModels{}, &fakePhone{})
	c.openTickets = &fakeTicketReader{}
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	for _, verb := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req, err := http.NewRequest(verb, srv.URL+"/v1/tickets", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s /v1/tickets = %d, want 405", verb, resp.StatusCode)
		}
	}
}

// plantStoreItems writes store items into the fixture record root.
func plantStoreItems(t *testing.T, items map[string]string) string {
	t.Helper()
	dir := filepath.Join(os.Getenv("DEVTEAM_MROOT"), ".claude", "backlog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range items {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// readTicketsGET reads the tickets verb and decodes its set.
func readTicketsGET(t *testing.T, srv *httptest.Server) []TicketSummary {
	t.Helper()
	var out struct {
		Tickets []TicketSummary `json:"tickets"`
	}
	if err := json.Unmarshal(get(t, srv, "/v1/tickets"), &out); err != nil {
		t.Fatal(err)
	}
	return out.Tickets
}

// AC3: the store seam is the plugin's own read verb
// (skills/backlog/sweep.sh merge-open) over the real store: open items arrive
// with an id, a title, and a state; a closed item never does.
func TestTheTicketStoreSeamReadsTheOpenItems(t *testing.T) {
	eng := newEngine(t)
	plantStoreItems(t, map[string]string{
		"run-a-ticket-dialog.md": "---\nlinear_id: CDT-847\n---\n\n" +
			"# Run a ticket dialog\n\n**Status**: PENDING\n",
		"shipped-thing.md": "---\nlinear_id: CDT-100\n---\n\n" +
			"# Shipped thing\n\n**Status**: DONE\n",
		"plain-open.md": "# Plain item\n\n**Status**: OPEN\n",
	})
	c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, "../..")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	byID := map[string]TicketSummary{}
	for _, ts := range readTicketsGET(t, srv) {
		byID[ts.ID] = ts
	}
	if ts, ok := byID["CDT-847"]; !ok || ts.Title != "Run a ticket dialog" ||
		ts.State != "PENDING" {
		t.Errorf("the open item with a tracker id is missing: %+v", byID)
	}
	if _, ok := byID["plain-open"]; !ok {
		t.Errorf("the open item with no tracker id is missing: %+v", byID)
	}
	if _, ok := byID["CDT-100"]; ok {
		t.Errorf("the closed item is listed: %+v", byID)
	}
}

// AC3: a store the seam cannot read degrades to the empty set with a 200 —
// the dialog opens with no suggestions and the form still submits.
func TestTheTicketStoreSeamDegradesToAnEmptySet(t *testing.T) {
	t.Run("no plugin script", func(t *testing.T) {
		eng := newEngine(t)
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, t.TempDir())
		srv := httptest.NewServer(c.Handler())
		t.Cleanup(srv.Close)

		status, got := getStatus(t, srv, "/v1/tickets")
		if status != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", status, got)
		}
		if !strings.Contains(string(got), `"tickets":[]`) {
			t.Errorf("body = %s, want the empty set", got)
		}
	})
	t.Run("no store", func(t *testing.T) {
		eng := newEngine(t)
		t.Setenv("DEVTEAM_MROOT", filepath.Join(t.TempDir(), "absent"))
		c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, "../..")
		srv := httptest.NewServer(c.Handler())
		t.Cleanup(srv.Close)

		status, got := getStatus(t, srv, "/v1/tickets")
		if status != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", status, got)
		}
		if !strings.Contains(string(got), `"tickets":[]`) {
			t.Errorf("body = %s, want the empty set", got)
		}
	})
}

// AC3: the seam's read never writes — the store's files are byte-identical
// after one GET, and the store gains no file.
func TestTheTicketStoreSeamWritesNothing(t *testing.T) {
	eng := newEngine(t)
	dir := plantStoreItems(t, map[string]string{
		"run-a-ticket-dialog.md": "---\nlinear_id: CDT-847\n---\n\n" +
			"# Run a ticket dialog\n\n**Status**: PENDING\n",
	})
	path := filepath.Join(dir, "run-a-ticket-dialog.md")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	c := newTicketChief(t, eng, &fakeTickets{}, &fakeModels{}, &fakeAgent{}, "../..")
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)

	if len(readTicketsGET(t, srv)) == 0 {
		t.Fatal("the read served no ticket for the planted item")
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("the read rewrote the store item")
	}
	names, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 {
		t.Errorf("the read wrote %d store files, want one", len(names))
	}
}
