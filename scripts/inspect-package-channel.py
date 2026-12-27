#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Inspect the live package channel before rendering and staging.

Supports idempotent multi-run publication of a single release version:
  - Run 1 (Server release absent or draft): live channel carries an older
    version (or is empty) -> returns action=publish with zero reused RPMs.
  - Run 2 (Server release now published): live channel carries the same
    version's Community packages -> verifies already-published signed RPMs
    against the authenticated release assets and pinned OpenPGP key (both
    payload and OpenPGP header signature), exports them to --existing-rpm-out
    for byte-identical reuse, and returns action=publish so only the missing
    Server RPMs are freshly signed and added.
  - Run 3 (or any repeat run once the desired package set is already live):
    proves the entire live channel is whole and matches this exact release
    (manifests, APT Release/Packages/Packages.gz, APK APKINDEX.tar.gz entries,
    RPM repomd.xml/primary/filelists/other/delivery.json/checksums.txt, RPM
    OpenPGP header signatures, root keys/user files, .inventory.sha256, and
    folder pages) -> returns action=noop so nothing is rewritten on R2 and
    signing keys do not need to be decrypted.
  - Every run: the release before this one stays in the indexes, so a host can go
    back to it by version. Its olivares and olivares-documents packages are read
    from the live channel at the paths and digests the signed manifest records and
    exported to --previous-out. A repeat run keeps the same previous release.
    With --keep-previous false it leaves the indexes, for a release that must not
    be offered any more, and a repeat run does not bring it back.
  - Every run: an SELinux policy package that did not change keeps the file the
    channel serves. Each release builds it again under the same version and
    release; the served file is exported to --existing-rpm-out under this
    release's file name. A policy that changed and kept its number is refused.
  - Refuses (exit 1) on downgrade from full release to community-release,
    tampered immutable packages or keys, corrupted/foreign/missing RPM OpenPGP
    header signatures, invalid metadata signatures, or internally contradictory
    signed metadata.
  - Exits 2 (COULD NOT LOOK) on transport/HTTP errors (other than 404) or any
    HTTP 3xx redirect.
"""

from __future__ import annotations

import argparse
import base64
import bz2
import gzip
import hashlib
import html
import io
import json
import lzma
import os
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from pathlib import Path

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from package_repository_lib import (
    APPLIANCE_BASE_PACKAGE,
    APPLIANCE_POLICY_PACKAGE,
    POLICY_PACKAGE,
    PREVIOUS_RELEASE_FILE,
    PUBLISHED_CHANNEL_INVENTORIES,
    ContractError,
    Package,
    UnmeasurableError,
    _parse_rpm_header,
    apt_by_hash_path,
    check_previous_release,
    digest_file,
    gzip_members,
    is_policy_built_again,
    load_previous_release,
    load_release_packages,
    manifest_record_tree_arch,
    package_record_version,
    parse_rpm,
    previous_record_specs,
    published_record_specs,
    release_key,
    rpm_tree_arches,
    rpm_tree_packages,
)


RPM_LEAD_MAGIC = b"\xed\xab\xee\xdb"
RPM_LEAD_SIZE = 96
RPM_HEADER_MAGIC = b"\x8e\xad\xe8\x01"
KEY_SCHEMA = "olivares.ai/package-repository-key/v1"
KEY_PURPOSE = "apt-rpm-apk-repository-metadata"
MANIFEST_SCHEMA = "olivares.ai/package-repositories/v1"
RPM_DELIVERY_SCHEMA = "olivares.ai/rpm-delivery/v1"
DELIVERY_FIELDS = {"schema", "key_fingerprint", "repomd_sha256", "repomd_asc_sha256", "packages"}
DELIVERY_PACKAGE_FIELDS = {"name", "nevra", "arch", "file", "sha256"}
RPM_STANDARD_TYPES = ("primary", "filelists", "other")
CHANNELS = ("stable", "security")
GPG_AGENT_SOCKET = "/S.gpg-agent.browser"
SUN_PATH_MAX = 107
CANONICAL_ORIGIN = "https://packages.olivares.ai"
REPO_TEMPLATE = Path(__file__).resolve().parent.parent / "packaging/repositories/dnf-repo.template"
RPM_KEY_PATH = "/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository"
APK_KEY_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._+-]*\.rsa\.pub$")
FINGERPRINT_RE = re.compile(r"^[0-9A-F]{40}$")
SHA256_RE = re.compile(r"^[0-9a-f]{64}$")
HASHES = {
    "sha256": hashlib.sha256,
    "sha384": hashlib.sha384,
    "sha512": hashlib.sha512,
    "sha1": hashlib.sha1,
}
OPENERS = (
    (b"\x1f\x8b", gzip.decompress),
    (b"BZh", bz2.decompress),
    (b"\xfd7zXZ\x00", lzma.decompress),
)
MAX_OPEN_BYTES = 256 * 1024 * 1024


def fail(message: str) -> "NoReturn":
    raise ContractError(message)


def blind(message: str) -> "NoReturn":
    raise UnmeasurableError(message)


def require_tool(name: str) -> str:
    path = shutil.which(name)
    if not path:
        blind(f"required tool is unavailable: {name}")
    return path


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def rpm_body_bytes(data: bytes, label: str) -> bytes:
    """Bytes after the 96-byte lead and padded signature header (header + payload)."""
    if len(data) < RPM_LEAD_SIZE + 16 or data[:4] != RPM_LEAD_MAGIC:
        fail(f"{label} has no RPM lead")
    if data[RPM_LEAD_SIZE : RPM_LEAD_SIZE + 4] != RPM_HEADER_MAGIC:
        fail(f"{label} has no RPM signature header")
    count = int.from_bytes(data[RPM_LEAD_SIZE + 8 : RPM_LEAD_SIZE + 12], "big")
    size = int.from_bytes(data[RPM_LEAD_SIZE + 12 : RPM_LEAD_SIZE + 16], "big")
    end = RPM_LEAD_SIZE + 16 + 16 * count + size
    end += (8 - end % 8) % 8
    if end > len(data):
        fail(f"{label} signature header runs past end of file")
    return data[end:]


def rpm_nevra(package: Package) -> str:
    epoch = "" if str(package.epoch) in ("", "0") else f"{package.epoch}:"
    return f"{package.name}-{epoch}{package.version}-{package.release}.{package.arch}"


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    """Never follow HTTP 3xx redirects; raise HTTPError so every 3xx fails closed."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class LiveSource:
    """Read-only accessor for either an HTTPS origin or a local published tree."""

    def __init__(self, *, origin: str | None = None, live_dir: Path | None = None, allow_local_http: bool = False) -> None:
        if (origin is None) == (live_dir is None):
            blind("choose exactly one of --origin or --live-dir")
        self.origin: str | None = None
        self.live_dir: Path | None = None
        if origin is not None:
            parsed = urllib.parse.urlparse(origin)
            if parsed.scheme == "https" and parsed.netloc:
                self.origin = origin.rstrip("/")
            elif allow_local_http and parsed.scheme == "http" and parsed.hostname in ("127.0.0.1", "localhost", "::1"):
                self.origin = origin.rstrip("/")
            else:
                blind(f"unsupported live channel origin: {origin!r}")
        else:
            assert live_dir is not None
            if not live_dir.is_absolute() or not live_dir.is_dir() or live_dir.is_symlink():
                blind(f"--live-dir must be an existing absolute directory: {live_dir}")
            self.live_dir = live_dir
        self._cache: dict[str, tuple[int, bytes]] = {}
        self._opener = urllib.request.build_opener(_NoRedirectHandler())

    def read_once(self, relative: str) -> tuple[int, bytes]:
        """get, without keeping the bytes in memory afterwards."""
        clean = relative.lstrip("/")
        kept = clean in self._cache
        result = self.get(clean)
        if not kept:
            del self._cache[clean]
        return result

    def get(self, relative: str) -> tuple[int, bytes]:
        clean = relative.lstrip("/")
        if clean in self._cache:
            return self._cache[clean]
        if self.live_dir is not None:
            lookup = f"{clean}index.html" if clean.endswith("/") else clean
            target = (self.live_dir / lookup).resolve()
            root = self.live_dir.resolve()
            if root != target and root not in target.parents:
                blind(f"unsafe relative path: {relative}")
            if not target.exists():
                result = (404, b"")
            elif target.is_symlink() or not target.is_file():
                fail(f"live path is not a regular file: {clean}")
            else:
                result = (200, target.read_bytes())
            self._cache[clean] = result
            return result
        assert self.origin is not None
        url = f"{self.origin}/{clean}"
        req = urllib.request.Request(
            url,
            method="GET",
            headers={"User-Agent": "olivares-package-publish-inspect", "Cache-Control": "no-cache"},
        )
        try:
            with self._opener.open(req, timeout=120) as resp:
                status = int(resp.status)
                if 300 <= status < 400:
                    blind(f"refusing HTTP {status} redirect from live channel for {url}")
                result = (status, resp.read())
        except urllib.error.HTTPError as exc:
            code = int(exc.code)
            if code == 404:
                result = (404, b"")
            elif 300 <= code < 400:
                blind(f"refusing HTTP {code} redirect from live channel for {url}")
            else:
                blind(f"live channel answered HTTP {code} for {url}")
        except (urllib.error.URLError, TimeoutError, OSError) as exc:
            blind(f"live channel read failed for {url}: {exc}")
        if result[0] not in (200, 404):
            blind(f"live channel answered unexpected HTTP {result[0]} for {url}")
        self._cache[clean] = result
        return result


