// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

func TestDRFolderRootMovedCoverage(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	canonReal, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(filepath.Dir(canonReal), "link")
	if err := os.Symlink(canonReal, linkDir); err != nil {
		t.Fatal(err)
	}

	if drFolderRootMoved(canonReal) {
		t.Fatalf("drFolderRootMoved(%q) = true, want false for canonical dir", canonReal)
	}
	if !drFolderRootMoved(linkDir) {
		t.Fatalf("drFolderRootMoved(%q) = false, want true for symlink", linkDir)
	}
	if drFolderRootMoved(filepath.Join(base, "does-not-exist")) {
		t.Fatal("drFolderRootMoved(missing) = true, want false")
	}
}

func TestDRParentMadeAndTreesSummaryCoverage(t *testing.T) {
	howCases := []struct {
		name string
		m    dr.TreeParentMade
		want string
	}{
		{
			name: "recorded with owner",
			m:    dr.TreeParentMade{Path: "/srv/a", Mode: 0o750, AsRecorded: true, OwnerGiven: true},
			want: "mode 0750 and owner as the backup found it",
		},
		{
			name: "recorded without owner",
			m:    dr.TreeParentMade{Path: "/srv/b", Mode: 0o750, AsRecorded: true},
			want: "mode 0750 as the backup found it; its owner is the account the restore ran as",
		},
		{
			name: "elsewhere default",
			m:    dr.TreeParentMade{Path: "/srv/c", Mode: 0o755, Elsewhere: true},
			want: "default mode 0755 applied: the folder goes elsewhere than where the backup was taken",
		},
		{
			name: "no record default",
			m:    dr.TreeParentMade{Path: "/srv/d", Mode: 0o755},
			want: "default mode 0755 applied: the bundle has no record of it",
		},
	}
	for _, tc := range howCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := drParentMadeHow(tc.m); got != tc.want {
				t.Fatalf("drParentMadeHow = %q, want %q", got, tc.want)
			}
		})
	}

	if got := drParentsMade(dr.TreeRestoreReport{}); got != "" {
		t.Fatalf("drParentsMade(empty) = %q, want empty", got)
	}
	made := drParentsMade(dr.TreeRestoreReport{
		ParentsMade:    []dr.TreeParentMade{{Path: "/srv/x", Mode: 0o755}},
		ParentsSkipped: []string{"/srv/y: permission denied"},
	})
	if !strings.Contains(made, "made /srv/x") || !strings.Contains(made, "note: left as made: /srv/y: permission denied") {
		t.Fatalf("drParentsMade = %q", made)
	}

	// drTreesSummary returns empty when no files and no left-out registered folders.
	emptySummary := drTreesSummary(&dr.Manifest{
		NotIncluded: []dr.NotIncluded{{Kind: dr.TreeKindData, Name: "tmp"}},
	})
	if emptySummary != "" {
		t.Fatalf("drTreesSummary(empty) = %q, want empty", emptySummary)
	}

	// drTreesSummary counts files, bytes, left-out entries, and caps changed list at 3.
	summary := drTreesSummary(&dr.Manifest{
		Trees: []dr.Tree{
			{
				ID: "data-skills",
				Files: []dr.TreeFile{
					{Path: "a.txt", SizeBytes: 10, Changed: true},
					{Path: "b.txt", SizeBytes: 20, Changed: true},
					{Path: "c.txt", SizeBytes: 30, Changed: true},
					{Path: "d.txt", SizeBytes: 40, Changed: true},
				},
			},
		},
		NotIncluded: []dr.NotIncluded{
			{Kind: dr.TreeKindFolder, Name: "work"},
		},
	})
	if !strings.Contains(summary, "files: 4 in 1 folders (100 bytes)  left out: 1") {
		t.Fatalf("summary header = %q", summary)
	}
	if !strings.Contains(summary, "data-skills/a.txt, data-skills/b.txt, data-skills/c.txt ...") || strings.Contains(summary, "d.txt") {
		t.Fatalf("summary changed note = %q", summary)
	}
}

