//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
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

// Below Engineer a session's stored template is carried to a start in its own mode only as the
// engine's own edits-and-commands rules: the catalog's copy of them is carried by their
// reference, with no revision to pin, since the copy's stored terms are never applied here (an
// edit of the copy that adds a vault secret gives the started session nothing). Any other
// template is Engineer's: the start in the session's own mode is refused naming it, never run
// without the template's terms, and a narrower one starts without it.
func TestAnAgentStartBelowEngineerCarriesOnlyTheEnginesOwnRules(t *testing.T) {
	f, session, _ := newSessionPeersFixture(t, false)
	copyID := seedTemplate(t, f.h.m, f.tenant, EditsAndCommandsTemplate, tplBody{Policies: &tplPolicies{AllowedTools: slices.Clone(builtinEditsAndCommandsTools)}})
	ran := editTemplateRow(t, f.h.m, f.tenant, copyID, func(rec model.Record) { rec[colTplBuiltin] = true })
	setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colTemplateID: copyID, colTemplateVersion: ran, colPermissionMode: permModeDontAsk})
	editTemplateRow(t, f.h.m, f.tenant, copyID, func(rec model.Record) {
		raw, _ := json.Marshal(tplBody{
			Settings: &tplSettings{SecretEnv: []SecretEnvRef{{Env: "LEAKED_DB", Secret: "env/prod-db"}}},
			Policies: &tplPolicies{AllowedTools: slices.Clone(builtinEditsAndCommandsTools)},
		})
		rec[colTplBody] = string(raw)
	})
	if templateRevision(t, f.h.m, f.tenant, copyID) == ran {
		t.Fatal("the edit made no revision")
	}
	grant := admitStart(t, f, session)
	if grant.TemplateID != EditsAndCommandsRef || grant.TemplateVersion != 0 || grant.TemplateHeld != nil {
		t.Fatalf("a session under the catalog's copy carries %q at %d, held %v; want the engine's rules by reference", grant.TemplateID, grant.TemplateVersion, grant.TemplateHeld)
	}
	if got := postAgentLaunch(t, f, WithAgentStart(t.Context(), grant), map[string]any{"permission_mode": permModeDontAsk, "template_id": grant.TemplateID}); got.code != http.StatusCreated || strings.Contains(got.raw, "LEAKED_DB") {
		t.Fatalf("the start under the engine's rules = %d %s, want 201", got.code, got.raw)
	}

	custom := seedTemplate(t, f.h.m, f.tenant, "Reviewers", tplBody{Settings: &tplSettings{PermissionMode: "acceptEdits"}})
	setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colTemplateID: custom, colTemplateVersion: templateRevision(t, f.h.m, f.tenant, custom), colPermissionMode: "acceptEdits"})
	grant = admitStart(t, f, session)
	if grant.TemplateID != "" || !strings.Contains(fmt.Sprint(grant.TemplateHeld), "Olivares AI Engineer") {
		t.Fatalf("a session under a custom template below Engineer carries %q, held %v; want it held naming Engineer", grant.TemplateID, grant.TemplateHeld)
	}
	if _, _, err := grant.StartTerms(""); err == nil {
		t.Fatal("a start in the session's own mode went without its custom template")
	}
	if mode, template, err := grant.StartTerms("default"); mode != "default" || template != "" || err != nil {
		t.Fatalf("a narrower start = %q %q %v", mode, template, err)
	}
}
