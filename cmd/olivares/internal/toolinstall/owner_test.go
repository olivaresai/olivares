// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package toolinstall

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall/toolinstalltest"
)

// ownerTree is a real directory (no link in its own path) that holds one fake prefix.
type ownerTree struct {
	t    *testing.T
	root string
}

func newOwnerTree(t *testing.T) ownerTree {
	t.Helper()
	root, err := filepath.EvalSymlinks(toolinstalltest.ExecCapableDir(t))
	if err != nil {
		t.Fatal(err)
	}
	return ownerTree{t, root}
}

func (o ownerTree) file(path, body string, mode os.FileMode) string {
	o.t.Helper()
	full := filepath.Join(o.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		o.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), mode); err != nil {
		o.t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		o.t.Fatal(err)
	}
	return full
}

func (o ownerTree) link(target, path string) string {
	o.t.Helper()
	full := filepath.Join(o.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		o.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(o.root, target), full); err != nil {
		o.t.Fatal(err)
	}
	return full
}

const ownerScript = "#!/bin/sh\nexit 0\n"

func ownerOf(t *testing.T, driver, program, home string) Owner {
	t.Helper()
	o, err := NewEngine(NewCatalog(), EngineOptions{}).OwnerOf(t.Context(), filepath.Join(t.TempDir(), "tools"), driver, program, home)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestNPMOwnsAPackageItsPrefixLinks(t *testing.T) {
	tree := newOwnerTree(t)
	tree.file("lib/node_modules/@openai/codex/package.json", `{"name":"@openai/codex","version":"0.170.0"}`, 0o644)
	tree.file("lib/node_modules/@openai/codex/bin/codex.js", ownerScript, 0o755)
	npm := tree.file("bin/npm", ownerScript, 0o755)
	program := tree.link("lib/node_modules/@openai/codex/bin/codex.js", "bin/codex")

	o := ownerOf(t, "codex", program, t.TempDir())
	want := []string{npm, "install", "-g", "--prefix", tree.root, "--no-fund", "--no-audit", "@openai/codex@latest"}
	if o.Kind != OwnerNPM || o.Package != "@openai/codex" || !slices.Equal(o.Command, want) || o.Refused != "" {
		t.Fatalf("owner = %+v", o)
	}
	if o.Path != program || !strings.HasSuffix(o.Resolved, "/bin/codex.js") {
		t.Fatalf("paths = %q, %q", o.Path, o.Resolved)
	}
	if !slices.Equal(o.Writable, []string{filepath.Join(tree.root, "lib/node_modules"), filepath.Join(tree.root, "bin")}) {
		t.Fatalf("writable = %v", o.Writable)
	}
}

// An installation names its own release on disk, and reading it runs nothing. Where it names
// none, there is none: a warning about a guessed release would be worse than no warning.
func TestReleaseOnDiskIsWhatTheInstallationNames(t *testing.T) {
	for name, tc := range map[string]struct {
		driver, file, link, manifest, want string
	}{
		"an npm package": {"codex", "lib/node_modules/@openai/codex/bin/codex.js", "bin/codex",
			`{"name":"@openai/codex","version":"0.170.0"}`, "0.170.0"},
		"a package another npm client installed": {"qwen-code", "install/global/node_modules/@openai/codex/cli.js", "bin/qwen",
			`{"name":"@openai/codex","version":"0.28.4"}`, "0.28.4"},
		"a manifest of another package": {"codex", "lib/node_modules/@openai/codex/bin/codex.js", "bin/codex",
			`{"name":"codex","version":"0.170.0"}`, ""},
		"a manifest whose version is not one": {"codex", "lib/node_modules/@openai/codex/bin/codex.js", "bin/codex",
			`{"name":"@openai/codex","version":"latest"}`, ""},
		"a Homebrew keg at a revision":   {"codex", "Cellar/codex/0.170.0_1/bin/codex", "bin/codex", "", "0.170.0"},
		"a Homebrew cask":                {"claude", "Caskroom/claude-code/2.1.300/claude", "bin/claude", "", "2.1.300"},
		"the vendor's own versions":      {"claude", ".local/share/claude/versions/2.1.300", ".local/bin/claude", "", "2.1.300"},
		"a dated release":                {"cursor", ".local/share/cursor-agent/versions/2026.10.22-27dcf5f/cursor-agent", ".local/bin/agent", "", "2026.10.22-27dcf5f"},
		"a vendor directory without one": {"opencode", ".opencode/bin/opencode", "bin/opencode", "", ""},
		"a program on its own":           {"codex", "opt/codex", "bin/codex", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			tree := newOwnerTree(t)
			ran := filepath.Join(tree.root, "ran")
			tree.file(tc.file, "#!/bin/sh\necho ran > '"+ran+"'\n", 0o755)
			if tc.manifest != "" {
				modules, _, _ := strings.Cut(tc.file, "@openai/codex/")
				tree.file(modules+"@openai/codex/package.json", tc.manifest, 0o644)
			}
			if got := ReleaseOnDisk(tc.driver, tree.link(tc.file, tc.link)); got != tc.want {
				t.Fatalf("release = %q, want %q", got, tc.want)
			}
			if exists(ran) {
				t.Fatal("reading the release ran the tool")
			}
		})
	}
	if got := ReleaseOnDisk("codex", filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Fatalf("a program that is not there names %q", got)
	}
}

