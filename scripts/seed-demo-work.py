#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Seeds work items into the demo estate, THROUGH THE PRODUCT'S API.
#
# ⛔ WHY IT EXISTS. The sample of 2026-08-26 photographed `/work` and it came out blank: the view
#    works and paints an honest emptiness («the engine read the store and found none»), but
#    `--seed-demo` does NOT create work items — verified: `cmd/olivares/seed/seed.go` seeds agents,
#    workspaces, groups, knowledge, evals and access-map edges, and not a single mention of
#    `work_item`. A blank capture DENIES a feature that exists, so it is seeded.
#
# ⛔ WHY THROUGH THE API AND NOT BY WRITING THE STORE, which is how evals and knowledge are seeded.
#    `applyWorkCreate` (`modules/sessions/work_mutation.go:108`) does NOT only insert the row: it also creates
#    a **vacant lease** (`createVacantWorkLease`) and the **acceptance criteria**. A bare
#    `repo.Create` would leave work items WITHOUT A LEASE — a pretty photo on top of a state that the
#    product cannot produce. Through the API all the invariants apply, including the eligibility
#    of the owner (`checkParticipant`, `work_service.go:459`).
#
# ⛔ AND WHY HERE AND NOT IN THE ENGINE'S SEEDER, which would be the lasting option. Because THERE IT IS NOT YET POSSIBLE:
#    `seedDemoEstate` runs in `boot.go:1915` and the demo superadmin is born afterwards, in
#    `BootstrapSuperadminOwning` (`demo.go:346`) — the comment at `demo.go:338` says so. With
#    `owner_kind=user` there is no user to own it, and `owner_kind=agent` requires an `identity_id` that
#    the seed does not set. Here the token ALREADY exists, so the owner is eligible. Seeding it in the engine
#    remains open work; this unblocks the captures without faking anything.
#
# ⛔ MEASURED TRAP, in case someone moves this to the engine: `brief_hash` is 32 RAW bytes
#    (`work_state.go:95` -> `hashBytes` returns `s[:]`), and `demoSeedHash` (`demo.go:325`) returns
#    HEX. The helper at hand produces garbage. Through the API it is not touched: the engine computes it.
#
# ⛔ IT FAILS RED, ON PURPOSE. A seeding that fails silently produces EXACTLY the same empty photo
#    as not seeding, and we would read it as «it is already fixed». That is why at the end the
#    list is RE-READ and it is demanded that it bring what was seeded: the success print verifies nothing, the re-read does.
import argparse
import json
import os
import sys
import time
import uuid
import urllib.error
import urllib.parse
import urllib.request
_ETIQUETA = 'seed-demo-work'

# ── The output boundary is shared: it is loaded, not copied ──────────────────────────────────
# ⛔ THE EXPLICIT OVERRIDE GOES FIRST, so that a battery can test a mutated library; if it goes
#    behind the script's directory, `OLIVARES_LIB_DIR` stays INERT and a mutant «survives» without
#    ever having been applied. Measured in this house.
def _busca_lib():
    import os
    candidates = [os.environ.get("OLIVARES_LIB_DIR", ""),
                  os.path.join(os.path.dirname(os.path.abspath(__file__)), "lib")]
    raiz = os.getcwd()
    for _ in range(6):
        candidates.append(os.path.join(raiz, "scripts", "lib"))
        raiz = os.path.dirname(raiz) or "/"
    for c in candidates:
        if c and os.path.isfile(os.path.join(c, "redaccion.py")):
            return c
    return None


_lib = _busca_lib()
if _lib is None:
    print("%s: \u26d4 COULD NOT LOOK: cannot find `scripts/lib/redaccion.py`. Without the output "
          "boundary, execution is refused: `urlopen` follows 30x redirects and copies `Authorization` to ANOTHER origin."
          % _ETIQUETA, file=sys.stderr)
    sys.exit(2)
sys.path.insert(0, _lib)
from redaccion import Redactor, abre, instala_excepthook  # noqa: E402
from demo_edition import edition_refusal, keeps_action  # noqa: E402

# Every byte this script prints crosses this redactor: the engine's error bodies are written by the
# server and can echo a header or a credential the script never meant to publish.
_R = Redactor()
DEMO_PASSWORD = "olivares-demo-estate"


class _RedactedStream:
    """A text stream that runs the redactor before a byte reaches the terminal or a capture log."""

    def __init__(self, stream):
        self._stream = stream

    def write(self, text):
        return self._stream.write(_R(text))

    def flush(self):
        self._stream.flush()

    def __getattr__(self, name):
        return getattr(self._stream, name)


# The demo estate tells a story so that the capture shows DISTINCT states (badges,
# priorities, kinds) instead of five identical rows.
#
# ⛔ ONLY STATES REACHABLE BY COMMAND, and this is NOT laziness. The transitions are commands
#    (`item.ready`, `item.block`, `item.unblock`, `item.submit`, `item.complete`, `item.archive`,
#    `item.fail`, `item.cancel` — `work_state.go:308-316`), and **`active` is NOT among them**: an
#    item moves to `active` when an agent CLAIMS ITS LEASE (`work_lease.go:766`). Fabricating an
#    `active` without a lease would be painting a state that the product cannot produce, which is precisely
#    what this seeding exists not to do. So the photo shows draft / ready / blocked, which are
#    the three that a freshly populated backlog really has.
#
# ⛔ And `item.block` REQUIRES `code` and `reason` (`work_state.go:312`): a block without a reason is not
#    accepted. Good: a backlog whose blocked item does not say why is exactly the useless screen
#    that we do not want to photograph.
ITEMS = [
    {
        "work_kind": "implementation", "priority": "p1",
        "title": "Migrate the billing connector to the governed model registry",
        "brief_md": "The billing connector still resolves models by name. Move it to the governed "
                    "registry so cost attribution and policy apply to every call.",
        "acceptance": ["Every model call resolves through the registry",
                       "Cost rows carry a governed model ref"],
        "cmds": ["item.ready"],
    },
    {
        "work_kind": "review", "priority": "p0",
        "title": "Review egress policy for the PR-reviewer agent",
        "brief_md": "The PR-reviewer agent reaches GitHub and the internal filesystem. Confirm the "
                    "egress allowlist matches what the access map observes.",
        "acceptance": ["Allowlist matches observed edges"],
        # draft -> ready -> blocked: blocking is NOT legal from `draft`
        # (`work_service.go:944` accepts ready/active/review), so both commands go.
        "cmds": ["item.ready", "item.block"], "code": "awaiting_evidence",
        "reason": "The observed egress edges are still being collected; the review resumes when the access map finishes its sweep.",
    },
    {
        "work_kind": "implementation", "priority": "p2",
        "title": "Add retention windows to the evidence ledger export",
        "brief_md": "Exports currently carry the full ledger. Add a retention window so operators "
                    "can hand auditors a bounded artefact.",
        "acceptance": ["Export accepts a window", "Rows outside the window are absent"],
        "cmds": ["item.ready"],
    },
    {
        "work_kind": "investigation", "priority": "p2",
        "title": "Why does the nightly eval suite drift on weekends?",
        "brief_md": "Pass rate drops on Saturday runs and recovers on Monday. Find the mechanism "
                    "before changing the threshold.",
        "acceptance": ["Mechanism named with evidence"],
        "cmds": [],  # stays in draft: the capture must also show that state
    },
    {
        "work_kind": "implementation", "priority": "p3",
        "title": "Surface the kill-switch reason in the session viewer",
        "brief_md": "When a session is halted the viewer shows the state but not the reason. "
                    "Surface the reason and who set it.",
        "acceptance": ["Reason visible", "Actor visible"],
        "cmds": ["item.ready"],
    },
]

# DecisionsPanel asks for 50 effective heads per page
# (`web/src/features/work/decisions-panel.tsx:56`). One row beyond that exact contract is the
# smallest estate that can expose and exercise the second-page affordance.
DECISION_PAGE_SIZE = 50
DEFAULT_DECISION_COUNT = DECISION_PAGE_SIZE + 1

