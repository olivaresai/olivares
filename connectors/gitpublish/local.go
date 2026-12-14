// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// LocalGitRunner runs local Git inside the caller's session confinement. It must
// disable hooks, fsmonitor, transports, signing and inherited Git configuration,
// pin the worktree and Git directories, and bound execution time and output.
// input is stdin; env contains only the profile's author/committer identity.
type LocalGitRunner func(ctx context.Context, args []string, input string, env []string) (string, error)

// LocalGitStream runs local Git as LocalGitRunner does, with stdin read from in and stdout
// written to out as Git prints it, unbounded: for a command whose input or answer grows with
// the folder (a commit of many files, a whole tree's listing), which out reads as it comes.
type LocalGitStream func(ctx context.Context, args []string, in io.Reader, out io.Writer, env []string) error

// LocalRepository supplies the local work preceding publication through this
// connector. No remote, publication credential, or host API is needed here. Stream is
// needed only by the reads and the commit that grow with the folder (CommitEntries).
type LocalRepository struct {
	Run    LocalGitRunner
	Stream LocalGitStream
}

// ErrLocalInput identifies a refused path, message or branch name.
var ErrLocalInput = errors.New("invalid Git input")

// CommitRefusal is a refused commit of a session's folder with its cause, so the answer
// names that cause and no other. Err wraps ErrLocalInput and says it in words.
type CommitRefusal struct {
	// Reason is one of the CommitRefused* causes.
	Reason string
	Err    error
}

func (e *CommitRefusal) Error() string { return e.Err.Error() }
func (e *CommitRefusal) Unwrap() error { return e.Err }

// The causes of a CommitRefusal.
const (
	// CommitRefusedReadOnly: the folder is read-only, or the session's folder access is restricted.
	CommitRefusedReadOnly = "read_only"
	// CommitRefusedStillWorking: work dispatched to the session still holds its folder.
	CommitRefusedStillWorking = "still_working"
	// CommitRefusedNoIdentity: the person's profile has no name or email, or the caller is no person.
	CommitRefusedNoIdentity = "no_identity"
	// CommitRefusedMessage: the commit message is empty, too long, or carries a reserved trailer.
	CommitRefusedMessage = "message"
	// CommitRefusedNestedRepository: the folder holds a Git repository of its own that is not published.
	CommitRefusedNestedRepository = "nested_repository"
	// CommitRefusedGit: Git itself refused; the words are Git's.
	CommitRefusedGit = "git"
	// CommitRefusedSession: the session's Git cannot be used (not live, or not isolated).
	CommitRefusedSession = "session"
)

// LocalCommandExit retains an actual Git exit code while preserving the
// confined runner's explanation. Validation must not hide infrastructure errors.
type LocalCommandExit struct {
	Code int
	Err  error
}

func (e *LocalCommandExit) Error() string { return e.Err.Error() }
func (e *LocalCommandExit) Unwrap() error { return e.Err }

// LocalFile is Git's two-column porcelain status for one literal path.
type LocalFile struct {
	Path     string `json:"path"`
	Index    string `json:"index"`
	Worktree string `json:"worktree"`
	// Added and Removed are the lines the work-tree file gained and lost against HEAD;
	// both are absent for a binary file and for one they could not be counted for.
	Added   *int `json:"added,omitempty"`
	Removed *int `json:"removed,omitempty"`
	// Size and ModifiedAt are the work-tree file's, set by the caller that can read the
	// folder; both are absent for a deleted file.
	Size       *int64 `json:"size,omitempty"`
	ModifiedAt string `json:"modified_at,omitempty"`
}

// LocalStatus is the local working tree, index and branch roster.
type LocalStatus struct {
	Branch    string      `json:"branch"`
	Branches  []string    `json:"branches"`
	Files     []LocalFile `json:"files"`
	Truncated bool        `json:"truncated"`
	// Unborn is true before the first commit: no file has a committed side to count from.
	Unborn bool `json:"-"`
}

// run refuses settings that can dispatch repository-controlled programs. This
// check itself also runs within the session's OS boundary; none is engine-side.
func (l LocalRepository) run(ctx context.Context, args []string, input string, env []string) (string, error) {
	return l.runRefusing(ctx, false, args, input, env)
}

// runRefusing is run that, with mergeDrivers, also refuses a configured merge driver,
// for a command that merges file content.
func (l LocalRepository) runRefusing(ctx context.Context, mergeDrivers bool, args []string, input string, env []string) (string, error) {
	if err := l.refuseConfig(ctx, mergeDrivers); err != nil {
		return "", err
	}
	return l.Run(ctx, args, input, env)
}

