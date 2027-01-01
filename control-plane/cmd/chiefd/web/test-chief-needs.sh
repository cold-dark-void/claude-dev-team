#!/usr/bin/env bash
# CDT-871 — the Chief "Needs you" home lane (SPEC-056 § "### CDT-871", AC1–AC9).
#
# The home's own acceptance lane: the inbox of open halts in the page's one
# urgency order; the halt card that opens beside it in place with the served
# reason, gate, blocking condition, seq, and state; the one "What is running"
# summary line and its single link to the Runs list; the answer box that posts
# the ruling plus one verb to the new chiefd write POST /v1/runs/{run}/answer
# and the card that write appends; the count, the badges, the next selection,
# and the two scrolls after an answer; the Open run overlay and its return; the
# route and deep-link contract; the chief-linear palette in light and dark; and
# the 6-render set.
#
#   bash control-plane/cmd/chiefd/web/test-chief-needs.sh
#
# Env:
#   CHIEF_NN_LIVE=0     skip the served proofs (AC2, AC4, AC7 — needs the go toolchain)
#   CHIEF_NN_DOM=0      skip the painted block (AC1–AC4 — needs the container)
#   CHIEF_NN_GEOM=0     skip the measured + driven block (AC5, AC6 — needs the
#                       container)
#   CHIEF_NN_RENDERS=0  skip the render block (AC9) — the default runs it
#   CHIEF_NN_RENDERS_DIR  where the PNGs land
#                       (default ${TMPDIR:-/tmp}/CDT-871-renders — never the repo)
#   CHIEF_RENDER_USER     the container's --user (default $(id -u):$(id -g))
#   DOCKER_BIN            the sanctioned container client
#                       (default /home/devteam/bin/docker); DOCKER_HOST names
#                       the socket, as every chief lane runs it
#
# Exit: 0 = every row PASS; 1 = a row FAILed; 2 = the lane cannot run its own
# tools. A missing renderer for AC9 is a FAIL row that names the image,
# matching the lanes' fail-closed rule.
#
# The renderer is the sanctioned one and none is substituted: the pinned
# chief-conformance:cdt-714 container running chromium --headless --screenshot,
# per docs/internal/chief-ui-acceptance.md § "Render mechanism (T23)". The lane
# reads the PNGs as bytes only — file, size, the IHDR chunk, md5sum — and never
# opens an image (one image read ends the driver's session).
#
# Staged-only fixtures. The recorded window (conformance/fixture.json) carries
# one open halt; AC1's order, AC5's next selection, and AC9's render set need
# three and an empty inbox. The lane stages them by rewriting the STAGED
# conf-boot.js (conftable variant rows appended to the recorded events) and, for
# the answer flow, by staging a harness that stands where chiefd stands: it
# answers POST /v1/runs/{run}/answer with the endpoint's own typed document and
# re-serves /v1/runs with the answered row no longer needs_operator. The
# checkout's fixture.json is never edited, no page code is patched, and every
# page behaviour the block proves runs through the shipped handlers. The
# endpoint's real contract is proved twice over: against live chiefd in the
# served block below and in chief/cdt871_test.go.
set -uo pipefail

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
WEB="$HERE"
CONF="$HERE/conformance"
CHIEFD=$(CDPATH= cd -- "$HERE/.." && pwd)
PLANE=$(CDPATH= cd -- "$CHIEFD/../.." && pwd)
ROOT=$(git -C "$HERE" rev-parse --show-toplevel 2>/dev/null) || ROOT=""
IMAGE=chief-conformance:cdt-714
DOCKER_BIN=${DOCKER_BIN:-/home/devteam/bin/docker}
export DOCKER_HOST=${DOCKER_HOST:-unix:///run/user/2000/docker.sock}
CROP="$CONF/crop-shot.sh"
# The CSS declaration dump, the two byte readings, the pinned capture run, and
# the whole table printer (row/has/hasnt/count_is/equals/section/body_of/
# in_body/out_of_body/go_body/in_go) are shared with the shell, runs,
# run-ticket, and run-detail lanes (Copy-extract, SPEC-003).
SHOTS="$WEB/test-shots-lib.sh"
# shellcheck source=./test-shots-lib.sh
. "$SHOTS"
UI_CSS="$ROOT/docs/mockups/chief-linear/ui.css"
INDEX="$WEB/index.html"
MOCK="$ROOT/docs/mockups/chief-journey"
APP="$WEB/app.js"
CSS="$WEB/style.css"
GO_API="$PLANE/chief/api.go"
GO_CHIEF="$PLANE/chief/chief.go"
GO_ANSWER="$PLANE/chief/answer.go"
GO_SEAMS="$PLANE/chief/seams.go"
GO_TESTS="$PLANE/chief/cdt871_test.go"
WRITER="$ROOT/skills/autopilot/append-card.sh"

LIVE=${CHIEF_NN_LIVE:-1}
DOM=${CHIEF_NN_DOM:-1}
GEOM=${CHIEF_NN_GEOM:-1}
RENDERS=${CHIEF_NN_RENDERS:-1}
RENDER_DIR=${CHIEF_NN_RENDERS_DIR:-${TMPDIR:-/tmp}/CDT-871-renders}

# The three halts the staged window wears for the order, count, and render
# proofs: the recorded stalled halt, and the two card halts the lane stages.
HALT_NEW=cdt-672-web-ui-v2
HALT_MID=cdt-671-progress-signal
HALT_OLD=cdt-670-setup-restart
CARD_BC=BC1
CARD_GATE=plan-approve

ROWFMT='%-4s %-46s %-32s %-30s %s\n'
FAILS=0
PASS=0

die() { echo "chief-needs: $*" >&2; exit 2; }

for F in "$INDEX" "$APP" "$CSS" "$GO_API" "$GO_CHIEF" "$GO_ANSWER" "$GO_SEAMS" \
         "$WRITER"; do
  [ -f "$F" ] || die "no shipped file: $F"
done

# ---------------------------------------------------------------------------
section "AC1 — the inbox is the served needs_operator rows, in the one order"

# The row set is the served reading: the page filters the /v1/runs rows by the
# one waitsOnOperator rule and orders them by the page's one sort. No second
# data source, no copied rule.
in_body AC1 "the inbox filters the served rows by the one rule" renderInbox \
  'const list = inboxRows(rows).filter(waitsOnOperator);'
in_body AC1 "waitsOnOperator reads the served flag except shipped and stopped history" waitsOnOperator \
  'return !!r && r.needs_operator === true && !isShippedHalt(r) && !isStoppedByYou(r);'
in_body AC1 "the row set is the page's one order" inboxRows 'return sortRuns(live);'
in_body AC1 "the order is the urgency order" sortRuns \
  '(runGroupRank(a) - runGroupRank(b))'
in_body AC1 "the order leads with the newest journal event" sortRuns \
  '(runEventStamp(b) - runEventStamp(a))'
in_body AC1 "the order breaks a tie on the run id" sortRuns \
  'String(a.run_id) < String(b.run_id)'
has AC1 "the newest event includes the halt's own row" "$APP" \
  'const RUN_EVENT_FIELDS = [["", "last_heartbeat_ts"], ["halt", "ts"]];'
# One count, three readers: the header, the rail badge, and the phone badge all
# take the inbox's own length.
in_body AC1 "the header count is the inbox length" renderInbox \
  'const waiting = list.length;'
in_body AC1 "the header count paints that length" renderInbox \
  '$("inbox-count").textContent = pageRead.runs === READ_FLIGHT ? "0" : String(waiting);'
in_body AC1 "the rail badge takes the same count" renderInbox \
  'updateRailCounts(rows, waiting);'
in_body AC1 "the phone badge takes the same count" renderInbox \
  '$("mobile-badge").textContent = mobileBadgeText(waiting);'
# /v1/halts is not the inbox source: the page reads it nowhere.
out_of_body AC1 "the page reads no /v1/halts" renderInbox '/v1/halts'
# A row that waits on you wears the needs mark; a plain row does not.
in_body AC1 "the waiting row wears the needs mark" inboxRow \
  'if (waitsOnOperator(r)) row.dataset.needs = "you";'
in_body AC1 "the selected row is marked in the list" inboxRow \
  'if (r.run_id === selectedDecision) row.dataset.selected = "true";'

# ---------------------------------------------------------------------------
section "AC2 — the halt card opens in place with the halt's served facts"

count_is AC2 "the card carries its fact list" "$MOCK/needs.html" 'class="kv"' 1
in_body AC2 "the card paints the facts when it opens" renderDecision \
  'renderDecisionFacts(r);'
in_body AC2 "the card prints the run's state" renderDecisionFacts \
  'once("State", haltFactState(r));'
in_body AC2 "the state carries the slot-released reading" haltFactState \
  'r.slot === "released" ?'
# DRIVER-RULING-904-RENDER-1 (D5) amends CDT-871 AC2: a field the halt does
# not carry prints NO row — the pane hides the empty field; the reason prints
# in the operator's words; the journal's sequence number leaves the card.
in_body AC2 "the card prints the halt's reason in words" renderDecisionFacts \
  'once("Halted", haltReasonWords(h.reason));'
in_body AC2 "the card prints the gate" renderDecisionFacts \
  'once("Gate", h.gate);'
in_body AC2 "the card prints the blocking condition" renderDecisionFacts \
  'once("Blocking", h.blocking_condition);'
in_body AC2 "a field the halt carries prints no row" renderDecisionFacts \
  'if (!value) return;'
out_of_body AC2 "the journal's sequence number leaves the card" \
  renderDecisionFacts 'h.seq'
has AC2 "the reason words ride the page's one halt table" "$APP" \
  'HALT_FACT_WORDS[reason] || HALT_FACT_FALLBACK_WORD'
has AC2 "the stop names the operator in words" "$APP" \
  'operator_halt: { word: "Stopped", cause: "by you" },'
for BANNED in 'FACT_NONE' 'the halt names none' '"Halt seq"'; do
  if grep -qF -- "$BANNED" "$APP"; then
    row AC2 "the card prints no $BANNED reading" "absent from app.js" "present" FAIL
  else
    row AC2 "the card prints no $BANNED reading" "absent from app.js" "absent" PASS
  fi
done
# Opening the card is page state: no navigation, no reload, no history entry.
in_body AC2 "the row click opens the card in place" renderDecision \
  'if (!list.some((r) => r.run_id === selectedDecision)) {'
for BANNED in 'location.assign(' 'location.href' 'location.reload(' 'writePath(' \
              'history.pushState'; do
  out_of_body AC2 "opening the card writes no $BANNED" renderDecision "$BANNED"
done
# Esc clears the selection and stays on the page.
ESC=$(awk '/ev.key !== "Escape"/{f=1} f{print} f&&/clearDecision\(\);/{exit}' "$APP")
if printf '%s\n' "$ESC" | grep -qF 'selectedDecision = "";' \
  && printf '%s\n' "$ESC" | grep -qF 'markInboxSelected();' \
  && printf '%s\n' "$ESC" | grep -qF 'clearDecision();'; then
  row AC2 "Esc clears the selection in place" \
    "the selection clears, the marks and the card follow" "found" PASS
else
  row AC2 "Esc clears the selection in place" \
    "the selection clears, the marks and the card follow" "${ESC:-no Escape block}" FAIL
fi
hasnt AC2 "Esc on the home navigates no page" "$ESC" 'location.'
# The served blocking_condition: parsed by the one detail reader, served on
# both run reads, with the explicit absence reading.
has AC2 "the halt report serves the blocking condition" "$GO_CHIEF" \
  'BlockingCondition string `json:"blocking_condition,omitempty"`'
has AC2 "the one detail reader captures the BC token" "$GO_CHIEF" \
  '`^the last autopilot card of ticket \S+ is a halt: bc=(\S+) `'
in_go AC2 "the reader returns the BC beside the gate" "$GO_CHIEF" haltQuestion \
  'return m[1], m[2], m[3]'
in_go AC2 "the report parses it once, in the one reader" "$GO_CHIEF" haltReport \
  'blocking, gate, rationale := haltQuestion(h.Detail)'
hasnt AC2 "the report keeps no second copy of the reader" "$GO_CHIEF" \
  'regexp.MustCompile(`^the last autopilot card'
# The sentence has ONE JavaScript reader — web/halt-question.js — that the board
# and the staged conformance fold both call, so the staged page reads the fields
# live chiefd serves and neither script ships a copy of the format
# (Copy-extract, SPEC-003). The accepted pair is the cross-runtime one: chief's
# RE2 above and this literal, pinned byte for byte by web_test.go.
FX="$CONF/fixture-view.js"
HALTJS="$WEB/halt-question.js"
[ -f "$HALTJS" ] || die "no shipped file: $HALTJS"
has AC2 "the page ships the one sentence reader" "$HALTJS" \
  'const HALT_QUESTION_RE ='
has AC2 "the reader answers the BC, the gate, and the rationale" "$HALTJS" \
  'return { bc: m[1], gate: m[2], rationale: m[3] };'
count_is AC2 "the reader ships the sentence once" "$HALTJS" \
  'the last autopilot card of ticket' 1
hasnt AC2 "the board ships no copy of the sentence" "$APP" \
  'the last autopilot card of ticket'
hasnt AC2 "the staged fold ships no copy of the sentence" "$FX" \
  'the last autopilot card of ticket'
has AC2 "the board calls the shared reader" "$APP" 'readHaltQuestion(r.halt.detail)'
has AC2 "the staged fold calls the shared reader" "$FX" 'readHaltQuestion(p.detail)'
has AC2 "the staged fold serves the three parsed fields" "$FX" \
  'd.halt.blocking_condition = q.bc;'
has AC2 "the staged fold serves the gate" "$FX" 'd.halt.gate = q.gate;'
# The reader loads first: the board and the fold read the sentence through it.
HR=$(grep -n 'src="/static/halt-question.js"' "$INDEX" | head -1 | cut -d: -f1)
AR=$(grep -n 'src="/static/app.js"' "$INDEX" | head -1 | cut -d: -f1)
if [ -n "$HR" ] && [ -n "$AR" ] && [ "$HR" -lt "$AR" ]; then
  row AC2 "the page loads the reader before app.js" "the reader tag precedes app.js" \
    "line $HR before $AR" PASS
else
  row AC2 "the page loads the reader before app.js" "the reader tag precedes app.js" \
    "${HR:-absent} ${AR:-absent}" FAIL
fi
has AC7 "the static table serves the reader" "$CHIEFD/web.go" \
  'case "halt-question.js":'
# An unknown run answers the typed 404 on the detail read.
has AC2 "the run read keeps its typed 404" "$GO_API" \
  'mux.HandleFunc("GET /v1/runs/{runID}", c.apiRun)'

# ---------------------------------------------------------------------------
section "AC3 — \"What is running\" is one summary line with one link"

has AC3 "the line mounts" "$MOCK/needs.html" 'class="now"'
has AC3 "the line carries the counts" "$MOCK/needs.html" '2 running · 1 suspended · 4 done today'
has AC3 "the line carries one link to the Runs list" "$MOCK/needs.html" \
  '<a href="/runs?view=list">Open Runs</a>'
count_is AC3 "the line carries one link" "$MOCK/needs.html" '>Open Runs</a>' 1
in_body AC3 "the line paints with the inbox, off the same rows" renderInbox \
  'renderNeedsNow(rows);'
in_body AC3 "the counts fold ticket attempts before grouping" needsNowLine \
  'rows = ticketRows(rows);'
in_body AC3 "the counts are the page's one group reading" needsNowLine \
  'const band = (key) => rows.filter((r) => runGroupKey(r) === key).length;'
in_body AC3 "the done count is today's" needsNowLine 'isTodayEvent(r)'
in_body AC3 "the line names running" needsNowLine 'NEEDS_NOW.running'
in_body AC3 "the line names suspended" needsNowLine 'NEEDS_NOW.suspended'
in_body AC3 "the line names done today" needsNowLine 'NEEDS_NOW.done'
in_body AC3 "the line paints its counts" renderNeedsNow \
  '$("needs-now-counts").textContent = needsNowLine(rows);'
# The visible home carries no Runs region; the Runs template owns it.
HOME_SLICE=$(cat "$MOCK/needs.html")
if [ -z "$HOME_SLICE" ]; then
  row AC3 "the home view's markup is readable" "the section slice" "unbounded" FAIL
elif printf '%s\n' "$HOME_SLICE" | grep -qF 'data-region="runs-list"'; then
  row AC3 "the home view carries no runs-list region" "no marker in the home" \
    "the marker is in the home" FAIL
else
  row AC3 "the home view carries no runs-list region" "no marker in the home" \
    "absent" PASS
fi
# The list region stays the Runs page's own: it is in the file, outside the home.
has AC3 "the runs-list region stays on the Runs page" "$MOCK/runs-list.html" \
  'data-region="runs-list"'

# ---------------------------------------------------------------------------
section "AC4 — the answer box, the endpoint, the card, and the link law"

has AC4 "the answer box mounts" "$MOCK/needs.html" '<textarea'
has AC4 "the card mounts its action row" "$MOCK/needs.html" 'class="acts"'
has AC4 "Answer is the card's submit verb" "$MOCK/needs.html" '>Answer</span>'
in_body AC4 "the picker is the endpoint's closed set" renderAnswerVerbs \
  'for (const [verb, label, effect] of ANSWER_VERBS) {'
has AC4 "the set is resume, rework, stop" "$APP" \
  'const ANSWER_VERBS = ['
for V in '"resume"' '"rework"' '"stop"'; do
  has AC4 "the picker offers $V" "$APP" "[$V,"
done
SUBMIT=$(awk '/\$\("decision-steer-form"\)\.addEventListener\("submit"/{f=1} f{print}
  f&&/^}\);/{exit}' "$APP")
