// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Login-attempt outcomes for olivares_auth_login_attempts_total (the
// docs/17 §5 "failed/throttled-login counter", previously audit-only). The
// classification deliberately counts only CREDENTIAL outcomes: a store outage
// during login is a 5xx in olivares_http_requests_total, not an abuse signal.
const (
	loginOutcomeSuccess   = "success"
	loginOutcomeFailed    = "failed"
	loginOutcomeLockedOut = "locked_out"
	// loginOutcomeBusy is an attempt whose password was never read because the server was
	// already checking as many as it does at once (auth.ErrAuthBusy). It is the one outcome
	// here that is about the server's load, and says nothing of the caller or the account.
	loginOutcomeBusy = "busy"
	// loginOutcomeAbandoned is an attempt that ended before the credential could be
	// read, because the CALLER went away or its own deadline passed: most visibly a
	// client that disconnected while the login throttle was holding the attempt, and
	// equally a context that expired during the account read or the session mint. It
	// is an attempt and it has an outcome, so it is counted — a counter that quietly
	// stopped recording the attempts a throttle is holding would read as calm exactly
	// when it is not.
	loginOutcomeAbandoned = "abandoned"
)

// firstOrgDefaultName and firstOrgDefaultSlug name the organization first-boot
// setup creates when the operator supplies none. Deliberately neutral and
// self-evident: what the estate is called is the operator's decision, and putting
// an invented brand in someone else's install is worse than an obvious label.
const (
	firstOrgDefaultName = "Default Organization"
	firstOrgDefaultSlug = "default"
)

// setupRollbackTimeout bounds the compensating tenant drop below. It runs on a
// context detached from the request, so it needs a deadline of its own.
const setupRollbackTimeout = 15 * time.Second

// handleSetup runs first-boot setup: it creates the FIRST ORGANIZATION and the
// first superadmin that owns it. It requires the one-time setup token (verified
// in constant time), is atomic against concurrent setup, and consumes the token
// on success. It is exempt from the setup gate so it is reachable while no user
// exists.
//
// Both halves are required for a usable install. Every tenant-scoped route
// resolves its tenant from the caller's grants or an explicit X-Olivares-Tenant
// header, so a superadmin created with no organization and no membership has
// nothing to select: the console cannot send the header and every tenant-scoped
// endpoint answers 400 "tenant required" forever. That check is correct and stays
// — what was missing is the tenant it asks for.
//
// Ordering and atomicity. The tenant is provisioned FIRST and the superadmin
// second, because the two live in different units of work (the cross-tenant
// System path and the auth partition) and only this order is recoverable: the
// account+membership pair commits atomically in ONE transaction, and if it fails
// the tenant is rolled back by rollbackFirstOrg. The reverse order would close
// setup (a user exists ⇒ ErrSetupComplete) before its tenant existed, leaving an
// install that can neither be used nor re-set-up.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	var in setupInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	ok, err := s.setupTok.Match(in.Token)
	if err != nil {
		// The engine cannot read its own token: a deployment fault, so it
		// answers setup_token_unreadable and logs the path and the errno.
		s.writeError(w, r, err)
		return
	}
	if !ok {
		s.writeError(w, r, errForbidden)
		return
	}
	// The door closes for good once any account exists, and the accounts are what say so,
	// never the token file: a restored store brings its administrators back while the
	// replacement machine's own token can still be on disk. A token that matches is then
	// refused before the password or any organization is looked at, so nothing is created
	// (409 setup_complete; a wrong or used token keeps its 403).
	complete, err := s.setupState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if complete {
		s.writeError(w, r, auth.ErrSetupComplete)
		return
	}
	if s.applianceDR {
		if s.drSvc == nil {
			s.writeError(w, r, errDRUnavailable)
			return
		}
		if !s.hostAdminOpen(r.Context()) && !in.BackupKeySaved {
			s.badRequest(w, r, "save the appliance recovery key separately from its backups, then confirm backup_key_saved")
			return
		}
		if _, err := s.drSchedulePassphrase(); err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	if err := auth.ValidateEmail(in.Email); err != nil {
		s.writeError(w, r, err)
		return
	}
	// Reject what is already known to be unusable BEFORE provisioning anything: a
	// request that cannot produce a superadmin must not leave a tenant behind.
	if len(in.Password) < auth.MinPasswordLen {
		s.writeError(w, r, auth.ErrWeakPassword)
		return
	}
	if err := auth.ValidateBootstrapName(in.DisplayName); err != nil {
		s.writeError(w, r, err)
		return
	}
	name, slug := firstOrgNaming(in.Organization)
	org, err := s.firstOrg(r.Context(), name, slug)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	u, _, err := s.authr.BootstrapSuperadminNamed(r.Context(), in.Email, in.DisplayName, in.Password, org.TenantID)
	if err != nil {
		s.rollbackFirstOrg(r.Context(), org.TenantID)
		s.writeError(w, r, err)
		return
	}
	// Single-use: the token is invalidated and setup is now closed. On a seedless appliance image
	// whose host has no administrator yet, the token stays for one more step, the host
	// administrator (handleHostAdminCreate), which consumes it: setup itself is closed either way,
	// because a user now exists.
	if !s.hostAdminOpen(r.Context()) {
		if cerr := s.setupTok.Consume(); cerr != nil {
			s.log.Error("api: failed to consume setup token", "err", cerr)
		}
	}
	s.setupComplete.Store(true)
	if s.afterSetup != nil {
		s.afterSetup(r.Context())
	}
	if fn := s.afterSetupTenant.Load(); fn != nil && *fn != nil {
		(*fn)(r.Context(), org.TenantID)
	}
	writeJSON(w, http.StatusCreated, setupResponse{UserDTO: toUserDTO(u), Organization: toOrgDTO(org)})
}

