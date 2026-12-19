// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package content

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

func TestValidateCredentialRefSchemesAndBoundsP59(t *testing.T) {
	validSchemes := []string{
		"vault:secret/data/app#token",
		"INFISICAL:prod/knowledge/key",
		"aws-secretsmanager:prod/connector/creds",
		"gcp-secretmanager:proj" + "ects/p/secrets/s/versions/latest",
		"azure-keyvault:my" + "vault/secrets/conn",
		"k8s-secret:ns/secret#key",
		"env:CONNECTOR_TOKEN",
		"file:/run/secrets/token",
		"  vault:secret/path  ",
		"",
		"   ",
	}
	for _, ref := range validSchemes {
		if msg := ValidateCredentialRef(ref); msg != "" {
			t.Errorf("ValidateCredentialRef(%q) = %q, want empty", ref, msg)
		}
	}

	tooLong := "vault:" + strings.Repeat("a/", MaxRefLen)
	if msg := ValidateCredentialRef(tooLong); msg != "credential_ref too long" {
		t.Errorf("ValidateCredentialRef(tooLong) = %q, want too long error", msg)
	}

	invalidRefs := []string{
		"vault:",
		"vault:   ",
		"http:example.com/secret",
		"noseparator",
		"env:" + strings.Repeat("A", 40),
	}
	for _, ref := range invalidRefs {
		if msg := ValidateCredentialRef(ref); msg == "" {
			t.Errorf("ValidateCredentialRef(%q) = empty, want error", ref)
		}
	}
}

