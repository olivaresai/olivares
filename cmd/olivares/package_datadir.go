// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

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
	if packageEnvFileExists() {
		return true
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

// packageEnvFileExists reports whether the package's environment file is on this host, readable by
// this account or not: the deb and rpm packages ship it, the apk and Arch packages create it.
func packageEnvFileExists() bool {
	if packageEnvFilePath == "" {
		return false
	}
	_, err := os.Lstat(packageEnvFilePath)
	return err == nil || errors.Is(err, fs.ErrPermission)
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
		key, val, ok := strings.Cut(stripExportPrefix(line), "=")
		key = strings.TrimSpace(key)
		if !ok || !strings.HasPrefix(key, "OLIVARES_") {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		}
		values[key] = strings.TrimSpace(val)
	}
	if scanner.Err() != nil {
		return nil, false
	}
	return values, true
}

// packagedServiceSetting is what the packaged service's environment file sets key to, when dataDir is
// that service's data directory: a command run with sudo has not the service's environment. "" when the
// file does not set it, or cannot be read or trusted.
func packagedServiceSetting(dataDir, key string) string {
	if strings.TrimSpace(dataDir) == "" || canonicalDataDir(dataDir) != canonicalDataDir(packagedDataDirHint()) {
		return ""
	}
	values, _ := readTrustedPackageEnvFile(packageEnvFilePath)
	return values[key]
}

func stripExportPrefix(s string) string {
	if strings.HasPrefix(s, "export") && len(s) > len("export") && (s[len("export")] == ' ' || s[len("export")] == '\t') {
		return strings.TrimLeft(s[len("export"):], " \t")
	}
	return s
}

func canonicalDataDir(path string) string {
	clean := filepath.Clean(absOrSame(path))
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	return clean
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

// errDataDirPermission is the refusal for a data directory this account cannot read: it
// names the directory and who can read it, the account that owns it (the service account
// of a package installation) or root.
func errDataDirPermission(dir string) error {
	return exitcode.New(exitcode.Auth, fmt.Errorf(
		"cannot read the installation at %s: permission denied — run as the service user "+
			"(for example: sudo -u %s olivares ...) or with sudo, or point --data-dir (or "+
			"OLIVARES_DATA_DIR) at a readable installation", absOrSame(dir), dataDirOwnerName(dir)))
}

// dataDirOwnerName is the account that owns dir when it is another account with a name,
// else the package installation's service account.
func dataDirOwnerName(dir string) string {
	if info, err := os.Stat(dir); err == nil {
		if uid, known := infoOwner(info); known && uid != os.Geteuid() {
			if u, err := user.LookupId(strconv.Itoa(uid)); err == nil && u.Username != "" {
				return u.Username
			}
		}
	}
	return "olivares"
}

// readableDataDir returns the data directory an operator named, or the refusal that says
// who can read it when this account cannot: a raw "permission denied" from the first file
// a command opens names neither.
func readableDataDir(dir string) (string, error) {
	if dirPermissionDenied(dir) {
		return "", errDataDirPermission(dir)
	}
	return dir, nil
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
		return readableDataDir(explicit)
	}
	if d := envconfig.Get("OLIVARES_DATA_DIR"); d != "" {
		return readableDataDir(d)
	}
	if installationExistsAt(legacyDataDirName) {
		return absOrSame(legacyDataDirName), nil
	}
	if homeDir, herr := homeDataDir(); herr == nil && installationExistsAt(homeDir) {
		return homeDir, nil
	}
	if envDir, ok := packageConfiguredDataDir(); ok {
		if dirPermissionDenied(envDir) {
			return "", errDataDirPermission(envDir)
		}
		return envDir, nil
	}
	if packageDataDirPath != "" {
		if installationExistsAt(packageDataDirPath) || fileExistsAt(filepath.Join(packageDataDirPath, "install-manifest.json")) {
			return packageDataDirPath, nil
		}
		if dirPermissionDenied(packageDataDirPath) {
			return "", errDataDirPermission(packageDataDirPath)
		}
	}
	return homeDataDir()
}

// licenseDataDirHelp is the --data-dir default the license commands state in their help.
const licenseDataDirHelp = "default $OLIVARES_DATA_DIR; else, on a host where a package or the Server image runs the " +
	"service, the service's data directory (/etc/olivares/olivares.env, else /var/lib/olivares), unless this account " +
	"runs an engine of its own at ./olivares-data or ~/.local/share/olivares; else an existing ./olivares-data, else " +
	"$XDG_DATA_HOME/olivares or ~/.local/share/olivares"

// packageDirDenied is dirPermissionDenied, a variable so a test run as root can stand in an account
// that may not read the service's directory.
var packageDirDenied = dirPermissionDenied

