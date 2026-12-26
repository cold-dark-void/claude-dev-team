<!-- /epic stage body — load via SKILL.md router; read only the current stage. -->

## Mode E — `--redecompose` (M9 + M12)

1. Require explicit `--redecompose` flag.
2. Require user **yes** confirmation. Without confirmation: **no-op**.
3. Preserve completed children records (never delete/alter completed).
4. Re-run PM∥TL for non-completed only (reuse **A.2** Model map fences; no ICs); re-merge; full-graph `check-cycle`.
5. On approve: update/replace non-completed children in state + backlog; do not duplicate backlog for unchanged completed children.
6. **Linear epic-ticket inheritance (M12 / AC9):**
   **Gate (CDT-646 — SPEC-009 § Linear sync is opt-in):** when the run's
   `LINEAR_SYNC` (`run-start.md` Step 0) reads `off` — the default — skip steps
   6 and 7 entirely: zero Linear MCP calls, `linear_project_id` and every new
   child `linear_id` stay null, and the local re-decompose is the whole
   operation.
   - If `linear_project_id` is **non-null**: **reuse** it for `project` on only
     new/changed children; id stays stable. Do not list, create, or link another
     project. Resolve the epic ticket once for its UUID/team/milestone; do not
     re-attach unchanged/completed children.
   - If `linear_project_id` is **null** and MCP is up after approve: resolve the
     epic ticket once using A.6 and **else inherit** its `project.id` on create
     when known; persist only that known id with the local setter. If the epic
     ticket has no project, leave the id null and omit `project`. Never create
     or link a project and never search by title.
   - Epic-resolution/inherited-link failures → same M5 one-liner; local
     continues. An unresolved epic ticket skips Linear child creates and leaves
     `linear_project_id` null.
7. Linear issues: best-effort only for new/changed children. **M4.1 first:**
   inventory `list_issues(parentId=<epic issue UUID>)`; adopt unique map for
   children that already exist; **create only** for proposed children with no
   survivor match when the overall map is non-ambiguous (or after explicit
   force-create). Never blind-create a full second set when parent already has
   survivors. On adopt, best-effort fill missing project/milestone links from
   the epic ticket. On create, `save_issue` carries `parent`, the reused or
   inherited `project` when known, the epic `milestone` when known, the epic
   team when required, and `epic:<EPIC-ID>` labels — AC11. Never create or link
   a Linear project.
