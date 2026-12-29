// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// B1 — provider profiles.
//
// A provider profile is the durable identity of ONE configured provider instance
// on ONE execution environment: which driver serves it, which environment owns
// its paths, and the canonical configuration home and user home the launched
// child runs under. It is configuration and storage identity, never an
// authenticated provider account: a home can change login without the plane
// knowing, and one account can be used from several homes. The plane therefore
// never reads, compares or shows credential material to guess an account
// (the provider session identity contract).
//
// What is immutable after creation is exactly what makes the profile an identity:
// driver, environment_ref, config_home and user_home. A visible name may change
// without changing identity; a retired profile keeps its id forever and a new
// incarnation of the same home is a NEW id. Two active labels for one home cannot
// exist, and the DATABASE says so through the home_slot unique index — not the
// writer's care.

// Registered kind and physical table.
const (
	providerProfileKind  = model.Kind("sessions.provider_profile")
	providerProfileTable = "sessions_provider_profile"
)

// sessions.provider_profile columns.
const (
	colPPRef          = "profile_ref"
	colPPDriver       = "driver"
	colPPEnvRef       = "environment_ref"
	colPPConfigHome   = "config_home"
	colPPUserHome     = "user_home"
	colPPMaxDataClass = "max_data_class"
	colPPDisplayName  = "display_name"
	colPPAccent       = "accent"
	colPPState        = "state"
	colPPHomeSlot     = "home_slot"
	colPPRetiredAt    = "retired_at"
	// colPPSignedInAt is when the tool last confirmed the sign-in of this named account
	// through the product (RecordAccountSignIn). NULL reads as "not signed in through the
	// product": an account signed in elsewhere has no time, never a guessed one.
	colPPSignedInAt = "signed_in_at"
	// colPPAuthSource is the EXPLICITLY AUTHORIZED authentication source of this
	// profile: `provider_account_home` or `managed_injection`. It is an
	// authorization, not identity — it can be changed by an operator with profile
	// write authority without creating a new profile id, and it is NOT part of the
	// home slot. Empty means no source was authorized, which is a refusal for
	// every driver except the historical Claude path it predates.
	colPPAuthSource = "auth_source"
	// colPPProviderRecordRef names the PROVIDER RECORD this profile's managed
	// launches resolve their credential from (v26.10). Empty keeps the historical
	// behavior exactly: the host-wide credential source decides. It is an
	// authorization like auth_source — mutable, absent from the home slot, and not
	// applied to a live child, which keeps the record its own launch resolved.
	colPPProviderRecordRef = "provider_record_ref"
	// colPPAutoCompactWindow is the token count a Claude Code session compacts at
	// (its CLAUDE_CODE_AUTO_COMPACT_WINDOW). NULL means the tool's own default. It is a
	// launch term re-read on every launch, like the session policy, and is not part of
	// the home snapshot or its digest.
	colPPAutoCompactWindow = "auto_compact_window"
	// colPPBinaryPath is the executable a superadmin chose for this profile's launches,
	// one the engine detected for its tool (provider_profile_launch_terms.go). NULL runs
	// the node's own resolution. Re-checked and version-probed on every launch.
	colPPBinaryPath = "binary_path"
	// colPPSeatNeededPeople and colPPSeatNeededOthers keep, for an administrator, who a
	// subscription seat was assigned to before the upgrade kept it to one person
	// (retireSharedSeats): the people (account ids) and the other subjects (a group, a
	// department, a role), each a JSON list, NULL for none.
	colPPSeatNeededPeople = "seat_needed_people"
	colPPSeatNeededOthers = "seat_needed_others"
	// colPPLaunchArgs is the JSON list of extra launch arguments, each on the engine's
	// allow-list for the tool (provider_profile_launch_terms.go). NULL declares none.
	colPPLaunchArgs = "launch_args"
	// colPPLaunchEnv is the JSON object of extra environment variables, each on the
	// engine's allow-list for the tool (provider_profile_launch_env.go). NULL declares none.
	colPPLaunchEnv = "launch_env"
	// colPPIdleCompactMinutes is how long a Claude Code session may stay without input or
	// output before its next turn is preceded by /compact. NULL declares none. Re-read on
	// every launch and resume, like the window above.
	colPPIdleCompactMinutes = "idle_compact_minutes"
)

// maxIdleCompactMinutes bounds the idle window: one day.
const maxIdleCompactMinutes = 1440

// The range Claude Code accepts for its auto-compact window, in tokens
// (code.claude.com/docs/en/env-vars, CLAUDE_CODE_AUTO_COMPACT_WINDOW).
const (
	minAutoCompactWindow = 100_000
	maxAutoCompactWindow = 1_000_000
)

// Profile lifecycle states.
const (
	// ProfileActive accepts launches, resumes and bindings.
	ProfileActive = "active"
	// ProfileDisabled refuses NEW launches/resumes; a live process it governs keeps
	// the authority its own gates gave it. Reversible: enabling keeps id and home.
	ProfileDisabled = "disabled"
	// ProfileRetired is irreversible for that id. It frees the home for a NEW
	// profile id and never revives old aliases or history.
	ProfileRetired = "retired"
)

// profileRefPrefix marks a provider profile id at a glance, the way sidPrefix
// marks a canonical session id.
const profileRefPrefix = "ppf_"

// homeSlotVersion and the unit-separator encoding of the active home slot. The
// separator is a control character neither a driver key nor an environment ref
// can contain (validated), and one a validated path cannot contain either, so no
// concatenation of three components can equal another triple's encoding.
const (
	homeSlotVersion   = "v1"
	homeSlotSep       = "\x1f"
	retiredSlotPrefix = "retired:"
)

// Bounds on the free-text fields.
const (
	maxProfileDisplayName = 200
	maxDriverKeyLen       = 64
	maxEnvironmentRefLen  = 256
	maxProfilePathLen     = 4096
)

// Profile-plane errors. Each carries the HTTP status the API answers with; the
// message never includes a path or a credential.
var (
	// ErrProfileNotFound is the typed not-found.
	ErrProfileNotFound = &runErr{http.StatusNotFound, "provider profile not found"}
	// ErrProfileImmutable refuses a change to driver/environment/home on an
	// existing profile: those ARE the identity, so changing them is creating
	// another profile.
	ErrProfileImmutable = &runErr{http.StatusConflict, "driver, environment and homes are immutable; create another profile"}
	// ErrProfileHomeTaken refuses a second active profile on one home.
	ErrProfileHomeTaken = &runErr{http.StatusConflict, "an active or disabled profile already owns this home on this environment"}
	// ErrProfileRetired refuses any lifecycle change or use of a retired id.
	ErrProfileRetired = &runErr{http.StatusConflict, "provider profile is retired"}
	// ErrProfileDisabled refuses a launch/resume/binding on a disabled profile.
	ErrProfileDisabled = &runErr{http.StatusConflict, "provider profile is disabled"}
	// ErrProfileForeignEnvironment refuses to validate, launch or bind a profile
	// whose environment is not this node's.
	ErrProfileForeignEnvironment = &runErr{http.StatusConflict, "provider profile belongs to another execution environment"}
	// ErrEnvironmentUnavailable is the deny-closed answer when the node has no
	// persistent execution-environment identity: launches and continuations
	// require a proven local provider home.
	ErrEnvironmentUnavailable = &runErr{http.StatusServiceUnavailable, "execution environment identity is not available on this node; profiled launches are deny-closed"}
	// ErrProfileDriverNotOperable refuses to LAUNCH a profile whose driver has no
	// operated runner here. Such a profile may still be observed and bound.
	ErrProfileDriverNotOperable = &runErr{http.StatusUnprocessableEntity, "this driver has no operated runner on this node; the profile can be observed but not launched"}
)

// ProviderProfile is the module's own view of one profile row.
type ProviderProfile struct {
	// SharedProvider marks deliberate Engineer sharing; NULL/false rows remain legacy.
	SharedProvider bool
	// SeatNeededBy are who a subscription seat was assigned to before the upgrade kept it to
	// one person (retireSharedSeats): each needs a seat of their own.
	SeatNeededBy   []SeatSubject
	MaxDataClass   string
	ID             model.ID
	Tenant         model.TenantID
	Ref            string
	Driver         string
	EnvironmentRef string
	ConfigHome     string
	UserHome       string
	DisplayName    string
	Accent         string
	// AccountName is the profile's account name (provider_account.go), "" for a
	// profile nobody has named. It is display and lookup only: no launch path
	// reads it and it never enters ProviderHomeSnapshot.
	AccountName string
	// HomeMode is the account's home custody (AccountHomeManaged or
	// AccountHomeAdopted), "" for a profile nobody has named; it never enters
	// ProviderHomeSnapshot.
	HomeMode string
	State    string
	// AuthSource is the authorized authentication source ("" = none authorized).
	AuthSource string
	// ProviderRecordRef names the provider record this profile's managed launches
	// use ("" = none; AuthSource still governs launch authentication).
	ProviderRecordRef string
	// SessionTools / SessionToolsDeclared and SessionPermissionMode are the
	// declared session policy (provider_profile_policy.go). An undeclared tool
	// surface uses the tool's default; an explicitly empty list disables all
	// built-in tools. SessionToolsDeclared keeps those choices distinct.
	SessionTools          []string
	SessionToolsDeclared  bool
	SessionPermissionMode string
	SessionWorkGrant      string
	// SessionPrograms and SessionRegistries are the programs and package
	// registries every session under this profile gets
	// (provider_profile_packages.go); nil declares none.
	SessionPrograms   []string
	SessionRegistries []SessionRegistry
	// SessionEgressHosts are the hosts an administrator declared a confined
	// session may reach beside its bound provider; nil declares none.
	SessionEgressHosts []string
	// SessionDevices are the named device allowances an administrator declared
	// (provider_profile_devices.go); nil declares none.
	SessionDevices []SessionDevice
	// AutoCompactWindow is the declared Claude Code auto-compact window in tokens;
	// 0 declares none and the tool compacts at its own default.
	AutoCompactWindow int
	// BinaryPath is the executable a superadmin chose from the engine's detection
	// ("" = the node's own resolution); LaunchArgs are the allowed extra arguments.
	BinaryPath string
	LaunchArgs []string
	// LaunchEnv are the allowed extra environment variables of each launch.
	LaunchEnv map[string]string
	// IdleCompactMinutes is the declared idle window in minutes; 0 declares none.
	IdleCompactMinutes int
	// DefaultModel and DefaultEffort are the model and effort a new session of the profile
	// starts on when its launch names none (provider_profile_defaults.go); "" declares none.
	DefaultModel  string
	DefaultEffort string
	// OwnerRef is the account id of the person whose own login this profile is; empty for a
	// login nobody owns. Only that person starts or steers a session on it (ownerRefuses).
	OwnerRef string
	// packagesUnreadable: a stored declaration could not be read; a launch
	// under this profile is refused (errUnreadablePackages).
	packagesUnreadable bool
	Version            int64
	CreatedAt          string
	UpdatedAt          string
	RetiredAt          string
	// SignedInAt is when the tool last confirmed this account's sign-in through the
	// product; empty when it never did.
	SignedInAt string
}

