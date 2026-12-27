// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadLocaleRosterValidationP55(t *testing.T) {
	t.Parallel()

	if got := localeCLIPageRel("es"); got != "docs-site/src/content/docs/es/reference/cli.md" {
		t.Errorf("localeCLIPageRel = %q", got)
	}
	rels := allCLIPageRels([]string{"es", "fr"})
	if len(rels) != 3 || rels[0] != pageRel || rels[2] != localeCLIPageRel("fr") {
		t.Errorf("allCLIPageRels = %v", rels)
	}
	if !validLocaleSegment("pt-BR") || validLocaleSegment("..") || validLocaleSegment("a/b") {
		t.Error("validLocaleSegment mismatch")
	}

	if _, err := loadLocaleRoster(""); err == nil {
		t.Error("expected error for empty path")
	}
	if _, err := loadLocaleRoster(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("expected error for missing file")
	}

	writeRoster := func(name, body string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	badPayloads := []string{
		"",
		"{bad",
		`{"schema":"wrong/1","published":["es"]}`,
		`{"schema":"` + localeRosterSchema + `","published":[]}`,
		`{"schema":"` + localeRosterSchema + `","published":["en"]}`,
		`{"schema":"` + localeRosterSchema + `","published":["root"]}`,
		`{"schema":"` + localeRosterSchema + `","published":["es","es"]}`,
		`{"schema":"` + localeRosterSchema + `","published":["2026-06"],"archived":["2026-06"]}`,
		`{"schema":"` + localeRosterSchema + `","published":["es"],"archived":["2026-06","2026-06"]}`,
		`{"schema":"` + localeRosterSchema + `","published":["../etc"]}`,
	}
	for i, body := range badPayloads {
		if _, err := loadLocaleRoster(writeRoster(fmt.Sprintf("bad%d.json", i), body)); err == nil {
			t.Errorf("payload %d (%q): expected error", i, body)
		}
	}

	good := writeRoster("good.json", `{"schema":"`+localeRosterSchema+`","published":["es","fr"],"archived":["2026-06"]}`)
	r, err := loadLocaleRoster(good)
	if err != nil {
		t.Fatalf("valid roster failed: %v", err)
	}
	if len(r.Published) != 2 || len(r.Archived) != 1 {
		t.Errorf("unexpected roster: %+v", r)
	}
}

