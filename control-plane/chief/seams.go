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
	"regexp"
	"strconv"
	"strings"
	"sync"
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

// phoneConfigRelPath is the record root's project config the phone channel is
// read from (SPEC-064, record-ownership.md row 13). The setting is the
// top-level `phone_sid` string, beside `linear_sync`.
const phoneConfigRelPath = ".claude/dev-team/config.json"

// phoneState is one reading of the phone channel (SPEC-064 § "Setting home and
// shape"). The zero value is the off arm: a chief with no setting read pages
// nothing.
type phoneState int

const (
	// phoneOff is the deliberate silence: no call, no record, no report.
	phoneOff phoneState = iota
	// phoneConfigured carries a usable sid every page names with --sid.
	phoneConfigured
	// phoneBroken is a setting chiefd cannot use (an unreadable file, invalid
	// JSON, a non-string value, an unusable sid) and a configured sid the CLI
	// rejects at page time. It pages nothing and reports once.
	phoneBroken
)

// phoneChannel is the phone channel of one chiefd process (SPEC-064 AC1/AC6):
// the setting read at startup, the sid a configured channel passes as --sid,
// and the one report a broken channel owes the operator.
type phoneChannel struct {
	mu       sync.Mutex
	state    phoneState
	sid      string
	cause    string
	reported bool
}

// phoneGate answers one page's two questions (SPEC-064 AC1/AC6): may the page
// go out, and is there a report the operator has not heard. A configured
// channel pages and says nothing; an off channel is silent; a broken one names
// its cause the first time and never again.
func (p *phoneChannel) gate() (allow bool, report string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == phoneConfigured {
		return true, ""
	}
	if p.state == phoneBroken && !p.reported {
		p.reported = true
		return false, p.cause
	}
	return false, ""
}

// channelSID is the sid a configured channel pins as --sid ("" for any other
// arm, where no page goes out at all).
func (p *phoneChannel) channelSID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != phoneConfigured {
		return ""
	}
	return p.sid
}

// stop closes a channel whose page failed for a configuration reason
// (SPEC-064 AC6): no later halt and no later tick pages again. The first close
// answers the report's cause.
func (p *phoneChannel) stop(cause string) (report string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state = phoneBroken
	p.cause = cause
	if p.reported {
		return ""
	}
	p.reported = true
	return cause
}

// readPhoneChannel resolves the phone channel from the record root's project
// config (SPEC-064 AC1). An absent file, an absent key, a null, and an empty
// string are off; a usable sid is configured; anything else — an unreadable
// file, invalid JSON, a non-string value, an unusable sid — is broken. chiefd
// reads this file alone: never INTERCOM_SID, never CLAUDE_SESSION_ID, never a
// transcript directory.
func readPhoneChannel(mroot func() (string, error)) *phoneChannel {
	root, err := mroot()
	if err != nil {
		return &phoneChannel{state: phoneBroken,
			cause: fmt.Sprintf("the record root is unreadable: %v", err)}
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(phoneConfigRelPath)))
	if err != nil {
		if os.IsNotExist(err) {
			return &phoneChannel{state: phoneOff}
		}
		return &phoneChannel{state: phoneBroken,
			cause: fmt.Sprintf("%s is unreadable: %v", phoneConfigRelPath, err)}
	}
	var doc map[string]json.RawMessage
	if err := jsonUnmarshal(raw, &doc); err != nil {
		return &phoneChannel{state: phoneBroken,
			cause: fmt.Sprintf("%s is not valid JSON: %v", phoneConfigRelPath, err)}
	}
	val, has := doc["phone_sid"]
	if !has || string(val) == "null" {
		return &phoneChannel{state: phoneOff}
	}
	var sid string
	if err := jsonUnmarshal(val, &sid); err != nil {
		return &phoneChannel{state: phoneBroken, cause: "phone_sid is not a string"}
	}
	if sid == "" {
		return &phoneChannel{state: phoneOff}
	}
	if !phoneSIDUsable(sid) {
		return &phoneChannel{state: phoneBroken,
			cause: "phone_sid is not a usable intercom session id"}
	}
	return &phoneChannel{state: phoneConfigured, sid: sid}
}

