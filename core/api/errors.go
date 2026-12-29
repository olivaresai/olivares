// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/runtime/hostmetrics"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// Sentinel API errors that handlers/middleware raise and writeError maps.
var (
	errForbidden                      = errors.New("forbidden")
	errBadRequest                     = errors.New("bad request")
	errRequestBodyTooLarge            = errors.New("request body too large")
	errTenantRequired                 = errors.New("tenant required")
	errSetupRequired                  = errors.New("setup required")
	errEntityAuthorizationUnavailable = errors.New(
		"entity authorization evidence unavailable",
	)
	// errRateLimited is raised by the inbound rate-limit middleware (OPS-5).
	// It maps to 429 here so REST and gRPC report it identically (gRPC →
	// codes.ResourceExhausted via grpcError); the middleware additionally sets the
	// Retry-After / RateLimit-* headers, which the envelope cannot carry.
	errRateLimited = errors.New("rate limited")
)

// forbiddenFor is errForbidden for a refusal whose missing permission is known
// . Status and code stay 403 "forbidden"; the message names the permission
// and where it applies, so the caller knows what to ask for and of whom: an
// organization admin, or the server's superadmin. The permission is the route's
// own declaration, never derived from a row, so it discloses nothing about data;
// a concealing route passes store.ErrNotFound and never reaches this.
func forbiddenFor(perm auth.Permission, serverWide bool) error {
	return permissionDenied{perm: perm, serverWide: serverWide}
}

// forbiddenForRoute is forbiddenFor for a route that narrows the role term (its sealed
// metadata, never a row): a route that asks a scoped grant is reached by no built-in role by
// itself, and one that raises the role floor is reached by no role below it. Naming only the
// permission's lowest role told an editor refused for want of a grant that editor was enough.
func forbiddenForRoute(perm auth.Permission, serverWide bool, route auth.RouteMetadata) error {
	return permissionDenied{perm: perm, serverWide: serverWide, scopedGrant: route.RequireScopedGrant, floor: route.RBACMinimumRole}
}

type permissionDenied struct {
	perm        auth.Permission
	serverWide  bool
	scopedGrant bool
	floor       string
	// roleDeny marks a refusal a role the caller holds made by denying the permission
	// (auth.Authorizer.RefusedByRoleDeny): the remedy is to lift the deny, not to grant
	// the role the caller already holds.
	roleDeny bool
	// heldBy is the caller's role when it includes the permission and something else
	// refused them (another forbid, a confinement to one department, a policy): the
	// sentence then names the role they hold instead of sending them to ask for it.
	heldBy string
	// placed marks a heldBy refusal that the caller's placement in a department made
	// (auth.Authorizer.RefusedByConfinement): the sentence then names that rule.
	placed bool
	// rule is the name an administrator gave the authored rule that made a heldBy refusal
	// (auth.Authorizer.RefusingRule), "" when no rule did or it has no name.
	rule string
}

func (e permissionDenied) Unwrap() error { return errForbidden }

// ClientMessage is Error: the permission is the route's declaration, never a row's.
func (e permissionDenied) ClientMessage() string { return e.Error() }

func (e permissionDenied) Error() string {
	switch {
	case e.perm == "":
		return errForbidden.Error()
	case e.serverWide:
		return fmt.Sprintf("This needs the %q permission across the whole server, which only a superadmin holds.", e.perm)
	case e.roleDeny:
		// Before the route's requirement: a deny overrides every grant, so no grant or
		// role named below would admit the caller while the deny stands.
		return fmt.Sprintf("This needs the %q permission, which a role you hold in this organization denies you; an administrator of this organization can remove the deny or the grant that carries it.", e.perm)
	case e.scopedGrant:
		return fmt.Sprintf("This needs the %q permission granted on this resource in this organization: no built-in role reaches it by itself.", e.perm)
	case e.heldBy != "" && e.placed:
		why := "a person placed in a department changes only what belongs to that department"
		if e.perm.Verb() == auth.VerbRead {
			// The only reads the placement refuses cover the whole organization.
			why = "this reads the whole organization"
		}
		return fmt.Sprintf("This needs the %q permission in this organization. Your role (%s) includes it, but you are placed in a department, and %s. An administrator of this organization can do it for you or change your placement.", e.perm, e.heldBy, why)
	case e.heldBy != "" && e.rule != "":
		return fmt.Sprintf("This needs the %q permission in this organization. Your role (%s) includes it, but the rule %q of this organization refuses it to you here; an administrator of this organization can change that rule.", e.perm, e.heldBy, e.rule)
	case e.heldBy != "":
		return fmt.Sprintf("This needs the %q permission in this organization. Your role (%s) includes it, but a rule of this organization refuses it to you here; an administrator of this organization can say which rule and change it.", e.perm, e.heldBy)
	}
	// The built-in roles that include the permission are a fact about the
	// permission and the route's floor, not a diagnosis of this caller: a workspace
	// confinement or a policy can refuse a holder of that role too.
	for _, role := range []string{auth.RoleViewer, auth.RoleEditor, auth.RoleAdmin} {
		if e.floor != "" && auth.RoleRank(role) < auth.RoleRank(e.floor) {
			continue
		}
		if auth.RoleGrants(role, e.perm) {
			return fmt.Sprintf("This needs the %q permission in this organization (built-in roles: %s and above).", e.perm, role)
		}
	}
	if auth.RoleGrants(auth.RoleOwner, e.perm) {
		return fmt.Sprintf("This needs the %q permission in this organization (built-in role: owner).", e.perm)
	}
	return fmt.Sprintf("This needs the %q permission in this organization.", e.perm)
}

// namedRefusal words a plain refusal by its cause once the decision is made: when a role
// the caller holds denies the permission, the sentence names the deny; when the caller's
// own role already includes the permission and the route asks no more of it, the sentence
// names that role, since telling its holder the permission comes with it is the wrong
// remedy, and what refused them when that can be told: the caller's placement in a
// department, or the rule an administrator wrote. Any other error, a concealing route's
// store.ErrNotFound included, is returned exactly as it is.
func (s *Server) namedRefusal(ctx context.Context, req auth.Request, err error) error {
	pd, ok := err.(permissionDenied)
	if !ok || pd.perm == "" || pd.serverWide {
		return err
	}
	if s.authz.RefusedByRoleDeny(ctx, req) {
		pd.roleDeny = true
		return pd
	}
	if role, held := req.Principal.RoleIn(req.Tenant); held && !pd.scopedGrant && auth.RoleGrants(role, pd.perm) &&
		(pd.floor == "" || auth.RoleRank(role) >= auth.RoleRank(pd.floor)) {
		pd.heldBy = role
		if pd.placed = s.authz.RefusedByConfinement(ctx, req); !pd.placed {
			pd.rule = s.authz.RefusingRule(ctx, req)
		}
	}
	return pd
}

// errorBody is the single JSON error envelope for the whole API.
type errorBody struct {
	Error struct {
		Code       string `json:"code"`
		Message    string `json:"message"`
		Remedy     string `json:"remedy,omitempty"`
		RemedyKey  string `json:"remedy_key,omitempty"`
		Edition    string `json:"edition,omitempty"`
		Capability string `json:"capability,omitempty"` // the add-on of addon_requires_license
	} `json:"error"`
	// remedyCase is the key of the refusal's own remedy (errorRemedyCase), for a code that
	// tells cases apart; empty serves the code's.
	remedyCase string
}

// MarshalJSON writes the envelope with the code's remedy from errorRemedy and its stable key
// (remedyKey) and, for an edition refusal, its edition: the one the writer set (an add-on
// refusal names the edition that includes its add-on), else the code's from errorEdition.
// Every site that builds one serves the same next step and none can supply its own text.
func (b errorBody) MarshalJSON() ([]byte, error) {
	type wire errorBody
	w := wire(b)
	w.Error.Remedy = errorRemedy[w.Error.Code]
	w.Error.RemedyKey = remedyKey(w.Error.Code)
	if c, ok := errorRemedyCase[b.remedyCase]; ok && c.Code == w.Error.Code {
		w.Error.Remedy, w.Error.RemedyKey = c.Remedy, b.remedyCase
	}
	if w.Error.Edition == "" {
		w.Error.Edition = errorEdition[w.Error.Code]
	}
	return json.Marshal(w)
}