// firstOrg returns the organization the first superadmin will own, provisioning
// it through provisionOrg — the same path POST /v1/system/orgs uses, which also
// seeds the tenant's "Default" workspace and its audit chain.
//
// It ADOPTS an existing organization carrying the same slug instead of failing on
// the unique slug index. While setup is still open no user exists, so such a row
// can only be the residue of an earlier attempt whose rollback did not run (see
// rollbackFirstOrg): an install must never become permanently un-set-uppable
// because of it. Adoption is safe — BootstrapSuperadminOwning re-checks "no user
// exists" transactionally, and rollbackFirstOrg refuses to drop a tenant that
// already has a member.
//
// The first tenant is provisioned pinned to the home region when this instance
// enforces residency (a region-scoped instance must hold only data it serves) and
// unpinned otherwise, which residency.Registry.Serves accepts everywhere.
func (s *Server) firstOrg(ctx context.Context, name, slug string) (model.Org, error) {
	existing, found, lookupErr := s.orgBySlug(ctx, slug)
	if lookupErr != nil && !errors.Is(lookupErr, store.ErrEnumerationNotAuthoritative) {
		return model.Org{}, lookupErr
	}
	if found {
		return existing, nil
	}
	region := ""
	if s.residency.Enforces() {
		region = s.residency.Home().String()
	}
	// The default PostgreSQL pool can create a tenant under its new tenant bind
	// without enumerating the estate. Try that write; the unique slug constraint
	// prevents adopting or replacing an organization the pool cannot see.
	org, err := s.provisionOrg(ctx, name, slug, region)
	if errors.Is(err, store.ErrConflict) && lookupErr != nil {
		// An older orphan with this slug needs authoritative lookup for adoption.
		return model.Org{}, lookupErr
	}
	return org, err
}

// orgBySlug looks up a tenant org by its unique slug, skipping the reserved
// system tenant (which is not a business tenant anybody is granted a role in).
func (s *Server) orgBySlug(ctx context.Context, slug string) (model.Org, bool, error) {
	var (
		out   model.Org
		found bool
	)
	err := s.st.System(ctx, func(sys store.SystemScope) error {
		orgs, lerr := sys.ListOrgs(ctx)
		if lerr != nil {
			return lerr
		}
		for _, o := range orgs {
			if o.TenantID.IsZero() || o.TenantID.IsSystem() || o.Slug != slug {
				continue
			}
			out, found = o, true
			return nil
		}
		return nil
	})
	if err != nil {
		return model.Org{}, false, err
	}
	return out, found, nil
}

