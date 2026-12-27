#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Tests for the quickstart drill: scripts/quickstart-smoke.sh, how scripts/check-docs-commands.py ends when it is
stopped, and the steps of drills-nightly.yml that run the drill and file its issue. They need no engine and no docker."""

import contextlib
import itertools
import json
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import textwrap
import time
import unittest

ROOT = Path(__file__).resolve().parent.parent
WORKFLOW = ROOT / ".github" / "workflows" / "drills-nightly.yml"

# Stands for check-docs-commands.py: it notes the network it runs in, needs the ports of the pages when a test says
# so, and gives the answer the test asks for.
CHECK = """
import os, socket, sys
mode = "CLEAN" if "--clean-systems" in sys.argv else "PAGES"
with open(os.environ["SEEN"], "a") as fh:
    print(mode, os.readlink("/proc/self/ns/net"), file=fh)
if mode == "PAGES" and "NEEDS_PORTS" in os.environ:
    for port in (8443, 8444):
        try:
            socket.create_server(("0.0.0.0", port))
        except OSError:
            sys.exit(2)
sys.exit(int(os.environ.get(mode, 0)))
"""

# `task` answers 201 for every failure of a command, and the command's own answer with -x.
TASK = """#!/usr/bin/env bash
echo "the last words of the drill"
[ "$DRILL" = 0 ] || [ "$1" = -x ] || exit 201
exit "$DRILL"
"""

# The issues API: it lists the open issues the test names, and keeps what is posted and where.
CURL = """#!/usr/bin/env bash
case " $* " in
  *" -X POST "*) printf '%s\\n' "${@: -1}" > "$RUNNER_TEMP/posted-to"; cat > "$RUNNER_TEMP/posted" ;;
  *) printf '%s' "$OPEN_ISSUES" ;;
esac
"""


@contextlib.contextmanager
def port_in_use(port):
    """The port is taken in this machine's network: by this test, or by whoever has it already."""
    with socket.socket() as s:
        with contextlib.suppress(OSError):
            s.bind(("0.0.0.0", port))
            s.listen()
        yield


def wait_until(done, seconds=20):
    end = time.time() + seconds
    while not done() and time.time() < end:
        time.sleep(0.05)
    return done()


def running(pid):
    try:
        return Path("/proc/%s/stat" % pid).read_text().rsplit(")", 1)[1].split()[0] != "Z"
    except OSError:
        return False


def step(name):
    """-> (the head of a step of the nightly, with its env; the commands it runs)."""
    text = WORKFLOW.read_text(encoding="utf-8").split("      - name: " + name, 1)[1]
    head, body = text.split("        run: |\n", 1)
    lines = itertools.takewhile(lambda l: not l.strip() or l.startswith(" " * 10), body.split("\n"))
    return head, textwrap.dedent("\n".join(lines))


class Smoke(unittest.TestCase):
    """scripts/quickstart-smoke.sh in a tree of its own, where CHECK stands for the check it runs."""

    def setUp(self):
        self.tree = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (self.tree / "scripts" / "lib").mkdir(parents=True)
        for name in ("quickstart-smoke.sh", "with-loopback-netns.py", "lib/build-bin.sh"):
            shutil.copy(ROOT / "scripts" / name, self.tree / "scripts" / name)
        (self.tree / "scripts" / "check-docs-commands.py").write_text(CHECK)

    def smoke(self, **env):
        seen = self.tree / "seen"
        seen.unlink(missing_ok=True)
        p = subprocess.run(["bash", self.tree / "scripts" / "quickstart-smoke.sh"], capture_output=True, text=True,
                           timeout=60, env={**os.environ, "OLIVARES_BIN": "/bin/true", "SEEN": str(seen), **env})
        return p, dict(line.split() for line in seen.read_text().splitlines())

    def test_the_pages_run_while_another_server_has_their_port(self):
        with port_in_use(8443):
            p, seen = self.smoke(NEEDS_PORTS="1", OLIVARES_DOCS_CLEAN_SYSTEMS="1")
        if "running in host network namespace" in p.stderr:
            self.skipTest("this system gives no private network: " + p.stderr.strip())
        self.assertEqual(p.returncode, 0, p.stderr)
        here = os.readlink("/proc/self/ns/net")
        self.assertNotEqual(seen["PAGES"], here)
        self.assertEqual(seen["CLEAN"], here, "the clean systems need docker and this machine's network")

    def test_a_failed_block_wins_over_a_part_that_could_not_look(self):
        for pages, clean, want in ((0, None, 0), (1, None, 1), (2, None, 2), (125, None, 2), (143, None, 2),
                                   (0, 0, 0), (0, 1, 1), (2, 1, 1), (1, 2, 1), (0, 2, 2)):
            with self.subTest(pages=pages, clean=clean):
                both = {} if clean is None else {"CLEAN": str(clean), "OLIVARES_DOCS_CLEAN_SYSTEMS": "1"}
                p, seen = self.smoke(PAGES=str(pages), **both)
                self.assertEqual(p.returncode, want, p.stderr)
                self.assertEqual("CLEAN" in seen, clean is not None)


