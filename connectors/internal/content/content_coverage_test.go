// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package content

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

func TestValidateCredentialRefCoverage(t *testing.T) {
	tests := []struct {
		name    string
		ref     string
		wantOK  bool
		wantSub string
	}{
		{name: "whitespace_only_allowed", ref: "   \t ", wantOK: true},
		{name: "vault_scheme", ref: "vault:secret/data/app#token", wantOK: true},
		{name: "infisical_scheme", ref: "infisical:proj/prod/token", wantOK: true},
		{name: "aws_secretsmanager_scheme", ref: "aws-secretsmanager:prod/connector/key", wantOK: true},
		{name: "gcp_secretmanager_scheme", ref: "gcp-secretmanager:projects/p/secrets/s", wantOK: true},
		{name: "azure_keyvault_scheme", ref: "azure-keyvault:my" + "vault/mysecret", wantOK: true},
		{name: "k8s_secret_scheme", ref: "k8s-secret:ns/name#key", wantOK: true},
		{name: "env_scheme_uppercase", ref: "ENV:CONNECTOR_TOKEN", wantOK: true},
		{name: "file_scheme", ref: "file:/run/secrets/token", wantOK: true},
		{name: "missing_locator", ref: "vault:   ", wantOK: false, wantSub: "<scheme>:<locator>"},
		{name: "missing_colon", ref: "vault_no_colon", wantOK: false, wantSub: "<scheme>:<locator>"},
		{name: "unknown_scheme", ref: "http:example.invalid/token", wantOK: false, wantSub: "<scheme>:<locator>"},
		{name: "too_long", ref: "vault:" + strings.Repeat("a", MaxRefLen), wantOK: false, wantSub: "too long"},
		{name: "raw_secret_locator", ref: "vault:" + strings.Repeat("Ab12", 12), wantOK: false, wantSub: "raw credential"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := ValidateCredentialRef(tc.ref)
			if tc.wantOK && msg != "" {
				t.Fatalf("ValidateCredentialRef(%q) = %q, want empty", tc.ref, msg)
			}
			if !tc.wantOK {
				if msg == "" {
					t.Fatalf("ValidateCredentialRef(%q) = empty, want error containing %q", tc.ref, tc.wantSub)
				}
				if tc.wantSub != "" && !strings.Contains(msg, tc.wantSub) {
					t.Fatalf("ValidateCredentialRef(%q) = %q, want substring %q", tc.ref, msg, tc.wantSub)
				}
			}
		})
	}
}

func TestLooksLikeRawSecretCoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "short_string", in: "short_token_value", want: false},
		{name: "path_with_slash", in: "secret/data/production/very-long-connector-path-name", want: false},
		{name: "contains_space", in: strings.Repeat("a", 25) + " " + strings.Repeat("b", 25), want: false},
		{name: "high_entropy_blob_40_chars", in: strings.Repeat("aB3+", 10), want: true},
		{name: "low_token_char_ratio", in: strings.Repeat("!@#$%", 10), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := looksLikeRawSecret(tc.in); got != tc.want {
				t.Errorf("looksLikeRawSecret(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestExportFilesCoverage(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b.json", "a.json", "c.jsonl", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	t.Run("directory_filtered_and_sorted", func(t *testing.T) {
		got, err := ExportFiles(dir, ".json", ".jsonl")
		if err != nil {
			t.Fatalf("ExportFiles(dir): %v", err)
		}
		want := []string{
			filepath.Join(dir, "a.json"),
			filepath.Join(dir, "b.json"),
			filepath.Join(dir, "c.jsonl"),
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ExportFiles(dir) = %v, want %v", got, want)
		}
	})

	t.Run("single_file", func(t *testing.T) {
		single := filepath.Join(dir, "notes.txt")
		got, err := ExportFiles(single, ".json")
		if err != nil {
			t.Fatalf("ExportFiles(single): %v", err)
		}
		want := []string{single}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ExportFiles(single) = %v, want %v", got, want)
		}
	})

	t.Run("missing_path_errors", func(t *testing.T) {
		if _, err := ExportFiles(filepath.Join(dir, "does-not-exist"), ".json"); err == nil {
			t.Fatal("ExportFiles(missing) = nil error, want error")
		}
	})
}

func TestReadJSONCoverage(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "valid.json")
	if err := os.WriteFile(validPath, []byte(`{"id":"doc-1","count":3}`), 0o600); err != nil {
		t.Fatalf("write valid.json: %v", err)
	}
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"id":`), 0o600); err != nil {
		t.Fatalf("write bad.json: %v", err)
	}

	type sample struct {
		ID    string `json:"id"`
		Count int    `json:"count"`
	}

	t.Run("valid_json", func(t *testing.T) {
		var got sample
		if err := ReadJSON(validPath, &got); err != nil {
			t.Fatalf("ReadJSON(valid): %v", err)
		}
		if got.ID != "doc-1" || got.Count != 3 {
			t.Fatalf("ReadJSON(valid) = %+v", got)
		}
	})

	t.Run("malformed_json", func(t *testing.T) {
		var got sample
		if err := ReadJSON(badPath, &got); err == nil {
			t.Fatal("ReadJSON(bad) = nil error, want unmarshal error")
		}
	})

	t.Run("missing_file", func(t *testing.T) {
		var got sample
		if err := ReadJSON(filepath.Join(dir, "missing.json"), &got); err == nil {
			t.Fatal("ReadJSON(missing) = nil error, want open error")
		}
	})
}

func TestTruncateCoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{name: "empty", in: "", n: 5, want: ""},
		{name: "shorter_than_limit", in: "hello", n: 10, want: "hello"},
		{name: "exact_limit", in: "hello", n: 5, want: "hello"},
		{name: "ascii_truncated", in: "abcdefgh", n: 4, want: "abcd"},
		{name: "multibyte_rune_safe_fit", in: "αβγ", n: 3, want: "αβγ"},
		{name: "multibyte_rune_safe_cut", in: "αβγδε", n: 2, want: "αβ"},
		{name: "zero_limit", in: "hello", n: 0, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Truncate(tc.in, tc.n); got != tc.want {
				t.Errorf("Truncate(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
			}
		})
	}
}

func TestCleanACLCoverage(t *testing.T) {
	t.Run("trim_dedupe_and_skip_empty", func(t *testing.T) {
		in := []string{"  group:eng ", "", "   ", "group:eng", "space:ops", " space:ops\t"}
		got := CleanACL(in)
		want := []string{"group:eng", "space:ops"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("CleanACL = %v, want %v", got, want)
		}
	})

	t.Run("truncates_overlong_entry", func(t *testing.T) {
		longEntry := strings.Repeat("x", MaxRefLen+25)
		got := CleanACL([]string{longEntry})
		if len(got) != 1 || len(got[0]) != MaxRefLen {
			t.Fatalf("CleanACL overlong len = %d (entry len %d), want 1 (%d)", len(got), len(got[0]), MaxRefLen)
		}
	})

	t.Run("caps_at_max_entries", func(t *testing.T) {
		in := make([]string, 0, MaxACLEntries+20)
		for i := 0; i < MaxACLEntries+20; i++ {
			in = append(in, "group:"+zeroPad(i))
		}
		got := CleanACL(in)
		if len(got) != MaxACLEntries {
			t.Fatalf("CleanACL capped len = %d, want %d", len(got), MaxACLEntries)
		}
	})
}

func TestStoreEdgeCasesCoverage(t *testing.T) {
	var empty Store
	if empty.Len() != 0 {
		t.Fatalf("empty.Len() = %d, want 0", empty.Len())
	}
	refs, next, err := empty.List("")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("empty.List(\"\") = (%v, %q, %v), want empty nil", refs, next, err)
	}
	if _, err := empty.Fetch("any"); err != ErrNotFound {
		t.Fatalf("empty.Fetch = %v, want ErrNotFound", err)
	}

	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	var st Store
	st.SetDocs([]contentsource.Document{
		{DocID: "doc-c", Title: "C", ModifiedAt: t1},
		{DocID: "doc-a", Title: "A-old", ModifiedAt: t1},
		{DocID: "doc-b", Title: "B", ModifiedAt: t1},
		{DocID: "doc-a", Title: "A-new", ModifiedAt: t2},
	})
	if st.Len() != 4 {
		t.Fatalf("st.Len() = %d, want 4", st.Len())
	}

	gotA, err := st.Fetch("doc-a")
	if err != nil {
		t.Fatalf("Fetch(doc-a): %v", err)
	}
	if gotA.Title != "A-new" {
		t.Fatalf("duplicate DocID winner title = %q, want %q", gotA.Title, "A-new")
	}

	if _, _, err := st.List("-1"); err != errBadCursor {
		t.Fatalf("List(\"-1\") err = %v, want errBadCursor", err)
	}
	refs, next, err = st.List("999")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("List(\"999\") = (%v, %q, %v), want empty nil", refs, next, err)
	}
}
