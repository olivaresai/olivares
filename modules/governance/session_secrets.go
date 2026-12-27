// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SECRETS THAT AGENTS USE, GRANTED.
//
// A secret that agents use is an env/ entry of the organization's sealed store
// (modules/sessions session_secret_values.go): entered once, never read back by anyone. This
// file makes it something an administrator registers and grants. A registration names the
// variable the secret declares and the one HTTPS address where it is used: the server is
// to add the value there, for the sessions of the people the grant covers, so the value
// never enters a session. A secret with no address cannot be granted. This file opens no
// value and hands none to anybody: it stores, lists and removes registrations and grants,
// and answers which secrets a grant gives a person now (SessionSecretsGrantedTo).
//
// The grant is the scoped grant folders and shared vaults use, anchored at the secret
// itself: one folder Resource whose URI is secret:<name> stands for the secret, its metadata
// names the variable and the address, and a grant of viewer on that Resource to a person or
// a directory group is the grant. No table and no column is added. Like a vault, the secret
// opens only through a grant anchored at it: an organization role, the owner's included, a
// grant on a workspace or on the tenant, and an administrator's own standing open nothing
// (sessionSecretHeld).
//
// What an edition may author is the value the folder grant uses (grantRulesAt): none below
// Engineer, a person at Engineer, a person, a group or a department from Business. The same
// value decides what a grant gives, so a grant a higher edition stored is listed and
// removable below it and gives nothing there.

const (
	// SessionSecretURIPrefix marks a folder Resource as the anchor of a secret that agents
	// use: its URI is secret:<name>, the name of the env/ entry it stands for. The one
	// constant is the server's (core/auth), which the lists of Resources read too.
	SessionSecretURIPrefix = auth.SessionSecretURIPrefix
	// sessionSecretNamePrefix is the store namespace a session may receive
	// (modules/sessions secretEnvPrefix).
	sessionSecretNamePrefix = "env/"
	// sessionSecretEnvKey is the anchor's metadata key for the variable the secret declares.
	sessionSecretEnvKey = "env"
	// sessionSecretHostKey is the anchor's metadata key for the one HTTPS address where the
	// secret is used: https://host[:port].
	sessionSecretHostKey = "host"
	// sessionSecretLabelKey is the anchor's metadata key for the label: what the secret is
	// for, in words a person reads wherever the secret is listed. It is never the value and
	// never the identity: the store name stays what the secret is named by.
	sessionSecretLabelKey   = "label"
	sessionSecretLabelMax   = 120
	sessionSecretFolderKind = "folder"
	// sessionSecretNote marks the grant in the grants list an administrator reads.
	sessionSecretNote = "secret"

	sessionSecretRegisterAction   = "governance.session_secret.register"
	sessionSecretUnregisterAction = "governance.session_secret.unregister"
	sessionSecretGrantAction      = "governance.session_secret.grant"
	sessionSecretRevokeAction     = "governance.session_secret.revoke"

	// The capability keys of the two edition refusals.
	sessionSecretCapability      = "session-secrets"
	sessionSecretGroupCapability = "session-secret-groups"
	sessionSecretTitle           = "Granting a secret that agents use"
	sessionSecretGroupTitle      = "Granting a secret to a group or a department"
)

// The routes' permissions. Read lists what the caller may see: an administrator of these
// secrets every one, anyone else only what a grant gives them. Admin registers, grants and
// revokes; it is refused to an administrator confined to one workspace, because the secrets
// are the organization's. These are the people who may store an env/ secret (tenant
// administration, core/api handlers_secrets.go).
const (
	permSessionSecretRead  auth.Permission = "governance:session-secret:read"
	permSessionSecretAdmin auth.Permission = "governance:session-secret:admin"
)

// SessionSecretGrant is a secret that agents use which a grant gives one person now.
type SessionSecretGrant struct {
	// ID is the anchor's id: what the routes and the record name the secret by.
	ID string
	// Secret is the env/ entry of the sealed store.
	Secret string
	// Env is the variable the secret declares.
	Env string
	// Host is the one HTTPS address the secret declares, where the server adds it.
	Host string
}

// SessionSecretDoor asks the one authorization door a question whose role term was removed
// (auth.RouteMetadata.RequireScopedGrant) and returns whether it is allowed with the grants
// that decided it. A request passes the server's admission seam, a launch the server's
// authorizer: the deny overlay and the forbids apply on both.
type SessionSecretDoor func(context.Context, auth.Request) (bool, auth.DecisionExplanation)

// UseSessionSecretVariableCheck wires the rule for a variable a secret may set: the names
// the runtime, a provider or the host reserve are refused at registration, where an
// administrator reads why, and not at each launch of the people it was granted to. It
// returns "" for a name a secret may set. Without it only the shape of the name is checked.
// The composition root calls it before the module serves.
func (m *Module) UseSessionSecretVariableCheck(problem func(env string) string) {
	m.sessionSecretVariable = problem
}

// UseSessionSecretStored wires the question whether the organization's store holds a value
// under a name, asked at registration: a name with no value is not a secret yet. It never
// opens the value. Without it the question is not asked. The composition root calls it
// before the module serves.
func (m *Module) UseSessionSecretStored(stored func(ctx context.Context, tenant model.TenantID, secret string) (bool, error)) {
	m.sessionSecretStored = stored
}

// UseSessionSecretAddressCheck wires the rule for the address a secret is used at: one
// whose name does not resolve from the server, or that resolves to this server, to
// loopback, to a link-local address or to a cloud metadata service, is refused at
// registration, where the administrator who typed it reads it (modules/sessions
// SecretAddressProblem; the server applies the rule again when a session starts). It
// returns "" for an address a secret may be used at now, and one sentence for every other.
// Without it only the shape of the address is checked. The composition root calls it
// before the module serves.
func (m *Module) UseSessionSecretAddressCheck(problem func(ctx context.Context, address string) string) {
	m.sessionSecretAddress = problem
}