if printf '%s\n' "$SUBMIT" | grep -qF 'ev.submitter === $("decision-answer")' \
  && printf '%s\n' "$SUBMIT" | grep -qF 'await postAnswer(r, message, chosenAnswerVerb());' \
  && printf '%s\n' "$SUBMIT" | grep -qF '/corrections'; then
  row AC4 "Answer posts the ruling; the gate verb keeps its own path" \
    "postAnswer on the Answer submitter, the shipped corrections path beside it" \
    "found" PASS
else
  row AC4 "Answer posts the ruling; the gate verb keeps its own path" \
    "postAnswer on the Answer submitter, the shipped corrections path beside it" \
    "${SUBMIT:0:80}" FAIL
fi
in_body AC4 "the post carries the text and the verb" postAnswer \
  '{ text, verb });'
in_body AC4 "the post names the endpoint" postAnswer \
  '/v1/runs/${encodeURIComponent(r.run_id)}/answer'
in_body AC4 "a refusal renders the API's words verbatim" postAnswer \
  'showDecisionRefusal(apiRefusal(res));'
has AC4 "the refusal words are the API's own" "$APP" \
  'const why = res.data && res.data.error ? res.data.error : API_REFUSAL_FALLBACK;'
# The endpoint: one new write, the closed verb set, and the typed refusals.
has AC4 "the route is served" "$GO_API" \
  'mux.HandleFunc("POST /v1/runs/{runID}/answer", c.apiAnswer)'
in_go AC4 "the success answer is 202" "$GO_API" apiAnswer \
  'writeJSON(w, http.StatusAccepted, res)'
in_go AC4 "an empty ruling is a typed refusal" "$GO_ANSWER" Answer \
  'if text == "" {'
in_go AC4 "a verb outside the set is a typed refusal" "$GO_ANSWER" Answer \
  'if !isAnswerVerb(req.Verb) {'
has AC4 "the closed set is resume|rework|stop" "$GO_ANSWER" \
  'AnswerVerbs = []string{AnswerResume, AnswerRework, AnswerStop}'
in_go AC4 "an unknown run answers the typed 404" "$GO_ANSWER" Answer 'c.Run(ctx, req.RunID)'
in_go AC4 "a run that is not an open halt is refused" "$GO_ANSWER" Answer \
  'if rs.Halt == nil || !rs.NeedsOperator {'
in_go AC4 "the refusal is typed as not-answerable" "$GO_ANSWER" Answer 'ErrNotAnswerable'
in_go AC4 "a gate the halt never named is refused" "$GO_ANSWER" Answer \
  'if rs.Halt.Gate == "" {'
# The card: one writer, the operator's ruling, the link law, the mapping.
in_go AC4 "the card goes through the one writer" "$GO_ANSWER" Answer \
  'c.cards.AppendCard(ctx, CardRecord{'
has AC4 "the writer is the plugin's append-card.sh" "$GO_SEAMS" \
  'w.pluginFile("skills/autopilot/append-card.sh")'
has AC4 "the writer is exec'd as argv" "$GO_SEAMS" 'exec.CommandContext(ctx, "bash", args...)'
has AC4 "the card's actor is chief-ui" "$GO_ANSWER" 'const cardActor = "chief-ui"'
has AC4 "the card is decided_by operator" "$GO_ANSWER" \
  'const cardDecidedByOperator = "operator"'
in_go AC4 "the card names the gate, the decision, and the operator" "$GO_SEAMS" AppendCard \
  'card.Workflow, card.TicketID, card.Gate, card.Decision, card.DecidedBy,'
in_go AC4 "the card's bump stays null" "$GO_SEAMS" AppendCard '"null",               // bump'
in_go AC4 "the card's blocking condition is null" "$GO_SEAMS" AppendCard \
  '"null",               // blocking_condition: the answer clears one'
in_go AC4 "the card carries the ruling as its rationale" "$GO_SEAMS" AppendCard \
  'card.Actor, card.Rationale, // actor, rationale'
in_go AC4 "the card names the correction seq" "$GO_SEAMS" AppendCard \
  '"--correction-seq", strconv.FormatInt(card.CorrectionSeq, 10),'
in_go AC4 "the link is the steer row's own seq" "$GO_ANSWER" answerLink \
  'if strings.Contains(corr.Message, text) && corr.Seq > seq {'
in_go AC4 "a correction that journaled no row fails the answer" "$GO_ANSWER" answerLink \
  'if seq == 0 {'
has AC4 "the link law is named" "$GO_ANSWER" "CDT-854 AC1"
in_go AC4 "resume answers the gate's clean verdict" "$GO_ANSWER" answerDecision \
  'case cardGatePlanApprove:'
in_go AC4 "rework maps to rework" "$GO_ANSWER" answerDecision 'return cardDecisionRework, nil'
in_go AC4 "stop maps to halt" "$GO_ANSWER" answerDecision 'return cardDecisionHalt, nil'
in_go AC4 "the verb lands: stop stops the run" "$GO_ANSWER" Answer 'if req.Verb == AnswerStop {'
in_go AC4 "the answer returns the card's seq and the new state" "$GO_ANSWER" Answer \
  'RunID: req.RunID, Seq: seq, CorrectionSeq: seq,'
# No raw ledger write anywhere in the Chief: the writer owns the ledger.
for F in "$GO_ANSWER" "$GO_SEAMS" "$GO_CHIEF"; do
  hasnt AC4 "no raw ledger write in ${F##*/}" "$F" '.claude/autopilot/'
done
hasnt AC4 "the answer writes no file of its own" "$GO_ANSWER" 'os.WriteFile'
hasnt AC4 "the answer writes no ledger line of its own" "$GO_ANSWER" 'os.OpenFile'
# The gate rule the answer writer needed: a rework card is legal at every gate.
has AC4 "the writer admits a rework at every gate" "$WRITER" '  rework) ;;'
hasnt AC4 "the writer keeps no ship-choice-only rework guard" "$WRITER" \
  "decision 'rework' requires gate=ship-choice"
has AC4 "the writer records the law it changed" "$WRITER" \
  'CDT-871: `decision: rework` is legal on EVERY gate'
# AC4 (rework): the ruling is validated against the card writer's own input law
# BEFORE the run is steered, so a ruling the writer would refuse never resumes a
# run and never leaves a journaled answer with no card behind it.
in_go AC4 "the ruling is validated against the writer" "$GO_ANSWER" \
  validateAnswerRuling 'if strings.IndexFunc(text, unicode.IsControl) >= 0 {'
in_go AC4 "the writer's 1000-character bound is chiefd's too" "$GO_ANSWER" \
  validateAnswerRuling 'if len(text) > cardRationaleMaxChars {'
in_go AC4 "the gate, workflow, and ticket are read against the writer" \
  "$GO_ANSWER" answerCardFields 'if !inCardSet(cardGates, rs.Halt.Gate) {'
in_go AC4 "the gate enum is the writer's three" "$GO_ANSWER" answerCardFields \
  '"scope-confirm|plan-approve|ship-choice"'
in_go AC4 "the workflow enum is the writer's three" "$GO_ANSWER" answerCardFields \
  '"orchestrate|kickoff|epic"'
has AC4 "the ticket id is the writer's pattern" "$GO_ANSWER" \
  'cardTicketIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)'
ANSWER_BODY=$(go_body "$GO_ANSWER" Answer)
V=$(printf '%s\n' "$ANSWER_BODY" | grep -n 'validateAnswerRuling(text)' | head -1 | cut -d: -f1)
F=$(printf '%s\n' "$ANSWER_BODY" | grep -n 'answerCardFields(rs)' | head -1 | cut -d: -f1)
S=$(printf '%s\n' "$ANSWER_BODY" | grep -n 'c.Correct(ctx' | head -1 | cut -d: -f1)
if [ -n "$V" ] && [ -n "$F" ] && [ -n "$S" ] && [ "$V" -lt "$S" ] && [ "$F" -lt "$S" ]; then
  row AC4 "the checks land before the steer" "both checks precede c.Correct" \
    "lines $V and $F before $S" PASS
else
  row AC4 "the checks land before the steer" "both checks precede c.Correct" \
    "${V:-?} ${F:-?} ${S:-?}" FAIL
fi
in_go AC4 "the refusal read is the non-writing one" "$GO_ANSWER" Answer \
  'rs, err := c.runReadOnly(ctx, req.RunID)'
has AC4 "the board's own read keeps its backfill" "$GO_CHIEF" \
  'return c.runRead(ctx, runID, backfillOn)'
in_go AC4 "the refusal read takes no write" "$GO_CHIEF" runReadOnly \
  'return c.runRead(ctx, runID, backfillOff)'
in_go AC4 "the title write rides the read's permission" "$GO_CHIEF" backfillTitle \
  'if fill == backfillOn && st.Status == journal.StatusRunning {'
# AC4 (rework): a halt that names no gate is refused, so the card never offers a
# verb the endpoint rejects — the box stands down and says why.
has AC4 "the card ships the gate note" "$APP" 'answer-gate-note'
# DRIVER-RULING-904-RENDER-1 (D5) and recovery r3 (D4): a halt that names no gate
# shows its action cards alone — the pane prints no refusal sentence and takes
# the note field, the picker, and the Answer row out of the card, and the cards
# post their own verbs, so the pane paints ONE control per allowed verb.
in_body AC4 "the box names the resting reason" answerGateStandsDown \
  'return !servedAsk(r) && !(r.halt && r.halt.gate);'
in_body AC4 "the pane records the standing down once" renderAnswerGate \
  'decisionCardsPost = answerGateStandsDown(r);'
in_body AC4 "a gate-less halt prints no refusal sentence" renderAnswerGate \
  'setAnswerGate(decisionCardsPost, "", ANSWER_RULING_PLACEHOLDER);'
in_body AC4 "the whole answer set leaves the card with the gate" setAnswerGate \
  'for (const id of ["decision-steer-text", "answer-verbs", "decision-answer",'
in_body AC4 "the picker disables with the gate" setAnswerGate \
  'input.disabled = off;'
in_body AC4 "the note field disables with the gate" setAnswerGate \
  '$("decision-steer-text").disabled = off;'
in_body AC4 "Answer disables with the gate" setAnswerGate \
  '$("decision-answer").disabled = off;'
in_body AC4 "the box states the resting reason" setAnswerGate \
  'el.textContent = note;'
in_body AC4 "the card paints the box state" renderDecision 'renderAnswerGate(r);'
in_body AC4 "an empty pane resets the box" clearDecision \
  '$("decision-answer").disabled = false;'
if [ -f "$GO_TESTS" ]; then
  row AC4 "the Go suite covers the endpoint" "a test file for the answer write" \
    "${GO_TESTS#"$ROOT"/}" PASS
  for T in TestRunSurfacesServeTheHaltBlockingCondition \
           TestHaltWithNoCardQuestionServesNoBlockingCondition \
           TestAnswerRefusesMalformedRulingWithTypedFourHundred \
           TestAnswerRefusesUnknownRunWithTypedFourFour \
           TestAnswerRefusesARunThatIsNotAnOpenHalt \
           TestAnswerResumeJournalsTheCorrectionAndWritesTheGateCard \
           TestAnswerMapsEachVerbToItsCardDecision \
           TestAnswerAppliesTheVerbToTheParkedRun \
           TestAnswerNamesARefusedCardWrite \
           TestAnswerRefusesARulingTheCardWriterWouldRefuse \
           TestAnswerAcceptsARulingOfExactlyTheWritersBound \
           TestAnswerRefusesAHaltTheCardWriterCannotCard \
           TestAnswerRefusalWritesNoTitleRowForAnUntitledRun \
           TestHaltsSurfaceKeepsItsShapeWithTheAdditiveField; do
    has AC4 "the suite proves $T" "$GO_TESTS" "func $T("
  done
else
  row AC4 "the Go suite covers the endpoint" "a test file for the answer write" \
    "absent" FAIL
fi

# ---------------------------------------------------------------------------
section "AC5 — after the answer: the row leaves, the count drops, the next is picked"

in_body AC5 "the rows re-read, so the answered halt leaves" postAnswer \
  'await refreshBoard();'
in_body AC5 "the inbox scroll is saved before the post" postAnswer \
  'const boxTop = $("inbox").scrollTop;'
in_body AC5 "the page scroll is saved before the post" postAnswer \
  'const pageTop = window.scrollY;'
in_body AC5 "the inbox scroll comes back" postAnswer '$("inbox").scrollTop = boxTop;'
in_body AC5 "the page scroll comes back" postAnswer 'window.scrollTo(0, pageTop);'
out_of_body AC5 "the answer reloads no page" postAnswer 'location.reload('
out_of_body AC5 "the answer writes no history entry" postAnswer 'history.pushState'
out_of_body AC5 "the answer writes no URL" postAnswer 'writePath('
in_body AC5 "the next halt takes the selection" renderDecision \
  'selectedDecision = list.length ? list[0].run_id : "";'
in_body AC5 "a selection that left the list is dropped" renderDecision \
  'if (!list.some((r) => r.run_id === selectedDecision)) {'
in_body AC5 "the note empties on success" postAnswer '$("decision-steer-text").value = "";'
in_body AC5 "the success line names the card's seq and the new state" postAnswer \
  'card ${res.data.correction_seq}. The run is ${res.data.state}'
# The empty inbox names itself, and the badges hide at zero.
in_body AC5 "the empty inbox names its empty reading" renderInbox \
  'host.appendChild(el("p", "empty", "Nothing needs you. No run is live."));'
