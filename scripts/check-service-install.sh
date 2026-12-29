#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Static DIST-24-04 contract. The companion battery executes the adapters and
# mutates each invariant so this checker cannot silently become decorative.
set -uo pipefail

root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
failures=0
fail() { printf 'FAIL: %s\n' "$*" >&2; failures=$((failures + 1)); }
blind() { printf 'UNVERIFIED: %s\n' "$*" >&2; exit 2; }
require_file() { [[ -f "$root/$1" ]] || fail "missing $1"; }

for tool in bash grep python3; do
  command -v "$tool" >/dev/null 2>&1 || blind "required tool is unavailable: $tool"
done

for path in \
  scripts/install.sh scripts/install-bootstrap.sh scripts/install-service.sh \
  packaging/service/systemd.service packaging/service/openrc.sh \
  packaging/service/launchd.xml cmd/olivares/cmd_doctor.go \
  docs/RELEASE-INSTALLER.md; do
  require_file "$path"
done
for path in scripts/install.sh scripts/install-bootstrap.sh scripts/install-service.sh; do
  [[ -x "$root/$path" ]] || fail "$path is not executable"
  /bin/sh -n "$root/$path" || fail "$path does not parse as POSIX shell"
done

scan_rc=0
grep -R -nE -- '--insecure|0\.0\.0\.0|demo seed' \
  "$root/scripts/install.sh" "$root/scripts/install-bootstrap.sh" \
  "$root/scripts/install-service.sh" "$root/packaging/service" >/dev/null || scan_rc=$?
case "$scan_rc" in
  0) fail "service installation contains insecure TLS/listener or demo activation" ;;
  1) ;;
  *) blind "could not scan service installation for unsafe activation: grep rc=$scan_rc" ;;
esac

# Implicit privilege: the installers run sudo in one place only, after the person at the terminal
# answered yes to the command it runs (consent_line below). They may print a root step for the person to
# run, so the scan reads them as the shell does instead of matching lines: a sudo the shell would
# run, or text that could become a command, is a finding; text a print command writes is not.
#   - sudo as a word the shell sees unquoted (a command, an argument such as `env sudo`), or any sudo
#     inside a command substitution, which runs;
#   - sudo in quoted text or a here-document, unless that text is an argument of a print command
#     (printf, echo, say, err, diag) or the here-document of a `cat` that writes to its output;
#     `have sudo`, which only looks whether the program exists, is neither;
#   - a shell that reads commands from text: eval, `sh -c`, `sh -s`, or a shell fed by a pipe.
# The other service files are not shell: any sudo in them is a finding.
priv_rc=0
python3 -I - "$root" <<'PY' >&2 || priv_rc=$?
import pathlib
import re
import sys

root = pathlib.Path(sys.argv[1])
SHELL_FILES = ["scripts/install.sh", "scripts/install-bootstrap.sh", "scripts/install-service.sh"]
PRINTERS = {"printf", "echo", "say", "err", "diag"}
SHELLS = {"sh", "bash", "dash", "ksh", "zsh", "ash", "busybox"}
OPENERS = {"if", "then", "else", "elif", "do", "while", "until", "!", "{", "time"}
SUDO = re.compile(r"(^|[^A-Za-z0-9_.-])sudo($|[^A-Za-z0-9_.-])")


class Unreadable(Exception):
    pass


class Command:
    def __init__(self, line, captured=False):
        self.line = line
        self.words = []          # each word: list of (kind, text); kind bare | sq | dq | sub
        self.heredocs = []       # (body, line)
        self.piped_in = False
        self.piped_out = False
        self.writes_file = False  # its output goes to a file or another descriptor, not the terminal
        self.captured = captured  # it runs in a command substitution: its output is captured

    def to_terminal(self):
        """Whether what this command writes reaches the terminal, and nothing else."""
        return not (self.piped_out or self.writes_file or self.captured)


