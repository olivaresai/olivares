#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Run every command in a chained lint step and report all failures together.

Standard `task` and `bash -e` stop on the first failing command, allowing one
red check to mask later broken checks in the same step until the first one is
fixed. This runner executes every check in order, streams its output, prints
the complete list of failing checks at the end, and exits non-zero if any
check failed.

Modes:
  --task NAME   Read `cmds:` for NAME from Taskfile.yml and run every entry (repeatable).
  --stdin       Read one shell command per non-empty, non-comment stdin line.
  --cmd CMD     Add a shell command (repeatable).
  --list        Print the resolved command list as JSON and exit 0 (no run).
"""

import argparse
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import time

FIRST_INSTALL_TEMPLATE = '{{if eq (default "" .FIRST_INSTALL) "true"}}--first-install{{end}}'


def expand_templates(cmd: str) -> str:
    if FIRST_INSTALL_TEMPLATE in cmd:
        replacement = "--first-install" if os.environ.get("FIRST_INSTALL", "") == "true" else ""
        cmd = cmd.replace(FIRST_INSTALL_TEMPLATE, replacement)
        cmd = re.sub(r"[ \t]+$", "", cmd)
    if "{{" in cmd or "}}" in cmd:
        raise ValueError(f"unsupported Taskfile template in command: {cmd!r}")
    return cmd


def parse_taskfile_cmds(taskfile: Path, task_name: str) -> list[str]:
    """Extract `cmds:` entries for `task_name` from a standard Taskfile without PyYAML."""
    lines = taskfile.read_text(encoding="utf-8").splitlines()
    task_header = f"  {task_name}:"
    start = None
    for idx, line in enumerate(lines):
        if line == task_header or line.startswith(task_header + " ") or line.startswith(task_header + "#"):
            start = idx + 1
            break
    if start is None:
        raise ValueError(f"task {task_name!r} not found in {taskfile}")

    cmds_start = None
    task_end = len(lines)
    for idx in range(start, len(lines)):
        line = lines[idx]
        if re.match(r"^  [A-Za-z0-9_.:-]+:", line) or (line and not line.startswith(" ") and not line.startswith("#")):
            task_end = idx
            break
        if re.match(r"^    cmds:\s*(#.*)?$", line):
            cmds_start = idx + 1
        # Only `cmds:` is run. A key that adds work or conditions would be skipped in silence.
        m_key = re.match(r"^    (deps|preconditions|requires|status|vars|env|dotenv|dir|platforms|set|shopt):", line)
        if m_key:
            raise ValueError(f"task {task_name!r} has {m_key.group(1)!r}, which this runner does not run")
    if cmds_start is None:
        raise ValueError(f"task {task_name!r} has no cmds section in {taskfile}")

    commands: list[str] = []
    idx = cmds_start
    while idx < task_end:
        line = lines[idx]
        if not line.strip() or line.lstrip().startswith("#"):
            idx += 1
            continue
        if re.match(r"^    [A-Za-z0-9_.-]+:", line):
            break
        m_task = re.match(r"^      - task:\s*([A-Za-z0-9_.:-]+)\s*(#.*)?$", line)
        if m_task:
            commands.append(f"task {shlex.quote(m_task.group(1))}")
            idx += 1
            continue
        m_block = re.match(r"^      - ([>|][-+]?)\s*(#.*)?$", line)
        if m_block:
            style = m_block.group(1)[0]
            idx += 1
            block_lines: list[str] = []
            while idx < task_end:
                sub = lines[idx]
                if not sub.strip():
                    block_lines.append("")
                    idx += 1
                    continue
                if sub.startswith("        "):
                    block_lines.append(sub[8:])
                    idx += 1
                    continue
                break
            joined = " ".join(part.strip() for part in block_lines if part.strip()) if style == ">" else "\n".join(block_lines)
            commands.append(expand_templates(joined))
            continue
        m_plain = re.match(r"^      - (.+)$", line)
        if m_plain:
            raw = m_plain.group(1).strip()
            if len(raw) >= 2 and ((raw[0] == "'" and raw[-1] == "'") or (raw[0] == '"' and raw[-1] == '"')):
                raw = raw[1:-1]
            commands.append(expand_templates(raw))
            idx += 1
            continue
        raise ValueError(f"unsupported cmds entry in {task_name!r} at line {idx + 1}: {line!r}")

    if not commands:
        raise ValueError(f"task {task_name!r} has empty cmds in {taskfile}")
    return commands


def load_stdin_cmds() -> list[str]:
    commands: list[str] = []
    for raw in sys.stdin.read().splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        commands.append(line)
    if not commands:
        raise ValueError("no commands provided on stdin")
    return commands


def run_all(commands: list[str], label: str) -> int:
    total = len(commands)
    failures: list[tuple[int, str, int]] = []
    for index, cmd in enumerate(commands, 1):
        print(f"=== [{index}/{total}] {cmd} ===", flush=True)
        started = time.monotonic()
        result = subprocess.run(["bash", "-euo", "pipefail", "-c", cmd])
        print(f"--- [{index}/{total}] took {time.monotonic() - started:.0f} s", flush=True)
        if result.returncode != 0:
            failures.append((index, cmd, result.returncode))
            print(f"--- [{index}/{total}] FAILED (exit {result.returncode}): {cmd}", flush=True)
    if failures:
        summary = [f"run-all-checks: FAILED {len(failures)} of {total} checks in {label}:"]
        for index, cmd, rc in failures:
            summary.append(f"  - [{index}/{total}] (exit {rc}) {cmd}")
        text = "\n".join(summary)
        print(text, file=sys.stderr, flush=True)
        return 1
    print(f"run-all-checks: OK — {total}/{total} checks passed in {label}", flush=True)
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--task", action="append", default=[], help="Taskfile task name whose cmds will all be executed")
    parser.add_argument("--taskfile", default="Taskfile.yml", help="Path to Taskfile.yml")
    parser.add_argument("--stdin", action="store_true", help="Read newline-separated commands from stdin")
    parser.add_argument("--cmd", action="append", default=[], help="Shell command to execute (repeatable)")
    parser.add_argument("--list", action="store_true", help="Print resolved commands as JSON and exit 0")
    args = parser.parse_args()

    modes = int(bool(args.task)) + int(bool(args.stdin)) + int(bool(args.cmd))
    if modes != 1:
        parser.error("specify exactly one of --task, --stdin, or --cmd")

    if args.task:
        commands = [cmd for name in args.task for cmd in parse_taskfile_cmds(Path(args.taskfile), name)]
        label = ", ".join(args.task)
    elif args.stdin:
        commands = load_stdin_cmds()
        label = "stdin"
    else:
        commands = list(args.cmd)
        label = "cmd"

    if args.list:
        print(json.dumps(commands))
        return 0
    return run_all(commands, label)


if __name__ == "__main__":
    raise SystemExit(main())
