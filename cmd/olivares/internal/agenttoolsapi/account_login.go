// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// AccountLogin answers whether an account's home holds its tool's own login, by looking for
// the file the tool keeps it in: no tool is run and no login is opened, so a list of accounts
// may ask it for every row. It says what is on disk, never that the vendor still accepts it;
// the sign-in status (readStatus) asks the tool. known is false when the files do not tell:
// the engine does not know where the tool keeps its login, or could not look. An account whose
// two directories are empty (a new one, or one signed out) holds none, whatever its tool.
func AccountLogin(driver, home, configDir string) (present, known bool) {
	if driver == "gemini-cli" {
		st, err := geminiSignInStatus(SignInStatus{}, configDir)
		return st.SignedIn, err == nil
	}
	facts, ok := driverfacts.Lookup(driver)
	if !ok {
		return false, false
	}
	if emptyDir(home, configDir) && emptyDir(configDir, "") {
		return false, true
	}
	file := credentialFile(driver, home, []string{facts.ConfigHomeEnv + "=" + configDir})
	switch driver {
	case "kimi-code":
		return kimiLogin(configDir)
	case "grok":
		file = filepath.Join(configDir, "auth.json")
	}
	if present, known = fileIn(file, configDir, home); !known || present {
		return present, known
	}
	switch {
	case driver == "antigravity":
		return antigravityCloudLogin(configDir, home)
	case driver == "claude" && runtime.GOOS == "darwin":
		return false, false // Claude Code keeps its login in the macOS keychain.
	}
	return false, true
}

// kimiLogin is AccountLogin for Kimi Code: as its sign-in status, a token file of any name under
// credentials/. A credentials directory that is a link out of configDir is not followed.
func kimiLogin(configDir string) (present, known bool) {
	root, err := os.OpenRoot(configDir)
	if err != nil {
		return false, errors.Is(err, fs.ErrNotExist)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), "credentials")
	if err != nil {
		return false, errors.Is(err, fs.ErrNotExist)
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Size() > 0 {
			return true, true
		}
	}
	return false, true
}

// antigravityCloudLogin is AccountLogin for an Antigravity with no token file: its login may be
// a cloud project that its settings name, with the Google Cloud credentials of the account's own
// home. As every login here they are looked for and not opened, so a file Google would refuse
// counts; the sign-in and its status read them (readGoogleCredentials).
func antigravityCloudLogin(configDir, home string) (present, known bool) {
	root, err := os.OpenRoot(configDir)
	if err != nil {
		return false, errors.Is(err, fs.ErrNotExist)
	}
	defer root.Close()
	settings, err := readAntigravitySettings(root)
	if err != nil || !settings.cloudProject() {
		return false, err == nil
	}
	inConfig := filepath.Join(configDir, filepath.FromSlash(driverfacts.AntigravityGoogleCredentialsFile))
	if present, known = fileIn(inConfig, configDir); present || !known {
		return present, known
	}
	return fileIn(filepath.Join(home, gcloudCredentialsFile), home)
}

// fileIn looks for file under the first of dirs that holds its path. The person's own tool
// writes there, so a link that leads out of the directory is never followed.
func fileIn(file string, dirs ...string) (present, known bool) {
	for _, dir := range dirs {
		rel, err := filepath.Rel(dir, file)
		if file == "" || dir == "" || err != nil || !filepath.IsLocal(rel) {
			continue
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return false, errors.Is(err, fs.ErrNotExist)
		}
		defer root.Close()
		info, err := root.Lstat(rel)
		if err != nil {
			return false, errors.Is(err, fs.ErrNotExist)
		}
		return info.Mode().IsRegular() && info.Size() > 0, true
	}
	return false, false
}

// emptyDir reports a directory that is absent or holds nothing but except.
func emptyDir(dir, except string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	for _, entry := range entries {
		if filepath.Join(dir, entry.Name()) != except {
			return false
		}
	}
	return true
}
