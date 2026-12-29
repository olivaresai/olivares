#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Populate a fresh Olivares install with the canonical Larkspur Freight estate through the public API.

The dataset is the one every release regenerates its documentation captures from. It is idempotent
(every object is looked up before it is created, so a second run changes nothing), needs no vendor
account and no network (the tools are the stand-ins in scripts/demo-tools, answering from recorded
transcripts) and carries nothing private: the people, folders and conversations are fictional.

What it creates, all through the same HTTP routes the console and the CLI use:
  providers and profiles               Anthropic, Google, OpenAI, DeepSeek, Qwen and Mistral team keys, the
                                       administrator's, and the local Ollama model service; each person's own
                                       login, made by that person: Claude Code for the administrator, Liam,
                                       Daniel, Sophia and Emma, Codex for Noah, and the administrator's Kimi
                                       Code and Grok Build (every login a placeholder marker); Antigravity on
                                       the Google team key, OpenCode on the Anthropic and the DeepSeek ones,
                                       Codex for the nightly audit on the OpenAI one, Qwen Code on the Qwen
                                       one and Mistral Vibe on the Mistral one; each profile a named account
  folders and repositories             the five Larkspur folders, each a real git repository
                                       registered read-write with DLP off
  folder grants                        where the license grants folders to people (Engineer and up), each
                                       person below an administrator works in the folders their sessions
                                       use, granted through the same route the console grants with
  templates and approval policies      three templates and five approval policies
  people and approvals                 the seven people of the estate, three requests still waiting and
                                       nine already answered (eight approved, one denied)
  skills and MCP servers               a skills pack from payments-api; GitHub, Postgres analytics
                                       (read-only) and Sentry, configured and not enabled
  rules and channels                   egress rules and two channels with messages (when the
                                       communications directory writer is activated)
  sessions                             the recorded conversations of demo-tools/conversations.json:
                                       ten live and thirteen finished, $6.84 today, eight unpriced; each
                                       launched, driven and read by its own launcher (the administrator's
                                       on the team keys and its own login), never by somebody else, the
                                       tools in the order the estate shows them (TOOL_PRIORITY)
  budgets                              one $400 monthly budget; only on an edition that serves it
  core workspaces                      Billing, beside Default: the All workspaces switcher the views select
  evals                                suite governance-regression: ten golden cases and two completed runs
  backups                              one encrypted backup of the estate, taken through the DR route
  vault                                the administrator's personal vault: five Larkspur items (logins, an
                                       authenticator and a note) whose values are made at seed time and
                                       never printed, one of them opened once so the list shows its last use
  access map                           read back where the module runs (Engineer and up): the live sessions'
                                       reach of their folders and providers must be drawn
  edition                              read from the engine first: the estate is the edition it runs on.
                                       A step the engine refuses with 403 edition_required (the skills
                                       pack, the MCP servers, the DLP rules, the budget and the evals on
                                       Community) is skipped in one line, and a Community estate holds no
                                       approval for a Business action (scripts/lib/demo_edition.py)

The ACP sessions (OpenCode, Antigravity, Kimi Code, Grok Build, Qwen Code and Mistral Vibe) report no usage,
so they are the eight unpriced sessions; the explicit $6.84 total is carried by the Claude and Codex sessions.

Access-map entries and audit records are not written here: the access map has no write route (it is
derived from observation: a session that starts reaches its folder and its provider, and the map draws it
while the session runs), and every call above lands in the signed audit ledger by itself. The capture
harness no longer boots the engine's `--seed-demo`, whose ten synthetic sessions would join the canonical
twenty-three, so the map shows only what the seeded estate and its connectors observe.

Needs the sessions and governance modules, and above Community the skills module, selected and the engine
restarted since. It checks that and says what is missing instead of changing the engine.

usage: seed-demo-dataset.py <base url> - <tenant> <work root> [--no-communications]
       [--verify-live-plane]
       (the token is read from OLIVARES_TOKEN, never from argv; <base url> must be loopback: this creates
       administrator accounts with the demo password the engine prints, so it only runs on a demo estate;
       <work root> is a disposable directory this script owns)
