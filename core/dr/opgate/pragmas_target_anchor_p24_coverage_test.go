// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package opgate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModeAndZeroAnchorStringP24(t *testing.T) {
	t.Parallel()

	modeTests := []struct {
		mode Mode
		want string
	}{
		{ModeShared, "shared"},
		{ModeExclusive, "exclusive"},
		{Mode(0), "invalid"},
		{Mode(99), "invalid"},
	}
	for _, tc := range modeTests {
		if got := tc.mode.String(); got != tc.want {
			t.Fatalf("Mode(%d).String() = %q, want %q", tc.mode, got, tc.want)
		}
	}

	var zero Anchor
	if !zero.Zero() {
		t.Fatal("zero Anchor.Zero() = false, want true")
	}
	if got := zero.String(); got != "opgate: no anchor" {
		t.Fatalf("zero Anchor.String() = %q, want %q", got, "opgate: no anchor")
	}
	if zero.Kind() != "" || zero.Canonical() != "" || zero.LockPath() != "" || zero.RecordPath() != "" {
		t.Fatalf("zero Anchor accessors must all be empty: %+v", zero)
	}
}

func TestAnchorForDataDirP24(t *testing.T) {
	t.Parallel()

	// Empty and whitespace paths return absent without error.
	for _, input := range []string{"", "   \t\n"} {
		a, present, err := AnchorForDataDir(input)
		if err != nil || present || !a.Zero() {
			t.Fatalf("AnchorForDataDir(%q) = (%+v, %v, %v), want (zero, false, nil)", input, a, present, err)
		}
	}

	// Non-existent directory returns absent without error.
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	a, present, err := AnchorForDataDir(missing)
	if err != nil || present || !a.Zero() {
		t.Fatalf("AnchorForDataDir(missing) = (%+v, %v, %v), want (zero, false, nil)", a, present, err)
	}

	// Regular file is rejected as not a directory.
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, _, err := AnchorForDataDir(filePath); err == nil {
		t.Fatal("AnchorForDataDir(regular file) = nil error, want error")
	}

	// Existing directory returns an absolute canonical anchor.
	dir := t.TempDir()
	got, present, err := AnchorForDataDir(dir)
	if err != nil || !present || got.Zero() {
		t.Fatalf("AnchorForDataDir(%q) = (%+v, %v, %v), want present non-zero anchor", dir, got, present, err)
	}
	if got.Kind() != KindDataDir {
		t.Fatalf("Kind() = %q, want %q", got.Kind(), KindDataDir)
	}
	if !filepath.IsAbs(got.Canonical()) {
		t.Fatalf("Canonical() = %q, want absolute path", got.Canonical())
	}
	if !strings.HasSuffix(got.LockPath(), lockSuffix) {
		t.Fatalf("LockPath() = %q, want suffix %q", got.LockPath(), lockSuffix)
	}
	if !strings.HasSuffix(got.RecordPath(), recordSuffix) {
		t.Fatalf("RecordPath() = %q, want suffix %q", got.RecordPath(), recordSuffix)
	}
	if got.String() != KindDataDir+" "+got.Canonical() {
		t.Fatalf("String() = %q, want %q", got.String(), KindDataDir+" "+got.Canonical())
	}
}

func TestSQLiteDSNWithPragmasP24(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		dsn     string
		pragmas []string
		want    string
	}{
		{
			name:    "no pragmas leaves dsn unchanged",
			dsn:     "/var/lib/olivares/store.db",
			pragmas: nil,
			want:    "/var/lib/olivares/store.db",
		},
		{
			name:    "single pragma appends question mark",
			dsn:     ":memory:",
			pragmas: []string{SQLiteTempStoreMemory},
			want:    ":memory:?_pragma=temp_store%282%29",
		},
		{
			name:    "multiple pragmas chain with ampersand",
			dsn:     "/tmp/app.db",
			pragmas: []string{"busy_timeout(5000)", "foreign_keys(1)"},
			want:    "/tmp/app.db?_pragma=busy_timeout%285000%29&_pragma=foreign_keys%281%29",
		},
		{
			name:    "existing query uses ampersand",
			dsn:     "file:/tmp/app.db?mode=rwc",
			pragmas: []string{SQLiteTempStoreMemory},
			want:    "file:/tmp/app.db?mode=rwc&_pragma=temp_store%282%29",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := SQLiteDSNWithPragmas(tc.dsn, tc.pragmas...); got != tc.want {
				t.Fatalf("SQLiteDSNWithPragmas(%q, %v) = %q, want %q", tc.dsn, tc.pragmas, got, tc.want)
			}
		})
	}
}