# The observed live session seeded by cmd/olivares/seed/seed.go. The demo agent announces this
# provider id so the real run is joined to the telemetry row instead of forming an orphan.
DEMO_LIVE_SESSION = "sess-coder-7a3f"


def pedir(base, token, tenant, metodo, ruta, cuerpo=None, cabeceras=None):
    datos = json.dumps(cuerpo).encode() if cuerpo is not None else None
    req = urllib.request.Request(base + ruta, data=datos, method=metodo)
    req.add_header("Authorization", "Bearer " + token)
    req.add_header("X-Olivares-Tenant", tenant)
    if datos is not None:
        req.add_header("Content-Type", "application/json")
        # ⛔ Every work mutation requires `Idempotency-Key` and it has to PARSE as an ID
        #    (`work_service.go:1468`). One per request: reusing it would make the second one be
        #    answered as a REPLAY of the first and we would seed a single item believing that five go in.
        req.add_header("Idempotency-Key", str(uuid.uuid4()))
    for k, v in (cabeceras or {}).items():
        req.add_header(k, v)
    try:
            # `abre` instead of `urlopen`: it does not follow 30x. See the measured reason in the library.
        with abre(req, timeout=30) as r:
            body_txt = r.read().decode()
            return r.status, (json.loads(body_txt) if body_txt else {})
    except urllib.error.HTTPError as e:
        # The body is written by the server: it may echo the request's Authorization header back.
        return e.code, {"error": _R(e.read().decode())[:400]}


def sembrar_decisiones(base, token, tenant, work_item_id, version, cantidad):
    """Create enough effective heads to make DecisionsPanel expose its next page."""
    for index in range(1, cantidad + 1):
        # The key, the statement and the authority are on screen in the Decisions panel: plain names, not
        # the harness's own.
        key = "scope-%03d" % index
        body = {
            "command": "decision.set",
            "work_item_id": work_item_id,
            "decision_key": key,
            "subject_kind": "work.scope",
            "subject_ref": work_item_id,
            "statement_md": "Decision %d: keep this item inside the governed scope." % index,
            "rationale_md": "Agreed when the item was scoped; every key is its own effective decision.",
            "authority_ref": "governance/scope-review",
        }
        code, result = pedir(
            base, token, tenant, "POST", "/v1/m/sessions/decisions?mode=apply", body,
            {"If-Match": '"v%d"' % version})
        if code not in (200, 201):
            print("ERROR: creating decision %d/%d (v%d) -> %s %s"
                  % (index, cantidad, version, code, result), file=sys.stderr)
            return 1
        version = result.get("version") or (version + 1)

    # Re-read the exact page the console reads. A limit=100 count would prove rows exist, but not
    # that the first page carries the cursor which makes `Load more` reachable.
    path = "/v1/m/sessions/decisions?effective=true&limit=%d" % DECISION_PAGE_SIZE
    code, page = pedir(base, token, tenant, "GET", path)
    if code != 200:
        print("ERROR: could not reread the first decisions page (%s) %s"
              % (code, page), file=sys.stderr)
        return 1
    items = page.get("items") or []
    cursor = page.get("next_cursor")
    if len(items) != DECISION_PAGE_SIZE or page.get("has_more") is not True or not cursor:
        print("ERROR: pagination not demonstrated: items=%d has_more=%r next_cursor=%r"
              % (len(items), page.get("has_more"), bool(cursor)), file=sys.stderr)
        return 1
    second_path = path + "&" + urllib.parse.urlencode({"cursor": cursor})
    code, second = pedir(base, token, tenant, "GET", second_path)
    second_items = second.get("items") or []
    if code != 200 or not second_items:
        print("ERROR: the cursor exists but the second page could not be reread (%s) %s"
              % (code, second), file=sys.stderr)
        return 1
    print("decisions seeded and REREAD: %d · first page %d · second page %d · "
          "has_more=true · next_cursor=present"
          % (cantidad, len(items), len(second_items)))
    return 0


# ── CATALOG ──────────────────────────────────────────────────────────────────────────────────
# `/catalog` came out with 410 characters: table headers and «No catalog entries created yet». The
# catalog is what a CTO looks at first —what is approved for use— so a demo with an
# empty catalog says that there is nothing to govern.
#
# The lifecycle is real: `POST /entries` leaves the entry in `draft`, and `submit` / `approve` /
# `deprecate` are routes of their own (`web/src/features/catalog/api.ts:66-76`). All three are used so
# that the photo shows the four states that the type declares (`types.ts:22`), not five identical rows.
ENTRADAS = [
    {"kind": "agent", "slug": "claude-code-reviewer", "version": "2.4.0",
     "name": "Claude Code — PR reviewer",
     "summary": "Reviews pull requests against the house style guide and the security checklist. "
                "Read-only on the repository; posts findings as review comments.",
     "state": "approved"},
    {"kind": "mcp", "slug": "github-mcp", "version": "1.11.0",
     "name": "GitHub MCP server",
     "summary": "Issues, pull requests and code search over the org's repositories. Scoped to the "
                "repositories the calling workspace declares.",
     "state": "approved"},
    {"kind": "skill", "slug": "sql-explain", "version": "0.9.2",
     "name": "SQL explain and cost review",
     "summary": "Explains a query plan and flags full scans over governed tables before the query "
                "reaches production.",
     "state": "pending"},
    {"kind": "connector", "slug": "snowflake-governed", "version": "3.0.1",
     "name": "Snowflake (governed)",
     "summary": "Read path to the analytics warehouse with column masking applied at the connector, "
                "so masked columns never reach a model context.",
     "state": "approved"},
    {"kind": "template", "slug": "incident-review", "version": "1.2.0",
     "name": "Incident review workspace",
     "summary": "Pre-wired workspace for post-incident review: transcript retention on, egress "
                "restricted to the ticketing system.",
     "state": "draft"},
    {"kind": "model", "slug": "claude-opus-legacy", "version": "1.0.0",
     "name": "Claude Opus (legacy pin)",
     "summary": "Superseded by the current Opus pin. Kept for reproducing audits raised before the "
                "migration; not for new work.",
     "state": "deprecated"},
]


def sembrar_catalogo(base, token, tenant):
    """Catalog entries with their REAL lifecycle, not rows in `draft`."""
    created_items = 0
    for e in ENTRADAS:
        cuerpo = {"kind": e["kind"], "name": e["name"], "slug": e["slug"],
                  "version": e["version"], "summary": e["summary"]}
        code, response_body = pedir(base, token, tenant, "POST", "/v1/m/catalog/entries", cuerpo)
        if edition_refusal(code, response_body) and created_items == 0 and edicion_de_la_build(base, token, tenant) == "community":
            # The estate is the edition it runs on (scripts/lib/demo_edition.py): not in this edition.
            print("catalog seed SKIPPED: %s" % edition_refusal(code, response_body))
            return 0
        if code not in (200, 201):
            print("ERROR: catalog %s -> %s %s" % (e["slug"], code, response_body), file=sys.stderr)
            return 1
        eid = response_body.get("id")
        if not eid:
            print("ERROR: entry %s returns no id: %s" % (e["slug"], list(response_body)[:8]),
                  file=sys.stderr)
            return 1
        created_items += 1
        # draft -> pending -> approved; `deprecate` requires being approved first.
        steps = {"draft": [], "pending": ["submit"],
                 "approved": ["submit", "approve"],
                 "deprecated": ["submit", "approve", "deprecate"]}[e["state"]]
        for paso in steps:
            code, r = pedir(base, token, tenant, "POST",
                            "/v1/m/catalog/entries/%s/%s" % (eid, paso), {})
            if code not in (200, 201):
                print("ERROR: catalog %s %s -> %s %s" % (e["slug"], paso, code, r),
                      file=sys.stderr)
                return 1

    # The same rule as in work: the STATES are re-read, not the count.
    code, listing = pedir(base, token, tenant, "GET", "/v1/m/catalog/entries?limit=100")
    if code != 200:
        print("ERROR: could not reread the catalog (%s) %s" % (code, listing), file=sys.stderr)
        return 1
    items = listing.get("items") or []
    states = {}
    for it in items:
        states[it.get("status")] = states.get(it.get("status"), 0) + 1
    if len(items) < len(ENTRADAS) or len(states) < 3:
        print("ERROR: catalog seeded %d, list %d, states %s"
              % (created_items, len(items), states), file=sys.stderr)
        return 1
    print("catalog seeded and REREAD: %d · states %s" % (len(items), states))
    return 0


