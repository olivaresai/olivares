#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The demo stand-ins play a recorded thought, a task list and a subagent as each tool's wire does.

A say step of scripts/demo-tools/conversations.json may carry `think`, the reasoning shown before the
reply; a Claude Code tool step may carry `subagent`, the steps a subagent it started plays under that
call; a TodoWrite step carries the task list. The stand-ins are run as the engine runs them (argv and
NDJSON on stdin), with no engine, network or vendor account.

    python3 scripts/test-demo-tool-steps.py
"""
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest

TOOLS = pathlib.Path(__file__).resolve().parent / "demo-tools"
CONVERSATIONS = json.loads((TOOLS / "conversations.json").read_text(encoding="utf8"))["sessions"]


def session(tool, name):
    return next(s for s in CONVERSATIONS if s["tool"] == tool and s["name"] == name)


def run_tool(kind, args, frames_in):
    payload = "".join(json.dumps(f) + "\n" for f in frames_in)
    proc = subprocess.run([sys.executable, "-I", str(TOOLS / "demo-tool.py"), kind, *args], input=payload,
                          capture_output=True, text=True, timeout=30, env={"PATH": os.environ.get("PATH", "")})
    return proc, [json.loads(line) for line in proc.stdout.splitlines() if line.lstrip().startswith("{")]


class ClaudeCode(unittest.TestCase):
    def setUp(self):
        self.s = session("claude", "Refactor cart totals in checkout")
        turn = self.s["turns"][0]
        proc, self.frames = run_tool("claude", ["-p", "--output-format", "stream-json"], [
            {"type": "user", "message": {"role": "user", "content": turn["prompt"]}}])
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.turn = turn

    def blocks(self, kind):
        return [(f, b) for f in self.frames if f.get("type") in ("assistant", "user")
                for b in (f["message"].get("content") or []) if isinstance(b, dict) and b.get("type") == kind]

    def test_a_thought_comes_before_the_reply_it_led_to(self):
        say = [s for s in self.turn["steps"] if "say" in s][-1]
        flat = [b.get("thinking", b.get("text")) for f in self.frames if f.get("type") == "assistant"
                for b in f["message"]["content"] if b.get("type") in ("thinking", "text")]
        self.assertIn(say["think"], flat)
        self.assertIn(say["say"], flat)
        self.assertLess(flat.index(say["think"]), flat.index(say["say"]))

    def test_the_task_list_is_a_todowrite_call(self):
        todos = [b["input"]["todos"] for _, b in self.blocks("tool_use") if b["name"] == "TodoWrite"]
        self.assertEqual(len(todos), 2)
        self.assertEqual([t["status"] for t in todos[-1]], ["completed", "completed", "in_progress"])

    def test_a_subagent_plays_its_own_steps_under_its_call(self):
        task = next(b for _, b in self.blocks("tool_use") if b["name"] == "Task")
        under = [f for f in self.frames if f.get("parent_tool_use_id") == task["id"]]
        names = [b["name"] for f in under for b in f["message"]["content"] if b.get("type") == "tool_use"]
        # The Explore subagent greps and reads, then starts a general-purpose subagent of its own (Task).
        self.assertEqual(names, ["Grep", "Read", "Task"])
        said = [b["text"] for f in under for b in f["message"]["content"] if b.get("type") == "text"]
        self.assertEqual(len(said), 1)
        # The subagent's steps come between its call and its answer; the session's own are top level.
        results = [i for i, f in enumerate(self.frames) if f.get("type") == "user"
                   and any(b.get("tool_use_id") == task["id"] for b in f["message"]["content"])]
        self.assertEqual(len(results), 1)
        self.assertTrue(all(self.frames.index(f) < results[0] for f in under))
        self.assertIsNone(self.frames[results[0]].get("parent_tool_use_id"))


class ClaudeTranscriptOnDisk(unittest.TestCase):
    """Claude Code keeps the conversation and each subagent's under its configuration home, and the engine reads the
    Agents tab's lineage from there (modules/sessions/session_activity.go): the stand-in writes the same files."""

    def test_the_cart_session_leaves_a_four_level_lineage_on_disk(self):
        s = session("claude", "Refactor cart totals in checkout")
        with tempfile.TemporaryDirectory() as home, tempfile.TemporaryDirectory() as cwd:
            proc = subprocess.run([sys.executable, "-I", str(TOOLS / "demo-tool.py"), "claude", "-p"],
                                  input=json.dumps({"type": "user", "message": {"role": "user",
                                                                                 "content": s["turns"][0]["prompt"]}}) + "\n",
                                  capture_output=True, text=True, timeout=30, cwd=cwd,
                                  env={"PATH": os.environ["PATH"], "CLAUDE_CONFIG_DIR": home})
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertNotIn("not kept", proc.stderr)
            sid = json.loads(proc.stdout.splitlines()[0])["session_id"]
            project = os.path.join(home, "projects", "".join(c if c.isalnum() else "-" for c in os.path.realpath(cwd)))
            self.assertTrue(os.path.isfile(os.path.join(project, sid + ".jsonl")), os.listdir(home))
            agents = os.path.join(project, sid, "subagents")
            metas = {}
            for name in os.listdir(agents):
                if name.endswith(".meta.json"):
                    with open(os.path.join(agents, name), encoding="utf8") as fh:
                        metas[name[len("agent-"):-len(".meta.json")]] = json.load(fh)
            self.assertEqual(len(metas), 3)
            for agent in metas:
                self.assertTrue(os.path.isfile(os.path.join(agents, "agent-%s.jsonl" % agent)), agent)
            # The main session, then three subagents, each started by the one before it.
            root = next(a for a, m in metas.items() if "parentAgentId" not in m)
            chain, depth = [root], {root: 1}
            while True:
                child = next((a for a, m in metas.items() if m.get("parentAgentId") == chain[-1]), None)
                if child is None:
                    break
                depth[child] = depth[chain[-1]] + 1
                chain.append(child)
            self.assertEqual(len(chain), 3)
            self.assertEqual([metas[a]["spawnDepth"] for a in chain], [1, 2, 3])
            self.assertEqual([metas[a]["agentType"] for a in chain], ["Explore", "general-purpose", "Explore"])

    def test_without_a_configuration_home_nothing_is_written_and_the_tool_still_answers(self):
        s = session("claude", "Refactor cart totals in checkout")
        with tempfile.TemporaryDirectory() as cwd:
            proc = subprocess.run([sys.executable, "-I", str(TOOLS / "demo-tool.py"), "claude", "-p"],
                                  input=json.dumps({"type": "user", "message": {"role": "user",
                                                                                 "content": s["turns"][0]["prompt"]}}) + "\n",
                                  capture_output=True, text=True, timeout=30, cwd=cwd,
                                  env={"PATH": os.environ["PATH"]})
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(os.listdir(cwd), [])


