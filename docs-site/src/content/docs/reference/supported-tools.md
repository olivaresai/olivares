---
title: Supported tools and integration depth
description: What each AI tool can do in Olivares AI, the accounts and keys that it accepts, and two recipes for several tools on one task.
---

Olivares AI runs twelve AI tools. Each one is its maker's own program, without
changes. This page compares what you can do with each tool in a session, and
which accounts and keys it accepts. For a first session, see
[Your first hour](/how-to/first-hour/).

## What each tool can do

With each of these tools you write from the console or the command line, and you
see what it changes. Each one can ask you before it acts. The
[permission of the session](/reference/permission-modes/) decides when it asks.

| Tool (`--tool`) | Olivares AI tools | Skills | Hand over | Account limits |
| --- | --- | --- | --- | --- |
| Claude Code (`claude`) | Yes | Yes | Yes | Yes |
| Antigravity (`antigravity`) | Yes | Yes | No | When reported |
| OpenCode (`opencode`) | Yes | Yes | Yes | No |
| Kimi Code (`kimi-code`) | Yes | No | No | No |
| Codex (`codex`) | Yes | Yes | Yes | Yes |
| Grok Build (`grok`) | Yes | Yes | No | When reported |
| Qwen Code (`qwen-code`) | Yes | Yes | No | No |
| Mistral Vibe (`mistral-vibe`) | Yes | No | No | No |
| Cursor CLI (`cursor`) | No | No | No | When reported |
| Muse Code (`muse-code`) | Yes | No | No | No |
| GLM Agent (`glm-agent`) | Yes | No | No | No |
| GitHub Copilot (`github-copilot`) | Yes | No | No | No |

- **Olivares AI tools.** The session can use the MCP tools of Olivares AI: it can
  read, start and message your other sessions, watch a pull request and ask you for
  a secret. It gets no more rights than you have. It waits for your approval before it
  starts a session in another folder, or reads, interrupts or stops one that it did not
  start. Cursor CLI does not receive them.
  MCP servers that an administrator manages for all sessions are in Olivares AI
  Engineer.
- **Skills** are in Olivares AI Engineer. The skills that you assign reach the tool
  when a new conversation starts on the server itself, not in a container.
- **Hand over.** You can continue a conversation of this tool in a new session of any
  tool: `olivares session handoff <session> --account <account>`. The new session gets
  a summary and the transcript. You can read and edit the summary first.
- **Account limits.** Olivares AI shows how much you have used of the limits of your
  account, such as the 5-hour and weekly limits of Claude Code and Codex. A limit that
  the tool does not report is shown as not reported, never as zero.

You can stop a session and continue it later if the installed version of the tool
can load a conversation. If it cannot, Olivares AI says so. It never starts an
empty conversation in its place.

Claude Code and Codex connect through their own protocols, and Claude Code also
asks Olivares AI through its hooks. The other tools use the Agent Client Protocol
(ACP).

Olivares AI Engineer manages the MCP servers that sessions use:

<img class="light:sl-hidden" src="/overview/11-integrations-dark.webp" alt="Extensions in Olivares AI Engineer: the MCP servers that sessions use, with the tools that run without approval and the tools that ask first.">
<img class="dark:sl-hidden" src="/overview/11-integrations-light.webp" alt="Extensions in Olivares AI Engineer: the MCP servers that sessions use, with the tools that run without approval and the tools that ask first.">

## Accounts and keys

A session runs on your own account of the tool, or on a key or a local model that
is saved in **Tools > Providers**. Sign in to a tool in **Tools > AI tools**, or with
`olivares tool login <tool>`.

<img class="light:sl-hidden" src="/overview/04-ai-tools-dark.webp" alt="AI tools: each installed tool with its version, and the accounts and keys it runs on.">
<img class="dark:sl-hidden" src="/overview/04-ai-tools-light.webp" alt="AI tools: each installed tool with its version, and the accounts and keys it runs on.">

