// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"strings"
	"testing"
)

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// The entries of a bundle that are read into memory are bounded, and the refusal names the entry.
func TestABundleEntryReadIntoMemoryIsBounded(t *testing.T) {
	bundle := func(name string, size int64) io.Reader {
		r, w := io.Pipe()
		t.Cleanup(func() { _ = r.Close() })
		go func() {
			gz := gzip.NewWriter(w)
			tw := tar.NewWriter(gz)
			_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, Typeflag: tar.TypeReg})
			_, _ = io.CopyN(tw, zeros{}, size)
			_ = w.CloseWithError(io.ErrUnexpectedEOF)
		}()
		return r
	}
	for name, limit := range map[string]int64{bundleManifestName: maxManifestBytes, bundleKEKName: maxKEKParamsBytes} {
		_, err := ReadBundleManifest(bundle(name, limit+1), true)
		if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "over the limit") {
			t.Errorf("%s over the limit: %v", name, err)
		}
	}
}
