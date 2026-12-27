#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Collect and validate SPDX allowlisted license metadata and texts for MarkItDown Python wheels."""

from __future__ import annotations

import argparse
import csv
import email
import pathlib
import re
import shutil
import sys

NAME_RE = re.compile(r"^(license|licence|copying|notice|third[_-]?party[_-]?notices|authors)", re.I)
TEXT_EXT = {"", ".txt", ".md", ".rst", ".apache", ".bsd", ".mit"}
TOK_RE = re.compile(r"\(|\)|[^\s()]+")
PLACEHOLDER_LIC = {"UNKNOWN", "NONE", "NOASSERTION"}

# Explicit SPDX allowlist: only reviewed permissive and weak-file-copyleft licenses
# compatible with AGPL-3.0-only and Olivares commercial distribution are admitted.
ALLOWED_SPDX_LICENSES = frozenset({
    "0bsd",
    "apache-2.0",
    "blessing",
    "bsd-2-clause",
    "bsd-3-clause",
    "bzip2-1.0.6",
    "cc0-1.0",
    "isc",
    "mit",
    "mit-0",
    "mit-cmu",
    "mpl-2.0",
    "psf-2.0",
    "python-2.0",
    "zlib",
})

ALLOWED_SPDX_EXCEPTIONS = frozenset({
    "gcc-exception-3.1",
    "llvm-exception",
})

# Reviewed legacy non-SPDX License: headers emitted by older Python wheels in our closure,
# mapped strictly to their canonical SPDX expressions. Any unrecognized string is refused.
LEGACY_LICENSE_TO_SPDX = {
    "mit license": "MIT",
    "apache 2.0": "Apache-2.0",
    "apache-2.0": "Apache-2.0",
    "psfl": "PSF-2.0",
    "3-clause bsd license": "BSD-3-Clause",
    "2-clause bsd license": "BSD-2-Clause",
    "bsd-3-clause, apache-2.0, dependency licenses": "BSD-3-Clause AND Apache-2.0",
}

# Reviewed PyPI Trove License classifiers mapped strictly to SPDX IDs.
CLASSIFIER_TO_SPDX = {
    "License :: OSI Approved :: MIT License": "MIT",
    "License :: OSI Approved :: BSD License": "BSD-3-Clause",
    "License :: OSI Approved :: Apache Software License": "Apache-2.0",
    "License :: OSI Approved :: Python Software Foundation License": "PSF-2.0",
    "License :: OSI Approved :: Mozilla Public License 2.0 (MPL 2.0)": "MPL-2.0",
    "License :: OSI Approved :: ISC License (ISCL)": "ISC",
    "License :: OSI Approved :: zlib/libpng License": "Zlib",
}


def _load_spdx_tables(site: pathlib.Path | None = None) -> tuple[frozenset[str], frozenset[str]]:
    prev_dont_write = sys.dont_write_bytecode
    sys.dont_write_bytecode = True
    added = False
    if site is not None:
        site_str = str(site)
        if site_str not in sys.path:
            sys.path.insert(0, site_str)
            added = True
    try:
        from packaging.licenses import _spdx

        return frozenset(_spdx.LICENSES), frozenset(_spdx.EXCEPTIONS)
    finally:
        if added and site is not None:
            try:
                sys.path.remove(str(site))
            except ValueError:
                pass
        sys.dont_write_bytecode = prev_dont_write


def is_spdx_license(tok: str, spdx_licenses: frozenset[str]) -> bool:
    low = tok.lower()
    if low.endswith("+"):
        low = low[:-1]
    return low in spdx_licenses


def is_spdx_exception(tok: str, spdx_exceptions: frozenset[str]) -> bool:
    return tok.lower() in spdx_exceptions


def atom_allowed(atom: str) -> bool:
    low = atom.lower()
    if low.endswith("+"):
        low = low[:-1]
    return low in ALLOWED_SPDX_LICENSES


def exception_allowed(exc: str) -> bool:
    return exc.lower() in ALLOWED_SPDX_EXCEPTIONS


