// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// PermOwnVendorKey authorizes a person (including built-in role member inside or
// outside a department) to add, replace, test, and remove their own personal API
// key for a server-known vendor. Custom or local endpoints remain strictly gated
// on sessions:provider:write.
const (
	PermOwnVendorKey auth.Permission = "sessions:own-vendor-key:write"
	permOwnVendorKey auth.Permission = PermOwnVendorKey

	// SettingAllowPersonalVendorKeys is the single canonical workspace and governance
	// policy setting key controlling whether personal vendor API keys are permitted.
	SettingAllowPersonalVendorKeys = "allow_personal_vendor_keys"
	settingPersonalVendorKeysRule  = "personal_vendor_keys_rule"
)

func ownVendorKeyPermissions() []auth.Permission {
	return []auth.Permission{permOwnVendorKey}
}

// KnownVendorChoice describes one server-known vendor a member may register a
// personal API key for without dialing a user-supplied custom endpoint.
type KnownVendorChoice struct {
	Ref         string `json:"ref"`
	Title       string `json:"title"`
	Kind        string `json:"kind"`
	Preset      string `json:"preset,omitempty"`
	Monogram    string `json:"monogram"`
	Color       string `json:"color"`
	DocsURL     string `json:"docs_url,omitempty"`
	KeyURL      string `json:"key_url,omitempty"`
	FirstParty  bool   `json:"first_party,omitempty"`
	Description string `json:"description,omitempty"`
}

// OwnVendorKeyPolicyDTO reports whether personal vendor keys are permitted for
// the caller and names the blocking rule when an organization or department policy
// forbids them.
type OwnVendorKeyPolicyDTO struct {
	Allowed bool   `json:"allowed"`
	Rule    string `json:"rule,omitempty"`
}

// KnownVendorCatalogDTO is the response of GET /v1/m/sessions/providers/mine/vendors.
type KnownVendorCatalogDTO struct {
	Items                  api.JSONArray[KnownVendorChoice] `json:"items"`
	CustomEndpointsAllowed bool                             `json:"custom_endpoints_allowed"`
	Policy                 OwnVendorKeyPolicyDTO            `json:"policy"`
}

type createOwnVendorKeyRequest struct {
	Kind         string  `json:"kind,omitempty"`
	Preset       string  `json:"preset,omitempty"`
	Service      string  `json:"service,omitempty"`
	DisplayName  string  `json:"display_name,omitempty"`
	BaseURL      string  `json:"base_url,omitempty"`
	APIKey       string  `json:"api_key"`
	DefaultModel *string `json:"default_model,omitempty"`
}

type patchOwnVendorKeyRequest struct {
	DisplayName  *string `json:"display_name,omitempty"`
	BaseURL      *string `json:"base_url,omitempty"`
	APIKey       *string `json:"api_key,omitempty"`
	DefaultModel *string `json:"default_model,omitempty"`
	State        *string `json:"state,omitempty"`
}

