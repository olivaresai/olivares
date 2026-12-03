// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// streamed is what a backup writes of the file at path as it streams into the bundle.
func streamed(t *testing.T, masker *BackupMasker, path string) []byte {
	t.Helper()
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	info, err := held.Stat()
	if err != nil {
		t.Fatal(err)
	}
	sub, err := masker.Copy(path, folderRoot(t, path), filepath.Base(path), held, t.TempDir())
	if err != nil || sub.Omit || sub.File != "" || sub.Through == nil {
		t.Fatalf("not masked as it streams: %+v, %v", sub, err)
	}
	var out bytes.Buffer
	n, err := sub.Through(held, info.Size(), &out)
	if err != nil {
		t.Fatal(err)
	}
	if n != info.Size() || int64(out.Len()) != info.Size() {
		t.Fatalf("the stream wrote %d bytes (%d buffered) of a %d-byte file: a mask keeps every length", n, out.Len(), info.Size())
	}
	return out.Bytes()
}

// noForm fails when out holds any form a backup masks of values.
func noForm(t *testing.T, masker *BackupMasker, out []byte) {
	t.Helper()
	if found, err := newNeedleScan(masker.scan.needles).found(bytes.NewReader(out), int64(len(out))); err != nil || len(found) > 0 {
		t.Fatalf("the masked stream holds %d forms of a value (%v)", len(found), err)
	}
}

// Every form of the value, wherever it falls against the backup's reads, is masked whole at the
// file's own length; the rest of the file is as it was, and a JSON line stays JSON.
func TestTheStreamMaskCoversEveryFormWhereverItFalls(t *testing.T) {
	masker := NewBackupMasker([][]byte{[]byte(streamValue)})
	escaped, _ := json.Marshal(streamValue)
	forms := []string{
		streamValue,
		string(escaped[1 : len(escaped)-1]),
		url.QueryEscape(streamValue),
		url.PathEscape(streamValue),
		base64.StdEncoding.EncodeToString([]byte(streamValue)),
		base64.URLEncoding.EncodeToString([]byte(streamValue)),
		base64.RawStdEncoding.EncodeToString([]byte("x" + streamValue + "y")),
		base64.RawURLEncoding.EncodeToString([]byte("xy" + streamValue + "z")),
	}
	for _, at := range []int{0, 1, scanChunk - 9, scanChunk - 1, scanChunk, 2*scanChunk - 3} {
		body := bytes.Repeat([]byte{'.'}, 3*scanChunk)
		line := []byte(`{"output":"`)
		for _, f := range forms {
			line = append(append(line, f...), ' ')
		}
		line = append(line, `"}`...)
		copy(body[at:], line)
		path := filepath.Join(t.TempDir(), "s.jsonl")
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		out := streamed(t, masker, path)
		noForm(t, masker, out)
		if !bytes.Equal(out[:at], body[:at]) || !bytes.Equal(out[at+len(line):], body[at+len(line):]) {
			t.Fatalf("at %d: the mask changed bytes outside the line", at)
		}
		if !json.Valid(out[at : at+len(line)]) {
			t.Fatalf("at %d: the masked line is no longer JSON", at)
		}
	}
}

// The mask byte is in no form of any value: a value that holds the first choice is masked with
// another, and the masked stream holds no form.
func TestTheStreamMaskByteIsInNoForm(t *testing.T) {
	value := "ghp_star*insideTHEvalue0123456789"
	masker := NewBackupMasker([][]byte{[]byte(value)})
	if masker.mask == '*' || masker.noMask {
		t.Fatalf("mask byte %q chosen for a value that holds it", masker.mask)
	}
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("a "+value+" b"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := streamed(t, masker, path)
	noForm(t, masker, out)
	if want := "a " + string(bytes.Repeat([]byte{masker.mask}, len(value))) + " b"; string(out) != want {
		t.Fatalf("masked %q, want %q", out, want)
	}
}

// Two values where one holds the other, and two that overlap: each is masked whole.
func TestTheStreamMaskMasksOverlappingValuesWhole(t *testing.T) {
	outer, inner := "ghp_OUTERholdsINNERvalue0123456789", "INNERvalue0123"
	left, right := "leftVALUEoverlap1234", "overlap1234RIGHTvalue"
	masker := NewBackupMasker([][]byte{[]byte(outer), []byte(inner), []byte(left), []byte(right)})
	body := "1 " + outer + " 2 leftVALUEoverlap1234RIGHTvalue 3"
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out := streamed(t, masker, path)
	noForm(t, masker, out)
	m := string(masker.mask)
	if want := "1 " + repeat(m, len(outer)) + " 2 " + repeat(m, len("leftVALUEoverlap1234RIGHTvalue")) + " 3"; string(out) != want {
		t.Fatalf("masked %q, want %q", out, want)
	}
}

func repeat(s string, n int) string { return string(bytes.Repeat([]byte(s), n)) }

// A file that shrinks while the backup reads it ends the stream where it ends: fewer bytes than
// its size, which the packer pads and marks changed.
func TestTheStreamMaskStopsWhereAShrunkFileEnds(t *testing.T) {
	masker := NewBackupMasker([][]byte{[]byte(streamValue)})
	body := []byte("x " + streamValue + " y")
	var out bytes.Buffer
	n, masked, err := masker.scan.maskStream(&out, bytes.NewReader(body), int64(len(body))+100, masker.mask)
	if err != nil || n != int64(len(body)) || masked != int64(len(streamValue)) {
		t.Fatalf("wrote %d masked %d (%v), want %d and %d", n, masked, err, len(body), len(streamValue))
	}
	noForm(t, masker, out.Bytes())
}

func gzipped(t *testing.T, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A backup's budget for reading compressed files decompressed covers every file it packs: once it
// is spent, a later compressed file is left out, named, rather than read, so a home full of small
// archives cannot stall the backup. Time spent decompressing is charged as well as bytes.
func TestABackupStopsReadingCompressedFilesOnceItsBudgetIsSpent(t *testing.T) {
	clean := gzipped(t, strings.Repeat("an ordinary log line\n", 30000)) // about 600 KiB decompressed
	masker := NewBackupMasker([][]byte{[]byte(streamValue)})
	masker.budget = &decompressBudget{bytes: 1 << 20, time: time.Minute}
	for i, want := range []bool{false, true, true} {
		_, _, omit, reason := carriedBy(t, masker, writeToolFile(t, fmt.Sprintf("log-%d.gz", i), clean))
		if omit != want || (want && !strings.Contains(reason, "budget for reading compressed files")) {
			t.Fatalf("log %d: left out %v (%q), want %v once 1 MiB is read", i, omit, reason, want)
		}
	}
	slow := NewBackupMasker([][]byte{[]byte(streamValue)})
	slow.budget = &decompressBudget{bytes: backupDecompressedLimit, time: 0}
	if _, _, omit, reason := carriedBy(t, slow, writeToolFile(t, "log.gz", clean)); !omit || !strings.Contains(reason, "10 minutes") {
		t.Fatalf("with no time left to decompress: left out %v (%q)", omit, reason)
	}
}
