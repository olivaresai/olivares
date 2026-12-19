// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package filedrift

import (
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/redact"
)

func TestStrictObjectCoverage(t *testing.T) {
	if m, err := strictObject([]byte(`{}`)); err != nil || len(m) != 0 {
		t.Fatalf("strictObject({}) = (%v, %v), want empty map", m, err)
	}
	if m, err := strictObject([]byte("{\"a\":1}\n\t ")); err != nil || m["a"] != float64(1) {
		t.Fatalf("strictObject with trailing whitespace = (%v, %v)", m, err)
	}
	for _, tc := range []struct {
		name    string
		input   string
		wantErr string
	}{
		{"null", `null`, "want a JSON object"},
		{"array", `[1,2]`, "cannot unmarshal"},
		{"string", `"hello"`, "cannot unmarshal"},
		{"trailing token", `{"a":1} 2`, "data after the JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := strictObject([]byte(tc.input)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("strictObject(%q) = %v, want substring %q", tc.input, err, tc.wantErr)
			}
		})
	}
}

func TestTablePathsAndTitlePathCoverage(t *testing.T) {
	want := map[string]any{
		"perm": map[string]any{
			"zeta":  map[string]any{"*": "deny"},
			"alpha": map[string]any{"*": "ask"},
		},
		"scalar": "val",
	}

	got := tablePaths(want, []string{"mcp", "perm.*", "missing.*", "scalar.*"})
	expected := [][]string{
		{"mcp"},
		{"perm", "alpha"},
		{"perm", "zeta"},
	}
	if len(got) != len(expected) {
		t.Fatalf("tablePaths = %v, want %v", got, expected)
	}
	for i := range expected {
		if !slices.Equal(got[i], expected[i]) {
			t.Errorf("tablePaths[%d] = %v, want %v", i, got[i], expected[i])
		}
	}

	patterns := [][]string{{"perm", "bash"}}
	if title := titlePath([]string{"perm", "bash"}, patterns); title != "perm.bash" {
		t.Errorf("titlePath(exact table path) = %q, want perm.bash", title)
	}
	wantHashed := "perm.bash entry " + redact.Hash("rm -rf")[:12]
	if title := titlePath([]string{"perm", "bash", "rm -rf"}, patterns); title != wantHashed {
		t.Errorf("titlePath(under pattern) = %q, want %q", title, wantHashed)
	}
	if title := titlePath([]string{"other", "key"}, patterns); title != "other.key" {
		t.Errorf("titlePath(non-pattern) = %q, want other.key", title)
	}
}

func TestLookupLeavesSortedKeysAndSameCoverage(t *testing.T) {
	doc := map[string]any{
		"b": map[string]any{
			"empty": map[string]any{},
			"k":     "v",
		},
		"a": 1,
	}

	if v, ok := lookup(doc, nil); !ok || v == nil {
		t.Fatalf("lookup(nil path) = (%v, %v), want root map", v, ok)
	}
	if v, ok := lookup(doc, []string{"b", "k"}); !ok || v != "v" {
		t.Fatalf("lookup(b.k) = (%v, %v), want v", v, ok)
	}
	if _, ok := lookup(doc, []string{"a", "nested"}); ok {
		t.Fatal("lookup through scalar must return false")
	}
	if _, ok := lookup(doc, []string{"missing"}); ok {
		t.Fatal("lookup of missing key must return false")
	}

	if keys := sortedKeys(nil); len(keys) != 0 {
		t.Fatalf("sortedKeys(nil) = %v, want empty", keys)
	}
	if keys := sortedKeys(doc); !slices.Equal(keys, []string{"a", "b"}) {
		t.Fatalf("sortedKeys(doc) = %v, want [a b]", keys)
	}

	if ls := leaves(nil, map[string]any{}); len(ls) != 0 {
		t.Fatalf("leaves(empty) = %v, want empty", ls)
	}
	ls := leaves(nil, doc)
	if len(ls) != 3 {
		t.Fatalf("len(leaves) = %d, want 3: %+v", len(ls), ls)
	}
	if !slices.Equal(ls[0].path, []string{"a"}) || !slices.Equal(ls[1].path, []string{"b", "empty"}) || !slices.Equal(ls[2].path, []string{"b", "k"}) {
		t.Fatalf("unexpected leaf paths: %+v", ls)
	}

	if !same([]any{"b", "a"}, []any{"a", "b"}, true) {
		t.Error("same(reordered, asSet=true) = false, want true")
	}
	if same([]any{"b", "a"}, []any{"a", "b"}, false) {
		t.Error("same(reordered, asSet=false) = true, want false")
	}
	if same([]any{"a"}, []any{"a", "b"}, true) {
		t.Error("same(different len, asSet=true) = true, want false")
	}
	if !same("x", "x", true) || same("x", "y", true) {
		t.Error("same(scalars, asSet=true) mismatch")
	}
	enc := sortedEncoding([]any{map[string]any{"b": 2, "a": 1}, "z", 3})
	if len(enc) != 3 {
		t.Fatalf("sortedEncoding len = %d, want 3", len(enc))
	}
}

func TestTOMLAuthoredInvalidAbsentAndMistypedExactTableCoverage(t *testing.T) {
	if _, err := TOML(spec, "h", []byte("bad = = toml"), []byte("a = 1\n"), at); err == nil {
		t.Fatal("invalid authored TOML must return an error")
	}

	got, err := TOML(spec, "h", []byte("a = 1\n"), []byte("   \n\t "), at)
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Title, "is absent on the host") {
		t.Fatalf("absent observed TOML = (%v, %s)", err, titles(got))
	}

	sp := Spec{Origin: "test_managed_config", Tool: "Test", ExactTables: []string{"mcp_servers"}}
	got, err = TOML(sp, "h", []byte("[mcp_servers.a]\ncmd = \"x\"\n"), []byte("mcp_servers = \"wrong\"\n"), at)
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Title, "mcp_servers.a.cmd is NOT set") {
		t.Fatalf("mistyped exact table = (%v, %s)", err, titles(got))
	}
}