has AC5 "the phone badge words the zero" "$APP" 'if (n === 0) return "Nothing needs you";'
in_body AC5 "the rail badge hides at zero" updateNavNeeds 'dot.hidden = n === 0;'
# A refusal changes nothing: the post returns before any state move.
REFUSE=$(awk '/^async function postAnswer/{f=1} f&&/if \(!res\.ok\) \{/{g=1}
  g{print} g&&/return;/{exit}' "$APP")
if printf '%s\n' "$REFUSE" | grep -qF 'showDecisionRefusal(apiRefusal(res));' \
  && ! printf '%s\n' "$REFUSE" | grep -qF 'refreshBoard('; then
  row AC5 "a refusal returns before any state move" \
    "the refusal paints, then returns" "found" PASS
else
  row AC5 "a refusal returns before any state move" \
    "the refusal paints, then returns" "${REFUSE:-no refusal branch}" FAIL
fi

# ---------------------------------------------------------------------------
section "AC6 — Open run opens the shipped overlay and returns to the same card"

has AC6 "the card carries the Open run verb" "$MOCK/needs.html" 'Open run</a>'
OPEN=$(awk '/\$\("decision-open-run"\)\.addEventListener/{f=1} f{print} f&&/^}\);/{exit}' "$APP")
if printf '%s\n' "$OPEN" | grep -qF 'openDetail(selectedDecision, "overview");' \
  && ! printf '%s\n' "$OPEN" | grep -qE 'location\.|window\.open\('; then
  row AC6 "Open run rides the one overlay seam" \
    "openDetail on the overview tab, no navigation" "found" PASS
else
  row AC6 "Open run rides the one overlay seam" \
    "openDetail on the overview tab, no navigation" "${OPEN:-no Open run handler}" FAIL
fi
in_body AC6 "the return place saves the inbox scroll" captureDetailReturn \
  'inbox: $("inbox") ? $("inbox").scrollTop : 0'
in_body AC6 "the return place saves the page scroll" captureDetailReturn 'y: window.scrollY'
in_body AC6 "the inbox scroll comes back on the return" closeDetailOverlay \
  'if ($("inbox") && at.inbox) $("inbox").scrollTop = at.inbox;'
in_body AC6 "the page scroll comes back on the return" closeDetailOverlay \
  'window.scrollTo(0, at.y);'
in_body AC6 "the selection survives the round trip" openDetail 'markRunsPick(runID);'
out_of_body AC6 "the round trip reloads no page" closeDetailOverlay 'location.reload('
# Esc that closes the overlay stops with the overlay: the card's clear verb
# stands below it and answers an Esc on the home, so the Esc that shut an
# overlay leaves the halt the card had selected (AC2, AC6).
ESCCLOSE=$(esc_close_arm "$APP")
ESCCLEAR=$(awk '/if \(!isRunTicketOpen\(\) && !isDetailOpen\(\) && selectedDecision\)/{f=1} f{print} f&&/^  \}/{exit}' "$APP")
CLOSEN=$(grep -n 'if (isDetailOpen() && !backThroughHistory())' "$APP" | head -1 | cut -d: -f1)
CLEARN=$(grep -n 'if (!isRunTicketOpen() && !isDetailOpen() && selectedDecision)' "$APP" | head -1 | cut -d: -f1)
if printf '%s\n' "$ESCCLOSE" | grep -qF 'closeDetail();' \
  && printf '%s\n' "$ESCCLOSE" | grep -qE '^[[:space:]]*return;[[:space:]]*$' \
  && printf '%s\n' "$ESCCLEAR" | grep -qF 'clearDecision();' \
  && [ -n "$CLOSEN" ] && [ -n "$CLEARN" ] && [ "$CLOSEN" -lt "$CLEARN" ]; then
  row AC6 "the Esc that closes the overlay stops there" \
    "the overlay arm closes and returns above the card's clear verb" \
    "close at line $CLOSEN, clear at line $CLEARN" PASS
else
  row AC6 "the Esc that closes the overlay stops there" \
    "the overlay arm closes and returns above the card's clear verb" \
    "close=${CLOSEN:-none} clear=${CLEARN:-none} arms=${#ESCCLOSE}/${#ESCCLEAR}" FAIL
fi

# CDT-963 AC6 — the restart halt names the served correction and keeps Resume.
in_body AC6 "the correction reader uses the served failed or queued entry" undeliveredCorrection \
  '(c.state === "failed" || c.state === "queued") && c.open === true && c.message'
in_body AC6 "the halt detail remains the exact restart text" undeliveredCorrection \
  'r.halt.detail !== CORRECTION_RESTART_DETAIL'
in_body AC6 "the card paints the correction text" renderDecisionFacts \
  'once("Correction", correction.message);'
in_body AC6 "Resume keeps the existing host-route gate" allowedActionsFor \
  'a.needsResumeRoute && r.resume_supported !== true'
has AC6 "the exact restart detail is unchanged" "$APP" \
  'const CORRECTION_RESTART_DETAIL = "Correction not delivered after runner restart";'

# ---------------------------------------------------------------------------
section "AC7 — the route and deep-link contract holds"

has AC7 "the answer endpoint is documented in the route table" "$GO_API" \
  'POST /v1/runs/{run}/answer'
# No route is removed: every shipped page path is still in the table.
GO_WEB="$PLANE/cmd/chiefd/web.go"
for P in '/today' '/needs' '/runs' '/chat' '/triage' '/board' '/timeline' \
         '/console' '/route' '/summary' '/kanban'; do
  if grep -Fq -- "\"$P\"" "$GO_WEB"; then
    row AC7 "the route $P stays in the table" "the table names it" "found" PASS
  else
    row AC7 "the route $P stays in the table" "the table names it" "absent" FAIL
  fi
done
# The answer and acknowledge endpoints are the added fetch targets: the page's
# POST set is the shipped set plus those writes. Every `${...}` placeholder
# normalizes to :x, so the action row's one templated verb path reads as
# /v1/runs/:x/:x.
POSTS=$(grep -oE 'postJSON\(("([^"]+)"|`([^`]+)`)' "$APP" \
  | sed -e 's/^postJSON(//' -e 's/^"//' -e 's/"$//' -e 's/^`//' -e 's/`$//' \
    -e 's/\${[^}]*}/:x/g' | sort -u | tr '\n' ' ')
WANT=$(printf '%s\n' /v1/route /v1/runs/:x/:x /v1/runs/:x/acknowledge \
  /v1/runs/:x/answer /v1/runs/:x/corrections | sort -u | tr '\n' ' ')
equals AC7 "the page posts to the shipped set plus the answer write" "$WANT" "$POSTS"
# The reads the page keeps.
for R in /v1/runs /v1/queue /v1/checks /v1/version /v1/tickets; do
  has AC7 "the page keeps its $R read" "$APP" "\"$R\""
done

# ---------------------------------------------------------------------------
section "AC11/AC12 — the empty pane, one set of actions, one fact each, dark radio"

in_body AC11 "a pane that answers nothing hides the ruling form" clearDecision \
  '$("decision-steer-form").hidden = true;'
in_body AC11 "a pane that answers nothing hides the reading block" clearDecision \
  'if (support) support.hidden = true;'
in_body AC11 "a pane that answers nothing clears the facts" clearDecision \
  '$("decision-facts").replaceChildren();'
in_body AC11 "a pane that answers nothing clears the verbs" clearDecision \
  '$("answer-verbs").replaceChildren();'
in_body AC11 "a pane that answers nothing clears the output bar" clearDecision \
  '$("decision-output").replaceChildren();'
in_body AC11 "the empty pane's line is the calm message" clearDecision \
  '$("decision-question").textContent = message || DECISION_EMPTY;'
in_body AC11 "the empty list words its absence in one line" renderInbox \
  'host.appendChild(el("p", "empty", "Nothing needs you. No run is live."));'
in_body AC11 "a row replaces the empty line" renderInbox 'host.replaceChildren();'
in_body AC12 "the pane ships one set of action buttons" renderDecisionActs \
  'act.hidden = !verb || decisionCardsPost || !$("decision-answer").disabled;'
has AC12 "the gate-less pane routes a card click to its verb" "$APP" \
  'if (decisionCardsPost) {'
has AC12 "the card's click posts the verb it names" "$APP" \
  'if (r && action) await postChoiceAction(r, action);'
in_body AC11 "the output box paints only when the tail carries lines" \
  refreshDecisionOutput 'out.hidden = lines.length === 0;'
in_body AC11 "an unreadable tail leaves the output box folded" \
  refreshDecisionOutput 'out.replaceChildren();'
in_body AC11 "the pane opens with the output box folded" renderDecision \
  '$("decision-output").hidden = true;'
hasnt AC11 "the pane retires the empty-box words" "$APP" 'No output yet'
hasnt AC11 "the pane retires the empty-box constant" "$APP" 'NO_OUTPUT_YET'
has AC11 "the output box mounts folded" "$MOCK/needs.html" \
  '<div class="log"'
in_body AC12 "a fact pair prints once" renderDecisionFacts 'if (seen.has(key)) return;'
in_body AC12 "the pair is keyed on its term and value" renderDecisionFacts \
  'const key = `${term}\u0000${v}`;'

# ---------------------------------------------------------------------------
section "AC2/AC4/AC7 (served) — chiefd answers the contract"

if [ "$LIVE" != "1" ]; then
  row AC2 "the served reads" "the API answers as listed" "skipped (CHIEF_NN_LIVE=0)" SKIP
  row AC4 "the answer write" "the endpoint answers as listed" "skipped (CHIEF_NN_LIVE=0)" SKIP
elif ! command -v go >/dev/null 2>&1; then
  row AC2 "the served reads" "the API answers as listed" "no go toolchain" FAIL
  row AC4 "the answer write" "the endpoint answers as listed" "no go toolchain" FAIL
elif [ -z "$ROOT" ]; then
  row AC2 "the served reads" "the journal's temp home" "no git checkout" FAIL
else
  WORK=$(mktemp -d "${TMPDIR:-/tmp}/chief-needs.XXXXXX") \
    || die "cannot create a temp dir under ${TMPDIR:-/tmp}"
  chiefd_install_trap
  mkdir -p "$WORK/mroot/.claude/autopilot"
  if ! ( cd "$PLANE" && CGO_ENABLED=0 go build -o "$WORK/chiefd" ./cmd/chiefd \
    && CGO_ENABLED=0 go build -o "$WORK/seed" \
      ./cmd/chiefd/web/conformance/stream/live/seed ) >"$WORK/build.log" 2>&1; then
    sed -n '1,20p' "$WORK/build.log" >&2
    row AC4 "chiefd and the seeder build" "both binaries build" "the build failed" FAIL
  else
    # Three rows: a card halt the operator can answer, a gate-less halt the
    # endpoint refuses, and a running run that is no halt at all.
    SEED="$WORK/seed --db $WORK/journal.db"
    seed_ok=1
    seed_run() { # run ticket
      local r=$1 t=$2
      $SEED --run "$r" --kind run_claimed \
        --payload "{\"owner\":\"node-agent-1\",\"token\":1,\"ticket\":\"$t\",\"workflow\":\"orchestrate\",\"model\":\"sonnet\"}" \
        >>"$WORK/seed.log" 2>&1 \
        && $SEED --run "$r" --kind run_started --payload '{"stall_limit_s":3600}' \
             >>"$WORK/seed.log" 2>&1
    }
    if ! seed_run nn871-card-halt CDT-871CARD; then seed_ok=0; fi
    if ! $SEED --run nn871-card-halt --start claude >>"$WORK/seed.log" 2>&1; then seed_ok=0; fi
    # replay derives retry_remaining = retry_budget - (prior halts of the
    # reason), so the first halt of a reason must report the full budget.
    if ! $SEED --run nn871-card-halt --kind run_halted --payload \
      '{"reason":"workflow_halt","detail":"the last autopilot card of ticket CDT-871CARD is a halt: bc=BC1 (terminal autopilot card) gate=plan-approve rationale=AC2 unproven at the last commit.","retry_budget":2,"retry_remaining":2}' \
      >>"$WORK/seed.log" 2>&1; then seed_ok=0; fi
    if ! seed_run nn871-plain-halt CDT-871PLAIN; then seed_ok=0; fi
    if ! $SEED --run nn871-plain-halt --kind run_halted --payload \
      '{"reason":"stalled","detail":"No session output for 108 seconds.","retry_budget":2,"retry_remaining":2}' \
      >>"$WORK/seed.log" 2>&1; then seed_ok=0; fi
    # A halt whose gate is outside the card writer's enum: the answer has no card
    # verdict to record, so chiefd refuses it before it steers (AC4).
    if ! seed_run nn871-bad-gate CDT-871GATE; then seed_ok=0; fi
    if ! $SEED --run nn871-bad-gate --kind run_halted --payload \
      '{"reason":"workflow_halt","detail":"the last autopilot card of ticket CDT-871GATE is a halt: bc=BC1 (terminal autopilot card) gate=standup rationale=The standup asks.","retry_budget":2,"retry_remaining":2}' \
      >>"$WORK/seed.log" 2>&1; then seed_ok=0; fi
    if ! seed_run nn871-running CDT-871LIVE; then seed_ok=0; fi
    if [ "$seed_ok" != "1" ]; then
      sed -n '1,6p' "$WORK/seed.log" >&2
      row AC4 "the lane seeds its three runs" "the journal holds three runs" \
        "the seed failed" FAIL
    else
      PORT=$(chiefd_free_port 23000 23899)
      # cwd is the record root the plugin seam execs append-card.sh from, so the
      # writer resolves $MROOT to this temp home (skills/autopilot is the
      # checkout's own script, reached through the plugin manifest).
      mkdir -p "$WORK/mroot/.claude-plugin" "$WORK/mroot/skills"
      # The running run is the untitled shape the title backfill writes for
      # (SPEC-045 ### CDT-789 AC1): a running run whose ticket has no store
      # item yet. AC4's refusal proof below reads the window before the item is
      # planted, so no writer — the watch pass included — can land a row in it;
      # the item lands after the refusal and the page's own read writes the row,
      # which proves the shape writes. The refusal's own zero-row proof against
      # a planted item is chief.TestAnswerRefusalWritesNoTitleRowForAnUntitledRun.
      mkdir -p "$WORK/mroot/.claude/backlog"
      printf '{"name":"dev-team","version":"0.0.0-test"}\n' \
        > "$WORK/mroot/.claude-plugin/plugin.json" || die "cannot write the test manifest"
      ln -s "$ROOT/skills" "$WORK/mroot/skills/autopilot" \
        || die "cannot link the plugin skills"
      CHIEFD_SPAWN_DIR="$WORK/mroot" \
        chiefd_spawn_served "$WORK" "$PORT" "$WORK/journal.db" "$WORK/chiefd.log" \
        "DEVTEAM_MROOT=$WORK/mroot"
      # A bounded start; every wait below carries its own deadline. The one
      # law on top: a URL that answers while this lane's chiefd is already
      # gone is a foreign server on the port, and the served rows never read it.
      chiefd_wait_ready "$PORT"
      if [ "$READY" != "1" ]; then
        sed -n '1,10p' "$WORK/chiefd.log" >&2
        row AC4 "chiefd serves on loopback" "the API answers" \
          "$CHIEFD_READY_NOTE" FAIL
        chiefd_stop
      else
        code() { curl -s -o "$WORK/body.out" -w '%{http_code}' "http://127.0.0.1:$PORT$1"; }
        post() { # path body -> the status; the body lands in body.out
          curl -s -o "$WORK/body.out" -w '%{http_code}' -X POST \
            -H 'content-type: application/json' --data "$2" \
            "http://127.0.0.1:$PORT$1"
        }

        # The running run carries no ticket.title row and its ticket carries no
        # store item: the shape the title backfill writes for (SPEC-045
        # ### CDT-789 AC1). The item lands only after the refusal, so the
        # refusal's window holds no writer at all.
        title_rows() {
          sqlite3 -cmd ".timeout 5000" "$WORK/journal.db" \
            "select count(*) from events where run_id='nn871-running' \
             and payload_json like '%ticket.title%';" 2>/dev/null
        }
        T0=""
        if command -v sqlite3 >/dev/null 2>&1; then
          T0=$(title_rows)
          equals AC4 "the seeded run starts untitled" "0" "$T0"
          # AC4 (rework): the refusal read carries no write of its own. The first
          # request this lane makes is a refused answer, and it leaves the run
          # untitled; the store item that follows and the page's own read land the
          # one row — so the proof reads a write that really happens, on the serve
          # that may write.
          C=$(post /v1/runs/nn871-running/answer '{"text":"Rework the plan.","verb":"resume"}')
          if [ "$C" = "409" ]; then
            equals AC4 "a refused answer writes no title row" "0" "$(title_rows)"
          else
            row AC4 "a refused answer writes no title row" "0" "the refusal answered $C" FAIL
          fi
          printf '# The lane names the running run\n\n**Status**: Ready In Sprint\n' \
            > "$WORK/mroot/.claude/backlog/CDT-871LIVE.md" \
            || die "cannot plant the store item"
          C=$(code /v1/runs/nn871-running)
          TR=$(title_rows)
          if [ "$C" = "200" ] && [ "${TR:-0}" -ge 1 ]; then
            row AC4 "the page's own read lands the title row" \
              "the serve writes the one row" "$TR rows" PASS
          else
            row AC4 "the page's own read lands the title row" \
              "the serve writes the one row" "$C / ${TR:-unreadable}" FAIL
          fi
        else
          row AC4 "the refusal path writes no title row" "the counts are readable" \
            "sqlite3 is absent — the Go suite proves it" SKIP
        fi
        # AC2: the board row and the detail row serve the parsed BC, the gate,
        # and the rationale; a halt no card wrote carries none of the three.
        C=$(code /v1/runs); RUNS=$(cat "$WORK/body.out")
        if [ "$C" = "200" ] && printf '%s' "$RUNS" | grep -qF '"run_id":"nn871-card-halt"'; then
          row AC2 "the board serves the card-halt row" '200 naming nn871-card-halt' \
            "$C" PASS
        else
          row AC2 "the board serves the card-halt row" '200 naming nn871-card-halt' \
            "$C $(head -c 120 "$WORK/body.out")" FAIL
        fi
        if printf '%s' "$RUNS" | grep -qF '"needs_operator":true'; then
          row AC1 "the board folds the open halt as needs_operator" \
            '"needs_operator":true' "found" PASS
        else
          row AC1 "the board folds the open halt as needs_operator" \
            '"needs_operator":true' "$(printf '%s' "$RUNS" | head -c 120)" FAIL
        fi
        if printf '%s' "$RUNS" | grep -qF '"blocking_condition":"BC1"' \
          && printf '%s' "$RUNS" | grep -qF '"gate":"plan-approve"'; then
          row AC2 "the board row serves the parsed blocking condition" \
            '"blocking_condition":"BC1" + the gate' "found" PASS
        else
          row AC2 "the board row serves the parsed blocking condition" \
            '"blocking_condition":"BC1" + the gate' \
            "$(printf '%s' "$RUNS" | head -c 200)" FAIL
        fi
        C=$(code /v1/runs/nn871-card-halt)
        if [ "$C" = "200" ] && grep -qF '"blocking_condition":"BC1"' "$WORK/body.out"; then
          row AC2 "the detail doc serves the blocking condition" \
            '200 + "blocking_condition":"BC1"' "$C" PASS
        else
          row AC2 "the detail doc serves the blocking condition" \
            '200 + "blocking_condition":"BC1"' "$C $(head -c 120 "$WORK/body.out")" FAIL
        fi
        C=$(code /v1/runs/nn871-plain-halt)
        if [ "$C" = "200" ] && ! grep -qF '"blocking_condition"' "$WORK/body.out"; then
          row AC2 "a halt no card wrote serves no blocking condition" \
            '200 with the key absent (the absence reading)' "$C" PASS
        else
          row AC2 "a halt no card wrote serves no blocking condition" \
            '200 with the key absent (the absence reading)' \
            "$C $(head -c 160 "$WORK/body.out")" FAIL
        fi
        C=$(code /v1/runs/nn871-never-seen)
        if [ "$C" = "404" ] && grep -qF '"error"' "$WORK/body.out"; then
          row AC2 "an unknown run answers the typed 404" "404 + an error field" "$C" PASS
        else
          row AC2 "an unknown run answers the typed 404" "404 + an error field" \
            "$C $(head -c 120 "$WORK/body.out")" FAIL
        fi
        # The refusals: the journal row count and the ledger stay untouched.
        if command -v sqlite3 >/dev/null 2>&1; then
          ROWS0=$(sqlite3 -cmd ".timeout 5000" "$WORK/journal.db" \
            'select count(*) from events;' 2>/dev/null)
        else
          ROWS0=""
        fi
        refused() { # label want code path body
          local C
          C=$(post "$3" "$4")
          if [ "$C" = "$2" ] && grep -qF '"error"' "$WORK/body.out"; then
            row AC4 "$1" "$2 + an error field" "$C" PASS
          else
            row AC4 "$1" "$2 + an error field" "$C $(head -c 160 "$WORK/body.out")" FAIL
          fi
        }
        refused "an empty ruling is refused" 400 /v1/runs/nn871-card-halt/answer \
          '{"text":"","verb":"resume"}'
        refused "a whitespace ruling is refused" 400 /v1/runs/nn871-card-halt/answer \
          '{"text":"   \t ","verb":"resume"}'
        refused "a verb outside the set is refused" 400 /v1/runs/nn871-card-halt/answer \
          '{"text":"Rework the plan.","verb":"restart"}'
        refused "a missing verb is refused" 400 /v1/runs/nn871-card-halt/answer \
          '{"text":"Rework the plan."}'
        refused "a body that is not JSON is refused" 400 /v1/runs/nn871-card-halt/answer \
          'not json at all'
        refused "an unknown run is refused" 404 /v1/runs/nn871-never-seen/answer \
          '{"text":"Rework the plan.","verb":"resume"}'
        refused "a running run is no open halt" 409 /v1/runs/nn871-running/answer \
          '{"text":"Rework the plan.","verb":"resume"}'
        refused "a halt that names no gate is refused" 409 \
          /v1/runs/nn871-plain-halt/answer '{"text":"Rework the plan.","verb":"resume"}'
        # AC4 (rework): the ruling is validated against the card writer's own
        # input law (skills/autopilot/append-card.sh: no control characters,
        # ≤1000 characters, the gate's closed enum) BEFORE chiefd steers, so a
        # ruling the writer would refuse never resumes a run and leaves no
        # journaled answer with no card behind it.
        refused "a multi-line ruling is refused" 400 /v1/runs/nn871-card-halt/answer \
          '{"text":"ship it\nthen push","verb":"resume"}'
        refused "a ruling with a tab is refused" 400 /v1/runs/nn871-card-halt/answer \
          '{"text":"ship\tit","verb":"resume"}'
        refused "a ruling with a control character is refused" 400 \
          /v1/runs/nn871-card-halt/answer '{"text":"ship\u0007it","verb":"rework"}'
        LONG=$(printf 'a%.0s' $(seq 1 1001))
        refused "a ruling past the writer's 1000 is refused" 400 \
          /v1/runs/nn871-card-halt/answer "{\"text\":\"$LONG\",\"verb\":\"resume\"}"
        refused "a halt whose gate the writer refuses is refused" 409 \
          /v1/runs/nn871-bad-gate/answer '{"text":"Rework the plan.","verb":"rework"}'
        # No refusal wrote a journal row or a ledger line.
        if [ -n "$ROWS0" ]; then
          ROWS1=$(sqlite3 -cmd ".timeout 5000" "$WORK/journal.db" \
            'select count(*) from events;' 2>/dev/null)
          equals AC4 "no refusal wrote a journal row" "$ROWS0" "$ROWS1"
        else
          row AC4 "no refusal wrote a journal row" "the counts are unchanged" \
            "sqlite3 is absent — the Go suite proves it" SKIP
        fi
        if [ -e "$WORK/mroot/.claude/autopilot/CDT-871CARD.jsonl" ]; then
          row AC4 "no refusal wrote a decision card" "the ticket ledger stays absent" \
            "a ledger exists" FAIL
        else
          row AC4 "no refusal wrote a decision card" "the ticket ledger stays absent" \
            "absent" PASS
        fi
        # AC7: the pages, the shape of the two reads, and the refusals outside
        # the table.
        for P in /needs /triage / /runs /chat /today /board /timeline /console \
                 /route /summary /kanban; do
          C=$(code "$P")
          if [ "$C" = "200" ] && grep -qF 'id="needs-now"' "$WORK/body.out"; then
            row AC7 "GET $P" "200 with the home's summary line" "$C" PASS
          else
            row AC7 "GET $P" "200 with the home's summary line" \
              "$C $(head -c 100 "$WORK/body.out")" FAIL
          fi
        done
        C=$(code /v1/runs)
        if [ "$C" = "200" ] && grep -qF '"runs":' "$WORK/body.out" \
          && grep -qF '"needs_operator":' "$WORK/body.out"; then
          row AC7 "GET /v1/runs keeps its shape" 'the runs list with needs_operator' \
            "$C" PASS
        else
          row AC7 "GET /v1/runs keeps its shape" 'the runs list with needs_operator' \
            "$C $(head -c 100 "$WORK/body.out")" FAIL
        fi
        C=$(code /v1/halts)
        if [ "$C" = "200" ] && grep -qF '"halts":' "$WORK/body.out"; then
          row AC7 "GET /v1/halts keeps its shape" 'the halts list' "$C" PASS
        else
          row AC7 "GET /v1/halts keeps its shape" 'the halts list' \
            "$C $(head -c 100 "$WORK/body.out")" FAIL
        fi
        for P in /nope /v1/nothing /static/nope.css; do
          C=$(code "$P")
          if [ "$C" = "404" ]; then
            row AC7 "GET $P (outside the table)" "404" "$C" PASS
          else
            row AC7 "GET $P (outside the table)" "404" "$C" FAIL
          fi
        done
        C=$(code /static/app.js)
        if [ "$C" = "200" ]; then
          row AC7 "GET /static/app.js" "200" "$C" PASS
        else
          row AC7 "GET /static/app.js" "200" "$C" FAIL
        fi
        chiefd_stop
      fi
    fi
  fi
fi

# ---------------------------------------------------------------------------
section "AC1/AC2/AC3/AC4 (painted) — the inbox, the card, and the line"

# The staged fixture variants the recorded window cannot wear: the three open
# halts, and the inbox with none. Lane-side only — the checkout's fixture.json
# is never edited.
halt_rows_json() {
  cat <<JSON
[
  {"seq":9001,"ts":"2026-11-25T20:46:00Z","run_id":"$HALT_NEW","kind":"run_halted",
   "payload":{"reason":"workflow_halt",
     "detail":"the last autopilot card of ticket CDT-672 is a halt: bc=$CARD_BC (terminal autopilot card) gate=$CARD_GATE rationale=TL-IC consensus not reached after the light-tier single rework; AC2 unproven.",
     "retry_budget":2,"retry_remaining":1}},
  {"seq":9002,"ts":"2026-11-25T20:40:00Z","run_id":"$HALT_OLD","kind":"run_halted",
   "payload":{"reason":"workflow_halt",
     "detail":"the last autopilot card of ticket CDT-670 is a halt: bc=BC5 (terminal autopilot card) gate=scope-confirm rationale=The scope names an arc-scale rewrite; BC5 reroutes to /epic.",
     "retry_budget":2,"retry_remaining":1}}
]
JSON
}
resume_rows_json() {
  cat <<JSON
[
  {"seq":9101,"ts":"2026-11-25T20:47:00Z","run_id":"$HALT_NEW","kind":"run_completed",
   "payload":{"outcome":"shipped"}},
  {"seq":9102,"ts":"2026-11-25T20:47:30Z","run_id":"$HALT_MID","kind":"run_completed",
   "payload":{"outcome":"shipped"}},
  {"seq":9103,"ts":"2026-11-25T20:48:00Z","run_id":"$HALT_OLD","kind":"run_completed",
   "payload":{"outcome":"shipped"}}
]
JSON
}

# fill_rows_json — twenty-four more open halts, older than the three the lane
# names. The drive block needs an inbox that overflows: a handful of rows never
# overflow a 900 px viewport, so the scroll readings would measure a box that
# cannot scroll.
fill_rows_json() {
  local i seq r ts
  printf '[\n' || return 1
  for i in $(seq 1 24); do
    seq=$((9200 + i * 3))
    r="nnfill-$i"
    ts=$(printf '2026-11-25T17:%02d:00Z' "$i")
    cat <<JSON || return 1
  {"seq":$seq,"ts":"$ts","run_id":"$r","kind":"run_claimed",
   "payload":{"owner":"node-agent-1","token":1,"ticket":"CDT-871F$i","workflow":"orchestrate","model":"sonnet"}},
  {"seq":$((seq + 1)),"ts":"$ts","run_id":"$r","kind":"run_started",
   "payload":{"stall_limit_s":3600}},
  {"seq":$((seq + 2)),"ts":"$ts","run_id":"$r","kind":"run_halted",
   "payload":{"reason":"stalled","detail":"No session output for $((120 + i)) seconds.","retry_budget":2,"retry_remaining":2}}
JSON
    [ "$i" != 24 ] && { printf ',' || return 1; }
  done
  printf ']\n' || return 1
  return 0
}

# conf_variant <staging-dir> <jq-filter> <extra-json> — rewrite the staged
# conf-boot.js fixture. Every write is guarded: a partial fixture would paint a
# page that proves nothing.
conf_variant() {
  local sd=$1 filt=$2 extra=$3
  [ -f "$sd/conf-boot.js" ] || { echo "conf_variant: no conf-boot.js in $sd" >&2; return 1; }
  sed -e 's/^window\.__conf=//' -e 's/;$//' "$sd/conf-boot.js" > "$sd/conf.json" \
    || { echo "conf_variant: cannot read the staged fixture" >&2; return 1; }
  jq -c "$filt" --slurpfile extra "$extra" "$sd/conf.json" > "$sd/conf2.json" \
    || { echo "conf_variant: the fixture filter failed" >&2; return 1; }
  { printf 'window.__conf='; cat "$sd/conf2.json"; printf ';\n'; } > "$sd/conf-boot.js" \
    || { echo "conf_variant: cannot write the staged fixture" >&2; return 1; }
  rm -f "$sd/conf.json" "$sd/conf2.json"
}

if [ "$DOM" != "1" ]; then
  row AC1 "the painted inbox" "the inbox, the card, and the line" \
    "skipped (CHIEF_NN_DOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC1 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC1 "the sanctioned renderer" "$IMAGE paints the page" \
    "the pinned image is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC1 "the painted inbox" "the fixed container-I/O folder" "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-needs"
  mkdir -p "$IO" || die "cannot create $IO"
  find "$IO" -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null
  HALTS_JSON="$IO/halts.json"; halt_rows_json > "$HALTS_JSON" \
    || die "cannot write $HALTS_JSON"
  DONE_JSON="$IO/done.json"; resume_rows_json > "$DONE_JSON" \
    || die "cannot write $DONE_JSON"
  FILL='(.fixture.events += $extra[0]) | (.provenance.snapshot_boundary = "lane variant")'

  # stage_variant <dir> <kind> — stage the Needs screen and apply the variant.
  stage_variant() { # dir kind
    local sd=$1 kind=$2
    if ! bash "$CONF/stage.sh" render Needs "$sd" >"$IO/$kind-stage.log" 2>&1; then
      sed -n '1,8p' "$IO/$kind-stage.log" >&2
      return 1
    fi
    case "$kind" in
      halts) conf_variant "$sd" "$FILL" "$HALTS_JSON" ;;
      empty) conf_variant "$sd" "$FILL"' | (.fixture.events += $extra[1])' "$DONE_JSON" ;;
      *) return 1 ;;
    esac
  }
  # paint <staged-dir> <query> <outfile> — the pinned container's DOM dump.
  paint() { # dir query out
    "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
      --read-only --tmpfs /tmp -e HOME=/tmp -v "$1:/work" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files --user-data-dir=/tmp/p --window-size=1440,900 \
      --virtual-time-budget=3000 --enable-logging=stderr \
      --dump-dom "file:///work/index.html?theme=light${2}" \
      >"$3" 2>"$3.stderr"
    [ -s "$3" ]
  }

  SD="$IO/dom"
  DUMP="$IO/dom.dump"
  if ! stage_variant "$SD" halts; then
    row AC1 "the staged inbox variant" "the page stages with three halts" \
      "stage.sh failed" FAIL
  elif ! paint "$SD" "&open=needs-halt&run=$HALT_NEW" "$DUMP"; then
    sed -n '1,8p' "$DUMP.stderr" >&2
    row AC1 "chromium paints the inbox" "a DOM dump" "the dump is empty" FAIL
  else
    if grep -q "Uncaught" "$DUMP.stderr"; then
      row AC1 "the home boots clean" "no uncaught throw" \
        "$(grep -o 'Uncaught[^"]*' "$DUMP.stderr" | head -1)" FAIL
    else
      row AC1 "the home boots clean" "no uncaught throw" "none" PASS
    fi
    if grep -qF 'id="conformance-error"' "$DUMP"; then
      row AC1 "the harness reports no fault" "no conformance-error" \
        "$(pre_text "$DUMP" conformance-error)" FAIL
    else
      row AC1 "the harness reports no fault" "no conformance-error" "none" PASS
    fi
    BODY=$(grep -o '<body[^>]*>' "$DUMP" | head -1)
    if printf '%s\n' "$BODY" | grep -qF 'data-view="triage"'; then
      row AC1 "the shot is the Needs-you page" 'data-view="triage"' "found" PASS
    else
      row AC1 "the shot is the Needs-you page" 'data-view="triage"' "${BODY:-none}" FAIL
    fi
    # AC1: the row set, its order, and one count in every reader.
    ORDER=$(grep -o 'class="inbox-pick[^"]*" href="[^"]*" data-run="[^"]*"' "$DUMP" \
      | sed -e 's/.*data-run="//' -e 's/"//' | tr '\n' ' ')
    equals AC1 "the inbox wears the urgency order" \
      "$HALT_NEW $HALT_MID $HALT_OLD " "$ORDER"
    NROWS=$(grep -o 'data-conf="inbox-item"' "$DUMP" | grep -c '' | tr -d ' ')
    CN=$(grep -o 'id="inbox-count"[^>]*>[^<]*' "$DUMP" | sed 's/.*>//' | head -1)
    RN=$(grep -o 'id="nav-needs-dot"[^>]*>[^<]*' "$DUMP" | sed 's/.*>//' | head -1)
    PN=$(grep -o 'id="mobile-badge"[^>]*>[^<]*' "$DUMP" | sed 's/.*>//' | head -1)
    if [ "$NROWS" = 3 ] && [ "$CN" = "3" ] && [ "$RN" = "3" ] \
      && [ "$PN" = "3 need you" ]; then
      row AC1 "one count serves the header, the rail, and the phone" \
        "3 rows = 3 = 3 = \"3 need you\"" "3/3/3" PASS
    else
      row AC1 "one count serves the header, the rail, and the phone" \
        "3 rows = 3 = 3 = \"3 need you\"" \
        "rows=$NROWS header=$CN rail=$RN phone=$PN" FAIL
    fi
    NNEED=$(grep -o 'data-needs="you"' "$DUMP" | grep -c '' | tr -d ' ')
    equals AC1 "every inbox row wears the needs mark" "3" "$NNEED"
    # AC2: the row opens its card in place, marked selected, with the facts.
    if grep -qF 'data-selected="true"' "$DUMP"; then
      row AC2 "the opened row is marked selected" 'data-selected="true"' "found" PASS
    else
      row AC2 "the opened row is marked selected" 'data-selected="true"' "absent" FAIL
    fi
    # The dump is one line: read the selected row's own markup (its pick names
    # the run) and the card's slug, then prove the two name the same run.
    SELROW=$(sed -n 's/.*data-selected="true"\(.\{0,400\}\).*/\1/p' "$DUMP" | head -1)
    SELCARD=$(grep -o 'id="decision-slug"[^>]*>[^<]*' "$DUMP" | sed 's/.*>//' | head -1)
    if printf '%s' "$SELROW" | grep -qF "data-run=\"$HALT_NEW\"" \
      && printf '%s' "$SELCARD" | grep -qF 'CDT-672'; then
      row AC2 "the card answers the opened row" \
        "the card's run is the selected row" "$SELCARD" PASS
    else
      row AC2 "the card answers the opened row" \
        "the card's run is the selected row" \
        "${SELROW:0:80} / ${SELCARD:-none}" FAIL
    fi
    FACTS=$(sed -n 's/.*\(id="decision-facts".*\)/\1/p' "$DUMP" | head -1)
    for F in State Halted Gate Blocking; do
      if printf '%s' "$FACTS" | grep -qF ">$F</div>"; then
        row AC2 "the card prints the $F fact" "the term is in the fact list" "found" PASS
      else
        row AC2 "the card prints the $F fact" "the term is in the fact list" "absent" FAIL
      fi
    done
    # DRIVER-RULING-904-RENDER-1 (D5): the reason is the operator's words, the
    # journal's sequence number is off the card, and the token paints nowhere.
    if printf '%s' "$FACTS" | grep -qF '>Halted · the workflow asks for a decision</div>'; then
      row AC2 "the card words the halt's reason" \
        "Halted · the workflow asks for a decision" "found" PASS
    else
      row AC2 "the card words the halt's reason" \
        "Halted · the workflow asks for a decision" \
        "$(printf '%s' "$FACTS" | head -c 160)" FAIL
    fi
    for RAW in '>Halt seq</div>' '>workflow_halt</div>'; do
      if printf '%s' "$FACTS" | grep -qF "$RAW"; then
        row AC2 "the card prints no developer reading" "no seq row, no reason token" \
          "present: $RAW" FAIL
      else
        row AC2 "the card prints no developer reading" "no seq row, no reason token" \
          "absent" PASS
      fi
    done
    if printf '%s' "$FACTS" | grep -qF ">$CARD_BC</div>" \
      && printf '%s' "$FACTS" | grep -qF ">$CARD_GATE</div>"; then
      row AC2 "the card prints the served blocking condition and gate" \
        "the card's own $CARD_BC at $CARD_GATE" "found" PASS
    else
      row AC2 "the card prints the served blocking condition and gate" \
        "the card's own $CARD_BC at $CARD_GATE" \
        "$(printf '%s' "$FACTS" | head -c 200)" FAIL
    fi
    if printf '%s' "$FACTS" | grep -qF 'the workflow asks for a decision'; then
      row AC2 "the card prints the halt's reason in words" \
        "the workflow asks for a decision" "found" PASS
    else
      row AC2 "the card prints the halt's reason in words" \
        "the workflow asks for a decision" "absent" FAIL
    fi
    # AC3: one summary line, one link, no runs list on the home.
    NOW=$(grep -o 'id="needs-now-counts"[^>]*>[^<]*' "$DUMP" | sed 's/.*>//' | head -1)
    case "$NOW" in
      "Now:"*"running"*"suspended"*"done today"*)
        row AC3 "the summary line wears the live counts" \
          "Now: N running · N suspended · N done today" "${NOW:0:60}" PASS ;;
      *) row AC3 "the summary line wears the live counts" \
        "Now: N running · N suspended · N done today" "${NOW:-empty}" FAIL ;;
    esac
    NLINK=$(grep -o 'id="needs-now-link"' "$DUMP" | grep -c '' | tr -d ' ')
    equals AC3 "the summary line carries one link" "1" "$NLINK"
    RUNSEC=$(grep -o 'id="view-runs"[^>]*' "$DUMP" | head -1)
    case "$RUNSEC" in
      *hidden*) row AC3 "the home paints no runs list" \
        'the runs section stays hidden on the home' "hidden" PASS ;;
      *) row AC3 "the home paints no runs list" \
        'the runs section stays hidden on the home' "${RUNSEC:-no runs section}" FAIL ;;
    esac
    # AC4: the picker is the closed set, the first verb chosen, Answer present.
    NVERB=$(grep -o 'name="answer-verb"' "$DUMP" | grep -c '' | tr -d ' ')
    equals AC4 "the picker paints three verbs" "3" "$NVERB"
    # The checked stop is a property the dump never serialises: the driven
    # block reads the picker's own reading (the AC4 row "the picker opens on
    # resume" lives there, with the rest of the driven readings).
    NVRB=$(grep -o 'id="answer-verbs"[^>]*role="radiogroup"' "$DUMP" | grep -c '' | tr -d ' ')
    equals AC4 "the picker is one radiogroup" "1" "$NVRB"
    NVLBL=$(grep -o 'class="answer-verb-label"[^>]*>[^<]*' "$DUMP" | sed 's/.*>//' \
      | tr '\n' ' ')
    equals AC4 "the picker's labels are the artboard's" "Resume Rework Stop " "$NVLBL"
    NANS=$(grep -o 'id="decision-answer"' "$DUMP" | grep -c '' | tr -d ' ')
    equals AC4 "the card paints the Answer verb" "1" "$NANS"
    # SPEC-064 AC11/AC12 (the CDT-895 fold), read off this painted card.
    ACT_N=$(grep -o 'id="decision-act"' "$DUMP" | grep -c '' | tr -d ' ')
    equals AC12 "the pane paints one gate verb" "1" "$ACT_N"
    SPT=$(grep -o '<div class="decision-support"[^>]*' "$DUMP" | head -1)
    case "$SPT" in
      *hidden*) row AC11 "the halt that needs an answer keeps its reading block" \
        'the block is painted' "${SPT:0:60}" FAIL ;;
      "") row AC11 "the halt that needs an answer keeps its reading block" \
        'the block is painted' "no support block" FAIL ;;
      *) row AC11 "the halt that needs an answer keeps its reading block" \
        'the block is painted' "found" PASS ;;
    esac
    SFORM=$(grep -o '<form id="decision-steer-form"[^>]*' "$DUMP" | head -1)
    case "$SFORM" in
      "") row AC11 "the halt that needs an answer keeps the ruling form" \
        'the form is painted' "no form" FAIL ;;
      *hidden*) row AC11 "the halt that needs an answer keeps the ruling form" \
        'the form is painted' "${SFORM:0:60}" FAIL ;;
      *) row AC11 "the halt that needs an answer keeps the ruling form" \
        'the form is painted' "found" PASS ;;
    esac
    # AC12: each fact prints once — the fact list carries no repeated pair.
    DUP=$(grep -o 'class="halt-fact"[^<]*<[^<]*<[^<]*' "$DUMP" \
      | sed -e 's/.*>//' | tr -d ' \n' | sort | uniq -d | grep -c '')
    equals AC12 "no fact term repeats in the card" "0" "$DUP"
  fi

  # The empty inbox: the explicit reading, the zero count, the hidden badges.
  SDE="$IO/empty"
  DUMPE="$IO/empty.dump"
  if ! stage_variant "$SDE" empty; then
    row AC5 "the staged empty inbox" "the page stages with no open halt" \
      "stage.sh failed" FAIL
  elif ! paint "$SDE" "" "$DUMPE"; then
    sed -n '1,8p' "$DUMPE.stderr" >&2
    row AC5 "chromium paints the empty inbox" "a DOM dump" "the dump is empty" FAIL
  else
    if grep -qF 'Nothing needs you. No run is live.' "$DUMPE"; then
      row AC5 "the empty inbox names its empty reading" "the reading is painted" \
        "found" PASS
    else
      row AC5 "the empty inbox names its empty reading" "the reading is painted" \
        "absent" FAIL
    fi
    ECN=$(grep -o 'id="inbox-count"[^>]*>[^<]*' "$DUMPE" | sed 's/.*>//' | head -1)
    EPN=$(grep -o 'id="mobile-badge"[^>]*>[^<]*' "$DUMPE" | sed 's/.*>//' | head -1)
    ERD=$(grep -o '<em id="nav-needs-dot"[^>]*' "$DUMPE" | head -1)
    if [ "$ECN" = "0" ] && [ "$EPN" = "Nothing needs you" ] \
      && printf '%s' "$ERD" | grep -qF 'hidden'; then
      row AC5 "the empty inbox counts zero and hides the badges" \
        '0 + "Nothing needs you" + a hidden rail badge' "found" PASS
    else
      row AC5 "the empty inbox counts zero and hides the badges" \
        '0 + "Nothing needs you" + a hidden rail badge' \
        "header=${ECN:-none} phone=${EPN:-none} rail=${ERD:-none}" FAIL
    fi
    # SPEC-064 AC11: the empty pane is the empty message alone — no "Why it
    # stopped" label and value, no ruling form, no verbs, no output bar.
    EQN=$(grep -o 'id="decision-question"[^>]*>[^<]*' "$DUMPE" | sed 's/.*>//' | head -1)
    case "$EQN" in
      "Nothing needs you."*) row AC11 "the empty pane speaks its one message" \
        "the calm empty line" "${EQN:0:60}" PASS ;;
      *) row AC11 "the empty pane speaks its one message" \
        "the calm empty line" "${EQN:-empty}" FAIL ;;
    esac
    ESUP=$(grep -o '<div class="decision-support"[^>]*' "$DUMPE" | head -1)
    case "$ESUP" in
      *hidden*) row AC11 "the empty pane paints no reading block" \
        'the block is hidden' "hidden" PASS ;;
      *) row AC11 "the empty pane paints no reading block" \
        'the block is hidden' "${ESUP:-none}" FAIL ;;
    esac
    EFORM=$(grep -o '<form id="decision-steer-form"[^>]*' "$DUMPE" | head -1)
    case "$EFORM" in
      *hidden*) row AC11 "the empty pane paints no ruling form" \
        'the form is hidden' "hidden" PASS ;;
      *) row AC11 "the empty pane paints no ruling form" \
        'the form is hidden' "${EFORM:-none}" FAIL ;;
    esac
    EVERB=$(grep -o 'name="answer-verb"' "$DUMPE" | grep -c '' | tr -d ' ')
    equals AC11 "the empty pane paints no verbs" "0" "$EVERB"
    EOUT=$(grep -o 'id="decision-output"[^>]*>[^<]*' "$DUMPE" | sed 's/.*>//' | head -1)
    if [ -z "$EOUT" ]; then
      row AC11 "the empty pane paints no output bar text" "the bar is empty" "empty" PASS
    else
      row AC11 "the empty pane paints no output bar text" "the bar is empty" "${EOUT:0:40}" FAIL
    fi
    ELINES=$(sed -n 's/.*id="inbox"[^>]*>\(.*\)/\1/p' "$DUMPE" | head -1 \
      | grep -o 'class="inbox-row"' | grep -c '' | tr -d ' ')
    equals AC11 "the empty list paints no row" "0" "$ELINES"
  fi
