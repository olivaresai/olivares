// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func buildMinimalTarBytes(t *testing.T, extraAfterEOF []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	payload := []byte(`{"schema":"olivares.airgap.manifest.v1"}`)
	hdr := &tar.Header{
		Name:     "kit/" + ManifestFilename,
		Mode:     0o644,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("tar WriteHeader: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("tar Write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if len(extraAfterEOF) > 0 {
		buf.Write(extraAfterEOF)
	}
	return buf.Bytes()
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatalf("gzip Write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func TestOpenKitRejectsTamperedGzipTrailerAndTrailingData(t *testing.T) {
	validTar := buildMinimalTarBytes(t, nil)
	validGZ := gzipBytes(t, validTar)
	secondGZ := gzipBytes(t, []byte("second-member"))

	writeCase := func(name string, data []byte) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}

	// Sanity: valid .tar.gz, .tar, GNU-padded, and multi-member .tar.gz open cleanly.
	splitMid := 522 // inside the tar file payload block
	splitEOF := len(validTar) - 1024
	for _, ok := range []struct {
		name string
		data []byte
	}{
		{"valid.tar.gz", validGZ},
		{"valid.tar", validTar},
		{"valid-gnu-padding.tar.gz", gzipBytes(t, buildMinimalTarBytes(t, make([]byte, 4096)))},
		{"valid-multimember-split-data.tar.gz", append(gzipBytes(t, validTar[:splitMid]), gzipBytes(t, validTar[splitMid:])...)},
		{"valid-multimember-split-eof.tar.gz", append(gzipBytes(t, validTar[:splitEOF]), gzipBytes(t, validTar[splitEOF:])...)},
	} {
		t.Run(ok.name, func(t *testing.T) {
			root, cleanup, err := OpenKit(writeCase(ok.name, ok.data), ArchiveOptions{})
			if err != nil {
				t.Fatalf("expected valid archive %s to open, got: %v", ok.name, err)
			}
			if cleanup != nil {
				cleanup()
			}
			if root == "" {
				t.Fatalf("expected non-empty kit root for %s", ok.name)
			}
		})
	}

	flip := func(src []byte, offsetFromEnd int) []byte {
		cp := append([]byte(nil), src...)
		cp[len(cp)-offsetFromEnd] ^= 0x01
		return cp
	}

	badCases := []struct {
		name string
		data []byte
	}{
		{"gzip_trailer_isize_flipped", flip(validGZ, 2)},
		{"gzip_trailer_crc32_flipped", flip(validGZ, 6)},
		{"gzip_trailer_minus_10_flipped", flip(validGZ, 10)},
		{"bytes_appended_after_tar_eof_in_gzip", gzipBytes(t, buildMinimalTarBytes(t, []byte("SMUGGLED")))},
		{"bytes_appended_after_tar_eof_in_plain_tar", buildMinimalTarBytes(t, []byte("SMUGGLED"))},
		{"raw_bytes_appended_after_gzip_trailer", append(append([]byte(nil), validGZ...), []byte("EXTRA")...)},
		{"single_zero_appended_after_gzip_trailer", append(append([]byte(nil), validGZ...), 0x00)},
		{"second_gzip_member_concatenated", append(append([]byte(nil), validGZ...), secondGZ...)},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, cleanup, err := OpenKit(writeCase(tc.name+".tar.gz", tc.data), ArchiveOptions{})
			if cleanup != nil {
				cleanup()
			}
			if err == nil {
				t.Fatalf("expected OpenKit to reject %s, but it succeeded", tc.name)
			}
		})
	}
}
