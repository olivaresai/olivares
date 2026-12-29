// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A delete and a move act on the directory entry the request names. A symbolic link is the
// link, never the file or the folder it leads to, and a name is the name as it was given: a
// leading or trailing space is part of it. Every case runs through the module's own methods
// and through the HTTP routes the console and a client call.

// entryFolder is one registered folder as a test drives it. Each call answers the HTTP
// status the route answers (200 for a call that succeeded).
type entryFolder struct {
	root   string
	remove func(rel string, recursive bool) int
	move   func(from, to string) int
	// moveIf is move with If-Match; etag is the version a refusal answers, "" for none.
	moveIf func(from, to, ifMatch string) (status int, etag string)
	// etag is the version a read of rel answers.
	etag func(rel string) string
	read func(rel string) (status int, content, path string)
	stat func(rel string) (status int, name string)
}

// entryDriver registers a folder at root and returns its calls.
type entryDriver func(t *testing.T, root string) entryFolder

func errStatus(err error) int {
	var re *runErr
	var ve *versionErr
	switch {
	case err == nil:
		return http.StatusOK
	case errors.As(err, &re):
		return re.status
	case errors.As(err, &ve):
		return ve.status
	}
	return -1
}

// entryDrivers are the two ways in: the module's methods and the HTTP routes.
func entryDrivers(t *testing.T) map[string]entryDriver {
	t.Helper()
	m, _, tenant, _ := newRuntimeHarness(t)
	ctx := context.Background()
	h := newHarness(t, New())
	admin := h.adminLogin()
	org := h.createOrg(admin, "named-entry")
	return map[string]entryDriver{
		"go": func(t *testing.T, root string) entryFolder {
			ref := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: root}).WorkspaceRef
			return entryFolder{
				root: root,
				remove: func(rel string, recursive bool) int {
					return errStatus(m.deleteFile(ctx, tenant, ref, rel, recursive, actorU, actorKindU))
				},
				move: func(from, to string) int {
					return errStatus(m.moveFile(ctx, tenant, ref, from, to, nil, actorU, actorKindU))
				},
				moveIf: func(from, to, ifMatch string) (int, string) {
					err := m.moveFile(ctx, tenant, ref, from, to, &writeCondition{ifMatch: ifMatch}, actorU, actorKindU)
					var refused *versionErr
					if errors.As(err, &refused) {
						return refused.status, refused.etag
					}
					return errStatus(err), ""
				},
				etag: func(rel string) string {
					out, err := m.readFile(ctx, tenant, ref, rel, actorU, actorKindU)
					if err != nil || out.ETag == "" {
						t.Fatalf("read %q for its version: %q %v", rel, out.ETag, err)
					}
					return out.ETag
				},
				read: func(rel string) (int, string, string) {
					out, err := m.readFile(ctx, tenant, ref, rel, actorU, actorKindU)
					return errStatus(err), out.Content, out.Path
				},
				stat: func(rel string) (int, string) {
					out, err := m.statFile(ctx, tenant, ref, rel, actorU, actorKindU)
					return errStatus(err), out.Name
				},
			}
		},
		"http": func(t *testing.T, root string) entryFolder {
			hdr := tenantHdr(org)
			created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, hdr)
			if created.code != http.StatusCreated {
				t.Fatalf("register = %d %s", created.code, created.raw)
			}
			base := "/v1/m/sessions/workspaces/" + created.body["workspace_ref"].(string)
			return entryFolder{
				root: root,
				remove: func(rel string, recursive bool) int {
					q := "?path=" + url.QueryEscape(rel)
					if recursive {
						q += "&recursive=true"
					}
					return h.do(http.MethodDelete, base+"/files"+q, admin, hdr).code
				},
				move: func(from, to string) int {
					return h.doJSON(http.MethodPost, base+"/files/move", admin, map[string]string{"from": from, "to": to}, hdr).code
				},
				moveIf: func(from, to, ifMatch string) (int, string) {
					withMatch := map[string]string{"If-Match": ifMatch}
					for k, v := range hdr {
						withMatch[k] = v
					}
					r := h.doJSON(http.MethodPost, base+"/files/move", admin, map[string]string{"from": from, "to": to}, withMatch)
					return r.code, r.header.Get("ETag")
				},
				etag: func(rel string) string {
					r := h.do(http.MethodGet, base+"/files/raw?path="+url.QueryEscape(rel), admin, hdr)
					if r.code != http.StatusOK || r.header.Get("ETag") == "" {
						t.Fatalf("read %q for its version = %d %s", rel, r.code, r.raw)
					}
					return r.header.Get("ETag")
				},
				read: func(rel string) (int, string, string) {
					r := h.do(http.MethodGet, base+"/files/raw?path="+url.QueryEscape(rel), admin, hdr)
					content, _ := r.body["content"].(string)
					path, _ := r.body["path"].(string)
					return r.code, content, path
				},
				stat: func(rel string) (int, string) {
					r := h.do(http.MethodGet, base+"/files/stat?path="+url.QueryEscape(rel), admin, hdr)
					name, _ := r.body["name"].(string)
					return r.code, name
				},
			}
		},
	}
}

