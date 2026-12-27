// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// errorEdition is the edition a refusal code sends a person to: the edition field of its body,
// the same one its remedy names (the add-on code stands for Business). A client reads `edition`
// from every edition refusal, this table's and edition_required's, and never parses a sentence.
var errorEdition = map[string]string{
	"addon_requires_license":        license.EditionBusiness,
	"audit_export_unavailable":      license.EditionBusiness,
	"business_required":             license.EditionBusiness,
	"caep_requires_business":        license.EditionBusiness,
	"connector_unavailable":         license.EditionBusiness,
	"departments_unavailable":       license.EditionBusiness,
	"multi_idp_requires_enterprise": license.EditionBusiness,
	"organizations_unavailable":     license.EditionEnterprise,
	"posture_export_unavailable":    license.EditionBusiness,
	"role_unavailable":              license.EditionBusiness,
}

// ErrorBody constructs the documented REST error envelope. The message must
// already be safe for the client; this function does not sanitize internal errors.
// It adds error.remedy, the code's fixed next step in errorRemedy, and error.remedy_key, its
// stable key, when it has one.
// Callers may attach operation-specific fields without discarding this envelope.
func ErrorBody(code, message string) map[string]any {
	e := map[string]string{"code": code, "message": message}
	if remedy := errorRemedy[code]; remedy != "" {
		e["remedy"] = remedy
		e["remedy_key"] = remedyKey(code)
	}
	if code == "license_not_activated" {
		// Every path that answers this code carries the one command that activates the license.
		e["action"] = license.ActivationCommand
	}
	if edition := errorEdition[code]; edition != "" {
		e["edition"] = edition
	}
	return map[string]any{"error": e}
}

// domainClaimedBody is the 409 of a claimed email domain: the sentence, the domain, and what
// holds it (auth.DomainClaimedError): held_by_kind directory or identity_provider with held_by,
// its name, for a holder of the scope being written, other_scope for another scope's, which is
// never named. The console words the refusal from these fields in the reader's language.
func domainClaimedBody(err error, message string) map[string]any {
	body := ErrorBody("domain_claimed", message)
	var claimed *auth.DomainClaimedError
	if errors.As(err, &claimed) {
		e := body["error"].(map[string]string)
		e["domain"] = claimed.Domain
		if claimed.HolderKind != "" {
			e["held_by_kind"] = claimed.HolderKind
		}
		if claimed.HolderName != "" {
			e["held_by"] = claimed.HolderName
		}
	}
	return body
}

// ModuleErrorBody preserves a beta handler's existing message when it has no
// specific machine code. The HTTP status still identifies the failure category.
func ModuleErrorBody(message string) map[string]any {
	return ErrorBody("module_error", message)
}

// WriteStepUpPolicyUnavailable answers, for a step-up gate a module writes itself, the
// refusal of a gate that could not read the deployment's step-up policy, or the age of the
// account's rights data: when err is auth.ErrStepUpPolicyUnavailable or
// auth.ErrRightsDataUnavailable it writes what writeError writes for it (503 with its code and
// Retry-After) and reports true; otherwise it writes nothing.
func WriteStepUpPolicyUnavailable(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, auth.ErrStepUpPolicyUnavailable) {
		return false
	}
	w.Header().Set("Retry-After", "5")
	status, code, message := stepUpAnswer(RequestContext(w), err)
	WriteJSON(w, status, ErrorBody(code, message))
	return true
}

// WriteStepUpRefusal answers, for a module's own writer, the refusal of an administrative
// step-up (ModuleContext.AdminChangeStepUp) as the core routes answer it: 403 step_up_required
// with the remedy the saved policy asks for, 403 rights_data_stale, or what
// WriteStepUpPolicyUnavailable writes. It reports whether err is such a refusal; otherwise it
// writes nothing.
func WriteStepUpRefusal(w http.ResponseWriter, err error) bool {
	if WriteStepUpPolicyUnavailable(w, err) {
		return true
	}
	if !errors.Is(err, auth.ErrStepUpRequired) {
		return false
	}
	status, code, message := stepUpAnswer(RequestContext(w), err)
	WriteJSON(w, status, ErrorBody(code, message))
	return true
}

// stepUpAnswer is the status, the code and the message writeError gives the refusal of an
// administrative step-up, for a surface that answers in its own envelope.
func stepUpAnswer(ctx context.Context, refusal error) (status int, code, message string) {
	status, code = statusFor(refusal)
	if sentence, unread := honestSeamMessage[code]; unread {
		return status, code, sentence
	}
	return status, code, clientMessage(ctx, refusal, code)
}
