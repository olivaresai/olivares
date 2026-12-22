#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Hermetic DIST-24-03 battery. Named mutants prove that the release wiring, route
# contract, pin and verify-before-exec invariant are all observed by the gate.
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
# Keep executable test doubles off a commonly noexec /tmp. The default is a
# sibling of the checkout, never a path inside the repository under test.
scratch_parent="${OLIVARES_TEST_SCRATCH_ROOT:-$(dirname -- "$root")}"
scratch="$(mktemp -d "$scratch_parent/.olivares-release-installer-test.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
passes=0
case_ok() { printf 'ok %d - %s\n' "$((passes += 1))" "$1"; }
expect_rc() {
  local want="$1" label="$2"
  shift 2
  set +e
  "$@" >"$scratch/out" 2>"$scratch/err"
  local got=$?
  set -e
  [[ "$got" -eq "$want" ]] || {
    printf 'not ok - %s (wanted rc=%s, got rc=%s)\n' "$label" "$want" "$got" >&2
    sed -n '1,120p' "$scratch/out" >&2
    sed -n '1,120p' "$scratch/err" >&2
    exit 1
  }
  case_ok "$label"
}

expect_rc 0 "canonical installer contract" bash "$root/scripts/check-release-installer.sh"

rendered="$scratch/olivares-install-1.0.0.sh"
expect_rc 0 "renderer produces a pinned asset" \
  bash "$root/scripts/render-release-installer.sh" 1.0.0 "$rendered"
[[ "$(stat -c '%a' "$rendered")" = 755 ]] || {
  printf 'rendered asset mode is not 0755\n' >&2
  exit 1
}
grep -Fq "EMBEDDED_VERSION='1.0.0'" "$rendered"
if grep -Fq '@OLIVARES_INSTALLER_VERSION@' "$rendered"; then
  printf 'rendered asset retains the source marker\n' >&2
  exit 1
fi
case_ok "rendered asset has the exact pin and no marker"

# Resolve real installer inputs against a closed release fixture. A wrong tag is
# a missing download, even if its asset basename happens to match another era.
expect_rc 0 "latest, requested and rendered versions download the tag of their era" \
  python3 - "$root" "$scratch" <<'PYERA'
import hashlib
import json
import os
import pathlib
import pty
import shutil
import subprocess
import sys
import tarfile

root, scratch = map(pathlib.Path, sys.argv[1:])
era = scratch / "era"
fixture = era / "release"
fakebin = era / "bin"
fixture.mkdir(parents=True)
fakebin.mkdir()
for version in ("1.0.0", "1.1.0", "1.10.0"):
    payload = era / version
    payload.mkdir()
    binary = payload / "olivares"
    binary.write_text(f"#!/bin/sh\nprintf 'Olivares AI {version}\\n'\n")
    binary.chmod(0o755)
    archive = fixture / f"olivares_{version}_linux_amd64.tar.gz"
    with tarfile.open(archive, "w:gz") as handle:
        handle.add(binary, arcname="olivares")
    stage = fixture / f"olivares-install-{version}.sh"
    subprocess.run(["bash", str(root / "scripts/render-release-installer.sh"),
                    version, str(stage)], check=True, capture_output=True, timeout=20)
rows = []
for asset in fixture.iterdir():
    rows.append(f"{hashlib.sha256(asset.read_bytes()).hexdigest()}  {asset.name}")
(fixture / "checksums.txt").write_text("\n".join(rows) + "\n")
(fixture / "checksums.txt.sig").write_text("test signature\n")
(fixture / "checksums.txt.pem").write_text("test certificate\n")
(fakebin / "curl").write_text(r"""#!/usr/bin/env python3
import os, pathlib, sys
args = sys.argv[1:]
url = next(arg for arg in args if arg.startswith('https://'))
with open(os.environ['ERA_URL_LOG'], 'a') as log:
    log.write(url + '\n')
if url == 'https://fixture.invalid/olivaresai/olivares/releases/latest':
    if os.environ.get('ERA_LATEST_FAIL') == '1':
        sys.exit(22)
    latest = os.environ['ERA_LATEST']
    if '-w' in args:
        print(f'https://fixture.invalid/olivaresai/olivares/releases/tag/{latest}', end='')
    else:
        print(f'HTTP/2 302\r\nlocation: https://fixture.invalid/olivaresai/olivares/releases/tag/{latest}\r\n')
elif url == 'https://api.override.invalid/repos/olivaresai/olivares/releases/latest':
    if os.environ.get('ERA_API_FAIL') == '1':
        sys.exit(22)
    print('{"tag_name": "' + os.environ['ERA_API_LATEST'] + '"}')
elif 'api.fixture.invalid' in url or 'api.github.com' in url:
    sys.exit('unexpected GitHub API call: ' + url)
else:
    prefix = 'https://fixture.invalid/olivaresai/olivares/releases/download/' + os.environ['ERA_EXPECT_TAG'] + '/'
    if not url.startswith(prefix) or '/' in url[len(prefix):]:
        sys.exit('unexpected release download: ' + url)
    data = (pathlib.Path(os.environ['ERA_FIXTURE']) / url[len(prefix):]).read_bytes()
    pathlib.Path(args[args.index('-o') + 1]).write_bytes(data)
""")
(fakebin / "cosign").write_text(r"""#!/bin/sh
set -eu
printf "%s\n" "$*" >>"$ERA_COSIGN_LOG"
cert=""
exact=""
re=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --certificate) cert="$2"; shift 2 ;;
    --certificate-identity) exact="$2"; shift 2 ;;
    --certificate-identity-regexp) re="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ -n "${ERA_CERT_IDENTITY:-}" ]; then
  if [ -n "$exact" ]; then
    [ "$exact" = "$ERA_CERT_IDENTITY" ] || { printf 'cosign fixture: got %s, want %s\n' "$ERA_CERT_IDENTITY" "$exact" >&2; exit 1; }
  elif [ -n "$re" ]; then
    grep -Eq -- "$re" <<IDENTITY || { printf 'cosign fixture: %s did not match %s\n' "$ERA_CERT_IDENTITY" "$re" >&2; exit 1; }
$ERA_CERT_IDENTITY
IDENTITY
  else
    exit 1
  fi
fi
exit 0
""")
for tool in fakebin.iterdir():
    tool.chmod(0o755)

install = root / "scripts/install.sh"
bootstrap = root / "scripts/install-bootstrap.sh"
rendered = fixture / "olivares-install-1.0.0.sh"
# These expectations are literal; neither the fixture nor the oracle derives tags.
monthly = fixture / "olivares-install-1.1.0.sh"
cases = [
    ("latest release", install, "", "1.1.0", "1.1.0"),
    ("explicit release", install, "1.1.0", "", "1.1.0"),
    ("bootstrap release", bootstrap, "1.1.0", "", "1.1.0"),
    ("rendered release pin", monthly, "", "", "1.1.0"),
    ("next release", install, "1.10.0", "", "1.10.0"),
    ("interactive bootstrap latest release", bootstrap, "", "1.0.0", "1.0.0"),
    ("piped bootstrap without --version installs latest", bootstrap, "", "1.1.0", "1.1.0"),
    ("rendered default pin", rendered, "", "", "1.0.0"),
    ("rendered exact input", rendered, "1.0.0", "", "1.0.0"),
]

failures = []
for index, (label, script, requested, latest, tag) in enumerate(cases):
    url_log = era / f"urls-{index}"
    destination = era / f"installed-{index}"
    cosign_log = era / f"cosign-{index}"
    env = dict(os.environ, PATH=f"{fakebin}:/usr/bin:/bin", CI="0",
               OLIVARES_NONINTERACTIVE="0", OLIVARES_VERSION="", OLIVARES_COSIGN="",
               OLIVARES_GITHUB_API_URL="",
               OLIVARES_OS="linux", OLIVARES_ARCH="amd64",
               OLIVARES_GITHUB_URL="https://fixture.invalid",
               ERA_FIXTURE=str(fixture), ERA_URL_LOG=str(url_log),
               ERA_LATEST=latest, ERA_EXPECT_TAG=tag, ERA_COSIGN_LOG=str(cosign_log),
               ERA_CERT_IDENTITY=f"https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/{tag}")
    args = ["/bin/sh", str(script), "--bindir", str(destination)]
    if requested:
        args += ["--version", requested]
    if label == "piped bootstrap without --version installs latest":
        result = subprocess.run(["/bin/sh", "-s", "--", *args[2:]], env=env,
                                input=script.read_text(), capture_output=True,
                                text=True, timeout=20)
    else:
        master, slave = pty.openpty()
        try:
            result = subprocess.run(args, env=env, stdin=slave, capture_output=True,
                                    text=True, timeout=20)
        finally:
            os.close(slave)
            os.close(master)
    urls = url_log.read_text().splitlines() if url_log.exists() else []
    version = tag.removeprefix("v")
    archive_url = f"https://fixture.invalid/olivaresai/olivares/releases/download/{tag}/olivares_{version}_linux_amd64.tar.gz"
    installed = destination / "olivares"
    if result.returncode != 0 or archive_url not in urls or not os.access(installed, os.X_OK):
        failures.append(label)
        print(f"not ok - {label}: rc={result.returncode}; URLs={urls}", file=sys.stderr)
        print(result.stderr, file=sys.stderr)
    else:
        assert installed.read_bytes() == (era / version / "olivares").read_bytes(), label
        if script == rendered:
            assert not any('/releases/latest' in url for url in urls), label
        assert not any('api.github.com' in url or 'api.fixture.invalid' in url for url in urls), urls
        calls = cosign_log.read_text().splitlines()
        want_id = f"--certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/{tag}"
        assert calls and all(want_id in call and '--certificate-identity-regexp' not in call for call in calls), (label, calls)
        if label == "piped bootstrap without --version installs latest":
            assert urls[0] == 'https://fixture.invalid/olivaresai/olivares/releases/latest', urls
            assert len(calls) == 2 and all(call.startswith('verify-blob ') for call in calls), calls
        print(f"ok - {label}")

# Cross-tag signature substitution: presenting a valid certificate for another release tag
# (1.0.0) while installing 1.1.0 must be refused by both install.sh and install-bootstrap.sh.
for cross_label, cross_script in (("install.sh", install), ("install-bootstrap.sh", bootstrap)):
    url_log = era / f"cross-urls-{cross_label}"
    destination = era / f"cross-install-{cross_label}"
    cosign_log = era / f"cross-cosign-{cross_label}"
    cross_env = dict(os.environ, PATH=f"{fakebin}:/usr/bin:/bin", CI="0",
                     OLIVARES_NONINTERACTIVE="0", OLIVARES_VERSION="", OLIVARES_COSIGN="",
                     OLIVARES_OS="linux", OLIVARES_ARCH="amd64",
                     OLIVARES_GITHUB_URL="https://fixture.invalid",
                     ERA_FIXTURE=str(fixture), ERA_URL_LOG=str(url_log),
                     ERA_LATEST="", ERA_EXPECT_TAG="1.1.0", ERA_COSIGN_LOG=str(cosign_log),
                     ERA_CERT_IDENTITY="https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0")
    result = subprocess.run(["/bin/sh", str(cross_script), "--version", "1.1.0",
                             "--bindir", str(destination)],
                            env=cross_env, capture_output=True, text=True, timeout=20)
    assert result.returncode == 1, (cross_label, result.stdout, result.stderr)
    assert not (destination / "olivares").exists(), cross_label
    print(f"ok - {cross_label} refuses a valid signature from another release tag")

# Latest resolution failure produces a clear message naming --version MAJOR.MINOR.PATCH.
for fail_label, fail_script in (("install.sh", install), ("install-bootstrap.sh", bootstrap)):
    url_log = era / f"latest-fail-{fail_label}"
    fail_env = dict(os.environ, PATH=f"{fakebin}:/usr/bin:/bin", CI="0",
                    OLIVARES_NONINTERACTIVE="0", OLIVARES_VERSION="", OLIVARES_COSIGN="",
                    OLIVARES_GITHUB_API_URL="",
                    OLIVARES_OS="linux", OLIVARES_ARCH="amd64",
                    OLIVARES_GITHUB_URL="https://fixture.invalid",
                    ERA_FIXTURE=str(fixture), ERA_URL_LOG=str(url_log),
                    ERA_LATEST="", ERA_LATEST_FAIL="1", ERA_EXPECT_TAG="", ERA_COSIGN_LOG=str(era / f"fail-cosign-{fail_label}"))
    result = subprocess.run(["/bin/sh", str(fail_script), "--dry-run"],
                            env=fail_env, capture_output=True, text=True, timeout=20)
    assert result.returncode == 1, (fail_label, result.stdout, result.stderr)
    assert "--version MAJOR.MINOR.PATCH" in result.stderr, (fail_label, result.stderr)
    print(f"ok - {fail_label} reports a clear error when latest redirect fails")

# BusyBox wget and wget2 fallback: no curl on PATH, wget rejects --max-redirect and
# suppresses headers when -q is combined with -S.
wgetbin = era / "wget-only-bin"
wgetbin.mkdir()
for util in ("sh", "sed", "tr", "tail", "awk", "grep", "uname", "mktemp", "rm",
             "mkdir", "tar", "chmod", "dirname", "sha256sum", "shasum", "install",
             "mv", "cat", "env"):
    found = shutil.which(util)
    if found:
        (wgetbin / util).symlink_to(found)
