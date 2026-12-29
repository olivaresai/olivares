#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Build olivares-documents, the offline MarkItDown converter package for Debian/Ubuntu (.deb)
and RHEL/Fedora/openSUSE (.rpm) installations, using a pinned standalone CPython 3.12 runtime
and the hash-locked wheel closure in modules/documents/requirements.txt."""

from __future__ import annotations

import argparse
import csv
import datetime
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import urllib.error
import urllib.parse
import urllib.request

from collect_python_wheel_licenses import collect_wheel_licenses
from package_repository_lib import digest_file, read_documents_public_files, regular_file

ARCHES = ("amd64", "arm64")
FORMATS = ("deb", "rpm")
VERSION_RE = re.compile(
    r"^(?:[1-9]|1[0-9]|2[0-4])\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)"
    r"(?:-rc\.[1-9][0-9]*|-SNAPSHOT-[A-Za-z0-9]+|~ci\.[0-9]+)?$"
)
SHA256_RE = re.compile(r"^[0-9a-f]{64}$")
UV_IMAGE_RE = re.compile(r"^ghcr\.io/astral-sh/uv:[0-9]+\.[0-9]+\.[0-9]+@sha256:[0-9a-f]{64}$")
PBS_URL_RE = re.compile(
    r"^https://github\.com/(astral-sh/python-build-standalone)/releases/download/([^/\s]+)/([^/\s]+\.tar\.gz)$"
)

# Stdlib and build trees unused by MarkItDown and its PDF/image helper.
PRUNE_REL_PATHS = (
    "lib/python3.12/site-packages",
    "lib/python3.12/test",
    "lib/python3.12/idlelib",
    "lib/python3.12/tkinter",
    "lib/python3.12/turtledemo",
    "lib/python3.12/ensurepip",
    "lib/python3.12/lib2to3",
    "lib/python3.12/curses",
    "lib/python3.12/venv",
    "include",
    "share",
    "lib/pkgconfig",
)
PRUNE_GLOBS = (
    "lib/python3.12/config-3.12-*",
    "lib/python3.12/lib-dynload/_tkinter*.so",
    "lib/python3.12/lib-dynload/_curses*.so",
    "lib/python3.12/lib-dynload/readline*.so",
    "lib/libtcl*",
    "lib/libtk*",
    "lib/tcl*",
    "lib/tk*",
    "lib/itcl*",
    "lib/thread*",
    "lib/Tix*",
    "lib/libncurses*",
    "bin/pip*",
    "bin/idle*",
    "bin/pydoc*",
    "bin/2to3*",
    "bin/python3-config",
    "bin/python3.12-config",
)

# Site-packages paths unused at runtime by MarkItDown and its PDF/image helper:
# - bin/ carries the 31 MiB unused magika CLI binary and host-shebang console scripts;
# - .lock is uv's world-writable lock file left inside --target;
# - third-party test suites carry fixtures/data unused at runtime;
# - onnxruntime's model tools and sample models, and its C library: magika loads a model through the Python binding,
#   which links that library's code itself;
# - numpy/f2py compiles Fortran.
SITE_PRUNE_REL_PATHS = (
    "bin",
    ".lock",
    "pandas/tests",
    "certifi/tests",
    "onnxruntime/backend",
    "onnxruntime/datasets",
    "onnxruntime/quantization",
    "onnxruntime/tools",
    "onnxruntime/transformers",
    "numpy/f2py",
)
# Files no running Python reads: type stubs, C and Cython headers, static libraries. RECORD lists the files of the wheel,
# many of them left out here; the license collector reads it first.
SITE_PRUNE_GLOBS = (
    "onnxruntime/capi/libonnxruntime.so*",
    "*.dist-info/RECORD",
    "**/*.pyi",
    "**/*.h",
    "**/*.pxd",
    "**/*.a",
)
# Locked distributions the converter never loads: onnxruntime declares protobuf for its model tools only.
UNUSED_DISTRIBUTIONS = ("protobuf",)


def host_arch() -> str:
    mapped = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}.get(
        platform.machine().lower()
    )
    if mapped is None:
        raise ValueError(f"unsupported build host architecture: {platform.machine()!r}")
    return mapped


def load_pins(root: Path) -> dict:
    pin_path = root / "packaging/documents/python-standalone.json"
    regular_file(pin_path, "python-standalone.json")
    data = json.loads(pin_path.read_text(encoding="utf-8"))
    uv_image = data.get("uv_image", "")
    if not UV_IMAGE_RE.fullmatch(uv_image):
        raise ValueError(f"python-standalone.json: invalid uv_image {uv_image!r}")
    dockerfile = root / "packaging/container/Dockerfile.release"
    if dockerfile.is_file() and uv_image not in dockerfile.read_text(encoding="utf-8"):
        raise ValueError(
            "python-standalone.json uv_image does not match packaging/container/Dockerfile.release"
        )
    uv_bin_sha = data.get("uv_bin_sha256")
    if not isinstance(uv_bin_sha, dict) or set(uv_bin_sha) != set(ARCHES):
        raise ValueError(f"python-standalone.json must pin uv_bin_sha256 for {ARCHES}")
    for arch in ARCHES:
        if not SHA256_RE.fullmatch(str(uv_bin_sha.get(arch, ""))):
            raise ValueError(f"python-standalone.json: invalid uv_bin_sha256 for {arch}")
    py_ver = str(data.get("python_version", ""))
    if not re.fullmatch(r"3\.12\.[0-9]+", py_ver):
        raise ValueError(f"python-standalone.json: expected Python 3.12.x, got {py_ver!r}")
    archives = data.get("archives")
    if not isinstance(archives, dict) or set(archives) != set(ARCHES):
        raise ValueError(f"python-standalone.json must pin archives for {ARCHES}")
    for arch in ARCHES:
        entry = archives[arch]
        if not isinstance(entry, dict):
            raise ValueError(f"python-standalone.json: archive {arch} must be an object")
        url = entry.get("url", "")
        sha = entry.get("sha256", "")
        plat = entry.get("platform", "")
        if not PBS_URL_RE.fullmatch(url):
            raise ValueError(f"python-standalone.json: invalid URL for {arch}: {url!r}")
        if not SHA256_RE.fullmatch(sha):
            raise ValueError(f"python-standalone.json: invalid sha256 for {arch}: {sha!r}")
        if not re.fullmatch(r"(x86_64|aarch64)-unknown-linux-gnu", plat):
            raise ValueError(f"python-standalone.json: invalid platform for {arch}: {plat!r}")
    components = data.get("runtime_components")
    if not isinstance(components, list) or not components:
        raise ValueError("python-standalone.json must list runtime_components for SBOM and licenses")
    rt_lic_dir = root / "packaging/documents/runtime-licenses"
    for comp in components:
        if not isinstance(comp, dict) or not comp.get("name") or not comp.get("version") or not comp.get("spdx_license"):
            raise ValueError(f"python-standalone.json: malformed runtime_component {comp!r}")
        lic_file = comp.get("license_file", "")
        if lic_file:
            regular_file(rt_lic_dir / lic_file, f"runtime license {lic_file}")
    return data


def check_inputs(root: Path) -> dict:
    pins = load_pins(root)
    for rel in (
        "packaging/documents/PYTHON-NOTICE.txt",
        "packaging/documents/postinstall.sh",
        "packaging/documents/deb-postinstall.sh",
        "packaging/documents/deb-postremove.sh",
        "packaging/documents/public-files.json",
        "packaging/apparmor/olivares-documents.conf",
        "modules/documents/requirements.txt",
        "modules/documents/MarkItDown-LICENSE.txt",
        "LICENSE",
        "NOTICE",
        "LICENSING.md",
        "DISCLAIMER.md",
    ):
        regular_file(root / rel, rel)
    wheel_lic_dir = root / "packaging/documents/wheel-licenses"
    if not wheel_lic_dir.is_dir():
        raise ValueError("packaging/documents/wheel-licenses directory is missing")
    return pins


def cache_dir() -> Path:
    raw = os.environ.get("OLIVARES_DOCUMENTS_CACHE_DIR")
    if raw:
        return Path(raw)
    xdg = os.environ.get("XDG_CACHE_HOME")
    base = Path(xdg) if xdg else Path.home() / ".cache"
    return base / "olivares/documents"


def ensure_uv(uv_image: str, uv_bin_sha256: dict[str, str], cache: Path) -> Path:
    """Extract and SHA-256-verify the pinned /uv binary; re-verify cached binary on every use."""
    arch = host_arch()
    expected_sha = uv_bin_sha256[arch]
    cached = cache / f"uv-{arch}-{expected_sha[:16]}"
    if cached.is_file() and not cached.is_symlink():
        if digest_file(cached) == expected_sha:
            if not os.access(cached, os.X_OK):
                cached.chmod(0o755)
            return cached
        cached.unlink()
    engine = os.environ.get("OLIVARES_CONTAINER_ENGINE") or shutil.which("docker") or shutil.which("podman")
    if not engine:
        raise RuntimeError("build-documents-package.py needs docker or podman to extract the pinned uv binary")
    cache.mkdir(parents=True, exist_ok=True)
    cid = subprocess.check_output([engine, "create", uv_image, "/uv"], text=True).strip()
    tmp = cache / f".uv-{arch}-{expected_sha[:16]}.{os.getpid()}"
    try:
        subprocess.run([engine, "cp", f"{cid}:/uv", str(tmp)], check=True)
        got = digest_file(tmp)
        if got != expected_sha:
            raise ValueError(f"extracted uv binary ({arch}) sha256 mismatch: got {got}, want {expected_sha}")
        tmp.chmod(0o755)
        os.replace(tmp, cached)
    finally:
        subprocess.run([engine, "rm", "-f", cid], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if tmp.exists():
            tmp.unlink()
    return cached


def open_release_asset(url: str):
    """The pinned asset from github.com, or from the release API when the download front does not answer."""
    try:
        return urllib.request.urlopen(url, timeout=180)
    except (urllib.error.URLError, TimeoutError) as err:
        match = PBS_URL_RE.fullmatch(url)
        if match is None:
            raise
        print(f"build-documents-package: {url}: {err}; asking the release API", file=sys.stderr)
    repo, tag, name = match.group(1), match.group(2), urllib.parse.unquote(match.group(3))
    headers = {"User-Agent": "olivares-build"}
    if token := os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN"):
        headers["Authorization"] = f"Bearer {token}"
    api = f"https://api.github.com/repos/{repo}/releases/tags/{tag}"
    with urllib.request.urlopen(urllib.request.Request(api, headers=headers), timeout=60) as resp:
        assets = json.load(resp)["assets"]
    found = [asset["url"] for asset in assets if asset["name"] == name]
    if len(found) != 1:
        raise ValueError(f"release {tag} of {repo} has {len(found)} assets named {name}")
    # urllib carries headers over a redirect, and the asset redirects to a storage host: the token stays here.
    request = urllib.request.Request(found[0], headers={"User-Agent": "olivares-build", "Accept": "application/octet-stream"})
    return urllib.request.urlopen(request, timeout=180)


def fetch_verified(url: str, expected_sha256: str, cache: Path, label: str) -> Path:
    cache.mkdir(parents=True, exist_ok=True)
    target = cache / f"{expected_sha256}.tar.gz"
    if target.is_file() and digest_file(target) == expected_sha256:
        return target
    tmp = cache / f".{expected_sha256}.{os.getpid()}.part"
    try:
        with open_release_asset(url) as resp, tmp.open("wb") as out:
            hasher = hashlib.sha256()
            while chunk := resp.read(1024 * 1024):
                out.write(chunk)
                hasher.update(chunk)
        got = hasher.hexdigest()
        if got != expected_sha256:
            raise ValueError(f"{label} sha256 mismatch: got {got}, want {expected_sha256}")
        os.replace(tmp, target)
        return target
    finally:
        if tmp.exists():
            tmp.unlink()


def safe_extract_tar_gz(archive: Path, dest: Path) -> None:
    dest_resolved = dest.resolve()
    with tarfile.open(archive, "r:gz") as tf:
        for member in tf.getmembers():
            member_path = (dest / member.name).resolve()
            if not (member_path == dest_resolved or dest_resolved in member_path.parents):
                raise ValueError(f"tar member escapes destination: {member.name}")
        tf.extractall(dest)


def _remove(target: Path) -> None:
    if target.is_dir() and not target.is_symlink():
        shutil.rmtree(target)
    elif target.exists() or target.is_symlink():
        target.unlink()


def prune_runtime(converter: Path) -> None:
    """Remove the parts of the standalone CPython runtime the converter never uses."""
    for rel in PRUNE_REL_PATHS:
        _remove(converter / rel)
    for pattern in PRUNE_GLOBS:
        for matched in list(converter.glob(pattern)):
            _remove(matched)


def drop_unused_distributions(site: Path) -> None:
    """Remove the whole of each distribution in UNUSED_DISTRIBUTIONS, before its license and SBOM entry are collected."""
    for name in UNUSED_DISTRIBUTIONS:
        found = list(site.glob(f"{name}-*.dist-info"))
        if len(found) != 1:
            raise ValueError(f"expected one installed {name} distribution to leave out, found {len(found)}")
        with (found[0] / "RECORD").open(encoding="utf-8", newline="") as record:
            members = [Path(row[0]) for row in csv.reader(record) if row]
        for rel in members:
            if rel.is_absolute() or ".." in rel.parts:
                continue
            _remove(site / rel)
            for parent in list(rel.parents)[:-1]:
                if (site / parent).is_dir() and not any((site / parent).iterdir()):
                    (site / parent).rmdir()
        _remove(found[0])


def prune_site_packages(site: Path) -> None:
    """Remove unused runtime binaries, uv lock files, development files, third-party test suites and stray __pycache__."""
    for rel in SITE_PRUNE_REL_PATHS:
        _remove(site / rel)
    for pattern in SITE_PRUNE_GLOBS:
        for matched in sorted(site.glob(pattern)):
            _remove(matched)
    for lock in site.glob("*.lock"):
        if lock.is_dir() and not lock.is_symlink():
            shutil.rmtree(lock)
        else:
            lock.unlink()
    # Remove every nested tests/ directory (e.g. numpy/**/tests, pandas/tests, certifi/tests)
    # while keeping runtime helper packages such as numpy/testing intact.
    for path in sorted(site.rglob("tests"), key=lambda p: len(p.parts), reverse=True):
        if path.is_dir() and not path.is_symlink():
            shutil.rmtree(path)
    for cache_dir_path in sorted(site.rglob("__pycache__"), key=lambda p: len(p.parts), reverse=True):
        if cache_dir_path.is_dir() and not cache_dir_path.is_symlink():
            shutil.rmtree(cache_dir_path)


def compile_bytecode_reproducibly(compiler_python: Path, converter: Path) -> None:
    """Compile stdlib and site-packages bytecode deterministically with unchecked-hash invalidation
    and canonical installed paths (no build-host temp paths in co_filename)."""
    lib_dir = converter / "lib/python3.12"
    for pycache in sorted(lib_dir.rglob("__pycache__"), key=lambda p: len(p.parts), reverse=True):
        if pycache.is_dir() and not pycache.is_symlink():
            shutil.rmtree(pycache)
    subprocess.run(
        [
            str(compiler_python),
            "-B",
            "-I",
            "-m",
            "compileall",
            "-f",
            "--invalidation-mode",
            "unchecked-hash",
            "-q",
            "-s",
            str(converter),
            "-p",
            "/usr/lib/olivares/markitdown",
            str(lib_dir),
        ],
        env=dict(os.environ, PYTHONHASHSEED="0"),
        check=True,
    )


def drop_compiled_copies(converter: Path, listed: dict[str, str]) -> None:
    """Ship no bytecode for a listed source. The release checks admit a listed file by its exact upstream bytes;
    bytecode made here repeats its text and is nobody's upstream file. Python compiles the source when it loads it."""
    for source in sorted(converter.rglob("*.py")):
        if source.is_symlink() or digest_file(source) not in listed:
            continue
        for compiled in source.parent.glob(f"__pycache__/{source.stem}.cpython-312*.pyc"):
            compiled.unlink()


