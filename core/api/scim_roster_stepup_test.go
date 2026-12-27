//go:build !enterprise || !addon_ids

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/api/scim"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	scimAccounts = "/v1/scim/v2/Users"
	scimGroups   = "/v1/scim/v2/Groups"
)

// scimRosterWrites are the SCIM requests that change who is in the organization or in a group of
// it: an account made, changed or removed, a group replaced and its members patched.
var scimRosterWrites = []struct{ method, path, body string }{
	{http.MethodPost, scimAccounts, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"new@corp.example"}`},
	{http.MethodPut, scimAccounts + "/" + model.NewID().String(), `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"other@corp.example"}`},
	{http.MethodPatch, scimAccounts + "/" + model.NewID().String(), `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"active","value":false}]}`},
	{http.MethodDelete, scimAccounts + "/" + model.NewID().String(), ""},
	{http.MethodPut, scimGroups + "/" + model.NewID().String(), `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Support","members":[]}`},
	{http.MethodPatch, scimGroups + "/" + model.NewID().String(), `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"members","value":[]}]}`},
}

// The SCIM routes add, change and remove people as the member and group routes do, and their
// admission lets in a signed-in administrator besides the identity provider's token. So a person
// who writes a roster there meets the administrative step-up too, refused in the SCIM error shape;
// the provider's token never does. Every build shares the admission: here, past it, the Community
// server answers 501.
func TestASCIMRosterWriteAsksAPersonTheAdministrativeStepUp(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		a := newAdministrators(h, "scim-step-up")
		admin := a.session[auth.RoleAdmin]
		provider := h.scimToken(h.principalOf(a.super), a.tenant)
		h.requireStepUp(auth.StepUpPasskey)

		for _, w := range scimRosterWrites {
			r := h.scim(w.method, w.path, admin, w.body)
			detail, _ := r.body["detail"].(string)
			schemas, _ := r.body["schemas"].([]any)
			if r.code != http.StatusForbidden || r.body["status"] != "403" || !strings.Contains(detail, "step-up") ||
				len(schemas) != 1 || schemas[0] != scim.MsgError {
				t.Errorf("%s %s by an administrator at sign-in strength = %d %s, want a SCIM 403 naming the step-up", w.method, w.path, r.code, r.raw)
			}
			if r := h.scim(w.method, w.path, provider, w.body); r.code != http.StatusNotImplemented {
				t.Errorf("%s %s by the provider's token = %d %s, want 501", w.method, w.path, r.code, r.raw)
			}
		}
		// The other requests give nobody anything, and ask nothing.
		for _, c := range []struct{ method, path, body string }{
			{http.MethodGet, scimAccounts, ""},
			{http.MethodGet, scimAccounts + "/" + model.NewID().String(), ""},
			{http.MethodGet, scimGroups + "/" + model.NewID().String(), ""},
			{http.MethodPost, scimGroups, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"New"}`},
			{http.MethodDelete, scimGroups + "/" + model.NewID().String(), ""},
		} {
			if r := h.scim(c.method, c.path, admin, c.body); r.code != http.StatusNotImplemented {
				t.Errorf("%s %s by an administrator at sign-in strength = %d %s, want 501", c.method, c.path, r.code, r.raw)
			}
		}

		h.elevate(admin)
		for _, w := range scimRosterWrites {
			if r := h.scim(w.method, w.path, admin, w.body); r.code != http.StatusNotImplemented {
				t.Errorf("%s %s after the step-up = %d %s, want 501", w.method, w.path, r.code, r.raw)
			}
		}
		h.requireStepUp(auth.StepUpNone)
		for _, w := range scimRosterWrites {
			if r := h.scim(w.method, w.path, a.session[auth.RoleOwner], w.body); r.code != http.StatusNotImplemented {
				t.Errorf("%s %s under the saved policy none = %d %s, want 501", w.method, w.path, r.code, r.raw)
			}
		}
	})
}

// A policy that cannot be read refuses the roster write as unavailable, with Retry-After, in the
// SCIM error shape: never as a step-up the person would meet in vain.
func TestASCIMRosterWriteWhileTheStepUpPolicyCannotBeRead(t *testing.T) {
	t.Cleanup(auth.SetStepUpCacheTTLForTest(0))
	var mode atomic.Int32
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{open: func(t *testing.T) store.Store {
		return policyReadStore{Store: defaultHarnessStore(t), mode: &mode}
	}}, nil)
	a := newAdministrators(h, "scim-unread")
	mode.Store(policyReadFails)
	for _, w := range scimRosterWrites {
		r := h.scim(w.method, w.path, a.session[auth.RoleAdmin], w.body)
		if r.code != http.StatusServiceUnavailable || r.body["status"] != "503" || r.body["detail"] != auth.StepUpPolicyUnavailableSentence {
			t.Errorf("%s %s while the policy cannot be read = %d %s, want a SCIM 503 that says so", w.method, w.path, r.code, r.raw)
		}
		if r.hdr.Get("Retry-After") == "" {
			t.Errorf("%s %s while the policy cannot be read: no Retry-After", w.method, w.path)
		}
	}
}
