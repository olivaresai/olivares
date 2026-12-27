// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A folder whose root is swapped for a link once it was judged must give nothing the link
// leads to: every use reaches the folder that was checked, never a name resolved again.

const swapStoreKey = "the store's sealing key"

// swapNode is a data directory holding the store's key, its folder home <data>/workspaces,
// and two folders there: a, and b, whose root someone who may write the folder home renames.
type swapNode struct {
	h          *harness
	admin      string
	tenant     model.TenantID
	data, a, b string
	refA, refB string
}

func newSwapNode(t *testing.T) swapNode {
	t.Helper()
	data := filepath.Join(t.TempDir(), "data")
	home := filepath.Join(data, "workspaces")
	a, b := filepath.Join(home, "a"), filepath.Join(home, "b")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(data, "secret-store.key"), []byte(swapStoreKey), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "b-only.txt"), []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{data}, false), WithFolderHome(home))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "swap")
	register := func(root string) string {
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(tenant))
		ref, _ := r.body["workspace_ref"].(string)
		if r.code != http.StatusCreated || ref == "" {
			t.Fatalf("register %s = %d %s", root, r.code, r.raw)
		}
		return ref
	}
	realA, _ := filepath.EvalSymlinks(a)
	realB, _ := filepath.EvalSymlinks(b)
	realData, _ := filepath.EvalSymlinks(data)
	return swapNode{h: h, admin: admin, tenant: tenant, data: realData, a: realA, b: realB, refA: register(a), refB: register(b)}
}

// The swap lands right after the use check read b's root: the listing and a move through b
// must not reach the data directory.
func TestFolderRootSwappedAfterTheUseCheckIsRefused(t *testing.T) {
	n := newSwapNode(t)
	orig := probeRoot
	t.Cleanup(func() { probeRoot = orig })
	var armed atomic.Bool
	probeRoot = func(root string) (string, fs.FileInfo, error) {
		real, info, err := orig(root)
		if root == n.b && armed.CompareAndSwap(true, false) {
			if e := os.Rename(n.b, n.b+".real"); e != nil {
				t.Errorf("swap: %v", e)
			}
			if e := os.Symlink(n.data, n.b); e != nil {
				t.Errorf("swap: %v", e)
			}
		}
		return real, info, err
	}
	restore := func() {
		_ = os.Remove(n.b)
		_ = os.Rename(n.b+".real", n.b)
	}
	base := "/v1/m/sessions/workspaces/"

	armed.Store(true)
	listed := n.h.do(http.MethodGet, base+n.refB+"/files?path=", n.admin, tenantHdr(n.tenant))
	restore()
	if strings.Contains(listed.raw, "secret-store.key") {
		t.Errorf("listing folder b once its root was swapped after the check = %d %s: the data directory was listed", listed.code, listed.raw)
	}

	armed.Store(true)
	moved := n.h.doJSON(http.MethodPost, base+n.refB+"/files/move", n.admin, map[string]any{"from": "secret-store.key", "to": "workspaces/a/stolen.key"}, tenantHdr(n.tenant))
	restore()
	if got, err := os.ReadFile(filepath.Join(n.a, "stolen.key")); err == nil {
		t.Errorf("moving through folder b once its root was swapped after the check = %d %s: the store's key left the data directory into folder a (%q)", moved.code, moved.raw, got)
	}
	if got, err := os.ReadFile(filepath.Join(n.data, "secret-store.key")); err != nil || string(got) != swapStoreKey {
		t.Errorf("the store's key after the move = %q, %v; want it in place", got, err)
	}
}

// The same with no hook: a real rename loop exchanges b and a link to the data directory
// while the folder is listed, as anyone who may write b's parent can run it.
func TestFolderRootSwapRaceIsNotWon(t *testing.T) {
	n := newSwapNode(t)
	link := n.b + ".link"
	if err := os.Symlink(n.data, link); err != nil {
		t.Fatal(err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE); err != nil {
		t.Skipf("RENAME_EXCHANGE unavailable here: %v", err)
	}
	_ = unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			_ = unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
		}
	}()
	tries, refused, wins := 0, 0, 0
	deadline := time.Now().Add(25 * time.Second)
	var first string
	for time.Now().Before(deadline) && tries < 4000 && wins == 0 {
		tries++
		r := n.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+n.refB+"/files?path=", n.admin, tenantHdr(n.tenant))
		switch {
		case strings.Contains(r.raw, "secret-store.key"):
			wins++
			first = r.raw
		case r.code == http.StatusConflict:
			refused++
		}
	}
	stop.Store(true)
	<-done
	if fi, err := os.Lstat(n.b); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		_ = unix.Renameat2(unix.AT_FDCWD, n.b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
	}
	t.Logf("tries=%d refused_409=%d wins=%d", tries, refused, wins)
	if wins > 0 {
		t.Errorf("a rename loop on folder b's root won the window between the use check and the listing after %d tries: %s", tries, first)
	}
}

