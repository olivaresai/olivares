// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// THE SESSION'S CHANGES: the files in its folder that changed since the run started, and
// the current text of one of them, so the session view can show what the agent did beside
// the conversation (TARGET §2, the Conductor concept).
//
// Read-only, and nothing is executed: no git in the agent's folder, because a folder the
// agent writes can carry repository config that runs commands (fsmonitor, clean and
// textconv filters) and this read runs in the engine, outside the session's confinement.
// Every read goes through os.Root, so neither a path nor a symlink leaves the folder.
//
// The committed side of a change (?rev=HEAD) is read the same way, without git: the
// repository's own objects, parsed in git_head.go.
const (
	changesMaxListed   = 200
	changesMaxExamined = 20000
	changesMaxFileSize = 256 << 10
	// changesMaxDiffCells bounds the line comparison of one file: past it the file keeps no counts.
	changesMaxDiffCells = 1 << 20
	// changesSlack absorbs clock granularity between the run's start and the first write.
	changesSlack = 2 * time.Second
)

// changesSkippedDirs are not the session's work: VCS metadata and dependency trees.
var changesSkippedDirs = map[string]bool{".git": true, "node_modules": true, ".venv": true, "__pycache__": true}

type changedFile struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	ModifiedAt string `json:"modified_at"`
	// Added and Removed are the lines the file gained and lost against git HEAD, counted
	// here without running git; a file HEAD does not hold counts all its lines as added.
	// Both are absent for a binary file, one past changesMaxFileSize and one too different to count.
	Added   *int `json:"added,omitempty"`
	Removed *int `json:"removed,omitempty"`
}

type runChangesDTO struct {
	// Folder is the run's folder by name; the full path is on the run itself.
	Folder string        `json:"folder"`
	Since  string        `json:"since,omitempty"`
	Files  []changedFile `json:"files"`
	// Truncated is true when the folder held more than the read examines or lists.
	Truncated bool `json:"truncated"`
}

