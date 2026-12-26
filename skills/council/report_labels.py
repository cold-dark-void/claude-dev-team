"""Report claim labeling (SPEC-033 M14(g); WP 1-15 AC H, interface contract C6).

Resolves which claim a judge verdict belongs to, and renders the claim id
alongside its text in the finalize report. Imported by engine.sh's finalize
heredoc via COUNCIL_SKILL_DIR on sys.path. label_verdict never returns "?"
for a claim id.
"""


def resolve_claims(plan, evidence_raw, judge_items):
    """Return list of dict(claim_id, claim, source_locator, claim_type).

    Source order (first non-empty wins):
      1. plan.claims[] (M14 per-AC claims).
      2. single-claim scope ("claim" / "from-retro"): one c0 from
         plan.resolved_claim (from-retro) or plan.scope_arg (claim).
      3. evidence extracted_claims / claims, with c<i> given where the
         item carries no id.
      4. judge items.
    """
    if not isinstance(plan, dict):
        plan = {}

    plan_claims = plan.get("claims")
    if isinstance(plan_claims, list) and plan_claims:
        out = []
        for c in plan_claims:
            if not isinstance(c, dict):
                continue
            out.append({
                "claim_id": c.get("claim_id", ""),
                "claim": c.get("claim", ""),
                "source_locator": c.get("source_locator", ""),
                "claim_type": c.get("claim_type", "factual"),
            })
        if out:
            return out

    scope = plan.get("scope")
    single_text = ""
    if scope == "from-retro":
        single_text = plan.get("resolved_claim") or ""
    elif scope == "claim":
        single_text = plan.get("scope_arg") or ""
    if single_text:
        return [{
            "claim_id": "c0",
            "claim": single_text,
            "source_locator": "",
            "claim_type": "factual",
        }]

    if isinstance(evidence_raw, dict):
        extracted = evidence_raw.get("extracted_claims", evidence_raw.get("claims", []))
    else:
        extracted = []
    if isinstance(extracted, list) and extracted:
        out = []
        for i, c in enumerate(extracted):
            if isinstance(c, dict):
                cid = c.get("claim_id") or f"c{i}"
                ctext = c.get("claim_text", c.get("claim", c.get("text", "")))
                src = c.get("source_locator", c.get("source", ""))
                ctype = c.get("claim_type", c.get("type", "factual"))
            else:
                cid = f"c{i}"
                ctext = str(c)
                src = ""
                ctype = "factual"
            out.append({
                "claim_id": cid,
                "claim": ctext,
                "source_locator": src,
                "claim_type": ctype,
            })
        return out

    if isinstance(judge_items, list) and judge_items:
        out = []
        for i, v in enumerate(judge_items):
            if not isinstance(v, dict):
                continue
            cid = v.get("claim_id") or f"c{i}"
            ctext = v.get("claim", v.get("description", ""))
            out.append({
                "claim_id": cid,
                "claim": ctext,
                "source_locator": "",
                "claim_type": "factual",
            })
        return out

    return []


FORWARD_CLAIM_PREFIX = "[forward] "


def strip_forward_prefix(text):
    """Drop a leading `[forward] ` prefix (CDT-589-C4 AC4). Non-strings → ""."""
    if not isinstance(text, str):
        return ""
    return text[len(FORWARD_CLAIM_PREFIX):] if text.startswith(FORWARD_CLAIM_PREFIX) else text


import os
import re


