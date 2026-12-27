// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// A conditional write holds a lock from its version check to its write, so no other write
// of that path lands in between. These tests hold both sides of it: a slow write of one
// path never makes a write of another path wait, and two writes of one path still take
// turns, so the second is refused instead of overwriting the first.
//
// Nothing here waits for a duration. A slow write is parked at holdWindow's "destroy", where
// it holds its path lock and its place in the disposition barrier, and no store transaction.
// The tests read the waiting from a goroutine dump (parkedOnPathLock), not from a clock.

type writeLockFixture struct {
	rawPutFixture
	entered chan struct{} // one for each write that holds its path lock
	acme    model.TenantID
	wg      *sync.WaitGroup
	release func()
}

// newWriteLockFixture registers one folder in tenant acme and parks the first write that
// holds its path lock until release. Its cleanup releases it and waits for every write
// started with go, before the harness closes the store.
func newWriteLockFixture(t *testing.T) writeLockFixture {
	t.Helper()
	h := newHarness(t, New())
	admin := h.adminLogin()
	acme := h.createOrg(admin, "acme")
	entered, released := make(chan struct{}, 8), make(chan struct{})
	var first atomic.Bool
	hook := func(op, point string) {
		if op != "folder-write" || point != "destroy" {
			return
		}
		entered <- struct{}{}
		if first.CompareAndSwap(false, true) {
			<-released
		}
	}
	holdWindowTestHook.Store(&hook)
	release := sync.OnceFunc(func() { close(released) })
	wg := &sync.WaitGroup{}
	t.Cleanup(func() {
		release()
		wg.Wait()
		holdWindowTestHook.Store(nil)
	})
	return writeLockFixture{
		rawPutFixture: registerFolder(t, h, admin, acme, "slow", t.TempDir()),
		entered:       entered, acme: acme, wg: wg, release: release,
	}
}

// registerFolder registers the directory root as a folder of tenant.
func registerFolder(t *testing.T, h *harness, admin string, tenant model.TenantID, name, root string) rawPutFixture {
	t.Helper()
	hdr := tenantHdr(tenant)
	r := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root, "name": name}, hdr)
	if r.code != http.StatusCreated {
		t.Fatalf("register %s = %d %s", name, r.code, r.raw)
	}
	return rawPutFixture{h: h, admin: admin, tenant: hdr, ref: r.body["workspace_ref"].(string), root: root}
}

// goPut sends a raw write from its own goroutine and hands back the answer.
func (f writeLockFixture) goPut(folder rawPutFixture, path, body string, hdr map[string]string) <-chan resp {
	done := make(chan resp, 1)
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		done <- folder.put(path, body, hdr)
	}()
	return done
}

// parkSlowWrite starts a conditional replace of path and returns once it is parked, holding
// the path lock.
func (f writeLockFixture) parkSlowWrite(t *testing.T, path, etag string) <-chan resp {
	t.Helper()
	done := f.goPut(f.rawPutFixture, path, "A\n", map[string]string{"If-Match": etag})
	select {
	case <-f.entered:
	case r := <-done:
		t.Fatalf("the slow write answered %d %s before it held its path lock", r.code, r.raw)
	}
	return done
}

// parkedOnPathLock reports whether a goroutine is waiting, now, in the sync.Mutex of a
// conditional write's path lock (rawWriteLedger.lock).
func parkedOnPathLock() bool {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	for _, g := range strings.Split(string(buf), "\n\n") {
		header, _, _ := strings.Cut(g, "\n")
		waiting := strings.Contains(header, "[sync.Mutex.Lock") || strings.Contains(header, "[semacquire")
		if waiting && strings.Contains(g, "(*rawWriteLedger).lock(") {
			return true
		}
	}
	return false
}

// pathAbs is the absolute path the write of rel in the folder at root locks.
func pathAbs(t *testing.T, root, rel string) string {
	t.Helper()
	rootReal, _, err := resolveRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	abs, err := resolveBeneath(rootReal, rel, false)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// stripeOf is the stripe a lock of 32 stripes picked by FNV-1a of the absolute path puts
// abs on, as rawWriteLedger did before it locked each path.
func stripeOf(abs string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(abs))
	return h.Sum32() % 32
}

// sameStripeName is a new file name in the folder at root whose path falls on the stripe
// of other: a write there is the one a lock shared by path hash makes wait.
func sameStripeName(t *testing.T, root, other string) string {
	t.Helper()
	want := stripeOf(other)
	for i := range 10000 {
		name := fmt.Sprintf("fast-%d.txt", i)
		if abs := pathAbs(t, root, name); abs != other && stripeOf(abs) == want {
			return name
		}
	}
	t.Fatalf("no file name in %s falls on the stripe of %s", root, other)
	return ""
}

