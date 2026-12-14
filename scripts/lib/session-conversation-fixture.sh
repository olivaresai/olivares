# shellcheck shell=bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Shared setup for the two live browser runners. ROOT/DATA belong to the caller;
# seed after its demo login has resolved PORT, TOKEN and TENANT.

prepare_conversation_fixture() {
  # The session's folder lives under the engine's folder home, <data>/workspaces: the engine keeps
  # the rest of its data directory for itself and registers only folders that exist.
  CONVERSATION_FIXTURE_FOLDER="$DATA/workspaces/conversation-fixture"
  export CONVERSATION_FIXTURE_FOLDER
  mkdir -p "$DATA/claude-config" "$DATA/claude-home" "$CONVERSATION_FIXTURE_FOLDER"
  printf 'fixture-dummy-bearer-not-a-secret' >"$DATA/session-token"
  export OLIVARES_SESSION_RUNTIME_CLAUDE_BIN="$ROOT/web/e2e/fixtures/conversation-driver.py"
  # E2E_LIVE_FIXTURE=1: every turn streams over a few seconds and its command asks through the
  # engine's hook, as Claude Code does (the driver's live mode reads a file beside it, so it runs
  # from a copy of its own).
  # E2E_MEMBER_FIXTURE=1: the member's own account of the tool is signed in, as a person's own
  # Claude Code is once they have logged in (the driver answers `auth status` from a file
  # beside it, so it runs from a copy of its own too).
  if [ "${E2E_LIVE_FIXTURE:-}" = 1 ] || [ "${E2E_MEMBER_FIXTURE:-}" = 1 ]; then
    local live="${EXEC_TMP:-$DATA}/live-driver"
    mkdir -p "$live"
    cp "$ROOT/web/e2e/fixtures/conversation-driver.py" "$live/claude"
    chmod 0755 "$live/claude"
    [ "${E2E_LIVE_FIXTURE:-}" != 1 ] || touch "$live/.fixture-live"
    [ "${E2E_MEMBER_FIXTURE:-}" != 1 ] || touch "$live/.fixture-signed-in"
    export OLIVARES_SESSION_RUNTIME_CLAUDE_BIN="$live/claude"
  fi
  export OLIVARES_SESSION_RUNTIME_TOKEN_FILE="$DATA/session-token"
  export OLIVARES_SESSION_RUNTIME_TOKEN_TTL=15m
  export CONVERSATION_FIXTURE=1
}

seed_conversation_fixture() {
  local fixture
  fixture="$(FIXTURE_TOKEN="$TOKEN" FIXTURE_TENANT="$TENANT" \
    FIXTURE_DATA="$DATA" FIXTURE_FOLDER="$CONVERSATION_FIXTURE_FOLDER" \
    FIXTURE_BASE="http://127.0.0.1:$PORT" python3 - <<'PY'
import json
import os
import urllib.error
import urllib.request

base = os.environ["FIXTURE_BASE"]
data = os.environ["FIXTURE_DATA"]
headers = {
    "Authorization": "Bearer " + os.environ["FIXTURE_TOKEN"],
    "X-Olivares-Tenant": os.environ["FIXTURE_TENANT"],
    "Content-Type": "application/json",
}

def post(path, body):
    request = urllib.request.Request(
        base + "/v1/m/sessions/" + path,
        data=json.dumps(body).encode(), headers=headers, method="POST",
    )
    try:
        with urllib.request.urlopen(request, timeout=20) as response:
            return json.load(response)
    except urllib.error.HTTPError as err:
        raise SystemExit(f"seed_conversation_fixture: POST /v1/m/sessions/{path} answered {err.code} {err.read()[:400]!r}")

profile = post("provider-profiles", {
    "driver": "claude",
    "config_home": os.path.join(data, "claude-config"),
    "user_home": os.path.join(data, "claude-home"),
    "display_name": "Fixture Claude",
})
workspace = post("workspaces", {
    "name": "Conversation fixture", "root_path": os.environ["FIXTURE_FOLDER"],
    "mount_mode": "rw", "dlp_mode": "off",
})
run = post("runs", {
    "name": "conversation-fixture", "transport": "stream-json",
    "permission_mode": "default", "isolation": "native",
    "provider_profile_ref": profile["profile_ref"],
    "workspace_ref": workspace["workspace_ref"],
})
if run.get("state") != "running" or not run.get("run_ref") or not run.get("name"):
    raise SystemExit("conversation fixture did not return a named running session")
print(json.dumps({"run_ref": run["run_ref"], "name": run["name"],
                  "folder_ref": workspace.get("resource_id", "")}))
PY
  )"
  E2E_CAPTURE_RUN_REF="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["run_ref"])' <<<"$fixture")"
  E2E_CLI_RUN_NAME="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["name"])' <<<"$fixture")"
  CONVERSATION_FIXTURE_FOLDER_REF="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["folder_ref"])' <<<"$fixture")"
  export E2E_CAPTURE_RUN_REF E2E_CLI_RUN_NAME CONVERSATION_FIXTURE_FOLDER_REF
}