def scan(src, line, commands, written, captured=False):
    """Split src into simple commands; command substitutions are scanned as commands too. The
    files the commands write to are added to written."""
    i, n = 0, len(src)
    cmd = Command(line, captured)
    word = None
    pending = []  # here-documents whose body starts on the next line: (delimiter, strip, command)

    def end_word():
        nonlocal word
        if word:
            cmd.words.append(word)
        word = None

    def add(kind, text):
        nonlocal word
        if word is None:
            word = []
            if not cmd.words:
                cmd.line = line
        word.append((kind, text))

    def end_command(piped=False):
        nonlocal cmd
        end_word()
        cmd.piped_out = piped
        if cmd.words or cmd.heredocs:
            commands.append(cmd)
        cmd = Command(line, captured)
        cmd.piped_in = piped

    def closing(start, open_char, close_char):
        """Index of the close_char that ends a group opened just before start."""
        depth, j = 1, start
        while j < n:
            c = src[j]
            if c == "\\":
                j += 2
                continue
            if c == "'":
                k = src.find("'", j + 1)
                if k < 0:
                    raise Unreadable("an unclosed single quote")
                j = k + 1
                continue
            if c == '"':
                j = dq_end(j + 1)
                continue
            if c == open_char:
                depth += 1
            elif c == close_char:
                depth -= 1
                if depth == 0:
                    return j
            j += 1
        raise Unreadable(f"an unclosed {open_char}")

    def dq_end(j):
        while j < n:
            c = src[j]
            if c == "\\":
                j += 2
            elif c == '"':
                return j + 1
            elif src.startswith("$(", j):
                j = closing(j + 2, "(", ")") + 1
            elif c == "`":
                k = backtick_end(j + 1)
                j = k + 1
            else:
                j += 1
        raise Unreadable("an unclosed double quote")

    def backtick_end(j):
        while j < n:
            if src[j] == "\\":
                j += 2
            elif src[j] == "`":
                return j
            else:
                j += 1
        raise Unreadable("an unclosed backquote")

    def expansion(j, kind):
        """Handle a $ expansion at j; returns the index after it and records substitutions."""
        nonlocal line
        if src.startswith("$((", j):
            k = closing(j + 3, "(", ")")
            if k + 1 >= n or src[k + 1] != ")":
                raise Unreadable("an unclosed arithmetic expansion")
            add(kind, "")
            return k + 2
        if src.startswith("$(", j):
            k = closing(j + 2, "(", ")")
            scan(src[j + 2:k], line, commands, written, True)
            add("sub", "")
            line += src.count("\n", j, k)
            return k + 1
        if src.startswith("${", j):
            k = closing(j + 2, "{", "}")
            inner = src[j + 2:k]
            if "$(" in inner or "`" in inner:
                scan(inner, line, commands, written, True)
            add(kind, "")
            line += src.count("\n", j, k)
            return k + 1
        add(kind, "$")
        return j + 1

    while i < n:
        c = src[i]
        if c == "\\":
            if src.startswith("\\\n", i):
                i += 2
                line += 1
                continue
            add("bare", src[i + 1:i + 2])
            i += 2
        elif c == "'":
            k = src.find("'", i + 1)
            if k < 0:
                raise Unreadable(f"line {line}: an unclosed single quote")
            add("sq", src[i + 1:k])
            line += src.count("\n", i, k)
            i = k + 1
        elif c == '"':
            text, j = [], i + 1
            while True:
                if j >= n:
                    raise Unreadable(f"line {line}: an unclosed double quote")
                d = src[j]
                if d == "\\":
                    text.append(src[j:j + 2])
                    j += 2
                elif d == '"':
                    break
                elif d == "$":
                    add("dq", "".join(text))
                    text = []
                    j = expansion(j, "dq")
                elif d == "`":
                    k = backtick_end(j + 1)
                    scan(src[j + 1:k], line, commands, written, True)
                    add("sub", "")
                    j = k + 1
                else:
                    if d == "\n":
                        line += 1
                    text.append(d)
                    j += 1
            add("dq", "".join(text))
            i = j + 1
        elif c == "`":
            k = backtick_end(i + 1)
            scan(src[i + 1:k], line, commands, written, True)
            add("sub", "")
            i = k + 1
        elif c == "$":
            i = expansion(i, "bare")
        elif c == "#" and word is None:
            k = src.find("\n", i)
            i = n if k < 0 else k
        elif c == "\n":
            end_command()
            line += 1
            i += 1
            for delimiter, strip, owner in pending:
                body = []
                while True:
                    if i >= n:
                        raise Unreadable(f"line {line}: an unclosed here-document {delimiter}")
                    k = src.find("\n", i)
                    k = n if k < 0 else k
                    text = src[i:k]
                    i = k + 1
                    line += 1
                    if (text.lstrip("\t") if strip else text) == delimiter:
                        break
                    body.append(text)
                owner.heredocs.append(("\n".join(body), line))
            pending = []
        elif c in " \t":
            end_word()
            i += 1
        elif c == "|" and not src.startswith("||", i):
            end_command(piped=True)
            i += 1
        elif c in ";&|()":
            end_command()
            i += 2 if src[i:i + 2] in ("&&", "||", ";;", ";&") else 1
        elif src.startswith("<<", i) and not src.startswith("<<<", i):
            end_word()
            strip = src.startswith("<<-", i)
            i += 3 if strip else 2
            while i < n and src[i] in " \t":
                i += 1
            j = i
            while j < n and src[j] not in " \t\n;&|<>()":
                j += 1
            delimiter = src[i:j].replace("'", "").replace('"', "").replace("\\", "")
            if not delimiter:
                raise Unreadable(f"line {line}: a here-document without a delimiter")
            pending.append((delimiter, strip, cmd))
            i = j
        elif c in "<>":
            if word is not None and len(word) == 1 and word[0][0] == "bare" and word[0][1].isdigit():
                word = None  # the descriptor the redirection names (2>file), not an argument
            end_word()
            j = i
            while j < n and src[j] in "<>&|":
                j += 1
            op = src[i:j]
            k = j
            while k < n and src[k] in " \t":
                k += 1
            m, quote = k, ""
            while m < n and (quote or src[m] not in " \t\n;&|<>()"):
                if src[m] in "'\"" and (not quote or quote == src[m]):
                    quote = "" if quote else src[m]
                m += 1
            target = src[k:m].replace("'", "").replace('"', "")
            if ">" in op:
                if "&" in op and target in ("1", "2", "-"):
                    pass  # to the terminal still: >&2, 2>&1
                elif "&" in op and target.isdigit():
                    cmd.writes_file = True  # to a descriptor the script opened
                elif target != "/dev/null":
                    cmd.writes_file = True
                    written.add(target)
            cmd.words.append([("redirect", op + target)])
            i = m
        else:
            add("bare", c)
            i += 1
    end_command()


def name_of(cmd):
    """The command's name: its first word after openers, assignments and redirections."""
    for word in cmd.words:
        if word[0][0] == "redirect":
            continue
        text = "".join(t for _, t in word)
        bare = "".join(t for k, t in word if k == "bare")
        if not word[1:] and word[0][0] == "bare" and text in OPENERS:
            continue
        if word[0][0] == "bare" and re.match(r"[A-Za-z_][A-Za-z0-9_]*=", bare):
            continue
        return text
    return None


# Wrappers that run the command after their own options (and, for timeout, a duration); each
# value is the set of options that take a separate argument.
WRAPPERS = {
    "env": {"-u", "--unset", "-C", "--chdir", "-S", "--split-string"},
    "command": set(),
    "exec": {"-a"},
    "xargs": {"-a", "--arg-file", "-d", "--delimiter", "-E", "-e", "-I", "-i", "-L", "-l", "-n", "--max-args",
              "-P", "--max-procs", "-s", "--max-chars", "--process-slot-var"},
    "timeout": {"-k", "--kill-after", "-s", "--signal"},
    "nice": {"-n", "--adjustment"},
    "nohup": set(),
    "stdbuf": {"-i", "-o", "-e", "--input", "--output", "--error"},
}


def runs(args):
    """The command args run once the wrappers in front of it are seen through, as its name and
    arguments; None when nothing is run (command -v)."""
    while args:
        base = args[0].rsplit("/", 1)[-1]
        if base not in WRAPPERS:
            return args
        if base == "command" and len(args) > 1 and args[1] in ("-v", "-V"):
            return None
        rest = args[1:]
        while rest and (rest[0].startswith("-") or (base == "env" and "=" in rest[0])):
            option = rest.pop(0)
            if option == "--":
                break
            if option in WRAPPERS[base] and rest:
                rest.pop(0)
        if base == "timeout" and rest:
            rest = rest[1:]  # the duration
        args = rest
    return args


HAVE = 'have() { command -v "$1" >/dev/null 2>&1; }\n'
ASK = "  ask_for_the_package() {\n"
YES = """    IFS= read -r answer </dev/tty || say "" >/dev/tty
    case "$answer" in
      y|Y|yes|Yes|YES) ;;
      *) say "Nothing was installed. Run that command when you are ready." >/dev/tty; exit 1 ;;
    esac
"""
RUN = """    printf '%s\\n' "$root_script" 2>/dev/null | sudo $(root_words) || rc=$?\n"""


def consent_line(src):
    """The line of the one sudo the installer runs: inside ask_for_the_package, after the terminal's
    answer was read and everything but a yes has left. None when any part of that is not there."""
    if src.count(ASK) != 1 or src.count(YES) != 1 or src.count(RUN) != 1:
        return None
    start = src.index(ASK)
    end = src.index("\n  }\n", start)
    run = src.index(RUN)
    if not start < src.index(YES) < run < end:
        return None
    return src.count("\n", 0, run) + 1


