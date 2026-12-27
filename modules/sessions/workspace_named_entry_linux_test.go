// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A folder's retention period judges a link that a delete or a move names as the link: by
// its own last change, never by what it leads to, and a link that leads nowhere or out of
// the folder is judged like any other.
func TestRetentionJudgesALinkAsTheLink(t *testing.T) {
	t.Parallel()

	root := mustEval(t, t.TempDir())
	outside := outsideFolder(t)
	fixtureWrite(t, root, "data/recent.txt", "changed today")
	now := time.Now()
	old, cutoff := now.Add(-31*24*time.Hour), now.Add(-30*24*time.Hour)
	stamp := unix.NsecToTimespec(old.UnixNano())
	for name, target := range map[string]string{"current": "data", "dead": "missing", "out": outside} {
		link := filepath.Join(root, name)
		entryLink(t, target, link)
		if err := unix.UtimesNanoAt(unix.AT_FDCWD, link, []unix.Timespec{stamp, stamp}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			t.Fatal(err)
		}
	}
	entryLink(t, "data", filepath.Join(root, "fresh"))
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	rule := recordsRule{judged: true, days: 30, cutoff: cutoff}
	for _, name := range []string{"current", "dead", "out"} {
		if err := keptIn(dir, name, rule, nil); err != nil {
			t.Errorf("a link last changed before the period, %s: %v; want it free to go", name, err)
		}
	}
	if err := keptIn(dir, "fresh", rule, nil); !isRetentionErr(err) {
		t.Errorf("a link made inside the period: %v; want it kept", err)
	}
	if err := keptIn(dir, "data", rule, nil); !isRetentionErr(err) {
		t.Errorf("the folder the link leads to, changed inside the period: %v; want it kept", err)
	}
}

func heldEntrySetup(t *testing.T, gate *recordsHoldGate) (*harness, string) {
	t.Helper()
	h := newHarness(t, New(WithHoldGate(gate)))
	return h, h.adminLogin()
}

func heldEntryTenant(t *testing.T, h *harness, admin, prefix string) (map[string]string, func(path string) string) {
	t.Helper()
	tenant := h.createOrg(admin, fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()))
	hdr := tenantHdr(tenant)
	register := func(path string) string {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": path}, hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("register %s = %d %s", path, r.code, r.raw)
		}
		return r.body["workspace_ref"].(string)
	}
	return hdr, register
}

func heldEntryRemove(h *harness, admin string, hdr map[string]string, base, rel string, recursive bool) int {
	q := "?path=" + url.QueryEscape(rel)
	if recursive {
		q += "&recursive=true"
	}
	return h.do(http.MethodDelete, base+"/files"+q, admin, hdr).code
}

func heldEntryMove(h *harness, admin string, hdr map[string]string, base, from, to string) int {
	return h.doJSON(http.MethodPost, base+"/files/move", admin, map[string]string{"from": from, "to": to}, hdr).code
}

// setLinkMtime sets a symbolic link's own times without following it.
func setLinkMtime(t *testing.T, name string, when time.Time) {
	t.Helper()
	ts := []unix.Timespec{unix.NsecToTimespec(when.UnixNano()), unix.NsecToTimespec(when.UnixNano())}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, name, ts, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		t.Fatal(err)
	}
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Error(err)
	}
}

