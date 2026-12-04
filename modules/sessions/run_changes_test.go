// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// TestRunChangesStayInsideTheFolder: the session's changes are the files modified since
// the run started; reads never leave the folder, by path or by symlink.
func TestRunChangesStayInsideTheFolder(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	write := func(p, body string, at time.Time) {
		t.Helper()
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(full, at, at); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now().Add(-time.Hour)
	write("old.txt", "before the run", start.Add(-time.Hour))
	write("notes.md", "- first\n", start.Add(time.Minute))
	write("src/main.go", "package main\n", start.Add(2*time.Minute))
	write(".git/index", "vcs", start.Add(3*time.Minute))
	write("blob.bin", "a\x00b", start.Add(4*time.Minute))
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("engine secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ws := &resolvedWorkspace{rootReal: mustEval(t, dir), root: root}

	files, truncated, err := listChanges(root, nil, start)
	if err != nil || truncated {
		t.Fatalf("listChanges = %v, %v", truncated, err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
	}
	want := []string{"blob.bin", "src/main.go", "notes.md"} // newest first; no .git, no old file, no link
	if len(got) != len(want) {
		t.Fatalf("changes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("changes = %v, want %v", got, want)
		}
	}

	if f, err := readChangedFile(root, ws, "notes.md"); err != nil || f.Text != "- first\n" || f.Binary {
		t.Fatalf("notes.md = %+v, %v", f, err)
	}
	if f, err := readChangedFile(root, ws, "blob.bin"); err != nil || !f.Binary || f.Text != "" {
		t.Fatalf("blob.bin = %+v, %v", f, err)
	}
	for _, bad := range []string{"", "/etc/passwd", "../" + filepath.Base(outside) + "/secret", "..", "link"} {
		if _, err := readChangedFile(root, ws, bad); err == nil {
			t.Errorf("read %q left the folder or followed a link", bad)
		} else if bad == "link" && !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("symlink read error = %v, want invalid", err)
		}
	}
}

// The run's live file, committed file, and turn snapshots keep its workspace's
// allowed subpaths, including when the run works in a separate checkout.
func TestRunChangedFileHonorsAllowedSubpaths(t *testing.T) {
	m := New(WithCheckpointRoot(t.TempDir()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "scoped-files")
	authzWorkspace, _ := launchTargetWorkspaces(t, m, tenant)
	repo := committedRepo(t, "denied content")
	registered := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": repo, "name": "scoped", "allow_subpaths": []string{"sub"},
	}, tenantHdr(tenant))
	if registered.code != http.StatusCreated {
		t.Fatalf("register = %d %s", registered.code, registered.raw)
	}
	workspaceRef := registered.body["workspace_ref"].(string)
	checkout := filepath.Join(t.TempDir(), "checkout")
	gitFixture(t, repo, "worktree", "add", "-q", "-b", "isolated", checkout)

	for i, folder := range []string{repo, checkout} {
		run := fmt.Sprintf("run-scoped-%d", i)
		fixtureWrite(t, folder, ".gitignore", "ignored.txt\n")
		fixtureWrite(t, folder, "sub/ignored.txt", "not kept in a snapshot")
		fixtureWrite(t, folder, "sub/gone.txt", "the turn deletes this\n")
		seedLaunchTargetRun(t, m, tenant, authzWorkspace, run, nil, func(rec model.Record) {
			rec[colWorkspaceRef], rec[colRunWorkspacePath] = workspaceRef, folder
			if folder == checkout {
				rec[colRunWorktreeBranch] = "isolated" // a run in a directory of its own has a worktree
			}
		})
		dir, err := m.checkpointRunDir(tenant, run)
		if err != nil {
			t.Fatal(err)
		}
		tree, err := snapshotRunAt(t, m, tenant, run, dir, folder)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.appendCheckpoint(context.Background(), tenant, run, dir, tree, "fixture", ""); err != nil {
			t.Fatal(err)
		}
		// What the turn did: only a change is served.
		fixtureWrite(t, folder, "sub/a.txt", "tracked\nby the turn\n")
		if err := os.Remove(filepath.Join(folder, "sub", "gone.txt")); err != nil {
			t.Fatal(err)
		}
		read := func(path, suffix string) resp {
			return h.do("GET", "/v1/m/sessions/runs/"+run+"/changes/file?path="+path+suffix, admin, tenantHdr(tenant))
		}
		text := map[string]string{
			"": "tracked\nby the turn\n", "&rev=HEAD": "tracked\n", "&turn=1&side=start": "tracked\n",
			"&turn=1&side=current": "tracked\nby the turn\n", "&turn=1&side=end": "tracked\nby the turn\n",
		}
		for _, suffix := range []string{"", "&rev=HEAD", "&turn=1&side=start", "&turn=1&side=current", "&turn=1&side=end"} {
			got := read("sub/a.txt", suffix)
			if i == 1 && suffix == "&rev=HEAD" {
				// The existing HEAD reader does not read linked worktree history.
				if got.code != http.StatusNotFound {
					t.Errorf("linked worktree HEAD read = %d %s, want 404", got.code, got.raw)
				}
			} else if (suffix == "" || suffix == "&turn=1&side=current" || suffix == "&turn=1&side=end") && !fileScopeSupported {
				if got.code != http.StatusForbidden {
					t.Errorf("scoped live read off Linux = %d %s, want 403", got.code, got.raw)
				}
			} else if got.code != http.StatusOK || got.body["text"] != text[suffix] {
				t.Errorf("%s allowed%s = %d %s, want %q", run, suffix, got.code, got.raw, text[suffix])
			}
			if got := read("secret.txt", suffix); got.code != http.StatusForbidden || got.body["text"] != nil {
				t.Errorf("%s denied%s = %d %s, want 403 without content", run, suffix, got.code, got.raw)
			}
		}
		if got := read("sub/gone.txt", "&turn=1&side=current"); got.code != http.StatusOK || got.body["text"] != "" || got.body["size"] != float64(0) {
			t.Errorf("%s deleted current side = %d %s, want empty content", run, got.code, got.raw)
		}
		if got := read("sub/path%20escapes%20from%20parent", ""); got.code != http.StatusNotFound {
			t.Errorf("%s missing file named like an escape error = %d %s, want 404", run, got.code, got.raw)
		}
		if fileScopeSupported {
			// A file the ignore rules leave out of every snapshot is no turn's change.
			if got := read("sub/ignored.txt", "&turn=1&side=current"); got.code != http.StatusNotFound || got.body["text"] != nil {
				t.Errorf("%s ignored current side = %d %s, want 404 without content", run, got.code, got.raw)
			}
		}
		fixtureWrite(t, folder, "denied/a.txt", "denied content")
		if err := os.Rename(filepath.Join(folder, "sub"), filepath.Join(folder, "sub-saved")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("denied", filepath.Join(folder, "sub")); err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"", "&turn=1&side=current", "&turn=1&side=end"} {
			if got := read("sub/a.txt", suffix); got.code != http.StatusForbidden || got.body["text"] != nil {
				t.Errorf("%s swapped parent%s = %d %s, want 403 without content", run, suffix, got.code, got.raw)
			}
		}
	}
}

// TestRunChangesCountTheLinesEachFileGainedAndLost: the changes read, which runs no git,
// counts each text file against what HEAD holds; a file HEAD does not hold counts all its
// lines as added and none removed; a binary file keeps no counts.
func TestRunChangesCountTheLinesEachFileGainedAndLost(t *testing.T) {
	dir := t.TempDir()
	gitFixture(t, dir, "init", "-q", "-b", "main")
	fixtureWrite(t, dir, "edited.txt", "one\ntwo\nthree\nfour\n")
	fixtureWrite(t, dir, "same.txt", "kept\n")
	fixtureWrite(t, dir, "gone.txt", "a\nb\n")
	gitFixture(t, dir, "add", ".")
	gitFixture(t, dir, "commit", "-q", "-m", "first")
	fixtureWrite(t, dir, "edited.txt", "one\n2\nthree\nfour\nfive\nsix") // 1 replaced, 2 appended, no final newline
	fixtureWrite(t, dir, "gone.txt", "")                                 // emptied: both lines lost
	fixtureWrite(t, dir, "fresh.txt", "x\ny\nz\n")                       // not in HEAD
	fixtureWrite(t, dir, "blob.bin", "a\x00b\n")

	counts := func(dir string) map[string][2]int {
		t.Helper()
		files, _, err := listChanges(openFixtureRoot(t, dir), nil, time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][2]int{}
		for _, f := range files {
			if (f.Added == nil) != (f.Removed == nil) {
				t.Fatalf("%s: added and removed must come together: %+v", f.Path, f)
			}
			if f.Added != nil {
				got[f.Path] = [2]int{*f.Added, *f.Removed}
			}
		}
		return got
	}
	want := map[string][2]int{"edited.txt": {3, 1}, "gone.txt": {0, 2}, "fresh.txt": {3, 0}, "same.txt": {0, 0}} // same.txt was written after the start too, and is HEAD's own
	got := counts(dir)
	if len(got) != len(want) {
		t.Fatalf("counts = %v, want %v (blob.bin has none)", got, want)
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s counts = %v, want %v", p, got[p], w)
		}
	}

	plain := t.TempDir() // no repository: nothing to compare with, all added
	fixtureWrite(t, plain, "notes.md", "- a\n- b")
	if got := counts(plain); got["notes.md"] != [2]int{2, 0} {
		t.Errorf("no repository: counts = %v, want notes.md 2 added, 0 removed", got)
	}
}

