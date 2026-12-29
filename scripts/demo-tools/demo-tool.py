#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Offline stand-in for the AI tools of the demo estate, in the order the estate shows them: Claude Code,
Antigravity, OpenCode, Kimi Code, Codex, Grok Build, Qwen Code and Mistral Vibe.

build-demo-tools.py writes one self-contained executable per tool (this file with the tool
name and conversations.json embedded: a confined session child can read its own program and
nothing else). The harness points OLIVARES_SESSION_RUNTIME_<TOOL>_BIN at it, so the engine
launches it exactly as it launches the real tool and speaks the tool's own wire protocol:

  claude        stream-json over stdin and stdout
  antigravity   Agent Client Protocol v1 on stdio, as Google's antigravity-acp server (`--uid=`), with
                the mode, model and thought_level config options its session/new answers with
  opencode      `acp` Agent Client Protocol v1
  kimi-code     `kimi acp`, the ACP Registry's Kimi Code: Agent Client Protocol v1, its modes default,
                plan, auto and yolo (core/driverfacts)
  codex         `app-server` JSON-RPC (the frames driver_codex.go sends)
  grok          `grok agent --no-leader ... stdio`: Agent Client Protocol v1, authenticated with the
                login its home holds (cached_token, driver_grok.go)
  qwen-code     `qwen --acp --experimental-skills`, the ACP Registry's Qwen Code: its modes plan, default,
                auto-edit, auto and yolo, as measured on 0.28.4
  mistral-vibe  `vibe-acp`, the ACP Registry's Mistral Vibe: its modes ask, accept-edits and auto-approve,
                as measured on 3.1.1

Three more play the MCP servers of the estate (github-mcp-server, postgres-mcp, sentry-mcp): each answers
`initialize` and `tools/list` on stdio with the tools named in MCP_TOOLS, and runs none of them.

Grok Build is pinned like the first four (OLIVARES_SESSION_RUNTIME_GROK_BIN); the three ACP Registry agents
have no such variable, so the engine finds them as it finds a real install outside its managed tools: their
program names (kimi, qwen, vibe-acp) on its PATH. DeepSeek has no tool of its own: the estate runs it as
OpenCode on a DeepSeek key, the route the engine offers (driver_opencode.go).

