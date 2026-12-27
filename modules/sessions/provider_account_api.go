// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// createProviderAccountRequest asks the server to BUILD an account's home and
// register the account that owns it. A vendor's own sign-in is never shared:
// Shared=true requires ProviderRecordRef (an organization key, cloud route or local model),
// and OwnerID prepares a person's own account in their private home (Business).
type createProviderAccountRequest struct {
	IdempotencyKey    string `json:"idempotency_key"`
	Driver            string `json:"driver"`
	Name              string `json:"name"`
	OwnerID           string `json:"owner_id,omitempty"`
	ProviderRecordRef string `json:"provider_record_ref,omitempty"`
	Shared            *bool  `json:"shared,omitempty"`
}

// adoptProviderAccountRequest names the account. An empty or null name asks the
// server to generate one; the isolation level is not a field, because an adopted
// home is shared by what it is, not by what a request says.
type adoptProviderAccountRequest struct {
	Name string `json:"name"`
}

type patchProviderAccountMetadataRequest struct {
	Name        json.RawMessage `json:"name"`
	DisplayName json.RawMessage `json:"display_name"`
	Accent      json.RawMessage `json:"accent"`
}

// errOwnAccountMetadata refuses an administrator the name and label of a person's own account.
var errOwnAccountMetadata = forbiddenErr("only its owner renames or relabels a person's own account")

// handlePatchProviderAccountMetadata edits the account's name, display label and/or color; a rename changes only the name, never the reference, home or launch configuration, and an empty display label or color clears that field. A person's own account is edited by its owner only.
func (m *Module) handlePatchProviderAccountMetadata(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body patchProviderAccountMetadataRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	name, err := accountMetadataString(body.Name)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	displayName, err := accountMetadataString(body.DisplayName)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	accent, err := accountMetadataString(body.Accent)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if name == nil && displayName == nil && accent == nil {
		writeRunErr(w, r, badRequest("provide name, display_name and/or accent"))
		return
	}
	if err := m.requireAccountAccess(r.Context(), mc, chi.URLParam(r, "ref")); err != nil {
		writeRunErr(w, r, err)
		return
	}
	// A person's own account is named and labeled by its owner: an administrator, who
	// sees it as metadata, does not rename it (dev row 2).
	if prof, err := m.GetProfile(r.Context(), mc.Tenant, chi.URLParam(r, "ref")); err == nil {
		if ownerRefuses(prof, mc.Principal) != nil {
			writeRunErr(w, r, errOwnAccountMetadata)
			return
		}
		if prof.OwnerRef == "" || prof.SharedProvider {
			if err := m.sharedProvidersEdition(); err != nil {
				writeRunErr(w, r, err)
				return
			}
		}
	}
	account, err := m.PatchProviderAccountMetadata(r.Context(), mc.Principal, mc.Tenant, chi.URLParam(r, "ref"), ProviderAccountMetadataPatch{Name: name, DisplayName: displayName, Accent: accent})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m.accountDTOFor(r.Context(), mc, account))
}

// RawMessage keeps omission distinct from explicit null, even in partial patches.
func accountMetadataString(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return nil, badRequest("each provided metadata field must be a string")
	}
	return value, nil
}

