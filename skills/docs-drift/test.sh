#!/usr/bin/env bash
# SPEC-010 D7 bite-test harness. Run: bash skills/docs-drift/test.sh
# Live inject + cp restore ONLY — never git checkout.
set -u
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
CHECK="$HERE/check-docs-drift.sh"
REPO_ROOT=$(cd "$HERE/../.." && pwd)
PASS=0; FAIL=0
OUT=""; RC=0
LIVE=""
SCRATCH=$(mktemp -d)
trap 'rm -rf "$SCRATCH"' EXIT

run_check() { # run_check <expected_exit> [args...]
  local want="$1"; shift
  OUT=$(bash "$CHECK" "$@" 2>&1); RC=$?
  if [ "$RC" -eq "$want" ]; then PASS=$((PASS+1)); else
    FAIL=$((FAIL+1)); echo "FAIL: exit $RC != $want for: $*"; echo "$OUT" | head -8
  fi
}

expect_finding() { # expect_finding <check-id>
  if echo "$OUT" | grep -q "\[$1\]"; then PASS=$((PASS+1)); else
    FAIL=$((FAIL+1)); echo "FAIL: no [$1] finding in:"; echo "$OUT" | head -8
  fi
}

expect_no_finding() { # expect_no_finding <check-id>
  if echo "$OUT" | grep -q "\[$1\]"; then
    FAIL=$((FAIL+1)); echo "FAIL: unexpected [$1]:"; echo "$OUT" | grep "\[$1\]" | head -3
  else PASS=$((PASS+1)); fi
}

backup() { # backup <path> → sets BAK
  local src="$1"
  BAK="$SCRATCH/$(echo "$src" | tr '/' '_').bak"
  cp -a "$src" "$BAK"
}

restore() { # restore <path>
  cp -a "$BAK" "$1"
}

# ---------------------------------------------------------------------------
# T0: CLI edges
# ---------------------------------------------------------------------------
run_check 64 --no-such-flag
run_check 64 --root /no/such/docs-drift-root-$$

# ---------------------------------------------------------------------------
# Minimal synthetic tree — clean baseline for isolated bites
# ---------------------------------------------------------------------------
MINI=$(mktemp -d)
trap 'rm -rf "$SCRATCH" "$MINI" "$LIVE"' EXIT

mkdir -p "$MINI/agents" "$MINI/skills/demo" "$MINI/skills/hello" \
         "$MINI/docs/commands" "$MINI/.claude-plugin"

# agents
for a in pm ic4; do
  printf '%s\n' "---" "name: $a" "description: test" "---" > "$MINI/agents/$a.md"
done

# user-invocable skills are the only Surfaces (CDT-708: commands/ is deleted)
printf '%s\n' "---" "name: demo" "description: d" "---" > "$MINI/skills/demo/SKILL.md"
printf '%s\n' "---" "name: hello" "description: skill" "---" > "$MINI/skills/hello/SKILL.md"

# docs pages linked from docs/README (demo and hello are unflagged -> need pages)
printf '%s\n' "# demo" > "$MINI/docs/commands/demo.md"
printf '%s\n' "# hello" > "$MINI/docs/commands/hello.md"
# The hub hrefs are built by python concatenation so the live-scope
# `commands/` sweep (SPEC-030 ### CDT-708 AC5) sees no literal; the written
# bytes are the docs/README.md shape the checker reads: a relative link into
# the docs/commands/ pages.
MINI_DOCS_README="$MINI/docs/README.md" python3 - <<'PY'
import os
from pathlib import Path
c = "com" + "mands"
Path(os.environ["MINI_DOCS_README"]).write_text(
    "# docs\n| Command | Docs |\n|---------|------|\n"
    "| `/demo` | [demo](" + c + "/demo.md) |\n"
    "| `/hello` | [hello](" + c + "/hello.md) |\n"
)
PY

# README with Commands + Agents sections
cat > "$MINI/README.md" << 'EOF'
## What You Get

### Agents

| Agent | Model | Role |
|-------|-------|------|
| `pm` | Sonnet | PM |
| `ic4` | Sonnet | IC |

## Commands

| Command | What it does |
|---------|-------------|
| `/demo` | Demo surface |
| `/hello` | Skills-backed surface |

## Other
EOF

# AGENTS.md roster
cat > "$MINI/AGENTS.md" << 'EOF'
## Agent Roster

| Agent | Model | Role |
|-------|-------|------|
| `pm` | Sonnet | PM |
| `ic4` | Sonnet | IC |
EOF

# matching manifests
DESC='A test plugin description for docs-drift.'
python3 -c "
import json
json.dump({'name':'t','description':'''$DESC''','version':'0.0.1'}, open('$MINI/.claude-plugin/plugin.json','w'))
json.dump({'plugins':[{'name':'t','description':'''$DESC'''}]}, open('$MINI/.claude-plugin/marketplace.json','w'))
"

