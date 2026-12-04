#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Battery for the demo dataset: scripts/seed-demo-dataset.py and scripts/demo-tools.

Two halves, neither needs an engine, a network or a vendor account:

  data contract   the recorded conversations and the dataset tables agree with each other, read as
                  plain prose, and carry nothing private
  stand-ins       each AI tool stand-in is run as the real process the engine launches, over its own
                  wire protocol, and answers the recorded transcript (no mock of the process)

The same stand-ins are driven by a real engine in scripts/docs-captures.sh; this battery pins what
that run depends on, so a protocol drift fails here first.

Exit 0 when every case passes, 1 on a failure.

    python3 scripts/test-demo-dataset.py
"""
from __future__ import annotations

import contextlib
import datetime
import hashlib
import http.server
import importlib.util
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import urllib.error
import urllib.request
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
TOOLS = ROOT / "scripts" / "demo-tools"
CONVERSATIONS = json.loads((TOOLS / "conversations.json").read_text(encoding="utf8"))["sessions"]

# Anything that makes a published image private or tied to this host.
PRIVATE = [
    re.compile(r"/workspace|/home/|/Users/|/root\b|externaldisk"),
    re.compile(r"\b(sk-[A-Za-z0-9]{16,}|ghp_[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{12,}|xox[bap]-)"),
    re.compile(r"-----BEGIN [A-Z ]*KEY-----"),
    re.compile(r"\b(?:\d{1,3}\.){3}\d{1,3}\b"),
]
EMAIL = re.compile(r"[\w.+-]+@([\w-]+\.[\w.-]+)")
RESERVED_DOMAINS = {"olivares.local", "acme.example", "larkspur.example", "example.com", "example.org"}
MARKDOWN = [
    re.compile(r"\*\*[^*\n]+\*\*"),
    re.compile(r"```"),
    re.compile(r"(^|\n)#{1,6} \S"),
    re.compile(r"\[[^\]\n]+\]\([^)\n]+\)"),
    re.compile(r"(^|\s)`[^`\n]+`"),
    re.compile(r"(^|\n)\s*[-*] \S[^\n]*\n\s*[-*] \S"),
]


def load(name: str, filename: str):
    spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / filename)
    if spec is None or spec.loader is None:
        print("COULD NOT CHECK: cannot load %s" % filename, file=sys.stderr)
        sys.exit(2)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


SEEDER = load("seed_demo_dataset_under_test", "seed-demo-dataset.py")
STAND_IN = load("demo_tool_under_test", "demo-tools/demo-tool.py")
REDACCION = load("redaccion_under_test", "lib/redaccion.py")
DEMO_EDITION = load("demo_edition_under_test", "lib/demo_edition.py")

# The release-number and placeholder patterns of web/e2e/capture-target.ts, which would fail a capture of
# these texts. Kept in step by hand: web/e2e/capture-target.spec.ts pins the TypeScript side.
RELEASE = re.compile(
    r"(?:\bv(?=\d)|\b(?:version|release|build|olivares(?: ai)?|engine)\s+v?)%s(?!\d|\.\d)",
    re.I)
PLACEHOLDER = [
    re.compile(r"\b(undefined|NaN)\b|\[object Object\]"),
    re.compile(r"\b(TODO|TBD|FIXME)\b"),
    re.compile(r"lorem ipsum", re.I),
    re.compile(r"\{\{[^}\n]+\}\}"),
]
# The dates and harness names exigirInstanteLimpio refuses (web/e2e/capture-target.ts): a recorded conversation
# that carried one would date every capture of it.
_MONTH = ("Jan(?:uary)?|Feb(?:ruary)?|Mar(?:ch)?|Apr(?:il)?|May|June?|July?|Aug(?:ust)?|Sep(?:t(?:ember)?)?|"
          "Oct(?:ober)?|Nov(?:ember)?|Dec(?:ember)?")
DATES = [
    re.compile(r"\b(?:%s)\.?\s\d{1,2}\b|\b\d{1,2}(?:st|nd|rd|th)?\s(?:%s)\b|\b(?:%s)\.?\s\d{4}\b"
               r"|(?<!\d)\d{4}[./-]\d{1,2}[./-]\d{1,2}(?!\d)|(?<!\d)\d{1,2}[./-]\d{1,2}[./-]\d{4}(?!\d)"
               % (_MONTH, _MONTH, _MONTH))
]
HARNESS_NAMES = [
    re.compile(r"\b(?:docs|demo)-capture[\w-]*|\bdemo-vol-[\w-]*|\btmp\.[a-z0-9]{6,}"),
    re.compile(r"\bdemo-(?=[A-Za-z0-9]*[0-9A-Z])[A-Za-z0-9]{6}\b"),
]
RELEASES_TO_TRY = ("0.1", "0.2", "1.0.0", "1.1.0", "2.0.0", "26.10")

# The canonical Larkspur Freight estate, as the dataset must seed it. These tables are the
# specification: the seeder's constants and conversations.json must agree with them, not the reverse.
CANONICAL_PEOPLE = (
    ("Emma Carter", "emma.carter@larkspur.example", "admin"),
    ("Liam Foster", "liam.foster@larkspur.example", "editor"),
    ("Noah Bennett", "noah.bennett@larkspur.example", "editor"),
    ("Daniel Brooks", "daniel.brooks@larkspur.example", "editor"),
    ("Ava Mitchell", "ava.mitchell@larkspur.example", "editor"),
    ("Sophia Reed", "sophia.reed@larkspur.example", "editor"),
    ("Olivia Hayes", "olivia.hayes@larkspur.example", "editor"),
)
# key: (driver, account name, account label, launch-ready). The name is the engine's slug; the label
# is the sign-in the Larkspur estate names, shared by the profile and its account because the engine stores
# one label for both. Antigravity runs on the organization's Google key, as OpenCode and Codex run on theirs;
# Kimi Code, Grok Build, Qwen Code and Mistral Vibe on the administrator's own logins, and DeepSeek is OpenCode on
# the DeepSeek key.
CANONICAL_PROFILES = {
    "claude-liam": ("claude", "liam-claude", "Liam's Claude account", True),
    "claude-admin": ("claude", "admin-claude", "Administrator's Claude account", True),
    "claude-daniel": ("claude", "daniel-claude", "Daniel's Claude account", True),
    "claude-sophia": ("claude", "sophia-claude", "Sophia's Claude account", True),
    "claude-emma": ("claude", "emma-claude", "Emma's Claude account", True),
    "codex-noah": ("codex", "noah-chatgpt", "Noah's ChatGPT account", True),
    "codex-team": ("codex", "openai-team", "OpenAI team key", True),
    "opencode-team": ("opencode", "anthropic-team", "Anthropic team key", True),
    "antigravity-team": ("antigravity", "google-team", "Google team key", True),
    "kimi-admin": ("kimi-code", "admin-kimi", "Administrator's Kimi account", True),
    "grok-admin": ("grok", "admin-grok", "Administrator's Grok account", True),
    "qwen-admin": ("qwen-code", "admin-qwen", "Administrator's Qwen account", True),
    "opencode-deepseek": ("opencode", "deepseek-team", "DeepSeek team key", True),
    "mistral-admin": ("mistral-vibe", "admin-mistral", "Administrator's Mistral account", True),
}
# name: (tool, profile, folder, owner, ending, run cost in micro-USD). ACP reports no cost, so the
# OpenCode, Antigravity, Kimi Code, Grok Build, Qwen Code and Mistral Vibe sessions are the eight unpriced
# sessions and the explicit $6.84 total is carried by the rest.
CANONICAL_SESSIONS = {
    "Refactor cart totals in checkout":
        ("claude", "claude-admin", "storefront-web", SEEDER.ADMIN, "hold", 1_420_000),
    "Reconcile invoice export with billing ledger":
        ("codex", "codex-noah", "payments-api", "Noah Bennett", "linger", 880_000),
    "Upgrade Terraform AWS provider to 6.x":
        ("claude", "claude-daniel", "infra", "Daniel Brooks", "hold", 610_000),
    "Write docs for the export API":
        ("opencode", "opencode-team", "docs-site", SEEDER.ADMIN, "hold", None),
    "Fix flaky checkout e2e test":
        ("claude", "claude-sophia", "storefront-web", "Sophia Reed", "linger", 730_000),
    "Nightly dependency audit":
        ("codex", "codex-team", "infra", SEEDER.ADMIN, "hold", 120_000),
    "Profile slow analytics query":
        ("claude", "claude-emma", "data-pipelines", "Emma Carter", "hold", 90_000),
    "Review the refund handler":
        ("claude", "claude-liam", "payments-api", "Liam Foster", "exit", 420_000),
    "Plan per-client rate limiting":
        ("claude", "claude-emma", "payments-api", "Emma Carter", "exit", 310_000),
    "Draft the changelog entry":
        ("claude", "claude-emma", "docs-site", "Emma Carter", "exit", 280_000),
    "Check the export against the billing ledger":
        ("claude", "claude-emma", "data-pipelines", "Emma Carter", "exit", 190_000),
    "Review the analytics query plan":
        ("claude", "claude-sophia", "data-pipelines", "Sophia Reed", "exit", 350_000),
    "Document the retention settings":
        ("claude", "claude-liam", "docs-site", "Liam Foster", "exit", 350_000),
    "Add idempotency keys to refunds":
        ("codex", "codex-noah", "payments-api", "Noah Bennett", "exit", 400_000),
    "Speed up the nightly orders export":
        ("codex", "codex-team", "data-pipelines", SEEDER.ADMIN, "exit", 350_000),
    "Explain a slow query plan":
        ("codex", "codex-team", "data-pipelines", SEEDER.ADMIN, "exit", 340_000),
    "Summarize the runbook changes":
        ("antigravity", "antigravity-team", "payments-api", SEEDER.ADMIN, "exit", None),
    "Explain the nightly orders export for on-call":
        ("antigravity", "antigravity-team", "data-pipelines", SEEDER.ADMIN, "hold", None),
    "Add backoff to the carrier tracking poller":
        ("kimi-code", "kimi-admin", "data-pipelines", SEEDER.ADMIN, "hold", None),
    "Tidy the staging Helm values":
        ("grok", "grok-admin", "infra", SEEDER.ADMIN, "exit", None),
    "Map the order status labels on the tracking page":
        ("qwen-code", "qwen-admin", "storefront-web", SEEDER.ADMIN, "exit", None),
    "Translate the carrier error codes for support":
        ("opencode", "opencode-deepseek", "docs-site", SEEDER.ADMIN, "exit", None),
    "Review the rate card parser":
        ("mistral-vibe", "mistral-admin", "payments-api", SEEDER.ADMIN, "linger", None),
}
# The tools the stand-ins play, in the estate's order (DeepSeek is OpenCode on its key, not a tool).
CANONICAL_TOOLS = ("claude", "antigravity", "opencode", "kimi-code", "codex", "grok", "qwen-code", "mistral-vibe")
# The executable each tool is launched as: the registry agents' program names, which the engine finds on its PATH.
CANONICAL_PROGRAMS = {"claude": "claude", "antigravity": "antigravity", "opencode": "opencode", "kimi-code": "kimi",
                      "codex": "codex", "grok": "grok", "qwen-code": "qwen", "mistral-vibe": "vibe-acp"}
# The arguments the engine launches each ACP tool with: OpenCode's and Antigravity's drivers, Grok Build's owned
# stdio agent (cliruntime.GrokArgs) and the ACP Registry's command for each registry agent (acp_registry.json).
ACP_ARGS = {"opencode": ["acp"], "antigravity": ["--uid="], "grok": ["agent", "--no-leader", "stdio"],
            "kimi-code": ["acp"], "qwen-code": ["--acp", "--experimental-skills"], "mistral-vibe": []}
# The three requests a person still has to answer, and the nine already answered (8 approved, 1 denied).
CANONICAL_PENDING = (
    ("db.migrate", "payments-staging", "Reconcile invoice export with billing ledger",
     "noah.bennett@larkspur.example"),
    ("network.connect", "registry.terraform.io", "Upgrade Terraform AWS provider to 6.x",
     "daniel.brooks@larkspur.example"),
    ("github.write", "storefront-web#482", "Refactor cart totals in checkout",
     SEEDER.DEMO_EMAIL),
)
CANONICAL_DECIDED = (
    ("db.migrate", "staging-dev", "noah.bennett@larkspur.example", "approve"),
    ("db.migrate", "staging-db", "daniel.brooks@larkspur.example", "approve"),
    ("network.connect", "pypi.org", "liam.foster@larkspur.example", "approve"),
    ("network.connect", "api.stripe.com", "noah.bennett@larkspur.example", "approve"),
    ("github.write", "storefront-web#123", "liam.foster@larkspur.example", "approve"),
    ("github.write", "storefront-web#456", "sophia.reed@larkspur.example", "reject"),
    ("network.connect", "registry.npmjs.org", "ava.mitchell@larkspur.example", "approve"),
    ("deploy.promote", "payments-api/production", "noah.bennett@larkspur.example", "approve"),
    ("evidence.export", "q3-access-review", "liam.foster@larkspur.example", "approve"),
)
CANONICAL_MCP = ("GitHub", "Postgres analytics (read-only)", "Sentry")
CANONICAL_COMMUNITY_ACTIONS = {"db.migrate", "network.connect", "github.write"}


def seeded():
    return [s for s in CONVERSATIONS if not s.get("fixture")]


def live_sessions():
    return [s for s in seeded() if s.get("ending") in ("hold", "linger")]


def finished_sessions():
    return [s for s in seeded() if s.get("ending", "exit") == "exit"]


def first_finished(tool: str) -> dict:
    return next(s for s in seeded() if s["tool"] == tool and s.get("ending", "exit") == "exit")


def profile_table() -> dict:
    return {p["key"]: p for p in SEEDER.PROFILES}


def people_table() -> dict:
    return {display: (email, role) for display, email, role in SEEDER.PEOPLE}


def spoken_texts():
    for s in CONVERSATIONS:
        yield s["name"], s["name"]
        for turn in s["turns"]:
            yield s["name"], turn["prompt"]
            for step in turn["steps"]:
                if "say" in step:
                    yield s["name"], step["say"]
                else:
                    yield s["name"], step["tool"]["output"]
                    yield s["name"], step["tool"]["command"]


class DataContract(unittest.TestCase):
    def test_every_reference_of_a_session_resolves(self):
        profiles = {key: spec["driver"] for key, spec in profile_table().items()}
        for s in CONVERSATIONS:
            with self.subTest(session=s["name"]):
                self.assertIn(s["profile"], profiles)
                self.assertEqual(profiles[s["profile"]], s["tool"], "the profile runs another tool")
                self.assertIn(s["folder"], SEEDER.WORKSPACES)
                self.assertIn(s["folder"], SEEDER.REPOS)
                if s.get("template"):
                    self.assertIn(s["template"], {t[0] for t in SEEDER.TEMPLATES})
                self.assertTrue(s["turns"])

    def test_a_prompt_names_one_answer_per_tool(self):
        seen = {}
        for s in CONVERSATIONS:
            for turn in s["turns"]:
                key = (s["tool"], turn["prompt"].strip())
                self.assertNotIn(key, seen, "two turns share a prompt: the stand-in could not tell them apart")
                seen[key] = s["name"]
        self.assertEqual(len({s["name"] for s in CONVERSATIONS}), len(CONVERSATIONS), "session names repeat")

    def test_each_session_declares_how_it_ends(self):
        for s in CONVERSATIONS:
            with self.subTest(session=s["name"]):
                turns, ending = s["turns"], s.get("ending", "exit")
                self.assertIn(ending, ("exit", "hold", "linger"))
                finals = [bool(t.get("final")) for t in turns]
                holds = [bool(t.get("hold")) for t in turns]
                if ending == "exit":
                    self.assertEqual(finals, [False] * (len(turns) - 1) + [True])
                    self.assertFalse(any(holds))
                elif ending == "hold":
                    self.assertFalse(any(finals), "a held session must not end")
                    self.assertEqual(holds, [False] * (len(turns) - 1) + [True])
                    self.assertEqual(turns[-1].get("usage") or {}, {}, "a held turn cannot credit usage")
                else:
                    self.assertFalse(any(finals), "a lingering session must stay open")
                    self.assertFalse(any(holds))
                    self.assertEqual(turns[-1].get("usage") or {}, {}, "a linger turn must not grow usage")

    def test_every_tool_is_present_and_no_local_model_remains(self):
        self.assertEqual({s["tool"] for s in CONVERSATIONS}, set(CANONICAL_TOOLS))
        self.assertFalse(any(s.get("local") for s in CONVERSATIONS), "the canonical estate has no local model")
        self.assertTrue(any(not s.get("fixture") and s["tool"] == "antigravity" for s in CONVERSATIONS),
                        "the estate seeds no Antigravity session, and Antigravity is one of its two leading tools")
        self.assertTrue(any(s.get("fixture") and s["tool"] == "opencode" for s in CONVERSATIONS),
                        "no finished transcript covers OpenCode")

    def test_only_grok_build_launches_with_another_preset_and_only_because_its_sandbox_needs_bubblewrap(self):
        # Every session asks (permission_mode default) except Grok Build's: its native sandbox needs bubblewrap and
        # the engine refuses the ask preset without it, so it runs with full access, the one preset that needs none.
        others = {s["name"]: s["permission_mode"] for s in CONVERSATIONS if "permission_mode" in s}
        self.assertEqual(others, {"Tidy the staging Helm values": "bypassPermissions"})
        grok = (ROOT / "modules" / "sessions" / "driver_grok.go").read_text(encoding="utf8")
        self.assertIn("case PresetReadOnly:\n\t\treturn \"read-only\"\n\tcase PresetAsk, PresetEditsOnly, PresetEditsAndCommands:\n"
                      "\t\treturn \"workspace\"", grok)
        preset = (ROOT / "modules" / "sessions" / "launch_preset.go").read_text(encoding="utf8")
        self.assertIn("case permModeBypass:\n\t\treturn PresetFull", preset)

    def test_the_seven_people_are_the_canonical_ones(self):
        self.assertEqual(SEEDER.PEOPLE, CANONICAL_PEOPLE)

    def test_the_capture_spec_signs_in_only_as_people_the_dataset_seeds(self):
        # The capture spec signs in as named people of the estate; a recast that leaves an old address
        # there fails with 401 in the middle of a capture run. Every literal address it holds is the demo
        # administrator or one of the seeded people (an address built at capture time is a template).
        spec = (ROOT / "web" / "e2e" / "docs-captures.spec.ts").read_text(encoding="utf8")
        literals = set(re.findall(r"['\"]([a-z0-9.+-]+@[a-z0-9.-]+)['\"]", spec))
        self.assertTrue(literals, "the capture spec signs in as nobody: the address pattern no longer matches")
        seeded = {email for _, email, _ in SEEDER.PEOPLE} | {SEEDER.DEMO_EMAIL}
        self.assertEqual(literals - seeded, set(), "the capture spec signs in as somebody the dataset does not seed")

    def test_the_profiles_are_the_canonical_ones(self):
        actual = {key: (p["driver"], p["account"], p["account_display"], p["signed_in"])
                  for key, p in profile_table().items()}
        self.assertEqual(actual, CANONICAL_PROFILES)

    def test_every_account_name_is_a_name_the_engine_accepts(self):
        # The engine's accountname.Validate admits lowercase ASCII only, a letter first, at most 32
        # characters. Adoption refuses anything else with HTTP 422 before display_name can be set.
        for p in SEEDER.PROFILES:
            if p["account"]:
                with self.subTest(profile=p["key"]):
                    self.assertRegex(p["account"], r"^[a-z][a-z0-9-]{0,31}$")

    def test_the_seeded_sessions_are_the_canonical_ten_live_and_thirteen_finished(self):
        actual = {s["name"]: s for s in seeded()}
        self.assertEqual(set(actual), set(CANONICAL_SESSIONS))
        profiles = profile_table()
        for name, (tool, profile, folder, owner, ending, cost) in CANONICAL_SESSIONS.items():
            s = actual[name]
            with self.subTest(session=name):
                self.assertEqual((s["tool"], s["profile"], s["folder"], s.get("ending", "exit")),
                                 (tool, profile, folder, ending))
                self.assertEqual(profiles[profile]["owner"], owner)
                self.assertEqual(s.get("cost_micro_usd"), cost)
        self.assertEqual(len(live_sessions()), 10)
        self.assertEqual(len(finished_sessions()), 13)
        self.assertEqual((SEEDER.CANONICAL_LIVE, SEEDER.CANONICAL_FINISHED), (10, 13))

    def test_the_canonical_figures_add_up(self):
        costs = [s.get("cost_micro_usd") for s in seeded()]
        self.assertEqual(sum(c for c in costs if c is not None), 6_840_000)
        self.assertEqual(sum(c is None for c in costs), 8)
        by_tool = lambda tool: sum(s.get("cost_micro_usd") or 0 for s in seeded() if s["tool"] == tool)
        self.assertEqual(by_tool("claude"), 4_750_000)
        # Design: Codex $1.62 + OpenCode $0.47. ACP reports no usage or cost, so the $0.47 cannot be
        # credited to OpenCode; the explicit $6.84 total stays exact and the eight ACP sessions (OpenCode,
        # Antigravity, Kimi Code, Grok Build, Qwen Code and Mistral Vibe) are reported unpriced.
        self.assertEqual(by_tool("codex"), 2_090_000)
        for acp in ("opencode", "antigravity", "kimi-code", "grok", "qwen-code", "mistral-vibe"):
            self.assertEqual(by_tool(acp), 0, acp)

    def test_the_usage_the_stand_ins_emit_produces_each_canonical_cost(self):
        for s in seeded():
            with self.subTest(session=s["name"]):
                cost = s.get("cost_micro_usd")
                if s["tool"] == "claude":
                    turn_cost = sum((t.get("usage") or {}).get("cost_usd", 0.0) for t in s["turns"])
                    self.assertEqual(round(turn_cost * 1_000_000), cost)
                elif s["tool"] == "codex":
                    usage = [t.get("usage") or {} for t in s["turns"]]
                    tokens_in = sum(u.get("input", 0) for u in usage)
                    cached = sum(u.get("cache_read", 0) for u in usage)
                    out = sum(u.get("output", 0) for u in usage)
                    # genai-prices: gpt-5-codex $1.25/MTok input, $0.125/MTok cached, $10/MTok output.
                    self.assertEqual(round((tokens_in - cached) * 1.25 + cached * 0.125 + out * 10), cost)
                else:
                    self.assertIsNone(cost, "ACP carries no usage, so it cannot carry a cost")
                    self.assertTrue(all(not (t.get("usage") or {}) for t in s["turns"]))

    def test_conversations_are_plain_prose(self):
        for name, text in spoken_texts():
            for pattern in MARKDOWN:
                with self.subTest(session=name, pattern=pattern.pattern):
                    self.assertIsNone(pattern.search(text), "markdown in: %r" % text[:80])

    def test_no_text_the_capture_checks_would_refuse(self):
        # A conversation is on a screen. The captured screen is refused when it names a release or carries a
        # placeholder, so the recorded text must not, whichever release it is photographed from.
        for name, text in spoken_texts():
            for version in RELEASES_TO_TRY:
                with self.subTest(session=name, version=version):
                    pattern = re.compile(RELEASE.pattern % re.escape(version), re.I)
                    self.assertIsNone(pattern.search(text), "reads as release %s: %r" % (version, text[:80]))
            for pattern in PLACEHOLDER + DATES + HARNESS_NAMES:
                with self.subTest(session=name, pattern=pattern.pattern):
                    self.assertIsNone(pattern.search(text.lower() if pattern in HARNESS_NAMES[:1] else text),
                                      "refused by the capture check: %r" % text[:80])

    def test_the_estate_seeds_the_core_workspace_eval_suite_and_backup_the_captures_read(self):
        # The workspace, evals and backups captures read data these three steps create through the product's routes.
        posted = []

        class Recorder(StubApi):
            def call(self, method, path, body=None, headers=None, token=None, anonymous=False):
                if method == "GET":
                    return 200, {"items": []}
                if method == "POST":
                    posted.append((path, body))
                    return (202 if path.endswith("/backup") else 201), {"id": "suite-1", "job_id": "job-1"}
                raise AssertionError(method)

            def events(self, path, timeout):
                yield {"status": "completed"}

        api = Recorder({})
        for step in (SEEDER.step_core_workspaces, SEEDER.step_evals, SEEDER.step_backup):
            step(api, {"root": tempfile.gettempdir()})
        paths = [path for path, _ in posted]
        self.assertIn(("Billing", "billing"), [(b["name"], b["slug"]) for p, b in posted if p == "/v1/workspaces"])
        self.assertEqual(sum(p == "/v1/m/evals/suites/suite-1/cases" for p in paths), len(SEEDER.EVAL_CASES))
        self.assertEqual(sum(p == "/v1/m/evals/runs" for p in paths), len(SEEDER.EVAL_RUNS))
        self.assertIn("/v1/console/dr/backup", paths)

    def test_a_backup_job_that_fails_stops_the_seed_with_its_error(self):
        class Failing(StubApi):
            def call(self, method, path, body=None, headers=None, token=None, anonymous=False):
                if method == "GET":
                    return 200, {"items": []}
                return 202, {"job_id": "job-1"}

            def events(self, path, timeout):
                yield {"status": "failed", "error": "disk full"}

        with self.assertRaisesRegex(SEEDER.SeedError, "disk full"):
            SEEDER.step_backup(Failing({}), {"root": tempfile.gettempdir()})

    def test_the_steps_run_in_the_order_the_engine_needs(self):
        order = [name for name, _ in SEEDER.STEPS]
        self.assertEqual(len(order), len(set(order)))
        before = lambda a, b: self.assertLess(order.index(a), order.index(b), "%s must come before %s" % (a, b))
        before("modules", "providers")
        before("providers", "profiles")  # a managed profile binds a provider record
        before("people", "profiles")  # a person adopts the account and launches its sessions
        before("profiles", "sessions")
        before("workspaces", "sessions")
        before("templates", "sessions")
        before("sessions", "approvals")  # the canonical queue is seeded after the runs it describes
        before("people", "approvals")
        before("people", "communications")
        before("sessions", "access-map")  # the map draws what the running sessions reach

    def test_the_session_id_contract_holds_across_the_three_files(self):
        # The stand-in reads the variable, the work seeder forwards it for the observed run, the harness sets it for
        # the engine.
        self.assertIn('"env_allow": ["DEMO_SESSION_LIVE"]',
                      (ROOT / "scripts" / "seed-demo-work.py").read_text(encoding="utf8"))
        self.assertIn("DEMO_SESSION_LIVE", (TOOLS / "demo-tool.py").read_text(encoding="utf8"))
        self.assertIn("DEMO_SESSION_LIVE=1", (ROOT / "scripts" / "docs-captures.sh").read_text(encoding="utf8"))

    def test_no_dataset_launch_forwards_the_engine_environment(self):
        # env_allow hands a session the engine's own environment, which only a tenant administrator may do
        # (modules/sessions/child_env.go refuseEnvAllowFor): a member's launch that names it is refused with 403.
        # The dataset's launchers are mostly members, so its launch body names none.
        text = (ROOT / "scripts" / "seed-demo-dataset.py").read_text(encoding="utf8")
        self.assertNotIn('"env_allow"', text)
        self.assertIn("!p.MayUseSecretEnv", (ROOT / "modules" / "sessions" / "child_env.go").read_text(encoding="utf8"))

    def test_the_capture_harness_lets_the_dataset_own_the_canonical_estate(self):
        # The capture harness seeds the canonical dataset before the surfaces that would otherwise add
        # people, approvals or runs, and the work seeder is told not to seed those again. The local model
        # is gone from the estate, so the harness must not start it or pass its URL.
        text = (ROOT / "scripts" / "docs-captures.sh").read_text(encoding="utf8")
        dataset = text.index("seed-demo-dataset.py")
        self.assertLess(dataset, text.index("seed-demo-work.py"))
        self.assertLess(dataset, text.index("seed-estate-volume.py"))
        work = text.index("seed-demo-work.py")
        self.assertIn("--canonical-estate", text[work:work + 300])
        self.assertNotIn("demo-ollama", text)
        self.assertNotIn("--ollama-url", text)

    def test_nothing_private_or_of_this_host(self):
        texts = list(spoken_texts())
        for files in SEEDER.REPOS.values():
            texts += [("repository", body) for body in files.values()]
        for name, text in texts:
            for pattern in PRIVATE:
                with self.subTest(where=name, pattern=pattern.pattern):
                    self.assertIsNone(pattern.search(text), "private or host-specific text: %r" % text[:80])
            for domain in EMAIL.findall(text):
                self.assertIn(domain, RESERVED_DOMAINS, "an address on a real domain: %r" % text[:80])
        for _, email, _ in SEEDER.PEOPLE:
            self.assertIn(email.split("@")[1], RESERVED_DOMAINS)

    def test_the_dataset_tables_are_consistent(self):
        table = profile_table()
        self.assertEqual(len(table), len(SEEDER.PROFILES))
        accounts = [p["account"] for p in table.values() if p["account"]]
        self.assertEqual(len(accounts), len(set(accounts)), "account names repeat")
        self.assertEqual(len({t[0] for t in SEEDER.TEMPLATES}), len(SEEDER.TEMPLATES))
        # A template that lists tools only runs under dontAsk: the engine refuses the rest.
        for name, _, body in SEEDER.TEMPLATES:
            if body["policies"].get("allowed_tools"):
                self.assertEqual(body["settings"]["permission_mode"], "dontAsk", name)
            self.assertNotIn("dlp_mode", body["policies"], "a native launch cannot enforce a DLP mode: " + name)
        # The skills pack is read from a folder of the seeded repository.
        self.assertTrue(any(p.startswith(".agents/skills/") for p in SEEDER.REPOS["payments-api"]))
        # Every canonical folder is writable and carries no DLP label: the estate asks people about
        # migrations, network destinations and GitHub writes, never about a launch.
        for name, (_, mode, dlp) in SEEDER.WORKSPACES.items():
            self.assertEqual(mode, "rw", name)
            self.assertEqual(dlp, "off", name)
        self.assertEqual({key for key, _, _, _ in SEEDER.PROVIDERS}, {"anthropic", "gemini", "openai", "deepseek", "ollama"})
        self.assertEqual(tuple(name for name, _ in SEEDER.MCP_SERVERS), CANONICAL_MCP)

    def test_no_deny_policy_is_written_to_the_running_engine(self):
        # On the released 0.1 engine a runtime ABAC policy makes authority evidence unavailable: the skills import
        # and the communications plane stop working until a restart. Run every step against a recording API: the
        # only policies written are approval policies.
        written = []

        class Recorder(StubApi):
            def call(self, method, path, body=None, headers=None, token=None, anonymous=False):
                if method != "GET" and "polic" in path:
                    written.append((path, (body or {}).get("kind")))
                return 200, {"items": [], "modules": []}

        for name, step in SEEDER.STEPS:
            try:
                step(Recorder({}), {"root": tempfile.gettempdir()})
            except Exception:  # the recording answers are empty on purpose; only what is written matters here
                pass
        self.assertTrue(written, "no step wrote a policy: the recording did not reach step_policies")
        self.assertEqual({kind for _, kind in written}, {"approval"}, "a step wrote a policy that is not an approval")

    def test_the_approval_tables_are_the_canonical_ones(self):
        pending = {(a, s): (session, who) for a, _, s, _, session, who, _ in SEEDER.PENDING_APPROVALS}
        decided = {(a, s): (who, d) for a, _, s, _, who, d in SEEDER.DECIDED_APPROVALS}
        self.assertEqual(set(pending), {(a, s) for a, s, _, _ in CANONICAL_PENDING})
        self.assertEqual(set(decided), {(a, s) for a, s, _, _ in CANONICAL_DECIDED})
        self.assertEqual(len(set(pending) | set(decided)), len(pending) + len(decided),
                         "a request is both pending and decided, or repeats its (action, subject)")
        names = set(CANONICAL_SESSIONS)
        for action, _, _, _, session, who, required in SEEDER.PENDING_APPROVALS:
            self.assertIn(session, names)
            self.assertEqual(required, 1)
            self.assertNotEqual(action, "sessions.run.launch")
            # The request about a session is filed by the person who launched it.
            launcher = CANONICAL_SESSIONS[session][3]
            self.assertEqual(who, SEEDER.person_email(launcher), "%s %s is filed by somebody else" % (action, session))
        approved = sum(1 for *_, decision in SEEDER.DECIDED_APPROVALS if decision == "approve")
        denied = sum(1 for *_, decision in SEEDER.DECIDED_APPROVALS if decision == "reject")
        self.assertEqual((approved, denied), (8, 1))
        self.assertEqual(sum(1 for a, *_ in SEEDER.PENDING_APPROVALS
                             if a in CANONICAL_COMMUNITY_ACTIONS), 3)
        self.assertEqual(sum(1 for a, *_ in SEEDER.DECIDED_APPROVALS
                             if a in CANONICAL_COMMUNITY_ACTIONS), 7)


class SeederGuards(unittest.TestCase):
    """The seeder creates administrator accounts with a published password: it must refuse anything but a
    loopback engine, and never take the token from argv. Both refusals come before any request."""

    def seed(self, *argv: str, token: str | None = "demo-token-for-the-test"):
        env = {"PATH": os.environ.get("PATH", "")}
        if token:
            env["OLIVARES_TOKEN"] = token
        return subprocess.run([sys.executable, "-I", str(ROOT / "scripts" / "seed-demo-dataset.py"), *argv],
                              capture_output=True, text=True, timeout=30, env=env)

    def test_refuses_a_host_that_is_not_loopback(self):
        for url in ("https://olivares.example.com", "http://10.0.0.5:8466", "http://203.0.113.9"):
            with self.subTest(url=url):
                proc = self.seed(url, "-", "tenant", "/nonexistent")
                self.assertEqual(proc.returncode, 2)
                self.assertIn("loopback", proc.stderr)

    def test_refuses_a_token_on_argv(self):
        proc = self.seed("http://127.0.0.1:1", "a-literal-token-value", "tenant", "/nonexistent")
        self.assertEqual(proc.returncode, 2)
        self.assertIn("OLIVARES_TOKEN", proc.stderr)
        self.assertNotIn("a-literal-token-value", proc.stderr, "the refusal must not echo the token")

    def test_needs_the_token_in_the_environment(self):
        proc = self.seed("http://127.0.0.1:1", "-", "tenant", "/nonexistent", token=None)
        self.assertEqual(proc.returncode, 2)

    def test_a_loopback_engine_that_is_down_fails_instead_of_passing(self):
        with tempfile.TemporaryDirectory() as root:
            proc = self.seed("http://127.0.0.1:9", "-", "tenant", root)
        self.assertNotEqual(proc.returncode, 0)


def run_tool(kind: str, args: list[str], stdin_lines: list[dict] | None = None, env: dict | None = None):
    """Run a stand-in exactly as the engine does: argv and NDJSON on stdin."""
    payload = "".join(json.dumps(f) + "\n" for f in (stdin_lines or []))
    proc = subprocess.run(
        [sys.executable, "-I", str(TOOLS / "demo-tool.py"), kind, *args],
        input=payload, capture_output=True, text=True, timeout=30,
        env={"PATH": os.environ.get("PATH", ""), **(env or {})},
    )
    # A status command prints plain text; a session prints one JSON frame per line.
    frames = [json.loads(line) for line in proc.stdout.splitlines() if line.lstrip().startswith("{")]
    return proc, frames


def session(tool: str, name: str) -> dict:
    return next(s for s in CONVERSATIONS if s["tool"] == tool and s["name"] == name)


def replies(turn: dict) -> list[str]:
    return [step["say"] for step in turn["steps"] if "say" in step]


class TransportBoundary(unittest.TestCase):
    def reset_openers(self):
        # Both openers read the environment when they are built, and one test pollutes it.
        REDACCION._ABRIDOR = None
        REDACCION._ABRIDOR_CON_PROXY = None

    def test_an_inherited_proxy_never_receives_the_operator_token(self):
        # Loopback traffic needs no proxy, and an inherited http_proxy turns every seed into a request
        # that hands the operator bearer token to whatever host the variable names.
        seen = {"proxy": [], "origin": []}

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                seen[self.server.role].append(self.headers.get("Authorization"))
                body = b'{"ok":true}'
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        servers = {}
        for role in ("proxy", "origin"):
            server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
            server.role = role
            servers[role] = server
            threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with mock.patch.dict(os.environ):
                for name in ("no_proxy", "NO_PROXY"):
                    os.environ.pop(name, None)
                proxy = "http://127.0.0.1:%d" % servers["proxy"].server_port
                os.environ["http_proxy"] = os.environ["HTTP_PROXY"] = proxy
                self.reset_openers()
                self.addCleanup(self.reset_openers)
                request = urllib.request.Request(
                    "http://127.0.0.1:%d/v1/x" % servers["origin"].server_port)
                request.add_header("Authorization", "Bearer synthetic-marker")
                body = REDACCION.abre(request, timeout=10).read()
        finally:
            for server in servers.values():
                server.shutdown()
                server.server_close()
        self.assertEqual(body, b'{"ok":true}')
        self.assertEqual(seen["origin"], ["Bearer synthetic-marker"])
        self.assertEqual(seen["proxy"], [], "the operator token crossed the proxy boundary")

    def test_a_remote_engine_keeps_the_mandatory_egress_proxy(self):
        # Dropping the proxy for every destination would make a remote engine behind a mandatory egress
        # proxy unreachable. Only loopback skips it.
        seen = []

        class Proxy(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                seen.append((self.path, self.headers.get("Authorization")))
                body = b'{"ok":true}'
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        server = http.server.HTTPServer(("127.0.0.1", 0), Proxy)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with mock.patch.dict(os.environ):
                for name in ("no_proxy", "NO_PROXY"):
                    os.environ.pop(name, None)
                os.environ["http_proxy"] = os.environ["HTTP_PROXY"] = (
                    "http://127.0.0.1:%d" % server.server_port)
                self.reset_openers()
                self.addCleanup(self.reset_openers)
                request = urllib.request.Request("http://engine.example/v1/x")
                request.add_header("Authorization", "Bearer synthetic-marker")
                body = REDACCION.abre(request, timeout=10).read()
        finally:
            server.shutdown()
            server.server_close()
        self.assertEqual(body, b'{"ok":true}')
        self.assertEqual(seen, [("http://engine.example/v1/x", "Bearer synthetic-marker")])

    def test_only_loopback_hosts_skip_the_proxy(self):
        for url in ("http://127.0.0.1:8080/x", "http://127.9.9.9/x", "http://localhost:8080/x",
                    "http://[::1]:8080/x", "https://LOCALHOST/x"):
            self.assertTrue(REDACCION._es_loopback(url), url)
        for url in ("http://engine.example/x", "http://10.0.0.5/x", "http://127.0.0.1.evil.example/x",
                    "http://localhost.evil.example/x"):
            self.assertFalse(REDACCION._es_loopback(url), url)


class FinalTurn(unittest.TestCase):
    """The engine keeps a session's stdin open. Only the `final` turn ends the process, so a tool that
    waited for end-of-input would pass a test that closes stdin and hang a real session."""

    def exits_by_itself(self, argv, frames):
        proc = subprocess.Popen([sys.executable, "-I", str(TOOLS / "demo-tool.py"), *argv], stdin=subprocess.PIPE,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            for frame in frames:
                proc.stdin.write(json.dumps(frame) + "\n")
                proc.stdin.flush()
            return proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            return None
        finally:
            proc.kill()
            proc.communicate()

    def test_every_tool_ends_after_its_final_turn_with_stdin_open(self):
        # A held session never ends: each tool is driven through a transcript that does.
        sessions = {s["tool"]: s for s in CONVERSATIONS if s.get("ending", "exit") == "exit"}
        claude = [{"type": "user", "message": {"role": "user", "content": t["prompt"]}}
                  for t in sessions["claude"]["turns"]]
        self.assertEqual(self.exits_by_itself(["claude"], claude), 0)
        codex = [{"id": 1, "method": "initialize"}, {"id": 2, "method": "thread/start", "params": {}}] + [
            {"id": 3 + i, "method": "turn/start", "params": {"input": [{"type": "text", "text": t["prompt"]}]}}
            for i, t in enumerate(sessions["codex"]["turns"])]
        self.assertEqual(self.exits_by_itself(["codex", "app-server"], codex), 0)
        for tool in ("opencode", "antigravity", "grok", "qwen-code"):
            kind, argv = tool, [tool, *ACP_ARGS[tool]]
            acp = [{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {}},
                   {"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {}}] + [
                {"jsonrpc": "2.0", "id": 3 + i, "method": "session/prompt",
                 "params": {"prompt": [{"type": "text", "text": t["prompt"]}]}}
                for i, t in enumerate(sessions[tool]["turns"])]
            self.assertEqual(self.exits_by_itself(argv, acp), 0, kind)

    def test_a_turn_that_is_not_final_keeps_the_session_open(self):
        first = CONVERSATIONS[0]["turns"][0]
        self.assertFalse(first.get("final"))
        proc = subprocess.Popen([sys.executable, "-I", str(TOOLS / "demo-tool.py"), "claude"], stdin=subprocess.PIPE,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            proc.stdin.write(json.dumps({"type": "user", "message": {"role": "user", "content": first["prompt"]}}) + "\n")
            proc.stdin.flush()
            time.sleep(1.0)
            self.assertIsNone(proc.poll(), "the session ended before its final turn")
        finally:
            proc.kill()
            proc.communicate()


class ClaudeStandIn(unittest.TestCase):
    def test_status_says_signed_in(self):
        proc, _ = run_tool("claude", ["auth", "status", "--json"])
        status = json.loads(proc.stdout)
        self.assertTrue(status["loggedIn"])
        self.assertNotIn("email", status, "a stand-in must not invent an account address")

    def test_a_recorded_conversation_is_answered_and_ends(self):
        s = first_finished("claude")
        inputs = [{"type": "user", "message": {"role": "user", "content": [{"type": "text", "text": t["prompt"]}]}}
                  for t in s["turns"]]
        proc, frames = run_tool("claude", ["--model", s["model"]], inputs)
        self.assertEqual(proc.returncode, 0)
        self.assertEqual(frames[0]["type"], "system")
        self.assertEqual(frames[0]["subtype"], "init")
        said = [c["text"] for f in frames if f["type"] == "assistant"
                for c in f["message"]["content"] if c["type"] == "text"]
        for turn in s["turns"]:
            for reply in replies(turn):
                self.assertIn(reply, said)
        self.assertEqual(sum(1 for f in frames if f["type"] == "result"), len(s["turns"]))
        # Cost is cumulative across turns, as the engine's usage account expects.
        results = [f for f in frames if f["type"] == "result"]
        self.assertLess(results[0]["total_cost_usd"], results[-1]["total_cost_usd"])

    def test_an_unrecorded_prompt_fails_the_tool_instead_of_inventing_an_answer(self):
        proc, frames = run_tool("claude", [], [
            {"type": "user", "message": {"role": "user", "content": "something nobody recorded"}}])
        self.assertEqual(proc.returncode, 3)
        self.assertIn("no recorded answer", proc.stderr)
        self.assertEqual([f for f in frames if f.get("type") in ("assistant", "result")], [],
                         "a reply was published for a prompt nobody recorded")

    def test_input_that_is_not_json_fails_the_tool(self):
        proc = subprocess.run([sys.executable, "-I", str(TOOLS / "demo-tool.py"), "claude"], input="not json\n",
                              capture_output=True, text=True, timeout=30)
        self.assertEqual(proc.returncode, 4)

    def test_a_call_id_is_never_reused_by_a_later_turn(self):
        # A tool's call ids are unique in its session: the console joins an answer to its call by
        # id, so a second turn that reused the first turn's ids left its own calls unanswered.
        s = session("claude", "Refactor cart totals in checkout")
        inputs = [{"type": "user", "message": {"role": "user", "content": t["prompt"]}} for t in s["turns"]]
        _, frames = run_tool("claude", [], inputs)
        claude = [c["id"] for f in frames if f["type"] == "assistant"
                  for c in f["message"]["content"] if c["type"] == "tool_use"]
        s = session("opencode", "Review the staging load balancer change")
        flow = [{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {}},
                {"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {}}] + [
            {"jsonrpc": "2.0", "id": 3 + i, "method": "session/prompt",
             "params": {"prompt": [{"type": "text", "text": t["prompt"]}]}} for i, t in enumerate(s["turns"])]
        _, frames = run_tool("opencode", ["acp"], flow)
        acp = [f["params"]["update"]["toolCallId"] for f in frames if f.get("method") == "session/update"
               and f["params"]["update"]["sessionUpdate"] == "tool_call"]
        # Claude Code: the first turn's task list (twice), Read, Grep, the Explore subagent's Task and
        # its own Grep and Read, the general-purpose subagent it starts (Task) with its Read, and that one's
        # Explore subagent (Task) with its Grep; the second turn's Edit and Bash.
        for ids, want in ((claude, 13), (acp, 2)):
            self.assertEqual(len(ids), want)
            self.assertEqual(len(set(ids)), len(ids), ids)

    def test_the_persons_message_is_replayed_as_claude_code_does(self):
        # The engine launches Claude Code with --replay-user-messages; the console shows the
        # person's turn from that replay, so a stand-in that drops it shows no prompt at all.
        s = session("claude", "Refactor cart totals in checkout")
        inputs = [{"type": "user", "message": {"role": "user", "content": t["prompt"]}} for t in s["turns"]]
        _, frames = run_tool("claude", ["--replay-user-messages"], inputs)
        replayed = [f["message"]["content"] for f in frames if f["type"] == "user" and f.get("isReplay")]
        self.assertEqual(replayed, [t["prompt"] for t in s["turns"]])

    def test_the_session_id_joins_the_observed_session_only_when_asked(self):
        _, fixed = run_tool("claude", [], [], {"DEMO_SESSION_LIVE": "1"})
        self.assertEqual(fixed[0]["session_id"], STAND_IN.LIVE_SESSION)
        _, unique = run_tool("claude", [], [], {})
        _, other = run_tool("claude", [], [], {})
        self.assertNotEqual(unique[0]["session_id"], STAND_IN.LIVE_SESSION)
        self.assertNotEqual(unique[0]["session_id"], other[0]["session_id"])
        _, resumed = run_tool("claude", ["--resume", "sess-other"], [], {"DEMO_SESSION_LIVE": "1"})
        self.assertEqual(resumed[0]["session_id"], "sess-other")


class CodexStandIn(unittest.TestCase):
    def test_status_says_signed_in(self):
        proc, _ = run_tool("codex", ["login", "status"])
        self.assertTrue((proc.stdout + proc.stderr).lower().startswith("logged in"))

    def test_the_app_server_handshake_and_a_turn(self):
        s = next(x for x in CONVERSATIONS if x["tool"] == "codex")
        frames_in = [
            {"id": 1, "method": "initialize", "params": {"clientInfo": {"name": "olivares", "version": "0"}}},
            {"method": "initialized"},
            {"id": 2, "method": "account/read", "params": {"refreshToken": False}},
            {"id": 3, "method": "thread/start", "params": {"cwd": "/tmp", "model": s["model"]}},
        ]
        for i, turn in enumerate(s["turns"]):
            frames_in.append({"id": 4 + i, "method": "turn/start", "params": {
                "threadId": "t", "input": [{"type": "text", "text": turn["prompt"]}]}})
        proc, frames = run_tool("codex", ["app-server", "--listen", "stdio://"], frames_in)
        self.assertEqual(proc.returncode, 0)
        answers = {f["id"]: f for f in frames if "id" in f}
        self.assertIn("userAgent", answers[1]["result"])
        self.assertEqual(answers[2]["result"]["account"]["type"], "chatgpt")
        thread = answers[3]["result"]["thread"]["id"]
        self.assertTrue(thread)
        notes = [f for f in frames if "method" in f]
        messages = [n["params"]["item"]["text"] for n in notes
                    if n["method"] == "item/completed" and n["params"]["item"]["type"] == "agentMessage"]
        for turn in s["turns"]:
            for reply in replies(turn):
                self.assertIn(reply, messages)
        self.assertEqual(sum(1 for n in notes if n["method"] == "turn/completed"), len(s["turns"]))
        usage = [n for n in notes if n["method"] == "thread/tokenUsage/updated"]
        self.assertEqual(len(usage), len(s["turns"]))
        self.assertTrue(all(n["params"]["threadId"] == thread for n in usage))
        totals = [n["params"]["tokenUsage"]["total"]["outputTokens"] for n in usage]
        self.assertEqual(totals, sorted(totals), "token totals must only grow")

    def test_a_thread_confirms_the_provider_it_was_bound_to(self):
        # The engine refuses to send input unless the app-server confirms the provider the session
        # is bound to: `olivares_record` for a managed-injection profile. A hardcoded "openai"
        # answer fails every such session with HTTP 409.
        _, frames = run_tool("codex", ["app-server"], [
            {"id": 1, "method": "thread/start", "params": {"modelProvider": "olivares_record"}}])
        result = frames[0]["result"]
        self.assertEqual(result["modelProvider"], "olivares_record")
        self.assertEqual(result["thread"]["modelProvider"], "olivares_record")

    def test_a_thread_without_a_model_gets_the_first_recorded_one(self):
        first = next(x["model"] for x in CONVERSATIONS if x["tool"] == "codex")
        _, frames = run_tool("codex", ["app-server"], [{"id": 1, "method": "thread/start", "params": {}}])
        result = frames[0]["result"]
        self.assertEqual(result["model"], first)
        self.assertEqual(result["thread"]["model"], first)

    def test_a_method_it_does_not_implement_is_refused_not_ignored(self):
        _, frames = run_tool("codex", ["app-server"], [{"id": 9, "method": "something/unknown"}])
        self.assertEqual(frames[0]["error"]["code"], -32601)

    def test_the_stand_ins_report_plan_limits_and_one_turn_waits_for_a_person(self):
        # The review set photographs account shares and a session in Needs you: the engine reads the
        # windows the way it reads the real tools, and a held turn asks once for approval.
        home = {"CODEX_HOME": "/demo/homes/codex-team/config", "CLAUDE_CONFIG_DIR": "/demo/homes/claude-liam/config"}
        _, frames = run_tool("codex", ["app-server"], [{"id": 1, "method": "account/rateLimits/read"}], home)
        windows = frames[0]["result"]["rateLimits"]
        self.assertEqual({windows["primary"]["windowDurationMins"], windows["secondary"]["windowDurationMins"]},
                         {300, 7 * 24 * 60})
        self.assertTrue(all(0 < w["usedPercent"] < 100 for w in (windows["primary"], windows["secondary"])))
        _, frames = run_tool("claude", ["-p"], [{"type": "control_request", "request_id": "usage",
                                                 "request": {"subtype": "get_usage"}}], home)
        usage = next(f for f in frames if f.get("type") == "control_response")["response"]
        self.assertEqual((usage["subtype"], usage["request_id"]), ("success", "usage"))
        self.assertTrue(usage["response"]["rate_limits_available"])
        self.assertEqual({l["kind"] for l in usage["response"]["rate_limits"]["limits"]}, {"session", "weekly_all"})
        asking = next(s for s in CONVERSATIONS if any(t.get("ask") for t in s["turns"]))
        self.assertTrue(asking.get("fixture"), "the canonical estate's queue holds no session request")
        turn = asking["turns"][-1]
        _, frames = run_tool("codex", ["app-server"], [
            {"id": 1, "method": "thread/start", "params": {}},
            {"id": 2, "method": "turn/start", "params": {"input": [{"type": "text", "text": turn["prompt"]}]}}])
        asks = [f for f in frames if f.get("method") == "item/commandExecution/requestApproval"]
        self.assertEqual(len(asks), 1)
        self.assertEqual(asks[0]["params"]["command"], turn["ask"]["command"])
        self.assertEqual(asks[0]["params"]["turnId"], "turn-1")


class AcpStandIns(unittest.TestCase):
    def drive(self, kind: str, tool: str, extra: list[dict]):
        s = next(x for x in CONVERSATIONS if x["tool"] == tool and x.get("ending", "exit") == "exit")
        flow = [{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1}},
                {"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {"cwd": "/tmp", "mcpServers": []}}]
        flow += extra
        for i, turn in enumerate(s["turns"]):
            flow.append({"jsonrpc": "2.0", "id": 20 + i, "method": "session/prompt", "params": {
                "sessionId": "x", "prompt": [{"type": "text", "text": turn["prompt"]}]}})
        proc, frames = run_tool(kind, ACP_ARGS[kind], flow)  # the engine's launch arguments for each
        self.assertEqual(proc.returncode, 0)
        return s, frames

    def check_turns(self, s, frames):
        chunks = [f["params"]["update"]["content"]["text"] for f in frames
                  if f.get("method") == "session/update"
                  and f["params"]["update"]["sessionUpdate"] == "agent_message_chunk"]
        for turn in s["turns"]:
            for reply in replies(turn):
                self.assertIn(reply, chunks)
        stops = [f["result"]["stopReason"] for f in frames if "result" in f and "stopReason" in f["result"]]
        self.assertEqual(stops, ["end_turn"] * len(s["turns"]))

    def test_opencode_selects_a_model_it_advertised_and_echoes_it(self):
        s = next(x for x in CONVERSATIONS if x["tool"] == "opencode" and x.get("ending", "exit") == "exit")
        s, frames = self.drive("opencode", "opencode", [
            {"jsonrpc": "2.0", "id": 5, "method": "session/set_config_option",
             "params": {"sessionId": "x", "configId": "model", "value": s["model"]}}])
        new = next(f for f in frames if f.get("id") == 2)["result"]
        model = next(o for o in new["configOptions"] if o["id"] == "model")
        offered = [o["value"] for o in model["options"]]
        self.assertIn(s["model"], offered)
        set_reply = next(f for f in frames if f.get("id") == 5)["result"]["configOptions"]
        self.assertEqual(next(o for o in set_reply if o["id"] == "model")["currentValue"], s["model"])
        self.check_turns(s, frames)

    def test_antigravity_offers_mode_model_and_thought_level_and_takes_each(self):
        # antigravity-acp answers session/new with configOptions (mode, model, thought_level) and the
        # engine sets each through session/set_config_option (modules/sessions/driver_antigravity_test.go).
        s = next(x for x in CONVERSATIONS if x["tool"] == "antigravity")
        s, frames = self.drive("antigravity", "antigravity", [
            {"jsonrpc": "2.0", "id": 5, "method": "session/set_config_option",
             "params": {"sessionId": "x", "configId": "mode", "value": "default"}},
            {"jsonrpc": "2.0", "id": 6, "method": "session/set_config_option",
             "params": {"sessionId": "x", "configId": "model", "value": s["model"]}},
            {"jsonrpc": "2.0", "id": 7, "method": "session/set_config_option",
             "params": {"sessionId": "x", "configId": "thought_level", "value": "low"}}])
        init = next(f for f in frames if f.get("id") == 1)["result"]
        self.assertEqual(init["agentInfo"], {"name": "antigravity-acp", "version": STAND_IN.VERSIONS["antigravity"]})
        new = next(f for f in frames if f.get("id") == 2)["result"]
        self.assertNotIn("modes", new)
        self.assertNotIn("models", new)
        options = {o["id"]: o for o in new["configOptions"]}
        self.assertEqual(set(options), {"mode", "model", "thought_level"})
        self.assertEqual(options["mode"]["currentValue"], "default")
        self.assertIn(s["model"], [o["value"] for o in options["model"]["options"]])
        self.assertEqual(options["thought_level"]["category"], "thought_level")
        last = {o["id"]: o["currentValue"] for o in next(f for f in frames if f.get("id") == 7)["result"]["configOptions"]}
        self.assertEqual(last, {"mode": "default", "model": s["model"], "thought_level": "low"})
        self.check_turns(s, frames)

    def test_antigravity_takes_the_gemini_api_key_the_engine_authenticates_a_key_session_with(self):
        # A session on the organization's Google key: the engine requires the key's method among the
        # initialize authMethods and sends authenticate with it before session/new (driver_acp.go).
        facts = (ROOT / "core" / "driverfacts" / "facts.go").read_text(encoding="utf8")
        self.assertIn('KeyAuthMethod:       "gemini-api-key"', facts)
        s = first_finished("antigravity")
        flow = [{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1}},
                {"jsonrpc": "2.0", "id": 2, "method": "authenticate", "params": {"methodId": "gemini-api-key"}},
                {"jsonrpc": "2.0", "id": 3, "method": "authenticate", "params": {"methodId": "not-offered"}},
                {"jsonrpc": "2.0", "id": 4, "method": "session/new", "params": {"cwd": "/tmp", "mcpServers": []}}]
        flow += [{"jsonrpc": "2.0", "id": 20 + i, "method": "session/prompt", "params": {
            "sessionId": "x", "prompt": [{"type": "text", "text": t["prompt"]}]}} for i, t in enumerate(s["turns"])]
        proc, frames = run_tool("antigravity", ["--uid="], flow)
        self.assertEqual(proc.returncode, 0)
        init = next(f for f in frames if f.get("id") == 1)["result"]
        self.assertIn("gemini-api-key", [m["id"] for m in init["authMethods"]])
        self.assertEqual(next(f for f in frames if f.get("id") == 2)["result"], {})
        self.assertIn("error", next(f for f in frames if f.get("id") == 3), "a method it did not offer is refused")
        self.assertIn("sessionId", next(f for f in frames if f.get("id") == 4)["result"])
        # OpenCode offers no sign-in method of its own: its key session asks none.
        proc, frames = run_tool("opencode", ["acp"], [
            {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1}}])
        self.assertEqual(next(f for f in frames if f.get("id") == 1)["result"]["authMethods"], [])

    def test_the_antigravity_stand_in_matches_the_engines_tool(self):
        # The stand-in's tool id and model are what the engine's Antigravity row and catalog name, so the
        # capture reads "Antigravity" and a model the engine offers.
        facts = (ROOT / "core" / "driverfacts" / "facts.go").read_text(encoding="utf8")
        self.assertIn('Key: "antigravity", Name: "Antigravity"', facts)
        catalog = (ROOT / "modules" / "sessions" / "acp_settings.go").read_text(encoding="utf8")
        for s in CONVERSATIONS:
            if s["tool"] == "antigravity":
                self.assertIn('ID: "%s"' % s["model"], catalog, s["name"])
        # It runs on the organization's Google key: the engine binds a gemini record to Antigravity
        # (modules/sessions/provider_key_held.go), so no person's Google sign-in is needed.
        team = next(p for p in SEEDER.PROFILES if p["driver"] == "antigravity")
        self.assertEqual((team["display"], team["auth_source"], team["provider"], team["signed_in"]),
                         ("Google team key", "managed_injection", "gemini", True))
        held = (ROOT / "modules" / "sessions" / "provider_key_held.go").read_text(encoding="utf8")
        self.assertIn("providerDriverAntigravity: {ProviderKindGemini}", held)
        self.assertIn('ProviderKindGemini           = "gemini"',
                      (ROOT / "modules" / "sessions" / "provider_record.go").read_text(encoding="utf8"))

    def registry_row(self, key: str) -> str:
        facts = (ROOT / "core" / "driverfacts" / "facts.go").read_text(encoding="utf8")
        start = facts.index('Key: "%s"' % key)
        return facts[start:facts.index("\n\t},", start)]

    def test_each_stand_in_is_the_tool_the_engine_names_at_a_version_it_supports(self):
        # The stand-in's program, name and version are what core/driverfacts declares for the tool, so the engine
        # finds it where it looks (a pin or its PATH) and its version probe admits it.
        names = {"grok": "Grok Build", "kimi-code": "Kimi Code", "qwen-code": "Qwen Code", "mistral-vibe": "Mistral Vibe"}
        for key, name in names.items():
            with self.subTest(tool=key):
                row = self.registry_row(key)
                self.assertIn('Name: "%s", Program: "%s"' % (name, CANONICAL_PROGRAMS[key]), row)
                low = re.search(r'SupportedFrom:\s+"([0-9.]+)",\s+SupportedBelow:\s+"([0-9.]+)"', row)
                version = tuple(int(x) for x in STAND_IN.VERSIONS[key].split("."))
                self.assertLessEqual(tuple(int(x) for x in low.group(1).split(".")), version)
                self.assertLess(version, tuple(int(x) for x in low.group(2).split(".")))
                proc, _ = run_tool(key, ["--version"])
                self.assertEqual(proc.stdout.strip(), STAND_IN.VERSIONS[key])
        self.assertEqual(STAND_IN.PROGRAMS, CANONICAL_PROGRAMS)

    def test_registry_agents_offer_their_modes_and_take_the_ask_mode_the_engine_selects(self):
        # The generic ACP driver selects the row's AskMode with session/set_mode and refuses a launch whose
        # agent does not offer it (acp_settings.go applyACPSettings); it sends no authenticate (driver_acp.go).
        for key in ("kimi-code", "qwen-code", "mistral-vibe"):
            with self.subTest(tool=key):
                ask = re.search(r'AskMode: "([^"]+)"', self.registry_row(key)).group(1)
                s = next(x for x in CONVERSATIONS if x["tool"] == key)
                flow = [{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1}},
                        {"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {"cwd": "/tmp", "mcpServers": []}},
                        {"jsonrpc": "2.0", "id": 3, "method": "session/set_mode", "params": {"sessionId": "x", "modeId": ask}},
                        {"jsonrpc": "2.0", "id": 4, "method": "session/set_mode", "params": {"sessionId": "x", "modeId": "nope"}}]
                flow += [{"jsonrpc": "2.0", "id": 20 + i, "method": "session/prompt", "params": {
                    "sessionId": "x", "prompt": [{"type": "text", "text": t["prompt"]}]}} for i, t in enumerate(s["turns"])]
                proc = subprocess.Popen([sys.executable, "-I", str(TOOLS / "demo-tool.py"), key, *ACP_ARGS[key]],
                                        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                try:
                    out, _ = proc.communicate("".join(json.dumps(f) + "\n" for f in flow), timeout=30)
                finally:
                    proc.kill()
                frames = [json.loads(line) for line in out.splitlines() if line.strip()]
                init = next(f for f in frames if f.get("id") == 1)["result"]
                self.assertEqual(init["agentInfo"]["version"], STAND_IN.VERSIONS[key])
                self.assertTrue(init["agentCapabilities"]["mcpCapabilities"]["http"])
                new = next(f for f in frames if f.get("id") == 2)["result"]
                self.assertIn(ask, [m["id"] for m in new["modes"]["availableModes"]])
                # What the row carries is what the agent offers: the engine refuses a launch whose agent offers no
                # model to choose from when its row carries the model (acp_settings.go acpRequireOffered).
                row = self.registry_row(key)
                offered = {o["category"]: [v["value"] for v in o["options"]] for o in new["configOptions"]}
                self.assertEqual("model" in offered, "CarriesModel: true" in row)
                self.assertEqual("thought_level" in offered, "CarriesEffort: true" in row)
                if "model" in offered:
                    self.assertIn(s["model"], offered["model"])
                self.assertEqual(next(f for f in frames if f.get("id") == 3)["result"], {})
                self.assertIn("error", next(f for f in frames if f.get("id") == 4), "a mode it did not offer is refused")
                chunks = [f["params"]["update"]["content"]["text"] for f in frames
                          if f.get("method") == "session/update"
                          and f["params"]["update"]["sessionUpdate"] == "agent_message_chunk"]
                for turn in s["turns"]:
                    for reply in replies(turn):
                        self.assertIn(reply, chunks)

    def test_grok_build_runs_only_as_the_owned_stdio_agent_on_its_cached_login(self):
        # The engine launches `grok agent --no-leader ... stdio` and authenticates an account-home session with
        # cached_token (driver_grok.go grokAuthMethodForSource); any other form is not an operate spawn.
        s, frames = self.drive("grok", "grok", [
            {"jsonrpc": "2.0", "id": 5, "method": "authenticate",
             "params": {"methodId": "cached_token", "_meta": {"headless": True}}}])
        init = next(f for f in frames if f.get("id") == 1)["result"]
        self.assertIn("cached_token", [m["id"] for m in init["authMethods"]])
        self.assertTrue(init["agentCapabilities"]["mcpCapabilities"]["http"])
        self.assertEqual(next(f for f in frames if f.get("id") == 5)["result"], {})
        self.check_turns(s, frames)
        proc, frames = run_tool("grok", ["serve"], [
            {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": 1}}])
        self.assertEqual(frames, [], "a leader or server form answers nothing")

    def test_status_commands(self):
        proc, _ = run_tool("opencode", ["auth", "list"])
        self.assertIn("Anthropic api", proc.stdout)
        self.assertNotIn("OpenAI oauth", proc.stdout, "the canonical OpenCode profile holds no OpenAI login")
        # Antigravity's sign-in is read from files, so its stand-in has no status command to answer.
        proc, _ = run_tool("antigravity", ["--version"])
        self.assertEqual(proc.stdout.strip(), STAND_IN.VERSIONS["antigravity"])


class BuiltExecutables(unittest.TestCase):
    """A confined session child reads only its own program: the built file must stand alone."""

    def test_each_tool_runs_without_its_neighbors(self):
        with tempfile.TemporaryDirectory() as out, tempfile.TemporaryDirectory() as cwd:
            subprocess.run([sys.executable, "-I", str(TOOLS / "build-demo-tools.py"), out], check=True, timeout=30)
            self.assertEqual(sorted(os.listdir(out)), sorted(CANONICAL_PROGRAMS.values()))
            first = {t: next(s for s in CONVERSATIONS if s["tool"] == t) for t in CANONICAL_TOOLS}

            def run(name, argv, frames):
                built = os.path.join(out, name)
                # The engine executes the file itself; this host may mount a temporary directory noexec, so the
                # run goes through the interpreter and the file is checked for what exec needs.
                self.assertEqual(os.stat(built).st_mode & 0o111, 0o111, "%s is not executable" % name)
                with open(built, encoding="utf8") as fh:
                    self.assertEqual(fh.readline().strip(), "#!/usr/bin/env python3")
                proc = subprocess.run([sys.executable, "-I", built, *argv],
                                      input="".join(json.dumps(f) + "\n" for f in frames), cwd=cwd,
                                      capture_output=True, text=True, timeout=30, env={"PATH": os.environ["PATH"]})
                self.assertEqual(proc.returncode, 0, "%s: %s" % (name, proc.stderr[-200:]))
                return proc.stdout

            turn = lambda tool: first[tool]["turns"][0]
            last_reply = lambda tool: replies(turn(tool))[-1]
            self.assertIn(last_reply("claude"), run("claude", [], [
                {"type": "user", "message": {"role": "user", "content": turn("claude")["prompt"]}}]))
            self.assertIn(last_reply("codex"), run("codex", ["app-server"], [
                {"id": 1, "method": "initialize", "params": {}}, {"id": 2, "method": "thread/start", "params": {}},
                {"id": 3, "method": "turn/start", "params": {"threadId": "t", "input": [
                    {"type": "text", "text": turn("codex")["prompt"]}]}}]))
            for tool, argv in ACP_ARGS.items():
                self.assertIn(last_reply(tool), run(CANONICAL_PROGRAMS[tool], argv, [
                    {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {}},
                    {"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {}},
                    {"jsonrpc": "2.0", "id": 3, "method": "session/prompt", "params": {
                        "prompt": [{"type": "text", "text": turn(tool)["prompt"]}]}}]))


class PublishBlock(unittest.TestCase):
    """The PUBLICAR leg of scripts/docs-captures.sh, run alone on a scratch repository: it needs no engine.

    The leg verifies the whole staged set before it copies anything: every capture a page names was taken by
    this run with the bytes the manifest records (check_referenced_takes, scripts/lib/capture-refs.sh), and
    every README and gallery image the publications list declares is staged in both themes
    (check_publications, scripts/lib/capture-publications.sh, which docs-captures.sh sources before the leg)."""

    STEM = "docs-site/public/overview/01-view"

    def run_leg(self, with_manifest: bool, referenced: bool = True):
        text = (ROOT / "scripts" / "docs-captures.sh").read_text(encoding="utf8")
        start = text.index('if [ "${PUBLICAR:-0}" = "1" ]; then')
        leg = text[start:text.index("\nexit $RC", start)]
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        repo = Path(tmp.name)
        shots, published = repo / "web" / "playwright-report" / "docs", repo / "docs-site" / "public" / "console"
        shots.mkdir(parents=True)
        published.mkdir(parents=True)
        (repo / "docs-site" / "src").mkdir(parents=True)
        (repo / "scripts" / "lib").mkdir(parents=True)
        for lib in ("capture-refs.sh", "capture-publications.sh"):
            shutil.copyfile(ROOT / "scripts" / "lib" / lib, repo / "scripts" / "lib" / lib)
        (repo / "scripts" / "docs-captures-publications.txt").write_text("view community %s\n" % self.STEM)
        # The README names view-light.png; extra-light.png is a take no page names. Without `referenced`,
        # no page names any capture.
        (repo / "README.md").write_text("console/view-light.png" if referenced else "No captures")
        (shots / "view-light.png").write_bytes(b"new")
        (shots / "extra-light.png").write_bytes(b"extra")
        (published / "view-light.png").write_bytes(b"tracked")
        (shots / "publish" / "docs-site" / "public" / "overview").mkdir(parents=True)
        for theme in ("light", "dark"):
            (shots / "publish" / ("%s-%s.webp" % (self.STEM, theme))).write_bytes(b"webp " + theme.encode())
        if with_manifest:
            takes = [{"id": name, "theme": "light", "sha256": hashlib.sha256(body).hexdigest()}
                     for name, body in (("view", b"new"), ("extra", b"extra"))]
            (shots / "manifest.json").write_text(json.dumps({"take": takes}))
        git = ["git", "-c", "user.name=t", "-c", "user.email=t@localhost", "-C", str(repo)]
        for step in (["init", "-q"], ["add", "-f", "-A"], ["commit", "-q", "-m", "tree"]):
            subprocess.run(git + step, check=True, capture_output=True)
        env = {"PATH": os.environ["PATH"], "HOME": str(repo), "ROOT": str(repo), "RC": "0", "PUBLICAR": "1"}
        # The script sources the publications helpers at its top, before the leg; so does this run.
        prelude = 'set -euo pipefail\n. "$ROOT/scripts/lib/capture-publications.sh"\n'
        proc = subprocess.run(["bash", "-c", prelude + leg], env=env, capture_output=True, text=True, timeout=60)
        return proc, repo

    def test_without_a_manifest_no_published_image_is_overwritten(self):
        proc, repo = self.run_leg(with_manifest=False)
        self.assertEqual(proc.returncode, 2, proc.stderr)
        self.assertIn("no manifest.json", proc.stderr)
        self.assertEqual((repo / "docs-site/public/console/view-light.png").read_bytes(), b"tracked")

    def test_with_a_manifest_the_captures_are_published(self):
        proc, repo = self.run_leg(with_manifest=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual((repo / "docs-site/public/console/view-light.png").read_bytes(), b"new")
        for theme in ("light", "dark"):
            self.assertEqual((repo / ("%s-%s.webp" % (self.STEM, theme))).read_bytes(), b"webp " + theme.encode())

    def test_an_unnamed_capture_is_not_published(self):
        proc, repo = self.run_leg(with_manifest=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertFalse((repo / "docs-site/public/console/extra-light.png").exists())
        self.assertIn("NOT PUBLISHED 1 capture(s)", proc.stderr)

    def test_a_run_no_page_names_publishes_nothing(self):
        proc, repo = self.run_leg(with_manifest=True, referenced=False)
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("No console capture references found", proc.stderr)
        self.assertEqual((repo / "docs-site/public/console/view-light.png").read_bytes(), b"tracked")


class SeederWorkspaces(unittest.TestCase):
    def test_the_engines_own_my_files_folder_is_not_a_sixth_estate_folder(self):
        # On first boot the engine registers the signed-in person's "My files" folder under
        # <data>/files/<user-id> and lists it to whoever asks: it is not part of the canonical estate.
        self.seed_beside_my_files("0f3c9a2e-1b7d-4c1e-9a55-2d6f0e8b7a10")

    def test_my_files_under_its_tenant_is_not_a_sixth_estate_folder(self):
        # The engine keeps the folder at <data>/files/tenant-<tenant>/<user-id> (modules/sessions/personal_folder.go).
        self.seed_beside_my_files("tenant-01a1d075-c695-7187-97d6-d80484a71c73",
                                  "01a1d075-c773-7e9e-b1d7-6ef2bcec045c")

    def seed_beside_my_files(self, *personal_parts):
        with tempfile.TemporaryDirectory() as work:
            ctx = {"root": os.path.realpath(work)}
            items = []
            for name, (folder, mode, dlp) in SEEDER.WORKSPACES.items():
                root = SEEDER.make_repo(ctx["root"], folder, SEEDER.REPOS[folder])
                items.append({"name": name, "root_path": root, "mount_mode": mode, "dlp_mode": dlp,
                              "workspace_ref": "ws-" + folder})
            personal = os.path.join(ctx["root"], "data", "files", *personal_parts)
            os.makedirs(personal)
            items.append({"name": "My files", "root_path": os.path.realpath(personal), "mount_mode": "rw",
                          "dlp_mode": "off", "workspace_ref": "ws-personal"})
            # No POST route: the seed must reuse the five canonical registrations and create nothing.
            api = StubApi({("GET", "/v1/m/sessions/workspaces"): (200, {"items": items, "has_more": False})})
            SEEDER.step_workspaces(api, ctx)
        self.assertEqual(ctx["workspaces"],
                         {name: "ws-" + folder for name, (folder, _, _) in SEEDER.WORKSPACES.items()})


class OwnershipEngine(SEEDER.Api):
    """The engine's owner rule for tool logins: a person's own login exists only for its
    owner, the administrator included, and an account-home login nobody owns is the administrators' on a
    server with several people. The administrator is the seeder's own token, "t"."""

    ADMIN = "t"

    def __init__(self):
        super().__init__("http://127.0.0.1:1", self.ADMIN, "tenant")
        self.calls, self.profiles = [], {}

    def visible(self, prof, token):
        if prof["owner"]:
            return prof["owner"] == token
        return prof["auth_source"] != "provider_account_home" or token == self.ADMIN

    def account(self, ref):
        prof = self.profiles[ref]
        return {"account_ref": ref, "name": prof["name"], "display_name": prof["display"]}

    def call(self, method, path, body=None, headers=None, token=None, anonymous=False):
        token = token or self.token
        path = path.split("?")[0]
        self.calls.append((method, path, None if anonymous else token))
        accounts = "/v1/m/sessions/provider-accounts"
        if (method, path) == ("POST", "/v1/auth/login"):
            return 200, {"token": "token-" + body["email"]}
        if (method, path) == ("POST", accounts + "/mine"):
            ref = next((r for r, p in self.profiles.items()
                        if p["owner"] == token and p["driver"] == body["driver"]), None)
            if ref is not None:
                return 200, self.account(ref)
            ref = "own-%d" % len(self.profiles)
            self.profiles[ref] = {"owner": token, "driver": body["driver"], "auth_source": "provider_account_home",
                                  "display": "", "name": "generated", "named": True}
            return 201, self.account(ref)
        if (method, path) == ("POST", "/v1/m/sessions/provider-profiles"):
            ref = "profile-%d" % len(self.profiles)
            self.profiles[ref] = {"owner": None, "driver": body["driver"], "auth_source": body["auth_source"],
                                  "display": body["display_name"], "name": None, "named": False}
            return 201, {"profile_ref": ref}
        if path.startswith(accounts + "/") or path.startswith("/v1/m/sessions/provider-profiles/"):
            ref = path.split("/")[5]
            prof = self.profiles.get(ref)
            if prof is None or not self.visible(prof, token):
                return 404, {"error": {"code": "not_found"}}
            if path.endswith("/adopt"):
                prof["named"], prof["name"] = True, body["name"]
                return 200, self.account(ref)
            if path.endswith("/claim"):
                # An unused ownerless login becomes the caller's own (provider_account_claim.go).
                if prof["owner"] not in (None, token) or prof["auth_source"] != "provider_account_home":
                    return 404, {"error": {"code": "not_found"}}
                prof["owner"] = token
                return 200, self.account(ref)
            if path.endswith("/launch-readiness"):
                return 200, {"configuration_state": "ready"}
            if method == "PATCH":
                prof["name"] = body.get("name", prof["name"])
                prof["display"] = body.get("display_name", prof["display"])
                return 200, self.account(ref)
        if (method, path) == ("GET", accounts):
            return 200, {"items": [self.account(r) for r, p in self.profiles.items()
                                   if p["named"] and self.visible(p, token)], "has_more": False}
        if (method, path) == ("GET", "/v1/m/sessions/provider-profiles"):
            return 200, {"items": [{"profile_ref": r, "display_name": p["display"], "auth_source": p["auth_source"]}
                                   for r, p in self.profiles.items() if self.visible(p, token)], "has_more": False}
        raise AssertionError("unexpected call: %s %s" % (method, path))


