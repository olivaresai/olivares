// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// The three entries mirror the dependency check of OpenCode 1 (Npm.install, read in
// 1.19.6). OpenCode 2.4.5 installs nothing into a configuration folder, fresh or holding
// them, and its session answers either way (measured behind a refusing proxy: no file
// written, no registry asked). When the pin moves, measure that again in the new version
// before changing this version here: a changed check makes the entries useless or harmful.
func TestOpenCodeConfigStubIsTiedToThePinnedOpenCode(t *testing.T) {
	facts, ok := driverfacts.Lookup(providerDriverOpenCode)
	if !ok || facts.SupportedNewest != "2.4.5" {
		t.Fatalf("OpenCode is pinned to %q: re-read its Npm.install before keeping driver_opencode_home.go", facts.SupportedNewest)
	}
}

// openCodeTestHome is a managed profile home: HOME, with the configuration home
// OPENCODE_CONFIG_DIR names inside it, apart from <HOME>/.config/opencode.
func openCodeTestHome(t *testing.T) *ProviderHomeSnapshot {
	t.Helper()
	user := t.TempDir()
	config := filepath.Join(user, ".opencode-profile")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	return &ProviderHomeSnapshot{Driver: providerDriverOpenCode, ConfigHome: config, UserHome: user}
}

func assertOpenCodeStub(t *testing.T, dir string) {
	t.Helper()
	for name, want := range map[string]string{"package.json": "{}\n",
		"package-lock.json": `{"lockfileVersion":3,"packages":{"":{"dependencies":{"@opencode-ai/plugin":"*"}}}}` + "\n"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s/%s: %v %v", dir, name, info, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, name)); string(got) != want {
			t.Fatalf("%s/%s = %q, want %q", dir, name, got, want)
		}
	}
	info, err := os.Lstat(filepath.Join(dir, "node_modules"))
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("%s/node_modules: %v %v", dir, info, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "node_modules")); len(entries) != 0 {
		t.Fatalf("node_modules is not empty: %v", entries)
	}
}

// A fresh profile gets, in both folders OpenCode reads, the entries its dependency check
// reads as installed; <HOME>/.config/opencode is made (0700) when absent.
func TestOpenCodeFreshConfigFoldersGetTheInstalledState(t *testing.T) {
	home := openCodeTestHome(t)
	if err := prepareOpenCodeConfigHomes(home); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(home.UserHome, ".config", "opencode")
	assertOpenCodeStub(t, home.ConfigHome)
	assertOpenCodeStub(t, user)
	for _, dir := range []string{filepath.Join(home.UserHome, ".config"), user} {
		if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", dir, info, err)
		}
	}
	// Preparing again changes nothing: the folders are used now.
	before := openCodeFolderSnapshot(t, home.UserHome)
	if err := prepareOpenCodeConfigHomes(home); err != nil {
		t.Fatal(err)
	}
	if after := openCodeFolderSnapshot(t, home.UserHome); !openCodeSnapshotsEqual(before, after) {
		t.Fatalf("a second preparation changed the home:\n%v\n%v", before, after)
	}
	// The standard OpenCode home: the configuration home is <HOME>/.config/opencode itself.
	same := &ProviderHomeSnapshot{Driver: providerDriverOpenCode, UserHome: t.TempDir()}
	same.ConfigHome = filepath.Join(same.UserHome, ".config", "opencode")
	if err := os.MkdirAll(same.ConfigHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenCodeConfigHomes(same); err != nil {
		t.Fatal(err)
	}
	assertOpenCodeStub(t, same.ConfigHome)
}

