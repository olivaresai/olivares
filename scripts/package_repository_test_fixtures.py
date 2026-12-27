#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Build tiny deterministic native-package fixtures for the DIST-24-06 battery."""

from __future__ import annotations

import argparse
import gzip
import hashlib
import io
import json
import os
import shutil
import struct
import tarfile
from pathlib import Path

from package_repository_lib import PREVIOUS_RELEASE_FILE, has_documents, previous_record_specs


EPOCH = 1704067200
VERSION = "1.9.0"


def gzip_bytes(payload: bytes) -> bytes:
    encoded = bytearray(gzip.compress(payload, compresslevel=9, mtime=0))
    encoded[9] = 255
    return bytes(encoded)


def tar_bytes(files: list[tuple[str, bytes, int]]) -> bytes:
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        for name, payload, mode in files:
            info = tarfile.TarInfo(name)
            info.size = len(payload)
            info.mode = mode
            info.uid = 0
            info.gid = 0
            info.uname = ""
            info.gname = ""
            info.mtime = EPOCH
            archive.addfile(info, io.BytesIO(payload))
    return stream.getvalue()


def ar_member(name: str, payload: bytes) -> bytes:
    header = (
        f"{name + '/':<16}{EPOCH:<12}{0:<6}{0:<6}{'100644':<8}{len(payload):<10}`\n"
    ).encode("ascii")
    if len(header) != 60:
        raise RuntimeError("fixture ar header is not 60 bytes")
    return header + payload + (b"\n" if len(payload) % 2 else b"")


def make_deb(arch: str, variant: str, version: str = VERSION, package: str = "olivares") -> bytes:
    control = (
        f"Package: {package}\n"
        f"Version: {version}\n"
        f"Architecture: {arch}\n"
        "Maintainer: Olivares AI <release@olivares.ai>\n"
        "Installed-Size: 1\n"
        "Homepage: https://olivares.ai\n"
        f"Description: DIST-24-06 {variant} deterministic fixture\n"
    ).encode("utf-8")
    executable = f"#!/bin/sh\nprintf '%s\\n' '{variant}'\n".encode("utf-8")
    control_archive = gzip_bytes(tar_bytes([("./control", control, 0o644)]))
    target = "./usr/bin/olivares" if package == "olivares" else f"./usr/share/doc/{package}/fixture"
    data_archive = gzip_bytes(tar_bytes([(target, executable, 0o755)]))
    return (
        b"!<arch>\n"
        + ar_member("debian-binary", b"2.0\n")
        + ar_member("control.tar.gz", control_archive)
        + ar_member("data.tar.gz", data_archive)
    )


def rpm_header(entries: list[tuple[int, int, object]]) -> bytes:
    indexes: list[tuple[int, int, int, int]] = []
    store = bytearray()
    for tag, kind, value in entries:
        if kind == 4:
            while len(store) % 4:
                store.append(0)
            offset = len(store)
            store.extend(struct.pack(">I", int(value)))
            count = 1
        elif kind in (6, 8):
            values = [value] if isinstance(value, str) else list(value)
            offset = len(store)
            for item in values:
                store.extend(str(item).encode("utf-8") + b"\0")
            count = len(values)
        else:
            raise RuntimeError(f"unsupported fixture RPM kind: {kind}")
        indexes.append((tag, kind, offset, count))
    header = b"\x8e\xad\xe8\x01" + b"\0" * 4 + struct.pack(">II", len(indexes), len(store))
    return header + b"".join(struct.pack(">IIII", *item) for item in indexes) + bytes(store)


