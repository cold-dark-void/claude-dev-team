package chief

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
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
//
// The provenance reading (SPEC-044 ### CDT-854 AC1) takes four of these keys:
// the two stamps that make a card an operator ruling (`decided_by`, `actor`),
// the link it must name (`correction_seq`), and the run whose journal carries
// that link (`run_id`). A card that carries neither stamp needs nothing from
// the journal and reads exactly as it always did.
type decisionCard struct {
	TS                string `json:"ts"`
	Decision          string `json:"decision"`
	Gate              string `json:"gate"`
	RunID             string `json:"run_id"`
	DecidedBy         string `json:"decided_by"`
	BlockingCondition any    `json:"blocking_condition"`
	Rationale         string `json:"rationale"`
	Actor             string `json:"actor"`
	CorrectionSeq     int64  `json:"correction_seq"`
}

// cardLedgerSet is the ticket's ledger set with each file's on-disk state — the
// set and order cardLedgerPaths answers, through one directory scan. The walk and
// the state signal are the shared ones (agent.LedgerSetIn): the supervision loop
// reads the same ledgers on every poll tick, so both readers key their memo on one
// shape (SPEC-062 AC4, SPEC-003's extraction).
func (c *Chief) cardLedgerSet(ticket string) ([]agent.LedgerFile, error) {
	if !ticketIDRE.MatchString(ticket) {
		return nil, fmt.Errorf("%w: %q is not a ticket id", ErrInvalid, ticket)
	}
	root, err := c.mroot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, shipCardRelPath)
	return agent.LedgerSetIn(dir, ticket, filepath.Join(dir, ticket+".jsonl")), nil
}

// cardLedgerPaths is the ticket's ledger set: its own ledger plus every nested
// child ledger the epic walker writes beside it — the <ticket>-*.jsonl prefix
// shape (SPEC-044 CDT-731 AC1). The set never widens past the prefix, so a
// neighbouring ticket's ledger (CDT-8155 beside CDT-815) is never in it. An
// unsafe ticket id is a refusal, never a path.
//
// The set and its order are cardLedgerSet's, which also carries each file's
// on-disk state so the readings that walk the set read through the read model's
// ledger memo (SPEC-062 AC4) instead of parsing every ledger per row per serve.
func (c *Chief) cardLedgerPaths(ticket string) ([]string, error) {
	set, err := c.cardLedgerSet(ticket)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(set))
	for _, f := range set {
		paths = append(paths, f.Path)
	}
	return paths, nil
}

// cardLinks is the provenance cache one ledger walk reads through
// (SPEC-044 ### CDT-854 AC1): the operator card's link lives in the journal of
// the run that wrote it, so the walk resolves that run's replay once and reuses
// the reading for every card of the same ledger. A nil *cardLinks reads no
// journal at all, which fails every operator card closed — the shape a walk
// with no engine takes.
//
// The cache is keyed by the ledger and the card's `run_id` together
// (SPEC-044 ### CDT-854 AC1, review 6): the card's `run_id` is the run's own
// text, so a card in ticket T's ledger that names a run of another ticket has
// no link here — the walk reads links only through resolveCardRun, the
// ticket-bound resolver the provenance pass shares, mirroring the agent-side
// legs, which read the link of the run that wrote the card.
type cardLinks struct {
	c     *Chief
	ctx   context.Context
	byRun map[string]agent.CardLink
	pass  *provPass
	// verbatim turns the link law off for one walk. It belongs to the run
	// detail's decisions tab alone (SPEC-056 ### CDT-870 AC6): that reading
	// serves the run's own ledger lines to the operator, quarantined ones
	// included. The law governs the readings that grant a state — ship, phase,
	// halt — never a read-only display of the ticket's history.
	verbatim bool
}

// serveVerbatim reports whether one walk serves the ledger unfiltered. A nil
// cache keeps the law on, the fail-closed shape foldLedgerCards documents.
func (cl *cardLinks) serveVerbatim() bool { return cl != nil && cl.verbatim }

