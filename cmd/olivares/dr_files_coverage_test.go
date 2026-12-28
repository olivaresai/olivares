// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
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
			name: "as recorded, the service account's",
			m:    dr.TreeParentMade{Path: "/srv/e", Mode: 0o751, AsRecorded: true, OwnerGiven: true, OwnerMapped: true},
			want: "mode 0751 as the backup found it, and the service account's here as it was there",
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
	named := []dr.NotIncluded{{Kind: dr.TreeKindData, Name: "ollama", Path: filepath.Join(dataDir, "ollama")}}
	if err := os.MkdirAll(sources[0].Path, 0o700); err != nil {
		t.Fatal(err)
	}
	skipped, err := drSkippedDataTrees(dataDir, sources, named, nil)
	if err != nil {
		t.Fatal(err)
	}
	byName, kinds := map[string]string{}, map[string]string{}
	for _, item := range skipped {
		byName[item.Name], kinds[item.Name] = item.Reason, item.Kind
	}

	for _, mustNotAppear := range []string{"skills", "ollama", "held-by-folder"} {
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
	// A folder and a file no version declares are named, as unknown, and the backup exits 7.
	for _, unknown := range []string{"custom-unknown", "regular.txt"} {
		if kinds[unknown] != dr.NotIncludedUnknown || !strings.Contains(byName[unknown], "no version of the server declares") {
			t.Fatalf("%s = %q (%s), want it named as unknown", unknown, byName[unknown], kinds[unknown])
		}
	}
	if kinds["run"] != dr.TreeKindData {
		t.Fatalf("run is named as %q, want a data tree left out by its rule", kinds["run"])
	}

	list := func(t *testing.T, dir string, sources []dr.TreeSource, named []dr.NotIncluded, carried map[string]bool) map[string]dr.NotIncluded {
		t.Helper()
		left, err := drSkippedDataTrees(dir, sources, named, carried)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]dr.NotIncluded{}
		for _, n := range left {
			out[n.Name] = n
		}
		return out
	}
	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a data directory that cannot be listed is an error", func(t *testing.T) {
		if left, err := drSkippedDataTrees(filepath.Join(t.TempDir(), "gone"), nil, nil, nil); err == nil {
			t.Fatalf("a data directory that is not there gives %+v and no error", left)
		}
	})
	t.Run("what lies beside a registered folder is named", func(t *testing.T) {
		dir := t.TempDir()
		for _, p := range []string{"work/repo/a", "work/draft.txt", "work/deep/repo/b", "work/deep/loose.txt",
			"files/acme/ana/a", "files/acme/left-behind/b", "kept/repo/a", "private/repo/a"} {
			write(t, filepath.Join(dir, p))
		}
		folder := func(p string) dr.TreeSource {
			return dr.TreeSource{Kind: dr.TreeKindFolder, Name: p, Path: filepath.Join(dir, p)}
		}
		got := list(t, dir, []dr.TreeSource{folder("work/repo"), folder("work/deep/repo"), folder("files/acme/ana"), folder("kept/repo")},
			[]dr.NotIncluded{{Kind: dr.TreeKindFolder, Name: "private", Path: filepath.Join(dir, "private", "repo"), Reason: "registered with backup: false"}}, nil)
		if n := got["work"]; n.Kind != dr.NotIncludedUnknown || !strings.Contains(n.Reason, "draft.txt") || !strings.Contains(n.Reason, "deep/loose.txt") || strings.Contains(n.Reason, "repo") {
			t.Errorf("work = %+v, want it unknown with draft.txt and deep/loose.txt", n)
		}
		if n := got["files"]; n.Kind != dr.TreeKindData || !strings.Contains(n.Reason, "acme/left-behind") || strings.Contains(n.Reason, "ana") {
			t.Errorf("files = %+v, want it left out with acme/left-behind", n)
		}
		for _, name := range []string{"kept", "private"} {
			if n, ok := got[name]; ok {
				t.Errorf("%s = %+v, want nothing: all it holds is carried or already named", name, n)
			}
		}
	})
	t.Run("a link to a folder has the folder's rule", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"backups", "ollama", "elsewhere"} {
			if err := os.Symlink(t.TempDir(), filepath.Join(dir, name)); err != nil {
				t.Skipf("symlinks: %v", err)
			}
		}
		got := list(t, dir, nil, nil, nil)
		if got["backups"].Kind != dr.TreeKindData || got["ollama"].Kind != dr.TreeKindData || got["elsewhere"].Kind != dr.NotIncludedUnknown {
			t.Errorf("got %+v, want backups and ollama left out by rule and elsewhere unknown", got)
		}
	})
	t.Run("carried is what was sealed, not what a rule says", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"audit-signing.key", "policy-signing.key", "olivares.db", "olivares.db-wal", "other.log", "other.key", "olivares.db.bak"} {
			write(t, filepath.Join(dir, name))
		}
		got := list(t, dir, nil, nil, drCarriedFileSet(dir, store.EngineSQLite, "", []dr.KeyRef{{Name: "audit-signing.key"}}, nil))
		for _, name := range []string{"audit-signing.key", "olivares.db", "olivares.db-wal"} {
			if n, ok := got[name]; ok {
				t.Errorf("%s = %+v, want it carried", name, n)
			}
		}
		for _, name := range []string{"policy-signing.key", "other.log", "other.key", "olivares.db.bak"} {
			if got[name].Kind != dr.NotIncludedUnknown {
				t.Errorf("%s = %+v, want it unknown", name, got[name])
			}
		}
		// A PostgreSQL server does not open the SQLite store an earlier setup left.
		got = list(t, dir, nil, nil, drCarriedFileSet(dir, store.EnginePostgres, "", nil, nil))
		if n := got["olivares.db"]; n.Kind != dr.TreeKindData || !strings.Contains(n.Reason, "does not open") {
			t.Errorf("olivares.db of a PostgreSQL server = %+v, want it left out by name", n)
		}
	})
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