func (b patchOwnVendorKeyRequest) fields() []string {
	var out []string
	for name, set := range map[string]bool{
		"display_name":  b.DisplayName != nil,
		"base_url":      b.BaseURL != nil,
		"api_key":       b.APIKey != nil,
		"default_model": b.DefaultModel != nil,
		"state":         b.State != nil,
	} {
		if set {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// KnownVendors returns the closed list of server-known cloud vendors available
// for personal API keys (first-party vendors plus non-local catalog presets).
func KnownVendors() []KnownVendorChoice {
	out := []KnownVendorChoice{
		{
			Ref:        ProviderKindAnthropic,
			Title:      "Anthropic",
			Kind:       ProviderKindAnthropic,
			Monogram:   "A",
			Color:      "#D97757",
			DocsURL:    "https://docs.anthropic.com/",
			KeyURL:     "https://console.anthropic.com/settings/keys",
			FirstParty: true,
		},
		{
			Ref:        ProviderKindOpenAI,
			Title:      "OpenAI",
			Kind:       ProviderKindOpenAI,
			Monogram:   "OA",
			Color:      "#10A37F",
			DocsURL:    "https://platform.openai.com/docs",
			KeyURL:     "https://platform.openai.com/api-keys",
			FirstParty: true,
		},
		{
			Ref:        ProviderKindXAI,
			Title:      "xAI",
			Kind:       ProviderKindXAI,
			Monogram:   "X",
			Color:      "#6B7280",
			DocsURL:    "https://docs.x.ai/",
			KeyURL:     "https://console.x.ai/",
			FirstParty: true,
		},
		{
			Ref:        ProviderKindGemini,
			Title:      "Google Gemini",
			Kind:       ProviderKindGemini,
			Monogram:   "G",
			Color:      "#4285F4",
			DocsURL:    "https://ai.google.dev/gemini-api/docs",
			KeyURL:     "https://aistudio.google.com/apikey",
			FirstParty: true,
		},
	}
	for _, p := range modelprovider.Presets() {
		if p.Local {
			continue
		}
		out = append(out, KnownVendorChoice{
			Ref:      p.Ref,
			Title:    p.Title,
			Kind:     p.Kind,
			Preset:   p.Ref,
			Monogram: p.Monogram,
			Color:    p.Color,
			DocsURL:  p.DocsURL,
			KeyURL:   p.KeyURL,
		})
	}
	return out
}

const customEndpointPermissionSentence = "custom or local model endpoints require sessions:provider:write; ask an organization administrator to assign a custom role with sessions:provider:write or the editor role"

func errCustomEndpointForbidden() error {
	return &codedRunErr{&runErr{http.StatusForbidden, customEndpointPermissionSentence}, "custom_endpoint_forbidden"}
}

func errPersonalKeyPolicyUnavailable() error {
	return &codedRunErr{&runErr{http.StatusServiceUnavailable, "personal vendor key policy could not be evaluated; try again"}, "policy_unavailable"}
}

func errPersonalKeyPolicyRefusal(rule string) error {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		rule = "organization." + SettingAllowPersonalVendorKeys
	}
	return &detailedRunErr{
		codedRunErr: &codedRunErr{
			&runErr{http.StatusForbidden, fmt.Sprintf("personal vendor API keys are forbidden by organization rule %q", rule)},
			"personal_vendor_keys_forbidden",
		},
		fields: map[string]string{"rule": rule},
	}
}

// ownVendorKeyRoutes mounts the 7 personal vendor API key routes under /v1/m/sessions
// on PermOwnVendorKey (sessions:own-vendor-key:write), with PrincipalWorkspace collection
// scope so a member placed in a department is authorized inside their confining department
// identically to an unconfined member.
func (m *Module) ownVendorKeyRoutes(reg api.RouteRegistrar) {
	scopedReg := reg
	if scoped, capable := reg.(api.CollectionScopeRouteRegistrar); capable {
		scopedReg = scoped.WithCollectionScope(api.CollectionScopeRef{PrincipalWorkspace: true})
	}
	scopedReg.Handle("GET", "/providers/mine/vendors", permOwnVendorKey, m.handleListOwnKnownVendors)
	scopedReg.Handle("GET", "/providers/mine", permOwnVendorKey, m.handleListOwnVendorKeys)
	scopedReg.Handle("POST", "/providers/mine", permOwnVendorKey, m.handleCreateOwnVendorKey)
	scopedReg.Handle("GET", "/providers/mine/{ref}", permOwnVendorKey, m.handleGetOwnVendorKey)
	scopedReg.Handle("PATCH", "/providers/mine/{ref}", permOwnVendorKey, m.handlePatchOwnVendorKey)
	scopedReg.Handle("POST", "/providers/mine/{ref}/test", permOwnVendorKey, m.handleTestOwnVendorKey)
	scopedReg.Handle("DELETE", "/providers/mine/{ref}", permOwnVendorKey, m.handleRevokeOwnVendorKey)
}

func requireOwnPersonID(p auth.Principal) (string, error) {
	owner := auth.PersonRefOf(p).User
	if owner == "" || p.UserID.IsZero() {
		return "", forbiddenErr("only a signed-in person can manage personal vendor API keys")
	}
	return owner, nil
}

func (m *Module) mayWriteCustomProviderEndpoints(ctx context.Context, mc api.ModuleContext) bool {
	probeCtx := auth.WithAuthorizationRecording(ctx, nil)
	return mc.Admits(probeCtx, permProviderWrite, mc.Resource)
}

func (m *Module) principalMayWriteCustomProvider(ctx context.Context, tenant model.TenantID, principal auth.Principal) bool {
	if m == nil || m.WorkAuthorizer == nil {
		return false
	}
	req := auth.Request{
		Principal:  principal,
		Permission: permProviderWrite,
		Tenant:     tenant,
		Resource:   auth.ResourceFor(permProviderWrite),
	}.WithinConfinement()
	return m.WorkAuthorizer.Authorize(auth.WithAuthorizationRecording(ctx, nil), req).Allow
}

// requiresCustomProviderPermission reports whether an operation on a personal record
// using a custom or local endpoint must be refused because the acting or owning
// principal lacks sessions:provider:write (R10).
func (m *Module) requiresCustomProviderPermission(ctx context.Context, tenant model.TenantID, actor auth.Principal, ownerPerson string) bool {
	if m == nil || m.WorkAuthorizer == nil {
		return false
	}
	p := actor
	if p.UserID.IsZero() && p.Kind == "" && ownerPerson != "" && m.LauncherStanding != nil {
		resolved, found, err := m.LauncherStanding.PrincipalForUser(api.EngineAuthority(ctx), ownerPerson, auth.AAL3)
		if err != nil {
			// Refused either way; a caller who went away during the read was not refused.
			auth.DecisionNotMade(ctx)
			return true
		}
		if !found {
			return true
		}
		p = resolved
	}
	if p.UserID.IsZero() && p.Kind == "" {
		return false
	}
	return !m.principalMayWriteCustomProvider(ctx, tenant, p)
}

func isCustomOrLocalTarget(kind, service, baseURL string) bool {
	kind = strings.ToLower(strings.TrimSpace(kind))
	service = strings.TrimSpace(service)
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if kind == ProviderKindOllama {
		return true
	}
	if service != "" {
		row, ok := modelprovider.LookupPreset(service)
		if !ok || row.Local {
			return true
		}
		presetBase := strings.TrimRight(strings.TrimSpace(row.BaseURL), "/")
		return base != "" && base != presetBase
	}
	switch kind {
	case ProviderKindAnthropic, ProviderKindOpenAI, ProviderKindXAI, ProviderKindGemini:
		vendorBase := strings.TrimRight(strings.TrimSpace(ProviderVendorEndpoint(kind)), "/")
		return base != "" && base != vendorBase
	default:
		return true
	}
}

func isCustomOrLocalProviderRecord(rec ProviderRecord) bool {
	return isCustomOrLocalTarget(rec.Kind, rec.Service, rec.BaseURL)
}

// enforceOwnVendorKeyPolicy enforces explicit personal-key bans for service-layer
// personal provider writes, probes, and session launches (B3). Unlike /providers/mine*,
// callers already admitted on /providers* via sessions:provider:write do not need
// sessions:own-vendor-key:write; only an explicit ban refuses them (N5).
func (m *Module) enforceOwnVendorKeyPolicy(ctx context.Context, tenant model.TenantID, actor auth.Principal, ownerPerson string) error {
	allowed, rule, err := m.checkOwnVendorKeyPolicyFor(ctx, tenant, actor, ownerPerson, nil, auth.ResourceFor(permOwnVendorKey), false)
	if err != nil {
		return err
	}
	if !allowed {
		return errPersonalKeyPolicyRefusal(rule)
	}
	return nil
}

// checkOwnVendorKeyPolicy inspects organization (default workspace) and department
// lineage settings plus principal-scoped Cedar/ABAC/RBAC authorization on
// PermOwnVendorKey for /v1/m/sessions/providers/mine* routes. Any store read error
// or evaluator failure fails closed with 503 policy_unavailable.
func (m *Module) checkOwnVendorKeyPolicy(ctx context.Context, mc api.ModuleContext) (bool, string, error) {
	return m.checkOwnVendorKeyPolicyFor(ctx, mc.Tenant, mc.Principal, auth.PersonRefOf(mc.Principal).User, mc.Admission, mc.Resource, true)
}

func (m *Module) checkOwnVendorKeyPolicyFor(
	ctx context.Context,
	tenant model.TenantID,
	principal auth.Principal,
	ownerPerson string,
	admission func(context.Context, auth.Request) bool,
	res auth.ResourceAttrs,
	requirePermission bool,
) (bool, string, error) {
	if m == nil || m.Data == nil {
		return false, "", errPersonalKeyPolicyUnavailable()
	}
	authCtx := api.EngineAuthority(ctx)
	if principal.UserID.IsZero() && principal.Kind == "" && ownerPerson != "" && m.LauncherStanding != nil {
		resolved, found, err := m.LauncherStanding.PrincipalForUser(authCtx, ownerPerson, auth.AAL3)
		if err != nil {
			// Closed either way; when the caller went away during the read, the 503 is not an outage to report.
			auth.DecisionNotMade(authCtx)
			return false, "", errPersonalKeyPolicyUnavailable()
		}
		if !found {
			return false, "owner_standing_unknown", nil
		}
		principal = resolved
	}

	var blockedRule string
	err := m.Data.View(authCtx, tenant, func(sc store.Scope) error {
		// 1. Organization-wide rule lives ONLY on the tenant's default workspace
		// (slug == "default"), never on unrelated top-level departments (N2).
		wsList, _, werr := sc.Workspaces().List(authCtx, model.Query{
			Filters: []model.Filter{{Column: "slug", Op: model.OpEq, Value: model.DefaultWorkspaceSlug}},
			Limit:   2,
		})
		if werr != nil {
			return errPersonalKeyPolicyUnavailable()
		}
		for _, ws := range wsList {
			if ws.Slug != model.DefaultWorkspaceSlug {
				continue
			}
			rule, forbidden, serr := workspaceSettingsForbidPersonalKeys(ws, false)
			if serr != nil {
				return serr
			}
			if forbidden && blockedRule == "" {
				blockedRule = rule
			}
		}

		// 2. Caller's confining department and every ancestor department (fail-closed
		// on any store error; monotonic so a child department setting true never lifts
		// a ban inherited from a parent department or the default workspace).
		if deptID, confined := principal.ConfinedWorkspaceIn(tenant); confined && !deptID.IsZero() {
			seen := map[model.ID]bool{}
			cur := deptID
			for !cur.IsZero() && !seen[cur] {
				seen[cur] = true
				ws, werr := sc.Workspaces().Get(authCtx, cur)
				if werr != nil {
					return errPersonalKeyPolicyUnavailable()
				}
				rule, forbidden, serr := workspaceSettingsForbidPersonalKeys(ws, ws.Slug != model.DefaultWorkspaceSlug)
				if serr != nil {
					return serr
				}
				if forbidden && blockedRule == "" {
					blockedRule = rule
				}
				cur = ws.ParentID
			}
		}
		return nil
	})
	if err != nil {
		auth.DecisionNotMade(authCtx) // as for the read of the person above
		var coded *codedRunErr
		if errors.As(err, &coded) {
			return false, "", err
		}
		return false, "", errPersonalKeyPolicyUnavailable()
	}
	if blockedRule != "" {
		return false, blockedRule, nil
	}

	// 3. Evaluate real principal-scoped Cedar/ABAC/RBAC authorization on PermOwnVendorKey.
	// When requirePermission is false (/providers* and launch paths), a plain RBAC miss
	// (ReasonRBACNotPermitted) is not a ban so custom roles holding sessions:provider:write
	// keep their personal keys; only an explicit scoped forbid or deny-overlay rule refuses (N5).
	if principal.UserID.IsZero() && principal.Kind == "" {
		return true, "", nil
	}
	role, _ := principal.RoleIn(tenant)
	res.Kind = auth.ResourceFor(permOwnVendorKey).Kind
	req := auth.Request{
		Principal:  principal,
		Permission: permOwnVendorKey,
		Tenant:     tenant,
		Resource:   res,
	}.WithinConfinement()
	evalCtx := auth.WithAuthorizationRecording(ctx, nil)

	fallbackDenyRule := func(reason string) string {
		cleaned := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(reason, "policy: "), "scoped: "))
		if cleaned != "" && cleaned != auth.ReasonRBACNotPermitted {
			return cleaned
		}
		if role != "" {
			return "role:" + role + " (" + string(permOwnVendorKey) + ")"
		}
		return string(permOwnVendorKey)
	}
	isEvalError := func(dec auth.Decision) bool {
		return dec.Undecided() ||
			strings.Contains(dec.Reason, "evaluation error") ||
			strings.Contains(dec.Reason, "unavailable")
	}

	if m.WorkAuthorizer != nil {
		var dec auth.Decision
		var why auth.DecisionExplanation
		if explainer, ok := m.WorkAuthorizer.(interface {
			AuthorizeExplanation(context.Context, auth.Request) (auth.Decision, auth.DecisionExplanation)
		}); ok {
			dec, why = explainer.AuthorizeExplanation(evalCtx, req)
		} else {
			dec = m.WorkAuthorizer.Authorize(evalCtx, req)
		}
		if !dec.Allow {
			if isEvalError(dec) {
				return false, "", errPersonalKeyPolicyUnavailable()
			}
			if !requirePermission && dec.Reason == auth.ReasonRBACNotPermitted {
				// Authorize short-circuited on the RBAC miss before running the
				// deny-overlay (ABAC / Cedar PDP / OPA). Ask OverlayRefusal so an
				// explicit ban still closes the door, matching core/api/member_routes.go.
				if overlay, ok := m.WorkAuthorizer.(overlayRefuser); ok {
					if odec, refused := overlay.OverlayRefusal(evalCtx, req); refused {
						if isEvalError(odec) {
							return false, "", errPersonalKeyPolicyUnavailable()
						}
						return false, fallbackDenyRule(odec.Reason), nil
					}
				}
				return true, "", nil
			}
			if len(why.RemovedBy) > 0 && strings.TrimSpace(why.RemovedBy[0].ID) != "" {
				return false, strings.TrimSpace(why.RemovedBy[0].ID), nil
			}
			return false, fallbackDenyRule(dec.Reason), nil
		}
	}
	if requirePermission && admission != nil && !admission(evalCtx, req) {
		return false, fallbackDenyRule(""), nil
	}
	if !requirePermission || m.WorkAuthorizer == nil {
		return true, "", nil
	}

	// 4. Up to 1.0.6 a person's own key was sessions:provider:write, and an administrator forbade it with a
	// rule on that permission. The rule still forbids adding, changing and testing one here. A role that does
	// not hold the permission is no rule, and a key somebody has already starts their sessions as before.
	before := auth.Request{
		Principal:  principal,
		Permission: permProviderWrite,
		Tenant:     tenant,
		Resource:   auth.ResourceFor(permProviderWrite),
	}.WithinConfinement()
	dec, refused := m.WorkAuthorizer.Authorize(evalCtx, before), true
	if dec.Allow {
		return true, "", nil
	}
	if dec.Reason == auth.ReasonRBACNotPermitted {
		if overlay, ok := m.WorkAuthorizer.(overlayRefuser); ok {
			dec, refused = overlay.OverlayRefusal(evalCtx, before)
		} else {
			refused = false
		}
	}
	switch {
	case !refused:
		return true, "", nil
	case isEvalError(dec):
		return false, "", errPersonalKeyPolicyUnavailable()
	default:
		return false, fallbackDenyRule(dec.Reason), nil
	}
}