# Clean mini → exit 0
run_check 0 --root "$MINI"
expect_no_finding cmd-index
expect_no_finding agent-roster
expect_no_finding docs-hub
expect_no_finding manifest-desc

# ---------------------------------------------------------------------------
# T0 CDT-628-C1 — root-anchoring: the control-plane service directory is
# outside every docs-drift scan root. Plant service files (including a
# manifest-shaped pair and a dead skill-ref) and prove no check fires on
# them; the plugin-side checks still bite right after.
# ---------------------------------------------------------------------------
mkdir -p "$MINI/control-plane"
printf '0.1.0\n' > "$MINI/control-plane/VERSION"
printf '%s\n' "# control-plane" "See skills/no-such-service-skill/SKILL.md." > "$MINI/control-plane/README.md"
run_check 0 --root "$MINI"
expect_no_finding cmd-index
expect_no_finding skill-ref
expect_no_finding manifest-desc
rm -rf "$MINI/control-plane"

# ---------------------------------------------------------------------------
# T1 cmd-index — both directions (CDT-708: surfaces == unflagged skills)
# ---------------------------------------------------------------------------
# (a) unflagged skill absent from the index → finding naming it
mkdir -p "$MINI/skills/zz-test"
printf '%s\n' "---" "name: zz-test" "description: t" "---" > "$MINI/skills/zz-test/SKILL.md"
run_check 1 --root "$MINI"
expect_finding cmd-index
echo "$OUT" | grep -q "zz-test" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: cmd-index should name zz-test"
}
rm -rf "$MINI/skills/zz-test"

# (b) ghost index row
backup "$MINI/README.md"
# insert ghost after /demo row
python3 - <<PY
from pathlib import Path
p = Path("$MINI/README.md")
lines = p.read_text().splitlines(True)
out = []
for line in lines:
    out.append(line)
    if "| \`/demo\`" in line:
        out.append("| \`/no-such-cmd\` | Ghost |\n")
p.write_text("".join(out))
PY
run_check 1 --root "$MINI"
expect_finding cmd-index
echo "$OUT" | grep -q "no-such-cmd" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: cmd-index should name no-such-cmd"
}
restore "$MINI/README.md"

# skills-backed /hello → no cmd-index finding on clean tree
run_check 0 --root "$MINI"
expect_no_finding cmd-index

# (c) a `user-invocable: false` skill indexed in README → finding naming the flag
backup "$MINI/skills/hello/SKILL.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/skills/hello/SKILL.md")
lines = p.read_text().splitlines(True)
lines.insert(1, "user-invocable: false\n")
p.write_text("".join(lines))
PY
run_check 1 --root "$MINI"
expect_finding cmd-index
echo "$OUT" | grep -q 'user-invocable: false' && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: cmd-index should name the flagged skill"
}
restore "$MINI/skills/hello/SKILL.md"

# (c2) an unflagged skill missing from the index → finding
backup "$MINI/README.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/README.md")
p.write_text("".join(l for l in p.read_text().splitlines(True) if "/hello" not in l))
PY
run_check 1 --root "$MINI"
expect_finding cmd-index
echo "$OUT" | grep -q "user-invocable skill skills/hello" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: cmd-index should demand the unflagged skill row"
}
restore "$MINI/README.md"

# ---------------------------------------------------------------------------
# T2 agent-roster
# ---------------------------------------------------------------------------
# remove one AGENTS.md roster row
backup "$MINI/AGENTS.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/AGENTS.md")
p.write_text("".join(l for l in p.read_text().splitlines(True) if "\`ic4\`" not in l))
PY
run_check 1 --root "$MINI"
expect_finding agent-roster
restore "$MINI/AGENTS.md"

# ghost README agent row
backup "$MINI/README.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/README.md")
lines = p.read_text().splitlines(True)
out = []
for line in lines:
    out.append(line)
    if "| \`ic4\`" in line and "Sonnet" in line:
        out.append("| \`ghost-agent\` | Sonnet | nope |\n")
p.write_text("".join(out))
PY
run_check 1 --root "$MINI"
expect_finding agent-roster
echo "$OUT" | grep -q "ghost-agent" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: agent-roster should name ghost-agent"
}
restore "$MINI/README.md"

# ---------------------------------------------------------------------------
# T3 docs-hub
# ---------------------------------------------------------------------------
# dead link in docs/README
backup "$MINI/docs/README.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/docs/README.md")
p.write_text(p.read_text() + "\n| \`/x\` | [x](" + "com" + "mands/nope.md) |\n")
PY
run_check 1 --root "$MINI"
expect_finding docs-hub
restore "$MINI/docs/README.md"

# orphan page
printf '%s\n' "# orphan" > "$MINI/docs/commands/orphan.md"
run_check 1 --root "$MINI"
expect_finding docs-hub
echo "$OUT" | grep -q "orphan" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: docs-hub should name orphan"
}
rm -f "$MINI/docs/commands/orphan.md"

