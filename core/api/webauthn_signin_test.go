// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// Signing in with a passkey (EDITIONS.md I2, journey J2). A person registers a
// passkey, signs out, and signs in with that passkey alone: the options name no
// account, the assertion's user handle does, and the session opens at the
// passkey's assurance, so choosing Passkey as the extra check works from it.
// Every assertion here is a real ES256 signature from the software
// authenticator, verified by the real path.

// userHandleFrom is the user handle a discoverable passkey returns: the user id
// registration's options gave the authenticator.
func userHandleFrom(t *testing.T, creation resp) string {
	t.Helper()
	pk := creation.body["publicKey"].(map[string]any)
	id, _ := pk["user"].(map[string]any)["id"].(string)
	if id == "" {
		t.Fatalf("creation options carry no user id: %s", creation.raw)
	}
	return id
}

// signInAssertion is the browser's answer to a sign-in ceremony: an assertion
// carrying the user handle, as a discoverable credential gives it.
func (a *softAuthenticator) signInAssertion(t *testing.T, options resp, flags byte, handle string) map[string]any {
	t.Helper()
	m := a.assert(t, options, flags, testOrigin, false)
	m["response"].(map[string]any)["userHandle"] = handle
	return m
}

// registeredPasskey signs the first administrator in with the password,
// registers a passkey and returns it with its user handle.
func registeredPasskey(t *testing.T, h *harness) (*softAuthenticator, string) {
	t.Helper()
	token := h.adminLogin()
	h.confirmPassword(token) // a first passkey is registered with the password proven
	soft := newSoftAuthenticator(t)
	opts := h.do("POST", "/v1/auth/webauthn/register/options", token, nil, nil)
	if opts.code != http.StatusOK {
		t.Fatalf("register options = %d %s", opts.code, opts.raw)
	}
	pk := opts.body["publicKey"].(map[string]any)
	if sel, _ := pk["authenticatorSelection"].(map[string]any); sel["residentKey"] != "preferred" {
		t.Fatalf("registration must ask for a discoverable passkey where the authenticator can make one: %s", opts.raw)
	}
	r := h.do("POST", "/v1/auth/webauthn/register", token,
		map[string]any{"credential": soft.register(t, opts, flagUP|flagUV|flagAT, testOrigin)}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("register = %d %s", r.code, r.raw)
	}
	return soft, userHandleFrom(t, opts)
}

func signInOptions(t *testing.T, h *harness) resp {
	t.Helper()
	opts := h.do("POST", "/v1/auth/webauthn/sign-in/options", "", nil, nil)
	if opts.code != http.StatusOK {
		t.Fatalf("sign-in options = %d %s", opts.code, opts.raw)
	}
	return opts
}

func TestPasskeySignIn(t *testing.T) {
	h := newHarness(t)

	info := h.do("GET", "/v1/server-info", "", nil, nil)
	if info.code != http.StatusOK || info.body["passkey_sign_in"] != true {
		t.Fatalf("server-info at a host name must offer the passkey sign-in: %d %s", info.code, info.raw)
	}

	soft, handle := registeredPasskey(t, h)

	opts := signInOptions(t, h)
	pk := opts.body["publicKey"].(map[string]any)
	if pk["userVerification"] != "required" {
		t.Fatalf("sign-in options must require user verification: %s", opts.raw)
	}
	if pk["rpId"] != testRPID {
		t.Fatalf("sign-in relying party = %v, want %s", pk["rpId"], testRPID)
	}
	// Nothing in the options depends on an account: no allow-list.
	if allowed, _ := pk["allowCredentials"].([]any); len(allowed) != 0 {
		t.Fatalf("sign-in options must name no credential: %s", opts.raw)
	}

	r := h.do("POST", "/v1/auth/webauthn/sign-in", "",
		map[string]any{"credential": soft.signInAssertion(t, opts, flagUP|flagUV, handle)}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("passkey sign-in = %d %s", r.code, r.raw)
	}
	token, _ := r.body["token"].(string)
	if token == "" {
		t.Fatalf("passkey sign-in returned no session: %s", r.raw)
	}
	aal, amr := whoamiAAL(t, h, token)
	if aal != 3 || len(amr) != 1 || amr[0] != "webauthn" {
		t.Fatalf("passkey session aal/amr = %d %v, want 3 [webauthn]", aal, amr)
	}

	// The extra check: choosing Passkey from the session the passkey opened.
	put := h.do("PUT", "/v1/auth/step-up-policy", token, map[string]any{"admin_step_up": "passkey"}, nil)
	if put.code != http.StatusOK {
		t.Fatalf("choosing Passkey as the extra check from a passkey sign-in = %d %s", put.code, put.raw)
	}

	// The assertion's challenge was used: the same answer does not sign in twice.
	again := h.do("POST", "/v1/auth/webauthn/sign-in", "",
		map[string]any{"credential": soft.signInAssertion(t, opts, flagUP|flagUV, handle)}, nil)
	if again.code != http.StatusUnauthorized {
		t.Fatalf("replayed sign-in challenge = %d %s, want 401", again.code, again.raw)
	}
}

