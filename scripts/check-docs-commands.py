#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The page is the test: extract every command block of the first-hour pages and run exactly
those characters, in order, as the reader would.

Three reviews of the first-hour pages found commands that failed as written, because the
old smoke ran its own arguments and never the page's text. This check reads the pages instead:

  * Every fenced `bash` block of the pages, in page order, is written to a file and `source`d in
    ONE interactive bash on a pseudo-terminal (so `read`, `stty` and prompts behave as for a
    reader), with a fresh HOME and a fresh working directory that holds `bin/olivares` and has
    `olivares` on PATH. Variables, files and the server persist from block to block, as they do
    in a reader's shell.
  * A block that must not run carries a marker with its reason, in the Markdown:
        <!-- olv-check: skip: the reason -->          ({/* ... */} in MDX)
    A block that starts the server and keeps running carries `<!-- olv-check: background -->`.
    A block whose output must contain a text carries `<!-- olv-check: expect: text -->`.
  * A step the reader does in the browser has a declared action, in the page at that step:
        <!-- olv-act: first-admin -->
    Actions are the table ACTIONS below; the check performs what the browser does (the setup
    request with the token the server printed), and nothing else.
  * A placeholder in a command block (`<host>`) must be a declared variable of the check
    (PLACEHOLDERS); an undeclared one fails. The answers to a block's prompts are declared in
    PROMPTS. Nothing is substituted silently.
  * A command that fails (a non-zero status, or any failing command of a block: `set -E` with an
    ERR trap and `pipefail` are on), asks for a permission the reader was not given, or names a
    file the earlier steps did not create, fails the check.

The binary is the one built from this tree (`--bin`); the pages' installer installs the latest
published release, not this tree, so that block is skipped with that reason.

Usage:  scripts/check-docs-commands.py --bin PATH [--pages-root DIR] [PAGE ...]
        scripts/check-docs-commands.py --selftest
Exit:   0 every block ran or was skipped with a reason and passed; 1 a block failed;
        2 could not look (no binary, port busy, bad marker).
