#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""A zero-network Claude stand-in that speaks stream-json.

Selected only by OLIVARES_SESSION_RUNTIME_CLAUDE_BIN for the conversation live
spec. On each stdin line it emits an assistant message, a tool call, a tool
result and a result footer — the four shapes the conversation view must render —
and the same bookkeeping the released Claude Code streams around a turn: two
thinking_tokens counters before the first reply, a markdown reply after the tool
result and an allowed rate_limit_event before the footer.

It also answers Claude Code's `initialize` control request with a command catalog, as
the real tool does for the console's "/" menu, and pushes system/commands_changed when
the catalog file (.fixture-commands.json in the session folder, a JSON object
{"commands": [...], "agents": [...]}) changes. The shapes are the ones measured on Claude Code 2.1.296.
The first of these requests registers the engine's hooks and the session's start waits for
its answer. The hooks registered for a person's message are asked before each turn.

When the session folder holds a file named .fixture-echo-user, each turn also echoes the
person's message as a user record, as Claude Code does with --replay-user-messages
(the message navigator reaches the row of a message the tool has taken).
If that file contains a transcript path, new user records are appended there too.

When a file named .fixture-live sits beside the driver, every turn runs as Claude Code runs
one under --include-partial-messages and --replay-user-messages, over a few seconds: the
person's message comes back as a user record, a thought and then the reply arrive as
stream_event deltas before each whole block, and a Bash call goes through the PreToolUse
hook command of the --settings document the engine wrote (Supervised then waits for the
person's decision), runs, and is followed by a streamed answer. The session views measure
streaming and approvals on it. FIXTURE_LIVE_PACE (seconds between deltas, default 0.06)
sets the pace.

It reports the model it was launched with (`--model`, else fixture-claude) on its init
and replies; like Claude Code, its result footer names none. When the session folder holds a file named .fixture-model, the turns
after it run on the model that file names, with no other word of it: the change of model
in mid-session the console must tell.
"""
from __future__ import annotations

import json
import os
import subprocess
import sys
import threading
import time
import uuid

SIGNED_IN = os.path.exists(os.path.join(os.path.dirname(os.path.realpath(__file__)), '.fixture-signed-in'))
LIVE = os.path.exists(os.path.join(os.path.dirname(os.path.realpath(__file__)), '.fixture-live'))

if '--version' in sys.argv:
    print('2.1.296 (Claude Code)')
    sys.exit(0)
if sys.argv[1:3] == ['auth', 'status']:
    print(json.dumps({'loggedIn': SIGNED_IN, 'authMethod': 'claude.ai' if SIGNED_IN else 'none'}))
    sys.exit(0)


def _session_id() -> str:
    """Like Claude Code: a resumed session keeps its id, a new one gets an id of its own.

    The process id is no id here: a confined session runs in a private view of processes,
    where every driver can have the same pid, and the engine then (rightly) refuses to link a
    second session to an id that already names the first one: the launch never gets its live
    row.
    """
    args = sys.argv[1:]
    if '--resume' in args and args.index('--resume') + 1 < len(args):
        return args[args.index('--resume') + 1]
    return f"sess-conversation-fixture-{uuid.uuid4()}"


SID = _session_id()
CWD = os.getcwd()


_OUT = threading.Lock()


def emit(obj: dict[str, object]) -> None:
    with _OUT:
        sys.stdout.write(json.dumps(obj, separators=(",", ":")) + "\n")
        sys.stdout.flush()


ECHO_USER_FILE = os.path.join(CWD, ".fixture-echo-user")
MODEL_FILE = os.path.join(CWD, ".fixture-model")
_ARGS = sys.argv[1:]
LAUNCH_MODEL = _ARGS[_ARGS.index("--model") + 1] if "--model" in _ARGS[:-1] else "fixture-claude"
# Like Claude Code, its init reports the permission mode it was launched with.
LAUNCH_PERMISSION = _ARGS[_ARGS.index("--permission-mode") + 1] if "--permission-mode" in _ARGS[:-1] else "default"


def turn_model() -> str:
    try:
        with open(MODEL_FILE, encoding="utf-8") as handle:
            return handle.read().strip() or LAUNCH_MODEL
    except OSError:
        return LAUNCH_MODEL

# Like the real tool, the catalog comes from the session's own folder.
CATALOG_FILE = os.environ.get("FIXTURE_COMMANDS_FILE") or os.path.join(CWD, ".fixture-commands.json")
DEFAULT_CATALOG = {
    "commands": [
        {"name": "compact", "description": "Free up context by summarizing the conversation so far",
         "argumentHint": "<optional custom summarization instructions>", "builtin": True},
        {"name": "model", "description": "Set the AI model for Claude Code", "argumentHint": "<model>", "builtin": True},
    ],
    "agents": [],
}


def catalog() -> dict[str, object]:
    if CATALOG_FILE:
        try:
            with open(CATALOG_FILE, encoding="utf-8") as handle:
                return json.load(handle)
        except (OSError, ValueError):
            pass
    return DEFAULT_CATALOG


def watch_catalog() -> None:
    """Tell the engine when the catalog changed, as Claude Code does for a watched folder."""
    if not CATALOG_FILE:
        return
    seen = None
    while True:
        try:
            stamp = os.stat(CATALOG_FILE).st_mtime_ns
        except OSError:
            stamp = 0  # no file yet: its creation is a change too
        if seen is not None and stamp != seen:
            emit({"type": "system", "subtype": "commands_changed", "commands": catalog()["commands"]})
        seen = stamp
        time.sleep(0.2)


threading.Thread(target=watch_catalog, daemon=True).start()


PROMPT_HOOKS: list[str] = []  # the callbacks the engine registered for a person's message
ANSWERED: set[str] = set()  # the driver's questions to them that the engine has answered
MESSAGES: list[dict[str, object]] = []  # the person's messages no turn has taken yet


def receive() -> bool:
    """Take one line of the engine; False when there are no more."""
    line = sys.stdin.readline()
    if not line:
        return False
    try:
        request = json.loads(line)
    except ValueError:
        request = {}
    if request.get("type") == "control_response":
        ANSWERED.add(request["response"]["request_id"])
    elif request.get("type") != "control_request":
        MESSAGES.append(request)
    elif request.get("request", {}).get("subtype") == "initialize":
        for matcher in (request["request"].get("hooks") or {}).get("UserPromptSubmit") or []:
            PROMPT_HOOKS.extend(matcher["hookCallbackIds"])
        emit(
            {
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": request.get("request_id"),
                    "response": {**catalog(), "models": [
                        {"value": "claude-opus-5-5", "displayName": "Claude Opus 5.5", "supportedEffortLevels": ["low", "medium", "high"]},
                        {"value": "claude-sonnet-5-5", "displayName": "Claude Sonnet 5.5", "supportedEffortLevels": ["low", "medium", "high"]},
                    ] if SIGNED_IN else [], "account": {"tokenSource": "none"}},
                },
            }
        )
    return True


def ask_prompt_hooks() -> None:
    for callback in PROMPT_HOOKS:
        ask = str(uuid.uuid4())
        emit({"type": "control_request", "request_id": ask, "request": {
            "subtype": "hook_callback", "callback_id": callback,
            "input": {"session_id": SID, "cwd": CWD, "hook_event_name": "UserPromptSubmit"}}})
        while ask not in ANSWERED:
            if not receive():
                sys.exit(0)


receive()  # the registration, before the hold below: the start waits for its answer


# Only the fresh-install runner copies this driver beside a hold file. Other
# journeys stream immediately. Hold init too: its model would mask launch labels.
hold = os.path.join(os.path.dirname(os.path.realpath(__file__)), ".fixture-first-turn")
deadline = time.monotonic() + 30
while os.path.exists(hold):
    if time.monotonic() >= deadline:
        sys.exit("first-use fixture: browser did not release the first turn")
    time.sleep(0.05)


LIVE_PACE = float(os.environ.get("FIXTURE_LIVE_PACE") or "0.06")
LIVE_THOUGHT = (
    "The person wants to know what is in this folder. I will list it with a command, "
    "then say what I found and what to do next."
)
LIVE_OPENING = (
    "I'll look at this folder first. Listing it shows what is there before I change anything, "
    "and it tells me whether this is already a project with its own tooling.\n\n"
    "Here is what I will do:\n\n"
    "1. **List the folder** with its hidden files.\n"
    "2. **Read what it holds** and say which files matter.\n"
    "3. Suggest the next step."
)
LIVE_ANSWER = (
    "The folder is ready to work in. It holds:\n\n"
    "- `.` and `..`, the folder itself and its parent\n"
    "- no project files yet, so there is no build to run\n\n"
    "```sh\nls -la\n```\n\n"
    "Tell me what you would like to create here and I will start with its first file."
)


def _settings_hook(event: str) -> str | None:
    """The hook command the engine's --settings document names for event, as Claude Code reads it."""
    if "--settings" not in _ARGS[:-1]:
        return None
    path = _ARGS[_ARGS.index("--settings") + 1]
    try:
        with open(path, encoding="utf-8") as handle:
            document = json.load(handle)
    except (OSError, ValueError):
        try:
            document = json.loads(path)  # a container launch passes the document inline
        except ValueError:
            return None
    for matcher in (document.get("hooks") or {}).get(event) or []:
        for hook in matcher.get("hooks") or []:
            if hook.get("type") == "command" and hook.get("command"):
                return str(hook["command"])
    return None


def _run_hook(event: str, tool: str, tool_use_id: str, tool_input: dict[str, object]) -> tuple[str, str]:
    """Run one hook as Claude Code does: the payload on stdin, the decision on stdout, exit 2 blocks."""
    command = _settings_hook(event)
    if not command:
        return "allow", ""
    payload = json.dumps({
        "session_id": SID, "transcript_path": "", "cwd": CWD, "permission_mode": LAUNCH_PERMISSION,
        "hook_event_name": event, "tool_name": tool, "tool_use_id": tool_use_id, "tool_input": tool_input,
    })
    try:
        done = subprocess.run(["/bin/sh", "-c", command], input=payload, capture_output=True, text=True, timeout=1800)
    except subprocess.TimeoutExpired:
        return "allow", ""  # Claude Code lets a call proceed when its hook times out
    if done.returncode == 2:
        return "deny", (done.stderr or "blocked by a hook").strip()
    try:
        output = json.loads(done.stdout or "{}").get("hookSpecificOutput") or {}
    except ValueError:
        output = {}
    return str(output.get("permissionDecision") or "allow"), str(output.get("permissionDecisionReason") or "")


def _stream_block(message_id: str, model: str, index: int, kind: str, text: str) -> None:
    """One content block as partial-message deltas, then the whole block as Claude Code emits it."""
    def event(body: dict[str, object]) -> None:
        emit({"type": "stream_event", "session_id": SID, "parent_tool_use_id": None,
              "uuid": str(uuid.uuid4()), "event": body})

    start = {"type": "thinking", "thinking": ""} if kind == "thinking" else {"type": "text", "text": ""}
    event({"type": "content_block_start", "index": index, "content_block": start})
    words = text.split(" ")
    for position, word in enumerate(words):
        piece = word if position == len(words) - 1 else word + " "
        delta = {"type": "thinking_delta", "thinking": piece} if kind == "thinking" else {"type": "text_delta", "text": piece}
        event({"type": "content_block_delta", "index": index, "delta": delta})
        time.sleep(LIVE_PACE)
    event({"type": "content_block_stop", "index": index})
    block = {"type": "thinking", "thinking": text, "signature": "fixture"} if kind == "thinking" else {"type": "text", "text": text}
    emit({"type": "assistant", "session_id": SID, "parent_tool_use_id": None,
          "message": {"id": message_id, "type": "message", "role": "assistant", "model": model, "content": [block]}})


def live_turn(request: dict[str, object]) -> None:
    started = time.monotonic()
    message = request.get("message") or {}
    if "--replay-user-messages" in _ARGS:
        emit({"type": "user", "session_id": SID, "parent_tool_use_id": None,
              "message": {"role": "user", "content": message.get("content", "") if isinstance(message, dict) else ""}})
    model = turn_model()

    def message_start(message_id: str) -> None:
        emit({"type": "stream_event", "session_id": SID, "parent_tool_use_id": None, "uuid": str(uuid.uuid4()),
              "event": {"type": "message_start", "message": {"id": message_id, "type": "message", "role": "assistant",
                                                             "model": model, "content": [],
                                                             "usage": {"input_tokens": 1200, "output_tokens": 1}}}})

    first = "msg_live_" + uuid.uuid4().hex[:12]
    message_start(first)
    _stream_block(first, model, 0, "thinking", LIVE_THOUGHT)
    _stream_block(first, model, 1, "text", LIVE_OPENING)
    tool_use_id = "toolu_live_" + uuid.uuid4().hex[:12]
    tool_input = {"command": "ls -la", "description": "List the folder with its hidden files"}
    emit({"type": "assistant", "session_id": SID, "parent_tool_use_id": None,
          "message": {"id": first, "type": "message", "role": "assistant", "model": model,
                      "content": [{"type": "tool_use", "id": tool_use_id, "name": "Bash", "input": tool_input}]}})
    decision, reason = _run_hook("PreToolUse", "Bash", tool_use_id, tool_input)
    if decision in ("allow", ""):
        listed = subprocess.run(["ls", "-la"], cwd=CWD, capture_output=True, text=True, timeout=10)
        result = {"type": "tool_result", "tool_use_id": tool_use_id, "content": listed.stdout or listed.stderr}
        _run_hook("PostToolUse", "Bash", tool_use_id, tool_input)
    else:
        result = {"type": "tool_result", "tool_use_id": tool_use_id, "is_error": True,
                  "content": reason or "Permission to use Bash was denied."}
    emit({"type": "user", "session_id": SID, "parent_tool_use_id": None,
          "message": {"role": "user", "content": [result]}})
    second = "msg_live_" + uuid.uuid4().hex[:12]
    message_start(second)
    _stream_block(second, model, 0, "text", LIVE_ANSWER)
    emit({"type": "result", "subtype": "success", "is_error": False, "session_id": SID,
          "result": LIVE_ANSWER, "duration_ms": int((time.monotonic() - started) * 1000),
          "num_turns": 2, "total_cost_usd": 0.0123,
          "usage": {"input_tokens": 2400, "output_tokens": 310}})


emit(
    {
        "type": "system",
        "subtype": "init",
        "session_id": SID,
        "cwd": CWD,
        "tools": ["Read", "Bash"],
        "model": LAUNCH_MODEL,
        "permissionMode": LAUNCH_PERMISSION,
    }
)

while MESSAGES or receive():
    if not MESSAGES:
        continue  # it was a control line
    request = MESSAGES.pop(0)
    ask_prompt_hooks()
    if LIVE:
        live_turn(request)
        continue
    # A refused provider turn for the session-list journey. The engine persists the
    # failed process; no browser response is intercepted to invent its state.
    if LAUNCH_MODEL == "fixture-auth-refused":
        emit({"type": "result", "subtype": "error_during_execution", "is_error": True,
              "errors": ["Authentication failed: invalid API key"], "session_id": SID})
        print("Authentication failed: invalid API key", file=sys.stderr, flush=True)
        sys.exit(1)
    # Result journey (member-works.spec.ts): the turn writes informe.xlsx in the folder, the
    # file the session's Results lists; its bytes are the marker file's, so the spec compares
    # what it downloads with what it put there.
    results_marker = os.path.join(CWD, ".fixture-results")
    if os.path.exists(results_marker):
        with open(results_marker, "rb") as source, open(os.path.join(CWD, "informe.xlsx"), "wb") as out:
            out.write(source.read())
        emit({"type": "assistant", "message": {"role": "assistant", "content": [{"type": "text", "text": "informe.xlsx is ready."}]}})
        emit({"type": "result", "subtype": "success", "is_error": False, "result": "Ready for next turn", "session_id": SID})
        continue
    # Card journey: the reply below is built from the bytes received on stdin.
    if os.path.exists(os.path.join(CWD, ".fixture-cards")):
        text = (request.get("message") or {}).get("content", "")
        emit({"type": "user", "message": {"role": "user", "content": text}})
        if text == "Ask me about the database":
            todo_call = {"type": "tool_use", "id": "todos-db", "name": "TodoWrite", "input": {"todos": [{"content": "Choose the database", "status": "in_progress", "activeForm": "Choosing the database"}]}}
            emit({"type": "assistant", "message": {"role": "assistant", "content": [
                {"type": "text", "text": "Choose a database for this project."},
                {"type": "tool_use", "id": "question-db", "name": "AskUserQuestion", "input": {"questions": [{
                    "question": "Which database?", "header": "Database", "multiSelect": False,
                    "options": [{"label": "PostgreSQL", "description": "Shared store"}, {"label": "SQLite", "description": "Local store"}],
                }]}},
                {"type": "tool_use", "id": "plan-db", "name": "ExitPlanMode", "input": {"plan": "## Database plan\n\n- Choose a store\n- Implement and test"}},
                todo_call,
            ]}})
            # Activity reads the native transcript, including a settled TodoWrite.
            project = os.path.join(os.environ["CLAUDE_CONFIG_DIR"], "projects", "cards-journey")
            os.makedirs(project, exist_ok=True)
            with open(os.path.join(project, SID + ".jsonl"), "a", encoding="utf-8") as transcript:
                for record in [
                    {"type": "assistant", "message": {"content": [todo_call]}},
                    {"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "todos-db", "content": "Todos updated"}]}},
                ]:
                    transcript.write(json.dumps(record) + "\n")
            # Claude can settle a denied question before the next operator turn.
            emit({"type": "user", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "question-db", "is_error": True, "content": "Question tool unavailable; answer in the next turn."}]}})
        else:
            emit({"type": "assistant", "message": {"role": "assistant", "content": [{"type": "text", "text": "Received on stdin: " + str(text)}]}})
        emit({"type": "result", "subtype": "success", "is_error": False, "result": "Ready for next turn", "session_id": SID})
        continue
    if os.path.exists(ECHO_USER_FILE):
        user = {
            "type": "user",
            "session_id": SID,
            "timestamp": time.strftime("%Y-%m-%dT%H:%M:%S.000Z", time.gmtime()),
            "message": {"role": "user", "content": (request.get("message") or {}).get("content", "")},
        }
        with open(ECHO_USER_FILE, encoding="utf-8") as handle:
            transcript = handle.read().strip()
        if transcript:
            with open(transcript, "a", encoding="utf-8") as handle:
                handle.write(json.dumps(user) + "\n")
        emit(user)
    model = turn_model()
    for estimated in (120, 412):
        emit(
            {
                "type": "system",
                "subtype": "thinking_tokens",
                "session_id": SID,
                "estimated_tokens": estimated,
                "estimated_tokens_delta": estimated,
            }
        )
    emit(
        {
            "type": "assistant",
            "session_id": SID,
            "message": {
                "role": "assistant",
                "model": model,
                "content": [{"type": "text", "text": "I'll look that up."}],
            },
        }
    )
    emit(
        {
            "type": "assistant",
            "session_id": SID,
            "message": {
                "role": "assistant",
                "model": model,
                "content": [
                    {
                        "type": "tool_use",
                        "id": "toolu_read_1",
                        "name": "Read",
                        "input": {"file_path": "README.md"},
                    }
                ],
            },
        }
    )
    emit(
        {
            "type": "user",
            "session_id": SID,
            "message": {
                "role": "user",
                "content": [
                    {
                        "type": "tool_result",
                        "tool_use_id": "toolu_read_1",
                        "content": "# Olivares AI",
                    }
                ],
            },
        }
    )
    emit(
        {
            "type": "assistant",
            "session_id": SID,
            "message": {
                "role": "assistant",
                "model": model,
                "content": [
                    {
                        "type": "text",
                        "text": "Two things matter:\n\n"
                        "- **Identify clients:** list who calls the API\n"
                        "- Check `README.md` for the title\n\n"
                        "```sh\nmake test\n```",
                    }
                ],
            },
        }
    )
    emit(
        {
            "type": "rate_limit_event",
            "session_id": SID,
            "rate_limit_info": {
                "status": "allowed",
                "resetsAt": 1760270400,
                "rateLimitType": "five_hour",
            },
        }
    )
    emit(
        {
            "type": "result",
            "subtype": "success",
            "session_id": SID,
            "result": "I'll look that up.",
            "duration_ms": 42,
            "total_cost_usd": 0.0,
            "usage": {"input_tokens": 2, "output_tokens": 8},
        }
    )