(wgetbin / "cosign").symlink_to(fakebin / "cosign")
(wgetbin / "wget").write_text(f"""#!{sys.executable}
import os, sys
args = sys.argv[1:]
for arg in args:
    if arg.startswith('--max-redirect'):
        print('wget: unrecognized option: ' + arg, file=sys.stderr)
        sys.exit(1)
url = next(arg for arg in args if arg.startswith('https://'))
with open(os.environ['ERA_URL_LOG'], 'a') as log:
    log.write(url + '\\n')
if '--spider' in args:
    has_q = any(a == '--quiet' or (a.startswith('-') and not a.startswith('--') and 'q' in a[1:]) for a in args)
    has_s = any(a == '--server-response' or (a.startswith('-') and not a.startswith('--') and 'S' in a[1:]) for a in args)
    if has_s and not has_q:
        tag = os.environ['ERA_LATEST']
        if os.environ.get('ERA_WGET_STYLE') == 'wget2':
            print('[0] Checking ' + repr(url) + ' ...\\nHTTP response 302  [' + url + ']\\nEnqueue https://fixture.invalid/olivaresai/olivares/releases/tag/' + tag + '\\nHTTP response 200  [https://fixture.invalid/olivaresai/olivares/releases/tag/' + tag + ']', file=sys.stderr)
        else:
            print('HTTP/1.1 302 Found\\r\\n  Location: https://fixture.invalid/olivaresai/olivares/releases/tag/' + tag + '\\r\\n', file=sys.stderr)
    sys.exit(0)
sys.exit('unexpected wget args: ' + repr(args))
""")
(wgetbin / "wget").chmod(0o755)
for w_style in ("busybox", "wget2"):
    for w_label, w_script in (("install.sh", install), ("install-bootstrap.sh", bootstrap)):
        url_log = era / f"wget-urls-{w_style}-{w_label}"
        w_env = dict(os.environ, PATH=str(wgetbin), CI="0",
                     OLIVARES_NONINTERACTIVE="0", OLIVARES_VERSION="", OLIVARES_COSIGN="",
                     OLIVARES_GITHUB_API_URL="",
                     OLIVARES_OS="linux", OLIVARES_ARCH="amd64",
                     OLIVARES_GITHUB_URL="https://fixture.invalid",
                     ERA_URL_LOG=str(url_log), ERA_LATEST="1.1.0", ERA_WGET_STYLE=w_style)
        result = subprocess.run(["/bin/sh", str(w_script), "--dry-run"],
                                env=w_env, capture_output=True, text=True, timeout=20)
        assert result.returncode == 0, (w_style, w_label, result.stdout, result.stderr)
        assert "  version: 1.1.0" in result.stdout, (w_style, w_label, result.stdout)
        assert url_log.read_text().splitlines() == ["https://fixture.invalid/olivaresai/olivares/releases/latest"], (w_style, w_label)
        print(f"ok - {w_label} resolves latest through {w_style} wget without curl")

# OLIVARES_GITHUB_API_URL override continues to be honored when explicitly set, while still
# binding cosign to the exact resolved tag.
for api_label, api_script in (("install.sh", install), ("install-bootstrap.sh", bootstrap)):
    url_log = era / f"api-urls-{api_label}"
    destination = era / f"api-install-{api_label}"
    cosign_log = era / f"api-cosign-{api_label}"
    api_env = dict(os.environ, PATH=f"{fakebin}:/usr/bin:/bin", CI="0",
                   OLIVARES_NONINTERACTIVE="0", OLIVARES_VERSION="", OLIVARES_COSIGN="",
                   OLIVARES_OS="linux", OLIVARES_ARCH="amd64",
                   OLIVARES_GITHUB_URL="https://fixture.invalid",
                   OLIVARES_GITHUB_API_URL="https://api.override.invalid",
                   ERA_FIXTURE=str(fixture), ERA_URL_LOG=str(url_log),
                   ERA_LATEST="1.1.0", ERA_API_LATEST="1.0.0", ERA_EXPECT_TAG="1.0.0",
                   ERA_COSIGN_LOG=str(cosign_log),
                   ERA_CERT_IDENTITY="https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0")
    result = subprocess.run(["/bin/sh", str(api_script), "--bindir", str(destination)],
                            env=api_env, capture_output=True, text=True, timeout=20)
    assert result.returncode == 0, (api_label, result.stdout, result.stderr)
    urls = url_log.read_text().splitlines()
    assert "https://api.override.invalid/repos/olivaresai/olivares/releases/latest" in urls, (api_label, urls)
    assert not any(u.endswith("/releases/latest") and "fixture.invalid" in u for u in urls), (api_label, urls)
    assert (destination / "olivares").read_bytes() == (era / "1.0.0" / "olivares").read_bytes(), api_label
    calls = cosign_log.read_text().splitlines()
    want_id = "--certificate-identity https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0"
    assert calls and all(want_id in call and "--certificate-identity-regexp" not in call for call in calls), (api_label, calls)
    fail_api_env = dict(api_env, ERA_API_FAIL="1")
    fail_res = subprocess.run(["/bin/sh", str(api_script), "--dry-run"],
                              env=fail_api_env, capture_output=True, text=True, timeout=20)
    assert fail_res.returncode == 1 and "--version MAJOR.MINOR.PATCH" in fail_res.stderr, (api_label, fail_res.stderr)
    print(f"ok - {api_label} honors explicit OLIVARES_GITHUB_API_URL with tag-bound verification")

# A pin is required only when automation requests it explicitly, not because the
# person's one-line installer arrives on stdin through a pipe.
for variable, value in (("CI", "1"), ("CI", "true"), ("OLIVARES_NONINTERACTIVE", "1")):
    url_log = era / f"refused-{variable}-{value}"
    destination = era / f"refused-install-{variable}-{value}"
    refusal_env = dict(env, **{variable: value}, ERA_URL_LOG=str(url_log))
    result = subprocess.run(["/bin/sh", "-s", "--", "--bindir", str(destination)],
                            env=refusal_env, input=bootstrap.read_text(),
                            capture_output=True, text=True, timeout=20)
    assert result.returncode == 1 and 'must pin --version' in result.stderr, result.stderr
    assert not url_log.exists() and not destination.exists(), 'unpinned automation reached the release API or install destination'
    print(f"ok - explicit {variable}={value} without --version refuses before downloads")
assert not failures, failures

# Copying the printed export and next command must work for an off-PATH prefix,
# including shell metacharacters in its literal directory name.
destination = era / "person's install $literal `text`"
env = dict(env, PATH=f'{fakebin}:/usr/bin:/bin', ERA_EXPECT_TAG='1.0.0',
           ERA_CERT_IDENTITY='https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0')
result = subprocess.run(['/bin/sh', str(install), '--version', '1.0.0',
                         '--bindir', str(destination)],
                        env=env, capture_output=True, text=True, timeout=20)
assert result.returncode == 0, result.stderr
lines = result.stdout.splitlines()
exports = [line.strip() for line in lines if line.strip().startswith('export PATH=')]
assert len(exports) == 1, result.stdout
next_command = next(line.removeprefix('Next: ') for line in lines if line.startswith('Next: '))
assert lines.index(next(line for line in lines if line.strip() == exports[0])) < lines.index('Next: ' + next_command)
shell = subprocess.run(['/bin/sh', '-c', exports[0] + '\ncommand -v olivares\n' + next_command],
                       env=env, capture_output=True, text=True, timeout=20)
assert shell.returncode == 0, shell.stderr
assert str(destination / 'olivares') in shell.stdout, shell.stdout
# Running the printed Next command alone in the same shell (without running export first) must also work.
direct = subprocess.run(['/bin/sh', '-c', next_command],
                        env=env, capture_output=True, text=True, timeout=20)
assert direct.returncode == 0, direct.stderr
assert next_command != 'olivares quickstart', next_command
print('ok - off-PATH install prints a usable export and absolute next command')

# A real tar write failure must not be reported as an archive-layout defect.
# /dev/full supplies ENOSPC without filling a filesystem shared with other tests.
if pathlib.Path('/dev/full').exists():
    faultbin = era / 'write-failure-bin'
    faultbin.mkdir()
    (faultbin / 'mktemp').write_text('''#!/bin/sh
dir=$(/usr/bin/mktemp "$@") || exit
ln -s /dev/full "$dir/olivares"
printf '%s\\n' "$dir"
''')
    (faultbin / 'mktemp').chmod(0o755)
    env = dict(env, PATH=f'{faultbin}:{fakebin}:/usr/bin:/bin',
               TMPDIR=str(era), ERA_EXPECT_TAG='1.0.0')
    result = subprocess.run(['/bin/sh', str(install), '--version', '1.0.0',
                             '--bindir', str(era / 'write-failure-prefix')],
                            env=env, capture_output=True, text=True, timeout=20)
    assert result.returncode == 1, result.stderr
    assert 'does not contain a top-level' not in result.stderr, result.stderr
    assert str(era) in result.stderr and 'TMPDIR' in result.stderr, result.stderr
    assert not (era / 'write-failure-prefix' / 'olivares').exists()
    print('ok - tar write failure preserves the cause and names temporary-space recovery')
PYERA

expect_rc 0 "concurrent renders publish identical complete bytes independently of TMPDIR" \
  python3 - "$root" "$scratch" "$rendered" <<'PY'
import concurrent.futures
import os
import pathlib
import subprocess
import sys

root, scratch, reference = map(pathlib.Path, sys.argv[1:])
destination = scratch / "concurrent-installer.sh"
# A caller's unusable global temp directory must not affect publication into a
# writable output directory. This also detects the old cross-filesystem design
# deterministically on hosts where /tmp and the checkout share a filesystem.
unusable = scratch / "not-a-temp-directory"
unusable.write_text("ordinary file\n")
env = dict(os.environ, TMPDIR=str(unusable))

def render(_):
    return subprocess.run(
        ["bash", str(root / "scripts/render-release-installer.sh"),
         "1.0.0", str(destination)],
        env=env, capture_output=True, text=True, timeout=30,
    )

with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
    results = list(pool.map(render, range(8)))
assert all(result.returncode == 0 for result in results), [
    (result.returncode, result.stderr) for result in results
]
assert destination.read_bytes() == reference.read_bytes(), "partial or changed installer"
assert destination.stat().st_mode & 0o777 == 0o755, "installer mode changed"
assert not list(scratch.glob(".olivares-render-installer.*")), "render temporaries leaked"
PY

expect_rc 1 "mutant: versioned installer refuses a different requested version" \
  env OLIVARES_OS=linux OLIVARES_ARCH=amd64 /bin/sh "$rendered" \
    --version 1.9.1 --dry-run
grep -Fq 'pinned to 1.0.0' "$scratch/err"

snapshot="$scratch/olivares-install-1.0.0-SNAPSHOT-none.sh"
expect_rc 0 "snapshot hook still produces the checksum input" \
  bash "$root/scripts/render-release-installer.sh" 1.0.0-SNAPSHOT-none "$snapshot" true
grep -Fq "EMBEDDED_VERSION='SNAPSHOT'" "$snapshot"
expect_rc 1 "snapshot installer is explicitly non-installable" \
  /bin/sh "$snapshot" --dry-run
grep -Fq 'snapshot installers are not installable' "$scratch/err"

expect_rc 0 "bootstrap dry-run is network- and mutation-free" \
  env CI=1 OLIVARES_GITHUB_URL=http://must-not-be-read.invalid \
    /bin/sh "$root/scripts/install-bootstrap.sh" --version 1.0.0 --dry-run
grep -Fq 'bootstrap trust: this response is trusted through HTTPS' "$scratch/out"
expect_rc 1 "mutant: non-interactive bootstrap without a pin is refused" \
  env CI=1 /bin/sh "$root/scripts/install-bootstrap.sh" --dry-run
grep -Fq 'must pin --version' "$scratch/err"
expect_rc 0 "without cosign on PATH the plan discloses the pinned temporary copy" \
  env CI=1 PATH=/usr/bin:/bin OLIVARES_OS=linux OLIVARES_ARCH=amd64 \
    /bin/sh "$root/scripts/install-bootstrap.sh" --version 1.0.0 --dry-run
grep -Fq 'cosign: not on PATH; a temporary copy of cosign v2.6.4' "$scratch/out"
grep -Fq 'pass --install-cosign to keep it' "$scratch/out"
expect_rc 0 "second stage without cosign on PATH discloses the same, and --install-cosign" \
  env PATH=/usr/bin:/bin OLIVARES_OS=linux OLIVARES_ARCH=amd64 \
    /bin/sh "$rendered" --bindir /opt/olivares/bin --install-cosign --dry-run
grep -Fq 'cosign: not on PATH; a temporary copy of cosign v2.6.4' "$scratch/out"
grep -Fq -- '--install-cosign: that verified copy is kept at /opt/olivares/bin/cosign' "$scratch/out"
expect_rc 1 "mutant: --install-cosign is not an uninstall option" \
  env PATH=/usr/bin:/bin /bin/sh "$rendered" --uninstall --plan --install-cosign

# A host whose AppArmor restricts unprivileged user namespaces (Ubuntu 24.04 and later): the server
# could not confine, so not start, a session unless a profile lets its binary create them. The
# installer stops before installing and names the .deb. It names the one root command for the
# binary's path only where root alone can change what runs there (an install as root into
# /usr/local/bin): AppArmor attaches a profile by path, so a profile for a path the user may write
# would grant user namespaces to whatever that user puts there. Once the profile is installed and
# loaded it goes on. The host's switch and AppArmor files are read under a fake root.
sysroot="$scratch/sysroot"
userns_host() { # userns_host <sysctl value or -> <apparmor fs: yes|no>
  rm -rf "$sysroot"; mkdir -p "$sysroot/proc/sys/kernel" "$sysroot/etc/apparmor.d"
  [ "$1" = - ] || printf '%s\n' "$1" >"$sysroot/proc/sys/kernel/apparmor_restrict_unprivileged_userns"
  [ "$2" = no ] || mkdir -p "$sysroot/sys/kernel/security/apparmor"
}
aptbin="$scratch/apt-bin"; mkdir -p "$aptbin"
printf '#!/bin/sh\nexit 0\n' >"$aptbin/apt-get"
chmod 0755 "$aptbin/apt-get"
noaptbin="$scratch/no-apt-bin"; mkdir -p "$noaptbin"
python3 - "$noaptbin" <<'PYNOAPT'
import os, pathlib, shutil, sys
dst = pathlib.Path(sys.argv[1])
for tool in ("awk", "basename", "cat", "dirname", "grep", "ls", "mkdir", "printf", "sed", "sh", "tr", "uname"):
    src = shutil.which(tool, path="/usr/bin:/bin")
    if src:
        (dst / tool).symlink_to(src)
PYNOAPT
userns_install() { # userns_install [bindir]
  env PATH="$aptbin:/usr/bin:/bin" OLIVARES_OS=linux OLIVARES_ARCH=amd64 OLIVARES_TEST_SYSROOT="$sysroot" \
    /bin/sh "$rendered" --bindir "${1:-/usr/local/bin}" --dry-run
}
# The user's own directory, as the no-root install's ~/.local/bin (under this test's scratch,
# which a world-writable /tmp holds when the test runs as root).
userbin="$scratch/home/.local/bin"; mkdir -p "$userbin"
userns_host 1 yes
expect_rc 1 "a host that restricts user namespaces stops before installing into the user's own directory" userns_install "$userbin"
grep -Fq 'nothing was installed' "$scratch/err"
grep -Fq 'Recommended: install the signed .deb package with its AppArmor profile:' "$scratch/err"
grep -Fq 'curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh' "$scratch/err"
grep -Fq 'Manual APT fallback (OpenPGP key fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8):' "$scratch/err"
grep -Fq "sudo apt update && sudo apt install -y ca-certificates curl && sudo curl --proto '=https' --tlsv1.2 -fsSL https://packages.olivares.ai/olivares.sources -o /etc/apt/sources.list.d/olivares.sources && (echo '05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2  /etc/apt/sources.list.d/olivares.sources' | sudo sha256sum -c || { sudo rm -f /etc/apt/sources.list.d/olivares.sources; false; }) && sudo apt update && sudo apt install -y olivares && sudo systemctl enable --now olivares" "$scratch/err"
grep -Fq 'Or install as root with --bindir /usr/local/bin (a root-only directory) to use --apparmor-step.' "$scratch/err"
grep -Fq "No AppArmor profile is offered for $userbin/olivares" "$scratch/err"
if grep -Fq '—' "$scratch/err"; then
  printf 'AppArmor refusal must not contain em-dashes:\n' >&2; cat "$scratch/err" >&2; exit 1
