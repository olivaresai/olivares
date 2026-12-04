// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// heldFolderScript says where the program finds itself and what it may write there by a
// name relative to its working directory.
const heldFolderScript = `
echo "cwd=$(pwd -P 2>/dev/null || echo unreadable)"
w() { if sh -c "$2" 2>/dev/null; then echo "$1=writable"; else echo "$1=blocked"; fi; }
w hook 'echo x > .git/hooks/pre-commit'
w config 'echo x >> .git/config'
w newfile 'echo y > newfile'
`

// runInHeldFolder runs heldFolderScript in folder, handed to the helper as a held handle
// (Policy.Folder), under the mount layer m.
func runInHeldFolder(t *testing.T, folder string, m Mounts) (map[string]string, error) {
	t.Helper()
	requireLandlock(t)
	held, err := OpenDirectory(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cmd := exec.Command("/bin/sh", "-c", heldFolderScript)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	p := Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}, Folder: held}
	if _, err := Wrap(cmd, p); err != nil {
		t.Fatal(err)
	}
	if err := WrapMounts(cmd, m); errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	t.Logf("the program said:\n%s", out.String())
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if name, state, ok := strings.Cut(line, "="); ok {
			got[name] = strings.TrimSpace(state)
		}
	}
	return got, err
}

// A program started in a held folder under the mount layer runs in its own mount namespace,
// and the handle comes from the engine's. The program must still find its working directory
// by name (git reads it before anything else), and the layer's read-only mounts must cover
// what it names from there.
func TestAHeldFolderIsEnteredInTheProgramsOwnMountNamespace(t *testing.T) {
	folder, err := filepath.EvalSymlinks(gitFolder(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := runInHeldFolder(t, folder, Mounts{
		ReadOnly: []string{filepath.Join(folder, ".git/hooks"), filepath.Join(folder, ".git/config")},
		Pin:      []string{filepath.Join(folder, ".git")},
	})
	if err != nil {
		t.Fatalf("the program did not run: %v", err)
	}
	want := map[string]string{"cwd": folder, "hook": "blocked", "config": "blocked", "newfile": "writable"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("in a held folder under the mount layer: got %v, want %v", got, want)
	}
}
