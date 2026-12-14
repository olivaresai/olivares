// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// On the Server, once a person had opened a terminal, every backup failed: the
// engine packed the accounts tree in its own SELinux domain, which may not read a person's
// home (accounts/.persons/<tenant>/<person>/home). A backup packs that tree, and a restore
// writes it back, in a child of this program (`olivares dr tree-pack`, `dr tree-unpack`),
// which enters the one domain that reads and makes persons' homes. In a test the child is
// the test binary (TestMain runs it as the CLI) and TestMain records what each child ran.

// treeChildEnv names the file where TestMain records each tree child's arguments.
const treeChildEnv = "OLIVARES_TEST_TREE_CHILD_LOG"

// treeChildNoMaskEnv makes TestMain hand a tree-pack child its request without the values to
// mask, as a parent that does not mask the accounts tree itself would leave it.
const treeChildNoMaskEnv = "OLIVARES_TEST_TREE_CHILD_NO_MASK"

// recordTreeChildren makes each tree child record its arguments, and returns where.
func recordTreeChildren(t *testing.T) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "children")
	prev := drTreeChild
	drTreeChild = func() (string, []string, error) {
		exe, err := os.Executable()
		return exe, []string{treeChildEnv + "=" + log}, err
	}
	t.Cleanup(func() { drTreeChild = prev })
	return log
}

func treeChildren(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// seedPersonHome writes a person's terminal home and a provider account's home in the
// accounts tree of dataDir, and returns the file of the person's home.
func seedPersonHome(t *testing.T, dataDir string) string {
	t.Helper()
	notes := filepath.Join(dataDir, "accounts", ".persons", "t1", "p1", "home", "notes.txt")
	login := filepath.Join(dataDir, "accounts", "claude-team", ".claude.json")
	for path, body := range map[string]string{notes: personNotes, login: "{}\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return notes
}

const personNotes = "a person's own notes\n"

func TestDRPersonHomesTravelThroughTheTreeChild(t *testing.T) {
	prevVersion := version
	version = "1.9.0" // the manifest records it; a restore refuses an unstamped one
	t.Cleanup(func() { version = prevVersion })
	log := recordTreeChildren(t)
	src := t.TempDir()
	seedDataDir(t, src)
	notes := seedPersonHome(t, src)
	rel, err := filepath.Rel(src, notes)
	if err != nil {
		t.Fatal(err)
	}

	pf := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pf, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	bundle := filepath.Join(out, "estate.drbundle")
	if got, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, got)
	}
	if got := treeChildren(t, log); !reflect.DeepEqual(got, []string{"dr tree-pack"}) {
		t.Fatalf("the backup ran the tree children %q, want one dr tree-pack", got)
	}
	// The sealed tree the child wrote went into the bundle and is gone from beside it.
	if entries, err := os.ReadDir(out); err != nil || len(entries) != 1 {
		t.Fatalf("beside the bundle: %v, %v", entries, err)
	}

	dst := t.TempDir()
	if got, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force"); err != nil {
		t.Fatalf("restore: %v\n%s", err, got)
	}
	if got := treeChildren(t, log); !reflect.DeepEqual(got, []string{"dr tree-pack", "dr tree-unpack"}) {
		t.Fatalf("the backup and the restore ran the tree children %q, want dr tree-pack then dr tree-unpack", got)
	}
	restored := filepath.Join(dst, rel)
	if body, err := os.ReadFile(restored); err != nil || string(body) != personNotes {
		t.Fatalf("the person's file came back as %q, %v", body, err)
	}
	if info, err := os.Stat(restored); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the person's file came back with %v, %v", info, err)
	}
	if body, err := os.ReadFile(filepath.Join(dst, "accounts", "claude-team", ".claude.json")); err != nil || string(body) != "{}\n" {
		t.Fatalf("the account's home came back as %q, %v", body, err)
	}
}

