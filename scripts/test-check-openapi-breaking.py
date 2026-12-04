#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
"""Self-test of check-openapi-breaking.py: each case is a pair of documents, red on a break, green on an addition."""
from __future__ import annotations

import copy
import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
SCRIPT = HERE / "check-openapi-breaking.py"
spec = importlib.util.spec_from_file_location("check_openapi_breaking", SCRIPT)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

BASE = {
    "openapi": "3.1.0",
    "paths": {
        "/v1/things/{id}": {
            "parameters": [{"name": "id", "in": "path", "required": True, "schema": {"type": "string"}}],
            "get": {
                "parameters": [{"name": "limit", "in": "query", "schema": {"type": "integer"}}],
                "responses": {
                    "200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Thing"}}}},
                    "404": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Error"}}}},
                },
            },
            "put": {
                "requestBody": {"required": True, "content": {"application/json": {"schema": {
                    "type": "object", "required": ["name"],
                    "properties": {"name": {"type": "string"}, "note": {"type": "string"}}}}}},
                "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Thing"}}}}},
            },
        },
    },
    "components": {"schemas": {
        "Thing": {"type": "object", "properties": {
            "id": {"type": "string"}, "size": {"type": "integer"},
            "tags": {"type": "array", "items": {"type": "object", "properties": {"key": {"type": "string"}}}}}},
        "Error": {"type": "object", "properties": {"error": {"type": "object", "properties": {"code": {"type": "string"}}}}},
    }},
}


def changed(edit) -> dict:
    head = copy.deepcopy(BASE)
    edit(head)
    return head


def thing(d):
    return d["components"]["schemas"]["Thing"]["properties"]


class Breaking(unittest.TestCase):
    def assertBreaks(self, head, *fragments):
        found = mod.compare(BASE, head)
        self.assertTrue(found, "a break went unseen")
        for fragment in fragments:
            self.assertTrue(any(fragment in f for f in found), f"{fragment!r} not in {found}")

    def test_unchanged_is_green(self):
        self.assertEqual(mod.compare(BASE, copy.deepcopy(BASE)), [])

    def test_removed_response_field(self):
        self.assertBreaks(changed(lambda d: thing(d).pop("size")), "GET /v1/things/{id}: response 200 size: response property removed")

    def test_removed_nested_response_field(self):
        self.assertBreaks(changed(lambda d: thing(d)["tags"]["items"]["properties"].pop("key")), "response 200 tags[].key: response property removed")

    def test_changed_type_of_a_field(self):
        self.assertBreaks(changed(lambda d: thing(d)["size"].update(type="string")), "response 200 size: type changed from integer to string")

    def test_changed_type_of_a_parameter(self):
        def edit(d):
            d["paths"]["/v1/things/{id}"]["get"]["parameters"][0]["schema"]["type"] = "string"
        self.assertBreaks(changed(edit), "query parameter limit: type changed from integer to string")

    def test_new_required_request_parameter(self):
        def edit(d):
            d["paths"]["/v1/things/{id}"]["get"]["parameters"].append(
                {"name": "scope", "in": "query", "required": True, "schema": {"type": "string"}})
        self.assertBreaks(changed(edit), "required query parameter scope added")

    def test_parameter_became_required(self):
        def edit(d):
            d["paths"]["/v1/things/{id}"]["get"]["parameters"][0]["required"] = True
        self.assertBreaks(changed(edit), "query parameter limit became required")

    def test_new_required_request_field(self):
        def edit(d):
            schema = d["paths"]["/v1/things/{id}"]["put"]["requestBody"]["content"]["application/json"]["schema"]
            schema["properties"]["owner"] = {"type": "string"}
            schema["required"].append("owner")
        self.assertBreaks(changed(edit), "PUT /v1/things/{id}: request owner: request property added as required")

    def test_removed_operation_and_status(self):
        self.assertBreaks(changed(lambda d: d["paths"]["/v1/things/{id}"].pop("put")), "PUT /v1/things/{id}: operation removed")
        self.assertBreaks(changed(lambda d: d["paths"]["/v1/things/{id}"]["get"]["responses"].pop("404")), "response 404 removed")

    def test_additive_optional_field_is_green(self):
        def edit(d):
            thing(d)["colour"] = {"type": "string"}
            schema = d["paths"]["/v1/things/{id}"]["put"]["requestBody"]["content"]["application/json"]["schema"]
            schema["properties"]["colour"] = {"type": "string"}
            d["paths"]["/v1/things/{id}"]["get"]["parameters"].append({"name": "q", "in": "query", "schema": {"type": "string"}})
            d["paths"]["/v1/things/{id}"]["get"]["responses"]["409"] = {"description": "conflict"}
            d["paths"]["/v1/new"] = {"get": {"responses": {"200": {"description": "ok"}}}}
        self.assertEqual(mod.compare(BASE, changed(edit)), [])


class Command(unittest.TestCase):
    def run_cli(self, head, allowances=None):
        with tempfile.TemporaryDirectory() as tmp:
            b, h, a = Path(tmp, "base.json"), Path(tmp, "head.json"), Path(tmp, "allow.tsv")
            b.write_text(json.dumps(BASE)); h.write_text(json.dumps(head)); a.write_text(allowances or "")
            return subprocess.run([sys.executable, "-I", str(SCRIPT), "--base-file", str(b), "--head-file", str(h),
                                   "--allowances", str(a)], capture_output=True, text=True), str(h)

    def test_exit_codes(self):
        res, _ = self.run_cli(copy.deepcopy(BASE))
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        res, _ = self.run_cli(changed(lambda d: thing(d).pop("size")))
        self.assertEqual(res.returncode, 1, res.stdout + res.stderr)
        self.assertIn("BREAKING", res.stdout)

    def test_an_allowance_needs_its_reason(self):
        head = changed(lambda d: thing(d).pop("size"))
        finding = "GET /v1/things/{id}: response 200 size: response property removed"
        res, _ = self.run_cli(head, allowances=f"head.json\t{finding}\n")
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("could not look", res.stderr + res.stdout)


if __name__ == "__main__":
    unittest.main()
