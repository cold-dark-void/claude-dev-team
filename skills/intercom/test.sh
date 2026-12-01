#!/usr/bin/env bash
# test.sh — hermetic suite for the intercom skill (SPEC-038). No network:
# curl is a PATH shim that records argv, consumes the -K - stdin config, and
# answers from fixture JSON (tests/lib/hermetic.sh conventions; fixture JSON
# under fixtures/ uses sentinel-style fake tokens only).
#
# Covers the AC subsets SPEC-038 routes here: AC1, AC2, AC3, AC4, AC5, AC6,
# AC7, AC8, AC9, AC10, AC11, AC17 (CLI side), AC20, AC21, AC23, AC25.
# Poller-cycle ACs (AC12-AC16, AC18, AC19, AC22) live in test-poller.sh.
# CDT-509 AC3/AC6/AC10/AC12 live here; loop+compose+keepalive static
# live in test-daemon.sh. CDT-527 ir_docker_available / identity / setup
# gate / --start-daemon live here (start-daemon.sh CLI in test-daemon.sh).
# State is hermetic: INTERCOM_STATE_ROOT and HOME live under one mktemp
# root and the repo working tree must stay untouched (AC23). Suites never
# docker-pull or docker-run a real image.
set -u

HERE=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
PLUGIN_ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)

for _t in jq curl flock; do
  command -v "$_t" >/dev/null 2>&1 || {
    echo "SKIP: $_t missing — intercom requires bash/jq/curl/flock (SPEC-038 AC21/AC22)"
    exit 77
  }
done

# shellcheck source=../../tests/lib/hermetic.sh
. "$PLUGIN_ROOT/tests/lib/hermetic.sh"

INTERCOM="$HERE/intercom.sh"
COMMON="$HERE/common.sh"
POLLER="$HERE/poller.sh"
WATCH="$HERE/watch.sh"
SETUP="$HERE/setup-telegram.sh"
SETUP_MD="$PLUGIN_ROOT/skills/setup/SKILL.md"
FIXTURES="$HERE/fixtures"
TEST_TOKEN="123456789:TEST-TOKEN-NOT-REAL"
SENTINEL="123456789:TEST-SENTINEL-TOKEN"

hermetic_init