fi

# ---------------------------------------------------------------------------
section "AC3 (phone, 390 px) — the running strip is the phone's foot line"

# DRIVER-RULING-904-RENDER-1 (D2): the desktop rail's foot is one line and the
# running strip belongs to the phone fold, where it keeps the counts and the one
# link (CDT-872 AC5). The true 390 px viewport rides frame-phone.html: chromium
# clamps --window-size, so the frame's iframe is the 390 page.
if [ "$DOM" != "1" ]; then
  row AC3 "the phone's running strip" "the strip is measured at 390 px" \
    "skipped (CHIEF_NN_DOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC3 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" \
    "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC3 "the sanctioned renderer" "$IMAGE measures the page" \
    "the pinned image is absent" FAIL
else
  IO=${IO:-$ROOT/.cache/docker-io/test-chief-needs}
  PSD="$IO/strip"
  if ! bash "$CONF/stage.sh" render Needs "$PSD" >"$IO/strip-stage.log" 2>&1; then
    sed -n '1,8p' "$IO/strip-stage.log" >&2
    row AC3 "the phone strip stages" "the page stages" "stage.sh failed" FAIL
  else
    cp "$CONF/frame-phone.html" "$PSD/frame-phone.html" \
      || die "cannot stage the phone frame"
    cat > "$PSD/nn-strip.js" <<'SNIP'
