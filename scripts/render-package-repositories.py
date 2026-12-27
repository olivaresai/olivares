#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Render deterministic, signed apt/rpm-md/apk repositories from release packages."""

from __future__ import annotations

import argparse
import datetime as dt
import gzip
import hashlib
import io
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
from email.utils import format_datetime
from html import escape
from pathlib import Path

from package_repository_lib import (
    INVENTORIES,
    PUBLISHED_CHANNEL_INVENTORIES,
    ContractError,
    Package,
    SHA256,
    UnmeasurableError,
    apt_by_hash_path,
    digest_file,
    load_previous_release,
    load_release_packages,
    manifest_record_tree_arch,
    package_record_version,
    previous_record_specs,
    published_record_specs,
    rpm_tree_arches,
    rpm_tree_packages,
    write_canonical_json,
)


KEY_SCHEMA = "olivares.ai/package-repository-key/v1"
MANIFEST_SCHEMA = "olivares.ai/package-repositories/v1"
KEY_PURPOSE = "apt-rpm-apk-repository-metadata"
RPM_DELIVERY_SCHEMA = "olivares.ai/rpm-delivery/v1"


def fail(message: str) -> "NoReturn":
    raise ContractError(message)


def blind(message: str) -> "NoReturn":
    raise UnmeasurableError(message)


def require_tool(name: str) -> str:
    path = shutil.which(name)
    if not path:
        blind(f"required tool is unavailable: {name}")
    return path


def secret_file_from_env(name: str) -> Path:
    raw = os.environ.get(name, "")
    if not raw:
        blind(f"CANNOT SIGN: required key file variable is absent: {name}")
    path = Path(raw)
    if not path.is_file() or path.is_symlink():
        blind(f"CANNOT SIGN: key input from {name} is missing, not regular, or is a symlink")
    mode = stat.S_IMODE(path.stat().st_mode)
    if mode & 0o077:
        fail(f"key input from {name} is mode {mode:04o}; require no group/other access")
    return path


def read_descriptor() -> tuple[dict[str, object], Path, Path, Path | None, Path | None]:
    descriptor_raw = os.environ.get("OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE", "")
    if not descriptor_raw:
        blind("CANNOT SIGN: OLIVARES_PACKAGE_REPO_KEY_DESCRIPTOR_FILE is absent")
    descriptor_path = Path(descriptor_raw)
    if not descriptor_path.is_file() or descriptor_path.is_symlink():
        blind("CANNOT SIGN: repository key descriptor file is missing, not regular, or is a symlink")
    try:
        descriptor = json.loads(descriptor_path.read_text(encoding="utf-8"))
    except (OSError, UnicodeError, json.JSONDecodeError) as exc:
        fail("repository key descriptor is not readable canonical JSON")
    required_keys = {
        "schema",
        "purpose",
        "environment",
        "openpgp_fingerprint",
        "apk_public_key_name",
        "apk_public_key_sha256",
    }
    if not isinstance(descriptor, dict) or set(descriptor) != required_keys:
        fail("repository key descriptor fields are not exact")
    if descriptor["schema"] != KEY_SCHEMA or descriptor["purpose"] != KEY_PURPOSE:
        fail("repository key descriptor has the wrong schema or purpose")
    environment = descriptor["environment"]
    if environment not in ("test", "preprod", "production"):
        fail("repository key descriptor environment is not test, preprod, or production")
    test_only = os.environ.get("OLIVARES_PACKAGE_REPO_TEST_ONLY", "")
    if environment == "test" and test_only != "1":
        fail("test repository key is forbidden outside an explicit test-only battery")
    if environment != "test" and test_only:
        fail("OLIVARES_PACKAGE_REPO_TEST_ONLY cannot accompany a non-test key")
    fingerprint = str(descriptor["openpgp_fingerprint"])
    if not re.fullmatch(r"[0-9A-F]{40}", fingerprint):
        fail("repository OpenPGP fingerprint must be uppercase 40-hex")
    key_name = str(descriptor["apk_public_key_name"])
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._+-]*\.rsa\.pub", key_name):
        fail("APK public key name is unsafe or lacks .rsa.pub")
    if not SHA256.fullmatch(str(descriptor["apk_public_key_sha256"])):
        fail("APK public key fingerprint must be lowercase SHA-256")

    openpgp_secret = secret_file_from_env("OLIVARES_PACKAGE_REPO_OPENPGP_SECRET_KEY_FILE")
    apk_secret = secret_file_from_env("OLIVARES_PACKAGE_REPO_APK_PRIVATE_KEY_FILE")
    openpgp_passphrase = None
    apk_passphrase = None
    if os.environ.get("OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE"):
        openpgp_passphrase = secret_file_from_env("OLIVARES_PACKAGE_REPO_OPENPGP_PASSPHRASE_FILE")
    if os.environ.get("OLIVARES_PACKAGE_REPO_APK_PASSPHRASE_FILE"):
        apk_passphrase = secret_file_from_env("OLIVARES_PACKAGE_REPO_APK_PASSPHRASE_FILE")
    return descriptor, openpgp_secret, apk_secret, openpgp_passphrase, apk_passphrase


