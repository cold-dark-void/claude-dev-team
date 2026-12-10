#!/usr/bin/env bash
# check-container-mounts.sh — static container-I/O lint (SPEC-049 M3, AC2/AC5/AC7).
#
# Docker Desktop's WSL backend keeps one tmpfs entry under
# /mnt/wsl/docker-desktop-bind-mounts/arch/<hash> for every distinct host folder a
# container bind-mounts, and never removes it when the container exits. Every
# `mktemp -d` a lane mounts is one entry the host carries until `wsl --shutdown`;
# 24,857 of them hit fs.mount-max on 2026-12-09 and every docker run failed with
# ENOSPC on a disk with 32 GB free (SPEC-049 Overview). This lint is the CI proof
# that no scope script mints a mount like that again.
#
# Scope: every `.sh` under <root>/control-plane and <root>/skills.
#
# Findings (all three are SPEC-049 MUST NOTs):
#   MOUNT — a `docker run`/`docker create` `-v`/`--volume`/`--mount` source that is,
#           or derives from, a `mktemp` path: assigned by mktemp directly, assigned
#           from another mktemp-derived variable (transitive chain in the file), a
#           suffix path of one (`$VAR/out`), a function parameter bound to such a
#           value at a call site, or a command substitution whose callee (a script in
#           the tree, or a function in the same file) mints a mktemp path and prints
#           it — the stage.sh producer case. Multi-line commands joined with `\` are
#           joined before matching.
#   IMAGE — an image reference outside the sanctioned set: `chief-conformance:cdt-714`
#           (literal, or a file-local variable that resolves to it), plus the
#           digest-pinned G-02 build image variables CP_IMAGE / IMAGE in
#           control-plane/build.sh and skills/control-plane/units.sh (AC5: no new
#           image, no pull).
#   ARCH  — any reference to `docker-desktop-bind-mounts`: there is no sanctioned
#           cleanup path, the pre-existing arch-side backlog clears on WSL restart (AC7).
#
# Analysis shape: a token scanner (quotes, `$( )`, `\`-continuations) over the joined
# lines, not a line regex — a quoted `"… docker run …"` string, a grep pattern, and a
# `docker running` sentence are not commands. Taint is a file-local fixpoint; positional
# parameters are bound file-wide from call sites, so the model over-approximates and
# fails closed. It prints file, line, and the variable chain per finding.
#
# Pure bash/awk — no Docker, no jq (SPEC-049 M3).
#
# Usage:
#   check-container-mounts.sh [--root DIR]      (default: the git toplevel, else the
#                                               plugin/repo root this script lives in)
#
# Stdout discipline (repo convention): a clean run prints one OK line to stdout;
# findings and the summary go to stderr.
# Exit codes: 0 = clean, 1 = findings, 64 = usage error.

set -u

PROG="check-container-mounts.sh"
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

usage() {
  echo "usage: $PROG [--root DIR]" >&2
  exit 64
}

ROOT=""
while [ $# -gt 0 ]; do
  case $1 in
    --root)
      if [ $# -lt 2 ] || [ -z "$2" ]; then
        echo "$PROG: --root needs a directory" >&2
        exit 64
      fi
      ROOT="$2"
      shift 2
      ;;
    --root=*)
      ROOT=${1#--root=}
      shift
      ;;
    -h|--help)
      usage
      ;;
    *)
      echo "$PROG: unknown argument: $1" >&2
      usage
      ;;
  esac
done

if [ -z "$ROOT" ]; then
  ROOT=$(git rev-parse --show-toplevel 2>/dev/null || true)
  if [ -z "$ROOT" ]; then
    ROOT=$(CDPATH= cd -- "$HERE/../.." && pwd)
  fi
fi
if [ ! -d "$ROOT" ]; then
  echo "$PROG: no such directory: $ROOT" >&2
  exit 64
fi

