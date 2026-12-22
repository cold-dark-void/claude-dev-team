package chief

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/run"
)

// TicketCreator is the ticket seam: the writer of the ticket record a route
// names. The real implementation is the plugin's own ticket CLI
// (skills/backlog/ticket.sh — the C7 verbs over the local backlog store, the
// ticket source of truth), never a second writer of the store.
type TicketCreator interface {
	Create(ctx context.Context, req TicketRequest) (TicketRecord, error)
}

// TicketRequest is one ticket record a route writes.
type TicketRequest struct {
	// Kind is one of the store's kinds: ticket, epic, or child.
	Kind string
	// Title is the ticket title; its slug identifies the record.
	Title string
	// Problem is the premise text.
	Problem string
	// EpicParent and ChildID ride the epic frontmatter of a child record.
	EpicParent string
	ChildID    string
}

// ticketCLI is the seam over skills/backlog/ticket.sh. The script is exec'd
// as argv — never sourced, never a shell string — and the record's slug is
// read from its own output ("Added: <path>").
type ticketCLI struct {
	// root is the plugin root the verbs are resolved from.
	root func() (string, error)
	// store is the backlog root the verbs write ($MROOT — the store lives
	// at the repo root, SPEC-009 § Backlog root rule).
	store func() (string, error)
}

// Create runs `ticket.sh create` for one record.
func (t *ticketCLI) Create(ctx context.Context, req TicketRequest) (TicketRecord, error) {
	rec := TicketRecord{Kind: req.Kind, Title: req.Title}
	if req.Title == "" {
		return rec, fmt.Errorf("%w: a ticket record needs a title", ErrInvalid)
	}
	script, err := t.pluginFile("skills/backlog/ticket.sh")
	if err != nil {
		return rec, err
	}
	store, err := t.store()
	if err != nil {
		return rec, err
	}
	args := []string{script, "create", "--root", store,
		"--title", req.Title, "--problem", req.Problem}
	switch req.Kind {
	case "ticket":
	case "epic":
		args = append(args, "--kind", "epic")
	case "child":
		args = append(args, "--kind", "child",
			"--epic-parent", req.EpicParent, "--child-id", req.ChildID)
	default:
		return rec, fmt.Errorf("%w: %q is not a ticket kind of the store", ErrInvalid, req.Kind)
	}
	out, err := bash(ctx, args)
	if err != nil {
		return rec, err
	}
	path, ok := addedPath(out)
	if !ok {
		return rec, fmt.Errorf("%w: ticket.sh create printed no record path for %q",
			ErrInvalid, req.Title)
	}
	rec.Path = path
	rec.Slug = strings.TrimSuffix(filepath.Base(path), ".md")
	return rec, nil
}

// addedPath reads the item path the ticket verbs print.
func addedPath(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		if rest, found := strings.CutPrefix(line, "Added: "); found {
			rest = strings.TrimSpace(rest)
			if rest != "" {
				return rest, true
			}
		}
	}
	return "", false
}

// ModelResolver is the Model map seam (AC3): the model of a routed run
// resolves through skills/model-map/resolve-model.sh (SPEC-037). An empty
// resolution — no layer, an empty value, an internal name — is the Tier
// default; no flag exists for the model.
type ModelResolver interface {
	// Resolve returns the model and its source: "map" when a layer carried
	// the value, "tier-default" when the resolution was empty. The context
	// is the request's: an unbounded map resolution must stay cancellable.
	Resolve(ctx context.Context, agent string) (model, source string, err error)
}

// bashModelMap is the seam over skills/model-map/resolve-model.sh. The
// script is exec'd as argv; empty stdout is the Tier default
// (run.TierDefault), never a second copy of the map.
type bashModelMap struct {
	root func() (string, error)
}

// Resolve runs `resolve-model.sh <agent>` under the caller's context. An
// unnamed agent resolves directly to the Tier default: there is nothing
// for the map to read.
func (m *bashModelMap) Resolve(ctx context.Context, agent string) (string, string, error) {
	if strings.TrimSpace(agent) == "" {
		return tierDefaultModel(), "tier-default", nil
	}
	script, err := m.pluginFile("skills/model-map/resolve-model.sh")
	if err != nil {
		return "", "", err
	}
	out, err := bash(ctx, []string{script, agent})
	if err != nil {
		return "", "", err
	}
	if model := strings.TrimSpace(out); model != "" {
		return model, "map", nil
	}
	return tierDefaultModel(), "tier-default", nil
}