// statusFor maps an error to an HTTP status and a stable, non-leaking code. It is
// the ONE place the mapping lives so REST and gRPC cannot diverge. Critically,
// store.ErrNotFound and an other-tenant row are indistinguishable here (both 404)
// so the API is never a cross-tenant existence oracle (errors.go).
//
// It is the table for a boundary that holds no request. Nothing is "abandoned" there:
// an error that names a cancellation is answered as what else it is. A boundary that
// answers a request asks statusForRequest.
func statusFor(err error) (int, string) {
	return statusForRequest(context.Background(), err)
}

// statusForRequest is statusFor for the boundary that answers a request: ctx is the
// context the request was served under (REST: r.Context(); gRPC: the call's). The one arm
// that needs it is request_abandoned.
func statusForRequest(ctx context.Context, err error) (int, string) {
	switch {
	case errors.Is(err, audit.ErrBusinessAudit):
		return http.StatusNotImplemented, "audit_export_unavailable"
	case errors.Is(err, ErrSessionIdleSettingsUnavailable):
		return http.StatusServiceUnavailable, "session_idle_settings_unavailable"
	case errors.Is(err, ErrTracingUnavailable):
		return http.StatusServiceUnavailable, "tracing_unavailable"
	case errors.Is(err, hostmetrics.ErrUnavailable):
		return http.StatusNotImplemented, "host_metrics_unavailable"
	case errors.Is(err, auth.ErrSSOProviderUnavailable):
		// Checked before the causes it wraps (a store or sealer error). 500: writeError
		// logs the cause and answers "internal error", never the cause's text.
		return http.StatusInternalServerError, "sso_provider_unavailable"
	case errors.Is(err, auth.ErrUnauthenticated), errors.Is(err, auth.ErrInvalidCredentials):
		return http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, auth.ErrSSONotConfigured):
		return http.StatusNotImplemented, "sso_not_configured"
	case errors.Is(err, auth.ErrFederationBuilderUnavailable):
		// this build (default AGPL) can store SSO config but has no provider
		// builder to activate it. 501 honest-seam, like the env path.
		return http.StatusNotImplemented, "sso_builder_unavailable"
	case errors.Is(err, auth.ErrNoFederationSealer):
		// deny-closed — a secret cannot be sealed/opened with no sealer wired.
		return http.StatusServiceUnavailable, "sso_unavailable"
	case errors.Is(err, auth.ErrTOTPRequired), errors.Is(err, auth.ErrTOTPEnrolmentRequired):
		// the legacy single-call login surface (CLI/tests). The HTTP login
		// answers 200 with the pending challenge instead; these codes exist so
		// the wrapper's refusal still reads as what it is.
		return http.StatusUnauthorized, "totp_required"
	case errors.Is(err, auth.ErrTOTPVerification):
		// coarse by design — wrong code, unknown pending token and absent
		// factor are indistinguishable, exactly like a wrong password.
		return http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, auth.ErrPasswordConfirmationRequired):
		// a factor set up after the session signed in counts for it only once the
		// session proves the password (POST /v1/auth/confirm-password).
		return http.StatusForbidden, "password_confirmation_required"
	case errors.Is(err, auth.ErrTOTPNotEnrolled):
		// an operation that needs the account's factor found none.
		return http.StatusConflict, "totp_not_enrolled"
	case errors.Is(err, auth.ErrNoTOTPSealer):
		// deny-closed — a seed cannot be sealed/opened with no sealer
		// wired. 503, like the SSO and secret-store sealers.
		return http.StatusServiceUnavailable, "totp_unavailable"
	case errors.Is(err, errSecretStoreUnavailable):
		// the runtime secret store is not wired on this deployment (an
		// embedder/test that did not opt in). 501 honest-seam, like SSO.
		return http.StatusNotImplemented, "secret_store_unavailable"
	case errors.Is(err, auth.ErrSecretStoreKeyMismatch):
		//: the store records the check value of another key, so nothing was
		// sealed under this server's key.
		return http.StatusServiceUnavailable, "secret_store_key_mismatch"
	case errors.Is(err, auth.ErrNoSecretSealer):
		// deny-closed — a secret cannot be sealed/opened with no sealer wired.
		return http.StatusServiceUnavailable, "secret_store_unavailable"
	case errors.Is(err, auth.ErrSecretNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, auth.ErrBadSecretName), errors.Is(err, auth.ErrEmptySecretValue), errors.Is(err, auth.ErrSecretTooShort),
		errors.Is(err, auth.ErrVaultItem), errors.Is(err, auth.ErrPasswordOptions),
		errors.Is(err, auth.ErrBadGroupExternalID):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, auth.ErrVaultNoTOTP):
		// the item exists but holds no authenticator secret: like ErrTOTPNotEnrolled.
		return http.StatusConflict, "vault_no_totp"
	case errors.Is(err, auth.ErrMCPGatewayInvalid):
		return http.StatusBadRequest, "mcp_gateway_invalid"
	case errors.Is(err, auth.ErrMCPGatewayNameTaken):
		return http.StatusConflict, "mcp_gateway_name_taken"
	case errors.Is(err, auth.ErrMCPGatewayFileOwned):
		return http.StatusConflict, "mcp_gateway_file_owned"
	case errors.Is(err, auth.ErrMCPGatewayUnavailable):
		return http.StatusServiceUnavailable, "mcp_gateway_unavailable"
	case errors.Is(err, errSourceRosterUnavailable):
		// the live source-reconfiguration surface is not wired on this
		// deployment (an embedder/test that did not opt in). 501 honest-seam.
		return http.StatusNotImplemented, "source_roster_unavailable"
	case errors.Is(err, errConnectorOnboardingUnavailable):
		// the console connector-onboarding surface is not wired on this
		// deployment (an embedder/test that did not opt in). 501 honest-seam.
		return http.StatusNotImplemented, "connector_onboarding_unavailable"
	case errors.Is(err, errNotifyDestinationsUnavailable):
		return http.StatusNotImplemented, "notify_destinations_unavailable"
	case errors.Is(err, errReachUnavailable):
		// No reader was handed to the server (an embedder or a test that did not
		// opt in). 501 honest seam, never an empty answer.
		return http.StatusNotImplemented, "reach_unavailable"
	case errors.Is(err, errWorkspaceContentsUnavailable):
		// No store registry was handed to the server (an embedder or test store
		// that exposes none). 501 honest seam, never a list without module kinds.
		return http.StatusNotImplemented, "workspace_contents_unavailable"
	case errors.Is(err, store.ErrAuditFilterUnavailable):
		//: ?tool and ?folder are facts of the sessions.run an entry targets; a
		// store without that entity cannot resolve them. 501 honest seam, never an
		// empty page and never the unfiltered ledger.
		return http.StatusNotImplemented, "audit_filter_unavailable"
	case errors.Is(err, errDRUnavailable):
		// the DR console surface is not wired on this deployment. 501.
		return http.StatusNotImplemented, "dr_unavailable"
	case errors.Is(err, errLogBrokerUnavailable):
		// the log broker is not wired on this deployment. 501.
		return http.StatusNotImplemented, "log_broker_unavailable"
	case errors.Is(err, ErrLicenseUnavailable):
		// the live edition/license surface is not wired on this deployment (an
		// embedder/test that did not opt in). 501 honest-seam, like the source roster.
		return http.StatusNotImplemented, "license_unavailable"
	case errors.Is(err, ErrActivationUnavailable):
		// the enterprise activation surface is not wired (community build / not
		// opted in). 501 honest-seam, like the license surface.
		return http.StatusNotImplemented, "activation_unavailable"
	case errors.Is(err, ErrActivationInvalidRequest):
		// a malformed enable/disable/promote (unknown preset or add-on). 400.
		return http.StatusBadRequest, "activation_invalid_request"
	case errors.Is(err, ErrModulesUnavailable):
		return http.StatusNotImplemented, "modules_unavailable"
	case errors.Is(err, ErrOrganizationsUnavailable):
		return http.StatusNotImplemented, "organizations_unavailable"
	case errors.Is(err, ErrDepartmentsUnavailable):
		// Local groups, departments, filing a group in a workspace and nesting groups
		// are the Business edition (docs/editions.md). 501 honest seam.
		return http.StatusNotImplemented, "departments_unavailable"
	case errors.Is(err, auth.ErrRoleUnavailable):
		// A built-in role this server does not give (the member role). 501 honest seam.
		return http.StatusNotImplemented, "role_unavailable"
	case errors.Is(err, ErrUnknownModule):
		return http.StatusBadRequest, "unknown_module"
	case errors.Is(err, ErrModulesNotRecorded):
		return http.StatusServiceUnavailable, "modules_not_recorded"
	case errors.Is(err, ErrModulesRestartUnavailable):
		return http.StatusServiceUnavailable, "modules_restart_unavailable"
	case errors.Is(err, ErrUpdatesUnavailable):
		return http.StatusNotImplemented, "updates_unavailable"
	case errors.Is(err, ErrUpdateRefused):
		return http.StatusConflict, "update_refused"
	case errors.Is(err, ErrUpdateRestartUnavailable):
		return http.StatusServiceUnavailable, "update_restart_unavailable"
	case errors.Is(err, ErrActivationNotRecorded):
		return http.StatusServiceUnavailable, "activation_not_recorded"
	case errors.Is(err, ErrActivationRestartUnavailable):
		return http.StatusServiceUnavailable, "activation_restart_unavailable"
	case errors.Is(err, ErrLicenseDowngrade):
		// the explicit acknowledge dialog (Elastic's acknowledge=true) rather
		// than a generic denial. UNREACHABLE since B10 — no license entitles fewer
		// user accounts — but the mapping is retained for wire compatibility.
		return http.StatusConflict, "license_downgrade_requires_acknowledge"
	case errors.Is(err, ErrLicenseManagedExternally):
		// a boot override (--license / OLIVARES_LICENSE[_PATH]) outranks the
		// data-dir file, so a console/CLI install would be shadowed. 409 + distinct
		// code so the console explains the license is managed out-of-band.
		return http.StatusConflict, "license_managed_externally"
	case errors.Is(err, ErrLicenseInvalid):
		// the blob does not verify against this build's embedded key — a paste/
		// format error, refused before persisting. 400.
		return http.StatusBadRequest, "license_invalid"
	case errors.Is(err, ErrConnectorUnavailable):
		// A Business connector asked of a Community build. 501 honest seam.
		return http.StatusNotImplemented, "connector_unavailable"
	case errors.Is(err, ErrConnectorTestFailed):
		// a connectivity test failed — the candidate connector could not be
		// opened with the supplied configuration. 422 (understood, did not succeed);
		// the message is generic by construction (never echoes a resolved secret).
		return http.StatusUnprocessableEntity, "connector_test_failed"
	case errors.Is(err, ErrNotifyDestinationTestFailed):
		// The destination did not accept the test message; the text is generic by
		// construction (a connector error can embed the webhook URL).
		return http.StatusUnprocessableEntity, "notify_destination_test_failed"
	case errors.Is(err, ErrNotifyDestinationInvalid):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, ErrNotifyDestinationNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, auth.ErrSourceDefNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, auth.ErrBadSourceName), errors.Is(err, auth.ErrBadSourceDef):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, auth.ErrInviteInvalid):
		// coarse (unknown/expired/used) so the accept leg is no oracle.
		return http.StatusBadRequest, "invite_invalid"
	case errors.Is(err, auth.ErrBadFederationConfig):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, auth.ErrBadFederationAlias):
		// U4: a malformed IdP alias slug (per-IdP admin routes). 400 before any
		// store round-trip so a bad path segment never becomes a row or a 404.
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, auth.ErrScopeActiveIdPExists):
		// U4: a scope already has an active IdP (one active per scope until U5's
		// home-realm-by-domain). Distinct 409 so the console can prompt "deactivate the
		// current IdP first" rather than show a generic conflict.
		return http.StatusConflict, "scope_active_idp_exists"
	case errors.Is(err, auth.ErrGlobalIdPMustBeDefault):
		// U4: the deployment-wide login IdP must use the "default" alias (domain-bearing
		// IdPs live in tenant scopes; the global login resolves the single "default" IdP).
		return http.StatusConflict, "global_idp_must_be_default"
	case errors.Is(err, auth.ErrDomainClaimed):
		// U5: a home-realm email domain is globally unique — already claimed by another
		// IdP. Distinct 409 so the console can point at the conflicting domain.
		return http.StatusConflict, "domain_claimed"
	case errors.Is(err, auth.ErrLockedOut):
		return http.StatusTooManyRequests, "locked_out"
	case errors.Is(err, auth.ErrAuthBusy):
		// The server's own load and not the caller's doing: nothing was read about the
		// account, so it is a 503 to retry, never a 401 or a 429.
		return http.StatusServiceUnavailable, "auth_busy"
	case errors.Is(err, errRateLimited):
		return http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, auth.ErrRoleCeiling):
		// Distinct from a plain denial: the actor MAY administer this thing, but
		// not grant a rank above their own. Collapsing it into "forbidden" told
		// an admin mapping OWNER onto a group that they lacked permission
		// entirely, so they would chase a permission they already have instead
		// of asking someone senior. Same reasoning as domain_claimed and the
		// edition codes below.
		return http.StatusForbidden, "role_ceiling"
	case errors.Is(err, auth.ErrCredentialBindingInvalid), errors.Is(err, auth.ErrCredentialBindingCeiling):
		return http.StatusForbidden, "os_account_refused"
	case errors.Is(err, auth.ErrCredentialBindingConflict):
		return http.StatusConflict, "os_account_conflict"
	case errors.Is(err, auth.ErrCredentialBindingUnavailable):
		return http.StatusServiceUnavailable, "os_account_unavailable"
	case errors.Is(err, errForbidden), errors.Is(err, auth.ErrWorkspaceConfined):
		return http.StatusForbidden, "forbidden"
	case errors.Is(err, store.ErrWorkspaceConfinement), errors.Is(err, store.ErrWorkspaceLineageRequired):
		// B-03: the store refused a row-level operation to a workspace-confined
		// caller. It is a 403 and not a 500 because nothing failed — the answer IS
		// "you may not", and a 500 would send an operator hunting a server fault.
		// The two sentinels share a code: which one fired is an internal distinction
		// (the entity has no lineage vs the row is in another workspace), and telling
		// them apart would let a caller probe the shape of what it cannot see.
		return http.StatusForbidden, "workspace_confined"
	case errors.Is(err, auth.ErrUserCapRequiresEnterprise):
		// UNREACHABLE since B10 (2026-07-27): self-hosted user accounts are
		// unlimited in every tier, so core/auth never returns this error any more
		// (seatcap.go). The mapping is retained — never deleted — so the wire code
		// keeps its meaning for any client that still switches on it.
		return http.StatusForbidden, "user_cap_requires_enterprise"
	case errors.Is(err, license.ErrNotActivated):
		// Before the add-on arm: a refusal of a valid license this server has not activated
		// wraps both, and its next step is the activation, not a purchase.
		return http.StatusForbidden, "license_not_activated"
	case errors.Is(err, license.ErrNotRenewed):
		// Before the add-on arm, like the activation's, and after it: a server that is not
		// activated is told to activate. The license holds the edition and this server's lease
		// ended without a renewal; its next step is to connect the server.
		return http.StatusForbidden, "license_not_renewed"
	case errors.Is(err, license.ErrRenewalRefused):
		// The license holds the edition and this server is activated, and the license service
		// answered and refused its lease renewal: connecting the server is not the next step.
		return http.StatusForbidden, "license_renewal_refused"
	case editionRefusal(err) != nil:
		// A choice inside a route its edition opens, refused by the handler or edition port
		// that reads it: the route gate's answer. Before the add-on arm, which names no edition.
		return http.StatusForbidden, "edition_required"
	case errors.Is(err, license.ErrAddonRequiresLicense):
		// A commercial ADD-ON operation refused for want of an entitlement (the
		// AddonGate). 403 + a distinct code, exactly like multi_idp above and for the
		// same reason: without it the refusal fell through to `default:` and reached
		// the caller as a generic 500 "internal", which tells an operator their server
		// is broken when in fact their license lapsed.
		//
		// THIS DOES NOT MAKE THE OPEN BINARY A GATE. Nothing in the open build ever
		// constructs this error — the add-ons it refuses do not exist here — so the arm
		// is inert in the default artifact, in the same way user_cap_requires_enterprise
		// stayed mapped after B10 made it unreachable. Only the closed enterprise build
		// decides (LICENSING.md); this is where its decision becomes one status
		// code instead of many. And /v1/console/license is untouched: it still answers
		// 200 in every commercial state (handlers_license_polarity_test.go).
		return http.StatusForbidden, "addon_requires_license"
	case errors.Is(err, auth.ErrMultiIDPRequiresEnterprise):
		// A second active SSO IdP is the reserved enterprise line. Distinct
		// code so the console shows an edition prompt (it previously fell through
		// to a generic 500).
		return http.StatusForbidden, "multi_idp_requires_enterprise"
	case errors.Is(err, auth.ErrSSORequired):
		// password login refused because the deployment requires SSO. This is a
		// deny-closed SECURITY control the operator turned on (NOT an edition prompt
		// like multi_idp/user_cap): the body tells the human to sign in with SSO, never
		// to upgrade. 403 + distinct code so the login UI routes to the SSO button.
		return http.StatusForbidden, "sso_required"
	case errors.Is(err, auth.ErrSSOGroupsIndeterminate):
		// The user's group list is unknown (Entra group overage, a claim that cannot be
		// read, a UserInfo that failed), so a sign-in that relies on group membership is
		// refused rather than admitted with none. 403 with a distinct code; the 4xx body
		// is the error's own text, which names the usual fix in Entra and carries nothing
		// from the assertion. The operator's log names the cause.
		return http.StatusForbidden, "sso_groups_indeterminate"
	case errors.Is(err, auth.ErrSSOGroupReconcile):
		// The asserted groups could not be stored after the session was issued, so the
		// sign-in was withdrawn. A deliberate, usually transient refusal: 503, a fixed
		// message, the cause only in the log.
		return http.StatusServiceUnavailable, "sso_group_reconcile_failed"
	case errors.Is(err, auth.ErrNetworkNotAllowed):
		// login refused because the peer IP is outside the deployment's network
		// allow-list (a deny-closed perimeter control over the login surface). 403 +
		// distinct code; the body never reveals the allow-list (no recon oracle).
		return http.StatusForbidden, "network_not_allowed"
	case errors.Is(err, auth.ErrStoredRestriction):
		// Rule 5: a control an administrator stored under Business that this build cannot
		// enforce refuses what it governs until an administrator lifts it or the edition is
		// installed. Its message (StoredRestrictionError.ClientMessage) says what is stored,
		// why, and the two ways out.
		return http.StatusForbidden, "stored_restriction"
	case errors.Is(err, auth.ErrLoginEnforcementComponentAbsent):
		// R5: the deployment recorded an enforcing build and has global/default login
		// enforcement configured, and THIS build cannot enforce it, so a new session is
		// refused deny-closed to everyone but an administrator (rule 5: the administrators
		// sign in to lift it). It is a deployment state the operator changes (an enforcing
		// build, a reduced posture, or host break-glass), never an edition or payment
		// prompt: 503 with a stable code and no posture detail. Invalid credentials still
		// answer 401 above, before any session is attempted.
		return http.StatusServiceUnavailable, "login_enforcement_unavailable"
	case errors.Is(err, auth.ErrLastSuperadmin):
		// deny-closed against total lockout — disabling the last ACTIVE
		// superadmin is refused. 409 (conflicts with the keep-one-active-superadmin
		// invariant); distinct code so the console explains it must keep/provision
		// another active superadmin first, not a generic authz denial.
		return http.StatusConflict, "last_superadmin"
	case errors.Is(err, auth.ErrNotSuperadmin):
		// the superadmin enable/disable surface was targeted at a non-superadmin
		// account (tenant members use the SCIM/onboarding lifecycle). 409, distinct
		// code so the console routes to the right surface.
		return http.StatusConflict, "not_superadmin"
	case errors.Is(err, auth.ErrGroupCycle):
		// S256: nesting a group under another would make it its own ancestor. 409
		// (conflicts with the acyclic-forest invariant); distinct code so the console
		// explains the chosen parent is already a descendant.
		return http.StatusConflict, "group_cycle"
	case errors.Is(err, auth.ErrGroupHasNestedGroups):
		// Removing a group other groups nest under would leave their parent edge
		// dangling. 409 conflict; the message says to move or remove them first.
		return http.StatusConflict, "conflict"
	case errors.Is(err, store.ErrWorkspaceCycle):
		// C4.4: placing a department under itself or one of its sub-departments
		// would make it its own ancestor. 409 like group_cycle; a distinct code so
		// the console says the chosen parent sits inside the department.
		return http.StatusConflict, "workspace_cycle"
	case errors.Is(err, auth.ErrGroupOriginReadOnly):
		return http.StatusForbidden, "group_origin_read_only"
	case errors.Is(err, auth.ErrGroupOriginAdopted):
		return http.StatusForbidden, "group_origin_adopted"
	case errors.Is(err, ErrRecordingConsentRequired):
		// the operator has not acknowledged the recording notice for this
		// privileged surface. Distinct code so the console can show the consent
		// dialog instead of a generic authz denial.
		return http.StatusForbidden, "recording_consent_required"
	case errors.Is(err, errRecordingUnavailable):
		// the session recorder could not gate/persist evidence. Privileged
		// surfaces are deny-closed without recording — 503, retryable.
		return http.StatusServiceUnavailable, "recording_unavailable"
	case errors.Is(err, errEntityAuthorizationUnavailable):
		// A concealed entity route could not establish its stored scope/existence.
		// Returning 404 would turn UNKNOWN into a false negative; returning 403 would
		// confuse evidence loss with a clean authorization denial. Retry deny-closed.
		return http.StatusServiceUnavailable, "entity_authorization_unavailable"
	case errors.Is(err, auth.ErrRouteUndecided):
		// ⛔ THE THIRD STATE OF RULE 5, AND IT IS NOT A DENIAL. The route decision could not be
		// established with fresh evidence: nobody said no. Serving it as 403 would confuse
		// "you may not" with "could not look" (two answers with different remedies), and serving
		// it as 404 would turn it into a statement about the row's EXISTENCE.
		//
		// ⛔ AND IT ANSWERS THE SAME WITH AND WITHOUT CONCEAL, on purpose. If a route that hides
		// existence answered an undecided differently, that undecided would itself be an
		// existence oracle: provoking it would tell "does not exist" from "you may not see it".
		// That is why this case comes BEFORE any read of the row.
		return http.StatusServiceUnavailable, "route_decision_unavailable"
	case errors.Is(err, auth.ErrRightsDataStale):
		// The freshness port refused a new sign-in or the administrative step-up: no
		// ceremony can help until the source refreshes the data, so it is not
		// step_up_required.
		return http.StatusForbidden, "rights_data_stale"
	case errors.Is(err, auth.ErrExposureNeedsStepUp):
		return http.StatusConflict, "exposure_requires_step_up"
	case errors.Is(err, auth.ErrAddressStrandsPasskeys):
		return http.StatusConflict, "address_strands_passkeys"
	case errors.Is(err, auth.ErrRightsDataUnavailable):
		// The freshness port did not answer: nobody said the data is stale. Asked before the
		// policy's own answer, which this one also matches.
		return http.StatusServiceUnavailable, "rights_data_unavailable"
	case errors.Is(err, auth.ErrStepUpPolicyUnavailable):
		// The step-up gate could not read the deployment's policy: it failed closed, and it
		// says why. Not step_up_required, whose remedy (a passkey or an authenticator code)
		// would send the person after the wrong cause; retryable, with Retry-After.
		return http.StatusServiceUnavailable, "policy_unavailable"
	case errors.Is(err, auth.ErrStepUpRequired):
		// the action demands a higher session assurance (AAL3). Distinct
		// code so the console can route the operator to the step-up ceremony
		// instead of a generic authz denial.
		return http.StatusForbidden, "step_up_required"
	case errors.Is(err, auth.ErrForeignDomain):
		// The address's domain is claimed by another organization's identity
		// provider. Checked before the address is looked up, so it reveals
		// configuration, never an account.
		return http.StatusConflict, "domain_claimed_elsewhere"
	case errors.Is(err, auth.ErrNotTenantGoverned):
		return http.StatusForbidden, "not_tenant_governed"
	case errors.Is(err, auth.ErrRetirementPending):
		return http.StatusConflict, "retirement_pending"
	case errors.Is(err, auth.ErrSSOAccount):
		// An initial password for a person who signs in through the organization's
		// single sign-on: nothing was written.
		return http.StatusConflict, "sso_account"
	case errors.Is(err, auth.ErrAccountHasOwnCredentials):
		// An initial password for a member whose account the organization does not
		// hold: nothing was written.
		return http.StatusConflict, "account_has_own_credentials"
	case errors.Is(err, auth.ErrAlreadyMember):
		// An initial password for a member whose account the organization holds:
		// onboarding resets no password; nothing was written.
		return http.StatusConflict, "already_member"
	case errors.Is(err, auth.ErrSelfRemoval):
		return http.StatusConflict, "cannot_remove_self"
	case errors.Is(err, auth.ErrOwnPassword):
		return http.StatusConflict, "cannot_reset_own_password"
	case errors.Is(err, auth.ErrSelfRoleChange):
		return http.StatusConflict, "cannot_change_own_role"
	case errors.Is(err, auth.ErrLastOwner):
		return http.StatusConflict, "last_owner"
	case errors.Is(err, auth.ErrInviteDeliveryUnavailable):
		return http.StatusConflict, "invite_delivery_unavailable"
	case errors.Is(err, auth.ErrRecoveryRequired):
		return http.StatusConflict, "recovery_required"
	case errors.Is(err, auth.ErrSubjectRetirementActive):
		return http.StatusConflict, "subject_retirement_active"
	case errors.Is(err, auth.ErrSubjectErasing):
		return http.StatusConflict, "subject_erasing"
	case errors.Is(err, auth.ErrSubjectErased):
		return http.StatusConflict, "subject_erased"
	case errors.Is(err, auth.ErrSubjectRetired):
		return http.StatusConflict, "subject_retired"
	case errors.Is(err, auth.ErrSessionScopeMismatch):
		// A session scoped to one tenant cannot change the account's
		// authenticators: they are account-wide.
		return http.StatusForbidden, "session_scope_mismatch"
	case errors.Is(err, auth.ErrWebAuthnVerification):
		// a WebAuthn/PIV ceremony failed verification. 403 (not 401: the
		// SESSION is still valid — only the elevation was refused).
		return http.StatusForbidden, "webauthn_verification_failed"
	case errors.Is(err, auth.ErrPIVVerification):
		return http.StatusForbidden, "piv_verification_failed"
	case errors.Is(err, auth.ErrWebAuthnRelyingParty):
		// The ceremony could not even be CONSTRUCTED: the address this console was
		// reached on cannot be a relying party, or the configured one was refused.
		// It used to fall through to default: and answer 500 "internal error",
		// which is the wrong shape twice — nothing internal is broken, and the
		// operator has something concrete to change.
		//
		// It sits in the 503 band and not the 501 band on purpose: the capability
		// is present in this build and is refused deny-closed by the deployment's
		// own configuration. And it is deliberately NOT the answer to a failed
		// ceremony: a bad signature, a replayed challenge or a declined prompt stay
		// ErrWebAuthnVerification and 403, because answering 503 to those would
		// tell a caller which half of their attempt was wrong.
		return http.StatusServiceUnavailable, "webauthn_relying_party_unusable"
	case errors.Is(err, auth.ErrPIVNotConfigured):
		// the PIV/CAC route is not configured on this deployment. 501 is
		// the honest-seam signal (the panel renders "backend pending").
		return http.StatusNotImplemented, "piv_not_configured"
	case errors.Is(err, auth.ErrNoWebAuthnCredential):
		return http.StatusBadRequest, "no_webauthn_credential"
	case errors.Is(err, auth.ErrLastWebAuthnCredential):
		return http.StatusConflict, "last_webauthn_credential"
	case errors.Is(err, store.ErrResidencyViolation):
		// a tenant pinned to another region was reached on this region-scoped
		// instance. Deny-closed, distinct code so a client/operator sees it is a
		// residency decision, not a generic authz denial.
		return http.StatusForbidden, "residency_violation"
	case errors.Is(err, store.ErrTenantNotInService):
		// The tenant's org row carries a status that is neither active nor suspended.
		// Locked like a suspension — the work must not run — but under its OWN code:
		// no commercial decision was recorded, and rendering it as one sends an
		// operator after a billing problem that does not exist.
		return http.StatusLocked, "tenant_not_in_service"
	case errors.Is(err, store.ErrDispositionHeld):
		return http.StatusLocked, "legal_hold"
	case errors.Is(err, store.ErrTenantSuspended):
		// the tenant's service has been withdrawn (orgs.status). 423 Locked,
		// matching the kill-switch posture already used in this codebase for "denied
		// because a stop is engaged" — NOT 403 (this is not an authorization
		// decision about the caller, whose credentials are perfectly valid) and NOT
		// 402 (the engine holds no commercial policy: WHY a tenant was suspended is
		// the control plane's business). The distinct code lets a console render
		// "your service is suspended" instead of a generic denial.
		return http.StatusLocked, "tenant_suspended"
	case errors.Is(err, errSetupRequired):
		return http.StatusConflict, "setup_required"
	case errors.Is(err, auth.ErrSetupComplete):
		return http.StatusConflict, "setup_complete"
	case errors.Is(err, secure.ErrSetupTokenUnreadable):
		//: not the caller's wrong token (403 forbidden) but a token file the
		// engine's account cannot read. Refused deny-closed until the operator fixes
		// the file, and setup accepts the token again with no restart: 503.
		return http.StatusServiceUnavailable, "setup_token_unreadable"
	case errors.Is(err, auth.ErrCoordinationUnavailable):
		// A decision that must serialize across the cluster refused because it
		// could not take its lock. NOTHING was written, so this is transient and
		// retryable — 503, not the 409 "setup_complete" next to it. Telling an
		// operator the work was already done when it was not would send them
		// hunting for state that does not exist.
		return http.StatusServiceUnavailable, "coordination_unavailable"
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrUnknownEntity):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, store.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, store.ErrNotLeader):
		// HA standby: a write reached a non-leader node (it should have been
		// drained by /readyz). 503 so the caller retries against the current leader —
		// a transient, retryable condition, not a client error.
		return http.StatusServiceUnavailable, "not_leader"
	case errors.Is(err, store.ErrAuditSpoolFull):
		// audit-spool policy: evidence integrity outranks write availability. Reads remain
		// serviceable, but governed actions fail deny-closed until the operator
		// restores spool capacity, so 503 describes an actionable transient state.
		return http.StatusServiceUnavailable, "audit_spool_full"
	case errors.Is(err, auth.ErrInvalidEmail):
		return http.StatusBadRequest, "invalid_email"
	case errors.Is(err, auth.ErrAccountExists):
		return http.StatusConflict, "conflict"
	case errors.Is(err, auth.ErrWeakPassword):
		return http.StatusBadRequest, "weak_password"
	case errors.Is(err, auth.ErrBadDisplayName):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, auth.ErrPasswordChangeRequired):
		return http.StatusForbidden, "password_change_required"
	case errors.Is(err, errRequestBodyTooLarge):
		return http.StatusRequestEntityTooLarge, "request_body_too_large"
	case errors.Is(err, auth.ErrInvalidRole), errors.Is(err, auth.ErrInvalidToken),
		errors.Is(err, store.ErrCursorWithSort), errors.Is(err, errBadRequest), errors.Is(err, errTenantRequired):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, store.ErrEnumerationNotAuthoritative):
		//. NOT an internal invariant violation, which is why it does not belong
		// in the arm below. The store answered CORRECTLY and ON PURPOSE: Made it
		// refuse to report an RLS-limited read as the whole estate, and `authoritative`
		// is derived from this deployment's CONFIGURATION, not from broken state
		// (sqlstore/system.go ListOrgsVisible). What is missing is an operator step:
		// a NOSUPERUSER BYPASSRLS role behind --admin-dsn.
		//
		// Falling through to `default:` made the FIRST BOOT fail mute. Measured against
		// Postgres 16 on 2026-08-08: POST /v1/setup answered 500
		// {"error":{"code":"internal","message":"internal error"}} while the sentence
		// naming the role file AND the flag — which the engine already writes
		// (sqlstore/system.go ListOrgs) and already warns about at boot (boot.go) —
		// stayed in the server log. That is precisely the failure the
		// addon_requires_license arm above exists to prevent: an operator told their
		// server is broken when in fact their deployment is incomplete.
		//
		// 501 rather than 503, because 503 promises a retry will help (RFC 9110
		// §15.6.4: a TEMPORARY inability that will likely be alleviated after a
		// delay) and this condition never self-heals — it takes a provisioned role
		// and a restart.
		//
		// The nearest 501 neighbors are sso_not_configured and piv_not_configured:
		// the capability is absent from this deployment. The 503 band is where an
		// OPERATION is refused deny-closed right now (not_leader, audit_spool_full).
		// That line is not perfectly clean and this comment should not pretend it is
		// — sso_unavailable and secret_store_unavailable are 503 for a missing
		// sealer, which is also a wiring gap that no retry fixes. The distinction
		// applied here is capability-absent (501) vs operation-refused (503), and
		// under it an unmakeable authoritative read is the former.
		return http.StatusNotImplemented, "cross_tenant_admin_pool_not_configured"
	case auth.CanceledByCaller(ctx, err):
		// The CALLER hung up before the handler could answer — most visibly while the
		// login throttle was holding an attempt. That is not a server fault: a 5xx here
		// would log an error, page an operator and count a client's disconnect against
		// the engine's own availability. 408 says what happened and stays in the client
		// band.
		//
		// It is asked of the request, not read from the error's type: an error that
		// names a cancellation under a caller who is still there is a dependency's or
		// the server's own (a child context it canceled, its Shutdown), and that
		// request falls through to what the rest of this table says of it, the 500 an
		// operator has to hear about or the store's own 503. Until 2026-11-14 this arm
		// was errors.Is(err, context.Canceled) and answered those 408 too.
		//
		// context.DeadlineExceeded deliberately does NOT share this arm. It is what
		// every context.WithTimeout budget in this tree produces, this mapper is shared
		// by REST, gRPC and module errors, and 4xx are outside the availability SLI and
		// the 5xx alert (docs/17-PRODUCTION-READINESS-SLO.md §1) — so a server budget
		// that expired would silently leave the error budget. It keeps the 500 it has
		// always had, through the default below.
		return http.StatusRequestTimeout, "request_abandoned"
	case errors.Is(err, audit.ErrCheckpointKeyUnavailable):
		// The ledger was read and its checkpoints were not: the key service did not give the
		// public half of the key that signs them. 503 and never a verdict: a healthy ledger
		// must not read as a corrupt one for as long as that service is away.
		return http.StatusServiceUnavailable, "checkpoint_key_unavailable"
	case errors.Is(err, store.ErrNoTenant), errors.Is(err, store.ErrReadOnly),
		errors.Is(err, store.ErrAppendOnly), errors.Is(err, store.ErrTenantViolation):
		// These are internal invariant violations, never a client's fault.
		return http.StatusInternalServerError, "internal"
	case errors.Is(err, store.ErrCommitOutcomeUnknown):
		// BEFORE ErrStoreUnavailable, and the order is the decision: sqlstore wraps
		// an unknown COMMIT as ErrCommitOutcomeUnknown OVER wrapUnavailableErr
		// (commitoutcome.go:105), so the chain carries both sentinels and errors.Is
		// finds both. The write MAY be durable, so the store_unavailable sentence
		// ("the request can be retried") is precisely the blind re-send this
		// sentinel exists to forbid (core/store errors.go). 503 with the
		// commit_outcome_unknown wire code modules/sessions already answers
		// (communication_http.go): same status, honest sentence, no safe-retry
		// promise. moduleErrorMessage deliberately has no entry for this code: the
		// work seam words an undetermined commit itself (HP-9/E9) — see
		// moduleerrors.go.
		return http.StatusServiceUnavailable, "commit_outcome_unknown"
	case errors.Is(err, store.ErrStoreUnavailable):
		// : the SQL backend could not be reached — a lost/refused
		// connection or a Postgres SQLSTATE class-08 "Connection Exception"
		// (sqlstore generic.go wrapUnavailableErr). Nothing was decided or written,
		// and the condition is transient, so it is 503 like not_leader (retryable)
		// and NOT 500, which blamed the server, counted against the 5xx SLI and
		// suppressed the client's retry the 503 asks for. The wire code matches the
		// one the finops module family already answers for this sentinel. These two
		// arms sit after every older arm on purpose: a chain an older arm already
		// answers (a canceled commit is 408, not 503) keeps its status, so only the
		// errors that fell through to the 500 default below change.
		return http.StatusServiceUnavailable, "store_unavailable"
	default:
		return http.StatusInternalServerError, "internal"
	}
}

