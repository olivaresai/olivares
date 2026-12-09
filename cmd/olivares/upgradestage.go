// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/release"
)

// upgradeStage holds the two files an upgrade writes beside its target before the swap: the
// downloaded artifact and the candidate binary unpacked from it. Neither passes through memory
// whole (UPGRADE-OOM-137). Both sit in the target's directory, so the candidate is renamed into
// place on the same file system; a run that dies leaves them under names that the next run of
// the same target removes while it holds the target's lock (removeStageLeftovers).
type upgradeStage struct {
	dir, base   string
	artifact    string // the downloaded artifact; "" before a download or once handed over
	artifactSHA string // its SHA-256, computed as it arrived
	binary      string // the unpacked candidate; "" once handed to the swap
}

const (
	stageArtifactInfix = ".upgrade-download-"
	stageBinaryInfix   = ".upgrade-new-"
)

func newUpgradeStage(target string) *upgradeStage {
	return &upgradeStage{dir: filepath.Dir(target), base: filepath.Base(target)}
}

func (s *upgradeStage) pattern(infix string) string { return "." + s.base + infix + "*" }

// download writes the artifact fetch produces to a new file, hashing it on the way. A second
// call (the same-version retry) starts over from an empty file.
func (s *upgradeStage) download(fetch func(io.Writer) error) error {
	s.removeArtifact()
	f, err := os.CreateTemp(s.dir, s.pattern(stageArtifactInfix))
	if err != nil {
		return err
	}
	s.artifact = f.Name()
	h := sha256.New()
	err = fetch(io.MultiWriter(f, h))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	s.artifactSHA = hex.EncodeToString(h.Sum(nil))
	return nil
}

// extract unpacks the executable named name from the downloaded artifact into the candidate file,
// entry by entry, and returns the candidate's SHA-256. The bytes it unpacks are checked once more
// against wantSHA256, the digest the manifest signs (extractVerifiedBinary).
func (s *upgradeStage) extract(name, wantSHA256 string) (string, error) {
	art, err := os.Open(s.artifact)
	if err != nil {
		return "", err
	}
	defer func() { _ = art.Close() }()
	fi, err := art.Stat()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(s.dir, s.pattern(stageBinaryInfix))
	if err != nil {
		return "", err
	}
	s.binary = f.Name()
	h := sha256.New()
	err = extractVerifiedBinary(art, fi.Size(), wantSHA256, name, io.MultiWriter(f, h))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// extractVerifiedBinary unpacks the executable named name from the artifact the open file f holds
// (size bytes) into w, and checks that every pass over f read the bytes whose SHA-256 is wantSHA256.
// What it unpacks therefore comes from the signed bytes whatever writes to the file meanwhile, as
// when the bytes were held in memory, without holding them.
func extractVerifiedBinary(f *os.File, size int64, wantSHA256, name string, w io.Writer) error {
	type pass struct {
		r io.Reader
		h hash.Hash
	}
	var passes []pass
	open := func() (io.ReadCloser, error) {
		p := pass{h: sha256.New()}
		p.r = io.TeeReader(io.NewSectionReader(f, 0, size), p.h)
		passes = append(passes, p)
		return io.NopCloser(p.r), nil
	}
	if err := extractBinaryTo(open, name, w); err != nil {
		return err
	}
	for _, p := range passes {
		if _, err := io.Copy(io.Discard, p.r); err != nil { // the bytes after the executable count too
			return err
		}
		if release.VerifySHA256Hex(hex.EncodeToString(p.h.Sum(nil)), wantSHA256) != nil {
			return errArtifactNotSigned
		}
	}
	return nil
}

// takeBinary hands the candidate to the swap, which renames it into place or removes it.
func (s *upgradeStage) takeBinary() string {
	b := s.binary
	s.binary = ""
	return b
}

// takeArtifact hands the downloaded artifact to a caller that keeps it.
func (s *upgradeStage) takeArtifact() string {
	a := s.artifact
	s.artifact = ""
	return a
}

func (s *upgradeStage) removeArtifact() {
	if s.artifact != "" {
		_ = os.Remove(s.artifact)
		s.artifact = ""
	}
}

// discard removes whatever the stage still holds.
func (s *upgradeStage) discard() {
	s.removeArtifact()
	if s.binary != "" {
		_ = os.Remove(s.binary)
		s.binary = ""
	}
}

// removeStageLeftovers removes the downloads and candidates an earlier run of target left when
// it ended before its own cleanup ran, and returns how many it removed. The caller holds the
// target's lock, so none of them belongs to a running upgrade.
func removeStageLeftovers(target string) int {
	s := newUpgradeStage(target)
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		for _, infix := range []string{stageArtifactInfix, stageBinaryInfix} {
			if strings.HasPrefix(name, "."+s.base+infix) && e.Type().IsRegular() {
				if os.Remove(filepath.Join(s.dir, name)) == nil {
					n++
				}
				break
			}
		}
	}
	return n
}