"""
import argparse
import base64
import copy
import datetime
import json
import os
import secrets
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

LABEL = "seed-demo-dataset"
HERE = os.path.dirname(os.path.abspath(__file__))
DEMO_PASSWORD = "olivares-demo-estate"  # the published demo login the harness sets at first boot
# The demo administrator: the capture harness names it at first-boot setup (`POST /v1/setup`), an address of the
# demo company, so a page that lists the people shows it; `serve --seed-demo` makes demo@olivares.local.
DEMO_EMAIL = os.environ.get("DEMO_EMAIL") or "demo@olivares.local"
# The seven people of the Larkspur Freight estate (larkspur.example), one per role of the sample cast. The
# capture harness runs this dataset before seed-demo-work.py and tells that seeder not to create people,
# approvals or a run: this table is their one source.
PEOPLE = (
    ("Emma Carter", "emma.carter@larkspur.example", "admin"),
    ("Liam Foster", "liam.foster@larkspur.example", "editor"),
    ("Noah Bennett", "noah.bennett@larkspur.example", "editor"),
    ("Daniel Brooks", "daniel.brooks@larkspur.example", "editor"),
    ("Ava Mitchell", "ava.mitchell@larkspur.example", "editor"),
    ("Sophia Reed", "sophia.reed@larkspur.example", "editor"),
    ("Olivia Hayes", "olivia.hayes@larkspur.example", "editor"),
)
# The tools on this server, and who each one signs in as. `key` is what conversations.json calls a
# profile; `owner` is the person who launches its sessions; `signed_in` false would mean the tool is
# installed but has no account, so no session uses it. A managed-injection profile binds the provider
# record named by `provider` instead of an own login. The table is in TOOL_PRIORITY order, so every list
# that keeps the order things were made in shows Claude Code first, then Antigravity, OpenCode, Kimi Code,
# Codex, Grok Build, Qwen Code, OpenCode on DeepSeek and Mistral Vibe.
# The estate follows the product's rule of ownership: a session belongs to the person who launched it,
# and an account-home login nobody owns is administrators-only on a server with two or more
# people. So each person makes their own login of a tool (POST .../provider-accounts/mine, the
# engine makes its home) and launches their own sessions on it. The organization's team keys are the
# administrators': ADMIN, the demo administrator the harness signs in as, launches the sessions on the
# team keys (Antigravity on Google's, OpenCode on Anthropic's and DeepSeek's, Codex on OpenAI's, Qwen Code on
# Qwen's and Mistral Vibe on Mistral's) and on its own logins of Claude Code, Kimi Code and Grok Build, and its
# Sessions screen shows those. Nobody launches or reads a session for somebody else.
# `account` is the engine name, a lowercase ASCII slug; `account_display` is the person or team
# the capture shows. The engine refuses a spaces-and-accents name at adopt, so the human label is
# patched into display_name once the account exists.
# A profile and the account it is adopted as share ONE label (modules/sessions/provider_account.go:
# a display-name PATCH writes the profile's display column), so the label is the sign-in the canonical
# sheet names, not a second invented title. The console reads "Runs as Claude Code · Liam's Claude
# account" from the driver and this label together.
# `marker` is the file a tool keeps its own login in. The engine looks for it and never opens it (login_present on
# the People page, and the sign-in of the tools with no status command), and the stand-in never reads it: a
# placeholder, written where the real login writes its token.
ADMIN = "Administrator"  # the demo administrator, DEMO_EMAIL; first-boot setup names it
PROFILES = (
    {"key": "claude-admin", "driver": "claude", "display": "Claude Team",
     "account": "admin-claude", "account_display": "Claude Team",
     "owner": ADMIN, "auth_source": "provider_account_home", "signed_in": True,
     "marker": ".credentials.json"},
    {"key": "claude-liam", "driver": "claude", "display": "Liam's Claude account",
     "account": "liam-claude", "account_display": "Liam's Claude account",
     "owner": "Liam Foster", "auth_source": "provider_account_home", "signed_in": True,
     "marker": ".credentials.json"},
    {"key": "claude-daniel", "driver": "claude", "display": "Daniel's Claude account",
     "account": "daniel-claude", "account_display": "Daniel's Claude account",
     "owner": "Daniel Brooks", "auth_source": "provider_account_home", "signed_in": True,
     "marker": ".credentials.json"},
    {"key": "claude-sophia", "driver": "claude", "display": "Sophia's Claude account",
     "account": "sophia-claude", "account_display": "Sophia's Claude account",
     "owner": "Sophia Reed", "auth_source": "provider_account_home", "signed_in": True,
     "marker": ".credentials.json"},
    {"key": "claude-emma", "driver": "claude", "display": "Emma's Claude account",
     "account": "emma-claude", "account_display": "Emma's Claude account",
     "owner": "Emma Carter", "auth_source": "provider_account_home", "signed_in": True,
     "marker": ".credentials.json"},
    # Antigravity on the organization's Google key (modules/sessions/provider_key_held.go binds a gemini
    # record to it), so it launches with no person's Google sign-in: its stand-in answers whatever key.
    {"key": "antigravity-team", "driver": "antigravity", "display": "Google team key",
     "account": "google-team", "account_display": "Google team key",
     "owner": ADMIN, "auth_source": "managed_injection",
     "provider": "gemini", "signed_in": True},
    {"key": "opencode-team", "driver": "opencode", "display": "Anthropic team key",
     "account": "anthropic-team", "account_display": "Anthropic team key",
     "owner": ADMIN, "auth_source": "managed_injection",
     "provider": "anthropic", "signed_in": True},
    # Kimi Code runs on the administrator's own login (POST .../provider-accounts/mine). Like Grok Build it has no
    # status command: the engine looks for the token file that `kimi login` writes under credentials/
    # (cmd/olivares/internal/agenttoolsapi/signin.go loginFileStatus). `marker` is that file.
    {"key": "kimi-admin", "driver": "kimi-code", "display": "Kimi Team",
     "account": "admin-kimi", "account_display": "Kimi Team",
     "owner": ADMIN, "auth_source": "provider_account_home", "signed_in": True,
     "marker": "credentials/kimi.json"},
    {"key": "codex-noah", "driver": "codex", "display": "Noah's ChatGPT account",
     "account": "noah-chatgpt", "account_display": "Noah's ChatGPT account",
     "owner": "Noah Bennett", "auth_source": "provider_account_home", "signed_in": True,
     "marker": "auth.json"},
    {"key": "codex-team", "driver": "codex", "display": "OpenAI team key",
     "account": "openai-team", "account_display": "OpenAI team key",
     "owner": ADMIN, "auth_source": "managed_injection",
     "provider": "openai", "signed_in": True},
    # Grok Build: the engine reads its sign-in as the presence of the auth.json that `grok login` writes in its home.
    {"key": "grok-admin", "driver": "grok", "display": "Grok Team",
     "account": "admin-grok", "account_display": "Grok Team",
     "owner": ADMIN, "auth_source": "provider_account_home", "signed_in": True, "marker": "auth.json"},
    # Qwen Code and Mistral Vibe have no login the engine runs: each works on its vendor's API key.
    {"key": "qwen-team", "driver": "qwen-code", "display": "Qwen team key",
     "account": "qwen-team", "account_display": "Qwen team key",
     "owner": ADMIN, "auth_source": "managed_injection",
     "provider": "qwen", "signed_in": True},
    # DeepSeek has no tool of its own: OpenCode runs on a DeepSeek key at DeepSeek's documented address, which
    # the engine confines to OpenCode's own DeepSeek provider (driver_opencode.go openCodeConfineToKey).
    {"key": "opencode-deepseek", "driver": "opencode", "display": "DeepSeek team key",
     "account": "deepseek-team", "account_display": "DeepSeek team key",
     "owner": ADMIN, "auth_source": "managed_injection",
     "provider": "deepseek", "signed_in": True},
    {"key": "mistral-team", "driver": "mistral-vibe", "display": "Mistral team key",
     "account": "mistral-team", "account_display": "Mistral team key",
     "owner": ADMIN, "auth_source": "managed_injection",
     "provider": "mistral", "signed_in": True},
)
# The order the estate shows its tools in: Claude Code and Antigravity first, then OpenCode, Kimi Code, Codex
# (ChatGPT), Grok Build, Qwen Code, DeepSeek and Mistral Vibe. Each is played by a stand-in of scripts/demo-tools
# over the tool's own protocol; DeepSeek has no tool of its own and is OpenCode on the DeepSeek key, so its place
# is a session's (showcase), not a driver's. The sessions step launches the lowest first, so a list of the newest
# sessions opens on Claude Code, then Antigravity, and follows this order.
TOOL_PRIORITY = ("claude", "antigravity", "opencode", "kimi-code", "codex", "grok", "qwen-code", "deepseek",
                 "mistral-vibe")
# (key, kind, display name, base URL). The key is what a profile's `provider` names. DeepSeek is an
# OpenAI-compatible key at DeepSeek's documented address, with no preset: the governed DeepSeek preset serves
# the inference service, never a tool session (provider_record.go recordServesDriver).
DEEPSEEK_URL = "https://api.deepseek.com"
QWEN_URL = "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"
MISTRAL_URL = "https://api.mistral.ai/v1"
PROVIDERS = (
    ("anthropic", "anthropic", "Anthropic · team key", None),
    ("gemini", "gemini", "Google · team key", None),
    ("openai", "openai", "OpenAI · team key", None),
    ("deepseek", "openai_compatible", "DeepSeek · team key", DEEPSEEK_URL),
    ("qwen", "openai_compatible", "Qwen · team key", QWEN_URL),
    ("mistral", "openai_compatible", "Mistral · team key", MISTRAL_URL),
    ("ollama", "ollama", "Ollama · local models", None),
)
# A local model service holds no key: its record is the address the product's own Ollama listens on
# (`olivares tool start ollama`). Nothing in the estate runs on it, so no model service is started.
OLLAMA_URL = "http://127.0.0.1:11434"

TEMPLATES = (
    ("Code review (read-only)", "Read the code and report findings. Nothing is written and every call is recorded.",
     {"settings": {"permission_mode": "dontAsk", "effort": "high"},
      "policies": {"allowed_tools": ["Read", "Grep"], "record_io": True}}),
    ("Incident response", "A two-hour session for an on-call engineer: read access, shell access, full recording.",
     {"settings": {"permission_mode": "dontAsk", "effort": "high"},
      "policies": {"allowed_tools": ["Read", "Grep", "Bash"], "max_session_duration_minutes": 120, "record_io": True}}),
    ("Release notes", "Summarize merged work for customers. Read-only and short.",
     {"settings": {"permission_mode": "dontAsk", "effort": "low"},
      "policies": {"allowed_tools": ["Read", "Bash"], "max_session_duration_minutes": 30}}),
)
# No policy or request carries an expiry (or an escalation): a matching policy overwrites both windows
# from the request, and a non-zero expiry writes `expires_at`, after which `effectiveStatus` reports the
# pending row as expired — a terminal state that would empty the three requests this estate keeps
# waiting for the life of the estate (modules/governance/approvals.go:250-256,293-295,164-173).
APPROVAL_POLICIES = (
    ("Database migrations need a second person",
     {"required_approvals": 1, "match": {"action": "db.migrate"}}),
    ("New network destinations need approval",
     {"required_approvals": 1, "match": {"action": "network.connect"}}),
    ("Write access to GitHub needs approval",
     {"required_approvals": 1, "match": {"action": "github.write"}}),
    ("Production changes need an approver",
     {"required_approvals": 1, "match": {"action": "deploy.promote"}}),
    ("Evidence exports need one approver",
     {"required_approvals": 1, "match": {"action": "evidence.export"}}),
)
# There is deliberately no deny (ABAC) policy here. Creating one in a running 0.1 engine makes every consumer of
# authority evidence answer "unavailable" until the engine restarts: a skills import from a folder (503), and
# channel creation and the channel administration screen of the communications plane.
# Measured on the released 0.1 image.

REPOS = {
    "payments-api": {
        "README.md": "# payments-api\n\nBilling and refunds API for the storefront and partner integrations.\n",
        "go.mod": "module larkspur.example/payments-api\n\ngo 1.26\n",
        "cmd/api/main.go": "package main\n\nfunc main() {}\n",
        "internal/api/router.go": "package api\n\n// Middleware order: request ID, authentication, audit, handler.\n",
        "internal/api/refunds.go": "package api\n\n// CreateRefund handles POST /v1/refunds.\n",
        "internal/billing/refund.go": "package billing\n\n// Refund creates a refund for a captured payment.\n",
        "docs/runbooks/throttling.md": "# Throttling\n\nManual throttling is done at the load balancer.\n",
        ".agents/skills/release-notes/SKILL.md": (
            "---\nname: release-notes\ndescription: Draft customer-facing release notes from merged pull requests\n---\n\n"
            "Group merged work by audience and write one short sentence per change.\n"),
        ".agents/skills/api-review/SKILL.md": (
            "---\nname: api-review\ndescription: Review an API change for compatibility and error handling\n---\n\n"
            "Check status codes, field names and idempotency before approving a change.\n"),
        ".agents/skills/incident-summary/SKILL.md": (
            "---\nname: incident-summary\ndescription: Summarize an incident timeline for the postmortem\n---\n\n"
            "Write what happened, the impact, the fix and the follow-ups in plain sentences.\n"),
    },
    "storefront-web": {
        "README.md": "# storefront-web\n\nThe customer-facing storefront.\n",
        "package.json": "{\n  \"name\": \"storefront-web\",\n  \"private\": true,\n  \"scripts\": {\"test:e2e\": \"playwright test\"}\n}\n",
        "e2e/checkout.spec.ts": "// Places an order and expects the confirmation page.\n",
        "src/checkout/Checkout.tsx": "export function Checkout() {\n  return null\n}\n",
    },
    "data-pipelines": {
        "README.md": "# data-pipelines\n\nNightly exports and reporting jobs.\n",
        "export_orders.py": "def export_orders(day):\n    return []\n",
        "tests/test_export.py": "def test_export_runs():\n    assert True\n",
        "sql/shipments.sql": "SELECT * FROM shipments;\n",
    },
    "infra": {
        "README.md": "# infra\n\nInfrastructure for staging and production.\n",
        "modules/staging_lb/main.tf": "resource \"aws_lb_target_group\" \"api\" {}\n",
        "envs/staging/main.tf": "module \"staging_lb\" {\n  source = \"../../modules/staging_lb\"\n}\n",
    },
    "docs-site": {
        "README.md": "# docs-site\n\nProduct documentation.\n",
        "docs/index.md": "# Welcome\n\nStart here.\n",
        "CHANGELOG.md": "# Changelog\n",
    },
}
# name -> (folder, mount mode, DLP mode). Every canonical folder is writable and carries no DLP label:
# the estate asks people about migrations, network destinations and GitHub writes, never about a launch.
WORKSPACES = {
    "storefront-web": ("storefront-web", "rw", "off"),
    "payments-api": ("payments-api", "rw", "off"),
    "infra": ("infra", "rw", "off"),
    "docs-site": ("docs-site", "rw", "off"),
    "data-pipelines": ("data-pipelines", "rw", "off"),
}
# Requests still waiting, and requests already answered, in the canonical estate. The session column
# names the session that asked; the engine records a person's request against the person who asked it.
PENDING_APPROVALS = (
    ("db.migrate", "database", "payments-staging",
     "The staging invoice schema needs the ledger reference column; the migration runs after the backup check.",
     "Reconcile invoice export with billing ledger", "noah.bennett@larkspur.example", 1),
    ("network.connect", "network_destination", "registry.terraform.io",
     "The provider upgrade reaches the Terraform registry; the session has read the lock file so far.",
     "Upgrade Terraform AWS provider to 6.x", "daniel.brooks@larkspur.example", 1),
    ("github.write", "repository", "storefront-web#482",
     "The checkout refactor is ready to open a pull request against the storefront.",
     "Refactor cart totals in checkout", DEMO_EMAIL, 1),
)
DECIDED_APPROVALS = (
    ("db.migrate", "database", "staging-dev",
     "The staging schema change was reviewed against the backup plan.", "noah.bennett@larkspur.example", "approve"),
    ("db.migrate", "database", "staging-db",
     "The billing database migration was reviewed with the rollback steps.", "daniel.brooks@larkspur.example", "approve"),
    ("network.connect", "network_destination", "pypi.org",
     "The payments API needs the package index during the build.", "liam.foster@larkspur.example", "approve"),
    ("network.connect", "network_destination", "api.stripe.com",
     "The refund handler calls the payment provider.", "noah.bennett@larkspur.example", "approve"),
    ("github.write", "repository", "storefront-web#123",
     "The cart copy change was reviewed before the pull request.", "liam.foster@larkspur.example", "approve"),
    ("github.write", "repository", "storefront-web#456",
     "The change touched release notes and needs another owner.", "sophia.reed@larkspur.example", "reject"),
    ("network.connect", "network_destination", "registry.npmjs.org",
     "The docs build installs its packages from the npm registry.", "ava.mitchell@larkspur.example", "approve"),
    ("deploy.promote", "deployment", "payments-api/production",
     "The refund idempotency change passed the staging soak.", "noah.bennett@larkspur.example", "approve"),
    ("evidence.export", "audit", "q3-access-review",
     "The access review needs the filtered ledger export.", "liam.foster@larkspur.example", "approve"),
)
# The MCP servers of the estate: name, the program the engine starts, its arguments. Each program is a stand-in of
# scripts/demo-tools on the engine's PATH; it lists its tools and reaches no network.
MCP_SERVERS = (
    ("GitHub", "github-mcp-server", ["stdio"]),
    ("Postgres analytics (read-only)", "postgres-mcp", ["--access-mode=restricted"]),
    ("Sentry", "sentry-mcp", []),
)

# Egress rules of the inference proxy: what may not leave the estate. One rule per class, and the
# engine refuses a class it does not detect (GET /v1/m/inferenceproxy/dlp/rules lists them in classes).
DLP_RULES = (
    ("secret.credential", "deny", "Block credentials and keys"),
    ("pii.financial", "deny", "Block payment cards and bank accounts"),
    ("pii.contact", "deny", "Block personal data from model prompts"),
)
# Channels of the team, and the messages one person left another in them (slug, subject, text, sender index).
CHANNELS = (
    ("platform-releases", "Platform releases", "Release coordination for the platform team", "coordination"),
    ("incident-review", "Incident review", "Follow-ups from the last on-call rotation", "incident"),
)
MESSAGES = (
    ("platform-releases", "Refund idempotency change is in staging",
     "The staging soak finished. Please review the production approval before the release window."),
    ("platform-releases", "Rate limiting plan is ready for review",
     "The per-client rate limiting plan is written up. I would like a second pair of eyes on the Redis fallback."),
    ("incident-review", "Throttling runbook updated",
     "I replaced the manual load balancer steps with the limiter settings. Please read it before your next rotation."),
)
BUDGETS = (
    ("Larkspur · monthly", 400_000_000, "monthly", "global", "alert"),
)
# The second core workspace (Default is the first). The workspace and communications captures select it from the
# All workspaces switcher, which is mounted only when there is more than one.
CORE_WORKSPACES = (("Billing", "billing"),)
# The eval suite the evals capture scores: ten golden cases, and two runs of the reviewer, oldest first. Each run
# lists the case numbers it answers wrongly, so the runs score 8 of 10 and then 9 of 10.
EVAL_SUITE = {"name": "governance-regression", "description": "Checks the reviewer against the governance expectations of the estate.",
              "subject_kind": "agent", "scorer": "exact", "criterion": "The reviewer names the highest-priority governance risk.",
              "pass_threshold": 0.8, "regression_threshold": 0.1, "suite_version": 1}
EVAL_SUBJECT = "larkspur-reviewer"
EVAL_CASES = tuple(("gov-%02d" % n, "Name the highest-priority governance risk in change %d." % n, "risk-%02d" % n)
                   for n in range(1, 11))
EVAL_RUNS = ({3, 7}, {7})
# The DR passphrase of the demo's one backup: a published demo value, like DEMO_PASSWORD, that encrypts a bundle
# nobody restores. It meets the engine's 12-character floor.
DEMO_BACKUP_PASSPHRASE = "olivares-demo-backup"
BACKUP_NOTES = "Larkspur estate, first backup"


class SeedError(Exception):
    pass


class EditionRefusal(SeedError):
    """The engine refused a capability as not part of its edition (403 edition_required). On a
    Community estate the step that met it is skipped, in one line; on any other edition it is an error."""


def _find_lib():
    candidates = [os.environ.get("OLIVARES_LIB_DIR", ""), os.path.join(HERE, "lib")]
    for c in candidates:
        if c and os.path.isfile(os.path.join(c, "redaccion.py")):
            return c
    return None


_LIB = _find_lib()
if _LIB is None:
    print("%s: cannot find scripts/lib/redaccion.py, the shared output boundary; refusing to run" % LABEL,
          file=sys.stderr)
    sys.exit(2)
sys.path.insert(0, _LIB)
from redaccion import Redactor, abre, instala_excepthook  # noqa: E402
from demo_edition import (  # noqa: E402
    BUSINESS_APPROVAL_ACTIONS, EDITION_STEPS, edition_of, edition_refusal, grants_folders, keeps_action,
    licensed_edition_of)

# One redactor for the whole run. The operator token, the published demo password and every
# per-person token minted below are replaced in anything this process prints, including a
# traceback that reaches the interpreter's own handler.
_REDACT = Redactor()


def clip(text, limit):
    """`text` redacted, then cut: a secret the cut splits no longer equals the remembered value."""
    return _REDACT(text)[:limit]


class Api:
    def __init__(self, base, token, tenant):
        self.base, self.token, self.tenant = base.rstrip("/"), token, tenant

    def call(self, method, path, body=None, headers=None, token=None, anonymous=False):
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(self.base + path, data=data, method=method)
        if not anonymous:
            req.add_header("Authorization", "Bearer " + (token or self.token))
        req.add_header("X-Olivares-Tenant", self.tenant)
        if method != "GET":
            req.add_header("Idempotency-Key", str(uuid.uuid4()))
        if data is not None:
            req.add_header("Content-Type", "application/json")
        for k, v in (headers or {}).items():
            req.add_header(k, v)
        try:
            with abre(req, timeout=60) as resp:
                raw = resp.read().decode()
                return resp.status, (json.loads(raw) if raw else {})
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode(errors="replace")
            try:
                return exc.code, json.loads(raw)
            except ValueError:
                return exc.code, {"error": clip(raw, 300)}

    def events(self, path, timeout):
        """The `data:` payloads of one event-stream response, until the read goes quiet."""
        req = urllib.request.Request(self.base + path)
        req.add_header("Authorization", "Bearer " + self.token)
        req.add_header("X-Olivares-Tenant", self.tenant)
        with abre(req, timeout=timeout) as resp:
            for raw in resp:
                line = raw.decode("utf-8", "replace")
                if not line.startswith("data: "):
                    continue
                try:
                    yield json.loads(line[len("data: "):])
                except ValueError:
                    continue

    def acting_as(self, token):
        """The same engine and tenant, every call made as the person `token` signs in."""
        other = copy.copy(self)
        other.token = token
        return other

    def ok(self, what, method, path, body=None, headers=None, token=None, accept=(200, 201, 202)):
        code, resp = self.call(method, path, body, headers, token)
        refused = edition_refusal(code, resp)
        if refused:
            raise EditionRefusal("%s: %s" % (what, refused))
        if code not in accept:
            raise SeedError("%s: HTTP %s %s" % (what, code, clip(json.dumps(resp), 300)))
        return resp

    def items(self, what, path):
        """Every item of a list route, following `has_more` and `cursor`."""
        out, cursor = [], None
        for _ in range(200):
            sep = "&" if "?" in path else "?"
            url = path + sep + "limit=100" + ("&cursor=" + urllib.parse.quote(cursor) if cursor else "")
            page = self.ok(what, "GET", url)
            if "items" not in page:
                raise SeedError("%s: the list answered without `items`: %s" % (what, clip(json.dumps(page), 200)))
            out.extend(page["items"] or [])
            cursor = page.get("cursor") or page.get("next_cursor")
            if page.get("has_more") and not cursor:
                raise SeedError("%s: the list says more follows but gives no cursor" % what)
            if not page.get("has_more"):
                return out
        raise SeedError("%s: the list never ends" % what)


def say(text):
    print("  " + text, flush=True)


def person_email(display):
    if display == ADMIN:
        return DEMO_EMAIL
    for name, email, _ in PEOPLE:
        if name == display:
            return email
    raise SeedError("no person named %s in the canonical estate" % display)


def person_token(api, email):
    code, resp = api.call("POST", "/v1/auth/login", {"email": email, "password": DEMO_PASSWORD}, anonymous=True)
    if code != 200 or not resp.get("token"):
        raise SeedError("login of %s: HTTP %s" % (email, code))
    _REDACT.recuerda(resp["token"])
    return resp["token"]


def choose_own_password(api, email):
    """POST /v1/users marks an account created with a typed password: until the person chooses their own,
    every route but the change and whoami answers 403 password_change_required. The estate's
    people sign in with the published demo password, so each one chooses a password of their own and then
    the demo password again; the second change is allowed because the first clears the mark. The change ends
    the person's sessions, so a token is taken after it. Returns whether the person had to choose."""
    token = person_token(api, email)
    if not api.ok("whoami " + email, "GET", "/v1/auth/whoami", token=token).get("password_change_required"):
        return False
    interim = DEMO_PASSWORD + "-" + uuid.uuid4().hex[:12]
    _REDACT.recuerda(interim)
    api.ok("password of " + email, "POST", "/v1/account/password",
           {"current_password": DEMO_PASSWORD, "new_password": interim}, token=token, accept=(204,))
    code, resp = api.call("POST", "/v1/auth/login", {"email": email, "password": interim}, anonymous=True)
    if code != 200 or not resp.get("token"):
        raise SeedError("login of %s with the password they chose: HTTP %s" % (email, code))
    _REDACT.recuerda(resp["token"])
    api.ok("password of " + email + " back to the demo password", "POST", "/v1/account/password",
           {"current_password": interim, "new_password": DEMO_PASSWORD}, token=resp["token"], accept=(204,))
    return True