def normalize_tree_mtime(root: Path, epoch: int) -> None:
    for dirpath, dirnames, filenames in os.walk(root):
        for name in filenames:
            p = Path(dirpath) / name
            if not p.is_symlink():
                os.utime(p, (epoch, epoch))
        for name in dirnames:
            p = Path(dirpath) / name
            if not p.is_symlink():
                os.utime(p, (epoch, epoch))
    os.utime(root, (epoch, epoch))


def _spdx_id(prefix: str, name: str) -> str:
    clean = re.sub(r"[^A-Za-z0-9.-]+", "-", name).strip("-")
    return f"SPDXRef-{prefix}-{clean}"


def generate_documents_sbom(
    pins: dict,
    wheels: list[dict],
    version: str,
    arch: str,
    stamp: str,
) -> dict:
    """Build a deterministic SPDX 2.3 JSON SBOM covering olivares-documents, its bundled
    standalone CPython runtime components, and every hash-locked Python wheel."""
    root_id = "SPDXRef-Package-olivares-documents"
    packages: list[dict] = [
        {
            "SPDXID": root_id,
            "name": "olivares-documents",
            "versionInfo": version,
            "downloadLocation": "NOASSERTION",
            "filesAnalyzed": False,
            "supplier": "Organization: Olivares AI",
            "licenseConcluded": "AGPL-3.0-only",
            "licenseDeclared": "AGPL-3.0-only",
            "comment": f"Offline MarkItDown document converter package for linux/{arch}.",
        }
    ]
    relationships: list[dict] = [
        {
            "spdxElementId": "SPDXRef-DOCUMENT",
            "relationshipType": "DESCRIBES",
            "relatedSpdxElement": root_id,
        }
    ]
    for comp in sorted(pins["runtime_components"], key=lambda c: c["name"].lower()):
        spdx_id = _spdx_id("Runtime", comp["name"])
        packages.append(
            {
                "SPDXID": spdx_id,
                "name": comp["name"],
                "versionInfo": comp["version"],
                "downloadLocation": pins["archives"][arch]["url"],
                "filesAnalyzed": False,
                "licenseConcluded": comp["spdx_license"],
                "licenseDeclared": comp["spdx_license"],
            }
        )
        relationships.append(
            {
                "spdxElementId": root_id,
                "relationshipType": "CONTAINS",
                "relatedSpdxElement": spdx_id,
            }
        )
    for wheel in sorted(wheels, key=lambda w: w["name"].lower()):
        spdx_id = _spdx_id("Wheel", wheel["name"])
        purl_name = re.sub(r"[-_.]+", "-", wheel["name"]).lower()
        packages.append(
            {
                "SPDXID": spdx_id,
                "name": wheel["name"],
                "versionInfo": wheel["version"],
                "downloadLocation": f"https://pypi.org/project/{purl_name}/{wheel['version']}/",
                "filesAnalyzed": False,
                "licenseConcluded": wheel["spdx_license"],
                "licenseDeclared": wheel["spdx_license"],
                "externalRefs": [
                    {
                        "referenceCategory": "PACKAGE-MANAGER",
                        "referenceType": "purl",
                        "referenceLocator": f"pkg:pypi/{purl_name}@{wheel['version']}",
                    }
                ],
            }
        )
        relationships.append(
            {
                "spdxElementId": root_id,
                "relationshipType": "CONTAINS",
                "relatedSpdxElement": spdx_id,
            }
        )
    return {
        "spdxVersion": "SPDX-2.3",
        "dataLicense": "CC0-1.0",
        "SPDXID": "SPDXRef-DOCUMENT",
        "name": f"olivares-documents-{version}-linux-{arch}",
        "documentNamespace": f"https://olivares.ai/spdx/olivares-documents-{version}-linux-{arch}",
        "creationInfo": {
            "created": stamp,
            "creators": ["Organization: Olivares AI", "Tool: build-documents-package.py"],
        },
        "packages": packages,
        "relationships": relationships,
    }


