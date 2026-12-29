<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
-->
# Save prompts as quick commands

A quick command is a prompt kept under a name, to use again. It starts nothing by itself: it
reaches a tool only as a message you send.

Your own commands are yours alone. Commands saved in a registered folder are shared: everyone
who reads the folder uses them, and whoever may write in it adds, changes and deletes them.
Removing the folder's registration deletes them.

```sh
olivares agent quick-command add "Review" "Review the changes on this branch."
olivares agent quick-command add "Release notes" --workspace ws-123 < release-notes.md
olivares agent quick-command ls --workspace ws-123
olivares agent quick-command show Review | olivares session send my-app
olivares agent quick-command update Review --name "Review the branch"
olivares agent quick-command rm "Review the branch" --yes
```

`--workspace` takes the reference `olivares agent workspace ls` prints. A person's library, and
each folder's, holds up to 200 commands of up to 16 KiB each, and no two of the same name.

The API is `GET` and `POST /v1/m/sessions/quick-commands`, `PATCH` and `DELETE` on
`/v1/m/sessions/quick-commands/{id}`, and the same under
`/v1/m/sessions/workspaces/{ref}/quick-commands` for a folder. A command carries a `version`:
send it with a `PATCH`, and a change made on top of someone else's is refused with `409`.

Every change is recorded in the audit log with the SHA-256 of the prompt, never its text. For a
folder's command the entry also names the command and the folder. A session cannot add, change or
delete a command; a person does.