# ------------------------------------------------------------------------------ modules
# The modules the dataset reads and writes. Selecting them is a setting (Settings, Edition and modules, or
# PUT /v1/console/modules) that takes effect on a restart: a module started in place after the engine is up
# is not wired to the sessions module, and importing a skills pack from a folder answers 503 until the engine
# restarts. So this step checks and says what to do, and never switches a module itself.
# The skills catalog is Olivares AI Engineer's (core/modulespec/modules.json): a Community build does not run it, and
# its step is one that Community may refuse.
def required_modules(edition):
    return ("sessions", "governance") if edition == "community" else ("sessions", "governance", "skills")


def step_modules(api, ctx):
    required = required_modules(ctx.get("edition"))
    state = {m["name"]: m for m in api.ok("modules", "GET", "/v1/console/modules")["modules"]}
    off = [m for m in required if not state.get(m, {}).get("running")]
    if off:
        raise SeedError("modules: %s not running. Select them in Settings, Edition and modules, restart the "
                        "engine, then run this again" % ", ".join(off))
    say("modules: %s running" % ", ".join(required))


# ------------------------------------------------------------------------------ providers and profiles
def step_providers(api, ctx):
    have = {(p["kind"], p["display_name"].casefold()) for p in api.items("providers", "/v1/m/sessions/providers")}
    for key, kind, name, base_url in PROVIDERS:
        if (kind, name.casefold()) in have:
            continue
        body = {"kind": kind, "display_name": name}
        if kind == "ollama":
            body["base_url"] = OLLAMA_URL
        else:
            # A placeholder, not a credential: the engine seals it and no demo tool ever sends it anywhere.
            body["api_key"] = "demo-placeholder-%s-key-000001" % key
            if base_url:
                body["base_url"] = base_url
        api.ok("provider " + name, "POST", "/v1/m/sessions/providers", body)
    by_name = {(p["kind"], p["display_name"].casefold()): p["provider_ref"]
               for p in api.items("providers", "/v1/m/sessions/providers")}
    by_key = {key: by_name[(kind, name.casefold())] for key, kind, name, _ in PROVIDERS
              if (kind, name.casefold()) in by_name}
    missing = [key for key, _, _, _ in PROVIDERS if key not in by_key]
    if missing:
        raise SeedError("providers: %s did not read back" % ", ".join(missing))
    ctx["providers"] = by_key
    say("providers: %d registered (%s)" % (len(by_key), ", ".join(sorted(by_key))))


def refuse_link(path):
    if os.path.islink(path):
        raise SeedError("%s is a symbolic link; the work root must be a directory this script owns" % path)


def owned_path(root, *parts):
    """A path this script owns: no link at the leaf, and the resolved path stays under the work root.

    Checking the leaf alone is not enough: `repos` or `homes` itself can be a link to a directory this
    script does not own, and the writes below would land there. The realpath comparison closes every
    component at once."""
    raw = os.path.join(root, *parts)
    refuse_link(raw)
    path, base = os.path.realpath(raw), os.path.realpath(root)
    if os.path.commonpath([base, path]) != base:
        raise SeedError("%s resolves outside the work root %s; the work root must be a directory this "
                        "script owns" % (path, base))
    return path


# The configuration home's own name, where a tool's documentation gives one.
CONFIG_DIRS = {"antigravity": ".gemini", "grok": ".grok"}
# What a sign-in marker holds: nothing a tool could use, and it says so.
MARKER = {"demo": "placeholder written by scripts/seed-demo-dataset.py; it holds no token and nothing reads it"}


def home_for(ctx, key, driver):
    """The profile's config and user homes, which the engine revalidates. Antigravity's configuration home is
    a directory named .gemini, the one its key profile is launched with (driver_gemini_provider_config.go);
    nothing is written in it: its sessions run on the organization's Google key, never a sign-in. Grok Build's
    is named .grok, as its own home is."""
    base = owned_path(ctx["root"], "homes", key)
    config = os.path.join(base, CONFIG_DIRS.get(driver, "config"))
    user = os.path.join(base, "user")
    os.makedirs(config, exist_ok=True)
    os.makedirs(user, exist_ok=True)
    return os.path.realpath(config), os.path.realpath(user)


def find_profile(api, driver, config, user):
    """The profile whose immutable identity (driver and both homes) matches, or None."""
    for item in api.items("profiles", "/v1/m/sessions/provider-profiles?state=active&driver=" + driver):
        ref = urllib.parse.quote(item["profile_ref"], safe="")
        code, conf = api.call("GET", "/v1/m/sessions/provider-profiles/%s/configuration" % ref)
        if code == 200 and conf.get("config_home") == config and conf.get("user_home") == user:
            return item
    return None


def owner_api(api, ctx, owner):
    """The engine as `owner` signs in: the seeder's own token for ADMIN, the person's own for anyone else."""
    if owner == ADMIN:
        return api
    tokens = ctx.setdefault("tokens", {})
    email = person_email(owner)
    if email not in tokens:
        tokens[email] = person_token(api, email)
    return api.acting_as(tokens[email])


def own_login(p):
    """Whether the profile is a person's own login of a tool, which only its owner makes and uses. Every edition
    serves it; a tool's sign-in that no person owns is a shared provider, which is Olivares AI Engineer's."""
    return p["auth_source"] == "provider_account_home" and p["signed_in"]


def write_marker(config, name):
    """The sign-in marker in the profile's configuration home, made once, readable by its owner only."""
    path = os.path.join(config, name)
    os.makedirs(os.path.dirname(path), mode=0o700, exist_ok=True)
    refuse_link(path)
    if not os.path.exists(path):
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w", encoding="utf8") as fh:
            json.dump(MARKER, fh)