// ProviderHomeSnapshot is the non-secret launch snapshot resolved server-side from a
// profile: what the run row persists BEFORE the spawn and what the child is
// started with. It never carries a token, a secret reference or a prompt. The
// JSON names are part of the K4 launch digest of a PROFILED dispatch
// (runtime_work_launch.go): a different home under the same dispatch key is a
// different request and therefore a conflict.
type ProviderHomeSnapshot struct {
	ProfileID      string `json:"profile_id"`
	Driver         string `json:"driver"`
	EnvironmentRef string `json:"environment_ref"`
	ConfigHome     string `json:"config_home"`
	UserHome       string `json:"user_home"`
	// AuthSource is the AUTHORIZED authentication source resolved with the rest of
	// this snapshot, before intent, gates and reservation. `omitempty` is
	// load-bearing exactly as it is on the two fields above: a profile that
	// authorizes no source (every profile that predates this) encodes to the same
	// bytes as before, so a legacy or already-profiled dispatch keeps its EXACT K4
	// digest, while a launch that does carry a source digests it and a second
	// dispatch under another source is a conflict rather than a replay.
	AuthSource string `json:"auth_source,omitempty"`
	// ProviderRecordRef is the PROVIDER RECORD this launch resolves its credential
	// from (v26.10), resolved with the rest of this snapshot before intent, gates and
	// reservation. `omitempty` is load-bearing for exactly the reason AuthSource
	// gives above it: a profile that names no record encodes to the same bytes as
	// before, so every already-dispatched K4 digest is preserved, while a launch
	// that DOES carry a record digests it — and a second dispatch of the same key
	// under another record is a conflict rather than a replay.
	ProviderRecordRef string `json:"provider_record_ref,omitempty"`
}

// CreateProfileInput is the validated create request.
type CreateProfileInput struct {
	MaxDataClass string
	Driver       string
	ConfigHome   string
	UserHome     string
	DisplayName  string
	// AuthSource is the authorized authentication source. Empty authorizes none,
	// which refuses every launch whose driver requires one.
	AuthSource string
	// EnvironmentRef may be empty (this node's environment) or equal to it. A
	// foreign environment cannot have its paths validated here, so it is refused.
	EnvironmentRef string
	// ProviderRecordRef optionally binds the profile to a registered provider
	// credential at creation. It is accepted here so "deploy an agent" is ONE
	// authorized call instead of two, which is what makes the console step a step
	// and not a checklist. Empty leaves the profile on the host-wide credential.
	ProviderRecordRef string
	// SessionTools declares the tool surface every session under this profile gets
	// (provider_profile_policy.go). SessionToolsDeclared false selects the tool's
	// default surface; true with an empty list disables all built-in tools.
	SessionTools         []string
	SessionToolsDeclared bool
	// SessionPermissionMode declares the permission mode those sessions run under.
	// Empty declares none and leaves the launch's own validated mode in place.
	SessionPermissionMode string
	SessionWorkGrant      json.RawMessage
	// WorkGrantActor is the authenticated caller: it authorizes a work grant and
	// is the actor of the ledger's egress-host entry.
	WorkGrantActor auth.Principal
	// SessionPrograms, SessionRegistries and SessionEgressHosts declare the
	// programs, package registries and egress hosts sessions under this profile
	// get (provider_profile_packages.go).
	SessionPrograms    []string
	SessionRegistries  []SessionRegistry
	SessionEgressHosts []string
	// SessionDevices declares the named device allowances (provider_profile_devices.go).
	SessionDevices []SessionDevice
	// MayUseSecretEnv is set by the server from the AUTHENTICATED caller's tenant
	// administration: declaring programs or registries needs it.
	MayUseSecretEnv bool
}

// registerProviderProfileSchema declares the three B1 entities: the profile, the
// source→profile binding and the profile-scoped provider alias. Declaring a new
// descriptor IS its migration (reconcileColumns creates a missing module table);
// the expression/partial indexes the live plane needs are NOT expressible here and
// live in the module's SQL migrations (schema.go, migrations/).
func (m *Module) registerProviderProfileSchema(reg store.ExtensionRegistry) error {
	if err := registerAccountHomeOperation(reg); err != nil {
		return err
	}
	if err := reg.Register(model.EntityDescriptor{
		Kind: providerProfileKind, Table: providerProfileTable,
		// A claim can make an existing run's login personal. A writer that
		// used this row to authorize the run can pin its version until commit.
		AuthorizationFact: true, AuthorizationLockOrder: 50,
		Fields: []model.FieldSpec{
			{Name: colPPRef, Kind: model.KindText, Principal: pdeclNoneProfileRef},
			{Name: colPPDriver, Kind: model.KindText, Principal: pdeclNoneDriverKey},
			{Name: colPPEnvRef, Kind: model.KindText, Indexed: true, Principal: pdeclNoneEnvRef},
			{Name: colPPConfigHome, Kind: model.KindText, Principal: pdeclNoneHomePath},
			{Name: colPPUserHome, Kind: model.KindText, Principal: pdeclNoneHomePath},
			{Name: colPPMaxDataClass, Kind: model.KindText, Nullable: true, Principal: model.None("operator-selected provider classification metadata, a closed enum: data_class.go:9-16")},
			{Name: colPPDisplayName, Kind: model.KindText, Principal: model.None("an operator-chosen profile name, bounded and shown only: provider_profile.go:367, provider_profile.go:438")},
			{Name: colPPAccent, Kind: model.KindText, Nullable: true, Principal: model.None("a closed display-only color enum, projected without identity or launch authority: provider_profile.go:455, provider_account_own_api.go:128, provider_profile_api.go:207")},
			{Name: colPPState, Kind: model.KindText, Indexed: true, Principal: model.None("a profile lifecycle state, a closed set: provider_profile.go:72-78, provider_profile.go:719")},
			{Name: colPPHomeSlot, Kind: model.KindText, Principal: model.None("the uniqueness key of an active home built from environment, driver and config home, or a retired marker: provider_profile.go:381-385")},
			{Name: colPPRetiredAt, Kind: model.KindTimestamp, Nullable: true},
			// Nullable: an existing profile gains the column on the next boot and reads as
			// never signed in through the product.
			{Name: colPPSignedInAt, Kind: model.KindTimestamp, Nullable: true},
			// Nullable: an existing profile gains the column on the next boot and reads
			// as "no authorized source", which is the deny-closed value.
			{Name: colPPAuthSource, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAuthSource},
			// Nullable for the same reason and with the same reading: an existing
			// profile gains the column and reads as "no provider record named", which
			// is exactly today's behavior (the host environment decides). It is NOT
			// part of the home slot: binding a record is an authorization, not an
			// identity, so it does not create another profile id.
			{Name: colPPProviderRecordRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneProviderRecordRef},
			// The declared SESSION POLICY (provider_profile_policy.go). Nullable is the
			// contract, not hygiene: NULL means the operator declared nothing, and the
			// child gets the tool's default surface (provider_profile_policy.go). A profile
			// that predates the columns therefore reads as undeclared, which is what it is.
			{Name: colPPSessionTools, Kind: model.KindText, Nullable: true, Principal: pdeclProfileSessionTools},
			{Name: colPPSessionPermissionMode, Kind: model.KindText, Nullable: true, Principal: pdeclNonePermissionMode},
			{Name: colPPSessionPrograms, Kind: model.KindText, Nullable: true, Principal: pdeclProfileSessionPrograms},
			{Name: colPPSessionRegistries, Kind: model.KindText, Nullable: true, Principal: pdeclProfileSessionRegistries},
			{Name: colPPSessionEgressHosts, Kind: model.KindText, Nullable: true, Principal: pdeclProfileSessionEgressHosts},
			{Name: colPPSessionDevices, Kind: model.KindText, Nullable: true, Principal: pdeclProfileSessionDevices},
			// NULL reads as "none declared", so a profile that predates the column keeps the
			// tool's own default.
			{Name: colPPAutoCompactWindow, Kind: model.KindInt, Nullable: true},
			{Name: colPPSessionWorkGrant, Kind: model.KindText, Nullable: true, Principal: model.None("operator-delegated non-human session capability and workspace; re-read for mint and renewal: modules/sessions/orchestration_work.go:87, modules/sessions/orchestration_work.go:145")},
			// Account metadata does not enter ProviderHomeSnapshot. A NULL name keeps
			// every existing row an unnamed profile; account identity reuses its ref.
			{Name: colPPAccountName, Kind: model.KindText, Nullable: true, Principal: model.None("a provider account label, read for display and name allocation without human identity resolution: provider_account.go:166, provider_account.go:472, provider_account_own_api.go:128")},
			{Name: colPPHomeMode, Kind: model.KindText, Nullable: true, Principal: model.None("managed or adopted home custody, read for the account DTO: provider_account.go:167, provider_account_own_api.go:129")},
			{Name: colPPHomeGeneration, Kind: model.KindInt, Nullable: true},
			// The person whose own login this is (a bare account id), written only by the
			// person's own create (CreateOwnProviderAccount) under the account fence.
			{Name: colPPSharedProvider, Kind: model.KindBool, Nullable: true},
			{Name: colPPOwnerRef, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassAuthority)},
			{Name: colPPReleaseRef, Kind: model.KindText, Nullable: true, Principal: model.None("an optional provider binary release reference, shown only: provider_account.go:170, provider_account_api.go:18")},
			{Name: colPPPendingRelease, Kind: model.KindText, Nullable: true, Principal: model.None("an optional pending provider binary release reference, shown only: provider_account.go:171, provider_account_api.go:18")},
			{Name: colPPIsolationLevel, Kind: model.KindText, Nullable: true, Principal: model.None("shared or dedicated process isolation label, not human authority: provider_account.go:172, provider_account_api.go:17")},
			{Name: colPPOSUser, Kind: model.KindText, Nullable: true, Principal: model.None("an optional operating-system service user label, never resolved to an Olivares principal: provider_account.go:173, provider_account_api.go:17")},
			// Appended last and nullable: the additive reconcile adds both to an existing
			// table, and NULL reads as "none chosen", today's behavior.
			{Name: colPPBinaryPath, Kind: model.KindText, Nullable: true, Principal: model.None("an absolute path of a tool executable the engine detected, chosen by a superadmin, never resolved to a principal: provider_profile.go:808, provider_profile_launch_terms.go:194")},
			{Name: colPPLaunchArgs, Kind: model.KindText, Nullable: true, Principal: model.None("tool launch flags on the engine's allow-list, never a credential or principal: provider_profile.go:809, provider_profile_launch_terms.go:152")},
			{Name: colPPLaunchEnv, Kind: model.KindText, Nullable: true, Principal: profileLaunchEnvContent},
			// Appended last and nullable: the additive reconcile adds it, and NULL is none.
			{Name: colPPIdleCompactMinutes, Kind: model.KindInt, Nullable: true},
			// Appended last and nullable: the additive reconcile adds both, and NULL is none.
			{Name: colPPSeatNeededPeople, Kind: model.KindText, Nullable: true, Principal: pdeclProfileSeatNeededPeople},
			{Name: colPPSeatNeededOthers, Kind: model.KindText, Nullable: true, Principal: pdeclProfileSeatNeededOthers},
			// Appended last and nullable: the additive reconcile adds both, and NULL is none.
			{Name: colPPDefaultModel, Kind: model.KindText, Nullable: true, Principal: model.None("a model id a new session of the profile starts on, never resolved to a principal: provider_profile_defaults.go:51, provider_profile_defaults.go:91")},
			{Name: colPPDefaultEffort, Kind: model.KindText, Nullable: true, Principal: model.None("an effort level a new session of the profile runs at, never resolved to a principal: provider_profile_defaults.go:60, provider_profile_defaults.go:94")},
		},
		Indexes: []model.IndexSpec{
			{Name: "sessions_provider_profile_ref_uniq", Columns: []string{model.ColTenantID, colPPRef}, Unique: true},
			// THE guarantee: one active/disabled profile per (environment, driver,
			// config_home). Concurrent creates of one home converge on ONE id because
			// the losing insert fails here, not because two writers agreed.
			{Name: "sessions_provider_profile_home_uniq", Columns: []string{model.ColTenantID, colPPHomeSlot}, Unique: true},
		},
		// A profile belongs to its tenant and environment, never to a workspace, so it
		// declares no workspace lineage. A person's own account (owner_ref, a bare
		// account id) is theirs wherever they are placed: a person in a department reads
		// their own accounts and no other profile. A shared profile, whose
		// owner_ref is unset, stays out of a confined read.
		OwnerLineage: model.OwnerLineageSpec{Column: colPPOwnerRef, Encoding: model.OwnerLineageUserID},
	}); err != nil {
		return err
	}
	if err := m.registerProviderBindingSchema(reg); err != nil {
		return err
	}
	// The provider RECORD plane. It is declared beside the profile because the
	// two are one subject — a profile says which home a child runs under and a
	// record says which credential it runs with — and because a record is reachable
	// only through the profile that names it.
	if err := m.registerProviderRecordSchema(reg); err != nil {
		return err
	}
	return m.registerProviderAliasSchema(reg)
}

