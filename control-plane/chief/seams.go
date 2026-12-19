package chief

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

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

// bash runs one bash argv and returns stdout. Untrusted text travels as
// argv, never as an assembled shell string (AGENTS.md § Code Conventions).
func bash(ctx context.Context, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, "bash", args...)
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail == "" {
			detail = strings.TrimSpace(out.String())
		}
		// The cause is wrapped, not formatted: a seam reads the exit code
		// out of the chain (parse-flags.sh names a malformed flag with 64).
		if detail != "" {
			return "", fmt.Errorf("chief: %s failed: %w: %s",
				filepath.Base(args[0]), err, detail)
		}
		return "", fmt.Errorf("chief: %s failed: %w", filepath.Base(args[0]), err)
	}
	return out.String(), nil
}

// jsonUnmarshal is the package's one decode helper.
func jsonUnmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }

// jsonMarshal is the package's one encode helper.
func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