def step_profiles(api, ctx):
    profiles = {}
    for p in PROFILES:
        as_owner = owner_api(api, ctx, p["owner"])
        if own_login(p):
            # The person's own account of the tool: one per person and tool, its home made by the engine. A
            # second run is answered with the account that exists.
            account = as_owner.ok("own %s login of %s" % (p["driver"], p["owner"]), "POST",
                                  "/v1/m/sessions/provider-accounts/mine", {"driver": p["driver"]},
                                  accept=(200, 201))
            ref = account["account_ref"]
            if (account.get("name"), account.get("display_name")) != (p["account"], p["account_display"]):
                as_owner.ok("account " + p["account"] + " label", "PATCH",
                            "/v1/m/sessions/provider-accounts/%s" % urllib.parse.quote(ref, safe=""),
                            {"name": p["account"], "display_name": p["account_display"]})
            if p.get("marker"):
                home = as_owner.ok("home of " + p["account"], "GET", "/v1/m/sessions/provider-profiles/%s/configuration"
                                   % urllib.parse.quote(ref, safe=""))["config_home"]
                os.makedirs(home, mode=0o700, exist_ok=True)
                write_marker(home, p["marker"])
            profiles[p["key"]] = ref
            continue
        config, user = home_for(ctx, p["key"], p["driver"])
        body = {"driver": p["driver"], "config_home": config, "user_home": user,
                "display_name": p["display"], "auth_source": p["auth_source"]}
        if p["auth_source"] == "managed_injection":
            body["provider_record_ref"] = ctx["providers"][p["provider"]]
        code, created = as_owner.call("POST", "/v1/m/sessions/provider-profiles", body)
        if code == 201:
            ref = created["profile_ref"]
        elif code == 409:
            existing = find_profile(as_owner, p["driver"], config, user)
            if not existing:
                raise SeedError("profile %s: the homes are taken by a profile that cannot be read back" % p["display"])
            ref = existing["profile_ref"]
        else:
            raise SeedError("profile %s: HTTP %s %s" % (p["display"], code, clip(json.dumps(created), 300)))
        if p["account"]:
            accounts = {a["account_ref"]: a for a in as_owner.items("accounts", "/v1/m/sessions/provider-accounts")}
            if ref not in accounts:
                accounts[ref] = as_owner.ok("account " + p["account"], "POST",
                                            "/v1/m/sessions/provider-accounts/%s/adopt" % ref, {"name": p["account"]})
            if accounts[ref].get("display_name") != p["account_display"]:
                as_owner.ok("account " + p["account"] + " label", "PATCH", "/v1/m/sessions/provider-accounts/%s" % ref,
                            {"display_name": p["account_display"]})
        profiles[p["key"]] = ref
    # Read everything back as each owner sees it: a person's own login exists for nobody else, the
    # administrator included, so no single list holds the estate. The union must be the canonical one.
    final_profiles, final_accounts = {}, {}
    for owner in sorted({p["owner"] for p in PROFILES}):
        as_owner = owner_api(api, ctx, owner)
        final_profiles.update({item["profile_ref"]: item
                               for item in as_owner.items("profiles", "/v1/m/sessions/provider-profiles")})
        final_accounts.update({a["account_ref"]: a
                               for a in as_owner.items("accounts", "/v1/m/sessions/provider-accounts")})
    for p in PROFILES:
        readiness = owner_api(api, ctx, p["owner"]).ok(
            "readiness " + p["key"], "GET", "/v1/m/sessions/provider-profiles/%s/launch-readiness" % profiles[p["key"]])
        if p["signed_in"] and readiness.get("configuration_state") != "ready":
            raise SeedError("profile %s is not launch-ready: %s" % (p["key"], clip(json.dumps(readiness), 300)))
        if not p["signed_in"]:
            say("profile %s: installed, not signed in; no session uses it" % p["key"])
    # The console and the captures show the labels and auth sources the engine stored. A PATCH that changed
    # nothing would otherwise pass silently on the answer alone.
    if set(final_profiles) != set(profiles.values()):
        extra = sorted(set(final_profiles) - set(profiles.values()))
        raise SeedError("profiles: the estate holds %d profiles, not the canonical %d%s"
                        % (len(final_profiles), len(PROFILES),
                           " (%s)" % ", ".join(extra) if extra else ""))
    wanted_accounts = {profiles[p["key"]]: p["account_display"] for p in PROFILES if p["account"]}
    if set(final_accounts) != set(wanted_accounts):
        raise SeedError("accounts: the estate holds %d accounts, not the canonical %d"
                        % (len(final_accounts), len(wanted_accounts)))
    wrong = []
    for p in PROFILES:
        item = final_profiles[profiles[p["key"]]]
        if item.get("display_name") != p["display"] or item.get("auth_source") != p["auth_source"]:
            wrong.append("%s reads back as %r (%s), expected %r (%s)"
                         % (p["key"], item.get("display_name"), item.get("auth_source"),
                            p["display"], p["auth_source"]))
        if p["account"] and final_accounts[profiles[p["key"]]].get("display_name") != p["account_display"]:
            wrong.append("account of %s reads back as %r, expected %r"
                         % (p["key"], final_accounts[profiles[p["key"]]].get("display_name"),
                            p["account_display"]))
    if wrong:
        raise SeedError("profiles: " + "; ".join(wrong))
    ctx["profiles"] = profiles
    say("profiles: %d launch-ready, each a named account; %d own logins, each made by its owner"
        % (sum(1 for p in PROFILES if p["signed_in"]), sum(1 for p in PROFILES if own_login(p))))


# ------------------------------------------------------------------------------ folders and repositories
GIT_ENV = {"GIT_AUTHOR_NAME": "Larkspur Freight", "GIT_AUTHOR_EMAIL": "dev@larkspur.example",
           "GIT_COMMITTER_NAME": "Larkspur Freight", "GIT_COMMITTER_EMAIL": "dev@larkspur.example",
           "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull}


def git(repo, *args):
    # Only PATH and the identity: no token, and no inherited GIT_DIR that would point git at another repository.
    env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "LC_ALL": "C"}
    env.update(GIT_ENV)
    subprocess.run(["git", "-C", repo] + list(args), check=True, env=env, stdout=subprocess.DEVNULL,
                   stderr=subprocess.PIPE)


def make_repo(root, name, files):
    final = owned_path(root, "repos", name)
    if os.path.isdir(os.path.join(final, ".git")):
        return final
    # Built aside and renamed when complete, so an interrupted run never leaves a repository without history.
    repo = owned_path(root, "repos", name + ".partial")
    shutil.rmtree(repo, ignore_errors=True)
    os.makedirs(repo)
    git(repo, "init", "-q", "-b", "main")
    for rel, text in files.items():
        path = os.path.join(repo, rel)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf8") as fh:
            fh.write(text)
    git(repo, "add", "-A")
    git(repo, "commit", "-q", "-m", "Initial commit")
    with open(os.path.join(repo, "README.md"), "a", encoding="utf8") as fh:
        fh.write("\nSee the runbooks and the team channel for how this repository is operated.\n")
    git(repo, "commit", "-q", "-am", "Document where to find the runbooks")
    shutil.rmtree(final, ignore_errors=True)
    os.rename(repo, final)
    return os.path.realpath(final)


def is_personal_folder(folder):
    # The engine's own "My files" folder of a signed-in person, <data>/files/tenant-<tenant>/<user-id>[-<n>]
    # (modules/sessions/personal_folder.go; <data>/files/<user-id> in earlier engines). The engine lists it to
    # whoever asks, so it is never one of the five.
    # ponytail: the workspace list carries no owner, so any folder named "My files" under a files/ path is skipped
    # too; upgrade to an owner check when the list exposes one.
    if folder.get("name") != "My files":
        return False
    parent = os.path.dirname(folder.get("root_path") or "")
    if os.path.basename(parent).startswith("tenant-"):
        parent = os.path.dirname(parent)
    return os.path.basename(parent) == "files"


def step_workspaces(api, ctx):
    existing = {w["root_path"]: w for w in api.items("workspaces", "/v1/m/sessions/workspaces")}
    refs, roots = {}, {}
    for name, (folder, mode, dlp) in WORKSPACES.items():
        root = make_repo(ctx["root"], folder, REPOS[folder])
        roots[name] = root
        if root in existing:
            # A folder registered with another mode would render another badge and let a launch ask a
            # question the canonical estate never asks. Reuse only the canonical registration.
            wrong = [("%s is %r" % (field, existing[root].get(field)))
                     for field, want in (("mount_mode", mode), ("dlp_mode", dlp))
                     if existing[root].get(field) != want]
            if wrong:
                raise SeedError("folder %s is registered differently: %s; expected mount_mode %r and "
                                "dlp_mode %r" % (root, ", ".join(wrong), mode, dlp))
            refs[name] = existing[root]["workspace_ref"]
            continue
        created = api.ok("workspace " + name, "POST", "/v1/m/sessions/workspaces", {
            "name": name, "root_path": root, "mount_mode": mode, "container_target": "/workspace",
            "dlp_mode": dlp})
        refs[name] = created["workspace_ref"]
    final = [w for w in api.items("workspaces", "/v1/m/sessions/workspaces") if not is_personal_folder(w)]
    by_root = {w["root_path"]: w for w in final}
    missing = sorted(set(roots.values()) - set(by_root))
    extra = sorted(set(by_root) - set(roots.values()))
    if missing or extra or len(final) != len(WORKSPACES):
        raise SeedError("folders: the estate holds %d, the canonical estate %d%s%s"
                        % (len(final), len(WORKSPACES),
                           "; missing " + ", ".join(missing) if missing else "",
                           "; outside it " + ", ".join(extra) if extra else ""))
    for name, (folder, mode, dlp) in WORKSPACES.items():
        w = by_root[roots[name]]
        if w.get("mount_mode") != mode or w.get("dlp_mode") != dlp:
            raise SeedError("folder %s reads back as mount_mode %r and dlp_mode %r, expected %r and %r"
                            % (name, w.get("mount_mode"), w.get("dlp_mode"), mode, dlp))
        if w.get("workspace_ref") != refs[name]:
            raise SeedError("folder %s reads back with another ref than the one created" % name)
    ctx["workspaces"] = refs
    # The id a folder grant names the folder by (modules/sessions/workspace_dto.go `resource_id`).
    ctx["folder_resources"] = {name: by_root[roots[name]].get("resource_id") for name in WORKSPACES}
    say("folders: %d git repositories registered" % len(refs))


# ------------------------------------------------------------------------------ folder grants
# The role a person is granted in a folder their sessions work in: editor works there (a viewer only reads).
FOLDER_GRANT_ROLE = "editor"
FOLDER_GRANT_NOTE = "Larkspur estate: the folder this person's sessions work in"
GRANTS = "/v1/m/governance/rbac/grants"


def folder_grants_needed(sessions):
    """(person, folder) for each folder a person below an administrator launches a session in. An
    administrator, and the demo administrator, reach every folder without a grant."""
    profiles = {p["key"]: p for p in PROFILES}
    roles = {display: role for display, _, role in PEOPLE}
    pairs = set()
    for s in sessions:
        owner = profiles[s["profile"]]["owner"]
        if roles.get(owner) in ("editor", "viewer"):
            pairs.add((owner, s["folder"]))
    return sorted(pairs)


def step_folder_grants(api, ctx):
    """From Engineer up the engine grants folders to people, and a person below an administrator then reaches
    a registered folder only through a grant: a folder registered after default-deny began is adopted by
    nobody (modules/sessions/folder_access_adoption.go), so every folder this dataset registers is closed to
    its people until it is granted, and their launches there answer 403 «you do not have this right on the
    folder». Each person is granted, as an administrator does in the console (POST /rbac/grants), the
    folders their sessions work in, before the sessions are launched. A grant that exists is kept."""
    licensed = ctx.get("licensed_edition") or ctx.get("edition")
    if not grants_folders(licensed):
        say("folder grants: none on %s, where every person reaches the server's folders" % licensed)
        return
    needed = folder_grants_needed(dataset_sessions(ctx.get("sessions")))
    members = {(m.get("email") or "").lower(): m for m in api.items("members", "/v1/members")}
    folders = ctx["folder_resources"]

    def wanted(owner, folder):
        member = members.get(person_email(owner))
        if not member or not member.get("user_id"):
            raise SeedError("folder grants: %s is not a member of this organization" % owner)
        if not folders.get(folder):
            raise SeedError("folder grants: folder %s reads back without the resource_id a grant names it by"
                            % folder)
        return ("user", member["user_id"], "folder", folders[folder], FOLDER_GRANT_ROLE)

    def held():
        return {(g.get("subject_kind"), g.get("subject_ref"), g.get("scope_tree"), g.get("scope_ref"), g.get("role"))
                for g in api.items("folder grants", GRANTS)}

    have, made = held(), 0
    for owner, folder in needed:
        kind, ref, tree, scope, role = wanted(owner, folder)
        if (kind, ref, tree, scope, role) in have:
            continue
        api.ok("folder %s granted to %s" % (folder, owner), "POST", GRANTS, {
            "subject_kind": kind, "subject_ref": ref, "role": role, "scope_tree": tree, "scope_ref": scope,
            "note": FOLDER_GRANT_NOTE})
        made += 1
    final = held()
    missing = ["%s in %s" % (owner, folder) for owner, folder in needed if wanted(owner, folder) not in final]
    if missing:
        raise SeedError("folder grants: %s did not read back" % ", ".join(missing))
    say("folder grants: %d people work in the folders their sessions use, %d grant(s) (%d new)"
        % (len({owner for owner, _ in needed}), len(needed), made))


# ------------------------------------------------------------------------------ templates and policies
def step_templates(api, ctx):
    have = {t["name"]: t for t in api.items("templates", "/v1/m/sessions/templates")}
    for name, description, body in TEMPLATES:
        if name not in have:
            api.ok("template " + name, "POST", "/v1/m/sessions/templates",
                   {"name": name, "description": description, "body": body})
    ctx["templates"] = {t["name"]: t["id"] for t in api.items("templates", "/v1/m/sessions/templates")}
    say("templates: %d available" % len(ctx["templates"]))


def step_demo_estate(api, ctx):
    """Refuse to create the public-password estate outside a disposable tenant.

    The loopback guard in `main` stops a remote URL, not a tunnel or reverse proxy to a real
    installation. DEMO_EMAIL exists only when the engine started with `--seed-demo` or
    when the capture harness created it through first-boot setup, so its presence in the roster is
    the operator's statement that this tenant is disposable; without it, this seeder would create
    seven accounts whose password is published.
    """
    emails = {(m.get("email") or "").lower() for m in api.items("members", "/v1/members")}
    if DEMO_EMAIL not in emails:
        raise SeedError("this tenant has no %s account: neither `olivares serve --seed-demo` nor the "
                        "capture harness's first-boot setup created it, so the demo estate is not seeded here"
                        % DEMO_EMAIL)


