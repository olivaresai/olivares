---
title: "Protect Git repositories and branch rules from AI agents"
description: >-
  Prevent autonomous coding agents from force-pushing, bypassing branch
  protection, tampering with CI workflows, or poisoning .git/config and hooks
  using Olivares AI git guards, isolated worktrees, and governed Git publication.
---

To protect Git repositories and branch rules from autonomous coding agents, combine four engine-enforced controls in Olivares AI: isolate agent edits in dedicated Git worktrees (`olivares session start --worktree`) with restricted workspace mount modes, keep the built-in `gitguard` active so agents cannot poison `.git/config` or Git hooks, review untrusted repository agent configs (`olivares agent workspace project-config`), and route all remote pushes, pull requests, and merges through the `gitpublish` module so forge tokens stay sealed on the server and force-pushes, protected-branch writes, CI workflow edits, and secret leaks are refused before dispatch.

## Edition capabilities for repository and branch protection

| Capability | Community / Server | Engineer | Business |
| --- | --- | --- | --- |
| Workspace mount modes (`rw`, `ro`, `write_no_delete`) and `--subpath` | Included | Included | Included |
| Workspace content classification (`--dlp label`, `--dlp deny`) | Not included | Included | Included |
| Isolated Git worktrees (`--worktree`, `--worktree-from`) and committed diff review (`olivares session diff`) | Included | Included | Included |
| `gitguard` interception (`.git/config` allowlist, hook isolation, `olivares git trust`) | Included | Included | Included |
| Untrusted repository agent-config review (`project-config`, `approve-project-config`) | Included | Included | Included |
| Governed Git publication (`gitpublish` module: prefix-scoped push, compare-and-swap lease, CI-path guard, secret scan, PR, merge) | Included | Included | Included |
| Access-map drift and security findings across Git connectors | Not included | Included | Included |
| External Cedar/OPA restrict-only policies over `gitpublish` actions, custom approval-tier rules, and SIEM audit export | Not included | Not included | Included |

## 1. Isolate agent edits in worktrees and restrict sensitive paths

Start by bounding what an agent can touch on disk before it runs a single command.

### Register workspaces with least-privilege mount modes

When registering a repository folder, restrict deletion and narrow file-API exposure to non-sensitive subpaths:

```bash
olivares agent workspace add /srv/projects/app \
  --name app-repo \
  --mode write_no_delete \
  --subpath src \
  --subpath tests \
  --dlp off
```

The `label` and `deny` values of `--dlp` turn on content classification, which is part of Olivares AI Engineer and Olivares AI Business. On Olivares AI Community, folders are registered without it: use `--dlp off`.

- `--mode write_no_delete` lets sessions create and edit files but refuses deletes, renames, and moves. Use `--mode ro` for read-only analysis workspaces.
- `--subpath` restricts the workspace file API to the listed relative subpaths (repeatable), keeping sensitive directories outside that surface.
- `--dlp deny` blocks reads that match workspace DLP rules and audits every attempt.

### Run mutating sessions in isolated Git worktrees

Always launch mutating sessions with `--worktree` (and optionally `--worktree-from <commit-or-branch>`):

```bash
olivares session start /srv/projects/app "Refactor pagination in src/api" \
  --worktree \
  --worktree-from main \
  --permission edits-and-commands
```

The engine creates a dedicated worktree on a new branch while leaving the registered workspace checkout and target branch untouched. Inspect the committed worktree diff from the CLI or API before publishing:

```bash
olivares session diff <session-ref>
```

## 2. Block poisoned `.git/config`, hooks, and repository agent configs

Because multiple sessions and users can share a server user account, Git's native `safe.directory` ownership check does not stop an agent from writing a malicious `.git/config` filter, alias, credential helper, or hook that executes when a human next runs `git`.

### How `gitguard` protects every Git invocation