| Tool | Your own account | A key, or a local model |
| --- | --- | --- |
| Claude Code | Claude | Anthropic |
| Antigravity | Google, Gemini Enterprise or Vertex AI | Gemini API |
| OpenCode | OpenCode (Zen, Go or the free models) or ChatGPT | Anthropic, OpenAI, xAI, OpenRouter, DeepSeek, Mistral, Moonshot, Z.ai, Ollama or a local server with an OpenAI-compatible API |
| Kimi Code | Kimi | Kimi Code, Anthropic or OpenAI-compatible |
| Codex | ChatGPT | OpenAI, OpenAI-compatible or Ollama |
| Grok Build | xAI | No |
| Qwen Code | No | OpenAI, OpenAI-compatible or Ollama |
| Mistral Vibe | No | Mistral or OpenAI-compatible |
| Cursor CLI | Cursor | No |
| Muse Code | Meta | No |
| GLM Agent | No | Z.ai, OpenAI-compatible or Anthropic-compatible |
| GitHub Copilot | GitHub | No |

- **No** means that Olivares AI has no sign-in for that tool, or gives it no key. A
  login that the tool already has in its folder on the server also works.
- GLM Agent can also use the key that `glm-acp-agent --setup` saved.
- Kimi Code, Qwen Code, GLM Agent and GitHub Copilot run on Node.js. Olivares AI
  installs it with the tool. On Alpine Linux, the `olivares` package installs it.

## Confinement depends on the connection