def findings_in(path, src):
    commands, written = [], set()
    scan(src, 1, commands, written)
    out = []
    consent = consent_line(src) if path == "scripts/install.sh" else None
    looks_up = src.count("have()") == 1 and HAVE in src
    for cmd in commands:
        name = name_of(cmd)
        base = (name or "").rsplit("/", 1)[-1]
        where = f"{path}:{cmd.line}"
        words = [w for w in cmd.words if w[0][0] != "redirect"]
        args = ["".join(t for _, t in w) for w in words]
        if name is not None and name in args:
            args = args[args.index(name):]
        run = runs(args) or []
        run_base = run[0].rsplit("/", 1)[-1] if run else ""
        if args == ["have", "sudo"] and looks_up:
            continue
        if base == "sudo" and cmd.line == consent:
            continue
        if base == "sudo" or run_base == "sudo":
            out.append(f"{where}: runs sudo")
            continue
        for word in cmd.words:
            if any(k == "bare" and SUDO.search(t) for k, t in word) or \
                    (SUDO.search("".join(t for k, t in word if k == "bare")) and not any(k in ("sq", "dq") for k, _ in word)):
                out.append(f"{where}: sudo outside quoted text is a word the shell runs or passes on")
                break
        # Printed: a print command whose output reaches the terminal, never a file, a pipe or a
        # command substitution.
        printed = base in PRINTERS and cmd.to_terminal()
        for word in cmd.words:
            if any(k in ("sq", "dq") and SUDO.search(t) for k, t in word) and not printed:
                where_to = "" if base not in PRINTERS else ", whose output does not reach the terminal"
                out.append(f"{where}: sudo in text that no print command writes to the terminal ({name or 'a variable assignment'}{where_to})")
                break
        for body, _ in cmd.heredocs:
            if SUDO.search(body) and not (base == "cat" and cmd.to_terminal()):
                out.append(f"{where}: sudo in a here-document that is not printed to the terminal ({name})")
        if run_base == "eval":
            out.append(f"{where}: eval runs text as commands")
        if run_base in (".", "source"):
            if any(a in written for a in run[1:]):
                out.append(f"{where}: {run_base} runs a file this script writes as commands")
        if run_base in SHELLS:
            opts = [a for a in run[1:] if a.startswith("-")]
            operands = [a for a in run[1:] if not a.startswith("-")]
            if cmd.piped_in or any("c" in o or "s" in o for o in opts if not o.startswith("--")) or not operands:
                out.append(f"{where}: {run[0]} reads commands from text or its input")
            elif any(a in written for a in operands):
                out.append(f"{where}: {run[0]} runs a file this script writes as commands")
    return out


found, unreadable = [], []
for rel in SHELL_FILES + sorted(str(p.relative_to(root)) for p in (root / "packaging/service").iterdir() if p.is_file()):
    path = root / rel
    src = path.read_text(encoding="utf-8")
    shell = rel in SHELL_FILES or src.startswith("#!") and ("sh" in src.splitlines()[0] or "openrc-run" in src.splitlines()[0])
    if not shell:
        found += [f"{rel}:{n}: sudo in a service file" for n, text in enumerate(src.splitlines(), 1) if SUDO.search(text)]
        continue
    try:
        found += findings_in(rel, src)
    except Unreadable as e:
        unreadable.append(f"{rel}: {e}")
for line in found:
    print(f"implicit privilege: {line}")
for line in unreadable:
    print(f"could not read as shell: {line}")
sys.exit(2 if unreadable else 1 if found else 0)
PY
case "$priv_rc" in
  0) ;;
  1) fail "service installation contains implicit privilege" ;;
  *) blind "could not read the service installers as shell for implicit privilege: rc=$priv_rc" ;;
esac

python3 - "$root" <<'PY' || fail "service/doctor source-order and archive contract is broken"
import pathlib
import sys

root = pathlib.Path(sys.argv[1])
service = (root / "scripts/install-service.sh").read_text(encoding="utf-8")
installer = (root / "scripts/install.sh").read_text(encoding="utf-8")
bootstrap = (root / "scripts/install-bootstrap.sh").read_text(encoding="utf-8")
goreleaser = (root / ".goreleaser.yaml").read_text(encoding="utf-8")
doctor = (root / "cmd/olivares/cmd_doctor.go").read_text(encoding="utf-8")
main = (root / "cmd/olivares/main.go").read_text(encoding="utf-8")

assert service.count("validate_config_names\n") >= 2
start = service.index('if [ "$start" -eq 1 ]; then')
validate = service.index("  validate_config_names", start)
for token in ("systemctl daemon-reload", "rc-update add", "launchctl bootstrap"):
    assert service.index(token, start) > validate
for token in ('/livez', '/readyz', 'install-manifest.json', 'result-json:'):
    assert token in service

# The first-boot wait is bounded in three independent places, and the diagnosis
# it produces on failure comes from the installed binary, never from a response
# body. Counting attempts of an unbounded request is not a wall-clock wait, whatever the count.
assert 'while [ "$attempts" -lt' not in service
for token in ('FIRST_BOOT_DEADLINE=', 'FIRST_BOOT_MAX_ATTEMPTS=',
              'FIRST_BOOT_DIAGNOSIS_TIMEOUT=',
              '--connect-timeout "$(first_boot_clip "$FIRST_BOOT_CONNECT_TIMEOUT")"',
              '--max-time "$(first_boot_clip "$FIRST_BOOT_REQUEST_TIMEOUT")"'):
    assert token in service, token
assert '$FIRST_BOOT_MAX_ATTEMPTS' in service and '$FIRST_BOOT_DEADLINE' in service

# The remaining budget is refreshed before the request, not once per attempt, and
# each request's own limits are clipped to it. A raw limit would let a request
# that starts inside the deadline finish outside it.
loop = service[service.index('  probe_ok=0\n  probe_late=0'):service.index('  if [ "$probe_ok" -ne 1 ]; then')]
assert loop.index('first_boot_tick') < loop.index('curl -fsS')
assert '--connect-timeout "$FIRST_BOOT_CONNECT_TIMEOUT"' not in service
assert '--max-time "$FIRST_BOOT_REQUEST_TIMEOUT"' not in service
assert loop.count('curl -fsS') == 1 and 'for probe_path in livez readyz' in loop

# A success measured after the deadline is refused, and said to be refused.
assert 'probe_late=1' in loop
assert "a late answer is not this wait's result" in service

# The optional final probe carries its own bound, named as separate from the wait.
assert '--timeout "${FIRST_BOOT_DIAGNOSIS_TIMEOUT}s"' in service
assert 'separate from the wait above' in service

# The failure path diagnoses before it exits, reports what the wait actually
# spent, and says the installation was left alone. An err() that runs before the
# diagnosis would exit first and print nothing.
diagnosis_def = service.index('first_boot_diagnosis() {')
diagnosis_call = service.index('\n    first_boot_diagnosis\n')
give_up = service.index('service started but /livez and /readyz were not both healthy')
assert diagnosis_def < diagnosis_call < give_up
for token in ('attempt(s) over', 'bounded at $FIRST_BOOT_MAX_ATTEMPTS attempts',
              'left exactly as installed and nothing was rolled back'):
    assert token in service, token

