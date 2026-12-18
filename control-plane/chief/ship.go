package chief

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The shipped reading (SPEC-044 ### CDT-812 AC3) reads the two signals AC1's
// close leg reads: the ship-choice card the plugin wrote in the ticket's
// decision-card ledger, and the release commit that names the ticket on master.
// Both are file and CLI reads over the record root — the boundary
// docs/adr/0001 § "The narrow-interface boundary" names — and the local backlog
// store is not one of them: a ticket routed through the chiefd API has no
// backlog item, which is the defect this reading fixes (CDT-815, CDT-811).
//
// The card vocabulary, the ledger-set shape, and the master reading mirror the
// node agent's close leg (control-plane/agent/agent.go: terminalShipCard,
// cardLedgerPaths, masterCommitForTicket). The one difference is the ticket
// scope: this reading is the ticket's history, so no attempt boundary bounds it
// — a ship card any attempt wrote stands as long as the release landed.

// shipCardRelPath is the plugin's decision-card ledger directory under the
// record root (SPEC-033 M13). skills/autopilot/append-card.sh is its only
// writer; chiefd reads the file and never writes one.
const shipCardRelPath = ".claude/autopilot"

// cardGateShipChoice is the ship gate the ship-choice cards ask at, and
// cardDecisionProceed and cardDecisionMerge are its two ship verdicts — the
// vocabulary skills/autopilot/append-card.sh writes for a ship ruling. A
// ship-choice card with any other decision is no ship (SPEC-044 CDT-812 AC1a).
// The two gates beside ship-choice (cardGateScopeConfirm, cardGatePlanApprove)
// and the rest of the verdict vocabulary the phase ladder reads
// (cardDecisionHalt, cardDecisionRework, cardDecisionPR, cardDecisionApprove)
// are in the same closed sets (SPEC-044 ### CDT-816 AC2).
//
// cardDecisionApprove is the writer's clean-pass word at plan-approve
// (skills/autopilot/self-answer.md M4 § e: scope-confirm → proceed,
// plan-approve → approve, ship-choice → pr), so it is the plan-approve verdict
// the live ledgers carry most.
const (
	cardGateShipChoice   = "ship-choice"
	cardGateScopeConfirm = "scope-confirm"
	cardGatePlanApprove  = "plan-approve"
	cardDecisionProceed  = "proceed"
	cardDecisionApprove  = "approve"
	cardDecisionMerge    = "merge"
	cardDecisionHalt     = "halt"
	cardDecisionRework   = "rework"
	cardDecisionPR       = "pr"
)

// decisionCard is the part of one ledger line these readings take: the gate the
// card asked at, the verdict it carries, and the stamp the phase fold orders
// the ledger set on (chief.ledgerPhase). SPEC-033 M13's frozen key order
// carries all three; every other key is data this package never reads.
//
// The CDT-870 decisions reading adds the run key it filters on and the five
// fields the tab serves. BlockingCondition stays `any`: the writer emits a
// literal null, a bare digit, or a string (skills/autopilot/append-card.sh's
// json_str_or_null), and the reading serves the ledger's own shape verbatim.
type decisionCard struct {
	TS                string `json:"ts"`
	Decision          string `json:"decision"`
	Gate              string `json:"gate"`
	RunID             string `json:"run_id"`
	DecidedBy         string `json:"decided_by"`
	BlockingCondition any    `json:"blocking_condition"`
	Rationale         string `json:"rationale"`
	Actor             string `json:"actor"`
}

// cardLedgerPaths is the ticket's ledger set: its own ledger plus every nested
// child ledger the epic walker writes beside it — the <ticket>-*.jsonl prefix
// shape (SPEC-044 CDT-731 AC1). The set never widens past the prefix, so a
// neighbouring ticket's ledger (CDT-8155 beside CDT-815) is never in it. An
// unsafe ticket id is a refusal, never a path.
func (c *Chief) cardLedgerPaths(ticket string) ([]string, error) {
	if !ticketIDRE.MatchString(ticket) {
		return nil, fmt.Errorf("%w: %q is not a ticket id", ErrInvalid, ticket)
	}
	root, err := c.mroot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, shipCardRelPath)
	own := filepath.Join(dir, ticket+".jsonl")
	entries, err := os.ReadDir(dir)
	if err != nil {
		// No ledger directory: the ticket's own ledger is absent with it.
		return []string{own}, nil
	}
	prefix := ticket + "-"
	var children []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".jsonl") {
			children = append(children, name)
		}
	}
	sort.Strings(children)
	paths := make([]string, 0, len(children)+1)
	for _, name := range children {
		paths = append(paths, filepath.Join(dir, name))
	}
	return append(paths, own), nil
}