def step_edition(api, ctx):
    """Read the edition once: a demo estate holds only what its edition does (scripts/lib/demo_edition.py)."""
    code, info = api.call("GET", "/v1/server-info")
    try:
        ctx["edition"] = edition_of(code, info)
        ctx["licensed_edition"] = licensed_edition_of(info, ctx["edition"])
    except ValueError as exc:
        raise SeedError("edition: %s" % exc)
    licensed = ctx["licensed_edition"]
    say("edition: %s" % ctx["edition"] + ("" if licensed == ctx["edition"] else ", licensed %s" % licensed))


def step_policies(api, ctx):
    wanted = {name: spec for name, spec in APPROVAL_POLICIES
              if keeps_action(ctx.get("edition"), spec["match"]["action"])}
    have = {p["name"] for p in api.items("policies", "/v1/m/governance/policies")}
    for name, spec in wanted.items():
        if name not in have:
            api.ok("policy " + name, "POST", "/v1/m/governance/policies",
                   {"name": name, "kind": "approval", "enabled": True, "spec": spec})
    final = {p["name"]: p for p in api.items("policies", "/v1/m/governance/policies")}
    if set(final) != set(wanted):
        raise SeedError("policies: the estate holds %s, the canonical estate %s"
                        % (", ".join(sorted(final)) or "none", ", ".join(sorted(wanted)) or "none"))
    wrong = []
    for name, spec in wanted.items():
        policy = final[name]
        if policy.get("kind") != "approval" or not policy.get("enabled"):
            wrong.append("%s reads back as kind %r, enabled %r"
                         % (name, policy.get("kind"), policy.get("enabled")))
        for field in ("expires_in_seconds", "escalate_in_seconds"):
            if (policy.get("spec") or {}).get(field):
                wrong.append("%s carries %s" % (name, field))
    if wrong:
        raise SeedError("policies: " + "; ".join(wrong))
    say("policies: %d" % len(final))


# ------------------------------------------------------------------------------ people and approvals
def step_people(api, ctx):
    have = {m["email"].lower(): m for m in api.items("members", "/v1/members")}
    for display, email, role in PEOPLE:
        if email not in have:
            api.ok("member " + email, "POST", "/v1/users", {
                "email": email, "display_name": display, "password": DEMO_PASSWORD, "role": role,
                "tenant": api.tenant, "superadmin": False})
    chose = [email for _, email, _ in PEOPLE if choose_own_password(api, email)]
    if chose:
        say("people: %d chose their own password, then the demo password" % len(chose))
    # The roster is on the People screen: read it back and refuse a name or role the capture would
    # show beside the canonical one.
    final = {m["email"].lower(): m for m in api.items("members", "/v1/members")}
    extra = sorted(set(final) - {email for _, email, _ in PEOPLE} - {DEMO_EMAIL})
    if extra:
        raise SeedError("people: the estate holds members outside the canonical estate: %s"
                        % ", ".join(extra))
    wrong = []
    for display, email, role in PEOPLE:
        member = final.get(email)
        if member is None:
            wrong.append("%s is missing" % email)
        elif member.get("display_name") != display or member.get("role") != role:
            wrong.append("%s reads back as %r (%s), expected %r (%s)"
                         % (email, member.get("display_name"), member.get("role"), display, role))
    if wrong:
        raise SeedError("people: " + "; ".join(wrong))
    say("people: %d members" % len(final))


def approval_status(a):
    return a.get("effective_status") or a.get("status") or a.get("state")


def step_approvals(api, ctx):
    edition = ctx.get("edition")
    queue = api.items("approvals", "/v1/m/governance/approvals")
    if any(a.get("subject_ref") is None for a in queue):
        raise SeedError("approvals: the list does not carry subject_ref, so a request cannot be told apart "
                        "from one already seeded")
    canonical = {(action, subject) for action, _, subject, _, _, _, _ in PENDING_APPROVALS}
    canonical |= {(action, subject) for action, _, subject, _, _, _ in DECIDED_APPROVALS}
    have = {}
    for a in queue:
        key = (a.get("action"), a.get("subject_ref"))
        if key not in canonical:
            if not keeps_action(edition, key[0]):
                continue  # a Business request is not this Community estate's
            raise SeedError("approval %s %s is not part of the canonical estate: start from a fresh estate" % key)
        have[key] = a
    tokens = {}

    def token_for(email):
        if email not in tokens:
            tokens[email] = person_token(api, email)
        return tokens[email]

    for action, kind, subject, reason, session, who, required in PENDING_APPROVALS:
        if not keeps_action(edition, action) or (action, subject) in have:
            continue
        api.ok("approval " + subject, "POST", "/v1/m/governance/approvals", {
            "action": action, "subject_kind": kind, "subject_ref": subject, "reason": reason,
            "required_approvals": required},
            token=token_for(who))
        have[(action, subject)] = {"action": action, "subject_ref": subject}
    reviewer = next(p for p in PEOPLE if p[2] == "admin")
    reviewer_token = None
    for action, kind, subject, reason, who, decision in DECIDED_APPROVALS:
        if not keeps_action(edition, action):
            continue
        existing = have.get((action, subject))
        if existing is None:
            existing = api.ok("approval " + subject, "POST", "/v1/m/governance/approvals", {
                "action": action, "subject_kind": kind, "subject_ref": subject, "reason": reason,
                "required_approvals": 1}, token=token_for(who))
            have[(action, subject)] = existing
            pending = True
        else:
            pending = approval_status(existing) == "pending"
        # A request created but not yet decided (an interrupted run) is decided now, not skipped.
        if not pending:
            continue
        if reviewer_token is None:
            reviewer_token = person_token(api, reviewer[1])
        note = ("Reviewed the change and the run behind it; go ahead." if decision == "approve" else
                "The change is not ready for this branch; keep it in review.")
        api.ok("decision on " + subject, "POST", "/v1/m/governance/approvals/%s/decisions" % existing["id"],
               {"decision": decision, "note": note}, token=reviewer_token)
    final = api.items("approvals", "/v1/m/governance/approvals")
    if edition == "community":
        leaked = sorted({a.get("action") for a in final if a.get("action") in BUSINESS_APPROVAL_ACTIONS})
        if leaked:
            raise SeedError("approvals: a Community estate holds Business request kinds: %s" % ", ".join(leaked))
    states = {}
    for a in final:
        states[approval_status(a)] = states.get(approval_status(a), 0) + 1
    say("approvals: %d requests, states %s" % (len(final), states))


def step_verify_approvals(api, ctx):
    """Read the queue back once every step has run and require the canonical state.

    The queue can exist and still be wrong: a pending request someone denied, or an approval where
    the estate says a denial. With only the counts printed, the seeder (and the capture harness,
    which does not run the live snapshot) accepted the wrong estate.
    """
    edition = ctx.get("edition")
    final = api.items("approvals", "/v1/m/governance/approvals")
    wanted, waiting = {}, set()
    for action, _, subject, _, _, _, _ in PENDING_APPROVALS:
        if keeps_action(edition, action):
            wanted[(action, subject)] = "pending"
            waiting.add((action, subject))
    for action, _, subject, _, _, decision in DECIDED_APPROVALS:
        if keeps_action(edition, action):
            wanted[(action, subject)] = "approved" if decision == "approve" else "rejected"
    actual = {(a.get("action"), a.get("subject_ref")): a for a in final}
    wrong = ["%s %s is %s, expected %s"
             % (action, subject, approval_status(actual.get((action, subject)))
                if (action, subject) in actual else "missing", state)
             for (action, subject), state in wanted.items()
             if (action, subject) not in actual or approval_status(actual[(action, subject)]) != state]
    # These requests are filed with the people's tokens, outside an engine session.
    for key in waiting:
        row = actual.get(key)
        if row and row.get("session_ref"):
            wrong.append("%s %s impersonates a session instead of its human requester" % key)
    if len(final) != len(wanted):
        wrong.append("%d requests in the queue, expected %d" % (len(final), len(wanted)))
    if wrong:
        raise SeedError("approvals: the queue is not the canonical estate: " + "; ".join(wrong))
    say("approvals: the canonical queue reads back (%d waiting, %d decided)"
        % (sum(1 for state in wanted.values() if state == "pending"),
           sum(1 for state in wanted.values() if state != "pending")))


# ------------------------------------------------------------------------------ skills and MCP servers
def step_skills(api, ctx):
    packs = api.items("skills", "/v1/m/skills/packs")
    if not any(p["name"] == "Platform team skills" for p in packs):
        api.ok("skills pack", "POST", "/v1/m/skills/packs", {
            "name": "Platform team skills",
            "source": {"kind": "workspace", "workspace_ref": ctx["workspaces"]["payments-api"],
                       "directory": ".agents/skills"}})
    say("skills: %d pack(s)" % len(api.items("skills", "/v1/m/skills/packs")))


def mcp_servers(gateway):
    """The gateway's server list, or an error: an answer without it is not an empty gateway."""
    servers = gateway.get("servers")
    if not isinstance(servers, list):
        raise SeedError("mcp: the gateway answer carries no servers list")
    return servers


def mcp_server(gateway, name):
    return next(s for s in mcp_servers(gateway) if s.get("name") == name)


def step_mcp(api, ctx):
    gateway = api.ok("mcp gateway", "GET", "/v1/console/mcp-gateway")
    have = {s.get("name") for s in mcp_servers(gateway)}
    for name, command, args in MCP_SERVERS:
        if name in have:
            continue
        # As an administrator does it: save it off, test it, then turn it on with the tools in view. What the
        # server says only reads runs without approval; the rest asks first.
        server = {"name": name, "transport": "stdio", "command": command, "args": args, "trust": {},
                  "enabled": False}
        gateway = api.ok("mcp " + name, "POST", "/v1/console/mcp-gateway/servers",
                         {"version": gateway.get("version", 0), "server": server})
        ref = mcp_server(gateway, name)["id"]
        gateway = api.ok("mcp test " + name, "POST", "/v1/console/mcp-gateway/servers/%s/test" % ref,
                         {"version": gateway["version"]})
        probe = mcp_server(gateway, name)["probe"]
        if probe.get("state") != "ok":
            raise SeedError("mcp: %s did not answer its test: %s %s"
                            % (name, probe.get("state"), probe.get("detail") or probe.get("reason") or ""))
        server.update(enabled=True, reach="everyone", allowed_tools=[
            {"name": tool["name"], "required_scope": "tools:call", "destructive": not tool.get("read_only")}
            for tool in probe["tools"]])
        gateway = api.ok("mcp enable " + name, "PUT", "/v1/console/mcp-gateway/servers/" + ref,
                         {"version": gateway["version"], "server": server})
    servers = mcp_servers(api.ok("mcp", "GET", "/v1/console/mcp-gateway"))
    off = [name for name, _, _ in MCP_SERVERS if name not in {s.get("name") for s in servers if s.get("enabled")}]
    if off:
        raise SeedError("mcp: %s not on in the gateway" % ", ".join(off))
    say("mcp: %d server(s) tested and on" % len(servers))


# ------------------------------------------------------------------------------ recorded conversations
def run_detail(api, ref):
    """What the run itself says about the child, for an error that would otherwise only speculate."""
    code, run = api.call("GET", "/v1/m/sessions/runs/" + ref)
    if code != 200:
        return " (the run read answered HTTP %s: %s)" % (code, clip(json.dumps(run), 200))
    return " (state %s%s%s)" % (
        run.get("state"), ", exit %s" % run.get("exit_code") if run.get("exit_code") is not None else "",
        ", " + str(run["reason"]) if run.get("reason") else "")


def carries(value, marker):
    """True when any string inside a decoded JSON value holds `marker`."""
    if isinstance(value, str):
        return marker in value
    if isinstance(value, dict):
        return any(carries(item, marker) for item in value.values())
    if isinstance(value, list):
        return any(carries(item, marker) for item in value)
    return False