func TestLoadDumpValidationP55(t *testing.T) {
	t.Parallel()

	if _, err := loadDump(""); err == nil {
		t.Error("expected error for empty dump path")
	}
	if _, err := loadDump(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Error("expected error for missing dump")
	}

	writeDump := func(d cliDump) string {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(t.TempDir(), "dump.json")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	cmds := make([]dumpCommand, 0, populationFloor)
	for i := 0; i < populationFloor; i++ {
		name := fmt.Sprintf("cmd%04d", i)
		cmds = append(cmds, dumpCommand{
			Path:   "olivares " + name,
			Name:   name,
			Parent: "olivares",
			Use:    name,
			Short:  "Summary",
		})
	}

	// Below populationFloor.
	if _, err := loadDump(writeDump(cliDump{Schema: dumpSchema, Root: "olivares", Commands: cmds[:10]})); err == nil {
		t.Error("expected error below populationFloor")
	}
	// Wrong schema.
	if _, err := loadDump(writeDump(cliDump{Schema: "wrong/1", Root: "olivares", Commands: cmds})); err == nil {
		t.Error("expected error for wrong schema")
	}
	// Missing root.
	if _, err := loadDump(writeDump(cliDump{Schema: dumpSchema, Root: "", Commands: cmds})); err == nil {
		t.Error("expected error for empty root")
	}
	// Unsorted commands.
	unsorted := append([]dumpCommand(nil), cmds...)
	unsorted[0], unsorted[1] = unsorted[1], unsorted[0]
	if _, err := loadDump(writeDump(cliDump{Schema: dumpSchema, Root: "olivares", Commands: unsorted})); err == nil {
		t.Error("expected error for unsorted commands")
	}

	// Valid dump.
	got, err := loadDump(writeDump(cliDump{Schema: dumpSchema, Root: "olivares", Commands: cmds}))
	if err != nil {
		t.Fatalf("valid dump failed: %v", err)
	}
	if len(got.Commands) != populationFloor {
		t.Errorf("got %d commands, want %d", len(got.Commands), populationFloor)
	}
}

func TestLoadExitCodesAndHelpCrossCheckP55(t *testing.T) {
	t.Parallel()

	writeFile := func(body string) string {
		p := filepath.Join(t.TempDir(), "exitcode.go")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	valid := writeFile(`package exitcode

const (
	// Usage — invalid arguments.
	Usage = 2
	// OK — command succeeded.
	OK = 0
)
`)
	codes, err := loadExitCodes(valid)
	if err != nil {
		t.Fatalf("loadExitCodes: %v", err)
	}
	if len(codes) != 2 || codes[0].Value != 0 || codes[0].Meaning != "command succeeded." || codes[1].Value != 2 {
		t.Fatalf("unexpected codes: %+v", codes)
	}

	// Duplicate value must fail.
	dup := writeFile("package exitcode\nconst (\n// A — one\nA = 1\n// B — two\nB = 1\n)\n")
	if _, err := loadExitCodes(dup); err == nil {
		t.Error("expected error for duplicate exit code value")
	}
	// Missing doc comment must fail.
	noDoc := writeFile("package exitcode\nconst (\nOK = 0\n)\n")
	if _, err := loadExitCodes(noDoc); err == nil {
		t.Error("expected error for missing doc comment")
	}

	listed, err := exitCodesInHelp("Header\nExit codes:\n  0  success\n     wrapped continuation\n  2  usage error\n")
	if err != nil {
		t.Fatalf("exitCodesInHelp: %v", err)
	}
	if !listed[0] || !listed[2] || len(listed) != 2 {
		t.Errorf("unexpected listed codes: %v", listed)
	}
	if _, err := exitCodesInHelp("No exit block here\n"); err == nil {
		t.Error("expected error when Exit codes block is absent")
	}
	if _, err := exitCodesInHelp("Exit codes:\n  no digits here\n"); err == nil {
		t.Error("expected error when Exit codes block has no codes")
	}
}

func TestInspectProseClockDefaultAndMarkdownHelpersP55(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 8, 16, 12, 0, 0, 0, time.UTC)
	if got := clockDerivedDefault("bundle-20260816.tar.gz", now); got != "20260816" {
		t.Errorf("clockDerivedDefault YYYYMMDD = %q", got)
	}
	if got := clockDerivedDefault("log-2026-08-16.txt", now); got != "2026-08-16" {
		t.Errorf("clockDerivedDefault dashed = %q", got)
	}
	if got := clockDerivedDefault("static-default", now); got != "" {
		t.Errorf("clockDerivedDefault static = %q, want empty", got)
	}

	// Construct banned prose and internal ref strings dynamically.
	absWord := "impos" + "sible"
	if hits := checkProse("olivares serve", "summary", "This is "+absWord); len(hits) == 0 {
		t.Error("expected bannedProse hit")
	}
	refWord := "des" + "ign/arch.md"
	if hits := checkProse("olivares serve", "--flag", "See "+refWord); len(hits) == 0 {
		t.Error("expected internalRefs hit")
	}
	if hits := checkProse("olivares serve", "summary", "Revokes its sessions/tokens."); len(hits) != 0 {
		t.Errorf("unexpected hit for ordinary prose: %v", hits)
	}

	if got := cell("a <b&c> | d\n e"); got != `a &lt;b&amp;c&gt; \| d e` {
		t.Errorf("cell = %q", got)
	}
	if got := slug("olivares audit ls"); got != "command-olivares-audit-ls" {
		t.Errorf("slug = %q", got)
	}
	if !linkable("olivares audit ls") || linkable("olivares __extract") {
		t.Error("linkable mismatch")
	}
	// The enterprise commands have ids of their own, in an HTML heading, and the index links
	// them like every other command; no other command's id changes.
	for path, id := range map[string]string{"olivares enterprise": "command-enterprise", "olivares enterprise disable": "command-enterprise-disable"} {
		if got := slug(path); got != id || !linkable(path) {
			t.Errorf("slug(%q) = %q linkable %v, want %q and linked", path, got, linkable(path), id)
		}
		if got, want := heading(path), `<h4 id="`+id+`">Command: `+path+`</h4>`; got != want {
			t.Errorf("heading(%q) = %q, want %q", path, got, want)
		}
		if got := indexEntry(path); got != "[`"+path+"`](#"+id+")" {
			t.Errorf("indexEntry(%q) = %q", path, got)
		}
		if got, ok := headingPath(heading(path)); !ok || got != path {
			t.Errorf("headingPath(heading(%q)) = %q, %v", path, got, ok)
		}
	}
	for path, id := range map[string]string{"olivares enterprises": "command-olivares-enterprises", "olivares reporting enterprise": "command-olivares-reporting-enterprise", "olivares audit ls": "command-olivares-audit-ls"} {
		if got := slug(path); got != id || heading(path) != "#### Command: "+path {
			t.Errorf("slug(%q) = %q, heading %q: an existing command's id changed", path, got, heading(path))
		}
	}
	if got := indexEntry("olivares __extract"); got != "`olivares __extract`" {
		t.Errorf("unlinked indexEntry = %q", got)
	}
	if got := usageLine(dumpCommand{Path: "olivares get", Name: "get", Parent: "olivares", Use: "get <id>"}); got != "olivares get <id>" {
		t.Errorf("usageLine = %q", got)
	}
	tbl := flagTable([]dumpFlag{
		{Name: "help", Type: "bool", Usage: "help"},
		{Name: "out", Shorthand: "o", Type: "string", Default: "json", Usage: "output format", Required: true, Persistent: true},
	})
	if !strings.Contains(tbl, "`-o`, `--out`") || strings.Contains(tbl, "--help") || !strings.Contains(tbl, "**required**, **inherited**") {
		t.Errorf("unexpected flagTable:\n%s", tbl)
	}
	if driftVerb(1) != "is" || driftVerb(2) != "are" {
		t.Error("driftVerb mismatch")
	}
	if got := truncate(strings.Repeat("a", 200)); len(got) != 160 || !strings.HasSuffix(got, "...") {
		t.Errorf("truncate len=%d suffix=%q", len(got), got[len(got)-5:])
	}
}

func TestSplitRegionWritePagesAndDescribeDriftP55(t *testing.T) {
	t.Parallel()

	page := "prefix\n" + beginMarker + "\nbody\n" + endMarker + "\nsuffix\n"
	before, region, after, err := splitRegion(page)
	if err != nil {
		t.Fatalf("splitRegion: %v", err)
	}
	if before != "prefix\n" || !strings.HasPrefix(region, beginMarker) || after != "suffix\n" {
		t.Errorf("splitRegion mismatch: before=%q region=%q after=%q", before, region, after)
	}
	if publishedRegion(page) != region {
		t.Error("publishedRegion mismatch")
	}
	if _, _, _, err := splitRegion("no markers"); err == nil {
		t.Error("expected error when markers missing")
	}
	if _, _, _, err := splitRegion(endMarker + "\n" + beginMarker); err == nil {
		t.Error("expected error when markers reversed")
	}
	if _, _, _, err := splitRegion(beginMarker + beginMarker + endMarker); err == nil {
		t.Error("expected error when markers duplicated")
	}

	root := t.TempDir()
	enPath := filepath.Join(root, pageRel)
	if err := os.MkdirAll(filepath.Dir(enPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(enPath, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	pages, errs := loadCLIPages(root, nil)
	if len(errs) != 0 || len(pages) != 1 {
		t.Fatalf("loadCLIPages: pages=%d errs=%v", len(pages), errs)
	}
	newRegion := beginMarker + "\nupdated\n" + endMarker + "\n"
	if err := writePreparedPages(root, pages, newRegion); err != nil {
		t.Fatalf("writePreparedPages: %v", err)
	}
	raw, err := os.ReadFile(enPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "prefix\n"+newRegion+"suffix\n" {
		t.Errorf("written page = %q", string(raw))
	}

	d := cliDump{
		Root: "olivares",
		Commands: []dumpCommand{
			{Path: "olivares", Name: "olivares", Short: "Root"},
			{Path: "olivares added", Name: "added", Short: "New cmd"},
		},
	}
	pub := "#### Command: olivares\n#### Command: olivares removed\n"
	want := "#### Command: olivares\n#### Command: olivares added\n"
	lines := describeDrift(pub, want, d)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "MISSING from the page: olivares added") || !strings.Contains(joined, "PUBLISHED but no longer in the binary: olivares removed") {
		t.Errorf("unexpected describeDrift:\n%s", joined)
	}
	detailDiff := describeDrift("#### Command: olivares\nold\n", "#### Command: olivares\nnew\n", cliDump{Commands: d.Commands[:1]})
	if !strings.Contains(strings.Join(detailDiff, "\n"), "line 2") {
		t.Errorf("expected line 2 detail diff, got %v", detailDiff)
	}
}
