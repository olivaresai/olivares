// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pepkit

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestParseBusinessTenantBlankAndValidP36(t *testing.T) {
	for _, blank := range []string{"", " ", "\t\r\n  "} {
		tid, present, err := ParseBusinessTenant("tenant", blank)
		if err != nil {
			t.Fatalf("ParseBusinessTenant(%q) unexpected error: %v", blank, err)
		}
		if present {
			t.Fatalf("ParseBusinessTenant(%q) present = true, want false", blank)
		}
		if tid != "" {
			t.Fatalf("ParseBusinessTenant(%q) tid = %q, want empty", blank, tid)
		}
	}

	want := model.NewTenantID()
	upperWithSpaces := "  " + strings.ToUpper(string(want)) + "\t"
	got, present, err := ParseBusinessTenant("proxy.tenant", upperWithSpaces)
	if err != nil {
		t.Fatalf("ParseBusinessTenant(valid) unexpected error: %v", err)
	}
	if !present {
		t.Fatal("ParseBusinessTenant(valid) present = false, want true")
	}
	if got != want {
		t.Fatalf("ParseBusinessTenant(valid) = %q, want %q", got, want)
	}
}

func TestParseBusinessTenantRejectsInvalidZeroAndSystemP36(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantSub string
	}{
		{name: "malformed", raw: "not-a-uuid", wantSub: "not a valid tenant id"},
		{name: "nil_uuid", raw: "00000000-0000-0000-0000-000000000000", wantSub: "unset tenant"},
		{name: "system_lower", raw: string(model.SystemTenantID), wantSub: "reserved system tenant"},
		{name: "system_upper", raw: strings.ToUpper(string(model.SystemTenantID)), wantSub: "reserved system tenant"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tid, present, err := ParseBusinessTenant("config.tenant", tc.raw)
			if err == nil {
				t.Fatalf("ParseBusinessTenant(%q) succeeded with tid=%q present=%v; want error", tc.raw, tid, present)
			}
			if present {
				t.Fatalf("ParseBusinessTenant(%q) present = true on error", tc.raw)
			}
			if tid != "" {
				t.Fatalf("ParseBusinessTenant(%q) tid = %q on error, want empty", tc.raw, tid)
			}
			if !strings.Contains(err.Error(), "config.tenant") || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want field name and %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestFirstNonEmptyP36(t *testing.T) {
	if got := FirstNonEmpty(); got != "" {
		t.Fatalf("FirstNonEmpty() = %q, want empty", got)
	}
	if got := FirstNonEmpty("", "   ", "\t\n"); got != "" {
		t.Fatalf("FirstNonEmpty(blanks) = %q, want empty", got)
	}
	// Preserves the exact original string of the first non-blank value.
	if got := FirstNonEmpty("", " \t ", "  alpha  ", "beta"); got != "  alpha  " {
		t.Fatalf("FirstNonEmpty = %q, want %q", got, "  alpha  ")
	}
	if got := FirstNonEmpty("first", "second"); got != "first" {
		t.Fatalf("FirstNonEmpty = %q, want %q", got, "first")
	}
}

func TestWriteLenPrefixedInjectiveAndExactEncodingP36(t *testing.T) {
	h1 := sha256.New()
	WriteLenPrefixed(h1, []byte("ab"))
	WriteLenPrefixed(h1, []byte("c"))

	h2 := sha256.New()
	WriteLenPrefixed(h2, []byte("a"))
	WriteLenPrefixed(h2, []byte("bc"))

	if hex.EncodeToString(h1.Sum(nil)) == hex.EncodeToString(h2.Sum(nil)) {
		t.Fatal("WriteLenPrefixed collided for (\"ab\",\"c\") vs (\"a\",\"bc\")")
	}

	// Verify exact big-endian uint64 length prefix for empty and non-empty inputs.
	got := sha256.New()
	WriteLenPrefixed(got, nil)
	WriteLenPrefixed(got, []byte("hello"))

	want := sha256.New()
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], 0)
	_, _ = want.Write(lenBuf[:])
	binary.BigEndian.PutUint64(lenBuf[:], 5)
	_, _ = want.Write(lenBuf[:])
	_, _ = want.Write([]byte("hello"))

	if hex.EncodeToString(got.Sum(nil)) != hex.EncodeToString(want.Sum(nil)) {
		t.Fatalf("WriteLenPrefixed digest = %x, want %x", got.Sum(nil), want.Sum(nil))
	}
}

func TestAddDelegationMetaAndConstantsP36(t *testing.T) {
	meta := map[string]any{"existing": "keep"}
	AddDelegationMeta(meta, false, "alice")
	if _, ok := meta["is_delegated"]; ok {
		t.Fatalf("is_delegated set when isDelegated=false: %+v", meta)
	}
	if _, ok := meta["act_as"]; ok {
		t.Fatalf("act_as set when isDelegated=false: %+v", meta)
	}
	if meta["existing"] != "keep" {
		t.Fatalf("existing key altered: %+v", meta)
	}

	AddDelegationMeta(meta, true, "bob")
	if got, ok := meta["is_delegated"].(bool); !ok || !got {
		t.Fatalf("is_delegated = %v (%T), want true", meta["is_delegated"], meta["is_delegated"])
	}
	if got, ok := meta["act_as"].(string); !ok || got != "bob" {
		t.Fatalf("act_as = %v (%T), want %q", meta["act_as"], meta["act_as"], "bob")
	}

	if ReanchorTimeout != 5*time.Second {
		t.Fatalf("ReanchorTimeout = %v, want 5s", ReanchorTimeout)
	}

	cb := CircuitBreakerState{
		State:    "open",
		RuleRef:  "rule-1",
		ResetsAt: "2026-07-09T12:00:00Z",
	}
	if cb.State != "open" || cb.RuleRef != "rule-1" || cb.ResetsAt == "" {
		t.Fatalf("CircuitBreakerState = %+v", cb)
	}
}