// A link outside a folder registered with a legal hold or retention period that points into
// that folder acts as the link itself: removing or replacing the link leaves the held folder
// untouched, while reaching into the held folder through the link—or touching an entry inside
// the held folder—stays refused.
func TestWorkspaceLinkOutsideHeldFolder(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, policy := range []string{"hold", "retention"} {
		t.Run(policy, func(t *testing.T) {
			t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
			root := mustEval(t, t.TempDir())
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, "held/note.txt", "kept")
			fixtureWrite(t, root, "held/tree/leaf.txt", "kept")
			fixtureWrite(t, root, "incoming.txt", "incoming")
			hdr, register := heldEntryTenant(t, h, admin, "link-held-"+policy)
			outer := "/v1/m/sessions/workspaces/" + register(root)
			inner := register(in("held"))
			switch policy {
			case "hold":
				gate.held, gate.heldRef = true, inner
			case "retention":
				if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+inner, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
					t.Fatalf("PATCH = %d %s", r.code, r.raw)
				}
			}
			old := time.Now().Add(-90 * 24 * time.Hour)
			if err := os.Symlink("held", in("L")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("held/note.txt", in("F")); err != nil {
				t.Fatal(err)
			}
			// A fresh link inside the held folder pointing outside still belongs to the held folder.
			if err := os.Symlink("../incoming.txt", in("held/out-link")); err != nil {
				t.Fatal(err)
			}
			setLinkMtime(t, in("L"), old)
			setLinkMtime(t, in("F"), old)
			if err := os.Chtimes(in("incoming.txt"), old, old); err != nil {
				t.Fatal(err)
			}

			wantStatus(t, "delete L/note.txt (through link into held)", heldEntryRemove(h, admin, hdr, outer, "L/note.txt", false), http.StatusLocked)
			wantStatus(t, "delete L/tree recursive", heldEntryRemove(h, admin, hdr, outer, "L/tree", true), http.StatusLocked)
			wantStatus(t, "move L/note.txt out", heldEntryMove(h, admin, hdr, outer, "L/note.txt", "stolen.txt"), http.StatusLocked)
			wantStatus(t, "move onto L/note.txt", heldEntryMove(h, admin, hdr, outer, "incoming.txt", "L/note.txt"), http.StatusLocked)
			wantStatus(t, "delete held/out-link (link inside held folder)", heldEntryRemove(h, admin, hdr, outer, "held/out-link", false), http.StatusLocked)
			wantStatus(t, "delete held recursive", heldEntryRemove(h, admin, hdr, outer, "held", true), http.StatusLocked)
			wantFile(t, in("held/note.txt"), "kept")
			wantFile(t, in("held/tree/leaf.txt"), "kept")
			wantLink(t, in("held/out-link"), "../incoming.txt")
			wantFile(t, in("incoming.txt"), "incoming")
			wantGone(t, in("stolen.txt"))

			// The links themselves lie outside the held folder: acting on them touches only the links.
			wantStatus(t, "move onto F (link to held file)", heldEntryMove(h, admin, hdr, outer, "incoming.txt", "F"), http.StatusOK)
			wantFile(t, in("F"), "incoming")
			wantStatus(t, "delete L recursive (link to held folder)", heldEntryRemove(h, admin, hdr, outer, "L", true), http.StatusOK)
			wantGone(t, in("L"))
			wantFile(t, in("held/note.txt"), "kept")
			wantFile(t, in("held/tree/leaf.txt"), "kept")
		})
	}
}

// Odd names: each is its own entry beside its twin without the leading or trailing whitespace.
func TestWorkspaceNamedEntryOddNames(t *testing.T) {
	odd := []string{"a.txt\n", "a.txt\t", "a.txt\u00a0", "a.txt\u0085", "\u00a0a.txt", " a.txt", "a.txt ", "a.txt\r"}
	eachEntryDriver(t, func(t *testing.T, f entryFolder) {
		in := func(n string) string { return filepath.Join(f.root, n) }
		for i, name := range odd {
			t.Run(fmt.Sprintf("%d", i), func(t *testing.T) {
				fixtureWrite(t, f.root, "a.txt", "twin")
				fixtureWrite(t, f.root, name, "odd")
				if st, content, _ := f.read(name); st != http.StatusOK || content != "odd" {
					t.Errorf("read %q = %d %q", name, st, content)
				}
				wantStatus(t, fmt.Sprintf("move %q", name), f.move(name, "moved.txt"), http.StatusOK)
				wantFile(t, in("moved.txt"), "odd")
				wantFile(t, in("a.txt"), "twin")
				wantStatus(t, fmt.Sprintf("move back to %q", name), f.move("moved.txt", name), http.StatusOK)
				wantStatus(t, fmt.Sprintf("delete %q", name), f.remove(name, false), http.StatusOK)
				wantGone(t, in(name))
				wantFile(t, in("a.txt"), "twin")
				wantStatus(t, fmt.Sprintf("delete %q again", name), f.remove(name, false), http.StatusNotFound)
				wantFile(t, in("a.txt"), "twin")
			})
		}
		// A file named by a single space, and a directory whose name ends in a space.
		fixtureWrite(t, f.root, " ", "space")
		fixtureWrite(t, f.root, "d /x", "in spaced dir")
		fixtureWrite(t, f.root, "d/x", "in plain dir")
		wantStatus(t, "delete d /x", f.remove("d /x", false), http.StatusOK)
		wantGone(t, in("d /x"))
		wantFile(t, in("d/x"), "in plain dir")
		wantStatus(t, "delete ' '", f.remove(" ", false), http.StatusOK)
		wantGone(t, in(" "))
		wantStatus(t, "delete ' ' when absent", f.remove(" ", false), http.StatusNotFound)
		wantStatus(t, "delete '' (root)", f.remove("", true), http.StatusBadRequest)
		wantStatus(t, "delete '.' (root)", f.remove(".", true), http.StatusBadRequest)
		wantStatus(t, "delete 'd/..' (root)", f.remove("d/..", true), http.StatusBadRequest)
		wantStatus(t, "delete '../x'", f.remove("../x", true), http.StatusForbidden)
		wantFile(t, in("a.txt"), "twin")
	})
}