// tierDefaultModel is the fallback row the map resolution lands on: the run
// budget's own Tier default (control-plane/run/budget.go), not a chief copy.
func tierDefaultModel() string { return run.TierDefault.Model }

// AutopilotValidator is the autopilot-token seam (SPEC-045 M3): the legal
// token vocabulary is the plugin's own — skills/autopilot/parse-flags.sh —
// never a Go copy of the enum.
type AutopilotValidator interface {
	// Validate refuses a token the parser refuses with ErrIllegalAutopilot.
	// The token is the request's own value; the route applies the default
	// before calling.
	Validate(ctx context.Context, token string) error
}

// autopilotBare is the token that composes the valueless --autopilot flag.
const autopilotBare = "bare"

// autopilotTokens is the token list for refusal text only — the seam is the
// one place that decides legality.
const autopilotTokens = "bare, auto, patch, minor, major, master"

// bashAutopilotFlags is the seam over skills/autopilot/parse-flags.sh. The
// script is exec'd as argv; its exit-64 usage refusal is the vocabulary's
// verdict, so the seam reads the exit code and never parses prose.
type bashAutopilotFlags struct {
	root func() (string, error)
}

// Validate execs the parser with the flag form the token names.
func (v *bashAutopilotFlags) Validate(ctx context.Context, token string) error {
	script, err := v.pluginFile("skills/autopilot/parse-flags.sh")
	if err != nil {
		return err
	}
	flag := "--autopilot=" + token
	if token == autopilotBare {
		flag = "--autopilot"
	}
	_, err = bash(ctx, []string{script, flag})
	if err == nil {
		return nil
	}
	if exitCodeOf(err) == 64 {
		return fmt.Errorf("%w: %q is not one of %s (%v)",
			ErrIllegalAutopilot, token, autopilotTokens, err)
	}
	return err
}

func (v *bashAutopilotFlags) pluginFile(rel string) (string, error) {
	return pluginFile(v.root, rel)
}

// OptionsValidator is the run-options seam of the ticket route (SPEC-046 M3):
// the tier, council-tier, and max-loc vocabularies are the plugin's own —
// skills/autopilot/parse-flags.sh — never a Go copy.
type OptionsValidator interface {
	// Validate refuses an option token the parser refuses with
	// ErrIllegalRunOption. Only the present fields ride the exec.
	Validate(ctx context.Context, opts routeOptions) error
}

// bashOptionFlags is the seam over skills/autopilot/parse-flags.sh for the
// run options. The script is exec'd as argv with the composed tokens; its
// exit-64 usage refusal is the vocabulary's verdict, so the seam reads the
// exit code and never parses prose (the bashAutopilotFlags shape).
type bashOptionFlags struct {
	root func() (string, error)
}

// Validate execs the parser with the parser-owned tokens of the present
// fields. An empty option set has nothing for the parser to read: it execs
// nothing. Concurrency, the advisor token, and the caps are not the parser's
// vocabulary — they are checked by the route (SPEC-046 M3) and by the advisor
// seam.
func (v *bashOptionFlags) Validate(ctx context.Context, opts routeOptions) error {
	tokens := parserTokens(opts)
	if len(tokens) == 0 {
		return nil
	}
	script, err := v.pluginFile("skills/autopilot/parse-flags.sh")
	if err != nil {
		return err
	}
	_, err = bash(ctx, append([]string{script}, tokens...))
	if err == nil {
		return nil
	}
	if exitCodeOf(err) == 64 {
		return fmt.Errorf("%w: %s is refused by the plugin's flag parser (%v)",
			ErrIllegalRunOption, strings.Join(tokens, " "), err)
	}
	return err
}

// AdvisorValidator is the advisor-token seam of the ticket route (SPEC-046 M3):
// the model-token grammar is the plugin's own — skills/advisor/parse-flags.sh
// (SPEC-039 M37) — never a Go copy of the charset.
type AdvisorValidator interface {
	// Validate refuses a token the advisor parser refuses with
	// ErrIllegalAdvisorModel. The token is the request's with_advisor value:
	// "true" names the bare flag, any other value the =<model> form.
	Validate(ctx context.Context, token string) error
}