def edicion_de_la_build(base, token, tenant):
    """The edition the server declares, or None (the error already printed) when it cannot be known."""
    code, info = pedir(base, token, tenant, "GET", "/v1/server-info")
    edition = info.get("edition") if isinstance(info, dict) else None
    if code != 200 or edition not in ("community", "business", "enterprise"):
        print("ERROR: could not determine the build edition (%s)" % code, file=sys.stderr)
        return None
    return edition


# ── DEPLOY ───────────────────────────────────────────────────────────────────────────────────
# `/deploy` came out with «No deployments declared yet» occupying the main region. Deploy is the
# DESIRED state of what runs, so empty says that nothing is deployed — just the opposite
# of what the access map shows two screens further on.
#
# ⛔ THE SUBJECT IS RESOLVED, NOT INVENTED. A definition points at a real `subject_ref`; writing
#    an id by hand would give rows that point at nothing and a broken detail screen. The agents
#    that the seeding ALREADY created are read and those are deployed.
def sembrar_deploy(base, token, tenant):
    edition = edicion_de_la_build(base, token, tenant)
    if edition is None:
        return 1
    if edition == "community":
        print("deploy seed SKIPPED: deployment is a Business capability")
        return 0
    # The agents belong to the CORE, not to a module: `/v1/agents`, not `/v1/m/agents` (the embedded
    # contract publishes both forms for different families and the wrong one gives 404, not empty).
    code, ags = pedir(base, token, tenant, "GET", "/v1/agents?limit=100")
    if code != 200:
        print("ERROR: could not read agents (%s) %s" % (code, ags), file=sys.stderr)
        return 1
    agents_list = [a for a in (ags.get("items") or []) if a.get("id")]
    if not agents_list:
        print("ERROR: no seeded agents: there is no deployment subject", file=sys.stderr)
        return 1

    ENVIRONMENTS = [
        ("production", "k8s://prod-eu-west-1/olivares-agents", 3),
        ("staging", "k8s://stage-eu-west-1/olivares-agents", 1),
    ]
    created_items = 0
    for i, ag in enumerate(agents_list[:3]):
        environment, destino, replicas = ENVIRONMENTS[i % len(ENVIRONMENTS)]
        cuerpo = {
            "subject_kind": "agent",
            "subject_ref": ag["id"],
            "name": "%s (%s)" % (ag.get("name") or ag["id"], environment),
            "environment": environment,
            "target": destino,
            "runtime": "container",
            "spec": {
                "image": "ghcr.io/olivaresai/agent-runtime:26.8.0",
                "replicas": replicas,
                "resources": {"cpu": "500m", "mem": "1Gi"},
            },
        }
        code, response_body = pedir(base, token, tenant, "POST", "/v1/m/deploy/definitions", cuerpo)
        if code not in (200, 201):
            print("ERROR: deploy %s -> %s %s" % (cuerpo["name"][:40], code, response_body), file=sys.stderr)
            return 1
        created_items += 1

    code, listing = pedir(base, token, tenant, "GET", "/v1/m/deploy/definitions?limit=100")
    if code != 200:
        print("ERROR: could not reread deploy (%s) %s" % (code, listing), file=sys.stderr)
        return 1
    items = listing.get("items") or []
    if len(items) < created_items:
        print("ERROR: seeded %d deployments but the list returns %d" % (created_items, len(items)),
              file=sys.stderr)
        return 1
    environments = sorted({it.get("environment") for it in items})
    print("deploy seeded and REREAD: %d definitions · environments %s" % (len(items), environments))
    return 0


# ── HEALTH & SLA ─────────────────────────────────────────────────────────────────────────────
# `/health` came out with four counters at zero and «No subjects monitored yet», and **that is also seen
# on the FIRST screen**: the «Health & SLA» tile of the Overview shows a dash and «No health checks
# yet». That is, the gap does not cost one capture, it costs two, and one of them is the one that opens the demo.
#
# ⛔ The subject is RESOLVED from the seeded agents, as in deploy: a check that watches a
#    nonexistent `subject_ref` gives a row that leads nowhere.
#
# ⛔ And THE TARGETS ARE REALISTIC, NOT ROUND. `sla_target_ppm` in parts per million: 999_000 is
#    99.9 % and 995_000 is 99.5 %. Putting 1_000_000 (100 %) would be declaring an SLA that nobody signs.
#
# ⛔ And `grace_factor` goes as an INTEGER. The console's type declares it `number` (`health/types.ts:80`),
#    but the engine decodes it into `int64` (`modules/health/checks.go:22`), so a `2.0` from
#    JavaScript-as-float comes out rejected with «invalid JSON body» — a 400 that does not say which
#    field. Measured here: the console's type admits `2.5` and the engine does not.
# ⛔ THE INTERVALS ARE LONG ON PURPOSE, and this is a FINDING, not a preference. With
#    `expected_interval_seconds: 300` and `grace 2`, a check goes stale at TEN MINUTES: the
#    staleness sweep degrades it and opens an incident, and does exactly what it should. But a full
#    capture run lasts longer than that, so the photo of `/health` —and the first-screen
#    tile— came out different depending on AT WHAT MINUTE it was fired. Measured: at seeding time,
#    «2/3 healthy»; an hour later, «0/3 healthy · 3 open incidents» with the same data.
#    An hourly cadence is realistic for an agent liveness check and survives the whole run
#    with margin. The product does not change; what changes is not photographing a transit state.
HEALTH_CHECKS = [
    {"name": "PR reviewer liveness", "interval": 3600, "grace": 2, "sla": 999000,
     "state": "healthy", "latency": 42, "detail": ""},
    {"name": "Indexer heartbeat", "interval": 7200, "grace": 3, "sla": 995000,
     "state": "degraded", "latency": 2100,
     "detail": "Indexing lag above the target window; the backlog is draining."},
    {"name": "Coder session liveness", "interval": 3600, "grace": 2, "sla": 999000,
     "state": "healthy", "latency": 87, "detail": ""},
]