// Directory symlink loops: the links are entries like any other.
func TestWorkspaceNamedEntrySymlinkLoops(t *testing.T) {
	eachEntryDriver(t, func(t *testing.T, f entryFolder) {
		in := func(n string) string { return filepath.Join(f.root, n) }
		for _, l := range [][2]string{{"self", "self"}, {"a", "b"}, {"b", "a"}, {"real/loop", "."}, {"real/up", ".."}} {
			if l[0] == "real/loop" {
				fixtureWrite(t, f.root, "real/file.txt", "real")
			}
			if err := os.Symlink(l[1], in(l[0])); err != nil {
				t.Fatal(err)
			}
		}
		fixtureWrite(t, f.root, "keep.txt", "keep")
		st := f.remove("self/x", false)
		if st != http.StatusForbidden && st != http.StatusNotFound {
			t.Errorf("delete self/x = %d, want 403 or 404", st)
		}
		wantStatus(t, "move a (2-cycle) to a2", f.move("a", "a2"), http.StatusOK)
		wantLink(t, in("a2"), "b")
		wantStatus(t, "delete self", f.remove("self", false), http.StatusOK)
		wantStatus(t, "delete b recursive", f.remove("b", true), http.StatusOK)
		wantStatus(t, "delete real/up recursive (link to the root)", f.remove("real/up", true), http.StatusOK)
		wantFile(t, in("keep.txt"), "keep")
		wantFile(t, in("real/file.txt"), "real")
		wantStatus(t, "delete real recursive (holds a loop)", f.remove("real", true), http.StatusOK)
		wantGone(t, in("real"))
		wantFile(t, in("keep.txt"), "keep")
	})
}

// Retention: a recursive delete of an old folder that holds a link loop and a link out of the root.
func TestWorkspaceRetentionWalksSymlinkLoopWithoutFollowing(t *testing.T) {
	gate := &recordsHoldGate{}
	root := mustEval(t, t.TempDir())
	in := func(n string) string { return filepath.Join(root, n) }
	out := mustEval(t, t.TempDir())
	fixtureWrite(t, out, "new.txt", "new outside")
	fixtureWrite(t, root, "box/old.txt", "old")
	h, admin := heldEntrySetup(t, gate)
	hdr, register := heldEntryTenant(t, h, admin, "loop-retention")
	ref := register(root)
	base := "/v1/m/sessions/workspaces/" + ref
	if r := h.doJSON(http.MethodPatch, base, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", r.code, r.raw)
	}
	for _, l := range [][2]string{{"box/loop", "."}, {"box/out", out}, {"box/dead", "missing"}} {
		if err := os.Symlink(l[1], in(l[0])); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-90 * 24 * time.Hour)
	for _, n := range []string{"box/loop", "box/out", "box/dead"} {
		setLinkMtime(t, in(n), old)
	}
	for _, n := range []string{"box/old.txt", "box"} {
		if err := os.Chtimes(in(n), old, old); err != nil {
			t.Fatal(err)
		}
	}
	wantStatus(t, "delete old box recursive", heldEntryRemove(h, admin, hdr, base, "box", true), http.StatusOK)
	wantGone(t, in("box"))
	wantFile(t, filepath.Join(out, "new.txt"), "new outside")
}

