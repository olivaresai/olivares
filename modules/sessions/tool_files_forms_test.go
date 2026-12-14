// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the engine's own SQLite driver
)

// What a mask can name it names, and what it cannot read it lists.

const (
	formV1 = "FormTok_7Hq2Zx9LmA4wR0"   // a plain token
	formV2 = `p@ss w'rd"$9&x-Kq/zz`     // shell and JSON specials, and a slash
	formV3 = "FormTok_8Jk3Yc0NnB5vS1"   // as long as formV1
	formV4 = "Prüfschlüssel-Ωμέγα-7Hq2" // outside ASCII
)

// formsHome is a tool's folder under a home of its own, and the mask of it with the four values.
func formsHome(t *testing.T) (dir string, mask func() error) {
	t.Helper()
	home := t.TempDir()
	dir = filepath.Join(home, ".claude", "projects", "-w")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, func() error {
		tf := toolFiles{roots: []string{filepath.Join(home, ".claude")}, homes: []string{home}, since: time.Now().Add(-time.Minute)}
		_, err := maskToolFiles(context.Background(), tf, forwardedNeedles([]string{formV1, formV2, formV3, formV4}))
		return err
	}
}

// writeForm writes body to name in dir.
func writeForm(t *testing.T, dir, name string, body []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// listedPath reports whether err lists path (or a folder that holds it), and why.
func listedPath(err error, path string) (string, bool) {
	for _, u := range unprovenMasks(err) {
		if u.path == path || strings.HasPrefix(path, u.path+string(filepath.Separator)) {
			return u.reason.Error(), true
		}
	}
	return "", false
}

// B3.1. A tool keeps a value in hexadecimal, in a command line quoted for the shell (as it is
// and inside the JSON line its transcript records the command in), and in JSON written with every
// character outside ASCII escaped, or with "/" escaped. Each form is masked, and nothing is listed.
func TestTheMaskNamesEveryFormAToolWrites(t *testing.T) {
	dir, mask := formsHome(t)
	shellSingle := strings.ReplaceAll(formV2, "'", `'"'"'`)
	shellSingleBackslash := strings.ReplaceAll(formV2, "'", `'\''`)
	shellDouble := strings.NewReplacer(`"`, `\"`, `$`, `\$`).Replace(formV2)
	shellEscaped := `p@ss\ w\'rd\"\$9\&x-Kq/zz`
	// As a tool's JSON writer records the command: the quote and the backslash escaped, nothing else.
	commandLine := `{"command":"export TOKEN='` + strings.ReplaceAll(shellSingle, `"`, `\"`) + `'"}`
	forms := []struct{ name, body, form string }{
		{"hex, lower case", "dump " + hex.EncodeToString([]byte(formV1)) + "\n", hex.EncodeToString([]byte(formV1))},
		{"hex, upper case", "dump " + strings.ToUpper(hex.EncodeToString([]byte(formV1))) + "\n", strings.ToUpper(hex.EncodeToString([]byte(formV1)))},
		{"shell, single quotes", "export TOKEN='" + shellSingle + "'\n", shellSingle},
		{"shell, single quotes closed with a backslash", "export TOKEN='" + shellSingleBackslash + "'\n", shellSingleBackslash},
		{"shell, double quotes", `export TOKEN="` + shellDouble + `"` + "\n", shellDouble},
		{"shell, each character escaped", "export TOKEN=" + shellEscaped + "\n", shellEscaped},
		{"a quoted command line in a JSON transcript", commandLine + "\n", strings.ReplaceAll(shellSingle, `"`, `\"`)},
		// Python's json.dumps and Jackson write every character outside ASCII as \uXXXX.
		{"JSON, outside ASCII escaped (lower case)", `{"c":"Pr\u00fcfschl\u00fcssel-\u03a9\u03bc\u03ad\u03b3\u03b1-7Hq2"}` + "\n", `Pr\u00fcfschl\u00fcssel-\u03a9\u03bc\u03ad\u03b3\u03b1-7Hq2`},
		{"JSON, outside ASCII escaped (upper case)", `{"c":"Pr\u00FCfschl\u00FCssel-\u03A9\u03BC\u03AD\u03B3\u03B1-7Hq2"}` + "\n", `Pr\u00FCfschl\u00FCssel-\u03A9\u03BC\u03AD\u03B3\u03B1-7Hq2`},
		// Valid RFC 8259 JSON may escape any ASCII character too (the reviewer's probe, built right).
		{"JSON, ASCII escaped (lower case)", `{"c":"\u0046ormTok_7Hq2Zx9LmA4wR0"}` + "\n", `\u0046ormTok_7Hq2Zx9LmA4wR0`},
		{"JSON, ASCII escaped (upper case)", `{"c":"FormTok_\u0037\u0048q2Zx9LmA4wR0"}` + "\n", `FormTok_\u0037\u0048q2Zx9LmA4wR0`},
		{"JSON, double-escaped ASCII in nested JSON", `{"c":"{\"k\":\"\\u0046ormTok_7Hq2Zx9LmA4wR0\"}"}` + "\n", `\\u0046ormTok_7Hq2Zx9LmA4wR0`},
		{"JSON, quote and ampersand escaped together", `{"c":"p@ss w'rd\"$9\u0026x-Kq/zz"}` + "\n", `p@ss w'rd\"$9\u0026x-Kq/zz`},
		{"JSON, slash escaped", `{"c":"p@ss w'rd\"$9&x-Kq\/zz"}` + "\n", `p@ss w'rd\"$9&x-Kq\/zz`},
	}
	paths := make([]string, len(forms))
	for i, f := range forms {
		if !strings.Contains(f.body, f.form) {
			t.Fatalf("%s: the fixture does not hold its form", f.name)
		}
		paths[i] = writeForm(t, dir, strings.NewReplacer(" ", "-", ",", "", "(", "", ")", "").Replace(f.name)+".log", []byte(f.body))
	}
	err := mask()
	for i, f := range forms {
		raw, rerr := os.ReadFile(paths[i])
		if rerr != nil {
			t.Fatal(rerr)
		}
		if bytes.Contains(raw, []byte(f.form)) {
			t.Errorf("%s: the value is still there after the mask", f.name)
		}
		if len(raw) != len(f.body) {
			t.Errorf("%s: the file is %d bytes, was %d: the mask keeps every offset", f.name, len(raw), len(f.body))
		}
		if why, listed := listedPath(err, paths[i]); listed {
			t.Errorf("%s: listed (%s), want it masked", f.name, why)
		}
	}
	for i := 6; i < len(paths); i++ {
		if line, _ := os.ReadFile(paths[i]); !json.Valid(bytes.TrimSpace(line)) {
			t.Errorf("%s: the mask broke the JSON line of the transcript: %s", forms[i].name, line)
		}
	}
	// SQLite TEXT column carrying a \uXXXX-escaped JSON value is masked too.
	dbPath := filepath.Join(dir, "escaped.db")
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: dbPath}).EscapedPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE m(id INTEGER PRIMARY KEY, data TEXT NOT NULL)`,
		`INSERT INTO m(data) VALUES ('{"c":"\u0046ormTok_7Hq2Zx9LmA4wR0"}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	if err := mask(); err != nil {
		t.Fatalf("masking SQLite with \\uXXXX JSON escape: %v", err)
	}
	db, err = sql.Open("sqlite", "file:"+(&url.URL{Path: dbPath}).EscapedPath()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got string
	if err := db.QueryRow(`SELECT data FROM m WHERE id = 1`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, `\u0046`) || strings.Contains(got, "ormTok") || !json.Valid([]byte(got)) {
		t.Fatalf("SQLite \\uXXXX row after mask = %q", got)
	}
}

