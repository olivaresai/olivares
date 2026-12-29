// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/webaddr"
)

// handleHealth is the unauthenticated liveness probe. It exposes nothing beyond
// liveness.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleServerInfo reports non-sensitive server facts, including whether setup is
// still required and the informational license status (which gates nothing).
func (s *Server) handleServerInfo(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	lic := s.licenseStatus()
	// The license sub-object is the public "licensed-to" badge. status + licensee are
	// always present; the attested plan / support-tier labels are added ONLY when a
	// license verified (omitted for community/none), and gate nothing (LICENSING.md).
	license := map[string]string{"status": lic.Status, "licensee": lic.Licensee}
	if lic.Plan != "" {
		license["plan"] = lic.Plan
	}
	if lic.SupportTier != "" {
		license["support_tier"] = lic.SupportTier
	}
	if lic.SupportProfile != "" {
		license["support_profile"] = lic.SupportProfile
	}
	for key, value := range map[string]*time.Time{"expires_at": lic.ExpiresAt, "paid_through": lic.PaidThrough, "lease_until": lic.LeaseUntil, "grace_until": lic.GraceUntil} {
		if value != nil {
			license[key] = value.UTC().Format(time.RFC3339)
		}
	}
	// How the next term reaches this server, beside the dates it explains: the console's banner
	// asks for the next license file only when nothing here renews the license.
	if lic.RenewedBy != "" {
		license["renewed_by"] = lic.RenewedBy
	}
	backupKeyRequired := s.applianceDR && !s.hostAdminOpen(r.Context())
	info := map[string]any{
		"backup_key_required": backupKeyRequired,
		"version":             s.version,
		"engine":              string(s.st.Engine()),
		"setup_required":      !s.setupCompleteNow(r),
		"license":             license,
		"protocol_currency": map[string]any{
			"mcp_revision":                 "2026-07-28",
			"mcp_revision_status":          "current",
			"a2a_version":                  "1.0",
			"a2a_security_scheme_enforced": true,
			"agents_md_enforce_available":  true,
			"aaif_standards":               []string{"MCP", "A2A", "AGENTS.md"},
		},
	}
	if s.build != nil {
		info["build"] = s.build
	}
	// Setup names the effective recovery file without exposing its contents.
	if s.applianceDR && s.drSvc != nil {
		info["backup_key_path"] = s.drSvc.cfg.PassphraseFile
	}
	// The background jobs this node does not run, and why, so the console says so
	// where an administrator expects them (retention without the PostgreSQL
	// administration role). Absent when every job runs.
	if s.jobsNotRunning != nil {
		if jobs := s.jobsNotRunning(); len(jobs) > 0 {
			info["jobs_not_running"] = jobs
		}
	}
	// The last check of the database file found damage, so the console says so where it said
	// that the engine is ready. Absent otherwise.
	if s.databaseIsDamaged() {
		info["database_damaged"] = true
	}
	// The build edition, so the console offers only what this build serves. A build
	// fact like version: it carries no license, entitlement or customer data.
	if s.edition != "" {
		info["edition"] = s.edition
	}
	// The edition the live license entitles, beside the build's: a Community build holding an
	// Engineer or Business license offers the step to the licensed build. Absent for a product
	// this build does not know.
	if lic.LicensedEdition != "" {
		info["licensed_edition"] = lic.LicensedEdition
	}
	// The built-in roles this server gives a person (the member role only behind its edition's
	// gate), so People offers exactly those.
	if s.authr != nil {
		info["roles"] = s.authr.GivenRoles()
	}
	// Whether a person can sign in with a passkey at the address this request came
	// to: only where that address can be a relying party (an IP address cannot), and,
	// when the deployment declares its address, only within that address's name: a
	// browser refuses a ceremony whose relying party is not its own origin's.
	rpID := s.requestRPID(r)
	info["passkey_sign_in"] = rpID != "" && hostWithinRPID(r, rpID)
	// Where passkeys work: the deployment's declared address (its console address or an
	// explicit relying party), else this machine's own name (its fully qualified name, or its
	// mDNS name), which the certificate it serves names: the console names it to a person on
	// another of this server's addresses (its LAN address, its bare host name), /setup included,
	// before anyone could declare one. Public like the banner that prints it.
	if origin := s.passkeyOrigin(r); origin != "" {
		info["passkey_origin"] = origin
	}
	// How the edition's administrator made the console look: the sign-in page shows it, so it is
	// public. Absent when the console keeps its own look.
	if s.appearance != nil {
		if look := s.appearance.Look(r.Context()); look != nil {
			info["console_appearance"] = look
		}
	}
	// Where each placed capability lives (the engine's route-gate table), so the console keeps no copy.
	info["placement"] = s.editionPlacement()
	// The pin of the certificate this engine serves, so the console can print the full
	// `olivares login --server <address> --pin-sha256 <pin>` line for a self-signed
	// engine. It is public by nature: every TLS client receives the certificate.
	if s.tlsPin != nil {
		if pin := s.tlsPin(); pin != "" {
			info["tls_pin_sha256"] = pin
		}
	}
	// The fingerprint of the local CA a person installs to trust this server, to compare
	// with the one the server's console printed. Public like the certificate itself.
	if s.localCA != nil {
		if cert, fingerprint, ok := s.localCA(); ok {
			info["ca_fingerprint_sha256"] = fingerprint
			info["ca_fingerprint_sha1"] = secure.SHA1Fingerprint(cert)
			// What the authority is limited to: the names it can vouch for. Absent for one
			// from before the limit, which can vouch for any name.
			if s.caScope != nil {
				if names, limited, ok := s.caScope(); ok && limited {
					info["ca_limited_to"] = names
				}
			}
		}
	}
	if providers := s.loginProviders(r); len(providers) > 0 {
		info["sso_providers"] = providers
	}
	// The modules this node does not run, so the console hides what would only
	// answer module_not_enabled. Absent when every module runs.
	if off := s.modulesNotEnabled(); len(off) > 0 {
		info["modules_not_enabled"] = off
	}
	// Whether the session communication plane is effective: the console shows its
	// screens only then, and never probes a route to find out.
	if s.communicationReady != nil {
		info["communication_ready"] = s.communicationReady(r.Context())
	}
	// A new installation's console navigation lists the first job only; every
	// other page keeps its address. Absent on an installation that existed before.
	if s.previewsHidden {
		info["previews_hidden"] = true
	}
	// No invitation mailer: invite mode answers 409 invite_delivery_unavailable unless
	// it asks for delivery "link", so the console shows the link on the screen. Absent
	// when invitations are mailed.
	if s.inviteSender == nil {
		info["invite_delivery_unavailable"] = true
	}
	// Missing document converter or confinement: attaching a non-image document answers 422.
	// /v1/server-info is unauthenticated, so it exposes only a boolean and a stable code —
	// never host paths, install layout, or raw English sentences.
	if s.documentConversionUnavailable != nil {
		if code := s.documentConversionUnavailable(); code != "" {
			info["document_conversion_unavailable"] = true
			info["document_conversion_unavailable_code"] = code
		}
	}
	writeJSON(w, http.StatusOK, info)
}

