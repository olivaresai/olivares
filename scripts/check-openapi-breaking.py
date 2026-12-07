#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""check-openapi-breaking.py: a breaking change of the REST API is red.

Compares a committed OpenAPI snapshot with the same snapshot at a base commit (in the compile checks,
ci-compile.yml, the checked commit's first parent: main, on a pull request's merge commit) and fails on a change
that breaks a client written against the base. The compatibility policy (CHANGELOG.md, AGENTS.md «We do not break
users») keeps routes, fields and status codes. A break is:

  - an operation (path and method) that is gone;
  - a success or documented status code of an operation that is gone;
  - a request parameter that is new and required, or a parameter that became required;
  - a request parameter that is gone;
  - a request body that is new and required, or a property of it that is new and required (or became required);
  - a response property that is gone (in any JSON response the base documented);
  - a changed type of a parameter, a request property or a response property.

An additive change (a new operation, an optional parameter or property, a new response property, a new status code)
is green. A break that the release owner approved stays through .github/ci/openapi-breaking-allowances.tsv: tab-separated snapshot path,
the finding's exact text, and the reason; a line with no reason is refused.

  Usage: check-openapi-breaking.py --base-ref <commit> [--allowances FILE] SNAPSHOT...
         check-openapi-breaking.py --base-file FILE --head-file FILE
  Exit:  0 no break, 1 breaks found, 2 could not look (a snapshot unreadable at the base or in the tree).
