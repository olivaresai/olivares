// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Provider records.
//
// A provider record is the CREDENTIAL half of using an official CLI, and until now
// it did not exist. The plane had two halves of a whole and nothing between them:
//
//   - a provider PROFILE (provider_profile.go) says which home a child runs under.
//     It is storage identity and it is deliberately not an account.
//   - the HOST ENVIRONMENT (cmd/olivares/sessionruntime.go) says which credential
//     every launch on this node receives. It is deployment-wide and it cannot say
//     "this profile uses that account".
//
// The record is the missing middle: a NAMED credential an operator registers once,
// tests, rotates and revokes, and then BINDS to the profiles that should use it.
//
// WHAT A RECORD HOLDS AND WHAT IT NEVER HOLDS. The row carries the non-secret facts
// — kind, name, endpoint, a four-character hint, the last probe's outcome — plus a
// `secret_ref`, which is a LOCATOR and not a value. The value itself is sealed by a
// port the composition root implements over the engine's own secret store
// (provider_secret.go): a module holds no store handle for the auth partition, so a
// module that could seal its own secrets would be a module holding a key. It does
// not, and this file cannot make it.
//
// KIND IS NOT DRIVER, and conflating them is the mistake this file refuses to make.
// `anthropic` is what the credential IS; `claude` is which CLI reads it. One
// anthropic record serves a claude profile AND an opencode profile. The
// compatibility table is explicit (recordServesDriver) rather than derived from a
// name, because a derivation would silently accept every future driver.

// Registered kind and physical table.
const (
	providerRecordKind  = model.Kind("sessions.provider_record")
	providerRecordTable = "sessions_provider_record"
)

// sessions.provider_record columns.
const (
	colPRRef         = "provider_ref"
	colPRKind        = "kind"
	colPRDisplayName = "display_name"
	colPRBaseURL     = "base_url"
	// colPRSecretRef is the NON-SECRET locator the vault handed back. It is not a
	// value and it is not published: a reader given the locator would hold the name
	// to ask the vault with, which is the whole point of not publishing it.
	colPRSecretRef = "secret_ref"
	// colPRKeyHint is the last four characters of the registered value, and exactly
	// those: enough for an operator to tell two keys apart, never enough to use one.
	colPRKeyHint      = "key_hint"
	colPRState        = "state"
	colPRNameSlot     = "name_slot"
	colPRModels       = "models"
	colPRCapabilities = "capabilities"
	colPRDefaultModel = "default_model"
	colPRProbeState   = "probe_state"
	// colPRProbeDetail is ONE bounded sentence about the last probe. It never
	// carries the value, a header, or a URL with a credential in it.
	colPRProbeDetail  = "probe_detail"
	colPRProbeLatency = "probe_latency_ms"
	colPRProbedAt     = "probed_at"
	colPRRevokedAt    = "revoked_at"
	// colPRCredentialVersion is the record version at which the current key and
	// endpoint were set. Other writes bump the version and leave it alone.
	colPRCredentialVersion = "credential_version"
	// colPRRotatedAt is when the current secret was stored: on create and on each
	// rotation. Writes that keep the key (rename, endpoint, test, state) leave it.
	colPRRotatedAt = "rotated_at"
	// colPROwnerAccount names the one provider account that runs on the record when the
	// record is a person's own (the engine's key adopted into their own account,
	// engine_key_offer.go); empty for every record an operator registers.
	colPROwnerAccount = "owner_account_ref"
	// colPROwnerPerson names the person a record belongs to: a key a person adds on a server
	// that does not share providers is theirs alone. Empty for a record
	// nobody owns, which is its administrators' (requireRecordAccess).
	colPROwnerPerson = "owner_ref"
	// colPRShared marks an organization key (one nobody owns) that an administrator shared
	// with everyone on the server (Olivares AI Engineer). A person's own key is
	// never shared.
	colPRShared = "shared"
)

// Record lifecycle states. Revoke is final for that id: a credential that was withdrawn
// must keep reading as withdrawn in the history that explains a launch it once authorized.
// Disabled is the reversible pause of an account an administrator means to keep.
const (
	// ProviderRecordActive may be bound and may authorize a launch.
	ProviderRecordActive = "active"
	// ProviderRecordRevoked refuses every future launch. Existing bindings are NOT
	// rewritten: a profile that names a revoked record is refused BY NAME at launch,
	// which is an answer an operator can act on, unlike a binding that vanished.
	ProviderRecordRevoked = "revoked"
	// ProviderRecordDisabled refuses every use, like revoked, until it is enabled again.
	ProviderRecordDisabled = "disabled"
)

// The provider kinds. The set is CLOSED, unlike the driver key set, and the
// difference is deliberate: a driver key only has to be a valid scope component,
// while a kind decides which environment variables the engine will inject into a
// child process. An open kind set would be an open injection set.
const (
	ProviderKindAnthropic        = "anthropic"
	ProviderKindOpenAI           = "openai"
	ProviderKindXAI              = "xai"
	ProviderKindGemini           = "gemini"
	ProviderKindOllama           = "ollama"
	ProviderKindOpenAICompatible = "openai_compatible"
)

// providerRecordRefPrefix marks a provider record id at a glance, the way
// profileRefPrefix marks a profile and sidPrefix marks a canonical session id.
const providerRecordRefPrefix = "prv_"

// Probe outcomes. They are three and not two on purpose: "the provider refused my
// credential" and "I could not reach the provider" have different remedies, and an
// operator handed the first for the second goes looking for a key that is fine.
const (
	// ProbeNever is the state of a record nobody has tested. It is never green.
	ProbeNever = ""
	// ProbeOK means the provider answered and listed its models.
	ProbeOK = "ok"
	// ProbeRefused means the provider answered and rejected the credential.
	ProbeRefused = "refused"
	// ProbeUnreachable means no answer was obtained. It is NOT a verdict on the key.
	ProbeUnreachable = "unreachable"
)

// Bounds on the free-text fields.
const (
	maxProviderName     = 200
	maxProviderBaseURL  = 2048
	maxProviderKey      = 8192
	maxProbeDetail      = 500
	maxProbedModelCount = 200
	// minProviderKey refuses a value too short to be any provider's credential.
	// It is not a format check — a format check on somebody else's credential is a
	// guess that ages — it is a refusal of the empty and near-empty value.
	minProviderKey = 8
)

// nameSlotVersion and the retired-slot prefix reuse the encoding the home slot
// already proves: a unit separator no validated field can contain.
const providerNameSlotVersion = "v1"

// Provider-record errors. Each carries the status the API answers with; none
// carries a value, a locator or an endpoint credential.
var (
	// ErrProviderRecordNotFound is the typed not-found.
	ErrProviderRecordNotFound = &runErr{http.StatusNotFound, "provider not found"}
	// ErrProviderNameTaken refuses a second active record with one name per kind.
	ErrProviderNameTaken = &runErr{http.StatusConflict, "another active provider of this kind already uses this name"}
	// ErrProviderRecordRevoked refuses any use of a revoked record.
	ErrProviderRecordRevoked  = &runErr{http.StatusConflict, "this provider is revoked; register another one and bind it"}
	ErrProviderRecordDisabled = &runErr{http.StatusConflict, "this provider is disabled; an administrator can enable it again"}
	// ErrProviderRecordChanged rejects publication after another record write.
	ErrProviderRecordChanged = &runErr{http.StatusConflict, "the provider changed during this operation; read it again before retrying"}
	// ErrNoProviderVault is the deny-closed answer when no sealing port is wired:
	// the engine cannot store a credential, and it says so instead of storing one
	// in the clear.
	ErrNoProviderVault = &runErr{
		http.StatusServiceUnavailable,
		"provider credentials cannot be stored on this deployment: no sealed credential vault is wired (the engine never stores a credential in the clear)",
	}
	// ErrNoProviderProbe is the deny-closed answer for the connection test. It says
	// what is unaffected, because an operator who reads "unavailable" about a test
	// must not conclude that launching is unavailable too.
	ErrNoProviderProbe = &runErr{
		http.StatusServiceUnavailable,
		"the provider connection test is not available on this deployment: no probe is wired (launching is unaffected)",
	}
)

