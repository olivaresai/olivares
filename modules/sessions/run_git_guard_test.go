// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"os"
	"path/filepath"
	"testing"
)

// pausedStateFile writes one of Git's paused-operation state files, as the session's
// tool can: everything under .git but hooks, config and commondir is in its folder.
func pausedStateFile(t *testing.T, repo, rel, body string) {
	t.Helper()
	full := filepath.Join(repo, ".git", rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Git ends a todo command word at a space, a tab, a carriage return or the end of the
// line, after any leading spaces and tabs (sequencer.c is_command), and takes x for
// exec. The guard reads the todo the same way: an exec step is refused whatever
// separates it from its command.
func TestRunsProgramsReadsTheTodoAsGitDoes(t *testing.T) {
	repo := gitRepoFixture(t)
	g := sessionGit{dir: repo}
	for name, todo := range map[string]string{
		"a space":            "pick 1234567 one\nexec touch ran\n",
		"a tab":              "pick 1234567 one\nexec\ttouch ran\n",
		"x and a tab":        "x\ttouch ran\n",
		"x and a space":      "x touch ran\n",
		"a carriage return":  "exec\rtouch ran\n",
		"leading whitespace": " \t exec\ttouch ran\n",
		"the last line":      "pick 1234567 one\nexec\ttouch ran",
	} {
		pausedStateFile(t, repo, "rebase-merge/git-rebase-todo", todo)
		if !g.runsPrograms("rebase") {
			t.Errorf("%s: an exec step %q was not refused", name, todo)
		}
	}
	for name, todo := range map[string]string{
		"picks only":         "pick 1234567 one\npick 89abcde two\n",
		"a comment":          "pick 1234567 one\n# exec\ttouch ran\n",
		"an empty todo":      "",
		"a word beyond exec": "pick 1234567 execute the plan\n",
	} {
		pausedStateFile(t, repo, "rebase-merge/git-rebase-todo", todo)
		if g.runsPrograms("rebase") {
			t.Errorf("%s: %q was refused, but runs no program", name, todo)
		}
	}
}

// sequencer/opts is Git config syntax: section and key names ignore case, and a key may
// sit on its section's line. A strategy that is not built into Git names a program
// (git-merge-<name>), so it is refused however it is spelled; one the guard cannot read
// as a plain built-in name is refused too.
func TestRunsProgramsReadsSequencerOptionsAsGitConfig(t *testing.T) {
	repo := gitRepoFixture(t)
	g := sessionGit{dir: repo}
	for name, opts := range map[string]string{
		"a capital key":            "[options]\n\tStrategy = probe\n",
		"the key on the section":   "[options] strategy = probe\n",
		"capitals throughout":      "[OPTIONS]\n\tSTRATEGY=probe\n",
		"a quoted value":           "[options]\n\tstrategy = \"probe\"\n",
		"a built-in name in caps":  "[options]\n\tstrategy = ORT\n",
		"a key with no value":      "[options]\n\tstrategy\n",
		"a value with a comment":   "[options]\n\tstrategy = ort ; probe\n",
		"another strategy key":     "[options]\n\tstrategyx = probe\n",
		"a section with no ending": "[options strategy = probe\n",
	} {
		pausedStateFile(t, repo, "sequencer/opts", opts)
		if !g.runsPrograms("cherry-pick") {
			t.Errorf("%s: %q was not refused", name, opts)
		}
	}
	for name, opts := range map[string]string{
		"a built-in strategy": "[options]\n\tStrategy = ort\n",
		"strategy options":    "[options]\n\tstrategy-option = theirs\n\tallow-empty = true\n",
		"no strategy":         "[options]\n\tno-commit = true\n",
	} {
		pausedStateFile(t, repo, "sequencer/opts", opts)
		if g.runsPrograms("cherry-pick") {
			t.Errorf("%s: %q was refused, but names no program", name, opts)
		}
	}
}

// Taking a side that deleted a file runs git rm, which unlinks through a symlinked
// parent folder. The engine checks every parent is a real folder in the session folder
// first, so path confinement does not rest on the OS policy alone.
func TestRealParentsRefusesASymlinkedFolder(t *testing.T) {
	repo := gitRepoFixture(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "a", "b", "deep")); err != nil {
		t.Fatal(err)
	}
	g := sessionGit{dir: repo}
	for _, rel := range []string{"link/f.txt", "a/b/deep/f.txt", "a/b/deep/c/f.txt"} {
		if err := g.realParents(rel); err == nil {
			t.Errorf("%s: a symlinked parent was not refused", rel)
		}
	}
	for _, rel := range []string{"f.txt", "a/b/f.txt", "a/missing/f.txt", "link"} {
		if err := g.realParents(rel); err != nil {
			t.Errorf("%s: refused: %v", rel, err)
		}
	}
}

// Git reads rebase-merge/strategy as one line, dropping only its last newline (and a
// carriage return before it), and a value in sequencer/opts as config, dropping only
// spaces and tabs around it. Any other byte is part of the name, and a name that is not
// built in is a program Git runs, so the guard compares the name exactly as Git does.
func TestRunsProgramsComparesTheStrategyExactly(t *testing.T) {
	repo := gitRepoFixture(t)
	g := sessionGit{dir: repo}
	pausedStateFile(t, repo, "rebase-merge/git-rebase-todo", "pick 1234567 one\n")
	for name, strategy := range map[string]string{
		"a trailing space":  "ort \n",
		"a leading space":   " ort\n",
		"a vertical tab":    "ort\v",
		"a form feed":       "ort\f\n",
		"two newlines":      "ort\n\n",
		"an empty file":     "",
		"a capital name":    "Ort\n",
		"a no-break space":  "ort\u00a0\n",
		"a carriage return": "ort\r",
	} {
		pausedStateFile(t, repo, "rebase-merge/strategy", strategy)
		if !g.runsPrograms("rebase") {
			t.Errorf("rebase, %s: strategy %q was not refused", name, strategy)
		}
	}
	for name, strategy := range map[string]string{
		"a bare name": "ort",
		"a newline":   "ort\n",
		"a CRLF":      "recursive\r\n",
	} {
		pausedStateFile(t, repo, "rebase-merge/strategy", strategy)
		if g.runsPrograms("rebase") {
			t.Errorf("rebase, %s: strategy %q was refused, but is built in", name, strategy)
		}
	}
	for name, opts := range map[string]string{
		"a vertical tab":   "[options]\n\tstrategy = ort\v\n",
		"a form feed":      "[options]\n\tstrategy = \fort\n",
		"a no-break space": "[options]\n\tstrategy = ort\u00a0\n",
	} {
		pausedStateFile(t, repo, "sequencer/opts", opts)
		if !g.runsPrograms("cherry-pick") {
			t.Errorf("cherry-pick, %s: %q was not refused", name, opts)
		}
	}
	for name, opts := range map[string]string{
		"spaces and tabs": "[options]\n\tstrategy = \t ort \t\n",
		"a CRLF":          "[options]\r\n\tstrategy = ort\r\n",
	} {
		pausedStateFile(t, repo, "sequencer/opts", opts)
		if g.runsPrograms("cherry-pick") {
			t.Errorf("cherry-pick, %s: %q was refused, but names a built-in strategy", name, opts)
		}
	}
}