// rollbackFirstOrg compensates a setup that provisioned a tenant and then failed
// to create the superadmin that owns it: the tenant has no owner and setup is
// still OPEN, so it must not survive as an orphan.
//
// It refuses to drop a tenant that ALREADY HAS A MEMBER. Under concurrent setup
// the loser must never delete the winner's tenant, and the check is exact rather
// than racy: the winner's user and membership commit in the SAME transaction, so
// by the time the loser is told ErrSetupComplete that membership is committed and
// visible. It runs on a context detached from the request, because a client that
// hung up must not leave the orphan behind.
//
// LIMIT, stated rather than hidden: this is a compensating action, not one
// transaction — the auth partition and the cross-tenant provisioning path are
// separate units of work by design, so no single commit spans them. If the
// compensation itself fails (a store outage), an ownerless tenant survives; setup
// stays open. With authoritative lookup the next attempt adopts that tenant;
// an app-only PostgreSQL install needs an admin pool for that recovery. What can never
// happen in any ordering is the state this whole handler exists to prevent: a
// closed setup whose superadmin owns nothing.
func (s *Server) rollbackFirstOrg(ctx context.Context, tenant model.TenantID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), setupRollbackTimeout)
	defer cancel()
	owned, err := s.authr.TenantHasMembership(ctx, tenant)
	if err != nil {
		// Deny-closed on the DESTRUCTIVE side: not knowing whether the tenant has an
		// owner is not permission to delete it.
		s.log.Error("api: setup rollback could not establish tenant ownership; leaving the tenant in place",
			"tenant", tenant.String(), "err", err)
		return
	}
	if owned {
		return // a concurrent setup won the bootstrap and owns this tenant
	}
	if derr := s.st.System(ctx, func(sys store.SystemScope) error {
		return sys.DropTenant(ctx, tenant)
	}); derr != nil {
		s.log.Error("api: setup tenant rollback failed; retry needs authoritative organization lookup",
			"tenant", tenant.String(), "err", derr)
	}
}

// firstOrgNaming derives the (name, slug) of the first organization from the
// OPTIONAL name in the setup body, falling back to the neutral default.
func firstOrgNaming(requested string) (name, slug string) {
	name = strings.TrimSpace(requested)
	if name == "" {
		return firstOrgDefaultName, firstOrgDefaultSlug
	}
	slug = orgSlugFrom(name)
	if slug == "" {
		// A name with nothing sluggable in it (e.g. non-Latin script) keeps its name
		// and takes the default handle — never an empty slug.
		slug = firstOrgDefaultSlug
	}
	return name, slug
}

// orgSlugFrom folds a human organization name into the short, URL-safe handle
// shape the rest of the product uses for slugs (SlugPattern: a leading
// alphanumeric, then alphanumerics and hyphens, 63 chars max). It returns "" when
// nothing usable survives, which the caller replaces with the default.
func orgSlugFrom(name string) string {
	var b strings.Builder
	pendingHyphen := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			pendingHyphen = false
			continue
		}
		pendingHyphen = true
	}
	slug := b.String()
	if len(slug) > 63 {
		slug = strings.TrimRight(slug[:63], "-")
	}
	return slug
}

// handleLogin validates email/password and returns a session token — or, when
// the account's second factor gates the login, the pending challenge the
// caller completes at /v1/auth/totp/challenge (or enrolls through first).
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if wantsBrowserSession(r) && !BrowserSameOrigin(r) {
		s.writeError(w, r, s.originRefusal(r))
		return
	}
	var in loginInput
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if err := auth.ValidateEmail(in.Email); err != nil {
		s.writeError(w, r, err)
		return
	}
	res, err := s.authr.LoginFrom(r.Context(), in.Email, in.Password, clientIP(r), r.Header.Values("X-Forwarded-For"))
	s.countLogin(err)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if res.RequiresMFA() {
		writeJSON(w, http.StatusOK, map[string]any{
			"mfa_required":         true,
			"mfa_token":            res.MFAToken,
			"enrolment_required":   res.MFAEnrolmentRequired,
			"pending_expires_in_s": int(auth.TOTPPendingTTL.Seconds()),
		})
		return
	}
	writeJSON(w, http.StatusOK, SessionEnvelope(w, r, res.Token, res.Session))
}

// countLogin counts a sign-in's outcome, by password or by passkey.
func (s *Server) countLogin(err error) {
	switch {
	case err == nil:
		s.mLogin.Inc(loginOutcomeSuccess)
	case errors.Is(err, auth.ErrLockedOut):
		s.mLogin.Inc(loginOutcomeLockedOut)
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.mLogin.Inc(loginOutcomeFailed)
	case errors.Is(err, auth.ErrAuthBusy):
		s.mLogin.Inc(loginOutcomeBusy)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		s.mLogin.Inc(loginOutcomeAbandoned)
	}
}

// handleRefresh rotates the calling session's credential and extends its expiry,
// returning a fresh token (the old one stops working). Like logout it applies only to
// session principals; an API token is reissued via /v1/tokens, not refreshed
// (deny-closed for non-renewable principals). Same response shape as login.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if p.Kind != auth.KindUser {
		s.badRequest(w, r, "refresh applies to session principals; tokens are reissued via /v1/tokens")
		return
	}
	token, sess, err := s.authr.RefreshSession(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, SessionEnvelope(w, r, token, sess))
}