// N9. Two values of one length mask to different bytes of that length, '*' first, so a UNIQUE
// column that held both, each alone, takes the mask: the store is masked and proven, not listed.
func TestTwoValuesOfOneLengthNeverMaskToTheSameBytes(t *testing.T) {
	a, b := maskOf([]byte(formV1)), maskOf([]byte(formV3))
	if len(a) != len(formV1) || len(b) != len(formV3) || bytes.Equal(a, b) || !bytes.HasPrefix(a, []byte("****")) {
		t.Fatalf("masks %q and %q: want the length kept, '*' first, and two values never one mask", a, b)
	}
	if bytes.Contains(a, []byte(formV1)) {
		t.Fatal("the mask repeats the value")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "share", "opencode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "kv.db")
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: store}).EscapedPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"CREATE TABLE kv (k TEXT UNIQUE NOT NULL, v TEXT)",
		"INSERT INTO kv VALUES ('" + formV1 + "', 'a'), ('" + formV3 + "', 'b')"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	tf := toolFiles{roots: []string{dir}, homes: []string{home}, since: time.Now().Add(-time.Minute)}
	if _, err := maskToolFiles(context.Background(), tf, forwardedNeedles([]string{formV1, formV3})); err != nil {
		t.Fatalf("the mask of a UNIQUE column that held two values of one length: %v", err)
	}
	db, err = sql.Open("sqlite", "file:"+(&url.URL{Path: store}).EscapedPath()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var keys, check string
	if err := db.QueryRow("SELECT group_concat(k, '|') FROM kv").Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q (%v)", check, err)
	}
	if strings.Contains(keys, formV1) || strings.Contains(keys, formV3) || !strings.Contains(keys, string(a)) || !strings.Contains(keys, string(b)) {
		t.Fatalf("keys after the mask: %q", keys)
	}
}

