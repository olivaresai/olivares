// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package logtail

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A file larger than one read arrives whole, in order, with the lines that cross a
// boundary intact, and is never held in memory at once.
func TestTailReadsALargeFileInPieces(t *testing.T) {
	line := bytes.Repeat([]byte("x"), 1000)
	const lines = 32 << 10 // 32 MiB
	path := filepath.Join(t.TempDir(), "audit.ndjson")
	if err := os.WriteFile(path, bytes.Repeat(append(line, '\n'), lines), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var before, now runtime.MemStats
	runtime.ReadMemStats(&before)
	got, peak := 0, uint64(0)
	err := Tail(context.Background(), path, Options{}, func(l []byte) error {
		if !bytes.Equal(l, line) {
			t.Fatalf("line %d has %d bytes, want %d", got, len(l), len(line))
		}
		if got++; got%4096 == 0 {
			runtime.GC()
			runtime.ReadMemStats(&now)
			if now.HeapAlloc > before.HeapAlloc {
				peak = max(peak, now.HeapAlloc-before.HeapAlloc)
			}
		}
		return nil
	})
	if err != nil || got != lines {
		t.Fatalf("read %d lines, %v; want %d", got, err, lines)
	}
	if peak > 16<<20 {
		t.Fatalf("%d MiB held while reading a 32 MiB file", peak>>20)
	}
}