// foldLedgerCards walks the ticket's decision-card ledger set and hands every
// readable card to each, in set order — the ledger scaffold the package's two
// ledger readings share (SPEC-044 ### CDT-812 AC3's ship card, ### CDT-816
// AC1's phase fold). each answers whether the walk is done: true stops it, and
// foldLedgerCards answers true when a card stopped it, false when no card did.
//
// Every failure is a smaller walk, never a refusal: a ticket outside the safe
// shape, no ledger directory, an unreadable ledger, and a corrupt line are all
// skipped (chief/halts.go's torn-last-line rule — the rule SPEC-044
// ### CDT-812 AC3 and ### CDT-816 AC3 cite by its ship-card reader's name, and
// the rule this walker now carries). The cost is file reads over
// the record root and nothing else — the ### CDT-822 AC2 law: no subprocess per
// row or per request.
func (c *Chief) foldLedgerCards(ticket string, each func(decisionCard) bool) bool {
	paths, err := c.cardLedgerPaths(ticket)
	if err != nil {
		return false
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var card decisionCard
			if jsonUnmarshal([]byte(line), &card) != nil {
				continue
			}
			if each(card) {
				return true
			}
		}
	}
	return false
}

// DecisionCard is one decision card as the run detail's decisions tab reads it
// (SPEC-056 ### CDT-870 AC6). The fields are SPEC-033 M13's card keys, the ones
// the tab names; skills/autopilot/append-card.sh is the writer and chiefd only
// reads it.
type DecisionCard struct {
	TS                string `json:"ts"`
	Gate              string `json:"gate"`
	Decision          string `json:"decision"`
	DecidedBy         string `json:"decided_by"`
	BlockingCondition any    `json:"blocking_condition"`
	Rationale         string `json:"rationale"`
	Actor             string `json:"actor"`
}

// RunDecisions is the run's decision cards, read-only (SPEC-056 ### CDT-870
// AC6). The cards are the ticket's ledger set — its own ledger plus every
// nested child ledger — filtered to the run that wrote them, in ledger order.
// The walk, the skip rules, and the cost law are foldLedgerCards': no ledger,
// an unreadable ledger, and a corrupt line all answer a smaller list, so an
// absent history is an empty list at 200, never an error. Two refusals stay
// typed: an unknown run answers ErrUnknownRun, and a ticket outside the safe
// shape answers ErrInvalid — foldLedgerCards swallows that one to fail closed,
// so this reading asks cardLedgerPaths itself before it walks. A run with no
// ticket has no ledger, so it answers the empty list. The read writes no
// journal row and no ledger line.
func (c *Chief) RunDecisions(ctx context.Context, runID string) ([]DecisionCard, error) {
	rs, err := c.Run(ctx, runID)
	if err != nil {
		return nil, err
	}
	if rs.Ticket == "" {
		return nil, nil
	}
	if _, err := c.cardLedgerPaths(rs.Ticket); err != nil {
		return nil, err
	}
	var out []DecisionCard
	c.foldLedgerCards(rs.Ticket, func(card decisionCard) bool {
		if card.RunID != runID {
			return false
		}
		out = append(out, DecisionCard{
			TS: card.TS, Gate: card.Gate, Decision: card.Decision,
			DecidedBy: card.DecidedBy, BlockingCondition: card.BlockingCondition,
			Rationale: card.Rationale, Actor: card.Actor,
		})
		return false
	})
	return out, nil
}

// shipCardForTicket reports whether the ticket's ledger set carries a
// ship-choice card with a ship verdict — the card the operator's ship ruling
// wrote (SPEC-044 CDT-812 AC1a, AC3). Any card of the set counts: the reading
// is ticket-scoped history, so a ship card an earlier attempt wrote stands, and
// a later halt card does not undo the release that landed. No ledger, an
// unreadable ledger, and a ticket outside the safe shape all answer no card —
// the reading fails closed and the halt keeps the reading the journal gives it.
// The walk, the skip rules, and the cost law are foldLedgerCards'.
func (c *Chief) shipCardForTicket(ticket string) bool {
	return c.foldLedgerCards(ticket, func(card decisionCard) bool {
		if card.Gate != cardGateShipChoice {
			return false
		}
		return card.Decision == cardDecisionProceed || card.Decision == cardDecisionMerge
	})
}

// masterBranch is the branch the shipped reading reads: the default branch the
// plugin's release fold lands on (SPEC-044 CDT-812 AC1b).
const masterBranch = "master"

// masterLogDepth bounds the master log the reading takes, and
// masterCommitTimeout bounds the git call: a read that hangs is no commit,
// never a hung serve.
const (
	masterLogDepth      = 500
	masterCommitTimeout = 3 * time.Second
)

