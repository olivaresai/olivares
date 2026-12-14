// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrNoConflict: the named file has no unmerged entry in the index.
var ErrNoConflict = errors.New("this file has no conflict")

// conflictTextLimit is the most bytes of one side of a conflicted file read as text;
// a larger side, like a binary one, is resolved by choosing a side.
const conflictTextLimit = 256 * 1024

// resolveContentLimit is the most bytes of text a file is resolved to.
const resolveContentLimit = 1024 * 1024

// LocalConflict is one conflicted file: the text of each side Git holds for it, nil
// where that side has no such file. Text is false when a side is binary, too large or
// not a regular file; then no text is given and the file is resolved by a side.
// Working is the work-tree file, set by the caller that can read the folder.
type LocalConflict struct {
	Path    string  `json:"path"`
	Text    bool    `json:"text"`
	Base    *string `json:"base"`
	Ours    *string `json:"ours"`
	Theirs  *string `json:"theirs"`
	Working *string `json:"working"`
}

// unmergedEntry is one stage of a conflicted path: 1 base, 2 ours, 3 theirs.
type unmergedEntry struct {
	mode, id string
}

// unmerged reads the unmerged stages of exactly the file p.
func (l LocalRepository) unmerged(ctx context.Context, p string) (map[int]unmergedEntry, error) {
	if err := localPath(p); err != nil {
		return nil, err
	}
	raw, err := l.run(ctx, []string{"ls-files", "--unmerged", "-z", "--", p}, "", nil)
	if err != nil {
		return nil, err
	}
	stages := map[int]unmergedEntry{}
	for _, record := range strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00") {
		if record == "" {
			continue
		}
		meta, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || name != p {
			return nil, fmt.Errorf("%w: paths must name one file", ErrLocalInput)
		}
		stage, err := strconv.Atoi(fields[2])
		if err != nil || stage < 1 || stage > 3 || !objectID(fields[1]) {
			return nil, errors.New("Git returned an unreadable index entry") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
		}
		stages[stage] = unmergedEntry{mode: fields[0], id: fields[1]}
	}
	if len(stages) == 0 {
		return nil, ErrNoConflict
	}
	return stages, nil
}

func objectID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

func regularMode(mode string) bool { return mode == "100644" || mode == "100755" }

// Conflict reads the base, ours and theirs of one conflicted file. Nothing is written.
func (l LocalRepository) Conflict(ctx context.Context, p string) (LocalConflict, error) {
	stages, err := l.unmerged(ctx, p)
	if err != nil {
		return LocalConflict{}, err
	}
	out := LocalConflict{Path: p, Text: true}
	var ids []string
	for _, stage := range []int{1, 2, 3} {
		if e, ok := stages[stage]; ok {
			out.Text = out.Text && regularMode(e.mode)
			ids = append(ids, e.id)
		}
	}
	if !out.Text {
		return out, nil
	}
	sizes, err := l.run(ctx, []string{"cat-file", "--batch-check"}, strings.Join(ids, "\n")+"\n", nil)
	if err != nil {
		return LocalConflict{}, err
	}
	for _, line := range strings.Split(strings.TrimSpace(sizes), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[1] != "blob" {
			return LocalConflict{}, errors.New("Git returned an unreadable object") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
		}
		if n, err := strconv.Atoi(f[2]); err != nil || n > conflictTextLimit {
			out.Text = false
			return out, nil
		}
	}
	raw, err := l.run(ctx, []string{"cat-file", "--batch"}, strings.Join(ids, "\n")+"\n", nil)
	if err != nil {
		return LocalConflict{}, err
	}
	texts := map[string]string{}
	rest := raw
	for range ids {
		header, body, _ := strings.Cut(rest, "\n")
		f := strings.Fields(header)
		if len(f) != 3 {
			return LocalConflict{}, errors.New("Git returned an unreadable object") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n < 0 || len(body) < n+1 {
			return LocalConflict{}, errors.New("Git returned an unreadable object") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
		}
		texts[f[0]], rest = body[:n], body[n+1:]
	}
	for stage, side := range map[int]**string{1: &out.Base, 2: &out.Ours, 3: &out.Theirs} {
		e, ok := stages[stage]
		if !ok {
			continue
		}
		text := texts[e.id]
		if strings.IndexByte(text, 0) >= 0 || !utf8.ValidString(text) {
			return LocalConflict{Path: p}, nil
		}
		*side = &text
	}
	return out, nil
}

// Resolve settles one conflicted file: side ("ours" or "theirs") takes that side whole,
// and a side that has no such file deletes it; content is the text the person wrote.
// The work tree and the index change together, and nothing else does.
func (l LocalRepository) Resolve(ctx context.Context, p, side string, content *string) error {
	if (side == "") == (content == nil) || (side != "" && side != "ours" && side != "theirs") {
		return fmt.Errorf("%w: choose ours or theirs, or give the resolved text", ErrLocalInput)
	}
	if content != nil && (len(*content) > resolveContentLimit || strings.IndexByte(*content, 0) >= 0 || !utf8.ValidString(*content)) {
		return fmt.Errorf("%w: the resolved text must be at most 1 MiB of UTF-8 text", ErrLocalInput)
	}
	stages, err := l.unmerged(ctx, p)
	if err != nil {
		return err
	}
	var entry unmergedEntry
	if side != "" {
		e, ok := stages[map[string]int{"ours": 2, "theirs": 3}[side]]
		if !ok {
			// That side deleted the file: so does the resolution.
			_, err := l.run(ctx, []string{"rm", "--quiet", "--force", "--", p}, "", nil)
			return err
		}
		// A link or a submodule is not written from here.
		if !regularMode(e.mode) {
			return fmt.Errorf("%w: only a regular file is resolved from the session panel", ErrLocalInput)
		}
		entry = e
	} else {
		for _, stage := range []int{2, 3, 1} {
			if e, ok := stages[stage]; ok {
				entry.mode = e.mode
				break
			}
		}
		if !regularMode(entry.mode) {
			return fmt.Errorf("%w: choose a side for a file that is not a regular file", ErrLocalInput)
		}
		id, err := l.run(ctx, []string{"hash-object", "-w", "--no-filters", "--stdin"}, *content, nil)
		if err != nil {
			return err
		}
		entry.id = strings.TrimSpace(id)
		if !objectID(entry.id) {
			return errors.New("Git returned an unreadable object id") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Git
		}
	}
	if _, err := l.run(ctx, []string{"update-index", "--add", "--cacheinfo", entry.mode + "," + entry.id + "," + p}, "", nil); err != nil {
		return err
	}
	_, err = l.run(ctx, []string{"checkout-index", "--force", "--", p}, "", nil)
	return err
}

// identityInput refuses a profile Git cannot record as an identity.
func identityInput(name, email string) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(email) == "" || strings.ContainsAny(name+email, "\r\n\x00<>") {
		return &CommitRefusal{Reason: CommitRefusedNoIdentity, Err: fmt.Errorf("%w: your profile needs a name and email to commit", ErrLocalInput)}
	}
	return nil
}