// UseSessionSecretRevoked wires what runs after a grant on a secret is removed, by its own
// route, by the generic grant route or with its registration: the sessions started under
// the grant whose launcher is no longer covered are stopped (modules/sessions
// StopForRevokedSecret). nil runs nothing. The composition root calls it before the module
// serves.
func (m *Module) UseSessionSecretRevoked(revoked func(ctx context.Context, tenant model.TenantID, secret string)) {
	m.sessionSecretRevoked = revoked
}

// UseSessionSecretGroupCheck wires the question whether a group id names a directory group
// of the tenant, asked before a secret is granted to a group or a department (a department
// is a directory group). Without it a grant to a group is refused, since nothing can say
// the group is the organization's. The composition root calls it before the module serves.
func (m *Module) UseSessionSecretGroupCheck(found func(ctx context.Context, tenant model.TenantID, group model.ID) (bool, error)) {
	m.sessionSecretGroup = found
}

// sessionSecret is one registered secret: its anchor, the env/ entry, the variable and
// the address. Host is "" for an anchor that carries no address this file accepts: it is
// listed, and it cannot be granted and gives nothing.
type sessionSecret struct {
	ID     model.ID
	Secret string
	Env    string
	Host   string
	// Label is what the secret is for, as a person reads it; "" when none was given.
	Label string
	// Workspace is the workspace the anchor lives in: the organization's (sessionSecretCandidates
	// fills the default workspace in for an anchor stored with none). The question a read of the
	// secret asks names it, so a person confined to a department is asked about the
	// organization's secret, not about one of their own department.
	Workspace model.ID
}

type sessionSecretInput struct {
	Secret string `json:"secret"`
	Env    string `json:"env"`
	Host   string `json:"host"`
	// Label is optional. A registration that omits it keeps the stored one, so a client
	// from before the field does not erase it; an empty one removes it.
	Label *string `json:"label"`
}

type sessionSecretSubjectInput struct {
	SubjectKind string `json:"subject_kind"`
	SubjectRef  string `json:"subject_ref"`
}