// masterCommitForTicket reports whether master carries a commit whose subject
// names the ticket — the release fold that shipped it (SPEC-044 CDT-812 AC1b,
// AC3). The id is untrusted text: it passes the ticket guard first and is
// matched on a word boundary, so CDT-717 never matches CDT-7171 (the CDT-805
// ticket-comparison lesson). Every failure is no commit: no repository, no
// master, an empty master, a git refusal, a timeout, an unsafe ticket.
//
// The log behind the match is read once per change of the master ref's on-disk
// state and the per-ticket match runs over the cached subjects (SPEC-044
// ### CDT-822 AC2). The board reads the ticket of every halted run that carries
// a ship card, so the un-cached shape started one git process per such row per
// serve — measured 40 git processes and 3.4 s per GET /v1/runs on a 107-row
// board. The cache moves no answer: a new release commit moves the ref state,
// the next read refreshes, and that ticket reads Shipped within one board poll.
func (c *Chief) masterCommitForTicket(ticket string) bool {
	if !ticketIDRE.MatchString(ticket) {
		return false
	}
	root, err := c.mroot()
	if err != nil {
		return false
	}
	state, hasState := masterRefStateOf(root)
	if !hasState {
		// No ref state to key on (no repository, no ref, an unreadable ref
		// directory): the reading takes the uncached path, so it stays exactly
		// the shipped fail-closed read — one read, and a refusal is no commit.
		return subjectsNameTicket(c.readMasterLog(root), ticket)
	}
	// The lock is held across the refresh, so concurrent board reads start one
	// git process for a ref change, never one each.
	//
	// The ref state is read before the log, so a ref that moves between the two
	// leaves the cache one poll behind — the same window the un-cached reading
	// had, and it closes on the next read, which sees the moved state.
	c.masterMu.Lock()
	defer c.masterMu.Unlock()
	cache := c.masterLog
	if cache == nil || cache.root != root || cache.state != state {
		cache = &masterLogCache{
			root:     root,
			state:    state,
			subjects: c.readMasterLog(root),
			verdicts: map[string]bool{},
		}
		c.masterLog = cache
	}
	if verdict, seen := cache.verdicts[ticket]; seen {
		return verdict
	}
	verdict := subjectsNameTicket(cache.subjects, ticket)
	cache.verdicts[ticket] = verdict
	return verdict
}

// masterRefState is the master ref's on-disk state: the one cheap signal that
// the ref moved. No git process reads it (SPEC-044 ### CDT-822 AC2).
type masterRefState struct {
	mtime time.Time
	size  int64
}

// masterLogCache is the cached master log: the record root and the ref state it
// was read under, the parsed subjects, and the per-ticket verdicts resolved
// against them. Guarded by Chief.masterMu.
type masterLogCache struct {
	root     string
	state    masterRefState
	subjects []string
	verdicts map[string]bool
}

// masterRefStateOf reads the master ref's state: the loose ref file's mtime and
// size, falling back to packed-refs — the file the ref's state lives in when git
// keeps the ref packed. A loose ref that appears after a packed read moves the
// key, so the cache refreshes. false is "no state to key on" and the caller
// takes the uncached path; the reading never caches under a state it cannot
// re-read, so a failed refresh keeps the reading fail-closed.
func masterRefStateOf(root string) (masterRefState, bool) {
	refPath, packedPath, ok := masterRefPaths(root)
	if !ok {
		return masterRefState{}, false
	}
	for _, path := range []string{refPath, packedPath} {
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			return masterRefState{mtime: info.ModTime(), size: info.Size()}, true
		}
	}
	return masterRefState{}, false
}

// masterRefPaths resolves the master ref file and the packed-refs file of a
// record root. A linked worktree keeps .git as a file naming its real git dir,
// so the file is read; content that is not a gitdir line resolves to no paths.
func masterRefPaths(root string) (refPath, packedPath string, ok bool) {
	gitDir := filepath.Join(root, ".git")
	if raw, err := os.ReadFile(gitDir); err == nil {
		rest, found := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
		dir := strings.TrimSpace(rest)
		if !found || dir == "" {
			return "", "", false
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		gitDir = dir
	}
	return filepath.Join(gitDir, "refs", "heads", masterBranch),
		filepath.Join(gitDir, "packed-refs"), true
}

// readMasterLog takes the master log and answers its subjects. Every failure is
// the empty list — no repository, no master, an empty master, a git refusal, a
// timeout — which is the shipped answer of no commit (SPEC-044 CDT-812 AC1b).
func (c *Chief) readMasterLog(root string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), masterCommitTimeout)
	defer cancel()
	out, err := c.gitRun(ctx, root, "log", "--format=%H%x09%s", "-n",
		strconv.Itoa(masterLogDepth), masterBranch)
	if err != nil {
		return nil
	}
	return parseMasterLog(out)
}

// parseMasterLog keeps the subject of every "<sha>\t<subject>" line; a line with
// no tab carries no subject and is dropped, exactly as the un-cached reading
// dropped it.
func parseMasterLog(out string) []string {
	var subjects []string
	for _, line := range strings.Split(out, "\n") {
		_, subject, ok := strings.Cut(line, "\t")
		if ok {
			subjects = append(subjects, subject)
		}
	}
	return subjects
}

// subjectsNameTicket reports whether any master subject names the ticket on a
// word boundary. The id is untrusted text, so QuoteMeta keeps it a literal.
func subjectsNameTicket(subjects []string, ticket string) bool {
	named := regexp.MustCompile(`\b` + regexp.QuoteMeta(ticket) + `\b`)
	for _, subject := range subjects {
		if named.MatchString(subject) {
			return true
		}
	}
	return false
}

// gitOutput runs one git command over a record root and answers stdout. It is
// the default behind Chief.gitRun.
func gitOutput(ctx context.Context, root string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git",
		append([]string{"-C", root}, args...)...).Output()
	return string(out), err
}