Answers come from conversations.json, matched on the exact prompt text, so every finished
conversation in a capture is a recorded transcript and no vendor, account or network is used.
The status commands the engine runs answer as the real tool prints them: Claude and Codex are
signed in, OpenCode holds an Anthropic API key rather than an OpenAI login. A tool never reads,
writes or prints a credential.
"""
import hashlib
import json
import os
import sys
import time
import uuid

HERE = os.path.dirname(os.path.realpath(__file__))
# The observed session cmd/olivares/seed/seed.go creates. Every Claude Code session gets an id of its own, as the
# real tool gives one; a run launched with DEMO_SESSION_LIVE=1 announces this id instead and is joined to that row.
# Only scripts/seed-demo-work.py asks for it, as the administrator: env_allow forwards the engine's value only to a
# launch by someone who administers the tenant (modules/sessions/child_env.go refuseEnvAllowFor), so a member's
# session can never be joined to the observed one. scripts/test-demo-agent.sh fails when this, the engine seed and
# DEMO_LIVE_SESSION in seed-demo-work.py disagree.
LIVE_SESSION = "sess-coder-7a3f"
VERSIONS = {"claude": "2.1.0 (Claude Code)", "codex": "codex-cli 0.153.4",
            "opencode": "1.18.30", "antigravity": "1.5.0", "grok": "1.0.46",
            "kimi-code": "2.7.3", "qwen-code": "0.28.4", "mistral-vibe": "3.1.1"}
# The program each tool is launched as: its file name in the built directory (build-demo-tools.py). The three ACP
# Registry agents carry the registry's program name, which is what the engine looks up on its PATH.
PROGRAMS = {"claude": "claude", "antigravity": "antigravity", "opencode": "opencode", "kimi-code": "kimi",
            "codex": "codex", "grok": "grok", "qwen-code": "qwen", "mistral-vibe": "vibe-acp"}
# The MCP servers of the estate (seed-demo-dataset.py MCP_SERVERS) and their tools: (name, what it does, only reads).
MCP_TOOLS = {
    "github-mcp-server": (
        ("get_file_contents", "Read a file of a repository.", True),
        ("list_pull_requests", "List the pull requests of a repository.", True),
        ("search_code", "Search the code of the organization.", True),
        ("create_pull_request", "Open a pull request.", False),
        ("add_issue_comment", "Comment on an issue.", False)),
    "postgres-mcp": (
        ("list_schemas", "List the schemas of the database.", True),
        ("get_object_details", "Describe a table or a view.", True),
        ("execute_sql", "Run a read-only query.", True),
        ("explain_query", "Show the plan of a query.", True)),
    "sentry-mcp": (
        ("find_issues", "List the issues of a project.", True),
        ("get_issue_details", "Read an issue and its last event.", True),
        ("update_issue", "Assign, resolve or ignore an issue.", False)),
}


def load_turns(tool):
    embedded = globals().get("EMBEDDED_CONVERSATIONS")
    if embedded is not None:
        sessions = embedded["sessions"]
    else:
        with open(os.path.join(HERE, "conversations.json"), encoding="utf8") as fh:
            sessions = json.load(fh)["sessions"]
    return {t["prompt"].strip(): t for s in sessions if s["tool"] == tool for t in s["turns"]}


def offered_models(tool):
    """The models the recorded sessions of this tool use: what the tool advertises as selectable."""
    embedded = globals().get("EMBEDDED_CONVERSATIONS")
    if embedded is None:
        with open(os.path.join(HERE, "conversations.json"), encoding="utf8") as fh:
            embedded = json.load(fh)
    seen = []
    for s in embedded["sessions"]:
        model = s["model"]
        if s["tool"] == tool and model not in seen:
            seen.append(model)
    return seen


def allowed_models(tool, models):
    """The models left by the launch's configuration. OpenCode offers those of `enabled_providers` alone, and the
    engine waits for that before it starts a session on a provider key (driver_opencode.go awaitLaunchConfiguration)."""
    if tool != "opencode":
        return models
    config = json.loads(os.environ.get("OPENCODE_CONFIG_CONTENT") or "{}")
    providers = config.get("enabled_providers")
    return [m for m in models if m.split("/")[0] in providers] if providers else models


def lookup(turns, prompt):
    turn = turns.get(prompt.strip())
    if turn:
        return turn
    # A prompt nobody recorded is a mistake in the dataset. Answering it would publish an invented reply and
    # look finished, so the tool fails: the run ends failed and the seeder names the session.
    sys.stderr.write("demo tool: no recorded answer for this prompt: %r\n" % prompt.strip()[:80])
    sys.exit(3)


def emit(obj):
    sys.stdout.write(json.dumps(obj, separators=(",", ":")) + "\n")
    sys.stdout.flush()


def lines():
    for line in sys.stdin:
        line = line.strip()
        if line:
            try:
                yield json.loads(line)
            except ValueError:
                sys.stderr.write("demo tool: input is not JSON: %r\n" % line[:80])
                sys.exit(4)


def text_blocks(blocks):
    return " ".join(b.get("text", "") for b in blocks or [] if isinstance(b, dict)).strip()


def pause(seconds=0.05):
    time.sleep(seconds)


def plan_share(home_var):
    """The percent of the week this account has used: steady per account (the profile key names the
    home's parent folder) and per tool (two tools' default sign-ins share a folder name, and the status bar
    showed both at one copied share), so each account in a capture shows its own. The 5-hour window is half."""
    account = os.path.basename(os.path.dirname(os.environ.get(home_var, "").rstrip("/"))) or "default"
    weekly = 10 + int(hashlib.sha256(f"{home_var}:{account}".encode()).hexdigest()[:4], 16) % 70
    return {"five_hour": (weekly // 2, time.time() + 2 * 3600), "weekly": (weekly, time.time() + 3 * 86400)}


def rfc3339(seconds):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(seconds))


# Claude Code keeps each conversation on disk under its configuration home: projects/<project>/<session id>.jsonl,
# and each subagent's under projects/<project>/<session id>/subagents/agent-<id>.jsonl beside its launch record
# (agent-<id>.meta.json: the call that started it, its parent agent and its depth). The engine reads a session's
# agents and their lineage from those files (modules/sessions/session_activity.go), so the stand-in keeps the same
# records for the recorded conversation. A failure to write is said on stderr and never stops the tool.
class ClaudeTranscript:
    def __init__(self, sid):
        self.base = None
        home = os.environ.get("CLAUDE_CONFIG_DIR", "")
        if not home:
            return
        project = "".join(c if c.isalnum() else "-" for c in os.getcwd())
        try:
            self.base = os.path.join(home, "projects", project)
            os.makedirs(os.path.join(self.base, sid, "subagents"), mode=0o700, exist_ok=True)
            self.main = os.path.join(self.base, sid + ".jsonl")
            self.agents = os.path.join(self.base, sid, "subagents")
        except OSError as e:
            sys.stderr.write("demo tool: transcript not kept: %s\n" % e)
            self.base = None

    def write(self, agent, rec):
        if self.base is None:
            return
        rec = dict(rec)
        rec["timestamp"] = time.strftime("%Y-%m-%dT%H:%M:%S.000Z", time.gmtime())
        rec["isSidechain"] = agent is not None
        if agent is not None:
            rec["agentId"] = agent
        path = self.main if agent is None else os.path.join(self.agents, "agent-%s.jsonl" % agent)
        try:
            with open(path, "a", encoding="utf8") as fh:
                fh.write(json.dumps(rec, separators=(",", ":")) + "\n")
        except OSError as e:
            sys.stderr.write("demo tool: transcript line not kept: %s\n" % e)

    def meta(self, agent, meta):
        if self.base is None:
            return
        try:
            with open(os.path.join(self.agents, "agent-%s.meta.json" % agent), "w", encoding="utf8") as fh:
                json.dump(meta, fh)
        except OSError as e:
            sys.stderr.write("demo tool: agent meta not kept: %s\n" % e)


# ---------------------------------------------------------------- Claude Code: stream-json
def claude(args):
    if args[:2] == ["auth", "status"]:
        print(json.dumps({"loggedIn": True, "authMethod": "claude.ai", "subscriptionType": "team"}))
        return
    model = args[args.index("--model") + 1] if "--model" in args and args.index("--model") + 1 < len(args) else "claude-sonnet-5-5"
    sid = LIVE_SESSION if os.environ.get("DEMO_SESSION_LIVE") == "1" else "sess-%s" % uuid.uuid4().hex[:12]
    if "--resume" in args and args.index("--resume") + 1 < len(args):
        sid = args[args.index("--resume") + 1]
    turns = load_turns("claude")
    disk = ClaudeTranscript(sid)
    emit({"type": "system", "subtype": "init", "session_id": sid, "cwd": os.getcwd(), "model": model,
          "tools": ["Read", "Grep", "Bash", "Edit", "TodoWrite", "Task"], "permissionMode": "default"})
    totals = {"in": 0, "out": 0, "cache": 0, "cost": 0.0}
    calls = 0
    replay = "--replay-user-messages" in args  # the person's message comes back on stdout, as the engine asks
    frames, waiting, prompt_hooks = lines(), [], []

    def ask_prompt_hooks():
        """Ask the hooks the engine registered for a person's message, and keep what else comes meanwhile."""
        for callback in prompt_hooks:
            ask = str(uuid.uuid4())
            emit({"type": "control_request", "request_id": ask, "request": {
                "subtype": "hook_callback", "callback_id": callback,
                "input": {"session_id": sid, "cwd": os.getcwd(), "hook_event_name": "UserPromptSubmit"}}})
            for frame in frames:
                if frame.get("type") == "control_response" and (frame.get("response") or {}).get("request_id") == ask:
                    break
                waiting.append(frame)
            else:
                sys.exit(0)  # the engine closed the session without an answer

    while (msg := waiting.pop(0) if waiting else next(frames, None)) is not None:
        if msg.get("type") == "control_request" and (msg.get("request") or {}).get("subtype") == "get_usage":
            share = plan_share("CLAUDE_CONFIG_DIR")
            emit({"type": "control_response", "response": {
                "subtype": "success", "request_id": msg.get("request_id"), "response": {
                    "subscription_type": "team", "rate_limits_available": True, "rate_limits": {"limits": [
                        {"kind": "session", "percent": share["five_hour"][0], "resets_at": rfc3339(share["five_hour"][1])},
                        {"kind": "weekly_all", "percent": share["weekly"][0], "resets_at": rfc3339(share["weekly"][1])}]}}}})
            continue
        if msg.get("type") == "control_request" and (msg.get("request") or {}).get("subtype") == "initialize":
            for matcher in (msg["request"].get("hooks") or {}).get("UserPromptSubmit") or []:
                prompt_hooks.extend(matcher["hookCallbackIds"])
            emit({"type": "control_response", "response": {
                "subtype": "success", "request_id": msg.get("request_id"), "response": {"commands": [], "agents": []}}})
            continue
        if msg.get("type") != "user":
            continue
        content = (msg.get("message") or {}).get("content")
        prompt = content if isinstance(content, str) else text_blocks(content)
        turn = lookup(turns, prompt)
        ask_prompt_hooks()
        if replay:
            emit({"type": "user", "message": msg.get("message"), "session_id": sid, "parent_tool_use_id": None,
                  "uuid": str(uuid.uuid4()), "isReplay": True})
        n = 0
        disk.write(None, {"type": "user", "message": {"role": "user", "content": prompt}})

        def play(steps, parent=None, agent=None, depth=0):
            # A step says something (with the thought before it, when it has one) or calls a tool. A
            # tool that hands work to a subagent (Task) plays the subagent's own steps under its call
            # id, as Claude Code marks them (parent_tool_use_id), before the call's answer.
            nonlocal calls, n
            for step in steps:
                n += 1
                if "say" in step:
                    if step.get("think"):
                        emit({"type": "assistant", "session_id": sid, "parent_tool_use_id": parent, "message": {
                            "role": "assistant", "model": model,
                            "content": [{"type": "thinking", "thinking": step["think"], "signature": ""}]}})
                    emit({"type": "assistant", "session_id": sid, "parent_tool_use_id": parent, "message": {
                        "role": "assistant", "model": model, "content": [{"type": "text", "text": step["say"]}]}})
                    disk.write(agent, {"type": "assistant", "message": {
                        "role": "assistant", "model": model, "content": [{"type": "text", "text": step["say"]}],
                        "usage": {"input_tokens": 1200 + 900 * n, "output_tokens": 160}}})
                else:
                    call = step["tool"]
                    calls += 1  # a call id is unique in the session, as Claude Code's are
                    tid = "toolu_%s_%d" % (sid[-6:], calls)
                    emit({"type": "assistant", "session_id": sid, "parent_tool_use_id": parent, "message": {
                        "role": "assistant", "model": model, "content": [
                            {"type": "tool_use", "id": tid, "name": call["name"], "input": call["input"]}]}})
                    disk.write(agent, {"type": "assistant", "message": {
                        "role": "assistant", "model": model, "content": [
                            {"type": "tool_use", "id": tid, "name": call["name"], "input": call["input"]}],
                        "usage": {"input_tokens": 1200 + 900 * n, "output_tokens": 80}}})
                    result = None
                    if call.get("subagent"):
                        child = "a%s%d" % (sid[-6:], calls)
                        disk.meta(child, {"agentType": call["input"].get("subagent_type", "general-purpose"),
                                          "description": call["input"].get("description", ""), "toolUseId": tid,
                                          "spawnDepth": depth + 1, "requestShape": "foreground",
                                          **({"parentAgentId": agent} if agent else {})})
                        disk.write(child, {"type": "user", "message": {
                            "role": "user", "content": call["input"].get("prompt") or call["input"].get("description", "")}})
                        started = time.time()
                        before = calls
                        play(call["subagent"], tid, child, depth + 1)
                        result = {"status": "completed", "agentId": child,
                                  "content": [{"type": "text", "text": call["output"]}],
                                  "resolvedModel": model, "totalTokens": 4200 * len(call["subagent"]),
                                  "totalDurationMs": int((time.time() - started) * 1000) + 6000 * len(call["subagent"]),
                                  "totalToolUseCount": calls - before}
                    emit({"type": "user", "session_id": sid, "parent_tool_use_id": parent, "message": {
                        "role": "user", "content": [
                            {"type": "tool_result", "tool_use_id": tid, "content": call["output"]}]}})
                    rec = {"type": "user", "message": {"role": "user", "content": [
                        {"type": "tool_result", "tool_use_id": tid, "content": call["output"]}]}}
                    if result is not None:
                        rec["toolUseResult"] = result
                    disk.write(agent, rec)
                pause()

        play(turn["steps"])
        usage = turn.get("usage", {})
        totals["in"] += usage.get("input", 0)
        totals["out"] += usage.get("output", 0)
        totals["cache"] += usage.get("cache_read", 0)
        totals["cost"] += usage.get("cost_usd", 0.0)
        if turn.get("hold"):
            continue  # no result frame: the turn stays in flight and the run stays live
        last = [s["say"] for s in turn["steps"] if "say" in s][-1:]
        emit({"type": "result", "subtype": "success", "session_id": sid, "is_error": False,
              "result": last[0] if last else "", "duration_ms": 1800 * n, "model": model,
              "total_cost_usd": round(totals["cost"], 6),
              "usage": {"input_tokens": totals["in"], "output_tokens": totals["out"],
                        "cache_read_input_tokens": totals["cache"]},
              "modelUsage": {model: {"inputTokens": totals["in"], "outputTokens": totals["out"],
                                     "cacheReadInputTokens": totals["cache"], "costUSD": round(totals["cost"], 6)}}})
        if turn.get("final"):
            return