// eachEntryDriver runs test once per way in, each on a new folder.
func eachEntryDriver(t *testing.T, test func(t *testing.T, f entryFolder)) {
	t.Helper()
	for name, driver := range entryDrivers(t) {
		t.Run(name, func(t *testing.T) {
			test(t, driver(t, mustEval(t, t.TempDir())))
		})
	}
}

func entryLink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// wantFile fails unless name is a regular file (not a link) holding content.
func wantFile(t *testing.T, name, content string) {
	t.Helper()
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		t.Errorf("%s: want a regular file, got %v %v", name, info, err)
		return
	}
	if got, err := os.ReadFile(name); err != nil || string(got) != content {
		t.Errorf("%s holds %q (%v), want %q", name, got, err, content)
	}
}

// wantLink fails unless name is a symbolic link to target.
func wantLink(t *testing.T, name, target string) {
	t.Helper()
	if got, err := os.Readlink(name); err != nil || got != target {
		t.Errorf("%s: want a link to %q, got %q %v", name, target, got, err)
	}
}

// wantGone fails unless no entry is named name.
func wantGone(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s: want no entry, got %v", name, err)
	}
}

func wantStatus(t *testing.T, what string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %d, want %d", what, got, want)
	}
}

// outsideFolder is a directory outside every registered folder, holding secret.txt.
func outsideFolder(t *testing.T) string {
	t.Helper()
	dir := mustEval(t, t.TempDir())
	fixtureWrite(t, dir, "secret.txt", "outside")
	return dir
}