class SeederOwnership(unittest.TestCase):
    def seed_profiles(self):
        engine = OwnershipEngine()
        with tempfile.TemporaryDirectory() as work:
            ctx = {"root": os.path.realpath(work), "providers": {key: "provider-" + key for key, _, _, _ in SEEDER.PROVIDERS}}
            with contextlib.redirect_stdout(io.StringIO()):
                SEEDER.step_profiles(engine, ctx)
        return engine, ctx

    def test_each_own_login_is_made_by_its_owner_and_read_back_by_them(self):
        engine, ctx = self.seed_profiles()
        self.assertEqual(set(ctx["profiles"]), {p["key"] for p in SEEDER.PROFILES})
        for p in SEEDER.PROFILES:
            ref = ctx["profiles"][p["key"]]
            prof = engine.profiles[ref]
            with self.subTest(profile=p["key"]):
                self.assertEqual(prof["display"], p["display"])
                if SEEDER.own_login(p):
                    owner = engine.ADMIN if p["owner"] == SEEDER.ADMIN else "token-" + SEEDER.person_email(p["owner"])
                    self.assertEqual(prof["owner"], owner, "the login was made by somebody else")
                    self.assertEqual(prof["name"], p["account"])
                elif p.get("marker"):
                    self.assertEqual(prof["owner"], engine.ADMIN, "a seat on a sign-in is one person's: it is claimed")
                    self.assertEqual(prof["name"], p["account"])
                else:
                    self.assertIsNone(prof["owner"], "a team key or an installed tool is nobody's own login")

    def test_no_person_adopts_or_reads_a_login_that_is_not_theirs(self):
        engine, _ = self.seed_profiles()
        for method, path, token in engine.calls:
            if path.endswith("/adopt") or (method, path) == ("POST", "/v1/m/sessions/provider-profiles"):
                self.assertEqual(token, engine.ADMIN, "%s %s by a person: only an administrator makes a team "
                                                      "key or an installed tool" % (method, path))

    def test_sessions_are_launched_by_the_owner_of_their_login(self):
        by_owner = {}
        for s in seeded():
            owner = next(p["owner"] for p in SEEDER.PROFILES if p["key"] == s["profile"])
            by_owner.setdefault(owner, []).append(s["name"])
        # The administrator's Sessions screen shows its own sessions: the checkout refactor the review
        # set opens, and the work on the organisation's team keys.
        self.assertIn("Refactor cart totals in checkout", by_owner[SEEDER.ADMIN])
        self.assertIn("Nightly dependency audit", by_owner[SEEDER.ADMIN])
        self.assertIn("Liam Foster", by_owner, "a person of the estate launches nothing of their own")
        engine = OwnershipEngine()
        launchers = SEEDER.launchers(engine, {}, seeded())
        self.assertIs(launchers[SEEDER.ADMIN], engine, "the administrator acts with the seeder's own token")
        for owner, api in launchers.items():
            if owner != SEEDER.ADMIN:
                self.assertEqual(api.token, "token-" + SEEDER.person_email(owner))


