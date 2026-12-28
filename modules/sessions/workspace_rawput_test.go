// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// PUT .../files/raw replaces the whole file with the body. These tests hold the three
// ways that lost data: a cut read saved back, «New file» over an existing name, and a
// replace from a stale read.

type rawPutFixture struct {
	h      *harness
	admin  string
	tenant map[string]string
	ref    string
	root   string
}

func newRawPutFixture(t *testing.T, maxRead int) rawPutFixture {
	t.Helper()
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := tenantHdr(h.createOrg(admin, "acme"))
	root := t.TempDir()
	body := map[string]any{"root_path": root, "name": "rawput"}
	if maxRead > 0 {
		body["max_read_bytes"] = maxRead
	}
	r := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, body, tenant)
	if r.code != http.StatusCreated {
		t.Fatalf("register = %d %s", r.code, r.raw)
	}
	return rawPutFixture{h: h, admin: admin, tenant: tenant, ref: r.body["workspace_ref"].(string), root: root}
}

func (f rawPutFixture) read(path string) resp {
	f.h.t.Helper()
	return f.h.do("GET", "/v1/m/sessions/workspaces/"+f.ref+"/files/raw?path="+url.QueryEscape(path), f.admin, f.tenant)
}

func (f rawPutFixture) put(path, body string, hdr map[string]string) resp {
	f.h.t.Helper()
	req := httptest.NewRequest("PUT", "/v1/m/sessions/workspaces/"+f.ref+"/files/raw?path="+url.QueryEscape(path), bytes.NewReader([]byte(body)))
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+f.admin)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	for k, v := range f.tenant {
		req.Header.Set(k, v)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.h.srv.Handler().ServeHTTP(rec, req)
	out := resp{code: rec.Code, raw: rec.Body.String(), header: rec.Header().Clone()}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.body)
	return out
}

