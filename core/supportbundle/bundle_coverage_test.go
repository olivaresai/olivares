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
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAssemblerAddAndPaths(t *testing.T) {
	var nilAssembler *Assembler
	if err := nilAssembler.Add("status/status.json", "engine", []byte("{}"), 0); err == nil {
		t.Fatal("nil Assembler.Add succeeded; want error")
	}
	if got := nilAssembler.Paths(); len(got) != 0 {
		t.Fatalf("nil Assembler.Paths() = %v, want empty", got)
	}

	cases := []struct {
		name       string
		path       string
		redactions int
		wantErr    bool
	}{
		{name: "effective config", path: "config/effective.txt", redactions: 1, wantErr: false},
		{name: "status json", path: "status/status.json", redactions: 0, wantErr: false},
		{name: "engine log", path: "logs/engine.log", redactions: 2, wantErr: false},
		{name: "schema manifest", path: "manifests/schema.json", redactions: 0, wantErr: false},
		{name: "secrets inventory", path: "secrets/inventory.txt", redactions: 0, wantErr: false},
		{name: "dr manifest", path: "manifests/dr-2026-01-01.json", redactions: 0, wantErr: false},
		{name: "verify json", path: "verify/ledger.json", redactions: 0, wantErr: false},
		{name: "verify bare dot json rejected", path: "verify/.json", redactions: 0, wantErr: true},
		{name: "disallowed path", path: "etc/passwd", redactions: 0, wantErr: true},
		{name: "manifest.json disallowed via Add", path: "manifest.json", redactions: 0, wantErr: true},
		{name: "traversal rejected", path: "../status/status.json", redactions: 0, wantErr: true},
		{name: "absolute path rejected", path: "/status/status.json", redactions: 0, wantErr: true},
		{name: "empty path rejected", path: "", redactions: 0, wantErr: true},
		{name: "nul byte rejected", path: "status/status\x00.json", redactions: 0, wantErr: true},
		{name: "negative redactions rejected", path: "verify/neg.json", redactions: -1, wantErr: true},
	}

	a := NewAssembler()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := a.Add(tc.path, "test-source", []byte("ok"), tc.redactions)
			if tc.wantErr && err == nil {
				t.Fatalf("Add(%q) succeeded; want error", tc.path)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Add(%q) unexpected error: %v", tc.path, err)
			}
		})
	}

	// Duplicate path must fail.
	if err := a.Add("status/status.json", "dup", []byte("{}"), 0); err == nil {
		t.Fatal("duplicate Add succeeded; want error")
	}

	wantPaths := []string{
		"config/effective.txt",
		"logs/engine.log",
		"manifests/dr-2026-01-01.json",
		"manifests/schema.json",
		"secrets/inventory.txt",
		"status/status.json",
		"verify/ledger.json",
	}
	if got := a.Paths(); !reflect.DeepEqual(got, wantPaths) {
		t.Fatalf("Paths() = %v, want %v", got, wantPaths)
	}
}

func TestAssemblerAddDefensiveCopy(t *testing.T) {
	a := NewAssembler()
	buf := []byte("original")
	if err := a.Add("logs/engine.log", "engine", buf, 0); err != nil {
		t.Fatalf("Add: %v", err)
	}
	buf[0] = 'X'
	if got := string(a.entries["logs/engine.log"].data); got != "original" {
		t.Fatalf("entry mutated through caller slice: got %q, want %q", got, "original")
	}
}

func TestWriteErrors(t *testing.T) {
	tmp := t.TempDir()
	out := filepath.Join(tmp, "bundle.tar.gz")
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	if _, err := Write(out, "1.0.0", now, nil, func(string) bool { return false }); err == nil {
		t.Fatal("Write with nil assembler succeeded; want error")
	}
	if _, err := Write("   ", "1.0.0", now, NewAssembler(), func(string) bool { return false }); err == nil {
		t.Fatal("Write with empty outPath succeeded; want error")
	}
	if _, err := Write(out, "1.0.0", now, NewAssembler(), nil); err == nil {
		t.Fatal("Write with nil guard succeeded; want error")
	}

	a := NewAssembler()
	if err := a.Add("logs/engine.log", "engine", []byte("contains-sensitive-marker"), 0); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := Write(out, "1.0.0", now, a, func(s string) bool {
		return strings.Contains(s, "sensitive-marker")
	}); err == nil {
		t.Fatal("Write with sensitive content succeeded; want error")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("output file should not exist after sensitive refusal; stat err = %v", err)
	}
}

