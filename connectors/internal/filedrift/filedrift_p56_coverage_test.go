// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package filedrift

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestStrictObjectValidationP56(t *testing.T) {
	m, err := strictObject([]byte(`{"a":1,"b":{"c":"x"}}`))
	if err != nil || len(m) != 2 {
		t.Fatalf("strictObject(valid) = (%v, %v)", m, err)
	}
	if _, err := strictObject([]byte(`null`)); err == nil || !strings.Contains(err.Error(), "want a JSON object") {
		t.Fatalf("strictObject(null) err = %v", err)
	}
	if _, err := strictObject([]byte(`[1,2,3]`)); err == nil {
		t.Fatal("strictObject(array) succeeded, want error")
	}
	if _, err := strictObject([]byte(`{"a":1} {"b":2}`)); err == nil || !strings.Contains(err.Error(), "data after the JSON object") {
		t.Fatalf("strictObject(trailing) err = %v", err)
	}
	if _, err := strictObject([]byte(`{"a":`)); err == nil {
		t.Fatal("strictObject(malformed) succeeded, want error")
	}
}

func TestTablePathsWildcardAndTitlePathHashingP56(t *testing.T) {
	want := map[string]any{
		"permission": map[string]any{
			"bash": map[string]any{"ls": "allow"},
			"edit": map[string]any{"*.go": "allow"},
		},
		"scalar": "not-a-map",
	}

	paths := tablePaths(want, []string{"mcp", "permission.*", "missing.*", "scalar.*"})
	expected := [][]string{
		{"mcp"},
		{"permission", "bash"},
		{"permission", "edit"},
	}
	if !reflect.DeepEqual(paths, expected) {
		t.Fatalf("tablePaths = %#v, want %#v", paths, expected)
	}

	patterns := [][]string{{"permission", "bash"}}
	redacted := titlePath([]string{"permission", "bash", "curl https://secret.example/token"}, patterns)
	if strings.Contains(redacted, "secret") || !strings.HasPrefix(redacted, "permission.bash entry ") {
		t.Fatalf("titlePath(pattern) = %q, want hashed entry", redacted)
	}
	suffix := strings.TrimPrefix(redacted, "permission.bash entry ")
	if len(suffix) != 12 {
		t.Fatalf("titlePath hash length = %d, want 12 (%q)", len(suffix), redacted)
	}

	plain := titlePath([]string{"permission", "edit", "mode"}, patterns)
	if plain != "permission.edit.mode" {
		t.Fatalf("titlePath(non-pattern) = %q, want permission.edit.mode", plain)
	}
}

func TestLookupLeavesAndSameSetArrayOrderP56(t *testing.T) {
	doc := map[string]any{
		"z":      "last",
		"empty":  map[string]any{},
		"nested": map[string]any{"b": 2, "a": 1},
	}

	if v, ok := lookup(doc, []string{"nested", "a"}); !ok || v != 1 {
		t.Fatalf("lookup(nested.a) = (%v, %v)", v, ok)
	}
	if _, ok := lookup(doc, []string{"z", "deeper"}); ok {
		t.Fatal("lookup through scalar succeeded, want false")
	}
	if _, ok := lookup(doc, []string{"nested", "missing"}); ok {
		t.Fatal("lookup of missing key succeeded, want false")
	}

	gotLeaves := leaves(nil, doc)
	wantPaths := [][]string{
		{"empty"},
		{"nested", "a"},
		{"nested", "b"},
		{"z"},
	}
	if len(gotLeaves) != len(wantPaths) {
		t.Fatalf("leaves count = %d, want %d", len(gotLeaves), len(wantPaths))
	}
	for i, wp := range wantPaths {
		if !reflect.DeepEqual(gotLeaves[i].path, wp) {
			t.Fatalf("leaf[%d].path = %v, want %v", i, gotLeaves[i].path, wp)
		}
	}

	a := []any{"b", map[string]any{"k": 1}, "a"}
	b := []any{"a", "b", map[string]any{"k": 1}}
	if same(a, b, false) {
		t.Fatal("ordered same() returned true for differently ordered slices")
	}
	if !same(a, b, true) {
		t.Fatal("set same() returned false for reordered slices with equal elements")
	}
	if same([]any{"a"}, "a", true) {
		t.Fatal("same() matched slice with scalar")
	}
}

func TestJSONWithCommentsAndEmptyTablesP56(t *testing.T) {
	ts := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	authored := `{"mcp":{},"mode":"strict"}`
	observedJSONC := "{\n  // host added an mcp entry\n  \"mcp\": {\"local\": {\"cmd\": \"run\"},},\n  \"mode\": \"strict\",\n}"

	// Not in ExactTables: host entries under published empty table are allowed.
	spOpen := Spec{Origin: "managed_cfg", Tool: "ToolP56"}
	findings, err := JSON(spOpen, "host-p56", []byte(authored), []byte(observedJSONC), ts)
	if err != nil {
		t.Fatalf("JSON(open): %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("JSON(open) findings = %d, want 0", len(findings))
	}

	// In ExactTables: host entry under published empty table is drift.
	spClosed := Spec{Origin: "managed_cfg", Tool: "ToolP56", ExactTables: []string{"mcp"}}
	findings, err = JSON(spClosed, "host-p56", []byte(authored), []byte(observedJSONC), ts)
	if err != nil {
		t.Fatalf("JSON(closed): %v", err)
	}
	if len(findings) != 1 || findings[0].Severity != model.SeverityHigh || !strings.Contains(findings[0].Title, "not in the published policy") {
		t.Fatalf("JSON(closed) findings = %+v", findings)
	}

	// Blank observed file reports absent config.
	findings, err = JSON(spOpen, "host-p56", []byte(authored), []byte(" \t\n "), ts)
	if err != nil {
		t.Fatalf("JSON(blank): %v", err)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].Title, "absent on the host") {
		t.Fatalf("JSON(blank) findings = %+v", findings)
	}
}

func TestTOMLInvalidAuthoredAndMistypedExactTableP56(t *testing.T) {
	ts := time.Date(2026, 7, 1, 9, 30, 0, 0, time.UTC)
	sp := Spec{Origin: "toml_cfg", Tool: "TomlToolP56", ExactTables: []string{"mcp"}}

	if _, err := TOML(sp, "host-1", []byte("broken = [1, 2"), []byte(""), ts); err == nil || !strings.Contains(err.Error(), "authored document is invalid") {
		t.Fatalf("TOML(invalid authored) err = %v", err)
	}

	authored := "[mcp]\n[mcp.srv]\nurl = \"https://mcp.example\"\n"
	findings, err := TOML(sp, "host-1", []byte(authored), []byte("mcp = [unclosed"), ts)
	if err != nil {
		t.Fatalf("TOML(invalid observed): %v", err)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].Title, "present but invalid") {
		t.Fatalf("TOML(invalid observed) findings = %+v", findings)
	}

	// Mistyped exact table on host (scalar instead of table) is caught by leaf check without panicking.
	findings, err = TOML(sp, "host-1", []byte(authored), []byte("mcp = \"disabled\"\n"), ts)
	if err != nil {
		t.Fatalf("TOML(mistyped exact table): %v", err)
	}
	if len(findings) != 1 || !strings.Contains(findings[0].Title, "mcp.srv.url is NOT set") {
		t.Fatalf("TOML(mistyped exact table) findings = %+v", findings)
	}
}