// The console's backup (Backup now and the schedule) and its restore take the same path.
func TestConsoleDRPersonHomesTravelThroughTheTreeChild(t *testing.T) {
	log := recordTreeChildren(t)
	var rel string
	_, cfg := restoreOwnBackup(t, func(dataDir string) {
		notes := seedPersonHome(t, dataDir)
		var err error
		if rel, err = filepath.Rel(dataDir, notes); err != nil {
			t.Fatal(err)
		}
	})
	if got := treeChildren(t, log); !reflect.DeepEqual(got, []string{"dr tree-pack", "dr tree-unpack"}) {
		t.Fatalf("the console's backup and restore ran the tree children %q, want dr tree-pack then dr tree-unpack", got)
	}
	// The restore moved the live tree aside and wrote the bundle's in its place.
	if preserved, _ := filepath.Glob(filepath.Join(cfg.DataDir, "accounts.pre-restore-*")); len(preserved) != 1 {
		t.Fatalf("the live accounts tree kept beside the restored one: %v", preserved)
	}
	if body, err := os.ReadFile(filepath.Join(cfg.DataDir, rel)); err != nil || string(body) != personNotes {
		t.Fatalf("the person's file came back as %q, %v", body, err)
	}
}

// The child is this program with an empty environment: it inherits none of the engine's,
// and its request, the KEK in it, is never in its arguments or its environment.
func TestDRTreeChildIsThisProgramWithAnEmptyEnvironment(t *testing.T) {
	exe, env, err := drTreeChild()
	if err != nil {
		t.Fatal(err)
	}
	want, err := coreconfine.SelfImage()
	if err != nil {
		t.Fatal(err)
	}
	if exe != want || env == nil || len(env) != 0 {
		t.Fatalf("the child is %q with the environment %q, want %q with an empty one", exe, env, want)
	}
	if runtime.GOOS == "linux" {
		if exe != "/proc/self/exe" {
			t.Fatalf("the child on Linux is %q, want /proc/self/exe", exe)
		}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		exeInfo, err := os.Stat(exe)
		if err != nil {
			t.Fatal(err)
		}
		selfInfo, err := os.Stat(self)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(exeInfo, selfInfo) {
			t.Fatalf("the child %q does not point to this program %q", exe, self)
		}
	}
}

// The child reads its request on its standard input and the sealed tree on descriptor 3;
// run any other way it refuses before it reads a tree.
func TestDRTreeChildRefusesToRunWithoutItsSealedTree(t *testing.T) {
	cipher, err := dr.NewRawKeyCipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	kek, params := cipher.ExportKEK()
	request, err := json.Marshal(map[string]any{
		"kek": kek, "kdf": params,
		"source": map[string]string{"kind": dr.TreeKindData, "name": "accounts", "path": t.TempDir()},
	})
	clear(kek)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"tree-pack", "tree-unpack"} {
		cmd := exec.Command(exe, "dr", verb)
		cmd.Env = []string{}
		cmd.Stdin = bytes.NewReader(request)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err == nil {
			t.Errorf("dr %s ran without its sealed tree: %s", verb, stdout.String())
		}
		if !strings.Contains(stderr.String(), "descriptor 3") {
			t.Errorf("dr %s says %q, want the reason: no sealed tree on descriptor 3", verb, stderr.String())
		}
	}
	// Nor does the engine hand the child a source whose substitute (a backup's masking of the
	// tool homes) it would drop on the way: drPackTree refuses it before any child runs.
	if drTreeInChild(dr.TreeKindData, drAccountsTree) {
		src := dr.TreeSource{Kind: dr.TreeKindData, Name: drAccountsTree, Path: t.TempDir(),
			Substitute: func(string, *os.Root, string, *os.File, string) (dr.TreeSubstitute, error) {
				return dr.TreeSubstitute{}, nil
			}}
		p, err := drPackTree(cipher, src, t.TempDir())
		p.Remove()
		if err == nil || !strings.Contains(err.Error(), "cannot apply its substitute") {
			t.Errorf("drPackTree handed the child a source with a substitute: %v", err)
		}
	}
}
