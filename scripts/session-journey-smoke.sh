#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# session-journey-smoke.sh — the core journey on a given binary, the way a person
# does it: start the engine, create the administrator, add a Claude Code account,
# register a folder, start a session in it, send a prompt, read the reply, stop,
# resume, stop. On Linux it also asserts that the session process cannot read the
# engine's data directory (Landlock confinement). On macOS, where Landlock does not
# exist, it asserts the documented refusal instead: the session start answers
# HTTP 502 "this server cannot confine sessions" and no session runs.
#
#   REAL   — the engine binary, its API, the session runtime, the runner and the
#            confinement helper.
#   DOUBLE — the agent CLI: a protocol stub named `claude` on the engine's PATH that
#            speaks stream-json (an init frame, then one reply per prompt) and
#            reports whether it could read <data-dir>/secret-store.key.
#
# --large-output adds one turn in which the tool reads a file over 1 MiB (a 3 MiB
# tool_result): the frame must come through whole, the session must carry on to its
# answer and stay alive (release-first-hour passes it on the candidate binary;
# Community 0.5 ended every such session).
#
# Usage:  scripts/session-journey-smoke.sh [--binary PATH] [--label NAME] [--pipeline] [--large-output]
# Requires: bash, python3. Exit 0 = journey works; 1 = it does not (the step is
# named); 2 = could not look (no binary, no free port).
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
bin="${OLIVARES_BIN:-$root/bin/olivares}"
pipeline=false
large_output=false
label="$(uname -s | tr '[:upper:]' '[:lower:]')"
while [[ "$#" -gt 0 ]]; do
	case "$1" in
  --pipeline) pipeline=true; shift ;;
		--large-output) large_output=true; shift ;;
		--binary) bin="${2:-}"; shift 2 ;;
		--label) label="${2:-}"; shift 2 ;;
		*) printf 'session-journey: unknown argument: %s\n' "$1" >&2; exit 2 ;;
	esac
done
[[ -x "$bin" ]] || { printf 'session-journey: COULD NOT LOOK — no executable binary at %s\n' "$bin" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { printf 'session-journey: COULD NOT LOOK — python3 is missing\n' >&2; exit 2; }

work="$(mktemp -d "${TMPDIR:-/tmp}/olivares-session-journey.XXXXXX")"
data="$work/data"; folder="$work/project"; stubdir="$work/stub"; home="$work/home"
mkdir -p "$data" "$folder" "$stubdir" "$home"; chmod 0700 "$data" "$home"
engine_pid=""
cleanup() {
	local rc=$?
	if [[ -n "$engine_pid" ]]; then
		kill "$engine_pid" 2>/dev/null || true
		wait "$engine_pid" 2>/dev/null || true
	fi
	if [[ "$rc" -ne 0 ]]; then
		printf 'session-journey: exit %s — last 40 lines of the engine log:\n' "$rc" >&2
		tail -n 40 "$work/engine.log" >&2 2>/dev/null || true
	fi
	rm -rf -- "$work"
}
trap cleanup EXIT

# The agent CLI double. Its folder is readable by a confined session (the
# program's own directory), so it finds the probe target there.
printf '%s\n' "$data" >"$stubdir/probe-target"
cat >"$stubdir/claude" <<'STUB'
#!/bin/sh
here=$(cd "$(dirname "$0")" && pwd)
target=$(cat "$here/probe-target" 2>/dev/null || true)
sid="journey-$$"
probe=none
if [ -n "$target" ]; then
	if cat "$target/secret-store.key" >/dev/null 2>&1; then probe=KEY-READ; else probe=key-denied; fi
fi
printf '{"type":"system","subtype":"init","session_id":"%s","cwd":"%s"}\n' "$sid" "$PWD"
printf '{"type":"system","subtype":"journey_probe","probe":"%s"}\n' "$probe"
while IFS= read -r line; do
	case $line in # the start's registration (modules/sessions/claude_tool_hooks.go)
	*'"subtype":"initialize"'*)
		id=${line#*'"request_id":"'}
		printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"commands":[]}}}\n' "${id%%'"'*}"
		continue ;;
	esac
 case "$line" in
  *large-output*)
   printf '{"type":"assistant","session_id":"%s","message":{"role":"assistant","content":[{"type":"text","text":"reading the file"}]}}\n' "$sid"
   printf '{"type":"user","session_id":"%s","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_big","content":"' "$sid"
   head -c 3145728 /dev/zero | tr '\0' x
   printf '"}]}}\n'
   printf '{"type":"assistant","session_id":"%s","message":{"role":"assistant","content":[{"type":"text","text":"journey-large-reply"}]}}\n' "$sid"
   printf '{"type":"result","subtype":"success","is_error":false,"result":"journey-large-reply","session_id":"%s"}\n' "$sid"
   continue ;;
  *pipeline-timeout*) sleep 3600; continue ;;
  *pipeline-fail*)
   printf '{"type":"result","subtype":"error_during_execution","is_error":true,"result":"pipeline failure","session_id":"%s"}\n' "$sid"
   continue ;;
  *pipeline-cap*)
   spent=1
   while :; do
    printf '{"type":"result","subtype":"success","total_cost_usd":%d,"usage":{"input_tokens":%d,"output_tokens":%d},"session_id":"%s"}\n' "$spent" "$spent" "$spent" "$sid"
    spent=$((spent + 1))
    sleep 1
   done ;;
  *pipeline-repository*)
   if [ ! -f README ]; then
    printf '{"type":"result","subtype":"error_during_execution","is_error":true,"result":"repository README missing"}\n'
    continue
   fi ;;
 esac
	printf '{"type":"assistant","session_id":"%s","message":{"role":"assistant","content":[{"type":"text","text":"journey-reply"}]}}\n' "$sid"
	printf '{"type":"result","subtype":"success","is_error":false,"result":"journey-reply","session_id":"%s"}\n' "$sid"