func TestWriteProducesDeterministicArchiveAndManifest(t *testing.T) {
	tmp := t.TempDir()
	out1 := filepath.Join(tmp, "b1.tar.gz")
	out2 := filepath.Join(tmp, "b2.tar.gz")
	now := time.Date(2026, 12, 1, 12, 30, 0, 0, time.FixedZone("CET", 3600))

	build := func() *Assembler {
		a := NewAssembler()
		_ = a.Add("status/status.json", "runtime", []byte(`{"ok":true}`+"\n"), 0)
		_ = a.Add("config/effective.txt", "config", []byte("db_url=env:OLIVARES_DB_URL\nmode=strict\n"), 2)
		_ = a.Add("logs/engine.log", "journal", []byte("started\n"), 1)
		return a
	}

	// Guard must not trigger on env:OLIVARES_DB_URL because GuardText blinds exact secret refs.
	guard := func(s string) bool {
		return strings.Contains(s, "OLIVARES_DB_URL")
	}

	digest1, err := Write(out1, "1.0.0", now, build(), guard)
	if err != nil {
		t.Fatalf("Write(out1): %v", err)
	}
	digest2, err := Write(out2, "1.0.0", now, build(), guard)
	if err != nil {
		t.Fatalf("Write(out2): %v", err)
	}
	if digest1 != digest2 {
		t.Fatalf("manifest digests differ across identical inputs: %s vs %s", digest1, digest2)
	}

	raw1, err := os.ReadFile(out1)
	if err != nil {
		t.Fatalf("ReadFile(out1): %v", err)
	}
	raw2, err := os.ReadFile(out2)
	if err != nil {
		t.Fatalf("ReadFile(out2): %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("archive bytes are not deterministic across identical builds")
	}

	info, err := os.Stat(out1)
	if err != nil {
		t.Fatalf("Stat(out1): %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("archive permissions = %o, want 0600", perm)
	}

	// Unpack and verify archive order, manifest fields, and digest.
	gr, err := gzip.NewReader(bytes.NewReader(raw1))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)

	var names []string
	contents := make(map[string][]byte)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next: %v", err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("ReadAll(%s): %v", hdr.Name, err)
		}
		names = append(names, hdr.Name)
		contents[hdr.Name] = data
	}

	wantOrder := []string{"config/effective.txt", "logs/engine.log", "manifest.json", "status/status.json"}
	if !reflect.DeepEqual(names, wantOrder) {
		t.Fatalf("tar entry order = %v, want %v", names, wantOrder)
	}

	manifestBytes := contents["manifest.json"]
	sum := sha256.Sum256(manifestBytes)
	if got := hex.EncodeToString(sum[:]); got != digest1 {
		t.Fatalf("returned digest %s != sha256(manifest.json) %s", digest1, got)
	}

	var m Manifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if m.ToolVersion != ToolVersion || m.OlivaresVersion != "1.0.0" || m.Notice != Notice {
		t.Fatalf("unexpected manifest header: %+v", m)
	}
	if m.CreatedAt != "2026-12-01T11:30:00Z" {
		t.Fatalf("CreatedAt = %q, want UTC RFC3339", m.CreatedAt)
	}
	if m.Redaction.TotalRedactions != 3 || m.Redaction.SectionsScrubbed != 2 {
		t.Fatalf("Redaction = %+v, want total=3 scrubbed=2", m.Redaction)
	}
	if len(m.Sections) != 3 {
		t.Fatalf("len(Sections) = %d, want 3", len(m.Sections))
	}
}

