// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/license/activation"
)

// dr_license.go is what a backup and a restore do with the license (dr.LicenseCustody).
//
// A license belongs to one server at a time, and the license service moves it. A backup seals the
// data directory's license files under the bundle's key with the server's identity, so:
//   - restored on the server it was made on, the license comes back and keeps working; a license
//     that server holds now is never replaced (it is the newest the license service gave it);
//   - restored on another server, the license stays in the bundle: the restore says, before it
//     writes anything and on its last line, that the server comes back without an active license
//     and the one command that activates it there (the license service moves it);
//   - the trust document that verifies a license is restored wherever the target has none.
// Nothing of the license leaves the bundle's protection: every file is sealed under its key.

// licenseFileMaxBytes bounds what a backup reads of one license file.
const licenseFileMaxBytes = 1 << 20

// instanceFingerprintFileName is the identity a host without a machine id keeps in its data
// directory (instanceFingerprintFile).
const instanceFingerprintFileName = "instance-fingerprint"

// licenseServerFingerprint is this server's identity for the license service, read without
// writing anything: the machine id's fingerprint, or the one a host without a machine id keeps in
// dataDir. Tests replace it.
var licenseServerFingerprint = func(dataDir string) (string, error) {
	return activation.Fingerprint(func() (string, error) {
		b, err := os.ReadFile(filepath.Join(dataDir, instanceFingerprintFileName))
		if err != nil {
			return "", err
		}
		fp := strings.TrimSpace(string(b))
		if len(fp) != 64 {
			return "", errors.New("the instance fingerprint is not a fingerprint")
		}
		return fp, nil
	})
}

// licenseServerID is dataDir's server as a bundle records it ("" when it cannot be told): the one its
// license was activated on, which with several servers on one data directory need not be this one.
func licenseServerID(dataDir string) string {
	if st := activationInForce(dataDir); st != nil && st.Server != "" {
		return st.Server
	}
	if ids := licenseServerIDs(dataDir); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// licenseServerIDs are the servers the license service may know this one as: by its machine id (or what
// its data directory keeps where it has none), and by the identity its deployment gives it
// (OLIVARES_INSTANCE_ID_FILE). It writes nothing.
func licenseServerIDs(dataDir string) []string {
	var ids []string
	if fp, err := licenseServerFingerprint(dataDir); err == nil {
		ids = append(ids, dr.LicenseServerID(fp))
	}
	if fp, given, err := instanceIDFromEnv(dataDir); given && err == nil {
		ids = append(ids, dr.LicenseServerID(fp))
	}
	return ids
}

// sealLicenseCustody seals the license files of dataDir under cipher. A license an override
// supplies (OLIVARES_LICENSE_PATH, OLIVARES_LICENSE) is the deployment's: it is named in what the
// bundle leaves out, as is a license file that is not a regular file (a link is not followed).
func sealLicenseCustody(dataDir string, cipher *dr.KeyCipher, getenv func(string) string) (map[string][]byte, *dr.LicenseCustody, []dr.NotIncluded, error) {
	var left []dr.NotIncluded
	if _, detail, ok := licenseOverridePresent("", getenv); ok {
		left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: "license", Path: detail,
			Reason: "the license this server reads from " + detail + " is the deployment's; a backup does not carry it"})
	}
	sealed := map[string][]byte{}
	custody := &dr.LicenseCustody{}
	for _, name := range dr.LicenseCustodyNames {
		path := filepath.Join(dataDir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		if !info.Mode().IsRegular() {
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: name, Path: path,
				Reason: "not a regular file (a link is not followed); a backup does not carry it"})
			continue
		}
		b, err := readLicenseFileBounded(path)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		blob, err := cipher.Seal(b)
		clear(b)
		if err != nil {
			return nil, nil, nil, err
		}
		file := dr.LicenseBundlePath(name)
		sealed[file] = blob
		custody.Files = append(custody.Files, dr.KeyRef{File: file, Name: name, Role: dr.RoleOther})
		custody.Activation = custody.Activation || name == dr.LicenseRefreshFileName
	}
	connectSealed, connectRefs, connectLeft, err := sealLicenseConnect(dataDir, cipher)
	if err != nil {
		return nil, nil, nil, err
	}
	left = append(left, connectLeft...)
	for file, blob := range connectSealed {
		sealed[file] = blob
	}
	custody.Files = append(custody.Files, connectRefs...)
	if len(custody.Files) == 0 {
		return nil, nil, left, nil
	}
	custody.Server = licenseServerID(dataDir)
	return sealed, custody, left, nil
}

