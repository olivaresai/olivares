// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The provider-account surface, under /v1/m/sessions/provider-accounts.
//
// PERMISSION TIERS. read lists and gets accounts; write creates a managed home,
// adopts an existing profile or edits account metadata (a person's own account: its owner
// only); own-account write makes the caller's own account of a tool (POST
// /provider-accounts/mine), signs it in, and signs an account out (its owner, or an
// administrator of profiles). No admin tier is declared until a route requires it. Account
// tiers stay independent of profile and record tiers.
//
// A PERSON'S OWN ACCOUNT (owner_ref) is read whole by that person, and as metadata
// without its home by an administrator of profiles; for anyone else it does not exist
// (the same 404 as an unknown reference, and no row in a list).
//
// WHO DECIDES A READ. The list and the get are collection routes decided by the
// engine's own route door, which answers a human caller and a service caller
// alike (the same path the provider-record and provider-profile reads take); the
// rows are then read tenant-pinned through the module's data handle. No row port
// that refuses a human sits on this path.
//
// WHAT A WORKSPACE-CONFINED CALLER SEES: their own accounts, and no other. An account
// belongs to its tenant and to an execution environment, never to a workspace, so the
// profile row declares no workspace lineage; it declares its owner (owner_ref) instead.
// The data handle of a request made by a person placed in a department admits that
// table own-rows-only (store.ConfineWorkspaceFor): the list holds the
// person's own accounts, and a get of a shared account or of another person's answers
// 404, the same answer as a well-formed reference that does not exist. A malformed
// reference answers 404 before reading the data handle; that answer depends only on
// spelling, never on the tenant's accounts. Adoption and metadata edits are refused, at
// the route door when scoped grants are wired (a confined member holds no tenant-level
// write) and otherwise by the same data handle, which never writes a row that is not the
// caller's.
const (
	permAccountRead  auth.Permission = "sessions:account:read"
	permAccountWrite auth.Permission = "sessions:account:write"
	// permAccountOwn makes the caller's own account. Its verb is write, so the role tier
	// grants it with the session launch it serves (sessions:run:write).
	permAccountOwn auth.Permission = "sessions:own-account:write"
)

func providerAccountPermissions() []auth.Permission {
	return []auth.Permission{permAccountRead, permAccountWrite, permAccountOwn}
}

// providerAccountRoutes mounts the provider-account surface under /v1/m/sessions/.
func (m *Module) providerAccountRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/provider-accounts", permAccountRead, m.handleListProviderAccounts)
	reg.Handle("GET", "/provider-accounts/{ref}", permAccountRead, m.handleGetProviderAccount)
	reg.Handle("PATCH", "/provider-accounts/{ref}", permAccountWrite, m.handlePatchProviderAccountMetadata)
	reg.Handle("POST", "/provider-accounts", permAccountWrite, m.handleCreateProviderAccount)
	reg.Handle("GET", "/provider-accounts/mine", permAccountOwn, m.handleListOwnProviderAccounts)
	reg.Handle("POST", "/provider-accounts/mine", permAccountOwn, m.handleCreateOwnProviderAccount)
	reg.Handle("POST", "/provider-accounts/{ref}/claim", permAccountOwn, m.handleClaimProviderAccount)
	reg.Handle("POST", "/provider-accounts/{ref}/adopt", permAccountWrite, m.handleAdoptProviderAccount)
	reg.Handle("POST", "/provider-accounts/{ref}/sign-out", permAccountOwn, m.handleSignOutProviderAccount)
	m.providerAccountSignInRoutes(reg)
}

