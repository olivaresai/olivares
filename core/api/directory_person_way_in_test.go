// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The directory sync gives the people it keeps (their external id starts with "idpsync:") their role, up to
// owner, through the directory's groups, and it can do so at any later pass. So what lets somebody sign in as
// one of them is an owner's to give: a password, and the password or the link a person comes back with
// after a removal. An administrator is refused before anything is written, and everybody else is as before.
func TestAWayInToAPersonOfTheDirectoryIsAnOwnersToGive(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		root := h.elevatedAdmin()
		tenant := h.createOrg(root, "directory-way-in")
		_, ownerTok := h.guardMember(root, tenant, "owner@directory-way-in.test", auth.RoleOwner)
		_, adminTok := h.guardMember(root, tenant, "admin@directory-way-in.test", auth.RoleAdmin)
		h.requireStepUp(auth.StepUpNone)
		hdr := tenantHdr(tenant)

		refused := func(what, act string, r resp, id model.ID, member bool) {
			t.Helper()
			code, message, remedy, key := refusalOf(r)
			if r.code != http.StatusForbidden || code != "role_ceiling" || key != "role_ceiling_directory" ||
				message != "auth: cannot "+act+" a person whose role the organization's directory gives" ||
				remedy != "Ask an owner of the organization to make this change." {
				t.Errorf("an administrator %s = %d %q %q: %q, %q; want 403 role_ceiling, with the remedy of a person of the directory", what, r.code, code, key, message, remedy)
			}
			if u := h.userByID(id); u.PasswordHash != "" {
				t.Errorf("an administrator %s: the account has a password now", what)
			}
			if h.memberOf(id, tenant) != member {
				t.Errorf("an administrator %s: the person is a member = %v, want %v", what, !member, member)
			}
		}
		onboard := func(tok, email, mode string) resp {
			in := map[string]any{"email": email, "role": auth.RoleViewer, "mode": mode}
			if mode == "invite" {
				in["delivery"] = "link"
			} else {
				in["password"] = temporaryPassword
			}
			return h.do("POST", "/v1/onboard", tok, in, hdr)
		}
		reset := func(tok string, id model.ID) resp {
			return h.do("POST", memberPasswordPath(id), tok, map[string]any{"password": temporaryPassword}, hdr)
		}

		const resetAct, returnAct, linkAct = "reset the password of", "choose a password or get an invitation link for", "get a new invitation link for"
		carol := h.syncedPerson(root, tenant, "carol@directory-way-in.test")
		if got := h.rosterRow(adminTok, tenant, carol)["password_resettable"]; got != false {
			t.Errorf("the roster offers an administrator the reset of a person of the directory: %v", got)
		}
		if got := h.rosterRow(ownerTok, tenant, carol)["password_resettable"]; got != true {
			t.Errorf("the roster offers an owner the reset of a person of the directory = %v, want true", got)
		}
		refused("resets the password", resetAct, reset(adminTok, carol), carol, true)
		if r := reset(ownerTok, carol); r.code != http.StatusNoContent {
			t.Errorf("an owner resets the password = %d %s, want 204", r.code, r.raw)
		}
		h.login("carol@directory-way-in.test", temporaryPassword)
		if r := reset(root, carol); r.code != http.StatusNoContent {
			t.Errorf("a superadmin resets the password = %d %s, want 204", r.code, r.raw)
		}

		dan := h.removedSyncedPerson(root, adminTok, tenant, "dan@directory-way-in.test")
		refused("adds the person again with a password", returnAct, onboard(adminTok, "dan@directory-way-in.test", "password"), dan, false)
		refused("invites the person again", returnAct, onboard(adminTok, "dan@directory-way-in.test", "invite"), dan, false)
		back := onboard(ownerTok, "dan@directory-way-in.test", "invite")
		invite, _ := back.body["invite"].(map[string]any)
		link, _ := invite["id"].(string)
		if back.code != http.StatusCreated || link == "" {
			t.Fatalf("an owner invites the person again = %d", back.code)
		}
		refused("asks for a new link", linkAct, h.do("POST", "/v1/invites/"+link+"/resend?delivery=link", adminTok, nil, hdr), dan, true)
		if r := h.do("POST", "/v1/invites/"+link+"/resend?delivery=link", ownerTok, nil, hdr); r.code != http.StatusAccepted || r.body["token"] == nil {
			t.Errorf("an owner asks for a new link = %d, want one", r.code)
		}

		// Somebody the directory does not keep, whatever another system calls them.
		erin := h.onboardPassword(root, tenant, "erin@directory-way-in.test", auth.RoleViewer, "placeholder-password")
		h.mutateUser(erin, func(u *model.User) { u.ExternalID = "IDPSYNC:okta:erin" })
		if got := h.rosterRow(adminTok, tenant, erin)["password_resettable"]; got != true {
			t.Errorf("the roster offers an administrator the reset of another person = %v, want true", got)
		}
		if r := reset(adminTok, erin); r.code != http.StatusNoContent {
			t.Errorf("an administrator resets the password of another person = %d %s, want 204", r.code, r.raw)
		}
		// A person who signs in through the provider keeps the answer they had.
		frank := h.syncedPerson(root, tenant, "frank@directory-way-in.test")
		h.mutateUser(frank, func(u *model.User) { u.SsoSubject = "sub-frank" })
		if r := reset(adminTok, frank); r.code != http.StatusConflict || errorCode(r) != "sso_account" {
			t.Errorf("a reset for a person on single sign-on = %d %s, want 409 sso_account", r.code, r.raw)
		}
	})
}