// Whatever a rename loop does, a folder's root is held only when it is the folder at that name,
// never what a link put there leads to; and a path that runs through a link never is.
func TestAFolderRootIsNeverHeldThroughALink(t *testing.T) {
	t.Parallel()
	root := mustEval(t, t.TempDir())
	b, link, other := filepath.Join(root, "b"), filepath.Join(root, "b.link"), filepath.Join(root, "other")
	for _, dir := range []string{b, other} {
		mustNoErr(t, os.Mkdir(dir, 0o700))
	}
	mustNoErr(t, os.Symlink(other, link))
	want, err := os.Stat(b)
	mustNoErr(t, err)
	dir, err := os.Open(other)
	mustNoErr(t, err)
	defer dir.Close()
	if err := dirIs(dir, other); err != nil {
		t.Errorf("the folder at its own name: %v", err)
	}
	if err := dirIs(dir, link); !errors.Is(err, errRootChanged) {
		t.Errorf("the folder at a link's name: %v, want errRootChanged", err)
	}

	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_ = unix.Renameat2(unix.AT_FDCWD, b, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
			}
		}
	}()
	held, refused := 0, 0
	for deadline := time.Now().Add(10 * time.Second); held+refused < 50000 && time.Now().Before(deadline) && !t.Failed(); {
		root, err := openRoot(b)
		if err != nil {
			refused++
			continue
		}
		held++
		if got, err := root.Stat("."); err != nil || !os.SameFile(got, want) {
			t.Errorf("after %d tries the root held at b is %v, %v: not b", held+refused, got, err)
		}
		_ = root.Close()
	}
	close(stop)
	<-done
	t.Logf("held %d, refused %d", held, refused)
}

// terminalSwapNode is a folder b outside the data directory, and Ana's terminal home with a
// note in it, inside the protected data directory.
func terminalSwapNode(t *testing.T) (*Module, model.TenantID, workspaceDTO, string, string) {
	t.Helper()
	data := t.TempDir()
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{data}, false))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	b := filepath.Join(t.TempDir(), "b")
	if err := os.Mkdir(b, 0o700); err != nil {
		t.Fatal(err)
	}
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: b})
	realB, err := filepath.EvalSymlinks(b)
	if err != nil {
		t.Fatal(err)
	}
	anaHome, err := m.personHome(tenant, terminalWho{Actor: "user:ana", Kind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(anaHome, "note"), []byte("ana-private"), 0o600); err != nil {
		t.Fatal(err)
	}
	return m, tenant, folder, realB, anaHome
}

// A terminal's folder swapped for a link to another person's home right after the use check:
// Luis's shell must not run in Ana's home.
func TestTerminalInAFolderSwappedAfterTheUseCheckIsRefused(t *testing.T) {
	m, tenant, folder, realB, anaHome := terminalSwapNode(t)
	orig := probeRoot
	t.Cleanup(func() { probeRoot = orig })
	var armed atomic.Bool
	armed.Store(true)
	probeRoot = func(root string) (string, fs.FileInfo, error) {
		real, info, err := orig(root)
		if root == realB && armed.CompareAndSwap(true, false) {
			_ = os.Rename(realB, realB+".real")
			_ = os.Symlink(anaHome, realB)
		}
		return real, info, err
	}
	term, err := m.startTerminal(context.Background(), tenant, folder.WorkspaceRef, terminalWho{Actor: "user:luis", Kind: model.ActorUser}, 24, 80)
	if err != nil {
		t.Logf("terminal refused: %v", err)
		return
	}
	t.Cleanup(func() { term.close("test") })
	if got := shellSays(t, term, "luisreadsana", `$(cat note 2>/dev/null; echo :$?)`); strings.HasPrefix(got, "ana-private") {
		t.Errorf("Luis's terminal on folder b, its root swapped after the check, runs in Ana's home and reads her note: %q", got)
	}
	if got := shellSays(t, term, "luiswritesana", `$(echo x > `+anaHome+`/planted 2>/dev/null; echo $?)`); got == "0" {
		t.Errorf("Luis's terminal wrote into Ana's home")
	}
}

// The swap lands once the launch was resolved, between the check and the confinement
// helper's grant: the child must not be granted, or started in, what the name leads to now.
func TestAFolderSwappedAfterItsLaunchWasResolvedIsNotWhereTheChildRuns(t *testing.T) {
	confine.RequireLandlock(t, 0)
	m, tenant, folder, realB, anaHome := terminalSwapNode(t)
	luisHome, err := m.personHome(tenant, terminalWho{Actor: "user:luis", Kind: model.ActorUser})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.resolveLaunchWorkspace(context.Background(), tenant, folder.WorkspaceRef)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ws.close)
	if err := os.Rename(realB, realB+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(anaHome, realB); err != nil {
		t.Fatal(err)
	}
	spec := m.terminalSpec(ws, luisHome)
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `pwd; cat note 2>/dev/null && echo READ-ANA; echo x > planted 2>/dev/null && echo WROTE-ANA; true`}
	proc, err := NewProcRunner().Launch(context.Background(), spec)
	if err != nil {
		t.Logf("launch refused: %v", err)
	} else {
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		_, _ = proc.Wait()
		t.Logf("child said:\n%s", out.String())
		if strings.Contains(out.String(), "READ-ANA") || strings.Contains(out.String(), "ana-private") {
			t.Errorf("the child of folder b, its root swapped after the launch was resolved, read Ana's note:\n%s", out.String())
		}
		if strings.Contains(out.String(), "WROTE-ANA") {
			t.Errorf("the child of folder b, its root swapped after the launch was resolved, wrote into Ana's home:\n%s", out.String())
		}
	}
	if _, err := os.Lstat(filepath.Join(anaHome, "planted")); err == nil {
		t.Error("a file was planted in Ana's home")
	}
}