// verbatimCardLinks is the decisions tab's walk cache: no journal is read, and
// no card is skipped (SPEC-056 ### CDT-870 AC6).
func verbatimCardLinks() *cardLinks { return &cardLinks{verbatim: true} }

// linkForLedger is the link reading of one card, bound to the ledger that
// carries it: the card's `run_id` resolves to a link source only when the
// journal carries that run AND the run belongs to the ledger's ticket. An empty
// id, an id outside the safe shape, a run with no rows, a replay failure, and a
// run of another ticket all answer the empty link — the fail-closed arm: a link
// the journal cannot prove is no link.
func (cl *cardLinks) linkForLedger(ledgerTicket, cardRunID string) agent.CardLink {
	if cl == nil {
		return agent.CardLink{}
	}
	if cl.pass == nil {
		cl.pass = newProvPass()
	}
	key := ledgerTicket + "\x00" + strings.TrimSpace(cardRunID)
	if l, ok := cl.byRun[key]; ok {
		return l
	}
	link := agent.CardLink{}
	if cl.c != nil && cl.ctx != nil {
		runID := cl.c.resolveCardRun(cl.ctx, ledgerTicket, cardRunID, cl.pass)
		link = agent.NewCardLink(cl.pass.states[runID])
	}
	if cl.byRun == nil {
		cl.byRun = map[string]agent.CardLink{}
	}
	cl.byRun[key] = link
	return link
}