type sessionSecretGrantDTO struct {
	SubjectKind string `json:"subject_kind"`
	SubjectRef  string `json:"subject_ref"`
	GrantedBy   string `json:"granted_by,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
}

// sessionSecretDTO never carries a value: the store keeps it and no route returns it.
type sessionSecretDTO struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	Env    string `json:"env"`
	// Host is the HTTPS address where the secret is used; "" when it has none.
	Host string `json:"host"`
	// Label is what the secret is for, as a person reads it; absent when none was given.
	Label string `json:"label,omitempty"`
	// Grants is who the secret is granted to. Only an administrator of these secrets reads it.
	Grants []sessionSecretGrantDTO `json:"grants,omitempty"`
	// Kind is the kind of secret, as the secret list says it: every secret registered here
	// is one that agents use and nobody reads (api.SecretKindAgentsUse).
	Kind string `json:"kind"`
}

func (m *Module) registerSessionSecretRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/session-secrets", permSessionSecretRead, m.handleListSessionSecrets)
	reg.Handle("PUT", "/session-secrets", permSessionSecretAdmin, m.handleRegisterSessionSecret)
	reg.Handle("GET", "/session-secrets/{id}", permSessionSecretRead, m.handleGetSessionSecret)
	reg.Handle("DELETE", "/session-secrets/{id}", permSessionSecretAdmin, m.handleUnregisterSessionSecret)
	reg.Handle("PUT", "/session-secrets/{id}/grants", permSessionSecretAdmin, m.handleGrantSessionSecret)
	reg.Handle("DELETE", "/session-secrets/{id}/grants", permSessionSecretAdmin, m.handleRevokeSessionSecret)
}

// sessionSecretRules is what the running edition authors, and what a stored grant gives.
func (m *Module) sessionSecretRules() (grantRules, bool) {
	edition := license.EditionCommunity
	if m.grantEdition != nil {
		edition = m.grantEdition()
	}
	return grantRulesAt(edition)
}

// offersSecretSubject reports whether the rules grant a secret to that kind of subject. A
// secret is granted to a person, a group or a department; a role is never its subject.
func (rules grantRules) offersSecretSubject(kind string) bool {
	if kind != subjectUser && kind != subjectGroup && kind != subjectDepartment {
		return false
	}
	return rules.subjects == nil || slices.Contains(rules.subjects, kind)
}

// isSessionSecretAnchor reports whether res has the shape of a secret's anchor, registered
// or not. The generic grant route refuses every one of them.
func isSessionSecretAnchor(res model.Resource) bool {
	return auth.IsSessionSecretAnchor(res.Kind, res.URI)
}

// sessionSecretFromResource reads a registered secret from its anchor. An anchor whose name
// is not an env/ entry or that declares no variable is not one. An address the anchor
// carries is read through the rule a registration applies; one that does not pass reads
// as none.
func sessionSecretFromResource(res model.Resource) (sessionSecret, bool) {
	if !isSessionSecretAnchor(res) {
		return sessionSecret{}, false
	}
	name := strings.TrimPrefix(res.URI, SessionSecretURIPrefix)
	env, _ := res.Metadata[sessionSecretEnvKey].(string)
	if validSessionSecretName(name) != "" || !validVariableShape(env) {
		return sessionSecret{}, false
	}
	stored, _ := res.Metadata[sessionSecretHostKey].(string)
	host, _ := sessionSecretAddress(stored)
	label, _ := res.Metadata[sessionSecretLabelKey].(string)
	return sessionSecret{ID: res.ID, Secret: name, Env: env, Host: host, Label: label, Workspace: res.WorkspaceID}, true
}

// sessionSecretLabelRule is the one sentence a registration answers for a label it does
// not accept.
const sessionSecretLabelRule = "label is what the secret is for, in at most 120 characters on one line; it is shown wherever the secret is listed, so it is never the value"

// sessionSecretLabel reads a label as it is stored, trimmed, or why raw is not one.
func sessionSecretLabel(raw string) (string, string) {
	label := strings.TrimSpace(raw)
	if utf8.RuneCountInString(label) > sessionSecretLabelMax || !utf8.ValidString(label) || strings.ContainsFunc(label, unicode.IsControl) {
		return "", sessionSecretLabelRule
	}
	return label, ""
}

// sessionSecretAddressRule is the one sentence a registration answers for an address it
// does not accept.
const sessionSecretAddressRule = "host must be the HTTPS address where the secret is used: https://<host> or https://<host>:<port>, with no path, query or user"

// sessionSecretAddress reads the one HTTPS address where a secret is used and returns it
// as it is stored, https://host[:port] in lower case, or why raw is not one. It checks the
// shape only: what the address resolves to is asked of the rule the composition root wires
// (UseSessionSecretAddressCheck) when it is registered, and again by the server each time
// a session starts.
func sessionSecretAddress(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", sessionSecretAddressRule
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " *%\\\r\n\t\x00") {
		return "", sessionSecretAddressRule
	}
	if strings.Contains(host, ":") {
		// An IPv6 literal keeps its brackets.
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" && strings.HasSuffix(u.Host, ":") {
		return "", sessionSecretAddressRule
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", sessionSecretAddressRule
		}
		if n != 443 {
			host += ":" + strconv.Itoa(n)
		}
	}
	return "https://" + host, ""
}

// validSessionSecretName returns why name is not an env/ entry of the store, or "".
func validSessionSecretName(name string) string {
	if name != strings.TrimSpace(name) || !strings.HasPrefix(name, sessionSecretNamePrefix) || len(name) == len(sessionSecretNamePrefix) {
		return "secret must name a session secret of the organization's store (names begin with " + sessionSecretNamePrefix + ")"
	}
	if msg := auth.ValidateSecretName(name); msg != "" {
		return msg
	}
	return ""
}

// validVariableShape reports whether env has the shape of an environment variable name.
func validVariableShape(env string) bool {
	if env == "" || len(env) > 128 {
		return false
	}
	for i, r := range env {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// loadSessionSecrets lists the registered secrets, by name. Two anchors that name the same
// entry cannot be told apart by a launch, so only the first is one.
func loadSessionSecrets(ctx context.Context, sc store.Scope) ([]sessionSecret, error) {
	var out []sessionSecret
	err := store.WalkPages(ctx, sc.Resources().List, model.Query{Filters: []model.Filter{
		{Column: "kind", Op: model.OpEq, Value: sessionSecretFolderKind},
		{Column: "uri", Op: model.OpLike, Value: SessionSecretURIPrefix + "%"},
	}, Limit: 200}, store.UnboundedRows, func(rows []model.Resource) error {
		for _, res := range rows {
			if s, ok := sessionSecretFromResource(res); ok {
				out = append(out, s)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Secret != out[j].Secret {
			return out[i].Secret < out[j].Secret
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return slices.CompactFunc(out, func(a, b sessionSecret) bool { return a.Secret == b.Secret }), nil
}

// loadSessionSecret reads one registered secret by its anchor id; anything else is not found.
func loadSessionSecret(ctx context.Context, sc store.Scope, id model.ID) (sessionSecret, error) {
	res, found, err := findResourceByID(ctx, sc, id.String())
	if err != nil {
		return sessionSecret{}, err
	}
	if s, ok := sessionSecretFromResource(res); found && ok {
		return s, nil
	}
	return sessionSecret{}, store.ErrNotFound
}

func sessionSecretGrantAt(g scopedGrant, anchor model.ID) bool {
	return g.Scope.Tree == scopeFolder && g.Scope.Ref == anchor.String()
}

// refuseSessionSecretScope refuses a grant written through the generic grant route at a
// secret's anchor, in every edition: a secret is granted only through its own route, which
// keeps the edition's rule, the ledger entry and the stop of the sessions started under it.
// Revoking such a grant through the generic route stays open.
func refuseSessionSecretScope(ctx context.Context, sc store.Scope, s scopeSpec) error { //nolint:unused // used by modules/governance/scopedgrant_create.go (//go:build enterprise)
	if s.Tree != scopeFolder {
		return nil
	}
	res, found, err := findResourceByID(ctx, sc, s.Ref)
	if err != nil || !found {
		return err
	}
	if isSessionSecretAnchor(res) {
		return ceilingError("grant a secret that agents use through PUT /v1/m/governance/session-secrets/{id}/grants")
	}
	return nil
}

// sessionSecretHeld reports whether a grant anchored at the secret itself gives it to p. It
// is one question with the role term removed, so no role opens a secret; and its provenance
// must name the anchor, so the owner's implicit grant and a permit anchored at a workspace
// or the tenant open none.
func sessionSecretHeld(ctx context.Context, door SessionSecretDoor, p auth.Principal, tenant model.TenantID, secret sessionSecret) bool {
	if door == nil {
		return false
	}
	node := auth.ResourceAttrs{Kind: "resource", ID: secret.ID.String(), WorkspaceID: secret.Workspace}
	question, ok := auth.TrusteeRead.Question(p, tenant, node)
	if !ok {
		return false
	}
	question.Route = auth.RouteMetadata{RequireScopedGrant: true}
	allowed, why := door(ctx, question)
	if !allowed {
		return false
	}
	return slices.ContainsFunc(why.Because, func(g auth.DecisionGrant) bool { return g.Node.Ref == node.ID })
}

// launchesAsAPerson reports whether p is a person or that person's own token. A grant covers
// the sessions its person starts; a session an agent starts for itself is given nothing.
func launchesAsAPerson(p auth.Principal) bool {
	return !p.UserID.IsZero() && p.AgentIdentity == "" && p.SessionIdentity == ""
}

// SessionSecretsGrantedTo lists the secrets that agents use which a grant gives p in tenant
// now, for a launch of p's (modules/sessions SessionSecretGrants; the composition root wires
// door to the server's authorizer). It names them; it opens no value. The stored grants name
// the candidates and the door decides each: a forbid, the deny overlay or an expired grant
// leaves it out. An edition that does not author a grant's shape gives nothing through it,
// and neither does a secret with no address. An error is the caller's to refuse the launch
// with.
func (m *Module) SessionSecretsGrantedTo(ctx context.Context, tenant model.TenantID, p auth.Principal, door SessionSecretDoor) ([]SessionSecretGrant, error) {
	rules, offered := m.sessionSecretRules()
	if !offered || !launchesAsAPerson(p) {
		return nil, nil
	}
	if m.data == nil {
		return nil, errNoData
	}
	// The organization's registered secrets and their grants are tenant policy that
	// lives in the organization's default workspace, not in a caller's confined
	// department workspace. Read them with engine authority (matching grantedCandidates
	// and requestDoor) so a confined department member or editor receives the secrets
	// granted to their department or account at session launch and resume, while door
	// still evaluates every forbid, deny overlay and expiry for p.
	read := api.EngineAuthority(ctx)
	var candidates []sessionSecret
	if err := m.data.View(read, tenant, func(sc store.Scope) error {
		var err error
		candidates, err = sessionSecretCandidates(read, sc, rules, p, tenant)
		return err
	}); err != nil {
		return nil, err
	}
	out := make([]SessionSecretGrant, 0, len(candidates))
	for _, s := range candidates {
		if sessionSecretHeld(read, door, p, tenant, s) {
			out = append(out, SessionSecretGrant{ID: s.ID.String(), Secret: s.Secret, Env: s.Env, Host: s.Host})
		}
	}
	return out, nil
}

// SessionSecretBelowEdition is a secret that agents use which a stored grant names a person
// for and the running edition does not give them. Edition is the least edition that does.
type SessionSecretBelowEdition struct {
	SessionSecretGrant
	Edition string
}

// SessionSecretsBelowTheirEdition lists the secrets that agents use which p was granted and
// is not given, because every grant that names p is of a shape the running edition does not
// author: one stored while a license was active, or under a higher edition. A launch of p's
// says so instead of leaving the secret out unsaid. It gives nothing, opens no value and
// asks no policy: a secret this edition does give, or withholds for another reason, is not here.
func (m *Module) SessionSecretsBelowTheirEdition(ctx context.Context, tenant model.TenantID, p auth.Principal) ([]SessionSecretBelowEdition, error) {
	rules, offered := m.sessionSecretRules()
	if !launchesAsAPerson(p) {
		return nil, nil
	}
	if m.data == nil {
		return nil, errNoData
	}
	// The organization's policy, read with the engine's authority as SessionSecretsGrantedTo does.
	read := api.EngineAuthority(ctx)
	var secrets []sessionSecret
	var grants []scopedGrant
	if err := m.data.View(read, tenant, func(sc store.Scope) error {
		var err error
		if secrets, err = loadSessionSecrets(read, sc); err != nil || len(secrets) == 0 {
			return err
		}
		grants, err = loadScopedGrants(read, sc)
		return err
	}); err != nil {
		return nil, err
	}
	now := m.clock.Now().Time()
	var out []SessionSecretBelowEdition
	for _, s := range secrets {
		if s.Host == "" {
			continue
		}
		edition, authored := "", false
		for _, g := range grants {
			if !sessionSecretGrantAt(g, s.ID) || !grantAppliesToActor(g, p, tenant) || !grantCurrent(g, now) {
				continue
			}
			if offered && rules.offersSecretSubject(g.SubjectKind) {
				authored = true
				break
			}
			if least, ok := GrantSubjectEdition(g.SubjectKind); ok && (edition == "" || license.EditionCovers(edition, least)) {
				edition = least
			}
		}
		if !authored && edition != "" {
			out = append(out, SessionSecretBelowEdition{
				SessionSecretGrant: SessionSecretGrant{ID: s.ID.String(), Secret: s.Secret, Env: s.Env, Host: s.Host}, Edition: edition,
			})
		}
	}
	return out, nil
}

// sessionSecretCandidates are the registered secrets that have an address and a stored
// grant, of a shape the rules author, whose subject is p or a group of p's.
func sessionSecretCandidates(ctx context.Context, sc store.Scope, rules grantRules, p auth.Principal, tenant model.TenantID) ([]sessionSecret, error) {
	secrets, err := loadSessionSecrets(ctx, sc)
	if err != nil || len(secrets) == 0 {
		return nil, err
	}
	grants, err := loadScopedGrants(ctx, sc)
	if err != nil {
		return nil, err
	}
	var organization model.ID
	var out []sessionSecret
	for _, s := range secrets {
		if s.Host == "" {
			continue
		}
		if s.Workspace.IsZero() {
			if organization.IsZero() {
				def, err := sc.DefaultWorkspace(ctx)
				if err != nil {
					return nil, err
				}
				organization = def.ID
			}
			s.Workspace = organization
		}
		if slices.ContainsFunc(grants, func(g scopedGrant) bool {
			return sessionSecretGrantAt(g, s.ID) && rules.offersSecretSubject(g.SubjectKind) && grantAppliesToActor(g, p, tenant)
		}) {
			out = append(out, s)
		}
	}
	return out, nil
}

// requestDoor is the door of a request: the scoped engine's decision with its provenance,
// then the server's admission seam (mc.Admission) for the deny overlay and the ceilings. A
// context without either refuses.
func (m *Module) requestDoor(mc api.ModuleContext) SessionSecretDoor {
	return func(ctx context.Context, question auth.Request) (bool, auth.DecisionExplanation) {
		if m.grants == nil || mc.Admission == nil {
			return false, auth.DecisionExplanation{}
		}
		// The engine reads the organization's policy with its own authority, as Admits asks
		// it: under a confined caller's request mark its reads would run confined.
		decision, why, err := m.grants.ScopedExplanation(api.EngineAuthority(ctx), question)
		if err != nil || decision.Effect != auth.EffectGrant {
			return false, auth.DecisionExplanation{}
		}
		return mc.Admission(ctx, question), why
	}
}

// administersSessionSecrets reports whether the caller may register and grant: the admin
// permission of these routes, and no confinement to one workspace.
func administersSessionSecrets(ctx context.Context, mc api.ModuleContext) bool {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return false
	}
	// A probe: which of the two lists the caller reads is not a decision about the request,
	// so it leaves no authorization record (a person reading their own secrets is not a
	// refused administrator).
	probe := auth.WithAuthorizationRecording(ctx, nil)
	return mc.Admits(probe, permSessionSecretAdmin, auth.ResourceFor(permSessionSecretAdmin))
}

// refuseConfinedSecretAdmin answers a write by an administrator confined to one workspace.
func refuseConfinedSecretAdmin(w http.ResponseWriter, mc api.ModuleContext) bool {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		writeJSON(w, http.StatusForbidden, errorBody("secrets that agents use belong to the organization; an administrator of one workspace cannot register or grant them"))
		return true
	}
	return false
}

func sessionSecretEditionRefusal(w http.ResponseWriter, edition, capability, title string) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.NewEditionRequired(edition, capability, title)))
}

func toSessionSecretDTO(s sessionSecret, grants []scopedGrant, withGrants bool) sessionSecretDTO {
	dto := sessionSecretDTO{ID: s.ID.String(), Secret: s.Secret, Env: s.Env, Host: s.Host, Label: s.Label, Kind: api.SecretKindAgentsUse}
	if !withGrants {
		return dto
	}
	for _, g := range grants {
		if sessionSecretGrantAt(g, s.ID) {
			dto.Grants = append(dto.Grants, sessionSecretGrantDTO{SubjectKind: g.SubjectKind, SubjectRef: g.SubjectRef, GrantedBy: g.CreatedBy, ExpiresAt: g.ExpiresAt})
		}
	}
	sort.Slice(dto.Grants, func(i, j int) bool {
		a, b := dto.Grants[i], dto.Grants[j]
		return a.SubjectKind+"\x00"+a.SubjectRef < b.SubjectKind+"\x00"+b.SubjectRef
	})
	return dto
}

// handleListSessionSecrets lists what the caller may see: an administrator of these secrets
// every registered one with its grants, anyone else the ones a grant gives them. A secret a
// person was not granted is in no list of theirs.
func (m *Module) handleListSessionSecrets(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	out := listResponse[sessionSecretDTO]{Items: []sessionSecretDTO{}}
	admin := administersSessionSecrets(r.Context(), mc)
	var candidates []sessionSecret
	var err error
	if admin {
		err = mc.Data.View(r.Context(), func(sc store.Scope) error {
			secrets, e := loadSessionSecrets(r.Context(), sc)
			if e != nil {
				return e
			}
			grants, e := loadScopedGrants(r.Context(), sc)
			if e != nil {
				return e
			}
			for _, s := range secrets {
				out.Items = append(out.Items, toSessionSecretDTO(s, grants, true))
			}
			return nil
		})
	} else {
		candidates, err = m.grantedCandidates(r.Context(), mc)
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	door := m.requestDoor(mc)
	for _, s := range candidates {
		if sessionSecretHeld(r.Context(), door, mc.Principal, mc.Tenant, s) {
			out.Items = append(out.Items, toSessionSecretDTO(s, nil, false))
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// grantedCandidates are, for a caller who does not administer the secrets, the registered
// secrets a stored grant names them in (sessionSecretCandidates), each still to be decided by
// the door. They are read with the module's authority, as a launch reads them: the secrets and
// their grants are the organization's, and a person confined to a department reads through a
// Scope that does not hold them. Nothing else is read that way, and nothing read is answered
// but the secrets the door then gives the caller, without anyone's grants.
func (m *Module) grantedCandidates(ctx context.Context, mc api.ModuleContext) ([]sessionSecret, error) {
	rules, offered := m.sessionSecretRules()
	if !offered || !launchesAsAPerson(mc.Principal) {
		return nil, nil
	}
	if m.data == nil {
		return nil, errNoData
	}
	var candidates []sessionSecret
	// The organization's secrets and their grants are policy the answer is decided by, read
	// with the engine's authority (api.EngineAuthority): only the caller's are kept.
	read := api.EngineAuthority(ctx)
	err := m.data.View(read, mc.Tenant, func(sc store.Scope) error {
		var e error
		candidates, e = sessionSecretCandidates(read, sc, rules, mc.Principal, mc.Tenant)
		return e
	})
	return candidates, err
}

// handleGetSessionSecret reads one secret. To a person it was not granted to, its id answers
// 404, the same as an id that does not exist.
func (m *Module) handleGetSessionSecret(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id := model.ID(chi.URLParam(r, "id"))
	if !administersSessionSecrets(r.Context(), mc) {
		// Anyone else reads a secret a grant gives them, without its grants: the candidates
		// are read as the list reads them, and another id answers 404, as an id that does not
		// exist does.
		candidates, err := m.grantedCandidates(r.Context(), mc)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		at := slices.IndexFunc(candidates, func(s sessionSecret) bool { return s.ID == id })
		if at < 0 || !sessionSecretHeld(r.Context(), m.requestDoor(mc), mc.Principal, mc.Tenant, candidates[at]) {
			writeStoreError(w, store.ErrNotFound)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, toSessionSecretDTO(candidates[at], nil, false))
		return
	}
	var secret sessionSecret
	var grants []scopedGrant
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		var e error
		if secret, e = loadSessionSecret(r.Context(), sc, id); e != nil {
			return e
		}
		grants, e = loadScopedGrants(r.Context(), sc)
		return e
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, toSessionSecretDTO(secret, grants, true))
}

// handleRegisterSessionSecret makes an env/ entry something that can be granted: it names
// the variable the secret declares and the one HTTPS address where it is used, or changes
// them. A registration with no address is refused. It stores no value: the value is entered
// in the organization's store. The address is where the server sends that value, so this asks
// for what storing it asks (core/api handlePutSecret): a signed-in person with the step-up of
// the saved policy, never an API token.
func (m *Module) handleRegisterSessionSecret(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in sessionSecretInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if _, offered := m.sessionSecretRules(); !offered {
		sessionSecretEditionRefusal(w, license.EditionEngineer, sessionSecretCapability, sessionSecretTitle)
		return
	}
	if refuseConfinedSecretAdmin(w, mc) {
		return
	}
	if !mc.RequireDispositionStepUp(w, r) {
		return
	}
	name, env := strings.TrimSpace(in.Secret), strings.TrimSpace(in.Env)
	if msg := validSessionSecretName(name); msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody(msg))
		return
	}
	if msg := m.sessionSecretVariableProblem(env); msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody(msg))
		return
	}
	host, msg := sessionSecretAddress(in.Host)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, errorBody(msg))
		return
	}
	if m.sessionSecretAddress != nil {
		// Where the value will go. The rule answers one sentence for every address it
		// refuses, and nothing is added to it here: a name that does not exist and one the
		// server never adds a secret at read the same.
		if refused := m.sessionSecretAddress(r.Context(), host); refused != "" {
			writeJSON(w, http.StatusBadRequest, errorBody("host cannot be "+host+": "+refused))
			return
		}
	}
	var label *string
	if in.Label != nil {
		given, msg := sessionSecretLabel(*in.Label)
		if msg != "" {
			writeJSON(w, http.StatusBadRequest, errorBody(msg))
			return
		}
		label = &given
	}
	if m.sessionSecretStored != nil {
		stored, err := m.sessionSecretStored(r.Context(), mc.Tenant, name)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if !stored {
			writeJSON(w, http.StatusConflict, errorBody(name+" has no value in the organization's store yet. Enter it first, then register it"))
			return
		}
	}
	var secret sessionSecret
	var grants []scopedGrant
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		ctx := r.Context()
		// One writer at a time for the tenant's grants and their anchors: a second
		// registration of the same name waits and finds the first.
		if e := lockPolicyAuthorizationEpoch(ctx, sc); e != nil {
			return e
		}
		rows, _, e := sc.Resources().List(ctx, model.Query{Filters: []model.Filter{
			eq("kind", sessionSecretFolderKind), eq("uri", SessionSecretURIPrefix+name),
		}, Limit: 1})
		if e != nil {
			return e
		}
		var res model.Resource
		if len(rows) == 0 {
			metadata := map[string]any{sessionSecretEnvKey: env, sessionSecretHostKey: host}
			if label != nil && *label != "" {
				metadata[sessionSecretLabelKey] = *label
			}
			res, e = sc.Resources().Create(ctx, model.Resource{
				Name: name, Kind: sessionSecretFolderKind, URI: SessionSecretURIPrefix + name, Metadata: metadata,
			})
		} else {
			res = rows[0]
			// A registration that names no label keeps the stored one.
			kept, _ := res.Metadata[sessionSecretLabelKey].(string)
			if label == nil {
				label = &kept
			}
			if res.Metadata[sessionSecretEnvKey] != env || res.Metadata[sessionSecretHostKey] != host || kept != *label {
				if res.Metadata == nil {
					res.Metadata = map[string]any{}
				}
				res.Metadata[sessionSecretEnvKey], res.Metadata[sessionSecretHostKey] = env, host
				if *label == "" {
					delete(res.Metadata, sessionSecretLabelKey)
				} else {
					res.Metadata[sessionSecretLabelKey] = *label
				}
				res, e = sc.Resources().Update(ctx, res)
			}
		}
		if e != nil {
			return e
		}
		secret = sessionSecret{ID: res.ID, Secret: name, Env: env, Host: host}
		if label != nil {
			secret.Label = *label
		}
		if grants, e = loadScopedGrants(ctx, sc); e != nil {
			return e
		}
		return auditEvent(ctx, sc, mc, sessionSecretRegisterAction, "resource", res.ID, map[string]any{"secret": name, "env": env, "host": host})
	})
	if err != nil {
		writeRBACError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toSessionSecretDTO(secret, grants, true))
}

// sessionSecretVariableProblem returns why env is not a variable a secret may set, or "".
func (m *Module) sessionSecretVariableProblem(env string) string {
	if !validVariableShape(env) {
		return "env must be the name of an environment variable (letters, digits and _, not starting with a digit)"
	}
	if m.sessionSecretVariable != nil {
		return m.sessionSecretVariable(env)
	}
	return ""
}

// handleGrantSessionSecret grants the secret to a person, or from Olivares AI Business to a group or a
// department. A secret with no address cannot be granted. The grant is a scoped grant of
// viewer at the secret's anchor, written and projected as every scoped grant is; it is
// stored and listed, and it hands no value to anybody. Granting again what is granted
// changes nothing.
// A person, a group or a department that is not of this organization answers not found,
// as the groups route answers a person who is not a member, and nothing is stored.
// Whoever is granted the secret has it used in their sessions, so this asks for the step-up a
// registration asks. Taking a grant or a registration away gives nobody anything: it asks for
// the permission only, as removing any other scoped grant does.
func (m *Module) handleGrantSessionSecret(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in sessionSecretSubjectInput
	if !decodeJSON(w, r, &in) {
		return
	}
	rules, offered := m.sessionSecretRules()
	if !offered {
		sessionSecretEditionRefusal(w, license.EditionEngineer, sessionSecretCapability, sessionSecretTitle)
		return
	}
	kind, ref := strings.TrimSpace(in.SubjectKind), strings.TrimSpace(in.SubjectRef)
	if (kind != subjectUser && kind != subjectGroup && kind != subjectDepartment) || ref == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("subject_kind is user, group or department, and subject_ref is the id of that person, group or department"))
		return
	}
	if !rules.offersSecretSubject(kind) {
		sessionSecretEditionRefusal(w, license.EditionBusiness, sessionSecretGroupCapability, sessionSecretGroupTitle)
		return
	}
	if refuseConfinedSecretAdmin(w, mc) {
		return
	}
	if !mc.RequireDispositionStepUp(w, r) {
		return
	}
	id := model.ID(chi.URLParam(r, "id"))
	subject, err := model.ParseID(ref)
	if err != nil {
		writeStoreError(w, store.ErrNotFound)
		return
	}
	var subjects []model.ID
	switch kind {
	case subjectUser:
		if !personOfTheOrganization(r.Context(), w, mc, subject) {
			return
		}
		subjects = []model.ID{subject}
	case subjectDepartment:
		// A department is named by its own id, whether or not a group is filed in it: the
		// grant reaches the people in it and in the departments below it.
		department, ok := m.departmentOfTheOrganization(r.Context(), w, mc, ref)
		if !ok {
			return
		}
		ref = department
	default:
		if !m.groupOfTheOrganization(r.Context(), w, mc, subject) {
			return
		}
	}
	var secret sessionSecret
	var grants []scopedGrant
	reload := false
	var fresh FreshnessRecord
	mutate := func(fn func(store.Scope) error) error { return mc.Data.Mutate(r.Context(), fn) }
	werr := auth.FencedWrite(r.Context(), mc.Standing, mc.Tenant, subjects, auth.FenceAuthorization, mutate, func(sc store.Scope, fenced bool) error {
		ctx := r.Context()
		reload = false
		if e := lockOrCheckPolicyAuthorizationEpoch(ctx, sc, fenced); e != nil {
			return e
		}
		var e error
		if secret, e = loadSessionSecret(ctx, sc, id); e != nil {
			return e
		}
		// The server adds a granted secret at its address and nowhere else, so a secret
		// that names none has nowhere to be used.
		if secret.Host == "" {
			return conflictError(secret.Secret + " has no address, so it cannot be granted. Register it again with the HTTPS address where it is used")
		}
		state, e := loadManagedProjectionState(ctx, sc)
		if e != nil {
			return e
		}
		g := scopedGrant{
			SubjectKind: kind, SubjectRef: ref, Role: auth.RoleViewer,
			Scope: scopeSpec{Tree: scopeFolder, Ref: secret.ID.String()}, Note: sessionSecretNote,
		}
		if slices.ContainsFunc(state.grants, func(have scopedGrant) bool { return sameScopedGrantIdentity(have, g) }) {
			grants = state.grants
			return nil
		}
		// One person never holds two secrets under one variable through grants of their own:
		// the two could not both stand under that name in that person's sessions.
		secrets, e := loadSessionSecrets(ctx, sc)
		if e != nil {
			return e
		}
		for _, other := range secrets {
			if other.ID != secret.ID && other.Env == secret.Env && slices.ContainsFunc(state.grants, func(have scopedGrant) bool {
				return sessionSecretGrantAt(have, other.ID) && have.SubjectKind == kind && have.SubjectRef == ref
			}) {
				return conflictError(other.Secret + " is already granted to that subject and sets the same variable, " + secret.Env + "; remove that grant first")
			}
		}
		// The organization's grant-expiry rule binds this grant as it binds every other.
		g.ExpiresAt, e = auth.ResolveGrantExpiryForTenant(ctx, sc, "", m.clock.Now().Time())
		var refused *auth.GrantExpiryRequestError
		if errors.As(e, &refused) {
			return validationError(e.Error())
		}
		if e != nil {
			return e
		}
		if len(effectivePermsOfGrant(g, state.roles, state.groups)) == 0 {
			return validationError("grant confers no permissions")
		}
		if e := canDelegateAt(ctx, sc, mc.Principal, mc.Tenant, g, state.grants, state.roles, state.groups, m.clock.Now().Time()); e != nil {
			return e
		}
		prospective := state
		prospective.grants = append(append([]scopedGrant(nil), state.grants...), g)
		plan, e := planManagedProjection(ctx, sc, prospective)
		if e != nil {
			return e
		}
		if plan.changed {
			if e := advancePolicyAuthorizationEpoch(ctx, sc); e != nil {
				return e
			}
		}
		repo, e := sc.Ext(scopedGrantKind)
		if e != nil {
			return e
		}
		// No current grant is this one (checked above), so a stored one with its identity has
		// expired: it leaves, or the store's unique grant tuple would refuse the new one.
		all, e := loadAllScopedGrants(ctx, sc)
		if e != nil {
			return e
		}
		for _, old := range all {
			if sameScopedGrantIdentity(old, g) {
				if e := repo.Delete(ctx, old.ID); e != nil {
					return e
				}
			}
		}
		g.CreatedBy = mc.Principal.Actor()
		rec, e := repo.Create(ctx, grantRecord(g, g.CreatedBy))
		if e != nil {
			return e
		}
		if e := appendManagedProjection(ctx, sc, plan, mc.Principal.Actor()); e != nil {
			return e
		}
		if e := persistManagedProjectionFreshness(ctx, sc, plan); e != nil {
			return e
		}
		reload, fresh, grants = plan.changed, plan.freshness, prospective.grants
		return auditEvent(ctx, sc, mc, sessionSecretGrantAction, scopedGrantKind, model.ID(rec.String(model.ColID)), map[string]any{
			"secret": secret.Secret, "secret_id": secret.ID.String(), "subject_kind": kind, "subject_ref": ref, "expires_at": g.ExpiresAt,
		})
	})
	if writeFenceRefusal(w, werr) {
		return
	}
	if werr != nil {
		writeRBACError(w, werr)
		return
	}
	if reload {
		m.reloadTenantGrantsLogged(r.Context(), mc.Tenant, fresh)
	}
	writeJSON(w, http.StatusOK, toSessionSecretDTO(secret, grants, true))
}

// personOfTheOrganization reports whether uid names a person of this organization, and
// writes the refusal when it does not. An account with no membership here, or no account
// at all, answers what the groups route answers a person who is not a member: not found.
// An account being removed, erased or already removed is left to the fenced write, which
// answers each by name.
func personOfTheOrganization(ctx context.Context, w http.ResponseWriter, mc api.ModuleContext, uid model.ID) bool {
	if mc.Standing == nil {
		return true // the fenced write refuses a write it cannot read standing for
	}
	standing, err := mc.Standing.Standing(ctx, mc.Tenant, []model.ID{uid})
	if err != nil {
		writeRBACError(w, err)
		return false
	}
	if s := standing[uid]; !s.Member && s.Refusal() == nil && s.Retirement != model.RetirementRetired {
		writeStoreError(w, store.ErrNotFound)
		return false
	}
	return true
}

// groupOfTheOrganization reports whether group names a directory group of this
// organization, and writes the refusal when it does not: a group of another organization,
// or no group at all, answers not found, as a person who is not a member does.
func (m *Module) groupOfTheOrganization(ctx context.Context, w http.ResponseWriter, mc api.ModuleContext, group model.ID) bool {
	if m.sessionSecretGroup == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("this server cannot look up directory groups, so a secret cannot be granted to a group or a department"))
		return false
	}
	found, err := m.sessionSecretGroup(ctx, mc.Tenant, group)
	if err != nil {
		writeStoreError(w, err)
		return false
	}
	if !found {
		writeStoreError(w, store.ErrNotFound)
		return false
	}
	return true
}

// handleRevokeSessionSecret removes one subject's grant, in every edition. The sessions that
// were started under it and are no longer covered are stopped once the change is the
// engine's.
func (m *Module) handleRevokeSessionSecret(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var in sessionSecretSubjectInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if refuseConfinedSecretAdmin(w, mc) {
		return
	}
	kind, ref := strings.TrimSpace(in.SubjectKind), strings.TrimSpace(in.SubjectRef)
	m.removeSessionSecretGrants(w, r, mc, model.ID(chi.URLParam(r, "id")), false, func(g scopedGrant) bool {
		return g.SubjectKind == kind && g.SubjectRef == ref
	})
}

// handleUnregisterSessionSecret removes the registration and every grant at it, in every
// edition. The sealed value stays where it is until it is removed from the store.
func (m *Module) handleUnregisterSessionSecret(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if refuseConfinedSecretAdmin(w, mc) {
		return
	}
	m.removeSessionSecretGrants(w, r, mc, model.ID(chi.URLParam(r, "id")), true, func(scopedGrant) bool { return true })
}

// removeSessionSecretGrants removes the grants at the anchor id that match, and with
// unregister the anchor too, in one transaction projected like every scoped grant. A revoke
// that matches no grant is not found.
func (m *Module) removeSessionSecretGrants(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, id model.ID, unregister bool, match func(scopedGrant) bool) {
	reload := false
	var fresh FreshnessRecord
	var name string
	err := mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		ctx := r.Context()
		if e := lockPolicyAuthorizationEpoch(ctx, sc); e != nil {
			return e
		}
		res, found, e := findResourceByID(ctx, sc, id.String())
		if e != nil {
			return e
		}
		if !found || !isSessionSecretAnchor(res) {
			return store.ErrNotFound
		}
		name = strings.TrimPrefix(res.URI, SessionSecretURIPrefix)
		state, e := loadManagedProjectionState(ctx, sc)
		if e != nil {
			return e
		}
		// Every stored grant at the anchor is removed, an expired one too.
		all, e := loadAllScopedGrants(ctx, sc)
		if e != nil {
			return e
		}
		var removed []scopedGrant
		for _, g := range all {
			if sessionSecretGrantAt(g, id) && match(g) {
				removed = append(removed, g)
			}
		}
		if !unregister && len(removed) == 0 {
			return store.ErrNotFound
		}
		prospective := state
		prospective.grants = slices.DeleteFunc(slices.Clone(state.grants), func(g scopedGrant) bool {
			return sessionSecretGrantAt(g, id) && match(g)
		})
		plan, e := planManagedProjection(ctx, sc, prospective)
		if e != nil {
			return e
		}
		if plan.changed {
			if e := advancePolicyAuthorizationEpoch(ctx, sc); e != nil {
				return e
			}
		}
		repo, e := sc.Ext(scopedGrantKind)
		if e != nil {
			return e
		}
		for _, g := range removed {
			if e := repo.Delete(ctx, g.ID); e != nil {
				return e
			}
			if e := auditEvent(ctx, sc, mc, sessionSecretRevokeAction, scopedGrantKind, g.ID, map[string]any{
				"secret": name, "secret_id": id.String(), "subject_kind": g.SubjectKind, "subject_ref": g.SubjectRef,
			}); e != nil {
				return e
			}
		}
		if unregister {
			if e := sc.Resources().Delete(ctx, id); e != nil {
				return e
			}
			if e := auditEvent(ctx, sc, mc, sessionSecretUnregisterAction, "resource", id, map[string]any{"secret": name}); e != nil {
				return e
			}
		}
		if e := appendManagedProjection(ctx, sc, plan, mc.Principal.Actor()); e != nil {
			return e
		}
		if e := persistManagedProjectionFreshness(ctx, sc, plan); e != nil {
			return e
		}
		reload, fresh = plan.changed, plan.freshness
		return nil
	})
	if err != nil {
		writeRBACError(w, err)
		return
	}
	if reload {
		m.reloadTenantGrantsLogged(r.Context(), mc.Tenant, fresh)
	}
	m.afterSessionSecretRevoked(r.Context(), mc.Tenant, name)
	w.WriteHeader(http.StatusNoContent)
}

// afterSessionSecretRevoked tells the sessions module that grants on a secret were removed.
// It runs after the commit and the engine's reload, on a context the request's end does not
// cancel: the stop it starts must not depend on the administrator's connection.
func (m *Module) afterSessionSecretRevoked(ctx context.Context, tenant model.TenantID, secret string) {
	if m.sessionSecretRevoked == nil || secret == "" {
		return
	}
	m.sessionSecretRevoked(context.WithoutCancel(ctx), tenant, secret)
}

// revokedSessionSecret names the secret whose anchor a grant removed through the generic
// grant route was at, or "" when it was at no secret.
func revokedSessionSecret(ctx context.Context, sc store.Scope, g scopedGrant) (string, error) {
	if g.Scope.Tree != scopeFolder {
		return "", nil
	}
	res, found, err := findResourceByID(ctx, sc, g.Scope.Ref)
	if err != nil || !found || !isSessionSecretAnchor(res) {
		return "", err
	}
	return strings.TrimPrefix(res.URI, SessionSecretURIPrefix), nil
}
