// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pepkit

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestParseBusinessTenant(t *testing.T) {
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
			name:        "empty string is absent",
			field:       "tenant",
			raw:         "",
			wantTenant:  "",
			wantPresent: false,
		},
		{
			name:        "whitespace only is absent",
			field:       "tenant",
			raw:         "   \t\n  ",
			wantTenant:  "",
			wantPresent: false,
		},
		{
			name:        "valid canonical business tenant",
			field:       "proxy.tenant",
			raw:         string(validTenant),
			wantTenant:  validTenant,
			wantPresent: true,
		},
		{
			name:        "valid uppercase business tenant trimmed and normalized",
			field:       "proxy.tenant",
			raw:         "  " + strings.ToUpper(string(validTenant)) + "\n",
			wantTenant:  validTenant,
			wantPresent: true,
		},
		{
			name:        "unparseable tenant fails closed",
			field:       "proxy.tenant",
			raw:         "not-a-valid-uuid",
			wantTenant:  "",
			wantPresent: false,
			wantErrSub:  "is not a valid tenant id",
		},
		{
			name:        "nil uuid unset sentinel fails closed",
			field:       "gate.tenant",
			raw:         "00000000-0000-0000-0000-000000000000",
			wantTenant:  "",
			wantPresent: false,
			wantErrSub:  "is the unset tenant, not a business tenant",
		},
		{
			name:        "padded nil uuid fails closed",
			field:       "gate.tenant",
			raw:         " 00000000-0000-0000-0000-000000000000 ",
			wantTenant:  "",
			wantPresent: false,
			wantErrSub:  "is the unset tenant, not a business tenant",
		},
		{
			name:        "reserved system tenant fails closed",
			field:       "policy.tenant",
			raw:         string(model.SystemTenantID),
			wantTenant:  "",
			wantPresent: false,
			wantErrSub:  "is the reserved system tenant, not a business tenant",
		},
		{
			name:        "uppercase reserved system tenant fails closed",
			field:       "policy.tenant",
			raw:         strings.ToUpper(string(model.SystemTenantID)),
			wantTenant:  "",
			wantPresent: false,
			wantErrSub:  "is the reserved system tenant, not a business tenant",
		},
		{
			name:        "padded reserved system tenant fails closed",
			field:       "policy.tenant",
			raw:         "  " + string(model.SystemTenantID) + "\t",
			wantTenant:  "",
			wantPresent: false,
			wantErrSub:  "is the reserved system tenant, not a business tenant",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotTenant, gotPresent, err := ParseBusinessTenant(tc.field, tc.raw)
			if tc.wantErrSub != "" {
				if err == nil {
					t.Fatalf("ParseBusinessTenant(%q, %q) error = nil, want substring %q", tc.field, tc.raw, tc.wantErrSub)
				}
				if !strings.Contains(err.Error(), tc.field) {
					t.Errorf("error %q does not mention field %q", err.Error(), tc.field)
				}
				if !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Errorf("error %q does not contain %q", err.Error(), tc.wantErrSub)
				}
				if gotTenant != "" || gotPresent {
					t.Errorf("on error got (%q, %v), want (\"\", false)", gotTenant, gotPresent)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseBusinessTenant(%q, %q) unexpected error: %v", tc.field, tc.raw, err)
			}
			if gotTenant != tc.wantTenant || gotPresent != tc.wantPresent {
				t.Errorf("ParseBusinessTenant(%q, %q) = (%q, %v), want (%q, %v)",
					tc.field, tc.raw, gotTenant, gotPresent, tc.wantTenant, tc.wantPresent)
			}
		})
	}
}

func TestFirstNonEmpty(t *testing.T) {
	cases := []struct {
		name string
		vals []string
		want string
	}{
		{name: "no arguments", vals: nil, want: ""},
		{name: "all empty", vals: []string{"", "", ""}, want: ""},
		{name: "all whitespace", vals: []string{" ", "\t", "\n\r "}, want: ""},
		{name: "first element", vals: []string{"alpha", "beta"}, want: "alpha"},
		{name: "skips blanks", vals: []string{"", "   ", "\t", "second", "third"}, want: "second"},
		{name: "preserves surrounding whitespace of match", vals: []string{" ", "  padded  ", "other"}, want: "  padded  "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FirstNonEmpty(tc.vals...); got != tc.want {
				t.Errorf("FirstNonEmpty(%q) = %q, want %q", tc.vals, got, tc.want)
			}
		})
	}
}

