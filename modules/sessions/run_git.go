// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// The local publication preparation uses the session runner's OS boundary, with
// no provider home, publication credential, inherited environment or transport.
type sessionGit struct {
	module      *Module
	dir, preset string
	workspace   *resolvedWorkspace
	tenant      model.TenantID
	record      model.Record
	// held are the folders a legal hold covers that this Git works in: the registered folder's
	// (resolveLaunchWorkspace) or the session's own folder (runFolderHeld).
	held []string
	// git is dir's Git layout as it was read when this Git was opened (openRunGit); nil reads it
	// at each use (layout).
	git *gitlayout.Layout
	// gitDirs are the Git directories of that layout outside dir and outside the registered
	// folder (gitDirsOutside). gitUnderHold are those of them that a legal hold covers: dir is a linked
	// worktree of a held repository, which this Git only reads.
	gitDirs, gitUnderHold []string
}

// layout is dir's Git layout: the one read when this Git was opened, whatever dir's .git says now.
func (g sessionGit) layout() (gitlayout.Layout, bool) {
	if g.git == nil {
		return g.workspace.gitLayout(g.dir)
	}
	return *g.git, g.git.GitDir != ""
}

type runGitStatus struct {
	gitpublish.LocalStatus
	Writable   bool `json:"writable"`
	Repository bool `json:"repository"`
	// Head is the commit and tree HEAD holds, which a publication of the folder names;
	// absent while the branch has no commit.
	Head *runGitHead `json:"head,omitempty"`
	// Ship is what a ship would commit now and what it would leave out, when the read
	// asks for it (?ship=1): this session's changes alone are committed (run_ship_own.go).
	Ship *runShipPreview `json:"ship,omitempty"`
	// Hunks are one file's staged and unstaged hunks, when the read names it (?path=).
	Hunks *gitpublish.LocalHunks `json:"hunks,omitempty"`
	// Operation is the merge, rebase or cherry-pick paused in the folder, if any.
	Operation *runGitOperation `json:"operation,omitempty"`
	// Conflict is the named file's base, ours, theirs and work-tree text when it is in
	// conflict (?path=); such a file has no hunks.
	Conflict *gitpublish.LocalConflict `json:"conflict,omitempty"`
}

type runGitOperation struct {
	Kind string `json:"kind"`
}

// operation names the merge, rebase or cherry-pick paused in the folder, from the
// state files Git keeps for it in the folder's Git directory, as Git's own status
// reads them. Nothing is written or executed.
func (g sessionGit) operation() string {
	layout, ok := g.layout()
	if !ok {
		return ""
	}
	root, err := os.OpenRoot(layout.GitDir)
	if err != nil {
		return ""
	}
	defer root.Close()
	present := func(name string) bool { _, err := root.Lstat(name); return err == nil }
	switch {
	case present("rebase-merge") || (present("rebase-apply") && !present("rebase-apply/applying")):
		return "rebase"
	case present("CHERRY_PICK_HEAD"):
		return "cherry-pick"
	case present("MERGE_HEAD"):
		return "merge"
	}
	return ""
}

// runsPrograms reports whether continuing the paused rebase or cherry-pick would make
// Git run a program the session's tool chose: an exec step, or a merge strategy that
// is not built into Git. The engine continues only what Git replays itself. State it
// cannot read counts as such a program.
func (g sessionGit) runsPrograms(kind string) bool {
	layout, ok := g.layout()
	if !ok {
		return true
	}
	root, err := os.OpenRoot(layout.GitDir)
	if err != nil {
		return true
	}
	defer root.Close()
	read := func(name string) (string, bool) {
		f, err := root.Open(name)
		if errors.Is(err, os.ErrNotExist) {
			return "", true
		}
		if err != nil {
			return "", false
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, changesMaxFileSize+1))
		return string(raw), err == nil && len(raw) <= changesMaxFileSize
	}
	switch kind {
	case "rebase":
		todo, ok1 := read("rebase-merge/git-rebase-todo")
		strategy, ok2 := read("rebase-merge/strategy")
		if !ok1 || !ok2 {
			return true
		}
		// Git writes the file only for a chosen strategy, and reads it as one line.
		if _, err := root.Lstat("rebase-merge/strategy"); err == nil && !builtinStrategy(oneLine(strategy)) {
			return true
		}
		if todoRunsPrograms(todo) {
			return true
		}
	case "cherry-pick":
		opts, ok := read("sequencer/opts")
		if !ok {
			return true
		}
		if optsRunPrograms(opts) {
			return true
		}
	}
	return false
}

// optsRunPrograms reports whether a cherry-pick's sequencer/opts may name a merge
// strategy that is not built into Git, whose program Git would run. The file is Git
// config syntax, where section and key names ignore case and a key may share its
// section's line, so the guard reads it conservatively: every line that mentions a
// strategy must be a strategy-option, or the key strategy alone with a built-in name as
// its whole value, spelled as Git spells it.
func optsRunPrograms(opts string) bool {
	for _, line := range strings.Split(opts, "\n") {
		// Git's config reader takes CRLF as a newline and drops only the spaces and
		// tabs around a key and an unquoted value; any other byte stays in the name.
		line = strings.TrimSuffix(line, "\r")
		if !strings.Contains(strings.ToLower(line), "strategy") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		key, value = strings.Trim(key, " \t"), strings.Trim(value, " \t")
		switch {
		case found && strings.EqualFold(key, "strategy-option"):
		case found && strings.EqualFold(key, "strategy") && value != "" && builtinStrategy(value):
		default:
			return true
		}
	}
	return false
}

// oneLine is a state file as Git's read_oneliner reads it: its last newline, and a
// carriage return before that newline, dropped, and nothing else.
func oneLine(s string) string {
	if t, ok := strings.CutSuffix(s, "\n"); ok {
		return strings.TrimSuffix(t, "\r")
	}
	return s
}

// builtinStrategy reports whether Git merges with name itself rather than running
// git-merge-<name>.
func builtinStrategy(name string) bool {
	switch name {
	case "ort", "recursive", "resolve", "octopus", "ours", "subtree":
		return true
	}
	return false
}

// todoRunsPrograms reports whether a rebase todo holds an exec step, read as Git's
// sequencer reads it: the command word is the line's first word, after leading
// whitespace and up to any whitespace (Git ends it at a space, a tab or a carriage
// return), and x is exec. Case is ignored, so a spelling Git would refuse is refused too.
func todoRunsPrograms(todo string) bool {
	for _, line := range strings.Split(todo, "\n") {
		if words := strings.Fields(line); len(words) > 0 {
			if word := strings.ToLower(words[0]); word == "exec" || word == "x" {
				return true
			}
		}
	}
	return false
}

