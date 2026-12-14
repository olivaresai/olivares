// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// The session helper's form of the published engines (1.0.0, 1.0.1): the mount layer as JSON on the
// command line after --mounts-v1, then the policy flags and the program. That is how the published
// 1.0.1 engine starts a tool's probe and its sessions; while an update has replaced the binary at
// its path and the engine still runs, this binary is the helper. It makes the mounts and confines
// the program as asked: the copy is there, the read-only path is read-only, a path outside the
// policy is refused. (Before 1.0.2 took the form again the launch was refused, "unexpected
// confinement argument", and the engine told the person to enable namespaces and Landlock.)
func TestThePublishedEnginesSessionLaunchIsConfinedAsItAsked(t *testing.T) {
	requireLandlock(t)
	folder := t.TempDir()
	outside := t.TempDir()
	guarded := filepath.Join(folder, "guarded")
	dir := filepath.Join(folder, "ssh_config.d")
	for _, d := range []string{guarded, dir} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, state, err := Command(context.Background(), Policy{ReadWrite: []string{folder}}, "/bin/sh", "-c", `
echo "copy=$(cat ssh_config.d/20-published.conf)"
if sh -c 'echo x > guarded/new' 2>/dev/null; then echo "guarded=writable"; else echo "guarded=read-only"; fi
if cat "$OUTSIDE/secret" >/dev/null 2>&1; then echo "outside=read"; else echo "outside=refused"; fi
`)
	if err != nil || state.Mode != ModeLandlock {
		t.Fatalf("Command: %v, %v", state, err)
	}
	cmd.Dir = folder
	cmd.Env = []string{"PATH=/usr/bin:/bin", "OUTSIDE=" + outside}
	layer := coreconfine.Mounts{ReadOnly: []string{guarded}, Copies: []coreconfine.DirCopy{{Path: dir, Files: []coreconfine.FileCopy{{Name: "20-published.conf", Content: []byte("Host published\n")}}}}}
	if err := coreconfine.WrapMounts(cmd, layer); errors.Is(err, coreconfine.ErrMountsUnavailable) {
		RequireConfined(t, err)
	} else if err != nil {
		t.Fatal(err)
	}
	m, ok := coreconfine.CommandMounts(cmd)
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
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the published engine's session launch: %v\n%s", err, out)
	}
	for _, want := range []string{"copy=Host published", "guarded=read-only", "outside=refused"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("want %s; the program saw:\n%s", want, out)
		}
	}
}
