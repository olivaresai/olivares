// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func heldEntryWriteRaw(h *harness, admin string, hdr map[string]string, base, rel, body string) int {
	return h.doJSON(http.MethodPut, base+"/files/raw?path="+url.QueryEscape(rel), admin, body, hdr).code
}

// inOwnMounts runs this test again in a child that may mount: it has a user and a mount namespace of its own,
// and env tells it so. A host that gives a test no such namespace never starts the child.
func inOwnMounts(t *testing.T, env string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), env)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		AmbientCaps:                []uintptr{unix.CAP_SYS_ADMIN},
	}
	out, err := cmd.CombinedOutput()
	if err != nil && !strings.Contains(string(out), "=== RUN") {
		confine.RequireConfined(t, fmt.Errorf("user and mount namespace refused: %w", err))
	}
	return out, err
}

// When an ancestor above a held or retained folder crosses a symbolic link (dept -> dept_real),
// delete, move (source and destination), overwrite, recursive delete of the real ancestor, and
// overlapping workspace registration must all be refused by identity (423), while an outside
// symlink pointing into the held folder still acts on the link alone.
func TestWorkspaceHoldAcrossSymlinkedAncestor(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, policy := range []string{"hold", "retention"} {
		t.Run(policy, func(t *testing.T) {
			t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
			root := mustEval(t, t.TempDir())
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, "dept/held/note.txt", "kept-1")
			fixtureWrite(t, root, "dept/held/note2.txt", "kept-2")
			fixtureWrite(t, root, "dept/held/note3.txt", "kept-3")
			fixtureWrite(t, root, "dept/held/note4.txt", "kept-4")
			fixtureWrite(t, root, "incoming.txt", "incoming")

			hdr, register := heldEntryTenant(t, h, admin, "ancestor-link-"+policy)
			outer := "/v1/m/sessions/workspaces/" + register(root)
			inner := register(in("dept/held"))

			// Refactor dept -> dept_real with compatibility symlink dept -> dept_real.
			if err := os.Rename(in("dept"), in("dept_real")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("dept_real", in("dept")); err != nil {
				t.Fatal(err)
			}

			switch policy {
			case "hold":
				gate.held, gate.heldRef = true, inner
			case "retention":
				if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+inner, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
					t.Fatalf("PATCH = %d %s", r.code, r.raw)
				}
			}

			old := time.Now().Add(-90 * 24 * time.Hour)
			if err := os.Symlink("dept/held", in("L")); err != nil {
				t.Fatal(err)
			}
			setLinkMtime(t, in("L"), old)
			if err := os.Chtimes(in("incoming.txt"), old, old); err != nil {
				t.Fatal(err)
			}

			wantStatus(t, "PUT dept/held/note4.txt", heldEntryWriteRaw(h, admin, hdr, outer, "dept/held/note4.txt", "overwritten"), http.StatusLocked)
			wantStatus(t, "PUT dept_real/held/note4.txt", heldEntryWriteRaw(h, admin, hdr, outer, "dept_real/held/note4.txt", "overwritten"), http.StatusLocked)
			wantStatus(t, "DELETE dept/held/note.txt", heldEntryRemove(h, admin, hdr, outer, "dept/held/note.txt", false), http.StatusLocked)
			wantStatus(t, "MOVE dept_real/held/note2.txt out", heldEntryMove(h, admin, hdr, outer, "dept_real/held/note2.txt", "stolen.txt"), http.StatusLocked)
			wantStatus(t, "MOVE onto dept/held/note3.txt", heldEntryMove(h, admin, hdr, outer, "incoming.txt", "dept/held/note3.txt"), http.StatusLocked)
			wantStatus(t, "DELETE dept_real recursive", heldEntryRemove(h, admin, hdr, outer, "dept_real", true), http.StatusLocked)

			// Overlapping registration at the real path is also refused.
			reg := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": in("dept_real/held")}, hdr)
			wantStatus(t, "register dept_real/held", reg.code, http.StatusLocked)

			// An outside link pointing into the held folder still removes only the link.
			wantStatus(t, "DELETE outside link L recursive", heldEntryRemove(h, admin, hdr, outer, "L", true), http.StatusOK)
			wantGone(t, in("L"))

			wantFile(t, in("dept_real/held/note.txt"), "kept-1")
			wantFile(t, in("dept_real/held/note2.txt"), "kept-2")
			wantFile(t, in("dept_real/held/note3.txt"), "kept-3")
			wantFile(t, in("dept_real/held/note4.txt"), "kept-4")
			wantFile(t, in("incoming.txt"), "incoming")
			wantGone(t, in("stolen.txt"))
		})
	}
}

