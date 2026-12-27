<!--
SPDX-FileCopyrightText: 2026 Olivares AI
SPDX-License-Identifier: AGPL-3.0-only
Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
-->

# OpenCode ACP driver (OC1)

Owned operate form: `opencode acp --hostname 127.0.0.1 --print-logs --log-level ERROR [--cwd <WorkDir>]`,
and `opencode acp` on OpenCode 2 (from 2.2.0), which refuses those flags. The engine reads
the program's `--version` before it launches it, once per file, to choose.
On OpenCode 1 the driver reads the tool's own "stream error" log lines on stderr: when the
conversation's model call failed and the turn shows nothing more for 15 s, the turn is
canceled and the session says why in the tool's words. Other stderr is shown
as before. OpenCode 2 ends a failed prompt with an ACP error naming the failure, and its
logs are not read.

OpenCode 2's `acp` runs a private server on a loopback port it picks at start; OpenCode 1's is
pinned to port 4096. Both reach it directly: every session behind the proxy has
`NO_PROXY=127.0.0.1,localhost,::1`, the loopback of the session's own network namespace. The
engine's reads and logins of OpenCode 2 pass `--standalone`: without it each
command starts OpenCode's shared background service and leaves it running.

A stored conversation is read with OpenCode's own export, `opencode --pure export <session>`
or, on OpenCode 2, `opencode session export --standalone <session>`, and the list of models
with `opencode models --pure` or `opencode models --standalone`. OpenCode 2 has no `--pure`;
its export loads no plugin, and its list of models runs under a configuration folder of the
engine's whose policies deny every plugin and MCP server (measured on 2.2.0, 2.4.5, 2.6.6 and
2.6.7).

Protocol token: `opencode_acp` (bidirectional, text). Transport is the existing
`rpcConn` JSON-RPC 2.0 pump. The counterpart may open loopback HTTP for its own
ACP service; that is not an Olivares AI adoption interface.

The construction contract for this mapping is held with the design records.

This note records mapping limits that remain successor work: complete tool
governance, the official installers, authenticated paid turns, and a qualified
XDG_RUNTIME_DIR. Template instructions, tool restrictions and non-default
Claude permission modes have no OpenCode argv mapping and are refused before
launch rather than discarded.

Subagents. OpenCode's ACP agent forwards a permission ask only from a session it
created, so a subagent's ask (task -> general -> bash) never reaches the client and its
turn waits forever, and what the global rules allow it goes unaudited (measured on
1.19.4). Only the build agent may ask, and it denies `task`, so OpenCode offers
no task tool; the global rules, which every other agent has, deny everything, so an
agent that still starts gets no tool and ends at once. OpenCode's built-in `/review` is a
subtask command, run as a subagent with the build agent's rules whatever the task rule
says, so a `/review` prompt is refused with 400 before it reaches the tool. A command the
account's or the session folder's own OpenCode configuration marks as a subtask is not
seen here.

Reads and searches. The build agent's `read`, `glob` and `grep` (and `list`, which 1.19.4
does not offer) ask, so live policy decides each one as a read and the audit records it;
every preset allows a read, so no person is asked for one inside the session folder. A
read names its file. A search names the folder it searches: its `path`, or, when
it names none, the session folder, where OpenCode then searches. Only an ask
shaped as OpenCode's own glob or grep is taken as a search of the session folder; an MCP
tool that OpenCode also calls a search (`context7_*`) asks with no input and is not.
A folder outside the session's also gets OpenCode's own `external_directory` ask, which
goes to a person under the ask preset.

File writes. After an approved edit OpenCode asks its client to write the file
(`fs/write_text_file`), whether or not the client advertised it, so the client answers
within the session folder (`acp_fs.go`): the jail of the governed file API, minus the Git
hooks and configuration, the read-only folders and the engine folders the child cannot
change. It writes only for a live turn, and one write at a time. A read-only session or
workspace, a container session and a host that is not Linux refuse it with the protocol's
own error. Reading (`fs/read_text_file`) stays refused, and the client
still advertises no file system.

That request is not the only write (measured on 2.6.7 and 1.18.34). OpenCode also writes the file
itself, in place: 2.6.7 asks the client for nothing, and 1.18.34 asks and then writes. So the client's
answer decides nothing about the file's final bytes, and its care for the old content (a new file that
takes the old one's name) does not reach OpenCode's own write: with both versions an approved edit on a
full disk left the file cut.

Command arguments. OpenCode expands a `/command`'s arguments into its template, then runs each
``!`shell` `` in the result and reads each `@path`, before and despite the session's `bash`,
`read` and `external_directory` rules (measured on 1.19.3). It finds the command after trimming
any leading Unicode space. One character is enough: a typed backtick closes an opener the template
leaves open, arguments are joined after the split, and OpenCode reads `$` in them as replacement
patterns. The driver refuses a `/command` prompt that contains a backtick, `$` or `@` with 400,
before it reaches the tool (`openCodeSession.Input`). A delivered command with any ``!` ``, closed
or not, or with a `$ARGUMENTS` or `$1` placeholder next to `!`, a backtick or `@`, or after a `$`
and capital letters (OpenCode replaces `$1` first, so `$ARG$1UMENTS` forms a new `$ARGUMENTS`), is
refused at delivery. A prompt without the leading `/command` is not expanded and is sent as typed. Commands
in the session folder's own `.opencode` require exact-hash project-configuration approval.

Native confinement. Every native OpenCode launch requires filesystem confinement. OpenCode can
load an ancestor's agents, commands, skills, plugins and JSON configuration, and checking for that
configuration before spawn would race its later creation or replacement. Requiring the boundary is
therefore unconditional for native launches; the refusal keeps the existing Landlock/doctor remedy.
The session folder's own configuration still loads in a confined session, and container isolation
does not acquire a host-Landlock requirement. The composed engine already refuses every native
launch when confinement is unavailable; this also covers the standalone module's optional fallback.