// A directory shaped like an npm package proves nothing by itself.
func TestNPMIsNotTheOwnerWithoutItsManifestAndLink(t *testing.T) {
	for name, build := range map[string]func(ownerTree) string{
		"the manifest names another package": func(o ownerTree) string {
			o.file("lib/node_modules/codex/package.json", `{"name":"@openai/codex"}`, 0o644)
			o.file("lib/node_modules/codex/codex.js", ownerScript, 0o755)
			return o.link("lib/node_modules/codex/codex.js", "bin/codex")
		},
		"no manifest": func(o ownerTree) string {
			o.file("lib/node_modules/codex/codex.js", ownerScript, 0o755)
			return o.link("lib/node_modules/codex/codex.js", "bin/codex")
		},
		"the prefix does not link it": func(o ownerTree) string {
			o.file("lib/node_modules/codex/package.json", `{"name":"codex"}`, 0o644)
			return o.file("lib/node_modules/codex/codex.js", ownerScript, 0o755)
		},
		"a project's own node_modules": func(o ownerTree) string {
			o.file("node_modules/codex/package.json", `{"name":"codex"}`, 0o644)
			o.file("node_modules/codex/codex.js", ownerScript, 0o755)
			return o.link("node_modules/codex/codex.js", "bin/codex")
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := ownerOf(t, "codex", build(newOwnerTree(t)), t.TempDir())
			if o.Kind != OwnerUnknown || o.Refused == "" {
				t.Fatalf("owner = %+v, want unknown with a reason", o)
			}
		})
	}
}

// The package's name goes into npm's command, so it is a registry name or npm is not asked.
func TestNPMIsAskedForARegistryNameOnly(t *testing.T) {
	for name, want := range map[string]bool{
		"codex": true, "@openai/codex": true, "@google/gemini-cli": true, "opencode-ai": true, "a.b_c~1": true,
		"": false, "-g": false, "--registry=x": false, "@-x/codex": false, "@openai/": false, "@openai/-g": false, "@openai/codex/x": false,
		"Codex": false, ".codex": false, "codex@1": false, "codex@npm:other": false, "file:codex": false, "git+https:codex": false,
		"https://example.test/codex.tgz": false, "../codex": false, "codex codex": false, "codex\n": false,
	} {
		if got := npmPackageName.MatchString(name); got != want {
			t.Errorf("%q is a registry name = %t, want %t", name, got, want)
		}
	}
	tree := newOwnerTree(t)
	tree.file("lib/node_modules/file:codex/package.json", `{"name":"file:codex"}`, 0o644)
	tree.file("lib/node_modules/file:codex/codex.js", ownerScript, 0o755)
	tree.file("bin/npm", ownerScript, 0o755)
	if o := ownerOf(t, "codex", tree.link("lib/node_modules/file:codex/codex.js", "bin/codex"), t.TempDir()); o.Kind != OwnerUnknown {
		t.Fatalf("a package whose name is a location = %+v, want unknown", o)
	}
}