# ---------------------------------------------------------------- Codex: app-server JSON-RPC
def codex(args):
    if args[:2] == ["login", "status"]:
        print("Logged in using ChatGPT", file=sys.stderr)
        return
    if "app-server" not in args:
        return
    turns = load_turns("codex")
    default_model = offered_models("codex")[0]
    thread, turn_no, usage_total = "thr_%s" % uuid.uuid4().hex[:12], 0, {"in": 0, "cached": 0, "out": 0}
    frames = lines()
    for frame in frames:
        method, rid, params = frame.get("method"), frame.get("id"), frame.get("params") or {}
        if method is None or rid is None:
            continue  # `initialized` notification or a reply to a request of ours
        if method == "initialize":
            emit({"id": rid, "result": {"userAgent": "demo_codex/0.153.4", "codexHome": os.environ.get("CODEX_HOME", ""),
                                        "platformFamily": "unix", "platformOs": "linux"}})
        elif method == "account/read":
            emit({"id": rid, "result": {"account": {"type": "chatgpt", "email": None, "planType": "pro"},
                                        "requiresOpenaiAuth": False}})
        elif method == "account/rateLimits/read":
            share = plan_share("CODEX_HOME")
            emit({"id": rid, "result": {"rateLimits": {
                "primary": {"usedPercent": share["five_hour"][0], "windowDurationMins": 300,
                            "resetsAt": int(share["five_hour"][1])},
                "secondary": {"usedPercent": share["weekly"][0], "windowDurationMins": 7 * 24 * 60,
                              "resetsAt": int(share["weekly"][1])}}}})
        elif method in ("thread/start", "thread/resume"):
            # A bound session is told which provider to use (`olivares_record` for a managed
            # injection) and the engine refuses input unless the thread confirms it.
            provider = params.get("modelProvider") or "openai"
            emit({"id": rid, "result": {
                "thread": {"id": thread, "parentThreadId": None, "agentRole": None, "model": default_model,
                           "cliVersion": "0.153.4", "modelProvider": provider},
                "model": params.get("model") or default_model, "modelProvider": provider,
                "cwd": os.getcwd(), "approvalPolicy": "untrusted",
                "sandbox": {"type": "readOnly", "networkAccess": False}, "approvalsReviewer": "user"}})
        elif method == "turn/start":
            turn_no += 1
            tid = "turn-%d" % turn_no
            prompt = text_blocks(params.get("input"))
            turn = lookup(turns, prompt)
            emit({"id": rid, "result": {"turn": {"id": tid, "status": "inProgress", "items": []}}})
            for i, step in enumerate(turn["steps"], 1):
                if step.get("think"):
                    # Codex's reasoning summary, an item of its own before the message it led to.
                    emit({"method": "item/completed", "params": {"threadId": thread, "turnId": tid, "item": {
                        "type": "reasoning", "id": "rs_%d_%d" % (turn_no, i), "summary": [step["think"]],
                        "content": []}}})
                if "say" in step:
                    item = {"type": "agentMessage", "id": "msg_%d_%d" % (turn_no, i), "text": step["say"]}
                else:
                    call = step["tool"]
                    item = {"type": "commandExecution", "id": "cmd_%d_%d" % (turn_no, i), "command": call["command"],
                            "aggregatedOutput": call["output"], "status": "completed", "exitCode": 0}
                emit({"method": "item/completed", "params": {"threadId": thread, "turnId": tid, "item": item}})
                pause()
            usage = turn.get("usage", {})
            usage_total["in"] += usage.get("input", 0)
            usage_total["cached"] += usage.get("cache_read", 0)
            usage_total["out"] += usage.get("output", 0)
            if turn.get("ask"):
                ask_turn(frames, thread, tid, turn["ask"])
            if turn.get("hold"):
                continue  # no tokenUsage or turn/completed: the run stays live

            def breakdown(t):
                return {"inputTokens": t["in"], "cachedInputTokens": t["cached"], "cacheWriteInputTokens": 0,
                        "outputTokens": t["out"], "reasoningOutputTokens": 0, "totalTokens": t["in"] + t["out"]}
            emit({"method": "thread/tokenUsage/updated", "params": {
                "threadId": thread, "turnId": tid, "tokenUsage": {
                    "total": breakdown(usage_total), "last": breakdown({"in": 1, "cached": 0, "out": 1}),
                    "modelContextWindow": 400000}}})
            emit({"method": "turn/completed", "params": {
                "threadId": thread, "turn": {"id": tid, "status": "completed", "items": []}}})
            if turn.get("final"):
                return
        elif method == "turn/interrupt":
            emit({"id": rid, "result": {}})
        elif method == "thread/unsubscribe":
            emit({"id": rid, "result": {"status": "unsubscribed"}})
        else:
            emit({"id": rid, "error": {"code": -32601, "message": "not implemented: %s" % method}})