// sealLicenseConnect seals the regular files of dataDir's connection to the license service
// (dr.LicenseConnectDir), its lock excepted. A connection folder that is a link, or a file in it
// that is not a regular file or not a plain name, is named in what the bundle leaves out.
func sealLicenseConnect(dataDir string, cipher *dr.KeyCipher) (map[string][]byte, []dr.KeyRef, []dr.NotIncluded, error) {
	dir := filepath.Join(dataDir, dr.LicenseConnectDir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, []dr.NotIncluded{{Kind: dr.TreeKindData, Name: dr.LicenseConnectDir, Path: dir,
			Reason: "not a folder (a link is not followed); a backup does not carry it"}}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	sealed := map[string][]byte{}
	var refs []dr.KeyRef
	var left []dr.NotIncluded
	for _, e := range entries {
		if e.Name() == dr.LicenseConnectLock {
			continue
		}
		path := filepath.Join(dir, e.Name())
		name := dr.LicenseConnectName(e.Name())
		if name == "" || !e.Type().IsRegular() || len(refs) == dr.LicenseConnectMaxFiles {
			left = append(left, dr.NotIncluded{Kind: dr.TreeKindData, Name: dr.LicenseConnectDir + "/" + e.Name(), Path: path,
				Reason: "not a regular file of the connection to the license service a backup carries; a backup does not carry it"})
			continue
		}
		b, err := readLicenseFileBounded(path)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		blob, err := cipher.Seal(b)
		clear(b)
		if err != nil {
			return nil, nil, nil, err
		}
		file := dr.LicenseBundlePath(name)
		sealed[file] = blob
		refs = append(refs, dr.KeyRef{File: file, Name: name, Role: dr.RoleOther})
	}
	return sealed, refs, left, nil
}

// readLicenseFileBounded reads a regular file without following a link, refusing one larger than
// licenseFileMaxBytes.
func readLicenseFileBounded(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // a license file of the data directory the operator named
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, licenseFileMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > licenseFileMaxBytes {
		clear(b)
		return nil, fmt.Errorf("larger than %d bytes", licenseFileMaxBytes)
	}
	return b, nil
}

// licenseActivateCommand is the one command that activates the license on a server a bundle was
// restored on without it.
func licenseActivateCommand(lc *dr.LicenseCustody) string {
	if lc != nil && lc.CarriesLicense() && !lc.Activation {
		return "sudo olivares license install <your license file>"
	}
	return "sudo olivares activate --transfer"
}

// licenseRestorePlan is what a restore does with the bundle's license on this target.
type licenseRestorePlan struct {
	custody *dr.LicenseCustody
	// sameServer: the bundle was made on this server.
	sameServer bool
}

func planLicenseRestore(m *dr.Manifest, dataDir string) licenseRestorePlan {
	p := licenseRestorePlan{custody: m.License}
	if m.License != nil && m.License.Server != "" {
		p.sameServer = slices.Contains(licenseServerIDs(dataDir), m.License.Server)
	}
	return p
}

// before is what the restore says about the license before it writes anything ("" for nothing).
func (p licenseRestorePlan) before() string {
	switch {
	case p.custody == nil || !p.custody.CarriesLicense():
		return ""
	case p.sameServer:
		return "license: this bundle was made on this server, so its license comes back with it (a license this server holds now is kept)."
	default:
		return "license: this bundle was made on another server. A license is active on one server at a time and the license service moves it, so this server comes back without an active license; after the restore, activate it here: " +
			licenseActivateCommand(p.custody)
	}
}

// apply writes the bundle's license files this target should get: on the server the bundle was
// made on, every file it lacks; elsewhere, only the trust document it lacks. A file the target
// holds is never replaced. It reports what it wrote and what it kept; a file it could not write is
// reported, never a failed restore.
func (p licenseRestorePlan) apply(work, dataDir string, cipher *dr.KeyCipher) (wrote, kept []string, failed error) {
	if p.custody == nil {
		return nil, nil, nil
	}
	for _, name := range dr.LicenseCustodyNames {
		if !p.custody.Carries(name) || (!p.sameServer && name != dr.LicenseTrustFileName) {
			continue
		}
		dest := filepath.Join(dataDir, name)
		if _, err := os.Lstat(dest); err == nil {
			kept = append(kept, name)
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", name, err))
			continue
		}
		blob, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(dr.LicenseBundlePath(name))))
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", name, err))
			continue
		}
		plain, err := cipher.Open(blob)
		if err == nil {
			err = writeKeyNoFollow(dest, plain, 0o600)
			clear(plain)
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", name, err))
			continue
		}
		wrote = append(wrote, name)
	}
	if p.sameServer {
		w, k, f := p.applyConnect(work, dataDir, cipher)
		wrote, kept, failed = append(wrote, w...), append(kept, k...), errors.Join(failed, f)
	}
	return wrote, kept, failed
}