def spdx_parse(expr: str, spdx_licenses: frozenset[str], spdx_exceptions: frozenset[str]) -> bool | None:
    toks = TOK_RE.findall(expr.strip())
    if not toks:
        return None
    pos = [0]

    def peek() -> str | None:
        return toks[pos[0]] if pos[0] < len(toks) else None

    def parse_or() -> bool:
        val = parse_and()
        while peek() and peek().upper() == "OR":
            pos[0] += 1
            rhs = parse_and()
            val = val or rhs
        return val

    def parse_and() -> bool:
        val = parse_atom()
        while peek() and peek().upper() == "AND":
            pos[0] += 1
            rhs = parse_atom()
            val = val and rhs
        return val

    def parse_atom() -> bool:
        t = peek()
        if t is None or t == ")" or t.upper() in ("AND", "OR", "WITH"):
            raise ValueError("bad spdx")
        if t == "(":
            pos[0] += 1
            val = parse_or()
            if peek() != ")":
                raise ValueError("unclosed paren")
            pos[0] += 1
            return val
        if not is_spdx_license(t, spdx_licenses):
            raise ValueError("unknown spdx license")
        pos[0] += 1
        val = atom_allowed(t)
        if peek() and peek().upper() == "WITH":
            pos[0] += 1
            exc = peek()
            if exc is None or not is_spdx_exception(exc, spdx_exceptions):
                raise ValueError("bad with exception")
            pos[0] += 1
            val = val and exception_allowed(exc)
        return val

    try:
        res = parse_or()
        return res if pos[0] == len(toks) else None
    except ValueError:
        return None


def resolve_spdx_expression(
    exprs: list[str],
    raw_lics: list[str],
    clss: list[str],
    spdx_licenses: frozenset[str],
    spdx_exceptions: frozenset[str],
) -> str | None:
    """Return a canonical allowlisted SPDX expression, or None if disallowed/unrecognized."""
    if exprs:
        if all(spdx_parse(e, spdx_licenses, spdx_exceptions) is True for e in exprs):
            return " AND ".join(f"({e})" if len(exprs) > 1 else e for e in exprs)
        return None

    eff_lics = [
        " ".join(v.strip().split())
        for v in raw_lics
        if v.strip() and v.strip().upper() not in PLACEHOLDER_LIC
    ]
    if not eff_lics and not clss:
        return None

    resolved_from_lics: list[str] = []
    for lic in eff_lics:
        parsed = spdx_parse(lic, spdx_licenses, spdx_exceptions)
        if parsed is True:
            resolved_from_lics.append(lic)
            continue
        if parsed is False:
            return None
        mapped = LEGACY_LICENSE_TO_SPDX.get(lic.lower())
        if mapped is None or spdx_parse(mapped, spdx_licenses, spdx_exceptions) is not True:
            return None
        resolved_from_lics.append(mapped)

    if resolved_from_lics:
        if len(resolved_from_lics) == 1:
            return resolved_from_lics[0]
        return " AND ".join(f"({e})" for e in resolved_from_lics)

    # No License-Expression and no License header: fall back strictly to allowlisted Trove classifiers.
    resolved_from_cls: list[str] = []
    for c in clss:
        mapped = CLASSIFIER_TO_SPDX.get(c)
        if mapped is None or spdx_parse(mapped, spdx_licenses, spdx_exceptions) is not True:
            return None
        if mapped not in resolved_from_cls:
            resolved_from_cls.append(mapped)
    if not resolved_from_cls:
        return None
    if len(resolved_from_cls) == 1:
        return resolved_from_cls[0]
    return " AND ".join(resolved_from_cls)


def metadata_allowed(
    exprs: list[str],
    raw_lics: list[str],
    clss: list[str],
    spdx_licenses: frozenset[str],
    spdx_exceptions: frozenset[str],
) -> bool:
    return resolve_spdx_expression(exprs, raw_lics, clss, spdx_licenses, spdx_exceptions) is not None


