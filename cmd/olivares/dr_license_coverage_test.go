// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

func TestLicenseActivateCommandAndFormattingCoverage(t *testing.T) {
	fileOnlyCustody := &dr.LicenseCustody{
		Files: []dr.KeyRef{{File: dr.LicenseBundlePath(dr.LicenseFileName), Name: dr.LicenseFileName}},
	}
	activatedCustody := &dr.LicenseCustody{
		Activation: true,
		Files: []dr.KeyRef{
			{File: dr.LicenseBundlePath(dr.LicenseFileName), Name: dr.LicenseFileName},
			{File: dr.LicenseBundlePath(dr.LicenseRefreshFileName), Name: dr.LicenseRefreshFileName},
		},
	}
	trustOnlyCustody := &dr.LicenseCustody{
		Files: []dr.KeyRef{{File: dr.LicenseBundlePath(dr.LicenseTrustFileName), Name: dr.LicenseTrustFileName}},
	}

	cmdCases := []struct {
		name string
		lc   *dr.LicenseCustody
		want string
	}{
		{name: "nil custody", lc: nil, want: "sudo olivares activate --transfer"},
		{name: "trust only", lc: trustOnlyCustody, want: "sudo olivares activate --transfer"},
		{name: "offline license file without activation", lc: fileOnlyCustody, want: "sudo olivares license install <your license file>"},
		{name: "activated license", lc: activatedCustody, want: "sudo olivares activate --transfer"},
	}
	for _, tc := range cmdCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := licenseActivateCommand(tc.lc); got != tc.want {
				t.Fatalf("licenseActivateCommand = %q, want %q", got, tc.want)
			}
		})
	}

	if got := licenseNamesSaid([]string{dr.LicenseFileName, dr.LicenseConnectDir + "/state.json", dr.LicenseConnectDir + "/identity.key"}); got != dr.LicenseFileName+", "+dr.LicenseConnectDir+"/ (2 files)" {
		t.Fatalf("licenseNamesSaid = %q", got)
	}
	if got := drLicenseBackupLine(nil); got != "" {
		t.Fatalf("drLicenseBackupLine(nil) = %q, want empty", got)
	}
	if got := drLicenseBackupLine(trustOnlyCustody); !strings.Contains(got, dr.LicenseTrustFileName) || strings.Contains(got, "activate") {
		t.Fatalf("drLicenseBackupLine(trustOnly) = %q", got)
	}
	if got := drLicenseBackupLine(fileOnlyCustody); !strings.Contains(got, "sudo olivares license install") {
		t.Fatalf("drLicenseBackupLine(fileOnly) = %q", got)
	}
}

