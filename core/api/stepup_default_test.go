// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestDefaultStepUpAsksPasskeyHoldersBeforeARoleChange: release gate J2.4
// — «Marta changes Ivan's role in the portal
// (step-up asked)». On a server whose operator never chose the administrative
// step-up, an administrator who holds a passkey usable at this address confirms
// a role change with it; one who holds none acts at sign-in strength, so a first
// administrator without a passkey is never locked out. The default reaches the
// administrative actions of the gate only: whoami, like every other gate, keeps
// the deployment's answer (none). An explicit operator choice, Off included,
// replaces the default for everyone.
func TestDefaultStepUpAsksPasskeyHoldersBeforeARoleChange(t *testing.T) {
	// The passkey is stored after requests that read Marta's passkeys: no cache,
	// so the role change sees it at once.
	defer auth.SetStepUpCacheTTLForTest(0)()
	onEachEngine(t, pinScopeRP, func(t *testing.T, h *harness) {
		marta := h.adminLogin()
		tenant := h.createOrg(marta, "roles")
		hdr := tenantHdr(tenant)
		const ivan = "ivan@roles.example"
		if r := h.do("POST", "/v1/onboard", marta, map[string]any{
			"email": ivan, "role": auth.RoleEditor, "mode": "password", "password": consentPassword,
		}, hdr); r.code != http.StatusCreated {
			t.Fatalf("onboard Ivan without a passkey on a default server = %d %s, want 201", r.code, r.raw)
		}
		u, ok := h.userByEmail(ivan)
		if !ok {
			t.Fatal("Ivan has no account")
		}
		setRole := func(role string) resp {
			return h.do("POST", "/v1/memberships", marta, map[string]any{
				"user_id": u.ID.String(), "tenant": tenant.String(), "role": role,
			}, nil)
		}

		// No passkey yet: the first administrator acts at sign-in strength.
		if r := setRole(auth.RoleAdmin); r.code != http.StatusCreated {
			t.Fatalf("role change without a passkey on a default server = %d %s, want 201", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/step-up-policy", marta, nil, nil); r.code != http.StatusOK ||
			r.body["admin_step_up"] != auth.StepUpNone || r.body["default"] != true || r.body["default_asks"] != auth.StepUpNone {
			t.Errorf("GET step-up-policy without a passkey = %d %s, want none, default, default_asks none", r.code, r.raw)
		}

		// Marta adds a passkey at this address (J1.5). Her password session now asks for it.
		ctx := context.Background()
		martaID := h.principalOf(marta).UserID // read before the write: SQLite serializes a view behind it
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{
				UserID: martaID, CredentialID: "bWFydGEta2V5", Credential: []byte(`{}`), RPID: scopeRPID,
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if r := setRole(auth.RoleEditor); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
			t.Fatalf("role change by a passkey holder at AAL1 on a default server = %d %s, want 403 step_up_required", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/whoami", marta, nil, nil); r.body["admin_step_up"] != auth.StepUpNone || r.body["step_up_satisfied"] != true {
			t.Errorf("whoami of a passkey holder on a default server = %s, want admin_step_up none, step_up_satisfied true (the default reaches the gate's actions only)", r.raw)
		}
		if r := h.do("GET", "/v1/auth/step-up-policy", marta, nil, nil); r.code != http.StatusOK ||
			r.body["admin_step_up"] != auth.StepUpNone || r.body["default"] != true || r.body["default_asks"] != auth.StepUpPasskey {
			t.Errorf("GET step-up-policy of a passkey holder = %d %s, want none, default, default_asks passkey", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/server/address", marta, nil, nil); r.code != http.StatusOK ||
			r.body["admin_step_up"] != auth.StepUpNone || r.body["admin_step_up_default"] != true || r.body["admin_step_up_default_asks"] != auth.StepUpPasskey {
			t.Errorf("GET server/address of a passkey holder = %d %s, want none, admin_step_up_default, admin_step_up_default_asks passkey", r.code, r.raw)
		}
		// Turning the default off is lowering it: the passkey first.
		if r := h.do("PUT", "/v1/auth/step-up-policy", marta, map[string]any{"admin_step_up": auth.StepUpNone}, nil); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
			t.Fatalf("turn the default off at AAL1 = %d %s, want 403 step_up_required", r.code, r.raw)
		}

		// The step-up asked, the change applies.
		h.elevate(marta)
		if r := setRole(auth.RoleEditor); r.code != http.StatusCreated {
			t.Fatalf("role change after the passkey step-up = %d %s, want 201", r.code, r.raw)
		}

		// The operator's explicit choice replaces the default for everyone.
		if r := h.do("PUT", "/v1/auth/step-up-policy", marta, map[string]any{"admin_step_up": auth.StepUpNone}, nil); r.code != http.StatusOK {
			t.Fatalf("choose Off after the step-up = %d %s, want 200", r.code, r.raw)
		}
		again := h.login("root@x.io", "supersecret1")
		if r := h.do("POST", "/v1/memberships", again, map[string]any{
			"user_id": u.ID.String(), "tenant": tenant.String(), "role": auth.RoleViewer,
		}, nil); r.code != http.StatusCreated {
			t.Fatalf("role change at AAL1 once the operator chose Off = %d %s, want 201", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/auth/step-up-policy", again, nil, nil); r.code != http.StatusOK ||
			r.body["admin_step_up"] != auth.StepUpNone || r.body["default"] != nil || r.body["default_asks"] != nil {
			t.Errorf("GET step-up-policy after the choice = %d %s, want none, not default", r.code, r.raw)
		}
		if r := h.do("GET", "/v1/server/address", again, nil, nil); r.code != http.StatusOK ||
			r.body["admin_step_up"] != auth.StepUpNone || r.body["admin_step_up_default"] != nil || r.body["admin_step_up_default_asks"] != nil {
			t.Errorf("GET server/address after the choice = %d %s, want none, not default", r.code, r.raw)
		}
	})
}