class StubApi(SEEDER.Api):
    """The engine's answers for the seeder's own decisions, from a table: what the seeder does with a
    list, a decision or a refusal is its logic, and the product contract is exercised against a real
    engine by scripts/test-demo-dataset-live.sh."""

    def __init__(self, routes):
        super().__init__("http://127.0.0.1:1", "t", "tenant")
        self.routes, self.calls = routes, []

    def call(self, method, path, body=None, headers=None, token=None, anonymous=False):
        # The token the call acts with: its own, or the one of the person this stub acts as.
        self.calls.append((method, path.split("?")[0], token or self.token))
        for (m, prefix), answer in self.routes.items():
            if m == method and path.startswith(prefix):
                return answer(body) if callable(answer) else answer
        raise AssertionError("unexpected call: %s %s" % (method, path))


class EventApi(StubApi):
    """The engine's attach stream, from a list: `events` is the one seam the answer proof reads."""

    def __init__(self, events, routes=None):
        super().__init__(routes or {})
        self.queued, self.event_paths = events, []

    def events(self, path, timeout):
        self.event_paths.append(path)
        yield from self.queued


class SeederLogic(unittest.TestCase):
    def test_the_local_model_record_holds_an_address_and_no_key(self):
        # The engine refuses a stored key on an Ollama record and requires its base_url; every key record
        # carries a placeholder and no address. A second run finds each record and creates nothing.
        created = []

        def create(body):
            created.append(body)
            return 201, {"provider_ref": "provider-%d" % len(created), **body}
        listed = lambda body: (200, {"items": [{"kind": b["kind"], "display_name": b["display_name"],
                                                "provider_ref": "provider-%d" % (i + 1)}
                                               for i, b in enumerate(created)]})
        api = StubApi({("GET", "/v1/m/sessions/providers"): listed, ("POST", "/v1/m/sessions/providers"): create})
        ctx = {}
        with contextlib.redirect_stdout(io.StringIO()):
            SEEDER.step_providers(api, ctx)
        by_kind = {b["kind"]: b for b in created}
        self.assertEqual(set(by_kind), {"anthropic", "gemini", "openai", "openai_compatible", "ollama"})
        self.assertEqual(by_kind["ollama"], {"kind": "ollama", "display_name": "Ollama · local models",
                                             "base_url": "http://127.0.0.1:11434"})
        for kind in ("anthropic", "gemini", "openai"):
            self.assertNotIn("base_url", by_kind[kind])
            self.assertTrue(by_kind[kind]["api_key"].startswith("demo-placeholder-"))
        # DeepSeek is a key at DeepSeek's documented address, with no preset service: the governed preset row
        # serves no tool session, and OpenCode binds only a key at a catalog address (recordServesDriver).
        deepseek = by_kind["openai_compatible"]
        self.assertEqual((deepseek["display_name"], deepseek["base_url"]), ("DeepSeek · team key", "https://api.deepseek.com"))
        self.assertNotIn("service", deepseek)
        presets = (ROOT / "connectors" / "modelprovider" / "presets.go").read_text(encoding="utf8")
        self.assertIn('DeepSeekBaseURL   = "%s"' % SEEDER.DEEPSEEK_URL, presets)
        self.assertEqual(ctx["providers"], {key: "provider-%d" % (i + 1) for i, (key, _, _, _) in enumerate(SEEDER.PROVIDERS)})
        with contextlib.redirect_stdout(io.StringIO()):
            SEEDER.step_providers(api, ctx)
        self.assertEqual(len(created), 5, "a second run created a provider again")

    def test_a_list_that_says_more_follows_without_a_cursor_is_an_error(self):
        api = StubApi({("GET", "/v1/x"): (200, {"items": [{"id": 1}], "has_more": True})})
        with self.assertRaisesRegex(SEEDER.SeedError, "no cursor"):
            api.items("x", "/v1/x")

    def test_a_list_without_items_is_an_error_not_an_empty_list(self):
        api = StubApi({("GET", "/v1/x"): (200, {"entries": []})})
        with self.assertRaises(SEEDER.SeedError):
            api.items("x", "/v1/x")

    def approvals_api(self, statuses):
        existing = []
        for action, _, subject, _, _, _, _ in SEEDER.PENDING_APPROVALS:
            existing.append({"id": "id-" + subject, "action": action, "subject_ref": subject, "status": "pending"})
        for action, _, subject, _, _, decision in SEEDER.DECIDED_APPROVALS:
            existing.append({"id": "id-" + subject, "action": action, "subject_ref": subject,
                             "status": statuses(decision)})
        decided = []
        api = StubApi({
            ("GET", "/v1/m/governance/approvals"): lambda _: (200, {"items": existing, "has_more": False}),
            ("POST", "/v1/m/governance/approvals/"): lambda body: (decided.append(body["decision"]) or (200, {})),
            ("POST", "/v1/auth/login"): (200, {"token": "reviewer-token"}),
        })
        return api, decided

    def test_a_second_pass_creates_no_approval_and_decides_a_left_pending_one(self):
        reviewer_email = next(p[1] for p in SEEDER.PEOPLE if p[2] == "admin")
        api, decided = self.approvals_api(lambda decision: "pending")
        SEEDER.step_approvals(api, {})
        creations = [c for c in api.calls if c[0] == "POST" and c[1] == "/v1/m/governance/approvals"]
        self.assertEqual(creations, [], "an approval that exists was created again")
        wanted = sorted(d for *_, d in SEEDER.DECIDED_APPROVALS)
        self.assertEqual(sorted(decided), wanted, "a request left pending by an interrupted run was not decided")
        self.assertTrue(all(c[2] == "reviewer-token" for c in api.calls if c[1].endswith("/decisions")),
                        "a decision was made with the token that created the request")
        self.assertIn(reviewer_email, [p[1] for p in SEEDER.PEOPLE])

    def test_a_request_that_was_decided_is_not_decided_again(self):
        api, decided = self.approvals_api(lambda decision: "approved" if decision == "approve" else "rejected")
        SEEDER.step_approvals(api, {})
        self.assertEqual(decided, [], "a decided request received a second decision")

    def test_every_canonical_request_names_its_action_subject_and_human_asker(self):
        created = []

        def made(body):
            created.append(body)
            return 201, {"id": "id-%d" % len(created)}

        api = StubApi({
            ("GET", "/v1/m/governance/approvals"): (200, {"items": [], "has_more": False}),
            ("POST", "/v1/m/governance/approvals"): made,
            ("POST", "/v1/auth/login"): lambda body: (200, {"token": "token-" + body["email"]}),
        })
        refs = {session: "sid-" + session
                for _, _, _, _, session, _, _ in SEEDER.PENDING_APPROVALS}
        SEEDER.step_approvals(api, {"edition": "community", "session_refs": refs})
        bodies = [b for b in created if "decision" not in b]
        want = {}
        for action, _, subject, _, session, who, _ in SEEDER.PENDING_APPROVALS:
            if SEEDER.keeps_action("community", action):
                want[(action, subject)] = ("pending", session, who)
        for action, _, subject, _, who, decision in SEEDER.DECIDED_APPROVALS:
            if SEEDER.keeps_action("community", action):
                want[(action, subject)] = ("approved" if decision == "approve" else "rejected", None, who)
        self.assertEqual({(b["action"], b["subject_ref"]) for b in bodies}, set(want),
                         "the queue does not hold exactly the canonical requests of this edition")
        for body in bodies:
            key = (body["action"], body["subject_ref"])
            state, session, _ = want[key]
            if state == "pending":
                self.assertNotIn("session_ref", body,
                                 "%s %s impersonates a session with a human token" % key)
            for field in ("expires_in_seconds", "escalate_in_seconds"):
                self.assertNotIn(field, body,
                                 "%s %s carries an expiry, which would end a request the estate keeps "
                                 "waiting" % key)
        creations = [c for c in api.calls
                     if c[0] == "POST" and c[1] == "/v1/m/governance/approvals"]
        self.assertEqual(len(creations), len(bodies))
        for (_, _, token), body in zip(creations, bodies):
            self.assertEqual(token, "token-" + want[(body["action"], body["subject_ref"])][2],
                             "%s %s was created with somebody else's token"
                             % (body["action"], body["subject_ref"]))

    MIDNIGHT = datetime.datetime(2026, 10, 19, tzinfo=datetime.timezone.utc)

    def live_plane_api(self, runs, rows):
        return StubApi({
            ("GET", "/v1/m/sessions/runs"): (200, {"items": runs, "has_more": False}),
            ("GET", "/v1/m/sessions/live"): (200, {"items": rows, "has_more": False}),
        })

    def test_an_adopted_row_that_still_reads_as_live_is_refused(self):
        api = self.live_plane_api([{"run_ref": "run-1"}], [
            {"live_ref": "obs-1", "attribution": "observed", "cc_state": "active",
             "last_event_at": "2026-10-01T00:00:00Z"}])
        with self.assertRaisesRegex(SEEDER.SeedError, "obs-1 reads as active"):
            SEEDER.verify_live_plane(api, self.MIDNIGHT)

    def test_an_adopted_row_active_since_local_midnight_is_refused(self):
        api = self.live_plane_api([{"run_ref": "run-1"}], [
            {"live_ref": "obs-1", "attribution": "observed", "cc_state": "ended",
             "last_event_at": "2026-10-19T00:00:00Z"}])
        with self.assertRaisesRegex(SEEDER.SeedError, "at or after the local midnight"):
            SEEDER.verify_live_plane(api, self.MIDNIGHT)

    def test_an_adopted_row_older_than_local_midnight_is_accepted(self):
        api = self.live_plane_api([{"run_ref": "run-1"}], [
            {"live_ref": "obs-1", "attribution": "observed", "cc_state": "ended",
             "last_event_at": "2026-10-18T23:59:59Z"}])
        SEEDER.verify_live_plane(api, self.MIDNIGHT)

    def test_a_managed_row_outside_the_run_list_is_refused(self):
        api = self.live_plane_api([{"run_ref": "run-1"}], [
            {"live_ref": "stray", "attribution": "managed", "run_ref": "run-2",
             "cc_state": "idle", "last_event_at": "2026-10-01T00:00:00Z"}])
        with self.assertRaisesRegex(SEEDER.SeedError, "stray reads as idle"):
            SEEDER.verify_live_plane(api, self.MIDNIGHT)

    def test_an_adopted_row_with_an_unreadable_timestamp_is_refused(self):
        api = self.live_plane_api([{"run_ref": "run-1"}], [
            {"live_ref": "obs-1", "attribution": "observed", "cc_state": "ended",
             "last_event_at": ""}])
        with self.assertRaisesRegex(SEEDER.SeedError, "unreadable last_event_at"):
            SEEDER.verify_live_plane(api, self.MIDNIGHT)

    def test_no_policy_carries_an_expiry_or_an_escalation(self):
        for name, spec in SEEDER.APPROVAL_POLICIES:
            for field in ("expires_in_seconds", "escalate_in_seconds"):
                self.assertNotIn(field, spec,
                                 "policy %r carries %s; a matching policy overwrites both windows from "
                                 "the request and the pending queue empties" % (name, field))

    def test_the_disposable_tenant_guard_runs_before_anything_is_written(self):
        names = [name for name, _ in SEEDER.STEPS]
        self.assertEqual(names[0], "edition")
        self.assertEqual(names[1], "estate",
                         "a step could write to a real tenant before the demo login proves it disposable")
        self.assertEqual(names[-1], "verify-approvals")
        self.assertEqual(names.count("verify-approvals"), 1)
        self.assertEqual(len(names), len(set(names)), "a step runs twice")

    def test_the_profiles_table_names_the_sign_in_the_engine_must_store(self):
        self.assertEqual(sum(1 for p in SEEDER.PROFILES if p["signed_in"]), 14)
        providers = {key for key, _, _, _ in SEEDER.PROVIDERS}
        for p in SEEDER.PROFILES:
            self.assertIn(p["auth_source"], ("provider_account_home", "managed_injection"), p["key"])
            if p["auth_source"] == "managed_injection":
                self.assertIn(p["provider"], providers, p["key"])
            else:
                self.assertNotIn("provider", p, p["key"])
            if p["account"]:
                # A display-name PATCH writes the profile's own column, so a profile and its adopted
                # account share one label; two labels could never both read back.
                self.assertEqual(p["display"], p["account_display"],
                                 "%s: the profile and its account must carry the same label" % p["key"])
        for installed in (p for p in SEEDER.PROFILES if not p["signed_in"]):
            self.assertFalse(installed["account"], "an installed profile must not claim an account")

    def test_a_work_root_component_that_links_outside_is_refused(self):
        with tempfile.TemporaryDirectory() as base:
            root, outside = os.path.join(base, "root"), os.path.join(base, "outside")
            os.makedirs(root)
            os.makedirs(outside)
            os.symlink(outside, os.path.join(root, "repos"))
            with self.assertRaisesRegex(SEEDER.SeedError, "outside the work root"):
                SEEDER.owned_path(root, "repos", "storefront-web")
            os.makedirs(os.path.join(root, "homes"))
            os.symlink(outside, os.path.join(root, "homes", "lena"))
            with self.assertRaisesRegex(SEEDER.SeedError, "symbolic link"):
                SEEDER.owned_path(root, "homes", "lena")

    def test_the_attach_proof_reads_the_whole_run_for_the_answer_the_child_writes(self):
        answer = "The component now renders the total returned with the order."
        frame = {"type": "assistant", "message": {"content": [{"type": "text", "text": answer}]}}
        api = EventApi([{"seq": 3, "stream": "stdout", "line": json.dumps(frame)}])
        SEEDER.attach_marker(api, "run-1", answer, limit=1)
        self.assertEqual(api.event_paths, ["/v1/m/sessions/runs/run-1/attach?from=0"],
                         "the proof read from a cursor instead of replaying the run the input joined")

    def test_a_turn_whose_answer_never_arrives_is_an_error(self):
        api = EventApi([{"seq": 1, "stream": "stdout", "line": json.dumps({"type": "system"})}],
                       {("GET", "/v1/m/sessions/runs/"): (200, {"state": "idle"})})
        with self.assertRaisesRegex(SEEDER.SeedError, "never consumed.*state idle"):
            SEEDER.attach_marker(api, "run-1", "the recorded answer", limit=0.01)

    def test_a_stream_the_engine_refuses_is_not_read_as_a_quiet_ring(self):
        class RefusingEventApi(StubApi):
            def events(self, path, timeout):
                raise urllib.error.URLError(ConnectionRefusedError("connection refused"))

        api = RefusingEventApi({("GET", "/v1/m/sessions/runs/"): (200, {"state": "running"})})
        with self.assertRaisesRegex(SEEDER.SeedError, "did not accept the output stream.*state running"):
            SEEDER.attach_marker(api, "run-1", "the recorded answer", limit=1)

    def test_a_run_read_that_fails_reports_its_http_status_and_reason(self):
        api = StubApi({("GET", "/v1/m/sessions/runs/"):
                       (503, {"error": "database is locked"})})
        detail = SEEDER.run_detail(api, "run-1")
        self.assertIn("HTTP 503", detail)
        self.assertIn("database is locked", detail)

    def test_every_turn_ends_with_an_answer_no_earlier_turn_wrote(self):
        turns = 0
        for s in SEEDER.dataset_sessions():
            written = []
            for turn in s["turns"]:
                turns += 1
                self.assertTrue(SEEDER.turn_marker(turn, written),
                                "session %r: a turn has no answer of its own" % s["name"])
                written.extend(SEEDER.turn_texts(turn))
        self.assertEqual(turns, 46, "the canonical estate has forty-six recorded turns")

    def test_a_turn_the_ring_cannot_attribute_is_refused(self):
        with self.assertRaisesRegex(SEEDER.SeedError, "cannot tell them apart"):
            SEEDER.turn_marker({"prompt": "again", "steps": [{"say": "the same answer"}]},
                               ["the same answer"])

    def test_the_next_prompt_waits_until_the_answered_turn_has_ended(self):
        api = StubApi({("GET", "/v1/m/sessions/runs/"): (200, {"state": "idle"})})
        self.assertEqual(SEEDER.settle(api, "run-1", "session", final_turn=False)["state"], "idle")
        with self.assertRaisesRegex(SEEDER.SeedError, "still 'running'"):
            SEEDER.settle(StubApi({("GET", "/v1/m/sessions/runs/"): (200, {"state": "running"})}),
                          "run-1", "session", final_turn=False, limit=0.01)
        with self.assertRaisesRegex(SEEDER.SeedError, "not its last"):
            SEEDER.settle(StubApi({("GET", "/v1/m/sessions/runs/"): (200, {"state": "stopped"})}),
                          "run-1", "session", final_turn=False)
        self.assertEqual(SEEDER.settle(
            StubApi({("GET", "/v1/m/sessions/runs/"): (200, {"state": "stopped"})}),
            "run-1", "session", final_turn=True)["state"], "stopped")

    def test_the_dataset_token_never_travels_in_argv(self):
        proc = subprocess.run([sys.executable, "-I", str(ROOT / "scripts" / "seed-demo-dataset.py"),
                               "http://127.0.0.1:9", "positional-secret-marker", "tenant",
                               tempfile.gettempdir()],
                              capture_output=True, text=True, timeout=30,
                              env={"PATH": os.environ.get("PATH", "")})
        self.assertEqual(proc.returncode, 2)
        self.assertIn("OLIVARES_TOKEN", proc.stderr)
        self.assertNotIn("positional-secret-marker", proc.stdout + proc.stderr,
                         "the refused token was echoed")

    def business_actions_written(self, edition):
        """The approval actions the policies and approval requests of one pass hold, for an estate of `edition`."""
        created, policies = [], []

        def made(body):
            created.append(body)
            return 201, {"id": "id-%d" % len(created)}

        def made_policy(body):
            policies.append(dict(body))
            return 201, {"id": "policy-%d" % len(policies)}

        api = StubApi({
            ("GET", "/v1/m/governance/approvals"): (200, {"items": [], "has_more": False}),
            ("GET", "/v1/m/governance/policies"):
                lambda _: (200, {"items": list(policies), "has_more": False}),
            ("POST", "/v1/m/governance/approvals"): made,
            ("POST", "/v1/m/governance/policies"): made_policy,
            ("POST", "/v1/auth/login"): (200, {"token": "reviewer-token"}),
        })
        ctx = {"edition": edition,
               "session_refs": {session: "sid-" + session
                                for _, _, _, _, session, _, _ in SEEDER.PENDING_APPROVALS}}
        SEEDER.step_policies(api, ctx)
        SEEDER.step_approvals(api, ctx)
        return ({b["action"] for b in created if "decision" not in b}
                | {p["spec"]["match"]["action"] for p in policies})

    def test_a_community_estate_holds_no_policy_or_approval_for_a_business_action(self):
        business = {"deploy.promote", "evidence.export"}
        community = self.business_actions_written("community")
        self.assertTrue(community, "a Community estate holds no approval at all")
        self.assertEqual(community & business, set(), "a Community estate holds a Business approval kind")
        self.assertTrue(business <= self.business_actions_written("enterprise"),
                        "a Business estate lost the approval kinds only it can act on")

    def test_the_queue_is_three_six_one_or_three_eight_one_by_edition(self):
        # Counted from the requests the seeder writes and the decisions it posts, with the expected
        # figures written here as literals: building the expectation with keeps_action would only
        # repeat the filter the test exists to check.
        business = {"deploy.promote", "evidence.export"}
        canonical = ({(a, s) for a, _, s, _, _, _, _ in SEEDER.PENDING_APPROVALS}
                     | {(a, s) for a, _, s, _, _, _ in SEEDER.DECIDED_APPROVALS})
        for edition, created_count, approved, rejected in (
                ("community", 10, 6, 1), ("business", 12, 8, 1), ("enterprise", 12, 8, 1)):
            created, decisions = [], []

            def made(body):
                created.append(body)
                return 201, {"id": "id-%d" % len(created)}

            api = StubApi({
                ("GET", "/v1/m/governance/approvals"): (200, {"items": [], "has_more": False}),
                # The decision prefix must precede the collection prefix: StubApi takes the first
                # route whose prefix matches, and the collection prefix also matches a decision.
                ("POST", "/v1/m/governance/approvals/"):
                    lambda body: (decisions.append(body["decision"]) or (200, {})),
                ("POST", "/v1/m/governance/approvals"): made,
                ("POST", "/v1/auth/login"): (200, {"token": "reviewer-token"}),
            })
            refs = {session: "sid-" + session
                    for _, _, _, _, session, _, _ in SEEDER.PENDING_APPROVALS}
            SEEDER.step_approvals(api, {"edition": edition, "session_refs": refs})
            requests = created
            want = canonical if edition != "community" else {
                key for key in canonical if key[0] not in business}
            self.assertEqual({(b["action"], b["subject_ref"]) for b in requests}, want, edition)
            self.assertEqual(len(requests), created_count, edition)
            self.assertEqual(sorted(decisions),
                             sorted(["approve"] * approved + ["reject"] * rejected), edition)

    def test_the_edition_is_the_first_step_so_nothing_is_seeded_before_it_is_known(self):
        self.assertEqual(SEEDER.STEPS[0][0], "edition")

    def test_the_business_lists_are_one_place_and_a_non_community_edition_keeps_everything(self):
        import demo_edition as editions

        self.assertEqual(editions.BUSINESS_APPROVAL_ACTIONS, {"deploy.promote", "evidence.export"})
        self.assertEqual(editions.BUSINESS_SURFACES, {"deploy", "redteam"})
        for action in editions.BUSINESS_APPROVAL_ACTIONS:
            self.assertFalse(editions.keeps_action("community", action))
            self.assertTrue(editions.keeps_action("enterprise", action))
            self.assertTrue(editions.keeps_action("business", action))
        for surface in editions.BUSINESS_SURFACES:
            self.assertFalse(editions.keeps_surface("community", surface))
            self.assertTrue(editions.keeps_surface("enterprise", surface))
        self.assertTrue(editions.keeps_action("community", "policy.publish"))
        self.assertTrue(editions.keeps_surface("community", "agents"))

    def test_the_edition_is_read_from_the_engine_and_never_guessed(self):
        ctx = {}
        SEEDER.step_edition(StubApi({("GET", "/v1/server-info"): (200, {"edition": "community"})}), ctx)
        self.assertEqual(ctx["edition"], "community")
        for answer in ((200, {}), (200, {"edition": "mystery"}), (503, {"error": "down"})):
            with self.assertRaisesRegex(SEEDER.SeedError, "edition"):
                SEEDER.step_edition(StubApi({("GET", "/v1/server-info"): answer}), {})

    def test_the_estate_is_refused_outside_the_engine_demo_tenant(self):
        # A loopback URL can still be a tunnel to a real installation. The demo login is minted only by
        # `serve --seed-demo`, and this seeder creates seven accounts with a published password: its
        # presence in the roster is the engine's own statement that this tenant is disposable.
        foreign = StubApi({("GET", "/v1/members"): (
            200, {"items": [{"email": "owner@acme.example"}], "has_more": False})})
        with self.assertRaisesRegex(SEEDER.SeedError, "seed-demo"):
            SEEDER.step_demo_estate(foreign, {})
        demo = StubApi({("GET", "/v1/members"): (
            200, {"items": [{"email": SEEDER.DEMO_EMAIL}], "has_more": False})})
        SEEDER.step_demo_estate(demo, {})

    def test_a_canonical_request_left_in_the_wrong_state_is_an_error(self):
        # The queue can exist and still be wrong: a pending request someone denied, or an approval where
        # the estate says a denial. The second pass used to print the counts and exit 0.
        wrong = []
        for action, _, subject, _, _, _, _ in SEEDER.PENDING_APPROVALS:
            wrong.append({"id": "id-" + subject, "action": action, "subject_ref": subject,
                          "status": "rejected"})
        for action, _, subject, _, _, decision in SEEDER.DECIDED_APPROVALS:
            wrong.append({"id": "id-" + subject, "action": action, "subject_ref": subject,
                          "status": "approved" if decision == "approve" else "rejected"})
        api = StubApi({("GET", "/v1/m/governance/approvals"): (
            200, {"items": wrong, "has_more": False})})
        with self.assertRaisesRegex(SEEDER.SeedError, "pending"):
            SEEDER.step_verify_approvals(api, {})

    def test_an_mcp_gateway_answer_without_servers_is_an_error(self):
        api = StubApi({("GET", "/v1/console/mcp-gateway"): (200, {"version": 1})})
        with self.assertRaisesRegex(SEEDER.SeedError, "servers"):
            SEEDER.step_mcp(api, {})

    def test_an_existing_budget_with_a_different_limit_is_an_error(self):
        name, limit, period, dimension, _ = SEEDER.BUDGETS[0]
        api = StubApi({("GET", "/v1/m/finops/budgets"): (
            200, {"items": [{"name": name, "limit_micro_usd": limit + 1, "period": period,
                             "dimension": dimension}], "has_more": False})})
        with self.assertRaisesRegex(SEEDER.SeedError, "budget"):
            SEEDER.step_budgets(api, {})

    def communications_api(self, channels, inbox, creation=(201, None), deliver=True):
        sent = []
        created = []

        def create(body):
            if creation[0] not in (200, 201):
                return creation
            created.append(body["slug"])
            return 201, {"channel": {"id": "ch-" + body["slug"]}}

        api = StubApi({
            ("GET", "/v1/workspaces"): (200, {"items": [{"id": "ws", "is_default": True}]}),
            ("GET", "/v1/auth/whoami"): (200, {"actor": "user:me-id"}),
            ("GET", "/v1/members"): (200, {"items": [{"email": p[1], "user_id": "u-" + p[1]} for p in SEEDER.PEOPLE],
                                         "has_more": False}),
            ("GET", "/v1/m/sessions/channels"): (200, {"items": [{"slug": s, "id": "ch-" + s} for s in channels],
                                                       "has_more": False}),
            ("POST", "/v1/m/sessions/channels"): create,
            ("GET", "/v1/m/sessions/inbox"): lambda _: (200, {"items": inbox + (
                [{"message": {"channel_id": c, "content": {"subject": s}}} for c, s in sent] if deliver else []),
                "has_more": False}),
            ("POST", "/v1/m/sessions/messages/send"): lambda body: (sent.append(
                (body["channel_id"], body["content"]["subject"])) or (200, {})),
            ("POST", "/v1/auth/login"): (200, {"token": "sender-token"}),
        })
        return api, created, sent

    def test_communications_send_only_what_is_missing(self):
        slugs = [c[0] for c in SEEDER.CHANNELS]
        everything = [{"message": {"channel_id": "ch-" + slug, "content": {"subject": subject}}}
                      for slug, subject, _ in SEEDER.MESSAGES]
        api, created, sent = self.communications_api(slugs, everything)
        SEEDER.step_communications(api, {})
        self.assertEqual((created, sent), ([], []), "a second pass created or sent something")
        # A run that stopped after the first message: the channels exist, one message is missing.
        api, created, sent = self.communications_api(slugs, everything[:-1])
        SEEDER.step_communications(api, {})
        slug, subject, _ = SEEDER.MESSAGES[-1]
        self.assertEqual((created, sent), ([], [("ch-" + slug, subject)]))
        # A run that stopped after the channels: every message is sent.
        api, created, sent = self.communications_api(slugs, [])
        SEEDER.step_communications(api, {})
        self.assertEqual(len(sent), len(SEEDER.MESSAGES))

    def test_a_message_that_never_reaches_the_inbox_is_an_error(self):
        slugs = [c[0] for c in SEEDER.CHANNELS]
        api, _, sent = self.communications_api(slugs, [], deliver=False)
        with self.assertRaisesRegex(SEEDER.SeedError, "inbox does not hold"):
            SEEDER.step_communications(api, {})
        self.assertEqual(len(sent), len(SEEDER.MESSAGES), "the sends were attempted before the check")

    def test_a_missing_channel_is_created_and_its_messages_sent(self):
        api, created, sent = self.communications_api([], [])
        SEEDER.step_communications(api, {})
        self.assertEqual(created, [c[0] for c in SEEDER.CHANNELS])
        self.assertEqual(len(sent), len(SEEDER.MESSAGES))

    def test_an_unavailable_communications_plane_is_an_error_unless_left_out(self):
        unavailable = (503, {"code": "evidence_unavailable"})
        api, _, sent = self.communications_api([], [], creation=unavailable)
        with self.assertRaisesRegex(SEEDER.SeedError, "unavailable"):
            SEEDER.step_communications(api, {})
        self.assertEqual(sent, [])
        api, created, sent = self.communications_api([], [], creation=unavailable)
        SEEDER.step_communications(api, {"no_communications": True})
        self.assertEqual((created, sent), ([], []))
        self.assertEqual(api.calls, [], "a skipped step still called the engine")

    def test_an_approvals_list_that_cannot_be_matched_is_refused(self):
        api = StubApi({("GET", "/v1/m/governance/approvals"): (200, {"items": [{"id": "a", "action": "x"}]})})
        with self.assertRaises(SEEDER.SeedError):
            SEEDER.step_approvals(api, {})

    def test_a_foreign_approval_on_a_canonical_action_is_refused(self):
        # A matching action is not enough: the (action, subject) pair is the estate's identity, so a
        # request for somebody else's subject must stop the seed instead of joining the queue.
        action, _, subject, _, _, _, _ = SEEDER.PENDING_APPROVALS[0]
        api = StubApi({("GET", "/v1/m/governance/approvals"): (200, {"items": [
            {"id": "a", "action": action, "subject_ref": subject + "-other", "status": "pending"}]})})
        with self.assertRaisesRegex(SEEDER.SeedError, "not part of the canonical estate"):
            SEEDER.step_approvals(api, {})

    EDITION_REFUSAL = {"error": {"code": "edition_required", "edition": "business", "capability": "budgets",
                                 "message": "Budget management is part of Olivares AI Business."}}

    def test_a_capability_the_edition_refuses_is_a_skipped_step_on_community_only(self):
        refused = StubApi({("GET", "/v1/m/finops/budgets"): (200, {"items": []}),
                           ("POST", "/v1/m/finops/budgets"): (403, self.EDITION_REFUSAL)})
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            SEEDER.run_step("budgets", SEEDER.step_budgets, refused, {"edition": "community"})
        self.assertEqual(out.getvalue().count("\n"), 1, "a skipped part is one line")
        self.assertIn("budgets: skipped, not in this edition", out.getvalue())
        self.assertIn("part of Olivares AI Business", out.getvalue())
        for edition in ("business", "enterprise", None):
            # A paid edition serves what its seeders write: its refusal is a regression, and an unread
            # edition guesses nothing.
            paid = StubApi({("GET", "/v1/m/finops/budgets"): (200, {"items": []}),
                            ("POST", "/v1/m/finops/budgets"): (403, self.EDITION_REFUSAL)})
            with self.subTest(edition=edition), self.assertRaisesRegex(SEEDER.SeedError, "refused it"):
                SEEDER.run_step("budgets", SEEDER.step_budgets, paid, {"edition": edition})

    def test_no_step_takes_a_501_for_the_edition(self):
        refusal = {"error": {"code": "module_error", "message": "FinOps is a Business feature"}}
        old = StubApi({("GET", "/v1/m/finops/budgets"): (200, {"items": []}),
                       ("POST", "/v1/m/finops/budgets"): (501, refusal)})
        with self.assertRaisesRegex(SEEDER.SeedError, "501"):
            SEEDER.run_step("budgets", SEEDER.step_budgets, old, {"edition": "community"})

    def test_a_refusal_other_than_the_edition_is_not_skipped(self):
        for status, code in ((403, "forbidden"), (403, "password_change_required"), (401, "unauthorized")):
            api = StubApi({("GET", "/v1/m/skills/packs"): (200, {"items": [], "has_more": False}),
                           ("POST", "/v1/m/skills/packs"): (status, {"error": {"code": code}})})
            with self.subTest(code=code), self.assertRaises(SEEDER.SeedError) as caught:
                SEEDER.run_step("skills", SEEDER.step_skills, api,
                                {"edition": "community", "workspaces": {"payments-api": "ws"}})
            self.assertNotIsInstance(caught.exception, SEEDER.EditionRefusal)

    def test_budgets_read_a_module_that_is_not_enabled_as_nothing_to_seed(self):
        off = StubApi({("GET", "/v1/m/finops/budgets"): (404, {"error": {"code": "module_not_enabled"}})})
        SEEDER.step_budgets(off, {})
        for status in (401, 403, 500, 501, 503):
            broken = StubApi({("GET", "/v1/m/finops/budgets"): (status, {"error": {"code": "x"}})})
            with self.subTest(status=status), self.assertRaises(SEEDER.SeedError):
                SEEDER.step_budgets(broken, {})

    def test_a_session_that_exists_and_did_not_finish_is_an_error(self):
        name = first_finished("claude")["name"]
        api = StubApi({("GET", "/v1/m/sessions/runs"): (200, {"items": [{"name": name, "state": "running"}]}),
                       ("POST", "/v1/auth/login"): lambda body: (200, {"token": "token-" + body["email"]}),})
        with self.assertRaises(SEEDER.SeedError):
            SEEDER.step_sessions(api, {"workspaces": {}, "profiles": {}, "templates": {}})

    def test_a_live_row_that_holds_or_lingers_in_the_wrong_state_is_an_error(self):
        hold = next(s for s in seeded() if s.get("ending") == "hold")
        linger = next(s for s in seeded() if s.get("ending") == "linger")
        for s, wrong in ((hold, "idle"), (linger, "running")):
            api = StubApi({("GET", "/v1/m/sessions/runs"): (200, {"items": [
                {"name": s["name"], "run_ref": "run-1", "state": wrong}], "has_more": False}),
                ("POST", "/v1/auth/login"): lambda body: (200, {"token": "token-" + body["email"]}),})
            with self.subTest(name=s["name"]), self.assertRaisesRegex(SEEDER.SeedError, "leaves it"):
                SEEDER.step_sessions(api, {"workspaces": {}, "profiles": {}, "templates": {}})

    def test_a_live_row_the_plane_did_not_launch_is_an_error(self):
        # The home merges every observed row with the runs, so a row another source wrote (serve
        # --seed-demo) is counted beside the canonical eighteen and moves $6.84.
        def api_with(live):
            runs = []
            for s in seeded():
                runs.append({"name": s["name"], "run_ref": "run-" + s["name"],
                             "cost_micro_usd": s.get("cost_micro_usd"),
                             "state": ("running" if s.get("ending") == "hold" else
                                       "idle" if s.get("ending") == "linger" else "stopped"),
                             "exit_code": 0,
                             "provider_profile_ref": "profile-" + s["profile"],
                             "workspace_ref": "ws-" + s["folder"],
                             "claude_session_id": "sid-" + s["name"]})
            return StubApi({
                ("GET", "/v1/m/sessions/runs"): (200, {"items": runs, "has_more": False}),
                ("GET", "/v1/m/sessions/live"): (200, {"items": live, "has_more": False}),
                ("POST", "/v1/auth/login"): lambda body: (200, {"token": "token-" + body["email"]}),
            })
        managed = [{"live_ref": "live-" + s["name"], "attribution": "managed",
                    "run_ref": "run-" + s["name"], "session_ref": "sid-" + s["name"],
                    "cc_state": "running" if s.get("ending") in ("hold", "linger") else "ended"}
                   for s in seeded()]
        ctx = {
            "workspaces": {name: "ws-" + folder for name, (folder, _, _) in SEEDER.WORKSPACES.items()},
            "profiles": {p["key"]: "profile-" + p["key"] for p in SEEDER.PROFILES},
            "templates": {},
        }
        SEEDER.step_sessions(api_with(managed), ctx)
        legacy = managed + [{"live_ref": "live-demo", "attribution": "legacy",
                             "session_ref": "sess-coder-7a3f", "cc_state": "active"}]
        with self.assertRaisesRegex(SEEDER.SeedError, "outside the canonical estate"):
            SEEDER.step_sessions(api_with(legacy), ctx)

    def sessions_api(self, cost):
        """The canonical runs, each with what `cost(session)` makes of its cost field: a run answer drops
        the field for a reader without finops:spend:read (modules/sessions/run_money.go)."""
        runs, live = [], []
        for s in seeded():
            run = {"name": s["name"], "run_ref": "run-" + s["name"],
                   "state": ("running" if s.get("ending") == "hold" else
                             "idle" if s.get("ending") == "linger" else "stopped"),
                   "exit_code": 0, "provider_profile_ref": "profile-" + s["profile"],
                   "workspace_ref": "ws-" + s["folder"], "claude_session_id": "sid-" + s["name"]}
            run.update(cost(s))
            runs.append(run)
            live.append({"live_ref": "live-" + s["name"], "attribution": "managed", "run_ref": "run-" + s["name"],
                         "session_ref": "sid-" + s["name"]})
        api = StubApi({
            ("GET", "/v1/m/sessions/runs"): (200, {"items": runs, "has_more": False}),
            ("GET", "/v1/m/sessions/live"): (200, {"items": live, "has_more": False}),
            ("POST", "/v1/auth/login"): lambda body: (200, {"token": "token-" + body["email"]}),
        })
        ctx = {"workspaces": {name: "ws-" + folder for name, (folder, _, _) in SEEDER.WORKSPACES.items()},
               "profiles": {p["key"]: "profile-" + p["key"] for p in SEEDER.PROFILES}, "templates": {}}
        return api, ctx

    def test_a_launcher_who_may_not_read_money_reads_no_cost_and_that_is_no_mismatch(self):
        editors = {display for display, _, role in SEEDER.PEOPLE if role == "editor"}
        owner = {p["key"]: p["owner"] for p in SEEDER.PROFILES}

        def cost(s):
            if owner[s["profile"]] in editors:
                return {}
            return {"cost_micro_usd": s.get("cost_micro_usd")}

        api, ctx = self.sessions_api(cost)
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            SEEDER.step_sessions(api, ctx)
        self.assertIn("13 finished, 10 live", out.getvalue())

        def wrong(s):
            got = cost(s)
            if got and s["name"] == "Nightly dependency audit":
                got = {"cost_micro_usd": 1}
            return got

        api, ctx = self.sessions_api(wrong)
        with self.assertRaisesRegex(SEEDER.SeedError, "reports cost 1"):
            SEEDER.step_sessions(api, ctx)

    def test_a_priced_run_the_administrator_launched_must_carry_its_cost(self):
        # The administrator reads money (finops:spend:read): a priced run of its own that answers without a
        # cost is lost money, never «a reader who may not see it». With no cost anywhere the check must fail.
        api, ctx = self.sessions_api(lambda s: {})
        with self.assertRaisesRegex(SEEDER.SeedError, "the administrator launched it"):
            SEEDER.step_sessions(api, ctx)
        owner = {p["key"]: p["owner"] for p in SEEDER.PROFILES}

        def lost(s):
            if s["name"] == "Refactor cart totals in checkout":
                return {}
            return {"cost_micro_usd": s.get("cost_micro_usd")} if owner[s["profile"]] == SEEDER.ADMIN else {}

        api, ctx = self.sessions_api(lost)
        with self.assertRaisesRegex(SEEDER.SeedError, "Refactor cart totals in checkout"):
            SEEDER.step_sessions(api, ctx)

    def test_only_the_steps_an_edition_may_refuse_are_skipped(self):
        def refused(api, ctx):
            raise SEEDER.EditionRefusal("x: The thing is part of Olivares AI Engineer.")

        for name in sorted(SEEDER.EDITION_STEPS):
            with self.subTest(step=name), contextlib.redirect_stdout(io.StringIO()):
                SEEDER.run_step(name, refused, None, {"edition": "community"})
        # The steps EDITIONS.md places in Community: an edition refusal there is a defect of the engine, and a
        # thinner estate with one log line would hide it.
        for name in ("edition", "estate", "modules", "providers", "people", "profiles", "workspaces",
                     "folder-grants", "core-workspaces", "policies", "sessions", "approvals", "backups",
                     "vault", "access-map", "verify-approvals"):
            with self.subTest(step=name), self.assertRaises(SEEDER.SeedError):
                SEEDER.run_step(name, refused, None, {"edition": "community"})
        self.assertEqual(set(SEEDER.EDITION_STEPS) | {"edition", "estate", "modules", "providers", "people",
                                                      "profiles", "workspaces", "folder-grants", "core-workspaces",
                                                      "policies", "sessions", "approvals", "backups",
                                                      "vault", "access-map", "verify-approvals"},
                         {name for name, _ in SEEDER.STEPS}, "a step is in neither list")

    def test_an_unpriced_run_never_reads_as_a_cost_of_zero(self):
        # The OpenCode session reports no cost: its answer carries none, never 0.
        api, ctx = self.sessions_api(lambda s: {"cost_micro_usd": 0 if s.get("cost_micro_usd") is None
                                                else s.get("cost_micro_usd")})
        with self.assertRaisesRegex(SEEDER.SeedError, "reports cost 0"):
            SEEDER.step_sessions(api, ctx)

    def test_an_unreachable_engine_names_itself(self):
        proc = subprocess.run([sys.executable, "-I", str(ROOT / "scripts" / "seed-demo-dataset.py"),
                               "http://127.0.0.1:9", "-", "tenant", tempfile.gettempdir()],
                              capture_output=True, text=True, timeout=30,
                              env={"PATH": os.environ.get("PATH", ""), "OLIVARES_TOKEN": "demo-token-for-the-test"})
        self.assertEqual(proc.returncode, 1)
        self.assertIn("did not answer", proc.stderr)
        self.assertNotIn("Traceback", proc.stderr)