func (f rawPutFixture) onDisk(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A file read cut at the folder's read limit and saved back must not become its first part.
func TestRawPutRefusesSavingACutRead(t *testing.T) {
	f := newRawPutFixture(t, 8)
	whole := strings.Repeat("a", 100)
	fixtureWrite(t, f.root, "big.txt", whole)

	read := f.read("big.txt")
	if read.code != http.StatusOK || read.body["truncated"] != true {
		t.Fatalf("read = %d %s, want a cut read that says so", read.code, read.raw)
	}
	etag := read.header.Get("ETag")
	if etag == "" || read.body["etag"] != etag {
		t.Fatalf("read ETag header %q, field %v: want the same version in both", etag, read.body["etag"])
	}
	content := read.body["content"].(string)
	if r := f.put("big.txt", content, map[string]string{"If-Match": etag}); r.code != http.StatusConflict {
		t.Errorf("save of a cut read = %d %s, want 409", r.code, r.raw)
	}
	if got := f.onDisk(t, "big.txt"); got != whole {
		t.Fatalf("the file became %d bytes, want %d", len(got), len(whole))
	}
}

// «New file» with an existing name must not empty that file.
func TestRawPutCreateOnlyRefusesAnExistingFile(t *testing.T) {
	f := newRawPutFixture(t, 0)
	fixtureWrite(t, f.root, "notes.md", "keep me\n")

	r := f.put("notes.md", "", map[string]string{"If-None-Match": "*"})
	if r.code != http.StatusConflict || !strings.Contains(r.raw, "already exists") {
		t.Errorf("create over an existing file = %d %s, want 409 with a sentence", r.code, r.raw)
	}
	if got := f.onDisk(t, "notes.md"); got != "keep me\n" {
		t.Fatalf("the existing file became %q", got)
	}
	if r := f.put("fresh.md", "", map[string]string{"If-None-Match": "*"}); r.code != http.StatusOK || r.body["created"] != true {
		t.Fatalf("create of a new name = %d %s, want 200 created", r.code, r.raw)
	}
}

// A replace from a stale read, or with no precondition over a file this client did not
// write last, must not overwrite what is there now.
func TestRawPutRefusesAStaleReplace(t *testing.T) {
	f := newRawPutFixture(t, 0)
	fixtureWrite(t, f.root, "plan.txt", "v1\n")

	stale := f.read("plan.txt").header.Get("ETag")
	if stale == "" {
		t.Fatal("the read returned no ETag")
	}
	first := f.put("plan.txt", "second writer\n", map[string]string{"If-Match": stale})
	if first.code != http.StatusOK || first.header.Get("ETag") == "" {
		t.Fatalf("replace with the current version = %d %s, want 200 with the new ETag", first.code, first.raw)
	}
	late := f.put("plan.txt", "stale writer\n", map[string]string{"If-Match": stale})
	if late.code != http.StatusPreconditionFailed || late.header.Get("ETag") != first.header.Get("ETag") || late.body["etag"] != first.header.Get("ETag") {
		t.Errorf("stale replace = %d %s ETag %q, want 412 with the current version %q", late.code, late.raw, late.header.Get("ETag"), first.header.Get("ETag"))
	}
	if got := f.onDisk(t, "plan.txt"); got != "second writer\n" {
		t.Fatalf("the stale replace overwrote the file: %q", got)
	}
}

// A move onto an existing name must not replace that file unless the caller names the
// version it replaces.
func TestMoveRefusesReplacingAnExistingFile(t *testing.T) {
	f := newRawPutFixture(t, 0)
	fixtureWrite(t, f.root, "draft.txt", "draft\n")
	fixtureWrite(t, f.root, "final.txt", "final\n")
	move := func(hdr map[string]string) resp {
		t.Helper()
		for k, v := range f.tenant {
			hdr[k] = v
		}
		return f.h.doJSON("POST", "/v1/m/sessions/workspaces/"+f.ref+"/files/move", f.admin, map[string]string{"from": "draft.txt", "to": "final.txt"}, hdr)
	}
	target := f.read("final.txt").header.Get("ETag")
	fixtureWrite(t, f.root, "final.txt", "changed meanwhile\n")
	if r := move(map[string]string{"If-Match": target}); r.code != http.StatusPreconditionFailed {
		t.Errorf("move naming a stale version of the target = %d %s, want 412", r.code, r.raw)
	}
	if got := f.onDisk(t, "final.txt"); got != "changed meanwhile\n" {
		t.Fatalf("the stale move replaced the target: %q", got)
	}
	target = f.read("final.txt").header.Get("ETag")
	if r := move(map[string]string{"If-Match": target}); r.code != http.StatusOK {
		t.Fatalf("explicit replace with the target's version = %d %s, want 200", r.code, r.raw)
	}
	if got := f.onDisk(t, "final.txt"); got != "draft\n" {
		t.Fatalf("the explicit replace left %q", got)
	}
}

// A move that sends If-None-Match: * takes a free name only: it replaces nothing that stands
// at the destination, not even a link that leads nowhere, which a read of it does not find,
// nor a file that came once the request was judged.
func TestMoveOntoAFreeNameOnly(t *testing.T) {
	f := newRawPutFixture(t, 0)
	in := func(name string) string { return filepath.Join(f.root, name) }
	fixtureWrite(t, f.root, "draft.txt", "draft\n")
	fixtureWrite(t, f.root, "file.txt", "theirs\n")
	fixtureWrite(t, f.root, "folder/keep.txt", "keep\n")
	mustNoErr(t, os.Mkdir(in("empty"), 0o755))
	mustNoErr(t, os.Symlink("file.txt", in("link.txt")))
	mustNoErr(t, os.Symlink("nowhere", in("dead.txt")))
	move := func(to string) resp {
		t.Helper()
		hdr := map[string]string{"If-None-Match": "*"}
		maps.Copy(hdr, f.tenant)
		return f.h.doJSON("POST", "/v1/m/sessions/workspaces/"+f.ref+"/files/move", f.admin, map[string]string{"from": "draft.txt", "to": to}, hdr)
	}
	for _, to := range []string{"file.txt", "folder", "empty", "link.txt", "dead.txt"} {
		if r := move(to); r.code != http.StatusConflict {
			t.Errorf("move onto %s = %d %s, want 409", to, r.code, r.raw)
		}
	}
	came := false
	hook := func(op, point string) {
		if op == "folder-move" && point == "destroy" && !came {
			came = true
			fixtureWrite(t, f.root, "late.txt", "late\n")
		}
	}
	holdWindowTestHook.Store(&hook)
	t.Cleanup(func() { holdWindowTestHook.Store(nil) })
	if r := move("late.txt"); !came || r.code != http.StatusConflict {
		t.Errorf("move onto a file that came meanwhile (%v) = %d %s, want 409", came, r.code, r.raw)
	}
	for name, want := range map[string]string{"draft.txt": "draft\n", "file.txt": "theirs\n", "folder/keep.txt": "keep\n", "late.txt": "late\n"} {
		if got := f.onDisk(t, name); got != want {
			t.Errorf("%s holds %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{"link.txt": "file.txt", "dead.txt": "nowhere"} {
		if got, err := os.Readlink(in(name)); err != nil || got != want {
			t.Errorf("%s leads to %q (%v), want %q", name, got, err, want)
		}
	}
	if r := move("draft.txt"); r.code != http.StatusOK {
		t.Errorf("move onto itself = %d %s, want 200", r.code, r.raw)
	}
	if r := move("fresh.txt"); r.code != http.StatusOK || f.onDisk(t, "fresh.txt") != "draft\n" {
		t.Errorf("move onto a free name = %d %s, want 200", r.code, r.raw)
	}
}

// A call that sends no If-Match and no If-None-Match behaves as it did before the
// preconditions existed: a write replaces what is there and a move replaces its target.
func TestNoPreconditionBehavesAsBefore(t *testing.T) {
	f := newRawPutFixture(t, 8)
	fixtureWrite(t, f.root, "plan.txt", "v1\n")
	if r := f.put("plan.txt", "blind\n", nil); r.code != http.StatusOK {
		t.Errorf("write over an existing file with no header = %d %s, want 200", r.code, r.raw)
	}
	if got := f.onDisk(t, "plan.txt"); got != "blind\n" {
		t.Errorf("the write left %q", got)
	}
	fixtureWrite(t, f.root, "big.txt", strings.Repeat("a", 100))
	if r := f.put("big.txt", "short", nil); r.code != http.StatusOK {
		t.Errorf("write over a file past the read limit with no header = %d %s, want 200", r.code, r.raw)
	}
	fixtureWrite(t, f.root, "draft.txt", "draft\n")
	fixtureWrite(t, f.root, "final.txt", "final\n")
	r := f.h.doJSON("POST", "/v1/m/sessions/workspaces/"+f.ref+"/files/move", f.admin, map[string]string{"from": "draft.txt", "to": "final.txt"}, f.tenant)
	if r.code != http.StatusOK || f.onDisk(t, "final.txt") != "draft\n" {
		t.Errorf("move onto an existing name with no header = %d %s, want 200 and the replace", r.code, r.raw)
	}
}

// Reading the current version of a name that turned into a pipe after it was checked must
// not block (it holds the path lock): the open never waits and the descriptor must be regular.
func TestVersionOpenRefusesAPipeWithoutBlocking(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	done := make(chan error, 1)
	go func() {
		f, err := openRegularWithin(held, "pipe")
		if f != nil {
			_ = f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a pipe was opened as a file to version")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("opening a pipe to version it blocked")
	}
}

// Only a regular file is written. A FIFO at the name must be refused at once, not hold the
// write (and the path lock other writers wait on) open; a link the folder's confinement
// did not resolve (it names a missing file outside the folder) must not be followed.
func TestRawPutRefusesANonRegularTarget(t *testing.T) {
	f := newRawPutFixture(t, 0)
	if err := syscall.Mkfifo(filepath.Join(f.root, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "escaped.txt")
	if err := os.Symlink(outside, filepath.Join(f.root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		hdr  map[string]string
	}{
		{"pipe", nil},
		{"pipe", map[string]string{"If-Match": `"0-0-x"`}},
		{"link.txt", nil},
	} {
		done := make(chan resp, 1)
		go func() { done <- f.put(tc.path, "data\n", tc.hdr) }()
		select {
		case r := <-done:
			if r.code != http.StatusConflict || !strings.Contains(r.raw, "regular file") {
				t.Errorf("write to %s %v = %d %s, want 409 naming a regular file", tc.path, tc.hdr, r.code, r.raw)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("write to %s %v blocked", tc.path, tc.hdr)
		}
	}
	if _, err := os.Lstat(outside); err == nil {
		t.Fatal("the write followed the link out of the folder")
	}
	if r := f.put("after.txt", "ok\n", nil); r.code != http.StatusOK {
		t.Fatalf("a later write = %d %s, want 200", r.code, r.raw)
	}
}

// A version is opaque: it carries no hash of the content, because a refused write answers
// with the current version even for a file whose read the DLP posture denies, and a hash
// there would let a writer test guesses at that content offline.
func TestRawPutVersionDoesNotCarryTheContentHash(t *testing.T) {
	f := newRawPutFixture(t, 0)
	content := "short-secret\n"
	fixtureWrite(t, f.root, "denied.txt", content)
	sum := sha256Hex([]byte(content))

	read := f.read("denied.txt")
	refused := f.put("denied.txt", "x", map[string]string{"If-Match": `"stale"`})
	if refused.code != http.StatusPreconditionFailed {
		t.Fatalf("put naming a stale version = %d %s, want 412", refused.code, refused.raw)
	}
	for name, etag := range map[string]string{"read": read.header.Get("ETag"), "412": refused.header.Get("ETag")} {
		if etag == "" || strings.Contains(etag, sum) || strings.Contains(refused.raw, sum) {
			t.Errorf("%s ETag %q carries the content hash %s, want an opaque version", name, etag, sum)
		}
	}
	if a, b := read.header.Get("ETag"), refused.header.Get("ETag"); a != b {
		t.Errorf("one file has two versions: read %q, 412 %q", a, b)
	}
	if again := f.read("denied.txt").header.Get("ETag"); again != read.header.Get("ETag") {
		t.Errorf("version of an unchanged file changed between reads: %q then %q", read.header.Get("ETag"), again)
	}
}
