#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Run gitleaks 8.30.1 over a directory so that it reads every byte whole. Every gate that scans files calls this.

gitleaks alone passes over a secret in four ways, each measured on 8.30.1:

  1. It reads a file in pieces with nothing in common: 100,000 bytes, and up to 25,000 more to reach a blank line. A
     secret across the end of a piece is not seen. Here each file is copied as blocks of exactly 100,000 bytes that end
     in blank lines, and each block repeats the last 16 KiB of the one before it, so a secret of up to 16 KiB is whole
     in one of them. A long base64 text is cut at a multiple of four characters from its start, so each part decodes.
  2. Its default configuration drops every secret that starts with "true", contains "false" or ends in "null" (the
     regular expression is missing its parentheses), and every file whose name is on a list (go.sum, *.svg, vendor/,
     ...). Here the default configuration is the scanner's own with the parentheses and without the list; a whole line
     of a go.sum, a module, its version and its public checksum, is admitted by its form. The rest of the default
     allowlist stays: whole placeholders, such as ${TOKEN}, one published UUID, and the alphabet in order.
  3. It skips a file whose first bytes are those of a PDF, a program or an archive. Here every copy starts with a line
     feed, so it is read as text.
  4. It skips a file whose name holds the extension of an archive anywhere (message.broker.go has ".br"), and it obeys a
     .gitleaksignore in the directory it reads. Here the copy of such a file has "._" for that dot. A path in a
     configuration's own allowlist is compared with the name of the copy, so for such a name it admits nothing.

A configuration with `useDefault = true` gets those default rules in the same place. Its own allowlists still count; an
inline allow comment, a .gitleaksignore and a .git directory do not: the first two hide nothing, and the last is not read.

  scan-secrets.py --source DIR --report FILE [--config FILE] [--timeout SECONDS]
  scan-secrets.py --write-config FILE [--config FILE] [--keep-paths] [--subtree DIR]

--write-config writes the configuration alone, for a scan of history, where git's output cannot be copied in blocks.
--keep-paths leaves the list of file names in it: for old commits, which nobody can correct.
--subtree adds the allowlists of DIR/.gitleaks.toml, when there is one: DIR holds a repository imported with its history,
and each exception counts for its file in DIR and for the same file in that history, which has it at the root. A scan of
files never reads them, so an exception of an imported repository cannot admit a secret in what is published.

The report is a JSON list with, for each finding: RuleID, File (relative to DIR), StartLine, EndLine, StartColumn,
EndColumn (in the original file), SecretSHA256, MatchSHA256 and Tags. It never holds a secret.

Exit codes: 0 nothing found; 1 at least one finding; 2 it could not look (another gitleaks, an unreadable file, a
scanner warning, or a planted secret that the scan did not report).
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import tomllib

VERSION = "8.30.1"
# The default configuration as this version embeds it. Another text is another scanner: nothing is assumed about it.
DEFAULT_START = b'title = "gitleaks config"\n'
DEFAULT_END = b'keywords = ["zendesk"]\n'
DEFAULT_SHA256 = "9656584eb1b74a0f9f501d541df8c1b514b5a28d116d3547c934b029a5157ebf"
UNANCHORED_VALUES = "    '''(?i)^true|false|null$''',\n"
# A line of a go.sum. gitleaks applies this to the line and not to the secret, so a secret beside it is still reported.
MODULE_CHECKSUM = """
[[allowlists]]
description = "a module, its version and its public checksum"
regexTarget = "line"
regexes = ['''^\\s*[\\w.~!/-]+ v[\\w.+-]+(?:/go\\.mod)? h1:[A-Za-z0-9+/]{43}=\\s*$''']
"""
BLOCK = 100_000  # gitleaks' read buffer (sources/file.go, defaultBufferSize)
OVERLAP = 16 * 1024  # a private key of 16,384 bits in PEM is under 13 KiB
SEARCH = 8 * 1024  # how far back a cut looks for a character that no secret holds
DELIMITER = re.compile(rb"[\s\x00\"'`,;<>(){}\[\]]")
ENCODED = re.compile(rb"[\w/+-]")  # the characters of the texts that gitleaks decodes
NOT_ENCODED = bytes(0 if ENCODED.match(bytes([c])) else 1 for c in range(256))
# The names that gitleaks acts on: the extensions of its archive library (mholt/archives 0.1.2), and its ignore file.
ACTS_ON_NAME = re.compile(r"(?i)[.](?=7z|br|bz2|gz|lz|mz|rar|s2|sz|tar|xz|zip|zst|zz|gitleaksignore$)")
CANARY = "scan-secrets-canary.browser.txt"


