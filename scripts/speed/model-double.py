#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The speed rows' model double: the only stand-in of scripts/speed (labelled), never a real provider, no network.

The real Claude Code talks to this server through the engine's anthropic provider record (base_url = this server).
Claude Code runs every tool for real; only the model's choices are scripted, keyed by a marker in the person's prompt:
  SPEED-REPLY <n>   one short reply «Reply to turn <n>» (first token, memory, twenty sessions)
  SPEED-APPROVE     one Bash call (asked first under the default mode), then a short reply (approval row)
  SPEED-HOLD        one Bash call that keeps running for ten minutes (interrupt and kill -9 rows)
  GATE-RUN: <cmd>   one call of the shell tool with that command, then a short reply (scripts/confinement-gate)
  GATE-WRITE <path>: <text>   one call of the write tool, then a short reply (scripts/confinement-gate)
  GATE-GREP: <word>  one call of the search tool (OpenAI chat tools: grep_search, grep), then a short reply
It speaks Anthropic's Messages (Claude Code) and OpenAI's chat completions (OpenCode on an OpenAI-compatible
provider), each plain or streamed.
Anything else (titles, summaries) gets a short plain answer. Every request is one JSON line in LOGFILE with its time,
which is where the model request's moment is read. Usage: model-double.py PORT LOGFILE [BIND]
"""
import http.server
import json
import re
import sys
import time

PORT, LOG = int(sys.argv[1]), sys.argv[2]
BIND = sys.argv[3] if len(sys.argv) > 3 else "0.0.0.0"


RESULTS = []  # the outputs the tools sent back, for GET /gate/results (the gate checks a command's output reached its tool)


def log(entry):
    if entry.get("result"):
        RESULTS.append(entry["result"])
    with open(LOG, "a", encoding="utf-8") as fh:
        fh.write(json.dumps(entry, ensure_ascii=False) + "\n")


def text_of(content):
    if isinstance(content, str):
        return content
    return "\n".join(b.get("text", "") for b in content if isinstance(b, dict) and b.get("type") == "text")


def has_tool_result(content):
    return isinstance(content, list) and any(isinstance(b, dict) and b.get("type") == "tool_result" for b in content)


def last_result(msgs):
    """The output of the last tool call the client sent back (Anthropic tool_result or OpenAI tool message), for the log."""
    for x in reversed(msgs):
        c = x.get("content")
        if x.get("role") == "tool":
            return text_of(c) if c else ""
        if x.get("role") == "user" and has_tool_result(c):
            r = next(b for b in reversed(c) if isinstance(b, dict) and b.get("type") == "tool_result")
            return text_of(r.get("content") or "")
    return None


def own_text(content):
    """The person's words in a user turn, without system reminders or an interrupt note Claude Code merges in."""
    blocks = content if isinstance(content, list) else [{"type": "text", "text": content or ""}]
    t = "\n".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text"
                  and not b.get("text", "").lstrip().startswith("<system-reminder>"))
    return re.sub(r"\[Request interrupted by user[^\]]*\]", "", t).strip()


def gate_call(prompt, first, tools, shell, write, path_key):
    """The confinement gate's scripts: ([blocks], stop) for GATE-RUN and GATE-WRITE, or None."""
    m = re.search(r"GATE-RUN:\s*(.+)", prompt, re.S)
    w = re.search(r"GATE-WRITE\s+(\S+):\s*(.+)", prompt, re.S)
    if not (m or w):
        return None
    if first and m and shell in tools:
        return [("tool", shell, {"command": m.group(1).strip(), "description": "Gate step"})], "tool_use"
    if first and w and write in tools:
        return [("tool", write, {path_key: w.group(1), "content": w.group(2).strip() + "\n"})], "tool_use"
    return [("text", "Done.")], "end_turn"


