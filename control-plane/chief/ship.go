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
const (
	cardGateShipChoice  = "ship-choice"
	cardDecisionProceed = "proceed"
	cardDecisionMerge   = "merge"
)

// decisionCard is the part of one ledger line this reading takes: the gate the
// card asked at and the verdict it carries. SPEC-033 M13's frozen key order
// carries both; every other key is data this package never reads.
type decisionCard struct {
	Decision string `json:"decision"`
	Gate     string `json:"gate"`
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

// shipCardForTicket reports whether the ticket's ledger set carries a
// ship-choice card with a ship verdict — the card the operator's ship ruling
// wrote (SPEC-044 CDT-812 AC1a, AC3). Any card of the set counts: the reading
// is ticket-scoped history, so a ship card an earlier attempt wrote stands, and
// a later halt card does not undo the release that landed. No ledger, an
// unreadable ledger, and a ticket outside the safe shape all answer no card —
// the reading fails closed and the halt keeps the reading the journal gives it.
// A corrupt line is skipped, never fatal (chief/halts.go's torn-last-line rule).
func (c *Chief) shipCardForTicket(ticket string) bool {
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
			if card.Gate != cardGateShipChoice {
				continue
			}
			if card.Decision == cardDecisionProceed || card.Decision == cardDecisionMerge {
				return true
			}
		}
	}
	return false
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
func (c *Chief) masterCommitForTicket(ticket string) bool {
	if !ticketIDRE.MatchString(ticket) {
		return false
	}
	root, err := c.mroot()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), masterCommitTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", root, "log",
		"--format=%H%x09%s", "-n", strconv.Itoa(masterLogDepth), masterBranch).Output()
	if err != nil {
		return false
	}
	named := regexp.MustCompile(`\b` + regexp.QuoteMeta(ticket) + `\b`)
	for _, line := range strings.Split(string(out), "\n") {
		_, subject, ok := strings.Cut(line, "\t")
		if ok && named.MatchString(subject) {
			return true
		}
	}
	return false
}
