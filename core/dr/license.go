// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// LicenseCustody is what a bundle carries of the license of the server it was made on, each
// file sealed under the bundle's key as the signing keys are (Files, "license/<name>.enc").
//
// A license belongs to one server at a time, and the license service is what moves it. So a
// restore puts the license back only on the server the backup was made on (Server matches the
// target's), where it keeps working, and never replaces a license that server holds now. On
// another server the license files stay in the bundle and the restore says that the server comes
// back without an active license and the one command that activates it there. The trust document
// (license-trust.json, public keys only) is what verifies a license: it is restored wherever the
// target holds none. The files of the server's connection to the license service (connect/, its
// identity among them) are what renews a license held under a lease: they travel too, and only
// the server they belong to gets them back, whole, when it has none.
//
// Bundles made before 1.0.2 have no License: they carry no license.
type LicenseCustody struct {
	// Server identifies the server the backup was made on for the license service
	// (LicenseServerID); "" when it could not be told, which no target matches.
	Server string `json:"server,omitempty"`
	// Activation is true when the server was licensed by an activation key, whose license
	// the license service renews (activation-refresh.json); false for a license file.
	Activation bool `json:"activation,omitempty"`
	// Files are the sealed license files.
	Files []KeyRef `json:"files,omitempty"`
}

// The license files a bundle may carry, by name in the data directory.
const (
	LicenseFileName         = "license.key"
	LicenseTrustFileName    = "license-trust.json"
	LicenseRefreshFileName  = "activation-refresh.json"
	LicenseChannelFileName  = "channel-credential.tok"
	licenseCustodyDirectory = "license/"
)

// LicenseCustodyNames are the license files a bundle may carry, in the order a restore writes them.
var LicenseCustodyNames = []string{LicenseTrustFileName, LicenseFileName, LicenseRefreshFileName, LicenseChannelFileName}

// LicenseConnectDir is the data directory's folder of the server's connection to the license
// service. A bundle carries its regular files, each named "connect/<file>", but its lock.
const LicenseConnectDir = "connect"

// LicenseConnectLock is the connection's invocation lock, which belongs to the process that holds it.
const LicenseConnectLock = ".lock"

// LicenseConnectMaxFiles bounds the connection files a bundle carries.
const LicenseConnectMaxFiles = 32

var licenseConnectFilePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// LicenseConnectName is the custody name of the connection file file, or "" for a file a bundle
// does not carry (the lock, or a name that is not a plain file name).
func LicenseConnectName(file string) string {
	if file == LicenseConnectLock || !licenseConnectFilePattern.MatchString(file) {
		return ""
	}
	return LicenseConnectDir + "/" + file
}

// IsLicenseConnectName reports whether name is a connection file's custody name.
func IsLicenseConnectName(name string) bool {
	file, ok := strings.CutPrefix(name, LicenseConnectDir+"/")
	return ok && LicenseConnectName(file) == name
}

// LicenseBundlePath is where the sealed license file name travels in a bundle.
func LicenseBundlePath(name string) string { return licenseCustodyDirectory + name + ".enc" }

// LicenseServerID is the server identity a bundle records, from the server's fingerprint for the
// license service (an HMAC of its machine id). It is hashed again under a label of its own, so the
// bundle does not repeat the value the license service knows the server by.
func LicenseServerID(fingerprint string) string {
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("olivares.dr.license-server.v1\x00" + fingerprint))
	return hex.EncodeToString(sum[:])
}

// validLicenseCustody refuses a license section a restore must not act on: a file that is not one
// of LicenseCustodyNames, travels anywhere but its own path, or appears twice.
func validLicenseCustody(lc *LicenseCustody) error {
	if lc == nil {
		return nil
	}
	seen := map[string]bool{}
	connect := 0
	for _, f := range lc.Files {
		known := IsLicenseConnectName(f.Name)
		if known {
			connect++
		}
		for _, name := range LicenseCustodyNames {
			known = known || f.Name == name
		}
		if !known || f.File != LicenseBundlePath(f.Name) || seen[f.Name] {
			return fmt.Errorf("DR manifest license section names %q at %q, which a bundle does not carry", f.Name, f.File)
		}
		seen[f.Name] = true
	}
	if connect > LicenseConnectMaxFiles {
		return fmt.Errorf("DR manifest license section carries %d connection files, more than %d", connect, LicenseConnectMaxFiles)
	}
	return nil
}

// Carries reports whether the bundle carries the license file name.
func (lc *LicenseCustody) Carries(name string) bool {
	if lc == nil {
		return false
	}
	for _, f := range lc.Files {
		if f.Name == name {
			return true
		}
	}
	return false
}

// ConnectFiles are the custody names of the connection files the bundle carries.
func (lc *LicenseCustody) ConnectFiles() []string {
	if lc == nil {
		return nil
	}
	var out []string
	for _, f := range lc.Files {
		if IsLicenseConnectName(f.Name) {
			out = append(out, f.Name)
		}
	}
	return out
}

// DropCarried drops, from what a backup leaves out, the connection folder this section carries.
func (lc *LicenseCustody) DropCarried(left []NotIncluded) []NotIncluded {
	if len(lc.ConnectFiles()) == 0 {
		return left
	}
	out := left[:0:0]
	for _, n := range left {
		if n.Kind == TreeKindData && n.Name == LicenseConnectDir {
			continue
		}
		out = append(out, n)
	}
	return out
}

// CarriesLicense reports whether the bundle carries a license (not only its trust document).
func (lc *LicenseCustody) CarriesLicense() bool { return lc.Carries(LicenseFileName) }
