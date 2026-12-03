// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	mathrand "math/rand/v2"
	"slices"
	"testing"
)

// The scan finds every needle a file holds, wherever it lies (at the start, at the end, across
// the edge of two reads), short or long, and nothing it does not hold.
func TestNeedleScanFindsEveryNeedleItHoldsAndNoOther(t *testing.T) {
	long := []byte("handed-to-this-session-only-" + hex.EncodeToString(make([]byte, 20)))
	edge := []byte("across-the-edge-of-two-reads-value")
	short := []byte("pin42")
	absent := []byte("never-in-the-file-value-000")
	body := bytes.Repeat([]byte(`{"line":"ordinary text of a transcript"}`+"\n"), scanChunk/40)
	body = append(append(append([]byte{}, long...), body...), short...)
	body = append(body[:scanChunk-10], append(append([]byte{}, edge...), body[scanChunk-10:]...)...)
	s := newNeedleScan([][]byte{long, edge, short, absent})
	got, err := s.found(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, n := range got {
		names[string(n)] = true
	}
	for _, want := range [][]byte{long, edge, short} {
		if !names[string(want)] {
			t.Errorf("the scan missed %q", want)
		}
	}
	if names[string(absent)] || len(got) != 3 {
		t.Errorf("the scan found %d needles, want the 3 the file holds", len(got))
	}
}

// BenchmarkNeedleScan measures the scan of tool files (transcript-like text) for every form of
// every value of a store of 300 secrets: the cost of masking every tool home before a backup.
func BenchmarkNeedleScan(b *testing.B) {
	var needles [][]byte
	for i := 0; i < 300; i++ {
		raw := make([]byte, 24)
		_, _ = rand.Read(raw)
		value := fmt.Sprintf("sk_live_%x", raw)
		for _, form := range secretForms(value) {
			needles = append(needles, []byte(form))
		}
		for _, form := range encodedForms(value) {
			needles = append(needles, []byte(form))
		}
	}
	slices.SortFunc(needles, bytes.Compare)
	needles = slices.CompactFunc(needles, bytes.Equal)
	s := newNeedleScan(needles)
	words := []string{`{"type":"assistant","message":{"content":[{"type":"text","text":"`, "the ", "file ", "function ", "return ", "error ", "session ", "token ", "value ", "config ", `"}]}}`, "\n", "0123456789", "abcdef", "SELECT * FROM ", "import "}
	var body bytes.Buffer
	r := mathrand.New(mathrand.NewPCG(1, 2))
	for body.Len() < 64<<20 {
		body.WriteString(words[r.IntN(len(words))])
	}
	data := body.Bytes()
	b.SetBytes(int64(len(data)))
	b.ReportMetric(float64(len(needles)), "needles")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.found(bytes.NewReader(data), int64(len(data))); err != nil {
			b.Fatal(err)
		}
	}
}
