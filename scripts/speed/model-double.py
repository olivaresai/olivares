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
Anything else (titles, summaries) gets a short plain answer. Every request is one JSON line in LOGFILE with its time,
which is where the model request's moment is read. Usage: model-double.py PORT LOGFILE
"""
import http.server
import json
import re
import sys
import time

PORT, LOG = int(sys.argv[1]), sys.argv[2]


def log(entry):
    with open(LOG, "a", encoding="utf-8") as fh:
        fh.write(json.dumps(entry, ensure_ascii=False) + "\n")


def text_of(content):
    if isinstance(content, str):
        return content
    return "\n".join(b.get("text", "") for b in content if isinstance(b, dict) and b.get("type") == "text")


def has_tool_result(content):
    return isinstance(content, list) and any(isinstance(b, dict) and b.get("type") == "tool_result" for b in content)


def own_text(content):
    """The person's words in a user turn, without system reminders or an interrupt note Claude Code merges in."""
    blocks = content if isinstance(content, list) else [{"type": "text", "text": content or ""}]
    t = "\n".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text"
                  and not b.get("text", "").lstrip().startswith("<system-reminder>"))
    return re.sub(r"\[Request interrupted by user[^\]]*\]", "", t).strip()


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
    m = re.search(r"SPEED-REPLY (\d+)", prompt)
    if m:
        return [("text", f"Reply to turn {m.group(1)}: **done**.")], "end_turn", prompt
    if not tools and "title" in system_text.lower():
        return [("text", '{"title": "Speed check"}' if "json" in system_text.lower() else "Speed check")], "end_turn", prompt
    return [("text", "All right.")], "end_turn", prompt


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
        if "count_tokens" in self.path:
            return self._json(200, {"input_tokens": 1200})
        if not self.path.startswith("/v1/messages"):
            return self._json(200, {})
        t = time.time()
        blocks, stop, prompt = plan(req)
        model = req.get("model", "double-large")
        log({"t": t, "path": self.path, "stream": bool(req.get("stream")), "n_msgs": len(req.get("messages", [])),
             "stop": stop, "prompt": prompt[:400], "blocks": [b[1] if b[0] == "tool" else "text" for b in blocks]})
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


http.server.ThreadingHTTPServer(("0.0.0.0", PORT), H).serve_forever()