// A package whose program another account can rewrite is not run, though npm itself is safe.
func TestAPackageAnyoneCanRewriteIsRefused(t *testing.T) {
	tree := newOwnerTree(t)
	tree.file("lib/node_modules/codex/package.json", `{"name":"codex"}`, 0o644)
	tree.file("lib/node_modules/codex/codex.js", ownerScript, 0o777)
	tree.file("bin/npm", ownerScript, 0o755)
	if o := ownerOf(t, "codex", tree.link("lib/node_modules/codex/codex.js", "bin/codex"), t.TempDir()); o.Kind != OwnerNPM || !strings.Contains(o.Refused, "not safe to run") {
		t.Fatalf("owner = %+v, want npm, refused", o)
	}
}

func TestHomebrewOwnsItsKegsAndCasks(t *testing.T) {
	tree := newOwnerTree(t)
	brew := tree.file("bin/brew", ownerScript, 0o755)
	// A formula that carries an npm package in its libexec is Homebrew's.
	tree.file("Cellar/gemini-cli/1.2.3/INSTALL_RECEIPT.json", `{}`, 0o644)
	tree.file("Cellar/gemini-cli/1.2.3/libexec/lib/node_modules/@google/gemini-cli/package.json", `{"name":"@google/gemini-cli"}`, 0o644)
	tree.file("Cellar/gemini-cli/1.2.3/libexec/lib/node_modules/@google/gemini-cli/index.js", ownerScript, 0o755)
	tree.link("Cellar/gemini-cli/1.2.3/libexec/lib/node_modules/@google/gemini-cli/index.js", "bin/gemini")
	o := ownerOf(t, "gemini-cli", filepath.Join(tree.root, "bin/gemini"), t.TempDir())
	if o.Kind != OwnerHomebrew || o.Package != "gemini-cli" || o.Pinned || !slices.Equal(o.Command, []string{brew, "upgrade", "--formula", "gemini-cli"}) {
		t.Fatalf("formula = %+v", o)
	}
	tree.file("var/homebrew/pinned/gemini-cli", "", 0o644)
	if o := ownerOf(t, "gemini-cli", filepath.Join(tree.root, "bin/gemini"), t.TempDir()); !o.Pinned {
		t.Fatalf("a pinned formula = %+v", o)
	}

	tree.file("Caskroom/codex/0.170.0/codex", ownerScript, 0o755)
	program := tree.link("Caskroom/codex/0.170.0/codex", "bin/codex")
	if o := ownerOf(t, "codex", program, t.TempDir()); o.Kind != OwnerUnknown {
		t.Fatalf("a cask directory without its metadata = %+v", o)
	}
	tree.file("Caskroom/codex/.metadata/0.170.0/receipt", "", 0o644)
	if o := ownerOf(t, "codex", program, t.TempDir()); o.Kind != OwnerHomebrew || !slices.Equal(o.Command, []string{brew, "upgrade", "--cask", "codex"}) {
		t.Fatalf("cask = %+v", o)
	}
}

