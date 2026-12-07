// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/release"
)

// The development tree contains documents the public export intentionally omits.
// Check its real manifest; in an exported or assembled tree, check the shipped files directly.
func publicDocumentPaths(t *testing.T) map[string]bool {
	t.Helper()
	paths, err := publicDocumentPathsIn(filepath.Clean("../.."))
	if err != nil {
		t.Fatal(err)
	}
	if !paths["LICENSING.md"] || !paths["docs/SECURITY-HARDENING.md"] {
		t.Fatal("public document inventory is missing the licensing or security guide")
	}
	return paths
}

// publicDocumentPathsIn lists the public documents of the tree at root: the export's manifest
// in the development tree, the files the tree holds otherwise. A tree with the licensed module
// (enterprise/go.mod) is an assembled one, whatever .git it carries.
func publicDocumentPathsIn(root string) (map[string]bool, error) {
	paths := map[string]bool{}
	_, gitErr := os.Stat(filepath.Join(root, ".git"))
	if gitErr != nil && !os.IsNotExist(gitErr) {
		return nil, gitErr
	}
	_, licensedErr := os.Stat(filepath.Join(root, "enterprise/go.mod"))
	if licensedErr != nil && !os.IsNotExist(licensedErr) {
		return nil, licensedErr
	}
	development := gitErr == nil && licensedErr != nil
	if _, err := os.Stat(filepath.Join(root, "scripts/export-public.sh")); err == nil && development {
		cmd := exec.Command("bash", "scripts/export-public.sh", "--manifest")
		cmd.Dir = root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("read public export manifest: %v\n%s", err, stderr.String())
		}
		for _, p := range strings.Fields(string(out)) {
			paths[p] = true
		}
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	} else {
		if err := filepath.WalkDir(root, func(p string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && entry.Name() == ".git" {
				return filepath.SkipDir
			}
			if !entry.IsDir() {
				rel, err := filepath.Rel(root, p)
				if err != nil {
					return err
				}
				paths[filepath.ToSlash(rel)] = true
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

// An assembled tree (the public tree with the licensed overlay, as the licensed build's CI tests it)
// can carry a .git of its own, and the Community export refuses the licensed files in it: its
// public documents are the files it holds, as in an exported tree.
func TestPublicDocumentPathsReadAnAssembledTreesFiles(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{".git/HEAD", "enterprise/go.mod", "docs/GUIDE.md"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, f), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	export := filepath.Join(root, "scripts/export-public.sh")
	if err := os.MkdirAll(filepath.Dir(export), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(export, []byte("echo 'enterprise-placed-community' >&2; exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths, err := publicDocumentPathsIn(root)
	if err != nil {
		t.Fatalf("an assembled tree with a .git: %v", err)
	}
	if !paths["docs/GUIDE.md"] || !paths["enterprise/go.mod"] {
		t.Fatalf("an assembled tree's documents are its files, got %v", paths)
	}
}

var publicDocReference = regexp.MustCompile("(?:^|[\\s(`])((?:[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+)|(?:[A-Z][A-Z0-9_-]*\\.md))")

func checkPublicDocReferences(t *testing.T, paths map[string]bool, text string) {
	t.Helper()
	for _, match := range publicDocReference.FindAllStringSubmatch(text, -1) {
		target := strings.TrimRight(match[1], ".")
		if prefix, _, hasSlash := strings.Cut(target, "/"); hasSlash {
			// Relative input files and paths outside repository directories are user data.
			if prefix == "." || prefix == ".." {
				continue
			}
			info, err := os.Stat(filepath.Join("../..", prefix))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if !info.IsDir() {
				continue
			}
		}
		if paths[target] {
			continue
		}
		// A cited directory ships if the manifest includes files below it.
		found := false
		for p := range paths {
			if strings.HasPrefix(p, strings.TrimRight(target, "/")+"/") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("repository reference %q is absent from the public export", target)
		}
	}
}

func TestCLIHelpDocumentReferencesAreExported(t *testing.T) {
	paths := publicDocumentPaths(t)
	walk(t, newRootCmd(), func(path string, cmd *cobra.Command) {
		// A command placed above Community (withheldCommands) is not in the export: its file is
		// withheld, so its help ships only in the licensed build, with the files it names.
		if placedAboveCommunity(strings.Fields(path)[1:]) {
			return
		}
		t.Run(path, func(t *testing.T) {
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			if err := cmd.Help(); err != nil {
				t.Fatal(err)
			}
			checkPublicDocReferences(t, paths, out.String())
		})
	})
}

func TestLoginGuideDocumentReferencesAreExported(t *testing.T) {
	paths := publicDocumentPaths(t)
	problems, err := loginGuideProblems(filepath.Clean("../.."), paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range problems {
		t.Error(problem)
	}
}

const loginGuide = "docs/LOGIN-ENFORCEMENT-OPERATIONS.md"

// loginGuideProblems checks the login guide of the tree at root against the
// tree's public documents (paths): a guide the editions place in Business stays
// out of the export, and a guide the tree ships names only documents it ships.
// An assembled tree (one with the licensed module, enterprise/go.mod) ships the
// Business guide, so there it is checked as a shipped one.
func loginGuideProblems(root string, paths map[string]bool) ([]string, error) {
	placement, err := os.ReadFile(filepath.Join(root, ".github/ci/edition-paths.tsv"))
	if errors.Is(err, fs.ErrNotExist) {
		// The export carries only the documentation rows, under their own name.
		placement, err = os.ReadFile(filepath.Join(root, ".github/ci/edition-docs-paths.tsv"))
	}
	if err != nil {
		return nil, err
	}
	_, licensedErr := os.Stat(filepath.Join(root, "enterprise/go.mod"))
	if licensedErr != nil && !os.IsNotExist(licensedErr) {
		return nil, licensedErr
	}
	assembled, where := licensedErr == nil, "the public export"
	if assembled {
		where = "the assembled tree"
	}
	if !assembled && strings.Contains(string(placement), loginGuide+"\tbusiness\t") {
		if paths[loginGuide] {
			return []string{"Business login guide must not reach the public export"}, nil
		}
		return nil, nil
	}
	if !paths[loginGuide] {
		return []string{"login guide is missing from " + where}, nil
	}
	text, err := os.ReadFile(filepath.Join(root, loginGuide))
	if err != nil {
		return nil, err
	}
	links := regexp.MustCompile(`\]\(([^)#]+\.md)(?:#[^)]*)?\)`).FindAllStringSubmatch(string(text), -1)
	if len(links) == 0 {
		return []string{"login guide contains no document links"}, nil
	}
	var problems []string
	for _, link := range links {
		target := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(loginGuide), link[1])))
		if !paths[target] {
			problems = append(problems, fmt.Sprintf("%s links to %q, absent from %s", loginGuide, target, where))
		}
	}
	return problems, nil
}

// The licensed build's CI tests the public tree assembled with its overlay, and
// that tree holds the Business-placed login guide: there the guide must be
// present and name only documents the tree holds. The export keeps it out.
func TestLoginGuideIsCheckedInTheTreeThatHoldsIt(t *testing.T) {
	tree := func(t *testing.T, files ...string) string {
		t.Helper()
		root := t.TempDir()
		for _, f := range append([]string{".github/ci/edition-paths.tsv"}, files...) {
			body := "x\n"
			switch f {
			case ".github/ci/edition-paths.tsv":
				body = loginGuide + "\tbusiness\tI6\tRequired SSO\n"
			case loginGuide:
				body = "See [the hardening guide](SECURITY-HARDENING.md#sso).\n"
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, f), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	check := func(t *testing.T, root string) []string {
		t.Helper()
		paths, err := publicDocumentPathsIn(root)
		if err != nil {
			t.Fatal(err)
		}
		problems, err := loginGuideProblems(root, paths)
		if err != nil {
			t.Fatal(err)
		}
		return problems
	}
	t.Run("an assembled tree with the guide and its links", func(t *testing.T) {
		if got := check(t, tree(t, "enterprise/go.mod", loginGuide, "docs/SECURITY-HARDENING.md")); len(got) != 0 {
			t.Errorf("an assembled tree holding the Business guide = %v, want no problem", got)
		}
	})
	t.Run("an assembled tree whose guide names a document it lacks", func(t *testing.T) {
		got := check(t, tree(t, "enterprise/go.mod", loginGuide))
		if len(got) != 1 || !strings.Contains(got[0], `"docs/SECURITY-HARDENING.md"`) {
			t.Errorf("an assembled tree missing a linked document = %v, want that link named", got)
		}
	})
	t.Run("an assembled tree without the guide", func(t *testing.T) {
		if got := check(t, tree(t, "enterprise/go.mod")); len(got) != 1 || !strings.Contains(got[0], "missing") {
			t.Errorf("an assembled tree without the Business guide = %v, want it missing", got)
		}
	})
	t.Run("an export that carries the Business guide", func(t *testing.T) {
		if got := check(t, tree(t, loginGuide, "docs/SECURITY-HARDENING.md")); len(got) != 1 || !strings.Contains(got[0], "must not reach the public export") {
			t.Errorf("an export holding the Business guide = %v, want it refused", got)
		}
	})
	t.Run("an export without the Business guide", func(t *testing.T) {
		if got := check(t, tree(t)); len(got) != 0 {
			t.Errorf("an export without the Business guide = %v, want no problem", got)
		}
	})
}

func TestCRLWarningDocumentReferencesAreExported(t *testing.T) {
	paths := publicDocumentPaths(t)
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	dir := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writeLicenseTrustDocument(dir, license.TrustDocument{Keys: []license.TrustDocumentKey{
		{PublicKey: pub, State: license.KeyStateCurrent},
	}}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	blob, err := license.Sign(license.Claims{Licensee: "Documentation test", Serial: "doc-test", IssuedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, licenseFileName), []byte(blob), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := describeCRLForLicense(dir, release.Manifest{Revoked: &release.RevokedSet{Serials: []string{"doc-test"}}}, now)
	text := strings.Join(lines, "\n")
	if !strings.Contains(text, "INSTALLED license is REVOKED") {
		t.Fatalf("revoked license warning was not exercised: %s", text)
	}
	checkPublicDocReferences(t, paths, text)
}

// placedAboveCommunity says whether args names a command, or a command under one, that
// withheldCommands places above Community: the Community export does not carry its file.
func placedAboveCommunity(args []string) bool {
	for n := len(args); n > 0; n-- {
		if _, listed := withheldCommands[strings.Join(args[:n], " ")]; listed {
			return true
		}
	}
	return false
}
