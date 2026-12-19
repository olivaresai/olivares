// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRefusalErrorAndUnwrap(t *testing.T) {
	cause := errors.New("checksum mismatch")

	cases := []struct {
		name       string
		err        error
		wantString string
		wantKind   string
		wantCause  error
	}{
		{
			name:       "nil underlying error returns kind only",
			err:        &Refusal{Kind: KindInvalidRequest, Err: nil},
			wantString: KindInvalidRequest,
			wantKind:   KindInvalidRequest,
			wantCause:  nil,
		},
		{
			name:       "non-nil underlying error formats kind and cause",
			err:        &Refusal{Kind: KindDigestMismatch, Err: cause},
			wantString: KindDigestMismatch + ": checksum mismatch",
			wantKind:   KindDigestMismatch,
			wantCause:  cause,
		},
		{
			name:       "refuse helper wraps formatted cause",
			err:        refuse(KindSignatureInvalid, "artifact %s failed: %w", "cli", cause),
			wantString: KindSignatureInvalid + ": artifact cli failed: checksum mismatch",
			wantKind:   KindSignatureInvalid,
			wantCause:  cause,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.wantString {
				t.Fatalf("Error() = %q, want %q", got, tc.wantString)
			}
			if got := KindOf(tc.err); got != tc.wantKind {
				t.Fatalf("KindOf() = %q, want %q", got, tc.wantKind)
			}
			if tc.wantCause != nil {
				if !errors.Is(tc.err, tc.wantCause) {
					t.Fatalf("expected errors.Is(err, %v) to be true", tc.wantCause)
				}
			} else if r, ok := tc.err.(*Refusal); ok && r.Unwrap() != nil {
				t.Fatalf("Unwrap() = %v, want nil", r.Unwrap())
			}
		})
	}
}

func TestKindOf(t *testing.T) {
	baseRefusal := refuse(KindPlanChanged, "plan drift detected")

	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "nil error returns empty kind",
			err:  nil,
			want: "",
		},
		{
			name: "plain error returns empty kind",
			err:  errors.New("ordinary failure"),
			want: "",
		},
		{
			name: "direct refusal returns its kind",
			err:  baseRefusal,
			want: KindPlanChanged,
		},
		{
			name: "single-wrapped refusal returns its kind",
			err:  fmt.Errorf("install failed: %w", baseRefusal),
			want: KindPlanChanged,
		},
		{
			name: "double-wrapped refusal returns its kind",
			err:  fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", baseRefusal)),
			want: KindPlanChanged,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := KindOf(tc.err); got != tc.want {
				t.Fatalf("KindOf() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRefusalKindsDistinctAndNonEmpty(t *testing.T) {
	allKinds := []string{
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

	seen := make(map[string]bool, len(allKinds))
	for _, kind := range allKinds {
		if strings.TrimSpace(kind) == "" {
			t.Fatal("encountered empty refusal kind constant")
		}
		if seen[kind] {
			t.Fatalf("duplicate refusal kind constant %q", kind)
		}
		seen[kind] = true

		err := refuse(kind, "reason for %s", kind)
		if got := KindOf(err); got != kind {
			t.Fatalf("KindOf(refuse(%q)) = %q, want %q", kind, got, kind)
		}
	}
}