class GrokSignInMarker(unittest.TestCase):
    """Grok Build's sign-in is the presence of auth.json in its home (agenttoolsapi/signin.go): the seeder writes a
    placeholder there, which holds no token, and the engine only checks that it exists."""

    def test_the_engine_reads_grok_builds_sign_in_as_the_file_and_never_opens_it(self):
        signin = (ROOT / "cmd" / "olivares" / "internal" / "agenttoolsapi" / "signin.go").read_text(encoding="utf8")
        self.assertIn('os.Lstat(filepath.Join(configDir, "auth.json"))', signin)
        grok = next(p for p in SEEDER.PROFILES if p["driver"] == "grok")
        self.assertEqual(grok["marker"], "auth.json")
        self.assertFalse(SEEDER.own_login(grok), "the marker is written in a home this script owns")

    def test_the_marker_is_written_once_owner_only_and_holds_no_token(self):
        with tempfile.TemporaryDirectory() as root:
            config, _ = SEEDER.home_for({"root": root}, "grok-admin", "grok")
            self.assertEqual(os.path.basename(config), ".grok")
            SEEDER.write_marker(config, "auth.json")
            path = os.path.join(config, "auth.json")
            self.assertEqual(os.stat(path).st_mode & 0o777, 0o600)
            with open(path, encoding="utf8") as fh:
                self.assertEqual(json.load(fh), SEEDER.MARKER)
            SEEDER.write_marker(config, "auth.json")  # a second run keeps the file
            os.remove(path)
            os.symlink("/etc/hostname", path)
            with self.assertRaises(SEEDER.SeedError):
                SEEDER.write_marker(config, "auth.json")