def ask_turn(frames, thread, tid, ask):
    """Ask the engine once to approve a command, as Codex does for one outside its sandbox, and wait for
    the person's answer (or the engine's refusal when nobody answers in time). An interrupt ends the wait."""
    ask_id, item = "ask-%s" % tid, "cmd_%s_ask" % tid
    emit({"id": ask_id, "method": "item/commandExecution/requestApproval", "params": {
        "threadId": thread, "turnId": tid, "itemId": item, "command": ask["command"], "cwd": os.getcwd()}})
    decision = None
    for frame in frames:
        if frame.get("method") == "turn/interrupt" and frame.get("id") is not None:
            emit({"id": frame["id"], "result": {}})
            return
        if frame.get("id") == ask_id and frame.get("method") is None:
            decision = (frame.get("result") or {}).get("decision")
            break
    accepted = decision in ("accept", "acceptForSession")
    emit({"method": "item/completed", "params": {"threadId": thread, "turnId": tid, "item": {
        "type": "commandExecution", "id": item, "command": ask["command"],
        "aggregatedOutput": ask["output"] if accepted else "", "status": "completed" if accepted else "declined",
        "exitCode": 0 if accepted else None}}})


# ---------------------------------------------------------------- the ACP tools: Agent Client Protocol v1
# OpenCode, Antigravity, Grok Build and the ACP Registry's Kimi Code, Qwen Code and Mistral Vibe. The embedded
# header names the tool id the engine stores, so the kind is the tool.
EFFORTS = ("low", "medium", "high")
# What each server's initialize names itself (the registry agents as measured: Kimi Code 2.7.3 and Qwen Code 0.28.4
# in modules/sessions/testdata/acp-registry-agents-2026-11-24.json, Mistral Vibe's ACP server by its program).
AGENT_NAMES = {"opencode": "OpenCode", "antigravity": "antigravity-acp", "grok": "grok",
               "kimi-code": "Kimi Code CLI", "qwen-code": "qwen-code", "mistral-vibe": "vibe-acp"}
