#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Check raw footage before it leaves the lab; quarantine what fails.

    redaction-check.py --deny FILE [--deny FILE...] [--values FILE] --quarantine DIR
                       [--ocr-fps N] [--jobs N] [--dry-run] FILE...

Two lists are searched. A deny list holds one rule per line, `name<whitespace>regex` (Python
syntax, matched case-insensitively; `#` starts a comment): shapes that must never be on screen
(a real e-mail, an address outside the documentation ranges, a key or token shape) and the
names the lab must not show (internal hosts, private repositories, agent names). The repository
ships the generic list beside this file; the private one is the operator's and lives outside
any repository. A values file (`name=value` per line, readable by its owner only, never an
argument) holds the known secrets of the take: setup token, passwords, provider and license
keys, tokens. Each value is searched in every form scripts/redact-first-use-artifacts.py
knows (raw, URL-encoded, JSON-escaped, base64).

What is read, per file:
  .cast            the terminal's whole output joined into one text with escape sequences
                   removed, so a value typed one keystroke per event is still one string
  video            three frames per second (--ocr-fps, the launch plan's rate) through ffmpeg, each frame
                   read by tesseract
  image            read by tesseract
  text (.har .json .jsonl .log .txt .srt .vtt .md .csv .sql .html)  as bytes and as text
Anything else cannot be read and fails: a file nobody looked at does not leave the lab.

OCR is a backstop, not the protection: demo data and masked entry at capture are. It reads
sampled frames, and a word it misreads is not found. Values are compared to OCR text with
whitespace removed; shapes match on the text as read.

The sidecars FILE.take.json and FILE.markers.json are searched as text too.

Every file gets FILE.redaction.json (result, sha256 at check time, rule names and places,
never a matched text). A file that fails or could not be read moves to the quarantine
directory with its sidecars. Exit status: 0 every file passed, 1 a finding, 2 bad usage,
3 nothing found but something could not be read.
"""
import argparse
import concurrent.futures
import hashlib
import importlib.util
import json
import os
import re
import shutil
import stat
import subprocess
import sys
import tempfile

CHECKER = "redaction-check/1"
HERE = os.path.dirname(os.path.abspath(__file__))
VIDEO = (".mkv", ".mp4", ".webm", ".mov")
IMAGE = (".png", ".jpg", ".jpeg", ".ppm")
TEXT = (".har", ".json", ".jsonl", ".log", ".txt", ".srt", ".vtt", ".md", ".csv", ".sql", ".html")
SIDECARS = (".take.json", ".redaction.json", ".markers.json", ".progress")
ANSI = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Z0-9]|\x1b[=>]")
MIN_VALUE = 6


def value_forms():
    """value_forms from the journey redactor: one definition of the forms a secret takes."""
    path = os.path.join(os.path.dirname(HERE), "redact-first-use-artifacts.py")
    spec = importlib.util.spec_from_file_location("redact_first_use", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.value_forms


def load_deny(paths):
    rules = []
    for path in paths:
        with open(path, encoding="utf-8") as f:
            for number, raw in enumerate(f, 1):
                line = raw.strip()
                if not line or line.startswith("#"):
                    continue
                parts = line.split(None, 1)
                if len(parts) != 2:
                    raise ValueError("%s:%d is not `name regex`" % (path, number))
                rules.append((parts[0], re.compile(parts[1], re.IGNORECASE)))
    return rules


def load_values(path):
    st = os.stat(path)
    if stat.S_IMODE(st.st_mode) & 0o077:
        raise ValueError("%s is readable by others; chmod 600 it" % path)
    values = []
    with open(path, encoding="utf-8") as f:
        for number, raw in enumerate(f, 1):
            line = raw.rstrip("\n")
            if not line.strip() or line.lstrip().startswith("#"):
                continue
            name, sep, value = line.partition("=")
            if not sep or not name.strip():
                raise ValueError("%s:%d is not name=value" % (path, number))
            if len(value) < MIN_VALUE:
                raise ValueError("%s:%d: value %s is shorter than %d characters" % (path, number, name.strip(), MIN_VALUE))
            values.append((name.strip(), value))
    return values


class Search:
    def __init__(self, rules, values, forms):
        self.rules = rules
        self.values = [(name, value, forms(value)) for name, value in values]

    def text(self, text, where):
        """Shape rules and raw values over a text; findings name the rule, never the match."""
        found = [{"rule": name, "where": where} for name, rx in self.rules if rx.search(text)]
        squeezed = re.sub(r"\s+", "", text)
        for name, value, _ in self.values:
            if value in text or re.sub(r"\s+", "", value) in squeezed:
                found.append({"rule": "value:" + name, "where": where})
        return found

    def data(self, data, where):
        """Every encoded form of each value over bytes, then the text rules."""
        found = []
        for name, _, forms in self.values:
            hit = next((form for form, needle in forms if needle in data), None)
            if hit:
                found.append({"rule": "value:%s (%s)" % (name, hit), "where": where})
        return found + [f for f in self.text(data.decode("utf-8", "replace"), where) if not f["rule"].startswith("value:")]


def cast_text(path):
    """The output of an asciicast v2 file as one text, without escape sequences."""
    streams = {"o": [], "i": []}  # output and input joined apart, so echoed keys do not interleave
    with open(path, encoding="utf-8") as f:
        header = json.loads(f.readline())
        head = json.dumps(header.get("env", {})) + " " + str(header.get("title", ""))
        for raw in f:
            if raw.strip():
                event = json.loads(raw)
                if len(event) >= 3 and event[1] in streams:
                    streams[event[1]].append(event[2])
    return "\n".join([head] + [ANSI.sub("", "".join(parts)) for parts in streams.values()])


def ocr(image):
    out = subprocess.run(["tesseract", image, "-", "--psm", "11"], capture_output=True, text=True, timeout=120)
    if out.returncode != 0:
        raise RuntimeError("tesseract rc %d" % out.returncode)
    return out.stdout


def video_frames(path, fps, tmp):
    pattern = os.path.join(tmp, "f%06d.png")
    out = subprocess.run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-i", path,
                          "-vf", "fps=%s" % fps, "-f", "image2", pattern], capture_output=True, text=True)
    if out.returncode != 0:
        raise RuntimeError("ffmpeg rc %d" % out.returncode)
    frames = sorted(n for n in os.listdir(tmp) if n.endswith(".png"))
    if not frames:
        raise RuntimeError("ffmpeg wrote no frame")
    return [os.path.join(tmp, n) for n in frames]


def check(path, search, args):
    """(result, findings, ocr) for one file."""
    name = path.lower()
    if name.endswith(".cast"):
        return search.text(cast_text(path), "cast output") + search.data(open(path, "rb").read(), "cast file"), None
    if name.endswith(TEXT):
        return search.data(open(path, "rb").read(), "file"), None
    if name.endswith(IMAGE):
        return search.text(ocr(path), "image"), {"frames": 1}
    if name.endswith(VIDEO):
        with tempfile.TemporaryDirectory(prefix="redaction-") as tmp:
            frames = video_frames(path, args.ocr_fps, tmp)
            with concurrent.futures.ThreadPoolExecutor(args.jobs) as pool:
                texts = list(pool.map(ocr, frames))
        found = []
        for i, text in enumerate(texts):
            found += search.text(text, "frame at %.1f s" % (i / float(args.ocr_fps)))
        return found, {"frames": len(frames), "fps": args.ocr_fps}
    raise RuntimeError("no reader for this kind of file")


def sidecars(path, search):
    """The recorder's sidecars leave the lab with the file (markers, take, its manifest line): search them too."""
    found = []
    for suffix in (".take.json", ".markers.json"):
        if os.path.exists(path + suffix):
            with open(path + suffix, "rb") as f:
                found += search.data(f.read(), "sidecar " + suffix)
    return found


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def quarantine(path, into):
    os.makedirs(into, exist_ok=True)
    moved = os.path.join(into, os.path.basename(path))
    for suffix in ("",) + SIDECARS:
        if os.path.exists(path + suffix):
            shutil.move(path + suffix, moved + suffix)
    return moved


def kind(path):
    name = path.lower()
    for label, ends in (("cast", (".cast",)), ("text", TEXT), ("image", IMAGE), ("video", VIDEO)):
        if name.endswith(ends):
            return label
    return "unreadable"


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--deny", action="append", required=True)
    ap.add_argument("--values")
    ap.add_argument("--quarantine", required=True)
    ap.add_argument("--ocr-fps", type=float, default=3.0)
    ap.add_argument("--jobs", type=int, default=4)
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("files", nargs="+")
    args = ap.parse_args(argv)
    try:
        rules = load_deny(args.deny)
        values = load_values(args.values) if args.values else []
    except (OSError, ValueError, re.error) as err:
        print("redaction-check: %s" % err, file=sys.stderr)
        return 2
    if args.dry_run:
        tools = {t: bool(shutil.which(t)) for t in ("ffmpeg", "tesseract")}
        print(json.dumps({"rules": len(rules), "values": len(values), "tools": tools, "quarantine": args.quarantine,
                          "files": [{"file": f, "kind": kind(f)} for f in args.files]}, indent=1))
        return 0
    search = Search(rules, values, value_forms())
    deny_digests = [sha256(p) for p in args.deny]
    worst = 0
    for path in args.files:
        digest = None
        try:
            digest = sha256(path)  # an unreadable file is could-not-look and quarantined, not a crash
            findings, ocr_info = check(path, search, args)
            findings += sidecars(path, search)
            result = "fail" if findings else "pass"
        except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as err:
            findings, ocr_info, result = [{"rule": "could-not-look", "where": type(err).__name__ + ": " + str(err)}], None, "could-not-look"
        if result != "pass":
            path = quarantine(path, args.quarantine)
            worst = 1 if result == "fail" or worst == 1 else 3
        report = {"checker": CHECKER, "file": os.path.basename(path), "sha256": digest, "result": result,
                  "deny_lists": deny_digests, "values": len(values), "ocr": ocr_info, "findings": findings}
        with open(path + ".redaction.json", "w", encoding="utf-8") as f:
            json.dump(report, f, indent=1)
        print("redaction-check: %s %s%s" % (result.upper(), path, "".join(
            "\n  %s in %s" % (x["rule"], x["where"]) for x in findings)))
    return worst


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
