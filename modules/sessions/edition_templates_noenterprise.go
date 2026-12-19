//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// Session templates are part of Olivares AI Engineer. Below it the sessions
// module keeps the template table registered (schema.go), so a binary swap finds it, and holds
// no template behavior: every template route answers 403 edition_required, and a launch, a
// resume or an access change governed by a stored template is refused the same way, never run
// without the terms it was approved under. «Edit files and run commands» is the engine's own
// rules and needs no template (permission_edits_and_commands.go). A session started before
// those rules had their own reference names the catalog's built-in copy of them by its id: it
// still launches, resumes and changes access, under the same rules.

// sessionTemplatesTitle names the capability in the edition refusal.
const sessionTemplatesTitle = "Session template management"

// errSessionTemplatesEditionRequired is the refusal of a template act below Engineer.
var errSessionTemplatesEditionRequired = api.NewEditionRequired(license.EditionEngineer, "session-templates", sessionTemplatesTitle)

// sessionTemplatesEditionRequired returns HTTP 403 with edition_required because session templates are part of Olivares AI Engineer; no template is read or changed.
func sessionTemplatesEditionRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(errSessionTemplatesEditionRequired))
}

// templateRoutes mounts the template routes of the licensed build, with the same methods,
// paths and permissions and in the same order. Every route, the reads included, answers the
// refusal before reading anything.
func (m *Module) templateRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/templates", permTemplateRead, sessionTemplatesEditionRequired)
	reg.Handle("GET", "/templates/{id}", permTemplateRead, sessionTemplatesEditionRequired)
	reg.Handle("POST", "/templates", permTemplateWrite, sessionTemplatesEditionRequired)
	reg.Handle("PUT", "/templates/{id}", permTemplateWrite, sessionTemplatesEditionRequired)
	reg.Handle("DELETE", "/templates/{id}", permTemplateAdmin, sessionTemplatesEditionRequired)
	reg.Handle("POST", "/templates/{id}/duplicate", permTemplateWrite, sessionTemplatesEditionRequired)
	reg.Handle("POST", "/templates/{id}/apply", permTemplateRead, sessionTemplatesEditionRequired)
	reg.Handle("POST", "/templates/{id}/instantiate-schedule", permScheduleWrite, sessionTemplatesEditionRequired)
}

// editsAndCommandsCopy reports whether a stored template is the catalog's built-in copy of
// «Edit files and run commands».
func editsAndCommandsCopy(dto templateDTO) bool {
	return dto.Builtin && dto.Name == EditsAndCommandsTemplate
}

// applyLaunchTemplate governs a launch that names a stored template. A launch that names none
// is unchanged. The built-in copy of «Edit files and run commands» gives the engine's own rules,
// and the run names them by their reference from then on, as a new launch does; any other
// template is refused naming Olivares AI Engineer.
func (m *Module) applyLaunchTemplate(ctx context.Context, tenant model.TenantID, p *CreateRunParams) (templateDTO, []mergeConflict, error) {
	p.TemplateID = strings.TrimSpace(p.TemplateID)
	if p.TemplateID == "" {
		return templateDTO{}, nil, nil
	}
	if m.Data == nil {
		return templateDTO{}, nil, &runErr{http.StatusServiceUnavailable, "templates are not available on this node"}
	}
	dto, err := m.loadTemplate(launchConfig(ctx), tenant, p.TemplateID)
	if err != nil {
		return templateDTO{}, nil, err
	}
	if !editsAndCommandsCopy(dto) {
		return templateDTO{}, nil, errSessionTemplatesEditionRequired
	}
	if p.ExpectedTemplateVersion < 0 {
		return templateDTO{}, nil, badRequest("expected template version is invalid")
	}
	if p.ExpectedTemplateVersion > 0 && dto.Version != p.ExpectedTemplateVersion {
		return templateDTO{}, nil, &runErr{http.StatusConflict, "template changed after this launch was approved"}
	}
	if err := applyEditsAndCommands(p); err != nil {
		return templateDTO{}, nil, err
	}
	return templateDTO{ID: EditsAndCommandsRef, Name: EditsAndCommandsTemplate, Builtin: true}, nil, nil
}

// refuseAccessBeyondTemplate answers an access change on a run governed by a custom or required
// template: without the catalog its terms cannot be applied, so the change is refused naming
// Olivares AI Engineer rather than made without them.
func refuseAccessBeyondTemplate(templateDTO, string) error {
	return errSessionTemplatesEditionRequired
}

// agentStartStoredTemplate answers, below Engineer, for the stored template a session an agent
// starts in the starting session's own mode would carry: the catalog's copy of «Edit files and
// run commands» is the engine's own rules, carried by their reference as a launch names them;
// any other template is Engineer's, and the start is refused naming it rather than started
// without the template's terms.
func (m *Module) agentStartStoredTemplate(ctx context.Context, tenant model.TenantID, sender model.Record, mode string) (string, int64, error) {
	held := forbiddenErr(errSessionTemplatesEditionRequired.Error() + " This session's template is not carried to a session it starts in its own permission mode; " + narrowerOrConsole(mode) + ".")
	if m.Data == nil {
		return "", 0, held
	}
	dto, err := m.loadTemplate(launchConfig(ctx), tenant, strings.TrimSpace(sender.String(colTemplateID)))
	if err != nil {
		return "", 0, agentTemplateUnreadable(err)
	}
	if !editsAndCommandsCopy(dto) {
		return "", 0, held
	}
	return editsAndCommandsCarried(mode)
}