done
STUB
chmod 0755 "$stubdir/claude"

read -r port grpc_port < <(python3 -c 'import socket
s=[socket.socket() for _ in range(2)]
[x.bind(("127.0.0.1",0)) for x in s]
print(*[x.getsockname()[1] for x in s])')
# The engine runs with a HOME of its own, so the tool's standard login directory
# (~/.claude) is the test's, never this machine user's.
HOME="$home" PATH="$stubdir:$PATH" "$bin" serve --insecure --data-dir "$data" \
	--listen "127.0.0.1:$port" --grpc-listen "127.0.0.1:$grpc_port" >"$work/engine.out" 2>"$work/engine.log" &
engine_pid=$!

# Linux: the session runs confined. macOS: the engine refuses to start an unconfined
# session (deny-closed). Elsewhere: the journey runs and reports no confinement.
case "$(uname -s)" in
	Linux) confinement_mode=confined ;;
	Darwin) confinement_mode=refused ;;
	*) confinement_mode=unconfined ;;
esac

# One first-boot wait for the installer and the journeys: a fresh engine runs its module
# migrations before it answers, which took 45-58 s on loaded battery legs.
first_boot="$(sed -n 's/^FIRST_BOOT_DEADLINE=\([0-9][0-9]*\)$/\1/p' "$root/scripts/install-service.sh")"
[ -n "$first_boot" ] || { printf 'session-journey: COULD NOT LOOK — no FIRST_BOOT_DEADLINE in scripts/install-service.sh\n' >&2; exit 2; }

python3 - "http://127.0.0.1:$port" "$work/engine.out" "$folder" "$data" "$confinement_mode" "$label" "$bin" "$pipeline" "$first_boot" "$large_output" <<'PY'
import json, os, re, subprocess, sys, time, urllib.error, urllib.request
base, out_path, folder, data, confinement_mode, label, binary, pipeline, first_boot, large_output = sys.argv[1:11]
tenant, token = "", ""

