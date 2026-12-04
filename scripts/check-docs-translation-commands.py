#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Verify that every translated docs-site page carries the same fenced command blocks as English.

Each published English page under docs-site/src/content/docs (excluding the two generated
reference pages reference/cli.md and reference/configuration.md, whose BEGIN GENERATED ..
END GENERATED regions are checked by their own generators) is paired by published route with
each locale copy from docs-site/src/site-locales.mjs, matching check-docs-parity.mjs and
check-docs-locale-placement.py.

Fenced code blocks are compared in order after removing blank lines and comments:
  * full-line `#` comments, full-line `//` comments, and full-line `--` comments in SQL fences;
  * unquoted trailing `  # ...` and `  // ...` comments, so translators can translate inline
    explanatory comments into the reader's language while keeping every executable token equal.
Pass `--hash-lines-only` to strip only full-line `#` comments (reproducing the initial census).

Ratchet baseline (`scripts/docs-translation-commands-baseline.json`, per locale):
  * Any differing `<locale>/<route>` not in the baseline fails (`new command drift`).
  * Any baseline entry that now matches English fails (`remove resolved command drift`), so the
    baseline can only fall, never mask a regression after a fix.
  * In a stamped Community export (`PUBLIC-EXPORT.md` or `.olivares-public-export` present),
    a baseline entry whose file is withheld from the tree is not reported as resolved.

Usage:
  python3 -I scripts/check-docs-translation-commands.py [--root DIR] [--baseline FILE]
  python3 -I scripts/check-docs-translation-commands.py --list [--hash-lines-only]
  python3 -I scripts/check-docs-translation-commands.py --selftest

Exit codes:
  0  every compared page matches English (or is recorded in a non-growing baseline)
  1  new command drift or resolved baseline debt to remove
  2  could not check (missing tree, unreadable locale manifest/baseline, or collapsed census)
