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

func TestAssemblerAddAndPathsP35(t *testing.T) {
	var nilA *Assembler
	if err := nilA.Add("status/status.json", "status", []byte("{}"), 0); err == nil {
		t.Fatalf("nil assembler Add should fail")
	}
	if got := nilA.Paths(); len(got) != 0 {
		t.Fatalf("nil assembler Paths = %v, want empty", got)
	}

	a := NewAssembler()
	payload := []byte("hello")
	if err := a.Add("status/status.json", "engine-status", payload, 0); err != nil {
		t.Fatalf("Add status/status.json: %v", err)
	}
	// Mutating caller slice must not mutate stored entry bytes.
	payload[0] = 'X'
	if string(a.entries["status/status.json"].data) != "hello" {
		t.Fatalf("Assembler.Add did not copy input bytes")
	}
	if err := a.Add("config/effective.txt", "effective-config", []byte("PORT=8080\n"), 2); err != nil {
		t.Fatalf("Add config/effective.txt: %v", err)
	}
	if err := a.Add("manifests/dr-2026.json", "dr", []byte("{}"), 0); err != nil {
		t.Fatalf("Add manifests/dr-2026.json: %v", err)
	}
	if err := a.Add("verify/audit.json", "verify", []byte("{}"), 1); err != nil {
		t.Fatalf("Add verify/audit.json: %v", err)
	}

	wantPaths := []string{
		"config/effective.txt",
		"manifests/dr-2026.json",
		"status/status.json",
		"verify/audit.json",
	}
	if got := a.Paths(); !reflect.DeepEqual(got, wantPaths) {
		t.Fatalf("Paths() = %v, want %v", got, wantPaths)
	}

	// Reject duplicate, negative redactions, non-allowlisted, and unsafe paths.
	if err := a.Add("status/status.json", "dup", []byte("{}"), 0); err == nil {
		t.Errorf("duplicate path should fail")
	}
	if err := a.Add("logs/engine.log", "logs", []byte("ok"), -1); err == nil {
		t.Errorf("negative redactions should fail")
	}
	if err := a.Add("arbitrary/file.txt", "bad", []byte("x"), 0); err == nil {
		t.Errorf("disallowed path should fail")
	}
	if err := a.Add("../status/status.json", "bad", []byte("x"), 0); err == nil {
		t.Errorf("traversal path should fail")
	}
}

func TestPathAllowedCleanPathAndSafeJoinP35(t *testing.T) {
	allowed := []string{
		"config/effective.txt",
		"status/status.json",
		"logs/engine.log",
		"manifests/schema.json",
		"secrets/inventory.txt",
		"manifests/dr-daily.json",
		"verify/check.json",
	}
	for _, p := range allowed {
		if !pathAllowed(p) {
			t.Errorf("pathAllowed(%q) = false, want true", p)
		}
	}

	disallowed := []string{
		"manifest.json",
		"manifests/other.json",
		"verify/.json",
		"verify/check.txt",
		"secrets/keys.pem",
	}
	for _, p := range disallowed {
		if pathAllowed(p) {
			t.Errorf("pathAllowed(%q) = true, want false", p)
		}
	}

	for _, bad := range []string{"", "a\x00b", "/abs/path", ".", "..", "../escape", "a//b", "a/./b"} {
		if _, err := cleanPath(bad); err == nil {
			t.Errorf("cleanPath(%q) succeeded, want error", bad)
		}
	}
	clean, err := cleanPath(`status\status.json`)
	if err != nil || clean != "status/status.json" {
		t.Fatalf("cleanPath backslash = (%q, %v), want (status/status.json, nil)", clean, err)
	}

	root := t.TempDir()
	joined, err := safeJoin(root, "status/status.json")
	if err != nil || !strings.HasPrefix(joined, root+string(os.PathSeparator)) {
		t.Fatalf("safeJoin valid = (%q, %v)", joined, err)
	}
	if _, err := safeJoin(root, "../outside"); err == nil {
		t.Fatalf("safeJoin traversal should fail")
	}
}

