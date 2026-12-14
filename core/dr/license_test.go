// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// licenseTestBundle is a bundle with no snapshot (a PITR companion) carrying the license files
// files, each sealed under c.
func licenseTestBundle(t *testing.T, c *KeyCipher, files map[string]string) (*Manifest, map[string][]byte) {
	t.Helper()
	m := &Manifest{Format: ManifestFormat, EngineKind: "postgres", TipMatch: TipAdvisory,
		Store: StoreSnapshot{Method: MethodPITR, File: "s3://archive/base"}}
	sealed := map[string][]byte{}
	lc := &LicenseCustody{Server: LicenseServerID("fingerprint-of-the-source")}
	for _, name := range LicenseCustodyNames {
		body, ok := files[name]
		if !ok {
			continue
		}
		blob, err := c.Seal([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		sealed[LicenseBundlePath(name)] = blob
		lc.Files = append(lc.Files, KeyRef{File: LicenseBundlePath(name), Name: name, Role: RoleOther})
	}
	m.License = lc
	return m, sealed
}

// A bundle carries the license files sealed under its key, accounted for in its authenticated
// inventory, and they open to what the server had; nothing of them travels in the clear.
func TestABundleCarriesTheLicenseSealedAndAuthenticated(t *testing.T) {
	c := testCipher(t, 7)
	const licenseBody = "LICENSE-BODY-7c1e0f"
	const trustBody = `{"keys":["TRUST-BODY-55aa"]}`
	m, sealed := licenseTestBundle(t, c, map[string]string{LicenseFileName: licenseBody, LicenseTrustFileName: trustBody})
	var buf bytes.Buffer
	if err := WriteAuthenticatedBundle(&buf, BundleInput{Manifest: m, KEK: c.Params(), SealedKeys: sealed}, c); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	work := t.TempDir()
	got, kek, err := ExtractBundle(bytes.NewReader(raw), work)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyBundleIntegrity(work, got, kek, c, false); err != nil {
		t.Fatalf("a bundle carrying the license did not verify: %v", err)
	}
	if !got.License.CarriesLicense() || !got.License.Carries(LicenseTrustFileName) || got.License.Carries(LicenseRefreshFileName) {
		t.Fatalf("license section = %+v", got.License)
	}
	for name, want := range map[string]string{LicenseFileName: licenseBody, LicenseTrustFileName: trustBody} {
		blob, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(LicenseBundlePath(name))))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(blob, []byte(want)) {
			t.Fatalf("%s travels in the clear", name)
		}
		plain, err := c.Open(blob)
		if err != nil || string(plain) != want {
			t.Fatalf("%s opens to %q, %v", name, plain, err)
		}
	}
	mb, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{licenseBody, "TRUST-BODY-55aa", "fingerprint-of-the-source"} {
		if bytes.Contains(mb, []byte(secret)) {
			t.Fatalf("the manifest repeats %q", secret)
		}
	}

	// The section is part of what the manifest's key authenticates: dropping it is refused.
	dropped := *got
	dropped.License = nil
	if err := VerifyBundleIntegrity(work, &dropped, kek, c, false); err == nil {
		t.Fatal("a manifest whose license section was removed verified")
	}
}

// A license section naming a file a bundle does not carry, or a path other than its own, is
// refused on writing and on reading; a sealed license file the section does not list is refused.
func TestALicenseSectionNamesOnlyTheLicenseFiles(t *testing.T) {
	c := testCipher(t, 9)
	for name, mutate := range map[string]func(*Manifest, map[string][]byte){
		"a file that is not a license file": func(m *Manifest, s map[string][]byte) {
			m.License.Files = append(m.License.Files, KeyRef{File: "license/tls.key.enc", Name: "tls.key", Role: RoleOther})
			s["license/tls.key.enc"] = []byte("x")
		},
		"a path outside its own": func(m *Manifest, s map[string][]byte) {
			m.License.Files[0].File = "../license.key.enc"
			s["../license.key.enc"] = s[LicenseBundlePath(LicenseFileName)]
			delete(s, LicenseBundlePath(LicenseFileName))
		},
		"a file twice": func(m *Manifest, _ map[string][]byte) {
			m.License.Files = append(m.License.Files, m.License.Files[0])
		},
		"a sealed file the section does not list": func(m *Manifest, _ map[string][]byte) {
			m.License.Files = nil
		},
		"a listed file with no sealed payload": func(_ *Manifest, s map[string][]byte) {
			delete(s, LicenseBundlePath(LicenseFileName))
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, sealed := licenseTestBundle(t, c, map[string]string{LicenseFileName: "L"})
			mutate(m, sealed)
			var buf bytes.Buffer
			if err := WriteAuthenticatedBundle(&buf, BundleInput{Manifest: m, KEK: c.Params(), SealedKeys: sealed}, c); err == nil {
				t.Fatal("the bundle was written")
			}
		})
	}
	if err := validLicenseCustody(&LicenseCustody{Files: []KeyRef{{File: "keys/audit.enc", Name: "audit"}}}); err == nil || !strings.Contains(err.Error(), "does not carry") {
		t.Fatalf("a license section naming a signing key was accepted: %v", err)
	}
}