// A folder a person, or OpenCode, has used is left byte for byte as it is, whichever of
// the four entries is there, so their plugins and dependencies install as OpenCode does.
func TestOpenCodeUsedConfigFolderIsLeftAlone(t *testing.T) {
	for _, entry := range []string{"package.json", "package-lock.json", "node_modules", "plugins"} {
		t.Run(entry, func(t *testing.T) {
			home := openCodeTestHome(t)
			for _, dir := range []string{home.ConfigHome, filepath.Join(home.UserHome, ".config", "opencode")} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				var err error
				if entry == "node_modules" || entry == "plugins" {
					err = os.Mkdir(filepath.Join(dir, entry), 0o755)
					if err == nil && entry == "plugins" {
						err = os.WriteFile(filepath.Join(dir, entry, "mine.ts"), []byte("export const mine = 1\n"), 0o644)
					}
				} else {
					err = os.WriteFile(filepath.Join(dir, entry), []byte(`{"dependencies":{"left-pad":"1.3.0"}}`), 0o644)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			before := openCodeFolderSnapshot(t, home.UserHome)
			if err := prepareOpenCodeConfigHomes(home); err != nil {
				t.Fatal(err)
			}
			if after := openCodeFolderSnapshot(t, home.UserHome); !openCodeSnapshotsEqual(before, after) {
				t.Fatalf("a used folder changed:\n%v\n%v", before, after)
			}
		})
	}
}

// A configuration folder that is a link, not a folder, or another user's is refused, the
// refusal says which, and nothing is written through it.
func TestOpenCodeConfigFolderLinkOrForeignIsRefused(t *testing.T) {
	refused := func(t *testing.T, err, cause error, says string) {
		t.Helper()
		if !errors.Is(err, cause) {
			t.Fatalf("refused with %v, want the cause %v", err, cause)
		}
		re := openCodeHomeRefusal(err)
		if re.status != 409 || !strings.Contains(re.msg, says) {
			t.Fatalf("the refusal is %d %q, want 409 saying %q", re.status, re.msg, says)
		}
	}
	t.Run("linked user config", func(t *testing.T) {
		home := openCodeTestHome(t)
		target := t.TempDir()
		if err := os.Mkdir(filepath.Join(home.UserHome, ".config"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(home.UserHome, ".config", "opencode")); err != nil {
			t.Fatal(err)
		}
		refused(t, prepareOpenCodeConfigHomes(home), errOpenCodeConfigLink, "is a link")
		if entries, _ := os.ReadDir(target); len(entries) != 0 {
			t.Fatalf("written through the link: %v", entries)
		}
	})
	t.Run("linked config home", func(t *testing.T) {
		home := openCodeTestHome(t)
		target := t.TempDir()
		link := filepath.Join(home.UserHome, "linked")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		home.ConfigHome = link
		refused(t, prepareOpenCodeConfigHomes(home), errOpenCodeConfigLink, "is a link")
		if entries, _ := os.ReadDir(target); len(entries) != 0 {
			t.Fatalf("written through the link: %v", entries)
		}
	})
	t.Run("not a folder", func(t *testing.T) {
		home := openCodeTestHome(t)
		file := filepath.Join(home.UserHome, "plain")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		home.ConfigHome = file
		refused(t, prepareOpenCodeConfigHomes(home), errOpenCodeConfigNotDir, "is not a folder")
	})
	t.Run("foreign", func(t *testing.T) {
		home := openCodeTestHome(t)
		owned := openCodeDirOwned
		openCodeDirOwned = func(fs.FileInfo) (bool, bool) { return false, true }
		t.Cleanup(func() { openCodeDirOwned = owned })
		refused(t, prepareOpenCodeConfigHomes(home), errOpenCodeConfigForeign, "belongs to another user")
		if entries, _ := os.ReadDir(home.ConfigHome); len(entries) != 0 {
			t.Fatalf("written into another user's folder: %v", entries)
		}
	})
}

// A folder the engine may not write in (as SELinux refused it on an enforcing host, where
// the folder had a type the engine creates no file in) refuses the session with a message
// for a person, and the error the server logs names the folder and the system's own cause.
func TestOpenCodeConfigFolderTheEngineCannotWriteNamesItsCause(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in a read-only folder; the refusal cannot be made here")
	}
	home := openCodeTestHome(t)
	if err := os.Chmod(home.ConfigHome, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home.ConfigHome, 0o700) })
	err := prepareOpenCodeConfigHomes(home)
	if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), home.ConfigHome) ||
		!strings.Contains(err.Error(), "package-lock.json") {
		t.Fatalf("the logged cause is %v, want the folder %s, the file and permission denied", err, home.ConfigHome)
	}
	re := openCodeHomeRefusal(err)
	if re.status != 409 || !strings.Contains(re.msg, "could not be prepared") || !strings.Contains(re.msg, "server's log") ||
		strings.Contains(re.msg, home.ConfigHome) {
		t.Fatalf("the refusal is %d %q", re.status, re.msg)
	}
}

// openCodeFolderSnapshot is every path under root with its mode and contents.
func openCodeFolderSnapshot(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := path + " " + info.Mode().String()
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			line += " " + string(b)
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func openCodeSnapshotsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
