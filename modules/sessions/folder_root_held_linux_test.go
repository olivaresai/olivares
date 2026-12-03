// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// Once a folder is resolved, a swap of its root's name for a link to the data directory
// changes nothing the resolution reaches: the jail refuses the name, the held root still
// lists the folder that was judged, and its launch handle is no longer where its name says,
// so the confinement helper refuses it.
func TestAHeldRootIsTheFolderThatWasJudged(t *testing.T) {
	n := newSwapNode(t)
	ws, err := n.h.m.resolveLaunchWorkspace(context.Background(), n.tenant, n.refB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ws.close)
	if ws.root == nil || ws.folder == nil {
		t.Fatalf("a resolved launch holds root=%v folder=%v, want both", ws.root, ws.folder)
	}
	if err := os.Rename(n.b, n.b+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(n.data, n.b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(n.b); _ = os.Rename(n.b+".real", n.b) })

	if _, err := ws.jail("", true); !errors.Is(err, errTraversal) {
		t.Errorf("the jail of the swapped root = %v, want errTraversal", err)
	}
	entries, err := listDir(ws.root, ".")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if !slices.Contains(names, "b-only.txt") || slices.Contains(names, "secret-store.key") {
		t.Errorf("the held root lists %v, want folder b's own entries", names)
	}
	if err := coreconfine.ValidateFolderHandle(ws.folder); err == nil {
		t.Error("the helper accepts the launch handle of a folder that moved since it was checked")
	}
	spec := n.h.m.folderChildSpec(ws, false)
	if spec.ConfinementFolder != ws.folder || spec.Dir != ws.rootReal {
		t.Errorf("a folder child is handed folder=%v dir=%q, want the held folder at %q", spec.ConfinementFolder, spec.Dir, ws.rootReal)
	}
}