func TestWorkspaceDeleteRemovesTheLinkNotItsTarget(t *testing.T) {
	eachEntryDriver(t, func(t *testing.T, f entryFolder) {
		in := func(name string) string { return filepath.Join(f.root, name) }
		outside := outsideFolder(t)
		fixtureWrite(t, f.root, "2026.log", "important-2026-data\n")
		fixtureWrite(t, f.root, "data/a.txt", "a")
		fixtureWrite(t, f.root, "data/sub/b.txt", "b")
		fixtureWrite(t, f.root, "kept/c.txt", "c")
		entryLink(t, "2026.log", in("latest.log"))
		entryLink(t, "data", in("current"))
		entryLink(t, "kept", in("current-plain"))
		entryLink(t, "missing", in("dead"))
		entryLink(t, filepath.Join(outside, "secret.txt"), in("out"))
		entryLink(t, outside, in("outdir"))

		// A real folder that holds links, removed with everything in it: each link goes as
		// a link, and nothing it leads to, in the folder or out of it, is touched.
		fixtureWrite(t, f.root, "tree/leaf.txt", "leaf")
		fixtureWrite(t, f.root, "tree/deep/more.txt", "more")
		entryLink(t, "../2026.log", in("tree/to-file"))
		entryLink(t, "../data", in("tree/to-folder"))
		entryLink(t, "missing", in("tree/to-nothing"))
		entryLink(t, filepath.Join(outside, "secret.txt"), in("tree/deep/to-outside-file"))
		entryLink(t, outside, in("tree/deep/to-outside-folder"))
		wantStatus(t, "delete tree, recursive", f.remove("tree", true), http.StatusOK)
		wantGone(t, in("tree"))
		wantFile(t, in("2026.log"), "important-2026-data\n")
		wantFile(t, in("data/a.txt"), "a")
		wantFile(t, in("data/sub/b.txt"), "b")
		wantFile(t, filepath.Join(outside, "secret.txt"), "outside")
		if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
			t.Errorf("the folder outside changed: %v %v", entries, err)
		}

		// A link to a file.
		wantStatus(t, "delete latest.log", f.remove("latest.log", false), http.StatusOK)
		wantGone(t, in("latest.log"))
		wantFile(t, in("2026.log"), "important-2026-data\n")

		// A link to a folder, with and without recursive: the link alone.
		wantStatus(t, "delete current, recursive", f.remove("current", true), http.StatusOK)
		wantGone(t, in("current"))
		wantFile(t, in("data/a.txt"), "a")
		wantFile(t, in("data/sub/b.txt"), "b")
		wantStatus(t, "delete current-plain", f.remove("current-plain", false), http.StatusOK)
		wantGone(t, in("current-plain"))
		wantFile(t, in("kept/c.txt"), "c")

		// A link that leads nowhere is an entry like any other.
		wantStatus(t, "delete dead", f.remove("dead", false), http.StatusOK)
		wantGone(t, in("dead"))

		// A link that leads out of the folder: reading through it stays refused, a path
		// through it stays refused, and removing the link touches nothing outside.
		status, content, _ := f.read("out")
		if status != http.StatusForbidden || content != "" {
			t.Errorf("read out = %d %q, want 403 and no content", status, content)
		}
		wantStatus(t, "delete outdir/secret.txt", f.remove("outdir/secret.txt", false), http.StatusForbidden)
		wantStatus(t, "delete out", f.remove("out", false), http.StatusOK)
		wantGone(t, in("out"))
		wantStatus(t, "delete outdir, recursive", f.remove("outdir", true), http.StatusOK)
		wantGone(t, in("outdir"))
		wantFile(t, filepath.Join(outside, "secret.txt"), "outside")

		// What was refused before is refused still.
		wantStatus(t, "delete the root", f.remove(".", true), http.StatusBadRequest)
		wantStatus(t, "delete ../x", f.remove("../x", false), http.StatusForbidden)
		wantStatus(t, "delete /etc/passwd", f.remove("/etc/passwd", false), http.StatusForbidden)
		wantStatus(t, "delete a NUL name", f.remove("a\x00b", false), http.StatusForbidden)
		wantStatus(t, "delete a missing name", f.remove("nothing-here", false), http.StatusNotFound)
		wantStatus(t, "delete below a missing folder", f.remove("no-folder/x", false), http.StatusNotFound)
		wantStatus(t, "delete below a file", f.remove("2026.log/x", false), http.StatusForbidden)
	})
}