func TestAPackageInANodeKegIsNPMs(t *testing.T) {
	tree := newOwnerTree(t)
	tree.file("bin/brew", ownerScript, 0o755)
	keg := "Cellar/node/24.1.0/"
	tree.file(keg+"INSTALL_RECEIPT.json", `{}`, 0o644)
	tree.file(keg+"bin/npm", ownerScript, 0o755)
	tree.file(keg+"lib/node_modules/codex/package.json", `{"name":"codex"}`, 0o644)
	tree.file(keg+"lib/node_modules/codex/codex.js", ownerScript, 0o755)
	program := tree.link(keg+"lib/node_modules/codex/codex.js", keg+"bin/codex")
	if o := ownerOf(t, "codex", program, t.TempDir()); o.Kind != OwnerNPM || o.Package != "codex" {
		t.Fatalf("owner = %+v, want npm", o)
	}
}

func TestTheVendorOwnsItsInstallDirectoryInTheEngineHome(t *testing.T) {
	tree := newOwnerTree(t)
	tree.file(".local/share/claude/versions/2.1.300", ownerScript, 0o755)
	program := tree.link(".local/share/claude/versions/2.1.300", ".local/bin/claude")
	o := ownerOf(t, "claude", program, tree.root)
	if o.Kind != OwnerVendor || o.Refused != "" || o.Home != tree.root || o.EmptyConfigHome != "CLAUDE_CONFIG_DIR" || !slices.Equal(o.Command, []string{program, "update"}) {
		t.Fatalf("owner = %+v", o)
	}
	if o := ownerOf(t, "claude", program, t.TempDir()); o.Kind != OwnerVendor || !strings.Contains(o.Refused, "another account's home") {
		t.Fatalf("another account's installation = %+v", o)
	}
}

func TestAnOwnerThisProcessCannotRunIsRefusedWithItsCommand(t *testing.T) {
	tree := newOwnerTree(t)
	tree.file(".local/share/claude/versions/2.1.300", ownerScript, 0o777)
	program := tree.link(".local/share/claude/versions/2.1.300", ".local/bin/claude")
	if o := ownerOf(t, "claude", program, tree.root); o.Refused == "" || len(o.Command) == 0 {
		t.Fatalf("a program anyone can rewrite = %+v", o)
	}
	if os.Geteuid() == 0 {
		return // root writes everywhere
	}
	tree.file(".local/share/claude/versions/2.1.300", ownerScript, 0o755)
	bin := filepath.Join(tree.root, ".local/bin")
	if err := os.Chmod(bin, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bin, 0o755) })
	if o := ownerOf(t, "claude", program, tree.root); !strings.Contains(o.Refused, "cannot write") {
		t.Fatalf("a directory the server cannot write = %+v", o)
	}
}

// A tool the system's package manager put in /usr/bin, or a copied file, has no provable owner.
func TestACopiedExecutableHasNoProvenOwner(t *testing.T) {
	tree := newOwnerTree(t)
	program := tree.file("bin/claude", ownerScript, 0o755)
	o := ownerOf(t, "claude", program, tree.root)
	if o.Kind != OwnerUnknown || o.Refused == "" || !slices.Equal(o.Command, []string{program, "update"}) {
		t.Fatalf("owner = %+v", o)
	}
}

func TestOlivaresOwnsOnlyAReleaseWithAVerifiedReceipt(t *testing.T) {
	f := newFixture(t)
	f.publish(fxVersion)
	r, _, err := f.install(fxVersion)
	if err != nil {
		t.Fatal(err)
	}
	exe := r.Destination.Executable
	o, err := f.engine.OwnerOf(t.Context(), f.root, "claude", exe, t.TempDir())
	if err != nil || o.Kind != OwnerOlivares || o.Version != fxVersion || len(o.Command) != 0 || o.Refused != "" {
		t.Fatalf("managed release = %+v, %v", o, err)
	}
	stray := filepath.Join(f.root, "claude", "stray")
	if err := os.WriteFile(stray, []byte(ownerScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if o, err := f.engine.OwnerOf(t.Context(), f.root, "claude", stray, t.TempDir()); err != nil || o.Kind != OwnerUnknown || o.Refused == "" {
		t.Fatalf("a file without a receipt = %+v, %v", o, err)
	}
}
