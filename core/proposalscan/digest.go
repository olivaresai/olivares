// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package proposalscan

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

const (
	skillDigestDomain  = "olivares.proposal.skill.v1\n"
	memoryDigestDomain = "olivares.proposal.memory.v1\n"
)

var (
	// ErrInvalidDigest indicates that a stored or expected SHA-256 digest is
	// malformed (not a 64-character hexadecimal string).
	ErrInvalidDigest = errors.New("proposalscan: invalid sha256 digest")

	// ErrDigestMismatch indicates a TOCTOU integrity mismatch between the
	// approved/staged digest and the payload being committed.
	ErrDigestMismatch = errors.New("proposalscan: content digest mismatch (TOCTOU)")
)

// BytesDigest returns the lowercase hexadecimal SHA-256 digest of b.
func BytesDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SkillBundleDigest returns a deterministic domain-separated SHA-256 hex digest
// over the proposal's files. Files are sorted by path so input slice ordering
// never affects the digest, and each file's path length, path, byte digest,
// normalized permission mode bits, and symlink flag are unambiguously delimited.
func SkillBundleDigest(files []SkillFile) string {
	type entry struct {
		path      string
		sum       string
		isSymlink bool
		mode      uint32
	}
	entries := make([]entry, len(files))
	for i, f := range files {
		entries[i] = entry{
			path:      f.Path,
			sum:       BytesDigest(f.Content),
			isSymlink: f.IsSymlink || isPOSIXSymlink(f.Mode),
			mode:      f.Mode & 0o7777,
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].path != entries[j].path {
			return entries[i].path < entries[j].path
		}
		if entries[i].sum != entries[j].sum {
			return entries[i].sum < entries[j].sum
		}
		if entries[i].mode != entries[j].mode {
			return entries[i].mode < entries[j].mode
		}
		return !entries[i].isSymlink && entries[j].isSymlink
	})

	h := sha256.New()
	_, _ = io.WriteString(h, skillDigestDomain)
	_, _ = io.WriteString(h, strconv.Itoa(len(entries)))
	_, _ = io.WriteString(h, "\n")
	for _, e := range entries {
		_, _ = io.WriteString(h, strconv.Itoa(len(e.path)))
		_, _ = io.WriteString(h, ":")
		_, _ = io.WriteString(h, e.path)
		_, _ = io.WriteString(h, "\x00")
		_, _ = io.WriteString(h, e.sum)
		_, _ = io.WriteString(h, "\x00")
		_, _ = io.WriteString(h, strconv.FormatUint(uint64(e.mode), 8))
		if e.isSymlink {
			_, _ = io.WriteString(h, "\x00symlink")
		}
		_, _ = io.WriteString(h, "\n")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// MemoryContentDigest returns a deterministic domain-separated SHA-256 hex
// digest over a governed memory proposal's canonical fields.
func MemoryContentDigest(agentRef, scope, key, content string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, memoryDigestDomain)
	writeLengthPrefixed(h, agentRef)
	writeLengthPrefixed(h, scope)
	writeLengthPrefixed(h, key)
	writeLengthPrefixed(h, content)
	return hex.EncodeToString(h.Sum(nil))
}

func writeLengthPrefixed(w io.Writer, s string) {
	_, _ = io.WriteString(w, strconv.Itoa(len(s)))
	_, _ = io.WriteString(w, ":")
	_, _ = io.WriteString(w, s)
	_, _ = io.WriteString(w, "\n")
}

// VerifyDigest compares expectedHex and actualHex in constant time. Both must
// be valid 64-character hexadecimal SHA-256 digests; any malformed or mismatched
// input fails closed.
func VerifyDigest(expectedHex, actualHex string) error {
	exp, err := decodeSHA256Hex(expectedHex)
	if err != nil {
		return fmt.Errorf("%w: expected digest", ErrInvalidDigest)
	}
	act, err := decodeSHA256Hex(actualHex)
	if err != nil {
		return fmt.Errorf("%w: actual digest", ErrInvalidDigest)
	}
	if subtle.ConstantTimeCompare(exp, act) != 1 {
		return ErrDigestMismatch
	}
	return nil
}

// VerifySkillTOCTOU re-hashes files and verifies the result matches
// expectedDigest before a staged skill proposal is committed.
func VerifySkillTOCTOU(expectedDigest string, files []SkillFile) error {
	return VerifyDigest(expectedDigest, SkillBundleDigest(files))
}

// VerifyMemoryTOCTOU re-hashes a staged memory proposal's canonical fields and
// verifies the result matches expectedDigest before commit.
func VerifyMemoryTOCTOU(expectedDigest, agentRef, scope, key, content string) error {
	return VerifyDigest(expectedDigest, MemoryContentDigest(agentRef, scope, key, content))
}

func decodeSHA256Hex(s string) ([]byte, error) {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) != sha256.Size*2 {
		return nil, ErrInvalidDigest
	}
	out, err := hex.DecodeString(trimmed)
	if err != nil || len(out) != sha256.Size {
		return nil, ErrInvalidDigest
	}
	return out, nil
}
