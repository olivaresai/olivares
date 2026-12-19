// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package canon

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestZeroHashReturnsFreshSliceCoverage(t *testing.T) {
	z1 := ZeroHash()
	if len(z1) != hashLen {
		t.Fatalf("len(ZeroHash()) = %d, want %d", len(z1), hashLen)
	}
	for i, b := range z1 {
		if b != 0 {
			t.Fatalf("ZeroHash()[%d] = %d, want 0", i, b)
		}
	}
	z1[0] = 0xFF
	z2 := ZeroHash()
	if z2[0] != 0 {
		t.Fatal("mutating ZeroHash() affected a subsequent ZeroHash() call")
	}
}

func TestCanonicalMetaEdgeCasesCoverage(t *testing.T) {
	t.Run("empty map and nil map both return empty JSON object", func(t *testing.T) {
		for name, m := range map[string]map[string]any{
			"nil":   nil,
			"empty": {},
		} {
			got, err := CanonicalMeta(m)
			if err != nil {
				t.Fatalf("%s: CanonicalMeta error: %v", name, err)
			}
			if got != "{}" {
				t.Errorf("%s: CanonicalMeta = %q, want %q", name, got, "{}")
			}
		}
	})

	t.Run("nested maps canonicalize deterministically", func(t *testing.T) {
		m1 := map[string]any{"z": map[string]any{"b": 2, "a": 1}, "a": "ok"}
		m2 := map[string]any{"a": "ok", "z": map[string]any{"a": 1, "b": 2}}
		c1, err := CanonicalMeta(m1)
		if err != nil {
			t.Fatalf("CanonicalMeta(m1): %v", err)
		}
		c2, err := CanonicalMeta(m2)
		if err != nil {
			t.Fatalf("CanonicalMeta(m2): %v", err)
		}
		if c1 != c2 {
			t.Errorf("nested canonical meta diverged: %q vs %q", c1, c2)
		}
	})

	t.Run("unmarshalable values return error", func(t *testing.T) {
		cases := []struct {
			name string
			meta map[string]any
		}{
			{"NaN float", map[string]any{"score": math.NaN()}},
			{"Inf float", map[string]any{"score": math.Inf(1)}},
			{"channel", map[string]any{"ch": make(chan int)}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := CanonicalMeta(tc.meta); err == nil {
					t.Errorf("CanonicalMeta(%s) succeeded, want error", tc.name)
				}
			})
		}
	})
}

func TestValidateBlindCoverage(t *testing.T) {
	cases := []struct {
		name    string
		blind   []byte
		wantErr bool
	}{
		{"nil legacy blind", nil, false},
		{"exact 32-byte blind", bytes.Repeat([]byte{0x42}, BlindLen), false},
		{"empty non-nil slice", []byte{}, true},
		{"short 1-byte blind", []byte{0x01}, true},
		{"31-byte blind", bytes.Repeat([]byte{0x01}, BlindLen-1), true},
		{"33-byte blind", bytes.Repeat([]byte{0x01}, BlindLen+1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateBlind(tc.blind)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateBlind err = %v, wantErr = %t", err, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, ErrMalformedBlind) {
				t.Errorf("err = %v, want ErrMalformedBlind", err)
			}
		})
	}
}

func TestEventValidateAllBranchesCoverage(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Event)
		wantErr string
	}{
		{
			name:   "valid with 32-byte payload hash",
			mutate: func(e *Event) { e.PayloadHash = bytes.Repeat([]byte{0x77}, hashLen) },
		},
		{
			name:   "valid with empty payload slice",
			mutate: func(e *Event) { e.PayloadHash = []byte{} },
		},
		{
			name:    "nil prev hash rejected",
			mutate:  func(e *Event) { e.PrevHash = nil },
			wantErr: "prev hash",
		},
		{
			name:    "long prev hash rejected",
			mutate:  func(e *Event) { e.PrevHash = bytes.Repeat([]byte{0x02}, hashLen+1) },
			wantErr: "prev hash",
		},
		{
			name:    "short meta commitment rejected",
			mutate:  func(e *Event) { e.MetaCommitment = bytes.Repeat([]byte{0x01}, hashLen-1) },
			wantErr: "meta commitment",
		},
		{
			name:    "short payload hash rejected",
			mutate:  func(e *Event) { e.PayloadHash = bytes.Repeat([]byte{0x03}, hashLen-1) },
			wantErr: "payload hash",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := sampleEvent()
			tc.mutate(&e)
			err := e.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestFixedHelperAndPayloadZeroHashEquivalenceCoverage(t *testing.T) {
	t.Run("fixed pads short and truncates long", func(t *testing.T) {
		if got := fixed(nil); !bytes.Equal(got, ZeroHash()) {
			t.Errorf("fixed(nil) = %x, want ZeroHash", got)
		}
		short := fixed([]byte{0xAA, 0xBB})
		if len(short) != hashLen || short[0] != 0xAA || short[1] != 0xBB || short[2] != 0 {
			t.Errorf("fixed(short) = %x", short)
		}
		longIn := bytes.Repeat([]byte{0xCD}, hashLen+8)
		longOut := fixed(longIn)
		if len(longOut) != hashLen || !bytes.Equal(longOut, longIn[:hashLen]) {
			t.Errorf("fixed(long) = %x", longOut)
		}
	})

	t.Run("nil payload hash equals ZeroHash in EventHash", func(t *testing.T) {
		eNil := sampleEvent()
		eNil.PayloadHash = nil
		eZero := sampleEvent()
		eZero.PayloadHash = ZeroHash()
		if !bytes.Equal(mustHash(t, eNil), mustHash(t, eZero)) {
			t.Fatal("nil PayloadHash and ZeroHash() produced different EventHashes")
		}
	})
}