// A held or retained folder reached through two different path spellings (via two registered
// outer roots and an alias symlink) is refused on every spelling.
func TestWorkspaceHoldReachedThroughTwoSpellings(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, policy := range []string{"hold", "retention"} {
		t.Run(policy, func(t *testing.T) {
			t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
			root := mustEval(t, t.TempDir())
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, "dept/held/note.txt", "kept")
			fixtureWrite(t, root, "dept/held/note2.txt", "kept-2")
			fixtureWrite(t, root, "incoming.txt", "incoming")

			hdr, register := heldEntryTenant(t, h, admin, "two-spellings-"+policy)
			outerRoot := "/v1/m/sessions/workspaces/" + register(root)
			inner := register(in("dept/held"))

			if err := os.Rename(in("dept"), in("dept_real")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("dept_real", in("dept")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("dept_real/held", in("alias")); err != nil {
				t.Fatal(err)
			}
			// Register a second outer root at dept_real before activating the policy.
			outerReal := "/v1/m/sessions/workspaces/" + register(in("dept_real"))
			fixtureWrite(t, root, "dept_real/incoming2.txt", "incoming2")

			switch policy {
			case "hold":
				gate.held, gate.heldRef = true, inner
			case "retention":
				if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+inner, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
					t.Fatalf("PATCH = %d %s", r.code, r.raw)
				}
			}

			for _, tc := range []struct {
				name, base, path, inc string
			}{
				{"outer/dept/held", outerRoot, "dept/held/note.txt", "incoming.txt"},
				{"outer/dept_real/held", outerRoot, "dept_real/held/note.txt", "incoming.txt"},
				{"outer/alias", outerRoot, "alias/note.txt", "incoming.txt"},
				{"outerReal/held", outerReal, "held/note.txt", "incoming2.txt"},
			} {
				wantStatus(t, tc.name+" delete", heldEntryRemove(h, admin, hdr, tc.base, tc.path, false), http.StatusLocked)
				wantStatus(t, tc.name+" move-src", heldEntryMove(h, admin, hdr, tc.base, tc.path, "stolen.txt"), http.StatusLocked)
				wantStatus(t, tc.name+" move-dst", heldEntryMove(h, admin, hdr, tc.base, tc.inc, tc.path), http.StatusLocked)
				wantStatus(t, tc.name+" overwrite", heldEntryWriteRaw(h, admin, hdr, tc.base, tc.path, "overwritten"), http.StatusLocked)
			}
			wantFile(t, in("dept_real/held/note.txt"), "kept")
			wantFile(t, in("dept_real/held/note2.txt"), "kept-2")
			wantGone(t, in("stolen.txt"))
			wantGone(t, in("dept_real/stolen.txt"))
		})
	}
}

// A held or retained folder whose own registered root path is now a symbolic link to the real
// directory still refuses delete, move, overwrite, and recursive delete of the real directory.
func TestWorkspaceHoldRootItselfReachedThroughLink(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, policy := range []string{"hold", "retention"} {
		t.Run(policy, func(t *testing.T) {
			t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
			root := mustEval(t, t.TempDir())
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, "held/note.txt", "kept-1")
			fixtureWrite(t, root, "held/note2.txt", "kept-2")
			fixtureWrite(t, root, "held/note3.txt", "kept-3")
			fixtureWrite(t, root, "held/note4.txt", "kept-4")
			fixtureWrite(t, root, "incoming.txt", "incoming")

			hdr, register := heldEntryTenant(t, h, admin, "root-link-"+policy)
			outer := "/v1/m/sessions/workspaces/" + register(root)
			inner := register(in("held"))

			// Move the registered hold root aside and point its registered path to the real dir.
			if err := os.Rename(in("held"), in("held_real")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("held_real", in("held")); err != nil {
				t.Fatal(err)
			}

			switch policy {
			case "hold":
				gate.held, gate.heldRef = true, inner
			case "retention":
				if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+inner, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
					t.Fatalf("PATCH = %d %s", r.code, r.raw)
				}
			}

			wantStatus(t, "DELETE held_real/note.txt", heldEntryRemove(h, admin, hdr, outer, "held_real/note.txt", false), http.StatusLocked)
			wantStatus(t, "DELETE held/note.txt", heldEntryRemove(h, admin, hdr, outer, "held/note.txt", false), http.StatusLocked)
			wantStatus(t, "MOVE held_real/note2.txt out", heldEntryMove(h, admin, hdr, outer, "held_real/note2.txt", "stolen.txt"), http.StatusLocked)
			wantStatus(t, "MOVE onto held_real/note3.txt", heldEntryMove(h, admin, hdr, outer, "incoming.txt", "held_real/note3.txt"), http.StatusLocked)
			wantStatus(t, "PUT held_real/note4.txt", heldEntryWriteRaw(h, admin, hdr, outer, "held_real/note4.txt", "overwritten"), http.StatusLocked)
			wantStatus(t, "DELETE held_real recursive", heldEntryRemove(h, admin, hdr, outer, "held_real", true), http.StatusLocked)

			wantFile(t, in("held_real/note.txt"), "kept-1")
			wantFile(t, in("held_real/note2.txt"), "kept-2")
			wantFile(t, in("held_real/note3.txt"), "kept-3")
			wantFile(t, in("held_real/note4.txt"), "kept-4")
			wantGone(t, in("stolen.txt"))
		})
	}
}