func workspaceSettingsForbidPersonalKeys(ws model.Workspace, isDepartment bool) (string, bool, error) {
	if len(ws.Settings) == 0 {
		return "", false, nil
	}
	raw, exists := ws.Settings[SettingAllowPersonalVendorKeys]
	if !exists || raw == nil {
		return "", false, nil
	}
	allowed, ok := raw.(bool)
	if !ok {
		return "", false, errPersonalKeyPolicyUnavailable()
	}
	if allowed {
		return "", false, nil
	}
	if explicitRule, ok := ws.Settings[settingPersonalVendorKeysRule].(string); ok && strings.TrimSpace(explicitRule) != "" {
		return strings.TrimSpace(explicitRule), true, nil
	}
	if isDepartment && ws.Slug != "" {
		return "department:" + ws.Slug + "." + SettingAllowPersonalVendorKeys, true, nil
	}
	return "organization." + SettingAllowPersonalVendorKeys, true, nil
}

// resolveOwnVendorTarget validates kind, preset/service, and base_url. When
// customAllowed is false (e.g. built-in role member without sessions:provider:write),
// any custom base_url, local preset, ollama, or raw openai_compatible endpoint fails
// closed with 403 custom_endpoint_forbidden.
func resolveOwnVendorTarget(in createOwnVendorKeyRequest, customAllowed bool) (kind, service, displayName, baseURL string, err error) {
	rawPreset := strings.TrimSpace(in.Preset)
	rawService := strings.TrimSpace(in.Service)
	if rawPreset != "" && rawService != "" && rawPreset != rawService {
		return "", "", "", "", badRequest("pass preset or service, not two different values")
	}
	presetRef := rawPreset
	if presetRef == "" {
		presetRef = rawService
	}
	rawKind := strings.ToLower(strings.TrimSpace(in.Kind))
	rawBase := strings.TrimSpace(in.BaseURL)
	rawName := strings.TrimSpace(in.DisplayName)

	if presetRef != "" {
		row, ok := modelprovider.LookupPreset(presetRef)
		if !ok {
			return "", "", "", "", badRequest(fmt.Sprintf("unknown vendor preset %q", presetRef))
		}
		if row.Local && !customAllowed {
			return "", "", "", "", errCustomEndpointForbidden()
		}
		if rawBase != "" && rawBase != row.BaseURL && !customAllowed {
			return "", "", "", "", errCustomEndpointForbidden()
		}
		if rawKind != "" && rawKind != row.Kind {
			return "", "", "", "", badRequest(fmt.Sprintf("preset %q has kind %q, not %q", presetRef, row.Kind, rawKind))
		}
		kind = row.Kind
		service = row.Ref
		baseURL = row.BaseURL
		if rawBase != "" {
			baseURL = rawBase
		}
		displayName = rawName
		if displayName == "" {
			displayName = row.Title
		}
		return kind, service, displayName, baseURL, nil
	}

	// Allow kind="deepseek" etc. as a convenience when it names a known non-local preset directly.
	if rawKind != "" {
		if row, isPreset := modelprovider.LookupPreset(rawKind); isPreset {
			if row.Local && !customAllowed {
				return "", "", "", "", errCustomEndpointForbidden()
			}
			if rawBase != "" && rawBase != row.BaseURL && !customAllowed {
				return "", "", "", "", errCustomEndpointForbidden()
			}
			displayName = rawName
			if displayName == "" {
				displayName = row.Title
			}
			base := row.BaseURL
			if rawBase != "" {
				base = rawBase
			}
			return row.Kind, row.Ref, displayName, base, nil
		}
	}

	// Without a preset, infer kind from key prefix if omitted (only for official cloud vendors).
	if rawKind == "" {
		if rawBase != "" && !customAllowed {
			return "", "", "", "", errCustomEndpointForbidden()
		}
		rawKind = inferKnownVendorKindFromKey(in.APIKey)
		if rawKind == "" {
			return "", "", "", "", badRequest("kind or preset is required (for example anthropic, openai, xai, gemini, or a known vendor preset)")
		}
	}

	switch rawKind {
	case ProviderKindAnthropic, ProviderKindOpenAI, ProviderKindXAI, ProviderKindGemini:
		if rawBase != "" && !customAllowed {
			return "", "", "", "", errCustomEndpointForbidden()
		}
		displayName = rawName
		if displayName == "" {
			displayName = defaultKnownVendorTitle(rawKind)
		}
		return rawKind, "", displayName, rawBase, nil
	case ProviderKindOllama, ProviderKindOpenAICompatible:
		if !customAllowed {
			return "", "", "", "", errCustomEndpointForbidden()
		}
		displayName = rawName
		if displayName == "" {
			displayName = rawKind
		}
		return rawKind, "", displayName, rawBase, nil
	default:
		return "", "", "", "", badRequest(fmt.Sprintf("unknown vendor kind %q", rawKind))
	}
}

