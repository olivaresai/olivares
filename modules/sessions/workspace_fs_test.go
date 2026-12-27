// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestJailRejectsTraversal is the headline security test: every escape attempt
// (lexical `..`, absolute path, NUL byte, and SYMLINK escape) must be REFUSED — never
// clamped to the root.
func TestJailRejectsTraversal(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// A real file inside the root (a legitimate target).
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	// A secret OUTSIDE the root, and a symlink inside the root pointing at it.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOPSECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(root, "escape")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	escapes := []string{
		"../" + filepath.Base(filepath.Dir(outside)) + "/secret.txt",
		"../../etc/passwd",
		"/etc/passwd",
		"sub/../../escapeme",
		"a\x00b",
		"escape",   // a symlink whose target is outside the root
		"escape/x", // through the escaping symlink
	}
	for _, rel := range escapes {
		if _, err := resolveWithin(root, rel, true); err == nil {
			t.Errorf("resolveWithin(%q) must be refused, but it resolved", rel)
		}
	}
	// A WRITE (mustExist=false) through the escaping symlink's parent must also fail.
	if _, err := resolveWithin(root, "escape/newfile", false); err == nil {
		t.Errorf("write through an escaping symlink must be refused")
	}
}

// TestJailAcceptsInRoot confirms legitimate in-root paths resolve (including a `..`
// that stays inside, and a create path that does not yet exist).
func TestJailAcceptsInRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok := []struct {
		rel       string
		mustExist bool
	}{
		{"a/f.txt", true},
		{"a/b", true},
		{"a/b/../f.txt", true}, // stays inside
		{".", true},
		{"a/b/new.txt", false}, // create path, parent exists
	}
	for _, c := range ok {
		abs, err := resolveWithin(root, c.rel, c.mustExist)
		if err != nil {
			t.Errorf("resolveWithin(%q, mustExist=%v) = %v, want ok", c.rel, c.mustExist, err)
			continue
		}
		if !within(mustEval(t, root), abs) {
			t.Errorf("resolved %q -> %q escaped the root", c.rel, abs)
		}
	}
}

// TestJailSymlinkWithinRootAllowed confirms a symlink that stays inside the root is
// followed and accepted (the jail blocks ESCAPE, not all symlinks).
func TestJailSymlinkWithinRootAllowed(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on windows")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	abs, err := resolveWithin(root, "link.txt", true)
	if err != nil {
		t.Fatalf("an in-root symlink must resolve, got %v", err)
	}
	if filepath.Base(abs) != "real.txt" {
		t.Fatalf("symlink should resolve to its in-root target, got %q", abs)
	}
}

// TestJailTakesNamesAsGiven: a leading or trailing space is part of a name, never trimmed
// onto the file beside it, and only the empty path and "." name the root.
func TestJailTakesNamesAsGiven(t *testing.T) {
	t.Parallel()

	root := mustEval(t, t.TempDir())
	fixtureWrite(t, root, "a.txt", "twin")
	fixtureWrite(t, root, "a.txt ", "spaced")
	fixtureWrite(t, root, " dir /f", "x")
	for rel, want := range map[string]string{
		"a.txt": "a.txt", "a.txt ": "a.txt ", " dir /f": " dir /f", " dir ": " dir ", "": "", ".": "", "./a.txt ": "a.txt ",
	} {
		abs, err := resolveBeneath(root, rel, true)
		if err != nil || abs != filepath.Join(root, want) {
			t.Errorf("resolveBeneath(%q) = %q, %v; want %q", rel, abs, err, filepath.Join(root, want))
		}
	}
	for _, rel := range []string{" ", " a.txt", "a.txt  ", "\ta.txt", "a.txt\n"} {
		if _, err := resolveBeneath(root, rel, true); !errors.Is(err, errFileNotExist) {
			t.Errorf("resolveBeneath(%q) = %v, want errFileNotExist: it names no entry", rel, err)
		}
	}
	if abs, err := resolveBeneath(root, " new ", false); err != nil || abs != filepath.Join(root, " new ") {
		t.Errorf("a create path keeps its spaces: %q, %v", abs, err)
	}
}