func TestReadLicenseFileBoundedCoverage(t *testing.T) {
	dir := t.TempDir()

	reg := filepath.Join(dir, "license.key")
	if err := os.WriteFile(reg, []byte("LIC-123"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readLicenseFileBounded(reg)
	if err != nil || string(got) != "LIC-123" {
		t.Fatalf("readLicenseFileBounded(reg) = (%q, %v), want (LIC-123, nil)", got, err)
	}

	link := filepath.Join(dir, "link.key")
	if err := os.Symlink(reg, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readLicenseFileBounded(link); err == nil {
		t.Fatal("readLicenseFileBounded(symlink) succeeded, want error")
	}

	if _, err := readLicenseFileBounded(dir); err == nil {
		t.Fatal("readLicenseFileBounded(dir) succeeded, want error")
	}

	huge := filepath.Join(dir, "huge.key")
	if err := os.WriteFile(huge, bytes.Repeat([]byte("a"), licenseFileMaxBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readLicenseFileBounded(huge); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("readLicenseFileBounded(huge) err = %v, want size bound error", err)
	}
}

func TestSealAndRestoreLicenseCustodyCoverage(t *testing.T) {
	origFP := licenseServerFingerprint
	t.Cleanup(func() { licenseServerFingerprint = origFP })
	const serverA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const serverB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	licenseServerFingerprint = func(string) (string, error) { return serverA, nil }

	cipher, err := dr.NewRawKeyCipher(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}

	// Empty data directory seals nothing.
	emptyDir := t.TempDir()
	sealed, custody, left, err := sealLicenseCustody(emptyDir, cipher, func(string) string { return "" })
	if err != nil || sealed != nil || custody != nil || len(left) != 0 {
		t.Fatalf("empty sealLicenseCustody = (%v, %v, %v, %v), want all empty", sealed, custody, left, err)
	}

	// Populate source dataDir with regular license, trust, refresh, connect state + lock + symlink.
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, dr.LicenseFileName), []byte("LICENSE-DATA"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, dr.LicenseTrustFileName), []byte(`{"keys":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, dr.LicenseRefreshFileName), []byte(`{"r":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	connDir := filepath.Join(srcDir, dr.LicenseConnectDir)
	if err := os.Mkdir(connDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(connDir, "state.json"), []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(connDir, dr.LicenseConnectLock), []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(connDir, ".hidden"), []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}

	sealed, custody, left, err = sealLicenseCustody(srcDir, cipher, func(k string) string {
		if k == "OLIVARES_LICENSE_PATH" {
			return "/etc/custom.lic"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("sealLicenseCustody: %v", err)
	}
	if custody == nil || !custody.CarriesLicense() || !custody.Activation || custody.Server != dr.LicenseServerID(serverA) {
		t.Fatalf("custody = %+v", custody)
	}
	// Expect override + .hidden in left out.
	if len(left) != 2 {
		t.Fatalf("left out = %+v, want 2 items", left)
	}

	// Stage sealed files into work directory for restore testing.
	work := t.TempDir()
	for rel, blob := range sealed {
		full := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, blob, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	manifest := &dr.Manifest{License: custody}

	// Same server restore writes license, trust, refresh, and connect/state.json.
	sameTarget := t.TempDir()
	planSame := planLicenseRestore(manifest, sameTarget)
	if !planSame.sameServer || !strings.Contains(planSame.before(), "made on this server") {
		t.Fatalf("planSame = %+v, before = %q", planSame, planSame.before())
	}
	wrote, kept, applyErr := planSame.apply(work, sameTarget, cipher)
	if applyErr != nil || len(kept) != 0 || !slices.Contains(wrote, dr.LicenseFileName) || !slices.Contains(wrote, dr.LicenseConnectDir+"/state.json") {
		t.Fatalf("planSame.apply = (wrote=%v, kept=%v, err=%v)", wrote, kept, applyErr)
	}
	afterSame := planSame.after(sameTarget, wrote, nil, true, func(string) string { return "" })
	if !strings.Contains(afterSame, "restored from the bundle") {
		t.Fatalf("afterSame = %q", afterSame)
	}

	// Re-applying on sameTarget keeps existing files and never overwrites them.
	wrote2, kept2, applyErr2 := planSame.apply(work, sameTarget, cipher)
	if applyErr2 != nil || len(wrote2) != 0 || !slices.Contains(kept2, dr.LicenseFileName) || !slices.Contains(kept2, dr.LicenseConnectDir+"/") {
		t.Fatalf("second apply = (wrote=%v, kept=%v, err=%v)", wrote2, kept2, applyErr2)
	}
	afterKept := planSame.after(sameTarget, wrote2, nil, true, func(string) string { return "" })
	if !strings.Contains(afterKept, "keeps its own license") {
		t.Fatalf("afterKept = %q", afterKept)
	}

	// Different server restore writes only the trust document, never the license.
	licenseServerFingerprint = func(string) (string, error) { return serverB, nil }
	otherTarget := t.TempDir()
	planOther := planLicenseRestore(manifest, otherTarget)
	if planOther.sameServer || !strings.Contains(planOther.before(), "made on another server") {
		t.Fatalf("planOther = %+v, before = %q", planOther, planOther.before())
	}
	wroteOther, _, applyErrOther := planOther.apply(work, otherTarget, cipher)
	if applyErrOther != nil || !slices.Equal(wroteOther, []string{dr.LicenseTrustFileName}) {
		t.Fatalf("planOther.apply = (wrote=%v, err=%v), want only trust file", wroteOther, applyErrOther)
	}
	afterOther := planOther.after(otherTarget, wroteOther, errors.New("partial"), true, func(string) string { return "" })
	if !strings.Contains(afterOther, "without an active license") || !strings.Contains(afterOther, "partial") {
		t.Fatalf("afterOther = %q", afterOther)
	}

	// Bundle without license on community vs paid build.
	emptyPlan := planLicenseRestore(&dr.Manifest{}, otherTarget)
	if emptyPlan.before() != "" {
		t.Fatalf("emptyPlan.before() = %q, want empty", emptyPlan.before())
	}
	if got := emptyPlan.after(otherTarget, nil, nil, false, func(string) string { return "" }); got != "" {
		t.Fatalf("community emptyPlan.after() = %q, want empty", got)
	}
	if got := emptyPlan.after(otherTarget, nil, nil, true, func(string) string { return "" }); !strings.Contains(got, "carries no license") {
		t.Fatalf("paid emptyPlan.after() = %q, want carries no license", got)
	}
}
