// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// communityCommandServer is a Community server over HTTP: the Community composition with its
// route gate armed from the start, so a CLI command meets what an installed Community server
// answers. It returns the harness, the engine and the connection flags of its administrator.
func communityCommandServer(t *testing.T) (*harness, *engine, []string) {
	t.Helper()
	gate := editionPortsForBuild().routeGate
	if gate == nil {
		t.Fatal("the Community build has no route gate: a capability placed above Community is served")
	}
	saved := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	thisEdition.routeGate = gate
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "community.db"), DataDir: dir,
		Version: "community-commands-test", Logger: discardLog(), NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "community@example.invalid", "community-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(ctx, "community@example.invalid", "community-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, h: eng.api.Handler(), authr: eng.authr, st: eng.store, adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Community", "community").TenantID.String()}
	h.stepUp(token)
	server := httptest.NewServer(h.h)
	t.Cleanup(server.Close)
	return h, eng, []string{"--server", server.URL, "--token", token, "--tenant", h.tenantA}
}

// The review policies of the approval engine are Community (EDITIONS R2): `olivares policy`
// lists, reads, creates, updates and removes them against a Community server. A shape beyond
// the Community line is the API's own refusal, 403 edition_required naming Business, which the
// CLI answers with the edition exit code.
func TestCommunityPolicyCommandsManageReviewPolicies(t *testing.T) {
	_, _, creds := communityCommandServer(t)
	run := func(args ...string) (string, error) {
		t.Helper()
		out, _, err := execRoot(t, append(append([]string{"policy"}, args...), creds...)...)
		return out, err
	}
	review := `{"name":"review pushes","kind":"approval","enabled":true,"spec":{"required_approvals":1,"match":{"action":"gitpublish.push"}}}`
	out, err := run("create", "--data", review, "-o", "json")
	if err != nil {
		t.Fatalf("policy create in Community: %v", err)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.ID == "" {
		t.Fatalf("policy create printed %q (%v); want the stored policy with its id", out, err)
	}
	if out, err := run("ls", "-o", "json"); err != nil || !strings.Contains(out, created.ID) {
		t.Fatalf("policy ls in Community = %q, %v; want the created policy", out, err)
	}
	if out, err := run("get", created.ID, "-o", "json"); err != nil || !strings.Contains(out, "review pushes") {
		t.Fatalf("policy get in Community = %q, %v; want the created policy", out, err)
	}
	renamed := strings.Replace(review, "review pushes", "review every push", 1)
	if _, err := run("update", created.ID, "--data", renamed); err != nil {
		t.Fatalf("policy update in Community: %v", err)
	}

	for name, tc := range map[string]struct {
		args    []string
		message string
	}{
		"create bound to a change record": {[]string{"create", "--data",
			`{"name":"record","kind":"approval","enabled":true,"spec":{"required_approvals":1,"match":{"action":"gitpublish.push"},"change_record":{"system":"servicenow","key":"CHG0030001"}}}`},
			"Approval policies bound to a change record require Olivares AI Business."},
		"update into a change class": {[]string{"update", created.ID, "--data",
			`{"name":"review every push","kind":"approval","enabled":true,"spec":{"required_approvals":2,"match":{"action":"gitpublish.push","change_class":"sensitive"}}}`},
			"Approval policies that depend on what a change touches require Olivares AI Business."},
	} {
		_, err := run(tc.args...)
		if err == nil || exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: err = %v (exit %d); want the API's edition refusal %q, exit %d", name, err, exitcode.From(err), tc.message, exitcode.Edition)
		}
	}

	if _, err := run("rm", created.ID, "--yes"); err != nil {
		t.Fatalf("policy rm in Community: %v", err)
	}
	if _, err := run("get", created.ID); err == nil || exitcode.From(err) != exitcode.NotFound {
		t.Fatalf("policy get after rm = %v; want not found", err)
	}
}

// The permissions reads are Community (EDITIONS R1): `olivares governance rbac` reads the grant
// vocabulary, the roles, the permission groups, the grants and the delegation authority from a
// Community server. Inheritance filters, which change the authority a node inherits, are a
// scoped grant shape (Business): the route gate refuses them in the Community build, and the CLI
// answers with the edition exit code and the gate's sentence.
func TestCommunityGovernanceRBACCommandsReadAndRefuseBusinessShapes(t *testing.T) {
	_, _, creds := communityCommandServer(t)
	run := func(args ...string) (string, error) {
		t.Helper()
		out, _, err := execRoot(t, append(append([]string{"governance", "rbac"}, args...), creds...)...)
		return out, err
	}
	for _, args := range [][]string{
		{"catalog"}, {"delegation-authority"}, {"roles", "ls"}, {"permission-groups", "ls"}, {"grants", "ls"},
	} {
		if _, err := run(args...); err != nil {
			t.Errorf("governance rbac %s in Community: %v", strings.Join(args, " "), err)
		}
	}
	for _, args := range [][]string{
		{"filters", "ls"}, {"filters", "set", "workspace", "payments", "--class", "session"},
	} {
		_, err := run(args...)
		if err == nil || exitcode.From(err) != exitcode.Edition || !strings.Contains(err.Error(), "Grant inheritance filtering is part of Olivares AI Business.") {
			t.Errorf("governance rbac %s in Community = %v (exit %d); want the route gate's refusal naming Business, exit %d",
				strings.Join(args, " "), err, exitcode.From(err), exitcode.Edition)
		}
	}
}