// phoneSIDPattern is the intercom sid grammar (skills/intercom/common.sh
// ir_sane_sid): letters, digits, dot, dash, underscore, at most 128 chars.
var phoneSIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// phoneSIDUsable is the Go reading of ir_sane_sid: the grammar above, no
// leading dot, and no ".." anywhere — a sid becomes a path segment under the
// intercom spool, so traversal is the refusal that matters most. The Bash
// original is the writer's rule (skills/control-plane/setup.sh delegates to
// ir_sane_sid); this mirror is the accepted cross-language copy of the plan's
// Copy-extract note (COPY-ACCEPTED: divergence-expected), and
// TestCDT905PhoneSIDGrammar pins the accept/reject set the CLI shares.
func phoneSIDUsable(sid string) bool {
	if !phoneSIDPattern.MatchString(sid) {
		return false
	}
	return !strings.HasPrefix(sid, ".") && !strings.Contains(sid, "..")
}

// phoneConfigFailure names the page failures that are a standing configuration
// failure (SPEC-064 AC6): the intercom CLI exiting 2 and naming no session id
// or a sid it refuses. Anything else (the token, the network, the poller) is a
// channel failure the bounded retry of SPEC-062 ### CDT-897 AC4 owns.
func phoneConfigFailure(err error) bool {
	if err == nil {
		return false
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 {
		return false
	}
	msg := err.Error()
	for _, needle := range []string{"no session id", "invalid --sid", "usable sid"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// intercomPhone is the seam over skills/intercom/intercom.sh `send`. The
// message travels as one argv value; the record root and the bot token stay
// the CLI's own (INTERCOM_STATE_ROOT / the token funnel), inherited through
// the environment.
type intercomPhone struct {
	root func() (string, error)
	// sid is the pin of a chief built by hand (WithSID). A chief built by New
	// carries a channel, and its setting is the sid (SPEC-064 AC1) — chiefd
	// never lets the CLI resolve INTERCOM_SID, CLAUDE_SESSION_ID, or a
	// transcript directory on its own.
	sid string
	// ch is the phone channel resolved at startup. nil is a seam built by
	// hand, which pages with the sid above and states nothing about a setting.
	ch *phoneChannel
}

// Page sends one halt page.
func (p *intercomPhone) Page(ctx context.Context, _, message string) error {
	script, err := p.pluginFile("skills/intercom/intercom.sh")
	if err != nil {
		return err
	}
	sid := p.sid
	if p.ch != nil {
		sid = p.ch.channelSID()
	}
	args := []string{script, "send"}
	if sid != "" {
		args = append(args, "--sid", sid)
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
	// deployLogDir is where the deploy child's log lands under the record root
	// (SPEC-063 ### CDT-908 AC2) — git-ignored, beside the run journal it names.
	deployLogDir = ".claude/runs/chief/deploy"
	// deployExitEnv names the file the deploy child stamps its exit code into.
	deployExitEnv = "CHIEF_DEPLOY_EXIT_FILE"
	// deployMrootEnv, deployCpMrootEnv, and deployRunDBEnv are the environment
	// names the install path reads for the checkout root and the record database
	// (preflight.sh cp_pf_checkout, setup.sh cp_probe_db). The deploy child
	// carries them because its unit starts outside the checkout.
	deployMrootEnv   = "DEVTEAM_MROOT"
	deployCpMrootEnv = "DEVTEAM_CP_MROOT"
	deployRunDBEnv   = "DEVTEAM_RUN_DB"
	// deploySpawnBound bounds the one synchronous `systemd-run` call: the user
	// manager answers it as the transient unit is queued, so a manager that does
	// not answer is a spawn failure the leg asks about, never a hung leg
	// (SPEC-063 ### CDT-908 AC4). The child it started is the manager's own unit
	// and outlives this call.
	deploySpawnBound = 30 * time.Second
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

// SelfDeploy is the chiefd deploy seam (AC7): start the plugin's own setup.sh for
// one release outside this unit's cgroup, read the served identity back from the
// running service, and read the child's own exit code (SPEC-063 ### CDT-861 AC7,
// ### CDT-908 AC2/AC3). The real implementation execs setup.sh through
// `systemd-run --user` and GETs /v1/version; tests inject all three.
type SelfDeploy interface {
	// Spawn starts the deploy child for one release and answers the record of
	// the child it started: where its stdout and stderr ride, where its exit
	// code is stamped, and the transient unit it runs under.
	Spawn(ctx context.Context, rel DeployRelease) (DeployChildRecord, error)
	Version(ctx context.Context) (DeployVersion, error)
	// Exit answers the deploy child's stamped exit code for one release.
	// Recorded is false while the child has written no stamp: it is still
	// running, or it started before the stamp existed.
	Exit(ctx context.Context, version string) (DeployExit, error)
}

// DeployRelease is the release one deploy child builds and installs: the tag's
// version names its log, the commit is what the build checkout must stand on.
type DeployRelease struct {
	Version string
	SHA     string
}

// DeployChildRecord is the seam's answer about the child it started: the file its
// stdout and stderr ride, the file it stamps its exit code into, and the transient
// unit it runs under (SPEC-063 ### CDT-908 AC2/AC3).
type DeployChildRecord struct {
	LogPath  string
	ExitPath string
	Unit     string
}

// DeployExit is the deploy child's recorded exit: the code it stamped, and
// whether it stamped anything at all.
type DeployExit struct {
	Code     int
	Recorded bool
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
// /v1/version read. The child starts in a transient systemd user unit outside
// dev-team-chiefd.service's own cgroup, with its output appended to the release's
// deploy log and its exit code stamped beside it, so the restart of the unit that
// chiefd itself runs under takes nothing down with it and the leg can read the
// child's own record after the restart (SPEC-063 ### CDT-861 AC7, ### CDT-908
// AC1/AC2/AC3).
type setupDeploy struct {
	root    func() (string, error)
	mroot   func() (string, error)
	httpURL string
	// start is the detached-spawn seam; serve is the /v1/version seam;
	// exitFile and dirIs are the child's record reads. A test injects them all.
	start    func(ctx context.Context, child deployChild) error
	serve    func(ctx context.Context, url string) (DeployVersion, error)
	exitFile func(path string) ([]byte, error)
	dirIs    func(path string) bool
}

// Spawn starts `timeout 900 bash <root>/skills/control-plane/setup.sh` in a
// transient unit and answers where the child's record lands. The child starts in
// the record root and carries the checkout-anchor environment (AC1/AC3), and its
// PATH is the login-equivalent one: the service PATH the unit carries, plus the
// login dirs it lacks — setup.sh calls docker, go, systemctl, and curl by name,
// and the unit's PATH carries neither /usr/sbin nor $HOME/bin.
func (s *setupDeploy) Spawn(ctx context.Context, rel DeployRelease) (DeployChildRecord, error) {
	script, err := pluginFile(s.root, "skills/control-plane/setup.sh")
	if err != nil {
		return DeployChildRecord{}, err
	}
	root, err := s.mroot()
	if err != nil {
		return DeployChildRecord{}, err
	}
	rec := deployRecordFor(root, rel.Version)
	if err := os.MkdirAll(filepath.Dir(rec.LogPath), 0o755); err != nil {
		return rec, fmt.Errorf("chief: the deploy log directory %s is unwritable: %w",
			filepath.Dir(rec.LogPath), err)
	}
	home, err := defaultHome()
	if err != nil {
		return rec, err
	}
	env := []string{
		"PATH=" + loginEquivalentPath(os.Getenv("PATH"), home, s.dirIsOrOSStat()),
		// The child's checkout anchor: preflight.sh reads $DEVTEAM_CP_MROOT for
		// the checkout and setup.sh reads $DEVTEAM_MROOT for the journal, the
		// plugin root, and the pid file. A transient user unit starts in $HOME,
		// where no control-plane/go.mod resolves (SPEC-043 M5, CDT-666).
		deployCpMrootEnv + "=" + root,
		deployMrootEnv + "=" + root,
	}
	// The record database chiefd is serving is the one the deploy must probe:
	// forward it when the service environment names one, and name nothing
	// otherwise, so setup.sh falls back to $MROOT/.claude/runs/run.db.
	if db := strings.TrimSpace(os.Getenv(deployRunDBEnv)); db != "" {
		env = append(env, deployRunDBEnv+"="+db)
	}
	return rec, s.start(ctx, deployChild{
		unit: rec.Unit,
		dir:  root,
		log:  rec.LogPath,
		exit: rec.ExitPath,
		env:  env,
		argv: []string{"timeout", strconv.Itoa(detachedSetupTimeout), "bash", script},
	})
}

// dirIsOrOSStat answers the seam's directory probe: the injected one when the
// test set it, the real filesystem otherwise.
func (s *setupDeploy) dirIsOrOSStat() func(string) bool {
	if s.dirIs != nil {
		return s.dirIs
	}
	return pathIsDir
}

// Exit reads the exit code the deploy child stamped for one release. No readable
// stamp is no exit code: the child is still running, and the leg keeps waiting
// for the served identity (AC2). A stamp that reads as no integer is an error —
// a half-written stamp proves nothing about the deploy.
func (s *setupDeploy) Exit(_ context.Context, version string) (DeployExit, error) {
	root, err := s.mroot()
	if err != nil {
		return DeployExit{}, err
	}
	read := s.exitFile
	if read == nil {
		read = readFile
	}
	raw, err := read(deployExitPath(root, version))
	if err != nil {
		return DeployExit{}, nil
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return DeployExit{}, fmt.Errorf("chief: the deploy exit stamp %s is no integer: %w",
			deployExitPath(root, version), err)
	}
	return DeployExit{Code: code, Recorded: true}, nil
}

// Version reads GET /v1/version of the served chiefd. The read is bounded: a
// service mid-restart answers nothing, and a hung read must never hold the watch
// pass (SPEC-063 ### CDT-861 AC7).
func (s *setupDeploy) Version(ctx context.Context) (DeployVersion, error) {
	callCtx, cancel := context.WithTimeout(ctx, deployVersionTimeout)
	defer cancel()
	return s.serve(callCtx, s.httpURL)
}

// deployRecordFor names one release's deploy record under the record root: the
// log its stdout and stderr ride, the exit stamp it writes, and the transient
// unit it runs under.
func deployRecordFor(root, version string) DeployChildRecord {
	return DeployChildRecord{
		LogPath:  deployLogPath(root, version),
		ExitPath: deployExitPath(root, version),
		Unit:     deployUnitName(version),
	}
}

// deployUnitName names the transient systemd user unit one release's deploy child
// runs under, outside dev-team-chiefd.service's cgroup (AC3). One helper names it
// for the record and for the leg's rows.
func deployUnitName(version string) string {
	return "dev-team-chief-deploy-" + tagVersion(version)
}

// deployLogPath is the deploy child's log for one release:
// $MROOT/.claude/runs/chief/deploy/<version>.log (SPEC-063 ### CDT-908 AC2).
func deployLogPath(root, version string) string {
	return filepath.Join(root, filepath.FromSlash(deployLogDir),
		tagVersion(version)+".log")
}

// deployExitPath is the exit stamp the deploy child writes beside its log — the
// record the leg reads after its own unit has restarted.
func deployExitPath(root, version string) string {
	return strings.TrimSuffix(deployLogPath(root, version), ".log") + ".exit"
}

// loginEquivalentPath answers the PATH the deploy child starts with: the parent's
// PATH, then every login-shell directory it lacks (SPEC-063 ### CDT-908 AC1). The
// dirs are appended, never prepended, so the unit's own dirs keep precedence, and
// a dir that does not exist is not named.
func loginEquivalentPath(base, home string, isDir func(string) bool) string {
	dirs := loginPathDirs(home)
	kept := []string(nil)
	for _, e := range strings.Split(strings.Trim(base, ":"), ":") {
		if e != "" {
			kept = append(kept, e)
		}
	}
	out := append(kept, loginDirs(base, dirs, isDir)...)
	return strings.Join(out, ":")
}

// loginHomePathDirs are the invoking user's own tool dirs, named under $HOME and
// in login-shell precedence. Paired with units.sh's CP_LOGIN_HOME_PATH_DIRS by
// TestTheLoginPathPolicyPairsTheShellLookup — the one login-path policy ships as
// two implementations (bash and Go) over one pinned list.
var loginHomePathDirs = []string{"bin", ".local/bin", ".grok/bin"}

// loginSystemPathDirs mirrors units.sh's CP_LOGIN_SYSTEM_PATH_DIRS.
var loginSystemPathDirs = []string{"/usr/local/sbin", "/usr/sbin",
	"/usr/local/bin", "/usr/bin", "/bin"}

// loginPathDirs answers the login-equivalent dirs in policy order: the user's own
// dirs first, then the system dirs a login shell adds.
func loginPathDirs(home string) []string {
	dirs := make([]string, 0, len(loginHomePathDirs)+len(loginSystemPathDirs))
	if strings.TrimSpace(home) != "" {
		for _, d := range loginHomePathDirs {
			dirs = append(dirs, home+"/"+d)
		}
	}
	return append(dirs, loginSystemPathDirs...)
}

// loginDirs answers the login dirs one PATH value lacks, in loginPathDirs order,
// skipping the dirs that do not exist.
func loginDirs(base string, dirs []string, isDir func(string) bool) []string {
	var out []string
	for _, d := range dirs {
		if d == "" || pathInList(base, d) || !isDir(d) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// pathInList reports whether one PATH value already names one directory.
func pathInList(pathValue, dir string) bool {
	for _, e := range strings.Split(pathValue, ":") {
		if strings.TrimSuffix(e, "/") == strings.TrimSuffix(dir, "/") {
			return true
		}
	}
	return false
}

// deployToolRule is one entry of the deploy child's tool policy: the command
// AC1 names, whether a missing lookup blocks the deploy, and the fallback
// setup.sh documents for it. The policy is the AC1 list read against the script:
// a tool with a fallback the script always carries is named in the preflight's
// row, and a missing one never blocks a deploy that would install.
type deployToolRule struct {
	tool     string
	required bool
	fallback string
}

// deployToolPolicy covers every tool SPEC-063 ### CDT-908 AC1 names, in AC1's
// order, plus git (the build stamp and the checkout reads call it by name).
var deployToolPolicy = []deployToolRule{
	{tool: "docker", required: true},
	// The build resolves its toolchain INSIDE the pinned image: units.sh cp_build
	// passes `go build` to `docker run … "$CP_IMAGE"`, so no host go is on the
	// deploy path. AC1 names `go` "where the toolchain is resolved on the host";
	// on this path it is not, so a host lookup is named, never required.
	{tool: "go", fallback: "the build runs inside the pinned image (units.sh cp_build)"},
	{tool: "systemctl", required: true},
	{tool: "curl", fallback: "wget (setup.sh cp_served_version_read)"},
	{tool: "jq", fallback: "the awk JSON reader (setup.sh cp_json_field)"},
	{tool: "sqlite3", fallback: "the plain file copy (setup.sh cp_db_copy)"},
	{tool: "timeout", required: true},
	{tool: "bash", required: true},
	{tool: "git", required: true},
}

// deployRequiredTools is the blocking half of deployToolPolicy: the interpreter,
// the container build binary, systemctl for the unit restart, the bound `timeout`
// it runs under, and git. A test swaps this list to name its own fixture set.
var deployRequiredTools = deployToolNames(true)

// deployFallbackTools is the named-with-fallback half of deployToolPolicy.
var deployFallbackTools = deployToolNames(false)

// deployToolNames answers the tools of one half of the policy.
func deployToolNames(required bool) []string {
	var out []string
	for _, r := range deployToolPolicy {
		if r.required == required {
			out = append(out, r.tool)
		}
	}
	return out
}

// deployFallbackFor answers the documented fallback of one tool, and the empty
// string when the tool is a blocking one.
func deployFallbackFor(tool string) string {
	for _, r := range deployToolPolicy {
		if r.tool == tool {
			return r.fallback
		}
	}
	return ""
}

// missingTools answers the required deploy tools that resolve in no directory of
// one PATH value — the preflight AC4 runs before a run is suspended and before
// setup.sh is spawned.
func missingTools(pathValue string, isExec func(path string) bool) []string {
	return missingToolsFrom(deployRequiredTools, pathValue, isExec)
}

// missingNamedTools answers the policy's named-with-fallback tools that resolve in
// no directory: named in the preflight's row, never a block (AC1).
func missingNamedTools(pathValue string, isExec func(path string) bool) []string {
	return missingToolsFrom(deployFallbackTools, pathValue, isExec)
}

// missingToolsFrom answers the tools of one policy half that resolve in no
// directory of a PATH value, in the policy's own order.
func missingToolsFrom(tools []string, pathValue string,
	isExec func(path string) bool) []string {
	var missing []string
	for _, tool := range tools {
		if toolPathInList(pathValue, tool, isExec) == "" {
			missing = append(missing, tool)
		}
	}
	return missing
}

// toolPathInList answers the file one PATH value resolves one command to, and the
// empty string when it resolves to none. An empty entry is no directory: it is
// never the current working directory.
func toolPathInList(pathValue, tool string, isExec func(path string) bool) string {
	if strings.ContainsRune(tool, '/') {
		return ""
	}
	for _, dir := range strings.Split(pathValue, ":") {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, tool)
		if isExec(candidate) {
			return candidate
		}
	}
	return ""
}

// pathIsDir reports a directory that exists.
func pathIsDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// pathIsExec reports the file one command resolves to: it exists, it is no
// directory, and it carries an executable bit (preflight.sh reads a
// non-executable file on PATH as no tool at all — the same reading).
func pathIsExec(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	return st.Mode().Perm()&0o111 != 0
}

// deployChild names the child the spawn seam must start: the argv it runs, the
// extra environment it starts with, the file its stdout and stderr ride, the file
// it stamps its exit code into, and the transient unit it runs under.
type deployChild struct {
	unit string
	dir  string
	argv []string
	env  []string
	log  string
	exit string
}

// deployChildScript is the child's own shell: run the deploy argv, stamp the exit
// code where the leg can read it after chiefd's unit has restarted, and exit with
// the child's own code. The argv rides as "$@" — the values are never assembled
// into the script text (AGENTS.md § Code Conventions).
const deployChildScript = `code=0
"$@" || code=$?
if [ -n "${` + deployExitEnv + `:-}" ]; then
	printf '%s\n' "$code" > "${` + deployExitEnv + `}" || :
fi
exit "$code"`

// startDetachedUnit starts one deploy child in a transient systemd user unit,
// outside dev-team-chiefd.service's own cgroup, so the chiefd restart setup.sh
// performs signals nothing of the build, install, and restart that is running
// (SPEC-063 ### CDT-908 AC3). stdout and stderr append to the child's log, and
// `systemd-run --collect` garbage-collects the unit when it exits. The default
// behind setupDeploy.start.
func startDetachedUnit(ctx context.Context, child deployChild) error {
	if len(child.argv) == 0 {
		return fmt.Errorf("chief: the deploy spawn needs an argv")
	}
	if strings.TrimSpace(child.log) == "" || strings.TrimSpace(child.unit) == "" {
		return fmt.Errorf("chief: the deploy spawn needs a unit name and a log path")
	}
	// systemd parses `append:<path>` and `WorkingDirectory=<path>` by word, so a
	// value carrying whitespace names a path the unit will not open: the record
	// root is refused out loud rather than started into a unit that writes
	// nowhere.
	for _, v := range []struct{ name, value string }{
		{"unit name", child.unit}, {"deploy log", child.log},
		{"exit stamp", child.exit}, {"working directory", child.dir},
	} {
		if strings.ContainsAny(v.value, " \t\n") {
			return fmt.Errorf(
				"chief: the deploy spawn needs a %s with no whitespace, got %q",
				v.name, v.value)
		}
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return fmt.Errorf("chief: systemd-run is not on PATH, so the deploy child "+
			"cannot start outside %s: %w", chiefUnitName, err)
	}
	argv := deployUnitArgv(child)
	runCtx, cancel := context.WithTimeout(ctx, deploySpawnBound)
	defer cancel()
	if _, err := runArgv(runCtx, "systemd-run deploy", nil, argv...); err != nil {
		return err
	}
	return nil
}

// deployUnitArgv is the `systemd-run --user` argv that starts one deploy child:
// the transient unit's name, the directory it starts in, its stdout and stderr
// appended to the release's deploy log, the exit stamp it writes, the child's
// environment, and the child's argv behind `--` — every value an argv entry of
// its own, never assembled shell text (AGENTS.md § Code Conventions).
//
// The working directory is no decoration: a transient user unit starts in $HOME
// (systemd-run's `--same-dir` default is the caller's cwd, and chiefd's caller is
// the user manager), where `preflight.sh`'s checkout check resolves no
// `control-plane/go.mod` and the install refuses with rc=63 before the build
// (SPEC-063 ### CDT-908 AC1/AC3). The record root is both the working directory
// and the environment's checkout anchor, so the child resolves the same tree
// chiefd's own unit stamps (SPEC-043 M5, CDT-666).
func deployUnitArgv(child deployChild) []string {
	argv := []string{"systemd-run", "--user", "--quiet", "--collect",
		"--unit=" + child.unit,
		"--property=StandardOutput=append:" + child.log,
		"--property=StandardError=append:" + child.log,
		"--setenv=" + deployExitEnv + "=" + child.exit,
	}
	if strings.TrimSpace(child.dir) != "" {
		argv = append(argv, "--property=WorkingDirectory="+child.dir)
	}
	for _, e := range child.env {
		argv = append(argv, "--setenv="+e)
	}
	argv = append(argv, "--", "bash", "-c", deployChildScript, "chief-deploy")
	return append(argv, child.argv...)
}

// chiefUnitName is the unit the deploy must escape: the service chiefd runs under
// (KillMode=control-group), named in skills/control-plane/units.sh.
const chiefUnitName = "dev-team-chiefd.service"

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

// deployChildPath answers the PATH the deploy child starts with for a preflight
// that runs in chiefd's own process: the service PATH plus the login dirs it
// lacks. No readable home names no user dir, so the preflight fails closed on the
// tools a home would supply.
func deployChildPath() string {
	home, err := defaultHome()
	if err != nil {
		home = ""
	}
	return loginEquivalentPath(os.Getenv("PATH"), home, pathIsDir)
}

// deployToolPreflight answers the required deploy tools that resolve in no
// directory of the child's login-equivalent PATH (SPEC-063 ### CDT-908 AC4). The
// preflight is a filesystem lookup: it starts no process, so a deploy that cannot
// start is answered in the pass that finds it, never at the setup child's bound.
func deployToolPreflight() []string {
	return missingTools(deployChildPath(), pathIsExec)
}

// deployNamedToolPreflight answers the AC1 tools that setup.sh names a fallback
// for, and that resolve in no directory of the child's environment: the row names
// them, and a missing one blocks nothing (AC1).
func deployNamedToolPreflight() []string {
	return missingNamedTools(deployChildPath(), pathIsExec)
}

// deployLogTailBytes bounds one deploy-log read for a question's sentence: the
// tail the operator reads, never the whole build log.
const deployLogTailBytes = 8 << 10

// deployLogTail answers the last lines of one deploy log — the lines a failed
// deploy's question names (SPEC-063 ### CDT-908 AC2). An unreadable log is the
// error the question names; a log with no lines is the empty answer.
func deployLogTail(path string) (string, error) {
	raw, err := readFile(path)
	if err != nil {
		return "", fmt.Errorf("chief: read %s: %w", path, err)
	}
	if len(raw) > deployLogTailBytes {
		raw = raw[len(raw)-deployLogTailBytes:]
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if line = strings.TrimRight(line, "\r"); line != "" {
			lines = append(lines, line)
		}
	}
	const tailLines = 10
	if len(lines) > tailLines {
		lines = lines[len(lines)-tailLines:]
	}
	return strings.Join(lines, " | "), nil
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