# The diagnosis delegates to the installed binary's own bounded local probe and
# detects an older binary instead of guessing.
assert 'readyz --help' in service
assert '"$binary_target" readyz \\' in service
assert "no 'olivares readyz' subcommand" in service
diagnosis_body = service[diagnosis_def:service.index('\n}\n', diagnosis_def)]
assert 'curl' not in diagnosis_body
assert 'olivares.ai/local-install/v2' in service
assert 'release-index install_layout' in service
window = "sed -n '/FIRST-BOOT SETUP/,/========================/p'"
assert service.count(window) == 2
assert f"{window} '$data_dir/olivares.log'" in service
# Under systemd the engine prints no token to the journal: the hint is the command that mints one.
assert "say \"first-boot setup: sudo '$binary' first-boot --new-token --data-dir '$data_dir'\"" in service
assert "say \"first-boot setup: '$binary' first-boot --new-token --data-dir '$data_dir'\"" in service
assert "journalctl" not in service[service.index("first_boot_log_hint() {"):service.index("\n}\n", service.index("first_boot_log_hint() {"))]
assert 'refusing recursive ownership changes' in service
assert 'existing system data directory mode' in service
assert 'export \\"\\$line\\" || exit 1' in service
assert '. "$config"' not in service and 'source "$config"' not in service
openrc = (root / "packaging/service/openrc.sh").read_text(encoding="utf-8")
assert 'export "$line"' not in openrc
assert "source " not in openrc
assert "olivares_extra_args" in openrc
assert "start_pre()" in openrc

# One Community archive carries the service files; the FIPS archive moved to Business (3fa7b705).
assert goreleaser.count("      - scripts/install-service.sh\n") == 1
assert goreleaser.count("      - packaging/service/\n") == 1
assert 'tar -xzf "$tmp/$archive"' in installer
assert 'scripts/install-service.sh packaging/service' in installer
# The verifier is invoked through the resolved binary since the pinned temporary cosign
# (193e9bace7): `"$cosign_bin" verify-blob`. The contract is the ORDER, verify before extract.
assert installer.index('verify-blob') < installer.index('tar -xzf "$tmp/$archive"')
assert '"--$service_mode"' in installer
assert installer.count('--managed-binary') == 2
assert '"--$service_mode"' in bootstrap
assert '--start requires --user or --system' in installer
assert '--start requires --user or --system' in bootstrap

assert 'newDoctorCmd()' in main
# CLI grouping is covered by the command catalog; the service needs doctor registered.
assert 'const doctorSchema = "olivares.ai/doctor/v1"' in doctor
assert 'return exitcode.Usage // DIST-24-04' in doctor
assert 'Values from the env file and hook PEP URLs are never read into output' in doctor
assert 'cmd.Stdout = io.Discard' in doctor and 'cmd.Stderr = io.Discard' in doctor
PY

# The units earlier releases rendered are kept byte for byte so the installer can tell
# an unedited install from an edited one; any change strands the installs it recognizes.
for pin in \
  'packaging/service/systemd-1.0.6.service c33848430f12fdea04e5433bb85a0e2e1ed7e1955a9f0cf88b3d1eccd4addd24' \
  'packaging/service/systemd-1.0.5.service b9d4284a31bd786faa9d6f0e2a2110c9c2a5176d0d2e273a74e90a4bf6bee7c4' \
  'packaging/service/systemd-1.0.1.service 9dc04dd62f5ee8dd0f7b638585ec22ba901a13baa82b38b78dd11cbee3ee717f' \
  'packaging/service/systemd-1.0.service 422ca02ffa4b9725cc7839246fa78462462944db46acea791bca000011f06445' \
  'packaging/service/systemd-0.9.service a7ead1c4a24fc59dd1b922af6f662322a3cf2680503e09ef637fb01f89415413' \
  'packaging/service/systemd-0.5.service 8266f91154a45d6ca2b9758a1449804f9610453aa9a24eca875850eed231ebae' \
  'packaging/service/systemd-0.2.service f668c047c263b6c62d3bac8f69f639e06c6b3d826431a134955b107e2b135723' \
  'packaging/service/systemd-26.10.service 2effb264f48f52cb51c8858d93fab15033895f4ef08e084c62a1747f54a48ad3'; do
  path="${pin% *}"
  digest="$(python3 -I -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$root/$path" 2>/dev/null)"
  [[ "$digest" = "${pin#* }" ]] || fail "$path is a frozen upgrade-recognition template and changed"
done

for pair in \
  'packaging/service/systemd.service:@USER_LINE@' \
  'packaging/service/systemd.service:@DATA_DIR@' \
  'packaging/service/systemd.service:@CAPABILITIES@' \
  'packaging/service/openrc.sh:@BINARY@' \
  'packaging/service/launchd.xml:@PROGRAM@'; do
  path="${pair%%:*}"
  marker="${pair#*:}"
  grep -Fq "$marker" "$root/$path" || fail "$path lost marker $marker"
done
grep -Fq 'ProtectSystem=full' "$root/packaging/service/systemd.service" ||
  fail "systemd adapter lost filesystem hardening"
for unit in packaging/service/systemd.service packaging/systemd/olivares.service; do
  grep -Fqx 'SystemCallFilter=@system-service landlock_create_ruleset landlock_add_rule landlock_restrict_self' "$root/$unit" ||
    fail "$unit blocks the product's Landlock launcher"
  # The session helper bind-mounts a workspace's git hooks and configuration
  # read-only in its own mount namespace; without the namespace type and the
  # syscall that guard degrades to "hooks and configuration stay writable". On a
  # server of two or more people a session also starts in a PID and an IPC
  # namespace, where it sees only its own processes; without them it is refused.
  # pasta, the session's route to the network, also puts its daemon in a UTS namespace
  # and needs /dev/net/tun back inside PrivateDevices=true plus pivot_root and umount2.
  grep -Fqx 'RestrictNamespaces=user net mnt pid ipc uts' "$root/$unit" ||
    fail "$unit denies a namespace a session starts in (user, net, mnt, pid, ipc) or its route's pasta needs (uts)"
  grep -Fqx 'BindPaths=-/dev/net/tun' "$root/$unit" ||
    fail "$unit hides /dev/net/tun from a session's network route"
  grep -Fqx 'DeviceAllow=/dev/net/tun rw' "$root/$unit" ||
    fail "$unit denies /dev/net/tun rw to a session's network route"
  # A session mounts a /proc of its own there, and the kernel refuses that mount
  # while an entry of the engine's /proc is covered: these two lines cover some.
  if grep -Eq '^ProtectKernel(Tunables|Logs)=(true|yes|1|on)$' "$root/$unit"; then
    fail "$unit covers entries of /proc (ProtectKernelTunables= or ProtectKernelLogs=): a session cannot mount its own"
  fi
  # systemd applies the lines in order: the deny line removes @privileged and
  # @resources from the allow list, so each call the session helper needs from them
  # must follow it, and no later deny or reset line may take it out again (a
  # group such as ~@resources names no call). mount: the read-only bind
  # mounts above. setpriority: the helper raises a tool's nice value (+10) before
  # it executes the tool (core/runtime/confine/limits_linux.go); seccomp kills the
  # helper with SIGSYS otherwise, so no installed tool starts. pivot_root and
  # umount2: pasta jails its own daemon in an empty filesystem inside its mount
  # namespace.
  for call in 'seccomp:TSYNC seccomp filter installation' 'mount:read-only bind mounts' 'setpriority:lower scheduling priority' 'pivot_root umount2:pasta daemon jail'; do
    awk -v call="${call%%:*}" '
      /^SystemCallFilter=~@privileged @resources$/ { deny = NR }
      $0 == "SystemCallFilter=" call { allow = NR }
      allow && (/^SystemCallFilter=~/ || /^SystemCallFilter=$/) { removed = 1 }
      END { exit !(deny && allow > deny && !removed) }
    ' "$root/$unit" ||
      fail "$unit denies the ${call%%:*} syscall of the session helper's ${call#*:}"
  done
  # The filter is the service's, so a person's shell and every program they or a
  # tool run inherit it. A refused call must fail, not end its caller: bash asks
  # for setfsuid as it reads its terminal description, and with no error number
  # every terminal of a deb or rpm install ended at its start. One line,
  # so no later one resets it.
  [[ "$(grep -c '^SystemCallErrorNumber=' "$root/$unit")" = 1 ]] &&
    grep -Fqx 'SystemCallErrorNumber=EPERM' "$root/$unit" ||
    fail "$unit ends the caller of a refused system call"
  # Terminals, setup commands, Git and local MCP servers run inside this service. When the
  # kernel ends one of them for lack of memory, systemd's default stops the whole service,
  # and everyone's sessions with it. One line, so no later one resets it.
  [[ "$(grep '^OOMPolicy=' "$root/$unit")" = OOMPolicy=continue ]] ||
    fail "$unit stops the engine when one of its programs runs out of memory"