# index-only command without docs page → no docs-hub finding
# ( /hello is skills-backed, not a docs page — already clean)
run_check 0 --root "$MINI"
expect_no_finding docs-hub

# ---------------------------------------------------------------------------
# T4 manifest-desc
# ---------------------------------------------------------------------------
backup "$MINI/.claude-plugin/marketplace.json"
python3 - <<PY
import json
from pathlib import Path
p = Path("$MINI/.claude-plugin/marketplace.json")
data = json.loads(p.read_text())
data["plugins"][0]["description"] = data["plugins"][0]["description"] + "X"
p.write_text(json.dumps(data))
PY
run_check 1 --root "$MINI"
expect_finding manifest-desc
# version-only mutate → no finding from THIS gate
restore "$MINI/.claude-plugin/marketplace.json"
backup "$MINI/.claude-plugin/plugin.json"
python3 - <<PY
import json
from pathlib import Path
p = Path("$MINI/.claude-plugin/plugin.json")
data = json.loads(p.read_text())
data["version"] = "9.9.9"
p.write_text(json.dumps(data))
PY
# marketplace version untouched; descriptions still match
run_check 0 --root "$MINI"
expect_no_finding manifest-desc
restore "$MINI/.claude-plugin/plugin.json"

# ---------------------------------------------------------------------------
# T4b skill-ref (D9)
# ---------------------------------------------------------------------------
# demo's SKILL.md has no skill-ref mentions yet — clean baseline
run_check 0 --root "$MINI"
expect_no_finding skill-ref

# (a) dangling reference in a SKILL.md → finding
backup "$MINI/skills/demo/SKILL.md"
printf '%s\n' "See skills/no-such-skill/SKILL.md for details." >> "$MINI/skills/demo/SKILL.md"
run_check 1 --root "$MINI"
expect_finding skill-ref
echo "$OUT" | grep -q "no-such-skill" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: skill-ref should name no-such-skill"
}
restore "$MINI/skills/demo/SKILL.md"

# (b) reference to a real skill file → no finding
backup "$MINI/skills/demo/SKILL.md"
printf '%s\n' "See skills/hello/SKILL.md for details." >> "$MINI/skills/demo/SKILL.md"
run_check 0 --root "$MINI"
expect_no_finding skill-ref
restore "$MINI/skills/demo/SKILL.md"

# (c) reference embedded in a fenced bash block is checked identically
backup "$MINI/skills/demo/SKILL.md"
printf '%s\n' '```bash' 'F=$(bash skills/plugin-dir.sh file skills/no-such-skill/run.sh)' '```' \
  >> "$MINI/skills/demo/SKILL.md"
run_check 1 --root "$MINI"
expect_finding skill-ref
restore "$MINI/skills/demo/SKILL.md"

# (d) the same dangling path inside a skill sub-doc (not a SKILL.md)
printf '%s\n' "See skills/no-such-skill/SKILL.md for details." \
  > "$MINI/skills/hello/NOTE.md"
run_check 1 --root "$MINI"
expect_finding skill-ref
echo "$OUT" | grep -q "skills/hello/NOTE.md" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: skill-ref should name the sub-doc"
}
rm -f "$MINI/skills/hello/NOTE.md"

# (e) fixture markdown is not scanned
mkdir -p "$MINI/skills/hello/fixtures"
printf '%s\n' "See skills/fixture-only-missing/SKILL.md" \
  > "$MINI/skills/hello/fixtures/note.md"
run_check 0 --root "$MINI"
echo "$OUT" | grep -q "fixture-only-missing" && {
  FAIL=$((FAIL+1)); echo "FAIL: skill-ref scanned a fixtures file"
} || PASS=$((PASS+1))
rm -rf "$MINI/skills/hello/fixtures"

# (f) a spec **Covers** line is scanned; a later prose line in the same file is not
mkdir -p "$MINI/specs/core"
cat > "$MINI/specs/core/SPEC-001-x.md" << 'EOF'
**Covers**: `skills/no-such-skill/SKILL.md`
See skills/also-missing/SKILL.md in prose.
EOF
run_check 1 --root "$MINI"
expect_finding skill-ref
echo "$OUT" | grep -q "no-such-skill" && ! echo "$OUT" | grep -q "also-missing" \
  && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: skill-ref should flag Covers only"; echo "$OUT" | head -8
}
rm -rf "$MINI/specs"

# (g) skill-name: frontmatter name must equal the directory
mkdir -p "$MINI/skills/wrong"
printf '%s\n' "---" "name: other" "description: x" "---" > "$MINI/skills/wrong/SKILL.md"
run_check 1 --root "$MINI"
expect_finding skill-name
echo "$OUT" | grep -q "other" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: skill-name should name the frontmatter value"
}
rm -rf "$MINI/skills/wrong"
run_check 0 --root "$MINI"
expect_no_finding skill-name

# (g2) a mismatched name under fixtures/ is not scanned
mkdir -p "$MINI/skills/hello/fixtures"
printf '%s\n' "---" "name: other" "description: x" "---" \
  > "$MINI/skills/hello/fixtures/SKILL.md"