"""
import argparse
import os
import pty
import re
import fcntl
import select
import shutil
import signal
import socket
import ssl
import subprocess
import sys
import tempfile
import termios
import time
import urllib.request

PAGES = [
    "start/quickstart.md",
    "tutorials/zero-to-graph.mdx",
    "tutorials/getting-started/single-node.mdx",
]

# Declared variables of the check: what the reader fills in. The check's server listens on this
# machine, so the host the reader would type is the loopback address.
PLACEHOLDERS = {"<host>": "127.0.0.1"}
# The administrator's email and password, typed at the prompts of the page's own blocks.
ADMIN_EMAIL = "admin@check.invalid"
ADMIN_PASSWORD = "correct-horse-battery-staple"
PROMPTS = [("Email: ", ADMIN_EMAIL), ("Password: ", ADMIN_PASSWORD)]
# Ports the page names for the server (`olivares quickstart` listens on every interface).
PORTS = (8443, 8444)

MARK = re.compile(r"^\s*(?:<!--|\{/\*)\s*(olv-check|olv-act)\s*:\s*(.*?)\s*(?:-->|\*/\})\s*$")
EDMARK = re.compile(r"^\s*(?:<!--|\{/\*)\s*olv-edition\s*:.*?(?:-->|\*/\})\s*$")
FENCE = re.compile(r"^(\s*)```([A-Za-z0-9_-]*)\s*$")
PLACEHOLDER = re.compile(r"<([a-z][a-z0-9-]*)>")
DONE = re.compile(r"__OLV_DONE__ (\d+) (\d+)")


class Bad(Exception):
    """A marker or page the check cannot read: exit 2."""


class Block:
    def __init__(self, page, line, lang, text, marks):
        self.page, self.line, self.lang, self.text, self.marks = page, line, lang, text, marks

    @property
    def where(self):
        return "%s:%d" % (self.page, self.line)


def parse(page, raw):
    """Events of one page, in order: ('act', name, where) and ('block', Block)."""
    lines = raw.split("\n")
    events, pending = [], []
    i = 0
    if lines and lines[0].strip() == "---":
        i = 1
        while i < len(lines) and lines[i].strip() != "---":
            i += 1
        i += 1
    while i < len(lines):
        m = MARK.match(lines[i])
        f = FENCE.match(lines[i])
        if EDMARK.match(lines[i]):
            pass  # held by the Go test TestFirstHourPagesMatchThePlacement, not by this runner
        elif m:
            kind, body = m.group(1), m.group(2)
            if kind == "olv-act":
                if not body:
                    raise Bad("%s:%d: olv-act without an action" % (page, i + 1))
                events.append(("act", body, "%s:%d" % (page, i + 1)))
            else:
                pending.append((body, i + 1))
        elif f:
            indent, lang, start = f.group(1), f.group(2), i + 1
            body = []
            i += 1
            while i < len(lines) and not FENCE.match(lines[i]):
                l = lines[i]
                body.append(l[len(indent):] if l.startswith(indent) else l.lstrip())
                i += 1
            events.append(("block", Block(page, start, lang, "\n".join(body) + "\n", pending)))
            pending = []
        elif lines[i].strip():
            if pending:
                raise Bad("%s:%d: an olv-check marker (line %d) is not directly followed by a code block"
                          % (page, i + 1, pending[0][1]))
        i += 1
    if pending:
        raise Bad("%s:%d: an olv-check marker at the end of the page" % (page, pending[0][1]))
    return events


def block_plan(b):
    """('skip', reason) | ('run', {'background': bool, 'expect': [str]}) for a block."""
    skip, background, expect = None, False, []
    for body, line in b.marks:
        if body.startswith("skip"):
            reason = body[4:].lstrip(": ").strip()
            if not reason:
                raise Bad("%s:%d: olv-check skip without a reason" % (b.page, line))
            skip = reason
        elif body == "background":
            background = True
        elif body.startswith("expect:"):
            expect.append(body[len("expect:"):].strip())
        else:
            raise Bad("%s:%d: unknown olv-check marker %r" % (b.page, line, body))
    if skip:
        return ("skip", skip)
    return ("run", {"background": background, "expect": expect})


def substitute(b):
    text = b.text
    for key, val in PLACEHOLDERS.items():
        text = text.replace(key, val)
    left = [m.group(0) for m in PLACEHOLDER.finditer(text)]
    if left:
        raise Bad("%s: placeholder %s is not a declared variable of the check (PLACEHOLDERS)"
                  % (b.where, ", ".join(sorted(set(left)))))
    return text


def exec_ok(directory):
    try:
        os.makedirs(directory, exist_ok=True)
        probe = os.path.join(directory, ".olv-exec-probe.sh")
        with open(probe, "w") as fh:
            fh.write("#!/bin/sh\nexit 0\n")
        os.chmod(probe, 0o755)
        ok = subprocess.run([probe], capture_output=True).returncode == 0
        os.unlink(probe)
        return ok
    except OSError:
        return False


def pick_workdir():
    cands = [os.environ.get("OLIVARES_EXEC_TMPDIR"), os.environ.get("TMPDIR"), "/tmp", "/var/tmp",
             os.path.expanduser("~/.cache")]
    for c in cands:
        if c and exec_ok(c):
            return tempfile.mkdtemp(prefix="olv-docs-cmd.", dir=c)
    raise Bad("no temporary directory allows execution (the engine runs its connector plugins from TMPDIR)")


class Shell:
    """One interactive bash on a pty; blocks are sourced into it."""

    def __init__(self, workdir, binary):
        self.work = workdir
        home = os.path.join(workdir, "home")
        pathbin = os.path.join(workdir, "pathbin")
        os.makedirs(home)
        os.makedirs(pathbin)
        os.makedirs(os.path.join(workdir, "bin"))
        if binary:
            for d in (pathbin, os.path.join(workdir, "bin")):
                os.symlink(os.path.abspath(binary), os.path.join(d, "olivares"))
        env = {
            "HOME": home, "PATH": pathbin + ":" + os.environ.get("PATH", "/usr/bin:/bin"),
            "TERM": "dumb", "LC_ALL": "C", "TMPDIR": os.path.join(workdir, "tmp"),
            "USER": os.environ.get("USER", "check"),
        }
        os.makedirs(env["TMPDIR"])
        master, slave = pty.openpty()
        attrs = termios.tcgetattr(slave)
        attrs[3] &= ~termios.ECHO
        termios.tcsetattr(slave, termios.TCSANOW, attrs)
        self.proc = subprocess.Popen(["bash", "--noprofile", "--norc", "-i"], stdin=slave, stdout=slave,
                                     stderr=slave, cwd=workdir, env=env, close_fds=True,
                                     start_new_session=True,
                                     preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0))
        os.close(slave)
        self.fd = master
        self.buf = ""
        self.servers = []
        init = ("PS1=''; PS2=''; unset PROMPT_COMMAND; bind 'set enable-bracketed-paste off' 2>/dev/null; "
                "set -o pipefail; set -E; __olv_err=0; trap '__olv_err=$?' ERR; echo __OLV_READY__\n")
        os.write(self.fd, init.encode())
        self._until(lambda b: "__OLV_READY__\n" in b.replace("\r", ""), 30, "the shell did not start")

    def _read(self, timeout):
        r, _, _ = select.select([self.fd], [], [], timeout)
        if not r:
            return False
        try:
            data = os.read(self.fd, 65536)
        except OSError:
            return False
        self.buf += data.decode("utf-8", "replace").replace("\r", "")
        return True

    def _until(self, pred, timeout, msg):
        end = time.time() + timeout
        while time.time() < end:
            if pred(self.buf):
                return
            if self.proc.poll() is not None:
                raise Bad("the shell exited: " + msg)
            self._read(0.2)
        raise Bad("timeout: " + msg)

    def run(self, path, timeout=180):
        """Source a block; returns (rc, err, output)."""
        self.buf = ""
        cmd = "__olv_err=0; source %s; __r=$?; echo \"__OLV_DONE__ $__r $__olv_err\"\n" % path
        os.write(self.fd, cmd.encode())
        answered = {}
        end = time.time() + timeout
        while time.time() < end:
            m = DONE.search(self.buf)
            if m:
                out = self.buf[:m.start()]
                self.buf = self.buf[m.end():]
                return int(m.group(1)), int(m.group(2)), out
            self._read(0.2)
            tail = self.buf[-80:]
            for prompt, answer in PROMPTS:
                # one answer per appearance of the prompt
                if tail.endswith(prompt) and self.buf.count(prompt) > answered.get(prompt, 0):
                    os.write(self.fd, (answer + "\n").encode())
                    answered[prompt] = self.buf.count(prompt)
                    break
            if self.proc.poll() is not None:
                raise Bad("the shell exited during the block")
        return 124, 0, self.buf

    def close(self):
        for pid in self.servers:
            try:
                os.killpg(os.getpgid(pid), signal.SIGTERM)
            except (OSError, ProcessLookupError):
                try:
                    os.kill(pid, signal.SIGTERM)
                except OSError:
                    pass
        try:
            os.killpg(self.proc.pid, signal.SIGTERM)
        except OSError:
            pass
        time.sleep(0.5)
        try:
            os.killpg(self.proc.pid, signal.SIGKILL)
        except OSError:
            pass
        try:
            os.close(self.fd)
        except OSError:
            pass


def port_free(port):
    s = socket.socket()
    try:
        s.bind(("0.0.0.0", port))
        return True
    except OSError:
        return False
    finally:
        s.close()


def https_get(url, timeout=3):
    ctx = ssl._create_unverified_context()
    with urllib.request.urlopen(url, timeout=timeout, context=ctx) as r:
        return r.status


def newest_log_token(work):
    best = None
    for name in sorted(os.listdir(work)):
        if name.startswith("server.") and name.endswith(".log"):
            with open(os.path.join(work, name), errors="replace") as fh:
                m = re.search(r"olst_[A-Z0-9]+", fh.read())
            if m:
                best = m.group(0)
    return best


def act_first_admin(sh, where):
    """What the browser does at «enter the token, your email and a password»: the setup request."""
    token = newest_log_token(sh.work)
    if not token:
        raise Bad("%s: first-admin: the server printed no one-time setup token" % where)
    body = ('{"token":"%s","email":"%s","password":"%s"}' % (token, ADMIN_EMAIL, ADMIN_PASSWORD)).encode()
    req = urllib.request.Request("https://127.0.0.1:%d/v1/setup" % PORTS[0], data=body,
                                 headers={"Content-Type": "application/json"}, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=30, context=ssl._create_unverified_context()) as r:
            status = r.status
    except Exception as e:  # noqa: BLE001 - the message is the report
        raise Bad("%s: first-admin: the setup request failed: %s" % (where, e))
    if status not in (200, 201):
        raise Bad("%s: first-admin: setup answered HTTP %d" % (where, status))


ACTIONS = {"first-admin": act_first_admin}


def start_background(sh, path, label):
    log = os.path.join(sh.work, "server.%d.log" % (len(sh.servers) + 1))
    sh.buf = ""
    os.write(sh.fd, ("( source %s ) > %s 2>&1 &\n echo \"__OLV_PID__ $!\"\n" % (path, log)).encode())
    sh._until(lambda b: re.search(r"__OLV_PID__ \d+", b) is not None, 20, "no server pid")
    pid = int(re.search(r"__OLV_PID__ (\d+)", sh.buf).group(1))
    sh.servers.append(pid)
    end = time.time() + 420
    while time.time() < end:
        try:
            os.kill(pid, 0)
        except OSError:
            with open(log, errors="replace") as fh:
                raise Bad("%s: the server exited during boot:\n%s" % (label, fh.read()[-1500:]))
        try:
            with open(log, errors="replace") as fh:
                has_token = "olst_" in fh.read()
            if has_token and https_get("https://127.0.0.1:%d/healthz" % PORTS[0]) == 200:
                return
        except Exception:  # noqa: BLE001 - not up yet
            pass
        time.sleep(1)
    raise Bad("%s: the server was not healthy within 420 s" % label)


def run_pages(pages_root, pages, binary, out=sys.stdout):
    events = []
    for page in pages:
        path = os.path.join(pages_root, page)
        try:
            raw = open(path, encoding="utf-8").read()
        except OSError as e:
            raise Bad("cannot read %s: %s" % (path, e))
        events += parse(page, raw)
    plans = []
    for kind, a, *rest in events:
        if kind == "block" and a.lang in ("bash", "sh"):
            plans.append((a, block_plan(a)))
        elif kind == "act" and a not in ACTIONS:
            raise Bad("%s: unknown olv-act action %r (declared: %s)" % (rest[0], a, ", ".join(sorted(ACTIONS))))
    work = pick_workdir()
    sh = None
    ran, skipped, failures = 0, [], []
    try:
        if binary and any(p[0] == "run" for _, p in plans) and any(
                p[1]["background"] for _, p in plans if p[0] == "run"):
            for port in PORTS:
                if not port_free(port):
                    raise Bad("port %d is in use on this machine: the page's server needs 8443 and 8444" % port)
        sh = Shell(work, binary)
        n = 0
        for ev in events:
            if ev[0] == "act":
                print("==> %s: reader action %s" % (ev[2], ev[1]), file=out)
                ACTIONS[ev[1]](sh, ev[2])
                continue
            b = ev[1]
            if b.lang not in ("bash", "sh"):
                continue
            kind, info = block_plan(b)
            first = next((l for l in b.text.split("\n") if l.strip()), "")[:70]
            if kind == "skip":
                skipped.append((b.where, first, info))
                print("--- %s skipped: %s" % (b.where, info), file=out)
                continue
            text = substitute(b)
            n += 1
            blk = os.path.join(work, "block-%03d.sh" % n)
            with open(blk, "w") as fh:
                fh.write(text)
            print("==> %s: %s" % (b.where, first), file=out)
            if info["background"]:
                start_background(sh, blk, b.where)
                ran += 1
                continue
            rc, err, output = sh.run(blk)
            ran += 1
            problem = None
            if rc == 124:
                problem = "timed out"
            elif rc != 0:
                problem = "exit status %d" % rc
            elif err:
                problem = "a command of the block failed (status %d)" % err
            else:
                for want in info["expect"]:
                    if want not in output:
                        problem = "the output does not contain %r" % want
            if problem:
                failures.append((b.where, problem, output[-800:]))
                print("FAIL %s: %s\n%s" % (b.where, problem, output[-800:]), file=out)
                break
    finally:
        if sh:
            sh.close()
        shutil.rmtree(work, ignore_errors=True)
    print("\n%d block(s) ran, %d skipped with a reason:" % (ran, len(skipped)), file=out)
    for where, first, reason in skipped:
        print("  not run  %s  %s  (%s)" % (where, first, reason), file=out)
    return failures


def selftest():
    import io
    root = tempfile.mkdtemp(prefix="olv-docs-selftest.")
    ok = True

    def page(name, text):
        p = os.path.join(root, name)
        with open(p, "w") as fh:
            fh.write(text)
        return name

    def case(label, text, want, binary=None, expect_text=None):
        nonlocal ok
        name = page("p.md", text)
        buf = io.StringIO()
        try:
            res = ("fail" if run_pages(root, [name], binary, out=buf) else "pass")
        except Bad as e:
            res = "bad"
            buf.write(str(e))
        good = res == want and (expect_text is None or expect_text in buf.getvalue())
        print("  %s  %s (got %s)" % ("ok  " if good else "FAIL", label, res))
        if not good:
            ok = False
            print(buf.getvalue()[-600:])

    print("selftest of scripts/check-docs-commands.py")
    case("a good page passes", "# t\n\n```bash\nX=1\necho \"$X\" > made.txt\n```\n\n```bash\ncat made.txt\ntest \"$X\" = 1\n```\n", "pass")
    case("a failing last command fails", "```bash\ntrue\nfalse\n```\n", "fail")
    case("a failing first command of a block fails", "```bash\nfalse\ntrue\n```\n", "fail", expect_text="a command of the block failed")
    case("a file the earlier steps did not create fails", "```bash\ncat never-made.txt\n```\n", "fail")
    case("a failing pipeline stage fails", "```bash\nfalse | cat\n```\n", "fail")
    case("an undeclared placeholder is refused", "```bash\ncurl https://<somewhere>/x\n```\n", "bad", expect_text="not a declared variable")
    case("a declared placeholder is substituted", "```bash\ntest '<host>' = '127.0.0.1'\n```\n", "pass")
    case("skip without a reason is refused", "<!-- olv-check: skip -->\n```bash\nfalse\n```\n", "bad", expect_text="without a reason")
    case("skip with a reason is listed and passes", "<!-- olv-check: skip: needs root -->\n```bash\nsudo false\n```\n", "pass", expect_text="needs root")
    case("MDX marker form works", "{/* olv-check: skip: needs root */}\n```bash\nsudo false\n```\n", "pass")
    case("an unknown marker is refused", "<!-- olv-check: sometimes -->\n```bash\ntrue\n```\n", "bad", expect_text="unknown olv-check marker")
    case("a marker not followed by a block is refused", "<!-- olv-check: skip: x -->\n\nprose\n", "bad")
    case("expect passes on the output", "<!-- olv-check: expect: hello -->\n```bash\necho hello\n```\n", "pass")
    case("expect fails when the output lacks the text", "<!-- olv-check: expect: hello -->\n```bash\necho goodbye\n```\n", "fail")
    case("prompts are answered on a terminal", "```bash\nprintf 'Email: '; read -r EMAIL\nprintf 'Password: '; stty -echo; read -r PASSWORD; stty echo; echo\ntest \"$EMAIL\" = '%s'\ntest \"$PASSWORD\" = '%s'\n```\n" % (ADMIN_EMAIL, ADMIN_PASSWORD), "pass")
    case("an indented block in a list is read", "1. step\n\n   ```bash\n   test 1 = 1\n   ```\n", "pass")
    case("an unknown action is refused", "<!-- olv-act: click-the-moon -->\n", "bad")

    def held(label, good, detail=""):
        nonlocal ok
        print("  %s  %s" % ("ok  " if good else "FAIL", label))
        if not good:
            ok = False
            print(detail)

    # The runner owns its scratch directory: whatever the verdict, nothing of the run stays behind
    # (this replaces the guard that read the old wrapper script for its own cleanup).
    scratch = tempfile.mkdtemp(prefix="olv-docs-scratch.")
    saved = os.environ.get("OLIVARES_EXEC_TMPDIR")
    os.environ["OLIVARES_EXEC_TMPDIR"] = scratch
    try:
        for verdict, text in (("a passing", "```bash\ntrue\n```\n"), ("a failing", "```bash\nfalse\n```\n"),
                              ("a refused", "```bash\ncurl https://<somewhere>/x\n```\n")):
            try:
                run_pages(root, [page("p.md", text)], None, out=io.StringIO())
            except Bad:
                pass
            held("the scratch of %s run is removed" % verdict, os.listdir(scratch) == [], os.listdir(scratch))
    finally:
        if saved is None:
            os.environ.pop("OLIVARES_EXEC_TMPDIR", None)
        else:
            os.environ["OLIVARES_EXEC_TMPDIR"] = saved
        shutil.rmtree(scratch, ignore_errors=True)

    # The engine comes from the Quickstart's own command: a background block that runs
    # `olivares quickstart`, followed by the browser step that needs its setup token.
    pages_root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "docs-site", "src", "content", "docs")
    with open(os.path.join(pages_root, PAGES[0]), encoding="utf-8") as fh:
        events = parse(PAGES[0], fh.read())
    starts = [i for i, ev in enumerate(events)
              if ev[0] == "block" and ev[1].lang in ("bash", "sh") and block_plan(ev[1])[0] == "run"
              and block_plan(ev[1])[1]["background"] and "olivares quickstart" in ev[1].text]
    held("the Quickstart starts its engine with `olivares quickstart` as a background block, before the setup step",
         bool(starts) and any(ev[0] == "act" and ev[1] == "first-admin" for ev in events[starts[0]:]))
    shutil.rmtree(root, ignore_errors=True)
    print("selftest %s" % ("passed" if ok else "FAILED"))
    return 0 if ok else 1


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin", help="the olivares binary built from this tree")
    ap.add_argument("--pages-root", default=os.path.join(os.path.dirname(os.path.abspath(__file__)), "..",
                                                           "docs-site", "src", "content", "docs"))
    ap.add_argument("--selftest", action="store_true")
    ap.add_argument("pages", nargs="*")
    a = ap.parse_args()
    if a.selftest:
        return selftest()
    if not a.bin or not os.access(a.bin, os.X_OK):
        print("check-docs-commands: COULD NOT LOOK: no executable binary (--bin)", file=sys.stderr)
        return 2
    try:
        failures = run_pages(a.pages_root, a.pages or PAGES, a.bin)
    except Bad as e:
        print("check-docs-commands: COULD NOT LOOK: %s" % e, file=sys.stderr)
        return 2
    if failures:
        print("check-docs-commands: FAIL: %d block(s) of the pages do not work as written" % len(failures), file=sys.stderr)
        return 1
    print("check-docs-commands: PASS: every command block of the pages ran as written or was skipped with a reason")
    return 0


if __name__ == "__main__":
    sys.exit(main())