def sembrar_health(base, token, tenant):
    code, ags = pedir(base, token, tenant, "GET", "/v1/agents?limit=100")
    if code != 200:
        print("ERROR: could not read agents (%s) %s" % (code, ags), file=sys.stderr)
        return 1
    agents_list = [a for a in (ags.get("items") or []) if a.get("id")]
    if not agents_list:
        print("ERROR: no agents: there is no monitoring subject", file=sys.stderr)
        return 1

    created_rows = 0
    for i, spec in enumerate(HEALTH_CHECKS):
        ag = agents_list[i % len(agents_list)]
        cuerpo = {
            "name": spec["name"],
            "subject_kind": "agent",
            "subject_ref": ag["id"],
            "expected_interval_seconds": spec["interval"],
            "grace_factor": spec["grace"],
            "sla_target_ppm": spec["sla"],
            "desired_status": "active",
        }
        code, response_body = pedir(base, token, tenant, "POST", "/v1/m/health/checks", cuerpo)
        if code not in (200, 201):
            print("ERROR: health %s -> %s %s" % (spec["name"], code, response_body), file=sys.stderr)
            return 1
        created_rows += 1

        # ⛔ A CHECK WITHOUT PROOF IS NOT HEALTHY: IT IS WITHOUT NEWS, and the first screen
        #    sums it up as «0/3 healthy» — which in front of a CTO says that the estate is broken, and is WORSE
        #    than the emptiness that we came to fix. Health comes from liveness evidence
        #    (`modules/health/doc.go:24`), so the proof that a real health-checker
        #    would send at its cadence is sent: `POST /checks/{id}/report`.
        #
        # ⛔ And ONE GOES `degraded` ON PURPOSE. An all-green estate proves nothing: the
        #    product shines when it SHOWS what it has caught, with its detail and its latency. It is
        #    also more believable: three out of three perfect is a demo, two and one degrading is
        #    a real house.
        cid = response_body.get("id")
        if not cid:
            print("ERROR: check %s returns no id: %s" % (spec["name"], list(response_body)[:8]),
                  file=sys.stderr)
            return 1
        code, r = pedir(base, token, tenant, "POST",
                        "/v1/m/health/checks/%s/report" % cid,
                        {"state": spec["state"], "latency_ms": spec["latency"],
                         "detail": spec["detail"]})
        if code not in (200, 201, 204):
            print("ERROR: report %s -> %s %s" % (spec["name"], code, r), file=sys.stderr)
            return 1

    code, listing = pedir(base, token, tenant, "GET", "/v1/m/health/checks?limit=100")
    if code != 200:
        print("ERROR: could not reread health (%s) %s" % (code, listing), file=sys.stderr)
        return 1
    items = listing.get("items") or []
    if len(items) < created_rows:
        print("ERROR: seeded %d health checks but the list returns %d" % (created_rows, len(items)),
              file=sys.stderr)
        return 1
    # The STATES are re-read, not the count: three checks «without news» would give the same number
    # and the wrong screen.
    states = {}
    for it in items:
        states[it.get("state") or it.get("status")] = \
            states.get(it.get("state") or it.get("status"), 0) + 1
    print("health seeded and REREAD: %d checks · states %s" % (len(items), states))
    return 0


# ── COST (FinOps) ────────────────────────────────────────────────────────────────────────────
# The first screen summed up the spend as **$1.43**. The trend line was there, the percentage
# was there, and even so the figure reads like a toy: in front of a CTO, $1.43 is not «little spend», it is «nobody
# uses this». The owner's order for wave 1 asks for **costs with trend**, and a trend over
# six samples is not a trend.
#
# ⛔ THIS IS NOT INVENTING PRODUCT, and the distinction matters. A capability that does not exist
#    is not fabricated: VOLUME is given to a demo estate that is already synthetic by construction (agents,
#    workspaces and evals are too). The cost enters through the SAME canonical route that a real
#    `cost_report` would use —`POST /v1/m/finops/cost`, which shares dedup, attribution and ledger with the
#    bus (`modules/finops/api.go:332-338`)— so what is seen on screen is COMPUTED by the
#    product, not written by hand into a view.
#
# ⛔ And THE SHAPE OF THE SERIES IS REALISTIC ON PURPOSE: less spend on weekends and a gentle
#    adoption slope. A perfect straight line looks fake; a weekly jaggedness is what a real
#    deployment shows, and it also makes the trend mean something.
MODELOS_COSTE = [
    # (model_ref, provider_ref, daily-spend weight, cost per 1k output tokens in micro-USD)
    ("claude-opus-5-6", "anthropic", 0.62, 75000),
    ("claude-sonnet-5-5", "anthropic", 0.30, 15000),
    ("gpt-5-codex", "openai", 0.08, 10000),
]


# The recorded estate's month: a small team, so its days add up to about $180 of the $400 monthly budget
# that seed-demo-dataset.py sets. The models are the ones its recorded sessions ran on.
LARKSPUR_DAY_MICRO = 5_800_000
LARKSPUR_MODELS = [
    ("claude-sonnet-5-5", "anthropic", 0.52, 15000),
    ("gpt-5-codex", "openai", 0.24, 10000),
    ("gemini-4-neon", "google", 0.15, 12000),
    ("grok-code-fast-1", "xai", 0.09, 1500),
]


def sembrar_coste(base, token, tenant, dias=30, day_micro=165_000_000, models=MODELOS_COSTE):
    """Daily cost series through the canonical ingestion route: `day_micro` on the first working day."""
    edition = edicion_de_la_build(base, token, tenant)
    if edition is None:
        return 1
    if edition == "community":
        print("cost seed SKIPPED: FinOps spend analysis is a Business capability")
        return 0

    import datetime
    today = datetime.datetime.now(datetime.timezone.utc).replace(
        hour=12, minute=0, second=0, microsecond=0)
    sent = 0
    total_micro_usd = 0
    for d in range(dias, 0, -1):
        dia = today - datetime.timedelta(days=d)
        # Weekends at 35 %: the jaggedness is what makes the trend legible.
        weekend = dia.weekday() >= 5
        factor = 0.35 if weekend else 1.0
        # Adoption: rises ~55 % across the window, without being a straight line.
        adoption = 1.0 + 0.55 * (dias - d) / dias
        # Around the slope, no two days alike: +/-14 % from the date itself, so every run writes the same series.
        uneven = 0.86 + 0.28 * ((dia.toordinal() * 37) % 101) / 100
        base_day_micro = day_micro * factor * adoption * uneven
        for model_ref, provider_ref, weight, micro_per_1k in models:
            cost = int(base_day_micro * weight)
            if cost <= 0:
                continue
            output_tokens = max(1, int(cost / micro_per_1k * 1000))
            input_tokens = output_tokens * 7                      # prompts weigh more than responses
            cuerpo = {
                "provider_ref": provider_ref,
                "model_ref": model_ref,
                "input_tokens": input_tokens,
                "output_tokens": output_tokens,
                "cache_read_tokens": int(input_tokens * 0.4),
                "cost_micro_usd": cost,
                "occurred_at": dia.isoformat().replace("+00:00", "Z"),
                "provenance": "cost_report",
            }
            code, r = pedir(base, token, tenant, "POST", "/v1/m/finops/cost", cuerpo)
            if code not in (200, 201, 202):
                print("ERROR: cost %s %s -> %s %s" % (model_ref, dia.date(), code, r),
                      file=sys.stderr)
                return 1
            sent += 1
            total_micro_usd += cost

    # ⛔ The SUMMARY that the screen paints is re-read, not the count of POSTs: ingestion deduplicates
    #    by natural key, so «202 accepted» does not promise a new row.
    code, res = pedir(base, token, tenant, "GET", "/v1/m/finops/spend/summary")
    if code != 200:
        print("ERROR: could not reread the spending summary (%s) %s" % (code, res), file=sys.stderr)
        return 1
    seen = res.get("total_micro_usd") or 0
    if seen < total_micro_usd * 0.5:
        print("ERROR: sent %.2f USD but the summary shows %.2f — ingestion did not complete"
              % (total_micro_usd / 1e6, seen / 1e6), file=sys.stderr)
        return 1
    print("cost seeded and REREAD: %d samples · summary $%.2f · %d models"
          % (sent, seen / 1e6, len(res.get("by_model") or [])))
    return 0


def sembrar_dashboard(base, token, tenant):
    """One saved dashboard, shared with the organization, so Dashboards lists a real one."""
    if edicion_de_la_build(base, token, tenant) == "community":
        print("dashboard seed SKIPPED: saved dashboards are a Business capability")
        return 0
    code, r = pedir(base, token, tenant, "POST", "/v1/m/consoleviews/views",
                    {"feature_id": "executive", "name": "Monthly review", "params": {"range": "30d"}, "shared": True})
    if code not in (200, 201):
        print("ERROR: saved dashboard -> %s %s" % (code, r), file=sys.stderr)
        return 1
    return 0