// ProviderRecord is the module's own view of one record row. It has no field for
// the credential, and adding one would be the defect.
type ProviderRecord struct {
	ID           model.ID
	Ref          string
	Kind         string
	DisplayName  string
	BaseURL      string
	Service      string
	SecretRef    string
	KeyHint      string
	State        string
	Models       []string
	Capabilities *ProviderCapabilities
	// nil preserves native behavior; empty awaits a new record's first usable test.
	DefaultModel *string
	ProbeState   string
	ProbeDetail  string
	ProbeMillis  int64
	ProbedAt     string
	Version      int64
	CreatedAt    string
	UpdatedAt    string
	RevokedAt    string

	// CredentialVersion is the record version at which the current key and endpoint
	// were set; zero on a row written before it was recorded.
	CredentialVersion int64

	// RotatedAt is when the current key was stored (created or rotated); empty for a
	// record without a key, or a row written before it was recorded whose key may
	// have been replaced since (providerRecordFromRecord).
	RotatedAt string
	// OwnerAccountRef is the one provider account that runs on a person's own record;
	// empty for a record an operator registers.
	OwnerAccountRef string
	// OwnerRef is the person (a user id) a record belongs to: only they list, read, test,
	// bind, resolve and launch on it, an administrator included. Empty for a record nobody
	// owns.
	OwnerRef string
	// Shared is an organization key shared with everyone on the server.
	Shared bool
}

// CreateProviderRecordInput is the validated create request. APIKey is the ONLY
// field that carries a credential, it lives for the duration of the call, and it is
// handed to the vault and then dropped.
type CreateProviderRecordInput struct {
	Kind         string
	DisplayName  string
	BaseURL      string
	Service      string
	APIKey       string
	DefaultModel *string
	// Actor is the authenticated caller. It reaches the vault so the sealed write
	// is attributable; the engine's secret store refuses an unattributable one.
	Actor auth.Principal
	// ownerAccount makes the record a person's own: only that provider account runs on
	// it (ownedRecordRefuses). Set by the engine key adoption only, never from a request.
	ownerAccount string
	// ownerPerson makes the record its adder's own (a user id): set by the create route on
	// a server that does not share providers, never from a request body.
	ownerPerson string
	// Shared explicitly sets colPRShared on creation when non-nil; nil leaves it NULL.
	Shared *bool
	// within runs in the record's own transaction, after its row and its audit: an
	// error rolls all of it back, and the sealed value is withdrawn.
	within func(sc store.Scope, rec ProviderRecord) error
}

// ProviderRecordPatch is what a record accepts after creation. Kind is absent on
// purpose: a record's kind decides what gets injected into a child, so changing it
// under an existing binding would redefine every launch that binding authorizes.
// Registering another record is the honest way to change a kind.
type ProviderRecordPatch struct {
	DisplayName *string
	BaseURL     *string
	// APIKey rotates the private locator. The provider reference stays stable, so
	// every binding keeps working and the next launch uses the new value.
	APIKey       *string
	DefaultModel *string
	// State moves a record between active and disabled. A revoked record stays revoked.
	State *string
	// Shared shares an organization key with everyone on the server, or stops sharing it. A
	// person's own key is never shared.
	Shared *bool
	// Actor is the authenticated caller, for the same reason it is on the create
	// input: a rotation is a sealed write and a sealed write is attributed.
	Actor auth.Principal
	// AddressStepUp refuses a BaseURL that sends the stored key to another address: anyone who
	// may test the provider has the key sent there. The route sets it for a caller without the
	// administrative step-up (stepUpRunErr). An APIKey beside the BaseURL takes the stored
	// key's place, so nothing stored goes there.
	AddressStepUp error
}

// registerProviderRecordSchema declares the record entity. As with the profile,
// declaring the descriptor IS the migration; the two unique indexes are the
// guarantee, not the writer's care.
func (m *Module) registerProviderRecordSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  providerRecordKind,
		Table: providerRecordTable,
		Fields: []model.FieldSpec{
			{Name: "service", Kind: model.KindText, Nullable: true, Principal: model.None("optional vendor preset identifier, never an account, validated by providerServiceBaseURL: provider_service.go:28-45")},
			{Name: colPRRef, Kind: model.KindText, Principal: pdeclNoneProviderRecordRef},
			{Name: colPRKind, Kind: model.KindText, Indexed: true, Principal: model.None("a provider credential kind, a closed set: provider_record.go:247-260, provider_record.go:444")},
			{Name: colPRDisplayName, Kind: model.KindText, Principal: model.None("an operator-chosen provider name, bounded and shown only: provider_record.go:266-279, provider_record.go:445")},
			{Name: colPRBaseURL, Kind: model.KindText, Nullable: true, Principal: model.None("an optional https endpoint URL that may not carry userinfo: provider_record.go:286-295, provider_record.go:446")},
			{Name: colPRSecretRef, Kind: model.KindText, Principal: model.None("a sealed-secret locator returned by the vault, never a value or an account: provider_record.go:60-63, provider_record.go:447")},
			{Name: colPRKeyHint, Kind: model.KindText, Nullable: true, Principal: model.None("the last four characters of a registered key, never usable alone: provider_record.go:347-352, provider_record.go:448")},
			{Name: colPRState, Kind: model.KindText, Indexed: true, Principal: model.None("a record lifecycle state, a closed set: provider_record.go:84-88, provider_record.go:449")},
			{Name: colPRNameSlot, Kind: model.KindText, Principal: model.None("the uniqueness key of a live record built from its kind and folded name, or a revoked marker: provider_record.go:355-359")},
			{Name: colPRCapabilities, Kind: model.KindJSON, Nullable: true, Principal: model.None("bounded capability observations of the tested model, read back as the record's capability list and written by the qualification: provider_record.go:636, provider_record.go:1179; never a credential or principal")},
			{Name: colPRModels, Kind: model.KindJSON, Nullable: true, Principal: pdeclProviderRecordModels},
			{Name: colPRDefaultModel, Kind: model.KindText, Nullable: true, Principal: model.None("an operator-chosen provider model identifier, not a principal: provider_default_model.go:15-24")},
			{Name: colPRProbeState, Kind: model.KindText, Nullable: true, Principal: model.None("a probe outcome, a closed set: provider_record.go:111-117, provider_record.go:847")},
			{Name: colPRProbeDetail, Kind: model.KindText, Nullable: true, Principal: model.None("one bounded sentence about the last probe, shown only: provider_record.go:71-73, provider_record.go:848")},
			{Name: colPRProbeLatency, Kind: model.KindInt, Nullable: true},
			{Name: colPRProbedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: colPRRevokedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: colPRCredentialVersion, Kind: model.KindInt, Nullable: true},
			// Appended last and nullable: the additive reconcile adds it to an existing
			// table on SQLite and PostgreSQL alike (sqlstore reconcileColumnsTx).
			{Name: colPRRotatedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: colPROwnerAccount, Kind: model.KindText, Nullable: true, Principal: model.None("the reference of the one provider account (a profile ref, never an account id) that runs on a person's own record: provider_record.go:697, provider_record_owner.go:41")},
			// Appended last and nullable, as the owner account before it.
			{Name: colPROwnerPerson, Kind: model.KindText, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassAuthority)},
			{Name: colPRShared, Kind: model.KindBool, Nullable: true},
		},
		Indexes: []model.IndexSpec{
			{Name: "sessions_provider_record_ref_uniq", Columns: []string{model.ColTenantID, colPRRef}, Unique: true},
			// One ACTIVE record per (kind, case-folded name). Two operators racing the
			// same name converge on one row because the losing insert fails HERE.
			{Name: "sessions_provider_record_name_uniq", Columns: []string{model.ColTenantID, colPRNameSlot}, Unique: true},
		},
		// A provider key belongs to its tenant, never to a workspace, so it declares no
		// workspace lineage. A key a person added as their own (owner_person, a bare
		// account id) is theirs wherever they are placed: a person in a department reads
		// and manages their own keys and no other key. An organization key, whose
		// owner_person is unset, stays out of a confined read or write.
		OwnerLineage: model.OwnerLineageSpec{Column: colPROwnerPerson, Encoding: model.OwnerLineageUserID},
	})
}