// serviceDataDir is the data directory of the service a package (or the Server image, which installs
// one) runs on this host: a host with /etc/olivares/olivares.env. It is found as
// resolveExistingDataDir finds it: the one that file names, else /var/lib/olivares when it holds an
// installation. found is false where there is none, an archive install without that file among
// them, so nothing changes there; denied reports that it is there and this account may not read it.
func serviceDataDir() (dir string, found, denied bool) {
	if !packageEnvFileExists() {
		return "", false, false
	}
	if d, ok := packageConfiguredDataDir(); ok {
		return d, true, packageDirDenied(d)
	}
	if packageDataDirPath == "" {
		return "", false, false
	}
	if installationExistsAt(packageDataDirPath) || fileExistsAt(filepath.Join(packageDataDirPath, "install-manifest.json")) {
		return packageDataDirPath, true, false
	}
	if packageDirDenied(packageDataDirPath) {
		return packageDataDirPath, true, true
	}
	return "", false, false
}

// resolveLicenseDataDir resolves the data directory of the commands that read or write what the
// service reads: its license, the license's trust and the connected identity (`license install`,
// `uninstall`, `status`, `trust` and `connect`). SRV-INSTALL-DATADIR: they took defaultDataDir, so
// `sudo olivares license install` on a package install wrote /root/.local/share/olivares, which the
// service never reads, and said the license was installed.
//
// Precedence:
//  1. --data-dir (explicit).
//  2. OLIVARES_DATA_DIR.
//  3. On a host with no service data directory (serviceDataDir): defaultDataDir, as before.
//  4. An engine this account runs, at ./olivares-data or in its per-user directory: kept, as every
//     command that reads an installation keeps it (resolveExistingDataDir); a line on stderr names
//     the service's directory.
//  5. The service's data directory. When this account may not read it the command is refused with
//     itself under sudo, never answered from another directory as if it held no license.
//
// A license an earlier install left in the per-user directory or ./olivares-data is named on
// stderr with the command that installs it for the service: it is neither read nor moved.
// installing is the license `license install` is installing, which needs no such line.
func resolveLicenseDataDir(cmd *cobra.Command, explicit, installing string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		return explicit, nil
	}
	if d := envconfig.Get("OLIVARES_DATA_DIR"); d != "" {
		return d, nil
	}
	svc, found, denied := serviceDataDir()
	if !found {
		return defaultDataDir()
	}
	errOut := io.Discard
	if cmd != nil {
		errOut = cmd.ErrOrStderr()
	}
	own := ""
	if engineInstallationAt(legacyDataDirName) {
		own = absOrSame(legacyDataDirName)
	} else if home, err := homeDataDir(); err == nil && engineInstallationAt(home) {
		own = home
	}
	if own != "" {
		if own != svc {
			fmt.Fprintf(errOut, "olivares: this command uses the installation of this account at %s; the service on this host keeps its data in %s (add --data-dir %s for the service's).\n", own, svc, shellQuote(svc))
		}
		return own, nil
	}
	if denied {
		return "", exitcode.New(exitcode.Auth, fmt.Errorf(
			"the service's data directory %s can be read only by root and the service's user: run it with sudo: %s",
			svc, sudoCommandLine(cmd)))
	}
	noteLeftoverLicenses(errOut, svc, installing)
	return svc, nil
}

// noteLeftoverLicenses names on w each license an earlier `license install` left where the service
// does not read it, with the command that installs it in the service's data directory svc. A
// license the service already has, or the one being installed, is not named.
func noteLeftoverLicenses(w io.Writer, svc, installing string) {
	same := func(blob string) bool {
		if blob == strings.TrimSpace(installing) {
			return true
		}
		have, err := os.ReadFile(licenseDataDirPath(svc)) //nolint:gosec // the service's own license path
		return err == nil && strings.TrimSpace(string(have)) == blob
	}
	var dirs []string
	if home, err := homeDataDir(); err == nil {
		dirs = append(dirs, home)
	}
	if legacy := absOrSame(legacyDataDirName); !slices.Contains(dirs, legacy) {
		dirs = append(dirs, legacy)
	}
	for _, d := range dirs {
		p := licenseDataDirPath(d)
		if d == svc || !fileExistsAt(p) {
			continue
		}
		b, err := os.ReadFile(p) //nolint:gosec // a license this account's earlier install wrote
		if blob := strings.TrimSpace(string(b)); err != nil || blob == "" || same(blob) {
			continue
		}
		fmt.Fprintf(w, "olivares: %s is a license an earlier `olivares license install` put where the service does not read it "+
			"(it reads %s); it is left as it is. To install it for the service: sudo olivares license install %s\n", p, svc, shellQuote(p))
	}
}

// sudoCommandLine is the command being run, as it was typed, under sudo.
func sudoCommandLine(cmd *cobra.Command) string {
	args := os.Args[1:]
	if cmd != nil {
		args = executedArgs(cmd.Root())
	}
	words := []string{"sudo", "olivares"}
	for _, a := range args {
		words = append(words, shellQuote(a))
	}
	return strings.Join(words, " ")
}