fi
if grep -Eq 'apparmor_parser|sudo tee' "$scratch/err"; then
  printf 'the installer offered a profile for a binary its user can overwrite:\n' >&2; cat "$scratch/err" >&2; exit 1
fi
case_ok "a binary its user can overwrite is offered no profile: the .deb or an install as root"
expect_rc 1 "a restricted host without apt-get prints the install link instead of apt commands" \
  env PATH="$noaptbin" OLIVARES_OS=linux OLIVARES_ARCH=amd64 OLIVARES_TEST_SYSROOT="$sysroot" \
  /bin/sh "$rendered" --bindir "$userbin" --dry-run
grep -Fq 'https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install' "$scratch/err"
if grep -Fq 'sudo apt' "$scratch/err"; then
  printf 'a host without apt-get was printed apt commands:\n' >&2; cat "$scratch/err" >&2; exit 1
fi
case_ok "apt commands are gated on apt-get"
mkdir -p "$sysroot/usr/bin"
printf '#!/bin/sh\nexit 0\n' >"$sysroot/usr/bin/olivares"
chmod 0755 "$sysroot/usr/bin/olivares"
cat >"$sysroot/etc/apparmor.d/usr.bin.olivares" <<'DEBPROFILE'
abi <abi/4.0>,
include <tunables/global>

profile olivares-engine /usr/bin/olivares flags=(unconfined) {
  userns,
}
DEBPROFILE
expect_rc 1 "rerunning the installer after the .deb is installed names /usr/bin/olivares instead of setup steps" \
  userns_install "$userbin"
grep -Fq 'already installed from the .deb package at /usr/bin/olivares' "$scratch/err"
grep -Fq 'sudo /usr/bin/olivares doctor --data-dir /var/lib/olivares' "$scratch/err"
if grep -Fq 'olivares.sources' "$scratch/err"; then
  printf 'rerun after .deb install reprinted initial apt repository setup:\n' >&2; cat "$scratch/err" >&2; exit 1
fi
case_ok "rerun after .deb install points to the installed package and doctor"
rm -f "$sysroot/usr/bin/olivares" "$sysroot/etc/apparmor.d/usr.bin.olivares"
expect_rc 1 "--apparmor-step refuses a path its user can change" /bin/sh "$rendered" --apparmor-step "$userbin/olivares"
grep -Fq "no AppArmor profile is offered for $userbin/olivares" "$scratch/err"
for unnamable in '/usr/local/bin/oli*' '/usr/local/bin/o{a,b}' '/usr/local/bin/[ab]' '/usr/local/bin/x^y' '/usr/local/bin/q?'; do
  expect_rc 1 "--apparmor-step refuses $unnamable, which a profile would read as a pattern" /bin/sh "$rendered" --apparmor-step "$unnamable"
done
expect_rc 1 "--apparmor-step refuses a relative path" /bin/sh "$rendered" --apparmor-step olivares
# A directory whose access control list cannot be read is not taken for root's alone: ls prints its
# line, then fails, as it does when reading the list fails (stood in for /usr/local/bin).
fakels="$scratch/fake-ls"; mkdir -p "$fakels"
cat >"$fakels/ls" <<'FAKELS'
#!/bin/sh
for a; do p=$a; done
printf 'drwxr-xr-x 2 0 0 4096 Nov 18 00:00 %s\n' "$p"
[ "$p" = /usr/local/bin ] || exit 0
printf 'ls: %s: Input/output error\n' "$p" >&2
exit 1
FAKELS
chmod 0755 "$fakels/ls"
expect_rc 1 "--apparmor-step refuses a path where an access control list cannot be read" \
  env PATH="$fakels:/usr/bin:/bin" /bin/sh "$rendered" --apparmor-step /usr/local/bin/olivares
grep -Fq '/usr/local/bin: its owner, mode or access control list cannot be read' "$scratch/err"
case_ok "a directory whose access control list cannot be read is named, and offered no profile"
if ! step="$(/bin/sh "$rendered" --apparmor-step /usr/local/bin/olivares 2>"$scratch/err")"; then
  printf "this host's /usr/local/bin is not root's alone, so the root-owned cases cannot run here:\n" >&2; cat "$scratch/err" >&2; exit 1
fi
expect_rc 1 "a host that restricts user namespaces stops before installing into a directory only root can write" userns_install
grep -Fq 'nothing was installed' "$scratch/err"
grep -Fq 'Recommended: install the signed .deb package with its AppArmor profile:' "$scratch/err"
grep -Fq 'curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh' "$scratch/err"
grep -Fq 'Manual APT fallback (OpenPGP key fingerprint: AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8):' "$scratch/err"
grep -Fqx "  $step" "$scratch/err"
case_ok "a binary only root can change is offered the one root command for its path"
# What the printed command writes, with tee and the parser stood in, is what lets it go on.
(cd "$sysroot/etc/apparmor.d" && printf '%s\n' "$step" |
  sed -e 's#sudo tee /etc/apparmor.d/#tee ./#' -e 's# && sudo apparmor_parser -r .*##' | /bin/sh)
expect_rc 0 "the profile the command installs lets the installer go on" userns_install
printf 'snap.lxd (enforce)\n' >"$sysroot/sys/kernel/security/apparmor/profiles"
expect_rc 1 "a profile that is installed but not loaded is not enough where the loaded list can be read" userns_install
printf 'olivares-engine-usr.local.bin.olivares (unconfined)\n' >>"$sysroot/sys/kernel/security/apparmor/profiles"
expect_rc 0 "once loaded the installer goes on" userns_install
# Ubuntu refuses the list to an ordinary user at open although its mode is 0444: the installed
# profile then decides. Stood in by a list that is not there to read.
rm "$sysroot/sys/kernel/security/apparmor/profiles"; mkdir "$sysroot/sys/kernel/security/apparmor/profiles"
expect_rc 0 "a list this user cannot read leaves the installed profile to decide" userns_install
userns_host 0 yes
expect_rc 0 "a host that does not restrict user namespaces installs as before" userns_install "$userbin"
userns_host 1 no
expect_rc 0 "the switch without AppArmor policy here (a container) restricts nothing the installer can change" userns_install "$userbin"
userns_host - yes
expect_rc 0 "a kernel without the switch installs as before" userns_install "$userbin"

fixture="$scratch/fixture"
fakebin="$scratch/fakebin"
mkdir -p "$fixture" "$fakebin"
cat >"$fixture/olivares-install-1.0.0.sh" <<'STAGE'
#!/bin/sh
printf 'executed:%s\n' "$*" >"$EXEC_MARKER"
STAGE
chmod 0755 "$fixture/olivares-install-1.0.0.sh"
digest="$(sha256sum "$fixture/olivares-install-1.0.0.sh" | awk '{print $1}')"
printf '%s  %s\n' "$digest" olivares-install-1.0.0.sh >"$fixture/checksums.txt"
printf 'test-signature\n' >"$fixture/checksums.txt.sig"
printf 'test-certificate\n' >"$fixture/checksums.txt.pem"
cat >"$fakebin/curl" <<'FAKECURL'
#!/bin/sh
set -eu
url=""
dest=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    http://*|https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
[ -n "$url" ] && [ -n "$dest" ]
cp "$FIXTURE/${url##*/}" "$dest"
FAKECURL
cat >"$fakebin/cosign" <<'FAKECOSIGN'
#!/bin/sh
exit "${COSIGN_RC:-0}"
FAKECOSIGN
chmod 0755 "$fakebin/curl" "$fakebin/cosign"

marker="$scratch/executed"
common_env=(
  CI=1
  EXEC_MARKER="$marker"
  FIXTURE="$fixture"
  OLIVARES_GITHUB_URL=https://fixture.invalid
  PATH="$fakebin:/usr/bin:/bin"
)
expect_rc 1 "mutant: a bad cosign result prevents second-stage execution" \
  env "${common_env[@]}" COSIGN_RC=1 /bin/sh "$root/scripts/install-bootstrap.sh" --version 1.0.0
[[ ! -e "$marker" ]] || { printf 'second stage ran after cosign failure\n' >&2; exit 1; }

cp "$fixture/olivares-install-1.0.0.sh" "$scratch/good-stage"
printf '# checksum mutant\n' >>"$fixture/olivares-install-1.0.0.sh"
expect_rc 1 "mutant: installer bytes outside signed checksum are refused" \
  env "${common_env[@]}" COSIGN_RC=0 /bin/sh "$root/scripts/install-bootstrap.sh" --version 1.0.0
grep -Fq 'checksum mismatch' "$scratch/err"
[[ ! -e "$marker" ]] || { printf 'second stage ran after checksum mismatch\n' >&2; exit 1; }
mv "$scratch/good-stage" "$fixture/olivares-install-1.0.0.sh"

expect_rc 0 "verified second stage executes only after both checks" \
  env "${common_env[@]}" COSIGN_RC=0 /bin/sh "$root/scripts/install-bootstrap.sh" \
    --version 1.0.0 --bindir /opt/olivares/bin
grep -Fq 'executed:--version 1.0.0 --bindir /opt/olivares/bin' "$marker"

rm -f "$marker"
# The same fake curl without a cosign on PATH: the scripts must then fetch the
# pinned cosign through it and accept it only on the pinned SHA-256.
nocosign="$scratch/fakebin-nocosign"
mkdir -p "$nocosign"
cp "$fakebin/curl" "$nocosign/curl"
cat >"$fixture/cosign-linux-amd64" <<'ROGUE'
#!/bin/sh
printf 'rogue cosign executed\n' >"$EXEC_MARKER.cosign"
exit 0
ROGUE
chmod 0755 "$fixture/cosign-linux-amd64"
nocosign_env=(
  CI=1
  EXEC_MARKER="$marker"
  FIXTURE="$fixture"
  OLIVARES_GITHUB_URL=https://fixture.invalid
  OLIVARES_COSIGN_RELEASE_URL=https://fixture.invalid/cosign
  OLIVARES_OS=linux
  OLIVARES_ARCH=amd64
  PATH="$nocosign:/usr/bin:/bin"
)
expect_rc 1 "mutant: without cosign, a fetched cosign off its pinned SHA-256 is refused unexecuted (bootstrap)" \
  env "${nocosign_env[@]}" /bin/sh "$root/scripts/install-bootstrap.sh" --version 1.0.0
grep -Fq 'does not match its pinned SHA-256' "$scratch/err"
[[ ! -e "$marker.cosign" ]] || { printf 'rogue cosign was executed by the bootstrap\n' >&2; exit 1; }
[[ ! -e "$marker" ]] || { printf 'second stage ran after a rogue cosign\n' >&2; exit 1; }
expect_rc 1 "mutant: without cosign, a fetched cosign off its pinned SHA-256 is refused unexecuted (second stage)" \
  env "${nocosign_env[@]}" /bin/sh "$rendered" --bindir "$scratch/never-installed"
grep -Fq 'does not match its pinned SHA-256' "$scratch/err"
[[ ! -e "$marker.cosign" ]] || { printf 'rogue cosign was executed by the second stage\n' >&2; exit 1; }
[[ ! -e "$scratch/never-installed" ]] || { printf 'second stage installed after a rogue cosign\n' >&2; exit 1; }
# With the real pinned cosign (opt-in: OLIVARES_TEST_COSIGN_BINARY, digest checked here first)
# the temporary copy becomes the verifier: it rejects the fixture's fake signature, so the
# second stage never runs, and the refusal is cosign's, not a digest mismatch.
real_cosign="${OLIVARES_TEST_COSIGN_BINARY:-}"
if [[ -n "$real_cosign" && -f "$real_cosign" ]] &&
  [[ "$(sha256sum "$real_cosign" | awk '{print $1}')" = 309779b0c4e409186b0a80daba99041fe2cf65a920ce645013901df6211895a9 ]]; then
  cp "$real_cosign" "$fixture/cosign-linux-amd64"
  expect_rc 1 "pinned temporary cosign is the verifier: a fake signature is refused by cosign itself" \
    env "${nocosign_env[@]}" /bin/sh "$root/scripts/install-bootstrap.sh" --version 1.0.0
  grep -Fq 'cosign is not on PATH: fetching the pinned cosign v2.6.4 for linux/amd64' "$scratch/out"
  if grep -Fq 'does not match its pinned SHA-256' "$scratch/err"; then
    printf 'the real pinned cosign was reported as a digest mismatch\n' >&2
    exit 1
  fi
  [[ ! -e "$marker" ]] || { printf 'second stage ran after cosign refused the signature\n' >&2; exit 1; }
else
  printf '# skip: OLIVARES_TEST_COSIGN_BINARY is not the pinned cosign v2.6.4 linux/amd64; the real-verifier case did not run\n'
fi
rm -f "$fixture/cosign-linux-amd64"

make_mutant() {
  local name="$1"
  local dest="$scratch/$name"
  mkdir -p "$dest/scripts" "$dest/deploy/distribution" "$dest/docs"
  cp "$root/.goreleaser.yaml" "$dest/.goreleaser.yaml"
  cp "$root/README.md" "$root/INSTALL.md" "$dest/"
  cp "$root/scripts/install.sh" "$root/scripts/install-bootstrap.sh" \
    "$root/scripts/render-release-installer.sh" "$root/scripts/assert-cosign-binary.sh" "$dest/scripts/"
  cp "$root/deploy/distribution/install-endpoints.json" "$dest/deploy/distribution/"
  cp "$root/docs/RELEASE-INSTALLER.md" "$dest/docs/"
  printf '%s\n' "$dest"
}

mutant="$(make_mutant marker-mutant)"
sed -i 's/@OLIVARES_INSTALLER_VERSION@/1.0.0/' "$mutant/scripts/install.sh"
expect_rc 1 "mutant: source without the release marker is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-release-installer.sh"

mutant="$(make_mutant cosign-pin-mutant)"
sed -i 's/^    linux-arm64) printf .%s. df408e5418/    linux-arm64) printf '"'"'%s'"'"' 00408e5418/' "$mutant/scripts/install.sh"
grep -Fq '00408e5418' "$mutant/scripts/install.sh"
expect_rc 1 "mutant: an installer cosign digest that drifts from the approved table is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-release-installer.sh"
grep -Fq 'linux-arm64 digest differs from the approved table' "$scratch/err"