# ── CONTROL CONSOLE (people) ────────────────────────────────────────────────────────────────
# `/console` came out with ONE user, «No groups», and a whole blank panel: «Pending invitations —
# No pending invitations». A control console with a single user says «nobody administers this», which
# is the opposite of what the screen exists to show.
#
# ⛔ TWO MODES, ON PURPOSE. `POST /v1/onboard` accepts `password` (direct sign-up: enters the roster
#    as an active member) and `invite` (stays pending acceptance). BOTH are used: the first
#    fill the roster with distinct roles, and the second fill the empty panel with what that panel
#    exists to show — real invitations, issued by the product, not a painted row.
#
# ⛔ And THE ROSTER FIXES SOMETHING ELSE, as a side effect: the screens that resolve a `user_id` against
#    `/v1/members` only had ONE person to resolve. With a real roster, name
#    resolution is seen working instead of always falling to the same place.
PERSONAS = [
    {"email": "r.okafor@olivares.local", "nombre": "Rehema Okafor", "rol": "admin", "modo": "password"},
    {"email": "j.lindqvist@olivares.local", "nombre": "Johan Lindqvist", "rol": "editor", "modo": "password"},
    {"email": "m.tanaka@olivares.local", "nombre": "Mei Tanaka", "rol": "editor", "modo": "password"},
    {"email": "s.abadi@olivares.local", "nombre": "Sami Abadi", "rol": "viewer", "modo": "password"},
    # Pending: they are the ones that fill the panel that came out blank.
    {"email": "new.reviewer@olivares.local", "nombre": "Ana Ferreira", "rol": "editor", "modo": "invite"},
    {"email": "audit.contractor@olivares.local", "nombre": "Priya Raman", "rol": "viewer", "modo": "invite"},
]


def sembrar_consola(base, token, tenant):
    # Create the new account and its first membership atomically through the
    # published product API. A separate later grant must not join an existing
    # non-member without its holder's consent. Pending invitations remain unseeded.
    signups, expected = 0, {}
    for p in PERSONAS:
        if p["modo"] != "password":
            continue                      # Pending invitations use the real invitation ceremony.
        code, u = pedir(base, token, tenant, "POST", "/v1/users",
                        {"email": p["email"], "display_name": p["nombre"],
                         "password": DEMO_PASSWORD, "superadmin": False,
                         "tenant": tenant, "role": p["rol"]})
        if code not in (200, 201):
            print("ERROR: create user %s -> %s %s" % (p["email"], code, u), file=sys.stderr)
            return 1
        uid = u.get("id") or u.get("user_id")
        if not uid:
            print("ERROR: /v1/users returns no id: %s" % list(u)[:8], file=sys.stderr)
            return 1
        membership = u.get("membership") or {}
        if (membership.get("user_id") != uid or membership.get("tenant") != tenant
                or membership.get("role") != p["rol"]):
            print("ERROR: created account lacks the requested first membership", file=sys.stderr)
            return 1
        expected[uid] = p["rol"]
        signups += 1

    # Reread every new account and role; a count alone does not prove roster membership.
    code, members = pedir(base, token, tenant, "GET", "/v1/members")
    if code != 200:
        print("ERROR: could not reread the membership list (%s) %s" % (code, members), file=sys.stderr)
        return 1
    roster = members.get("items") or []
    reread = {member.get("user_id"): member.get("role") for member in roster}
    if any(reread.get(uid) != role for uid, role in expected.items()):
        print("ERROR: tenant roster does not contain every requested new member and role", file=sys.stderr)
        return 1
    n_members = len(roster)
    con_nombre = sum(1 for m in (members.get("items") or []) if m.get("display_name"))
    if n_members < signups:
        print("ERROR: %d registrations but the membership list returns %d" % (signups, n_members), file=sys.stderr)
        return 1
    print("console seeded and REREAD: %d members (%d named) · invitations NOT seeded "
          "(use the invitation flow)" % (n_members, con_nombre))
    return 0


# ── PERMISSIONS (HITL approval queue) ──────────────────────────────────────────────────────────
# `/permissions` opens on the approval queue, and it came out empty. It is one of the screens that BEST
# tell the product —a human deciding about what an agent wants to do— and blank it
# tells nothing. The other tabs did have data, but the one that is photographed is the default.
#
# ⛔ The requests describe acts that an agent REALLY asks for in this estate: touching production,
#    exporting evidence, widening a scope. None of «approval 1 / approval 2»: if the photo has
#    to show why the queue exists, the reason is read in the row.
APROBACIONES = [
    {"accion": "deploy.promote", "sujeto_kind": "deployment", "sujeto_ref": "billing-connector/production",
     "razon": "Promote the billing connector to production. Touches a governed warehouse read path, "
              "so it needs a human decision before it runs.",
     "aprobaciones": 2, "expira": 172800},
    {"accion": "evidence.export", "sujeto_kind": "audit", "sujeto_ref": "q3-soc2-evidence",
     "razon": "Export the Q3 evidence ledger for the external auditor. Leaves the estate, so it is "
              "gated on a named approver.",
     "aprobaciones": 1, "expira": 604800},
    {"accion": "scope.extend", "sujeto_kind": "agent", "sujeto_ref": "agent-claude-review-3",
     "razon": "The PR reviewer is asking for write access to the release branch. Read-only today; "
              "this would change what it can do, not just what it can see.",
     "aprobaciones": 2, "expira": 86400},
]


def sembrar_permisos(base, token, tenant):
    created_items = 0
    edicion = edicion_de_la_build(base, token, tenant)
    if edicion is None:
        return 1
    for a in APROBACIONES:
        # A Community estate holds no approval for a Business action (scripts/lib/demo_edition.py).
        if not keeps_action(edicion, a["accion"]):
            continue
        cuerpo = {"action": a["accion"], "subject_kind": a["sujeto_kind"],
                  "subject_ref": a["sujeto_ref"], "reason": a["razon"],
                  "required_approvals": a["aprobaciones"],
                  "expires_in_seconds": a["expira"]}
        code, response_body = pedir(base, token, tenant, "POST", "/v1/m/governance/approvals", cuerpo)
        if code not in (200, 201):
            print("ERROR: approval %s -> %s %s" % (a["accion"], code, response_body), file=sys.stderr)
            return 1
        created_items += 1

    code, listing = pedir(base, token, tenant, "GET", "/v1/m/governance/approvals?limit=100")
    if code != 200:
        print("ERROR: could not reread the queue (%s) %s" % (code, listing), file=sys.stderr)
        return 1
    items = listing.get("items") or []
    if len(items) < created_items:
        print("ERROR: created %d approvals but the queue returns %d" % (created_items, len(items)),
              file=sys.stderr)
        return 1
    states = {}
    for it in items:
        states[it.get("status") or it.get("state")] = \
            states.get(it.get("status") or it.get("state"), 0) + 1
    print("permissions seeded and REREAD: %d queued · states %s" % (len(items), states))
    return 0


# ── CLAUDE POLICY (ALLOWED-vs-OBSERVED drift) ───────────────────────────────────────────────────
# `/claude-policy` opens on «Drift & posture» and came out with a single panel: «No drift findings».
#
# ⛔ And HERE A FINDING IS NOT INJECTED, because it cannot be and because it must not be: `/v1/m/security`
#    **has no ingestion route**. The findings are DERIVED by the engine. The honest way for
#    drift to appear is the product's: a policy is PUBLISHED and then a host CHECKS IN with what it
#    really observes; the check-in path computes the drift with the connector's verified logic
#    (`VerifyDriftJSON`, never reimplemented) and records it as a real Finding
#    (`claudepolicy_truth.go:30-45`).
#
# ⛔ Two hosts comply and one does not. That is the point of the screen: **not** that there is a policy, but that
#    the plane knows WHERE it is not being applied. An estate with no drift at all does not show the feature.
POLITICA = '{"permissions":{"deny":["Bash(curl:*)","Read(./.env)"]}}'
HOSTS = [
    ("laptop-eng-014", '{"permissions":{"deny":[]}}'),                      # drift: no rules
    ("build-runner-02", POLITICA),                                          # cumple
    ("laptop-eng-031", POLITICA),                                           # cumple
]