// honestSeamMessage is the client-facing sentence for a DELIBERATE 5xx refusal —
// a capability this build does not carry (501) or one that is wired deny-closed
// (503). It is keyed on the CODE, which statusFor already curates, so it can never
// echo a wrapped error's text and therefore can never leak an internal detail.
//
// A code with no entry falls back to a humanized form of the code itself. That
// fallback is the point: the failure mode being closed here is "the operator is
// told `internal error` and has nothing to act on", and a new sentinel added
// tomorrow must not silently reintroduce it.
var honestSeamMessage = map[string]string{
	"policy_unavailable":               auth.StepUpPolicyUnavailableSentence,
	"rights_data_unavailable":          auth.RightsDataUnavailableSentence,
	"audit_export_unavailable":         "Audit export and external archive verification require Olivares AI Business. The signed ledger and dr backup remain available.",
	"audit_filter_unavailable":         "The tool and folder filters cannot be answered on this deployment: they need the sessions module and a store that can read its sessions.",
	"checkpoint_key_unavailable":       "The ledger's signed checkpoints could not be verified: the public half of the key that signs them (OLIVARES_LEDGER_SIGNER) could not be read from its key service. This is not a fault of the ledger. Check that the engine reaches the key service and is allowed to read the public key, then try again.",
	"activation_not_recorded":          "The change reached this server but could not be saved for the deployment, so the engine did not restart. Apply it again; if it fails again, check the engine log.",
	"activation_restart_unavailable":   "The change is saved, but this engine cannot restart itself. Restart the engine with its service manager to apply it.",
	"updates_unavailable":              "Updates from the console are not available on this engine. Run `olivares upgrade` on the server.",
	"update_restart_unavailable":       "The new version is installed, but this engine cannot restart itself. Restart the engine with its service manager to run it.",
	"modules_restart_unavailable":      "The module change is saved. It applies the next time the engine starts; no running session was stopped.",
	"sso_not_configured":               "SSO is not configured on this deployment.",
	"sso_group_reconcile_failed":       "Sign-in was refused because the groups your identity provider sent could not be saved. Try again; if it keeps failing, ask an administrator to check the engine log.",
	"sso_builder_unavailable":          "This build can store SSO configuration but has no provider builder to activate it.",
	"sso_unavailable":                  "SSO is unavailable: no secret sealer is wired, so an SSO secret cannot be sealed or opened.",
	"login_enforcement_unavailable":    "Sign-in is open only to administrators: this server stores a login posture (single sign-on or a network allow-list) that this build cannot enforce. Install Olivares AI Business, or an administrator lifts the stored posture (olivares governance restrictions lift login-posture).",
	"secret_store_key_mismatch":        "This server's secret store key does not match the key in effect for this store, so nothing was sealed. Restart it with the key the store's other servers use; `olivares doctor` says which key it reads.",
	"secret_store_unavailable":         "The runtime secret store cannot seal or open secrets on this server.",
	"source_roster_unavailable":        "The durable source roster is not wired on this deployment.",
	"connector_onboarding_unavailable": "Connector onboarding is not wired on this deployment.",
	"connector_unavailable":            "This connector is in the Olivares AI Business edition.",
	"notify_destinations_unavailable":  "Notification destinations are not wired on this deployment.",
	"reach_unavailable":                "The read of what a person reaches is not wired on this deployment.",
	"dr_unavailable":                   "Disaster-recovery operations are not wired on this deployment.",
	"workspace_contents_unavailable":   "Workspace contents are unavailable: no store registry is wired on this deployment, so the kinds a workspace holds cannot be listed.",
	"log_broker_unavailable":           "The log broker is not wired on this deployment.",
	"license_unavailable":              "License operations are not wired on this deployment.",
	"activation_unavailable":           "Activation is not wired on this deployment.",
	"organizations_unavailable":        "Managing several organizations requires an Olivares AI Enterprise contract. Stored data stays available for export.",
	"role_unavailable":                 "The member role is part of Olivares AI Business. A role already given keeps applying.",
	"departments_unavailable":          "Local groups, departments, filing a group in a workspace and nesting groups are in the Olivares AI Business edition. What is already stored stays readable and keeps applying.",
	"recording_unavailable":            "Session recording is not wired on this deployment.",
	"entity_authorization_unavailable": "Entity authorization evidence is temporarily unavailable.",
	"piv_not_configured":               "Privileged login (PIV) is not configured on this deployment.",
	// The sentence an operator gets when a passkey ceremony cannot be constructed
	// at the address they reached the console on. It names a remedy and stops
	// there: it promises no log line (the old draft did, and the line it pointed
	// at was never written), and it discloses neither the relying party that was
	// refused nor where it came from, because this text is served to any caller.
	//
	// "the verifier this build ships" is exact and not hedging: a single-label
	// name is refused by go-webauthn, not by the WebAuthn specification, and a
	// sentence that blamed the standard would send an operator to the wrong
	// document.
	"webauthn_relying_party_unusable": "Passkeys cannot be used at the address this console was reached on. A passkey relying party has to be a domain name that the verifier this build ships accepts: an IP address is not one, and neither is a single-label name. Reach the console by a dotted host name, or by localhost, and start the engine with that address declared in --public-url (or OLIVARES_PUBLIC_URL).",
	"not_leader":                      "This node is not the leader; retry against the leader.",
	"store_unavailable":               "The database is unreachable right now; the request can be retried.",
	"auth_busy":                       "This server is already checking as many passwords as it can at once. Try again in a moment.",
	// No promise that a retry is safe — that is the whole difference from
	// store_unavailable. The sentence says what is known (nothing was learned),
	// what may be true (the change may be durable) and what not to do.
	"commit_outcome_unknown": "Whether this change was applied is unknown: the outcome of the commit was not confirmed. It may be durable, so do not re-send automatically; repeat the operation under the same authority.",
	"audit_spool_full":       "The audit spool is full; the ledger is refusing writes deny-closed rather than dropping evidence.",
	//: the person at the setup screen needs the remedy, the operator needs the file
	// and the errno. The sentence carries no path (it is served before anyone signs in);
	// the log line writeError writes for it carries both.
	"setup_token_unreadable": "The engine cannot read its setup token file. Run `olivares first-boot --data-dir <data directory> --new-token` as root or as the engine's account to replace it, then use the new token; the engine log names the file and the reason.",
	// the ONE sentence a first-boot operator needs. It names the remedy in
	// full — which role, which command, which flag — because the alternative
	// measured on 2026-08-08 was "internal error" on POST /v1/setup with the remedy
	// sitting in a server log the person configuring the install is not reading.
	//
	// The command is quoted in a form that RUNS AS WRITTEN, and that is the second
	// lesson here rather than a detail. The first draft of this sentence offered
	// "deploy/postgres/01-app-role.sql, or `olivares db init --admin-role`", and the
	// external contrast showed that NEITHER provisions the role: that .sql file's
	// admin-role block is commented out end to end, and a bare --admin-role exits
	// with "flag needs an argument". A remedy that does not run is the same defect
	// as no remedy, one step further along — and the tests did not see it because
	// they asserted substrings, not executability. Measured working before landing.
	// THE REMEDY MUST NOT UNDO THE DEPLOYMENT IT IS REPAIRING, which is the third lesson on
	// this one line. The command above ran, and it was still wrong on the deployments that
	// took our own least-privilege advice: `db init` defaults --owner-role to EMPTY, meaning
	// "the app role owns the schema", and --database to "olivares", and it executes
	// `ALTER DATABASE <db> OWNER TO <owner>` (sqlstore/dbsetup.go:608). So on an estate
	// provisioned with the documented owner/app split, pasting the short form REASSIGNS THE
	// DATABASE to the application role and dissolves the split — from inside the error
	// message the operator reads while already in trouble, which is the worst place to put a
	// destructive default. The flags are named explicitly now, with the caution that they
	// must match what is deployed; a remedy that runs is necessary and is not sufficient.
	// SINCE 2026-10-02 THE REMEDY IS THE TENANT INVENTORY, not the admin role: db init installs it
	// on a database it provisions, and the install-only mode adds it to an existing one without
	// a new role or a new pool. The command quotes the two flags it cannot run without.
	"cross_tenant_admin_pool_not_configured": "This database cannot list every organization. Run `olivares db init --superuser-dsn <superuser DSN> --data-dir <data directory> --install-directory-inventory` and restart the engine.",
}

