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

# Implicit privilege: the installers never run sudo. They may print a root step for the person to
# run, so the scan reads them as the shell does instead of matching lines: a sudo the shell would
# run, or text that could become a command, is a finding; text a print command writes is not.
#   - sudo as a word the shell sees unquoted (a command, an argument such as `env sudo`), or any sudo
#     inside a command substitution, which runs;
#   - sudo in quoted text or a here-document, unless that text is an argument of a print command
#     (printf, echo, say, err, diag) or the here-document of a `cat` that writes to its output;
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


def findings_in(path, src):
    commands, written = [], set()
    scan(src, 1, commands, written)
    out = []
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
  for call in 'mount:read-only bind mounts' 'setpriority:lower scheduling priority' 'pivot_root umount2:pasta daemon jail'; do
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

if [[ "$failures" -ne 0 ]]; then
  printf 'service install contract: %d failure(s)\n' "$failures" >&2
  exit 1
fi
printf 'service install contract: OK\n'
