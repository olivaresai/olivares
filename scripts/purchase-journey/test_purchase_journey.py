#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of the TEST purchase journey scripts that need no browser, no network, no engine and no guest.

    python3 -I scripts/purchase-journey/test_purchase_journey.py -v

The email and the portal page are synthetic (invented identifiers and token). buy-test.sh reads a local page
through file://, curl answers for the license service, and a stand-in of Playwright holds the TEST checkout.
"""
import json
import os
import re
import shutil
import stat
import subprocess
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
TOKEN = "xxxxxxxxxxxxxxxxxx"
KEY_TEXT = "yyyyyyyyyyyyyyyyyyy"
IDS = "--business-id bus_TESTbiz --holder-id sub_TESTsub --license-id lic_bus_TESTbiz_pay_TESTpay"
BINARY = [
    "olivares license install --data-dir /var/lib/olivares olivares-license.key",
    f"olivares license connect start --data-dir /var/lib/olivares {IDS}",
    "olivares license connect refresh --data-dir /var/lib/olivares",
]
EMAIL = f"""Your commercial license
=======================

Download commercial binary:
https://licenses-sandbox.test/download?token={TOKEN}

Install it, activate your server, keep it activated
---------------------------------------------------

A binary you installed yourself (run it as the user that owns the data directory; replace /var/lib/olivares if yours is elsewhere):

  {BINARY[0]}
  {BINARY[1]}
  {BINARY[2]}

A deb, rpm or apk package (its service runs as the olivares user):

  cat olivares-license.key | sudo -u olivares olivares license install --data-dir /var/lib/olivares -
  sudo -u olivares olivares license connect start --data-dir /var/lib/olivares {IDS}

After each install and after completing connect start, apply the key to the running engine. Binary: kill -HUP PID (replace PID with the engine process ID). Systemd package: sudo systemctl kill --signal=HUP olivares.

Your license key
----------------

{KEY_TEXT}
"""
LAPSE_SENTENCE = ("License renewal could not complete with the service; "
                  "restore the connection so automatic renewal can retry.")
PORTAL = f"""Downloads

