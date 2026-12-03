// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// launchProgramProbe answers, inside a real request of the caller (the API marks a confined
// person's request with their department), the program a launch of Claude Code would run and
// the one the person's terminal would offer: the very calls a session start and a terminal
// start make, with the request's own context.
type launchProgramProbe struct{ m *Module }

func (launchProgramProbe) APINamespace() string { return "toolprobe" }

func (launchProgramProbe) Permissions() []auth.Permission {
	return []auth.Permission{"toolprobe:program:read"}
}

func (p launchProgramProbe) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/program", "toolprobe:program:read", func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		launch, err := p.m.resolveNodeProgram(r.Context(), mc.Tenant, CreateRunParams{}, providerDriverClaude)
		out := map[string]any{"launch": launch, "terminal": p.m.terminalToolProgram(r.Context(), mc.Tenant, "", providerDriverClaude)}
		if err != nil {
			out["launch_error"] = err.Error()
		}
		writeJSON(w, http.StatusOK, out)
	})
}

// A launch, and a terminal, of a person placed in a department run the release the server
// runs for anyone else. The organization's tool version selection (its pins, and in Business
// its candidate rings) is its launch configuration, read with the engine's authority
// (launchConfig): the Scope of a person confined to a department holds no organization row.
// Without launchConfig, launching or opening a terminal for a department-confined person met
// every launch with 503 «Stored tool version selection could not be read», and the person's
// terminal silently offered no release of the tool.
func TestADepartmentPersonRunsTheToolReleaseTheOrganizationRuns(t *testing.T) {
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(&fakeRunner{}),
		WithProgramResolver(func(driver string) string {
			if driver == providerDriverClaude {
				return program
			}
			return ""
		}, func(context.Context, string, string) (string, error) { return "", nil }),
	)
	h := newHarness(t, m, func(o *api.Options) { o.Modules = append(o.Modules, launchProgramProbe{m: m}) })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "larkspur-tool-release")
	var finance model.ID
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(context.Background(), model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
		finance = ws.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := h.doJSON("POST", "/v1/users", admin, map[string]any{
		"email": "owen@larkspur.example", "password": "userpass12", "tenant": tenant.String(), "role": auth.RoleEditor, "workspace_id": finance.String(),
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("a developer placed in Finance = %d %s", r.code, r.raw)
	}
	login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "owen@larkspur.example", "password": "userpass12"}, nil)
	owen, _ := login.body["token"].(string)
	if login.code != http.StatusOK || owen == "" {
		t.Fatalf("login = %d %s", login.code, login.raw)
	}

	for who, token := range map[string]string{"the owner": admin, "a developer placed in Finance": owen} {
		r := h.doJSON("GET", "/v1/m/toolprobe/program", token, nil, tenantHdr(tenant))
		if r.code != http.StatusOK || r.body["launch"] != program || r.body["launch_error"] != nil {
			t.Errorf("%s's launch runs %v (error %v) = %d %s, want %s", who, r.body["launch"], r.body["launch_error"], r.code, r.raw, program)
		}
		if r.body["terminal"] != program {
			t.Errorf("%s's terminal offers %v, want %s", who, r.body["terminal"], program)
		}
	}
}