// --- validation ---------------------------------------------------------------

// normalizeProviderKind validates the credential kind against the CLOSED set.
func normalizeProviderKind(s string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case ProviderKindOllama:
		return ProviderKindOllama, nil
	case ProviderKindAnthropic:
		return ProviderKindAnthropic, nil
	case ProviderKindOpenAI:
		return ProviderKindOpenAI, nil
	case ProviderKindXAI:
		return ProviderKindXAI, nil
	case ProviderKindGemini:
		return ProviderKindGemini, nil
	case ProviderKindOpenAICompatible:
		return ProviderKindOpenAICompatible, nil
	case "":
		return "", badRequest("kind is required (anthropic, openai, xai, gemini, openai_compatible or ollama)")
	}
	return "", badRequest("kind must be anthropic, openai, xai, gemini, openai_compatible or ollama")
}

// validProviderName bounds the operator's own label. It is required, unlike a
// profile's display name: a record exists to BE chosen from a list, and an unnamed
// entry in a picker is the screen the provider plane exists to remove.
func validProviderName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", badRequest("name is required")
	}
	if len(s) > maxProviderName {
		return "", badRequest("name is too long")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", badRequest("name contains a control character")
		}
	}
	return s, nil
}

// validProviderBaseURL bounds and checks the optional endpoint override. It refuses
// anything that is not an absolute https URL (plain http only at a local address,
// for the kinds that front a local server), and it refuses a URL that carries
// userinfo: `https://user:key@host` is a credential in a field that is published in
// every read, and accepting it would leak one through a door marked "endpoint".
func validProviderBaseURL(kind, s string) (string, error) {
	s = strings.TrimSpace(s)
	if kind == ProviderKindGemini && s != "" {
		return "", badRequest("Gemini CLI uses Google’s own API address; a Gemini provider cannot override base_url")
	}
	if kind == ProviderKindOllama {
		return validOllamaBaseURL(s)
	}
	if s == "" {
		if kind == ProviderKindOpenAICompatible {
			return "", badRequest("base_url is required for an openai_compatible provider: there is no official endpoint to assume")
		}
		return "", nil
	}
	if len(s) > maxProviderBaseURL {
		return "", badRequest("base_url is too long")
	}
	lower := strings.ToLower(s)
	if (kind == ProviderKindOpenAICompatible || kind == ProviderKindXAI || kind == ProviderKindAnthropic) && strings.HasPrefix(lower, "http://") {
		// HU-R14: a local model server is plain http. It is accepted only for
		// loopback and private-network addresses — never for a public host, and
		// refused rather than warned about for the same reason as before: a
		// warning an operator can click past is not a control. xAI and Anthropic
		// are the kinds Grok Build and Claude Code bind, so their local servers
		// need the same rule.
		return validLocalHTTPBaseURL(s)
	}
	if !strings.HasPrefix(lower, "https://") {
		// http:// is refused rather than warned about: the value that travels over it
		// is a credential, and a warning an operator can click past is not a control.
		return "", badRequest("base_url must be an absolute https:// URL")
	}
	rest := s[len("https://"):]
	if rest == "" || strings.ContainsAny(rest, " \t\r\n") {
		return "", badRequest("base_url is not a usable URL")
	}
	host := rest
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	if strings.Contains(host, "@") {
		return "", badRequest("base_url may not carry credentials in the URL; register the credential as the provider key")
	}
	if host == "" {
		return "", badRequest("base_url is not a usable URL")
	}
	return strings.TrimRight(s, "/"), nil
}