// Grandparent swapped for a link after the guards (destroy window): nothing is done.
// And the parent moved into a held folder at the destroy window: nothing is done.
func TestWorkspaceDeleteAndMoveSwapsAtDestroyWindow(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, swap := range []string{"grandparent", "into-held", "out-and-back"} {
		for _, call := range []string{"delete", "delete-recursive", "move-from", "move-to"} {
			t.Run(swap+"/"+call, func(t *testing.T) {
				t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
				root := mustEval(t, t.TempDir())
				in := func(n string) string { return filepath.Join(root, n) }
				fixtureWrite(t, root, "g/slot/note.txt", "judged")
				fixtureWrite(t, root, "g/slot/tree/leaf.txt", "judged")
				fixtureWrite(t, root, "decoy/slot/note.txt", "decoy")
				fixtureWrite(t, root, "decoy/slot/tree/leaf.txt", "decoy")
				fixtureWrite(t, root, "held/keep.txt", "held")
				fixtureWrite(t, root, "incoming.txt", "incoming")
				hdr, register := heldEntryTenant(t, h, admin, "swap-"+swap+"-"+call)
				base := "/v1/m/sessions/workspaces/" + register(root)
				gate.held, gate.heldRef = true, register(in("held"))
				swapped := false
				hook := func(op, point string) {
					if swapped || point != "destroy" || (op != "folder-delete" && op != "folder-move") {
						return
					}
					swapped = true
					switch swap {
					case "grandparent":
						mustNoErr(t, os.Rename(in("g"), in("g-judged")))
						mustNoErr(t, os.Symlink("decoy", in("g")))
					case "into-held":
						mustNoErr(t, os.Rename(in("g/slot"), in("held/slot")))
					case "out-and-back":
						mustNoErr(t, os.Rename(in("g/slot"), in("g/slot2")))
						mustNoErr(t, os.Rename(in("g/slot2"), in("g/slot")))
					}
				}
				holdWindowTestHook.Store(&hook)
				t.Cleanup(func() { holdWindowTestHook.Store(nil) })
				var st int
				switch call {
				case "delete":
					st = heldEntryRemove(h, admin, hdr, base, "g/slot/note.txt", false)
				case "delete-recursive":
					st = heldEntryRemove(h, admin, hdr, base, "g/slot/tree", true)
				case "move-from":
					st = heldEntryMove(h, admin, hdr, base, "g/slot/note.txt", "taken.txt")
				case "move-to":
					st = heldEntryMove(h, admin, hdr, base, "incoming.txt", "g/slot/note.txt")
				}
				if !swapped {
					t.Fatal("not swapped")
				}
				wantFile(t, in("decoy/slot/note.txt"), "decoy")
				wantFile(t, in("decoy/slot/tree/leaf.txt"), "decoy")
				wantFile(t, in("held/keep.txt"), "held")
				switch swap {
				case "grandparent":
					wantStatus(t, call, st, http.StatusNotFound)
					wantFile(t, in("g-judged/slot/note.txt"), "judged")
					wantFile(t, in("g-judged/slot/tree/leaf.txt"), "judged")
				case "into-held":
					wantStatus(t, call, st, http.StatusNotFound)
					wantFile(t, in("held/slot/note.txt"), "judged")
					wantFile(t, in("held/slot/tree/leaf.txt"), "judged")
				case "out-and-back":
					wantStatus(t, call, st, http.StatusOK)
					switch call {
					case "delete":
						wantGone(t, in("g/slot/note.txt"))
					case "delete-recursive":
						wantGone(t, in("g/slot/tree"))
					case "move-from":
						wantFile(t, in("taken.txt"), "judged")
					case "move-to":
						wantFile(t, in("g/slot/note.txt"), "incoming")
					}
				}
			})
		}
	}
}