// conflicted reports whether the status lists rel as a file in conflict.
func conflicted(files []gitpublish.LocalFile, rel string) bool {
	for _, f := range files {
		if f.Path == rel && unmerged(f.Index, f.Worktree) {
			return true
		}
	}
	return false
}

// unmerged reports whether a status pair is a file in conflict.
func unmerged(index, worktree string) bool {
	switch index + worktree {
	case "DD", "AU", "UD", "UA", "DU", "AA", "UU":
		return true
	}
	return false
}

type runGitHead struct {
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
}

// head reads HEAD's commit and tree through the same read-only confined Git; nil, nil
// when the branch has no commit yet.
func (g sessionGit) head(ctx context.Context) (*runGitHead, error) {
	commit, err := g.exec(ctx, []string{"rev-parse", "--verify", "--quiet", "HEAD^{commit}"}, "", nil)
	var exit *gitpublish.LocalCommandExit
	if errors.As(err, &exit) && exit.Code == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tree, err := g.exec(ctx, []string{"rev-parse", "--verify", "HEAD^{tree}"}, "", nil)
	if err != nil {
		return nil, err
	}
	h := &runGitHead{Commit: strings.TrimSpace(commit), Tree: strings.TrimSpace(tree)}
	if !validGitObjectID(h.Commit) || !validGitObjectID(h.Tree) {
		return nil, conflictErr("git did not name the commit and tree of HEAD")
	}
	return h, nil
}

// writeRefusal is why g may not change its folder, nil when it may: a folder a legal hold
// covers is refused with the hold's 423 (a branch switch, a commit, a rewind or a merge
// rewrites files the hold keeps), and so is a linked worktree of a held repository (its index, a
// commit and a branch are written there); any other folder g may not write, with 403 and why.
func (g sessionGit) writeRefusal(why string) error {
	if len(g.held) > 0 {
		return &codedRunErr{&runErr{http.StatusLocked, "this folder is under a legal hold; its files cannot be changed through Git until the hold is released"}, "legal_hold"}
	}
	if len(g.gitUnderHold) > 0 {
		return heldGitErr(noHeldGitWrite)
	}
	if !g.writable() {
		return &runErr{http.StatusForbidden, why}
	}
	return nil
}

// noHeldGitWrite is what the console's Git answers in a linked worktree of a held repository.
const noHeldGitWrite = "nothing can be changed through Git until the hold is released"

func (g sessionGit) writable() bool {
	return g.preset != PresetReadOnly && len(g.gitUnderHold) == 0 && (g.workspace == nil ||
		(g.workspace.mountMode != mountRO && len(g.workspace.allowSubpaths) == 0 && len(g.workspace.readOnlyFolders) == 0))
}
func (g sessionGit) status(ctx context.Context) (runGitStatus, error) {
	reader := g
	reader.preset = PresetReadOnly
	s, err := reader.local().Status(ctx)
	if g.workspace != nil && len(g.workspace.allowSubpaths) > 0 {
		files := s.Files[:0]
		for _, f := range s.Files {
			if underAllowedSubpath(g.dir, g.workspace.allowSubpaths, filepath.Join(g.dir, filepath.FromSlash(f.Path))) {
				files = append(files, f)
			}
		}
		s.Files = files
	}
	if err != nil {
		return runGitStatus{LocalStatus: s, Writable: g.writable()}, err
	}
	g.markFiles(s.Files, s.Unborn)
	head, err := reader.head(ctx)
	status := runGitStatus{LocalStatus: s, Writable: g.writable(), Head: head}
	if kind := g.operation(); kind != "" {
		status.Operation = &runGitOperation{Kind: kind}
	}
	return status, err
}

// markFiles sets each listed file's size and write time from the work tree, and counts the
// lines of a file with no committed side (untracked, or any file before the first commit):
// all of them are added and none removed. A binary file, one past changesMaxFileSize and
// one that cannot be read keep no counts. Nothing is executed: the folder is read through
// os.Root, as the changes read does (run_changes.go).
func (g sessionGit) markFiles(files []gitpublish.LocalFile, unborn bool) {
	root, err := os.OpenRoot(g.dir)
	if err != nil {
		return
	}
	defer root.Close()
	for i := range files {
		f := &files[i]
		info, err := root.Lstat(f.Path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		size := info.Size()
		f.Size, f.ModifiedAt = &size, info.ModTime().UTC().Format(time.RFC3339)
		if f.Added != nil || (!unborn && f.Index != "?") || size > changesMaxFileSize {
			continue
		}
		if n, ok := fileLines(root, f.Path); ok {
			f.Added, f.Removed = &n, new(int)
		}
	}
}

// fileLines counts a text file's lines as git does: a last line without a newline counts.
// A file with a NUL byte is binary, as git judges it, and has no count.
func fileLines(root *os.Root, rel string) (int, bool) {
	f, err := root.Open(rel)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, changesMaxFileSize+1))
	if err != nil || len(buf) > changesMaxFileSize || bytes.IndexByte(buf, 0) >= 0 {
		return 0, false
	}
	n := bytes.Count(buf, []byte{'\n'})
	if len(buf) > 0 && buf[len(buf)-1] != '\n' {
		n++
	}
	return n, true
}
func (g sessionGit) stage(ctx context.Context, paths []string, unstage bool) error {
	if err := g.writeRefusal("this session folder is read-only or has restricted folder access; Git changes are unavailable"); err != nil {
		return err
	}
	return g.local().Stage(ctx, paths, unstage)
}

// errHunkChanged is 409 with its own code: the console reads the file's hunks again.
var errHunkChanged = &codedRunErr{conflictErr(gitpublish.ErrHunkChanged.Error()), "hunk_changed"}

// hunks lists one file's staged and unstaged hunks, read as the status is: read-only,
// and only inside the folders the session may read.
func (g sessionGit) hunks(ctx context.Context, rel string) (gitpublish.LocalHunks, error) {
	if err := g.allowedPath(rel); err != nil {
		return gitpublish.LocalHunks{}, err
	}
	reader := g
	reader.preset = PresetReadOnly
	return reader.local().Hunks(ctx, rel)
}

// stageHunk stages, or unstages, the one hunk of rel that id names. The patch is
// built from Git's own diff of rel and applied to the index only.
func (g sessionGit) stageHunk(ctx context.Context, rel, id string, unstage bool) error {
	if err := g.writeRefusal("this session folder is read-only or has restricted folder access; Git changes are unavailable"); err != nil {
		return err
	}
	err := g.local().StageHunk(ctx, rel, id, unstage)
	if errors.Is(err, gitpublish.ErrHunkChanged) {
		return errHunkChanged
	}
	return err
}

