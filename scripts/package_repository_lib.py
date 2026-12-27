#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Native package readers shared by the DIST-24-06 producer and verifier."""

from __future__ import annotations

import base64
import bz2
import gzip
import hashlib
import io
import json
import lzma
import re
import struct
import tarfile
import zlib
from dataclasses import dataclass, field
from pathlib import Path


class ContractError(Exception):
    """A measured input or repository defect."""


class UnmeasurableError(Exception):
    """A required input or local capability could not be measured."""


SAFE_NAME = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._+-]*$")
ASSET_NAME = re.compile(
    r"^olivares_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))_linux_"
    r"(?P<asset_arch>amd64|arm64)\.(?P<format>deb|rpm|apk)$"
)
CANDIDATE_ASSET_NAME = re.compile(
    r"^olivares_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-rc\.[1-9][0-9]*)?)_linux_"
    r"(?P<asset_arch>amd64|arm64)\.(?P<format>deb|rpm|apk)$"
)
# The product's SELinux policy package, which the rpm requires on a host with the targeted policy. It has no
# architecture: each rpm-md tree serves it beside that architecture's olivares rpm. Its own version and release
# (the policy's) are read from its header, not from the file name.
POLICY_ASSET_NAME = re.compile(r"^olivares-selinux_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))_linux_noarch\.rpm$")
CANDIDATE_POLICY_ASSET_NAME = re.compile(r"^olivares-selinux_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-rc\.[1-9][0-9]*)?)_linux_noarch\.rpm$")
POLICY_PACKAGE = "olivares-selinux"
DOCUMENTS_PACKAGE = "olivares-documents"
DOCUMENTS_ASSET_NAME = re.compile(
    r"^olivares-documents_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))_linux_"
    r"(?P<asset_arch>amd64|arm64)\.(?P<format>deb|rpm)$"
)
CANDIDATE_DOCUMENTS_ASSET_NAME = re.compile(
    r"^olivares-documents_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-rc\.[1-9][0-9]*)?)_linux_"
    r"(?P<asset_arch>amd64|arm64)\.(?P<format>deb|rpm)$"
)
APPLIANCE_BASE_PACKAGE = "olivares-appliance-base"
APPLIANCE_POLICY_PACKAGE = "olivares-appliance-selinux"
APPLIANCE_BASE_ASSET_NAME = re.compile(
    r"^olivares-appliance-base_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))_linux_amd64\.rpm$"
)
APPLIANCE_POLICY_ASSET_NAME = re.compile(
    r"^olivares-appliance-selinux_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))_linux_noarch\.rpm$"
)
# The appliance policy a Community publication builds itself when no Server release of the version is published
# (scripts/build-selinux-package.sh --appliance-for). Its own file name: a Server release of the same version, if one
# is published later, brings its own build under the name above, and a published file is never replaced.
COMMUNITY_APPLIANCE_POLICY_ASSET_NAME = re.compile(
    r"^olivares-appliance-selinux_(?P<version>(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))_community_noarch\.rpm$"
)
FORBIDDEN_SHARED_RPM_NAMES = frozenset({"olivares-logos"})
FORBIDDEN_DISTRO_PACKAGES = frozenset({"almalinux-logos", "system-logos", "redhat-logos"})
SHA256 = re.compile(r"^[0-9a-f]{64}$")
# Shipped Server 1.0.0 policy EVR (epoch, version, release). Installed Server 1.0.0
# appliances pin olivares-appliance-selinux to this exact EVR (Requires: olivares-selinux =
# <ver>-<rel>) with dnf best=True. A Community-only shared x86_64 repo whose
# olivares-selinux EVR exceeds this ceiling without a matching olivares-appliance-selinux
# breaks `dnf upgrade` (including OS security updates) on every installed Server appliance.
# Single source of truth: render-rpm-repodata.py, check_channel_release_parity.py, and
# test-server-dnf-upgrade.sh all read this constant rather than duplicating the literal.
SERVER_BASELINE_POLICY_EVR: tuple[int, str, str] = (0, "1.0.0", "52.el10")
SERVER_BASELINE_POLICY_EVR_TEXT = (
    f"{SERVER_BASELINE_POLICY_EVR[0]}:{SERVER_BASELINE_POLICY_EVR[1]}-{SERVER_BASELINE_POLICY_EVR[2]}"
)
PUBLISHED_CHANNEL_INVENTORIES: tuple[str, ...] = ("community-release", "community-paired", "release")
INTERNAL_ARCHES: dict[str, dict[str, str]] = {
    "deb": {"amd64": "amd64", "arm64": "arm64"},
    "rpm": {"amd64": "x86_64", "arm64": "aarch64", "noarch": "noarch"},
    "apk": {"amd64": "x86_64", "arm64": "aarch64"},
}
SERVER_ONLY_PACKAGES = frozenset({APPLIANCE_BASE_PACKAGE, APPLIANCE_POLICY_PACKAGE})
# The native assets a repository is rendered from, as (package_name, asset_arch, format).
# "release" is a full published release including the two x86_64 Server appliance RPMs
# (olivares-appliance-base and olivares-appliance-selinux) beside the Community set.
# "community-paired" is a published Community release when the Server release of the same version
# does not exist or is a draft: the Community set plus olivares-appliance-selinux at the exact EVR
# of olivares-selinux, in x86_64 only, and no olivares-appliance-base. An installed Server upgrades
# both policies together and keeps its olivares-appliance-base; no other host installs the
# appliance policy, because only olivares-appliance-base makes olivares-selinux require it.
# "community-release" is the same without the appliance policy; it is permitted only while the
# olivares-selinux EVR does not advance past SERVER_BASELINE_POLICY_EVR (enforced by
# validate_shared_rpm_packages and render-rpm-repodata.py so installed Server appliances never
# break on dnf upgrade).
# "candidate" is a Community release candidate's amd64 deb and rpm and the policy package,
# for a private staging repository signed with a test key only.
# "community-build" is used only to validate Community release.yml's own native outputs before
# repository publication; it is never publishable directly.
INVENTORIES = {
    "release": (
        *(("olivares", arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm", "apk")),
        *((DOCUMENTS_PACKAGE, arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm")),
        (POLICY_PACKAGE, "noarch", "rpm"),
        (APPLIANCE_BASE_PACKAGE, "amd64", "rpm"),
        (APPLIANCE_POLICY_PACKAGE, "noarch", "rpm"),
    ),
    "community-release": (
        *(("olivares", arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm", "apk")),
        *((DOCUMENTS_PACKAGE, arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm")),
        (POLICY_PACKAGE, "noarch", "rpm"),
    ),
    "community-paired": (
        *(("olivares", arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm", "apk")),
        *((DOCUMENTS_PACKAGE, arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm")),
        (POLICY_PACKAGE, "noarch", "rpm"),
        (APPLIANCE_POLICY_PACKAGE, "noarch", "rpm"),
    ),
    "candidate": (
        ("olivares", "amd64", "deb"),
        ("olivares", "amd64", "rpm"),
        (DOCUMENTS_PACKAGE, "amd64", "deb"),
        (DOCUMENTS_PACKAGE, "amd64", "rpm"),
        (POLICY_PACKAGE, "noarch", "rpm"),
    ),
}
# The first release with olivares-documents. An older release (1.0.0 is in the channel, 1.0.5 is published) has none and
# its published shapes name none, so the channel still reads, verifies and publishes it. From this release on, one that
# lacks any of its documents packages is refused.
DOCUMENTS_SINCE = (1, 0, 6)
# What each index keeps of the release before the one it publishes, so that a host can go back to it by version
# (apt-get install olivares=VERSION, dnf downgrade olivares, apk add olivares=VERSION). Neither the SELinux policies nor
# the Server's packages are kept: olivares accepts any policy as new as its own or newer, and the policies of an
# installed Server move together to the one version the index names.
PREVIOUS_RELEASE_PACKAGES = ("olivares", DOCUMENTS_PACKAGE)
PREVIOUS_RELEASE_FILE = "previous-release.json"
RECORD_FIELDS = frozenset(
    {"format", "asset", "asset_arch", "internal_arch", "repo_path", "sha256", "size", "version"}
)
COMMUNITY_BUILD_INVENTORY = (
    *(("olivares", arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm", "apk")),
    *((DOCUMENTS_PACKAGE, arch, fmt) for arch in ("amd64", "arm64") for fmt in ("deb", "rpm")),
    (POLICY_PACKAGE, "noarch", "rpm"),
)


def release_key(version: str) -> tuple[int, ...]:
    """The published version MAJOR.MINOR.PATCH as numbers, in release order."""
    if not re.fullmatch(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", version):
        raise ContractError(f"published version is not MAJOR.MINOR.PATCH: {version!r}")
    return tuple(int(part) for part in version.split("."))


def has_documents(version: str) -> bool:
    """Whether the published release VERSION carries olivares-documents."""
    return release_key(version) >= DOCUMENTS_SINCE


def inventory_entries(version: str, inventory: str) -> tuple[tuple[str, str, str], ...]:
    """INVENTORIES[inventory] as the release VERSION has it. A candidate is what the current tree builds."""
    entries = INVENTORIES[inventory]
    if inventory in PUBLISHED_CHANNEL_INVENTORIES and not has_documents(version):
        return tuple(entry for entry in entries if entry[0] != DOCUMENTS_PACKAGE)
    return entries


def inventory_asset_name(
    version: str, asset_arch: str, fmt: str, package_name: str = "olivares", inventory: str = ""
) -> str:
    if package_name == "olivares" and asset_arch == "noarch":
        return f"{POLICY_PACKAGE}_{version}_linux_noarch.{fmt}"
    if package_name == APPLIANCE_POLICY_PACKAGE and inventory == "community-paired":
        return f"{package_name}_{version}_community_{asset_arch}.{fmt}"
    return f"{package_name}_{version}_linux_{asset_arch}.{fmt}"


@dataclass(frozen=True)
class PublishedRecordSpec:
    format: str
    package_name: str
    asset_arch: str
    internal_arch: str
    tree_arch: str
    asset: str
    from_server: bool
    # Built by the publication itself (community-paired's appliance policy): no release's checksum table names it.
    channel_built: bool = False


def published_record_specs(version: str, inventory: str) -> tuple[PublishedRecordSpec, ...]:
    """Single source of truth for the published channel manifest matrix of INVENTORY."""
    if inventory not in PUBLISHED_CHANNEL_INVENTORIES:
        raise UnmeasurableError(f"not a published channel inventory: {inventory!r}")
    entries = inventory_entries(version, inventory)
    rpm_arches = sorted(
        {INTERNAL_ARCHES["rpm"][arch] for _, arch, fmt in entries if fmt == "rpm" and arch != "noarch"}
    )
    rows: list[PublishedRecordSpec] = []
    for pkg_name, asset_arch, fmt in entries:
        manifest_fmt = "apt" if fmt == "deb" else fmt
        internal_arch = INTERNAL_ARCHES[fmt][asset_arch]
        asset = inventory_asset_name(version, asset_arch, fmt, pkg_name, inventory)
        from_server = pkg_name in SERVER_ONLY_PACKAGES and inventory == "release"
        channel_built = pkg_name in SERVER_ONLY_PACKAGES and not from_server
        if fmt == "rpm" and asset_arch == "noarch":
            trees = ("x86_64",) if pkg_name == APPLIANCE_POLICY_PACKAGE else tuple(rpm_arches)
            for tree_arch in trees:
                rows.append(
                    PublishedRecordSpec(
                        format=manifest_fmt,
                        package_name=pkg_name,
                        asset_arch=asset_arch,
                        internal_arch=internal_arch,
                        tree_arch=tree_arch,
                        asset=asset,
                        from_server=from_server,
                        channel_built=channel_built,
                    )
                )
        else:
            rows.append(
                PublishedRecordSpec(
                    format=manifest_fmt,
                    package_name=pkg_name,
                    asset_arch=asset_arch,
                    internal_arch=internal_arch,
                    tree_arch=internal_arch,
                    asset=asset,
                    from_server=from_server,
                    channel_built=channel_built,
                )
            )
    return tuple(sorted(rows, key=lambda row: (row.format, row.asset_arch, row.tree_arch, row.asset)))


def published_record_counts(version: str) -> dict[str, int]:
    """The number of manifest rows of each published shape of VERSION."""
    return {inv: len(published_record_specs(version, inv)) for inv in PUBLISHED_CHANNEL_INVENTORIES}


def infer_published_inventory(record_count: int, version: str) -> str:
    """Map the package-row count of VERSION's published manifest to its exact inventory name, or fail closed."""
    counts = published_record_counts(version)
    for inv, count in counts.items():
        if count == record_count:
            return inv
    allowed = ", ".join(f"{count} ({inv})" for inv, count in counts.items())
    raise ContractError(
        f"published manifest of {version} has {record_count} package record(s); expected one of: {allowed}"
    )


def manifest_record_tree_arch(channel: str, item: dict[str, object]) -> str:
    """Extract the architecture tree that serves a repository-manifest.json package row."""
    fmt = str(item.get("format", ""))
    repo_path = str(item.get("repo_path", ""))
    if not repo_path or ".." in Path(repo_path).parts:
        raise ContractError(f"unsafe repository package path: {repo_path!r}")
    if fmt == "rpm":
        match = re.fullmatch(rf"{re.escape(channel)}/rpm/([A-Za-z0-9_]+)/[A-Za-z0-9._/+:-]+", repo_path)
        if match is None:
            raise ContractError(f"unsafe RPM repository package path: {repo_path!r}")
        return match.group(1)
    if fmt == "apk":
        match = re.fullmatch(rf"{re.escape(channel)}/apk/([A-Za-z0-9_]+)/[A-Za-z0-9._/+:-]+", repo_path)
        if match is None:
            raise ContractError(f"unsafe APK repository package path: {repo_path!r}")
        return match.group(1)
    if fmt == "apt":
        if not re.fullmatch(rf"{re.escape(channel)}/apt/[A-Za-z0-9._/+:-]+", repo_path):
            raise ContractError(f"unsafe APT repository package path: {repo_path!r}")
        return str(item.get("internal_arch", ""))
    raise ContractError(f"unknown manifest record format: {fmt!r}")


def previous_record_specs(version: str) -> tuple[PublishedRecordSpec, ...]:
    """The manifest rows a channel keeps of the release VERSION once a newer one is published."""
    return tuple(
        spec
        for spec in published_record_specs(version, "community-release")
        if spec.package_name in PREVIOUS_RELEASE_PACKAGES
    )


def check_previous_release(current: str, channel: str, value: object) -> tuple[str, list[dict[str, object]]]:
    """VALUE, the ``previous`` field of CHANNEL's manifest of the release CURRENT, as its version and rows.

    It is an older release, and exactly the rows previous_record_specs names, each at a path of this channel.
    """
    if not isinstance(value, dict) or set(value) != {"version", "packages"} or not isinstance(value["packages"], list):
        raise ContractError("the previous release of a repository manifest is not a version and its packages")
    version = str(value["version"])
    if release_key(version) >= release_key(current):
        raise ContractError(f"the previous release {version} is not older than {current}")
    specs = {(spec.format, spec.asset, spec.tree_arch): spec for spec in previous_record_specs(version)}
    seen: set[tuple[str, str, str]] = set()
    for row in value["packages"]:
        if not isinstance(row, dict) or set(row) != RECORD_FIELDS:
            raise ContractError(f"a package row of the previous release {version} does not have the exact fields")
        key = (str(row["format"]), str(row["asset"]), manifest_record_tree_arch(channel, row))
        spec = specs.get(key)
        if spec is None or key in seen:
            raise ContractError(f"the previous release {version} has an unexpected or repeated package: {key[1]}")
        seen.add(key)
        if (
            (row["asset_arch"], row["internal_arch"]) != (spec.asset_arch, spec.internal_arch)
            or not SHA256.fullmatch(str(row["sha256"]))
            or type(row["size"]) is not int
            or row["size"] <= 0
        ):
            raise ContractError(f"the row of {key[1]} in the previous release {version} is malformed")
    if seen != set(specs):
        missing = sorted(asset for _, asset, _ in set(specs) - seen)
        raise ContractError(f"the previous release {version} lacks {', '.join(missing)}")
    return version, value["packages"]


@dataclass(frozen=True)
class Package:
    source_name: str
    source_path: Path
    format: str
    asset_arch: str
    name: str
    version: str
    arch: str
    sha256: str
    size: int
    description: str = ""
    url: str = ""
    license: str = ""
    maintainer: str = ""
    installed_size: int = 0
    build_time: int = 0
    release: str = ""
    epoch: int = 0
    vendor: str = ""
    group: str = ""
    control_text: str = ""
    apk_control_hash: str = ""
    rpm_header_start: int = 0
    rpm_header_end: int = 0
    depends: tuple[str, ...] = field(default_factory=tuple)
    provides: tuple[str, ...] = field(default_factory=tuple)
    conflicts: tuple[str, ...] = field(default_factory=tuple)
    obsoletes: tuple[str, ...] = field(default_factory=tuple)


def apt_by_hash_path(index: str, sha256: str) -> str:
    """The second name of an APT index, after its digest, which `Acquire-By-Hash: yes` tells apt to read.

    The plain name is overwritten by every release, so a host can read the InRelease of one release and the index of
    another. This name never changes: whichever InRelease a host has read, the index it names is there.
    """
    return f"{index.rpartition('/')[0]}/by-hash/SHA256/{sha256}"


def regular_file(path: Path, label: str) -> None:
    if not path.is_file() or path.is_symlink():
        raise UnmeasurableError(f"{label} is missing, not regular, or is a symlink: {path}")


def digest_file(path: Path, algorithm: str = "sha256") -> str:
    digest = hashlib.new(algorithm)
    with path.open("rb") as stream:
        while chunk := stream.read(1024 * 1024):
            digest.update(chunk)
    return digest.hexdigest()


def read_documents_public_files(path: Path, arch: str) -> dict[str, str]:
    """{SHA-256: path in the converter's tree} of the upstream files a release check admits in the olivares-documents
    package of one architecture. The list is written from the pinned upstream archives, never by hand."""
    regular_file(path, "list of public files")
    rows = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(rows, list) or not rows:
        raise ValueError(f"{path.name}: expected a list of rows")
    listed: dict[str, str] = {}
    for row in rows:
        if (
            not isinstance(row, dict)
            or set(row) != {"package", "arch", "origin", "files"}
            or row["package"] != DOCUMENTS_PACKAGE
            or row["arch"] not in ("amd64", "arm64")
            or not isinstance(row["origin"], str)
            or not re.search(r", sha256 [0-9a-f]{64}$", row["origin"])
            or not isinstance(row["files"], dict)
            or not row["files"]
        ):
            raise ValueError(f"{path.name}: malformed row")
        for name, digest in row["files"].items():
            if not name or not isinstance(digest, str) or not re.fullmatch(r"[0-9a-f]{64}", digest):
                raise ValueError(f"{path.name}: malformed file entry")
            if row["arch"] == arch:
                listed[digest] = name
    if not listed:
        raise ValueError(f"{path.name}: no row for {arch}")
    return listed


def read_checksum_rows(path: Path) -> dict[str, str]:
    regular_file(path, "checksums input")
    rows: dict[str, str] = {}
    for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        match = re.fullmatch(r"([0-9a-f]{64})  ([A-Za-z0-9][A-Za-z0-9._+-]*)", line)
        if not match:
            raise ContractError(f"malformed or unsafe checksums row {number}")
        digest, name = match.groups()
        if name in rows:
            raise ContractError(f"duplicate checksums row for {name}")
        rows[name] = digest
    if not rows:
        raise ContractError("checksums input contains zero rows")
    return rows


def _parse_deb822(text: str) -> dict[str, str]:
    fields: dict[str, str] = {}
    current = ""
    for line in text.splitlines():
        if line.startswith((" ", "\t")):
            if not current:
                raise ContractError("Debian control has an orphan continuation line")
            fields[current] += "\n" + line[1:]
            continue
        if ":" not in line:
            raise ContractError("Debian control contains a line without a field separator")
        current, value = line.split(":", 1)
        current = current.strip()
        if not current or current in fields:
            raise ContractError(f"Debian control has an empty or duplicate field: {current!r}")
        fields[current] = value.lstrip()
    return fields


def _read_ar_members(data: bytes) -> dict[str, bytes]:
    if not data.startswith(b"!<arch>\n"):
        raise ContractError("Debian package has no ar archive magic")
    members: dict[str, bytes] = {}
    offset = 8
    while offset < len(data):
        if offset + 60 > len(data):
            raise ContractError("Debian ar member header is truncated")
        header = data[offset : offset + 60]
        if header[58:60] != b"`\n":
            raise ContractError("Debian ar member header has invalid trailer")
        name = header[:16].decode("ascii", "strict").strip().rstrip("/")
        try:
            size = int(header[48:58].decode("ascii", "strict").strip())
        except ValueError as exc:
            raise ContractError("Debian ar member size is not numeric") from exc
        start = offset + 60
        end = start + size
        if end > len(data):
            raise ContractError(f"Debian ar member is truncated: {name}")
        if name in members:
            raise ContractError(f"Debian ar member is duplicated: {name}")
        members[name] = data[start:end]
        offset = end + (size % 2)
    return members


def _decompress_control(name: str, payload: bytes) -> bytes:
    try:
        if name.endswith(".gz"):
            return gzip.decompress(payload)
        if name.endswith(".xz"):
            return lzma.decompress(payload)
        if name.endswith(".bz2"):
            return bz2.decompress(payload)
        if name == "control.tar":
            return payload
    except (OSError, EOFError, lzma.LZMAError) as exc:
        raise ContractError(f"Debian control archive cannot be decompressed: {name}") from exc
    raise UnmeasurableError(f"unsupported Debian control compression: {name}")


def parse_deb(path: Path, common: dict[str, object]) -> Package:
    members = _read_ar_members(path.read_bytes())
    names = [name for name in members if name.startswith("control.tar")]
    if len(names) != 1:
        raise ContractError(f"Debian package must carry exactly one control archive, found {len(names)}")
    control_tar = _decompress_control(names[0], members[names[0]])
    try:
        with tarfile.open(fileobj=io.BytesIO(control_tar), mode="r:") as archive:
            control_members = [m for m in archive.getmembers() if m.name.lstrip("./") == "control"]
            if len(control_members) != 1:
                raise ContractError("Debian control archive must contain exactly one control file")
            extracted = archive.extractfile(control_members[0])
            if extracted is None:
                raise ContractError("Debian control file is not readable")
            control_text = extracted.read().decode("utf-8", "strict").rstrip("\n")
    except (tarfile.TarError, UnicodeError) as exc:
        raise ContractError("Debian control archive is invalid") from exc
    fields = _parse_deb822(control_text)
    for required in ("Package", "Version", "Architecture", "Description"):
        if not fields.get(required):
            raise ContractError(f"Debian control is missing {required}")
    try:
        installed_size = int(fields.get("Installed-Size", "0")) * 1024
    except ValueError as exc:
        raise ContractError("Debian Installed-Size is not numeric") from exc
    return Package(
        **common,
        name=fields["Package"],
        version=fields["Version"],
        arch=fields["Architecture"],
        description=fields["Description"],
        url=fields.get("Homepage", ""),
        license="AGPL-3.0-only",
        maintainer=fields.get("Maintainer", ""),
        installed_size=installed_size,
        control_text=control_text,
    )


def gzip_members(data: bytes) -> list[tuple[bytes, bytes]]:
    members: list[tuple[bytes, bytes]] = []
    offset = 0
    while offset < len(data):
        decoder = zlib.decompressobj(16 + zlib.MAX_WBITS)
        try:
            plain = decoder.decompress(data[offset:])
            plain += decoder.flush()
        except zlib.error as exc:
            raise ContractError(f"invalid concatenated gzip member at byte {offset}") from exc
        consumed = len(data[offset:]) - len(decoder.unused_data)
        if consumed <= 0 or not decoder.eof:
            raise ContractError(f"truncated concatenated gzip member at byte {offset}")
        members.append((data[offset : offset + consumed], plain))
        offset += consumed
    return members


def _parse_pkginfo(text: str) -> dict[str, list[str]]:
    fields: dict[str, list[str]] = {}
    current = ""
    for line in text.splitlines():
        if not line or line.startswith("#"):
            continue
        if " = " in line:
            current, value = line.split(" = ", 1)
            fields.setdefault(current, []).append(value)
        elif current and line.startswith((" ", "\t")):
            fields[current][-1] += " " + line.strip()
        else:
            raise ContractError("APK .PKGINFO contains an invalid line")
    return fields


def parse_apk(path: Path, common: dict[str, object]) -> Package:
    controls: list[tuple[bytes, dict[str, list[str]]]] = []
    for compressed, plain in gzip_members(path.read_bytes()):
        try:
            with tarfile.open(fileobj=io.BytesIO(plain), mode="r:") as archive:
                matches = [m for m in archive.getmembers() if m.name.lstrip("/") in (".PKGINFO", "./.PKGINFO")]
                if not matches:
                    continue
                if len(matches) != 1:
                    raise ContractError("APK control stream contains duplicate .PKGINFO")
                extracted = archive.extractfile(matches[0])
                if extracted is None:
                    raise ContractError("APK .PKGINFO is not readable")
                fields = _parse_pkginfo(extracted.read().decode("utf-8", "strict"))
                controls.append((compressed, fields))
        except (tarfile.TarError, UnicodeError) as exc:
            raise ContractError("APK gzip member is not a readable tar stream") from exc
    if len(controls) != 1:
        raise ContractError(f"APK must contain exactly one .PKGINFO control stream, found {len(controls)}")
    compressed, fields = controls[0]

    def one(name: str, required: bool = False) -> str:
        values = fields.get(name, [])
        if len(values) > 1:
            raise ContractError(f"APK .PKGINFO field must be singular: {name}")
        if required and not values:
            raise ContractError(f"APK .PKGINFO is missing {name}")
        return values[0] if values else ""

    try:
        installed_size = int(one("size") or "0")
        build_time = int(one("builddate") or "0")
    except ValueError as exc:
        raise ContractError("APK size/builddate is not numeric") from exc
    control_hash = "Q1" + base64.b64encode(hashlib.sha1(compressed).digest()).decode("ascii")
    depends = tuple(token for raw in fields.get("depend", []) for token in raw.split())
    return Package(
        **common,
        name=one("pkgname", True),
        version=one("pkgver", True),
        arch=one("arch", True),
        description=one("pkgdesc", True),
        url=one("url"),
        license=one("license"),
        maintainer=one("maintainer"),
        installed_size=installed_size,
        build_time=build_time,
        apk_control_hash=control_hash,
        depends=depends,
        provides=tuple(fields.get("provides", [])),
    )


def _rpm_header_entries(data: bytes, offset: int) -> tuple[list[tuple[int, int, object]], int]:
    """Each (tag, type, value) of the header section at OFFSET in its order, and where the section ends."""
    if offset + 16 > len(data) or data[offset : offset + 4] != b"\x8e\xad\xe8\x01":
        raise ContractError(f"RPM header magic is absent at byte {offset}")
    count, store_size = struct.unpack_from(">II", data, offset + 8)
    if count > 100_000 or store_size > len(data):
        raise ContractError("RPM header declares unreasonable index/store sizes")
    index_start = offset + 16
    store_start = index_start + count * 16
    end = store_start + store_size
    if end > len(data):
        raise ContractError("RPM header index/store is truncated")
    entries: list[tuple[int, int, object]] = []
    for number in range(count):
        tag, kind, relative, items = struct.unpack_from(">IIII", data, index_start + number * 16)
        position = store_start + relative
        if position < store_start or position > end:
            raise ContractError(f"RPM tag {tag} points outside its store")
        if kind in (6, 8, 9):
            strings: list[str] = []
            cursor = position
            for _ in range(items):
                try:
                    terminator = data.index(0, cursor, end)
                except ValueError as exc:
                    raise ContractError(f"RPM string tag {tag} is unterminated") from exc
                strings.append(data[cursor:terminator].decode("utf-8", "replace"))
                cursor = terminator + 1
            value: object = strings[0] if kind == 6 and items == 1 else strings
        elif kind in (2, 3, 4, 5):
            widths = {2: 1, 3: 2, 4: 4, 5: 8}
            width = widths[kind]
            if position + items * width > end:
                raise ContractError(f"RPM integer tag {tag} is truncated")
            codes = {2: "B", 3: "H", 4: "I", 5: "Q"}
            numbers = list(struct.unpack_from(">" + codes[kind] * items, data, position))
            value = numbers[0] if items == 1 else numbers
        elif kind in (0, 1, 7):
            value = data[position : position + items]
        else:
            raise UnmeasurableError(f"unsupported RPM tag type {kind} for tag {tag}")
        entries.append((tag, kind, value))
    return entries, end


def _parse_rpm_header(data: bytes, offset: int) -> tuple[dict[int, object], int]:
    entries, end = _rpm_header_entries(data, offset)
    values: dict[int, object] = {}
    for tag, _, value in entries:
        values.setdefault(tag, value)
    return values, end


# What an rpm header says of one build and not of the package: its own region, the build's time, host, rpm version,
# changelog and cookie, the times of the files, and the digests of the payload, which those times change.
RPM_BUILD_TAGS = frozenset({63, 1006, 1007, 1034, 1064, 1080, 1081, 1082, 1094, 5092, 5097})


def is_policy_built_again(served: bytes, built: bytes) -> bool:
    """Whether two rpms are one SELinux policy package built twice.

    A policy keeps its version and release while it does not change, and every release builds it. The header names each
    file by its digest and holds every dependency and script, so two builds of one package differ in RPM_BUILD_TAGS alone.
    Each must carry the payload its own header names. The lead, which no signature covers, must be the same.
    """
    if served[:96] != built[:96]:
        return False
    packages = []
    for data in (served, built):
        if data[:4] != b"\xed\xab\xee\xdb":
            raise ContractError("RPM package has no lead magic")
        _, signature_end = _rpm_header_entries(data, 96)
        entries, payload = _rpm_header_entries(data, (signature_end + 7) & ~7)
        if [value for tag, _, value in entries if tag == 5092] != [[hashlib.sha256(data[payload:]).hexdigest()]]:
            return False
        packages.append([entry for entry in entries if entry[0] not in RPM_BUILD_TAGS])
    names = [value for tag, _, value in packages[0] if tag == 1000]
    return packages[0] == packages[1] and names in ([POLICY_PACKAGE], [APPLIANCE_POLICY_PACKAGE])


def parse_rpm(path: Path, common: dict[str, object]) -> Package:
    data = path.read_bytes()
    if len(data) < 112 or data[:4] != b"\xed\xab\xee\xdb":
        raise ContractError("RPM package has no lead magic")
    _, signature_end = _parse_rpm_header(data, 96)
    header_start = (signature_end + 7) & ~7
    tags, header_end = _parse_rpm_header(data, header_start)

    def text(tag: int, label: str, required: bool = False) -> str:
        value = tags.get(tag, "")
        if isinstance(value, list):
            value = value[0] if value else ""
        if not isinstance(value, str):
            raise ContractError(f"RPM {label} tag has the wrong type")
        if required and not value:
            raise ContractError(f"RPM header is missing {label}")
        return value

    def number(tag: int, label: str) -> int:
        value = tags.get(tag, 0)
        if isinstance(value, list):
            value = value[0] if value else 0
        if not isinstance(value, int):
            raise ContractError(f"RPM {label} tag has the wrong type")
        return value

    def string_list(tag: int, label: str) -> tuple[str, ...]:
        raw = tags.get(tag, [])
        if isinstance(raw, str):
            raw = [raw]
        if not isinstance(raw, list) or any(not isinstance(item, str) for item in raw):
            raise ContractError(f"RPM {label} tag has the wrong type")
        return tuple(raw)

    return Package(
        **common,
        name=text(1000, "name", True),
        version=text(1001, "version", True),
        release=text(1002, "release", True),
        epoch=number(1003, "epoch"),
        arch=text(1022, "architecture", True),
        description=text(1005, "description", True),
        url=text(1020, "URL"),
        license=text(1014, "license"),
        maintainer=text(1015, "packager"),
        installed_size=number(1009, "installed size"),
        build_time=number(1006, "build time"),
        vendor=text(1011, "vendor"),
        group=text(1016, "group"),
        rpm_header_start=header_start,
        rpm_header_end=header_end,
        depends=string_list(1049, "requires"),
        provides=string_list(1047, "provides"),
        conflicts=string_list(1054, "conflicts"),
        obsoletes=string_list(1090, "obsoletes"),
    )


def _base_version(package: Package) -> str:
    value = package.version
    if package.format == "deb":
        value = value.split(":", 1)[-1].split("-", 1)[0]
    elif package.format == "apk":
        value = re.sub(r"-r[0-9]+$", "", value)
    return value


def _rpm_vercmp(left: str, right: str) -> int:
    """Compare two RPM version or release strings using librpm's rpmvercmp ordering."""
    if left == right:
        return 0
    i = j = 0
    len_l, len_r = len(left), len(right)
    while i < len_l or j < len_r:
        while i < len_l and not left[i].isalnum() and left[i] not in "~^":
            i += 1
        while j < len_r and not right[j].isalnum() and right[j] not in "~^":
            j += 1
        if (i < len_l and left[i] == "~") or (j < len_r and right[j] == "~"):
            if not (i < len_l and left[i] == "~"):
                return 1
            if not (j < len_r and right[j] == "~"):
                return -1
            i += 1
            j += 1
            continue
        if (i < len_l and left[i] == "^") or (j < len_r and right[j] == "^"):
            if i >= len_l:
                return -1
            if j >= len_r:
                return 1
            if left[i] != "^":
                return 1
            if right[j] != "^":
                return -1
            i += 1
            j += 1
            continue
        if i >= len_l or j >= len_r:
            break
        is_num = left[i].isdigit()
        start_i, start_j = i, j
        if is_num:
            while i < len_l and left[i].isdigit():
                i += 1
            while j < len_r and right[j].isdigit():
                j += 1
        else:
            while i < len_l and left[i].isalpha():
                i += 1
            while j < len_r and right[j].isalpha():
                j += 1
        seg_l, seg_r = left[start_i:i], right[start_j:j]
        if not seg_r:
            return 1 if is_num else -1
        if is_num:
            seg_l = seg_l.lstrip("0")
            seg_r = seg_r.lstrip("0")
            if len(seg_l) != len(seg_r):
                return 1 if len(seg_l) > len(seg_r) else -1
        if seg_l != seg_r:
            return 1 if seg_l > seg_r else -1
    if i >= len_l and j >= len_r:
        return 0
    return 1 if i < len_l else -1


def parse_rpm_evr(text: str) -> tuple[int, str, str]:
    """Parse EPOCH:VERSION-RELEASE (or VERSION-RELEASE with epoch 0)."""
    raw = text.strip()
    if ":" in raw:
        epoch_text, rest = raw.split(":", 1)
        if not epoch_text.isdigit():
            raise UnmeasurableError(f"invalid RPM EVR epoch: {text!r}")
        epoch = int(epoch_text)
    else:
        epoch = 0
        rest = raw
    if "-" not in rest:
        raise UnmeasurableError(f"RPM EVR must carry VERSION-RELEASE: {text!r}")
    version, release = rest.rsplit("-", 1)
    if not version or not release:
        raise UnmeasurableError(f"RPM EVR has empty version or release: {text!r}")
    return epoch, version, release


def compare_rpm_evr(left: tuple[int, str, str], right: tuple[int, str, str]) -> int:
    """Return -1, 0, or 1 comparing two (epoch, version, release) tuples."""
    if left[0] != right[0]:
        return 1 if left[0] > right[0] else -1
    ver_cmp = _rpm_vercmp(left[1], right[1])
    if ver_cmp != 0:
        return ver_cmp
    return _rpm_vercmp(left[2], right[2])


def format_rpm_evr(evr: tuple[int, str, str]) -> str:
    return f"{evr[0]}:{evr[1]}-{evr[2]}"


def unpaired_policy_refusal_message(
    policy_evr: tuple[int, str, str],
    ceiling_evr: tuple[int, str, str] = SERVER_BASELINE_POLICY_EVR,
) -> str:
    """Two-line actionable refusal when a Community-only policy bump exceeds the Server ceiling."""
    return (
        f"refusing Community-only {POLICY_PACKAGE} {format_rpm_evr(policy_evr)} > "
        f"Server baseline {format_rpm_evr(ceiling_evr)}: installed Server appliances pin "
        f"{APPLIANCE_POLICY_PACKAGE} to the exact policy EVR, so an unpaired bump breaks dnf upgrade (best=True).\n"
        f"Wait for the matching olivares-server release and publish in one full run, or publish "
        f"{APPLIANCE_POLICY_PACKAGE} of the same EVR beside it (inventory community-paired); "
        f"do not raise SERVER_BASELINE_POLICY_EVR while un-upgraded Server hosts remain."
    )


def validate_shared_rpm_packages(
    packages: list[Package],
    *,
    require_server_pair: bool = False,
    require_policy_pair_only: bool = False,
    max_unpaired_policy_evr: tuple[int, str, str] | None = None,
) -> None:
    """Enforce shared-repository RPM safety and policy/appliance pairing invariants.

    require_server_pair: the full shape, both policies and olivares-appliance-base.
    require_policy_pair_only: the paired shape, both policies and no olivares-appliance-base.
    Neither: both appliance packages or none (a bumped unpaired policy is refused past the ceiling).
    """
    rpms = [package for package in packages if package.format == "rpm"]
    for package in rpms:
        if package.name in FORBIDDEN_SHARED_RPM_NAMES:
            raise ContractError(f"forbidden package for shared repository: {package.name} ({package.source_name})")
        for relation, entries in (
            ("provides", package.provides),
            ("conflicts", package.conflicts),
            ("obsoletes", package.obsoletes),
        ):
            for entry in entries:
                cap = entry.split()[0]
                if cap in FORBIDDEN_DISTRO_PACKAGES:
                    raise ContractError(
                        f"RPM {package.source_name} {relation} forbidden distribution package {cap!r}"
                    )

    by_name_arch = {(package.name, package.arch): package for package in rpms}
    policy = by_name_arch.get((POLICY_PACKAGE, "noarch"))
    appliance_policy = by_name_arch.get((APPLIANCE_POLICY_PACKAGE, "noarch"))
    appliance_base = by_name_arch.get((APPLIANCE_BASE_PACKAGE, "x86_64"))
    product_x86_64 = by_name_arch.get(("olivares", "x86_64"))

    if require_server_pair:
        if policy is not None and appliance_policy is None:
            raise ContractError(
                f"refusing to publish {POLICY_PACKAGE} without matching {APPLIANCE_POLICY_PACKAGE}"
            )
        if appliance_policy is not None and policy is None:
            raise ContractError(
                f"refusing to publish {APPLIANCE_POLICY_PACKAGE} without {POLICY_PACKAGE}"
            )
        if appliance_policy is not None and appliance_base is None:
            raise ContractError(
                f"refusing to publish {APPLIANCE_POLICY_PACKAGE} without {APPLIANCE_BASE_PACKAGE}"
            )
    elif require_policy_pair_only:
        if policy is None or appliance_policy is None:
            raise ContractError(
                f"refusing to publish the paired shape without both {POLICY_PACKAGE} and {APPLIANCE_POLICY_PACKAGE}"
            )
        if appliance_base is not None:
            raise ContractError(
                f"refusing to publish {APPLIANCE_BASE_PACKAGE} in the paired shape: it is the full release's"
            )
    else:
        if (appliance_policy is None) != (appliance_base is None):
            raise ContractError(
                f"refusing to publish partial Server appliance RPM pair "
                f"({APPLIANCE_BASE_PACKAGE} and {APPLIANCE_POLICY_PACKAGE} must appear together)"
            )
        if (
            max_unpaired_policy_evr is not None
            and policy is not None
            and appliance_policy is None
            and product_x86_64 is not None
        ):
            policy_evr = (policy.epoch, policy.version, policy.release)
            if compare_rpm_evr(policy_evr, max_unpaired_policy_evr) > 0:
                raise ContractError(unpaired_policy_refusal_message(policy_evr, max_unpaired_policy_evr))
    if policy is not None and appliance_policy is not None:
        policy_evr = (policy.epoch, policy.version, policy.release)
        appliance_evr = (appliance_policy.epoch, appliance_policy.version, appliance_policy.release)
        if policy_evr != appliance_evr:
            raise ContractError(
                f"{APPLIANCE_POLICY_PACKAGE} EVR {appliance_evr} differs from {POLICY_PACKAGE} EVR {policy_evr}"
            )
    if appliance_base is not None:
        if product_x86_64 is None:
            raise ContractError(f"refusing to publish {APPLIANCE_BASE_PACKAGE} without x86_64 olivares provider")
        if _base_version(appliance_base) != _base_version(product_x86_64):
            raise ContractError(
                f"{APPLIANCE_BASE_PACKAGE} version {appliance_base.version!r} differs from olivares {product_x86_64.version!r}"
            )


def load_release_packages(
    checksums: Path,
    artifact_dir: Path,
    version: str,
    inventory: str = "release",
    *,
    server_checksums: Path | None = None,
    server_artifact_dir: Path | None = None,
    max_unpaired_policy_evr: tuple[int, str, str] | None = SERVER_BASELINE_POLICY_EVR,
) -> list[Package]:
    if inventory == "community-build":
        spec = COMMUNITY_BUILD_INVENTORY
    elif inventory in INVENTORIES:
        spec = ()  # by version, once it is checked below
    else:
        raise UnmeasurableError(f"unknown package inventory: {inventory}")
    version_re = (
        r"(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-rc\.[1-9][0-9]*)?"
        if inventory == "candidate"
        else r"(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)"
    )
    if not re.fullmatch(version_re, version):
        raise UnmeasurableError("version must be MAJOR.MINOR.PATCH")
    spec = spec or inventory_entries(version, inventory)
    if not artifact_dir.is_dir():
        raise UnmeasurableError(f"artifact directory is missing: {artifact_dir}")
    if (server_checksums is None) != (server_artifact_dir is None):
        raise UnmeasurableError("server_checksums and server_artifact_dir must be supplied together")
    if server_artifact_dir is not None and not server_artifact_dir.is_dir():
        raise UnmeasurableError(f"server artifact directory is missing: {server_artifact_dir}")

    rows = read_checksum_rows(checksums)
    server_rows = read_checksum_rows(server_checksums) if server_checksums is not None else {}

    asset_re = CANDIDATE_ASSET_NAME if inventory == "candidate" else ASSET_NAME
    documents_re = CANDIDATE_DOCUMENTS_ASSET_NAME if inventory == "candidate" else DOCUMENTS_ASSET_NAME
    policy_re = CANDIDATE_POLICY_ASSET_NAME if inventory == "candidate" else POLICY_ASSET_NAME

    # (filename, expected_pkg_name, asset_arch, fmt, source_rows, source_dir)
    selected: list[tuple[str, str, str, str, dict[str, str], Path]] = []
    seen_names: set[str] = set()

    def scan(table: dict[str, str], directory: Path, include_community: bool, include_server: bool) -> None:
        for name in table:
            if include_community:
                match = asset_re.fullmatch(name)
                if match and match.group("version") == version:
                    if name in seen_names:
                        raise ContractError(f"duplicate native asset across checksum tables: {name}")
                    seen_names.add(name)
                    selected.append((name, "olivares", match.group("asset_arch"), match.group("format"), table, directory))
                    continue
                doc_match = documents_re.fullmatch(name)
                if doc_match and doc_match.group("version") == version:
                    if name in seen_names:
                        raise ContractError(f"duplicate documents asset across checksum tables: {name}")
                    seen_names.add(name)
                    selected.append(
                        (
                            name,
                            DOCUMENTS_PACKAGE,
                            doc_match.group("asset_arch"),
                            doc_match.group("format"),
                            table,
                            directory,
                        )
                    )
                    continue
                policy = policy_re.fullmatch(name)
                if policy and policy.group("version") == version:
                    if name in seen_names:
                        raise ContractError(f"duplicate policy asset across checksum tables: {name}")
                    seen_names.add(name)
                    selected.append((name, POLICY_PACKAGE, "noarch", "rpm", table, directory))
                    continue
            if include_server and inventory == "community-paired":
                paired_match = COMMUNITY_APPLIANCE_POLICY_ASSET_NAME.fullmatch(name)
                if paired_match and paired_match.group("version") == version:
                    if name in seen_names:
                        raise ContractError(f"duplicate appliance policy asset across checksum tables: {name}")
                    seen_names.add(name)
                    selected.append((name, APPLIANCE_POLICY_PACKAGE, "noarch", "rpm", table, directory))
                    continue
            if include_server and inventory == "release":
                base_match = APPLIANCE_BASE_ASSET_NAME.fullmatch(name)
                if base_match and base_match.group("version") == version:
                    if name in seen_names:
                        raise ContractError(f"duplicate appliance asset across checksum tables: {name}")
                    seen_names.add(name)
                    selected.append((name, APPLIANCE_BASE_PACKAGE, "amd64", "rpm", table, directory))
                    continue
                app_policy_match = APPLIANCE_POLICY_ASSET_NAME.fullmatch(name)
                if app_policy_match and app_policy_match.group("version") == version:
                    if name in seen_names:
                        raise ContractError(f"duplicate appliance policy asset across checksum tables: {name}")
                    seen_names.add(name)
                    selected.append((name, APPLIANCE_POLICY_PACKAGE, "noarch", "rpm", table, directory))
                    continue
            # Explicitly reject olivares-logos if it ever appears in a checksum table for a shared repo.
            if name.startswith("olivares-logos") and name.endswith(".rpm"):
                raise ContractError(f"forbidden package for shared repository: {name}")

    if server_checksums is not None and server_artifact_dir is not None:
        scan(rows, artifact_dir, include_community=True, include_server=False)
        scan(server_rows, server_artifact_dir, include_community=False, include_server=True)
    else:
        scan(rows, artifact_dir, include_community=True, include_server=(inventory in ("release", "community-paired")))

    expected_names = {inventory_asset_name(version, arch, fmt, pkg, inventory) for pkg, arch, fmt in spec}
    got_names = {item[0] for item in selected}
    if got_names != expected_names:
        missing = sorted(expected_names - got_names)
        extra = sorted(got_names - expected_names)
        raise ContractError(f"native package inventory is not exact; missing={missing}, extra={extra}")

    packages: list[Package] = []
    parsers = {"deb": parse_deb, "rpm": parse_rpm, "apk": parse_apk}
    for name, expected_pkg, asset_arch, fmt, table, directory in sorted(selected, key=lambda item: item[0]):
        path = directory / name
        regular_file(path, f"release asset {name}")
        digest = digest_file(path)
        if digest != table[name]:
            raise ContractError(f"release asset digest differs from checksums.txt: {name}")
        common: dict[str, object] = {
            "source_name": name,
            "source_path": path,
            "format": fmt,
            "asset_arch": asset_arch,
            "sha256": digest,
            "size": path.stat().st_size,
        }
        package = parsers[fmt](path, common)
        expected_arch = INTERNAL_ARCHES[package.format][package.asset_arch]
        if expected_pkg in (POLICY_PACKAGE, APPLIANCE_POLICY_PACKAGE):
            if (package.name, package.arch) != (expected_pkg, "noarch"):
                raise ContractError(
                    f"policy asset is {package.name} {package.arch}, not {expected_pkg} noarch: {name}"
                )
            packages.append(package)
            continue
        if package.name != expected_pkg:
            raise ContractError(
                f"native asset has unexpected internal package name {package.name!r}, want {expected_pkg!r}: {name}"
            )
        if _base_version(package) != version:
            raise ContractError(
                f"native asset internal version {package.version!r} differs from release {version}: {name}"
            )
        if package.arch != expected_arch:
            raise ContractError(
                f"native asset architecture {package.arch!r} differs from filename {package.asset_arch}: {name}"
            )
        packages.append(package)

    validate_shared_rpm_packages(
        packages,
        require_server_pair=(inventory == "release"),
        require_policy_pair_only=(inventory == "community-paired"),
        max_unpaired_policy_evr=(max_unpaired_policy_evr if inventory == "community-release" else None),
    )
    return packages


def package_record_version(package: Package) -> str:
    """The version a manifest row records for PACKAGE."""
    return f"{package.version}-{package.release}" if package.format == "rpm" else package.version


def parse_previous_package(path: Path, row: dict[str, object], version: str) -> Package:
    """The package file PATH as ROW of the previous release VERSION describes it, or refuse."""
    asset = str(row["asset"])
    regular_file(path, f"previous release package {asset}")
    digest = digest_file(path)
    if (digest, path.stat().st_size) != (row["sha256"], row["size"]):
        raise ContractError(f"{asset} is not the file the signed manifest records for the previous release")
    fmt = {"apt": "deb"}.get(str(row["format"]), str(row["format"]))
    spec = next(spec for spec in previous_record_specs(version) if spec.asset == asset)
    package = {"deb": parse_deb, "rpm": parse_rpm, "apk": parse_apk}[fmt](
        path,
        {
            "source_name": asset,
            "source_path": path,
            "format": fmt,
            "asset_arch": spec.asset_arch,
            "sha256": digest,
            "size": path.stat().st_size,
        },
    )
    if (package.name, package.arch, _base_version(package), package_record_version(package)) != (
        spec.package_name, spec.internal_arch, version, row["version"]
    ):
        raise ContractError(f"{asset} is {package.name} {package.version} {package.arch}, not what its row records")
    return package


def load_previous_release(directory: Path, current: str) -> tuple[str, list[Package]]:
    """The previous release inspect-package-channel.py took from the live channel for the release CURRENT.

    DIRECTORY holds PREVIOUS_RELEASE_FILE (the version and its rows of the signed stable manifest) and each file under
    its asset name, as the channel serves it: an rpm keeps its published header signature.
    """
    source = directory / PREVIOUS_RELEASE_FILE
    if not directory.is_dir() or directory.is_symlink():
        raise UnmeasurableError(f"previous release directory is missing: {directory}")
    regular_file(source, "previous release record")
    try:
        value = json.loads(source.read_text(encoding="utf-8"))
    except (UnicodeError, json.JSONDecodeError) as exc:
        raise ContractError(f"{PREVIOUS_RELEASE_FILE} is not readable JSON") from exc
    version, rows = check_previous_release(current, "stable", value)
    present = {path.name for path in directory.iterdir()}
    wanted = {PREVIOUS_RELEASE_FILE, *(str(row["asset"]) for row in rows)}
    if present != wanted:
        raise ContractError(f"previous release directory is not exact: {sorted(present ^ wanted)}")
    return version, [parse_previous_package(directory / str(row["asset"]), row, version) for row in rows]


def rpm_tree_arches(packages: list[Package]) -> list[str]:
    """The rpm-md trees a repository serves: one per architecture of the archful rpms."""
    return sorted({package.arch for package in packages if package.format == "rpm" and package.arch != "noarch"})


def rpm_tree_packages(packages: list[Package], arch: str) -> list[Package]:
    """What the rpm-md tree of ARCH serves, by name.

    x86_64 serves olivares, olivares-appliance-base, olivares-selinux, and olivares-appliance-selinux
    (all four in the release inventory, all but the base in the paired one). aarch64 serves olivares and olivares-selinux
    only (no ARM64 Server exists yet, so olivares-appliance-selinux stays in x86_64 only).
    """
    result = []
    for package in packages:
        if package.format != "rpm":
            continue
        if package.arch == arch:
            result.append(package)
        elif package.arch == "noarch":
            if package.name == APPLIANCE_POLICY_PACKAGE and arch != "x86_64":
                continue
            result.append(package)
    return sorted(result, key=lambda package: package.name)


def write_canonical_json(path: Path, value: object) -> None:
    path.write_text(json.dumps(value, indent=2, sort_keys=True, ensure_ascii=False) + "\n", encoding="utf-8")


if __name__ == "__main__":
    import sys

    if sys.argv[1:] == ["--print-server-baseline-policy-evr"]:
        print(SERVER_BASELINE_POLICY_EVR_TEXT)
        raise SystemExit(0)
    print(
        "usage: package_repository_lib.py --print-server-baseline-policy-evr",
        file=sys.stderr,
    )
    raise SystemExit(2)