def ensure_host_compiler_python(pins: dict, cache: Path, stage: Path) -> Path:
    h_arch = host_arch()
    host_dir = stage / f"host-compiler-{h_arch}"
    py = host_dir / "python/bin/python3.12"
    if py.is_file():
        return py
    entry = pins["archives"][h_arch]
    tarball = fetch_verified(entry["url"], entry["sha256"], cache, f"python-standalone ({h_arch})")
    host_dir.mkdir(parents=True, exist_ok=True)
    safe_extract_tar_gz(tarball, host_dir)
    if not py.is_file():
        raise ValueError(f"host standalone archive for {h_arch} missing python/bin/python3.12")
    return py


def stage_converter(
    root: Path,
    pins: dict,
    uv_bin: Path,
    cache: Path,
    arch: str,
    version: str,
    stamp: str,
    stage: Path,
    epoch: int,
) -> tuple[Path, Path, Path]:
    entry = pins["archives"][arch]
    tarball = fetch_verified(entry["url"], entry["sha256"], cache, f"python-standalone ({arch})")
    extract_dir = stage / f"extract-{arch}"
    extract_dir.mkdir(parents=True)
    safe_extract_tar_gz(tarball, extract_dir)
    py_root = extract_dir / "python"
    if not (py_root / "bin/python3.12").is_file():
        raise ValueError(f"standalone archive for {arch} missing python/bin/python3.12")
    converter = stage / f"markitdown-{arch}"
    shutil.move(str(py_root), str(converter))
    prune_runtime(converter)
    site = converter / "lib/python3.12/site-packages"
    site.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, UV_NO_CACHE="1")
    subprocess.run(
        [
            str(uv_bin),
            "pip",
            "install",
            "--no-cache",
            "--only-binary=:all:",
            "--require-hashes",
            "--python-platform",
            entry["platform"],
            "--python-version",
            "3.12",
            "--target",
            str(site),
            "-r",
            str(root / "modules/documents/requirements.txt"),
        ],
        env=env,
        check=True,
    )
    drop_unused_distributions(site)
    licenses_out = stage / f"wheel-licenses-{arch}"
    wheels = collect_wheel_licenses(
        site,
        licenses_out,
        root / "modules/documents/MarkItDown-LICENSE.txt",
        root / "packaging/documents/wheel-licenses",
    )
    prune_site_packages(site)
    compiler_python = (
        converter / "bin/python3.12"
        if arch == host_arch()
        else ensure_host_compiler_python(pins, cache, stage)
    )
    compile_bytecode_reproducibly(compiler_python, converter)
    drop_compiled_copies(
        converter, read_documents_public_files(root / "packaging/documents/public-files.json", arch)
    )
    sbom_path = stage / f"olivares-documents-{arch}.spdx.json"
    sbom_doc = generate_documents_sbom(pins, wheels, version, arch, stamp)
    sbom_path.write_text(json.dumps(sbom_doc, indent=2) + "\n", encoding="utf-8")
    os.utime(sbom_path, (epoch, epoch))
    normalize_tree_mtime(converter, epoch)
    normalize_tree_mtime(licenses_out, epoch)
    return converter, licenses_out, sbom_path