// validLocalHTTPBaseURL is the openai_compatible, xai and anthropic plain-http branch of
// validProviderBaseURL: the same shape rule validOllamaBaseURL applies, with
// this kind's own messages.
func validLocalHTTPBaseURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return "", badRequest("a plain-http base_url must be an endpoint without credentials, query or fragment")
	}
	if !driverfacts.LocalHost(u.Hostname()) {
		return "", badRequest("plain HTTP base_url must be loopback or a private IP address")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// validOllamaBaseURL accepts native endpoints without embedding credentials.
// Plain HTTP is limited to loopback and literal private addresses; HTTPS can
// address a protected remote Ollama endpoint. No key is sent by this kind.
func validOllamaBaseURL(s string) (string, error) {
	if len(s) == 0 || len(s) > maxProviderBaseURL {
		return "", badRequest("an Ollama base_url is required and must be bounded")
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return "", badRequest("Ollama base_url must be an endpoint without credentials, query or fragment")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", badRequest("Ollama base_url must use http or https")
	}
	if u.Scheme == "http" && !driverfacts.LocalHost(u.Hostname()) {
		return "", badRequest("plain HTTP Ollama endpoints must be loopback or a private IP address")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// validProviderKey bounds the credential itself. It checks LENGTH and control
// characters and nothing else: a shape check against somebody else's credential
// format is a guess that expires the day they change it, and the failure mode of a
// wrong guess is refusing a valid key.
func validProviderKey(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", badRequest("api_key is required")
	}
	if len(s) < minProviderKey {
		return "", badRequest("api_key is too short to be a provider credential")
	}
	if len(s) > maxProviderKey {
		return "", badRequest("api_key is too long")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", badRequest("api_key contains a control character")
		}
	}
	return s, nil
}

// providerKeyHint is the only thing derived from a credential that this module ever
// persists or shows: the last four characters. Four is a deliberate ceiling — it
// tells two keys apart and it is useless on its own — and a value shorter than
// twelve characters gets no hint at all rather than a hint that is most of it.
func providerKeyHint(key string) string {
	if key == "" {
		return ""
	}
	if len(key) < 12 {
		return ""
	}
	return "…" + key[len(key)-4:]
}

// activeProviderNameSlot encodes the uniqueness key of a live record.
func activeProviderNameSlot(kind, name string) string {
	return providerNameSlotVersion + homeSlotSep + kind + homeSlotSep + strings.ToLower(name)
}

// ownedProviderNameSlot is the uniqueness key of a live record of owner: a person's names are
// theirs, so two people may each name a key alike, and neither learns of the other's.
func ownedProviderNameSlot(kind, name, owner string) string {
	if owner == "" {
		return activeProviderNameSlot(kind, name)
	}
	return activeProviderNameSlot(kind, name) + homeSlotSep + "owner:" + owner
}

func revokedProviderNameSlot(ref string) string { return "revoked:" + ref }

func newProviderRecordRef() string { return providerRecordRefPrefix + string(model.NewID()) }

// validProviderRecordRef bounds the opaque id a caller presents so a lookup never
// scans on garbage.
func validProviderRecordRef(ref string) bool {
	if !strings.HasPrefix(ref, providerRecordRefPrefix) || len(ref) > 128 {
		return false
	}
	id, err := model.ParseID(strings.TrimPrefix(ref, providerRecordRefPrefix))
	return err == nil && !id.IsZero()
}

// recordServesDriver reports whether this driver's official CLI can run on a record of
// this kind AND be held to that record's endpoint: a session bound to a provider record
// reaches only that record's endpoint, or it does not start.
// It is the one rule the binding, the resolve rule and the launch read.
//
// It is an explicit table and not a derivation, and that is the decision. A
// derivation ("the kind whose name looks like the driver") would silently accept
// every driver added later, including one whose CLI reads a variable nobody here
// has heard of. Until 26.10.1 an openai_compatible record served every driver because
// it names what it injects; naming OPENAI_* holds no CLI to its address, so it now
// serves only Codex, whose own provider configuration takes the endpoint. An unknown
// driver serves nothing. A Responses-only tool (Codex) is also not held to a preset whose
// vendor does not serve the Responses API (refusedServices).
//
// OpenCode's own closed-endpoint rule (driverfacts.CanBind, EgressLocal) is "a local
// model server" because that rule lives in core/driverfacts, which never imports a
// connector; the provider preset catalog (connectors/modelprovider) is read here
// instead, the one place that already imports both. OpenCode ships a native provider
// for OpenRouter, DeepSeek, Mistral, Moonshot and Z.ai, each at the catalog's own
// documented address (driver_opencode.go), so a BYO key at exactly that address is
// confined the same way a local model server is, and nothing else of this kind. The
// governed DeepSeek row (API use only, modelprovider.NativeService) serves no native
// session, here as at launch.
func recordServesDriver(kind, baseURL, service, driver string) bool {
	facts, _ := driverfacts.Lookup(driver)
	if slices.Contains(refusedServices(facts), service) {
		return false
	}
	if facts.CanBind(kind, baseURL) {
		return true
	}
	if driver != providerDriverOpenCode || kind != ProviderKindOpenAICompatible || !modelprovider.NativeService(service) {
		return false
	}
	_, ok := modelprovider.LookupPresetByEndpoint(kind, baseURL)
	return ok
}

// refusedServices is the presets whose endpoint a tool could be pointed at but whose API
// is not the one it speaks: a Responses-only tool (Codex) and a preset that does not serve
// the Responses API. A record with no preset is never listed, so it binds as it always did.
// The bind rule, the refusal sentence and GET /tools all read this one list.
func refusedServices(facts driverfacts.Facts) []string {
	if !facts.ResponsesOnly {
		return nil
	}
	var refs []string
	for _, row := range modelprovider.Presets() {
		if !row.Local && !row.Responses && facts.CanBind(row.Kind, row.BaseURL) {
			refs = append(refs, row.Ref)
		}
	}
	return refs
}

// recordDriverRefusal is the one sentence for a record a driver cannot be held to.
func recordDriverRefusal(driver, recordName, kind, baseURL, service string) string {
	facts, ok := driverfacts.Lookup(driver)
	if !ok || facts.BindingDescription == "" {
		return "driver " + driver + " cannot be held to a provider from Providers; use its own sign-in"
	}
	if slices.Contains(refusedServices(facts), service) {
		row, _ := modelprovider.LookupPreset(service)
		return facts.Name + " needs the Responses API; " + row.Title + " offers Chat Completions. Use OpenCode or Claude Code."
	}
	if len(facts.Bindings) == 0 {
		// A tool that runs on no provider from Providers: its description is the cause, and
		// the next step names only the tools that run on this record.
		return facts.BindingDescription + ". " + keyNextStep(facts, kind, baseURL, service)
	}
	return facts.BindingDescription + "; " + strconv.Quote(recordName) + " (kind " + kind + ") is not one of these, so the session does not start"
}

// keyNextStep is the next step for a tool that runs on no key from Providers, on this
// record: the tools whose sessions run on its kind, base_url and service (the same rule
// as binding, recordServesDriver), or, when none does, that none does. Its own sign-in
// is the other way either way.
func keyNextStep(facts driverfacts.Facts, kind, baseURL, service string) string {
	var tools []string
	for _, f := range driverfacts.All() {
		if f.Session && f.Key != facts.Key && recordServesDriver(kind, baseURL, service, f.Key) {
			tools = append(tools, f.Name)
		}
	}
	// A local model has no key: it is the provider that the tools run on.
	noun := "key"
	if kind == ProviderKindOllama {
		noun = "provider"
	}
	if len(tools) == 0 {
		return "No tool runs on this " + noun + " in this release. Sign " + facts.Name + " in under AI tools."
	}
	names := tools[len(tools)-1]
	if len(tools) > 1 {
		names = strings.Join(tools[:len(tools)-1], ", ") + " or " + names
	}
	return "Use " + names + " with this " + noun + ", or sign " + facts.Name + " in under AI tools."
}

// providerVendorEndpoints is each vendor kind's own API: the endpoint a key record with
// no base_url reaches, written the way that kind's base-URL variable takes it
// (providerRecordEnv). openai_compatible has none and requires a base_url.
var providerVendorEndpoints = map[string]string{
	ProviderKindAnthropic: "https://api.anthropic.com",
	ProviderKindOpenAI:    "https://api.openai.com/v1",
	ProviderKindXAI:       "https://api.x.ai/v1",
	ProviderKindGemini:    "https://generativelanguage.googleapis.com",
}

// ProviderVendorEndpoint is the vendor's own API address for a vendor kind (anthropic,
// openai, xai, gemini), and "" for a kind that has none.
func ProviderVendorEndpoint(kind string) string { return providerVendorEndpoints[kind] }

// recordEndpoint is the one endpoint a session bound to rec may reach: its base_url,
// else its vendor's own API. A local model is reached at <base_url>/v1, the address its
// launch configuration names. ok is false when neither exists.
func recordEndpoint(rec ProviderRecord) (string, bool) {
	base := strings.TrimRight(strings.TrimSpace(rec.BaseURL), "/")
	if rec.Kind == ProviderKindOllama {
		return base + "/v1", base != ""
	}
	if base != "" {
		return base, true
	}
	endpoint, ok := providerVendorEndpoints[rec.Kind]
	return endpoint, ok
}

// providerRecordEnv is the credential environment a record produces for a child.
// It is the ONLY place that maps keys and endpoints to variables. The mapping is the one
// the tree already uses in connectors/openclaw/config.go:1018-1038 — cited so the
// two cannot drift apart without somebody noticing.
//
// key is the value the tool reads where its key goes. For a child it is never the
// organization's key: mintFromProviderRecord passes the session's token, and the session
// proxy holds the key (provider_key_held.go).
func providerRecordEnv(kind, baseURL, key string, auth ...modelprovider.AuthScheme) []EnvVar {
	switch kind {
	case ProviderKindGemini:
		return []EnvVar{{Name: "GEMINI_API_KEY", Value: key}}
	case ProviderKindOllama:
		return nil // Local transport uses typed endpoint authority, never credential env.
	case ProviderKindAnthropic:
		out := []EnvVar{{Name: "ANTHROPIC_API_KEY", Value: key}}
		if len(auth) > 0 && auth[0] == modelprovider.AuthBearer {
			out = []EnvVar{{Name: "ANTHROPIC_AUTH_TOKEN", Value: key}, {Name: "ANTHROPIC_API_KEY", Value: ""}}
		}
		if baseURL != "" {
			out = append(out, EnvVar{Name: "ANTHROPIC_BASE_URL", Value: baseURL})
		}
		return out
	case ProviderKindOpenAI, ProviderKindOpenAICompatible:
		out := []EnvVar{{Name: "OPENAI_API_KEY", Value: key}}
		if baseURL != "" {
			out = append(out, EnvVar{Name: "OPENAI_BASE_URL", Value: baseURL})
		}
		return out
	case ProviderKindXAI:
		out := []EnvVar{{Name: "XAI_API_KEY", Value: key}}
		if baseURL != "" {
			out = append(out, EnvVar{Name: "XAI_BASE_URL", Value: baseURL})
		}
		return out
	}
	return nil
}

// providerRecordKeyEnv is the variable of providerRecordEnv that carries the key
// ("" for a kind with none).
func providerRecordKeyEnv(kind string) string {
	if env := providerRecordEnv(kind, "", "x"); len(env) > 0 {
		return env[0].Name
	}
	return ""
}

// providerRecordEnvNames is the CLOSED set of variable names a record of this kind
// may name. It exists so the record-backed mint can be validated against its own
// contract instead of against the third-party adapter rule, which bans exactly the
// ANTHROPIC_* names a first-party anthropic record has to set.
func providerRecordEnvNames(kind string, auth ...modelprovider.AuthScheme) map[string]struct{} {
	out := map[string]struct{}{}
	for _, item := range providerRecordEnv(kind, "https://example.invalid", "x", auth...) {
		out[item.Name] = struct{}{}
	}
	return out
}

// --- store operations ---------------------------------------------------------

func providerRecordFromRecord(rec model.Record) ProviderRecord {
	out := ProviderRecord{
		ID:          model.ID(rec.String(model.ColID)),
		Ref:         rec.String(colPRRef),
		Kind:        rec.String(colPRKind),
		DisplayName: rec.String(colPRDisplayName),
		BaseURL:     rec.String(colPRBaseURL),
		Service:     rec.String("service"),
		SecretRef:   rec.String(colPRSecretRef),
		KeyHint:     rec.String(colPRKeyHint),
		State:       rec.String(colPRState),
		ProbeState:  rec.String(colPRProbeState),
		ProbeDetail: rec.String(colPRProbeDetail),
		ProbeMillis: rec.Int(colPRProbeLatency),
		ProbedAt:    rec.String(colPRProbedAt),
		Version:     rec.Int(model.ColVersion),
		CreatedAt:   rec.String(model.ColCreatedAt),
		UpdatedAt:   rec.String(model.ColUpdatedAt),
		RevokedAt:   rec.String(colPRRevokedAt),

		CredentialVersion: rec.Int(colPRCredentialVersion),
		RotatedAt:         rec.String(colPRRotatedAt),
		OwnerAccountRef:   rec.String(colPROwnerAccount),
		OwnerRef:          rec.String(colPROwnerPerson),
		Shared:            rec.Bool(colPRShared),
	}
	// A row stored before the rotation time was recorded: a key never replaced since
	// its create (credential version 1) is the one it was created with. Any other
	// row's time is not known and is not invented.
	if out.RotatedAt == "" && out.KeyHint != "" && out.CredentialVersion == 1 {
		out.RotatedAt = out.CreatedAt
	}
	if !rec.IsNull(colPRDefaultModel) {
		value := rec.String(colPRDefaultModel)
		out.DefaultModel = &value
	}
	if raw := rec.String(colPRCapabilities); raw != "" {
		var caps ProviderCapabilities
		if json.Unmarshal([]byte(raw), &caps) == nil {
			out.Capabilities = &caps
		}
	}
	if raw := strings.TrimSpace(rec.String(colPRModels)); raw != "" {
		var models []string
		if err := json.Unmarshal([]byte(raw), &models); err == nil {
			out.Models = models
		}
	}
	return out
}

// findProviderRecordRec reads one record row by its opaque ref within a scope.
func findProviderRecordRec(ctx context.Context, sc store.Scope, ref string) (model.Record, error) {
	repo, err := sc.Ext(providerRecordKind)
	if err != nil {
		return nil, err
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colPRRef, ref)}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, ErrProviderRecordNotFound
	}
	return recs[0], nil
}

