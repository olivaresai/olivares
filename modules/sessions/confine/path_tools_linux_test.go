// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// toolHome is a home with tools in ~/.local/bin and ~/.cargo/bin, the engine's user's home for
// the test (pathToolHomes).
func toolHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("RUSTUP_HOME", "")
	saved := pathToolHomes
	pathToolHomes = func() []string { return []string{home} }
	t.Cleanup(func() { pathToolHomes = saved })
	for rel, body := range map[string]string{
		".local/bin/uvlike":                     "#!/bin/sh\n",
		".local/tool-in-local":                  "#!/bin/sh\n",
		".local/share/keyrings/login.keyring":   "KEYRING\n",
		".cargo/bin/rustup":                     "#!/bin/sh\n",
		".cargo/credentials.toml":               "token\n",
		".rustup/settings.toml":                 "default_toolchain = \"stable\"\n",
		".rustup/toolchains/stable/bin/cargo":   "#!/bin/sh\n",
		".ssh/bin/ssh-tool":                     "#!/bin/sh\n",
		"projects/app/bin/app":                  "#!/bin/sh\n",
		".nvm/versions/node/v24/bin/node":       "#!/bin/sh\n",
		".nvm/versions/node/v24/lib/README.txt": "node\n",
	} {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(home, ".cargo/bin/rustup"), filepath.Join(home, ".cargo/bin/cargo")); err != nil {
		t.Fatal(err)
	}
	// A program in ~/.local/bin that is a link to ~/.local itself: its folder holds the keyrings.
	if err := os.Symlink(filepath.Join(home, ".local/tool-in-local"), filepath.Join(home, ".local/bin/linked")); err != nil {
		t.Fatal(err)
	}
	return home
}

func grantedPaths(tools PathTools) []string {
	paths := tools.ReadOnly()
	for _, f := range tools.Files {
		paths = append(paths, f.Path)
	}
	return paths
}

func noEnv(string) string { return "" }

// The folders a PATH names are granted as they are, with the toolchain rustup's proxies run;
// the parent of a bin folder that holds a secret (~/.local with the keyrings, ~/.cargo with
// Cargo's token) is never granted, and naming one for a tool in it says why.
func TestPathToolsGrantTheToolFoldersAndNeverTheParentThatHoldsASecret(t *testing.T) {
	home := toolHome(t)
	path := strings.Join([]string{filepath.Join(home, ".local/bin"), filepath.Join(home, ".cargo/bin"), filepath.Join(home, ".nvm/versions/node/v24/bin"), "/usr/bin"}, ":")
	tools := PathToolsFor(path, noEnv, Policy{ReadWrite: []string{t.TempDir()}}, nil)
	granted := grantedPaths(tools)
	for _, want := range []string{
		filepath.Join(home, ".local/bin"), filepath.Join(home, ".cargo/bin"), filepath.Join(home, ".nvm/versions/node/v24/bin"),
		filepath.Join(home, ".rustup/toolchains/stable"), filepath.Join(home, ".rustup/settings.toml"),
	} {
		if !slices.Contains(granted, want) {
			t.Errorf("%s is not granted; granted %q", want, granted)
		}
	}
	for _, never := range []string{home, filepath.Join(home, ".local"), filepath.Join(home, ".cargo"), filepath.Join(home, ".rustup"), "/usr/bin"} {
		if slices.Contains(granted, never) {
			t.Errorf("%s is granted; granted %q", never, granted)
		}
	}
	if tools.RustupHome != filepath.Join(home, ".rustup") {
		t.Errorf("RustupHome = %q, want %s", tools.RustupHome, filepath.Join(home, ".rustup"))
	}
	want := filepath.Join(home, ".local") + " (for " + filepath.Join(home, ".local/bin/linked") + ") holds " + filepath.Join(home, ".local/share/keyrings")
	if !slices.ContainsFunc(tools.Refused, func(line string) bool { return strings.HasPrefix(line, want) }) {
		t.Errorf("the refusal of ~/.local is not named: want %q in %q", want, tools.Refused)
	}
}