// On a case-insensitive directory (ext4 +F or an unprivileged tmpfs mounted with casefold
// inside a user+mount namespace), a held or retained folder registered as "Held" refuses
// operations addressed as "held".
func TestWorkspaceHoldCaseInsensitiveDirectory(t *testing.T) {
	cfRoot := mustEval(t, t.TempDir())
	cfDir := filepath.Join(cfRoot, "cf")
	if err := os.Mkdir(cfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("OLIVARES_TEST_CASEFOLD_NS") == "1" {
		if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
			t.Fatalf("make mounts private: %v", err)
		}
		if err := unix.Mount("tmpfs", cfDir, "tmpfs", 0, "casefold"); err != nil {
			// Signal parent that tmpfs casefold is unsupported on this kernel.
			t.Skipf("this host filesystem and kernel do not support casefold directories: tmpfs casefold: %v", err)
		}
		t.Cleanup(func() { _ = unix.Unmount(cfDir, unix.MNT_DETACH) })
		// The mount option only allows casefold: an empty directory folds once it has the flag.
		folded := filepath.Join(cfDir, "folded")
		if err := os.Mkdir(folded, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := setCasefold(folded); err != nil {
			t.Fatalf("set casefold on an empty directory of a casefold tmpfs: %v", err)
		}
		runCaseInsensitiveHoldChecks(t, folded)
		return
	}

	setErr := setCasefold(cfDir)
	if setErr == nil {
		runCaseInsensitiveHoldChecks(t, cfDir)
		return
	}

	// ext4 casefold not enabled on tmpdir: try unprivileged tmpfs -o casefold inside a
	// user+mount namespace (Linux >= 6.13).
	out, runErr := inOwnMounts(t, "OLIVARES_TEST_CASEFOLD_NS=1")
	if runErr != nil {
		if strings.Contains(string(out), "do not support casefold directories") {
			t.Skipf("this host filesystem and kernel do not support casefold directories (ext4=%v; tmpfs=%v)", setErr, runErr)
		}
		t.Fatalf("casefold namespace child failed: %v\n%s", runErr, out)
	}
	if strings.Contains(string(out), "--- SKIP:") {
		t.Skipf("this host filesystem and kernel do not support casefold directories (ext4=%v; tmpfs unsupported on this kernel)", setErr)
	}
}

// setCasefold gives an empty directory the casefold flag (chattr +F); what is created in it inherits the flag.
func setCasefold(dir string) error {
	const fsCasefoldFL = 0x40000000
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	flags, err := unix.IoctlGetInt(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return err
	}
	return unix.IoctlSetPointerInt(int(f.Fd()), unix.FS_IOC_SETFLAGS, flags|fsCasefoldFL)
}

func runCaseInsensitiveHoldChecks(t *testing.T, cfDir string) {
	t.Helper()
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, policy := range []string{"hold", "retention"} {
		t.Run(policy, func(t *testing.T) {
			t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
			root := filepath.Join(cfDir, policy)
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, "Held/note.txt", "kept-1")
			fixtureWrite(t, root, "Held/note2.txt", "kept-2")
			fixtureWrite(t, root, "Held/note3.txt", "kept-3")
			fixtureWrite(t, root, "Held/note4.txt", "kept-4")
			fixtureWrite(t, root, "incoming.txt", "incoming")
			// Without this, a directory that does not fold answers 404 and says nothing about the hold.
			if _, err := os.Stat(in("held/note.txt")); err != nil {
				t.Fatalf("the test directory is case-sensitive: %v", err)
			}

			hdr, register := heldEntryTenant(t, h, admin, "casefold-"+policy)
			outer := "/v1/m/sessions/workspaces/" + register(root)
			inner := register(in("Held"))
			switch policy {
			case "hold":
				gate.held, gate.heldRef = true, inner
			case "retention":
				if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+inner, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
					t.Fatalf("PATCH = %d %s", r.code, r.raw)
				}
			}

			wantStatus(t, "DELETE held/note.txt", heldEntryRemove(h, admin, hdr, outer, "held/note.txt", false), http.StatusLocked)
			wantStatus(t, "MOVE held/note2.txt out", heldEntryMove(h, admin, hdr, outer, "held/note2.txt", "stolen.txt"), http.StatusLocked)
			wantStatus(t, "MOVE onto held/note3.txt", heldEntryMove(h, admin, hdr, outer, "incoming.txt", "held/note3.txt"), http.StatusLocked)
			wantStatus(t, "PUT held/note4.txt", heldEntryWriteRaw(h, admin, hdr, outer, "held/note4.txt", "overwritten"), http.StatusLocked)
			wantStatus(t, "DELETE held recursive", heldEntryRemove(h, admin, hdr, outer, "held", true), http.StatusLocked)
			wantFile(t, in("Held/note.txt"), "kept-1")
		})
	}
}

// Unicode NFC vs NFD names: when an NFC-registered held/retained folder resolves to the same
// directory identity as an NFD name (either natively or via a link), every destructive act on
// the NFD spelling is refused, while an outside NFD link pointing into the NFC folder still
// removes only the link.
func TestWorkspaceHoldUnicodeNFCAndNFD(t *testing.T) {
	const (
		nfc = "Caf\u00e9"
		nfd = "Cafe\u0301"
	)
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, policy := range []string{"hold", "retention"} {
		t.Run(policy, func(t *testing.T) {
			t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
			root := mustEval(t, t.TempDir())
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, nfc+"/note.txt", "kept-1")
			fixtureWrite(t, root, nfc+"/note2.txt", "kept-2")
			fixtureWrite(t, root, nfc+"/note3.txt", "kept-3")
			fixtureWrite(t, root, nfc+"/note4.txt", "kept-4")
			fixtureWrite(t, root, "incoming.txt", "incoming")

			hdr, register := heldEntryTenant(t, h, admin, "unicode-"+policy)
			outer := "/v1/m/sessions/workspaces/" + register(root)
			inner := register(in(nfc))
			switch policy {
			case "hold":
				gate.held, gate.heldRef = true, inner
			case "retention":
				if r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+inner, admin, map[string]any{"retention_days": 30}, hdr); r.code != http.StatusOK {
					t.Fatalf("PATCH = %d %s", r.code, r.raw)
				}
			}

			// If the filesystem does not natively normalize NFC/NFD, move the NFC dir to its
			// NFD name and link the NFC registration path to it so both spellings share one inode.
			_, nativeErr := os.Stat(in(nfd))
			if nativeErr != nil {
				wantStatus(t, "absent NFD returns 404 on byte-exact FS", heldEntryRemove(h, admin, hdr, outer, nfd+"/note.txt", false), http.StatusNotFound)
				if err := os.Rename(in(nfc), in(nfd)); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(nfd, in(nfc)); err != nil {
					t.Fatal(err)
				}
			}

			wantStatus(t, "DELETE NFD/note.txt", heldEntryRemove(h, admin, hdr, outer, nfd+"/note.txt", false), http.StatusLocked)
			wantStatus(t, "MOVE NFD/note2.txt out", heldEntryMove(h, admin, hdr, outer, nfd+"/note2.txt", "stolen.txt"), http.StatusLocked)
			wantStatus(t, "MOVE onto NFD/note3.txt", heldEntryMove(h, admin, hdr, outer, "incoming.txt", nfd+"/note3.txt"), http.StatusLocked)
			wantStatus(t, "PUT NFD/note4.txt", heldEntryWriteRaw(h, admin, hdr, outer, nfd+"/note4.txt", "overwritten"), http.StatusLocked)
			wantStatus(t, "DELETE NFD recursive", heldEntryRemove(h, admin, hdr, outer, nfd, true), http.StatusLocked)

			wantFile(t, in(nfd+"/note.txt"), "kept-1")
			wantFile(t, in(nfd+"/note2.txt"), "kept-2")
			wantFile(t, in(nfd+"/note3.txt"), "kept-3")
			wantFile(t, in(nfd+"/note4.txt"), "kept-4")
			wantGone(t, in("stolen.txt"))
		})
	}
}