class VaultAndAccessMap(unittest.TestCase):
    """The administrator's vault is seeded through the secrets routes the Vault page uses, with values made at seed
    time and never shown; the access map is read back where it runs, since nothing writes it."""

    def vault_engine(self):
        store, reveals = {}, []

        def put(body):
            entry = store.setdefault(body["name"], {"name": body["name"]})
            if body["value"]:
                entry["hint"] = json.loads(body["value"])["type"] + ("+totp" if json.loads(body["value"]).get("totp")
                                                                      and json.loads(body["value"])["type"] == "login" else "")
                entry["value"] = body["value"]
            entry["description"] = body["description"]
            return 200, {k: v for k, v in entry.items() if k != "value"}

        def reveal(body):
            reveals.append(body["name"])
            store[body["name"]]["last_used_at"] = "2000-01-01T00:00:00Z"
            return 200, {"name": body["name"], "value": store[body["name"]]["value"]}
        listed = lambda body: (200, {"secrets": [{k: v for k, v in e.items() if k != "value"} for e in store.values()],
                                     "sealer_available": True})
        api = StubApi({("GET", "/v1/auth/whoami"): (200, {"user_id": "usr_admin"}),
                       ("POST", "/v1/console/secrets/reveal"): reveal,
                       ("GET", "/v1/console/secrets"): listed, ("PUT", "/v1/console/secrets"): put})
        return api, store, reveals

    def test_the_vault_holds_five_items_with_fresh_values_and_one_opened_once(self):
        api, store, reveals = self.vault_engine()
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            SEEDER.step_vault(api, {})
        self.assertEqual(sorted(store), sorted("vault/usr_admin/" + label for label, _, _, _ in SEEDER.VAULT_ITEMS))
        kinds = {json.loads(e["value"])["type"] for e in store.values()}
        self.assertEqual(kinds, {"login", "totp", "note"})
        self.assertEqual(reveals, ["vault/usr_admin/" + SEEDER.VAULT_OPENED])
        for entry in store.values():
            item = json.loads(entry["value"])
            for secret in (item.get("password"), item.get("totp")):
                if secret:
                    self.assertNotIn(secret, out.getvalue(), "a vault value reached the output")
                    self.assertNotIn(secret, (ROOT / "scripts" / "seed-demo-dataset.py").read_text(encoding="utf8"))
        # Every write went through the tenant scope the Vault page reads (vault/api.ts TENANT_SCOPE).
        self.assertTrue(all(m != "PUT" or p == "/v1/console/secrets" for m, p, _ in api.calls))
        first = {name: e["value"] for name, e in store.items()}
        with contextlib.redirect_stdout(io.StringIO()):
            SEEDER.step_vault(api, {})
        self.assertEqual({name: e["value"] for name, e in store.items()}, first, "a second run replaced a value")
        self.assertEqual(len(reveals), 1, "a second run opened the item again")

    def test_no_vault_item_text_would_fail_a_capture_check(self):
        for label, kind, description, fields in SEEDER.VAULT_ITEMS:
            with self.subTest(item=label):
                self.assertRegex(label, r"^[A-Za-z0-9._-]{1,128}$")  # the secret store's name rule
                self.assertIn(kind, ("login", "note", "totp"))
                for text in (label, description, fields.get("username", ""), fields.get("note", "")):
                    self.assertNotRegex(text, r"[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+", "an address on screen")
                    for pattern in PLACEHOLDER + DATES:
                        self.assertIsNone(pattern.search(text), text)

    def test_the_access_map_is_read_only_where_it_runs_and_an_empty_one_stops_the_seed(self):
        modules = lambda running: (200, {"modules": [{"name": "accessmap", "running": running}]})
        api = StubApi({("GET", "/v1/console/modules"): modules(False)})
        with contextlib.redirect_stdout(io.StringIO()) as out:
            SEEDER.step_access_map(api, {})
        self.assertIn("not running", out.getvalue())
        api = StubApi({("GET", "/v1/console/modules"): modules(True),
                       ("GET", "/v1/m/accessmap/graph"): (200, {"nodes": [], "edges": [], "has_more": False})})
        with self.assertRaisesRegex(SEEDER.SeedError, "no edge"):
            SEEDER.step_access_map(api, {})
        api = StubApi({("GET", "/v1/console/modules"): modules(True),
                       ("GET", "/v1/m/accessmap/graph"): (200, {"nodes": [{}, {}], "edges": [{}], "has_more": False}),
                       ("GET", "/v1/m/accessmap/drift"): (200, {"unused_count": 1, "unexpected_count": 0})})
        with contextlib.redirect_stdout(io.StringIO()) as out:
            SEEDER.step_access_map(api, {})
        self.assertIn("2 nodes, 1 edges", out.getvalue())
        self.assertTrue(all(m == "GET" for m, _, _ in api.calls), "the access map has no write route")