// A concurrent writer keeps swapping the entry's directory for a link to a decoy (in the folder
// and held, or outside it) while delete and move requests run. Whatever they answer, the decoy
// never loses or changes a byte.
func TestWorkspaceDeleteAndMoveRaceSwapStress(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, where := range []string{"in-root-held", "outside"} {
		for _, call := range []string{"delete", "delete-recursive", "move-from", "move-to"} {
			t.Run(where+"/"+call, func(t *testing.T) {
				t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
				root := mustEval(t, t.TempDir())
				in := func(n string) string { return filepath.Join(root, n) }
				decoy, link := in("decoy"), "decoy"
				if where == "outside" {
					decoy = mustEval(t, t.TempDir())
					link = decoy
				}
				fixtureWrite(t, decoy, "note.txt", "decoy")
				fixtureWrite(t, decoy, "tree/leaf.txt", "decoy")
				fixtureWrite(t, root, "slot/note.txt", "judged")
				fixtureWrite(t, root, "slot/tree/leaf.txt", "judged")
				hdr, register := heldEntryTenant(t, h, admin, "race-"+where+"-"+call)
				base := "/v1/m/sessions/workspaces/" + register(root)
				if where == "in-root-held" {
					gate.held, gate.heldRef = true, register(decoy)
				}
				var stop atomic.Bool
				var wg sync.WaitGroup
				var mu sync.Mutex // serializes the swapper's own restore with the checks below
				wg.Add(1)
				go func() {
					defer wg.Done()
					for !stop.Load() {
						mu.Lock()
						_ = os.Rename(in("slot"), in("slot-real"))
						_ = os.Symlink(link, in("slot"))
						mu.Unlock()
						time.Sleep(50 * time.Microsecond)
						mu.Lock()
						_ = os.Remove(in("slot"))
						_ = os.Rename(in("slot-real"), in("slot"))
						if _, err := os.Lstat(in("slot/note.txt")); err != nil {
							_ = os.WriteFile(in("slot/note.txt"), []byte("judged"), 0o644)
						}
						_ = os.MkdirAll(in("slot/tree"), 0o755)
						if _, err := os.Lstat(in("slot/tree/leaf.txt")); err != nil {
							_ = os.WriteFile(in("slot/tree/leaf.txt"), []byte("judged"), 0o644)
						}
						mu.Unlock()
						time.Sleep(30 * time.Microsecond)
					}
				}()
				counts := map[int]int{}
				deadline := time.Now().Add(1500 * time.Millisecond)
				for i := 0; time.Now().Before(deadline); i++ {
					var st int
					switch call {
					case "delete":
						st = heldEntryRemove(h, admin, hdr, base, "slot/note.txt", false)
					case "delete-recursive":
						st = heldEntryRemove(h, admin, hdr, base, "slot/tree", true)
					case "move-from":
						st = heldEntryMove(h, admin, hdr, base, "slot/note.txt", fmt.Sprintf("taken-%d.txt", i))
					case "move-to":
						_ = os.WriteFile(in(fmt.Sprintf("in-%d.txt", i)), []byte("incoming"), 0o644)
						st = heldEntryMove(h, admin, hdr, base, fmt.Sprintf("in-%d.txt", i), "slot/note.txt")
					}
					counts[st]++
					if b, err := os.ReadFile(filepath.Join(decoy, "note.txt")); err != nil || string(b) != "decoy" {
						t.Fatalf("iteration %d (%d): decoy note.txt is %q %v", i, st, b, err)
					}
					if b, err := os.ReadFile(filepath.Join(decoy, "tree/leaf.txt")); err != nil || string(b) != "decoy" {
						t.Fatalf("iteration %d (%d): decoy tree/leaf.txt is %q %v", i, st, b, err)
					}
				}
				stop.Store(true)
				wg.Wait()
				entries, _ := os.ReadDir(decoy)
				if len(entries) != 2 {
					t.Errorf("decoy holds %d entries, want 2", len(entries))
				}
				if call == "move-from" {
					matches, _ := filepath.Glob(in("taken-*.txt"))
					for _, m := range matches {
						if b, _ := os.ReadFile(m); string(b) != "judged" {
							t.Errorf("%s holds %q: a decoy byte was moved", m, b)
						}
					}
				}
				t.Logf("answers: %v", counts)
			})
		}
	}
}

// Move a directory into itself; move onto itself; move with a trailing slash on a link to a dir.
func TestWorkspaceMoveEdges(t *testing.T) {
	eachEntryDriver(t, func(t *testing.T, f entryFolder) {
		in := func(n string) string { return filepath.Join(f.root, n) }
		fixtureWrite(t, f.root, "d/x", "x")
		fixtureWrite(t, f.root, "target/t.txt", "t")
		if err := os.Symlink("target", in("dl")); err != nil {
			t.Fatal(err)
		}
		wantStatus(t, "move d into d/sub", f.move("d", "d/sub"), http.StatusBadRequest)
		wantFile(t, in("d/x"), "x")
		wantStatus(t, "move d onto itself", f.move("d", "./d"), http.StatusOK)
		wantFile(t, in("d/x"), "x")
		wantStatus(t, "move dl/ (trailing slash) to dl2", f.move("dl/", "dl2"), http.StatusOK)
		wantLink(t, in("dl2"), "target")
		wantFile(t, in("target/t.txt"), "t")
		wantStatus(t, "delete dl2/ recursive", f.remove("dl2/", true), http.StatusOK)
		wantGone(t, in("dl2"))
		wantFile(t, in("target/t.txt"), "t")
	})
}