// seedCardLinks is a walk's link cache seeded with one replayed state
// (SPEC-044 ### CDT-854 AC1): a reading that already has the run's replay in
// hand passes it in, so that run's cards cost no extra decode — the ### CDT-822
// AC2 cost law, applied to the provenance pass.
func (c *Chief) seedCardLinks(ctx context.Context, st *journal.State) *cardLinks {
	cl := &cardLinks{c: c, ctx: ctx, byRun: map[string]agent.CardLink{}, pass: newProvPass()}
	if st != nil {
		cl.pass.states[st.RunID] = st
	}
	return cl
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
//
// The provenance pass is the CDT-854 arm: an operator/actor card the journal
// cannot link is skipped here, so every reading built on this walk ignores it
// (SPEC-044 ### CDT-854 AC3 — halt leg, ship leg, ledger phase, ship reading).
// links is the walk's cache of link readings; nil fails every operator card
// closed. Each card's link is read against the ledger that carries it
// (review 6): a card in ticket T's ledger naming a run of another ticket has no
// link, so it never stands. A cache built by verbatimCardLinks serves the ledger
// unfiltered — the decisions tab's reading, which grants no state.
func (c *Chief) foldLedgerCards(ctx context.Context, ticket string,
	links *cardLinks, each func(decisionCard) bool) bool {
	files, err := c.cardLedgerSet(ticket)
	if err != nil {
		return false
	}
	for _, f := range files {
		ledgerTicket := strings.TrimSuffix(filepath.Base(f.Path), ".jsonl")
		if !ticketIDRE.MatchString(ledgerTicket) {
			continue
		}
		// The cards and their provenance verdicts come through the read model
		// (SPEC-062 AC4): a ledger the plugin has not appended to since the last
		// serve, under a journal that has not moved, carries the same cards and
		// the same verdicts, so a board row costs it no read, no parse, and no
		// replay of a linked run.
		//
		// The decisions tab's verbatim walk reads the file directly: its answer
		// is the ledger unfiltered, an answer the memo (which keys on the
		// filtered one) must never serve to a reading that grants a state.
		var entries []ledgerCardEntry
		if links.serveVerbatim() {
			entries = c.proveLedger(ctx, f.Path, ledgerTicket, links)
		} else {
			entries = c.ledgerCards(ctx, f.Path, ledgerTicket, links)
		}
		for _, entry := range entries {
			if !links.serveVerbatim() && !entry.stand {
				continue
			}
			if each(entry.card) {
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
// The walk runs through verbatimCardLinks: a card the CDT-854 link law
// quarantines is still listed, because this tab shows the operator what the
// ledger carries and grants no state — the law applies to the ship, phase, and
// halt readings.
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
	c.foldLedgerCards(ctx, rs.Ticket, verbatimCardLinks(), func(card decisionCard) bool {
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
// The walk, the skip rules, and the cost law are foldLedgerCards', provenance
// included: an unlinked operator ship card is no ship (SPEC-044 ### CDT-854
// AC3 — the CDT-850 run's post-halt `decided_by: operator` merge card).
func (c *Chief) shipCardForTicket(ctx context.Context, ticket string, links *cardLinks) bool {
	return c.foldLedgerCards(ctx, ticket, links,
		func(card decisionCard) bool {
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

// masterRelease is one ticket's release on master: the commit exists (Named),
// the version token its subject names (Version, empty when the subject carries
// none — the honest absence SPEC-056 ### CDT-872 AC2 names), the commit's own
// stamp in the record's UTC form (TS, empty when the log carries no readable
// date), and the commit (SHA, the row the finished close names as the release it
// matched). The stamp is the day the ship landed — the day Today's ship row counts.
type masterRelease struct {
	Version string
	TS      string
	SHA     string
	Named   bool
}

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
	return c.masterReleaseForTicket(ticket).Named
}

// masterReleaseForTicket is the same fold beside the version token
// (SPEC-056 ### CDT-872 AC2): Today's ship row names the version the release
// commit subject carries, and a master that names no commit for the ticket
// names no version. The guard, the cache, and every fail-closed arm are
// masterCommitForTicket's — one log read per change of the ref state, the
// per-ticket answer memoized, and no subprocess per row.
func (c *Chief) masterReleaseForTicket(ticket string) masterRelease {
	if !ticketIDRE.MatchString(ticket) {
		return masterRelease{}
	}
	root, err := c.mroot()
	if err != nil {
		return masterRelease{}
	}
	state, hasState := masterRefStateOf(root)
	if !hasState {
		// No ref state to key on (no repository, no ref, an unreadable ref
		// directory): the reading takes the uncached path, so it stays exactly
		// the shipped fail-closed read — one read, and a refusal is no commit.
		return releaseNamedIn(c.readMasterLog(root, masterBranch), ticket)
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
			subjects: c.readMasterLog(root, masterBranch),
			releases: map[string]masterRelease{},
		}
		c.masterLog = cache
	}
	if rel, seen := cache.releases[ticket]; seen {
		return rel
	}
	rel := releaseNamedIn(cache.subjects, ticket)
	cache.releases[ticket] = rel
	return rel
}

// masterRefState is the master ref's on-disk state: the one cheap signal that
// the ref moved. No git process reads it (SPEC-044 ### CDT-822 AC2).
type masterRefState struct {
	mtime time.Time
	size  int64
}

// masterLogCache is the cached master log: the record root and the ref state it
// was read under, the parsed log rows, and the per-ticket releases (the version
// token and the commit's stamp, SPEC-056 ### CDT-872 AC2) resolved against them.
// One answer per ticket: masterCommitForTicket reads the naming flag through the
// same entry. Guarded by Chief.masterMu.
type masterLogCache struct {
	root     string
	state    masterRefState
	subjects []masterCommit
	releases map[string]masterRelease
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

// readMasterLog takes the log of one named master ref — the local branch the
// board's ship fold reads, or the remote-tracking ref the finished close reads —
// and answers its rows: every commit's SHA, its committer stamp (git's strict ISO
// form, %cI) beside its subject. Every failure is the empty list — no repository,
// no master, an empty master, a git refusal, a timeout — which is the shipped
// answer of no commit (SPEC-044 CDT-812 AC1b). The stamp rides the same one git
// process the subject does, so the ship's day costs no second read
// (SPEC-044 ### CDT-822 AC2). The finished close reads the remote-tracking ref,
// never the local branch: the plugin's fold lands on local master first, so a
// local read closes a run mid-release (CDT-816, CDT-826) — which is why the ref
// is the argument (SPEC-044 ### CDT-859 AC3a).
func (c *Chief) readMasterLog(root, ref string) []masterCommit {
	ctx, cancel := context.WithTimeout(context.Background(), masterCommitTimeout)
	defer cancel()
	commits, _ := c.masterLogOf(ctx, root, ref)
	return commits
}

// masterLogOf is readMasterLog's read with the git refusal kept: the post-release
// watch report names an unreadable read (SPEC-063 ### CDT-906 AC2) where the
// shipped reading's empty list is its honest no-commit answer. The caller's
// context bounds the git call.
func (c *Chief) masterLogOf(ctx context.Context, root, ref string) ([]masterCommit, error) {
	callCtx, cancel := context.WithTimeout(ctx, masterCommitTimeout)
	defer cancel()
	out, err := c.gitRun(callCtx, root, "log", "--format=%H%x09%cI%x09%s", "-n",
		strconv.Itoa(masterLogDepth), ref)
	if err != nil {
		return nil, fmt.Errorf("chief: git log %s: %w", ref, err)
	}
	return parseMasterLog(out), nil
}

// masterCommit is one master log row: the commit, its committer stamp as git
// printed it, and the subject.
type masterCommit struct {
	SHA     string
	TS      string
	Subject string
}

// parseMasterLog keeps the commit, the stamp and the subject of every
// "<sha>\t<date>\t<subject>" line; a line that carries fewer fields carries no
// subject and is dropped, exactly as the un-cached reading dropped it. The
// subject keeps every tab it carries: the split runs on the two leading fields
// only.
func parseMasterLog(out string) []masterCommit {
	var commits []masterCommit
	for _, line := range strings.Split(out, "\n") {
		sha, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		ts, subject, ok := strings.Cut(rest, "\t")
		if !ok {
			continue
		}
		commits = append(commits, masterCommit{
			SHA: strings.TrimSpace(sha), TS: ts, Subject: subject})
	}
	return commits
}

// masterVersionRE is the version token a release-fold subject carries: the
// semver the release cut stamps into the subject ("feat: v2.10.9 — …"), the
// bare form beside it, and the arc's pre-release suffix (SPEC-010).
var masterVersionRE = regexp.MustCompile(`\bv?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?`)

// releaseNamedIn is the log's answer for one ticket: the newest row that names
// it on a word boundary, the version token its subject names — empty when the
// subject names none, the honest absence SPEC-056 ### CDT-872 AC2 names — the
// commit's stamp in the record's UTC form (releaseStamp), and the commit itself
// (the finished close names it as the release it matched, SPEC-044 ### CDT-859
// AC3a). The log is newest-first (git log's own order), so the first subject that
// names the ticket is the newest release. The id is untrusted text, so QuoteMeta
// keeps it a literal.
func releaseNamedIn(commits []masterCommit, ticket string) masterRelease {
	named := regexp.MustCompile(`\b` + regexp.QuoteMeta(ticket) + `\b`)
	for _, cm := range commits {
		if named.MatchString(cm.Subject) {
			return masterRelease{
				Version: masterVersionRE.FindString(cm.Subject),
				TS:      releaseStamp(cm.TS),
				SHA:     cm.SHA,
				Named:   true,
			}
		}
	}
	return masterRelease{}
}

// releaseStamp is the record's reading of one git committer stamp: git's strict
// ISO form (%cI) carries the committer's own offset, so the stamp is parsed and
// rewritten in UTC — the one zone the record and the digest count (a +05:30
// commit at 02:00 local landed the previous UTC day, and the digest counts UTC
// days). A stamp git printed in a form the record cannot parse names no day; the
// version stands on its own.
func releaseStamp(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ""
	}
	return journal.FormatTS(t)
}

// gitOutput runs one git command over a record root and answers stdout. It is
// the default behind Chief.gitRun.
func gitOutput(ctx context.Context, root string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git",
		append([]string{"-C", root}, args...)...).Output()
	return string(out), err
}