// bashAdvisorFlags is the seam over skills/advisor/parse-flags.sh. The script
// is exec'd as argv with the flag form the token names; its exit-64 refusal is
// the grammar's verdict — the reserved null and --clear tokens included.
type bashAdvisorFlags struct {
	root func() (string, error)
}

// Validate execs the advisor parser with the composed advisor flag.
func (v *bashAdvisorFlags) Validate(ctx context.Context, token string) error {
	script, err := v.pluginFile("skills/advisor/parse-flags.sh")
	if err != nil {
		return err
	}
	flag := "--with-advisor"
	if token != advisorOn {
		flag = "--with-advisor=" + token
	}
	_, err = bash(ctx, []string{script, flag})
	if err == nil {
		return nil
	}
	if exitCodeOf(err) == 64 {
		return fmt.Errorf("%w: %q is refused by the plugin's advisor parser (%v)",
			ErrIllegalAdvisorModel, token, err)
	}
	return err
}

// exitCodeOf answers a command's exit code from the error it returned, and
// -1 when the error names none (the spawn itself failed).
func exitCodeOf(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// pluginFile resolves one script of the plugin root. The seams exec the
// plugin's own CLIs — the ADR 0001 boundary — and never a copy of them.
func pluginFile(root func() (string, error), rel string) (string, error) {
	dir, err := root()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, rel), nil
}

func (t *ticketCLI) pluginFile(rel string) (string, error) {
	return pluginFile(t.root, rel)
}

func (m *bashModelMap) pluginFile(rel string) (string, error) {
	return pluginFile(m.root, rel)
}

func (v *bashOptionFlags) pluginFile(rel string) (string, error) {
	return pluginFile(v.root, rel)
}

func (v *bashAdvisorFlags) pluginFile(rel string) (string, error) {
	return pluginFile(v.root, rel)
}

// ModelSlugValidator is the model-override seam of the ticket route
// (SPEC-056 ### CDT-869 AC4): the model-slug grammar is the plugin's own —
// skills/model-map/slug-grammar.sh (SPEC-037 M37) — never a Go copy of the
// charset.
type ModelSlugValidator interface {
	// ValidateSlug refuses a slug the grammar's reject class refuses, with
	// ErrIllegalModelSlug.
	ValidateSlug(ctx context.Context, slug string) error
}

// slugGrammarWarn is the seam script's warn exit class: a well-formed slug
// whose prefix the roster does not know. The script names the caller as the
// decider, and the Chief rides it — a new model family is not a malformed
// request.
const slugGrammarWarn = 2

// bashModelSlug is the seam over skills/model-map/slug-grammar.sh `--check`.
// The script is exec'd as argv with the token as one value, and its exit class
// is the grammar's verdict — the bashAdvisorFlags shape.
type bashModelSlug struct {
	root func() (string, error)
}

// ValidateSlug execs the grammar with the model the request names.
func (v *bashModelSlug) ValidateSlug(ctx context.Context, slug string) error {
	script, err := v.pluginFile("skills/model-map/slug-grammar.sh")
	if err != nil {
		return err
	}
	_, err = bash(ctx, []string{script, "--check", slug})
	if err == nil {
		return nil
	}
	if exitCodeOf(err) == slugGrammarWarn {
		return nil
	}
	return fmt.Errorf("%w: %q is refused by the plugin's model-slug grammar (%v)",
		ErrIllegalModelSlug, slug, err)
}

func (v *bashModelSlug) pluginFile(rel string) (string, error) {
	return pluginFile(v.root, rel)
}

// TicketReader is the read-only ticket-store seam (SPEC-056 ### CDT-869 AC3):
// the open items of the plugin-owned backlog store, for the Run a ticket
// dialog's suggestions. The control plane owns no ticket record — this seam
// reads, and there is no write verb.
type TicketReader interface {
	// Open answers the store's open items. A store the seam cannot read is
	// the empty set, never a failure the page has to answer.
	Open(ctx context.Context) ([]TicketSummary, error)
}

// TicketSummary is one open store item as the dialog lists it: the id a
// ticket route runs, the item's title, and its state in the store's own words.
type TicketSummary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
}

// openTicketsCap bounds one store read: a project's backlog is a list a page
// can render, and a read that answers more than this is truncated, never sent
// whole.
const openTicketsCap = 300