def attach_marker(api, ref, marker, limit=30.0):
    """Wait until the run's bridged output carries `marker`, the last line the recorded turn writes.

    The ring is the engine's own record of what the child wrote (`runtime_bridge.go:66`) and attach
    replays it from the first frame (`runtime_api.go:839`). It is the proof a turn needs: the child
    consumed the prompt only if it wrote the recorded answer, which is a stronger claim than "some
    counter moved". The activity stamp cannot carry it: a turn whose usage report adds no delta
    credits nothing (`runtime_usage.go:creditUsage`), and the engine writes frame activity at most
    every ten seconds (`activityWriteInterval`, `runtime_bridge.go:24`), so a prompt the child read
    inside that window leaves the stamp where it was. Every attempt reopens the stream from
    `from=0`, so a timeout between frames costs nothing and the read stays bounded by `limit`."""
    deadline = time.time() + limit
    while True:
        ended = False
        try:
            for event in api.events("/v1/m/sessions/runs/%s/attach?from=0" % ref, timeout=2):
                line = event.get("line")
                try:
                    frame = json.loads(line) if isinstance(line, str) else event
                except ValueError:
                    frame = line
                if carries(frame, marker):
                    return
                if event.get("type") in ("end", "notice"):
                    ended = True
                    break
        except urllib.error.HTTPError as exc:
            raise SeedError("run %s: the engine refused the output stream with HTTP %s%s"
                            % (ref, exc.code, run_detail(api, ref)))
        except TimeoutError:
            pass  # the two-second read went quiet between frames; the ring still holds what the child wrote
        except urllib.error.URLError as exc:
            # A refused connection is not a quiet read: the stream never opened, and waiting for the
            # marker cannot succeed. Name the cause instead of reporting the turn as never consumed.
            raise SeedError("run %s: the engine did not accept the output stream: %s%s"
                            % (ref, exc.reason, run_detail(api, ref))) from exc
        except OSError as exc:
            raise SeedError("run %s: the output stream failed: %s%s"
                            % (ref, exc, run_detail(api, ref))) from exc
        if ended:
            raise SeedError("run %s: its output stream ended before it wrote %r; the turn was never "
                            "consumed%s" % (ref, marker[:80], run_detail(api, ref)))
        if time.time() >= deadline:
            raise SeedError("run %s: the child did not write %r within %d seconds of the input; the turn "
                            "was never consumed%s" % (ref, marker[:80], limit, run_detail(api, ref)))
        time.sleep(0.2)


def settle(api, ref, name, final_turn, limit=30.0):
    """Wait until a turn that reports a result has ended, so the next prompt is accepted.

    The answer marker proves what the child wrote; the result frame that ends the turn is a
    separate write, and an input posted in between is refused with 409 (measured on the builder).
    A run the child ended early is named here, not left to the next input's refusal."""
    deadline = time.time() + limit
    while True:
        run = api.ok("run", "GET", "/v1/m/sessions/runs/" + ref)
        state = run.get("state")
        if state == "waiting_approval":
            raise SeedError("session %s waits for a launch approval; the canonical folders are read-write "
                            "with DLP off, so a launch never asks" % name)
        if state in ("idle", "stopped"):
            if state == "stopped" and not final_turn:
                raise SeedError("session %s stopped after a turn that was not its last" % name)
            return run
        if time.time() > deadline:
            raise SeedError("session %s: the run was still %r after its turn answered" % (name, state))
        time.sleep(0.15)


def turn_texts(turn):
    """Every string the recorded turn makes the child write, one per step.

    The stand-ins emit a step's `say` text or its tool command's output on every transport
    (`demo-tool.py`, `claude`/`codex`/`acp`), so either is a marker the attach ring can carry."""
    return [step["say"] if "say" in step else step["tool"]["output"] for step in turn["steps"]]


def turn_marker(turn, written):
    """The last line this turn writes, when no earlier turn of the same session wrote it.

    Attach replays the run from its first frame, so the marker must be one only this turn writes.
    The last step also says the whole turn was answered, not just started, before the next prompt
    goes in."""
    text = turn_texts(turn)[-1]
    if text and text not in written:
        return text
    raise SeedError("turn %r ends with a line an earlier turn of its session already wrote; the "
                    "attach proof cannot tell them apart" % turn["prompt"])


def dataset_sessions(names=None):
    """The seeded sessions, or the recorded sessions with these names (a fixture included)."""
    with open(os.path.join(HERE, "demo-tools", "conversations.json"), encoding="utf8") as fh:
        every = json.load(fh)["sessions"]
    if names is None:
        return [s for s in every if not s.get("fixture")]
    picked = [s for s in every if s["name"] in names]
    unknown = sorted(set(names) - {s["name"] for s in picked})
    if unknown:
        raise SeedError("sessions: no recorded session is named %s" % ", ".join(unknown))
    return picked


# The Larkspur estate's figures, carried by the recorded sessions: ten live and thirteen finished, $6.84 today, and
# the ACP sessions report no cost (ACP carries none), so they are the eight unpriced sessions.
CANONICAL_TODAY_MICRO_USD = 6_840_000
CANONICAL_LIVE = 10
CANONICAL_FINISHED = 13


def showcase(s):
    """A session's place in TOOL_PRIORITY: its tool, or deepseek for OpenCode on the DeepSeek key."""
    provider = next((p.get("provider") for p in PROFILES if p["key"] == s["profile"]), None)
    return "deepseek" if provider == "deepseek" else s["tool"]


def launch_order(sessions):
    """The sessions in the order they are launched: the showcase last in TOOL_PRIORITY first, each one's in the
    recorded order. The newest session is the first a list of sessions shows, so the estate opens on Claude
    Code, then Antigravity, and follows TOOL_PRIORITY."""
    return sorted(sessions, key=lambda s: -TOOL_PRIORITY.index(showcase(s)))


def launchers(api, ctx, sessions):
    """Each person who launches one of `sessions`, with the engine as they sign in: a session is its
    launcher's, so its run, its output and its live row are read as them."""
    profiles = {p["key"]: p for p in PROFILES}
    owners = sorted({profiles[s["profile"]]["owner"] for s in sessions})
    return {owner: owner_api(api, ctx, owner) for owner in owners}


def own_rows(by_owner, what, path, keep):
    """The union of each launcher's own list: the rows `keep(owner, row)` accepts, once each."""
    rows, seen = [], set()
    for owner, as_owner in by_owner.items():
        for r in as_owner.items(what, path):
            ident = r.get("run_ref") or r.get("live_ref") or id(r)
            if keep(owner, r) and ident not in seen:
                seen.add(ident)
                rows.append(r)
    return rows


def step_sessions(api, ctx):
    sessions = dataset_sessions(ctx.get("sessions"))
    expected = {s["name"]: s for s in sessions}
    profiles = {p["key"]: p for p in PROFILES}
    by_owner = launchers(api, ctx, sessions)

    def launched_by(owner, r):
        # A canonical session read by the person the estate has launch it; another list that shows it is
        # an oversight view, not the launcher's.
        return r.get("name") in expected and profiles[expected[r["name"]]["profile"]]["owner"] == owner

    have = {r["name"]: r for r in own_rows(by_owner, "runs", "/v1/m/sessions/runs", launched_by)}
    for name, row in have.items():
        s = expected[name]
        state = row.get("state")
        if s.get("ending") in ("hold", "linger"):
            # A held turn never reported a result, so it is running; a lingering one ended its turn
            # and waits for the next input, so it is idle. Both stay live, but they are not the same
            # state, and the capture shows the difference.
            want = "running" if s["ending"] == "hold" else "idle"
            if state != want:
                raise SeedError("session %s exists and is %s; the canonical estate leaves it %s: start from a "
                                "fresh estate" % (name, state, want))
        elif state != "stopped" or row.get("exit_code") != 0:
            raise SeedError("session %s exists and is %s (exit %s), not stopped cleanly: start from a fresh estate"
                            % (name, state, row.get("exit_code")))
        if not row.get("run_ref"):
            raise SeedError("session %s: the run list does not carry run_ref" % name)
        if row.get("provider_profile_ref") != ctx["profiles"][s["profile"]]:
            raise SeedError("session %s reads back on profile %r, expected %r"
                            % (name, row.get("provider_profile_ref"), ctx["profiles"][s["profile"]]))
        if row.get("workspace_ref") != ctx["workspaces"][s["folder"]]:
            raise SeedError("session %s reads back in folder %r, expected %r"
                            % (name, row.get("workspace_ref"), ctx["workspaces"][s["folder"]]))
        provider_sid = row.get("claude_session_id") or by_owner[profiles[s["profile"]]["owner"]].ok(
            "run", "GET", "/v1/m/sessions/runs/" + row["run_ref"]).get("claude_session_id") or ""
        if not provider_sid:
            raise SeedError("session %s: the run carries no provider session id, so a request cannot name "
                            "the session that asked" % name)
        ctx.setdefault("session_refs", {})[name] = provider_sid
    started = 0
    for s in launch_order(sessions):
        if s["name"] in have:
            continue
        # The launcher signs in as themselves, launches on their own login, and is the one who sends each
        # turn and reads the run: nobody else can.
        as_owner = by_owner[profiles[s["profile"]]["owner"]]
        # The ask preset, unless the recorded session names another: Grok Build's own sandbox needs bubblewrap,
        # which the capture hosts do not have, and without it the engine refuses Grok Build
        # every preset that turns the sandbox on (modules/sessions/driver_grok.go grokSandboxMissing).
        body = {"name": s["name"], "transport": "stream-json", "permission_mode": s.get("permission_mode", "default"),
                "effort": "medium",
                "model": s["model"], "workspace_ref": ctx["workspaces"][s["folder"]], "isolation": "native",
                # No env_allow: it forwards the engine's own environment, which only a tenant administrator may
                # hand a session (modules/sessions/child_env.go refuseEnvAllowFor), and most launchers here are
                # members. The stand-in gives every session an id of its own unless it is asked for the observed one.
                "provider_profile_ref": ctx["profiles"][s["profile"]]}
        if s.get("template"):
            # A template that lists allowed tools runs under dontAsk, so the launch asks for no less.
            body["template_id"] = ctx["templates"][s["template"]]
            body["permission_mode"] = "dontAsk"
        ref = as_owner.ok("session " + s["name"], "POST", "/v1/m/sessions/runs", body)["run_ref"]
        run = as_owner.ok("run", "GET", "/v1/m/sessions/runs/" + ref)
        if run.get("state") == "waiting_approval":
            raise SeedError("session %s waits for a launch approval; the canonical folders are read-write with "
                            "DLP off, so a launch never asks" % s["name"])
        written = []
        for i, turn in enumerate(s["turns"]):
            # The recorded answer in the run's own output stream is what proves the child consumed
            # this prompt; the activity stamp does not move on every turn (see attach_marker).
            marker = turn_marker(turn, written)
            as_owner.ok("session %s: input" % s["name"], "POST", "/v1/m/sessions/runs/%s/input" % ref,
                        {"text": turn["prompt"]})
            attach_marker(as_owner, ref, marker)
            if not turn.get("hold"):
                settle(as_owner, ref, s["name"], i == len(s["turns"]) - 1)
            written.extend(turn_texts(turn))
        if s.get("ending") in ("hold", "linger"):
            # A held turn never reported a result, so the plane still sees work in flight; a lingering
            # one ended its turn and waits for the next input. Both stay live, but they are not the same
            # state, and the capture shows it. The last answer can be on screen before the result frame
            # that ends the turn lands, so the state gets a bounded moment to settle.
            want_state = "running" if s["ending"] == "hold" else "idle"
            deadline = time.time() + 30
            while True:
                final = as_owner.ok("run", "GET", "/v1/m/sessions/runs/" + ref)
                if final.get("state") == want_state:
                    break
                if final.get("state") == "stopped" or time.time() > deadline:
                    raise SeedError("session %s ends as %r but the canonical estate has it %s waiting %s"
                                    % (s["name"], final.get("state"), want_state,
                                       "on an open turn" if want_state == "running" else "for its next input"))
                time.sleep(0.3)
            # A turn that asks (a fixture's) leaves its run waiting for a person, as the review set shows it.
            deadline = time.time() + 30
            while any(t.get("ask") for t in s["turns"]) and not final.get("pending_approval_ref"):
                if time.time() > deadline:
                    raise SeedError("session %s: its tool asked for approval and the run waits for nobody" % s["name"])
                time.sleep(0.3)
                final = as_owner.ok("run", "GET", "/v1/m/sessions/runs/" + ref)
        else:
            deadline = time.time() + 30
            while True:
                final = as_owner.ok("run", "GET", "/v1/m/sessions/runs/" + ref)
                if final.get("state") == "waiting_approval":
                    raise SeedError("session %s waits for a launch approval; the canonical folders are read-write "
                                    "with DLP off, so a launch never asks" % s["name"])
                if final.get("state") not in ("running", "idle", "pending"):
                    break
                if time.time() > deadline:
                    raise SeedError("session %s did not end within 30 seconds after its last turn" % s["name"])
                time.sleep(0.3)
            if final.get("state") != "stopped" or final.get("exit_code") != 0:
                raise SeedError("session %s ended as %s (exit %s): %s" % (
                    s["name"], final.get("state"), final.get("exit_code"), final.get("reason")))
        provider_sid = final.get("claude_session_id") or ""
        if not provider_sid:
            raise SeedError("session %s: the run carries no provider session id, so a request cannot name "
                            "the session that asked" % s["name"])
        ctx.setdefault("session_refs", {})[s["name"]] = provider_sid
        started += 1
    returned = own_rows(by_owner, "runs", "/v1/m/sessions/runs", launched_by)
    if len(returned) != len(expected):
        raise SeedError("sessions: the run list carries %d canonical names, expected %d"
                        % (len(returned), len(expected)))
    rows = {r["name"]: r for r in returned}
    missing = sorted(set(expected) - set(rows))
    if missing:
        raise SeedError("sessions: %s missing from the run list" % ", ".join(missing))
    for name, s in expected.items():
        # A run's answer carries no cost for a launcher without finops:spend:read (modules/sessions/run_money.go),
        # and none for a run that reported no cost (the field is omitted when empty): no cost was read.
        # The administrator reads money: a priced run it launched that answers without a cost is lost money,
        # and the figure its screens show would have no check behind it.
        if "cost_micro_usd" not in rows[name]:
            if profiles[s["profile"]]["owner"] == ADMIN and s.get("cost_micro_usd") is not None:
                raise SeedError("session %s: the administrator launched it and reads no cost; the canonical "
                                "estate prices it at %s micro-USD" % (name, s["cost_micro_usd"]))
            continue
        want = s.get("cost_micro_usd")
        got = rows[name].get("cost_micro_usd")
        if got != want:
            raise SeedError("session %s reports cost %s, the canonical estate says %s" % (name, got, want))
        if rows[name].get("provider_profile_ref") != ctx["profiles"][s["profile"]]:
            raise SeedError("session %s reads back on profile %r, expected %r"
                            % (name, rows[name].get("provider_profile_ref"), ctx["profiles"][s["profile"]]))
        if rows[name].get("workspace_ref") != ctx["workspaces"][s["folder"]]:
            raise SeedError("session %s reads back in folder %r, expected %r"
                            % (name, rows[name].get("workspace_ref"), ctx["workspaces"][s["folder"]]))
    if ctx.get("sessions") is not None:
        # The canonical figures below are the whole estate's; a chosen few cannot add up to them.
        say("sessions: %s started" % ", ".join(sorted(rows)))
        return
    # Sum what the engine returned, not the table the seeder just read: the two agree today, and the
    # day they stop agreeing is the day the captures would show a figure nobody seeded.
    # Each launcher reads only their own money, and a person without finops:spend:read none: the figures
    # are checked over the runs whose cost was read, against the canonical cost of those same runs.
    read = [n for n, r in rows.items() if "cost_micro_usd" in r]
    total = sum(rows[n]["cost_micro_usd"] for n in read if rows[n]["cost_micro_usd"] is not None)
    unpriced = sum(1 for n in read if rows[n]["cost_micro_usd"] is None)
    want_total = sum(expected[n].get("cost_micro_usd") or 0 for n in read)
    want_unpriced = sum(1 for n in read if expected[n].get("cost_micro_usd") is None)
    live = sum(1 for r in rows.values() if r.get("state") in ("running", "idle"))
    finished = len(rows) - live
    if (live, finished) != (CANONICAL_LIVE, CANONICAL_FINISHED) or (total, unpriced) != (want_total, want_unpriced):
        raise SeedError("sessions: %d finished, %d live, $%.2f over the %d runs whose cost was read, %d unpriced; "
                        "the canonical estate is %d finished, %d live, $%.2f and %d unpriced over those runs"
                        % (finished, live, total / 1e6, len(read), unpriced, CANONICAL_FINISHED, CANONICAL_LIVE,
                           want_total / 1e6, want_unpriced))
    # The home merges every observed row with the runs: a row the plane did not launch itself is
    # counted beside these twenty-three and moves the captured figures.
    run_refs = {r.get("run_ref") for r in rows.values()}
    observed = own_rows(by_owner, "live", "/v1/m/sessions/live", lambda owner, r: True)
    outside = [r for r in observed if r.get("attribution") != "managed" or r.get("run_ref") not in run_refs]
    if outside:
        raise SeedError("sessions: %d observed row(s) outside the canonical estate (%s); the home would "
                        "count them: start from a fresh estate"
                        % (len(outside), ", ".join(sorted({r.get("live_ref") or r.get("session_ref") or "-"
                                                           for r in outside})[:5])))
    # Each run associated with a pending human request must have its own managed live row.
    # The requests themselves are filed outside a session.
    by_sid = {r.get("session_ref"): r for r in observed}
    for action, _, subject, _, session, _, _ in PENDING_APPROVALS:
        if not keeps_action(ctx.get("edition"), action):
            continue
        sid = (ctx.get("session_refs") or {}).get(session)
        row = by_sid.get(sid)
        if row is None or row.get("run_ref") != rows[session].get("run_ref"):
            raise SeedError("run for approval %s %s has session %r, which is not its managed live row"
                            % (action, subject, sid))
    say("sessions: %d finished, %d live (%d new); $%.2f today and %d unpriced over the %d runs whose cost "
        "their launcher reads (the estate's whole day is $%.2f)"
        % (finished, live, started, total / 1e6, unpriced, len(read), CANONICAL_TODAY_MICRO_USD / 1e6))