def tree_contents(src_root: Path, dst_root: str, stamp: str) -> list[dict]:
    """Emit explicit dir, symlink, and file entries with normalized modes (0755 dirs/executables,
    0644 regular files; never group- or other-writable) so RPM owns and cleanly removes every dir."""
    entries: list[dict] = [
        {"dst": dst_root, "type": "dir", "file_info": {"mode": 0o755, "mtime": stamp}},
    ]
    if not src_root.is_dir():
        return entries
    for dirpath, dirnames, filenames in os.walk(src_root, followlinks=False):
        dirnames.sort()
        filenames.sort()
        rel_dir = Path(dirpath).relative_to(src_root)
        for name in dirnames:
            p = Path(dirpath) / name
            rel = (rel_dir / name).as_posix()
            dst = f"{dst_root}/{rel}"
            if p.is_symlink():
                entries.append(
                    {
                        "src": os.readlink(p),
                        "dst": dst,
                        "type": "symlink",
                        "file_info": {"mtime": stamp},
                    }
                )
            else:
                entries.append(
                    {
                        "dst": dst,
                        "type": "dir",
                        "file_info": {"mode": 0o755, "mtime": stamp},
                    }
                )
        for name in filenames:
            p = Path(dirpath) / name
            rel = (rel_dir / name).as_posix()
            dst = f"{dst_root}/{rel}"
            if p.is_symlink():
                entries.append(
                    {
                        "src": os.readlink(p),
                        "dst": dst,
                        "type": "symlink",
                        "file_info": {"mtime": stamp},
                    }
                )
            else:
                raw_mode = stat.S_IMODE(p.lstat().st_mode)
                mode = 0o755 if (raw_mode & 0o111) else 0o644
                entries.append(
                    {
                        "src": str(p),
                        "dst": dst,
                        "file_info": {"mode": mode, "mtime": stamp},
                    }
                )
    return entries