// sweepOpenTickets is the seam over skills/backlog/sweep.sh `merge-open` — the
// store's own open-item read, exec'd as argv, stdin unused. An empty
// --linear-json names no tracker file (the verb's documented /dev/null path),
// so the answer is the local store alone and chiefd gains no Linear
// dependency. Every failure — no script, no store directory, a store the
// process cannot read, output the verb did not write — is the empty set with a
// nil error: the dialog opens with no suggestions and its form still submits
// (AC3). The read writes nothing.
type sweepOpenTickets struct {
	// root is the plugin root the verb is resolved from.
	root func() (string, error)
	// store is the backlog root ($MROOT — SPEC-009 § Backlog root rule).
	store func() (string, error)
}

// sweepTicketRow is one JSONL row of the merge-open verb. Only the four fields
// the dialog reads are decoded; the verb's rest is data the seam ignores.
type sweepTicketRow struct {
	LinearID string `json:"linear_id"`
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Status   string `json:"status"`
}

// Open runs `sweep.sh merge-open` for the store's open items.
func (s *sweepOpenTickets) Open(ctx context.Context) ([]TicketSummary, error) {
	script, err := s.pluginFile("skills/backlog/sweep.sh")
	if err != nil {
		return nil, nil
	}
	store, err := s.store()
	if err != nil {
		return nil, nil
	}
	out, err := bash(ctx, []string{script, "merge-open",
		"--linear-json", "", "--local-root", store})
	if err != nil {
		return nil, nil
	}
	var tickets []TicketSummary
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row sweepTicketRow
		if jsonUnmarshal([]byte(line), &row) != nil {
			continue
		}
		// A store item's run id is its tracker id when it has one; the slug is
		// the id an item added without a tracker carries (SPEC-046 M8).
		id := strings.TrimSpace(row.LinearID)
		if id == "" {
			id = strings.TrimSpace(row.Slug)
		}
		if id == "" {
			continue
		}
		tickets = append(tickets, TicketSummary{ID: id,
			Title: strings.TrimSpace(row.Title), State: strings.TrimSpace(row.Status)})
		if len(tickets) >= openTicketsCap {
			break
		}
	}
	return tickets, nil
}

func (s *sweepOpenTickets) pluginFile(rel string) (string, error) {
	return pluginFile(s.root, rel)
}

func (p *intercomPhone) pluginFile(rel string) (string, error) {
	return pluginFile(p.root, rel)
}

// CardWriter is the card seam: the writer of the one decision card an operator
// ruling records (SPEC-056 ### CDT-871 AC4). The real implementation is the
// plugin's own writer, skills/autopilot/append-card.sh — the only writer of the
// ledger (SPEC-033 AC6/M13), which chiefd never writes directly.
type CardWriter interface {
	AppendCard(ctx context.Context, card CardRecord) error
}

// CardRecord is one decision card chiefd asks the plugin to append. The card's
// optionals stay the writer's defaults: the answer carries no bump, no council
// pair, and no blocking condition (SPEC-056 ### CDT-871 AC4).
type CardRecord struct {
	Workflow      string
	TicketID      string
	Gate          string
	Decision      string
	DecidedBy     string
	RunID         string
	Actor         string
	Rationale     string
	CorrectionSeq int64
}

// appendCardCLI is the seam over skills/autopilot/append-card.sh. The script is
// exec'd as argv — never sourced, never a shell string — and the ruling's text
// travels as one argument, so it never becomes code (AGENTS.md § Code
// Conventions). The writer hard-fails (64) on every refusal, so a nil error is
// the proof one card landed.
type appendCardCLI struct {
	root func() (string, error)
}

// AppendCard appends one card with the writer's frozen 13 positional fields and
// the correction link.
func (w *appendCardCLI) AppendCard(ctx context.Context, card CardRecord) error {
	script, err := w.pluginFile("skills/autopilot/append-card.sh")
	if err != nil {
		return err
	}
	args := []string{
		script,
		card.Workflow, card.TicketID, card.Gate, card.Decision, card.DecidedBy,
		"null",               // bump: no release rides an answer card
		cardAnswerConfidence, // confidence: the ruling is stated
		"null",               // blocking_condition: the answer clears one
		card.RunID,           // run_id
		"0", "0",             // iteration, wall_clock_s: the Chief keeps neither
		card.Actor, card.Rationale, // actor, rationale
		"--correction-seq", strconv.FormatInt(card.CorrectionSeq, 10),
	}
	_, err = bash(ctx, args)
	return err
}

