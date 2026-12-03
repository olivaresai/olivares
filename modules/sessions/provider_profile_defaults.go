// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"strings"
)

// A profile's defaults for its new sessions: the model a session starts on and the
// effort it runs at when the launch names none. They are the profile's, not the
// person's: every new session of the profile, from the console, the CLI or the API,
// starts on them, and a session that names its own keeps its own.
//
// A default is only a choice the launch already makes. It fills the empty model or
// effort of a new launch, after the template (whose terms win) and before the key's
// saved default model (provider_default_model.go), and then goes through every check
// a typed choice goes through: the assignment of the model (refuseModel), Claude Code's
// effort levels, and the tool's own answer. A resume runs what it ran.
//
// Who changes them is who changes how the profile launches (changesWhereWorkGoes): on a
// person's own profile its owner, and on a profile nobody owns its administrators
// (sessions:profile:admin), as a key's default model is its owner's. Who may only launch on
// it changes neither (403).
//
// It is declared only where the launch carries it (the driver's LaunchTerms): a default
// for a choice the tool's launch does not take would be shown and never applied, so it
// is refused with 422. For Codex the model travels on thread/start and the effort on
// every turn/start (driver_codex.go). The sandbox and the approval policy of a Codex
// thread are not defaults of their own here: the launch derives both from the session's
// permission (codexDriver.launchPolicy), which the profile already declares with
// session_permission_mode under the run administration rules of that permission.

// colPPDefaultModel and colPPDefaultEffort are the declared defaults. NULL declares
// none, and the tool's own default (or the key's saved default model) applies.
const (
	colPPDefaultModel  = "default_model"
	colPPDefaultEffort = "default_effort"
)

// validateProfileDefaults checks a declared default model and effort against the
// profile's driver. Nil leaves a default unchanged and "" withdraws it; both pass.
func (m *Module) validateProfileDefaults(driver string, model, effort *string) error {
	if model == nil && effort == nil {
		return nil
	}
	terms, known := m.LaunchTermsFor(driver)
	if model != nil && *model != "" {
		if !validToolCatalogModelID(*model) {
			return badRequest("default_model must be a model id without spaces, at most 200 characters, or empty to withdraw it")
		}
		if !known || terms.Model != TermCarried {
			return &runErr{http.StatusUnprocessableEntity,
				"driver " + driver + " takes no model at launch, so a default_model would never be applied"}
		}
	}
	if effort != nil && *effort != "" {
		if driver == providerDriverClaude {
			if !validEffortLevels[*effort] {
				return badRequest("invalid default_effort (want low|medium|high|xhigh|max, or empty to withdraw it)")
			}
		} else if !validOpenProviderTerm(*effort) {
			return badRequest("invalid default_effort")
		}
		if !known || terms.Effort != TermCarried {
			return &runErr{http.StatusUnprocessableEntity,
				"driver " + driver + " takes no effort at launch, so a default_effort would never be applied"}
		}
	}
	return nil
}

// trimmedDefault is the stored form of a declared default: trimmed, "" for none.
func trimmedDefault(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	return &t
}

// applyProfileDefaults fills a new launch's empty model and effort from the profile.
// A resume keeps the model and effort its run was started with.
func applyProfileDefaults(p *CreateRunParams, policy sessionPolicy) {
	if p.resuming {
		return
	}
	if strings.TrimSpace(p.Model) == "" && policy.defaultModel != "" {
		p.Model = policy.defaultModel
	}
	if strings.TrimSpace(p.Effort) == "" && policy.defaultEffort != "" {
		p.Effort = policy.defaultEffort
	}
}