// handleCreateProviderAccount creates a provider account: a one-person subscription seat by default,
// a shared key/route/local-model account when provider_record_ref is set, or a person's
// own prepared account in Olivares AI Business when owner_id is set. A vendor's own sign-in is never shared.
func (m *Module) handleCreateProviderAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body createProviderAccountRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.IdempotencyKey == "" {
		body.IdempotencyKey = string(model.NewID())
	}
	if validAccountRetryKey(body.IdempotencyKey) {
		w.Header().Set("Idempotency-Key", body.IdempotencyKey)
	}
	ownerRaw := strings.TrimSpace(body.OwnerID)
	recordRef := strings.TrimSpace(body.ProviderRecordRef)
	if ownerRaw != "" && recordRef != "" {
		writeRunErr(w, r, badRequest("choose owner_id to prepare a person's own account or provider_record_ref for a shared provider, not both"))
		return
	}
	if body.Shared != nil && *body.Shared && recordRef == "" {
		writeRunErr(w, r, conflictErr("a vendor's own sign-in is never shared; share an organization key, cloud route or local model with provider_record_ref, or prepare a person's own account with owner_id"))
		return
	}
	var ownerID model.ID
	if ownerRaw != "" {
		if m.rt.PreparedAccounts != nil {
			if err := m.rt.PreparedAccounts(); err != nil {
				writeRunErr(w, r, err)
				return
			}
		}
		if !m.mayAdministerProfiles(r.Context(), mc) {
			writeRunErr(w, r, forbiddenErr("preparing a provider account for another person needs "+string(permProfileAdmin)))
			return
		}
		parsed, err := model.ParseID(ownerRaw)
		if err != nil || parsed.IsZero() {
			writeRunErr(w, r, &runErr{http.StatusUnprocessableEntity, "owner_id must be a valid user id"})
			return
		}
		ownerID = parsed
	}
	shared := false
	if recordRef != "" {
		if err := m.mayHoldOrganizationKeys(r.Context(), mc); err != nil {
			writeRunErr(w, r, err)
			return
		}
		addressed, err := m.addressedRecord(r.Context(), mc, recordRef)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		if err := m.refuseOwnedRecordBinding(r.Context(), mc, addressed, ""); err != nil {
			if errors.Is(err, ErrProfileNotAssigned) {
				writeRunErr(w, r, ErrProviderRecordNotFound)
				return
			}
			writeRunErr(w, r, conflictErr(err.Error()))
			return
		}
		recordRef = addressed
		shared = body.Shared == nil || *body.Shared
		if shared {
			rec, gerr := m.GetProviderRecord(r.Context(), mc.Tenant, recordRef)
			if gerr != nil {
				writeRunErr(w, r, gerr)
				return
			}
			if rec.OwnerRef == "" && rec.OwnerAccountRef == "" && !rec.Shared {
				writeRunErr(w, r, conflictErr("cannot create a shared account on an unshared organization provider; share the provider key first or pass shared: false"))
				return
			}
		}
	} else {
		if err := m.requireNamedTool(r.Context(), mc, body.Driver); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	account, err := m.CreateProviderAccount(withRequestStanding(r.Context(), mc.Standing), mc.Principal, mc.Tenant, CreateProviderAccountInput{
		Driver:            body.Driver,
		Name:              body.Name,
		IdempotencyKey:    body.IdempotencyKey,
		Owner:             ownerID,
		ProviderRecordRef: recordRef,
		SharedProvider:    shared,
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	// 201 includes an idempotent replay of this same creation intention; conceal another
	// person's private home_relative from the preparer without exposing ConfigDir.
	dto := m.accountDTO(r.Context(), account)
	if ownerRefuses(account.ProviderProfile, mc.Principal) != nil {
		dto.HomeRelative = ""
	}
	writeJSON(w, http.StatusCreated, dto)
}

// handleAdoptProviderAccount names an existing provider profile as an account, under the given name or a generated one; the database decides whether the name is free, and the home is recorded as shared isolation.
func (m *Module) handleAdoptProviderAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body adoptProviderAccountRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if err := m.requireProfileAccess(r.Context(), mc, chi.URLParam(r, "ref")); err != nil {
		writeRunErr(w, r, err)
		return
	}
	if prof, err := m.GetProfile(r.Context(), mc.Tenant, chi.URLParam(r, "ref")); err == nil && (prof.OwnerRef == "" || prof.SharedProvider) {
		if err := m.sharedProvidersEdition(); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	account, err := m.AdoptProviderAccount(r.Context(), mc.Principal, mc.Tenant, chi.URLParam(r, "ref"), body.Name)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m.accountDTO(r.Context(), account))
}