def chat_plan(req):
    """OpenAI chat completions: (text or None, tool call (name, args) or None). The tools' names and the write tool's
    path field differ by tool and version (OpenCode 2.5 names its shell `shell` and its write path `path`; GLM Agent 1.17
    names them `run_command` and `path`), so both are read from the request's own tool list."""
    msgs = req.get("messages", [])
    specs = {(t.get("function") or {}).get("name"): (t.get("function") or {}) for t in req.get("tools", []) or []}
    idx = max((i for i, x in enumerate(msgs) if x.get("role") == "user"), default=None)
    prompt = text_of(msgs[idx].get("content")) if idx is not None else ""
    first = not any(x.get("role") == "tool" for x in msgs[(idx or 0) + 1:])
    shell = next((n for n in ("bash", "shell", "run_shell_command", "run_command", "execute") if n in specs), "bash")
    write = next((n for n in ("write", "write_file", "create_file") if n in specs), "write")
    props = ((specs.get(write) or {}).get("parameters") or {}).get("properties") or {}
    path_key = next((k for k in ("filePath", "file_path", "path", "absolute_path") if k in props), "filePath")
    grep = next((n for n in ("grep_search", "grep", "search_file_content") if n in specs), None)
    g = re.search(r"GATE-GREP:\s*(\S+)", prompt)
    if g and grep:
        return (None, (grep, {"pattern": g.group(1)}), prompt) if first else ("Done.", None, prompt)
    gate = gate_call(prompt, first, set(specs), shell, write, path_key)
    if gate and gate[1] == "tool_use":
        _, name, args = gate[0][0]
        params = (specs.get(name) or {}).get("parameters") or {}
        if params.get("additionalProperties") is False and params.get("properties"):
            # Mistral Vibe's bash takes a command alone and refuses a call that carries anything else.
            args = {k: v for k, v in args.items() if k in params["properties"]}
        return None, (name, args), prompt
    return (gate[0][0][1] if gate else "All right."), None, prompt

def plan(req):
    """Return (blocks, stop_reason, prompt). blocks: ("text", str) or ("tool", name, input)."""
    msgs = req.get("messages", [])
    tools = {t.get("name") for t in req.get("tools", []) or []}
    system = req.get("system")
    system_text = system if isinstance(system, str) else " ".join(
        b.get("text", "") for b in (system or []) if isinstance(b, dict))
    idx, prompt = None, ""
    for i in range(len(msgs) - 1, -1, -1):
        c = msgs[i].get("content")
        if msgs[i].get("role") == "user" and (not has_tool_result(c) or own_text(c)):
            idx, prompt = i, own_text(c) or text_of(c)
            break
    step = sum(1 for x in msgs[(idx or 0) + 1:] if x.get("role") == "assistant")
    if "SPEED-APPROVE" in prompt:
        if step == 0 and "Bash" in tools:
            return [("tool", "Bash", {"command": "echo approved-run > approved.txt", "description": "Write approved.txt"})], "tool_use", prompt
        return [("text", "Approved and done.")], "end_turn", prompt
    if "SPEED-HOLD" in prompt:
        if step == 0 and "Bash" in tools:
            return [("text", "Running the long task."),
                    ("tool", "Bash", {"command": "timeout 600 tail -f /dev/null; echo held", "description": "Hold"})], "tool_use", prompt
        return [("text", "Long task done.")], "end_turn", prompt
    gate = gate_call(prompt, step == 0, tools, "Bash", "Write", "file_path")
    if gate:
        return gate[0], gate[1], prompt
    m = re.search(r"SPEED-REPLY (\d+)", prompt)
    if m:
        return [("text", f"Reply to turn {m.group(1)}: **done**.")], "end_turn", prompt
    if not tools and "title" in system_text.lower():
        return [("text", '{"title": "Speed check"}' if "json" in system_text.lower() else "Speed check")], "end_turn", prompt
    return [("text", "All right.")], "end_turn", prompt


def responses_plan(req):
    """OpenAI Responses API (Codex): (text or None, (tool name, arguments) or None, prompt)."""
    items = req.get("input") or []
    if isinstance(items, str):
        items = [{"type": "message", "role": "user", "content": items}]
    tools = {t.get("name"): t for t in req.get("tools", []) or [] if t.get("name")}
    if items and items[-1].get("type") in ("function_call_output", "custom_tool_call_output"):
        return "Done.", None, ""
    users = [i for i in items if i.get("type", "message") == "message" and i.get("role") == "user"]
    prompt = ""
    for u in reversed(users):  # the person's words, without the context blocks Codex adds as user messages
        c = u.get("content")
        parts = [c] if isinstance(c, str) else [x.get("text", "") for x in c or [] if isinstance(x, dict)]
        words = "\n".join(x for x in parts if not x.lstrip().startswith(("<environment_context>", "<user_instructions>",
                                                                          "<permissions", "# AGENTS.md")))
        if words.strip():
            prompt = words
            break
    m = re.search(r"GATE-RUN:\s*(.+)", prompt, re.S)
    for name in ("exec_command", "shell", "shell_command", "local_shell", "bash"):
        if m and name in tools:
            props = (tools[name].get("parameters") or {}).get("properties") or {}
            cmd = m.group(1).strip()
            if "cmd" in props:
                return None, (name, {"cmd": cmd}), prompt
            if (props.get("command") or {}).get("type") == "array":
                return None, (name, {"command": ["bash", "-lc", cmd]}), prompt
            return None, (name, {"command": cmd}), prompt
    return "All right.", None, prompt


