# Chief UI acceptance record — CDT-715

This document records the acceptance contract of epic CDT-715, "Chief UI: each
screen uses its own artboard's look". It is the ship-gate AC source for the
M14 council: auditors read each criterion at its locator and judge the diff
from the merge-base of the default branch to HEAD. The epic's per-child
definition of done (the operator steer of 2026-12-04) binds: a screen child
closes only when `check.sh` rows for its screens PASS in the pinned-container
run. The checker itself is specified by SPEC-048; this record states the
end-state contract of the ten screens.

## Acceptance criteria

### CDT-715

- **A.** Each of the ten Chief UI screens (Triage home, Console, Main board,
  Kanban, Timeline, Chat, Palette, Mobile/phone, Calm, Run detail) visibly
  adopts its own artboard's look — the per-screen background, accent, font
  faces, markup, layout, sizes, spacing, and radii of the epic's token table —
  on its own scoped tokens in the live pages, and the conformance checker's
  Layer A row set (artboard tokens versus the live scope) holds zero FAIL rows
  for all ten screens.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **B.** One full conformance run over all ten screens (`check.sh`) in the
  pinned `chief-conformance:cdt-714` container exits 0 with zero FAIL rows;
  every row that intentionally differs from the reference page (fixture-state
  exception rosters, live-only structural rows) is enumerated in the ratified
  roster with per-screen ceilings, and no new FAIL exists outside the roster.
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh
- **C.** Every UI region renders real journal data: the board, groups,
  console, timeline, detail, chat, palette, and summary render from the live
  run journal; no placeholder copy ships, and the chat thread carries no
  authored operator words (ruling (b): chief-only readings of run-list facts).
- **D.** No request leaves loopback: the checker container runs every step
  with `--network=none` and the live pages request only the loopback API
  origin, and the suites assert it.
  Verify: bash control-plane/test.sh
- **E.** The Go suites are green at the audited HEAD: `go test ./...` of the
  control plane, the web pin suite (`web_test.go`), and the conformance
  harness self-tests (`check-test.sh`) all pass.
  Verify: bash control-plane/test.sh
- **F.** The Layer A drift table (`layerABaselines` in
  `web_conformance_layerA_test.go`) moved forward exactly once during the
  epic and never regressed, and the marker inventory is pinned by equality
  (`wantMarkers` equals the count of `data-conf=` source literals).
  Verify: bash control-plane/cmd/chiefd/web/conformance/check-test.sh --layer-a
- **G.** [process] The epic ships as exactly one release commit (`/release
  patch`) on the default branch at the seal, with the final all-ten-screen
  checker table attached to the epic record and to Linear.