// stream is run for a command that reads its input and prints its answer as a stream.
func (l LocalRepository) stream(ctx context.Context, args []string, in io.Reader, out io.Writer, env []string) error {
	if l.Stream == nil {
		return errors.New("session Git runner unavailable")
	}
	if err := l.refuseConfig(ctx, false); err != nil {
		return err
	}
	if in == nil {
		in = strings.NewReader("")
	}
	return l.Stream(ctx, args, in, out, env)
}

// refuseConfig refuses a repository whose configuration names a program Git would run.
func (l LocalRepository) refuseConfig(ctx context.Context, mergeDrivers bool) error {
	if l.Run == nil {
		return errors.New("session Git runner unavailable")
	}
	// --get-regexp exits 1 for an empty result, so --list supplies the keys without
	// turning the normal empty answer into an execution failure.
	config, err := l.Run(ctx, []string{"config", "--includes", "--name-only", "--list"}, "", nil)
	if err != nil {
		return err
	}
	for _, key := range strings.Split(config, "\n") {
		key = strings.ToLower(strings.TrimSpace(key))
		if strings.HasPrefix(key, "include.") || strings.HasPrefix(key, "includeif.") ||
			(strings.HasPrefix(key, "filter.") && (strings.HasSuffix(key, ".clean") || strings.HasSuffix(key, ".smudge") || strings.HasSuffix(key, ".process"))) {
			return fmt.Errorf("%w: session Git refuses command filters and included repository configuration", ErrLocalInput)
		}
		if mergeDrivers && strings.HasPrefix(key, "merge.") && strings.HasSuffix(key, ".driver") {
			return fmt.Errorf("%w: session Git does not continue or abort while a merge driver is configured", ErrLocalInput)
		}
	}
	return nil
}

// Status reads NUL-delimited, rename-free porcelain: paths containing spaces,
// tabs or newlines are kept literally, without parsing Git's quoted display.
func (l LocalRepository) Status(ctx context.Context) (LocalStatus, error) {
	out := LocalStatus{Branches: []string{}, Files: []LocalFile{}}
	raw, err := l.run(ctx, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=all"}, "", nil)
	if err != nil {
		return out, err
	}
	for _, record := range strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00") {
		if record == "" {
			continue
		}
		if len(record) < 4 || record[2] != ' ' || !utf8.ValidString(record) {
			return out, errors.New("Git returned an unreadable status path") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
		}
		if len(out.Files) == 200 {
			out.Truncated = true
			break
		}
		out.Files = append(out.Files, LocalFile{Path: record[3:], Index: record[:1], Worktree: record[1:2]})
	}
	branch, err := l.run(ctx, []string{"branch", "--show-current"}, "", nil)
	if err != nil {
		return out, err
	}
	out.Branch = strings.TrimSpace(branch)
	branches, err := l.run(ctx, []string{"for-each-ref", "--count=201", "--sort=refname", "--format=%(refname:strip=2)", "refs/heads/"}, "", nil)
	if err != nil {
		return out, err
	}
	if names := strings.TrimSpace(branches); names != "" {
		out.Branches = strings.Split(names, "\n")
	}
	// The roster is complete up to 200 names; past that, the branch is taken to exist.
	out.Unborn = out.Branch != "" && len(out.Branches) <= 200 && !slices.Contains(out.Branches, out.Branch)
	if len(out.Branches) > 200 {
		out.Branches = out.Branches[:200]
		out.Truncated = true
	}
	// An unborn branch has a symbolic HEAD but no ref yet.
	if out.Branch != "" && len(out.Branches) == 0 {
		out.Branches = append(out.Branches, out.Branch)
	}
	if !out.Unborn {
		l.countLines(ctx, out.Files)
	}
	return out, nil
}

// countLines sets on files, by path, the lines `git diff --numstat HEAD` counts between
// HEAD and the work tree: added TAB removed TAB path NUL, with - for both counts of a binary
// file, which keeps neither. An untracked file is not in that diff and keeps none. The
// counts are extra to the status: a diff Git cannot finish leaves them absent and the
// status stands, as a binary file's do.
func (l LocalRepository) countLines(ctx context.Context, files []LocalFile) {
	if len(files) == 0 {
		return
	}
	raw, err := l.run(ctx, []string{"diff", "-z", "--numstat", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "HEAD", "--"}, "", nil)
	if err != nil {
		return
	}
	type count struct{ added, removed int }
	counts := map[string]count{}
	for _, record := range strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00") {
		added, rest, ok1 := strings.Cut(record, "\t")
		removed, file, ok2 := strings.Cut(rest, "\t")
		na, errA := strconv.Atoi(added)
		nr, errR := strconv.Atoi(removed)
		if ok1 && ok2 && errA == nil && errR == nil && na >= 0 && nr >= 0 {
			counts[file] = count{na, nr}
		}
	}
	for i := range files {
		if c, ok := counts[files[i].Path]; ok {
			files[i].Added, files[i].Removed = &c.added, &c.removed
		}
	}
}