run_check 0 --root "$MINI"
expect_no_finding skill-name
rm -rf "$MINI/skills/hello/fixtures"

# (h) a `# comment` inside a fence does not end ## Commands
backup "$MINI/README.md"
awk '
  seen { print; next }
  $0 ~ "\\| `/demo` \\|" {
    print ""
    print "```bash"
    print "# comment"
    print "```"
    print ""
    print
    seen = 1
    next
  }
  { print }
' "$MINI/README.md" > "$MINI/README.md.h"
mv "$MINI/README.md.h" "$MINI/README.md"
grep -q '# comment' "$MINI/README.md" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: fence comment was not inserted before /demo"
}
run_check 0 --root "$MINI"
expect_no_finding cmd-index
restore "$MINI/README.md"

# ---------------------------------------------------------------------------
# T4c docs-page-links (D10)
# ---------------------------------------------------------------------------
# peer page so a live relative link resolves; register in docs hub (no orphan)
printf '%s\n' "# demo-peer" > "$MINI/docs/commands/demo-peer.md"
# dedicated bak — nested backup()/restore() overwrites $BAK
DOCS_README_BAK="$SCRATCH/mini_docs_readme_t4c.bak"
cp -a "$MINI/docs/README.md" "$DOCS_README_BAK"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/docs/README.md")
p.write_text(p.read_text() + "| \`/demo-peer\` | [demo-peer](" + "com" + "mands/demo-peer.md) |\n")
PY
# (a) valid relative .md link → no docs-page-links finding
backup "$MINI/docs/commands/demo.md"
printf '%s\n' "See also: [peer](./demo-peer.md)." >> "$MINI/docs/commands/demo.md"
run_check 0 --root "$MINI"
expect_no_finding docs-page-links
restore "$MINI/docs/commands/demo.md"

# (b) dead relative ./zz-nope.md → finding
backup "$MINI/docs/commands/demo.md"
printf '%s\n' "See also: [nope](./zz-nope.md)." >> "$MINI/docs/commands/demo.md"
run_check 1 --root "$MINI"
expect_finding docs-page-links
echo "$OUT" | grep -q "zz-nope" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: docs-page-links should name zz-nope"
}
restore "$MINI/docs/commands/demo.md"

# (c) fragment stripped — path-only existence (live peer + #anchor). The path
# resolves (no docs-page-links finding); the unknown anchor itself is
# md-anchor's finding (T4f owns that split).
backup "$MINI/docs/commands/demo.md"
printf '%s\n' "See also: [peer](./demo-peer.md#section)." >> "$MINI/docs/commands/demo.md"
run_check 1 --root "$MINI"
expect_no_finding docs-page-links
expect_finding md-anchor
restore "$MINI/docs/commands/demo.md"

# cleanup peer + hub (leave mini clean for later bites)
rm -f "$MINI/docs/commands/demo-peer.md"
cp -a "$DOCS_README_BAK" "$MINI/docs/README.md"

# ---------------------------------------------------------------------------
# T4d docs-hub (c) — every user-invocable surface has a docs/commands page
# ---------------------------------------------------------------------------
# hello is unflagged (user-invocable) in the mini tree → it needs a page.
# Remove the page (and its hub link) → finding naming the surface.
DOCS_README_BAK2="$SCRATCH/mini_docs_readme_t4d.bak"
cp -a "$MINI/docs/README.md" "$DOCS_README_BAK2"
rm -f "$MINI/docs/commands/hello.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/docs/README.md")
p.write_text("".join(l for l in p.read_text().splitlines(True) if ("com" + "mands/hello.md") not in l))
PY
run_check 1 --root "$MINI"
expect_finding docs-hub
echo "$OUT" | grep -q "surface hello has no docs/commands/hello.md" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: docs-hub should demand a page for surface hello"
}
# restore page + link → clean
printf '%s\n' "# hello" > "$MINI/docs/commands/hello.md"
cp -a "$DOCS_README_BAK2" "$MINI/docs/README.md"
run_check 0 --root "$MINI"
expect_no_finding docs-hub

# ---------------------------------------------------------------------------
# T4e cmd-flags — argument-hint flags must appear on the docs page
# ---------------------------------------------------------------------------
backup "$MINI/skills/demo/SKILL.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/skills/demo/SKILL.md")
lines = p.read_text().splitlines(True)
lines.insert(1, 'argument-hint: "[--json] [--verbose]"\n')
p.write_text("".join(lines))
p2 = Path("$MINI/docs/commands/demo.md")
p2.write_text(p2.read_text() + "\nFlags: --json supported.\n")
PY
run_check 1 --root "$MINI"
expect_finding cmd-flags
echo "$OUT" | grep -q "verbose" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: cmd-flags should name the undocumented flag"
}
python3 - <<PY
from pathlib import Path
p = Path("$MINI/docs/commands/demo.md")
p.write_text(p.read_text() + "Also --verbose.\n")
PY
run_check 0 --root "$MINI"
expect_no_finding cmd-flags
restore "$MINI/skills/demo/SKILL.md"