// handleLogout revokes the calling session. It does not apply to token principals.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if p.Kind != auth.KindUser {
		s.badRequest(w, r, "logout applies to session principals; revoke tokens via /v1/tokens")
		return
	}
	if err := s.authr.RevokeSession(r.Context(), p, p.CredID); err != nil {
		s.writeError(w, r, err)
		return
	}
	if browserCredential(r) != "" {
		clearBrowserCookie(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleWhoami returns the calling principal's identity and grants.
//
// each grant carries the principal's EFFECTIVE PERMISSION SET in that tenant, so
// the console answers "may I?" by set membership instead of re-deriving the RBAC rule
// client-side. The set is per GRANT, not per principal, for two reasons that are both
// load-bearing: the role — hence the set — differs per tenant, and the console's
// can(permission, {tenant}) accepts a tenant other than the active one, a capability a
// single principal-wide set would drop in silence.
//
// A grant whose membership is workspace-CONFINED also reports the workspace, and
// its set already has what confinement refuses regardless of what the action targets
// removed (auth.ConfinementRemoves: the reads of the whole organization, the profile
// set-up and the organization's keys). The rest of confinement
// is resolved per request from the store and is NOT expressible here; see
// auth.EffectivePermissions for the full statement of what this set does and does not
// carry.
func (s *Server) handleWhoami(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	grants := make([]map[string]any, 0)
	names := s.ownTenantNames(r.Context(), p.Tenants())
	for _, t := range p.Tenants() {
		role, _ := p.RoleIn(t)
		ws, confined := p.ConfinedWorkspaceIn(t)
		g := map[string]any{
			"tenant":      t.String(),
			"role":        role,
			"permissions": s.grantedPermsFor(r.Context(), p, t, role, confined),
		}
		if confined {
			g["confined_workspace"] = ws.String()
			if name := s.ownWorkspaceName(r.Context(), t, ws); name != "" {
				g["confined_workspace_name"] = name
			}
		}
		if name := names[t]; name != "" {
			g["tenant_name"] = name
		}
		grants = append(grants, g)
	}
	out := map[string]any{
		"kind":         string(p.Kind),
		"user_id":      idOrEmpty(p.UserID),
		"actor":        p.Actor(),
		"display_name": p.DisplayName,
		"superadmin":   p.Superadmin,
		"grants":       grants,
	}
	if p.Kind == auth.KindUser && p.Email != "" {
		out["email"] = p.Email
	}
	if p.Superadmin && len(grants) == 0 {
		if only := s.onlyTenant(r.Context()); !only.IsZero() {
			out["only_tenant"] = only.String()
		}
	}
	if p.PasswordChangeRequired {
		out["password_change_required"] = true
	}
	// the session's verified assurance (contract: aal is a NUMBER,
	// amr a string list). Emitted only for session principals — a token carries
	// no human assurance and the panel fails closed to AAL1 on absence.
	if p.Kind == auth.KindUser && p.AAL > 0 {
		out["aal"] = p.AAL
		out["session_ttl_seconds"] = auth.DefaultSessionTTL.Seconds()
		if len(p.AMR) > 0 {
			out["amr"] = p.AMR
		}
		// What administrative actions demand here, and whether this session
		// meets it, so the console gates exactly where the engine does.
		out["admin_step_up"] = auth.StepUpPolicyFrom(r.Context())
		out["step_up_satisfied"] = auth.StepUpSatisfied(r.Context(), p)
	}
	// Deployment readiness, not this principal's certificate, OCSP, AAL, or grants.
	out["authentication_configuration"] = map[string]any{
		"piv_configured": s.pivVerifierRootsConfigured(),
	}
	writeJSON(w, http.StatusOK, out)
}

// onlyTenant is the installation's one organization, or zero when it has none, several, or
// a list this store cannot vouch for: a client given no organization may work in it, and
// must never be told that one of several is the only one.
func (s *Server) onlyTenant(ctx context.Context) model.TenantID {
	var only model.TenantID
	if s.st == nil {
		return only
	}
	if err := s.st.System(ctx, func(sys store.SystemScope) error {
		orgs, err := sys.ListOrgs(ctx)
		if err != nil {
			return err
		}
		for _, o := range orgs {
			if o.TenantID.IsZero() || o.TenantID.IsSystem() {
				continue
			}
			if !only.IsZero() {
				only = model.TenantID("")
				return nil
			}
			only = o.TenantID
		}
		return nil
	}); err != nil {
		return model.TenantID("")
	}
	return only
}

// ownWorkspaceName is the name of the workspace (department) the caller's own membership
// is confined to, read in the caller's own tenant: it names only their own department, which
// a confined person cannot read otherwise (the workspace reads ask tenant:read). "" when it
// cannot be read.
func (s *Server) ownWorkspaceName(ctx context.Context, tenant model.TenantID, ws model.ID) string {
	if s.st == nil {
		return ""
	}
	var name string
	_ = s.st.View(ctx, tenant, func(sc store.Scope) error {
		w, err := sc.Workspaces().Get(ctx, ws)
		if err == nil {
			name = w.Name
		}
		return err
	})
	return name
}

// ownTenantNames reads the organization display name of each of the principal's own
// tenants, so the console can name them without the cross-tenant org listing
// (/v1/system/orgs, which needs the admin pool). Each name is read with that
// tenant's own pin; a name that cannot be read is left out, never an error.
func (s *Server) ownTenantNames(ctx context.Context, tenants []model.TenantID) map[model.TenantID]string {
	names := map[model.TenantID]string{}
	if s.st == nil || len(tenants) == 0 {
		return names
	}
	_ = s.st.System(ctx, func(sys store.SystemScope) error {
		for _, t := range tenants {
			if org, err := sys.GetOrg(ctx, t); err == nil {
				names[t] = org.Name
			}
		}
		return nil
	})
	return names
}

// clientIP returns the real transport peer of r (RemoteAddr) — the one address
// this engine observed for itself, never a spoofable X-Forwarded-For. It is what
// the login-surface network allow-list, the failed-login audit, the address
// recorded on a session all key on. The login throttle can separately select a
// forwarded address from explicitly configured trusted proxy networks; that
// selection does not change this peer identity.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type authSessionDTO struct {
	Name       string  `json:"name"`
	ID         string  `json:"id"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	Kind       string  `json:"kind"`
	CreatedIP  string  `json:"created_ip,omitempty"`
	Current    bool    `json:"current"`
	ExpiresAt  string  `json:"expires_at"`
}

func handleAuthSessionDTO(session model.AuthSession, current bool) authSessionDTO {
	var lastUsed *string
	if session.LastUsedAt != nil {
		value := session.LastUsedAt.String()
		lastUsed = &value
	}
	kind := session.ClientKind
	if kind == "" {
		kind = model.SessionClientUnknown
	}
	return authSessionDTO{
		Name: session.DeviceName, ID: session.ID.String(), CreatedAt: session.CreatedAt.String(), LastUsedAt: lastUsed,
		Kind: kind, CreatedIP: session.CreatedIP, Current: current, ExpiresAt: session.ExpiresAt.String(),
	}
}

func (s *Server) handleAuthSessions(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	currentID := mc.Principal.CredID
	sessions, err := s.authr.ListOwnSessions(r.Context(), mc.Principal)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	slices.SortFunc(sessions, func(a, b model.AuthSession) int {
		if a.ID == currentID && b.ID != currentID {
			return -1
		}
		if b.ID == currentID && a.ID != currentID {
			return 1
		}
		return b.CreatedAt.Time().Compare(a.CreatedAt.Time())
	})
	out := listResponse[authSessionDTO]{Items: make([]authSessionDTO, 0, len(sessions))}
	for _, session := range sessions {
		out.Items = append(out.Items, handleAuthSessionDTO(session, session.ID == currentID))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAuthSessionDelete(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	id, err := model.ParseID(chi.URLParam(r, "id"))
	if err != nil || id.IsZero() {
		s.badRequest(w, r, "invalid session id")
		return
	}
	if err := s.authr.RevokeOwnSession(r.Context(), mc.Principal, id); err != nil {
		if errors.Is(err, auth.ErrCurrentSession) {
			s.badRequest(w, r, s.sentinelText(r, err, auth.ErrCurrentSession))
			return
		}
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUserSessionsDelete(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.requireStepUp(w, r, mc.Principal) {
		return
	}
	accountID, ok := totpAccountParam(w, r)
	if !ok {
		return
	}
	if err := s.authr.RevokeSessionsInTenant(r.Context(), mc.Principal, mc.Tenant, accountID); err != nil {
		if errors.Is(err, auth.ErrCurrentSession) {
			s.badRequest(w, r, "Use your own sign-ins to end your sessions.")
			return
		}
		s.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