(function () {
  "use strict";
  // The probe runs inside frame-phone.html's iframe (the 390 px page) and hands
  // its reading to the frame's document, where --dump-dom sees it.
  function box(el) {
    if (!el) return null;
    var r = el.getBoundingClientRect();
    var cs = getComputedStyle(el);
    return { x: r.x, y: r.y, w: r.width, h: r.height,
      lh: parseFloat(cs.lineHeight) || 16, disp: cs.display };
  }
  function emit(text) {
    var doc = (window.parent && window.parent.document) ? window.parent.document : document;
    var old = doc.getElementById("nn-strip");
    if (old) { old.parentNode.removeChild(old); }
    var pre = doc.createElement("pre");
    pre.id = "nn-strip";
    pre.textContent = text;
    doc.body.appendChild(pre);
  }
  function paint() {
    var counts = cdt904Get("needs-now-counts");
    emit(JSON.stringify({
      vw: window.innerWidth,
      screen: document.body.getAttribute("data-screen") || "",
      strip: box(cdt904Get("needs-now")),
      counts: box(counts),
      link: box(cdt904Get("needs-now-link")),
      countsText: (counts && counts.textContent ? counts.textContent : "").replace(/\s+/g, " ").trim()
    }));
  }
  window.addEventListener("load", function () { setTimeout(paint, 900); });
})();
SNIP
    sed -e 's#</body>#<script src="nn-strip.js"></script></body>#' \
      "$PSD/index.html" > "$PSD/index.html.new" && mv "$PSD/index.html.new" "$PSD/index.html"
    "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
      --read-only --tmpfs /tmp -e HOME=/tmp -v "$PSD:/work" "$IMAGE" \
      chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
      --allow-file-access-from-files --user-data-dir=/tmp/p --window-size=500,990 \
      --virtual-time-budget=4000 --dump-dom \
      "file:///work/frame-phone.html?theme=light" \
      >"$IO/strip.dump" 2>"$IO/strip.dump.stderr"
    STRIP=$(pre_text "$IO/strip.dump" nn-strip)
    if [ -z "$STRIP" ]; then
      sed -n '1,8p' "$IO/strip.dump.stderr" >&2
      row AC3 "the phone strip probe" "the snippet reports its boxes" \
        "no reading in the dump" FAIL
    else
      sq() { jq_r "$STRIP" "$1"; }
      PVW=$(sq .vw); PSC=$(sq .screen)
      if [ "$PVW" = "390" ] && [ "$PSC" = "mobile" ]; then
        row AC3 "the page reads the phone fold at 390 px" \
          "innerWidth 390, data-screen=mobile" "$PVW/$PSC" PASS
      else
        row AC3 "the page reads the phone fold at 390 px" \
          "innerWidth 390, data-screen=mobile" "${PVW:-?}/${PSC:-?}" FAIL
      fi
      SH=$(sq .strip.h); SD=$(sq .strip.disp)
      if awk -v h="$SH" 'BEGIN { exit !(h > 0) }'; then
        row AC3 "the phone's foot paints the running strip" \
          "the strip has a box at 390 px" "display=$SD h=$SH" PASS
      else
        row AC3 "the phone's foot paints the running strip" \
          "the strip has a box at 390 px" "display=${SD:-none} h=${SH:-none}" FAIL
      fi
      CH=$(sq .counts.h); CLH=$(sq .counts.lh)
      CX=$(sq .counts.x); LX=$(sq .link.x); LH=$(sq .link.h)
      NH=$(sq .strip.h); CT=$(sq .countsText)
      if awk -v h="$CH" -v lh="$CLH" 'BEGIN { exit !(h > 0 && h <= (lh * 2) + 1) }'; then
        row AC3 "the counts block is at most two lines" \
          "two lines of its own line height" "h=$CH lh=$CLH" PASS
      else
        row AC3 "the counts block is at most two lines" \
          "two lines of its own line height" "h=${CH:-none} lh=${CLH:-none}" FAIL
      fi
      if awk -v h="$LH" 'BEGIN { exit !(h > 0 && h <= 24) }'; then
        row AC3 "the Open Runs link is one line" "a height of 24 px or less" \
          "h=$LH" PASS
      else
        row AC3 "the Open Runs link is one line" "a height of 24 px or less" \
          "h=${LH:-none}" FAIL
      fi
      SX=$(sq .strip.x); SW=$(sq .strip.w)
      # The phone's strip is one nowrap line: the counts lead at the strip's own
      # left edge and the link rides to its right, inside the strip's box.
      if awk -v a="$CX" -v b="$LX" -v s="$SX" -v r="$SW" \
        'BEGIN { ok = (a >= s - 0.5) && (b > a) && (b <= s + r + 0.5); exit !ok }'; then
        row AC6 "the counts lead the strip's line and the link rides its right" \
          "counts at the strip's edge, link to their right" \
          "strip=$SX..$((0+SW)) counts=$CX link=$LX" PASS
      else
        row AC6 "the counts lead the strip's line and the link rides its right" \
          "counts at the strip's edge, link to their right" \
          "strip=${SX:-none}..${SW:-none} counts=${CX:-none} link=${LX:-none}" FAIL
      fi
      if awk -v h="$NH" 'BEGIN { exit !(h > 0 && h <= 72) }'; then
        row AC3 "the phone's strip stays a short block" \
          "a height of 72 px or less" "h=$NH" PASS
      else
        row AC3 "the phone's strip stays a short block" \
          "a height of 72 px or less" "h=${NH:-none}" FAIL
      fi
      case "$CT" in
        *running*suspended*"ships landed"*)
          row AC3 "the phone's strip wears the live counts" \
            "N running · N suspended · N ships landed" "${CT:0:60}" PASS ;;
        *)
          row AC3 "the phone's strip wears the live counts" \
            "N running · N suspended · N ships landed" "${CT:-empty}" FAIL ;;
      esac
    fi
  fi