func inferKnownVendorKindFromKey(apiKey string) string {
	trimmed := strings.TrimSpace(apiKey)
	switch {
	case strings.HasPrefix(trimmed, "sk-ant-"):
		return ProviderKindAnthropic
	case strings.HasPrefix(trimmed, "xai-"):
		return ProviderKindXAI
	case strings.HasPrefix(trimmed, "AIza"):
		return ProviderKindGemini
	case strings.HasPrefix(trimmed, "sk-"):
		return ProviderKindOpenAI
	default:
		return ""
	}
}

func defaultKnownVendorTitle(kind string) string {
	switch kind {
	case ProviderKindAnthropic:
		return "Anthropic"
	case ProviderKindOpenAI:
		return "OpenAI"
	case ProviderKindXAI:
		return "xAI"
	case ProviderKindGemini:
		return "Google Gemini"
	default:
		return kind
	}
}

// requireOwnPersonalRecord loads ref and returns it ONLY if it is a personal vendor
// key owned directly by owner (never an organization key, adopted account key, or
// another person's key). Every non-matching record answers 404 Not Found.
func (m *Module) requireOwnPersonalRecord(ctx context.Context, tenant model.TenantID, owner, ref string) (ProviderRecord, error) {
	ref = strings.TrimSpace(ref)
	if owner == "" || !validProviderRecordRef(ref) {
		return ProviderRecord{}, ErrProviderRecordNotFound
	}
	rec, err := m.GetProviderRecord(ctx, tenant, ref)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrWorkspaceConfinement) {
			return ProviderRecord{}, ErrProviderRecordNotFound
		}
		return ProviderRecord{}, err
	}
	if rec.OwnerRef == "" || rec.OwnerRef != owner || rec.OwnerAccountRef != "" {
		return ProviderRecord{}, ErrProviderRecordNotFound
	}
	return rec, nil
}