// A session's outputs are the files it made or changed in its folder (blueprint API 9:
// name, size and modification time), without the Markdown copy the engine writes beside a
// document it converts for a message, so a result list shows what the person asked for.
func TestRunOutputsListWhatTheSessionMade(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	dir := t.TempDir()
	fixtureWrite(t, dir, "before.txt", "there before the session\n")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "before.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	seedLaunchTargetRun(t, m, tenant, workspace, "run-out", nil, func(rec model.Record) { rec[colRunWorkspacePath] = dir })
	copyName := "brief.pdf." + strings.Repeat("Q", 26) + ".md"
	fixtureWrite(t, dir, "brief.pdf", "%PDF the person's document")
	fixtureWrite(t, dir, copyName, "# the engine's copy")
	fixtureWrite(t, dir, "out/informe.xlsx", "PK the result")
	// The same shape with no document beside it is the session's own file.
	ownName := "plan." + strings.Repeat("A", 26) + ".md"
	fixtureWrite(t, dir, ownName, "# written by the agent")

	r := h.do(http.MethodGet, "/v1/m/sessions/runs/run-out/outputs", admin, tenantHdr(tenant))
	files, _ := r.body["files"].([]any)
	var names []string
	for _, f := range files {
		e, _ := f.(map[string]any)
		if size, _ := e["size"].(float64); size <= 0 || e["modified_at"] == "" {
			t.Errorf("output %v lacks its size or time", e)
		}
		names = append(names, e["name"].(string))
	}
	slices.Sort(names)
	if want := []string{"brief.pdf", "out/informe.xlsx", ownName}; r.code != http.StatusOK || !slices.Equal(names, want) {
		t.Fatalf("outputs = %d %v, want 200 %v (%s)", r.code, names, want, r.raw)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/runs/no-such-run/outputs", admin, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("outputs of a missing run = %d, want 404", r.code)
	}
}