In Olivares AI Community and above, every `git` command in a user's terminal and in the engine's own Git operations runs through the `gitguard` binary (placed first on `PATH` and bound over the real `git` and Git's exec path inside the mount namespace).

| Category | `gitguard` behavior |
| --- | --- |
| **Allowed without acceptance** | Standard repository format keys, commit identity (`user.name`, `user.email`), branch tracking, `core.worktree` inside the registered folder, exact `git lfs install --local` filter entries, and remotes using `http`, `https`, `ssh`, `git`, or plain local paths. |
| **Refused until human acceptance** | Custom filters, aliases, hooks, `file://` or `ext::` transport helpers, remote URLs/hosts/paths starting with `-`, URL rewrites, or unreadable config files. |
| **Permanently blocked** | Any `.git/config` that includes another file (`include.path` / `includeIf.*`). No acceptance can allow it (`409 git_repository_cannot_be_accepted`). |
| **Pinned at command scope (`GIT_CONFIG_COUNT`)** | `core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper`, `http.proxy`, `http.extraHeader`, and `protocol.ext.allow=never` are forced to the person's own configuration. In shared writable folders, `core.hooksPath` is set to `/dev/null`. |

When `gitguard` refuses a repository, inspect the flagged keys or hooks and accept the exact SHA-256 digest only from a signed-in human account:

```bash
olivares git trust /srv/projects/app/.git
# Revoke acceptance later if needed:
olivares git trust /srv/projects/app/.git --undo
```

API tokens, session credentials, delegated credentials, and agent identities are refused with `403 git_trust_person_only`. Any subsequent edit to `.git/config` or hooks changes the digest and immediately revokes trust (`409 git_repository_changed`), with `sessions.git_trust.accept` and `sessions.git_trust.undo` recorded in the audit ledger.

### Review untrusted repository agent configurations

Before starting a session, the engine inspects repository-carried agent configs (`settings.json` in the `.claude` folder, `.mcp.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/`, `opencode.json`, `.opencode/`) for keys that can execute programs or redirect traffic. If any key is flagged, the session start returns `409` until a human reviews and approves the exact hash:

```bash
olivares agent workspace project-config <workspace-ref>
olivares agent workspace approve-project-config <workspace-ref> --sha256 <reviewed-hash>
```

Approval refuses agent identities and records `sessions.workspace.approve-project-config` in the audit ledger.

## 3. Prevent force-pushes and branch bypasses with `gitpublish`

Do not place forge push tokens inside agent sessions or runner environments. Instead, use the `gitpublish` module (included in Olivares AI Community and enabled by default on fresh installs; enable with `olivares modules on gitpublish` if disabled).

### Seal the forge credential on the server

Bind a remote to the workspace so the token is sealed in the engine and never enters any session:

```bash
printf '%s' "$FORGE_PUSH_TOKEN" | olivares agent workspace remote set <workspace-ref> \
  --kind github \
  --remote https://github.com/example-org/app.git \
  --base main \
  --credential-file -
```

Supported `--kind` values are `github`, `gitlab`, `gitea`, `forgejo`, and `git` (push only).

### Server-side branch and history protections enforced by `gitpublish`

Before dispatching any remote write, `gitpublish` evaluates caller authority, target rules, and host preflight checks fail-closed:

| Protection | Enforcement behavior | Refusal code |
| --- | --- | --- |
| **Default branch protection** | Refuses pushes targeting the forge's default branch. | `422 default_branch_refused` |
| **Protected branch check** | Queries the forge for branch protection; refuses protected branches and fails closed if the lookup fails. | `422 protected_branch_refused` |
| **Branch prefix confinement** | Pushes may land only under the target's `push_prefix` (for example `olivares/`) and never on configured `merge_bases`. | `422 ref_not_allowed` |
| **Anti-force-push lease** | Requires `--expected-old` matching the branch's current SHA (empty leases only an absent branch), blocking blind history rewrites. | `409 stale_lease` |
| **CI workflow path guard** | Refuses pushes or pull requests that modify protected CI workflow paths (such as `.github/workflows/` or `.gitlab-ci.yml`). | `422 workflow_change_refused` |
| **Commit secret scanning** | Scans every commit the push would send, not only the last one, for credentials (`secret.credential`), before anyone is asked to approve it. The refusal names every file and commit. Amend or rewrite that commit: removing the credential in a later one leaves it in the history. Leave a commit that the remote has already as it is, and bring the branch up to date with the remote. | `403 secret_detected` |
| **Merge SHA pinning and SoD** | `olivares gitpublish merge` requires `--expected-head` matching the reviewed SHA, `gitpublish:merge:admin` at AAL3, and refuses merging a PR that the caller's own session published after an approval. | `409 head_mismatch`, `403 separation_of_duty` |

### Publish, open a pull request, and merge through governed intents

```bash
# 1. Push an exact commit and tree to a prefixed branch with a compare-and-swap lease
olivares gitpublish push <target-id> \
  --ref refs/heads/olivares/refactor-pagination \
  --commit <commit-sha> \
  --tree <tree-sha> \
  --expected-old "" \
  --operation-id pub-2026-12-15-01

# 2. Open a pull request into an approved merge base
olivares gitpublish pull-request <target-id> \
  --head-ref olivares/refactor-pagination \
  --base main \
  --commit <commit-sha> \
  --title "Refactor pagination in src/api" \
  --draft \
  --operation-id pr-2026-12-15-01

# 3. After human review by a second person, merge the exact reviewed head SHA
olivares gitpublish merge <target-id> \
  --number 42 \
  --expected-head <commit-sha> \
  --method squash \
  --operation-id merge-2026-12-15-01
```

On Olivares AI Business, you can layer additional Cedar `forbid` rules or OPA policies over `publication:push`, `publication:open_pull_request`, and `publication:merge`.

## 4. Verify repository and branch protections

1. **Test `gitguard` refusal:** Add an unaccepted `core.fsmonitor` or test hook inside a scratch repository in a registered folder and run `git status` in the terminal. Confirm `gitguard` refuses execution and prints the `olivares git trust` prompt. Confirm an API token cannot call `POST /workspaces/{ref}/git-trust` (`403 git_trust_person_only`).
2. **Test `gitpublish` branch and lease guards:** Attempt a push to `refs/heads/main` and confirm refusal (`422 ref_not_allowed` / `default_branch_refused`). Attempt a push with a mismatched `--expected-old` SHA and confirm `409 stale_lease`.
3. **Audit publication intents and ledger integrity:**

   ```bash
   olivares gitpublish intents ls --target <target-id>
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$OLIVARES_TENANT"
   ```

## Frequently asked questions

### Can an agent run `olivares git trust` to approve a hook it just wrote?

No. `POST /workspaces/{ref}/git-trust` and `olivares git trust` require a signed-in human principal. Agent identities, API tokens, session credentials, and delegated credentials are refused with `403 git_trust_person_only`.

### Does `gitpublish` replace branch protection rules on GitHub, GitLab, Gitea, or Forgejo?

No. Keep forge-side branch protection and required human reviews enabled on your base branches. `gitpublish` enforces defense-in-depth on the Olivares AI side by confining pushes to a non-base prefix (`olivares/`), sealing credentials off the agent, blocking CI workflow edits and leaked secrets, and enforcing separation of duty on merges.

### What happens if a remote push times out and the outcome is uncertain?

`gitpublish` records requests, observations, and acknowledgments separately and never blindly retries an uncertain intent. Use `olivares gitpublish intents get <intent-id>` and `olivares gitpublish intents reconcile <intent-id>` to re-read the remote host before taking further action.

### Does `gitguard` protect manual `git` commands run outside Olivares AI?

No. `gitguard` protects `git` commands run inside Olivares AI terminals, sessions, and engine worktree operations. Manual `git` commands run directly on the host outside Olivares AI are not intercepted by `gitguard`.

## Next steps

- [Governed Git publication reference](/reference/modules/gitpublish/)
- [Session runtime API (worktrees, project config, and git guard)](/reference/session-runtime-api/)
- [Recipe: human-in-the-loop approvals](/how-to/cookbook/hitl-approvals/)
- [Recipe: deny-closed policies (Cedar / OPA)](/how-to/cookbook/deny-closed-policies/)
