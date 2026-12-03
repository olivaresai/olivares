#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests of the footage recorders that need no browser, no VM and no ffmpeg or tesseract.

    python3 -I scripts/footage/test_footage.py -v

ffmpeg and tesseract are replaced by stubs on PATH, QEMU by a fake QMP socket, and the terminal is
a real PTY running bash. The console recorder is tested in its dry run only (node is needed).
"""
import json
import os
import re
import shutil
import socket
import stat
import struct
import subprocess
import sys
import tempfile
import threading
import unittest
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
DEV = "a" * 40
ENT = "b" * 40
VALUE = "Zq8-setup-token-7731"


def png(width, height, shade):
    raw = b"".join(b"\x00" + bytes([shade]) * (width * 3) for _ in range(height))
    chunk = lambda kind, data: struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b""))


STUB_FFMPEG = r'''#!/usr/bin/env python3
import sys
args = sys.argv[1:]
if "image2" in args:
    pattern = args[-1]
    for i in (1, 2):
        open(pattern.replace("%06d", "%06d" % i), "wb").write(b"frame")
else:
    open(args[-1], "wb").write(b"stub video " + " ".join(args).encode())
'''
STUB_TESSERACT = '''#!/bin/sh
printf '%s\\n' "${STUB_OCR_TEXT:-Overview Sessions Files Settings}"
'''


class Lab(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="footage-test-")
        self.footage = os.path.join(self.tmp, "footage")
        os.makedirs(os.path.join(self.footage, "raw", "J1"))
        self.bin = os.path.join(self.tmp, "bin")
        os.makedirs(self.bin)
        for name, text in (("ffmpeg", STUB_FFMPEG), ("tesseract", STUB_TESSERACT)):
            path = os.path.join(self.bin, name)
            with open(path, "w") as f:
                f.write(text)
            os.chmod(path, 0o755)
        self.private = self.write("private-deny.txt", "internal-host    lab-node-\\d\n", mode=0o600)
        self.values = self.write("values.txt", "setup_token=%s\n" % VALUE, mode=0o600)
        self.env = dict(os.environ, PATH=self.bin + os.pathsep + os.environ.get("PATH", ""),
                        OLV_RC_DEV_SHA=DEV, OLV_RC_ENTERPRISE_SHA=ENT,
                        FOOTAGE_DENY_PRIVATE=self.private, FOOTAGE_VALUES=self.values)

    def tearDown(self):
        shutil.rmtree(self.tmp)

    def write(self, name, text, mode=0o644):
        path = os.path.join(self.tmp, name)
        with open(path, "w") as f:
            f.write(text)
        os.chmod(path, mode)
        return path

    def run_tool(self, *argv, env=None):
        return subprocess.run(list(argv), capture_output=True, text=True, env=env or self.env, timeout=60)

    def check(self, *files, values=True):
        argv = [sys.executable, "-I", os.path.join(HERE, "redaction-check.py"), "--deny", os.path.join(HERE, "deny-list.txt"),
                "--deny", self.private, "--quarantine", os.path.join(self.footage, "quarantine")]
        return self.run_tool(*(argv + (["--values", self.values] if values else []) + list(files)))

    def raw(self, name, data):
        path = os.path.join(self.footage, "raw", "J1", name)
        with open(path, "wb" if isinstance(data, bytes) else "w") as f:
            f.write(data)
        return path

    def take(self, path, **over):
        take = {"journey": "J1", "step": "3", "surface": "console", "edition": "business", "theme": "light",
                "recorder": "test", "rc": {"dev": DEV, "enterprise": ENT}, "started_at": "2026-11-20T10:00:00Z",
                "ended_at": "2026-11-20T10:02:00Z", "resolution": "3840x2160", "unit": "px", "fps": 60}
        take.update(over)
        with open(path + ".take.json", "w") as f:
            json.dump(take, f)

    def manifest(self, *argv):
        return self.run_tool(sys.executable, "-I", os.path.join(HERE, "manifest.py"), *argv)


# Words of the cast the sample cast of 2026-11-20 replaced: its company, its folder and its people.
RETIRED_CAST = re.compile(r"\b(?:brezo|asesores|contabilidad|ivan|marta|ana|luis|pablo)\b", re.IGNORECASE)


def deny_rules():
    rules = {}
    with open(os.path.join(HERE, "deny-list.txt")) as f:
        for line in f:
            if line.strip() and not line.startswith("#"):
                name, rx = line.split(None, 1)
                rules[name] = re.compile(rx.strip(), re.IGNORECASE)
    return rules


class DenyList(Lab):
    def rules(self):
        return deny_rules()

    def test_shapes(self):
        r = self.rules()
        self.assertTrue(r["email-not-demo"].search("write to someone@example.net"))
        self.assertFalse(r["email-not-demo"].search("emma.carter@larkspur.example and daniel.brooks@mail.larkspur.example"))
        for other in ("x@larkspur.example.com", "seat@other.example", "x@notlarkspur.example", "someone@example.com",
                      "x@larkspurfreight.example"):
            self.assertTrue(r["email-not-demo"].search(other), other)
        self.assertTrue(r["ipv4-outside-docs"].search("server at 10.20.0.5:8443"))
        for fine in ("https://192.0.2.10:8443", "listening on 127.0.0.1:8080", "version 1.0.0", "0.0.0.0"):
            self.assertFalse(r["ipv4-outside-docs"].search(fine), fine)
        self.assertTrue(r["anthropic-key"].search("sk-ant-api03-abcdefgh123"))
        self.assertTrue(r["github-token"].search("ghp_" + "a1" * 12))
        self.assertTrue(r["payment-ids"].search("license lic_bus_0NjsByLHabcdef"))
        self.assertFalse(r["payment-ids"].search("the cus_ prefix"))

    def test_the_launch_charter_is_a_finding(self):
        r = self.rules()
        for shown in ("Gemini CLI", "gemini-cli", "GEMINI_CLI", "gemini cli"):
            self.assertTrue(r["gemini-cli"].search(shown), shown)
        self.assertFalse(r["gemini-cli"].search("Antigravity on the Google team key"))
        for shown in ("Welcome to Olivares.AI", "Olivares Labs", "olivares  labs"):
            self.assertTrue(r["brand-misspelled"].search(shown), shown)
        for fine in ("Olivares AI Community", "https://olivares.ai/docs", "licenses-sandbox.olivares.ai", "olivares.ai"):
            self.assertFalse(r["brand-misspelled"].search(fine), fine)
        for shown in ("Olivares AI 0.9", "upgrade from v0.9", "0.9.3"):
            self.assertTrue(r["release-0.9"].search(shown), shown)
        for fine in ("$0.90 today", "$0.9", "10.9 GB", "0.95", "version 1.0.0", "192.0.2.10"):
            self.assertFalse(r["release-0.9"].search(fine), fine)
        for shown in ("US$190 a year", "$19/mo", "$99 per month", "$990 a year"):
            self.assertTrue(r["product-price"].search(shown), shown)
        for fine in ("$6.84 today", "$1.42", "$190.25 spent", "$19.40 this week"):
            self.assertFalse(r["product-price"].search(fine), fine)

    def test_issue_numbers_candidate_tags_emojis_and_control_are_findings(self):
        r = self.rules()
        h = "#"
        for shown in (f"Fixes {h}8354", f"see {h}123", f"({h}45678)", f"{h}4969."):
            self.assertTrue(r["bare-issue-ref"].search(shown), shown)
        for fine in (f"color {h}12", f"{h}123456", f"item{h}1234", f"https://example.com/{h}1234", "Step 4 of 9"):
            self.assertFalse(r["bare-issue-ref"].search(fine), fine)
        for shown in ("Olivares AI 1.0.0-rc.4", "Olivares AI 1.0-rc.4", "v2.3-rc.11"):
            self.assertTrue(r["rc-tag"].search(shown), shown)
        for fine in ("version 1.0.0", "1.0-release", "rc 0"):
            self.assertFalse(r["rc-tag"].search(fine), fine)
        for shown in ("Ready \U0001F680", "✅ done", "⚠ warning", "\U0001F642"):
            self.assertTrue(r["emoji"].search(shown), shown)
        for fine in ("Olivares AI — Larkspur Freight · $6.84 «ok» ½ ×2 → next", "日本語 中文 한국어"):
            self.assertFalse(r["emoji"].search(fine), fine)
        for shown in ("Control coverage", "AI control plane", "dual-control", "the control"):
            self.assertTrue(r["control-wording"].search(shown), shown)
        for fine in ("controls", "controlled", "remotecontrol", "Sessions and AI tools"):
            self.assertFalse(r["control-wording"].search(fine), fine)

    def test_the_retired_cast_is_a_finding(self):
        # The sample cast of 2026-11-20 is the only one: an address of the cast it replaced is on screen by mistake.
        r = self.rules()
        for retired in ("marta@brezo.example", "ana@mail.brezo.example"):
            self.assertTrue(r["email-not-demo"].search(retired), retired)


class Redaction(Lab):
    def test_clean_text_passes_and_gets_a_report(self):
        path = self.raw("ok.log", "Emma Carter signed in as emma.carter@larkspur.example from 192.0.2.10\n")
        out = self.check(path)
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        report = json.load(open(path + ".redaction.json"))
        self.assertEqual(report["result"], "pass")
        self.assertEqual(report["values"], 1)

    def test_finding_quarantines_and_never_prints_the_match(self):
        path = self.raw("bad.log", "connected to lab-node-3 as someone@realmail.com\n")
        self.take(path)
        out = self.check(path)
        self.assertEqual(out.returncode, 1)
        self.assertFalse(os.path.exists(path))
        moved = os.path.join(self.footage, "quarantine", "bad.log")
        self.assertTrue(os.path.exists(moved) and os.path.exists(moved + ".take.json"))
        report = json.load(open(moved + ".redaction.json"))
        self.assertEqual({f["rule"] for f in report["findings"]}, {"internal-host", "email-not-demo"})
        self.assertNotIn("realmail", out.stdout + json.dumps(report))
        self.assertNotIn("lab-node-3", out.stdout + json.dumps(report))

    def test_value_typed_one_keystroke_per_event_is_found_in_a_cast(self):
        events = [[0.1 * i, "o", ch] for i, ch in enumerate(VALUE)]
        cast = json.dumps({"version": 2, "width": 120, "height": 34}) + "\n" + "".join(json.dumps(e) + "\n" for e in events)
        path = self.raw("typed.cast", cast)
        out = self.check(path)
        self.assertEqual(out.returncode, 1, out.stdout)
        self.assertIn("value:setup_token in cast output", out.stdout)
        self.assertNotIn(VALUE, out.stdout)

    def test_value_hidden_by_colour_codes_is_found(self):
        cast = json.dumps({"version": 2, "width": 120, "height": 34}) + "\n" + json.dumps(
            [0.1, "o", "Token: \x1b[1m" + VALUE[:6] + "\x1b[0m" + VALUE[6:] + "\r\n"]) + "\n"
        self.assertEqual(self.check(self.raw("sgr.cast", cast)).returncode, 1)

    def test_json_escaped_and_base64_values_in_a_har(self):
        import base64
        har = json.dumps({"log": {"entries": [{"response": {"content": {"text": json.dumps({"t": VALUE})}}}]}})
        self.assertEqual(self.check(self.raw("a.har", har)).returncode, 1)
        self.assertEqual(self.check(self.raw("b.json", '{"h": "%s"}' % base64.b64encode(VALUE.encode()).decode())).returncode, 1)

    def test_video_is_read_by_ocr_frame_by_frame(self):
        path = self.raw("take.mkv", b"video")
        out = self.check(path)
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        # Three frames a second unless told otherwise: the launch plan's OCR rate.
        self.assertEqual(json.load(open(path + ".redaction.json"))["ocr"], {"frames": 2, "fps": 3.0})
        self.env["STUB_OCR_TEXT"] = "Setup token " + VALUE[:8] + " " + VALUE[8:]
        out = self.check(path)
        self.assertEqual(out.returncode, 1)
        self.assertIn("frame at 0.0 s", out.stdout)

    def test_could_not_look_is_quarantined_with_status_3(self):
        out = self.check(self.raw("blob.bin", b"\x00\x01"))
        self.assertEqual(out.returncode, 3)
        self.assertTrue(os.path.exists(os.path.join(self.footage, "quarantine", "blob.bin")))
        self.env["PATH"] = "/usr/bin:/bin"  # no ocr tools: a video cannot be looked at
        if not shutil.which("tesseract", path=self.env["PATH"]):
            self.assertEqual(self.check(self.raw("v.mp4", b"x")).returncode, 3)

    def test_unreadable_file_is_quarantined_not_a_crash(self):
        if os.geteuid() == 0:
            self.skipTest("root reads every file")
        path = self.raw("locked.log", "fine")
        os.chmod(path, 0)
        out = self.check(path, self.raw("next.log", "fine"))
        self.assertEqual(out.returncode, 3, out.stdout + out.stderr)
        moved = os.path.join(self.footage, "quarantine", "locked.log")
        self.assertTrue(os.path.exists(moved) and not os.path.exists(path))
        self.assertEqual(json.load(open(moved + ".redaction.json"))["result"], "could-not-look")
        nxt = os.path.join(self.footage, "raw", "J1", "next.log.redaction.json")
        self.assertEqual(json.load(open(nxt))["result"], "pass")  # the files after it are still checked

    def test_a_value_in_a_sidecar_fails_the_file(self):
        path = self.raw("take.log", "fine")
        with open(path + ".markers.json", "w") as f:
            json.dump([{"t_ms": 5, "label": "error typed " + VALUE}], f)
        out = self.check(path)
        self.assertEqual(out.returncode, 1, out.stdout)
        self.assertIn("sidecar .markers.json", out.stdout)
        self.assertNotIn(VALUE, out.stdout)

    def test_typed_value_is_found_when_input_events_interleave_with_echo(self):
        events = []
        for i, ch in enumerate(VALUE):
            events += [[0.1 * i, "i", ch], [0.1 * i + 0.01, "o", ch]]
        cast = json.dumps({"version": 2, "width": 120, "height": 34}) + "\n" + "".join(json.dumps(e) + "\n" for e in events)
        self.assertEqual(self.check(self.raw("echo.cast", cast)).returncode, 1)

    def test_a_finding_wins_over_could_not_look(self):
        out = self.check(self.raw("blob.bin", b"\x00"), self.raw("bad.txt", "lab-node-1"))
        self.assertEqual(out.returncode, 1)

    def test_values_readable_by_others_are_refused(self):
        os.chmod(self.values, 0o644)
        out = self.check(self.raw("ok.log", "fine"))
        self.assertEqual(out.returncode, 2)
        self.assertIn("chmod 600", out.stderr)
        self.assertNotIn(VALUE, out.stderr)

    def test_dry_run_writes_nothing(self):
        path = self.raw("ok.log", "fine")
        out = self.check(path, "--dry-run")
        self.assertEqual(out.returncode, 0)
        self.assertEqual(json.loads(out.stdout)["files"][0]["kind"], "text")
        self.assertFalse(os.path.exists(path + ".redaction.json"))


class Manifest(Lab):
    def test_add_writes_one_line_with_hash_and_rc(self):
        path = self.raw("t.mkv", b"video")
        self.take(path)
        self.assertEqual(self.check(path).returncode, 0)
        m = os.path.join(self.footage, "manifest.jsonl")
        out = self.manifest("add", "--manifest", m, path)
        self.assertEqual(out.returncode, 0, out.stderr)
        line = json.loads(open(m).read())
        self.assertEqual((line["journey"], line["step"], line["surface"], line["edition"]), ("J1", "3", "console", "business"))
        self.assertEqual(line["rc"], {"dev": DEV, "enterprise": ENT})
        self.assertTrue(line["shipped"])
        self.assertEqual(line["redaction"]["result"], "pass")
        self.assertEqual(len(line["sha256"]), 64)
        self.assertEqual(self.manifest("verify", "--manifest", m).returncode, 0)
        with open(path, "ab") as f:
            f.write(b"x")
        self.assertEqual(self.manifest("verify", "--manifest", m).returncode, 1)

    def test_refusals(self):
        m = os.path.join(self.footage, "manifest.jsonl")
        path = self.raw("t.mkv", b"video")
        self.take(path)
        out = self.manifest("add", "--manifest", m, path)
        self.assertEqual(out.returncode, 1)
        self.assertIn("no redaction report", out.stderr)
        self.check(path)
        with open(path, "ab") as f:
            f.write(b"edited")
        self.assertIn("changed after its redaction check", self.manifest("add", "--manifest", m, path).stderr)
        path2 = self.raw("u.mkv", b"video")
        self.take(path2, rc={"dev": "main", "enterprise": ENT}, journey="J10", edition="enterprise")
        self.check(path2)
        err = self.manifest("add", "--manifest", m, path2).stderr
        for sentence in ("journey must be", "edition must be", "rc.dev must be"):
            self.assertIn(sentence, err)
        self.assertFalse(os.path.exists(m))

    def test_quarantined_file_gets_an_unshipped_line_and_dry_run_writes_nothing(self):
        path = self.raw("bad.txt", "lab-node-2")
        self.take(path)
        self.check(path)
        moved = os.path.join(self.footage, "quarantine", "bad.txt")
        m = os.path.join(self.footage, "manifest.jsonl")
        out = self.manifest("add", "--dry-run", "--manifest", m, moved)
        self.assertFalse(json.loads(out.stdout)["shipped"])
        self.assertFalse(os.path.exists(m))


class Cli(Lab):
    def script(self, text):
        return self.write("steps.txt", text)

    def record(self, *extra, env=None):
        return self.run_tool("bash", os.path.join(HERE, "cli-record.sh"), "--journey", "J1", "--step", "2", "--edition",
                             "community", "--script", self.script("line printf 'hello %s\\n' \"$USER\"\nline env | sort\n"),
                             "--footage", self.footage, *extra, env=env)

    def test_dry_run_prints_the_command(self):
        out = self.record("--dry-run")
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertIn("capture-ptydrive.py", out.stdout)
        self.assertIn("--cols 120 --rows 34", out.stdout)
        self.assertIn("env -i", out.stdout)
        self.assertEqual(os.listdir(os.path.join(self.footage, "raw", "J1")), [])

    def test_real_pty_take_is_checked_and_listed_without_the_callers_secrets(self):
        env = dict(self.env, CALLER_TOKEN="caller-secret-" + "9" * 12, HOME=self.tmp)
        out = self.record(env=env)
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        casts = [n for n in os.listdir(os.path.join(self.footage, "raw", "J1")) if n.endswith(".cast")]
        self.assertEqual(len(casts), 1)
        text = open(os.path.join(self.footage, "raw", "J1", casts[0])).read()
        self.assertIn("hello daniel.brooks", text)
        self.assertIn("daniel.brooks@larkspur-ws", text)
        self.assertNotIn("caller-secret", text)
        self.assertNotIn("FOOTAGE_VALUES", text)
        header = json.loads(text.splitlines()[0])
        self.assertEqual((header["width"], header["height"]), (120, 34))
        line = json.loads(open(os.path.join(self.footage, "manifest.jsonl")).read())
        self.assertEqual((line["surface"], line["resolution"], line["unit"], line["shipped"]), ("cli", "120x34", "cells", True))

    def test_names_that_are_not_plain_are_refused(self):
        for flag, bad in (("--journey", "../../etc"), ("--user", "x'; touch pwned; '"), ("--host", "a/b")):
            argv = ["bash", os.path.join(HERE, "cli-record.sh"), "--journey", "J1", "--step", "2", "--edition", "community",
                    "--script", self.script("line true\n"), "--footage", self.footage, flag, bad, "--dry-run"]
            out = self.run_tool(*argv)
            self.assertEqual(out.returncode, 2, (flag, out.stdout))

    def test_a_caller_without_home_is_refused_and_told_what_is_missing(self):
        # check-unbound-env.sh found `"HOME=$HOME"` here: under `set -u` a runner without $HOME died on a bare
        # «HOME: unbound variable» (rc 1) in the middle of the script. The refusal is the script's own, like the others.
        env = dict(self.env)
        env.pop("HOME", None)
        out = self.record("--dry-run", env=env)
        self.assertEqual(out.returncode, 2, out.stdout + out.stderr)
        self.assertIn("cli-record: HOME is not set", out.stderr)
        self.assertEqual(os.listdir(os.path.join(self.footage, "raw", "J1")), [])

    def test_missing_rc_refuses_before_recording(self):
        env = dict(self.env)
        del env["OLV_RC_DEV_SHA"]
        out = self.record(env=env)
        self.assertEqual(out.returncode, 2)
        self.assertEqual(os.listdir(os.path.join(self.footage, "raw", "J1")), [])


class FakeQMP(threading.Thread):
    """Answers qmp_capabilities and screendump; the screen changes every fifth dump, PNG only."""

    def __init__(self, path, png_supported=True):
        super().__init__(daemon=True)
        self.server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.server.bind(path)
        self.server.listen(1)
        self.dumps = 0
        self.png_supported = png_supported

    def run(self):
        conn, _ = self.server.accept()
        conn.sendall(b'{"QMP": {"version": {}, "capabilities": []}}\n')
        buf = b""
        while True:
            data = conn.recv(4096)
            if not data:
                return
            buf += data
            while b"\n" in buf:
                line, buf = buf.split(b"\n", 1)
                msg = json.loads(line)
                reply = {"return": {}}
                if msg["execute"] == "screendump":
                    a = msg["arguments"]
                    if a.get("format") == "png" and not self.png_supported:
                        reply = {"error": {"class": "GenericError", "desc": "Parameter 'format' is unexpected"}}
                    else:
                        shade = (40 * (self.dumps // 5)) % 256
                        with open(a["filename"], "wb") as f:
                            f.write(png(1280, 720, shade) if a.get("format") == "png" else b"P6\n1024 768\n255\n" + bytes([shade]) * 9)
                        self.dumps += 1
                conn.sendall(b'{"event": "NOISE"}\n' + json.dumps(reply).encode() + b"\n")


class VmScreen(Lab):
    def record(self, qmp, *extra):
        return self.run_tool(sys.executable, "-I", os.path.join(HERE, "vm-screen-record.py"), "--qmp", qmp, "--journey", "J1",
                             "--step", "1", "--edition", "business", "--footage", self.footage, "--fps", "20", *extra)

    def test_dry_run(self):
        out = self.record("/nonexistent.sock", "--dry-run")
        self.assertEqual(out.returncode, 0, out.stderr)
        plan = json.loads(out.stdout)
        self.assertIn("libx264rgb", plan["encode"])
        self.assertIn("flags=neighbor", " ".join(plan["encode"]))
        self.assertIn("pad=3840:2160", " ".join(plan["encode"]))

    def test_a_journey_that_is_a_path_is_refused(self):
        out = self.run_tool(sys.executable, "-I", os.path.join(HERE, "vm-screen-record.py"), "--qmp", "/x.sock", "--journey",
                            "../J1", "--step", "1", "--edition", "business", "--footage", self.footage, "--dry-run")
        self.assertEqual(out.returncode, 2)

    def test_grab_keeps_only_changed_frames_and_stops_at_the_login_prompt(self):
        sock = os.path.join(self.tmp, "qmp.sock")
        fake = FakeQMP(sock)
        fake.start()
        serial = self.write("serial.log", "booting\n")
        threading.Timer(0.6, lambda: open(serial, "a").write("\nolivares login: ")).start()
        out = self.record(sock, "--until-serial", serial, "--max-seconds", "20")
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        videos = [n for n in os.listdir(os.path.join(self.footage, "raw", "J1")) if n.endswith(".mkv")]
        self.assertEqual(len(videos), 1)
        take = json.load(open(os.path.join(self.footage, "raw", "J1", videos[0] + ".take.json")))
        self.assertEqual(take["measured"]["guest_modes"], ["1280x720"])
        self.assertLess(take["measured"]["distinct_frames"], fake.dumps)
        self.assertGreater(fake.dumps, 40)  # the 3 s kept after the prompt
        line = json.loads(open(os.path.join(self.footage, "manifest.jsonl")).read())
        self.assertEqual((line["surface"], line["resolution"], line["fps"], line["shipped"]), ("server", "3840x2160", 30, True))
        self.assertFalse(os.listdir(os.path.join(self.footage, "tmp")))

    def test_old_qemu_falls_back_to_ppm_and_listing_durations_cover_the_take(self):
        sock = os.path.join(self.tmp, "qmp.sock")
        FakeQMP(sock, png_supported=False).start()
        out = self.record(sock, "--max-seconds", "1.2", "--no-encode")
        self.assertEqual(out.returncode, 0, out.stderr)
        listing = [os.path.join(self.footage, "tmp", n) for n in os.listdir(os.path.join(self.footage, "tmp")) if n.endswith(".txt")][0]
        with open(listing) as f:
            text = f.read()
        self.assertIn(".ppm'", text)
        total = sum(float(x) for x in re.findall(r"^duration ([\d.]+)$", text, re.M))
        self.assertAlmostEqual(total, 1.2, delta=0.3)


@unittest.skipUnless(shutil.which("node"), "node is not installed")
class Console(Lab):
    def test_dry_run_plan(self):
        out = self.run_tool("node", os.path.join(HERE, "console-record.mjs"), "--journey", "J6", "--step", "2", "--edition",
                            "business", "--theme", "dark", "--steps", "x.mjs", "--footage", self.footage, "--dry-run")
        self.assertEqual(out.returncode, 0, out.stderr)
        plan = json.loads(out.stdout)
        self.assertIn("3840x2160x24", plan["xvfb"])
        self.assertIn("--force-device-scale-factor=2", plan["chromium"])
        self.assertIn("--kiosk", plan["chromium"])
        self.assertEqual(plan["expect"], {"innerWidth": 1920, "innerHeight": 1080, "devicePixelRatio": 2})
        ff = " ".join(plan["ffmpeg"])
        for part in ("-f x11grab", "-draw_mouse 0", "-framerate 60", "-video_size 3840x2160", "libx264rgb", "-qp 0"):
            self.assertIn(part, ff)
        self.assertTrue(plan["output"].endswith(".mkv") and "/raw/J6/J6-s2-console-business-dark-" in plan["output"])

    def test_refuses_a_journey_that_is_a_path(self):
        out = self.run_tool("node", os.path.join(HERE, "console-record.mjs"), "--journey", "../J6", "--step", "2", "--edition",
                            "business", "--steps", "x.mjs", "--footage", self.footage, "--dry-run")
        self.assertEqual(out.returncode, 2)

    def test_refuses_an_unknown_edition(self):
        out = self.run_tool("node", os.path.join(HERE, "console-record.mjs"), "--journey", "J6", "--step", "2", "--edition",
                            "enterprise", "--steps", "x.mjs", "--footage", self.footage, "--dry-run")
        self.assertEqual(out.returncode, 2)


class Seed(Lab):
    def seed(self, *extra):
        return self.run_tool(sys.executable, "-I", os.path.join(HERE, "seed-folders.py"), "--out", os.path.join(self.tmp, "s"), *extra)

    def test_folders_pdfs_repository_and_sql(self):
        sql = os.path.join(self.tmp, "finance.sql")
        out = self.seed("--sql", sql)
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertIn("Q4 2026 total with sales tax: 4856.54 USD", out.stdout)
        root = os.path.join(self.tmp, "s")
        self.assertEqual(sorted(os.listdir(root)), ["finance-reports", "legal-contracts", "operations-runbooks", "platform-api"])
        pdfs = sorted(n for n in os.listdir(os.path.join(root, "finance-reports")) if n.endswith(".pdf"))
        self.assertEqual(len(pdfs), 3)
        data = open(os.path.join(root, "finance-reports", pdfs[0]), "rb").read()
        self.assertIn(b"Bill to: Larkspur Freight, billing@larkspur.example", data)
        self.assertTrue(data.startswith(b"%PDF-1.4") and data.rstrip().endswith(b"%%EOF"))
        xref = int(re.search(rb"startxref\n(\d+)", data).group(1))
        self.assertEqual(data[xref:xref + 4], b"xref")
        for number in re.findall(rb"(\d{10}) 00000 n", data):
            self.assertRegex(data[int(number):int(number) + 12].decode(), r"^\d+ 0 obj")
        log = subprocess.run(["git", "-C", os.path.join(root, "platform-api"), "log", "--format=%an <%ae>"],
                             capture_output=True, text=True, env=dict(os.environ, GIT_CONFIG_GLOBAL=os.devnull)).stdout.split("\n")
        self.assertEqual([l for l in log if l], ["Noah Bennett <noah.bennett@larkspur.example>"] * 3)
        self.assertIn("CREATE TABLE invoices", open(sql).read())
        # The cast is American: prices and sales tax in US dollars.
        self.assertTrue(open(os.path.join(root, "finance-reports", "price-list.csv")).read().startswith("item,unit_price_usd\n"))
        self.assertIn(b"Sales tax 8%", data)
        self.assertNotIn(b"EUR", data)
        self.assertEqual(self.seed().returncode, 1)  # written once
        texts = [os.path.join(dp, n) for dp, _, ns in os.walk(root) if ".git" not in dp for n in ns if n.endswith((".md", ".csv"))]
        self.assertEqual(self.check(*texts, values=False).returncode, 0)

    def test_every_seeded_word_is_of_the_one_cast(self):
        sql = os.path.join(self.tmp, "finance.sql")
        self.assertEqual(self.seed("--sql", sql).returncode, 0)
        root = os.path.join(self.tmp, "s")
        rules = deny_rules()
        seen = []
        files = [sql] + [os.path.join(dp, n) for dp, _, ns in os.walk(root) if os.sep + ".git" not in dp for n in ns]
        self.assertGreater(len(files), 10)
        for name in files:
            text = open(name, "rb").read().decode("latin-1")
            seen += re.findall(r"[a-z0-9._%+-]+@[a-z0-9.-]+", text, re.IGNORECASE)
            self.assertIsNone(rules["email-not-demo"].search(text), name)
            self.assertIsNone(RETIRED_CAST.search(text), name)
        self.assertIn("billing@larkspur.example", seen)


if __name__ == "__main__":
    unittest.main()