// A session in a new folder or in its own worktree has no registered folder to read files
// from, so one of its outputs downloads from the run: the exact bytes, as an attachment never
// rendered. A session in a registered folder reads them from that folder, under its rights.
func TestRunOutputDownloadServesTheBytes(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	folder := func(dir string, cols model.Record) func(model.Record) {
		return func(rec model.Record) {
			rec[colRunWorkspacePath] = dir
			for k, v := range cols {
				rec[k] = v
			}
		}
	}
	data := "PK\x03\x04 the result \x00\xff bytes"
	newDir, treeDir, regDir := t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{newDir, treeDir, regDir} {
		fixtureWrite(t, dir, "out/informe.xlsx", data)
	}
	seedLaunchTargetRun(t, m, tenant, workspace, "run-new", nil, folder(newDir, nil))
	// A worktree session's workspace policy is read before its file is opened, so it is a registered one.
	reg := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir(), "name": "download"}, tenantHdr(tenant))
	if reg.code != http.StatusCreated {
		t.Fatalf("register = %d %s", reg.code, reg.raw)
	}
	seedLaunchTargetRun(t, m, tenant, workspace, "run-tree", nil, folder(treeDir, model.Record{colWorkspaceRef: reg.body["workspace_ref"].(string), colRunWorktreeBranch: "olivares/run-tree"}))
	seedLaunchTargetRun(t, m, tenant, workspace, "run-reg", nil, folder(regDir, model.Record{colWorkspaceRef: "ws-1"}))
	if err := os.Symlink(filepath.Join(newDir, "out/informe.xlsx"), filepath.Join(newDir, "link.xlsx")); err != nil {
		t.Fatal(err)
	}

	get := func(run, p string) resp {
		t.Helper()
		return h.do(http.MethodGet, "/v1/m/sessions/runs/"+run+"/outputs/file?"+url.Values{"path": {p}}.Encode(), admin, tenantHdr(tenant))
	}
	for _, run := range []string{"run-new", "run-tree"} {
		r := get(run, "out/informe.xlsx")
		if r.code != http.StatusOK || r.raw != data {
			t.Fatalf("%s download = %d %q, want 200 and the exact bytes", run, r.code, r.raw)
		}
		if cd := r.header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") || !strings.Contains(cd, "informe.xlsx") {
			t.Errorf("%s Content-Disposition = %q, want an attachment named informe.xlsx", run, cd)
		}
		if r.header.Get("X-Content-Type-Options") != "nosniff" || r.header.Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%s served as %q (nosniff %q), want opaque bytes", run, r.header.Get("Content-Type"), r.header.Get("X-Content-Type-Options"))
		}
	}
	for _, c := range []struct {
		run, path string
		code      int
	}{
		{"run-reg", "out/informe.xlsx", http.StatusConflict},
		{"run-new", "../x", http.StatusBadRequest},
		{"run-new", "link.xlsx", http.StatusNotFound},
		{"run-new", "out", http.StatusNotFound},
		{"run-new", "missing.txt", http.StatusNotFound},
		{"no-such-run", "out/informe.xlsx", http.StatusNotFound},
	} {
		if r := get(c.run, c.path); r.code != c.code {
			t.Errorf("%s %s = %d %s, want %d", c.run, c.path, r.code, r.raw, c.code)
		}
	}
	// A file that is gone has its own code, so the console says so without reading the message.
	if r := get("run-new", "missing.txt"); r.body["error"].(map[string]any)["code"] != "output_not_found" {
		t.Errorf("a missing output answers %s, want code output_not_found", r.raw)
	}
}

