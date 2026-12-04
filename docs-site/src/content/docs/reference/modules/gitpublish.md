---
title: "Governed Git publication"
description: "Push commits, open pull requests and merge through approved Git-host bindings, with current caller authority and retained intent outcomes."
---

The gitpublish module provides governed publication to GitHub, GitLab, Gitea and Forgejo servers (an organization's LAN forge included) and plain git remotes (push only). It is part of Olivares AI Community, and it is on by default on fresh installations and remains optional. Upgrades preserve the saved module selection: on a server where it is off, an administrator enables it in Settings > Modules or with `olivares modules on gitpublish`.

Each effect requires an approved target, repository and credential binding, plus current authorization. Without the required custody, Git executable or authority, publication is refused. A registered module does not mean a repository is ready to publish.

The API namespace is `/v1/m/gitpublish`. It exposes publication targets, push, pull-request and merge intents, reconciliation, and observations.

Target reads (`GET /targets` and `GET /targets/{id}`) include a read-only `host` (`github`, `gitlab`, `gitea`, `forgejo` or `git`) resolved from the approved credential binding. The console offers pull requests and merges for GitHub, GitLab, Gitea and Forgejo (never for a plain git remote), including the draft pull request offered after a session push. If a binding is no longer approved, or an older engine omits the host, the console offers only push; the engine still checks custody and authorization for every effect. A binding lookup failure returns an unavailable response.

An administrator approves a Git host once, in Connectors (or with `olivares sources set`): a connector of kind `forgejo`, `gitea`, `git`, `github` or `gitlab` in the organization's tenant, with its server (`api_base`, or `remote` for `git`; on any port, for example `https://git.example.lan:3000`), its repositories and its publication credential. The console seals the credential as `git-host/<connector name>`, and removing the connector removes it. `GET /bindings?workspace_id=<id>` lists the credential and repository bindings approved for a workspace with their ids, to a caller who administers its targets, and the console's New target form offers them by name.

A push can name a session run (`session_run`). Olivares AI then fetches the commit from that run's folder into the server repository before it publishes, over the local file protocol only. The run must belong to the target's workspace; a request never names a path.

An uncertain remote outcome is not permission to retry. The module records requests, observations and acknowledgments separately. A remote operation already dispatched can race a later local revocation.

A registered folder can have its own remote: where the sessions of that folder publish their Changes. Its registrar sets it on the folder (`PUT /v1/m/sessions/workspaces/{ref}/remote`, the console's Files › Remote, or `olivares agent workspace remote set`): the person of their own folder, an administrator of folders for a shared one, with the token of an account that may push to the repository. The token is sealed in the server and never enters a session. The engine keeps one target per folder remote (`folder_ref` on its reads); no administrator writes, edits or deletes it, and no other target may name a folder's binding. From Changes, one publication pushes the session's commit under `olivares/` and opens the pull request into the folder's base branch, after one approval asked as the session's request: the person who launched the session decides it, as a tool request, unless a policy names others. A plain git remote takes the push only, and its credential is `<user>:<token or password>`, the HTTP basic authentication Git sends. A plain git remote's host is a server of the organization: a host that resolves to this machine, or to a link-local or unspecified address, is refused before the push. Since the person who launched the session decides by default, protect the base branch on the forge (a review before merge): the push only ever lands under `olivares/`, and the pull request is where the organization reviews the change. A folder's remote is never a network destination: it changes nothing a session or a terminal reaches.

[API reference](/reference/api/): these operations are stable.