done
grep -Fq 'command_user="olivares:olivares"' "$root/packaging/service/openrc.sh" ||
  fail "OpenRC adapter lost its no-login service account"
grep -Fq '<key>UserName</key>' "$root/scripts/install-service.sh" ||
  fail "launchd system adapter lost its service-account binding"

# Every unit directive the install docs name must hold the value the shipped unit
# sets: `Key=value` must match it, and a bare `Key` claims the directive is on.
# Each page, in every locale, is read against the unit it describes: the docs
# once kept the 26.10.0 strict/ProtectHome/PrivateTmp policy after the unit
# changed. Fenced blocks are skipped: they show operator drop-ins, not the
# shipped unit. A history sentence names old values in prose, not in code.
docs_rc=0
python3 -I - "$root" <<'PY' || docs_rc=$?
import pathlib
import re
import sys

root = pathlib.Path(sys.argv[1])
package = ["packaging/systemd/olivares.service"]
agentops = package + ["packaging/systemd/olivares.service.d/agentops.conf"]
template = ["packaging/service/systemd.service"]
# Drop-ins append to these keys; every other key is replaced by the last file.
lists = {"Environment", "EnvironmentFile", "ExecStartPre", "ReadWritePaths", "SystemCallFilter"}
key_re = r"[A-Z][a-z]+[A-Za-z]*"
# The hardening directives the pages may state; the list-valued ones are named
# without a value as often as with one, so a bare name of those claims nothing.
hardening_re = r"(Protect|Private|Restrict|Memory|Capability|Ambient|SystemCall|Bind|ReadWrite|NoNew|Lock)[A-Za-z]*"
named_only = {"AmbientCapabilities", "BindPaths", "CapabilityBoundingSet", "ReadWritePaths", "SystemCallFilter"}
# INSTALL.md calls the packages' unit hardened and leaves its directives to the
# install-from-packages how-to; a directive it does name is still read against that unit.
may_name_none = {"INSTALL.md"}

def effective(paths):
    values = {}
    for path in paths:
        seen = {}
        for line in (root / path).read_text(encoding="utf-8").splitlines():
            m = re.fullmatch(rf"({key_re})=(.*)", line)
            if m:
                key, value = m.groups()
                seen.setdefault(key, []).append(value.replace("@DATA_DIR@", "<data-dir>"))
        for key, vals in seen.items():
            values[key] = values.get(key, []) + vals if key in lists else vals
    return values

try:
    docs = root / "docs-site/src/content/docs"
    locales = [docs] + sorted(p for p in docs.iterdir() if re.fullmatch(r"[a-z]{2}", p.name))
    pages = [(root / "docs/RELEASE-INSTALLER.md", template), (root / "INSTALL.md", package)]
    for name, unit in (("install-from-packages.md", package),
                       ("run-claude-code-with-olivares.md", agentops),
                       ("self-hosting.md", template)):
        pages += [(base / "how-to" / name, unit) for base in locales]
    checked = {page: (effective(unit), page.read_text(encoding="utf-8")) for page, unit in pages}
except (OSError, UnicodeError) as e:
    print(f"UNVERIFIED: {e}", file=sys.stderr)
    sys.exit(2)

bad = []
for page, (values, text) in checked.items():
    text = re.sub(r"^ *(```|~~~).*?^ *\1", "", text, flags=re.M | re.S)
    claims = 0
    for span in re.findall(r"`([^`]+)`", text):
        span = re.sub(r"\s*=\s*", "=", " ".join(span.split()), count=1)
        m = re.fullmatch(rf"({key_re})=(.+)", span)
        if m and re.fullmatch(hardening_re, m.group(1)):
            claims += 1
            if m.group(2) not in values.get(m.group(1), []):
                bad.append(f"{page.relative_to(root)}: `{span}`, unit sets {values.get(m.group(1), 'nothing')}")
        if re.fullmatch(hardening_re, span) and span not in named_only:
            claims += 1
            if values.get(span) != ["true"]:
                bad.append(f"{page.relative_to(root)}: bare `{span}` reads as on, unit sets {values.get(span, 'nothing')}")
    if claims == 0 and str(page.relative_to(root)) not in may_name_none:
        bad.append(f"{page.relative_to(root)}: names no unit directive, so nothing was checked")
for line in bad:
    print(f"FAIL: {line}", file=sys.stderr)
sys.exit(1 if bad else 0)
PY
case "$docs_rc" in
  0) ;;
  1) fail "install docs name unit hardening the shipped unit does not set" ;;
  *) blind "could not compare the install docs with the shipped unit: python rc=$docs_rc" ;;
esac

grep -Fq 'olivares doctor' "$root/docs/RELEASE-INSTALLER.md" ||
  fail "installer guide does not document the local diagnostic"
grep -Fq 'measured defect, and 2 unmeasurable' "$root/docs/RELEASE-INSTALLER.md" ||
  fail "installer guide does not state the doctor exit contract"

# Census: git-independent verification against the committed manifest
# packaging/service/published-systemd-units.json, RELEASE-VERSION, CHANGELOG.md,
# and scripts/install-service.sh. Covers every published version >= 1.0.0 across
# all version schemes (1.0.z, 1.1.0, 2.0.0, ...), verifies every listed file's
# sha256, and verifies the manifest's canonical list hash against
# manifest_list_pin so neither the manifest nor the check script is self-attested.
census_rc=0
python3 -I - "$root" <<'PY' || census_rc=$?
import hashlib, json, pathlib, re, sys