// handleListOwnKnownVendors lists the cloud vendors eligible for personal API keys along with the caller's active personal-key policy.
func (m *Module) handleListOwnKnownVendors(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if _, err := requireOwnPersonID(mc.Principal); err != nil {
		writeRunErr(w, r, err)
		return
	}
	allowed, rule, err := m.checkOwnVendorKeyPolicy(r.Context(), mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, KnownVendorCatalogDTO{
		Items:                  KnownVendors(),
		CustomEndpointsAllowed: m.mayWriteCustomProviderEndpoints(r.Context(), mc),
		Policy: OwnVendorKeyPolicyDTO{
			Allowed: allowed,
			Rule:    rule,
		},
	})
}

// handleListOwnVendorKeys lists the authenticated person's own personal vendor API keys as metadata and four-character hints, never returning a secret.
func (m *Module) handleListOwnVendorKeys(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	owner, err := requireOwnPersonID(mc.Principal)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	records, page, err := listVisibleBy(m, listQuery(r),
		func(q model.Query) ([]ProviderRecord, model.Page, error) {
			return m.ListProviderRecords(r.Context(), mc.Tenant, state, kind, q)
		},
		func(rec ProviderRecord) error {
			if rec.OwnerRef != owner || rec.OwnerAccountRef != "" {
				return ErrProfileNotAssigned
			}
			return nil
		},
	)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := listResponse[providerRecordDTO]{Items: make([]providerRecordDTO, 0, len(records))}
	for _, rec := range records {
		out.Items = append(out.Items, toProviderRecordDTO(rec))
	}
	out.Cursor, out.HasMore = page.Cursor, page.HasMore
	writeJSON(w, http.StatusOK, out)
}