func (w *appendCardCLI) pluginFile(rel string) (string, error) {
	return pluginFile(w.root, rel)
}

// Phone is the operator channel for halts (AC5): the Intercom as the phone
// channel. The real implementation is the intercom CLI
// (skills/intercom/intercom.sh, SPEC-038) writing one outbox record the
// poller drains to Telegram.
type Phone interface {
	Page(ctx context.Context, runID, message string) error
}

// intercomPhone is the seam over skills/intercom/intercom.sh `send`. The
// message travels as one argv value; the record root and the bot token stay
// the CLI's own (INTERCOM_STATE_ROOT / the token funnel), inherited through
// the environment.
type intercomPhone struct {
	root func() (string, error)
	// sid pins the operator session; empty lets the CLI resolve its own
	// (INTERCOM_SID, then CLAUDE_SESSION_ID, then the newest transcript).
	sid string
}

// Page sends one halt page.
func (p *intercomPhone) Page(ctx context.Context, _, message string) error {
	script, err := p.pluginFile("skills/intercom/intercom.sh")
	if err != nil {
		return err
	}
	args := []string{script, "send"}
	if p.sid != "" {
		args = append(args, "--sid", p.sid)
	}
	args = append(args, message)
	_, err = bash(ctx, args)
	return err
}

// --- The post-release seams (SPEC-063 ### CDT-861) --------------------------

// The plugin identities the update leg names: the marketplace, the plugin, and
// the record the installed version is read from.
const (
	pluginMarketplaceName = "cold-dark-void"
	pluginEdgeName        = "dev-team-edge@" + pluginMarketplaceName
	pluginGitTimeoutEnv   = "CLAUDE_CODE_PLUGIN_GIT_TIMEOUT_MS=500000"
	installedPluginsRel   = ".claude/plugins/installed_plugins.json"
	// detachedSetupTimeout is the deploy child's bound, in seconds: setup.sh
	// builds, installs, and restarts the unit inside it.
	detachedSetupTimeout = 900
	// deployVersionTimeout bounds one /v1/version read: the leg folds the
	// reading on the next boot, so a hung service is an error, never a hung pass.
	deployVersionTimeout = 5 * time.Second
)

// CIWatch is the CI seam of the post-release watch: the release commit's runs,
// one run's jobs, one job's failed log, and the one rerun a cancelled run gets.
// The real implementation is the `gh` CLI (AC2–AC4); tests inject the readings.
type CIWatch interface {
	Runs(ctx context.Context, sha string) ([]CiRun, error)
	Jobs(ctx context.Context, runID string) ([]CiJob, error)
	FailedLog(ctx context.Context, jobID string) (string, error)
	Rerun(ctx context.Context, runID string) error
}

// PluginUpdate is the plugin seam (AC6): the marketplace update, the plugin
// update with the clone-timeout env, and the installed-version read. The real
// implementation is the plugin CLI and the plugin install record; tests inject
// both.
type PluginUpdate interface {
	MarketplaceUpdate(ctx context.Context) error
	UpdatePlugin(ctx context.Context) error
	InstalledVersion(ctx context.Context) (string, error)
}

// SelfDeploy is the chiefd deploy seam (AC7): spawn the plugin's own setup.sh
// detached, and read the served identity back from the running service. The real
// implementation execs setup.sh and GETs /v1/version; tests inject both.
type SelfDeploy interface {
	Spawn(ctx context.Context) error
	Version(ctx context.Context) (DeployVersion, error)
}

// DeployVersion is the served identity the deploy leg verifies: the commit and
// plugin version GET /v1/version answers (SPEC-043 CDT-678 AC1).
type DeployVersion struct {
	Commit        string `json:"commit"`
	PluginVersion string `json:"plugin_version"`
}

// ghCIWatch is the seam over the `gh` CLI. Every argv is a value, so a SHA and a
// run id never become code (AGENTS.md § Code Conventions). The gh 2.108 JSON
// fields the spec validated are the decoded set.
type ghCIWatch struct {
	// gh is the CLI runner seam: one argv, stdout, error.
	gh func(ctx context.Context, args ...string) (string, error)
}

