#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# seed-guide-connectors.sh — the three connectors the integration guides name.
#
# The guides for Claude Code, Codex and Grok Build each open on a screenshot of
# Control console > Connectors showing THEIR connector already created. Those three
# names — claude-code-prod, codex-enterprise, grok-demo — exist nowhere in the tree:
# they are prose examples, and `--seed-demo` has never created them. Without this the
# console has no row to photograph and the guides' first hole cannot be filled.
#
# ⛔ WHY THE CLI AND NOT THE CONSOLE API. `PUT /v1/console/connectors` is superadmin +
#    AAL3 gated, so a harness token may or may not carry the step-up; `sources set`
#    writes the same durable roster offline and then the engine is told to reload. The
#    engine itself prints that path — "reload a running engine to apply: POST
#    /v1/console/runtime/reload, or `kill -HUP <pid>` (it also applies at next boot)" —
#    so seeding while it runs is the supported flow, not a trick.
#
# ⛔ AND THE THREE FLAGS ARE NOT DECORATION. `sources set` refuses without --tenant
#    ("a source must name the business tenant its observations belong to") and without
#    --actor/--reason ("a privileged offline operation must record who and why"). It is
#    the same governance the guides document, so the seed obeys it rather than bypassing
#    it. `validate` needs neither, because it writes nothing.
set -euo pipefail

BIN="${1:?usage: seed-guide-connectors.sh <binary> <data-dir> <tenant> [port]}"
DATA="${2:?data dir}"
TENANT="${3:?tenant id}"
PORT="${4:-}"

# kind values verified against the binary (`sources validate`, rc=0 for all three):
# claude runs OUT-OF-PROCESS, so its identity is not decided offline — that is a note,
# not a failure, and it is why its line reads differently from the other two.
# ⛔ `--poll-seconds` IS NOT A DECORATION: IT IS THE DIFFERENCE BETWEEN «Running» AND «Stopped» IN THE PHOTO.
#    Measured: with `poll 0s` the source opens, runs ONCE and ends — the console paints it
#    «Stopped», which is the capture that the planner rejected for the Codex and Grok guides. `otlp_http`
#    alone is NOT enough (checked: the field is applied, `config.otlp_http: - → true`, and the row
#    stayed stopped). A source with an interval stays registered and comes back, which is what the
#    console calls «Running».
#    And I did not invent the value: Grok's own guide documents `interval 60`, and Codex's
#    speaks of the «batch interval». The photo and the text say the same by construction.
seed() {
  local name="$1" kind="$2" poll="$3"; shift 3
  local cfg=()
  for kv in "$@"; do cfg+=(--config "$kv"); done
  echo "==> seeding connector $name ($kind, poll ${poll}s)"
  "$BIN" sources set --name "$name" --kind "$kind" --tenant "$TENANT" \
    --poll-seconds "$poll" \
    --actor docs-captures --reason "seed the connector the $kind integration guide photographs" \
    "${cfg[@]}" --data-dir "$DATA"
}

# ⛔ NO claude SOURCE HERE, AND THE REASON IS MEASURED, NOT STYLISTIC. Seeding one made the
#    engine reject the harness's OWN claude source on reload — "connector identity
#    \"olivares.claude\" is already used by source \"claude-code-prod\" (only one instance per
#    connector identity)" — so the OTLP receiver never came up and /adoption photographed at
#    ZERO for the whole 71-view set. The harness registers exactly one claude source, further
#    down, WITH the OTLP config; it now carries the guide's name so one row serves both.
#    codex and grok collide with nothing: zero rejections for either.
# ⛔ WITH A LIVE OTLP RECEIVER, AND THAT IS THE DIFFERENCE BETWEEN «Running» AND «Stopped» IN THE PHOTO.
#    The first pass seeded them without one and the capture that OPENS the Codex and Grok guides came out
#    with their connectors in «Stopped» — an integration guide whose image says «stopped»
#    conveys the opposite of what it teaches (the planner verdict, 2026-08-31).
#    Three DISTINCT identities (`olivares.codex`, `olivares.grok`, `olivares.claude`) do not
#    collide with each other: what the engine rejects is repeating ONE, which is exactly the mistake I
#    made when seeding a second `claude`. Each receiver takes its own port.
CODEX_OTLP="${OTLP_BASE:-8496}"
seed codex-enterprise codex 60 \
  workspace_id=ws_demo_enterprise \
  otlp_http=true \
  "otlp_http_addr=127.0.0.1:$((CODEX_OTLP + 1))"
seed grok-demo grok 60 \
  config_path=/etc/grok/config.toml \
  requirements_path=/etc/grok/requirements.toml \
  disabled_hooks_path=/etc/grok/disabled-hooks \
  otlp_http=true \
  "otlp_http_addr=127.0.0.1:$((CODEX_OTLP + 2))"

# Apply to the RUNNING engine. Without this the roster is on disk and the console still
# shows the pre-seed state, which is the failure that looks like "the seed did nothing".
# ⛔ THE SIGHUP IS WHAT BRINGS THE RECEIVERS TO LIFE, not a courtesy. The reload endpoint
#    is gated by AAL3 and from here it can answer `step_up_required`; the signal cannot. Without
#    it the connectors stay in the roster but NOT listening, which the console reads as
#    «Stopped» — exactly the photo that the planner rejected.
if [ -n "$PORT" ]; then
  echo "==> reloading the running engine so the console sees them"
  printf 'Authorization: Bearer %s\n' "${OLIVARES_TOKEN:-}" | curl -sf -X POST "http://127.0.0.1:$PORT/v1/console/runtime/reload" \
    -H @- >/dev/null 2>&1 \
    || echo "   (reload endpoint refused; falling back to SIGHUP)" >&2
fi
if [ -n "${OLIVARES_ENGINE_PID:-}" ]; then
  kill -HUP "$OLIVARES_ENGINE_PID" 2>/dev/null || true
  # ⛔ THERE WAS A LOOP HERE THAT COULD NEVER SUCCEED: it waited for «Running» in the output of
  #    `sources ls`, and that table prints NAME/KIND/TENANT/MODE/POLL/ENABLED — there is no status
  #    column. Running/Stopped is a concept of the CONSOLE, not of the CLI. The loop used up its 20 s
  #    on every run and reported nothing: a «no» that was really «I cannot
  #    look». It is replaced by a fixed, honest wait for the engine to finish reloading.
  sleep 3
  echo "   roster reloaded (status is a console concept; the capture is what verifies it)"
fi
