// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// rosterMemberDTO is the wire shape of one row of the console members grid:
// a user plus the tenant-resident facts an operator manages them by (effective
// role, workspace scoping, directory groups). Email and display name ARE returned —
// showing who a member is, to an operator already gated on user:read, is the point
// of a roster — but no secret ever is (no password hash, no token). The activity
// columns come from the member's own sign-in sessions (auth.MemberActivity): a count of
// the live ones that can act in this tenant and the last time one was used. A member who
// never signed in has zero and NO last_active_at: the roster never fabricates one.
type rosterMemberDTO struct {
	SecondFactorEnrolled *bool      `json:"second_factor_enrolled,omitempty"`
	LastActiveAt         *time.Time `json:"last_active_at,omitempty"`
	ActiveSessions       int        `json:"active_sessions"`
	UserID               string     `json:"user_id"`
	Email                string     `json:"email"`
	DisplayName          string     `json:"display_name,omitempty"`
	Status               string     `json:"status"`
	ExternalID           string     `json:"external_id,omitempty"`
	SSOOnly              bool       `json:"sso_only"`
	PasswordResettable   bool       `json:"password_resettable"`
	Role                 string     `json:"role"`
	WorkspaceIDs         []string   `json:"workspace_ids,omitempty"`
	Groups               []string   `json:"groups,omitempty"`
}

func toRosterMemberDTO(p auth.Principal, m auth.RosterMember, tenant model.TenantID, act auth.MemberActivity) rosterMemberDTO {
	d := rosterMemberDTO{
		UserID:      m.User.ID.String(),
		Email:       m.User.Email,
		DisplayName: m.User.DisplayName,
		Status:      string(m.User.Status),
		ExternalID:  m.User.ExternalID,
		// A federated (SSO-only) account carries no password hash and is bound to an
		// identity provider or directory (SsoSubject or ExternalID). A locally invited
		// member whose invitation is still pending also has no password hash yet, not
		// single sign-on.
		SSOOnly: m.User.PasswordHash == "" && (m.User.SsoSubject != "" || m.User.ExternalID != ""),
		// Whether an administrator may reset the password (POST .../password), so the
		// console offers the reset only where the engine accepts it.
		PasswordResettable: auth.PasswordResettable(p, m.User, tenant),
		Role:               m.Role,

		ActiveSessions: act.ActiveSessions,
	}
	if act.LastActiveAt != nil {
		at := act.LastActiveAt.Time()
		d.LastActiveAt = &at
	}
	// A tenant's suspension of the member shows as the status, over the account's own.
	if m.Suspended {
		d.Status = "suspended"
	}
	for _, wsID := range m.WorkspaceIDs {
		d.WorkspaceIDs = append(d.WorkspaceIDs, wsID.String())
	}
	d.Groups = append(d.Groups, m.Groups...)
	return d
}

