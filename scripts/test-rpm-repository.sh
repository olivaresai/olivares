#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Red cases for the signed rpm-md repository.
# --self-test runs without a container. --qualify runs the Fedora 44 cases.
set -euo pipefail
LC_ALL=C
export LC_ALL

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
signer="${root}/scripts/rpm-payload-sign.py"
renderer="${root}/scripts/render-rpm-repodata.py"
client="${root}/scripts/dnf-repository-client.sh"
template="${root}/packaging/repositories/dnf-repo.template"
publish_workflow="${root}/.github/workflows/publish-packages.yml"
tool_pins="${root}/packaging/repositories/rpm-signing-tools.txt"

fail() {
	printf 'test-rpm-repository: refused — %s\n' "$*" >&2
	exit 1
}
blind() {
	printf 'test-rpm-repository: could not check — %s\n' "$*" >&2
	exit 2
}

scratch_dir() {
	local base="${TMPDIR:-/tmp}"
	[[ "$base" == /* && -d "$base" ]] || blind "TMPDIR must be an existing absolute directory"
	mktemp -d "${base}/rpm-repository.XXXXXX"
}

assert_closed_text() {
	local file="$1"
	# DNF 4 (AlmaLinux 10, RHEL 10) reads the package signature check only from
	# gpgcheck and ignores pkg_gpgcheck; DNF5 reads both. The file sets exactly these
	# three, once each: a later line wins in an INI file, spaces around the equals sign
	# are accepted, and one more gpgcheck line of any spelling reopens a check.
	[[ "$(grep -E '^[[:space:]]*(pkg_|repo_)?gpgcheck[[:space:]]*=' "$file" | LC_ALL=C sort)" == \
		$'gpgcheck=1\npkg_gpgcheck=1\nrepo_gpgcheck=1' ]]
}

write_fixture() {
	local dest="$1" mode="$2"
	python3 - "$dest" "$mode" <<'PY'
import bz2
import gzip
import hashlib
import lzma
import sys
from pathlib import Path

dest = Path(sys.argv[1])
mode = sys.argv[2]
repodata = dest / "repodata"
repodata.mkdir(parents=True)
payload = b"<metadata>primary</metadata>\n"
# open-KIND-VARIANT modes supply open-checksum and open-size for one compression.
kind = mode.split("-")[1] if mode.startswith("open-") else "gz"
compressors = {
    "gz": lambda data: gzip.compress(data, mtime=0),
    "bz2": bz2.compress,
    "xz": lzma.compress,
    "zst": lambda data: b"\x28\xb5\x2f\xfd" + data,
}
blob = compressors[kind](payload)
name = f"primary.xml.{kind}"
digest = hashlib.sha256(blob).hexdigest()
size = len(blob)
if mode == "wrong-hash":
    digest = "ab" * 32
(repodata / name).write_bytes(blob)
open_fields = ""
if mode.startswith("open-"):
    open_hash = hashlib.sha256(payload).hexdigest()
    open_size = str(len(payload))
    if mode.endswith("-wrong-hash"):
        open_hash = "00" * 32
    if mode.endswith("-garbage-size"):
        open_size = "garbage"
    if mode.endswith("-wrong-size"):
        open_size = str(len(payload) + 1)
    open_fields = f'<open-checksum type="sha256">{open_hash}</open-checksum><open-size>{open_size}</open-size>'
text = """<?xml version=\"1.0\" encoding=\"UTF-8\"?>
<repomd xmlns=\"http://linux.duke.edu/metadata/repo\">
  <data type=\"primary\">
    <checksum type=\"sha256\">{digest}</checksum>
    <size>{size}</size>
    <location href=\"repodata/{name}\"/>{open_fields}
  </data>
</repomd>
""".format(digest=digest, size=size, name=name, open_fields=open_fields)
(repodata / "repomd.xml").write_text(text, encoding="utf-8")
armor = "-----BEGIN PGP SIGNATURE-----\n\nZm9v\n-----END PGP SIGNATURE-----\n"
if mode == "bad-asc":
    armor = "not a signature\n"
if mode != "missing-asc":
    (repodata / "repomd.xml.asc").write_text(armor, encoding="utf-8")
if mode == "unnamed":
    (repodata / "not-named.xml.gz").write_bytes(blob)
if mode == "symlink-dir":
    (dest / "extra").mkdir()
    (dest / "extra" / "unnamed.xml.gz").write_bytes(blob)
    (repodata / "alias").symlink_to("../extra", target_is_directory=True)
if mode == "symlink-file":
    (repodata / "linked.xml.gz").symlink_to(name)
PY
}

# Parse each workflow with PyYAML, as the Actions runner will. A run block whose
# text leaves its literal indentation is invalid YAML and the workflow cannot be
# dispatched. Every step with uses: must name a 40-hex commit, or a composite
# action of this repository (./.github/actions/<name>, which must exist there).
check_workflows() {
	ROOT="$root" python3 - "$@" <<'PY'
import os
import re
import sys
from pathlib import Path

try:
    import yaml
except ImportError:
    print("test-rpm-repository: could not check — PyYAML is absent, so no workflow was parsed", file=sys.stderr)
    raise SystemExit(2)


def refuse(message):
    print(f"test-rpm-repository: refused — {message}", file=sys.stderr)
    raise SystemExit(1)


def pinned_or_local(uses):
    uses = str(uses)
    if re.fullmatch(r"[^@\s]+@[0-9a-f]{40}", uses):
        return True
    local = re.fullmatch(r"\./\.github/actions/([A-Za-z0-9][A-Za-z0-9._-]*)", uses)
    if local is None or local.group(1).endswith("."):
        return False
    action = Path(os.environ["ROOT"]) / ".github" / "actions" / local.group(1)
    return (action / "action.yml").is_file() or (action / "action.yaml").is_file()


for name in sys.argv[1:]:
    path = Path(name)
    try:
        document = yaml.safe_load(path.read_text(encoding="utf-8"))
    except yaml.YAMLError as error:
        refuse(f"{path.name} is not valid YAML: " + " ".join(str(error).split()))
    jobs = document.get("jobs") if isinstance(document, dict) else None
    if not isinstance(jobs, dict) or not jobs:
        refuse(f"{path.name} has no jobs mapping")
    for job_name, job in jobs.items():
        steps = job.get("steps") if isinstance(job, dict) else None
        if not isinstance(steps, list) or not steps:
            refuse(f"{path.name} job {job_name} has no steps list")
        for step in steps:
            if not isinstance(step, dict):
                refuse(f"{path.name} job {job_name} has a step that is not a mapping")
            uses = step.get("uses")
            if uses is not None and not pinned_or_local(uses):
                refuse(f"{path.name} step {step.get('name')} uses an action that is neither pinned by commit nor in this repository's .github/actions")
            run = step.get("run")
            if run is not None and not isinstance(run, str):
                refuse(f"{path.name} step {step.get('name')} run is not a string")
    print(f"test-rpm-repository: workflow parses: {path.name}")
PY
}

# The reader's RPM-01 case: one line of a run block at column 1.
write_column_one_workflow() {
	python3 - "$1" "$2" <<'PY'
import sys
from pathlib import Path

lines = Path(sys.argv[1]).read_text(encoding="utf-8").split("\n")
for index, line in enumerate(lines):
    if line.rstrip().endswith("run: |"):
        lines.insert(index + 2, "import hashlib, os")
        break
else:
    raise SystemExit("workflow has no literal run block to break")
Path(sys.argv[2]).write_text("\n".join(lines), encoding="utf-8")
PY
}

RELEASE_BASE_URL=https://github.com/olivaresai/olivares/releases/download

# Asset versions and tags share the two-number identity.
release_tag() {
	local version="${1:-}"
	[[ "$version" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || blind "release version must be MAJOR.MINOR.PATCH"
	printf '%s\n' "$version"
}

# Download the published amd64 rpm and checksums.txt, then check the rpm against
# its own line. GitHub answers a release asset with a redirect to its storage
# host; without --location curl writes the empty 302 body and exits 0. curl(1):
# --location follows the redirect, --proto and --proto-redir keep every hop on
# HTTPS, --fail turns an HTTP error into a non-zero exit.
fetch_release() {
	local version="${1:-}" dest="${2:-}"
	local tag
	tag=$(release_tag "$version") || exit 2
	[[ "$dest" == /* ]] || blind "release destination must be an absolute path"
	mkdir -p -- "$dest"
	local name="olivares_${version}_linux_amd64.rpm" asset
	local release_assets=("$name" checksums.txt)
	for asset in "${release_assets[@]}"; do
		rm -f -- "${dest:?}/$asset"
		curl --fail --silent --show-error --location --max-redirs 5 \
			--proto '=https' --proto-redir '=https' --tlsv1.2 \
			--output "$dest/$asset" "${RELEASE_BASE_URL}/${tag}/${asset}" ||
			fail "release asset download failed: ${asset}"
		[[ -f "$dest/$asset" && -s "$dest/$asset" ]] || fail "release asset is zero bytes: ${asset}"
	done
	python3 - "$dest/checksums.txt" "$dest/$name" "$name" <<'PY'
import hashlib
import sys
from pathlib import Path

checksums, rpm_file, name = sys.argv[1:]
expected = [
    parts[0]
    for parts in (line.split() for line in Path(checksums).read_text(encoding="utf-8").splitlines())
    if len(parts) == 2 and parts[1].lstrip("*") == name
]
if len(expected) != 1 or len(expected[0]) != 64:
    print(f"test-rpm-repository: refused — checksums.txt has no single sha256 line for {name}", file=sys.stderr)
    raise SystemExit(1)
if hashlib.sha256(Path(rpm_file).read_bytes()).hexdigest() != expected[0].lower():
    print(f"test-rpm-repository: refused — {name} does not match published checksums.txt", file=sys.stderr)
    raise SystemExit(1)
print(f"test-rpm-repository: {name} matches published checksums.txt")
PY
}

# A curl stub that answers as the release host does: without --location, the
# empty 302 body and exit 0. STUB_CURL_MODE=empty keeps the empty body with
# --location; empty-rpm serves a zero-byte rpm whose published sha256 is that of
# zero bytes; mismatch publishes a wrong sha256.
write_stub_curl() {
	local bin="$1"
	printf '#!%s\n' "$(command -v python3)" >"$bin/curl"
	cat >>"$bin/curl" <<'PY'
import hashlib
import json
import os
import sys
from pathlib import Path

args = sys.argv[1:]
with open(os.environ["STUB_LOG"], "a", encoding="utf-8") as log:
    log.write(json.dumps(["curl", *args]) + "\n")
url = args[-1]
output = Path(args[args.index("--output") + 1])
mode = os.environ.get("STUB_CURL_MODE", "ok")
payload = b"" if mode == "empty-rpm" else b"stub rpm payload\n"
if "--location" not in args or mode == "empty":
    output.write_bytes(b"")
    raise SystemExit(0)
version = url.rsplit("/", 2)[1].lstrip("v")
name = f"olivares_{version}_linux_amd64.rpm"
if url.endswith("/checksums.txt"):
    digest = "0" * 64 if mode == "mismatch" else hashlib.sha256(payload).hexdigest()
    output.write_text(f"{'1' * 64}  {name}.cdx.sbom.json\n{digest}  {name}\n", encoding="utf-8")
else:
    output.write_bytes(payload)
PY
	chmod 0755 "$bin/curl"
}

STUB_FINGERPRINT=0123456789ABCDEF0123456789ABCDEF01234567
# The olivares package the fixture repositories hold, named for the release this tree builds.
# release
FIXTURE_RPM=olivares-1.0.7-1.x86_64.rpm
# /release

# Stub gpg, rpm, rpmkeys, rpmsign and createrepo_c for the path tests. Every call
# is appended to $STUB_LOG as a JSON argv. The gpg stub's detached signature
# carries the signer fingerprint and the sha256 of the signed file, so a changed
# repomd.xml fails its --verify. The createrepo_c stub writes gzip rpm-md from
# NAME-VERSION-RELEASE.ARCH.rpm file names.
write_stub_tools() {
	local bin="$1" python
	python=$(command -v python3)
	printf '#!%s\n' "$python" >"$bin/stub-tool"
	cat >>"$bin/stub-tool" <<'PY'
import gzip
import hashlib
import json
import os
import re
import sys
from pathlib import Path

tool = Path(sys.argv[0]).name
args = sys.argv[1:]
with open(os.environ["STUB_LOG"], "a", encoding="utf-8") as log:
    log.write(json.dumps([tool, *args]) + "\n")


def value(flag):
    return args[args.index(flag) + 1] if flag in args else None


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def _read_real_rpm_nevra(path):
    try:
        data = Path(path).read_bytes()
    except OSError:
        return None
    if len(data) < 112 or data[:4] != b"\xed\xab\xee\xdb" or data[96:100] != b"\x8e\xad\xe8\x01":
        return None
    import struct
    def parse_hdr(off):
        if off + 16 > len(data) or data[off : off + 4] != b"\x8e\xad\xe8\x01":
            return None, 0
        cnt, store_sz = struct.unpack_from(">II", data, off + 8)
        idx = off + 16
        store = idx + cnt * 16
        end = store + store_sz
        if end > len(data):
            return None, 0
        vals = {}
        for i in range(cnt):
            tag, kind, rel, items = struct.unpack_from(">IIII", data, idx + i * 16)
            pos = store + rel
            if kind in (6, 8, 9) and items >= 1:
                term = data.index(0, pos, end)
                vals[tag] = data[pos:term].decode("utf-8", "replace")
            elif kind == 4 and items >= 1:
                vals[tag] = struct.unpack_from(">I", data, pos)[0]
        return vals, end
    _, sig_end = parse_hdr(96)
    if not sig_end:
        return None
    hdr_start = (sig_end + 7) & ~7
    tags, _ = parse_hdr(hdr_start)
    if not tags or 1000 not in tags or 1001 not in tags or 1002 not in tags or 1022 not in tags:
        return None
    return str(tags[1000]), str(tags[1001]), str(tags[1002]), str(tags[1022])


def header_signed(path):
    """Whether the signature header of the file itself carries an OpenPGP signature tag."""
    data = Path(path).read_bytes()
    if data[96:100] != b"\x8e\xad\xe8\x01":
        return False
    count = int.from_bytes(data[104:108], "big")
    return any(int.from_bytes(data[112 + 16 * i : 116 + 16 * i], "big") in (267, 268, 278, 1002, 1005) for i in range(count))


# The signings of this run. The default stub rpmsign changes no byte, so what it signed is written here, under the pid
# of the signer that ran it: the next signer finds the package unsigned again.
SIGNINGS = Path(os.environ["STUB_LOG"] + ".signings")
SIGNING = f"{os.getppid()} {args[-1] if args else ''}"
if tool == "rpmsign":
    with SIGNINGS.open("a", encoding="utf-8") as handle:
        handle.write(SIGNING + "\n")


def stub_nevra(file_path):
    """Read real RPM header if present, else parse NAME-VER-REL.ARCH.rpm or NAME_VER_linux_ARCH.rpm."""
    real = _read_real_rpm_nevra(file_path)
    if real is not None:
        return real
    file_name = Path(file_path).name
    match = re.fullmatch(r"(?P<name>[a-z-]+)_(?P<ver>[0-9.A-Za-z~-]+)_linux_(?P<asset>amd64|arm64|noarch)\.rpm", file_name)
    if match is not None:
        return match["name"], match["ver"], "1", {"amd64": "x86_64", "arm64": "aarch64", "noarch": "noarch"}[match["asset"]]
    match = re.fullmatch(r"(?P<name>.+)-(?P<ver>[^-]+)-(?P<rel>[^-]+)\.(?P<arch>[^.]+)\.rpm", file_name)
    if match is None:
        raise SystemExit(f"stub cannot name {file_name}")
    return match["name"], match["ver"], match["rel"], match["arch"]


if tool == "gpg":
    if "--import" in args and os.environ.get("STUB_GPG_IMPORT_FAIL") == "1":
        raise SystemExit(2)
    if "--export" in args:
        sys.stdout.write("-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nstub\n-----END PGP PUBLIC KEY BLOCK-----\n")
    elif "--detach-sign" in args:
        signer = os.environ.get("STUB_GPG_SIGN_AS") or value("--local-user").rstrip("!")
        body = f"{signer} {sha256(Path(args[-1]).read_bytes())}"
        Path(value("--output")).write_text(f"-----BEGIN PGP SIGNATURE-----\n\n{body}\n-----END PGP SIGNATURE-----\n")
    elif "--verify" in args:
        lines = Path(args[-2]).read_text(errors="replace").splitlines()
        body = lines[2].split() if len(lines) == 4 and lines[0] == "-----BEGIN PGP SIGNATURE-----" else []
        if len(body) != 2 or body[1] != sha256(Path(args[-1]).read_bytes()):
            raise SystemExit(1)
        if value("--status-fd") == "1":
            sys.stdout.write(f"[GNUPG:] VALIDSIG {body[0]} 2026-09-27 1790000000 0 4 0 1 8 00 {body[0]}\n")
elif tool == "rpmsign" and os.environ.get("STUB_RPMSIGN_TAMPER") == "1":
    with open(args[-1], "ab") as handle:
        handle.write(b"x")
elif tool == "rpmsign" and os.environ.get("STUB_RPMSIGN_REAL_GPG") == "1":
    import struct
    import subprocess
    rpm_p = Path(args[-1])
    raw = rpm_p.read_bytes()
    if len(raw) >= 112 and raw[:4] == b"\xed\xab\xee\xdb" and raw[96:100] == b"\x8e\xad\xe8\x01":
        def _hdr_end(off):
            cnt, sz = struct.unpack_from(">II", raw, off + 8)
            return off + 16 + cnt * 16 + sz
        sig_end = _hdr_end(96)
        hdr_start = (sig_end + 7) & ~7
        hdr_end = _hdr_end(hdr_start)
        hdr_bytes = raw[hdr_start:hdr_end]
        body = raw[hdr_start:]
        key_id = value("--key-id") or ""
        gpg_home = ""
        for idx, tok in enumerate(args):
            if tok == "--define" and idx + 1 < len(args) and args[idx + 1].startswith("_gpg_path "):
                gpg_home = args[idx + 1].split(" ", 1)[1].strip()
        cmd = [
            "gpg", "--homedir", gpg_home, "--batch", "--yes",
            "--pinentry-mode", "error", "--local-user", f"{key_id}!",
            "--digest-algo", "SHA256", "--no-armor", "--detach-sign",
        ]
        stamp = os.environ.get("STUB_RPMSIGN_STAMP", "")
        if stamp:
            cmd += ["--sig-notation", f"stamp@example.invalid={stamp}"]
        sig_res = subprocess.run(cmd, input=hdr_bytes, capture_output=True, check=False)
        if sig_res.returncode != 0:
            sys.stderr.write(sig_res.stderr.decode("utf-8", "replace"))
            raise SystemExit(sig_res.returncode)
        sig_bytes = sig_res.stdout
        sha_hex = hashlib.sha256(hdr_bytes).hexdigest().encode("ascii") + b"\0"
        store = bytearray()
        entries = []
        for tag, kind, payload, count in (
            (268, 7, sig_bytes, len(sig_bytes)),
            (273, 6, sha_hex, 1),
        ):
            off = len(store)
            store.extend(payload)
            entries.append((tag, kind, off, count))
        sig_hdr = b"\x8e\xad\xe8\x01" + b"\0" * 4 + struct.pack(">II", len(entries), len(store))
        sig_hdr += b"".join(struct.pack(">IIII", *entry) for entry in entries) + bytes(store)
        pad = b"\0" * ((8 - ((96 + len(sig_hdr)) % 8)) % 8)
        rpm_p.write_bytes(raw[:96] + sig_hdr + pad + body)
elif tool == "rpmsign" and os.environ.get("STUB_RPMSIGN_STAMP"):
    # Test-only: an rpmsign that writes the lead anew. Only bytes inside the 96-byte lead
    # change; the signature header and everything after it stay as they were.
    stamp = os.environ["STUB_RPMSIGN_STAMP"].encode("ascii")[:32]
    rpm_p = Path(args[-1])
    raw = bytearray(rpm_p.read_bytes())
    raw[60 : 60 + len(stamp)] = stamp
    rpm_p.write_bytes(bytes(raw))
elif tool == "rpm" and "--querytags" in args:
    if os.environ.get("STUB_RPM_QUERYTAGS_FAIL") == "1":
        raise SystemExit(1)
    tags = ["RSAHEADER", "DSAHEADER", "SIGPGP", "SIGGPG"]
    if os.environ.get("STUB_RPM_QUERYTAGS_EMPTY") == "1":
        tags = []
    elif os.environ.get("STUB_RPM_OPENPGP", "1") == "1":
        tags.append("OPENPGP")
    sys.stdout.write("\n".join(tags) + "\n")
elif tool == "rpm" and any("%{NAME}" in arg or "%{RELEASE}" in arg for arg in args):
    name, ver, rel, arch = stub_nevra(args[-1])
    qf = value("--qf") or ""
    if "%{RELEASE}" in qf and "%{NAME}" not in qf:
        sys.stdout.write(f"0:{ver}-{rel}\n")
    else:
        sys.stdout.write(f"{name} {ver} {arch}\n")
elif tool == "rpm" and "--qf" in args:
    # One answer per query line, keyed on the --qf flag so an EMPTY query prints nothing,
    # the way a real rpm does. Debian 13's rpm 4.20.1 does not know the OPENPGP tag: it
    # rejects the whole query as unknown and yields nothing (measured, the regression), which
    # read a signed header as unsigned. The signature lands on the tag STUB_RPM_SIGNATURE
    # names (default RSAHEADER, the pgpsig tags' carrier).
    query = value("--qf") or ""
    if "%{OPENPGP}" in query and os.environ.get("STUB_RPM_OPENPGP", "1") != "1":
        sys.stderr.write("rpm: unknown tag OPENPGP\n")
        raise SystemExit(0)
    carrier = os.environ.get("STUB_RPM_SIGNATURE", "RSAHEADER")
    signed = header_signed(args[-1]) or (SIGNINGS.is_file() and SIGNING in SIGNINGS.read_text(encoding="utf-8").splitlines())
    for line in query.split("\\n"):
        tag = re.match(r"%\{(\w+)", line)
        if tag is None:
            continue
        sys.stdout.write(("RSA/SHA256, stub\n" if signed and tag.group(1) == carrier else "(none)\n"))
elif tool == "rpm":
    sys.stdout.write("RSA/SHA256, stub\n(none)\n(none)\n(none)\n(none)\n")
elif tool == "rpmkeys" and "-Kv" in args and os.environ.get("STUB_RPMKEYS_NOKEY_DB", "\0") in (value("--dbpath") or ""):
    sys.stdout.write(f"{args[-1]}:\n    Header V4 RSA/SHA256 Signature, key ID stub: NOKEY\n    Header SHA256 digest: OK\n")
    raise SystemExit(1)
elif tool == "rpmkeys" and "-Kv" in args:
    sys.stdout.write(f"{args[-1]}:\n    Header V4 RSA/SHA256 Signature, key ID stub: OK\n    Header SHA256 digest: OK\n")
elif tool == "createrepo_c":
    repo = Path(args[-1])
    packages = []
    for path in sorted(repo.glob("*.rpm")):
        name, ver, rel, arch = stub_nevra(path)
        packages.append(
            f'<package type="rpm"><name>{name}</name><arch>{arch}</arch>'
            f'<version epoch="0" ver="{ver}" rel="{rel}"/>'
            f'<checksum type="sha256" pkgid="YES">{sha256(path.read_bytes())}</checksum>'
            f'<location href="{path.name}"/></package>'
        )
    documents = {
        "primary": '<metadata xmlns="http://linux.duke.edu/metadata/common" '
        f'packages="{len(packages)}">' + "".join(packages) + "</metadata>\n",
        "filelists": '<filelists xmlns="http://linux.duke.edu/metadata/filelists"/>\n',
        "other": '<otherdata xmlns="http://linux.duke.edu/metadata/other"/>\n',
    }
    repodata = repo / "repodata"
    repodata.mkdir()
    entries = []
    for kind, text in documents.items():
        opened = ('<?xml version="1.0" encoding="UTF-8"?>\n' + text).encode()
        blob = gzip.compress(opened, mtime=0)
        name = f"{sha256(blob)}-{kind}.xml.gz"
        (repodata / name).write_bytes(blob)
        entries.append(
            f'<data type="{kind}"><checksum type="sha256">{sha256(blob)}</checksum>'
            f'<open-checksum type="sha256">{sha256(opened)}</open-checksum>'
            f'<location href="repodata/{name}"/><size>{len(blob)}</size><open-size>{len(opened)}</open-size></data>'
        )
    (repodata / "repomd.xml").write_text(
        '<?xml version="1.0" encoding="UTF-8"?>\n<repomd xmlns="http://linux.duke.edu/metadata/repo">'
        + "".join(entries) + "</repomd>\n"
    )
PY
	chmod 0755 "$bin/stub-tool"
	local tool
	for tool in gpg rpm rpmkeys rpmsign createrepo_c; do
		ln -s stub-tool "$bin/$tool"
	done
	ln -s "$python" "$bin/python3"
}

# An rpm-shaped file: a 96-byte lead, an empty signature header (no padding
# needed at 112 bytes), then stand-in header and payload bytes.
write_fixture_rpm() {
	python3 - "$1" <<'PY'
import sys
from pathlib import Path

lead = b"\xed\xab\xee\xdb\x03\x00" + bytes(90)
signature = b"\x8e\xad\xe8\x01" + bytes(4) + (0).to_bytes(4, "big") + (0).to_bytes(4, "big")
Path(sys.argv[1]).write_bytes(lead + signature + b"stand-in header and payload\n")
PY
}

# A test-environment key descriptor and a 0600 secret file for the stubs.
write_stub_key() {
	local dir="$1"
	python3 - "$dir/descriptor.json" "$STUB_FINGERPRINT" <<'PY'
import json
import sys
from pathlib import Path

Path(sys.argv[1]).write_text(json.dumps({
    "schema": "olivares.ai/package-repository-key/v1",
    "purpose": "apt-rpm-apk-repository-metadata",
    "environment": "test",
    "openpgp_fingerprint": sys.argv[2],
    "apk_public_key_name": "stub.rsa.pub",
    "apk_public_key_sha256": "0" * 64,
}) + "\n", encoding="utf-8")
PY
	printf 'stub secret\n' >"$dir/openpgp-secret.asc"
	chmod 0600 "$dir/openpgp-secret.asc"
}

# Run "$@" with only the stub tools on PATH and the stub key.
run_with_stubs() {
	local tools="$1" keys="$2"
	shift 2
	STUB_LOG="$tools/calls.jsonl" PATH="$tools" OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
		OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$keys/descriptor.json" \
		OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$keys/openpgp-secret.asc" \
		"$@"
}

# Exit 0 when $1 (a stub call log) holds a call whose argv starts with $2...
stub_called() {
	python3 - "$@" <<'PY'
import json
import sys
from pathlib import Path

want = sys.argv[2:]
for line in Path(sys.argv[1]).read_text(encoding="utf-8").splitlines():
    if json.loads(line)[: len(want)] == want:
        raise SystemExit(0)
raise SystemExit(1)
PY
}

# The exact case-results.tsv of a passing --inside-qualify run, in order.
QUALIFY_CASES=(
	$'unsigned\trefused'
	$'tampered\trefused'
	$'foreign-key-rpm\trefused'
	$'bad-repomd-asc\trefused'
	$'missing-repomd-asc\trefused'
	$'foreign-key-repomd\trefused'
	$'wrong-hash\trefused'
	$'unnamed-metadata\trefused'
	$'valid\tinstalled'
)

# A second disposable key, mounted at /foreign-keys. Only /keys is a trust anchor.
with_foreign_key() {
	OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE=/foreign-keys/descriptor.json \
		OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE=/foreign-keys/openpgp-secret.asc \
		"$@"
}

# gpg-agent's socket path must fit sun_path (108 bytes), which a long TMPDIR
# does not leave room for under DIR/NAME/gnupg/S.gpg-agent.browser.
key_scratch_dir() {
	local base="${TMPDIR:-/tmp}"
	((${#base} <= 40)) || base=/tmp
	mktemp -d "${base}/rk.XXXXXX"
}

# Stop the agents of the self-test keys and remove them, also after a refusal.
KEY_ANCHORS=""
cleanup_key_anchors() {
	[[ -n "$KEY_ANCHORS" && -d "$KEY_ANCHORS" ]] || return 0
	local home
	for home in "$KEY_ANCHORS"/*/gnupg; do
		[[ -d "$home" ]] || continue
		gpgconf --homedir "$home" --kill gpg-agent >/dev/null 2>&1 || true
	done
	rm -rf -- "$KEY_ANCHORS"
}
# publish_rpm's work directory holds the signer's GnuPG home while it signs.
# It is shredded and removed on every exit, including INT and TERM.
PUBLISH_WORK=""
cleanup_publish_work() {
	[[ -n "$PUBLISH_WORK" && -d "$PUBLISH_WORK" ]] || return 0
	find "$PUBLISH_WORK" -type f -exec shred -u -- {} + 2>/dev/null || true
	rm -rf -- "$PUBLISH_WORK"
	PUBLISH_WORK=""
}
trap 'cleanup_key_anchors; cleanup_publish_work' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Make a disposable key with the shared helper and print its fingerprint.
make_test_key() {
	local dir="$1"
	OLIVARES_PACKAGE_REPO_TEST_ONLY=1 bash "${root}/scripts/generate-package-repository-test-key.sh" "$dir" >/dev/null ||
		blind "generate-package-repository-test-key.sh failed for ${dir}"
	python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["openpgp_fingerprint"])' "$dir/descriptor.json"
}

# Detach-sign $3 into $4 with the key made in $1 whose fingerprint is $2.
sign_with_test_key() {
	gpg --homedir "$1/gnupg" --batch --yes --pinentry-mode loopback --passphrase '' \
		--local-user "$2!" --digest-algo SHA256 --armor --detach-sign --output "$4" "$3" 2>/dev/null
}

# check_rc LABEL WANT RC ERRFILE: exit 2 from a check means it could not look,
# and the self-test then exits 2 too; it is never reported as a refusal.
check_rc() {
	local label="$1" want="$2" rc="$3" err="$4"
	[[ "$rc" -eq "$want" ]] && return 0
	cat -- "$err" >&2 || true
	[[ "$rc" -eq 2 ]] && blind "${label} could not check (exit 2)"
	fail "${label} exited ${rc}, want ${want}"
}

# expect_delivery CASE EXIT REASON [ARG...]: copy the rendered appliance tree,
# apply CASE, and run verify-delivery with the stub key fingerprint and ARGs.
expect_delivery() {
	local case_name="$1" want="$2" reason="$3" source="$4" dest="$5"
	shift 5
	cp -a -- "$source" "$dest"
	python3 - "$dest" "$case_name" <<'PY'
import json
import sys
from pathlib import Path

repo = Path(sys.argv[1])
case = sys.argv[2]
manifest_path = repo / "delivery.json"
manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
if case == "wrong-package-digest":
    manifest["packages"][0]["sha256"] = "0" * 64
elif case == "wrong-repomd-digest":
    manifest["repomd_sha256"] = "0" * 64
elif case == "wrong-asc-digest":
    manifest["repomd_asc_sha256"] = "0" * 64
elif case == "wrong-fingerprint":
    manifest["key_fingerprint"] = "F" * 40
elif case == "dropped-package":
    manifest["packages"] = manifest["packages"][:1]
elif case == "missing-asc":
    (repo / "repodata" / "repomd.xml.asc").unlink()
elif case == "extra-rpm":
    (repo / "olivares-extra-1-1.x86_64.rpm").write_bytes(b"not delivered\n")
elif case == "tampered-rpm":
    target = repo / manifest["packages"][0]["file"]
    target.write_bytes(target.read_bytes() + b"x")
elif case not in ("good", "one-expected"):
    raise SystemExit(f"unknown delivery case {case}")
manifest_path.write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
PY
	local rc=0
	python3 "$renderer" verify-delivery --repo "$dest" --fingerprint "$STUB_FINGERPRINT" "$@" \
		>/dev/null 2>"$dest.err" || rc=$?
	if [[ "$rc" -ne "$want" ]]; then
		cat "$dest.err" >&2 || true
		fail "delivery ${case_name} exited ${rc}, want ${want}"
	fi
	if [[ -n "$reason" ]] && ! grep -qF -- "$reason" "$dest.err"; then
		cat "$dest.err" >&2 || true
		fail "delivery ${case_name} was refused for another reason than: ${reason}"
	fi
	printf 'test-rpm-repository: delivery %s exited %s\n' "$case_name" "$rc"
}

# expect_verify MODE EXIT [REASON]: REASON must appear in the refusal.
expect_verify() {
	local mode="$1" want="$2" reason="${3:-}"
	local fixture
	fixture=$(scratch_dir)
	write_fixture "$fixture" "$mode"
	local rc=0
	python3 "$renderer" verify --repo "$fixture" >/dev/null 2>"$fixture/verify.err" || rc=$?
	if [[ "$rc" -ne "$want" ]]; then
		printf 'test-rpm-repository: verify %s exited %s, want %s\n' "$mode" "$rc" "$want" >&2
		cat "$fixture/verify.err" >&2 || true
		exit 1
	fi
	if [[ -n "$reason" ]] && ! grep -qF -- "$reason" "$fixture/verify.err"; then
		cat "$fixture/verify.err" >&2 || true
		fail "verify ${mode} was refused for another reason than: ${reason}"
	fi
	rm -rf "$fixture"
	printf 'test-rpm-repository: verify %s exited %s\n' "$mode" "$rc"
}

self_test() {
	local force="${OLIVARES_RPM_SELF_TEST_FORCE_REPO_GPGCHECK:-}"
	bash -n "$client"
	bash -n "$0"
	python3 -m py_compile "$signer" "$renderer"
	python3 -B "$root/scripts/test-rpm-payload-sign.py"
	# shellcheck disable=SC1090
	source "$client"
	# The client is read here for its functions. Sourced, it must leave this script's EXIT trap,
	# which shreds publish_rpm's work directory (the signer's GnuPG home) and stops the key agents.
	[[ "$(trap -p EXIT)" == *"cleanup_key_anchors; cleanup_publish_work"* ]] ||
		fail "sourcing the dnf client replaced this script's EXIT trap"
	local rendered_dir rendered rc
	rendered_dir=$(scratch_dir)
	rendered="$rendered_dir/olivares.repo"
	if [[ -n "$force" ]]; then
		OLIVARES_RPM_SELF_TEST_FORCE_REPO_GPGCHECK="$force" \
			render_repo_file olivares "Olivares AI" "file:///repository" "file:///pinned/key.asc" "$rendered" || true
		if assert_closed_text "$rendered"; then
			fail "negative control accepted a repository file whose metadata check was not 1"
		fi
		printf 'test-rpm-repository: negative control refused the open repository file\n'
		exit 1
	fi
	render_repo_file olivares "Olivares AI" "file:///repository" "file:///pinned/key.asc" "$rendered"
	assert_closed_text "$rendered" || fail "rendered repo file does not set both gpg checks"
	local forced=0
	local opened="$rendered_dir/opened.repo"
	local closed_text
	closed_text=$(cat -- "$rendered")
	printf '%s\n' "${closed_text/repo_gpgcheck=1/repo_gpgcheck=${forced}}" >"$opened"
	if assert_closed_text "$opened"; then
		fail "open repository file was accepted"
	fi
	# DNF 4 reads only gpgcheck for packages: dropping it, or setting it to 0, leaves
	# AlmaLinux 10 hosts without a package signature check.
	printf '%s\n' "${closed_text/$'\n'gpgcheck=1/}" >"$opened"
	if assert_closed_text "$opened"; then
		fail "a repository file without gpgcheck=1 was accepted"
	fi
	printf '%s\n' "${closed_text/$'\n'gpgcheck=1/$'\n'gpgcheck=0}" >"$opened"
	if assert_closed_text "$opened"; then
		fail "a repository file with gpgcheck=0 was accepted"
	fi
	# A later line wins in an INI file, and INI parsers accept spaces around the equals sign:
	# an override after the three closed lines opens the check again.
	local override
	for override in 'gpgcheck = 0' 'gpgcheck=0' 'pkg_gpgcheck=0' 'repo_gpgcheck=0' '  repo_gpgcheck = 0'; do
		printf '%s\n%s\n' "$closed_text" "$override" >"$opened"
		if assert_closed_text "$opened"; then
			fail "a repository file overridden by '${override}' was accepted"
		fi
	done
	# Thousands of overrides must not slip through a closed pipe (pipefail with grep -q).
	{ printf '%s\n' "$closed_text"; seq 1 30000 | sed 's/.*/gpgcheck=0/'; } >"$opened"
	if assert_closed_text "$opened"; then
		fail "a repository file with thousands of gpgcheck=0 lines was accepted"
	fi
	printf 'test-rpm-repository: rendered template keeps both gpg checks\n'

	# The publisher's clean rpm client: DNF5 against the reviewed HTTPS origin
	# (staged or promoted), both gpg checks from the template, the pinned key
	# file, and staging evidence written only after the client passed.
	local https_repo="$rendered_dir/https.repo"
	render_repo_file olivares "Olivares AI" 'https://packages.olivares.ai/stable/rpm/$basearch' \
		"file:///pinned/key.asc" "$https_repo" || fail "the reviewed HTTPS baseurl was refused"
	grep -qx 'baseurl=https://packages.olivares.ai/stable/rpm/$basearch' "$https_repo" ||
		fail "the HTTPS repo file does not keep \$basearch for DNF5"
	assert_closed_text "$https_repo" || fail "the HTTPS repo file does not set both gpg checks"
	local bad_url
	for bad_url in 'http://packages.olivares.ai/stable/rpm/$basearch' 'https://example.org/stable/rpm/$basearch' \
		'https://packages.olivares.ai/stable/rpm/x86_64'; do
		rc=0
		render_repo_file olivares "Olivares AI" "$bad_url" "file:///pinned/key.asc" "$rendered_dir/bad.repo" \
			2>/dev/null || rc=$?
		[[ "$rc" -eq 1 ]] || fail "baseurl ${bad_url} exited ${rc}, want 1"
	done
	local client_bin staged_url
	client_bin=$(scratch_dir)
	cat >"$client_bin/docker" <<'SH'
#!/bin/bash
printf '%s\n' "$@" >>"$STUB_DOCKER_LOG"
previous=""
closed='[{"id":"olivares","pkg_gpgcheck":true,"repo_gpgcheck":true}]'
for arg in "$@"; do
	target=""
	[[ "$previous" == --volume && "$arg" == *:/client-out ]] && target="${arg%:/client-out}/repo-info.json"
	[[ "$previous" == --volume && "$arg" == *:/client-out/repo-info.json ]] && target="${arg%:/client-out/repo-info.json}"
	if [[ -n "$target" && "${STUB_DOCKER_RC:-0}" == 0 && -z "${STUB_NO_REPO_INFO:-}" ]]; then
		if [[ -n "${STUB_REPO_INFO_SYMLINK:-}" ]]; then
			printf '%s\n' "$closed" >"$STUB_REPO_INFO_SYMLINK"
			rm -f -- "$target"
			ln -s "$STUB_REPO_INFO_SYMLINK" "$target"
		else
			printf '%s\n' "${STUB_REPO_INFO:-$closed}" >"$target"
		fi
	fi
	previous="$arg"
done
exit "${STUB_DOCKER_RC:-0}"
SH
	chmod 0755 "$client_bin/docker"
	printf 'pinned key\n' >"$client_bin/key.asc"
	staged_url='https://packages.olivares.ai/staging/run-7-attempt-1/stable/rpm/$basearch'
	rc=0
	(
		export PATH="$client_bin:$PATH" STUB_DOCKER_LOG="$client_bin/https.args"
		bash "$client" --baseurl "$staged_url" --gpgkey "$client_bin/key.asc" --package olivares --version 1.9.0 \
			--evidence-file "$client_bin/rpm.ok" --staging-id run-7-attempt-1
	) >/dev/null 2>"$client_bin/https.err" || rc=$?
	check_rc "the staged HTTPS client" 0 "$rc" "$client_bin/https.err"
	[[ "$(cat "$client_bin/rpm.ok")" == run-7-attempt-1 ]] || fail "staged rpm evidence is not the staging id"
	grep -qx "CLIENT_BASEURL=${staged_url}" "$client_bin/https.args" || fail "the client did not pass the staged baseurl"
	grep -qx "${client_bin}/key.asc:/pinned/repository-key.asc:ro" "$client_bin/https.args" ||
		fail "the client did not mount the pinned key read-only"
	grep -qx 'CLIENT_VERSION=1.9.0' "$client_bin/https.args" || fail "the client did not pin the version"
	rc=0
	(
		export PATH="$client_bin:$PATH" STUB_DOCKER_LOG="$client_bin/failed.args" STUB_DOCKER_RC=1
		bash "$client" --baseurl "$staged_url" --gpgkey "$client_bin/key.asc" --package olivares --version 1.9.0 \
			--evidence-file "$client_bin/failed.ok" --staging-id run-7-attempt-1
	) >/dev/null 2>&1 || rc=$?
	[[ "$rc" -eq 1 && ! -e "$client_bin/failed.ok" ]] || fail "a failed client exited ${rc} or wrote evidence"
	# R3-B1: the effective gpg checks are parsed on the host, from the repo info
	# the container wrote; the container itself runs no python3.
	local info_case info want_rc
	for info_case in open-repo missing-info symlinked-info; do
		info='[{"id":"olivares","pkg_gpgcheck":true,"repo_gpgcheck":false}]'
		want_rc=1
		rc=0
		(
			export PATH="$client_bin:$PATH" STUB_DOCKER_LOG="$client_bin/info.args" STUB_REPO_INFO="$info"
			[[ "$info_case" == missing-info ]] && export STUB_NO_REPO_INFO=1
			# R4-n1: the output replaced by a symlink to a closed JSON elsewhere.
			[[ "$info_case" == symlinked-info ]] && export STUB_REPO_INFO_SYMLINK="$client_bin/decoy-repo-info.json"
			bash "$client" --baseurl "$staged_url" --gpgkey "$client_bin/key.asc" --package olivares --version 1.9.0 \
				--evidence-file "$client_bin/$info_case.ok" --staging-id run-7-attempt-1
		) >/dev/null 2>"$client_bin/$info_case.err" || rc=$?
		[[ "$info_case" == missing-info ]] && want_rc=2
		[[ "$rc" -eq "$want_rc" && ! -e "$client_bin/$info_case.ok" ]] ||
			fail "client with ${info_case} exited ${rc} (want ${want_rc}) or wrote evidence"
	done
	grep -q 'effective repo_gpgcheck is not true' "$client_bin/open-repo.err" || fail "an open repo_gpgcheck was not named"
	grep -q 'repo info is not a regular file' "$client_bin/symlinked-info.err" ||
		fail "a symlinked repo-info.json was not refused as such"
	ln -s "$client_bin/decoy-repo-info.json" "$client_bin/linked-repo-info.json"
	rc=0
	bash "$client" --check-repo-info "$client_bin/linked-repo-info.json" >/dev/null 2>&1 || rc=$?
	[[ "$rc" -eq 1 ]] || fail "check_repo_info on a symlink exited ${rc}, want 1"
	grep -qx /client-out <(grep -A1 -x -- '--out-dir' "$client_bin/https.args") ||
		fail "the client did not give the container its out dir"
	printf 'test-rpm-repository: a symlinked repo-info.json is refused\n'
	container_commands "$0" "$client" "$signer" "$renderer" all >"$client_bin/commands.out" ||
		{ cat "$client_bin/commands.out" >&2; fail "a container runs a command its image does not ship"; }
	local mismatch
	for mismatch in run-8-attempt-1 ''; do
		rc=0
		(
			export PATH="$client_bin:$PATH" STUB_DOCKER_LOG="$client_bin/mismatch.args"
			bash "$client" --baseurl "$staged_url" --gpgkey "$client_bin/key.asc" --package olivares \
				--evidence-file "$client_bin/mismatch-${mismatch:-none}.ok" --staging-id "$mismatch"
		) >/dev/null 2>&1 || rc=$?
		[[ "$rc" -eq 2 ]] || fail "evidence with staging id '${mismatch}' exited ${rc}, want 2"
	done
	rc=0
	(
		export PATH="$client_bin:$PATH" STUB_DOCKER_LOG="$client_bin/local.args"
		bash "$client" --repo "$client_bin" --gpgkey "$client_bin/key.asc" --expect refuse
	) >/dev/null 2>&1 || rc=$?
	if [[ "$rc" -ne 0 ]] || ! grep -qx -- '--network' "$client_bin/local.args" || ! grep -qx none "$client_bin/local.args"; then
		fail "the local-directory client is not network-none"
	fi
	# R4-n1: the client container's only writable mount is its one output file.
	python3 - "$client_bin/https.args" "$client_bin/local.args" <<'PY' || fail "a client container mount other than repo-info.json is writable"
import re
import sys
from pathlib import Path

for name in sys.argv[1:]:
    args = Path(name).read_text(encoding="utf-8").splitlines()
    volumes = [args[i + 1] for i, arg in enumerate(args[:-1]) if arg == "--volume"]
    writable = [v for v in volumes if not v.endswith(":ro")]
    if len(writable) != 1 or not re.fullmatch(r"/.+/repo-info\.json:/client-out/repo-info\.json", writable[0]):
        print(f"{name}: writable mounts {writable}", file=sys.stderr)
        raise SystemExit(1)
PY
	printf 'test-rpm-repository: the client container writes only its repo-info.json\n'
	if grep -qx -- '--network' "$client_bin/https.args"; then
		fail "the HTTPS client passes a network flag it does not need"
	fi
	local run_inside_body
	run_inside_body="$(declare -f run_inside)"
	grep -qF 'dnf5 --refresh install -y --disablerepo='"'"'*'"'"' --enablerepo=olivares "$install_spec"' <<<"$run_inside_body" ||
		fail "offline local --repo client no longer isolates to olivares"
	grep -qF 'dnf5 -y --refresh makecache --setopt=olivares.skip_if_unavailable=False' <<<"$run_inside_body" ||
		fail "online client no longer refreshes olivares exclusively before install"
	grep -qF -- '--from-repo=olivares' <<<"$run_inside_body" ||
		fail "online client no longer binds package selection to --from-repo=olivares"
	grep -qF -- '--installed-from-repo=olivares' <<<"$run_inside_body" ||
		fail "online client no longer verifies the installed package came from olivares"
	printf 'test-rpm-repository: HTTPS rpm client pins its key, binds evidence to the staging id\n'

	check_workflows "$publish_workflow"
	local broken_workflow="$rendered_dir/column-one.yml"
	write_column_one_workflow "$publish_workflow" "$broken_workflow"
	rc=0
	check_workflows "$broken_workflow" >/dev/null 2>"$rendered_dir/column-one.err" || rc=$?
	[[ "$rc" -eq 1 ]] || fail "a workflow with a run line at column 1 exited ${rc}, want 1"
	grep -q 'is not valid YAML' "$rendered_dir/column-one.err" || fail "column-1 workflow refusal was not named"
	printf 'test-rpm-repository: column-1 run line refused\n'

	# A composite action of this repository passes; an external action pinned by tag,
	# a local path that leaves .github/actions, and a local action that does not exist
	# are refused.
	local uses_case uses_value uses_want uses_workflow
	uses_workflow="$rendered_dir/uses-case.yml"
	for uses_case in \
		'./.github/actions/install-cosign|0' \
		'actions/checkout@v4|1' \
		'./.github/actions/../workflows|1' \
		'./.github/actions/no-such-action|1' \
		'./scripts|1'; do
		uses_value=${uses_case%|*}
		uses_want=${uses_case##*|}
		printf 'jobs:\n  one:\n    steps:\n      - uses: %s\n      - run: echo ok\n' "$uses_value" >"$uses_workflow"
		rc=0
		check_workflows "$uses_workflow" >/dev/null 2>"$rendered_dir/uses-case.err" || rc=$?
		[[ "$rc" -eq "$uses_want" ]] || fail "a step that uses ${uses_value} exited ${rc}, want ${uses_want}"
		if [[ "$uses_want" -eq 1 ]]; then
			grep -q 'neither pinned by commit nor in this repository' "$rendered_dir/uses-case.err" ||
				fail "the refusal of ${uses_value} was not named"
		fi
	done
	printf 'test-rpm-repository: local actions pass; unpinned and escaping actions refused\n'

	local stub bin rc
	stub=$(scratch_dir)
	bin=$(scratch_dir)
	ln -s "$(command -v python3)" "$bin/python3"
	rc=0
	PATH="$bin" python3 "$renderer" render --repo "$stub" >/dev/null 2>"$stub/render.err" || rc=$?
	[[ "$rc" -eq 2 ]] || fail "createrepo_c absent exited ${rc}, want 2"
	grep -q 'createrepo_c is absent' "$stub/render.err" || fail "createrepo_c absence was not named"
	printf 'test-rpm-repository: createrepo_c absent exited 2\n'
	rc=0
	PATH="$bin" python3 "$signer" --rpm "$stub/missing.rpm" >/dev/null 2>"$stub/sign.err" || rc=$?
	[[ "$rc" -eq 2 ]] || fail "rpmsign absent exited ${rc}, want 2"
	grep -q 'rpmsign is absent' "$stub/sign.err" || fail "rpmsign absence was not named"
	printf 'test-rpm-repository: rpmsign absent exited 2\n'

	# RPM-02: require_tool resolves a path. The guards must still let the
	# documented command reach that tool.
	local tools keys paths_repo
	tools=$(scratch_dir)
	keys=$(scratch_dir)
	paths_repo=$(scratch_dir)
	write_stub_tools "$tools"
	write_stub_key "$keys"
	write_fixture_rpm "$paths_repo/$FIXTURE_RPM"
	rc=0
	run_with_stubs "$tools" "$keys" python3 "$signer" --rpm "$paths_repo/$FIXTURE_RPM" \
		>/dev/null 2>"$tools/sign.err" || rc=$?
	[[ "$rc" -eq 0 ]] || { cat "$tools/sign.err" >&2; fail "signer with stub tools exited ${rc}, want 0"; }
	stub_called "$tools/calls.jsonl" rpmsign --addsign --key-id "$STUB_FINGERPRINT" ||
		fail "the signer did not reach rpmsign --addsign --key-id"
	printf 'test-rpm-repository: signer reached rpmsign by its resolved path\n'

	# RPM-02b: the signature query asks only the tags this rpm answers. The pinned tools
	# image (rpm 6.0.1) knows the OPENPGP tag; Debian 13's rpm 4.20.1, where the
	# qualification delivery is made, rejects it as unknown, the whole query yields
	# nothing, and a signed header read as unsigned. Each generation must sign
	# and verify with its own tag set.
	local generation
	for generation in without-openpgp openpgp-only-signature; do
		case "$generation" in
		without-openpgp) export STUB_RPM_OPENPGP=0 STUB_RPM_SIGNATURE=RSAHEADER ;;
		openpgp-only-signature) export STUB_RPM_OPENPGP=1 STUB_RPM_SIGNATURE=OPENPGP ;;
		esac
		rc=0
		run_with_stubs "$tools" "$keys" python3 "$signer" --rpm "$paths_repo/$FIXTURE_RPM" \
			>/dev/null 2>"$tools/rpm-generation-$generation.err" || rc=$?
		[[ "$rc" -eq 0 ]] || {
			cat "$tools/rpm-generation-$generation.err" >&2
			fail "the signer refused a signed rpm of the ${generation} generation (exit ${rc})"
		}
	done
	unset STUB_RPM_OPENPGP STUB_RPM_SIGNATURE
	stub_called "$tools/calls.jsonl" rpm --querytags ||
		fail "the signer never asked the rpm which signature tags it answers"
	printf 'test-rpm-repository: signer asked rpm --querytags and signed in both rpm generations\n'

	# RPM-02c: the probe's own failure edges. An rpm whose --querytags fails leaves the
	# tag set UNKNOWN: the signer must say it could not check (2), never guess. An rpm that
	# answers no signature tag at all builds an empty query, and a real rpm prints nothing
	# for it: the signer must refuse the header it cannot see (1), never accept it.
	rc=0
	STUB_RPM_QUERYTAGS_FAIL=1 run_with_stubs "$tools" "$keys" python3 "$signer" --rpm "$paths_repo/$FIXTURE_RPM" \
		>/dev/null 2>"$tools/rpm-querytags-fail.err" || rc=$?
	[[ "$rc" -eq 2 ]] || fail "a failing rpm --querytags exited ${rc}, want 2"
	grep -q 'rpm --querytags failed' "$tools/rpm-querytags-fail.err" ||
		fail "a failing rpm --querytags was not named"
	rc=0
	STUB_RPM_OPENPGP=0 STUB_RPM_QUERYTAGS_EMPTY=1 run_with_stubs "$tools" "$keys" \
		python3 "$signer" --rpm "$paths_repo/$FIXTURE_RPM" >/dev/null 2>"$tools/rpm-tags-empty.err" || rc=$?
	[[ "$rc" -eq 1 ]] || fail "an rpm that answers no signature tag exited ${rc}, want 1"
	grep -q 'no OpenPGP signature' "$tools/rpm-tags-empty.err" ||
		fail "an unseen signature header was not refused as unsigned"
	printf 'test-rpm-repository: querytags failure and an empty tag list refuse rather than guess\n'
	rc=0
	run_with_stubs "$tools" "$keys" python3 "$renderer" render --repo "$paths_repo" \
		>/dev/null 2>"$tools/render.err" || rc=$?
	[[ "$rc" -eq 0 ]] || { cat "$tools/render.err" >&2; fail "renderer with stub tools exited ${rc}, want 0"; }
	stub_called "$tools/calls.jsonl" createrepo_c --checksum sha256 --general-compress-type gz "$paths_repo" ||
		fail "the renderer did not reach createrepo_c with the documented argv"
	printf 'test-rpm-repository: renderer reached createrepo_c by its resolved path\n'

	# RPM-03: the release fetch follows the redirect over HTTPS only and refuses
	# a zero-byte asset before the checksum step.
	local curl_bin fetched
	curl_bin=$(scratch_dir)
	fetched=$(scratch_dir)
	write_stub_curl "$curl_bin"
	local release_case release_version release_tag
	for release_case in 1.9.0:1.9.0 1.10.1:1.10.1 1.11.0:1.11.0; do
		release_version="${release_case%%:*}"
		release_tag="${release_case#*:}"
		: >"$curl_bin/calls.jsonl"
		rc=0
		(
			export STUB_LOG="$curl_bin/calls.jsonl" PATH="$curl_bin:$PATH"
			fetch_release "$release_version" "$fetched/ok-$release_version"
		) >/dev/null 2>"$fetched/ok.err" || rc=$?
		[[ "$rc" -eq 0 ]] || { cat "$fetched/ok.err" >&2; fail "release fetch exited ${rc}, want 0"; }
		python3 - "$curl_bin/calls.jsonl" "$release_tag" "$release_version" <<'PY' || fail "a release GET is not redirect-following, HTTPS-only and failing on HTTP errors"
import json
import sys
from pathlib import Path

calls = [json.loads(line) for line in Path(sys.argv[1]).read_text(encoding="utf-8").splitlines()]
if len(calls) != 2:
    raise SystemExit(1)
for call in calls:
    pairs = list(zip(call, call[1:]))
    if "--location" not in call or "--fail" not in call:
        raise SystemExit(1)
    if ("--proto", "=https") not in pairs or ("--proto-redir", "=https") not in pairs:
        raise SystemExit(1)
    asset = f"olivares_{sys.argv[3]}_linux_amd64.rpm" if not call[-1].endswith("/checksums.txt") else "checksums.txt"
    if call[-1] != f"https://github.com/olivaresai/olivares/releases/download/{sys.argv[2]}/{asset}":
        raise SystemExit(f"wrong release URL: {call[-1]}")
PY
	done
	local fetch_case
	for fetch_case in empty empty-rpm mismatch; do
		rc=0
		(
			export STUB_CURL_MODE="$fetch_case" STUB_LOG="$curl_bin/calls.jsonl" PATH="$curl_bin:$PATH"
			fetch_release 1.9.0 "$fetched/$fetch_case"
		) >/dev/null 2>"$fetched/$fetch_case.err" || rc=$?
		[[ "$rc" -eq 1 ]] || fail "release fetch ${fetch_case} exited ${rc}, want 1"
	done
	grep -q 'is zero bytes' "$fetched/empty.err" || fail "a zero-byte release asset was not named"
	grep -q 'is zero bytes: olivares_1.9.0_linux_amd64.rpm' "$fetched/empty-rpm.err" ||
		fail "a zero-byte rpm with a matching sha256 was not refused as zero bytes"
	grep -q 'does not match published checksums.txt' "$fetched/mismatch.err" || fail "checksum mismatch was not named"
	local bad_release
	for bad_release in 0.9.1 26.10.2 1.11.1.2 v1.0 1.0.0-rc.1; do
		: >"$curl_bin/calls.jsonl"
		rc=0
		(
			export STUB_LOG="$curl_bin/calls.jsonl" PATH="$curl_bin:$PATH"
			fetch_release "$bad_release" "$fetched/bad-version"
		) >/dev/null 2>&1 || rc=$?
		[[ "$rc" -eq 2 ]] || fail "release version $bad_release exited ${rc}, want 2"
		[[ ! -s "$curl_bin/calls.jsonl" ]] || fail "invalid release $bad_release reached curl"
	done
	printf 'test-rpm-repository: release fetch follows HTTPS redirects and refuses zero bytes\n'

	expect_verify good 0
	expect_verify wrong-hash 1
	expect_verify unnamed 1
	expect_verify symlink-dir 1 'symlink under repodata is refused: repodata/alias'
	expect_verify symlink-file 1 'symlink under repodata is refused: repodata/linked.xml.gz'
	local open_case
	for open_case in open-gz-good open-bz2-good open-xz-good; do
		expect_verify "$open_case" 0
	done
	for open_case in open-gz-wrong-hash open-bz2-wrong-hash open-xz-wrong-hash; do
		expect_verify "$open_case" 1 'open checksum does not match'
	done
	for open_case in open-gz-garbage-size open-xz-garbage-size; do
		expect_verify "$open_case" 1 'open size is not a decimal byte count'
	done
	expect_verify open-gz-wrong-size 1 'open size does not match'
	expect_verify open-zst-good 1 'supplied for an unsupported compression'
	expect_verify bad-asc 1
	expect_verify missing-asc 1

	# RPM-04: two independent trust-anchor negatives in the Fedora run, and the
	# verifier's half of the foreign repomd case here with real OpenPGP keys.
	local listed
	listed=$(printf '%s\n' "${QUALIFY_CASES[@]}")
	grep -qx $'foreign-key-rpm\trefused' <<<"$listed" || fail "the Fedora cases omit foreign-key-rpm"
	grep -qx $'foreign-key-repomd\trefused' <<<"$listed" || fail "the Fedora cases omit foreign-key-repomd"
	grep -q 'with_foreign_key python3 "$signer"' <<<"$(declare -f inside_qualify)" ||
		fail "foreign-key-rpm does not sign with the foreign key"
	grep -q 'with_foreign_key python3 "$renderer" render' <<<"$(declare -f inside_qualify)" ||
		fail "foreign-key-repomd does not sign repomd with the foreign key"
	grep -q '/foreign-keys:ro' <<<"$(declare -f qualify)" || fail "the foreign key is not mounted read-only"
	command -v gpg >/dev/null 2>&1 || blind "gpg is absent"
	local anchors approved_fpr foreign_fpr
	anchors=$(key_scratch_dir)
	KEY_ANCHORS="$anchors"
	approved_fpr=$(make_test_key "$anchors/approved")
	foreign_fpr=$(make_test_key "$anchors/foreign")
	[[ "$approved_fpr" != "$foreign_fpr" ]] || fail "two disposable keys share a fingerprint"
	write_fixture "$anchors/repo" good
	sign_with_test_key "$anchors/approved" "$approved_fpr" "$anchors/repo/repodata/repomd.xml" \
		"$anchors/repo/repodata/repomd.xml.asc" || blind "approved key could not sign"
	rc=0
	python3 "$renderer" verify --repo "$anchors/repo" --public-key "$anchors/approved/openpgp-public.asc" \
		>/dev/null 2>"$anchors/approved.err" || rc=$?
	check_rc "approved-key repomd verify" 0 "$rc" "$anchors/approved.err"
	# RPM-r2-m1: a verifier that could not look (exit 2) keeps the self-test at 2.
	rc=0
	(
		export STUB_GPG_IMPORT_FAIL=1
		inner=0
		run_with_stubs "$tools" "$keys" python3 "$renderer" verify --repo "$anchors/repo" \
			--public-key "$anchors/approved/openpgp-public.asc" >/dev/null 2>"$anchors/blind.err" || inner=$?
		check_rc "stub key import" 0 "$inner" "$anchors/blind.err"
	) 2>/dev/null || rc=$?
	[[ "$rc" -eq 2 ]] || fail "a verifier that could not import its key made the self-test exit ${rc}, want 2"
	sign_with_test_key "$anchors/foreign" "$foreign_fpr" "$anchors/repo/repodata/repomd.xml" \
		"$anchors/repo/repodata/repomd.xml.asc" || blind "foreign key could not sign"
	rc=0
	python3 "$renderer" verify --repo "$anchors/repo" --public-key "$anchors/approved/openpgp-public.asc" \
		>/dev/null 2>"$anchors/foreign.err" || rc=$?
	check_rc "foreign-key repomd with the approved key" 1 "$rc" "$anchors/foreign.err"
	printf 'test-rpm-repository: foreign-key repomd refused with the approved key\n'

	# The signer's own invariant: rpmsign may change only the signature header.
	local tampered_rpm
	tampered_rpm=$(scratch_dir)
	write_fixture_rpm "$tampered_rpm/$FIXTURE_RPM"
	rc=0
	STUB_RPMSIGN_TAMPER=1 run_with_stubs "$tools" "$keys" python3 "$signer" \
		--rpm "$tampered_rpm/$FIXTURE_RPM" >/dev/null 2>"$tampered_rpm/sign.err" || rc=$?
	check_rc "rpmsign that changes the payload" 1 "$rc" "$tampered_rpm/sign.err"
	grep -q 'outside its signature header' "$tampered_rpm/sign.err" || fail "the payload change was not named"
	printf 'test-rpm-repository: a payload changed by rpmsign is refused\n'

	# The signed file keeps the lead it came with. rpmsign may write the lead anew and
	# nothing rpm verifies covers it; the channel inspector holds a published rpm to the
	# lead of the release asset it was signed from.
	local relead_rpm
	relead_rpm=$(scratch_dir)
	write_fixture_rpm "$relead_rpm/$FIXTURE_RPM"
	head -c 96 "$relead_rpm/$FIXTURE_RPM" >"$relead_rpm/lead.before"
	rc=0
	STUB_RPMSIGN_STAMP=another-lead run_with_stubs "$tools" "$keys" python3 "$signer" \
		--rpm "$relead_rpm/$FIXTURE_RPM" >/dev/null 2>"$relead_rpm/sign.err" || rc=$?
	check_rc "rpmsign that rewrites the lead" 0 "$rc" "$relead_rpm/sign.err"
	head -c 96 "$relead_rpm/$FIXTURE_RPM" | cmp -s - "$relead_rpm/lead.before" ||
		fail "the signed rpm lost the lead it came with"
	printf 'test-rpm-repository: a lead rewritten by rpmsign is put back\n'

	# The production key has a passphrase and rpmsign takes none: the signer
	# seeds gpg-agent from the passphrase file. With real gpg and a locked
	# disposable key, the right file signs; a wrong or absent one could not (2).
	local locked lockedbin locked_fpr
	locked="$anchors/locked"
	lockedbin=$(scratch_dir)
	mkdir -m 0700 "$locked" "$locked/gnupg" "$locked-descriptor"
	printf 'correct horse battery\n' >"$locked/passphrase"
	printf 'wrong horse battery\n' >"$locked/wrong-passphrase"
	chmod 0600 "$locked/passphrase" "$locked/wrong-passphrase"
	gpg --homedir "$locked/gnupg" --batch --pinentry-mode loopback --passphrase-file "$locked/passphrase" \
		--quick-generate-key 'Olivares rpm S3 locked TEST ONLY <locked@invalid.olivares.ai>' rsa2048 sign 0 \
		>/dev/null 2>&1 || blind "gpg could not make the locked test key"
	locked_fpr=$(gpg --homedir "$locked/gnupg" --batch --with-colons --list-secret-keys | awk -F: '$1=="fpr"{print $10; exit}')
	gpg --homedir "$locked/gnupg" --batch --pinentry-mode loopback --passphrase-file "$locked/passphrase" \
		--armor --export-secret-keys "$locked_fpr" >"$locked/openpgp-secret.asc" 2>/dev/null ||
		blind "gpg could not export the locked test key"
	chmod 0600 "$locked/openpgp-secret.asc"
	(STUB_FINGERPRINT="$locked_fpr" write_stub_key "$locked-descriptor")
	local tool_name
	for tool_name in rpmsign rpm rpmkeys; do
		ln -s "$tools/stub-tool" "$lockedbin/$tool_name"
	done
	ln -s "$(command -v gpg)" "$lockedbin/gpg"
	ln -s "$(command -v gpgconf)" "$lockedbin/gpgconf"
	ln -s "$(command -v python3)" "$lockedbin/python3"
	local locked_case want reason
	for locked_case in passphrase wrong-passphrase none; do
		write_fixture_rpm "$locked/$FIXTURE_RPM"
		want=2
		reason='cannot sign unattended'
		[[ "$locked_case" == passphrase ]] && want=0
		rc=0
		(
			export STUB_LOG="$tools/calls.jsonl" PATH="$lockedbin" OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
				OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$locked-descriptor/descriptor.json" \
				OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$locked/openpgp-secret.asc"
			[[ "$locked_case" == none ]] || export OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE="$locked/$locked_case"
			python3 "$signer" --rpm "$locked/$FIXTURE_RPM"
		) >/dev/null 2>"$locked/$locked_case.err" || rc=$?
		[[ "$rc" -eq "$want" ]] || { cat "$locked/$locked_case.err" >&2; fail "locked key with ${locked_case} exited ${rc}, want ${want}"; }
		[[ "$want" -eq 0 ]] || grep -q "$reason" "$locked/$locked_case.err" || fail "locked key with ${locked_case} did not name: ${reason}"
	done
	printf 'test-rpm-repository: a locked key signs only with its passphrase file\n'

	# delivery.json: the producer side of each refusal the appliance consumer
	# makes (fingerprint, repomd and package digests, missing repomd.xml.asc,
	# a package set other than exactly olivares and olivares-appliance-base).
	local delivery good
	delivery=$(scratch_dir)
	good="$delivery/appliance"
	mkdir -p "$good"
	printf 'stub olivares\n' >"$good/$FIXTURE_RPM"
	printf 'stub appliance base\n' >"$good/olivares-appliance-base-1.9.0-1.noarch.rpm"
	local appliance=(--expect-package olivares --expect-package olivares-appliance-base)
	rc=0
	run_with_stubs "$tools" "$keys" python3 "$renderer" render --repo "$good" "${appliance[@]}" \
		>/dev/null 2>"$delivery/render.err" || rc=$?
	[[ "$rc" -eq 0 ]] || { cat "$delivery/render.err" >&2; fail "appliance render exited ${rc}, want 0"; }
	python3 - "$good/delivery.json" "$STUB_FINGERPRINT" <<'PY' || fail "delivery.json does not have the v1 shape"
import json
import sys

document = json.load(open(sys.argv[1], encoding="utf-8"))
want_packages = [
    # release
    ["olivares", "olivares-1.0.7-1.x86_64", "x86_64", "olivares-1.0.7-1.x86_64.rpm"],
    # /release
    ["olivares-appliance-base", "olivares-appliance-base-1.9.0-1.noarch", "noarch",
     "olivares-appliance-base-1.9.0-1.noarch.rpm"],
]
ok = (
    list(document) == ["schema", "key_fingerprint", "repomd_sha256", "repomd_asc_sha256", "packages"]
    and document["schema"] == "olivares.ai/rpm-delivery/v1"
    and document["key_fingerprint"] == sys.argv[2]
    and [[p["name"], p["nevra"], p["arch"], p["file"]] for p in document["packages"]] == want_packages
    and all(len(p["sha256"]) == 64 for p in document["packages"])
)
raise SystemExit(0 if ok else 1)
PY
	grep -q '  delivery.json$' "$good/checksums.txt" || fail "checksums.txt does not list delivery.json"
	expect_delivery good 0 '' "$good" "$delivery/good" "${appliance[@]}"
	expect_delivery wrong-package-digest 1 'does not match the tree' "$good" "$delivery/wpd" "${appliance[@]}"
	expect_delivery wrong-repomd-digest 1 'repomd_sha256 does not match' "$good" "$delivery/wrd" "${appliance[@]}"
	expect_delivery wrong-asc-digest 1 'repomd_asc_sha256 does not match' "$good" "$delivery/wad" "${appliance[@]}"
	expect_delivery wrong-fingerprint 1 'key_fingerprint is not' "$good" "$delivery/wfp" "${appliance[@]}"
	expect_delivery missing-asc 1 'repomd.xml.asc is missing' "$good" "$delivery/mas" "${appliance[@]}"
	expect_delivery dropped-package 1 'package set does not match' "$good" "$delivery/drp" "${appliance[@]}"
	expect_delivery extra-rpm 1 'rpm in the tree is not named' "$good" "$delivery/xrp" "${appliance[@]}"
	expect_delivery tampered-rpm 1 'does not match its primary checksum' "$good" "$delivery/trp" "${appliance[@]}"
	expect_delivery one-expected 1 'package set is not exactly' "$good" "$delivery/one" --expect-package olivares
	local solo="$delivery/solo"
	mkdir -p "$solo"
	printf 'stub olivares\n' >"$solo/$FIXTURE_RPM"
	rc=0
	run_with_stubs "$tools" "$keys" python3 "$renderer" render --repo "$solo" "${appliance[@]}" \
		>/dev/null 2>"$delivery/solo.err" || rc=$?
	[[ "$rc" -eq 1 && ! -e "$solo/delivery.json" ]] || fail "render of one package for the appliance set exited ${rc}"
	grep -q 'package set is not exactly' "$delivery/solo.err" || fail "the appliance package set refusal was not named"
	local other="$delivery/other-signer"
	mkdir -p "$other"
	printf 'stub olivares\n' >"$other/$FIXTURE_RPM"
	rc=0
	STUB_GPG_SIGN_AS="$(printf 'F%.0s' {1..40})" run_with_stubs "$tools" "$keys" \
		python3 "$renderer" render --repo "$other" >/dev/null 2>"$delivery/other.err" || rc=$?
	[[ "$rc" -eq 1 && ! -e "$other/delivery.json" ]] || fail "a repomd signed by another key exited ${rc} at render"
	grep -q 'not the descriptor key' "$delivery/other.err" || fail "the signer fingerprint refusal was not named"
	printf 'test-rpm-repository: render refuses the wrong package set and a repomd by another key\n'

	# The same manifest with real OpenPGP: the approved disposable key signs
	# repomd, and verify-delivery binds key_fingerprint to the signature.
	local realbin real="$delivery/real"
	realbin=$(scratch_dir)
	ln -s "$tools/stub-tool" "$realbin/createrepo_c"
	ln -s "$(command -v gpg)" "$realbin/gpg"
	ln -s "$(command -v python3)" "$realbin/python3"
	mkdir -p "$real"
	printf 'stub olivares\n' >"$real/$FIXTURE_RPM"
	printf 'stub appliance base\n' >"$real/olivares-appliance-base-1.9.0-1.noarch.rpm"
	rc=0
	STUB_LOG="$tools/calls.jsonl" PATH="$realbin" OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
		OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$anchors/approved/descriptor.json" \
		OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$anchors/approved/openpgp-secret.asc" \
		python3 "$renderer" render --repo "$real" "${appliance[@]}" >/dev/null 2>"$delivery/real.err" || rc=$?
	check_rc "real-key appliance render" 0 "$rc" "$delivery/real.err"
	rc=0
	python3 "$renderer" verify-delivery --repo "$real" --fingerprint "$approved_fpr" \
		--public-key "$anchors/approved/openpgp-public.asc" "${appliance[@]}" >/dev/null 2>"$delivery/real-ok.err" || rc=$?
	check_rc "real-key delivery with the approved key" 0 "$rc" "$delivery/real-ok.err"
	rc=0
	python3 "$renderer" verify-delivery --repo "$real" \
		--public-key "$anchors/foreign/openpgp-public.asc" >/dev/null 2>"$delivery/real-foreign.err" || rc=$?
	check_rc "real-key delivery with a foreign public key" 1 "$rc" "$delivery/real-foreign.err"
	python3 - "$real/delivery.json" "$foreign_fpr" <<'PY'
import json
import sys
from pathlib import Path

path = Path(sys.argv[1])
document = json.loads(path.read_text(encoding="utf-8"))
document["key_fingerprint"] = sys.argv[2]
path.write_text(json.dumps(document, indent=2) + "\n", encoding="utf-8")
PY
	rc=0
	python3 "$renderer" verify-delivery --repo "$real" \
		--public-key "$anchors/approved/openpgp-public.asc" >/dev/null 2>"$delivery/real-fpr.err" || rc=$?
	check_rc "delivery naming the foreign fingerprint over an approved signature" 1 "$rc" "$delivery/real-fpr.err"
	grep -q 'not delivery.json key_fingerprint' "$delivery/real-fpr.err" || fail "the fingerprint mismatch was not named"
	printf 'test-rpm-repository: delivery.json binds its fingerprint to a real repomd signature\n'

	# The publisher hands S3 the tracked production descriptor with no test
	# latch. Both S3 key-policy checks must accept it without the latch, refuse
	# it with OLIVARES_PACKAGE_REPO_TEST_ONLY=1, and accept a test descriptor
	# only with the latch.
	local production="$root/packaging/repositories/production-key-descriptor.json"
	[[ -f "$production" ]] || blind "the tracked production descriptor is absent"
	python3 - "$signer" "$renderer" "$production" "$keys/descriptor.json" <<'PY' || fail "a key-policy case differs"
import contextlib
import importlib.util
import io
import os
import sys

sys.dont_write_bytecode = True


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    loaded = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(loaded)
    return loaded


signer = module("signer", sys.argv[1])
renderer = module("renderer", sys.argv[2])
production, test = sys.argv[3], sys.argv[4]
cases = [(production, None, 0), (production, "1", 1), (test, None, 1), (test, "1", 0)]
for path, latch, want in cases:
    for label, check in (("signer", signer.load_descriptor), ("renderer", renderer.load_fingerprint)):
        os.environ["OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE"] = path
        os.environ.pop("OLIVARES_PACKAGE_REPO_TEST_ONLY", None)
        if latch is not None:
            os.environ["OLIVARES_PACKAGE_REPO_TEST_ONLY"] = latch
        code = 0
        with contextlib.redirect_stderr(io.StringIO()):
            try:
                check()
            except SystemExit as exit_:
                code = exit_.code
        if code != want:
            print(f"key policy {label} {os.path.basename(path)} latch={latch}: exit {code}, want {want}", file=sys.stderr)
            raise SystemExit(1)
PY
	printf 'test-rpm-repository: key policy accepts production only without the latch, test only with it\n'

	# The publisher path: release checksums, then the inside publish step on
	# fixture rpms with stub Fedora tools and the approved real key.
	local publish_dir
	publish_dir=$(scratch_dir)
	mkdir -p "$publish_dir/assets"
	write_fixture_rpm "$publish_dir/assets/olivares_1.9.0_linux_amd64.rpm"
	write_fixture_rpm "$publish_dir/assets/olivares_1.9.0_linux_arm64.rpm"
	write_fixture_rpm "$publish_dir/assets/olivares-documents_1.9.0_linux_amd64.rpm"
	write_fixture_rpm "$publish_dir/assets/olivares-documents_1.9.0_linux_arm64.rpm"
	write_fixture_rpm "$publish_dir/assets/olivares-selinux_1.9.0_linux_noarch.rpm"
	write_fixture_rpm "$publish_dir/assets/olivares-appliance-base_1.9.0_linux_amd64.rpm"
	write_fixture_rpm "$publish_dir/assets/olivares-appliance-selinux_1.9.0_linux_noarch.rpm"
	(cd "$publish_dir/assets" && sha256sum olivares_1.9.0_linux_amd64.rpm olivares_1.9.0_linux_arm64.rpm \
		olivares-documents_1.9.0_linux_amd64.rpm olivares-documents_1.9.0_linux_arm64.rpm \
		olivares-selinux_1.9.0_linux_noarch.rpm olivares-appliance-base_1.9.0_linux_amd64.rpm \
		olivares-appliance-selinux_1.9.0_linux_noarch.rpm >checksums.txt)
	check_release_sha256 "$publish_dir/assets/checksums.txt" "$publish_dir/assets/olivares_1.9.0_linux_amd64.rpm" \
		olivares_1.9.0_linux_amd64.rpm || fail "an authenticated release rpm was refused"
	cp "$publish_dir/assets/olivares_1.9.0_linux_amd64.rpm" "$publish_dir/changed.rpm"
	printf 'x' >>"$publish_dir/changed.rpm"
	rc=0
	check_release_sha256 "$publish_dir/assets/checksums.txt" "$publish_dir/changed.rpm" \
		olivares_1.9.0_linux_amd64.rpm 2>/dev/null || rc=$?
	[[ "$rc" -eq 1 ]] || fail "a release rpm that differs from checksums.txt exited ${rc}, want 1"
	: >"$publish_dir/empty.rpm"
	rc=0
	check_release_sha256 "$publish_dir/assets/checksums.txt" "$publish_dir/empty.rpm" \
		olivares_1.9.0_linux_amd64.rpm 2>/dev/null || rc=$?
	[[ "$rc" -eq 1 ]] || fail "a zero-byte release rpm exited ${rc}, want 1"
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --assets "$publish_dir/assets" --version 1.9.0 --key-dir "$anchors/approved" \
			--out "$publish_dir/tree"
	) >/dev/null 2>"$publish_dir/tree.err" || rc=$?
	check_rc "the fixture publish tree" 0 "$rc" "$publish_dir/tree.err"
	local channel arch_dir
	for channel in stable security; do
		for arch_dir in x86_64 aarch64; do
			[[ -s "$publish_dir/tree/$channel/rpm/$arch_dir/delivery.json" &&
				-s "$publish_dir/tree/$channel/rpm/$arch_dir/repodata/repomd.xml.asc" ]] ||
				fail "the publish tree lacks ${channel}/rpm/${arch_dir} delivery.json or repomd.xml.asc"
			# x86_64 serves all four RPMs (product, appliance base, both policy modules); aarch64 serves olivares + olivares-selinux.
			python3 - "$publish_dir/tree/$channel/rpm/$arch_dir/delivery.json" "$arch_dir" <<'PY' ||