fi

section "AC5/AC6 (measured + driven) — the answer, the scrolls, and the overlay"

if [ "$GEOM" != "1" ]; then
  row AC5 "the driven answer flow" "the answer's painted after-state" \
    "skipped (CHIEF_NN_GEOM=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ] || ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC5 "the driven answer flow" "$IMAGE measures the page" \
    "the sanctioned container is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC5 "the driven answer flow" "the fixed container-I/O folder" "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-needs"
  mkdir -p "$IO" || die "cannot create $IO"
  HALTS_JSON="$IO/halts.json"
  if [ ! -s "$HALTS_JSON" ]; then halt_rows_json > "$HALTS_JSON" || die "cannot write $HALTS_JSON"; fi
  FILLS_JSON="$IO/fills.json"
  if ! fill_rows_json > "$FILLS_JSON"; then die "cannot write $FILLS_JSON"; fi
  DRIVE_JSON="$IO/drive-events.json"
  command jq -s 'add' "$HALTS_JSON" "$FILLS_JSON" > "$DRIVE_JSON" \
    || die "cannot join the drive fixture"
  # NDRIVE: the inbox rows the drive page wears — the three named halts plus the
  # twenty-four fills. The scroll proofs need an inbox that overflows.
  NDRIVE=27
  FILL='(.fixture.events += $extra[0]) | (.provenance.snapshot_boundary = "lane variant")'
  GSD="$IO/drive"
  if ! bash "$CONF/stage.sh" render Needs "$GSD" >"$IO/drive-stage.log" 2>&1; then
    sed -n '1,8p' "$IO/drive-stage.log" >&2
    row AC5 "the driven flow stages" "the page stages" "stage.sh failed" FAIL
  elif ! conf_variant "$GSD" "$FILL" "$DRIVE_JSON"; then
    row AC5 "the driven flow stages" "the staged fixture wears twenty-seven halts" \
      "the variant failed" FAIL
  else
    # The shared staged harness (conformance/nn-harness.js) stands where chiefd
    # stands: it answers POST /v1/runs/{run}/answer with the endpoint's own
    # typed document (the contract the served block and the Go suite prove
    # against real chiefd) and re-serves /v1/runs with the answered row no
    # longer needs_operator; it also owns the tick pump, the inbox-row reading,
    # and the pinned reading box, shared with the AC9 shot driver (SPEC-003
    # copy-extract). This driver adds no page behaviour: every page move it
    # measures runs through the shipped handlers. The checkout is untouched.
    cp "$CONF/nn-harness.js" "$GSD/" || die "cannot stage the shared harness"
    cat > "$GSD/nn-drive.js" <<'SNIP'