func TestWorkspaceMoveMovesTheLinkNotItsTarget(t *testing.T) {
	eachEntryDriver(t, func(t *testing.T, f entryFolder) {
		in := func(name string) string { return filepath.Join(f.root, name) }
		outside := outsideFolder(t)
		fixtureWrite(t, f.root, "2026.log", "important-2026-data\n")
		fixtureWrite(t, f.root, "data/a.txt", "a")
		fixtureWrite(t, f.root, "sub/keep.txt", "keep")
		entryLink(t, "2026.log", in("latest.log"))
		entryLink(t, "data", in("current"))
		entryLink(t, "missing", in("dead"))
		entryLink(t, filepath.Join(outside, "secret.txt"), in("out"))

		// A link to a file, renamed in its folder.
		wantStatus(t, "move latest.log", f.move("latest.log", "renamed.log"), http.StatusOK)
		wantGone(t, in("latest.log"))
		wantLink(t, in("renamed.log"), "2026.log")
		wantFile(t, in("2026.log"), "important-2026-data\n")

		// A link to a folder, moved into another folder: the link moves, as it is.
		wantStatus(t, "move current", f.move("current", "sub/current"), http.StatusOK)
		wantGone(t, in("current"))
		wantLink(t, in("sub/current"), "data")
		wantFile(t, in("data/a.txt"), "a")

		// A link that leads nowhere, and one that leads out of the folder.
		wantStatus(t, "move dead", f.move("dead", "sub/dead"), http.StatusOK)
		wantGone(t, in("dead"))
		wantLink(t, in("sub/dead"), "missing")
		wantStatus(t, "move out", f.move("out", "out-renamed"), http.StatusOK)
		wantGone(t, in("out"))
		wantLink(t, in("out-renamed"), filepath.Join(outside, "secret.txt"))
		wantFile(t, filepath.Join(outside, "secret.txt"), "outside")

		// A move onto a link replaces the link, as rename(2) does: nothing is written
		// through it, inside the folder or out of it.
		fixtureWrite(t, f.root, "target.txt", "target")
		fixtureWrite(t, f.root, "new.txt", "new")
		fixtureWrite(t, f.root, "newer.txt", "newer")
		entryLink(t, "target.txt", in("alias.txt"))
		wantStatus(t, "move onto a link", f.move("new.txt", "alias.txt"), http.StatusOK)
		wantFile(t, in("alias.txt"), "new")
		wantFile(t, in("target.txt"), "target")
		wantStatus(t, "move onto a link that leads out", f.move("newer.txt", "out-renamed"), http.StatusOK)
		wantFile(t, in("out-renamed"), "newer")
		wantFile(t, filepath.Join(outside, "secret.txt"), "outside")

		// Through a folder that is a link out of the folder: refused at both ends.
		entryLink(t, outside, in("outdir"))
		wantStatus(t, "move from below a link out", f.move("outdir/secret.txt", "stolen.txt"), http.StatusForbidden)
		wantStatus(t, "move to below a link out", f.move("target.txt", "outdir/planted.txt"), http.StatusForbidden)
		wantGone(t, in("stolen.txt"))
		wantGone(t, filepath.Join(outside, "planted.txt"))
		wantFile(t, in("target.txt"), "target")
		wantFile(t, filepath.Join(outside, "secret.txt"), "outside")

		wantStatus(t, "move the root", f.move(".", "x"), http.StatusBadRequest)
		wantStatus(t, "move onto the root", f.move("target.txt", "."), http.StatusBadRequest)
		wantStatus(t, "move a missing name", f.move("nothing-here", "x"), http.StatusNotFound)
		wantStatus(t, "move into a missing folder", f.move("target.txt", "no-folder/x"), http.StatusNotFound)
		wantStatus(t, "move to below a link that leads nowhere", f.move("target.txt", "sub/dead/x"), http.StatusNotFound)
		wantGone(t, in("sub/missing"))
		wantStatus(t, "move to below a file", f.move("target.txt", "2026.log/x"), http.StatusForbidden)
		wantStatus(t, "move from below a file", f.move("2026.log/x", "y"), http.StatusForbidden)
		wantFile(t, in("target.txt"), "target")
		wantStatus(t, "move out of the folder", f.move("target.txt", "../x"), http.StatusForbidden)
	})
}