// handleCreateOwnVendorKey seals and registers a personal API key owned exclusively by the authenticated person for a known cloud vendor.
func (m *Module) handleCreateOwnVendorKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	owner, err := requireOwnPersonID(mc.Principal)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	allowed, rule, err := m.checkOwnVendorKeyPolicy(r.Context(), mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if !allowed {
		writeRunErr(w, r, errPersonalKeyPolicyRefusal(rule))
		return
	}
	if err := providerStepUp(r, mc.Principal); err != nil {
		writeRunErr(w, r, err)
		return
	}
	var body createOwnVendorKeyRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	customAllowed := m.mayWriteCustomProviderEndpoints(r.Context(), mc)
	kind, service, displayName, baseURL, err := resolveOwnVendorTarget(body, customAllowed)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	rec, err := m.CreateProviderRecord(r.Context(), mc.Tenant, CreateProviderRecordInput{
		Kind:         kind,
		Service:      service,
		DisplayName:  displayName,
		BaseURL:      baseURL,
		APIKey:       body.APIKey,
		DefaultModel: body.DefaultModel,
		Actor:        mc.Principal,
		ownerPerson:  owner,
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toProviderRecordDTO(rec))
}

// handleGetOwnVendorKey returns metadata and the last probe outcome for one personal vendor API key owned by the authenticated person.
func (m *Module) handleGetOwnVendorKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	owner, err := requireOwnPersonID(mc.Principal)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	rec, err := m.requireOwnPersonalRecord(r.Context(), mc.Tenant, owner, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProviderRecordDTO(rec))
}

