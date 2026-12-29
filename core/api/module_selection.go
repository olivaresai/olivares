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
	"github.com/olivaresai/olivares/core/modulespec"
)

// ModuleSelectionService reads and changes the deployment's module selection:
// which optional modules the engine runs. The composition root implements it; a
// change is recorded in the deployment settings and the running engine follows it
// live. A change it can take only at start restarts the engine when no session
// runs, so the reply says whether it is restarting; while one runs that part is
// saved for the next start, and the reply says that (RestartRequired).
type ModuleSelectionService interface {
	ModuleSelection(ctx context.Context) (ModuleSelectionDTO, error)
	SelectModules(ctx context.Context, actor auth.Principal, selected []string) (ModuleSelectionDTO, error)
}

// ModuleSelectionDTO is the selection and what each module does on this node.
type ModuleSelectionDTO struct {
	Modules []ModuleStateDTO `json:"modules"`
	// Restarting says the engine is restarting itself to apply the change; the
	// console waits for it and reconnects.
	Restarting bool `json:"restarting,omitempty"`
	// RestartRequired answers a change that is saved and of which a part applies the
	// next time the engine starts: a module the engine builds at start, and those that
	// need it. The engine did not restart itself, because a session runs or because it
	// cannot. The rest of the change runs now. Nothing was stopped.
	RestartRequired bool `json:"restart_required,omitempty"`
	// RunningSessions is how many sessions this engine runs now. A change that needs
	// a restart is not applied while any run, so the console and the CLI say so
	// before and after Apply. Always sent: a reply without it is not a reply that
	// says none run.
	RunningSessions int `json:"running_sessions"`
}

// ModuleStateDTO is one module of the catalog.
type ModuleStateDTO struct {
	Name string `json:"name"`
	// Selected: the administrator chose it.
	Selected bool `json:"selected"`
	// Running: it runs on this node now (selected, required, or always on).
	Running bool `json:"running"`
	// AlwaysOn: the engine cannot run without it; it cannot be deselected.
	AlwaysOn bool `json:"always_on,omitempty"`
	// Requires names the modules it runs with; RequiredBy the running modules
	// that keep it on although it is not selected.
	Requires   []string `json:"requires,omitempty"`
	RequiredBy []string `json:"required_by,omitempty"`
	// HoldsData: its tables hold rows in this installation. A module that is not
	// running keeps that data, but nothing acts on it (finops off: budgets are no
	// longer enforced), so the screen says so before and after it is turned off.
	HoldsData bool `json:"holds_data,omitempty"`
	// EngineRowsOnly: every row HoldsData counts is one the engine writes itself while the
	// module is off (FinOps: the spend a person's limit is held against), so nothing a person
	// stored waits to be read in it and the rows do not open the module below its edition.
	EngineRowsOnly bool `json:"-"`
	// ActivatedBy names the active edition add-ons (activation families) that run
	// it although it may not be selected: enabling the family enabled it.
	ActivatedBy []string `json:"activated_by,omitempty"`
	// AppliesLive: turning this module on or off takes effect in the running engine
	// at once, with no restart. False when the running engine cannot follow the
	// change: it turns on or off a module whose wiring the engine builds when it
	// starts (this one or one it requires), or it turns the inference proxy off while
	// sessions route their model calls through it. The change is then saved and
	// applies at the next start (restart_required). Always sent: an omitted false
	// would read as unknown.
	AppliesLive bool `json:"applies_live"`
	// UnavailableCode is a stable machine code explaining why this module cannot run
	// on this host ("converter_missing" or "confinement_unavailable") so the console
	// can localize the message. When non-empty, Running is false.
	UnavailableCode string `json:"unavailable_code,omitempty"`
	// UnavailableReason explains why this module cannot run on this host (for example,
	// when the packaged document converter is not installed) for authenticated operators
	// and CLI output. When non-empty, Running is false.
	UnavailableReason string `json:"unavailable_reason,omitempty"`
}