var (
	errNoConflict    = &codedRunErr{conflictErr(gitpublish.ErrNoConflict.Error()), "no_conflict"}
	errNothingPaused = &codedRunErr{conflictErr("no merge, rebase or cherry-pick is paused in this folder"), "nothing_paused"}
	errRunsPrograms  = &codedRunErr{conflictErr("continuing would run a command or merge program the session chose; continue it in a terminal"), "runs_programs"}
)

// conflict reads one conflicted file's sides and its work-tree text, read-only.
func (g sessionGit) conflict(ctx context.Context, rel string) (gitpublish.LocalConflict, error) {
	if err := g.allowedPath(rel); err != nil {
		return gitpublish.LocalConflict{}, err
	}
	reader := g
	reader.preset = PresetReadOnly
	c, err := reader.local().Conflict(ctx, rel)
	if errors.Is(err, gitpublish.ErrNoConflict) {
		return c, errNoConflict
	}
	if err != nil || !c.Text {
		return c, err
	}
	// The work tree is read as the changes read reads it: through os.Root, run nothing.
	root, err := os.OpenRoot(g.dir)
	if err != nil {
		return c, err
	}
	defer root.Close()
	f, err := root.Open(rel)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, changesMaxFileSize+1))
	if err != nil {
		return c, err
	}
	if len(raw) > changesMaxFileSize || bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return gitpublish.LocalConflict{Path: rel}, nil
	}
	text := string(raw)
	c.Working = &text
	return c, nil
}

// resolve settles one conflicted file by a side or by the person's text.
func (g sessionGit) resolve(ctx context.Context, rel, side string, content *string) error {
	if err := g.writeRefusal("this session folder does not permit Git changes"); err != nil {
		return err
	}
	if err := g.allowedPath(rel); err != nil {
		return err
	}
	// A path that leaves the folder is the caller's error (400), whatever the folders
	// above it are; only a path inside it has parents to check.
	if err := gitpublish.CheckLocalPath(rel); err != nil {
		return err
	}
	if err := g.realParents(rel); err != nil {
		return err
	}
	err := g.local().Resolve(ctx, rel, side, content)
	if errors.Is(err, gitpublish.ErrNoConflict) {
		return errNoConflict
	}
	return err
}

// continueOperation finishes the paused merge, rebase or cherry-pick as the person.
func (g sessionGit) continueOperation(ctx context.Context, p auth.Principal) error {
	if err := g.writeRefusal("this session folder does not permit Git changes"); err != nil {
		return err
	}
	if p.Kind != auth.KindUser {
		return badRequest("sign in with your user profile to continue")
	}
	kind := g.operation()
	if kind == "" {
		return errNothingPaused
	}
	if g.runsPrograms(kind) {
		return errRunsPrograms
	}
	return g.local().Continue(ctx, kind, p.DisplayName, p.Email)
}

// abortOperation ends the paused merge, rebase or cherry-pick.
func (g sessionGit) abortOperation(ctx context.Context) error {
	if err := g.writeRefusal("this session folder does not permit Git changes"); err != nil {
		return err
	}
	kind := g.operation()
	if kind == "" {
		return errNothingPaused
	}
	return g.local().Abort(ctx, kind)
}

var errNoConflicts = &codedRunErr{conflictErr("no file of the paused operation is in conflict; continue or abort it"), "no_conflict"}

// maxAgentResolveList is the most bytes of quoted file names the turn lists, far under
// the input bound (maxWorkTextInputBytes); the rest are counted.
const maxAgentResolveList = 32 * 1024

// agentResolvePrompt is the one turn «Resolve with the agent» sends the session's tool,
// written by the engine from Git's state and never by the caller. Each name is quoted, so
// no file name adds a line of instruction.
func agentResolvePrompt(kind string, files []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "A %s is paused in this folder on conflicts in these files:\n", kind)
	listed := 0
	for _, f := range files {
		q := strconv.Quote(f)
		if b.Len()+len(q)+3 > maxAgentResolveList {
			break
		}
		b.WriteString("- " + q + "\n")
		listed++
	}
	if rest := len(files) - listed; rest > 0 {
		fmt.Fprintf(&b, "- and %d more; run git status to list them.\n", rest)
	}
	fmt.Fprintf(&b, "Resolve every conflict in these files. Edit each file so it keeps what both sides meant, "+
		"and leave no conflict marker (<<<<<<<, ======= or >>>>>>>). Change no other file. "+
		"Do not run git add, git commit, git %[1]s --continue or git %[1]s --abort: the person reviews "+
		"your edits as a diff, marks each file resolved and continues. When you are done, say in one "+
		"short paragraph per file what you kept from each side.", kind)
	return b.String()
}

