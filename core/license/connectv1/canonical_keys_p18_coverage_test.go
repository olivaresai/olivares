// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package connectv1

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

type p18ErrReader struct{ err error }

func (r p18ErrReader) Read([]byte) (int, error) { return 0, r.err }

func p18ValidPopMessage() PopMessage {
	return PopMessage{
		BindingEpoch:   0,
		BodySHA256:     BodyDigest([]byte(`{"hello":"world"}`)),
		Challenge:      "chal-1234",
		Exp:            1770000000,
		IdempotencyKey: "idem-key-0001",
		KID:            "sha256:" + strings.Repeat("a", 64),
		Method:         "POST",
		Operation:      OpRefresh,
		Origin:         "https://license.example.invalid",
		Path:           PathRefresh,
		Target:         "dep-01",
	}
}

func TestEncodePopMessageP18(t *testing.T) {
	t.Parallel()

	t.Run("canonical key order and domain field", func(t *testing.T) {
		t.Parallel()
		msg := p18ValidPopMessage()
		msg.BindingEpoch = MaxSafeInteger
		msg.Exp = MaxSafeInteger

		raw, err := EncodePopMessage(msg)
		if err != nil {
			t.Fatalf("EncodePopMessage: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("encoded bytes are not valid JSON: %v (%s)", err, raw)
		}
		if parsed["domain"] != Domain {
			t.Fatalf("domain = %v, want %q", parsed["domain"], Domain)
		}
		// Verify strict lexicographic key order in the wire bytes.
		keys := []string{
			`"binding_epoch":`, `"body_sha256":`, `"challenge":`, `"domain":`,
			`"exp":`, `"idempotency_key":`, `"kid":`, `"method":`,
			`"operation":`, `"origin":`, `"path":`, `"target":`,
		}
		pos := -1
		s := string(raw)
		for _, k := range keys {
			idx := strings.Index(s, k)
			if idx <= pos {
				t.Fatalf("key %s out of order in %s", k, s)
			}
			pos = idx
		}
	})

	t.Run("rejects invalid fields with ErrCanonical", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name   string
			mutate func(*PopMessage)
		}{
			{name: "negative binding epoch", mutate: func(m *PopMessage) { m.BindingEpoch = -1 }},
			{name: "binding epoch above MaxSafeInteger", mutate: func(m *PopMessage) { m.BindingEpoch = MaxSafeInteger + 1 }},
			{name: "zero exp", mutate: func(m *PopMessage) { m.Exp = 0 }},
			{name: "negative exp", mutate: func(m *PopMessage) { m.Exp = -5 }},
			{name: "exp above MaxSafeInteger", mutate: func(m *PopMessage) { m.Exp = MaxSafeInteger + 1 }},
			{name: "uppercase body sha", mutate: func(m *PopMessage) { m.BodySHA256 = strings.Repeat("A", 64) }},
			{name: "short body sha", mutate: func(m *PopMessage) { m.BodySHA256 = "deadbeef" }},
			{name: "empty challenge", mutate: func(m *PopMessage) { m.Challenge = "" }},
			{name: "empty idempotency key", mutate: func(m *PopMessage) { m.IdempotencyKey = "" }},
			{name: "empty kid", mutate: func(m *PopMessage) { m.KID = "" }},
			{name: "empty method", mutate: func(m *PopMessage) { m.Method = "" }},
			{name: "empty operation", mutate: func(m *PopMessage) { m.Operation = "" }},
			{name: "empty origin", mutate: func(m *PopMessage) { m.Origin = "" }},
			{name: "empty path", mutate: func(m *PopMessage) { m.Path = "" }},
			{name: "empty target", mutate: func(m *PopMessage) { m.Target = "" }},
			{name: "invalid utf8 in target", mutate: func(m *PopMessage) { m.Target = string([]byte{0xff, 0xfe}) }},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				m := p18ValidPopMessage()
				tc.mutate(&m)
				if _, err := EncodePopMessage(m); !errors.Is(err, ErrCanonical) {
					t.Fatalf("EncodePopMessage err = %v, want wrapping ErrCanonical", err)
				}
			})
		}
	})
}

func TestAppendJSONStringP18(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain ascii", in: "hello", want: `"hello"`},
		{name: "quotes and backslashes", in: `a"b\c`, want: `"a\"b\\c"`},
		{name: "named whitespace escapes", in: "a\nb\rc\td", want: `"a\nb\rc\td"`},
		{name: "low control bytes as u00xx", in: string([]byte{0x00, 0x08, 0x1f}), want: `"\u0000\u0008\u001f"`},
		{name: "html characters kept verbatim", in: "<>&", want: `"<>&"`},
		{name: "utf8 kept verbatim", in: "caf\u00e9", want: "\"caf\u00e9\""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := string(appendJSONString(nil, tc.in))
			if got != tc.want {
				t.Fatalf("appendJSONString(%q) = %s, want %s", tc.in, got, tc.want)
			}
		})
	}
}