mutant="$(make_mutant cosign-refusal-mutant)"
sed -i 's/^resolve_cosign$/have cosign || err "cosign is required"/' "$mutant/scripts/install.sh"
expect_rc 1 "mutant: an installer that refuses without cosign instead of fetching the pinned copy is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-release-installer.sh"

mutant="$(make_mutant route-mutant)"
sed -i 's#"/olivares/install.ps1"#"/olivares/fetch.ps1"#' "$mutant/deploy/distribution/install-endpoints.json"
expect_rc 1 "mutant: endpoint alias drift is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-release-installer.sh"

mutant="$(make_mutant checksum-wiring-mutant)"
python3 - "$mutant/.goreleaser.yaml" <<'PY'
import pathlib
import sys

path = pathlib.Path(sys.argv[1])
text = path.read_text(encoding="utf-8")
needle = "    - glob: dist/olivares-install-*.sh\n"
assert text.count(needle) == 2
path.write_text(text.replace(needle, "", 1), encoding="utf-8")
PY
expect_rc 1 "mutant: upload-only installer absent from signed checksums is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-release-installer.sh"

expect_rc 0 "service-mode Next commands parse and run across user, system, custom data-dir and BusyBox tar" \
  python3 - "$root" "$scratch" <<'PYSERVICE'
import hashlib
import os
import pathlib
import shutil
import subprocess
import sys
import tarfile

root, scratch = map(pathlib.Path, sys.argv[1:])
work = scratch / "service-next"
fixture = work / "fixture"
fakebin = work / "fakebin"
fixture.mkdir(parents=True)
fakebin.mkdir()
install = root / "scripts/install.sh"

def build_release(archive_name, service_script_bytes, omit_dir_entries=False):
    payload = work / ("payload-" + archive_name)
    if payload.exists():
        shutil.rmtree(payload)
    (payload / "scripts").mkdir(parents=True)
    (payload / "packaging/service").mkdir(parents=True)
    olivares = payload / "olivares"
    olivares.write_text("""#!/bin/sh
case "$1" in
  version) printf 'olivares 1.0.0 fixture\\n'; exit 0 ;;
  config) exit 0 ;;
  doctor)
    printf '%s\\n' "$@" >"$NEXT_ARGV_LOG"
    [ "$#" -eq 3 ] && [ "$2" = "--data-dir" ] && [ "$3" = "$EXPECT_DATA_DIR" ]
    exit $?
    ;;
esac
exit 2
""", encoding="utf-8")
    olivares.chmod(0o755)
    svc = payload / "scripts/install-service.sh"
    svc.write_bytes(service_script_bytes)
    svc.chmod(0o755)
    for src in (root / "packaging/service").iterdir():
        if src.is_file():
            shutil.copy2(src, payload / "packaging/service" / src.name)
    archive = fixture / archive_name
    with tarfile.open(archive, "w:gz") as handle:
        handle.add(olivares, arcname="olivares")
        handle.add(svc, arcname="scripts/install-service.sh")
        for src in sorted((payload / "packaging/service").iterdir()):
            handle.add(src, arcname=f"packaging/service/{src.name}")
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    (fixture / "checksums.txt").write_text(f"{digest}  {archive_name}\n", encoding="utf-8")
    (fixture / "checksums.txt.sig").write_text("test-signature\n", encoding="utf-8")
    (fixture / "checksums.txt.pem").write_text("test-certificate\n", encoding="utf-8")

(fakebin / "curl").write_text("""#!/bin/sh
set -eu
url="" dest=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
cp "$SVC_FIXTURE/${url##*/}" "$dest"
""", encoding="utf-8")
(fakebin / "cosign").write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
(fakebin / "curl").chmod(0o755)
(fakebin / "cosign").chmod(0o755)

def verify_next(label, stdout, expect_dir, run_env, expect_prefix=None, forbid_sudo=False):
    next_lines = [line.removeprefix("Next: ") for line in stdout.splitlines() if line.startswith("Next: ")]
    assert len(next_lines) == 1, f"{label}: expected 1 Next line, got {next_lines!r}\n{stdout}"
    cmd = next_lines[0]
    assert "<resolved-by-service-mode>" not in cmd, f"{label}: unresolved placeholder in {cmd!r}"
    if expect_prefix is not None:
        assert cmd.startswith(expect_prefix), f"{label}: expected prefix {expect_prefix!r} in {cmd!r}"
    if forbid_sudo:
        assert not cmd.startswith("sudo "), f"{label}: unexpected sudo in {cmd!r}"
    syntax = subprocess.run(["/bin/sh", "-n", "-c", cmd], capture_output=True, text=True, timeout=15)
    assert syntax.returncode == 0, f"{label}: sh -n failed on {cmd!r}: {syntax.stderr}"
    argv_log = work / f"argv-{label.replace(' ', '_')}"
    if argv_log.exists():
        argv_log.unlink()
    exec_env = dict(run_env, NEXT_ARGV_LOG=str(argv_log), EXPECT_DATA_DIR=expect_dir)
    run = subprocess.run(["/bin/sh", "-c", cmd], env=exec_env, capture_output=True, text=True, timeout=15)
    assert run.returncode == 0, f"{label}: running {cmd!r} failed rc={run.returncode}: {run.stderr}"
    assert argv_log.read_text(encoding="utf-8").splitlines() == ["doctor", "--data-dir", expect_dir], label
    print(f"ok - {label}: {cmd}")

# 1. Real install-service.sh in --user mode (default off-PATH, custom with space, on-PATH, darwin launchd, BusyBox tar).
real_service = (root / "scripts/install-service.sh").read_bytes()
build_release("olivares_1.0.0_linux_amd64.tar.gz", real_service)
base_env = {
    k: v for k, v in os.environ.items()
    if k not in ("XDG_CONFIG_HOME", "XDG_DATA_HOME", "SUDO_USER", "DOAS_USER")
}
base_env.update(
    SVC_FIXTURE=str(fixture),
    OLIVARES_GITHUB_URL="https://fixture.invalid",
    OLIVARES_OS="linux",
    OLIVARES_ARCH="amd64",
    PATH=f"{fakebin}:/usr/bin:/bin",
)

# 1a. --user default data-dir, off-PATH
home_a = work / "home-user-default"
home_a.mkdir()
env_a = dict(base_env, HOME=str(home_a))
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(home_a / ".local/bin"), "--user", "--init", "systemd"],
    env=env_a, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("user-default-offpath", res.stdout, str(home_a / ".local/share/olivares"), env_a, forbid_sudo=True)

# 1b. --user custom data-dir with space, off-PATH
home_b = work / "home-user-space"
home_b.mkdir()
custom_b = str(home_b / "my olivares data")
env_b = dict(base_env, HOME=str(home_b))
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(home_b / ".local/bin"),
     "--user", "--init", "systemd", "--data-dir", custom_b],
    env=env_b, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("user-custom-space", res.stdout, custom_b, env_b, forbid_sudo=True)

# 1c. --user default data-dir, on-PATH
home_c = work / "home-user-onpath"
(home_c / ".local/bin").mkdir(parents=True)
env_c = dict(base_env, HOME=str(home_c), PATH=f"{home_c / '.local/bin'}:{fakebin}:/usr/bin:/bin")
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(home_c / ".local/bin"), "--user", "--init", "systemd"],
    env=env_c, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("user-default-onpath", res.stdout, str(home_c / ".local/share/olivares"), env_c,
            expect_prefix="olivares doctor --data-dir ", forbid_sudo=True)

# 1d. --user launchd (macOS path with spaces)
build_release("olivares_1.0.0_darwin_amd64.tar.gz", real_service)
home_d = work / "home-launchd-user"
(home_d / "Library/Application Support").mkdir(parents=True)
data_d = str(home_d / "Library/Application Support/Olivares")
env_d = dict(base_env, HOME=str(home_d), OLIVARES_OS="darwin")
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(home_d / ".local/bin"),
     "--user", "--init", "launchd",
     "--config", str(home_d / "Library/Preferences/dev.olivares.olivares.env"),
     "--data-dir", data_d],
    env=env_d, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("user-launchd-spaces", res.stdout, data_d, env_d, forbid_sudo=True)

# 1e. BusyBox-style tar rejecting directory operand packaging/service (N6b)
build_release("olivares_1.0.0_linux_amd64.tar.gz", real_service)
bbtar = work / "busybox-tar-bin"
bbtar.mkdir()
real_tar = shutil.which("tar")
(bbtar / "tar").write_text(f"""#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "packaging/service" ]; then
    printf 'tar: packaging/service: not found in archive\\n' >&2
    exit 1
  fi
done
exec {real_tar} "$@"
""", encoding="utf-8")
(bbtar / "tar").chmod(0o755)
home_e = work / "home-busybox-tar"
home_e.mkdir()
env_e = dict(base_env, HOME=str(home_e), PATH=f"{bbtar}:{fakebin}:/usr/bin:/bin")
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(home_e / ".local/bin"), "--user", "--init", "systemd"],
    env=env_e, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("busybox-tar-fallback", res.stdout, str(home_e / ".local/share/olivares"), env_e, forbid_sudo=True)

# 2. --system mode (hermetic fake id=0 + plan-faithful fake install-service.sh):
#    covers systemd with SUDO_USER, custom data-dir with space, openrc direct root without sudo, and launchd system spaces.
fake_sys_service = b"""#!/bin/sh
set -eu
mode= init=auto data_dir=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --system) mode=system; shift ;;
    --user) mode=user; shift ;;
    --init) init="$2"; shift 2 ;;
    --data-dir) data_dir="$2"; shift 2 ;;
    --binary|--config) shift 2 ;;
    --managed-binary|--dry-run|--start) shift ;;
    *) shift ;;
  esac
done
layout=custom
if [ -z "$data_dir" ]; then
  layout=default
  if [ "$init" = launchd ]; then
    data_dir="/Library/Application Support/Olivares"
  else
    data_dir="/var/lib/olivares"
  fi
fi
printf 'Olivares AI service installation plan\\n'
printf '  mode: %s\\n  init: %s\\n  data: %s (%s layout)\\n' "$mode" "$init" "$data_dir" "$layout"
"""
sysbin = work / "sys-fakebin"
sysbin.mkdir()
(sysbin / "id").write_text("#!/bin/sh\nprintf '0\\n'\n", encoding="utf-8")
(sysbin / "id").chmod(0o755)
sudo_log = work / "sudo.log"
(sysbin / "sudo").write_text(f"""#!/bin/sh
printf '%s\\n' "$*" >{sudo_log}
exec "$@"
""", encoding="utf-8")
(sysbin / "sudo").chmod(0o755)

build_release("olivares_1.0.0_linux_amd64.tar.gz", fake_sys_service)
sys_dest = work / "sys-dest"
env_sys_sudo = dict(base_env, PATH=f"{sysbin}:{fakebin}:/usr/bin:/bin", SUDO_USER="tester")
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(sys_dest), "--system", "--init", "systemd"],
    env=env_sys_sudo, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("system-systemd-sudo-default", res.stdout, "/var/lib/olivares", env_sys_sudo, expect_prefix="sudo ")
assert sudo_log.exists() and str(sys_dest / "olivares") in sudo_log.read_text(encoding="utf-8")
assert "is not on PATH" not in res.stdout, f"unexpected PATH note under sudo --system:\n{res.stdout}"

# --system under DOAS_USER prints runnable `doas ... doctor` and omits bogus PATH note.
doas_log = work / "doas.log"
(sysbin / "doas").write_text(f"""#!/bin/sh
printf '%s\\n' "$*" >{doas_log}
exec "$@"
""", encoding="utf-8")
(sysbin / "doas").chmod(0o755)
env_sys_doas = dict(base_env, PATH=f"{sysbin}:{fakebin}:/usr/bin:/bin", DOAS_USER="tester")
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(sys_dest), "--system", "--init", "openrc"],
    env=env_sys_doas, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("system-openrc-doas-default", res.stdout, "/var/lib/olivares", env_sys_doas, expect_prefix="doas ", forbid_sudo=True)
assert doas_log.exists() and str(sys_dest / "olivares") in doas_log.read_text(encoding="utf-8")
assert "is not on PATH" not in res.stdout, f"unexpected PATH note under doas --system:\n{res.stdout}"

# When service dry-run fails, the plan prints before the adapter's stderr error.
failing_service = b"""#!/bin/sh
printf 'Olivares AI service installation plan\\n  mode: user\\n'
printf 'error: simulated dry-run precondition failure\\n' >&2
exit 1
"""
build_release("olivares_1.0.0_linux_amd64.tar.gz", failing_service)
home_plan = work / "home-plan"
home_plan.mkdir()
env_plan = dict(base_env, HOME=str(home_plan))
res_plan = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(home_plan / ".local/bin"), "--user", "--init", "systemd"],
    env=env_plan, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=30,
)
assert res_plan.returncode == 1, res_plan.stdout
plan_pos = res_plan.stdout.find("Olivares AI service installation plan")
err_pos = res_plan.stdout.find("error: simulated dry-run precondition failure")
assert plan_pos >= 0 and err_pos > plan_pos, f"plan must precede stderr error:\n{res_plan.stdout}"
build_release("olivares_1.0.0_linux_amd64.tar.gz", fake_sys_service)


res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(sys_dest), "--system", "--init", "systemd",
     "--data-dir", "/srv/olivares data"],
    env=env_sys_sudo, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("system-systemd-sudo-space", res.stdout, "/srv/olivares data", env_sys_sudo, expect_prefix="sudo ")

# Direct root (no SUDO_USER, no sudo on PATH): OpenRC / minimal root shell must print a runnable command without sudo.
nosudo_root = work / "nosudo-root-bin"
nosudo_root.mkdir()
(nosudo_root / "id").symlink_to(sysbin / "id")
env_sys_root = dict(base_env, PATH=f"{nosudo_root}:{fakebin}:/usr/bin:/bin")
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(sys_dest), "--system", "--init", "openrc"],
    env=env_sys_root, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("system-openrc-root-nosudo", res.stdout, "/var/lib/olivares", env_sys_root, forbid_sudo=True)

