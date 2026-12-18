# Behavioral Specifications

## Spec Index

| ID | Title | Status | Coverage |
|----|-------|--------|----------|
| SPEC-001 | Per-Agent Directives | ACTIVE | skills/adjust-agent/SKILL.md, agents/*.md (directives loading) |
| SPEC-002 | Plugin Infrastructure | ACTIVE | .claude-plugin/plugin.json, marketplace.json, settings (install-time); hook template SoT in skills/init-orchestration (live `.claude/hooks` generated, not package product — CDT-54); tools/scout-plugins |
| SPEC-003 | Agent Role System | ACTIVE | agents/pm.md, tech-lead.md, ic5.md, ic4.md, devops.md, qa.md, ds.md, finder.md, debugger.md, council-judge.md, distiller.md, project-init.md, skills/adjust-agent/SKILL.md |
| SPEC-004 | Memory Storage & Migration | ACTIVE | skills/memory-store/SKILL.md, schema.sql, migrate.sh, migrate-md.sh, migrate-v2/v3/v4.sh |
| SPEC-005 | Team Bootstrap | ACTIVE | agents/project-init.md, skills/setup/SKILL.md (`/setup team\|project\|orchestration\|models`), download-extensions.sh, skills/scaffold-project, init-orchestration (emit hooks from templates — CDT-54); doctor-gate `--gate=<sub>` (CDT-67 M6c) + posture; `/setup models` (CDT-228, not doctor-gated) |
| SPEC-006 | Memory Retrieval & Search | ACTIVE | skills/memory/SKILL.md (`/memory search`), skills/memory-recall, recall.md |
| SPEC-007 | Memory Distillation | ACTIVE | agents/distiller.md, skills/memory/SKILL.md (`/memory distill|config|stats`) |
| SPEC-008 | Spec Management | ACTIVE | skills/spec/SKILL.md (`/spec <sub>`), skills/spec-tooling/ |
| SPEC-009 | Ticket Workflow | ACTIVE | skills/kickoff, orchestrate, brainstorm, skills/status/SKILL.md (`/status` + standup), skills/standup (backend), wrap-ticket, backlog; parse-flags `--max-loc` + loc-exclude + scaffold `.gitattributes` (CDT-223) |
| SPEC-010 | Code Review & Release | ACTIVE | skills/review-and-commit, release (Step 4.7 dual-copy hook gate retired/reduced — CDT-54) |
| SPEC-011 | Memory Validation | ACTIVE | skills/memory/SKILL.md (`/memory validate`), skills/validate-memory, `/memory distill` integration, skills/memory-store/migrate-v3.sh, skills/memory-store/migrate-v4.sh (`--reconcile` cross-agent) |
| SPEC-012 | Session Retrospective | ACTIVE | skills/retro/SKILL.md, skills/retro-gate (incl. trial-meta/trial-review CDV-200), skills/retro-subagent, skills/transcript-parse/, skills/kickoff + orchestrate hooks |
| SPEC-013 | Adversarial Council Tribunal | ACTIVE | skills/council/ (engine), skills/council/SKILL.md, skills/review-and-commit/SKILL.md (preset refactor), /retro + TaskCompleted hooks; Spawn concurrency cap (CDT-573) — one home `skills/lib/chunked-parallel.js`, unit + one-home guards `skills/lib/chunked-parallel-test.sh` (run from the council and fix-ticket suites); waves[] mechanical wave plan (CDT-594) — emitter `engine.sh waves` (`skills/council/engine-waves.sh`), partition helper `skills/council/waves-lib.sh`, suite `skills/council/test-waves.sh`; host degrade path + known limit note `docs/host-tool-map.md` |
| SPEC-014 | Debug Workflow | ACTIVE | skills/debug/SKILL.md, skills/debug/SKILL.md, skills/debug/theme-status.sh (SPEC-029 gates); skills/fix-ticket/ (ticket-mode backend; no skills/fix-ticket/SKILL.md); ticket refuter wave Spawn concurrency cap (CDT-573) |
| SPEC-015 | Refactor Workflow | ACTIVE | skills/refactor/SKILL.md |
| SPEC-016 | Worktree Isolation | ACTIVE | skills/worktree-lib.sh, skills/worktree/SKILL.md (release only), skills/status/SKILL.md (`/status worktree`), skills/orchestrate, skills/kickoff (create-caller, CDT-105), wrap-ticket, AGENTS.md |
| SPEC-017 | Autonomous CI Watch + Task DAG | ACTIVE | skills/orchestrate/SKILL.md (router) + steps/*.md (CDT-199), skills/kickoff/SKILL.md, skills/standup/SKILL.md, skills/wrap-ticket/SKILL.md, skills/orchestrate/task-store.sh, skills/orchestrate/dag-lib.sh, skills/ci-watch/SKILL.md, skills/ci-watch/poll.sh, skills/ci-watch/sidecar.sh, skills/ci-watch/detect-mode.sh; router-static-test.sh |
| SPEC-018 | Session Handoff (STM Packet) | ACTIVE | skills/handoff/, skills/handoff/SKILL.md, skills/transcript-parse/ (consumed; owned by SPEC-012); CDT-79 STM packet / spine-mine rework; CDT-92 Grok warm: `grok-to-claude-jsonl.py` + `grok-to-claude-jsonl-test.sh`, dual-host `discover-warm.sh` + `discover-warm-test.sh` (Grok precedence / stale Claude bridge), fixtures/grok-chat-mini.jsonl; CDT-90/CDT-203 M3e: `spawn-model-ac-test.sh` (Test 24 — chunk/annotation haiku, miner inherit + `HANDOFF_MINER_MODEL` / `--miner-model` spawn table + advisory; CDT-204 retarget to orchestrator-spawn `model:`); `light-gates-test.sh` parse cases (Test 31); CDT-88 M8b delta-mine: `delta-prepare-test.sh` (Test 25), `assemble-test.sh` T21–T26 (Test 26), `finalize-test.sh` T20–T22 (Test 27), `--full`/`HANDOFF_FULL` (Test 28); CDT-91 M10c light preset: Tests 29–33 — `light-preset-test.sh` (29–30), `light-gates-test.sh` (31), `finalize-test.sh` T26 (32), `light-defense-test.sh` (33), `light-static-test.sh`; CDT-199 `--light` thin profile: `LIGHT.md` + `light-static-test.sh` T5–T10; CDT-94 gen-3 load uniqueness: `assemble-test.sh` T28 (Test 34); CDT-198 Product surfaces + Open ship gaps in State now: `assemble-test.sh` T29–T31 (Test 36), `light-preset-test.sh` AC4; CDT-201 packet quality: `packet_quality.py` + `assemble-quality-test.sh` (Test 37), `assemble-test.sh` T2/T17, SKILL.md+LIGHT.md ruling/facet prompts; CDT-202 prefix-collapse + leftover Kill placeholder: `packet_dedup.py` + `assemble-quality-test.sh` (Test 38), `light-static-test.sh` T11 conflict/open dual-home; CDT-204 detached orchestrator (M19): `detached-stub-test.sh` + `detached-packet-test.sh` (Test 39); CDT-216 M3f mirror consume: `mirror-spine-test.sh` (Test 40) |
| SPEC-019 | Local-Agent Offload via OpenCode | DEPRECATED | retired at v1.0.0; skills/local-agent/ removed; archived at specs/archive/ (CDT-294) |
| SPEC-020 | Loop-Prompt Architect (/craft-loop) | ACTIVE | skills/craft-loop/SKILL.md, skills/craft-loop/SKILL.md, program-template.md, examples/ |
| SPEC-021 | Skill-Bash Lint Gate | ACTIVE | skills/skill-lint/check-skill-bash.sh, lint.py, SKILL.md, test.sh, fixtures/, skills/release/SKILL.md (Step 4.8 only) |
| SPEC-022 | /doctor — Install & Config Diagnostics | ACTIVE | skills/doctor/SKILL.md, skills/doctor/doctor.sh, skills/doctor/SKILL.md, skills/doctor/test.sh; M6c `--gate=` self-remediation (CDT-67); M2h `transcript.mirror_lag` (CDT-221); M2i `models.map` WARN-never-FAIL (CDT-228) |
| SPEC-023 | Release Train — Multi-Branch Release Queue | ACTIVE | skills/release-train/SKILL.md, skills/release-train/SKILL.md, skills/release-train/train-lib.sh, skills/release/SKILL.md (skip-if-present), .gitignore |
| SPEC-024 | Memory Seed Packs — Committable Team-Knowledge Export/Import | ACTIVE | skills/memory/SKILL.md (`/memory export`), skills/setup/SKILL.md (Step 5.5 import), skills/memory-store/{export,import}-seed-pack.sh, seed-common.sh, test-seed-pack.sh, agents/project-init.md |
| SPEC-025 | /epic — Umbrella Decomposition & Sequenced Orchestration | ACTIVE | skills/epic/SKILL.md, skills/epic/{SKILL.md,epic-lib.sh,test.sh}, skills/standup/SKILL.md (Step 5.5), skills/wrap-ticket/SKILL.md (Step 6.7), skills/orchestrate/dag-lib.sh (check-cycle reuse); M13 context-discipline seed Tests 14–20 (CDT-127 — build-seed/validate-seed bite-tests) |
| SPEC-026 | Review-Outcome Ledger & Adaptive Agent Routing | ACTIVE | skills/metrics/emit-outcome.sh, skills/metrics/outcome-rates.sh, skills/metrics/test.sh, skills/orchestrate/steps/07-tasks.md + 08-execute.md (scoped; SKILL.md is router, CDT-199) |
| SPEC-027 | /incident — DevOps-Led War-Room & Postmortem | DEPRECATED | retired; skills/incident/SKILL.md and skills/incident/ removed; archived at specs/archive/ (CDT-294) |
| SPEC-028 | `/fix-ticket` — Premise → Implement → Adversarial Refute | DEPRECATED | superseded by SPEC-014 `ticket` mode (CDT-301); archived at specs/archive/ (CDT-294) |
| SPEC-029 | Debug Reopen Detector & Multi-Surface Done Gates | ACTIVE | skills/debug/SKILL.md, skills/debug/theme-status.sh, SPEC-014 checklist, .claude/debug/themes/ |
| SPEC-030 | Smoke Harness and All-Suites Gate | ACTIVE | tools/smoke/run.sh, tools/smoke/smoke.py, tools/smoke/test.sh, tools/smoke/fixtures/, tools/smoke/README.md, tools/run-all-tests.sh, tools/run-all-tests-test.sh, tools/run-all-tests-pool-test.sh, tools/test-quarantine.txt, tests/lib/skip.sh, tests/lib/hermetic.sh, tests/lib/test.sh, .github/workflows/smoke.yml, skills/release/SKILL.md (Steps 4.10 and 4.13 only), skills/orchestrate/steps/10-qa.md (all-suites invocation only) |
| SPEC-031 | Escalation Gate & Universal Worktree Isolation | ACTIVE | skills/refactor/SKILL.md (contract home), skills/debug/SKILL.md, skills/review-and-commit/SKILL.md, skills/post-approve-polish/SKILL.md, skills/init-orchestration/SKILL.md (hook template) + check-hook-templates.sh, skills/setup/SKILL.md, AGENTS.md |
| SPEC-032 | CI Linter Parity Gate | ACTIVE | .github/workflows/smoke.yml (linter jobs only), skills/skill-lint/SKILL.md (CI-caller note only), skills/docs-drift/SKILL.md (CI-caller note only), skills/release/SKILL.md (referenced, unchanged) |
| SPEC-033 | Shared Autopilot Policy Contract | ACTIVE | `skills/autopilot/*` (contract home SKILL.md); parse-flags / loc-exclude / append-card / read-cards / self-answer (CDT-223 M15/M16); citers orchestrate/kickoff/epic |
| SPEC-034 | Bug-Hunt Workflow | DRAFT | `skills/bug-hunt/SKILL.md`, `skills/bug-hunt/*` (stages 1–2 — CDT-136; stage-3 materialize — CDT-138 M38–M41; stage-4 phased handoff — CDT-139 M42–M48; S1/S2 Spawn concurrency cap — CDT-573; Status DRAFT) |
| SPEC-035 | Context Audit Surface (`/audit`) | ACTIVE | `skills/audit/SKILL.md`, `skills/audit/*`, `docs/commands/audit.md` (CDT-200) |
| SPEC-036 | Transcript Mirror (live compressed session record) | ACTIVE | `skills/transcript-mirror/*`, `docs/commands/transcript-mirror.md` (CDT-220); M10 all cwd-bucket sessions + M11 doctor lag WARN (CDT-221); M5a urlencode then `.cwd` locate (CDT-218); M4a SubagentStop agent nest (CDT-217); M12 carve-out CDT-216 — `/handoff` MAY read `main.md` via SPEC-018 M3f; CDT-215 M1 C7 + M14 — `/compact-transcript` writes sibling `<sid>.meaning-tail.md`; CDT-214 M15 — `summarize-transcript` overlay + `<sid>/verbatim/` (skill CLI, no new `commands/*.md`) |
| SPEC-038 | Intercom Spool Protocol | ACTIVE | `skills/intercom/` (SKILL.md, common.sh, intercom.sh, poller.sh, watch.sh, daemon.sh, start-daemon.sh, docker-compose.yml, Dockerfile, setup-telegram.sh, probe.sh, test.sh, test-poller.sh, test-daemon.sh); `skills/away/SKILL.md`, `skills/afk/SKILL.md`; `skills/setup/SKILL.md` (`/setup telegram\|slack`); `skills/doctor/checks/intercom.sh` (`intercom.daemon`); `docs/runbooks/setup-telegram.md` |
| SPEC-039 | Advisor Agent | DRAFT | `agents/advisor.md`; `skills/advisor/` (SKILL.md, ask.sh, parse-flags.sh, classify.sh, static-check.sh, test.sh, test-classify.sh); `skills/agent-memory/advisor-protocol.md`; `skills/model-map/mappable-names.sh`; `skills/lib/require-agent.sh`; `.gitignore`; `AGENTS.md`; `README.md`; `docs/README.md`; `docs/runbooks/omp.md`; `skills/setup/SKILL.md`; `skills/adjust-agent/SKILL.md` (CDT-556) |
| SPEC-040 | Backlog Sweep | ACTIVE | `skills/backlog/SKILL.md` (pointer only), sidecar protocol + helpers (CDT-582 Phase 1); `docs/commands/backlog.md`; `.gitignore` `.claude/sweeps/`; Phase 2 MERGE/EPIC/BC5 spec text only |
| SPEC-041 | Auto Ship Tiering | DRAFT | `skills/autopilot/` (SKILL.md, parse-flags.sh, ship-pipeline.md, classify.md, classify-test.sh, test-auto-token.sh), `skills/release/` (detect-surfaces.sh, check-bump-class.sh, test-bump-class.sh), `skills/backlog/` (sweep.sh, sweep-test.sh), `skills/epic/` (epic-lib.sh, test-seal-safety.sh), `docs/commands/{backlog,orchestrate}.md` (sweep-auto-ship-tiering) |
| SPEC-037 | Per-agent Model map | ACTIVE | `skills/model-map/` (`resolve-model.sh`, `write-model.sh`, `test.sh`, `write-model-test.sh`, `effort-test.sh`, `spawn-site-test.sh`, `SKILL.md`); `/setup models` + `/adjust-agent --model` / `--effort` (CDT-228 + CDT-229); `/doctor` `models.map`; `/orchestrate` steps 04/06/08/09/10; `skills/post-approve-polish/SKILL.md`; `skills/ci-watch/SKILL.md`; remaining named-roster surfaces kickoff/epic/debug/fix-ticket/council/bug-hunt (CDT-222 + CDT-226); local/repo/global layers (CDT-227); sibling `effort` map (CDT-229); top-level `concurrency` (CDT-573); `.gitignore` `models.local.json` only |
| SPEC-042 | Council model-pin fence | DRAFT | `skills/council/SKILL.md`, `skills/council/` (model-map.md, phases-*.md, SKILL.md, workflow.js, test-workflow-*.sh), `skills/model-map/spawn-site-test.sh`, `skills/autopilot/ship-gate-council.md`, `skills/model-map/SKILL.md`, `skills/model-map/spawn-fence.md`; SPEC-037 M14/M16/M17/M27 amendments; SPEC-013 § Workflow execution path (CDT-641) |
| SPEC-043 | /setup control-plane — One Command Build, Install, Enable, Verify | ACTIVE | `skills/control-plane/` (SKILL.md, setup.sh, units.sh, preflight.sh, test.sh, test-units.sh, test-preflight.sh); `skills/setup/SKILL.md` (`/setup control-plane`); `skills/doctor/checks/controlplane.sh` (doctor id `controlplane.units`); `skills/control-plane/setup.sh` (the verify-table rows, incl. `controlplane.node-agent`); `skills/lib/record-status.sh` (shared verify renderer); `docs/internal/control-plane/native-runner.md`; `control-plane/README.md` (CDT-658) |
| SPEC-044 | Chief Startup Takeover — chiefd Re-Supervises In-Flight Runs After a Restart | ACTIVE | `specs/core/SPEC-044-chiefd-startup-takeover.md`; `control-plane/chief/` (takeover.go, takeover_test.go, halts.go, halts_test.go, chief.go `takeoverRep`, api.go + board.go checks/board wiring); `control-plane/agent/` (agent.go, doc.go — M8 shutdown contract + the takeover caller); `control-plane/cmd/chiefd/main.go` (base context); `control-plane/cmd/node-agent/main.go` (signal path); `control-plane/killtest/` (restart_test.go, restart/ helper); `docs/internal/control-plane/native-runner.md` D3 (CDT-660) |
| SPEC-045 | Web UI v2 — Operator Actions, Run Detail, the Existing-Ticket Route, and the Design Pass | ACTIVE | `specs/core/SPEC-045-web-ui-v2-operator-actions.md`; `control-plane/chief/` (chief.go, api.go, actions.go new, output.go new, errors.go, seams.go, board.go, tests); `control-plane/agent/agent.go` (claimed stop, operator-resume gate); `control-plane/hostadapter/adapter.go`; `control-plane/cmd/chiefd/web/`; `docs/internal/control-plane/index.md` (CDT-650 AC1 + CDT-652 amendments) (CDT-672) |
| SPEC-046 | Ticket-Route Run Options — the /orchestrate Options and the Budget Caps on the Chief's Existing-Ticket Route | DRAFT | `specs/core/SPEC-046-ticket-route-run-options.md`; `control-plane/chief/` (chief.go, api.go, errors.go, seams.go, detail.go, tests); `control-plane/run/` (machine.go — StartWithCaps); `control-plane/agent/agent.go`; `control-plane/hostadapter/adapter.go`; `control-plane/journal/` (replay.go, state.go — StartPayload caps); `control-plane/cmd/chiefd/web/`; `docs/internal/control-plane/run-budget.md`; SPEC-045 M1 amendment (CDT-677) |
| SPEC-047 | Chief Live Streams — SSE Push for the Journal and the Session Output | ACTIVE | `specs/core/SPEC-047-chief-live-streams.md`; `control-plane/chief/` (stream.go new, stream_test.go + stream_output_test.go new, api.go, chief.go); `control-plane/journal/engine.go` (EventsAfter); `control-plane/cmd/chiefd/` (main.go, web.go, web/app.js, web/conformance/stream/ new, stream_restart_test.go new, web_test.go) (CDT-716) |
| SPEC-048 | Chief UI Conformance Checker — Measure Each Screen Against Its Artboard | DRAFT | `specs/core/SPEC-048-chief-ui-conformance-checker.md`; `docs/mockups/chief-ui-canvas/reference/` (new: generate.sh, generated pages, fonts); `control-plane/cmd/chiefd/web/conformance/` (check.sh new, Dockerfile new, measurement harness); `control-plane/cmd/chiefd/web_conformance_layerA_test.go` new (CDT-714) |
| SPEC-049 | Test Container I/O — No Leaked Docker Bind Mounts | DRAFT | `specs/core/SPEC-049-test-container-io.md`; `control-plane/cmd/chiefd/web/conformance/` (check-geometry.sh, stage.sh, stream/test.sh, stream/live/walk.sh, probe-docker.sh new); `skills/spec-tooling/check-container-mounts.sh` new; `.gitignore`; `.github/workflows/smoke.yml` (CDT-785) |
| SPEC-050 | Chief UI Deep Links — a URL for Every View and Run | ACTIVE | `specs/core/SPEC-050-chief-ui-deep-links.md`; `control-plane/cmd/chiefd/web.go` (the route table); `control-plane/cmd/chiefd/web/` (app.js router, index.html, style.css); `control-plane/cmd/chiefd/web_test.go`; `control-plane/cmd/chiefd/web/conformance/geometry.js` (witness markup refresh) (CDT-717) |
| SPEC-051 | Live Container Tests — Unique Names, Guaranteed Cleanup, Concurrency-Proofed | DRAFT | `specs/core/SPEC-051-live-container-test-concurrency.md`; `control-plane/agent/container_test.go` (`liveName`, `liveRemove`); `control-plane/agent/container_state_test.go`; `control-plane/concurrency-test.sh` new (CDT-810) |
| SPEC-052 | Chiefd Shim Sweep — Journal-Scoped Ownership | DRAFT | `specs/core/SPEC-052-chiefd-shim-journal-scoping.md`; `control-plane/chief/shim.go` (the sweep's owner gate), `control-plane/chief/takeover.go` (`shimAdoptable`), `control-plane/shim/` (`Spec.Owner`, `Reply.Owner`, the Status answer), `control-plane/agent/agent.go` (the spawn site), `control-plane/journal/engine.go` (`Path`); `docs/internal/control-plane/copied-state-chiefd.md` new (CDT-841) |
| SPEC-053 | CI Fixtures Declare Their Branch — a defaultBranch-proof test pool | DRAFT | `specs/core/SPEC-053-ci-fixture-default-branch.md`; `skills/lib/fixture-default-branch-test.sh` new (the gate); `skills/lib/fixture-default-branch-mutation-test.sh` new (the mutation proof); `skills/council/test-deferred-claims.sh`; `skills/release/test-ship-steps.sh`; every `git init` fixture under `skills/` and `tools/`; `skills/release/resolve-event-range.sh` new, `.github/workflows/smoke.yml` (the bump-class range step) (CDT-848) |
| SPEC-054 | Chief Run Suspend and Resume — Unload the Runner, Free the Slot, Continue the Same Session | DRAFT | `specs/core/SPEC-054-chief-run-suspend-resume.md`; `control-plane/journal/` (event.go, state.go, replay.go, schema.sql, migrate.go — `run_suspended` kind + `suspended` state); `control-plane/chief/` (suspend/resume verbs, slot release, board/detail); `control-plane/agent/agent.go` (boundary delivery, continue prompt); `control-plane/queue/` (resume slot wait); `control-plane/lifecycle/`; `control-plane/cmd/chiefd/web/`; `docs/adr/0001-journal-engine.md` amendment (CDT-834) |
| SPEC-055 | Chiefd Runs-List Fold Cache — List Reads Refold Only Changed Runs | DRAFT | `specs/core/SPEC-055-chiefd-runs-list-fold-cache.md`; `control-plane/chief/boardcache.go` (the per-run fold cache), `control-plane/chief/chief.go` (`haltRows`, `backfillTitle`), `control-plane/chief/halts.go`, `control-plane/chief/detail.go`, `control-plane/chief/board.go`; `control-plane/queue/queue.go` + `ledger.go` (the derived slot ledger); `control-plane/journal/engine.go` (the read-count seam, `MaxSeq`); `control-plane/chief/readcost_test.go` new, `control-plane/queue/slotfold_test.go` new, `control-plane/suite-env.sh` new, `control-plane/test-perf-runs-list.sh` new, `control-plane/test-read-count-gate.sh` new (CDT-846) |
| SPEC-056 | Chief Journey — Operator Journeys, Navigation Model, and Page Mockups | DRAFT | `specs/core/SPEC-056-chief-journey-design.md`; `docs/mockups/chief-journey/` new (JOURNEY.md, mockup HTML and light/dark PNGs, render.sh, test-journey-mockups.sh, index.html); reuses `docs/mockups/chief-linear/` (CDT-865) |

## Version History

| Date | Change |
|------|--------|
| 2026-12-17 | CDT-865: SPEC-056 Chief Journey — Operator Journeys, Navigation Model, and Page Mockups registered — index row (Status DRAFT). |
| 2026-12-17 | CDT-846: SPEC-055 Chiefd Runs-List Fold Cache registered — index row (Status DRAFT). Renumbered from SPEC-054 at the CDT-834 rebase: master owns SPEC-054 (Chief Run Suspend and Resume). |
| 2026-12-16 | CDT-848: SPEC-053 CI Fixtures Declare Their Branch registered — index row (Status DRAFT). |
| 2026-12-15 | CDT-841: SPEC-052 Chiefd Shim Sweep — Journal-Scoped Ownership registered — index row (Status DRAFT). |
| 2026-12-15 | CDT-834: SPEC-054 Chief Run Suspend and Resume registered — index row (Status DRAFT). Renumbered from SPEC-052 at the CDT-840/CDT-841 rebase: master owns SPEC-052 (Chiefd Shim Sweep). |
| 2026-12-11 | CDT-717: SPEC-050 Chief UI Deep Links registered — index row (Status ACTIVE). |
| 2026-12-03 | CDT-714: SPEC-048 Chief UI Conformance Checker registered — index row (Status DRAFT). |
| 2026-12-02 | CDT-716: SPEC-047 Chief Live Streams registered — index row (Status ACTIVE). |
| 2026-11-30 | CDT-708 T13: all Surfaces are user-invocable `skills/<name>/SKILL.md` — index Coverage columns re-keyed off the retired `commands/*.md` paths (SPEC-001/005/006/007/008/009/011/012/013/014/016/018/020/022/023/024/025/031/034/035/036/038/042/043 rows; the SPEC-027 DEPRECATED row keeps its archived history). |
| 2026-11-27 | CDT-677: SPEC-046 Ticket-Route Run Options registered — index row (Status DRAFT). |
| 2026-11-20 | CDT-660: SPEC-044 Chief Startup Takeover registered — index row + `## Validation` record. |
| 2026-11-19 | CDT-594: SPEC-013 coverage adds the waves[] mechanical wave plan (emitter, partition helper, `test-waves.sh`) and the host degrade path + known-limit note in `docs/host-tool-map.md`. |
| 2026-10-22 | CDT-582: SPEC-040 Backlog Sweep ACTIVE — Phase 1 purge + walk + journal; Phase 2 spec text only. |
| 2026-10-21 | CDT-573: SPEC-013 Spawn concurrency cap; SPEC-037 top-level `concurrency`; SPEC-034 S1/S2 compose; SPEC-014 ticket refuter wave. |
| 2026-10-13 | CDT-556: SPEC-039 DRAFT — Advisor agent (third roster category, `--with-advisor`, two-phase ask.sh). |
| 2026-10-10 | CDT-534: SPEC-030 R36–R38 opt-in `--jobs` pool; Step 4.13 / ubuntu `all-tests` / light-tier QA pass `--jobs 8`. SPEC-010 pointer updated. |
| 2026-10-07 | CDT-527: SPEC-038 coverage adds `start-daemon.sh`; `/setup telegram` starts the daemon when Docker is available (`ir_docker_available`). |
| 2026-10-07 | CDT-509: SPEC-038 coverage adds `daemon.sh`, `docker-compose.yml`, `Dockerfile`, `test-daemon.sh`, doctor `intercom.daemon`, and `docs/runbooks/setup-telegram.md` (phase-2 compose sidecar). |
| 2026-10-03 | WP 7-A (CDT-294): SPEC-019/027/028 files archived under `specs/archive/` — Status lines kept, spec-lint skips the directory (fixtures-style), TDD rows kept with archive pointers. |
| 2026-10-02 | WP 5-07 editorial pass: dead references, Covers headers, newest-first history, ownership map, stale sentences. |
| 2026-10-01 | WP 2-03 through WP 5-06 status and contract rows (see each spec Version History). |
| 2026-09-30 | WP 1-09, WP 1-11, WP 1-12, WP 1-13, WP 2-01, WP 2-02 (see each spec Version History). |
| 2026-09-28 | WP 1-06, WP 1-07, WP 1-08, WP 1-10, WP 1-16 (see each spec Version History). |
| 2026-09-27 | WP 1-05 and WP 1-15 (see each spec Version History). |
| 2026-09-26 | WP 1-03, WP 1-04, and WP 1-14 (see each spec Version History). |
| 2026-09-25 | SPEC-030 amended (WP 1-01, CDT-269): smoke discovery widened (agents, sub-docs, all `*.sh`, `githooks/`); all-suites runner R1–R17 (`tools/run-all-tests.sh`, quarantine, `all-tests` CI job, `/release` Step 4.13). SPEC-010 Step 4.13 pointer. |
| 2026-09-25 | SPEC-030 amended (WP 1-02, CDT-270, CDT-419): quarantine emptied; R16 widened to `$MROOT/.claude/`, `TMPDIR` and `HOME`; R18–R21 exit-77 skip protocol (`tests/lib/skip.sh`) and hermetic helper (`tests/lib/hermetic.sh`). SPEC-018 M19.11 one parent fence for `/handoff` (CDT-266, W1-27). |
| 2026-09-08 | CDT-242/243/244/245: SPEC-009 routing (ds, devops); SPEC-037; copy-extract rule. |
| 2026-09-02 | CDT-233: SPEC-002 stanza irreducibility. |
| 2026-09-01 | CDT-234: SPEC-002 non-stanza cache resolvers (12 sites). |
| 2026-08-31 | CDT-232: SPEC-002 stanza verification gate. |
| 2026-08-30 | CDT-230: SPEC-003 role split (finder, debugger); SPEC-013 finder carve-out; SPEC-014 debugger; SPEC-037 widened. |
| 2026-08-27 | CDT-223: SPEC-033 AC8 counted-LOC exclusion + `--max-loc`; SPEC-009 change-discipline cites M15; index row for SPEC-033 |
| 2026-08-27 | CDT-229: SPEC-037 sibling `effort` map (M22–M29); `resolve-model.sh --effort`; SPEC-009 light Step 8 omit-path `effort: low` |
| 2026-08-26 | CDT-228: SPEC-037 retitled Per-agent Model map; M18 writer + M19 doctor `models.map` + M20 `/setup models` + M21 `/adjust-agent --model`; SPEC-005/022 dispatch + check rows |
| 2026-08-26 | CDT-227: SPEC-037 M11 three-layer merge (local → repo → global); bad-value fallthrough; `DEVTEAM_MODEL_*` ignored |
| 2026-08-26 | CDT-226: SPEC-037 M16 remaining named-roster spawn surfaces (kickoff/epic/debug/fix-ticket/council/bug-hunt); M15 covers M13 ∪ M16 |
| 2026-08-26 | CDT-222: SPEC-037 DRAFT — phase 1 local Model map + resolver + `/orchestrate` wiring; SPEC-003 Tier default pointer |
| 2026-08-26 | CDT-214: SPEC-036 M15 Meaning-channel overlay — skill CLI `summarize-transcript`; Verbatim originals in `<sid>/verbatim/`; taxonomy closed; patch bump |
| 2026-08-26 | CDT-215: SPEC-036 M1 C7 carve-out + M12 consumer carve-out + M14 meaning-tail — `/compact-transcript` writes sibling `<sid>.meaning-tail.md`; not Compact seed; Test 40 unchanged |
| 2026-08-26 | CDT-216: SPEC-018 M3f + SPEC-036 M12 carve-out — `/handoff` MAY consume stripped `main.md` when `--check --sid` is `ok`; Test 40 (`mirror-spine-test.sh`) |
| 2026-08-26 | CDT-217: SPEC-036 M4a — opt-in SubagentStop agent nest; Stop agent-key no-op stays v1 (not a new Surface) |
| 2026-08-25 | CDT-218: SPEC-036 M5a — Grok cwd-bucket locate: urlencode then `.cwd` fallback (dual-engine; not a new Surface) |
| 2026-08-25 | CDT-221: SPEC-036 M10/M11 + SPEC-022 M2h — transcript-sync mandatory backstop; doctor `transcript.mirror_lag` WARN (not a new Surface) |
| 2026-08-25 | CDT-220: SPEC-036 DRAFT — transcript mirror v1 (recorder + transcript-sync; not a slash Surface) |
| 2026-08-22 | CDT-213: SPEC-012 S5 unlock. S1, S2, and S4 share the window. Ledger S2 does not unlock S5. |
| 2026-08-22 | CDT-212: SPEC-012 S5 co-occurrence — S5 scores iff a scored transcript S1–S4 overlaps the preceding exchange; isolated S5 omitted; ledger S2 does not unlock S5. |
| 2026-08-21 | CDT-204: SPEC-018 M19 detached orchestrator — `detached-stub-test.sh` + `detached-packet-test.sh` (Test 39); Test 24 retarget to orchestrator-spawn `model:` |
| 2026-08-21 | CDT-203: SPEC-018 M3e `--miner-model` + host-neutral `fast|balanced|max` — `spawn-model-ac-test.sh` (Test 24), `light-gates-test.sh` parse (Test 31) |
| 2026-08-21 | CDT-202: SPEC-018 M3d/M8b prefix-collapse + leftover Kill placeholder — `packet_dedup.py` + `assemble-quality-test.sh` (Test 38), `light-static-test.sh` T11 dual-home |
| 2026-08-20 | CDT-201: SPEC-018 M3d/M4/M11b packet quality — `assemble-quality-test.sh` (Test 37), `assemble-test.sh` T2/T17, SKILL.md+LIGHT.md prompts |
| 2026-08-16 | CDT-200: SPEC-035 DRAFT — `/audit` instruction-stack inventory + mechanical-evidence apply (`skills/audit/test.sh`) |
| 2026-08-16 | CDT-199: orchestrate SKILL.md router + `steps/*.md` (`router-static-test.sh`); `/handoff --light` thin `LIGHT.md` (`light-static-test.sh` T5–T10) |
| 2026-08-16 | CDT-198: SPEC-018 M3d/M4 Product surfaces + Open ship gaps — `assemble-test.sh` T29–T31 (Test 36), `light-preset-test.sh` AC4 |
| 2026-08-07 | CDT-139: SPEC-034 stage-4 runtime M42–M48 + Tests T22–T26; Covers stages 1–4 handoff (Status remains DRAFT) |
| 2026-08-07 | CDT-138: SPEC-034 stage-3 runtime M38–M41 + Tests T18–T21; Covers stages 1–3 (handoff still uncovered; Status remains DRAFT) |
| 2026-08-06 | CDT-136: SPEC-034 Covers → stages 1–2 runtime paths; additive M31–M34 + Tests T12–T16 (Status remains DRAFT) |
| 2026-08-06 | CDT-140: SPEC-034 DRAFT created — bug-hunt product contract |
| 2026-08-06 | CDT-127: SPEC-025 M13 coverage — Tests 14–20 (boundary default, seed shape, fail-closed, no dual SoT, guardrail secondary, M11 hold, CDT-126 non-goal); M6 additive `last_seed_path`/`outcome_summary` |
| 2026-07-31 | CDT-98: SPEC-031 DRAFT created (Escalation gate + universal worktree isolation + graduated PreToolUse hook); SPEC-015 amended (current-branch commit mandate retired, plans-file exemption closed, no-user-input MUSTs scoped to approach decision) |
| 2026-07-28 | CDT-94: SPEC-018 M8b gen-3 load uniqueness — `assemble-test.sh` T28 (Test 34); `#N` prior-id disambiguation + stderr |
| 2026-07-27 | CDT-91: SPEC-018 M10c coverage — light preset Tests 29–33 (`light-preset-test.sh`, `light-gates-test.sh`, `finalize-test.sh` T26, `light-defense-test.sh`, `light-static-test.sh`) |
| 2026-07-27 | CDT-88: SPEC-018 M8b coverage — delta-mine Tests 25–28 (`delta-prepare-test.sh`, `assemble-test.sh` T21–T26, `finalize-test.sh` T20–T22, `--full`/`HANDOFF_FULL`) |
| 2026-07-27 | CDT-90: SPEC-018 M3e coverage — `skills/handoff/spawn-model-ac-test.sh` (Test 24 spawn model tiers) |
| 2026-07-27 | CDT-92: SPEC-018 coverage — Grok warm adapter + dual-host discover tests (M10b / Test 11c) |
| 2026-07-23 | SPEC-018 major rewrite (CDT-79): five-section inject brief → STM packet / compact seed; shared spine-mine (2 miners + git + assemble); State now; M4/M6/M7/M10/M11 rewrite; M14 warm mid-write carve-out; PreCompact remains spine rescue |
| 2026-07-22 | CDT-54 / CDT-46-C8 Task 1: coverage notes — SPEC-002/005 hook template SoT (live hooks not package product); SPEC-010 Step 4.7 dual-copy retired/reduced. Spec contract amends: 002/005/009/010/012/018/022/025. |
| 2026-07-22 | CDT-52 / CDT-46-C6: promote SPEC-002–010 INFERRED→ACTIVE (file headers); SPEC-028 ACTIVE→DEPRECATED (protocol retained for `/debug ticket`); SPEC-026 verify-keep ACTIVE. |
| 2026-07-22 | CDT-51 / CDT-46-C5 kickoff: SPEC-002/005 posture + doctor-gate MUSTs; SPEC-022 M6b caller-gate; SPEC-004 migrate-test note + Covers migrate-v3/v4. No INFERRED→ACTIVE (W5). |
| 2026-07-22 | CDT-67: SPEC-022 M6c gate-mode self-remediation (`--gate=orchestration|team`); SPEC-005 doctor gate passes `--gate=<sub>`. |
| 2026-07-21 | SPEC-030 implemented (CDT-46-C1): deterministic smoke-harness gate (tools/smoke/) + first CI (.github/workflows/smoke.yml) + `/release` Step 4.10; status DRAFT→ACTIVE. |
| 2026-07-16 | SPEC-029 dogfood on describer (Grok `/debug`); status DRAFT→ACTIVE. |
| 2026-07-15 | SPEC-029 DRAFT: debug reopen detector + multi-surface done gates (from plugin bug/refactor eval + May refine autopsy); partial skill implementation. |
| 2026-07-14 | SPEC-020 implemented (CDV-183): /craft-loop craft/refine/list; status DRAFT→ACTIVE. |
| 2026-07-14 | SPEC-026 path-cherry-picked + OQ locks (CDV-185): outcomes ledger + advisory routing; status DRAFT→ACTIVE. |
| 2026-07-14 | SPEC-022 implemented (CDV-191): `/doctor` install/config diagnostics (`doctor.sh` + command); status DRAFT→ACTIVE. |
| 2026-07-14 | SPEC-024 implemented (CDV-194): memory seed packs — `/memory-export` + init-team import; status DRAFT→ACTIVE. |
| 2026-07-14 | SPEC-028 renumbered from colliding SPEC-025 (CDV-197): `/fix-ticket` workflow; CDV-192 owns SPEC-025 for `/epic`. |
| 2026-07-14 | SPEC-011 extended (CDV-195): `/validate-memory --reconcile` cross-agent contradiction detection; schema v4 reconcile_log. |
| 2026-07-14 | SPEC-025 implemented (CDV-192): `/epic` umbrella decompose + sequenced handoff (`epic-lib` + standup/wrap hooks); status DRAFT→ACTIVE. |
| 2026-07-14 | SPEC-027 implemented (CDV-193): /incident war-room + postmortem (timeline + workspace); status DRAFT→ACTIVE. |
| 2026-07-13 | SPEC-021 implemented (CDV-180): skill-bash lint gate (C1–C4) + `/release` Step 4.8; status DRAFT→ACTIVE. |
| 2026-07-13 | SPEC-023 implemented (CDV-181): release-train queue sequencer (train-lib + skill + command); `/release` skip-if-present; status DRAFT→ACTIVE. |
| 2026-06-16 | SPEC-019 created: Local-Agent Offload via OpenCode — opt-in, default-off offload of mechanical/machine-verifiable work (ic4-class impl, discovery, docs) to a local model via `opencode run`; static per-agent routing + per-task machine-check gate; direct-write in worktree + Claude diff review; 2-attempt cap inheriting SPEC-009; sandboxed/allowlisted leash; token-savings instrumentation; conflict-scanned (no blockers; SPEC-003 model-tier coupling documented; TDD/LOC/council-gate disciplines inherited as MUSTs) |
| 2026-06-16 | SPEC-019 PR2 implemented (CDV-20): orchestrate integration (routing fork + offload-review loop), companion metrics (`emit-orch-metric.sh`), standup surface; status DRAFT→ACTIVE. |
| 2026-06-15 | SPEC-002 updated: bash-compress MUST rewritten to the shipped inline-rewrite design; vestigial bash-compress-wrapper.sh deleted (AUDIT-P3.5a) |
| 2026-06-15 | SPEC-004 updated: schema.sql added to Covers; migrate-v2/v3 log-table FK clauses (REFERENCES memories(id)) aligned to schema.sql (AUDIT-P3.5a) |
| 2026-06-15 | Editorial spec hygiene across specs/core (AUDIT-P3.5b): normalized 3 emoji-prefixed Status lines (SPEC-012/014→APPROVED, SPEC-013→ACTIVE) and SPEC-018 Category Core→core; de-duplicated SPEC-009 task-store schema→SPEC-017, SPEC-003 directives→SPEC-001, SPEC-007/011 busy_timeout→SPEC-004; refreshed SPEC-012 Covers + added the transcript-parse seam MUST; reordered SPEC-013 + this index's Version-History rows chronologically; reworded SPEC-005 + demo cleanup to SPEC-016's separate-call worktree teardown |
| 2026-06-15 | SPEC-013 Judge cortex-inheritance reconciled to reality (AUDIT-P4.4): relaxed the Phase-5 "MUST inherit tech-lead cortex" to OPTIONAL engine-prepended calibration (no injection is implemented; the `tools: ""` Judge is by-design evidence-only); updated the Overview line + validation checkbox; aligned `agents/council-judge.md` (dropped impossible Read-tool checklist step + false cortex-injection assertion) and de-duplicated `skills/council/prompts/judge.md`. Docs-only; no engine/spawn change |
| 2026-06-05 | SPEC-018 implemented via CDV-10 (Tasks 1-14): status NEW→ACTIVE; coverage skills/transcript-parse/, skills/handoff/, commands/handoff.md, skills/retro-gate/gate.sh (refactor) |
| 2026-06-04 | SPEC-018 created: Cold Session Handoff — retroactive `/handoff <uuid>`, deterministic pre-pass + size-adaptive spine + specialized fan-out extractors, anti-gaslighting dead-ends payload; conflict-scanned (shared parser w/ SPEC-012, M5 delegates to /council, cache outside memory.db) |
| 2026-06-04 | SPEC-018 updated (CDV-10): +M10 warm live-capture mode, +M11 consolidation (replaces personal handoff skill); Phase-1 includes size-adaptive chunking |
| 2026-04-30 | SPEC-017 created: Autonomous CI Watch + Task DAG — adaptive 3-mode CI watch loop, structured depends_on schema, parallel fan-out in orchestrate |
| 2026-04-29 | SPEC-013 updated: Phase 2.5 Blind Cross-Review added (COUNCIL-002) — Borda-count peer ranking, anonymized bundles, self-exclusion, WEAK_EVIDENCE flagging |
| 2026-04-28 | SPEC-016 created: Worktree Isolation — canonical `.worktrees/<slug>` path, worktree-lib.sh CLI, PID-based lock, collision recovery |
| 2026-04-26 | SPEC-014 implemented — skills/debug/SKILL.md shipped |
| 2026-04-26 | SPEC-015 implemented — skills/refactor/SKILL.md shipped |
| 2026-04-26 | /reflect-specs fixes: SPEC-013 status NEW→ACTIVE, corrected coverage paths (dev-team:council→skills/council/, commands/review-and-commit.md→skills/review-and-commit/SKILL.md), removed spec-file self-reference from SPEC-015 coverage |
| 2026-04-09 | SPEC-013 created: Adversarial Council Tribunal — /council engine skill, blind investigators, tech-lead judge, feedback-memory learning loop, /review-and-commit refactor |
| 2026-04-07 | SPEC-012 created: Session Retrospective — /retro command, two-phase friction gate + subagent deep-read, routes through /adjust-agent |
| 2026-03-23 | SPEC-001 reformatted for /reflect-specs compliance; all specs reviewed and updated |
| 2026-03-23 | SPEC-011 created: Memory Validation — stale reference detection, multi-stage pipeline, /memory-distill integration |
| 2026-03-22 | Initial spec baseline generated by /generate-specs (SPEC-002 through SPEC-010) |
| 2026-03-16 | SPEC-001 drafted and implemented (v0.15.0) |

## Unspecced surfaces

These shipped surfaces have no owner spec. `specs/OWNERS` marks each one `UNSPECCED`.

| Surface | Note |
|---------|------|
| `skills/mode/SKILL.md` | Session modes focus and blunt |
| `skills/tdd-gate/SKILL.md` | Hook toggle for test-first writes |
| `skills/domain-glossary/` | `CONTEXT.md` ubiquitous language |
| `skills/focus/` | Backend for `/mode focus` |
| `skills/blunt/` | Backend for `/mode blunt` |
| `skills/security-scan/` | Host scan helper. SPEC-002 cites it. No owner spec |
