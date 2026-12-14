// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// inPublishedForm rewrites cmd, a helper command with a mount layer on a descriptor, to the form
// the published 1.0.0 and 1.0.1 engines sent: the layer as JSON on the command line after
// --mounts-v1, and no descriptor for it.
func inPublishedForm(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	m, ok := CommandMounts(cmd)
	if !ok || cmd.Args[2] != "--mounts-fd-v1" {
		t.Fatalf("the command carries no mount layer: %q", cmd.Args)
	}
	fd, err := strconv.Atoi(cmd.Args[3])
	if err != nil {
		t.Fatal(err)
	}
	_ = cmd.ExtraFiles[fd-3].Close()
	cmd.ExtraFiles[fd-3] = nil
	payload, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Args = append([]string{cmd.Args[0], HelperArg, "--mounts-v1", string(payload)}, cmd.Args[4:]...)
}

// An engine of a published release (1.0.0, 1.0.1) that still runs while an update replaces the
// binary at its path runs the new binary as its helper, with the mount layer on the command line.
// The helper makes those mounts, as that release's helper made them, and only then starts the
// program: the copy is there and the read-only path is read-only. (1.0.2 refused the form before
// it took it again: "invalid explicit confinement payload", and no program started.)
func TestThePublishedEnginesMountLayerIsMade(t *testing.T) {
	folder := t.TempDir()
	guarded := filepath.Join(folder, "guarded")
	dir := filepath.Join(folder, "ssh_config.d")
	for _, d := range []string{guarded, dir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	requireLandlock(t)
	cmd := exec.Command("/bin/sh", "-c", `
echo "copy=$(cat ssh_config.d/20-published.conf)"
if sh -c 'echo x > guarded/new' 2>/dev/null; then echo "guarded=writable"; else echo "guarded=read-only"; fi
`)
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if _, err := Wrap(cmd, Policy{ReadWrite: []string{folder}, ReadOnly: systemReadOnly, Devices: []Device{{Path: "/dev/null", Write: true}}}); err != nil {
		t.Fatal(err)
	}
	layer := Mounts{ReadOnly: []string{guarded}, Copies: []DirCopy{{Path: dir, Files: []FileCopy{{Name: "20-published.conf", Content: []byte("Host published\n")}}}}}
	if err := WrapMounts(cmd, layer); errors.Is(err, ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	inPublishedForm(t, cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the published engine's launch: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "copy=Host published") || !strings.Contains(string(out), "guarded=read-only") {
		t.Fatalf("the program did not start under the published engine's mounts:\n%s", out)
	}
}