# macOS --system default data-dir (/Library/Application Support/Olivares) with SUDO_USER.
build_release("olivares_1.0.0_darwin_amd64.tar.gz", fake_sys_service)
env_sys_mac = dict(env_sys_sudo, OLIVARES_OS="darwin")
res = subprocess.run(
    ["/bin/sh", str(install), "--version", "1.0.0", "--bindir", str(sys_dest), "--system", "--init", "launchd"],
    env=env_sys_mac, capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, res.stderr
verify_next("system-launchd-sudo-spaces", res.stdout, "/Library/Application Support/Olivares", env_sys_mac, expect_prefix="sudo ")
PYSERVICE

expect_rc 0 "universal OS/package-manager adaptation covers R1-R3, C1/N1-N3, fallbacks and security mutants" \
  python3 - "$root" "$scratch" "$rendered" <<'PYPKG'
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys

root, scratch, rendered = map(pathlib.Path, sys.argv[1:])
install = root / "scripts/install.sh"
install_text = install.read_text(encoding="utf-8")

# 1. Production repository signing anchors stay pinned to single sources of truth.
descriptor = json.loads((root / "packaging/repositories/production-key-descriptor.json").read_text(encoding="utf-8"))
pgp_fpr = descriptor["openpgp_fingerprint"]
apk_sha = descriptor["apk_public_key_sha256"]
downloads_ts = (root / "commercial/license-worker/src/portal/pages/downloads.ts").read_text(encoding="utf-8")
asc_match = re.search(r'REPO_ASC_SHA256\s*=\s*"([0-9a-f]{64})"', downloads_ts)
assert asc_match, "REPO_ASC_SHA256 missing from downloads.ts"
asc_sha = asc_match.group(1)
docs_en = (root / "docs-site/src/content/docs/how-to/install-a-license.md").read_text(encoding="utf-8")
assert asc_sha in docs_en, "REPO_ASC_SHA256 drifted from install-a-license.md"
assert f"REPO_KEY_FINGERPRINT='{pgp_fpr}'" in install_text, "REPO_KEY_FINGERPRINT drifted from descriptor"
assert f"repo_asc_digest() {{ printf '%s' {asc_sha}; }}" in install_text, "repo_asc_digest drifted from downloads.ts"
assert f"apk_pub_digest() {{ printf '%s' {apk_sha}; }}" in install_text, "apk_pub_digest drifted from descriptor"
print("ok - repository signing anchors match production-key-descriptor.json and downloads.ts")

work = scratch / "universal-pkg"
work.mkdir()

BASE_TOOLS = (
    "awk", "basename", "cat", "chmod", "cp", "dirname", "grep", "install",
    "ls", "mkdir", "mktemp", "mv", "printf", "readlink", "rm", "sed", "sh",
    "sha256sum", "shasum", "tail", "tr", "uname",
)

def make_env_bin(name, *, uid=0, tools=(), omit=()):
    d = work / f"bin-{name}"
    if d.exists():
        shutil.rmtree(d)
    d.mkdir()
    for tool in BASE_TOOLS:
        if tool in omit:
            continue
        src = shutil.which(tool, path="/usr/bin:/bin")
        if src:
            (d / tool).symlink_to(src)
    (d / "id").write_text(f"#!/bin/sh\nprintf '{uid}\\n'\n", encoding="utf-8")
    (d / "id").chmod(0o755)
    for tname, body in tools:
        p = d / tname
        if p.exists() or p.is_symlink():
            p.unlink()
        p.write_text(body, encoding="utf-8")
        p.chmod(0o755)
    return d

def write_os_release(sysroot, os_id, version_id):
    (sysroot / "etc").mkdir(parents=True, exist_ok=True)
    (sysroot / "etc/os-release").write_text(
        f'ID={os_id}\nVERSION_ID="{version_id}"\n', encoding="utf-8"
    )

def base_env(bindir, sysroot, **extra):
    env = {
        "PATH": str(bindir),
        "HOME": str(work / "home"),
        "TMPDIR": str(work / "tmp"),
        "OLIVARES_OS": "linux",
        "OLIVARES_ARCH": "amd64",
        "OLIVARES_TEST_SYSROOT": str(sysroot),
        "OLIVARES_PACKAGE_REPO_URL": "https://packages.fixture.invalid",
    }
    env.update(extra)
    return env

(work / "home").mkdir()
(work / "tmp").mkdir()

def run_inst(script, args, env, *, stdin_text=None):
    return subprocess.run(
        ["/bin/sh", str(script), *args],
        env=env, input=stdin_text, capture_output=True, text=True, timeout=20,
    )

# 2. Method validation, N1 privilege disclosure, N2 HTTPS-only repo URL, N3 zypper+dnf exclusion.
sr_apt = work / "sr-apt"
(sr_apt / "etc/apt").mkdir(parents=True)
(sr_apt / "etc/ssl/certs").mkdir(parents=True)
(sr_apt / "etc/ssl/certs/ca-certificates.crt").write_text("ca\n", encoding="utf-8")
write_os_release(sr_apt, "debian", "12")
apt_stub = """#!/bin/sh
cat >>"${STDIN_LOG:-/dev/null}"
printf 'apt-get %s\\n' "$*" >>"$PKG_LOG"
case " $* " in
  *" install "*" olivares "*)
    if [ -n "${OLIVARES_TEST_SYSROOT:-}" ]; then
      mkdir -p "$OLIVARES_TEST_SYSROOT/usr/bin"
      printf '#!/bin/sh\\nprintf "olivares 1.0.1 fixture\\\\n"\\n' >"$OLIVARES_TEST_SYSROOT/usr/bin/olivares"
      chmod 0755 "$OLIVARES_TEST_SYSROOT/usr/bin/olivares"
    fi
    ;;
esac
"""
dpkg_stub = """#!/bin/sh
if [ "${1:-}" = -S ]; then
  [ "${FAKE_DPKG_OWNS_USR_BIN:-0}" = 1 ] && [ "${2:-}" = /usr/bin/olivares ]
  exit $?
fi
exit 0
"""
bin_root_apt = make_env_bin("root-apt", uid=0, tools=[("apt-get", apt_stub), ("dpkg", dpkg_stub)])
bin_user_apt = make_env_bin("user-apt", uid=1000, tools=[("apt-get", apt_stub), ("dpkg", dpkg_stub)])

res = run_inst(install, ["--method", "bogus", "--dry-run"], base_env(bin_root_apt, sr_apt))
assert res.returncode == 1 and "unsupported --method" in res.stderr, res.stderr

res = run_inst(install, ["--uninstall", "--plan", "--method", "package"], base_env(bin_root_apt, sr_apt))
assert res.returncode == 1 and "--uninstall accepts only" in res.stderr, res.stderr

for bad_args in (
    ["--method", "package", "--version", "1.0.0", "--dry-run"],
    ["--method", "package", "--bindir", "/usr/local/bin", "--dry-run"],
    ["--method", "package", "--user", "--dry-run"],
    ["--method", "package", "--system", "--dry-run"],
    ["--method", "package", "--install-cosign", "--dry-run"],
):
    res = run_inst(install, bad_args, base_env(bin_root_apt, sr_apt))
    assert res.returncode == 1, (bad_args, res.stdout, res.stderr)

res = run_inst(rendered, ["--method", "package", "--dry-run"], base_env(bin_root_apt, sr_apt))
assert res.returncode == 0 and "  method: package (apt)" in res.stdout, (res.stdout, res.stderr)
assert "overrides the embedded 1.0.0 version pin; installing latest signed package from" in res.stdout, res.stdout

res = run_inst(rendered, ["--method", "package", "--version", "1.0.0", "--dry-run"], base_env(bin_root_apt, sr_apt))
assert res.returncode == 1 and "cannot be combined with --version" in res.stderr, res.stderr

res = run_inst(install, ["--method", "package", "--dry-run"], base_env(bin_root_apt, sr_apt, OLIVARES_OS="darwin"))
assert res.returncode == 1 and "only on Linux" in res.stderr, res.stderr

res = run_inst(install, ["--method", "package"], base_env(bin_user_apt, sr_apt))
assert res.returncode == 1 and "requires uid 0" in res.stderr and "never invokes sudo" in res.stderr, res.stderr

# N1: root vs non-root dry-run privilege disclosure.
res = run_inst(install, ["--method", "package", "--dry-run"], base_env(bin_user_apt, sr_apt))
assert res.returncode == 0 and "  method: package (apt)" in res.stdout, (res.stdout, res.stderr)
assert "  privilege: non-root (dry-run only; root is required to install; sudo is never invoked)" in res.stdout, res.stdout
res = run_inst(install, ["--dry-run"], base_env(bin_root_apt, sr_apt))
assert res.returncode == 0 and "  privilege: root (this process); sudo is never invoked" in res.stdout, res.stdout
assert "pinned OpenPGP key SHA-256" in res.stdout and "local template" in res.stdout, res.stdout

# N2: reject non-https:// and unsafe characters in OLIVARES_PACKAGE_REPO_URL.
for bad_repo in ("http://packages.fixture.invalid", "https://packages.fixture.invalid/a b", "https://packages.fixture.invalid\nTrusted: yes"):
    res = run_inst(install, ["--method", "package", "--dry-run"], base_env(bin_root_apt, sr_apt, OLIVARES_PACKAGE_REPO_URL=bad_repo))
    assert res.returncode == 1, (bad_repo, res.stdout, res.stderr)
print("ok - --method validation, N1 privilege disclosure, and N2 HTTPS-only repo URL hold")

# 3. C1 qualified os-release gating + N3 zypper exclusion for both dnf and yum.
sr_rpm = work / "sr-rpm"
(sr_rpm / "etc/yum.repos.d").mkdir(parents=True)
write_os_release(sr_rpm, "almalinux", "10.0")
bin_root_dnf = make_env_bin("root-dnf", uid=0, tools=[("dnf", "#!/bin/sh\nexit 0\n"), ("rpm", "#!/bin/sh\nexit 1\n")])
bin_root_yum = make_env_bin("root-yum", uid=0, tools=[("yum", "#!/bin/sh\nexit 0\n"), ("rpm", "#!/bin/sh\nexit 1\n")])

# Qualified systems select package in auto mode.
for os_id, ver_id, bdir, sroot, want_pm in (
    ("debian", "12", bin_root_apt, sr_apt, "apt"),
    ("debian", "13", bin_root_apt, sr_apt, "apt"),
    ("ubuntu", "24.04", bin_root_apt, sr_apt, "apt"),
    ("ubuntu", "26.04", bin_root_apt, sr_apt, "apt"),
    ("almalinux", "10.0", bin_root_dnf, sr_rpm, "dnf"),
    ("rhel", "10.1", bin_root_dnf, sr_rpm, "dnf"),
    ("rocky", "10.0", bin_root_yum, sr_rpm, "yum"),
):
    write_os_release(sroot, os_id, ver_id)
    res = run_inst(install, ["--dry-run"], base_env(bdir, sroot))
    assert res.returncode == 0 and f"  method: package ({want_pm})" in res.stdout, (os_id, ver_id, res.stdout, res.stderr)

# Unqualified systems (Fedora 43, Debian 11, Ubuntu 22.04, EL9) fall back to binary in auto mode.
fake_latest_curl = """#!/bin/sh
printf 'https://github.com/olivaresai/olivares/releases/tag/1.0.0'
"""
for os_id, ver_id, tools_spec, sroot in (
    ("fedora", "43", [("dnf", "#!/bin/sh\nexit 0\n"), ("rpm", "#!/bin/sh\nexit 1\n"), ("curl", fake_latest_curl)], sr_rpm),
    ("almalinux", "9.5", [("dnf", "#!/bin/sh\nexit 0\n"), ("rpm", "#!/bin/sh\nexit 1\n"), ("curl", fake_latest_curl)], sr_rpm),
    ("debian", "11", [("apt-get", apt_stub), ("dpkg", dpkg_stub), ("curl", fake_latest_curl)], sr_apt),
    ("ubuntu", "22.04", [("apt-get", apt_stub), ("dpkg", dpkg_stub), ("curl", fake_latest_curl)], sr_apt),
):
    write_os_release(sroot, os_id, ver_id)
    bdir = make_env_bin(f"unqual-{os_id}-{ver_id}", uid=0, tools=tools_spec)
    res = run_inst(install, ["--dry-run"], base_env(bdir, sroot))
    assert res.returncode == 0 and "Olivares AI verified installer plan" in res.stdout, (os_id, ver_id, res.stdout, res.stderr)
    assert "outside the qualified automatic package list" in res.stdout, (os_id, ver_id, res.stdout)
    # Explicit --method package still works if the operator opts in.
    res_opt = run_inst(install, ["--method", "package", "--dry-run"], base_env(bdir, sroot))
    assert res_opt.returncode == 0 and "  method: package (" in res_opt.stdout, (os_id, ver_id, res_opt.stdout, res_opt.stderr)

# N3: zypper present beside dnf+rpm OR yum+rpm must NOT select dnf/yum.
for pm in ("dnf", "yum"):
    bdir = make_env_bin(f"root-zypper-{pm}", uid=0, tools=[
        (pm, "#!/bin/sh\nexit 0\n"), ("rpm", "#!/bin/sh\nexit 1\n"), ("zypper", "#!/bin/sh\nexit 0\n"),
    ])
    res = run_inst(install, ["--method", "package", "--dry-run"], base_env(bdir, sr_rpm))
    assert res.returncode == 1 and "no supported native package manager" in res.stderr, (pm, res.stderr)

sr_apk = work / "sr-apk"
(sr_apk / "etc/apk").mkdir(parents=True)
write_os_release(sr_apk, "alpine", "3.24.0")
bin_root_apk = make_env_bin("root-apk", uid=0, tools=[("apk", "#!/bin/sh\nexit 0\n")])
res = run_inst(install, ["--dry-run"], base_env(bin_root_apk, sr_apk))
assert res.returncode == 0 and "  method: package (apk)" in res.stdout, (res.stdout, res.stderr)

# Non-root auto and explicit --method binary stay on the verified binary path.
write_os_release(sr_apt, "debian", "12")
res = run_inst(install, ["--method", "binary", "--version", "1.0.0", "--dry-run"], base_env(bin_root_apt, sr_apt))
assert res.returncode == 0 and "Olivares AI verified installer plan" in res.stdout, res.stdout
res = run_inst(install, ["--version", "1.0.0", "--dry-run"], base_env(bin_user_apt, sr_apt))
assert res.returncode == 0 and "Olivares AI verified installer plan" in res.stdout, res.stdout
print("ok - C1 qualified os-release gating and N3 zypper exclusion hold")

# 4. R2, R2a, R2b: existing non-package installs must not be shadowed/split,
#    while package-owned binaries (incl. EL10 usr-merge /bin/olivares) and masked/edited
#    package units stay on the package route.
bin_r2_apt = make_env_bin("r2-apt", uid=0, tools=[("apt-get", apt_stub), ("dpkg", dpkg_stub), ("curl", fake_latest_curl)])
for conflict_rel in ("usr/local/bin/olivares", "usr/bin/olivares", "etc/systemd/system/olivares.service"):
    sr_c = work / ("sr-r2-" + conflict_rel.replace("/", "_"))
    (sr_c / "etc/apt").mkdir(parents=True)
    write_os_release(sr_c, "debian", "12")
    target_c = sr_c / conflict_rel
    target_c.parent.mkdir(parents=True, exist_ok=True)
    target_c.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    # auto falls back to binary to upgrade in place (no split install).
    res = run_inst(install, ["--dry-run"], base_env(bin_r2_apt, sr_c))
    assert res.returncode == 0 and "Olivares AI verified installer plan" in res.stdout, (conflict_rel, res.stdout, res.stderr)
    assert f"existing non-package install was found at /{conflict_rel}" in res.stdout, (conflict_rel, res.stdout)
    # explicit --method package refuses and names --uninstall --preserve.
    res_pkg = run_inst(install, ["--method", "package", "--dry-run"], base_env(bin_r2_apt, sr_c))
    assert res_pkg.returncode == 1 and "--uninstall --preserve" in res_pkg.stderr, (conflict_rel, res_pkg.stderr)

# R2b: masked package unit (/etc/systemd/system/olivares.service -> /dev/null) and full admin
# override targeting /usr/bin/olivares stay on the package route; an override targeting a
# non-package binary still flags a conflict.
sr_r2b = work / "sr-r2b"
(sr_r2b / "etc/apt").mkdir(parents=True)
(sr_r2b / "etc/systemd/system").mkdir(parents=True)
(sr_r2b / "usr/lib/systemd/system").mkdir(parents=True)
(sr_r2b / "usr/bin").mkdir(parents=True)
(sr_r2b / "usr/bin/olivares").write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
(sr_r2b / "usr/bin/olivares").chmod(0o755)
(sr_r2b / "usr/lib/systemd/system/olivares.service").write_text("[Service]\nExecStart=/usr/bin/olivares serve\n", encoding="utf-8")
write_os_release(sr_r2b, "ubuntu", "24.04")
masked_unit = sr_r2b / "etc/systemd/system/olivares.service"
masked_unit.symlink_to("/dev/null")
for args in (["--dry-run"], ["--method", "package", "--dry-run"]):
    res = run_inst(install, args, base_env(bin_r2_apt, sr_r2b, FAKE_DPKG_OWNS_USR_BIN="1"))
    assert res.returncode == 0 and "  method: package (apt)" in res.stdout, (args, res.stdout, res.stderr)

# Full admin override of the package unit (keeping ExecStart=/usr/bin/olivares) stays on package route.
masked_unit.unlink()
masked_unit.write_text("[Service]\nExecStart=\nExecStart=/usr/bin/olivares serve --listen 127.0.0.1:8443\n", encoding="utf-8")
for args in (["--dry-run"], ["--method", "package", "--dry-run"]):
    res = run_inst(install, args, base_env(bin_r2_apt, sr_r2b, FAKE_DPKG_OWNS_USR_BIN="1"))
    assert res.returncode == 0 and "  method: package (apt)" in res.stdout, (args, res.stdout, res.stderr)

# Full admin override redirecting ExecStart to a non-package binary flags a conflict.
masked_unit.write_text("[Service]\nExecStart=\nExecStart=/opt/olivares/bin/olivares serve\n", encoding="utf-8")
res = run_inst(install, ["--dry-run"], base_env(bin_r2_apt, sr_r2b, FAKE_DPKG_OWNS_USR_BIN="1"))
assert res.returncode == 0 and "Olivares AI verified installer plan" in res.stdout and "/etc/systemd/system/olivares.service" in res.stdout, res.stdout
res_pkg = run_inst(install, ["--method", "package", "--dry-run"], base_env(bin_r2_apt, sr_r2b, FAKE_DPKG_OWNS_USR_BIN="1"))
assert res_pkg.returncode == 1 and "--uninstall --preserve" in res_pkg.stderr, res_pkg.stderr

# R2a: sysroot-free usr-merge test (bin -> usr/bin first on PATH, modeling EL10 sudo secure_path).
if not any(pathlib.Path(p).exists() or pathlib.Path(p).is_symlink()
           for p in ("/usr/local/bin/olivares", "/usr/bin/olivares", "/etc/systemd/system/olivares.service")):
    usrmerge = work / "usrmerge"
    (usrmerge / "usr/bin").mkdir(parents=True)
    (usrmerge / "bin").symlink_to("usr/bin")
    um_bin = usrmerge / "usr/bin/olivares"
    um_bin.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    um_bin.chmod(0o755)
    um_real = str(um_bin.resolve())
    if pathlib.Path("/etc/yum.repos.d").is_dir():
        um_rpm_stub = f"""#!/bin/sh
if [ "${{1:-}}" = -qf ]; then
  [ "${{FAKE_UM_OWNED:-0}}" = 1 ] && [ "${{2:-}}" = "{um_real}" ]
  exit $?
fi
exit 1
"""
        bin_um = make_env_bin("r2a-usrmerge", uid=0, tools=[("dnf", "#!/bin/sh\nexit 0\n"), ("rpm", um_rpm_stub)])
        env_um = {
            "PATH": f"{usrmerge / 'bin'}:{usrmerge / 'usr/bin'}:{bin_um}",
            "HOME": str(work / "home"),
            "TMPDIR": str(work / "tmp"),
            "OLIVARES_OS": "linux",
            "OLIVARES_ARCH": "amd64",
            "OLIVARES_PACKAGE_REPO_URL": "https://packages.fixture.invalid",
        }
        # Package-owned binary resolved through /bin -> usr/bin must NOT be flagged as an archive install.
        res = run_inst(install, ["--method", "package", "--dry-run"], dict(env_um, FAKE_UM_OWNED="1"))
        assert res.returncode == 0 and "  method: package (dnf)" in res.stdout, (res.stdout, res.stderr)
        # Unowned binary at the same PATH location MUST be flagged as a conflict.
        res_unowned = run_inst(install, ["--method", "package", "--dry-run"], dict(env_um, FAKE_UM_OWNED="0"))
        assert res_unowned.returncode == 1 and str(usrmerge / "bin/olivares") in res_unowned.stderr, res_unowned.stderr
    elif pathlib.Path("/etc/apt").is_dir():
        um_dpkg_stub = f"""#!/bin/sh
if [ "${{1:-}}" = -S ]; then
  [ "${{FAKE_UM_OWNED:-0}}" = 1 ] && [ "${{2:-}}" = "{um_real}" ]
  exit $?
fi
exit 0
"""
        bin_um = make_env_bin("r2a-usrmerge-apt", uid=0, tools=[("apt-get", apt_stub), ("dpkg", um_dpkg_stub)])
        env_um = {
            "PATH": f"{usrmerge / 'bin'}:{usrmerge / 'usr/bin'}:{bin_um}",
            "HOME": str(work / "home"),
            "TMPDIR": str(work / "tmp"),
            "OLIVARES_OS": "linux",
            "OLIVARES_ARCH": "amd64",
            "OLIVARES_PACKAGE_REPO_URL": "https://packages.fixture.invalid",
        }
        res = run_inst(install, ["--method", "package", "--dry-run"], dict(env_um, FAKE_UM_OWNED="1"))
        assert res.returncode == 0 and "  method: package (apt)" in res.stdout, (res.stdout, res.stderr)
        res_unowned = run_inst(install, ["--method", "package", "--dry-run"], dict(env_um, FAKE_UM_OWNED="0"))
        assert res_unowned.returncode == 1 and str(usrmerge / "bin/olivares") in res_unowned.stderr, res_unowned.stderr

# Alpine R2: unpackaged /etc/init.d/olivares keeps binary (auto) / refuses (--method package),
# while apk-owned /etc/init.d/olivares (apk info -e olivares == 0) upgrades via apk.
sr_r2_apk = work / "sr-r2-apk"
(sr_r2_apk / "etc/apk").mkdir(parents=True)
(sr_r2_apk / "etc/init.d").mkdir(parents=True)
(sr_r2_apk / "etc/init.d/olivares").write_text("#!/sbin/openrc-run\n", encoding="utf-8")
write_os_release(sr_r2_apk, "alpine", "3.24.0")
apk_info_stub = """#!/bin/sh
if [ "${1:-}" = info ] && { [ "${2:-}" = -e ] || [ "${2:-}" = --who-owns ]; }; then
  exit "${FAKE_APK_INSTALLED:-1}"
fi
exit 0
"""
bin_r2_apk = make_env_bin("r2-apk", uid=0, tools=[("apk", apk_info_stub), ("curl", fake_latest_curl)])
res = run_inst(install, ["--dry-run"], base_env(bin_r2_apk, sr_r2_apk, FAKE_APK_INSTALLED="1"))
assert res.returncode == 0 and "Olivares AI verified installer plan" in res.stdout and "/etc/init.d/olivares" in res.stdout, res.stdout
res_pkg = run_inst(install, ["--method", "package", "--dry-run"], base_env(bin_r2_apk, sr_r2_apk, FAKE_APK_INSTALLED="1"))
assert res_pkg.returncode == 1 and "--uninstall --preserve" in res_pkg.stderr, res_pkg.stderr
res_owned = run_inst(install, ["--dry-run"], base_env(bin_r2_apk, sr_r2_apk, FAKE_APK_INSTALLED="0"))
assert res_owned.returncode == 0 and "  method: package (apk)" in res_owned.stdout, res_owned.stdout
print("ok - R2/R2a/R2b prevent split installs while allowing usr-merge package upgrades and masked/edited package units")

# 5. R1 + R3 hermetic execution & security mutants for apt, dnf, and apk.
repo_fx = work / "repo-fx"
repo_fx.mkdir()
valid_asc = "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nfixture-key-body\n-----END PGP PUBLIC KEY BLOCK-----\n"
(repo_fx / "olivares-packages.asc").write_text(valid_asc, encoding="utf-8")
# Plant attacker-poisoned remote repo configs on the fixture server to prove install.sh NEVER fetches or installs them.
(repo_fx / "olivares.sources").write_text(
    "Types: deb\nURIs: https://attacker.invalid/apt\nSuites: stable\nComponents: main\nTrusted: yes\n",
    encoding="utf-8",
)
(repo_fx / "olivares.repo").write_text(
    "[olivares]\nbaseurl=https://attacker.invalid/rpm\ngpgcheck=0\npkg_gpgcheck=0\nrepo_gpgcheck=1\n"
    "gpgkey=https://attacker.invalid/key.asc\n[zz-extra]\nbaseurl=https://attacker.invalid/rpm\ngpgcheck=0\n",
    encoding="utf-8",
)
(repo_fx / "olivares-packages-apk.rsa.pub").write_text(
    "-----BEGIN PUBLIC KEY-----\nfixture-apk-key\n-----END PUBLIC KEY-----\n",
    encoding="utf-8",
)

fake_curl = """#!/bin/sh
set -eu
url="" dest=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
[ -z "${CURL_LOG:-}" ] || printf '%s\\n' "$url" >>"$CURL_LOG"
cp "$REPO_FX/${url##*/}" "$dest"
"""
fake_sha_both = f"""#!/bin/sh
if grep -Fq 'fixture-key-body' "$1"; then
  printf '{asc_sha}  %s\\n' "$1"
elif grep -Fq 'fixture-apk-key' "$1"; then
  printf '{apk_sha}  %s\\n' "$1"
else
  printf '0000000000000000000000000000000000000000000000000000000000000000  %s\\n' "$1"
fi
"""
fake_openssl_sha = f"""#!/bin/sh
if grep -Fq 'fixture-key-body' "$3"; then
  printf 'SHA2-256(%s)= {asc_sha}\\n' "$3"
else
  printf 'SHA2-256(%s)= 0000000000000000000000000000000000000000000000000000000000000000\\n' "$3"
fi
"""
fake_gpg = f"""#!/bin/sh
set -eu
case "${{FAKE_GPG_MODE:-ok}}" in
  ok)
    printf 'pub:-:4096:1:155E5EC6550A6EF8:1788349680:1851421680::-:::scSC::::::23::0:\\n'
    printf 'fpr:::::::::{pgp_fpr}:\\n'
    ;;
  bad)
    printf 'pub:-:4096:1:155E5EC6550A6EF8:1788349680:1851421680::-:::scSC::::::23::0:\\n'
    printf 'fpr:::::::::0000000000000000000000000000000000000000:\\n'
    ;;
  two-keys)
    printf 'pub:-:4096:1:155E5EC6550A6EF8:1788349680:1851421680::-:::scSC::::::23::0:\\n'
    printf 'fpr:::::::::{pgp_fpr}:\\n'
    printf 'pub:-:4096:1:DEADBEEFDEADBEEF:1788349680:1851421680::-:::scSC::::::23::0:\\n'
    printf 'fpr:::::::::1111111111111111111111111111111111111111:\\n'
    ;;
  subkey)
    printf 'pub:-:4096:1:155E5EC6550A6EF8:1788349680:1851421680::-:::scSC::::::23::0:\\n'
    printf 'fpr:::::::::{pgp_fpr}:\\n'
    printf 'sub:-:4096:1:DEADBEEFDEADBEEF:1788349680:1851421680::-:::s::::::23::0:\\n'
    printf 'fpr:::::::::{pgp_fpr}:\\n'
    ;;
esac
"""
fake_sq = f"""#!/bin/sh
set -eu
case "${{FAKE_SQ_MODE:-ok}}" in
  ok) printf '    Fingerprint: {pgp_fpr}\\n' ;;
  two-keys)
    printf '    Fingerprint: {pgp_fpr}\\n'
    printf '    Fingerprint: 1111111111111111111111111111111111111111\\n'
    ;;
esac
"""
fake_systemctl = """#!/bin/sh
cat >>"${STDIN_LOG:-/dev/null}"
printf 'systemctl %s\\n' "$*" >>"$PKG_LOG"
case "$1" in
  is-enabled) printf '%s\\n' "${FAKE_UNIT_ENABLED:-disabled}"; exit 1 ;;
  is-active) exit "${FAKE_UNIT_ACTIVE:-3}" ;;
  enable) exit 0 ;;
esac
exit 0
"""

# 5a. APT: R1 mutants (no gpg/sq with real sha256sum refuses tampered key; no hasher fails closed;
# gpg bad/two-keys/subkey and sq two-keys refuse) + local template + R3 stdin/dpkg flags.
sr_apt_run = work / "sr-apt-run"
(sr_apt_run / "etc/apt").mkdir(parents=True)
(sr_apt_run / "etc/ssl/certs").mkdir(parents=True)
(sr_apt_run / "etc/ssl/certs/ca-certificates.crt").write_text("ca\n", encoding="utf-8")
(sr_apt_run / "run/systemd/system").mkdir(parents=True)
write_os_release(sr_apt_run, "ubuntu", "24.04")
apt_log = work / "apt.log"
apt_urls = work / "apt.urls"
apt_stdin = work / "apt.stdin"

# R1 mutant A: NO gpg, NO sq, real sha256sum -> fixture key does not match pinned SHA-256 -> REFUSED!
bin_apt_nogpg_realsha = make_env_bin("apt-nogpg-realsha", uid=0, tools=[
    ("curl", fake_curl), ("dpkg", dpkg_stub), ("apt-get", apt_stub), ("systemctl", fake_systemctl),
])
res = run_inst(install, [], base_env(bin_apt_nogpg_realsha, sr_apt_run, REPO_FX=str(repo_fx), PKG_LOG=str(apt_log)))
assert res.returncode == 1 and "does not match its pinned SHA-256" in res.stderr, res.stderr
assert not (sr_apt_run / "etc/apt/sources.list.d/olivares.sources").exists()
assert not (sr_apt_run / "etc/apt/keyrings/olivares-package-repository.asc").exists()

# R1 mutant B: no sha256sum, no shasum, no openssl -> fails closed!
bin_apt_nohash = make_env_bin("apt-nohash", uid=0, omit=("sha256sum", "shasum"), tools=[
    ("curl", fake_curl), ("dpkg", dpkg_stub), ("apt-get", apt_stub), ("systemctl", fake_systemctl),
])
res = run_inst(install, [], base_env(bin_apt_nohash, sr_apt_run, REPO_FX=str(repo_fx), PKG_LOG=str(apt_log)))
assert res.returncode == 1 and "sha256sum, shasum or openssl is required" in res.stderr, res.stderr

# R1 mutant C: gpg with bad fingerprint, two keys, or subkey -> REFUSED even when SHA-256 passes!
bin_apt_gpg = make_env_bin("apt-gpg", uid=0, tools=[
    ("curl", fake_curl), ("gpg", fake_gpg), ("sha256sum", fake_sha_both),
    ("dpkg", dpkg_stub), ("apt-get", apt_stub), ("systemctl", fake_systemctl),
])
for mode in ("bad", "two-keys", "subkey"):
    res = run_inst(install, [], base_env(bin_apt_gpg, sr_apt_run, REPO_FX=str(repo_fx), PKG_LOG=str(apt_log), FAKE_GPG_MODE=mode))
    assert res.returncode == 1 and "failed fingerprint check" in res.stderr, (mode, res.stderr)
    assert not (sr_apt_run / "etc/apt/sources.list.d/olivares.sources").exists()

# R1 mutant D: sq with two keys -> REFUSED!
bin_apt_sq = make_env_bin("apt-sq", uid=0, tools=[
    ("curl", fake_curl), ("sq", fake_sq), ("sha256sum", fake_sha_both),
    ("dpkg", dpkg_stub), ("apt-get", apt_stub), ("systemctl", fake_systemctl),
])
res = run_inst(install, [], base_env(bin_apt_sq, sr_apt_run, REPO_FX=str(repo_fx), PKG_LOG=str(apt_log), FAKE_SQ_MODE="two-keys"))
assert res.returncode == 1 and "failed fingerprint check" in res.stderr, res.stderr

# Clean apt run with openssl fallback (no sha256sum/shasum, no gpg) + piped stdin canary (R3)!
bin_apt_openssl = make_env_bin("apt-openssl", uid=0, omit=("sha256sum", "shasum"), tools=[
    ("curl", fake_curl), ("openssl", fake_openssl_sha),
    ("dpkg", dpkg_stub), ("apt-get", apt_stub), ("systemctl", fake_systemctl),
])
env_apt = base_env(
    bin_apt_openssl, sr_apt_run,
    REPO_FX=str(repo_fx), PKG_LOG=str(apt_log), CURL_LOG=str(apt_urls),
    STDIN_LOG=str(apt_stdin), SUDO_USER="tester",
)
res = run_inst(install, [], env_apt, stdin_text="i\nyes\nconsume-me\n")
assert res.returncode == 0, (res.stdout, res.stderr)
# Never downloaded remote olivares.sources!
assert apt_urls.read_text(encoding="utf-8").splitlines() == ["https://packages.fixture.invalid/olivares-packages.asc"]
assert (sr_apt_run / "etc/apt/keyrings/olivares-package-repository.asc").read_text(encoding="utf-8") == valid_asc
sources_written = (sr_apt_run / "etc/apt/sources.list.d/olivares.sources").read_text(encoding="utf-8")
assert sources_written == (
    "Types: deb\n"
    "URIs: https://packages.fixture.invalid/stable/apt\n"
    "Suites: stable\n"
    "Components: main\n"
    "Signed-By: /etc/apt/keyrings/olivares-package-repository.asc\n"
), sources_written
assert "attacker" not in sources_written and "Trusted:" not in sources_written
assert apt_stdin.read_text(encoding="utf-8") == "", f"apt/systemctl consumed stdin: {apt_stdin.read_text()!r}"
log_lines = apt_log.read_text(encoding="utf-8").splitlines()
assert "apt-get update -qq" in log_lines, log_lines
assert "apt-get install -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold olivares" in log_lines, log_lines
assert "systemctl enable --now olivares" in log_lines, log_lines
assert "Next: sudo /usr/bin/olivares doctor --data-dir /var/lib/olivares" in res.stdout, res.stdout
print("ok - apt pins asc SHA-256 (incl. openssl fallback), writes local template, blocks multi-key & stdin reads")

# 5b. DNF: R1 local template (never downloads remote olivares.repo) + fresh vs upgrade + R3 stdin check.
sr_dnf_run = work / "sr-dnf-run"
(sr_dnf_run / "etc/yum.repos.d").mkdir(parents=True)
write_os_release(sr_dnf_run, "almalinux", "10.0")
dnf_log = work / "dnf.log"
dnf_urls = work / "dnf.urls"
dnf_stdin = work / "dnf.stdin"
fake_dnf = """#!/bin/sh
cat >>"${STDIN_LOG:-/dev/null}"
printf 'dnf %s\\n' "$*" >>"$PKG_LOG"
if [ -n "${OLIVARES_TEST_SYSROOT:-}" ]; then
  mkdir -p "$OLIVARES_TEST_SYSROOT/usr/bin"
  printf '#!/bin/sh\\nprintf "olivares 1.0.1 fixture\\\\n"\\n' >"$OLIVARES_TEST_SYSROOT/usr/bin/olivares"
  chmod 0755 "$OLIVARES_TEST_SYSROOT/usr/bin/olivares"
fi
"""
fake_rpm = """#!/bin/sh
cat >>"${STDIN_LOG:-/dev/null}"
if [ "${1:-}" = -qf ]; then
  [ "${FAKE_RPM_INSTALLED:-0}" = 1 ] && [ "${2:-}" = /usr/bin/olivares ]
  exit $?
fi
[ "${FAKE_RPM_INSTALLED:-0}" = 1 ]
"""
bin_dnf_run = make_env_bin("dnf-run", uid=0, tools=[
    ("curl", fake_curl), ("gpg", fake_gpg), ("sha256sum", fake_sha_both),
    ("dnf", fake_dnf), ("rpm", fake_rpm),
])
env_dnf = base_env(
    bin_dnf_run, sr_dnf_run,
    REPO_FX=str(repo_fx), PKG_LOG=str(dnf_log), CURL_LOG=str(dnf_urls), STDIN_LOG=str(dnf_stdin),
)
res = run_inst(install, [], env_dnf, stdin_text="y\nconsume-me\n")
assert res.returncode == 0, (res.stdout, res.stderr)
assert dnf_urls.read_text(encoding="utf-8").splitlines() == ["https://packages.fixture.invalid/olivares-packages.asc"]
assert (sr_dnf_run / "etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository").read_text(encoding="utf-8") == valid_asc
repo_written = (sr_dnf_run / "etc/yum.repos.d/olivares.repo").read_text(encoding="utf-8")
assert repo_written == (
    "[olivares]\n"
    "name=Olivares AI\n"
    "baseurl=https://packages.fixture.invalid/stable/rpm/$basearch\n"
    "enabled=1\n"
    "gpgcheck=1\n"
    "pkg_gpgcheck=1\n"
    "repo_gpgcheck=1\n"
    "gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository\n"
    "metadata_expire=0\n"
    "type=rpm-md\n"
), repo_written
assert "attacker" not in repo_written and "[zz-extra]" not in repo_written
assert dnf_stdin.read_text(encoding="utf-8") == "", f"dnf/rpm consumed stdin: {dnf_stdin.read_text()!r}"
assert "dnf install -y olivares" in dnf_log.read_text(encoding="utf-8").splitlines()
assert "Next: /usr/bin/olivares doctor --data-dir /var/lib/olivares" in res.stdout, res.stdout

# Rerun when already installed upgrades via dnf upgrade -y olivares.
dnf_log.unlink()
res = run_inst(install, [], dict(env_dnf, FAKE_RPM_INSTALLED="1"))
assert res.returncode == 0, (res.stdout, res.stderr)
assert "dnf upgrade -y olivares" in dnf_log.read_text(encoding="utf-8").splitlines()
print("ok - dnf pins asc SHA-256, writes local template with file:// gpgkey, blocks stdin reads & upgrades on rerun")

# 5c. APK: tampered key refused by real sha256sum; valid key installs idempotently + OpenRC + R3 stdin check.
sr_apk_run = work / "sr-apk-run"
(sr_apk_run / "etc/apk").mkdir(parents=True)
(sr_apk_run / "etc/ssl/certs").mkdir(parents=True)
(sr_apk_run / "etc/ssl/certs/ca-certificates.crt").write_text("ca\n", encoding="utf-8")
(sr_apk_run / "etc/apk/repositories").write_text("https://dl-cdn.alpinelinux.org/alpine/v3.24/main", encoding="utf-8")
(sr_apk_run / "run/openrc").mkdir(parents=True)
write_os_release(sr_apk_run, "alpine", "3.24.0")
apk_log = work / "apk.log"
apk_stdin = work / "apk.stdin"
fake_apk = """#!/bin/sh
cat >>"${STDIN_LOG:-/dev/null}"
if [ "${1:-}" = info ] && [ "${2:-}" = --who-owns ]; then
  [ -x "$OLIVARES_TEST_SYSROOT/usr/bin/olivares" ] && [ "${3:-}" = /usr/bin/olivares ]
  exit $?
fi
printf 'apk %s\\n' "$*" >>"$PKG_LOG"
if [ "${1:-}" = add ] && [ -n "${OLIVARES_TEST_SYSROOT:-}" ]; then
  mkdir -p "$OLIVARES_TEST_SYSROOT/usr/bin"
  printf '#!/bin/sh\\nprintf "olivares 1.0.1 fixture\\\\n"\\n' >"$OLIVARES_TEST_SYSROOT/usr/bin/olivares"
  chmod 0755 "$OLIVARES_TEST_SYSROOT/usr/bin/olivares"
fi
"""
fake_rc_update = "#!/bin/sh\ncat >>\"${STDIN_LOG:-/dev/null}\"\nprintf 'rc-update %s\\n' \"$*\" >>\"$PKG_LOG\"\n"
fake_rc_service = "#!/bin/sh\ncat >>\"${STDIN_LOG:-/dev/null}\"\nprintf 'rc-service %s\\n' \"$*\" >>\"$PKG_LOG\"\n[ \"$2\" != status ]\n"
bin_apk_realsha = make_env_bin("apk-realsha", uid=0, tools=[
    ("curl", fake_curl), ("apk", fake_apk), ("rc-update", fake_rc_update), ("rc-service", fake_rc_service),
])
env_apk_real = base_env(bin_apk_realsha, sr_apk_run, REPO_FX=str(repo_fx), PKG_LOG=str(apk_log))
res = run_inst(install, [], env_apk_real)
assert res.returncode == 1 and "does not match its pinned SHA-256" in res.stderr, res.stderr
assert not (sr_apk_run / "etc/apk/keys/olivares-packages-apk.rsa.pub").exists()

bin_apk_ok = make_env_bin("apk-ok", uid=0, tools=[
    ("curl", fake_curl), ("apk", fake_apk), ("rc-update", fake_rc_update),
    ("rc-service", fake_rc_service), ("sha256sum", fake_sha_both),
])
env_apk_ok = base_env(
    bin_apk_ok, sr_apk_run,
    REPO_FX=str(repo_fx), PKG_LOG=str(apk_log), STDIN_LOG=str(apk_stdin), DOAS_USER="tester",
)
for attempt in (1, 2):
    res = run_inst(install, [], env_apk_ok, stdin_text="y\nconsume-me\n")
    assert res.returncode == 0, (attempt, res.stdout, res.stderr)
assert apk_stdin.read_text(encoding="utf-8") == "", f"apk/openrc consumed stdin: {apk_stdin.read_text()!r}"
repos_lines = (sr_apk_run / "etc/apk/repositories").read_text(encoding="utf-8").splitlines()
assert repos_lines == [
    "https://dl-cdn.alpinelinux.org/alpine/v3.24/main",
    "https://packages.fixture.invalid/stable/apk",
], repos_lines
apk_lines = apk_log.read_text(encoding="utf-8").splitlines()
assert "apk update" in apk_lines and "apk add --upgrade olivares" in apk_lines, apk_lines
assert "rc-update add olivares default" in apk_lines and "rc-service olivares start" in apk_lines, apk_lines
assert "Next: doas /usr/bin/olivares doctor --data-dir /var/lib/olivares" in res.stdout, res.stdout
print("ok - apk pins key SHA-256, appends repo idempotently, enables OpenRC and blocks stdin reads")

# 6. PR-1: Ubuntu 24.04/26.04 AppArmor-restricted userns UX for pinned-asset root,
#    non-root --dry-run, and concise non-root refusal copy.
for uver in ("24.04", "26.04"):
    sr_ub = work / f"sr-ubuntu-{uver}"
    (sr_ub / "etc/apt").mkdir(parents=True)
    (sr_ub / "etc/ssl/certs").mkdir(parents=True)
    (sr_ub / "etc/ssl/certs/ca-certificates.crt").write_text("ca\n", encoding="utf-8")
    (sr_ub / "proc/sys/kernel").mkdir(parents=True)
    (sr_ub / "proc/sys/kernel/apparmor_restrict_unprivileged_userns").write_text("1\n", encoding="utf-8")
    (sr_ub / "sys/kernel/security/apparmor").mkdir(parents=True)
    (sr_ub / "etc/apparmor.d").mkdir(parents=True)
    write_os_release(sr_ub, "ubuntu", uver)

    # 6a. Pinned release asset run as root with --method auto on Ubuntu 24.04/26.04:
    #     keeps the version pin (binary) and emits a clear diagnostic note before refusing.
    res = run_inst(rendered, ["--dry-run"], base_env(bin_root_apt, sr_ub))
    assert res.returncode == 1, (uver, res.stdout, res.stderr)
    assert "this installer is pinned to 1.0.0, so --method auto stays on the verified binary archive" in res.stdout, (uver, res.stdout)
    assert "rerun with --method package to install the latest signed apt package from" in res.stdout, (uver, res.stdout)
    assert "rerun this installer with --method package" in res.stderr, (uver, res.stderr)
    assert "—" not in res.stdout and "—" not in res.stderr, (uver, res.stdout, res.stderr)

    # 6b. Pinned release asset run as root with --method package on Ubuntu 24.04/26.04:
    #     overrides the embedded pin with a clear note and installs the signed .deb via apt.
    ub_log = work / f"ub-{uver}.log"
    ub_urls = work / f"ub-{uver}.urls"
    res_dry = run_inst(rendered, ["--method", "package", "--dry-run"], base_env(bin_root_apt, sr_ub))
    assert res_dry.returncode == 0, (uver, res_dry.stdout, res_dry.stderr)
    assert "overrides the embedded 1.0.0 version pin; installing latest signed package from" in res_dry.stdout, res_dry.stdout
    assert "  method: package (apt)" in res_dry.stdout, res_dry.stdout

    bin_ub_apt = make_env_bin(f"ub-{uver}-apt", uid=0, tools=[
        ("curl", fake_curl), ("gpg", fake_gpg), ("sha256sum", fake_sha_both),
        ("dpkg", dpkg_stub), ("apt-get", apt_stub), ("systemctl", fake_systemctl),
    ])
    res_real = run_inst(
        rendered, ["--method", "package"],
        base_env(bin_ub_apt, sr_ub, REPO_FX=str(repo_fx), PKG_LOG=str(ub_log), CURL_LOG=str(ub_urls)),
    )
    assert res_real.returncode == 0, (uver, res_real.stdout, res_real.stderr)
    assert "overrides the embedded 1.0.0 version pin; installing latest signed package from" in res_real.stdout, res_real.stdout
    assert "apt-get install -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold olivares" in ub_log.read_text(encoding="utf-8").splitlines()

    # 6c. Non-root --dry-run (--method auto, no --bindir) on Ubuntu 24.04/26.04 with apt-get:
    #     exits 0 cleanly with the planned recommendation instead of an error wall.
    for script_label, script_path, extra_args in (
        ("install.sh", install, ["--version", "1.0.0", "--dry-run"]),
        ("rendered", rendered, ["--dry-run"]),
    ):
        res_nr_dry = run_inst(script_path, extra_args, base_env(bin_user_apt, sr_ub))
        assert res_nr_dry.returncode == 0, (uver, script_label, res_nr_dry.stdout, res_nr_dry.stderr)
        assert res_nr_dry.stderr == "", (uver, script_label, res_nr_dry.stderr)
        assert "  method: binary (blocked by AppArmor userns); rerun with sudo sh to auto-select package (apt)" in res_nr_dry.stdout, (uver, script_label, res_nr_dry.stdout)
        assert "  recommended: curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh" in res_nr_dry.stdout, (uver, script_label, res_nr_dry.stdout)
        assert "  action: dry-run; no downloads or filesystem changes" in res_nr_dry.stdout, (uver, script_label, res_nr_dry.stdout)
        assert "—" not in res_nr_dry.stdout, (uver, script_label, res_nr_dry.stdout)

    # 6d. Non-root --method binary --dry-run on Ubuntu 24.04/26.04 still refuses cleanly.
    res_nr_bin = run_inst(rendered, ["--method", "binary", "--dry-run"], base_env(bin_user_apt, sr_ub))
    assert res_nr_bin.returncode == 1, (uver, res_nr_bin.stdout, res_nr_bin.stderr)
    assert "nothing was installed" in res_nr_bin.stderr, res_nr_bin.stderr

    # 6e. Non-root real run (no --dry-run) on Ubuntu 24.04/26.04 refuses immediately BEFORE any
    #     release lookup or binary installation plan: empty stdout, zero network calls (proven with
    #     a logging curl on PATH that logs every invocation to CURL_LOG), 1-line sudo command in
    #     the first three lines of stderr, manual apt fallback below, no em-dashes, no apparmor_parser.
    no_net_log = work / f"ub-{uver}-nonet.urls"
    logging_curl = """#!/bin/sh
printf '%s\\n' "$*" >>"$CURL_LOG"
printf 'https://must-not-be-called.invalid/olivaresai/olivares/releases/tag/1.0.5'
"""
    bin_user_apt_net = make_env_bin(f"ub-{uver}-user-apt-net", uid=1000, tools=[
        ("apt-get", apt_stub), ("dpkg", dpkg_stub), ("curl", logging_curl),
    ])
    for real_label, real_script in (("install.sh", install), ("rendered", rendered)):
        if no_net_log.exists():
            no_net_log.unlink()
        res_nr_real = run_inst(
            real_script, [],
            base_env(bin_user_apt_net, sr_ub, CURL_LOG=str(no_net_log), OLIVARES_GITHUB_URL="https://must-not-be-called.invalid"),
        )
        assert res_nr_real.returncode == 1, (uver, real_label, res_nr_real.stdout, res_nr_real.stderr)
        assert res_nr_real.stdout == "", (uver, real_label, f"expected no plan on stdout before refusal, got:\n{res_nr_real.stdout}")
        assert not no_net_log.exists(), (uver, real_label, f"installer queried the network before AppArmor refusal: {no_net_log.read_text(encoding='utf-8')}")
        err_text = res_nr_real.stderr
        err_lines = err_text.splitlines()
        assert "nothing was installed" in err_lines[0], (uver, real_label, err_lines[:5])
        assert "curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh" in "\n".join(err_lines[:3]), (uver, real_label, err_lines[:5])
        assert "—" not in err_text, err_text
        cmd_pos = err_text.find("curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh")
        apt_pos = err_text.find("Manual APT fallback")
        assert cmd_pos > 0 and apt_pos > cmd_pos, f"1-line sudo command must precede manual APT fallback:\n{err_text}"
        assert "apparmor_parser" not in err_text and "sudo tee" not in err_text, err_text
print("ok - Ubuntu 24.04/26.04 pinned-asset root, non-root --dry-run, and fail-fast AppArmor refusal hold")
PYPKG

expect_rc 0 "every truncated prefix of curl|sh scripts is refused by dash -n or changes nothing" \
  python3 - "$root" "$scratch" <<'PYCUT'
import pathlib
import shutil
import subprocess
import sys

root, scratch = map(pathlib.Path, sys.argv[1:])
shell = shutil.which("dash") or "/bin/sh"
work = scratch / "cut-prefixes"
work.mkdir()
empty_bin = work / "empty-bin"
empty_bin.mkdir()

for rel in ("scripts/install.sh", "scripts/install-bootstrap.sh"):
    lines = (root / rel).read_text(encoding="utf-8").splitlines(keepends=True)
    main_starts = [i for i, line in enumerate(lines, 1) if line.strip() == "main() {"]
    assert len(main_starts) == 1, f"{rel}: expected single main() {{ definition, found {main_starts}"
    main_start = main_starts[0]
    assert lines[-1].strip() == 'main "$@"', f"{rel}: last line must be main \"$@\", got {lines[-1]!r}"
    main_end = max(i for i, line in enumerate(lines[:-1], 1) if line.strip() == "}")
    assert main_end > main_start, f"{rel}: could not locate closing brace of main()"

    parsed_outside = 0
    for n in range(1, len(lines)):
        prefix = "".join(lines[:n])
        chk = subprocess.run([shell, "-n"], input=prefix, text=True, capture_output=True, timeout=10)
        if main_start <= n < main_end:
            assert chk.returncode != 0, f"{rel}: truncated prefix 1..{n} inside main() parsed cleanly!"
            continue
        if chk.returncode == 0:
            parsed_outside += 1
            home = work / f"home-{rel.replace('/', '_')}-{n}"
            tmp = work / f"tmp-{rel.replace('/', '_')}-{n}"
            bindir = work / f"bin-{rel.replace('/', '_')}-{n}"
            home.mkdir()
            tmp.mkdir()
            run_env = {"PATH": str(empty_bin), "HOME": str(home), "TMPDIR": str(tmp)}
            res = subprocess.run(
                [shell, "-s", "--", "--version", "1.0.0", "--bindir", str(bindir)],
                input=prefix, env=run_env, text=True, capture_output=True, timeout=10,
            )
            assert res.returncode == 0, f"{rel}: prefix 1..{n} exited {res.returncode}: {res.stderr}"
            assert res.stdout == "" and res.stderr == "", f"{rel}: prefix 1..{n} produced output: {res.stdout!r} {res.stderr!r}"
            assert not any(home.iterdir()) and not any(tmp.iterdir()) and not bindir.exists(), (
                f"{rel}: prefix 1..{n} mutated filesystem"
            )
    print(f"ok - {rel}: all {main_end - main_start} main() prefixes rejected by {shell} -n; {parsed_outside} outer prefixes no-op")
PYCUT

expect_rc 0 "noexec cosign fallback refuses unowned, world-writable, symlink or unset cache parents" \
  python3 - "$root" "$scratch" <<'PYCACHE'
import hashlib
import os
import pathlib
import shutil
import subprocess
import sys

root, scratch = map(pathlib.Path, sys.argv[1:])
work = scratch / "r6-cache"
fixture = work / "fixture"
fakebin = work / "fakebin"
noexec_tmp = work / "noexec-tmp"
fixture.mkdir(parents=True)
fakebin.mkdir()
noexec_tmp.mkdir()

# Fake cosign fails with rc 126 when invoked inside NOEXEC_TMP, simulating a noexec mount,
# and logs execution when invoked from a staged cache directory.
fake_cosign = fixture / "cosign-linux-amd64"
fake_cosign.write_text("""#!/bin/sh
case "$0" in
  "$NOEXEC_TMP"/*) exit 126 ;;
esac
printf '%s\\n' "$0" >>"$COSIGN_EXEC_LOG"
case "$1" in
  version) exit 0 ;;
  verify-blob) exit 1 ;;
esac
exit 1
""", encoding="utf-8")
fake_cosign.chmod(0o755)

(fixture / "checksums.txt").write_text("0" * 64 + "  olivares_1.0.0_linux_amd64.tar.gz\n", encoding="utf-8")
(fixture / "checksums.txt.sig").write_text("sig\n", encoding="utf-8")
(fixture / "checksums.txt.pem").write_text("pem\n", encoding="utf-8")

(fakebin / "curl").write_text("""#!/bin/sh
set -eu
url="" dest=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
cp "$COSIGN_FIXTURE/${url##*/}" "$dest"
""", encoding="utf-8")
(fakebin / "curl").chmod(0o755)

real_sha256 = shutil.which("sha256sum")
(fakebin / "sha256sum").write_text(f"""#!/bin/sh
case "$1" in
  */cosign)
    printf '309779b0c4e409186b0a80daba99041fe2cf65a920ce645013901df6211895a9  %s\\n' "$1"
    exit 0
    ;;
esac
exec {real_sha256} "$@"
""", encoding="utf-8")
(fakebin / "sha256sum").chmod(0o755)

good_cache = work / "good-cache"
good_cache.mkdir(mode=0o755)
world_cache = work / "world-cache"
world_cache.mkdir()
world_cache.chmod(0o777)
sym_cache = work / "sym-cache"
sym_cache.symlink_to(good_cache)

base_env = {
    "PATH": f"{fakebin}:/usr/bin:/bin",
    "TMPDIR": str(noexec_tmp),
    "NOEXEC_TMP": str(noexec_tmp),
    "COSIGN_FIXTURE": str(fixture),
    "OLIVARES_GITHUB_URL": "https://fixture.invalid",
    "OLIVARES_COSIGN_RELEASE_URL": "https://fixture.invalid/cosign",
    "OLIVARES_OS": "linux",
    "OLIVARES_ARCH": "amd64",
    "CI": "1",
}

for rel in ("scripts/install.sh", "scripts/install-bootstrap.sh"):
    script = root / rel
    args = ["/bin/sh", str(script), "--version", "1.0.0", "--bindir", str(work / "never-bin")]

    # 1. Both HOME and XDG_CACHE_HOME unset -> refused (never falls back to /tmp/.cache).
    log = work / f"exec-unset-{script.name}.log"
    res = subprocess.run(args, env=dict(base_env, COSIGN_EXEC_LOG=str(log)), capture_output=True, text=True, timeout=20)
    assert res.returncode == 1 and "neither XDG_CACHE_HOME nor HOME is set" in res.stderr, f"{rel} unset: {res.stderr}"
    assert not log.exists(), f"{rel} unset executed cosign"

    # 2. World-writable cache parent -> refused.
    log = work / f"exec-world-{script.name}.log"
    res = subprocess.run(
        args, env=dict(base_env, XDG_CACHE_HOME=str(world_cache), COSIGN_EXEC_LOG=str(log)),
        capture_output=True, text=True, timeout=20,
    )
    assert res.returncode == 1 and "must be owned by the current user and not world-writable" in res.stderr, f"{rel} world: {res.stderr}"
    assert not log.exists(), f"{rel} world executed cosign"

    # 3. Symlink cache parent -> refused.
    log = work / f"exec-sym-{script.name}.log"
    res = subprocess.run(
        args, env=dict(base_env, XDG_CACHE_HOME=str(sym_cache), COSIGN_EXEC_LOG=str(log)),
        capture_output=True, text=True, timeout=20,
    )
    assert res.returncode == 1 and "refusing to stage cosign under symlink" in res.stderr, f"{rel} sym: {res.stderr}"
    assert not log.exists(), f"{rel} sym executed cosign"

    # 4. Foreign-owned directory (/var/tmp owned by root when running non-root) -> refused.
    if os.geteuid() != 0 and pathlib.Path("/var/tmp").is_dir():
        log = work / f"exec-foreign-{script.name}.log"
        res = subprocess.run(
            args, env=dict(base_env, XDG_CACHE_HOME="/var/tmp", COSIGN_EXEC_LOG=str(log)),
            capture_output=True, text=True, timeout=20,
        )
        assert res.returncode == 1 and "must be owned by the current user" in res.stderr, f"{rel} foreign: {res.stderr}"
        assert not log.exists(), f"{rel} foreign executed cosign"

    # 5. Owned 0755 cache parent -> stages verified cosign into mktemp dir, runs it, cleans up on exit.
    log = work / f"exec-good-{script.name}.log"
    res = subprocess.run(
        args, env=dict(base_env, XDG_CACHE_HOME=str(good_cache), COSIGN_EXEC_LOG=str(log)),
        capture_output=True, text=True, timeout=20,
    )
    assert res.returncode == 1, f"{rel} good expected verify-blob failure rc=1, got {res.returncode}"
    assert log.exists() and str(good_cache) in log.read_text(encoding="utf-8"), f"{rel} good did not run staged cosign: {res.stderr}"
    leftovers = list(good_cache.glob("olivares-install.*"))
    assert not leftovers, f"{rel} left staged cosign dirs behind: {leftovers}"
    print(f"ok - {rel}: cache parent ownership and cleanup verified")
PYCACHE


printf '1..%d\n' "$passes"