func TestSplitDSNQueryAndSuffixP24(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		dsn         string
		wantPresent bool
		wantRaw     string
		wantAt      int
		wantSuffix  string
	}{
		{name: "no query", dsn: "/tmp/a.db", wantPresent: false, wantRaw: "", wantAt: 0, wantSuffix: ""},
		{name: "leading question mark is literal filename", dsn: "?weird.db", wantPresent: false, wantRaw: "", wantAt: 0, wantSuffix: ""},
		{name: "trailing question mark marks empty query", dsn: "/tmp/a.db?", wantPresent: true, wantRaw: "", wantAt: 9, wantSuffix: ""},
		{name: "standard query", dsn: "/tmp/a.db?_pragma=foreign_keys(1)", wantPresent: true, wantRaw: "_pragma=foreign_keys(1)", wantAt: 9, wantSuffix: "?_pragma=foreign_keys(1)"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := splitDSNQuery(tc.dsn)
			if got.present != tc.wantPresent || got.raw != tc.wantRaw || got.at != tc.wantAt {
				t.Fatalf("splitDSNQuery(%q) = %+v, want {present:%v raw:%q at:%d}", tc.dsn, got, tc.wantPresent, tc.wantRaw, tc.wantAt)
			}
			if suf := got.suffix(); suf != tc.wantSuffix {
				t.Fatalf("suffix() = %q, want %q", suf, tc.wantSuffix)
			}
		})
	}
}

func TestResolveSQLiteTargetEdgeCasesP24(t *testing.T) {
	t.Parallel()

	// Empty DSN resolves to in-memory target.
	mem, err := ResolveSQLiteTarget("")
	if err != nil {
		t.Fatalf("ResolveSQLiteTarget(\"\") unexpected error: %v", err)
	}
	if !mem.Memory() || mem.DriverDSN() != ":memory:" || mem.CanonicalPath() != "" || !mem.Anchor().Zero() {
		t.Fatalf("empty DSN target = %+v, want memory target", mem)
	}
	if mem.Input() != "" || mem.String() != "sqlite memory destination" {
		t.Fatalf("memory target metadata = (input=%q, str=%q)", mem.Input(), mem.String())
	}

	// Refused malformed/unsupported DSNs.
	refused := []struct {
		name string
		dsn  string
	}{
		{name: "whitespace only", dsn: "   \t  "},
		{name: "contains NUL byte", dsn: "/tmp/db\x00.sqlite"},
		{name: "custom VFS", dsn: "/tmp/db.sqlite?vfs=myvfs"},
		{name: "malformed percent escape in query", dsn: "/tmp/db.sqlite?%ZZ=1"},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ResolveSQLiteTarget(tc.dsn); !errors.Is(err, ErrUnsupportedDSN) {
				t.Fatalf("ResolveSQLiteTarget(%q) err = %v, want ErrUnsupportedDSN", tc.dsn, err)
			}
		})
	}

	// Valid plain file target in an existing temp directory.
	dbPath := filepath.Join(t.TempDir(), "state.db")
	target, err := ResolveSQLiteTarget(dbPath)
	if err != nil {
		t.Fatalf("ResolveSQLiteTarget(%q) unexpected error: %v", dbPath, err)
	}
	if target.Memory() || target.CanonicalPath() == "" || target.Anchor().Zero() {
		t.Fatalf("file target = %+v, want non-memory with anchor", target)
	}
	if target.Anchor().Kind() != KindStoreFile {
		t.Fatalf("Anchor().Kind() = %q, want %q", target.Anchor().Kind(), KindStoreFile)
	}
	if target.Input() != dbPath {
		t.Fatalf("Input() = %q, want %q", target.Input(), dbPath)
	}
	if target.String() != "sqlite "+target.CanonicalPath() {
		t.Fatalf("String() = %q, want %q", target.String(), "sqlite "+target.CanonicalPath())
	}
}