// ghRunRow is one `gh run list --json` row: the fields the watch reads.
type ghRunRow struct {
	DatabaseID json.Number `json:"databaseId"`
	HeadSHA    string      `json:"headSha"`
	Status     string      `json:"status"`
	Conclusion string      `json:"conclusion"`
	Attempt    json.Number `json:"attempt"`
	URL        string      `json:"url"`
}

// Runs runs `gh run list --commit <sha> --json headSha,status,conclusion,
// databaseId,attempt,url`. A gh error is returned: the leg reads it as the
// not-green arm (AC2), never as an empty success.
func (g *ghCIWatch) Runs(ctx context.Context, sha string) ([]CiRun, error) {
	out, err := g.gh(ctx, "run", "list", "--commit", sha, "--json",
		"headSha,status,conclusion,databaseId,attempt,url")
	if err != nil {
		return nil, err
	}
	var rows []ghRunRow
	if err := jsonUnmarshal([]byte(out), &rows); err != nil {
		return nil, fmt.Errorf("chief: gh run list: %w", err)
	}
	runs := make([]CiRun, 0, len(rows))
	for _, r := range rows {
		attempt, _ := r.Attempt.Int64()
		runs = append(runs, CiRun{
			DatabaseID: r.DatabaseID.String(), HeadSHA: r.HeadSHA,
			Status: r.Status, Conclusion: r.Conclusion,
			Attempt: int(attempt), URL: r.URL,
		})
	}
	return runs, nil
}

// ghJobRow is one `gh run view --json jobs` job.
type ghJobRow struct {
	DatabaseID json.Number `json:"databaseId"`
	Name       string      `json:"name"`
	Status     string      `json:"status"`
	Conclusion string      `json:"conclusion"`
}

// ghJobsView is `gh run view --json jobs`'s whole answer: the job rows under the
// `jobs` key. The CLI wraps them in an object — the bare array is `gh run list`
// only — so decoding the array form fails every production read.
type ghJobsView struct {
	Jobs []ghJobRow `json:"jobs"`
}

// Jobs runs `gh run view <id> --json jobs`.
func (g *ghCIWatch) Jobs(ctx context.Context, runID string) ([]CiJob, error) {
	out, err := g.gh(ctx, "run", "view", runID, "--json", "jobs")
	if err != nil {
		return nil, err
	}
	var view ghJobsView
	if err := jsonUnmarshal([]byte(out), &view); err != nil {
		return nil, fmt.Errorf("chief: gh run view: %w", err)
	}
	jobs := make([]CiJob, 0, len(view.Jobs))
	for _, r := range view.Jobs {
		jobs = append(jobs, CiJob{
			DatabaseID: r.DatabaseID.String(), Name: r.Name,
			Status: r.Status, Conclusion: r.Conclusion,
		})
	}
	return jobs, nil
}

// FailedLog runs `gh run view --job <id> --log-failed`.
func (g *ghCIWatch) FailedLog(ctx context.Context, jobID string) (string, error) {
	return g.gh(ctx, "run", "view", "--job", jobID, "--log-failed")
}

// Rerun runs `gh run rerun <id> --failed` — the run database id, AC3.
func (g *ghCIWatch) Rerun(ctx context.Context, runID string) error {
	_, err := g.gh(ctx, "run", "rerun", runID, "--failed")
	return err
}

// ghCLI runs one `gh` argv and answers stdout. The default behind ghCIWatch.
func ghCLI(ctx context.Context, args ...string) (string, error) {
	return runArgv(ctx, "gh "+strings.Join(args, " "), nil,
		append([]string{"gh"}, args...)...)
}

// pluginCLI is the seam over the plugin's own update CLIs and the plugin install
// record. The commands run as argv through the plugin root's shell (the ADR 0001
// boundary); the record path is the user's home, read only.
type pluginCLI struct {
	// home resolves the user's home directory.
	home func() (string, error)
	// run is the command seam: env-prefixed argv, stdout, error.
	run func(ctx context.Context, env []string, args ...string) (string, error)
}

// MarketplaceUpdate runs `claude plugin marketplace update cold-dark-void`.
func (p *pluginCLI) MarketplaceUpdate(ctx context.Context) error {
	_, err := p.run(ctx, nil, "claude", "plugin", "marketplace", "update",
		pluginMarketplaceName)
	return err
}