// B3.2. A file of the tool the mask cannot read as text is opened where the product can open it:
// a log compressed as gzip or zlib is decompressed, masked and written back in its format, as is a
// zip archive; a file compressed as bzip2 is read, and listed when it holds a value (bzip2 cannot be
// written here); a Git object or pack is read decompressed and listed when it holds a value, never
// written; a file compressed as xz, and any other binary, is listed, whether or not a value is in
// its bytes as they are. Nothing listed is changed.
func TestAFileTheMaskCannotReadAsTextIsOpenedOrListed(t *testing.T) {
	dir, mask := formsHome(t)
	line := []byte("rotated line " + formV1 + " end\n")

	var gz bytes.Buffer
	gw := gzip.NewWriter(&gz)
	gw.Name = "debug.log.1"
	_, _ = gw.Write(line)
	_ = gw.Close()
	gzPath := writeForm(t, dir, "debug.log.1.gz", gz.Bytes())

	var zl bytes.Buffer
	zw := zlib.NewWriter(&zl)
	_, _ = zw.Write(line)
	_ = zw.Close()
	zlPath := writeForm(t, dir, "state.z", zl.Bytes())

	var zp bytes.Buffer
	archive := zip.NewWriter(&zp)
	for name, body := range map[string][]byte{"a.txt": line, "b.txt": []byte("nothing here\n")} {
		w, _ := archive.Create(name)
		_, _ = w.Write(body)
	}
	_ = archive.Close()
	zipPath := writeForm(t, dir, "export.zip", zp.Bytes())

	bz, _ := base64.StdEncoding.DecodeString("QlpoOTFBWSZTWXxn+cYAABHfgAAQQABUoCFEFBCmL7TAIAAxQADQAAGNqeppkMBD1Np6k6GUP+qBOYRBxQLNhPXBIOAtzV12DAyLuSKcKEg+M/zjAA==")
	bzPath := writeForm(t, dir, "old.log.bz2", bz)
	xzPath := writeForm(t, dir, "old.log.xz", []byte("\xfd7zXZ\x00\x00\x04\xe6\xd6\xb4\x46\x02\x00\x21\x01"))
	binPath := writeForm(t, dir, "000007.ldb", []byte("\x00\x01\x02\x00 a format of its own"))

	repo := filepath.Join(dir, "snapshot", "objects")
	looseHolds := gitLoose(t, repo, "ab", line)
	looseClean := gitLoose(t, repo, "cd", []byte("nothing here\n"))
	packHolds := gitPack(t, repo, "pack-1111", line)
	packClean := gitPack(t, repo, "pack-2222", []byte("nothing here\n"))
	before := map[string][]byte{}
	for _, p := range []string{bzPath, xzPath, binPath, looseHolds, packHolds} {
		before[p], _ = os.ReadFile(p)
	}

	err := mask()

	for name, c := range map[string]struct {
		path string
		read func([]byte) ([]byte, error)
	}{
		"gzip": {gzPath, func(raw []byte) ([]byte, error) {
			r, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				return nil, err
			}
			if r.Name != "debug.log.1" {
				t.Errorf("the gzip header's name is %q after the mask", r.Name)
			}
			return io.ReadAll(r)
		}},
		"zlib": {zlPath, func(raw []byte) ([]byte, error) {
			r, err := zlib.NewReader(bytes.NewReader(raw))
			if err != nil {
				return nil, err
			}
			return io.ReadAll(r)
		}},
		"zip": {zipPath, func(raw []byte) ([]byte, error) {
			r, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
			if err != nil {
				return nil, err
			}
			var all []byte
			for _, f := range r.File {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				b, _ := io.ReadAll(rc)
				_ = rc.Close()
				all = append(all, b...)
			}
			return all, nil
		}},
	} {
		raw, rerr := os.ReadFile(c.path)
		if rerr != nil {
			t.Fatal(rerr)
		}
		plain, derr := c.read(raw)
		if derr != nil {
			t.Errorf("%s: the file no longer reads in its format: %v", name, derr)
			continue
		}
		if bytes.Contains(plain, []byte(formV1)) || !bytes.Contains(plain, []byte("rotated line ")) {
			t.Errorf("%s: decompressed after the mask: %q", name, plain)
		}
		if why, listed := listedPath(err, c.path); listed {
			t.Errorf("%s: listed (%s), want it masked", name, why)
		}
	}
	for name, p := range map[string]string{"bzip2 holding a value": bzPath, "xz": xzPath, "a binary": binPath,
		"a Git object holding a value": looseHolds, "a Git pack holding a value": packHolds} {
		why, listed := listedPath(err, p)
		if !listed || why == "" || strings.Contains(why, formV1) {
			t.Errorf("%s: listed=%v (%q), want it listed with why and no value", name, listed, why)
		}
		if raw, _ := os.ReadFile(p); !bytes.Equal(raw, before[p]) {
			t.Errorf("%s: changed, want it left as it is", name)
		}
	}
	for name, p := range map[string]string{"a Git object without a value": looseClean, "a Git pack without a value": packClean} {
		if why, listed := listedPath(err, p); listed {
			t.Errorf("%s: listed (%s), want nothing", name, why)
		}
	}
}

