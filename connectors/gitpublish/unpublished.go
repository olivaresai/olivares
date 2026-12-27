// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// RemoteHeads lists what every branch and tag of an admitted remote names: together, the
// history the remote already has. It reads as LsRemote does.
func (x *Executor) RemoteHeads(ctx context.Context, r RemoteRef) ([]string, error) {
	out, err := x.lsRemote(ctx, r, []string{"--heads", "--tags"})
	if err != nil {
		return nil, err
	}
	heads := []string{}
	for line := range strings.SplitSeq(out, "\n") {
		if sha, _, _ := strings.Cut(line, "\t"); shaRe.MatchString(sha) {
			heads = append(heads, sha)
		}
	}
	return heads, nil
}

// AddedLines gives visit the lines that a push of commit adds to a remote whose heads are
// published (RemoteHeads): those of every commit the remote does not have, oldest first. A
// push sends the whole history, so a line that a later commit removed is sent as well. commit
// itself is always read, and it is the only one read when published is nil. A head that repo
// does not hold leaves out nothing, so an unknown one means that more is read, never less.
//
// A merge gives only the lines that none of its parents has. The others belong to commits that
// are read themselves or that the remote has.
//
// A large file is given in pieces. The reads are of immutable objects in the managed
// repository, never of a working tree, an external diff driver, a text conversion or a
// replacement object.
func (x *Executor) AddedLines(ctx context.Context, repo, commit string, published []string, visit func(commit, path, text string)) error {
	if err := x.CheckManagedConfig(ctx, repo); err != nil {
		return err
	}
	if _, err := x.CommitTree(ctx, repo, commit); err != nil {
		return err
	}
	commits := commit + "\n"
	if published != nil {
		var revs strings.Builder
		revs.WriteString(commits)
		for _, head := range published {
			if !shaRe.MatchString(head) {
				return ErrContent
			}
			revs.WriteString("^" + head + "\n")
		}
		var list bytes.Buffer
		if err := x.readDiff(ctx, repo, strings.NewReader(revs.String()), &list, "rev-list", "--reverse", "--ignore-missing", "--stdin"); err != nil {
			return err
		}
		if list.Len() > 0 { // empty: the remote has commit already
			commits = list.String()
		}
	}
	read := func(p *addedLines, commits, merges string, paths ...string) error {
		args := append([]string{"--literal-pathspecs", "diff-tree", "--stdin", "--root", merges, "-r", "-p", "--text", "--unified=0",
			"--no-renames", "--no-ext-diff", "--no-textconv", "--"}, paths...)
		if err := x.readDiff(ctx, repo, strings.NewReader(commits), p, args...); err != nil {
			return err
		}
		if len(p.line) > 0 {
			p.take(true)
		}
		p.give(false)
		return nil
	}
	lines := addedLines{visit: visit}
	if err := read(&lines, commits, "-c"); err != nil {
		return err
	}
	// Git shows no line of a binary file that a merge changed: read it against each parent.
	for _, file := range lines.unread {
		if err := read(&addedLines{visit: visit}, file.commit+"\n", "-m", file.path); err != nil {
			return err
		}
	}
	return nil
}

// readDiff runs a git that reads repo's objects, with in as its input and out for its output.
func (x *Executor) readDiff(ctx context.Context, repo string, in io.Reader, out io.Writer, args ...string) error {
	// #nosec G204 -- pinned executable, literal options and validated operands; no shell.
	cmd := exec.CommandContext(ctx, x.git, append(guard(""), args...)...)
	cmd.Dir, cmd.Env = repo, x.closedEnv(Secret{}, repo)
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdin, cmd.Stdout = in, out
	if err := x.run1(cmd); err != nil || ctx.Err() != nil {
		return ErrContent
	}
	return nil
}

const (
	// addedPiece is how much added text of one file is held at once.
	addedPiece = 1 << 20
	// addedOverlap is how much of a piece the next one begins with, so that a private key
	// which lies across the two is whole in one of them.
	addedOverlap = 16 << 10
)

// addedLines reads the output of git diff-tree -p and gives visit the lines each file gains.
type addedLines struct {
	visit        func(commit, path, text string)
	commit, path string
	parents      int    // in a hunk, how many parents it compares; 0 outside
	line         []byte // the current line, as far as it arrived
	long         bool   // the start of the current line is dealt with
	added        bool   // the current line is an added one
	text         []byte // added lines
	given        int    // how much of text an earlier piece gave
	unread       []addedFile
}

type addedFile struct{ commit, path string }

func (a *addedLines) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n') + 1
		if end == 0 {
			a.line = append(a.line, p...)
			if len(a.line) >= addedPiece {
				a.take(false)
			}
			break
		}
		a.line = append(a.line, p[:end]...)
		a.take(true)
		p = p[end:]
	}
	return n, nil
}

// take deals with the current line, or with a part of a very long one.
func (a *addedLines) take(whole bool) {
	line := a.line
	if !a.long {
		// A line of a hunk begins with one mark for each parent; no other line begins with any.
		a.added = a.parents > 0 && bytes.HasPrefix(line, bytes.Repeat([]byte("+"), a.parents))
		switch {
		case a.added:
			line = line[a.parents:]
		case a.parents > 0 && strings.IndexByte(" +-\\\n", line[0]) >= 0:
		default:
			a.header(string(bytes.TrimSuffix(line, []byte("\n"))))
		}
	}
	if a.added {
		a.text = append(a.text, line...)
		if len(a.text) >= addedPiece {
			a.give(true)
		}
	}
	a.long, a.line = !whole, a.line[:0]
}

// header reads a line outside the hunks: a commit, the start of a file, the file's new name or
// the start of a hunk.
func (a *addedLines) header(line string) {
	a.parents = 0
	word, rest, _ := strings.Cut(line, " ")
	switch {
	case shaRe.MatchString(line):
		a.give(false)
		a.commit, a.path = line, ""
	case word == "diff":
		a.give(false)
		_, name, _ := strings.Cut(rest, " ") // of a merge, the path itself
		a.path = diffPath(name, "")
	case word == "+++":
		a.path = diffPath(rest, "b/")
	case strings.HasPrefix(word, "@@"):
		a.parents = len(word) - 1
	case word == "Binary":
		a.unread = append(a.unread, addedFile{a.commit, a.path})
	}
}

// give hands over the text held. With more, its end begins the next piece.
func (a *addedLines) give(more bool) {
	if len(a.text) > a.given {
		a.visit(a.commit, a.path, string(a.text))
	}
	keep := []byte{}
	if more {
		keep = a.text[max(0, len(a.text)-addedOverlap):]
		// From the start of a line, unless one line fills it: half a word can read as a key.
		if i := bytes.IndexByte(keep, '\n') + 1; i < len(keep) {
			keep = keep[i:]
		}
	}
	a.text = append(a.text[:0], keep...)
	a.given = len(a.text)
}

// diffPath is a path as git writes it in a diff: after prefix, quoted when it holds an unusual
// character, and with a tab after it when it holds a space.
func diffPath(s, prefix string) string {
	s = strings.TrimSuffix(s, "\t")
	if strings.HasPrefix(s, `"`) {
		if plain, err := strconv.Unquote(s); err == nil {
			s = plain
		}
	}
	return strings.TrimPrefix(s, prefix)
}