class Signer:
    def __init__(
        self,
        descriptor: dict[str, object],
        openpgp_secret: Path,
        apk_secret: Path,
        openpgp_passphrase: Path | None,
        apk_passphrase: Path | None,
        epoch: int,
        scratch: Path,
    ) -> None:
        self.descriptor = descriptor
        self.fingerprint = str(descriptor["openpgp_fingerprint"])
        self.apk_public_name = str(descriptor["apk_public_key_name"])
        self.apk_secret = apk_secret
        self.apk_passphrase = apk_passphrase
        self.epoch = epoch
        self.gpg = require_tool("gpg")
        self.openssl = require_tool("openssl")
        self.home = scratch / "gnupg"
        self.home.mkdir(mode=0o700)
        import_result = subprocess.run(
            [self.gpg, "--homedir", str(self.home), "--batch", "--import", str(openpgp_secret)],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            check=False,
        )
        if import_result.returncode != 0:
            blind("CANNOT SIGN: OpenPGP secret key import failed")
        listed = subprocess.run(
            [self.gpg, "--homedir", str(self.home), "--batch", "--with-colons", "--list-secret-keys"],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        if listed.returncode != 0:
            blind("CANNOT SIGN: imported OpenPGP secret key cannot be enumerated")
        fingerprints = {
            line.split(":")[9]
            for line in listed.stdout.decode("utf-8", "replace").splitlines()
            if line.startswith("fpr:") and len(line.split(":")) > 9
        }
        if self.fingerprint not in fingerprints:
            fail("OpenPGP secret key does not match the descriptor fingerprint")
        self.gpg_passphrase_args = ["--pinentry-mode", "loopback"]
        if openpgp_passphrase:
            self.gpg_passphrase_args += ["--passphrase-file", str(openpgp_passphrase)]
        else:
            self.gpg_passphrase_args += ["--passphrase", ""]
        self.openssl_passphrase_args: list[str] = []
        if apk_passphrase:
            self.openssl_passphrase_args = ["-passin", f"file:{apk_passphrase}"]
        public_result = subprocess.run(
            [
                self.openssl,
                "pkey",
                "-in",
                str(apk_secret),
                *self.openssl_passphrase_args,
                "-pubout",
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        if public_result.returncode != 0 or not public_result.stdout.startswith(b"-----BEGIN PUBLIC KEY-----"):
            blind("CANNOT SIGN: APK RSA private key cannot yield a public key")
        self.apk_public = public_result.stdout
        if hashlib.sha256(self.apk_public).hexdigest() != descriptor["apk_public_key_sha256"]:
            fail("APK RSA private key does not match the descriptor fingerprint")

    def export_openpgp(self) -> bytes:
        result = subprocess.run(
            [
                self.gpg,
                "--homedir",
                str(self.home),
                "--batch",
                "--armor",
                "--export-options",
                "export-minimal",
                "--export",
                self.fingerprint,
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        if result.returncode != 0 or b"BEGIN PGP PUBLIC KEY BLOCK" not in result.stdout:
            blind("CANNOT SIGN: OpenPGP public key export failed")
        return result.stdout

    def _gpg_sign(self, subject: Path, output: Path, clear: bool) -> None:
        mode = "--clearsign" if clear else "--detach-sign"
        command = [
            self.gpg,
            "--homedir",
            str(self.home),
            "--batch",
            "--yes",
            *self.gpg_passphrase_args,
            "--faked-system-time",
            f"{self.epoch}!",
            "--local-user",
            f"{self.fingerprint}!",
            "--digest-algo",
            "SHA256",
            "--armor",
            mode,
            "--output",
            str(output),
            str(subject),
        ]
        result = subprocess.run(
            command,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        if result.returncode != 0:
            blind(f"CANNOT SIGN: OpenPGP signing failed for {subject.name}")

    def detach(self, subject: Path, output: Path) -> None:
        self._gpg_sign(subject, output, False)

    def clearsign(self, subject: Path, output: Path) -> None:
        self._gpg_sign(subject, output, True)

    def apk_signature(self, unsigned_index: Path, output: Path) -> None:
        command = [
            self.openssl,
            "dgst",
            "-sha256",
            "-sign",
            str(self.apk_secret),
            *self.openssl_passphrase_args,
            "-out",
            str(output),
            str(unsigned_index),
        ]
        result = subprocess.run(
            command,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        if result.returncode != 0 or not output.is_file() or output.stat().st_size == 0:
            blind("CANNOT SIGN: APK RSA256 signing failed")


def gzip_bytes(payload: bytes) -> bytes:
    encoded = bytearray(gzip.compress(payload, compresslevel=9, mtime=0))
    if len(encoded) < 10:
        fail("internal gzip encoder returned a truncated stream")
    encoded[9] = 255  # Make the OS header byte independent of the Python host.
    return bytes(encoded)


def tar_one(name: str, payload: bytes, epoch: int, *, include_eof: bool = True) -> bytes:
    info = tarfile.TarInfo(name)
    info.size = len(payload)
    info.mode = 0o644
    info.uid = 0
    info.gid = 0
    info.uname = ""
    info.gname = ""
    info.mtime = epoch
    if not include_eof:
        # Match Alpine abuild-sign / abuild-tar --cut: the APKINDEX signature stream
        # must carry only the ustar header and 512-byte-padded signature payload with
        # no trailing NUL EOF blocks, which apk-tools 3 rejects as invalid format.
        header = info.tobuf(tarfile.USTAR_FORMAT)
        padding = (-len(payload)) % tarfile.BLOCKSIZE
        return header + payload + (b"\0" * padding)
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        archive.addfile(info, io.BytesIO(payload))
    return stream.getvalue()


def write_bytes(path: Path, payload: bytes, epoch: int) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(payload)
    path.chmod(0o644)
    os.utime(path, (epoch, epoch), follow_symlinks=False)


def copy_package(package: Package, destination: Path, epoch: int) -> None:
    destination.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(package.source_path, destination)
    destination.chmod(0o644)
    os.utime(destination, (epoch, epoch), follow_symlinks=False)
    if digest_file(destination) != package.sha256:
        fail(f"copied repository package differs from release asset: {package.source_name}")


def render_apt(
    root: Path, channel: str, version: str, packages: list[Package], signer: Signer, epoch: int, valid: int
) -> list[dict[str, object]]:
    apt_root = root / channel / "apt"
    records: list[dict[str, object]] = []
    release_hashes: list[tuple[str, int, str]] = []
    by_arch: dict[str, list[Package]] = {}
    for package in sorted(
        (item for item in packages if item.format == "deb"),
        key=lambda item: (item.arch, item.name, item.source_name),
    ):
        by_arch.setdefault(package.arch, []).append(package)
    for arch in sorted(by_arch):
        stanzas: list[str] = []
        for package in by_arch[arch]:
            pool_rel = Path("pool/main/o/olivares") / package.source_name
            copy_package(package, apt_root / pool_rel, epoch)
            stanzas.append(
                package.control_text.rstrip("\n")
                + f"\nFilename: {pool_rel.as_posix()}\n"
                + f"Size: {package.size}\n"
                + f"SHA256: {package.sha256}\n"
                + f"SHA512: {digest_file(package.source_path, 'sha512')}\n"
            )
            records.append(
                {
                    "format": "apt",
                    "asset": package.source_name,
                    "asset_arch": package.asset_arch,
                    "internal_arch": package.arch,
                    "repo_path": (Path(channel) / "apt" / pool_rel).as_posix(),
                    "sha256": package.sha256,
                    "size": package.size,
                    "version": package.version,
                }
            )
        packages_rel = Path("main") / f"binary-{arch}" / "Packages"
        package_index = ("\n".join(stanzas) + "\n").encode("utf-8")
        packages_path = apt_root / "dists" / channel / packages_rel
        write_bytes(packages_path, package_index, epoch)
        compressed_path = packages_path.with_name("Packages.gz")
        write_bytes(compressed_path, gzip_bytes(package_index), epoch)
        for candidate in (packages_path, compressed_path):
            relative = candidate.relative_to(apt_root / "dists" / channel).as_posix()
            digest = digest_file(candidate)
            release_hashes.append((digest, candidate.stat().st_size, relative))
            write_bytes(apt_root / "dists" / channel / apt_by_hash_path(relative, digest), candidate.read_bytes(), epoch)
    date = dt.datetime.fromtimestamp(epoch, tz=dt.timezone.utc)
    valid_until = dt.datetime.fromtimestamp(valid, tz=dt.timezone.utc)
    release = [
        "Origin: Olivares AI",
        "Label: Olivares AI",
        f"Suite: {channel}",
        f"Codename: {channel}",
        f"Version: {version}",
        f"Date: {format_datetime(date, usegmt=True)}",
        f"Valid-Until: {format_datetime(valid_until, usegmt=True)}",
        "Architectures: " + " ".join(sorted(by_arch)),
        "Components: main",
        "Acquire-By-Hash: yes",
        f"Description: Olivares AI {channel} repository",
        "SHA256:",
    ]
    for digest, size, relative in sorted(release_hashes, key=lambda item: item[2]):
        release.append(f" {digest} {size:16d} {relative}")
    release_path = apt_root / "dists" / channel / "Release"
    write_bytes(release_path, ("\n".join(release) + "\n").encode("utf-8"), epoch)
    signer.detach(release_path, release_path.with_name("Release.gpg"))
    signer.clearsign(release_path, release_path.with_name("InRelease"))
    for signed in (release_path.with_name("Release.gpg"), release_path.with_name("InRelease")):
        signed.chmod(0o644)
        os.utime(signed, (epoch, epoch), follow_symlinks=False)
    return records


def rpm_primary_entry(package: Package, location: str, epoch: int) -> str:
    summary = " ".join(package.description.splitlines()).strip()
    evr = f'{package.version}-{package.release}'
    provides = package.provides or (package.name,)
    entries = "".join(
        f'<rpm:entry name="{escape(name)}"/>' for name in sorted(set(provides))
    )
    return f'''  <package type="rpm">
    <name>{escape(package.name)}</name>
    <arch>{escape(package.arch)}</arch>
    <version epoch="{package.epoch}" ver="{escape(package.version)}" rel="{escape(package.release)}"/>
    <checksum type="sha256" pkgid="YES">{package.sha256}</checksum>
    <summary>{escape(summary)}</summary>
    <description>{escape(package.description)}</description>
    <packager>{escape(package.maintainer)}</packager>
    <url>{escape(package.url)}</url>
    <time file="{epoch}" build="{package.build_time or epoch}"/>
    <size package="{package.size}" installed="{package.installed_size}" archive="{package.installed_size}"/>
    <location href="{escape(location)}"/>
    <format>
      <rpm:license>{escape(package.license)}</rpm:license>
      <rpm:vendor>{escape(package.vendor)}</rpm:vendor>
      <rpm:group>{escape(package.group)}</rpm:group>
      <rpm:buildhost></rpm:buildhost>
      <rpm:sourcerpm>{escape(package.name)}-{escape(evr)}.src.rpm</rpm:sourcerpm>
      <rpm:header-range start="{package.rpm_header_start}" end="{package.rpm_header_end}"/>
      <rpm:provides>{entries}</rpm:provides>
    </format>
  </package>
'''


def rpm_primary(served: list[tuple[Package, str]], epoch: int) -> bytes:
    """primary.xml for one rpm-md tree: one package element per (package, location), in that order."""
    body = "".join(rpm_primary_entry(package, location, epoch) for package, location in served)
    value = (
        '<?xml version="1.0" encoding="UTF-8"?>\n'
        '<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm" '
        f'packages="{len(served)}">\n{body}</metadata>\n'
    )
    return value.encode("utf-8")


def render_rpm(root: Path, channel: str, packages: list[Package], signer: Signer, epoch: int) -> list[dict[str, object]]:
    """One rpm-md tree per architecture, serving that architecture's rpm and the noarch policy rpm.

    The manifest holds one record per served file, so a noarch rpm has one record in each tree.
    """
    records: list[dict[str, object]] = []
    for arch in rpm_tree_arches(packages):
        arch_root = root / channel / "rpm" / arch
        served: list[tuple[Package, str]] = []
        for package in rpm_tree_packages(packages, arch):
            package_rel = Path("Packages") / package.source_name
            copy_package(package, arch_root / package_rel, epoch)
            served.append((package, package_rel.as_posix()))
        primary = rpm_primary(served, epoch)
        primary_gz = gzip_bytes(primary)
        primary_digest = hashlib.sha256(primary_gz).hexdigest()
        primary_name = f"{primary_digest}-primary.xml.gz"
        repodata = arch_root / "repodata"
        write_bytes(repodata / primary_name, primary_gz, epoch)
        repomd = f'''<?xml version="1.0" encoding="UTF-8"?>
<repomd xmlns="http://linux.duke.edu/metadata/repo">
  <revision>{epoch}</revision>
  <tags><content>olivares-{channel}</content></tags>
  <data type="primary">
    <checksum type="sha256">{primary_digest}</checksum>
    <open-checksum type="sha256">{hashlib.sha256(primary).hexdigest()}</open-checksum>
    <location href="repodata/{primary_name}"/>
    <timestamp>{epoch}</timestamp>
    <size>{len(primary_gz)}</size>
    <open-size>{len(primary)}</open-size>
  </data>
</repomd>
'''.encode("utf-8")
        repomd_path = repodata / "repomd.xml"
        write_bytes(repomd_path, repomd, epoch)
        signature = repodata / "repomd.xml.asc"
        signer.detach(repomd_path, signature)
        signature.chmod(0o644)
        os.utime(signature, (epoch, epoch), follow_symlinks=False)
        for package, location in served:
            records.append(
                {
                    "format": "rpm",
                    "asset": package.source_name,
                    "asset_arch": package.asset_arch,
                    "internal_arch": package.arch,
                    "repo_path": f"{channel}/rpm/{arch}/{location}",
                    "sha256": package.sha256,
                    "size": package.size,
                    "version": package_record_version(package),
                }
            )
    return records


def rpm_nevra(package: Package) -> str:
    epoch = "" if str(package.epoch) in ("", "0") else f"{package.epoch}:"
    return f"{package.name}-{epoch}{package.version}-{package.release}.{package.arch}"


def adopt_s3_rpm(
    root: Path, channel: str, packages: list[Package], rpm_tree: Path, fingerprint: str, epoch: int
) -> list[dict[str, object]]:
    """Take this channel's rpm-md trees from S3's signed path instead of render_rpm.

    S3 (test-rpm-repository.sh --publish-rpm) re-signs each release rpm header
    and writes rpm-md, repomd.xml.asc and delivery.json per arch, each tree
    serving that arch's rpm and the noarch policy rpm. Each record carries the
    served rpm's digest and size; verify-package-repositories.py --rpm-s3
    checks the tree with S3's verifier and binds each rpm to the payload of
    its authenticated release asset. An rpm of the previous release is in the
    tree as the live channel serves it, and is found by its NEVRA like the rest.
    """
    records: list[dict[str, object]] = []
    source_root = rpm_tree / channel / "rpm"
    if not source_root.is_dir() or source_root.is_symlink():
        blind(f"S3 rpm tree for {channel} is missing: {source_root}")
    arches = rpm_tree_arches(packages)
    if sorted(entry.name for entry in source_root.iterdir()) != arches:
        fail(f"S3 rpm tree for {channel} does not hold exactly the release rpm arches")
    for arch in arches:
        source = source_root / arch
        try:
            delivery = json.loads((source / "delivery.json").read_text(encoding="utf-8"))
        except (OSError, UnicodeError, json.JSONDecodeError):
            fail(f"S3 delivery.json for {channel}/{arch} is not readable JSON")
        served = rpm_tree_packages(packages, arch)
        entries = delivery.get("packages") if isinstance(delivery, dict) else None
        if (
            not isinstance(delivery, dict)
            or delivery.get("schema") != RPM_DELIVERY_SCHEMA
            or delivery.get("key_fingerprint") != fingerprint
            or not isinstance(entries, list)
            or len(entries) != len(served)
            or not all(isinstance(entry, dict) for entry in entries)
        ):
            fail(
                f"S3 delivery.json for {channel}/{arch} is not {len(served)} packages signed by the descriptor key"
            )
        by_nevra = {entry.get("nevra"): entry for entry in entries}
        target = root / channel / "rpm" / arch
        for directory, dirnames, filenames in os.walk(source):
            for name in sorted((*dirnames, *filenames)):
                entry_path = Path(directory) / name
                if entry_path.is_symlink() or not (entry_path.is_dir() or entry_path.is_file()):
                    fail(f"S3 rpm tree has a non-regular entry: {entry_path.relative_to(rpm_tree)}")
            for name in sorted(filenames):
                source_file = Path(directory) / name
                write_bytes(target / source_file.relative_to(source), source_file.read_bytes(), epoch)
        for package in served:
            entry = by_nevra.get(rpm_nevra(package))
            if entry is None or (entry.get("name"), entry.get("arch")) != (package.name, package.arch):
                fail(f"S3 delivery.json for {channel}/{arch} does not name {rpm_nevra(package)}")
            served_file = target / str(entry.get("file", ""))
            if not served_file.is_file() or digest_file(served_file) != entry.get("sha256"):
                fail(f"S3 rpm {package.name} for {channel}/{arch} does not match its delivery.json digest")
            records.append(
                {
                    "format": "rpm",
                    "asset": package.source_name,
                    "asset_arch": package.asset_arch,
                    "internal_arch": package.arch,
                    "repo_path": (Path(channel) / "rpm" / arch / str(entry["file"])).as_posix(),
                    "sha256": str(entry["sha256"]),
                    "size": served_file.stat().st_size,
                    "version": package_record_version(package),
                }
            )
    return records


def apk_index_entry(package: Package, epoch: int) -> str:
    description = " ".join(package.description.splitlines()).strip()
    fields = [
        f"C:{package.apk_control_hash}",
        f"P:{package.name}",
        f"V:{package.version}",
        f"A:{package.arch}",
        f"S:{package.size}",
        f"I:{package.installed_size}",
        f"T:{description}",
        f"U:{package.url}",
        f"L:{package.license}",
        f"o:{package.name}",
    ]
    if package.maintainer:
        fields.append(f"m:{package.maintainer}")
    fields.append(f"t:{package.build_time or epoch}")
    if package.depends:
        fields.append("D:" + " ".join(sorted(set(package.depends))))
    if package.provides:
        fields.append("p:" + " ".join(sorted(package.provides)))
    return "\n".join(fields) + "\n\n"


def render_apk(root: Path, channel: str, packages: list[Package], signer: Signer, epoch: int, scratch: Path) -> list[dict[str, object]]:
    records: list[dict[str, object]] = []
    by_arch: dict[str, list[Package]] = {}
    for package in sorted(
        (item for item in packages if item.format == "apk"), key=lambda item: (item.arch, item.source_name)
    ):
        by_arch.setdefault(package.arch, []).append(package)
    for arch, served in sorted(by_arch.items()):
        arch_root = root / channel / "apk" / arch
        index_text = "".join(apk_index_entry(package, epoch) for package in served).encode("utf-8")
        unsigned = gzip_bytes(tar_one("APKINDEX", index_text, epoch))
        unsigned_path = scratch / f"APKINDEX-{arch}.unsigned.tar.gz"
        signature_path = scratch / f"APKINDEX-{arch}.signature"
        write_bytes(unsigned_path, unsigned, epoch)
        signer.apk_signature(unsigned_path, signature_path)
        signature_tar = gzip_bytes(
            tar_one(
                f".SIGN.RSA256.{signer.apk_public_name}",
                signature_path.read_bytes(),
                epoch,
                include_eof=False,
            )
        )
        write_bytes(arch_root / "APKINDEX.tar.gz", signature_tar + unsigned, epoch)
        for package in served:
            repo_name = f"{package.name}-{package.version}.apk"
            copy_package(package, arch_root / repo_name, epoch)
            records.append(
                {
                    "format": "apk",
                    "asset": package.source_name,
                    "asset_arch": package.asset_arch,
                    "internal_arch": package.arch,
                    "repo_path": (Path(channel) / "apk" / arch / repo_name).as_posix(),
                    "sha256": package.sha256,
                    "size": package.size,
                    "version": package.version,
                }
            )
    return records


def record_order(item: dict[str, object]) -> tuple[str, str, str]:
    return str(item["format"]), str(item["asset_arch"]), str(item["repo_path"])


def require_record_shape(channel: str, records: list[dict[str, object]], specs: tuple, label: str) -> None:
    """RECORDS are one row for each of SPECS and nothing else."""
    expected = {(spec.format, spec.asset, spec.tree_arch) for spec in specs}
    actual = {
        (str(item["format"]), str(item["asset"]), manifest_record_tree_arch(channel, item)) for item in records
    }
    if actual != expected or len(records) != len(expected):
        fail(f"rendered {label} manifest rows do not match published shape contract")


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--checksums", required=True, type=Path)
    parser.add_argument("--artifact-dir", required=True, type=Path)
    parser.add_argument("--server-checksums", type=Path, default=None)
    parser.add_argument("--server-artifact-dir", type=Path, default=None)
    parser.add_argument("--version", required=True)
    parser.add_argument("--channel", required=True, choices=("stable", "security"))
    parser.add_argument("--source-date-epoch", required=True, type=int)
    parser.add_argument("--valid-until-epoch", required=True, type=int)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument(
        "--rpm-tree",
        type=Path,
        help="S3 output of test-rpm-repository.sh --publish-rpm; replaces the unsigned rpm render",
    )
    parser.add_argument(
        "--previous-dir",
        type=Path,
        help="the previous release as inspect-package-channel.py --previous-out took it from the live channel; "
        "each index then names its olivares and olivares-documents beside the current ones",
    )
    parser.add_argument(
        "--inventory",
        choices=sorted(INVENTORIES),
        default="release",
        help="release (Community + Server), community-paired (Community and the appliance policy when Server is absent/draft), community-release (Community only, policy not past the Server baseline), or candidate (test key only)",
    )
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    try:
        if args.source_date_epoch < 946684800:
            blind("source-date-epoch must be a post-2000 UNIX timestamp")
        if args.valid_until_epoch <= args.source_date_epoch:
            blind("valid-until-epoch must be later than source-date-epoch")
        if args.checksums.name != "checksums.txt":
            blind("checksums input must be named checksums.txt")
        if args.out.exists():
            fail(f"output already exists; refusing replacement: {args.out}")
        if not args.out.parent.is_dir():
            blind(f"output parent is missing: {args.out.parent}")
        descriptor, openpgp_secret, apk_secret, openpgp_passphrase, apk_passphrase = read_descriptor()
        if args.inventory == "candidate" and descriptor["environment"] != "test":
            fail("the candidate inventory is signed only with a test key")
        packages = load_release_packages(
            args.checksums,
            args.artifact_dir,
            args.version,
            args.inventory,
            server_checksums=args.server_checksums,
            server_artifact_dir=args.server_artifact_dir,
        )
        previous_version, previous = "", []
        if args.previous_dir is not None:
            if args.inventory not in PUBLISHED_CHANNEL_INVENTORIES:
                fail("only a published channel keeps a previous release")
            previous_version, previous = load_previous_release(args.previous_dir, args.version)
        previous_assets = {package.source_name for package in previous}
        served = [*packages, *previous]
        scratch_parent = Path(os.environ.get("TMPDIR", "/tmp"))
        if not scratch_parent.is_dir():
            blind(f"TMPDIR is missing: {scratch_parent}")
        with tempfile.TemporaryDirectory(prefix="package-repositories.", dir=scratch_parent) as temporary:
            scratch = Path(temporary)
            signer = Signer(
                descriptor,
                openpgp_secret,
                apk_secret,
                openpgp_passphrase,
                apk_passphrase,
                args.source_date_epoch,
                scratch,
            )
            staging = scratch / "repository"
            staging.mkdir()
            keys = staging / "keys"
            write_bytes(keys / "olivares-package-repository.asc", signer.export_openpgp(), args.source_date_epoch)
            write_bytes(keys / signer.apk_public_name, signer.apk_public, args.source_date_epoch)
            records = []
            records += render_apt(
                staging, args.channel, args.version, served, signer, args.source_date_epoch, args.valid_until_epoch
            )
            if args.rpm_tree is None:
                records += render_rpm(staging, args.channel, served, signer, args.source_date_epoch)
            else:
                records += adopt_s3_rpm(
                    staging,
                    args.channel,
                    served,
                    args.rpm_tree,
                    str(descriptor["openpgp_fingerprint"]),
                    args.source_date_epoch,
                )
            records += render_apk(staging, args.channel, served, signer, args.source_date_epoch, scratch)
            previous_records = [item for item in records if item["asset"] in previous_assets]
            records = [item for item in records if item["asset"] not in previous_assets]
            if args.inventory in PUBLISHED_CHANNEL_INVENTORIES:
                require_record_shape(
                    args.channel, records, published_record_specs(args.version, args.inventory), args.inventory
                )
            manifest = {
                "schema": MANIFEST_SCHEMA,
                "schema_version": 1,
                "version": args.version,
                "channel": args.channel,
                "source_date_epoch": args.source_date_epoch,
                "valid_until_epoch": args.valid_until_epoch,
                "generated_from": {
                    "checksums": "checksums.txt",
                    "checksums_sha256": digest_file(args.checksums),
                },
                "keys": {
                    "purpose": KEY_PURPOSE,
                    "environment": descriptor["environment"],
                    "openpgp_fingerprint": descriptor["openpgp_fingerprint"],
                    "apk_public_key_name": descriptor["apk_public_key_name"],
                    "apk_public_key_sha256": descriptor["apk_public_key_sha256"],
                },
                "packages": sorted(records, key=record_order),
            }
            if previous:
                require_record_shape(
                    args.channel, previous_records, previous_record_specs(previous_version), "previous release"
                )
                manifest["previous"] = {
                    "version": previous_version,
                    "packages": sorted(previous_records, key=record_order),
                }
            manifest_path = staging / args.channel / "repository-manifest.json"
            manifest_path.parent.mkdir(parents=True, exist_ok=True)
            write_canonical_json(manifest_path, manifest)
            manifest_path.chmod(0o644)
            os.utime(manifest_path, (args.source_date_epoch, args.source_date_epoch), follow_symlinks=False)
            manifest_signature = manifest_path.with_suffix(".json.asc")
            signer.detach(manifest_path, manifest_signature)
            manifest_signature.chmod(0o644)
            os.utime(
                manifest_signature,
                (args.source_date_epoch, args.source_date_epoch),
                follow_symlinks=False,
            )
            for directory, directories, _ in os.walk(staging):
                Path(directory).chmod(0o755)
                for name in directories:
                    (Path(directory) / name).chmod(0o755)
            os.replace(staging, args.out)
        print(
            f"render-package-repositories: OK — {args.channel}, {len(packages)} release assets"
            f"{f' and {len(previous)} of {previous_version}' if previous else ''}, "
            f"apt/rpm/apk metadata signed -> {args.out}"
        )
        return 0
    except ContractError as exc:
        print(f"render-package-repositories: FINDING — {exc}", file=sys.stderr)
        return 1
    except UnmeasurableError as exc:
        print(f"render-package-repositories: COULD NOT LOOK — {exc}", file=sys.stderr)
        return 2
    except (OSError, ValueError) as exc:
        print(f"render-package-repositories: COULD NOT LOOK — local operation failed: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
