#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""The journeys the installed-confinement gate walks on a freshly installed engine, as root on the server itself.

Each step is a person's ordinary use, through the engine's own API and CLI, and checks its result, so a refusal that
stops a journey fails here even when it logs no denial:
  setup      first start: a setup token from `olivares first-boot --new-token`, POST /v1/setup, sign-in
  folders    a plain folder, a Git repository and a folder holding a skills pack, labeled as the docs say, registered
  provider   an organization provider on the model double (Anthropic and OpenAI-compatible) and each tool's profile
  tools      Claude Code, OpenCode, Qwen Code, GLM Agent and Codex (OLV_GATE_TOOLS) installed by the engine's installer, with
             their version probe
  session_plain  one Claude Code session in the plain folder (the previous release's walk of an upgrade)
  sessions   Claude Code in the plain folder and in the repository, and OpenCode in the plain folder, each running a
             command and writing a file through the model double's script
  tool_starts  each installed tool starts a session and runs a command whose output must reach it (repeated with
             dontaudit rules off)
  terminal   a terminal command in the plain folder
  person_retire  a person (role editor) signs in, opens a terminal, which makes their home under the accounts root, and
             is removed: the retirement must delete that home within four minutes
  skills     a skills pack imported from the registered folder
  backup     `olivares dr backup`
  reload     the engine's reload (SIGHUP)
The model double (scripts/speed/model-double.py) answers GATE-RUN and GATE-WRITE with one tool call (Anthropic
Messages, OpenAI chat completions, and the Responses API Codex speaks). State goes to
OLV_GATE_STATE (JSON). Usage: walk.py STEP...; OLV_DOUBLE=http://host:port is the double as the server reaches it.
A paid edition's walk imports this module and adds its own steps (department, member, default access).
"""
import base64
import io
import json
import os
import re
import ssl
import subprocess
import sys
import time
import urllib.error
import urllib.request
import uuid
import zipfile

BASE = os.environ.get("OLV_URL", "https://127.0.0.1:8443")
STATE = os.environ.get("OLV_GATE_STATE", "/root/gate-state.json")
DOUBLE = os.environ.get("OLV_DOUBLE", "")
CTX = ssl.create_default_context()
CTX.check_hostname = False
CTX.verify_mode = ssl.CERT_NONE  # the engine's own self-signed certificate on loopback
st = json.load(open(STATE)) if os.path.exists(STATE) else {}
SELINUX = subprocess.run(["sh", "-c", "command -v getenforce >/dev/null && [ \"$(getenforce)\" = Enforcing ]"]).returncode == 0


class Failed(SystemExit):
    pass


def save():
    with open(STATE, "w") as f:
        json.dump(st, f, indent=1)


def api(method, path, body=None, token=None, tenant=None, ok=(200, 201, 202, 204), headers=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if tenant:
        req.add_header("X-Olivares-Tenant", tenant)
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req, context=CTX, timeout=180) as r:
            code, raw = r.status, r.read()
    except urllib.error.HTTPError as e:
        code, raw = e.code, e.read()
    try:
        out = json.loads(raw) if raw else None
    except ValueError:
        out = raw.decode(errors="replace")
    if ok and code not in ok:
        raise Failed(f"{method} {path} -> {code} {str(out)[:600]}")
    return code, out


def sh(cmd, check=True):
    p = subprocess.run(cmd, shell=True, text=True, capture_output=True, stdin=subprocess.DEVNULL)
    if check and p.returncode:
        raise Failed(f"{cmd}: rc {p.returncode} {p.stdout[-400:]} {p.stderr[-400:]}")
    return p.stdout


def tenant():
    g = st["whoami"]["grants"][0]
    return g.get("tenant") or g.get("tenant_id")


def A(method, path, body=None, ok=(200, 201, 202, 204), who="admin", headers=None):
    return api(method, path, body, token=st[who + "_token"], tenant=tenant(), ok=ok, headers=headers)


def wait_ready():
    for _ in range(90):
        try:
            if api("GET", "/readyz", ok=None)[0] == 200:
                return
        except OSError:
            pass
        time.sleep(2)
    raise Failed("the engine is not ready")


def step_setup():
    wait_ready()
    out = sh("olivares first-boot --new-token --data-dir /var/lib/olivares 2>&1")
    token = re.search(r"\bolst_[A-Z2-7]+\b", out).group(0)
    st["admin_pw"] = st.get("admin_pw") or uuid.uuid4().hex
    api("POST", "/v1/setup", {"token": token, "email": "admin@gate.test", "password": st["admin_pw"],
                              "organization": "Gate", "display_name": "Ada Admin", "backup_key_saved": True})
    _, out = api("POST", "/v1/auth/login", {"email": "admin@gate.test", "password": st["admin_pw"]})
    st["admin_token"] = out["token"]
    st["whoami"] = api("GET", "/v1/auth/whoami", token=st["admin_token"])[1]


FOLDERS = ("w-plain", "w-git", "w-skills")


def step_folders():
    sh("""set -e
for f in /srv/w-plain /srv/w-git /srv/w-skills; do mkdir -p $f; done
cd /srv/w-git && { [ -d .git ] || { git init -q -b main && git -c user.name=gate -c user.email=gate@gate.test commit -q --allow-empty -m init; }; }
mkdir -p /srv/w-skills/pack/gate-skill
printf -- '---\\nname: gate-skill\\ndescription: a gate skill\\n---\\nSay hello.\\n' > /srv/w-skills/pack/gate-skill/SKILL.md
chown -R olivares:olivares /srv/w-plain /srv/w-git /srv/w-skills""")
    if SELINUX:  # the documented labeling of a folder outside the data directory
        sh("""for f in w-plain w-git w-skills; do semanage fcontext -l -C | grep -qF "/srv/$f(" || semanage fcontext -a -t olivares_workspace_t "/srv/$f(/.*)?"; done
restorecon -RF /srv/w-plain /srv/w-git /srv/w-skills""")
    st["folders"] = {}
    for name in FOLDERS:
        st["folders"][name] = A("POST", "/v1/m/sessions/workspaces", {"root_path": "/srv/" + name, "name": name})[1]


# A plan asks the tool's publisher for its current release, so this step depends on the network outside the guest. A
# hosted runner's resolver sometimes answers api.github.com with a loopback address, and a resolver keeps an answer for
# about a minute: longer than the engine's own retries. So a `transport` refusal is asked again after that time. Any
# other refusal, and the last one, fails the walk as it came.
PUBLISHER_TRIES, PUBLISHER_PAUSE = 4, 75


def tool_plan(driver):
    for tries_left in reversed(range(PUBLISHER_TRIES)):
        code, plan = A("POST", "/v1/m/agenttools/plans", {"driver": driver, "version": "stable"}, ok=None)
        if code in (200, 201, 202):
            return plan
        said = f"POST /v1/m/agenttools/plans -> {code} {str(plan)[:600]}"
        error = plan.get("error") if isinstance(plan, dict) else None
        if not tries_left or code != 502 or not isinstance(error, dict) or error.get("code") != "transport":
            raise Failed(said)
        print(f"{said}; asked again in {PUBLISHER_PAUSE} s", flush=True)
        time.sleep(PUBLISHER_PAUSE)


def install_tool(driver):
    plan = tool_plan(driver)
    _, job = A("POST", "/v1/m/agenttools/installs", {"plan_digest": plan["digest"], "request_id": str(uuid.uuid4())})
    jid = job.get("id") or job.get("job_id")
    j = {}
    for _ in range(180):
        _, j = A("GET", "/v1/m/agenttools/jobs/" + jid)
        if j.get("state") in ("succeeded", "completed", "done", "failed", "error"):
            break
        time.sleep(5)
    st.setdefault("tools", {})[driver] = j.get("state")
    if j.get("state") not in ("succeeded", "completed", "done"):
        raise Failed(f"install {driver}: {j.get('state')}: {(j.get('error') or '')} ... {str(j.get('progress') or '')[-700:]}")


TOOLS = os.environ.get("OLV_GATE_TOOLS", "claude opencode qwen-code glm-agent codex").split()


def step_tools():
    for driver in TOOLS:
        install_tool(driver)


def add_provider(body):
    """An organization's provider where the edition shares providers (Engineer and above), else the person's own."""
    code, out = A("POST", "/v1/m/sessions/providers", dict(body, organization=True), ok=None)
    if code == 403 and isinstance(out, dict) and (out.get("error") or {}).get("code") == "edition_required":
        code, out = A("POST", "/v1/m/sessions/providers", body, ok=None)
    if code not in (200, 201):
        raise Failed(f"POST /v1/m/sessions/providers -> {code} {str(out)[:600]}")
    return out


def step_provider():
    if not DOUBLE:
        raise Failed("OLV_DOUBLE names no model double")
    st["provider"] = add_provider({
        "kind": "anthropic", "display_name": "Gate double (Anthropic)", "api_key": "sk-ant-gate-" + uuid.uuid4().hex,
        "base_url": DOUBLE, "default_model": "double-large"})
    st["oc_provider"] = add_provider({
        "kind": "openai_compatible", "display_name": "Gate double (OpenAI)", "api_key": "sk-gate-" + uuid.uuid4().hex,
        "base_url": DOUBLE + "/v1", "default_model": "double-large"})
    st["profiles"] = {}
    for driver in TOOLS:
        st["profiles"][driver] = A("POST", "/v1/m/sessions/provider-profiles/resolve", {"driver": driver})[1]


def profile_ref(driver):
    p = st["profiles"][driver]
    return (p.get("profile") or {}).get("profile_ref") or p.get("profile_ref")


def run_session(folder, text, key, driver="claude", who="admin", mode="bypassPermissions", template=None):
    body = {"workspace_ref": st["folders"][folder]["workspace_ref"], "provider_profile_ref": profile_ref(driver)}
    if mode:
        body["permission_mode"] = mode
    if driver == "codex":  # Codex on a bound provider asks for a model: the double's
        body["model"] = "double-large"
    if driver == "glm-agent":  # GLM Agent offers only its own models; the double answers any name
        body["model"] = "glm-5.3"
    if template:
        body["template_id"] = template
    code, run = A("POST", "/v1/m/sessions/runs", body, who=who, ok=None)
    if code >= 300:
        raise Failed(f"{key}: the session did not start: {code} {str(run)[:600]}")
    ref = run.get("ref") or run.get("run_ref")
    A("POST", f"/v1/m/sessions/runs/{ref}/input", {"text": text}, who=who)
    turn = {}
    for _ in range(80):
        _, r = A("GET", f"/v1/m/sessions/runs/{ref}", who=who)
        turn = r.get("last_turn") or {}
        if turn.get("state") in ("completed", "failed", "error"):
            break
        time.sleep(3)
    A("POST", f"/v1/m/sessions/runs/{ref}/stop", {}, who=who, ok=None)
    st.setdefault("sessions", {})[key] = turn.get("state")
    if turn.get("state") != "completed":
        raise Failed(f"{key}: the turn ended {turn.get('state')}")


def expect_file(path, what):
    if not os.path.exists(path):
        raise Failed(f"{what}: {path} was not written")


def step_sessions():
    run_session("w-plain", "GATE-RUN: echo hello > made-by-bash.txt; git --version; ls -la ~; cat ~/.bash_profile 2>/dev/null; true",
                "claude-plain")
    expect_file("/srv/w-plain/made-by-bash.txt", "Claude Code's Bash in a plain folder")
    run_session("w-plain", "GATE-WRITE notes.md: written by the Write tool", "claude-write")
    expect_file("/srv/w-plain/notes.md", "Claude Code's Write tool")
    run_session("w-git", "GATE-RUN: git status --short; echo x > f.txt; git add f.txt; "
                "git -c user.email=a@b -c user.name=a commit -qm f; git log --oneline | head -2", "claude-git")
    # The walk reads as root a repository the service account owns: git asks for the exception.
    git = "git -c safe.directory=/srv/w-git -C /srv/w-git"
    if "f" not in sh(f"{git} log --format=%s -1", check=False):
        raise Failed("claude-git: the commit was not made; " + sh(f"{git} status --short 2>&1 | head -5", check=False))
    run_session("w-plain", "GATE-RUN: echo oc > made-by-opencode.txt", "opencode-plain", driver="opencode")
    expect_file("/srv/w-plain/made-by-opencode.txt", "OpenCode's bash in a plain folder")


def step_session_plain():
    """One Claude Code session in the plain folder: what a previous release, before the fixes the walk checks, can do."""
    run_session("w-plain", "GATE-RUN: echo before > made-before-upgrade.txt; ls -la ~; true", "claude-plain-before")
    expect_file("/srv/w-plain/made-before-upgrade.txt", "Claude Code's Bash in a plain folder on the previous release")


def step_tool_starts():
    """Each installed tool starts a session and runs one command: the rows the gate repeats with dontaudit rules off."""
    failed = []
    for driver in sorted(st.get("tools", {})):
        try:
            if os.path.exists(f"/srv/w-plain/started-{driver}.txt"):  # a repeated start must write it again
                os.remove(f"/srv/w-plain/started-{driver}.txt")
            mark = f"gate-out-{driver}-{uuid.uuid4().hex[:8]}"
            run_session("w-plain", f"GATE-RUN: echo {driver} > started-{driver}.txt; echo {mark}", f"start-{driver}",
                        driver=driver)
            expect_file(f"/srv/w-plain/started-{driver}.txt", f"{driver} starting a session")
            with urllib.request.urlopen(DOUBLE + "/gate/results", timeout=10) as r:
                if not any(mark in x for x in json.load(r)["results"]):
                    raise Failed(f"start-{driver}: the command ran but its output never reached the tool")
            print(f"start-{driver}: started", flush=True)
        except Failed as e:  # every tool's start is tried: one refusal must not hide another's
            print(e, flush=True)
            failed.append(driver)
    if failed:
        raise Failed("the starts of " + ", ".join(failed) + " failed")


def step_qwen_search():
    """Qwen Code's search finds a word in the session folder. Where SELinux enforces it searches with the engine's
    pinned ripgrep: the policy refuses the rg its package bundles, and every refused search was logged."""
    if "qwen-code" not in st.get("tools", {}):
        raise Failed("qwen-search: Qwen Code is not installed")
    word = f"olv-needle-{uuid.uuid4().hex[:8]}"
    with open("/srv/w-plain/gate-needle.txt", "w", encoding="utf-8") as f:
        f.write(word + "\n")
    run_session("w-plain", f"GATE-GREP: {word}", "qwen-search", driver="qwen-code")
    with urllib.request.urlopen(DOUBLE + "/gate/results", timeout=10) as r:
        if not any("gate-needle.txt" in x for x in json.load(r)["results"]):
            raise Failed("qwen-search: Qwen Code's search did not find the word in gate-needle.txt")
    print("qwen-search: found", flush=True)


def step_terminal():
    ref = st["folders"]["w-plain"]["workspace_ref"]
    _, t = A("POST", f"/v1/m/sessions/workspaces/{ref}/terminals", {"cols": 120, "rows": 30})
    tid = t.get("terminal") or t.get("id")
    A("POST", f"/v1/m/sessions/workspaces/{ref}/terminals/{tid}/input",
      {"data": "(echo term-ok; df -h . | tail -1; ls -la ~) > term.out 2>&1; exit\r"})
    for _ in range(20):
        if os.path.exists("/srv/w-plain/term.out") and "term-ok" in open("/srv/w-plain/term.out").read():
            return
        time.sleep(1)
    raise Failed("terminal: the command did not run")


def step_person_retire():
    email, pw = "rita@gate.test", uuid.uuid4().hex
    _, user = A("POST", "/v1/users", {"email": email, "password": pw, "display_name": "Rita Removed", "role": "editor",
                                      "tenant": tenant()})
    uid = user.get("id") or user.get("user_id")
    _, out = api("POST", "/v1/auth/login", {"email": email, "password": pw})
    new = uuid.uuid4().hex
    api("POST", "/v1/account/password", {"current_password": pw, "new_password": new}, token=out["token"])
    st["rita_token"] = api("POST", "/v1/auth/login", {"email": email, "password": new})[1]["token"]
    ref = st["folders"]["w-plain"]["workspace_ref"]
    _, t = A("POST", f"/v1/m/sessions/workspaces/{ref}/terminals", {"cols": 120, "rows": 30}, who="rita")
    tid = t.get("terminal") or t.get("id")
    A("POST", f"/v1/m/sessions/workspaces/{ref}/terminals/{tid}/input",
      {"data": "echo rita > ~/rita.txt; exit\r"}, who="rita")
    person = f"/var/lib/olivares/accounts/.persons/{tenant()}/{uid}"
    for _ in range(20):
        if os.path.exists(person + "/home/rita.txt"):
            break
        time.sleep(1)
    else:
        raise Failed(f"person_retire: the terminal wrote nothing in {person}/home")
    A("DELETE", f"/v1/members/{uid}")
    for _ in range(240):
        if not os.path.exists(person + "/home"):
            return
        time.sleep(1)
    log = sh("journalctl -u olivares --since -5min --no-pager | grep -i retire | tail -3", check=False)
    raise Failed(f"person_retire: {person}/home is still there 240 s after the removal; {log}")


def step_skills():
    f = st["folders"]["w-skills"]
    code, out = A("POST", "/v1/m/skills/packs", {"name": "gate-pack", "source": {
        "kind": "workspace", "workspace_ref": f["workspace_ref"], "directory": "pack"}}, ok=None,
        headers={"Idempotency-Key": str(uuid.uuid4())})
    if code == 403 and isinstance(out, dict) and (out.get("error") or {}).get("code") == "edition_required" and not st.get("licensed"):
        return
    if code not in (200, 201):
        raise Failed(f"skills import {code} {str(out)[:400]}")


def step_backup():
    fd = os.open("/root/gate-token", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    os.write(fd, st["admin_token"].encode())
    os.close(fd)
    sh(f"""set -e
umask 077; mkdir -p /var/backups/olivares-gate
[ -s /root/gate-dr-pass ] || head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \\n' > /root/gate-dr-pass
olivares dr backup --server {BASE} --insecure --out /var/backups/olivares-gate/gate.drbundle --passphrase-file /root/gate-dr-pass --token-file /root/gate-token --data-dir /var/lib/olivares""")
    expect_file("/var/backups/olivares-gate/gate.drbundle", "the backup")


def step_documents():
    """Attach a CSV and a PDF to a session run via /v1/m/sessions/runs/{ref}/attachments and convert via CLI."""
    if SELINUX:
        label = sh("ls -Z /usr/lib/olivares/markitdown/bin/python3.12", check=True)
        if ":olivares_documents_exec_t:" not in label:
            raise Failed(f"documents: unexpected SELinux label on converter python: {label.strip()}")
    _, mods = A("GET", "/v1/console/modules")
    doc_mod = next((m for m in mods.get("modules", []) if m.get("name") == "documents"), None)
    if (
        not doc_mod
        or not doc_mod.get("selected")
        or not doc_mod.get("running")
        or doc_mod.get("unavailable_reason")
        or doc_mod.get("unavailable_code")
    ):
        raise Failed(f"documents: expected documents module selected and running, got {doc_mod}")
    _, sinfo = api("GET", "/v1/server-info")
    if sinfo.get("document_conversion_unavailable") or sinfo.get("document_conversion_unavailable_code"):
        raise Failed(f"documents: /v1/server-info reports document conversion unavailable: {sinfo}")
    if "folders" not in st or "w-plain" not in st["folders"]:
        step_folders()
    wref = st["folders"]["w-plain"]["workspace_ref"]
    if st.get("profiles", {}).get("claude"):
        pref = profile_ref("claude")
    else:
        add_provider({
            "kind": "anthropic",
            "display_name": "Doc Gate (Anthropic)",
            "api_key": "sk-ant-docgate-" + uuid.uuid4().hex,
            "base_url": DOUBLE or "https://api.anthropic.com",
            "default_model": "claude-sonnet-4-5",
        })
        _, prof = A("POST", "/v1/m/sessions/provider-profiles/resolve", {"driver": "claude"})
        pref = (prof.get("profile") or prof).get("profile_ref")
        st.setdefault("profiles", {})["claude"] = prof

    def build_zip(members):
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_DEFLATED) as zf:
            for name, body in members:
                zf.writestr(name, body)
        return buf.getvalue()

    def build_docx():
        return build_zip([
            ("[Content_Types].xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
             '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
             '<Default Extension="xml" ContentType="application/xml"/>'
             '<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
             '</Types>'),
            ("_rels/.rels",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
             '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>'
             '</Relationships>'),
            ("word/document.xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
             '<w:body><w:p><w:r><w:t>Gate DOCX Paragraph 42</w:t></w:r></w:p></w:body>'
             '</w:document>'),
        ])

    def build_xlsx():
        return build_zip([
            ("[Content_Types].xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
             '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
             '<Default Extension="xml" ContentType="application/xml"/>'
             '<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>'
             '<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>'
             '</Types>'),
            ("_rels/.rels",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
             '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>'
             '</Relationships>'),
            ("xl/workbook.xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" '
             'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">'
             '<sheets><sheet name="Budget" sheetId="1" r:id="rId1"/></sheets>'
             '</workbook>'),
            ("xl/_rels/workbook.xml.rels",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
             '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>'
             '</Relationships>'),
            ("xl/worksheets/sheet1.xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">'
             '<sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Quarter</t></is></c><c r="B1"><v>42</v></c></row></sheetData>'
             '</worksheet>'),
        ])

    def build_pptx():
        return build_zip([
            ("[Content_Types].xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
             '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
             '<Default Extension="xml" ContentType="application/xml"/>'
             '<Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>'
             '<Override PartName="/ppt/slides/slide1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/>'
             '</Types>'),
            ("_rels/.rels",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
             '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="ppt/presentation.xml"/>'
             '</Relationships>'),
            ("ppt/presentation.xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" '
             'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">'
             '<p:sldIdLst><p:sldId id="256" r:id="rId1"/></p:sldIdLst>'
             '<p:sldSz cx="9144000" cy="6858000"/><p:notesSz cx="6858000" cy="9144000"/>'
             '</p:presentation>'),
            ("ppt/_rels/presentation.xml.rels",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
             '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/>'
             '</Relationships>'),
            ("ppt/slides/slide1.xml",
             '<?xml version="1.0" encoding="UTF-8"?>'
             '<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" '
             'xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">'
             '<p:cSld><p:spTree>'
             '<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>'
             '<p:sp><p:nvSpPr><p:cNvPr id="2" name="Title 1"/><p:cNvSpPr/><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr>'
             '<p:spPr><a:xfrm><a:off x="457200" y="274638"/><a:ext cx="8229600" cy="1143000"/></a:xfrm></p:spPr>'
             '<p:txBody><a:bodyPr/><a:p><a:r><a:t>Gate Slide 42</a:t></a:r></a:p></p:txBody></p:sp>'
             '</p:spTree></p:cSld></p:sld>'),
        ])

    def build_epub():
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w") as zf:
            zf.writestr("mimetype", "application/epub+zip", compress_type=zipfile.ZIP_STORED)
            zf.writestr("META-INF/container.xml",
                        '<?xml version="1.0" encoding="UTF-8"?>'
                        '<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">'
                        '<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>'
                        '</container>')
            zf.writestr("OEBPS/content.opf",
                        '<?xml version="1.0" encoding="UTF-8"?>'
                        '<package xmlns="http://www.idpf.org/2007/opf" version="2.0">'
                        '<metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Gate Book</dc:title></metadata>'
                        '<manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest>'
                        '<spine><itemref idref="c1"/></spine></package>')
            zf.writestr("OEBPS/ch1.xhtml",
                        '<?xml version="1.0" encoding="UTF-8"?>'
                        '<html xmlns="http://www.w3.org/1999/xhtml"><body><p>Gate EPUB Chapter 42</p></body></html>')
        return buf.getvalue()

    pdf_bytes = (
        b"%PDF-1.4\n"
        b"1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n"
        b"2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n"
        b"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 100]/Resources<</Font<</F1 4 0 R>>>>/Contents 5 0 R>>endobj\n"
        b"4 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj\n"
        b"5 0 obj<</Length 44>>stream\nBT /F1 12 Tf 20 50 Td (Invoice Total 42) Tj ET\nendstream\nendobj\n"
        b"xref\n0 6\n0000000000 65535 f \n0000000009 00000 n \n0000000056 00000 n \n0000000111 00000 n \n0000000229 00000 n \n0000000297 00000 n \n"
        b"trailer<</Size 6/Root 1 0 R>>\nstartxref\n390\n%%EOF\n"
    )
    png_bytes = base64.b64decode(
        "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
    )
    gif_bytes = base64.b64decode("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
    webp_bytes = base64.b64decode("UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA=")
    # A 2x2 JPEG that Pillow wrote once. This walk never starts the packaged Python itself: outside the engine's limits
    # the converter asks for more, its own AppArmor profile refuses that, and the gate would count those denials.
    jpg_bytes = base64.b64decode(
        "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5"
        "PTgyPC4zNDL/2wBDAQkJCQwLDBgNDRgyIRwhMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjL/wAARCAAC"
        "AAIDASIAAhEBAxEB/8QAFQABAQAAAAAAAAAAAAAAAAAAAAf/xAAUEAEAAAAAAAAAAAAAAAAAAAAA/8QAFAEBAAAAAAAAAAAAAAAAAAAAA//EABQR"
        "AQAAAAAAAAAAAAAAAAAAAAD/2gAMAwEAAhEDEQA/AIiAYT//2Q=="
    )

    # Every format accepted by core/runtime/documents.Supports (16 extensions).
    fixtures = [
        (".csv", "text/csv", b"item,amount\nalpha,42\n", "alpha"),
        (".pdf", "application/pdf", pdf_bytes, "Invoice Total 42"),
        (".docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", build_docx(), "Gate DOCX Paragraph 42"),
        (".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", build_xlsx(), "Quarter"),
        (".pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", build_pptx(), "Gate Slide 42"),
        (".html", "text/html", b"<!doctype html><html><body><h1>Gate HTML 42</h1></body></html>", "Gate HTML 42"),
        (".htm", None, b"<!doctype html><html><body><p>Gate HTM 42</p></body></html>", "Gate HTM 42"),
        (".json", "application/json", b'{"gate":"json","value":42}\n', "gate"),
        (".xml", "application/xml", b'<?xml version="1.0"?><doc><item>Gate XML 42</item></doc>\n', "Gate XML 42"),
        (".epub", "application/epub+zip", build_epub(), "Gate EPUB Chapter 42"),
        (".zip", "application/zip", build_zip([("note.csv", "k,v\nzipitem,42\n")]), "zipitem"),
        (".png", "image/png", png_bytes, "OCR is off"),
        (".jpg", "image/jpeg", jpg_bytes, "OCR is off"),
        (".jpeg", None, jpg_bytes, "OCR is off"),
        (".webp", "image/webp", webp_bytes, "OCR is off"),
        (".gif", "image/gif", gif_bytes, "OCR is off"),
    ]

    _, run = A("POST", "/v1/m/sessions/runs", {
        "workspace_ref": wref,
        "provider_profile_ref": pref,
        "permission_mode": "default",
    })
    ref = run.get("ref") or run.get("run_ref")
    for ext, media_type, payload, _needle in fixtures:
        if media_type is None:
            continue
        b64 = base64.b64encode(payload).decode("ascii")
        _, att = A(
            "POST",
            f"/v1/m/sessions/runs/{ref}/attachments",
            {"media_type": media_type, "data": b64},
            ok=(201,),
        )
        if not att.get("id") or not att.get("size_bytes"):
            raise Failed(f"documents: {ext} ({media_type}) attachment response incomplete: {att}")
    A("POST", f"/v1/m/sessions/runs/{ref}/stop", {}, ok=None)

    for ext, _media_type, payload, needle in fixtures:
        src = f"/tmp/gate-doc{ext}"
        dst = f"{src}.md"
        with open(src, "wb") as f:
            f.write(payload)
        if os.path.exists(dst):
            os.remove(dst)
        sh(f"olivares files convert {src}")
        md = open(dst, encoding="utf-8").read()
        if needle not in md:
            raise Failed(f"documents: unexpected CLI {ext} markdown (missing {needle!r}): {md!r}")
        os.remove(src)
        os.remove(dst)


def step_reload():
    sh("systemctl kill -s HUP olivares")
    time.sleep(5)
    wait_ready()


DEFAULT = ("setup", "folders", "tools", "provider", "sessions", "tool_starts", "qwen_search", "terminal", "person_retire",
           "skills", "documents", "backup", "reload")


def main(steps, extra=None):
    steps = steps or DEFAULT
    for name in steps:
        t0 = time.time()
        fn = (extra or {}).get(name) or globals().get("step_" + name)
        if fn is None:
            raise Failed(f"no step {name}")
        try:
            fn()
        finally:
            save()
        print(f"STEP {name} ok {time.time() - t0:.1f}s", flush=True)


if __name__ == "__main__":
    main(sys.argv[1:])