import json
import sys

packages = json.load(open(sys.argv[1], encoding="utf-8"))["packages"]
got = [(item["name"], item["arch"], item["file"]) for item in packages]
if sys.argv[2] == "x86_64":
    want = [
        ("olivares", "x86_64", "olivares_1.9.0_linux_amd64.rpm"),
        ("olivares-appliance-base", "x86_64", "olivares-appliance-base_1.9.0_linux_amd64.rpm"),
        ("olivares-appliance-selinux", "noarch", "olivares-appliance-selinux_1.9.0_linux_noarch.rpm"),
        ("olivares-documents", "x86_64", "olivares-documents_1.9.0_linux_amd64.rpm"),
        ("olivares-selinux", "noarch", "olivares-selinux_1.9.0_linux_noarch.rpm"),
    ]
else:
    want = [
        ("olivares", "aarch64", "olivares_1.9.0_linux_arm64.rpm"),
        ("olivares-documents", "aarch64", "olivares-documents_1.9.0_linux_arm64.rpm"),
        ("olivares-selinux", "noarch", "olivares-selinux_1.9.0_linux_noarch.rpm"),
    ]
if got != want:
    print(f"{got} != {want}", file=sys.stderr)
    raise SystemExit(1)
PY
				fail "the ${channel}/rpm/${arch_dir} delivery.json package set is not exact"
		done
	done
	# Red cases for SRV-D8:
	# (a) olivares-selinux alone without olivares-appliance-selinux is refused before anything is signed.
	local no_app_policy
	no_app_policy=$(scratch_dir)
	cp "$publish_dir/assets/olivares_1.9.0_linux_amd64.rpm" "$publish_dir/assets/olivares_1.9.0_linux_arm64.rpm" \
		"$publish_dir/assets/olivares-selinux_1.9.0_linux_noarch.rpm" "$publish_dir/assets/olivares-appliance-base_1.9.0_linux_amd64.rpm" \
		"$no_app_policy/"
	(cd "$no_app_policy" && sha256sum ./*.rpm >checksums.txt)
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --assets "$no_app_policy" --version 1.9.0 --key-dir "$anchors/approved" \
			--out "$publish_dir/no-app-policy-tree"
	) >/dev/null 2>"$publish_dir/no-app-policy.err" || rc=$?
	[[ "$rc" -ne 0 && ! -e "$publish_dir/no-app-policy-tree/stable" ]] ||
		fail "a release with olivares-selinux alone published an rpm tree (exit ${rc})"
	grep -q 'appliance policy rpm is absent' "$publish_dir/no-app-policy.err" ||
		fail "olivares-selinux alone was refused for another reason: $(cat "$publish_dir/no-app-policy.err")"
	rm -rf -- "$no_app_policy"

	# (b) EVR mismatch between olivares-selinux and olivares-appliance-selinux is refused.
	local evr_drift
	evr_drift=$(scratch_dir)
	python3 "$root/scripts/package_repository_test_fixtures.py" --out "$evr_drift/assets" --variant stable \
		--version 1.9.0 --policy-release 53.el10 --appliance-policy-release 52.el10 >/dev/null
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --assets "$evr_drift/assets" --version 1.9.0 --key-dir "$anchors/approved" \
			--out "$evr_drift/tree"
	) >/dev/null 2>"$evr_drift/evr.err" || rc=$?
	[[ "$rc" -eq 1 ]] || fail "policy EVR drift exited ${rc}, want 1"
	grep -qi "EVR\|differs" "$evr_drift/evr.err" || fail "policy EVR drift did not state its cause: $(cat "$evr_drift/evr.err")"
	rm -rf -- "$evr_drift"

	# (c) olivares-logos or any package providing/obsoleting/conflicting distro logos is refused in --shared-repo.
	local logos_repo
	logos_repo=$(scratch_dir)
	python3 "$root/scripts/package_repository_test_fixtures.py" --out "$logos_repo/assets" --variant stable \
		--version 1.9.0 --with-logos >/dev/null
	mkdir -p "$logos_repo/repo"
	cp "$logos_repo/assets/olivares_1.9.0_linux_amd64.rpm" \
		"$logos_repo/assets/olivares-selinux_1.9.0_linux_noarch.rpm" \
		"$logos_repo/assets/olivares-appliance-base_1.9.0_linux_amd64.rpm" \
		"$logos_repo/assets/olivares-appliance-selinux_1.9.0_linux_noarch.rpm" \
		"$logos_repo/assets/olivares-logos_1.9.0_linux_noarch.rpm" "$logos_repo/repo/"
	rc=0
	run_with_stubs "$tools" "$keys" python3 "$renderer" render --repo "$logos_repo/repo" --shared-repo \
		>/dev/null 2>"$logos_repo/logos.err" || rc=$?
	[[ "$rc" -eq 1 ]] || fail "shared repo with olivares-logos exited ${rc}, want 1"
	grep -qi "olivares-logos\|forbidden" "$logos_repo/logos.err" || fail "logos refusal did not state cause: $(cat "$logos_repo/logos.err")"
	rm -rf -- "$logos_repo"
	printf 'test-rpm-repository: SRV-D8 shared-repo gates refuse solo policy, EVR drift, and distro-logos\n'

	# The release before this one stays beside it: only its olivares and olivares-documents, only when named, only older.
	local keeps_repo keep_case keep_flags keep_want keep_reason
	keeps_repo=$(scratch_dir)
	for keep_case in 1.8.0 1.9.0; do
		python3 "$root/scripts/package_repository_test_fixtures.py" --out "$keeps_repo/$keep_case" --variant stable \
			--version "$keep_case" --policy-version "$keep_case" >/dev/null
	done
	while IFS='|' read -r keep_case keep_flags keep_want keep_reason; do
		rm -rf -- "$keeps_repo/repo"
		mkdir "$keeps_repo/repo"
		cp "$keeps_repo/1.9.0"/*_1.9.0_linux_{amd64,noarch}.rpm "$keeps_repo/1.8.0/olivares_1.8.0_linux_amd64.rpm" "$keeps_repo/repo/"
		[[ "$keep_case" != policy ]] || cp "$keeps_repo/1.8.0/olivares-selinux_1.8.0_linux_noarch.rpm" "$keeps_repo/repo/"
		rc=0
		# shellcheck disable=SC2086  # the options of the case
		run_with_stubs "$tools" "$keys" python3 "$renderer" render --repo "$keeps_repo/repo" --shared-repo $keep_flags \
			>/dev/null 2>"$keeps_repo/$keep_case.err" || rc=$?
		check_rc "a repository that keeps the previous release (${keep_case})" "$keep_want" "$rc" "$keeps_repo/$keep_case.err"
		[[ -z "$keep_reason" ]] || grep -qF -- "$keep_reason" "$keeps_repo/$keep_case.err" ||
			fail "the previous release (${keep_case}) was refused for another reason: $(cat "$keeps_repo/$keep_case.err")"
	done <<'CASES'
kept|--previous-rpm olivares_1.8.0_linux_amd64.rpm|0|
unnamed||1|primary metadata must name each package exactly once
absent|--previous-rpm olivares_1.8.0_linux_amd64.rpm --previous-rpm olivares_1.7.0_linux_amd64.rpm|1|is not in the repository
newer|--previous-rpm olivares_1.9.0_linux_amd64.rpm|1|is not older than the current one
policy|--previous-rpm olivares_1.8.0_linux_amd64.rpm --previous-rpm olivares-selinux_1.8.0_linux_noarch.rpm|1|must not keep olivares-selinux
CASES
	rm -rf -- "$keeps_repo"
	printf 'test-rpm-repository: the previous release stays beside the current one only as an older olivares or olivares-documents\n'

	# Community-only release inventory (when Server release is absent or draft):
	# (a) allowed when olivares-selinux EVR <= Server 1.0.0 baseline (0:1.0.0-52.el10);
	# (b) refused when olivares-selinux EVR advances past 0:1.0.0-52.el10 (would break dnf best=True);
	# (c) Run 2 with --existing-rpm-dir reuses Run 1's signed Community RPMs byte-for-byte without
	#     re-signing them and signs only the newly added Server RPMs;
	# (d) tampered existing RPM payload in --existing-rpm-dir is refused;
	# (e) the paired shape serves a bumped policy with olivares-appliance-selinux of its EVR, in x86_64 only, without a base.
	local comm_dir
	comm_dir=$(scratch_dir)
	python3 "$root/scripts/package_repository_test_fixtures.py" --out "$comm_dir/assets-101" --variant stable \
		--version 1.0.1 --policy-version 1.0.0 --policy-release 52.el10 >/dev/null
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1 STUB_RPMSIGN_STAMP=run1-sig-stamp-0001
		fixture_publish_tree --inventory community-release --assets "$comm_dir/assets-101" --version 1.0.1 \
			--key-dir "$anchors/approved" --out "$comm_dir/tree-run1"
	) >/dev/null 2>"$comm_dir/run1.err" || rc=$?
	check_rc "community-release publish tree with baseline policy EVR" 0 "$rc" "$comm_dir/run1.err"
	for channel in stable security; do
		for arch_dir in x86_64 aarch64; do
			python3 - "$comm_dir/tree-run1/$channel/rpm/$arch_dir/delivery.json" "$arch_dir" <<'PY' ||
import json
import sys

packages = json.load(open(sys.argv[1], encoding="utf-8"))["packages"]
got = [item["name"] for item in packages]
want = ["olivares", "olivares-selinux"]
if got != want:
    print(f"{got} != {want}", file=sys.stderr)
    raise SystemExit(1)
PY
				fail "community-release ${channel}/rpm/${arch_dir} delivery.json is not exactly olivares + olivares-selinux"
		done
	done

	# Ceiling + 1 (0:1.0.0-53.el10 > 0:1.0.0-52.el10) without Server RPMs must be refused with actionable guidance.
	python3 "$root/scripts/package_repository_test_fixtures.py" --out "$comm_dir/assets-101-ceiling-plus-one" --variant stable \
		--version 1.0.1 --policy-version 1.0.0 --policy-release 53.el10 \
		--without-appliance-base --without-appliance-policy >/dev/null
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --inventory community-release --assets "$comm_dir/assets-101-ceiling-plus-one" --version 1.0.1 \
			--key-dir "$anchors/approved" --out "$comm_dir/tree-101-ceiling-plus-one"
	) >/dev/null 2>"$comm_dir/ceiling-plus-one.err" || rc=$?
	[[ "$rc" -eq 1 ]] || fail "community-release with ceiling+1 policy EVR (53.el10) exited ${rc}, want 1"
	grep -qF "Wait for the matching olivares-server release" "$comm_dir/ceiling-plus-one.err" ||
		fail "community-release ceiling+1 refusal lacked actionable guidance: $(cat "$comm_dir/ceiling-plus-one.err")"
	grep -qF "SERVER_BASELINE_POLICY_EVR" "$comm_dir/ceiling-plus-one.err" ||
		fail "community-release ceiling+1 refusal lacked ceiling warning: $(cat "$comm_dir/ceiling-plus-one.err")"

	# Bumped policy EVR (1.0.0-55.el10 > 1.0.0-52.el10) without Server RPMs must be refused.
	python3 "$root/scripts/package_repository_test_fixtures.py" --out "$comm_dir/assets-102-bumped" --variant stable \
		--version 1.0.2 --policy-version 1.0.0 --policy-release 55.el10 \
		--without-appliance-base --without-appliance-policy >/dev/null
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --inventory community-release --assets "$comm_dir/assets-102-bumped" --version 1.0.2 \
			--key-dir "$anchors/approved" --out "$comm_dir/tree-102-bumped"
	) >/dev/null 2>"$comm_dir/bumped.err" || rc=$?
	[[ "$rc" -eq 1 ]] || fail "community-release with bumped policy EVR exited ${rc}, want 1"
	grep -qi "best=True\|refusing Community-only" "$comm_dir/bumped.err" ||
		fail "community-release bumped policy refusal did not name its cause: $(cat "$comm_dir/bumped.err")"

	# The same bumped policy with the appliance policy the publication builds: the paired shape.
	python3 "$root/scripts/package_repository_test_fixtures.py" --out "$comm_dir/assets-102-paired" --variant stable \
		--version 1.0.2 --policy-version 1.0.0 --policy-release 55.el10 \
		--without-appliance-base --appliance-policy-build community >/dev/null
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --inventory community-paired --assets "$comm_dir/assets-102-paired" --version 1.0.2 \
			--key-dir "$anchors/approved" --out "$comm_dir/tree-102-paired"
	) >/dev/null 2>"$comm_dir/paired.err" || rc=$?
	check_rc "community-paired publish tree with a bumped policy EVR" 0 "$rc" "$comm_dir/paired.err"
	for channel in stable security; do
		python3 - "$comm_dir/tree-102-paired/$channel/rpm" <<'PY' ||
import json
import sys

for arch, want in (("x86_64", ["olivares", "olivares-appliance-selinux", "olivares-selinux"]),
                   ("aarch64", ["olivares", "olivares-selinux"])):
    packages = json.load(open(f"{sys.argv[1]}/{arch}/delivery.json", encoding="utf-8"))["packages"]
    got = sorted(item["name"] for item in packages)
    if got != want:
        raise SystemExit(f"{arch}: {got} != {want}")
PY
			fail "community-paired ${channel} rpm trees do not serve exactly the paired shape"
	done
	local refused want
	for refused in release community-release; do
		case "$refused" in
		release) want='appliance base rpm is absent' ;;
		community-release) want='refusing Community-only olivares-selinux' ;;
		esac
		rc=0
		(
			export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
			fixture_publish_tree --inventory "$refused" --assets "$comm_dir/assets-102-paired" --version 1.0.2 \
				--key-dir "$anchors/approved" --out "$comm_dir/tree-102-paired-as-$refused"
		) >/dev/null 2>"$comm_dir/paired-refused.err" || rc=$?
		[[ "$rc" -ne 0 ]] || fail "the paired assets were published as $refused"
		grep -q "$want" "$comm_dir/paired-refused.err" ||
			fail "the paired assets as $refused were refused for another reason: $(cat "$comm_dir/paired-refused.err")"
	done

	# Run 2 with --existing-rpm-dir reuses Run 1's signed RPM bytes untouched even when the signer stamp changes.
	mkdir -p "$comm_dir/existing-run1"
	cp "$comm_dir/tree-run1/stable/rpm/x86_64/olivares_1.0.1_linux_amd64.rpm" \
		"$comm_dir/tree-run1/stable/rpm/aarch64/olivares_1.0.1_linux_arm64.rpm" \
		"$comm_dir/tree-run1/stable/rpm/x86_64/olivares-selinux_1.0.1_linux_noarch.rpm" \
		"$comm_dir/existing-run1/"
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1 STUB_RPMSIGN_STAMP=run2-sig-stamp-0002
		fixture_publish_tree --inventory release --assets "$comm_dir/assets-101" --version 1.0.1 \
			--key-dir "$anchors/approved" --existing-rpm-dir "$comm_dir/existing-run1" \
			--out "$comm_dir/tree-run2"
	) >/dev/null 2>"$comm_dir/run2.err" || rc=$?
	check_rc "run-2 full publish reusing run-1 signed Community RPMs" 0 "$rc" "$comm_dir/run2.err"
	cmp -s "$comm_dir/tree-run1/stable/rpm/x86_64/olivares_1.0.1_linux_amd64.rpm" \
		"$comm_dir/tree-run2/stable/rpm/x86_64/olivares_1.0.1_linux_amd64.rpm" ||
		fail "run-2 changed immutable olivares amd64 rpm bytes"
	cmp -s "$comm_dir/tree-run1/stable/rpm/aarch64/olivares_1.0.1_linux_arm64.rpm" \
		"$comm_dir/tree-run2/stable/rpm/aarch64/olivares_1.0.1_linux_arm64.rpm" ||
		fail "run-2 changed immutable olivares arm64 rpm bytes"
	cmp -s "$comm_dir/tree-run1/stable/rpm/x86_64/olivares-selinux_1.0.1_linux_noarch.rpm" \
		"$comm_dir/tree-run2/stable/rpm/x86_64/olivares-selinux_1.0.1_linux_noarch.rpm" ||
		fail "run-2 changed immutable olivares-selinux rpm bytes"
	[[ -s "$comm_dir/tree-run2/stable/rpm/x86_64/olivares-appliance-base_1.0.1_linux_amd64.rpm" &&
		-s "$comm_dir/tree-run2/stable/rpm/x86_64/olivares-appliance-selinux_1.0.1_linux_noarch.rpm" ]] ||
		fail "run-2 did not add both Server appliance RPMs"

	# Tampered existing RPM payload in --existing-rpm-dir is refused.
	cp -a "$comm_dir/existing-run1" "$comm_dir/existing-tampered"
	printf 'x' >>"$comm_dir/existing-tampered/olivares_1.0.1_linux_amd64.rpm"
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --inventory release --assets "$comm_dir/assets-101" --version 1.0.1 \
			--key-dir "$anchors/approved" --existing-rpm-dir "$comm_dir/existing-tampered" \
			--out "$comm_dir/tree-tampered"
	) >/dev/null 2>"$comm_dir/tampered.err" || rc=$?
	[[ "$rc" -eq 1 ]] || fail "tampered existing rpm exited ${rc}, want 1"
	grep -qi "payload\|differs" "$comm_dir/tampered.err" ||
		fail "tampered existing rpm refusal did not name payload mismatch: $(cat "$comm_dir/tampered.err")"
	rm -rf -- "$comm_dir"
	printf 'test-rpm-repository: community-release EVR guard and run-2 immutable RPM reuse passed\n'
	# A release without its policy rpm is refused before anything is signed.
	local no_policy
	no_policy=$(scratch_dir)
	cp "$publish_dir/assets/olivares_1.9.0_linux_amd64.rpm" "$publish_dir/assets/olivares_1.9.0_linux_arm64.rpm" "$no_policy/"
	(cd "$no_policy" && sha256sum olivares_1.9.0_linux_amd64.rpm olivares_1.9.0_linux_arm64.rpm >checksums.txt)
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
		fixture_publish_tree --assets "$no_policy" --version 1.9.0 --key-dir "$anchors/approved" \
			--out "$publish_dir/no-policy-tree"
	) >/dev/null 2>"$publish_dir/no-policy.err" || rc=$?
	[[ "$rc" -ne 0 && ! -e "$publish_dir/no-policy-tree/stable" ]] ||
		fail "a release without olivares-selinux published an rpm tree (exit ${rc})"
	grep -q ' policy rpm is absent: olivares-selinux_' "$publish_dir/no-policy.err" ||
		fail "a release without olivares-selinux was refused for another reason: $(cat "$publish_dir/no-policy.err")"
	rm -rf -- "$no_policy"
	grep -q -- '--network none --security-opt no-new-privileges' <<<"$(declare -f publish_rpm)" ||
		fail "the publish container is not network-none"
	grep -q -- '"$image_id" bash /src/scripts/test-rpm-repository.sh --inside-publish-rpm' <<<"$(declare -f publish_rpm)" ||
		fail "the publish container does not run the tools image by ID"
	grep -q 'check_tool_identity "$image_id"' <<<"$(declare -f publish_rpm)" || fail "the publish path does not check tool NEVRAs"
	if grep -q 'OLIVARES_PACKAGE_REPO_TEST_ONLY=1' <<<"$(declare -f publish_rpm)"; then
		fail "the publish path sets the test-only latch itself"
	fi
	printf 'test-rpm-repository: the publish path signs, renders and verifies both channels and arches\n'
	# R3-m1: a served rpm whose header signature does not verify with the pinned
	# key alone is refused, even when the signer's own check passed.
	rc=0
	(
		export OLIVARES_PACKAGE_REPO_TEST_ONLY=1 STUB_RPMKEYS_NOKEY_DB=pinned-rpmdb
		fixture_publish_tree --assets "$publish_dir/assets" --version 1.9.0 --key-dir "$anchors/approved" \
			--out "$publish_dir/nokey-tree"
	) >/dev/null 2>"$publish_dir/nokey.err" || rc=$?
	check_rc "a publish tree whose rpms do not verify with the pinned key" 1 "$rc" "$publish_dir/nokey.err"
	grep -q 'no header signature that verifies with the pinned repository key' "$publish_dir/nokey.err" ||
		fail "the pinned-key refusal was not named"
	printf 'test-rpm-repository: served rpms must verify with the pinned key alone\n'

	# R3-m2: publish_rpm through a docker stub. The publish container gets the
	# descriptor, the OpenPGP secret, the passphrase and the public key as four
	# read-only file mounts, and never the key directory (which holds the APK
	# private key).
	local publish_bin publish_keys
	publish_bin=$(scratch_dir)
	publish_keys=$(scratch_dir)
	cp "$anchors/approved/descriptor.json" "$anchors/approved/openpgp-secret.asc" "$anchors/approved/openpgp-public.asc" \
		"$anchors/approved/apk-private.pem" "$publish_keys/"
	printf 'stub passphrase\n' >"$publish_keys/passphrase"
	chmod 0600 "$publish_keys/openpgp-secret.asc" "$publish_keys/apk-private.pem" "$publish_keys/passphrase"
	cat >"$publish_bin/docker" <<'SH'
#!/bin/bash
command="$1"
shift
case "$command" in
pull | rmi) exit 0 ;;
build)
	while [[ "$#" -gt 0 ]]; do
		[[ "$1" == --iidfile ]] && printf 'sha256:%s\n' "$(printf 'b%.0s' {1..64})" >"$2"
		shift
	done
	;;
run)
	if [[ " $* " == *" rpm -q "* ]]; then
		printf '%s\n' $STUB_RPM_Q
	else
		printf '%s\n' "$@" >"$STUB_DOCKER_LOG"
		exit "${STUB_PUBLISH_RUN_RC:-0}"
	fi
	;;
*) exit 1 ;;
esac
SH
	chmod 0755 "$publish_bin/docker"
	# With a production key the tools image was built before: nothing is downloaded beside the key.
	rc=0
	(
		export PATH="$publish_bin:$PATH" STUB_RPM_Q="${TOOL_NEVRAS[*]}" STUB_DOCKER_LOG="$publish_bin/run.args" \
			OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$publish_keys/descriptor.json" \
			OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$publish_keys/openpgp-secret.asc"
		unset OLIVARES_PACKAGE_REPO_TEST_ONLY
		bash "$0" --publish-rpm --assets "$publish_dir/assets" --version 1.9.0 \
			--public-key "$publish_keys/openpgp-public.asc" --out "$publish_dir/published-no-image" \
			--work "$publish_bin/work-no-image"
	) >/dev/null 2>"$publish_bin/no-image.err" || rc=$?
	check_rc "a publication without its tools image" 2 "$rc" "$publish_bin/no-image.err"
	grep -q -- '--tools-image must be the image ID' "$publish_bin/no-image.err" || fail "the missing tools image was not named"
	local publish_case
	for publish_case in ok failed; do
		rc=0
		(
			export PATH="$publish_bin:$PATH" STUB_RPM_Q="${TOOL_NEVRAS[*]}" STUB_DOCKER_LOG="$publish_bin/run.args" \
				OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
				OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$publish_keys/descriptor.json" \
				OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$publish_keys/openpgp-secret.asc" \
				OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE="$publish_keys/passphrase"
			[[ "$publish_case" == failed ]] && export STUB_PUBLISH_RUN_RC=1
			unset GITHUB_STEP_SUMMARY
			bash "$0" --publish-rpm --assets "$publish_dir/assets" --version 1.9.0 \
				--public-key "$publish_keys/openpgp-public.asc" --out "$publish_dir/published-$publish_case" \
				--tools-image "sha256:$(printf 'b%.0s' {1..64})" --work "$publish_bin/work-$publish_case"
		) >/dev/null 2>"$publish_bin/publish-$publish_case.err" || rc=$?
		[[ "$publish_case" == ok ]] && check_rc "publish_rpm through a docker stub" 0 "$rc" "$publish_bin/publish-ok.err"
		[[ "$publish_case" == failed && "$rc" -eq 0 ]] && fail "a failed publish container exited 0"
		# R3-n2: the work directory (the signer's GnuPG home) is gone either way.
		[[ ! -e "$publish_bin/work-$publish_case" ]] || fail "publish_rpm left its work directory after ${publish_case}"
	done
	grep -qx -- '--init' "$publish_bin/run.args" || fail "the publish container does not run with --init"
	python3 - "$publish_bin/run.args" "$publish_keys" <<'PY' || fail "the publish container's key mounts are not the four read-only files"
import sys
from pathlib import Path

args = Path(sys.argv[1]).read_text(encoding="utf-8").splitlines()
keys = sys.argv[2]
volumes = [args[i + 1] for i, arg in enumerate(args[:-1]) if arg == "--volume"]
key_mounts = sorted(v for v in volumes if ":/keys" in v)
want = sorted(
    f"{keys}/{name}:/keys/{target}:ro"
    for name, target in (
        ("descriptor.json", "descriptor.json"),
        ("openpgp-secret.asc", "openpgp-secret.asc"),
        ("openpgp-public.asc", "public.asc"),
        ("passphrase", "passphrase"),
    )
)
if key_mounts != want or any(keys + ":" in v for v in volumes) or any("apk-private" in a for a in args):
    print("\n".join(volumes), file=sys.stderr)
    raise SystemExit(1)
PY
	printf 'test-rpm-repository: the publish container mounts four key files read-only, not the key directory\n'

	# Current patch and monthly versions pass both publish entry points unchanged.
	local version_assets version_tree
	for release_version in 1.10.1 1.11.0; do
		version_assets="$publish_dir/assets-$release_version"
		version_tree="$publish_dir/tree-$release_version"
		mkdir -p "$version_assets"
		write_fixture_rpm "$version_assets/olivares_${release_version}_linux_amd64.rpm"
		write_fixture_rpm "$version_assets/olivares_${release_version}_linux_arm64.rpm"
		write_fixture_rpm "$version_assets/olivares-documents_${release_version}_linux_amd64.rpm"
		write_fixture_rpm "$version_assets/olivares-documents_${release_version}_linux_arm64.rpm"
		write_fixture_rpm "$version_assets/olivares-selinux_${release_version}_linux_noarch.rpm"
		write_fixture_rpm "$version_assets/olivares-appliance-base_${release_version}_linux_amd64.rpm"
		write_fixture_rpm "$version_assets/olivares-appliance-selinux_${release_version}_linux_noarch.rpm"
		(cd "$version_assets" && sha256sum "olivares_${release_version}_linux_amd64.rpm" \
			"olivares_${release_version}_linux_arm64.rpm" \
			"olivares-documents_${release_version}_linux_amd64.rpm" \
			"olivares-documents_${release_version}_linux_arm64.rpm" \
			"olivares-selinux_${release_version}_linux_noarch.rpm" \
			"olivares-appliance-base_${release_version}_linux_amd64.rpm" \
			"olivares-appliance-selinux_${release_version}_linux_noarch.rpm" >checksums.txt)
		rc=0
		(
			export OLIVARES_PACKAGE_REPO_TEST_ONLY=1
			fixture_publish_tree --assets "$version_assets" --version "$release_version" --key-dir "$anchors/approved" \
				--out "$version_tree"
		) >/dev/null 2>"$publish_dir/tree-$release_version.err" || rc=$?
		check_rc "inside publish preserves $release_version" 0 "$rc" "$publish_dir/tree-$release_version.err"
		for channel in stable security; do
			for arch_dir in x86_64 aarch64; do
				[[ -s "$version_tree/$channel/rpm/$arch_dir/delivery.json" ]] ||
					fail "publish tree for $release_version lacks $channel/$arch_dir delivery"
			done
		done
		rc=0
		(
			export PATH="$publish_bin:$PATH" STUB_RPM_Q="${TOOL_NEVRAS[*]}" STUB_DOCKER_LOG="$publish_bin/run.args" \
				OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
				OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$publish_keys/descriptor.json" \
				OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$publish_keys/openpgp-secret.asc" \
				OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE="$publish_keys/passphrase"
			unset GITHUB_STEP_SUMMARY
			bash "$0" --publish-rpm --assets "$version_assets" --version "$release_version" \
				--public-key "$publish_keys/openpgp-public.asc" --out "$publish_dir/published-$release_version" \
				--tools-image "sha256:$(printf 'b%.0s' {1..64})" --work "$publish_bin/work-$release_version"
		) >/dev/null 2>"$publish_bin/publish-$release_version.err" || rc=$?
		check_rc "publish preserves $release_version" 0 "$rc" "$publish_bin/publish-$release_version.err"
		[[ ! -e "$publish_bin/work-$release_version" ]] || fail "publish left $release_version work directory"
		grep -qx -- "$release_version" "$publish_bin/run.args" || fail "publish changed the $release_version version"
	done
	printf 'test-rpm-repository: historical, patch and monthly release identities are preserved\n'

	# RPM-07: exact tool NEVRAs, installed and checked, and the tools image run
	# by the ID docker build wrote, never by a tag.
	local nevra
	for nevra in "${TOOL_NEVRAS[@]}"; do
		[[ "$nevra" =~ ^[a-z0-9_+-]+-[0-9][A-Za-z0-9._+~^]*-[A-Za-z0-9._+~^]+\.fc44\.x86_64$ ]] ||
			fail "tool is not pinned to an exact Fedora 44 NEVRA: ${nevra}"
	done
	[[ "$(tool_names | tr '\n' ' ')" == "rpm rpm-sign createrepo_c dnf5 gnupg2 python3 python3-libs " ]] ||
		fail "TOOL_NEVRAS does not name rpm, rpm-sign, createrepo_c, dnf5, gnupg2, python3 and python3-libs"
	test_tools_image
	grep -q -- '--iidfile' <<<"$(declare -f prepare_tools_image)" || fail "the tools image ID is not recorded"
	grep -q 'check_tool_identity "$image_id"' <<<"$(declare -f qualify)" || fail "the tool identity is not checked"
	grep -q '"$image_id" bash /src/scripts/test-rpm-repository.sh --inside-qualify' <<<"$(declare -f qualify)" ||
		fail "the transaction does not run the image by its ID"
	if grep -q -E -- '(^|[[:space:]])-t[[:space:]]|:local' <<<"$(declare -f qualify prepare_tools_image)"; then
		fail "the tools image is tagged"
	fi
	local docker_bin identity
	docker_bin=$(scratch_dir)
	printf '#!/bin/bash\nprintf "%%s\\n" $STUB_RPM_Q\n' >"$docker_bin/docker"
	chmod 0755 "$docker_bin/docker"
	identity="$docker_bin/identity.txt"
	rc=0
	(
		export PATH="$docker_bin:$PATH" STUB_RPM_Q="${TOOL_NEVRAS[*]}"
		check_tool_identity "sha256:$(printf 'a%.0s' {1..64})" "$identity"
	) >/dev/null 2>&1 || rc=$?
	[[ "$rc" -eq 0 ]] || fail "matching tool identity exited ${rc}, want 0"
	rc=0
	(
		export PATH="$docker_bin:$PATH" STUB_RPM_Q="${TOOL_NEVRAS[*]/rpm-sign-6.0.2-1/rpm-sign-6.0.1-2}"
		check_tool_identity "sha256:$(printf 'a%.0s' {1..64})" "$identity"
	) >/dev/null 2>"$docker_bin/drift.err" || rc=$?
	[[ "$rc" -eq 2 ]] || fail "a drifted rpm-sign NEVRA exited ${rc}, want 2"
	grep -q 'rpm-sign-6.0.1-2.fc44.x86_64' "$docker_bin/drift.err" || fail "the drifted NEVRA was not printed"
	printf 'test-rpm-repository: tool NEVRAs are pinned and checked; the image runs by ID\n'

	python3 - "$signer" "$renderer" <<'PY'
import ast
import pathlib
import sys
signer = pathlib.Path(sys.argv[1]).read_text(encoding="utf-8")
renderer = pathlib.Path(sys.argv[2]).read_text(encoding="utf-8")
module = ast.parse(signer)
found = False
for node in ast.walk(module):
    if isinstance(node, ast.Assign):
        for target in node.targets:
            if isinstance(target, ast.Name) and target.id == "DOCUMENTED_SIGN_ARGV":
                value = ast.literal_eval(node.value)
                if value != ("rpmsign", "--addsign", "--key-id"):
                    raise SystemExit("signer prefix drifted")
                found = True
if not found:
    raise SystemExit("documented signer prefix is missing")
if "DOCUMENTED_CREATEREPO_ARGV" not in renderer:
    raise SystemExit("documented createrepo argv is missing")
if 'createrepo_c", "--checksum", "sha256", "--general-compress-type", "gz"' not in renderer:
    raise SystemExit("createrepo argv drifted")
print("test-rpm-repository: documented commands are unchanged")
PY

	local owned
	owned=("$signer" "$renderer" "$client" "$template" "$publish_workflow")
	for path in "${owned[@]}"; do
		[[ -f "$path" ]] || blind "owned file is absent: $path"
		if grep -n -E 'gpgcheck=0|fedora:latest|rpm -U --nodeps|--privileged' "$path" >/dev/null; then
			fail "forbidden marker in ${path#"$root"/}"
		fi
	done
	grep -qx 'gpgcheck=1' "$template" || fail "template missing gpgcheck=1 (the only package check DNF 4 reads)"
	grep -q 'pkg_gpgcheck=1' "$template" || fail "template missing pkg_gpgcheck=1"
	grep -q 'repo_gpgcheck=1' "$template" || fail "template missing repo_gpgcheck=1"
	grep -q 'actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1' "$publish_workflow" || fail "checkout action is not pinned"
	grep -q -- '--rm' "$client" || fail "client container is not removed"
	grep -q -- '--network none' "$client" || fail "client container is not network-none"
	printf 'test-rpm-repository: static self-test passed\n'
	cleanup_key_anchors
	rm -rf "$rendered_dir" "$stub" "$bin" "$tools" "$keys" "$paths_repo" "$curl_bin" "$fetched" "$docker_bin" \
		"$delivery" "$realbin" "$tampered_rpm" "$lockedbin" "$publish_dir" "$client_bin" \
		"$publish_bin" "$publish_keys"
}

# The pinned Fedora 44 image, measured 2026-09-27T16:50Z by anonymous registry
# GETs: index sha256:539cadb5d8a43564d8abefd6eafdfcbcd4809070efbb900ec248229903db5911,
# amd64 manifest sha256:111c574c9647d837ae22edf3204b670d5a151bcbb1cf2d13928c215b8e6488c4,
# one layer sha256:99cda56b847bb13c23ee9f2b2207d89bc1fd961355de6cfaef5c65b7c994fc0b
# (file list and rpmdb NEVRAs in the r4 evidence). These are the commands the
# scripts run inside a container that the layer ships in /usr/bin or
# /usr/libexec. python3 and cmp (diffutils) are absent from it.
BASE_IMAGE_COMMANDS=(
	bash cat chmod cp cut dirname dnf5 find gpg gpg-agent gpg-preset-passphrase gpgconf grep head
	mkdir mktemp rm rpm rpmkeys sed sha256sum sort tee
)

# container_commands DRIVER CLIENT SIGNER RENDERER [SCOPE]: every external command run
# inside the client container (base image) and the tools container (base image
# plus what the Containerfile requires with command -v) must be one the image
# ships. SCOPE is client or all. Commands are read from the bash function bodies (declare -f) reached
# from the in-container entry points, and from the tools the Python scripts
# start. It exits 1 naming each command the image lacks.
container_commands() {
	local driver="$1" client_file="$2" signer_file="$3" renderer_file="$4" scope="${5:-all}" dump rc=0
	dump=$(scratch_dir)
	bash -c 'source <(sed "\$d" "$1") >/dev/null 2>&1; source "$2" >/dev/null 2>&1; declare -f' \
		_ "$driver" "$client_file" >"$dump/functions.sh" || blind "could not read the in-container functions"
	python3 - "$dump/functions.sh" "$signer_file" "$renderer_file" "${BASE_IMAGE_COMMANDS[*]}" "$scope" <<'PY' || rc=$?
import re
import sys
from pathlib import Path

functions_file, signer_file, renderer_file, base_words, scope = sys.argv[1:]
base = set(base_words.split())
BUILTINS = set(
    ": . [ alias bg bind break builtin caller cd command compgen complete compopt continue declare dirs "
    "disown echo enable eval exec exit export false fc fg getopts hash help history jobs kill let local "
    "logout mapfile popd printf pushd pwd read readarray readonly return set shift shopt source suspend "
    "test times trap true type typeset ulimit umask unalias unset wait".split()
)
KEYWORDS = set("if then else elif fi case esac for select while until do done in function time { } ! [[ ]]".split())
WRAPPERS = {"timeout", "env", "nice"}

functions = {}
raw = {}
name = None
lines = Path(functions_file).read_text(encoding="utf-8").splitlines()
index = 0
while index < len(lines):
    line = lines[index]
    header = re.fullmatch(r"(\S+) \(\) ", line)
    if header:
        name = header.group(1)
        functions[name] = []
        raw[name] = []
    elif name is not None:
        heredoc = re.search(r"<<-?\s*'?([A-Za-z_]+)'?", line)
        functions[name].append(line)
        raw[name].append(line)
        if heredoc:
            terminator = heredoc.group(1)
            index += 1
            while index < len(lines) and lines[index].strip() != terminator:
                raw[name].append(lines[index])
                index += 1
    index += 1


def unquote(line):
    """Drop quoted text but keep $(...) inside double quotes."""
    out, index, quote = [], 0, None
    while index < len(line):
        char = line[index]
        if quote == "'":
            quote = None if char == "'" else quote
        elif char == "\\":
            index += 1
        elif line.startswith("$(", index):
            depth, start = 1, index
            index += 2
            while index < len(line) and depth:
                depth += {"(": 1, ")": -1}.get(line[index], 0)
                index += 1
            out.append("\n" + unquote(line[start + 2 : index - 1]) + "\n")
            continue
        elif quote == '"':
            quote = None if char == '"' else quote
        elif char in "'\"":
            quote = char
            out.append(" % ")
        else:
            out.append(char)
        index += 1
    return "".join(out)


def commands(body):
    found = set()
    for line in body:
        text = unquote(line).replace("$(", "\n").replace("`", "\n")
        for segment in re.split(r"\n|;|&&|\|\||\||\(\(|\)\)|(?<![$<>])\(", text):
            words = segment.strip().split()
            while words and (words[0] in KEYWORDS or re.match(r"[A-Za-z_][A-Za-z0-9_]*(\[[^]]*\])?\+?=", words[0])):
                if words[0] in ("for", "case", "select", "in"):
                    words = []
                    break
                words = words[1:]
            if not words:
                continue
            word = words[0]
            if word in WRAPPERS:
                rest = [w for w in words[1:] if not w.startswith("-") and not re.fullmatch(r"[0-9]+[smh]?", w) and "=" not in w]
                if rest:
                    found.add(rest[0])
                found.add(word)
                continue
            if not re.fullmatch(r"[A-Za-z_./][A-Za-z0-9_.+/-]*", word) or word.endswith(")") or word.startswith(("-", '"', "'", "$", ">", "<", "*", "}", "]")) or word in BUILTINS:
                continue
            found.add(word)
    return found


def closure(roots):
    seen, external, stack = set(), set(), list(roots)
    while stack:
        current = stack.pop()
        if current in seen:
            continue
        seen.add(current)
        for word in commands(functions.get(current, [])):
            if word in functions:
                stack.append(word)
            else:
                external.add(word)
    return external


def containerfile_tools():
    body = "\n".join(raw.get("prepare_tools_image", []))
    return set(re.findall(r"command -v ([A-Za-z0-9_.+-]+)", body))


def python_tools():
    tools = set()
    for source in (signer_file, renderer_file):
        text = Path(source).read_text(encoding="utf-8")
        tools |= set(re.findall(r'(?:require_tool|shutil\.which|which)\("([^"]+)"\)', text))
        tools |= set(re.findall(r'/ "(gpg-preset-passphrase)"', text))
    return tools


failures = []
client = closure(["run_inside"])
for word in sorted(client - base):
    failures.append(f"the client container (base image) runs {word}, which the image does not ship")
if scope == "all":
    tools_image = base | containerfile_tools()
    tools = closure(["inside_publish_rpm", "inside_qualify", "run_inside"])
    if "python3" in tools:
        tools |= python_tools()
    for word in sorted(tools - tools_image):
        failures.append(f"the tools container runs {word}, which the tools image does not ship")
    print("test-rpm-repository: tools container commands: " + " ".join(sorted(tools)))
print("test-rpm-repository: client container commands: " + " ".join(sorted(client)))
for failure in failures:
    print(f"test-rpm-repository: refused — {failure}", file=sys.stderr)
raise SystemExit(1 if failures else 0)
PY
	rm -rf -- "$dump"
	return "$rc"
}

# The tools image is built from the files of tool_pins alone, and one of them that
# cannot be had stops --build-tools by its name, before docker builds anything.
test_tools_image() {
	local line='^[0-9a-f]{64} [1-9][0-9]* https://kojipkgs\.fedoraproject\.org/packages/[^/ ]+/[^/ ]+/[^/ ]+/(x86_64|noarch)/[^/ ]+\.rpm$'
	local pins nevra
	pins=$(read_tool_pins)
	[[ -n "$pins" ]] && ! grep -Evq "$line" <<<"$pins" || fail "$(basename -- "$tool_pins") has a line that is not «sha256 size url»"
	[[ -z "$(sed 's|.*/||' <<<"$pins" | sort | uniq -d)" ]] || fail "$(basename -- "$tool_pins") names a file twice"
	for nevra in "${TOOL_NEVRAS[@]}"; do
		case "$nevra" in
		rpm-sign-* | createrepo_c-* | python3-*)
			grep -qF "/${nevra}.rpm" <<<"$pins" || fail "$(basename -- "$tool_pins") does not hold ${nevra}" ;;
		esac
	done

	local bin case_name rc
	bin=$(scratch_dir)
	printf 'the pinned file' >"$bin/served"
	printf '# a comment\n%s 15 https://kojipkgs.fedoraproject.org/packages/one/1/1.fc44/noarch/one-1-1.fc44.noarch.rpm\n' \
		"$(sha256sum <"$bin/served" | cut -d' ' -f1)" >"$bin/pins.txt"
	cat >"$bin/curl" <<'SH'
