// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// A COMMIT BUILT FROM GIVEN OBJECTS (CommitEntries). A ship commits what was judged, never
// what the work tree holds by the time Git would read it: the commit is written by
// `git fast-import` from the entries the caller names, with the bytes the caller hands over,
// on top of the commit the entries were judged against. The work tree is never read and
// never written. HEAD moves only if it still names that commit (one update-ref, compare and
// set), and the index takes the commit's entry for a path only where it still held what
// HEAD held there: an entry somebody else staged stays as it is. Nothing is put on the
// command line but fixed words, so a commit of any number of paths fits.
//
// ponytail: the index is read, then written; a `git add` of one of the committed paths
// landing between the two is replaced by the commit's entry (its object stays in the
// repository). Git offers no compare and set for an index entry.

// TreeEntry is a path of a tree as Git lists it: its mode and its object id.
type TreeEntry struct {
	Mode, ID string
}

// IndexEntry is what the index holds at a path that differs from a commit: an empty Mode
// and ID when the index lacks the path; Unmerged when a merge left it with conflicts.
type IndexEntry struct {
	TreeEntry
	Unmerged bool
}

// CommitEntry is one path of a commit built from given objects: what HEAD held there (Was;
// empty when it held nothing) and what the commit holds (Now: its mode and its object in the
// repository's own object format; an empty Mode removes the path). Inline, when set, names
// the object of CommitSpec.Source whose bytes the commit stores for the path, as they are
// (no conversion), and Now.ID is not read; empty, Now.ID is already in the repository
// (WriteObject).
type CommitEntry struct {
	Path     string
	Was, Now TreeEntry
	Inline   string
}

// CommitSpec is a commit CommitEntries makes.
type CommitSpec struct {
	Message, Name, Email string
	// Parent is the commit the entries were judged against, "" for a branch with no commit:
	// HEAD must still name it.
	Parent  string
	Entries []CommitEntry
	// Source hands out the bytes of an Inline object: its size, then a reader of exactly
	// that many bytes, valid until the next call. Called once per Inline entry, in order.
	Source func(id string) (int64, io.Reader, error)
}

// ErrBranchMoved: the branch took another commit while the ship was being made.
var ErrBranchMoved = errors.New("the branch changed while this ship was being made, and nothing was committed: ship again")

// gitlinkMode is the mode of a nested repository's place in a tree.
const gitlinkMode = "160000"

// nulRecords hands fn each NUL-ended record Git prints, as it prints it: a listing that grows
// with the folder is read with no copy of it kept.
type nulRecords struct {
	fn   func(string)
	rest []byte
}

func (n *nulRecords) Write(p []byte) (int, error) {
	data := append(n.rest, p...)
	for {
		i := bytes.IndexByte(data, 0)
		if i < 0 {
			break
		}
		n.fn(string(data[:i]))
		data = data[i+1:]
	}
	n.rest = append([]byte(nil), data...)
	return len(p), nil
}

func (n *nulRecords) flush() {
	if len(n.rest) > 0 {
		n.fn(string(n.rest))
		n.rest = nil
	}
}

