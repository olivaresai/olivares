// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/license/activation"
)

// licenseFileName is the canonical at-rest license inside the data dir — the file
// `olivares license install` writes and the engine reads by default. It sits beside
// the other data-dir artifacts the engine owns (olivares.db, tls.crt/tls.key) and
// follows the same convention; it holds the signed license blob
// (base64url(payload).base64url(sig)), never a cryptographic key (the customer never
// holds one — the verification public key is embedded in the binary, the signing
// private key exists only in the narrowly scoped license-issuance Worker, LICENSING.md).
const licenseFileName = "license.key"

// License source kinds, in PRECEDENCE order (highest first). They are the honest
// provenance reported by `license status`, server-info and the console edition
// panel so the effective source is never a silent mystery (docs/SECURITY-HARDENING.md).
const (
	licenseSourceNone      = "none"       // no license configured anywhere
	licenseSourceFlag      = "flag"       // an explicit --license <path>
	licenseSourceEnvPath   = "env-path"   // OLIVARES_LICENSE_PATH=<path>
	licenseSourceEnvInline = "env-inline" // OLIVARES_LICENSE=<blob>
	licenseSourceDataDir   = "data-dir"   // the canonical <data-dir>/license.key
)

// licenseSource is a resolved license: the blob, where it came from and (for a
// file source) its path. A zero Blob with Kind==none means no license is configured.
type licenseSource struct {
	Blob string
	Kind string
	Path string // set for flag / env-path / data-dir; empty for env-inline / none
}

// External reports whether the license comes from a source that OUTRANKS the
// data-dir canonical file (an explicit flag or an env override). The console/CLI
// install path writes the data-dir file, so when an external source is active the
// install would be SHADOWED on the next resolve — the service refuses it rather
// than silently write a file that never takes effect.
func (s licenseSource) External() bool {
	switch s.Kind {
	case licenseSourceFlag, licenseSourceEnvPath, licenseSourceEnvInline:
		return true
	default:
		return false
	}
}

// licenseDataDirPath is the canonical data-dir license path.
func licenseDataDirPath(dataDir string) string {
	return filepath.Join(dataDir, licenseFileName)
}

// changeInstalledLicense replaces <dataDir>/license.key with blob, or removes it when blob is "".
// It is the one way `olivares license install` and `uninstall`, the console's license upload and
// removal and `olivares license connect` write that file: under the key activation's request lock
// (holdLicenseChange), so that it never lands between an activation's request and the storing of
// its answer, and under the activation's lock (writeInstalledLicense), so that the root edition
// switcher never reads it half written. waiting, when set, runs once if another activation or
// renewal makes this one wait.
func changeInstalledLicense(ctx context.Context, dataDir, blob string, waiting func()) error {
	release, err := holdLicenseChange(ctx, dataDir, waiting)
	if err != nil {
		return err
	}
	defer release()
	return writeInstalledLicense(dataDir, blob)
}

// holdLicenseChange takes the key activation's request lock of dataDir for a change of license.key
// (activation.Serialize). A caller that holds a lock of its own (the console's reconcileMu, which
// the engine's renewal takes under the request lock) takes this one first.
func holdLicenseChange(ctx context.Context, dataDir string, waiting func()) (func(), error) {
	release, err := activation.Serialize(ctx, dataDir, waiting)
	if errors.Is(err, activation.ErrActivationInProgress) {
		return nil, fmt.Errorf("%w for more than %s; the installed license was not changed: run this again once it has finished", err, activation.AboutDuration(activation.RequestWait))
	}
	return release, err
}

// writeInstalledLicense replaces <dataDir>/license.key with blob, or removes it when blob is "", under
// the activation's lock: atomic (a new file renamed over the old one, flushed with its directory),
// mode 0600, keeping the file's owner. The caller holds holdLicenseChange.
func writeInstalledLicense(dataDir, blob string) error {
	return activation.Update(dataDir, func(tx *activation.Tx) error {
		if strings.TrimSpace(blob) == "" {
			return tx.RemoveLicense()
		}
		return tx.WriteLicense(blob)
	})
}

// waitingNote says on w that a license change waits for an activation or a renewal.
func waitingNote(w interface{ Write([]byte) (int, error) }) func() {
	return func() {
		fmt.Fprintf(w, "Another activation or renewal of this server's license is in progress: waiting for it to finish (at most %s).\n", activation.AboutDuration(activation.RequestWait))
	}
}