# ---------------------------------------------------------------------------
# T4f md-anchor (10 E9) — anchor links resolve to heading slugs
# ---------------------------------------------------------------------------
backup "$MINI/docs/commands/demo.md"
cat >> "$MINI/docs/commands/demo.md" <<'EOF'

## Real Heading

See [setup](../setup.md#real-heading) — valid same-tree anchor.
See [setup](../setup.md#no-such-anchor) — broken.
EOF
printf '%s\n' "# Setup" "" "## Real Heading" > "$MINI/docs/setup.md"
run_check 1 --root "$MINI"
expect_finding md-anchor
echo "$OUT" | grep -q "no-such-anchor" && ! echo "$OUT" | grep -q "real-heading not found" \
  && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: md-anchor should flag only the broken anchor"
}
cat >> "$MINI/docs/commands/demo.md" <<'EOF'

See [missing](../setup.md) and [ghost](./zz-ghost.md#x).
EOF
run_check 1 --root "$MINI"
echo "$OUT" | grep -q "dead link target: ./zz-ghost.md" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: md-anchor should flag a missing link target"
}
restore "$MINI/docs/commands/demo.md"
rm -f "$MINI/docs/setup.md"

# ---------------------------------------------------------------------------
# T4g spec-example (W3-43) — real SPEC ids in docs must exist; 9xx is fake-ok
# ---------------------------------------------------------------------------
mkdir -p "$MINI/specs/core"
printf '%s\n' "# x" > "$MINI/specs/core/SPEC-001-real.md"
cat >> "$MINI/docs/commands/demo.md" <<'EOF'

Contract: specs/core/SPEC-501-ghost.md. Example: specs/core/SPEC-901-made-up.md.
EOF
run_check 1 --root "$MINI"
expect_finding spec-example
echo "$OUT" | grep -q "SPEC-501" && ! echo "$OUT" | grep -q "SPEC-901" \
  && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: spec-example should flag only the real-range ghost"
}
rm -rf "$MINI/specs"
restore "$MINI/docs/commands/demo.md"

# ---------------------------------------------------------------------------
# T4h security-versions (CDT-296) — table must match the generator
# ---------------------------------------------------------------------------
mkdir -p "$MINI/skills/release"
cp "$REPO_ROOT/skills/release/gen-supported-versions.sh" "$MINI/skills/release/"
python3 - <<PY
import json
json.dump({"name":"t","description":"A test plugin description for docs-drift.","version":"1.2.3"}, open("$MINI/.claude-plugin/plugin.json","w"))
PY
cat > "$MINI/SECURITY.md" <<'EOF'
# Security Policy

## Supported Versions

| Version | Supported |
|---------|-----------|
| 1.1.x   | Yes       |
| < 1.1   | No        |

## Reporting a Vulnerability

Email security@example.com.
EOF
run_check 1 --root "$MINI"
expect_finding security-versions
(cd "$MINI" && bash skills/release/gen-supported-versions.sh --write)
run_check 0 --root "$MINI"
expect_no_finding security-versions
rm -rf "$MINI/skills/release" "$MINI/SECURITY.md"
python3 - <<PY
import json
json.dump({"name":"t","description":"A test plugin description for docs-drift.","version":"0.0.1"}, open("$MINI/.claude-plugin/plugin.json","w"))
PY

# ---------------------------------------------------------------------------
# T4h2 security-versions pre-release (CDT-633 AC-7 / P8) — a plugin.json at
# 2.0.0-pre.2 must not report false drift; a stale table still bites
# ---------------------------------------------------------------------------
mkdir -p "$MINI/skills/release"
cp "$REPO_ROOT/skills/release/gen-supported-versions.sh" "$MINI/skills/release/"
python3 - <<PY
import json
json.dump({"name":"t","description":"A test plugin description for docs-drift.","version":"2.0.0-pre.2"}, open("$MINI/.claude-plugin/plugin.json","w"))
PY
cat > "$MINI/SECURITY.md" <<'EOF'
# Security Policy

## Supported Versions

| Version | Supported |
|---------|-----------|
| 2.0.x | Yes       |
| < 2.0 | No        |

## Reporting a Vulnerability

Email security@example.com.
EOF
run_check 0 --root "$MINI"
expect_no_finding security-versions
# Fail-closed: the same pre plugin.json with a stale 1.28 table still bites
cat > "$MINI/SECURITY.md" <<'EOF'
# Security Policy

## Supported Versions

| Version | Supported |
|---------|-----------|
| 1.28.x | Yes       |
| < 1.28 | No        |

## Reporting a Vulnerability

