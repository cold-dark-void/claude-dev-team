package chief

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cold-dark-void/claude-dev-team/control-plane/agent"
	"github.com/cold-dark-void/claude-dev-team/control-plane/hostadapter"
	"github.com/cold-dark-void/claude-dev-team/control-plane/journal"
)

// The finished-workflow check (SPEC-044 ### CDT-859 AC3): an idle turn on a run
// whose workflow is over is a run the journal forgot to close — the session
// printed its banner, or the ticket shipped and the session stopped working —
// and the ACP host never exits, so the supervision loop's exit path never fires.
// The idle-turn scan asks the two questions the CDT-812 close leg asks, and when
// one stands the run closes through the node agent's own close order.
//
// A read that fails completes nothing: it is the finding alone. Every guard the
// AC names is a no-close answer — a ledger ending in another verdict, a merge
// card with no release tag on origin, a tag for a ticket the origin/master commit
// does not name, a banner for another ticket, and every absent or unreadable
// read.

// originMasterRefPath is the ref the finished close reads: the remote-tracking
// ref the release push moves, never the local branch — the plugin's fold lands on
// local master first, so the local ref closes a run mid-release (the CDT-816
// lesson, the CDT-826 rule the supervision leg already follows).
const originMasterRefPath = "refs/remotes/origin/master"

// originTagRefPrefix is the SPEC-010 D4(a) remote-tracking tag namespace: the
// tags of origin that a fetch recorded on this node. A release tag is read here,
// offline — never a network `ls-remote` on the watch cadence (the plan's scope
// answer 2).
const originTagRefPrefix = "refs/remotes/origin/tags/"

// The banner grammar AC3(b) matches is the plane's one copy,
// agent.CompletionBanner (the CDT-805 rule): the fixed words, one space, the
// issue id, nothing else on the line, and the id compared with the run's ticket —
// so a banner quoted, echoed, or summarised for another ticket completes nothing.

// finishedShipped is the shipped reading of one ticket: the terminal ship card
// that stands, and the release that carries it — the version token the
// origin/master commit naming the ticket carries, and the remote-tracking tag
// that proves the release stands on origin.
type finishedShipped struct {
	CardTS  string
	Version string
	SHA     string
	TagRef  string
}

// evidence is the run_completed result.matched text of the shipped close, the
// CDT-812 evidence row's shape: the card it matched and the release it matched,
// named by their own stamps so the board reads the signal, the card, and the
// commit off one field.
func (f finishedShipped) evidence(ticket string) string {
	return fmt.Sprintf("ticket %s shipped: ship-choice decision=merge ts=%s; "+
		"origin/master commit %s names the release %s and the tag %s stands",
		ticket, f.CardTS, shortSHA(f.SHA), f.Version, f.TagRef)
}

// shortSHA is the seven-field spelling of a commit sha the record prints; an
// empty sha answers the empty string, never a partial field.
func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) <= 7 {
		return sha
	}
	return sha[:7]
}

// finishIdleRun is the AC3 leg of the idle-turn scan: ask whether the run's
// workflow is finished, and when one stands, close the run through the node
// agent's close order. The three answers name what happened for the scan's
// report and the operator's log: the signal the terminal row carried, the
// evidence it matched, and the refusal that kept the run running.
//
// Nothing here nudges, retries, or asks (CDT-860), and nothing here halts: a run
// that finished is completed, never halted (AC3's "no halt row lands").
func (c *Chief) finishIdleRun(ctx context.Context, st *journal.State,
	live Liveness) (signal, evidence, failure string) {
	res, ok := c.finishedWorkflow(ctx, st, live)
	if !ok {
		return "", "", ""
	}
	if c.FinishRun == nil {
		return "", res.Matched, "the chief carries no node agent close"
	}
	if err := c.FinishRun(ctx, st.RunID, res); err != nil {
		return "", res.Matched, err.Error()
	}
	return res.Signal, res.Matched, ""
}

// finishedWorkflow reads AC3's two finish signals for one idle run, the shipped
// release first: a session that shipped has usually printed its banner as well,
// and the shipped signal names the release the run's record should carry (the
// supervision loop reads the banner leg first because it has the release's own
// turn stamp in hand; this reading has only the session tree, so it names the
// stronger proof).
func (c *Chief) finishedWorkflow(ctx context.Context, st *journal.State,
	live Liveness) (agent.FinishedSignal, bool) {
	if st.Ticket == "" || !ticketIDRE.MatchString(st.Ticket) {
		return agent.FinishedSignal{}, false
	}
	if card, ok := c.shipChoiceMergeCard(ctx, st); ok {
		if rel, ok := c.originReleaseForTicket(st.Ticket, card); ok {
			return agent.FinishedSignal{
				Signal:  agent.SignalShipped,
				Matched: rel.evidence(st.Ticket),
				Commit:  rel.SHA,
			}, true
		}
	}
	return c.bannerFinish(st, live)
}