// CreateProviderRecord registers one provider credential. The value is sealed
// through the vault BEFORE the row is written, so a failure to seal leaves nothing
// behind; and the row that is written carries the locator, never the value.
func (m *Module) CreateProviderRecord(ctx context.Context, tenant model.TenantID, in CreateProviderRecordInput) (ProviderRecord, error) {
	if m.Data == nil {
		return ProviderRecord{}, errNoData
	}
	kind, err := normalizeProviderKind(in.Kind)
	if err != nil {
		return ProviderRecord{}, err
	}
	name, err := validProviderName(in.DisplayName)
	if err != nil {
		return ProviderRecord{}, err
	}
	service := strings.TrimSpace(in.Service)
	serviceBase, err := providerServiceBaseURL(kind, service, in.BaseURL)
	if err != nil {
		return ProviderRecord{}, err
	}
	baseURL, err := validProviderBaseURL(kind, serviceBase)
	if err != nil {
		return ProviderRecord{}, err
	}
	if in.ownerPerson != "" {
		if err := m.enforceOwnVendorKeyPolicy(ctx, tenant, in.Actor, in.ownerPerson); err != nil {
			return ProviderRecord{}, err
		}
		if isCustomOrLocalTarget(kind, service, baseURL) && m.requiresCustomProviderPermission(ctx, tenant, in.Actor, in.ownerPerson) {
			return ProviderRecord{}, errCustomEndpointForbidden()
		}
	}
	defaultModel, err := validProviderDefaultModel(in.DefaultModel)
	if err != nil {
		return ProviderRecord{}, err
	}
	// Only an omitted choice on a new record is eligible for first-test selection.
	var initialDefault any = ""
	if in.DefaultModel != nil {
		initialDefault = defaultModel
		if defaultModel == "" {
			initialDefault = nil
		}
	}
	var key, secretRef string
	ref := newProviderRecordRef()
	// Local OpenAI-compatible model servers (vLLM, llama.cpp, LM Studio) run with an
	// optional API key: when omitted on a loopback/LAN HTTP address, no secret is stored.
	keylessLocal := kind == ProviderKindOpenAICompatible && driverfacts.LocalHTTPEndpoint(baseURL) && strings.TrimSpace(in.APIKey) == ""
	if kind == ProviderKindOllama {
		if in.APIKey != "" {
			return ProviderRecord{}, badRequest("Ollama endpoints do not accept a stored API key")
		}
	} else if !keylessLocal {
		if m.rt.ProviderVault == nil {
			return ProviderRecord{}, ErrNoProviderVault
		}
		key, err = validProviderKey(in.APIKey)
		if err != nil {
			return ProviderRecord{}, err
		}
		secretRef, err = m.rt.ProviderVault.Seal(ctx, in.Actor, tenant, providerVaultName(ref), []byte(key))
		if err != nil {
			return ProviderRecord{}, sealFailure(err)
		}
	}
	// A record nobody owns stores NULL.
	var owner, ownerPerson any
	if in.ownerAccount != "" {
		owner = in.ownerAccount
	}
	if in.ownerPerson != "" {
		ownerPerson = in.ownerPerson
	}
	var sharedVal any
	if in.Shared != nil {
		if *in.Shared && (in.ownerPerson != "" || in.ownerAccount != "") {
			return ProviderRecord{}, errOwnKeyNotShared
		}
		sharedVal = *in.Shared
	}
	// A stored key's rotation time is when it was stored; a record without one has none.
	var rotatedAt any
	if secretRef != "" {
		rotatedAt = model.NewTimestamp(m.now()).String()
	}
	var out ProviderRecord
	err = m.mutateNamingOwner(ctx, tenant, in.ownerPerson, func(sc store.Scope) error {
		repo, rerr := sc.Ext(providerRecordKind)
		if rerr != nil {
			return rerr
		}
		created, rerr := repo.Create(ctx, model.Record{
			colPRRef:          ref,
			colPRKind:         kind,
			colPRDisplayName:  name,
			colPRBaseURL:      baseURL,
			"service":         service,
			colPRSecretRef:    secretRef,
			colPRKeyHint:      providerKeyHint(key),
			colPRState:        ProviderRecordActive,
			colPRNameSlot:     ownedProviderNameSlot(kind, name, in.ownerPerson),
			colPRProbeState:   ProbeNever,
			colPRDefaultModel: initialDefault,
			// A new row is version 1.
			colPRCredentialVersion: int64(1),
			colPRRotatedAt:         rotatedAt,
			colPROwnerAccount:      owner,
			colPROwnerPerson:       ownerPerson,
			colPRShared:            sharedVal,
		})
		if rerr != nil {
			return rerr
		}
		out = providerRecordFromRecord(created)
		if secretRef != "" {
			if rerr := appendProviderRecordAudit(ctx, sc, in.Actor, "create", out); rerr != nil {
				return rerr
			}
		}
		if in.within != nil {
			return in.within(sc, out)
		}
		return nil
	})
	if err != nil {
		// The row did not land, so the sealed value has no owner. Removing it is
		// compensation, not cleanup: a sealed blob nobody can reach is exactly the
		// kind of residue a rotation policy later cannot see.
		if secretRef != "" {
			// Not with the request's context: a caller that went away is the likeliest
			// reason the row did not land, and the withdrawal must still run.
			if rerr := m.rt.ProviderVault.Revoke(context.WithoutCancel(ctx), in.Actor, tenant, secretRef); rerr != nil && m.log != nil {
				m.log.Warn("sessions: could not withdraw the sealed provider credential of a record that failed to persist",
					"provider_ref", ref)
			}
		}
		if errors.Is(err, store.ErrConflict) {
			return ProviderRecord{}, ErrProviderNameTaken
		}
		return ProviderRecord{}, err
	}
	return out, nil
}