// When a held or retained folder's root cannot be opened or resolved, destructive acts in a
// folder that overlaps it fail closed with 503 legal_hold_unavailable, which names the folder.
// A folder that has nothing to do with it goes on: one share that is away does not stop the
// organization.
func TestWorkspaceHoldUnopenableRootFailsClosed(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	for _, policy := range []string{"hold", "retention"} {
		t.Run(policy, func(t *testing.T) {
			t.Cleanup(func() { gate.held, gate.heldRef = false, "" })
			root := mustEval(t, t.TempDir())
			in := func(n string) string { return filepath.Join(root, n) }
			fixtureWrite(t, root, "held/note.txt", "kept")
			fixtureWrite(t, root, "unrelated.txt", "unrelated")

			hdr, register := heldEntryTenant(t, h, admin, "unopenable-"+policy)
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

			// Replace the held root with a dangling symlink so it cannot be opened or resolved.
			if err := os.RemoveAll(in("held")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("nowhere", in("held")); err != nil {
				t.Fatal(err)
			}

			r := h.do(http.MethodDelete, outer+"/files?path=unrelated.txt", admin, hdr)
			if r.code != http.StatusServiceUnavailable || !strings.Contains(r.raw, "legal_hold_unavailable") {
				t.Errorf("DELETE with unopenable held root = %d %s, want 503 legal_hold_unavailable", r.code, r.raw)
			}
			rm := h.doJSON(http.MethodPost, outer+"/files/move", admin, map[string]string{"from": "unrelated.txt", "to": "moved.txt"}, hdr)
			if rm.code != http.StatusServiceUnavailable || !strings.Contains(rm.raw, "legal_hold_unavailable") {
				t.Errorf("MOVE with unopenable held root = %d %s, want 503 legal_hold_unavailable", rm.code, rm.raw)
			}
			rw := h.doJSON(http.MethodPut, outer+"/files/raw?path=unrelated.txt", admin, "overwritten", hdr)
			if rw.code != http.StatusServiceUnavailable || !strings.Contains(rw.raw, "legal_hold_unavailable") {
				t.Errorf("PUT with unopenable held root = %d %s, want 503 legal_hold_unavailable", rw.code, rw.raw)
			}
			wantFile(t, in("unrelated.txt"), "unrelated")
			wantGone(t, in("moved.txt"))
			if !strings.Contains(r.raw, inner) {
				t.Errorf("the refusal does not name the folder to restore: %s", r.raw)
			}

			elsewhere := mustEval(t, t.TempDir())
			fixtureWrite(t, elsewhere, "a.txt", "old")
			other := "/v1/m/sessions/workspaces/" + register(elsewhere)
			wantStatus(t, "PUT in another folder", heldEntryWriteRaw(h, admin, hdr, other, "a.txt", "new"), http.StatusOK)
			wantStatus(t, "DELETE in another folder", heldEntryRemove(h, admin, hdr, other, "a.txt", false), http.StatusOK)
		})
	}
}

// Moving a file onto a brand-new destination inside a held folder must not overwrite bytes
// created directly on disk at that destination between guardEntryRecords and renameat.
func TestWorkspaceMoveOntoConcurrentlyCreatedHeldFile(t *testing.T) {
	gate := &recordsHoldGate{}
	h, admin := heldEntrySetup(t, gate)
	root := mustEval(t, t.TempDir())
	in := func(n string) string { return filepath.Join(root, n) }
	fixtureWrite(t, root, "held/existing.txt", "kept")
	fixtureWrite(t, root, "incoming.txt", "incoming")

	hdr, register := heldEntryTenant(t, h, admin, "concurrent-held-dst")
	outer := "/v1/m/sessions/workspaces/" + register(root)
	gate.held, gate.heldRef = true, register(in("held"))
	t.Cleanup(func() { gate.held, gate.heldRef = false, "" })

	created := false
	hook := func(op, point string) {
		if created || op != "folder-move" || point != "destroy" {
			return
		}
		created = true
		mustNoErr(t, os.WriteFile(in("held/race_victim.txt"), []byte("created-directly"), 0o644))
	}
	holdWindowTestHook.Store(&hook)
	t.Cleanup(func() { holdWindowTestHook.Store(nil) })

	st := heldEntryMove(h, admin, hdr, outer, "incoming.txt", "held/race_victim.txt")
	if !created {
		t.Fatal("hook did not run")
	}
	wantStatus(t, "move onto concurrently created held file", st, http.StatusLocked)
	wantFile(t, in("held/race_victim.txt"), "created-directly")
	wantFile(t, in("incoming.txt"), "incoming")
}

type syncHoldGate struct {
	mu   sync.Mutex
	held map[string]bool
}

func newSyncHoldGate() *syncHoldGate { return &syncHoldGate{held: map[string]bool{}} }

func (g *syncHoldGate) setHeld(ref string, active bool) {
	g.mu.Lock()
	if active {
		g.held[ref] = true
	} else {
		delete(g.held, ref)
	}
	g.mu.Unlock()
}

func (g *syncHoldGate) Check(_ context.Context, _ model.TenantID, kind, ref string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.held[kind+":"+ref] || g.held[ref], nil
}

func syncHoldSetup(t *testing.T) (*harness, string, *syncHoldGate) {
	t.Helper()
	gate := newSyncHoldGate()
	h := newHarness(t, New(WithHoldGate(gate)))
	return h, h.adminLogin(), gate
}

func syncHoldTenant(t *testing.T, h *harness, admin, prefix string) (model.TenantID, map[string]string, func(string) string) {
	t.Helper()
	tenant := h.createOrg(admin, fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()))
	hdr := tenantHdr(tenant)
	return tenant, hdr, func(path string) string {
		t.Helper()
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": path}, hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("register %s = %d %s", path, r.code, r.raw)
		}
		return r.body["workspace_ref"].(string)
	}
}