type runChangedFileDTO struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Text is the file's current content when it is UTF-8 text; empty for a binary file.
	Text      string `json:"text"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
}

// listChanges walks root and returns the regular files modified at or after since,
// newest first. A file outside the workspace's allowed subpaths (ws may be nil) is not
// listed and is not counted, so a listing never names what a read refuses.
func listChanges(root *os.Root, ws *resolvedWorkspace, since time.Time) ([]changedFile, bool, error) {
	files := []changedFile{}
	examined, truncated := 0, false
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable entry is not a change we can show
		}
		examined++
		if examined > changesMaxExamined {
			truncated = true
			return fs.SkipAll
		}
		if d.IsDir() {
			if p != "." && changesSkippedDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if ws != nil && !underAllowedSubpath(ws.rootReal, ws.allowSubpaths, filepath.Join(ws.rootReal, filepath.FromSlash(p))) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(since) {
			return nil
		}
		files = append(files, changedFile{Path: p, Size: info.Size(), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339)})
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModifiedAt > files[j].ModifiedAt })
	if len(files) > changesMaxListed {
		files, truncated = files[:changesMaxListed], true
	}
	for i := range files {
		countChange(root, &files[i])
	}
	return files, truncated, nil
}

// countChange sets f's line counts against what HEAD holds, read without git (git_head.go).
// No repository, an unborn HEAD or a path HEAD lacks leave nothing to remove.
func countChange(root *os.Root, f *changedFile) {
	if f.Size > changesMaxFileSize {
		return
	}
	cur, ok := textLines(root, f.Path)
	if !ok {
		return
	}
	var head [][]byte
	switch buf, err := headBlob(root, f.Path); {
	case errors.Is(err, errNoRepository), errors.Is(err, errNotInHead):
	case err != nil || bytes.IndexByte(buf, 0) >= 0:
		return
	default:
		head = splitLines(buf)
	}
	added, removed, ok := lineDelta(head, cur)
	if ok {
		f.Added, f.Removed = &added, &removed
	}
}

// textLines is a text file's lines, each with its newline, as git counts them; a file with
// a NUL byte is binary and has none.
func textLines(root *os.Root, rel string) ([][]byte, bool) {
	f, err := root.Open(rel)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, changesMaxFileSize+1))
	if err != nil || len(buf) > changesMaxFileSize || bytes.IndexByte(buf, 0) >= 0 {
		return nil, false
	}
	return splitLines(buf), true
}

func splitLines(buf []byte) [][]byte {
	lines := bytes.SplitAfter(buf, []byte{'\n'})
	if n := len(lines); n > 0 && len(lines[n-1]) == 0 {
		lines = lines[:n-1]
	}
	return lines
}

// lineDelta is the lines cur gained and lost against head: what is not in their longest
// common subsequence, after the shared first and last lines are set aside. ok is false when
// what is left is past changesMaxDiffCells.
func lineDelta(head, cur [][]byte) (added, removed int, ok bool) {
	for len(head) > 0 && len(cur) > 0 && bytes.Equal(head[0], cur[0]) {
		head, cur = head[1:], cur[1:]
	}
	for len(head) > 0 && len(cur) > 0 && bytes.Equal(head[len(head)-1], cur[len(cur)-1]) {
		head, cur = head[:len(head)-1], cur[:len(cur)-1]
	}
	if len(head) > 0 && len(cur) > 0 && len(head)*len(cur) > changesMaxDiffCells {
		return 0, 0, false
	}
	prev, row := make([]int, len(cur)+1), make([]int, len(cur)+1)
	for _, h := range head {
		for j, c := range cur {
			if bytes.Equal(h, c) {
				row[j+1] = prev[j] + 1
			} else {
				row[j+1] = max(prev[j+1], row[j])
			}
		}
		prev, row = row, prev
	}
	common := prev[len(cur)]
	return len(cur) - common, len(head) - common, true
}

// runOutputsDTO is what a session made: blueprint API 9's outputs.
type runOutputsDTO struct {
	Files     []runOutput `json:"files"`
	Truncated bool        `json:"truncated"`
}

// runOutput is one file a session made or changed, by its path in the folder.
type runOutput struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	ModifiedAt string `json:"modified_at"`
}

// documentCopyName is the name of the Markdown copy the engine writes beside a document it
// converts for a message (convertDocumentMention): <source>.<rand.Text()>.md.
var documentCopyName = regexp.MustCompile(`^(.+)\.[A-Z2-7]{26}\.md$`)

// isDocumentCopy reports whether rel is such a copy: its name has that shape and its source
// is a file beside it.
func isDocumentCopy(root *os.Root, rel string) bool {
	m := documentCopyName.FindStringSubmatch(path.Base(rel))
	if m == nil {
		return false
	}
	info, err := root.Lstat(path.Join(path.Dir(rel), m[1]))
	return err == nil && info.Mode().IsRegular()
}

// errNotAChange: the path names nothing a view of the session's changes lists.
var errNotAChange = errors.New("no such change in the session's folder")

// isSessionChange reports whether rel is a change one of the session's views lists: a file
// modified since the session started (the changes list, since is when it started), or a
// tracked file whose text is not what HEAD holds, modified or deleted (the folder's
// uncommitted changes). A file the session never touched whose text is HEAD's is not, and
// neither is a file nobody committed that was there before the session started (an
// ignored .env), nor anything under a directory the changes list skips. Nothing is
// executed: HEAD is read as git stores it (git_head.go), and a folder with no readable
// history has only the first rule.
func isSessionChange(root *os.Root, rel string, since time.Time) bool {
	clean, err := cleanFolderPath(rel)
	if err != nil {
		return false
	}
	for _, dir := range strings.Split(path.Dir(clean), "/") {
		if changesSkippedDirs[dir] {
			return false
		}
	}
	info, statErr := root.Lstat(clean)
	present := statErr == nil
	if present && !info.Mode().IsRegular() {
		return false
	}
	if present && !since.IsZero() && !info.ModTime().Before(since) {
		return true
	}
	committed, err := headBlob(root, clean)
	switch {
	case err != nil:
		// Not in HEAD and older than the session, no readable history, or too large to
		// compare: only the session's own time says it changed.
		return false
	case !present:
		return errors.Is(statErr, fs.ErrNotExist) // deleted since HEAD
	}
	f, err := root.Open(clean)
	if err != nil {
		return false
	}
	defer f.Close()
	current, err := io.ReadAll(io.LimitReader(f, int64(len(committed))+1))
	return err == nil && !bytes.Equal(current, committed)
}

// readChangedFile returns one file of root as text, bounded.
func readChangedFile(root *os.Root, ws *resolvedWorkspace, rel string) (runChangedFileDTO, error) {
	clean, err := cleanFolderPath(rel)
	if err != nil {
		return runChangedFileDTO{}, err
	}
	info, err := root.Lstat(clean)
	if err != nil {
		return runChangedFileDTO{}, mapFSErr(err)
	}
	if !info.Mode().IsRegular() {
		return runChangedFileDTO{}, fs.ErrInvalid
	}
	abs, err := ws.jail(clean, true)
	if err != nil {
		return runChangedFileDTO{}, mapFSErr(err)
	}
	f, info, err := ws.openRegularForRead(abs)
	if err != nil {
		return runChangedFileDTO{}, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, changesMaxFileSize+1))
	if err != nil {
		return runChangedFileDTO{}, err
	}
	return changedFileDTO(clean, info.Size(), buf), nil
}

// changedFileDTO is one file as text: the first changesMaxFileSize bytes of buf when they
// are UTF-8 text, else just the fact that it is binary.
func changedFileDTO(rel string, size int64, buf []byte) runChangedFileDTO {
	out := runChangedFileDTO{Path: rel, Size: size, Truncated: len(buf) > changesMaxFileSize}
	if out.Truncated {
		buf = buf[:changesMaxFileSize]
	}
	if !utf8.Valid(buf) || bytes.IndexByte(buf, 0) >= 0 {
		out.Binary = true
		return out
	}
	out.Text = string(buf)
	return out
}

// readHeadFile returns one file of the folder as git HEAD holds it, bounded the same way.
func readHeadFile(root *os.Root, rel string) (runChangedFileDTO, error) {
	clean, err := cleanFolderPath(rel)
	if err != nil {
		return runChangedFileDTO{}, err
	}
	buf, err := headBlob(root, clean)
	if err != nil {
		return runChangedFileDTO{}, err
	}
	return changedFileDTO(clean, int64(len(buf)), buf), nil
}

// runRoot opens the run's folder; a nil root means the run has no folder this node can
// open.
func (m *Module) runRoot(r *http.Request, mc api.ModuleContext) (runDTO, *os.Root, error) {
	dto, err := m.getRun(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		return runDTO{}, nil, err
	}
	if dto.WorkspacePath == "" {
		return dto, nil, nil
	}
	root, err := os.OpenRoot(dto.WorkspacePath)
	if err != nil {
		return dto, nil, nil
	}
	return dto, root, nil
}

// handleRunChanges lists the files in the run's folder that changed since the run started,
// newest first, each with its size, write time and the lines it gained and lost.
// Nothing is executed in the folder.
func (m *Module) handleRunChanges(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	dto, root, err := m.runRoot(r, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := runChangesDTO{Folder: path.Base(strings.TrimRight(dto.WorkspacePath, "/")), Files: []changedFile{}}
	if root == nil {
		out.Folder = ""
		writeJSON(w, http.StatusOK, out)
		return
	}
	defer root.Close()
	start, since := runChangesSince(dto)
	out.Since = since
	ws, err := m.runWorkspace(r.Context(), mc.Tenant, dto, root)
	if err == nil {
		err = m.listsRunFolder(r.Context(), mc, ws)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	files, truncated, err := listChanges(root, ws, start)
	if err != nil {
		api.LogRequestFailed(r.Context(), err)
		writeJSON(w, http.StatusInternalServerError, errorBody("could not read the session's folder"))
		return
	}
	out.Files, out.Truncated = files, truncated
	writeJSON(w, http.StatusOK, out)
}

// handleRunOutputFile downloads one file of the session's folder as its exact bytes (?path=, relative to the folder), for a session in a new folder or in its own worktree, which no folder file read reaches. A session in a registered folder answers 409: its files are read from that folder, under its rights. Only a regular file inside the folder is served, never through a symlink, as an attachment of opaque type that a browser never renders.
func (m *Module) handleRunOutputFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	dto, root, err := m.runRoot(r, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if root == nil {
		writeJSON(w, http.StatusNotFound, errorBody("this session has no folder"))
		return
	}
	defer root.Close()
	if dto.WorkspaceRef != "" && dto.WorktreeBranch == "" {
		writeJSON(w, http.StatusConflict, errorBody("this session works in a registered folder; download its files from the folder"))
		return
	}
	clean, err := cleanFolderPath(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("path must name a file inside the session's folder"))
		return
	}
	// The workspace's allowed subpaths apply before anything is opened, on the path with
	// its links resolved, and the open checks where the descriptor really is.
	ws, err := m.runWorkspace(r.Context(), mc.Tenant, dto, root)
	if err == nil {
		err = m.readsRunFolder(r.Context(), mc, ws)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	info, err := root.Lstat(clean)
	if err != nil || !info.Mode().IsRegular() {
		writeJSON(w, http.StatusNotFound, api.ErrorBody("output_not_found", "no such file in the session's folder"))
		return
	}
	abs, err := ws.jail(clean, true)
	if err != nil {
		if errors.Is(err, errFileNotExist) {
			writeJSON(w, http.StatusNotFound, api.ErrorBody("output_not_found", "no such file in the session's folder"))
			return
		}
		writeRunErr(w, r, mapFSErr(err))
		return
	}
	f, _, err := ws.openRegularForRead(abs)
	var refusal *runErr
	if errors.As(err, &refusal) && refusal.status == http.StatusForbidden {
		writeRunErr(w, r, err)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusNotFound, api.ErrorBody("output_not_found", "no such file in the session's folder"))
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(clean)}))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// sessionsRunOutputFileRoute reports the single-file download of a session's output.
func sessionsRunOutputFileRoute(method, pattern string) bool {
	return method == http.MethodGet && pattern == "/runs/{ref}/outputs/file"
}

// runChangesSince is when the run's changes start: its start, or its creation, less the
// slack; zero, with since empty, when neither can be read.
func runChangesSince(dto runDTO) (start time.Time, since string) {
	since = dto.StartedAt
	if since == "" {
		since = dto.CreatedAt
	}
	start, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return time.Time{}, ""
	}
	return start.Add(-changesSlack), since
}

// handleRunOutputs lists the files the session made or changed in its folder since it started, each with its name, size and modification time, newest first, leaving out the Markdown copies the engine writes beside a document it converts for a message. Nothing is executed in the folder.
func (m *Module) handleRunOutputs(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	dto, root, err := m.runRoot(r, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := runOutputsDTO{Files: []runOutput{}}
	if root == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	defer root.Close()
	start, _ := runChangesSince(dto)
	ws, err := m.runWorkspace(r.Context(), mc.Tenant, dto, root)
	if err == nil {
		err = m.listsRunFolder(r.Context(), mc, ws)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	files, truncated, err := listChanges(root, ws, start)
	if err != nil {
		api.LogRequestFailed(r.Context(), err)
		writeJSON(w, http.StatusInternalServerError, errorBody("could not read the session's folder"))
		return
	}
	for _, f := range files {
		if !isDocumentCopy(root, f.Path) {
			out.Files = append(out.Files, runOutput{Name: f.Path, Size: f.Size, ModifiedAt: f.ModifiedAt})
		}
	}
	out.Truncated = truncated
	writeJSON(w, http.StatusOK, out)
}

// runWorkspace is the workspace policy that governs reads in the run's folder: its allowed
// subpaths, rooted at the run's own folder, which may be a checkout apart from the
// workspace's. A workspace that cannot be resolved refuses, never opens the folder up.
func (m *Module) runWorkspace(ctx context.Context, tenant model.TenantID, dto runDTO, root *os.Root) (*resolvedWorkspace, error) {
	ws, err := m.runWorkspaceAt(ctx, tenant, dto.WorkspaceRef, root.Name())
	if err != nil {
		return nil, err
	}
	// A run in the registered folder reads the folder that was judged: the run's root,
	// opened by its path, must be the directory the resolution held.
	if ws.root != nil {
		held, herr := ws.root.Stat(".")
		opened, oerr := root.Stat(".")
		ws.close()
		if herr != nil || oerr != nil || !os.SameFile(held, opened) {
			return nil, folderRootChanged
		}
	}
	ws.root = root // the caller's, which it closes
	return ws, nil
}

// runWorkspaceAt is runWorkspace for a run's workspace_ref and folder path. When the run's
// folder is the registered folder, the result keeps the root the resolution holds, and the
// caller closes it; a run in its own worktree gets the folder's policy only.
func (m *Module) runWorkspaceAt(ctx context.Context, tenant model.TenantID, workspaceRef, folder string) (*resolvedWorkspace, error) {
	ws := &resolvedWorkspace{}
	if workspaceRef != "" {
		var err error
		if ws, err = m.resolveWorkspace(ctx, tenant, workspaceRef); err != nil {
			return nil, err
		}
	}
	rootReal, err := filepath.EvalSymlinks(folder)
	if err != nil {
		ws.close()
		return nil, mapFSErr(err)
	}
	if rootReal != ws.rootReal {
		ws.close()
	}
	ws.rootReal = rootReal
	return ws, nil
}

// readsRunFolder is the question every run route that serves what a file of a registered
// folder holds asks first: the folder's content read (sessions:workspace-content:read, with
// the trustee read on the folder), the question the folder's own file read asks. Reading a
// session's output does not answer it: a person whose role lists the folder without reading
// it, or whose grant on it is gone, reads no file of it through a session of theirs either.
func (m *Module) readsRunFolder(ctx context.Context, mc api.ModuleContext, ws *resolvedWorkspace) error {
	return m.asksRunFolder(ctx, mc, ws, permWsContent)
}

// listsRunFolder is the question every run route that names what a registered folder holds
// now asks first (its changed files, their sizes and times, its Git state): the folder's
// read (sessions:workspace:read, with the trustee read on the folder), the question the
// folder's own file list asks. A person whose role lists the folder without reading its files
// keeps these lists; one who lost the folder sees nothing of it through a session of theirs.
func (m *Module) listsRunFolder(ctx context.Context, mc api.ModuleContext, ws *resolvedWorkspace) error {
	return m.asksRunFolder(ctx, mc, ws, permWsRead)
}

// asksRunFolder asks permission, with the trustee read, on the registered folder a run works
// in. A session in a folder of its own (no registered folder, ws.id empty) has nothing to ask.
func (m *Module) asksRunFolder(ctx context.Context, mc api.ModuleContext, ws *resolvedWorkspace, permission auth.Permission) error {
	if ws == nil || ws.id.IsZero() {
		return nil
	}
	return m.authorizeWorkspaceRight(ctx, mc, permission, auth.TrusteeRead, auth.ResourceAttrs{Kind: "resource", ID: ws.id.String()})
}

// inScopeFiles keeps the files of list that lie inside the workspace's allowed subpaths.
func (ws *resolvedWorkspace) inScopeFiles(files []worktreeDiffFile) []worktreeDiffFile {
	if len(ws.allowSubpaths) == 0 {
		return files
	}
	kept := make([]worktreeDiffFile, 0, len(files))
	for _, f := range files {
		if underAllowedSubpath(ws.rootReal, ws.allowSubpaths, filepath.Join(ws.rootReal, filepath.FromSlash(f.Path))) {
			kept = append(kept, f)
		}
	}
	return kept
}

// handleRunChangedFile returns the current text of one file in the run's folder, or with
// rev=HEAD the text git HEAD holds for it (?path=, relative to the folder; at most 256 KiB;
// 404 when the folder has no readable git history or HEAD has no such file).
// With turn and side=start|end|current, reads that turn snapshot instead of the live file.
func (m *Module) handleRunChangedFile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	rev := r.URL.Query().Get("rev")
	switch rev {
	case "", headRev:
	default:
		writeJSON(w, http.StatusBadRequest, errorBody("rev must be HEAD"))
		return
	}
	dto, root, err := m.runRoot(r, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if root == nil {
		writeJSON(w, http.StatusNotFound, errorBody("this session has no folder"))
		return
	}
	defer root.Close()
	file, err := cleanFolderPath(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("path must name a file inside the session's folder"))
		return
	}
	ws, err := m.runWorkspace(r.Context(), mc.Tenant, dto, root)
	if err == nil {
		err = m.readsRunFolder(r.Context(), mc, ws)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if !underAllowedSubpath(ws.rootReal, ws.allowSubpaths, filepath.Join(ws.rootReal, filepath.FromSlash(file))) {
		writeRunErr(w, r, mapFSErr(errTraversal))
		return
	}
	if r.URL.Query().Has("turn") {
		m.readTurnFile(w, r, mc, root, ws)
		return
	}
	// Only what a view of the session's changes lists is served: never any other file of
	// the folder, live or at HEAD.
	if since, _ := runChangesSince(dto); !isSessionChange(root, file, since) {
		writeJSON(w, http.StatusNotFound, errorBody(errNotAChange.Error()))
		return
	}
	var out runChangedFileDTO
	if rev == headRev {
		out, err = readHeadFile(root, file)
	} else {
		out, err = readChangedFile(root, ws, file)
	}
	var refusal *runErr
	switch {
	case errors.Is(err, fs.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, errorBody("path must name a file inside the session's folder"))
	case errors.Is(err, errNoRepository), errors.Is(err, errNotInHead):
		writeJSON(w, http.StatusNotFound, errorBody(err.Error()))
	case errors.Is(err, errHeadTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody(err.Error()))
	case errors.As(err, &refusal):
		writeRunErr(w, r, err)
	case err != nil:
		writeJSON(w, http.StatusNotFound, errorBody("no such file in the session's folder"))
	default:
		writeJSON(w, http.StatusOK, out)
	}
}