func TestWorkspaceNamesWithSpacesAreTakenAsGiven(t *testing.T) {
	eachEntryDriver(t, func(t *testing.T, f entryFolder) {
		in := func(name string) string { return filepath.Join(f.root, name) }
		fixtureWrite(t, f.root, "a.txt", "real-a")
		fixtureWrite(t, f.root, "a.txt ", "trailing-space-a")
		fixtureWrite(t, f.root, "b.txt", "real-b")
		fixtureWrite(t, f.root, " b.txt", "leading-space-b")
		fixtureWrite(t, f.root, "c.txt", "real-c")
		fixtureWrite(t, f.root, "c.txt ", "trailing-space-c")
		fixtureWrite(t, f.root, "only.txt", "only")
		fixtureWrite(t, f.root, "plain.txt", "plain")

		// A read and a stat answer for the name asked, and say that name.
		status, content, path := f.read("a.txt ")
		if status != http.StatusOK || content != "trailing-space-a" || path != "a.txt " {
			t.Errorf("read %q = %d %q at %q, want its own content and name", "a.txt ", status, content, path)
		}
		if status, name := f.stat(" b.txt"); status != http.StatusOK || name != " b.txt" {
			t.Errorf("stat %q = %d %q, want its own entry", " b.txt", status, name)
		}

		wantStatus(t, "delete 'a.txt '", f.remove("a.txt ", false), http.StatusOK)
		wantGone(t, in("a.txt "))
		wantFile(t, in("a.txt"), "real-a")
		wantStatus(t, "delete ' b.txt'", f.remove(" b.txt", false), http.StatusOK)
		wantGone(t, in(" b.txt"))
		wantFile(t, in("b.txt"), "real-b")

		wantStatus(t, "move 'c.txt '", f.move("c.txt ", "moved.txt"), http.StatusOK)
		wantGone(t, in("c.txt "))
		wantFile(t, in("c.txt"), "real-c")
		wantFile(t, in("moved.txt"), "trailing-space-c")
		// The destination's name is taken as given too: it lands beside its twin.
		wantStatus(t, "move to 'b.txt '", f.move("plain.txt", "b.txt "), http.StatusOK)
		wantFile(t, in("b.txt "), "plain")
		wantFile(t, in("b.txt"), "real-b")

		// A name that differs from a file's only by a space names no file.
		wantStatus(t, "delete 'only.txt '", f.remove("only.txt ", false), http.StatusNotFound)
		wantStatus(t, "move ' only.txt'", f.move(" only.txt", "x.txt"), http.StatusNotFound)
		if status, _, _ := f.read("only.txt "); status != http.StatusNotFound {
			t.Errorf("read %q = %d, want 404", "only.txt ", status)
		}
		wantFile(t, in("only.txt"), "only")
	})
}

// The other calls of the file API take a name as given too: a write, a new folder and a
// listing land on the name asked, beside a twin without the space.
func TestWorkspaceWritesTakeNamesAsGiven(t *testing.T) {
	t.Parallel()

	m, _, tenant, _ := newRuntimeHarness(t)
	ctx := context.Background()
	root := mustEval(t, t.TempDir())
	ref := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: root}).WorkspaceRef
	fixtureWrite(t, root, "a.txt", "real-a")
	fixtureWrite(t, root, "docs/in.txt", "in")

	out, err := m.writeFile(ctx, tenant, ref, "a.txt ", []byte("spaced"), actorU, actorKindU)
	if err != nil || !out.Created || out.Path != "a.txt " {
		t.Fatalf("write %q = %+v %v, want a new file under that name", "a.txt ", out, err)
	}
	wantFile(t, filepath.Join(root, "a.txt"), "real-a")
	wantFile(t, filepath.Join(root, "a.txt "), "spaced")

	dir, err := m.mkdir(ctx, tenant, ref, "docs ", actorU, actorKindU)
	if err != nil || dir.Name != "docs " {
		t.Fatalf("mkdir %q = %+v %v, want a new folder under that name", "docs ", dir, err)
	}
	listed, err := m.listFiles(ctx, tenant, ref, "docs ", 0, "", actorU, actorKindU)
	if err != nil || len(listed.Entries) != 0 || listed.Path != "docs " {
		t.Fatalf("list %q = %+v %v, want the new, empty folder", "docs ", listed, err)
	}
	// Only the empty path names the root.
	if _, err := m.listFiles(ctx, tenant, ref, " ", 0, "", actorU, actorKindU); !isStatus(err, http.StatusNotFound) {
		t.Fatalf("list %q = %v, want 404", " ", err)
	}
	if listed, err := m.listFiles(ctx, tenant, ref, "", 0, "", actorU, actorKindU); err != nil || listed.Path != "." {
		t.Fatalf("list of the root = %+v %v", listed, err)
	}
}