// Each refusal runs on its own server: five failures from one address trip the
// login throttle, which would answer the next case 429 instead of judging it.
func TestPasskeySignInRefusals(t *testing.T) {
	cases := []struct {
		name       string
		credential func(soft *softAuthenticator, opts resp, handle string) map[string]any
	}{
		{"user not verified", func(soft *softAuthenticator, opts resp, handle string) map[string]any {
			return soft.signInAssertion(t, opts, flagUP, handle)
		}},
		{"bad signature", func(soft *softAuthenticator, opts resp, handle string) map[string]any {
			m := soft.assert(t, opts, flagUP|flagUV, testOrigin, true)
			m["response"].(map[string]any)["userHandle"] = handle
			return m
		}},
		{"unregistered passkey", func(_ *softAuthenticator, opts resp, handle string) map[string]any {
			return newSoftAuthenticator(t).signInAssertion(t, opts, flagUP|flagUV, handle)
		}},
		{"no user handle", func(soft *softAuthenticator, opts resp, _ string) map[string]any {
			return soft.assert(t, opts, flagUP|flagUV, testOrigin, false)
		}},
		{"cloned authenticator", func(soft *softAuthenticator, opts resp, handle string) map[string]any {
			soft.signCount = 0 // behind the count the server holds
			return soft.signInAssertion(t, opts, flagUP|flagUV, handle)
		}},
		{"challenge never issued", func(soft *softAuthenticator, _ resp, handle string) map[string]any {
			forged := resp{body: map[string]any{"publicKey": map[string]any{
				"challenge": b64url([]byte("never-issued-challenge-0123456789")),
			}}}
			return soft.signInAssertion(t, forged, flagUP|flagUV, handle)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			soft, handle := registeredPasskey(t, h)
			opts := signInOptions(t, h)
			r := h.do("POST", "/v1/auth/webauthn/sign-in", "",
				map[string]any{"credential": tc.credential(soft, opts, handle)}, nil)
			if r.code != http.StatusUnauthorized {
				t.Fatalf("sign-in = %d %s, want 401", r.code, r.raw)
			}
			if r.body["token"] != nil {
				t.Fatalf("a refused sign-in returned a session: %s", r.raw)
			}
		})
	}
}

// At an IP address no passkey can be used: server-info says so, and the
// ceremony answers the relying-party refusal the console draws.
func TestPasskeySignInAtAnIPAddress(t *testing.T) {
	h := newHarness(t)
	h.adminLogin() // setup done: before it every public route answers setup_required
	const base = "http://192.0.2.10"
	info := h.do("GET", base+"/v1/server-info", "", nil, nil)
	if info.code != http.StatusOK || info.body["passkey_sign_in"] != false {
		t.Fatalf("server-info at an IP address must not offer the passkey sign-in: %d %s", info.code, info.raw)
	}
	opts := h.do("POST", base+"/v1/auth/webauthn/sign-in/options", "", nil, nil)
	if opts.code != http.StatusServiceUnavailable || opts.body["error"].(map[string]any)["code"] != "webauthn_relying_party_unusable" {
		t.Fatalf("sign-in options at an IP address = %d %s, want 503 webauthn_relying_party_unusable", opts.code, opts.raw)
	}
}

// The console signs in with a passkey into its cookie session, as it does with a
// password: a cookie left from an expired session does not stand in the way, and
// a cross-site page cannot sign the browser in.
func TestPasskeySignInIntoABrowserSession(t *testing.T) {
	clock := &browserSessionClock{now: time.Now().UTC()}
	h := newHarnessOpts(t, func(o *api.Options) { o.Authenticator = auth.NewAuthenticator(o.Store, clock) })
	soft, handle := registeredPasskey(t, h)
	signIn := func(hdr map[string]string) resp {
		hdr["X-Olivares-Session"] = "cookie"
		opts := signInOptions(t, h)
		return h.do("POST", "/v1/auth/webauthn/sign-in", "",
			map[string]any{"credential": soft.signInAssertion(t, opts, flagUP|flagUV, handle)}, hdr)
	}
	r := signIn(map[string]string{})
	if r.code != http.StatusOK || len((&http.Response{Header: r.hdr}).Cookies()) == 0 {
		t.Fatalf("passkey sign-in into a browser session = %d %s, want 200 and a session cookie", r.code, r.raw)
	}
	cookie := (&http.Response{Header: r.hdr}).Cookies()[0]
	clock.now = clock.now.Add(auth.DefaultSessionTTL + time.Second)
	if got := signIn(map[string]string{"Cookie": cookie.String()}); got.code != http.StatusOK {
		t.Fatalf("an expired cookie blocked the passkey sign-in: %d %s", got.code, got.raw)
	}
	if got := signIn(map[string]string{"Origin": "https://attacker.example"}); got.code != http.StatusForbidden {
		t.Fatalf("cross-site passkey sign-in = %d %s, want 403", got.code, got.raw)
	}
}
