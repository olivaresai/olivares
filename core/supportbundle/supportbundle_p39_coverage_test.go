// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package supportbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAssemblerAddAndPathsP39(t *testing.T) {
	var nilAsm *Assembler
	if err := nilAsm.Add("status/status.json", "engine", []byte("{}"), 0); err == nil {
		t.Fatal("nil Assembler.Add succeeded, want error")
	}
	if got := nilAsm.Paths(); len(got) != 0 {
		t.Fatalf("nil Assembler.Paths() = %v, want empty", got)
	}

	a := NewAssembler()
	allowed := []string{
		"verify/check-a.json",
		"status/status.json",
		"manifests/dr-2026.json",
		"config/effective.txt",
		"logs/engine.log",
		"manifests/schema.json",
		"secrets/inventory.txt",
	}
	for _, p := range allowed {
		buf := []byte("ok-" + p)
		if err := a.Add(p, "src", buf, 1); err != nil {
			t.Fatalf("Add(%q) unexpected error: %v", p, err)
		}
		// Mutate caller buffer to confirm defensive copy.
		buf[0] = 'X'
		if a.entries[p].data[0] != 'o' {
			t.Fatalf("Add(%q) did not copy input slice", p)
		}
	}

	wantOrder := []string{
		"config/effective.txt",
		"logs/engine.log",
		"manifests/dr-2026.json",
		"manifests/schema.json",
		"secrets/inventory.txt",
		"status/status.json",
		"verify/check-a.json",
	}
	if got := a.Paths(); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("Paths() = %v, want %v", got, wantOrder)
	}

	// Duplicate path and negative redaction count must be refused.
	if err := a.Add("status/status.json", "src", []byte("{}"), 0); err == nil {
		t.Fatal("duplicate Add succeeded, want error")
	}
	if err := a.Add("verify/neg.json", "src", []byte("{}"), -1); err == nil {
		t.Fatal("negative redactions Add succeeded, want error")
	}

	// Disallowed and unsafe paths must be refused.
	rejected := []string{
		"",
		"/",
		"/etc/passwd",
		"../status/status.json",
		"status/../status/status.json",
		"status\\status.json",
		"status/status.json\x00",
		"manifest.json",
		"verify/.json",
		"verify/notes.txt",
		"manifests/other.json",
		"arbitrary/file.txt",
	}
	for _, p := range rejected {
		if err := a.Add(p, "src", []byte("x"), 0); err == nil {
			t.Errorf("Add(%q) succeeded, want error", p)
		}
	}
}

func TestWriteBundleDeterministicArchiveAndManifestP39(t *testing.T) {
	a := NewAssembler()
	statusPayload := []byte(`{"healthy":true}` + "\n")
	cfgPayload := []byte("OLIVARES_KEY=env:OLIVARES_API_KEY\nOLIVARES_MODE=production\n")
	if err := a.Add("status/status.json", "status-api", statusPayload, 0); err != nil {
		t.Fatal(err)
	}
	if err := a.Add("config/effective.txt", "config", cfgPayload, 2); err != nil {
		t.Fatal(err)
	}

	outPath := filepath.Join(t.TempDir(), "bundle.tar.gz")
	createdAt := time.Date(2026, 12, 15, 3, 4, 5, 0, time.UTC)
	digest, err := Write(outPath, "1.0.3", createdAt, a, func(s string) bool {
		return strings.Contains(s, "UNREDACTED_SECRET")
	})
	if err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatalf("Stat(%q) error = %v", outPath, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("output permissions = %o, want 0600", perm)
	}

	f, err := os.Open(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip.NewReader error = %v", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var names []string
	contents := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next error = %v", err)
		}
		if !hdr.ModTime.IsZero() && hdr.ModTime.Unix() != 0 {
			t.Errorf("tar entry %q ModTime = %v, want zero", hdr.Name, hdr.ModTime)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read %q error = %v", hdr.Name, err)
		}
		names = append(names, hdr.Name)
		contents[hdr.Name] = body
	}

	wantNames := []string{"config/effective.txt", "manifest.json", "status/status.json"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("archive order = %v, want %v", names, wantNames)
	}

	manifestBytes := contents["manifest.json"]
	sum := sha256.Sum256(manifestBytes)
	if gotDigest := hex.EncodeToString(sum[:]); gotDigest != digest {
		t.Fatalf("returned digest = %q, manifest sha256 = %q", digest, gotDigest)
	}

	var m Manifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if m.ToolVersion != ToolVersion || m.OlivaresVersion != "1.0.3" || m.CreatedAt != "2026-12-15T03:04:05Z" || m.Notice != Notice {
		t.Fatalf("manifest header mismatch: %+v", m)
	}
	if m.Redaction.TotalRedactions != 2 || m.Redaction.SectionsScrubbed != 1 {
		t.Fatalf("redaction summary = %+v, want total=2 scrubbed=1", m.Redaction)
	}
	if len(m.Sections) != 2 || m.Sections[0].Path != "config/effective.txt" || m.Sections[1].Path != "status/status.json" {
		t.Fatalf("manifest sections = %+v", m.Sections)
	}
	statusSum := sha256.Sum256(statusPayload)
	if m.Sections[1].Bytes != len(statusPayload) || m.Sections[1].SHA256 != hex.EncodeToString(statusSum[:]) {
		t.Fatalf("status section mismatch: %+v", m.Sections[1])
	}
}