// TestResolveEntryBeneath: the entry's directory is resolved and confined like any path of
// the jail; the entry's own name is returned as given and never followed.
func TestResolveEntryBeneath(t *testing.T) {
	t.Parallel()

	root := mustEval(t, t.TempDir())
	outside := mustEval(t, t.TempDir())
	fixtureWrite(t, root, "real/f.txt", "x")
	fixtureWrite(t, outside, "secret.txt", "s")
	for target, name := range map[string]string{
		"real": "alias", "real/f.txt": "to-file", "missing": "dead", outside: "out", filepath.Join(outside, "secret.txt"): "out-file",
	} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	for rel, want := range map[string][2]string{
		"to-file":          {root, "to-file"},                            // a link: the link, not its target
		"dead":             {root, "dead"},                               // leads nowhere
		"out":              {root, "out"},                                // leads out: still an entry of the root
		"out-file":         {root, "out-file"},                           //
		"alias":            {root, "alias"},                              // a link to a folder: the link
		"alias/f.txt":      {filepath.Join(root, "real"), "f.txt"},       // the directory is resolved
		"alias/new":        {filepath.Join(root, "real"), "new"},         // the entry need not exist
		"real/../to-file":  {root, "to-file"},                            // traversal that stays inside is folded
		"real/f.txt ":      {filepath.Join(root, "real"), "f.txt "},      // the name as given
		" leading":         {root, " leading"},                           //
		"":                 {root, ""},                                   // the root itself
		".":                {root, ""},                                   //
		"real/..":          {root, ""},                                   //
		"real/f.txt/below": {filepath.Join(root, "real/f.txt"), "below"}, // a file as the directory: the caller's open refuses it
	} {
		dir, base, err := resolveEntryBeneath(root, rel, true)
		if err != nil || dir != want[0] || base != want[1] {
			t.Errorf("resolveEntryBeneath(%q) = %q, %q, %v; want %q, %q", rel, dir, base, err, want[0], want[1])
		}
	}
	for rel, want := range map[string]error{
		"out/secret.txt": errTraversal, // a link out of the root in the directory
		"out/new":        errTraversal,
		"../x":           errTraversal,
		"..":             errTraversal,
		"real/../../x":   errTraversal,
		"/etc/passwd":    errTraversal,
		"a\x00b":         errTraversal,
		"dead/x":         errFileNotExist, // the directory must exist
		"missing/x":      errFileNotExist,
	} {
		if _, _, err := resolveEntryBeneath(root, rel, true); !errors.Is(err, want) {
			t.Errorf("resolveEntryBeneath(%q) = %v, want %v", rel, err, want)
		}
	}
	// A destination's directory may be missing, as for every path the jail admits to
	// create: it is judged where it would be. Below a link that leads nowhere there is no
	// directory to act in, which the caller finds when it opens it (jailEntry).
	for rel, want := range map[string]string{"missing/x": filepath.Join(root, "missing"), "dead/x": filepath.Join(root, "dead")} {
		if dir, base, err := resolveEntryBeneath(root, rel, false); err != nil || dir != want || base != "x" {
			t.Errorf("resolveEntryBeneath(%q, false) = %q, %q, %v; want %q, x", rel, dir, base, err, want)
		}
	}
	for _, rel := range []string{"out/new", "../x"} {
		if _, _, err := resolveEntryBeneath(root, rel, false); !errors.Is(err, errTraversal) {
			t.Errorf("resolveEntryBeneath(%q, false) = %v, want %v", rel, err, errTraversal)
		}
	}
}

// TestUnderAllowedSubpath confirms the subpath allowlist confines the file API to the
// declared subtrees (empty allowlist = the whole root).
func TestUnderAllowedSubpath(t *testing.T) {
	t.Parallel()

	root := mustEval(t, t.TempDir())
	if underAllowedSubpath(root, nil, filepath.Join(root, "anything")) != true {
		t.Error("empty allowlist must expose the whole root")
	}
	allow := []string{"src", "docs"}
	if !underAllowedSubpath(root, allow, filepath.Join(root, "src", "main.go")) {
		t.Error("a path under an allowed subpath must pass")
	}
	if underAllowedSubpath(root, allow, filepath.Join(root, "secrets", "k")) {
		t.Error("a path outside every allowed subpath must be refused")
	}
}

// mustHoldRoot holds dir as a resolution holds a folder's root, closed when the test ends.
func mustHoldRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("eval %q: %v", p, err)
	}
	return r
}

// TestResolveWithinRootGone fails closed when the workspace root is unavailable.
func TestResolveWithinRootGone(t *testing.T) {
	t.Parallel()

	if _, err := resolveWithin(filepath.Join(t.TempDir(), "does-not-exist"), "x", true); err == nil {
		t.Fatal("a missing root must fail closed, not resolve")
	}
}

// sanity: the traversal sentinel is what the jail returns for an escape.
func TestTraversalSentinel(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	_, err := resolveWithin(root, "../escape", true)
	if !errors.Is(err, errTraversal) {
		t.Fatalf("escape error = %v, want errTraversal", err)
	}
}

// The jail/listing admitted the original folder. Swap it before either content
// reader opens the file, deterministically exercising the check/open race.
func TestWorkspaceReadRejectsSwappedParent(t *testing.T) {
	if !fileScopeSupported {
		t.Skip("descriptor path checks require Linux")
	}
	for _, reader := range []string{"raw", "archive", "changes"} {
		for _, outside := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/outside=%t", reader, outside), func(t *testing.T) {
				root := t.TempDir()
				fixtureWrite(t, root, "allowed/slot/note.txt", "allowed content")
				denied := filepath.Join(root, "denied")
				if outside {
					denied = t.TempDir()
				}
				fixtureWrite(t, denied, "note.txt", "denied content")
				root = mustEval(t, root)
				ws := &resolvedWorkspace{rootReal: root, root: mustHoldRoot(t, root), allowSubpaths: []string{"allowed"}, maxReadBytes: 1024}
				abs, err := ws.jail("allowed/slot/note.txt", true)
				if err != nil {
					t.Fatal(err)
				}
				slot := filepath.Dir(abs)
				if err := os.Rename(slot, slot+"-saved"); err != nil {
					t.Fatal(err)
				}
				target, err := filepath.Rel(filepath.Dir(slot), denied)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, slot); err != nil {
					t.Fatal(err)
				}
				var data []byte
				switch reader {
				case "raw":
					// The raw route uses this opener before reading any content.
					var f *os.File
					f, _, err = ws.openRegularForRead(abs)
					if err == nil {
						data, err = io.ReadAll(f)
						_ = f.Close()
					}
				case "archive":
					a := archive{m: New(), ctx: context.Background(), ws: ws}
					data, err = a.read(abs, "allowed/slot/note.txt", 15)
				case "changes":
					fileRoot, openErr := os.OpenRoot(root)
					if openErr != nil {
						t.Fatal(openErr)
					}
					defer fileRoot.Close()
					var out runChangedFileDTO
					out, err = readChangedFile(fileRoot, ws, "allowed/slot/note.txt")
					data = []byte(out.Text)
				}
				var refusal *runErr
				if len(data) != 0 || !errors.As(err, &refusal) || refusal.status != http.StatusForbidden {
					t.Fatalf("swapped parent read = %q, %v; want no bytes and 403", data, err)
				}
			})
		}
	}
}