root = pathlib.Path(sys.argv[1])
current_pin = "9bb8c70c0fc090c865f4c41dce440d6abb4016a7f1ff6f4921dd2093c256ad05"
manifest_list_pin = "6ee21dae848484fb0e36bc013c6bbfb915ba615d953f120342733534731a2c97"

svc_dir = root / "packaging/service"
manifest_path = svc_dir / "published-systemd-units.json"
current_path = svc_dir / "systemd.service"
rel_ver_path = root / "RELEASE-VERSION"
changelog_path = root / "CHANGELOG.md"

errors = []
if not manifest_path.is_file():
    print(f"FAIL: missing committed manifest {manifest_path}", file=sys.stderr)
    sys.exit(1)

manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
if manifest.get("schema") != 1:
    errors.append(f"unexpected manifest schema: {manifest.get('schema')!r}")

current_digest = hashlib.sha256(current_path.read_bytes()).hexdigest()
if current_digest != current_pin:
    errors.append(
        "packaging/service/systemd.service changed without freezing the previous published template "
        f"(got sha256 {current_digest}, expected {current_pin}; freeze the published template as "
        "packaging/service/systemd-<version>.service, update packaging/service/published-systemd-units.json, "
        "wire it into scripts/install-service.sh and scripts/check-service-install.sh, then update current_pin)"
    )

cur_entry = manifest.get("current_template") or {}
if cur_entry.get("file") != "packaging/service/systemd.service":
    errors.append(f"manifest current_template.file must be packaging/service/systemd.service, got {cur_entry.get('file')!r}")
if cur_entry.get("sha256") != current_digest:
    errors.append(
        f"manifest current_template.sha256 ({cur_entry.get('sha256')}) does not match "
        f"packaging/service/systemd.service ({current_digest})"
    )

published = manifest.get("published") or {}
extra_frozen = manifest.get("extra_frozen") or {}

canonical_list_sha = hashlib.sha256(
    json.dumps(
        {"published": published, "extra_frozen": extra_frozen},
        sort_keys=True,
        separators=(",", ":"),
    ).encode("utf-8")
).hexdigest()
manifest_list_sha = manifest.get("list_sha256")
if manifest_list_sha != canonical_list_sha:
    errors.append(
        f"manifest list_sha256 ({manifest_list_sha}) does not match canonical hash of "
        f"published/extra_frozen ({canonical_list_sha})"
    )
if canonical_list_sha != manifest_list_pin:
    errors.append(
        f"manifest published/extra_frozen list hash ({canonical_list_sha}) does not match "
        f"manifest_list_pin ({manifest_list_pin}) in scripts/check-service-install.sh"
    )

def parse_semver(ver):
    m = re.fullmatch(r"(\d+)\.(\d+)\.(\d+)", ver)
    return tuple(int(x) for x in m.groups()) if m else None

# Read RELEASE-VERSION (non-comment line) and dated sections in CHANGELOG.md.
rel_ver = ""
if not rel_ver_path.is_file():
    errors.append("missing RELEASE-VERSION")
else:
    for line in rel_ver_path.read_text(encoding="utf-8").splitlines():
        s = line.strip()
        if s and not s.startswith("#"):
            rel_ver = s
            break

dated_versions = set()
saw_1_0_0 = False
if not changelog_path.is_file():
    errors.append("missing CHANGELOG.md")
else:
    # CHANGELOG.md is reverse-chronological; everything from the top down to
    # ## [1.0.0] (inclusive) is a post-1.0 production release in any version
    # scheme, while entries below 1.0.0 are pre-1.0/retired CalVer history.
    for line in changelog_path.read_text(encoding="utf-8").splitlines():
        m = re.match(r"^## \[(\d+\.\d+\.\d+)\] - \d{4}-\d{2}-\d{2}\b", line.strip())
        if m:
            ver = m.group(1)
            dated_versions.add(ver)
            if ver == "1.0.0":
                saw_1_0_0 = True
                break
    if not saw_1_0_0:
        errors.append("CHANGELOG.md is missing the dated 1.0.0 section")

rv_tuple = parse_semver(rel_ver)
if rv_tuple is None:
    errors.append(f"could not parse RELEASE-VERSION: {rel_ver!r}")
else:
    # Require EVERY dated production release from 1.0.0 onward across all
    # version schemes (1.0.z, 1.1.0, 2.0.0, ...) AND RELEASE-VERSION itself,
    # plus contiguous 1.0.0..1.0.z up to the highest published 1.0.z.
    required_versions = set(dated_versions)
    required_versions.add(rel_ver)
    max_1_0 = max(
        (parse_semver(v)[2] for v in required_versions if parse_semver(v)[:2] == (1, 0)),
        default=-1,
    )
    for z in range(0, max_1_0 + 1):
        required_versions.add(f"1.0.{z}")
    for req in sorted(required_versions, key=parse_semver):
        if req not in published:
            errors.append(
                f"published release {req} is missing from packaging/service/published-systemd-units.json"
            )

# Verify every listed file in published + extra_frozen exists with its exact sha256,
# and collect the set of frozen legacy template names referenced by the manifest.
manifest_frozen_suffixes = set()
for group_name, entries in (("published", published), ("extra_frozen", extra_frozen)):
    for label, entry in sorted(entries.items()):
        rel = entry.get("file", "")
        want_sha = entry.get("sha256", "")
        fpath = root / rel
        if not fpath.is_file():
            errors.append(f"manifest {group_name}[{label}] file is missing: {rel}")
            continue
        got_sha = hashlib.sha256(fpath.read_bytes()).hexdigest()
        if got_sha != want_sha:
            errors.append(
                f"manifest {group_name}[{label}] {rel} sha256 mismatch: got {got_sha}, want {want_sha}"
            )
        if rel != "packaging/service/systemd.service":
            m_sfx = re.fullmatch(r"packaging/service/systemd-(.+)\.service", rel)
            if not m_sfx:
                errors.append(f"manifest {group_name}[{label}] unexpected template path: {rel}")
            else:
                manifest_frozen_suffixes.add(m_sfx.group(1))

disk_legacy = {
    p.name[len("systemd-"):-len(".service")]
    for p in svc_dir.glob("systemd-*.service")
}
if disk_legacy != manifest_frozen_suffixes:
    errors.append(
        f"frozen templates on disk {sorted(disk_legacy)} do not match manifest frozen set "
        f"{sorted(manifest_frozen_suffixes)}"
    )

install_svc = (root / "scripts/install-service.sh").read_text(encoding="utf-8")
m = re.search(r"for legacy in ([^;]+); do", install_svc)
if not m:
    errors.append("scripts/install-service.sh is missing the 'for legacy in ...; do' recognition loop")
else:
    script_legacy = set(m.group(1).split())
    if script_legacy != disk_legacy:
        errors.append(
            f"scripts/install-service.sh legacy list {sorted(script_legacy)} does not match "
            f"frozen templates on disk {sorted(disk_legacy)}"
        )

for e in errors:
    print(f"FAIL: {e}", file=sys.stderr)