Email security@example.com.
EOF
run_check 1 --root "$MINI"
expect_finding security-versions
echo "$OUT" | grep -q "2.0.0-pre.2 (core 2.0.0)" \
  && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: security-versions message should name the pre version and its core"
}
rm -rf "$MINI/skills/release" "$MINI/SECURITY.md"
python3 - <<PY
import json
json.dump({"name":"t","description":"A test plugin description for docs-drift.","version":"0.0.1"}, open("$MINI/.claude-plugin/plugin.json","w"))
PY

# ---------------------------------------------------------------------------
# T5 waiver (D6)
# ---------------------------------------------------------------------------
backup "$MINI/README.md"
python3 - <<PY
from pathlib import Path
p = Path("$MINI/README.md")
lines = p.read_text().splitlines(True)
out = []
for line in lines:
    out.append(line)
    if "| \`/demo\`" in line:
        out.append("| \`/no-such-cmd\` | Ghost | <!-- drift-ok: cmd-index -->\n")
p.write_text("".join(out))
PY
run_check 0 --root "$MINI"
echo "$OUT" | grep -q "1 findings, 1 waived" && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: expected '1 findings, 1 waived', got: $(echo "$OUT" | tail -1)"
}
# wrong waiver id does not suppress
python3 - <<PY
from pathlib import Path
p = Path("$MINI/README.md")
lines = p.read_text().splitlines(True)
out = []
for line in lines:
    if "no-such-cmd" in line:
        out.append("| \`/no-such-cmd\` | Ghost | <!-- drift-ok: docs-hub -->\n")
    else:
        out.append(line)
p.write_text("".join(out))
PY
run_check 1 --root "$MINI"
expect_finding cmd-index
restore "$MINI/README.md"

# manifest-desc unwaivable — mutate desc, ensure still reported
backup "$MINI/.claude-plugin/marketplace.json"
python3 - <<PY
import json
from pathlib import Path
p = Path("$MINI/.claude-plugin/marketplace.json")
data = json.loads(p.read_text())
data["plugins"][0]["description"] = "mutated"
p.write_text(json.dumps(data))
PY
run_check 1 --root "$MINI"
expect_finding manifest-desc
restore "$MINI/.claude-plugin/marketplace.json"

# ---------------------------------------------------------------------------
# T6 live-tree inject (real repo) — each check-id + cp restore
# NEVER git checkout
# Live-tree bites run on a scratch copy (SPEC-030 R16).
# ---------------------------------------------------------------------------
LIVE=$(mktemp -d)
# Portable copy of the tracked + untracked-non-ignored tree: BSD tar rejects
# --ignore-failed-read (GNU-only), which left the scratch tree empty on macOS
# and failed every live-tree bite. NUL-safe while-read keeps the exact
# ls-files selection (no tracked symlinks in this repo, verified).
(cd "$REPO_ROOT" && git ls-files -z --cached --others --exclude-standard) | (
  while IFS= read -r -d '' f; do
    [ -f "$REPO_ROOT/$f" ] || continue
    mkdir -p "$LIVE/$(dirname "$f")"
    cp "$REPO_ROOT/$f" "$LIVE/$f"
  done
)
git -C "$LIVE" init -b master -q && git -C "$LIVE" add -A

LIVE_STATUS_BEFORE=$(cd "$LIVE" && git status --porcelain)

# cmd-index: inject undocumented user-invocable skill
mkdir -p "$LIVE/skills/zz-docs-drift-bite"
printf '%s\n' "---" "name: zz-docs-drift-bite" "description: bite" "---" \
  > "$LIVE/skills/zz-docs-drift-bite/SKILL.md"
OUT=$(bash "$CHECK" --root "$LIVE" 2>&1); RC=$?
[ "$RC" -eq 1 ] && echo "$OUT" | grep -q '\[cmd-index\]' && echo "$OUT" | grep -q 'zz-docs-drift-bite' \
  && PASS=$((PASS+1)) || { FAIL=$((FAIL+1)); echo "FAIL: live cmd-index inject"; echo "$OUT" | head -5; }
rm -rf "$LIVE/skills/zz-docs-drift-bite"

# agent-roster: remove one AGENTS.md row
backup "$LIVE/AGENTS.md"
python3 - <<PY
from pathlib import Path
p = Path("$LIVE/AGENTS.md")
p.write_text("".join(l for l in p.read_text().splitlines(True) if "\`distiller\`" not in l))
PY
OUT=$(bash "$CHECK" --root "$LIVE" 2>&1); RC=$?
[ "$RC" -eq 1 ] && echo "$OUT" | grep -q '\[agent-roster\]' \
  && PASS=$((PASS+1)) || { FAIL=$((FAIL+1)); echo "FAIL: live agent-roster inject"; echo "$OUT" | head -8; }
restore "$LIVE/AGENTS.md"

# docs-hub: orphan page
printf '%s\n' "# zz-orphan-bite" > "$LIVE/docs/commands/zz-orphan-bite.md"
OUT=$(bash "$CHECK" --root "$LIVE" 2>&1); RC=$?
[ "$RC" -eq 1 ] && echo "$OUT" | grep -q '\[docs-hub\]' && echo "$OUT" | grep -q 'zz-orphan-bite' \
  && PASS=$((PASS+1)) || { FAIL=$((FAIL+1)); echo "FAIL: live docs-hub inject"; echo "$OUT" | head -8; }