#!/bin/bash
[[ -f "$STUB_SERVED" ]] || { printf 404; exit 22; }
while [[ "$#" -gt 0 ]]; do
	[[ "$1" == -o ]] && cp -- "$STUB_SERVED" "$2"
	shift
done
printf 200
SH
	cat >"$bin/docker" <<'SH'
#!/bin/bash
case "$1" in
build)
	printf '%s\n' "$@" >"$STUB_BIN/build.args"
	cp -R -- "${!#}" "$STUB_BIN/context"
	while [[ "$#" -gt 0 ]]; do
		[[ "$1" == --iidfile ]] && printf 'sha256:%s\n' "$(printf 'c%.0s' {1..64})" >"$2"
		shift
	done
	;;
run) printf '%s\n' $STUB_RPM_Q ;;
esac
SH
	chmod 0755 "$bin/curl" "$bin/docker"
	for case_name in missing served; do
		rc=0
		(
			export PATH="$bin:$PATH" STUB_BIN="$bin" STUB_SERVED="$bin/$case_name" STUB_RPM_Q="${TOOL_NEVRAS[*]}"
			tool_pins="$bin/pins.txt"
			build_tools "$bin/$case_name.iid"
		) >/dev/null 2>"$bin/$case_name.err" || rc=$?
		if [[ "$case_name" == missing ]]; then
			check_rc "a pinned tool that the archive does not have" 2 "$rc" "$bin/missing.err"
			grep -q 'could not get one-1-1.fc44.noarch.rpm with sha256 .* from https://kojipkgs\.fedoraproject\.org/packages/one/1/1\.fc44/noarch/one-1-1\.fc44\.noarch\.rpm' \
				"$bin/missing.err" || fail "the pinned tool that cannot be had was not named"
			[[ ! -e "$bin/build.args" && ! -e "$bin/missing.iid" ]] || fail "docker built an image without a pinned tool"
		else
			check_rc "the tools image from its pinned files" 0 "$rc" "$bin/served.err"
			[[ "$(<"$bin/served.iid")" == "sha256:$(printf 'c%.0s' {1..64})" ]] || fail "--build-tools did not write the image ID"
		fi
	done
	grep -qx -- '--network=none' "$bin/build.args" || fail "the tools image is built with a network"
	cmp -s "$bin/served" "$bin/context/pins/one-1-1.fc44.noarch.rpm" || fail "the pinned file is not in the build"
	# Every dnf call of the build installs those files, with every repository disabled.
	[[ "$(grep -oE 'dnf .*install.*' "$bin/context/Containerfile")" == \
		"dnf -y --disablerepo='*' --setopt=install_weak_deps=False install /tmp/pins/*.rpm \\" ]] ||
		fail "the tools image installs something else than its pinned files"
	printf 'test-rpm-repository: the tools image holds its pinned files alone; one that cannot be had stops it by name\n'
}