// GetProviderRecord reads one record by ref. There is no variant of this that
// returns the value: the vault is reached from the LAUNCH path and from nowhere a
// reader can address.
func (m *Module) GetProviderRecord(ctx context.Context, tenant model.TenantID, ref string) (ProviderRecord, error) {
	if m.Data == nil {
		return ProviderRecord{}, errNoData
	}
	if !validProviderRecordRef(ref) {
		return ProviderRecord{}, ErrProviderRecordNotFound
	}
	var out ProviderRecord
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		rec, err := findProviderRecordRec(ctx, sc, ref)
		if err != nil {
			return err
		}
		out = providerRecordFromRecord(rec)
		return nil
	})
	return out, err
}

// ListProviderRecords returns the tenant's records, newest first, optionally
// narrowed to one state or one kind.
func (m *Module) ListProviderRecords(ctx context.Context, tenant model.TenantID, state, kind string, q model.Query) ([]ProviderRecord, model.Page, error) {
	if m.Data == nil {
		return nil, model.Page{}, errNoData
	}
	if state != "" {
		q.Filters = append(q.Filters, eq(colPRState, state))
	}
	if kind != "" {
		q.Filters = append(q.Filters, eq(colPRKind, kind))
	}
	var out []ProviderRecord
	var page model.Page
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerRecordKind)
		if err != nil {
			return err
		}
		recs, p, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		out = make([]ProviderRecord, 0, len(recs))
		for _, rec := range recs {
			out = append(out, providerRecordFromRecord(rec))
		}
		page = p
		return nil
	})
	return out, page, err
}

// PatchProviderRecord renames, re-endpoints and/or ROTATES one record. Rotation
// publishes a new private locator under the same provider reference, so every
// binding keeps working and the next launch uses the new value.
func (m *Module) PatchProviderRecord(ctx context.Context, tenant model.TenantID, ref string, p ProviderRecordPatch) (ProviderRecord, error) {
	if m.Data == nil {
		return ProviderRecord{}, errNoData
	}
	if !validProviderRecordRef(ref) {
		return ProviderRecord{}, ErrProviderRecordNotFound
	}
	defaultModel, err := validProviderDefaultModel(p.DefaultModel)
	if err != nil {
		return ProviderRecord{}, err
	}
	if p.State != nil && *p.State != ProviderRecordActive && *p.State != ProviderRecordDisabled {
		return ProviderRecord{}, badRequest("state must be active or disabled")
	}
	existingRec, err := m.GetProviderRecord(ctx, tenant, ref)
	if err != nil {
		return ProviderRecord{}, err
	}
	pureDisable := p.State != nil && *p.State == ProviderRecordDisabled &&
		p.DisplayName == nil && p.BaseURL == nil && p.APIKey == nil && p.DefaultModel == nil && p.Shared == nil
	if existingRec.OwnerRef != "" && !pureDisable {
		if err := m.enforceOwnVendorKeyPolicy(ctx, tenant, p.Actor, existingRec.OwnerRef); err != nil {
			return ProviderRecord{}, err
		}
		targetBase := existingRec.BaseURL
		if p.BaseURL != nil {
			if b, berr := providerServiceBaseURL(existingRec.Kind, existingRec.Service, *p.BaseURL); berr == nil {
				targetBase = b
			} else {
				targetBase = strings.TrimSpace(*p.BaseURL)
			}
		}
		if (isCustomOrLocalProviderRecord(existingRec) || isCustomOrLocalTarget(existingRec.Kind, existingRec.Service, targetBase)) &&
			m.requiresCustomProviderPermission(ctx, tenant, p.Actor, existingRec.OwnerRef) {
			return ProviderRecord{}, errCustomEndpointForbidden()
		}
	}
	if p.APIKey != nil {
		if existingRec.Kind == ProviderKindOllama {
			return ProviderRecord{}, badRequest("Ollama endpoints do not accept a stored API key")
		}
	}
	if p.APIKey != nil && m.rt.ProviderVault == nil {
		return ProviderRecord{}, ErrNoProviderVault
	}
	var key string
	if p.APIKey != nil {
		k, err := validProviderKey(*p.APIKey)
		if err != nil {
			return ProviderRecord{}, err
		}
		key = k
	}
	var name string
	if p.DisplayName != nil {
		n, err := validProviderName(*p.DisplayName)
		if err != nil {
			return ProviderRecord{}, err
		}
		name = n
	}
	// Vault writes own a separate transaction. Prepare a new immutable value before
	// the record write; overwriting the live locator here would change the key even
	// when publication fails. The observed version prevents a concurrent revoke or
	// rotation from publishing a stale credential tuple.
	var rotation ProviderRecord
	var nextLocator string
	if p.APIKey != nil {
		current, err := m.GetProviderRecord(ctx, tenant, ref)
		if err != nil {
			return ProviderRecord{}, err
		}
		if current.State == ProviderRecordRevoked {
			return ProviderRecord{}, ErrProviderRecordRevoked
		}
		if p.BaseURL != nil {
			base, err := providerServiceBaseURL(current.Kind, current.Service, *p.BaseURL)
			if err != nil {
				return ProviderRecord{}, err
			}
			if _, err := validProviderBaseURL(current.Kind, base); err != nil {
				return ProviderRecord{}, err
			}
		}
		rotation = current
		locator, err := m.rt.ProviderVault.Seal(ctx, p.Actor, tenant,
			providerVaultName(ref)+"/"+model.NewID().String(), []byte(key))
		if err != nil {
			return ProviderRecord{}, sealFailure(err)
		}
		nextLocator = locator
	}
	var out ProviderRecord
	err = m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(providerRecordKind)
		if rerr != nil {
			return rerr
		}
		rec, rerr := findProviderRecordRec(ctx, sc, ref)
		if rerr != nil {
			return rerr
		}
		if rec.String(colPRState) == ProviderRecordRevoked {
			return ErrProviderRecordRevoked
		}
		if p.APIKey != nil && rec.Int(model.ColVersion) != rotation.Version {
			return ErrProviderRecordChanged
		}
		stateChanged := p.State != nil && *p.State != rec.String(colPRState)
		if stateChanged {
			rec[colPRState] = *p.State
		}
		resetProbe := p.APIKey != nil
		// moved is a new address: from this write on, the key and the work of every session
		// on the record go there, so the record says who moved it.
		var moved bool
		var movedFrom, movedTo string
		if p.DefaultModel != nil {
			rec[colPRCapabilities] = ""
		}
		if p.BaseURL != nil {
			base, err := providerServiceBaseURL(rec.String(colPRKind), rec.String("service"), *p.BaseURL)
			if err != nil {
				return err
			}
			b, verr := validProviderBaseURL(rec.String(colPRKind), base)
			if verr != nil {
				return verr
			}
			if rec.String(colPRKind) == ProviderKindOpenAICompatible && rec.String(colPRSecretRef) == "" && p.APIKey == nil && !driverfacts.LocalHTTPEndpoint(b) {
				return badRequest("non-local openai_compatible endpoints require an API key")
			}
			moved = b != rec.String(colPRBaseURL)
			if p.AddressStepUp != nil && moved && p.APIKey == nil && rec.String(colPRSecretRef) != "" {
				return p.AddressStepUp
			}
			movedFrom, movedTo = rec.String(colPRBaseURL), b
			resetProbe = resetProbe || moved
			rec[colPRBaseURL] = b
		}
		if p.DisplayName != nil {
			rec[colPRDisplayName] = name
			rec[colPRNameSlot] = ownedProviderNameSlot(rec.String(colPRKind), name, rec.String(colPROwnerPerson))
		}
		if p.Shared != nil {
			if rec.String(colPROwnerPerson) != "" || rec.String(colPROwnerAccount) != "" {
				return errOwnKeyNotShared
			}
			rec[colPRShared] = *p.Shared
		}
		if p.DefaultModel != nil {
			rec[colPRDefaultModel] = nil
			if defaultModel != "" {
				rec[colPRDefaultModel] = defaultModel
			}
		}
		if p.APIKey != nil {
			rec[colPRSecretRef] = nextLocator
			rec[colPRKeyHint] = providerKeyHint(key)
			rec[colPRRotatedAt] = model.NewTimestamp(m.now()).String()
		}
		keepCredentialVersion(rec, resetProbe)
		if resetProbe {
			// A changed credential or endpoint has not been tested.
			rec[colPRProbeState] = ProbeNever
			rec[colPRProbeDetail] = ""
			rec[colPRProbeLatency] = int64(0)
			rec[colPRModels] = ""
			rec[colPRCapabilities] = ""
			rec[colPRProbedAt] = ""
		}
		updated, rerr := repo.Update(ctx, rec)
		if rerr != nil {
			return rerr
		}
		out = providerRecordFromRecord(updated)
		if p.APIKey != nil {
			if rerr := appendProviderRecordAudit(ctx, sc, p.Actor, "rotate", out); rerr != nil {
				return rerr
			}
		}
		if moved {
			if rerr := appendProviderRepointAudit(ctx, sc, p.Actor, out, movedFrom, movedTo); rerr != nil {
				return rerr
			}
		}
		if stateChanged {
			verb := "enable"
			if *p.State == ProviderRecordDisabled {
				verb = "disable"
			}
			return appendProviderRecordAudit(ctx, sc, p.Actor, verb, out)
		}
		return nil
	})
	if nextLocator != "" {
		retired := rotation.SecretRef
		if err != nil {
			retired = nextLocator
		}
		m.withdrawProviderCredential(ctx, p.Actor, tenant, ref, retired)
	}
	if errors.Is(err, store.ErrConflict) {
		return ProviderRecord{}, ErrProviderNameTaken
	}
	if err != nil {
		return ProviderRecord{}, err
	}
	return out, nil
}

