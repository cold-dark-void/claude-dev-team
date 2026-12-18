// Package testutil carries the fixtures shared by the control-plane test
// packages. Nothing here is production code.
package testutil

import (
	"encoding/json"
)

// Card is one autopilot decision card of the frozen SPEC-033 M13 key order —
// the shape skills/autopilot/append-card.sh writes. json.Marshal emits struct
// fields in declaration order, so a marshalled card carries that order.
type Card struct {
	SchemaVersion int             `json:"schema_version"`
	Type          string          `json:"type"`
	TS            string          `json:"ts"`
	RunID         string          `json:"run_id"`
	Workflow      string          `json:"workflow"`
	TicketID      string          `json:"ticket_id"`
	Gate          string          `json:"gate"`
	Decision      string          `json:"decision"`
	DecidedBy     string          `json:"decided_by"`
	Bump          json.RawMessage `json:"bump"`
	Confidence    int             `json:"confidence"`
	// BlockingCondition is the card's own spelling: a number, null, or a string.
	BlockingCondition json.RawMessage `json:"blocking_condition"`
	CouncilTier       json.RawMessage `json:"council_tier"`
	GradingReason     json.RawMessage `json:"grading_reason"`
	MaxLOC            json.RawMessage `json:"max_loc"`
	Rationale         string          `json:"rationale"`
	Budget            Budget          `json:"budget"`
	Actor             string          `json:"actor"`
	Advisor           json.RawMessage `json:"advisor"`
	// CorrectionSeq is the SPEC-044 ### CDT-854 AC1 link: the journal seq of
	// the `agent.steer` intent row an operator ruling stands on. nil marshals
	// null — the stamp every non-operator card carries.
	CorrectionSeq json.RawMessage `json:"correction_seq"`
}

// Budget is the card's nested budget block, the 8 keys the writer emits. The
// readers never take these keys, so they carry their card spellings.
type Budget struct {
	Iteration     json.RawMessage `json:"iteration"`
	IterationCap  json.RawMessage `json:"iteration_cap"`
	WallClockS    json.RawMessage `json:"wall_clock_s"`
	WallClockCapS json.RawMessage `json:"wall_clock_cap_s"`
	Tier          json.RawMessage `json:"tier"`
	Source        json.RawMessage `json:"source"`
	Signals       json.RawMessage `json:"signals"`
	WaitedS       json.RawMessage `json:"waited_s"`
}

// CardLine is one card line as the ledger carries it, newline-terminated.
// Zero SchemaVersion, Type, and Workflow take the writer's defaults. A nil
// RawMessage field marshals as null, so an unset key keeps its card spelling.
func CardLine(card Card) string {
	if card.SchemaVersion == 0 {
		card.SchemaVersion = 1
	}
	if card.Type == "" {
		card.Type = "autopilot_decision"
	}
	if card.Workflow == "" {
		card.Workflow = "orchestrate"
	}
	raw, err := json.Marshal(card)
	if err != nil {
		panic("testutil.CardLine: " + err.Error())
	}
	return string(raw) + "\n"
}