// pausedNoPrograms keeps continue and abort from running a program the repository
// names: no editor, no signing program. Hooks are off in every session Git command.
var pausedNoPrograms = []string{"-c", "core.editor=true", "-c", "sequence.editor=true",
	"-c", "gpg.program=false", "-c", "gpg.ssh.program=false", "-c", "gpg.x509.program=false"}

// Continue finishes the paused merge, rebase or cherry-pick, committing as the person
// (the commits a rebase or cherry-pick replays keep their authors).
func (l LocalRepository) Continue(ctx context.Context, kind, name, email string) error {
	if err := identityInput(name, email); err != nil {
		return err
	}
	var args []string
	switch kind {
	case "merge":
		args = []string{"commit", "--no-edit", "--no-verify", "--no-gpg-sign"}
	case "rebase":
		args = []string{"rebase", "--continue"}
	case "cherry-pick":
		args = []string{"cherry-pick", "--continue"}
	default:
		return fmt.Errorf("%w: no merge, rebase or cherry-pick to continue", ErrLocalInput)
	}
	identity := []string{"GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email}
	if kind == "merge" {
		identity = append(identity, "GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email)
	}
	// The commits a rebase or cherry-pick replays merge file content, which runs any
	// merge driver a path's attributes name, and the session's tool can write those.
	_, err := l.runRefusing(ctx, true, append(append([]string(nil), pausedNoPrograms...), args...), "", identity)
	return err
}

// Abort ends the paused merge, rebase or cherry-pick and puts the branch back.
func (l LocalRepository) Abort(ctx context.Context, kind string) error {
	if kind != "merge" && kind != "rebase" && kind != "cherry-pick" {
		return fmt.Errorf("%w: no merge, rebase or cherry-pick to abort", ErrLocalInput)
	}
	// An abort applies a saved autostash, a content merge that runs any merge driver.
	_, err := l.runRefusing(ctx, true, append(append([]string(nil), pausedNoPrograms...), kind, "--abort"), "", nil)
	return err
}

// conflictMarked reports whether Git's diff of p is the combined diff of a file in
// conflict, which has no hunk to stage.
func conflictMarked(firstLine string) bool {
	return strings.HasPrefix(firstLine, "diff --cc ") || strings.HasPrefix(firstLine, "* Unmerged path ")
}