// RevokeProviderRecord withdraws a credential for good. The sealed value is
// destroyed, the row stays, and its name becomes free for another record.
//
// The row is NOT deleted, and the binding on a profile is NOT rewritten. A profile
// that names this record is refused at launch by name, which an operator can act
// on; a binding that silently vanished would present as "no credential configured"
// on a profile the operator configured deliberately.
func (m *Module) RevokeProviderRecord(ctx context.Context, actor auth.Principal, tenant model.TenantID, ref string) (ProviderRecord, error) {
	if m.Data == nil {
		return ProviderRecord{}, errNoData
	}
	if !validProviderRecordRef(ref) {
		return ProviderRecord{}, ErrProviderRecordNotFound
	}
	var secretRef string
	var out ProviderRecord
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		var rerr error
		out, secretRef, rerr = m.revokeProviderRecordWithin(ctx, sc, actor, ref)
		return rerr
	})
	if err != nil {
		return ProviderRecord{}, err
	}
	m.destroyProviderSecret(ctx, actor, tenant, ref, secretRef)
	return out, nil
}

// revokeProviderRecordWithin is the revoke's write inside a caller's transaction: the row
// revoked and its audit. It answers the sealed value's locator, which the caller destroys
// once the transaction commits (destroyProviderSecret), never before.
func (m *Module) revokeProviderRecordWithin(ctx context.Context, sc store.Scope, actor auth.Principal, ref string) (ProviderRecord, string, error) {
	repo, err := sc.Ext(providerRecordKind)
	if err != nil {
		return ProviderRecord{}, "", err
	}
	rec, err := findProviderRecordRec(ctx, sc, ref)
	if err != nil {
		return ProviderRecord{}, "", err
	}
	if rec.String(colPRState) == ProviderRecordRevoked {
		return ProviderRecord{}, "", ErrProviderRecordRevoked
	}
	secretRef := rec.String(colPRSecretRef)
	rec[colPRState] = ProviderRecordRevoked
	rec[colPRNameSlot] = revokedProviderNameSlot(ref)
	rec[colPRRevokedAt] = model.NewTimestamp(m.now()).String()
	rec[colPRProbeState] = ProbeNever
	rec[colPRProbeDetail] = ""
	rec[colPRModels] = ""
	rec[colPRCapabilities] = ""
	updated, err := repo.Update(ctx, rec)
	if err != nil {
		return ProviderRecord{}, "", err
	}
	out := providerRecordFromRecord(updated)
	if secretRef != "" {
		if err := appendProviderRecordAudit(ctx, sc, actor, "revoke", out); err != nil {
			return ProviderRecord{}, "", err
		}
	}
	return out, secretRef, nil
}

// destroyProviderSecret destroys a revoked record's sealed value. The state change is
// what refuses the launch; destroying the value is what makes the refusal true even for
// a reader that goes around the state. It runs AFTER the row is committed so a failed
// transaction never destroys a live credential, and with a context that outlives the
// request.
func (m *Module) destroyProviderSecret(ctx context.Context, actor auth.Principal, tenant model.TenantID, ref, secretRef string) {
	if m.rt.ProviderVault == nil || secretRef == "" {
		return
	}
	if verr := m.rt.ProviderVault.Revoke(context.WithoutCancel(ctx), actor, tenant, secretRef); verr != nil && m.log != nil {
		m.log.Warn("sessions: the provider record is revoked but its sealed value could not be destroyed",
			"provider_ref", ref,
			"effect", "launches are already refused by the record state; the sealed blob remains until the vault is repaired")
	}
}

// TestProviderRecord asks the provider which models it serves, with the registered
// credential, and records the outcome on the row.
//
// Default tests send no completion. Deep explicitly opts into bounded generation.
func (m *Module) TestProviderRecord(ctx context.Context, tenant model.TenantID, ref string, deep ...bool) (ProviderRecord, error) {
	return m.testProviderRecordWithReach(ctx, tenant, ref, nil, deep...)
}

func (m *Module) testProviderRecordWithReach(ctx context.Context, tenant model.TenantID, ref string, reachFor func(ProviderRecord) ProviderReach, deep ...bool) (ProviderRecord, error) {
	if m.Data == nil {
		return ProviderRecord{}, errNoData
	}
	if m.rt.ProviderProbe == nil {
		return ProviderRecord{}, ErrNoProviderProbe
	}
	rec, err := m.GetProviderRecord(ctx, tenant, ref)
	if err != nil {
		return ProviderRecord{}, err
	}
	if rec.State != ProviderRecordActive {
		return ProviderRecord{}, providerRecordUnusable(rec.State)
	}
	if rec.OwnerRef != "" {
		if err := m.enforceOwnVendorKeyPolicy(ctx, tenant, auth.Principal{}, rec.OwnerRef); err != nil {
			return ProviderRecord{}, err
		}
		if isCustomOrLocalProviderRecord(rec) && m.requiresCustomProviderPermission(ctx, tenant, auth.Principal{}, rec.OwnerRef) {
			return ProviderRecord{}, errCustomEndpointForbidden()
		}
	}
	reach := ProviderReachOf(rec)
	if reachFor != nil {
		reach = reachFor(rec)
	}
	started := m.now()
	res, probeErr := m.probeProviderRecordWithReach(ctx, tenant, rec, reach, deep...)
	var refused *runErr
	if errors.As(probeErr, &refused) {
		return ProviderRecord{}, probeErr
	}
	elapsed := m.now().Sub(started)
	if elapsed < 0 {
		elapsed = 0
	}
	state, detail, models := classifyProbe(res, probeErr)
	return m.recordProbeOutcome(ctx, tenant, rec, state, detail, models, elapsed, res.Capabilities)
}