// The download answers raw bytes, so its contract declares an octet stream, not JSON: a
// generated client must take the raw path and the ?path= it needs.
func TestRunOutputDownloadContractIsBinary(t *testing.T) {
	doc, ok := (&Module{}).OperationDocumentation(http.MethodGet, "/runs/{ref}/outputs/file")
	if !ok {
		t.Fatal("the download has no documented operation")
	}
	ok200, _ := doc.Responses["200"].(map[string]any)
	content, _ := ok200["content"].(map[string]any)
	if _, json := content["application/json"]; json || len(content) != 1 {
		t.Errorf("200 content = %v, want only application/octet-stream", content)
	}
	if _, bin := content["application/octet-stream"]; !bin {
		t.Errorf("200 content = %v, want application/octet-stream", content)
	}
	var query []string
	for _, p := range append(doc.Parameters, doc.TrailingParameters...) {
		if p["in"] == "query" {
			query = append(query, p["name"].(string))
		}
	}
	if !slices.Equal(query, []string{"path"}) {
		t.Errorf("query parameters = %v, want [path]", query)
	}
}

// A run of a workspace with allowed subpaths lists only what lies inside them, in both
// the changes and the outputs, so a listing never names a file its read refuses.
func TestRunChangeListsKeepAllowedSubpaths(t *testing.T) {
	m := New(WithCheckpointRoot(t.TempDir()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "scoped-lists")
	authzWorkspace, _ := launchTargetWorkspaces(t, m, tenant)
	repo := committedRepo(t, "denied content")
	registered := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": repo, "name": "scoped-lists", "allow_subpaths": []string{"sub"},
	}, tenantHdr(tenant))
	if registered.code != http.StatusCreated {
		t.Fatalf("register = %d %s", registered.code, registered.raw)
	}
	workspaceRef := registered.body["workspace_ref"].(string)
	seedLaunchTargetRun(t, m, tenant, authzWorkspace, "run-scoped-lists", nil, func(rec model.Record) {
		rec[colWorkspaceRef], rec[colRunWorkspacePath] = workspaceRef, repo
	})
	fixtureWrite(t, repo, "secret.txt", "denied edit")
	fixtureWrite(t, repo, "other/b.txt", "denied new")
	fixtureWrite(t, repo, "sub/a.txt", "allowed edit")
	for _, route := range []string{"changes", "outputs"} {
		got := h.do("GET", "/v1/m/sessions/runs/run-scoped-lists/"+route, admin, tenantHdr(tenant))
		if got.code != http.StatusOK {
			t.Fatalf("%s = %d %s", route, got.code, got.raw)
		}
		if !strings.Contains(got.raw, "sub/a.txt") || strings.Contains(got.raw, "secret.txt") || strings.Contains(got.raw, "other/b.txt") {
			t.Errorf("%s = %s, want sub/a.txt and no file outside the allowed subpaths", route, got.raw)
		}
	}
}