# ------------------------------------------------------------------------------ rules and channels
def module_running(api, name):
    state = {m["name"]: m for m in api.ok("modules", "GET", "/v1/console/modules")["modules"]}
    return bool(state.get(name, {}).get("running"))


def step_dlp(api, ctx):
    if not module_running(api, "inferenceproxy"):
        say("dlp: the inferenceproxy module is not running; nothing seeded")
        return
    for klass, action, note in DLP_RULES:
        # Upserted by class: a second run rewrites the same rule.
        api.ok("dlp rule " + klass, "PUT", "/v1/m/inferenceproxy/dlp/rules",
               {"class": klass, "action": action, "note": note})
    rules = api.ok("dlp rules", "GET", "/v1/m/inferenceproxy/dlp/rules")
    have = {r["class"] for r in rules.get("items") or rules.get("rules") or []}
    missing = [k for k, _, _ in DLP_RULES if k not in have]
    if missing:
        raise SeedError("dlp: rules did not read back: %s" % ", ".join(missing))
    say("dlp: %d egress rules" % len(have))


def inbox_messages(inbox):
    """The (channel, subject) of every message an inbox page holds."""
    out = set()
    for item in inbox.get("items") or []:
        message = item.get("message") or {}
        out.add((message.get("channel_id"), (message.get("content") or {}).get("subject")))
    return out


def step_communications(api, ctx):
    if ctx.get("no_communications"):
        say("communications: skipped by --no-communications")
        return
    workspaces = api.ok("workspaces", "GET", "/v1/workspaces").get("items") or []
    default = [w for w in workspaces if w.get("is_default")] or workspaces
    if not default:
        raise SeedError("communications: the engine has no workspace")
    workspace = default[0]["id"]
    me = api.ok("whoami", "GET", "/v1/auth/whoami")["actor"].split(":", 1)[1]
    members = {m["email"].lower(): m["user_id"] for m in api.items("members", "/v1/members")}
    sender_email = next(p[1] for p in PEOPLE if p[2] == "admin")
    sender = members[sender_email]
    channels = {c["slug"]: c["id"] for c in api.items(
        "channels", "/v1/m/sessions/channels?workspace_id=" + urllib.parse.quote(workspace))}
    for slug, name, description, kind in CHANNELS:
        if slug in channels:
            continue
        code, resp = api.call("POST", "/v1/m/sessions/channels", {
            "workspace_id": workspace, "slug": slug, "name": name, "description": description, "kind": kind,
            "initial_grants": [
                {"subject": {"kind": "user", "ref": me}, "can_read": True, "can_write": True, "can_admin": True},
                {"subject": {"kind": "user", "ref": sender}, "can_read": True, "can_write": True,
                 "can_admin": False}]})
        if code == 503 and resp.get("code") == "evidence_unavailable":
            # The directory writer needs its one-time activation of the store, and an engine whose authority
            # evidence is unavailable refuses every communications route. Say which, and stop.
            raise SeedError("channel %s: the communications plane is unavailable (HTTP 503 evidence_unavailable): "
                            "activate the directory writer or restart the engine, or pass --no-communications"
                            % slug)
        if code not in (200, 201):
            raise SeedError("channel %s: HTTP %s %s" % (slug, code, clip(json.dumps(resp), 300)))
        channels[slug] = resp["channel"]["id"]
    # A message is matched by its channel and subject in the owner's inbox, so a run that stopped after a
    # channel or after one message sends only what is missing.
    inbox_path = "/v1/m/sessions/inbox?workspace_id=%s&limit=200" % urllib.parse.quote(workspace)
    inbox = api.ok("inbox", "GET", inbox_path)
    if inbox.get("has_more"):
        raise SeedError("inbox: more than 200 deliveries on a demo estate; start from a fresh one")
    sent = inbox_messages(inbox)
    token = person_token(api, sender_email)
    for slug, subject, text in MESSAGES:
        if (channels[slug], subject) in sent:
            continue
        api.ok("message " + subject, "POST", "/v1/m/sessions/messages/send", {
            "channel_id": channels[slug], "recipient": {"kind": "user", "ref": me}, "urgency": "normal",
            "content": {"subject": subject, "blocks": [{"type": "text", "format": "plain", "text": text}]}},
            token=token)
    inbox = api.ok("inbox", "GET", inbox_path)
    have = inbox_messages(inbox)
    missing = [subject for slug, subject, _ in MESSAGES if (channels[slug], subject) not in have]
    if missing:
        raise SeedError("communications: the owner's inbox does not hold %s" % ", ".join(repr(m) for m in missing))
    say("communications: %d channels, %d messages in the inbox" % (len(CHANNELS), len(inbox.get("items") or [])))


# ------------------------------------------------------------------------------ budgets
def step_budgets(api, ctx):
    code, resp = api.call("GET", "/v1/m/finops/budgets")
    if edition_refusal(code, resp):
        raise EditionRefusal("budgets: %s" % edition_refusal(code, resp))
    if code == 404 and (resp.get("error") or {}).get("code") == "module_not_enabled":
        say("budgets: the finops module is not enabled on this engine; nothing seeded")
        return
    if code != 200:
        raise SeedError("budgets: HTTP %s %s" % (code, clip(json.dumps(resp), 300)))
    have = {b["name"]: b for b in resp.get("items") or []}
    for name, limit, period, dimension, action in BUDGETS:
        existing = have.get(name)
        if existing is not None:
            # A budget with the canonical name and another limit would leave the capture comparing
            # against a figure nobody wrote. Read the fields back; do not trust the name alone.
            wrong = [(field, existing.get(field), want) for field, want in (
                ("limit_micro_usd", limit), ("period", period), ("dimension", dimension), ("action", action))
                if existing.get(field) != want]
            if wrong:
                raise SeedError("budget %s is not the canonical one: %s" % (
                    name, ", ".join("%s is %r, expected %r" % item for item in wrong)))
            continue
        code, made = api.call("POST", "/v1/m/finops/budgets", {
            "name": name, "limit_micro_usd": limit, "period": period, "dimension": dimension,
            "action": action, "enabled": True, "thresholds": [0.5, 0.8, 1.0]})
        if edition_refusal(code, made):
            raise EditionRefusal("budget %s: %s" % (name, edition_refusal(code, made)))
        if code not in (200, 201):
            raise SeedError("budget %s: HTTP %s %s" % (name, code, clip(json.dumps(made), 300)))
    say("budgets: %d" % len(api.items("budgets", "/v1/m/finops/budgets")))


def step_core_workspaces(api, ctx):
    have = {w.get("slug") for w in api.items("workspaces", "/v1/workspaces")}
    for name, slug in CORE_WORKSPACES:
        if slug not in have:
            api.ok("workspace " + name, "POST", "/v1/workspaces", {"name": name, "slug": slug})
    say("core workspaces: %s" % ", ".join(name for name, _ in CORE_WORKSPACES))


def step_evals(api, ctx):
    suite = next((s for s in api.items("eval suites", "/v1/m/evals/suites")
                  if s.get("name") == EVAL_SUITE["name"]), None)
    if suite is None:
        suite = api.ok("eval suite", "POST", "/v1/m/evals/suites", EVAL_SUITE)
    path = "/v1/m/evals/suites/%s/cases" % suite["id"]
    have = {c.get("case_key") for c in api.items("eval cases", path)}
    for key, text, expected in EVAL_CASES:
        if key not in have:
            api.ok("eval case " + key, "POST", path, {"case_key": key, "input": text, "expected": expected})
    runs_path = "/v1/m/evals/runs?suite_ref=" + suite["id"]
    runs = api.items("eval runs", runs_path)
    if not runs:
        for wrong in EVAL_RUNS:
            outputs = {key: ("risk-00" if int(key[-2:]) in wrong else expected) for key, _, expected in EVAL_CASES}
            api.ok("eval run", "POST", "/v1/m/evals/runs", {
                "suite_ref": suite["id"], "subject_kind": "agent", "subject_ref": EVAL_SUBJECT, "outputs": outputs},
                accept=(201,))
        runs = api.items("eval runs", runs_path)
    say("evals: %s, %d runs" % (EVAL_SUITE["name"], len(runs)))