class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def _json(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        log({"t": time.time(), "method": "GET", "path": self.path})
        if self.path == "/gate/results":
            return self._json(200, {"results": RESULTS[-200:]})
        if self.path.startswith("/v1/models"):
            return self._json(200, {"data": [{"id": m, "type": "model", "display_name": m} for m in
                                              ("double-large", "double-medium", "double-small")],
                                    "has_more": False})
        return self._json(200, {})

    def do_HEAD(self):
        self.send_response(200)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        try:
            req = json.loads(self.rfile.read(n) if n else b"{}")
        except ValueError:
            req = {}
        if self.path.startswith("/v1/chat/completions"):
            return self.chat(req)
        if self.path.startswith("/v1/responses"):
            return self.openai_responses(req)
        if "count_tokens" in self.path:
            return self._json(200, {"input_tokens": 1200})
        if not self.path.startswith("/v1/messages"):
            return self._json(200, {})
        t = time.time()
        blocks, stop, prompt = plan(req)
        model = req.get("model", "double-large")
        log({"t": t, "path": self.path, "stream": bool(req.get("stream")), "n_msgs": len(req.get("messages", [])),
             "stop": stop, "prompt": prompt[:400], "blocks": [b[1] if b[0] == "tool" else "text" for b in blocks],
             "result": (last_result(req.get("messages", [])) or "")[:800]})
        content = []
        for k, b in enumerate(blocks):
            if b[0] == "text":
                content.append({"type": "text", "text": b[1]})
            else:
                content.append({"type": "tool_use", "id": f"toolu_speed_{int(t * 1000)}_{k}", "name": b[1], "input": b[2]})
        usage = {"input_tokens": 9, "cache_creation_input_tokens": 1500, "cache_read_input_tokens": 48000, "output_tokens": 64}
        mid = f"msg_speed_{int(t * 1000)}"
        if not req.get("stream"):
            return self._json(200, {"id": mid, "type": "message", "role": "assistant", "model": model, "content": content,
                                    "stop_reason": stop, "stop_sequence": None, "usage": usage})
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()

        def ev(name, data):
            self.wfile.write(f"event: {name}\ndata: {json.dumps(data)}\n\n".encode())
            self.wfile.flush()

        ev("message_start", {"type": "message_start", "message": {"id": mid, "type": "message", "role": "assistant", "model": model,
                                                                   "content": [], "stop_reason": None, "stop_sequence": None,
                                                                   "usage": dict(usage, output_tokens=1)}})
        for i, c in enumerate(content):
            if c["type"] == "text":
                ev("content_block_start", {"type": "content_block_start", "index": i, "content_block": {"type": "text", "text": ""}})
                for j in range(0, len(c["text"]), 60):
                    ev("content_block_delta", {"type": "content_block_delta", "index": i,
                                               "delta": {"type": "text_delta", "text": c["text"][j:j + 60]}})
            else:
                ev("content_block_start", {"type": "content_block_start", "index": i,
                                           "content_block": {"type": "tool_use", "id": c["id"], "name": c["name"], "input": {}}})
                ev("content_block_delta", {"type": "content_block_delta", "index": i,
                                           "delta": {"type": "input_json_delta", "partial_json": json.dumps(c["input"])}})
            ev("content_block_stop", {"type": "content_block_stop", "index": i})
        ev("message_delta", {"type": "message_delta", "delta": {"stop_reason": stop, "stop_sequence": None},
                             "usage": {"output_tokens": usage["output_tokens"]}})
        ev("message_stop", {"type": "message_stop"})
        self.close_connection = True

    def openai_responses(self, req):
        t = time.time()
        text, call, prompt = responses_plan(req)
        items = req.get("input") if isinstance(req.get("input"), list) else []
        out = next((i.get("output") for i in reversed(items) if i.get("type", "").endswith("call_output")), None)
        log({"t": t, "path": self.path, "stream": bool(req.get("stream")), "prompt": prompt[:400],
             "blocks": [call[0]] if call else ["text"], "result": (out if isinstance(out, str) else json.dumps(out or ""))[:800]})
        ms = int(t * 1000)
        if call:
            item = {"type": "function_call", "id": f"fc_gate_{ms}", "call_id": f"call_gate_{ms}", "name": call[0],
                    "arguments": json.dumps(call[1]), "status": "completed"}
        else:
            item = {"type": "message", "id": f"msg_gate_{ms}", "role": "assistant", "status": "completed",
                    "content": [{"type": "output_text", "text": text, "annotations": []}]}
        usage = {"input_tokens": 1000, "input_tokens_details": {"cached_tokens": 0}, "output_tokens": 20,
                 "output_tokens_details": {"reasoning_tokens": 0}, "total_tokens": 1020}
        resp = {"id": f"resp_gate_{ms}", "object": "response", "created_at": int(t), "model": req.get("model", "double-large"),
                "status": "completed", "output": [item], "usage": usage}
        if not req.get("stream"):
            return self._json(200, resp)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        seq = [0]

        def ev(name, data):
            data = dict(type=name, sequence_number=seq[0], **data)
            seq[0] += 1
            self.wfile.write(f"event: {name}\ndata: {json.dumps(data)}\n\n".encode())
            self.wfile.flush()

        pending = dict(resp, status="in_progress", output=[], usage=None)
        ev("response.created", {"response": pending})
        ev("response.in_progress", {"response": pending})
        if item["type"] == "message":
            ev("response.output_item.added", {"output_index": 0, "item": dict(item, status="in_progress", content=[])})
            part = {"type": "output_text", "text": "", "annotations": []}
            ev("response.content_part.added", {"output_index": 0, "item_id": item["id"], "content_index": 0, "part": part})
            ev("response.output_text.delta", {"output_index": 0, "item_id": item["id"], "content_index": 0, "delta": text})
            ev("response.output_text.done", {"output_index": 0, "item_id": item["id"], "content_index": 0, "text": text})
            ev("response.content_part.done", {"output_index": 0, "item_id": item["id"], "content_index": 0,
                                              "part": item["content"][0]})
        else:
            ev("response.output_item.added", {"output_index": 0, "item": dict(item, status="in_progress")})
        ev("response.output_item.done", {"output_index": 0, "item": item})
        ev("response.completed", {"response": resp})
        self.close_connection = True

    def chat(self, req):
        t = time.time()
        text, call, prompt = chat_plan(req)
        model = req.get("model", "double-large")
        log({"t": t, "path": self.path, "stream": bool(req.get("stream")), "prompt": prompt[:400],
             "blocks": [call[0]] if call else ["text"], "result": (last_result(req.get("messages", [])) or "")[:800]})
        cid = f"chatcmpl-gate-{int(t * 1000)}"
        tool_calls = [{"index": 0, "id": f"call_gate_{int(t * 1000)}", "type": "function",
                       "function": {"name": call[0], "arguments": json.dumps(call[1])}}] if call else None
        finish = "tool_calls" if call else "stop"
        usage = {"prompt_tokens": 1000, "completion_tokens": 20, "total_tokens": 1020}
        if not req.get("stream"):
            message = {"role": "assistant", "content": text}
            if tool_calls:
                message["tool_calls"] = [{k: v for k, v in c.items() if k != "index"} for c in tool_calls]
            return self._json(200, {"id": cid, "object": "chat.completion", "created": int(t), "model": model,
                                    "choices": [{"index": 0, "message": message, "finish_reason": finish}], "usage": usage})
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()

        def chunk(delta, reason=None, extra=None):
            body = {"id": cid, "object": "chat.completion.chunk", "created": int(t), "model": model,
                    "choices": [{"index": 0, "delta": delta, "finish_reason": reason}]}
            body.update(extra or {})
            self.wfile.write(f"data: {json.dumps(body)}\n\n".encode())
            self.wfile.flush()

        chunk({"role": "assistant", "content": ""})
        if tool_calls:
            chunk({"tool_calls": tool_calls})
        else:
            chunk({"content": text})
        chunk({}, finish, {"usage": usage})
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()
        self.close_connection = True


http.server.ThreadingHTTPServer((BIND, PORT), H).serve_forever()