// HeadEntries reads what HEAD holds at each path want accepts (files, links and nested
// repositories; never a directory), from one listing of HEAD's whole tree read as Git prints
// it. A branch with no commit holds nothing.
func (l LocalRepository) HeadEntries(ctx context.Context, want func(path string) bool) (map[string]TreeEntry, error) {
	out := map[string]TreeEntry{}
	records := &nulRecords{fn: func(record string) {
		meta, p, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if ok && len(fields) == 3 && want(p) {
			out[p] = TreeEntry{Mode: fields[0], ID: fields[2]}
		}
	}}
	if err := l.stream(ctx, []string{"ls-tree", "-r", "-z", "--full-tree", "HEAD"}, nil, records, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// IndexEntries reads the index entries that differ from commit (every entry when commit is
// "", a branch with no commit) at the paths want accepts. A path absent from the answer is
// in the index as commit holds it.
func (l LocalRepository) IndexEntries(ctx context.Context, commit string, want func(path string) bool) (map[string]IndexEntry, error) {
	out := map[string]IndexEntry{}
	if commit == "" {
		// mode SP id SP stage TAB path
		records := &nulRecords{fn: func(record string) {
			meta, p, ok := strings.Cut(record, "\t")
			fields := strings.Fields(meta)
			if !ok || len(fields) != 3 || !want(p) {
				return
			}
			e := out[p]
			if fields[2] != "0" {
				e.Unmerged = true
			} else {
				e.TreeEntry = TreeEntry{Mode: fields[0], ID: fields[1]}
			}
			out[p] = e
		}}
		if err := l.stream(ctx, []string{"ls-files", "--stage", "-z"}, nil, records, nil); err != nil {
			return nil, err
		}
		return out, nil
	}
	// :srcmode dstmode srcid dstid status NUL path NUL; the source is commit, the
	// destination the index.
	var meta []string
	records := &nulRecords{fn: func(record string) {
		if meta == nil {
			meta = strings.Fields(strings.TrimPrefix(record, ":"))
			return
		}
		fields, p := meta, record
		meta = nil
		if len(fields) != 5 || !want(p) {
			return
		}
		e := IndexEntry{TreeEntry: TreeEntry{Mode: fields[1], ID: fields[3]}}
		if strings.HasPrefix(fields[4], "U") {
			e = IndexEntry{Unmerged: true}
		} else if strings.Trim(e.ID, "0") == "" {
			e.TreeEntry = TreeEntry{}
		}
		out[p] = e
	}}
	if err := l.stream(ctx, []string{"diff-index", "--cached", "-z", "--raw", "--no-renames", "--no-abbrev", commit, "--"}, nil, records, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// Conversion is what Git may change in a file's bytes as it stores them, by the folder's
// attributes and configuration: line endings (Text), an $Id$ (Ident), or the encoding.
type Conversion struct {
	Text, Ident, Encoding bool
}

// Any reports a conversion of any kind.
func (c Conversion) Any() bool { return c.Text || c.Ident || c.Encoding }

// Converts reports whether Git would change content as it stores it with this conversion:
// a line ending is changed only where there is a carriage return, an ident only where there
// is "$Id", an encoding always. Git itself is asked for the bytes (WriteObject).
func (c Conversion) Converts(content []byte) bool {
	return c.Encoding || (c.Text && bytes.IndexByte(content, '\r') >= 0) || (c.Ident && bytes.Contains(content, []byte("$Id")))
}

// Conversions reads, for each path, what the folder's attributes and core.autocrlf ask Git
// to change in its bytes as it stores them. The paths go to Git on stdin.
func (l LocalRepository) Conversions(ctx context.Context, paths []string) (map[string]Conversion, error) {
	out := make(map[string]Conversion, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	autocrlf, err := l.run(ctx, []string{"config", "--default", "false", "--get", "core.autocrlf"}, "", nil)
	if err != nil {
		return nil, err
	}
	auto := strings.TrimSpace(strings.ToLower(autocrlf))
	autoText := auto == "true" || auto == "input" || auto == "yes" || auto == "on" || auto == "1"
	attrs := map[string]map[string]string{}
	var triple []string
	records := &nulRecords{fn: func(record string) {
		triple = append(triple, record)
		if len(triple) < 3 {
			return
		}
		p, name, value := triple[0], triple[1], triple[2]
		triple = triple[:0]
		if attrs[p] == nil {
			attrs[p] = map[string]string{}
		}
		attrs[p][name] = value
	}}
	input := strings.Join(paths, "\x00") + "\x00"
	if err := l.stream(ctx, []string{"check-attr", "-z", "--stdin", "text", "eol", "crlf", "ident", "working-tree-encoding"}, strings.NewReader(input), records, nil); err != nil {
		return nil, err
	}
	for _, p := range paths {
		a := attrs[p]
		specified := func(name string) bool { v := a[name]; return v != "" && v != "unspecified" && v != "unset" }
		var c Conversion
		switch {
		case a["text"] == "unset" || a["crlf"] == "unset":
		case specified("text") || specified("eol") || specified("crlf"):
			c.Text = true
		case a["text"] == "unspecified" || a["text"] == "":
			c.Text = autoText
		}
		c.Ident = a["ident"] == "set"
		c.Encoding = specified("working-tree-encoding")
		out[p] = c
	}
	return out, nil
}

// WriteObject stores content as Git stores a file at path in this repository: with the
// conversions its attributes ask for path, in its object format. write false only names the
// object Git would store.
func (l LocalRepository) WriteObject(ctx context.Context, path string, content io.Reader, write bool) (string, error) {
	if err := localPath(path); err != nil {
		return "", err
	}
	args := []string{"hash-object", "--stdin", "--path=" + path}
	if write {
		args = []string{"hash-object", "-w", "--stdin", "--path=" + path}
	}
	var out bytes.Buffer
	if err := l.stream(ctx, args, content, &out, nil); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// ObjectFormat reports the repository's object format ("sha1" or "sha256").
func (l LocalRepository) ObjectFormat(ctx context.Context) (string, error) {
	out, err := l.run(ctx, []string{"rev-parse", "--show-object-format"}, "", nil)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Ignored reports which of paths the repository's ignore rules match. Paths go on stdin.
func (l LocalRepository) Ignored(ctx context.Context, paths []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(paths) == 0 {
		return out, nil
	}
	records := &nulRecords{fn: func(record string) {
		if record != "" {
			out[record] = true
		}
	}}
	input := strings.Join(paths, "\x00") + "\x00"
	err := l.stream(ctx, []string{"check-ignore", "-z", "--stdin"}, strings.NewReader(input), records, nil)
	var exit *LocalCommandExit
	if errors.As(err, &exit) && exit.Code == 1 {
		return out, nil // exit 1 means no path is ignored
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AheadCommit is one commit already on the local branch ahead of its upstream or base.
type AheadCommit struct {
	SHA         string
	AuthorName  string
	AuthorEmail string
	Subject     string
}

// AheadSummary is what commits already on the branch would be pushed.
type AheadSummary struct {
	Known     bool
	Total     int
	Other     int
	Commits   []AheadCommit
	Truncated bool
}

// AheadCommits reads the commits on HEAD that are not yet on the branch's upstream (or,
// when the branch has no upstream, ahead of base or the repository's default branch).
// isOwn reports whether a commit SHA was made by this session; up to limit commits are
// listed newest first while Total and Other count all of them.
func (l LocalRepository) AheadCommits(ctx context.Context, base string, limit int, isOwn func(sha string) bool) (AheadSummary, error) {
	var out AheadSummary
	if limit <= 0 {
		limit = 20
	}
	headOut, err := l.run(ctx, []string{"rev-parse", "--verify", "--quiet", "HEAD^{commit}"}, "", nil)
	var exit *LocalCommandExit
	if errors.As(err, &exit) && exit.Code == 1 {
		return AheadSummary{Known: true}, nil // unborn branch: 0 commits ahead
	}
	if err != nil {
		return out, err
	}
	headSHA := strings.TrimSpace(headOut)
	refExists := func(ref string) (string, bool) {
		sha, err := l.run(ctx, []string{"rev-parse", "--verify", "--quiet", "--end-of-options", ref + "^{commit}"}, "", nil)
		if err != nil {
			return "", false
		}
		return strings.TrimSpace(sha), true
	}
	var compareSHA string
	var found bool
	candidates := []string{"@{upstream}"}
	if b := strings.TrimSpace(base); b != "" && !strings.HasPrefix(b, "-") {
		candidates = append(candidates, "refs/remotes/origin/"+b, "refs/heads/"+b)
	}
	candidates = append(candidates, "refs/remotes/origin/HEAD", "refs/heads/main", "refs/heads/master")
	for _, ref := range candidates {
		if sha, ok := refExists(ref); ok {
			compareSHA, found = sha, true
			break
		}
	}
	if !found {
		return out, nil
	}
	out.Known = true
	if compareSHA == headSHA {
		return out, nil
	}
	records := &nulRecords{fn: func(record string) {
		if record == "" {
			return
		}
		parts := strings.SplitN(record, "\x1f", 4)
		if len(parts) != 4 {
			return
		}
		c := AheadCommit{SHA: parts[0], AuthorName: parts[1], AuthorEmail: parts[2], Subject: parts[3]}
		out.Total++
		if isOwn == nil || !isOwn(c.SHA) {
			out.Other++
		}
		if len(out.Commits) < limit {
			out.Commits = append(out.Commits, c)
		} else {
			out.Truncated = true
		}
	}}
	if err := l.stream(ctx, []string{"log", "-z", "--format=%H%x1f%an%x1f%ae%x1f%s", compareSHA + ".." + headSHA}, nil, records, nil); err != nil {
		return AheadSummary{}, err
	}
	records.flush()
	return out, nil
}

// CommitEntries makes a commit of spec.Entries on top of spec.Parent, moves the branch to it
// and updates the index for those paths only (see the comment at the top). With no entries
// nothing is committed and HEAD is named. A nested repository the branch does not track is
// never committed: an entry that would add one is refused before anything is written.
func (l LocalRepository) CommitEntries(ctx context.Context, spec CommitSpec) (LocalHead, error) {
	branch, err := l.run(ctx, []string{"symbolic-ref", "--short", "-q", "HEAD"}, "", nil)
	var exit *LocalCommandExit
	if errors.As(err, &exit) && exit.Code == 1 {
		return LocalHead{}, ErrNoBranch
	}
	if err != nil {
		return LocalHead{}, err
	}
	head := LocalHead{Branch: strings.TrimSpace(branch)}
	if len(spec.Entries) == 0 {
		return l.nameHead(ctx, head)
	}
	if err := CommitInput(spec.Message, spec.Name, spec.Email); err != nil {
		return LocalHead{}, err
	}
	var nested []string
	for _, e := range spec.Entries {
		if err := localPath(e.Path); err != nil {
			return LocalHead{}, err
		}
		if e.Now.Mode == gitlinkMode && e.Was.Mode != gitlinkMode {
			nested = append(nested, e.Path)
		}
	}
	switch len(nested) {
	case 0:
	case 1:
		return LocalHead{}, &CommitRefusal{Reason: CommitRefusedNestedRepository, Err: fmt.Errorf("%w: %s is a Git repository of its own inside the session folder, and it is not published: move it out of the folder, remove it, or commit inside it", ErrLocalInput, nested[0])}
	default:
		return LocalHead{}, &CommitRefusal{Reason: CommitRefusedNestedRepository, Err: fmt.Errorf("%w: %s are Git repositories of their own inside the session folder, and they are not published: move them out of the folder, remove them, or commit inside them", ErrLocalInput, strings.Join(nested, ", "))}
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return LocalHead{}, err
	}
	temp := "refs/olivares/ship/" + hex.EncodeToString(random[:])
	stream, write := io.Pipe()
	errStreamAborted := errors.New("the commit was not written")
	writeErr := make(chan error, 1)
	go func() {
		werr := writeImport(write, temp, spec)
		_ = write.CloseWithError(werr)
		writeErr <- werr
	}()
	err = l.stream(ctx, []string{"fast-import", "--quiet", "--date-format=now"}, stream, io.Discard, nil)
	_ = stream.CloseWithError(errStreamAborted)
	if werr := <-writeErr; werr != nil && !errors.Is(werr, io.ErrClosedPipe) && !errors.Is(werr, errStreamAborted) && err != nil {
		return LocalHead{}, fmt.Errorf("%w: %w", ErrLocalInput, werr)
	}
	if err != nil {
		return LocalHead{}, err
	}
	out, err := l.run(ctx, []string{"rev-parse", "--verify", temp + "^{commit}"}, "", nil)
	if err != nil {
		_, _ = l.run(ctx, []string{"update-ref", "-d", temp}, "", nil)
		return LocalHead{}, err
	}
	commit := strings.TrimSpace(out)
	committed, err := l.treeChanges(ctx, spec.Parent, commit)
	if err != nil {
		_, _ = l.run(ctx, []string{"update-ref", "-d", temp}, "", nil)
		return LocalHead{}, err
	}
	allowed := make(map[string]struct{}, len(spec.Entries))
	for _, e := range spec.Entries {
		allowed[e.Path] = struct{}{}
	}
	var unexpected []string
	for p := range committed {
		if _, ok := allowed[p]; !ok {
			unexpected = append(unexpected, p)
		}
	}
	if len(unexpected) > 0 {
		slices.Sort(unexpected)
		_, _ = l.run(ctx, []string{"update-ref", "-d", temp}, "", nil)
		return LocalHead{}, &CommitRefusal{
			Reason: CommitRefusedGit,
			Err:    fmt.Errorf("%w: committing these changes would unexpectedly alter %s", ErrLocalInput, unexpected[0]),
		}
	}
	old := spec.Parent
	if old == "" {
		old = strings.Repeat("0", len(commit))
	}
	subject, _, _ := strings.Cut(cleanMessage(spec.Message), "\n")
	if _, err := l.run(ctx, []string{"update-ref", "-m", "commit: " + subject, "--stdin"},
		"update HEAD "+commit+" "+old+"\ndelete "+temp+" "+commit+"\n", nil); err != nil {
		_, _ = l.run(ctx, []string{"update-ref", "-d", temp}, "", nil)
		if errors.As(err, &exit) {
			return LocalHead{}, &CommitRefusal{Reason: CommitRefusedGit, Err: fmt.Errorf("%w: %w", ErrLocalInput, ErrBranchMoved)}
		}
		return LocalHead{}, err
	}
	if err := l.takeIndex(ctx, commit, spec.Entries, committed); err != nil {
		return LocalHead{}, err
	}
	head.Committed = true
	head.Paths = make([]string, 0, len(committed))
	for p := range committed {
		head.Paths = append(head.Paths, p)
	}
	slices.Sort(head.Paths)
	return l.nameHead(ctx, head)
}

// treeChanges reads what commit changed from parent ("" for a first commit), path by path.
func (l LocalRepository) treeChanges(ctx context.Context, parent, commit string) (map[string]TreeEntry, error) {
	args := []string{"diff-tree", "-r", "-z", "--raw", "--no-renames", "--no-abbrev", parent, commit, "--"}
	if parent == "" {
		args = []string{"diff-tree", "-r", "-z", "--raw", "--no-renames", "--no-abbrev", "--root", commit, "--"}
	}
	out := map[string]TreeEntry{}
	var meta []string
	records := &nulRecords{fn: func(record string) {
		if meta == nil {
			meta = strings.Fields(strings.TrimPrefix(record, ":"))
			if len(meta) != 5 {
				meta = nil // the commit id diff-tree --root names first
			}
			return
		}
		e := TreeEntry{Mode: meta[1], ID: meta[3]}
		if strings.Trim(e.ID, "0") == "" {
			e = TreeEntry{}
		}
		out[record] = e
		meta = nil
	}}
	if err := l.stream(ctx, args, nil, records, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// takeIndex gives the index the commit's entry for each path the commit changed whose index
// entry is still what HEAD held before the commit (Was), and leaves every other entry
// (including entries that directory/file-conflict with a committed path).
func (l LocalRepository) takeIndex(ctx context.Context, commit string, entries []CommitEntry, committed map[string]TreeEntry) error {
	was := make(map[string]TreeEntry, len(entries))
	for _, e := range entries {
		was[e.Path] = e.Was
	}
	committedAncestors := make(map[string]struct{})
	for p := range committed {
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				committedAncestors[p[:i]] = struct{}{}
			}
		}
	}
	want := func(p string) bool {
		if _, ok := committed[p]; ok {
			return true
		}
		if _, ok := committedAncestors[p]; ok {
			return true
		}
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				if _, ok := committed[p[:i]]; ok {
					return true
				}
			}
		}
		return false
	}
	index, err := l.IndexEntries(ctx, commit, want)
	if err != nil {
		return err
	}
	zero := strings.Repeat("0", len(commit))
	var removals []string
	type indexAdd struct {
		path, line string
	}
	var pendingAdds []indexAdd
	keptIndex := make(map[string]bool)
	for p, current := range index {
		if _, inCommitted := committed[p]; !inCommitted && (current.Mode != "" || current.Unmerged) {
			keptIndex[p] = true
		}
	}
	for p, now := range committed {
		current, differs := index[p]
		if !differs || current.Unmerged || current.TreeEntry != was[p] {
			if current.Mode != "" || current.Unmerged {
				keptIndex[p] = true
			}
			continue // as the commit holds it already, or somebody else's
		}
		if now.ID == "" {
			removals = append(removals, "0 "+zero+"\t"+p+"\x00")
		} else {
			pendingAdds = append(pendingAdds, indexAdd{path: p, line: now.Mode + " " + now.ID + "\t" + p + "\x00"})
		}
	}
	keptAncestors := make(map[string]bool)
	for p := range keptIndex {
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				keptAncestors[p[:i]] = true
			}
		}
	}
	conflictsKept := func(p string) bool {
		if keptIndex[p] || keptAncestors[p] {
			return true
		}
		for i := 0; i < len(p); i++ {
			if p[i] == '/' {
				if keptIndex[p[:i]] {
					return true
				}
			}
		}
		return false
	}
	var additions []string
	for _, a := range pendingAdds {
		if conflictsKept(a.path) {
			continue
		}
		additions = append(additions, a.line)
	}
	if len(removals)+len(additions) == 0 {
		return nil
	}
	slices.Sort(removals)
	slices.Sort(additions)
	info := strings.Join(removals, "") + strings.Join(additions, "")
	return l.stream(ctx, []string{"update-index", "-z", "--index-info"}, strings.NewReader(info), io.Discard, nil)
}

// writeImport writes the fast-import stream of spec's commit to ref.
func writeImport(w io.Writer, ref string, spec CommitSpec) error {
	message := cleanMessage(spec.Message)
	who := spec.Name + " <" + spec.Email + "> now\n"
	var b strings.Builder
	b.WriteString("feature done\ncommit " + ref + "\nauthor " + who + "committer " + who)
	b.WriteString("data " + strconv.Itoa(len(message)) + "\n" + message + "\n")
	if spec.Parent != "" {
		b.WriteString("from " + spec.Parent + "\n")
	}
	// Removals first, so a file that became a directory (or the other way) is replaced.
	for _, e := range spec.Entries {
		if e.Now.Mode == "" {
			b.WriteString("D " + quotePath(e.Path) + "\n")
		}
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	for _, e := range spec.Entries {
		if e.Now.Mode == "" {
			continue
		}
		if e.Inline == "" {
			if _, err := io.WriteString(w, "M "+e.Now.Mode+" "+e.Now.ID+" "+quotePath(e.Path)+"\n"); err != nil {
				return err
			}
			continue
		}
		if spec.Source == nil {
			return errors.New("no source for the commit's files")
		}
		size, content, err := spec.Source(e.Inline)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, "M "+e.Now.Mode+" inline "+quotePath(e.Path)+"\ndata "+strconv.FormatInt(size, 10)+"\n"); err != nil {
			return err
		}
		if n, err := io.Copy(w, io.LimitReader(content, size)); err != nil || n != size {
			return fmt.Errorf("the content of %s could not be read whole: %w", e.Path, errors.Join(err, io.ErrUnexpectedEOF))
		}
		if _, err := io.WriteString(w, "\n"); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "done\n")
	return err
}

// quotePath is path as fast-import reads a quoted one: every byte but printable ASCII other
// than the quote and the backslash as an octal escape.
func quotePath(p string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, "\\%03o", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// cleanMessage is the message as `git commit --file` keeps it with its default cleanup
// (whitespace): no trailing spaces, no leading or trailing empty lines, no run of empty
// lines, and a final newline.
func cleanMessage(message string) string {
	var lines []string
	blank := false
	for _, line := range strings.Split(strings.ReplaceAll(message, "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, " \t\r\v\f")
		if line == "" {
			blank = len(lines) > 0
			continue
		}
		if blank {
			lines = append(lines, "")
			blank = false
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n") + "\n"
}