// The checkpoints read, per turn and for the whole session, lists only files inside the
// workspace's allowed subpaths, as the changes list and the file reads do.
func TestRunCheckpointsKeepAllowedSubpaths(t *testing.T) {
	m := New(WithCheckpointRoot(t.TempDir()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "scoped-checkpoints")
	authzWorkspace, _ := launchTargetWorkspaces(t, m, tenant)
	repo := committedRepo(t, "denied content")
	registered := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": repo, "name": "scoped-checkpoints", "allow_subpaths": []string{"sub"},
	}, tenantHdr(tenant))
	if registered.code != http.StatusCreated {
		t.Fatalf("register = %d %s", registered.code, registered.raw)
	}
	const run = "run-scoped-checkpoints"
	seedLaunchTargetRun(t, m, tenant, authzWorkspace, run, nil, func(rec model.Record) {
		rec[colWorkspaceRef], rec[colRunWorkspacePath] = registered.body["workspace_ref"].(string), repo
	})
	dir, err := m.checkpointRunDir(tenant, run)
	if err != nil {
		t.Fatal(err)
	}
	turn := func(prompt string) {
		t.Helper()
		tree, err := snapshotRunAt(t, m, tenant, run, dir, repo)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.appendCheckpoint(context.Background(), tenant, run, dir, tree, prompt, ""); err != nil {
			t.Fatal(err)
		}
	}
	turn("one")
	fixtureWrite(t, repo, "secret.txt", "denied edit")
	fixtureWrite(t, repo, "other/b.txt", "denied new")
	fixtureWrite(t, repo, "sub/a.txt", "allowed edit")
	turn("two") // closes turn one with the three files
	fixtureWrite(t, repo, "secret.txt", "denied edit again")
	fixtureWrite(t, repo, "sub/c.txt", "allowed new")
	got := h.do("GET", "/v1/m/sessions/runs/"+run+"/checkpoints", admin, tenantHdr(tenant))
	if got.code != http.StatusOK || got.body["available"] != true {
		t.Fatalf("checkpoints = %d %s", got.code, got.raw)
	}
	if strings.Contains(got.raw, "secret.txt") || strings.Contains(got.raw, "other/b.txt") {
		t.Errorf("checkpoints name a file outside the allowed subpaths: %s", got.raw)
	}
	if !strings.Contains(got.raw, "sub/a.txt") || !strings.Contains(got.raw, "sub/c.txt") {
		t.Errorf("checkpoints lost the allowed files: %s", got.raw)
	}
}

// The download applies the workspace's allowed subpaths before it opens anything, also
// through a link inside an allowed folder that leads to a denied one.
func TestRunOutputDownloadKeepsAllowedSubpaths(t *testing.T) {
	m := New(WithCheckpointRoot(t.TempDir()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "scoped-download")
	authzWorkspace, _ := launchTargetWorkspaces(t, m, tenant)
	repo := committedRepo(t, "denied content")
	registered := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": repo, "name": "scoped-download", "allow_subpaths": []string{"sub"},
	}, tenantHdr(tenant))
	if registered.code != http.StatusCreated {
		t.Fatalf("register = %d %s", registered.code, registered.raw)
	}
	seedLaunchTargetRun(t, m, tenant, authzWorkspace, "run-scoped-download", nil, func(rec model.Record) {
		rec[colWorkspaceRef], rec[colRunWorkspacePath] = registered.body["workspace_ref"].(string), repo
		rec[colRunWorktreeBranch] = "olivares/run-scoped-download" // a worktree session is served
	})
	fixtureWrite(t, repo, "other/b.txt", "denied bytes")
	if err := os.Symlink("../other", filepath.Join(repo, "sub", "via")); err != nil {
		t.Fatal(err)
	}
	get := func(p string) resp {
		return h.do(http.MethodGet, "/v1/m/sessions/runs/run-scoped-download/outputs/file?"+url.Values{"path": {p}}.Encode(), admin, tenantHdr(tenant))
	}
	for _, denied := range []string{"secret.txt", "other/b.txt", "sub/via/b.txt"} {
		if r := get(denied); r.code != http.StatusForbidden || strings.Contains(r.raw, "denied") && !strings.Contains(r.raw, "traversal") {
			t.Errorf("download of %s = %d %q, want 403 without its bytes", denied, r.code, r.raw)
		}
	}
	want := http.StatusOK
	if !fileScopeSupported {
		want = http.StatusForbidden
	}
	if r := get("sub/a.txt"); r.code != want || want == http.StatusOK && r.raw != "tracked\n" {
		t.Errorf("download of an allowed file = %d %q, want %d", r.code, r.raw, want)
	}
}