func TestGuardTextB8(t *testing.T) {
	cases := []struct {
		name      string
		entryPath string
		input     string
		want      string
	}{
		{
			name:      "non-effective-config untouched",
			entryPath: "logs/engine.log",
			input:     "token=env:MY_TOKEN\n",
			want:      "token=env:MY_TOKEN\n",
		},
		{
			name:      "blinds exact secret ref and redaction markers",
			entryPath: "config/effective.txt",
			input: strings.Join([]string{
				"# comment=env:SHOULD_STAY",
				"a=env:MY_VAR",
				"b=\"file:/etc/olivares/key\"",
				"c='store:primary-key'",
				"d=<redacted>",
				"e=[REDACTED]",
				"f=\"[redacted:sha256]\"",
				"plain=hello",
				"noequals",
			}, "\n") + "\n",
			want: strings.Join([]string{
				"# comment=env:SHOULD_STAY",
				"a=x",
				"b=x",
				"c=x",
				"d=x",
				"e=x",
				"f=x",
				"plain=hello",
				"noequals",
			}, "\n") + "\n",
		},
		{
			name:      "preserves CRLF and missing trailing newline",
			entryPath: "config/effective.txt",
			input:     "k1=env:FOO\r\nk2=[redacted]",
			want:      "k1=x\r\nk2=x",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := GuardText(tc.entryPath, []byte(tc.input)); got != tc.want {
				t.Fatalf("GuardText(%q) =\n%q\nwant:\n%q", tc.entryPath, got, tc.want)
			}
		})
	}
}

func TestIsExactSecretReference(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "env valid", value: "env:OLIVARES_KEY_1", want: true},
		{name: "env quoted", value: `"env:_PRIVATE"`, want: true},
		{name: "env single quoted", value: `'env:A_B'`, want: true},
		{name: "env invalid starts with digit", value: "env:1BAD", want: false},
		{name: "env invalid hyphen", value: "env:BAD-NAME", want: false},
		{name: "file valid", value: "file:/run/secrets/db", want: true},
		{name: "store valid", value: "store:my-secret", want: true},
		{name: "unknown scheme", value: "https://example.com", want: false},
		{name: "empty", value: "", want: false},
		{name: "whitespace inside", value: "file:/tmp/my file", want: false},
		{name: "empty locator", value: "env:", want: false},
		{name: "inline authority credential rejected", value: "db://user:pass@host/db", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsExactSecretReference(tc.value); got != tc.want {
				t.Fatalf("IsExactSecretReference(%q) = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestReadInputB8(t *testing.T) {
	if _, err := ReadInput(nil, 10); err == nil {
		t.Fatal("ReadInput(nil) succeeded; want error")
	}

	got, err := ReadInput(strings.NewReader("hello"), 5)
	if err != nil {
		t.Fatalf("ReadInput at limit: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("ReadInput = %q, want %q", got, "hello")
	}

	if _, err := ReadInput(strings.NewReader("hello!"), 5); err == nil {
		t.Fatal("ReadInput over limit succeeded; want error")
	}

	wantErr := errors.New("read boom")
	if _, err := ReadInput(errReader{err: wantErr}, 10); !errors.Is(err, wantErr) {
		t.Fatalf("ReadInput error = %v, want %v", err, wantErr)
	}
}

func TestPathAndTarHelpers(t *testing.T) {
	if err := writeTarBytes(nil, "manifest.json", []byte("{}")); err == nil {
		t.Fatal("writeTarBytes(nil) succeeded; want error")
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := writeTarBytes(tw, "../escape", []byte("x")); err == nil {
		t.Fatal("writeTarBytes with traversal path succeeded; want error")
	}

	tmp := t.TempDir()
	joined, err := safeJoin(tmp, "status/status.json")
	if err != nil {
		t.Fatalf("safeJoin valid path: %v", err)
	}
	if !strings.HasPrefix(joined, tmp) {
		t.Fatalf("safeJoin = %q, want prefix %q", joined, tmp)
	}
	if _, err := safeJoin(tmp, "status/../status.json"); err == nil {
		t.Fatal("safeJoin non-clean path succeeded; want error")
	}
}

type errReader struct {
	err error
}

func (e errReader) Read([]byte) (int, error) {
	return 0, e.err
}
