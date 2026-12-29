// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Permission tiers for the provider-profile plane (B1), declared through the
// module catalog like every other tier here. read: list/get profiles and
// bindings; write: create profiles, rename/disable/enable them, create bindings;
// admin: retire a profile, read its configuration (the paths) and revoke a
// binding. Creating a binding ADDITIONALLY requires whatever the composition port
// demands to administer the source — for the global roster, the deployment-wide
// admin the console's source CRUD already requires. A client-side selector or a
// path in a request is never authorization.
const (
	permProfileRead  auth.Permission = "sessions:profile:read"
	permProfileWrite auth.Permission = "sessions:profile:write"
	permProfileAdmin auth.Permission = "sessions:profile:admin"

	permProfileBindingRead  auth.Permission = "sessions:profile-binding:read"
	permProfileBindingWrite auth.Permission = "sessions:profile-binding:write"
	permProfileBindingAdmin auth.Permission = "sessions:profile-binding:admin"
)

func providerProfilePermissions() []auth.Permission {
	out := []auth.Permission{
		permProfileRead, permProfileWrite, permProfileAdmin,
		permProfileBindingRead, permProfileBindingWrite, permProfileBindingAdmin,
	}
	// The provider-RECORD tiers travel with the profile tiers because they are
	// declared as one plane, and a role that can administer profiles is not thereby
	// allowed to register credentials — the tiers stay independent. The ACCOUNT
	// tiers travel here for the same reason and stay independent in the same way.
	out = append(out, providerAccountPermissions()...)
	return append(out, providerRecordPermissions()...)
}

// providerProfileRoutes mounts the B1 administration surface under /v1/m/sessions/.
func (m *Module) providerProfileRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/provider-profiles", permProfileRead, m.handleListProfiles)
	reg.Handle("POST", "/provider-profiles", permProfileWrite, m.handleCreateProfile)
	// ONE rule for which profile a new session uses (provider_profile_resolve.go):
	// the console and the CLI both ask it instead of each keeping its own.
	reg.Handle("GET", "/provider-profiles/resolve", permProfileRead, m.handlePreviewProfile)
	reg.Handle("GET", "/provider-profiles/readiness", permProfileRead, m.handleToolsReadiness)
	reg.Handle("POST", "/provider-profiles/resolve", permProfileWrite, m.handleResolveProfile)
	reg.Handle("GET", "/provider-profiles/{ref}", permProfileRead, m.handleGetProfile)
	reg.Handle("PATCH", "/provider-profiles/{ref}", permProfileWrite, m.handlePatchProfile)
	reg.Handle("POST", "/provider-profiles/{ref}/retire", permProfileAdmin, m.handleRetireProfile)
	// A person's own profile's configuration is readable by its owner under profile:read;
	// a profile nobody owns still requires profile:admin inside handleProfileConfiguration.
	reg.Handle("GET", "/provider-profiles/{ref}/configuration", permProfileRead, m.handleProfileConfiguration)
	// The requirements read of ONE profile, under the profile READ permission: it
	// explains the same profile the read above returns and grants nothing the read
	// does not. It is deliberately not under profile:admin — it exposes no path —
	// and deliberately not under run:write — it creates nothing.
	reg.Handle("GET", "/provider-profiles/{ref}/launch-readiness", permProfileRead, m.handleProfileLaunchReadiness)
	// HC1: the official CLI candidates observed for the same profile, under the same
	// read permission. Advisory codes only (host_tools.go).
	reg.Handle("GET", "/provider-profiles/{ref}/host-tools", permProfileRead, m.handleProfileHostTools)
	reg.Handle("GET", "/provider-profiles/{ref}/models", permProfileRead, m.handleProfileModelCatalog)
	reg.Handle("GET", "/provider-source-bindings", permProfileBindingRead, m.handleListBindings)
	reg.Handle("POST", "/provider-source-bindings", permProfileBindingWrite, m.handleCreateBinding)
	reg.Handle("GET", "/provider-source-bindings/{ref}", permProfileBindingRead, m.handleGetBinding)
	reg.Handle("POST", "/provider-source-bindings/{ref}/revoke", permProfileBindingAdmin, m.handleRevokeBinding)
	m.providerRecordRoutes(reg)
	m.providerAccountRoutes(reg)
	m.engineKeyRoutes(reg)
}

