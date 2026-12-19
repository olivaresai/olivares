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
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCleanPathAndSafeJoin(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{in: "config/effective.txt", want: "config/effective.txt"},
		{in: "manifest.json", want: "manifest.json"},
		{in: "verify/a/b.json", want: "verify/a/b.json"},
		{in: `config\effective.txt`, want: "config/effective.txt"},
	}
	root := t.TempDir()
	absRoot, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range valid {
		got, err := cleanPath(tc.in)
		if err != nil {
			t.Fatalf("cleanPath(%q) unexpected err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("cleanPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
		joined, err := safeJoin(root, tc.in)
		if err != nil {
			t.Fatalf("safeJoin(%q, %q) unexpected err: %v", root, tc.in, err)
		}
		if !strings.HasPrefix(joined, absRoot+string(os.PathSeparator)) {
			t.Fatalf("safeJoin(%q, %q) = %q, expected under %q", root, tc.in, joined, absRoot)
		}
	}

	unsafe := []string{
		"",
		".",
		"..",
		"../secret.txt",
		"config/../../etc/passwd",
		"config/../effective.txt",
		"/etc/passwd",
		"/config/effective.txt",
		`\etc\passwd`,
		`..\secret.txt`,
		`config\..\..\etc\passwd`,
		"./config/effective.txt",
		"config/./effective.txt",
		"config//effective.txt",
		"config/effective.txt/",
		"config/\x00effective.txt",
	}
	for _, bad := range unsafe {
		if got, err := cleanPath(bad); err == nil {
			t.Errorf("cleanPath(%q) = %q, nil; want error", bad, got)
		}
		if got, err := safeJoin(root, bad); err == nil {
			t.Errorf("safeJoin(%q, %q) = %q, nil; want error", root, bad, got)
		}
	}
}

func TestPathAllowed(t *testing.T) {
	allowed := []string{
		"config/effective.txt",
		"status/status.json",
		"logs/engine.log",
		"manifests/schema.json",
		"secrets/inventory.txt",
		"manifests/dr-latest.json",
		"manifests/dr-2026-12-14.json",
		"verify/audit.json",
		"verify/nested/check.json",
	}
	for _, p := range allowed {
		if !pathAllowed(p) {
			t.Errorf("pathAllowed(%q) = false, want true", p)
		}
	}

	denied := []string{
		"",
		"manifest.json",
		"verify/.json",
		"verify/audit.txt",
		"manifests/dr-latest.txt",
		"manifests/other.json",
		"keys/signing.key",
		"db/olivares.sqlite",
		"config/secrets.txt",
		"../config/effective.txt",
		"/etc/shadow",
	}
	for _, p := range denied {
		if pathAllowed(p) {
			t.Errorf("pathAllowed(%q) = true, want false", p)
		}
	}
}

func TestAssemblerValidationAndOrdering(t *testing.T) {
	var nilAssembler *Assembler
	if err := nilAssembler.Add("logs/engine.log", "test", []byte("ok"), 0); err == nil {
		t.Fatal("nil Assembler.Add succeeded, want error")
	}
	if paths := nilAssembler.Paths(); len(paths) != 0 {
		t.Fatalf("nil Assembler.Paths() = %v, want empty", paths)
	}

	a := NewAssembler()
	if err := a.Add("../etc/passwd", "test", []byte("x"), 0); err == nil {
		t.Fatal("traversal path accepted")
	}
	if err := a.Add("/config/effective.txt", "test", []byte("x"), 0); err == nil {
		t.Fatal("absolute path accepted")
	}
	if err := a.Add("manifest.json", "test", []byte("{}"), 0); err == nil {
		t.Fatal("reserved manifest.json accepted by Add")
	}
	if err := a.Add("keys/private.pem", "test", []byte("x"), 0); err == nil {
		t.Fatal("non-allowlisted path accepted")
	}
	if err := a.Add("logs/engine.log", "test", []byte("x"), -1); err == nil {
		t.Fatal("negative redaction count accepted")
	}

	raw := []byte("line-1\n")
	if err := a.Add("status/status.json", "engine", []byte(`{"ok":true}`), 0); err != nil {
		t.Fatalf("Add status: %v", err)
	}
	if err := a.Add("logs/engine.log", "journal", raw, 2); err != nil {
		t.Fatalf("Add logs: %v", err)
	}
	// Mutating caller's slice must not affect stored payload.
	raw[0] = 'X'
	if got := string(a.entries["logs/engine.log"].data); got != "line-1\n" {
		t.Fatalf("stored data mutated through caller slice: %q", got)
	}
	if err := a.Add("logs/engine.log", "journal", []byte("dup"), 0); err == nil {
		t.Fatal("duplicate path accepted")
	}

	wantPaths := []string{"logs/engine.log", "status/status.json"}
	if got := a.Paths(); !slices.Equal(got, wantPaths) {
		t.Fatalf("Paths() = %v, want %v", got, wantPaths)
	}
}

func TestIsExactSecretReferenceAndRedactionMarker(t *testing.T) {
	validRefs := []string{
		"env:OPENAI_API_KEY",
		"env:_PRIVATE_2",
		`"env:OPENAI_API_KEY"`,
		`'env:OPENAI_API_KEY'`,
		"file:/run/secrets/olivares.key",
		"store:prod-api-key",
		"db:prod-api-key",
		"vault:secret/data/app#token",
		"aws-secretsmanager:prod/olivares",
		"gcp-secretmanager:proj/secret",
		"azure-keyvault:vault/secret",
		"infisical:prod/token",
		"k8s-secret:ns/name/key",
	}
	for _, v := range validRefs {
		if !IsExactSecretReference(v) {
			t.Errorf("IsExactSecretReference(%q) = false, want true", v)
		}
	}

	invalidRefs := []string{
		"",
		"   ",
		"sk-raw-secret-value",
		"env:",
		"env:123INVALID",
		"env:BAD-NAME",
		"env:HAS SPACE",
		" env:OPENAI_API_KEY",
		"file:/run/secret ",
		"unknown:some/locator",
		"https://user:pass@example.com/path",
		"db://user:pass@db.example.com/olivares",
		"file:/tmp/a token=leaked",
	}
	for _, v := range invalidRefs {
		if IsExactSecretReference(v) {
			t.Errorf("IsExactSecretReference(%q) = true, want false", v)
		}
	}

	validMarkers := []string{
		"<redacted>",
		"[redacted]",
		"[REDACTED]",
		"[redacted:secret]",
		`"<redacted>"`,
		`'[REDACTED:PII]'`,
		"  <redacted>  ",
	}
	for _, v := range validMarkers {
		if !isRedactionMarker(v) {
			t.Errorf("isRedactionMarker(%q) = false, want true", v)
		}
	}

	invalidMarkers := []string{
		"",
		"redacted",
		"<redacted> trailing",
		"[redacted:unclosed",
		"actual-secret-value",
	}
	for _, v := range invalidMarkers {
		if isRedactionMarker(v) {
			t.Errorf("isRedactionMarker(%q) = true, want false", v)
		}
	}
}

func TestGuardText(t *testing.T) {
	t.Run("non-effective-config entries are returned verbatim", func(t *testing.T) {
		in := []byte("API_KEY=env:OPENAI_API_KEY\nTOKEN=<redacted>\n")
		if got := GuardText("logs/engine.log", in); got != string(in) {
			t.Fatalf("GuardText mutated non-config entry:\n got: %q\nwant: %q", got, string(in))
		}
	})

	t.Run("effective config blinds exact refs and redaction markers only", func(t *testing.T) {
		in := strings.Join([]string{
			"# API_KEY=env:OPENAI_API_KEY",
			"API_KEY=env:OPENAI_API_KEY",
			`FILE_KEY="file:/run/secrets/key"`,
			"DB_PASS=<redacted>",
			"PII_FIELD=[REDACTED:email]",
			"RAW_SECRET=sk-unredacted-value",
			"PLAIN_HOST=127.0.0.1",
		}, "\n") + "\nCRLF_REF=file:/run/secret\r\nTAIL_REF=store:my-secret"

		want := strings.Join([]string{
			"# API_KEY=env:OPENAI_API_KEY",
			"API_KEY=x",
			"FILE_KEY=x",
			"DB_PASS=x",
			"PII_FIELD=x",
			"RAW_SECRET=sk-unredacted-value",
			"PLAIN_HOST=127.0.0.1",
		}, "\n") + "\nCRLF_REF=x\r\nTAIL_REF=x"

		if got := GuardText("config/effective.txt", []byte(in)); got != want {
			t.Fatalf("GuardText mismatch:\n got: %q\nwant: %q", got, want)
		}
	})
}

func TestWriteTarArchiveDeterminismAndGuards(t *testing.T) {
	createdAt := time.Date(2026, 12, 14, 15, 30, 0, 0, time.UTC)

	t.Run("input validation errors", func(t *testing.T) {
		a := NewAssembler()
		outPath := filepath.Join(t.TempDir(), "bundle.tar.gz")
		guard := func(string) bool { return false }

		if _, err := Write(outPath, "1.0.3", createdAt, nil, guard); err == nil {
			t.Error("expected error for nil assembler")
		}
		if _, err := Write("   ", "1.0.3", createdAt, a, guard); err == nil {
			t.Error("expected error for empty output path")
		}
		if _, err := Write(outPath, "1.0.3", createdAt, a, nil); err == nil {
			t.Error("expected error for nil sensitive-content guard")
		}
	})

	t.Run("unredacted secret aborts write without leaving files", func(t *testing.T) {
		dir := t.TempDir()
		outPath := filepath.Join(dir, "bundle.tar.gz")
		a := NewAssembler()
		if err := a.Add("config/effective.txt", "config", []byte("API_KEY=sk-live-leak\n"), 0); err != nil {
			t.Fatal(err)
		}
		guard := func(s string) bool { return strings.Contains(s, "sk-live-") }
		if _, err := Write(outPath, "1.0.3", createdAt, a, guard); err == nil {
			t.Fatal("Write succeeded despite unredacted secret")
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected clean output directory on refusal, found %d files", len(entries))
		}
	})

	t.Run("writes deterministic 0600 tar.gz with verified manifest", func(t *testing.T) {
		dir := t.TempDir()
		out1 := filepath.Join(dir, "bundle1.tar.gz")
		out2 := filepath.Join(dir, "bundle2.tar.gz")

		buildAssembler := func() *Assembler {
			a := NewAssembler()
			if err := a.Add("status/status.json", "status", []byte(`{"state":"ok"}`+"\n"), 0); err != nil {
				t.Fatal(err)
			}
			if err := a.Add("config/effective.txt", "config", []byte("API_KEY=env:OPENAI_API_KEY\nSECRET=<redacted>\n"), 1); err != nil {
				t.Fatal(err)
			}
			if err := a.Add("logs/engine.log", "journal", []byte("boot ok [redacted]\n"), 3); err != nil {
				t.Fatal(err)
			}
			if err := a.Add("verify/check.json", "verify", []byte(`{"passed":true}`+"\n"), 0); err != nil {
				t.Fatal(err)
			}
			if err := a.Add("manifests/dr-01.json", "dr", []byte(`{"ok":true}`+"\n"), 0); err != nil {
				t.Fatal(err)
			}
			return a
		}

		// Guard rejects "OPENAI_API_KEY" if not blinded by GuardText.
		guard := func(s string) bool { return strings.Contains(s, "OPENAI_API_KEY") }

		digest1, err := Write(out1, "1.0.3", createdAt, buildAssembler(), guard)
		if err != nil {
			t.Fatalf("Write 1: %v", err)
		}
		digest2, err := Write(out2, "1.0.3", createdAt, buildAssembler(), guard)
		if err != nil {
			t.Fatalf("Write 2: %v", err)
		}
		if digest1 != digest2 {
			t.Fatalf("manifest digests differ: %s vs %s", digest1, digest2)
		}

		b1, err := os.ReadFile(out1)
		if err != nil {
			t.Fatal(err)
		}
		b2, err := os.ReadFile(out2)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatal("identical bundle writes produced non-deterministic tar.gz bytes")
		}

		info, err := os.Stat(out1)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("archive permissions = %o, want 0600", mode)
		}

		gzr, err := gzip.NewReader(bytes.NewReader(b1))
		if err != nil {
			t.Fatalf("gzip reader: %v", err)
		}
		defer gzr.Close()
		tr := tar.NewReader(gzr)

		var gotNames []string
		files := map[string][]byte{}
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("tar next: %v", err)
			}
			if hdr.Typeflag != tar.TypeReg {
				t.Fatalf("entry %q typeflag = %v, want TypeReg (no symlinks/links)", hdr.Name, hdr.Typeflag)
			}
			if hdr.Mode != 0o600 {
				t.Fatalf("entry %q mode = %o, want 0600", hdr.Name, hdr.Mode)
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				t.Fatalf("read entry %q: %v", hdr.Name, err)
			}
			gotNames = append(gotNames, hdr.Name)
			files[hdr.Name] = data
		}

		wantNames := []string{
			"config/effective.txt",
			"logs/engine.log",
			"manifest.json",
			"manifests/dr-01.json",
			"status/status.json",
			"verify/check.json",
		}
		if !slices.Equal(gotNames, wantNames) {
			t.Fatalf("archive order = %v, want %v", gotNames, wantNames)
		}

		manifestBytes := files["manifest.json"]
		sum := sha256.Sum256(manifestBytes)
		if gotDigest := hex.EncodeToString(sum[:]); gotDigest != digest1 {
			t.Fatalf("returned digest = %s, manifest.json sha256 = %s", digest1, gotDigest)
		}

		var m Manifest
		if err := json.Unmarshal(manifestBytes, &m); err != nil {
			t.Fatalf("unmarshal manifest: %v", err)
		}
		if m.ToolVersion != ToolVersion || m.OlivaresVersion != "1.0.3" || m.CreatedAt != "2026-12-14T15:30:00Z" || m.Notice != Notice {
			t.Fatalf("unexpected manifest header: %#v", m)
		}
		if m.Redaction.TotalRedactions != 4 || m.Redaction.SectionsScrubbed != 2 {
			t.Fatalf("unexpected redaction summary: %#v", m.Redaction)
		}
		if len(m.Sections) != 5 {
			t.Fatalf("len(Sections) = %d, want 5", len(m.Sections))
		}
		for _, sec := range m.Sections {
			raw, ok := files[sec.Path]
			if !ok {
				t.Fatalf("manifest section %q missing from tar", sec.Path)
			}
			secSum := sha256.Sum256(raw)
			if sec.Bytes != len(raw) || sec.SHA256 != hex.EncodeToString(secSum[:]) {
				t.Fatalf("manifest integrity mismatch for %q: %#v", sec.Path, sec)
			}
		}
	})
}

func TestWriteTarBytesValidation(t *testing.T) {
	if err := writeTarBytes(nil, "manifest.json", nil); err == nil {
		t.Fatal("expected error for nil tar writer")
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := writeTarBytes(tw, "../escape", []byte("x")); err == nil {
		t.Fatal("expected error for traversal tar entry name")
	}
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestReadInput(t *testing.T) {
	if _, err := ReadInput(nil, 10); err == nil {
		t.Fatal("ReadInput(nil) succeeded, want error")
	}
	got, err := ReadInput(strings.NewReader("hello"), 5)
	if err != nil {
		t.Fatalf("exact limit ReadInput: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("got %q, want hello", got)
	}
	if _, err := ReadInput(strings.NewReader("hello!"), 5); err == nil {
		t.Fatal("expected error when input exceeds limit by 1 byte")
	}
	boom := errors.New("boom")
	if _, err := ReadInput(failingReader{err: boom}, 10); !errors.Is(err, boom) {
		t.Fatalf("reader error = %v, want %v", err, boom)
	}
}