def make_rpm(
    arch: str,
    variant: str,
    version: str = VERSION,
    package: str = "olivares",
    *,
    release: str = "1",
    provides: list[str] | None = None,
    conflicts: list[str] | None = None,
    obsoletes: list[str] | None = None,
    build: int = 0,
) -> bytes:
    """One rpm. The same package of another BUILD has another build time, build host and payload, as rpmbuild leaves it."""
    # The lead a package builder writes: format 3.0, a binary package, architecture and OS number 1,
    # the name-version-release, and the header-style signature type (5).
    lead = bytearray(96)
    lead[:4] = b"\xed\xab\xee\xdb"
    lead[4:6] = b"\x03\x00"
    lead[8:10] = b"\x00\x01"
    name = f"{package}-{version}-{release}".encode("ascii")
    lead[10:10 + len(name)] = name
    lead[76:78] = b"\x00\x01"
    lead[78:80] = b"\x00\x05"
    signature = rpm_header([])
    entries: list[tuple[int, int, object]] = [
        (1000, 6, package),
        (1001, 6, version),
        (1002, 6, release),
        (1003, 4, 0),
        (1004, 6, f"DIST-24-06 {variant} fixture"),
        (1005, 6, f"DIST-24-06 {variant} deterministic fixture"),
        (1006, 4, EPOCH + build),
        (1007, 6, f"builder-{build}"),
        (1009, 4, 64),
        (1011, 6, "Olivares AI"),
        (1014, 6, "AGPL-3.0-only"),
        (1015, 6, "Olivares AI <release@olivares.ai>"),
        (1016, 6, "Applications/System"),
        (1020, 6, "https://olivares.ai"),
        (1021, 6, "linux"),
        (1022, 6, arch),
        (1047, 8, provides if provides is not None else [package]),
    ]
    if conflicts:
        entries.append((1054, 8, conflicts))
    if obsoletes:
        entries.append((1090, 8, obsoletes))
    padding = b"\0" * ((8 - ((len(lead) + len(signature)) % 8)) % 8)
    payload = f"DIST-24-06:{package}:{variant}:{arch}:{release}:{build}\n".encode("utf-8")
    entries.append((5092, 8, hashlib.sha256(payload).hexdigest()))
    return bytes(lead) + signature + padding + rpm_header(entries) + payload


def make_apk(arch: str, variant: str, version: str = VERSION) -> bytes:
    data = tar_bytes([("usr/bin/olivares", f"#!/bin/sh\necho {variant}\n".encode(), 0o755)])
    datahash = hashlib.sha256(data).hexdigest()
    pkginfo = (
        "# Generated by DIST-24-06\n"
        "pkgname = olivares\n"
        f"pkgver = {version}-r0\n"
        f"pkgdesc = DIST-24-06 {variant} deterministic fixture\n"
        "url = https://olivares.ai\n"
        "builddate = 1704067200\n"
        "packager = Olivares AI <release@olivares.ai>\n"
        "size = 64\n"
        f"arch = {arch}\n"
        "license = AGPL-3.0-only\n"
        f"datahash = {datahash}\n"
        "provides = olivares\n"
    ).encode("utf-8")
    control = tar_bytes([(".PKGINFO", pkginfo, 0o644)])
    return gzip_bytes(control) + gzip_bytes(data)