// An unsigned (pre-v2) manifest proves nothing about itself, so it cannot carry license files,
// even under the legacy exception.
func TestAnUnsignedManifestCannotCarryALicense(t *testing.T) {
	c := testCipher(t, 3)
	m := &Manifest{Format: ManifestFormatV1, License: &LicenseCustody{Files: []KeyRef{{File: LicenseBundlePath(LicenseFileName), Name: LicenseFileName}}}}
	if err := VerifyBundleIntegrity(t.TempDir(), m, c.Params(), c, true); err == nil || !strings.Contains(err.Error(), "license") {
		t.Fatalf("an unsigned manifest carrying a license verified: %v", err)
	}
}

// Bundles made before 1.0.2 have no license section: their manifest reads as before, and a
// manifest without a license encodes as before.
func TestAManifestWithoutALicenseIsUnchanged(t *testing.T) {
	m := &Manifest{Format: ManifestFormat}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(`"license"`)) {
		t.Fatalf("a manifest without a license names one: %s", b)
	}
	var back Manifest
	if err := json.Unmarshal(b, &back); err != nil || back.License != nil {
		t.Fatalf("read back: %+v, %v", back.License, err)
	}
	if back.License.CarriesLicense() || back.License.Carries(LicenseTrustFileName) {
		t.Fatal("no section carries a license")
	}
}

func TestLicenseServerIDIsStableAndHidesTheFingerprint(t *testing.T) {
	a, b := LicenseServerID("aaaa"), LicenseServerID("bbbb")
	if a == "" || a == b || a != LicenseServerID(" aaaa\n") || strings.Contains(a, "aaaa") || len(a) != 64 {
		t.Fatalf("server ids: %q %q", a, b)
	}
	if LicenseServerID("") != "" {
		t.Fatal("no fingerprint has an id")
	}
}

// The connection to the license service travels as its plain files, never its lock, a path, or
// more files than the bound.
func TestLicenseConnectNames(t *testing.T) {
	for file, want := range map[string]string{
		"identity.key": "connect/identity.key", "state.json": "connect/state.json",
		LicenseConnectLock: "", "../license.key": "", "a/b": "", "": "", ".hidden": "",
	} {
		if got := LicenseConnectName(file); got != want {
			t.Errorf("LicenseConnectName(%q) = %q, want %q", file, got, want)
		}
	}
	if IsLicenseConnectName("connect/.lock") || IsLicenseConnectName("connect/a/b") || !IsLicenseConnectName("connect/ota.token") {
		t.Fatal("IsLicenseConnectName")
	}
	lc := &LicenseCustody{}
	for i := 0; i <= LicenseConnectMaxFiles; i++ {
		name := LicenseConnectName("f" + strings.Repeat("x", i))
		lc.Files = append(lc.Files, KeyRef{Name: name, File: LicenseBundlePath(name)})
	}
	if err := validLicenseCustody(lc); err == nil {
		t.Fatal("more connection files than the bound were accepted")
	}
	lc.Files = lc.Files[:LicenseConnectMaxFiles]
	if err := validLicenseCustody(lc); err != nil {
		t.Fatal(err)
	}
	left := []NotIncluded{{Kind: TreeKindData, Name: LicenseConnectDir}, {Kind: TreeKindData, Name: "run"}}
	if got := lc.DropCarried(left); len(got) != 1 || got[0].Name != "run" || len(left) != 2 {
		t.Fatalf("DropCarried = %+v", got)
	}
	if got := (*LicenseCustody)(nil).DropCarried(left); len(got) != 2 {
		t.Fatalf("no section dropped %+v", got)
	}
}
