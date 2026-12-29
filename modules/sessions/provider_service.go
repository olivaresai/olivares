// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// ProviderServiceProbe adds explicit service selection without redefining legacy
// probes. Untagged registrations continue to use ProviderProbe unchanged.
type ProviderServiceProbe interface {
	ProbeService(context.Context, ProviderProbeRequest, string) (ProviderProbeResult, error)
}

// maxPresetRefEcho bounds how much of an unknown ref an error repeats back.
const maxPresetRefEcho = 64

// providerServiceBaseURL resolves a record's service to its row of the preset
// catalog and holds the record to it: the row's kind and its documented endpoint.
// No service leaves the base as typed.
func providerServiceBaseURL(kind, service, base string) (string, error) {
	if service == "" {
		return base, nil
	}
	row, ok := modelprovider.LookupPreset(service)
	if !ok {
		if len(service) > maxPresetRefEcho {
			service = service[:maxPresetRefEcho] + "…"
		}
		return "", badRequest("unknown provider preset " + strconv.Quote(service) + "; valid presets: " + strings.Join(modelprovider.PresetRefs(), ", "))
	}
	if kind != row.Kind {
		return "", badRequest("preset " + row.Ref + " has kind " + row.Kind)
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if row.Local {
		if base == "" {
			return row.BaseURL, nil
		}
		return base, nil
	}
	if base != "" && base != row.BaseURL {
		return "", badRequest("preset " + row.Ref + " requires its documented endpoint")
	}
	return row.BaseURL, nil
}

func (m *Module) probeProviderServiceWithReach(ctx context.Context, rec ProviderRecord, key string, reach ProviderReach, deep ...bool) (ProviderProbeResult, error) {
	req := ProviderProbeRequest{Kind: rec.Kind, BaseURL: rec.BaseURL, APIKey: key, Reach: reach}
	localPreset := false
	if rec.Service != "" {
		if row, ok := modelprovider.LookupPreset(rec.Service); ok && row.Local {
			localPreset = true
		}
	}
	if len(deep) > 0 && deep[0] {
		if rec.Kind != ProviderKindOpenAICompatible || (rec.Service != "" && !localPreset) {
			return ProviderProbeResult{}, badRequest("deep tests require a self-hosted openai_compatible provider without a vendor preset")
		}
		req.Deep = true
		if rec.DefaultModel != nil {
			req.Model = *rec.DefaultModel
		}
	}
	if rec.Service == "" || localPreset {
		return m.rt.ProviderProbe.Probe(ctx, req)
	}
	p, ok := m.rt.ProviderProbe.(ProviderServiceProbe)
	if !ok {
		return ProviderProbeResult{}, badRequest("provider service discovery is unavailable")
	}
	return p.ProbeService(ctx, req, rec.Service)
}

// ParseProviderCredentialReference parses the non-secret immutable provider pin
// used only by service execution profiles: provider:<record-ref>:<record-version>.
// The version names the key and endpoint the record held then; the pin holds while
// they stay in place, across connection tests, renames and default-model changes.
func ParseProviderCredentialReference(value string) (string, int64, bool) {
	parts := strings.Split(value, ":")
	if len(parts) != 3 || parts[0] != "provider" || !validProviderRecordRef(parts[1]) {
		return "", 0, false
	}
	version, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || version <= 0 || strconv.FormatInt(version, 10) != parts[2] {
		return "", 0, false
	}
	return parts[1], version, true
}

// ProviderKeyRequest asks for one provider record's key, for one engine-internal model call
// made for one person: a routing policy run or an Ask Olivares turn.
type ProviderKeyRequest struct {
	Tenant model.TenantID
	// Principal is the person the call is for. The key opens only for a person who may use
	// the record, by the decision a session launch takes on it.
	Principal auth.Principal
	// Ref is the provider record reference (prv_…).
	Ref string
	// Version, when set, pins the key and endpoint the record held at that version: a record
	// whose key or endpoint changed since refuses (ErrProviderRecordChanged).
	Version int64
}

// ProviderKeyUse is an opened key and the one place it may be sent: the record's own
// endpoint, under the record's kind and credential header. It carries the key for the length
// of one call; the caller clears it (Clear) and never logs, traces, returns or quotes it.
type ProviderKeyUse struct {
	Ref      string
	Kind     string
	Service  string
	BaseURL  string
	Endpoint string
	Auth     modelprovider.AuthScheme
	// Reach is which addresses the call may connect to (ProviderReachOf).
	Reach ProviderReach
	key   []byte
}

// Key returns the opened key as a string, for the one request header that carries it. A Go
// string cannot be overwritten: that copy, and the request's header map holding it, live
// until the garbage collector reclaims them, so a caller builds the header inside the call
// and drops the request when the call returns.
func (u ProviderKeyUse) Key() string { return string(u.key) }

// Clear overwrites the key's bytes this use holds and drops them. It does not reach a string
// Key already returned (see Key).
func (u *ProviderKeyUse) Clear() { clear(u.key); u.key = nil }

// ProviderReach is which addresses the calls of a record may connect to. It is decided again
// on the concrete address of every connection, when it is dialed, so a name that resolves
// elsewhere later is refused then.
type ProviderReach struct {
	// Owned is a record a person owns (their own key, or an account's adopted key): it may
	// reach public addresses only.
	Owned bool
	// Internal allows loopback, link-local, private and reserved addresses and this server's
	// own addresses: an administrator's record of a model server on the organization's own
	// network (Ollama, a local preset, or an endpoint that is not a vendor's documented one).
	Internal bool
}

// ProviderReachOf is the reach of a record's calls and connection tests.
func ProviderReachOf(rec ProviderRecord) ProviderReach {
	owned := rec.OwnerRef != "" || rec.OwnerAccountRef != ""
	return ProviderReach{Owned: owned, Internal: !owned && localModelServer(rec)}
}

// providerReachFor is the reach of a record's calls and connection tests for mc:
// ProviderReachOf(rec), except that a tenant provider administrator's own record of a
// local model server (Ollama, a local preset, or a non-vendor endpoint) may also reach
// internal addresses. In Olivares AI Community, organization keys are not held, so an
// administrator's own record is the only way to add a local model server. A non-administrator,
// a department-confined caller, another person's record, and any vendor-endpoint record keep
// Internal false.
func (m *Module) providerReachFor(ctx context.Context, mc api.ModuleContext, rec ProviderRecord) ProviderReach {
	reach := ProviderReachOf(rec)
	if reach.Internal || !localModelServer(rec) {
		return reach
	}
	own := rec.OwnerRef != "" && rec.OwnerRef == auth.PersonRefOf(mc.Principal).User ||
		// The key of the server's environment that this person took for their own account.
		rec.OwnerAccountRef != "" && m.ownedRecordRefuses(ctx, mc.Tenant, mc.Principal, rec.Ref) == nil
	if own && m.mayAdministerProviders(ctx, mc) {
		reach.Internal = true
	}
	return reach
}

// localModelServer reports whether a record describes a model server the organization runs
// itself rather than a vendor's service: the Ollama kind, a local preset (vLLM, llama.cpp,
// LM Studio), or a record with no preset whose address is not its kind's vendor endpoint.
func localModelServer(rec ProviderRecord) bool {
	if rec.Kind == ProviderKindOllama {
		return true
	}
	if rec.Service != "" {
		row, ok := modelprovider.LookupPreset(rec.Service)
		return ok && row.Local
	}
	base := strings.TrimRight(strings.TrimSpace(rec.BaseURL), "/")
	return base != "" && base != ProviderVendorEndpoint(rec.Kind)
}

// ErrProviderInferenceNotInEdition refuses a model call on a provider record's key in a build
// or under a license that does not hold the capability.
var ErrProviderInferenceNotInEdition = &runErr{http.StatusForbidden, "a model call on a provider's key needs Olivares AI Engineer"}

// OpenProviderKey opens a provider record's sealed key for one engine-internal model call made
// for req.Principal. It opens it only when every one of these holds, in this order:
//
//  1. the capability is in the edition (Dependencies.ProviderInference answers nil);
//  2. the record exists in the tenant and is active;
//  3. the person may use it, by the one decision a session launch and the record's own routes
//     take (MayUseProviderRecord: owners, assignments, departments and the stored restriction);
//  4. when req.Version is set, the key and endpoint are still the ones that version held;
//  5. the vault opens it, and the record has not changed while it did.
//
// A person who may not use the record is answered exactly as for a record that does not exist
// (ErrProviderRecordNotFound): they learn nothing of it. The caller sends the key only to
// Endpoint, over the provider egress rules, and clears it when the call returns.
//
// This is the one way a provider record's key leaves the vault for inference. The census test
// lists its callers, and every other opener of a record's key (a launch, a connection test).
func (m *Module) OpenProviderKey(ctx context.Context, req ProviderKeyRequest) (ProviderKeyUse, error) {
	if m.rt.ProviderInference == nil {
		return ProviderKeyUse{}, ErrProviderInferenceNotInEdition
	}
	if err := m.rt.ProviderInference(); err != nil {
		return ProviderKeyUse{}, err
	}
	rec, err := m.GetProviderRecord(ctx, req.Tenant, req.Ref)
	if err != nil {
		return ProviderKeyUse{}, err
	}
	allowed, err := m.MayUseProviderRecord(ctx, req.Tenant, req.Principal, req.Ref)
	if err != nil {
		return ProviderKeyUse{}, err
	}
	if !allowed {
		return ProviderKeyUse{}, ErrProviderRecordNotFound
	}
	if rec.State != ProviderRecordActive {
		return ProviderKeyUse{}, providerRecordUnusable(rec.State)
	}
	if req.Version != 0 && !rec.pinHolds(req.Version) {
		return ProviderKeyUse{}, ErrProviderRecordChanged
	}
	endpoint, ok := recordEndpoint(rec)
	if !ok {
		return ProviderKeyUse{}, ErrProviderRecordChanged
	}
	use := ProviderKeyUse{
		Ref: rec.Ref, Kind: rec.Kind, Service: rec.Service, BaseURL: rec.BaseURL,
		Endpoint: endpoint, Auth: recordAuthScheme(rec),
		Reach: m.providerReachFor(ctx, api.ModuleContext{Tenant: req.Tenant, Principal: req.Principal}, rec),
	}
	if rec.SecretRef == "" {
		// A local model server registered without a key: the call carries none.
		return use, nil
	}
	if m.rt.ProviderVault == nil {
		return ProviderKeyUse{}, ErrNoProviderVault
	}
	// The use is the engine's (no session holds the key) and is recorded for the person the
	// call is for, through the record it was opened from.
	opened := auth.SecretUse{Kind: auth.SecretUseEngine, Person: req.Principal.UserID, Via: rec.Ref}
	key, err := m.rt.ProviderVault.Open(auth.WithSecretUse(ctx, opened), req.Tenant, rec.SecretRef)
	if err != nil {
		return ProviderKeyUse{}, openFailure(err)
	}
	current, err := m.GetProviderRecord(ctx, req.Tenant, req.Ref)
	if err != nil || current.State != ProviderRecordActive || current.SecretRef != rec.SecretRef ||
		current.CredentialVersion != rec.CredentialVersion || current.BaseURL != rec.BaseURL ||
		(req.Version != 0 && !current.pinHolds(req.Version)) {
		clear(key)
		return ProviderKeyUse{}, ErrProviderRecordChanged
	}
	use.key = key
	return use, nil
}

// recordAuthScheme is the credential header a record's calls carry: its preset's when it was
// made from one, else its kind's (Anthropic's x-api-key; a bearer token for every other kind).
func recordAuthScheme(rec ProviderRecord) modelprovider.AuthScheme {
	if rec.Service != "" {
		if row, ok := modelprovider.LookupPreset(rec.Service); ok && row.Auth != "" {
			return row.Auth
		}
	}
	if rec.Kind == ProviderKindAnthropic {
		return modelprovider.AuthAnthropicKey
	}
	return modelprovider.AuthBearer
}

// pinHolds reports whether the key and endpoint in place at record version v are
// still the record's: set at or before v, and v not newer than the record. A row
// from before the credential version was recorded holds only its current version.
func (r ProviderRecord) pinHolds(v int64) bool {
	since := r.CredentialVersion
	if since == 0 {
		since = r.Version
	}
	return since <= v && v <= r.Version
}