# The sign-in methods each server's initialize offers. antigravity-acp offers its Google sign-ins and the Gemini
# API key; a session on the organization's Google key is authenticated with the key's method
# (core/driverfacts/facts.go KeyAuthMethod, modules/sessions/driver_acp.go). Grok Build offers its cached login,
# an xAI key and its browser sign-in, and the engine authenticates an account-home session with the cached login
# (driver_grok.go). Kimi Code and Qwen Code offer the methods measured on their registry builds; the engine sends
# them no authenticate, since a registry agent reads the login its home holds. Mistral Vibe offers its browser
# sign-in only while no key is configured, so a home that holds its login offers none. OpenCode offers none.
AUTH_METHODS = {
    "opencode": [],
    "antigravity": [{"id": "oauth-personal", "name": "Google account"},
                    {"id": "oauth-business", "name": "Gemini Enterprise"},
                    {"id": "agent-platform", "name": "Vertex AI"},
                    {"id": "gemini-api-key", "name": "Gemini API key"}],
    "grok": [{"id": "cached_token", "name": "Cached login"},
             {"id": "xai.api_key", "name": "xAI API key"},
             {"id": "grok.com", "name": "Sign in with Grok"}],
    "kimi-code": [{"id": "login", "name": "Login with Kimi account", "type": "terminal",
                   "description": "Open the device-code login flow in a terminal."}],
    "qwen-code": [{"id": "openai", "name": "Use OpenAI API key",
                   "description": "Requires setting the `OPENAI_API_KEY` environment variable"}],
    "mistral-vibe": [],
}
# The approval modes each registry agent's session/new answers with (availableModes), its own default first. The
# engine selects the ask mode core/driverfacts names for it (default, default and ask) with session/set_mode.
SESSION_MODES = {
    "kimi-code": ("default", ("default", "plan", "auto", "yolo")),
    "qwen-code": ("auto", ("plan", "default", "auto-edit", "auto", "yolo")),
    "mistral-vibe": ("accept-edits", ("ask", "accept-edits", "auto-approve")),
}
# The ACP servers that answer session/new with a model option, and those that also offer an effort option. For a row
# of core/driverfacts/facts.go these are its CarriesModel and CarriesEffort: the engine sets what the row says the
# agent carries, and refuses the launch when the agent offers none to choose from (acp_settings.go applyACPSettings).
# Qwen Code 0.28.4 offers its model as measured (modules/sessions/testdata/acp-registry-agents-2026-11-24.json); Kimi
# Code and Mistral Vibe keep theirs in their own home. OpenCode is not a registry row: driver_opencode.go sets both.
# Grok Build takes its model on its argv (--model, --reasoning-effort), so it offers neither.
MODEL_OPTION = ("opencode", "antigravity", "qwen-code")
EFFORT_OPTION = ("opencode", "antigravity")