# Scan set: the two scope directories. A missing one is skipped (an installed
# plugin carries skills/ and no control-plane/). One find per directory, so a root
# path with spaces needs no word splitting.
RAW=$(mktemp "${TMPDIR:-/tmp}/check-container-mounts.raw.XXXXXX") || {
  echo "$PROG: cannot create a scratch file" >&2
  exit 1
}
LIST=$(mktemp "${TMPDIR:-/tmp}/check-container-mounts.list.XXXXXX") || {
  echo "$PROG: cannot create a scratch file" >&2
  exit 1
}
trap 'rm -f "$LIST" "$RAW"' EXIT INT TERM
: >"$RAW"
scope_found=0
for d in control-plane skills; do
  if [ -d "$ROOT/$d" ]; then
    scope_found=1
    # The write is inside `if`, so it runs with errexit off: name the failure and stop
    # rather than report a clean run over a partial scan.
    if ! find "$ROOT/$d" -type f -name '*.sh' \
      -not -path '*/.git/*' -not -path '*/node_modules/*' -not -path '*/.cache/*' \
      -not -path '*/dist/*' -print0 2>/dev/null >>"$RAW"; then
      echo "$PROG: cannot scan $ROOT/$d" >&2
      exit 1
    fi
  fi
done
if [ "$scope_found" -eq 0 ]; then
  echo "$PROG: no scope directory (control-plane/ or skills/) under $ROOT" >&2
  exit 64
fi
sort -z <"$RAW" >"$LIST" || {
  echo "$PROG: cannot sort the file list" >&2
  exit 1
}

files=""
count=0
while IFS= read -r -d '' f; do
  # The awk driver takes the list through one env var, one path per line.
  case $f in
    *$'\n'*) continue ;;
  esac
  files="$files$f
"
  count=$((count + 1))
done <"$LIST"

if [ "$count" -eq 0 ]; then
  echo "OK: no .sh files under $ROOT scope directories (0 findings)"
  exit 0
fi

export CMM_ROOT="$ROOT"
export CMM_FILES="$files"