def collect_wheel_licenses(
    site: pathlib.Path,
    out: pathlib.Path,
    markitdown_lic: pathlib.Path,
    supplied_dir: pathlib.Path | None = None,
) -> list[dict]:
    spdx_licenses, spdx_exceptions = _load_spdx_tables(site)
    out.mkdir(parents=True, exist_ok=True)
    rows: list[tuple[str, str, str, str]] = []
    inventory: list[dict] = []
    copied = 0
    for dist in sorted(site.glob("*.dist-info")):
        msg = email.message_from_string((dist / "METADATA").read_text(encoding="utf-8", errors="replace"))
        pkg = (msg.get("Name") or dist.name).strip()
        ver = (msg.get("Version") or "unknown").strip()
        expr = [v.strip() for v in (msg.get_all("License-Expression") or []) if v.strip()]
        raw_lic = [v.strip() for v in (msg.get_all("License") or []) if v.strip()]
        lic = [
            " ".join(v.split())
            for v in raw_lic
            if "\n" not in v and len(v) <= 120 and v.upper() not in PLACEHOLDER_LIC
        ]
        cls = [v.strip() for v in (msg.get_all("Classifier") or []) if v.startswith("License ::")]
        declared = " ; ".join(expr or lic or cls) or "UNKNOWN"
        spdx_expr = resolve_spdx_expression(expr, raw_lic, cls, spdx_licenses, spdx_exceptions)
        if spdx_expr is None:
            raise SystemExit(f"disallowed or unrecognized wheel license for {pkg}=={ver}: {declared}")
        dest = out / f"{pkg}-{ver}"
        files: list[str] = []
        rec = dist / "RECORD"
        if rec.is_file():
            with rec.open(encoding="utf-8", errors="replace", newline="") as fh:
                for row in csv.reader(fh):
                    if not row or not row[0]:
                        continue
                    rel = pathlib.PurePosixPath(row[0])
                    if rel.is_absolute() or ".." in rel.parts:
                        continue
                    in_dist = (
                        rel.parts[0] == dist.name
                        and len(rel.parts) > 1
                        and (rel.parts[1].lower() == "licenses" or NAME_RE.match(rel.name))
                    )
                    in_pkg = (
                        rel.parts[0] != dist.name
                        and rel.suffix.lower() in TEXT_EXT
                        and (
                            NAME_RE.match(rel.name)
                            or any(p.lower() in ("licenses", "build_licenses") for p in rel.parts[:-1])
                        )
                    )
                    if not (in_dist or in_pkg):
                        continue
                    src = site / rel
                    if not src.is_file() or src.is_symlink():
                        continue
                    sub = pathlib.PurePosixPath(*rel.parts[1:]) if rel.parts[0] == dist.name else rel
                    dst = dest / sub
                    dst.parent.mkdir(parents=True, exist_ok=True)
                    shutil.copy2(src, dst)
                    files.append(str(sub))
                    copied += 1
        if pkg.lower() == "markitdown" and not files:
            dest.mkdir(parents=True, exist_ok=True)
            shutil.copy2(markitdown_lic, dest / "LICENSE")
            files.append("LICENSE")
            copied += 1
        if not files and supplied_dir is not None:
            for cand_name in (f"{pkg}-{ver}", f"{pkg.lower()}-{ver}", f"{pkg.replace('_', '-')}-{ver}"):
                cand_dir = supplied_dir / cand_name
                if cand_dir.is_dir():
                    for src in sorted(cand_dir.rglob("*")):
                        if src.is_file() and not src.is_symlink():
                            sub = src.relative_to(cand_dir)
                            dst = dest / sub
                            dst.parent.mkdir(parents=True, exist_ok=True)
                            shutil.copy2(src, dst)
                            files.append(str(sub.as_posix()))
                            copied += 1
                    if files:
                        break
        if not files:
            raise SystemExit(
                f"missing license text for {pkg}=={ver} ({spdx_expr}): "
                f"wheel ships no license file and no reviewed text was supplied for {pkg}-{ver}"
            )
        rows.append((pkg, ver, spdx_expr, ",".join(sorted(files))))
        inventory.append({
            "name": pkg,
            "version": ver,
            "declared_license": declared,
            "spdx_license": spdx_expr,
            "license_files": sorted(files),
        })
    if not rows or copied == 0:
        raise SystemExit(f"python wheel license collection failed: wheels={len(rows)} copied={copied}")
    (out / "MANIFEST.tsv").write_text(
        "package\tversion\tspdx_license\tlicense_files\n" + "\n".join("\t".join(r) for r in rows) + "\n",
        encoding="utf-8",
    )
    return inventory


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--site", type=pathlib.Path, required=True)
    parser.add_argument("--out", type=pathlib.Path, required=True)
    parser.add_argument("--markitdown-license", type=pathlib.Path, required=True)
    parser.add_argument("--supplied-licenses", type=pathlib.Path, default=None)
    args = parser.parse_args()
    collect_wheel_licenses(args.site, args.out, args.markitdown_license, args.supplied_licenses)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
