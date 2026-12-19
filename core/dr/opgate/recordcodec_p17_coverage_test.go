// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package opgate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p17ValidSQLiteRecordJSON(state string, keysetJSON string, journalPath string) []byte {
	var b strings.Builder
	b.WriteString(`{"format":1,"revision":2,"op_id":"op-17","state":"`)
	b.WriteString(state)
	b.WriteString(`","enrolled":true,"plan_sha256":"`)
	b.WriteString(strings.Repeat("a", 64))
	b.WriteString(`","destination":{"engine":"sqlite","canonical_path":"/var/lib/olivares","sqlite_file":"/var/lib/olivares/store.db","database":"","schema":"","system_identifier":""},"keyset":`)
	b.WriteString(keysetJSON)
	if journalPath != "" {
		b.WriteString(`,"journal_path":"`)
		b.WriteString(journalPath)
		b.WriteString(`"`)
	}
	b.WriteString(`,"observed_at":"2026-06-01T12:00:00Z"}`)
	return []byte(b.String())
}

func TestSQLiteDSNWithPragmasP17(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		dsn     string
		pragmas []string
		want    string
	}{
		{
			name:    "no pragmas leaves dsn unchanged",
			dsn:     "file:/var/lib/olivares/store.db",
			pragmas: nil,
			want:    "file:/var/lib/olivares/store.db",
		},
		{
			name:    "single pragma without existing query",
			dsn:     "file:/var/lib/olivares/store.db",
			pragmas: []string{SQLiteTempStoreMemory},
			want:    "file:/var/lib/olivares/store.db?_pragma=temp_store%282%29",
		},
		{
			name:    "multiple pragmas without existing query",
			dsn:     "file:test.db",
			pragmas: []string{"busy_timeout(5000)", "journal_mode(WAL)"},
			want:    "file:test.db?_pragma=busy_timeout%285000%29&_pragma=journal_mode%28WAL%29",
		},
		{
			name:    "appends with ampersand when query already exists",
			dsn:     "file:test.db?mode=ro",
			pragmas: []string{SQLiteTempStoreMemory, "foreign_keys(1)"},
			want:    "file:test.db?mode=ro&_pragma=temp_store%282%29&_pragma=foreign_keys%281%29",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SQLiteDSNWithPragmas(tc.dsn, tc.pragmas...)
			if got != tc.want {
				t.Fatalf("SQLiteDSNWithPragmas(%q, %v) = %q, want %q", tc.dsn, tc.pragmas, got, tc.want)
			}
		})
	}
}