class CannotLook(Exception):
    pass


def scanner() -> str:
    found = shutil.which("gitleaks")
    if not found:
        raise CannotLook("gitleaks is not on PATH")
    run = subprocess.run([found, "version"], capture_output=True, text=True, timeout=60)
    if run.returncode or run.stdout.strip().removeprefix("v") != VERSION:
        raise CannotLook(f"gitleaks {VERSION} is required; this one answers {run.stdout.strip()[:40]!r}")
    return found


def default_config(keep_paths: bool) -> str:
    """The rules gitleaks embeds, without the parts of its global allowlist that drop a real secret or a file."""
    text = ""
    for folder in os.get_exec_path():  # a wrapper script may come first on PATH; the digest says which text this is
        program = Path(folder) / "gitleaks"
        if not text and program.is_file():
            data = program.read_bytes()
            start = data.find(DEFAULT_START)
            end = data.find(DEFAULT_END, start)
            raw = data[start:end + len(DEFAULT_END)] if 0 <= start < end else b""
            text = raw.decode("utf-8") if hashlib.sha256(raw).hexdigest() == DEFAULT_SHA256 else ""
    if not text:
        raise CannotLook("the default rules inside gitleaks are not the reviewed ones")
    head, rules = text[:text.index("[[rules]]")], text[text.index("[[rules]]"):]
    without, paths = re.subn(r"(?ms)^paths = \[\n.*?^\]\n", "", head)
    if (paths, head.count(UNANCHORED_VALUES), head.count("[allowlist]\n")) != (1, 1, 1):
        raise CannotLook("the global allowlist of gitleaks is not the reviewed one")
    head = (head if keep_paths else without).replace(UNANCHORED_VALUES, "    '''^(?i:true|false|null)$''',\n")
    return head.replace("[allowlist]\n", "[[allowlists]]\n") + MODULE_CHECKSUM + "\n" + rules


def subtree_allowlists(subtree: Path) -> str:
    """The allowlist tables of subtree/.gitleaks.toml, each bound to its own files under subtree and at the root."""
    config = subtree / ".gitleaks.toml"
    if not config.is_file():
        return ""
    tables = tomllib.loads(config.read_text(encoding="utf-8")).get("allowlists", [])
    text = ""
    for table in tables:
        paths = table.get("paths", [])
        if table.get("condition") != "AND" or not paths or not all(path.startswith("^") for path in paths):
            raise CannotLook(f"an allowlist of {subtree.name}/{config.name} is not bound to exact files")
        table["paths"] = [f"^(?:{re.escape(subtree.name)}/)?(?:{path[1:]})" for path in paths]
        # A JSON string, and a list of them, is a TOML one.
        text += "\n[[allowlists]]\n" + "".join(f"{k} = {json.dumps(v, ensure_ascii=False)}\n" for k, v in table.items())
    return text


def write_config(config: Path | None, target: Path, keep_paths: bool = False, subtree: Path | None = None) -> None:
    """The effective configuration of `config` in `target`. It extends a file that is written beside it."""
    defaults = target if config is None else target.with_name(target.name + ".defaults.toml")
    defaults.write_text(default_config(keep_paths), encoding="utf-8")
    if config is None:
        return
    text = config.read_text(encoding="utf-8")
    extended, count = re.subn(r"(?m)^[ \t]*useDefault[ \t]*=[ \t]*true[ \t]*(?=#|$)",
                              lambda _: "path = " + json.dumps(str(defaults.resolve())) + " ", text)
    if count != 1:
        raise CannotLook(f"{config.name} does not extend the default rules exactly once")
    if subtree is not None:
        extended += subtree_allowlists(subtree)
    target.write_text(extended, encoding="utf-8")


def cut_after(data: bytes, begin: int, high: int) -> int:
    """Where to cut data near high: just after the last character that no secret holds, at most SEARCH before. When there is
    none, a multiple of four characters from where the encoded text around high starts, or from begin, itself such a cut."""
    for at in range(high, high - SEARCH, -1):
        if DELIMITER.match(data, at - 1):
            return at
    start = begin + data[begin:high].translate(NOT_ENCODED).rfind(1) + 1
    return high - (high - start) % 4


def staged_name(rel: Path) -> Path:
    """The name of the copy of a file: its own, without what makes gitleaks skip or obey the file."""
    return rel.with_name(ACTS_ON_NAME.sub("._", rel.name))