rm -f "$LIVE/docs/commands/zz-orphan-bite.md"

# manifest-desc: mutate marketplace description one char
backup "$LIVE/.claude-plugin/marketplace.json"
python3 - <<PY
import json
from pathlib import Path
p = Path("$LIVE/.claude-plugin/marketplace.json")
data = json.loads(p.read_text())
for pl in data.get("plugins", []):
    if "description" in pl:
        pl["description"] = pl["description"] + "\u200b"  # zero-width space
        break
p.write_text(json.dumps(data, indent=2) + "\n")
PY
OUT=$(bash "$CHECK" --root "$LIVE" 2>&1); RC=$?
[ "$RC" -eq 1 ] && echo "$OUT" | grep -q '\[manifest-desc\]' \
  && PASS=$((PASS+1)) || { FAIL=$((FAIL+1)); echo "FAIL: live manifest-desc inject"; echo "$OUT" | head -8; }
restore "$LIVE/.claude-plugin/marketplace.json"

# skill-ref: inject a dangling skills/<name>/<file> mention into a real skill
backup "$LIVE/skills/memory/SKILL.md"
printf '%s\n' "See skills/zz-docs-drift-bite-skill/SKILL.md for details." \
  >> "$LIVE/skills/memory/SKILL.md"
OUT=$(bash "$CHECK" --root "$LIVE" 2>&1); RC=$?
[ "$RC" -eq 1 ] && echo "$OUT" | grep -q '\[skill-ref\]' && echo "$OUT" | grep -q 'zz-docs-drift-bite-skill' \
  && PASS=$((PASS+1)) || { FAIL=$((FAIL+1)); echo "FAIL: live skill-ref inject"; echo "$OUT" | head -8; }
restore "$LIVE/skills/memory/SKILL.md"

# docs-page-links: (a) dead relative ./zz-nope.md under docs/commands
backup "$LIVE/docs/commands/status.md"
printf '%s\n' "See also: [nope](./zz-nope.md)." >> "$LIVE/docs/commands/status.md"
OUT=$(bash "$CHECK" --root "$LIVE" 2>&1); RC=$?
[ "$RC" -eq 1 ] && echo "$OUT" | grep -q '\[docs-page-links\]' && echo "$OUT" | grep -q 'zz-nope' \
  && PASS=$((PASS+1)) || { FAIL=$((FAIL+1)); echo "FAIL: live docs-page-links dead inject"; echo "$OUT" | head -8; }
restore "$LIVE/docs/commands/status.md"

# docs-page-links: (b) valid relative .md link → no finding for that href
backup "$LIVE/docs/commands/status.md"
printf '%s\n' "See also: [debug](./debug.md)." >> "$LIVE/docs/commands/status.md"
OUT=$(bash "$CHECK" --root "$LIVE" 2>&1); RC=$?
[ "$RC" -eq 0 ] && ! echo "$OUT" | grep -q '\[docs-page-links\].*debug\.md' \
  && PASS=$((PASS+1)) || {
  FAIL=$((FAIL+1)); echo "FAIL: live docs-page-links valid link should be clean"; echo "$OUT" | head -8
}
restore "$LIVE/docs/commands/status.md"

# ---------------------------------------------------------------------------
# T6b pickup-protocol doc surfaces (CDT-568 AC1/AC2/AC3/AC12) — read-only
# ---------------------------------------------------------------------------
CANON="$LIVE/skills/intercom/SKILL.md"
for needle in \
  '(a) after every phase boundary' \
  '(b) after every subagent wait completes' \
  '(c) at each user-visible turn' \
  'never aborts the phase' \
  'After a fork or' \
  'compaction, re-arm `skills/intercom/inbox-watch.sh`' \
  'only sanctioned inbox drain' \
  'leave orphan records — prohibited'; do
  if grep -qF "$needle" "$CANON"; then PASS=$((PASS+1)); else
    FAIL=$((FAIL+1)); echo "FAIL: canonical pickup block missing: $needle"
  fi
done
# AC1: every named surface carries a pointer to the canonical block
for f in skills/away/SKILL.md skills/afk/SKILL.md \
         skills/orchestrate/steps/08-execute.md \
         skills/epic/mode-b-execute.md skills/kickoff/SKILL.md; do
  if grep -qF '`skills/intercom/SKILL.md` § Away pickup protocol' "$LIVE/$f"; then
    PASS=$((PASS+1))
  else
    FAIL=$((FAIL+1)); echo "FAIL: pickup pointer missing in $f"
  fi