def package_config(
    root: Path,
    arch: str,
    version: str,
    prerelease: str,
    stamp: str,
    converter: Path,
    wheel_licenses: Path,
    notice: Path,
    sbom: Path,
) -> dict:
    contents: list[dict] = [
        *tree_contents(converter, "/usr/lib/olivares/markitdown", stamp),
        {
            "dst": "/usr/share/olivares/documents",
            "type": "dir",
            "file_info": {"mode": 0o755, "mtime": stamp},
        },
        {
            "src": str(root / "modules/documents/requirements.txt"),
            "dst": "/usr/share/olivares/documents/requirements.txt",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        # The converter's AppArmor profile, as data: the postinst places it in /etc/apparmor.d where AppArmor runs.
        {
            "src": str(root / "packaging/apparmor/olivares-documents.conf"),
            "dst": "/usr/share/olivares/apparmor/olivares-documents",
            "packager": "deb",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        {
            "dst": "/usr/share/doc/olivares-documents",
            "type": "dir",
            "file_info": {"mode": 0o755, "mtime": stamp},
        },
        {
            "dst": "/usr/share/doc/olivares-documents/third-party",
            "type": "dir",
            "file_info": {"mode": 0o755, "mtime": stamp},
        },
        *tree_contents(wheel_licenses, "/usr/share/doc/olivares-documents/third-party/python-wheels", stamp),
        *tree_contents(
            root / "packaging/documents/runtime-licenses",
            "/usr/share/doc/olivares-documents/third-party/python-runtime",
            stamp,
        ),
        {
            "src": str(sbom),
            "dst": "/usr/share/doc/olivares-documents/olivares-documents.spdx.json",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        {
            "src": str(root / "modules/documents/MarkItDown-LICENSE.txt"),
            "dst": "/usr/share/doc/olivares-documents/MarkItDown-LICENSE.txt",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        {
            "src": str(root / "packaging/documents/PYTHON-NOTICE.txt"),
            "dst": "/usr/share/doc/olivares-documents/PYTHON-NOTICE.txt",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        {
            "src": str(root / "LICENSE"),
            "dst": "/usr/share/doc/olivares-documents/LICENSE",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        {
            "src": str(notice),
            "dst": "/usr/share/doc/olivares-documents/NOTICE",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        {
            "src": str(root / "LICENSING.md"),
            "dst": "/usr/share/doc/olivares-documents/LICENSING.md",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
        {
            "src": str(root / "DISCLAIMER.md"),
            "dst": "/usr/share/doc/olivares-documents/DISCLAIMER.md",
            "file_info": {"mode": 0o644, "mtime": stamp},
        },
    ]
    config: dict = {
        "name": "olivares-documents",
        "arch": arch,
        "platform": "linux",
        "version": version,
        "version_schema": "none",
        "mtime": stamp,
        "section": "utils",
        "priority": "optional",
        "maintainer": "Olivares AI <enterprise@olivares.ai>",
        "description": (
            "Offline MarkItDown document converter for Olivares AI.\n"
            "Bundles a standalone Python 3.12 runtime and the hash-locked wheel closure\n"
            "for local PDF, Office, CSV, HTML, JSON, XML, EPUB and ZIP conversion."
        ),
        "vendor": "Olivares AI",
        "homepage": "https://olivares.ai",
        "license": "AGPL-3.0-only",
        "contents": contents,
        # Without it nFPM writes the name of the machine that builds the package into the .rpm.
        "rpm": {"buildhost": "olivares-documents-builder"},
        "overrides": {
            "deb": {
                # apparmor: its parser and its own policy files are in place before the postinst loads the profile.
                "depends": ["apparmor", "libstdc++6"],
                "scripts": {
                    "postinstall": "packaging/documents/deb-postinstall.sh",
                    "postremove": "packaging/documents/deb-postremove.sh",
                },
            },
            "rpm": {
                "depends": [
                    "/bin/sh",
                    "(libstdc++ or libstdc++6)",
                ],
                "scripts": {
                    "postinstall": "packaging/documents/postinstall.sh",
                },
            },
        },
    }
    if prerelease:
        config["prerelease"] = prerelease
    return config


def build(
    root: Path,
    dist: Path,
    version: str,
    epoch: int,
    arches: tuple[str, ...] = ARCHES,
    formats: tuple[str, ...] = FORMATS,
    notice: Path | None = None,
) -> list[Path]:
    if not VERSION_RE.fullmatch(version):
        raise ValueError(f"invalid version {version!r}")
    if epoch < 0:
        raise ValueError("source date epoch must be nonnegative")
    pins = check_inputs(root)
    core, _, rc = version.partition("-rc.")
    stamp = datetime.datetime.fromtimestamp(epoch, datetime.timezone.utc).isoformat().replace("+00:00", "Z")
    nfpm = subprocess.check_output(
        [
            "bash",
            str(root / "scripts/ensure-nfpm.sh"),
            "--dest",
            os.environ.get(
                "OLIVARES_NFPM_DIR",
                str(Path(os.environ.get("XDG_CACHE_HOME", str(Path.home() / ".cache"))) / "olivares/nfpm"),
            ),
        ],
        text=True,
    ).strip()
    cache = cache_dir()
    uv_bin = ensure_uv(pins["uv_image"], pins["uv_bin_sha256"], cache)
    notice_path = (notice or (root / "NOTICE")).resolve()
    dist.mkdir(parents=True, exist_ok=True)
    outputs: list[Path] = []
    with tempfile.TemporaryDirectory(prefix="documents-pkg-", dir=dist) as temporary:
        stage = Path(temporary)
        for arch in arches:
            converter, wheel_licenses, sbom_path = stage_converter(
                root, pins, uv_bin, cache, arch, version, stamp, stage, epoch
            )
            config = package_config(
                root,
                arch,
                core if rc else version,
                f"rc.{rc}" if rc else "",
                stamp,
                converter,
                wheel_licenses,
                notice_path,
                sbom_path,
            )
            config_file = stage / f"config-{arch}.json"
            config_file.write_text(json.dumps(config, indent=2) + "\n", encoding="utf-8")
            for fmt in formats:
                out_name = f"olivares-documents_{version}_linux_{arch}.{fmt}"
                target = stage / out_name
                subprocess.run(
                    [nfpm, "package", "--config", str(config_file), "--packager", fmt, "--target", str(target)],
                    cwd=root,
                    env=dict(os.environ, SOURCE_DATE_EPOCH=str(epoch)),
                    check=True,
                )
                regular_file(target, "documents package")
                if target.stat().st_size == 0:
                    raise ValueError(f"nFPM produced an empty package: {out_name}")
                final = dist / out_name
                os.replace(target, final)
                outputs.append(final)
    return outputs


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dist", type=Path)
    parser.add_argument("--version")
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--arch", action="append", choices=ARCHES)
    parser.add_argument("--format", action="append", choices=FORMATS)
    parser.add_argument("--source-date-epoch", type=int)
    parser.add_argument("--notice", type=Path)
    parser.add_argument("--check-inputs", action="store_true")
    args = parser.parse_args()
    root = args.root.resolve()
    if args.check_inputs:
        pins = check_inputs(root)
        print(
            f"build-documents-package.py: packaging/documents holds python-standalone.json "
            f"(Python {pins['python_version']}, {pins['uv_image']})"
        )
        return 0
    if not args.dist or not args.version:
        parser.error("--dist and --version are required unless --check-inputs is set")
    epoch = args.source_date_epoch
    if epoch is None:
        epoch = int(subprocess.check_output(["git", "show", "-s", "--format=%ct", "HEAD"], cwd=root, text=True).strip())
    arches = tuple(args.arch) if args.arch else ARCHES
    formats = tuple(args.format) if args.format else FORMATS
    for path in build(root, args.dist.resolve(), args.version, epoch, arches, formats, args.notice):
        print(path)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