// handlePatchOwnVendorKey rotates the secret, updates the label or default model, or toggles the state of one personal vendor API key owned by the caller.
func (m *Module) handlePatchOwnVendorKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	owner, err := requireOwnPersonID(mc.Principal)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	var body patchOwnVendorKeyRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.DisplayName == nil && body.BaseURL == nil && body.APIKey == nil && body.DefaultModel == nil && body.State == nil {
		writeJSON(w, http.StatusBadRequest, errorBody("nothing to change: provide display_name, api_key, default_model, base_url, or state"))
		return
	}
	asked := chi.URLParam(r, "ref")
	existing, err := m.requireOwnPersonalRecord(r.Context(), mc.Tenant, owner, asked)
	if err != nil {
		m.recordChangeRefused(r.Context(), mc, asked, body.fields())
		writeRunErr(w, r, err)
		return
	}

	pureDisable := body.State != nil && *body.State == ProviderRecordDisabled &&
		body.DisplayName == nil && body.BaseURL == nil && body.APIKey == nil && body.DefaultModel == nil
	if !pureDisable {
		allowed, rule, perr := m.checkOwnVendorKeyPolicy(r.Context(), mc)
		if perr != nil {
			writeRunErr(w, r, perr)
			return
		}
		if !allowed {
			m.recordChangeRefused(r.Context(), mc, existing.Ref, body.fields())
			writeRunErr(w, r, errPersonalKeyPolicyRefusal(rule))
			return
		}
		customAllowed := m.mayWriteCustomProviderEndpoints(r.Context(), mc)
		if !customAllowed {
			targetBase := existing.BaseURL
			if body.BaseURL != nil {
				targetBase = strings.TrimSpace(*body.BaseURL)
			}
			if isCustomOrLocalProviderRecord(existing) || isCustomOrLocalTarget(existing.Kind, existing.Service, targetBase) {
				m.recordChangeRefused(r.Context(), mc, existing.Ref, body.fields())
				writeRunErr(w, r, errCustomEndpointForbidden())
				return
			}
		}
	}

	if body.APIKey != nil || body.BaseURL != nil {
		if err := providerStepUp(r, mc.Principal); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}

	rec, err := m.PatchProviderRecord(r.Context(), mc.Tenant, existing.Ref, ProviderRecordPatch{
		DisplayName:  body.DisplayName,
		BaseURL:      body.BaseURL,
		APIKey:       body.APIKey,
		DefaultModel: body.DefaultModel,
		State:        body.State,
		Actor:        mc.Principal,
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProviderRecordDTO(rec))
}

// handleTestOwnVendorKey probes the vendor endpoint with the caller's sealed personal API key and records the connection verdict.
func (m *Module) handleTestOwnVendorKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	owner, err := requireOwnPersonID(mc.Principal)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	deep := r.URL.Query().Get("deep")
	if deep != "" && deep != "true" && deep != "false" {
		writeJSON(w, http.StatusBadRequest, errorBody("deep must be true or false"))
		return
	}
	existing, err := m.requireOwnPersonalRecord(r.Context(), mc.Tenant, owner, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	allowed, rule, err := m.checkOwnVendorKeyPolicy(r.Context(), mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if !allowed {
		writeRunErr(w, r, errPersonalKeyPolicyRefusal(rule))
		return
	}
	if isCustomOrLocalProviderRecord(existing) && !m.mayWriteCustomProviderEndpoints(r.Context(), mc) {
		writeRunErr(w, r, errCustomEndpointForbidden())
		return
	}
	rec, err := m.testProviderRecordWithReach(r.Context(), mc.Tenant, existing.Ref, func(rec ProviderRecord) ProviderReach {
		return m.providerReachFor(r.Context(), mc, rec)
	}, deep == "true")
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProviderRecordDTO(rec))
}

// handleRevokeOwnVendorKey withdraws a personal vendor API key owned by the caller permanently and destroys its sealed credential.
func (m *Module) handleRevokeOwnVendorKey(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	owner, err := requireOwnPersonID(mc.Principal)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	existing, err := m.requireOwnPersonalRecord(r.Context(), mc.Tenant, owner, chi.URLParam(r, "ref"))
	if err != nil {
		m.recordChangeRefused(r.Context(), mc, chi.URLParam(r, "ref"), []string{"revoke"})
		writeRunErr(w, r, err)
		return
	}
	rec, err := m.RevokeProviderRecord(r.Context(), mc.Principal, mc.Tenant, existing.Ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProviderRecordDTO(rec))
}

func init() {
	sessionsOperationContracts = append(sessionsOperationContracts, sessionsOwnVendorKeyDocumentation)
}