func TestWriteBundleRefusalsP39(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "refused.tar.gz")
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	neverSensitive := func(string) bool { return false }

	if _, err := Write(outPath, "1.0.3", now, nil, neverSensitive); err == nil {
		t.Fatal("Write with nil assembler succeeded")
	}
	a := NewAssembler()
	if _, err := Write("   ", "1.0.3", now, a, neverSensitive); err == nil {
		t.Fatal("Write with blank outPath succeeded")
	}
	if _, err := Write(outPath, "1.0.3", now, a, nil); err == nil {
		t.Fatal("Write with nil containsSensitive succeeded")
	}

	if err := a.Add("logs/engine.log", "engine", []byte("leaked=MARKER_VALUE\n"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(outPath, "1.0.3", now, a, func(s string) bool {
		return strings.Contains(s, "MARKER_VALUE")
	}); err == nil {
		t.Fatal("Write with sensitive content succeeded")
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("refused bundle output should not exist, stat err = %v", err)
	}
}

func TestGuardTextAndExactSecretReferenceP39(t *testing.T) {
	raw := []byte("KEY=env:VALID_ENV_1\n")
	if got := GuardText("logs/engine.log", raw); got != string(raw) {
		t.Fatalf("GuardText(non-config) altered text: %q", got)
	}

	cfg := strings.Join([]string{
		"# comment=env:VALID_ENV_1",
		"A=env:VALID_ENV_1\r",
		`B="file:/etc/olivares/key"`,
		"C='store:primary-key'",
		"D=<redacted>",
		"E=[REDACTED]",
		"F=[redacted:bearer]",
		"G=plain-value",
		"NO_EQUALS_LINE",
	}, "\n")
	got := GuardText("config/effective.txt", []byte(cfg))
	want := strings.Join([]string{
		"# comment=env:VALID_ENV_1",
		"A=x\r",
		"B=x",
		"C=x",
		"D=x",
		"E=x",
		"F=x",
		"G=plain-value",
		"NO_EQUALS_LINE",
	}, "\n")
	if got != want {
		t.Fatalf("GuardText(config/effective.txt) =\n%q\nwant:\n%q", got, want)
	}

	validRefs := []string{
		"env:OLIVARES_TOKEN",
		"env:_PRIVATE_1",
		`"env:QUOTED_VAR"`,
		`'file:/run/secrets/db'`,
		"store:signing-key",
	}
	for _, v := range validRefs {
		if !IsExactSecretReference(v) {
			t.Errorf("IsExactSecretReference(%q) = false, want true", v)
		}
	}

	invalidRefs := []string{
		"",
		"   ",
		"env:",
		"env:1STARTS_WITH_DIGIT",
		"env:HAS-DASH",
		"env:HAS SPACE",
		"unknown:locator",
		"db://user:pass@localhost/app",
		"plain-text",
	}
	for _, v := range invalidRefs {
		if IsExactSecretReference(v) {
			t.Errorf("IsExactSecretReference(%q) = true, want false", v)
		}
	}
}

func TestReadInputBoundsP39(t *testing.T) {
	if _, err := ReadInput(nil, 16); err == nil {
		t.Fatal("ReadInput(nil) succeeded, want error")
	}

	got, err := ReadInput(bytes.NewReader(nil), 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("ReadInput(empty, 0) = (%q, %v), want (\"\", nil)", got, err)
	}

	exact := []byte("0123456789")
	got, err = ReadInput(bytes.NewReader(exact), int64(len(exact)))
	if err != nil || !bytes.Equal(got, exact) {
		t.Fatalf("ReadInput(exact) = (%q, %v), want (%q, nil)", got, err, exact)
	}

	if _, err := ReadInput(bytes.NewReader(exact), int64(len(exact)-1)); err == nil {
		t.Fatal("ReadInput(over limit) succeeded, want error")
	}
}