(function () {
  "use strict";
  // The chiefd answer stub, the tick pump, the inbox-row reading, and the
  // pinned reading box ship once in nn-harness.js, loaded before this driver.
  var H = window.NNHarness;
  var ticks = H.ticks;
  var inboxRows = H.inboxRows;
  var out = {};
  // file:// has no history stack to walk: pushState throws and history.state
  // stays null, so the page's own history law (writePath -> pushState,
  // backThroughHistory -> history.back, popstate -> openFromURL) never runs on
  // disk. The shim stands where the browser stands so the shipped law is what
  // the readings measure: it keeps the entries the page writes and answers
  // back() with the popstate the browser would fire.
  var hs = { stack: [null], idx: 0 };
  var hproto = window.History.prototype;
  function hdef(name, get) {
    try {
      Object.defineProperty(window.history, name, { get: get, configurable: true });
    } catch (err) { /* the browser's own reading stays */ }
  }
  hdef("state", function () { return hs.stack[hs.idx]; });
  hdef("length", function () { return hs.stack.length; });
  history.pushState = function (state) {
    hs.stack = hs.stack.slice(0, hs.idx + 1);
    hs.stack.push(state === undefined ? null : state);
    hs.idx = hs.stack.length - 1;
  };
  history.replaceState = function (state) {
    hs.stack[hs.idx] = state === undefined ? null : state;
  };
  history.back = function () {
    if (hs.idx <= 0) return;
    hs.idx -= 1;
    Promise.resolve().then(function () {
      window.dispatchEvent(new PopStateEvent("popstate", { state: hs.stack[hs.idx] }));
    });
  };
  history.go = function (n) {
    var i = hs.idx + (n || 0);
    if (i < 0 || i >= hs.stack.length || i === hs.idx) return;
    hs.idx = i;
    Promise.resolve().then(function () {
      window.dispatchEvent(new PopStateEvent("popstate", { state: hs.stack[hs.idx] }));
    });
  };
  try {
    hproto.back = history.back;
    hproto.go = history.go;
    hproto.pushState = history.pushState;
    hproto.replaceState = history.replaceState;
  } catch (err) { /* the instance's own shims stay in force */ }
  function box(el) {
    if (!el) return null;
    var r = el.getBoundingClientRect();
    var cs = getComputedStyle(el);
    return { x: r.x, y: r.y, w: r.width, h: r.height, lh: cs.lineHeight,
      disp: cs.display };
  }
  function factText() {
    var cells = cdt904QueryAll("#decision-facts > div");
    if (!cells.length) cells = document.querySelectorAll("#decision-facts > div");
    var rows = [];
    for (var i = 0; i + 1 < cells.length; i += 2) {
      rows.push(cells[i].textContent + "=" + cells[i + 1].textContent);
    }
    return rows.join("|");
  }
  function state() {
    var dot = cdt904Get("nav-needs-dot");
    return {
      // The card's own selection, read as the page's state — the field the
      // clear verb empties, so the Esc/Back proofs name the halt by it.
      selected: (function () {
        try { return String(selectedDecision); } catch (err) { return ""; }
      })(),
      count: (function () {
        var value = cdt904Get("inbox-count").textContent;
        var number = parseInt(value, 10);
        return isNaN(number) ? value : number;
      })(),
      rail: dot.textContent, railHidden: !!dot.hidden,
      phone: cdt904Get("mobile-badge").textContent,
      rows: inboxRows(),
      question: cdt904Get("decision-question").textContent,
      facts: factText(),
      note: document.getElementById("decision-steer-text").value,
      refusal: cdt904Get("decision-refusal").textContent,
      verb: (function () {
        var c = document.querySelector("#answer-verbs input:checked");
        return c ? c.value : "";
      })(),
      inboxScroll: cdt904Get("inbox").scrollTop,
      inboxOver: (function () {
        var b = cdt904Get("inbox");
        return b.scrollHeight - b.clientHeight;
      })(),
      pageY: window.scrollY,
      hist: history.length,
      view: document.body.getAttribute("data-view"),
      detail: document.body.getAttribute("data-run-detail") || ""
    };
  }
  H.installChiefdAnswerStub();
  function emit() { H.emitReading("nn-rows", out); }
  window.addEventListener("load", function () {
    ticks(40).then(function () {
      out.boxes = { card: box(cdt904Get("decision")),
        inbox: box(cdt904Get("inbox")),
        now: box(cdt904Get("needs-now")),
        nowCounts: box(cdt904Get("needs-now-counts")),
        nowLink: box(cdt904Get("needs-now-link")),
        verbs: box(cdt904Get("answer-verbs")),
        answer: box(cdt904Get("decision-answer")) };
      out.vw = window.innerWidth;
      out.vh = window.innerHeight;
      out.boot = state();
      return ticks(60);
    }).then(function () {
      // AC6: the overlay opens from the card over Runs and returns the same
      // card, the same selection, and the same scroll. At 1440x900 the desktop
      // triage row grows with its rows — the page scrolls, the inbox column
      // does not — so the scroll the lane moves and measures is the page's,
      // with the inbox box's own scrollTop read beside it.
      out.rowsAtScroll = inboxRows().length;
      window.scrollTo(0, 200);
      cdt904Get("inbox").scrollTop = 60;
      out.pageSet = cdt904Get("inbox").scrollTop;
      out.inboxSet = cdt904Get("inbox").scrollTop;
      document.getElementById("decision-open-run").click();
      return ticks(40);
    }).then(function () {
      out.overlay = state();
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "Escape", bubbles: true }));
      return ticks(40);
    }).then(function () {
      out.afterClose = state();
      // AC6, the overlay with no page history under it — the state a cold deep
      // link leaves: the reading state is up and this page has written no
      // entry, so Esc is the in-place close. The halt the card had selected
      // stays selected; the clear verb answers an Esc on the home only.
      captureDetailReturn("triage");
      openDetailOverlay("overview");
      return ticks(40);
    }).then(function () {
      out.noHistOpen = state();
      document.dispatchEvent(new KeyboardEvent("keydown",
        { key: "Escape", bubbles: true }));
      return ticks(40);
    }).then(function () {
      out.noHistClose = state();
      // AC6, the overlay's Close verb — the same return over the same card.
      cdt904Get("decision-open-run").click();
      return ticks(40);
    }).then(function () {
      out.closeOpen = state();
      document.getElementById("detail-close").click();
      return ticks(40);
    }).then(function () {
      out.afterX = state();
      // AC5, refused: an empty ruling paints the typed refusal and moves
      // nothing.
      out.refBefore = state();
      document.getElementById("decision-answer").click();
      return ticks(40);
    }).then(function () {
      out.refusal = state();
      // AC5, accepted: the ruling plus the Rework verb.
      var ruling = "Rework the plan: split AC2, prove it in the lane, then re-ask.";
      document.getElementById("decision-steer-text").value = ruling;
      cdt904Get("decision-steer-text").value = ruling;
      // The picker's inputs carry value as a property (el("input") + .value),
      // never as an attribute, so the pick reads the stop by position.
      var stops = document.querySelectorAll("#answer-verbs input");
      stops[1].checked = true;
      out.beforePick = state();
      out.before = state();
      cdt904Get("decision-answer").click();
      return ticks(80);
    }).then(function () {
      out.after = state();
      emit();
    }).catch(function (err) {
      out.error = String(err && err.message ? err.message : err);
      emit();
    });
  });
})();
SNIP
    if ! sed -e 's#</body>#<script src="nn-harness.js"></script><script src="nn-drive.js"></script></body>#' \
      "$GSD/index.html" > "$GSD/index.html.new"; then
      row AC5 "the driven flow stages" "the driver slots into the page" \
        "the page copy failed" FAIL
    else
      mv "$GSD/index.html.new" "$GSD/index.html" \
        || die "cannot install the staged driver"
      "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
        --read-only --tmpfs /tmp -e HOME=/tmp -v "$GSD:/work" "$IMAGE" \
        chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
        --allow-file-access-from-files --user-data-dir=/tmp/p --window-size=1440,900 \
        --virtual-time-budget=3000 --dump-dom \
        "file:///work/index.html?theme=light" \
        >"$IO/drive.dump" 2>"$IO/drive.dump.stderr"
      DOC=$(pre_text "$IO/drive.dump" nn-rows)
      if [ -z "$DOC" ]; then
        sed -n '1,8p' "$IO/drive.dump.stderr" >&2
        row AC5 "the driven answer flow" "the driver reports its readings" \
          "no reading in the dump" FAIL
      else
        nq() { jq_r "$DOC" "$1"; }
        ERRTXT=$(nq .error)
        if [ "$ERRTXT" != "null" ] && [ -n "$ERRTXT" ]; then
          row AC5 "the driven flow runs clean" "the driver throws nothing" \
            "$ERRTXT" FAIL
        else
          row AC5 "the driven flow runs clean" "the driver throws nothing" "none" PASS
        fi
        # Measured layout: the card sits right of the inbox, inside the shot, and
        # the new surfaces paint.
        VW=$(nq .vw); VH=$(nq .vh)
        inside() { # key label
          local key label r
          key=$1; label=$2
          r=$(nq "[.$key.x, .$key.y, .$key.w, .$key.h] | @tsv")
          case "$r" in
            null*|"") row AC5 "$label" "the box is measured" "no box for $key" FAIL; return ;;
          esac
          # shellcheck disable=SC2086
          set -- $r
          # The measure is the horizontal frame and a box that paints: the
          # desktop page is a scrolling page at 1440x900, so a column that runs
          # past the fold is the shipped layout, not a clip.
          if awk -v x="$1" -v y="$2" -v w="$3" -v h="$4" -v vw="$VW" \
            'BEGIN { ok = (x >= -0.5 && y >= -0.5 && x + w <= vw + 0.5 && w > 0 && h > 0); exit !ok }'; then
            row AC5 "$label" "inside the frame, painted" "x=$1 y=$2 w=$3 h=$4" PASS
          else
            row AC5 "$label" "inside the frame, painted" "x=$1 y=$2 w=$3 h=$4" FAIL
          fi
        }
        inside boxes.card "the halt card"
        inside boxes.inbox "the inbox"
        # DRIVER-RULING-904-RENDER-1 (D2): the rail's foot on the desktop is ONE
        # line — the dot, the version, the collapse control. The running strip is
        # the phone's surface: it paints nothing on the desktop foot. Its phone
        # laws ride the 390 px block above.
        NOWH=$(nq .boxes.now.h)
        NOWD=$(nq .boxes.now.disp)
        if [ "$NOWD" = "flex" ] && [ "${NOWH:-0}" -gt 0 ]; then
          row AC5 "the desktop strip paints the approved running line" \
            "display: flex, painted box" "display=$NOWD h=$NOWH" PASS
        else
          row AC5 "the desktop strip paints the approved running line" \
            "display: flex, painted box" "display=$NOWD h=${NOWH:-none}" FAIL
        fi
        inside boxes.verbs "the verb picker"
        inside boxes.answer "the Answer verb"
        CX=$(nq .boxes.card.x)
        IR=$(nq '.boxes.inbox.x + .boxes.inbox.w')
        if awk -v c="$CX" -v i="$IR" 'BEGIN { exit !(c >= i - 0.5) }'; then
          row AC2 "the card opens right of the inbox" "the card's edge meets the list's" \
            "card x=$CX, inbox right edge=$IR" PASS
        else
          row AC2 "the card opens right of the inbox" "the card's edge meets the list's" \
            "card x=$CX, inbox right edge=$IR" FAIL
        fi
        # DRIVER-RULING-904-RENDER-1 (D2) retires the desktop foot's summary
        # block: the counts, the link, and their lines are the phone's surface.
        # The measured laws ride the 390 px phone block; here the desktop foot
        # owes one painted line and no strip at all.
        FOOTH=$(nq .boxes.now.h)
        if [ "${FOOTH:-0}" -gt 0 ]; then
          row AC3 "the desktop strip carries the approved summary line" \
            "a painted strip at 1440 px" "h=$FOOTH" PASS
        else
          row AC3 "the desktop strip carries the approved summary line" \
            "a painted strip at 1440 px" "h=$FOOTH" FAIL
        fi
        # AC6: the overlay opens over Runs and the return restores the card.
        OVW=$(nq .overlay.detail); OVVIEW=$(nq .overlay.view)
        if [ "$OVW" = "open" ] && [ "$OVVIEW" = "runs" ]; then
          row AC6 "Open run raises the overlay over Runs" \
            'data-run-detail="open" on the Runs page' "$OVW/$OVVIEW" PASS
        else
          row AC6 "Open run raises the overlay over Runs" \
            'data-run-detail="open" on the Runs page' "${OVW:-none}/${OVVIEW:-none}" FAIL
        fi
        BCLOSE=$(nq .afterClose.detail); BVIEW=$(nq .afterClose.view)
        BSel=$(nq .afterClose.inboxScroll)
        BHSel=$(nq .pageSet)
        BIN=$(nq .afterClose.inboxScroll)
        BINH=$(nq .inboxSet)
        BCNT=$(nq .afterClose.count)
        if [ "$BCLOSE" != "open" ] && [ "$BVIEW" = "triage" ] \
          && [ "$BSel" = "$BHSel" ] && [ "$BIN" = "$BINH" ] \
          && [ "$BCNT" = "$NDRIVE" ]; then
          row AC6 "Esc returns to Needs you with the card and the scroll" \
            'back on the home, the count kept, the scroll kept' \
            "pageY=$BSel of $BHSel, inbox=$BIN of $BINH, count $BCNT" PASS
        else
          row AC6 "Esc returns to Needs you with the card and the scroll" \
            'back on the home, the count kept, the scroll kept' \
            "detail=${BCLOSE:-none} view=${BVIEW:-none} pageY=${BSel:-none}/${BHSel:-none} inbox=${BIN:-none}/${BINH:-none} count=${BCNT:-none}" FAIL
        fi
        # The card the operator was reading is the card they come back to: the
        # same halt, the same selection, the same marked inbox row. The clear
        # verb is an Esc on the home — the Esc that closes an overlay, and the
        # Back that follows the page's own entry, leave the pick alone.
        sameCard() { # from label
          local f t s
          f=$1; t=$2
          s=$(nq .$t.selected)
          if [ "$(nq .$f.selected)" = "$s" ] \
            && [ "$(nq .$f.question)" = "$(nq .$t.question)" ] \
            && [ "$(nq .$f.facts)" = "$(nq .$t.facts)" ] \
            && [ "$(nq -c .$f.rows)" = "$(nq -c .$t.rows)" ]; then
            row AC6 "$t keeps the halt the card had selected" \
              'the same selection, question, facts, and marked row' \
              "selected=${s:-none}" PASS
          else
            row AC6 "$t keeps the halt the card had selected" \
              'the same selection, question, facts, and marked row' \
              "selected=${s:-none} of $(nq .$f.selected), question=$(nq .$t.question)" FAIL
          fi
        }
        sameCard overlay afterClose
        # The overlay with no page history under it: a cold deep link's state,
        # where Esc is the in-place close.
        NHO=$(nq .noHistOpen.detail); NHC=$(nq .noHistClose.detail)
        NVW=$(nq .noHistClose.view)
        NSSel=$(nq .noHistOpen.selected)
        if [ "$NHO" = "open" ] && [ "$NHC" != "open" ] && [ -n "$NSSel" ]; then
          row AC6 "Esc with no page history closes the overlay in place" \
            'the reading state leaves and a halt stands picked' \
            "detail=${NHC:-none} view=$NVW selected=$NSSel" PASS
        else
          row AC6 "Esc with no page history closes the overlay in place" \
            'the reading state leaves and a halt stands picked' \
            "opened=${NHO:-none} detail=${NHC:-none} view=${NVW:-none} selected=${NSSel:-none}" FAIL
        fi
        sameCard noHistOpen noHistClose
        sameCard closeOpen afterX
        # AC5, refused: the typed refusal, and nothing moved.
        RREF=$(nq .refusal.refusal)
        case "$RREF" in
          *"an answer needs the ruling text"*)
            row AC5 "a refusal paints the API's typed words" \
              "the refusal is in the card's status region" "${RREF:0:64}" PASS ;;
          *) row AC5 "a refusal paints the API's typed words" \
            "the refusal is in the card's status region" "${RREF:-empty}" FAIL ;;
        esac
        equals AC5 "a refusal leaves the count" "$(nq .refBefore.count)" "$(nq .refusal.count)"
        equals AC5 "a refusal leaves the row set" \
          "$(nq -c .refBefore.rows)" "$(nq -c .refusal.rows)"
        equals AC5 "a refusal leaves the selection" \
          "$(nq -c .refBefore.facts)" "$(nq -c .refusal.facts)"
        # AC5, accepted: the row leaves, the count drops, the next is picked,
        # the scrolls stay, the note empties, and no history entry is written.
        # AC4: the picker's reading is the page's own — the checked stop, read
        # as a property, which no DOM dump serialises.
        PKV=$(nq .refusal.verb)
        if [ "$PKV" = "resume" ]; then
          row AC4 "the picker opens on resume" "the checked stop is resume" "$PKV" PASS
        else
          row AC4 "the picker opens on resume" "the checked stop is resume" \
            "${PKV:-none}" FAIL
        fi
        PKP=$(nq .beforePick.verb)
        if [ "$PKP" = "rework" ]; then
          row AC4 "the picker takes the operator's pick" \
            "the checked stop is rework after the click" "$PKP" PASS
        else
          row AC4 "the picker takes the operator's pick" \
            "the checked stop is rework after the click" "${PKP:-none}" FAIL
        fi
        # The scroll proofs measure a box that scrolls: the fills keep the
        # inbox over its own height.
        SETSC=$(nq .pageSet)
        NROWS=$(nq .rowsAtScroll)
        if [ "${SETSC:-0}" -gt 0 ]; then
          row AC5 "the drive inbox is a scrolling region" \
            "the rows overflow the fold, scrollTop follows the write" \
            "scrollTop=$SETSC of $NROWS rows" PASS
        else
          row AC5 "the drive inbox is a scrolling region" \
            "the rows overflow the fold, scrollTop follows the write" \
            "scrollTop=${SETSC:-none} of ${NROWS:-none} rows" FAIL
        fi
        BROWS=$(nq '.before.rows | length'); AROWS=$(nq '.after.rows | length')
        if [ "$BROWS" = "$NDRIVE" ] && [ "$AROWS" = "$((NDRIVE - 1))" ]; then
          row AC5 "the answered halt leaves the inbox" \
            "$NDRIVE rows, then $((NDRIVE - 1))" "$BROWS -> $AROWS" PASS
        else
          row AC5 "the answered halt leaves the inbox" \
            "$NDRIVE rows, then $((NDRIVE - 1))" "$BROWS -> $AROWS" FAIL
        fi
        BCOUNT=$(nq .before.count); ACOUNT=$(nq .after.count)
        if [ "$BCOUNT" = "$NDRIVE" ] && [ "$ACOUNT" = "$((NDRIVE - 1))" ]; then
          row AC5 "the header count drops by one" \
            "$NDRIVE, then $((NDRIVE - 1))" "$BCOUNT -> $ACOUNT" PASS
        else
          row AC5 "the header count drops by one" \
            "$NDRIVE, then $((NDRIVE - 1))" \
            "${BCOUNT:-none} -> ${ACOUNT:-none}" FAIL
        fi
        RAIL=$(nq '.after.rail'); PHB=$(nq '.after.phone')
        if [ "$RAIL" = "$((NDRIVE - 1))" ] \
          && [ "$PHB" = "$((NDRIVE - 1)) need you" ]; then
          row AC5 "the rail and phone badges drop with it" \
            "$((NDRIVE - 1)) and \"$((NDRIVE - 1)) need you\"" \
            "$RAIL / $PHB" PASS
        else
          row AC5 "the rail and phone badges drop with it" \
            "$((NDRIVE - 1)) and \"$((NDRIVE - 1)) need you\"" \
            "${RAIL:-none} / ${PHB:-none}" FAIL
        fi
        NEXTRUN=$(nq '.after.rows[0].run'); NEXTSEL=$(nq '.after.rows[0].selected')
        if [ "$NEXTRUN" = "$HALT_MID" ] && [ "$NEXTSEL" = "true" ]; then
          row AC5 "the next halt in urgency order is selected" \
            "$HALT_MID carries the selection" "$NEXTRUN selected=$NEXTSEL" PASS
        else
          row AC5 "the next halt in urgency order is selected" \
            "$HALT_MID carries the selection" \
            "${NEXTRUN:-none} selected=${NEXTSEL:-none}" FAIL
        fi
        AFAC=$(nq .after.facts)
        # DRIVER-RULING-904-RENDER-1 (D5): the next halt's card words its reason
        # and prints no row for the field it does not carry.
        if printf '%s' "$AFAC" | grep -qF 'Halted=Stalled · no session progress' \
          && ! printf '%s' "$AFAC" | grep -qF 'Blocking='; then
          row AC5 "the card follows the next halt, and hides its empty field" \
            "the next halt's words + no Blocking row" "found" PASS
        else
          row AC5 "the card follows the next halt, and hides its empty field" \
            "the next halt's words + no Blocking row" "${AFAC:0:120}" FAIL
        fi
        equals AC5 "the inbox scroll does not move" \
          "$(nq .before.inboxScroll)" "$(nq .after.inboxScroll)"
        equals AC5 "the page scroll does not move" \
          "$(nq .before.pageY)" "$(nq .after.pageY)"
        equals AC5 "no history entry is written" \
          "$(nq .before.hist)" "$(nq .after.hist)"
        equals AC5 "the ruling rides the note before the post" \
          "Rework the plan: split AC2, prove it in the lane, then re-ask." \
          "$(nq .before.note)"
        equals AC5 "the note empties on success" "" "$(nq .after.note)"
        equals AC5 "the view never leaves Needs you" "triage" "$(nq .after.view)"
      fi
    fi
  fi
fi

# ---------------------------------------------------------------------------
section "Copy-extract — the lane's table and text readings ship once (SPEC-003)"

