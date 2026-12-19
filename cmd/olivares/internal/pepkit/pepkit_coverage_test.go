// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pepkit

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestParseBusinessTenantB8(t *testing.T) {
	validTenant := model.NewTenantID()

	cases := []struct {
		name        string
		field       string
		raw         string
		wantTenant  model.TenantID
		wantPresent bool
		wantErrSub  string
	}{
		{
			name:        "empty raw is absent without error",
			field:       "proxy.tenant",
			raw:         "",
			wantTenant:  "",
			wantPresent: false,
		},
		{
			name:        "whitespace-only raw is absent without error",
			field:       "proxy.tenant",
			raw:         " \t\n ",
			wantTenant:  "",
			wantPresent: false,
		},
		{
			name:        "valid business tenant parses cleanly",
			field:       "proxy.tenant",
			raw:         validTenant.String(),
			wantTenant:  validTenant,
			wantPresent: true,
		},
		{
			name:        "valid business tenant with surrounding whitespace parses cleanly",
			field:       "proxy.tenant",
			raw:         "  " + validTenant.String() + "\n",
			wantTenant:  validTenant,
			wantPresent: true,
		},
		{
			name:       "unparseable tenant id is rejected",
			field:      "proxy.tenant",
			raw:        "not-a-uuid",
			wantErrSub: "not a valid tenant id",
		},
		{
			name:       "nil uuid unset sentinel is rejected",
			field:      "hook.tenant",
			raw:        "00000000-0000-0000-0000-000000000000",
			wantErrSub: "unset tenant",
		},
		{
			name:       "reserved system tenant is rejected",
			field:      "hook.tenant",
			raw:        string(model.SystemTenantID),
			wantErrSub: "reserved system tenant",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, present, err := ParseBusinessTenant(tc.field, tc.raw)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.field) {
					t.Fatalf("error %q does not name field %q", err.Error(), tc.field)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErrSub)
				}
				if present {
					t.Fatal("expected present=false on error")
				}
				if got != "" {
					t.Fatalf("expected empty tenant on error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if present != tc.wantPresent {
				t.Fatalf("present = %v, want %v", present, tc.wantPresent)
			}
			if got != tc.wantTenant {
				t.Fatalf("tenant = %q, want %q", got, tc.wantTenant)
			}
		})
	}
}

func TestFirstNonEmptyB8(t *testing.T) {
	cases := []struct {
		name string
		vals []string
		want string
	}{
		{
			name: "no arguments returns empty",
			vals: nil,
			want: "",
		},
		{
			name: "all blank returns empty",
			vals: []string{"", "   ", "\t\n"},
			want: "",
		},
		{
			name: "returns first non-blank verbatim",
			vals: []string{"", "  ", " first ", "second"},
			want: " first ",
		},
		{
			name: "returns first argument when non-blank",
			vals: []string{"alpha", "beta"},
			want: "alpha",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FirstNonEmpty(tc.vals...); got != tc.want {
				t.Fatalf("FirstNonEmpty(%q) = %q, want %q", tc.vals, got, tc.want)
			}
		})
	}
}

func TestWriteLenPrefixed(t *testing.T) {
	hashParts := func(parts ...string) string {
		h := sha256.New()
		for _, p := range parts {
			WriteLenPrefixed(h, []byte(p))
		}
		return hex.EncodeToString(h.Sum(nil))
	}

	t.Run("exact big-endian 8-byte length prefix layout", func(t *testing.T) {
		got := sha256.New()
		WriteLenPrefixed(got, []byte("hi"))

		want := sha256.New()
		_, _ = want.Write([]byte{0, 0, 0, 0, 0, 0, 0, 2, 'h', 'i'})

		if hex.EncodeToString(got.Sum(nil)) != hex.EncodeToString(want.Sum(nil)) {
			t.Fatalf("digest mismatch: got %x, want %x", got.Sum(nil), want.Sum(nil))
		}
	})

	cases := []struct {
		name  string
		left  []string
		right []string
	}{
		{
			name:  "split boundary changes digest",
			left:  []string{"ab", "c"},
			right: []string{"a", "bc"},
		},
		{
			name:  "empty prefix differs from empty suffix",
			left:  []string{"", "a"},
			right: []string{"a", ""},
		},
		{
			name:  "single empty differs from two empties",
			left:  []string{""},
			right: []string{"", ""},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if hashParts(tc.left...) == hashParts(tc.right...) {
				t.Fatalf("expected distinct digests for %q and %q", tc.left, tc.right)
			}
		})
	}
}

func TestAddDelegationMetaB8(t *testing.T) {
	cases := []struct {
		name        string
		isDelegated bool
		actAs       string
		wantHasKeys bool
	}{
		{
			name:        "non-delegated leaves metadata untouched",
			isDelegated: false,
			actAs:       "alice@example.com",
			wantHasKeys: false,
		},
		{
			name:        "delegated records both fields and preserves existing keys",
			isDelegated: true,
			actAs:       "alice@example.com",
			wantHasKeys: true,
		},
		{
			name:        "delegated with empty actAs still marks is_delegated",
			isDelegated: true,
			actAs:       "",
			wantHasKeys: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meta := map[string]any{"existing": "value"}
			AddDelegationMeta(meta, tc.isDelegated, tc.actAs)

			if meta["existing"] != "value" {
				t.Fatalf("existing key altered: %#v", meta["existing"])
			}
			_, hasDelegated := meta["is_delegated"]
			_, hasActAs := meta["act_as"]
			if hasDelegated != tc.wantHasKeys || hasActAs != tc.wantHasKeys {
				t.Fatalf("delegation keys presence = (%v, %v), want (%v, %v)", hasDelegated, hasActAs, tc.wantHasKeys, tc.wantHasKeys)
			}
			if tc.wantHasKeys {
				if meta["is_delegated"] != true {
					t.Fatalf("is_delegated = %#v, want true", meta["is_delegated"])
				}
				if meta["act_as"] != tc.actAs {
					t.Fatalf("act_as = %#v, want %q", meta["act_as"], tc.actAs)
				}
			}
		})
	}
}

func TestReanchorTimeoutB8(t *testing.T) {
	if ReanchorTimeout != 5*time.Second {
		t.Fatalf("ReanchorTimeout = %v, want %v", ReanchorTimeout, 5*time.Second)
	}
}
