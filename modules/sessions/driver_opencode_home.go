// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// OpenCode 1 (read in 1.19.6) installs its own plugin SDK,
// @opencode-ai/plugin, into each configuration folder it reads (OPENCODE_CONFIG_DIR and
// <XDG_CONFIG_HOME>/opencode) whenever node_modules is absent there or a dependency of
// package.json, or @opencode-ai/plugin itself, is not in package-lock.json's root
// dependencies (its Npm.install; workspace_project_config.go mirrors the same decision
// for a project's .opencode). In a fresh profile that is a full npm reify inside the
// tool: 124 MB from the registry, about 2 GiB resident and its one event loop busy for
// one to two minutes. An approval answered in that window is lost and the turn never
// continues. These three entries are the state that decision reads as installed.
// OpenCode 2 (2.4.5, driverfacts SupportedNewest) installs nothing there, and the
// entries change nothing for it: the folder is prepared for whichever release runs.
const (
	openCodeConfigPackage = "{}\n"
	openCodeConfigLock    = `{"lockfileVersion":3,"packages":{"":{"dependencies":{"@opencode-ai/plugin":"*"}}}}` + "\n"
)

// openCodeConfigEntries are the entries whose presence means a person, or OpenCode,
// has already used the folder: it is then left exactly as it is.
var openCodeConfigEntries = []string{"package.json", "package-lock.json", "node_modules", "plugins"}

// openCodeDirOwned reports whether a directory belongs to the engine's user (a test seam).
var openCodeDirOwned = dirOwnedByEngineUser

// The refusals of a configuration folder, each for one check; nothing is written into a
// folder that fails one.
var (
	errOpenCodeConfigLink    = errors.New("it is a symbolic link")
	errOpenCodeConfigNotDir  = errors.New("it is not a directory")
	errOpenCodeConfigForeign = errors.New("another user owns it")
	errOpenCodeConfigMoved   = errors.New("it was replaced while it was being prepared")
)

// prepareOpenCodeConfigHomes gives each configuration folder OpenCode reads for this
// profile, when it is fresh, the entries its dependency check reads as installed, before
// the tool starts. A folder with any of package.json, package-lock.json, node_modules or
// plugins is not touched, so a person's own plugins and dependencies install as OpenCode
// always installs them. The error names the folder and the exact cause, for the server's
// log; openCodeHomeRefusal is what the person is told.
func prepareOpenCodeConfigHomes(home *ProviderHomeSnapshot) error {
	if home == nil || home.ConfigHome == "" {
		return nil
	}
	if err := prepareOpenCodeConfigFolder(home.ConfigHome); err != nil {
		return fmt.Errorf("OpenCode configuration folder %s: %w", home.ConfigHome, err)
	}
	if home.UserHome != "" && filepath.Join(home.UserHome, ".config", "opencode") != filepath.Clean(home.ConfigHome) {
		if err := prepareOpenCodeUserConfig(home.UserHome); err != nil {
			return fmt.Errorf("OpenCode configuration folder %s: %w", filepath.Join(home.UserHome, ".config", "opencode"), err)
		}
	}
	return nil
}

// openCodeHomeRefusal is the refusal of a session whose configuration folder could not be
// prepared (prepareOpenCodeConfigHomes): it says which check refused it, and for any other
// failure that the cause is in the server's log.
func openCodeHomeRefusal(err error) *runErr {
	const folder = "the OpenCode configuration folder of this profile's home "
	switch {
	case errors.Is(err, errOpenCodeConfigLink):
		return conflictErr(folder + "is a link, not a folder, so the session did not start")
	case errors.Is(err, errOpenCodeConfigNotDir):
		return conflictErr(folder + "is not a folder, so the session did not start")
	case errors.Is(err, errOpenCodeConfigForeign):
		return conflictErr(folder + "belongs to another user, so the session did not start")
	case errors.Is(err, errOpenCodeConfigMoved):
		return conflictErr(folder + "was replaced while it was being prepared, so the session did not start")
	}
	return conflictErr(folder + "could not be prepared, so the session did not start; an administrator finds the cause in the server's log")
}

// prepareOpenCodeConfigFolder prepares the profile's configuration home, which exists
// when the profile does; an absent one is left to the launch's own checks.
func prepareOpenCodeConfigFolder(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := ownFolder(info); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return errOpenCodeConfigMoved
	}
	return stubOpenCodeConfig(root)
}

// prepareOpenCodeUserConfig prepares <user home>/.config/opencode, the folder OpenCode
// reads through XDG_CONFIG_HOME, creating .config and opencode (0700) inside the home
// when they are absent. A link or another user's folder on the way is refused.
func prepareOpenCodeUserConfig(userHome string) error {
	info, err := os.Lstat(userHome)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := ownFolder(info); err != nil {
		return err
	}
	root, err := os.OpenRoot(userHome)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return errOpenCodeConfigMoved
	}
	for _, rel := range []string{".config", filepath.Join(".config", "opencode")} {
		if err := ensureOwnFolder(root, rel); err != nil {
			return err
		}
	}
	sub, err := root.OpenRoot(filepath.Join(".config", "opencode"))
	if err != nil {
		return err
	}
	defer func() { _ = sub.Close() }()
	return stubOpenCodeConfig(sub)
}

// ensureOwnFolder makes rel inside root (0700) or checks the one there is the engine's
// own folder and not a link.
func ensureOwnFolder(root *os.Root, rel string) error {
	err := root.Mkdir(rel, 0o700)
	if err == nil {
		return root.Chmod(rel, 0o700)
	}
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	return ownFolder(info)
}

// ownFolder accepts a directory that is not a link and that this engine's user owns.
func ownFolder(info fs.FileInfo) error {
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		return errOpenCodeConfigLink
	case !info.IsDir():
		return errOpenCodeConfigNotDir
	}
	if owned, known := openCodeDirOwned(info); known && !owned {
		return errOpenCodeConfigForeign
	}
	return nil
}

// stubOpenCodeConfig writes the three entries into a fresh folder. Each is created
// exclusively and without following a link, so a folder that a concurrent launch or the
// tool prepared first is left to it.
func stubOpenCodeConfig(root *os.Root) error {
	for _, name := range openCodeConfigEntries {
		if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return nil // used already, or cannot be told: left exactly as it is
		}
	}
	for _, f := range []struct{ name, body string }{
		{"package-lock.json", openCodeConfigLock},
		{"package.json", openCodeConfigPackage},
	} {
		if err := writeNewFile(root, f.name, f.body); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return nil
			}
			return err
		}
	}
	if err := root.Mkdir("node_modules", 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	return root.Chmod("node_modules", 0o700)
}

// writeNewFile creates name (0600) only if it does not exist, never through a link.
func writeNewFile(root *os.Root, name, body string) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(body); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
