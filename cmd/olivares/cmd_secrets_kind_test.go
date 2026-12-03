// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// `olivares secrets ls` says each secret's kind: in words in the table, and as the API's
// own value with -o json. The deployment's store holds only secrets that agents use, a
// name that begins with vault/ included, and the list never carries a value.
func TestSecretsListSaysEachSecretsKind(t *testing.T) {
	dir := initialisedDataDir(t)
	const name, value = "vault/token", "s3cr3t-kind-fixture-value"
	if out, err := runSecrets(t, "put", "--data-dir", dir, "--name", name, "--value", value,
		"--actor", "ops@example.com", "--reason", "kind fixture"); err != nil {
		t.Fatalf("secrets put: %v\n%s", err, out)
	}

	text, err := runSecrets(t, "ls", "--data-dir", dir)
	if err != nil {
		t.Fatalf("secrets ls: %v\n%s", err, text)
	}
	header, rows, _ := strings.Cut(text, "\n")
	if !strings.Contains(strings.ToLower(header), "kind") {
		t.Errorf("secrets ls header = %q, want a kind column", header)
	}
	if !strings.Contains(rows, name) || !strings.Contains(rows, "Agents use it; nobody reads it") {
		t.Errorf("secrets ls rows = %q, want %s as a secret that agents use", rows, name)
	}

	jsonOut, err := runSecrets(t, "ls", "--data-dir", dir, "--format", "json")
	if err != nil {
		t.Fatalf("secrets ls json: %v\n%s", err, jsonOut)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &items); err != nil || len(items) != 1 {
		t.Fatalf("secrets ls JSON = %s (%v), want the one secret", jsonOut, err)
	}
	if items[0]["name"] != name || items[0]["kind"] != "agents_use" {
		t.Errorf("secrets ls JSON = %v, want %s with kind agents_use", items[0], name)
	}
	// The fields the list had are still there.
	for _, field := range []string{"hint", "description", "updated_at"} {
		if _, ok := items[0][field]; !ok {
			t.Errorf("secrets ls JSON lost %q: %v", field, items[0])
		}
	}
	if strings.Contains(text+jsonOut, value) {
		t.Error("secrets ls carries the value")
	}
}