// Stage changes only the named index entries. Unstage also works before the
// first commit and never discards the files in the working tree.
//
// Status reads untracked files one by one, so the only folder it lists whole, as
// «name/», is a Git repository of its own inside the session folder. Git would stage
// one as a gitlink that Status (which ignores submodules) never shows, to ride
// unseen into the next commit, so such an entry is refused by its name and nothing
// is staged.
func (l LocalRepository) Stage(ctx context.Context, paths []string, unstage bool) error {
	if len(paths) == 0 || len(paths) > 200 {
		return fmt.Errorf("%w: choose between 1 and 200 files", ErrLocalInput)
	}
	for _, p := range paths {
		if dir, ok := strings.CutSuffix(p, "/"); ok && localPath(dir) == nil {
			return fmt.Errorf("%w: %s is a Git repository of its own inside the session folder; it is not staged here: stage the files beside it, or commit inside it", ErrLocalInput, p)
		}
		if err := localPath(p); err != nil {
			return err
		}
	}
	args := []string{"add", "--"}
	if unstage {
		head, err := l.run(ctx, []string{"status", "--porcelain=v2", "--branch", "--untracked-files=no", "--ignore-submodules=all"}, "", nil)
		if err != nil {
			return err
		}
		if strings.HasPrefix(head, "# branch.oid (initial)\n") {
			args = []string{"rm", "--cached", "--force", "--quiet", "--ignore-unmatch", "--"}
		} else {
			args = []string{"reset", "--quiet", "HEAD", "--"}
		}
	}
	_, err := l.run(ctx, append(args, paths...), "", nil)
	return err
}

// CheckLocalPath is localPath for a caller that must refuse a path before it reads the
// folder itself.
func CheckLocalPath(p string) error { return localPath(p) }

// localPath refuses a path that does not name a file inside the session folder.
func localPath(p string) error {
	if p == "" || len(p) > 4096 || !utf8.ValidString(p) || strings.ContainsRune(p, 0) || path.IsAbs(p) || path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") || p == ".git" || strings.HasPrefix(p, ".git/") {
		return fmt.Errorf("%w: paths must name files inside the session folder", ErrLocalInput)
	}
	return nil
}

// LocalHunk is one hunk of Git's diff of one file: its @@ line and its lines, each
// with its leading space, + or -, as Git wrote them. ID names it for StageHunk.
type LocalHunk struct {
	ID     string   `json:"id"`
	Header string   `json:"header"`
	Lines  []string `json:"lines"`
}

// LocalHunks are a file's staged hunks (HEAD to index) and unstaged hunks (index to
// work tree). A new, deleted, binary or untracked file has none: it is staged whole.
type LocalHunks struct {
	Path      string      `json:"path"`
	Staged    []LocalHunk `json:"staged"`
	Unstaged  []LocalHunk `json:"unstaged"`
	Truncated bool        `json:"truncated"`
}

// maxHunks is the most hunks listed on one side of one file.
const maxHunks = 200

// ErrHunkChanged: the named hunk is not in the file's diff now; read it again.
var ErrHunkChanged = errors.New("that change is no longer the same; read the file's changes again")

// Hunks lists the staged and unstaged hunks of one file. Nothing is written.
func (l LocalRepository) Hunks(ctx context.Context, p string) (LocalHunks, error) {
	out := LocalHunks{Path: p, Staged: []LocalHunk{}, Unstaged: []LocalHunk{}}
	if err := localPath(p); err != nil {
		return out, err
	}
	for _, staged := range []bool{true, false} {
		d, err := l.fileDiff(ctx, p, staged)
		if err != nil {
			return LocalHunks{}, err
		}
		if len(d.hunks) > maxHunks {
			d.hunks, out.Truncated = d.hunks[:maxHunks], true
		}
		if staged {
			out.Staged = append(out.Staged, d.hunks...)
		} else {
			out.Unstaged = append(out.Unstaged, d.hunks...)
		}
	}
	return out, nil
}