"""
from __future__ import annotations

import argparse
import json
import subprocess
import sys
from pathlib import Path

METHODS = ("get", "put", "post", "delete", "patch", "head", "options", "trace")


class Doc:
    """One OpenAPI document with its component references resolved on demand."""

    def __init__(self, doc: dict):
        self.doc = doc

    def resolve(self, node):
        seen = set()
        while isinstance(node, dict) and "$ref" in node:
            ref = node["$ref"]
            if ref in seen or not isinstance(ref, str) or not ref.startswith("#/"):
                return {}
            seen.add(ref)
            target = self.doc
            for part in ref[2:].split("/"):
                part = part.replace("~1", "/").replace("~0", "~")
                target = target.get(part, {}) if isinstance(target, dict) else {}
            node = target
        return node if isinstance(node, dict) else {}

    def flat(self, schema, depth=0):
        """The schema resolved, with allOf merged into one set of properties and required names."""
        schema = self.resolve(schema)
        if depth > 32 or not schema.get("allOf"):
            return schema
        merged = {k: v for k, v in schema.items() if k != "allOf"}
        props = dict(merged.get("properties") or {})
        required = list(merged.get("required") or [])
        for part in schema["allOf"]:
            part = self.flat(part, depth + 1)
            props.update(part.get("properties") or {})
            required += part.get("required") or []
            for key in ("type", "items", "format"):
                if key in part and key not in merged:
                    merged[key] = part[key]
        if props:
            merged["properties"] = props
        if required:
            merged["required"] = required
        return merged


def type_of(schema) -> str:
    """The type a client reads: `type` (a list joined), else the combinator, else ''."""
    t = schema.get("type")
    if isinstance(t, list):
        return "|".join(sorted(str(x) for x in t if x != "null"))
    if isinstance(t, str):
        return t
    if "properties" in schema:
        return "object"
    return ""


def compare_types(where: str, base: str, head: str, out: list):
    if base and head and base != head:
        out.append(f"{where}: type changed from {base} to {head}")


def walk_response(doc_b: Doc, doc_h: Doc, sb, sh, where: str, out: list, depth=0, seen=None):
    """A response property the base had is gone, or its type changed. Recurse into objects and array items."""
    seen = seen if seen is not None else set()
    key = (id(sb), id(sh))
    if depth > 24 or key in seen:
        return
    seen.add(key)
    sb, sh = doc_b.flat(sb), doc_h.flat(sh)
    compare_types(where or "the body", type_of(sb), type_of(sh), out)
    if type_of(sb) == "array" and type_of(sh) == "array":
        walk_response(doc_b, doc_h, sb.get("items") or {}, sh.get("items") or {}, f"{where}[]", out, depth + 1, seen)
        return
    pb, ph = sb.get("properties") or {}, sh.get("properties") or {}
    if pb and not ph and sh.get("additionalProperties") not in (None, False):
        return  # the head documents a free-form object: nothing a client read is said to be gone
    for name, prop in pb.items():
        path = f"{where}.{name}" if where else name
        if name not in ph:
            out.append(f"{path}: response property removed")
            continue
        walk_response(doc_b, doc_h, prop, ph[name], path, out, depth + 1, seen)


def walk_request(doc_b: Doc, doc_h: Doc, sb, sh, where: str, out: list, depth=0, seen=None):
    """A request property that is new and required (or became required), or whose type changed."""
    seen = seen if seen is not None else set()
    key = (id(sb), id(sh))
    if depth > 24 or key in seen:
        return
    seen.add(key)
    sb, sh = doc_b.flat(sb), doc_h.flat(sh)
    compare_types(where or "the request body", type_of(sb), type_of(sh), out)
    if type_of(sb) == "array" and type_of(sh) == "array":
        walk_request(doc_b, doc_h, sb.get("items") or {}, sh.get("items") or {}, f"{where}[]", out, depth + 1, seen)
        return
    pb, ph = sb.get("properties") or {}, sh.get("properties") or {}
    rb, rh = set(sb.get("required") or []), set(sh.get("required") or [])
    for name in sorted(rh - rb):
        path = f"{where}.{name}" if where else name
        out.append(f"{path}: request property {'became' if name in pb else 'added as'} required")
    for name, prop in ph.items():
        if name in pb:
            walk_request(doc_b, doc_h, pb[name], prop, f"{where}.{name}" if where else name, out, depth + 1, seen)


def json_schema(doc: Doc, holder) -> dict | None:
    content = doc.resolve(holder).get("content") or {}
    for media, body in content.items():
        if media.split(";")[0].strip().endswith("json"):
            return (body or {}).get("schema") or {}
    return None


def params_of(doc: Doc, path_item: dict, op: dict) -> dict:
    params = {}
    for raw in list(path_item.get("parameters") or []) + list(op.get("parameters") or []):
        p = doc.resolve(raw)
        if p.get("name") and p.get("in"):
            params[(p["in"], p["name"])] = p
    return params


def compare(base: dict, head: dict) -> list[str]:
    db, dh = Doc(base), Doc(head)
    out: list[str] = []
    paths_b, paths_h = base.get("paths") or {}, head.get("paths") or {}
    for path, item_b in sorted(paths_b.items()):
        item_b = db.resolve(item_b)
        item_h = dh.resolve(paths_h.get(path) or {})
        for method in METHODS:
            op_b = item_b.get(method)
            if not isinstance(op_b, dict):
                continue
            op_name = f"{method.upper()} {path}"
            op_h = item_h.get(method)
            if not isinstance(op_h, dict):
                out.append(f"{op_name}: operation removed")
                continue
            # Parameters.
            pb, ph = params_of(db, item_b, op_b), params_of(dh, item_h, op_h)
            for key, p in sorted(pb.items()):
                if key not in ph:
                    out.append(f"{op_name}: {key[0]} parameter {key[1]} removed")
                    continue
                q = ph[key]
                if q.get("required") and not p.get("required"):
                    out.append(f"{op_name}: {key[0]} parameter {key[1]} became required")
                compare_types(f"{op_name}: {key[0]} parameter {key[1]}",
                              type_of(db.flat(p.get("schema") or {})), type_of(dh.flat(q.get("schema") or {})), out)
            for key, q in sorted(ph.items()):
                if key not in pb and q.get("required"):
                    out.append(f"{op_name}: required {key[0]} parameter {key[1]} added")
            # Request body.
            body_b, body_h = db.resolve(op_b.get("requestBody") or {}), dh.resolve(op_h.get("requestBody") or {})
            if body_h.get("required") and not body_b:
                out.append(f"{op_name}: required request body added")
            elif body_h.get("required") and not body_b.get("required"):
                out.append(f"{op_name}: request body became required")
            sb, sh = json_schema(db, body_b) if body_b else None, json_schema(dh, body_h) if body_h else None
            if sb is not None and sh is not None:
                found: list[str] = []
                walk_request(db, dh, sb, sh, "", found)
                out += [f"{op_name}: request {f}" for f in found]
            # Responses.
            rb, rh = op_b.get("responses") or {}, op_h.get("responses") or {}
            for status, resp_b in sorted(rb.items()):
                if status not in rh:
                    out.append(f"{op_name}: response {status} removed")
                    continue
                sb, sh = json_schema(db, resp_b), json_schema(dh, rh[status])
                if sb is None:
                    continue
                if sh is None:
                    out.append(f"{op_name}: response {status} no longer JSON")
                    continue
                found = []
                walk_response(db, dh, sb, sh, "", found)
                out += [f"{op_name}: response {status} {f}" for f in found]
    return out


def load_allowances(path: Path) -> set[tuple[str, str]]:
    allowed: set[tuple[str, str]] = set()
    if not path.exists():
        return allowed
    for n, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if not line.strip() or line.startswith("#"):
            continue
        fields = line.split("\t")
        if len(fields) != 3 or not fields[2].strip():
            raise SystemExit(f"check-openapi-breaking: could not look: {path}:{n}: want snapshot, finding and reason, tab-separated")
        allowed.add((fields[0].strip(), fields[1].strip()))
    return allowed


def at_ref(ref: str, path: str) -> dict:
    try:
        raw = subprocess.run(["git", "show", f"{ref}:{path}"], check=True, capture_output=True).stdout
    except (OSError, subprocess.CalledProcessError) as err:
        raise SystemExit(f"check-openapi-breaking: could not look: {path} at {ref}: {err}")
    return json.loads(raw)


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--base-ref")
    ap.add_argument("--base-file")
    ap.add_argument("--head-file")
    ap.add_argument("--allowances", default=".github/ci/openapi-breaking-allowances.tsv")
    ap.add_argument("snapshots", nargs="*")
    args = ap.parse_args(argv)
    pairs: list[tuple[str, dict, dict]] = []
    try:
        if args.base_file and args.head_file:
            pairs.append((args.head_file, json.loads(Path(args.base_file).read_text(encoding="utf-8")),
                          json.loads(Path(args.head_file).read_text(encoding="utf-8"))))
        elif args.base_ref and args.snapshots:
            for snap in args.snapshots:
                pairs.append((snap, at_ref(args.base_ref, snap), json.loads(Path(snap).read_text(encoding="utf-8"))))
        else:
            ap.error("give --base-ref with snapshots, or --base-file and --head-file")
    except (OSError, ValueError) as err:
        print(f"check-openapi-breaking: could not look: {err}", file=sys.stderr)
        return 2
    allowed = load_allowances(Path(args.allowances))
    breaks = 0
    for snap, base, head in pairs:
        for finding in compare(base, head):
            if (snap, finding) in allowed:
                print(f"allowed  {snap}: {finding}")
                continue
            breaks += 1
            print(f"BREAKING {snap}: {finding}")
    if breaks:
        print(f"check-openapi-breaking: {breaks} breaking change(s). Routes, fields and status codes are kept "
              "(CHANGELOG.md); a removal the release owner approved is listed in .github/ci/openapi-breaking-allowances.tsv with its reason.",
              file=sys.stderr)
        return 1
    print(f"check-openapi-breaking: no breaking change in {len(pairs)} snapshot(s)")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