_PLAN_HEADING_RE = re.compile(r"^(#{1,6})\s+(.*)$")
_FORWARD_HEADING_RE = re.compile(
    r"goal|fix|plan|acceptance|task[ _-]?(?:graph|map)", re.IGNORECASE
)
_NON_FORWARD_HEADING_RE = re.compile(
    r"scope notes|evidence|tracking|ticket class|process acs|copy-extract|version history",
    re.IGNORECASE,
)
_CHANGE_RE = re.compile(
    r"\b(?:add|adds|added|update|updates|updated|modify|modifies|modified|fix|fixes|fixed|drop|drops|dropped|remove|removes|removed|refresh|refreshes|refreshed|create|creates|created|new|hardens?|ship|ships|touch|touched|change|changes|changed|edit|edits|edited|write|writes|written|replace|replaces|rename|renames|delete|deletes|deleted|land|lands|implement|implements|post-deploy)\b",
    re.IGNORECASE,
)
_NONCHANGE_RE = re.compile(
    r"\b(?:keep|keeps|use|uses|used|existing|current|read|reads|reading|inspect|inspects|grep|greps|sed|verify|verifies|leave|leaves|retain|retains|rely|relies|like|example|compare|see|without changing|no edit)\b",
    re.IGNORECASE,
)
_PATH_RE = re.compile(
    r"(?<![\w.-])((?:\.{1,2}/)?[A-Za-z0-9_.@+-]+(?:/[A-Za-z0-9_.@+-]+)+)"
)
_ROOT_PATH_RE = re.compile(
    r"(?<![A-Za-z0-9_./-])((?:package\.json|CHANGELOG\.md|README\.md|Makefile|[A-Za-z_][A-Za-z0-9_.@+-]*\.(?:sh|py|go|js|json|md|yaml|yml|toml|rb|rs|ts|tsx|java|c|h|css|html|txt|sql)\b))"
)
_REPO_ROOTS = {
    ".claude", "skills", "specs", "agents", "commands", "tools",
    "control-plane", "docs", "tests", "githooks", "dsh",
}


def _plan_text(plan):
    for key in ("plan_text", "input_text", "raw_plan"):
        value = plan.get(key)
        if isinstance(value, str) and value:
            return value
    scope_arg = plan.get("scope_arg")
    if not isinstance(scope_arg, str) or not scope_arg:
        return ""
    candidates = [scope_arg] if os.path.isabs(scope_arg) else [
        os.path.join(os.getcwd(), scope_arg)
    ]
    mroot = plan.get("mroot")
    if not os.path.isabs(scope_arg) and isinstance(mroot, str) and mroot:
        candidates.append(os.path.join(mroot, scope_arg))
    for path in candidates:
        try:
            with open(path) as f:
                return f.read()
        except OSError:
            continue
    return ""


def _forward_line_indices(lines):
    """Line indexes in the title or a forward plan section."""
    title_idx = next(
        (i for i, line in enumerate(lines) if re.match(r"^#\s+", line)), None
    )
    chain = []
    result = set()
    for i, line in enumerate(lines):
        heading = _PLAN_HEADING_RE.match(line)
        if heading:
            chain.append(heading.group(0))
        if i == title_idx and len(chain) == 1:
            result.add(i)
            continue
        section_chain = chain
        if title_idx is not None and chain and chain[0] == lines[title_idx]:
            section_chain = chain[1:]
        if not section_chain or _NON_FORWARD_HEADING_RE.search(section_chain[-1]):
            continue
        if any(_FORWARD_HEADING_RE.search(h) for h in section_chain):
            result.add(i)
    return result


def _heading_chain(lines, line_no):
    chain = []
    for line in lines[:line_no]:
        heading = _PLAN_HEADING_RE.match(line)
        if heading:
            chain.append(heading.group(0))
    return chain


def _source_in_forward_text(locator, plan_text):
    if not isinstance(locator, str) or not plan_text:
        return False
    try:
        _file, heading, raw_line = locator.rsplit(":", 2)
    except ValueError:
        return False
    if not raw_line.isdigit():
        return False
    lines = plan_text.splitlines()
    line_no = int(raw_line)
    if line_no < 1 or line_no > len(lines):
        return False
    if line_no - 1 not in _forward_line_indices(lines):
        return False
    title_idx = next(
        (i for i, line in enumerate(lines) if re.match(r"^#\s+", line)), None
    )
    if line_no - 1 == title_idx:
        return True
    chain = _heading_chain(lines, line_no)
    actual = " > ".join(chain) or "BODY"
    if heading == "BODY" and actual != "BODY":
        return False
    if heading != "BODY":
        normalize = lambda s: re.sub(
            r"^#{1,6}\s+", "", s.replace(":", " - ")
        ).strip().lower()
        actual_n = normalize(actual)
        heading_n = normalize(heading)
        actual_last = normalize(chain[-1]) if chain else "BODY"
        heading_last = normalize(heading.rsplit(" > ", 1)[-1])
        if not (
            actual_n == heading_n
            or actual_n.endswith(" > " + heading_n)
            or actual_last == heading_last
        ):
            return False
    return True