# The signing and client toolchain, by exact NEVRA. rpm, dnf5 and gnupg2 are the
# NEVRAs the pinned base image already holds (its rpmdb, 2026-12-05); the others
# and what they need are the files of tool_pins.
# rpm-sign has to be the build of the image's rpm. python3 is here because the
# signer and the renderer are python3 programs that drive rpmsign, rpm, rpmkeys,
# createrepo_c and gpg-preset-passphrase, which exist only in this image; the base
# image has no python3. The container that signs with them has no network.
# To move to newer builds, change these lines and run --pin-tools; never the check.
TOOL_NEVRAS=(
	rpm-6.0.2-1.fc44.x86_64
	rpm-sign-6.0.2-1.fc44.x86_64
	createrepo_c-1.2.1-5.fc44.x86_64
	dnf5-5.4.5.0-1.fc44.x86_64
	gnupg2-2.4.9-16.fc44.x86_64
	python3-3.14.3-2.fc44.x86_64
	python3-libs-3.14.3-2.fc44.x86_64
)

# Print the tool names of TOOL_NEVRAS, in order, one per line.
tool_names() {
	local nevra
	for nevra in "${TOOL_NEVRAS[@]}"; do
		printf '%s\n' "${nevra%-*-*}"
	done
}

# Print tool_pins without its comments: one "SHA256 SIZE URL" line per package file.
read_tool_pins() {
	grep -v '^#' "$tool_pins"
}