// A folder with allowed subpaths judges a delete and a move where the entry is, not where a
// link leads: a link in an allowed subpath goes, what it led to stays, and an entry outside
// the allowed subpaths is refused whatever it is.
func TestWorkspaceEntryIsJudgedWhereItIs(t *testing.T) {
	t.Parallel()

	if !fileScopeSupported {
		t.Skip("restricted folders are checked on Linux")
	}
	m, _, tenant, _ := newRuntimeHarness(t)
	ctx := context.Background()
	root := mustEval(t, t.TempDir())
	fixtureWrite(t, root, "allowed/note.txt", "note")
	fixtureWrite(t, root, "denied/secret.txt", "secret")
	entryLink(t, "../denied/secret.txt", filepath.Join(root, "allowed/peek"))
	entryLink(t, "../allowed/note.txt", filepath.Join(root, "denied/back"))
	ref := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: root, AllowSubpaths: []string{"allowed"}}).WorkspaceRef

	if err := m.deleteFile(ctx, tenant, ref, "denied/back", false, actorU, actorKindU); !isStatus(err, http.StatusForbidden) {
		t.Errorf("delete of a link outside the allowed subpaths = %v, want 403", err)
	}
	if err := m.moveFile(ctx, tenant, ref, "allowed/note.txt", "denied/planted.txt", nil, actorU, actorKindU); !isStatus(err, http.StatusForbidden) {
		t.Errorf("move to outside the allowed subpaths = %v, want 403", err)
	}
	if err := m.deleteFile(ctx, tenant, ref, "allowed/peek", false, actorU, actorKindU); err != nil {
		t.Errorf("delete of a link in an allowed subpath = %v", err)
	}
	wantGone(t, filepath.Join(root, "allowed/peek"))
	wantLink(t, filepath.Join(root, "denied/back"), "../allowed/note.txt")
	wantFile(t, filepath.Join(root, "denied/secret.txt"), "secret")
	wantFile(t, filepath.Join(root, "allowed/note.txt"), "note")
	wantGone(t, filepath.Join(root, "denied/planted.txt"))
}

// The folder's writer swaps the entry's folder for a link after the request was judged and
// before it acts. The request acts in the folder it judged, while that folder is where it
// was judged, or not at all: what the link leads to, inside the folder or out of it, is
// never touched, and neither is the folder that was moved aside.
func TestWorkspaceDeleteAndMoveIgnoreASwappedParent(t *testing.T) {
	// Not parallel: it sets the package's hold-window hook.
	if !fileScopeSupported {
		t.Skip("a held directory is checked against the kernel's path on Linux")
	}
	drivers := entryDrivers(t)
	for _, outside := range []bool{false, true} {
		for _, call := range []string{"delete", "move-from", "move-to"} {
			for name, driver := range drivers {
				t.Run(fmt.Sprintf("%s/%s/outside=%t", call, name, outside), func(t *testing.T) {
					f := driver(t, mustEval(t, t.TempDir()))
					in := func(name string) string { return filepath.Join(f.root, name) }
					// os.Root follows a relative link that stays in the folder and refuses one
					// that leaves it: both are swapped in.
					decoy, link := in("decoy"), "decoy"
					if outside {
						decoy = mustEval(t, t.TempDir())
						link = decoy
					}
					fixtureWrite(t, f.root, "slot/note.txt", "judged")
					fixtureWrite(t, f.root, "incoming.txt", "incoming")
					fixtureWrite(t, decoy, "note.txt", "decoy")
					swapped := false
					hook := func(op, point string) {
						if swapped || point != "destroy" || (op != "folder-delete" && op != "folder-move") {
							return
						}
						swapped = true
						if err := os.Rename(in("slot"), in("slot-judged")); err != nil {
							t.Errorf("swap: %v", err)
						}
						if err := os.Symlink(link, in("slot")); err != nil {
							t.Errorf("swap: %v", err)
						}
					}
					holdWindowTestHook.Store(&hook)
					t.Cleanup(func() { holdWindowTestHook.Store(nil) })

					var status int
					switch call {
					case "delete":
						status = f.remove("slot/note.txt", false)
					case "move-from":
						status = f.move("slot/note.txt", "taken.txt")
					case "move-to":
						status = f.move("incoming.txt", "slot/note.txt")
					}
					if !swapped {
						t.Fatal("the folder was not swapped: the test proves nothing")
					}
					wantFile(t, filepath.Join(decoy, "note.txt"), "decoy")
					if entries, err := os.ReadDir(decoy); err != nil || len(entries) != 1 {
						t.Errorf("the folder the link leads to changed: %v %v", entries, err)
					}
					// The folder judged is no longer where the path leads: nothing moved or went.
					wantStatus(t, call, status, http.StatusNotFound)
					wantFile(t, in("slot-judged/note.txt"), "judged")
					wantFile(t, in("incoming.txt"), "incoming")
					wantGone(t, in("taken.txt"))
				})
			}
		}
	}
}