// humanisedCode turns a curated snake_case code into a sentence. It exists so a
// sentinel nobody added to honestSeamMessage still produces something an operator
// can act on, instead of falling back to "internal error".
func humanisedCode(code string) string {
	if code == "" {
		return "This capability is unavailable on this deployment."
	}
	words := strings.ReplaceAll(code, "_", " ")
	return strings.ToUpper(words[:1]) + words[1:] + "."
}

// clientSentence is the fixed message of a code below 500 whose sentinel's own text is
// not the answer: the license refusals' sentences (the module mapper's), the group-origin
// sentences, and the transport's sentence for a caller who left.
var clientSentence = map[string]string{
	"license_not_activated":   license.NotActivatedSentence,
	"license_not_renewed":     license.NotRenewedSentence,
	"license_renewal_refused": license.RenewalRefusedSentence,
	"group_origin_read_only":  "group is managed by another provisioner",
	"group_origin_adopted":    "group cannot change provisioner",
	"request_abandoned":       "request abandoned",
}

// clientMessage is the message of an answer below 500. Until 2026-11-16 that
// answer was err.Error(): every %w wrapper and errors.Join branch in it, so a refusal that
// wrapped a store's statement or the key custody's failure sent it to the client. The
// message is now one of, in order:
//
//   - the code's fixed sentence (clientSentence), or the edition refusal's own text;
//   - a refusal whose text is public by construction: the first error in the chain with a
//     ClientMessage method (auth.ClientError for a validation detail, a denial naming
//     its permission), when statusForRequest gives that error the same code. errors.As
//     walks from the outside in, so an outer refusal with its own ClientMessage keeps its
//     sentence over an AddonRequiredError beneath it; an outer refusal without one loses
//     its sentence to the inner one;
//   - for an add-on refusal, the sentence naming the add-on, the operation and the
//     edition that includes the add-on (AddonRefusalMessageIn);
//   - the public sentinel the code was chosen for: the first error of the chain that
//     wraps nothing and that statusForRequest answers with the same code by itself.
//     Its text is fixed when it is declared, so nothing a handler wrapped around or
//     beside it can reach the caller.
//
// The humanized code is the last resort, for a code that no leaf of the chain gives.
func clientMessage(ctx context.Context, err error, code string) string {
	if m, ok := clientSentence[code]; ok {
		return m
	}
	if code == "edition_required" {
		if refusal := editionRefusal(err); refusal != nil {
			return refusal.Error()
		}
	}
	var public interface {
		error
		ClientMessage() string
	}
	if errors.As(err, &public) {
		// Only for the code it was written for: a chain whose code another sentinel chose
		// answers that sentinel, so the message and the code agree. The add-on refusal
		// itself is answered below, with the sentence naming its edition.
		if _, c := statusForRequest(ctx, public); c == code {
			if _, bare := public.(*license.AddonRequiredError); !bare {
				return public.ClientMessage()
			}
		}
	}
	if edition, addon, operation, ok := addonRefusal(err); ok && code == "addon_requires_license" {
		return AddonRefusalMessageIn(edition, addon, operation)
	}
	if text, ok := codeSentinelText(ctx, err, code); ok {
		return text
	}
	return humanisedCode(code)
}