sys.exit(1 if errors else 0)
PY
[[ "$census_rc" -eq 0 ]] || fail "systemd service template upgrade census failed"

# User-service & system-service rendering contract:
# - System unit (--system) retains every privileged and unprivileged hardening directive unchanged.
# - Full user unit (systemd >= 257 / probe passes) retains the full hardening set that systemd >= 257
#   enforces in an implicit PrivateUsers=self namespace, with zero root '+'/'!' Exec* prefixes and no
#   PrivateDevices= (a user manager's private /dev has a /dev/ptmx that no process can open), and
#   passes every [Service] hardening directive to systemd-run -p during live probing (single source).
# - Reduced user unit (systemd 252 / Debian 12 fallback) also omits ONLY the measured directives that
#   trigger 218/CAPABILITIES (CapabilityBoundingSet, ProtectClock, ProtectKernelModules),
#   retaining every other hardening directive and zero root '+'/'!' Exec* prefixes.
user_allow_rc=0
python3 -I - "$root" <<'PY' || user_allow_rc=$?
import os, pathlib, re, subprocess, sys, tempfile

root = pathlib.Path(sys.argv[1])
reduced_omitted_keys = {
    "CapabilityBoundingSet",
    "ProtectClock",
    "ProtectKernelModules",
}
allowed_full_user_keys = {
    "Type",
    "NotifyAccess",
    "EnvironmentFile",
    "ExecStart",
    "ExecCondition",
    "ExecStartPre",
    "ExecReload",
    "Restart",
    "RestartSec",
    "RestartPreventExitStatus",
    "OOMPolicy",
    "KillMode",
    "TimeoutStopSec",
    "NoNewPrivileges",
    "ProtectSystem",
    "ProtectHome",
    "PrivateTmp",
    "RuntimeDirectory",
    "RuntimeDirectoryMode",
    "BindPaths",
    "DeviceAllow",
    "ProtectClock",
    "ProtectKernelModules",
    "ProtectControlGroups",
    "ReadOnlyPaths",
    "RestrictNamespaces",
    "RestrictSUIDSGID",
    "RestrictRealtime",
    "LockPersonality",
    "MemoryDenyWriteExecute",
    "SystemCallArchitectures",
    "SystemCallFilter",
    "SystemCallErrorNumber",
    "ReadWritePaths",
    "CapabilityBoundingSet",
    "AmbientCapabilities",
    "UMask",
}
allowed_reduced_user_keys = allowed_full_user_keys - reduced_omitted_keys

required_common_user_lines = {
    "NoNewPrivileges=true",
    "ProtectSystem=full",
    "ProtectControlGroups=true",
    "BindPaths=-/dev/net/tun",
    "DeviceAllow=/dev/net/tun rw",
    "ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing",
    "RuntimeDirectory=olivares",
    "RuntimeDirectoryMode=0700",
    "RestrictNamespaces=user net mnt pid ipc uts",
    "RestrictSUIDSGID=true",
    "RestrictRealtime=true",
    "LockPersonality=true",
    "SystemCallArchitectures=native",
    "SystemCallFilter=seccomp",
    "SystemCallErrorNumber=EPERM",
    "UMask=0027",
}
required_full_only_user_lines = {
    "CapabilityBoundingSet=",
    "ProtectClock=true",
    "ProtectKernelModules=true",
}
required_system_lines = {
    "ProtectSystem=full",
    "PrivateDevices=true",
    "BindPaths=-/dev/net/tun",
    "DeviceAllow=/dev/net/tun rw",
    "ProtectClock=true",
    "ProtectKernelModules=true",
    "ProtectControlGroups=true",
    "ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing",
    "CapabilityBoundingSet=CAP_NET_BIND_SERVICE",
    "AmbientCapabilities=CAP_NET_BIND_SERVICE",
    "SystemCallFilter=seccomp",
}

def check_exec_prefixes(label, key, val, errors):
    if not key.startswith("Exec"):
        return
    m_pre = re.match(r"^([-@+!:]+)", val)
    if m_pre and ("+" in m_pre.group(1) or "!" in m_pre.group(1)):
        errors.append(f"{label} [Service] kept root modifier in {key}={val!r}")

def render_user_profile(td_path, tag, systemd_ver):
    u_root = td_path / f"u-root-{tag}"
    u_home = td_path / f"u-home-{tag}"
    # Populate the target root's libsystemd-shared-<ver>.so so offline --root
    # reads the TARGET root's systemd version (never the host's systemctl).
    lib_dir = u_root / "usr/lib/systemd"
    lib_dir.mkdir(parents=True)
    (lib_dir / f"libsystemd-shared-{systemd_ver}.so").write_text("", encoding="utf-8")
    bin_rel = pathlib.Path(str(u_home).lstrip("/")) / ".local/bin/olivares"
    u_bin_staged = u_root / bin_rel
    u_bin_staged.parent.mkdir(parents=True)
    u_bin_staged.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    u_bin_staged.chmod(0o755)
    env_u = {
        "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
        "HOME": str(u_home),
        "OLIVARES_OS": "linux",
        "OLIVARES_ASSET_ROOT": str(root),
    }
    res_u = subprocess.run(
        ["/bin/sh", str(root / "scripts/install-service.sh"),
         "--user", "--root", str(u_root), "--init", "systemd",
         "--binary", str(u_home / ".local/bin/olivares")],
        env=env_u, capture_output=True, text=True, check=False,
    )
    unit = u_root / str(u_home).lstrip("/") / ".config/systemd/user/olivares.service"
    return res_u, unit

probe_excluded_keys = {
    "Type",
    "NotifyAccess",
    "User",
    "Group",
    "EnvironmentFile",
    "Restart",
    "RestartSec",
    "RestartPreventExitStatus",
    "OOMPolicy",
    "KillMode",
    "TimeoutStopSec",
    "RuntimeDirectory",
    "RuntimeDirectoryMode",
    "StateDirectory",
    "ReadWritePaths",
}

def service_hardening_lines(unit_path):
    section = None
    out = []
    for raw in unit_path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("[") and line.endswith("]"):
            section = line
            continue
        if section != "[Service]":
            continue
        m = re.match(r"^([A-Za-z0-9]+)=(.*)$", line)
        if not m:
            continue
        k = m.group(1)
        if k in probe_excluded_keys or k.startswith("Exec"):
            continue
        out.append(line)
    return out