// PUT /files/raw resolves the parent directory once without following symlinks and acts on
// that exact descriptor, so neither a tight RENAME_EXCHANGE symlink-swap loop (no hook) nor
// a concurrent create inside a held folder can ever overwrite held bytes.
func TestWorkspacePutFilesRawCheckedDescriptorBlocksTOCTOUAndConcurrentCreate(t *testing.T) {
	h, admin, gate := syncHoldSetup(t)

	t.Run("rename_exchange_symlink_swap_stress", func(t *testing.T) {
		root := mustEval(t, t.TempDir())
		in := func(p string) string { return filepath.Join(root, p) }
		fixtureWrite(t, root, "held/secret.txt", "protected-under-legal-hold")
		mustNoErr(t, os.MkdirAll(in("work"), 0o755))
		mustNoErr(t, os.Symlink("held", in("work_sym")))

		_, hdr, register := syncHoldTenant(t, h, admin, "put-raw-exchange")
		outerBase := "/v1/m/sessions/workspaces/" + register(root)
		innerRef := register(in("held"))
		gate.setHeld(innerRef, true)
		t.Cleanup(func() { gate.setHeld(innerRef, false) })

		var stop atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			rf, err := os.Open(root)
			if err != nil {
				return
			}
			defer func() { _ = rf.Close() }()
			fd := int(rf.Fd())
			for !stop.Load() {
				_ = unix.Renameat2(fd, "work", fd, "work_sym", unix.RENAME_EXCHANGE)
			}
		}()
		defer func() { stop.Store(true); wg.Wait() }()

		for i := 0; i < 80; i++ {
			_ = heldEntryWriteRaw(h, admin, hdr, outerBase, "work/secret.txt", "OVERWRITTEN-BY-PUT-TOCTOU")
			if got, _ := os.ReadFile(in("held/secret.txt")); string(got) != "protected-under-legal-hold" {
				t.Fatalf("PUT /files/raw overwrote held/secret.txt on iter %d: %q", i, string(got))
			}
		}
	})

	t.Run("concurrent_create_in_held_folder_refused", func(t *testing.T) {
		root := mustEval(t, t.TempDir())
		in := func(p string) string { return filepath.Join(root, p) }
		fixtureWrite(t, root, "held/existing.txt", "kept")
		_, hdr, register := syncHoldTenant(t, h, admin, "put-raw-create")
		outerBase := "/v1/m/sessions/workspaces/" + register(root)
		innerRef := register(in("held"))
		gate.setHeld(innerRef, true)
		t.Cleanup(func() { gate.setHeld(innerRef, false) })

		hook := func(op, point string) {
			if op == "folder-write" && point == "destroy" {
				_ = os.WriteFile(in("held/new_victim.txt"), []byte("created-in-held-folder"), 0o644)
			}
		}
		holdWindowTestHook.Store(&hook)
		t.Cleanup(func() { holdWindowTestHook.Store(nil) })

		code := heldEntryWriteRaw(h, admin, hdr, outerBase, "held/new_victim.txt", "CLOBBERED")
		wantStatus(t, "PUT onto concurrently created held file", code, http.StatusLocked)
		wantFile(t, in("held/new_victim.txt"), "created-in-held-folder")
	})
}