# Pass 1 — producers: a scope script that mints a mktemp path and prints it on stdout
# (stage.sh) leaks that path into every caller that mounts the captured output.
producers=$(awk '
  function readfile(path, arr,   n, line) {
    n = 0
    while ((getline line < path) > 0) arr[++n] = line
    close(path)
    return n
  }
  function join_lines(L, n, LL, LLn,   i, k, s) {
    k = 0
    i = 1
    while (i <= n) {
      s = L[i]
      LLn[++k] = i
      while (s ~ /\\[ \t]*$/ && i < n) {
        sub(/\\[ \t]*$/, "", s)
        i++
        s = s " " L[i]
      }
      LL[k] = s
      i++
    }
    return k
  }
  BEGIN {
    nf = split(ENVIRON["CMM_FILES"], F, "\n")
    root = ENVIRON["CMM_ROOT"]
    for (a = 1; a <= nf; a++) {
      if (F[a] == "") continue
      n = readfile(F[a], L)
      nl = join_lines(L, n, LL, LLn)
      # mktemp-assigned variables, then a bare print of one: `printf ... "$DEST"`.
      split("", tv)
      for (r = 1; r <= 2; r++) {
        for (i = 1; i <= nl; i++) {
          s = LL[i]
          sub(/^[ \t]+/, "", s)
          if (s ~ /^#/) continue
          gsub(/[;&|]+/, " ", s)
          t = s
          while (match(t, /(^|[ \t])(local[ \t]+)?[A-Za-z_][A-Za-z0-9_]*=/)) {
            seg = substr(t, RSTART, RLENGTH)
            rhs = substr(t, RSTART + RLENGTH)
            t = substr(t, RSTART + RLENGTH)
            nm = seg
            sub(/=$/, "", nm)
            sub(/^.*[ \t]/, "", nm)
            sub(/^local[ \t]+/, "", nm)
            if (rhs ~ /^=/ || nm == "") continue
            if (index(rhs, "mktemp") > 0) tv[nm] = 1
            else {
              q = rhs
              while (match(q, /\$\{?[A-Za-z_][A-Za-z0-9_]*\}?/)) {
                v = substr(q, RSTART, RLENGTH)
                gsub(/[$\{\}]/, "", v)
                if (v in tv) tv[nm] = 1
                q = substr(q, RSTART + RLENGTH)
              }
            }
          }
        }
      }
      for (i = 1; i <= nl; i++) {
        s = LL[i]
        sub(/^[ \t]+/, "", s)
        if (s !~ /^(printf|echo)[ \t]/) continue
        if (index(s, ">&2") > 0) continue
        last = s
        sub(/[ \t]+$/, "", last)
        k = 0
        while (match(last, /[ \t]+/)) { last = substr(last, RSTART + RLENGTH); k++ }
        gsub(/["\047]/, "", last)
        for (v in tv) if (last == "$" v) {
          b = F[a]
          sub(/^.*\//, "", b)
          print b
          break
        }
      }
    }
  }
' </dev/null | sort -u)

export CMM_PRODUCERS="$producers"

# Pass 2 — findings.
awk -v PROG="$PROG" '
  # ---- helpers ---------------------------------------------------------------
  function readfile(path, arr,   n, line) {
    n = 0
    while ((getline line < path) > 0) arr[++n] = line
    close(path)
    return n
  }
  function clear(arr) { return split("", arr) }

  # Join `\`-continuations into logical lines; LLn[k] is the first source line.
  function join_lines(L, n, LL, LLn,   i, k, s) {
    k = 0
    i = 1
    while (i <= n) {
      s = L[i]
      LLn[++k] = i
      while (s ~ /\\[ \t]*$/ && i < n) {
        sub(/\\[ \t]*$/, "", s)
        i++
        s = s " " L[i]
      }
      LL[k] = s
      i++
    }
    return k
  }

  # Tokenize one logical line. Quotes are stripped (TQ[i]=1 marks a token that held a
  # quoted part, so a quoted string is one token and never a command word); `$( … )`
  # is atomic.
  function tokenize(s, toks,   i, len, c, tok, depth, dq, sq, hasq, n) {
    n = 0
    i = 1
    len = length(s)
    while (i <= len) {
      c = substr(s, i, 1)
      if (c == " " || c == "\t") { i++; continue }
      tok = ""
      depth = 0; dq = 0; sq = 0; hasq = 0
      while (i <= len) {
        c = substr(s, i, 1)
        if (depth == 0 && dq == 0 && sq == 0 && (c == " " || c == "\t")) break
        if (c == "\047" && dq == 0) { sq = 1 - sq; hasq = 1; i++; continue }
        if (c == "\"" && sq == 0)   { dq = 1 - dq; hasq = 1; i++; continue }
        if (sq == 0) {
          if (c == "$" && substr(s, i, 2) == "$(") { depth++; tok = tok "$("; i += 2; continue }
          if (c == ")" && depth > 0)               { depth--; tok = tok ")"; i++; continue }
          if (c == "\\" && i < len)                { tok = tok substr(s, i + 1, 1); i += 2; continue }
        }
        tok = tok c
        i++
      }
      toks[++n] = tok
      TQ[n] = hasq
    }
    return n
  }

  function is_value_flag(t) { return index(" " VF " ", " " t " ") > 0 }

  # $NAME / ${NAME} references in a string, into R[]. Returns the count.
  function varrefs(s, R,   c) {
    c = 0
    while (match(s, /\$\{?[A-Za-z_][A-Za-z0-9_]*\}?/)) {
      v = substr(s, RSTART, RLENGTH)
      gsub(/[$\{\}]/, "", v)
      R[++c] = v
      s = substr(s, RSTART + RLENGTH)
    }
    return c
  }
  # $1 / ${1} positional references, into R[].
  function posrefs(s, R,   c) {
    c = 0
    while (match(s, /\$\{?[0-9]+\}?/)) {
      v = substr(s, RSTART, RLENGTH)
      gsub(/[$\{\}]/, "", v)
      R[++c] = v
      s = substr(s, RSTART + RLENGTH)
    }
    return c
  }

  # Chain label for a temp-derived value in an assignment RHS; "" when clean.
  function rhs_chain(rhs,   i, c, v) {
    c = varrefs(rhs, R)
    for (i = 1; i <= c; i++) if (R[i] in taint) return chain[R[i]]
    c = posrefs(rhs, R)
    for (i = 1; i <= c; i++) if ((curfunc SUBSEP R[i]) in fpost) return fpost[curfunc SUBSEP R[i]]
    for (v in prod) if (index(rhs, v) > 0) return "mktemp in " v " (printed on stdout)"
    if (index(rhs, "mktemp") > 0) return "mktemp"
    return ""
  }

  # One assignment statement: name into NAME, RHS into RHS. Drives the taint fixpoint.
  function scan_assignments(s, line) {
    gsub(/[;&|]+/, " ", s)
    while (match(s, /(^|[ \t])(local[ \t]+)?[A-Za-z_][A-Za-z0-9_]*=/)) {
      seg = substr(s, RSTART, RLENGTH)
      RHS = substr(s, RSTART + RLENGTH)
      s = substr(s, RSTART + RLENGTH)
      NAME = seg
      sub(/=$/, "", NAME)
      sub(/^.*[ \t]/, "", NAME)
      sub(/^local[ \t]+/, "", NAME)
      if (NAME == "" || RHS ~ /^=/) continue
      lit = RHS
      sub(/[ \t].*$/, "", lit)
      if (lit !~ /[$`]/) {
        gsub(/["\047]/, "", lit)
        if (lit != "") assign_lit[NAME] = lit
      }
      ch = rhs_chain(RHS)
      if (ch != "" && !(NAME in taint)) {
        taint[NAME] = 1
        chain[NAME] = ch " -> " NAME "(" line ")"
      }
    }
  }

  # A function that prints a temp-derived value on stdout is an in-file producer.
  function scan_prints(text, line,   t) {
    sub(/^[ \t]+/, "", text)
    if (text !~ /^(printf|echo)[ \t]/ || index(text, ">&2") > 0) return
    t = text
    sub(/[ \t]+$/, "", t)
    last = t
    while (match(last, /[ \t]+/)) last = substr(last, RSTART + RLENGTH)
    gsub(/["\047]/, "", last)
    for (v in taint) if (last == "$" v) {
      f = func_for_line(line)
      if (f != "") prod[f] = 1
      return
    }
  }

  function func_for_line(line,   i, best, bline) {
    best = ""
    bline = 0
    for (i = 1; i <= nd; i++) if (defline[i] <= line && defline[i] > bline) {
      bline = defline[i]
      best = defname[i]
    }
    return best
  }

  # Bind the positional parameters of a function defined in this file from the temp
  # path a call site passes at that position (the callee token may sit anywhere on the
  # line, e.g. inside `if ! run_dump "$d" …`). The binding is keyed by the called
  # function, so one function parameter never leaks into another function: the
  # cp_build root in units.sh is not the cp_publish temp path.
  function scan_calls(text, line,   n, i, k, t, a, callee, at) {
    n = tokenize(text, toks)
    if (n == 0 || text ~ /\(\)/) return
    callee = ""
    at = 0
    for (i = 1; i <= n; i++) {
      if (TQ[i] == 0 && (toks[i] in fndef)) { callee = toks[i]; at = i; break }
    }
    if (callee == "") return
    k = 0
    for (i = at + 1; i <= n; i++) {
      t = toks[i]
      if (t ~ /^-/) continue
      if (t ~ /^[0-9]*[<>]/) continue
      k++
      a = varrefs(t, R)
      for (j = 1; j <= a; j++) if (R[j] in taint && !((callee SUBSEP k) in fpost)) {
        fpost[callee SUBSEP k] = chain[R[j]] " -> $" k " of " callee " (call at " line ")"
      }
    }
  }

  function report(line, rule, detail) {
    printf "%s:%d: %s: %s\n", rel, line, rule, detail > "/dev/stderr"
    nfind++
  }

  # Mount source of a -v/--volume/--mount value; a named volume returns "".
  function mount_src(val) {
    pos = index(val, ":")
    if (index(val, "source=") > 0 || index(val, "src=") > 0) {
      c = split(val, fields, ",")
      for (i = 1; i <= c; i++) {
        if (fields[i] ~ /^source=/) return substr(fields[i], 8)
        if (fields[i] ~ /^src=/)    return substr(fields[i], 5)
      }
      return ""
    }
    if (pos == 0) return ""
    return substr(val, 1, pos - 1)
  }

  function check_mount(val, line,   src, c, i, v, ch) {
    if (val == "") return
    src = mount_src(val)
    if (src == "") return
    if (index(src, "mktemp") > 0 || index(src, "${TMPDIR") > 0) {
      report(line, "MOUNT", "source \"" src "\" is a temp-path base (SPEC-049 M1) — mount: " val " — chain: mktemp/TMPDIR literal")
      return
    }
    c = varrefs(src, R)
    for (i = 1; i <= c; i++) if (R[i] in taint) {
      report(line, "MOUNT", "source \"" src "\" derives from a temp path — mount: " val " — chain: " chain[R[i]] " -> mount \"" src "\" (" line ")")
      return
    }
  }

  function check_image(img, line,   nm, lit, res) {
    if (img == "" || img ~ /^[-0-9]/ || img ~ /^[0-9]*[<>]/) return
    nm = img
    if (nm ~ /^\$\{?[A-Za-z_]/) {
      gsub(/[$\{\}]/, "", nm)
      lit = (nm in assign_lit) ? assign_lit[nm] : ""
    } else {
      lit = nm
    }
    if (lit == "chief-conformance:cdt-714") return
    if (g02 && (nm == "CP_IMAGE" || nm == "IMAGE")) {
      if (lit == "" || lit ~ /@sha256:[0-9a-f][0-9a-f]/) return
    }
    res = (lit != "" && lit != img) ? (" (resolves to " lit ")") : ""
    report(line, "IMAGE", "image reference \"" img "\"" res " is outside the sanctioned set (chief-conformance:cdt-714; the digest-pinned G-02 variables in control-plane/build.sh and skills/control-plane/units.sh) — SPEC-049 AC5")
  }

  # Walk one docker run/create invocation: consume flags, collect mounts, take the image.
  function check_run(di, n, line,   i, t, val, img, eq) {
    img = ""
    i = di + 1
    while (i <= n) {
      t = toks[i]
      if (t ~ /^-/) {
        eq = index(t, "=")
        if (eq > 0) {
          if (t ~ /^(-v|--volume|--mount)=/) check_mount(substr(t, eq + 1), line)
          i++
          continue
        }
        if (is_value_flag(t)) {
          val = (i < n) ? toks[i + 1] : ""
          if (t == "-v" || t == "--volume" || t == "--mount") check_mount(val, line)
          i += 2
          continue
        }
        i++
        continue
      }
      if (t ~ /^[0-9]*[<>]/) { i++; continue }
      img = t
      break
    }
    check_image(img, line)
  }

  function scan_docker(text, line,   n, i) {
    n = tokenize(text, toks)
    for (i = 1; i < n; i++) {
      if (TQ[i] == 1) continue
      if (toks[i] == "docker" && (toks[i + 1] == "run" || toks[i + 1] == "create")) check_run(i + 1, n, line)
    }
  }

  function analyze(path,   n, i, k, nl, s, t, d, hasdocker, prev, prevp, kp) {
    rel = path
    if (index(rel, root "/") == 1) rel = substr(rel, length(root) + 2)
    clear(taint); clear(chain); clear(fpost); clear(assign_lit); clear(prod); clear(fndef); clear(toks); clear(TQ)
    nd = 0
    g02 = (rel == "control-plane/build.sh" || rel == "skills/control-plane/units.sh")
    n = readfile(path, L)

    hasdocker = 0
    for (i = 1; i <= n; i++) {
      # Self-exemption: this lint and its suite must name the arch path they forbid.
      # No other scope file may reference it (SPEC-049 AC7).
      if (rel != "skills/spec-tooling/check-container-mounts.sh" \
          && rel != "skills/spec-tooling/check-container-mounts-test.sh" \
          && index(L[i], "docker-desktop-bind-mounts") > 0) {
        report(i, "ARCH", "references docker-desktop-bind-mounts — no sanctioned cleanup path (SPEC-049 AC7)")
      }
      if (index(L[i], "docker") > 0) hasdocker = 1
    }
    # No container command in the file: MOUNT and IMAGE cannot occur (the mktemp
    # taint of a file that never runs docker is not a SPEC-049 finding).
    if (!hasdocker) return

    nl = join_lines(L, n, LL, LLn)

    for (i = 1; i <= nl; i++) {
      s = LL[i]
      t = s
      sub(/^[ \t]+/, "", t)
      if (t ~ /^#/) continue
      d = t
      if (match(d, /^[A-Za-z_][A-Za-z0-9_]*[ \t]*\(\)/)) {
        nm = substr(d, RSTART, RLENGTH)
        gsub(/[ \t()]/, "", nm)
        if (!(nm in fndef)) { fndef[nm] = 1; nd++; defline[nd] = LLn[i]; defname[nd] = nm }
      }
    }

    for (v in globalprod) prod[v] = 1

    # Taint fixpoint: assignments, in-file producer prints, and call-site bindings.
    # Stops when a round adds nothing.
    for (r = 1; r <= 8; r++) {
      prev = 0
      for (v in taint) prev++
      prevp = 0
      for (v in prod) prevp++
      for (i = 1; i <= nl; i++) {
        s = LL[i]
        t = s
        sub(/^[ \t]+/, "", t)
        if (t ~ /^#/) continue
        curfunc = func_for_line(LLn[i])
        scan_assignments(s, LLn[i])
        scan_prints(s, LLn[i])
        if (nd > 0) scan_calls(s, LLn[i])
      }
      k = 0
      for (v in taint) k++
      kp = 0
      for (v in prod) kp++
      if (k == prev && kp == prevp) break
    }

    for (i = 1; i <= nl; i++) {
      t = LL[i]
      sub(/^[ \t]+/, "", t)
      if (t ~ /^#/) continue
      scan_docker(LL[i], LLn[i])
    }
  }

  BEGIN {
    root = ENVIRON["CMM_ROOT"]
    VF = "--user -u --tmpfs --network -v --volume --mount -e --env --env-file -w --workdir" \
         " --name --hostname --label --domainname --add-host --dns --dns-search -p --publish" \
         " -m --memory --memory-swap --memory-reservation --cpus --cpuset-cpus --security-opt" \
         " --cap-add --cap-drop --group-add --ulimit --sysctl --platform --shm-size --stop-signal" \
         " --restart --pid --ipc --uts --userns --cidfile --entrypoint --mac-address --cgroupns" \
         " --network-alias --device --expose --link --log-opt --storage-opt --volume-from --format"
    nf = split(ENVIRON["CMM_FILES"], F, "\n")
    np = split(ENVIRON["CMM_PRODUCERS"], P, "\n")
    for (i = 1; i <= np; i++) if (P[i] != "") globalprod[P[i]] = 1
    nfind = 0
    nfiles = 0
    for (a = 1; a <= nf; a++) {
      if (F[a] == "") continue
      nfiles++
      analyze(F[a])
    }
    if (nfind > 0) {
      printf "%s: %d finding(s) in %d file(s) scanned\n", PROG, nfind, nfiles > "/dev/stderr"
      exit 1
    }
    printf "OK: no container-I/O findings (%d file(s) scanned)\n", nfiles
    exit 0
  }
' </dev/null
status=$?
exit "$status"