def stage(source: Path, target: Path) -> list:
    """Copy source in blocks. Returns, for each block, its first line in the copy, and the line and the byte of source
    where its text starts."""
    data = b"\n" + source.read_bytes()
    target.parent.mkdir(parents=True, exist_ok=True)
    blocks, begin, line, staged_line = [], 0, 0, 1  # line 0 is the line feed that every copy starts with
    with target.open("wb") as out:
        while True:
            end = len(data)
            last = end - begin <= BLOCK - 2
            if not last:
                end = cut_after(data, begin, begin + BLOCK - 2)
            piece = data[begin:end]
            blocks.append((staged_line, line, begin - 1))
            out.write(piece)
            if last:
                return blocks
            pad = BLOCK - len(piece)
            out.write(b"\n" * pad)
            staged_line += piece.count(b"\n") + pad
            following = cut_after(data, begin, end - OVERLAP)
            line += data.count(b"\n", begin, following)
            begin = following


def planted_secrets() -> list:
    """Two secrets of the kind the default allowlist drops, assembled here so that this file holds none."""
    return ["gh" + "p_" + "A1b2C3d4E5" + "fal" + "se" + last for last in ("G7h8I9j0K1l2M3n4O5p6Q", "R7s8T9u0V1w2X3y4Z5a6B")]


def plant(target: Path) -> list:
    """A file with one secret across the end of the first block, and one where gitleaks would end its first piece if it
    read on past that block. No delimiter is near them, so the cut goes through the first."""
    text = "x" * (2 * BLOCK)
    second = BLOCK - 2 - OVERLAP + 24_980  # byte 124,980 of the copy: the second block starts OVERLAP before the cut
    for at, secret in zip((BLOCK - 20, second), planted_secrets()):
        text = text[:at] + secret + text[at + len(secret):]
    source = target.with_name(target.name + ".source")
    source.write_text(text, encoding="ascii")
    blocks = stage(source, target)
    source.unlink()
    return blocks


def located(finding: dict, blocks: list) -> dict:
    """The finding at its place in the original file."""
    index = max(i for i, (staged_line, _, _) in enumerate(blocks) if staged_line <= finding["StartLine"])
    staged_line, line, start = blocks[index]
    shift = line - staged_line
    out = dict(finding, StartLine=max(1, finding["StartLine"] + shift), EndLine=max(1, finding["EndLine"] + shift))
    out["_block"], out["_first"], out["_start"] = index, finding["StartLine"] == staged_line, start
    return out


def once(findings: list, source: Path) -> list:
    """One entry for a secret that the overlap of two blocks holds twice."""
    lines, kept, seen = {}, [], []
    for item in findings:
        name = item["File"]
        column = item["StartColumn"]
        if item["_first"] and item["_block"]:
            # The block starts inside this line: count the column from where the line itself starts.
            data = lines.setdefault(name, b"\n" + (source / name).read_bytes())
            at = item["_start"] + 1
            column += at - data.rfind(b"\n", 0, at) - 1
            item["StartColumn"] = column
            if item["EndLine"] == item["StartLine"]:
                item["EndColumn"] += at - data.rfind(b"\n", 0, at) - 1
        key = (name, item["RuleID"], item["SecretSHA256"], item["StartLine"])
        # Two blocks side by side, the same rule and secret on the same line, and columns that differ at most by how
        # gitleaks counts the first line of a piece.
        if any(k == key and b == item["_block"] - 1 and abs(c - column) <= 2 for k, b, c in seen):
            seen.append((key, item["_block"], column))
            continue
        seen.append((key, item["_block"], column))
        kept.append({k: v for k, v in item.items() if not k.startswith("_")})
    return kept


