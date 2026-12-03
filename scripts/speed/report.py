#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""The speed rows against their budgets: one table from one or more runs of scripts/speed/speed.sh.

Usage: report.py [--budgets FILE] [--json OUT] RUN_DIR [RUN_DIR ...]
       report.py --host           (this machine and its load, as speed.sh records it)
       report.py --check-host     (exit 3 unless this machine is the declared one)
Each RUN_DIR holds the run's measures.json (written by speed.mjs) and host.json (written by speed.sh).
The samples of every run are pooled per measure, so N runs give each row N times its samples.

Exit 0: every row inside its budget, on the declared machine.
Exit 1: at least one row over its budget (the table says by how much).
Exit 3: no row over, but a row was not measured or the runs were not on the declared machine: not a pass.
Exit 2: the input could not be read (no table).
"""
import argparse
import json
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent


def median(values):
    v = sorted(values)
    n = len(v)
    return v[n // 2] if n % 2 else (v[n // 2 - 1] + v[n // 2]) / 2


def fmt(value):
    return f"{value:.0f}" if abs(value) >= 10 else f"{value:.1f}".rstrip("0").rstrip(".")


def load(path):
    try:
        return json.loads(Path(path).read_text(encoding="utf-8"))
    except (OSError, ValueError) as e:
        raise SystemExit(f"speed report: cannot read {path}: {e}") from None


def read_host():
    """The machine this runs on and its load: CPU model, threads, memory, 1-minute load, and the share of time some
    task stalled on CPU, memory or I/O over the last 10 s (/proc/pressure, PSI «some avg10»; a resource the kernel
    does not report is left out)."""
    import os
    cpu = next((l.split(":", 1)[1].strip() for l in open("/proc/cpuinfo") if l.startswith("model name")), "")
    mem = next(int(l.split()[1]) for l in open("/proc/meminfo") if l.startswith("MemTotal:"))
    psi = {}
    for resource in ("cpu", "memory", "io"):
        try:
            some = open(f"/proc/pressure/{resource}").readline().split()
        except OSError:
            continue
        psi[resource] = float(dict(f.split("=") for f in some[1:])["avg10"])
    return {"cpu_model": cpu, "threads": os.cpu_count(), "mem_gib": round(mem / 1048576, 1),
            "load1": float(open("/proc/loadavg").read().split()[0]), "psi": psi}


def machine_matches(machine, host):
    """The declared shape: the CPU model, the thread count and the memory within 10 %."""
    reasons = []
    if machine["cpu_model"] not in (host.get("cpu_model") or ""):
        reasons.append(f"CPU {host.get('cpu_model') or 'unknown'!r}, declared {machine['cpu_model']!r}")
    if host.get("threads") != machine["threads"]:
        reasons.append(f"{host.get('threads')} threads, declared {machine['threads']}")
    mem = host.get("mem_gib") or 0
    if abs(mem - machine["mem_gib"]) > machine["mem_gib"] * 0.1:
        reasons.append(f"{mem} GiB, declared {machine['mem_gib']}")
    return reasons


def evaluate(budgets, runs):
    """runs: list of (measures.json, host.json) dicts. Returns (rows, machine_reasons, verdict, rc)."""
    pooled, missing = {}, {}
    for measures, _ in runs:
        for key, values in (measures.get("measures") or {}).items():
            pooled.setdefault(key, []).extend(v for v in values if isinstance(v, (int, float)) and v >= 0)
        for key, reason in (measures.get("missing") or {}).items():
            missing.setdefault(key, []).append(reason)
    machine_reasons = sorted({r for _, host in runs for r in machine_matches(budgets["machine"], host)})
    rows = []
    for spec in budgets["rows"]:
        unit = spec["unit"]
        checks, measured, details, failed = [], {}, [], []
        status = "PASS"
        for check in spec["checks"]:
            key, stat, limit = check["measure"], check["stat"], check["max"]
            values = pooled.get(key) or []
            label = "" if len({c["measure"] for c in spec["checks"]}) == 1 else key + " "
            checks.append(f"{label}{stat} ≤ {fmt(limit)} {unit}")
            if not values:
                status = "NOT MEASURED"
                # "*": the run could not measure anything (the engine never answered, the walk wrote nothing).
                why = "; ".join(sorted(set(missing.get(key) or missing.get("*") or ["no sample in any run"])))
                details.append(f"{label}not measured: {why}")
                continue
            med, top = median(values), max(values)
            measured[key] = f"{label}median {fmt(med)} ({fmt(min(values))}–{fmt(top)}, n={len(values)}) {unit}"
            value = med if stat == "median" else top
            if value > limit:
                if status == "PASS":
                    status = "FAIL"
                failed.append((stat, med, limit))
                details.append(f"{label}{stat} over by {fmt(value - limit)} {unit} ({fmt(value)} > {fmt(limit)})")
        # Over on spread alone: only maxima are over, and each one's median is inside that same limit.
        if failed and all(stat == "max" and med <= limit for stat, med, limit in failed):
            details.append("over on spread alone: the median is inside")
        rows.append({"row": spec["row"], "name": spec["name"], "budget": ", ".join(checks),
                     "measured": "; ".join(measured.values()) or "—", "status": status,
                     "detail": "; ".join(details), "method": spec["method"]})
    if any(r["status"] == "FAIL" for r in rows):
        verdict, rc = "FAIL", 1
    elif any(r["status"] == "NOT MEASURED" for r in rows) or machine_reasons:
        verdict, rc = "INCOMPLETE", 3
    else:
        verdict, rc = "PASS", 0
    return rows, machine_reasons, verdict, rc


def render(budgets, runs, rows, machine_reasons, verdict):
    out = []
    hosts = sorted({f"{h.get('cpu_model', '?')}, {h.get('threads', '?')} threads, {h.get('mem_gib', '?')} GiB"
                    for _, h in runs})
    builds = sorted({f"{h.get('version', '?')} sha256 {str(h.get('binary_sha256', '?'))[:16]}…" for _, h in runs})
    out.append(f"Speed rows: {len(runs)} run(s) on {', '.join(hosts)}; build {', '.join(builds)}.")
    if machine_reasons:
        out.append(f"Not the declared machine: {'; '.join(machine_reasons)}. "
                   "Not release evidence.")
    loads = [s for _, h in runs for s in [h.get("load1_start"), h.get("load1_end")] if isinstance(s, (int, float))]
    if loads:
        out.append(f"Host 1-minute load at the runs' starts and ends: {min(loads):.1f} to {max(loads):.1f} "
                   "(each step's load is in measures.json).")
    stalls = []
    for resource in ("cpu", "memory", "io"):
        seen = [p[resource] for _, h in runs for p in (h.get("psi_start") or {}, h.get("psi_end") or {}) if resource in p]
        if seen:
            stalls.append(f"{resource} {min(seen):.1f} to {max(seen):.1f} %")
    if stalls:
        out.append(f"Host pressure (PSI some avg10) at the runs' starts and ends: {', '.join(stalls)}.")
    out.append("")
    out.append("| Row | Number | Budget | Measured | Result | By how much / why |")
    out.append("|---|---|---|---|---|---|")
    for r in rows:
        out.append(f"| {r['row']} | {r['name']} | {r['budget']} | {r['measured']} | {r['status']} | {r['detail']} |")
    out.append("")
    out.append("Method of each row:")
    for r in rows:
        out.append(f"- {r['row']}: {r['method']}")
    out.append("")
    out.append(f"Budgets: scripts/speed/budgets.json. {budgets['source']}")
    out.append(f"VERDICT {verdict}")
    return "\n".join(out)


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    p.add_argument("--budgets", default=str(HERE / "budgets.json"))
    p.add_argument("--json", help="also write the rows as JSON here")
    p.add_argument("--host", action="store_true", help="print this machine and its load as JSON, and nothing else")
    p.add_argument("--check-host", action="store_true",
                   help="exit 3, naming why, unless this machine is the declared one; 0 when it is")
    p.add_argument("runs", nargs="*")
    a = p.parse_args(argv)
    if a.host:
        print(json.dumps(read_host()))
        return 0
    if a.check_host:
        machine = load(a.budgets)["machine"]
        host = read_host()
        reasons = machine_matches(machine, host)
        if reasons:
            print(f"Not the declared machine: {'; '.join(reasons)}. A run here is not release evidence: stopping before "
                  "the build.")
            return 3
        print(f"The declared machine: {host['cpu_model']}, {host['threads']} threads, {host['mem_gib']} GiB; "
              f"load {host['load1']:.1f}, pressure {host['psi']}.")
        return 0
    if not a.runs:
        p.error("name at least one run directory")
    budgets = load(a.budgets)
    runs = [(load(Path(d) / "measures.json"), load(Path(d) / "host.json")) for d in a.runs]
    rows, machine_reasons, verdict, rc = evaluate(budgets, runs)
    print(render(budgets, runs, rows, machine_reasons, verdict))
    if a.json:
        Path(a.json).write_text(json.dumps({"verdict": verdict, "machine": machine_reasons, "rows": rows},
                                           indent=1, ensure_ascii=False) + "\n", encoding="utf-8")
    return rc


if __name__ == "__main__":
    sys.exit(main())
