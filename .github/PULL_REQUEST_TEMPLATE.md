<!--
Thanks for contributing to Olivares AI. This checklist mirrors `.github/CONTRIBUTING.md`.
It does not restate the rules, it points to them. Tick what applies; explain
anything you can't tick. Keep the PR focused on one unit of work.
-->

## What and why

<!-- Describe the problem and observable before/after behavior; link the requirement or issue.
     For a non-trivial change, link the decision/discussion that agreed the approach. -->

Closes #

## Type of change

<!-- Pick the Conventional Commit type that matches (feat/fix/refactor/docs/test/chore/...). -->

- [ ] `feat`: new feature
- [ ] `fix`: bug fix
- [ ] `docs` / `chore` / `refactor` / `test`: non-functional change
- [ ] Breaking change (explain the migration below)

## Checklist

<!-- See CONTRIBUTING.md for the details behind each item. -->

- [ ] **DCO sign-off** on every commit (`git commit -s`), required by the project (enforced at review).
- [ ] **CLA** signed, if I am an external contributor (one-time, before first merge). See `.github/CLA.md`.
- [ ] **Conventional Commits** in English, validated by the `commit-msg` hook.
- [ ] **`task lint:spdx lint:boundary`**, **`task build:go`** and **`task test`** pass locally (web tests use `task test:web`; CI has its own functional/race split and additional checks; full `task lint` remains outside the gate. See CONTRIBUTING.md).
- [ ] **SPDX header** correct for the directory each new source file lives in (AGPL / Apache / commercial: see `CONTRIBUTING.md` and `LICENSING.md`). Non-code files are annotated centrally in `REUSE.toml`, not inline.
- [ ] **License boundary respected:** a connector/SDK change imports **only** from `sdk/`, never from `core/` (`scripts/check-boundary.sh`).
- [ ] **`CHANGELOG.md`** `[Unreleased]` updated under the right heading (Added/Changed/Deprecated/Removed/Fixed/**Security**) if this is a user-visible `feat:`/`fix:`/breaking change.
- [ ] **Reads change nothing:** a status, health, usage or sign-in read I add or change starts no session, runs none of the user's hooks or plugins, starts none of their MCP servers and opens no login (`CONTRIBUTING.md`, "Reading a tool's state never changes it").
- [ ] **No secrets, credentials, or personal data** added to the repo, tests, or fixtures.
- [ ] This PR is **not** a security fix being disclosed early: security issues follow `SECURITY.md` (private), and the public advisory/CHANGELOG entry comes after a coordinated fix.

## Cross-edition packaging

<!-- Required when changing packaging/container/Dockerfile.release, appliance/** or .goreleaser.yaml. Otherwise write not applicable. -->

- [ ] Business mirror: link the Enterprise PR that updates the affected recipes or packaging inputs, or explain why no mirror is needed.
- [ ] The Enterprise pin PR passes the early cross-edition packaging checks before its long check pass (shared runtime and composed image package map).

## Notes for the reviewer

<!-- Keep this proportional to the change. Connect the decision to the relevant code and
     positive/negative checks. Record the tested SHA, command/job, environment, result and
     evidence link; name skips, scope limits and follow-ups. For prose-only changes, record
     the source comparison and document checks instead of implying a product test run. -->
