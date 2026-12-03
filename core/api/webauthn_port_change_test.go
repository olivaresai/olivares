// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"
)

// A passkey registered before the console's port changes still proves the person after it
// (the Community source row 3): the relying party is the server's name, not its port,
// so the same credential completes the ceremony at the new address.
func TestPasskeyRegisteredBeforeAPortChangeStillWorksAfterIt(t *testing.T) {
	h := newHarness(t) // No RP pin or declared address: the relying party comes from each request.
	token := h.adminLogin()
	h.confirmPassword(token) // a passkey set up in this session counts for it with the password proven
	soft := newSoftAuthenticator(t)

	before := "https://example.com:8443"
	opts := h.do("POST", before+"/v1/auth/webauthn/register/options", token, nil, nil)
	if opts.code != http.StatusOK {
		t.Fatalf("register options = %d %s", opts.code, opts.raw)
	}
	if r := h.do("POST", before+"/v1/auth/webauthn/register", token,
		map[string]any{"credential": soft.register(t, opts, flagUP|flagUV|flagAT, before)}, nil); r.code != http.StatusOK {
		t.Fatalf("register at %s = %d %s", before, r.code, r.raw)
	}

	for _, after := range []string{"https://example.com:9443", "https://example.com"} {
		opts := h.do("POST", after+"/v1/auth/webauthn/authenticate/options", token, nil, nil)
		if opts.code != http.StatusOK {
			t.Fatalf("step-up options at %s = %d %s", after, opts.code, opts.raw)
		}
		if pk := opts.body["publicKey"].(map[string]any); pk["rpId"] != testRPID {
			t.Fatalf("step-up RP ID at %s = %v, want %s", after, pk["rpId"], testRPID)
		}
		r := h.do("POST", after+"/v1/auth/webauthn/authenticate", token,
			map[string]any{"credential": soft.assert(t, opts, flagUP|flagUV, after, false)}, nil)
		if r.code != http.StatusOK || r.body["aal"] != float64(3) {
			t.Fatalf("the passkey made at %s, used at %s = %d %s, want AAL3", before, after, r.code, r.raw)
		}
	}
}