var (
	// ErrModulesUnavailable: no module selection service is wired. 501.
	ErrModulesUnavailable = errors.New("api: module selection is not available on this engine")
	// ErrUnknownModule: the selection names a module this build does not have. 400.
	ErrUnknownModule = errors.New("api: unknown module")
	// ErrModulesNotRecorded: the selection could not be saved. 503.
	ErrModulesNotRecorded = errors.New("api: module selection not recorded in the deployment settings")
	// ErrModulesRestartUnavailable: the selection is saved, but a module that follows
	// a change live failed to, so the running engine is not what was chosen. It applies
	// at the next start. 503 modules_restart_unavailable. A change that only waits for
	// the next start is not a failure: it answers 200 with restart_required.
	ErrModulesRestartUnavailable = errors.New("api: the running engine could not follow the module selection")
)

func (s *Server) moduleSelectionSvc(w http.ResponseWriter, r *http.Request) (ModuleSelectionService, bool) {
	if s.moduleSelection == nil {
		s.writeError(w, r, ErrModulesUnavailable)
		return nil, false
	}
	return s.moduleSelection, true
}

func (s *Server) handleModuleSelection(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	svc, ok := s.moduleSelectionSvc(w, r)
	if !ok {
		return
	}
	dto, err := svc.ModuleSelection(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleSelectModules(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	p := mc.Principal
	if !s.requireStepUp(w, r, p) {
		return
	}
	svc, ok := s.moduleSelectionSvc(w, r)
	if !ok {
		return
	}
	var in struct {
		Selected []string `json:"selected"`
	}
	if err := decodeJSON(w, r, &in); err != nil || in.Selected == nil {
		s.badRequest(w, r, RequestBodyErrorMessage(err, "selected is required: the modules to run, by name"))
		return
	}
	refusal, err := s.moduleAboveEdition(r.Context(), svc, in.Selected)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if refusal != nil {
		writeJSON(w, http.StatusForbidden, EditionRefusalBody(refusal))
		return
	}
	dto, err := svc.SelectModules(r.Context(), p, in.Selected)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// moduleAboveEdition is the edition refusal of the first module the selection turns on that the
// running edition does not hold (modules.json edition), or nil. A module that is on already
// stays as it is, and so does one whose tables hold rows and whose placement keeps them readable
// below its edition (reads_below): turning it on is how what a person stored stays readable,
// exportable and removable. Rows the engine writes itself (EngineRowsOnly) are not what a person
// stored: the spend ledger every session adds to does not open FinOps. A module with a read
// every edition serves (openRoutes: the proof of origin of the running binary, through
// observability) may be turned on too, for that read. The refusal names the module's title, or
// the module itself. An engine without an edition gate (Options.EditionRouteGate nil) checks no
// edition here either, as it checks none on the routes.
func (s *Server) moduleAboveEdition(ctx context.Context, svc ModuleSelectionService, selected []string) (*EditionRequiredError, error) {
	if s.editionRouteGate == nil {
		return nil, nil
	}
	running := s.runningEdition()
	specs := map[string]modulespec.Spec{}
	for _, spec := range modulespec.All() {
		specs[spec.Namespace] = spec
	}
	var current map[string]ModuleStateDTO
	for _, name := range selected {
		spec, ok := specs[name]
		if !ok || license.EditionCovers(running, spec.Edition) {
			continue
		}
		if current == nil {
			dto, err := svc.ModuleSelection(ctx)
			if err != nil {
				return nil, err
			}
			current = make(map[string]ModuleStateDTO, len(dto.Modules))
			for _, m := range dto.Modules {
				current[m.Name] = m
			}
		}
		if was := current[name]; was.Selected || was.Running || was.HoldsData && !was.EngineRowsOnly && spec.ReadsBelow || moduleHasOpenRoute(spec.Namespace) {
			continue
		}
		title := spec.Title
		if title == "" {
			title = "The " + spec.Namespace + " module"
		}
		return NewEditionRequired(spec.Edition, spec.Namespace, title), nil
	}
	return nil, nil
}