// snapshotRunAt takes a run's snapshot of folder, held as the routes hold it (holdRunDir).
func snapshotRunAt(t *testing.T, m *Module, tenant model.TenantID, run, dir, folder string) (string, error) {
	t.Helper()
	held, err := holdRunDir(&resolvedWorkspace{}, folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	return m.snapshotRun(context.Background(), tenant, run, dir, held)
}

// A session's changed-file read serves what one of its change views lists, and nothing else
// of the folder, to a person who may read the folder too (it served a file the session never
// touched). A change is a file modified since the session
// started, or a tracked file whose text is not what HEAD holds (modified or deleted). A file
// the session never touched answers, live or at HEAD, as a file the folder does not hold, and
// so does one nobody committed that was there before the session started.
func TestTheChangedFileReadServesOnlyWhatTheSessionChanged(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	before := time.Now().Add(-time.Hour)
	aged := func(dir string, paths ...string) {
		t.Helper()
		for _, p := range paths {
			if err := os.Chtimes(filepath.Join(dir, filepath.FromSlash(p)), before, before); err != nil {
				t.Fatal(err)
			}
		}
	}
	repo := committedRepo(t, "") // README.md and sub/a.txt
	fixtureWrite(t, repo, "contract.txt", "terms\n")
	fixtureWrite(t, repo, "reports/q1.csv", "a,b\n")
	gitFixture(t, repo, "add", ".")
	gitFixture(t, repo, "commit", "-q", "-m", "second")
	fixtureWrite(t, repo, ".env", "TOKEN=before the session\n") // never committed
	aged(repo, "README.md", "sub/a.txt", "contract.txt", "reports/q1.csv", ".env")
	plain := t.TempDir()
	fixtureWrite(t, plain, "old.txt", "before the session\n")
	aged(plain, "old.txt")
	folder := func(dir string) func(model.Record) {
		return func(rec model.Record) { rec[colRunWorkspacePath] = dir }
	}
	seedLaunchTargetRun(t, m, tenant, workspace, "run-with-repo", nil, folder(repo))
	seedLaunchTargetRun(t, m, tenant, workspace, "run-plain", nil, folder(plain))

	// What the sessions did.
	fixtureWrite(t, repo, "README.md", "# Title\nchanged by the agent\n")
	fixtureWrite(t, repo, "new.txt", "created by the agent\n")
	if err := os.Remove(filepath.Join(repo, "sub", "a.txt")); err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, plain, "made.txt", "made by the agent\n")

	read := func(run, path, rev string) resp {
		t.Helper()
		q := url.Values{"path": {path}}
		if rev != "" {
			q.Set("rev", rev)
		}
		return h.do("GET", "/v1/m/sessions/runs/"+run+"/changes/file?"+q.Encode(), admin, tenantHdr(tenant))
	}
	for _, c := range []struct {
		run, path, rev string
		want           int
	}{
		{"run-with-repo", "README.md", "", http.StatusOK},
		{"run-with-repo", "README.md", "HEAD", http.StatusOK},
		{"run-with-repo", "new.txt", "", http.StatusOK},
		{"run-with-repo", "sub/a.txt", "HEAD", http.StatusOK}, // the committed side of a deletion
		{"run-with-repo", "contract.txt", "", http.StatusNotFound},
		{"run-with-repo", "contract.txt", "HEAD", http.StatusNotFound},
		{"run-with-repo", "reports/q1.csv", "", http.StatusNotFound},
		{"run-with-repo", "reports/q1.csv", "HEAD", http.StatusNotFound},
		{"run-with-repo", ".env", "", http.StatusNotFound},
		{"run-plain", "made.txt", "", http.StatusOK},
		{"run-plain", "old.txt", "", http.StatusNotFound},
	} {
		if r := read(c.run, c.path, c.rev); r.code != c.want {
			t.Errorf("%s %s rev=%q = %d %s, want %d", c.run, c.path, c.rev, r.code, r.raw, c.want)
		} else if c.want == http.StatusNotFound && strings.Contains(r.raw, "terms") {
			t.Errorf("%s %s rev=%q refused but carried the file: %s", c.run, c.path, c.rev, r.raw)
		}
	}
}