// shipChoiceMergeCard is the ship card AC3(a) names: the terminal ship verdict of
// the ticket's ledger set — its own ledger plus every nested child ledger, the
// CDT-812 AC3 read — and that verdict is merge. The terminal card is the newest
// ship-choice card of the set by its own stamp, so a ledger that ends in another
// verdict (the rework and pr answers the gate also takes) closes nothing: the
// gate's last word is the ruling, which is the rule the node agent's shipped leg
// reads on its own attempt (agent.terminalShipCard).
//
// The walk is foldLedgerCards', so the CDT-854 provenance law is on: an operator
// card the journal cannot link is no ship. A corrupt line, an unreadable ledger,
// and no ledger are all no card.
func (c *Chief) shipChoiceMergeCard(ctx context.Context, st *journal.State) (string, bool) {
	latest, decision := "", ""
	c.foldLedgerCards(ctx, st.Ticket, c.seedCardLinks(ctx, st),
		func(card decisionCard) bool {
			if card.Gate != cardGateShipChoice {
				return false
			}
			// The set is walked children-then-own, so a tie in the stamp keeps
			// the card the walk reached last.
			if card.TS >= latest {
				latest, decision = card.TS, card.Decision
			}
			return false
		})
	return latest, decision == cardDecisionMerge
}

// originReleaseForTicket is AC3(a)'s release: the newest commit on origin/master
// whose subject names the ticket, the version token that subject carries (the
// CDT-812/CDT-826 read, the same semver grammar the board's ship row reads), and
// the remote-tracking tag of that version standing on this node.
//
// Every read is offline: `git log` over the remote-tracking ref and
// `git show-ref --verify` read this node's object database and ref files, never
// the network. Every failure is no release — no repository, no origin/master, a
// commit that names no version, a tag that does not stand, a git refusal, a
// timeout — and the caller completes nothing.
//
// The log is read per finding: the check runs on an idle turn, and a close the
// run's own record refuses is asked again on the next tick, so the read is per
// attempt, never a cached answer, and it stays off the board's per-row cost law
// (SPEC-044 ### CDT-822 AC2).
func (c *Chief) originReleaseForTicket(ticket string, cardTS string) (finishedShipped, bool) {
	root, err := c.mroot()
	if err != nil {
		return finishedShipped{}, false
	}
	rel := releaseNamedIn(c.readMasterLog(root, originMasterRefPath), ticket)
	if !rel.Named || rel.SHA == "" || rel.Version == "" {
		return finishedShipped{}, false
	}
	tag := originTagRefPrefix + tagVersion(rel.Version)
	ctx, cancel := context.WithTimeout(context.Background(), masterCommitTimeout)
	defer cancel()
	if _, err := c.gitRun(ctx, root, "show-ref", "--verify", "--quiet", tag); err != nil {
		return finishedShipped{}, false
	}
	return finishedShipped{
		CardTS: cardTS, Version: rel.Version, SHA: rel.SHA, TagRef: tag,
	}, true
}

// tagVersion is the tag spelling of one version token: the semver with the bare
// `v` normalised to the release tag's `v` prefix (the release skill tags `vX.Y.Z`,
// the release-fold subject carries the same token with or without the v).
func tagVersion(version string) string {
	return "v" + strings.TrimPrefix(strings.TrimSpace(version), "v")
}

// sessionRecordAssistant is the Grok transcript record of the session's own
// output; the host writes every record as JSON, so the visible text of a turn
// lives inside the record's content, not on the file's lines.
const sessionRecordAssistant = "assistant"

// sessionOutputRecord is one transcript record: its type and its content, which
// the host writes as a plain string for an assistant turn and as a list of typed
// blocks for the records that carry them.
type sessionOutputRecord struct {
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
}

// sessionOutputLines answers the visible output lines of the assistant records in
// a transcript tail. The host escapes the session's own newlines inside the
// content string, so the raw file carries no banner line and the record has to be
// decoded before the banner grammar reads it (the real Grok transcript shape, the
// CDT-859 review). The content shapes are the capture's decoder
// (hostadapter.ContentTextBlocks), so a content value is decoded once in the
// plane; only a record of the session's own type is output, and a line that is no
// JSON record is no session output.
func sessionOutputLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, raw := range lines {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var rec sessionOutputRecord
		if jsonUnmarshal([]byte(raw), &rec) != nil || rec.Type != sessionRecordAssistant {
			continue
		}
		out = append(out, recordContentLines(rec.Content)...)
	}
	return out
}

// recordContentLines decodes one record's content through the plane's one content
// decoder and answers its lines: every text block the content carries is split on
// the newlines the record escaped.
func recordContentLines(raw json.RawMessage) []string {
	var out []string
	for _, text := range hostadapter.ContentTextBlocks(raw) {
		out = append(out, strings.Split(text, "\n")...)
	}
	return out
}

// bannerFinish is AC3(b): the run's own final output carries the plugin's
// completion banner for the run's own ticket. The output read is the session's
// transcript — the bounded tail the output pane takes, decoded into the session's
// visible lines — and the grammar is CDT-805's, the plane's one matcher
// (agent.CompletionBanner): the line whole, with the id compared. A run with no
// ticket, a session with no transcript, an unreadable tail, and a banner that
// names another ticket all finish nothing.
func (c *Chief) bannerFinish(st *journal.State, live Liveness) (agent.FinishedSignal, bool) {
	if st.Ticket == "" || live.SessionID == "" {
		return agent.FinishedSignal{}, false
	}
	path, _ := transcriptLocate(hostadapter.Host(live.Host), live.SessionID)
	if path == "" {
		return agent.FinishedSignal{}, false
	}
	lines, _, err := tailFile(path, MaxOutputLines)
	if err != nil {
		return agent.FinishedSignal{}, false
	}
	line, ok := agent.CompletionBanner(sessionOutputLines(lines), st.Ticket)
	if !ok {
		return agent.FinishedSignal{}, false
	}
	return agent.FinishedSignal{
		Signal: agent.SignalBanner,
		Matched: fmt.Sprintf("the session's final output carries the completion "+
			"banner of ticket %s: %s", st.Ticket, line),
	}, true
}