// syncedPerson makes a viewer as the directory sync leaves one: under its id, with no password and no link
// to an identity provider's sign-in.
func (h *harness) syncedPerson(root string, tenant model.TenantID, email string) model.ID {
	h.t.Helper()
	id := h.onboardPassword(root, tenant, email, auth.RoleViewer, "placeholder-password")
	h.mutateUser(id, func(u *model.User) { u.ExternalID, u.PasswordHash = "idpsync:okta:"+email, "" })
	return id
}

// removedSyncedPerson is a syncedPerson whom an administrator removed since, with the removal completed.
func (h *harness) removedSyncedPerson(root, adminTok string, tenant model.TenantID, email string) model.ID {
	h.t.Helper()
	id := h.syncedPerson(root, tenant, email)
	if r := h.do("DELETE", removeMemberPath(id), adminTok, nil, tenantHdr(tenant)); r.code != http.StatusNoContent {
		h.t.Fatalf("an administrator removes %s = %d %s, want 204", email, r.code, r.raw)
	}
	h.retireRemoval(email, tenant)
	return id
}

// A mail reaches the person themselves, so an administrator still invites a person of the directory back by
// mail, and sends that invitation again. They never see a link.
func TestAnAdministratorMailsAPersonOfTheDirectoryTheirInvitation(t *testing.T) {
	onEachEngineWithMailer(t, func(t *testing.T, h *harness, mail *capturingInviteSender) {
		root := h.elevatedAdmin()
		tenant := h.createOrg(root, "directory-mail")
		_, adminTok := h.guardMember(root, tenant, "admin@directory-mail.test", auth.RoleAdmin)
		h.requireStepUp(auth.StepUpNone)
		hdr := tenantHdr(tenant)
		const email = "gina@directory-mail.test"
		gina := h.removedSyncedPerson(root, adminTok, tenant, email)

		back := h.do("POST", "/v1/onboard", adminTok, map[string]any{"email": email, "role": auth.RoleViewer, "mode": "invite"}, hdr)
		invite, _ := back.body["invite"].(map[string]any)
		id, _ := invite["id"].(string)
		if back.code != http.StatusCreated || invite["delivery"] != "sent" || invite["token"] != nil || !h.memberOf(gina, tenant) {
			t.Fatalf("an administrator invites the person back by mail = %d %v, want it sent and no link", back.code, back.body)
		}
		again := h.do("POST", "/v1/invites/"+id+"/resend", adminTok, nil, hdr)
		if again.code != http.StatusAccepted || again.body["delivery"] != "sent" || again.body["token"] != nil {
			t.Errorf("an administrator sends the invitation again = %d %v, want it sent and no link", again.code, again.body)
		}
		if sent := mail.all(); len(sent) != 2 || sent[0].email != email || sent[1].email != email {
			t.Errorf("mails = %+v, want two to the person", sent)
		}
	})
}