def _changed_files(plan_text):
    """Repo-relative files named by the plan's forward/change text."""
    lines = plan_text.splitlines()
    forward = _forward_line_indices(lines)
    changed = set()
    for i, line in enumerate(lines):
        if i not in forward:
            continue
        for pattern in (_PATH_RE, _ROOT_PATH_RE):
            for match in pattern.finditer(line):
                raw_path = match.group(1).rstrip(".,;:!?")
                paths = set()
                parts = raw_path.split("/")
                for j, part in enumerate(parts):
                    if part in _REPO_ROOTS:
                        paths.add("/".join(parts[j:]))
                        break
                if not paths and (
                    _ROOT_PATH_RE.fullmatch(raw_path)
                    or re.search(r"\.[A-Za-z0-9]+$", raw_path)
                ):
                    paths.add(raw_path)
                if not paths:
                    continue
                immediate = line[:match.start()][-60:].lower()
                suffix = line[match.end():match.end() + 100].lower().lstrip(" `\"'")
                has_change = bool(_CHANGE_RE.search(immediate))
                if _NONCHANGE_RE.search(immediate) and not has_change:
                    continue
                if re.match(r"(?:is\s+|stays\s+|remains\s+)?unchanged\b", suffix) \
                        and not has_change:
                    continue
                if re.match(r"(?:is|stays|remains)\s+(?:the\s+)?(?:existing|current)\b", suffix) \
                        and not has_change:
                    continue
                if re.search(r"must not change|does not change|not changed|no edit|read-only", suffix) \
                        and not has_change:
                    continue
                if re.search(r"(?:keep|leave|retain)\s+(?:it|that|this|the file|the path)\b[^.]{0,50}unchanged", suffix) \
                        and not has_change:
                    continue
                changed.update(paths)
    return changed


def _before_state_text(plan, plan_text):
    parts = []
    for key in ("problem", "ticket_problem", "before_state", "plan_before_state", "before"):
        value = plan.get(key)
        if isinstance(value, str) and value:
            parts.append(value)
    active = False
    for line in plan_text.splitlines():
        heading = _PLAN_HEADING_RE.match(line)
        if heading:
            title = heading.group(2).strip().lower()
            active = bool(re.search(r"problem|before[ _-]?state|current state|existing state", title))
            continue
        if active:
            parts.append(line)
    return "\n".join(parts)


def _evidence_lines(text):
    for raw in text.splitlines():
        line = re.sub(r"^\d+:", "", raw)
        line = re.sub(r"^[^\s`]+:\d+:", "", line)
        yield raw, line


def _before_state_match(evidence, before_text):
    if not before_text:
        return False
    before_lines = set(before_text.splitlines())
    for raw, line in _evidence_lines(evidence):
        if line.strip() and (raw in before_lines or line in before_lines):
            return True
    return False


def _current_bytes_match(plan, path, evidence):
    if os.path.isabs(path) or ".." in path.split("/"):
        return False
    roots = [os.getcwd()]
    mroot = plan.get("mroot")
    if isinstance(mroot, str) and mroot:
        roots.append(mroot)
    evidence_lines = [line for _raw, line in _evidence_lines(evidence) if line.strip()]
    if not evidence_lines:
        return False
    for root in roots:
        full = os.path.join(root, path)
        try:
            with open(full) as f:
                current_lines = set(f.read().splitlines())
        except OSError:
            continue
        if any(line in current_lines for line in evidence_lines):
            return True
    return False


def _path_with_line(text, path):
    return re.search(
        r"(?<![A-Za-z0-9_.-])" + re.escape(path) + r":\d+(?::|\b)", text
    ) is not None


def _evidence_quotes_changed_file(plan, plan_text, evidence, bundles):
    if isinstance(bundles, dict):
        bundles = bundles.get("bundles", bundles.get("evidence_bundles", []))
    changed = _changed_files(plan_text)
    if not changed or not isinstance(bundles, list):
        return False
    for bundle in bundles:
        if not isinstance(bundle, dict):
            continue
        raw = bundle.get("raw_blob", "")
        if not isinstance(raw, str) or (evidence and evidence not in raw):
            continue
        file_line = bundle.get("file_line", "")
        command = bundle.get("reproducible_command", "")
        for path in changed:
            associated = (
                (isinstance(file_line, str) and path in file_line)
                or _path_with_line(evidence, path)
                or (isinstance(command, str) and path in command)
            )
            if associated and _current_bytes_match(plan, path, evidence):
                return True
    for path in changed:
        if _path_with_line(evidence, path) and _current_bytes_match(plan, path, evidence):
            return True
    return False