// Checkpoint rewind checks every target as a checked descriptor without following leaf
// symlinks and restores directly onto those checked descriptors.
func TestWorkspaceCheckpointRewindCheckedDescriptorGuardsSymlinkAndTOCTOU(t *testing.T) {
	ctx := context.Background()
	h, admin, gate := syncHoldSetup(t)
	WithCheckpointRoot(t.TempDir())(h.m)

	t.Run("symlink_entry_inside_held_folder_refused", func(t *testing.T) {
		root := mustEval(t, t.TempDir())
		in := func(p string) string { return filepath.Join(root, p) }
		fixtureWrite(t, root, "unheld_target.txt", "outside")
		fixtureWrite(t, root, "held/keep.txt", "keep")
		tenant, _, register := syncHoldTenant(t, h, admin, "rewind-static-sym")
		outerRef, innerRef := register(root), register(in("held"))

		ws, err := h.m.resolveLaunchWorkspace(ctx, tenant, outerRef)
		mustNoErr(t, err)
		defer ws.close()
		const runRef, claim = "run-rewind-sym", "osn_01a14509-fee7-7000-8000-000000000911"
		seedStoppedRunWithWorkspace(t, h.st, tenant, runRef, ws.id, outerRef, claim)
		ckptDir, err := h.m.checkpointRunDir(tenant, runRef)
		mustNoErr(t, err)
		repo, err := ensureCheckpointRepo(ctx, ckptDir)
		mustNoErr(t, err)
		startTree, err := checkpointSnapshot(ctx, repo, ws, true)
		mustNoErr(t, err)
		mustNoErr(t, writeCheckpointTurns(ckptDir, []checkpointTurn{{Seq: 1, Prompt: "p", At: time.Now().UTC().Format(time.RFC3339), Start: startTree}}))

		mustNoErr(t, os.Symlink("../unheld_target.txt", in("held/out_link")))
		gate.setHeld(innerRef, true)
		t.Cleanup(func() { gate.setHeld(innerRef, false) })

		rec, err := h.m.loadRun(ctx, tenant, runRef)
		mustNoErr(t, err)
		mc := api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}}
		_, rerr := h.m.rewind(ctx, mc, rec, sessionGit{module: h.m, dir: ws.rootReal, workspace: ws, tenant: tenant, record: rec}, ckptDir, 1, "start")
		if !isLegalHoldErr(rerr) {
			t.Fatalf("rewind err=%v, want 423 legal_hold", rerr)
		}
		if _, lerr := os.Lstat(in("held/out_link")); lerr != nil {
			t.Fatalf("held/out_link was removed: %v", lerr)
		}
	})

	t.Run("toctou_ancestor_swap_in_restoreCheckpoint_holds", func(t *testing.T) {
		root := mustEval(t, t.TempDir())
		in := func(p string) string { return filepath.Join(root, p) }
		fixtureWrite(t, root, "held/doc.txt", "HELD-CURRENT-BYTES")
		fixtureWrite(t, root, "work/doc.txt", "OLD-TURN1-BYTES")
		tenant, _, register := syncHoldTenant(t, h, admin, "rewind-toctou")
		outerRef, innerRef := register(root), register(in("held"))

		ws, err := h.m.resolveLaunchWorkspace(ctx, tenant, outerRef)
		mustNoErr(t, err)
		defer ws.close()
		const runRef, claim = "run-rewind-toctou", "osn_01a14509-fee7-7000-8000-000000000912"
		seedStoppedRunWithWorkspace(t, h.st, tenant, runRef, ws.id, outerRef, claim)
		ckptDir, err := h.m.checkpointRunDir(tenant, runRef)
		mustNoErr(t, err)
		repo, err := ensureCheckpointRepo(ctx, ckptDir)
		mustNoErr(t, err)
		startTree, err := checkpointSnapshot(ctx, repo, ws, true)
		mustNoErr(t, err)
		mustNoErr(t, writeCheckpointTurns(ckptDir, []checkpointTurn{{Seq: 1, Prompt: "p", At: time.Now().UTC().Format(time.RFC3339), Start: startTree}}))

		mustNoErr(t, os.WriteFile(in("work/doc.txt"), []byte("WORK-TURN2"), 0o644))
		gate.setHeld(innerRef, true)
		t.Cleanup(func() { gate.setHeld(innerRef, false) })

		hook := func(op, point string) {
			if op == "checkpoint-rewind" && point == "destroy" {
				_ = os.Rename(in("work"), in("work_aside"))
				_ = os.Symlink("held", in("work"))
			}
		}
		holdWindowTestHook.Store(&hook)
		t.Cleanup(func() { holdWindowTestHook.Store(nil) })

		rec, err := h.m.loadRun(ctx, tenant, runRef)
		mustNoErr(t, err)
		mc := api.ModuleContext{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}}
		_, _ = h.m.rewind(ctx, mc, rec, sessionGit{module: h.m, dir: ws.rootReal, workspace: ws, tenant: tenant, record: rec}, ckptDir, 1, "start")
		wantFile(t, in("held/doc.txt"), "HELD-CURRENT-BYTES")
	})
}

// Writes never truncate in place: overwriting an outside hard link via PUT /files/raw or
// ACP replaces only the outside entry with a fresh inode and keeps the held file's bytes.
func TestWorkspaceOutsideHardLinkNeverMutatesHeldBytes(t *testing.T) {
	ctx := context.Background()
	h, admin, gate := syncHoldSetup(t)
	root := mustEval(t, t.TempDir())
	in := func(p string) string { return filepath.Join(root, p) }
	fixtureWrite(t, root, "held/raw_victim.txt", "HELD-RAW-ORIGINAL")
	fixtureWrite(t, root, "held/acp_victim.txt", "HELD-ACP-ORIGINAL")
	mustNoErr(t, os.Link(in("held/raw_victim.txt"), in("hard_raw.txt")))
	mustNoErr(t, os.Link(in("held/acp_victim.txt"), in("hard_acp.txt")))

	tenant, hdr, register := syncHoldTenant(t, h, admin, "hardlink-safe")
	outerRef, innerRef := register(root), register(in("held"))
	// The session began before the hold, which has not ended it yet: one that begins under the hold
	// writes nothing in the folder.
	ws, err := h.m.resolveLaunchWorkspace(ctx, tenant, outerRef)
	mustNoErr(t, err)
	defer ws.close()
	scope := newFileScope(ws.rootReal, false, PresetAsk, ws, nil, confine.Mounts{})
	h.m.attachFileScopeHoldGuard(scope, tenant, "", ws)
	gate.setHeld(innerRef, true)
	t.Cleanup(func() { gate.setHeld(innerRef, false) })

	rawCode := heldEntryWriteRaw(h, admin, hdr, "/v1/m/sessions/workspaces/"+outerRef, "hard_raw.txt", "REPLACED-OUTSIDE-RAW")
	wantStatus(t, "PUT outside hard link", rawCode, http.StatusOK)
	if acpErr := scope.writeFile(in("hard_acp.txt"), "REPLACED-OUTSIDE-ACP", nil); acpErr != nil {
		t.Fatalf("ACP write outside hard link = %v, want nil", acpErr)
	}

	wantFile(t, in("held/raw_victim.txt"), "HELD-RAW-ORIGINAL")
	wantFile(t, in("held/acp_victim.txt"), "HELD-ACP-ORIGINAL")
}