// The root, the home, a folder above it, a secret folder of the home and a protected path of
// the engine are refused when the PATH names them, each named with why; nothing of them is
// granted, and a folder the launch already grants adds and refuses nothing.
func TestPathToolsRefuseTheRootTheHomeItsAncestorsAndSecretPaths(t *testing.T) {
	home := toolHome(t)
	protected := filepath.Join(home, "projects")
	granted := t.TempDir()
	if err := os.MkdirAll(filepath.Join(granted, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"/":                                     "is the root folder",
		home:                                    "is the home folder",
		filepath.Dir(home):                      "holds the home folder " + home,
		filepath.Join(home, ".ssh/bin"):         "is in " + filepath.Join(home, ".ssh") + ", which holds logins or keys",
		filepath.Join(home, "projects/app/bin"): "is or holds the engine's protected path " + protected,
	}
	var path []string
	for dir := range cases {
		path = append(path, dir)
	}
	path = append(path, filepath.Join(granted, "bin"), "relative/bin", "")
	tools := PathToolsFor(strings.Join(path, ":"), noEnv, Policy{ReadWrite: []string{granted}, Protect: []string{protected}}, nil)
	if len(tools.Dirs) != 0 || len(tools.Files) != 0 {
		t.Errorf("granted %q, want nothing", grantedPaths(tools))
	}
	for dir, why := range cases {
		want := dir + " (for " + dir + ") " + why
		if !slices.Contains(tools.Refused, want) {
			t.Errorf("refusal %q not named in %q", want, tools.Refused)
		}
	}
	if len(tools.Refused) != len(cases) {
		t.Errorf("refused %q, want only the %d folders above", tools.Refused, len(cases))
	}
	if !strings.Contains(tools.Reason(), home+" (for "+home+") is the home folder") {
		t.Errorf("Reason() = %q", tools.Reason())
	}
}

// A link on the PATH is judged where it leads: a PATH folder that is a link to the home is the
// home, and a link to a toolchain is granted at the toolchain's real place.
func TestPathToolsJudgeAFolderWhereItReallyIs(t *testing.T) {
	home := toolHome(t)
	elsewhere := t.TempDir()
	toHome, toNode := filepath.Join(elsewhere, "home-bin"), filepath.Join(elsewhere, "current")
	if err := os.Symlink(home, toHome); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".nvm/versions/node/v24"), toNode); err != nil {
		t.Fatal(err)
	}
	tools := PathToolsFor(toHome+":"+filepath.Join(toNode, "bin"), noEnv, Policy{ReadWrite: []string{t.TempDir()}}, nil)
	if got := grantedPaths(tools); !slices.Equal(got, []string{filepath.Join(home, ".nvm/versions/node/v24/bin")}) {
		t.Errorf("granted %q, want only the real folder of nvm's current Node", got)
	}
	if want := home + " (for " + toHome + ") is the home folder"; !slices.Contains(tools.Refused, want) {
		t.Errorf("refusal %q not named in %q", want, tools.Refused)
	}
}