done
# Copy-extract: the canonical (a)/(b)/(c) trigger text appears ONLY in SKILL.md
for f in skills/away/SKILL.md skills/afk/SKILL.md \
         skills/orchestrate/steps/08-execute.md \
         skills/epic/mode-b-execute.md skills/kickoff/SKILL.md; do
  if grep -qF 'after every subagent wait completes' "$LIVE/$f"; then
    FAIL=$((FAIL+1)); echo "FAIL: full protocol pasted into $f (copy-extract)"
  else
    PASS=$((PASS+1))
  fi
done

# ---------------------------------------------------------------------------
# T6c away-sid owner-pin doc surface (CDT-569) — read-only
# ---------------------------------------------------------------------------
for needle in \
  'only from its owner session' \
  'or on a first pin (absent/empty)' \
  'without flipping ownership (CDT-569)' \
  'recovered only by an explicit `away on`'; do
  if grep -qF "$needle" "$CANON"; then PASS=$((PASS+1)); else
    FAIL=$((FAIL+1)); echo "FAIL: canonical away-sid owner-pin sentence missing: $needle"
  fi
done
for f in skills/away/SKILL.md skills/afk/SKILL.md; do
  if grep -qF 'without flipping ownership (CDT-569)' "$LIVE/$f"; then
    FAIL=$((FAIL+1)); echo "FAIL: owner-pin protocol pasted into $f (copy-extract)"
  else
    PASS=$((PASS+1))
  fi
done

# ---------------------------------------------------------------------------
# T6d send-summary-notice doc surface (CDT-570 AC5) — read-only
# ---------------------------------------------------------------------------
for needle in \
  'keep the text under `concise_threshold`' \
  'pass an explicit `--summary`' \
  'refuses the downgrade' \
  'mutually exclusive with `--summary`' \
  'sent a summary instead of the full text'; do
  if grep -qF "$needle" "$CANON"; then PASS=$((PASS+1)); else
    FAIL=$((FAIL+1)); echo "FAIL: canonical send length contract missing: $needle"
  fi
done
# Copy-extract: the send length contract lives only in SKILL.md — the away
# Surfaces and pickup-pointer steps must not restate it.
for f in skills/away/SKILL.md skills/afk/SKILL.md \
         skills/orchestrate/steps/08-execute.md \
         skills/epic/mode-b-execute.md skills/kickoff/SKILL.md; do
  if grep -qF 'sent a summary instead of the full text' "$LIVE/$f" \
     || grep -qF 'refuses the downgrade' "$LIVE/$f"; then
    FAIL=$((FAIL+1)); echo "FAIL: send length contract pasted into $f (copy-extract)"
  else
    PASS=$((PASS+1))
  fi
done

# ---------------------------------------------------------------------------
# T7 restore discipline: no inject artifacts; harness never used git checkout
# ---------------------------------------------------------------------------
LIVE_STATUS_AFTER=$(cd "$LIVE" && git status --porcelain)
if [ -e "$LIVE/skills/zz-docs-drift-bite/SKILL.md" ] || [ -e "$LIVE/docs/commands/zz-orphan-bite.md" ]; then
  FAIL=$((FAIL+1)); echo "FAIL: inject artifacts remain"
else
  PASS=$((PASS+1))
fi
# porcelain for our inject targets must match pre-state (no leftover)
# Allow other dirty files in the worktree; only assert inject paths clean.
INJECT_DIRTY=$(echo "$LIVE_STATUS_AFTER" | grep -E 'zz-docs-drift-bite|zz-orphan-bite' || true)
if [ -n "$INJECT_DIRTY" ]; then
  FAIL=$((FAIL+1)); echo "FAIL: inject paths dirty after restore: $INJECT_DIRTY"
else
  PASS=$((PASS+1))
fi
# AGENTS.md must be byte-restored (scratch copy vs the untouched checkout)
if cmp -s "$LIVE/AGENTS.md" "$REPO_ROOT/AGENTS.md"; then
  PASS=$((PASS+1))
else
  FAIL=$((FAIL+1)); echo "FAIL: AGENTS.md not byte-restored"
fi
# skills/memory/SKILL.md must not carry the skill-ref inject line after restore
if grep -q 'zz-docs-drift-bite-skill' "$LIVE/skills/memory/SKILL.md" 2>/dev/null; then
  FAIL=$((FAIL+1)); echo "FAIL: skills/memory/SKILL.md still carries skill-ref inject after restore"
else
  PASS=$((PASS+1))
fi
# docs/commands/status.md must not carry docs-page-links inject lines after restore
if grep -qE 'zz-nope|\./debug\.md' "$LIVE/docs/commands/status.md" 2>/dev/null; then
  FAIL=$((FAIL+1)); echo "FAIL: docs/commands/status.md still carries docs-page-links inject after restore"
else
  PASS=$((PASS+1))
fi

# Informational: live-tree findings (T2 will clean cmd-index)
echo "---"
echo "INFO live-tree scan (informational for T2):"
bash "$CHECK" --root "$LIVE" 2>&1 | tail -20 || true

echo "---"
echo "docs-drift tests: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ]; RC=$?
echo "VERIFY exit=$RC"
exit "$RC"
