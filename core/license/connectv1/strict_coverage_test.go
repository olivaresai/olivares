// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package connectv1

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestParseStrictObjectEdgeCasesCoverage(t *testing.T) {
	t.Run("accepts all JSON types escapes and safe integer bounds", func(t *testing.T) {
		doc := fmt.Sprintf(
			`{"t":true,"f":false,"n":null,"max":%d,"min":%d,"zero":0,"arr":[1,2],"empty_arr":[],"empty_obj":{},"esc":"\"\\\/\b\f\n\r\t\u0041\ud83d\ude00"}`,
			MaxSafeInteger, -MaxSafeInteger,
		)
		obj, err := ParseStrictObject([]byte(doc), 4096)
		if err != nil {
			t.Fatalf("ParseStrictObject valid doc err = %v", err)
		}
		if obj["t"] != true || obj["f"] != false || obj["n"] != nil {
			t.Errorf("literals mismatch: t=%v f=%v n=%v", obj["t"], obj["f"], obj["n"])
		}
		if obj["max"] != int64(MaxSafeInteger) || obj["min"] != int64(-MaxSafeInteger) || obj["zero"] != int64(0) {
			t.Errorf("numbers mismatch: max=%v min=%v zero=%v", obj["max"], obj["min"], obj["zero"])
		}
		wantEsc := "\"\\/\b\f\n\r\tA\U0001F600"
		if obj["esc"] != wantEsc {
			t.Errorf("esc = %q, want %q", obj["esc"], wantEsc)
		}
	})

	rejectCases := []struct {
		name  string
		input string
	}{
		{name: "top-level array", input: `[1,2]`},
		{name: "top-level string", input: `"hello"`},
		{name: "top-level bool", input: `true`},
		{name: "top-level null", input: `null`},
		{name: "top-level number", input: `42`},
		{name: "trailing bytes", input: `{"a":1} {}`},
		{name: "duplicate object key", input: `{"a":1,"a":2}`},
		{name: "proto key", input: `{"__proto__":1}`},
		{name: "constructor key", input: `{"constructor":1}`},
		{name: "prototype key", input: `{"prototype":1}`},
		{name: "trailing comma in object", input: `{"a":1,}`},
		{name: "trailing comma in array", input: `{"a":[1,]}`},
		{name: "missing colon", input: `{"a" 1}`},
		{name: "non-string object key", input: `{1:2}`},
		{name: "truncated literal", input: `{"a":tru}`},
		{name: "leading zero number", input: `{"a":01}`},
		{name: "negative sign without digits", input: `{"a":-}`},
		{name: "decimal fraction", input: `{"a":1.5}`},
		{name: "lowercase exponent", input: `{"a":1e2}`},
		{name: "uppercase exponent", input: `{"a":1E2}`},
		{name: "above MaxSafeInteger", input: fmt.Sprintf(`{"a":%d}`, MaxSafeInteger+1)},
		{name: "below negative MaxSafeInteger", input: fmt.Sprintf(`{"a":%d}`, -MaxSafeInteger-1)},
		{name: "invalid escape sequence", input: `{"a":"\x41"}`},
		{name: "dangling escape backslash", input: `{"a":"\`},
		{name: "short unicode escape", input: `{"a":"\u00"}`},
		{name: "non-hex unicode escape", input: `{"a":"\u00zz"}`},
		{name: "high surrogate followed by non-surrogate", input: `{"a":"\ud83d\u0041"}`},
		{name: "unescaped control byte", input: "{\"a\":\"\x01\"}"},
		{name: "unterminated string", input: `{"a":"unterminated}`},
		{name: "unexpected token in array", input: `{"a":[1 2]}`},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseStrictObject([]byte(tc.input), 4096); !errors.Is(err, ErrStrictJSON) {
				t.Errorf("ParseStrictObject(%q) err = %v, want ErrStrictJSON", tc.input, err)
			}
		})
	}
}