class CodexAndAcp(unittest.TestCase):
    def test_codex_plays_a_thought_as_a_reasoning_item_before_the_message(self):
        s = session("codex", "Explain a slow query plan")
        turn = s["turns"][0]
        proc, frames = run_tool("codex", ["app-server"], [
            {"id": 1, "method": "initialize", "params": {}},
            {"id": 2, "method": "thread/start", "params": {}},
            {"id": 3, "method": "turn/start", "params": {"input": [{"type": "text", "text": turn["prompt"]}]}}])
        self.assertEqual(proc.returncode, 0, proc.stderr)
        items = [f["params"]["item"] for f in frames if f.get("method") == "item/completed"]
        kinds = [i["type"] for i in items]
        think = next(s["think"] for s in turn["steps"] if s.get("think"))
        reasoning = next(i for i in items if i["type"] == "reasoning")
        self.assertEqual(reasoning["summary"], [think])
        self.assertLess(kinds.index("reasoning"), kinds.index("agentMessage"))

    def test_opencode_plays_a_thought_as_an_acp_thought_chunk(self):
        s = session("opencode", "Write docs for the export API")
        turn = s["turns"][0]
        proc, frames = run_tool("opencode", ["acp"], [
            {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1}},
            {"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {"cwd": "/tmp", "mcpServers": []}},
            {"jsonrpc": "2.0", "id": 3, "method": "session/prompt",
             "params": {"sessionId": "x", "prompt": [{"type": "text", "text": turn["prompt"]}]}}])
        self.assertEqual(proc.returncode, 0, proc.stderr)
        updates = [f["params"]["update"] for f in frames if f.get("method") == "session/update"]
        think = next(s["think"] for s in turn["steps"] if s.get("think"))
        thoughts = [u["content"]["text"] for u in updates if u["sessionUpdate"] == "agent_thought_chunk"]
        self.assertEqual(thoughts, [think])


class Prose(unittest.TestCase):
    def test_thoughts_and_subagents_read_as_the_rest_of_the_dataset(self):
        # US English prose: no em dash, no markdown, as the dataset's other words.
        def words():
            for s in CONVERSATIONS:
                for turn in s["turns"]:
                    for step in turn["steps"]:
                        if step.get("think"):
                            yield step["think"]
                        for sub in (step.get("tool") or {}).get("subagent") or []:
                            yield sub.get("say") or sub["tool"]["output"]
        seen = list(words())
        self.assertGreaterEqual(len(seen), 5)
        for text in seen:
            with self.subTest(text=text[:40]):
                self.assertNotIn("\u2014", text)
                self.assertNotRegex(text, r"[*`#]")


if __name__ == "__main__":
    unittest.main()
