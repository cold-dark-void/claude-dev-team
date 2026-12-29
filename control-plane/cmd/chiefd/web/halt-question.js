// halt-question.js — the page's one reader of the halt card's question sentence
// (SPEC-044 CDT-731 AC4, SPEC-056 ### CDT-871 AC2). The terminal autopilot card
// writes one sentence into a workflow halt's detail — its BC, its gate, and its
// bounded rationale — and this file owns the JavaScript reading of it. The page
// loads it before app.js, and the conformance harness loads it before
// conformance/fixture-view.js, so the board and the staged fold read the
// sentence through this one literal: the shipped page and the staged page carry
// no second copy.
//
// COPY-ACCEPTED: divergence-expected — one pair, across runtimes: this literal
// and chief's RE2 (chief/chief.go workflowHaltQuestionRE), which parses the same
// sentence to serve halt.gate, halt.rationale, and halt.blocking_condition. Two
// runtimes share no regex literal, so the pair is pinned byte for byte by
// TestTheCardQuestionSentenceHasOneFormatReadByTwoRuntimes: a format change in
// the writer fails the build before the page reads a stale sentence.
const HALT_QUESTION_RE =
  /^the last autopilot card of ticket \S+ is a halt: bc=(\S+) \(terminal autopilot card\) gate=(.*) rationale=(.*)$/;

// readHaltQuestion(detail) is the sentence's reading — the card's BC, its gate,
// and its rationale — and null for a detail that is not that sentence, which is
// the explicit absence reading the card prints. The greedy gate group meets the
// last ` rationale=` in the sentence, so a rationale that repeats the key stays
// whole: the same law chief's reader applies.
function readHaltQuestion(detail) {
  const m = HALT_QUESTION_RE.exec(detail || "");
  if (!m) return null;
  return { bc: m[1], gate: m[2], rationale: m[3] };
}

// isLiveRow is CDT-956 AC2's shared page predicate, loaded before app.js and
// the staged fixture-view.js. Served rows use r.archived; the staged fold passes
// archivedRow(d) before it writes d.archived. A halted row needs a halt report,
// matching chief's fold and carrierRow's missing-halt behavior.
function isLiveRow(r, archived) {
  if (!r || r.archived || archived) return false;
  const state = String(r.state || "");
  const key = state === "halted" || state.startsWith("halted:") ? "halted" : state;
  if (key === "running" || key === "claimed" || key === "suspended") return true;
  return key === "halted" && !!r.halt && r.halt.reason !== "operator_halt";
}
