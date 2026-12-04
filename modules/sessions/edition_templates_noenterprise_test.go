//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// templatesHeld is whether this build carries session templates (EDITIONS Engineer). A
// shared test whose case launches through a stored template runs that case where it is held.
const templatesHeld = false

// Below Engineer every template route answers the edition refusal, a launch that names a stored
// template is refused naming Engineer before anything starts, and the catalog's built-in copy of
// «Edit files and run commands», which sessions started before its reference name, still launches
// under the engine's own rules and names them by their reference from then on.
func TestCommunityRefusesSessionTemplatesAndKeepsTheBuiltInCopy(t *testing.T) {
	h, _, admin, tenant := attachHTTPHarness(t)
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/v1/m/sessions/templates"},
		{http.MethodPost, "/v1/m/sessions/templates"},
		{http.MethodGet, "/v1/m/sessions/templates/" + model.NewID().String()},
		{http.MethodPost, "/v1/m/sessions/templates/" + model.NewID().String() + "/apply"},
	} {
		r := h.do(call.method, call.path, admin, tenantHdr(tenant))
		if r.code != http.StatusForbidden || !strings.Contains(r.raw, "edition_required") || !strings.Contains(r.raw, "engineer") {
			t.Fatalf("%s %s = %d %s, want 403 edition_required naming Engineer", call.method, call.path, r.code, r.raw)
		}
	}

	custom := seedTemplate(t, h.m, tenant, "Custom", tplBody{Settings: &tplSettings{PermissionMode: "plan"}})
	wr := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir(), "name": "ws-templates"}, tenantHdr(tenant))
	if wr.code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", wr.code, wr.raw)
	}
	refused := h.doJSON(http.MethodPost, "/v1/m/sessions/runs", admin, map[string]any{
		"transport": "stream-json", "isolation": "native", "permission_mode": "",
		"workspace_ref": wr.body["workspace_ref"], "provider_profile_ref": ensureRuntimeTestProfileRef(t, h.m, tenant),
		"template_id": custom,
	}, tenantHdr(tenant))
	if refused.code != http.StatusForbidden || !strings.Contains(refused.raw, "edition_required") {
		t.Fatalf("a launch under a stored template = %d %s, want 403 edition_required", refused.code, refused.raw)
	}

	var builtin string
	if err := h.m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(context.Background(), model.Record{
			colTplName: EditsAndCommandsTemplate, colTplDescription: editsAndCommandsDescription,
			colTplAuthor: "system", colTplBuiltin: true, colTplBody: "{}",
		})
		builtin = rec.String(model.ColID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "permission_mode": "", "template_id": builtin})
	d, err := h.m.getRun(t.Context(), tenant, ref)
	if err != nil || d.TemplateID != EditsAndCommandsRef || d.PermissionMode != permModeDontAsk {
		t.Fatalf("run under the built-in copy = template %q mode %q err %v, want %q under dontAsk", d.TemplateID, d.PermissionMode, err, EditsAndCommandsRef)
	}
}