// --- validation ---------------------------------------------------------------

// normalizeDriverKey lower-cases and validates a provider driver key. The set is
// OPEN on purpose (the same property SessionBinding.Provider has): a new engine
// must not need an edit here. What is closed is the SHAPE, so a key can be used
// as a scope component and compared byte for byte.
func normalizeDriverKey(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", badRequest("driver is required")
	}
	if len(s) > maxDriverKeyLen {
		return "", badRequest("driver is too long")
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case i > 0 && (r == '-' || r == '_' || r == '.'):
		default:
			return "", badRequest("driver may use only lowercase letters, digits and - _ .")
		}
	}
	return s, nil
}

// validEnvironmentRef bounds an execution-environment reference: printable,
// no whitespace, no separator the home slot or a scope string uses.
func validEnvironmentRef(s string) bool {
	if s == "" || len(s) > maxEnvironmentRefLen || s != strings.TrimSpace(s) {
		return false
	}
	for _, r := range s {
		if r < 0x21 || r == 0x7f || r == ':' || r == '|' {
			return false
		}
	}
	return true
}

// canonicalHome validates a profile home ON THIS NODE: absolute, cleaned, its
// symlinks resolved to the real directory, existing and a directory. It never
// creates a missing home — an empty fallback home would silently give a session
// a fresh identity that nobody configured. The returned path is what the row
// stores and what the child receives; the child never re-resolves an operator's
// alias to some other destination.
func canonicalHome(field, p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", badRequest(field + " is required")
	}
	if len(p) > maxProfilePathLen {
		return "", badRequest(field + " is too long")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", badRequest(field + " contains a control character")
		}
	}
	if !filepath.IsAbs(p) {
		return "", badRequest(field + " must be an absolute path")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", &runErr{http.StatusUnprocessableEntity, field + " does not exist on this execution environment (a missing home is never created as a fallback)"}
		}
		return "", &runErr{http.StatusUnprocessableEntity, field + " is not accessible on this execution environment"}
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return "", &runErr{http.StatusUnprocessableEntity, field + " is not accessible on this execution environment"}
	}
	if !st.IsDir() {
		return "", &runErr{http.StatusUnprocessableEntity, field + " is not a directory"}
	}
	return resolved, nil
}

