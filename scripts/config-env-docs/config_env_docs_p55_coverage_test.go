// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistryParsingAndClassificationP55(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	regFile := filepath.Join(dir, "config_registry.go")
	valid := `package main

var exactConfigEnvKeys = []string{"OLIVARES_PORT", "OLIVARES_ADDR"}
var prefixConfigEnvKeys = []string{"OLIVARES_PROVIDER_", "OLIVARES_EMBEDDINGS_KEY"}
var testOnlyConfigEnvKeys = []string{"OLIVARES_FAKE_KEY"}
var testOnlyConfigEnvPrefixes = []string{"OLIVARES_TEST_"}
`
	if err := os.WriteFile(regFile, []byte(valid), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := parseRegistry(regFile)
	if err != nil {
		t.Fatalf("parseRegistry: %v", err)
	}
	if !reg.registered("OLIVARES_PORT") || !reg.registered("OLIVARES_PROVIDER_FOO") || reg.registered("OLIVARES_UNKNOWN") {
		t.Error("registered classification mismatch")
	}
	if !reg.isTestOnly("OLIVARES_FAKE_KEY") || !reg.isTestOnly("OLIVARES_TEST_X") || reg.isTestOnly("OLIVARES_PORT") {
		t.Error("isTestOnly classification mismatch")
	}
	if !reg.isFamily("OLIVARES_PROVIDER_") || !reg.isFamily("OLIVARES_EMBEDDINGS") || reg.isFamily("OLIVARES_PORT") {
		t.Error("isFamily classification mismatch")
	}

	// Missing one of the four required slices must fail closed.
	incomplete := filepath.Join(dir, "incomplete.go")
	if err := os.WriteFile(incomplete, []byte(`package main
var exactConfigEnvKeys = []string{"OLIVARES_PORT"}
var prefixConfigEnvKeys = []string{"OLIVARES_P_"}
var testOnlyConfigEnvKeys = []string{"OLIVARES_T"}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := parseRegistry(incomplete); err == nil {
		t.Error("expected error when testOnlyConfigEnvPrefixes is missing")
	}
}

func TestCatalogReadValidateAndWriteRoundTripP55(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	catPath := filepath.Join(dir, "catalog.tsv")
	orig := map[string]catalogRow{
		"OLIVARES_ADDR": {Name: "OLIVARES_ADDR", Required: false, Default: "127.0.0.1:8080", Summary: "Listen address for the HTTP server."},
		"OLIVARES_KEY":  {Name: "OLIVARES_KEY", Required: true, Default: "", Summary: "Master key used to seal stored records."},
	}
	if err := writeCatalog(catPath, orig); err != nil {
		t.Fatalf("writeCatalog: %v", err)
	}
	got, err := readCatalog(catPath)
	if err != nil {
		t.Fatalf("readCatalog: %v", err)
	}
	if len(got) != 2 || !got["OLIVARES_KEY"].Required || got["OLIVARES_ADDR"].Default != "127.0.0.1:8080" {
		t.Fatalf("round-trip mismatch: %+v", got)
	}

	// Invalid TSV shapes.
	for i, bad := range []string{
		"# only comments\n",
		"OLIVARES_A\tno\tbad\n",
		"OLIVARES_A\tmaybe\t\tSummary.\n",
		"OLIVARES_A\tno\t\tOne.\nOLIVARES_A\tno\t\tTwo.\n",
	} {
		p := filepath.Join(dir, "bad_"+string(rune('a'+i))+".tsv")
		if err := os.WriteFile(p, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readCatalog(p); err == nil {
			t.Errorf("bad catalog %d: expected error", i)
		}
	}

	// validateCatalog catches empty, TODO, forbidden word, and pipe.
	absWord := "impos" + "sible"
	findings := validateCatalog(map[string]catalogRow{
		"OLIVARES_1": {Name: "OLIVARES_1", Summary: "   "},
		"OLIVARES_2": {Name: "OLIVARES_2", Summary: catalogTODO},
		"OLIVARES_3": {Name: "OLIVARES_3", Summary: "Makes failure " + absWord + "."},
		"OLIVARES_4": {Name: "OLIVARES_4", Summary: "Accepts a | b."},
	})
	if len(findings) != 4 {
		t.Fatalf("validateCatalog findings = %d, want 4: %v", len(findings), findings)
	}
}

func TestRegionReadReplaceAndFirstDiffP55(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	enPage := filepath.Join(root, filepath.FromSlash(pagePath))
	esPage := filepath.Join(root, "docs-site", "src", "content", "docs", "es", "reference", "configuration.md")
	for _, p := range []string{enPage, esPage} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		content := "# Config\n" + beginMarker + "\nold\n" + endMarker + "\nfooter\n"
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	paths, err := configurationPagePaths(root)
	if err != nil {
		t.Fatalf("configurationPagePaths: %v", err)
	}
	if len(paths) != 2 || paths[0] != pagePath || paths[1] != "docs-site/src/content/docs/es/reference/configuration.md" {
		t.Fatalf("unexpected page paths: %v", paths)
	}

	whole, region, err := readRegion(enPage, pagePath)
	if err != nil {
		t.Fatalf("readRegion: %v", err)
	}
	if region != "\nold\n" {
		t.Errorf("region = %q, want %q", region, "\nold\n")
	}
	replaced, err := replaceRegion(whole, "\nnew\n")
	if err != nil {
		t.Fatalf("replaceRegion: %v", err)
	}
	if !strings.Contains(replaced, beginMarker+"\nnew\n"+endMarker) {
		t.Errorf("replaced mismatch: %q", replaced)
	}

	// Reversed and duplicated markers must fail.
	badRev := filepath.Join(root, "rev.md")
	if err := os.WriteFile(badRev, []byte(endMarker+beginMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readRegion(badRev, "rev.md"); err == nil {
		t.Error("expected error for reversed markers")
	}
	if _, err := replaceRegion("no markers", "x"); err == nil {
		t.Error("expected replaceRegion error when markers missing")
	}

	if d := firstDiff("a\nb\n", "a\nc\n"); !strings.Contains(d, "line 2") {
		t.Errorf("firstDiff = %q", d)
	}
	if firstDiff("same", "same") != "" {
		t.Error("expected empty firstDiff for identical strings")
	}
	if trim("") != "(end of region)" || !strings.HasSuffix(trim(strings.Repeat("x", 200)), "…") {
		t.Error("trim mismatch")
	}
}

func TestRenderRegionAndRenderHelpP55(t *testing.T) {
	t.Parallel()

	vars := []*variable{
		{Name: "OLIVARES_ADDR", Components: map[string]bool{"cmd/olivares": true}, Registered: true},
		{Name: "OLIVARES_EXTRA", Components: map[string]bool{"core/api": true}, Registered: false},
		{Name: "OLIVARES_PROVIDER_", Components: map[string]bool{"core/llm": true}, Family: true, Registered: true},
	}
	cat := map[string]catalogRow{
		"OLIVARES_ADDR":      {Name: "OLIVARES_ADDR", Required: true, Default: ":8080", Summary: "Listen address."},
		"OLIVARES_EXTRA":     {Name: "OLIVARES_EXTRA", Required: false, Default: "", Summary: "Extra setting."},
		"OLIVARES_PROVIDER_": {Name: "OLIVARES_PROVIDER_", Required: false, Default: "", Summary: "Per-provider settings."},
	}

	nVars, nFams := splitCounts(vars)
	if nVars != 2 || nFams != 1 {
		t.Fatalf("splitCounts = (%d, %d), want (2, 1)", nVars, nFams)
	}

	body := regionBody(vars, cat)
	if !strings.Contains(body, "| `OLIVARES_ADDR` | Yes | `:8080` | Listen address. |") {
		t.Errorf("missing OLIVARES_ADDR row in:\n%s", body)
	}
	if !strings.Contains(body, "| `OLIVARES_EXTRA` | No | none | Extra setting. |") {
		t.Errorf("missing OLIVARES_EXTRA row in:\n%s", body)
	}
	if !strings.Contains(body, "### Variable families") || !strings.Contains(body, "`OLIVARES_PROVIDER_`") {
		t.Errorf("missing Variable families section in:\n%s", body)
	}

	help := renderHelp(vars, cat)
	if !strings.Contains(help, "OLIVARES_ADDR") || !strings.Contains(help, "OLIVARES_PROVIDER_*") {
		t.Errorf("renderHelp missing registered entries:\n%s", help)
	}
	if strings.Contains(help, "OLIVARES_EXTRA") {
		t.Errorf("renderHelp should omit unregistered OLIVARES_EXTRA:\n%s", help)
	}
}

func TestEnumerateExclusionsAndDiagnosticsP55(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("core/api/sub/server.go", `package sub
// Comment mentioning OLIVARES_COMMENT_ONLY must be ignored.
const (
	a = "OLIVARES_PORT"
	b = "OLIVARES_UNREG"
	c = "OLIVARES_TEST_ONLY"
)
`)
	write("core/api/sub/server_test.go", `package sub
const t = "OLIVARES_IN_TEST_FILE"
`)
	write("scripts/gate.go", `package main
const g = "OLIVARES_GATE_ONLY"
`)

	reg := &registry{
		exact:           []string{"OLIVARES_PORT"},
		prefixes:        []string{"OLIVARES_P_"},
		testOnlyKeys:    []string{"OLIVARES_TEST_ONLY"},
		testOnlyPrefixe: []string{"OLIVARES_E2E_"},
	}
	inv, err := enumerate(root, reg)
	if err != nil {
		t.Fatalf("enumerate: %v", err)
	}
	if inv.filesScanned != 1 {
		t.Errorf("filesScanned = %d, want 1", inv.filesScanned)
	}
	if inv.byName["OLIVARES_COMMENT_ONLY"] != nil || inv.byName["OLIVARES_IN_TEST_FILE"] != nil || inv.byName["OLIVARES_GATE_ONLY"] != nil {
		t.Errorf("unexpected keys in inventory: %v", inv.names())
	}
	if got := componentOf("core/api/sub/server.go"); got != "core/api" {
		t.Errorf("componentOf = %q, want core/api", got)
	}
	if exclusionFor("scripts/gate.go") == "" || exclusionFor(filepath.ToSlash(filepath.Join("ee", "reader.go"))) == "" || exclusionFor("core/api/server.go") != "" {
		t.Error("exclusionFor mismatch")
	}

	doc := documentedRoster(inv)
	if len(doc) != 2 {
		t.Fatalf("documentedRoster len = %d, want 2", len(doc))
	}

	var exclBuf, unregBuf bytes.Buffer
	reportExclusions(inv, &exclBuf)
	if !strings.Contains(exclBuf.String(), "OLIVARES_GATE_ONLY") {
		t.Errorf("reportExclusions missed OLIVARES_GATE_ONLY: %q", exclBuf.String())
	}
	reportUnregistered(inv, &unregBuf)
	if !strings.Contains(unregBuf.String(), "OLIVARES_UNREG") || strings.Contains(unregBuf.String(), "OLIVARES_PORT") {
		t.Errorf("reportUnregistered mismatch: %q", unregBuf.String())
	}
}