def sembrar_politica(base, token, tenant):
    code, pub = pedir(base, token, tenant, "POST",
                      "/v1/m/claude-policy/managed-settings/publish",
                      {"content": POLITICA, "note": "Baseline for the demo estate"})
    # Managed settings are placed above Community: a Community engine refuses them with 403
    # edition_required, which is the edition and not a seeding failure (scripts/lib/demo_edition.py). The
    # same refusal from a paid edition, any other refusal and any 501 stay errors.
    if edition_refusal(code, pub) and edicion_de_la_build(base, token, tenant) == "community":
        print("policy seed SKIPPED: %s" % edition_refusal(code, pub))
        return 0
    if code not in (200, 201):
        print("ERROR: publish policy -> %s %s" % (code, pub), file=sys.stderr)
        return 1
    art = pub.get("artifact") or {}
    rev, sha, fingerprint = pub.get("revision"), art.get("artifact_sha256"), art.get("key_fingerprint")
    if not (rev and sha and fingerprint):
        print("ERROR: publication returns no revision/SHA/fingerprint: %s" % list(pub)[:8],
              file=sys.stderr)
        return 1
    # ⛔ The engine says so itself: without an observation it does NOT compute drift, and it does not fake a «no drift».
    if pub.get("drift_computed"):
        print("WARNING: publication claims to have calculated drift before any observation",
              file=sys.stderr)

    drifts = 0
    for scope, observed in HOSTS:
        code, chk = pedir(base, token, tenant, "POST",
                          "/v1/m/claude-policy/managed-settings/checkin",
                          {"scope": scope, "revision": rev, "artifact_sha256": sha,
                           "key_fingerprint": fingerprint, "observed_content": observed})
        if code not in (200, 201):
            print("ERROR: checkin %s -> %s %s" % (scope, code, chk), file=sys.stderr)
            return 1
        drifts += len(chk.get("drift") or [])

    # It is re-read where the SCREEN reads: findings of kind policy_drift, not the check-in's echo.
    code, listing = pedir(base, token, tenant, "GET",
                        "/v1/m/security/findings?kind=policy_drift&limit=100")
    if code != 200:
        print("ERROR: could not reread findings (%s) %s" % (code, listing), file=sys.stderr)
        return 1
    items = listing.get("items") or []
    if not items:
        print("ERROR: %d drifts in the check-ins but the screen shows 0" % drifts, file=sys.stderr)
        return 1
    print("policy seeded and REREAD: rev %s · %d hosts · %d drift(s) visible on the screen"
          % (rev, len(HOSTS), len(items)))
    return 0


# ── IDENTIDAD DE UN PERFIL DE PROVEEDOR ───────────────────────────────────────────────────────
# A provider profile is identified by what cannot change on it — driver, execution environment,
# canonical config_home and user_home — never by `display_name`, which is presentation an
# operator may rename or reuse. After a 409 on create, the seeder therefore walks EVERY page of
# the tenant's active profiles, keeps the candidates the server reports as local and operable,
# and confirms each one through the authorized configuration read. Exactly one exact identity
# is the profile; zero or several is red before any run exists.
PROFILE_DRIVER = "claude"
PROFILE_LIST_PAGE = 100


def perfil_lanzable_ahora(base, token, tenant, profile_ref):
    """Re-read the profile and require the facts the launch needs, as of now."""
    code, read_value = pedir(base, token, tenant, "GET",
                        "/v1/m/sessions/provider-profiles/"
                        + urllib.parse.quote(profile_ref, safe=""))
    if code != 200 or read_value.get("profile_ref") not in (None, profile_ref):
        print("ERROR: profile %s could not be reread: %s %s" % (profile_ref, code, read_value),
              file=sys.stderr)
        return False
    if (read_value.get("driver") != PROFILE_DRIVER or read_value.get("state") != "active"
            or read_value.get("local_environment") is not True or read_value.get("operable") is not True):
        print("ERROR: profile %s cannot be launched on this node right now: %s"
              % (profile_ref, read_value), file=sys.stderr)
        return False
    return True


def resolver_perfil_por_identidad(base, token, tenant, config_home, user_home):
    """Return the ONE active, local, operable profile whose immutable identity is exactly
    (claude, this environment, config_home, user_home), or None after printing why."""
    candidates = []
    cursor = None
    vistas = 0
    while True:
        ruta = "/v1/m/sessions/provider-profiles?state=active&limit=%d" % PROFILE_LIST_PAGE
        if cursor:
            ruta += "&" + urllib.parse.urlencode({"cursor": cursor})
        code, page_rows = pedir(base, token, tenant, "GET", ruta)
        if code != 200:
            print("ERROR: could not list active profiles (%s) %s" % (code, page_rows),
                  file=sys.stderr)
            return None
        vistas += 1
        for item in (page_rows.get("items") or []):
            if (item.get("driver") == PROFILE_DRIVER and item.get("state") == "active"
                    and item.get("local_environment") is True
                    and item.get("operable") is True and item.get("profile_ref")):
                candidates.append(item["profile_ref"])
        cursor = page_rows.get("cursor") if page_rows.get("has_more") else None
        if not cursor:
            break
        if vistas > 1000:
            print("ERROR: the profile list never ends (unending has_more)", file=sys.stderr)
            return None

    exact = []
    for ref in candidates:
        escaped = urllib.parse.quote(ref, safe="")
        # The authorized configuration read is the only surface that carries the homes; it
        # must answer for THIS ref, now, or the candidate cannot be confirmed.
        code, conf = pedir(base, token, tenant, "GET",
                           "/v1/m/sessions/provider-profiles/%s/configuration" % escaped)
        if code != 200:
            print("   profile %s: unauthorized or unreadable configuration (%s); discarded"
                  % (ref, code), file=sys.stderr)
            continue
        code, detail = pedir(base, token, tenant, "GET",
                              "/v1/m/sessions/provider-profiles/%s" % escaped)
        if code != 200:
            continue
        if (conf.get("profile_ref") == ref and conf.get("driver") == PROFILE_DRIVER
                and detail.get("driver") == PROFILE_DRIVER
                and conf.get("environment_ref") and detail.get("environment_ref")
                and conf.get("environment_ref") == detail.get("environment_ref")
                and detail.get("local_environment") is True
                and conf.get("config_home") == config_home
                and conf.get("user_home") == user_home):
            exact.append(ref)

    if len(exact) == 1:
        return exact[0]
    if not exact:
        print("ERROR: no active profile in this environment has these exact homes "
              "(%d candidate(s) in %d page(s)); will not launch with an unverified identity"
              % (len(candidates), vistas), file=sys.stderr)
    else:
        print("ERROR: %d profiles claim the same identity (%s); ambiguous, refusing to launch"
              % (len(exact), ", ".join(exact)), file=sys.stderr)
    return None


