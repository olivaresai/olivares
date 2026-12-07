// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsoleReferenceEditionPlacement(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".github", "ci"), 0o755); err != nil {
		t.Fatal(err)
	}
	data := "pattern\tedition\trows\tnote\n" +
		"docs-site/src/content/docs/reference/modules/skills.md\tengineer\tK1\tSkills\n" +
		"docs-site/src/content/docs/reference/events.mdx\tbusiness\tR18\tEvents\n"
	if err := os.WriteFile(filepath.Join(root, ".github", "ci", "edition-paths.tsv"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	placements, err := loadDocPlacements(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ href, edition string }{
		{"/reference/modules/skills", "Olivares AI Engineer"},
		{"/reference/events/", "Olivares AI Business"},
		{"/reference/modules/ii-sessions", ""},
	} {
		edition := docReferenceEdition(placements, tc.href)
		if edition != tc.edition {
			t.Fatalf("%s: got %q, want %q", tc.href, edition, tc.edition)
		}
		var out strings.Builder
		writeConsoleTable(&out, []consoleRow{{HelpHref: tc.href, ReferenceEdition: edition}})
		if edition == "" {
			if !strings.Contains(out.String(), "]("+docsLink(tc.href)+")") {
				t.Fatal("Community reference lost its link")
			}
		} else if !strings.Contains(out.String(), "("+edition+")") || strings.Contains(out.String(), "](") {
			t.Fatalf("paid reference must name its edition without a link: %s", out.String())
		}
	}
}

func TestConsolePaidPageRequiredOnlyInDevTree(t *testing.T) {
	f, err := newFixture(filepath.Join(t.TempDir(), "tree"))
	if err != nil {
		t.Fatal(err)
	}
	if err := write(f.dir, ".github/ci/edition-paths.tsv", "pattern\tedition\trows\tnote\ndocs-site/src/content/docs/reference/fixture.md\tengineer\tK1\tFixture\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.dir, "docs-site/src/content/docs/reference/fixture.md")); err != nil {
		t.Fatal(err)
	}
	roster, err := loadConsole(f.dir, f.dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(roster.preFindings) != 0 {
		t.Fatalf("paid page is not shipped: %v", roster.preFindings)
	}
	if err := write(f.dir, ".github/ci/edition-export-debt.txt", ""); err != nil {
		t.Fatal(err)
	}
	roster, err = loadConsole(f.dir, f.dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(roster.preFindings, "\n"), "no page publishes that route") {
		t.Fatal("dev tree must retain its paid pages")
	}
}

// An edition view the licensed overlay holds is mounted from its table row in the tree that
// holds the other folders, only when overlayHeldViews declares it; an undeclared unmounted
// path stays the lost view the join reports, and a declaration a view mounts is a finding.
func TestConsoleOverlayHeldViewFromTable(t *testing.T) {
	saved := overlayHeldViews
	t.Cleanup(func() { overlayHeldViews = saved })
	overlayHeldViews = map[string]string{"/moved": "test", "/held": "test"}
	r := &consoleRoster{
		held: true,
		nav:  navCatalog{Items: map[string]string{}, Descriptions: map[string]string{}},
		table: &editionTable{rows: []editionRow{
			{Path: "/moved", Edition: "engineer", ID: "moved", Area: "ai", Title: "Moved", Summary: "In the overlay"},
			{Path: "/held", Edition: "engineer", ID: "held-from-table", Area: "ai"},
			{Path: "/lost", Edition: "engineer", ID: "lost", Area: "ai"},
		}},
	}
	r.dump.Views = []consoleView{{ID: "held", Path: "/held", Area: "ai"}}
	r.dump.Editions = map[string]string{"/moved": "engineer", "/held": "engineer", "/lost": "engineer"}
	r.dump.Census = []string{"/moved", "/held", "/lost"}
	r.fromTableUnmounted()
	got := map[string]string{}
	for _, v := range r.dump.Views {
		got[v.Path] = v.ID
	}
	if got["/moved"] != "moved" || r.nav.Items["moved"] != "Moved" || r.nav.Descriptions["moved"] != "In the overlay" {
		t.Fatalf("the declared overlay view was not mounted from its row: %v %v", got, r.nav)
	}
	if got["/held"] != "held" {
		t.Fatalf("a view the tree mounts was replaced by its table row: %v", got)
	}
	if _, ok := got["/lost"]; ok {
		t.Fatal("an undeclared unmounted edition path was mounted from the table instead of staying a finding")
	}
	if len(r.preFindings) != 1 || !strings.Contains(r.preFindings[0], "declares /held, which a view of this tree mounts") {
		t.Fatalf("a declaration a view mounts must be a finding: %v", r.preFindings)
	}
}