// A slow conditional write of one path, parked with its lock held, must
// not make a conditional write of any other path wait: not in another tenant's folder, not
// in another folder of the same tenant, not in another file of the same folder. Each other
// path is chosen on the slow path's stripe, the case a lock shared by path hash serializes.
func TestRawWriteOfOnePathDoesNotWaitForAnother(t *testing.T) {
	f := newWriteLockFixture(t)
	fixtureWrite(t, f.root, "slow.txt", "v1\n")
	etag := f.read("slow.txt").header.Get("ETag")
	if etag == "" {
		t.Fatal("the read returned no ETag")
	}
	slow := f.parkSlowWrite(t, "slow.txt", etag)
	slowAbs := pathAbs(t, f.root, "slow.txt")

	beta := f.h.createOrg(f.admin, "beta")
	cases := []struct {
		name   string
		folder rawPutFixture
	}{
		{"another tenant's folder", registerFolder(t, f.h, f.admin, beta, "beta-files", t.TempDir())},
		{"another folder of the same tenant", registerFolder(t, f.h, f.admin, f.acme, "acme-other", t.TempDir())},
		{"another file of the same folder", f.rawPutFixture},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name := sameStripeName(t, c.folder.root, slowAbs)
			done := f.goPut(c.folder, name, "fast\n", map[string]string{"If-None-Match": "*"})
			var r resp
		wait:
			for {
				select {
				case r = <-done:
					break wait
				default:
				}
				if parkedOnPathLock() {
					t.Fatalf("the write of %s waits for the path lock that the slow write of %s holds", name, slowAbs)
				}
				time.Sleep(time.Millisecond)
			}
			if r.code != http.StatusOK || r.body["created"] != true {
				t.Fatalf("write of %s = %d %s, want 200 created", name, r.code, r.raw)
			}
			if got := c.folder.onDisk(t, name); got != "fast\n" {
				t.Fatalf("%s holds %q, want the fast write", name, got)
			}
			select {
			case r := <-slow:
				t.Fatalf("the slow write answered %d %s while it was parked", r.code, r.raw)
			default:
			}
		})
	}
}

// Two conditional replaces of one file from the same read still take turns: the second
// waits for the first's lock, and is then refused (412, with the first's version) instead
// of overwriting it. Without the lock the second would reach its own version check while the
// first is parked, which the test reports.
//
// The second write goes through the same folder, or through a folder of another tenant
// registered on the same directory: one file, so one lock whatever tenant asks. A lock keyed
// by tenant as well would let that write pass its check beside the first.
func TestRawWritesOfOnePathStillTakeTurns(t *testing.T) {
	for name, second := range map[string]func(t *testing.T, f writeLockFixture) rawPutFixture{
		"through the same folder": func(_ *testing.T, f writeLockFixture) rawPutFixture { return f.rawPutFixture },
		"through another tenant's folder on the same directory": func(t *testing.T, f writeLockFixture) rawPutFixture {
			return registerFolder(t, f.h, f.admin, f.h.createOrg(f.admin, "beta"), "beta-same-dir", f.root)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newWriteLockFixture(t)
			other := second(t, f)
			fixtureWrite(t, f.root, "shared.txt", "v1\n")
			etag := f.read("shared.txt").header.Get("ETag")
			if etag == "" {
				t.Fatal("the read returned no ETag")
			}
			first := f.parkSlowWrite(t, "shared.txt", etag)
			late := f.goPut(other, "shared.txt", "B\n", map[string]string{"If-Match": etag})
			for !parkedOnPathLock() {
				select {
				case <-f.entered:
					t.Fatal("the second write reached its version check while the first held the file")
				case r := <-late:
					t.Fatalf("the second write answered %d %s while the first held the file", r.code, r.raw)
				default:
				}
				time.Sleep(time.Millisecond)
			}
			f.release()
			won, lost := <-first, <-late
			if won.code != http.StatusOK || won.header.Get("ETag") == "" {
				t.Fatalf("first write = %d %s, want 200 with its new ETag", won.code, won.raw)
			}
			if lost.code != http.StatusPreconditionFailed || lost.header.Get("ETag") != won.header.Get("ETag") {
				t.Fatalf("second write = %d %s ETag %q, want 412 with the first's version %q", lost.code, lost.raw, lost.header.Get("ETag"), won.header.Get("ETag"))
			}
			if got := f.onDisk(t, "shared.txt"); got != "A\n" {
				t.Fatalf("shared.txt holds %q, want the first write", got)
			}
			// Every write answered: no lock is left behind.
			f.h.m.rawWrites.mu.Lock()
			left := len(f.h.m.rawWrites.paths)
			f.h.m.rawWrites.mu.Unlock()
			if left != 0 {
				t.Fatalf("%d path lock(s) left after every write answered, want none", left)
			}
		})
	}
}