// StageHunk stages one unstaged hunk of p, or unstages one staged hunk, named by the
// id Hunks gave it. The caller names the hunk; the patch is built here from Git's own
// diff of that one path, and Git applies it to the index only, never to the work tree.
func (l LocalRepository) StageHunk(ctx context.Context, p, id string, unstage bool) error {
	if err := localPath(p); err != nil {
		return err
	}
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return fmt.Errorf("%w: a hunk id is 64 lowercase hexadecimal digits", ErrLocalInput)
	}
	d, err := l.fileDiff(ctx, p, unstage)
	if err != nil {
		return err
	}
	for _, h := range d.hunks {
		if h.ID != id {
			continue
		}
		patch := d.header + h.Header + "\n" + strings.Join(h.Lines, "\n") + "\n"
		args := []string{"-c", "apply.whitespace=nowarn", "-c", "apply.ignoreWhitespace=no",
			"apply", "--cached", "--whitespace=nowarn", "--no-ignore-whitespace", "-p1"}
		if unstage {
			args = append(args, "--reverse")
		}
		_, err := l.run(ctx, append(args, "-"), patch, nil)
		return err
	}
	return ErrHunkChanged
}

// fileDiff is one path's diff: index to work tree, or HEAD to index when staged. Git's
// output is parsed, never trusted to name another file: it must name exactly p, or
// the caller is refused.
type fileDiff struct {
	header string // the diff --git, --- and +++ lines a patch of one hunk needs
	hunks  []LocalHunk
}

func (l LocalRepository) fileDiff(ctx context.Context, p string, staged bool) (fileDiff, error) {
	// The repository's configuration cannot change the format parsed here.
	args := []string{"-c", "core.quotePath=false", "-c", "diff.suppressBlankEmpty=false", "-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false",
		"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", "--unified=3", "--src-prefix=a/", "--dst-prefix=b/"}
	if staged {
		args = append(args, "--cached")
	}
	raw, err := l.run(ctx, append(args, "--", p), "", nil)
	if err != nil || raw == "" {
		return fileDiff{}, err
	}
	// Git quotes a name holding a control character, a quote or a backslash; such a
	// file is staged whole. Any other name stands as written.
	if strings.ContainsAny(p, "\"\\\x7f") || strings.IndexFunc(p, func(r rune) bool { return r < ' ' }) >= 0 {
		return fileDiff{}, nil
	}
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	if conflictMarked(lines[0]) {
		// A file in conflict is resolved first; it has no hunk to stage.
		return fileDiff{}, nil
	}
	if lines[0] != "diff --git a/"+p+" b/"+p {
		return fileDiff{}, fmt.Errorf("%w: paths must name one file", ErrLocalInput)
	}
	var d fileDiff
	var minus, plus string
	i := 1
	for ; i < len(lines) && !strings.HasPrefix(lines[i], "@@ "); i++ {
		line := lines[i]
		switch {
		case strings.HasPrefix(line, "diff --git "):
			return fileDiff{}, fmt.Errorf("%w: paths must name one file", ErrLocalInput)
		case strings.HasPrefix(line, "--- "):
			minus = line
		case strings.HasPrefix(line, "+++ "):
			plus = line
		case strings.HasPrefix(line, "new file mode"), strings.HasPrefix(line, "deleted file mode"):
			// A file one side lacks is staged whole.
			return fileDiff{}, nil
		}
	}
	// A binary file or a change of mode alone has no --- and +++ lines and no hunk.
	// Git ends them with a tab when the name holds a space.
	if strings.TrimSuffix(minus, "\t") != "--- a/"+p || strings.TrimSuffix(plus, "\t") != "+++ b/"+p {
		return fileDiff{}, nil
	}
	d.header = lines[0] + "\n" + minus + "\n" + plus + "\n"
	for i < len(lines) {
		h := LocalHunk{Header: lines[i], Lines: []string{}}
		for i++; i < len(lines) && !strings.HasPrefix(lines[i], "@@ "); i++ {
			if lines[i] == "" || !strings.ContainsRune(" +-\\", rune(lines[i][0])) {
				return fileDiff{}, errors.New("Git returned an unreadable diff") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
			}
			h.Lines = append(h.Lines, lines[i])
		}
		sum := sha256.Sum256([]byte(p + "\x00" + h.Header + "\n" + strings.Join(h.Lines, "\n")))
		h.ID = hex.EncodeToString(sum[:])
		d.hunks = append(d.hunks, h)
	}
	return d, nil
}