def scan(source: Path, config: Path | None = None, timeout: int = 3600) -> list:
    gitleaks = scanner()
    if not source.is_dir():
        raise CannotLook("the source is not a directory")
    with tempfile.TemporaryDirectory(prefix="scan-secrets-") as temporary:
        scratch = Path(temporary)
        effective, copy, empty = scratch / "config.toml", scratch / "files", scratch / "no-ignore"
        copy.mkdir()
        empty.mkdir()
        write_config(config, effective)
        blocks, true_name = {}, {}

        def add(rel: Path, make):
            """Write the copy of the file at rel with make, and keep its true name and its blocks."""
            staged = staged_name(rel)
            if staged.as_posix() in true_name:
                raise CannotLook("two files would have one name in the copy")
            true_name[staged.as_posix()] = rel.as_posix()
            blocks[rel.as_posix()] = make(copy / staged)

        def refuse(error):
            raise error

        for root, directories, names in os.walk(source, onerror=refuse):
            directories[:] = [d for d in directories if d != ".git"]  # gitleaks does not read one either
            for name in names:
                path = Path(root) / name
                if path.is_symlink():
                    continue
                if not path.is_file():
                    raise CannotLook("the source holds a special file")
                add(path.relative_to(source), lambda target, path=path: stage(path, target))
        if CANARY in blocks:
            raise CannotLook(f"the source holds a file named {CANARY}")
        add(Path(CANARY), plant)
        template, report = scratch / "report.tmpl", scratch / "report.json"
        # Only hashes leave the scanner.
        template.write_text(
            '[{{ range $i, $f := . }}{{ if $i }},{{ end }}{"RuleID":{{ $f.RuleID | toJson }},"File":{{ $f.File | toJson }},'
            '"StartLine":{{ $f.StartLine }},"EndLine":{{ $f.EndLine }},"StartColumn":{{ $f.StartColumn }},'
            '"EndColumn":{{ $f.EndColumn }},"MatchSHA256":{{ $f.Match | sha256sum | toJson }},'
            '"SecretSHA256":{{ $f.Secret | sha256sum | toJson }},"Tags":{{ $f.Tags | toJson }}}{{ end }}]', encoding="utf-8")
        command = [gitleaks, "dir", ".", "--no-banner", "--no-color", "--redact=0", "--log-level=info",
                   "--config", str(effective), "--gitleaks-ignore-path", str(empty), "--ignore-gitleaks-allow",
                   "--max-archive-depth=0", "--max-target-megabytes=0", "--max-decode-depth=5",
                   "--exit-code=99", "--report-format=template", "--report-template", str(template), "--report-path", str(report)]
        # No --timeout: when its own expires, gitleaks can exit 0 with a partial report and no warning. Ours kills it.
        env = {k: v for k, v in os.environ.items() if not k.startswith("GITLEAKS_")}
        run = subprocess.run(command, cwd=copy, env=env, capture_output=True, timeout=timeout)
        trouble = [x for x in run.stderr.splitlines() if re.search(rb"\b(?:WRN|ERR|FTL|PNC)\b", x) and b"leaks found" not in x]
        if run.returncode not in (0, 99) or trouble or not report.is_file():
            raise CannotLook(f"gitleaks did not read everything (exit {run.returncode}, {len(trouble)} warning(s))")
        found = json.loads(report.read_text(encoding="utf-8"))
        if not isinstance(found, list) or (run.returncode == 99) != bool(found):
            raise CannotLook("the report of gitleaks is not whole")
        findings = []
        for finding in found:
            finding["File"] = true_name[Path(finding["File"]).as_posix()]
            finding["Tags"] = finding["Tags"] or []
            findings.append(located(finding, blocks[finding["File"]]))
        planted = {hashlib.sha256(secret.encode()).hexdigest() for secret in planted_secrets()}
        if not planted <= {f["SecretSHA256"] for f in findings if f["File"] == CANARY}:
            raise CannotLook("the scan did not report the secrets planted for it")
        return once(sorted((f for f in findings if f["File"] != CANARY),
                           key=lambda f: (f["File"], f["_block"], f["StartLine"], f["StartColumn"], f["RuleID"])), source)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--source", type=Path)
    parser.add_argument("--report", type=Path)
    parser.add_argument("--config", type=Path)
    parser.add_argument("--write-config", type=Path)
    parser.add_argument("--keep-paths", action="store_true")
    parser.add_argument("--subtree", type=Path)
    parser.add_argument("--timeout", type=int, default=3600)
    args = parser.parse_args(argv)
    if bool(args.source and args.report) == bool(args.write_config) or (args.keep_paths and not args.write_config):
        parser.error("give --source and --report, or --write-config")
    if args.subtree and not (args.write_config and args.config):
        parser.error("--subtree goes with --write-config and --config")
    try:
        if args.write_config:
            write_config(args.config, args.write_config, args.keep_paths, args.subtree)
            return 0
        findings = scan(args.source, args.config, args.timeout)
        args.report.write_text(json.dumps(findings), encoding="utf-8")
    except Exception as error:  # an uncaught one would exit 1, which says that something was found
        detail = str(error) if isinstance(error, CannotLook) else type(error).__name__
        print(f"scan-secrets: COULD NOT LOOK: {detail}", file=sys.stderr)
        return 2
    print(f"scan-secrets: {len(findings)} finding(s)", file=sys.stderr)
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main())
