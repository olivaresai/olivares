#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

"""Bind the module spec's constructors, console entries and placement; --check refuses stale generated code."""

import argparse
import importlib.util
import json
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
# The Community export withholds the edition policy and the licensed table. withheld_rows
# reads and imports them only where .github/ci/edition-paths.tsv exists; the export, marked by
# .olivares-public-export, takes the set recorded in the Community table and writes no licensed one.
# export-closure: absent-by-design modules/registry/constructors_enterprise.gen.go — written and checked only where the edition policy is present
# export-closure: absent-by-design .github/ci/edition-export-debt.txt — read through the gate below only where the edition policy is present
# export-closure: absent-by-design scripts/check-edition-export.py — imported only where the edition policy is present, never run as a program
COMMUNITY_TABLE = "modules/registry/constructors.gen.go"
LICENSED_TABLE = "modules/registry/constructors_enterprise.gen.go"
HEADER = """// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""
LICENSED_HEADER = (
    "// SPDX-FileCopyrightText: 2026 Olivares AI\n"
    "// SPDX-License-Identifier: " + "LicenseRef-Olivares-Commercial\n"
)


def withheld_rows(rows):
    """The rows whose constructor the Community export withholds, read from W1's two files.

    A module is withheld when its whole package folder is paid in .github/ci/edition-paths.tsv
    (or by its modules.json edition) and no path under it is left in
    .github/ci/edition-export-debt.txt, or when a paid non-slot namespace in a shared package
    (such as claude-policy in modules/governance) is placed above Community via
    SHARED_NAMESPACES. The exported tree holds neither file; there the generated table records
    the set it was made with, and only that table is checked.
    """
    if not (ROOT / ".github/ci/edition-paths.tsv").exists():
        if not (ROOT / ".olivares-public-export").exists():
            raise SystemExit("module spec: .github/ci/edition-paths.tsv is missing outside an export")
        recorded = re.search(
            r"^var withheldNamespaces = \[\]string\{(.*)\}$",
            (ROOT / COMMUNITY_TABLE).read_text(), re.M)
        if not recorded:
            raise SystemExit(f"module spec: {COMMUNITY_TABLE} records no withheld set")
        names = set(json.loads("[" + recorded[1] + "]"))
        return [row for row in rows if row["namespace"] in names], False, set()
    loader = importlib.util.spec_from_file_location(
        "check_edition_export", ROOT / "scripts/check-edition-export.py")
    gate = importlib.util.module_from_spec(loader)
    loader.loader.exec_module(gate)
    try:
        policy = gate.Policy(ROOT)
    except gate.Unreadable as exc:
        raise SystemExit(f"module spec: edition policy unreadable: {exc}")
    owed = {line.split("\t")[1] for line in policy.debt if line.startswith("path\t")}
    withheld = []
    withheld_folders = set()
    for row in rows:
        folder = f"modules/{row['package']}/"
        if policy.paid(folder) and not any(path.startswith(folder) for path in owed):
            withheld.append(row)
            withheld_folders.add(row["package"])
        elif (
            row["edition"] != "community"
            and not row.get("edition_slot")
            and gate.SHARED_NAMESPACES.get(row["namespace"]) in policy.paid_rows
        ):
            withheld.append(row)
    return withheld, True, withheld_folders


def constructor_case(row) -> str:
    body = [f'case {json.dumps(row["namespace"])}:']
    for name, dependency in row.get("constructor_inputs", {}).items():
        namespace = json.dumps(dependency["namespace"])
        body.append(f'{name}, ok := built[{namespace}].({dependency["type"]})')
        body.append(
            'if !ok { return nil, fmt.Errorf('
            '"module %s needs a %s constructor input", '
            f'{json.dumps(row["namespace"])}, {namespace}) }}'
        )
    body.append(f'return {row["constructor"]}, nil')
    return "\n".join(body)


def go_source(constraint, rows, function, fallback, extra="", packages=None) -> str:
    imports = {row["constructor"].split(".", 1)[0]: row["package"] for row in rows}
    # A constructor input names the type of an earlier row, which may sit in the other
    # table (siemforward, withheld, takes the shipped *eventing.Module): import its package.
    for row in rows:
        for dependency in row.get("constructor_inputs", {}).values():
            alias = dependency["type"].lstrip("*").split(".", 1)[0]
            imports.setdefault(alias, (packages or {})[dependency["namespace"]])
    uses_fmt = "fmt." in fallback or any(row.get("constructor_inputs") for row in rows)
    source = LICENSED_HEADER if constraint == "enterprise" else HEADER
    if constraint:
        source += f"\n//go:build {constraint}\n"
    source += "\n// Code generated by scripts/generate-module-spec.py; DO NOT EDIT.\n\n"
    source += "package registry\n\nimport (\n"
    if uses_fmt:
        source += '"fmt"\n\n'
    source += '"github.com/olivaresai/olivares/core/api"\n'
    source += "\n".join(
        f'{alias} "github.com/olivaresai/olivares/modules/{package}"'
        for alias, package in sorted(imports.items())
    )
    source += f"\n)\n{extra}\nfunc {function}(namespace string, built map[string]api.Module) (api.Module, error) {{\n"
    if rows:
        source += "switch namespace {\n" + "\n".join(constructor_case(row) for row in rows)
        source += f"\ndefault:\n{fallback}\n}}\n}}\n"
    else:
        source += f"_ = built\n{fallback}\n}}\n"
    return subprocess.run(
        ["gofmt"], input=source, text=True, capture_output=True, check=True
    ).stdout


def check_refusals(rows):
    """Refuse a row that holds both a title and a refusal, or a refusal that cannot answer.

    A title puts the row behind the route gate, which answers before the row's own
    refusal could; a refusal needs the status, code and message of the documented error
    envelope. modules/registry/placeholder_test.go holds the same two rules for the
    Community build; this check refuses them at generation time, before any table is made.
    """
    for row in rows:
        namespace = row["namespace"]
        refusal = row.get("refusal")
        if row.get("title") and refusal is not None:
            raise SystemExit(
                f"module spec: {namespace} has a title and a refusal: the route gate "
                "would answer before its refusal; keep one of them")
        if refusal is None:
            continue
        if not isinstance(refusal, dict):
            raise SystemExit(f"module spec: {namespace} has a refusal that is not an object")
        status = refusal.get("status")
        if isinstance(status, bool) or not isinstance(status, int) or not 400 <= status <= 599:
            raise SystemExit(
                f"module spec: {namespace} refusal has status {status!r}, "
                "want an HTTP error status from 400 to 599")
        for field in ("code", "message"):
            value = refusal.get(field)
            if not isinstance(value, str) or not value.strip():
                raise SystemExit(f"module spec: {namespace} refusal has no {field}")


def generate_constructors(rows, withheld, withheld_folders=None):
    """The Community table and the licensed (enterprise) table of default constructors."""
    check_refusals(rows)
    names = {row["namespace"] for row in withheld}
    packages = withheld_folders if withheld_folders is not None else set()
    for row in rows:
        if row["namespace"] in names:
            # The placeholder holds the namespace for the route gate, or answers the refusal
            # its row keeps: without a title or a refusal, and a paid edition, nothing would
            # refuse there, and the namespace would answer 404.
            if not (row.get("title") or row.get("refusal")) or row["edition"] == "community":
                raise SystemExit(f"module spec: withheld {row['namespace']} needs a title or a refusal, and a paid edition")
            continue
        if row["package"] in packages:
            raise SystemExit(f"module spec: {row['namespace']} shares a withheld package")
        for dependency in row.get("constructor_inputs", {}).values():
            if dependency["namespace"] in names:
                raise SystemExit(
                    f"module spec: {row['namespace']} needs withheld {dependency['namespace']}")
    shipped = [row for row in rows if row["namespace"] not in names]
    recorded = ", ".join(json.dumps(row["namespace"]) for row in withheld)
    community = go_source(
        "",
        shipped,
        "newDefault",
        "return withheld(namespace, built)",
        "\n// withheldNamespaces are the rows whose package the Community export withholds\n"
        "// (.github/ci/edition-paths.tsv, .github/ci/edition-export-debt.txt). This table does not import\n"
        "// them: a Community build answers each with its placeholder, the licensed build\n"
        "// with the module (constructors_enterprise.gen.go).\n"
        f"var withheldNamespaces = []string{{{recorded}}}\n",
        packages={row["namespace"]: row["package"] for row in rows},
    )
    licensed = go_source(
        "enterprise",
        withheld,
        "withheld",
        'return nil, fmt.Errorf("module spec %q has no generated constructor; '
        'run scripts/generate-module-spec.py", namespace)',
        packages={row["namespace"]: row["package"] for row in rows},
    )
    return community, licensed


def quote(name: str) -> str:
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9-]*", name):
        raise SystemExit(f"module spec: invalid console name {name!r}")
    return f"'{name}'"


def object_key(namespace: str) -> str:
    """An object key as prettier prints it: bare where it is an identifier."""
    if re.fullmatch(r"[A-Za-z_$][A-Za-z0-9_$]*", namespace):
        return namespace
    return quote(namespace)


def generate_console(rows) -> str:
    """The console's copy of each row's console entries and placement, as prettier prints it."""
    lines = [
        HEADER,
        "// Code generated by scripts/generate-module-spec.py; DO NOT EDIT.",
        "",
        "import type { PaidEdition } from '@/lib/api/errors'",
        "",
        "/** The console views each built-in module's state governs (module spec",
        " * `console_entries`), in registration order. One row at most names a view. */",
        "export const CONSOLE_ENTRIES: Readonly<Record<string, readonly string[]>> = {",
    ]
    for row in rows:
        key = object_key(row["namespace"])
        views = [quote(view) for view in row.get("console_entries", [])]
        line = f"  {key}: [{', '.join(views)}],"
        if len(line) <= 80:
            lines.append(line)
        else:
            lines += [f"  {key}: ["] + [f"    {view}," for view in views] + ["  ],"]
    lines += [
        "}",
        "",
        "export interface ModulePlacement {",
        "  edition: PaidEdition",
        "  readsBelow: boolean",
        "}",
        "",
        "/** The modules the route gate places above Community (module spec `edition` and",
        " * `reads_below`, on a row with a `title`): below its edition a module's routes are",
        " * refused naming that edition, except GET and HEAD where `readsBelow` keeps",
        " * stored data readable. A row without a title keeps its own refusal. */",
        "export const PLACED_MODULES: Readonly<Record<string, ModulePlacement>> = {",
    ]
    for row in rows:
        if row.get("title"):
            edition = quote(row["edition"])
            reads = "true" if row.get("reads_below") else "false"
            lines.append(
                f"  {object_key(row['namespace'])}: "
                f"{{ edition: {edition}, readsBelow: {reads} }},"
            )
    lines += [
        "}",
        "",
        "/** Every built-in module above Community and the edition that holds it (module spec",
        " * `edition`, which follows the editions' placement), with or without a title. */",
        "export const MODULE_EDITIONS: Readonly<Record<string, PaidEdition>> = {",
    ]
    for row in rows:
        edition = row.get("edition", "community")
        if edition != "community":
            lines.append(f"  {object_key(row['namespace'])}: {quote(edition)},")
    lines.append("}")
    return "\n".join(lines) + "\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    rows = json.loads((ROOT / "core/modulespec/modules.json").read_text())
    withheld, licensed_here, withheld_folders = withheld_rows(rows)
    community, licensed = generate_constructors(rows, withheld, withheld_folders)
    outputs = {
        ROOT / COMMUNITY_TABLE: community,
        ROOT / "web/src/features/module-spec.gen.ts": generate_console(rows),
    }
    if licensed_here:
        outputs[ROOT / LICENSED_TABLE] = licensed
    for output, expected in outputs.items():
        if args.check:
            if not output.exists() or output.read_text() != expected:
                raise SystemExit(
                    f"{output.relative_to(ROOT)} is stale: "
                    "run python3 scripts/generate-module-spec.py"
                )
        else:
            output.write_text(expected)
