// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The provider-record administration surface, under /v1/m/sessions/providers.
//
// PERMISSION TIERS. read lists and gets (never a value); write registers, renames,
// re-endpoints, ROTATES and tests; admin revokes, which is irreversible for that
// id. Testing is a write and not a read on purpose: it spends the credential's
// reputation with the provider, it can be rate-limited by them, and it changes the
// row it reports on.
//
// THE NAMESPACE. These are `sessions:provider:*` and not `providers:*` because a
// module's permission namespace IS its API namespace — the catalog validator splits
// on ':' and drops anything whose first component is not the module's own. A
// top-level `providers:*` namespace would require a top-level `providers` module,
// which §4 A1 of the design rejects with its blast radius measured.
const (
	permProviderRead  auth.Permission = "sessions:provider:read"
	permProviderWrite auth.Permission = "sessions:provider:write"
	permProviderAdmin auth.Permission = "sessions:provider:admin"
)

func providerRecordPermissions() []auth.Permission {
	return []auth.Permission{permProviderRead, permProviderWrite, permProviderAdmin}
}

// providerRecordRoutes mounts the provider-record administration surface under /v1/m/sessions/.
func (m *Module) providerRecordRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/provider-presets", permProviderRead, m.handleListProviderPresets)
	reg.Handle("GET", "/providers", permProviderRead, m.handleListProviderRecords)
	reg.Handle("POST", "/providers", permProviderWrite, m.handleCreateProviderRecord)
	reg.Handle("GET", "/providers/{ref}", permProviderRead, m.handleGetProviderRecord)
	reg.Handle("PATCH", "/providers/{ref}", permProviderWrite, m.handlePatchProviderRecord)
	reg.Handle("POST", "/providers/{ref}/test", permProviderWrite, m.handleTestProviderRecord)
	// A person revokes the key they added as their own (provider_record_owner.go); any other
	// key's revoke needs sessions:provider:admin, which the handler asks.
	reg.Handle("POST", "/providers/{ref}/revoke", permProviderWrite, m.handleRevokeProviderRecord)
}

// providerRecordDTO is the ONLY shape a reader ever sees.
//
// It has no field for the credential and no field for the vault locator, and both
// omissions are deliberate. The value is obvious. The LOCATOR is subtler: it is not
// secret, but it is the name a caller would need to ask the vault with, and there
// is no reason for a browser to hold it.
type providerRecordDTO struct {
	ProviderRef string `json:"provider_ref"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	BaseURL     string `json:"base_url,omitempty"`
	Service     string `json:"service,omitempty"`
	Version     int64  `json:"version,omitempty"`
	// KeyHint is four characters. It exists to tell two credentials apart in a
	// picker and it is useless for anything else.
	KeyHint string `json:"key_hint,omitempty"`
	State   string `json:"state"`
	// Models are what the LAST SUCCESSFUL probe reported. They are an observation
	// with a timestamp, not a catalog: a provider can add or retire a model without
	// this list moving, which is why probed_at travels beside it.
	Models       []string              `json:"models,omitempty"`
	Capabilities *ProviderCapabilities `json:"capabilities,omitempty"`
	DefaultModel *string               `json:"default_model"`
	// ProbeState is "" (never tested), ok, refused or unreachable. It is three
	// values and not a boolean because "the provider rejected this credential" and
	// "I could not reach the provider" send an operator to different places.
	ProbeState     string `json:"probe_state,omitempty"`
	ProbeDetail    string `json:"probe_detail,omitempty"`
	ProbeLatencyMS *int64 `json:"probe_latency_ms,omitempty"`
	ProbedAt       string `json:"probed_at,omitempty"`
	CreatedAt      string `json:"created_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
	RevokedAt      string `json:"revoked_at,omitempty"`
	// RotatedAt is when the current key was stored: on create or by a rotation.
	// Absent for a record without a key, or when the engine does not know it.
	RotatedAt string `json:"rotated_at,omitempty"`
	// Own is true for a key the caller added as their own: nobody else lists, reads or uses
	// it, an administrator included, and its owner disables, enables and revokes it.
	Own bool `json:"own,omitempty"`
	// Shared is true for an organization key an administrator shared with everyone on the
	// server (Olivares AI Engineer). An organization key that is not shared is the
	// administrators' and its assignees'.
	Shared bool `json:"shared,omitempty"`
	// OpenToEveryone is true for an active shared organization provider (shown to provider
	// administrators) that currently has no allow bindings confining it and is therefore
	// open to everyone on the server.
	OpenToEveryone bool `json:"open_to_everyone,omitempty"`
}