// kernelPath reports a path under the file systems the kernel makes: what is there
// belongs to running processes and devices, and is no home.
func kernelPath(path string) bool {
	for _, dir := range []string{"/proc", "/sys", "/dev"} {
		if rel, err := filepath.Rel(dir, filepath.Clean(path)); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// followHome follows the links of a path one at a time. It returns where the path ends, and
// whether the path or any step of it is a kernelPath: /proc/self/fd/7 itself leads to an
// ordinary directory that a process holds open, so its end says nothing.
func followHome(path string) (end string, kernel bool) {
	if !strings.HasPrefix(path, "/") { // canonicalHome judges it, as any home on Windows
		return path, false
	}
	at, rest := "/", strings.Split(filepath.Clean(path), "/")
	for links := 0; len(rest) > 0; {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, name)
		if kernelPath(next) {
			return next, true
		}
		target, err := os.Readlink(next)
		if err != nil { // no link, or nothing this account can see
			at = next
			continue
		}
		if links++; links > 255 {
			return path, false // canonicalHome refuses it
		}
		if strings.HasPrefix(target, "/") {
			at = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	return at, false
}

// UseProfileHomesRoot late-binds the directory this node creates the HOME of a
// tool's-own-login profile under (the composition root passes
// <data-dir>/profile-homes). Empty keeps such a profile refused.
func (m *Module) UseProfileHomesRoot(root string) {
	root = strings.TrimSpace(root)
	if root != "" && !filepath.IsAbs(root) {
		root = ""
	}
	m.profileHomesRoot = root
	m.nameHomesFolder(root)
}

// standardConfigDir is a supported session driver's configuration directory.
func standardConfigDir(driver string) (string, bool) {
	facts, ok := driverfacts.Lookup(driver)
	return filepath.FromSlash(facts.ConfigDir), ok && facts.Session
}

// ToolLoginHome is where a tenant's own login of a tool lives on this node: a HOME
// the product creates under its data directory (<root>/<tenant>/<driver>), and the
// tool's standard configuration directory inside it. The console's sign-in writes
// the login there and reads its status there; an own-login profile runs on it.
//
// Nothing here reads the engine's HOME or inherits CLAUDE_CONFIG_DIR, CODEX_HOME or
// the like from its environment. It is per tenant: a subscription one organization
// signs in never serves another. The login the tool already has for the engine's user
// is a separate answer, for the node's only person (serverLoginUsable).
func ToolLoginHome(root string, tenant model.TenantID, driver string) (home, configDir string, ok bool) {
	rel, known := standardConfigDir(driver)
	root = strings.TrimSpace(root)
	if !known || root == "" || !filepath.IsAbs(root) || tenant.IsZero() || tenant.IsSystem() {
		return "", "", false
	}
	t := tenant.String()
	if t == "" || t == "." || t == ".." || strings.ContainsAny(t, `/\`) {
		return "", "", false
	}
	home = filepath.Join(filepath.Clean(root), t, driver)
	return home, filepath.Join(home, rel), true
}

// refuseForeignToolLogin keeps a tool login with the organization and the tool that
// signed it in (SR2 on 65d841a1): a home under <tool-logins>/ that is not under this
// tenant's own <tool-logins>/<tenant>/<driver>/ is refused, at registration and at
// every launch and resume. A home outside <tool-logins>/ keeps its own contract.
func (m *Module) refuseForeignToolLogin(tenant model.TenantID, driver string, homes ...string) error {
	root := strings.TrimSpace(m.toolLoginsRoot)
	if root == "" {
		return nil
	}
	roots := []string{filepath.Clean(root)}
	if resolved, err := filepath.EvalSymlinks(root); err == nil && resolved != roots[0] {
		roots = append(roots, resolved)
	}
	within := func(dir, path string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	for _, home := range homes {
		home = filepath.Clean(strings.TrimSpace(home))
		if home == "." || home == "" {
			continue
		}
		for _, r := range roots {
			if !within(r, home) {
				continue
			}
			if tenant.IsZero() || !within(filepath.Join(r, tenant.String()), home) {
				return forbiddenErr("that tool login belongs to another organization; sign the tool in for this organization under AI tools")
			}
			if driver == "" || !within(filepath.Join(r, tenant.String(), driver), home) {
				return forbiddenErr("that login belongs to another tool; each tool signs in with its own login")
			}
		}
	}
	return nil
}

// usesOwnToolLogin reports a run on the organization's own login of its tool
// (ToolLoginHome), the instance the providers view names
// driverfacts.OlivaresLoginInstance. Only the PATH is compared, as in
// usesServerUserLogin; no file under it is opened.
func (m *Module) usesOwnToolLogin(tenant model.TenantID, driver, authSource, configHome string) bool {
	if authSource != AuthSourceAccountHome || strings.TrimSpace(configHome) == "" {
		return false
	}
	_, want, ok := m.OwnToolLoginHomes(tenant, driver)
	if !ok {
		return false
	}
	// The plain path first: it decides the common case without touching the
	// file system on every run a list renders.
	have := filepath.Clean(configHome)
	if have == filepath.Clean(want) {
		return true
	}
	// Only the tool-logins root can be a link (as refuseForeignToolLogin reads it):
	// a home not ending in <tenant>/<driver>/<config dir> is another login, and the
	// file system is not asked.
	if rel, err := filepath.Rel(filepath.Clean(strings.TrimSpace(m.toolLoginsRoot)), want); err == nil &&
		!strings.HasSuffix(have, string(filepath.Separator)+rel) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(want)
	return err == nil && have == resolved
}

// serverLoginUsable reports a profile that may run on the login the tool already has for
// the engine's user: Claude Code or Codex, whose login is all in the configuration home,
// so the child's HOME is the one the product made for this profile; and the node's only
// person, in its only organization (ServerLoginOpen). Anyone else on the node could read
// that person's login from a session, as a session reads its own. It is asked at every
// launch and resume: a second person closes it. A policy that cannot answer closes it.
func (m *Module) serverLoginUsable(tenant model.TenantID, prof ProviderProfile) bool {
	if m.ServerLoginOpen == nil || m.profileHomesRoot == "" || (prof.Driver != providerDriverClaude && prof.Driver != providerDriverCodex) {
		return false
	}
	own, err := filepath.EvalSymlinks(filepath.Join(m.profileHomesRoot, prof.Ref))
	if err != nil || own != prof.UserHome {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverLoginPolicyTimeout)
	defer cancel()
	return m.ServerLoginOpen(ctx, tenant)
}

// serverLoginPolicyTimeout bounds the policy's store read: a launch and a profile list
// have no request context here.
const serverLoginPolicyTimeout = 5 * time.Second

// serverUserLoginSentence refuses a profile that runs on this server's user login.
const serverUserLoginSentence = "This profile uses this server's user login; sign in again to use a product login."

// usesServerUserLogin reports an own-login profile whose configuration home is the
// engine user's own tool directory (~/.claude, ~/.codex, ~/.grok,
// ~/.config/opencode). Cursor also keeps its credential below HOME, so its user home
// must not be the engine user's either. Only PATHs are compared; no file is opened.
func usesServerUserLogin(driver, authSource, configHome, userHome string) bool {
	rel, ok := standardConfigDir(driver)
	if !ok || authSource != AuthSourceAccountHome || strings.TrimSpace(configHome) == "" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return false
	}
	engineHome := filepath.Clean(home)
	if resolved, err := filepath.EvalSymlinks(engineHome); err == nil {
		engineHome = resolved
	}
	if driver == providerDriverCursor && filepath.Clean(userHome) == engineHome {
		return true
	}
	want := filepath.Join(filepath.Clean(home), rel)
	if resolved, err := filepath.EvalSymlinks(want); err == nil {
		want = resolved
	}
	return filepath.Clean(configHome) == filepath.Clean(want) || filepath.Clean(configHome) == filepath.Join(filepath.Clean(home), rel)
}

// UseToolLoginsRoot late-binds the directory the tools' own logins live under
// (the composition root passes <data-dir>/tool-logins). Empty refuses an
// own-login profile that names no homes: there is no fallback to the engine
// user's home.
func (m *Module) UseToolLoginsRoot(root string) {
	root = strings.TrimSpace(root)
	if root != "" && !filepath.IsAbs(root) {
		root = ""
	}
	m.toolLoginsRoot = root
	m.nameHomesFolder(root)
}

// ownLoginConfigHome is the tool's own-login configuration directory on this
// node, created (0700) when missing.
func (m *Module) ownLoginConfigHome(tenant model.TenantID, driver string) (string, error) {
	if _, ok := standardConfigDir(driver); !ok {
		return "", badRequest("config_home and user_home are required for this driver")
	}
	home, configHome, ok := ToolLoginHome(m.toolLoginsRoot, tenant, driver)
	if !ok {
		return "", &runErr{http.StatusUnprocessableEntity, "this node has no directory for the tools' own logins; name config_home and user_home"}
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", &runErr{http.StatusUnprocessableEntity, "the tool's login directory could not be created on this execution environment"}
	}
	_ = os.Chmod(filepath.Dir(home), 0o700) // the tenant's directory holds its logins only
	if err := os.MkdirAll(configHome, 0o700); err != nil {
		return "", &runErr{http.StatusUnprocessableEntity, "the tool's login directory could not be created on this execution environment"}
	}
	return configHome, nil
}

// standardAccountHomes picks the homes of a profile that asks for the tool's own
// login and names none. The configuration home is the tool's own login on this
// node (ToolLoginHome: under the data directory, where the console's sign-in runs
// the tool's login), never the engine user's. HOME is a directory the product
// creates for this profile (<profile homes root>/<profile ref>, 0700), so a
// session never runs with the operator's ~/.ssh, other projects or dotfiles as
// its home. Only the tool's own variable (CLAUDE_CONFIG_DIR, CODEX_HOME, …)
// points at the login. OpenCode, Cursor and Muse Code store auth under HOME, so their
// default profiles share the product-created login HOME instead.
// providerDriverMuse is Muse Code, a driver of the generic ACP driver (driverfacts row muse-code).
const providerDriverMuse = "muse-code"

func (m *Module) standardAccountHomes(tenant model.TenantID, driver, ref string) (configHome, userHome string, err error) {
	if _, ok := standardConfigDir(driver); !ok {
		return "", "", badRequest("config_home and user_home are required for this driver")
	}
	if m.profileHomesRoot == "" {
		return "", "", &runErr{http.StatusUnprocessableEntity, "this node has no directory for a profile's own home; name config_home and user_home"}
	}
	if configHome, err = m.ownLoginConfigHome(tenant, driver); err != nil {
		return "", "", err
	}
	userHome = filepath.Join(m.profileHomesRoot, ref)
	if driver == providerDriverOpenCode || driver == providerDriverCursor || driver == providerDriverMuse {
		// OPENCODE_CONFIG_DIR does not relocate auth.json, CURSOR_CONFIG_DIR moves only
		// cli-config.json, and Muse Code keeps auth.json under HOME/.config/muse while its
		// variable (XDG_DATA_HOME) names only its data: the login of each lives under HOME.
		// Its own login and its session must share that HOME.
		userHome, _, _ = ToolLoginHome(m.toolLoginsRoot, tenant, driver)
	}
	if err := os.MkdirAll(userHome, 0o700); err != nil {
		return "", "", &runErr{http.StatusUnprocessableEntity, "the profile's home directory could not be created on this execution environment"}
	}
	return configHome, userHome, nil
}

// managedProfileHomes picks the homes of a profile whose credential the engine
// injects (an API key from Providers) and that names none. Both are the
// product's own: HOME is <profile homes root>/<profile ref> and the tool's
// configuration directory sits inside it, so a key-backed session never shares
// the tool's own login folder with the operator's subscription sign-in.
func (m *Module) managedProfileHomes(driver, ref string) (configHome, userHome string, err error) {
	rel, ok := standardConfigDir(driver)
	if !ok {
		return "", "", badRequest("config_home and user_home are required for this driver")
	}
	if m.profileHomesRoot == "" {
		return "", "", &runErr{http.StatusUnprocessableEntity, "this node has no directory for a profile's own home; name config_home and user_home"}
	}
	userHome = filepath.Join(m.profileHomesRoot, ref)
	configHome = filepath.Join(userHome, rel)
	if err := os.MkdirAll(configHome, 0o700); err != nil {
		return "", "", &runErr{http.StatusUnprocessableEntity, "the profile's home directory could not be created on this execution environment"}
	}
	return configHome, userHome, nil
}

// revalidateHome re-checks an already-canonical stored home before a launch or a
// resume: it must still exist, still be a directory and still resolve to itself.
// A home that moved (an alias now pointing elsewhere) is a different location,
// and a launch into it would be a launch into an identity nobody registered.
func revalidateHome(field, stored string) error {
	resolved, err := canonicalHome(field, stored)
	if err != nil {
		return err
	}
	if resolved != stored {
		return &runErr{http.StatusConflict, field + " no longer resolves to the registered location"}
	}
	return nil
}

func validDisplayName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > maxProfileDisplayName {
		return "", badRequest("display_name is too long")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", badRequest("display_name contains a control character")
		}
	}
	return s, nil
}

// activeHomeSlot encodes the uniqueness key of a live (active or disabled) home.
func activeHomeSlot(envRef, driver, configHome string) string {
	return homeSlotVersion + homeSlotSep + envRef + homeSlotSep + driver + homeSlotSep + configHome
}

func retiredHomeSlot(ref string) string { return retiredSlotPrefix + ref }

// retireProfileRecord is the one write that retires a profile: its state, its home slot
// freed for a new profile, and when. The retire route (PatchProfile) and the removal of
// a person's own accounts (retireOwnAccountsOf) both make it.
func retireProfileRecord(rec model.Record, ref string, at time.Time) {
	rec[colPPState] = ProfileRetired
	rec[colPPHomeSlot] = retiredHomeSlot(ref)
	rec[colPPRetiredAt] = model.NewTimestamp(at).String()
}

func newProfileRef() string { return profileRefPrefix + string(model.NewID()) }

// validProfileRef bounds the opaque id a caller presents so a lookup never
// scans on garbage.
func validProfileRef(ref string) bool {
	if !strings.HasPrefix(ref, profileRefPrefix) || len(ref) > 128 {
		return false
	}
	id, err := model.ParseID(strings.TrimPrefix(ref, profileRefPrefix))
	return err == nil && !id.IsZero()
}

// --- local execution environment ---------------------------------------------

// UseExecutionEnvironmentRef late-binds this node's PERSISTENT local execution
// environment identity, resolved by the composition root from node-local state
// (never from the license, a region, a tenant or a shared database row). Empty
// keeps the profiled path deny-closed: nothing here derives a host id from a
// hostname, a cwd or a user name.
func (m *Module) UseExecutionEnvironmentRef(ref string) {
	ref = strings.TrimSpace(ref)
	if ref != "" && !validEnvironmentRef(ref) {
		if m.log != nil {
			m.log.Warn("sessions: execution environment ref is not usable; profiled launches stay deny-closed")
		}
		return
	}
	m.rt.environmentRef = ref
}

// ExecutionEnvironmentRef reports the bound local environment ("" = none).
func (m *Module) ExecutionEnvironmentRef() string { return m.rt.environmentRef }

func (m *Module) localEnvironment() (string, error) {
	if m.rt.environmentRef == "" {
		return "", ErrEnvironmentUnavailable
	}
	return m.rt.environmentRef, nil
}

// --- store operations ---------------------------------------------------------

func profileFromRecord(rec model.Record) ProviderProfile {
	policy := decodeSessionPolicy(rec)
	programs, registries, egressHosts, packagesOK := decodeProfilePackages(rec)
	devices, devicesOK := decodeSessionDevices(rec)
	return ProviderProfile{
		ID:                    model.ID(rec.String(model.ColID)),
		Tenant:                model.TenantID(rec.String(model.ColTenantID)),
		Ref:                   rec.String(colPPRef),
		Driver:                rec.String(colPPDriver),
		EnvironmentRef:        rec.String(colPPEnvRef),
		ConfigHome:            rec.String(colPPConfigHome),
		UserHome:              rec.String(colPPUserHome),
		MaxDataClass:          rec.String(colPPMaxDataClass),
		DisplayName:           rec.String(colPPDisplayName),
		Accent:                rec.String(colPPAccent),
		AccountName:           rec.String(colPPAccountName),
		HomeMode:              rec.String(colPPHomeMode),
		State:                 rec.String(colPPState),
		AuthSource:            rec.String(colPPAuthSource),
		ProviderRecordRef:     rec.String(colPPProviderRecordRef),
		SessionTools:          policy.Tools,
		SessionToolsDeclared:  policy.ToolsDeclared,
		SessionPermissionMode: policy.PermissionMode,
		SessionWorkGrant:      rec.String(colPPSessionWorkGrant),
		SessionPrograms:       programs,
		SessionRegistries:     registries,
		SessionEgressHosts:    egressHosts,
		SessionDevices:        devices,
		AutoCompactWindow:     int(rec.Int(colPPAutoCompactWindow)),
		BinaryPath:            rec.String(colPPBinaryPath),
		LaunchArgs:            decodeLaunchArgs(rec.String(colPPLaunchArgs)),
		LaunchEnv:             decodeLaunchEnv(rec.String(colPPLaunchEnv)),
		IdleCompactMinutes:    int(rec.Int(colPPIdleCompactMinutes)),
		DefaultModel:          rec.String(colPPDefaultModel),
		DefaultEffort:         rec.String(colPPDefaultEffort),
		OwnerRef:              rec.String(colPPOwnerRef),
		SharedProvider:        rec.Bool(colPPSharedProvider),
		SeatNeededBy:          seatNeededBy(rec),
		packagesUnreadable:    !packagesOK || !devicesOK,
		Version:               rec.Int(model.ColVersion),
		CreatedAt:             rec.String(model.ColCreatedAt),
		UpdatedAt:             rec.String(model.ColUpdatedAt),
		RetiredAt:             rec.String(colPPRetiredAt),
		SignedInAt:            rec.String(colPPSignedInAt),
	}
}

// findProfileRec reads one profile row by its opaque ref within a scope.
func findProfileRec(ctx context.Context, sc store.Scope, ref string) (model.Record, error) {
	repo, err := sc.Ext(providerProfileKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colPPRef, ref)}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, ErrProfileNotFound
	}
	return recs[0], nil
}

// profileRecByID reads one profile row by its row id within a scope: the one read of a
// profile a confined Scope answers, when the request's admission named that row
// (api.WithAdmittedRow).
func profileRecByID(ctx context.Context, sc store.Scope, id model.ID) (model.Record, error) {
	repo, err := sc.Ext(providerProfileKind)
	if err != nil {
		return nil, err
	}
	rec, err := repo.Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrProfileNotFound
	}
	return rec, err
}

// validateRecordBinding resolves the PROVIDER RECORD a profile wants to bind and
// refuses, deny-closed, an unknown ref, a revoked record and a credential this
// driver's CLI cannot read.
//
// It runs inside the SAME transaction that writes the binding, and that is not
// tidiness: reading the record first and writing the binding afterwards leaves a
// window in which the record is revoked between the two, and the profile ends up
// naming a credential the plane already withdrew.
//
// The same check runs AGAIN at launch (mintLaunchAuthority). A check that only runs
// at write time is a check that expires: a record can be revoked, and a driver's
// operability can change, between binding a profile and launching it.
// validateRecordBinding checks that a profile of driver may run on the record ref and
// returns the person the record belongs to ("" for one nobody owns): a profile on a key a
// person added is that person's own (provider_record_owner.go).
func validateRecordBinding(ctx context.Context, sc store.Scope, driver, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	if !validProviderRecordRef(ref) {
		return "", ErrProviderRecordNotFound
	}
	rec, err := findProviderRecordRec(ctx, sc, ref)
	if err != nil {
		return "", err
	}
	if rec.String(colPRState) != ProviderRecordActive {
		return "", providerRecordUnusable(rec.String(colPRState))
	}
	// A person's own record runs their own account only, which the adoption binds in the
	// record's own transaction: no profile is put on it afterwards (provider_record_owner.go).
	if rec.String(colPROwnerAccount) != "" {
		return "", errOwnedRecordBinding
	}
	if !modelprovider.NativeService(rec.String("service")) {
		return "", errServiceProviderNative
	}
	if !recordServesDriver(rec.String(colPRKind), rec.String(colPRBaseURL), rec.String("service"), driver) {
		return "", &runErr{http.StatusUnprocessableEntity, recordDriverRefusal(driver, rec.String(colPRDisplayName), rec.String(colPRKind), rec.String(colPRBaseURL), rec.String("service"))}
	}
	return rec.String(colPROwnerPerson), nil
}

// refuseKeyUnderOwnLogin is the coherence rule for a profile's credential: a key
// from Providers is used by a managed credential only, so a profile that would
// carry one under the tool's own login is refused rather than stored unused
// . Nothing at launch reads a record under an own-login profile.
func refuseKeyUnderOwnLogin(source, recordRef string) error {
	if source == AuthSourceAccountHome && strings.TrimSpace(recordRef) != "" {
		return &runErr{http.StatusUnprocessableEntity,
			"This profile uses the tool's own login; to use a key from Providers, choose 'Managed provider credential'."}
	}
	return nil
}

// CreateProfile registers a new profile for a home on THIS environment. The
// paths are validated here, on the node that owns them, never trusted from the
// request; the request carries no environment, home slot, state or credential
// the server did not compute. A concurrent create of the same home loses on the
// unique index and is answered as the conflict it is.
func (m *Module) CreateProfile(ctx context.Context, tenant model.TenantID, in CreateProfileInput) (ProviderProfile, error) {
	if m.Data == nil {
		return ProviderProfile{}, errNoData
	}
	if err := validateDataClass(in.MaxDataClass); err != nil {
		return ProviderProfile{}, err
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ProviderProfile{}, err
	}
	if want := strings.TrimSpace(in.EnvironmentRef); want != "" && want != env {
		return ProviderProfile{}, &runErr{http.StatusUnprocessableEntity, "a profile for another execution environment must be created on that environment; this node cannot validate its homes"}
	}
	driver, err := normalizeDriverKey(in.Driver)
	if err != nil {
		return ProviderProfile{}, err
	}
	authSource, err := normalizeAuthSource(in.AuthSource)
	if err != nil {
		return ProviderProfile{}, err
	}
	ref := newProfileRef()
	productMade := strings.TrimSpace(in.ConfigHome) == "" && strings.TrimSpace(in.UserHome) == ""
	if productMade {
		switch authSource {
		case AuthSourceAccountHome:
			in.ConfigHome, in.UserHome, err = m.standardAccountHomes(tenant, driver, ref)
		case AuthSourceManagedInjection:
			in.ConfigHome, in.UserHome, err = m.managedProfileHomes(driver, ref)
		}
		if err != nil {
			return ProviderProfile{}, err
		}
	}
	rawConfigHome := strings.TrimSpace(in.ConfigHome)
	rawUserHome := strings.TrimSpace(in.UserHome)
	configEnd, configKernel := followHome(rawConfigHome)
	userEnd, userKernel := followHome(rawUserHome)
	if !productMade && (configKernel || userKernel) {
		field := "config_home"
		if !configKernel {
			field = "user_home"
		}
		return ProviderProfile{}, &runErr{http.StatusUnprocessableEntity, field + " is or leads through /proc, /sys or /dev; choose a directory on disk"}
	}
	configHome, err := canonicalHome("config_home", in.ConfigHome)
	if err != nil {
		return ProviderProfile{}, err
	}
	userHome, err := canonicalHome("user_home", in.UserHome)
	if err != nil {
		return ProviderProfile{}, err
	}
	if !productMade && runtime.GOOS != "windows" && (configHome != configEnd || userHome != userEnd) {
		return ProviderProfile{}, &runErr{http.StatusConflict, "a link in the path of a home changed while it was checked; try again"}
	}
	name, err := validDisplayName(in.DisplayName)
	if err != nil {
		return ProviderProfile{}, err
	}
	recordRef := strings.TrimSpace(in.ProviderRecordRef)
	if err := refuseKeyUnderOwnLogin(authSource, recordRef); err != nil {
		return ProviderProfile{}, err
	}
	policyTools, policyMode, err := validateSessionPolicyInput(
		driver, in.SessionTools, in.SessionToolsDeclared, in.SessionPermissionMode)
	if err != nil {
		return ProviderProfile{}, err
	}
	programs, registries, egressHosts, err := validateProfilePackagesInput(in.SessionPrograms, in.SessionRegistries, in.SessionEgressHosts,
		len(in.SessionPrograms)+len(in.SessionRegistries)+len(in.SessionEgressHosts) > 0, in.MayUseSecretEnv)
	if err != nil {
		return ProviderProfile{}, err
	}
	devices, err := validateSessionDevicesInput(in.SessionDevices, len(in.SessionDevices) > 0, in.MayUseSecretEnv)
	if err != nil {
		return ProviderProfile{}, err
	}
	if err := m.authorizeProfileWorkGrant(ctx, in.WorkGrantActor, tenant, in.SessionWorkGrant); err != nil {
		return ProviderProfile{}, err
	}
	grant, err := normalizeProfileWorkGrant(in.SessionWorkGrant)
	if err != nil {
		return ProviderProfile{}, err
	}
	// A profile on a key a person added is that person's own: the write names them.
	keyOwnerBefore, err := m.recordPerson(ctx, tenant, recordRef)
	if err != nil {
		return ProviderProfile{}, err
	}
	if !productMade {
		if authSource == AuthSourceAccountHome {
			// Preserve the 403 foreign-tool-login refusal contract for own-login profiles naming
			// another organization's or another tool's login under tool-logins.
			if err := m.refuseForeignToolLogin(tenant, driver, configHome, userHome); err != nil {
				return ProviderProfile{}, err
			}
		}
		// Homes someone named: never where this server keeps other people's homes, never inside
		// server data, and never overlapping a registered folder they do not solely own
		// (persons_homes.go). The owner is checked again in the write (errKeyOwnerMoved).
		named := ProviderProfile{Tenant: tenant, Ref: ref, EnvironmentRef: env, Driver: driver, ConfigHome: configHome, UserHome: userHome,
			DisplayName: name, State: ProfileActive, AuthSource: authSource, OwnerRef: keyOwnerBefore}
		redactOverlap := func(o *homeOverlap) *homeOverlap {
			if o == nil {
				return nil
			}
			cp := *o
			if cp.field == "user_home" && rawUserHome != "" {
				cp.home = filepath.Clean(rawUserHome)
			} else if cp.field == "config_home" && rawConfigHome != "" {
				cp.home = filepath.Clean(rawConfigHome)
			}
			return &cp
		}
		if err := m.rejectManagedRegistration(configHome, userHome); err != nil {
			return ProviderProfile{}, err
		}
		if o := m.peoplesHomesOverlap(named); o != nil {
			return ProviderProfile{}, errHomeOverPeoplesHomes(redactOverlap(o))
		}
		if o := m.nestedNamedHome(named); o != nil {
			return ProviderProfile{}, errHomeOverPeoplesHomes(redactOverlap(o))
		}
		if o := m.profileHomeServerDataOverlap(named); o != nil {
			return ProviderProfile{}, errHomeOverPeoplesHomes(redactOverlap(o))
		}
		if err := m.refuseHomeInFolders(ctx, tenant, named); err != nil {
			var re *runErr
			if errors.As(err, &re) {
				msg := re.msg
				if rawUserHome != "" && userHome != filepath.Clean(rawUserHome) {
					msg = strings.ReplaceAll(msg, userHome, filepath.Clean(rawUserHome))
				}
				if rawConfigHome != "" && configHome != filepath.Clean(rawConfigHome) {
					msg = strings.ReplaceAll(msg, configHome, filepath.Clean(rawConfigHome))
				}
				return ProviderProfile{}, &runErr{re.status, msg}
			}
			return ProviderProfile{}, err
		}
	}
	var out ProviderProfile
	err = m.mutateNamingOwner(ctx, tenant, keyOwnerBefore, func(sc store.Scope) error {
		repo, _, err := accountHomeAdmission(ctx, sc, tenant)
		if err != nil {
			return err
		}
		if err := m.rejectManagedRegistration(configHome, userHome); err != nil {
			return err
		}
		if err := m.refuseForeignToolLogin(tenant, driver, configHome, userHome); err != nil {
			return err
		}
		keyOwner, err := validateRecordBinding(ctx, sc, driver, recordRef)
		if err != nil {
			return err
		}
		if keyOwner != keyOwnerBefore {
			return errKeyOwnerMoved
		}
		if grant != nil {
			if workspace, err := sc.Workspaces().Get(ctx, grant.WorkspaceID); err != nil || workspace.Status != model.StatusActive {
				return badRequest("session work grant workspace is unavailable")
			}
		}
		rec := model.Record{
			colPPRef:          ref,
			colPPDriver:       driver,
			colPPEnvRef:       env,
			colPPConfigHome:   configHome,
			colPPUserHome:     userHome,
			colPPMaxDataClass: in.MaxDataClass,
			colPPDisplayName:  name,
			colPPState:        ProfileActive,
			colPPHomeSlot:     activeHomeSlot(env, driver, configHome),
			colPPAuthSource:   authSource,

			colPPProviderRecordRef: recordRef,
		}
		// A profile on a key a person added is that person's own, as the key is.
		setIf(rec, colPPOwnerRef, keyOwner)
		// Store only declared values. An absent tool declaration uses the tool's
		// default surface; the JSON array [] explicitly disables built-in tools.
		setIf(rec, colPPSessionWorkGrant, encodeProfileWorkGrant(grant))
		setIf(rec, colPPSessionTools, policyTools)
		setIf(rec, colPPSessionPermissionMode, policyMode)
		setIf(rec, colPPSessionPrograms, programs)
		setIf(rec, colPPSessionRegistries, registries)
		setIf(rec, colPPSessionEgressHosts, egressHosts)
		setIf(rec, colPPSessionDevices, devices)
		created, err := repo.Create(ctx, rec)
		if err != nil {
			return err
		}
		out = profileFromRecord(created)
		if in.MaxDataClass != "" {
			if err := appendProfileMaxDataClassAudit(ctx, sc, in.WorkGrantActor, out, ""); err != nil {
				return err
			}
		}
		if egressHosts != "" {
			if err := appendProfileEgressHostsAudit(ctx, sc, in.WorkGrantActor, out); err != nil {
				return err
			}
		}
		if devices != "" {
			if err := appendProfileDevicesAudit(ctx, sc, in.WorkGrantActor, out); err != nil {
				return err
			}
		}
		if len(in.SessionWorkGrant) != 0 {
			return appendProfileWorkGrantAudit(ctx, sc, in.WorkGrantActor, out.ID, grant)
		}
		return nil
	})
	if errors.Is(err, store.ErrConflict) {
		return ProviderProfile{}, ErrProfileHomeTaken
	}
	if err != nil {
		return ProviderProfile{}, err
	}
	// A HOME the administrator named keeps people's homes in its persons folder: it is made now
	// and covered for every confined child from now on (persons_cover.go).
	m.namePersonsRootOf(out)
	return out, nil
}

// GetProfile reads one profile by ref.
func (m *Module) GetProfile(ctx context.Context, tenant model.TenantID, ref string) (ProviderProfile, error) {
	rec, err := m.profileRecord(ctx, tenant, ref)
	if err != nil {
		return ProviderProfile{}, err
	}
	return profileFromRecord(rec), nil
}

func (m *Module) profileRecord(ctx context.Context, tenant model.TenantID, ref string) (model.Record, error) {
	if m.Data == nil {
		return nil, errNoData
	}
	if !validProfileRef(ref) {
		return nil, ErrProfileNotFound
	}
	var rec model.Record
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		var err error
		rec, err = findProfileRec(ctx, sc, ref)
		return err
	})
	return rec, err
}

// ListProfiles returns the tenant's profiles, newest first, optionally narrowed
// to one state. It pages by the store's keyset cursor.
func (m *Module) ListProfiles(ctx context.Context, tenant model.TenantID, state string, q model.Query) ([]ProviderProfile, model.Page, error) {
	if m.Data == nil {
		return nil, model.Page{}, errNoData
	}
	if state != "" {
		q.Filters = append(q.Filters, eq(colPPState, state))
	}
	var out []ProviderProfile
	var page model.Page
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		recs, p, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		out = make([]ProviderProfile, 0, len(recs))
		for _, rec := range recs {
			out = append(out, profileFromRecord(rec))
		}
		page = p
		return nil
	})
	return out, page, err
}

// ProfilePatch is the ONLY mutation a profile accepts after creation: a new
// label and/or a lifecycle transition. Everything else is identity.
type ProfilePatch struct {
	MaxDataClass *string
	DisplayName  *string
	State        *string
	// AuthSource re-authorizes (or withdraws, with "") the profile's
	// authentication source. It is not identity, so it does not create a new
	// profile; it does not reach a LIVE process either — a running child keeps the
	// source its own launch was authorized under, and the next launch resolves the
	// current one.
	AuthSource *string
	// ProviderRecordRef binds (or unbinds, with "") the provider record this
	// profile's managed launches use. Like AuthSource it is an authorization and
	// not identity, and like AuthSource it does not reach a LIVE process: a running
	// child keeps the record its own launch resolved.
	ProviderRecordRef *string
	// SessionTools re-declares the tool surface, and a non-nil pointer to a nil
	// slice withdraws the declaration (back to the tool's default surface). Like
	// the two above it is an authorization and not identity, and it does not reach
	// a live child: a running session keeps the surface its own launch was given.
	SessionTools *[]string
	// SessionPermissionMode re-declares the permission mode; "" withdraws it.
	SessionPermissionMode *string
	SessionWorkGrant      json.RawMessage
	WorkGrantActor        auth.Principal
	// SessionPrograms, SessionRegistries and SessionEgressHosts re-declare the
	// programs, package registries and egress hosts; an empty list withdraws the
	// declaration. Like the tool policy, they do not reach a live child.
	SessionPrograms    *[]string
	SessionRegistries  *[]SessionRegistry
	SessionEgressHosts *[]string
	// SessionDevices re-declares the named device allowances; an empty list withdraws them.
	// Like the declarations above it does not reach a live child.
	SessionDevices *[]SessionDevice
	// AutoCompactWindow declares the Claude Code auto-compact window in tokens
	// (100000 to 1000000); 0 withdraws it. Like the policy above it does not reach a
	// live child.
	AutoCompactWindow *int
	// BinaryPath chooses the executable the profile's launches run: "" withdraws the
	// choice. Only a superadmin (WorkGrantActor) may change it, and only to an
	// executable the engine detected for the profile's tool.
	BinaryPath *string
	// LaunchArgs re-declares the extra launch arguments; an empty list withdraws them.
	LaunchArgs *[]string
	// LaunchEnv re-declares the extra environment variables; an empty object withdraws them.
	LaunchEnv *map[string]string
	// IdleCompactMinutes declares the idle window in minutes (1 to 1440); 0 withdraws it.
	IdleCompactMinutes *int
	// DefaultModel and DefaultEffort declare the defaults of the profile's new sessions;
	// "" withdraws one. Like the policy above they do not reach a live child.
	DefaultModel  *string
	DefaultEffort *string
	// MayUseSecretEnv: as CreateProfileInput's.
	MayUseSecretEnv bool
	// RegistryStepUp refuses SessionRegistries that give a secret to an address the profile does
	// not give it to (bindsRegistryToken). The route sets it for a caller without the step-up
	// storing the secret asks (secretStepUp).
	RegistryStepUp error
	// AdmittedOwner, when set, is the owner the route authorized the caller on. The write
	// refuses a profile whose owner has changed since, as a profile the caller cannot reach.
	AdmittedOwner *string
}

// PatchProfile renames and/or transitions a profile in ONE validated transaction.
// Rename keeps id and home. active↔disabled is reversible. Retire is final: it
// frees the home slot for a NEW id and stamps retired_at; nothing else is rewritten
// — runs, aliases and history keep pointing at this id.
func (m *Module) PatchProfile(ctx context.Context, tenant model.TenantID, ref string, p ProfilePatch) (ProviderProfile, error) {
	if m.Data == nil {
		return ProviderProfile{}, errNoData
	}
	if !validProfileRef(ref) {
		return ProviderProfile{}, ErrProfileNotFound
	}
	if p.State != nil && *p.State != ProfileActive {
		// Before the write as well as after it: a login that started earlier is not left to
		// take a code between the commit and the stop below.
		m.stopAccountSignIns(tenant, ref)
	}
	if p.MaxDataClass != nil {
		if err := validateDataClass(*p.MaxDataClass); err != nil {
			return ProviderProfile{}, err
		}
	}
	var name string
	if p.DisplayName != nil {
		n, err := validDisplayName(*p.DisplayName)
		if err != nil {
			return ProviderProfile{}, err
		}
		name = n
	}
	if p.State != nil {
		switch *p.State {
		case ProfileActive, ProfileDisabled, ProfileRetired:
		default:
			return ProviderProfile{}, badRequest("state must be active, disabled or retired")
		}
	}
	var authSource string
	if p.AuthSource != nil {
		a, err := normalizeAuthSource(*p.AuthSource)
		if err != nil {
			return ProviderProfile{}, err
		}
		authSource = a
	}
	var recordRef string
	if p.ProviderRecordRef != nil {
		recordRef = strings.TrimSpace(*p.ProviderRecordRef)
	}
	if p.SessionPermissionMode != nil {
		if mode := strings.TrimSpace(*p.SessionPermissionMode); mode != "" && !validPermissionModes[mode] {
			return ProviderProfile{}, badRequest("invalid permission_mode in the profile's session policy")
		}
	}
	if p.AutoCompactWindow != nil {
		if w := *p.AutoCompactWindow; w != 0 && (w < minAutoCompactWindow || w > maxAutoCompactWindow) {
			return ProviderProfile{}, badRequest(fmt.Sprintf(
				"auto_compact_window must be between %d and %d tokens, or 0 for the tool's default", minAutoCompactWindow, maxAutoCompactWindow))
		}
	}
	if p.IdleCompactMinutes != nil {
		if n := *p.IdleCompactMinutes; n < 0 || n > maxIdleCompactMinutes {
			return ProviderProfile{}, badRequest(fmt.Sprintf(
				"idle_compact_minutes must be between 1 and %d minutes, or 0 to withdraw it", maxIdleCompactMinutes))
		}
	}
	if err := m.authorizeProfileWorkGrant(ctx, p.WorkGrantActor, tenant, p.SessionWorkGrant); err != nil {
		return ProviderProfile{}, err
	}
	grant, grantErr := normalizeProfileWorkGrant(p.SessionWorkGrant)
	if grantErr != nil {
		return ProviderProfile{}, grantErr
	}
	var inPrograms, inEgressHosts []string
	var inRegistries []SessionRegistry
	if p.SessionPrograms != nil {
		inPrograms = *p.SessionPrograms
	}
	if p.SessionRegistries != nil {
		inRegistries = *p.SessionRegistries
	}
	if p.SessionEgressHosts != nil {
		inEgressHosts = *p.SessionEgressHosts
	}
	programs, registries, egressHosts, err := validateProfilePackagesInput(inPrograms, inRegistries, inEgressHosts,
		p.SessionPrograms != nil || p.SessionRegistries != nil || p.SessionEgressHosts != nil, p.MayUseSecretEnv)
	if err != nil {
		return ProviderProfile{}, err
	}
	var inDevices []SessionDevice
	if p.SessionDevices != nil {
		inDevices = *p.SessionDevices
	}
	devices, err := validateSessionDevicesInput(inDevices, p.SessionDevices != nil, p.MayUseSecretEnv)
	if err != nil {
		return ProviderProfile{}, err
	}
	var preCheckedAuth *string
	if p.BinaryPath != nil || p.AuthSource != nil {
		// Read the existing profile before the write so binary validation and named-HOME
		// authentication-source transition guards run outside the SQLite write transaction.
		current, err := m.GetProfile(ctx, tenant, ref)
		if err != nil {
			return ProviderProfile{}, err
		}
		if p.AdmittedOwner != nil && current.OwnerRef != *p.AdmittedOwner {
			return ProviderProfile{}, ErrProfileNotFound
		}
		if p.BinaryPath != nil {
			if err := m.validateBinaryPath(ctx, p.WorkGrantActor, current.Driver, *p.BinaryPath); err != nil {
				return ProviderProfile{}, err
			}
		}
		if p.AuthSource != nil && current.State != ProfileRetired && (p.State == nil || *p.State != ProfileRetired) {
			prevAuth := current.AuthSource
			preCheckedAuth = &prevAuth
			next := current
			next.AuthSource = authSource
			if p.DisplayName != nil {
				next.DisplayName = name
			}
			if p.State != nil {
				next.State = *p.State
			}
			if current.AuthSource != AuthSourceManagedInjection && next.AuthSource == AuthSourceManagedInjection {
				if o := m.peoplesHomesOverlap(next); o != nil {
					return ProviderProfile{}, errHomeOverPeoplesHomes(o)
				}
				if o := m.nestedNamedHome(next); o != nil {
					return ProviderProfile{}, errHomeOverPeoplesHomes(o)
				}
				if o := m.profileHomeServerDataOverlap(next); o != nil {
					return ProviderProfile{}, errHomeOverPeoplesHomes(o)
				}
				if err := m.refuseHomeInFolders(ctx, tenant, next); err != nil {
					return ProviderProfile{}, err
				}
			}
			if current.AuthSource == AuthSourceManagedInjection && next.AuthSource != AuthSourceManagedInjection {
				if root := m.namedHomePersonsDir(current); root != "" && m.persons.hasOtherKeepers(root, tenant, ref) {
					return ProviderProfile{}, &runErr{http.StatusUnprocessableEntity,
						"another shared provider profile still keeps people's homes in this HOME; retire it before switching this profile away from managed credentials"}
				}
				if o := m.profileHomeServerDataOverlap(next); o != nil {
					return ProviderProfile{}, errHomeOverPeoplesHomes(o)
				}
				if err := m.refuseHomeInFolders(ctx, tenant, next); err != nil {
					return ProviderProfile{}, err
				}
			}
		}
	}
	var prev, out ProviderProfile
	err = m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, _, err := accountHomeAdmission(ctx, sc, tenant)
		if err != nil {
			return err
		}
		if err := lockOrchestrationProfile(ctx, sc, ref); err != nil {
			return err
		}
		rec, err := findProfileRec(ctx, sc, ref)
		if err != nil {
			return err
		}
		if p.AdmittedOwner != nil && rec.String(colPPOwnerRef) != *p.AdmittedOwner {
			// A claim committed after the route's decision made it someone's own login.
			return ErrProfileNotFound
		}
		if rec.String(colPPState) == ProfileRetired {
			// A retired id accepts nothing, not even a rename: the history it
			// explains must keep reading as it was.
			return ErrProfileRetired
		}
		prev = profileFromRecord(rec)
		if preCheckedAuth != nil && prev.AuthSource != *preCheckedAuth {
			return conflictErr("this provider profile's authentication source changed concurrently; try again")
		}
		if len(p.SessionWorkGrant) != 0 {
			if grant != nil {
				if workspace, err := sc.Workspaces().Get(ctx, grant.WorkspaceID); err != nil || workspace.Status != model.StatusActive {
					return badRequest("session work grant workspace is unavailable")
				}
			}
			setOrNull(rec, colPPSessionWorkGrant, encodeProfileWorkGrant(grant))
		}
		previousMaxDataClass := rec.String(colPPMaxDataClass)
		if p.MaxDataClass != nil {
			rec[colPPMaxDataClass] = *p.MaxDataClass
		}
		if p.DisplayName != nil {
			rec[colPPDisplayName] = name
		}
		if p.AuthSource != nil {
			rec[colPPAuthSource] = authSource
		}
		if p.ProviderRecordRef != nil {
			// Validated against the profile's OWN driver, read from the row rather than
			// from the request: the driver is immutable, so the row is the authority,
			// and a caller cannot widen the compatibility check by naming another one.
			keyOwner, err := validateRecordBinding(ctx, sc, rec.String(colPPDriver), recordRef)
			if err != nil {
				return err
			}
			// A key a person added takes only that person's own profiles, and a personal
			// profile cannot bind to an ownerless organization key.
			profileOwner := rec.String(colPPOwnerRef)
			if (keyOwner != "" && profileOwner != keyOwner) || (profileOwner != "" && keyOwner == "") {
				return errOwnedRecordBinding
			}
			rec[colPPProviderRecordRef] = recordRef
		}
		// The RESULT of the patch is what must be coherent: binding a key to an
		// own-login profile, or switching a key-bound profile to its own login,
		// would leave a key nothing reads.
		if err := refuseKeyUnderOwnLogin(rec.String(colPPAuthSource), rec.String(colPPProviderRecordRef)); err != nil {
			return err
		}
		if rec.String(colPPAuthSource) == AuthSourceAccountHome {
			if m.rt.SeatAssignments != nil {
				retired, serr := m.rt.SeatAssignments(ctx, sc, ref, rec.String(colPPOwnerRef), false)
				if serr != nil {
					return serr
				}
				if len(retired) > 0 {
					return conflictErr("this provider profile is assigned to multiple people or a group; remove shared assignments before switching to a vendor sign-in")
				}
			}
			rec[colPPSharedProvider] = false
		}
		if p.SessionTools != nil {
			// The DRIVER is read from the row, never from the request: it is immutable,
			// so the row is the authority, and a caller cannot declare a policy for a
			// driver whose launch form cannot express one by naming another driver.
			tools, _, terr := validateSessionPolicyInput(
				rec.String(colPPDriver), *p.SessionTools, *p.SessionTools != nil, "")
			if terr != nil {
				return terr
			}
			setOrNull(rec, colPPSessionTools, tools)
		}
		if p.SessionPermissionMode != nil {
			setOrNull(rec, colPPSessionPermissionMode, strings.TrimSpace(*p.SessionPermissionMode))
		}
		if p.AutoCompactWindow != nil {
			// Only Claude Code has the variable; the driver is read from the row, as for the
			// tool policy. A value stored for another tool would be shown and never applied.
			if *p.AutoCompactWindow != 0 && rec.String(colPPDriver) != providerDriverClaude {
				return &runErr{http.StatusUnprocessableEntity,
					"auto_compact_window is Claude Code's setting; driver " + rec.String(colPPDriver) + " has no such variable, so it would never be applied"}
			}
			if *p.AutoCompactWindow == 0 {
				rec[colPPAutoCompactWindow] = nil
			} else {
				rec[colPPAutoCompactWindow] = int64(*p.AutoCompactWindow)
			}
		}
		if p.BinaryPath != nil {
			setOrNull(rec, colPPBinaryPath, *p.BinaryPath)
		}
		if p.LaunchArgs != nil {
			// Checked against the row's own driver, as the tool policy is.
			if err := validateLaunchArgs(rec.String(colPPDriver), *p.LaunchArgs); err != nil {
				return err
			}
			setOrNull(rec, colPPLaunchArgs, encodeLaunchArgs(*p.LaunchArgs))
		}
		if p.LaunchEnv != nil {
			if err := validateLaunchEnv(rec.String(colPPDriver), *p.LaunchEnv); err != nil {
				return err
			}
			setOrNull(rec, colPPLaunchEnv, encodeLaunchEnv(*p.LaunchEnv))
		}
		if p.IdleCompactMinutes != nil {
			// Only Claude Code takes /compact as a turn; the driver is read from the row.
			if *p.IdleCompactMinutes != 0 && rec.String(colPPDriver) != providerDriverClaude {
				return &runErr{http.StatusUnprocessableEntity,
					"idle_compact_minutes is Claude Code's setting; driver " + rec.String(colPPDriver) + " takes no /compact turn, so it would never be applied"}
			}
			if *p.IdleCompactMinutes == 0 {
				rec[colPPIdleCompactMinutes] = nil
			} else {
				rec[colPPIdleCompactMinutes] = int64(*p.IdleCompactMinutes)
			}
		}
		if p.DefaultModel != nil || p.DefaultEffort != nil {
			// Checked against the row's own driver: a default its launch does not carry is
			// refused rather than stored and never applied.
			defaultModel, defaultEffort := trimmedDefault(p.DefaultModel), trimmedDefault(p.DefaultEffort)
			if err := m.validateProfileDefaults(rec.String(colPPDriver), defaultModel, defaultEffort); err != nil {
				return err
			}
			if defaultModel != nil {
				setOrNull(rec, colPPDefaultModel, *defaultModel)
			}
			if defaultEffort != nil {
				setOrNull(rec, colPPDefaultEffort, *defaultEffort)
			}
		}
		if p.SessionPrograms != nil {
			setOrNull(rec, colPPSessionPrograms, programs)
		}
		if p.SessionRegistries != nil {
			setOrNull(rec, colPPSessionRegistries, registries)
			if p.RegistryStepUp != nil && bindsRegistryToken(prev.SessionRegistries, profileFromRecord(rec).SessionRegistries) {
				return p.RegistryStepUp
			}
		}
		if p.SessionEgressHosts != nil {
			setOrNull(rec, colPPSessionEgressHosts, egressHosts)
		}
		if p.SessionDevices != nil {
			setOrNull(rec, colPPSessionDevices, devices)
		}
		if p.State != nil {
			switch *p.State {
			case ProfileRetired:
				retireProfileRecord(rec, ref, m.now())
			default:
				rec[colPPState] = *p.State
			}
		}
		updated, err := repo.Update(ctx, rec)
		if err != nil {
			return err
		}
		out = profileFromRecord(updated)
		if p.MaxDataClass != nil {
			if err := appendProfileMaxDataClassAudit(ctx, sc, p.WorkGrantActor, out, previousMaxDataClass); err != nil {
				return err
			}
		}
		if p.SessionEgressHosts != nil {
			if err := appendProfileEgressHostsAudit(ctx, sc, p.WorkGrantActor, out); err != nil {
				return err
			}
		}
		if p.SessionDevices != nil {
			if err := appendProfileDevicesAudit(ctx, sc, p.WorkGrantActor, out); err != nil {
				return err
			}
		}
		if p.BinaryPath != nil || p.LaunchArgs != nil || p.LaunchEnv != nil {
			if err := appendProfileLaunchTermsAudit(ctx, sc, p.WorkGrantActor, out); err != nil {
				return err
			}
		}
		if len(p.SessionWorkGrant) != 0 {
			return appendProfileWorkGrantAudit(ctx, sc, p.WorkGrantActor, out.ID, grant)
		}
		return nil
	})
	if err != nil {
		return ProviderProfile{}, err
	}
	if out.State != ProfileActive {
		// A retired or disabled account takes no new login: one in progress ends now.
		m.stopAccountSignIns(tenant, out.Ref)
	}
	if out.State == ProfileRetired || (prev.AuthSource == AuthSourceManagedInjection && out.AuthSource != AuthSourceManagedInjection) {
		// A shared profile's people's homes leave its named HOME when it retires or switches away
		// from managed credentials; once empty, the HOME is no root of people's homes any more
		// (persons_homes.go).
		m.retirePersonsHomes(ctx, tenant, out)
	} else if out.State != ProfileRetired && out.AuthSource == AuthSourceManagedInjection {
		// Switching or keeping a named-HOME profile on managed credentials cancels any deferred
		// retirement and ensures its persons folder is named under retireMu (persons_homes.go).
		m.cancelDeferredRetirementAndNameRoot(tenant, out)
	}
	return out, nil
}

// resolveLaunchProfile turns a profile ref named by a launch into the snapshot
// the run persists and the child is started with. It is the SERVER's resolution:
// the request only names the profile. It refuses, deny-closed and BEFORE any
// gate, claim or credential: an unknown ref, a disabled or retired profile, a
// profile owned by another environment, a driver this runner cannot operate, and
// a home that no longer resolves to its registered location.
func (m *Module) resolveLaunchProfile(ctx context.Context, tenant model.TenantID, ref string) (ProviderHomeSnapshot, sessionPolicy, error) {
	env, err := m.localEnvironment()
	if err != nil {
		return ProviderHomeSnapshot{}, sessionPolicy{}, err
	}
	prof, err := m.GetProfile(ctx, tenant, ref)
	if err != nil {
		return ProviderHomeSnapshot{}, sessionPolicy{}, err
	}
	snap, err := m.snapshotForLaunch(tenant, prof, env)
	return snap, profileSessionPolicy(prof), err
}

// ProviderLoginHome resolves an existing account/profile through the same home
// and lifecycle guards a session launch uses. Sign-in never accepts a path or
// changes a profile's authorized authentication source.
// ProfilePersonOwned reports whether ref is a person's own login (owner_ref set); an
// unknown reference is none.
func (m *Module) ProfilePersonOwned(ctx context.Context, tenant model.TenantID, ref string) (bool, error) {
	prof, err := m.GetProfile(ctx, tenant, ref)
	if errors.Is(err, ErrProfileNotFound) {
		return false, nil
	}
	return err == nil && prof.OwnerRef != "", err
}

func (m *Module) ProviderLoginHome(ctx context.Context, tenant model.TenantID, driver, ref string) (home, configDir string, err error) {
	snap, _, err := m.resolveLaunchProfile(ctx, tenant, ref)
	if err != nil {
		return "", "", err
	}
	if snap.Driver != driver {
		return "", "", conflictErr("this provider account belongs to another tool")
	}
	if snap.AuthSource != AuthSourceAccountHome || snap.ProviderRecordRef != "" {
		return "", "", conflictErr("this provider account uses a managed credential; sign-in requires the tool's own login")
	}
	return snap.UserHome, snap.ConfigHome, nil
}

// profileSessionPolicy is the profile's DECLARED session policy
// (provider_profile_policy.go). It is deliberately NOT part of
// ProviderHomeSnapshot: the snapshot's JSON is the K4 dispatch digest, and a
// policy is a launch TERM re-resolved on every launch and resume, like the
// template's terms — not an identity the digest must pin.
func profileSessionPolicy(prof ProviderProfile) sessionPolicy {
	return sessionPolicy{
		Tools:          prof.SessionTools,
		ToolsDeclared:  prof.SessionToolsDeclared,
		PermissionMode: prof.SessionPermissionMode,
		workGrant:      prof.SessionWorkGrant,
		programs:       prof.SessionPrograms,
		registries:     prof.SessionRegistries,
		egressHosts:    prof.SessionEgressHosts,
		autoCompact:    prof.AutoCompactWindow,
		binaryPath:     prof.BinaryPath,
		launchArgs:     prof.LaunchArgs,
		launchEnv:      prof.LaunchEnv,
		idleCompact:    prof.IdleCompactMinutes,
		defaultModel:   prof.DefaultModel,
		defaultEffort:  prof.DefaultEffort,
		unreadable:     prof.packagesUnreadable,
	}
}

// snapshotForLaunch is the profile→snapshot check shared by create and resume.
func (m *Module) snapshotForLaunch(tenant model.TenantID, prof ProviderProfile, env string) (ProviderHomeSnapshot, error) {
	switch prof.State {
	case ProfileActive:
	case ProfileDisabled:
		return ProviderHomeSnapshot{}, ErrProfileDisabled
	default:
		return ProviderHomeSnapshot{}, ErrProfileRetired
	}
	if prof.EnvironmentRef != env {
		return ProviderHomeSnapshot{}, ErrProfileForeignEnvironment
	}
	if !m.driverOperable(prof.Driver) {
		return ProviderHomeSnapshot{}, ErrProfileDriverNotOperable
	}
	if err := revalidateHome("config_home", prof.ConfigHome); err != nil {
		return ProviderHomeSnapshot{}, err
	}
	if err := revalidateHome("user_home", prof.UserHome); err != nil {
		return ProviderHomeSnapshot{}, err
	}
	// A profile stored by an earlier release may name a home where this server keeps other
	// people's homes, server data, or a folder this profile does not solely own: it is refused
	// at every launch and resume (persons_homes.go).
	if prof.Tenant.IsZero() {
		prof.Tenant = tenant
	}
	// Check foreign tool-login ownership before general home-overlap checks so stored
	// profiles naming another organization's or another tool's login consistently return 403
	// at both save and launch.
	if err := m.refuseForeignToolLogin(tenant, prof.Driver, prof.ConfigHome, prof.UserHome); err != nil {
		return ProviderHomeSnapshot{}, err
	}
	if o := m.peoplesHomesOverlap(prof); o != nil {
		return ProviderHomeSnapshot{}, errStoredHomeOverPeoplesHomes(o)
	}
	if o := m.profileHomeServerDataOverlap(prof); o != nil {
		return ProviderHomeSnapshot{}, errStoredHomeOverPeoplesHomes(o)
	}
	if o := m.profileFoldersOverlap(context.Background(), prof, true); o != nil {
		return ProviderHomeSnapshot{}, errStoredHomeOverPeoplesHomes(o)
	}
	// first-hour check, here because launch, resume and a queued launch all come through this
	// snapshot (SR2 on 65d841a1): a profile on this server's user login is used only as
	// serverLoginUsable allows, and a tool login belongs to the organization that signed it in.
	if usesServerUserLogin(prof.Driver, prof.AuthSource, prof.ConfigHome, prof.UserHome) && !m.serverLoginUsable(tenant, prof) {
		return ProviderHomeSnapshot{}, &runErr{http.StatusConflict, serverUserLoginSentence}
	}
	if err := requireAuthSourceForDriver(prof.Driver, prof.AuthSource); err != nil {
		// Deny-closed and BEFORE anything durable: a driver that needs an authorized
		// authentication source does not get one by default, and the refusal names
		// what is missing instead of failing later inside a handshake.
		return ProviderHomeSnapshot{}, err
	}
	if _, err := decodeProfileWorkGrant(prof.SessionWorkGrant); err != nil {
		return ProviderHomeSnapshot{}, err
	}
	return ProviderHomeSnapshot{
		ProfileID: prof.Ref, Driver: prof.Driver, EnvironmentRef: prof.EnvironmentRef,
		ConfigHome: prof.ConfigHome, UserHome: prof.UserHome, AuthSource: prof.AuthSource,
		ProviderRecordRef: prof.ProviderRecordRef,
	}, nil
}

// driverOperable reports whether this runtime has a driver PATH for the given
// key: the historical Claude runner, or a provider driver REGISTERED with this
// runtime. A profile whose driver nobody registered stays honestly observable and
// honestly not launchable — readiness is per driver, and nothing here invents a
// runner for a provider that has none.
//
// ⛔ IT IS A REGISTRATION ANSWER, NOT A LAUNCH VERDICT, and this comment used to
// read as the second ("whether this runtime can LAUNCH"). The Claude arm returns
// true WITHOUT consulting the Runner, the executable, the homes or any credential
// wiring, so on a node with no Runner and no credential source it still answers
// true — correctly, for what it measures. What it measures is the D of a
// conjunction the launch completes afterwards (snapshotForLaunch re-validates the
// homes, mintLaunchAuthority the credential, the Runner the process), and what
// reports the rest of that conjunction to an operator is the launch-readiness
// read, never this predicate widened.
func (m *Module) driverOperable(driver string) bool {
	if driver == providerDriverClaude {
		return true
	}
	_, ok := m.driverFor(driver)
	return ok
}

// providerDriverClaude is the driver key of the operated Claude runner. It is the
// same string SessionBinding uses for Claude's provider ids.
const providerDriverClaude = "claude"

// revalidateStoredProfile re-resolves the profile a run was persisted with, for a
// resume: same id, same environment, same homes, state still launchable. The
// comparison is over the immutable identity and the current state — a rename in
// between is fine; a moved home, a retire or a foreign environment is not.
func (m *Module) revalidateStoredProfile(ctx context.Context, tenant model.TenantID, rec model.Record) (ProviderHomeSnapshot, sessionPolicy, error) {
	snap, policy, _, err := m.revalidateResumeProfile(ctx, tenant, rec, nil)
	return snap, policy, err
}

// revalidateResumeProfile is revalidateStoredProfile for a resume that asks the caller's
// assignment (admit, askProfileAccess). As a launch does (resolveLaunchProfileInto), it then
// reads the profile with the engine's authority (launchConfig), as a person confined to a
// department holds no profile in their own Scope, and asks the assignment before anything
// else is told about the profile. It returns the admitted row's id, which the resume's
// later transactions re-read by id (api.WithAdmittedRow). With no assignment to ask, the
// read stays the caller's own and nothing is admitted.
func (m *Module) revalidateResumeProfile(ctx context.Context, tenant model.TenantID, rec model.Record, admit func(ProviderProfile) error) (ProviderHomeSnapshot, sessionPolicy, model.ID, error) {
	stored := storedProfileSnapshot(rec)
	if stored.ProfileID == "" {
		return ProviderHomeSnapshot{}, sessionPolicy{}, "", conflictErr("legacy session has no proven provider home and cannot be continued")
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ProviderHomeSnapshot{}, sessionPolicy{}, "", err
	}
	read := ctx
	if admit != nil {
		read = launchConfig(ctx)
	}
	prof, err := m.GetProfile(read, tenant, stored.ProfileID)
	if err != nil {
		return ProviderHomeSnapshot{}, sessionPolicy{}, "", err
	}
	var admitted model.ID
	if admit != nil {
		if err := admit(prof); err != nil {
			return ProviderHomeSnapshot{}, sessionPolicy{}, "", err
		}
		admitted = prof.ID
	}
	if stored.AuthSource != "" && prof.AuthSource != stored.AuthSource {
		// The authentication source this run was launched under is an AUTHORIZATION,
		// and changing it is a new launch decision, not a continuation. Refusing is
		// what "resume retains the authorized selection" means when the selection has
		// moved underneath: the alternative is to silently continue a session under a
		// credential path nobody approved for it.
		//
		// A run whose stored source is EMPTY predates the authorization entirely, so
		// there is nothing to retain; it adopts the profile's current decision, the
		// same way the resume already re-resolves the template and re-runs the gates.
		return ProviderHomeSnapshot{}, sessionPolicy{}, "", &runErr{
			http.StatusConflict,
			"the profile's authorized authentication source changed since this session was launched; launch a new session under the current authorization",
		}
	}
	if stored.ProviderRecordRef != "" && prof.ProviderRecordRef != stored.ProviderRecordRef {
		// The registered credential this run was launched under is an AUTHORIZATION,
		// exactly like the source above, and it moves for exactly the same reasons: an
		// operator rebound the profile. Continuing would resume the conversation on a
		// credential nobody approved for it, which is the silent account change this
		// plane refuses everywhere else.
		//
		// A run whose stored record is EMPTY predates the binding entirely, so there is
		// nothing to retain and it adopts the profile's current decision — the same
		// reading the empty auth source gets.
		return ProviderHomeSnapshot{}, sessionPolicy{}, "", &runErr{
			http.StatusConflict,
			"the provider bound to this profile changed since this session was launched; launch a new session under the current binding",
		}
	}
	// The row must say the profile is what this run was launched under, with the homes it
	// gives this run's launcher: the profile's own, or on a shared profile the launcher's own
	// for it (shared_profile_home.go). A profile row cannot change these, so anything else
	// is corruption or a foreign write, and not proof of the previous home; a run stored on a
	// shared profile's one home is refused and never given it again.
	if err := m.provenRunHomes(tenant, prof, stored, runHomeOwner(rec), rec.String(colRunRef)); err != nil {
		return ProviderHomeSnapshot{}, sessionPolicy{}, "", err
	}
	snap, err := m.snapshotForLaunch(tenant, prof, env)
	snap.ConfigHome, snap.UserHome = stored.ConfigHome, stored.UserHome
	// The policy is RE-RESOLVED from the CURRENT profile, exactly as the template's
	// terms are on resume: the posture a session continues under is today's, not the
	// one it was born with.
	return snap, profileSessionPolicy(prof), admitted, err
}

// Principal declarations of the provider-profile descriptor. A profile is
// storage identity on an execution environment; no column names an account.
var (
	// pdeclProfileSessionTools is the declared tool surface, stored as a JSON
	// array of strings and decoded back (provider_profile_policy.go:138-150).
	pdeclProfileSessionTools = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a declared session tool name: provider_profile_policy.go:138-150")),
	)
	// pdeclProfileSessionPrograms and pdeclProfileSessionRegistries are the
	// declared programs and registries, JSON arrays decoded back for a launch
	// (provider_profile_packages.go:230).
	pdeclProfileSessionPrograms = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("an installed program name resolved to a session's PATH: provider_profile_packages.go:279")),
	)
	// pdeclProfileSeatNeededPeople names the people a subscription seat was assigned to before
	// the upgrade kept it to one person; an administrator reads them on the profile.
	pdeclProfileSeatNeededPeople = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.Ref(model.EncodeUserID, model.ClassEvidence)),
	)
	// pdeclProfileSeatNeededOthers are the other subjects it was assigned to: no account.
	pdeclProfileSeatNeededOthers = model.Nested([]SeatSubject{}, model.ClassEvidence,
		model.Leaf("[].scope_tree", model.None("a closed scope tree of a retired seat assignment, shown to an administrator: provider_profile_seat.go:243")),
		model.Leaf("[].scope_ref", model.None("a group id, a department slug or a role name, never a person, shown to an administrator: provider_profile_seat.go:243")),
	)
	pdeclProfileSessionEgressHosts = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a DNS host name an administrator declared, granted to a confined session's network: provider_profile_packages.go:369")),
	)
	pdeclProfileSessionDevices = model.Nested([]SessionDevice{}, model.ClassEvidence,
		model.Leaf("[].name", model.None("an administrator's name for a device allowance, never an account: provider_profile_devices.go:232")),
		model.Leaf("[].nodes[]", model.None("a device node of the closed accelerator list: provider_profile_devices.go:214")),
		model.Leaf("[].cdi[]", model.None("a container device name, vendor/class=device: provider_profile_devices.go:223")),
	)
	pdeclProfileSessionRegistries = model.Nested([]SessionRegistry{}, model.ClassEvidence,
		model.Leaf("[].kind", model.None("a closed package manager kind: provider_profile_packages.go:176")),
		model.Leaf("[].url", model.None("a registry base URL written to a session's npm configuration: provider_profile_packages.go:330")),
		model.Leaf("[].scope", model.None("an npm scope routed to the registry: provider_profile_packages.go:332")),
		model.Leaf("[].secret", model.None("a vault secret name, never its value, opened at launch: provider_profile_packages.go:313")),
	)
)
