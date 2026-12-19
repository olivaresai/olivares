// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func buildTestTarGzArtifact(t *testing.T, entryName string, payload []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{
		Name: entryName,
		Mode: 0o755,
		Size: int64(len(payload)),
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
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func TestUpgradeStageLifecycleCoverage(t *testing.T) {
	t.Run("download, extract, take, and discard lifecycle", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "olivares")
		payload := []byte("#!/bin/sh\necho ok\n")
		wantBinSum := sha256.Sum256(payload)
		wantBinSHA := hex.EncodeToString(wantBinSum[:])
		archiveBytes, archiveSHA := buildTestTarGzArtifact(t, "olivares", payload)

		s := newUpgradeStage(target)
		if got := s.pattern(stageArtifactInfix); got != ".olivares.upgrade-download-*" {
			t.Fatalf("pattern = %q, want .olivares.upgrade-download-*", got)
		}

		if err := s.download(func(w io.Writer) error {
			_, err := w.Write(archiveBytes)
			return err
		}); err != nil {
			t.Fatalf("download: %v", err)
		}
		if s.artifactSHA != archiveSHA {
			t.Fatalf("artifactSHA = %q, want %q", s.artifactSHA, archiveSHA)
		}
		firstArtifact := s.artifact

		// A second download removes the first artifact file.
		if err := s.download(func(w io.Writer) error {
			_, err := w.Write(archiveBytes)
			return err
		}); err != nil {
			t.Fatalf("second download: %v", err)
		}
		if _, err := os.Stat(firstArtifact); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected first artifact %s to be removed, stat err = %v", firstArtifact, err)
		}

		// Extract with wrong SHA fails with errArtifactNotSigned.
		wrongSHA := hex.EncodeToString(bytes.Repeat([]byte{0xaa}, 32))
		if _, err := s.extract("olivares", wrongSHA); !errors.Is(err, errArtifactNotSigned) {
			t.Fatalf("extract wrong SHA err = %v, want errArtifactNotSigned", err)
		}
		// Clean up failed candidate before extracting with the right SHA.
		if s.binary != "" {
			_ = os.Remove(s.binary)
			s.binary = ""
		}

		gotBinSHA, err := s.extract("olivares", archiveSHA)
		if err != nil {
			t.Fatalf("extract valid SHA: %v", err)
		}
		if gotBinSHA != wantBinSHA {
			t.Fatalf("extracted binary SHA = %q, want %q", gotBinSHA, wantBinSHA)
		}

		binPath := s.takeBinary()
		if binPath == "" || s.binary != "" {
			t.Fatalf("takeBinary returned %q, remaining s.binary = %q", binPath, s.binary)
		}
		gotBytes, err := os.ReadFile(binPath)
		if err != nil {
			t.Fatalf("read extracted binary: %v", err)
		}
		if !bytes.Equal(gotBytes, payload) {
			t.Fatalf("extracted payload = %q, want %q", gotBytes, payload)
		}

		artPath := s.takeArtifact()
		if artPath == "" || s.artifact != "" {
			t.Fatalf("takeArtifact returned %q, remaining s.artifact = %q", artPath, s.artifact)
		}

		// discard does not remove handed-over paths.
		s.discard()
		if _, err := os.Stat(binPath); err != nil {
			t.Fatalf("handed-over binary should still exist: %v", err)
		}
		if _, err := os.Stat(artPath); err != nil {
			t.Fatalf("handed-over artifact should still exist: %v", err)
		}
	})

	t.Run("download error and discard clean up temporary files", func(t *testing.T) {
		dir := t.TempDir()
		s := newUpgradeStage(filepath.Join(dir, "olivares"))
		wantErr := errors.New("connection reset")
		err := s.download(func(w io.Writer) error {
			_, _ = w.Write([]byte("partial"))
			return wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("download err = %v, want %v", err, wantErr)
		}
		art := s.artifact
		if art == "" {
			t.Fatal("expected partial artifact path to be recorded for cleanup")
		}
		s.discard()
		if _, statErr := os.Stat(art); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected discard to remove %s, stat err = %v", art, statErr)
		}
	})

	t.Run("removeStageLeftovers removes only matching regular files", func(t *testing.T) {
		cases := []struct {
			name        string
			files       []string
			dirs        []string
			wantRemoved int
			wantKept    []string
		}{
			{
				name: "removes matching download and candidate files and keeps others",
				files: []string{
					".olivares.upgrade-download-111",
					".olivares.upgrade-new-222",
					".other.upgrade-download-333",
					"olivares",
				},
				dirs:        []string{".olivares.upgrade-download-dir"},
				wantRemoved: 2,
				wantKept:    []string{".other.upgrade-download-333", "olivares", ".olivares.upgrade-download-dir"},
			},
			{
				name:        "empty directory removes zero",
				wantRemoved: 0,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				for _, fn := range tc.files {
					if err := os.WriteFile(filepath.Join(dir, fn), []byte("x"), 0o600); err != nil {
						t.Fatalf("write %s: %v", fn, err)
					}
				}
				for _, dn := range tc.dirs {
					if err := os.Mkdir(filepath.Join(dir, dn), 0o700); err != nil {
						t.Fatalf("mkdir %s: %v", dn, err)
					}
				}
				got := removeStageLeftovers(filepath.Join(dir, "olivares"))
				if got != tc.wantRemoved {
					t.Fatalf("removeStageLeftovers = %d, want %d", got, tc.wantRemoved)
				}
				for _, kept := range tc.wantKept {
					if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
						t.Errorf("expected %s to be kept: %v", kept, err)
					}
				}
			})
		}

		// Non-existent directory returns 0 without panicking.
		if got := removeStageLeftovers(filepath.Join(t.TempDir(), "missing", "olivares")); got != 0 {
			t.Fatalf("missing dir removeStageLeftovers = %d, want 0", got)
		}
	})
}
