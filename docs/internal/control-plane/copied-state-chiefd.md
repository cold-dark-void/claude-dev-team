# Run chiefd over a copied state root

Carries SPEC-052 (CDT-841) AC4. This page is the operator guidance for one task:
start a read-only chiefd over a copy of the project state. Read it before you run
chiefd against a journal that is not the production journal.

## The rule

Choose one of these two settings. Both keep your chiefd away from the live runs.

1. Point `DEVTEAM_MROOT` at the copied root too. Set it to the same copied root
   that holds the copied journal.
2. Run the render chiefd with `DEVTEAM_CHIEF_SHIM=off`. It then spawns no shim and
   sweeps no shim.

Example: the copied root is `/tmp/my-render/state`.

```bash
DEVTEAM_MROOT=/tmp/my-render/state DEVTEAM_CHIEF_SHIM=off \
  chiefd --addr 127.0.0.1:8337 --db /tmp/my-render/state/.claude/runs/run.db
```

## Why both settings matter

chiefd resolves its journal from `--db` or `$DEVTEAM_RUN_DB`. It resolves the shim
root from a different place: `$DEVTEAM_MROOT/.claude/runs/shim`. The two paths do
not move together.

On every tick, chiefd sweeps that shim root. It stops the shim of every run that
its own journal does not know. If you set `DEVTEAM_MROOT` to the real project
root, that root is the production shim root. Your chiefd then stops the shims of
live production runs. Each stopped shim takes its runner with it, so the run fails
with `runner-exited:143`.

The incident on 2026-12-15 is the worked example. A render chiefd used a copied
journal and `DEVTEAM_MROOT` of the real project root. Its sweep logged
`shim sweep: stopped the orphan shim of run CDT-834 (unknown to the journal)`.
One second later the production run CDT-834 failed.

## What SPEC-052 adds

Every shim now carries an ownership record: the absolute path of the journal that
spawned it. chiefd stamps it in the spawn spec, the shim answers it in Status, and
the sweep and the takeover pass read it before they act.

- A shim that names another journal is never stopped and never reattached. The
  sweep logs it once per process:
  `shim sweep: skipped the shim of run X (owned by journal Y)`.
- A shim that names no journal is a pre-CDT-841 shim. The sweep never stops it.
  Only the takeover pass of its own journal decides about it.

Do not read that as a licence to point `DEVTEAM_MROOT` at the real project root.
The record protects a shim that has one. A run that started before the upgrade
has none, and a copied journal that also carries the live run's rows can still
select that run in its own takeover. Keep to the two settings above.

## Check your own chiefd

Run these checks on the chiefd's log after you start it.

1. Look for `shim sweep: stopped`. A read-only chiefd must print none of them.
2. Look for `shim sweep: skipped the shim of run`. That line is the record working
   as intended.
3. Confirm the journal path your chiefd reads. The takeover and the sweep act only
   on shims that name that path.