// providerProfileDTO is the NORMAL view of a profile: references and labels.
// It deliberately carries no path — those belong to the authorized configuration
// read — and no credential value ever.
type providerProfileDTO struct {
	MaxDataClass   string `json:"max_data_class"`
	ProfileRef     string `json:"profile_ref"`
	Driver         string `json:"driver"`
	EnvironmentRef string `json:"environment_ref"`
	DisplayName    string `json:"display_name,omitempty"`
	Accent         string `json:"accent,omitempty"`
	// AccountName is the account name the profile carries (`claude`, `claude-b`),
	// so a picker can offer profiles by name. A profile nobody has named omits it.
	AccountName string `json:"account_name,omitempty"`
	State       string `json:"state"`
	// LocalEnvironment reports whether the profile belongs to THIS node's
	// execution environment; a foreign profile is shown as such and never
	// launched here.
	LocalEnvironment bool `json:"local_environment"`
	// ServerUserLogin marks an own-login profile that points at this server's user
	// login (the engine user's own ~/.claude and the like, the homes profiles were
	// given before first-hour check) and may not run there. It is not launched; sign in again to
	// use a product login.
	ServerUserLogin bool `json:"server_user_login,omitempty"`
	// Operable is the LEGACY enablement flag, preserved with its exact meaning and
	// its exact computation: local, active, a driver this runtime has REGISTERED,
	// and — for a driver that needs one — an authorized authentication source. A
	// profile whose driver has no registered runner here is honestly false.
	//
	// ⛔ IT IS NOT A LAUNCH GUARANTEE, AND THIS COMMENT USED TO SAY IT WAS
	// ("whether this node could launch the profile right now"). Measured on a clean
	// engine: a local, active Claude profile with real homes and NO wired inference
	// credential source reports operable=true, and its launch is refused. The four
	// terms above are all it checks — it does not look at the Runner (driverOperable
	// answers true for the historical Claude path without one), at the executable,
	// at the homes still resolving, at the credential wiring, at the transport or at
	// the isolation. A console that renders it as "Launchable" is asserting a
	// verdict nobody computed, which is exactly the defect the launch-readiness read
	// (launch_readiness.go) exists to correct.
	//
	// It is KEPT rather than redefined on purpose: narrowing it to "driver AND a
	// global credential source" would report false for every account-home profile
	// that needs no injected key, and would mix a stream-json requirement into a
	// remote-control selection. Retiring the field is its own contract change.
	Operable bool `json:"operable"`
	// SeatNeededBy is who a subscription seat was assigned to before the upgrade kept it to
	// one person: each needs a seat of their own. Absent for every other profile.
	SeatNeededBy []SeatSubject `json:"seat_needed_by,omitempty"`
	// AuthSource is the AUTHORIZED authentication source ("" = none authorized,
	// which refuses every launch whose driver requires one). It is an
	// authorization, never a credential and never a path.
	AuthSource string `json:"auth_source,omitempty"`
	// ProviderRecordRef names the registered provider this profile's managed
	// launches use ("" = none; AuthSource still governs launch authentication).
	// It is a reference: no key, no hint, no endpoint.
	ProviderRecordRef string `json:"provider_record_ref,omitempty"`
	// ProviderKind and ProviderName are the provider this account runs on, as the engine
	// knows it (account_provider.go): the registered provider's kind and name when one is
	// bound, else the kind of the service the tool signs in at. Absent when unknown.
	ProviderKind string `json:"provider_kind,omitempty"`
	ProviderName string `json:"provider_name,omitempty"`
	// ProviderState is the state of the registered provider this profile is bound to (active,
	// disabled or revoked): a start on one that is not active is refused, whatever State says.
	// Absent when none is bound, and when the record cannot be read.
	ProviderState string `json:"provider_state,omitempty"`
	// SessionTools is the DECLARED tool surface every session under this profile
	// gets, and SessionToolsDeclared is whether the operator declared one at all.
	// Undeclared launches the tool's default surface and declared-empty launches
	// none, so the two are separate fields rather than an empty list for both.
	SessionTools         []string `json:"session_tools,omitempty"`
	SessionToolsDeclared bool     `json:"session_tools_declared"`
	// SessionPermissionMode is the declared permission mode ("" = none declared).
	SessionPermissionMode string            `json:"session_permission_mode,omitempty"`
	SessionWorkGrant      *SessionWorkGrant `json:"session_work_grant,omitempty"`
	// SessionPrograms, SessionRegistries and SessionEgressHosts are the declared
	// programs, package registries and egress hosts (provider_profile_packages.go):
	// names and URLs, never a token.
	SessionPrograms    []string          `json:"session_programs,omitempty"`
	SessionRegistries  []SessionRegistry `json:"session_registries,omitempty"`
	SessionEgressHosts []string          `json:"session_egress_hosts,omitempty"`
	// SessionDevices are the declared named device allowances (provider_profile_devices.go).
	SessionDevices []SessionDevice `json:"session_devices,omitempty"`
	// AutoCompactWindow is the declared Claude Code auto-compact window in tokens;
	// absent when the profile declares none and the tool compacts at its own default.
	AutoCompactWindow int `json:"auto_compact_window,omitempty"`
	// LaunchArgs are the extra launch arguments on the engine's allow-list for the tool;
	// absent when the profile declares none. The binary path, a host path, is only on
	// the configuration read.
	LaunchArgs []string `json:"launch_args,omitempty"`
	// LaunchEnv are the extra environment variables on the engine's allow-list for the
	// tool; absent when the profile declares none.
	LaunchEnv map[string]string `json:"launch_env,omitempty"`
	// IdleCompactMinutes is the idle window after which a Claude Code session's next turn
	// is preceded by /compact; absent when none is declared.
	IdleCompactMinutes int `json:"idle_compact_minutes,omitempty"`
	// DefaultModel and DefaultEffort are what a new session of the profile starts on when
	// its launch names none; absent when the profile declares none.
	DefaultModel  string `json:"default_model,omitempty"`
	DefaultEffort string `json:"default_effort,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
	RetiredAt     string `json:"retired_at,omitempty"`
}

// providerProfileConfigurationDTO is the authorized configuration read: the
// canonical homes as stored. Still no credential value.
type providerProfileConfigurationDTO struct {
	ProfileRef     string `json:"profile_ref"`
	Driver         string `json:"driver"`
	EnvironmentRef string `json:"environment_ref"`
	ConfigHome     string `json:"config_home,omitempty"`
	UserHome       string `json:"user_home,omitempty"`
	State          string `json:"state"`
	AuthSource     string `json:"auth_source,omitempty"`
	// BinaryPath is the executable a superadmin chose from the engine's detection;
	// absent when the node's own resolution runs.
	BinaryPath string `json:"binary_path,omitempty"`
}

type createProfileRequest struct {
	MaxDataClass   string `json:"max_data_class"`
	Driver         string `json:"driver"`
	ConfigHome     string `json:"config_home"`
	UserHome       string `json:"user_home"`
	DisplayName    string `json:"display_name"`
	EnvironmentRef string `json:"environment_ref"`
	// AuthSource authorizes HOW this profile's child obtains its provider
	// identity: provider_account_home or managed_injection. Empty authorizes
	// neither, which is a refusal for every driver that needs one.
	AuthSource string `json:"auth_source"`
	// ProviderRecordRef optionally binds the new profile to a registered provider
	// in the same authorized call, so deploying an agent is one step.
	ProviderRecordRef string `json:"provider_record_ref"`
	// SessionTools declares the tool surface sessions under this profile get. A
	// missing or null field selects the tool's default surface; `[]` disables all
	// built-in tools. The pointer keeps those choices distinct over JSON.
	SessionTools *[]string `json:"session_tools"`
	// SessionPermissionMode declares the permission mode those sessions run under.
	SessionPermissionMode string          `json:"session_permission_mode"`
	SessionWorkGrant      json.RawMessage `json:"session_work_grant"`
	// SessionPrograms, SessionRegistries and SessionEgressHosts declare the
	// installed programs, the package registries and the hosts sessions under
	// this profile get.
	SessionPrograms    []string          `json:"session_programs"`
	SessionRegistries  []SessionRegistry `json:"session_registries"`
	SessionEgressHosts []string          `json:"session_egress_hosts"`
	// SessionDevices declares the named device allowances sessions under this profile get.
	SessionDevices []SessionDevice `json:"session_devices"`
}

// patchProfileRequest is the only post-creation mutation: a label and/or an
// active↔disabled transition. Retirement has its own admin route; driver,
// environment and homes are not here because they are not mutable.
type patchProfileRequest struct {
	MaxDataClass *string `json:"max_data_class"`
	DisplayName  *string `json:"display_name"`
	State        *string `json:"state"`
	// AuthSource re-authorizes (or withdraws, with "") the authentication source.
	// It is not identity, so it does not create a new profile id; a LIVE child
	// keeps the source its own launch was authorized under.
	AuthSource *string `json:"auth_source"`
	// ProviderRecordRef binds (or unbinds, with "") the registered provider this
	// profile's managed launches use. A LIVE child keeps the one its own launch
	// resolved.
	ProviderRecordRef *string `json:"provider_record_ref"`
	// SessionTools re-declares the tool surface; an empty list disables all
	// built-in tools. A missing or null JSON field leaves the declaration unchanged.
	SessionTools *[]string `json:"session_tools"`
	// SessionPermissionMode re-declares the permission mode; "" withdraws it.
	SessionPermissionMode *string         `json:"session_permission_mode"`
	SessionWorkGrant      json.RawMessage `json:"session_work_grant"`
	// SessionPrograms, SessionRegistries and SessionEgressHosts re-declare them;
	// `[]` withdraws the declaration and a missing or null field leaves it unchanged.
	SessionPrograms    *[]string          `json:"session_programs"`
	SessionRegistries  *[]SessionRegistry `json:"session_registries"`
	SessionEgressHosts *[]string          `json:"session_egress_hosts"`
	// SessionDevices re-declares the device allowances; [] withdraws them and a missing or
	// null field leaves them unchanged.
	SessionDevices *[]SessionDevice `json:"session_devices"`
	// AutoCompactWindow declares Claude Code's auto-compact window in tokens (100000 to
	// 1000000); 0 withdraws it and a missing or null field leaves it unchanged.
	AutoCompactWindow *int `json:"auto_compact_window"`
	// BinaryPath chooses, as a superadmin, one of the executables the engine detected for
	// the tool; "" withdraws the choice. LaunchArgs re-declares the extra launch arguments
	// on the tool's allow-list; [] withdraws them. Missing or null leaves either unchanged.
	BinaryPath *string   `json:"binary_path"`
	LaunchArgs *[]string `json:"launch_args"`
	// LaunchEnv re-declares the extra environment variables on the tool's allow-list; {}
	// withdraws them. Missing or null leaves them unchanged.
	LaunchEnv *map[string]string `json:"launch_env"`
	// IdleCompactMinutes declares the idle window in minutes (1 to 1440); 0 withdraws it
	// and a missing or null field leaves it unchanged.
	IdleCompactMinutes *int `json:"idle_compact_minutes"`
	// DefaultModel and DefaultEffort declare the model and effort a new session of the
	// profile starts on when its launch names none; "" withdraws one and a missing or
	// null field leaves it unchanged.
	DefaultModel  *string `json:"default_model"`
	DefaultEffort *string `json:"default_effort"`
}

type providerBindingDTO struct {
	BindingRef     string `json:"binding_ref"`
	SourceID       string `json:"source_id"`
	SourceRevision int64  `json:"source_revision"`
	SourceName     string `json:"source_name,omitempty"`
	EnvironmentRef string `json:"environment_ref"`
	SelectorKey    string `json:"selector_key"`
	ProfileRef     string `json:"profile_ref"`
	Driver         string `json:"driver"`
	State          string `json:"state"`
	BoundAt        string `json:"bound_at"`
	RevokedAt      string `json:"revoked_at,omitempty"`
}

type createBindingRequest struct {
	SourceID       string `json:"source_id"`
	SourceRevision int64  `json:"source_revision"`
	ProfileRef     string `json:"profile_ref"`
}

func (m *Module) toProfileDTO(p ProviderProfile) providerProfileDTO {
	local := m.rt.environmentRef != "" && p.EnvironmentRef == m.rt.environmentRef
	grant, _ := decodeProfileWorkGrant(p.SessionWorkGrant)
	return providerProfileDTO{
		ProfileRef: p.Ref, Driver: p.Driver, EnvironmentRef: p.EnvironmentRef,
		MaxDataClass: p.MaxDataClass,
		DisplayName:  p.DisplayName, Accent: p.Accent, AccountName: p.AccountName, State: p.State, AuthSource: p.AuthSource,
		ProviderRecordRef:     p.ProviderRecordRef,
		SessionTools:          p.SessionTools,
		SessionToolsDeclared:  p.SessionToolsDeclared,
		SessionPermissionMode: p.SessionPermissionMode,
		SessionWorkGrant:      grant,
		SessionPrograms:       p.SessionPrograms,
		SessionRegistries:     p.SessionRegistries,
		SessionEgressHosts:    p.SessionEgressHosts,
		SessionDevices:        p.SessionDevices,
		AutoCompactWindow:     p.AutoCompactWindow,
		LaunchArgs:            p.LaunchArgs,
		LaunchEnv:             p.LaunchEnv,
		IdleCompactMinutes:    p.IdleCompactMinutes,
		DefaultModel:          p.DefaultModel,
		DefaultEffort:         p.DefaultEffort,
		LocalEnvironment:      local,
		ServerUserLogin:       usesServerUserLogin(p.Driver, p.AuthSource, p.ConfigHome, p.UserHome) && !m.serverLoginUsable(p.Tenant, p),
		Operable: local && p.State == ProfileActive && m.driverOperable(p.Driver) &&
			requireAuthSourceForDriver(p.Driver, p.AuthSource) == nil,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, RetiredAt: p.RetiredAt,
		SeatNeededBy: p.SeatNeededBy,
	}
}

func toBindingDTO(b ProviderSourceBinding) providerBindingDTO {
	return providerBindingDTO{
		BindingRef: b.Ref, SourceID: b.SourceID.String(), SourceRevision: b.SourceRevision,
		SourceName: b.SourceName, EnvironmentRef: b.EnvironmentRef, SelectorKey: b.SelectorKey,
		ProfileRef: b.ProfileRef, Driver: b.Driver, State: b.State,
		BoundAt: b.BoundAt, RevokedAt: b.RevokedAt,
	}
}

// handleListProfiles lists the tenant's provider profiles as references and labels, never paths.
func (m *Module) handleListProfiles(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	// Read with the engine's authority and judged one by one for the caller, as readableProfile
	// does: what the organization assigned to a person's department is listed for them.
	ctx := launchConfig(r.Context())
	profiles, page, err := listVisibleBy(m, listQuery(r),
		func(q model.Query) ([]ProviderProfile, model.Page, error) {
			return m.ListProfiles(ctx, mc.Tenant, state, q)
		},
		m.mayListProfile(ctx, mc))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := listResponse[providerProfileDTO]{Items: make([]providerProfileDTO, 0, len(profiles))}
	for _, p := range profiles {
		out.Items = append(out.Items, m.profileDTO(ctx, p))
	}
	out.Cursor, out.HasMore = page.Cursor, page.HasMore
	writeJSON(w, http.StatusOK, out)
}

// errHomesNeedAdministrator refuses a new profile whose homes someone who does not administer the
// organization's profiles named. Profiles stored with such homes keep working (StoredNamedHomes).
var errHomesNeedAdministrator = forbiddenErr("Only an administrator of the organization can choose a profile's folders on this server. Leave config_home and user_home empty, and the server makes the profile's own.")

// handleCreateProfile registers a provider profile on this node. Without config_home and user_home the server makes the profile's own homes; only an administrator of the organization names them, and named homes are validated on the server and must already exist.
func (m *Module) handleCreateProfile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body createProfileRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.MaxDataClass) != "" || setsSessionWorkGrant(body.SessionWorkGrant) {
		if err := m.businessEdition(mc, "prepared-providers", "Governed provider profiles"); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	if body.MaxDataClass != "" && !m.mayAdministerProfiles(r.Context(), mc) {
		writeJSON(w, http.StatusForbidden, errorBody("profile administration is required to approve a data class"))
		return
	}
	// A session reads and writes the homes with the server's account: who names one by path
	// chooses what on this host a session reaches.
	if (strings.TrimSpace(body.ConfigHome) != "" || strings.TrimSpace(body.UserHome) != "") && !m.mayAdministerProfiles(r.Context(), mc) {
		writeRunErr(w, r, errHomesNeedAdministrator)
		return
	}
	// A profile made on a key a person added is that person's own (CreateProfile).
	keyOwner, err := m.recordPerson(r.Context(), mc.Tenant, body.ProviderRecordRef)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if orgRecord, oerr := m.isOrganizationRecord(r.Context(), mc.Tenant, body.ProviderRecordRef); oerr != nil {
		writeRunErr(w, r, oerr)
		return
	} else if orgRecord {
		if err := m.sharedProvidersEdition(); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	// On the caller's own key the profile is theirs: the tool question is the
	// one their own account asks (requireOwnTool), not an organization login's assignment.
	// requireRecordShare below keeps a key another person added from anyone else.
	toolAccess := m.requireNamedTool
	if keyOwner != "" && keyOwner == auth.PersonRefOf(mc.Principal).User {
		toolAccess = m.requireOwnTool
	}
	if err := toolAccess(r.Context(), mc, body.Driver); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if err := m.requireRecordShare(r.Context(), mc, body.ProviderRecordRef, "", keyOwner); err != nil {
		writeRunErr(w, r, err)
		return
	}
	mayUseSecretEnv := len(body.SessionPrograms)+len(body.SessionRegistries)+len(body.SessionEgressHosts)+len(body.SessionDevices) > 0 && m.mayUseSecretEnv(r.Context(), mc)
	if mayUseSecretEnv && bindsRegistryToken(nil, body.SessionRegistries) && !mc.RequireDispositionStepUp(w, r) {
		return
	}
	prof, err := m.CreateProfile(r.Context(), mc.Tenant, CreateProfileInput{
		MaxDataClass: body.MaxDataClass,
		Driver:       body.Driver, ConfigHome: body.ConfigHome, UserHome: body.UserHome,
		DisplayName: body.DisplayName, EnvironmentRef: body.EnvironmentRef,
		AuthSource: body.AuthSource, ProviderRecordRef: body.ProviderRecordRef,
		SessionTools:          derefTools(body.SessionTools),
		SessionToolsDeclared:  body.SessionTools != nil,
		SessionPermissionMode: body.SessionPermissionMode,
		SessionWorkGrant:      body.SessionWorkGrant, WorkGrantActor: mc.Principal,
		SessionPrograms:    body.SessionPrograms,
		SessionRegistries:  body.SessionRegistries,
		SessionEgressHosts: body.SessionEgressHosts,
		SessionDevices:     body.SessionDevices,
		MayUseSecretEnv:    mayUseSecretEnv,
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, m.profileDTO(r.Context(), prof))
}

// resolveProfileResponse is the profile a new session uses and why: the tool's own
// login, or a key from Providers named by reference (never a value).
type resolveProfileResponse struct {
	Profile  providerProfileDTO     `json:"profile"`
	Reason   string                 `json:"reason"`
	Provider *resolveProviderSource `json:"provider,omitempty"`
	Created  bool                   `json:"created"`
}

type resolveProviderSource struct {
	ProviderRef  string  `json:"provider_ref"`
	Kind         string  `json:"kind"`
	DisplayName  string  `json:"display_name,omitempty"`
	DefaultModel *string `json:"default_model,omitempty"`
	// The models the record's last connection test listed: what a session may pick.
	Models []string `json:"models,omitempty"`
}

func resolveSourceOf(rec *ProviderRecord) *resolveProviderSource {
	if rec == nil {
		return nil
	}
	return &resolveProviderSource{ProviderRef: rec.Ref, Kind: rec.Kind, DisplayName: rec.DisplayName, DefaultModel: rec.DefaultModel, Models: rec.Models}
}

// resolvePreviewResponse is the same answer before a session starts: why, for a
// key which record, and the profile the session would reuse with what it declares
// (absent when the launch would create one). No profile is made.
type resolvePreviewResponse struct {
	Reason        string                 `json:"reason"`
	Provider      *resolveProviderSource `json:"provider,omitempty"`
	ModelRequired bool                   `json:"model_required,omitempty"`
	Profile       *providerProfileDTO    `json:"profile,omitempty"`
}

// handlePreviewProfile answers what a new session of a driver would run on, without creating anything: the tool's own login when it is signed in, otherwise the key or local model from Providers that the resolve rule picks, or the sentence that says what to add.
func (m *Module) handlePreviewProfile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// The one launch decision (decideLaunch) the resolve and the launch ask, without its write:
	// it reads the organization's launch configuration with the engine's authority
	// (launchConfig) and tells it only where the caller's assignments admit it, and for a
	// caller who may not set accounts up it answers only what they can start on now.
	read := launchConfig(r.Context())
	got, err := m.decideLaunch(r.Context(), mc, r.URL.Query().Get("driver"), launchPreview)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	terms, _ := m.LaunchTermsFor(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("driver"))))
	out := resolvePreviewResponse{Reason: got.Reason, Provider: resolveSourceOf(got.Provider),
		ModelRequired: got.Provider != nil && terms.BoundModelRequired}
	// The profile it would reuse, with the programs and registries it declares
	// (AI tools > Installed here); absent when the launch would create one.
	if got.Profile.Ref != "" {
		dto := m.profileDTO(read, got.Profile)
		out.Profile = &dto
	}
	writeJSON(w, http.StatusOK, out)
}

// toolReadinessDTO is one tool in the readiness answer: ready with what it runs on, or
// the stable code and the one sentence that say why a session cannot start on it.
type toolReadinessDTO struct {
	Driver        string                 `json:"driver"`
	Ready         bool                   `json:"ready"`
	Reason        string                 `json:"reason,omitempty"`
	Provider      *resolveProviderSource `json:"provider,omitempty"`
	ModelRequired bool                   `json:"model_required,omitempty"`
	Code          string                 `json:"code,omitempty"`
	Message       string                 `json:"message,omitempty"`
	// Usage is the windows the tool last reported for its own login (the default sign-in),
	// when it runs on it: the share of each a person who may start a session on it sees on
	// AI tools and at session start. Absent when the tool reported none.
	Usage []accountUsageDTO `json:"usage,omitempty"`
}

// handleToolsReadiness answers whether a new session can start on each tool now: what it would run on (its own login, or a key or local model from Providers), or a stable code and the one sentence that says why not (not installed, nothing to run on, a refused key, an unreadable sign-in); it creates nothing.
func (m *Module) handleToolsReadiness(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// The readiness is the engine's answer about its tools, filtered by the caller's
	// assignments before it is given: it reads the organization's provider keys and profiles
	// with the engine's authority, as a person confined to a department may not read them,
	// and the filters below still decide for the caller (mc).
	read := api.DetachRequestContext(r.Context())
	tools, err := m.ToolsReadinessFor(read, mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	tools, err = m.dropProfilelessOrgKeysForNonWriters(read, r.Context(), mc, tools)
	if err == nil {
		tools, err = m.visibleOrOwnKey(read, r.Context(), mc, tools)
	}
	if err == nil {
		tools, err = m.withOwnKeys(r.Context(), mc, tools)
	}
	if err == nil {
		tools, err = m.withUsableKey(read, mc, tools)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := make([]toolReadinessDTO, 0, len(tools))
	for _, t := range tools {
		dto := toolReadinessDTO{Driver: t.Driver, Ready: t.Ready, Reason: t.Reason,
			Provider: resolveSourceOf(t.Provider), ModelRequired: t.ModelRequired, Code: t.Code, Message: t.Message}
		// The default sign-in's windows, from the last answer its tool gave: the read never
		// waits on the tool (a cold login answers nothing now, and the next read has it).
		if t.Reason == ResolveOwnLogin && m.rt.AccountUsage != nil {
			dto.Usage = usageDTOs(m.rt.AccountUsage(r.Context(), mc.Tenant, t.Driver, "", false))
		}
		out = append(out, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": out})
}

// handleResolveProfile answers which provider profile a new session of a driver uses on this node: the tool's own login when it is signed in, otherwise a key or local model from Providers; it reuses a matching profile or creates one. With account (an account name or profile reference) it answers that account's profile instead and creates nothing.
func (m *Module) handleResolveProfile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body struct {
		Driver  string `json:"driver"`
		Account string `json:"account"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	var got ResolvedProfile
	var err error
	if body.Account != "" {
		if err = m.requireNamedTool(r.Context(), mc, body.Driver); err == nil {
			got, err = m.resolveAccountProfile(r.Context(), mc.Tenant, body.Driver, body.Account, func(p ProviderProfile) error {
				if m.seatAccess(r.Context(), mc)(p) != nil {
					return ErrAccountNotFound
				}
				return m.callerMayUse(r.Context(), mc.Tenant, mc.Principal, p.Ref, p.Driver)
			})
		}
	} else {
		got, err = m.decideLaunch(r.Context(), mc, body.Driver, launchResolve)
	}
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resolveProfileResponse{
		Profile: m.profileDTO(r.Context(), got.Profile), Reason: got.Reason, Provider: resolveSourceOf(got.Provider), Created: got.Created,
	})
}