PASS=0
FAIL=0
ok()  { PASS=$((PASS + 1)); echo "PASS: $1"; }
bad() { FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

# ---- hermetic curl shim + state root (shared scaffolding: test-lib.sh) --------

EMPTY_BIN="$HERMETIC_ROOT/empty-bin"
mkdir -p "$EMPTY_BIN"
ln -sf "$(command -v dirname)" "$EMPTY_BIN/dirname"
# shellcheck source=test-lib.sh
. "$HERE/test-lib.sh"
hermetic_curl_shim
# Pairing/keep-existing before CDT-509 must not see a host docker (CDT-527
# prompts and would invoke start-daemon.sh). SHIM_DIR stays first for curl.
SAFE_BIN=$(nodocker_bin)
export PATH="$SHIM_DIR:$SAFE_BIN"
export TRANSCRIPT_MIRROR_ROOT="$HERMETIC_ROOT/transcript"
mkdir -m 700 -p "$TRANSCRIPT_MIRROR_ROOT"

# ---- suite-local helpers (the shared ones live in test-lib.sh) -----------------

fresh_state() { rm -rf "$STATE_ROOT"; mkdir -m 700 -p "$STATE_ROOT"; }

fresh_case() { # isolated state + response dir per case
  fresh_state
  rm -rf "$RESP_DIR"
  mkdir -p "$RESP_DIR"
}

run_cli_env() { # ENV=VAL SCRIPT ARG... — same via env(1)
  local envs="$1"
  shift
  C_OUT=$(env "$envs" bash "$@" 2>"$ERRF")
  C_RC=$?
  C_ERR=$(cat "$ERRF")
}

# ---- intercom.sh / poller.sh refuse to be sourced ------------------------------

out=$(bash -c '. "'"$INTERCOM"'"' 2>&1)
rc=$?
if [ "$rc" -eq 1 ] && printf '%s' "$out" | grep -q 'subprocess CLI'; then
  ok "intercom.sh refuses to be sourced (rc 1 + message)"
else
  bad "intercom.sh source guard: rc=$rc out=$out"
fi

out=$(bash -c '. "'"$POLLER"'"' 2>&1)
rc=$?
if printf '%s' "$out" | grep -q 'subprocess CLI'; then
  ok "poller.sh refuses to be sourced"
else
  bad "poller.sh source behavior unexpected: rc=$rc out=$out"
fi

if [ -f "$WATCH" ]; then
  out=$(bash -c '. "'"$WATCH"'"' 2>&1)
  rc=$?
  if [ "$rc" -eq 1 ] && printf '%s' "$out" | grep -q 'subprocess CLI'; then
    ok "watch.sh refuses to be sourced (rc 1 + message)"
  else
    bad "watch.sh source guard: rc=$rc out=$out"
  fi
else
  bad "watch.sh missing (source guard)"
fi

# ---- AC21: bash/jq/curl only; graceful absence ---------------------------------

shebang_ok=1
for f in "$HERE"/*.sh; do
  [ "$(head -n 1 "$f")" = "#!/usr/bin/env bash" ] || { shebang_ok=0; bad "AC21 shebang not env bash: $f"; }
done
[ "$shebang_ok" -eq 1 ] && ok "AC21 every skills/intercom/*.sh starts with #!/usr/bin/env bash"

if [ ! -f "$WATCH" ]; then
  bad "CDT-512-C1 AC1 watch.sh missing from interpreter scan set"
else
  interp_ok=1
  for f in "$HERE"/*.sh; do
    if grep -E '(^|[[:space:]])(python3?|node|ruby|perl)([[:space:]|&;<>]|$)' "$f" >/dev/null; then
      interp_ok=0
      bad "AC1 interpreter invocation in $f"
    fi
  done
  [ "$interp_ok" -eq 1 ] && ok "AC1 no python/node/ruby/perl in skills/intercom/*.sh (incl. watch.sh)"
  if grep -E '\btg_api\b|\bir_token_read\b' "$WATCH" >/dev/null; then
    bad "CDT-512-C1 watch.sh must not call tg_api or ir_token_read"
  else
    ok "CDT-512-C1 watch.sh never calls tg_api / ir_token_read"
  fi
  if grep -E 'while[[:space:]]+(true|:)|sleep[[:space:]]' "$WATCH" >/dev/null; then
    bad "CDT-512-C1 AC1 watch.sh resident loop/sleep"
  else
    ok "CDT-512-C1 AC1 watch.sh is one-shot (no resident while/sleep)"
  fi
fi

out=$(env PATH="$EMPTY_BIN" "$(command -v bash)" "$INTERCOM" ask "hi" 2>&1)
rc=$?
if [ "$rc" -eq 1 ] \
  && printf '%s' "$out" | grep -q 'missing required tool' \
  && printf '%s' "$out" | grep -q 'jq' \
  && printf '%s' "$out" | grep -q 'AC21'; then
  ok "AC21 missing jq: one actionable line, exit 1, no stack trace"
else
  bad "AC21 jq absence: rc=$rc out=$out"
fi

out=$(bash -c 'PATH="'"$EMPTY_BIN"'"; . "'"$COMMON"'"; tg_api getMe' 2>&1)
rc=$?
if [ "$rc" -eq 1 ] && printf '%s' "$out" | grep -q 'missing required tool' && printf '%s' "$out" | grep -q 'curl'; then
  ok "AC21 missing curl: tg_api fails with an actionable line"
else
  bad "AC21 curl absence: rc=$rc out=$out"
fi

# ---- intercom ask (pending questions) ------------------------------------------

fresh_case
seed_token
run_cli "$INTERCOM" ask --sid main "Which staging tag is live?"
qid="$C_OUT"
if [ "$C_RC" -eq 0 ] && case "$qid" in q_*) true ;; *) false ;; esac \
  && [ -f "$STATE_ROOT/spool/main/pending/$qid.json" ]; then
  ok "ask writes pending/<qid>.json and prints the qid"
else
  bad "ask happy path: rc=$C_RC out=[$qid] err=$C_ERR"
fi
pend="$STATE_ROOT/spool/main/pending/$qid.json"
if [ -f "$pend" ] \
  && [ "$(jq -r '.sid' "$pend")" = "main" ] \
  && [ "$(jq -r '.text' "$pend")" = "Which staging tag is live?" ] \
  && [ "$(jq -r '.escalated' "$pend")" = "false" ] \
  && [ "$(jq -r '.escalated_at' "$pend")" = "null" ] \
  && [ "$(jq -r '.asked_at' "$pend")" -gt 0 ]; then
  ok "pending record matches the SPEC-038 shape"
else
  bad "pending record shape: $(cat "$pend" 2>/dev/null)"
fi
[ "$(stat -c %a "$pend" 2>/dev/null)" = "600" ] \
  && ok "pending record written 0600" \
  || bad "pending record mode: $(stat -c %a "$pend" 2>/dev/null)"

# ---- CDT-529 AC4/AC6: route fields from the single creation write ----------------

fresh_case
seed_token
printf '{"general": {"thread_id": 100, "title": "General"}, "main": {"thread_id": 555, "title": "main"}}\n' > "$STATE_ROOT/topics.json"
run_cli "$INTERCOM" ask --sid main "mapped route question"
qid="$C_OUT"
if [ "$C_RC" -eq 0 ] && [ -f "$STATE_ROOT/spool/main/pending/$qid.json" ] \
  && [ "$(jq -r '.route.sid' "$STATE_ROOT/spool/main/pending/$qid.json")" = "main" ] \
  && [ "$(jq -r '.route.thread_id' "$STATE_ROOT/spool/main/pending/$qid.json")" = "555" ]; then
  ok "CDT-529 AC4 ask records route {sid, thread_id} from the topics.json lookup"
else
  bad "CDT-529 AC4 route shape: rc=$C_RC route=$(jq -c '.route' "$STATE_ROOT/spool/main/pending/$qid.json" 2>/dev/null) err=$C_ERR"
fi

fresh_case
seed_token
printf 'not json at all\n' > "$STATE_ROOT/topics.json"
run_cli "$INTERCOM" ask --sid main "lookup fails"
qid="$C_OUT"
if [ "$C_RC" -eq 0 ] && [ -f "$STATE_ROOT/spool/main/pending/$qid.json" ] \
  && [ "$(jq -r '.route.sid' "$STATE_ROOT/spool/main/pending/$qid.json")" = "main" ] \
  && [ "$(jq -r '.route.thread_id' "$STATE_ROOT/spool/main/pending/$qid.json")" = "null" ]; then
  ok "CDT-529 AC6 unreadable topics.json: non-empty route.sid, route.thread_id null"
else
  bad "CDT-529 AC6 lookup failure: rc=$C_RC route=$(jq -c '.route' "$STATE_ROOT/spool/main/pending/$qid.json" 2>/dev/null) err=$C_ERR"
fi

fresh_case
seed_token
run_cli "$INTERCOM" ask --sid main "no topics file"
qid="$C_OUT"
if [ "$C_RC" -eq 0 ] && [ -f "$STATE_ROOT/spool/main/pending/$qid.json" ] \
  && [ "$(jq -r '.route.sid' "$STATE_ROOT/spool/main/pending/$qid.json")" = "main" ] \
  && [ "$(jq -r '.route.thread_id' "$STATE_ROOT/spool/main/pending/$qid.json")" = "null" ]; then
  ok "CDT-529 AC6 absent topics.json: non-empty route.sid, route.thread_id null"
else
  bad "CDT-529 AC6 absent file: rc=$C_RC route=$(jq -c '.route' "$STATE_ROOT/spool/main/pending/$qid.json" 2>/dev/null) err=$C_ERR"
fi

run_cli_env "INTERCOM_SID=env-sid" "$INTERCOM" ask "hello env"
if [ "$C_RC" -eq 0 ] && [ -d "$STATE_ROOT/spool/env-sid/pending" ]; then
  ok "INTERCOM_SID resolves the spool sid"
else
  bad "INTERCOM_SID: rc=$C_RC err=$C_ERR"
fi

run_cli_env "INTERCOM_SID=env-sid" "$INTERCOM" ask --sid cli-sid "hello both"
if [ "$C_RC" -eq 0 ] && [ -d "$STATE_ROOT/spool/cli-sid/pending" ] && [ ! -d "$STATE_ROOT/spool/env-sid2" ]; then
  ok "--sid beats INTERCOM_SID"
else
  bad "--sid precedence: rc=$C_RC err=$C_ERR"
fi

run_cli "$INTERCOM" ask --sid "../evil" "nope"
[ "$C_RC" -eq 2 ] && ok "invalid sid rejected with exit 2" || bad "invalid sid rc=$C_RC"

run_cli "$INTERCOM" ask "no sid anywhere"
[ "$C_RC" -eq 2 ] && ok "unresolvable sid exits 2 with usage" || bad "no-sid rc=$C_RC"

# ---- intercom send (outbox records, AC9 CLI side) -------------------------------

fresh_case
seed_token
run_cli "$INTERCOM" send --sid main "short reply"
if [ "$C_RC" -eq 0 ] && case "$C_OUT" in *spool/main/outbox/*.json) true ;; *) false ;; esac; then
  ok "send writes an outbox record and prints its path"
else
  bad "send short: rc=$C_RC out=[$C_OUT] err=$C_ERR"
fi
rec="$C_OUT"
if [ "$(jq -r '.dir' "$rec")" = "out" ] \
  && [ "$(jq -r '.kind' "$rec")" = "message" ] \
  && [ "$(jq -r '.text' "$rec")" = "short reply" ] \
  && [ "$(jq -r 'has("summary")' "$rec")" = "false" ]; then
  ok "below-threshold record has no summary (one message later, AC9)"
else
  bad "short record shape: $(cat "$rec")"
fi

long_text=""
i=0
while [ "$i" -lt 110 ]; do
  long_text="${long_text}0123456789"
  i=$((i + 1))
done
run_cli "$INTERCOM" send --sid main "$long_text"
rec="$C_OUT"
if [ "$C_RC" -eq 0 ] \
  && [ "$(jq -r '.text | length' "$rec")" -eq 1100 ] \
  && [ "$(jq -r '.summary | length' "$rec")" -eq 280 ]; then
  ok "AC9 long text: summary generated, capped at 280 chars, text intact"
else
  bad "AC9 long single para: rc=$C_RC rec=$rec"
fi

run_cli "$INTERCOM" send --sid main "$(printf 'First paragraph of the longread.\n\n%s' "$long_text")"
rec="$C_OUT"
if [ "$C_RC" -eq 0 ] && [ "$(jq -r '.summary' "$rec")" = "First paragraph of the longread." ]; then
  ok "AC9 generated summary is the first paragraph"
else
  bad "AC9 first-para summary: rc=$C_RC got=[$(jq -r '.summary' "$rec" 2>/dev/null)]"
fi

run_cli "$INTERCOM" send --sid main --summary "hand written" "body text"
rec="$C_OUT"
if [ "$C_RC" -eq 0 ] && [ "$(jq -r '.summary' "$rec")" = "hand written" ]; then
  ok "--summary overrides the generated summary"
else
  bad "--summary override: rc=$C_RC"
fi

printf 'attachment body\n' > "$HERMETIC_ROOT/att.md"
run_cli "$INTERCOM" send --sid main --file "$HERMETIC_ROOT/att.md" "with file"
rec="$C_OUT"
if [ "$C_RC" -eq 0 ] && [ "$(jq -r '.file' "$rec")" = "$HERMETIC_ROOT/att.md" ]; then
  ok "--file lands in the outbox record"
else
  bad "--file record: rc=$C_RC"
fi

run_cli "$INTERCOM" send --sid main --file "$HERMETIC_ROOT/nope.md" "bad file"
[ "$C_RC" -eq 1 ] && ok "--file that does not exist exits 1" || bad "--file missing rc=$C_RC"

printf '{"schema": 1, "members": {}, "concise_threshold": 10}\n' > "$STATE_ROOT/config.json"
run_cli "$INTERCOM" send --sid main "hello brave new world"
rec="$C_OUT"
if [ "$C_RC" -eq 0 ] && [ "$(jq -r '.summary // ""' "$rec")" = "hello brave new world" ]; then
  ok "concise_threshold honored from config.json"
else
  bad "threshold from config: rc=$C_RC rec=$rec"
fi

# ---- intercom away (AC17 CLI side, AC20 persistence) -----------------------------
# CDT-535: `away on` resolves the session sid first (exit 1, no state written,
# when unresolvable) and pins state/away_sid — the tests pass INTERCOM_SID.

fresh_state
run_cli_env "INTERCOM_SID=main" "$INTERCOM" away on
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "away: on" ] && [ -f "$STATE_ROOT/state/away" ]; then
  ok "AC17/AC20 away on writes state/away"
else
  bad "away on: rc=$C_RC out=[$C_OUT] err=$C_ERR"
fi
case "$(cat "$STATE_ROOT/state/away")" in
  ''|*[!0-9]*) bad "AC20 away file does not hold an epoch: $(cat "$STATE_ROOT/state/away")" ;;
  *) ok "AC20 away file holds an epoch audit trail" ;;
esac
run_cli "$INTERCOM" away status
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "away: on" ]; then
  ok "AC20 away status persists across processes"
else
  bad "away status: rc=$C_RC out=[$C_OUT]"
fi
run_cli "$INTERCOM" away off
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "away: off" ] && [ ! -f "$STATE_ROOT/state/away" ]; then
  ok "away off removes state/away"
else
  bad "away off: rc=$C_RC out=[$C_OUT]"
fi
run_cli "$INTERCOM" away bogus
[ "$C_RC" -eq 2 ] && ok "away rejects unknown args with exit 2" || bad "away bogus rc=$C_RC"

# ---- CDT-535: away_sid endpoint (no-sid refusal, pin, keep, ask/send refresh) ----

fresh_case
seed_token
# No resolvable sid: away on exits 1 and writes NO state (CDT-535 AC2).
out=$(env -u INTERCOM_SID -u CLAUDE_SESSION_ID \
  TRANSCRIPT_MIRROR_ROOT="$HERMETIC_ROOT/transcript-none" \
  bash "$INTERCOM" away on 2>"$ERRF"); rc=$?
if [ "$rc" -eq 1 ] && [ ! -f "$STATE_ROOT/state/away" ] \
  && [ ! -f "$STATE_ROOT/state/away_sid" ]; then
  ok "CDT-535 away on without a resolvable sid exits 1 and writes no state"
else
  bad "CDT-535 no-sid: rc=$rc out=[$out] err=$(cat "$ERRF")"
fi

fresh_case
seed_token
run_cli_env "INTERCOM_SID=main" "$INTERCOM" away on
if [ "$C_RC" -eq 0 ] && [ "$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null)" = "main" ] \
  && [ "$(stat -c %a "$STATE_ROOT/state/away_sid" 2>/dev/null)" = "600" ]; then
  ok "CDT-535 away on pins away_sid to the session sid (bare, 0600)"
else
  bad "CDT-535 pin: rc=$C_RC sid=[$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null)] err=$C_ERR"
fi
run_cli "$INTERCOM" away off
if [ "$C_RC" -eq 0 ] && [ ! -f "$STATE_ROOT/state/away" ] \
  && [ "$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null)" = "main" ]; then
  ok "CDT-535 away off removes only the flag and keeps away_sid"
else
  bad "CDT-535 keep: rc=$C_RC away=$([ -f "$STATE_ROOT/state/away" ] && echo yes || echo no) sid=$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null)"
fi

# ask/send refresh away_sid only while away is ON (CDT-535 AC4).
fresh_case
seed_token
run_cli "$INTERCOM" send --sid main "away off update"
run_cli "$INTERCOM" ask --sid main "away off question"
if [ "$C_RC" -eq 0 ] && [ ! -f "$STATE_ROOT/state/away_sid" ]; then
  ok "CDT-535 ask/send while away OFF never create away_sid"
else
  bad "CDT-535 off-no-create: rc=$C_RC sid=$([ -f "$STATE_ROOT/state/away_sid" ] && echo yes || echo no) err=$C_ERR"
fi
run_cli_env "INTERCOM_SID=main" "$INTERCOM" away on
run_cli "$INTERCOM" ask --sid worker-1 "worker question"
if [ "$C_RC" -eq 0 ] && [ "$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null)" = "main" ]; then
  ok "CDT-535 ask while away ON refreshes away_sid only for the owner (CDT-569: worker-1 cannot steal)"
else
  bad "CDT-535 ask refresh: rc=$C_RC sid=$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null) err=$C_ERR"
fi
run_cli "$INTERCOM" send --sid worker-2 "worker update"
if [ "$C_RC" -eq 0 ] && [ "$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null)" = "main" ]; then
  ok "CDT-535 send while away ON refreshes away_sid only for the owner (CDT-569: worker-2 cannot steal)"
else
  bad "CDT-535 send refresh: rc=$C_RC sid=$(cat "$STATE_ROOT/state/away_sid" 2>/dev/null) err=$C_ERR"
fi

# ---- CDT-535: intercom read [--sid S] [--ack] ------------------------------------

fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/spool/main/inbox"
# Filename order (01/02/03) differs from update_id order (11/13/12); the middle
# record carries no text and no qid field (qid must fall back to update_id).
printf '%s\n' '{"ts": 1, "sid": "main", "dir": "in", "kind": "message", "text": "first inbound", "from_id": 1, "update_id": 11, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000001_11.json"
printf '%s\n' '{"ts": 2, "sid": "main", "dir": "in", "kind": "answer", "update_id": 13, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000002_13.json"
printf '%s\n' '{"ts": 3, "sid": "main", "dir": "in", "kind": "answer", "text": "second inbound", "from_id": 1, "update_id": 12, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000003_12.json"
run_cli "$INTERCOM" read --sid main
want_read='qid=11 kind=message
first inbound
qid=13 kind=answer
qid=12 kind=answer
second inbound'
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "$want_read" ]; then
  ok "CDT-535 read prints qid/kind/text in filename order; qid falls back to update_id; missing text skips the body"
else
  bad "CDT-535 read: rc=$C_RC out=[$C_OUT] err=$C_ERR"
fi
if [ "$(find "$STATE_ROOT/spool/main/inbox" -name '*.json' | wc -l | tr -d ' ')" = "3" ]; then
  ok "CDT-535 read without --ack leaves the inbox unchanged"
else
  bad "CDT-535 read-only: inbox count $(find "$STATE_ROOT/spool/main/inbox" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')"
fi

# --ack empties the inbox into consumed/ (original names, content intact) and
# is idempotent.
run_cli "$INTERCOM" read --sid main --ack
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "$want_read" ] \
  && [ -z "$(find "$STATE_ROOT/spool/main/inbox" -name '*.json' 2>/dev/null)" ] \
  && [ "$(find "$STATE_ROOT/spool/main/consumed" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')" = "3" ] \
  && [ "$(jq -r '.text // ""' "$STATE_ROOT/spool/main/consumed/0000000001_11.json" 2>/dev/null)" = "first inbound" ]; then
  ok "CDT-535 read --ack moves every printed record to consumed/ under its own name"
else
  bad "CDT-535 ack: rc=$C_RC inbox=$(find "$STATE_ROOT/spool/main/inbox" -name '*.json' 2>/dev/null | wc -l | tr -d ' ') consumed=$(find "$STATE_ROOT/spool/main/consumed" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')"
fi
run_cli "$INTERCOM" read --sid main --ack
if [ "$C_RC" -eq 0 ] && [ -z "$C_OUT" ]; then
  ok "CDT-535 read --ack is idempotent (empty inbox: rc 0, no output)"
else
  bad "CDT-535 ack-idempotent: rc=$C_RC out=[$C_OUT] err=$C_ERR"
fi

# --sid override, empty inbox, unknown flag.
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/spool/other/inbox"
printf '%s\n' '{"ts": 1, "sid": "other", "dir": "in", "kind": "message", "text": "for other", "from_id": 1, "update_id": 21, "thread_id": 0}' > "$STATE_ROOT/spool/other/inbox/0000000001_21.json"
run_cli "$INTERCOM" read --sid other
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "qid=21 kind=message
for other" ]; then
  ok "CDT-535 read --sid override prints only that sid's inbox"
else
  bad "CDT-535 read --sid: rc=$C_RC out=[$C_OUT] err=$C_ERR"
fi
run_cli "$INTERCOM" read --sid empty-sid
if [ "$C_RC" -eq 0 ] && [ -z "$C_OUT" ]; then
  ok "CDT-535 read on an empty inbox exits 0 with no output"
else
  bad "CDT-535 read empty: rc=$C_RC out=[$C_OUT] err=$C_ERR"
fi
run_cli "$INTERCOM" read --bogus
[ "$C_RC" -eq 2 ] && ok "CDT-535 read rejects unknown flags with exit 2" || bad "CDT-535 read flag rc=$C_RC"

# A textless LAST record must not turn the CLI exit into 1.
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/spool/main/inbox"
printf '%s\n' '{"ts": 1, "sid": "main", "dir": "in", "kind": "message", "update_id": 41, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000001_41.json"
run_cli "$INTERCOM" read --sid main
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "qid=41 kind=message" ]; then
  ok "CDT-535 read with a textless last record still exits 0"
else
  bad "CDT-535 read textless-last: rc=$C_RC out=[$C_OUT] err=$C_ERR"
fi

# ---- CDT-535: inbox-watch.sh (session-driven away monitor) -----------------------

WATCHER="$HERE/inbox-watch.sh"

if [ -f "$WATCHER" ]; then
  out=$(bash -c '. "'"$WATCHER"'"' 2>&1)
  rc=$?
  if [ "$rc" -eq 1 ] && printf '%s' "$out" | grep -q 'subprocess CLI'; then
    ok "CDT-535 inbox-watch refuses to be sourced"
  else
    bad "CDT-535 inbox-watch source guard: rc=$rc out=$out"
  fi
  # Static surface scan: the monitor never references the bridge, the token
  # funnel, the sole-consumer lock, or the adapter watermark — not even in
  # comments (runtime non-contact is asserted below).
  if grep -Eq 'tg_api|ir_token_read|getUpdates|curl|poller|inbox\.stamp' "$WATCHER"; then
    bad "CDT-535 inbox-watch references the bridge/token/lock/watermark surface"
  else
    ok "CDT-535 inbox-watch static scan: no bridge, token, lock or watermark contact"
  fi
else
  bad "CDT-535 inbox-watch.sh missing"
fi

# Away off from the start: immediate exit 0, stamp created on first run.
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/state"
out=$(bash "$WATCHER" 2>"$ERRF"); rc=$?
if [ "$rc" -eq 0 ] && [ -z "$out" ] && [ -f "$STATE_ROOT/state/inbox-watch.stamp" ]; then
  ok "CDT-535 inbox-watch: away off exits 0 immediately and creates the stamp"
else
  bad "CDT-535 watch off: rc=$rc out=[$out] stamp=$([ -f "$STATE_ROOT/state/inbox-watch.stamp" ] && echo yes || echo no) err=$(cat "$ERRF")"
fi

# Away ON + sane away_sid: pre-existing records stay silent; one new-record
# batch prints the grammar line exactly once; removing away exits 0 promptly.
# CDT-568: the watermark already exists here (re-arm after a prior watch) —
# a first-ever run with no watermark wakes once instead (AC10 cases below).
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/state" "$STATE_ROOT/spool/main/inbox"
printf 'main\n' > "$STATE_ROOT/state/away_sid"
printf 'epoch\n' > "$STATE_ROOT/state/away"
printf '%s\n' '{"ts": 1, "sid": "main", "dir": "in", "kind": "message", "text": "pre-existing", "from_id": 1, "update_id": 31, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000001_31.json"
sleep 1
touch "$STATE_ROOT/state/inbox-watch.stamp"
WOUT="$HERMETIC_ROOT/watcher.out"
: > "$WOUT"
WATCH_INTERVAL_S=1 bash "$WATCHER" > "$WOUT" 2>"$ERRF" &
WPID=$!
sleep 2
if [ -s "$WOUT" ]; then
  bad "CDT-535 inbox-watch woke on a pre-existing record: $(cat "$WOUT")"
else
  ok "CDT-535 inbox-watch: pre-existing records do not wake"
fi
printf '%s\n' '{"ts": 2, "sid": "main", "dir": "in", "kind": "message", "text": "fresh inbound", "from_id": 1, "update_id": 32, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000002_32.json"
printf '%s\n' '{"ts": 3, "sid": "main", "dir": "in", "kind": "message", "text": "fresh inbound 2", "from_id": 1, "update_id": 33, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000003_33.json"
sleep 2
want_wake="intercom: inbound sid=main path=$STATE_ROOT/spool/main/inbox"
if [ "$(cat "$WOUT")" = "$want_wake" ]; then
  ok "CDT-535 inbox-watch: one grammar line per new-record batch (two records, printed once)"
else
  bad "CDT-535 inbox-watch wake: got=[$(cat "$WOUT")] want=[$want_wake]"
fi
rm -f "$STATE_ROOT/state/away"
wait "$WPID"; WRC=$?
if [ "$WRC" -eq 0 ]; then
  ok "CDT-535 inbox-watch: removing state/away exits 0 promptly"
else
  bad "CDT-535 inbox-watch exit: rc=$WRC err=$(cat "$ERRF")"
fi
if [ ! -s "$ARGV_LOG" ] && [ ! -s "$CALLS_LOG" ] \
  && [ ! -e "$STATE_ROOT/state/poller.lock" ] \
  && [ ! -e "$STATE_ROOT/state/inbox.stamp" ] \
  && ! grep -qF "$TEST_TOKEN" "$WOUT" && ! grep -qF "$SENTINEL" "$WOUT"; then
  ok "CDT-535 inbox-watch: zero argv activity, no poller.lock, no inbox.stamp, token-free"
else
  bad "CDT-535 inbox-watch surface: argv=[$(cat "$ARGV_LOG" 2>/dev/null)] calls=[$(cat "$CALLS_LOG" 2>/dev/null)] lock=$([ -e "$STATE_ROOT/state/poller.lock" ] && echo yes || echo no) stamp=$([ -e "$STATE_ROOT/state/inbox.stamp" ] && echo yes || echo no)"
fi

# Away ON + insane away_sid: exit 0 silently, no loop, no wake.
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/state"
printf 'epoch\n' > "$STATE_ROOT/state/away"
printf 'not a sid!\n' > "$STATE_ROOT/state/away_sid"
out=$(bash "$WATCHER" 2>"$ERRF"); rc=$?
if [ "$rc" -eq 0 ] && [ -z "$out" ]; then
  ok "CDT-535 inbox-watch: insane away_sid exits 0 silently"
else
  bad "CDT-535 watch insane: rc=$rc out=[$out] err=$(cat "$ERRF")"
fi

# Away ON + away_sid carrying internal whitespace: the reader trims edges
# only, so "walkie talkie" fails open — exit 0 silently, no phantom spool dir.
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/state"
printf 'epoch\n' > "$STATE_ROOT/state/away"
printf 'walkie talkie\n' > "$STATE_ROOT/state/away_sid"
out=$(bash "$WATCHER" 2>"$ERRF"); rc=$?
if [ "$rc" -eq 0 ] && [ -z "$out" ] && [ ! -d "$STATE_ROOT/spool/walkietalkie" ]; then
  ok "CDT-535 inbox-watch: corrupt away_sid (internal whitespace) exits 0 silently"
else
  bad "CDT-535 watch corrupt: rc=$rc out=[$out] phantom=$([ -d "$STATE_ROOT/spool/walkietalkie" ] && echo yes || echo no) err=$(cat "$ERRF")"
fi

# ---- CDT-568 T5: inbox-watch last-seen watermark (SPEC-038 AC10/AC11) ------------
# Each case runs the real watcher against a controlled state root (mktemp under
# HERMETIC_ROOT via the hermetic shim, WATCH_INTERVAL_S=1) and prints the
# captured wake decisions as the exhibit. The bundle ends with the VERIFY
# exit= marker; the suite-wide Results line governs the process exit code.

T5_PASS=0
T5_FAIL=0
T5_WPID=0
T5_RC=0
: > "$ARGV_LOG" 2>/dev/null || true
: > "$CALLS_LOG" 2>/dev/null || true
t5_ok()  { T5_PASS=$((T5_PASS + 1)); PASS=$((PASS + 1)); echo "PASS: $1"; }
t5_bad() { T5_FAIL=$((T5_FAIL + 1)); FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

t5_record() { # DIR NAME UPDATE_ID TEXT — one spool record fixture
  printf '%s\n' "{\"ts\": 1, \"sid\": \"main\", \"dir\": \"in\", \"kind\": \"message\", \"text\": \"$4\", \"from_id\": 1, \"update_id\": $3, \"thread_id\": 0}" > "$1/$2"
}

t5_watch() { # OUT — start the watcher (1 s cadence) in the background into T5_WPID
  : > "$1"
  WATCH_INTERVAL_S=1 bash "$WATCHER" > "$1" 2>"$ERRF" &
  T5_WPID=$!
}

t5_stop() { # drop state/away and reap the watcher into T5_RC
  rm -f "$STATE_ROOT/state/away"
  wait "$T5_WPID"
  T5_RC=$?
}

t5_rearm_away() { # re-arm state/away mid-case (sid pin and spool stay put)
  printf 'epoch\n' > "$STATE_ROOT/state/away"
}

t5_stamp_mtime() { # watermark mtime in epoch seconds (missing = -1)
  stat -c %Y "$STATE_ROOT/state/inbox-watch.stamp" 2>/dev/null || echo -1
}

t5_away_on() { # arm away with sid=main and fresh inbox/consumed dirs
  fresh_case
  seed_token
  mkdir -m 700 -p "$STATE_ROOT/state" "$STATE_ROOT/spool/main/inbox" "$STATE_ROOT/spool/main/consumed"
  printf 'main\n' > "$STATE_ROOT/state/away_sid"
  printf 'epoch\n' > "$STATE_ROOT/state/away"
}

# AC10 (1): first-ever run — no watermark — wakes ONCE on the oldest existing
# record, then updates the watermark past the whole backlog.
t5_away_on
t5_record "$STATE_ROOT/spool/main/inbox" 0000000001_31.json 31 "backlog one"
t5_record "$STATE_ROOT/spool/main/inbox" 0000000002_32.json 32 "backlog two"
t5_record "$STATE_ROOT/spool/main/inbox" 0000000003_33.json 33 "backlog three"
T5WANT="intercom: inbound sid=main path=$STATE_ROOT/spool/main/inbox"
t5_watch "$HERMETIC_ROOT/t5-first.out"
sleep 2
echo "--- exhibit AC10 first-ever run: 3-record backlog, no watermark ---"
cat "$HERMETIC_ROOT/t5-first.out"
if [ "$(cat "$HERMETIC_ROOT/t5-first.out")" = "$T5WANT" ]; then
  t5_ok "AC10 first-ever run wakes ONCE on the oldest existing record (one grammar line for the whole backlog)"
else
  t5_bad "AC10 first-run wake: got=[$(cat "$HERMETIC_ROOT/t5-first.out")] want=[$T5WANT]"
fi
sleep 2
if [ "$(cat "$HERMETIC_ROOT/t5-first.out")" = "$T5WANT" ]; then
  t5_ok "AC10 backlog wakes exactly once across later passes (no re-wake)"
else
  t5_bad "AC10 backlog re-wake: $(cat "$HERMETIC_ROOT/t5-first.out")"
fi
T5_STAMP=$(t5_stamp_mtime)
T5_NEWEST=$(stat -c %Y "$STATE_ROOT/spool/main/inbox/0000000003_33.json" 2>/dev/null || echo missing)
echo "--- exhibit AC10 watermark after first run: stamp=$T5_STAMP newest-backlog=$T5_NEWEST ---"
if [ "$T5_STAMP" = "$T5_NEWEST" ]; then
  t5_ok "AC10 watermark updated to the newest backlog record after the single wake"
else
  t5_bad "AC10 watermark seed: stamp=$T5_STAMP newest=$T5_NEWEST"
fi
t5_stop
if [ "$T5_RC" -eq 0 ]; then
  t5_ok "AC10 first-run watcher exits 0 when away is removed"
else
  t5_bad "AC10 first-run exit: rc=$T5_RC err=$(cat "$ERRF")"
fi

# AC10 (2): restart — the watermark persists; the re-armed watcher wakes on
# records newer than the watermark and only on those.
t5_away_on
t5_record "$STATE_ROOT/spool/main/inbox" 0000000001_31.json 31 "while away"
t5_watch "$HERMETIC_ROOT/t5-restart.out"
sleep 2
t5_stop
if [ "$T5_RC" -eq 0 ] && [ "$(cat "$HERMETIC_ROOT/t5-restart.out")" = "$T5WANT" ]; then
  t5_ok "AC10 first arm of the restart case seeds the watermark with one wake"
else
  t5_bad "AC10 restart arm 1: rc=$T5_RC out=[$(cat "$HERMETIC_ROOT/t5-restart.out")]"
fi
t5_rearm_away # re-arm: the restart sees the persisted watermark, not a fresh state
t5_watch "$HERMETIC_ROOT/t5-restart.out"
sleep 2
echo "--- exhibit AC10 restart, nothing newer than the watermark ---"
if [ -z "$(cat "$HERMETIC_ROOT/t5-restart.out")" ]; then
  t5_ok "AC10 restart with no newer records stays silent"
else
  t5_bad "AC10 restart silent: $(cat "$HERMETIC_ROOT/t5-restart.out")"
fi
t5_record "$STATE_ROOT/spool/main/inbox" 0000000002_32.json 32 "arrived while down"
sleep 2
echo "--- exhibit AC10 restart wake on the newer record ---"
cat "$HERMETIC_ROOT/t5-restart.out"
if [ "$(cat "$HERMETIC_ROOT/t5-restart.out")" = "$T5WANT" ]; then
  t5_ok "AC10 restart wakes on the record newer than the persisted watermark"
else
  t5_bad "AC10 restart wake: got=[$(cat "$HERMETIC_ROOT/t5-restart.out")] want=[$T5WANT]"
fi
t5_stop
[ "$T5_RC" -eq 0 ] && t5_ok "AC10 restarted watcher exits 0 when away is removed" \
  || t5_bad "AC10 restart exit: rc=$T5_RC err=$(cat "$ERRF")"

# AC10 (3): records already in spool/<sid>/consumed/ never wake — both when
# the acked record has left the inbox and when a same-named file is back in
# the inbox (the acked basename is the signal).
t5_away_on
sleep 1
touch "$STATE_ROOT/state/inbox-watch.stamp" # watermark older than the records below
t5_record "$STATE_ROOT/spool/main/consumed" 0000000001_41.json 41 "acked and moved"
t5_record "$STATE_ROOT/spool/main/inbox" 0000000002_42.json 42 "acked basename redelivered"
cp "$STATE_ROOT/spool/main/inbox/0000000002_42.json" "$STATE_ROOT/spool/main/consumed/0000000002_42.json"
t5_watch "$HERMETIC_ROOT/t5-consumed.out"
sleep 3
echo "--- exhibit AC10 consumed/ records: inbox holds 42, consumed holds 41+42 ---"
echo "wake output: [$(cat "$HERMETIC_ROOT/t5-consumed.out")]"
if [ -z "$(cat "$HERMETIC_ROOT/t5-consumed.out")" ]; then
  t5_ok "AC10 consumed/ records never wake (moved-out and same-basename shapes)"
else
  t5_bad "AC10 consumed wake: $(cat "$HERMETIC_ROOT/t5-consumed.out")"
fi
t5_stop
[ "$T5_RC" -eq 0 ] || t5_bad "AC10 consumed exit: rc=$T5_RC"

# AC10 (4): the watermark never moves backwards — a wake moves it forward to
# the newest waking record; an older-mtime record (restored backup / skew)
# leaves it where it is.
t5_away_on
sleep 1
touch "$STATE_ROOT/state/inbox-watch.stamp"
T5_M0=$(t5_stamp_mtime)
sleep 1
t5_record "$STATE_ROOT/spool/main/inbox" 0000000001_51.json 51 "forward wake"
t5_watch "$HERMETIC_ROOT/t5-backwards.out"
sleep 2
T5_M1=$(t5_stamp_mtime)
echo "--- exhibit AC10 forward move: before=$T5_M0 after-wake=$T5_M1 record=51 mtime=$(stat -c %Y "$STATE_ROOT/spool/main/inbox/0000000001_51.json") ---"
if [ "$(cat "$HERMETIC_ROOT/t5-backwards.out")" = "$T5WANT" ] \
  && [ "$T5_M1" -ge "$T5_M0" ] \
  && [ "$T5_M1" = "$(stat -c %Y "$STATE_ROOT/spool/main/inbox/0000000001_51.json")" ]; then
  t5_ok "AC10 wake moves the watermark forward to the newest waking record"
else
  t5_bad "AC10 forward move: out=[$(cat "$HERMETIC_ROOT/t5-backwards.out")] m0=$T5_M0 m1=$T5_M1"
fi
t5_stop
[ "$T5_RC" -eq 0 ] || t5_bad "AC10 forward exit: rc=$T5_RC"
t5_rearm_away
# The exit-on-away-gone touch moved the stamp to now; re-pin it to the exact
# post-wake mtime of record 51 (ns copy — coarse fs granularity makes a
# seconds-precision pin unreliable), so the backward run starts from exactly
# the watermark the wake left.
touch -r "$STATE_ROOT/spool/main/inbox/0000000001_51.json" "$STATE_ROOT/state/inbox-watch.stamp"
sleep 1
t5_record "$STATE_ROOT/spool/main/inbox" 0000000002_52.json 52 "older mtime than the watermark"
# GNU/BSD-safe mtime pin (tests/lib/mtimes.sh pattern; C7 forbids touch -d).
_t5_e=$((T5_M1 - 10))
_t5_fmt=$(date -d "@$_t5_e" '+%Y%m%d%H%M.%S' 2>/dev/null) \
  || _t5_fmt=$(date -r "$_t5_e" '+%Y%m%d%H%M.%S' 2>/dev/null)
touch -t "$_t5_fmt" "$STATE_ROOT/spool/main/inbox/0000000002_52.json"
t5_watch "$HERMETIC_ROOT/t5-backwards.out"
sleep 2
T5_M2=$(t5_stamp_mtime)
echo "--- exhibit AC10 no backward move: record 52 pinned to mtime $((T5_M1 - 10)), watermark=$T5_M2 ---"
if [ -z "$(cat "$HERMETIC_ROOT/t5-backwards.out")" ] && [ "$T5_M2" = "$T5_M1" ]; then
  t5_ok "AC10 watermark never moves backwards (older record: no wake, stamp unchanged)"
else
  t5_bad "AC10 backward move: out=[$(cat "$HERMETIC_ROOT/t5-backwards.out")] m1=$T5_M1 m2=$T5_M2"
fi
t5_stop
[ "$T5_RC" -eq 0 ] || t5_bad "AC10 backward exit: rc=$T5_RC"

# AC11: invariants — exact wake grammar, 1–60 s cadence clamp, away-gating,
# exit-0-on-away-gone, and zero contact with the adapter/token/lock surface.
t5_away_on
sleep 1
touch "$STATE_ROOT/state/inbox-watch.stamp"
sleep 1 # coarse fs mtime granularity: keep the record tick strictly after the stamp
t5_record "$STATE_ROOT/spool/main/inbox" 0000000001_61.json 61 "grammar check"
t5_watch "$HERMETIC_ROOT/t5-grammar.out"
sleep 2
echo "--- exhibit AC11 wake grammar (exact line) ---"
cat "$HERMETIC_ROOT/t5-grammar.out"
if [ "$(cat "$HERMETIC_ROOT/t5-grammar.out")" = "$T5WANT" ]; then
  t5_ok "AC11 wake grammar unchanged: intercom: inbound sid=<sid> path=<abs-inbox>"
else
  t5_bad "AC11 grammar: got=[$(cat "$HERMETIC_ROOT/t5-grammar.out")] want=[$T5WANT]"
fi
t5_stop
[ "$T5_RC" -eq 0 ] && t5_ok "AC11 exit-0-on-away-gone preserved" \
  || t5_bad "AC11 away-gone exit: rc=$T5_RC"

# AC11 1–60 s clamp: WATCH_INTERVAL_S=0 must clamp up to 1 s — with away
# dropped at 0.5 s the watcher is still inside its first sleep, so exit lands
# at ~1 s, not ~0.5 s.
t5_away_on
T5_T0=$(date +%s%N)
WATCH_INTERVAL_S=0 bash "$WATCHER" >"$HERMETIC_ROOT/t5-clamp.out" 2>"$ERRF" &
WPID=$!
sleep 0.5
rm -f "$STATE_ROOT/state/away"
wait "$WPID"; T5_RC=$?
T5_MS=$(( ($(date +%s%N) - T5_T0) / 1000000 ))
echo "--- exhibit AC11 min clamp: WATCH_INTERVAL_S=0, away dropped at 500 ms, exit after ${T5_MS} ms ---"
if [ "$T5_RC" -eq 0 ] && [ "$T5_MS" -ge 900 ]; then
  t5_ok "AC11 interval floor: 0 clamps to 1 s (exit waited out the first sleep)"
else
  t5_bad "AC11 min clamp: rc=$T5_RC elapsed_ms=$T5_MS"
fi
if grep -q 'ir_watch_clamp_interval "\${WATCH_INTERVAL_S:-2}" 2' "$WATCHER" \
  && grep -q 'ir_watch_clamp_interval()' "$COMMON"; then
  t5_ok "AC11 interval cap: clamp extracted to ir_watch_clamp_interval in common.sh; the watcher routes through it"
else
  t5_bad "AC11 interval clamp helper missing from $COMMON / $WATCHER"
fi

# AC11 clamp behavior, exercised directly on the pure helper (no sleeps):
# 0 clamps up to 1; 61 clamps down to 60; 0.5 is invalid and takes the default.
T5_CLAMPS=$(bash -c '. "'"$COMMON"'"; ir_watch_clamp_interval 0; ir_watch_clamp_interval 1; ir_watch_clamp_interval 59; ir_watch_clamp_interval 60; ir_watch_clamp_interval 61; ir_watch_clamp_interval 0.5; ir_watch_clamp_interval "" 2' 2>/dev/null)
echo "--- exhibit AC11 interval clamp: 0,1,59,60,61,0.5,(unset default 2) -> [$(printf '%s' "$T5_CLAMPS" | tr '\n' ' ')] ---"
if [ "$T5_CLAMPS" = "$(printf '1\n1\n59\n60\n60\n1\n2')" ]; then
  t5_ok "AC11 interval cap 61 clamps to 60 (0->1, 59 stays, 60 stays, 61->60, 0.5 invalid->1, unset default 2)"
else
  t5_bad "AC11 clamp behavior: got=[$(printf '%s' "$T5_CLAMPS" | tr '\n' ' ')] want=[1 1 59 60 60 1 2]"
fi
if [ ! -e "$STATE_ROOT/state/inbox.stamp" ] && [ ! -e "$STATE_ROOT/state/poller.lock" ] \
  && [ ! -s "$ARGV_LOG" ] && [ ! -s "$CALLS_LOG" ] \
  && ! grep -qF "$TEST_TOKEN" "$HERMETIC_ROOT"/t5-*.out 2>/dev/null \
  && ! grep -qF "$SENTINEL" "$HERMETIC_ROOT"/t5-*.out 2>/dev/null; then
  t5_ok "AC11 zero contact: no adapter stamp, no poller lock, no curl argv, token-free output"
else
  t5_bad "AC11 surface contact: inbox.stamp=$([ -e "$STATE_ROOT/state/inbox.stamp" ] && echo yes || echo no) lock=$([ -e "$STATE_ROOT/state/poller.lock" ] && echo yes || echo no) argv=[$(cat "$ARGV_LOG" 2>/dev/null)]"
fi

echo "CDT-568 T5 inbox-watch watermark bundle: $T5_PASS passed, $T5_FAIL failed"
echo "VERIFY exit=$T5_FAIL"

# ---- CDT-568 T1: per-session heartbeat + session_stale_heartbeat_s (AC6) ------
# Each case runs the real CLI (or a subshell sourcing common.sh for the
# library primitives) against the hermetic state root and PRINTS the actual
# run output — heartbeat content, modes, ages, threshold reads — as the
# exhibit. The bundle ends with the literal VERIFY exit= marker; the
# suite-wide Results line governs the process exit code.

T1_PASS=0
T1_FAIL=0
t1_ok()  { T1_PASS=$((T1_PASS + 1)); PASS=$((PASS + 1)); echo "PASS: $1"; }
t1_bad() { T1_FAIL=$((T1_FAIL + 1)); FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

t1_hb() { printf '%s/state/session/%s.heartbeat\n' "$STATE_ROOT" "$1"; }

t1_epoch() { # VALUE — rc 0 when VALUE is a non-negative integer (epoch/age-shaped)
  case "$1" in ''|*[!0-9]*) return 1 ;; esac
  [ "$1" -ge 0 ]
}

t1_lib() { # EXPR — run EXPR in a subshell with common.sh loaded (hermetic root)
  bash -c '. "'"$COMMON"'"; '"$1"
}

# AC6 (1): `ask` touches state/session/<sid>.heartbeat — epoch content, 0600
# file under a 0700 dir, token-free.
fresh_case
seed_token
run_cli "$INTERCOM" ask --sid main "heartbeat check"
T1_QID="$C_OUT"
T1_HB=$(t1_hb main)
T1_CONTENT=$(cat "$T1_HB" 2>/dev/null)
T1_MODE=$(stat -c %a "$T1_HB" 2>/dev/null)
T1_DIRMODE=$(stat -c %a "$STATE_ROOT/state/session" 2>/dev/null)
echo "--- exhibit AC6 ask touch: rc=$C_RC qid=$T1_QID heartbeat=[$T1_CONTENT] mode=$T1_MODE dir=$T1_DIRMODE ---"
if [ "$C_RC" -eq 0 ] && [ -f "$T1_HB" ] && t1_epoch "$T1_CONTENT" \
  && [ "$T1_MODE" = "600" ] && [ "$T1_DIRMODE" = "700" ] \
  && ! grep -qF "$TEST_TOKEN" "$T1_HB" && ! grep -qF "$SENTINEL" "$T1_HB"; then
  t1_ok "AC6 ask touches state/session/main.heartbeat (epoch content, 0600/0700, token-free)"
else
  t1_bad "AC6 ask touch: rc=$C_RC content=[$T1_CONTENT] mode=$T1_MODE dir=$T1_DIRMODE err=$C_ERR"
fi

# AC6 (2): `send` touches the resolved session's heartbeat.
fresh_case
seed_token
run_cli "$INTERCOM" send --sid mailer "heartbeat send"
T1_REC="$C_OUT"
T1_HB=$(t1_hb mailer)
T1_CONTENT=$(cat "$T1_HB" 2>/dev/null)
echo "--- exhibit AC6 send touch: rc=$C_RC record=$T1_REC heartbeat=[$T1_CONTENT] ---"
if [ "$C_RC" -eq 0 ] && [ -f "$T1_REC" ] && [ -f "$T1_HB" ] && t1_epoch "$T1_CONTENT"; then
  t1_ok "AC6 send touches state/session/mailer.heartbeat while writing the outbox record"
else
  t1_bad "AC6 send touch: rc=$C_RC hb=$T1_HB content=[$T1_CONTENT] err=$C_ERR"
fi

# AC6 (3): `read` (without --ack) touches too; the inbox stays unchanged.
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/spool/main/inbox"
printf '%s\n' '{"ts": 1, "sid": "main", "dir": "in", "kind": "message", "text": "inbound", "from_id": 1, "update_id": 71, "thread_id": 0}' > "$STATE_ROOT/spool/main/inbox/0000000001_71.json"
run_cli "$INTERCOM" read --sid main
T1_HB=$(t1_hb main)
T1_CONTENT=$(cat "$T1_HB" 2>/dev/null)
echo "--- exhibit AC6 read touch: rc=$C_RC out=[$C_OUT] heartbeat=[$T1_CONTENT] inbox=$(inbox_n main) ---"
if [ "$C_RC" -eq 0 ] && [ -f "$T1_HB" ] && t1_epoch "$T1_CONTENT" \
  && [ "$(inbox_n main)" = "1" ]; then
  t1_ok "AC6 read touches state/session/main.heartbeat and leaves the inbox unchanged"
else
  t1_bad "AC6 read touch: rc=$C_RC hb=$T1_HB content=[$T1_CONTENT] inbox=$(inbox_n main) err=$C_ERR"
fi

# AC6 (4): the touch refreshes liveness — a second touch resets the age to ~0.
T1_AGE=$(t1_lib 'ir_session_heartbeat_touch t1-refresh; sleep 1; ir_session_heartbeat_touch t1-refresh; ir_session_heartbeat_age t1-refresh')
echo "--- exhibit AC6 touch refresh: age after re-touch=${T1_AGE}s ---"
if t1_epoch "$T1_AGE" && [ "$T1_AGE" -le 1 ]; then
  t1_ok "AC6 re-touch resets the heartbeat age (tmp + rename, same path)"
else
  t1_bad "AC6 touch refresh: age=[$T1_AGE]"
fi

# AC6 (5): best-effort — an unwritable session dir never fails the verb and
# leaves no temp file behind.
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/state/session"
chmod 500 "$STATE_ROOT/state/session"
run_cli "$INTERCOM" ask --sid main "touch must fail silently"
T1_QID="$C_OUT"
echo "--- exhibit AC6 best-effort: rc=$C_RC qid=$T1_QID pending=$(ls "$STATE_ROOT/spool/main/pending" 2>/dev/null | wc -l | tr -d ' ') session-dir=[$(ls -A "$STATE_ROOT/state/session" 2>/dev/null)] err=[$C_ERR] ---"
if [ "$C_RC" -eq 0 ] && [ -f "$STATE_ROOT/spool/main/pending/$T1_QID.json" ] \
  && [ -z "$(ls -A "$STATE_ROOT/state/session" 2>/dev/null)" ]; then
  t1_ok "AC6 failed touch never fails the verb (pending record written, no heartbeat, no tmp left)"
else
  t1_bad "AC6 best-effort: rc=$C_RC qid=$T1_QID leftover=[$(ls -A "$STATE_ROOT/state/session" 2>/dev/null)]"
fi
chmod 700 "$STATE_ROOT/state/session"

# AC6 (6): the daemon's state/heartbeat (poller liveness) is never reused or
# created by the CLI verbs — only the per-session path exists.
fresh_case
seed_token
run_cli "$INTERCOM" ask --sid main "poller heartbeat untouched" >/dev/null
run_cli "$INTERCOM" send --sid main "poller heartbeat untouched" >/dev/null
run_cli "$INTERCOM" read --sid main >/dev/null
echo "--- exhibit AC6 poller heartbeat untouched: state/=[$(ls "$STATE_ROOT/state" 2>/dev/null | tr '\n' ' ')] session/=[$(ls "$STATE_ROOT/state/session" 2>/dev/null | tr '\n' ' ')] ---"
if [ ! -e "$STATE_ROOT/state/heartbeat" ] && [ -f "$(t1_hb main)" ]; then
  t1_ok "AC6 state/heartbeat (poller liveness) never written; only state/session/<sid>.heartbeat"
else
  t1_bad "AC6 poller heartbeat: state/heartbeat=$([ -e "$STATE_ROOT/state/heartbeat" ] && echo present || echo absent) session-hb=$([ -f "$(t1_hb main)" ] && echo present || echo absent)"
fi

# AC6 (7): age — a fresh heartbeat is young; a missing heartbeat is stale
# (rc 1); a backdated heartbeat reads old against the threshold.
T1_FRESH=$(t1_lib 'ir_session_heartbeat_touch t1-age; ir_session_heartbeat_age t1-age')
echo "--- exhibit AC6 age fresh: age=${T1_FRESH}s ---"
if t1_epoch "$T1_FRESH" && [ "$T1_FRESH" -le 2 ]; then
  t1_ok "AC6 age of a fresh heartbeat is ~0 (rc 0)"
else
  t1_bad "AC6 fresh age: [$T1_FRESH]"
fi
T1_MISS_RC=0
t1_lib 'ir_session_heartbeat_age t1-never-touched' >/dev/null 2>&1 || T1_MISS_RC=$?
echo "--- exhibit AC6 age missing: rc=$T1_MISS_RC (stale) ---"
if [ "$T1_MISS_RC" -ne 0 ]; then
  t1_ok "AC6 missing heartbeat counts as stale (age rc 1)"
else
  t1_bad "AC6 missing heartbeat: rc=$T1_MISS_RC"
fi
T1_OLD=$(t1_lib 'ir_session_heartbeat_touch t1-old; touch -d "@$(( $(date +%s) - 1200 ))" "'"$STATE_ROOT"'/state/session/t1-old.heartbeat"; ir_session_heartbeat_age t1-old')
echo "--- exhibit AC6 age backdated: age=${T1_OLD}s (threshold=$(t1_lib ir_session_stale_s)) ---"
if t1_epoch "$T1_OLD" && [ "$T1_OLD" -ge 1200 ]; then
  t1_ok "AC6 backdated heartbeat reads >= 1200s old"
else
  t1_bad "AC6 backdated age: [$T1_OLD]"
fi

# AC6 (8): the additive session_stale_heartbeat_s key rides the existing
# schema-1 config reader — default 900 when absent, honored when present,
# 900 on invalid JSON (schema stays 1).
T1_CFG="$STATE_ROOT/config.json"
printf '{"schema": 1, "members": {}}\n' > "$T1_CFG"
T1_DEF=$(t1_lib ir_session_stale_s)
printf '{"schema": 1, "members": {}, "session_stale_heartbeat_s": 60}\n' > "$T1_CFG"
T1_SET=$(t1_lib ir_session_stale_s)
printf 'not json at all\n' > "$T1_CFG"
T1_BAD=$(t1_lib ir_session_stale_s)
echo "--- exhibit AC6 threshold: absent=$T1_DEF set=[$T1_SET] invalid-json=$T1_BAD (reader degrades) ---"
if [ "$T1_DEF" = "900" ] && [ "$T1_SET" = "60" ] && [ "$T1_BAD" = "900" ]; then
  t1_ok "AC6 session_stale_heartbeat_s via ir_config_field: default 900, configured 60, invalid JSON degrades to 900"
else
  t1_bad "AC6 threshold reads: absent=$T1_DEF set=$T1_SET invalid=$T1_BAD"
fi
# Schema stays 1: a schema-1 config that gains the key is untouched by reads.
printf '{"schema": 1, "members": {}, "session_stale_heartbeat_s": 60}\n' > "$T1_CFG"
run_cli "$INTERCOM" ask --sid main "schema stays 1" >/dev/null
T1_SCHEMA=$(jq -r '.schema // "missing"' "$T1_CFG" 2>/dev/null)
echo "--- exhibit AC6 schema after CLI run: schema=$T1_SCHEMA ---"
if [ "$T1_SCHEMA" = "1" ]; then
  t1_ok "AC6 config.json schema stays 1 (reads never rewrite the file)"
else
  t1_bad "AC6 schema drift: [$T1_SCHEMA]"
fi

# AC6 (9): token sentinel absent from the heartbeat file and the CLI stderr.
if ! grep -qF "$TEST_TOKEN" "$STATE_ROOT/state/session"/*.heartbeat 2>/dev/null \
  && ! grep -qF "$SENTINEL" "$STATE_ROOT/state/session"/*.heartbeat 2>/dev/null \
  && ! grep -qF "$TEST_TOKEN" "$ERRF" 2>/dev/null \
  && ! grep -qF "$SENTINEL" "$ERRF" 2>/dev/null; then
  t1_ok "AC6 token sentinel absent from heartbeat files and CLI stderr"
else
  t1_bad "AC6 sentinel leak into state/session or stderr"
fi

echo "CDT-568 T1 per-session heartbeat bundle: $T1_PASS passed, $T1_FAIL failed"
echo "VERIFY exit=$T1_FAIL"

# ---- CDT-569: away-sid owner pin (two-session matrix, AC1-AC6) ----------------
# Hermetic two-sid fixtures: one INTERCOM_STATE_ROOT with an owner sid and a
# side sid; away ON and away_sid pinned to the owner before every case. The
# exhibits print the away_sid bytes before/after; AC1/AC2/AC3 compare file
# BYTES (cmp), never mtimes. Each AC section ends with its VERIFY exit=
# marker; the bundle ends with the aggregate, and the suite-wide Results line
# governs the process exit code.

M569_PASS=0
M569_FAIL=0
M569_AC_FAIL=0
m569_ok()  { M569_PASS=$((M569_PASS + 1)); PASS=$((PASS + 1)); echo "PASS: $1"; }
m569_bad() { M569_FAIL=$((M569_FAIL + 1)); FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

M569_OWNER="main"
M569_SIDE="side-sid"
M569_TMP="$HERMETIC_ROOT/m569"
mkdir -m 700 -p "$M569_TMP"

m569_two_sid() { # fresh state: away ON, away_sid pinned to the owner, side sid shares the root
  fresh_case
  seed_token
  mkdir -m 700 -p "$STATE_ROOT/state"
  printf '%s\n' "$M569_OWNER" > "$STATE_ROOT/state/away_sid"
  chmod 600 "$STATE_ROOT/state/away_sid"
  printf 'epoch\n' > "$STATE_ROOT/state/away"
}
m569_sid_bytes() { cat "$STATE_ROOT/state/away_sid" 2>/dev/null; }

# AC1 — a non-owner send/ask (resolved sid != away_sid) does not modify
# state/away_sid: byte-identical file, record still in the sending sid's own
# spool bucket, nothing routed into the owner's buckets.
M569_AC_FAIL=0
m569_two_sid
cp "$STATE_ROOT/state/away_sid" "$M569_TMP/ac1.pre"
run_cli "$INTERCOM" send --sid "$M569_SIDE" "side update, not mine"
M569_REC="$C_OUT"; M569_SEND_RC=$C_RC
run_cli "$INTERCOM" ask --sid "$M569_SIDE" "side question, not mine"
M569_QID="$C_OUT"; M569_ASK_RC=$C_RC
echo "--- exhibit AC1 away_sid before=[$(cat "$M569_TMP/ac1.pre")] after=[$(m569_sid_bytes)] cmp=$(cmp -s "$M569_TMP/ac1.pre" "$STATE_ROOT/state/away_sid" && echo identical || echo CHANGED) send_rc=$M569_SEND_RC rec=$M569_REC qid=$M569_QID ---"
if [ "$M569_SEND_RC" -eq 0 ] && [ -f "$M569_REC" ] \
  && [ "${M569_REC%/*}" = "$STATE_ROOT/spool/$M569_SIDE/outbox" ] \
  && [ "$M569_ASK_RC" -eq 0 ] \
  && [ -f "$STATE_ROOT/spool/$M569_SIDE/pending/$M569_QID.json" ] \
  && cmp -s "$M569_TMP/ac1.pre" "$STATE_ROOT/state/away_sid" \
  && [ ! -e "$STATE_ROOT/spool/$M569_OWNER" ]; then
  m569_ok "AC1 non-owner send/ask leaves away_sid byte-identical (record still in its own sid bucket)"
else
  m569_bad "AC1 non-owner steal: send_rc=$M569_SEND_RC rec=$M569_REC ask_rc=$M569_ASK_RC qid=$M569_QID away_sid=[$(m569_sid_bytes)] owner-spool=$([ -e "$STATE_ROOT/spool/$M569_OWNER" ] && echo present || echo absent) err=$C_ERR"
  M569_AC_FAIL=1
fi
echo "VERIFY exit=$M569_AC_FAIL"

# AC2 — send --sid <away_sid> from a non-owner session lands its record in
# the away_sid outbox and leaves state/away_sid byte-identical (the presented
# sid IS the away endpoint: re-pin to the same value, no ownership flip).
M569_AC_FAIL=0
m569_two_sid
cp "$STATE_ROOT/state/away_sid" "$M569_TMP/ac2.pre"
run_cli_env "INTERCOM_SID=$M569_SIDE" "$INTERCOM" send --sid "$M569_OWNER" "side session delivers to the away endpoint"
M569_REC="$C_OUT"
echo "--- exhibit AC2 away_sid before=[$(cat "$M569_TMP/ac2.pre")] after=[$(m569_sid_bytes)] cmp=$(cmp -s "$M569_TMP/ac2.pre" "$STATE_ROOT/state/away_sid" && echo identical || echo CHANGED) rc=$C_RC record=$M569_REC ---"
if [ "$C_RC" -eq 0 ] && [ -f "$M569_REC" ] \
  && [ "${M569_REC%/*}" = "$STATE_ROOT/spool/$M569_OWNER/outbox" ] \
  && cmp -s "$M569_TMP/ac2.pre" "$STATE_ROOT/state/away_sid"; then
  m569_ok "AC2 send --sid <away_sid> from a non-owner lands in the away_sid outbox with away_sid byte-identical"
else
  m569_bad "AC2 side delivery: rc=$C_RC rec=$M569_REC away_sid=[$(m569_sid_bytes)] err=$C_ERR"
  M569_AC_FAIL=1
fi
echo "VERIFY exit=$M569_AC_FAIL"

# AC3 — the owner session's ask/send keep ownership (refresh is a no-op /
# re-pin of the same value: file content unchanged) and still write records.
M569_AC_FAIL=0
m569_two_sid
cp "$STATE_ROOT/state/away_sid" "$M569_TMP/ac3.pre"
run_cli "$INTERCOM" ask --sid "$M569_OWNER" "owner question"
M569_QID="$C_OUT"; M569_ASK_RC=$C_RC
run_cli "$INTERCOM" send --sid "$M569_OWNER" "owner update"
M569_REC="$C_OUT"; M569_SEND_RC=$C_RC
echo "--- exhibit AC3 away_sid before=[$(cat "$M569_TMP/ac3.pre")] after=[$(m569_sid_bytes)] cmp=$(cmp -s "$M569_TMP/ac3.pre" "$STATE_ROOT/state/away_sid" && echo identical || echo CHANGED) ask_rc=$M569_ASK_RC qid=$M569_QID send_rc=$M569_SEND_RC rec=$M569_REC ---"
if [ "$M569_ASK_RC" -eq 0 ] && [ -f "$STATE_ROOT/spool/$M569_OWNER/pending/$M569_QID.json" ] \
  && [ "$M569_SEND_RC" -eq 0 ] && [ -f "$M569_REC" ] \
  && [ "${M569_REC%/*}" = "$STATE_ROOT/spool/$M569_OWNER/outbox" ] \
  && cmp -s "$M569_TMP/ac3.pre" "$STATE_ROOT/state/away_sid"; then
  m569_ok "AC3 owner refresh keeps ownership (no-op / re-pin same value) and writes its record"
else
  m569_bad "AC3 owner refresh: ask_rc=$M569_ASK_RC qid=$M569_QID send_rc=$M569_SEND_RC rec=$M569_REC away_sid=[$(m569_sid_bytes)] err=$C_ERR"
  M569_AC_FAIL=1
fi
echo "VERIFY exit=$M569_AC_FAIL"

# AC4 — away on re-pins over a different sid (explicit owner intent, the
# recovery path): atomic tmp+rename publish (no temp left behind), bare sid
# content, 0600 mode preserved.
M569_AC_FAIL=0
m569_two_sid
run_cli_env "INTERCOM_SID=$M569_SIDE" "$INTERCOM" away on
echo "--- exhibit AC4 re-pin: rc=$C_RC out=[$C_OUT] away_sid=[$(m569_sid_bytes)] mode=$(stat -c %a "$STATE_ROOT/state/away_sid" 2>/dev/null) tmp_leftover=[$(find "$STATE_ROOT/state" -maxdepth 1 -name '.*' -type f 2>/dev/null | tr '\n' ' ')] ---"
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "away: on" ] \
  && [ "$(m569_sid_bytes)" = "$M569_SIDE" ] \
  && [ "$(stat -c %a "$STATE_ROOT/state/away_sid" 2>/dev/null)" = "600" ] \
  && [ -f "$STATE_ROOT/state/away" ] \
  && [ -z "$(find "$STATE_ROOT/state" -maxdepth 1 -name '.*' -type f 2>/dev/null)" ]; then
  m569_ok "AC4 away on re-pins over a different sid (atomic 0600 bare-sid publish)"
else
  m569_bad "AC4 re-pin: rc=$C_RC out=[$C_OUT] away_sid=[$(m569_sid_bytes)] mode=$(stat -c %a "$STATE_ROOT/state/away_sid" 2>/dev/null) err=$C_ERR"
  M569_AC_FAIL=1
fi
echo "VERIFY exit=$M569_AC_FAIL"

# AC5 — away off removes only state/away and keeps state/away_sid (bytes and
# mode unchanged; CDT-535 behavior preserved).
M569_AC_FAIL=0
m569_two_sid
cp "$STATE_ROOT/state/away_sid" "$M569_TMP/ac5.pre"
run_cli "$INTERCOM" away off
echo "--- exhibit AC5 off: rc=$C_RC out=[$C_OUT] away=$([ -f "$STATE_ROOT/state/away" ] && echo present || echo absent) away_sid=[$(m569_sid_bytes)] cmp=$(cmp -s "$M569_TMP/ac5.pre" "$STATE_ROOT/state/away_sid" && echo identical || echo CHANGED) mode=$(stat -c %a "$STATE_ROOT/state/away_sid" 2>/dev/null) ---"
if [ "$C_RC" -eq 0 ] && [ "$C_OUT" = "away: off" ] \
  && [ ! -f "$STATE_ROOT/state/away" ] \
  && cmp -s "$M569_TMP/ac5.pre" "$STATE_ROOT/state/away_sid" \
  && [ "$(stat -c %a "$STATE_ROOT/state/away_sid" 2>/dev/null)" = "600" ]; then
  m569_ok "AC5 away off removes only state/away and keeps away_sid"
else
  m569_bad "AC5 off: rc=$C_RC out=[$C_OUT] away=$([ -f "$STATE_ROOT/state/away" ] && echo present || echo absent) away_sid=[$(m569_sid_bytes)] mode=$(stat -c %a "$STATE_ROOT/state/away_sid" 2>/dev/null)"
  M569_AC_FAIL=1
fi
echo "VERIFY exit=$M569_AC_FAIL"

# AC6 — away behavior otherwise unchanged: away status reads state/away (not
# away_sid), the config schema stays 1, and the new code paths never print
# the bot token.
M569_AC_FAIL=0
m569_two_sid
run_cli "$INTERCOM" away status
M569_STATUS_ON="$C_OUT"; M569_ON_RC=$C_RC
run_cli "$INTERCOM" away off
run_cli "$INTERCOM" away status
M569_STATUS_OFF="$C_OUT"; M569_OFF_RC=$C_RC
printf '{"schema": 1, "members": {}}\n' > "$STATE_ROOT/config.json"
run_cli "$INTERCOM" send --sid "$M569_OWNER" "schema stays 1 under the owner pin"
M569_SCHEMA=$(jq -r '.schema // "missing"' "$STATE_ROOT/config.json" 2>/dev/null)
echo "--- exhibit AC6 status: on=[$M569_STATUS_ON] on_rc=$M569_ON_RC off=[$M569_STATUS_OFF] off_rc=$M569_OFF_RC schema=$M569_SCHEMA away_sid=[$(m569_sid_bytes)] ---"
if [ "$M569_ON_RC" -eq 0 ] && [ "$M569_STATUS_ON" = "away: on" ] \
  && [ "$M569_OFF_RC" -eq 0 ] && [ "$M569_STATUS_OFF" = "away: off" ] \
  && [ "$M569_SCHEMA" = "1" ] \
  && ! grep -qF "$TEST_TOKEN" "$STATE_ROOT/state/away_sid" "$STATE_ROOT/state/away" "$ERRF" 2>/dev/null \
  && ! grep -qF "$SENTINEL" "$STATE_ROOT/state/away_sid" "$STATE_ROOT/state/away" "$ERRF" 2>/dev/null; then
  m569_ok "AC6 away status reads the file + schema 1 + token-free"
else
  m569_bad "AC6 status/schema/token: on=[$M569_STATUS_ON] on_rc=$M569_ON_RC off=[$M569_STATUS_OFF] off_rc=$M569_OFF_RC schema=$M569_SCHEMA"
  M569_AC_FAIL=1
fi
echo "VERIFY exit=$M569_AC_FAIL"

echo "CDT-569 away-sid owner-pin bundle: $M569_PASS passed, $M569_FAIL failed"
echo "VERIFY exit=$M569_FAIL"

# ---- CDT-570: send summary-downgrade notice + --no-summary refuse (AC1-AC5) ----
# Hermetic send fixtures per the CDT-569 pattern: one INTERCOM_STATE_ROOT per
# case, schema-1 config so the threshold is explicit. ~1200-char text sits above
# concise_threshold=1024; ~900 sits under; a 1024-char text pins the "at" edge.
# Each AC section ends with its VERIFY exit= marker; the bundle ends with the
# aggregate. AC5 is asserted here by source-check; docs-drift is the canonical
# verifier (SPEC-038 § CDT-570).

M570_PASS=0
M570_FAIL=0
M570_AC_FAIL=0
m570_ok()  { M570_PASS=$((M570_PASS + 1)); PASS=$((PASS + 1)); echo "PASS: $1"; }
m570_bad() { M570_FAIL=$((M570_FAIL + 1)); FAIL=$((FAIL + 1)); echo "FAIL: $1" >&2; }

M570_TMP="$HERMETIC_ROOT/m570"
mkdir -m 700 -p "$M570_TMP"

m570_fresh() { # fresh state + schema-1 config (concise_threshold 1024)
  fresh_case
  seed_token
  base_config "111" > "$STATE_ROOT/config.json"
}
m570_snap() { find "$STATE_ROOT/spool/$1/outbox" -type f 2>/dev/null | sort; }

m570_long=""; m570_mid=""; m570_at=""
i=0
while [ "$i" -lt 120 ]; do m570_long="${m570_long}0123456789"; i=$((i + 1)); done # 1200 chars
i=0
while [ "$i" -lt 90 ]; do m570_mid="${m570_mid}abcdefghij"; i=$((i + 1)); done   #  900 chars
i=0
while [ "$i" -lt 102 ]; do m570_at="${m570_at}0123456789"; i=$((i + 1)); done    # 1020...
m570_at="${m570_at}abcd"                                                          # 1024 chars

# AC1 — a send above concise_threshold without an explicit --summary prints
# exactly one stderr notice naming the threshold and still records via the
# summary path: record carries summary, text stays intact, verb exits 0.
M570_AC_FAIL=0
m570_fresh
run_cli "$INTERCOM" send --sid main "$m570_long"
M570_REC="$C_OUT"; M570_RC=$C_RC; M570_ERR_1024="$C_ERR"
M570_NOTICE="intercom: text exceeds concise_threshold=1024; sent a summary instead of the full text"
echo "--- exhibit AC1 rc=$M570_RC notice=[$C_ERR] stdout=[$M570_REC] threshold=1024 summary_len=$(jq -r '.summary | length' "$M570_REC" 2>/dev/null) text_len=$(jq -r '.text | length' "$M570_REC" 2>/dev/null) ---"
# Capture the default-threshold record's fields before the second fixture wipes it.
M570_SUM_LEN=$(jq -r '.summary | length' "$M570_REC" 2>/dev/null)
M570_TXT_LEN=$(jq -r '.text | length' "$M570_REC" 2>/dev/null)
M570_IN_MAIN=0
[ "${M570_REC%/*}" = "$STATE_ROOT/spool/main/outbox" ] && M570_IN_MAIN=1
# Threshold-from-config interplay: the notice names the configured value, not 1024.
m570_fresh
cfg_edit "$STATE_ROOT/config.json" '.concise_threshold = 10'
run_cli "$INTERCOM" send --sid main "$m570_mid"
M570_REC10="$C_OUT"; M570_RC10=$C_RC
echo "--- exhibit AC1 config-threshold rc=$M570_RC10 notice=[$C_ERR] threshold=10 summary_len=$(jq -r '.summary | length' "$M570_REC10" 2>/dev/null) ---"
if [ "$M570_RC" -eq 0 ] && [ "$M570_IN_MAIN" -eq 1 ] \
  && [ "$M570_ERR_1024" = "$M570_NOTICE" ] \
  && [ "$M570_SUM_LEN" -eq 280 ] \
  && [ "$M570_TXT_LEN" -eq 1200 ] \
  && [ "$M570_RC10" -eq 0 ] && [ "$C_ERR" = "intercom: text exceeds concise_threshold=10; sent a summary instead of the full text" ] \
  && [ "$(jq -r 'has("summary")' "$M570_REC10")" = "true" ]; then
  m570_ok "AC1 above-threshold send without --summary: one stderr notice naming the threshold, summary-path record, exit 0"
else
  m570_bad "AC1 notice/downgrade: rc=$M570_RC err=[$M570_ERR_1024] rec=$M570_REC rc10=$M570_RC10 err10=[$C_ERR]"
  M570_AC_FAIL=1
fi
echo "VERIFY exit=$M570_AC_FAIL"

# AC2 — send --summary prints no downgrade notice (no notice bytes on stdout
# or stderr) and the record carries the explicit summary.
M570_AC_FAIL=0
m570_fresh
run_cli "$INTERCOM" send --sid main --summary "hand written" "$m570_long"
M570_REC="$C_OUT"; M570_RC=$C_RC
echo "--- exhibit AC2 rc=$M570_RC stderr_bytes=${#C_ERR} stdout_notice=$(printf '%s' "$C_OUT" | grep -c 'intercom:' || true) summary=[$(jq -r '.summary' "$M570_REC" 2>/dev/null)] ---"
if [ "$M570_RC" -eq 0 ] && [ -f "$M570_REC" ] \
  && [ -z "$C_ERR" ] \
  && ! printf '%s' "$C_OUT" | grep -q 'intercom:' \
  && [ "$(jq -r '.summary' "$M570_REC")" = "hand written" ]; then
  m570_ok "AC2 explicit --summary: zero notice bytes on stdout or stderr, record carries the explicit summary"
else
  m570_bad "AC2 explicit summary: rc=$M570_RC err=[$C_ERR] out=[$C_OUT] summary=[$(jq -r '.summary' "$M570_REC" 2>/dev/null)]"
  M570_AC_FAIL=1
fi
echo "VERIFY exit=$M570_AC_FAIL"

# AC3 — a send at or under concise_threshold prints no notice and delivers the
# full text: record has no summary key (CDT-535/AC9 below-threshold behavior).
M570_AC_FAIL=0
m570_fresh
run_cli "$INTERCOM" send --sid main "$m570_mid"
M570_REC_UNDER="$C_OUT"; M570_RC_UNDER=$C_RC; M570_ERR_UNDER="$C_ERR"
run_cli "$INTERCOM" send --sid main "$m570_at"
M570_REC_AT="$C_OUT"; M570_RC_AT=$C_RC; M570_ERR_AT="$C_ERR"
M570_OUT_NOTICE_UNDER=$(printf '%s' "$M570_REC_UNDER" | grep -c 'text exceeds' || true)
M570_OUT_NOTICE_AT=$(printf '%s' "$M570_REC_AT" | grep -c 'text exceeds' || true)
echo "--- exhibit AC3 under rc=$M570_RC_UNDER stderr_bytes=${#M570_ERR_UNDER} stdout_notice=$M570_OUT_NOTICE_UNDER has_summary=$(jq -r 'has("summary")' "$M570_REC_UNDER" 2>/dev/null) text_len=$(jq -r '.text | length' "$M570_REC_UNDER" 2>/dev/null) | at rc=$M570_RC_AT stderr_bytes=${#M570_ERR_AT} stdout_notice=$M570_OUT_NOTICE_AT has_summary=$(jq -r 'has("summary")' "$M570_REC_AT" 2>/dev/null) text_len=$(jq -r '.text | length' "$M570_REC_AT" 2>/dev/null) ---"
if [ "$M570_RC_UNDER" -eq 0 ] && [ -z "$M570_ERR_UNDER" ] \
  && [ "$M570_OUT_NOTICE_UNDER" -eq 0 ] \
  && [ "$(jq -r 'has("summary")' "$M570_REC_UNDER")" = "false" ] \
  && [ "$(jq -r '.text | length' "$M570_REC_UNDER")" -eq 900 ] \
  && [ "$M570_RC_AT" -eq 0 ] && [ -z "$M570_ERR_AT" ] \
  && [ "$M570_OUT_NOTICE_AT" -eq 0 ] \
  && [ "$(jq -r 'has("summary")' "$M570_REC_AT")" = "false" ] \
  && [ "$(jq -r '.text | length' "$M570_REC_AT")" -eq 1024 ]; then
  m570_ok "AC3 at-or-under threshold: no notice on stdout or stderr, full text, record has no summary"
else
  m570_bad "AC3 under/at: rc=$M570_RC_UNDER err=[$M570_ERR_UNDER] out_notice=$M570_OUT_NOTICE_UNDER rec=$M570_REC_UNDER rc_at=$M570_RC_AT err_at=[$M570_ERR_AT] out_notice_at=$M570_OUT_NOTICE_AT rec_at=$M570_REC_AT"
  M570_AC_FAIL=1
fi
echo "VERIFY exit=$M570_AC_FAIL"

# AC4 — --no-summary refuses above the threshold: exit 1, actionable stderr
# naming the threshold, no outbox record (spool byte-identical); at/under the
# threshold it sends the full text normally; --summary conflict is a usage
# error (exit 2) writing nothing.
M570_AC_FAIL=0
m570_fresh
m570_snap main > "$M570_TMP/ac4.pre"
run_cli "$INTERCOM" send --sid main --no-summary "$m570_long"
M570_RC_REFUSE=$C_RC; M570_ERR_REFUSE="$C_ERR"; M570_OUT_REFUSE="$C_OUT"
m570_snap main > "$M570_TMP/ac4.post"
# Threshold-from-config interplay: the refuse line names the configured value.
m570_fresh
cfg_edit "$STATE_ROOT/config.json" '.concise_threshold = 10'
run_cli "$INTERCOM" send --sid main --no-summary "$m570_mid"
M570_RC_REFUSE10=$C_RC; M570_ERR_REFUSE10="$C_ERR"
m570_fresh
run_cli "$INTERCOM" send --sid main --no-summary "$m570_mid"
M570_REC_OK="$C_OUT"; M570_RC_OK=$C_RC; M570_ERR_OK="$C_ERR"
# Capture the under record's fields before the at-edge fixture wipes its spool.
M570_OK_SUM=$(jq -r 'has("summary")' "$M570_REC_OK" 2>/dev/null)
M570_OK_LEN=$(jq -r '.text | length' "$M570_REC_OK" 2>/dev/null)
m570_snap main > "$M570_TMP/ac4.mid"
run_cli "$INTERCOM" send --sid main --no-summary --summary "both" "$m570_mid"
M570_RC_BOTH=$C_RC
m570_snap main > "$M570_TMP/ac4.post2"
# At-edge --no-summary: 1024 chars == threshold sends the full text normally.
m570_fresh
run_cli "$INTERCOM" send --sid main --no-summary "$m570_at"
M570_REC_ATOK="$C_OUT"; M570_RC_ATOK=$C_RC; M570_ERR_ATOK="$C_ERR"
M570_ATOK_OUT_NOTICE=$(printf '%s' "$M570_REC_ATOK" | grep -c 'text exceeds' || true)
echo "--- exhibit AC4 refuse rc=$M570_RC_REFUSE stderr=[$M570_ERR_REFUSE] stdout=[$M570_OUT_REFUSE] outbox_cmp=$(cmp -s "$M570_TMP/ac4.pre" "$M570_TMP/ac4.post" && echo identical || echo CHANGED) | refuse_cfg rc=$M570_RC_REFUSE10 stderr=[$M570_ERR_REFUSE10] | under rc=$M570_RC_OK has_summary=$M570_OK_SUM text_len=$M570_OK_LEN | at rc=$M570_RC_ATOK stderr_bytes=${#M570_ERR_ATOK} has_summary=$(jq -r 'has("summary")' "$M570_REC_ATOK" 2>/dev/null) text_len=$(jq -r '.text | length' "$M570_REC_ATOK" 2>/dev/null) stdout_notice=$M570_ATOK_OUT_NOTICE | both rc=$M570_RC_BOTH outbox_cmp2=$(cmp -s "$M570_TMP/ac4.mid" "$M570_TMP/ac4.post2" && echo identical || echo CHANGED) ---"
if [ "$M570_RC_REFUSE" -eq 1 ] \
  && [ "$M570_ERR_REFUSE" = "intercom: send refused: text exceeds concise_threshold=1024; pass --summary to allow the summary downgrade" ] \
  && [ -z "$M570_OUT_REFUSE" ] \
  && cmp -s "$M570_TMP/ac4.pre" "$M570_TMP/ac4.post" \
  && [ "$M570_RC_REFUSE10" -eq 1 ] \
  && [ "$M570_ERR_REFUSE10" = "intercom: send refused: text exceeds concise_threshold=10; pass --summary to allow the summary downgrade" ] \
  && [ "$M570_RC_OK" -eq 0 ] && [ -z "$M570_ERR_OK" ] \
  && [ "$M570_OK_SUM" = "false" ] \
  && [ "$M570_OK_LEN" -eq 900 ] \
  && [ "$M570_RC_ATOK" -eq 0 ] && [ -z "$M570_ERR_ATOK" ] \
  && [ "$(jq -r 'has("summary")' "$M570_REC_ATOK")" = "false" ] \
  && [ "$(jq -r '.text | length' "$M570_REC_ATOK")" -eq 1024 ] \
  && [ "$M570_ATOK_OUT_NOTICE" -eq 0 ] \
  && [ "$M570_RC_BOTH" -eq 2 ] \
  && cmp -s "$M570_TMP/ac4.mid" "$M570_TMP/ac4.post2"; then
  m570_ok "AC4 --no-summary refuses above threshold (rc 1, threshold stderr, spool byte-identical), sends full text at/under, and --summary conflict exits 2"
else
  m570_bad "AC4 refuse/under/conflict: refuse_rc=$M570_RC_REFUSE err=[$M570_ERR_REFUSE] cfg_rc=$M570_RC_REFUSE10 under_rc=$M570_RC_OK at_rc=$M570_RC_ATOK at_err=[$M570_ERR_ATOK] at_out_notice=$M570_ATOK_OUT_NOTICE both_rc=$M570_RC_BOTH"
  M570_AC_FAIL=1
fi
echo "VERIFY exit=$M570_AC_FAIL"

# AC5 — SKILL.md § Verbs documents the away send length contract and § Outbox
# delivery contract names the downgrade notice and the refuse mode (canonical
# verifier: bash skills/docs-drift/test.sh).
M570_AC_FAIL=0
M570_SKILL="$PLUGIN_ROOT/skills/intercom/SKILL.md"
echo "--- exhibit AC5 skill_md=[$M570_SKILL] needles=$(grep -cF -- '--no-summary' "$M570_SKILL" 2>/dev/null) ---"
for M570_NEEDLE in \
  'keep the text under `concise_threshold`' \
  'pass an explicit `--summary`' \
  '`--no-summary`' \
  'sent a summary instead of the full text' \
  'refuses the downgrade'; do
  if grep -qF "$M570_NEEDLE" "$M570_SKILL" 2>/dev/null; then
    PASS=$((PASS + 1))
  else
    FAIL=$((FAIL + 1)); echo "FAIL: AC5 SKILL.md contract needle missing: $M570_NEEDLE" >&2
    M570_AC_FAIL=1
  fi
done
if [ "$M570_AC_FAIL" -eq 0 ]; then
  m570_ok "AC5 SKILL.md documents the away send length contract and the Outbox notice + refuse mode"
fi
echo "VERIFY exit=$M570_AC_FAIL"

echo "CDT-570 send-summary-notice bundle: $M570_PASS passed, $M570_FAIL failed"
echo "VERIFY exit=$M570_FAIL"


# ---- AC5: /setup slack is a zero-write stub --------------------------------------

slack_fence="$HERMETIC_ROOT/slack-fence.sh"
awk '
  /^## Sub: .*slack/ {insec=1; next}
  insec && /^## / {insec=0}
  insec && /^```bash$/ {inblock=1; next}
  inblock && /^```$/ {exit}
  inblock {print}
' "$SETUP_MD" > "$slack_fence"
if [ -s "$slack_fence" ] && grep -q "Slack ships in v1.1/v2." "$slack_fence"; then
  ac5dir="$HERMETIC_ROOT/ac5"
  mkdir -p "$ac5dir"
  out=$(HOME="$ac5dir" INTERCOM_STATE_ROOT="$ac5dir/state" bash "$slack_fence" 2>&1)
  rc=$?
  if [ "$rc" -eq 0 ] && [ "$out" = "Slack ships in v1.1/v2." ] && [ -z "$(ls -A "$ac5dir")" ]; then
    ok "AC5 /setup slack stub: exact notice, exit 0, zero state writes"
  else
    bad "AC5 slack stub: rc=$rc out=[$out] writes=[$(ls -A "$ac5dir")]"
  fi
else
  bad "AC5 could not extract the slack fence from skills/setup/SKILL.md"
fi

# ---- AC1: setup-telegram token hygiene -------------------------------------------

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "Alexander" "" | bash "$SETUP" 2>&1)
rc=$?
tokfile="$HOME/.config/telegram/bot_token"
tokdir="$HOME/.config/telegram"
if [ -f "$tokfile" ] && [ "$(stat -c %a "$tokfile")" = "600" ] && [ "$(stat -c %a "$tokdir")" = "700" ]; then
  ok "AC1 token file written 0600 with a 0700 parent"
else
  bad "AC1 token modes: file=[$(stat -c %a "$tokfile" 2>/dev/null)] dir=[$(stat -c %a "$tokdir" 2>/dev/null)] rc=$rc out=$out"
fi

fresh_case
mkdir -m 755 -p "$tokdir"
put_resp_file "getMe" "$FIXTURES/getme-rejected.json"
out=$(printf '%s\n' "$TEST_TOKEN" "Alexander" "" | bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 1 ] && [ "$(stat -c %a "$tokdir")" = "700" ] && printf '%s' "$out" | grep -q "getMe"; then
  ok "AC1 pre-existing loose parent tightened to 700; getMe rejection dies before state"
else
  bad "AC1 loose parent: rc=$rc dir=$(stat -c %a "$tokdir") out=$out"
fi
if [ -z "$(ls -A "$STATE_ROOT")" ]; then
  ok "AC1 getMe failure writes no state beyond the token file"
else
  bad "AC1 getMe failure created state: $(ls -A "$STATE_ROOT")"
fi

fresh_case
rm -rf "$HOME/.config"
out=$(printf '\n' | bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 1 ] && printf '%s' "$out" | grep -q "empty token" && [ ! -f "$tokfile" ]; then
  ok "AC1 empty token refused; no token file written"
else
  bad "AC1 empty token: rc=$rc out=$out"
fi

# ---- AC1: setup re-run guard keeps an existing config ----------------------------

fresh_case
base_config "197372681" > "$STATE_ROOT/config.json"
cfg_before=$(cat "$STATE_ROOT/config.json")
: > "$CALLS_LOG"
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && printf '%s' "$out" | grep -q "keeping existing config" \
  && [ "$(cat "$STATE_ROOT/config.json")" = "$cfg_before" ] && [ ! -s "$CALLS_LOG" ]; then
  ok "AC1 re-run guard: decline keeps config and makes no API calls"
else
  bad "AC1 re-run guard: rc=$rc out=$out"
fi

# ---- AC1: pairing happy path ----------------------------------------------------

fresh_case
seed_token
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "Alexander" "" | bash "$SETUP" 2>&1)
rc=$?
cfg="$STATE_ROOT/config.json"
if [ "$rc" -eq 0 ] && [ -f "$cfg" ] && [ "$(jq -r '.members | length' "$cfg")" -eq 1 ] \
  && [ -f "$STATE_ROOT/topics.json" ] && [ "$(jq -c '.' "$STATE_ROOT/topics.json")" = "{}" ] \
  && [ -f "$STATE_ROOT/state/seen.tsv" ] \
  && case "$(offset_val)" in ''|*[!0-9]*) false ;; *) true ;; esac \
  && [ "$(calls_count editForumTopic)" = "0" ] \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN"; then
  ok "AC1 pairing completes: one-member config, empty topics.json, seen/offset written, harness prompt token-free"
else
  bad "AC1 pairing completion: rc=$rc topics=$(cat "$STATE_ROOT/topics.json" 2>/dev/null) out=$out"
fi

arm=$(printf '%s\n' "$out" | awk '/--- BEGIN /,/--- END /')
arm_bytes=$(printf '%s' "$arm" | wc -c | tr -d ' ')
arm_ok=1
if ! printf '%s' "$arm" | grep -qF "$HERE/watch.sh"; then
  arm_ok=0
  bad "CDT-512-C1 AC5 arming block missing absolute watch.sh path"
fi
if ! printf '%s' "$arm" | grep -Eq 'every (3[0-9]|[45][0-9]|60) seconds'; then
  arm_ok=0
  bad "CDT-512-C1 AC5 arming block missing 30–60s cadence"
fi
if ! printf '%s' "$arm" | grep -qi 'grok' || ! printf '%s' "$arm" | grep -qi 'silent watcher'; then
  arm_ok=0
  bad "CDT-512-C1 AC5 arming block missing Grok silent watcher"
fi
if ! printf '%s' "$arm" | grep -q 'CronCreate' || ! printf '%s' "$arm" | grep -qi 'parent turn'; then
  arm_ok=0
  bad "CDT-512-C1 AC5 arming block missing Claude CronCreate-if-zero-parent-turn"
fi
if ! printf '%s' "$arm" | grep -qi 'grok' || ! printf '%s' "$arm" | grep -q 'CronCreate'; then
  arm_ok=0
  bad "CDT-512-C1 AC5 CronCreate must not be the sole arming instruction"
fi
if [ "$arm_bytes" -gt 4096 ]; then
  arm_ok=0
  bad "CDT-512-C1 AC5 arming block is $arm_bytes bytes (cap 4096)"
fi
if printf '%s' "$arm" | grep -qF "$TEST_TOKEN" || printf '%s' "$arm" | grep -qF "$SENTINEL"; then
  arm_ok=0
  bad "CDT-512-C1 AC5/AC6 sentinel or token in arming block"
fi
if printf '%s' "$arm" | grep -q 'watch-intercom.sh'; then
  arm_ok=0
  bad "CDT-512-C1 AC5 arming block instructs watch-intercom.sh"
fi
[ "$arm_ok" -eq 1 ] && ok "CDT-512-C1 AC5 host-aware arming block (abs watch.sh, 30–60s, Grok+Claude, ≤4KiB, token-free)"

wi_hits=$(find "$PLUGIN_ROOT" -name 'watch-intercom.sh' ! -path '*/.git/*' 2>/dev/null || true)
if [ -n "$wi_hits" ]; then
  bad "CDT-512-C1 AC7 watch-intercom.sh present in plugin tree: $wi_hits"
else
  ok "CDT-512-C1 AC7 no watch-intercom.sh in plugin tree"
fi

# ---- AC2: unpaired bot relays nothing --------------------------------------------

fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/state"
printf '100\n' > "$STATE_ROOT/state/offset"
run_poller
if [ "$P_RC" -eq 0 ] && [ ! -d "$STATE_ROOT/spool" ] && [ ! -f "$STATE_ROOT/topics.json" ] \
  && [ ! -f "$STATE_ROOT/state/heartbeat" ] && [ "$(offset_val)" = "100" ] \
  && [ ! -s "$CALLS_LOG" ]; then
  ok "AC2 unpaired (no config.json): exit 0, zero artifacts, no fetch"
else
  bad "AC2 unpaired: rc=$P_RC calls=[$(cat "$CALLS_LOG")] spool=$([ -d "$STATE_ROOT/spool" ] && echo yes || echo no)"
fi

fresh_case
seed_token
printf '{"schema": 1, "members": {}}\n' > "$STATE_ROOT/config.json"
mkdir -m 700 -p "$STATE_ROOT/state"
printf '100\n' > "$STATE_ROOT/state/offset"
run_poller
if [ "$P_RC" -eq 0 ] && [ ! -d "$STATE_ROOT/spool" ] && [ ! -s "$CALLS_LOG" ]; then
  ok "AC2 unpaired (empty members): silent no-op"
else
  bad "AC2 empty members: rc=$P_RC"
fi

fresh_case
seed_token
printf 'not json at all\n' > "$STATE_ROOT/config.json"
mkdir -m 700 -p "$STATE_ROOT/state"
printf '100\n' > "$STATE_ROOT/state/offset"
run_poller
if [ "$P_RC" -eq 0 ] && [ ! -d "$STATE_ROOT/spool" ]; then
  ok "AC2 unpaired (invalid JSON config): fail-closed no-op"
else
  bad "AC2 invalid config: rc=$P_RC"
fi

# ---- AC3: allowlist fail-closed, non-numeric keys ignored -------------------------

fresh_case
seed_paired "197372681"
cfg_edit "$STATE_ROOT/config.json" '.members["not-numeric"] = {name: "N", role: "member"}'
put_resp "getUpdates" "$(result_body "$(upd_msg 300 999999 "stranger")" "$(upd_msg 301 197372681 "from owner")")"
run_poller
if [ "$P_RC" -eq 0 ] \
  && printf '%s' "$P_ERR" | grep -q "not numeric" \
  && [ "$(inbox_n main)" = "1" ] \
  && [ "$(jq -r '.update_id' "$(inbox_files main)")" = "301" ] \
  && [ "$(offset_val)" = "302" ] \
  && [ "$(ls "$STATE_ROOT/spool")" = "main" ]; then
  ok "AC3 stranger chat ignored with zero artifacts; allowlisted id relays; non-numeric key warned and ignored"
else
  bad "AC3 fail-closed: rc=$P_RC err=$P_ERR inbox=$(inbox_n main)"
fi

# ---- AC4: sentinel token never leaks ----------------------------------------------

fresh_case
seed_token "$SENTINEL"
base_config "197372681" > "$STATE_ROOT/config.json"
mkdir -m 700 -p "$STATE_ROOT/state"
printf '100\n' > "$STATE_ROOT/state/offset"
: > "$STATE_ROOT/state/seen.tsv"
date +%s > "$STATE_ROOT/state/heartbeat"
printf '{"general": {"thread_id": 100, "title": "General"}}\n' > "$STATE_ROOT/topics.json"
printf 'attachment body\n' > "$HERMETIC_ROOT/att.txt"
put_outbox "main" "status update" "status" "$HERMETIC_ROOT/att.txt"
put_pending "proj" "q_esc" "expired question" "$(( $(date +%s) - 3600 ))"
put_resp "getUpdates" "$(result_body "$(upd_msg 100 197372681 "relay me")")"
put_resp_file "createForumTopic" "$FIXTURES/createforumtopic-ok.json"
export CURL_STDERR_ECHO=1
run_poller
unset CURL_STDERR_ECHO
leak=""
grep -rlF "$SENTINEL" "$STATE_ROOT" >/dev/null 2>&1 && leak="$leak state-root"
grep -qF "$SENTINEL" "$ARGV_LOG" 2>/dev/null && leak="$leak curl-argv"
grep -qF "$SENTINEL" "$CALLS_LOG" 2>/dev/null && leak="$leak calls-log"
printf '%s' "$P_OUT" | grep -qF "$SENTINEL" && leak="$leak poller-stdout"
printf '%s' "$P_ERR" | grep -qF "$SENTINEL" && leak="$leak poller-stderr"
if [ -z "$leak" ]; then
  ok "AC4 sentinel token absent from every written file and from curl argv"
else
  bad "AC4 sentinel leaked to:$leak"
fi
if printf '%s' "$P_ERR" | grep -q "\[scrubbed\]"; then
  ok "AC4 curl stderr scrubbed before re-emission"
else
  bad "AC4 stderr scrub missing: $P_ERR"
fi
nonstdin=$(grep -c -v 'stdin-config$' "$CALLS_LOG" || true)
argvk=1
grep -Fx 'argv: -K' "$ARGV_LOG" >/dev/null || argvk=0
grep -Fx 'argv: -' "$ARGV_LOG" >/dev/null || argvk=0
if [ "$nonstdin" = "0" ] && [ "$argvk" -eq 1 ]; then
  ok "AC4 every request URL travels via the -K - stdin config, never argv"
else
  bad "AC4 transport path: nonstdin=$nonstdin argvk=$argvk calls=[$(cat "$CALLS_LOG")]"
fi

# CDT-512-C1 AC6: sentinel absent from adapter stdout (and not passed as argv)
fresh_case
seed_token "$SENTINEL"
base_config "197372681" > "$STATE_ROOT/config.json"
mkdir -m 700 -p "$STATE_ROOT/state"
printf '100\n' > "$STATE_ROOT/state/offset"
: > "$STATE_ROOT/state/seen.tsv"
date +%s > "$STATE_ROOT/state/heartbeat"
printf '{"general": {"thread_id": 100, "title": "General"}}\n' > "$STATE_ROOT/topics.json"
put_resp "getUpdates" '{"ok":true,"result":[]}'
export CURL_STDERR_ECHO=1
run_watch
unset CURL_STDERR_ECHO
aleak=""
printf '%s' "$W_OUT" | grep -qF "$SENTINEL" && aleak="$aleak adapter-stdout"
printf '%s' "$W_ERR" | grep -qF "$SENTINEL" && aleak="$aleak adapter-stderr"
grep -qF "$SENTINEL" "$ARGV_LOG" 2>/dev/null && aleak="$aleak curl-argv"
if [ -z "$aleak" ] && [ "${W_RC:-1}" -eq 0 ]; then
  ok "CDT-512-C1 AC6 sentinel absent from adapter stdout/stderr and curl argv"
else
  bad "CDT-512-C1 AC6 adapter sentinel leaked to:$aleak rc=${W_RC-unset}"
fi

# ---- AC6/AC7/AC10: thread-mapped delivery, no cross-delivery, no pickup typing ----
# CDT-529: mapped delivery requires an ACTIVE sid, so sess-a/sess-b hold pending.

fresh_case
seed_paired "197372681"
cfg_edit "$STATE_ROOT/topics.json" '.["sess-a"] = {thread_id: 201, title: "sess-a"} | .["sess-b"] = {thread_id: 202, title: "sess-b"}'
put_pending "sess-a" "q_ra" "a active" "$(date +%s)"
put_pending "sess-b" "q_rb" "b active" "$(date +%s)"
put_resp "getUpdates" "$(result_body \
  "$(upd_msg 300 197372681 "for a" 201)" \
  "$(upd_msg 301 197372681 "for b" 202)" \
  "$(upd_msg 302 197372681 "general traffic" 100)" \
  "$(upd_msg 303 197372681 "plain chat")")"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n sess-a)" = "1" ] && [ "$(jq -r '.update_id' "$(inbox_files sess-a)")" = "300" ] \
  && [ "$(inbox_n sess-b)" = "1" ] && [ "$(jq -r '.update_id' "$(inbox_files sess-b)")" = "301" ] \
  && [ "$(inbox_n main)" = "2" ] \
  && [ "$(offset_val)" = "304" ] && [ "$(seen_n)" = "4" ]; then
  ok "AC6/AC7 mapped active sids each get only their thread's update; general and plain chat reach default_session"
else
  bad "AC6/AC7/AC8 routing: rc=$P_RC a=$(inbox_n sess-a) b=$(inbox_n sess-b) main=$(inbox_n main)"
fi
if [ "$(calls_count sendChatAction)" = "0" ]; then
  ok "AC10 inbound pickup sends no sendChatAction typing"
else
  bad "AC10 pickup typing: sendChatAction=$(calls_count sendChatAction) want 0"
fi

# ---- AC10 send path: typing immediately before sendMessage on outbox drain --------

fresh_case
seed_paired "197372681"
run_cli "$INTERCOM" send --sid main "composing reply"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(calls_count sendMessage)" = "1" ] \
  && [ "$(calls_count sendChatAction)" = "1" ] \
  && typing_before_each_send \
  && grep -Fq 'text=composing reply' "$ARGV_LOG"; then
  ok "AC10 outbox drain sends typing once immediately before sendMessage"
else
  bad "AC10 send-path typing: rc=$P_RC action=$(calls_count sendChatAction) sends=$(calls_count sendMessage) err=$P_ERR"
fi

# ---- AC8: default-session replies return to the general topic ---------------------

run_cli "$INTERCOM" send --sid main "walkie reply"
run_poller
if [ "$P_RC" -eq 0 ] && grep -Fq 'text=walkie reply' "$ARGV_LOG" \
  && grep -Fq 'message_thread_id=100' "$ARGV_LOG"; then
  ok "AC8 reply for the default session goes back to the general topic thread"
else
  bad "AC8 reply routing: rc=$P_RC err=$P_ERR"
fi

# ---- AC9: longread is one summary + one document, never chunk-split ----------------

fresh_case
seed_paired "197372681"
cfg_edit "$STATE_ROOT/topics.json" '.["lr"] = {thread_id: 202, title: "lr"}'
long_text=""
i=0
while [ "$i" -lt 300 ]; do
  long_text="${long_text}0123456789"
  i=$((i + 1))
done
put_outbox "lr" "$long_text" "short summary"
put_resp "getUpdates" '{"ok":true,"result":[]}'
run_poller
recs_left=$(find "$STATE_ROOT/spool/lr/outbox" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')
if [ "$P_RC" -eq 0 ] \
  && [ "$(calls_count sendMessage)" = "1" ] && [ "$(calls_count sendDocument)" = "1" ] \
  && grep -Fq 'text=short summary' "$ARGV_LOG" \
  && [ "$recs_left" = "0" ]; then
  ok "AC9 3000-char outbound: exactly one <=280-char sendMessage + one sendDocument, never chunked; record deleted on 2xx"
else
  bad "AC9 longread delivery: rc=$P_RC sends=$(calls_count sendMessage) docs=$(calls_count sendDocument) err=$P_ERR"
fi

# ---- AC11: outbound notification auto-creates the session topic --------------------

fresh_case
seed_paired "197372681"
put_outbox "fresh-sid" "notify text"
put_resp "getUpdates" '{"ok":true,"result":[]}'
put_resp_file "createForumTopic" "$FIXTURES/createforumtopic-ok.json"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(calls_count createForumTopic)" = "1" ] \
  && [ "$(jq -r '.["fresh-sid"].thread_id' "$STATE_ROOT/topics.json")" = "777" ] \
  && grep -Fq 'name=fresh-sid' "$ARGV_LOG" \
  && grep -Fq 'message_thread_id=777' "$ARGV_LOG" \
  && grep -Fq 'text=notify text' "$ARGV_LOG" \
  && [ "$(find "$STATE_ROOT/spool/fresh-sid/outbox" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')" = "0" ]; then
  ok "AC11 first outbound auto-creates the topic, records it, and delivers into it"
else
  bad "AC11 auto-topic: rc=$P_RC topics=$(cat "$STATE_ROOT/topics.json" 2>/dev/null) err=$P_ERR"
fi

# ---- AC25: two-member config tolerated; outbound uses the lowest chat id -----------

fresh_case
seed_token
cp "$FIXTURES/config-two-members.json" "$STATE_ROOT/config.json"
mkdir -m 700 -p "$STATE_ROOT/state"
printf '100\n' > "$STATE_ROOT/state/offset"
: > "$STATE_ROOT/state/seen.tsv"
date +%s > "$STATE_ROOT/state/heartbeat"
printf '{"general": {"thread_id": 100, "title": "General"}}\n' > "$STATE_ROOT/topics.json"
put_outbox "main" "to owner"
put_resp "getUpdates" "$(result_body "$(upd_msg 400 197372681 "from owner")" "$(upd_msg 401 2039944771 "from second")")"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n main)" = "2" ] \
  && [ "$(offset_val)" = "402" ] \
  && grep -Fq 'chat_id=197372681' "$ARGV_LOG" \
  && printf '%s' "$P_ERR" | grep -q "multiple members"; then
  ok "AC25 two-member fixture parses and processes both; outbound pins the lowest chat id with a warning"
else
  bad "AC25 two members: rc=$P_RC inbox=$(inbox_n main) err=$P_ERR"
fi

# ---- AC23: runtime state stays box-level; repo untouched ---------------------------

before=$(git -C "$PLUGIN_ROOT" status --porcelain --untracked-files=all)
fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
printf '%s\n' "$TEST_TOKEN" "Alexander" "" | bash "$SETUP" >/dev/null 2>&1
seed_paired "197372681"
put_resp "getUpdates" "$(result_body "$(upd_msg 100 197372681 "cycle under temp root")")"
run_poller
after=$(git -C "$PLUGIN_ROOT" status --porcelain --untracked-files=all)
# CDT-534 Q6: under the parallel runner the hermetic root legitimately nests
# inside $PLUGIN_ROOT, under the runner's own excluded .run-all-tests/ area.
if [ "$before" = "$after" ] && [ -f "$STATE_ROOT/state/offset" ] \
  && case "$HERMETIC_ROOT" in "$PLUGIN_ROOT"/.run-all-tests/*) true ;; "$PLUGIN_ROOT"/*) false ;; *) true ;; esac; then
  ok "AC23 setup + full cycle with INTERCOM_STATE_ROOT writes nothing under the repo"
else
  bad "AC23 repo hygiene: dirty=$([ "$before" = "$after" ] && echo no || echo yes)"
fi

# ---- CDT-512-C2: per-dev bot setup + operator runbook ----------------------------

fresh_case
rm -rf "$HOME/.config"
out=$(printf '\n' | bash "$SETUP" 2>&1)
rc=$?
preamble_ok=1
printf '%s' "$out" | grep -qi 'create your own' || preamble_ok=0
printf '%s' "$out" | grep -qi 'never share' || preamble_ok=0
printf '%s' "$out" | grep -qi 'never paste' || preamble_ok=0
printf '%s' "$out" | grep -q 'BotFather' || preamble_ok=0
# Preamble must appear even when the token is empty (printed before the prompt).
if [ "$rc" -eq 1 ] && [ "$preamble_ok" -eq 1 ] && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN"; then
  ok "CDT-512-C2 AC2 BotFather preamble before token prompt (create own / never share / never paste)"
else
  bad "CDT-512-C2 AC2 preamble: rc=$rc preamble_ok=$preamble_ok out=$out"
fi
if printf '%s' "$out" | grep -q 'Alexander'; then
  bad "CDT-512-C2 AC1 empty-token path still mentions Alexander"
else
  ok "CDT-512-C2 AC1 empty-token path has no Alexander default"
fi

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "" "" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
cfg="$STATE_ROOT/config.json"
if [ "$rc" -eq 0 ] && [ "$(jq -r '.members["197372681"].name' "$cfg")" = "testdev" ] \
  && printf '%s' "$out" | grep -q 'Member name \[testdev\]' \
  && ! printf '%s' "$out" | grep -q 'Alexander' \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN"; then
  ok "CDT-512-C2 AC1 member name defaults to USER, not Alexander"
else
  bad "CDT-512-C2 AC1 USER default: rc=$rc name=$(jq -r '.members["197372681"].name' "$cfg" 2>/dev/null) out=$out"
fi

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
out=$(printf '%s\n' "$TEST_TOKEN" "" | env -u USER bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 1 ] && printf '%s' "$out" | grep -qi 'member name required' \
  && [ -z "$(ls -A "$STATE_ROOT" 2>/dev/null)" ]; then
  ok "CDT-512-C2 AC1 empty USER and empty name refuses before state"
else
  bad "CDT-512-C2 AC1 require name: rc=$rc out=$out state=$(ls -A "$STATE_ROOT" 2>/dev/null)"
fi

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-plain.json"
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" "" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
cfg="$STATE_ROOT/config.json"
if [ "$rc" -eq 0 ] && [ "$(jq -r '.topics_enabled' "$cfg")" = "false" ] \
  && printf '%s' "$out" | grep -q 'topics_enabled=false' \
  && ! printf '%s' "$out" | grep -qi 'failed setup' \
  && printf '%s' "$out" | grep -qi 'General' \
  && printf '%s' "$out" | grep -qi 'topic'; then
  ok "CDT-512-C2 AC6/AC7 topics off is a supported General window, not a failed setup"
else
  bad "CDT-512-C2 AC6/AC7 topics off: rc=$rc topics=$(jq -r '.topics_enabled' "$cfg" 2>/dev/null) out=$out"
fi

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" "" | USER=testdev bash "$SETUP" 2>&1)
if printf '%s' "$out" | grep -qi 'topic' && printf '%s' "$out" | grep -qiE 'sid per topic|session'; then
  ok "CDT-512-C2 AC6 setup guides enabling topics for sid-per-topic"
else
  bad "CDT-512-C2 AC6 topics guide missing: out=$out"
fi

if grep -qi 'shared bot' "$SETUP_MD" && grep -qi 'memory' "$SETUP_MD" \
  && grep -qi 'member name' "$SETUP_MD" && grep -qi 'reuse' "$SETUP_MD"; then
  ok "CDT-512-C2 AC3 skills/setup/SKILL.md agent rules (no shared bot from memory; reuse vs replace)"
else
  bad "CDT-512-C2 AC3 skills/setup/SKILL.md missing agent rules"
fi

rb="$PLUGIN_ROOT/docs/runbooks/setup-telegram.md"
if [ -f "$rb" ] \
  && grep -qi 'topics on' "$rb" && grep -qi 'sid per topic' "$rb" \
  && grep -qi 'topics off' "$rb" && grep -qi 'General' "$rb" \
  && grep -qi 'read receipt' "$rb"; then
  ok "CDT-512-C2 AC4/AC8 runbook documents both topic modes and no read receipts"
else
  bad "CDT-512-C2 AC4/AC8 runbook missing or incomplete ($rb)"
fi

if grep -q 'docs/runbooks/setup-telegram.md' "$PLUGIN_ROOT/README.md"; then
  ok "CDT-512-C2 AC4 README one-liner points at the Telegram setup runbook"
else
  bad "CDT-512-C2 AC4 README missing setup-telegram.md pointer"
fi

# ---- CDT-512-C3: seed General; unmapped walkie-talkie; ignore bot/service ------

fresh_case
: > "$CALLS_LOG"
: > "$ARGV_LOG"
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing-thread.json"
put_resp_file "getChat" "$FIXTURES/getchat-plain.json"
put_resp_file "editForumTopic" "$FIXTURES/editforumtopic-ok.json"
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" "" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
cfg="$STATE_ROOT/config.json"
if [ "$rc" -eq 0 ] \
  && [ "$(jq -r '.general.thread_id' "$STATE_ROOT/topics.json")" = "283843" ] \
  && [ "$(jq -r '.general.title' "$STATE_ROOT/topics.json")" = "General" ] \
  && [ "$(jq -r '.topics_enabled' "$cfg")" = "false" ] \
  && [ "$(calls_count editForumTopic)" = "1" ] \
  && grep -Fq 'name=General' "$ARGV_LOG" \
  && grep -Fq 'message_thread_id=283843' "$ARGV_LOG" \
  && [ "$(inbox_n main)" = "0" ] \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN"; then
  ok "CDT-512-C3 AC1/AC2 pairing with message_thread_id seeds general and calls editForumTopic"
else
  bad "CDT-512-C3 AC1/AC2 seed: rc=$rc topics=$(cat "$STATE_ROOT/topics.json" 2>/dev/null) calls=$(calls_count editForumTopic) out=$out"
fi

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing-thread.json"
put_resp_file "getChat" "$FIXTURES/getchat-plain.json"
put_resp_file "editForumTopic" "$FIXTURES/rejected-400.json"
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" "" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 0 ] \
  && [ "$(jq -r '.general.thread_id' "$STATE_ROOT/topics.json")" = "283843" ] \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN"; then
  ok "CDT-512-C3 AC2 pairing succeeds when editForumTopic is rejected"
else
  bad "CDT-512-C3 AC2 fail-open rename: rc=$rc out=$out"
fi

fresh_case
mkdir -m 755 -p "$STATE_ROOT/state"
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-plain.json"
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" "" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
mode=$(stat -c %a "$STATE_ROOT/state" 2>/dev/null || stat -f %Lp "$STATE_ROOT/state" 2>/dev/null)
if [ "$rc" -eq 0 ] && [ "$mode" = "700" ]; then
  ok "CDT-512-C3 AC7 existing state/ dir chmod 700"
else
  bad "CDT-512-C3 AC7 chmod: rc=$rc mode=$mode"
fi

fresh_case
seed_paired "197372681"
printf '{}\n' > "$STATE_ROOT/topics.json"
put_resp "getUpdates" "$(result_body "$(upd_msg 300 197372681 "first inbound" 283843)")"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n main)" = "1" ] \
  && [ "$(jq -r '.text' "$(inbox_files main)")" = "first inbound" ] \
  && [ "$(jq -r '.thread_id' "$(inbox_files main)")" = "283843" ] \
  && [ "$(offset_val)" = "301" ] \
  && [ "$(calls_count sendChatAction)" = "0" ]; then
  ok "CDT-512-C3 AC3 unmapped thread + empty map relays to default_session"
else
  bad "CDT-512-C3 AC3 empty map: rc=$P_RC inbox=$(inbox_n main) err=$P_ERR"
fi

fresh_case
seed_paired "197372681"
# seed_paired already has only general
put_resp "getUpdates" "$(result_body "$(upd_msg 300 197372681 "walkie" 283843)")"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n main)" = "1" ] \
  && [ "$(jq -r '.text' "$(inbox_files main)")" = "walkie" ] \
  && [ "$(offset_val)" = "301" ]; then
  ok "CDT-512-C3 AC3 unmapped thread + only-general map relays to default_session"
else
  bad "CDT-512-C3 AC3 only-general: rc=$P_RC inbox=$(inbox_n main) err=$P_ERR"
fi

fresh_case
seed_paired "197372681"
cfg_edit "$STATE_ROOT/topics.json" '.["sess-a"] = {thread_id: 201, title: "sess-a"}'
put_pending "main" "q_keep" "still pending" "$(date +%s)"
put_resp "getUpdates" "$(result_body "$(upd_msg 300 197372681 "stray" 999)")"
run_poller
pending_left=$(find "$STATE_ROOT/spool/main/pending" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')
answered_n=$(find "$STATE_ROOT/spool/main/answered" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n main)" = "1" ] \
  && [ "$(jq -r '.text' "$(inbox_files main)")" = "stray" ] \
  && [ "$pending_left" = "0" ] && [ "$answered_n" = "1" ] \
  && [ "$(offset_val)" = "301" ] \
  && [ "$(calls_count sendChatAction)" = "0" ]; then
  ok "CDT-512-C3 AC4 (superseded by CDT-529 AC2): unmapped thread falls back to the single active session and answers it"
else
  bad "CDT-512-C3 AC4 fallback: rc=$P_RC inbox=$(inbox_n main) pending=$pending_left answered=$answered_n err=$P_ERR"
fi

fresh_case
seed_paired "197372681"
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_pending "main" "q_bot" "open question" "$(date +%s)"
put_resp "getUpdates" "$(result_body "$(upd_msg_from 300 197372681 "self echo" 987654321)")"
run_poller
pending_left=$(find "$STATE_ROOT/spool/main/pending" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')
answered_n=$(find "$STATE_ROOT/spool/main/answered" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n main)" = "0" ] \
  && [ "$pending_left" = "1" ] && [ "$answered_n" = "0" ] \
  && [ "$(offset_val)" = "301" ] \
  && [ "$(calls_count sendChatAction)" = "0" ]; then
  ok "CDT-512-C3 AC5 bot from_id ignored: zero inbox, pending stays"
else
  bad "CDT-512-C3 AC5 bot-id: rc=$P_RC inbox=$(inbox_n main) pending=$pending_left answered=$answered_n err=$P_ERR"
fi

for _svc in forum_topic_edited forum_topic_created forum_topic_closed forum_topic_reopened; do
  fresh_case
  seed_paired "197372681"
  put_pending "main" "q_svc" "open question" "$(date +%s)"
  put_resp "getUpdates" "$(result_body "$(upd_forum_svc 300 197372681 987654321 100 "$_svc" "General")")"
  run_poller
  pending_left=$(find "$STATE_ROOT/spool/main/pending" -name '*.json' 2>/dev/null | wc -l | tr -d ' ')
  if [ "$P_RC" -eq 0 ] \
    && [ "$(inbox_n main)" = "0" ] \
    && [ "$pending_left" = "1" ] \
    && [ "$(offset_val)" = "301" ] \
    && [ "$(calls_count sendChatAction)" = "0" ]; then
    ok "CDT-512-C3 AC6 empty-text ${_svc} ignored"
  else
    bad "CDT-512-C3 AC6 ${_svc}: rc=$P_RC inbox=$(inbox_n main) pending=$pending_left err=$P_ERR"
  fi
done

if grep -q 'Unmapped topic' "$PLUGIN_ROOT/docs/runbooks/setup-telegram.md" \
  && grep -q 'Walkie-talkie' "$PLUGIN_ROOT/docs/runbooks/setup-telegram.md" \
  && grep -q 'silently dropped' "$PLUGIN_ROOT/docs/runbooks/setup-telegram.md" \
  && grep -q 'CDT-529' "$PLUGIN_ROOT/docs/runbooks/setup-telegram.md"; then
  ok "CDT-512-C3 AC8 runbook unmapped-topic row documents the CDT-529 fallback (no silent drop)"
else
  bad "CDT-512-C3 AC8 runbook unmapped-topic row missing Unmapped topic/Walkie-talkie/CDT-529 wording"
fi

fresh_case
seed_paired "197372681"
cfg_edit "$STATE_ROOT/config.json" '.topics_enabled = false'
printf '{}\n' > "$STATE_ROOT/topics.json"
put_resp "getUpdates" "$(result_body "$(upd_msg 300 197372681 "ac8 walkie" 283843)")"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n main)" = "1" ] \
  && [ "$(jq -r '.thread_id' "$(inbox_files main)")" = "283843" ] \
  && [ "$(offset_val)" = "301" ] \
  && [ "$(jq -r '.topics_enabled' "$STATE_ROOT/config.json")" = "false" ]; then
  ok "CDT-512-C3 AC8 topics_enabled=false inbound with thread_id delivers per AC3"
else
  bad "CDT-512-C3 AC8 delivery: rc=$P_RC inbox=$(inbox_n main) topics=$(jq -r '.topics_enabled' "$STATE_ROOT/config.json" 2>/dev/null) err=$P_ERR"
fi

fresh_case
seed_paired "197372681"
cfg_edit "$STATE_ROOT/config.json" '.topics_enabled = false'
put_resp "getUpdates" "$(result_body "$(upd_msg 300 197372681 "ac8 only-general" 283843)")"
run_poller
if [ "$P_RC" -eq 0 ] \
  && [ "$(inbox_n main)" = "1" ] \
  && [ "$(jq -r '.thread_id' "$(inbox_files main)")" = "283843" ] \
  && [ "$(offset_val)" = "301" ] \
  && [ "$(jq -r '.topics_enabled' "$STATE_ROOT/config.json")" = "false" ]; then
  ok "CDT-512-C3 AC8 topics_enabled=false + only-general map delivers per AC3"
else
  bad "CDT-512-C3 AC8 only-general: rc=$P_RC inbox=$(inbox_n main) err=$P_ERR"
fi

# ---- CDT-512-C4: TTY-less token reuse + pairing wait ---------------------------

fresh_case
seed_token
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
tok_before=$(cat "$HOME/.config/telegram/bot_token")
out=$(printf '%s\n' "y" "testdev" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 0 ] \
  && printf '%s' "$out" | grep -qi 'reuse' \
  && printf '%s' "$out" | grep -q 'bot_token' \
  && [ "$(cat "$HOME/.config/telegram/bot_token")" = "$tok_before" ] \
  && [ "$(stat -c %a "$HOME/.config/telegram/bot_token")" = "600" ] \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN" \
  && [ "$(jq -r '.members["197372681"].name' "$STATE_ROOT/config.json")" = "testdev" ]; then
  ok "CDT-512-C4 AC1 mode-600 bot_token offers reuse without printing the token"
else
  bad "CDT-512-C4 AC1 reuse: rc=$rc tok_printed=$(printf '%s' "$out" | grep -cF "$TEST_TOKEN") out=$out"
fi

fresh_case
seed_token
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "" "testdev" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN" \
  && [ -f "$STATE_ROOT/config.json" ]; then
  ok "CDT-512-C4 AC1 empty reuse answer defaults to keep the existing token"
else
  bad "CDT-512-C4 AC1 default-Y reuse: rc=$rc out=$out"
fi

fresh_case
seed_token
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN" \
  && [ "$(cat "$HOME/.config/telegram/bot_token")" = "$TEST_TOKEN" ]; then
  ok "CDT-512-C4 AC1 piped token as reuse answer still reuses and stays unpublished"
else
  bad "CDT-512-C4 AC1 piped-token reuse: rc=$rc out=$out"
fi

fresh_case
seed_token
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
NEW_TOKEN="999999999:REPLACEMENT-TOKEN-NOT-REAL"
out=$(printf '%s\n' "n" "$NEW_TOKEN" "testdev" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
written=$(tr -d ' \t\r\n' < "$HOME/.config/telegram/bot_token")
if [ "$rc" -eq 0 ] && [ "$written" = "$NEW_TOKEN" ] \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN" \
  && ! printf '%s' "$out" | grep -qF "$NEW_TOKEN"; then
  ok "CDT-512-C4 AC1 replace writes a new token without printing it"
else
  bad "CDT-512-C4 AC1 replace: rc=$rc written=$written out=$out"
fi

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && [ -f "$STATE_ROOT/config.json" ] \
  && ! printf '%s' "$out" | grep -qi 'Press Enter' \
  && printf '%s' "$out" | grep -qi 'wait' \
  && printf '%s' "$out" | grep -q '30' \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN"; then
  ok "CDT-512-C4 AC2 pairing long-polls 30s without a piped Enter"
else
  bad "CDT-512-C4 AC2 no-Enter pairing: rc=$rc out=$out"
fi

fresh_case
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp "getUpdates" '{"ok":true,"result":[]}'
out=$(printf '%s\n' "$TEST_TOKEN" "testdev" | USER=testdev bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 1 ] && [ -z "$(ls -A "$STATE_ROOT" 2>/dev/null)" ] \
  && printf '%s' "$out" | grep -qi 'wait' \
  && printf '%s' "$out" | grep -q '30' \
  && ! printf '%s' "$out" | grep -qi 'Press Enter' \
  && ! printf '%s' "$out" | grep -qF "$TEST_TOKEN"; then
  ok "CDT-512-C4 AC2 empty getUpdates exits 1 with no state beyond the token file"
else
  bad "CDT-512-C4 AC2 empty queue: rc=$rc state=$(ls -A "$STATE_ROOT" 2>/dev/null) out=$out"
fi

paste_ok=1
grep -qi 'never paste' "$SETUP" || paste_ok=0
grep -qi 'never paste' "$SETUP_MD" || paste_ok=0
while IFS= read -r line; do
  printf '%s' "$line" | grep -qiE 'paste .{0,60}token|token.{0,40}paste' || continue
  printf '%s' "$line" | grep -qi 'never' && continue
  printf '%s' "$line" | grep -qi 'prompt' && continue
  paste_ok=0
done < "$SETUP"
if [ "$paste_ok" -eq 1 ]; then
  ok "CDT-512-C4 AC3 never instruct pasting the token into chat"
else
  bad "CDT-512-C4 AC3 paste-into-chat instruction leaked"
fi

if grep -qi 'pipe' "$SETUP_MD" && grep -qi 'Enter' "$SETUP_MD" \
  && grep -q '30' "$SETUP_MD" && grep -qi 'pairing' "$SETUP_MD"; then
  ok "CDT-512-C4 AC4 skills/setup/SKILL.md documents the agent pairing wait"
else
  bad "CDT-512-C4 AC4 skills/setup/SKILL.md missing agent pairing wait"
fi

# CDT-512-C5: sendChatAction lives on ir_send_text only; no pickup, no keepalive.
if awk '
  /^ir_send_text\(\)/ { in_send = 1 }
  /^ir_process_update\(\)/ { in_proc = 1 }
  /^[A-Za-z_][A-Za-z0-9_]*\(\)/ {
    if ($0 !~ /^ir_send_text\(\)/) in_send = 0
    if ($0 !~ /^ir_process_update\(\)/) in_proc = 0
  }
  /sendChatAction/ {
    any = 1
    if (in_proc) proc_hit = 1
    if (in_send) send_hit = 1
  }
  END { exit (any && send_hit && !proc_hit) ? 0 : 1 }
' "$POLLER" \
  && ! grep -nE 'sendChatAction' "$POLLER" | grep -qE 'while |sleep '; then
  ok "CDT-512-C5 sendChatAction is send-path only with no typing-keepalive loop"
else
  bad "CDT-512-C5 sendChatAction still on pickup or keepalive-shaped"
fi

# ---- CDT-509: ir_daemon_running + setup daemon-mode vs C1 harness --------------
# shellcheck source=../../tests/lib/mtimes.sh
. "$PLUGIN_ROOT/tests/lib/mtimes.sh"
# SAFE_BIN PATH is already set (no real docker).

run_ir_daemon() {
  IRD_OUT=$(bash -c '. "'"$COMMON"'"; ir_daemon_running' 2>"$ERRF")
  IRD_RC=$?
  IRD_ERR=$(cat "$ERRF")
}

run_ir() { # FUNC — source common.sh and call FUNC; sets IR_OUT IR_ERR IR_RC
  IR_OUT=$(bash -c '. "'"$COMMON"'"; '"$1" 2>"$ERRF")
  IR_RC=$?
  IR_ERR=$(cat "$ERRF")
}

ir_out_has_token() { # TEXT
  printf '%s' "$1" | grep -qF "$TEST_TOKEN" && return 0
  printf '%s' "$1" | grep -qF "$SENTINEL" && return 0
  return 1
}

assert_daemon_mode() { # LABEL OUT
  local label="$1" out="$2" okm=1
  local bytes
  bytes=$(printf '%s' "$out" | wc -c | tr -d ' ')
  printf '%s' "$out" | grep -qi 'daemon' || okm=0
  printf '%s' "$out" | grep -qi 'intercom' || okm=0
  [ "$bytes" -le 4096 ] || okm=0
  printf '%s' "$out" | grep -qF "$TEST_TOKEN" && okm=0
  printf '%s' "$out" | grep -qF "$SENTINEL" && okm=0
  printf '%s' "$out" | grep -qF "bash $HERE/watch.sh" && okm=0
  printf '%s' "$out" | grep -q 'BEGIN harness schedule prompt' && okm=0
  if [ "$okm" -eq 1 ]; then
    ok "$label"
  else
    bad "$label bytes=$bytes out=$out"
  fi
}

assert_c1_harness() { # LABEL OUT RC
  local label="$1" out="$2" rc="$3" okm=1
  [ "$rc" -eq 0 ] || okm=0
  printf '%s' "$out" | grep -qF "$HERE/watch.sh" || okm=0
  printf '%s' "$out" | grep -qF "$TEST_TOKEN" && okm=0
  printf '%s' "$out" | grep -qF "$SENTINEL" && okm=0
  if [ "$okm" -eq 1 ]; then
    ok "$label"
  else
    bad "$label rc=$rc out=$out"
  fi
}

# ir_daemon_running: rc 0 iff fresh heartbeat AND compose identity running.
fresh_case
seed_paired "197372681"
install_docker_mock running
run_ir_daemon
assert_no_docker_pull "CDT-509 AC10 ir_daemon_running (fresh+up)"
if [ "$IRD_RC" -eq 0 ]; then
  ok "CDT-509 AC10 ir_daemon_running: fresh heartbeat + compose up → rc 0"
else
  bad "CDT-509 AC10 ir_daemon_running fresh+up: rc=$IRD_RC err=$IRD_ERR out=$IRD_OUT"
fi

fresh_case
seed_paired "197372681"
touch_ago "$STATE_ROOT/state/heartbeat" 300
install_docker_mock running
run_ir_daemon
assert_no_docker_pull "CDT-509 AC10 ir_daemon_running (stale)"
if [ "$IRD_RC" -eq 1 ]; then
  ok "CDT-509 AC10 ir_daemon_running: stale heartbeat → rc 1"
else
  bad "CDT-509 AC10 ir_daemon_running stale: rc=$IRD_RC err=$IRD_ERR"
fi

fresh_case
seed_paired "197372681"
rm -f "$STATE_ROOT/state/heartbeat"
install_docker_mock running
run_ir_daemon
if [ "$IRD_RC" -eq 1 ]; then
  ok "CDT-509 AC10 ir_daemon_running: missing heartbeat → rc 1"
else
  bad "CDT-509 AC10 ir_daemon_running missing hb: rc=$IRD_RC err=$IRD_ERR"
fi

fresh_case
seed_paired "197372681"
rm_docker_mock
run_ir_daemon
if [ "$IRD_RC" -eq 1 ]; then
  ok "CDT-509 AC10 ir_daemon_running: docker CLI absent → rc 1"
else
  bad "CDT-509 AC10 ir_daemon_running no-docker: rc=$IRD_RC err=$IRD_ERR"
fi

fresh_case
seed_paired "197372681"
install_docker_mock down
run_ir_daemon
assert_no_docker_pull "CDT-509 AC10 ir_daemon_running (down)"
if [ "$IRD_RC" -eq 1 ]; then
  ok "CDT-509 AC10 ir_daemon_running: compose down → rc 1"
else
  bad "CDT-509 AC10 ir_daemon_running down: rc=$IRD_RC err=$IRD_ERR"
fi

# Setup keep-existing: daemon-up skips watch.sh schedule (AC4/AC10).
fresh_case
seed_paired "197372681"
install_docker_mock running
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -ne 0 ]; then
  bad "CDT-509 AC10 keep-existing daemon-up rc=$rc out=$out"
elif docker_mock_logged_up; then
  assert_daemon_mode "CDT-509 AC10 keep-existing + daemon up: daemon-mode, no watch.sh schedule" "$out"
else
  bad "CDT-509 AC10 keep-existing daemon-up: no up (CDT-567 requires recreate) log=$(tr '\n' ' ' < "${DOCKER_MOCK_LOG:-/dev/null}")"
fi
assert_no_docker_pull "CDT-509 AC10 setup keep-existing daemon-up"
if printf '%s' "$out" | grep -q 'Start the Intercom daemon'; then
  bad "CDT-509 AC10 keep-existing daemon-up: residual Y prompt (identity running must not prompt) out=$out"
else
  ok "CDT-509 AC10 keep-existing daemon-up: no Y prompt while identity runs"
fi

# Keep-existing + stale heartbeat + identity running → daemon-mode
# (CDT-527 AC3 supersedes CDT-509 AC10 heartbeat conjunct for setup mode;
# CDT-567: start-daemon.sh runs and recreates).
fresh_case
seed_paired "197372681"
touch_ago "$STATE_ROOT/state/heartbeat" 300
install_docker_mock running
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -eq 0 ] && docker_mock_logged_up; then
  assert_daemon_mode "CDT-527 AC3 keep-existing + stale heartbeat: daemon-mode, no C1" "$out"
else
  bad "CDT-527 AC3 keep-existing stale hb rc=$rc up=$(docker_mock_logged_up && echo yes || echo no) out=$out"
fi

# Keep-existing + docker missing → C1, not a setup failure.
fresh_case
seed_paired "197372681"
rm_docker_mock
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-509 AC10 keep-existing + docker missing: C1 harness, rc 0" "$out" "$rc"

# Pairing complete with daemon up → daemon-mode (heartbeat already fresh).
fresh_case
seed_token
mkdir -m 700 -p "$STATE_ROOT/state"
date +%s > "$STATE_ROOT/state/heartbeat"
install_docker_mock running
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "Alexander" "" | bash "$SETUP" 2>&1)
rc=$?
if [ "$rc" -ne 0 ]; then
  bad "CDT-509 AC10 pairing daemon-up rc=$rc out=$out"
elif docker_mock_logged_up; then
  assert_daemon_mode "CDT-509 AC10 pairing + daemon up: daemon-mode, no watch.sh schedule" "$out"
else
  bad "CDT-509 AC10 pairing daemon-up: no up (CDT-567 requires recreate) log=$(tr '\n' ' ' < "${DOCKER_MOCK_LOG:-/dev/null}")"
fi
assert_no_docker_pull "CDT-509 AC10 setup pairing daemon-up"
if printf '%s' "$out" | grep -q 'Start the Intercom daemon'; then
  bad "CDT-509 AC10 pairing daemon-up: residual Y prompt (identity running must not prompt; EOF-Y would still up) out=$out"
else
  ok "CDT-509 AC10 pairing daemon-up: no Y prompt while identity runs"
fi

# Pairing + docker missing: fail closed to C1 (lock-in; missing docker is not a setup failure).
fresh_case
seed_token
rm_docker_mock
put_resp_file "getMe" "$FIXTURES/getme-ok.json"
put_resp_file "getUpdates" "$FIXTURES/getupdates-pairing.json"
put_resp_file "getChat" "$FIXTURES/getchat-forum.json"
out=$(printf '%s\n' "$TEST_TOKEN" "Alexander" "" | bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-509 AC10 pairing + docker missing: C1 harness, rc 0" "$out" "$rc"

# ---- CDT-509 T5 docs (AC10/AC11/AC12) — SKILL, setup, runbook, TDD, doctor ----
SKILL_MD="$HERE/SKILL.md"
RB="$PLUGIN_ROOT/docs/runbooks/setup-telegram.md"
TDD_MD="$PLUGIN_ROOT/specs/TDD.md"
DOC_IC="$PLUGIN_ROOT/skills/doctor/checks/intercom.sh"
DAEMON_SH="$HERE/daemon.sh"
ALPINE_DIGEST='sha256:ce64758a109eb420d874a118f87920e625e12d3634e03b4a5573fd9f6e5d3507'

# AC3: watch.sh stays byte-stable vs origin/master (additive daemon only).
# intercom.sh left the frozen set in CDT-535 (spec'd `read` verb + away_sid);
# poller.sh left it in CDT-528 (spec'd longread materialize change).
if git -C "$PLUGIN_ROOT" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
  && git -C "$PLUGIN_ROOT" rev-parse --verify origin/master >/dev/null 2>&1; then
  if git -C "$PLUGIN_ROOT" diff --quiet origin/master -- \
    skills/intercom/watch.sh; then
    ok "CDT-509 AC3 watch.sh 0-diff"
  else
    bad "CDT-509 AC3 watch.sh drifted vs origin/master"
  fi
else
  ok "CDT-509 AC3 watch.sh 0-diff"
fi

if [ -f "$DAEMON_SH" ] && ! grep -q 'topics.json' "$DAEMON_SH"; then
  ok "CDT-509 AC6 daemon.sh has no topics.json map"
else
  bad "CDT-509 AC6 daemon.sh missing or mentions topics.json"
fi

if grep -q 'compose project' "$SKILL_MD" && grep -q 'intercom' "$SKILL_MD" \
  && grep -qi 'digest' "$SKILL_MD" && grep -q 'INTERCOM_UID' "$SKILL_MD" \
  && grep -qi 'probe.sh' "$SKILL_MD" && grep -qi 'pre-deploy' "$SKILL_MD" \
  && grep -qi 'docker pull' "$SKILL_MD"; then
  ok "CDT-509 AC10/AC11/AC12 SKILL.md documents compose intercom, digest, host uid, probe pre-deploy, no pull"
else
  bad "CDT-509 T5 SKILL.md missing daemon compose/digest/uid/probe/pull contract"
fi

if grep -qi 'daemon' "$SETUP_MD" && grep -qi 'watch.sh' "$SETUP_MD" \
  && grep -qiE 'do not arm|does not arm|skip' "$SETUP_MD" \
  && grep -qi 'intercom' "$SETUP_MD"; then
  ok "CDT-509 AC10 skills/setup/SKILL.md documents daemon mode (no watch.sh arm)"
else
  bad "CDT-509 AC10 skills/setup/SKILL.md missing daemon-mode / skip-watch"
fi

if [ -f "$RB" ] \
  && grep -q "$ALPINE_DIGEST" "$RB" \
  && grep -qi 'Docker Official' "$RB" \
  && grep -q 'INTERCOM_UID' "$RB" && grep -q 'INTERCOM_GID' "$RB" \
  && grep -qi 'uid 0' "$RB" \
  && grep -q 'compose' "$RB" && grep -q 'intercom' "$RB" \
  && grep -qi 'watch.sh' "$RB" && grep -qi 'daemon' "$RB" \
  && grep -qi 'docker pull' "$RB" \
  && ! grep -qF "$TEST_TOKEN" "$RB" && ! grep -qF "$SENTINEL" "$RB"; then
  ok "CDT-509 T5 runbook presents alpine digest, host uid, no token"
else
  bad "CDT-509 T5 runbook missing digest/uid/compose or leaked a token"
fi

if [ -f "$RB" ] \
  && grep -q 'probe.sh' "$RB" \
  && grep -qi 'pre-deploy' "$RB" \
  && grep -qi 'stop the daemon' "$RB" \
  && grep -q '409' "$RB" \
  && grep -qi 'suites never' "$RB"; then
  ok "CDT-509 AC12 runbook: probe.sh pre-deploy; stop daemon (409); suites never invoke"
else
  bad "CDT-509 AC12 runbook missing probe pre-deploy / stop-before-probe (409)"
fi

if grep -q 'daemon.sh' "$TDD_MD" && grep -q 'docker-compose.yml' "$TDD_MD" \
  && grep -q 'test-daemon.sh' "$TDD_MD" \
  && grep -q 'docs/runbooks/setup-telegram.md' "$TDD_MD"; then
  ok "CDT-509 T5 specs/TDD.md covers daemon compose assets and runbook"
else
  bad "CDT-509 T5 specs/TDD.md SPEC-038 coverage missing daemon assets"
fi

if grep -q 'intercom.daemon' "$DOC_IC" \
  && grep -qi 'WARN' "$DOC_IC" && grep -qi 'FAIL' "$DOC_IC" \
  && grep -qi 'docker' "$DOC_IC" && grep -q 'intercom' "$DOC_IC" \
  && grep -qi 'daemon or harness' "$DOC_IC" \
  && ! grep -E '(^|[[:space:]])docker[[:space:]]+(pull|run)([[:space:]|&;<>]|$)' "$DOC_IC" >/dev/null; then
  ok "CDT-509 T5 doctor intercom.daemon is WARN-never-FAIL inspect-only"
else
  bad "CDT-509 T5 doctor checks/intercom.sh missing intercom.daemon or pulls"
fi

# ---- CDT-527: ir_docker_available / identity / setup gate / --start-daemon -----
# SAFE_BIN PATH is already set (no real docker). Mock modes from test-lib.sh.

# ir_docker_available: CLI-absent → rc 1 stdout `docker CLI`
fresh_case
seed_token "$SENTINEL"
rm_docker_mock
run_ir ir_docker_available
assert_no_docker_pull "CDT-527 AC1 ir_docker_available (CLI-absent)"
if [ "$IR_RC" -eq 1 ] && [ "$IR_OUT" = "docker CLI" ] \
  && ! ir_out_has_token "$IR_OUT" && ! ir_out_has_token "$IR_ERR"; then
  ok "CDT-527 AC1 ir_docker_available: CLI-absent → rc 1 stdout docker CLI"
else
  bad "CDT-527 AC1 ir_docker_available CLI-absent: rc=$IR_RC out=[$IR_OUT] err=$IR_ERR"
fi

# no-compose → compose v2; no-engine → engine
fresh_case
seed_token "$SENTINEL"
install_docker_mock no-compose
run_ir ir_docker_available
assert_no_docker_pull "CDT-527 AC1 ir_docker_available (no-compose)"
if [ "$IR_RC" -eq 1 ] && [ "$IR_OUT" = "compose v2" ] \
  && ! ir_out_has_token "$IR_OUT" && ! ir_out_has_token "$IR_ERR"; then
  ok "CDT-527 AC1 ir_docker_available: no-compose → rc 1 stdout compose v2"
else
  bad "CDT-527 AC1 ir_docker_available no-compose: rc=$IR_RC out=[$IR_OUT] err=$IR_ERR"
fi

fresh_case
seed_token "$SENTINEL"
install_docker_mock no-engine
run_ir ir_docker_available
assert_no_docker_pull "CDT-527 AC1 ir_docker_available (no-engine)"
if [ "$IR_RC" -eq 1 ] && [ "$IR_OUT" = "engine" ] \
  && ! ir_out_has_token "$IR_OUT" && ! ir_out_has_token "$IR_ERR"; then
  ok "CDT-527 AC1 ir_docker_available: no-engine → rc 1 stdout engine"
else
  bad "CDT-527 AC1 ir_docker_available no-engine: rc=$IR_RC out=[$IR_OUT] err=$IR_ERR"
fi

# down / running / up-ok → rc 0 empty stdout; no pull/run; no token
for _mode in down running up-ok; do
  fresh_case
  seed_token "$SENTINEL"
  install_docker_mock "$_mode"
  run_ir ir_docker_available
  assert_no_docker_pull "CDT-527 AC1 ir_docker_available ($_mode)"
  if [ "$IR_RC" -eq 0 ] && [ -z "$IR_OUT" ] \
    && ! ir_out_has_token "$IR_OUT" && ! ir_out_has_token "$IR_ERR"; then
    ok "CDT-527 AC1 ir_docker_available: $_mode → rc 0 empty stdout"
  else
    bad "CDT-527 AC1 ir_docker_available $_mode: rc=$IR_RC out=[$IR_OUT] err=$IR_ERR"
  fi
done

# ir_daemon_identity_running: running rc 0 even with missing/stale heartbeat
fresh_case
seed_paired "197372681"
seed_token "$SENTINEL"
rm -f "$STATE_ROOT/state/heartbeat"
install_docker_mock running
run_ir ir_daemon_identity_running
assert_no_docker_pull "CDT-527 AC3 ir_daemon_identity_running (missing hb)"
if [ "$IR_RC" -eq 0 ] && ! ir_out_has_token "$IR_OUT" && ! ir_out_has_token "$IR_ERR"; then
  ok "CDT-527 AC3 ir_daemon_identity_running: running + missing hb → rc 0"
else
  bad "CDT-527 AC3 ir_daemon_identity_running missing hb: rc=$IR_RC out=[$IR_OUT] err=$IR_ERR"
fi

fresh_case
seed_paired "197372681"
seed_token "$SENTINEL"
touch_ago "$STATE_ROOT/state/heartbeat" 300
install_docker_mock running
run_ir ir_daemon_identity_running
assert_no_docker_pull "CDT-527 AC3 ir_daemon_identity_running (stale hb)"
if [ "$IR_RC" -eq 0 ]; then
  ok "CDT-527 AC3 ir_daemon_identity_running: running + stale hb → rc 0"
else
  bad "CDT-527 AC3 ir_daemon_identity_running stale hb: rc=$IR_RC err=$IR_ERR"
fi

fresh_case
seed_paired "197372681"
install_docker_mock down
run_ir ir_daemon_identity_running
if [ "$IR_RC" -eq 1 ]; then
  ok "CDT-527 AC3 ir_daemon_identity_running: down → rc 1"
else
  bad "CDT-527 AC3 ir_daemon_identity_running down: rc=$IR_RC err=$IR_ERR"
fi

fresh_case
seed_paired "197372681"
rm_docker_mock
run_ir ir_daemon_identity_running
if [ "$IR_RC" -eq 1 ]; then
  ok "CDT-527 AC3 ir_daemon_identity_running: CLI-absent → rc 1"
else
  bad "CDT-527 AC3 ir_daemon_identity_running CLI-absent: rc=$IR_RC err=$IR_ERR"
fi

# ir_daemon_running still rc 1 on stale hb + running (doctor unchanged)
fresh_case
seed_paired "197372681"
touch_ago "$STATE_ROOT/state/heartbeat" 300
install_docker_mock running
run_ir_daemon
if [ "$IRD_RC" -eq 1 ]; then
  ok "CDT-527 AC3 ir_daemon_running: stale hb + running → rc 1 (doctor unchanged)"
else
  bad "CDT-527 AC3 ir_daemon_running stale+running: rc=$IRD_RC err=$IRD_ERR"
fi

# ir_lock_held: absent / not held → rc 1 (must not create); held → rc 0
fresh_case
run_ir ir_lock_held
if [ "$IR_RC" -eq 1 ] && [ ! -f "$STATE_ROOT/state/poller.lock" ]; then
  ok "CDT-527 ir_lock_held: absent → rc 1, does not create lock"
else
  bad "CDT-527 ir_lock_held absent: rc=$IR_RC lock=$([ -f "$STATE_ROOT/state/poller.lock" ] && echo yes || echo no)"
fi

fresh_case
mkdir -m 700 -p "$STATE_ROOT/state"
: > "$STATE_ROOT/state/poller.lock"
run_ir ir_lock_held
if [ "$IR_RC" -eq 1 ]; then
  ok "CDT-527 ir_lock_held: file present but not held → rc 1"
else
  bad "CDT-527 ir_lock_held not-held: rc=$IR_RC err=$IR_ERR"
fi

fresh_case
mkdir -m 700 -p "$STATE_ROOT/state"
exec 8>"$STATE_ROOT/state/poller.lock"
if flock -n 8; then
  run_ir ir_lock_held
  if [ "$IR_RC" -eq 0 ]; then
    ok "CDT-527 ir_lock_held: exclusive lock held → rc 0"
  else
    bad "CDT-527 ir_lock_held held: rc=$IR_RC err=$IR_ERR"
  fi
  exec 8>&-
else
  bad "CDT-527 ir_lock_held: test could not take exclusive lock"
fi

# Setup keep-existing (printf 'n\n'): docker unavailable → rc 0, C1, one missing-check line
fresh_case
seed_paired "197372681"
seed_token "$SENTINEL"
rm_docker_mock
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-527 AC2 keep-existing CLI-absent: C1 harness rc 0" "$out" "$rc"
assert_no_compose_up "CDT-527 AC2 keep-existing CLI-absent"
if printf '%s' "$out" | grep -q 'docker CLI' && ! ir_out_has_token "$out"; then
  ok "CDT-527 AC2 keep-existing CLI-absent names docker CLI, no token"
else
  bad "CDT-527 AC2 keep-existing CLI-absent missing-check: out=$out"
fi

fresh_case
seed_paired "197372681"
seed_token "$SENTINEL"
install_docker_mock no-compose
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-527 AC2 keep-existing no-compose: C1 harness rc 0" "$out" "$rc"
assert_no_docker_pull "CDT-527 AC2 keep-existing no-compose"
if printf '%s' "$out" | grep -q 'compose v2' && ! ir_out_has_token "$out"; then
  ok "CDT-527 AC2 keep-existing no-compose names compose v2, no token"
else
  bad "CDT-527 AC2 keep-existing no-compose missing-check: out=$out"
fi

fresh_case
seed_paired "197372681"
seed_token "$SENTINEL"
install_docker_mock no-engine
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-527 AC2 keep-existing no-engine: C1 harness rc 0" "$out" "$rc"
if printf '%s' "$out" | grep -q 'engine' && ! ir_out_has_token "$out"; then
  ok "CDT-527 AC2 keep-existing no-engine names engine, no token"
else
  bad "CDT-527 AC2 keep-existing no-engine missing-check: out=$out"
fi

# running + empty hb → daemon-mode, no C1 (identity, not ir_daemon_running;
# CDT-567: start-daemon.sh runs and recreates)
fresh_case
seed_paired "197372681"
seed_token "$SENTINEL"
rm -f "$STATE_ROOT/state/heartbeat"
install_docker_mock running
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
assert_no_docker_pull "CDT-527 AC3 keep-existing running empty-hb"
if [ "$rc" -eq 0 ] && docker_mock_logged_up; then
  assert_daemon_mode "CDT-527 AC3 keep-existing running + empty hb: daemon-mode, no C1" "$out"
else
  bad "CDT-527 AC3 keep-existing running empty-hb rc=$rc up=$(docker_mock_logged_up && echo yes || echo no) out=$out"
fi
if printf '%s' "$out" | grep -q 'Start the Intercom daemon'; then
  bad "CDT-527 AC3 keep-existing running empty-hb: residual Y prompt (identity running must not prompt) out=$out"
else
  ok "CDT-527 AC3 keep-existing running empty-hb: no Y prompt while identity runs"
fi

# up-ok + EOF after keep-existing → start invoked, daemon-mode, no C1
fresh_case
seed_paired "197372681"
seed_token "$SENTINEL"
install_docker_mock up-ok
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
assert_no_docker_pull "CDT-527 AC4 keep-existing up-ok EOF"
if [ "$rc" -eq 0 ] && docker_mock_logged_up; then
  assert_daemon_mode "CDT-527 AC4 keep-existing up-ok + EOF: daemon-mode, compose up -d --build" "$out"
else
  bad "CDT-527 AC4 keep-existing up-ok EOF: rc=$rc up=$(docker_mock_logged_up && echo yes || echo no) log=$(tr '\n' ' ' < "${DOCKER_MOCK_LOG:-/dev/null}") out=$out"
fi

# printf n to start prompt → C1, no up
fresh_case
seed_paired "197372681"
install_docker_mock up-ok
out=$(printf 'n\nn\n' | bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-527 AC4 keep-existing n to start prompt: C1, no up" "$out" "$rc"
assert_no_compose_up "CDT-527 AC4 keep-existing n to start prompt"
if printf '%s' "$out" | grep -qi 'Start the Intercom daemon'; then
  ok "CDT-527 AC4 keep-existing n to start prompt: start prompt present"
else
  bad "CDT-527 AC4 keep-existing n to start prompt missing prompt: out=$out"
fi

# INTERCOM_UID=0 + up-ok on keep-existing → C1 rc 0, no up
fresh_case
seed_paired "197372681"
install_docker_mock up-ok
out=$(printf 'n\n' | env INTERCOM_UID=0 bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-527 AC4 keep-existing uid 0: C1 rc 0" "$out" "$rc"
assert_no_compose_up "CDT-527 AC4 keep-existing uid 0"
if printf '%s' "$out" | grep -qiE 'uid 0|uid0|INTERCOM_UID'; then
  ok "CDT-527 AC4 keep-existing uid 0: refuse line present"
else
  bad "CDT-527 AC4 keep-existing uid 0 missing refuse line: out=$out"
fi

# up-fail on keep-existing → C1 rc 0, no daemon-mode (must have attempted up)
fresh_case
seed_paired "197372681"
install_docker_mock up-fail
out=$(printf 'n\n' | bash "$SETUP" 2>&1)
rc=$?
assert_c1_harness "CDT-527 AC4 keep-existing up-fail: C1 rc 0" "$out" "$rc"
if docker_mock_logged_up; then
  ok "CDT-527 AC4 keep-existing up-fail: compose up attempted"
else
  bad "CDT-527 AC4 keep-existing up-fail did not invoke up: log=$(tr '\n' ' ' < "${DOCKER_MOCK_LOG:-/dev/null}")"
fi
if printf '%s' "$out" | grep -q 'BEGIN harness schedule prompt' \
  && ! printf '%s' "$out" | grep -qi 'do not arm watch.sh'; then
  ok "CDT-527 AC4 keep-existing up-fail: no daemon-mode"
else
  bad "CDT-527 AC4 keep-existing up-fail still daemon-mode: out=$out"
fi

# --start-daemon: unpaired → rc ≠ 0, no up (must not fall into pairing prompt)
fresh_case
rm -rf "$HOME/.config"
install_docker_mock up-ok
out=$(bash "$SETUP" --start-daemon 2>&1)
rc=$?
assert_no_compose_up "CDT-527 AC7 --start-daemon unpaired"
if [ "$rc" -ne 0 ] && ! printf '%s' "$out" | grep -q 'BEGIN harness schedule prompt' \
  && ! printf '%s' "$out" | grep -qi 'Telegram bot token'; then
  ok "CDT-527 AC7 --start-daemon unpaired: rc≠0, no up, no C1, no pairing prompt"
else
  bad "CDT-527 AC7 --start-daemon unpaired: rc=$rc out=$out"
fi

# --start-daemon running → up --force-recreate, daemon-mode rc 0, no keep-existing prompt
fresh_case
seed_paired "197372681"
install_docker_mock running
out=$(bash "$SETUP" --start-daemon 2>&1)
rc=$?
assert_no_docker_pull "CDT-527 AC7 --start-daemon running"
if [ "$rc" -eq 0 ] && docker_mock_logged_up \
  && ! printf '%s' "$out" | grep -qi 'keeping existing' \
  && ! printf '%s' "$out" | grep -qi 'Overwrite'; then
  assert_daemon_mode "CDT-527 AC7 --start-daemon running: up --force-recreate, daemon-mode rc 0, no keep-existing prompt" "$out"
else
  bad "CDT-527 AC7 --start-daemon running: rc=$rc up=$(docker_mock_logged_up && echo yes || echo no) out=$out"
fi

# --start-daemon up-ok paired → up logged, daemon-mode rc 0
fresh_case
seed_paired "197372681"
install_docker_mock up-ok
out=$(bash "$SETUP" --start-daemon 2>&1)
rc=$?
assert_no_docker_pull "CDT-527 AC7 --start-daemon up-ok"
if [ "$rc" -eq 0 ] && docker_mock_logged_up; then
  assert_daemon_mode "CDT-527 AC7 --start-daemon up-ok paired: up logged, daemon-mode rc 0" "$out"
else
  bad "CDT-527 AC7 --start-daemon up-ok: rc=$rc up=$(docker_mock_logged_up && echo yes || echo no) log=$(tr '\n' ' ' < "${DOCKER_MOCK_LOG:-/dev/null}") out=$out"
fi

# --start-daemon INTERCOM_UID=0 → rc ≠ 0, no C1, no up
fresh_case
seed_paired "197372681"
install_docker_mock up-ok
out=$(env INTERCOM_UID=0 bash "$SETUP" --start-daemon 2>&1)
rc=$?
assert_no_compose_up "CDT-527 AC7 --start-daemon uid 0"
if [ "$rc" -ne 0 ] && ! printf '%s' "$out" | grep -q 'BEGIN harness schedule prompt'; then
  ok "CDT-527 AC7 --start-daemon uid 0: rc≠0, no C1, no up"
else
  bad "CDT-527 AC7 --start-daemon uid 0: rc=$rc out=$out"
fi

# --start-daemon up-fail → rc ≠ 0, no C1
fresh_case
seed_paired "197372681"
install_docker_mock up-fail
out=$(bash "$SETUP" --start-daemon 2>&1)
rc=$?
if [ "$rc" -ne 0 ] && ! printf '%s' "$out" | grep -q 'BEGIN harness schedule prompt'; then
  ok "CDT-527 AC7 --start-daemon up-fail: rc≠0, no C1"
else
  bad "CDT-527 AC7 --start-daemon up-fail: rc=$rc out=$out"
fi

# --start-daemon docker unavailable → rc ≠ 0, no C1
fresh_case
seed_paired "197372681"
rm_docker_mock
out=$(bash "$SETUP" --start-daemon 2>&1)
rc=$?
assert_no_compose_up "CDT-527 AC7 --start-daemon docker unavailable"
if [ "$rc" -ne 0 ] && ! printf '%s' "$out" | grep -q 'BEGIN harness schedule prompt'; then
  ok "CDT-527 AC7 --start-daemon docker unavailable: rc≠0, no C1"
else
  bad "CDT-527 AC7 --start-daemon docker unavailable: rc=$rc out=$out"
fi

# unknown flag: exit 2 before keep-existing prompt
fresh_case
seed_paired "197372681"
out=$(printf 'n\n' | bash "$SETUP" --no-such-flag 2>&1)
rc=$?
assert_no_compose_up "CDT-527 unknown flag"
if [ "$rc" -eq 2 ] && ! printf '%s' "$out" | grep -qi 'Overwrite'; then
  ok "CDT-527 unknown flag: exit 2 before keep-existing prompt"
else
  bad "CDT-527 unknown flag: rc=$rc out=$out"
fi

# skills/setup/SKILL.md forwards --start-daemon (C9 ARGS + shift telegram)
if grep -q -- '--start-daemon' "$SETUP_MD" \
  && grep -q 'bash "$TG_SETUP" "$@"' "$SETUP_MD" \
  && grep -q '__A__' "$SETUP_MD" \
  && ! grep -q 'takes no flags' "$SETUP_MD"; then
  ok "CDT-527 AC7 skills/setup/SKILL.md C9-forwards --start-daemon"
else
  bad "CDT-527 AC7 skills/setup/SKILL.md missing C9 ARGS / --start-daemon / still takes-no-flags"
fi

# ---- CDT-527 T5 docs (AC9) — SKILL, runbook, docs/commands/setup, TDD ----------
# skills/setup/SKILL.md + setup-telegram.sh are T4; AC9 here greps T5-owned docs.
DOCS_SETUP="$PLUGIN_ROOT/docs/commands/setup.md"
SKILL_MD="${SKILL_MD:-$HERE/SKILL.md}"
RB="${RB:-$PLUGIN_ROOT/docs/runbooks/setup-telegram.md}"
TDD_MD="${TDD_MD:-$PLUGIN_ROOT/specs/TDD.md}"

if grep -q 'ir_docker_available' "$SKILL_MD" \
  && grep -q 'docker CLI' "$SKILL_MD" \
  && grep -q 'compose v2' "$SKILL_MD" \
  && grep -q 'docker info' "$SKILL_MD" \
  && grep -qi 'inspect' "$SKILL_MD" \
  && grep -q 'start-daemon.sh' "$SKILL_MD" \
  && grep -q -- '--start-daemon' "$SKILL_MD" \
  && grep -q -- '--force-recreate' "$SKILL_MD" \
  && grep -qi 'TTY-less' "$SKILL_MD" \
  && grep -qi 'alpine' "$SKILL_MD" \
  && grep -qi 'remaining args' "$SKILL_MD" \
  && grep -q 'skills/setup/SKILL.md' "$SKILL_MD" \
  && grep -qi 'watch.sh' "$SKILL_MD" \
  && grep -qiE 'operator-only|MUST NOT invoke' "$SKILL_MD" \
  && grep -qi 'probe.sh' "$SKILL_MD" \
  && grep -qiE 'not a setup gate|MUST NOT invoke it' "$SKILL_MD" \
  && grep -qiE 'never print|never put the token' "$SKILL_MD" \
  && ! grep -qF "$TEST_TOKEN" "$SKILL_MD" && ! grep -qF "$SENTINEL" "$SKILL_MD"; then
  ok "CDT-527 AC9 SKILL.md: ir_docker_available, start-daemon, --start-daemon, TTY-less alpine, remaining args, probe operator-only, no token"
else
  bad "CDT-527 AC9 SKILL.md missing docker-available/start-daemon/--start-daemon/TTY-less/remaining-args/probe/token contract"
fi

if [ -f "$RB" ] \
  && grep -q 'start-daemon.sh' "$RB" \
  && grep -q -- '--start-daemon' "$RB" \
  && grep -q -- '--force-recreate' "$RB" \
  && grep -qi 'TTY-less' "$RB" \
  && grep -qi 'alpine' "$RB" \
  && grep -qi 'watch.sh' "$RB" \
  && grep -qiE 'answers n|answer `n`|Answer `n`' "$RB" \
  && grep -Eq 'ir_docker_available|docker CLI|docker info' "$RB" \
  && grep -q 'probe.sh' "$RB" \
  && grep -qi 'operator-only' "$RB" \
  && grep -qi 'setup gate' "$RB" \
  && grep -qi 'stop the daemon' "$RB" \
  && grep -q '409' "$RB" \
  && grep -q "$ALPINE_DIGEST" "$RB" \
  && grep -qi '/setup telegram' "$RB" \
  && grep -qi 'not a manual compose' "$RB" \
  && grep -qiE 'do not print the token|never print' "$RB" \
  && ! grep -qF "$TEST_TOKEN" "$RB" && ! grep -qF "$SENTINEL" "$RB"; then
  ok "CDT-527 AC9 runbook: /setup telegram first start, start-daemon, C1 on n, TTY-less alpine, probe operator-only, digest+409, no token"
else
  bad "CDT-527 AC9 runbook missing first-start/start-daemon/C1-on-n/TTY-less/probe/digest contract"
fi

if [ -f "$DOCS_SETUP" ] \
  && grep -Eq 'ir_docker_available|docker CLI' "$DOCS_SETUP" \
  && grep -Eq 'compose v2|docker compose version' "$DOCS_SETUP" \
  && grep -q 'docker info' "$DOCS_SETUP" \
  && grep -q 'start-daemon.sh' "$DOCS_SETUP" \
  && grep -q -- '--start-daemon' "$DOCS_SETUP" \
  && grep -qi 'remaining args' "$DOCS_SETUP" \
  && grep -qi 'watch.sh' "$DOCS_SETUP" \
  && grep -qiE 'already-paired|already paired' "$DOCS_SETUP" \
  && grep -qiE 'never print|never paste' "$DOCS_SETUP" \
  && ! grep -qF "$TEST_TOKEN" "$DOCS_SETUP" && ! grep -qF "$SENTINEL" "$DOCS_SETUP"; then
  ok "CDT-527 AC9 docs/commands/setup.md: docker gate, start-daemon, remaining args, --start-daemon, C1, no token"
else
  bad "CDT-527 AC9 docs/commands/setup.md missing docker-gate/start-daemon/remaining-args/--start-daemon/token contract"
fi

if grep -q 'start-daemon.sh' "$TDD_MD"; then
  ok "CDT-527 AC9 specs/TDD.md coverage names start-daemon.sh"
else
  bad "CDT-527 AC9 specs/TDD.md SPEC-038 coverage missing start-daemon.sh"
fi

echo
echo "Results: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]; RC=$?
echo "VERIFY exit=$RC"
exit "$RC"
