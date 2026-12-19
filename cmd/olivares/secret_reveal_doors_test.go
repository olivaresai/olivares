// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/api"
)

// A secret that agents use is one nobody reads. The API's own doors are walked in core/api
// (TestNoRevealDoorOpensASecretThatAgentsUse there), which derives them from the registered
// routes whose handlers open a stored value, and every function of the product that opens
// one is in one list (TestAStoredValueIsOpenedOnlyInTheListedPlaces). This is the rest of
// what a person holds: the CLI, the generated SDKs and the published API documents.
//
// The CLI reads a value back through `olivares vault` alone, and that command can only
// name the caller's own vault: asked for a secret that agents use, by any of the commands
// that print a value, it finds no such item and prints nothing of it. As a second line,
// the SDKs and the published documents carry one operation that says reveal; that is a
// check of names, and the doors themselves are the derived ones.
func TestNoRevealDoorOpensASecretThatAgentsUse(t *testing.T) {
	creds, userID, store := vaultCLISession(t)
	entitled(t)
	const canary = "agent-cli-fixture-value-0123456789"
	names := []string{"env/facturas", "mcp/github", "credential/prod-db"}
	for _, name := range names {
		store(name, canary)
	}
	store("vault/"+userID+"/bank", vaultCLIItem)
	run := func(args ...string) (string, string, error) {
		t.Helper()
		return execSessionCLI(t, nil, append(slices.Clone(args), creds...)...)
	}

	for _, verb := range []string{"get", "totp"} {
		for _, name := range names {
			out, errb, err := run("vault", verb, name)
			if exitcode.From(err) != exitcode.NotFound {
				t.Errorf("vault %s %s: err=%v, want exit %d (no such item in the caller's vault)", verb, name, err, exitcode.NotFound)
			}
			if said := out + errb; strings.Contains(said, canary) || (err != nil && strings.Contains(err.Error(), canary)) {
				t.Errorf("vault %s %s printed the value", verb, name)
			}
		}
	}
	// The commands that print many items print the vault's and none of the others.
	for _, args := range [][]string{{"vault", "ls", "-o", "json"}, {"vault", "export", "--file", "-"}} {
		out, errb, err := run(args...)
		if err != nil || !strings.Contains(out, "bank") {
			t.Fatalf("%v: err=%v out=%q stderr=%q, want the caller's own item", args, err, out, errb)
		}
		for _, name := range names {
			if said := out + errb; strings.Contains(said, canary) || strings.Contains(said, name) {
				t.Errorf("%v printed %s or its value", args, name)
			}
		}
	}

	// Every SDK operation whose name says reveal is the one route.
	const door = "postv1consolesecretsreveal"
	named := regexp.MustCompile(`(?i)\b(\w*reveal\w*)\(`)
	for _, sdk := range []string{
		"../../clients/go/operations.gen.go",
		"../../clients/python/src/olivares_client/_operations.py",
		"../../clients/typescript/src/operations.gen.ts",
		"../../clients/java/src/main/java/ai/olivares/client/Client.java",
	} {
		source, err := os.ReadFile(sdk)
		if err != nil {
			t.Fatal(err)
		}
		operations := map[string]bool{}
		for _, match := range named.FindAllStringSubmatch(string(source), -1) {
			operations[strings.ToLower(strings.ReplaceAll(match[1], "_", ""))] = true
		}
		if len(operations) != 1 || !operations[door] {
			t.Errorf("%s has the reveal operations %v, want only the one for POST /v1/console/secrets/reveal: "+
				"a new one must refuse a secret that agents use, as core/api's walk asks of every route that opens a value", sdk, operations)
		}
	}

	// The two published documents, the core's routes and the modules', say the same.
	modules, err := moduleOpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	var reveals []string
	for _, doc := range []map[string]any{api.OpenAPIDocument(), modules} {
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		var published struct {
			Paths map[string]map[string]json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(raw, &published); err != nil {
			t.Fatal(err)
		}
		for path, item := range published.Paths {
			for method, body := range item {
				var operation struct {
					ID string `json:"operationId"`
				}
				// A path item also holds its shared "parameters", which is not an operation.
				if json.Unmarshal(body, &operation) != nil {
					continue
				}
				if door := strings.ToUpper(method) + " " + path; strings.Contains(strings.ToLower(path+" "+operation.ID), "reveal") && !slices.Contains(reveals, door) {
					reveals = append(reveals, door)
				}
			}
		}
	}
	if len(reveals) != 1 || reveals[0] != "POST /v1/console/secrets/reveal" {
		t.Errorf("the published routes that reveal are %v, want only POST /v1/console/secrets/reveal", reveals)
	}
}