// codeSentinelText is the text of the first error in err's tree, depth first, that
// wraps nothing and that statusForRequest answers with code by itself.
func codeSentinelText(ctx context.Context, err error, code string) (string, bool) {
	switch e := err.(type) {
	case nil:
		return "", false
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			if text, ok := codeSentinelText(ctx, inner, code); ok {
				return text, true
			}
		}
		return "", false
	case interface{ Unwrap() error }:
		if inner := e.Unwrap(); inner != nil {
			return codeSentinelText(ctx, inner, code)
		}
	}
	if _, c := statusForRequest(ctx, err); c == code {
		return err.Error(), true
	}
	return "", false
}

// publicError is a refusal whose whole text is a sentence meant for the caller, written by
// the refusing site from constants and the caller's own input (a field it refused, a value
// out of range). It never carries another error. A handler that writes its own refusal
// sends it through refusalText; writeError answers it through clientMessage.
type publicError string

func (e publicError) Error() string         { return string(e) }
func (e publicError) ClientMessage() string { return string(e) }

// logRefusalCause logs, at DEBUG, the error a refusal below 500 did not send: the band
// writeError logs it at. It names the path and the request id, never the request itself;
// args adds the code and status where the caller has them.
func (s *Server) logRefusalCause(r *http.Request, err error, args ...any) {
	if s.log == nil {
		return
	}
	attrs := append([]any{"path", logPath(r.URL.Path), "request_id", requestID(r.Context()), "err", err}, args...)
	s.log.Debug("api: refusal cause withheld", attrs...)
}