func TestStrictFieldExtractorsCoverage(t *testing.T) {
	obj := map[string]any{
		"str":      "hello",
		"empty":    "",
		"null_val": nil,
		"num":      int64(42),
		"neg":      int64(-5),
		"wrong":    true,
	}

	// String
	if got, err := String(obj, "str", 5); err != nil || got != "hello" {
		t.Errorf("String exact limit = (%q, %v)", got, err)
	}
	for _, tc := range []struct {
		key   string
		limit int
	}{
		{"str", 4},    // exceeds limit
		{"empty", 10}, // empty string refused
		{"null_val", 10},
		{"wrong", 10},
		{"missing", 10},
	} {
		if _, err := String(obj, tc.key, tc.limit); !errors.Is(err, ErrStrictJSON) {
			t.Errorf("String(%q, %d) err = %v, want ErrStrictJSON", tc.key, tc.limit, err)
		}
	}

	// NullableString
	if got, ok, err := NullableString(obj, "str", 5); err != nil || !ok || got != "hello" {
		t.Errorf("NullableString(str) = (%q, %v, %v)", got, ok, err)
	}
	if got, ok, err := NullableString(obj, "empty", 5); err != nil || !ok || got != "" {
		t.Errorf("NullableString(empty) = (%q, %v, %v)", got, ok, err)
	}
	if got, ok, err := NullableString(obj, "null_val", 5); err != nil || ok || got != "" {
		t.Errorf("NullableString(null_val) = (%q, %v, %v)", got, ok, err)
	}
	for _, tc := range []struct {
		key   string
		limit int
	}{
		{"str", 4},
		{"wrong", 10},
		{"missing", 10},
	} {
		if _, _, err := NullableString(obj, tc.key, tc.limit); !errors.Is(err, ErrStrictJSON) {
			t.Errorf("NullableString(%q, %d) err = %v, want ErrStrictJSON", tc.key, tc.limit, err)
		}
	}

	// Int
	if got, err := Int(obj, "num", 42); err != nil || got != 42 {
		t.Errorf("Int exact min = (%d, %v)", got, err)
	}
	for _, tc := range []struct {
		key string
		min int64
	}{
		{"num", 43},
		{"neg", 0},
		{"str", 0},
		{"null_val", 0},
		{"missing", 0},
	} {
		if _, err := Int(obj, tc.key, tc.min); !errors.Is(err, ErrStrictJSON) {
			t.Errorf("Int(%q, %d) err = %v, want ErrStrictJSON", tc.key, tc.min, err)
		}
	}

	// NullableInt
	if got, ok, err := NullableInt(obj, "num", 42); err != nil || !ok || got != 42 {
		t.Errorf("NullableInt(num) = (%d, %v, %v)", got, ok, err)
	}
	if got, ok, err := NullableInt(obj, "null_val", 0); err != nil || ok || got != 0 {
		t.Errorf("NullableInt(null_val) = (%d, %v, %v)", got, ok, err)
	}
	for _, tc := range []struct {
		key string
		min int64
	}{
		{"num", 43},
		{"str", 0},
		{"missing", 0},
	} {
		if _, _, err := NullableInt(obj, tc.key, tc.min); !errors.Is(err, ErrStrictJSON) {
			t.Errorf("NullableInt(%q, %d) err = %v, want ErrStrictJSON", tc.key, tc.min, err)
		}
	}
}

func TestEncodePopMessageAndKeysErrorPathsCoverage(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	validMsg := PopMessage{
		BindingEpoch:   1,
		BodySHA256:     strings.Repeat("a", 64),
		Challenge:      "chal-1",
		Exp:            1700000000,
		IdempotencyKey: "idem-0001",
		KID:            "sha256:" + strings.Repeat("b", 64),
		Method:         "POST",
		Operation:      OpRefresh,
		Origin:         "https://licenses.example.test",
		Path:           PathRefresh,
		Target:         "dep_1",
	}

	// Control characters and JSON meta characters are escaped deterministically.
	escapedMsg := validMsg
	escapedMsg.Target = "a\"b\\c\nd\re\tf\x00\x1f"
	encoded, err := EncodePopMessage(escapedMsg)
	if err != nil {
		t.Fatalf("EncodePopMessage escaped: %v", err)
	}
	if !strings.Contains(string(encoded), `"target":"a\"b\\c\nd\re\tf\u0000\u001f"`) {
		t.Errorf("unexpected escaped canonical target: %s", encoded)
	}

	// Canonical validation refusals.
	badMsgs := []struct {
		name   string
		mutate func(*PopMessage)
	}{
		{"negative binding_epoch", func(m *PopMessage) { m.BindingEpoch = -1 }},
		{"overflow binding_epoch", func(m *PopMessage) { m.BindingEpoch = MaxSafeInteger + 1 }},
		{"zero exp", func(m *PopMessage) { m.Exp = 0 }},
		{"uppercase body_sha256", func(m *PopMessage) { m.BodySHA256 = strings.Repeat("A", 64) }},
		{"short body_sha256", func(m *PopMessage) { m.BodySHA256 = strings.Repeat("a", 63) }},
		{"empty challenge", func(m *PopMessage) { m.Challenge = "" }},
		{"empty operation", func(m *PopMessage) { m.Operation = "" }},
	}
	for _, tc := range badMsgs {
		t.Run(tc.name, func(t *testing.T) {
			m := validMsg
			tc.mutate(&m)
			if _, err := EncodePopMessage(m); !errors.Is(err, ErrCanonical) {
				t.Errorf("EncodePopMessage(%s) err = %v, want ErrCanonical", tc.name, err)
			}
		})
	}

	// Keys error paths.
	if _, err := KID(pub[:16]); err == nil {
		t.Error("KID with short key must fail")
	}
	if _, err := Fingerprint(pub[:16]); err == nil {
		t.Error("Fingerprint with short key must fail")
	}
	if _, err := DecodePublicKey("!!!not-base64!!!"); err == nil {
		t.Error("DecodePublicKey with invalid base64 must fail")
	}
	if _, err := DecodePublicKey(base64.RawURLEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Error("DecodePublicKey with wrong length must fail")
	}
	if _, err := Sign(priv[:16], validMsg); err == nil {
		t.Error("Sign with short private key must fail")
	}
	invalidMsg := validMsg
	invalidMsg.Exp = 0
	if _, err := Sign(priv, invalidMsg); !errors.Is(err, ErrCanonical) {
		t.Errorf("Sign with invalid message err = %v, want ErrCanonical", err)
	}

	validSig, err := Sign(priv, validMsg)
	if err != nil {
		t.Fatalf("Sign control: %v", err)
	}
	if Verify(pub[:16], validMsg, validSig) {
		t.Error("Verify with short public key must return false")
	}
	if Verify(pub, validMsg, "!!!not-base64!!!") {
		t.Error("Verify with invalid base64 signature must return false")
	}
	if Verify(pub, validMsg, base64.RawURLEncoding.EncodeToString([]byte("short"))) {
		t.Error("Verify with wrong signature length must return false")
	}
	if Verify(pub, invalidMsg, validSig) {
		t.Error("Verify with non-canonical message must return false")
	}
}