// CommitInput refuses a message or identity Commit would refuse.
func CommitInput(message, name, email string) error {
	if strings.TrimSpace(message) == "" || len(message) > 8192 || strings.ContainsRune(message, 0) || !utf8.ValidString(message) {
		return &CommitRefusal{Reason: CommitRefusedMessage, Err: fmt.Errorf("%w: a commit message of at most 8192 bytes is required", ErrLocalInput)}
	}
	return identityInput(name, email)
}

// Commit uses the authenticated user's profile for BOTH identities, via the
// child environment. The message travels on stdin, never on the command line.
func (l LocalRepository) Commit(ctx context.Context, message, name, email string) error {
	if err := CommitInput(message, name, email); err != nil {
		return err
	}
	_, err := l.run(ctx, []string{"commit", "--no-gpg-sign", "--no-verify", "--file=-"}, message, []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email})
	return err
}

// ErrNoBranch: HEAD is detached, so there is no branch to publish.
var ErrNoBranch = errors.New("the session folder is on no branch")

// ErrNoCommit: the branch has no commit yet, so there is nothing to publish.
var ErrNoCommit = errors.New("the session branch has no commit")

// LocalHead is the branch a folder is on and the commit and tree it holds, and
// whether CommitEntries just made that commit.
type LocalHead struct {
	Branch, Commit, Tree string
	Committed            bool
	// Paths are the paths the commit took, when one was made (CommitEntries).
	Paths []string
	// LeftOut are the folder's changes the commit did not take, and why. Truncated says
	// the folder holds more changes than were read (the status lists 200).
	LeftOut   []LeftChange
	Truncated bool
}

// LeftChange is a change of the folder that a ship of a session leaves where it is,
// uncommitted, and why: only what the session changed, and nothing else, is committed.
type LeftChange struct {
	Path string
	// Reason is one of the Left* causes.
	Reason string
	// SessionRun and SessionName name the other session that changed the path, only when
	// it is the person's own (Yours): another person's session is never named to them.
	SessionRun, SessionName string
	Yours                   bool
}

// The causes of a LeftChange.
const (
	// LeftOutsideSession: the change, or part of it, was made while none of this
	// session's turns ran: by another session, by a person, or outside Olivares.
	LeftOutsideSession = "outside_session"
	// LeftOtherSession: another session worked in the same folder while this session's
	// turn changed the path, or another person wrote it through the product, so the change
	// is not this session's alone.
	LeftOtherSession = "other_session"
	// LeftOtherPerson: another person was working in the folder (for example an open
	// terminal or SFTP connection) while this session's turn ran, so its paths are unprovable.
	LeftOtherPerson = "other_person"
	// LeftUnknown: the engine kept no complete record of the turn that changed it, so it
	// cannot tell whose the change is.
	LeftUnknown = "unknown"
)

// nameHead fills head with the commit and tree HEAD holds.
func (l LocalRepository) nameHead(ctx context.Context, head LocalHead) (LocalHead, error) {
	// --verify --quiet exits 1, with no output, for a branch that has no commit.
	_, err := l.run(ctx, []string{"rev-parse", "--verify", "--quiet", "HEAD"}, "", nil)
	var exit *LocalCommandExit
	if errors.As(err, &exit) && exit.Code == 1 {
		return LocalHead{}, ErrNoCommit
	}
	if err != nil {
		return LocalHead{}, err
	}
	out, err := l.run(ctx, []string{"rev-parse", "HEAD", "HEAD^{tree}"}, "", nil)
	if err != nil {
		return LocalHead{}, err
	}
	ids := strings.Fields(out)
	if len(ids) != 2 {
		return LocalHead{}, errors.New("Git returned an unreadable HEAD") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
	}
	head.Commit, head.Tree = ids[0], ids[1]
	return head, nil
}

// Branch validates with Git and switches without force, remote guessing or
// tracking. Git refuses a dirty checkout that would lose work.
func (l LocalRepository) Branch(ctx context.Context, name string, create bool) error {
	if name == "" || len(name) > 512 || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "\r\n\x00") {
		return fmt.Errorf("%w: choose a local branch name", ErrLocalInput)
	}
	if _, err := l.run(ctx, []string{"check-ref-format", "refs/heads/" + name}, "", nil); err != nil {
		var exit *LocalCommandExit
		if errors.As(err, &exit) && exit.Code == 1 {
			return fmt.Errorf("%w: Git does not accept that branch name", ErrLocalInput)
		}
		return err
	}
	args := []string{"switch", "--no-guess", "--no-recurse-submodules"}
	if create {
		args = append(args, "--no-track", "-c", name)
	} else {
		// check-ref-format and the leading-dash refusal above make this literal.
		args = append(args, name)
	}
	_, err := l.run(ctx, args, "", nil)
	return err
}