// refusalText is the message of a refusal a handler writes itself (badRequest, forbidden,
// writeOAuthError): err's public text when an error in its chain is public by construction
// (ClientMessage: publicError, auth.ClientError), and otherwise fallback, the sentence the
// handler chose. What fallback replaced goes to the log, never to the client.
func (s *Server) refusalText(r *http.Request, err error, fallback string) string {
	var public interface{ ClientMessage() string }
	if errors.As(err, &public) {
		return public.ClientMessage()
	}
	s.logRefusalCause(r, err)
	return fallback
}

// sentinelText is refusalText for a handler that refuses for one of sentinels: without a
// public detail, the message is the text of the first sentinel err is, a sentence fixed
// when it was declared. What else err carries goes to the log.
func (s *Server) sentinelText(r *http.Request, err error, sentinels ...error) string {
	var public interface{ ClientMessage() string }
	if errors.As(err, &public) {
		return public.ClientMessage()
	}
	for _, sentinel := range sentinels {
		if errors.Is(err, sentinel) {
			if err != sentinel {
				s.logRefusalCause(r, err)
			}
			return sentinel.Error()
		}
	}
	s.logRefusalCause(r, err)
	return "request refused"
}

// writeError writes the mapped error as JSON.
//
// A GENUINE 500 logs the underlying error and returns a generic message, because
// an internal invariant violation has nothing safe or useful to say to a client.
//
// A 501 or a 503 is the opposite kind of event and used to be treated the same
// (2026-08-05): the condition was `status >= 500`, so all fifteen honest-seam and
// deny-closed branches of statusFor had their message replaced with "internal
// error" AND were logged as `api: request failed`. Measured — `auth: SSO not
// configured` reached the client as 501 `{"code":"sso_not_configured","message":
// "internal error"}` with an ERROR line behind it.
//
// Two consequences, both bad in a product whose whole posture is saying out loud
// what it will not do: the operator was told nothing actionable about a refusal
// the engine had made ON PURPOSE, and a deliberate deny-closed answer was logged
// at ERROR next to real faults, which is how operators learn to ignore the log.
func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrConsentRequired) {
		// Not an error: the one answer for an existing account that is not a
		// member, identical on every route.
		writeConsentRequired(w)
		return
	}
	status, code := statusForRequest(r.Context(), err)
	closedStatus := status == http.StatusServiceUnavailable ||
		(status >= http.StatusBadRequest && status < http.StatusInternalServerError && status != http.StatusRequestTimeout)
	if closedStatus && auth.DecisionAbandoned(r.Context()) {
		// The caller went away before the decision completed (e.g., entity lineage read
		// during storedEntityLineage). abandonedAnswer rewrites any closed answer to 408
		// request_abandoned; normalizing here prevents writeError from logging a spurious
		// 503 entity_authorization_unavailable refusal before the 408 leaves the wire.
		status, code = http.StatusRequestTimeout, "request_abandoned"
		w.Header().Del("Retry-After")
		w.Header().Del("WWW-Authenticate")
	}
	if code == "policy_unavailable" || code == "rights_data_unavailable" {
		// The read is bounded at a few seconds and the policy is cached for five, so a retry
		// after that much time reads it again.
		w.Header().Set("Retry-After", "5")
	}
	if code == "auth_busy" {
		w.Header().Set("Retry-After", "2")
	}
	if code == "license_not_activated" {
		// The module mapper's body (StoreErrorBody): the sentence and the activation command,
		// never the sentinel's own text.
		writeJSON(w, status, licenseStateRefusalBody(code, license.NotActivatedSentence, err))
		return
	}
	if code == "license_not_renewed" {
		writeJSON(w, status, licenseStateRefusalBody(code, license.NotRenewedSentence, err))
		return
	}
	if code == "license_renewal_refused" {
		writeJSON(w, status, licenseStateRefusalBody(code, license.RenewalRefusedSentence, err))
		return
	}
	if code == "edition_required" {
		// The route gate's body: the edition, the capability and the sentence naming the edition.
		writeJSON(w, status, EditionRefusalBody(editionRefusal(err)))
		return
	}
	if code == "request_abandoned" {
		// The caller left. The answer is the transport's sentence (abandoned.go), never the
		// error's text: under it are the store's statement and the transaction database/sql
		// ended, which are internals of the server. A cancellation or an ended transaction
		// alone logs nothing. A real fault that came with it (a custody or binding failure
		// joined with the ended transaction) is the server's, and is logged though nobody is
		// left to hear the answer: the cause, at WARN, without the caller's part of it.
		if fault := faultBesideEndedRequest(err); fault != nil {
			s.log.Warn("api: abandoned request met a fault", "code", code, "path", logPath(r.URL.Path),
				"request_id", requestID(r.Context()), "err", fault)
		}
		writeJSON(w, status, ErrorBody(code, abandonedSentence))
		return
	}
	var msg string
	switch {
	case status == http.StatusInternalServerError:
		s.log.Error("api: request failed", "err", err, "path", logPath(r.URL.Path), "request_id", requestID(r.Context()))
		msg = "internal error"
	case status > http.StatusInternalServerError:
		// Deliberate: not implemented here, or wired deny-closed. Never echo the
		// error's own text — it may be a wrapper carrying internals — but never
		// say "internal error" either.
		if m, ok := honestSeamMessage[code]; ok {
			msg = m
		} else {
			msg = humanisedCode(code)
		}
		// raised by the external contrast: 501 is HEURISTICALLY CACHEABLE
		// (RFC 9110 §15.6.2), and writeJSON sets no cache directives (render.go), so
		// nothing stopped a private cache from storing one of these. That is actively
		// harmful for this whole band and not merely untidy: every message here
		// describes a DEPLOYMENT STATE the operator is being told to go and change,
		// so the one response that must never be replayed is the one saying "not
		// configured" to someone who has just configured it. A shared cache is
		// already held off by Authorization (RFC 9111 §3.5); a private one was not.
		w.Header().Set("Cache-Control", "no-store")
		// The cause goes to the log, never to the client: for a wrapped refusal such
		// as setup_token_unreadable it is the only place the operator learns the
		// file and the errno.
		level, message := slog.LevelInfo, "api: refused by design"
		if code == "store_unavailable" && !auth.DecisionAbandoned(r.Context()) {
			// Not a refusal by design: the operator has to hear about a database
			// outage. The 503 would otherwise take the Info line above, and an
			// alert on Error (where an outage logged "api: request failed" before
			// it had its own code) would go quiet during one.
			level, message = slog.LevelError, "api: store unavailable"
		}
		if code == "checkpoint_key_unavailable" {
			level, message = slog.LevelWarn, "api: checkpoint key unavailable"
		}
		s.log.Log(r.Context(), level, message, "code", code, "status", status,
			"path", logPath(r.URL.Path), "request_id", requestID(r.Context()), "err", err)
	default:
		// Below 500: the message the code chose (clientMessage), never the chain's text,
		// which carries whatever failed under the sentinel. What was left out
		// goes to the log at DEBUG: this band logged nothing before, and a refusal is
		// not an event an operator is paged for.
		msg = clientMessage(r.Context(), err, code)
		if msg != err.Error() {
			s.logRefusalCause(r, err, "code", code, "status", status)
		}
	}
	if code == "domain_claimed" {
		writeJSON(w, status, domainClaimedBody(err, msg))
		return
	}
	var body errorBody
	body.Error.Code = code
	body.Error.Message = msg
	body.remedyCase = remedyCaseOf(err, code)
	if edition, addon, _, ok := addonRefusal(err); ok && code == "addon_requires_license" {
		// The edition that includes the refused add-on, and the add-on (StoreErrorBody's).
		body.Error.Edition, body.Error.Capability = edition, addon
	}
	writeJSON(w, status, body)
}

// badRequest is a small helper for malformed-input responses.
func (s *Server) badRequest(w http.ResponseWriter, r *http.Request, msg string) {
	var body errorBody
	body.Error.Code = "bad_request"
	body.Error.Message = msg
	_ = r
	writeJSON(w, http.StatusBadRequest, body)
}

// forbidden writes a 403 with a caller-supplied message (unlike errForbidden, which
// carries the generic "forbidden" text).
func (s *Server) forbidden(w http.ResponseWriter, r *http.Request, msg string) {
	var body errorBody
	body.Error.Code = "forbidden"
	body.Error.Message = msg
	_ = r
	writeJSON(w, http.StatusForbidden, body)
}
