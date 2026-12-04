// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// gatedHarness boots a sqlite engine with an administrator and an organization behind gate,
// the route gate an edition's build asks about every route an authenticated caller reaches.
func gatedHarness(t *testing.T, gate func(method, pattern string) error) *harness {
	t.Helper()
	dir := t.TempDir()
	return gatedStoreHarness(t, dir, filepath.Join(dir, "edition.db"), gate)
}

func gatedStoreHarness(t *testing.T, dir, dsn string, gate func(method, pattern string) error, selected ...string) *harness {
	t.Helper()
	saved := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	thisEdition.routeGate = gate

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	if len(selected) != 0 {
		if err := saveNodeModuleSelection(dir, append(standardModuleSelection(), selected...), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: dsn, DataDir: dir,
		Version: "edition-test", Logger: discardLog(), NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "edition@example.invalid", "edition-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(ctx, "edition@example.invalid", "edition-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, h: eng.api.Handler(), st: eng.store, authr: eng.authr, adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Edition", "edition").TenantID.String()}
}

// A workspace registered in the store, optionally placed under a department.
func registerShapeWorkspace(t *testing.T, h *harness, slug string, parent model.ID) model.ID {
	t.Helper()
	var ws model.Workspace
	err := h.st.Mutate(t.Context(), model.TenantID(h.tenantA), func(sc store.Scope) error {
		var err error
		ws, err = sc.Workspaces().Create(t.Context(), model.Workspace{Slug: slug, Name: slug, Status: model.StatusActive, ParentID: parent})
		if err != nil {
			return err
		}
		draft := model.AuditDraft{Action: "workspace.create", TargetKind: "core.workspace", TargetID: ws.ID, Actor: "fixture", ActorKind: model.ActorUser}
		if !parent.IsZero() {
			draft.Meta = map[string]any{"parent": parent.String()}
		}
		_, err = sc.Audit().Append(t.Context(), draft)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return ws.ID
}

// placementLicence publishes a live license for the test, so that the build's own
// route gate admits the paid reads a qualified reader makes. The licensed build sets it
// (workspace_binding_refusal_enterprise_test.go); this build has no license to publish.
var placementLicence func(*testing.T)

// A refused P6 source binding is Engineer for a known T7 workspace and
// Business for an I8 department or an ambiguous T7/I8 node. The write is
// refused in both builds here so both exercise the same production HTTP gate;
// every other route keeps the build's own gate.
func TestWorkspaceBindingRefusalUsesOnlyVisiblePlacement(t *testing.T) {
	const route = "/v1/m/sourcescope/bindings"
	refusedRead := ""
	refuse := func(method, pattern string) error {
		if method == http.MethodPost && pattern == route {
			return api.NewEditionRequired(license.EditionEngineer, "sourcescope", "Source bindings")
		}
		if method == http.MethodGet && pattern == refusedRead {
			return api.NewEditionRequired(license.EditionBusiness, "placement-read", "A placement read")
		}
		return nil
	}
	// The two refusals go in front of each gate the build sets; the build's gate answers the rest.
	before := func(build func(method, pattern string) error) func(method, pattern string) error {
		return func(method, pattern string) error {
			if err := refuse(method, pattern); err != nil || build == nil {
				return err
			}
			return build(method, pattern)
		}
	}
	// A build with a registered route gate asks it, in place of the edition route gate, about
	// every matched route (api.Options.RegisteredRouteGate): the refusals are staged there too,
	// or the write would never meet them. Set before boot; restored after the engine closes.
	if registered := thisEdition.registeredRouteGate; registered != nil {
		thisEdition.registeredRouteGate = before(registered)
		t.Cleanup(func() { thisEdition.registeredRouteGate = registered })
	}
	h := gatedStoreHarness(t, t.TempDir(), ":memory:", before(thisEdition.routeGate), "sourcescope")
	if placementLicence != nil {
		placementLicence(t)
	}
	// An edition may supply a constructor for a department service even when
	// this installation omits the directory add-on and the constructor returns nil.
	// The placement reader goes only with an installed service.
	bs := &bootState{st: h.st, authr: h.authr}
	installed := bs.departmentPlacement(bs.departmentService()) != nil
	t.Logf("Department service installed: %t", installed)
	plain := registerShapeWorkspace(t, h, "plain", "")
	root := registerShapeWorkspace(t, h, "engineering", "")
	registerShapeWorkspace(t, h, "platform", root)
	// Directory reconciliation can move a department to the root. The audit
	// action identifies that placement even if its directory marker was removed.
	detached := registerShapeWorkspace(t, h, "detached", root)
	if err := h.st.Mutate(t.Context(), model.TenantID(h.tenantA), func(sc store.Scope) error {
		if _, err := sc.Workspaces().SetParent(t.Context(), detached, ""); err != nil {
			return err
		}
		_, err := sc.Audit().Append(t.Context(), model.AuditDraft{Action: "ldap.orgtree.department.move", TargetKind: "core.workspace", TargetID: detached, Actor: "fixture", ActorKind: model.ActorUser})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.st.Mutate(t.Context(), model.TenantID(h.tenantA), func(sc store.Scope) error {
		_, err := sc.Workspaces().Create(t.Context(), model.Workspace{Slug: "legacy", Name: "Legacy", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	other := createOrganizationFixture(t, h.st, "Other", "other").TenantID.String()
	registerOther := *h
	registerOther.tenantA = other
	registerShapeWorkspace(t, &registerOther, "foreign-workspace", "")
	tenantAdmin := h.newUser("scope-admin@example.invalid", "scope-fixture-password", h.tenantA, auth.RoleAdmin)
	editor := h.newUser("scope-editor@example.invalid", "scope-fixture-password", h.tenantA, auth.RoleEditor)
	foreign := h.newUser("other-editor@example.invalid", "scope-fixture-password", other, auth.RoleEditor)
	if installed {
		// P6/T7/I8: the qualified readers must actually reach all the
		// collections used to distinguish workspace and department.
		for _, token := range []string{tenantAdmin, h.adminToken} {
			for _, path := range placementReads {
				status, _ := h.req(http.MethodGet, path, token, h.tenantA, nil)
				if status != http.StatusOK {
					t.Fatalf("EDITIONS P6/T7/I8: reader's direct GET %s = %d, want 200", path, status)
				}
			}
		}
	}
	probe := func(token, tenant, slug string) string {
		t.Helper()
		code, raw := h.req(http.MethodPost, route, token, tenant,
			map[string]string{"source_type": "mcp", "source_ref": "server", "scope_tree": "workspace", "scope_ref": slug})
		if code != http.StatusForbidden {
			t.Fatalf("EDITIONS P6/T7/I8: got %d %s, want 403", code, raw)
		}
		return string(raw)
	}
	check := func(raw, edition, message, rows string) {
		t.Helper()
		var got struct {
			Error struct{ Code, Edition, Message string }
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatal(err)
		}
		if got.Error.Code != "edition_required" || got.Error.Edition != edition || got.Error.Message != message {
			t.Errorf("EDITIONS %s: got %s, want edition_required %s %q", rows, raw, edition, message)
		}
	}
	unknown := probe(h.adminToken, h.tenantA, "absent")
	check(unknown, "business", "Assigning an MCP server to a workspace whose department status is unknown is part of Olivares AI Business.", "P6 + T7/I8")
	requireUnknown := func(token, tenant, slug string) {
		t.Helper()
		if got := probe(token, tenant, slug); got != unknown {
			t.Errorf("EDITIONS P6 + T7/I8: %q returned %s, want byte-identical %s", slug, got, unknown)
		}
	}
	checkHidden := func() {
		t.Helper()
		for _, slug := range []string{"plain", "engineering", "platform", "detached", "legacy", "foreign-workspace", "absent"} {
			requireUnknown(editor, h.tenantA, slug)
			requireUnknown(foreign, h.tenantA, slug)
			if !installed {
				requireUnknown(h.adminToken, h.tenantA, slug)
				requireUnknown(tenantAdmin, h.tenantA, slug)
			}
		}
	}
	checkHidden()
	if installed {
		for _, token := range []string{tenantAdmin, h.adminToken} {
			check(probe(token, h.tenantA, "plain"), "engineer", "Assigning an MCP server to a registered workspace is part of Olivares AI Engineer.", "P6 + T7")
			for _, slug := range []string{"engineering", "platform", "detached"} {
				check(probe(token, h.tenantA, slug), "business", "Assigning an MCP server to a department is part of Olivares AI Business.", "P6 + I8")
			}
			requireUnknown(token, h.tenantA, "legacy")
			requireUnknown(token, h.tenantA, "foreign-workspace")
		}
	}
	if err := h.st.Mutate(t.Context(), model.TenantID(h.tenantA), func(sc store.Scope) error {
		bindings, err := sc.Ext("sourcescope.binding")
		if err != nil {
			return err
		}
		_, err = bindings.Create(t.Context(), model.Record{
			"source_type": "tool", "source_ref": "claude", "scope_tree": "workspace", "scope_ref": "plain",
			"workspace_id": plain.String(), "enabled": true, "effect": "allow", "created_by": "fixture",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	checkHidden()
	if installed {
		for _, token := range []string{tenantAdmin, h.adminToken} {
			check(probe(token, h.tenantA, "plain"), "business", "Assigning an MCP server to a department is part of Olivares AI Business.", "P6 + I8")
		}
	}
	// One evidence read the route gate refuses: the qualified readers get the
	// unknown answer, as for an absent node, for both a plain and a department.
	for _, path := range placementReads {
		refusedRead = path
		if status, _ := h.req(http.MethodGet, path, h.adminToken, h.tenantA, nil); status == http.StatusOK {
			t.Fatalf("EDITIONS P6/T7/I8: refused read %s answered 200", path)
		}
		for _, token := range []string{tenantAdmin, h.adminToken} {
			for _, slug := range []string{"plain", "legacy", "engineering", "absent"} {
				requireUnknown(token, h.tenantA, slug)
			}
		}
	}
	refusedRead = ""
}

// placementReads are the direct reads of all the evidence a placement uses.
var placementReads = []string{"/v1/workspaces", "/v1/members", "/v1/groups", "/v1/audit",
	"/v1/m/governance/rbac/grants", "/v1/m/governance/rbac/inheritance-filters",
	"/v1/m/governance/policies", "/v1/m/sourcescope/bindings"}