// A move that names the version it replaces (If-Match) is judged on the entry at the
// destination. A link has no version, wherever it leads: the move is refused and answers no
// version, the link stays, and what it leads to is not replaced.
func TestWorkspaceMoveWithIfMatchOntoALink(t *testing.T) {
	eachEntryDriver(t, func(t *testing.T, f entryFolder) {
		in := func(name string) string { return filepath.Join(f.root, name) }
		outside := outsideFolder(t)
		fixtureWrite(t, f.root, "target.txt", "target")
		fixtureWrite(t, f.root, "incoming.txt", "incoming")
		links := map[string]string{"alias.txt": "target.txt", "dead": "missing", "out": filepath.Join(outside, "secret.txt")}
		for name, target := range links {
			entryLink(t, target, in(name))
		}
		for name, target := range links {
			for what, ifMatch := range map[string]string{"the version of the linked file": f.etag("target.txt"), "another version": `"0-0-none"`} {
				status, etag := f.moveIf("incoming.txt", name, ifMatch)
				if status != http.StatusPreconditionFailed || etag != "" {
					t.Errorf("move onto %s with %s = %d, version %q; want 412 and no version", name, what, status, etag)
				}
				wantLink(t, in(name), target)
			}
		}
		wantFile(t, in("incoming.txt"), "incoming")
		wantFile(t, in("target.txt"), "target")
		wantFile(t, filepath.Join(outside, "secret.txt"), "outside")
		// A destination whose folder is not there has nothing to replace.
		status, etag := f.moveIf("incoming.txt", "no-folder/x", f.etag("target.txt"))
		if status != http.StatusPreconditionFailed || etag != "" {
			t.Errorf("move with If-Match into a missing folder = %d, version %q; want 412 and no version", status, etag)
		}
		wantFile(t, in("incoming.txt"), "incoming")
	})
}

// The destination's folder is swapped for a link to another folder after the request was
// judged. The version If-Match names is compared with the file in the folder that was
// judged, never with the one the link now leads to: that file's version neither lets the
// move through nor is answered.
func TestWorkspaceMoveChecksTheVersionInTheHeldFolder(t *testing.T) {
	// Not parallel: it sets the package's hold-window hook.
	drivers := entryDrivers(t)
	for _, names := range []string{"the decoy", "the judged file"} {
		for name, driver := range drivers {
			t.Run(fmt.Sprintf("If-Match names %s/%s", names, name), func(t *testing.T) {
				f := driver(t, mustEval(t, t.TempDir()))
				in := func(name string) string { return filepath.Join(f.root, name) }
				fixtureWrite(t, f.root, "slot/note.txt", "judged")
				fixtureWrite(t, f.root, "decoy/note.txt", "another file")
				fixtureWrite(t, f.root, "incoming.txt", "incoming")
				judged, decoy := f.etag("slot/note.txt"), f.etag("decoy/note.txt")
				if judged == decoy {
					t.Fatalf("the two files answer one version %q: the test proves nothing", judged)
				}
				swapped := false
				hook := func(op, point string) {
					if swapped || op != "folder-move" || point != "destroy" {
						return
					}
					swapped = true
					if err := os.Rename(in("slot"), in("slot-judged")); err != nil {
						t.Errorf("swap: %v", err)
					}
					if err := os.Symlink("decoy", in("slot")); err != nil {
						t.Errorf("swap: %v", err)
					}
				}
				holdWindowTestHook.Store(&hook)
				t.Cleanup(func() { holdWindowTestHook.Store(nil) })

				ifMatch := decoy
				if names == "the judged file" {
					ifMatch = judged
				}
				status, etag := f.moveIf("incoming.txt", "slot/note.txt", ifMatch)
				if !swapped {
					t.Fatal("the folder was not swapped: the test proves nothing")
				}
				wantFile(t, in("decoy/note.txt"), "another file")
				if names == "the decoy" {
					if status != http.StatusPreconditionFailed || etag != judged {
						t.Errorf("move = %d, version %q; want 412 and the judged file's version %q", status, etag, judged)
					}
					wantFile(t, in("slot-judged/note.txt"), "judged")
					wantFile(t, in("incoming.txt"), "incoming")
					return
				}
				// The version named is the judged file's, so the check passes; the folder is
				// no longer where it was judged, so nothing is replaced.
				wantStatus(t, "move naming the judged file's version", status, http.StatusNotFound)
				wantFile(t, in("slot-judged/note.txt"), "judged")
				wantFile(t, in("incoming.txt"), "incoming")
			})
		}
	}
}

