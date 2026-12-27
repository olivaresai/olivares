// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// crashedStore leaves a SQLite database at path as a killed program does: every row, label repeated,
// still in the write-ahead log beside it.
func crashedStore(t *testing.T, path, label string) {
	t.Helper()
	live := filepath.Join(t.TempDir(), "live.db")
	db, err := sql.Open("sqlite", live)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode = WAL", "PRAGMA wal_autocheckpoint = 0",
		"CREATE TABLE settings (id INTEGER PRIMARY KEY, value TEXT NOT NULL, pad BLOB NOT NULL)"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for range 40 {
		if _, err := db.Exec("INSERT INTO settings (value, pad) VALUES (?, randomblob(100000))", label); err != nil {
			t.Fatal(err)
		}
	}
	for _, side := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(live + side)
		if err != nil || len(b) == 0 {
			t.Fatalf("the live store has no %q file to leave: %v", side, err)
		}
		seamWrite(t, path+side, string(b), 0o600)
	}
}

// crashedInTransaction leaves a SQLite database at path as a program killed in the middle of a
// transaction does, with the default rollback journal: 40 committed rows of label, some of them already
// overwritten, and the journal that puts them back.
func crashedInTransaction(t *testing.T, path, label string) {
	t.Helper()
	live := filepath.Join(t.TempDir(), "live.db")
	db, err := sql.Open("sqlite", live)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE settings (id INTEGER PRIMARY KEY, value TEXT NOT NULL, pad BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	for range 40 {
		if _, err := db.Exec("INSERT INTO settings (value, pad) VALUES (?, randomblob(100000))", label); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"PRAGMA cache_size = 1", "BEGIN IMMEDIATE", "UPDATE settings SET value = 'unfinished', pad = randomblob(100000)"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, side := range []string{"", "-journal"} {
		b, err := os.ReadFile(live + side)
		if err != nil || len(b) == 0 {
			t.Fatalf("the live store has no %q file to leave: %v", side, err)
		}
		seamWrite(t, path+side, string(b), 0o600)
	}
}

// crashes are the two ways a killed program leaves a database: what it leaves, and the files that
// bring its rows back.
var crashes = []struct {
	name  string
	leave func(t *testing.T, path, label string)
	files []string
}{
	{"write-ahead log", crashedStore, []string{"", "-wal"}},
	{"rollback journal", crashedInTransaction, []string{"", "-journal"}},
}

// The journal of crashedInTransaction does harm: beside another database, SQLite writes its pages over
// that database's.
func TestAnOldRollbackJournalSpoilsAnotherDatabase(t *testing.T) {
	db := filepath.Join(t.TempDir(), "app.db")
	crashedInTransaction(t, db, "live")
	b, err := os.ReadFile(db + "-journal")
	if err != nil {
		t.Fatal(err)
	}
	wantLabel(t, db, "live")
	other := filepath.Join(t.TempDir(), "app.db")
	snapshotStore(t, other, "backup")
	seamWrite(t, other+"-journal", string(b), 0o600)
	conn, err := sql.Open("sqlite", other)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var n int
	if err := conn.QueryRow("SELECT count(*) FROM settings WHERE value = 'backup'").Scan(&n); err == nil && n == 40 {
		t.Fatal("the journal changed nothing, so the tests that use it prove nothing")
	}
}

// storeLabels is what the database at path holds when a program opens it: its rows for each label.
func storeLabels(t *testing.T, path string) map[string]int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query("SELECT value, count(*) FROM settings GROUP BY value")
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var label string
		var n int
		if err := rows.Scan(&label, &n); err != nil {
			t.Fatal(err)
		}
		out[label] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantLabel(t *testing.T, path, label string) {
	t.Helper()
	if got := storeLabels(t, path); len(got) != 1 || got[label] != 40 {
		t.Fatalf("%s holds %v, want 40 rows of %q alone", filepath.Base(path), got, label)
	}
}

// packedStoreTree packs a folder with files into an opened bundle's directory.
func packedStoreTree(t *testing.T, fill func(dir string)) (work string, tree Tree) {
	t.Helper()
	src := t.TempDir()
	fill(src)
	p, err := PackTree(seamCipher(t), TreeSource{Kind: TreeKindFolder, Name: "data", Path: src}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := os.ReadFile(p.sealed)
	if err != nil {
		t.Fatal(err)
	}
	work = t.TempDir()
	seamWrite(t, filepath.Join(work, filepath.FromSlash(p.Tree.Member)), string(sealed), 0o600)
	return work, p.Tree
}

// snapshotStore writes the database a backup carries: one file, no log.
func snapshotStore(t *testing.T, path, label string) {
	t.Helper()
	live := filepath.Join(t.TempDir(), "source.db")
	crashedStore(t, live, label)
	if err := SnapshotSQLite(t.Context(), live, path); err != nil {
		t.Fatal(err)
	}
}

// A restore over a folder where a program was killed used to replace its database and leave the old
// one's log beside it. SQLite then replayed that log into the restored database at the next open.
func TestARestoredDatabaseIsNotReadWithTheLogOfTheOneItReplaces(t *testing.T) {
	const keep = ".pre-restore-test"
	c := seamCipher(t)
	work, tree := packedStoreTree(t, func(dir string) {
		snapshotStore(t, filepath.Join(dir, "app.db"), "backup")
		seamWrite(t, filepath.Join(dir, "notes"), "the backup's notes\n", 0o600)
	})
	for _, tc := range []struct {
		crash  int
		suffix string
	}{{0, keep}, {0, ""}, {1, keep}, {1, ""}} {
		suffix := tc.suffix
		t.Run(crashes[tc.crash].name+", keep "+suffix, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "data")
			crashes[tc.crash].leave(t, filepath.Join(dest, "app.db"), "live")
			// Not a database, so what lies beside it is a file of its own.
			seamWrite(t, filepath.Join(dest, "notes"), "the live notes\n", 0o600)
			seamWrite(t, filepath.Join(dest, "notes-journal"), "a diary\n", 0o600)
			before := treeState(t, dest)

			rep, err := RestoreTree(c, work, TreeTarget{Tree: tree, Dest: dest, Keep: suffix})
			if err != nil {
				t.Fatal(err)
			}
			if suffix != "" {
				if err := UndoTreeRestore(rep, suffix); err != nil {
					t.Fatal(err)
				}
				if treeState(t, dest) != before {
					t.Fatal("the restore was taken back and the folder is not as it was")
				}
				if rep, err = RestoreTree(c, work, TreeTarget{Tree: tree, Dest: dest, Keep: suffix}); err != nil {
					t.Fatal(err)
				}
				if err := CommitTreeRestore(rep, suffix); err != nil {
					t.Fatal(err)
				}
			}
			for _, side := range SQLiteSides {
				if _, err := os.Lstat(filepath.Join(dest, "app.db"+side)); err == nil {
					t.Errorf("app.db%s of the replaced database is beside the restored one", side)
				}
			}
			wantLabel(t, filepath.Join(dest, "app.db"), "backup")
			if b, err := os.ReadFile(filepath.Join(dest, "notes-journal")); err != nil || string(b) != "a diary\n" {
				t.Fatalf("a file that is no database's log: %q, %v", b, err)
			}
			if left, _ := filepath.Glob(filepath.Join(dest, "*"+keep)); len(left) != 0 {
				t.Fatalf("the completed restore left %v", left)
			}
		})
	}
}

// A folder backed up while a program had its database open holds the database and its log: both are
// the backup's, and the restored log is read.
func TestARestoredDatabaseKeepsTheLogTheBackupBrings(t *testing.T) {
	for _, crash := range crashes {
		t.Run(crash.name, func(t *testing.T) {
			work, tree := packedStoreTree(t, func(dir string) { crash.leave(t, filepath.Join(dir, "app.db"), "backup") })
			dest := filepath.Join(t.TempDir(), "data")
			crash.leave(t, filepath.Join(dest, "app.db"), "live")
			rep, err := RestoreTree(seamCipher(t), work, TreeTarget{Tree: tree, Dest: dest, Keep: ".pre-restore-test"})
			if err != nil {
				t.Fatal(err)
			}
			if err := CommitTreeRestore(rep, ".pre-restore-test"); err != nil {
				t.Fatal(err)
			}
			wantLabel(t, filepath.Join(dest, "app.db"), "backup")
		})
	}
}

const killedRestoreEnv = "OLIVARES_TEST_DR_KILLED_TREE_RESTORE"

// TestTreeRestoreHelperIsKilled is not a test: as a child process with killedRestoreEnv set, it
// restores the tree of that folder and waits for ever in the middle of its database.
func TestTreeRestoreHelperIsKilled(t *testing.T) {
	dir := os.Getenv(killedRestoreEnv)
	if dir == "" {
		t.Skip("child helper: reached only through " + killedRestoreEnv + ", which TestAKilledRestoreLeavesNoOldLogBesideADatabase sets")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "target.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tg TreeTarget
	if err := json.Unmarshal(raw, &tg); err != nil {
		t.Fatal(err)
	}
	in, err := OpenTreeMember(filepath.Join(dir, "work"), tg.Tree)
	if err != nil {
		t.Fatal(err)
	}
	quarters, err := os.ReadFile(filepath.Join(dir, "quarters"))
	if err != nil {
		t.Fatal(err)
	}
	never, _ := io.Pipe()
	_, err = RestoreTreeFrom(seamCipher(t), io.MultiReader(io.LimitReader(in, tg.Tree.SizeBytes*int64(quarters[0]-'0')/4), never), tg)
	t.Fatalf("the restore ended: %v", err)
}

// A restore killed before its database is whole leaves the old one in place with its log; killed after,
// it leaves no old log that the next restore, or a program, could read with the restored database.
func TestAKilledRestoreLeavesNoOldLogBesideADatabase(t *testing.T) {
	for _, crash := range crashes {
		t.Run(crash.name, func(t *testing.T) { killedRestoreLeavesNoOldLog(t, crash.leave, crash.files, snapshotStore, false) })
	}
	// The backup holds the database, and after it a journal of its own as large: three quarters end in
	// the journal.
	t.Run("the backup brings its own journal", func(t *testing.T) {
		killedRestoreLeavesNoOldLog(t, crashedInTransaction, []string{"", "-journal"}, crashedInTransaction, true)
	})
}

// killedRestoreLeavesNoOldLog kills a restore of what backup writes over what leave left (files), when
// it has read three quarters of the tree: with the database restored, or not whole yet.
func killedRestoreLeavesNoOldLog(t *testing.T, leave func(t *testing.T, path, label string), files []string, backup func(t *testing.T, path, label string), restored bool) {
	t.Helper()
	const keep = ".pre-restore-killed"
	dir := t.TempDir()
	work, tree := packedStoreTree(t, func(d string) { backup(t, filepath.Join(d, "app.db"), "backup") })
	if err := os.Rename(work, filepath.Join(dir, "work")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "data")
	db := filepath.Join(dest, "app.db")
	leave(t, db, "live")
	raw, err := json.Marshal(TreeTarget{Tree: tree, Dest: dest, Keep: keep})
	if err != nil {
		t.Fatal(err)
	}
	seamWrite(t, filepath.Join(dir, "target.json"), string(raw), 0o600)
	seamWrite(t, filepath.Join(dir, "quarters"), "3", 0o600)

	child := exec.Command(os.Args[0], "-test.run=^TestTreeRestoreHelperIsKilled$", "-test.count=1")
	child.Env = append(os.Environ(), killedRestoreEnv+"="+dir)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- child.Wait() }()
	deadline := time.After(2 * time.Minute)
	for {
		_, aside := os.Lstat(db + keep)
		if info, err := os.Lstat(filepath.Join(dest, UnfinishedTreeFile+keep)); err == nil && info.Size() > 0 && (aside == nil) == restored {
			break
		}
		select {
		case err := <-ended:
			t.Fatalf("the restore ended before it could be killed: %v", err)
		case <-deadline:
			_ = child.Process.Kill()
			t.Fatal("the restore did not reach the database in time")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-ended

	at := ""
	if restored {
		at = keep
		for _, side := range SQLiteSides {
			if _, err := os.Lstat(db + side); err == nil {
				t.Errorf("the killed restore left app.db%s of the old database beside the new one", side)
			}
		}
	}
	wantLabelAside := filepath.Join(t.TempDir(), "old.db")
	for _, side := range files {
		b, err := os.ReadFile(db + side + at)
		if err != nil {
			t.Fatalf("the killed restore did not keep the old database whole: %v", err)
		}
		seamWrite(t, wantLabelAside+side, string(b), 0o600)
	}
	wantLabel(t, wantLabelAside, "live")

	if _, err := RestoreTree(seamCipher(t), filepath.Join(dir, "work"), TreeTarget{Tree: tree, Dest: dest, Keep: ".pre-restore-again"}); err != nil {
		t.Fatal(err)
	}
	wantLabel(t, db, "backup")
}