class StoppedCheck(unittest.TestCase):
    # A command that is running, and a server that the check waits for; a hang-up does not end it, nor the engine.
    COMMAND = "```bash\nsh -c 'echo $$ > %s; exec sleep 600'\necho $$ > %s\n```\n"
    SERVER = "<!-- olv-check: background -->\n```bash\ntrap '' HUP; echo $BASHPID > %s; exec sleep 600\n```\n"

    def test_a_stopped_check_says_so_and_leaves_nothing(self):
        for page, stop in ((self.COMMAND, signal.SIGTERM), (self.COMMAND, signal.SIGINT), (self.COMMAND, signal.SIGHUP),
                           (self.SERVER, signal.SIGTERM)):
            with self.subTest(page=page, stop=stop.name), tempfile.TemporaryDirectory() as tmp:
                scratch, pid = Path(tmp, "scratch"), Path(tmp, "pid")
                scratch.mkdir()
                Path(tmp, "page.md").write_text(page.replace("%s", str(pid)))
                command = [sys.executable, "-I", ROOT / "scripts" / "check-docs-commands.py", "--bin", "/bin/true",
                           "--pages-root", tmp, "page.md"]
                if page == self.SERVER:  # the check needs its ports to be free
                    command = [sys.executable, "-I", ROOT / "scripts" / "with-loopback-netns.py", "--"] + command
                check = subprocess.Popen(command, env={**os.environ, "OLIVARES_EXEC_TMPDIR": str(scratch)}, text=True,
                                         stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
                try:
                    wait_until(lambda: check.poll() is not None or pid.exists() and pid.read_text())
                    check.send_signal(stop)
                    _, said = check.communicate(timeout=60)
                    if "is in use on this machine" in said:
                        self.skipTest("this system gives no private network, and a port of the pages is in use")
                    left = running(pid.read_text().strip())
                finally:
                    check.kill()
                    if pid.exists() and running(pid.read_text().strip()):
                        os.kill(int(pid.read_text()), signal.SIGKILL)
                self.assertEqual(check.returncode, 2, said)
                self.assertIn("COULD NOT LOOK: stopped by " + stop.name, said)
                self.assertFalse(left, "what the page started outlived the check")
                self.assertEqual(os.listdir(scratch), [])


class Nightly(unittest.TestCase):
    """The nightly's own commands: the drill's step, then the step that files its issue with what the first one said."""

    def setUp(self):
        self.tmp = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (self.tmp / "bin").mkdir()
        for name, text in (("task", TASK), ("curl", CURL)):
            (self.tmp / "bin" / name).write_text(text)
            (self.tmp / "bin" / name).chmod(0o755)

    def run_step(self, commands, env):
        p = subprocess.run(["bash", "-e", "-c", commands], capture_output=True, text=True, timeout=60, env={
            **os.environ, "PATH": "%s:%s" % (self.tmp / "bin", os.environ["PATH"]), "RUNNER_TEMP": str(self.tmp), **env})
        self.assertEqual(p.returncode, 0, p.stdout + p.stderr)

    def drill(self, answer):
        """-> the outputs of the drill's step when the drill ends with this answer."""
        out = self.tmp / "outputs"
        out.write_text("")
        self.run_step(step("quickstart contract drill")[1], {"DRILL": str(answer), "GITHUB_OUTPUT": str(out)})
        return dict(line.split("=", 1) for line in out.read_text().splitlines())

    def issue(self, outputs, open_issues=()):
        """-> (where the nightly posts, what it posts) after a drill with these outputs."""
        head, commands = step("open/update tracking issue on any drill failure")
        env = dict.fromkeys(re.findall(r"^          (\w+): ", head, re.M), "")
        env.update((name, outputs.get(key, "")) for name, key in
                   re.findall(r"^          (\w+): \$\{\{ steps\.quickstart\.outputs\.(\w+) \}\}$", head, re.M))
        self.run_step(commands, {**env, "GITHUB_REPOSITORY": "o/r", "OPEN_ISSUES": json.dumps(list(open_issues))})
        return (self.tmp / "posted-to").read_text().strip(), json.loads((self.tmp / "posted").read_text())

    def test_a_good_night_is_not_a_failure(self):
        self.assertEqual(self.drill(0), {"failed": "false"})

    def test_a_command_that_does_not_work_as_written_is_a_failure(self):
        url, posted = self.issue(self.drill(1))
        self.assertTrue(url.endswith("/repos/o/r/issues"), url)
        self.assertEqual(posted["title"], "drills-nightly: quickstart drill failed")
        self.assertIn("FAILED", posted["body"])
        self.assertIn("the last words of the drill", posted["body"])

    def test_a_drill_that_could_not_look_says_so_and_not_failed(self):
        outputs = self.drill(2)
        title = "drills-nightly: quickstart drill could not look"
        _, posted = self.issue(outputs)
        self.assertEqual(posted["title"], title)
        self.assertIn("COULD NOT LOOK", posted["body"])
        self.assertNotIn("FAILED", posted["body"])
        self.assertIn("the last words of the drill", posted["body"])
        # The next such night adds to that issue, and not to the one of a failed page.
        url, posted = self.issue(outputs, ({"number": 6, "title": "drills-nightly: quickstart drill failed"},
                                           {"number": 7, "title": title}))
        self.assertTrue(url.endswith("/issues/7/comments"), url)
        self.assertIn("COULD NOT LOOK", posted["body"])


if __name__ == "__main__":
    unittest.main()