func TestKeysAndSignVerifyP18(t *testing.T) {
	t.Parallel()

	seed := bytes.Repeat([]byte{0x42}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	t.Run("KID and Fingerprint validate length and format", func(t *testing.T) {
		t.Parallel()
		kid, err := KID(pub)
		if err != nil {
			t.Fatalf("KID: %v", err)
		}
		if !strings.HasPrefix(kid, "sha256:") || len(kid) != len("sha256:")+64 {
			t.Fatalf("unexpected KID format: %q", kid)
		}
		fp, err := Fingerprint(pub)
		if err != nil {
			t.Fatalf("Fingerprint: %v", err)
		}
		parts := strings.Split(fp, ":")
		if len(parts) != 8 {
			t.Fatalf("Fingerprint %q has %d colon-separated octets, want 8", fp, len(parts))
		}
		if _, err := KID(ed25519.PublicKey("short")); err == nil {
			t.Fatalf("expected KID error for short key")
		}
		if _, err := Fingerprint(ed25519.PublicKey("short")); err == nil {
			t.Fatalf("expected Fingerprint error for short key")
		}
	})

	t.Run("EncodePublicKey and DecodePublicKey round-trip", func(t *testing.T) {
		t.Parallel()
		enc := EncodePublicKey(pub)
		if strings.Contains(enc, "=") {
			t.Fatalf("expected unpadded base64url, got %q", enc)
		}
		dec, err := DecodePublicKey(enc)
		if err != nil {
			t.Fatalf("DecodePublicKey: %v", err)
		}
		if !bytes.Equal(dec, pub) {
			t.Fatalf("decoded key mismatch")
		}
		if _, err := DecodePublicKey("!!!not-base64!!!"); err == nil {
			t.Fatalf("expected error on invalid base64url")
		}
		if _, err := DecodePublicKey(base64.RawURLEncoding.EncodeToString([]byte("too-short"))); err == nil {
			t.Fatalf("expected error on short decoded key")
		}
	})

	t.Run("Sign and Verify round-trip and negative cases", func(t *testing.T) {
		t.Parallel()
		kid, err := KID(pub)
		if err != nil {
			t.Fatalf("KID: %v", err)
		}
		msg := p18ValidPopMessage()
		msg.KID = kid

		sig, err := Sign(priv, msg)
		if err != nil {
			t.Fatalf("Sign: %v", err)
		}
		if !Verify(pub, msg, sig) {
			t.Fatalf("Verify returned false for valid signature")
		}

		// Tampered message fails verification.
		tampered := msg
		tampered.Target = "dep-02"
		if Verify(pub, tampered, sig) {
			t.Fatalf("Verify succeeded on tampered message")
		}
		// Wrong public key length, malformed signature, wrong signature length, invalid message.
		if Verify(ed25519.PublicKey("short"), msg, sig) {
			t.Fatalf("Verify succeeded on short public key")
		}
		if Verify(pub, msg, "!!!bad-b64!!!") {
			t.Fatalf("Verify succeeded on bad base64")
		}
		if Verify(pub, msg, base64.RawURLEncoding.EncodeToString([]byte("short"))) {
			t.Fatalf("Verify succeeded on short signature")
		}
		invalidMsg := msg
		invalidMsg.Exp = 0
		if Verify(pub, invalidMsg, sig) {
			t.Fatalf("Verify succeeded on non-canonical message")
		}
		if _, err := Sign(ed25519.PrivateKey("short"), msg); err == nil {
			t.Fatalf("expected Sign error on short private key")
		}
		if _, err := Sign(priv, invalidMsg); !errors.Is(err, ErrCanonical) {
			t.Fatalf("Sign invalid message err = %v, want ErrCanonical", err)
		}
	})

	t.Run("NewIdempotencyKey deterministic reader and short reader", func(t *testing.T) {
		t.Parallel()
		key, err := NewIdempotencyKey(bytes.NewReader(bytes.Repeat([]byte{0xab}, 32)))
		if err != nil {
			t.Fatalf("NewIdempotencyKey: %v", err)
		}
		if len(key) != 43 {
			t.Fatalf("idempotency key len = %d, want 43", len(key))
		}
		if _, err := NewIdempotencyKey(bytes.NewReader([]byte{1, 2, 3})); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("short reader err = %v, want ErrUnexpectedEOF", err)
		}
		boom := errors.New("entropy failed")
		if _, err := NewIdempotencyKey(p18ErrReader{err: boom}); !errors.Is(err, boom) {
			t.Fatalf("error reader err = %v, want %v", err, boom)
		}
	})
}