// Moving a folder into itself (directly, deeper, or through a link to it) is refused with
// 400 and a clear message, never 500, and leaves the folder untouched. Moving a link into
// the folder it points to still acts on the link.
func TestWorkspaceMoveIntoItselfIsRefused(t *testing.T) {
	t.Parallel()

	m, _, tenant, _ := newRuntimeHarness(t)
	ctx := context.Background()
	h := newHarness(t, New())
	admin := h.adminLogin()
	org := h.createOrg(admin, "move-into-self")
	hdr := tenantHdr(org)

	type driver struct {
		root string
		move func(from, to string) (int, string)
	}
	drivers := map[string]func(t *testing.T) driver{
		"go": func(t *testing.T) driver {
			root := mustEval(t, t.TempDir())
			ref := mkWorkspace(t, m, tenant, CreateWorkspaceParams{RootPath: root}).WorkspaceRef
			return driver{
				root: root,
				move: func(from, to string) (int, string) {
					err := m.moveFile(ctx, tenant, ref, from, to, nil, actorU, actorKindU)
					if err == nil {
						return http.StatusOK, ""
					}
					return errStatus(err), err.Error()
				},
			}
		},
		"http": func(t *testing.T) driver {
			root := mustEval(t, t.TempDir())
			created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, hdr)
			if created.code != http.StatusCreated {
				t.Fatalf("register = %d %s", created.code, created.raw)
			}
			base := "/v1/m/sessions/workspaces/" + created.body["workspace_ref"].(string)
			return driver{
				root: root,
				move: func(from, to string) (int, string) {
					r := h.doJSON(http.MethodPost, base+"/files/move", admin, map[string]string{"from": from, "to": to}, hdr)
					return r.code, r.raw
				},
			}
		},
	}

	for name, makeDriver := range drivers {
		t.Run(name, func(t *testing.T) {
			d := makeDriver(t)
			in := func(p string) string { return filepath.Join(d.root, p) }
			fixtureWrite(t, d.root, "dir/x.txt", "kept")
			fixtureWrite(t, d.root, "dir/nested/y.txt", "kept")
			entryLink(t, "dir", in("link-to-dir"))

			for _, to := range []string{"dir/sub", "dir/nested/sub", "dir/missing/sub", "link-to-dir/sub"} {
				code, body := d.move("dir", to)
				if code != http.StatusBadRequest || !strings.Contains(body, "cannot move a folder into itself") {
					t.Errorf("move dir -> %q = %d %q, want 400 with clear message", to, code, body)
				}
				wantFile(t, in("dir/x.txt"), "kept")
				wantFile(t, in("dir/nested/y.txt"), "kept")
			}

			// Moving the link itself into the folder it points to moves only the link.
			code, body := d.move("link-to-dir", "dir/moved-link")
			if code != http.StatusOK {
				t.Fatalf("move link-to-dir -> dir/moved-link = %d %q, want 200", code, body)
			}
			wantGone(t, in("link-to-dir"))
			wantLink(t, in("dir/moved-link"), "dir")
			wantFile(t, in("dir/x.txt"), "kept")
		})
	}
}