func TestRelocatedActivationPathCoverage(t *testing.T) {
	cases := []struct {
		name   string
		value  string
		source string
		dest   string
		want   string
	}{
		{name: "relative path unchanged", value: "rel/file.json", source: "/old/cfg", dest: "/new/cfg", want: "rel/file.json"},
		{name: "outside source unchanged", value: "/etc/ssl/cert.pem", source: "/old/cfg", dest: "/new/cfg", want: "/etc/ssl/cert.pem"},
		{name: "sibling prefix unchanged", value: "/old/cfg-extra/a.pem", source: "/old/cfg", dest: "/new/cfg", want: "/old/cfg-extra/a.pem"},
		{name: "inside source relocated", value: "/old/cfg/uploads/cert.pem", source: "/old/cfg", dest: "/new/cfg", want: "/new/cfg/uploads/cert.pem"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := relocatedActivationPath(tc.value, tc.source, tc.dest); got != tc.want {
				t.Fatalf("relocatedActivationPath(%q) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

func TestDRSkippedDataTreesCoverage(t *testing.T) {
	dataDir := t.TempDir()
	for _, sub := range []string{"skills", "ollama", "run", ".hidden-tool", "custom-unknown", "held-by-folder"} {
		if err := os.MkdirAll(filepath.Join(dataDir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dataDir, "regular.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	sources := []dr.TreeSource{
		{Kind: dr.TreeKindFolder, Name: "proj", Path: filepath.Join(dataDir, "held-by-folder", "repo")},
	}
	skipped := drSkippedDataTrees(dataDir, sources)
	byName := map[string]string{}
	for _, item := range skipped {
		byName[item.Name] = item.Reason
	}

	for _, mustNotAppear := range []string{"skills", "ollama", "regular.txt", "held-by-folder"} {
		if _, ok := byName[mustNotAppear]; ok {
			t.Fatalf("%q should not be listed in drSkippedDataTrees: %+v", mustNotAppear, byName)
		}
	}
	if !strings.Contains(byName["run"], "sessions' run files") {
		t.Fatalf("run reason = %q", byName["run"])
	}
	if !strings.Contains(byName[".hidden-tool"], "hidden folder") {
		t.Fatalf(".hidden-tool reason = %q", byName[".hidden-tool"])
	}
	if !strings.Contains(byName["custom-unknown"], "does not know") {
		t.Fatalf("custom-unknown reason = %q", byName["custom-unknown"])
	}
}

func TestMarkAndReadRestoredHomesCoverage(t *testing.T) {
	dataDir := t.TempDir()

	// No marker present returns empty slice, nil done, nil error.
	trees, done, err := restoredHomes(dataDir)
	if err != nil || trees != nil || done != nil {
		t.Fatalf("no marker: (trees=%v, done!=nil:%v, err=%v), want (nil, false, nil)", trees, done != nil, err)
	}

	// Moved data tree writes marker; non-data tree and unmoved tree are ignored.
	destSkills := filepath.Join(dataDir, "skills")
	targets := []dr.TreeTarget{
		{Tree: dr.Tree{Kind: dr.TreeKindData, Name: "skills", Path: "/old/data/skills"}, Dest: destSkills},
		{Tree: dr.Tree{Kind: dr.TreeKindData, Name: "tools", Path: filepath.Join(dataDir, "tools")}, Dest: filepath.Join(dataDir, "tools")},
		{Tree: dr.Tree{Kind: dr.TreeKindFolder, Name: "repo", Path: "/old/repo"}, Dest: "/new/repo"},
	}
	if err := markRestoredHomes(dataDir, targets); err != nil {
		t.Fatalf("markRestoredHomes: %v", err)
	}

	trees, done, err = restoredHomes(dataDir)
	if err != nil || len(trees) != 1 || done == nil {
		t.Fatalf("restoredHomes = (%+v, %v, %v)", trees, done != nil, err)
	}
	absDataDir, _ := filepath.Abs(dataDir)
	if trees[0].From != "/old/data/skills" || trees[0].To != filepath.Join(absDataDir, "skills") {
		t.Fatalf("restored tree = %+v", trees[0])
	}
	done()
	if _, err := os.Stat(filepath.Join(dataDir, restoredHomesMarker)); !os.IsNotExist(err) {
		t.Fatalf("done() did not remove marker: %v", err)
	}

	// Writing with no moved trees removes any stale marker.
	markerPath := filepath.Join(dataDir, restoredHomesMarker)
	if err := os.WriteFile(markerPath, []byte(`{"trees":[{"name":"skills","from":"/a"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := markRestoredHomes(dataDir, nil); err != nil {
		t.Fatalf("markRestoredHomes(nil): %v", err)
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("stale marker was not removed: %v", err)
	}

	// Invalid JSON and unknown subtree name return errors.
	if err := os.WriteFile(markerPath, []byte(`{invalid`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restoredHomes(dataDir); err == nil {
		t.Fatal("invalid JSON marker should fail")
	}
	if err := os.WriteFile(markerPath, []byte(`{"trees":[{"name":"not-a-real-tree","from":"/a"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restoredHomes(dataDir); err == nil || !strings.Contains(err.Error(), "no subtree") {
		t.Fatalf("unknown subtree err = %v, want no subtree error", err)
	}
}