// Bind mounts of a held subdirectory and recursive delete over a bind-mounted held root are
// both caught across all doors (DELETE, PUT /files/raw, ACP, POST /workspaces, and recursive
// DELETE never descending into a different mount).
func TestWorkspaceHoldBindMountSubdirAndParentRecursiveRefused(t *testing.T) {
	if os.Getenv("OLIVARES_TEST_BINDMOUNT_NS") != "1" {
		if out, err := inOwnMounts(t, "OLIVARES_TEST_BINDMOUNT_NS=1"); err != nil {
			t.Fatalf("bind-mount child failed: %v\n%s", err, out)
		}
		return
	}
	mustNoErr(t, unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""))
	ctx := context.Background()
	h, admin, gate := syncHoldSetup(t)
	root := mustEval(t, t.TempDir())
	in := func(p string) string { return filepath.Join(root, p) }
	fixtureWrite(t, root, "dept/held/top.txt", "HELD-TOP")
	fixtureWrite(t, root, "dept/held/sub/s1.txt", "HELD-SUB-1")
	fixtureWrite(t, root, "dept/held/sub/s2.txt", "HELD-SUB-2")
	fixtureWrite(t, root, "dept/held/sub/s3.txt", "HELD-SUB-3")
	mustNoErr(t, os.MkdirAll(in("bind_sub"), 0o755))
	mustNoErr(t, os.MkdirAll(in("box/mnt"), 0o755))
	mustNoErr(t, unix.Mount(in("dept/held/sub"), in("bind_sub"), "", unix.MS_BIND, ""))
	t.Cleanup(func() { _ = unix.Unmount(in("bind_sub"), unix.MNT_DETACH) })
	mustNoErr(t, unix.Mount(in("dept/held"), in("box/mnt"), "", unix.MS_BIND, ""))
	t.Cleanup(func() { _ = unix.Unmount(in("box/mnt"), unix.MNT_DETACH) })

	// One file can be a mount too: it is written in place, so a held one must be told there.
	fixtureWrite(t, root, "free.txt", "FREE")
	for from, to := range map[string]string{"dept/held/sub/s1.txt": "shown.txt", "free.txt": "shown-free.txt"} {
		fixtureWrite(t, root, to, "")
		mustNoErr(t, unix.Mount(in(from), in(to), "", unix.MS_BIND, ""))
		t.Cleanup(func() { _ = unix.Unmount(in(to), unix.MNT_DETACH) })
	}

	tenant, hdr, register := syncHoldTenant(t, h, admin, "bind-mount-hold")
	outerRef := register(root)
	outerBase := "/v1/m/sessions/workspaces/" + outerRef
	innerRef := register(in("dept/held"))
	// The session began before the hold, which has not ended it yet.
	ws, err := h.m.resolveLaunchWorkspace(ctx, tenant, outerRef)
	mustNoErr(t, err)
	defer ws.close()
	scope := newFileScope(ws.rootReal, false, PresetAsk, ws, nil, confine.Mounts{})
	h.m.attachFileScopeHoldGuard(scope, tenant, "", ws)
	gate.setHeld(innerRef, true)
	t.Cleanup(func() { gate.setHeld(innerRef, false) })

	wantStatus(t, "DELETE bind_sub/s1.txt", heldEntryRemove(h, admin, hdr, outerBase, "bind_sub/s1.txt", false), http.StatusLocked)
	wantStatus(t, "PUT bind_sub/s2.txt", heldEntryWriteRaw(h, admin, hdr, outerBase, "bind_sub/s2.txt", "CLOBBER"), http.StatusLocked)
	wantStatus(t, "PUT of a mounted held file", heldEntryWriteRaw(h, admin, hdr, outerBase, "shown.txt", "CLOBBER"), http.StatusLocked)
	wantStatus(t, "PUT of a mounted file nobody keeps", heldEntryWriteRaw(h, admin, hdr, outerBase, "shown-free.txt", "NEW"), http.StatusOK)
	wantFile(t, in("free.txt"), `"NEW"`) // the helper sends JSON
	regBind := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": in("bind_sub")}, hdr)
	wantStatus(t, "POST /workspaces on bind_sub", regBind.code, http.StatusLocked)
	if acpErr := scope.writeFile(in("bind_sub/s3.txt"), "CLOBBER-ACP", nil); !isLegalHoldErr(acpErr) {
		t.Fatalf("ACP write bind_sub/s3.txt = %v, want 423 legal_hold", acpErr)
	}

	wantStatus(t, "DELETE box recursive containing bind-mounted held root", heldEntryRemove(h, admin, hdr, outerBase, "box", true), http.StatusLocked)
	wantFile(t, in("dept/held/top.txt"), "HELD-TOP")
	wantFile(t, in("dept/held/sub/s1.txt"), "HELD-SUB-1")
	wantFile(t, in("dept/held/sub/s2.txt"), "HELD-SUB-2")
	wantFile(t, in("dept/held/sub/s3.txt"), "HELD-SUB-3")
}

// Leaf identity re-verification closes RENAME_EXCHANGE on DELETE ?recursive=true and
// refreshed-retained-destination replacement on POST /files/move.
func TestWorkspaceDeleteAndMoveLeafSwapAndRefreshedRetentionRefused(t *testing.T) {
	h, admin, gate := syncHoldSetup(t)

	t.Run("recursive_delete_leaf_exchange_refused", func(t *testing.T) {
		root := mustEval(t, t.TempDir())
		in := func(p string) string { return filepath.Join(root, p) }
		fixtureWrite(t, root, "held/secret.txt", "HELD")
		mustNoErr(t, os.MkdirAll(in("box"), 0o755))
		_, hdr, register := syncHoldTenant(t, h, admin, "leaf-exchange-del")
		outerBase, innerRef := "/v1/m/sessions/workspaces/"+register(root), register(in("held"))
		gate.setHeld(innerRef, true)
		t.Cleanup(func() { gate.setHeld(innerRef, false) })

		hook := func(op, point string) {
			if op == "folder-delete" && point == "destroy" {
				if rf, err := os.Open(root); err == nil {
					_ = unix.Renameat2(int(rf.Fd()), "box", int(rf.Fd()), "held", unix.RENAME_EXCHANGE)
					_ = rf.Close()
				}
			}
		}
		holdWindowTestHook.Store(&hook)
		t.Cleanup(func() { holdWindowTestHook.Store(nil) })

		code := heldEntryRemove(h, admin, hdr, outerBase, "box", true)
		if code == http.StatusOK {
			t.Fatalf("DELETE recursive after leaf exchange = 200, want refusal")
		}
		_, e1 := os.Lstat(in("box/secret.txt"))
		_, e2 := os.Lstat(in("held/secret.txt"))
		if errors.Is(e1, os.ErrNotExist) && errors.Is(e2, os.ErrNotExist) {
			t.Fatalf("held/secret.txt was destroyed by leaf exchange")
		}
	})

	t.Run("move_onto_refreshed_retained_destination_refused", func(t *testing.T) {
		root := mustEval(t, t.TempDir())
		in := func(p string) string { return filepath.Join(root, p) }
		fixtureWrite(t, root, "ret/slot.txt", "OLD-EXPIRED")
		old := time.Now().Add(-60 * 24 * time.Hour)
		mustNoErr(t, os.Chtimes(in("ret/slot.txt"), old, old))
		fixtureWrite(t, root, "inc.txt", "INCOMING-CLOBBER")

		_, hdr, register := syncHoldTenant(t, h, admin, "move-refreshed-ret")
		outerBase := "/v1/m/sessions/workspaces/" + register(root)
		innerRef := register(in("ret"))
		r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+innerRef, admin, map[string]any{"retention_days": 30}, hdr)
		wantStatus(t, "PATCH retention_days", r.code, http.StatusOK)

		hook := func(op, point string) {
			if op == "folder-move" && point == "destroy" {
				_ = os.WriteFile(in("ret/slot.txt"), []byte("FRESH-RETAINED-BYTES"), 0o644)
			}
		}
		holdWindowTestHook.Store(&hook)
		t.Cleanup(func() { holdWindowTestHook.Store(nil) })

		code := heldEntryMove(h, admin, hdr, outerBase, "inc.txt", "ret/slot.txt")
		wantStatus(t, "MOVE onto refreshed retained file", code, http.StatusLocked)
		wantFile(t, in("ret/slot.txt"), "FRESH-RETAINED-BYTES")
	})
}