class PinnedKeyVerifier:
    def __init__(self, openpgp_key: Path, apk_key: Path | None = None) -> None:
        self.gpg = require_tool("gpg")
        self.openssl = require_tool("openssl")
        self.apk_key: Path | None = apk_key
        self._tmp: tempfile.TemporaryDirectory[str] | None = None
        for base in (os.environ.get("TMPDIR") or tempfile.gettempdir(), "/tmp"):
            if not os.path.isdir(base):
                continue
            cand = tempfile.TemporaryDirectory(prefix="ic-", dir=base)
            home = Path(cand.name) / "g"
            if len(os.fsencode(home)) + len(GPG_AGENT_SOCKET) <= SUN_PATH_MAX:
                self._tmp = cand
                self.scratch = Path(cand.name)
                self.home = home
                break
            cand.cleanup()
        if self._tmp is None:
            blind(f"no TMPDIR or /tmp path leaves room for gpg-agent socket ({SUN_PATH_MAX} bytes)")
        self.home.mkdir(mode=0o700)
        imp = subprocess.run(
            [self.gpg, "--homedir", str(self.home), "--batch", "--no-autostart", "--import", str(openpgp_key)],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            check=False,
        )
        listed = subprocess.run(
            [self.gpg, "--homedir", str(self.home), "--batch", "--no-autostart", "--with-colons", "--list-keys"],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        lines = listed.stdout.decode("utf-8", "replace").splitlines()
        pub_count = sum(1 for line in lines if line.startswith("pub:"))
        fprs = [
            line.split(":")[9]
            for line in lines
            if line.startswith("fpr:") and len(line.split(":")) > 9
        ]
        if imp.returncode != 0 or listed.returncode != 0 or pub_count != 1 or not fprs:
            blind("could not import a single pinned OpenPGP public key")
        self.fingerprint = fprs[0]

    def close(self) -> None:
        gpgconf = shutil.which("gpgconf")
        if gpgconf and getattr(self, "home", None) and self.home.is_dir():
            subprocess.run(
                [gpgconf, "--homedir", str(self.home), "--kill", "gpg-agent"],
                stdin=subprocess.DEVNULL,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                check=False,
            )
        if self._tmp is not None:
            self._tmp.cleanup()
            self._tmp = None

    def set_apk_key_bytes(self, data: bytes) -> Path:
        dest = self.scratch / "pinned-apk.rsa.pub"
        dest.write_bytes(data)
        self.apk_key = dest
        return dest

    def export_minimal_gpg(self) -> bytes:
        out_p = self.scratch / "olivares-packages.gpg"
        res = subprocess.run(
            [
                self.gpg, "--homedir", str(self.home), "--batch", "--no-autostart", "--yes",
                "--export-options", "export-minimal", "--output", str(out_p),
                "--export", self.fingerprint,
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            check=False,
        )
        if res.returncode != 0 or not out_p.is_file():
            blind("could not export binary OpenPGP public key from pinned anchor")
        return out_p.read_bytes()

    def _has_pinned_validsig(self, status_bytes: bytes) -> bool:
        for line in status_bytes.decode("utf-8", "replace").splitlines():
            parts = line.split()
            if len(parts) >= 12 and parts[0] == "[GNUPG:]" and parts[1] == "VALIDSIG":
                if parts[11] == self.fingerprint or parts[2] == self.fingerprint:
                    return True
        return False

    def verify_detached(self, sig_bytes: bytes, data_bytes: bytes) -> bool:
        sig_p = self.scratch / "s.sig"
        dat_p = self.scratch / "d.bin"
        sig_p.write_bytes(sig_bytes)
        dat_p.write_bytes(data_bytes)
        res = subprocess.run(
            [
                self.gpg, "--homedir", str(self.home), "--batch", "--no-autostart",
                "--status-fd", "1", "--verify", str(sig_p), str(dat_p),
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        return res.returncode == 0 and self._has_pinned_validsig(res.stdout)

    def verify_clearsigned(self, signed_bytes: bytes, expected_plain: bytes) -> bool:
        in_p = self.scratch / "in.asc"
        out_p = self.scratch / "out.bin"
        if out_p.exists():
            out_p.unlink()
        in_p.write_bytes(signed_bytes)
        res = subprocess.run(
            [
                self.gpg, "--homedir", str(self.home), "--batch", "--no-autostart",
                "--yes", "--status-fd", "1", "--output", str(out_p), "--decrypt", str(in_p),
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        return (
            res.returncode == 0
            and self._has_pinned_validsig(res.stdout)
            and out_p.is_file()
            and out_p.read_bytes() == expected_plain
        )

    def verify_apkindex(self, apkindex_bytes: bytes, apk_key_name: str) -> str | None:
        if self.apk_key is None or not self.apk_key.is_file():
            return None
        try:
            members = gzip_members(apkindex_bytes)
            if len(members) != 2:
                return None
            with tarfile.open(fileobj=io.BytesIO(members[0][1]), mode="r:") as archive:
                sigs = archive.getmembers()
                if len(sigs) != 1 or sigs[0].name != f".SIGN.RSA256.{apk_key_name}" or not sigs[0].isfile():
                    return None
                extracted = archive.extractfile(sigs[0])
                if extracted is None:
                    return None
                sig_bytes = extracted.read()
        except (ContractError, tarfile.TarError, OSError):
            return None
        subj_p = self.scratch / "apk.unsigned"
        sig_p = self.scratch / "apk.sig"
        subj_p.write_bytes(members[1][0])
        sig_p.write_bytes(sig_bytes)
        res = subprocess.run(
            [
                self.openssl, "dgst", "-sha256", "-verify", str(self.apk_key),
                "-signature", str(sig_p), str(subj_p),
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        if res.returncode != 0:
            return None
        try:
            with tarfile.open(fileobj=io.BytesIO(members[1][1]), mode="r:") as archive:
                idx_members = [m for m in archive.getmembers() if m.name == "APKINDEX" and m.isfile()]
                if len(idx_members) != 1:
                    return None
                extracted = archive.extractfile(idx_members[0])
                if extracted is None:
                    return None
                return extracted.read().decode("utf-8", "strict")
        except (tarfile.TarError, UnicodeError, OSError):
            return None

    def verify_rpm_header_signature(self, data: bytes, label: str) -> None:
        """Verify RPM lead integrity, header digests, and OpenPGP signature packets against the pinned key."""
        if len(data) < RPM_LEAD_SIZE + 16 or data[:4] != RPM_LEAD_MAGIC:
            fail(f"{label} has no RPM lead")
        if data[4:6] != b"\x03\x00" or data[6:8] != b"\x00\x00":
            fail(f"{label} RPM lead has unexpected format or type bytes")
        if data[78:80] != b"\x00\x05":
            fail(f"{label} RPM lead signature type is not the header-style one (5)")
        if data[80:96] != b"\x00" * 16:
            fail(f"{label} RPM lead reserved bytes are non-zero (possible header tampering)")
        name_field = data[10:76]
        nul_pos = name_field.find(0)
        if nul_pos <= 0:
            fail(f"{label} RPM lead name is empty or unterminated")
        if any(byte < 0x20 or byte >= 0x7F for byte in name_field[:nul_pos]):
            fail(f"{label} RPM lead name contains non-printable bytes")
        if any(byte != 0 for byte in name_field[nul_pos:]):
            fail(f"{label} RPM lead name padding contains non-zero bytes")

        sig_tags, sig_end = _parse_rpm_header(data, RPM_LEAD_SIZE)
        header_start = (sig_end + 7) & ~7
        if header_start > len(data):
            fail(f"{label} signature header runs past end of file")
        if data[sig_end:header_start] != b"\x00" * (header_start - sig_end):
            fail(f"{label} signature header alignment padding is non-zero")
        _, header_end = _parse_rpm_header(data, header_start)
        header_bytes = data[header_start:header_end]
        body_bytes = data[header_start:]

        sha256_tag = sig_tags.get(273)
        if sha256_tag is not None:
            if not isinstance(sha256_tag, str) or sha256_tag.lower() != sha256_bytes(header_bytes):
                fail(f"{label} RPM SHA256HEADER tag disagrees with main header bytes")
        sha1_tag = sig_tags.get(269)
        if sha1_tag is not None:
            if not isinstance(sha1_tag, str) or sha1_tag.lower() != hashlib.sha1(header_bytes).hexdigest():
                fail(f"{label} RPM SHA1HEADER tag disagrees with main header bytes")
        md5_tag = sig_tags.get(1004)
        if md5_tag is not None:
            if not isinstance(md5_tag, bytes) or md5_tag != hashlib.md5(body_bytes).digest():
                fail(f"{label} RPM MD5 signature tag disagrees with header+payload bytes")

        signatures: list[tuple[str, bytes, bytes]] = []
        for tag_id, tag_name in ((268, "RSAHEADER"), (267, "DSAHEADER")):
            raw_sig = sig_tags.get(tag_id)
            if raw_sig is not None:
                if not isinstance(raw_sig, bytes) or not raw_sig:
                    fail(f"{label} RPM {tag_name} tag is malformed")
                signatures.append((tag_name, raw_sig, header_bytes))
        openpgp_tag = sig_tags.get(278)
        if openpgp_tag is not None:
            items = [openpgp_tag] if isinstance(openpgp_tag, str) else openpgp_tag
            if not isinstance(items, list) or not items:
                fail(f"{label} RPM OPENPGP tag is malformed")
            for idx, entry in enumerate(items):
                if not isinstance(entry, str) or not entry.strip():
                    fail(f"{label} RPM OPENPGP entry {idx} is malformed")
                try:
                    decoded = base64.b64decode("".join(entry.split()), validate=True)
                except ValueError:
                    fail(f"{label} RPM OPENPGP entry {idx} is invalid base64")
                signatures.append((f"OPENPGP[{idx}]", decoded, header_bytes))
        for tag_id, tag_name in ((1002, "SIGPGP"), (1005, "SIGGPG")):
            raw_sig = sig_tags.get(tag_id)
            if raw_sig is not None:
                if not isinstance(raw_sig, bytes) or not raw_sig:
                    fail(f"{label} RPM {tag_name} tag is malformed")
                signatures.append((tag_name, raw_sig, body_bytes))

        if not signatures:
            fail(f"{label} carries no OpenPGP signature in its RPM signature header")
        for tag_name, sig_packet, subject in signatures:
            if not self.verify_detached(sig_packet, subject):
                fail(f"{label} RPM {tag_name} OpenPGP signature failed verification against pinned key {self.fingerprint}")


def load_key_descriptor(path: Path) -> dict[str, str]:
    if not path.is_file() or path.is_symlink():
        blind(f"--key-descriptor is missing, not regular, or is a symlink: {path}")
    try:
        descriptor = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, UnicodeError, json.JSONDecodeError) as exc:
        fail(f"key descriptor is not readable JSON: {exc}")
    required = {
        "schema",
        "purpose",
        "environment",
        "openpgp_fingerprint",
        "apk_public_key_name",
        "apk_public_key_sha256",
    }
    if not isinstance(descriptor, dict) or set(descriptor) != required:
        fail("key descriptor fields are not exact")
    if descriptor["schema"] != KEY_SCHEMA or descriptor["purpose"] != KEY_PURPOSE:
        fail("key descriptor has unexpected schema or purpose")
    if descriptor["environment"] not in ("test", "preprod", "production"):
        fail("key descriptor environment is invalid")
    if not FINGERPRINT_RE.fullmatch(str(descriptor["openpgp_fingerprint"])):
        fail("key descriptor openpgp_fingerprint is invalid")
    if not APK_KEY_RE.fullmatch(str(descriptor["apk_public_key_name"])):
        fail("key descriptor apk_public_key_name is unsafe")
    if not SHA256_RE.fullmatch(str(descriptor["apk_public_key_sha256"])):
        fail("key descriptor apk_public_key_sha256 is invalid")
    return {k: str(v) for k, v in descriptor.items()}


def canonical_rpm_paths(package: Package, arches: list[str]) -> list[str]:
    paths: list[str] = []
    for channel in CHANNELS:
        for arch in arches:
            if package.arch == arch or (
                package.arch == "noarch"
                and not (package.name == APPLIANCE_POLICY_PACKAGE and arch != "x86_64")
            ):
                paths.append(f"{channel}/rpm/{arch}/{package.source_name}")
    return paths


def canonical_path(channel: str, package: Package, tree_arch: str) -> str:
    """Where CHANNEL serves PACKAGE; an rpm is in the tree of TREE_ARCH."""
    if package.format == "deb":
        return f"{channel}/apt/pool/main/o/olivares/{package.source_name}"
    if package.format == "apk":
        return f"{channel}/apk/{package.arch}/{package.name}-{package.version}.apk"
    return f"{channel}/rpm/{tree_arch}/{package.source_name}"


def in_channel(row: dict[str, object], channel: str) -> dict[str, object]:
    """ROW of a stable or security manifest as the manifest of CHANNEL has it."""
    return {**row, "repo_path": f"{channel}/{str(row['repo_path']).split('/', 1)[1]}"}


def _previous_in_manifest(
    channel: str, manifest: dict[str, object], version: str
) -> tuple[str, list[dict[str, object]]] | None:
    """The release before VERSION that CHANNEL's live, signed MANIFEST names: its own release, or the one it keeps."""
    live = str(manifest.get("version"))
    if release_key(live) > release_key(version):
        fail(f"live {channel} channel already publishes {live}; a channel never moves back to {version}")
    if live == version:
        kept = manifest.get("previous")
        return None if kept is None else check_previous_release(version, channel, kept)
    wanted = {(spec.format, spec.asset) for spec in previous_record_specs(live)}
    rows = manifest.get("packages")
    return check_previous_release(
        version,
        channel,
        {
            "version": live,
            "packages": [
                row
                for row in (rows if isinstance(rows, list) else [])
                if isinstance(row, dict) and (row.get("format"), row.get("asset")) in wanted
            ],
        },
    )


def take_previous_release(
    source: LiveSource,
    verifier: PinnedKeyVerifier,
    manifests: dict[str, dict[str, object] | None],
    version: str,
    out: Path,
    keep: bool,
) -> tuple[str, list[dict[str, object]], list[Package]] | None:
    """Write to OUT the release the channels published before VERSION, as they serve it, or None if there is none.

    The two channels name the same one, except after a promotion that did not finish: the newest is taken then. A file
    that neither channel serves any more leaves nothing to go back to, and must not hold VERSION; one that is not the
    file its signed manifest records is refused.

    Without KEEP there is none either, and a channel that already publishes VERSION alone stays so: a repeated run does
    not offer again a release that was left out.
    """
    alone = not keep
    named: dict[str, list[dict[str, object]]] = {}
    for channel in CHANNELS:
        manifest = manifests[channel]
        found = _previous_in_manifest(channel, manifest, version) if manifest is not None else None
        if found is None:
            alone = alone or manifest is not None
            continue
        rows = sorted((in_channel(row, "stable") for row in found[1]), key=lambda row: str(row["repo_path"]))
        if named.setdefault(found[0], rows) != rows:
            fail(f"the live stable and security manifests record different packages of {found[0]}")
    if alone or not named:
        return None
    previous_version = max(named, key=release_key)
    rows = named[previous_version]
    if out.exists() or out.is_symlink():
        blind(f"the previous release needs a new directory: {out}")
    out.mkdir(parents=True, mode=0o700)
    for row in rows:
        asset = str(row["asset"])
        for channel in CHANNELS:
            path = str(in_channel(row, channel)["repo_path"])
            status, data = source.read_once(path)
            if status == 200:
                break
        else:
            print(f"inspect-package-channel: the live channel no longer serves {asset} of {previous_version}", file=sys.stderr)
            shutil.rmtree(out)
            return None
        if (sha256_bytes(data), len(data)) != (row["sha256"], row["size"]):
            fail(f"live {path} is not the file its signed manifest records")
        if row["format"] == "rpm":
            verifier.verify_rpm_header_signature(data, f"live {path}")
        (out / asset).write_bytes(data)
        (out / asset).chmod(0o644)
    (out / PREVIOUS_RELEASE_FILE).write_text(
        json.dumps({"version": previous_version, "packages": rows}, indent=2, sort_keys=True) + "\n", encoding="utf-8"
    )
    _, packages = load_previous_release(out, version)
    tree_arch = {str(row["asset"]): manifest_record_tree_arch("stable", row) for row in rows}
    for row, package in zip(rows, packages):
        if row["repo_path"] != canonical_path("stable", package, tree_arch[package.source_name]):
            fail(f"the live channel serves {package.source_name} at an unexpected path: {row['repo_path']}")
    return previous_version, rows, packages


def take_served_policy(
    source: LiveSource,
    verifier: PinnedKeyVerifier,
    manifests: dict[str, dict[str, object] | None],
    package: Package,
) -> bytes | None:
    """The file a channel serves as this version and release of the policy PACKAGE, or None if it serves another one.

    Its file name is of the release that built it, so the signed manifests are read by package and not by path.
    """
    evr = (package.epoch, package.version, package.release)
    missing: list[str] = []
    for channel in CHANNELS:
        manifest = manifests[channel]
        rows = manifest.get("packages") if manifest is not None else None
        for row in rows if isinstance(rows, list) else []:
            if not (isinstance(row, dict) and row.get("format") == "rpm" and str(row.get("asset")).startswith(f"{package.name}_")):
                continue
            path = str(row.get("repo_path"))
            status, data = source.read_once(path)
            if status == 404:
                if row.get("version") == f"{package.version}-{package.release}":
                    missing.append(path)
                continue
            if (sha256_bytes(data), len(data)) != (row.get("sha256"), row.get("size")):
                fail(f"live {path} is not the file its signed manifest records")
            verifier.verify_rpm_header_signature(data, f"live {path}")
            held = verifier.scratch / "served-policy.rpm"
            held.write_bytes(data)
            served = parse_rpm(
                held,
                dict(source_name=str(row["asset"]), source_path=held, format="rpm", asset_arch="noarch",
                     sha256=str(row["sha256"]), size=len(data)),
            )
            if served.name != package.name or (served.epoch, served.version, served.release) != evr:
                continue
            if not is_policy_built_again(data, package.source_path.read_bytes()):
                fail(
                    f"{package.name} {package.version}-{package.release} changed and kept its number: the live channel serves "
                    f"another package as {path}; a changed policy needs a new release number"
                )
            return data
    for path in missing:
        print(
            f"inspect-package-channel: the live {path} answers 404, so nothing shows whether {package.name} "
            f"{package.version}-{package.release} changed; this release's own build is published",
            file=sys.stderr,
        )
    return None


def expected_user_files(key_asc: str, origin: str = CANONICAL_ORIGIN) -> dict[str, bytes]:
    block = "".join(f" {line}\n" if line else " .\n" for line in key_asc.strip().splitlines())
    sources = f"Types: deb\nURIs: {origin}/stable/apt\nSuites: stable\nComponents: main\nSigned-By:\n{block}"
    template = REPO_TEMPLATE.read_text(encoding="utf-8")
    repo_text = "".join(f"{line}\n" for line in template.splitlines() if not line.startswith("#"))
    for k, v in (
        ("REPO_ID", "olivares"),
        ("REPO_NAME", "Olivares AI"),
        ("BASEURL", f"{origin}/stable/rpm/$basearch"),
        ("GPGKEY", f"file://{RPM_KEY_PATH}"),
    ):
        repo_text = repo_text.replace("{{" + k + "}}", v)
    return {
        "olivares.sources": sources.encode("utf-8"),
        "olivares.repo": repo_text.encode("utf-8"),
    }


def _parse_deb822_stanzas(text: str) -> list[dict[str, str]]:
    stanzas: list[dict[str, str]] = []
    for raw in re.split(r"\n\s*\n", text.strip()):
        if not raw.strip():
            continue
        fields: dict[str, str] = {}
        current = ""
        for line in raw.splitlines():
            if line.startswith((" ", "\t")):
                if not current:
                    fail("live APT Packages has an orphan continuation line")
                fields[current] += "\n" + line[1:]
                continue
            if ":" not in line:
                fail("live APT Packages has a malformed field line")
            current, value = line.split(":", 1)
            if current in fields:
                fail(f"live APT Packages duplicates field {current}")
            fields[current] = value.lstrip()
        stanzas.append(fields)
    return stanzas


def _parse_checksum_table(text: str) -> dict[str, str] | None:
    rows: dict[str, str] = {}
    lines = text.splitlines()
    if not lines:
        return None
    for line in lines:
        match = re.fullmatch(r"([0-9a-f]{64})  ([^\s].*)", line)
        if not match:
            return None
        digest, rel = match.groups()
        if rel in rows or rel.startswith("/") or ".." in Path(rel).parts:
            return None
        rows[rel] = digest
    return rows


def _local_name(tag: str) -> str:
    return tag.rsplit("}", 1)[-1]


def _child_text(element: ET.Element, name: str) -> str | None:
    for child in list(element):
        if _local_name(child.tag) == name and child.text is not None:
            return child.text.strip()
    return None


def _child_attr(element: ET.Element, name: str, attr: str) -> str | None:
    for child in list(element):
        if _local_name(child.tag) == name:
            value = child.attrib.get(attr)
            if value:
                return value
    return None


def _child_present(element: ET.Element, name: str) -> bool:
    return any(_local_name(child.tag) == name for child in list(element))


def _decompress_repodata(raw: bytes, relative: str) -> bytes:
    for magic, fn in OPENERS:
        if raw.startswith(magic):
            try:
                opened = fn(raw)
            except (OSError, EOFError, lzma.LZMAError):
                fail(f"live RPM metadata does not decompress: {relative}")
            if len(opened) > MAX_OPEN_BYTES:
                fail(f"live RPM metadata exceeds open size limit: {relative}")
            return opened
    if relative.endswith(".xml") and raw.lstrip()[:1] == b"<":
        return raw
    fail(f"live RPM metadata uses unsupported compression: {relative}")


def _check_channel_roots_for_noop(
    source: LiveSource,
    verifier: PinnedKeyVerifier,
    channel: str,
    version: str,
    packages: list[Package],
    live_rpm_digests: dict[str, str],
    live_rpm_sizes: dict[str, int],
    apk_key_name: str,
    expected_inventory: dict[str, str],
) -> bool:
    """Verify APT, APK, and RPM indexes, checksums, and bindings for CHANNEL.

    Returns True only when every index is present and binds this exact VERSION.
    Returns False when an index is absent (404) or validly signed for an older version
    (reparable by publishing). Raises ContractError (exit 1) when an HTTP 200 signed
    artifact has an invalid signature or contradicts its own signed metadata.
    """
    # --- (i) APT: Release, Release.gpg, InRelease, Packages, Packages.gz for amd64 & arm64 ---
    apt_rel_path = f"{channel}/apt/dists/{channel}/Release"
    apt_gpg_path = f"{channel}/apt/dists/{channel}/Release.gpg"
    apt_in_path = f"{channel}/apt/dists/{channel}/InRelease"
    st_rel, rel_bytes = source.get(apt_rel_path)
    st_gpg, gpg_bytes = source.get(apt_gpg_path)
    st_in, in_bytes = source.get(apt_in_path)
    if (st_rel, st_gpg, st_in) != (200, 200, 200):
        return False
    if not verifier.verify_detached(gpg_bytes, rel_bytes):
        fail(f"live {apt_gpg_path} signature failed verification against pinned key")
    if not verifier.verify_clearsigned(in_bytes, rel_bytes):
        fail(f"live {apt_in_path} signature or cleartext failed verification against pinned key")

    try:
        rel_text = rel_bytes.decode("utf-8", "strict")
    except UnicodeError:
        fail(f"live {apt_rel_path} is not valid UTF-8")
    apt_fields: dict[str, str] = {}
    apt_hashes: dict[str, tuple[str, int]] = {}
    in_hashes = False
    for line in rel_text.splitlines():
        if line == "SHA256:":
            in_hashes = True
            continue
        if in_hashes:
            match = re.fullmatch(r" ([0-9a-f]{64}) +([0-9]+) (.+)", line)
            if not match:
                fail(f"live {apt_rel_path} SHA256 section contains a malformed row")
            digest, size_s, rel_idx = match.groups()
            if rel_idx in apt_hashes:
                fail(f"live {apt_rel_path} repeats metadata path {rel_idx}")
            apt_hashes[rel_idx] = (digest, int(size_s))
        else:
            if ":" not in line:
                fail(f"live {apt_rel_path} contains a malformed header line")
            k, v = line.split(":", 1)
            apt_fields[k] = v.lstrip()
    if apt_fields.get("Suite") != channel or apt_fields.get("Codename") != channel:
        return False
    if apt_fields.get("Version") != version:
        # Validly signed by our pinned key for another version (stale root) -> repair by publishing.
        return False
    deb_pkgs_by_arch: dict[str, list[Package]] = {}
    for pkg in sorted(
        (p for p in packages if p.format == "deb"),
        key=lambda p: (p.arch, p.name, p.source_name),
    ):
        deb_pkgs_by_arch.setdefault(pkg.arch, []).append(pkg)
    deb_arches = sorted(deb_pkgs_by_arch)
    if apt_fields.get("Architectures") != " ".join(deb_arches) or apt_fields.get("Components") != "main":
        fail(f"live {apt_rel_path} for {version} has unexpected Architectures/Components")
    expected_apt_paths = {
        f"main/binary-{arch}/Packages{suffix}"
        for arch in deb_arches
        for suffix in ("", ".gz")
    }
    if set(apt_hashes) != expected_apt_paths:
        fail(f"live {apt_rel_path} for {version} does not bind exact Packages and Packages.gz paths")

    expected_inventory[apt_rel_path] = sha256_bytes(rel_bytes)
    expected_inventory[apt_gpg_path] = sha256_bytes(gpg_bytes)
    expected_inventory[apt_in_path] = sha256_bytes(in_bytes)

    for arch in deb_arches:
        arch_pkgs = {pkg.source_name: pkg for pkg in deb_pkgs_by_arch[arch]}
        plain_key = f"main/binary-{arch}/Packages"
        gz_key = f"main/binary-{arch}/Packages.gz"
        plain_rel = f"{channel}/apt/dists/{channel}/{plain_key}"
        gz_rel = f"{channel}/apt/dists/{channel}/{gz_key}"
        st_p, p_bytes = source.get(plain_rel)
        st_g, g_bytes = source.get(gz_rel)
        if st_p == 404 or st_g == 404:
            return False
        want_p_sha, want_p_size = apt_hashes[plain_key]
        want_g_sha, want_g_size = apt_hashes[gz_key]
        if len(p_bytes) != want_p_size or sha256_bytes(p_bytes) != want_p_sha:
            fail(f"live {plain_rel} disagrees with signed {apt_rel_path} for {version}")
        if len(g_bytes) != want_g_size or sha256_bytes(g_bytes) != want_g_sha:
            fail(f"live {gz_rel} disagrees with signed {apt_rel_path} for {version}")
        # A Release that sends apt to the by-hash names serves them. One published before they existed does not, and is
        # whole without them.
        if apt_fields.get("Acquire-By-Hash") == "yes":
            for index_rel, want_sha, index_bytes in ((plain_rel, want_p_sha, p_bytes), (gz_rel, want_g_sha, g_bytes)):
                by_hash_rel = apt_by_hash_path(index_rel, want_sha)
                st_h, h_bytes = source.get(by_hash_rel)
                if st_h == 404:
                    return False
                if h_bytes != index_bytes:
                    fail(f"live {by_hash_rel} disagrees with signed {apt_rel_path} for {version}")
                expected_inventory[by_hash_rel] = want_sha
        try:
            if gzip.decompress(g_bytes) != p_bytes:
                fail(f"live {gz_rel} decompressed bytes differ from {plain_rel}")
            stanzas = _parse_deb822_stanzas(p_bytes.decode("utf-8", "strict"))
        except (OSError, EOFError, UnicodeError) as exc:
            fail(f"live APT index {plain_rel}/{gz_rel} is unreadable: {exc}")
        if len(stanzas) != len(arch_pkgs):
            fail(f"live {plain_rel} for {version} must contain {len(arch_pkgs)} stanza(s), found {len(stanzas)}")
        seen_names: set[str] = set()
        for stanza in stanzas:
            asset_name = Path(stanza.get("Filename", "")).name
            if asset_name in seen_names or asset_name not in arch_pkgs:
                fail(f"live {plain_rel} stanza references unexpected or duplicate asset {asset_name!r} at {version}")
            seen_names.add(asset_name)
            pkg = arch_pkgs[asset_name]
            expected_filename = f"pool/main/o/olivares/{pkg.source_name}"
            if (
                stanza.get("Package") != pkg.name
                or stanza.get("Architecture") != pkg.arch
                or stanza.get("Version") != pkg.version
                or stanza.get("Filename") != expected_filename
                or stanza.get("SHA256") != pkg.sha256
                or stanza.get("Size") != str(pkg.size)
            ):
                fail(f"live {plain_rel} stanza does not bind {pkg.source_name} at {version}")
            expected_inventory[f"{channel}/apt/{expected_filename}"] = pkg.sha256
        expected_inventory[plain_rel] = want_p_sha
        expected_inventory[gz_rel] = want_g_sha

    # --- (ii) APK: APKINDEX.tar.gz signature + parsed APKINDEX entries per arch ---
    apks_by_arch: dict[str, dict[str, Package]] = {}
    for pkg in packages:
        if pkg.format == "apk":
            apks_by_arch.setdefault(pkg.arch, {})[pkg.version] = pkg
    for arch, apks in sorted(apks_by_arch.items()):
        idx_rel = f"{channel}/apk/{arch}/APKINDEX.tar.gz"
        st_idx, idx_bytes = source.get(idx_rel)
        if st_idx == 404:
            return False
        index_text = verifier.verify_apkindex(idx_bytes, apk_key_name)
        if index_text is None:
            fail(f"live {idx_rel} signature or archive framing failed verification against pinned APK key")
        entries_by_version: dict[str, dict[str, str]] = {}
        for block in re.split(r"\n\s*\n", index_text.strip()):
            entry: dict[str, str] = {}
            for line in block.splitlines():
                if ":" not in line:
                    fail(f"live {idx_rel} contains a malformed APKINDEX line")
                k, v = line.split(":", 1)
                entry[k] = v
            if entry.get("V", "") in entries_by_version:
                fail(f"live {idx_rel} repeats an APKINDEX entry: {entry.get('V')}")
            entries_by_version[entry.get("V", "")] = entry
        if set(entries_by_version) != set(apks):
            # Validly signed by our pinned APK key for other versions (stale index) -> repair by publishing.
            return False
        for apk_version, pkg in sorted(apks.items()):
            entry = entries_by_version[apk_version]
            if (
                entry.get("P") != pkg.name
                or entry.get("A") != pkg.arch
                or entry.get("C") != pkg.apk_control_hash
                or entry.get("S") != str(pkg.size)
            ):
                fail(f"live {idx_rel} entry does not bind {pkg.source_name} (C:/S:/A:/P:)")
            expected_inventory[canonical_path(channel, pkg, arch)] = pkg.sha256
        expected_inventory[idx_rel] = sha256_bytes(idx_bytes)

    # --- (iii) RPM: repomd.xml, repomd.xml.asc, primary/filelists/other, delivery.json, checksums.txt ---
    for arch in rpm_tree_arches(packages):
        arch_prefix = f"{channel}/rpm/{arch}"
        md_rel = f"{arch_prefix}/repodata/repomd.xml"
        sig_rel = f"{arch_prefix}/repodata/repomd.xml.asc"
        del_rel = f"{arch_prefix}/delivery.json"
        chk_rel = f"{arch_prefix}/checksums.txt"
        st_md, md_bytes = source.get(md_rel)
        st_sig, sig_bytes = source.get(sig_rel)
        if st_md == 404 or st_sig == 404:
            return False
        if not verifier.verify_detached(sig_bytes, md_bytes):
            fail(f"live {sig_rel} signature failed verification against pinned key")
        if b"<!DOCTYPE" in md_bytes.upper() or b"<!ENTITY" in md_bytes.upper():
            fail(f"live {md_rel} contains a doctype or entity declaration")
        try:
            repomd_root = ET.fromstring(md_bytes)
        except ET.ParseError as exc:
            fail(f"live {md_rel} is not well-formed XML: {exc}")
        if _local_name(repomd_root.tag) != "repomd":
            fail(f"live {md_rel} root tag is not repomd")

        entries = [el for el in list(repomd_root) if _local_name(el.tag) == "data"]
        if not entries:
            return False
        seen_types: set[str] = set()
        arch_files: dict[str, str] = {
            "repodata/repomd.xml": sha256_bytes(md_bytes),
            "repodata/repomd.xml.asc": sha256_bytes(sig_bytes),
        }
        primary_xml_bytes: bytes | None = None
        for element in entries:
            data_type = element.attrib.get("type", "")
            if not data_type or not re.fullmatch(r"[A-Za-z0-9_-]+", data_type):
                fail(f"live {md_rel} has unsafe data type {data_type!r}")
            seen_types.add(data_type)
            href = _child_attr(element, "location", "href") or ""
            if (
                not href
                or href.startswith("/")
                or "\\" in href
                or "://" in href
                or ".." in Path(href).parts
                or not href.startswith("repodata/")
            ):
                fail(f"live {md_rel} data {data_type} has unsafe location {href!r}")
            target_rel = f"{arch_prefix}/{href}"
            st_d, d_bytes = source.get(target_rel)
            if st_d == 404:
                return False
            size_text = _child_text(element, "size")
            if size_text is None or not size_text.isdigit() or len(d_bytes) != int(size_text):
                fail(f"live {target_rel} size disagrees with signed {md_rel}")
            algo = (_child_attr(element, "checksum", "type") or "").lower()
            want_chk = (_child_text(element, "checksum") or "").lower()
            if algo not in HASHES or not want_chk or HASHES[algo](d_bytes).hexdigest() != want_chk:
                fail(f"live {target_rel} checksum disagrees with signed {md_rel}")
            opened_bytes: bytes | None = None
            has_open_chk = _child_present(element, "open-checksum")
            has_open_size = _child_present(element, "open-size")
            if has_open_chk or has_open_size or data_type == "primary":
                opened_bytes = _decompress_repodata(d_bytes, href)
                if has_open_chk:
                    open_algo = (_child_attr(element, "open-checksum", "type") or "").lower()
                    open_chk = (_child_text(element, "open-checksum") or "").lower()
                    if open_algo not in HASHES or not open_chk or HASHES[open_algo](opened_bytes).hexdigest() != open_chk:
                        fail(f"live {target_rel} open-checksum disagrees with signed {md_rel}")
                if has_open_size:
                    open_size = _child_text(element, "open-size")
                    if open_size is None or not open_size.isdigit() or len(opened_bytes) != int(open_size):
                        fail(f"live {target_rel} open-size disagrees with signed {md_rel}")
            if data_type == "primary":
                primary_xml_bytes = opened_bytes
            arch_files[href] = sha256_bytes(d_bytes)

        if any(required_type not in seen_types for required_type in RPM_STANDARD_TYPES):
            return False
        if primary_xml_bytes is None:
            return False
        if b"<!DOCTYPE" in primary_xml_bytes.upper() or b"<!ENTITY" in primary_xml_bytes.upper():
            fail(f"live {arch_prefix} primary metadata contains doctype or entity declaration")
        try:
            primary_root = ET.fromstring(primary_xml_bytes)
        except ET.ParseError as exc:
            fail(f"live {arch_prefix} primary metadata is not well-formed XML: {exc}")

        served = rpm_tree_packages(packages, arch)
        primary_pkgs: dict[str, ET.Element] = {}
        for pkg_el in list(primary_root):
            if _local_name(pkg_el.tag) != "package":
                continue
            p_file = _child_attr(pkg_el, "location", "href") or ""
            if not p_file or p_file in primary_pkgs:
                fail(f"live {arch_prefix} primary metadata has a missing or duplicate package location {p_file!r}")
            primary_pkgs[p_file] = pkg_el

        if set(primary_pkgs) != {pkg.source_name for pkg in served}:
            # Validly signed repodata for another shape or other versions -> repair by publishing.
            return False

        for pkg in served:
            pkg_el = primary_pkgs[pkg.source_name]
            ver_el = next((c for c in list(pkg_el) if _local_name(c.tag) == "version"), None)
            chk_el = next((c for c in list(pkg_el) if _local_name(c.tag) == "checksum"), None)
            size_el = next((c for c in list(pkg_el) if _local_name(c.tag) == "size"), None)
            arch_val = _child_text(pkg_el, "arch") or ""
            rel_rpm = f"{arch_prefix}/{pkg.source_name}"
            if (
                ver_el is None
                or chk_el is None
                or arch_val != pkg.arch
                or int(ver_el.attrib.get("epoch", "0") or "0") != pkg.epoch
                or ver_el.attrib.get("ver") != pkg.version
                or ver_el.attrib.get("rel") != pkg.release
                or (_child_text(pkg_el, "name") or "") != pkg.name
                or chk_el.attrib.get("type") != "sha256"
                or (chk_el.text or "").strip().lower() != live_rpm_digests.get(rel_rpm)
                or (size_el is not None and size_el.attrib.get("package") != str(live_rpm_sizes.get(rel_rpm)))
            ):
                fail(f"live {arch_prefix} primary metadata does not bind {pkg.source_name} EVR/digest/size")
            arch_files[pkg.source_name] = live_rpm_digests[rel_rpm]

        # delivery.json & checksums.txt
        st_del, del_bytes = source.get(del_rel)
        st_chk, chk_bytes = source.get(chk_rel)
        if st_del == 404 or st_chk == 404:
            return False
        try:
            delivery = json.loads(del_bytes.decode("utf-8", "strict"))
        except (UnicodeError, json.JSONDecodeError):
            return False
        if (
            not isinstance(delivery, dict)
            or set(delivery) != DELIVERY_FIELDS
            or delivery["schema"] != RPM_DELIVERY_SCHEMA
            or delivery["key_fingerprint"] != verifier.fingerprint
            or delivery["repomd_sha256"] != arch_files["repodata/repomd.xml"]
            or delivery["repomd_asc_sha256"] != arch_files["repodata/repomd.xml.asc"]
        ):
            return False
        del_pkgs = delivery["packages"]
        if not isinstance(del_pkgs, list) or len(del_pkgs) != len(served):
            return False
        by_file: dict[str, dict[str, object]] = {}
        for item in del_pkgs:
            if not isinstance(item, dict) or set(item) != DELIVERY_PACKAGE_FIELDS:
                return False
            by_file[str(item["file"])] = item
        for pkg in served:
            entry = by_file.get(pkg.source_name)
            rel_rpm = f"{arch_prefix}/{pkg.source_name}"
            if (
                entry is None
                or entry["name"] != pkg.name
                or entry["nevra"] != rpm_nevra(pkg)
                or entry["arch"] != pkg.arch
                or entry["sha256"] != live_rpm_digests.get(rel_rpm)
            ):
                return False
        arch_files["delivery.json"] = sha256_bytes(del_bytes)

        try:
            parsed_chk = _parse_checksum_table(chk_bytes.decode("utf-8", "strict"))
        except UnicodeError:
            return False
        if parsed_chk != arch_files:
            return False

        for rel_under_arch, digest in arch_files.items():
            expected_inventory[f"{arch_prefix}/{rel_under_arch}"] = digest
        expected_inventory[chk_rel] = sha256_bytes(chk_bytes)

    return True


def _extract_readme_install_fragments(readme: Path) -> list[str]:
    if not readme.is_file() or readme.is_symlink():
        blind(f"--readme is missing, not regular, or is a symlink: {readme}")
    text = readme.read_text(encoding="utf-8")
    fragments: list[str] = []
    for match in re.finditer(
        r"(?m)^[^\n*]*\*\*(?P<systems>[^*\n]+)\*\*[^\n]*, from the signed package repository[^\n]*:\s*\n+```sh\n(?P<body>.*?)\n```",
        text,
        re.S,
    ):
        fragments.append(f"<h2>{html.escape(match['systems'].strip())}</h2>")
        fragments.append(f"<pre><code>{html.escape(match['body'])}</code></pre>")
    if not fragments:
        blind(f"--readme contains no signed package repository install blocks: {readme}")
    return fragments


def _check_inventory_and_folder_pages(
    source: LiveSource,
    expected_inventory: dict[str, str],
    readme: Path | None,
) -> bool:
    """Verify live .inventory.sha256 and every folder index page derived from EXPECTED_INVENTORY."""
    st_inv, inv_bytes = source.get(".inventory.sha256")
    if st_inv != 200:
        return False
    try:
        live_inventory = _parse_checksum_table(inv_bytes.decode("utf-8", "strict"))
    except UnicodeError:
        return False
    if live_inventory != expected_inventory:
        return False

    # Build the exact folder hierarchy mirrored by package-repository-index.py render.
    folders: dict[str, dict[str, object]] = {"": {"dirs": set(), "files": []}}
    for rel, sha in sorted(expected_inventory.items()):
        parts = rel.split("/")
        for depth in range(len(parts) - 1):
            parent = "/".join(parts[:depth])
            child_dir = parts[depth]
            full_dir = "/".join(parts[: depth + 1])
            folders.setdefault(parent, {"dirs": set(), "files": []})["dirs"].add(child_dir)
            folders.setdefault(full_dir, {"dirs": set(), "files": []})
        file_parent = "/".join(parts[:-1])
        folders.setdefault(file_parent, {"dirs": set(), "files": []})["files"].append((parts[-1], sha))

    readme_fragments = _extract_readme_install_fragments(readme) if readme is not None else []
    for folder in sorted(folders):
        page_key = "index.html" if folder == "" else f"{folder}/"
        st_page, page_bytes = source.get(page_key)
        if st_page != 200:
            return False
        try:
            page_text = page_bytes.decode("utf-8", "strict")
        except UnicodeError:
            return False
        if not page_text.lstrip().lower().startswith("<!doctype html>"):
            return False
        entry = folders[folder]
        for child_dir in sorted(entry["dirs"]):
            href = f'<a href="{html.escape(child_dir + "/")}">'
            if href not in page_text:
                return False
        for fname, sha in entry["files"]:
            link = f'<a href="{html.escape(fname)}">{html.escape(fname)}</a>'
            digest_tag = f"<code>{sha}</code>"
            if link not in page_text or digest_tag not in page_text:
                return False
        if folder == "":
            for frag in readme_fragments:
                if frag not in page_text:
                    return False
    return True


def inspect_channel(
    *,
    source: LiveSource,
    version: str,
    inventory: str,
    checksums: Path,
    artifact_dir: Path,
    server_checksums: Path | None,
    server_artifact_dir: Path | None,
    openpgp_key: Path,
    apk_key: Path | None,
    key_descriptor: Path | None,
    key_dir: Path | None,
    existing_rpm_out: Path | None,
    previous_out: Path | None = None,
    keep_previous: bool = True,
    readme: Path | None = None,
    user_file_origin: str = CANONICAL_ORIGIN,
) -> dict[str, object]:
    if inventory not in PUBLISHED_CHANNEL_INVENTORIES:
        blind(f"unsupported published inventory: {inventory!r}")
    if (apk_key is None) == (key_descriptor is None):
        blind("provide exactly one of --apk-key or --key-descriptor")

    packages = load_release_packages(
        checksums,
        artifact_dir,
        version,
        inventory,
        server_checksums=server_checksums,
        server_artifact_dir=server_artifact_dir,
    )
    checksums_sha = digest_file(checksums)
    arches = rpm_tree_arches(packages)
    expected_specs = published_record_specs(version, inventory)
    pkg_by_asset = {p.source_name: p for p in packages}

    descriptor = load_key_descriptor(key_descriptor) if key_descriptor is not None else None
    verifier = PinnedKeyVerifier(openpgp_key, apk_key)
    try:
        if descriptor is not None and verifier.fingerprint != descriptor["openpgp_fingerprint"]:
            fail(
                f"pinned OpenPGP key fingerprint {verifier.fingerprint} differs from "
                f"key descriptor {descriptor['openpgp_fingerprint']}"
            )

        expected_asc_bytes = (
            (key_dir / "olivares-packages.asc").read_bytes()
            if key_dir is not None
            else openpgp_key.read_bytes()
        )
        expected_gpg_bytes = (
            (key_dir / "olivares-packages.gpg").read_bytes()
            if key_dir is not None
            else verifier.export_minimal_gpg()
        )
        expected_apk_name: str | None = descriptor["apk_public_key_name"] if descriptor is not None else None
        expected_apk_sha: str | None = (
            descriptor["apk_public_key_sha256"]
            if descriptor is not None
            else digest_file(apk_key)  # type: ignore[arg-type]
        )
        expected_apk_bytes: bytes | None = apk_key.read_bytes() if apk_key is not None else None

        # Check live immutable OpenPGP key objects unconditionally: a mismatch is tampering (refuse exit 1).
        all_root_keys_live = True
        for rel, want_bytes in (
            ("olivares-packages.asc", expected_asc_bytes),
            ("keys/olivares-package-repository.asc", expected_asc_bytes),
            ("olivares-packages.gpg", expected_gpg_bytes),
        ):
            st_k, got_k = source.get(rel)
            if st_k == 404:
                all_root_keys_live = False
            elif got_k != want_bytes:
                fail(f"live immutable OpenPGP key {rel} differs from pinned key anchor")

        # Read and verify both signed channel manifests unconditionally.
        manifests: dict[str, dict[str, object] | None] = {}
        manifest_raw: dict[str, tuple[bytes, bytes]] = {}
        for channel in CHANNELS:
            st_m, m_bytes = source.get(f"{channel}/repository-manifest.json")
            st_s, s_bytes = source.get(f"{channel}/repository-manifest.json.asc")
            if st_m == 404 and st_s == 404:
                manifests[channel] = None
                continue
            if st_m != 200 or st_s != 200:
                fail(
                    f"live {channel}/repository-manifest.json and .asc are inconsistent "
                    f"(manifest HTTP {st_m}, signature HTTP {st_s})"
                )
            if not verifier.verify_detached(s_bytes, m_bytes):
                fail(f"live {channel}/repository-manifest.json signature does not verify with pinned OpenPGP key")
            try:
                parsed = json.loads(m_bytes.decode("utf-8"))
            except (UnicodeError, json.JSONDecodeError) as exc:
                fail(f"live {channel}/repository-manifest.json is malformed JSON: {exc}")
            if not isinstance(parsed, dict) or parsed.get("schema") != MANIFEST_SCHEMA:
                fail(f"live {channel}/repository-manifest.json has unexpected schema")
            manifests[channel] = parsed
            manifest_raw[channel] = (m_bytes, s_bytes)

        # What each verified manifest records for the package paths it names. A signed RPM is published
        # once and never rewritten, so a live RPM at a recorded path is that exact file or it is refused.
        signed_records: dict[str, tuple[str, object, object]] = {}
        for channel in CHANNELS:
            manifest = manifests[channel]
            records = manifest.get("packages") if manifest is not None else None
            for rec in records if isinstance(records, list) else []:
                if isinstance(rec, dict) and isinstance(rec.get("repo_path"), str):
                    signed_records[rec["repo_path"]] = (channel, rec.get("sha256"), rec.get("size"))

        # Resolve APK key name if not pinned via descriptor (from verified manifest when --apk-key is given).
        if expected_apk_name is None:
            for ch in CHANNELS:
                m = manifests[ch]
                if m is not None and isinstance(m.get("keys"), dict):
                    cand_name = str(m["keys"].get("apk_public_key_name") or "")
                    if APK_KEY_RE.fullmatch(cand_name):
                        expected_apk_name = cand_name
                        break

        # Check live immutable APK public key objects unconditionally (and load authenticated bytes in descriptor mode).
        if expected_apk_name is not None:
            for rel in (f"keys/{expected_apk_name}", expected_apk_name):
                st_ak, got_ak = source.get(rel)
                if st_ak == 404:
                    all_root_keys_live = False
                    continue
                if expected_apk_bytes is not None:
                    if got_ak != expected_apk_bytes:
                        fail(f"live immutable APK key {rel} differs from pinned APK public key")
                else:
                    assert expected_apk_sha is not None
                    if sha256_bytes(got_ak) != expected_apk_sha:
                        fail(f"live immutable APK key {rel} sha256 differs from pinned key descriptor")
                    expected_apk_bytes = got_ak
                    verifier.set_apk_key_bytes(got_ak)
        else:
            all_root_keys_live = False

        # Refuse taking a live version back to a shape with fewer packages: the Server appliance RPMs of a full
        # release, or the appliance policy of the paired shape.
        withdrawn = {
            "release": set(),
            "community-paired": {
                f"{APPLIANCE_BASE_PACKAGE}_{version}_linux_amd64.rpm",
                f"{APPLIANCE_POLICY_PACKAGE}_{version}_linux_noarch.rpm",
            },
        }
        withdrawn["community-release"] = withdrawn["community-paired"] | {
            f"{APPLIANCE_POLICY_PACKAGE}_{version}_community_noarch.rpm"
        }
        if withdrawn[inventory]:
            for channel, manifest in manifests.items():
                if manifest is None or manifest.get("version") != version:
                    continue
                live_assets = {
                    str(item.get("asset"))
                    for item in (manifest.get("packages") or [])
                    if isinstance(item, dict)
                }
                gone = sorted(live_assets & withdrawn[inventory])
                if gone:
                    fail(
                        f"live {channel} channel already publishes {', '.join(gone)}; "
                        f"refusing to downgrade to {inventory}, which does not carry it"
                    )

        # What the release before this one leaves in the indexes.
        previous = take_previous_release(
            source, verifier, manifests, version, previous_out or verifier.scratch / "previous-release", keep_previous
        )
        previous_version, previous_rows, previous_packages = previous or ("", [], [])

        # Inspect canonical RPM paths for this version: verify payload, cross-channel identity,
        # AND OpenPGP header signature under the pinned key before any reuse or noop claim.
        reused_rpms: dict[str, bytes] = {}
        live_rpm_digests: dict[str, str] = {}
        live_rpm_sizes: dict[str, int] = {}
        all_packages_already_live = True
        for pkg in packages:
            if pkg.format != "rpm":
                continue
            release_raw = pkg.source_path.read_bytes()
            release_body = rpm_body_bytes(release_raw, f"release asset {pkg.source_name}")
            first_bytes: bytes | None = None
            for rel_path in canonical_rpm_paths(pkg, arches):
                st_r, r_bytes = source.get(rel_path)
                if st_r == 404:
                    all_packages_already_live = False
                    continue
                live_body = rpm_body_bytes(r_bytes, f"live {rel_path}")
                if live_body != release_body and not is_policy_built_again(r_bytes, release_raw):
                    fail(
                        f"live immutable RPM {rel_path} payload differs from authenticated release asset "
                        f"{pkg.source_name}; refusing overwrite"
                    )
                verifier.verify_rpm_header_signature(r_bytes, f"live {rel_path}")
                # No signature or digest of an RPM covers its lead, and signing changes only the signature
                # header: the lead of a published RPM is the lead of the release asset it was signed from.
                if r_bytes[:RPM_LEAD_SIZE] != release_raw[:RPM_LEAD_SIZE]:
                    fail(
                        f"live immutable RPM {rel_path} lead differs from authenticated release asset "
                        f"{pkg.source_name}; refusing reuse"
                    )
                if first_bytes is None:
                    first_bytes = r_bytes
                elif r_bytes != first_bytes:
                    fail(
                        f"live immutable RPM {rel_path} differs across published channels/arches for {pkg.source_name}"
                    )
                live_rpm_digests[rel_path] = sha256_bytes(r_bytes)
                live_rpm_sizes[rel_path] = len(r_bytes)
            if first_bytes is None and pkg.name in (POLICY_PACKAGE, APPLIANCE_POLICY_PACKAGE):
                first_bytes = take_served_policy(source, verifier, manifests, pkg)
            if first_bytes is not None:
                reused_rpms[pkg.source_name] = first_bytes
            else:
                all_packages_already_live = False
        for rel_path, live_digest in live_rpm_digests.items():
            signed = signed_records.get(rel_path)
            if signed is not None and signed[1:] != (live_digest, live_rpm_sizes[rel_path]):
                fail(
                    f"live immutable RPM {rel_path} is not the file recorded by the signed "
                    f"{signed[0]}/repository-manifest.json (sha256 or size differs); refusing reuse"
                )

        # Inspect canonical .deb and .apk paths for this version: any live byte mismatch is tampering (refuse exit 1).
        for pkg in packages:
            if pkg.format == "rpm":
                continue
            for channel in CHANNELS:
                rel_path = canonical_path(channel, pkg, pkg.arch)
                st_p, p_bytes = source.get(rel_path)
                if st_p == 404:
                    all_packages_already_live = False
                    continue
                if len(p_bytes) != pkg.size or sha256_bytes(p_bytes) != pkg.sha256:
                    fail(
                        f"live immutable package {rel_path} differs from authenticated release asset "
                        f"{pkg.source_name}; refusing overwrite"
                    )

        # Export verified existing RPMs for untouched Run-2 reuse.
        if existing_rpm_out is not None:
            if existing_rpm_out.exists():
                if existing_rpm_out.is_symlink() or not existing_rpm_out.is_dir():
                    blind(f"--existing-rpm-out is not a regular directory: {existing_rpm_out}")
                for child in existing_rpm_out.iterdir():
                    if child.is_file() and child.suffix == ".rpm":
                        child.unlink()
            else:
                existing_rpm_out.mkdir(parents=True, mode=0o700)
            for name, payload in sorted(reused_rpms.items()):
                dest = existing_rpm_out / name
                dest.write_bytes(payload)
                dest.chmod(0o644)

        # Determine whether the entire live channel ALREADY matches this exact release (Run 3 / repeat noop).
        is_exact_noop = False
        if (
            all_packages_already_live
            and all_root_keys_live
            and expected_apk_name is not None
            and expected_apk_bytes is not None
            and expected_apk_sha is not None
            and all(manifests[ch] is not None for ch in CHANNELS)
            and all(manifests[ch].get("version") == version for ch in CHANNELS)
        ):
            is_exact_noop = True
            expected_inventory: dict[str, str] = {}
            served_rpm_digests, served_rpm_sizes = dict(live_rpm_digests), dict(live_rpm_sizes)
            for channel in CHANNELS:
                for row in previous_rows:
                    path = str(in_channel(row, channel)["repo_path"])
                    st_p, p_bytes = source.read_once(path)
                    if st_p == 404:
                        is_exact_noop = False
                    elif (sha256_bytes(p_bytes), len(p_bytes)) != (row["sha256"], row["size"]):
                        fail(f"live {path} is not the file the signed manifests record for {previous_version}")
                    elif row["format"] == "rpm":
                        served_rpm_digests[path], served_rpm_sizes[path] = str(row["sha256"]), len(p_bytes)
            for channel in CHANNELS if is_exact_noop else ():
                manifest = manifests[channel]
                assert manifest is not None
                kept = manifest.get("previous")
                if (kept is None) != (previous is None) or (
                    kept is not None
                    and (
                        kept["version"] != previous_version
                        or sorted(kept["packages"], key=lambda row: row["repo_path"])
                        != [in_channel(row, channel) for row in previous_rows]
                    )
                ):
                    is_exact_noop = False
                    break
                if manifest.get("generated_from") != {
                    "checksums": "checksums.txt",
                    "checksums_sha256": checksums_sha,
                }:
                    is_exact_noop = False
                    break
                keys_meta = manifest.get("keys")
                if not isinstance(keys_meta, dict) or keys_meta.get("openpgp_fingerprint") != verifier.fingerprint:
                    is_exact_noop = False
                    break
                if (
                    keys_meta.get("apk_public_key_name") != expected_apk_name
                    or keys_meta.get("apk_public_key_sha256") != expected_apk_sha
                ):
                    is_exact_noop = False
                    break

                # Build exact expected manifest rows from the single published shape definition.
                expected_by_path: dict[str, tuple[str, str, str, str, str]] = {}
                for spec in expected_specs:
                    pkg = pkg_by_asset[spec.asset]
                    rp = canonical_path(channel, pkg, spec.tree_arch)
                    want_ver = package_record_version(pkg)
                    expected_by_path[rp] = (spec.format, spec.asset, spec.asset_arch, spec.internal_arch, want_ver)

                live_pkgs = manifest.get("packages")
                if not isinstance(live_pkgs, list) or len(live_pkgs) != len(expected_by_path):
                    is_exact_noop = False
                    break
                live_by_path: dict[str, dict[str, object]] = {}
                for rec in live_pkgs:
                    if not isinstance(rec, dict) or not isinstance(rec.get("repo_path"), str):
                        is_exact_noop = False
                        break
                    manifest_record_tree_arch(channel, rec)
                    live_by_path[rec["repo_path"]] = rec
                if not is_exact_noop or set(live_by_path) != set(expected_by_path):
                    is_exact_noop = False
                    break

                for rp, want_tuple in expected_by_path.items():
                    rec = live_by_path[rp]
                    got_tuple = (
                        str(rec.get("format")),
                        str(rec.get("asset")),
                        str(rec.get("asset_arch")),
                        str(rec.get("internal_arch")),
                        str(rec.get("version")),
                    )
                    if got_tuple != want_tuple:
                        is_exact_noop = False
                        break
                    pkg = pkg_by_asset[want_tuple[1]]
                    if want_tuple[0] in ("apt", "apk"):
                        if rec.get("sha256") != pkg.sha256 or rec.get("size") != pkg.size:
                            is_exact_noop = False
                            break
                    elif rec.get("sha256") != live_rpm_digests.get(rp) or rec.get("size") != live_rpm_sizes.get(rp):
                        fail(
                            f"live immutable RPM {rp} is not the file recorded by the signed "
                            f"{channel}/repository-manifest.json (sha256 or size differs); refusing"
                        )
                if not is_exact_noop:
                    break

                m_bytes, s_bytes = manifest_raw[channel]
                expected_inventory[f"{channel}/repository-manifest.json"] = sha256_bytes(m_bytes)
                expected_inventory[f"{channel}/repository-manifest.json.asc"] = sha256_bytes(s_bytes)

                if not _check_channel_roots_for_noop(
                    source,
                    verifier,
                    channel,
                    version,
                    [*packages, *previous_packages],
                    served_rpm_digests,
                    served_rpm_sizes,
                    expected_apk_name,
                    expected_inventory,
                ):
                    is_exact_noop = False
                    break

            if is_exact_noop:
                expected_root_files: dict[str, bytes] = {
                    "olivares-packages.gpg": expected_gpg_bytes,
                    "olivares-packages.asc": expected_asc_bytes,
                    "keys/olivares-package-repository.asc": expected_asc_bytes,
                    f"keys/{expected_apk_name}": expected_apk_bytes,
                    expected_apk_name: expected_apk_bytes,
                }
                expected_root_files.update(
                    expected_user_files(expected_asc_bytes.decode("utf-8"), user_file_origin)
                )
                for rel, want_bytes in expected_root_files.items():
                    st_f, got_bytes = source.get(rel)
                    if st_f != 200 or got_bytes != want_bytes:
                        is_exact_noop = False
                        break
                    expected_inventory[rel] = sha256_bytes(want_bytes)

            if is_exact_noop:
                if not _check_inventory_and_folder_pages(source, expected_inventory, readme):
                    is_exact_noop = False

        if is_exact_noop:
            shape = {
                "release": "full (Community + Server)",
                "community-paired": "Community and appliance policy",
            }.get(inventory, "Community-only")
            return {
                "action": "noop",
                "version": version,
                "previous_version": previous_version,
                "inventory": inventory,
                "existing_rpm_count": len(reused_rpms),
                "reused_rpms": sorted(reused_rpms),
                "reason": (
                    f"live channel already publishes {version} in {shape} shape with verified signed roots, "
                    "indexes, RPM header signatures, inventory checksums, and folder pages; nothing to change"
                ),
            }

        if reused_rpms:
            return {
                "action": "publish",
                "version": version,
                "previous_version": previous_version,
                "inventory": inventory,
                "existing_rpm_count": len(reused_rpms),
                "reused_rpms": sorted(reused_rpms),
                "reason": (
                    f"reusing {len(reused_rpms)} already-published signed RPM(s) unchanged for {version} "
                    f"({', '.join(sorted(reused_rpms))}); signing and adding only what is missing"
                ),
            }

        live_vers = sorted({str(m.get("version")) for m in manifests.values() if m is not None})
        prev_desc = ", ".join(live_vers) if live_vers else "empty"
        return {
            "action": "publish",
            "version": version,
            "previous_version": previous_version,
            "inventory": inventory,
            "existing_rpm_count": 0,
            "reused_rpms": [],
            "reason": f"live channel carries {prev_desc}; publishing {version} ({inventory})",
        }
    finally:
        verifier.close()


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    target = parser.add_mutually_exclusive_group(required=True)
    target.add_argument("--origin", default=None, help="Live HTTPS channel origin (e.g. https://packages.olivares.ai).")
    target.add_argument("--live-dir", type=Path, default=None, help="Local directory tree mirroring the live channel (tests).")
    parser.add_argument("--allow-local-http", action="store_true", help="Allow loopback http:// --origin for offline tests.")
    parser.add_argument("--user-file-origin", default=CANONICAL_ORIGIN, help="Origin expected in olivares.sources/olivares.repo.")
    parser.add_argument("--version", required=True)
    parser.add_argument("--inventory", choices=PUBLISHED_CHANNEL_INVENTORIES, default="release")
    parser.add_argument("--checksums", required=True, type=Path)
    parser.add_argument("--artifact-dir", required=True, type=Path)
    parser.add_argument("--server-checksums", type=Path, default=None)
    parser.add_argument("--server-artifact-dir", type=Path, default=None)
    parser.add_argument("--openpgp-key", required=True, type=Path)
    apk_anchor = parser.add_mutually_exclusive_group(required=True)
    apk_anchor.add_argument("--apk-key", type=Path, default=None, help="Externally trusted APK RSA public key file.")
    apk_anchor.add_argument(
        "--key-descriptor",
        type=Path,
        default=None,
        help="Tracked key descriptor pinning OpenPGP fingerprint and APK public key SHA-256 (avoids decrypting signing keys on noop).",
    )
    parser.add_argument("--key-dir", type=Path, default=None)
    parser.add_argument("--readme", type=Path, default=None, help="README.md whose install blocks must appear on index.html.")
    parser.add_argument("--existing-rpm-out", type=Path, default=None)
    parser.add_argument(
        "--previous-out",
        type=Path,
        default=None,
        help="New directory for the release published before this one, for render-package-repositories.py --previous-dir.",
    )
    parser.add_argument(
        "--keep-previous",
        choices=("true", "false"),
        default="true",
        help="false leaves the release before this one out of the indexes, for one that must not be offered any more.",
    )
    parser.add_argument("--github-output", type=Path, default=None)
    parser.add_argument("--json-out", type=Path, default=None)
    parser.add_argument("--step-summary", type=Path, default=None)
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    try:
        source = LiveSource(origin=args.origin, live_dir=args.live_dir, allow_local_http=args.allow_local_http)
        result = inspect_channel(
            source=source,
            version=args.version,
            inventory=args.inventory,
            checksums=args.checksums,
            artifact_dir=args.artifact_dir,
            server_checksums=args.server_checksums,
            server_artifact_dir=args.server_artifact_dir,
            openpgp_key=args.openpgp_key,
            apk_key=args.apk_key,
            key_descriptor=args.key_descriptor,
            key_dir=args.key_dir,
            existing_rpm_out=args.existing_rpm_out,
            previous_out=args.previous_out,
            keep_previous=args.keep_previous == "true",
            readme=args.readme,
            user_file_origin=args.user_file_origin,
        )
    except ContractError as exc:
        print(f"inspect-package-channel: FINDING — {exc}", file=sys.stderr)
        return 1
    except UnmeasurableError as exc:
        print(f"inspect-package-channel: COULD NOT LOOK — {exc}", file=sys.stderr)
        return 2
    except (OSError, ValueError) as exc:
        print(f"inspect-package-channel: COULD NOT LOOK — {exc}", file=sys.stderr)
        return 2

    existing_dir = ""
    if int(result["existing_rpm_count"]) > 0 and args.existing_rpm_out is not None:
        existing_dir = str(args.existing_rpm_out)
    previous_version = str(result["previous_version"])
    previous_dir = str(args.previous_out) if previous_version and args.previous_out is not None else ""
    if args.github_output is not None:
        with args.github_output.open("a", encoding="utf-8") as handle:
            handle.write(f"action={result['action']}\n")
            handle.write(f"existing_rpm_count={result['existing_rpm_count']}\n")
            handle.write(f"existing_rpm_dir={existing_dir}\n")
            handle.write(f"previous_version={previous_version}\n")
            handle.write(f"previous_dir={previous_dir}\n")
            handle.write(f"reason={result['reason']}\n")
    keeps = f"; the indexes keep {previous_version or 'no earlier release'} beside it"
    if args.json_out is not None:
        args.json_out.write_text(json.dumps(result, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    if args.step_summary is not None:
        with args.step_summary.open("a", encoding="utf-8") as handle:
            handle.write(f"- Live channel inspection (`{args.version}`, `{args.inventory}`): **{result['action']}** — {result['reason']}{keeps}\n")
    print(f"inspect-package-channel: {str(result['action']).upper()} — {result['reason']}{keeps}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