// handleGetProfile returns one provider profile by its reference, without its paths.
func (m *Module) handleGetProfile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ctx, err := m.readableProfile(r.Context(), mc, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	prof, err := m.GetProfile(ctx, mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m.profileDTO(ctx, prof))
}

// changesWhereWorkGoes reports whether the request changes what a session on the profile
// runs, what it reaches or where its key and work go: its key, sign-in, program, arguments,
// environment, programs, registries, egress, devices, tools, permission mode, work grant, or the
// model and effort its new sessions start on (as a key's default model is its owner's).
func (b patchProfileRequest) changesWhereWorkGoes() bool {
	return b.ProviderRecordRef != nil || b.AuthSource != nil || b.BinaryPath != nil || b.LaunchArgs != nil ||
		b.LaunchEnv != nil || b.SessionPrograms != nil || b.SessionRegistries != nil || b.SessionEgressHosts != nil || b.SessionDevices != nil ||
		b.SessionTools != nil || b.SessionPermissionMode != nil || len(b.SessionWorkGrant) != 0 ||
		b.DefaultModel != nil || b.DefaultEffort != nil
}

// handlePatchProfile renames a provider profile and/or moves it between active and disabled; driver, environment and homes are immutable and retirement has its own route.
func (m *Module) handlePatchProfile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body patchProfileRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if (body.MaxDataClass != nil && strings.TrimSpace(*body.MaxDataClass) != "") || setsSessionWorkGrant(body.SessionWorkGrant) {
		if err := m.businessEdition(mc, "prepared-providers", "Governed provider profiles"); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	if body.MaxDataClass != nil && !m.mayAdministerProfiles(r.Context(), mc) {
		writeJSON(w, http.StatusForbidden, errorBody("profile administration is required to approve a data class"))
		return
	}
	if body.MaxDataClass == nil && body.DisplayName == nil && body.State == nil && body.AuthSource == nil &&
		body.ProviderRecordRef == nil && body.SessionTools == nil && body.SessionPermissionMode == nil && len(body.SessionWorkGrant) == 0 &&
		body.SessionPrograms == nil && body.SessionRegistries == nil && body.SessionEgressHosts == nil && body.SessionDevices == nil && body.AutoCompactWindow == nil &&
		body.BinaryPath == nil && body.LaunchArgs == nil && body.LaunchEnv == nil && body.IdleCompactMinutes == nil &&
		body.DefaultModel == nil && body.DefaultEffort == nil {
		writeJSON(w, http.StatusBadRequest, errorBody(
			"nothing to change: provide max_data_class, display_name, state, auth_source, provider_record_ref, session_tools, session_permission_mode, session_work_grant, session_programs, session_registries, session_egress_hosts, session_devices, auto_compact_window, binary_path, launch_args, idle_compact_minutes, launch_env, default_model and/or default_effort"))
		return
	}
	if body.State != nil {
		switch *body.State {
		case ProfileActive, ProfileDisabled:
		case ProfileRetired:
			writeJSON(w, http.StatusBadRequest, errorBody("retiring is irreversible and uses POST /provider-profiles/{ref}/retire"))
			return
		default:
			writeJSON(w, http.StatusBadRequest, errorBody("state must be active or disabled"))
			return
		}
	}
	current, found, err := m.authorizedProfile(r.Context(), mc, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	clearingMaxDataClass := body.MaxDataClass != nil && strings.TrimSpace(*body.MaxDataClass) == ""
	clearingWorkGrant := len(body.SessionWorkGrant) > 0 && sessionWorkGrantClears(body.SessionWorkGrant)
	pureTeardown := (body.State == nil || *body.State == ProfileDisabled) &&
		(body.MaxDataClass == nil || clearingMaxDataClass) &&
		(len(body.SessionWorkGrant) == 0 || clearingWorkGrant) &&
		(body.State != nil || clearingMaxDataClass || clearingWorkGrant) &&
		body.DisplayName == nil && body.AuthSource == nil &&
		body.ProviderRecordRef == nil && body.SessionTools == nil && body.SessionPermissionMode == nil &&
		body.SessionPrograms == nil && body.SessionRegistries == nil &&
		body.SessionEgressHosts == nil && body.SessionDevices == nil && body.AutoCompactWindow == nil && body.BinaryPath == nil &&
		body.LaunchArgs == nil && body.LaunchEnv == nil && body.IdleCompactMinutes == nil &&
		body.DefaultModel == nil && body.DefaultEffort == nil
	if found && (current.OwnerRef == "" || current.SharedProvider) && !pureTeardown {
		if err := m.sharedProvidersEdition(); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	if found && current.OwnerRef == "" && body.changesWhereWorkGoes() && !m.mayChangeUnownedProfiles(r.Context(), mc) {
		// Launching on a profile is not changing it: its key, sign-in, program, arguments,
		// environment, reach and permissions decide where every session on it sends the key
		// and the work, and what it may do. Its name and its state stay with who may use it.
		writeJSON(w, http.StatusForbidden, errorBody("changing how a profile you do not own launches needs "+string(permProfileAdmin)+": launching on a profile does not let you change it"))
		return
	}
	if body.ProviderRecordRef != nil {
		if orgRecord, oerr := m.isOrganizationRecord(r.Context(), mc.Tenant, *body.ProviderRecordRef); oerr != nil {
			writeRunErr(w, r, oerr)
			return
		} else if orgRecord {
			if err := m.sharedProvidersEdition(); err != nil {
				writeRunErr(w, r, err)
				return
			}
		}
		if !found {
			current, err = m.GetProfile(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
		}
		if err == nil {
			err = m.requireRecordShare(r.Context(), mc, *body.ProviderRecordRef, current.ProviderRecordRef, current.OwnerRef)
		}
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	// The write rechecks, in its own transaction, the owner this decision was made on.
	var admitted *string
	if found {
		admitted = &current.OwnerRef
	}
	var registryStepUp error
	if body.SessionRegistries != nil {
		registryStepUp = stepUpRunErr(r.Context(), mc.Principal)
	}
	prof, err := m.PatchProfile(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), ProfilePatch{
		AdmittedOwner: admitted,
		MaxDataClass:  body.MaxDataClass,
		DisplayName:   body.DisplayName, State: body.State, AuthSource: body.AuthSource,
		ProviderRecordRef:     body.ProviderRecordRef,
		SessionTools:          body.SessionTools,
		SessionPermissionMode: body.SessionPermissionMode,
		SessionWorkGrant:      body.SessionWorkGrant, WorkGrantActor: mc.Principal,
		SessionPrograms:    body.SessionPrograms,
		SessionRegistries:  body.SessionRegistries,
		SessionEgressHosts: body.SessionEgressHosts,
		SessionDevices:     body.SessionDevices,
		AutoCompactWindow:  body.AutoCompactWindow,
		BinaryPath:         body.BinaryPath,
		LaunchArgs:         body.LaunchArgs,
		LaunchEnv:          body.LaunchEnv,
		IdleCompactMinutes: body.IdleCompactMinutes,
		DefaultModel:       body.DefaultModel,
		DefaultEffort:      body.DefaultEffort,
		MayUseSecretEnv: (body.SessionPrograms != nil || body.SessionRegistries != nil || body.SessionEgressHosts != nil || body.SessionDevices != nil) &&
			m.mayUseSecretEnv(r.Context(), mc),
		RegistryStepUp: registryStepUp,
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m.profileDTO(r.Context(), prof))
}

// handleRetireProfile retires a provider profile for good: the id stays, its history stays, and the home becomes free for a new profile id.
func (m *Module) handleRetireProfile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	// An administrator retires a person's own login too; it is never theirs to use.
	if err := m.requireAccountAccess(r.Context(), mc, chi.URLParam(r, "ref")); err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			err = ErrProfileNotFound
		}
		writeRunErr(w, r, err)
		return
	}
	retired := ProfileRetired
	prof, err := m.PatchProfile(r.Context(), mc.Tenant, chi.URLParam(r, "ref"), ProfilePatch{State: &retired})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m.profileDTO(r.Context(), prof))
}