A binary you installed yourself (run it as the user that owns the data directory; replace /var/lib/olivares if yours is elsewhere)
{BINARY[0]}
{BINARY[1]}
{BINARY[2]}
A deb, rpm or apk package (its service runs as the olivares user)
cat olivares-license.key | sudo -u olivares olivares license install --data-dir /var/lib/olivares -
"""
PORTAL_LINK = ("https://licenses-sandbox.test/download/release-v1?token=" + TOKEN +
               "&amp;os=linux&amp;arch=amd64&amp;channel=stable&amp;expected_set=eng&amp;manifest_sha256=aa&amp;signature_sha256=bb")
PORTAL_HTML = f"""<html><body><h2>Downloads</h2>
<div class="platform-card"><div class="platform-os">Linux</div><div class="platform-arch">linux/amd64</div>
<a href="{PORTAL_LINK}" class="btn btn-primary btn-sm" download>Download</a></div>
<p>A binary you installed yourself (run it as the user that owns the data directory; replace /var/lib/olivares if yours is elsewhere)</p>
<div class="code-block"><code>{BINARY[0]}
{BINARY[1]}
{BINARY[2]}</code></div>
<p>A deb, rpm or apk package (its service runs as the olivares user)</p>
</body></html>
"""

# The website's /engineer page: two buttons, the yearly one first here so that the order decides nothing.
SANDBOX, LIVE = "https://licenses-sandbox.test", "https://licenses.olivares.ai"
BUY_LINK = SANDBOX + "/buy/engineer/monthly?lang=en"
SESSION = "https://checkout.stripe.com/g/pay/cs_test_a1B2c3D4"
ENGINEER_PAGE = """<html><body>
<a class="btn" href="{annual}" data-engineer-buy aria-describedby="engineer-card-annual-price engineer-card-tax">Buy</a>
<a class="btn" href="{monthly}" data-engineer-buy aria-describedby="engineer-card-monthly-price engineer-card-tax">Buy</a>
</body></html>"""
# Asks nobody: it notes the address and gives the answer of the license service. A local page goes to the real curl.
CURL = """for last; do :; done
case "$last" in file://*) exec "$REAL_CURL" "$@" ;; esac
printf '%s\\n' "$last" >> "$REQUESTS"
printf '%s\\n' "$ANSWER"
"""
# Stands for @playwright/test. The checkout's form is in a frame of its own, as on the real page: the card's fields come
# once the card is chosen, Link's box is ticked, and the button pays only what is complete. It notes what is done to it.
PLAYWRIGHT = """const fs = require("fs"), vm = require("vm");
const { lands, after } = JSON.parse(process.env.CHECKOUT_PAGE);
const note = (line) => fs.appendFileSync(process.env.DONE, line + "\\n");
let url = "about:blank", text = "Subscribe to Olivares AI Engineer", chosen = false;
const values = { email: "", country: "ES", number: "", expiry: "", cvc: "", name: "", postalCode: "" };
const field = (name) => ({ value: () => values[name], set: (v) => { values[name] = v; note(`${name}=${v}`); }, there: () => chosen || name === "email" });
const link = { ticked: true };
const things = {
  '[data-value="card"][aria-expanded="false"]': { there: () => !chosen, click: () => { chosen = true; note("card chosen"); } },
  'input[type="checkbox"][name^="link"]:checked': { there: () => link.ticked, uncheck: () => { link.ticked = false; } },
  "text=/declined|payment failed|expired/i >> visible=true": { there: () => text.includes("declined") },
  '[data-testid="payment-form-submit-button"]': { there: () => true, click: () => {
    note("pay");
    if (link.ticked || values.country !== "US" || Object.values(values).some((v) => v === "")) { text = "Your card's details are incomplete."; return; }
    if (after.startsWith("http")) url = after; else text = after;
  } },
};
for (const name of ["email", "number", "expiry", "cvc", "name", "postalCode"]) things[`input[name="${name}"]`] = field(name);
things['select[name="country"]'] = field("country");
const locator = (selector) => {
  const thing = things[selector], there = () => Boolean(thing && thing.there());
  const act = (how) => async (value) => { if (!there()) throw new Error(`nothing at ${selector}`); how(value); };
  return { first() { return this; }, count: async () => (there() ? 1 : 0), isVisible: async () => there(), isEditable: async () => there(),
    isEnabled: async () => there(), inputValue: async () => thing.value(), fill: act((v) => thing.set(v)), selectOption: act((v) => thing.set(v)),
    click: act(() => thing.click()), uncheck: act(() => thing.uncheck()) };
};
const nothing = () => ({ first() { return this; }, count: async () => 0, isVisible: async () => false });
const frame = (words, find) => ({ url: () => url, locator: find,
  evaluate: async (read) => vm.runInNewContext(`(${read})()`, { document: { body: { innerText: words() }, querySelectorAll: () => [] } }) });
const frames = [frame(() => "Sandbox", nothing), frame(() => text, locator)];
const page = { setDefaultTimeout() {}, url: () => url, frames: () => frames, waitForLoadState: async () => {}, screenshot: async () => {},
  goto: async (to) => { note(`open ${to}`); if (lands === "nowhere") throw new Error(`page.goto: net::ERR_FAILED at ${to}`); url = lands || to; },
  waitForURL: async (wanted) => { if (!wanted.test(url)) throw new Error("page.waitForURL: Timeout"); } };