# A member given the fixture's folder, for the member's own journey (member-works.spec.ts). The
# member role is Business's: on a build without it the engine refuses the person, and the spec
# skips itself saying why. The administrator creates the person with a first password, the person
# chooses their own at the first sign-in (until then every other route answers
# password_change_required), and the administrator gives them the folder to work in. The
# password is random for this run and is written only to the caller's environment. The member then
# makes their own account of the tool, signed in through the driver's copy (prepare_conversation_fixture).
seed_member_fixture() {
  [ -n "${CONVERSATION_FIXTURE_FOLDER_REF:-}" ] || {
    echo "seed_member_fixture: the fixture's folder has no resource id" >&2
    return 1
  }
  E2E_MEMBER_EMAIL="member-works@example.com"
  E2E_MEMBER_PASSWORD="$(python3 -c 'import secrets; print("m-" + secrets.token_urlsafe(18))')"
  export E2E_MEMBER_EMAIL E2E_MEMBER_PASSWORD
  FIXTURE_TOKEN="$TOKEN" FIXTURE_TENANT="$TENANT" FIXTURE_BASE="http://127.0.0.1:$PORT" \
    FIXTURE_FOLDER_REF="$CONVERSATION_FIXTURE_FOLDER_REF" python3 - <<'PY'
import json
import os
import secrets
import urllib.error
import urllib.request

base = os.environ["FIXTURE_BASE"]
email = os.environ["E2E_MEMBER_EMAIL"]
chosen = os.environ["E2E_MEMBER_PASSWORD"]
initial = "i-" + secrets.token_urlsafe(18)
admin = {"Authorization": "Bearer " + os.environ["FIXTURE_TOKEN"],
         "X-Olivares-Tenant": os.environ["FIXTURE_TENANT"]}


def call(method, path, body, headers):
    request = urllib.request.Request(
        base + path, data=json.dumps(body).encode(), method=method,
        headers={**headers, "Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(request, timeout=20) as response:
            raw = response.read()
            return json.loads(raw) if raw else None
    except urllib.error.HTTPError as err:
        raise SystemExit(f"seed_member_fixture: {method} {path} answered {err.code} {err.read()[:300]!r}")


created = call("POST", "/v1/users", {"email": email, "password": initial,
                                     "tenant": os.environ["FIXTURE_TENANT"], "role": "member"}, admin)
first = call("POST", "/v1/auth/login", {"email": email, "password": initial}, {})
call("POST", "/v1/account/password", {"current_password": initial, "new_password": chosen},
     {"Authorization": "Bearer " + first["token"]})
# The member's own account of the tool, made by the member as Your accounts makes it: a session
# of theirs runs on it, and nobody else's account is lent to them.
member = call("POST", "/v1/auth/login", {"email": email, "password": chosen}, {})
call("POST", "/v1/m/sessions/provider-accounts/mine", {"driver": "claude"},
     {"Authorization": "Bearer " + member["token"], "X-Olivares-Tenant": os.environ["FIXTURE_TENANT"]})
call("POST", "/v1/m/governance/rbac/grants", {
    "subject_kind": "user", "subject_ref": created["id"], "role": "editor",
    "scope_tree": "folder", "scope_ref": os.environ["FIXTURE_FOLDER_REF"],
}, admin)
PY
}

# A long conversation in the tool's own transcript, for the message navigator's journey
# 600 requests and answers a minute apart from 2026-10-14T08:00Z, one phrase on
# the second line of request 137. New turns are recorded by the driver. Needs the
# session of seed_conversation_fixture, whose provider id the engine learns from the
# fixture driver's init frame.
seed_messages_transcript() {
  local sid="" run
  for _ in $(seq 1 120); do
    run="$(printf 'Authorization: Bearer %s\nX-Olivares-Tenant: %s\n' "$TOKEN" "$TENANT" |
      curl -sf "http://127.0.0.1:$PORT/v1/m/sessions/runs/$E2E_CAPTURE_RUN_REF" -H @-)" || true
    sid="$(python3 -c 'import sys,json;print(json.load(sys.stdin).get("claude_session_id",""))' <<<"$run" 2>/dev/null || true)"
    [ -n "$sid" ] && break
    sleep 0.5
  done
  [ -n "$sid" ] || { echo "seed_messages_transcript: the session reported no provider id" >&2; return 1; }
  # The driver records and echoes new turns, as the tool does. Do not seed a turn
  # before it is sent: opening the session already restores the seeded transcript.
  printf '%s' "$DATA/claude-config/projects/messages-journey/$sid.jsonl" >"$CONVERSATION_FIXTURE_FOLDER/.fixture-echo-user"
  mkdir -p "$DATA/claude-config/projects/messages-journey"
  python3 - "$DATA/claude-config/projects/messages-journey/$sid.jsonl" <<'PY'
import datetime
import json
import sys

t0 = datetime.datetime(2026, 10, 14, 8, 0, 0, tzinfo=datetime.timezone.utc)
stamp = lambda minutes: (t0 + datetime.timedelta(minutes=minutes)).strftime("%Y-%m-%dT%H:%M:%S.000Z")
with open(sys.argv[1], "w") as out:
    for i in range(1, 601):
        text = "migrate the sqlite schema\nthen the needle-137 index" if i == 137 else f"request {i}"
        out.write(json.dumps({"type": "user", "timestamp": stamp(i), "message": {"role": "user", "content": text}}) + "\n")
        out.write(json.dumps({"type": "assistant", "timestamp": stamp(i), "message": {"content": [{"type": "text", "text": f"answer {i}"}]}}) + "\n")
PY
}