// handleProfileConfiguration returns the stored canonical homes of one provider profile to its owner (for a person's own profile) or to superadmins (for a profile nobody owns), omitting both homes for anyone else; another person's own profile returns 404. This is the only read that exposes paths, and it never exposes a credential value.
func (m *Module) handleProfileConfiguration(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref := chi.URLParam(r, "ref")
	prof, err := m.GetProfile(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if prof.OwnerRef != "" && auth.PersonRefOf(mc.Principal).User != prof.OwnerRef {
		// A person's own profile (key-backed or own-login) is theirs alone:
		// its owner reads its configuration under profile:read, and anyone else — a profile
		// administrator or superadmin included — is told it does not exist.
		writeRunErr(w, r, ErrProfileNotFound)
		return
	}
	// Asked before the administration permission: a profile the caller may not know of answers
	// as a reference that names none, never with a refusal that says it exists.
	if err := m.requireProfileAccess(r.Context(), mc, ref); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if prof.OwnerRef == "" && !mc.Admits(r.Context(), permProfileAdmin, auth.ResourceFor(permProfileAdmin)) {
		writeRunErr(w, r, forbiddenErr("profile administration permission is required"))
		return
	}
	dto := providerProfileConfigurationDTO{
		ProfileRef: prof.Ref, Driver: prof.Driver, EnvironmentRef: prof.EnvironmentRef,
		State: prof.State, AuthSource: prof.AuthSource, BinaryPath: prof.BinaryPath,
	}
	if seesConfigDir(prof, mc.Principal) {
		dto.ConfigHome, dto.UserHome = prof.ConfigHome, prof.UserHome
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleListBindings lists the source-to-profile bindings of the tenant, optionally narrowed to one profile.
func (m *Module) handleListBindings(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	profile := strings.TrimSpace(r.URL.Query().Get("profile_ref"))
	// One rule per row, asked while the listing pages (listVisibleBy), so a page whose rows
	// are all on another person's own login is read past, never answered empty with more
	// behind it (dev row 5): the caller may use the profile, and a binding on another
	// person's own login is not listed to them.
	allow := m.askProfileAccess(r.Context(), mc.Tenant, mc.Principal)
	bindings, page, err := listVisibleBy(m, listQuery(r),
		func(q model.Query) ([]ProviderSourceBinding, model.Page, error) {
			return m.ListBindings(r.Context(), mc.Tenant, profile, q)
		},
		func(b ProviderSourceBinding) error {
			prof, err := m.GetProfile(r.Context(), mc.Tenant, b.ProfileRef)
			if errors.Is(err, ErrProfileNotFound) {
				return ErrProfileNotAssigned
			}
			if err != nil {
				return err
			}
			return allow(prof)
		})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := listResponse[providerBindingDTO]{Items: make([]providerBindingDTO, 0, len(bindings))}
	for _, b := range bindings {
		out.Items = append(out.Items, toBindingDTO(b))
	}
	out.Cursor, out.HasMore = page.Cursor, page.HasMore
	writeJSON(w, http.StatusOK, out)
}

// handleCreateBinding dedicates one configured source, at the exact revision this node has applied, to a provider profile; administering the source is checked through the composition port.
func (m *Module) handleCreateBinding(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body createBindingRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	sourceID, err := model.ParseID(body.SourceID)
	if err != nil || sourceID.IsZero() {
		writeJSON(w, http.StatusBadRequest, errorBody("source_id must be the source's persistent id"))
		return
	}
	if validProfileRef(body.ProfileRef) {
		if err := m.requireProfileAccess(r.Context(), mc, body.ProfileRef); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	b, err := m.CreateBinding(r.Context(), mc.Tenant, mc.Principal, CreateBindingInput{
		SourceID: sourceID, SourceRevision: body.SourceRevision, ProfileRef: body.ProfileRef,
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toBindingDTO(b))
}

// bindingInReach is the binding ref names, when the caller may use its profile. A binding on a
// profile the caller may not know of answers as a reference that names no binding.
func (m *Module) bindingInReach(ctx context.Context, mc api.ModuleContext, ref string) (ProviderSourceBinding, error) {
	b, err := m.GetBinding(ctx, mc.Tenant, ref)
	if err != nil {
		return ProviderSourceBinding{}, err
	}
	if err := m.requireProfileAccess(ctx, mc, b.ProfileRef); err != nil {
		if errors.Is(err, ErrProfileNotFound) {
			err = ErrBindingNotFound
		}
		return ProviderSourceBinding{}, err
	}
	return b, nil
}

// handleGetBinding returns one source-to-profile binding by its reference.
func (m *Module) handleGetBinding(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	b, err := m.bindingInReach(r.Context(), mc, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toBindingDTO(b))
}

// handleRevokeBinding revokes a source-to-profile binding; events already attributed under it keep their provenance and later observations through that source are no longer attributed to the profile.
func (m *Module) handleRevokeBinding(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if _, err := m.bindingInReach(r.Context(), mc, chi.URLParam(r, "ref")); err != nil {
		writeRunErr(w, r, err)
		return
	}
	b, err := m.RevokeBinding(r.Context(), mc.Tenant, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toBindingDTO(b))
}

// derefTools reads an optional declaration off the wire. A null field is "not
// declared" and an empty array is "declared none"; the caller passes the
// presence separately, so this only unwraps the value.
func derefTools(in *[]string) []string {
	if in == nil {
		return nil
	}
	return *in
}