class ShowcaseOrder(unittest.TestCase):
    """The estate leads with Claude Code and Antigravity, then OpenCode, Kimi Code, Codex, Grok Build, Qwen Code,
    DeepSeek and Mistral Vibe: the order every list that keeps creation order shows, and the reverse of the order
    its sessions are launched in."""

    def test_the_tools_the_stand_ins_play_are_the_showcase_order(self):
        self.assertEqual(SEEDER.TOOL_PRIORITY, ("claude", "antigravity", "opencode", "kimi-code", "codex", "grok",
                                                "qwen-code", "deepseek", "mistral-vibe"))
        self.assertEqual(set(SEEDER.TOOL_PRIORITY), {SEEDER.showcase(s) for s in seeded()})
        self.assertEqual(tuple(t for t in SEEDER.TOOL_PRIORITY if t != "deepseek"), CANONICAL_TOOLS)
        build = load("build_demo_tools_under_test", "demo-tools/build-demo-tools.py")
        self.assertEqual(build.TOOLS, CANONICAL_TOOLS, "the stand-ins are built in another order")
        rank = lambda p: SEEDER.TOOL_PRIORITY.index("deepseek" if p.get("provider") == "deepseek" else p["driver"])
        ranks = [rank(p) for p in SEEDER.PROFILES]
        self.assertEqual(ranks, sorted(ranks), "a profile is made before a tool that leads it")
        self.assertEqual(tuple(key for key, _, _, _ in SEEDER.PROVIDERS),
                         ("anthropic", "gemini", "openai", "deepseek", "ollama"))

    def test_the_newest_sessions_are_claude_code_then_antigravity(self):
        order = SEEDER.launch_order(seeded())
        self.assertEqual(sorted(s["name"] for s in order), sorted(s["name"] for s in seeded()))
        ranks = [SEEDER.TOOL_PRIORITY.index(SEEDER.showcase(s)) for s in order]
        self.assertEqual(ranks, sorted(ranks, reverse=True), "a leading tool is launched before a later one")
        self.assertEqual(order[-1]["tool"], "claude")
        newest_other = next(s for s in reversed(order) if s["tool"] != "claude")
        self.assertEqual(newest_other["tool"], "antigravity")
        # The newest session of each place, read from the top of the list down, follows the showcase order.
        firsts = []
        for s in reversed(order):
            if SEEDER.showcase(s) not in firsts:
                firsts.append(SEEDER.showcase(s))
        self.assertEqual(tuple(firsts), SEEDER.TOOL_PRIORITY)
        # Each place's sessions keep the recorded order.
        for place in SEEDER.TOOL_PRIORITY:
            self.assertEqual([s["name"] for s in order if SEEDER.showcase(s) == place],
                             [s["name"] for s in seeded() if SEEDER.showcase(s) == place])

    def test_the_sessions_step_launches_in_that_order(self):
        class Stop(Exception):
            pass

        seen = []

        def record(sessions):
            seen.append([s["name"] for s in sessions])
            raise Stop

        api = StubApi({("GET", "/v1/m/sessions/runs"): (200, {"items": [], "has_more": False}),
                       ("POST", "/v1/auth/login"): lambda body: (200, {"token": "token-" + body["email"]})})
        original = SEEDER.launch_order
        SEEDER.launch_order = record
        try:
            with self.assertRaises(Stop):
                SEEDER.step_sessions(api, {"workspaces": {}, "profiles": {}, "templates": {}})
        finally:
            SEEDER.launch_order = original
        self.assertEqual(sorted(seen[0]), sorted(s["name"] for s in seeded()))


