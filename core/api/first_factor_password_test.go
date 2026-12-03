// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// Holding a session is not enough to pass the extra check. Whoever holds the stolen cookie
// of an administrator who has no factor yet can set up an authenticator code of their own
// (the first factor bootstraps from a password session); that factor meets the extra check
// for the session only once the session proves the password, so the step-up rests on the
// password and the factor, as a new sign-in would. A first passkey, which signs in on its
// own, is registered only with the password proven.
func TestAStolenSessionCannotStepUpWithAFactorItSetUp(t *testing.T) {
	t.Run("authenticator code", func(t *testing.T) {
		h := newHarness(t)
		wireTOTPSealer(t, h)
		stolen := h.adminLogin()
		h.requireStepUp(auth.StepUpTOTP)
		hdr := tenantOf(t, h, stolen)
		satisfied := func() bool {
			return h.do("GET", "/v1/auth/whoami", stolen, nil, nil).body["step_up_satisfied"] == true
		}
		act := func(slug string) int {
			return h.do("POST", "/v1/workspaces", stolen, map[string]any{"name": slug, "slug": slug}, hdr).code
		}

		r := h.do("POST", "/v1/auth/totp/enrol", stolen, map[string]any{}, nil) //nolint:misspell // API route, a user contract
		if r.code != http.StatusOK {
			t.Fatalf("enroll = %d %s", r.code, r.raw)
		}
		secret := r.body["secret"].(string)
		code := apiTOTPCode(t, secret, time.Now())
		if r := h.do("POST", "/v1/auth/totp/activate", stolen, map[string]any{"code": code}, nil); r.code != http.StatusOK {
			t.Fatalf("activate = %d %s", r.code, r.raw)
		}
		if satisfied() || act("by-enrolment") != http.StatusForbidden {
			t.Fatal("a factor the session set up without the password met the extra check")
		}
		r = h.do("POST", "/v1/auth/totp/step-up", stolen, map[string]any{"code": code}, nil)
		if r.code != http.StatusForbidden || errorCode(r) != "password_confirmation_required" || satisfied() {
			t.Fatalf("the step-up with that factor's code = %d %s, satisfied=%v; want 403 password_confirmation_required", r.code, r.raw, satisfied())
		}
		if r := h.do("POST", "/v1/auth/confirm-password", stolen, map[string]any{"password": "not-the-password"}, nil); r.code != http.StatusBadRequest {
			t.Fatalf("a wrong password = %d %s, want 400 (the session stays signed in)", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/auth/totp/step-up", stolen, map[string]any{"code": code}, nil); r.code != http.StatusForbidden || satisfied() {
			t.Fatalf("the step-up after a wrong password = %d %s", r.code, r.raw)
		}
		// With the password, the factor counts: password and code, as a sign-in asks.
		h.confirmPassword(stolen)
		if r := h.do("POST", "/v1/auth/totp/step-up", stolen, map[string]any{"code": code}, nil); r.code != http.StatusOK || !satisfied() {
			t.Fatalf("the step-up with the password proven = %d %s, satisfied=%v", r.code, r.raw, satisfied())
		}
		if code := act("with-password"); code != http.StatusCreated {
			t.Fatalf("the act with password and code = %d, want 201", code)
		}
	})

	t.Run("authenticator code set up with the password proven", func(t *testing.T) {
		h := newHarness(t)
		wireTOTPSealer(t, h)
		token := h.adminLogin()
		h.requireStepUp(auth.StepUpTOTP)
		h.confirmPassword(token)
		r := h.do("POST", "/v1/auth/totp/enrol", token, map[string]any{}, nil) //nolint:misspell // API route, a user contract
		secret := r.body["secret"].(string)
		if r := h.do("POST", "/v1/auth/totp/activate", token, map[string]any{"code": apiTOTPCode(t, secret, time.Now())}, nil); r.code != http.StatusOK {
			t.Fatalf("activate = %d %s", r.code, r.raw)
		}
		if h.do("GET", "/v1/auth/whoami", token, nil, nil).body["step_up_satisfied"] != true {
			t.Fatal("the setup with the password proven did not meet the extra check")
		}
	})

	t.Run("first passkey", func(t *testing.T) {
		// A first passkey signs in on its own: a session that has used no factor registers
		// it only with the password proven, or a stolen session would mint its own sign-in.
		h := newHarness(t)
		stolen := h.adminLogin()
		if r := h.do("POST", "/v1/auth/webauthn/register/options", stolen, nil, nil); r.code != http.StatusForbidden || errorCode(r) != "password_confirmation_required" {
			t.Fatalf("a first passkey from a session without the password = %d %s, want 403 password_confirmation_required", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/auth/confirm-password", stolen, map[string]any{"password": "not-the-password"}, nil); r.code != http.StatusBadRequest {
			t.Fatalf("a wrong password = %d %s, want 400", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/auth/webauthn/register/options", stolen, nil, nil); r.code != http.StatusForbidden {
			t.Fatalf("a first passkey after a wrong password = %d %s, want 403", r.code, r.raw)
		}
		// With the password proven the passkey is registered, and it signs in.
		h.confirmPassword(stolen)
		soft := newSoftAuthenticator(t)
		opts := h.do("POST", "/v1/auth/webauthn/register/options", stolen, nil, nil)
		if opts.code != http.StatusOK {
			t.Fatalf("register options with the password proven = %d %s", opts.code, opts.raw)
		}
		if r := h.do("POST", "/v1/auth/webauthn/register", stolen,
			map[string]any{"credential": soft.register(t, opts, flagUP|flagUV|flagAT, testOrigin)}, nil); r.code != http.StatusOK {
			t.Fatalf("register = %d %s", r.code, r.raw)
		}
		sign := signInOptions(t, h)
		r := h.do("POST", "/v1/auth/webauthn/sign-in", "",
			map[string]any{"credential": soft.signInAssertion(t, sign, flagUP|flagUV, userHandleFrom(t, opts))}, nil)
		if r.code != http.StatusOK {
			t.Fatalf("a passkey registered with the password proven signs in = %d %s, want 200", r.code, r.raw)
		}
	})

	t.Run("passkey set up before the session signed in", func(t *testing.T) {
		h := newHarness(t)
		first := h.adminLogin()
		h.confirmPassword(first)
		soft := newSoftAuthenticator(t)
		registerOK(t, h, first, soft)
		h.requirePasskeyStepUp()
		r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": harnessAdminEmail, "password": harnessAdminPass}, nil)
		later, _ := r.body["token"].(string)
		if r.code != http.StatusOK || later == "" {
			t.Fatalf("a later password sign-in = %d %s", r.code, r.raw)
		}
		opts := h.do("POST", "/v1/auth/webauthn/authenticate/options", later, nil, nil)
		ok := h.do("POST", "/v1/auth/webauthn/authenticate", later,
			map[string]any{"credential": soft.assert(t, opts, flagUP|flagUV, testOrigin, false)}, nil)
		if ok.code != http.StatusOK || ok.body["aal"] != float64(3) {
			t.Fatalf("a passkey older than the session = %d %s, want aal 3 with no password asked", ok.code, ok.raw)
		}
	})
}

// tenantOf is the one tenant the harness administrator's session holds.
func tenantOf(t *testing.T, h *harness, token string) map[string]string {
	t.Helper()
	who := h.do("GET", "/v1/auth/whoami", token, nil, nil)
	grants, _ := who.body["grants"].([]any)
	if who.code != http.StatusOK || len(grants) != 1 {
		t.Fatalf("whoami = %d %s", who.code, who.raw)
	}
	return map[string]string{"X-Olivares-Tenant": grants[0].(map[string]any)["tenant"].(string)}
}