// providerAccountDTO is the ONLY shape a reader of an account sees.
//
// It carries no absolute path, for the reason the profile's normal view carries
// none: a home path names a directory on a node, and the configuration read of the
// profile is the one authorized place it is shown. The audit event of each act
// records the path for the ledger.
type providerAccountDTO struct {
	// AccountRef is the profile's own ppf_ reference; an account has no second id.
	AccountRef     string `json:"account_ref"`
	Name           string `json:"name"`
	DisplayName    string `json:"display_name,omitempty"`
	Accent         string `json:"accent,omitempty"`
	Driver         string `json:"driver"`
	EnvironmentRef string `json:"environment_ref"`
	State          string `json:"state"`
	HomeMode       string `json:"home_mode"`
	HomeGeneration int64  `json:"home_generation"`
	// HomeRelative is the home under the accounts root. An adopted home lives
	// wherever the operator keeps it, so it has none and this is empty.
	HomeRelative string `json:"home_relative"`
	// IsolationLevel is always stated: shared or dedicated, never inferred.
	IsolationLevel string `json:"isolation_level"`
	// OwnerID is the account id of the person whose own login this is; absent for an
	// account nobody owns.
	OwnerID           string `json:"owner_id,omitempty"`
	OSUser            string `json:"os_user,omitempty"`
	ReleaseRef        string `json:"release_ref,omitempty"`
	PendingRelease    string `json:"pending_release,omitempty"`
	AuthSource        string `json:"auth_source"`
	ProviderRecordRef string `json:"provider_record_ref,omitempty"`
	// ProviderKind, ProviderName and ProviderState: the provider this account runs on and, for a
	// registered one, whether it is active, disabled or revoked (account_provider.go).
	ProviderKind  string `json:"provider_kind,omitempty"`
	ProviderName  string `json:"provider_name,omitempty"`
	ProviderState string `json:"provider_state,omitempty"`
	// SessionEgressHosts are the hosts an administrator declared this account's
	// confined sessions may reach beside their provider.
	SessionEgressHosts []string `json:"session_egress_hosts,omitempty"`
	// SessionDevices are the named device allowances declared on the account's profile.
	SessionDevices []SessionDevice `json:"session_devices,omitempty"`
	// AutoCompactWindow is the Claude Code auto-compact window declared on the account's
	// profile, in tokens; absent when none is declared.
	AutoCompactWindow int `json:"auto_compact_window,omitempty"`
	// LaunchArgs are the extra launch arguments declared on the account's profile, each
	// on the engine's allow-list for the tool; absent when none are declared.
	LaunchArgs []string `json:"launch_args,omitempty"`
	// LaunchEnv are the extra environment variables declared on the account's profile,
	// each on the engine's allow-list for the tool; absent when none are declared.
	LaunchEnv map[string]string `json:"launch_env,omitempty"`
	// IdleCompactMinutes is the idle window declared on the account's profile; absent
	// when none is declared.
	IdleCompactMinutes int `json:"idle_compact_minutes,omitempty"`
	// DefaultModel and DefaultEffort are what a new session of the account's profile
	// starts on when its launch names none; absent when none is declared.
	DefaultModel  string `json:"default_model,omitempty"`
	DefaultEffort string `json:"default_effort,omitempty"`
	// ConfigDir is the profile's configuration directory (the tool's own config home),
	// carried for the profile's owner and for superadmins only (accountDTOFor).
	ConfigDir string `json:"config_dir,omitempty"`
	// Identity is who the vendor says is signed in, and IdentitySource says where
	// that came from. Nothing asks the vendor yet, so the source is "none" and the
	// identity is empty rather than guessed.
	Identity       string `json:"identity"`
	IdentitySource string `json:"identity_source"`
	// LoginPresent is whether the account's home holds its tool's own login, by the file the
	// tool keeps it in: looked for, never opened, and no tool is run, so the vendor may no
	// longer accept it. Absent when that is not known, and for an account that runs on a
	// provider key, that is turned off or whose home is on another node.
	LoginPresent *bool `json:"login_present,omitempty"`
	// LastLoginAt is when the tool last confirmed this account's sign-in through the
	// product (RecordAccountSignIn); absent when it never did, never a guessed time.
	LastLoginAt string `json:"last_login_at,omitempty"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	// Plan is the plan the account's tool reported, raw ("max", "promax"). It is absent when
	// the tool named none.
	Plan string `json:"plan,omitempty"`
	// Usage is the latest utilization and credits the account's tool reported
	// (provider_account_own_usage.go). It is absent when the tool reported none.
	Usage []accountUsageDTO `json:"usage,omitempty"`
	// SeatNeededBy is who this subscription was assigned to before the upgrade kept it to one
	// person: each needs a seat of their own. Absent for every other account.
	SeatNeededBy []SeatSubject `json:"seat_needed_by,omitempty"`
}

// accountIdentityNone is the identity source of an account whose vendor was not
// asked who is signed in.
const accountIdentityNone = "none"

// createOwnProviderAccountRequest names the tool, and for another profile of it its name and
// retry key; the home is the server's, and the owner is the caller.
type createOwnProviderAccountRequest struct {
	Driver string `json:"driver"`
	// NewProfile adds another profile of the tool, owned by the caller, with a home of its
	// own (a person may keep several profiles of one tool). Absent or false,
	// the request answers the caller's own account of the tool, made on the first ask.
	NewProfile bool `json:"new_profile"`
	// Name is the new profile's name; empty asks the engine for the next free one. Only
	// with new_profile.
	Name string `json:"name"`
	// IdempotencyKey makes a retry of the same new profile answer it again. Only with
	// new_profile.
	IdempotencyKey string `json:"idempotency_key"`
}

func toProviderAccountDTO(a ProviderAccount) providerAccountDTO {
	return providerAccountDTO{
		AccountRef: a.Ref, Name: a.Name, DisplayName: a.DisplayName, Accent: a.Accent, Driver: a.Driver, EnvironmentRef: a.EnvironmentRef,
		State: a.State, HomeMode: a.HomeMode, HomeGeneration: a.HomeGeneration,
		HomeRelative:   accountHomeRelative(a),
		IsolationLevel: a.IsolationLevel, OwnerID: a.OwnerRef, OSUser: a.OSUser,
		ReleaseRef: a.ReleaseRef, PendingRelease: a.PendingRelease,
		AuthSource: a.AuthSource, ProviderRecordRef: a.ProviderRecordRef, SessionEgressHosts: a.SessionEgressHosts, SessionDevices: a.SessionDevices, AutoCompactWindow: a.AutoCompactWindow,
		LaunchArgs:         a.LaunchArgs,
		LaunchEnv:          a.LaunchEnv,
		IdleCompactMinutes: a.IdleCompactMinutes,
		DefaultModel:       a.DefaultModel,
		DefaultEffort:      a.DefaultEffort,
		IdentitySource:     accountIdentityNone, LastLoginAt: a.SignedInAt, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		SeatNeededBy: a.SeatNeededBy,
	}
}

// handleListProviderAccounts lists the tenant's named provider accounts, optionally narrowed by environment, driver and state; a profile nobody has named is never listed.
func (m *Module) handleListProviderAccounts(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	query := r.URL.Query()
	filter := ProviderAccountFilter{
		EnvironmentRef: strings.TrimSpace(query.Get("environment")),
		Driver:         strings.TrimSpace(query.Get("driver")),
		State:          strings.TrimSpace(query.Get("state")),
	}
	allow := m.mayListAccount(r.Context(), mc)
	accounts, page, err := listVisibleBy(m, listQuery(r),
		func(q model.Query) ([]ProviderAccount, model.Page, error) {
			return m.ListProviderAccounts(r.Context(), mc.Tenant, filter, q)
		},
		func(a ProviderAccount) error { return allow(a.ProviderProfile) })
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := listResponse[providerAccountDTO]{Items: make([]providerAccountDTO, 0, len(accounts))}
	for _, a := range accounts {
		out.Items = append(out.Items, m.accountDTOWithUsage(r.Context(), mc, a, false))
	}
	out.Cursor, out.HasMore = page.Cursor, page.HasMore
	writeJSON(w, http.StatusOK, out)
}

// handleListOwnProviderAccounts lists the caller's own provider accounts, in every state and each whole; nobody else's and none that nobody owns (a shared provider is its administrator's).
func (m *Module) handleListOwnProviderAccounts(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	owner := auth.PersonRefOf(mc.Principal).User
	if owner == "" {
		writeRunErr(w, r, forbiddenErr("only a signed-in person has accounts of their own"))
		return
	}
	accounts, page, err := listVisibleBy(m, listQuery(r),
		func(q model.Query) ([]ProviderAccount, model.Page, error) {
			return m.ListProviderAccounts(r.Context(), mc.Tenant, ProviderAccountFilter{}, q)
		},
		func(a ProviderAccount) error {
			if a.OwnerRef != owner {
				return ErrProfileNotAssigned
			}
			return nil
		})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := listResponse[providerAccountDTO]{Items: make([]providerAccountDTO, 0, len(accounts))}
	for _, a := range accounts {
		out.Items = append(out.Items, m.accountDTOWithUsage(r.Context(), mc, a, false))
	}
	out.Cursor, out.HasMore = page.Cursor, page.HasMore
	writeJSON(w, http.StatusOK, out)
}

// handleGetProviderAccount returns one provider account by its reference, without its paths; a profile nobody has named is not an account and answers not found.
func (m *Module) handleGetProviderAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := m.requireAccountAccess(r.Context(), mc, chi.URLParam(r, "ref")); err != nil {
		writeRunErr(w, r, err)
		return
	}
	account, err := m.GetProviderAccount(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m.accountDTOWithUsage(r.Context(), mc, account, true))
}

// accountDTOWithUsage is accountDTOFor with the account's usage and plan, which are read
// for its owner only when the account is a person's own.
func (m *Module) accountDTOWithUsage(ctx context.Context, mc api.ModuleContext, a ProviderAccount, wait bool) providerAccountDTO {
	dto := m.accountDTOFor(ctx, mc, a)
	if ownerRefuses(a.ProviderProfile, mc.Principal) != nil {
		return dto
	}
	return m.withUsage(ctx, a, dto, wait)
}

// accountDTOFor is the account as the caller may read it: another person's own account,
// which only an administrator reaches here, carries no home. The configuration directory
// follows seesConfigDir.
func (m *Module) accountDTOFor(ctx context.Context, mc api.ModuleContext, a ProviderAccount) providerAccountDTO {
	dto := m.accountDTO(ctx, a)
	if ownerRefuses(a.ProviderProfile, mc.Principal) != nil {
		dto.HomeRelative = ""
	}
	if seesConfigDir(a.ProviderProfile, mc.Principal) {
		dto.ConfigDir = a.ConfigHome
	}
	return dto
}

// seesConfigDir is the one rule for every read of a profile's configuration directory and
// homes: when a person owns the profile, only its owner sees them — never
// a profile administrator or a superadmin. A profile nobody owns shows them to superadmins only.
func seesConfigDir(prof ProviderProfile, p auth.Principal) bool {
	if prof.OwnerRef != "" {
		return auth.PersonRefOf(p).User == prof.OwnerRef
	}
	return superadminUser(p)
}

// superadminUser is a person with the superadmin flag; a token or service never is one here.
func superadminUser(p auth.Principal) bool {
	return p.Kind == auth.KindUser && p.Superadmin
}

// handleCreateOwnProviderAccount makes the caller's own account of a tool, with its home built on this node, or answers the one the caller already has (200); with new_profile it adds another profile of the tool, owned by the caller (201, a retry included). Nobody can make or name an account for another person here.
func (m *Module) handleCreateOwnProviderAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body createOwnProviderAccountRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if !body.NewProfile && (body.Name != "" || body.IdempotencyKey != "") {
		writeJSON(w, http.StatusBadRequest, errorBody("name and idempotency_key name a new profile: send them with new_profile"))
		return
	}
	if err := m.requireOwnTool(r.Context(), mc, body.Driver); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if body.NewProfile {
		if body.IdempotencyKey == "" {
			body.IdempotencyKey = string(model.NewID())
		}
		if validAccountRetryKey(body.IdempotencyKey) {
			w.Header().Set("Idempotency-Key", body.IdempotencyKey)
		}
		account, err := m.CreateAnotherOwnProviderAccount(withRequestStanding(r.Context(), mc.Standing), mc.Principal, mc.Tenant, body.Driver, body.Name, body.IdempotencyKey)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, m.accountDTO(r.Context(), account))
		return
	}
	account, created, err := m.CreateOwnProviderAccount(withRequestStanding(r.Context(), mc.Standing), mc.Principal, mc.Tenant, body.Driver)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, m.accountDTO(r.Context(), account))
}