class FolderGrants(unittest.TestCase):
    """From Engineer up a person below an administrator reaches a registered folder only through a grant
    (modules/governance/access_adoption.go), and a folder registered after default-deny began is adopted by
    nobody: the Business seed stopped at a member's launch with 403 «you do not have this right on the
    folder». The dataset grants each person the folders their sessions work in, before the sessions."""

    PEOPLE_IDS = {email: "user-" + email.split("@")[0] for _, email, _ in CANONICAL_PEOPLE}

    def expected(self):
        roles = {display: role for display, _, role in CANONICAL_PEOPLE}
        return {(SEEDER.person_email(owner), folder)
                for _, _, folder, owner, _, _ in CANONICAL_SESSIONS.values() if roles.get(owner) == "editor"}

    def engine(self, grants=None, readback=True):
        grants = [] if grants is None else grants
        posted = []

        def create(body):
            posted.append(body)
            if readback:
                grants.append(dict(body, id="grant-%d" % len(grants)))
            return 201, dict(body, id="grant-new")

        members = [{"email": email, "user_id": uid} for email, uid in self.PEOPLE_IDS.items()]
        members.append({"email": SEEDER.DEMO_EMAIL, "user_id": "user-demo"})
        api = StubApi({("GET", "/v1/members"): (200, {"items": members}),
                       ("GET", "/v1/m/governance/rbac/grants"): lambda body: (200, {"items": list(grants)}),
                       ("POST", "/v1/m/governance/rbac/grants"): create})
        ctx = {"licensed_edition": "business",
               "folder_resources": {name: "resource-" + name for name in SEEDER.WORKSPACES}}
        return api, ctx, posted

    def run_step(self, api, ctx):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            SEEDER.step_folder_grants(api, ctx)
        return out.getvalue()

    def test_each_person_is_granted_the_folders_their_sessions_work_in(self):
        api, ctx, posted = self.engine()
        said = self.run_step(api, ctx)
        by_user = {uid: email for email, uid in self.PEOPLE_IDS.items()}
        got = {(by_user[b["subject_ref"]], b["scope_ref"].removeprefix("resource-")) for b in posted}
        self.assertEqual(got, self.expected())
        self.assertEqual(len(posted), len(got), "a folder was granted to a person twice")
        for body in posted:
            self.assertEqual((body["subject_kind"], body["role"], body["scope_tree"]), ("user", "editor", "folder"))
            self.assertTrue(body["note"])
        # An administrator reaches every folder: Emma Carter and the demo administrator are granted nothing.
        granted = {b["subject_ref"] for b in posted}
        self.assertNotIn(self.PEOPLE_IDS["emma.carter@larkspur.example"], granted)
        self.assertNotIn("user-demo", granted)
        self.assertIn("folder grants:", said)

    def test_a_second_run_grants_nothing_again(self):
        grants = []
        api, ctx, posted = self.engine(grants)
        self.run_step(api, ctx)
        first = len(posted)
        self.run_step(api, ctx)
        self.assertEqual(len(posted), first, "a second run granted a folder again")

    def test_a_grant_that_does_not_read_back_stops_the_seed(self):
        api, ctx, _ = self.engine(readback=False)
        with self.assertRaisesRegex(SEEDER.SeedError, "did not read back"):
            self.run_step(api, ctx)

    def test_a_refused_grant_is_reported_with_the_engines_answer(self):
        api, ctx, _ = self.engine()
        api.routes[("POST", "/v1/m/governance/rbac/grants")] = (403, {"error": {"code": "forbidden",
                                                                                "message": "no delegation authority"}})
        with self.assertRaisesRegex(SEEDER.SeedError, "no delegation authority"):
            self.run_step(api, ctx)

    def test_a_folder_without_its_resource_id_stops_the_seed(self):
        api, ctx, posted = self.engine()
        ctx["folder_resources"]["payments-api"] = None
        with self.assertRaisesRegex(SEEDER.SeedError, "payments-api reads back without the resource_id"):
            self.run_step(api, ctx)

    def test_community_grants_nothing_and_asks_nothing(self):
        for licensed in ("community", None):
            with self.subTest(licensed=licensed):
                api = StubApi({})  # any call fails the case
                said = self.run_step(api, {"licensed_edition": licensed, "edition": "community"})
                self.assertIn("none on community", said)
                self.assertEqual(api.calls, [])

    def test_engineer_and_above_grant_folders(self):
        for licensed in ("engineer", "business", "enterprise"):
            with self.subTest(licensed=licensed):
                self.assertTrue(DEMO_EDITION.grants_folders(licensed))
        self.assertFalse(DEMO_EDITION.grants_folders("community"))

    def test_the_license_is_read_from_server_info_not_the_build(self):
        self.assertEqual(DEMO_EDITION.licensed_edition_of(
            {"edition": "enterprise", "licensed_edition": "business"}, "enterprise"), "business")
        self.assertEqual(DEMO_EDITION.licensed_edition_of({"edition": "community"}, "community"), "community")
        with self.assertRaises(ValueError):
            DEMO_EDITION.licensed_edition_of({"licensed_edition": "platinum"}, "enterprise")
        api = StubApi({("GET", "/v1/server-info"): (200, {"edition": "enterprise", "licensed_edition": "business"})})
        ctx = {}
        with contextlib.redirect_stdout(io.StringIO()):
            SEEDER.step_edition(api, ctx)
        self.assertEqual((ctx["edition"], ctx["licensed_edition"]), ("enterprise", "business"))

    def test_the_grants_come_after_the_people_and_folders_and_before_the_sessions(self):
        order = [name for name, _ in SEEDER.STEPS]
        for first, then in (("people", "folder-grants"), ("workspaces", "folder-grants"),
                            ("folder-grants", "sessions")):
            self.assertLess(order.index(first), order.index(then), "%s must come before %s" % (first, then))


