#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""scan-secrets.py reports every secret gitleaks alone passes over. Needs gitleaks 8.30.1: a missing one fails, never skips.

Every secret here is made up and assembled at run time, so that this file holds none."""
import base64
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import tomllib
import unittest

SCRIPT = Path(__file__).with_name("scan-secrets.py")
SPEC = importlib.util.spec_from_file_location("scan_secrets", SCRIPT)
scan_secrets = importlib.util.module_from_spec(SPEC)
sys.dont_write_bytecode = True
SPEC.loader.exec_module(scan_secrets)
BODY = "A1b2C3d4E5F6g7H8i9J0k1L2m3N4o5P6q7R8"


def token(number=0, end=""):
    """A made-up GitHub token. The number makes it another one."""
    return "gh" + "p_" + BODY[:36 - 6 - len(end)] + f"{number:06d}" + end


def digest(text):
    return hashlib.sha256(text.encode()).hexdigest()


class ScanSecrets(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="test-scan-secrets-")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.files = self.root / "files"
        self.files.mkdir()
        self.report = self.root / "report.json"

    def put(self, name, data):
        path = self.files / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data if isinstance(data, bytes) else data.encode())

    def run_script(self, *args, env=None):
        return subprocess.run([sys.executable, "-IB", str(SCRIPT), *map(str, args)], capture_output=True, text=True, env=env, timeout=300)

    def found(self, config=None):
        extra = ("--config", config) if config else ()
        run = self.run_script("--source", self.files, "--report", self.report, *extra)
        self.assertIn(run.returncode, (0, 1), run.stderr)
        findings = json.loads(self.report.read_text())
        self.assertEqual(run.returncode, 1 if findings else 0, run.stderr)
        return findings

    def test_a_secret_at_the_end_of_any_piece_is_reported_once_and_on_its_line(self):
        want = {}
        fillers = (b"plain prose that names nothing\n", b"x" * 50, b"a line\n\nanother paragraph of text\n", b"word " * 9)
        for kind, filler in enumerate(fillers):
            # The ends of gitleaks' own pieces (100,000 and 125,000 and their multiples) and of the blocks of this script.
            for base in (100_000, 125_000, 83_614, 200_000, 183_612, 250_000):
                for shift in range(-57, 6, 9):
                    secret = token(len(want))
                    data = bytearray((filler * (320_000 // len(filler) + 1))[:320_000])
                    at = base + shift
                    data[at - 1:at + len(secret) + 1] = b" " + secret.encode() + b" "
                    name = f"d{kind}/{base}{shift:+d}.txt"
                    self.put(name, bytes(data))
                    want[digest(secret)] = (name, data.count(b"\n", 0, at) + 1)
        findings = self.found()
        self.assertEqual({f["SecretSHA256"]: (f["File"], f["StartLine"]) for f in findings}, want)
        self.assertEqual(len(findings), len(want))

    def test_a_secret_with_false_or_null_in_it_is_reported(self):
        secrets = [token(1, "false" + "Zz9"), token(2, "null"), token(3, "NULL"), "gh" + "p_" + "true" + BODY[:32]]
        self.put("settings.env", "".join(f"TOKEN={s}\n" for s in secrets))
        self.assertEqual({f["SecretSHA256"] for f in self.found()}, set(map(digest, secrets)))

    def test_no_name_and_no_first_bytes_keep_a_file_from_being_read(self):
        names = ("go.sum", "go.mod", "a.svg", "vendor/github.com/x/y.go", "node_modules/a/b.js", "package-lock.json", "gitleaks.toml",
                 "a.pdf", "a.exe", "lib/python3.12/x.py", "a.socket")
        for number, name in enumerate(names):
            self.put(name, f"token = {token(number)}\n")
        for number, magic in enumerate((b"%PDF-1.7\n", b"MZ\x90\0", b"\x7fELF\x02\x01\x01\0", b"PK\x03\x04", b"\x1f\x8b\x08\0", b"\x89PNG\r\n\x1a\n")):
            self.put(f"magic-{number}", magic + b"\n" + token(100 + number).encode() + b"\n")
        findings = self.found()
        self.assertEqual(len(findings), len(names) + 6, sorted(f["File"] for f in findings))

    def test_a_name_that_holds_an_archive_extension_does_not_keep_a_file_from_being_read(self):
        # Every extension of the archive library in gitleaks 8.30.1. It skips a file whose name holds one anywhere.
        extensions = (".7z", ".br", ".bz2", ".gz", ".lz", ".lz4", ".mz", ".rar", ".s2", ".sz", ".tar", ".tar.gz", ".xz", ".zip", ".zst", ".zz")
        names = ["src/message.broker.go", "service.browser.ts", "docs.tar/readme.md", ".gitleaksignore", "a/.gitleaksignore"]
        names += [f"end{e}" for e in extensions] + [f"mid{e}rest.txt" for e in extensions] + [f"UP{e.upper()}" for e in extensions]
        for number, name in enumerate(names):
            self.put(name, f"first\ntoken = {token(number)}\n")
        self.assertEqual({f["SecretSHA256"]: (f["File"], f["StartLine"]) for f in self.found()},
                         {digest(token(number)): (name, 2) for number, name in enumerate(names)})

    def test_two_names_that_would_be_one_in_the_copy_are_not_a_clean_scan(self):
        self.put("a.gz", "nothing\n")
        self.put("a._gz", "nothing\n")
        run = self.run_script("--source", self.files, "--report", self.report)
        self.assertEqual(run.returncode, 2, run.stderr)
        self.assertIn("two files", run.stderr)

    def test_a_secret_in_a_long_base64_text_is_reported_wherever_it_is(self):
        # gitleaks decodes base64 text, which must start at a multiple of four characters from where it really starts.
        want = {}
        for before in range(0, 4):
            for at in range(1_000, 296_000, 9_800 + before):
                secret = token(len(want))
                plain = bytearray((b"plain words of a page. " * 13_100)[:300_000])
                plain[at:at + len(secret) + 2] = b" " + secret.encode() + b" "
                name = f"{before}/{at}.txt"
                self.put(name, "data:" + "x" * before + "," + base64.b64encode(bytes(plain)).decode() + "\n")
                want[digest(secret)] = name
        self.assertEqual({f["SecretSHA256"]: f["File"] for f in self.found() if f["RuleID"] == "github-pat"}, want)

    def test_a_public_module_checksum_is_not_a_secret_and_a_secret_beside_it_is(self):
        line = "github.com/example/au" "th v1.2.3 h1:jMKff3w6PgbfSa69GfNg+zN/XLhfXJGnEx3Nl2EsFP0=\n"
        self.put("go.sum", line + line.replace(" h1:", "/go.mod h1:"))
        self.assertEqual(self.found(), [])
        self.put("go.sum", line + f"github.com/example/a v1.2.3 h1:{token()}\n")
        self.assertEqual([f["StartLine"] for f in self.found()], [2])

    def test_nothing_in_the_scanned_files_switches_the_scan_off(self):
        self.put("a.py", f"t = '{token()}'  # gitleaks" + ":allow\n")
        # Line 1 of the file is line 2 of the copy that gitleaks reads.
        self.put(".gitleaksignore", "".join(f"{name}:github-pat:{line}\n" for name in ("a.py", "./a.py") for line in (1, 2)))
        self.put(".gitleaks.toml", '[allowlist]\npaths = [".*"]\n')
        self.assertEqual([(f["File"], f["RuleID"]) for f in self.found()], [("a.py", "github-pat")])

    def test_two_equal_secrets_are_two_findings_and_lines_and_columns_are_those_of_the_file(self):
        self.put("two.txt", f"first\n{token()} {token()}\nlast {token()}\n")
        findings = self.found()
        self.assertEqual([f["StartLine"] for f in findings], [2, 2, 3])
        self.assertNotIn(token(), self.report.read_text())

    def test_a_private_key_with_a_blank_line_is_reported_whole_over_a_cut(self):
        body = "\n".join("MIIEow" "IBAAKCAQEAu1SU1LfVLPHCozMxH2Mo4lgOEePzNm0tRgeLezV6ffAt0gun"[:60] + f"{n:04d}" for n in range(26))
        key = f"-----BEGIN RSA PRIVATE {'KEY'}-----\nProc-Type: 4,ENCRYPTED\n\n{body}\n-----END RSA PRIVATE {'KEY'}-----\n"
        for number, at in enumerate((99_000, 99_900, 124_000)):
            self.put(f"{number}.txt", ("0123456 text\n" * 20_000)[:at] + "\n" + key)
        self.assertEqual(sorted(f["File"] for f in self.found() if f["RuleID"] == "private-key"), ["0.txt", "1.txt", "2.txt"])

    def test_a_configuration_keeps_its_own_rules_and_its_own_allowlist(self):
        config = self.root / "own.toml"
        config.write_text("[extend]\nuseDefault = true # the default rules\n[[allowlists]]\npaths = ['''^docs/a[.]txt$''']\n"
                          f"[[allowlists]]\nregexes = ['''^{token(5)}$''']\n"
                          "[[rules]]\nid = \"own\"\nregex = '''OWN-[0-9]{6}'''\nkeywords = [\"own-\"]\n")
        self.put("docs/a.txt", token(4))
        self.put("b.txt", f"{token(5)}\n{token(6)}\nOWN-123456\n")
        self.assertEqual([(f["File"], f["RuleID"], f["StartLine"]) for f in self.found(config)],
                         [("b.txt", "github-pat", 2), ("b.txt", "own", 3)])
        for text in ("", "[extend]\nuseDefault = false\n", "not [valid"):
            config.write_text(text)
            run = self.run_script("--source", self.files, "--report", self.report, "--config", config)
            self.assertEqual(run.returncode, 2, text)

    def test_the_exceptions_of_an_imported_repository_hold_for_its_own_files_only(self):
        subtree = self.root / "imported"
        subtree.mkdir()
        self.assertEqual(scan_secrets.subtree_allowlists(subtree), "")
        own = subtree / ".gitleaks.toml"
        own.write_text("[extend]\nuseDefault = true\n[[allowlists]]\n  description = \"a \\\"quoted\\\" fixture\"\n"
                       "  targetRules = [\"generic-api-key\"]\n  condition = \"AND\"\n  regexTarget = \"match\"\n"
                       "  paths = [\n    # a comment with ]\n    '''^docs/a\\.txt$|^docs/b\\.txt$''',\n  ]\n"
                       "  regexes = ['''^key[ \\t]*=[ \\t]*\"made-up\"$''']\n")
        [table] = tomllib.loads(scan_secrets.subtree_allowlists(subtree))["allowlists"]
        [original] = tomllib.loads(own.read_text())["allowlists"]
        [path] = table.pop("paths")
        original.pop("paths")
        self.assertEqual(table, original)
        for name, admitted in (("docs/a.txt", True), ("imported/docs/a.txt", True), ("other/docs/a.txt", False),
                               ("docs/a.txt.go", False), ("imported/docs/axtxt", False)):
            with self.subTest(name=name):
                self.assertEqual(bool(re.search(path, name)), admitted)
        # An exception that is not bound to exact files would reach this repository's own.
        for text in ("condition = \"OR\"\npaths = ['''^a$''']", "condition = \"AND\"\nregexes = ['''x''']",
                     "condition = \"AND\"\npaths = ['''a$''']"):
            own.write_text("[[allowlists]]\n" + text + "\n")
            with self.subTest(text=text), self.assertRaises(scan_secrets.CannotLook):
                scan_secrets.subtree_allowlists(subtree)

    def test_a_scan_of_files_takes_no_exception_of_an_imported_repository(self):
        run = self.run_script("--source", self.files, "--report", self.report, "--config", self.root / "own.toml",
                              "--subtree", self.root)
        self.assertEqual(run.returncode, 2)
        self.assertIn("--subtree goes with --write-config", run.stderr)

    def test_what_it_cannot_read_or_run_is_not_a_clean_scan(self):
        self.put("a.txt", "nothing\n")

        def refused(why, **kw):
            run = self.run_script("--source", kw.pop("source", self.files), "--report", self.root / "never.json", **kw)
            self.assertEqual(run.returncode, 2, run.stdout + run.stderr)
            self.assertIn(why, run.stderr)
            self.assertFalse((self.root / "never.json").exists())
        refused("not a directory", source=self.root / "none")
        empty, other, blind = (self.root / n for n in ("empty", "other", "blind"))
        for folder in (empty, other, blind):
            folder.mkdir()
        refused("not on PATH", env=dict(os.environ, PATH=str(empty)))
        # Another version, and one that answers as the right version and reports nothing.
        (other / "gitleaks").write_text("#!/bin/sh\necho 8.29.0\n")
        (blind / "gitleaks").write_text('#!/bin/sh\n[ "$1" = version ] && { echo 8.30.1; exit 0; }\n'
                                        'while [ $# -gt 0 ]; do [ "$1" = --report-path ] && echo "[]" > "$2"; shift; done\n')
        for folder in (other, blind):
            (folder / "gitleaks").chmod(0o755)
        refused("8.30.1 is required", env=dict(os.environ, PATH=f"{other}:{os.environ['PATH']}"))
        refused("secrets planted for it", env=dict(os.environ, PATH=f"{blind}:{os.environ['PATH']}"))
        os.mkfifo(self.files / "pipe")
        refused("special file")
        (self.files / "pipe").unlink()
        if os.geteuid():
            (self.files / "a.txt").chmod(0)
            refused("PermissionError")

    def test_a_scan_that_runs_out_of_time_is_not_a_clean_scan(self):
        # When gitleaks' own time limit expires after it has listed the files, it exits 0 with a partial report.
        self.put("big.txt", "a line of plain text, one of very many in this file\n" * 1_600_000 + token(7) + "\n")
        run = self.run_script("--source", self.files, "--report", self.report, "--timeout", "1")
        self.assertIn(run.returncode, (1, 2), run.stderr)  # 1: a host that reads it all in that second

    def test_task_tools_installs_a_gitleaks_that_says_its_version(self):
        """`go install` alone builds a gitleaks that does not know its version, and the scan refuses that one."""
        tasks = (SCRIPT.parent.parent / "Taskfile.yml").read_text(encoding="utf-8")
        install = [line.strip() for line in tasks.splitlines() if "go install" in line and "gitleaks" in line]
        module, version = "github.com/zricethezav/gitleaks/v8", scan_secrets.VERSION
        self.assertEqual(install, [f'- go install -ldflags "-X={module}/version.Version={version}" {module}@v{version}'])

    def test_the_history_configuration_keeps_the_names_and_not_the_loose_values(self):
        for keep in (False, True):
            target = self.root / f"history-{keep}.toml"
            self.assertEqual(self.run_script("--write-config", target, *(["--keep-paths"] if keep else [])).returncode, 0)
            text = target.read_text()
            self.assertEqual("pnpm-lock" in text, keep)
            self.assertNotIn("^true|false|null$", text)
            self.assertIn("^(?i:true|false|null)$", text)


if __name__ == "__main__":
    unittest.main()