"""

import argparse
import difflib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unicodedata

DOCS_REL = Path("docs-site/src/content/docs")
SITE_LOCALES_REL = Path("docs-site/src/site-locales.mjs")
DEFAULT_BASELINE_REL = Path("scripts/docs-translation-commands-baseline.json")
GENERATED_EXCLUDED = frozenset({"reference/cli.md", "reference/configuration.md"})
PAGE_EXT = (".md", ".mdx", ".markdown", ".mdown", ".mkdn", ".mkd", ".mdwn")
SQL_LANGS = frozenset({"sql", "pgsql", "postgresql", "sqlite"})
FENCE_OPEN = re.compile(r"^(\s*)(`{3,}|~{3,})(.*)$")
MIN_COMPARED_PAIRS = 50


class CannotCheck(Exception):
    """Raised when inputs are missing, malformed, or collapsed (exit 2)."""


def load_site_locales(root: Path) -> tuple[tuple[str, ...], tuple[str, ...]]:
    module_path = root / SITE_LOCALES_REL
    if not module_path.is_file() or module_path.is_symlink():
        raise CannotCheck(f"missing or symlinked locale manifest: {module_path}")
    for parent in module_path.parents:
        if parent == root:
            break
        if parent.is_symlink():
            raise CannotCheck(f"symlinked parent on locale manifest path: {parent}")
    try:
        proc = subprocess.run(
            [
                "node",
                "--input-type=module",
                "-e",
                "import(process.argv[1]).then(m => console.log(JSON.stringify("
                "{locales: m.PUBLISHED_LOCALES, archives: m.ARCHIVED_SLUGS})))",
                module_path.resolve().as_uri(),
            ],
            capture_output=True,
            text=True,
            timeout=15,
        )
    except (OSError, subprocess.SubprocessError) as exc:
        raise CannotCheck(f"failed to run node on {SITE_LOCALES_REL}: {exc}") from exc
    if proc.returncode != 0:
        raise CannotCheck(f"cannot import {SITE_LOCALES_REL}: {proc.stderr.strip()}")
    try:
        payload = json.loads(proc.stdout)
        locales = payload["locales"]
        archives = payload["archives"]
    except (ValueError, KeyError, TypeError) as exc:
        raise CannotCheck(f"malformed output from {SITE_LOCALES_REL}: {exc}") from exc
    if (
        not isinstance(locales, list)
        or not locales
        or any(
            not isinstance(loc, str)
            or not re.fullmatch(r"[a-z][a-z0-9-]*", loc)
            or loc in {"root", "en"}
            for loc in locales
        )
    ):
        raise CannotCheck(f"invalid PUBLISHED_LOCALES in {SITE_LOCALES_REL}: {locales!r}")
    if not isinstance(archives, list) or any(not isinstance(a, str) or not a for a in archives):
        raise CannotCheck(f"invalid ARCHIVED_SLUGS in {SITE_LOCALES_REL}: {archives!r}")
    return tuple(sorted(locales)), tuple(archives)


def github_slug(text: str) -> str:
    kept = "".join(
        ch
        for ch in text.strip().lower()
        if ch in " _-" or unicodedata.category(ch)[0] in "LNM"
    )
    return kept.replace(" ", "-")


def route_of(path: Path, rel_posix: str) -> str | None:
    text = path.read_text(encoding="utf-8")
    front: dict[str, str] = {}
    if re.match(r"---\r?\n", text):
        end = text.find("\n---", 3)
        for line in text[4:end].split("\n") if end != -1 else []:
            m = re.match(r"(slug|draft)\s*:\s*(.*?)\s*$", line)
            if m:
                front[m.group(1)] = re.sub(r"^['\"]|['\"]$", "", m.group(2))
    if front.get("draft", "").lower() == "true":
        return None
    if "slug" in front:
        return front["slug"].lstrip("/")
    parts = rel_posix.rsplit(".", 1)[0].split("/")
    return re.sub(r"/index$", "", "/".join(github_slug(p) for p in parts))


def collect_pages(base: Path, skip_top: set[str]) -> dict[str, tuple[str, Path]]:
    """Map route -> (rel_posix_under_base, path) for published pages under base."""
    out: dict[str, tuple[str, Path]] = {}
    for p in sorted(base.rglob("*")):
        rel = p.relative_to(base)
        if (
            not p.is_file()
            or p.suffix not in PAGE_EXT
            or p.name.startswith("_")
            or rel.parts[0] in skip_top
        ):
            continue
        rel_posix = rel.as_posix()
        if rel_posix in GENERATED_EXCLUDED:
            continue
        r = route_of(p, rel_posix)
        if r is not None:
            out.setdefault(r, (rel_posix, p))
    return out


def strip_trailing_comment(line: str) -> str:
    in_sq = False
    in_dq = False
    esc = False
    for idx, ch in enumerate(line):
        if esc:
            esc = False
            continue
        if ch == "\\" and not in_sq:
            esc = True
            continue
        if ch == "'" and not in_dq:
            in_sq = not in_sq
            continue
        if ch == '"' and not in_sq:
            in_dq = not in_dq
            continue
        if not in_sq and not in_dq:
            if ch == "#" and idx > 0 and line[idx - 1] in (" ", "\t"):
                return line[:idx].rstrip()
            if (
                ch == "/"
                and idx + 1 < len(line)
                and line[idx + 1] == "/"
                and idx > 0
                and line[idx - 1] in (" ", "\t")
            ):
                if idx + 2 == len(line) or line[idx + 2] in (" ", "\t"):
                    return line[:idx].rstrip()
    return line.rstrip()


def extract_blocks(text: str, hash_lines_only: bool = False) -> list[str]:
    lines = text.splitlines()
    i = 0
    if lines and lines[0].strip() == "---":
        i = 1
        while i < len(lines) and lines[i].strip() != "---":
            i += 1
        i += 1
    blocks: list[str] = []
    while i < len(lines):
        m = FENCE_OPEN.match(lines[i])
        if m:
            indent, ticks, info = m.group(1), m.group(2), m.group(3).strip()
            lang = info.split()[0].lower() if info else ""
            i += 1
            body: list[str] = []
            close_re = re.compile(
                r"^\s*" + re.escape(ticks[0]) + r"{" + str(len(ticks)) + r",}\s*$"
            )
            while i < len(lines) and not close_re.match(lines[i]):
                ln = lines[i]
                if ln.startswith(indent):
                    ln = ln[len(indent) :]
                body.append(ln)
                i += 1
            cleaned: list[str] = []
            for ln in body:
                stripped = ln.lstrip()
                if not stripped or stripped.startswith("#"):
                    continue
                if not hash_lines_only:
                    if stripped.startswith("//") and (
                        len(stripped) == 2 or stripped[2] in (" ", "\t", "/")
                    ):
                        continue
                    if (
                        lang in SQL_LANGS
                        and stripped.startswith("--")
                        and (len(stripped) == 2 or stripped[2] in (" ", "\t"))
                    ):
                        continue
                    norm = strip_trailing_comment(ln)
                    if norm.strip():
                        cleaned.append(norm)
                else:
                    cleaned.append(ln.rstrip())
            if cleaned:
                blocks.append("\n".join(cleaned))
        i += 1
    return blocks


def load_baseline(path: Path, locales: tuple[str, ...]) -> dict[str, list[str]]:
    if not path.is_file():
        raise CannotCheck(f"missing baseline file: {path}")
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        raise CannotCheck(f"unreadable or invalid JSON baseline {path}: {exc}") from exc
    if not isinstance(raw, dict) or set(raw.keys()) != set(locales):
        raise CannotCheck(
            f"baseline {path} keys {sorted(raw.keys()) if isinstance(raw, dict) else type(raw).__name__} "
            f"do not match published locales {list(locales)}"
        )
    out: dict[str, list[str]] = {}
    for loc in locales:
        entries = raw[loc]
        if not isinstance(entries, list) or any(
            not isinstance(item, str) or not item or item.startswith("/") or ".." in item.split("/")
            for item in entries
        ):
            raise CannotCheck(f"baseline[{loc!r}] must be a list of relative page paths")
        if entries != sorted(set(entries)):
            raise CannotCheck(f"baseline[{loc!r}] must be sorted and duplicate-free")
        out[loc] = entries
    return out


def check_tree(
    root: Path,
    baseline_path: Path,
    hash_lines_only: bool = False,
    list_only: bool = False,
    verbose_diff: bool = False,
) -> tuple[int, list[str]]:
    docs = root / DOCS_REL
    if not docs.is_dir():
        raise CannotCheck(f"missing docs directory: {docs}")
    locales, archives = load_site_locales(root)
    skip_en = set(locales) | set(archives) | {"2026-06"}
    skip_loc = set(archives) | {"2026-06"}

    try:
        english = collect_pages(docs, skip_en)
        translated: dict[str, dict[str, tuple[str, Path]]] = {}
        for loc in locales:
            loc_dir = docs / loc
            if not loc_dir.is_dir():
                raise CannotCheck(f"missing locale directory: {loc_dir}")
            translated[loc] = collect_pages(loc_dir, skip_loc)
    except (OSError, UnicodeDecodeError) as exc:
        raise CannotCheck(f"cannot read documentation pages: {exc}") from exc

    if not english:
        raise CannotCheck(f"no English pages found under {docs}")

    total_pairs = 0
    block_pairs = 0
    actual_diff: dict[str, list[str]] = {loc: [] for loc in locales}
    diff_details: dict[tuple[str, str], str] = {}
    en_pages_with_diff: set[str] = set()

    for route, (en_rel, en_path) in sorted(english.items()):
        en_blocks = extract_blocks(en_path.read_text(encoding="utf-8"), hash_lines_only=hash_lines_only)
        for loc in locales:
            loc_entry = translated[loc].get(route)
            if loc_entry is None:
                continue
            total_pairs += 1
            _, tr_path = loc_entry
            tr_blocks = extract_blocks(tr_path.read_text(encoding="utf-8"), hash_lines_only=hash_lines_only)
            if en_blocks or tr_blocks:
                block_pairs += 1
            if en_blocks != tr_blocks:
                actual_diff[loc].append(en_rel)
                en_pages_with_diff.add(en_rel)
                if verbose_diff:
                    diff_details[(loc, en_rel)] = "\n".join(
                        difflib.unified_diff(
                            "\n---\n".join(en_blocks).splitlines(),
                            "\n---\n".join(tr_blocks).splitlines(),
                            fromfile=f"en/{en_rel}",
                            tofile=f"{loc}/{en_rel}",
                            lineterm="",
                        )
                    )

    if block_pairs < MIN_COMPARED_PAIRS:
        raise CannotCheck(
            f"only {block_pairs} page pair(s) with command blocks compared (minimum {MIN_COMPARED_PAIRS})"
        )

    for loc in locales:
        actual_diff[loc].sort()

    if list_only:
        lines = [
            f"{loc}/{rel}"
            for loc in locales
            for rel in actual_diff[loc]
        ]
        return 0, lines

    baseline = load_baseline(baseline_path, locales)
    exported = (root / "PUBLIC-EXPORT.md").exists() or (root / ".olivares-public-export").exists()

    problems: list[str] = []
    for loc in locales:
        actual_set = set(actual_diff[loc])
        allowed_set = set(baseline[loc])
        for rel in actual_diff[loc]:
            if rel not in allowed_set:
                msg = f"[{loc}] new command drift: {loc}/{rel} differs from {rel}"
                if verbose_diff and (loc, rel) in diff_details:
                    msg += "\n" + "\n".join("    " + ln for ln in diff_details[(loc, rel)].splitlines()[:30])
                problems.append(msg)
        for rel in baseline[loc]:
            if rel not in actual_set:
                # In a curated Community export, withheld Engineer/Business pages are absent by design.
                en_present = (docs / rel).exists()
                tr_present = (docs / loc / rel).exists()
                if exported and not (en_present and tr_present):
                    continue
                problems.append(f"[{loc}] remove resolved command drift from baseline: {rel}")

    diff_total = sum(len(v) for v in actual_diff.values())
    base_total = sum(len(v) for v in baseline.values())
    summary = (
        f"check-docs-translation-commands: {total_pairs} translated page pair(s) read "
        f"({block_pairs} with fenced blocks), {diff_total} differing across "
        f"{len(en_pages_with_diff)} English page(s), baseline {base_total}"
    )
    if problems:
        return 1, [summary] + problems
    return 0, [summary + " — OK"]


def run_selftest() -> int:
    with tempfile.TemporaryDirectory(prefix="olv-doc-cmd-parity.") as tmp:
        root = Path(tmp)
        (root / "docs-site/src").mkdir(parents=True)
        (root / SITE_LOCALES_REL).write_text(
            "export const PUBLISHED_LOCALES = ['de', 'es'];\n"
            "export const ARCHIVED_SLUGS = ['2026-06'];\n",
            encoding="utf-8",
        )
        docs = root / DOCS_REL
        for loc in ("", "de", "es"):
            base = docs / loc if loc else docs
            (base / "how-to").mkdir(parents=True, exist_ok=True)
            (base / "reference").mkdir(parents=True, exist_ok=True)

        # Seed 30 clean English + de + es pages with fenced blocks (60 pairs >= MIN_COMPARED_PAIRS).
        for idx in range(30):
            en_text = (
                f"---\ntitle: Page {idx}\n---\n\n"
                "```bash\n"
                "# English full-line comment\n"
                f"olivares check --slot {idx}   # inline comment\n"
                "```\n"
                "```sql\n"
                "-- English SQL comment\n"
                "SELECT 1;\n"
                "```\n"
                "```jsonc\n"
                "// English JSONC comment\n"
                '{"url": "https://example.com/a#b", "share": "//server/share"}   // trailing note\n'
                "```\n"
            )
            # language-data-begin: synthetic German and Spanish comments in self-test fixtures
            de_text = (
                f"---\ntitle: Seite {idx}\n---\n\n"
                "```bash\n"
                "# Deutscher Kommentar\n"
                f"olivares check --slot {idx}   # Inline-Kommentar\n"
                "```\n"
                "```sql\n"
                "-- Deutscher SQL-Kommentar\n"
                "SELECT 1;\n"
                "```\n"
                "```jsonc\n"
                "// Deutscher JSONC-Kommentar\n"
                '{"url": "https://example.com/a#b", "share": "//server/share"}   // Hinweis\n'
                "```\n"
            )
            es_text = (
                f"---\ntitle: Guia {idx}\n---\n\n"
                "```bash\n"
                "# Comentario completo\n"
                f"olivares check --slot {idx}   # comentario en linea\n"
                "```\n"
                "```sql\n"
                "-- Comentario SQL\n"
                "SELECT 1;\n"
                "```\n"
                "```jsonc\n"
                "// Comentario JSONC\n"
                '{"url": "https://example.com/a#b", "share": "//server/share"}   // nota\n'
                "```\n"
            )
            # language-data-end
            (docs / f"how-to/p{idx:02d}.md").write_text(en_text, encoding="utf-8")
            (docs / f"de/how-to/p{idx:02d}.md").write_text(de_text, encoding="utf-8")
            (docs / f"es/how-to/p{idx:02d}.md").write_text(es_text, encoding="utf-8")

        # Generated pages are excluded even when commands differ.
        (docs / "reference/cli.md").write_text("---\ntitle: CLI\n---\n```sh\nolivares a\n```\n", encoding="utf-8")
        (docs / "de/reference/cli.md").write_text("---\ntitle: CLI\n---\n```sh\nolivares b\n```\n", encoding="utf-8")
        (docs / "es/reference/cli.md").write_text("---\ntitle: CLI\n---\n```sh\nolivares c\n```\n", encoding="utf-8")

        baseline = root / DEFAULT_BASELINE_REL
        baseline.parent.mkdir(parents=True, exist_ok=True)
        baseline.write_text(json.dumps({"de": [], "es": []}), encoding="utf-8")

        # 1. Clean tree with translated comments and URLs/#fragments passes.
        rc, out = check_tree(root, baseline)
        assert rc == 0, f"expected clean rc=0, got {rc}: {out}"

        # 2. Diverging command in one locale fails as new command drift.
        orig_de = (docs / "de/how-to/p00.md").read_text(encoding="utf-8")
        (docs / "de/how-to/p00.md").write_text(
            orig_de.replace("--slot 0", "--slot 999"), encoding="utf-8"
        )
        rc, out = check_tree(root, baseline)
        assert rc == 1 and any("new command drift: de/how-to/p00.md" in ln for ln in out), out

        # 3. Recording the debt in baseline passes; resolving the file without updating baseline fails.
        baseline.write_text(json.dumps({"de": ["how-to/p00.md"], "es": []}), encoding="utf-8")
        rc, out = check_tree(root, baseline)
        assert rc == 0, f"expected baselined rc=0, got {rc}: {out}"

        (docs / "de/how-to/p00.md").write_text(orig_de, encoding="utf-8")
        rc, out = check_tree(root, baseline)
        assert rc == 1 and any("remove resolved command drift" in ln for ln in out), out

        # 4. In a stamped export, a withheld page listed in baseline does not fail as resolved.
        (docs / "how-to/p00.md").unlink()
        (docs / "de/how-to/p00.md").unlink()
        (docs / "es/how-to/p00.md").unlink()
        (root / "PUBLIC-EXPORT.md").write_text("export\n", encoding="utf-8")
        rc, out = check_tree(root, baseline)
        assert rc == 0, f"expected exported withheld baseline rc=0, got {rc}: {out}"
        (root / "PUBLIC-EXPORT.md").unlink()
        rc, out = check_tree(root, baseline)
        assert rc == 1, f"expected non-export missing baseline entry to fail, got {rc}: {out}"

        # 5. Malformed baseline or collapsed pair count raises CannotCheck (rc=2).
        baseline.write_text("{bad json", encoding="utf-8")
        try:
            check_tree(root, baseline)
            raise AssertionError("expected CannotCheck on bad JSON")
        except CannotCheck:
            pass

        empty_root = root / "empty"
        try:
            check_tree(empty_root, baseline)
            raise AssertionError("expected CannotCheck on missing root")
        except CannotCheck:
            pass

    print("check-docs-translation-commands: selftest OK (6 cases passed)")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--root",
        type=Path,
        default=Path(__file__).resolve().parent.parent,
        help="Repository root directory",
    )
    parser.add_argument(
        "--baseline",
        type=Path,
        default=None,
        help="Path to per-locale baseline JSON (defaults to <root>/scripts/docs-translation-commands-baseline.json)",
    )
    parser.add_argument(
        "--hash-lines-only",
        action="store_true",
        help="Strip only full-line '#' comments (reproduces initial census)",
    )
    parser.add_argument(
        "--list",
        action="store_true",
        help="Print differing <locale>/<page> pairs one per line and exit 0",
    )
    parser.add_argument(
        "--diff",
        action="store_true",
        help="Include unified command block diffs in failure output",
    )
    parser.add_argument(
        "--selftest",
        action="store_true",
        help="Run hermetic self-tests on temporary fixtures",
    )
    args = parser.parse_args()

    if args.selftest:
        return run_selftest()

    root = args.root.resolve()
    baseline_path = args.baseline.resolve() if args.baseline else (root / DEFAULT_BASELINE_REL)
    try:
        rc, lines = check_tree(
            root=root,
            baseline_path=baseline_path,
            hash_lines_only=args.hash_lines_only,
            list_only=args.list,
            verbose_diff=args.diff,
        )
    except CannotCheck as exc:
        print(f"check-docs-translation-commands: COULD NOT CHECK: {exc}", file=sys.stderr)
        return 2

    stream = sys.stderr if rc != 0 else sys.stdout
    for ln in lines:
        print(ln, file=stream)
    return rc


if __name__ == "__main__":
    sys.exit(main())