def previous_release(repository: Path, out: Path) -> None:
    """Write to OUT what inspect-package-channel.py --previous-out takes from the stable channel rendered at REPOSITORY."""
    manifest = json.loads((repository / "stable/repository-manifest.json").read_text(encoding="utf-8"))
    version = manifest["version"]
    kept = {spec.asset for spec in previous_record_specs(version)}
    rows = [row for row in manifest["packages"] if row["asset"] in kept]
    out.mkdir(mode=0o755)
    for row in rows:
        shutil.copyfile(repository / row["repo_path"], out / row["asset"])
    (out / PREVIOUS_RELEASE_FILE).write_text(json.dumps({"version": version, "packages": rows}) + "\n", encoding="utf-8")
    print(f"package-repository-test-fixtures: OK — the previous release {version}, {len(rows)} packages")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--variant", choices=("stable", "security"))
    parser.add_argument(
        "--previous-of", type=Path, help="write to --out the previous release a channel takes from this rendered repository"
    )
    parser.add_argument("--version", default=VERSION)
    parser.add_argument(
        "--without-policy", action="store_true", help="omit olivares-selinux, the noarch policy rpm (a red case)"
    )
    parser.add_argument(
        "--without-documents", action="store_true",
        help="omit olivares-documents deb/rpm packages (a red case; a version from before them never has them)"
    )
    parser.add_argument(
        "--without-appliance-policy",
        action="store_true",
        help="omit olivares-appliance-selinux (a red case: olivares-selinux alone breaks Server upgrades)",
    )
    parser.add_argument(
        "--without-appliance-base",
        action="store_true",
        help="omit olivares-appliance-base (a red case)",
    )
    parser.add_argument(
        "--policy-version",
        default="",
        help="RPM Version for olivares-selinux and olivares-appliance-selinux (defaults to --version)",
    )
    parser.add_argument(
        "--policy-release", default="53.el10", help="RPM Release for olivares-selinux (default 53.el10)"
    )
    parser.add_argument(
        "--policy-build", type=int, default=0, help="which build of the two policy packages: another number, another build of the same package"
    )
    parser.add_argument(
        "--policy-variant", choices=("stable", "security"), help="the content of the two policy packages (defaults to --variant)"
    )
    parser.add_argument(
        "--appliance-policy-build",
        choices=("linux", "community"),
        default="linux",
        help="name olivares-appliance-selinux as the Server release's (linux) or as a Community publication's own build (community)",
    )
    parser.add_argument(
        "--appliance-policy-release",
        default="",
        help="RPM Release for olivares-appliance-selinux (defaults to --policy-release; set differently for EVR-drift red case)",
    )
    parser.add_argument(
        "--with-logos",
        action="store_true",
        help="include olivares-logos obsoleting almalinux-logos (a red case)",
    )
    args = parser.parse_args()
    if args.out.exists() or not args.out.parent.is_dir():
        parser.error("--out must be an absent path below an existing parent")
    if args.previous_of is not None:
        previous_release(args.previous_of, args.out)
        return 0
    if args.variant is None:
        parser.error("--variant is required")
    args.out.mkdir(mode=0o755)
    formats = {
        "deb": (make_deb, {"amd64": "amd64", "arm64": "arm64"}),
        "rpm": (make_rpm, {"amd64": "x86_64", "arm64": "aarch64"}),
        "apk": (make_apk, {"amd64": "x86_64", "arm64": "aarch64"}),
    }
    rows = []
    for fmt, (builder, arches) in formats.items():
        for asset_arch, internal_arch in arches.items():
            name = f"olivares_{args.version}_linux_{asset_arch}.{fmt}"
            payload = builder(internal_arch, args.variant, args.version)
            path = args.out / name
            path.write_bytes(payload)
            path.chmod(0o644)
            os.utime(path, (EPOCH, EPOCH))
            rows.append((name, hashlib.sha256(payload).hexdigest()))
    if has_documents(args.version) and not args.without_documents:
        for fmt, (builder, arches) in (("deb", (make_deb, {"amd64": "amd64", "arm64": "arm64"})),
                                       ("rpm", (make_rpm, {"amd64": "x86_64", "arm64": "aarch64"}))):
            for asset_arch, internal_arch in arches.items():
                name = f"olivares-documents_{args.version}_linux_{asset_arch}.{fmt}"
                payload = builder(internal_arch, args.variant, args.version, "olivares-documents")
                path = args.out / name
                path.write_bytes(payload)
                path.chmod(0o644)
                os.utime(path, (EPOCH, EPOCH))
                rows.append((name, hashlib.sha256(payload).hexdigest()))
    policy_version = args.policy_version or args.version
    policy_variant = args.policy_variant or args.variant
    if not args.without_policy:
        # The product's SELinux policy package, which every rpm-md tree serves beside its olivares rpm.
        name = f"olivares-selinux_{args.version}_linux_noarch.rpm"
        payload = make_rpm("noarch", policy_variant, policy_version, "olivares-selinux", release=args.policy_release, build=args.policy_build)
        path = args.out / name
        path.write_bytes(payload)
        path.chmod(0o644)
        os.utime(path, (EPOCH, EPOCH))
        rows.append((name, hashlib.sha256(payload).hexdigest()))
    if not args.without_appliance_base:
        name = f"olivares-appliance-base_{args.version}_linux_amd64.rpm"
        payload = make_rpm("x86_64", args.variant, args.version, "olivares-appliance-base", release="1")
        path = args.out / name
        path.write_bytes(payload)
        path.chmod(0o644)
        os.utime(path, (EPOCH, EPOCH))
        rows.append((name, hashlib.sha256(payload).hexdigest()))
    if not args.without_appliance_policy:
        app_rel = args.appliance_policy_release or args.policy_release
        name = f"olivares-appliance-selinux_{args.version}_{args.appliance_policy_build}_noarch.rpm"
        payload = make_rpm("noarch", policy_variant, policy_version, "olivares-appliance-selinux", release=app_rel, build=args.policy_build)
        path = args.out / name
        path.write_bytes(payload)
        path.chmod(0o644)
        os.utime(path, (EPOCH, EPOCH))
        rows.append((name, hashlib.sha256(payload).hexdigest()))
    if args.with_logos:
        name = f"olivares-logos_{args.version}_linux_noarch.rpm"
        payload = make_rpm(
            "noarch",
            args.variant,
            args.version,
            "olivares-logos",
            release="1",
            provides=["olivares-logos", "system-logos", "redhat-logos"],
            conflicts=["almalinux-logos"],
            obsoletes=["almalinux-logos"],
        )
        path = args.out / name
        path.write_bytes(payload)
        path.chmod(0o644)
        os.utime(path, (EPOCH, EPOCH))
        rows.append((name, hashlib.sha256(payload).hexdigest()))
    checksums = args.out / "checksums.txt"
    checksums.write_text("".join(f"{digest}  {name}\n" for name, digest in sorted(rows)), encoding="utf-8")
    checksums.chmod(0o644)
    os.utime(checksums, (EPOCH, EPOCH))
    print(f"package-repository-test-fixtures: OK — {args.variant}, {len(rows)} native assets")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