func sessionsOwnVendorKeyDocumentation(method, pattern string) (api.ModuleOperationDocumentation, bool) {
	if !strings.HasPrefix(pattern, "/providers/mine") {
		return api.ModuleOperationDocumentation{}, false
	}
	responses := api.GenericModuleResponses()
	recordSchema := sessionsProviderRecordSchema()
	switch {
	case method == http.MethodGet && pattern == "/providers/mine/vendors":
		responses["200"] = oas.JSONRespSchema("Known cloud vendors eligible for personal API keys and active personal-key policy", sessionsItemsSchema(oas.SchemaFor[KnownVendorCatalogDTO](), oas.SchemaFor[KnownVendorChoice]()))
		return api.ModuleOperationDocumentation{Responses: responses}, true

	case method == http.MethodGet && pattern == "/providers/mine":
		responses["200"] = oas.JSONRespSchema("Caller's own personal vendor API keys (key hint only, never secret value)", sessionsListSchema(recordSchema))
		params := []map[string]any{
			oas.Param("state", "query", "Filter personal keys by state.", false,
				oas.Obj("type", "string", "enum", oas.Enum(ProviderRecordActive, ProviderRecordDisabled, ProviderRecordRevoked))),
			oas.Param("kind", "query", "Filter personal keys by provider kind.", false,
				oas.Obj("type", "string", "enum", oas.Enum(ProviderKindAnthropic, ProviderKindOpenAI, ProviderKindXAI, ProviderKindGemini, ProviderKindOpenAICompatible, ProviderKindOllama))),
			oas.Param("limit", "query", "Page size.", false, oas.Obj("type", "integer", "minimum", 1, "maximum", 1000)),
			oas.Param("cursor", "query", "Opaque pagination cursor.", false, oas.Obj("type", "string")),
		}
		return api.ModuleOperationDocumentation{Responses: responses, TrailingParameters: params}, true

	case method == http.MethodPost && pattern == "/providers/mine":
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema("Personal vendor API key sealed and registered", recordSchema)
		bodySchema := oas.Obj(
			"type", "object",
			"additionalProperties", false,
			"properties", oas.Obj(
				"kind", oas.Obj("type", "string"),
				"preset", oas.Obj("type", "string"),
				"service", oas.Obj("type", "string"),
				"display_name", oas.Obj("type", "string"),
				"base_url", oas.Obj("type", "string"),
				"api_key", oas.Obj("type", "string", "minLength", minProviderKey, "maxLength", maxProviderKey),
				"default_model", oas.Obj("type", oas.Enum("string", "null")),
			),
		)
		return api.ModuleOperationDocumentation{
			BodyKind:    api.ModuleOperationJSONBody,
			RequestBody: oas.Obj("required", true, "content", oas.Obj("application/json", oas.Obj("schema", bodySchema))),
			Responses:   responses,
		}, true

	case method == http.MethodGet && pattern == "/providers/mine/{ref}":
		responses["200"] = oas.JSONRespSchema("Personal vendor API key metadata", recordSchema)
		return api.ModuleOperationDocumentation{Responses: responses}, true

	case method == http.MethodPatch && pattern == "/providers/mine/{ref}":
		responses["200"] = oas.JSONRespSchema("Personal vendor API key updated or rotated", recordSchema)
		patchSchema := oas.Obj(
			"type", "object",
			"additionalProperties", false,
			"properties", oas.Obj(
				"display_name", oas.Obj("type", oas.Enum("string", "null")),
				"base_url", oas.Obj("type", oas.Enum("string", "null")),
				"api_key", oas.Obj("type", oas.Enum("string", "null")),
				"default_model", oas.Obj("type", oas.Enum("string", "null")),
				"state", oas.Obj("type", oas.Enum("string", "null")),
			),
		)
		return api.ModuleOperationDocumentation{
			BodyKind:    api.ModuleOperationJSONBody,
			RequestBody: oas.Obj("required", true, "content", oas.Obj("application/json", oas.Obj("schema", patchSchema))),
			Responses:   responses,
		}, true

	case method == http.MethodPost && pattern == "/providers/mine/{ref}/test":
		responses["200"] = oas.JSONRespSchema("Personal vendor API key probe verdict", recordSchema)
		params := []map[string]any{
			oas.Param("deep", "query", "Also qualify the selected default model.", false, oas.Obj("type", "boolean")),
		}
		return api.ModuleOperationDocumentation{
			BodyKind:           api.ModuleOperationBodyless,
			Responses:          responses,
			TrailingParameters: params,
		}, true

	case method == http.MethodDelete && pattern == "/providers/mine/{ref}":
		responses["200"] = oas.JSONRespSchema("Personal vendor API key permanently revoked", recordSchema)
		return api.ModuleOperationDocumentation{
			BodyKind:  api.ModuleOperationBodyless,
			Responses: responses,
		}, true
	}
	return api.ModuleOperationDocumentation{}, false
}