// resolveWithAgent sends the session's tool one turn that asks it to resolve the
// conflicts of the merge, rebase or cherry-pick paused in its folder. It is both a Git
// write of the folder (sessions:git:write by the route, the work lease, a writable
// folder, the audit intent sealed first) and a turn of the person's own session
// (sessions:run:write, the steering rule of /input). The tool's edits land in the work
// tree; the person reviews them there before marking each file resolved.
func (m *Module) resolveWithAgent(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !mc.Admits(r.Context(), permRunWrite, mc.Resource) {
		writeJSON(w, http.StatusForbidden, errorBody("sending the session's tool a turn requires sessions:run:write"))
		return
	}
	if m.refuseForeignSteering(w, r, mc) {
		return
	}
	var body struct {
		WorkLeaseFence *int64 `json:"work_lease_fence,omitempty"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.WorkLeaseFence != nil && *body.WorkLeaseFence <= 0 {
		writeRunErr(w, r, badRequest("work_lease_fence must be positive"))
		return
	}
	ref := chi.URLParam(r, "ref")
	prompt, err := m.beginResolveWithAgent(r.Context(), mc, ref, body.WorkLeaseFence)
	if err != nil {
		writeRuntimeControlErr(w, r, err)
		return
	}
	if body.WorkLeaseFence != nil {
		err = m.TextForWork(r.Context(), mc.Tenant, ref, *body.WorkLeaseFence, prompt)
	} else {
		// No document mention is expanded: the turn holds file names, not the person's text.
		_, err = m.sendTextInputAttempt(r.Context(), mc.Tenant, ref, prompt, false)
	}
	if err != nil {
		writeInputErr(w, r, err, "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// beginResolveWithAgent reads the paused operation and its files in conflict, writes the
// turn, seals the audit intent over the fence and that turn, and frees the run lock
// before the turn is sent.
func (m *Module) beginResolveWithAgent(ctx context.Context, mc api.ModuleContext, ref string, fence *int64) (string, error) {
	g, rec, release, err := m.openRunGit(ctx, mc.Tenant, ref)
	if err != nil {
		return "", err
	}
	defer release()
	kind := g.operation()
	if kind == "" {
		return "", errNothingPaused
	}
	status, err := g.status(ctx)
	if err != nil {
		return "", err
	}
	var files []string
	for _, f := range status.Files {
		if unmerged(f.Index, f.Worktree) {
			files = append(files, f.Path)
		}
	}
	if len(files) == 0 {
		return "", errNoConflicts
	}
	turn := agentResolvePrompt(kind, files)
	request := struct {
		WorkLeaseFence *int64 `json:"work_lease_fence,omitempty"`
		Turn           string `json:"turn"`
	}{fence, turn}
	if err := m.beginRunGitWrite(ctx, mc.Tenant, rec, g, mc.Principal, "resolve-with-agent", request, fence); err != nil {
		return "", err
	}
	return turn, nil
}

// realParents refuses rel when a folder above it is a symbolic link, so a resolve that
// deletes the file (git rm unlinks through such a link) stays in the session folder by
// the engine's own check, not only by the OS policy. A parent that does not exist is
// fine: Git has nothing to unlink there.
func (g sessionGit) realParents(rel string) error {
	root, err := os.OpenRoot(g.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		info, err := root.Lstat(strings.Join(parts[:i], "/"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !info.IsDir() {
			return &runErr{http.StatusConflict, "a folder above this file is a link; resolve it in the folder itself"}
		}
	}
	return nil
}

// allowedPath refuses a file outside the folders a session with restricted folder
// access may read; the status read leaves those files out the same way.
func (g sessionGit) allowedPath(rel string) error {
	if g.workspace == nil || len(g.workspace.allowSubpaths) == 0 || underAllowedSubpath(g.dir, g.workspace.allowSubpaths, filepath.Join(g.dir, filepath.FromSlash(rel))) {
		return nil
	}
	return &runErr{http.StatusForbidden, "this file is outside the folders the session may read"}
}

func (g sessionGit) commit(ctx context.Context, message string, p auth.Principal) error {
	if err := g.writeRefusal("this session folder does not permit Git changes"); err != nil {
		return err
	}
	if p.Kind != auth.KindUser {
		return badRequest("sign in with your user profile to commit")
	}
	if err := gitpublish.CommitInput(message, p.DisplayName, p.Email); err != nil {
		return err
	}
	message, err := g.commitMessage(ctx, message)
	if err != nil {
		return err
	}
	return g.local().Commit(ctx, message, p.DisplayName, p.Email)
}
func (g sessionGit) branch(ctx context.Context, name string, create bool) error {
	if err := g.writeRefusal("this session folder does not permit Git changes"); err != nil {
		return err
	}
	return g.local().Branch(ctx, name, create)
}

// initialize makes a session folder that is not a Git repository one (git init, branch
// main): the one session Git write that runs where no repository is yet, under the same
// confinement, environment and offline boundary as every other.
func (g sessionGit) initialize(ctx context.Context) error {
	if err := g.writeRefusal("this session folder does not permit Git changes"); err != nil {
		return err
	}
	if _, ok := g.layout(); ok {
		return conflictErr("this session folder is already a Git repository")
	}
	_, err := g.run(ctx, nil, nil, []string{"init", "--quiet", "--initial-branch=main"}, "", nil)
	return err
}

// errFolderNotGit is 404 as it always was, with its own code: the console tells it from a
// missing session.
var errFolderNotGit = &codedRunErr{&runErr{http.StatusNotFound, "this session folder is not a Git repository"}, "not_a_git_repository"}

// sessionGitOutputLimit is the most standard output one confined Git command may hand back: past
// it the command fails (422) rather than hand back a cut answer.
const sessionGitOutputLimit = 1024 * 1024

func (g sessionGit) exec(ctx context.Context, args []string, input string, identity []string) (string, error) {
	layout, ok := g.layout()
	if !ok {
		return "", errFolderNotGit
	}
	return g.run(ctx, []string{"--git-dir=" + layout.GitDir, "--work-tree=" + g.dir, "--literal-pathspecs"},
		[]EnvVar{{"GIT_COMMON_DIR", layout.CommonDir}}, args, input, identity)
}

// stream is exec for a command whose input or answer grows with the folder: stdin is read
// from in and stdout handed to out as Git prints it, with no limit but what out accepts.
func (g sessionGit) stream(ctx context.Context, args []string, in io.Reader, out io.Writer, identity []string) error {
	layout, ok := g.layout()
	if !ok {
		return errFolderNotGit
	}
	repo := []string{"--git-dir=" + layout.GitDir, "--work-tree=" + g.dir}
	// git check-ignore rejects --literal-pathspecs ("pathspec magic not supported").
	if len(args) == 0 || (args[0] != "check-ignore" && args[0] != "check-attr") {
		repo = append(repo, "--literal-pathspecs")
	}
	return g.runIO(ctx, repo,
		[]EnvVar{{"GIT_COMMON_DIR", layout.CommonDir}}, args, in, out, identity)
}

// local is the folder's repository as gitpublish works on it.
func (g sessionGit) local() gitpublish.LocalRepository {
	return gitpublish.LocalRepository{Run: g.exec, Stream: g.stream}
}

// confinement is the policy of a session Git command, built as a session's launch in the
// same folder builds it (childSpec): in the registered folder its Git layout is read where
// the folder was judged, never by its name again, and a linked worktree's Git directories
// as they were judged; in a worktree of its own, the repository's
// Git directories inside the registered folder are granted as the held folder has them
// (judgedDirs). A folder the run holds no workspace for is read by its name, as before.
func (g sessionGit) confinement() (*confine.Policy, []confine.ReadFile) {
	layout, _ := g.layout()
	if g.workspace == nil {
		return g.module.confinementWithLayout(g.dir, nil, g.preset, layout), nil
	}
	policy, judged := g.module.folderConfinement(g.workspace, g.dir, layout, nil, g.preset)
	if policy == nil || g.dir == g.workspace.rootReal {
		// In the registered folder, a linked worktree's Git directories as they were judged.
		return policy, judged
	}
	return policy, judgedDirs(g.workspace, policy)
}

// run is one confined Git command in the session folder: repo names the repository it
// works on (empty only for init) and repoEnv its environment.
func (g sessionGit) run(ctx context.Context, repo []string, repoEnv []EnvVar, args []string, input string, identity []string) (string, error) {
	stdout := &cappedBuffer{limit: sessionGitOutputLimit}
	if err := g.runIO(ctx, repo, repoEnv, args, strings.NewReader(input), stdout, identity); err != nil {
		return "", err
	}
	if stdout.buf.Len() >= stdout.limit {
		return "", &runErr{http.StatusUnprocessableEntity, "Git output exceeds the session limit; narrow the changes before retrying"}
	}
	return stdout.buf.String(), nil
}

// runIO is run with stdin read from in and stdout written to out.
func (g sessionGit) runIO(ctx context.Context, repo []string, repoEnv []EnvVar, args []string, in io.Reader, out io.Writer, identity []string) error {
	program, err := exec.LookPath("git")
	if err != nil {
		return &runErr{http.StatusServiceUnavailable, "Git is unavailable on this server"}
	}
	policy, judged := g.confinement()
	if policy == nil {
		return &runErr{http.StatusServiceUnavailable, "session Git requires OS confinement on this server"}
	}
	// Never inherit GIT_CONFIG_COUNT, GIT_EXEC_PATH, SSH helpers or provider homes.
	env := []EnvVar{{"PATH", os.Getenv("PATH")}, {"LANG", "C"}, {"LC_ALL", "C"},
		{"GIT_CONFIG_NOSYSTEM", "1"}, {"GIT_CONFIG_GLOBAL", "/dev/null"},
		{"GIT_TERMINAL_PROMPT", "0"}, {"GIT_NO_REPLACE_OBJECTS", "1"}, {"GIT_NO_LAZY_FETCH", "1"},
		{"GIT_OPTIONAL_LOCKS", "0"}}
	env = append(env, repoEnv...)
	for _, pair := range identity {
		name, value, _ := strings.Cut(pair, "=")
		env = append(env, EnvVar{name, value})
	}
	fixed := append(append([]string(nil), repo...),
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "protocol.allow=never",
		"-c", "diff.ignoreSubmodules=all", "-c", "submodule.recurse=false",
		"-c", "commit.gpgsign=false", "-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "checkout.workers=1")
	// A Git command runs what the repository's own configuration names (a clean or smudge
	// filter, a diff driver), which the session can write: it is ended with a cause when it
	// sees the host's processes and a second person joins (process_view_watch.go).
	ctx, endFor := context.WithCancelCause(ctx)
	defer endFor(nil)
	ctx, cancel := context.WithTimeout(ctx, worktreeGitTimeout)
	defer cancel()
	held := slices.Concat(g.held, g.gitUnderHold)
	// Local Git needs no provider or host endpoint. This also confines a filter
	// introduced by a concurrent writer between the config check and execution.
	spec := LaunchSpec{Program: program, Args: append(fixed, args...), Dir: g.dir, Env: env, Confinement: policy, ConfinementRequired: true,
		ConfinementRequireTruncateProtection: g.preset == PresetReadOnly || len(held) > 0, HeldFolders: held, NetworkPolicy: &egress.Policy{Offline: true}}
	if g.workspace != nil {
		spec.ConfinementFiles = g.workspace.readOnlyHandles
		spec.ConfinementJudgedDirs = judged
		if g.dir == g.workspace.rootReal {
			// The registered folder as it was judged, not what its name leads to now.
			spec.ConfinementFolder = g.workspace.folder
		}
	}
	keepDir := g.dir
	if g.workspace != nil && g.workspace.rootReal != "" {
		keepDir = g.workspace.rootReal
	}
	spec.ConfinementMounts.Isolate = g.module.personalFilesIsolation(keepDir)
	cmd, childEnv, state, release, err := g.module.confinedCommand(ctx, &procRunner{}, &spec)
	if err != nil {
		return childStartRefusal(held, "Git", err)
	}
	defer release()
	// A confined child like every other: on a server of two or more people it sees only its
	// own processes, or is refused where the host cannot give it that view.
	if state, childEnv, err = withPrivateProcesses(ctx, cmd, spec, childEnv, state); err != nil {
		return childStartRefusal(held, "Git", err)
	}
	if hostProcessView(state) {
		defer g.module.endWhenSecondPerson(func() { endFor(errGitSecondPerson) })()
	}
	cmd.Dir = g.dir
	for _, v := range childEnv {
		cmd.Env = append(cmd.Env, v.Name+"="+v.Value)
	}
	ready, closeNetwork, _, err := egress.Wrap(ctx, cmd, *spec.NetworkPolicy)
	if err != nil {
		return networkBoundaryErr(err)
	}
	defer closeNetwork()
	configureProcGroup(cmd)
	cmd.WaitDelay = worktreeGitWaitDelay
	stderr := &cappedBuffer{limit: worktreeGitOutputLimit}
	cmd.Stdout, cmd.Stderr, cmd.Stdin = out, stderr, in
	// The session guard goes in front last, as for every confined child: it starts the command
	// under its process init, and when Git ends it ends what a program started there (a filter)
	// left running. A cancellation closes the guard's watch instead of killing the group, which
	// holds the guard.
	guard, err := GuardSession(cmd)
	if err != nil {
		return fmt.Errorf("session Git could not start: %w", err)
	}
	if guard != nil {
		cmd.Cancel = func() error { guard.End(); return nil }
	}
	defer guard.End()
	if err = cmd.Start(); err != nil {
		return networkBoundaryErr(err)
	}
	guard.Started()
	if ready != nil {
		if err = ready(); err != nil {
			cancel()
			_ = cmd.Wait()
			return networkBoundaryErr(err)
		}
	}
	if err = cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			if errors.Is(context.Cause(ctx), errGitSecondPerson) {
				return errGitSecondPerson
			}
			return ctx.Err()
		}
		refused := &runErr{http.StatusConflict, "Git refused the operation: " + gitMessage(stderr.buf.String())}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return &gitpublish.LocalCommandExit{Code: exit.ExitCode(), Err: refused}
		}
		return fmt.Errorf("session Git could not finish: %w", err)
	}
	return nil
}

// runGitStatusRead is the Git status read of GET /runs/{ref}/git. A variable only so a
// test can hold a read in flight.
var runGitStatusRead = sessionGit.status

type runGitRequest struct {
	Paths []string `json:"paths,omitempty"`
	// Hunk names one hunk the status read listed, in place of paths (stage, unstage).
	Hunk *runGitHunk `json:"hunk,omitempty"`
	// Path, Side and Content resolve one conflicted file (resolve).
	Path           string  `json:"path,omitempty"`
	Side           string  `json:"side,omitempty"`
	Content        *string `json:"content,omitempty"`
	Message        string  `json:"message,omitempty"`
	Name           string  `json:"name,omitempty"`
	Create         bool    `json:"create,omitempty"`
	WorkLeaseFence *int64  `json:"work_lease_fence,omitempty"`
}

type runGitHunk struct {
	Path string `json:"path"`
	ID   string `json:"id"`
}

// openRunGit is the confined Git of one run: the run's folder, bound to its
// workspace and permission preset. release frees the run lock and the
// workspace's read-only handles. The run's workspace must still be the folder's.
// A Git write and anything that changes the run take it.
func (m *Module) openRunGit(ctx context.Context, tenant model.TenantID, runRef string) (sessionGit, model.Record, func(), error) {
	return m.openRunGitUnder(ctx, liveKey(tenant, runRef), tenant, runRef)
}

// openRunGitRead is openRunGit for a read of the folder (the Git status, the folder
// diff), under the run's read key instead of its control lock: a read changes nothing
// in the run, so an interrupt, an input or a stop never waits for one. The
// folder's checks and confinement are openRunGit's.
func (m *Module) openRunGitRead(ctx context.Context, tenant model.TenantID, runRef string) (sessionGit, model.Record, func(), error) {
	return m.openRunGitUnder(ctx, gitReadKey(tenant, runRef), tenant, runRef)
}

// gitReadKey admits one Git read of a run at a time, beside the run's control lock.
func gitReadKey(tenant model.TenantID, runRef string) string {
	return "git-read|" + liveKey(tenant, runRef)
}

// openRunGitUnder opens the run's confined Git holding key until release.
func (m *Module) openRunGitUnder(ctx context.Context, key string, tenant model.TenantID, runRef string) (g sessionGit, rec model.Record, release func(), err error) {
	unlock, err := m.rt.lockRunContext(ctx, key)
	if err != nil {
		return g, nil, nil, err
	}
	// held, not the named release: a bare return below overwrites release with nil.
	held := unlock
	defer func() {
		if err != nil {
			held()
		}
	}()
	rec, err = m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return g, nil, nil, err
	}
	if isolation := rec.String(colIsolation); isolation != "" && isolation != string(IsolationNative) {
		return g, nil, nil, &runErr{http.StatusUnprocessableEntity, "session Git requires native session isolation"}
	}
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, rec.String(colWorkspaceRef))
	if err != nil {
		return g, nil, nil, err
	}
	if ws != nil {
		held = func() { ws.close(); unlock() }
	}
	dir := rec.String(colRunWorkspacePath)
	if dir == "" {
		return g, nil, nil, &runErr{http.StatusNotFound, "this session has no folder"}
	}
	// A changed registration must never grant access to yesterday's folder.
	if ws != nil && rec.String(colRunWorktreeBranch) == "" {
		if resolvedPath(dir) != ws.rootReal {
			return g, nil, nil, &codedRunErr{&runErr{http.StatusConflict, "this session folder no longer matches its workspace"}, "folder_mismatch"}
		}
		dir = ws.rootReal // the folder that was judged, granted through its held handle
	}
	layout, _ := ws.gitLayout(dir)
	if ws != nil && rec.String(colRunWorktreeBranch) != "" {
		registered, registeredOK := ws.gitLayout(ws.rootReal)
		if !registeredOK || !layout.Linked() || layout.CommonDir != registered.CommonDir {
			return g, nil, nil, &runErr{http.StatusConflict, "this session worktree no longer belongs to its workspace"}
		}
	}
	preset := (LaunchIntent{PermissionMode: rec.String(colPermissionMode)}).Preset()
	heldFolders := ws.heldFiles()
	gitDirs, gitUnderHold := m.gitDirsOutside(ws, dir, layout), ws.heldGitDirs()
	if ws == nil || dir != ws.rootReal {
		// The resolution of the registered folder judged that folder's; these are the session's
		// own folder's or its worktree's.
		if gitUnderHold, err = m.heldAmong(ctx, tenant, gitDirs); err != nil {
			return g, nil, nil, err
		}
	}
	if ws == nil {
		// The session's own folder: a hold on the session, its person, its agent or the
		// organization covers it as it covers a registered folder.
		ownHeld, err := m.runFolderHeld(ctx, tenant, rec, runRef)
		if err != nil {
			return g, nil, nil, err
		}
		if ownHeld {
			heldFolders = []string{resolvedPath(dir)}
		}
	}
	if heldOrReadOnly(ws, len(heldFolders) > 0) {
		preset = PresetReadOnly
	}
	return sessionGit{module: m, dir: dir, preset: preset, workspace: ws, tenant: tenant, record: rec, held: heldFolders,
		git: &layout, gitDirs: gitDirs, gitUnderHold: gitUnderHold}, rec, held, nil
}

// beginRunGitWrite admits one change of the run's folder: no unfenced active
// work (or the caller's fence), a writable folder, and the audit intent sealed
// before the index, refs or worktree are touched. Neither a commit message nor
// file contents enter the ledger, only the hash of the request.
// paths are the paths a rewind restores or removes, kept as the folder's activity.
func (m *Module) beginRunGitWrite(ctx context.Context, tenant model.TenantID, rec model.Record, g sessionGit, p auth.Principal, op string, request any, fence *int64, paths ...string) error {
	var err error
	if fence != nil {
		_, err = m.assertRunWorkLease(ctx, tenant, rec.String(colRunRef), *fence)
	} else {
		err = m.refuseUnfencedActiveWork(ctx, tenant, rec)
	}
	if err != nil {
		return err
	}
	if err := g.writeRefusal("this session folder is read-only or has restricted folder access; Git changes are unavailable"); err != nil {
		return err
	}
	payload, _ := json.Marshal(request)
	hash := sha256.Sum256(payload)
	audit := wsMutationInput{workspaceRef: rec.String(colWorkspaceRef), op: "git-" + op, path: rec.String(colRunRef), contentHash: hex.EncodeToString(hash[:]), actor: p.Actor(), actorKind: p.ActorKind(),
		folder: g.dir}
	if op == "rewind" || (op == "resolve" && len(paths) > 0) {
		audit.paths = append([]string{}, paths...)
	}
	if g.workspace != nil {
		audit.workspaceID = g.workspace.id
	}
	return m.sealWorkspaceMutation(withActingUser(ctx, p), tenant, audit)
}

func (m *Module) handleRunGit(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.Data == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("runtime not available"))
		return
	}
	if r.Method == http.MethodPost && path.Base(r.URL.Path) == "resolve-with-agent" {
		// It sends a turn, which takes the run lock itself: it is not held here.
		m.resolveWithAgent(w, r, mc)
		return
	}
	open := m.openRunGit
	if r.Method == http.MethodGet {
		open = m.openRunGitRead
	}
	g, rec, release, err := open(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRuntimeControlErr(w, r, err)
		return
	}
	defer release()
	if r.Method == http.MethodGet {
		// The status lists names; one file's hunks and conflict sides are what it holds.
		err := m.listsRunFolder(r.Context(), mc, g.workspace)
		if err == nil && r.URL.Query().Has("path") {
			err = m.readsRunFolder(r.Context(), mc, g.workspace)
		}
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		status, err := runGitStatusRead(g, r.Context())
		if errors.Is(err, errFolderNotGit) {
			// Absence is a normal status of a session folder. Writes retain their
			// existing checks and errors; this read does not initialize Git.
			status = runGitStatus{LocalStatus: gitpublish.LocalStatus{
				Branches: []string{}, Files: []gitpublish.LocalFile{},
			}, Writable: g.writable()}
			err = nil
		} else if err == nil {
			status.Repository = true
			if r.URL.Query().Has("path") {
				rel := r.URL.Query().Get("path")
				if conflicted(status.Files, rel) {
					var c gitpublish.LocalConflict
					c, err = g.conflict(r.Context(), rel)
					status.Conflict = &c
				} else {
					var hunks gitpublish.LocalHunks
					hunks, err = g.hunks(r.Context(), rel)
					status.Hunks = &hunks
				}
			}
		}
		if err == nil && status.Repository && r.URL.Query().Get("ship") == "1" {
			// N7: a reader who is not the session's person cannot make the engine inspect
			// or snapshot the folder for a ship preview.
			launcher := rec.String(colRunLauncherUserID)
			if launcher != "" && (mc.Principal.Kind != auth.KindUser || mc.Principal.UserID.String() != launcher) {
				writeRunErr(w, r, forbiddenErr("only the person who started this session can preview its ship"))
				return
			}
			status.Ship = m.shipPreview(r.Context(), mc, rec, g, status, r.URL.Query().Get("base"))
		}
		if err != nil {
			writeSessionGitErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	var body runGitRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.WorkLeaseFence != nil && *body.WorkLeaseFence <= 0 {
		writeRunErr(w, r, badRequest("work_lease_fence must be positive"))
		return
	}
	action := path.Base(r.URL.Path)
	if action == "stage" || action == "unstage" {
		if (len(body.Paths) > 0) == (body.Hunk != nil) {
			writeRunErr(w, r, badRequest("name either paths or one hunk"))
			return
		}
	} else if body.Hunk != nil {
		writeRunErr(w, r, badRequest("only stage and unstage take a hunk"))
		return
	}
	if action == "resolve" {
		if body.Path == "" || (body.Side == "") == (body.Content == nil) {
			writeRunErr(w, r, badRequest("name the file, and either a side or the resolved text"))
			return
		}
	} else if body.Path != "" || body.Side != "" || body.Content != nil {
		writeRunErr(w, r, badRequest("only resolve takes a path, a side or text"))
		return
	}
	var writePaths []string
	if action == "resolve" && body.Path != "" {
		writePaths = []string{body.Path}
	}
	var gitErr error
	var beginErr error
	err = m.underLegalHolds(r.Context(), mc.Tenant, "git-write", func(ctx context.Context) error {
		if herr := m.recheckRunGitHold(ctx, mc.Tenant, rec, g); herr != nil {
			beginErr = herr
			return herr
		}
		if berr := m.beginRunGitWrite(ctx, mc.Tenant, rec, g, mc.Principal, action, body, body.WorkLeaseFence, writePaths...); berr != nil {
			beginErr = berr
			return berr
		}
		holdWindow("git-write", "destroy")
		switch action {
		case "stage", "unstage":
			if body.Hunk != nil {
				gitErr = g.stageHunk(ctx, body.Hunk.Path, body.Hunk.ID, action == "unstage")
			} else {
				gitErr = g.stage(ctx, body.Paths, action == "unstage")
			}
		case "commit":
			gitErr = g.commit(ctx, body.Message, m.committer(ctx, mc.Tenant, mc.Principal))
		case "branch":
			gitErr = g.branch(ctx, body.Name, body.Create)
		case "init":
			gitErr = g.initialize(ctx)
		case "resolve":
			gitErr = g.resolve(ctx, body.Path, body.Side, body.Content)
		case "continue":
			gitErr = g.continueOperation(ctx, m.committer(ctx, mc.Tenant, mc.Principal))
		case "abort":
			gitErr = g.abortOperation(ctx)
		default:
			gitErr = badRequest("unknown Git action")
		}
		return gitErr
	})
	if beginErr != nil {
		writeRuntimeControlErr(w, r, beginErr)
		return
	}
	if err != nil {
		writeSessionGitErr(w, r, err)
		return
	}
	// colRunWorktreeBranch records the branch cleanup owns, not today's checkout.
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// recheckRunGitHold re-evaluates legal holds inside the disposition barrier right before a
// console Git write runs, closing any race with a concurrent POST /holds.
func (m *Module) recheckRunGitHold(ctx context.Context, tenant model.TenantID, rec model.Record, g sessionGit) error {
	held, err := m.folderUnderHold(ctx, tenant, g.workspace)
	if g.workspace == nil {
		held, err = m.runFolderHeld(ctx, tenant, rec, rec.String(colRunRef))
	}
	if err != nil {
		return err
	}
	if held {
		return &codedRunErr{&runErr{http.StatusLocked, "this folder is under a legal hold; its files cannot be changed through Git until the hold is released"}, "legal_hold"}
	}
	return m.refuseHeldGit(ctx, tenant, g.gitDirs, nil, noHeldGitWrite)
}

// CommitRun commits this session's changes in its folder, and nothing else, as the
// caller and names the branch, commit and tree to publish, with the folder's changes it
// left out and why: the local half of shipping a session. It is the Git routes' own door (the confined Git, the work-lease and
// read-only checks, the audit intent), and the run is read in workspace only,
// so a run elsewhere is store.ErrNotFound. A refusal of the folder (read-only,
// active work, a missing profile or message) wraps gitpublish.ErrLocalInput, and
// a folder with no branch or no commit answers ErrNoBranch or ErrNoCommit.
func (m *Module) CommitRun(ctx context.Context, p auth.Principal, tenant model.TenantID, workspace model.ID, runRef, message string) (head gitpublish.LocalHead, err error) {
	if m == nil || m.Data == nil {
		return gitpublish.LocalHead{}, errors.New("sessions: run Git has no data handle")
	}
	// A refusal names its one cause, in the answer and in the log: an answer that
	// listed every possible cause left the person and the operator to guess.
	defer func() {
		var refused *gitpublish.CommitRefusal
		if errors.As(err, &refused) && m.log != nil {
			m.log.Warn("sessions: the commit of a ship was refused", "run", runRef, "reason", refused.Reason, "detail", refused.Error())
		}
	}()
	dir, err := m.ReadRunWorkspacePath(ctx, tenant, workspace, runRef)
	if err != nil {
		return gitpublish.LocalHead{}, err
	}
	g, rec, release, err := m.openRunGit(ctx, tenant, runRef)
	if err != nil {
		return gitpublish.LocalHead{}, commitRefused(gitpublish.CommitRefusedSession, err)
	}
	defer release()
	if g.dir != dir {
		return gitpublish.LocalHead{}, store.ErrNotFound
	}
	p = m.committer(ctx, tenant, p)
	if p.Kind != auth.KindUser {
		return gitpublish.LocalHead{}, &gitpublish.CommitRefusal{Reason: gitpublish.CommitRefusedNoIdentity,
			Err: fmt.Errorf("%w: sign in with your user profile to commit", gitpublish.ErrLocalInput)}
	}
	step := func(name string) {
		if m.rt.shipStep != nil {
			m.rt.shipStep(name)
		}
	}
	// Only this session's changes are committed (run_ship_own.go): the folder's others stay
	// in the work tree and index, untouched, and are named with why. Only a folder with
	// changes of this session is written to: any other is read, and a refused message or
	// profile is answered before the audit intent is sealed.
	status, err := g.status(ctx)
	if err != nil {
		return gitpublish.LocalHead{}, commitRefused(gitpublish.CommitRefusedGit, err)
	}
	step("after-status")
	own, err := m.judgeOwnChanges(ctx, tenant, rec, g, status, p, true)
	if err != nil {
		if ctx.Err() != nil {
			return gitpublish.LocalHead{}, ctx.Err()
		}
		// Not knowing is no reason to guess: nothing is committed, and every change is named.
		m.warnf("sessions: a ship could not tell this session's changes from the folder's others, so it commits none", "run", runRef, "error", err)
		own = unknownChanges(status)
	}
	step("after-judge")
	local := g.local()
	var spec gitpublish.CommitSpec
	var closeBatch func()
	if len(own.Entries) > 0 {
		if err := gitpublish.CommitInput(message, p.DisplayName, p.Email); err != nil {
			return gitpublish.LocalHead{}, err
		}
		message, err = g.commitMessage(ctx, message)
		if err != nil {
			reason := gitpublish.CommitRefusedGit
			if re := (*runErr)(nil); errors.As(err, &re) && re.status == http.StatusBadRequest {
				reason = gitpublish.CommitRefusedMessage
			}
			return gitpublish.LocalHead{}, commitRefused(reason, err)
		}
		var refusal error
		err = m.underLegalHolds(ctx, tenant, "git-ship", func(ctx context.Context) error {
			if herr := m.recheckRunGitHold(ctx, tenant, rec, g); herr != nil {
				refusal = commitRefused(writeRefusalReason(herr), herr)
				return refusal
			}
			if berr := m.beginRunGitWrite(ctx, tenant, rec, g, p, "ship", runGitRequest{Message: message}, nil); berr != nil {
				refusal = commitRefused(writeRefusalReason(berr), berr)
				return refusal
			}
			step("after-begin-write")
			var serr error
			spec, closeBatch, serr = buildCommitSpec(ctx, local, own, message, p.DisplayName, p.Email)
			if serr != nil {
				refusal = commitRefused(gitpublish.CommitRefusedGit, serr)
				return refusal
			}
			defer closeBatch()
			step("after-build-spec")
			holdWindow("git-ship", "destroy")
			var cerr error
			head, cerr = local.CommitEntries(ctx, spec)
			if cerr != nil {
				refusal = commitRefused(gitpublish.CommitRefusedGit, cerr)
				return refusal
			}
			return nil
		})
		if refusal != nil {
			return head, refusal
		}
		if err != nil {
			return head, commitRefused(writeRefusalReason(err), err)
		}
	} else {
		head, err = local.CommitEntries(ctx, spec)
		if err != nil {
			return head, commitRefused(gitpublish.CommitRefusedGit, err)
		}
	}
	step("after-commit")
	if head.Committed {
		if rerr := m.recordShipCommit(ctx, tenant, runRef, head.Commit, head.Branch, p.UserID); rerr != nil {
			m.warnf("sessions: could not record the commit this ship made", "run", runRef, "error", redactErr(rerr))
		}
		if keepsNoTurns(Transport(rec.String(colTransport))) && own.NowTree != "" {
			if werr := m.shipNextWindow(ctx, tenant, runRef, own.Dir, own.NowTree, own.NowAt); werr != nil {
				m.warnf("sessions: could not advance the remote-control ship window", "run", runRef, "error", redactErr(werr))
			}
		}
	}
	head.LeftOut, head.Truncated = own.Left, own.Truncated
	if head.Paths == nil {
		head.Paths = []string{}
	}
	return head, nil
}

// committer is p with the name and email of the person's account where p carries
// none. A principal rebuilt for a governed route (Ship) carries the person's name but
// never their email, which a sealed principal may not hold (auth.Principal), so a commit
// takes it from the account: the same person the Git pane commits as.
func (m *Module) committer(ctx context.Context, tenant model.TenantID, p auth.Principal) auth.Principal {
	if p.Kind != auth.KindUser || p.UserID.IsZero() || m.ownerNames == nil ||
		(strings.TrimSpace(p.DisplayName) != "" && strings.TrimSpace(p.Email) != "") {
		return p
	}
	names, err := m.ownerNames(ctx, tenant, []model.ID{p.UserID})
	if err != nil {
		m.warnf("sessions: could not read the name of the person committing", "err", redactErr(err))
		return p
	}
	if name, known := names[p.UserID]; known {
		if strings.TrimSpace(p.DisplayName) == "" {
			p.DisplayName = name.DisplayName
		}
		if strings.TrimSpace(p.Email) == "" {
			p.Email = name.Email
		}
	}
	return p
}

// commitRefused is refusedRunGit with the cause of the refusal: a refusal that already
// names its cause keeps it, and an error that is no refusal stays as it is.
func commitRefused(reason string, err error) error {
	err = refusedRunGit(err)
	var named *gitpublish.CommitRefusal
	if err == nil || errors.As(err, &named) || !errors.Is(err, gitpublish.ErrLocalInput) {
		return err
	}
	return &gitpublish.CommitRefusal{Reason: reason, Err: err}
}

// writeRefusalReason is why beginRunGitWrite refused: a folder that is read-only (403, or
// 423 for a folder a legal hold keeps read-only), or work that still holds the session (an
// active work lease, 409).
func writeRefusalReason(err error) string {
	var re *runErr
	switch {
	case errors.As(err, &re) && (re.status == http.StatusForbidden || re.status == http.StatusLocked):
		return gitpublish.CommitRefusedReadOnly
	case errors.As(err, &re) && re.status == http.StatusConflict, asWorkError(err) != nil:
		return gitpublish.CommitRefusedStillWorking
	}
	return gitpublish.CommitRefusedSession
}

// refusedRunGit turns a refusal of the run's folder, which the Git routes
// answer with a status, into gitpublish.ErrLocalInput; anything else stays.
func refusedRunGit(err error) error {
	var re *runErr
	switch {
	case errors.As(err, &re):
		return fmt.Errorf("%w: %s", gitpublish.ErrLocalInput, re.msg)
	case asWorkError(err) != nil:
		return fmt.Errorf("%w: %s", gitpublish.ErrLocalInput, err)
	}
	return err
}

func writeSessionGitErr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, gitpublish.ErrLocalInput) {
		writeJSON(w, http.StatusBadRequest, errorBody(err.Error()))
		return
	}
	writeRunErr(w, r, err)
}