Every session runs in a network namespace of its own behind the session proxy, with a socket
filter, and so does a terminal opened in a folder. It reaches your organization's network and the
internet as this server would (over any protocol when the engine has `/dev/net/tun` and `pasta` or `slirp4netns`; HTTP and HTTPS through the session proxy only on a host or container without `/dev/net/tun`), and never this server's own loopback, its own
addresses or the cloud metadata service (169.254.169.254), except the endpoints its launch declares
(this server's inference gateway, a provider record or a registry on this server); it opens no Unix
socket. A server that cannot give a session this boundary does not start it. The table says which
provider or vendor hosts the session proxy declares for a session: there it checks the credential
and writes a key the server holds in place of the session's token. It is not a claim of complete
file system isolation. Container isolation is a separate option, with the container runtime's own
network.

| Tool | Provider-key session | Tool-account session |
| --- | --- | --- |
| Claude Code | Yes, bound endpoint | Yes, the vendor's documented hosts; a Remote Control session, and one whose inference goes through this server's gateway, declare no vendor host |
| Antigravity | Yes, Google's endpoint with server-held key | No declared hosts; its hosts are not measured |
| OpenCode | Yes, bound endpoint; inventory evidence only | Yes, recognized model provider's sign-in hosts |
| Kimi Code | Yes, bound endpoint | No declared hosts; its hosts are not measured |
| Codex | Yes, bound endpoint | Yes, the vendor's documented hosts |
| Grok Build | No provider-key binding | No declared hosts; its hosts are not measured |
| Qwen Code | Yes, bound endpoint | No declared hosts; its hosts are not measured |
| Mistral Vibe | Yes, bound endpoint | No declared hosts; its hosts are not measured |
| Cursor CLI | No provider-key binding | Yes, vendor-declared hosts; no signed-in turn measured behind the proxy yet |
| Muse Code | No provider-key binding | No declared hosts; its hosts are not measured |
| GLM Agent | Yes, bound endpoint | No declared hosts; its hosts are not measured |
| GitHub Copilot | No provider-key binding | No declared hosts; its hosts are not measured |

Provider-key sessions on all eight bound tools above pin the credential header (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, `Api-Key`, plus `?key=` query checks) to the session's token, and the proxy substitutes the server-held key only on the bound endpoint. OpenCode
refuses an account launch whose model does not identify supported provider hosts.
A session fetches dependencies and reaches git remotes on your organization's
network; publishing to the organization's forge with its credential goes through
the server-side publication path. A git worktree separates changes but shares
repository metadata; it is not a security sandbox.

## Local models and other tools

- **Ollama** runs models on the server and needs no key. Olivares AI installs it,
  starts it and downloads models: `olivares tool install ollama`,
  `olivares tool start ollama` and `olivares tool pull <model>`. Codex, OpenCode and
  Qwen Code can use it.
- **llama.cpp** and **vLLM** also run models on the server. You install them, and
  `olivares tool start llama-cpp --model <model>` or
  `olivares tool start vllm --model <model>` starts them. The model is a path on the
  server or a Hugging Face repository. OpenCode can use them.
- **OpenHands** has no session in Olivares AI. A connector reads its configuration for
  the inventory, which is in Olivares AI Engineer.
- Other AI tools have no session in Olivares AI.

To save a key or a local model, see [Add a provider](/how-to/add-a-provider/).

## Recipe: race several tools on one task

`olivares session race` gives one task to several tools. Each one works in its own
Git worktree, and all of them start from the same commit. You compare the results
and keep one. Each tool uses its own account or key, so three tools cost three runs.

1. Write the task in a file, and say how you want the result to be tested:

   ```sh
   cat > task.md <<'EOF'
   Fix the failing parser case. Reproduce it first, make the smallest fix, run the
   affected tests, and report the commands and the results. Do not commit or push.
   EOF
   ```

2. Sign in on the server with `olivares login`, and start the race. The folder is the
   top folder of a Git repository with at least one commit, and each tool is installed
   and signed in:

   ```sh
   olivares session race /path/to/project --tools claude,antigravity,opencode --prompt task.md
   ```

   The sessions are called `race-claude`, `race-antigravity` and `race-opencode`. To
   be asked before each change, add `--permission supervised`. With Docker Compose,
   write `docker compose exec -T olivares` before the command, and
   `--prompt - < task.md` in place of `--prompt task.md`.

3. Open the link that the command prints. The page **Compare sessions** shows the
   commits and the cost of each session. Under **Uncommitted changes and Git**, read
   what is not committed yet, and commit what you want to keep.

4. An administrator can then choose **Keep this one**. Olivares AI stops the sessions,
   merges that branch into the folder and deletes the other worktrees. If the folder
   has changed and Git cannot fast-forward it, nothing is merged or deleted.

If one tool does not start, the sessions that started stay, and the command prints
their link. To choose an account or a model for each tool, start each session with
`olivares session start <folder> --tool <tool> --worktree` and add `--account` or
`--model`.

## Recipe: review the result and open a pull request

This example continues with `race-claude`.

1. Read the changes in the session, under **Changes**. A comment on a line goes to the
   session. You can also ask for more from the command line:

   ```sh
   olivares session send race-claude "Handle empty input and run the parser test again."
   ```

2. For a second opinion, start another tool on the same branch with the permission
   **Read only**. It sees only what is committed. `olivares session show race-claude`
   prints the branch:

   ```sh
   olivares session start /path/to/project "Review the last commit: is it correct, and is it tested?" \
     --tool antigravity --name review-claude --worktree-from <branch> --permission read-only
   ```

3. Set where the folder publishes. You do this once: open the folder in **Files**,
   choose **Remote**, and enter the repository and a token that can push to it. For a
   shared folder, an administrator does this. The account of an AI tool gives no access
   to a repository.

4. When the session has finished its work, publish it:

   ```sh
   olivares session ship race-claude --title "Fix parser on empty input" \
     --body "Reproduces the failure on empty input, fixes it and passes the parser tests."
   ```

   The command commits what this session changed, with the name and the e-mail of your
   profile. It lists what it leaves out. Then the push waits for one approval, and the
   command ends with exit code 11. Approve it in **Rules > Approvals** and run the same
   command again: it pushes the branch and opens the pull request. It does not merge it.
   If an [approval policy](/how-to/cookbook/hitl-approvals/) covers the push, an
   administrator has to approve it.

5. After the merge, `olivares session rm race-claude` deletes the session, its worktree
   and its branch. To delete a result that you did not keep, add `--discard-worktree`.
