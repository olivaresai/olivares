// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// addedBy is what AddedLines gave, one "commit path: text" for each piece, with the commits
// named as the test names them.
func addedBy(t *testing.T, f *gitFixture, names map[string]string, commit string, published []string) []string {
	t.Helper()
	var got []string
	err := f.x.AddedLines(context.Background(), f.server, commit, published, func(commit, path, text string) {
		got = append(got, fmt.Sprintf("%s %s: %s", names[commit], path, strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "|")))
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A push sends the whole history the remote lacks, so a line added by one commit and removed by
// the next is sent, and is read.
func TestAddedLinesReadsEveryCommitTheRemoteLacks(t *testing.T) {
	f := newGitFixture(t)
	first := changeOn(t, f, f.base, func(w string) { writeFile(t, filepath.Join(w, "config", "app.env"), "one\n") })
	last := changeOn(t, f, first, func(w string) {
		if err := os.Remove(filepath.Join(w, "config", "app.env")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(w, "b.txt"), "two\n")
	})
	names := map[string]string{f.base: "base", first: "first", last: "last"}
	unknown := strings.Repeat("1", 40)
	for name, tc := range map[string]struct {
		published []string
		want      []string
	}{
		"the remote has the base":      {[]string{f.base}, []string{"first config/app.env: one", "last b.txt: two"}},
		"the remote has the first one": {[]string{f.base, first}, []string{"last b.txt: two"}},
		"a head the repository lacks":  {[]string{unknown, f.base}, []string{"first config/app.env: one", "last b.txt: two"}},
		"an empty remote":              {[]string{}, []string{"base .github/workflows/ci.yml: on: push", "base a.txt: one", "first config/app.env: one", "last b.txt: two"}},
		"the remote has them all":      {[]string{last}, []string{"last b.txt: two"}},
		"no remote named":              {nil, []string{"last b.txt: two"}},
	} {
		if got := addedBy(t, f, names, last, tc.published); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if err := f.x.AddedLines(context.Background(), f.server, last, []string{"--all"}, func(_, _, _ string) {}); err == nil {
		t.Error("a head that is no object id was accepted")
	}
}

// A merge brings lines of its parents, which are read in their own commits or are on the remote
// already, and may add its own, also in a file git takes for binary.
func TestAddedLinesOfAMergeAreItsOwn(t *testing.T) {
	f := newGitFixture(t)
	file := func(w, name, text string) { writeFile(t, filepath.Join(w, name), text) }
	start := changeOn(t, f, f.base, func(w string) { file(w, "m.txt", "1\n2\n3\n4\n5\n6\n") })
	main := changeOn(t, f, start, func(w string) {
		file(w, "m.txt", "main\n2\n3\n4\n5\n6\n")
		file(w, "main.txt", "of main\n")
		file(w, "blob", "\x00main\n")
	})
	side := changeOn(t, f, start, func(w string) { file(w, "m.txt", "1\n2\n3\n4\n5\nside\n") })
	merge := changeOn(t, f, side, func(w string) {
		run(t, w, "merge", "-q", "--no-commit", "--no-ff", main)
		file(w, "m.txt", "main\n2\nmerge\n4\n5\nside\n")
		file(w, "new.txt", "of the merge\n")
		file(w, "blob", "\x00merge\n")
	})
	names := map[string]string{start: "start", main: "main", side: "side", merge: "merge"}
	want := []string{"side m.txt: side", "merge m.txt: merge", "merge new.txt: of the merge", "merge blob: \x00merge", "merge blob: \x00merge"}
	if got := addedBy(t, f, names, merge, []string{main}); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := addedBy(t, f, names, merge, nil); !slices.Equal(got, want[1:]) {
		t.Errorf("alone: got %q, want %q", got, want[1:])
	}
}

// No size makes a file unreadable, and nothing in it is missed or cut where a piece ends.
func TestAddedLinesGivesALargeFileInPieces(t *testing.T) {
	f := newGitFixture(t)
	block := func(i int) string {
		return fmt.Sprintf("begin %d\n%send %d\n", i, strings.Repeat(strings.Repeat("k", 63)+"\n", 48), i)
	}
	var text strings.Builder
	blocks := 0
	for text.Len() < 5*addedPiece/2 {
		text.WriteString(block(blocks))
		blocks++
	}
	long := strings.Repeat("x", 3*addedPiece/2) + " marker " + strings.Repeat("y", addedPiece)
	commit := changeOn(t, f, f.base, func(w string) {
		writeFile(t, filepath.Join(w, "keys.txt"), text.String())
		writeFile(t, filepath.Join(w, "long.txt"), long)
	})
	whole, marker, pieces := map[int]bool{}, 0, map[string]int{}
	err := f.x.AddedLines(context.Background(), f.server, commit, []string{f.base}, func(_, path, text string) {
		pieces[path]++
		if len(text) > 3*addedPiece {
			t.Errorf("a piece of %s holds %d bytes", path, len(text))
		}
		if path == "long.txt" {
			marker += strings.Count(text, " marker ")
			return
		}
		if !strings.HasPrefix(text, "begin") && !strings.HasPrefix(text, "k") && !strings.HasPrefix(text, "end") {
			t.Errorf("a piece starts inside a line: %q", text[:20])
		}
		for i := range blocks {
			if at := strings.Index(text, fmt.Sprintf("begin %d\n", i)); at >= 0 && strings.HasPrefix(text[at:], block(i)) {
				whole[i] = true
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(whole) != blocks || marker == 0 || pieces["keys.txt"] < 3 || pieces["long.txt"] < 2 {
		t.Fatalf("%d of %d blocks whole, marker seen %d times, pieces %v", len(whole), blocks, marker, pieces)
	}
}

func TestAddedLinesNamesThePathAndReadsOnlyContent(t *testing.T) {
	f := newGitFixture(t)
	const odd = "sp ace \"\u00e9\"\t.txt"
	commit := changeOn(t, f, f.base, func(w string) {
		writeFile(t, filepath.Join(w, odd), "odd\n")
		writeFile(t, filepath.Join(w, "with space.txt"), "space\n")
		// Content that reads as a diff: every line of it is content.
		writeFile(t, filepath.Join(w, "patch"), "++ b/other\n@@ -1 +1 @@\ndiff --git a/x b/x\n"+f.base+"\n\nlast")
	})
	got := addedBy(t, f, map[string]string{commit: "c"}, commit, []string{f.base})
	want := []string{"c patch: ++ b/other|@@ -1 +1 @@|diff --git a/x b/x|" + f.base + "||last", "c " + odd + ": odd", "c with space.txt: space"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRemoteHeadsAreItsBranchesAndTags(t *testing.T) {
	f := newGitFixture(t)
	later := changeOn(t, f, f.commit, func(w string) { writeFile(t, filepath.Join(w, "c.txt"), "three\n") })
	run(t, f.server, "push", "-q", f.target, f.commit+":refs/heads/work", later+":refs/tags/v1", later+":refs/pull/1/head")
	got, err := f.x.RemoteHeads(context.Background(), RemoteRef{URL: "file://" + f.target, Scheme: "file"})
	slices.Sort(got)
	want := []string{f.base, f.commit, later}
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("heads = %v %v, want %v", got, err, want)
	}
	if got, err := f.x.RemoteHeads(context.Background(), RemoteRef{URL: "file://" + f.target + "-gone", Scheme: "file"}); err == nil {
		t.Fatalf("a remote that does not answer has heads %v", got)
	}
}