// handleListMembers serves the resolved tenant's member roster for the console
// members grid: every user with a membership in the tenant, enriched with
// their effective role, workspace scoping and directory groups. Read-tier
// (user:read) and tenant-scoped — authzTenant resolves and authorizes the caller's
// single bound tenant, and TenantRoster returns ONLY that tenant's members (the
// isolation is the target_tenant_id filter, deny-closed by construction, so no
// cross-tenant roster is ever reachable). Enrollment reads run only for the
// requested page, after tenant and workspace filtering.
func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	tenant := mc.Tenant
	roster, err := s.authr.TenantRoster(r.Context(), tenant)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// a workspace-CONFINED caller sees only the members OF its workspace (row-level
	// filter) — a confined admin must not enumerate the tenant's full, cross-workspace user
	// set (reconnaissance-sensitive PII). A tenant-wide caller (ok=false) sees the full
	// roster exactly as before.
	if confinedWS, confined := p.ConfinedWorkspaceIn(tenant); confined {
		roster = filterRosterToWorkspace(roster, confinedWS)
	}
	// Existing roster consumers expect a complete list. The enrollment read
	// explicitly opts into bounded pagination; ordinary roster reads stay unchanged.
	if r.URL.Query().Get("include_second_factors") != "true" {
		activity, err := s.memberActivity(r, tenant, roster)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		out := listResponse[rosterMemberDTO]{Items: make([]rosterMemberDTO, 0, len(roster))}
		for _, m := range roster {
			out.Items = append(out.Items, toRosterMemberDTO(p, m, tenant, activity[m.User.ID]))
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	q := parseListQuery(r, stableListDefaultLimit)
	if q.Limit <= 0 {
		q.Limit = stableListDefaultLimit
	}
	if q.Limit > 1000 {
		q.Limit = 1000
	}
	sort.Slice(roster, func(i, j int) bool { return roster[i].User.ID < roster[j].User.ID })
	start := sort.Search(len(roster), func(i int) bool { return roster[i].User.ID.String() > q.Cursor })
	roster = roster[start:]
	more := len(roster) > q.Limit
	if more {
		roster = roster[:q.Limit]
	}
	activity, err := s.memberActivity(r, tenant, roster)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	out := listResponse[rosterMemberDTO]{HasMore: more, Items: make([]rosterMemberDTO, 0, len(roster))}
	for _, m := range roster {
		enrolled, err := s.authr.SecondFactorEnrolledInTenant(r.Context(), tenant, m.User.ID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		dto := toRosterMemberDTO(p, m, tenant, activity[m.User.ID])
		dto.SecondFactorEnrolled = &enrolled
		out.Items = append(out.Items, dto)
	}
	if more {
		out.Cursor = roster[len(roster)-1].User.ID.String()
	}
	writeJSON(w, http.StatusOK, out)
}

// memberActivity reads the sessions and last-active time of the roster being returned:
// only the members of the resolved tenant, after the workspace filter, so a confined caller
// reads the activity of the members it may see and no one else's.
func (s *Server) memberActivity(r *http.Request, tenant model.TenantID, roster []auth.RosterMember) (map[model.ID]auth.MemberActivity, error) {
	ids := make([]model.ID, 0, len(roster))
	for _, m := range roster {
		ids = append(ids, m.User.ID)
	}
	return s.authr.MemberActivity(r.Context(), tenant, ids)
}

// filterRosterToWorkspace keeps only roster members whose membership is scoped to ws. A
// workspace-confined operator sees the members OF its workspace, never the tenant's
// full set; a tenant-wide member (WorkspaceIDs empty) is deliberately NOT shown to a confined
// operator (it belongs to no single workspace, so surfacing it would leak cross-workspace).
func filterRosterToWorkspace(roster []auth.RosterMember, ws model.ID) []auth.RosterMember {
	out := make([]auth.RosterMember, 0, len(roster))
	for _, m := range roster {
		for _, id := range m.WorkspaceIDs {
			if id == ws {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

// handleSetMemberSuspended suspends (POST .../suspend) or reactivates (POST
// .../reactivate) one member of the resolved tenant. It is the Business department
// surface (MemberSuspender): the Community build answers 501 departments_unavailable.
// Suspending is reversible and keeps the membership, the role and the group places;
// it needs the same administrative step-up as removing a member, and an API token
// is governed by its role alone.
func (s *Server) handleSetMemberSuspended(suspended bool) func(http.ResponseWriter, *http.Request, ModuleContext) {
	return func(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
		suspender, ok := s.departments.(MemberSuspender)
		if !ok {
			s.writeError(w, r, ErrDepartmentsUnavailable)
			return
		}
		if mc.Principal.Kind == auth.KindUser && !s.requireStepUp(w, r, mc.Principal) {
			return
		}
		if err := suspender.SetMemberSuspended(r.Context(), mc.Principal, mc.Tenant, model.ID(chi.URLParam(r, "id")), suspended); err != nil {
			s.writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// resetMemberPasswordInput is the POST /v1/members/{id}/password body.
type resetMemberPasswordInput struct {
	Password string `json:"password"`
}

// handleResetMemberPassword sets a temporary password for a member of the resolved
// tenant who forgot theirs (auth.ResetMemberPassword): the person replaces it at the
// next sign-in, and every session of the account ends. It needs user:write, as the
// removal of a member does, and a person's session with the administrative step-up (an
// API token resets no password). The password is in the body only, never in an answer,
// a log or the record.
func (s *Server) handleResetMemberPassword(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.requireAdminChangeStepUp(w, r, mc.Principal) {
		return
	}
	var in resetMemberPasswordInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if err := s.authr.ResetMemberPassword(r.Context(), mc.Principal, mc.Tenant, model.ID(chi.URLParam(r, "id")), in.Password); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRemoveMember takes a member out of the resolved tenant: a scoped offboard
// of the membership, never a change to the account itself, its other
// organizations or its account-scope sessions (the console's People tab and the
// roster above are the callers). The audit entries, the leaver ledger and the
// retirement steps are the ones every offboard has; the cause is the removal's own
// (member.remove), not a directory event's. An id that is not a member of this
// tenant (another tenant's member included) is a 404, and removing it twice is
// too.
//
// The engine refuses a caller removing itself or the tenant's last active owner
// (409), a member above the caller's role (403 role_ceiling) and a workspace-confined
// caller (403). A human session also meets the deployment's administrative step-up,
// as the TOTP reset does, or while none is saved the gate's default
// (requireAdminChangeStepUp); an API token never carries one, and its authority was
// fixed, role-ceiling checked, when it was issued, so a token is governed by its
// role alone.
func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if mc.Principal.Kind == auth.KindUser && !s.requireAdminChangeStepUp(w, r, mc.Principal) {
		return
	}
	id := model.ID(chi.URLParam(r, "id"))
	if err := s.authr.RemoveMember(r.Context(), mc.Principal, mc.Tenant, id); err != nil {
		s.writeError(w, r, err)
		return
	}
	s.sayStillSuperadmin(w, r, id)
	w.WriteHeader(http.StatusNoContent)
}

// stillSuperadminHeader is on the answer to a removal from an organization, "true", when the
// person removed still administers the server, and "unknown" when that could not be read. The
// answer keeps its status and its body.
const stillSuperadminHeader = "X-Olivares-Still-Superadmin"

// sayStillSuperadmin adds it. The removal is done, so nothing here fails it.
func (s *Server) sayStillSuperadmin(w http.ResponseWriter, r *http.Request, id model.ID) {
	switch still, err := s.authr.StillAdministersServer(r.Context(), id); {
	case err != nil:
		w.Header().Set(stillSuperadminHeader, "unknown")
	case still:
		w.Header().Set(stillSuperadminHeader, "true")
	}
}