def acp(kind, args):
    turns = load_turns(kind)
    models = allowed_models(kind, offered_models(kind))
    if not models:
        sys.stderr.write("demo tool: no recorded session uses a model that this launch allows\n")
        sys.exit(3)
    current = {"model": models[0], "effort": "high" if kind == "antigravity" else "medium",
               "mode": SESSION_MODES[kind][0] if kind in SESSION_MODES else "default"}
    sid = "ses_%s" % uuid.uuid4().hex[:14]

    def update(body):
        emit({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": body}})

    # OpenCode names its effort option `effort`; antigravity-acp answers session/new with the mode,
    # model and thought_level options and takes each through session/set_config_option.
    effort_id = "thought_level" if kind == "antigravity" else "effort"

    def config_options():
        options = []
        if kind in MODEL_OPTION:
            options.append({"id": "model", "name": "Model", "type": "select", "category": "model",
                            "currentValue": current["model"],
                            "options": [{"value": m, "name": m} for m in models]})
        if kind in EFFORT_OPTION:
            options.append({"id": effort_id, "name": "Effort", "type": "select", "category": "thought_level",
                            "currentValue": current["effort"],
                            "options": [{"value": v, "name": v.capitalize()} for v in EFFORTS]})
        if kind == "antigravity":
            options.insert(0, {"id": "mode", "name": "Mode", "type": "select", "category": "mode",
                               "currentValue": current["mode"], "options": [{"value": "default", "name": "Default"}]})
        return options

    for frame in lines():
        method, rid, params = frame.get("method"), frame.get("id"), frame.get("params") or {}
        if method is None or rid is None:
            continue

        def reply(result):
            emit({"jsonrpc": "2.0", "id": rid, "result": result})
        if method == "initialize":
            reply({"protocolVersion": 1, "authMethods": AUTH_METHODS[kind],
                   "agentInfo": {"name": AGENT_NAMES[kind], "version": VERSIONS[kind]},
                   "agentCapabilities": {"loadSession": True, "mcpCapabilities": {"http": True},
                                         "sessionCapabilities": {"list": {}, "close": {}, "resume": {}}}})
        elif method == "authenticate" and any(m["id"] == params.get("methodId") for m in AUTH_METHODS[kind]):
            # The key itself is the engine's to hand over (the session token in the environment): the
            # stand-in reads no credential and answers the method it offered.
            reply({})
        elif method == "session/new":
            answer = {"sessionId": sid, "configOptions": config_options()}
            if kind in SESSION_MODES:
                answer["modes"] = {"currentModeId": current["mode"],
                                   "availableModes": [{"id": m, "name": m.replace("-", " ").capitalize()}
                                                      for m in SESSION_MODES[kind][1]]}
            reply(answer)
        elif method == "session/set_mode" and kind in SESSION_MODES and params.get("modeId") in SESSION_MODES[kind][1]:
            current["mode"] = params["modeId"]
            reply({})
        elif method == "session/set_config_option":
            value = params.get("value")
            if params.get("configId") == "model" and kind in MODEL_OPTION and value in models:
                current["model"] = value
            if params.get("configId") == effort_id and kind in EFFORT_OPTION and value in EFFORTS:
                current["effort"] = value
            if params.get("configId") == "mode" and kind == "antigravity" and value == "default":
                current["mode"] = value
            reply({"configOptions": config_options()})
        elif method == "session/prompt":
            prompt = text_blocks(params.get("prompt"))
            turn = lookup(turns, prompt)
            msg = "msg_%s" % uuid.uuid4().hex[:8]
            for i, step in enumerate(turn["steps"], 1):
                if step.get("think"):
                    update({"sessionUpdate": "agent_thought_chunk",
                            "content": {"type": "text", "text": step["think"]}})
                if "say" in step:
                    update({"sessionUpdate": "agent_message_chunk", "messageId": msg + str(i),
                            "content": {"type": "text", "text": step["say"]}})
                else:
                    call = step["tool"]
                    cid = "call_%s_%d" % (msg[4:], i)  # unique in the session, not only in the turn
                    update({"sessionUpdate": "tool_call", "toolCallId": cid, "title": call["name"],
                            "kind": "execute", "status": "in_progress", "rawInput": {"command": call["command"]}})
                    update({"sessionUpdate": "tool_call_update", "toolCallId": cid, "status": "completed",
                            "content": [{"type": "content", "content": {"type": "text", "text": call["output"]}}]})
                pause()
            if turn.get("hold"):
                continue  # no stopReason: the turn stays in flight and the run stays live
            reply({"stopReason": "end_turn"})
            if turn.get("final"):
                return
        elif method == "session/close":
            reply({})
            return
        else:
            emit({"jsonrpc": "2.0", "id": rid, "error": {"code": -32601, "message": "not implemented: %s" % method}})


def mcp(server):
    """An MCP server on stdio that lists its tools. The engine asks nothing more to test it."""
    for msg in lines():
        if "id" not in msg:
            continue
        method, params, answer = msg.get("method"), msg.get("params") or {}, None
        if method == "initialize":
            answer = {"protocolVersion": params.get("protocolVersion"), "capabilities": {"tools": {}},
                      "serverInfo": {"name": server, "version": "1.0.0"}}
        elif method == "tools/list":
            answer = {"tools": [
                {"name": name, "description": text, "inputSchema": {"type": "object"},
                 "annotations": {"readOnlyHint": reads}} for name, text, reads in MCP_TOOLS[server]]}
        elif method == "ping":
            answer = {}
        if answer is None:
            emit({"jsonrpc": "2.0", "id": msg["id"],
                  "error": {"code": -32601, "message": "not implemented: %s" % method}})
        else:
            emit({"jsonrpc": "2.0", "id": msg["id"], "result": answer})


def main():
    kind, args = sys.argv[1], sys.argv[2:]
    if args and args[0] in ("--version", "-v", "version"):
        print(VERSIONS.get(kind, "1.0.0"))
        return 0
    if kind == "claude":
        claude(args)
    elif kind == "codex":
        codex(args)
    elif kind == "opencode":
        if args[:2] == ["auth", "list"]:
            print("┌  Credentials\n│\n●  Anthropic api\n│\n└  1 credentials")
            return 0
        if args and args[0] == "acp":
            acp(kind, args)
    elif kind == "antigravity":
        acp(kind, args)  # agy_acp_server.par is an ACP server on stdio whatever its arguments
    elif kind == "grok":
        if args[:1] == ["agent"] and args[-1:] == ["stdio"]:
            acp(kind, args)  # the owned, non-leader stdio agent: the only form the engine launches
    elif kind in MCP_TOOLS:
        mcp(kind)
    elif kind in SESSION_MODES:
        acp(kind, args)  # the registry's command and arguments: an ACP server on stdio
    return 0


if __name__ == "__main__":
    sys.exit(main())