// --- Agents (representative tenant-scoped CRUD) ------------------------------

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	tenant := mc.Tenant
	confinedWS, _ := p.ConfinedWorkspaceIn(tenant)
	var out listResponse[AgentDTO]
	// The confined scope is the boundary: it also matches rows without a workspace
	// when the caller is confined to the default one, which the OpEq filter misses.
	err := NewScopedData(s.st, tenant).View(withModuleRequestBoundary(r.Context(), tenant, p), func(sc store.Scope) error {
		sc, err := listScope(r.Context(), r, sc, confinedWS)
		if err != nil {
			return err
		}
		agents, page, err := sc.Agents().List(r.Context(), parseFilteredListQuery(r, confinedWS, stableListDefaultLimit))
		if err != nil {
			return err
		}
		out.Items = make([]AgentDTO, 0, len(agents))
		for _, a := range agents {
			out.Items = append(out.Items, toAgentDTO(a))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	tenant := mc.Tenant
	var dto AgentDTO
	err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		a, err := sc.Agents().Get(r.Context(), id)
		if err != nil {
			return err
		}
		dto = toAgentDTO(a)
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	tenant := mc.Tenant
	var in AgentInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if in.rebinds(model.Agent{}) && !s.mayBindAgent(r.Context(), p, tenant) {
		s.writeError(w, r, errAgentBinding)
		return
	}
	if !model.ID(in.WorkspaceID).IsZero() && mc.Resource.WorkspaceID.IsZero() && !s.mayFillDepartment(r.Context(), p, tenant, model.ID(in.WorkspaceID)) {
		s.writeError(w, r, errAgentPlacement)
		return
	}
	var dto AgentDTO
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		organization := sc
		var err error
		sc, err = collectionMutationScope(r, sc, mc, in.WorkspaceID)
		if err != nil {
			return err
		}
		var a model.Agent
		in.apply(&a)
		if err := refuseTakenExternalID(r.Context(), organization, a.ExternalID, ""); err != nil {
			return err
		}
		created, err := sc.Agents().Create(r.Context(), a)
		if err != nil {
			return err
		}
		dto = toAgentDTO(created)
		return appendAuditWithMeta(r.Context(), sc, p, "agent.create", "core.agent", created.ID, agentBindingRecord(model.Agent{}, created))
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, dto)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	p := mc.Principal
	tenant := mc.Tenant
	var in AgentInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	// An agent is placed in a department by an administrator, as a person is (membership:write,
	// the permission that files a group of people in a department): agent:write edits the
	// agent, not where it is placed. The question is asked before the write, of the placement
	// the agent has now, and the write refuses a placement that changed meanwhile. The
	// identity an agent is bound to is administered the same way (agentBindingPermission).
	var was model.Agent
	if err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		var err error
		was, err = sc.Agents().Get(r.Context(), id)
		return err
	}); err != nil {
		s.writeError(w, r, err)
		return
	}
	placed := was.WorkspaceID
	moving := model.ID(in.WorkspaceID) != placed
	if moving && !s.mayPlaceAgent(r.Context(), p, tenant) {
		s.writeError(w, r, errAgentPlacement)
		return
	}
	rebinding := in.rebinds(was)
	if rebinding && !s.mayBindAgent(r.Context(), p, tenant) {
		s.writeError(w, r, errAgentBinding)
		return
	}
	mayGroup := in.ExternalID != nil && s.mayGroupAgents(r.Context(), mc)
	var dto AgentDTO
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		in := in
		a, err := sc.Agents().Get(r.Context(), id)
		if err != nil {
			return err
		}
		if a.WorkspaceID != placed {
			return agentMovedMeanwhile{}
		}
		if grouped, err := agentIsGrouped(r.Context(), sc, id); err != nil {
			return err
		} else if grouped {
			if in.ExternalID == nil {
				kept := a.ExternalID
				in.ExternalID = &kept // as applyBinding keeps it for an agent that is bound
			}
			if *in.ExternalID != a.ExternalID && !mayGroup {
				return agentGroupingRefusal{}
			}
		}
		if in.rebinds(a) && !rebinding {
			return agentReboundMeanwhile{}
		}
		before := a
		in.apply(&a)
		if a.ExternalID != before.ExternalID {
			if err := refuseTakenExternalID(r.Context(), sc, a.ExternalID, id); err != nil {
				return err
			}
		}
		updated, err := sc.Agents().Update(r.Context(), a)
		if err != nil {
			return err
		}
		dto = toAgentDTO(updated)
		meta := agentBindingRecord(before, updated)
		if !moving {
			return appendAuditWithMeta(r.Context(), sc, p, "agent.update", "core.agent", id, meta)
		}
		if meta == nil {
			meta = map[string]any{}
		}
		meta["workspace_from"], meta["workspace_to"] = idOrEmpty(placed), idOrEmpty(updated.WorkspaceID)
		for key, ws := range map[string]model.ID{"department_from": placed, "department_to": updated.WorkspaceID} {
			if ws.IsZero() {
				continue
			}
			department, err := sc.Workspaces().Get(r.Context(), ws)
			if err != nil {
				return err
			}
			meta[key] = department.Name
		}
		return appendAuditWithMeta(r.Context(), sc, p, "agent.update", "core.agent", id, meta)
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	p := mc.Principal
	tenant := mc.Tenant
	// An agent that has an identity is deleted by who may unbind it (agentRemovalRefusal).
	// The question is asked before the write, of the agent as it is now, and the write refuses
	// an agent that got an identity meanwhile.
	var was model.Agent
	if err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		var err error
		was, err = sc.Agents().Get(r.Context(), id)
		return err
	}); err != nil {
		s.writeError(w, r, err)
		return
	}
	if !was.IdentityID.IsZero() && !s.mayBindAgent(r.Context(), p, tenant) {
		s.writeError(w, r, errAgentRemoval)
		return
	}
	// An unconfined caller with tenant-wide agent:write but without membership:write
	// (such as a tenant editor) cannot move a placed agent to another department or to
	// the organization root by deleting it and recreating it there. A caller confined to
	// the agent's own department stays bounded to that department on both delete and
	// create, and a workspace-scoped delegate (holding no tenant-wide agent:write) only
	// reaches departments explicitly granted to them.
	placed := was.WorkspaceID
	confinedWS, confined := p.ConfinedWorkspaceIn(tenant)
	canPlaceAny := s.mayPlaceAgent(r.Context(), p, tenant)
	if !placed.IsZero() && (!confined || placed != confinedWS) && !canPlaceAny &&
		s.mayWriteEveryAgent(r.Context(), p, tenant) && !s.mayFillDepartment(r.Context(), p, tenant, placed) {
		s.writeError(w, r, errAgentPlacement)
		return
	}
	mayGroup := s.mayGroupAgents(r.Context(), mc)
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		a, err := sc.Agents().Get(r.Context(), id)
		if err != nil {
			return err
		}
		if was.IdentityID.IsZero() && !a.IdentityID.IsZero() {
			return agentBoundMeanwhile{}
		}
		if a.WorkspaceID != placed && !canPlaceAny {
			return agentMovedMeanwhile{} // the route admitted the caller for the department it was in
		}
		// The membership table has no foreign key to agents, so the agent's group rows
		// would outlive it. Drop them in this same transaction, as handleDeleteAgentGroup
		// drops a group's roster, so no group reader meets a member with no agent behind it.
		// Each drop is audited like handleRemoveAgentGroupMember does: the rows are hard-deleted.
		memberships, err := drainMemberRows(r, sc, model.Filter{Column: "agent_id", Op: model.OpEq, Value: id.String()})
		if err != nil {
			return err
		}
		if len(memberships) > 0 && !mayGroup {
			return agentGroupingRefusal{}
		}
		for _, m := range memberships {
			if err := sc.AgentGroupMembers().Delete(r.Context(), m.ID); err != nil {
				return err
			}
			if err := appendAudit(r.Context(), sc, p, "agent_group.member.remove", "core.agent_group", m.GroupID); err != nil {
				return err
			}
		}
		if err := sc.Agents().Delete(r.Context(), id); err != nil {
			return err
		}
		return appendAuditWithMeta(r.Context(), sc, p, "agent.delete", "core.agent", id,
			agentBindingRecord(a, model.Agent{ExternalID: a.ExternalID}))
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Access graph (sensitive reads: self-audited) ----------------------------

