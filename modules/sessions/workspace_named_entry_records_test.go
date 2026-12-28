// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A delete and a move hold the entry's folder from the moment the request is judged. A legal
// hold and a retention period are then asked about the entry in that held folder, never
// about the path again: a folder renamed away, or swapped for a link to old files, between
// the two would answer for other bytes, or for none, while the request still destroys the
// ones it holds.
func TestWorkspaceHoldAndRetentionJudgeTheHeldEntry(t *testing.T) {
	// Not parallel: it sets the package's hold-window hook.
	gate := &recordsHoldGate{}
	h := newHarness(t, New(WithHoldGate(gate)))
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "held-entry")
	hdr := tenantHdr(tenant)
	ctx := context.Background()
	root := mustEval(t, t.TempDir())
	register := func(path string) string {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": path}, hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("register %s = %d %s", path, r.code, r.raw)
		}
		return r.body["workspace_ref"].(string)
	}
	ref := register(root)
	base := "/v1/m/sessions/workspaces/" + ref
	remove := map[string]func(rel string, recursive bool) int{
		"go": func(rel string, recursive bool) int {
			return errStatus(h.m.deleteFile(ctx, tenant, ref, rel, recursive, actorU, actorKindU))
		},
		"http": func(rel string, recursive bool) int {
			q := "?path=" + url.QueryEscape(rel)
			if recursive {
				q += "&recursive=true"
			}
			return h.do(http.MethodDelete, base+"/files"+q, admin, hdr).code
		},
	}
	move := map[string]func(from, to string) int{
		"go": func(from, to string) int {
			return errStatus(h.m.moveFile(ctx, tenant, ref, from, to, nil, actorU, actorKindU))
		},
		"http": func(from, to string) int {
			return h.doJSON(http.MethodPost, base+"/files/move", admin, map[string]string{"from": from, "to": to}, hdr).code
		},
	}
	old := time.Now().Add(-60 * 24 * time.Hour)
	n := 0
	// The retention period comes last: it stays on the folder.
	for _, policy := range []string{"a hold on the folder", "a hold on a folder registered inside it", "a retention period"} {
		for _, swap := range []string{"renamed away", "swapped for a link to old files"} {
			for _, call := range []string{"delete", "delete-recursive", "move-from", "move-to"} {
				for _, way := range []string{"go", "http"} {
					n++
					dir := fmt.Sprintf("case%d", n)
					t.Run(fmt.Sprintf("%s/%s/%s/%s", policy, swap, call, way), func(t *testing.T) {
						in := func(name string) string { return filepath.Join(root, dir, name) }
						fixtureWrite(t, root, dir+"/slot/note.txt", "kept")
						fixtureWrite(t, root, dir+"/slot/tree/leaf.txt", "kept")
						fixtureWrite(t, root, dir+"/decoy/note.txt", "decoy")
						fixtureWrite(t, root, dir+"/decoy/tree/leaf.txt", "decoy")
						fixtureWrite(t, root, dir+"/incoming.txt", "incoming")
						// What the swap leads to, and what a move brings, is older than any period.
						for _, name := range []string{"decoy/tree/leaf.txt", "decoy/tree", "decoy/note.txt", "decoy", "incoming.txt"} {
							if err := os.Chtimes(in(name), old, old); err != nil {
								t.Fatal(err)
							}
						}
						switch policy {
						case "a hold on the folder":
							gate.heldRef, gate.held = ref, true
						case "a hold on a folder registered inside it":
							gate.heldRef, gate.held = register(in("slot")), true
						case "a retention period":
							if r := h.doJSON(http.MethodPatch, base, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
								t.Fatalf("PATCH retention_days = %d %s", r.code, r.raw)
							}
						}
						t.Cleanup(func() { gate.held, gate.heldRef = false, "" })

						swapped := false
						hook := func(op, point string) {
							if swapped || point != "enter" || (op != "folder-delete" && op != "folder-move") {
								return
							}
							swapped = true
							if err := os.Rename(in("slot"), in("slot-moved")); err != nil {
								t.Errorf("swap: %v", err)
							}
							if swap == "swapped for a link to old files" {
								if err := os.Symlink("decoy", in("slot")); err != nil {
									t.Errorf("swap: %v", err)
								}
							}
						}
						holdWindowTestHook.Store(&hook)
						t.Cleanup(func() { holdWindowTestHook.Store(nil) })

						var status int
						switch call {
						case "delete":
							status = remove[way](dir+"/slot/note.txt", false)
						case "delete-recursive":
							status = remove[way](dir+"/slot/tree", true)
						case "move-from":
							status = move[way](dir+"/slot/note.txt", dir+"/taken.txt")
						case "move-to":
							status = move[way](dir+"/incoming.txt", dir+"/slot/note.txt")
						}
						if !swapped {
							t.Fatal("the folder was not swapped: the test proves nothing")
						}
						wantStatus(t, call, status, http.StatusLocked)
						wantFile(t, in("slot-moved/note.txt"), "kept")
						wantFile(t, in("slot-moved/tree/leaf.txt"), "kept")
						wantFile(t, in("incoming.txt"), "incoming")
						wantFile(t, in("decoy/note.txt"), "decoy")
						wantFile(t, in("decoy/tree/leaf.txt"), "decoy")
						wantGone(t, in("taken.txt"))
					})
				}
			}
		}
	}
}

// A folder registered inside the entry a recursive delete names keeps its own files for its
// own period: only that folder's part of the entry is read, through the held entry.
func TestRetentionOfAFolderInsideADeletedEntry(t *testing.T) {
	gate := &recordsHoldGate{}
	h := newHarness(t, New(WithHoldGate(gate)))
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "inner-retention")
	hdr := tenantHdr(tenant)
	root := mustEval(t, t.TempDir())
	fixtureWrite(t, root, "box/inner/new.txt", "kept")
	fixtureWrite(t, root, "box/beside.txt", "beside")
	register := func(path string) string {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": path}, hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("register %s = %d %s", path, r.code, r.raw)
		}
		return "/v1/m/sessions/workspaces/" + r.body["workspace_ref"].(string)
	}
	outer, inner := register(root), register(filepath.Join(root, "box", "inner"))
	if r := h.doJSON(http.MethodPatch, inner, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH retention_days = %d %s", r.code, r.raw)
	}
	removeBox := func() int {
		return h.do(http.MethodDelete, outer+"/files?path=box&recursive=true", admin, hdr).code
	}
	wantStatus(t, "delete box while the inner folder keeps a new file", removeBox(), http.StatusLocked)
	wantFile(t, filepath.Join(root, "box/inner/new.txt"), "kept")
	// The inner folder's files are past its period; a new file beside it is not its own.
	old := time.Now().Add(-60 * 24 * time.Hour)
	for _, name := range []string{"box/inner/new.txt", "box/inner"} {
		if err := os.Chtimes(filepath.Join(root, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	wantStatus(t, "delete box after the inner folder's period", removeBox(), http.StatusOK)
	wantGone(t, filepath.Join(root, "box"))
}