// applyConnect gives the server the bundle was made on its connection to the license service
// back, whole, when it has none; a connection it holds is kept as it is.
func (p licenseRestorePlan) applyConnect(work, dataDir string, cipher *dr.KeyCipher) (wrote, kept []string, failed error) {
	names := p.custody.ConnectFiles()
	if len(names) == 0 {
		return nil, nil, nil
	}
	dir := filepath.Join(dataDir, dr.LicenseConnectDir)
	if _, err := os.Lstat(dir); err == nil {
		return nil, []string{dr.LicenseConnectDir + "/"}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("%s: %w", dr.LicenseConnectDir, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", dr.LicenseConnectDir, err)
	}
	for _, name := range names {
		blob, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(dr.LicenseBundlePath(name))))
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", name, err))
			continue
		}
		plain, err := cipher.Open(blob)
		if err == nil {
			err = writeKeyNoFollow(filepath.Join(dataDir, filepath.FromSlash(name)), plain, 0o600)
			clear(plain)
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", name, err))
			continue
		}
		wrote = append(wrote, name)
	}
	return wrote, nil, failed
}

// licenseNamesSaid is names as a restore says them: the connection's files as one folder.
func licenseNamesSaid(names []string) string {
	var out []string
	connect := 0
	for _, n := range names {
		if dr.IsLicenseConnectName(n) {
			connect++
			continue
		}
		out = append(out, n)
	}
	if connect > 0 {
		out = append(out, fmt.Sprintf("%s/ (%d files)", dr.LicenseConnectDir, connect))
	}
	return strings.Join(out, ", ")
}

// licenseActiveAfterRestore reports whether the restored server has a license to start with: the
// data directory's file, or an override the deployment supplies.
func licenseActiveAfterRestore(dataDir string, getenv func(string) string) bool {
	if _, _, ok := licenseOverridePresent("", getenv); ok {
		return true
	}
	info, err := os.Stat(filepath.Join(dataDir, dr.LicenseFileName))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// after is the restore's last word on the license, from what apply did ("" for nothing to say).
// It says the server has no active license only when that is true, and then the one command.
func (p licenseRestorePlan) after(dataDir string, wrote []string, failed error, paidBuild bool, getenv func(string) string) string {
	active := licenseActiveAfterRestore(dataDir, getenv)
	var b bytes.Buffer
	switch {
	case active && slices.Contains(wrote, dr.LicenseFileName):
		b.WriteString("license: restored from the bundle (" + licenseNamesSaid(wrote) + "); it is the license this server had.")
	case active:
		b.WriteString("license: this server keeps its own license.")
	case p.custody != nil && p.custody.CarriesLicense():
		b.WriteString("license: this server comes back without an active license (the bundle's stays with the license service, which moves it to one server at a time). Activate it here: " +
			licenseActivateCommand(p.custody))
	case paidBuild:
		b.WriteString("license: this bundle carries no license (it was made before 1.0.2, or on a server without one), so this server comes back without an active license. Activate it here: " +
			licenseActivateCommand(nil))
	default:
		return ""
	}
	if failed != nil {
		b.WriteString(" Some license files could not be written: " + failed.Error() + ".")
	}
	return b.String()
}

// drLicenseBackupLine is what a backup says of the license it carries ("" for none).
func drLicenseBackupLine(lc *dr.LicenseCustody) string {
	if lc == nil {
		return ""
	}
	names := make([]string, 0, len(lc.Files))
	for _, f := range lc.Files {
		names = append(names, f.Name)
	}
	line := "license: sealed in the bundle (" + licenseNamesSaid(names) + ")."
	if lc.CarriesLicense() {
		line += " Restored on this server it keeps working; restored on another server, that server comes back without an active license until it is activated there: " +
			licenseActivateCommand(lc)
	}
	return line
}
