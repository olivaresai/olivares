// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Live edition/license endpoints: the console/CLI surface for installing,
// observing and HOT-APPLYING a commercial license without a restart (the Grafana/
// Elastic in-place model). Like the secret + source endpoints these are
// SUPERADMIN-gated (a deployment-wide edition change must not be editable by one
// tenant's admin) and the WRITES additionally require an AAL3 step-up (privilege-
// shaped). The read carries no secret (a license blob is not a credential — it is a
// signed, public attestation) so the GET needs no step-up.
//
// OPEN-CORE (LICENSING.md): these endpoints persist/observe/hot-apply the license
// artifact; they NEVER gate a feature on it. In the community build the install
// simply stores and displays the attestation (ready for an in-place binary swap);
// the consumer of an attested claim is the closed enterprise build's add-on
// entitlement. User accounts are never part of it — self-hosted users are
// unlimited in every tier (B10, core/auth/seatcap.go).

func (s *Server) licenseSvc(w http.ResponseWriter, r *http.Request) (LicenseService, bool) {
	if s.license == nil {
		s.writeError(w, r, ErrLicenseUnavailable)
		return nil, false
	}
	return s.license, true
}

func (s *Server) handleLicenseStatus(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	svc, ok := s.licenseSvc(w, r)
	if !ok {
		return
	}
	st, err := svc.LicenseStatus(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleInstallLicense(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if !s.requireStepUp(w, r, p) {
		return
	}
	svc, ok := s.licenseSvc(w, r)
	if !ok {
		return
	}
	var in struct {
		License     string `json:"license"`
		Acknowledge bool   `json:"acknowledge"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	if strings.TrimSpace(in.License) == "" {
		s.badRequest(w, r, "license blob is required")
		return
	}
	st, err := svc.InstallLicense(r.Context(), in.License, in.Acknowledge)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleUninstallLicense(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if !s.requireStepUp(w, r, p) {
		return
	}
	svc, ok := s.licenseSvc(w, r)
	if !ok {
		return
	}
	// acknowledge rides as a query flag so a body-less DELETE (curl/CLI) still works;
	// the console sets it explicitly when removing a license drops below the active estate.
	ack := r.URL.Query().Get("acknowledge") == "true"
	st, err := svc.UninstallLicense(r.Context(), ack)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleActivateLicenseKey activates a Stage 2 license key from the Web Console
// (`POST /v1/console/license/activate`), optionally triggering a 1-click edition switch.
//
// Security property SP-5 (STAGE2-SPEC §5.2): requires `system:admin` (enforced by router),
// fresh step-up authentication (`s.requireStepUp`), and writes a signed audit ledger entry
// (`license.activate` and, when switching, `edition.switch.requested`) with ZERO bytes of
// the activation key.
func (s *Server) handleActivateLicenseKey(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if !s.requireStepUp(w, r, p) {
		return
	}
	svc, ok := s.licenseSvc(w, r)
	if !ok {
		return
	}
	act, ok := svc.(LicenseKeyActivator)
	if !ok {
		s.writeError(w, r, ErrLicenseUnavailable)
		return
	}
	var in struct {
		Key      string `json:"key"`
		Transfer bool   `json:"transfer"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "invalid JSON body"))
		return
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		s.badRequest(w, r, "key is required")
		return
	}
	res, err := act.ActivateLicenseKey(r.Context(), key, in.Transfer)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// SP-5: signed audit ledger entry recording actor, result, edition, instance_id, and transfer flag — NEVER the key!
	if s.st != nil {
		meta := map[string]any{
			"result":    res.Result,
			"edition":   res.Edition,
			"transfer":  in.Transfer,
			"finished":  res.Finished,
			"switching": res.Switching,
		}
		if res.InstanceID != "" {
			meta["instance_id"] = res.InstanceID
		}
		if res.ErrorCode != "" {
			meta["error_code"] = res.ErrorCode
		}
		_ = s.auditLicenseActivation(r, mc, "license.activate", meta)
		if res.Switching {
			swMeta := map[string]any{
				"edition":  res.Edition,
				"transfer": in.Transfer,
			}
			if res.InstanceID != "" {
				swMeta["instance_id"] = res.InstanceID
			}
			_ = s.auditLicenseActivation(r, mc, "edition.switch.requested", swMeta)
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) auditLicenseActivation(r *http.Request, mc ModuleContext, action string, meta map[string]any) error {
	return s.st.Mutate(r.Context(), model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(r.Context(), model.AuditDraft{
			Actor:      mc.Principal.Actor(),
			ActorKind:  mc.Principal.ActorKind(),
			Action:     action,
			TargetKind: model.Kind("core.license"),
			Meta:       meta,
		})
		if err != nil {
			return err
		}
		if event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		return nil
	})
}