// A delete or move whose directory moved before the act, or a move into a missing
// directory, answers 404 and leaves no mutation audit row for an act that did not happen.
func TestWorkspaceDeleteAndMoveLeaveNoAuditWhenDirectoryMoves(t *testing.T) {
	// Not parallel: it sets the package's hold-window hook.
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, call := range []string{"delete", "delete-recursive", "move-from", "move-to", "move-missing-dir"} {
		t.Run(call, func(t *testing.T) {
			tenant := h.createOrg(admin, fmt.Sprintf("no-audit-%s-%d", call, time.Now().UnixNano()))
			hdr := tenantHdr(tenant)
			root := mustEval(t, t.TempDir())
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, "slot/note.txt", "judged")
			fixtureWrite(t, root, "slot/tree/leaf.txt", "judged")
			fixtureWrite(t, root, "decoy/note.txt", "decoy")
			fixtureWrite(t, root, "incoming.txt", "incoming")
			fixtureWrite(t, root, "control.txt", "control")
			created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, hdr)
			if created.code != http.StatusCreated {
				t.Fatalf("register = %d %s", created.code, created.raw)
			}
			base := "/v1/m/sessions/workspaces/" + created.body["workspace_ref"].(string)

			swapped := false
			if call != "move-missing-dir" {
				hook := func(op, point string) {
					if swapped || point != "destroy" || (op != "folder-delete" && op != "folder-move") {
						return
					}
					swapped = true
					mustNoErr(t, os.Rename(in("slot"), in("slot-judged")))
					mustNoErr(t, os.Symlink("decoy", in("slot")))
				}
				holdWindowTestHook.Store(&hook)
				t.Cleanup(func() { holdWindowTestHook.Store(nil) })
			}

			var st int
			var action string
			switch call {
			case "delete":
				st, action = heldEntryRemove(h, admin, hdr, base, "slot/note.txt", false), "sessions.workspace.delete"
			case "delete-recursive":
				st, action = heldEntryRemove(h, admin, hdr, base, "slot/tree", true), "sessions.workspace.delete-recursive"
			case "move-from":
				st, action = heldEntryMove(h, admin, hdr, base, "slot/note.txt", "taken.txt"), "sessions.workspace.move"
			case "move-to":
				st, action = heldEntryMove(h, admin, hdr, base, "incoming.txt", "slot/note.txt"), "sessions.workspace.move"
			case "move-missing-dir":
				st, action = heldEntryMove(h, admin, hdr, base, "incoming.txt", "no-such-dir/note.txt"), "sessions.workspace.move"
			}
			if call != "move-missing-dir" && !swapped {
				t.Fatal("directory was not swapped")
			}
			wantStatus(t, call, st, http.StatusNotFound)
			if got := acctAuditsOf(t, h.m, tenant, action); len(got) != 0 {
				t.Fatalf("%s left %d audit row(s) for an act that did not happen: %+v", call, len(got), got)
			}

			// Control: a completed mutation still seals one audit row.
			holdWindowTestHook.Store(nil)
			switch action {
			case "sessions.workspace.delete":
				wantStatus(t, "control delete", heldEntryRemove(h, admin, hdr, base, "control.txt", false), http.StatusOK)
			case "sessions.workspace.delete-recursive":
				fixtureWrite(t, root, "control-dir/f.txt", "control")
				wantStatus(t, "control delete-recursive", heldEntryRemove(h, admin, hdr, base, "control-dir", true), http.StatusOK)
			case "sessions.workspace.move":
				wantStatus(t, "control move", heldEntryMove(h, admin, hdr, base, "control.txt", "control-moved.txt"), http.StatusOK)
			}
			if got := acctAuditsOf(t, h.m, tenant, action); len(got) != 1 {
				t.Fatalf("control %s sealed %d audit row(s), want 1", action, len(got))
			}
		})
	}
}