# ── WORKSPACE DE SESION + RUN OPERADO ───────────────────────────────────────────────────────────
# The engine seed creates observed sessions and authz workspaces, but neither sessions.workspace
# host roots nor sessions.run lifecycle rows. They are deliberately different models despite the
# shared word "workspace". Create both through their real product producers after login, then
# re-read the same endpoints used by /agentops.
def sembrar_workspace_y_run(base, token, tenant, root):
    root = os.path.realpath(root)
    if not os.path.isabs(root) or not os.path.isdir(root):
        print("ERROR: the workspace root is not an absolute directory: %r" % root,
              file=sys.stderr)
        return 1

    # Read-only is the authority the scene needs. An rw classified mount is a CRITICAL launch and
    # correctly requires the HITL bridge; weakening that gate for a screenshot would be wrong.
    code, created_ws = pedir(base, token, tenant, "POST", "/v1/m/sessions/workspaces", {
        "name": "freight-platform",
        "root_path": root,
        "mount_mode": "ro",
        "container_target": "/workspace",
        "allow_subpaths": [],
        "max_read_bytes": 1048576,
        "dlp_mode": "label",
    })
    if code not in (200, 201):
        print("ERROR: workspace %r -> %s %s" % (root, code, created_ws), file=sys.stderr)
        return 1
    workspace_ref = created_ws.get("workspace_ref")
    if not workspace_ref:
        print("ERROR: the response contains no workspace_ref: %s" % list(created_ws)[:10],
              file=sys.stderr)
        return 1

    escaped_ws = urllib.parse.quote(workspace_ref, safe="")
    code, read_ws = pedir(base, token, tenant, "GET",
                           "/v1/m/sessions/workspaces/" + escaped_ws)
    if code != 200:
        print("ERROR: could not reread the workspace (%s) %s" % (code, read_ws), file=sys.stderr)
        return 1
    if (read_ws.get("state"), read_ws.get("mount_mode"), read_ws.get("root_path")) != \
            ("active", "ro", root):
        print("ERROR: reread workspace has a different access mode: %s" % read_ws, file=sys.stderr)
        return 1

    # Browse files uses this exact jailed listing. A registered but empty/unreadable root would
    # still draw the button and then fail one interaction later, so require the synthetic tree.
    code, files = pedir(base, token, tenant, "GET",
                        "/v1/m/sessions/workspaces/%s/files?limit=50" % escaped_ws)
    names = {entry.get("name") for entry in (files.get("entries") or [])}
    required = {"README.md", "deploy", "src"}
    if code != 200 or not required.issubset(names):
        print("ERROR: Browse files does not return the expected tree (%s), names=%s response=%s"
              % (code, sorted(n for n in names if n), files), file=sys.stderr)
        return 1

    # B2: a launch names the provider PROFILE it runs under — once profiled launches are
    # enabled the engine refuses one without it. The demo home is a real, existing directory
    # inside the demo workspace root (the engine validates the paths on this host and creates
    # nothing); registering it installs nothing and logs nothing in. The launch below and the
    # /provider-profiles and /provider-bindings captures both photograph this profile.
    home_root = os.path.join(root, ".olivares-provider-home")
    config_home = os.path.join(home_root, "config")
    user_home = os.path.join(home_root, "user")
    os.makedirs(config_home, exist_ok=True)
    os.makedirs(user_home, exist_ok=True)
    profile_name = "Freight platform Claude home"
    code, created_profile = pedir(base, token, tenant, "POST",
                                  "/v1/m/sessions/provider-profiles", {
        "driver": "claude",
        "config_home": config_home,
        "user_home": user_home,
        "display_name": profile_name,
    })
    profile_ref = created_profile.get("profile_ref") if code in (200, 201) else None
    if not profile_ref and code == 409:
        # An earlier seed of this estate already owns the home. The profile IS the identity
        # of that home (driver + environment + canonical homes), so it is resolved by that
        # identity — never by its label, which anyone may rename or reuse.
        profile_ref = resolver_perfil_por_identidad(
            base, token, tenant,
            os.path.realpath(config_home), os.path.realpath(user_home))
        if not profile_ref:
            return 1
    if not profile_ref:
        print("ERROR: provider profile -> %s %s" % (code, created_profile), file=sys.stderr)
        return 1
    # Re-read IMMEDIATELY before the launch: the identity may be right and the profile
    # still not launchable here (disabled, retired, foreign, driver not operated).
    if not perfil_lanzable_ahora(base, token, tenant, profile_ref):
        return 1

    # remote-control avoids inventing an inference credential. The capture engine points its real
    # procRunner at scripts/demo-tools/demo-tool.py, so this still exercises admission, process lifecycle,
    # provider-session binding and the ledger without touching a real Claude account.
    code, created_run = pedir(base, token, tenant, "POST", "/v1/m/sessions/runs", {
        "name": "Review billing entitlements",
        "transport": "remote-control",
        "permission_mode": "default",
        "effort": "high",
        "model": "claude-opus-5-6",
        "workspace_ref": workspace_ref,
        "isolation": "native",
        # The one run that is the observed session: the stand-in announces its id only when the engine's
        # DEMO_SESSION_LIVE=1 reaches it (scripts/demo-tools/demo-tool.py), and forwarding it is the
        # administrator's, which this token is.
        "env_allow": ["DEMO_SESSION_LIVE"],
        "provider_profile_ref": profile_ref,
    })
    if code not in (200, 201):
        print("ERROR: run -> %s %s" % (code, created_run), file=sys.stderr)
        return 1
    run_ref = created_run.get("run_ref")
    if not run_ref:
        print("ERROR: the response contains no run_ref: %s" % list(created_run)[:10],
              file=sys.stderr)
        return 1

    escaped_run = urllib.parse.quote(run_ref, safe="")
    read_run = {}
    # The create response proves the process started, not that its asynchronous init frame was
    # parsed and joined. Poll that stronger fact before declaring the estate photographable.
    # A PROFILED run is joined to its session by the MANAGED row the bridge proved (live_ref),
    # never by the bare external id two homes may share (B2), so that is the fact polled here.
    for _ in range(50):
        code, read_run = pedir(base, token, tenant, "GET",
                               "/v1/m/sessions/runs/" + escaped_run)
        if (code == 200 and read_run.get("state") in ("running", "idle") and
                read_run.get("claude_session_id") == DEMO_LIVE_SESSION and
                read_run.get("live_ref")):
            break
        time.sleep(0.1)
    else:
        print("ERROR: the run is not live and bound to %s: code=%s run=%s"
              % (DEMO_LIVE_SESSION, code, read_run), file=sys.stderr)
        return 1
    live_ref = read_run["live_ref"]

    query = urllib.parse.urlencode({"live_ref": live_ref, "limit": 200})
    code, joined = pedir(base, token, tenant, "GET", "/v1/m/sessions/runs?" + query)
    refs = {item.get("run_ref") for item in (joined.get("items") or [])}
    if code != 200 or run_ref not in refs:
        print("ERROR: the provenance query by live_ref does not return run %s (%s) %s"
              % (run_ref, code, joined), file=sys.stderr)
        return 1

    code, live = pedir(base, token, tenant, "GET",
                       "/v1/m/sessions/live/by-id/" + urllib.parse.quote(live_ref, safe=""))
    if code != 200 or live.get("session_ref") != DEMO_LIVE_SESSION:
        print("ERROR: managed row %s is missing from /live/by-id (%s) %s"
              % (live_ref, code, live), file=sys.stderr)
        return 1

    print("agentops seeded and REREAD: workspace %s ro with Browse files · profile %s · run %s %s · "
          "Launched origin bound to %s through row %s"
          % (workspace_ref, profile_ref, run_ref, read_run.get("state"), DEMO_LIVE_SESSION,
             live_ref))
    return 0


