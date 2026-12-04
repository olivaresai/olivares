// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// streamValue is a value a session was handed, with a quote and a slash, so its JSON-escaped and
// URL-encoded forms differ from it.
const streamValue = `ghp_STREAMmasked"value/0123456789abcdef`

// carriedBy asks masker what a backup carries of the file at path, with a scratch folder no copy
// can be written in.
func carriedBy(t *testing.T, masker *BackupMasker, path string) (held *os.File, file string, omit bool, reason string) {
	t.Helper()
	scratch := t.TempDir()
	if err := os.Chmod(scratch, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(scratch, 0o700) })
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	sub, err := masker.Copy(path, folderRoot(t, path), filepath.Base(path), held, scratch)
	if err != nil {
		t.Fatalf("what the backup carries of %s: %v", filepath.Base(path), err)
	}
	return held, sub.File, sub.Omit, sub.Reason
}

func writeToolFile(t *testing.T, name string, body []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A tool's text file is masked as it streams into the bundle: the backup makes no copy of it
// (its scratch folder takes none), at any size, a value split across the backup's reads included.
func TestABackupMasksAToolsTextWithNoCopy(t *testing.T) {
	masker := NewBackupMasker([][]byte{[]byte(streamValue)})
	// The value begins seven bytes before the end of the backup's first read.
	body := bytes.Repeat([]byte("a line a tool wrote\n"), scanChunk/20+1)[:scanChunk-7-len("token=")]
	body = append(body, []byte("token="+streamValue+"\n")...)
	path := writeToolFile(t, "s.jsonl", body)
	if _, file, omit, reason := carriedBy(t, masker, path); omit || file != "" {
		t.Fatalf("the backup carries the transcript as a copy (%q) or leaves it out (%v, %q), not masked as it streams", file, omit, reason)
	}
}

// A compressed file hides a value from the scan of its bytes: one a backup can open is carried
// only when no form of a value is inside it, and one it cannot open is left out, named. A file
// whose first bytes only look like a zlib header is read as it is.
func TestABackupLeavesOutACompressedFileItCannotProveMasked(t *testing.T) {
	masker := NewBackupMasker([][]byte{[]byte(streamValue)})
	gz := func(body string) []byte {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		_, _ = w.Write([]byte(body))
		_ = w.Close()
		return b.Bytes()
	}
	zipped := func(name, body string) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		f, _ := w.Create(name)
		_, _ = f.Write([]byte(body))
		_ = w.Close()
		return b.Bytes()
	}
	for _, c := range []struct {
		name   string
		body   []byte
		omit   bool
		reason string
	}{
		{"a gzip log that holds the value", gz("2026-11-23 GITHUB_TOKEN=" + streamValue + "\n"), true, "compressed as gzip that holds a value"},
		{"a gzip log in base64 inside", gz("b64 " + base64.StdEncoding.EncodeToString([]byte(streamValue))), true, "compressed as gzip that holds a value"},
		{"a zip whose member holds the value", zipped("notes.txt", "token "+streamValue), true, "compressed as zip that holds a value"},
		{"a zip inside a zip", zipped("inner.zip", string(zipped("notes.txt", streamValue))), true, "compressed as zip that holds a value"},
		{"an xz file", append([]byte("\xfd7zXZ\x00"), bytes.Repeat([]byte{1}, 64)...), true, "compressed as xz, which a backup cannot look inside"},
		{"a zstd file", append([]byte("\x28\xb5\x2f\xfd"), bytes.Repeat([]byte{1}, 64)...), true, "compressed as zstd, which a backup cannot look inside"},
		{"a Git pack", append([]byte("PACK\x00\x00\x00\x02"), bytes.Repeat([]byte{1}, 64)...), true, "compressed as a Git pack"},
		{"a gzip log without the value", gz("an ordinary log line\n"), false, ""},
		{"text that starts like a zlib header", []byte("Hj, token " + streamValue + "\n"), false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := writeToolFile(t, "f", c.body)
			_, file, omit, reason := carriedBy(t, masker, path)
			if omit != c.omit || !strings.Contains(reason, c.reason) {
				t.Fatalf("left out %v (%q), want %v (%q)", omit, reason, c.omit, c.reason)
			}
			if !omit && file != "" {
				t.Fatalf("carried as a copy %q, not masked as it streams", file)
			}
		})
	}
}

// A session checkpoint's repository keeps its objects loose and the backup reads each one decompressed; a pack, or an
// object that holds a value the backup masks, is left out, and its reason says the checkpoint it belongs to cannot be
// reverted to after a restore.
func TestABackupSaysWhichCheckpointCannotBeRevertedTo(t *testing.T) {
	masker := NewBackupMasker([][]byte{[]byte(streamValue)})
	dir := filepath.Join(t.TempDir(), "session-checkpoints", "t1", "run-1", checkpointRepoDir, "objects", "pack")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(dir, "pack-1.pack")
	if err := os.WriteFile(pack, append([]byte("PACK\x00\x00\x00\x02"), bytes.Repeat([]byte{1}, 64)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, omit, reason := carriedBy(t, masker, pack); !omit || !strings.Contains(reason, "cannot be reverted to after a restore") {
		t.Fatalf("a checkpoint's pack: left out %v (%q), want left out saying its checkpoint cannot be reverted to", omit, reason)
	}
	elsewhere := writeToolFile(t, "pack-2.pack", append([]byte("PACK\x00\x00\x00\x02"), bytes.Repeat([]byte{1}, 64)...))
	if _, _, omit, reason := carriedBy(t, masker, elsewhere); !omit || strings.Contains(reason, "reverted") {
		t.Fatalf("a pack outside a checkpoint: left out %v (%q), want left out with no word of a checkpoint", omit, reason)
	}
}