exports.chromium = { launch: async () => ({ newPage: async () => page, close: async () => { note("closed"); } }) };
"""


def run(args, env=None, cwd=None):
    full = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "HOME": os.environ.get("HOME", "/tmp")}
    full.update(env or {})
    return subprocess.run(args, env=full, cwd=cwd, capture_output=True, text=True, timeout=60)


class Journey(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="purchase-journey-test-")
        self.email = self.write("email.txt", EMAIL)
        self.portal = self.write("portal-downloads.txt", PORTAL)
        self.key = self.write("olivares-license.key", KEY_TEXT + "\n")

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def write(self, name, text, mode=0o600):
        path = os.path.join(self.tmp, name)
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        os.chmod(path, mode)
        return path

    def steps(self, *extra):
        return run(["python3", "-I", os.path.join(HERE, "email-steps.py"), "--email", self.email, *extra])

    # email-steps.py: what the email and the portal tell a buyer to run.
    def test_email_steps_reads_the_binary_block_in_order(self):
        r = self.steps()
        self.assertEqual(r.returncode, 0, r.stderr)
        got = json.loads(r.stdout)
        self.assertEqual(got["binary_commands"], BINARY)
        self.assertEqual(got["download_url"], f"https://licenses-sandbox.test/download?token={TOKEN}")
        self.assertEqual(got["apply_binary"], "kill -HUP PID")

    def test_email_steps_refuses_an_email_without_the_binary_block(self):
        self.write("email.txt", EMAIL.split("A binary you installed yourself")[0])
        r = self.steps()
        self.assertEqual(r.returncode, 1)
        self.assertIn("binary", r.stderr)

    def test_email_steps_compares_the_portal_with_the_email(self):
        r = self.steps("--portal", self.portal)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(json.loads(r.stdout)["portal_matches_email"])
        self.write("portal-downloads.txt", PORTAL.replace("connect refresh", "connect status"))
        r = self.steps("--portal", self.portal)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse(json.loads(r.stdout)["portal_matches_email"])

    def test_email_steps_takes_the_download_from_the_portal_page_when_the_email_has_none(self):
        self.write("email.txt", EMAIL.replace("Download commercial binary:\nhttps://licenses-sandbox.test/download?token=" + TOKEN,
                                              "The commercial download link is not in this message; downloads are handled in your customer portal."))
        r = self.steps()
        self.assertEqual(r.returncode, 1, "no link in the email and no portal page: nothing to download")
        self.assertIn("download", r.stderr)
        self.write("portal-downloads.html", PORTAL_HTML)
        r = self.steps("--portal", os.path.join(self.tmp, "portal-downloads.html"))
        self.assertEqual(r.returncode, 0, r.stderr)
        got = json.loads(r.stdout)
        self.assertEqual(got["download_url"], "")
        self.assertEqual(got["portal_links"]["linux/amd64"], PORTAL_LINK.replace("&amp;", "&"))
        self.assertTrue(got["portal_matches_email"])
    # checks.py cause: step 7 names the cause and the next step. The sentences are the engine's own
    # (core/license/entitlement.go NotRenewedSentence, the credential lapse sentence).
    def cause(self, text):
        path = self.write("cause.txt", text)
        return run(["python3", "-I", os.path.join(HERE, "checks.py"), "cause", path]).returncode

    def test_cause_accepts_the_credential_lapse_sentence_in_status_and_in_the_card(self):
        sentence = LAPSE_SENTENCE
        self.assertEqual(self.cause(f"status: valid\nmessage: {sentence}\n"), 0)
        self.assertEqual(self.cause(json.dumps({"status": "valid", "renewal_diagnostic": sentence})), 0)

    def test_cause_accepts_the_instance_lease_sentence(self):
        self.assertEqual(self.cause("license not renewed: connect this server to renew\n"), 0)

    def test_cause_refuses_a_bare_refusal(self):
        self.assertEqual(self.cause('{"error":"license_not_renewed"}'), 1)
        self.assertEqual(self.cause(""), 1)

    # lab-lib.sh: the functions of the lab script that can run without root, with curl and olivares stubbed.
    def lib(self, script, stubs=None):
        bindir = os.path.join(self.tmp, "stubbin")
        os.makedirs(bindir, exist_ok=True)
        stubdir = os.path.join(self.tmp, "stubs")
        os.makedirs(stubdir, exist_ok=True)
        for tool, body in (stubs or {}).items():
            path = os.path.join(bindir, tool)
            with open(path, "w") as f:
                f.write("#!/bin/sh\n" + body)
            os.chmod(path, stat.S_IRWXU)
        for sub in ("w", "o", "d"):
            os.makedirs(os.path.join(self.tmp, sub), exist_ok=True)
        r = run(["bash", "-c", 'set -uo pipefail; HERE=$1; W=$2; O=$3; D=$4; . "$HERE/lab-lib.sh"; ' + script,
                 "lib", HERE, os.path.join(self.tmp, "w"), os.path.join(self.tmp, "o"), os.path.join(self.tmp, "d")],
                env={"PATH": bindir + os.pathsep + os.environ.get("PATH", "/usr/bin:/bin"), "STUB_DIR": stubdir}, cwd=self.tmp)
        return r, stubdir

    def stub_text(self, stubdir, name):
        with open(os.path.join(stubdir, name), encoding="utf-8") as f:
            return f.read()

    def test_fetch_url_keeps_the_download_token_out_of_argv(self):
        curl = ('printf "%s\\n" "$@" > "$STUB_DIR/curl.argv"\n'
                'while [ $# -gt 0 ]; do if [ "$1" = -K ]; then cp "$2" "$STUB_DIR/curl.cfg"; stat -c %a "$2" > "$STUB_DIR/curl.mode"; fi; shift; done\n'
                'echo 200\n')
        url = f"https://licenses-sandbox.test/download?token={TOKEN}&os=linux"
        r, stubdir = self.lib(f'fetch_url "{url}" -s -m 60 -o "$W/out"', {"curl": curl})
        self.assertEqual(r.returncode, 0, r.stderr)
        argv = self.stub_text(stubdir, "curl.argv")
        self.assertNotIn(TOKEN, argv, "the token reached curl as an argument")
        self.assertNotIn("licenses-sandbox", argv)
        self.assertIn(TOKEN, self.stub_text(stubdir, "curl.cfg"))
        self.assertEqual(self.stub_text(stubdir, "curl.mode").strip(), "600")
        self.assertIn("-m", argv.split())

    def test_the_lab_script_passes_no_download_url_to_curl(self):
        with open(os.path.join(HERE, "journey-lab.sh"), encoding="utf-8") as f:
            for n, line in enumerate(f, 1):
                if re.search(r'\bcurl\b', line) and re.search(r'"\$(URL|LINK)"', line):
                    self.fail(f"journey-lab.sh:{n} puts a download URL (it carries the token) in curl's argv: {line.strip()}")

    def test_verify_reads_the_credential_from_a_file_not_argv(self):
        olivares = ('printf "%s\\n" "$@" > "$STUB_DIR/olivares.argv"\necho "{}"\n')
        script = ('printf "%s\\n" "$KEY" > "$D/license.key"; verify 3; echo "rc=$?"; '
                  'ls "$O"')
        r, stubdir = self.lib(script.replace('$KEY', KEY_TEXT), {"olivares": olivares})
        self.assertEqual(r.returncode, 0, r.stderr)
        argv = self.stub_text(stubdir, "olivares.argv").split()
        self.assertNotIn(KEY_TEXT, argv, "the credential reached olivares license verify as an argument")
        self.assertIn("--file", argv)
        self.assertEqual(argv[argv.index("--file") + 1], os.path.join(self.tmp, "d", "license.key"))
        self.assertIn("3-verify.json", r.stdout)

    def test_credential_reads_a_term_credential_which_has_no_lease(self):
        verify = {"credential": {"issued_at": "2026-12-03T08:00:00Z", "grants": [
            {"active": True, "issuance_phase": "term", "expires_at": "2026-12-31T20:44:27Z", "paid_through": "2026-12-31T20:44:27Z"}]},
            "status": "valid"}
        path = self.write("verify.json", json.dumps(verify))
        r = run(["python3", "-I", os.path.join(HERE, "credential.py"), path])
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.split(), ["2026-12-03T08:00:00Z", "2026-12-31T20:44:27Z", "-", "term"])

    def test_credential_still_refuses_a_credential_with_no_active_grant(self):
        path = self.write("verify.json", json.dumps({"credential": {"issued_at": "x", "grants": [
            {"active": False, "issuance_phase": "term", "expires_at": "2026-12-31T20:44:27Z"}]}}))
        self.assertEqual(run(["python3", "-I", os.path.join(HERE, "credential.py"), path]).returncode, 1)

    # checks.py archive: step 2's archive is the one the stable manifest names: olivares_<version>_linux_<arch>.tar.gz
    # (core/release/manifest.go and the Worker's artifactFilename), for the version the manifest resolved.
    def archive(self, *args):
        return run(["python3", "-I", os.path.join(HERE, "checks.py"), "archive", *args]).returncode

    def test_archive_name_is_the_manifests_shape(self):
        self.assertEqual(self.archive("olivares_1.0.0_linux_amd64.tar.gz", "amd64"), 0)
        self.assertEqual(self.archive("olivares_1.0.0_linux_amd64.tar.gz", "amd64", "1.0.0"), 0)
        self.assertEqual(self.archive("olivares_1.0.0_linux_amd64.tar.gz", "arm64"), 1, "another architecture")
        self.assertEqual(self.archive("olivares_1.0.0_linux_amd64.tar.gz", "amd64", "1.0.1"), 1, "another version than the manifest's")
        self.assertEqual(self.archive("surprise.tar.gz", "amd64"), 1)
        self.assertEqual(self.archive("../olivares_1.0.0_linux_amd64.tar.gz", "amd64"), 1)
        self.assertEqual(self.archive("", "amd64"), 1)

    def test_saved_output_is_redacted_not_only_the_printed_copy(self):
        line = f'echo "get https://licenses-sandbox.test/download?token={TOKEN}&os=linux"'
        r, _ = self.lib(f'run_buyer 3-line1 \'{line}\' > "$W/printed"; ls "$O"; cat "$O/3-line1.txt"')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn(TOKEN, r.stdout)
        self.assertIn("token=<redacted>", r.stdout)
        self.assertNotIn("raw", r.stdout.split("get ")[0], "a raw copy sits in the output directory")
        for root, _, names in os.walk(os.path.join(self.tmp, "o")):
            for n in names:
                with open(os.path.join(root, n), encoding="utf-8", errors="replace") as f:
                    self.assertNotIn(TOKEN, f.read(), n)

    def test_the_lab_script_saves_email_steps_stderr_only_through_redact(self):
        with open(os.path.join(HERE, "journey-lab.sh"), encoding="utf-8") as f:
            text = f.read()
        self.assertNotIn('2> "$O/email-steps.err"', text, "the raw stderr of email-steps.py is saved in the output directory")

    def test_apply_does_what_the_email_says_to_the_engine_and_nothing_else(self):
        lab = 'say() { echo "$*"; }; kill() { echo "kill $*"; }; sleep() { :; }; PID=4321; '
        r, _ = self.lib(lab + f"APPLY='{json.loads(self.steps().stdout)['apply_binary']}'; apply 'line 1'")
        self.assertEqual(r.stdout.splitlines(), ["kill -HUP 4321", "BUYER kill -HUP PID after line 1"], r.stderr)
        r, _ = self.lib(lab + "APPLY=''; apply 'line 1'")
        self.assertEqual(r.stdout.splitlines(), ["the email says no way to apply: nothing applied after line 1"], r.stderr)

    # Step 7c, the product owner's decision of 2026-11-15: stored data stays readable (GET/HEAD)
    # during a lapse, for both editions. The step names the module it reads.
    def test_read_during_a_lapse_must_succeed_for_both_editions_and_names_its_module(self):
        for path, module in (("/v1/m/knowledge/kbs", "knowledge"), ("/v1/m/finops/budgets", "finops")):
            r, _ = self.lib(f'echo 200 > "$W/code"; echo \'[{{"name":"done-when"}}]\' > "$W/body"; '
                            f'read_verdict "$W/code" "$W/body" done-when; read_module {path}')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(r.stdout.split(), ["PASS", module], path)
        r, _ = self.lib('echo 403 > "$W/code"; echo \'{"error":"license_not_renewed"}\' > "$W/body"; read_verdict "$W/code" "$W/body" done-when')
        self.assertEqual(r.stdout.split(), ["FAIL"], "a refused read of stored data is a FAIL, not an open result")

    # Step 5: knowledge (Engineer) and finops (Business) are optional modules (off on a fresh node).
    # Once the license is active after step 4, the lab script turns on the module step 5 calls, preserving
    # the node's selected modules and skipping the write when the module already runs.
    def test_module_selection_adds_an_optional_module_once_and_skips_one_already_running(self):
        catalog = {
            "modules": [
                {"name": "audit", "selected": False, "running": True, "always_on": True},
                {"name": "eventing", "selected": True, "running": True},
                {"name": "inventory", "selected": True, "running": True},
                {"name": "knowledge", "selected": False, "running": False},
                {"name": "finops", "selected": False, "running": False},
            ],
            "running_sessions": 0,
        }
        mods_path = self.write("modules.json", json.dumps(catalog))
        for want in ("knowledge", "finops"):
            r, _ = self.lib(f'module_selection_with "{mods_path}" {want}')
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(json.loads(r.stdout), {"selected": sorted(["eventing", "inventory", want])})
        catalog["modules"][3]["running"] = True
        running_path = self.write("modules-running.json", json.dumps(catalog))
        r, _ = self.lib(f'module_selection_with "{running_path}" knowledge')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.strip(), "")

    def test_the_lab_script_turns_on_the_step5_module_after_step4_and_before_the_paid_call(self):
        with open(os.path.join(HERE, "journey-lab.sh"), encoding="utf-8") as f:
            text = f.read()
        step4 = text.index("mark 4 ")
        step5 = text.index('api 5-paid POST "$PAID"')
        between = text[step4:step5]
        self.assertIn("GET /v1/console/modules", between)
        self.assertIn("module_selection_with", between)
        self.assertIn("PUT /v1/console/modules", between)
        self.assertIn("TESTER", between)
        self.assertNotIn("BUYER", between)

    # credential.py: the lease a step 6 or 7 clock move aims at.
    def test_credential_reads_the_earliest_lease_and_the_issue_time(self):
        verify = {"credential": {"issued_at": "2026-11-15T20:00:00Z", "grants": [
            {"active": True, "lease_until": "2026-11-18T20:00:00Z", "issuance_phase": "refund_window"},
            {"active": True, "lease_until": "2026-11-18T19:00:00Z", "issuance_phase": "refund_window"},
            {"active": False, "lease_until": "2026-11-16T00:00:00Z"}]}, "status": "valid"}
        path = self.write("verify.json", json.dumps(verify))
        r = run(["python3", "-I", os.path.join(HERE, "credential.py"), path])
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.split(), ["2026-11-15T20:00:00Z", "2026-11-18T19:00:00Z", "1795028400", "refund_window"])

    # journey-lab.sh: inputs by env and file only; the plan is the email's lines; nothing secret is printed.
    def lab(self, env):
        return run(["bash", os.path.join(HERE, "journey-lab.sh")], env=env, cwd=self.tmp)

    def test_lab_needs_the_email_and_the_key(self):
        r = self.lab({"JOURNEY_KEY": self.key})
        self.assertEqual(r.returncode, 2)
        self.assertIn("JOURNEY_EMAIL", r.stdout + r.stderr)
        r = self.lab({"JOURNEY_EMAIL": self.email})
        self.assertEqual(r.returncode, 2)
        self.assertIn("JOURNEY_KEY", r.stdout + r.stderr)

    def test_lab_refuses_to_run_outside_a_throwaway_guest(self):
        r = self.lab({"JOURNEY_EMAIL": self.email, "JOURNEY_KEY": self.key})
        self.assertEqual(r.returncode, 2)
        self.assertIn("JOURNEY_THROWAWAY", r.stdout + r.stderr)

    @unittest.skipIf(os.geteuid() == 0, "needs a non-root user")
    def test_lab_refuses_a_non_root_run_even_on_a_throwaway_guest(self):
        r = self.lab({"JOURNEY_EMAIL": self.email, "JOURNEY_KEY": self.key, "JOURNEY_THROWAWAY": "yes"})
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
        self.assertIn("root", r.stdout + r.stderr)

    def test_lab_plan_is_exactly_the_email_lines_and_prints_no_secret(self):
        r = self.lab({"JOURNEY_EMAIL": self.email, "JOURNEY_KEY": self.key, "JOURNEY_PORTAL": self.portal,
                      "JOURNEY_PLAN_ONLY": "1", "JOURNEY_CONNECT_ENDPOINT": "https://licenses-sandbox.test"})
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        out = r.stdout + r.stderr
        plan = [line.split("BUYER ", 1)[1] for line in r.stdout.splitlines() if " BUYER " in line]
        self.assertEqual(plan, BINARY)
        self.assertIn("TESTER --endpoint https://licenses-sandbox.test", out)
        self.assertIn("portal matches the email", out)
        self.assertNotIn(TOKEN, out)
        self.assertNotIn(KEY_TEXT, out)

    def test_lab_plan_downloads_from_the_portal_page_and_prints_no_token(self):
        self.write("email.txt", EMAIL.replace("Download commercial binary:\nhttps://licenses-sandbox.test/download?token=" + TOKEN, ""))
        portal = self.write("portal-downloads.html", PORTAL_HTML)
        r = self.lab({"JOURNEY_EMAIL": self.email, "JOURNEY_KEY": self.key, "JOURNEY_PORTAL": portal, "JOURNEY_PLAN_ONLY": "1"})
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("download from the portal's Downloads page", r.stdout)
        self.assertNotIn(TOKEN, r.stdout + r.stderr)

    # buy-test.sh and buy-test.cjs: TEST checkout only.
    def buy(self, monthly=BUY_LINK, answer=f"303 {SESSION}#fid", checkout=None, env=None):
        page = self.write("engineer.html", ENGINEER_PAGE.format(monthly=monthly, annual=monthly.replace("monthly", "annual")), mode=0o644)
        bindir = os.path.join(self.tmp, "bin")
        os.makedirs(bindir, exist_ok=True)
        stub = os.path.join(bindir, "curl")
        with open(stub, "w", encoding="utf-8") as f:
            f.write("#!/bin/sh\n" + CURL)
        os.chmod(stub, stat.S_IRWXU)
        requests, done = (self.write(name, "") for name in ("requests", "done"))
        full = {"PATH": bindir + os.pathsep + os.environ.get("PATH", "/usr/bin:/bin"), "REAL_CURL": shutil.which("curl"),
                "ANSWER": answer, "REQUESTS": requests, "DONE": done, "OLIVARES_PLAYWRIGHT": self.write("playwright.cjs", PLAYWRIGHT),
                "CHECKOUT_PAGE": json.dumps(checkout or {"after": "https://site.example/purchase/return"}),
                "JOURNEY_BUYER_EMAIL": "buyer+t@example.test", "JOURNEY_CONNECT_ENDPOINT": SANDBOX,
                "JOURNEY_SITE": "file://" + page, "JOURNEY_OUT": os.path.join(self.tmp, "out")}
        full.update(env or {})
        r = run(["bash", os.path.join(HERE, "buy-test.sh")], env=full, cwd=self.tmp)
        self.assertNotIn("buyer+t@example.test", r.stdout + r.stderr)
        self.assertNotIn("a1B2c3D4", r.stdout + r.stderr, "whoever has the address of a session can open it")
        return r, self.lines(requests), self.lines(done)

    @staticmethod
    def lines(path):
        with open(path, encoding="utf-8") as f:
            return f.read().splitlines()

    def test_buy_needs_a_buyer_address(self):
        r, requests, done = self.buy(env={"JOURNEY_BUYER_EMAIL": ""})
        self.assertEqual(r.returncode, 2)
        self.assertIn("JOURNEY_BUYER_EMAIL", r.stdout + r.stderr)
        self.assertEqual((requests, done), ([], []))

    def test_buy_needs_the_page_to_take_the_link_from(self):
        r, requests, done = self.buy(env={"JOURNEY_SITE": ""})
        self.assertEqual(r.returncode, 2)
        self.assertIn("JOURNEY_SITE", r.stdout + r.stderr)
        self.assertEqual((requests, done), ([], []))

    def test_buy_needs_the_sandbox_license_service_and_refuses_the_live_one(self):
        for service in ("", LIVE, LIVE + "/", LIVE.upper()):
            r, requests, done = self.buy(monthly=LIVE + "/buy/engineer/monthly", env={"JOURNEY_CONNECT_ENDPOINT": service})
            self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
            self.assertIn("JOURNEY_CONNECT_ENDPOINT", r.stdout)
            self.assertEqual((requests, done), ([], []), service)

    def test_buy_takes_the_address_of_the_sandbox_with_a_slash_at_its_end(self):
        r, requests, _ = self.buy(env={"JOURNEY_CONNECT_ENDPOINT": SANDBOX + "/"})
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(requests, [BUY_LINK])

    def test_buy_pays_in_the_one_session_that_the_link_opens(self):
        r, requests, done = self.buy()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        for step in ("STEP1a PASS", "STEP1b PASS", "STEP1c PASS", "STEP1 PASS"):
            self.assertIn(step, r.stdout)
        self.assertEqual(requests, [BUY_LINK], "each visit opens a session: the browser goes on with this one")
        self.assertEqual(done[0], f"open {SESSION}#fid", "the page reads its own settings after the #")
        self.assertEqual(done[-2:], ["pay", "closed"])
        for value in ("number=4242424242424242", "country=US", "postalCode=78701", "email=buyer+t@example.test"):
            self.assertIn(value, done)

    def test_buy_asks_nothing_of_a_link_that_is_not_the_sandbox_monthly_one(self):
        for link in (LIVE + "/buy/engineer/monthly?lang=en", SANDBOX + ".example.test/buy/engineer/monthly",
                     SANDBOX + "/buy/engineer/annual", BUY_LINK + "&then=elsewhere", ""):
            r, requests, done = self.buy(monthly=link)
            self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
            self.assertIn("STEP1a FAIL", r.stdout)
            self.assertEqual((requests, done), ([], []), link)

    def test_buy_opens_no_browser_without_a_test_session(self):
        for answer in ("303 https://checkout.stripe.com/g/pay/cs_live_a1B2c3D4#fid", "303 https://checkout.example.test/g/pay/cs_test_a1B2c3D4",
                       f"200 {SESSION}", "503 "):
            r, _, done = self.buy(answer=answer)
            self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
            self.assertIn("STEP1b FAIL", r.stdout)
            self.assertIn("STEP1c FAIL not attempted", r.stdout)
            self.assertEqual(done, [], answer)

    def test_buy_types_nothing_where_the_browser_is_not_on_a_test_session(self):
        r, _, done = self.buy(checkout={"lands": "https://checkout.stripe.com/g/pay/cs_live_a1B2c3D4", "after": "https://site.example/purchase/return"})
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertEqual(done, [f"open {SESSION}#fid", "closed"])

    def test_buy_says_why_when_the_browser_cannot_open_the_session(self):
        r, _, done = self.buy(checkout={"lands": "nowhere"})
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        self.assertIn("STEP1c FAIL", r.stdout)
        self.assertIn("ERR_FAILED at https://checkout.stripe.com/g/pay/cs_test_…", r.stdout)
        self.assertEqual(done, [f"open {SESSION}#fid", "closed"])

    def test_buy_is_a_failure_without_the_return_of_a_buyer_who_paid(self):
        for after, says in (("Your card was declined.", "error-text"), ("https://site.example/pricing", "error")):
            r, _, done = self.buy(checkout={"after": after})
            self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
            self.assertIn("STEP1c FAIL", r.stdout)
            self.assertIn(says, r.stdout)
            self.assertEqual(done.count("pay"), 1, after)


if __name__ == "__main__":
    unittest.main()