def main():
    parser = argparse.ArgumentParser(
        description="Seed the real content used by demo estate captures through the API.")
    parser.add_argument("base_url")
    parser.add_argument("token", help="bearer token, or - to read OLIVARES_TOKEN")
    parser.add_argument("tenant")
    parser.add_argument("workspace_root",
                        help="disposable root to register for Browse files")
    parser.add_argument(
        "--decision-count", type=int, default=DEFAULT_DECISION_COUNT, metavar="N",
        help="effective heads (default: one console page plus one row)")
    parser.add_argument(
        "--canonical-estate", action="store_true",
        help="the demo dataset (seed-demo-dataset.py) already seeded the people, the approvals and "
             "the recorded sessions; seed only the work-console surfaces")
    args = parser.parse_args()
    if args.token == "-":
        args.token = os.environ.get("OLIVARES_TOKEN", "")
        if not args.token:
            parser.error("OLIVARES_TOKEN is required when token is -")
    if args.decision_count <= DECISION_PAGE_SIZE:
        parser.error("--decision-count must exceed the page size (%d)"
                     % DECISION_PAGE_SIZE)
    base, token, tenant = args.base_url, args.token, args.tenant
    # The token and the demo password are known secrets: remember them so a server body that echoes
    # either one is masked even when its shape is unfamiliar.
    _R.recuerda(token, DEMO_PASSWORD)
    instala_excepthook(_R, _ETIQUETA)
    # The output boundary, applied once: every print and every traceback below crosses the redactor,
    # not just the call sites that remembered to.
    sys.stdout = _RedactedStream(sys.stdout)
    sys.stderr = _RedactedStream(sys.stderr)

    code, ws = pedir(base, token, tenant, "GET", "/v1/workspaces")
    if code != 200 or not ws.get("items"):
        print("ERROR: could not resolve a workspace (%s) %s" % (code, ws), file=sys.stderr)
        return 1
    # The DEFAULT workspace, not whichever arrives first: the order of the list is not a contract and
    # the console navigates in the default one.
    default_ws = [w for w in ws["items"] if w.get("is_default")]
    workspace = (default_ws or ws["items"])[0]["id"]

    code, who = pedir(base, token, tenant, "GET", "/v1/auth/whoami")
    if code != 200:
        print("ERROR: whoami failed (%s) %s" % (code, who), file=sys.stderr)
        return 1
    # The owner is the demo user, who at this point ALREADY exists (the token proves it).
    owner = who.get("user_id") or who.get("id") or who.get("subject")
    if not owner:
        print("ERROR: whoami returns no user id: %s" % list(who)[:8], file=sys.stderr)
        return 1

    created_rows = []
    item_para_decisiones = None
    for spec in ITEMS:
        cuerpo = {
            "command": "item.create", "workspace_id": workspace,
            "work_kind": spec["work_kind"], "title": spec["title"],
            "brief_md": spec["brief_md"], "priority": spec["priority"],
            "owner_kind": "user", "owner_ref": owner,
            # ⛔ `provenance_*` is MANDATORY in `item.create` (`work_state.go:243-245`) and says
            #    where the work comes from. Here it is honest to declare it `system`: it is created by the demo
            #    seeder, not by a person. Putting "human" would be lying in the origin record itself.
            "provenance_kind": "system", "provenance_ref": "demo-seed/larkspur",
            # Each criterion needs a unique `criterion_key` and `ordinal`; and at least ONE `required`,
            # or the engine answers 422 `acceptance_incomplete` (`work_state.go:274`).
            "acceptance": [
                {"criterion_key": "c%d" % i, "ordinal": i, "statement": txt, "required": True}
                for i, txt in enumerate(spec["acceptance"], start=1)
            ],
        }
        # ⛔ `?mode=apply` is NOT decoration: work mutations are plan/apply and without `mode` the engine
        #    answers 400 `mode_required` (`work_api.go:359`). It is the same promise that the screen
        #    itself writes — «Every change is planned before it is applied».
        code, response_body = pedir(base, token, tenant, "POST",
                            "/v1/m/sessions/work-items?mode=apply", cuerpo)
        if code not in (200, 201):
            print("ERROR: creating %r -> %s %s" % (spec["title"][:40], code, response_body), file=sys.stderr)
            return 1
        # ⛔ The response is a CommandResult, not the item: the id comes in `result_id` and the version
        #    in `version`. And if it does not come, this is an ERROR, not a silent skip — the first
        #    version of this script did `if cmd and wid:` with `wid=None` and **skipped the
        #    transitions without saying anything**: it seeded five items, all five in `draft`, and the script
        #    said it had gone well. A silent skip is indistinguishable from success.
        wid = response_body.get("result_id")
        version = response_body.get("version")
        if not wid or not version:
            print("ERROR: the response contains no result_id/version: %s" % list(response_body)[:10],
                  file=sys.stderr)
            return 1
        created_rows.append(wid)
        # ⛔ The commands go IN A CHAIN and each one raises the version, so the `If-Match` of the
        #    next one uses the one that the previous returned. Pinning `"v1"` worked for a single
        #    command and broke for two — the second collides with `version_conflict`.
        #    Every command that is NOT `item.create` requires an expected version >= 1
        #    (`work_service.go:1471`), as a strong ETag `"v<N>"` (`work_api.go:558-569`).
        for order in spec["cmds"]:
            body_tr = {"command": order, "work_item_id": wid}
            if order == "item.block":
                body_tr["code"] = spec["code"]
                body_tr["reason"] = spec["reason"]
            code, tr = pedir(base, token, tenant, "POST",
                             "/v1/m/sessions/work-items/%s/transitions?mode=apply" % wid,
                             body_tr, {"If-Match": '"v%d"' % version})
            if code not in (200, 201):
                print("ERROR: %s of %s (v%d) -> %s %s"
                      % (order, wid, version, code, tr), file=sys.stderr)
                return 1
            version = tr.get("version") or (version + 1)
        if item_para_decisiones is None:
            item_para_decisiones = (wid, version)

    # ⛔ The check that turns this into evidence: re-read the list where the console
    #    reads it. If it comes out 0 here, the seeding did not happen however much the POSTs said 201.
    code, listing = pedir(base, token, tenant, "GET", "/v1/m/sessions/work-items?limit=100")
    if code != 200:
        print("ERROR: could not reread the list (%s) %s" % (code, listing), file=sys.stderr)
        return 1
    items = listing.get("items") or []
    if len(items) < len(ITEMS):
        print("ERROR: seeded %d but the list returns %d" % (len(ITEMS), len(items)), file=sys.stderr)
        return 1
    # ⛔ AND THE STATES ARE CHECKED, not just how many there are. The first version of this check
    #    counted rows, and that is why it gave GREEN when all five had stayed in `draft` because the
    #    transitions were skipped in silence. Counting is not looking: the count came out right and the
    #    screen that we were going to photograph was the wrong one.
    states = {}
    for it in items:
        states[it.get("status")] = states.get(it.get("status"), 0) + 1
    expected = {"draft", "ready", "blocked"}
    if not expected.issubset(set(states)):
        print("ERROR: expected states %s but the list contains %s"
              % (sorted(expected), states), file=sys.stderr)
        return 1
    print("work items seeded and RE-READ: %d · states %s" % (len(items), states))

    if item_para_decisiones is None:
        print("ERROR: no work item to attach decisions to", file=sys.stderr)
        return 1
    decision_item, decision_version = item_para_decisiones
    rc = sembrar_decisiones(base, token, tenant, decision_item, decision_version,
                            args.decision_count)
    if rc:
        return rc

    rc = sembrar_catalogo(base, token, tenant)
    if rc:
        return rc
    if args.canonical_estate:
        # A deployment definition needs a real agent subject, and the canonical estate has none:
        # its people, sessions and approvals are the recorded Larkspur ones. The volume
        # seeder creates the agents afterwards, so it fills the deploy surface from those.
        print("canonical estate: no agents, so no deployment definitions; the volume seeder fills them")
    else:
        rc = sembrar_deploy(base, token, tenant)
        if rc:
            return rc
    if args.canonical_estate:
        # A health check needs a real monitoring subject, and the canonical estate has none: its
        # people, sessions and approvals are the recorded Larkspur ones. Inventing agents
        # here would add rows the estate does not have, so /health keeps its honest Unknown rows.
        print("canonical estate: no agents, so no health checks; /health keeps its Unknown rows")
    else:
        rc = sembrar_health(base, token, tenant)
        if rc:
            return rc
    if args.canonical_estate:
        # The demo dataset is the one source of the people, the approval queue and the recorded sessions.
        # Its runs are today's, so the days before them come from here: Usage and Dashboards draw a month.
        rc = sembrar_coste(base, token, tenant, day_micro=LARKSPUR_DAY_MICRO, models=LARKSPUR_MODELS)
        if rc:
            return rc
        rc = sembrar_dashboard(base, token, tenant)
        if rc:
            return rc
    else:
        rc = sembrar_coste(base, token, tenant)
        if rc:
            return rc
        rc = sembrar_consola(base, token, tenant)
        if rc:
            return rc
        rc = sembrar_permisos(base, token, tenant)
        if rc:
            return rc
    rc = sembrar_politica(base, token, tenant)
    if rc:
        return rc
    if args.canonical_estate:
        # The canonical estate is exactly the twenty-three recorded Larkspur runs; the workspace
        # run this seeder would add is one more, and the home and Sessions figures stop matching.
        return 0
    return sembrar_workspace_y_run(base, token, tenant, args.workspace_root)


if __name__ == "__main__":
    sys.exit(main())