// Coordinating the sessions you started is Community (EDITIONS S4): `olivares session peers`
// chooses which of them a session may message against a Community server, reads the choice back
// and clears it. A peer that is not a live session of that folder is the API's own answer, not
// an edition refusal.
func TestCommunitySessionPeersChoosesOwnSessions(t *testing.T) {
	h, eng, creds := communityCommandServer(t)
	m := eng.sessionsMod
	// The stub tool uses no MCP server, and the fixture starts no hook listener.
	m.SessionMCP = nil
	sessions.WithRunner(approvalProjectionRunner{})(m)
	m.UseExecutionEnvironmentRef("community-commands-test")
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(context.Context, model.TenantID, sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		return sessions.LaunchDecision{Allowed: true}, nil
	}))(m)
	var profile struct {
		Ref string `json:"profile_ref"`
	}
	if code, raw := h.req(http.MethodPost, "/v1/m/sessions/provider-profiles", h.adminToken, h.tenantA, map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
	}); code != http.StatusCreated || json.Unmarshal(raw, &profile) != nil {
		t.Fatalf("profile = %d %s", code, raw)
	}
	ownProfile(t, h, profile.Ref)
	var folder struct {
		Ref string `json:"workspace_ref"`
	}
	if code, raw := h.req(http.MethodPost, "/v1/m/sessions/workspaces", h.adminToken, h.tenantA, map[string]any{
		"name": "Peers folder", "root_path": t.TempDir(),
	}); code != http.StatusCreated || json.Unmarshal(raw, &folder) != nil {
		t.Fatalf("folder = %d %s", code, raw)
	}
	launch := func() (ref, sid string) {
		t.Helper()
		var run struct {
			Ref string `json:"run_ref"`
			SID string `json:"canonical_sid"`
		}
		code, raw := h.req(http.MethodPost, "/v1/m/sessions/runs", h.adminToken, h.tenantA, map[string]any{
			"transport": "stream-json", "permission_mode": "default", "isolation": "native",
			"provider_profile_ref": profile.Ref, "workspace_ref": folder.Ref,
		})
		if code != http.StatusCreated || json.Unmarshal(raw, &run) != nil || run.Ref == "" {
			t.Fatalf("launch = %d %s", code, raw)
		}
		t.Cleanup(func() { h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/stop", h.adminToken, h.tenantA, nil) })
		if run.SID == "" {
			var read struct {
				SID string `json:"canonical_sid"`
			}
			h.reqInto(http.MethodGet, "/v1/m/sessions/runs/"+run.Ref, h.adminToken, h.tenantA, nil, &read)
			run.SID = read.SID
		}
		if run.SID == "" {
			t.Fatalf("session %s has no session ID", run.Ref)
		}
		return run.Ref, run.SID
	}
	lead, _ := launch()
	_, peerSID := launch()
	peers := func(args ...string) (string, error) {
		t.Helper()
		out, _, err := execSessionCLI(t, nil, append(append([]string{"session", "peers", lead}, args...), creds...)...)
		return out, err
	}

	out, err := peers(peerSID, "-o", "json")
	if err != nil {
		t.Fatalf("session peers in Community: %v", err)
	}
	var chosen struct {
		Peers []string `json:"peers"`
	}
	if err := json.Unmarshal([]byte(out), &chosen); err != nil || len(chosen.Peers) != 1 || chosen.Peers[0] != peerSID {
		t.Fatalf("session peers printed %q (%v); want the session's choice of %s", out, err, peerSID)
	}
	if out, err := peers(); err != nil || !strings.Contains(out, peerSID) {
		t.Fatalf("session peers read back = %q, %v; want %s", out, err, peerSID)
	}
	if out, err := peers("--none"); err != nil || !strings.Contains(out, "may message no session") {
		t.Fatalf("session peers --none = %q, %v; want no session", out, err)
	}
	_, err = peers("osn_01a10199-9a94-7d38-b856-ff57cca8d2ff")
	if err == nil || exitcode.From(err) == exitcode.Edition || !strings.Contains(err.Error(), "peer must be another readable live session") {
		t.Fatalf("session peers naming no live session = %v (exit %d); want the API's own answer, never the edition refusal", err, exitcode.From(err))
	}
}