class LiveSnapshotCommand(unittest.TestCase):
    def test_pending_human_approvals_have_no_session_reference(self):
        script = (ROOT / "scripts" / "test-demo-dataset-live.sh").read_text(encoding="utf8")
        program = re.search(r"<<'PY'\n(.*?)\nPY\n", script, re.S).group(1)
        # Exercise the snapshot's queue validation without launching the sixteen sessions.
        queue_check = program[program.index("COMMUNITY_QUEUE ="):]
        approvals = [
            {"action": action, "subject_ref": subject, "status": "pending"}
            for action, _, subject, *_ in SEEDER.PENDING_APPROVALS
            if SEEDER.keeps_action("community", action)
        ] + [
            {"action": action, "subject_ref": subject,
             "status": "approved" if decision == "approve" else "rejected"}
            for action, _, subject, _, _, decision in SEEDER.DECIDED_APPROVALS
            if SEEDER.keeps_action("community", action)
        ]
        def check():
            exec(compile(queue_check, "live-snapshot-queue", "exec"), {
                "edition": "community", "problems": [], "sys": sys,
                "get": lambda path: {"items": approvals},
                "live_rows": [], "run_refs": set(),
            })
        check()
        approvals[0]["session_ref"] = "unowned-session"
        with mock.patch("sys.stderr", new_callable=io.StringIO) as errors:
            with self.assertRaises(SystemExit) as stopped:
                check()
        self.assertEqual(stopped.exception.code, 1)
        self.assertIn("impersonates a session", errors.getvalue())

    def test_snapshot_passes_bearer_through_environment_only(self) -> None:
        script = (ROOT / "scripts" / "test-demo-dataset-live.sh").read_text(encoding="utf8")
        snapshot = script.split("snapshot() {", 1)[1].split("\nPY\n}\n", 1)[0] + "\nPY\n"
        # Observe the interpreter boundary without starting an engine or sending a credential.
        # The synthetic marker is deliberately safe to expose on the RED version's argv.
        probe = """python3() {
          printf '%s\\n' "${OLIVARES_TOKEN:-}"
          printf '%s\\n' "$@"
          cat >/dev/null
        }
        TOKEN=synthetic-snapshot-bearer
        PORT=12345
        TENANT=snapshot-tenant
        ROOT=/repo
        WORK=/work
        snapshot() { """ + snapshot + """
        }
        snapshot
        """
        result = subprocess.run(["bash", "-eu", "-c", probe], capture_output=True,
                                text=True, timeout=10, env={"PATH": os.environ.get("PATH", "")})
        self.assertEqual(result.returncode, 0, result.stderr)
        received = result.stdout.splitlines()
        self.assertEqual(received[1:], ["-I", "-", "12345", "snapshot-tenant",
                                        "/repo/scripts/demo-tools/conversations.json",
                                        "/work/dataset", "/repo/scripts/lib"],
                         "only the port, tenant, the canonical session table, the dataset root and the "
                         "shared redactor path may reach interpreter argv")
        self.assertEqual(received[0], "synthetic-snapshot-bearer", "bearer missing from environment")


class ErrorBodyClip(unittest.TestCase):
    TOKEN = "synthetic-bearer-" + "ABCDEFGHJKLMNPQRSTUVWXYZ" * 2

    def test_a_secret_the_clip_would_cut_is_redacted_before_it_is_cut(self):
        # The engine writes the error body. Cut at 300 characters first, a token that straddles the
        # limit keeps its first half and no longer equals the remembered secret.
        token = self.TOKEN

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                body = ("x" * 250 + token).encode()
                self.send_response(502)
                self.send_header("Content-Type", "text/plain")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            api = SEEDER.Api("http://127.0.0.1:%d" % server.server_port, "t", "tenant")
            SEEDER._REDACT.recuerda(token)
            with self.assertRaises(SEEDER.SeedError) as caught:
                api.ok("probe", "GET", "/v1/x")
        finally:
            server.shutdown()
            server.server_close()
        printed = SEEDER._REDACT(str(caught.exception))
        self.assertIn("HTTP 502", printed)
        self.assertNotIn(token[:20], printed, "half of a cut token reached the terminal")


    def test_every_dataset_error_site_redacts_before_it_cuts(self):
        token = self.TOKEN
        SEEDER._REDACT.recuerda(token)

        def body(limit):
            # `{"detail": "` is 12 characters; the token then starts 30 characters before the cut.
            return {"detail": "x" * (limit - 42) + token}

        budgets = "/v1/m/finops/budgets"
        sites = {
            "ok": lambda: StubApi({("POST", "/v1/x"): (500, body(300))}).ok("probe", "POST", "/v1/x"),
            "items": lambda: StubApi({("GET", "/v1/x"): (200, body(200))}).items("probe", "/v1/x"),
            "budgets read": lambda: SEEDER.step_budgets(
                StubApi({("GET", budgets): (500, body(300))}), {"edition": "community"}),
            "budget create": lambda: SEEDER.step_budgets(
                StubApi({("GET", budgets): (200, {"items": []}), ("POST", budgets): (500, body(300))}),
                {"edition": "community"}),
        }
        for name, run in sites.items():
            with self.subTest(site=name):
                with self.assertRaises(SEEDER.SeedError) as caught:
                    run()
                self.assertNotIn(token[:20], SEEDER._REDACT(str(caught.exception)),
                                 "half of a cut token reached the terminal")
        detail = SEEDER.run_detail(StubApi({("GET", "/v1/m/sessions/runs/"): (500, body(200))}), "ref")
        self.assertNotIn(token[:20], SEEDER._REDACT(detail), "run_detail printed half of a cut token")

    def refusing(self, body):
        def refuse(req, timeout):
            raise urllib.error.HTTPError(req.full_url, 502, "bad gateway", {}, io.BytesIO(body.encode()))
        return refuse

    def test_the_sibling_seeders_redact_an_error_body_before_cutting_it(self):
        # The adoption and volume seeders cut the engine's error body the same way before they printed it.
        token = self.TOKEN
        otlp = load("seed_adoption_otlp_under_test", "seed-adoption-otlp.py")
        otlp._RED.recuerda(token)
        with mock.patch.object(otlp, "abre", self.refusing("x" * 170 + token)):
            _, text = otlp.postear("http://127.0.0.1:1/v1/x", {})
        self.assertNotIn(token[:20], text, "half of a cut token left the OTLP seeder")
        volume = load("seed_estate_volume_under_test", "seed-estate-volume.py")
        motor = volume.Motor("http://127.0.0.1:1", "t", "tenant")
        volume.redacta.recuerda(token)
        with mock.patch.object(volume, "abre", self.refusing("x" * 270 + token)):
            _, body = motor._pide("/v1/x")
        self.assertNotIn(token[:20], volume.redacta(body), "half of a cut token left the volume seeder")
        motor._pide = lambda ruta, cuerpo=None, metodo="GET": (500, "x" * 90 + token)
        _, why = motor.listar("/v1/x", "items")
        self.assertNotIn(token[:20], volume.redacta(why), "half of a cut token reached a list refusal")
        verify = load("verify_seed_payloads_under_test", "verify-seed-payloads.py")
        verify.redacta.recuerda(token)
        for name, answer in (("a plain body", "x" * 130 + token),
                             ("an error message", json.dumps({"error": {"message": "x" * 170 + token}}))):
            with self.subTest(verifier=name):
                self.assertNotIn(token[:20], verify.redacta(verify.mensaje(answer)),
                                 "half of a cut token reached the verifier's message")


class LiveSnapshotEditionGate(unittest.TestCase):
    """The live test's snapshot program takes 403 edition_required as «not in this edition» only on
    Community, and never takes a 501 for the edition."""

    REFUSAL = {"error": {"code": "edition_required", "edition": "business", "capability": "budgets",
                         "message": "Budget management is part of Olivares AI Business."}}

    def snapshot_lines(self, edition, budgets=None):
        proc = self.run_snapshot(edition, {"/v1/m/finops/budgets": budgets or (403, self.REFUSAL)})
        return [line for line in proc.stdout.splitlines() if line.startswith("budgets")]

    def run_snapshot(self, edition, answers):
        """The live test's snapshot program against a fake engine: every list is empty but the paths in
        `answers` (path -> (status, body))."""
        script = (ROOT / "scripts" / "test-demo-dataset-live.sh").read_text(encoding="utf8")
        program = re.search(r"<<'PY'\n(.*?)\nPY\n", script, re.S).group(1)

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                path = self.path.split("?")[0]
                code, answer = 200, {"items": [], "servers": []}
                if path == "/v1/server-info":
                    answer = {"edition": edition}
                elif path in answers:
                    code, answer = answers[path]
                payload = json.dumps(answer).encode()
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def do_POST(self):
                # The people sign in to read their own logins and sessions.
                self.rfile.read(int(self.headers.get("Content-Length") or 0))
                payload = json.dumps({"token": "person-token"}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def log_message(self, *args):
                pass

        server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with tempfile.TemporaryDirectory() as tmp:
                proc = subprocess.run(
                    [sys.executable, "-I", "-c", program, str(server.server_port), "tenant",
                     str(ROOT / "scripts" / "demo-tools" / "conversations.json"), tmp,
                     str(ROOT / "scripts" / "lib")],
                    capture_output=True, text=True, timeout=60,
                    env={"PATH": os.environ.get("PATH", ""), "OLIVARES_TOKEN": "synthetic-token"})
        finally:
            server.shutdown()
            server.server_close()
        return proc

    def test_a_community_engine_may_refuse_budgets_as_not_in_this_edition(self):
        self.assertEqual([line.split()[1] for line in self.snapshot_lines("community")], ["n/a"])

    def test_a_paid_engine_refusing_budgets_is_a_finding(self):
        for edition in ("business", "enterprise"):
            with self.subTest(edition=edition):
                self.assertEqual(self.snapshot_lines(edition), ["budgets    ?"])

    def test_a_501_is_never_the_edition(self):
        old = (501, {"error": "FinOps is a Business feature"})
        self.assertEqual(self.snapshot_lines("community", budgets=old), ["budgets    ?"])

    def test_a_refusal_that_only_mentions_edition_required_is_a_finding(self):
        # The refusal is read by its error.code. A 403 whose code is another one is a finding on Community
        # too, even when its message says the words.
        mention = (403, {"error": {"code": "forbidden", "message": "edition_required"}})
        self.assertEqual(self.snapshot_lines("community", budgets=mention), ["budgets    ?"])

    def canonical_runs(self, without_cost=()):
        """One run per canonical session in the state the estate leaves it, with its canonical cost; a run
        that reported no cost, or one named in `without_cost`, answers without the field."""
        runs = []
        for s in seeded():
            ending = s.get("ending", "exit")
            run = {"name": s["name"], "run_ref": "run-" + s["name"], "exit_code": 0,
                   "state": "running" if ending == "hold" else "idle" if ending == "linger" else "stopped"}
            if s.get("cost_micro_usd") is not None and s["name"] not in without_cost:
                run["cost_micro_usd"] = s["cost_micro_usd"]
            runs.append(run)
        return (200, {"items": runs})

    def test_the_live_checker_requires_the_administrators_priced_run_to_carry_its_cost(self):
        lost = "the administrator launched it and reads no cost"
        name = "Refactor cart totals in checkout"
        self.assertEqual(SEEDER.PROFILES[[p["key"] for p in SEEDER.PROFILES].index("claude-admin")]["owner"],
                         SEEDER.ADMIN)
        proc = self.run_snapshot("community", {"/v1/m/sessions/runs": self.canonical_runs(without_cost=(name,))})
        self.assertIn("%s: %s" % (name, lost), proc.stderr)
        self.assertNotEqual(proc.returncode, 0)
        proc = self.run_snapshot("community", {"/v1/m/sessions/runs": self.canonical_runs()})
        self.assertNotIn(lost, proc.stderr, "a run that carries its cost was reported as lost money")


class EngineLogRedaction(unittest.TestCase):
    """The failure paths show engine logs; the first-boot token in them must not reach the terminal."""

    MARKER = "synthetic-first-boot-token-0123456789"

    def make_log(self, directory: str) -> Path:
        log = Path(directory) / "engine.log"
        log.write_text("engine banner\n"
                       "=== FIRST-BOOT SETUP ===\n"
                       "  Token: %s\n"
                       "  URL: http://127.0.0.1:8466/setup\n"
                       "later line repeats %s\n" % (self.MARKER, self.MARKER), encoding="utf8")
        return log

    def test_a_log_tail_replaces_the_first_boot_token(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            log = self.make_log(tmp)
            probe = '. "$1"\ntail -1 "$2" | redact_log "$2"\n'
            proc = subprocess.run(["bash", "-euo", "pipefail", "-c", probe, "_",
                                   str(ROOT / "scripts" / "lib" / "redact-log.sh"), str(log)],
                                  capture_output=True, text=True, timeout=10,
                                  env={"PATH": os.environ.get("PATH", "")})
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertNotIn(self.MARKER, proc.stdout, "the setup token survived the redactor")
            self.assertIn("[redacted]", proc.stdout)

    def run_redactor(self, log: Path, text: str) -> subprocess.CompletedProcess:
        probe = '. "$1"\nprintf "%s\\n" "$3" | redact_log "$2"\n'
        return subprocess.run(["bash", "-euo", "pipefail", "-c", probe, "_",
                               str(ROOT / "scripts" / "lib" / "redact-log.sh"), str(log), text],
                              capture_output=True, text=True, timeout=10,
                              env={"PATH": os.environ.get("PATH", "")})

    def test_a_drifted_banner_withholds_the_log_instead_of_printing_it(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / "engine.log"
            log.write_text("=== FIRST-BOOT SETUP ===\n"
                           "  token: %s\n" % self.MARKER, encoding="utf8")
            proc = self.run_redactor(log, "text that names %s" % self.MARKER)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertNotIn(self.MARKER, proc.stdout)
            self.assertNotIn("text that names", proc.stdout,
                             "a banner the parser cannot read must withhold the text, not print it")
            self.assertIn("[log withheld", proc.stdout)

    def test_a_token_line_outside_a_recognized_banner_withholds_the_log(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / "engine.log"
            log.write_text("2026-10-19T10:00:00Z === FIRST-BOOT SETUP ===\n"
                           "  Token: %s\n" % self.MARKER, encoding="utf8")
            proc = self.run_redactor(log, "text that names %s" % self.MARKER)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertNotIn(self.MARKER, proc.stdout, "a prefixed banner let the setup token print")
            self.assertIn("[log withheld", proc.stdout)

    def test_every_banner_of_a_restarted_log_is_redacted(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / "engine.log"
            second = "synthetic-second-boot-token-9876543210"
            log.write_text("=== FIRST-BOOT SETUP ===\n  Token: %s\n"
                           "engine restarted before setup finished\n"
                           "=== FIRST-BOOT SETUP ===\n  Token:    %s\n" % (self.MARKER, second),
                           encoding="utf8")
            proc = self.run_redactor(log, "first %s second %s" % (self.MARKER, second))
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertNotIn(self.MARKER, proc.stdout, "the first banner's token survived")
            self.assertNotIn(second, proc.stdout, "the second banner's token survived")

    def test_an_unreadable_log_withholds_the_text(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            proc = self.run_redactor(Path(tmp) / "missing.log", "text with " + self.MARKER)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertNotIn(self.MARKER, proc.stdout)
            self.assertNotIn("text with", proc.stdout)
            self.assertIn("[log withheld", proc.stdout)

    def test_the_token_shape_is_masked_without_a_banner(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / "engine.log"
            log.write_text("engine restarted; the banner was rotated away\n", encoding="utf8")
            shaped = "olst_ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
            proc = self.run_redactor(log, "leaked %s here" % shaped)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertNotIn(shaped, proc.stdout, "a shaped token survived without a banner")
            self.assertIn("[redacted]", proc.stdout)

    def test_the_redactor_receives_the_log_path_not_the_token(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            log = self.make_log(tmp)
            # Observe the interpreter boundary: only the log path may reach argv.
            probe = """python3() {
              printf '%s\\n' "$@"
              cat >/dev/null
            }
            . "$1"
            printf 'text\\n' | redact_log "$2"
            """
            proc = subprocess.run(["bash", "-euo", "pipefail", "-c", probe, "_",
                                   str(ROOT / "scripts" / "lib" / "redact-log.sh"), str(log)],
                                  capture_output=True, text=True, timeout=10,
                                  env={"PATH": os.environ.get("PATH", "")})
            self.assertEqual(proc.returncode, 0, proc.stderr)
            argv = proc.stdout.splitlines()
            self.assertNotIn(self.MARKER, argv)
            self.assertEqual(argv[-1], str(log), "the redactor reads the token from the log by path")


if __name__ == "__main__":
    unittest.main(verbosity=2)