func (m *Module) probeProviderRecordWithReach(ctx context.Context, tenant model.TenantID, rec ProviderRecord, reach ProviderReach, deep ...bool) (ProviderProbeResult, error) {
	var key []byte
	var err error
	if rec.Kind != ProviderKindOllama && rec.SecretRef != "" {
		if m.rt.ProviderVault == nil {
			return ProviderProbeResult{}, ErrNoProviderVault
		}
		key, err = m.rt.ProviderVault.Open(ctx, tenant, rec.SecretRef)
		if err != nil {
			return ProviderProbeResult{}, openFailure(err)
		}
	}
	defer clear(key)
	return m.probeProviderServiceWithReach(ctx, rec, string(key), reach, deep...)
}

// classifyProbe turns a probe answer into the three-valued outcome. The split is
// the point: a refusal is a verdict about the credential, an unreachable endpoint
// is not, and reporting the second as the first sends an operator to regenerate a
// key that was never the problem.
func classifyProbe(res ProviderProbeResult, err error) (state, detail string, models []string) {
	switch {
	case err == nil:
		models = res.Models
		if len(models) > maxProbedModelCount {
			models = models[:maxProbedModelCount]
		}
		return ProbeOK, boundProbeDetail(res.Detail), models
	case errors.Is(err, ErrProviderRefused):
		return ProbeRefused, boundProbeDetail(err.Error()), nil
	default:
		return ProbeUnreachable, boundProbeDetail(err.Error()), nil
	}
}

// boundProbeDetail keeps the stored sentence bounded and single-line. A probe
// detail that grew a newline would be a probe detail that can forge a log record.
func boundProbeDetail(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxProbeDetail {
		s = s[:maxProbeDetail]
	}
	return s
}

// keepCredentialVersion stamps the version this update will write when the key or
// endpoint changes. A row from before the column learns the version it holds now:
// its credential is known to be in place at least since then, not earlier.
func keepCredentialVersion(rec model.Record, changed bool) {
	switch {
	case changed:
		rec[colPRCredentialVersion] = rec.Int(model.ColVersion) + 1
	case rec.IsNull(colPRCredentialVersion):
		rec[colPRCredentialVersion] = rec.Int(model.ColVersion)
	}
}

// recordProbeOutcome persists one probe result. It writes the outcome even when the
// outcome is a failure: a record whose last test failed must READ as a record whose
// last test failed, and silently keeping the previous green is how a console comes
// to show a connection that stopped working days ago.
func (m *Module) recordProbeOutcome(
	ctx context.Context,
	tenant model.TenantID,
	expected ProviderRecord,
	state, detail string,
	models []string,
	elapsed time.Duration,
	capabilities ...*ProviderCapabilities,
) (ProviderRecord, error) {
	encoded := ""
	if len(models) > 0 {
		if b, err := json.Marshal(models); err == nil {
			encoded = string(b)
		}
	}
	var out ProviderRecord
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(providerRecordKind)
		if rerr != nil {
			return rerr
		}
		rec, rerr := findProviderRecordRec(ctx, sc, expected.Ref)
		if rerr != nil {
			return rerr
		}
		// A verdict belongs to the credential and endpoint actually tested. A
		// concurrent rotation/re-endpoint/revoke cannot inherit the old green.
		if rec.String(colPRState) != ProviderRecordActive ||
			rec.String(colPRSecretRef) != expected.SecretRef ||
			rec.String(colPRBaseURL) != expected.BaseURL ||
			(len(capabilities) > 0 && capabilities[0] != nil && !sameProviderDefaultModel(rec, expected.DefaultModel)) {
			return ErrProviderRecordChanged
		}
		keepCredentialVersion(rec, false)
		rec[colPRProbeState] = state
		rec[colPRProbeDetail] = detail
		rec[colPRProbeLatency] = elapsed.Milliseconds()
		rec[colPRProbedAt] = model.NewTimestamp(m.now()).String()
		rec[colPRModels] = encoded
		if state == ProbeOK && len(capabilities) > 0 && capabilities[0] != nil {
			b, err := json.Marshal(capabilities[0])
			if err != nil {
				return err
			}
			rec[colPRCapabilities] = string(b)
		} else {
			rec[colPRCapabilities] = ""
		}
		if state == ProbeOK && !rec.IsNull(colPRDefaultModel) && rec.String(colPRDefaultModel) == "" {
			if selected := initialProviderModel(rec.String(colPRKind), rec.String("service"), models); selected != "" {
				rec[colPRDefaultModel] = selected
			}
		}
		updated, rerr := repo.Update(ctx, rec)
		if rerr != nil {
			return rerr
		}
		out = providerRecordFromRecord(updated)
		return nil
	})
	if err != nil {
		return ProviderRecord{}, err
	}
	return out, nil
}

// Principal declarations of the provider-record descriptor. A record is a named
// credential locator; no column names an account.
var (
	// pdeclProviderRecordModels is the model list the probe writer marshals as a
	// JSON array of strings (provider_record.go:831-836) and the reader decodes
	// back (provider_record.go:459-464).
	pdeclProviderRecordModels = model.Nested([]string{}, model.ClassEvidence,
		model.Leaf("[]", model.None("a model id the provider listed on the last probe: provider_record.go:831-836, provider_record.go:459-464")),
	)
)

// appendProviderRepointAudit records a new address of a key: who moved it, and the host of the
// address it left and of the one it now goes to, so its owner and an auditor read where the
// key and the work of every session on it are sent. Never the key, its hint, its locator or
// the rest of the address.
func appendProviderRepointAudit(ctx context.Context, sc store.Scope, actor auth.Principal, record ProviderRecord, from, to string) error {
	event, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: orSystem(actor.Actor()), ActorKind: orSystemKind(actor.ActorKind()),
		Action: "sessions.provider_record.repoint", TargetKind: providerRecordKind, TargetID: record.ID,
		Meta: map[string]any{"provider_ref": record.Ref, "kind": record.Kind, "from_host": endpointHost(from), "to_host": endpointHost(to)},
	})
	if err == nil && event.Seq == 0 {
		return errors.New("provider key re-point audit was not persisted")
	}
	return err
}

// endpointHost is the host (and port, when it names one) of a stored endpoint; "official" for
// none, the kind's own vendor endpoint.
func endpointHost(base string) string {
	if strings.TrimSpace(base) == "" {
		return "official"
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "unreadable"
	}
	return u.Host
}

// appendProviderChangeRefused records a refused change of a key in the tenant's record: who
// asked, the key, and the names of the fields asked to change, never a value.
func appendProviderChangeRefused(ctx context.Context, sc store.Scope, actor auth.Principal, record ProviderRecord, fields []string) error {
	event, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: orSystem(actor.Actor()), ActorKind: orSystemKind(actor.ActorKind()),
		Action: "sessions.provider_record.change_refused", TargetKind: providerRecordKind, TargetID: record.ID,
		Meta: map[string]any{"provider_ref": record.Ref, "kind": record.Kind, "fields": fields},
	})
	if err == nil && event.Seq == 0 {
		return errors.New("provider key refusal audit was not persisted")
	}
	return err
}

// Commit the key change and its evidence together. Only the public reference and
// provider kind reach this event: never the key, hint, locator or endpoint.
func appendProviderRecordAudit(ctx context.Context, sc store.Scope, actor auth.Principal, verb string, record ProviderRecord) error {
	event, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: orSystem(actor.Actor()), ActorKind: orSystemKind(actor.ActorKind()),
		Action: "sessions.provider_record." + verb, TargetKind: providerRecordKind, TargetID: record.ID,
		Meta: map[string]any{"provider_ref": record.Ref, "kind": record.Kind},
	})
	if err == nil && event.Seq == 0 {
		return errors.New("provider key change audit was not persisted")
	}
	return err
}

// providerRecordUnusable is the refusal of a record that is not active, naming which of the
// two it is: only one of them can be undone.
func providerRecordUnusable(state string) error {
	if state == ProviderRecordDisabled {
		return ErrProviderRecordDisabled
	}
	return ErrProviderRecordRevoked
}

func sameProviderDefaultModel(rec model.Record, expected *string) bool {
	if expected == nil {
		return rec.IsNull(colPRDefaultModel)
	}
	return !rec.IsNull(colPRDefaultModel) && rec.String(colPRDefaultModel) == *expected
}