// UpdatePlugin runs the plugin update with the clone-timeout env (AC6).
func (p *pluginCLI) UpdatePlugin(ctx context.Context) error {
	_, err := p.run(ctx, []string{pluginGitTimeoutEnv}, "claude", "plugin",
		"update", pluginEdgeName)
	return err
}

// installedPluginsRecord is the shape of ~/.claude/plugins/installed_plugins.json
// the version is read from: the plugin key with its installed entries. The
// scope rides each entry, so one key can carry the same plugin installed for
// more than one scope.
type installedPluginsRecord struct {
	Plugins map[string][]struct {
		Scope   string `json:"scope"`
		Version string `json:"version"`
	} `json:"plugins"`
}

// InstalledVersion reads the installed version of the edge plugin. The record's
// entries are the plugin's installs, one per scope: one version across them is
// the installed version, and more than one version is an install this leg cannot
// answer — an ambiguous read blocks with its own sentence (AC6) rather than
// verifying the release against one entry the install did not name as current.
func (p *pluginCLI) InstalledVersion(ctx context.Context) (string, error) {
	home, err := p.home()
	if err != nil {
		return "", err
	}
	raw, err := readFile(filepath.Join(home, filepath.FromSlash(installedPluginsRel)))
	if err != nil {
		return "", fmt.Errorf("chief: read %s: %w", installedPluginsRel, err)
	}
	var rec installedPluginsRecord
	if err := jsonUnmarshal(raw, &rec); err != nil {
		return "", fmt.Errorf("chief: decode %s: %w", installedPluginsRel, err)
	}
	entries := rec.Plugins[pluginEdgeName]
	version := ""
	for _, e := range entries {
		v := strings.TrimSpace(e.Version)
		if v == "" {
			continue
		}
		if version != "" && version != v {
			return "", fmt.Errorf("chief: %s carries %s at %s and %s — the install "+
				"names no single current version", installedPluginsRel,
				pluginEdgeName, version, v)
		}
		version = v
	}
	if version == "" {
		return "", fmt.Errorf("chief: %s names no installed %s",
			installedPluginsRel, pluginEdgeName)
	}
	return version, nil
}

// setupDeploy is the seam over skills/control-plane/setup.sh and the served
// /v1/version read. The spawn is detached and bounded by `timeout 900`, so the
// restart of dev-team-chiefd.service that setup.sh performs does not take the
// deploy child with it (AC7).
type setupDeploy struct {
	root    func() (string, error)
	httpURL string
	// spawn is the detached-spawn seam; serve is the /v1/version seam.
	spawn func(ctx context.Context, argv []string) error
	serve func(ctx context.Context, url string) (DeployVersion, error)
}

// Spawn execs `timeout 900 bash <root>/skills/control-plane/setup.sh` detached.
func (s *setupDeploy) Spawn(ctx context.Context) error {
	script, err := pluginFile(s.root, "skills/control-plane/setup.sh")
	if err != nil {
		return err
	}
	return s.spawn(ctx, []string{"timeout", strconv.Itoa(detachedSetupTimeout),
		"bash", script})
}

// Version reads GET /v1/version of the served chiefd. The read is bounded: a
// service mid-restart answers nothing, and a hung read must never hold the watch
// pass (SPEC-063 ### CDT-861 AC7).
func (s *setupDeploy) Version(ctx context.Context) (DeployVersion, error) {
	callCtx, cancel := context.WithTimeout(ctx, deployVersionTimeout)
	defer cancel()
	return s.serve(callCtx, s.httpURL)
}

// runArgv is the package's one argv runner: it execs one command under the
// caller's context, with the extra environment entries when any, and answers
// stdout. Untrusted text travels as argv, never as an assembled shell string
// (AGENTS.md § Code Conventions). The label names the command in the error, the
// cause stays wrapped so a seam reads the exit code out of the chain
// (parse-flags.sh names a malformed flag with 64), and the command's own output
// rides as the detail. The bash interpreter is dispatched to runBash so every
// bash exec shares one command build.
func runArgv(ctx context.Context, label string, env []string, args ...string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("chief: %s: an argv is needed", label)
	}
	if args[0] == "bash" {
		return runBash(ctx, label, env, args[1:]...)
	}
	return runCommand(ctx, label, env, exec.CommandContext(ctx, args[0], args[1:]...))
}