// A home reached through a link (/home a link to /var/home, as on Fedora Atomic and CoreOS, or a
// home an administrator moved and linked) is judged where it really is, as are its secret paths
// and a secret folder that is itself a link (a dotfiles manager's ~/.config): a tool in
// ~/.local/bin that is a link to a script kept in the home, a PATH folder naming the real home,
// its ~/.ssh or the linked ~/.config's folder are refused and named, and ~/.ssh/id_ed25519 stays
// unreadable.
func TestPathToolsRefuseAHomeReachedThroughALinkAndItsSecrets(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realHome := filepath.Join(root, "var/home/u")
	for rel, body := range map[string]string{
		".ssh/id_ed25519":         "PRIVATE KEY\n",
		"x.sh":                    "#!/bin/sh\n",
		"dotfiles/config/bin/cfg": "#!/bin/sh\n",
	} {
		p := filepath.Join(realHome, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(realHome, ".local/bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		filepath.Join(root, "home"):             "var/home",
		filepath.Join(realHome, ".local/bin/x"): filepath.Join(realHome, "x.sh"),
		filepath.Join(realHome, ".config"):      "dotfiles/config",
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	home := filepath.Join(root, "home/u")
	t.Setenv("RUSTUP_HOME", "")
	saved := pathToolHomes
	pathToolHomes = func() []string { return []string{home} }
	t.Cleanup(func() { pathToolHomes = saved })

	ssh, config := filepath.Join(realHome, ".ssh"), filepath.Join(realHome, "dotfiles/config")
	path := strings.Join([]string{filepath.Join(home, ".local/bin"), realHome, ssh, filepath.Join(realHome, ".config/bin")}, ":")
	tools := PathToolsFor(path, noEnv, Policy{ReadWrite: []string{t.TempDir()}}, nil)
	granted := grantedPaths(tools)
	if !slices.Equal(granted, []string{filepath.Join(realHome, ".local/bin")}) {
		t.Errorf("granted %q, want only %s", granted, filepath.Join(realHome, ".local/bin"))
	}
	for _, g := range granted {
		if contains(g, filepath.Join(ssh, "id_ed25519")) || contains(g, config) || contains(config, g) {
			t.Errorf("%s is granted: ~/.ssh/id_ed25519 or the linked ~/.config becomes readable", g)
		}
	}
	for _, want := range []string{
		realHome + " (for " + filepath.Join(realHome, ".local/bin/x") + ") is the home folder",
		realHome + " (for " + realHome + ") is the home folder",
		ssh + " (for " + ssh + ") is in " + ssh + ", which holds logins or keys",
		filepath.Join(config, "bin") + " (for " + filepath.Join(realHome, ".config/bin") + ") is in " + config + ", which holds logins or keys",
	} {
		if !slices.Contains(tools.Refused, want) {
			t.Errorf("refusal %q not named in %q", want, tools.Refused)
		}
	}
}

func TestPathToolsRefuseRestrictedRoots(t *testing.T) {
	home := toolHome(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	restricted := filepath.Join(root, "restricted-parent", "persons-root")
	restrictedChild := filepath.Join(restricted, "tenant-a", "user-1", "bin")
	restrictedRustup := filepath.Join(restricted, "rustup")
	legitBin := filepath.Join(root, "legit-tools", "bin")
	for _, dir := range []string{
		restrictedChild,
		filepath.Join(restrictedRustup, "toolchains", "stable"),
		legitBin,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(restrictedRustup, "settings.toml"), []byte("default_toolchain = \"stable\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legitBin, "tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	symToRestricted := filepath.Join(root, "sym-to-restricted")
	if err := os.Symlink(restrictedChild, symToRestricted); err != nil {
		t.Fatal(err)
	}
	path := strings.Join([]string{
		restricted,
		restrictedChild,
		filepath.Dir(restricted),
		symToRestricted,
		filepath.Join(home, ".cargo/bin"),
		legitBin,
	}, ":")
	rustupEnv := func(name string) string {
		if name == "RUSTUP_HOME" {
			return restrictedRustup
		}
		return ""
	}
	tools := PathToolsFor(path, rustupEnv, Policy{ReadWrite: []string{t.TempDir()}}, nil, restricted)
	granted := grantedPaths(tools)
	for _, g := range granted {
		if contains(restricted, g) || contains(g, restricted) {
			t.Errorf("restricted path %s leaked into PathTools grants: %s", restricted, g)
		}
	}
	if tools.RustupHome != "" {
		t.Errorf("RustupHome = %q, want empty when RUSTUP_HOME lies in a restricted root", tools.RustupHome)
	}
	if !slices.Contains(granted, legitBin) {
		t.Errorf("legitimate toolchain dir %s was not granted: %v", legitBin, granted)
	}
	for _, line := range tools.Refused {
		if strings.Contains(line, restricted) && !strings.HasPrefix(line, restricted) && !strings.Contains(line, "(for "+restricted) {
			t.Errorf("refusal text disclosed restricted root path: %q", line)
		}
	}
}