func TestPostgresDestinationValidateP17(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		dest    PostgresDestination
		wantErr string
	}{
		{
			name: "valid destination",
			dest: PostgresDestination{Database: "olivares", Schema: "public", SystemIdentifier: "7391827364512345678"},
		},
		{
			name:    "empty database",
			dest:    PostgresDestination{Database: "", Schema: "public", SystemIdentifier: "1"},
			wantErr: "incomplete PostgreSQL destination",
		},
		{
			name:    "empty schema",
			dest:    PostgresDestination{Database: "olivares", Schema: "", SystemIdentifier: "1"},
			wantErr: "incomplete PostgreSQL destination",
		},
		{
			name:    "nul byte in database",
			dest:    PostgresDestination{Database: "oli\x00vares", Schema: "public", SystemIdentifier: "1"},
			wantErr: "incomplete PostgreSQL destination",
		},
		{
			name:    "nul byte in schema",
			dest:    PostgresDestination{Database: "olivares", Schema: "pub\x00lic", SystemIdentifier: "1"},
			wantErr: "incomplete PostgreSQL destination",
		},
		{
			name:    "zero system identifier",
			dest:    PostgresDestination{Database: "olivares", Schema: "public", SystemIdentifier: "0"},
			wantErr: "invalid PostgreSQL system identifier",
		},
		{
			name:    "leading zero system identifier",
			dest:    PostgresDestination{Database: "olivares", Schema: "public", SystemIdentifier: "0123"},
			wantErr: "invalid PostgreSQL system identifier",
		},
		{
			name:    "non-numeric system identifier",
			dest:    PostgresDestination{Database: "olivares", Schema: "public", SystemIdentifier: "abc"},
			wantErr: "invalid PostgreSQL system identifier",
		},
		{
			name:    "overflow uint64 system identifier",
			dest:    PostgresDestination{Database: "olivares", Schema: "public", SystemIdentifier: "99999999999999999999999"},
			wantErr: "invalid PostgreSQL system identifier",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.dest.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestDestinationValidateAndPostgresP17(t *testing.T) {
	t.Parallel()

	pgDest := Destination{
		Engine:           "postgres",
		CanonicalPath:    "/var/lib/olivares",
		Database:         "olivares",
		Schema:           "public",
		SystemIdentifier: "42",
	}
	if got := pgDest.Postgres(); got != (PostgresDestination{Database: "olivares", Schema: "public", SystemIdentifier: "42"}) {
		t.Fatalf("Postgres() = %+v", got)
	}

	cases := []struct {
		name    string
		dest    Destination
		wantErr string
	}{
		{
			name: "valid sqlite",
			dest: Destination{Engine: "sqlite", CanonicalPath: "/var/lib/olivares", SQLiteFile: "/var/lib/olivares/store.db"},
		},
		{
			name: "valid postgres",
			dest: pgDest,
		},
		{
			name:    "empty canonical path",
			dest:    Destination{Engine: "sqlite", CanonicalPath: "", SQLiteFile: "/var/lib/olivares/store.db"},
			wantErr: "no absolute destination path",
		},
		{
			name:    "relative canonical path",
			dest:    Destination{Engine: "sqlite", CanonicalPath: "rel/dir", SQLiteFile: "/var/lib/olivares/store.db"},
			wantErr: "no absolute destination path",
		},
		{
			name:    "nul byte in canonical path",
			dest:    Destination{Engine: "sqlite", CanonicalPath: "/var/lib\x00/olivares", SQLiteFile: "/var/lib/olivares/store.db"},
			wantErr: "no absolute destination path",
		},
		{
			name:    "sqlite relative target",
			dest:    Destination{Engine: "sqlite", CanonicalPath: "/var/lib/olivares", SQLiteFile: "store.db"},
			wantErr: "frozen absolute file target",
		},
		{
			name:    "sqlite nul byte target",
			dest:    Destination{Engine: "sqlite", CanonicalPath: "/var/lib/olivares", SQLiteFile: "/var/lib/olivares/store\x00.db"},
			wantErr: "frozen absolute file target",
		},
		{
			name:    "sqlite with postgres fields",
			dest:    Destination{Engine: "sqlite", CanonicalPath: "/var/lib/olivares", SQLiteFile: "/var/lib/olivares/store.db", Database: "olivares"},
			wantErr: "carries PostgreSQL fields",
		},
		{
			name:    "postgres with sqlite target",
			dest:    Destination{Engine: "postgres", CanonicalPath: "/var/lib/olivares", SQLiteFile: "/var/lib/olivares/store.db", Database: "olivares", Schema: "public", SystemIdentifier: "42"},
			wantErr: "carries a SQLite target",
		},
		{
			name:    "unsupported engine",
			dest:    Destination{Engine: "mysql", CanonicalPath: "/var/lib/olivares"},
			wantErr: "unsupported destination engine",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.dest.validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validate() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestClosedJSONP17(t *testing.T) {
	t.Parallel()

	tooDeep := strings.Repeat("[", 18) + "1" + strings.Repeat("]", 18)
	oversized := bytes.Repeat([]byte(" "), maxRecordBytes+1)

	cases := []struct {
		name    string
		raw     []byte
		wantErr string
	}{
		{name: "valid nested object and array", raw: []byte(`{"a":1,"b":[true,null,"x",{"c":2}]}`)},
		{name: "oversized payload", raw: oversized, wantErr: "invalid or oversized JSON record"},
		{name: "invalid utf8", raw: []byte{'"', 0xff, '"'}, wantErr: "invalid or oversized JSON record"},
		{name: "nesting depth exceeds limit", raw: []byte(tooDeep), wantErr: "JSON nesting exceeds"},
		{name: "duplicate top-level member", raw: []byte(`{"a":1,"a":2}`), wantErr: `duplicate JSON member "a"`},
		{name: "duplicate nested member", raw: []byte(`{"x":{"k":1,"k":2}}`), wantErr: `duplicate JSON member "k"`},
		{name: "trailing document", raw: []byte(`{"a":1}{"b":2}`), wantErr: "one JSON document and EOF"},
		{name: "truncated object", raw: []byte(`{"a":`), wantErr: "EOF"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := closedJSON(tc.raw)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("closedJSON() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestClosedObjectP17(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		raw      []byte
		required []string
		optional []string
		wantErr  string
	}{
		{
			name:     "valid with optional and null keyset",
			raw:      []byte(`{"a":"v","keyset":null,"opt":"ok"}`),
			required: []string{"a", "keyset"},
			optional: []string{"opt"},
		},
		{
			name:     "non-object array rejected",
			raw:      []byte(`[1,2]`),
			required: []string{"a"},
			wantErr:  "requires an object",
		},
		{
			name:     "empty input rejected",
			raw:      []byte("   "),
			required: []string{"a"},
			wantErr:  "requires an object",
		},
		{
			name:     "missing required member",
			raw:      []byte(`{"a":1}`),
			required: []string{"a", "b"},
			wantErr:  `required member "b" is absent`,
		},
		{
			name:     "null required non-keyset member rejected",
			raw:      []byte(`{"a":null}`),
			required: []string{"a"},
			wantErr:  `member "a" cannot be null`,
		},
		{
			name:     "null optional member rejected",
			raw:      []byte(`{"a":1,"opt":null}`),
			required: []string{"a"},
			optional: []string{"opt"},
			wantErr:  `member "opt" cannot be null`,
		},
		{
			name:     "unknown member rejected",
			raw:      []byte(`{"a":1,"extra":2}`),
			required: []string{"a"},
			wantErr:  `unknown member "extra"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			obj, err := closedObject(tc.raw, tc.required, tc.optional)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(obj) == 0 {
					t.Fatal("expected non-empty decoded map")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("closedObject() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestDecodeRecordP17(t *testing.T) {
	t.Parallel()

	validKeyset := `{"format":1,"sha256":"` + strings.Repeat("b", 64) + `","keys":[{"purpose":"master","source":"env","public_sha256":"` + strings.Repeat("c", 64) + `"}]}`

	t.Run("valid pending record with null keyset", func(t *testing.T) {
		t.Parallel()
		rec, err := decodeRecord(p17ValidSQLiteRecordJSON(StatePending, "null", ""))
		if err != nil {
			t.Fatalf("decodeRecord() error = %v", err)
		}
		if rec.OpID != "op-17" || rec.State != StatePending || !rec.Blocks() {
			t.Fatalf("unexpected record: %+v", rec)
		}
	})

	t.Run("valid complete record with keyset and journal_path", func(t *testing.T) {
		t.Parallel()
		rec, err := decodeRecord(p17ValidSQLiteRecordJSON(StateComplete, validKeyset, "/var/lib/olivares/journal"))
		if err != nil {
			t.Fatalf("decodeRecord() error = %v", err)
		}
		if rec.Blocks() || rec.JournalPath != "/var/lib/olivares/journal" || len(rec.Keyset.Keys) != 1 {
			t.Fatalf("unexpected complete record: %+v", rec)
		}
	})

	cases := []struct {
		name    string
		raw     []byte
		wantErr string
	}{
		{
			name:    "noncomplete record with non-null keyset rejected",
			raw:     p17ValidSQLiteRecordJSON(StatePending, validKeyset, ""),
			wantErr: "noncomplete keyset must be explicitly null",
		},
		{
			name:    "keyset missing required keys field",
			raw:     p17ValidSQLiteRecordJSON(StateComplete, `{"format":1,"sha256":"abc"}`, ""),
			wantErr: `required member "keys" is absent`,
		},
		{
			name:    "keyset key missing public_sha256",
			raw:     p17ValidSQLiteRecordJSON(StateComplete, `{"format":1,"sha256":"abc","keys":[{"purpose":"master","source":"env"}]}`, ""),
			wantErr: `required member "public_sha256" is absent`,
		},
		{
			name:    "keyset keys not an array",
			raw:     p17ValidSQLiteRecordJSON(StateComplete, `{"format":1,"sha256":"abc","keys":{}}`, ""),
			wantErr: "cannot unmarshal",
		},
		{
			name:    "duplicate member rejected",
			raw:     []byte(`{"format":1,"format":1}`),
			wantErr: `duplicate JSON member "format"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := decodeRecord(tc.raw); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("decodeRecord() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestRegularRecordPathAndReadRecordFileP17(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	// Absent file.
	info, err := regularRecordPath(filepath.Join(dir, "missing"))
	if err != nil || info != nil {
		t.Fatalf("regularRecordPath(missing) = (%v, %v), want (nil, nil)", info, err)
	}
	raw, exists, err := readRecordFile(filepath.Join(dir, "missing"))
	if err != nil || exists || raw != nil {
		t.Fatalf("readRecordFile(missing) = (%q, %v, %v), want (nil, false, nil)", raw, exists, err)
	}

	// Regular file.
	regPath := filepath.Join(dir, "control.json")
	payload, _ := json.Marshal(map[string]int{"format": 1})
	if err := os.WriteFile(regPath, payload, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	raw, exists, err = readRecordFile(regPath)
	if err != nil || !exists || !bytes.Equal(raw, payload) {
		t.Fatalf("readRecordFile(regular) = (%q, %v, %v), want (%q, true, nil)", raw, exists, err, payload)
	}

	// Directory is not a regular file.
	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if _, err := regularRecordPath(subDir); !errors.Is(err, ErrRecordNotRegular) {
		t.Fatalf("regularRecordPath(dir) err = %v, want ErrRecordNotRegular", err)
	}

	// Symlink is refused.
	linkPath := filepath.Join(dir, "link.json")
	if err := os.Symlink(regPath, linkPath); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, err := regularRecordPath(linkPath); !errors.Is(err, ErrSymlink) {
		t.Fatalf("regularRecordPath(symlink) err = %v, want ErrSymlink", err)
	}
	if _, exists, err := readRecordFile(linkPath); !exists || !errors.Is(err, ErrSymlink) {
		t.Fatalf("readRecordFile(symlink) = (exists=%v, err=%v), want (true, ErrSymlink)", exists, err)
	}

	// Oversized file is refused.
	bigPath := filepath.Join(dir, "big.json")
	if err := os.WriteFile(bigPath, bytes.Repeat([]byte("a"), maxRecordBytes+1), 0o600); err != nil {
		t.Fatalf("WriteFile(big): %v", err)
	}
	if _, exists, err := readRecordFile(bigPath); !exists || err == nil || !strings.Contains(err.Error(), "exceeds the size limit") {
		t.Fatalf("readRecordFile(big) = (exists=%v, err=%v), want size limit error", exists, err)
	}
}