// runBash execs the bash interpreter with the script argv; every bash call in
// the package lands here and shares runCommand with the other argv.
func runBash(ctx context.Context, label string, env []string, args ...string) (string, error) {
	return runCommand(ctx, label, env, exec.CommandContext(ctx, "bash", args...))
}

// runCommand runs one built command under the caller's context and answers
// stdout; the failure carries the label, the wrapped cause, and the command's
// own output as the detail.
func runCommand(ctx context.Context, label string, env []string, cmd *exec.Cmd) (string, error) {
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail == "" {
			detail = strings.TrimSpace(out.String())
		}
		if detail != "" {
			return "", fmt.Errorf("chief: %s failed: %w: %s", label, err, detail)
		}
		return "", fmt.Errorf("chief: %s failed: %w", label, err)
	}
	return out.String(), nil
}

// argvLabel names one argv by the command it execs: the base of argv[0], and
// the fallback when the argv is empty.
func argvLabel(args []string, fallback string) string {
	if len(args) == 0 {
		return fallback
	}
	return filepath.Base(args[0])
}

// bash runs one bash argv and returns stdout, named by the script it execs.
func bash(ctx context.Context, args []string) (string, error) {
	return runBash(ctx, argvLabel(args, "bash"), nil, args...)
}

// jsonUnmarshal is the package's one decode helper.
func jsonUnmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }

// readFile is the package's one file-read helper.
func readFile(path string) ([]byte, error) { return os.ReadFile(path) }

// defaultHome resolves the user's home directory the plugin install record
// lives under.
func defaultHome() (string, error) {
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		return h, nil
	}
	return os.UserHomeDir()
}

// spawnDetached starts one argv in its own session, so a restart of the caller's
// unit sends it no signal (SPEC-063 ### CDT-861 AC7). The child's output is
// discarded: the deploy's record is the journal and /v1/version, never a pipe
// that dies with the parent.
func spawnDetached(_ context.Context, argv []string) error {
	if len(argv) == 0 {
		return fmt.Errorf("chief: spawn needs an argv")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("chief: spawn %s: %w", filepath.Base(argv[0]), err)
	}
	// The child outlives this process by design: nobody reaps it, and the
	// deploy's proof is the served version, not the child's exit.
	go func() { _ = cmd.Wait() }()
	return nil
}

// servedVersion reads one GET and decodes the served build identity
// (SPEC-043 CDT-678 AC1). A refused connection is the error the leg retries on
// the next boot: a restarting chiefd answers nothing.
func servedVersion(ctx context.Context, url string) (DeployVersion, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return DeployVersion{}, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return DeployVersion{}, fmt.Errorf("chief: GET %s: %w", url, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if err != nil {
		return DeployVersion{}, err
	}
	if res.StatusCode != http.StatusOK {
		return DeployVersion{}, fmt.Errorf("chief: GET %s answers %d", url, res.StatusCode)
	}
	var v DeployVersion
	if err := jsonUnmarshal(raw, &v); err != nil {
		return DeployVersion{}, fmt.Errorf("chief: GET %s is no version document: %w", url, err)
	}
	return v, nil
}

// defaultVersionURL is the /v1/version read the deploy leg verifies against:
// the loopback service, the address chiefd binds by default.
const defaultVersionURL = "http://127.0.0.1:8090/v1/version"

// versionURLOf resolves the served /v1/version address the install reads: the
// install's own CP_VERSION_URL when it names one, else the origin of its
// CP_HTTP_URL with /v1/version appended (skills/control-plane/setup.sh owns both
// keys, and CP_VERSION_URL defaults to exactly that composition), and the loopback
// default when neither env is set.
func versionURLOf() string {
	if u := strings.TrimSpace(os.Getenv("CP_VERSION_URL")); u != "" {
		return u
	}
	if u := strings.TrimSpace(os.Getenv("CP_HTTP_URL")); u != "" {
		if i := strings.Index(u, "/v1/"); i >= 0 {
			return u[:i] + "/v1/version"
		}
		return strings.TrimSuffix(u, "/") + "/v1/version"
	}
	return defaultVersionURL
}

// execEnv runs one argv with extra environment entries and answers stdout,
// named by the command it execs.
func execEnv(ctx context.Context, env []string, args ...string) (string, error) {
	return runArgv(ctx, argvLabel(args, "command"), env, args...)
}

// jsonMarshal is the package's one encode helper.
func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