# Download each pinned file into DIR. `updates` keeps only the newest build of a
# package, so a tool installed from it by version is gone the day Fedora ships the
# next one. Fedora's build archive keeps every build that was released, and it is
# the only address that does.
fetch_tools() {
	local dir="$1" sha size url
	while read -r sha size url; do
		bash "$root/scripts/fetch-pinned.sh" --url "$url" --size "$size" --sha256 "$sha" --out "$dir/${url##*/}" </dev/null ||
			blind "could not get ${url##*/} with sha256 ${sha} from ${url}, the only address Fedora keeps it at (why is above)"
	done < <(read_tool_pins)
}

# Build the tools image from the pinned base and the pinned files, without a
# network, and print its image ID. The image is used by that ID, never by a tag
# (docker build --iidfile, docs.docker.com reference/cli/docker/buildx/build, read
# 2026-09-27). The archive keeps the builds without Fedora's signature: what
# stands for it is the digest of each file, taken from the build whose signed copy
# dnf verified (--pin-tools).
prepare_tools_image() {
	local base="$1" iidfile="$2"
	local context dockerfile
	context=$(scratch_dir)
	dockerfile="$context/Containerfile"
	mkdir "$context/pins"
	fetch_tools "$context/pins"
	cat >"$dockerfile" <<'EOF'
FROM __BASE_IMAGE__
COPY pins /tmp/pins
RUN dnf -y --disablerepo='*' --setopt=install_weak_deps=False install /tmp/pins/*.rpm \
 && rm -rf /tmp/pins \
 && if ! command -v dnf5 >/dev/null 2>&1; then \
      if dnf --version 2>&1 | head -n 1 | grep -q dnf5; then ln -s "$(command -v dnf)" /usr/local/bin/dnf5; \
      else printf '%s\n' 'dnf5 is absent' >&2; exit 1; fi; \
    fi \
 && command -v createrepo_c \
 && command -v rpmsign \
 && command -v gpg \
 && command -v dnf5 \
 && command -v python3
EOF
	local quoted
	quoted=$(printf '%s\n' "$base" | sed 's/[\/&]/\\&/g')
	sed -i "s/__BASE_IMAGE__/${quoted}/" "$dockerfile"
	timeout 600 docker build --network=none --iidfile "$iidfile" -f "$dockerfile" "$context" >&2
	rm -rf -- "$context"
	local image_id
	image_id=$(<"$iidfile")
	[[ "$image_id" =~ ^sha256:[0-9a-f]{64}$ ]] || blind "docker build wrote no image ID"
	printf '%s\n' "$image_id"
}

# --build-tools IIDFILE: build and check the tools image and write its ID to
# IIDFILE, for --publish-rpm --tools-image. The publication does this before the
# repository key is on the host, so a file that cannot be had stops it there.
build_tools() {
	local iidfile="${1:-}" image_id work
	[[ "$#" -eq 1 && "$iidfile" == /* && ! -e "$iidfile" && -d "$(dirname -- "$iidfile")" ]] ||
		blind "--build-tools needs one new absolute path for the image ID"
	command -v docker >/dev/null 2>&1 || blind "docker is absent"
	# shellcheck disable=SC1090
	source "$client"
	work=$(scratch_dir)
	timeout 300 docker pull "$FEDORA_44_IMAGE" >&2
	image_id=$(prepare_tools_image "$FEDORA_44_IMAGE" "$work/tools.iid") || exit
	check_tool_identity "$image_id" "$work/tool-identity.txt"
	rm -rf -- "$work"
	printf '%s\n' "$image_id" >"$iidfile"
}

# --pin-tools: print a new tool_pins for TOOL_NEVRAS. dnf installs them on the
# pinned base from Fedora's repositories, with Fedora's signature checked, and
# each package that this added is looked up in the build archive: its header and
# payload digests must be the installed one's, so the pinned file is that build.
pin_tools() {
	command -v docker >/dev/null 2>&1 || blind "docker is absent"
	# shellcheck disable=SC1090
	source "$client"
	sed -n '/^#/p' "$tool_pins"
	docker run --rm --interactive "$FEDORA_44_IMAGE" bash -s -- "${TOOL_NEVRAS[@]}" <<'EOF' ||
set -euo pipefail
identity='%{NAME}-%{VERSION}-%{RELEASE}.%{ARCH} %{SOURCERPM} %{SHA256HEADER} %{PAYLOADSHA256}\n'
pin() {
	rpm -qa --qf "$identity" | sort >/tmp/before
	dnf -y --setopt=install_weak_deps=False install "$@" >&2
	rpm -qa --qf "$identity" | sort >/tmp/after
	comm -13 /tmp/before /tmp/after >/tmp/added
	while read -r package source header payload; do
		source=${source%.src.rpm}
		release=${source##*-} source=${source%-*}
		url=https://kojipkgs.fedoraproject.org/packages/${source%-*}/${source##*-}/$release/${package##*.}/$package.rpm
		curl -fsSL --retry 3 -o /tmp/file "$url"
		[ "$(rpm -qp --nosignature --qf '%{SHA256HEADER} %{PAYLOADSHA256}' /tmp/file)" = "$header $payload" ] ||
			{ echo "$url is not the build that dnf installed" >&2; exit 1; }
		echo "$(sha256sum </tmp/file | cut -d' ' -f1) $(stat -c %s /tmp/file) $url"
	done </tmp/added
}
pin "$@"
EOF
		blind "the tools could not be pinned (why is above)"
}

# Refuse a tools image whose installed NEVRAs are not exactly TOOL_NEVRAS.
check_tool_identity() {
	local image_id="$1" record="$2"
	local names=()
	mapfile -t names < <(tool_names)
	docker run --rm --network none "$image_id" rpm -q --qf '%{NEVRA}\n' "${names[@]}" >"$record" ||
		blind "rpm -q could not read the tools image"
	if ! printf '%s\n' "${TOOL_NEVRAS[@]}" | cmp -s - "$record"; then
		printf 'test-rpm-repository: installed tool NEVRAs:\n' >&2
		cat -- "$record" >&2
		blind "tools image identity differs from TOOL_NEVRAS"
	fi
	printf 'test-rpm-repository: tools image %s\n' "$image_id"
	sed 's/^/test-rpm-repository: tool /' "$record"
}

reset_package() {
	local rpm_file="$1" name
	name=$(rpm -qp --qf '%{NAME}' "$rpm_file")
	dnf5 remove -y "$name" >/dev/null 2>&1 || true
	dnf5 clean all >/dev/null 2>&1 || true
}

copy_tree() {
	local source="$1" dest="$2"
	rm -rf "$dest"
	mkdir -p "$dest"
	cp -a "$source"/. "$dest"/
}

inside_qualify() {
	local rpm_file=""
	while [[ "$#" -gt 0 ]]; do
		case "$1" in
		--rpm) rpm_file="${2:-}"; shift 2 ;;
		*) blind "unknown inside argument: $1" ;;
		esac
	done
	[[ "$rpm_file" == /* && -f "$rpm_file" ]] || blind "--rpm must be an absolute file"
	command -v createrepo_c >/dev/null 2>&1 || blind "createrepo_c is absent"
	command -v rpmsign >/dev/null 2>&1 || blind "rpmsign is absent"
	command -v dnf5 >/dev/null 2>&1 || blind "dnf5 is absent"
	command -v python3 >/dev/null 2>&1 || blind "python3 is absent from the tools image; TOOL_NEVRAS pins it"
	mkdir -p /work/tmp /work/cases
	export TMPDIR=/work/tmp
	local results=/work/case-results.tsv
	: >"$results"
	local unsigned=/work/cases/unsigned
	mkdir -p "$unsigned"
	cp -- "$rpm_file" "$unsigned/"
	rpmsign --delsign "$unsigned"/*.rpm || true
	if grep -q . < <(rpm -qp --qf '%{RSAHEADER:pgpsig}\n%{DSAHEADER:pgpsig}\n%{SIGPGP:pgpsig}\n%{SIGGPG:pgpsig}\n%{OPENPGP}\n' "$unsigned"/*.rpm |
		grep -v -E '^\(none\)$|^$'); then
		fail "unsigned case still has a signature header"
	fi
	python3 "$renderer" render --repo "$unsigned"
	reset_package "$rpm_file"
	local rc=0
	bash "$client" --inside --repo "$unsigned" --gpgkey /keys/openpgp-public.asc --expect refuse || rc=$?
	[[ "$rc" -eq 0 ]] || fail "unsigned rpm was not refused (client exit ${rc})"
	printf 'unsigned\trefused\n' | tee -a "$results"

	local signed=/work/cases/signed
	mkdir -p "$signed"
	cp -- "$rpm_file" "$signed/"
	python3 "$signer" --rpm "$signed"/*.rpm
	python3 "$renderer" render --repo "$signed"
	python3 "$renderer" verify --repo "$signed" --public-key /keys/openpgp-public.asc
	python3 "$renderer" verify-delivery --repo "$signed" --public-key /keys/openpgp-public.asc
	cat -- "$signed/delivery.json"
	# Record only: the published package's format (RPMFORMAT tag extension,
	# rpm 6.0 lib/tagexts.cc) and the signature rpmkeys reads with the approved key.
	rpm -qp --qf 'test-rpm-repository: input %{NEVRA} rpmformat=%{RPMFORMAT} sha256=' "$rpm_file" ||
		printf 'test-rpm-repository: input rpmformat query failed\n'
	sha256sum -- "$rpm_file" | cut -d' ' -f1
	mkdir -p /work/tmp/rpmdb-record
	rpmkeys --dbpath /work/tmp/rpmdb-record --import /keys/openpgp-public.asc
	rpmkeys --dbpath /work/tmp/rpmdb-record -Kv "$signed"/*.rpm ||
		printf 'test-rpm-repository: rpmkeys -Kv of the signed rpm exited non-zero\n'

	# The Server's packages arrive signed by its release. With the real rpmsign: a signature of the repository key is
	# kept byte for byte, whichever digest it was made with (rpmsign --addsign fails on a digest other than its own),
	# and one by another key is refused and not signed over.
	local arrived=/work/cases/arrived approved_fpr digest before
	approved_fpr=$(python3 -c 'import json; print(json.load(open("/keys/descriptor.json"))["openpgp_fingerprint"])')
	mkdir -p "$arrived"
	mkdir -m 0700 /tmp/arrived-gnupg
	gpg --homedir /tmp/arrived-gnupg --batch --import /keys/openpgp-secret.asc
	for digest in sha256 sha512; do
		cp -- "$unsigned"/*.rpm "$arrived/"
		rpmsign --addsign --key-id "$approved_fpr" --define '_openpgp_sign gpg' --define '_gpg_path /tmp/arrived-gnupg' \
			--define "_gpg_digest_algo ${digest}" "$arrived"/*.rpm
		before=$(sha256sum "$arrived"/*.rpm)
		python3 "$signer" --rpm "$arrived"/*.rpm
		[[ "$(sha256sum "$arrived"/*.rpm)" == "$before" ]] || fail "a ${digest} signature of the repository key was not kept"
	done
	gpgconf --homedir /tmp/arrived-gnupg --kill all
	rm -rf /tmp/arrived-gnupg
	cp -- "$unsigned"/*.rpm "$arrived/"
	with_foreign_key python3 "$signer" --rpm "$arrived"/*.rpm
	before=$(sha256sum "$arrived"/*.rpm)
	rc=0
	python3 "$signer" --rpm "$arrived"/*.rpm 2>/tmp/arrived.err || rc=$?
	[[ "$rc" -eq 1 && "$(sha256sum "$arrived"/*.rpm)" == "$before" ]] ||
		fail "an rpm signed by another key exited ${rc} (want 1), or was signed over"
	grep -q 'does not verify with the repository key' /tmp/arrived.err || fail "the other key's signature was not named"
	printf 'test-rpm-repository: an rpm signed by the repository key is kept; one signed by another key is refused\n'

	local tampered=/work/cases/tampered
	copy_tree "$signed" "$tampered"
	rm -rf "$tampered/repodata" "$tampered/checksums.txt"
	python3 - "$tampered" <<'PY'
import pathlib, sys
paths = sorted(pathlib.Path(sys.argv[1]).glob("*.rpm"))
if len(paths) != 1:
    raise SystemExit("expected one rpm to tamper")
data = bytearray(paths[0].read_bytes())
if not data:
    raise SystemExit("rpm is empty")
data[-1] ^= 0x01
paths[0].write_bytes(data)
PY
	python3 "$renderer" render --repo "$tampered"
	reset_package "$rpm_file"
	rc=0
	bash "$client" --inside --repo "$tampered" --gpgkey /keys/openpgp-public.asc --expect refuse || rc=$?
	[[ "$rc" -eq 0 ]] || fail "tampered rpm was not refused (client exit ${rc})"
	printf 'tampered\trefused\n' | tee -a "$results"

	# RPM-04: the rpm is signed by a second disposable key; repomd is signed by
	# the approved key. DNF5 holds only the approved key.
	local foreign_rpm=/work/cases/foreign-key-rpm
	mkdir -p "$foreign_rpm"
	cp -- "$rpm_file" "$foreign_rpm/"
	rpmsign --delsign "$foreign_rpm"/*.rpm || true
	with_foreign_key python3 "$signer" --rpm "$foreign_rpm"/*.rpm
	python3 "$renderer" render --repo "$foreign_rpm"
	python3 "$renderer" verify --repo "$foreign_rpm" --public-key /keys/openpgp-public.asc
	reset_package "$rpm_file"
	rc=0
	bash "$client" --inside --repo "$foreign_rpm" --gpgkey /keys/openpgp-public.asc --expect refuse || rc=$?
	[[ "$rc" -eq 0 ]] || fail "rpm signed by a foreign key was not refused (client exit ${rc})"
	printf 'foreign-key-rpm\trefused\n' | tee -a "$results"

	local bad=/work/cases/bad-asc
	copy_tree "$signed" "$bad"
	printf 'not a signature\n' >"$bad/repodata/repomd.xml.asc"
	reset_package "$rpm_file"
	rc=0
	bash "$client" --inside --repo "$bad" --gpgkey /keys/openpgp-public.asc --expect refuse || rc=$?
	[[ "$rc" -eq 0 ]] || fail "bad repomd.xml.asc was not refused (client exit ${rc})"
	printf 'bad-repomd-asc\trefused\n' | tee -a "$results"

	local missing=/work/cases/missing-asc
	copy_tree "$signed" "$missing"
	rm -f "$missing/repodata/repomd.xml.asc"
	reset_package "$rpm_file"
	rc=0
	bash "$client" --inside --repo "$missing" --gpgkey /keys/openpgp-public.asc --expect refuse || rc=$?
	[[ "$rc" -eq 0 ]] || fail "missing repomd.xml.asc was not refused (client exit ${rc})"
	printf 'missing-repomd-asc\trefused\n' | tee -a "$results"

	# RPM-04: the rpm is signed by the approved key; repomd.xml.asc is made by a
	# second disposable key. DNF5 holds only the approved key.
	local foreign_md=/work/cases/foreign-key-repomd
	copy_tree "$signed" "$foreign_md"
	with_foreign_key python3 "$renderer" render --repo "$foreign_md"
	rc=0
	python3 "$renderer" verify --repo "$foreign_md" --public-key /keys/openpgp-public.asc \
		>/dev/null 2>/tmp/foreign-md-verify.err || rc=$?
	[[ "$rc" -eq 1 ]] || fail "foreign-key repomd was not refused by the verifier with the approved key (exit ${rc})"
	reset_package "$rpm_file"
	rc=0
	bash "$client" --inside --repo "$foreign_md" --gpgkey /keys/openpgp-public.asc --expect refuse || rc=$?
	[[ "$rc" -eq 0 ]] || fail "repomd signed by a foreign key was not refused (client exit ${rc})"
	printf 'foreign-key-repomd\trefused\n' | tee -a "$results"

	local wrong=/work/cases/wrong-hash
	copy_tree "$signed" "$wrong"
	python3 - "$wrong" <<'PY'
import pathlib, sys
repo = pathlib.Path(sys.argv[1]) / "repodata"
# The file names begin with a hash, so "the first one" was any of them. An install always loads primary.
matches = sorted(path for path in repo.iterdir() if path.name.endswith("primary.xml.gz"))
if len(matches) != 1:
    raise SystemExit("expected one primary metadata file to alter")
data = bytearray(matches[0].read_bytes())
data[0] ^= 0x01
matches[0].write_bytes(data)
PY
	rc=0
	python3 "$renderer" verify --repo "$wrong" >/dev/null 2>/tmp/wrong-verify.err || rc=$?
	[[ "$rc" -eq 1 ]] || fail "wrong metadata hash was not refused by the verifier (exit ${rc})"
	reset_package "$rpm_file"
	rc=0
	bash "$client" --inside --repo "$wrong" --gpgkey /keys/openpgp-public.asc --expect refuse || rc=$?
	[[ "$rc" -eq 0 ]] || fail "wrong metadata hash was not refused by dnf5 (client exit ${rc})"
	printf 'wrong-hash\trefused\n' | tee -a "$results"

	local unnamed=/work/cases/unnamed
	copy_tree "$signed" "$unnamed"
	printf 'x\n' >"$unnamed/repodata/not-named.xml.gz"
	rc=0
	python3 "$renderer" verify --repo "$unnamed" >/dev/null 2>/tmp/unnamed-verify.err || rc=$?
	[[ "$rc" -eq 1 ]] || fail "unnamed metadata was not refused (exit ${rc})"
	printf 'unnamed-metadata\trefused\n' | tee -a "$results"

	reset_package "$rpm_file"
	rc=0
	mkdir -p /work/client-out
	bash "$client" --inside --repo "$signed" --gpgkey /keys/openpgp-public.asc --expect install \
		--out-dir /work/client-out || rc=$?
	[[ "$rc" -eq 0 ]] || fail "valid transaction did not install (client exit ${rc})"
	rc=0
	bash "$client" --check-repo-info /work/client-out/repo-info.json || rc=$?
	[[ "$rc" -eq 0 ]] || fail "the valid transaction's effective gpg checks are not both true (exit ${rc})"
	printf 'valid\tinstalled\n' | tee -a "$results"
	# The base image has no cmp (diffutils); compare in bash.
	local expected_results
	expected_results=$(printf '%s\n' "${QUALIFY_CASES[@]}")
	[[ "$(<"$results")" == "$expected_results" ]] ||
		fail "case-results.tsv is not exactly the ${#QUALIFY_CASES[@]} required lines"
	printf 'test-rpm-repository: Fedora 44 cases passed\n'
}

# The publisher's RPM path. The release rpms and the noarch policy rpm
# (checksums.txt already authenticated by the caller) are checked again here,
# each signed once with the repository key, and rendered into
# OUT/<channel>/rpm/<arch> for stable and security, each tree serving that
# arch's olivares rpm and olivares-selinux: rpm-md, repomd.xml.asc and
# delivery.json, each verified against the reviewed public key. Everything runs in the tools image, by ID,
# with TOOL_NEVRAS enforced, --network none, as the caller's uid. The key
# policy is S3's: a production descriptor needs no latch, and
# OLIVARES_PACKAGE_REPO_TEST_ONLY=1 is forwarded only when the caller set it.
RPM_ARCHES=(amd64:x86_64 arm64:aarch64)
RPM_CHANNELS=(stable security)
# The product's SELinux policy package, served in every arch tree (package_repository_lib.POLICY_PACKAGE).
POLICY_PACKAGE=olivares-selinux
DOCUMENTS_PACKAGE=olivares-documents
APPLIANCE_BASE_PACKAGE=olivares-appliance-base
APPLIANCE_POLICY_PACKAGE=olivares-appliance-selinux

# policy_asset VERSION: the release file name of the policy package.
policy_asset() {
	printf '%s_%s_linux_noarch.rpm\n' "$POLICY_PACKAGE" "$1"
}

appliance_base_asset() {
	printf '%s_%s_linux_amd64.rpm\n' "$APPLIANCE_BASE_PACKAGE" "$1"
}

# appliance_policy_asset VERSION INVENTORY: the Server release's file name, or in the paired shape the
# publication's own build's (package_repository_lib.inventory_asset_name).
appliance_policy_asset() {
	local build=linux
	[[ "$2" == community-paired ]] && build=community
	printf '%s_%s_%s_noarch.rpm\n' "$APPLIANCE_POLICY_PACKAGE" "$1" "$build"
}

# use_inventory NAME: the rpm arches of package_repository_lib.INVENTORIES[NAME]. The candidate
# inventory (a release candidate's amd64 rpm, for a private staging repository) is signed only
# with a test key, so it requires the test latch.
use_inventory() {
	case "$1" in
	release) RPM_ARCHES=(amd64:x86_64 arm64:aarch64) ;;
	community-paired) RPM_ARCHES=(amd64:x86_64 arm64:aarch64) ;;
	community-release) RPM_ARCHES=(amd64:x86_64 arm64:aarch64) ;;
	candidate)
		[[ "${OLIVARES_PACKAGE_REPO_TEST_ONLY:-}" == 1 ]] ||
			blind "the candidate inventory is signed only with a test key (OLIVARES_PACKAGE_REPO_TEST_ONLY)"
		RPM_ARCHES=(amd64:x86_64)
		;;
	*) blind "unknown package inventory: $1" ;;
	esac
}

# documents_assets INVENTORY VERSION: the names of the release's olivares-documents rpms, one line per rpm arch; none for a
# release from before that package (package_repository_lib.inventory_entries).
documents_assets() {
	python3 -B - "$root/scripts" "$1" "$2" <<'PY' || blind "cannot read the inventory $1 of $2"
import sys

sys.path.insert(0, sys.argv[1])
from package_repository_lib import DOCUMENTS_PACKAGE, inventory_asset_name, inventory_entries

for name, arch, fmt in inventory_entries(sys.argv[3], sys.argv[2]):
    if name == DOCUMENTS_PACKAGE and fmt == "rpm":
        print(inventory_asset_name(sys.argv[3], arch, fmt, name))
PY
}

publish_rpm() {
	local assets="" server_assets="" server_checksums="" version="" out="" public_key="" image="" work="" inventory=release existing_rpm_dir="" previous_dir=""
	local image_id=""
	# shellcheck disable=SC1090
	source "$client"
	image="$FEDORA_44_IMAGE"
	while [[ "$#" -gt 0 ]]; do
		case "$1" in
		--inventory) inventory="${2:-}"; shift 2 ;;
		--assets) assets="${2:-}"; shift 2 ;;
		--server-assets) server_assets="${2:-}"; shift 2 ;;
		--server-checksums) server_checksums="${2:-}"; shift 2 ;;
		--existing-rpm-dir) existing_rpm_dir="${2:-}"; shift 2 ;;
		--previous-dir) previous_dir="${2:-}"; shift 2 ;;
		--version) version="${2:-}"; shift 2 ;;
		--out) out="${2:-}"; shift 2 ;;
		--public-key) public_key="${2:-}"; shift 2 ;;
		--image) image="${2:-}"; shift 2 ;;
		--tools-image) image_id="${2:-}"; shift 2 ;;
		--work) work="${2:-}"; shift 2 ;;
		*) blind "unknown publish argument: $1" ;;
		esac
	done
	use_inventory "$inventory"
	release_tag "$version" >/dev/null || exit 2
	[[ "$assets" == /* && -d "$assets" && -f "$assets/checksums.txt" ]] || blind "--assets must hold checksums.txt"
	if [[ -n "$server_assets" ]]; then
		[[ "$server_assets" == /* && -d "$server_assets" ]] || blind "--server-assets must be an absolute directory"
		[[ -n "$server_checksums" ]] || server_checksums="$server_assets/SHA256SUMS-server"
		[[ "$server_checksums" == /* && -f "$server_checksums" ]] || blind "--server-checksums must be an existing absolute file"
	else
		server_assets="$assets"
		server_checksums="$assets/checksums.txt"
	fi
	if [[ -n "$existing_rpm_dir" ]]; then
		[[ "$existing_rpm_dir" == /* && -d "$existing_rpm_dir" && ! -L "$existing_rpm_dir" ]] ||
			blind "--existing-rpm-dir must be an existing absolute directory"
	fi
	[[ -z "$previous_dir" || ( "$previous_dir" == /* && -d "$previous_dir" && ! -L "$previous_dir" ) ]] ||
		blind "--previous-dir must be an existing absolute directory"
	[[ "$out" == /* && ! -e "$out" && -d "$(dirname -- "$out")" ]] || blind "--out must be a new absolute path"
	local descriptor="${OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE:-}"
	local secret="${OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE:-}"
	local passphrase="${OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE:-}"
	[[ "$descriptor" == /* && -f "$descriptor" && "$secret" == /* && -f "$secret" ]] || blind "key descriptor or secret is absent"
	[[ "$public_key" == /* && -f "$public_key" ]] || blind "--public-key must be an absolute file"
	[[ -z "$passphrase" || ( "$passphrase" == /* && -f "$passphrase" ) ]] || blind "the passphrase file is absent"
	case "$image" in
	*@sha256:*) ;;
	*) blind "image is not pinned by digest" ;;
	esac
	# With the production key on this host nothing is downloaded or built any more.
	[[ "$image_id" =~ ^sha256:[0-9a-f]{64}$ || ( -z "$image_id" && -n "${OLIVARES_PACKAGE_REPO_TEST_ONLY:-}" ) ]] ||
		blind "--tools-image must be the image ID that --build-tools wrote before the key was on this host"
	command -v docker >/dev/null 2>&1 || blind "docker is absent"
	local pair asset documents
	documents=$(documents_assets "$inventory" "$version") || exit 2
	if [[ -n "$work" ]]; then
		[[ "$work" == /* && ! -e "$work" && -d "$(dirname -- "$work")" ]] || blind "--work must be a new absolute path"
		mkdir -m 0700 -- "$work"
	else
		work=$(scratch_dir)
	fi
	PUBLISH_WORK="$work"
	mkdir -p "$work/input" "$work/out" "$work/tmp"
	for asset in $(for pair in "${RPM_ARCHES[@]}"; do printf 'olivares_%s_linux_%s.rpm\n' "$version" "${pair%%:*}"; done) \
		$documents "$(policy_asset "$version")"; do
		check_release_sha256 "$assets/checksums.txt" "$assets/$asset" "$asset"
		cp -- "$assets/$asset" "$work/input/"
	done
	local appliance_assets=()
	case "$inventory" in
	release) appliance_assets=("$(appliance_base_asset "$version")" "$(appliance_policy_asset "$version" "$inventory")") ;;
	community-paired) appliance_assets=("$(appliance_policy_asset "$version" "$inventory")") ;;
	esac
	for asset in "${appliance_assets[@]}"; do
		check_release_sha256 "$server_checksums" "$server_assets/$asset" "$asset"
		cp -- "$server_assets/$asset" "$work/input/"
	done
	local extra_inside_args=()
	if [[ -n "$existing_rpm_dir" ]]; then
		mkdir -p "$work/existing"
		local existing_file
		for existing_file in "$existing_rpm_dir"/*.rpm; do
			[[ -e "$existing_file" ]] || continue
			[[ -f "$existing_file" && ! -L "$existing_file" ]] ||
				fail "existing rpm is not a regular file: $(basename -- "$existing_file")"
			cp -- "$existing_file" "$work/existing/"
		done
		extra_inside_args=(--existing-rpm-dir /work/existing)
	fi
	if [[ -n "$previous_dir" ]]; then
		mkdir -p "$work/previous"
		cp -- "$previous_dir"/*.rpm "$work/previous/" || blind "--previous-dir holds no rpm"
		extra_inside_args+=(--previous-dir /work/previous)
	fi
	if [[ -z "$image_id" ]]; then
		timeout 300 docker pull "$image"
		image_id=$(prepare_tools_image "$image" "$work/tools.iid") || exit
	fi
	check_tool_identity "$image_id" "$work/tool-identity.txt"
	if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
		{
			printf 'rpm tools image `%s` from `%s`\n\n' "$image_id" "$image"
			sed 's/^/- /' "$work/tool-identity.txt"
		} >>"$GITHUB_STEP_SUMMARY"
	fi
	# Only the four files the step needs, each read-only: never the key
	# directory, which also holds the APK private key.
	local key_env=(
		--env OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE=/keys/descriptor.json
		--env OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE=/keys/openpgp-secret.asc
		--volume "${descriptor}:/keys/descriptor.json:ro"
		--volume "${secret}:/keys/openpgp-secret.asc:ro"
		--volume "${public_key}:/keys/public.asc:ro"
	)
	[[ -z "$passphrase" ]] || key_env+=(
		--env OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE=/keys/passphrase
		--volume "${passphrase}:/keys/passphrase:ro"
	)
	[[ -z "${OLIVARES_PACKAGE_REPO_TEST_ONLY:-}" ]] || key_env+=(--env OLIVARES_PACKAGE_REPO_TEST_ONLY="$OLIVARES_PACKAGE_REPO_TEST_ONLY")
	# --init: bash is not PID 1, so the TERM that timeout forwards stops the step.
	timeout 1200 docker run --init --rm --network none --security-opt no-new-privileges \
		--user "$(id -u):$(id -g)" "${key_env[@]}" --env TMPDIR=/work/tmp \
		--volume "${root}:/src:ro" --volume "${work}:/work" \
		"$image_id" bash /src/scripts/test-rpm-repository.sh --inside-publish-rpm \
		--input /work/input --out /work/out --public-key /keys/public.asc --version "$version" \
		--inventory "$inventory" "${extra_inside_args[@]}"
	docker rmi "$image_id" >/dev/null 2>&1 || true
	mv -- "$work/out" "$out"
	cleanup_publish_work
	printf 'test-rpm-repository: S3 rpm trees for %s at %s\n' "${RPM_CHANNELS[*]}" "$out"
}

# One authenticated checksums.txt line must name the asset, and match it.
check_release_sha256() {
	python3 - "$@" <<'PY'
import hashlib
import sys
from pathlib import Path

checksums, rpm_file, name = sys.argv[1:]
expected = [
    parts[0]
    for parts in (line.split() for line in Path(checksums).read_text(encoding="utf-8").splitlines())
    if len(parts) == 2 and parts[1].lstrip("*") == name
]
if len(expected) != 1 or len(expected[0]) != 64:
    print(f"test-rpm-repository: refused — checksums.txt has no single sha256 line for {name}", file=sys.stderr)
    raise SystemExit(1)
path = Path(rpm_file)
if not path.is_file() or path.stat().st_size == 0:
    print(f"test-rpm-repository: refused — {name} is missing or zero bytes", file=sys.stderr)
    raise SystemExit(1)
if hashlib.sha256(path.read_bytes()).hexdigest() != expected[0].lower():
    print(f"test-rpm-repository: refused — {name} does not match published checksums.txt", file=sys.stderr)
    raise SystemExit(1)
PY
}

# Verify that an already-published signed RPM keeps the exact header+payload body
# of the authenticated release asset before reusing it untouched (preventing
# non-deterministic rpmsign timestamps from colliding with immutable R2 objects).
# An SELinux policy that did not change may be the file an earlier release published.
check_existing_rpm_body() {
	python3 - "$signer" "$1" "$2" <<'PY'
import importlib.util
import sys
from pathlib import Path

signer_path, release_rpm, existing_rpm = sys.argv[1:]
spec = importlib.util.spec_from_file_location("rpm_payload_sign", signer_path)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)
release_body = mod.rpm_body(Path(release_rpm).read_bytes(), Path(release_rpm).name)
existing_body = mod.rpm_body(Path(existing_rpm).read_bytes(), Path(existing_rpm).name)
sys.path.insert(0, str(Path(signer_path).parent))
from package_repository_lib import is_policy_built_again

if existing_body != release_body and not is_policy_built_again(Path(existing_rpm).read_bytes(), Path(release_rpm).read_bytes()):
    print(
        f"test-rpm-repository: refused — existing signed RPM {Path(existing_rpm).name} payload differs from authenticated release asset",
        file=sys.stderr,
    )
    raise SystemExit(1)
PY
}

# Top-level helper for inside_publish_rpm so container_commands resolves it as an internal shell function.
# Sets STAGED_NEEDS_SIGN=0 when an already-published signed RPM was verified and reused, else 1.
stage_rpm_for_sign() {
	local name="$1" input_dir="$2" existing_dir="$3" signed_dir="$4" pub_key="$5"
	if [[ -n "$existing_dir" && -f "$existing_dir/$name" ]]; then
		check_existing_rpm_body "$input_dir/$name" "$existing_dir/$name"
		cp -- "$existing_dir/$name" "$signed_dir/$name"
		python3 "$signer" --verify-with "$pub_key" --rpm "$signed_dir/$name" >/dev/null
		printf 'test-rpm-repository: reused already-published signed RPM unchanged: %s\n' "$name"
		STAGED_NEEDS_SIGN=0
		return 0
	fi
	cp -- "$input_dir/$name" "$signed_dir/$name"
	STAGED_NEEDS_SIGN=1
}

# Inside the tools image (or under the fixture's stub tools): sign each release
# rpm and the policy rpm once (reusing any already-published signed RPMs supplied
# via --existing-rpm-dir after proving payload identity and pinned signature),
# then render and verify one rpm-md tree per channel and arch.
inside_publish_rpm() {
	local input="" out="" public_key="" version="" inventory=release existing_rpm_dir="" previous_dir=""
	while [[ "$#" -gt 0 ]]; do
		case "$1" in
		--inventory) inventory="${2:-}"; shift 2 ;;
		--input) input="${2:-}"; shift 2 ;;
		--out) out="${2:-}"; shift 2 ;;
		--public-key) public_key="${2:-}"; shift 2 ;;
		--version) version="${2:-}"; shift 2 ;;
		--existing-rpm-dir) existing_rpm_dir="${2:-}"; shift 2 ;;
		--previous-dir) previous_dir="${2:-}"; shift 2 ;;
		*) blind "unknown inside publish argument: $1" ;;
		esac
	done
	use_inventory "$inventory"
	[[ -d "$input" && -d "$out" && -f "$public_key" ]] || blind "inside publish mounts are absent"
	[[ -z "$existing_rpm_dir" || -d "$existing_rpm_dir" ]] || blind "existing rpm mount is absent: ${existing_rpm_dir}"
	[[ -z "$previous_dir" || -d "$previous_dir" ]] || blind "previous release mount is absent: ${previous_dir}"
	release_tag "$version" >/dev/null || exit 2
	command -v python3 >/dev/null 2>&1 || blind "python3 is absent from the tools image; TOOL_NEVRAS pins it"
	local fingerprint
	fingerprint=$(python3 -c 'import json, os; print(json.load(open(os.environ["OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE"]))["openpgp_fingerprint"])') ||
		blind "the key descriptor has no fingerprint"
	local pair asset docs_asset documents arch identity rc channel dir policy app_base app_policy policy_evr app_policy_evr STAGED_NEEDS_SIGN
	local signed="$input/signed" served=() to_sign=()
	local render_flags=(--shared-repo)
	[[ "$inventory" == candidate ]] && render_flags+=(--allow-candidate)
	[[ "$inventory" == community-release ]] && render_flags+=(--allow-community-only)
	[[ "$inventory" == community-paired ]] && render_flags+=(--policy-pair-only)
	mkdir -p "$signed"
	documents=$(documents_assets "$inventory" "$version") || exit 2

	policy=$(policy_asset "$version")
	[[ -f "$input/$policy" ]] || blind "policy rpm is absent: ${policy}"
	stage_rpm_for_sign "$policy" "$input" "$existing_rpm_dir" "$signed" "$public_key"
	[[ "$STAGED_NEEDS_SIGN" -eq 1 ]] && to_sign+=(--rpm "$signed/$policy")
	identity=$(rpm -qp --qf '%{NAME} %{VERSION} %{ARCH}\n' "$signed/$policy") || blind "rpm cannot read ${policy}"
	[[ "$identity" == "${POLICY_PACKAGE} "*" noarch" ]] || fail "${policy} is '${identity}', want '${POLICY_PACKAGE} VERSION noarch'"
	policy_evr=$(rpm -qp --qf '%{EPOCH}:%{VERSION}-%{RELEASE}\n' "$signed/$policy") || blind "rpm cannot read EVR of ${policy}"
	app_base=""
	app_policy=""
	if [[ "$inventory" == release ]]; then
		app_base=$(appliance_base_asset "$version")
		[[ -f "$input/$app_base" ]] || fail "appliance base rpm is absent: ${app_base}"
		stage_rpm_for_sign "$app_base" "$input" "$existing_rpm_dir" "$signed" "$public_key"
		[[ "$STAGED_NEEDS_SIGN" -eq 1 ]] && to_sign+=(--rpm "$signed/$app_base")
		identity=$(rpm -qp --qf '%{NAME} %{VERSION} %{ARCH}\n' "$signed/$app_base") || blind "rpm cannot read ${app_base}"
		[[ "$identity" == "${APPLIANCE_BASE_PACKAGE} ${version} x86_64" ]] ||
			fail "${app_base} is '${identity}', want '${APPLIANCE_BASE_PACKAGE} ${version} x86_64'"
	fi
	if [[ "$inventory" == release || "$inventory" == community-paired ]]; then
		app_policy=$(appliance_policy_asset "$version" "$inventory")
		[[ -f "$input/$app_policy" ]] || fail "appliance policy rpm is absent: ${app_policy}"
		stage_rpm_for_sign "$app_policy" "$input" "$existing_rpm_dir" "$signed" "$public_key"
		[[ "$STAGED_NEEDS_SIGN" -eq 1 ]] && to_sign+=(--rpm "$signed/$app_policy")
		identity=$(rpm -qp --qf '%{NAME} %{VERSION} %{ARCH}\n' "$signed/$app_policy") || blind "rpm cannot read ${app_policy}"
		[[ "$identity" == "${APPLIANCE_POLICY_PACKAGE} "*" noarch" ]] ||
			fail "${app_policy} is '${identity}', want '${APPLIANCE_POLICY_PACKAGE} VERSION noarch'"
		app_policy_evr=$(rpm -qp --qf '%{EPOCH}:%{VERSION}-%{RELEASE}\n' "$signed/$app_policy") ||
			blind "rpm cannot read EVR of ${app_policy}"
		[[ "$policy_evr" == "$app_policy_evr" ]] ||
			fail "${APPLIANCE_POLICY_PACKAGE} EVR (${app_policy_evr}) differs from ${POLICY_PACKAGE} EVR (${policy_evr})"
	fi
	for pair in "${RPM_ARCHES[@]}"; do
		asset="olivares_${version}_linux_${pair%%:*}.rpm"
		docs_asset="olivares-documents_${version}_linux_${pair%%:*}.rpm"
		arch="${pair##*:}"
		[[ -f "$input/$asset" ]] || blind "release rpm is absent: ${asset}"
		stage_rpm_for_sign "$asset" "$input" "$existing_rpm_dir" "$signed" "$public_key"
		[[ "$STAGED_NEEDS_SIGN" -eq 1 ]] && to_sign+=(--rpm "$signed/$asset")
		identity=$(rpm -qp --qf '%{NAME} %{VERSION} %{ARCH}\n' "$signed/$asset") || blind "rpm cannot read ${asset}"
		[[ "$identity" == "olivares ${version} ${arch}" ]] || fail "${asset} is '${identity}', want 'olivares ${version} ${arch}'"
		[[ -n "$documents" ]] || continue
		[[ -f "$input/$docs_asset" ]] || blind "documents rpm is absent: ${docs_asset}"
		stage_rpm_for_sign "$docs_asset" "$input" "$existing_rpm_dir" "$signed" "$public_key"
		[[ "$STAGED_NEEDS_SIGN" -eq 1 ]] && to_sign+=(--rpm "$signed/$docs_asset")
		identity=$(rpm -qp --qf '%{NAME} %{VERSION} %{ARCH}\n' "$signed/$docs_asset") || blind "rpm cannot read ${docs_asset}"
		[[ "$identity" == "${DOCUMENTS_PACKAGE} ${version} ${arch}" ]] || fail "${docs_asset} is '${identity}', want '${DOCUMENTS_PACKAGE} ${version} ${arch}'"
	done
	if [[ "${#to_sign[@]}" -gt 0 ]]; then
		rc=0
		python3 "$signer" "${to_sign[@]}" || rc=$?
		[[ "$rc" -eq 0 ]] || exit "$rc"
	fi
	for channel in "${RPM_CHANNELS[@]}"; do
		for pair in "${RPM_ARCHES[@]}"; do
			asset="olivares_${version}_linux_${pair%%:*}.rpm"
			docs_asset="olivares-documents_${version}_linux_${pair%%:*}.rpm"
			arch="${pair##*:}"
			dir="$out/$channel/rpm/${arch}"
			mkdir -p "$dir"
			cp -- "$signed/$asset" "$dir/$asset"
			cp -- "$signed/$policy" "$dir/$policy"
			local expect_flags=(--expect-package olivares --expect-package "$POLICY_PACKAGE")
			local tree_rpms=("$dir/$asset" "$dir/$policy")
			if [[ -n "$documents" ]]; then
				cp -- "$signed/$docs_asset" "$dir/$docs_asset"
				expect_flags+=(--expect-package "$DOCUMENTS_PACKAGE")
				tree_rpms+=("$dir/$docs_asset")
			fi
			if [[ -n "$app_base" && "$arch" == x86_64 ]]; then
				cp -- "$signed/$app_base" "$dir/$app_base"
				expect_flags+=(--expect-package "$APPLIANCE_BASE_PACKAGE")
				tree_rpms+=("$dir/$app_base")
			fi
			if [[ -n "$app_policy" && "$arch" == x86_64 ]]; then
				cp -- "$signed/$app_policy" "$dir/$app_policy"
				expect_flags+=(--expect-package "$APPLIANCE_POLICY_PACKAGE")
				tree_rpms+=("$dir/$app_policy")
			fi
			# The previous release's rpms go in as the channel serves them, signed when they were published.
			if [[ -n "$previous_dir" ]]; then
				local previous_rpm kept=""
				for previous_rpm in "$previous_dir"/*.rpm; do
					identity=$(rpm -qp --qf '%{NAME} %{VERSION} %{ARCH}\n' "$previous_rpm") || blind "rpm cannot read ${previous_rpm##*/}"
					[[ "${identity##* }" == "$arch" ]] || continue
					cp -- "$previous_rpm" "$dir/"
					expect_flags+=(--previous-rpm "${previous_rpm##*/}")
					tree_rpms+=("$dir/${previous_rpm##*/}")
					kept=yes
				done
				[[ -n "$kept" ]] || fail "the previous release has no ${arch} rpm"
			fi
			python3 "$renderer" render --repo "$dir" "${render_flags[@]}" "${expect_flags[@]}"
			python3 "$renderer" verify-delivery --repo "$dir" --fingerprint "$fingerprint" \
				--public-key "$public_key" "${render_flags[@]}" "${expect_flags[@]}"
			served+=("${tree_rpms[@]}")
		done
	done
	# R3-m1: every served rpm's header signature, checked with the reviewed
	# public key alone (not the key the signer exported from its secret).
	python3 "$signer" --verify-with "$public_key" "${served[@]/#/--rpm=}"
}