errors = []
with tempfile.TemporaryDirectory(prefix="olv-check-user-unit.") as td:
    td_path = pathlib.Path(td)

    # 1. Full user profile (systemd 257)
    res_full, unit_full = render_user_profile(td_path, "full", 257)
    if res_full.returncode != 0:
        errors.append(f"failed to render full user unit: rc={res_full.returncode} {res_full.stderr}")
    else:
        section = None
        seen = set()
        for raw in unit_full.read_text(encoding="utf-8").splitlines():
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            if line.startswith("[") and line.endswith("]"):
                section = line
                continue
            if section == "[Service]":
                seen.add(line)
                m = re.match(r"^([A-Za-z0-9]+)=(.*)$", line)
                if not m:
                    errors.append(f"unparsed line in full user [Service]: {line}")
                    continue
                k, v = m.groups()
                if k not in allowed_full_user_keys:
                    errors.append(f"full user unit [Service] contains unallowed directive {k}={v!r}")
                check_exec_prefixes("full user unit", k, v, errors)
        for req in sorted(required_common_user_lines | required_full_only_user_lines):
            if req not in seen:
                errors.append(f"full user unit [Service] lost hardening directive: {req}")

    # 2. Reduced user profile (systemd 252 / Debian 12)
    res_red, unit_red = render_user_profile(td_path, "reduced", 252)
    if res_red.returncode != 0:
        errors.append(f"failed to render reduced user unit: rc={res_red.returncode} {res_red.stderr}")
    else:
        section = None
        seen = set()
        for raw in unit_red.read_text(encoding="utf-8").splitlines():
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            if line.startswith("[") and line.endswith("]"):
                section = line
                continue
            if section == "[Service]":
                seen.add(line)
                m = re.match(r"^([A-Za-z0-9]+)=(.*)$", line)
                if not m:
                    errors.append(f"unparsed line in reduced user [Service]: {line}")
                    continue
                k, v = m.groups()
                if k not in allowed_reduced_user_keys:
                    errors.append(
                        f"reduced user unit [Service] contains directive {k}={v!r} that fails on systemd 252 or is unallowed"
                    )
                check_exec_prefixes("reduced user unit", k, v, errors)
        for req in sorted(required_common_user_lines):
            if req not in seen:
                errors.append(f"reduced user unit [Service] lost hardening directive: {req}")

    # 3. System unit (--system)
    s_root = td_path / "s-root"
    s_bin = s_root / "usr/local/bin/olivares"
    s_bin.parent.mkdir(parents=True)
    s_bin.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    s_bin.chmod(0o755)
    env_s = {
        "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
        "OLIVARES_OS": "linux",
        "OLIVARES_ASSET_ROOT": str(root),
    }
    res_s = subprocess.run(
        ["/bin/sh", str(root / "scripts/install-service.sh"),
         "--system", "--root", str(s_root), "--init", "systemd",
         "--binary", "/usr/local/bin/olivares"],
        env=env_s, capture_output=True, text=True, check=False,
    )
    if res_s.returncode != 0:
        errors.append(f"failed to render system unit: rc={res_s.returncode} {res_s.stderr}")
    else:
        s_lines = set((s_root / "etc/systemd/system/olivares.service").read_text(encoding="utf-8").splitlines())
        for req in sorted(required_system_lines):
            if req not in s_lines:
                errors.append(f"system unit lost hardening directive: {req}")

    # 4. Probe property parity: live systemd-run -p arguments MUST match every
    # [Service] hardening line of the rendered full user unit (and reduced must
    # omit only reduced_omitted_keys) plus RuntimeMaxSec= time limit.
    if unit_full.is_file():
        want_full_props = service_hardening_lines(unit_full)
        want_red_props = [l for l in want_full_props if l.split("=", 1)[0] not in reduced_omitted_keys]
        p_home = td_path / "p-home"
        p_fake = td_path / "p-fakebin"
        p_fake.mkdir(parents=True)
        (p_home / ".local/bin").mkdir(parents=True)
        p_bin = p_home / ".local/bin/olivares"
        p_bin.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
        p_bin.chmod(0o755)
        p_log = td_path / "probe-props.log"
        srun = p_fake / "systemd-run"
        srun.write_text(
            "#!/bin/sh\n"
            "props=''\n"
            "has_full=0\n"
            "while [ $# -gt 0 ]; do\n"
            "  if [ \"$1\" = -p ]; then\n"
            "    shift\n"
            "    case \"$1\" in CapabilityBoundingSet=|ProtectClock=true|ProtectKernelModules=true) has_full=1 ;; esac\n"
            "    props=\"$props$1\n\"\n"
            "  elif [ \"$1\" = -- ]; then\n"
            "    break\n"
            "  fi\n"
            "  shift\n"
            "done\n"
            "printf '===CALL===\\n%s' \"$props\" >>\"$PROBE_PROPS_LOG\"\n"
            "if [ \"$has_full\" -eq 1 ]; then\n"
            "  printf 'Main processes terminated with: code=exited, status=218/CAPABILITIES\\n' >&2\n"
            "  exit 1\n"
            "fi\n"
            "exit 0\n",
            encoding="utf-8",
        )
        srun.chmod(0o755)
        env_p = {
            "PATH": f"{p_fake}:{os.environ.get('PATH', '/usr/bin:/bin')}",
            "HOME": str(p_home),
            "OLIVARES_OS": "linux",
            "OLIVARES_ASSET_ROOT": str(root),
            "PROBE_PROPS_LOG": str(p_log),
        }
        res_p = subprocess.run(
            ["/bin/sh", str(root / "scripts/install-service.sh"),
             "--user", "--init", "systemd", "--binary", str(p_bin)],
            env=env_p, capture_output=True, text=True, check=False,
        )
        if res_p.returncode != 0:
            errors.append(f"probe parity harness failed: rc={res_p.returncode} {res_p.stderr}")
        else:
            calls = [
                [ln for ln in blk.splitlines() if ln]
                for blk in p_log.read_text(encoding="utf-8").split("===CALL===\n")
                if blk.strip()
            ]
            if len(calls) != 3:
                errors.append(f"probe parity expected 3 systemd-run calls (baseline, full, reduced), got {len(calls)}")
            else:
                for idx, cname in ((0, "baseline"), (1, "full"), (2, "reduced")):
                    if not any(ln.startswith("RuntimeMaxSec=") for ln in calls[idx]):
                        errors.append(f"{cname} probe missing RuntimeMaxSec= time limit")
                got_full = [ln for ln in calls[1] if not ln.startswith("RuntimeMaxSec=")]
                got_red = [ln for ln in calls[2] if not ln.startswith("RuntimeMaxSec=")]
                if got_full != want_full_props:
                    errors.append(
                        f"full probe -p list differs from rendered full user unit hardening lines:\n"
                        f"  missing: {sorted(set(want_full_props) - set(got_full))}\n"
                        f"  extra:   {sorted(set(got_full) - set(want_full_props))}"
                    )
                if got_red != want_red_props:
                    errors.append(
                        f"reduced probe -p list differs from rendered reduced user unit hardening lines:\n"
                        f"  missing: {sorted(set(want_red_props) - set(got_red))}\n"
                        f"  extra:   {sorted(set(got_red) - set(want_red_props))}"
                    )

for e in errors:
    print(f"FAIL: {e}", file=sys.stderr)
sys.exit(1 if errors else 0)
PY
[[ "$user_allow_rc" -eq 0 ]] || fail "systemd user-unit directive allowlist check failed"

if [[ "$failures" -ne 0 ]]; then
  printf 'service install contract: %d failure(s)\n' "$failures" >&2
  exit 1
fi
printf 'service install contract: OK\n'