func TestWriteLenPrefixedEncodingAndInjectivity(t *testing.T) {
	payloads := [][]byte{
		nil,
		{},
		[]byte("hello"),
		{0x00, 0x01, 0xff, 0xfe},
	}

	for _, payload := range payloads {
		gotHash := sha256.New()
		WriteLenPrefixed(gotHash, payload)

		wantHash := sha256.New()
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(payload)))
		_, _ = wantHash.Write(lenBuf[:])
		_, _ = wantHash.Write(payload)

		if !bytes.Equal(gotHash.Sum(nil), wantHash.Sum(nil)) {
			t.Errorf("WriteLenPrefixed(%x) digest mismatch", payload)
		}
	}

	// nil and empty byte slices encode identically (8-byte zero length prefix).
	hNil := sha256.New()
	WriteLenPrefixed(hNil, nil)
	hEmpty := sha256.New()
	WriteLenPrefixed(hEmpty, []byte{})
	if !bytes.Equal(hNil.Sum(nil), hEmpty.Sum(nil)) {
		t.Error("nil and empty slices produced different length-prefixed hashes")
	}

	// Injectivity: ("ab", "c"), ("a", "bc"), and ("abc") must all hash differently.
	h1 := sha256.New()
	WriteLenPrefixed(h1, []byte("ab"))
	WriteLenPrefixed(h1, []byte("c"))

	h2 := sha256.New()
	WriteLenPrefixed(h2, []byte("a"))
	WriteLenPrefixed(h2, []byte("bc"))

	h3 := sha256.New()
	WriteLenPrefixed(h3, []byte("abc"))

	if bytes.Equal(h1.Sum(nil), h2.Sum(nil)) {
		t.Error(`("ab", "c") collided with ("a", "bc")`)
	}
	if bytes.Equal(h1.Sum(nil), h3.Sum(nil)) {
		t.Error(`("ab", "c") collided with ("abc")`)
	}
	if bytes.Equal(h2.Sum(nil), h3.Sum(nil)) {
		t.Error(`("a", "bc") collided with ("abc")`)
	}
}

func TestReanchorTimeout(t *testing.T) {
	if ReanchorTimeout != 5*time.Second {
		t.Fatalf("ReanchorTimeout = %v, want %v", ReanchorTimeout, 5*time.Second)
	}
}

func TestAddDelegationMeta(t *testing.T) {
	t.Run("not delegated leaves map untouched", func(t *testing.T) {
		meta := map[string]any{"existing": "value"}
		AddDelegationMeta(meta, false, "alice@example.com")
		if len(meta) != 1 || meta["existing"] != "value" {
			t.Fatalf("meta = %v, want only existing key", meta)
		}
		if _, ok := meta["is_delegated"]; ok {
			t.Error("unexpected is_delegated key when isDelegated is false")
		}
		if _, ok := meta["act_as"]; ok {
			t.Error("unexpected act_as key when isDelegated is false")
		}
	})

	t.Run("not delegated with nil map does not panic", func(t *testing.T) {
		AddDelegationMeta(nil, false, "alice@example.com")
	})

	t.Run("delegated records both fields and preserves existing entries", func(t *testing.T) {
		meta := map[string]any{"decision_id": "dec-1"}
		AddDelegationMeta(meta, true, "alice@example.com")
		if meta["decision_id"] != "dec-1" {
			t.Errorf("decision_id = %v, want dec-1", meta["decision_id"])
		}
		if got, ok := meta["is_delegated"].(bool); !ok || !got {
			t.Errorf("is_delegated = %v (%T), want true", meta["is_delegated"], meta["is_delegated"])
		}
		if got, ok := meta["act_as"].(string); !ok || got != "alice@example.com" {
			t.Errorf("act_as = %v (%T), want alice@example.com", meta["act_as"], meta["act_as"])
		}
	})

	t.Run("delegated with empty actAs still writes keys", func(t *testing.T) {
		meta := map[string]any{}
		AddDelegationMeta(meta, true, "")
		if got, ok := meta["is_delegated"].(bool); !ok || !got {
			t.Errorf("is_delegated = %v, want true", meta["is_delegated"])
		}
		if got, ok := meta["act_as"].(string); !ok || got != "" {
			t.Errorf("act_as = %q (%v), want empty string present", got, ok)
		}
	})
}

func TestCircuitBreakerState(t *testing.T) {
	st := CircuitBreakerState{
		State:    "open",
		RuleRef:  "rule-cost-cap",
		ResetsAt: "2026-12-14T20:00:00Z",
	}
	if st.State != "open" || st.RuleRef != "rule-cost-cap" || st.ResetsAt != "2026-12-14T20:00:00Z" {
		t.Fatalf("unexpected CircuitBreakerState: %+v", st)
	}
}