# Test support only: the inside publish path with stub Fedora tools and real
# gpg, so the publisher batteries can hold a genuine S3 tree without a
# container. It refuses to run without OLIVARES_PACKAGE_REPO_TEST_ONLY=1.
fixture_publish_tree() {
	local assets="" version="" key_dir="" out="" inventory=release existing_rpm_dir="" previous_dir=""
	while [[ "$#" -gt 0 ]]; do
		case "$1" in
		--inventory) inventory="${2:-}"; shift 2 ;;
		--assets) assets="${2:-}"; shift 2 ;;
		--version) version="${2:-}"; shift 2 ;;
		--key-dir) key_dir="${2:-}"; shift 2 ;;
		--out) out="${2:-}"; shift 2 ;;
		--existing-rpm-dir) existing_rpm_dir="${2:-}"; shift 2 ;;
		--previous-dir) previous_dir="${2:-}"; shift 2 ;;
		*) blind "unknown fixture argument: $1" ;;
		esac
	done
	[[ "${OLIVARES_PACKAGE_REPO_TEST_ONLY:-}" == 1 ]] || blind "the fixture tree requires OLIVARES_PACKAGE_REPO_TEST_ONLY=1"
	use_inventory "$inventory"
	[[ "$assets" == /* && "$key_dir" == /* && "$out" == /* && ! -e "$out" ]] || blind "fixture paths must be absolute and --out new"
	local bin work pair tool asset documents
	documents=$(documents_assets "$inventory" "$version") || exit 2
	bin=$(scratch_dir)
	work=$(scratch_dir)
	write_stub_tools "$bin"
	rm -f -- "$bin/gpg"
	ln -s "$(command -v gpg)" "$bin/gpg"
	ln -s "$(command -v gpgconf)" "$bin/gpgconf"
	for tool in bash cp dirname mkdir; do
		ln -s "$(command -v "$tool")" "$bin/$tool"
	done
	mkdir -p "$work/input" "$out"
	for pair in "${RPM_ARCHES[@]}"; do
		cp -- "$assets/olivares_${version}_linux_${pair%%:*}.rpm" "$work/input/"
	done
	for asset in $documents "$(policy_asset "$version")"; do
		cp -- "$assets/$asset" "$work/input/"
	done
	if [[ "$inventory" == release || "$inventory" == community-paired ]]; then
		local app_base app_policy
		app_base=$(appliance_base_asset "$version")
		app_policy=$(appliance_policy_asset "$version" "$inventory")
		[[ "$inventory" == release && -f "$assets/$app_base" ]] && cp -- "$assets/$app_base" "$work/input/"
		[[ -f "$assets/$app_policy" ]] && cp -- "$assets/$app_policy" "$work/input/"
	fi
	local extra_args=()
	if [[ -n "$existing_rpm_dir" ]]; then
		extra_args=(--existing-rpm-dir "$existing_rpm_dir")
	fi
	[[ -z "$previous_dir" ]] || extra_args+=(--previous-dir "$previous_dir")
	# A child process, so errexit holds inside it whatever the caller's context.
	local rc=0
	STUB_LOG="$bin/calls.jsonl" STUB_RPMSIGN_REAL_GPG=1 PATH="$bin" \
		OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE="$key_dir/descriptor.json" \
		OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE="$key_dir/openpgp-secret.asc" \
		bash "$root/scripts/test-rpm-repository.sh" --inside-publish-rpm --input "$work/input" --out "$out" \
		--public-key "$key_dir/openpgp-public.asc" --version "$version" --inventory "$inventory" "${extra_args[@]}" || rc=$?
	rm -rf -- "$bin" "$work"
	return "$rc"
}

qualify() {
	local rpms=() image=""
	# shellcheck disable=SC1090
	source "$client"
	image="$FEDORA_44_IMAGE"
	while [[ "$#" -gt 0 ]]; do
		case "$1" in
		--rpm) rpms+=("${2:-}"); shift 2 ;;
		--image) image="${2:-}"; shift 2 ;;
		*) blind "unknown qualify argument: $1" ;;
		esac
	done
	[[ "${#rpms[@]}" -ge 1 ]] || blind "--qualify requires --rpm"
	[[ "${OLIVARES_PACKAGE_REPO_TEST_ONLY:-}" == "1" ]] || blind "OLIVARES_PACKAGE_REPO_TEST_ONLY=1 is required"
	local descriptor="${OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE:-}"
	local secret="${OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE:-}"
	[[ "$descriptor" == /* && -f "$descriptor" ]] || blind "descriptor file is absent"
	[[ "$secret" == /* && -f "$secret" ]] || blind "OpenPGP secret file is absent"
	[[ "$(dirname -- "$descriptor")" == "$(dirname -- "$secret")" ]] || blind "key files must share one directory"
	case "$image" in
	*@sha256:*) ;;
	*) blind "image is not pinned by digest" ;;
	esac
	command -v docker >/dev/null 2>&1 || blind "docker is absent"
	local work key_dir image_id rpm_file
	work=$(scratch_dir)
	mkdir -p "$work/input" "$work/tmp"
	local item
	for item in "${rpms[@]}"; do
		[[ "$item" == /* && -f "$item" ]] || blind "rpm is not an absolute file"
		cp -- "$item" "$work/input/"
	done
	rpm_file=$(find "$work/input" -maxdepth 1 -type f -name '*.rpm' | head -n 1)
	[[ -n "$rpm_file" ]] || blind "no rpm was copied"
	key_dir=$(dirname -- "$secret")
	local foreign_fpr approved_fpr
	approved_fpr=$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["openpgp_fingerprint"])' "$descriptor")
	foreign_fpr=$(make_test_key "$work/foreign-key")
	[[ "$foreign_fpr" != "$approved_fpr" ]] || blind "the foreign test key has the approved fingerprint"
	timeout 300 docker pull "$image"
	image_id=$(prepare_tools_image "$image" "$work/tools.iid") || exit
	check_tool_identity "$image_id" "$work/tool-identity.txt"
	if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
		{
			printf 'tools image `%s` from `%s`\n\n' "$image_id" "$image"
			sed 's/^/- /' "$work/tool-identity.txt"
		} >>"$GITHUB_STEP_SUMMARY"
	fi
	timeout 900 docker run --rm --network none \
		--security-opt no-new-privileges \
		--env OLIVARES_PACKAGE_REPO_TEST_ONLY=1 \
		--env OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE=/keys/descriptor.json \
		--env OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE=/keys/openpgp-secret.asc \
		--env TMPDIR=/work/tmp \
		--volume "${root}:/src:ro" \
		--volume "${key_dir}:/keys:ro" \
		--volume "${work}/foreign-key:/foreign-keys:ro" \
		--volume "${work}:/work" \
		"$image_id" \
		bash /src/scripts/test-rpm-repository.sh --inside-qualify --rpm "/work/input/$(basename -- "$rpm_file")"
	docker rmi "$image_id" >/dev/null 2>&1 || true
}

main() {
	local command="${1:-}"
	if [[ "$#" -gt 0 ]]; then
		shift
	fi
	case "$command" in
	--self-test | "") self_test ;;
	--fetch-release) fetch_release "$@" ;;
	--qualify) qualify "$@" ;;
	--inside-qualify) inside_qualify "$@" ;;
	--publish-rpm) publish_rpm "$@" ;;
	--build-tools) build_tools "$@" ;;
	--pin-tools) pin_tools "$@" ;;
	--inside-publish-rpm) inside_publish_rpm "$@" ;;
	--fixture-publish-tree) fixture_publish_tree "$@" ;;
	--container-commands)
		container_commands "${1:-$0}" "${2:-$client}" "${3:-$signer}" "${4:-$renderer}" "${5:-all}"
		;;
	-h | --help)
		printf '%s\n' "usage: test-rpm-repository.sh --self-test | --fetch-release VERSION ABS_DIR | --qualify --rpm ABS" \
			"       | --publish-rpm --assets ABS --version MAJOR.MINOR --public-key ABS --out ABS [--image DIGEST] [--tools-image ID]" \
			"         [--inventory release|community-paired|community-release|candidate]  (candidate: amd64 only, test key only)" \
			"       | --build-tools ABS_IIDFILE | --pin-tools" \
			"       | --fixture-publish-tree --assets ABS --version MAJOR.MINOR --key-dir ABS --out ABS (test key only)" \
			"         [--inventory release|community-paired|community-release|candidate]"
		;;
	*) blind "unknown command: $command" ;;
	esac
}

main "$@"