// createProviderRecordRequest registers one provider. APIKey is the only field that
// carries a credential; it appears in no response and in no log.
type createProviderRecordRequest struct {
	Kind         string  `json:"kind"`
	DisplayName  string  `json:"display_name"`
	BaseURL      string  `json:"base_url"`
	Service      string  `json:"service,omitempty"`
	APIKey       string  `json:"api_key"`
	DefaultModel *string `json:"default_model"`
	// Organization adds a key nobody owns, for the organization, instead of the caller's own
	// (Olivares AI Engineer; sessions:provider:admin). Absent or false, the key is the
	// caller's own.
	Organization bool `json:"organization,omitempty"`
	// Shared controls whether a new organization provider is shared with everyone on the
	// server (default true when Organization is true; set false to create it closed to
	// non-administrators atomically). Setting Shared=true on a personal provider is refused.
	Shared *bool `json:"shared,omitempty"`
}

// patchProviderRecordRequest renames, re-endpoints and/or rotates. Kind is absent
// because a record's kind decides what is injected into a child, so changing it
// under an existing binding would redefine every launch that binding authorizes.
type patchProviderRecordRequest struct {
	DisplayName  *string `json:"display_name"`
	BaseURL      *string `json:"base_url"`
	APIKey       *string `json:"api_key"`
	DefaultModel *string `json:"default_model"`
	// State is "active" or "disabled"; a revoked provider stays revoked.
	State *string `json:"state"`
	// Shared shares an organization key with everyone on the server, or stops sharing it
	// (Olivares AI Engineer; sessions:provider:admin). A person's own key is never shared.
	Shared *bool `json:"shared"`
}