def is_plan_forward_claim(plan, claim, verdict, bundles=None):
    """CDT-917 safety net for an untagged plan-scope CONTRADICTED claim."""
    if not isinstance(plan, dict) or not isinstance(claim, dict) or not isinstance(verdict, dict):
        return False
    if plan.get("scope") != "plan" or verdict.get("verdict") != "CONTRADICTED":
        return False
    text = claim.get("claim", claim.get("claim_text", ""))
    if not isinstance(text, str) or not text or text.startswith(FORWARD_CLAIM_PREFIX):
        return False
    plan_text = _plan_text(plan)
    if not _source_in_forward_text(claim.get("source_locator", ""), plan_text):
        return False
    evidence = verdict.get("evidence_blob", "")
    if not isinstance(evidence, str) or not evidence.strip():
        return False
    if _before_state_match(evidence, _before_state_text(plan, plan_text)):
        return True
    return _evidence_quotes_changed_file(plan, plan_text, evidence, bundles)


def label_verdict(v, claims):
    """Return (claim_id, claim_text) for one judge verdict. Never "?".

    Order:
      1. v.claim_id (text from the matching claim, else v.claim).
      2. a v.claim text match — exact, then `[forward] ` optional on either
         side (CDT-589-C4 AC4). The claim record's own text wins, so a
         tagged heading keeps the prefix.
      3. the only claim when len(claims) == 1.
      4. ("unmatched", v.claim).
    """
    if not isinstance(v, dict):
        v = {}
    if not isinstance(claims, list):
        claims = []
    vclaim = v.get("claim", "")

    vcid = v.get("claim_id")
    if isinstance(vcid, str) and vcid.strip() in ("", "?"):
        # A degraded brief (e.g. workflow.js) can emit claim_id "?" for an
        # unresolved claim, and a judge can echo it verbatim. Treat that
        # the same as no id at all, so it falls through to the text /
        # sole-claim rules instead of rendering "### Claim ?:".
        vcid = None
    if vcid:
        for c in claims:
            if c.get("claim_id") == vcid:
                return vcid, (c.get("claim") or vclaim)
        return vcid, vclaim

    if vclaim:
        vplain = strip_forward_prefix(vclaim)
        # Pass 1: exact text equality. Pass 2: `[forward] ` optional on either
        # side. Exact-first keeps a claim list that holds both "X" and
        # "[forward] X" unambiguous. Both passes return the claim record's
        # text, so a tagged heading keeps the prefix (CDT-589-C4 AC4).
        for c in claims:
            ctext = c.get("claim")
            if isinstance(ctext, str) and ctext == vclaim:
                return (c.get("claim_id") or "unmatched"), ctext
        for c in claims:
            ctext = c.get("claim")
            if not isinstance(ctext, str):
                continue
            if vplain and strip_forward_prefix(ctext) == vplain:
                return (c.get("claim_id") or "unmatched"), ctext

    if len(claims) == 1:
        c = claims[0]
        return (c.get("claim_id") or "c0"), (c.get("claim") or vclaim)

    return "unmatched", vclaim


def load_usable_tokens(path):
    """CDV-204 tokens file → dict or None. Shared by finalize render and stdout.

    Never invents 0. source "unavailable", non-dict, or no positive ints → None.
    """
    import json
    import os

    if not path or not os.path.isfile(path):
        return None
    try:
        with open(path) as f:
            data = json.load(f)
    except (OSError, json.JSONDecodeError, TypeError, ValueError):
        return None
    if not isinstance(data, dict):
        return None
    source = data.get("source") or ""
    if source == "unavailable":
        return None
    raw_phases = data.get("phases") or {}
    if not isinstance(raw_phases, dict):
        raw_phases = {}
    clean = {}
    for k, v in raw_phases.items():
        if v is None:
            continue
        try:
            n = int(v)
        except (TypeError, ValueError):
            continue
        if n > 0:
            clean[str(k)] = n
    total = data.get("total")
    total_n = None
    if total is not None:
        try:
            t = int(total)
            if t > 0:
                total_n = t
        except (TypeError, ValueError):
            total_n = None
    if total_n is None and clean:
        total_n = sum(clean.values())
    if not clean and total_n is None:
        return None
    partial = source == "partial" or bool(data.get("partial"))
    return {"phases": clean, "total": total_n, "partial": partial, "source": source}