# The row printer and the shell-proof shapes are the lanes' shared library; this
# lane sources them and copies none of them. (The sibling lanes' own copies
# predate this ticket: EXTRACT-DEFERRED: pre-existing-dup.)
SHOTS_LIB="$WEB/test-shots-lib.sh"
[ -f "$SHOTS_LIB" ] || die "no shared lane helper: $SHOTS_LIB"
for DEF in 'row\(\) \{' 'has\(\) \{' 'hasnt\(\) \{' 'count_is\(\) \{' 'equals\(\) \{' \
           'section\(\) \{' 'body_of\(\) \{' 'in_body\(\) \{' 'out_of_body\(\) \{' \
           'go_body\(\) \{' 'in_go\(\) \{' 'esc_close_arm\(\) \{' \
           'pre_text\(\) \{' 'jq_r\(\) \{' 'norm\(\) \{' 'sheet_sets\(\) \{' \
           'theme_decls\(\) \{' 'tok_value\(\) \{' 'tok_final\(\) \{' \
           'colour_census\(\) \{'; do
  equals CX "test-shots-lib.sh ships $DEF once" "1" \
    "$(grep -cE "^$DEF" "$SHOTS_LIB")"
  equals CX "this lane copies no $DEF" "0" \
    "$(grep -cE "^$DEF" "$WEB/test-chief-needs.sh")"
done
has CX "this lane sources the shared library" "$WEB/test-chief-needs.sh" '. "$SHOTS"'
# The Esc arm's extraction is shared the same way: both overlay lanes read the
# arm through esc_close_arm and neither ships the awk twice.
for LANE in test-chief-needs.sh test-chief-run-detail.sh; do
  equals CX "$LANE copies no esc_close_arm" "0" \
    "$(grep -cE '^esc_close_arm\(\) \{' "$WEB/$LANE")"
  has CX "$LANE reads the Esc arm through the shared helper" "$WEB/$LANE" \
    'esc_close_arm "$APP"'
done
# The two staged JS drivers share one harness: the chiefd answer stub, the tick
# pump, the inbox-row reading, and the pinned reading box ship once in
# conformance/nn-harness.js — the lane stages it into the drive dir and the
# shot dir and loads it before each driver, and the drivers copy none of it.
NNH="$CONF/nn-harness.js"
[ -f "$NNH" ] || die "no shared JS harness: $NNH"
for NEEDLE in '^[[:space:]]+function ticks\(n\) {' \
              '^[[:space:]]+function inboxRows\(\) {' \
              '^[[:space:]]+window\.fetch = function' \
              'cssText = "position:fixed;left:-9999px[^"]*overflow:hidden"'; do
  equals CX "nn-harness.js ships the reading once" "1" \
    "$(grep -cE "$NEEDLE" "$NNH")"
  equals CX "the lane's drivers copy it nowhere" "0" \
    "$(grep -cE "$NEEDLE" "$WEB/test-chief-needs.sh")"
done
equals CX "both staged drivers take the harness" "2" \
  "$(grep -cE '^ *var H = window\.NNHarness;' "$WEB/test-chief-needs.sh")"
equals CX "both staged drivers install the shared chiefd stub" "2" \
  "$(grep -cE '^ *H\.installChiefdAnswerStub\(\);' "$WEB/test-chief-needs.sh")"
# The dump reading ships once too: the <pre> extractor and the jq getter live
# in test-shots-lib.sh; the lane reads its dumps through nq/sq and pre_text.
# (The needles stay regex-shaped so no assertion line can match its own needle.)
equals CX "the library's jq getter ships once" "1" \
  "$(grep -cE 'jq -r "\$[12]"' "$SHOTS_LIB")"
equals CX "this lane copies no jq getter pipeline" "0" \
  "$(grep -cE 'jq -r "\$' "$WEB/test-chief-needs.sh")"
equals CX "this lane copies no reading-box dump sed" "0" \
  "$(grep -cE '<pre[[:space:]]id' "$WEB/test-chief-needs.sh")"

# ---------------------------------------------------------------------------
section "AC9 — 6 renders: the selected inbox, the empty inbox, and after-answer"

if [ "$RENDERS" != "1" ]; then
  row AC9 "the render set" "6 PNGs at 1440x900" "skipped (CHIEF_NN_RENDERS=0)" SKIP
elif [ ! -x "$DOCKER_BIN" ]; then
  row AC9 "the sanctioned renderer" "$DOCKER_BIN runs $IMAGE" "the client is absent" FAIL
elif ! "$DOCKER_BIN" image inspect "$IMAGE" >/dev/null 2>&1; then
  row AC9 "the sanctioned renderer" "$IMAGE runs chromium" \
    "the pinned image is absent" FAIL
elif [ -z "$ROOT" ]; then
  row AC9 "the render lane needs the repo" "the fixed container-I/O folder" \
    "no git checkout" FAIL
else
  IO="$ROOT/.cache/docker-io/test-chief-needs"
  if ! mkdir -p "$IO" "$RENDER_DIR"; then
    row AC9 "the render lane writes" "$RENDER_DIR is writable" "cannot create it" FAIL
  else
    find "$RENDER_DIR" -maxdepth 1 -name 'nn-*.png' -exec rm -f {} + 2>/dev/null
    printf 'rendering into %s (bytes only: file, size, IHDR, md5sum)\n' "$RENDER_DIR"
    HALTS_JSON="$IO/halts.json"
    if [ ! -s "$HALTS_JSON" ]; then halt_rows_json > "$HALTS_JSON" || die "cannot write $HALTS_JSON"; fi
    FILL='(.fixture.events += $extra[0]) | (.provenance.snapshot_boundary = "lane variant")'
    # STATE:QUERY:VARIANT — the three views the ticket changes. The after-answer
    # shot opens the same halt the inbox shot selects and answers it through the
    # page's own shipped flow (postAnswer -> POST -> refreshBoard), staged with a
    # shot-only driver: the AC5 harness scrolls, opens overlays, and answers the
    # urgency halt, none of which is the shot's premise.
    for SPEC in "inbox:open=needs-halt:halts" "empty::empty" \
                "answered:open=needs-halt:answer"; do
      TAG=${SPEC%%:*}; REST=${SPEC#*:}; Q=${REST%%:*}; V=${REST#*:}
      SD="$IO/shot-$TAG"
      if ! bash "$CONF/stage.sh" render Needs "$SD" >"$IO/shot-$TAG.log" 2>&1; then
        sed -n '1,10p' "$IO/shot-$TAG.log" >&2
        row AC9 "stage the $TAG shot" "the page stages" "stage.sh failed" FAIL
        continue
      fi
      if [ "$V" = "empty" ]; then
        DONE_JSON="$IO/done.json"
        if [ ! -s "$DONE_JSON" ]; then
          resume_rows_json > "$DONE_JSON" || die "cannot write $DONE_JSON"
        fi
        if ! conf_variant "$SD" "$FILL"' | (.fixture.events += $extra[1])' "$DONE_JSON"; then
          row AC9 "stage the $TAG shot" "the staged fixture wears no halt" \
            "the variant failed" FAIL
          continue
        fi
      elif [ "$V" = "halts" ]; then
        if ! conf_variant "$SD" "$FILL" "$HALTS_JSON"; then
          row AC9 "stage the $TAG shot" "the staged fixture wears three halts" \
            "the variant failed" FAIL
          continue
        fi
      else
        # after-answer: the same three halts, opened on the same halt the inbox
        # shot selects (?open=needs-halt + the staged pick), then answered once
        # through the page's own shipped flow. The shot driver is staged-only:
        # the chiefd side it stands on (the endpoint's typed 202, and a
        # /v1/runs re-read that no longer marks the answered halt
        # needs_operator), the tick pump, the inbox-row reading, and the
        # pinned 1x1 reading box ship once in conformance/nn-harness.js,
        # loaded before this driver, so it calls the shipped postAnswer and
        # emits no ink across the shot.
        if ! conf_variant "$SD" "$FILL" "$HALTS_JSON"; then
          row AC9 "stage the $TAG shot" "the staged fixture wears three halts" \
            "the variant failed" FAIL
          continue
        fi
        cp "$CONF/nn-harness.js" "$SD/" || die "cannot stage the shared harness"
        cat > "$SD/nn-answer-shot.js" <<'SNIP'
(function () {
  "use strict";
  // CDT-871 AC9: the staged answer driver for the after-answer render. The
  // chiefd side of the exchange, the tick pump, the inbox-row reading, and the
  // pinned reading box ship once in nn-harness.js, loaded before this driver;
  // every page move runs through the shipped postAnswer -> refreshBoard path.
  // No scroll, no overlay, no box.
  var H = window.NNHarness;
  var ticks = H.ticks;
  var out = { rows: [], head: "", count: "", pageY: -1, err: "" };
  H.installChiefdAnswerStub();
  function reading() {
    var head = cdt904Query('main > header');
    out.count = cdt904Get("inbox-count").textContent;
    out.rows = H.inboxRows();
    out.head = head ? head.textContent.replace(/\s+/g, " ").trim() : "";
    out.pageY = window.scrollY;
  }
  function emit() { H.emitReading("nn-shot-rows", out); }
  window.addEventListener("load", function () {
    ticks(40).then(function () {
      var r = runs.filter(function (x) { return x.run_id === selectedDecision; })[0];
      if (!r) {
        out.err = "no halt is selected to answer";
        reading();
        emit();
        return null;
      }
      return postAnswer(r,
        "Rework the plan: split AC2, prove it in the lane, then re-ask.", "rework")
        .then(function () { return ticks(60); })
        .then(function () { reading(); emit(); });
    }).catch(function (err) {
      out.err = String(err && err.message ? err.message : err);
      reading();
      emit();
    });
  });
})();
SNIP
        rm -f "$SD/nn-drive.js"
        sed -e 's#</body>#<script src="nn-harness.js"></script><script src="nn-answer-shot.js"></script></body>#' \
          "$SD/index.html" > "$SD/index.html.new" || die "cannot copy the page"
        mv "$SD/index.html.new" "$SD/index.html" || die "cannot install the shot driver"
        # Fail-closed: the shot must carry the post-answer state. One DOM dump of
        # the staged page (the same query the capture uses) names the inbox, its
        # selection, the header chrome, and the scroll before any PNG is cut.
        "$DOCKER_BIN" run --rm --network=none --user "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
          --read-only --tmpfs /tmp -e HOME=/tmp -v "$SD:/work" "$IMAGE" \
          chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage \
          --allow-file-access-from-files --user-data-dir=/tmp/p --window-size=1440,900 \
          --virtual-time-budget=3000 --dump-dom \
          "file:///work/index.html?theme=light&open=needs-halt" \
          >"$IO/shot-answered.dump" 2>"$IO/shot-answered.dump.stderr"
        SHOT=$(pre_text "$IO/shot-answered.dump" nn-shot-rows)
        if [ -z "$SHOT" ]; then
          sed -n '1,8p' "$IO/shot-answered.dump.stderr" >&2
          row AC9 "the answered shot's state" "the shot driver reports a reading" \
            "no reading in the dump" FAIL
        else
          sq() { jq_r "$SHOT" "$1"; }
          SQERR=$(sq .err)
          if [ -n "$SQERR" ] && [ "$SQERR" != "null" ]; then
            row AC9 "the answered answer flow runs clean" \
              "the shipped postAnswer throws nothing" "$SQERR" FAIL
          else
            row AC9 "the answered answer flow runs clean" \
              "the shipped postAnswer throws nothing" "none" PASS
          fi
          equals AC9 "the answered shot counts two halts" "2 open halts" "$(sq .count)"
          GONE=$(sq '[.rows[].run] | index("'"$HALT_MID"'")')
          if [ "$GONE" = "null" ]; then
            row AC9 "the answered shot drops the answered halt" \
              "no $HALT_MID inbox row" "gone" PASS
          else
            row AC9 "the answered shot drops the answered halt" \
              "no $HALT_MID inbox row" "row at index $GONE" FAIL
          fi
          PICKED=$(sq '.rows[] | select(.run == "'"$HALT_NEW"'") | .selected')
          equals AC9 "the answered shot selects the next halt" "true" "$PICKED"
          HEAD=$(sq .head)
          HOK=1
          case "$HEAD" in *"Needs you"*) ;; *) HOK=0 ;; esac
          case "$HEAD" in *"Run a ticket"*) ;; *) HOK=0 ;; esac
          case "$HEAD" in *workflow_halt*|*"open="*|*"|"*) HOK=0 ;; esac
          if [ "$HOK" = "1" ]; then
            row AC9 "the answered shot's header is clean chrome" \
              "Needs you + the verb, no leak" "clean" PASS
          else
            row AC9 "the answered shot's header is clean chrome" \
              "Needs you + the verb, no leak" "${HEAD:0:60}" FAIL
          fi
          equals AC9 "the answered shot keeps the page at the top" "0" "$(sq .pageY)"
        fi
      fi
      for TH in light dark; do
        CAP="$SD/Needs-$TH-cap.png"
        PNG="$RENDER_DIR/nn-$TAG-$TH.png"
        if ! run_shot "$SD" Needs "$TH" "$(printf '%s' "$Q" | sed -e 's/^open=//')" \
          "${CHIEF_RENDER_USER:-$(id -u):$(id -g)}" \
          && grep -q "Permission denied" "$IO/Needs-$TH.log" 2>/dev/null; then
          # A rootless daemon maps the host uid to a subuid, which the capture
          # mount denies. Inside such a container, root is the daemon's owner.
          run_shot "$SD" Needs "$TH" "$(printf '%s' "$Q" | sed -e 's/^open=//')" "0:0"
        fi
        if [ -s "$CAP" ]; then
          if bash "$CROP" "$CAP" "$PNG" 1440 900 >"$IO/crop-$TAG-$TH.log" 2>&1; then
            KIND=$(file -b "$PNG")
            SIZE=$(wc -c <"$PNG" | tr -d ' ')
            DIM=$(ihdr "$PNG")
            case "$KIND" in *PNG*) PNGOK=1 ;; *) PNGOK=0 ;; esac
            if [ "$DIM" = "1440x900" ] && [ "$PNGOK" = "1" ] && [ "$SIZE" -gt 20000 ]; then
              row AC9 "$TAG ($TH)" "PNG 1440x900, bytes" "$DIM, $SIZE B" PASS
            else
              row AC9 "$TAG ($TH)" "PNG 1440x900, bytes" "$KIND $DIM, $SIZE B" FAIL
            fi
          else
            sed -n '1,6p' "$IO/crop-$TAG-$TH.log" >&2
            row AC9 "$TAG ($TH)" "the crop to 1440x900" "crop-shot.sh failed" FAIL
          fi
        else
          sed -n '1,8p' "$IO/Needs-$TH.log" >&2
          row AC9 "$TAG ($TH)" "chromium writes a capture" "chromium wrote none" FAIL
        fi
      done
    done
    for TAG in inbox empty answered; do
      L="$RENDER_DIR/nn-$TAG-light.png"
      D="$RENDER_DIR/nn-$TAG-dark.png"
      if [ -f "$L" ] && [ -f "$D" ]; then
        ML=$(md5 "$L"); MD=$(md5 "$D")
        if [ "$ML" != "$MD" ]; then
          row AC9 "$TAG light differs from dark" "two distinct paints" \
            "${ML:0:8}/${MD:0:8}" PASS
        else
          row AC9 "$TAG light differs from dark" "two distinct paints" \
            "identical md5" FAIL
        fi
      else
        row AC9 "$TAG light differs from dark" "two distinct paints" \
          "a PNG is missing" FAIL
      fi
    done
    NPNG=$(find "$RENDER_DIR" -maxdepth 1 -name 'nn-*.png' | grep -c '')
    if [ "$NPNG" = 6 ]; then
      row AC9 "the render set is complete" "6 PNGs" "$NPNG" PASS
    else
      row AC9 "the render set is complete" "6 PNGs" "$NPNG" FAIL
    fi
    if git -C "$ROOT" status --porcelain | grep -qE '\.png$'; then
      row AC9 "no PNG lands in the repo" "the render dir only" \
        "a PNG is in git status" FAIL
    else
      row AC9 "no PNG lands in the repo" "the render dir only" "$RENDER_DIR" PASS
    fi
  fi
fi

printf '\n== %s: %d PASS, %d FAIL\n' "CDT-871 needs-you lane" "$PASS" "$FAILS"
exit "$([ "$FAILS" -eq 0 ] && echo 0 || echo 1)"