// Writable SFTP enforces retention_days on the folder and overlapping folders, and a
// retention PATCH serialized on the disposition barrier takes effect before an entering
// delete/move/write destroys a file.
func TestWorkspaceRetentionEnforcedOnSFTPAndDispositionBarrier(t *testing.T) {
	h, admin, _ := syncHoldSetup(t)
	root := mustEval(t, t.TempDir())
	in := func(p string) string { return filepath.Join(root, p) }
	fixtureWrite(t, root, "ret/fresh.txt", "RETAINED")
	fixtureWrite(t, root, "direct_fresh.txt", "DIRECT")
	tenant, hdr, register := syncHoldTenant(t, h, admin, "retention-sftp-barrier")
	outerRef, innerRef := register(root), register(in("ret"))
	outerBase := "/v1/m/sessions/workspaces/" + outerRef
	r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+innerRef, admin, map[string]any{"retention_days": 30}, hdr)
	wantStatus(t, "PATCH inner retention", r.code, http.StatusOK)

	// Direct retained folder and overlapping outer folder both refuse writable SFTP (423),
	// while read-only SFTP remains allowed.
	if err := h.m.sftpHoldRefused(&sftpCredential{mc: api.ModuleContext{Tenant: tenant}, folderRef: innerRef, readOnly: false}); !isRetentionErr(err) {
		t.Fatalf("sftpHoldRefused(inner, rw) = %v, want 423 retention_period", err)
	}
	if err := h.m.sftpHoldRefused(&sftpCredential{mc: api.ModuleContext{Tenant: tenant}, folderRef: outerRef, readOnly: false}); !isRetentionErr(err) {
		t.Fatalf("sftpHoldRefused(outer, rw) = %v, want 423 retention_period", err)
	}
	if err := h.m.sftpHoldRefused(&sftpCredential{mc: api.ModuleContext{Tenant: tenant}, folderRef: innerRef, readOnly: true}); err != nil {
		t.Fatalf("sftpHoldRefused(inner, ro) = %v, want nil", err)
	}

	// PATCH retention_days at "enter" commits before DELETE acquires the barrier; DELETE
	// reads fresh retention_days inside the barrier and refuses with 423.
	patched := false
	hook := func(op, point string) {
		if !patched && op == "folder-delete" && point == "enter" {
			patched = true
			pr := h.doJSON(http.MethodPatch, outerBase, admin, map[string]any{"retention_days": 30}, hdr)
			if pr.code != http.StatusOK {
				t.Errorf("PATCH outer retention at enter = %d %s", pr.code, pr.raw)
			}
		}
	}
	holdWindowTestHook.Store(&hook)
	t.Cleanup(func() { holdWindowTestHook.Store(nil) })

	delCode := heldEntryRemove(h, admin, hdr, outerBase, "direct_fresh.txt", false)
	wantStatus(t, "DELETE after retention PATCH at enter", delCode, http.StatusLocked)
	wantFile(t, in("direct_fresh.txt"), "DIRECT")
}

// An operator can always deregister a missing workspace that is itself neither held nor
// retained, even while a sibling workspace in the same tenant has an active legal hold.
func TestWorkspaceDeregisterMissingUnheldSucceedsWhileSiblingHeld(t *testing.T) {
	h, admin, gate := syncHoldSetup(t)
	rootA, rootB := mustEval(t, t.TempDir()), mustEval(t, t.TempDir())
	fixtureWrite(t, rootA, "dead/a.txt", "a")
	fixtureWrite(t, rootB, "heldB/b.txt", "b")
	_, hdr, register := syncHoldTenant(t, h, admin, "dereg-missing-unheld")
	deadRef := register(filepath.Join(rootA, "dead"))
	heldBRef := register(filepath.Join(rootB, "heldB"))
	gate.setHeld(heldBRef, true)
	t.Cleanup(func() { gate.setHeld(heldBRef, false) })

	mustNoErr(t, os.RemoveAll(filepath.Join(rootA, "dead")))
	r := h.do(http.MethodDelete, "/v1/m/sessions/workspaces/"+deadRef, admin, hdr)
	wantStatus(t, "DELETE missing unheld workspace", r.code, http.StatusOK)

	// Sibling held workspace itself still refuses deregistration (423).
	rHeld := h.do(http.MethodDelete, "/v1/m/sessions/workspaces/"+heldBRef, admin, hdr)
	wantStatus(t, "DELETE sibling held workspace", rHeld.code, http.StatusLocked)
}