// gitLoose writes body as a Git loose blob under objects, its name made of prefix.
func gitLoose(t *testing.T, objects, prefix string, body []byte) string {
	t.Helper()
	var b bytes.Buffer
	zw := zlib.NewWriter(&b)
	_, _ = zw.Write(append([]byte("blob "+itoa(len(body))+"\x00"), body...))
	_ = zw.Close()
	dir := filepath.Join(objects, prefix)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, strings.Repeat("e", 38))
	if err := os.WriteFile(path, b.Bytes(), 0o444); err != nil {
		t.Fatal(err)
	}
	return path
}

// gitPack writes a Git pack of one blob, body, under objects/pack.
func gitPack(t *testing.T, objects, name string, body []byte) string {
	t.Helper()
	var p bytes.Buffer
	p.WriteString("PACK")
	_ = binary.Write(&p, binary.BigEndian, uint32(2))
	_ = binary.Write(&p, binary.BigEndian, uint32(1))
	size := len(body)
	c := byte(3<<4) | byte(size&0x0f)
	size >>= 4
	for size > 0 {
		p.WriteByte(c | 0x80)
		c = byte(size & 0x7f)
		size >>= 7
	}
	p.WriteByte(c)
	zw := zlib.NewWriter(&p)
	_, _ = zw.Write(body)
	_ = zw.Close()
	p.Write(make([]byte, 20))
	dir := filepath.Join(objects, "pack")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".pack")
	if err := os.WriteFile(path, p.Bytes(), 0o444); err != nil {
		t.Fatal(err)
	}
	return path
}