func TestLooksLikeRawSecretHeuristicsP59(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"short 39 chars", strings.Repeat("a", 39), false},
		{"40 chars with slash path", strings.Repeat("a", 20) + "/" + strings.Repeat("b", 20), false},
		{"40 chars with space", strings.Repeat("a", 20) + " " + strings.Repeat("b", 20), false},
		{"40 chars high entropy base64ish", "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789+_=-", true},
		{"40 chars mostly punctuation", strings.Repeat("!@#$.", 9), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := looksLikeRawSecret(tc.in); got != tc.want {
				t.Errorf("looksLikeRawSecret(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestTruncateAndCleanACLP59(t *testing.T) {
	if got := Truncate("hello", 10); got != "hello" {
		t.Errorf("Truncate short = %q, want hello", got)
	}
	// Multi-byte UTF-8: 4 runes, 12 bytes. Byte length > 5, rune length <= 5.
	utf8Str := "日本語の"
	if got := Truncate(utf8Str, 5); got != utf8Str {
		t.Errorf("Truncate rune-fit = %q, want %q", got, utf8Str)
	}
	if got := Truncate(utf8Str, 2); got != "日本" {
		t.Errorf("Truncate rune-cut = %q, want 日本", got)
	}

	longRef := strings.Repeat("x", MaxRefLen+25)
	raw := []string{"", "   ", "group:eng", " group:eng ", "group:sec", longRef}
	cleaned := CleanACL(raw)
	if len(cleaned) != 3 {
		t.Fatalf("CleanACL len = %d, want 3: %v", len(cleaned), cleaned)
	}
	if cleaned[0] != "group:eng" || cleaned[1] != "group:sec" {
		t.Errorf("CleanACL order/values = %v", cleaned[:2])
	}
	if len(cleaned[2]) != MaxRefLen {
		t.Errorf("CleanACL truncated len = %d, want %d", len(cleaned[2]), MaxRefLen)
	}

	many := make([]string, 0, MaxACLEntries+20)
	for i := 0; i < MaxACLEntries+20; i++ {
		many = append(many, "role:"+zeroPad(i))
	}
	capped := CleanACL(many)
	if len(capped) != MaxACLEntries {
		t.Fatalf("CleanACL cap len = %d, want %d", len(capped), MaxACLEntries)
	}
}

func TestExportFilesAndReadJSONP59(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	fileB := filepath.Join(dir, "b.json")
	fileA := filepath.Join(dir, "a.ndjson")
	fileSkip := filepath.Join(dir, "ignore.txt")
	if err := os.WriteFile(fileB, []byte(`{"name":"beta"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileA, []byte(`{"name":"alpha"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileSkip, []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}

	single, err := ExportFiles(fileB, ".json")
	if err != nil || len(single) != 1 || single[0] != fileB {
		t.Fatalf("ExportFiles(single) = %v, %v", single, err)
	}

	listed, err := ExportFiles(dir, ".json", ".ndjson")
	if err != nil {
		t.Fatalf("ExportFiles(dir): %v", err)
	}
	if len(listed) != 2 || listed[0] != fileA || listed[1] != fileB {
		t.Fatalf("ExportFiles(dir) = %v, want [%s %s]", listed, fileA, fileB)
	}

	if _, err := ExportFiles(filepath.Join(dir, "missing"), ".json"); err == nil {
		t.Fatal("ExportFiles(missing) expected error")
	}

	var parsed struct {
		Name string `json:"name"`
	}
	if err := ReadJSON(fileB, &parsed); err != nil || parsed.Name != "beta" {
		t.Fatalf("ReadJSON valid = %+v, err=%v", parsed, err)
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(badPath, &parsed); err == nil {
		t.Fatal("ReadJSON malformed expected error")
	}

	if err := ReadJSON(filepath.Join(dir, "nope.json"), &parsed); err == nil {
		t.Fatal("ReadJSON missing expected error")
	}

	oversizePath := filepath.Join(dir, "huge.json")
	f, err := os.Create(oversizePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxExportBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(oversizePath, &parsed); !errors.Is(err, ErrExportTooLarge) {
		t.Fatalf("ReadJSON oversize = %v, want ErrExportTooLarge", err)
	}
}

func TestStoreEdgeCasesP59(t *testing.T) {
	var st Store
	if st.Len() != 0 {
		t.Fatalf("empty Store.Len() = %d", st.Len())
	}
	refs, next, err := st.List("")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("empty Store.List() = %v, %q, %v", refs, next, err)
	}
	if _, err := st.Fetch("any"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty Store.Fetch() = %v, want ErrNotFound", err)
	}

	if _, _, err := st.List("-1"); !errors.Is(err, errBadCursor) {
		t.Fatalf("negative cursor err = %v, want errBadCursor", err)
	}
	if errBadCursor.Error() == "" || ErrNotFound.Error() == "" {
		t.Fatal("lookupError.Error() must be non-empty")
	}

	ts := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	st.SetDocs([]contentsource.Document{
		{DocID: "doc-b", Title: "B", ContentType: "text/plain", ModifiedAt: ts},
		{DocID: "doc-a", Title: "A1", ContentType: "text/markdown", ModifiedAt: ts},
		{DocID: "doc-a", Title: "A2", ContentType: "text/markdown", ModifiedAt: ts},
	})
	if st.Len() != 3 {
		t.Fatalf("Store.Len() = %d, want 3", st.Len())
	}
	refs, next, err = st.List("")
	if err != nil || next != "" || len(refs) != 3 {
		t.Fatalf("Store.List() = %d, next=%q, err=%v", len(refs), next, err)
	}
	if refs[0].DocID != "doc-a" || refs[2].DocID != "doc-b" {
		t.Errorf("Store.List() order = %+v", refs)
	}
	// Cursor past end returns empty slice and no error.
	past, nextPast, err := st.List("99")
	if err != nil || len(past) != 0 || nextPast != "" {
		t.Fatalf("Store.List(99) = %v, %q, %v", past, nextPast, err)
	}
	gotA, err := st.Fetch("doc-a")
	if err != nil || gotA.DocID != "doc-a" {
		t.Fatalf("Fetch(doc-a) = %+v, err=%v", gotA, err)
	}
}
