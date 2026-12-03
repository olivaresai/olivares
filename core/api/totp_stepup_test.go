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

// Under the authenticator-code step-up a person signed in with only a password goes on
// with the act in the same session, once it proved the password: one with no factor yet
// sets one up where the act asked, and the verified code marks that session; one whose
// account has a factor enters a code from the app, or a recovery code. A wrong, replayed or spent code
// leaves the session as it was, and under the passkey step-up a code is not enough.
func TestTOTPStepUpInTheSession(t *testing.T) {
	h := newHarness(t)
	wireTOTPSealer(t, h)
	first := h.adminLogin()
	login := func() string {
		t.Helper()
		r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": harnessAdminEmail, "password": harnessAdminPass}, nil)
		token, _ := r.body["token"].(string)
		if r.code != http.StatusOK || token == "" {
			t.Fatalf("password login = %d %s", r.code, r.raw)
		}
		return token
	}
	// Three more password sessions, made before the account has a factor.
	second, third, fourth := login(), login(), login()
	// Each session proves the password: a factor set up after it signed in counts for it
	// only so (TestAStolenSessionCannotStepUpWithAFactorItSetUp is the session that does not).
	for _, token := range []string{first, second, third, fourth} {
		h.confirmPassword(token)
	}
	h.requireStepUp(auth.StepUpTOTP)
	who := h.do("GET", "/v1/auth/whoami", first, nil, nil)
	grants, _ := who.body["grants"].([]any)
	if who.code != http.StatusOK || len(grants) != 1 {
		t.Fatalf("whoami = %d %s", who.code, who.raw)
	}
	hdr := map[string]string{"X-Olivares-Tenant": grants[0].(map[string]any)["tenant"].(string)}
	satisfied := func(token string) bool {
		t.Helper()
		r := h.do("GET", "/v1/auth/whoami", token, nil, nil)
		return r.body["step_up_satisfied"] == true
	}
	act := func(token, slug string) int {
		t.Helper()
		return h.do("POST", "/v1/workspaces", token, map[string]any{"name": slug, "slug": slug}, hdr).code
	}
	stepUp := func(token string, body map[string]any) int {
		t.Helper()
		r := h.do("POST", "/v1/auth/totp/step-up", token, body, nil)
		// A refused code leaves the person signed in: it is never the 401 of a lost session.
		if r.code == http.StatusForbidden && errorCode(r) != "totp_code_refused" {
			t.Fatalf("a refused code answers %s, want totp_code_refused", r.raw)
		}
		return r.code
	}

	if code := act(first, "before"); code != http.StatusForbidden || satisfied(first) {
		t.Fatalf("an administrative act of a password session = %d, satisfied=%v; want 403", code, satisfied(first))
	}
	// No factor yet: no code can step the session up.
	if code := stepUp(first, map[string]any{"code": "123456"}); code != http.StatusForbidden || satisfied(first) {
		t.Fatalf("a code without a factor = %d, satisfied=%v; want 403 and nothing changed", code, satisfied(first))
	}
	if code := stepUp(first, map[string]any{}); code != http.StatusBadRequest {
		t.Fatalf("a step-up without a code = %d, want 400", code)
	}

	// The first factor, set up where the act asked: its verified code marks this session.
	r := h.do("POST", "/v1/auth/totp/enrol", first, map[string]any{}, nil) //nolint:misspell // API route, a user contract
	if r.code != http.StatusOK {
		t.Fatalf("enroll = %d %s", r.code, r.raw)
	}
	secret := r.body["secret"].(string)
	r = h.do("POST", "/v1/auth/totp/activate", first, map[string]any{"code": apiTOTPCode(t, secret, time.Now())}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("activate = %d %s", r.code, r.raw)
	}
	recovery := r.body["recovery_codes"].([]any)
	if !satisfied(first) {
		t.Fatal("the session that set up its authenticator is still asked for the code")
	}
	if code := act(first, "after-enroll"); code != http.StatusCreated {
		t.Fatalf("the act after the setup = %d, want 201", code)
	}
	if satisfied(second) {
		t.Fatal("another session of the same person was stepped up by the setup")
	}

	// A wrong code changes nothing; the app's code steps the session up.
	if code := stepUp(second, map[string]any{"code": "000000"}); code != http.StatusForbidden || satisfied(second) {
		t.Fatalf("a wrong code = %d, satisfied=%v; want 403 and nothing changed", code, satisfied(second))
	}
	now := apiTOTPCode(t, secret, time.Now())
	if code := stepUp(second, map[string]any{"code": now}); code != http.StatusOK || !satisfied(second) {
		t.Fatalf("the app's code = %d, satisfied=%v; want 200 and the session stepped up", code, satisfied(second))
	}
	if code := act(second, "after-code"); code != http.StatusCreated {
		t.Fatalf("the act after the code = %d, want 201", code)
	}
	// The same code again is a replay.
	if code := stepUp(third, map[string]any{"code": now}); code != http.StatusForbidden || satisfied(third) {
		t.Fatalf("a replayed code = %d, satisfied=%v; want 403", code, satisfied(third))
	}
	// A recovery code steps a session up once.
	spent := recovery[0].(string)
	if code := stepUp(third, map[string]any{"recovery_code": spent}); code != http.StatusOK || !satisfied(third) {
		t.Fatalf("a recovery code = %d, satisfied=%v; want 200", code, satisfied(third))
	}
	if code := stepUp(fourth, map[string]any{"recovery_code": spent}); code != http.StatusForbidden || satisfied(fourth) {
		t.Fatalf("a spent recovery code = %d, satisfied=%v; want 403", code, satisfied(fourth))
	}

	// Under the passkey step-up a code does not satisfy the gates.
	h.requireStepUp(auth.StepUpPasskey)
	if code := stepUp(fourth, map[string]any{"recovery_code": recovery[1].(string)}); code != http.StatusOK {
		t.Fatalf("a recovery code under the passkey step-up = %d, want 200", code)
	}
	if satisfied(fourth) || act(fourth, "passkey") != http.StatusForbidden {
		t.Fatal("a code satisfied the passkey step-up")
	}
}
