# CI runner security checklist (CDT-954 / SPEC-069)

Automation changes no organization or runner setting. The Mac mini configuration,
runner registration, repository policy, and approval workflow remain operator
actions. This file contains no secrets, credentials, or tokens.

## Install the job-started guard

1. On the Mac mini, install the repository's
   `tools/ci-runner-guard/job-started.sh` at an absolute, executable path, for
   example `/opt/cdtci/claude-dev-team/tools/ci-runner-guard/job-started.sh`.
   Set `ACTIONS_RUNNER_HOOK_JOB_STARTED` to that absolute path. Do not use a
   relative path or source a file from the pull-request checkout.
2. Restart the self-hosted runner process or its service so it loads the hook.
   Confirm the runner is registered and ready after the restart.
3. Inspect the runner's `Set up runner` hook log. The hook environment must
   contain both `GITHUB_EVENT_NAME` and `GITHUB_REF`; if either is absent, a
   wrapper must export it before invoking the guard. The guard fails closed
   when either value is missing or empty.
4. Start an approved fork `pull_request` run and confirm the expected refusal:
   the hook exits non-zero, the job does not start, and the hook log identifies
   the `pull_request` refusal. A successful job start means the installation is
   not enforced.

A local stubbed check can verify the decision without contacting GitHub:

```bash
env GITHUB_EVENT_NAME=pull_request GITHUB_REF=refs/pull/123/merge \
  bash /opt/cdtci/claude-dev-team/tools/ci-runner-guard/job-started.sh
test $? -ne 0
```

## Operator admin settings

| Setting | Expected value | How to check |
| --- | --- | --- |
| `cdtci` runner group repository access | Only `cold-dark-void/claude-dev-team` is allowed | In GitHub organization Settings → Actions → Runner groups → `cdtci`, open Repository access and verify that this is the only repository listed. |
| `cdtci` runner group workflow selection | Selected workflows: `cold-dark-void/claude-dev-team/.github/workflows/smoke.yml@refs/heads/master` | In the same runner-group workflow settings, select Only selected workflows and verify the exact workflow string above. |
| Runner operating system user and credentials | A dedicated macOS user; no keychain secrets and no SSH keys; preferably ephemeral registration with `--ephemeral` and a re-register loop | Inspect the runner service user with `id -un`, inspect the service command for `--ephemeral`, and check that the dedicated user's keychain and `~/.ssh` contain no keys or credentials. After a runner restart, verify that registration is re-created by the re-register loop. |
| Fork pull request approval | `all_external_contributors` | In repository Settings → Actions → fork pull request workflow approval, verify the policy is `all_external_contributors` (approve all external contributors), rather than a first-time-contributor-only policy. |
| Maintainer review before approval | A maintainer reads the complete workflow diff before approving any fork PR run | Before each approval, inspect the PR's `.github/workflows/` changes, including `runs-on`, `uses`, `ref`, and `run` lines, and record the review in the PR approval notes. |

The last two settings are procedural controls; the maintainer's review must
happen before the approval is submitted. Do not record tokens or secret values
in the checklist or its verification notes.