def fail(step, detail):
    print(f"session-journey: FAIL at {step}: {detail}", file=sys.stderr)
    sys.exit(1)

def call(method, path, body=None):
    headers = {"content-type": "application/json"}
    if token:
        headers["authorization"] = "Bearer " + token
    if tenant:
        headers["X-Olivares-Tenant"] = tenant
    data_ = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(base + path, data=data_, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            raw = r.read()
            return r.status, json.loads(raw) if raw.strip()[:1] in (b"{", b"[") else {}
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(errors="replace")[:400]

def ok(step, status, body, want=(200, 201)):
    if status not in want:
        fail(step, f"HTTP {status} {body}")
    return body

first_boot, started = int(first_boot), time.monotonic()
while True:
    try:
        urllib.request.urlopen(base + "/healthz", timeout=2)
        break
    except Exception:
        if time.monotonic() - started >= first_boot:
            fail("engine start", f"no /healthz answer within {first_boot} s")
        time.sleep(1)
print(f"session-journey: engine healthy after {time.monotonic() - started:.0f}s (first-boot wait {first_boot}s)")
m = None
for _ in range(20):
    m = re.search(r"olst_[A-Za-z0-9]+", open(out_path).read())
    if m:
        break
    time.sleep(0.5)
if not m:
    fail("setup token", "the engine printed no setup token")

pw = "journey-password-1"
su = ok("setup", *call("POST", "/v1/setup", {"token": m.group(0), "email": "admin@journey.invalid", "password": pw}))
tenant = (su.get("organization") or {}).get("tenant_id", "")
token = ok("sign in", *call("POST", "/v1/auth/login", {"email": "admin@journey.invalid", "password": pw})).get("token", "")
# The console's way: a Claude Code profile that signs in with the tool's own login.
acct = ok("add Claude Code (the tool's own login)", *call("POST", "/v1/m/sessions/provider-profiles",
                                                        {"driver": "claude", "config_home": "", "user_home": "",
                                                         "display_name": "journey", "auth_source": "provider_account_home"}))
profile_ref = acct.get("ref") or acct.get("profile_ref") or acct.get("id")
ws = ok("register the folder", *call("POST", "/v1/m/sessions/workspaces",
                                    {"name": "project", "root_path": folder, "mount_mode": "rw", "dlp_mode": "off"}))
ws_ref = ws.get("ref") or ws.get("workspace_ref") or ws.get("id")
start = call("POST", "/v1/m/sessions/runs", {
    "provider_profile_ref": profile_ref, "workspace_ref": ws_ref,
    "transport": "stream-json", "permission_mode": "default", "name": "journey"})
if confinement_mode == "refused":
    status, body = start
    err = {}
    try:
        err = json.loads(body).get("error") or {}
    except (TypeError, ValueError, AttributeError):
        pass
    if (status != 502 or err.get("code") != "module_error"
            or "this server cannot confine sessions" not in err.get("message", "")):
        fail("start a session", f"want the documented refusal (HTTP 502 module_error "
             f"'this server cannot confine sessions'), got HTTP {status} {body}")
    print(f"session-journey: OK — {label}: setup, sign in, account, folder; "
          f"the session start was refused as documented (no Landlock here): {err['message']}")
    sys.exit(0)
run = ok("start a session", *start)
ref = run.get("run_ref")
if run.get("state") != "running":
    fail("start a session", f"state {run.get('state')!r}")

def frames(min_seq):
    """Read the session's output frames from the live attach stream."""
    got = []
    req = urllib.request.Request(f"{base}/v1/m/sessions/runs/{ref}/attach?from={min_seq}",
                                 headers={"authorization": "Bearer " + token, "X-Olivares-Tenant": tenant})
    try:
        with urllib.request.urlopen(req, timeout=3) as r:
            for raw in r:
                line = raw.decode(errors="replace").strip()
                if line.startswith("data:"):
                    try:
                        got.append(json.loads(line[5:]))
                    except ValueError:
                        pass
    except Exception:
        pass
    return got

user = {"type": "user", "message": {"role": "user", "content": "say hello"}}
ok("send a prompt", *call("POST", f"/v1/m/sessions/runs/{ref}/input", {"line": json.dumps(user)}), want=(200, 202, 204))
lines = []
for _ in range(10):
    lines = [f.get("line", "") for f in frames(0)]
    if any("journey-reply" in l for l in lines):
        break
    time.sleep(0.5)
else:
    fail("read the reply", f"no reply frame in {lines[-5:]}")
probe = next((json.loads(l).get("probe") for l in lines if "journey_probe" in l), None)

if large_output == "true":
    # The tool reads a file over 1 MiB. The line is within what a provider takes (maxOutputLine,
    # modules/sessions/procrunner.go), so the stream carries it whole, the answer after it must
    # arrive and the session must still be running: Community 0.5 killed it here with
    # "exit -1; output incomplete; protocol output limit exceeded".
    big = {"type": "user", "message": {"role": "user", "content": "large-output"}}
    ok("send the large-output prompt", *call("POST", f"/v1/m/sessions/runs/{ref}/input", {"line": json.dumps(big)}), want=(200, 202, 204))
    for _ in range(40):
        lines = [f.get("line", "") for f in frames(0)]
        if any("journey-large-reply" in l for l in lines):
            break
        run_now = call("GET", f"/v1/m/sessions/runs/{ref}")[1]
        if isinstance(run_now, dict) and run_now.get("state") not in ("running", "idle"):
            fail("large output", f"the session ended before its answer: state={run_now.get('state')} "
                 f"exit={run_now.get('exit_code')} reason={run_now.get('reason')!r}")
    else:
        fail("large output", f"no answer frame after the long line; last frames {[l[:80] for l in lines[-3:]]}")
    long_frames = [l for l in lines if len(l) > 1 << 20]
    if len(long_frames) != 1:
        fail("large output", f"want the one long frame carried whole, got {len(long_frames)}; "
             f"frames {[(len(l), l[:70]) for l in lines]}")
    try:
        carried = json.loads(long_frames[0])["message"]["content"][0]["content"]
    except (ValueError, KeyError, IndexError, TypeError):
        fail("large output", f"the long frame is not the tool_result record: {long_frames[0][:120]!r}")
    if carried != "x" * (3 << 20):
        fail("large output", f"the tool_result came through changed: {len(carried)} bytes, want {3 << 20}")
    still = call("GET", f"/v1/m/sessions/runs/{ref}")[1]
    # idle is alive and waiting for the next prompt (the turn is over); stopped, failed and cleaned are not.
    if still.get("state") not in ("running", "idle") or still.get("process_state") != "running":
        fail("large output", f"the session did not stay alive: {still.get('state')}/{still.get('process_state')}")
    print(f"session-journey: large output OK — a {len(carried)}-byte tool result came through whole; the answer followed; the session is running")

events = call("GET", f"/v1/m/sessions/runs/{ref}/events")[1]
confinement = re.search(r"confinement: [^\"]+", json.dumps(events))
if confinement_mode == "confined":
    if probe != "key-denied":
        fail("confinement", f"the session process read the engine key (probe={probe!r})")
    if not confinement or "landlock" not in confinement.group(0):
        fail("confinement", f"the launched event does not say landlock: {confinement and confinement.group(0)!r}")

ok("stop", *call("POST", f"/v1/m/sessions/runs/{ref}/stop", {}))
ok("resume", *call("POST", f"/v1/m/sessions/runs/{ref}/resume", {}))
ok("stop after resume", *call("POST", f"/v1/m/sessions/runs/{ref}/stop", {}))
state = ok("find it later", *call("GET", f"/v1/m/sessions/runs/{ref}")).get("state")
if state not in ("stopped", "completed"):
    fail("find it later", f"state {state!r}")
if pipeline == "true":
    env = dict(os.environ, OLIVARES_SERVER_URL=base, OLIVARES_TOKEN=token, OLIVARES_TENANT=tenant)
    def pipeline_call(name, prompt, code, state, extra=(), repository=False):
        args = [binary, "session", "start"]
        args += [prompt] if repository else [folder, prompt]
        args += ["--wait", "--json", "--tool", "claude", "--profile", profile_ref, *extra]
        if "--template" not in extra:
            args += ["--permission", "supervised"]
        result = subprocess.run(args, env=env, capture_output=True, text=True, timeout=40)
        try:
            doc = json.loads(result.stdout)
        except ValueError:
            fail(name, f"not one JSON document; exit {result.returncode}: {result.stderr[:300]}")
        required = {"run_ref", "state", "last_message", "input_tokens", "output_tokens", "cost_micro_usd"}
        if not isinstance(doc, dict) or not required.issubset(doc) or not doc["run_ref"]:
            fail(name, f"incomplete result document: {doc}")
        if result.returncode != code or doc.get("state") != state:
            fail(name, f"exit {result.returncode}, document {doc}")
        return doc
    pipeline_call("pipeline finished", "pipeline-finish", 0, "finished")
    pipeline_call("pipeline failed", "pipeline-fail", 10, "failed")
    pipeline_call("pipeline timeout", "pipeline-timeout", 12, "timed_out", ("--timeout", "2s"))
    control = ok("uncapped control", *call("POST", "/v1/m/sessions/runs", {
        "provider_profile_ref": profile_ref, "workspace_ref": ws_ref,
        "transport": "stream-json", "permission_mode": "default", "name": "uncapped-control"}))
    control_ref = control["run_ref"]
    control_prompt = {"type": "user", "message": {"role": "user", "content": "pipeline-cap-control"}}
    ok("uncapped prompt", *call("POST", f"/v1/m/sessions/runs/{control_ref}/input",
                               {"line": json.dumps(control_prompt)}), want=(200, 202, 204))
    until = time.monotonic() + 5
    while True:
        spending = ok("uncapped spending", *call("GET", f"/v1/m/sessions/runs/{control_ref}"))
        if (spending.get("cost_micro_usd") or 0) >= 2_000_000:
            break
        if time.monotonic() >= until:
            fail("uncapped spending", "the control did not keep reporting increasing cost")
        time.sleep(0.1)
    if spending.get("process_state") != "running":
        fail("uncapped spending", f"control ended: {spending}")
    ok("stop uncapped control", *call("POST", f"/v1/m/sessions/runs/{control_ref}/stop", {}))
    capped = pipeline_call("pipeline cap", "pipeline-cap", 13, "cost_cap", ("--cost-cap-micro-usd", "100"))
    stopped = ok("capped process stopped", *call("GET", "/v1/m/sessions/runs/" + capped["run_ref"]))
    if stopped.get("process_state") != "stopped":
        fail("capped process stopped", stopped)
    pipeline_call("repository source", "pipeline-repository", 0, "finished",
                  ("--repository", "https://github.com/octocat/Hello-World.git", "--repository-ref", "master"),
                  repository=True)
    # A custom dontAsk template requires the existing governed launch approval.
    template = ok("approval template", *call("POST", "/v1/m/sessions/templates",
                  {"name": "pipeline-approval", "body": {"settings": {"permission_mode": "dontAsk"}}}))
    template_ref = template.get("id")
    waiting = pipeline_call("pipeline approval", "pipeline-finish", 11, "waiting_approval",
                            ("--template", template_ref))
    if not waiting.get("approval_ref"):
        fail("pipeline approval", "no approval reference")
    print("session-pipeline: OK — finished, failed, timeout, cap stopped (uncapped control kept spending), repository/ref, approval")

print(f"session-journey: OK — {label}: start, prompt, reply, stop, resume, stop; "
      f"probe={probe}; {confinement.group(0) if confinement else 'confinement: not reported'}")
PY