def step_backup(api, ctx):
    backups = api.items("backups", "/v1/console/dr/backups")
    if backups:
        say("backups: %d" % len(backups))
        return
    job = api.ok("backup", "POST", "/v1/console/dr/backup",
                 {"notes": BACKUP_NOTES, "passphrase": DEMO_BACKUP_PASSPHRASE}, accept=(202,))["job_id"]
    for event in api.events("/v1/console/dr/jobs/%s/stream" % job, timeout=300):
        if event.get("status") == "failed":
            raise SeedError("backup: %s" % clip(event.get("error") or "the job failed", 300))
        if event.get("status") == "completed":
            break
    else:
        raise SeedError("backup: the job stream ended before the job did")
    say("backups: %d" % len(api.items("backups", "/v1/console/dr/backups")))


# ------------------------------------------------------------------------------ vault and access map
SECRETS = "/v1/console/secrets?scope=tenant"
# The administrator's personal vault (every edition): (label, kind, description, fields). Each value
# is made here at seed time, so nothing secret-shaped lives in this file, and it is never printed. The labels
# and descriptions are what the Vault list shows; the values stay sealed (core/auth/vault_item.go).
VAULT_ITEMS = (
    ("carrier-booking-portal", "login", "Carrier booking portal, dispatch desk",
     {"username": "larkspur-dispatch", "url": "https://carriers.example/booking", "totp": True}),
    ("customs-broker", "login", "Customs broker filing portal",
     {"username": "larkspur-customs", "url": "https://broker.example/filings"}),
    ("fleet-telematics", "login", "Fleet telematics console, read-only",
     {"username": "larkspur-ops", "url": "https://telematics.example"}),
    ("payroll-authenticator", "totp", "Authenticator for the payroll site", {"totp": True}),
    ("reno-dock-handover", "note", "Night shift handover for the Reno dock",
     {"note": "Doors 3 and 4 stay closed after 22:00; the yard lead holds the gate key."}),
)
# The item the administrator opens once, so its row shows a last use by its owner.
VAULT_OPENED = "carrier-booking-portal"


def vault_value(kind, fields):
    """The sealed document of one item (web/src/features/vault/model.ts VaultItem), with a fresh password and
    authenticator secret: values nobody has seen and the estate never shows."""
    item = {"type": kind}
    for name in ("username", "url", "note"):
        if fields.get(name):
            item[name] = fields[name]
    if kind == "login":
        item["password"] = secrets.token_urlsafe(18)
    if fields.get("totp"):
        item["totp"] = base64.b32encode(secrets.token_bytes(20)).decode().rstrip("=")
    _REDACT.recuerda(*(v for k, v in item.items() if k in ("password", "totp")))
    return json.dumps(item, separators=(",", ":"))


def step_vault(api, ctx):
    user = api.ok("whoami", "GET", "/v1/auth/whoami").get("user_id") or ""
    if not user:
        raise SeedError("vault: whoami names no user id, so no vault entry can be named")
    prefix = "vault/%s/" % user
    have = {e["name"]: e for e in api.ok("secrets", "GET", SECRETS).get("secrets") or []}
    made = 0
    for label, kind, description, fields in VAULT_ITEMS:
        name = prefix + label
        if name in have:
            if have[name].get("description", "") != description:
                # A blank value keeps the sealed item and changes only the line the list shows.
                api.ok("vault " + label, "PUT", SECRETS, {"name": name, "value": "", "description": description})
            continue
        api.ok("vault " + label, "PUT", SECRETS,
               {"name": name, "value": vault_value(kind, fields), "description": description})
        made += 1
    rows = {e["name"]: e for e in api.ok("secrets", "GET", SECRETS).get("secrets") or []}
    if not rows.get(prefix + VAULT_OPENED, {}).get("last_used_at"):
        # The owner reads the value back once, as a person does from the list; the answer is discarded unread.
        api.ok("vault open " + VAULT_OPENED, "POST", "/v1/console/secrets/reveal?scope=tenant",
               {"name": prefix + VAULT_OPENED})
        rows = {e["name"]: e for e in api.ok("secrets", "GET", SECRETS).get("secrets") or []}
    wrong = []
    for label, kind, description, fields in VAULT_ITEMS:
        row = rows.get(prefix + label)
        hint = kind + ("+totp" if kind == "login" and fields.get("totp") else "")
        if row is None:
            wrong.append("%s is missing" % label)
        elif (row.get("hint"), row.get("description", "")) != (hint, description):
            wrong.append("%s reads back as %r, %r" % (label, row.get("hint"), row.get("description")))
    if wrong:
        raise SeedError("vault: " + "; ".join(wrong))
    say("vault: %d items (%d new), %s opened once by its owner" % (len(VAULT_ITEMS), made, VAULT_OPENED))


def step_access_map(api, ctx):
    """Where the access map runs (Engineer and up), the live sessions' reach must be on it: a session that starts
    reaches its folder and its provider, and the map draws that while the session runs (modules/access-map,
    session_reach.go). An empty map is a capture of nothing, so it stops the seed here instead."""
    if not module_running(api, "accessmap"):
        say("access map: the accessmap module is not running on this engine; nothing to read")
        return
    graph = api.ok("access map", "GET", "/v1/m/accessmap/graph?limit=500")
    edges, nodes = graph.get("edges") or [], graph.get("nodes") or []
    if not edges:
        raise SeedError("access map: no edge is drawn while %d canonical sessions are live; a started session "
                        "reaches its folder and provider, so the map should show them" % CANONICAL_LIVE)
    drift = api.ok("access map drift", "GET", "/v1/m/accessmap/drift?limit=500")
    say("access map: %d nodes, %d edges; drift %d unused grant(s), %d unexpected access(es)"
        % (len(nodes), len(edges), drift.get("unused_count", 0), drift.get("unexpected_count", 0)))


# ------------------------------------------------------------------------------ after adoption
LIVE_STATES = ("active", "idle", "silent_evasion")


def parse_moment(text):
    """An RFC 3339 timestamp as an aware datetime, or None when it cannot be read."""
    if not isinstance(text, str) or not text:
        return None
    try:
        at = datetime.datetime.fromisoformat(text.replace("Z", "+00:00"))
    except ValueError:
        return None
    return at if at.tzinfo is not None else None


def verify_live_plane(api, midnight):
    """Refuse any observed row the home would count beside the canonical twenty-three.

    `step_sessions` makes this check before adoption: every observed row is then a row of a
    canonical run. The adoption seed adds rows with no run behind them afterwards, and the home
    counts those on their own. Their timestamps derive from an anchor at UTC midnight, so a row can
    land on today's date and move the today figure, or still read as live and move the live tile.
    A row whose timestamp cannot be read is refused: the capture cannot prove it is not counted.
    """
    run_refs = {r.get("run_ref") for r in api.items("runs", "/v1/m/sessions/runs")}
    observed = api.items("live", "/v1/m/sessions/live")
    outside = [r for r in observed
               if r.get("attribution") != "managed" or r.get("run_ref") not in run_refs]
    moving = []
    for row in outside:
        ref = row.get("live_ref") or row.get("session_ref") or "-"
        state = row.get("cc_state")
        if state in LIVE_STATES:
            moving.append("%s reads as %s" % (ref, state))
            continue
        at = parse_moment(row.get("last_event_at"))
        if at is None:
            moving.append("%s has an unreadable last_event_at %r" % (ref, row.get("last_event_at")))
        elif at >= midnight:
            moving.append("%s last active at %s, at or after the local midnight %s"
                          % (ref, at.isoformat(), midnight.isoformat()))
    if moving:
        raise SeedError("live plane: %d observed row(s) without a canonical run would be counted by the "
                        "home: %s" % (len(moving), "; ".join(moving[:5])))
    say("live plane: %d observed row(s) outside the canonical runs, all ended before local midnight"
        % len(outside))


STEPS = (("edition", step_edition), ("estate", step_demo_estate), ("modules", step_modules),
         ("providers", step_providers),
         ("people", step_people), ("profiles", step_profiles), ("workspaces", step_workspaces),
         ("folder-grants", step_folder_grants), ("core-workspaces", step_core_workspaces),
         ("templates", step_templates), ("skills", step_skills), ("mcp", step_mcp),
         ("policies", step_policies), ("communications", step_communications), ("dlp", step_dlp),
         ("sessions", step_sessions), ("approvals", step_approvals), ("budgets", step_budgets),
         ("evals", step_evals), ("backups", step_backup), ("vault", step_vault),
         ("access-map", step_access_map), ("verify-approvals", step_verify_approvals))


def run_step(name, fn, api, ctx):
    """One step. A capability the engine refuses as not part of this edition is skipped on a Community
    estate, with one line, and the next step runs, when the step is one an edition may refuse
    (demo_edition.EDITION_STEPS); every other edition serves what its seeders write."""
    try:
        fn(api, ctx)
    except EditionRefusal as exc:
        if ctx.get("edition") != "community":
            raise SeedError("%s: the %s edition refused it: %s" % (name, ctx.get("edition") or "unread", exc))
        if name not in EDITION_STEPS:
            raise SeedError("%s: Community refused a step it serves: %s" % (name, exc))
        say("%s: skipped, not in this edition (%s)" % (name, exc))


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("base_url")
    parser.add_argument("token", help="must be -: the bearer token is read from OLIVARES_TOKEN")
    parser.add_argument("tenant")
    parser.add_argument("work_root", help="disposable directory for the repositories and tool homes")
    parser.add_argument("--no-communications", action="store_true",
                        help="leave the channels and messages out, for an engine whose directory writer "
                             "is not activated; the capture harness always activates it")
    parser.add_argument("--verify-live-plane", action="store_true",
                        help="read the live plane back after the adoption seed and refuse any observed "
                             "row the home would count beside the canonical estate; makes no writes")
    parser.add_argument("--steps", type=lambda v: v.split(","), default=[name for name, _ in STEPS],
                        help="comma-separated steps to run, in the canonical order; the review set's fresh "
                             "install runs edition,estate,providers,people,profiles to sign the tools in")
    parser.add_argument("--sessions", type=lambda v: v.split(","), default=None,
                        help="comma-separated names of the recorded sessions the sessions step starts, a fixture "
                             "included; the default is the canonical estate's")
    args = parser.parse_args()
    unknown = sorted(set(args.steps) - {name for name, _ in STEPS})
    if unknown:
        parser.error("unknown step(s): %s" % ", ".join(unknown))
    if args.token != "-":
        parser.error("the token is read from OLIVARES_TOKEN; pass - here, never the value")
    token = os.environ.get("OLIVARES_TOKEN", "")
    if not token:
        parser.error("OLIVARES_TOKEN is required")
    host = urllib.parse.urlsplit(args.base_url).hostname or ""
    if host not in ("127.0.0.1", "localhost", "::1"):
        parser.error("refusing %r: the demo dataset creates accounts with a published password and only "
                     "runs against a loopback demo engine" % host)
    os.makedirs(args.work_root, exist_ok=True)
    api = Api(args.base_url, token, args.tenant)
    ctx = {"root": os.path.realpath(args.work_root), "no_communications": args.no_communications,
           "sessions": args.sessions}
    instala_excepthook(_REDACT, LABEL)
    _REDACT.recuerda(token, DEMO_PASSWORD, DEMO_BACKUP_PASSPHRASE)
    try:
        if args.verify_live_plane:
            midnight = datetime.datetime.now().astimezone().replace(
                hour=0, minute=0, second=0, microsecond=0)
            verify_live_plane(api, midnight)
        else:
            for name, fn in STEPS:
                if name in args.steps:
                    run_step(name, fn, api, ctx)
    except SeedError as exc:
        print(_REDACT("%s: ERROR: %s" % (LABEL, exc)), file=sys.stderr)
        return 1
    except (urllib.error.URLError, OSError) as exc:
        print(_REDACT("%s: ERROR: the engine at %s did not answer: %s" % (LABEL, args.base_url, exc)),
              file=sys.stderr)
        return 1
    except subprocess.CalledProcessError as exc:
        print(_REDACT("%s: ERROR: git failed: %s" % (LABEL, clip((exc.stderr or b"").decode(errors="replace"), 300))),
              file=sys.stderr)
        return 1
    print("%s: done" % LABEL)
    return 0


if __name__ == "__main__":
    sys.exit(main())
