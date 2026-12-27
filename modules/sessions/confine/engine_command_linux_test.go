// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The command EngineCommandInFolder builds carries its caller's grants, the ones that have
// a written reason, and nothing else; and the program it starts stands in the held folder,
// reads it, writes the engine's own directory, and reaches nothing a session's tool is
// granted beyond that.
func TestTheEngineCommandRunsInTheHeldFolderWithNoGrantBeyondItsReasons(t *testing.T) {
	RequireLandlock(t, 0)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	engine, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("of-the-folder\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := OpenDirectory(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	shm := filepath.Join("/dev/shm", "olivares-engine-command-"+filepath.Base(folder))
	t.Cleanup(func() { _ = os.Remove(shm) })
	script := `
pwd -P
cat a.txt
t() { if sh -c "$2" >/dev/null 2>&1; then echo "$1=done"; else echo "$1=refused"; fi; }
t engine 'echo x > ` + engine + `/out'
t folder 'echo x > planted'
t etc 'cat /etc/hosts'
t proc 'cat /proc/self/status'
t shm 'echo x > ` + shm + `'
t tmp 'ls /tmp'
`
	cmd, _, err := EngineCommandInFolder(context.Background(), Policy{ReadWrite: []string{engine}, ReadOnly: []string{folder}}, held, "/bin/sh", "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	// What the helper is told to grant.
	var req struct {
		Policy struct {
			ReadWrite, ReadOnly, NoDelete, KeepWritable, Sealed []string
			Devices                                             []struct {
				Path                  string
				Write, Execute, IOCTL bool
			}
			Limits json.RawMessage
		}
	}
	found := false
	for _, arg := range cmd.Args {
		if strings.HasPrefix(arg, "{") && json.Unmarshal([]byte(arg), &req) == nil && len(req.Policy.ReadOnly) > 0 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("the command carries no policy: %q", cmd.Args)
	}
	if !slices.Equal(req.Policy.ReadWrite, []string{engine}) {
		t.Errorf("writable grants = %v, want the caller's alone", req.Policy.ReadWrite)
	}
	for _, path := range req.Policy.ReadOnly {
		if path != folder && engineGrantReasons[path] == "" {
			t.Errorf("the command is granted %s, which neither its caller named nor a reason covers", path)
		}
	}
	if len(req.Policy.Devices) != 1 || req.Policy.Devices[0].Path != "/dev/null" || req.Policy.Devices[0].Execute || req.Policy.Devices[0].IOCTL {
		t.Errorf("devices = %+v, want /dev/null to read and write", req.Policy.Devices)
	}
	if n := len(req.Policy.NoDelete) + len(req.Policy.KeepWritable) + len(req.Policy.Sealed); n != 0 || (len(req.Policy.Limits) > 0 && string(req.Policy.Limits) != "null") {
		t.Errorf("the command carries grants or limits of a session's tool: %+v", req.Policy)
	}
	// What the program finds.
	out, err := cmd.CombinedOutput()
	said := string(out)
	if err != nil {
		t.Fatalf("the command = %v\n%s", err, said)
	}
	for _, want := range []string{folder + "\n", "of-the-folder", "engine=done", "folder=refused", "etc=refused", "proc=refused", "shm=refused", "tmp=refused"} {
		if !strings.Contains(said, want) {
			t.Errorf("want %q in what the command said:\n%s", strings.TrimSpace(want), said)
		}
	}
}

// What a git that goes to a remote reads is named path by path: no directory that holds more.
func TestTheEngineCommandsNetworkReadsAreNotWholeSystemDirectories(t *testing.T) {
	for _, never := range []string{"/", "/etc", "/etc/ssh", "/run", "/run/systemd", "/var", "/var/lib", "/var/lib/sss", "/home", "/root", "/tmp"} {
		if slices.Contains(engineNetworkRead, never) {
			t.Errorf("a git that goes to a remote is granted %s", never)
		}
	}
}