func (s *Server) handleListAccessEdges(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	// F2: the tenant-wide access graph is denied to a workspace-confined operator by the
	// scoped-authz engine (accessgraph:read is an auth.IsOrganizationWideRead, with no workspace
	// to filter on), so the check below never admits a confined principal — the same guard covers
	// the access-map module's /graph|/neighbors|/attack-paths routes and the authz reverse query.
	p := mc.Principal
	tenant := mc.Tenant
	var out listResponse[AccessEdgeDTO]
	// A sensitive read runs in a committed Mutate so its self-audit persists
	// (an Append inside a View would be rolled back). The self-audit is coarse:
	// one event per call, not per row.
	err := s.st.Mutate(r.Context(), tenant, func(sc store.Scope) error {
		edges, page, err := sc.AccessEdges().List(r.Context(), parseListQuery(r, stableListDefaultLimit))
		if err != nil {
			return err
		}
		out.Items = make([]AccessEdgeDTO, 0, len(edges))
		for _, e := range edges {
			out.Items = append(out.Items, toAccessEdgeDTO(e))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return appendAudit(r.Context(), sc, p, "accessgraph.read", "core.access_edge", "")
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// NOTE: the raw HTTP route GET /v1/access-edges/drift and its handler were removed in
// (C2 /). It exposed UNRECONCILED store drift, which double-counts
// cross-origin access (an agent's observed access against the identity it assumes
// shows up as both a false unexpected access and a false unused grant) — shipping
// false positives to the Terraform provider and the compliance evidence engine. The
// only correct, reconciled drift is module III's GET /v1/m/accessmap/drift (it owns
// the reconciliation logic decision A). The store-level AccessEdges().Drift stays
// (module III consumes it internally via ReconciledDrift; security uses it as
// explicitly approximate, non-headline context) — only the raw HTTP surface is gone.

// --- IAM: users (superadmin), tokens, memberships ----------------------------

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	out := listResponse[UserDTO]{Items: []UserDTO{}}
	err := s.st.AuthView(r.Context(), func(as store.AuthScope) error {
		users, page, err := as.Users().List(r.Context(), parseListQuery(r, stableListDefaultLimit))
		if err != nil {
			return err
		}
		for _, u := range users {
			out.Items = append(out.Items, toUserDTO(u))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	// One rule for adding a person, here and in the console's onboarding: the
	// deployment's administrative step-up (none by default). A superadmin made
	// from the CLI no longer skips what an invitation asks for.
	if !s.requireStepUp(w, r, p) {
		return
	}
	var in createUserRequest
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	nu := auth.NewUser{
		Email: in.Email, DisplayName: in.DisplayName, Password: in.Password, Superadmin: in.Superadmin,
	}
	if strings.TrimSpace(in.Tenant) != "" {
		tenant, err := model.ParseTenantID(in.Tenant)
		if err != nil || tenant.IsZero() || tenant.IsSystem() {
			s.badRequest(w, r, "valid tenant required")
			return
		}
		workspaceID, ok := s.grantWorkspace(w, r, tenant, in.WorkspaceID)
		if !ok {
			return
		}
		nu.Tenant, nu.Role, nu.WorkspaceID = tenant, in.Role, workspaceID
	}
	u, m, err := s.authr.CreateUserWithMembership(r.Context(), p, nu)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	out := createdUserDTO{UserDTO: toUserDTO(u)}
	if !m.ID.IsZero() {
		out.Membership = membershipBody(m)
	}
	writeJSON(w, http.StatusCreated, out)
}

// createUserRequest is the POST /v1/users payload: the account, and optionally
// its first membership, granted in the same transaction. An existing account is
// never joined to a tenant afterwards without its holder's consent.
type createUserRequest struct {
	createUserInput
	Tenant      string `json:"tenant"`
	Role        string `json:"role"`
	WorkspaceID string `json:"workspace_id"`
}

// createdUserDTO is the POST /v1/users answer: the account and, when one was
// requested, its first membership.
type createdUserDTO struct {
	UserDTO
	Membership map[string]any `json:"membership,omitempty"`
}

// membershipBody is the JSON shape of a granted membership.
func membershipBody(m model.Membership) map[string]any {
	body := map[string]any{
		"id": m.ID.String(), "user_id": m.UserID.String(), "tenant": m.TargetTenantID.String(), "role": m.Role,
	}
	if !m.WorkspaceID.IsZero() {
		body["workspace_id"] = m.WorkspaceID.String()
	}
	return body
}

// writeConsentRequired is the one answer every tenant write that names an
// existing account which is not a member gives, whoever asks and whatever the
// account's state: 202 and nothing written.
func writeConsentRequired(w http.ResponseWriter) {
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "consent_required"})
}

// grantWorkspace validates an optional workspace confinement for a grant in
// tenant: it must name a real workspace there (the membership lives in the
// system tenant with no cross-tenant key, so the check is here, deny-closed
// against a typo that would silently confine to nothing).
func (s *Server) grantWorkspace(w http.ResponseWriter, r *http.Request, tenant model.TenantID, raw string) (model.ID, bool) {
	workspaceID := strings.TrimSpace(raw)
	if workspaceID == "" {
		return "", true
	}
	// Department-confined memberships (workspace_id != "") require Olivares AI Business.
	if err := s.departmentsEditionRefusal(); err != nil {
		s.writeError(w, r, err)
		return "", false
	}
	bad := false
	if verr := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		if _, gerr := sc.Workspaces().Get(r.Context(), model.ID(workspaceID)); gerr != nil {
			if errors.Is(gerr, store.ErrNotFound) {
				bad = true
				return nil
			}
			return gerr
		}
		return nil
	}); verr != nil {
		s.writeError(w, r, verr)
		return "", false
	}
	if bad {
		s.badRequest(w, r, "workspace_id names no workspace in the granted tenant")
		return "", false
	}
	return model.ID(workspaceID), true
}

// handleListSuperadmins lists every superadmin account with its active/inactive
// status — the read side of the superadmin lifecycle surface. Superadmin-
// scoped, read-only (no AAL3: it returns no secret, only the same non-secret shape
// as GET /v1/users).
func (s *Server) handleListSuperadmins(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	admins, err := s.authr.ListSuperadmins(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	out := listResponse[UserDTO]{Items: []UserDTO{}}
	for _, u := range admins {
		out.Items = append(out.Items, toUserDTO(u))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSetSuperadminActive is the write side of the superadmin lifecycle:
// enable or disable an INTERNAL superadmin account (active selects which). It is
// superadmin-scoped AND AAL3-gated (a privileged account-lifecycle action, like
// onboarding/SSO config), and deny-closed against total lockout in the service
// layer (auth.ErrLastSuperadmin → 409). Disabling is non-destructive and reversible.
func (s *Server) handleSetSuperadminActive(w http.ResponseWriter, r *http.Request, mc ModuleContext, active bool) {
	p := mc.Principal
	if !s.requireStepUp(w, r, p) {
		return
	}
	id := model.ID(chi.URLParam(r, "id"))
	if id.IsZero() {
		s.badRequest(w, r, "invalid user id")
		return
	}
	u, err := s.authr.SetSuperadminActive(r.Context(), p, id, active)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserDTO(u))
}

func (s *Server) handleDisableSuperadmin(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	s.handleSetSuperadminActive(w, r, mc, false)
}

func (s *Server) handleEnableSuperadmin(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	s.handleSetSuperadminActive(w, r, mc, true)
}

// requireTokenStepUp asks a signed-in person who is about to receive an API token that
// administers, by its role (auth.AdministrativeToken) or by what they were granted
// (auth.Authorizer.GrantsAdminister), for the administrative step-up a role change asks: the
// token changes roles later with nobody to ask. Any other token asks nothing, and neither does
// an API token that issues or rotates another (automation).
func (s *Server) requireTokenStepUp(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, role string, superadmin bool) bool {
	if p.Kind != auth.KindUser {
		return true
	}
	refusal := s.adminChangeStepUp(r, p)
	if refusal == nil || !auth.AdministrativeToken(role, superadmin) && !s.authz.GrantsAdminister(r.Context(), p.UserID, tenant, role) {
		return true
	}
	s.writeError(w, r, refusal)
	return false
}

func (s *Server) handleIssueToken(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	var in issueTokenInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	spec := auth.TokenSpec{Name: in.Name, Role: in.Role, Superadmin: in.Superadmin}
	if in.Superadmin {
		// Only a superadmin may mint a cross-tenant token.
		if !p.Superadmin {
			s.writeError(w, r, errForbidden)
			return
		}
	} else {
		bt, err := model.ParseTenantID(in.Tenant)
		if err != nil || bt.IsZero() || bt.IsSystem() {
			s.badRequest(w, r, "valid tenant required for a bound token")
			return
		}
		// The caller must hold token:write in the bound tenant.
		if !s.allow(r.Context(), p, "token:write", bt) {
			s.writeError(w, r, forbiddenFor("token:write", false))
			return
		}
		spec.BoundTenant = bt
	}
	if !s.requireTokenStepUp(w, r, p, spec.BoundTenant, spec.Role, spec.Superadmin) {
		return
	}
	token, stored, err := s.authr.IssueToken(r.Context(), p, spec)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token": token, "id": stored.ID.String(), "name": stored.Name,
	})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	id := model.ID(chi.URLParam(r, "id"))
	tok, err := s.authr.GetToken(r.Context(), id)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// A superadmin may revoke any token; otherwise the caller must be an admin of
	// the token's bound tenant. A token outside the caller's authority is reported
	// as not-found (404), NOT forbidden (403), so this endpoint cannot be used as a
	// cross-tenant existence oracle (mirrors not-found==other-tenant rule).
	if !p.Superadmin {
		if tok.BoundTenantID.IsZero() || !s.allow(r.Context(), p, "token:write", tok.BoundTenantID) {
			s.writeError(w, r, store.ErrNotFound)
			return
		}
	}
	if err := s.authr.RevokeToken(r.Context(), p, id); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListTokens returns tokens visible to the caller: a superadmin sees all
// active tokens; a tenant admin sees tokens bound to their tenant. A token acts in
// the whole organization, so a person placed in a department is refused the list
// (auth.IsOrganizationWideRead). Revoked tokens are excluded by default
// (?include_revoked=true to include them).
func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	q := parseListQuery(r, 0)
	if r.URL.Query().Get("include_revoked") != "true" {
		q.Filters = append(q.Filters, model.Filter{Column: "revoked", Op: model.OpEq, Value: false})
	}
	if !p.Superadmin {
		tenant, err := s.resolveTenant(r, p)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		if _, err := s.admit(r.Context(), auth.Request{
			Principal: p, Permission: "token:read", Tenant: tenant, Resource: auth.ResourceFor("token:read"),
		}, errForbidden, ungovernedRoute); err != nil {
			s.writeError(w, r, err)
			return
		}
		q.Filters = append(q.Filters, model.Filter{Column: "bound_tenant_id", Op: model.OpEq, Value: string(tenant)})
	}
	out := listResponse[TokenDTO]{Items: []TokenDTO{}}
	err := s.st.AuthView(r.Context(), func(as store.AuthScope) error {
		tokens, page, err := as.Tokens().List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, t := range tokens {
			out.Items = append(out.Items, toTokenDTO(t))
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRotateToken atomically creates a new token with the same spec and
// revokes the old one. The new token value is returned (shown once).
func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	id := model.ID(chi.URLParam(r, "id"))
	old, err := s.authr.GetToken(r.Context(), id)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !p.Superadmin {
		if old.BoundTenantID.IsZero() || !s.allow(r.Context(), p, "token:write", old.BoundTenantID) {
			s.writeError(w, r, store.ErrNotFound)
			return
		}
	}
	if old.Revoked {
		s.badRequest(w, r, "cannot rotate a revoked token")
		return
	}
	if !s.requireTokenStepUp(w, r, p, old.BoundTenantID, old.Role, old.IsSuperadmin) {
		return
	}
	// The replacement carries the stored role and the old token is revoked in the same
	// transaction (auth.RotateToken), in every edition.
	newToken, newStored, err := s.authr.RotateToken(r.Context(), p, old)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token": newToken, "id": newStored.ID.String(), "name": newStored.Name,
		"revoked_id": id.String(),
	})
}

func (s *Server) handleGrantMembership(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	var in grantMembershipInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	tenant, err := model.ParseTenantID(in.Tenant)
	if err != nil || tenant.IsZero() || tenant.IsSystem() {
		s.badRequest(w, r, "valid tenant required")
		return
	}
	userID, err := model.ParseID(in.UserID)
	if err != nil || userID.IsZero() {
		s.badRequest(w, r, "valid user_id required")
		return
	}
	if !s.allow(r.Context(), p, "membership:write", tenant) {
		s.writeError(w, r, forbiddenFor("membership:write", false))
		return
	}
	// A person's role is authority: a signed-in administrator meets the deployment's
	// administrative step-up first, or while none is saved the gate's default
	// (requireAdminChangeStepUp). An API token is not asked.
	if p.Kind == auth.KindUser && !s.requireAdminChangeStepUp(w, r, p) {
		return
	}
	// an OPTIONAL workspace confinement, validated in the GRANTED tenant.
	workspaceID, ok := s.grantWorkspace(w, r, tenant, in.WorkspaceID)
	if !ok {
		return
	}
	m, err := s.authr.GrantMembership(r.Context(), p, userID, tenant, in.Role, workspaceID)
	if errors.Is(err, auth.ErrConsentRequired) {
		writeConsentRequired(w)
		return
	}
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, membershipBody(m))
}

// --- System: tenant provisioning (superadmin) --------------------------------

// handleResidencyRegistry returns this instance's configured residency registry.
// The registry is already sorted by residency.Registry.Known. A nil registry is
// the honest single-region/default posture, represented by an empty (not null)
// region list.
func (s *Server) handleResidencyRegistry(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	out := residencyRegistryDTO{Regions: []string{}}
	if s.residency != nil {
		out.HomeRegion = s.residency.Home().String()
		out.Enforces = s.residency.Enforces()
		for _, region := range s.residency.Known() {
			out.Regions = append(out.Regions, region.String())
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// provisionOrg is the ONE tenant-provisioning path: POST /v1/system/orgs and
// first-boot setup both land here, so the first organization of an install is
// built exactly like every later one. SystemScope.CreateOrg allocates the tenant
// id, inserts the org row, seeds the tenant's "Default" workspace and starts its
// audit chain with org.create — all in a single transaction. The caller has
// already normalized and validated region against the residency registry (the pin
// is request input; an empty pin is unpinned and every instance serves it).
func (s *Server) provisionOrg(ctx context.Context, name, slug, region string) (model.Org, error) {
	var out model.Org
	err := s.st.System(ctx, func(sys store.SystemScope) error {
		o, err := sys.CreateOrg(ctx, model.Org{Name: name, Slug: slug, Status: model.StatusActive, DataRegion: region})
		if err != nil {
			return err
		}
		out = o
		return nil
	})
	if err != nil {
		return model.Org{}, err
	}
	return out, nil
}

// --- helpers -----------------------------------------------------------------

// allow is the boolean authorization check for a specific tenant.
func (s *Server) allow(ctx context.Context, p auth.Principal, perm auth.Permission, tenant model.TenantID) bool {
	return s.authz.Allowed(ctx, p, perm, tenant)
}

// appendAudit records a semantic audit event attributed to the principal, in the
// caller's transaction.
func appendAudit(ctx context.Context, sc store.Scope, p auth.Principal, action string, targetKind model.Kind, target model.ID) error {
	_, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: p.Actor(), ActorKind: p.ActorKind(),
		Action: action, TargetKind: targetKind, TargetID: target,
	})
	return err
}

const stableListDefaultLimit = 50

// parseListQuery builds a List query from ?limit and ?cursor. A zero default
// leaves the page size to the store for routes without the stable list contract.
func parseListQuery(r *http.Request, defaultLimit int) model.Query {
	q := model.Query{Limit: defaultLimit}
	if c := r.URL.Query().Get("cursor"); c != "" {
		q.Cursor = c
	}
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			q.Limit = n
		}
	}
	return q
}

// parseFilteredListQuery extends parseListQuery with workspace_id filtering for
// entities that carry the scoping column (agents, sessions, resources, agent-groups).
func parseFilteredListQuery(r *http.Request, confinedWS model.ID, defaultLimit int) model.Query {
	q := parseListQuery(r, defaultLimit)
	// a workspace-confined caller sees ONLY rows in its own workspace — the forced
	// filter OVERRIDES any caller-supplied ?workspace_id, so a confined operator can never
	// enumerate other workspaces' entities (the reconnaissance leak the roster filter also
	// closes). A tenant-wide caller (zero) keeps the optional caller-supplied filter.
	if !confinedWS.IsZero() {
		q.Filters = append(q.Filters, model.Filter{Column: "workspace_id", Op: model.OpEq, Value: confinedWS.String()})
		return q
	}
	if ws := r.URL.Query().Get("workspace_id"); ws != "" {
		q.Filters = append(q.Filters, model.Filter{
			Column: "workspace_id", Op: model.OpEq, Value: ws,
		})
	}
	return q
}

// listScope returns the scope a core list reads through. A confined caller already
// holds the confined scope (ScopedData applies it), so it is returned as it is. A
// tenant-wide caller that names ?workspace_id= reads through the same confinement to
// that workspace: the confined scope is the one definition of a workspace's rows,
// the rows without a workspace that belong to the default one included, which the
// hand OpEq filter of parseFilteredListQuery misses. That filter stays and is
// redundant on a confined scope, which replaces it. A name that is no workspace
// keeps the empty page the hand filter answers; any other failure, a missing
// default workspace included, fails the read.
func listScope(ctx context.Context, r *http.Request, sc store.Scope, confinedWS model.ID) (store.Scope, error) {
	if !confinedWS.IsZero() {
		return sc, nil
	}
	id, err := model.ParseID(r.URL.Query().Get("workspace_id"))
	if err != nil || id.IsZero() {
		return sc, nil
	}
	if _, err := sc.Workspaces().Get(ctx, id); errors.Is(err, store.ErrNotFound) {
		return sc, nil
	} else if err != nil {
		return nil, err
	}
	return store.ConfineWorkspace(ctx, sc, id)
}

// SetTLSPin gives server-info the pin of the certificate the engine serves (serve sets
// it once TLS is ready, before the listener starts). nil or "" leaves the field out.
func (s *Server) SetTLSPin(pin func() string) { s.tlsPin = pin }

// SetPreviewsHidden tells server-info whether this installation's console
// navigation lists the first job only (serve sets it from the deployment
// settings before the listener starts).
func (s *Server) SetPreviewsHidden(hidden bool) { s.previewsHidden = hidden }

// SetMachinePasskeyName gives server-info this machine's own name a passkey can hold (core/secure
// MachinePasskeyName), named as where passkeys work while the deployment declares no address.
// serve sets it once at start; "" names none.
func (s *Server) SetMachinePasskeyName(name string) { s.machinePasskeyName = name }

// passkeyOrigin is the origin where passkeys work, "" when there is none to name. A declared
// relying party names its own. With none, the relying party follows each request's address, so
// passkeys work at this machine's own name, at the port this request came to, when the
// certificate the server serves names it: a browser refuses a name it is not given.
func (s *Server) passkeyOrigin(r *http.Request) string {
	if s.webauthnUnusable {
		return ""
	}
	if s.webauthn.ID != "" {
		if len(s.webauthn.Origins) > 0 {
			return s.webauthn.Origins[0]
		}
		return ""
	}
	name := s.machinePasskeyName
	if name == "" || s.serverCert == nil || s.serverCert.Served == nil {
		return ""
	}
	summary, _, ok := s.serverCert.Served()
	if !ok || !summary.Covers(name) {
		return ""
	}
	addr, err := webaddr.Parse("the machine's passkey name", "https://"+name)
	if err != nil {
		return ""
	}
	if _, ok := auth.WebAuthnRPFromAddress(addr); !ok {
		return ""
	}
	origin := "https://" + name
	if _, port, err := net.SplitHostPort(r.Host); err == nil && port != "" && port != "443" {
		origin += ":" + port
	}
	return origin
}
