// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// The last administrator signs in with a passkey only, and the deployment's step-up requires
// one. Renaming the server moves the passkey relying party, so their passkey would stop
// working at the new name and nobody could meet the step-up again: both routes that save the
// address refuse with address_strands_passkeys and save nothing. A change that keeps the name
// goes through, and so does the rename once an authenticator code is a way in.
func TestRenamingTheServerKeepsTheLastAdministratorsPasskeyStepUp(t *testing.T) {
	defer auth.SetStepUpCacheTTLForTest(0)()
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		admin := h.adminLogin()
		h.givePasskey(h.principalOf(admin).UserID, "bGFzdC1hZG1pbg", scopeRPID)
		h.requirePasskeyStepUp()
		h.elevate(admin)
		saved := func() any {
			t.Helper()
			r := h.do("GET", "/v1/server/address", admin, nil, nil)
			if r.code != http.StatusOK {
				t.Fatalf("GET /v1/server/address = %d %s", r.code, r.raw)
			}
			return r.body["saved_public_url"]
		}
		before := saved()

		const renamed = "https://renamed.example.test"
		if r := h.do("PUT", "/v1/server/address", admin, map[string]any{"public_url": renamed}, nil); r.code != http.StatusConflict || errorCode(r) != "address_strands_passkeys" {
			t.Fatalf("rename by the last administrator, passkey only = %d %s, want 409 address_strands_passkeys", r.code, r.raw)
		}
		if r := h.do("PUT", "/v1/console/exposure", admin, map[string]any{"public_url": renamed}, nil); r.code != http.StatusConflict || errorCode(r) != "address_strands_passkeys" {
			t.Fatalf("rename through the exposure route = %d %s, want 409 address_strands_passkeys", r.code, r.raw)
		}
		if got := saved(); got != before {
			t.Fatalf("a refused rename saved %v (was %v)", got, before)
		}

		// The same name on another port: the passkey keeps working, the change goes through.
		if r := h.do("PUT", "/v1/server/address", admin, map[string]any{"public_url": "https://" + scopeRPID + ":9443"}, nil); r.code != http.StatusOK {
			t.Fatalf("an address that keeps the name = %d %s, want 200", r.code, r.raw)
		}

		// With an authenticator code as the way in, the rename goes through.
		h.requireStepUp(auth.StepUpTOTP)
		if r := h.do("PUT", "/v1/server/address", admin, map[string]any{"public_url": renamed}, nil); r.code != http.StatusOK {
			t.Fatalf("rename under totp = %d %s, want 200", r.code, r.raw)
		}
		if got := saved(); got != renamed {
			t.Fatalf("saved %v after the rename, want %s", got, renamed)
		}
	})
}