// fields names what the request asks to change, for the record of a refusal: names, never values.
func (b patchProviderRecordRequest) fields() []string {
	var out []string
	for name, set := range map[string]bool{
		"display_name": b.DisplayName != nil, "base_url": b.BaseURL != nil, "api_key": b.APIKey != nil,
		"default_model": b.DefaultModel != nil, "state": b.State != nil, "shared": b.Shared != nil,
	} {
		if set {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func toProviderRecordDTO(r ProviderRecord) providerRecordDTO {
	var version int64
	if r.Service != "" {
		version = r.Version
	}
	var probeLatencyMS *int64
	if r.ProbedAt != "" || r.ProbeMillis > 0 {
		ms := r.ProbeMillis
		probeLatencyMS = &ms
	}
	return providerRecordDTO{
		ProviderRef: r.Ref, Kind: r.Kind, DisplayName: r.DisplayName, BaseURL: r.BaseURL,
		Service: r.Service, Version: version,
		KeyHint: r.KeyHint, State: r.State, Models: r.Models,
		DefaultModel: r.DefaultModel, Capabilities: r.Capabilities,
		ProbeState: r.ProbeState, ProbeDetail: r.ProbeDetail, ProbeLatencyMS: probeLatencyMS,
		ProbedAt: r.ProbedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, RevokedAt: r.RevokedAt,
		RotatedAt: r.RotatedAt,
		// Only its owner is ever shown a person's own key (ownedRecordRefuses).
		Own:    r.OwnerRef != "",
		Shared: r.Shared,
	}
}

// providerRecordOpenToEveryone reports whether rec is an active shared organization provider
// that no allow binding limits: someone nobody assigned anything may use it.
func (m *Module) providerRecordOpenToEveryone(ctx context.Context, tenant model.TenantID, rec ProviderRecord) (bool, error) {
	if rec.State != ProviderRecordActive || !m.isRecordShared(rec) {
		return false, nil
	}
	if m.rt.ProfileAccess == nil {
		return true, nil
	}
	return m.rt.ProfileAccess.MayUse(api.EngineAuthority(api.DetachRequestContext(ctx)), tenant, auth.Principal{}, rec.Ref, "")
}

// providerRecordDTOFor is the record as its caller reads it: administrators of providers are
// also told whether it is open to everyone (left out when its assignments cannot be read).
func (m *Module) providerRecordDTOFor(ctx context.Context, mc api.ModuleContext, rec ProviderRecord, isAdmin bool) providerRecordDTO {
	dto := toProviderRecordDTO(rec)
	if isAdmin {
		open, err := m.providerRecordOpenToEveryone(ctx, mc.Tenant, rec)
		dto.OpenToEveryone = err == nil && open
	}
	return dto
}

// handleListProviderPresets lists the vendor endpoints a provider can be registered at by preset; it holds no secret and no tenant data.
func (m *Module) handleListProviderPresets(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusOK, listResponse[modelprovider.Preset]{Items: modelprovider.Presets()})
}

// handleListProviderRecords lists the tenant's registered providers as kinds, names and hints, never a credential.
func (m *Module) handleListProviderRecords(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	// A key the caller may use no profile on is not listed (the model path stays with the assignment).
	probeCtx := auth.WithAuthorizationRecording(r.Context(), nil)
	records, page, err := listVisibleBy(m, listQuery(r), func(q model.Query) ([]ProviderRecord, model.Page, error) {
		return m.ListProviderRecords(r.Context(), mc.Tenant, state, kind, q)
	}, func(rec ProviderRecord) error {
		err := m.requireRecordAccess(probeCtx, mc, rec.Ref)
		var edition *api.EditionRequiredError
		if errors.As(err, &edition) {
			return ErrProfileNotAssigned
		}
		return err
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	isAdmin := m.mayAdministerProviders(probeCtx, mc)
	out := listResponse[providerRecordDTO]{Items: make([]providerRecordDTO, 0, len(records))}
	for _, rec := range records {
		out.Items = append(out.Items, m.providerRecordDTOFor(r.Context(), mc, rec, isAdmin))
	}
	out.Cursor, out.HasMore = page.Cursor, page.HasMore
	writeJSON(w, http.StatusOK, out)
}

// handleCreateProviderRecord registers one provider credential; the engine seals the value and returns only a four-character hint.
func (m *Module) handleCreateProviderRecord(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := providerStepUp(r, mc.Principal); err != nil {
		writeRunErr(w, r, err)
		return
	}
	var body createProviderRecordRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	owner, err := m.keyOwnerFor(r.Context(), mc, body.Organization)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	var shared *bool
	if body.Organization {
		if body.Shared != nil {
			shared = body.Shared
		} else {
			yes := true
			shared = &yes
		}
	} else if body.Shared != nil && *body.Shared {
		writeRunErr(w, r, errOwnKeyNotShared)
		return
	}
	rec, err := m.CreateProviderRecord(r.Context(), mc.Tenant, CreateProviderRecordInput{
		Kind: body.Kind, Service: body.Service, DisplayName: body.DisplayName, BaseURL: body.BaseURL, APIKey: body.APIKey,
		DefaultModel: body.DefaultModel,
		Actor:        mc.Principal,
		ownerPerson:  owner,
		Shared:       shared,
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	probeCtx := auth.WithAuthorizationRecording(r.Context(), nil)
	writeJSON(w, http.StatusCreated, m.providerRecordDTOFor(r.Context(), mc, rec, m.mayAdministerProviders(probeCtx, mc)))
}

// handleGetProviderRecord returns one registered provider by its reference, without its credential.
func (m *Module) handleGetProviderRecord(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref, err := m.addressedRecord(r.Context(), mc, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	rec, err := m.GetProviderRecord(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	probeCtx := auth.WithAuthorizationRecording(r.Context(), nil)
	writeJSON(w, http.StatusOK, m.providerRecordDTOFor(r.Context(), mc, rec, m.mayAdministerProviders(probeCtx, mc)))
}

// handlePatchProviderRecord renames a provider, changes its endpoint and/or rotates its credential in place.
//
// Using a key is not changing it: a person's own key is changed by that person alone (anyone
// else is answered as for a key that does not exist), and a key nobody owns by its
// administrators (sessions:provider:admin), never by who may only use it. Every refused change
// of a key that exists is in the tenant's record.
func (m *Module) handlePatchProviderRecord(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body patchProviderRecordRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.DisplayName == nil && body.BaseURL == nil && body.APIKey == nil && body.DefaultModel == nil && body.State == nil && body.Shared == nil {
		writeJSON(w, http.StatusBadRequest, errorBody("nothing to change: provide display_name, base_url, api_key, default_model, state and/or shared"))
		return
	}
	asked := chi.URLParam(r, "ref")
	refuse := func(err error) {
		m.recordChangeRefused(r.Context(), mc, asked, body.fields())
		writeRunErr(w, r, err)
	}
	if body.Shared != nil {
		// Sharing an organization key is the edition's and the administrators'.
		if err := m.mayHoldOrganizationKeys(r.Context(), mc); err != nil {
			refuse(err)
			return
		}
	}
	// A person's own key is disabled or enabled by that person; a key nobody owns
	// by its administrators (sessions:provider:admin).
	if body.State != nil && !m.mayAdministerRecord(r.Context(), mc, asked) {
		// Disabling stops every bound session as revoking does, so it needs the same right.
		m.recordChangeRefused(r.Context(), mc, asked, body.fields())
		writeJSON(w, http.StatusForbidden, errorBody("disabling or enabling a provider needs "+string(permProviderAdmin)))
		return
	}
	pureDisable := body.State != nil && *body.State == ProviderRecordDisabled &&
		body.DisplayName == nil && body.BaseURL == nil && body.APIKey == nil &&
		body.DefaultModel == nil && body.Shared == nil
	ref, err := m.addressedRecord(r.Context(), mc, asked)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if ref != strings.TrimSpace(asked) {
		// Another person's own key, or one the caller may not use: answered below exactly as a
		// key that does not exist, and recorded when it does.
		m.recordChangeRefused(r.Context(), mc, asked, body.fields())
	} else if err := m.mayChangeRecord(r.Context(), mc, ref, pureDisable); err != nil {
		refuse(err)
		return
	}
	if body.BaseURL != nil || body.APIKey != nil {
		// Replacing the key or the address changes what every bound session sends, so it
		// asks for the same step-up as adding the provider; a rename does not (Root 01:0xZ).
		if err := providerStepUp(r, mc.Principal); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	var addressStepUp error
	if body.BaseURL != nil {
		addressStepUp = stepUpRunErr(r.Context(), mc.Principal)
	}
	rec, err := m.PatchProviderRecord(r.Context(), mc.Tenant, ref, ProviderRecordPatch{
		DisplayName: body.DisplayName, BaseURL: body.BaseURL, APIKey: body.APIKey,
		DefaultModel: body.DefaultModel, State: body.State, Shared: body.Shared,
		Actor: mc.Principal, AddressStepUp: addressStepUp,
	})
	if err != nil {
		if errors.Is(err, addressStepUp) {
			refuse(err)
			return
		}
		writeRunErr(w, r, err)
		return
	}
	probeCtx := auth.WithAuthorizationRecording(r.Context(), nil)
	writeJSON(w, http.StatusOK, m.providerRecordDTOFor(r.Context(), mc, rec, m.mayAdministerProviders(probeCtx, mc)))
}

// errChangeNeedsKeyAdmin refuses a change of a key nobody owns to who may only use it.
var errChangeNeedsKeyAdmin = forbiddenErr("changing a key you do not own needs " + string(permProviderAdmin) + ": using a key does not let you change it")

// mayChangeRecord is the owner rule of a write on a record the caller may address: its owner
// (addressedRecord let only them through) changes a person's own key; a key nobody owns is
// changed by its administrators alone, and requires Olivares AI Engineer (P5) for every change
// other than pure disabling (Rule 2.5 teardown).
func (m *Module) mayChangeRecord(ctx context.Context, mc api.ModuleContext, ref string, pureDisable bool) error {
	account, person, err := m.recordOwners(ctx, mc.Tenant, ref)
	if err != nil {
		return err
	}
	if account != "" || person != "" {
		return nil
	}
	if !pureDisable {
		if err := m.sharedProvidersEdition(); err != nil {
			return err
		}
	}
	if m.mayAdministerProviders(ctx, mc) {
		return nil
	}
	return errChangeNeedsKeyAdmin
}

// recordChangeRefused writes a refused change of the record ref to the tenant's record. A
// reference no record has is not recorded; a record that cannot be written is logged, and the
// refusal stands either way.
func (m *Module) recordChangeRefused(ctx context.Context, mc api.ModuleContext, ref string, fields []string) {
	ref = strings.TrimSpace(ref)
	if m.Data == nil || !validProviderRecordRef(ref) {
		return
	}
	// Recorded with the engine's authority: a person placed in a department holds no key of the
	// organization in their Scope, and their refused change of one is on the record too.
	ctx = launchConfig(ctx)
	rec, err := m.GetProviderRecord(ctx, mc.Tenant, ref)
	if err != nil {
		return
	}
	err = m.Data.Mutate(context.WithoutCancel(ctx), mc.Tenant, func(sc store.Scope) error {
		return appendProviderChangeRefused(ctx, sc, mc.Principal, rec, fields)
	})
	if err != nil && m.log != nil {
		m.log.Error("sessions: a refused change of a provider key could not be recorded", "provider_ref", rec.Ref, "error", err)
	}
}

// handleTestProviderRecord lists models; deep=true also qualifies the selected model.
func (m *Module) handleTestProviderRecord(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	deep := r.URL.Query().Get("deep")
	if deep != "" && deep != "true" && deep != "false" {
		writeJSON(w, http.StatusBadRequest, errorBody("deep must be true or false"))
		return
	}

	ref, err := m.addressedRecord(r.Context(), mc, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if account, person, oerr := m.recordOwners(r.Context(), mc.Tenant, ref); oerr == nil && account == "" && person == "" {
		if err := m.sharedProvidersEdition(); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	rec, err := m.testProviderRecordWithReach(r.Context(), mc.Tenant, ref, func(rec ProviderRecord) ProviderReach {
		return m.providerReachFor(r.Context(), mc, rec)
	}, deep == "true")
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// A probe that REACHED the provider and was refused is a successful test with a
	// negative verdict, not a failed request: the row it returns carries the verdict,
	// and answering 4xx here would make the console show a transport error for a
	// credential question it did get an answer to.
	writeJSON(w, http.StatusOK, toProviderRecordDTO(rec))
}

// handleRevokeProviderRecord withdraws a provider credential for good; the record keeps its id so the sessions it authorized still read truthfully.
func (m *Module) handleRevokeProviderRecord(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	ref, err := m.addressedRecordForRevoke(r.Context(), mc, chi.URLParam(r, "ref"))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if !m.mayAdministerRecord(r.Context(), mc, ref) {
		m.recordChangeRefused(r.Context(), mc, ref, []string{"revoke"})
		writeJSON(w, http.StatusForbidden, errorBody("revoking a provider needs "+string(permProviderAdmin)))
		return
	}
	rec, err := m.RevokeProviderRecord(r.Context(), mc.Principal, mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toProviderRecordDTO(rec))
}

// providerStepUp is acceptance (Root 2026-10-02 19:20Z): adding a provider key, or replacing its key
// or address, asks for the deployment's administrative step-up, as adding a person does
// (5ef7ef98); revoking narrows access and does not. The policy is none by
// default, so nothing changes until an operator turns it on. A token is not a person and passes,
// as for a deployment (modules/deploy requireStepUp): automation that adds providers through the
// API keeps working, under its own grant. It does not send a stored key to another address
// (ProviderRecordPatch.AddressStepUp). One that a person got from a session that owed the
// step-up does not keep working: it is that session, asked the same (auth.TokenStepUpRefusal).
func providerStepUp(r *http.Request, p auth.Principal) error {
	if p.Kind != auth.KindUser {
		return stepUpRefusalRunErr(auth.TokenStepUpRefusal(r.Context(), p))
	}
	return stepUpRunErr(r.Context(), p)
}

// stepUpRunErr is core/api's step-up gate (requireStepUp) as a run error: nil when p meets the
// deployment's administrative step-up, which an API token never does.
func stepUpRunErr(ctx context.Context, p auth.Principal) error {
	if auth.StepUpSatisfied(ctx, p) {
		return nil
	}
	return stepUpRefusalRunErr(auth.StepUpRefusal(ctx, p))
}

func stepUpRefusalRunErr(refusal error) error {
	if refusal == nil {
		return nil
	}
	if errors.Is(refusal, auth.ErrRightsDataStale) {
		return &codedRunErr{&runErr{http.StatusForbidden, refusal.Error()}, "rights_data_stale"}
	}
	if errors.Is(refusal, auth.ErrRightsDataUnavailable) {
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, auth.RightsDataUnavailableSentence}, "rights_data_unavailable"}
	}
	if errors.Is(refusal, auth.ErrStepUpPolicyUnavailable) {
		return &codedRunErr{&runErr{http.StatusServiceUnavailable, auth.StepUpPolicyUnavailableSentence}, "policy_unavailable"}
	}
	return &codedRunErr{&runErr{http.StatusForbidden, refusal.Error()}, "step_up_required"}
}