// The audit archive a server writes to a folder of its data directory, as the archival guide sets
// it up, is content the server knows: the variable that names the folder says what it is. The
// backup leaves it out, says to copy it on its own and exits 0, and a verify of its bundle passes.
func TestABackupLeavesOutTheAuditArchiveItsVariableNames(t *testing.T) {
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	src := t.TempDir()
	seedDataDir(t, src)
	archive := filepath.Join(src, "audit-archive")
	if err := os.MkdirAll(filepath.Join(archive, "t_example"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archive, "t_example", "seg-000000000001-000000000004.jsonl"), []byte("{}\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	pf := drEntriesPassphrase(t)
	backup := func(name string) (bundle, out string, err error) {
		bundle = filepath.Join(t.TempDir(), name)
		out, err = runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf)
		return bundle, out, err
	}

	t.Setenv(auditArchiveDirEnv, "")
	if _, out, err := backup("unnamed.drbundle"); exitcode.From(err) != exitcode.Degraded || !strings.Contains(err.Error(), archive) {
		t.Fatalf("backup with a folder no variable names: %v, want exit %d naming %s\n%s", err, exitcode.Degraded, archive, out)
	}

	t.Setenv(auditArchiveDirEnv, archive)
	bundle, out, err := backup("estate.drbundle")
	if err != nil {
		t.Fatalf("backup of a server that archives its ledger in the data directory: exit %d (%v)\n%s", exitcode.From(err), err, out)
	}
	if want := archive + " (the audit archive that " + auditArchiveDirEnv + " names, which the operator keeps under its own retention: copy it on its own"; !strings.Contains(out, want) {
		t.Errorf("the backup does not say %q:\n%s", want, out)
	}
	if out, err := runDR(t, "verify", "--in", bundle, "--passphrase-file", pf); err != nil || !strings.Contains(out, "DR drill PASSED") {
		t.Fatalf("verify of that bundle: %v\n%s", err, out)
	}
}

// The operator chooses the archive's folder: it may lie deeper, be a link to another disk, be
// named through a link to the data directory, or be empty still. Only that folder is left out:
// what lies beside it is unknown, and a variable that names the data directory hides nothing.
func TestTheAuditArchiveIsLeftOutWhereverTheOperatorPutsIt(t *testing.T) {
	mkdir := func(t *testing.T, path string) string {
		t.Helper()
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(t *testing.T, target, path string) string {
		t.Helper()
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, c := range []struct {
		name string
		// place makes the archive's folder and gives the variable's value.
		place   func(t *testing.T, dataDir string) string
		entry   string // the entry of the data directory that is judged
		unknown bool
	}{
		{name: "a name of the operator's own, still empty", entry: "worm", place: func(t *testing.T, dataDir string) string {
			return mkdir(t, filepath.Join(dataDir, "worm"))
		}},
		{name: "deeper, alone in its folder", entry: "evidence", place: func(t *testing.T, dataDir string) string {
			return mkdir(t, filepath.Join(dataDir, "evidence", "ledger"))
		}},
		{name: "a link to another disk", entry: "worm", place: func(t *testing.T, dataDir string) string {
			return link(t, t.TempDir(), filepath.Join(dataDir, "worm"))
		}},
		{name: "named through a link to the data directory", entry: "worm", place: func(t *testing.T, dataDir string) string {
			mkdir(t, filepath.Join(dataDir, "worm"))
			return filepath.Join(link(t, dataDir, filepath.Join(t.TempDir(), "olivares")), "worm")
		}},
		{name: "deeper, beside another folder", entry: "evidence", unknown: true, place: func(t *testing.T, dataDir string) string {
			mkdir(t, filepath.Join(dataDir, "evidence", "other"))
			return mkdir(t, filepath.Join(dataDir, "evidence", "ledger"))
		}},
		{name: "a folder that is not the archive", entry: "other", unknown: true, place: func(t *testing.T, dataDir string) string {
			mkdir(t, filepath.Join(dataDir, "other"))
			return mkdir(t, filepath.Join(dataDir, "worm"))
		}},
		{name: "the data directory itself", entry: "other", unknown: true, place: func(t *testing.T, dataDir string) string {
			mkdir(t, filepath.Join(dataDir, "other"))
			return dataDir
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dataDir := t.TempDir()
			t.Setenv(auditArchiveDirEnv, c.place(t, dataDir))
			left, err := drSkippedDataTrees(dataDir, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range left {
				if n.Name != c.entry {
					continue
				}
				if got := n.Kind == dr.NotIncludedUnknown; got != c.unknown {
					t.Errorf("%s is unknown content: %v, want %v (%s)", n.Name, got, c.unknown, n.Reason)
				}
				return
			}
			t.Fatalf("%s is not listed: %+v", c.entry, left)
		})
	}
}
