// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type p45StubProvider struct {
	Provider
	key string
}

func (p p45StubProvider) Key() string { return p.key }

func TestRefusalErrorUnwrapAndKindOfP45(t *testing.T) {
	t.Parallel()

	bare := &Refusal{Kind: KindLocked}
	if got := bare.Error(); got != KindLocked {
		t.Errorf("bare Refusal.Error() = %q, want %q", got, KindLocked)
	}
	if bare.Unwrap() != nil {
		t.Errorf("bare Refusal.Unwrap() = %v, want nil", bare.Unwrap())
	}

	sentinel := errors.New("checksum mismatch")
	withErr := &Refusal{Kind: KindDigestMismatch, Err: sentinel}
	if got := withErr.Error(); got != "digest_mismatch: checksum mismatch" {
		t.Errorf("withErr.Error() = %q, want %q", got, "digest_mismatch: checksum mismatch")
	}
	if !errors.Is(withErr, sentinel) {
		t.Error("errors.Is(withErr, sentinel) = false, want true")
	}

	formatted := refuse(KindSizeMismatch, "got %d bytes, want %d", 10, 20)
	if KindOf(formatted) != KindSizeMismatch {
		t.Errorf("KindOf(formatted) = %q, want %q", KindOf(formatted), KindSizeMismatch)
	}
	if !strings.Contains(formatted.Error(), "got 10 bytes, want 20") {
		t.Errorf("formatted.Error() = %q, missing formatted message", formatted.Error())
	}

	wrapped := fmt.Errorf("install failed: %w", formatted)
	if KindOf(wrapped) != KindSizeMismatch {
		t.Errorf("KindOf(wrapped) = %q, want %q", KindOf(wrapped), KindSizeMismatch)
	}
	if KindOf(errors.New("plain error")) != "" {
		t.Error("KindOf(plain error) must be empty")
	}
	if KindOf(nil) != "" {
		t.Error("KindOf(nil) must be empty")
	}
}

func TestCatalogNewLookupAndSortedKeysP45(t *testing.T) {
	t.Parallel()

	cat := NewCatalog(
		p45StubProvider{key: "zeta"},
		p45StubProvider{key: "alpha"},
		p45StubProvider{key: "mid"},
	)

	wantKeys := []string{"alpha", "mid", "zeta"}
	if got := cat.Keys(); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("Catalog.Keys() = %v, want %v", got, wantKeys)
	}

	p, err := cat.Lookup("alpha")
	if err != nil {
		t.Fatalf("Catalog.Lookup(alpha) error = %v", err)
	}
	if p.Key() != "alpha" {
		t.Errorf("Lookup(alpha).Key() = %q, want %q", p.Key(), "alpha")
	}

	_, err = cat.Lookup("missing")
	if err == nil {
		t.Fatal("Catalog.Lookup(missing) = nil, want refusal")
	}
	if KindOf(err) != KindUnsupportedProvider {
		t.Errorf("KindOf(missing) = %q, want %q", KindOf(err), KindUnsupportedProvider)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "zeta") {
		t.Errorf("Lookup(missing) error %q should list registered providers", err.Error())
	}

	empty := NewCatalog()
	if got := empty.Keys(); len(got) != 0 {
		t.Errorf("empty Catalog.Keys() = %v, want empty", got)
	}
}

func TestHostLibcDecisionMatrixP45(t *testing.T) {
	orig := loaderFilesExist
	t.Cleanup(func() { loaderFilesExist = orig })

	cases := []struct {
		name  string
		glibc bool
		musl  bool
		want  string
	}{
		{name: "glibc_only", glibc: true, musl: false, want: "glibc"},
		{name: "both_present_prefers_glibc", glibc: true, musl: true, want: "glibc"},
		{name: "musl_only", glibc: false, musl: true, want: "musl"},
		{name: "neither_defaults_glibc", glibc: false, musl: false, want: "glibc"},
	}

	for _, tc := range cases {
		loaderFilesExist = func() (bool, bool) { return tc.glibc, tc.musl }
		if got := hostLibc(); got != tc.want {
			t.Errorf("%s: hostLibc() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClaudeReleaseKeyPinAndDigestP45(t *testing.T) {
	t.Parallel()

	if len(ClaudeReleaseKeyFingerprint) != 40 {
		t.Fatalf("ClaudeReleaseKeyFingerprint len = %d, want 40", len(ClaudeReleaseKeyFingerprint))
	}
	for i := 0; i < len(ClaudeReleaseKeyFingerprint); i++ {
		c := ClaudeReleaseKeyFingerprint[i]
		if (c < '0' || c > '9') && (c < 'A' || c > 'F') {
			t.Fatalf("ClaudeReleaseKeyFingerprint contains non-uppercase-hex byte %q", c)
		}
	}

	if !strings.HasPrefix(claudeReleaseKey, "-----BEGIN PGP PUBLIC KEY BLOCK-----") {
		t.Error("claudeReleaseKey missing PGP header")
	}
	if !strings.Contains(claudeReleaseKey, "-----END PGP PUBLIC KEY BLOCK-----") {
		t.Error("claudeReleaseKey missing PGP footer")
	}

	sum := sha256.Sum256([]byte(claudeReleaseKey))
	if got := hex.EncodeToString(sum[:]); got != claudeReleaseKeySHA256 {
		t.Fatalf("sha256(claudeReleaseKey) = %q, want %q", got, claudeReleaseKeySHA256)
	}
}

func TestRefusalKindConstantsUniqueAndNonEmptyP45(t *testing.T) {
	t.Parallel()

	kinds := []string{
		KindUnadmitted,
		KindEditionRequired,
		KindInvalidRequest,
		KindUnsupportedProvider,
		KindUnsupportedPlatform,
		KindUnsupportedSource,
		KindVersionUnknown,
		KindVersionUnsupported,
		KindVerificationUnavailable,
		KindSignatureInvalid,
		KindManifestInvalid,
		KindResponseTooLarge,
		KindTransport,
		KindDigestMismatch,
		KindSizeMismatch,
		KindProbeFailed,
		KindProbeMismatch,
		KindDestinationUnsafe,
		KindDestinationNotWritable,
		KindLocked,
		KindDamaged,
		KindConflict,
		KindPlanChanged,
	}

	seen := make(map[string]bool, len(kinds))
	for _, k := range kinds {
		if k == "" {
			t.Error("found empty refusal kind constant")
			continue
		}
		if k != strings.ToLower(k) || strings.ContainsAny(k, " \t\n") {
			t.Errorf("refusal kind %q must be lowercase snake_case without whitespace", k)
		}
		if seen[k] {
			t.Errorf("duplicate refusal kind constant %q", k)
		}
		seen[k] = true
	}
}
