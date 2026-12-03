// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/envconfig"
)

// Host paths of a packaged system installation (deb/rpm systemd or OpenRC, and
// macOS launchd). Variables so tests can stand up a complete packaged host
// without reading or writing system directories.
var (
	packageEnvFilePath      = defaultPackageEnvFilePath()
	packageDataDirPath      = defaultPackageDataDirPath()
	packageServiceUnitPaths = defaultPackageServiceUnitPaths()
)

func defaultPackageEnvFilePath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Preferences/dev.olivares.olivares.env"
	}
	return "/etc/olivares/olivares.env"
}

func defaultPackageDataDirPath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/Olivares"
	}
	return "/var/lib/olivares"
}

func defaultPackageServiceUnitPaths() []string {
	if runtime.GOOS == "darwin" {
		return []string{"/Library/LaunchDaemons/dev.olivares.olivares.plist"}
	}
	return []string{
		"/usr/lib/systemd/system/olivares.service",
		"/lib/systemd/system/olivares.service",
		"/etc/systemd/system/olivares.service",
		"/etc/init.d/olivares",
	}
}

// hostHasPackageInstall reports whether a packaged or system-service Olivares
// installation exists on this host. Read-only missing-data errors check this so
// they never suggest `olivares quickstart` on a host that already runs a
// packaged server.
func hostHasPackageInstall() bool {
	if packageEnvFilePath != "" {
		if _, err := os.Lstat(packageEnvFilePath); err == nil || errors.Is(err, fs.ErrPermission) {
			return true
		}
	}
	if packageDataDirPath != "" && dirExistsAt(packageDataDirPath) {
		return true
	}
	for _, unit := range packageServiceUnitPaths {
		if unit == "" {
			continue
		}
		if _, err := os.Lstat(unit); err == nil {
			return true
		}
	}
	return false
}

// packagedDataDirHint returns the data directory a packaged installation on
// this host uses, for actionable diagnostics.
func packagedDataDirHint() string {
	if dir, ok := packageConfiguredDataDir(); ok {
		return dir
	}
	if packageDataDirPath != "" {
		return packageDataDirPath
	}
	return defaultPackageDataDirPath()
}

// readTrustedPackageEnvFile parses OLIVARES_* assignments from a packaged
// EnvironmentFile after checking that it is a regular non-symlink file owned
// by root (or the current user) and not writable by group or others.
func readTrustedPackageEnvFile(path string) (map[string]string, bool) {
	if path == "" {
		return nil, false
	}
	linfo, err := os.Lstat(path)
	if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.Open(path) //nolint:gosec // packaged system config path validated for ownership and mode below
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !os.SameFile(linfo, info) || !info.Mode().IsRegular() {
		return nil, false
	}
	if uid, known := infoOwner(info); known && uid != 0 && uid != os.Geteuid() {
		return nil, false
	}
	if info.Mode().Perm()&0o022 != 0 {
		return nil, false
	}
	values := map[string]string{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, val, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		key = strings.TrimSpace(key)
		if !ok || !strings.HasPrefix(key, "OLIVARES_") {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		}
		values[key] = val
	}
	if scanner.Err() != nil {
		return nil, false
	}
	return values, true
}

func extractDataDirFromExtraArgs(extra string) string {
	fields := strings.Fields(extra)
	var found string
	for i := 0; i < len(fields); i++ {
		arg := fields[i]
		var val string
		switch {
		case strings.HasPrefix(arg, "--data-dir="):
			val = strings.TrimPrefix(arg, "--data-dir=")
		case arg == "--data-dir" && i+1 < len(fields):
			i++
			val = fields[i]
		default:
			continue
		}
		val = strings.Trim(val, `"'`)
		if filepath.IsAbs(val) {
			found = val
		}
	}
	return found
}

// packageConfiguredDataDir returns the absolute data directory declared in the
// host's trusted package environment file, if any.
func packageConfiguredDataDir() (string, bool) {
	values, ok := readTrustedPackageEnvFile(packageEnvFilePath)
	if !ok {
		return "", false
	}
	if d := strings.TrimSpace(values["OLIVARES_DATA_DIR"]); d != "" && filepath.IsAbs(d) {
		return d, true
	}
	if d := extractDataDirFromExtraArgs(values["OLIVARES_EXTRA_ARGS"]); d != "" {
		return d, true
	}
	return "", false
}

// dirPermissionDenied reports whether dir exists on disk but cannot be read or
// traversed by the current process (for example, /var/lib/olivares mode 0750
// owned by olivares:olivares when invoked by an unprivileged account).
func dirPermissionDenied(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil {
		return errors.Is(err, fs.ErrPermission)
	}
	if !info.IsDir() {
		return false
	}
	if _, serr := os.Stat(filepath.Join(dir, coreStoreFile)); errors.Is(serr, fs.ErrPermission) {
		return true
	}
	f, oerr := os.Open(dir) //nolint:gosec // probing accessibility of the host's packaged data dir
	if oerr != nil {
		return errors.Is(oerr, fs.ErrPermission)
	}
	_ = f.Close()
	return false
}

func errPackageDataDirPermission(dir string) error {
	return exitcode.New(exitcode.Auth, fmt.Errorf(
		"cannot read the packaged installation at %s: permission denied — run as the service user "+
			"(for example: sudo -u olivares olivares ...) or with sudo, or point --data-dir (or "+
			"OLIVARES_DATA_DIR) at a readable installation", absOrSame(dir)))
}

// resolveExistingDataDir resolves the data directory for commands that read or
// operate on an existing installation (such as `audit verify`, `sources ls`,
// `secrets ls`, or `dr` commands).
//
// Precedence:
//  1. Explicit --data-dir flag.
//  2. OLIVARES_DATA_DIR environment variable.
//  3. Existing legacy ./olivares-data installation.
//  4. Existing per-user installation at $XDG_DATA_HOME/olivares or $HOME/.local/share/olivares.
//  5. Installed package data directory (/etc/olivares/olivares.env OLIVARES_DATA_DIR,
//     else /var/lib/olivares when present).
//  6. Per-user homeDataDir() fallback.
func resolveExistingDataDir(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if d := envconfig.Get("OLIVARES_DATA_DIR"); d != "" {
		return d, nil
	}
	if installationExistsAt(legacyDataDirName) {
		return absOrSame(legacyDataDirName), nil
	}
	if homeDir, herr := homeDataDir(); herr == nil && installationExistsAt(homeDir) {
		return homeDir, nil
	}
	if envDir, ok := packageConfiguredDataDir(); ok {
		if dirPermissionDenied(envDir) {
			return "", errPackageDataDirPermission(envDir)
		}
		return envDir, nil
	}
	if packageDataDirPath != "" {
		if installationExistsAt(packageDataDirPath) || fileExistsAt(filepath.Join(packageDataDirPath, "install-manifest.json")) {
			return packageDataDirPath, nil
		}
		if dirPermissionDenied(packageDataDirPath) {
			return "", errPackageDataDirPermission(packageDataDirPath)
		}
	}
	return homeDataDir()
}
