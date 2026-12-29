# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Which edition the demo engine runs, and what the demo seeders may therefore create.

A demo estate is the edition it runs on. A Community build answers a capability placed
above Community (core/modulespec/modules.json, core/api/edition_routes.go) with 403 edition_required:
that answer means «not in this edition», so a seeder skips that part, says so in one line and goes
on. No seeder expects a 501 for an edition. A Community estate also holds no object that only a
Business page can act on: a deployment promotion or an audit evidence export waiting for approval,
a deployment or a red-team target. The seeders read the edition once, from the engine, and ask this
module.

The lists below are the one place the seeders learn what docs/editions.md places in Business; the
engine's own refusal is the one place they learn the rest.
"""
import json

# Approval kinds whose action only a Business page performs (deployment, evidence bundles).
BUSINESS_APPROVAL_ACTIONS = frozenset({"deploy.promote", "evidence.export"})
# Volume surfaces (scripts/seed-estate-volume.py ids) that exist only in Business.
BUSINESS_SURFACES = frozenset({"deploy", "redteam"})
_RANK = {"community": 0, "engineer": 1, "business": 2, "enterprise": 3}
KNOWN_EDITIONS = frozenset({"community", "enterprise", "business"})
# The demo dataset's steps (scripts/seed-demo-dataset.py STEPS) whose writes an edition may refuse: they seed
# capabilities placed above Community. Every other step seeds Community's own surfaces, where an
# edition refusal is a defect of the engine and stays an error.
EDITION_STEPS = frozenset({"core-workspaces", "templates", "skills", "mcp", "communications", "dlp", "budgets",
                           "evals"})


def edition_of(code, info):
    """The edition a GET /v1/server-info answer names, or raise: guessing seeds the wrong estate."""
    edition = info.get("edition") if isinstance(info, dict) else None
    if code != 200 or edition not in KNOWN_EDITIONS:
        raise ValueError("cannot tell the edition from /v1/server-info (HTTP %s, edition %r)" % (code, edition))
    return edition


def licensed_edition_of(info, edition):
    """The edition the server's license holds (GET /v1/server-info `licensed_edition`): what a person
    reaches on it. A Business license runs on the enterprise build, whose `edition` names the build only.
    An answer without the field is the build's own edition, which is what an unlicensed build holds."""
    licensed = info.get("licensed_edition") if isinstance(info, dict) else None
    if licensed is None:
        return edition
    if licensed not in _RANK:
        raise ValueError("cannot tell the licensed edition from /v1/server-info (%r)" % (licensed,))
    return licensed


def grants_folders(licensed):
    """Whether folders are granted to people on a server licensed at `licensed`. From Engineer up the
    engine authors folder grants, and a person below an administrator then reaches a registered folder
    only through a grant (modules/governance/access_adoption.go: default-deny); on Community every
    person reaches the server's folders."""
    return _RANK.get(licensed, 0) >= _RANK["engineer"]


def keeps_action(edition, action):
    """Whether an approval of `action` belongs in an estate of `edition`. No edition keeps everything."""
    return edition != "community" or action not in BUSINESS_APPROVAL_ACTIONS


def keeps_surface(edition, surface):
    return edition != "community" or surface not in BUSINESS_SURFACES


def _error_object(body):
    """The `error` object of an engine answer, from the decoded JSON, its text, or {"error": <its text>}."""
    if isinstance(body, dict) and isinstance(body.get("error"), str):
        body = body["error"]
    if isinstance(body, str):
        try:
            body = json.loads(body)
        except ValueError:
            return None
    error = body.get("error") if isinstance(body, dict) else None
    return error if isinstance(error, dict) else None


def edition_refusal(code, body):
    """The engine's sentence when an answer refuses a capability as not part of this edition (403
    edition_required), or None for any other answer. `body` is the decoded JSON answer, its text, or
    {"error": <its text>} as seed-demo-work.py keeps a refused body."""
    if code != 403:
        return None
    error = _error_object(body)
    if error is None or error.get("code") != "edition_required":
        return None
    return error.get("message") or "part of Olivares AI %s" % (error.get("edition") or "a paid edition")


def module_placements(path):
    """module namespace -> the edition core/modulespec/modules.json places it in."""
    with open(path, encoding="utf8") as handle:
        return {m["namespace"]: m["edition"] for m in json.load(handle)}


def module_above(edition, route, code, body, placements):
    """The module name when `route` (/v1/m/<module>/...) answered 404 module_not_enabled for a module the
    placement file puts above `edition`: a run that selects only what its build carries leaves that module
    off, so this is «not in this edition» as well. A module the edition carries that answers the same is a
    defect and returns None, as does any other answer."""
    parts = route.split("/")
    if code != 404 or len(parts) < 4 or parts[1:3] != ["v1", "m"]:
        return None
    error = _error_object(body)
    if error is None or error.get("code") != "module_not_enabled":
        return None
    placed = placements.get(parts[3])
    if placed is None or _RANK.get(placed, 0) <= _RANK.get(edition, 0):
        return None
    return parts[3]