// resolveLicense determines the active license and its provenance, in the order
// explicit (--license / cfg.LicenseFile) > OLIVARES_LICENSE_PATH > OLIVARES_LICENSE
// > the data-dir default file (§3 point 2, the GitLab/Grafana/Elastic multi-surface
// install). A file source that is SET but unreadable returns an error (an explicit
// operator intent must fail loudly, never silently fall through to a different
// license); the data-dir default being ABSENT is not an error (it is the optional
// default — the engine simply runs license-less, which the open product does anyway).
//
// It only READS the blob; it never verifies it (verification is the holder's job,
// and per LICENSING.md a bad blob is "no commercial license", never a boot failure).
func resolveLicense(explicitPath, dataDir string, getenv func(string) string) (licenseSource, error) {
	if explicitPath != "" {
		b, err := os.ReadFile(explicitPath)
		if err != nil {
			return licenseSource{}, formatLicenseReadError("--license", explicitPath, dataDir, err)
		}
		return licenseSource{Blob: strings.TrimSpace(string(b)), Kind: licenseSourceFlag, Path: explicitPath}, nil
	}
	// A server activated with its key renews its license itself into the data directory
	// (activation-refresh.json beside it). That renewed license supersedes a license given through
	// OLIVARES_LICENSE_PATH or OLIVARES_LICENSE, which then only seeds a server that is not
	// activated: an environment the server cannot rewrite would otherwise pin the license until its
	// lease ends.
	if keyActivatedHere(dataDir) {
		path := licenseDataDirPath(dataDir)
		if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) != "" {
			return licenseSource{Blob: strings.TrimSpace(string(b)), Kind: licenseSourceDataDir, Path: path}, nil
		}
	}
	if p := strings.TrimSpace(getenv("OLIVARES_LICENSE_PATH")); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			return licenseSource{}, formatLicenseReadError("OLIVARES_LICENSE_PATH", p, dataDir, err)
		}
		return licenseSource{Blob: strings.TrimSpace(string(b)), Kind: licenseSourceEnvPath, Path: p}, nil
	}
	if v := strings.TrimSpace(getenv("OLIVARES_LICENSE")); v != "" {
		return licenseSource{Blob: v, Kind: licenseSourceEnvInline}, nil
	}
	// Data-dir default: present → use it; absent → none (not an error).
	path := licenseDataDirPath(dataDir)
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return licenseSource{Kind: licenseSourceNone}, nil
		}
		return licenseSource{}, formatLicenseReadError("", path, dataDir, err)
	}
	return licenseSource{Blob: strings.TrimSpace(string(b)), Kind: licenseSourceDataDir, Path: path}, nil
}

// formatLicenseReadError enriches permission-denied reads of a license file with the file's
// current owner, mode, and the single command that repairs it for the engine's account.
func formatLicenseReadError(sourceLabel, path, dataDir string, err error) error {
	prefix := fmt.Sprintf("read %q", path)
	if sourceLabel != "" {
		prefix = fmt.Sprintf("read %s %q", sourceLabel, path)
	}
	if !errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	ownerDesc, permStr := inspectFileOwner(path)
	acctSpec := accountSpecForDir(dataDir)
	return fmt.Errorf("%s (%s, mode %s; this process runs as uid %d): %w. Repair with: sudo chown %s %s && sudo systemctl reset-failed olivares && sudo systemctl restart olivares",
		prefix, ownerDesc, permStr, os.Geteuid(), err, acctSpec, shellQuote(path))
}

// licenseOverridePresent reports whether a license source OUTRANKING the data-dir
// file is configured, regardless of whether it is currently readable. The console/
// CLI install path consults it to refuse writing a data-dir file that a higher-
// precedence override would shadow — pointing the operator at the real source
// instead of silently producing a no-op file.
func licenseOverridePresent(explicitPath string, getenv func(string) string) (kind, detail string, present bool) {
	if explicitPath != "" {
		return licenseSourceFlag, explicitPath, true
	}
	if p := strings.TrimSpace(getenv("OLIVARES_LICENSE_PATH")); p != "" {
		return licenseSourceEnvPath, p, true
	}
	if strings.TrimSpace(getenv("OLIVARES_LICENSE")) != "" {
		return licenseSourceEnvInline, "OLIVARES_LICENSE", true
	}
	return "", "", false
}

// keyActivatedHere reports whether dataDir holds a key activation the license service has not
// stopped: its license is renewed in the data directory while the server runs.
func keyActivatedHere(dataDir string) bool {
	if strings.TrimSpace(dataDir) == "" {
		return false
	}
	st, ok, err := activation.ReadRefreshState(dataDir)
	return err == nil && ok && st != nil && st.State != activation.StateRefused
}
