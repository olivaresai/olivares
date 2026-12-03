// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const temporaryPassword = "temporary-pass-9"

func memberPasswordPath(id model.ID) string { return "/v1/members/" + id.String() + "/password" }

// rosterRow is the member's row of the resolved tenant's roster, as the console reads it.
func (h *harness) rosterRow(tok string, tenant model.TenantID, id model.ID) map[string]any {
	h.t.Helper()
	r := h.do("GET", "/v1/members", tok, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		h.t.Fatalf("members = %d %s", r.code, r.raw)
	}
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		if row, _ := it.(map[string]any); row["user_id"] == id.String() {
			return row
		}
	}
	h.t.Fatalf("member %s is not in the roster: %s", id, r.raw)
	return nil
}

// TestAnAdministratorResetsAMembersForgottenPassword: journey 2. A member of a server
// with local accounts forgot their password. An administrator sets a temporary one; the
// member signs in with it and is asked to choose their own, and every session they had
// is over. The reset is in the record as user.set_password, by the administrator, of
// the member, and the password is in no answer and no record.
func TestAnAdministratorResetsAMembersForgottenPassword(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		admin := h.elevatedAdmin()
		tenant := h.createOrg(admin, "forgot")
		const email, own = "noah@forgot.example", "noahs-forgotten-password"
		id := h.onboardPassword(admin, tenant, email, auth.RoleEditor, own)
		earlier := h.login(email, own)
		if row := h.rosterRow(admin, tenant, id); row["password_resettable"] != true {
			t.Fatalf("the roster does not offer the reset for a member this organization holds: %v", row)
		}
		before := h.auditCount("user.set_password")

		r := h.do("POST", memberPasswordPath(id), admin, map[string]any{"password": temporaryPassword}, tenantHdr(tenant))
		if r.code != http.StatusNoContent || len(strings.TrimSpace(string(r.raw))) != 0 {
			t.Fatalf("reset = %d %q, want 204 with no body", r.code, r.raw)
		}
		if code := h.do("GET", "/v1/auth/whoami", earlier, nil, nil).code; code != http.StatusUnauthorized {
			t.Errorf("the member's earlier session answers %d after the reset, want 401", code)
		}
		if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": own}, nil); r.code != http.StatusUnauthorized {
			t.Errorf("the forgotten password still signs in: %d %s", r.code, r.raw)
		}
		h.login(email, temporaryPassword)
		if u := h.userByID(id); !u.PasswordChangeRequired {
			t.Error("the temporary password is not marked to be replaced at the next sign-in")
		}
		if got := h.auditCount("user.set_password"); got != before+1 {
			t.Fatalf("user.set_password recorded %d times, want once", got-before)
		}
		ctx := context.Background()
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			return as.Audit().Walk(ctx, 0, func(event model.AuditEvent) error {
				raw, _ := json.Marshal(event)
				if strings.Contains(string(raw), temporaryPassword) {
					t.Errorf("the record holds the password: %s", raw)
				}
				if event.Action == "user.set_password" && event.TargetID == id && event.Actor == "" {
					t.Errorf("the reset is recorded without its administrator: %s", raw)
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
	})
}

// TestAMembersPasswordResetIsRefusedBeforeAnyWrite: each refusal of journey 2's reset,
// with its code, writes nothing: the member's password still signs in and stays theirs.
func TestAMembersPasswordResetIsRefusedBeforeAnyWrite(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		ctx := context.Background()
		root := h.elevatedAdmin()
		tenant := h.createOrg(root, "refusals")
		const own = "members-own-password"
		member := h.onboardPassword(root, tenant, "member@refusals.example", auth.RoleEditor, own)
		owner := h.onboardPassword(root, tenant, "owner@refusals.example", auth.RoleOwner, own)
		admin := h.onboardPassword(root, tenant, "admin@refusals.example", auth.RoleAdmin, own)
		adminTok := h.login("admin@refusals.example", own)
		sso := h.onboardPassword(root, tenant, "sso@refusals.example", auth.RoleViewer, own)
		h.mutateUser(sso, func(u *model.User) { u.SsoSubject = "sub-sso@refusals.example" })
		const sharedEmail = "shared@refusals.example"
		shared, _ := h.sharedAccount(root, sharedEmail, tenant)

		var workspace model.ID
		if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Ops", Slug: "ops", Status: model.StatusActive})
			workspace = ws.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		confinedID := h.createDeploymentUser(root, "confined@refusals.example", own)
		if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.Memberships().Create(ctx, model.Membership{UserID: confinedID, TargetTenantID: tenant, Role: auth.RoleAdmin, WorkspaceID: workspace})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		confinedTok := h.login("confined@refusals.example", own)
		issued := h.do("POST", "/v1/tokens", root, map[string]any{"name": "reset", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil)
		if issued.code != http.StatusCreated {
			t.Fatalf("issue an API token = %d %s", issued.code, issued.raw)
		}
		apiToken, _ := issued.body["token"].(string)

		for _, c := range []struct {
			name, tok string
			id        model.ID
			password  string
			status    int
			code      string
		}{
			{"the caller's own account", adminTok, admin, temporaryPassword, http.StatusConflict, "cannot_reset_own_password"},
			{"a member above the caller's role", adminTok, owner, temporaryPassword, http.StatusForbidden, "role_ceiling"},
			{"a person on single sign-on", root, sso, temporaryPassword, http.StatusConflict, "sso_account"},
			{"an account this organization does not hold", root, shared, temporaryPassword, http.StatusConflict, "account_has_own_credentials"},
			{"a caller confined to a workspace", confinedTok, member, temporaryPassword, http.StatusForbidden, ""},
			// An API token resets no password: the step-up or the engine refuses it.
			{"an API token", apiToken, member, temporaryPassword, 0, ""},
			{"a password too short", root, member, "x7q", http.StatusBadRequest, ""},
			{"an id that is no member", root, model.NewID(), temporaryPassword, http.StatusNotFound, ""},
		} {
			before := h.auditCount("user.set_password")
			r := h.do("POST", memberPasswordPath(c.id), c.tok, map[string]any{"password": c.password}, tenantHdr(tenant))
			if (c.status == 0 && r.code < 400) || (c.status != 0 && r.code != c.status) || (c.code != "" && errorCode(r) != c.code) {
				t.Errorf("%s: reset = %d %s, want %d %s", c.name, r.code, r.raw, c.status, c.code)
			}
			if got := h.auditCount("user.set_password"); got != before {
				t.Errorf("%s: the refusal recorded a reset", c.name)
			}
			if strings.Contains(string(r.raw), c.password) {
				t.Errorf("%s: the answer repeats the password: %s", c.name, r.raw)
			}
		}
		for _, id := range []model.ID{member, owner, admin, sso} {
			if u := h.userByID(id); u.PasswordChangeRequired {
				t.Errorf("a refusal marked %s's own password to be changed", u.Email)
			}
		}
		h.login("member@refusals.example", own)
		h.login(sharedEmail, consentPassword)
		for id, want := range map[model.ID]bool{member: true, sso: false, shared: false} {
			if got := h.rosterRow(root, tenant, id)["password_resettable"]; got != want {
				t.Errorf("the roster says password_resettable=%v for %s, want %v", got, h.userByID(id).Email, want)
			}
		}
	})
}