func TestGuardTextAndSecretReferenceP35(t *testing.T) {
	// Non-effective-config paths are returned verbatim.
	rawLog := []byte("API_KEY=env:MY_API_KEY\n")
	if got := GuardText("logs/engine.log", rawLog); got != string(rawLog) {
		t.Fatalf("GuardText non-config changed text: %q", got)
	}

	cfg := strings.Join([]string{
		"# COMMENT=env:IGNORED",
		"PLAIN=value",
		"ENV_REF=env:APP_TOKEN_1",
		`QUOTED_FILE="file:/run/secrets/db_pass"`,
		"STORE_REF='store:primary/key'",
		"REDACTED_1=<REDACTED>",
		"REDACTED_2=[redacted:api-key]",
		"BAD_ENV=env:123INVALID",
		"CRLF_REF=env:OK_NAME\r",
	}, "\n") + "\n"
	guarded := GuardText("config/effective.txt", []byte(cfg))
	for _, mustContain := range []string{
		"# COMMENT=env:IGNORED\n",
		"PLAIN=value\n",
		"ENV_REF=x\n",
		"QUOTED_FILE=x\n",
		"STORE_REF=x\n",
		"REDACTED_1=x\n",
		"REDACTED_2=x\n",
		"BAD_ENV=env:123INVALID\n",
		"CRLF_REF=x\r\n",
	} {
		if !strings.Contains(guarded, mustContain) {
			t.Errorf("GuardText missing %q in:\n%s", mustContain, guarded)
		}
	}

	if !IsExactSecretReference("env:_VALID_9") {
		t.Errorf("expected valid POSIX env reference")
	}
	if !IsExactSecretReference("file:/etc/olivares/key") {
		t.Errorf("expected valid file reference")
	}
	for _, bad := range []string{"", "env:", "env:9BAD", "env:HAS SPACE", "env:BAD-CHAR", "notaref", "unknown:abc"} {
		if IsExactSecretReference(bad) {
			t.Errorf("IsExactSecretReference(%q) = true, want false", bad)
		}
	}
}

func TestReadInputBoundsP35(t *testing.T) {
	if _, err := ReadInput(nil, 16); err == nil {
		t.Fatalf("ReadInput(nil) should fail")
	}
	exact, err := ReadInput(strings.NewReader("12345"), 5)
	if err != nil || string(exact) != "12345" {
		t.Fatalf("ReadInput exact = (%q, %v), want (12345, nil)", string(exact), err)
	}
	if _, err := ReadInput(strings.NewReader("123456"), 5); err == nil {
		t.Fatalf("ReadInput over limit should fail")
	}
}

func TestWriteArchiveAndManifestIntegrityP35(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "bundle.tar.gz")
	now := time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC)

	// Guard validation errors.
	if _, err := Write(outPath, "1.0.0", now, nil, func(string) bool { return false }); err == nil {
		t.Errorf("Write with nil assembler should fail")
	}
	a := NewAssembler()
	if _, err := Write("   ", "1.0.0", now, a, func(string) bool { return false }); err == nil {
		t.Errorf("Write with empty outPath should fail")
	}
	if _, err := Write(outPath, "1.0.0", now, a, nil); err == nil {
		t.Errorf("Write with nil guard should fail")
	}

	if err := a.Add("config/effective.txt", "config", []byte("TOKEN=env:MY_TOKEN\nMODE=safe\n"), 1); err != nil {
		t.Fatalf("Add config: %v", err)
	}
	if err := a.Add("status/status.json", "status", []byte(`{"ok":true}`+"\n"), 0); err != nil {
		t.Fatalf("Add status: %v", err)
	}

	// Guard refusal when sensitive content is reported.
	if _, err := Write(outPath, "1.0.0", now, a, func(s string) bool { return strings.Contains(s, "MODE=safe") }); err == nil {
		t.Fatalf("Write should refuse when containsSensitive returns true")
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("failed Write must not leave output archive behind")
	}

	// Successful write: env:MY_TOKEN is blinded to x before containsSensitive runs.
	digest, err := Write(outPath, "1.0.3", now, a, func(s string) bool { return strings.Contains(s, "MY_TOKEN") })
	if err != nil {
		t.Fatalf("Write valid bundle: %v", err)
	}

	info, err := os.Stat(outPath)
	if err != nil {
		t.Fatalf("stat output archive: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("archive mode = %o, want 0600", info.Mode().Perm())
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("gzip open: %v", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var names []string
	files := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("tar read %s: %v", hdr.Name, err)
		}
		names = append(names, hdr.Name)
		files[hdr.Name] = body
	}
	wantNames := []string{"config/effective.txt", "manifest.json", "status/status.json"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("tar entry order = %v, want %v", names, wantNames)
	}

	mBytes := files["manifest.json"]
	sum := sha256.Sum256(mBytes)
	if got := hex.EncodeToString(sum[:]); got != digest {
		t.Fatalf("returned digest = %s, manifest.json sha256 = %s", digest, got)
	}
	var m Manifest
	if err := json.Unmarshal(mBytes, &m); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if m.ToolVersion != ToolVersion || m.OlivaresVersion != "1.0.3" || m.CreatedAt != "2026-06-15T12:30:00Z" || m.Notice != Notice {
		t.Fatalf("unexpected manifest header: %+v", m)
	}
	if m.Redaction.TotalRedactions != 1 || m.Redaction.SectionsScrubbed != 1 || len(m.Sections) != 2 {
		t.Fatalf("unexpected manifest summary/sections: %+v", m)
	}
}
