// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

const secretUseLaunchValue = "community-fixture-F8q9W2x7"

// attachSecretAtLaunch boots the production engine at edition ("" is Community), stores
// env/record-test and has an administrator launch a session that attaches it, and returns
// the launch's answer. Only the external tool runner and the launch approval are test
// doubles; the sealed store, the vault adapter and the record are the engine's own.
func attachSecretAtLaunch(t *testing.T, edition string) (*harness, *engine, auth.Principal, model.TenantID, int, []byte) {
	t.Helper()
	h, eng := sessionSecretEngine(t, edition)
	ctx := t.Context()
	tenant := model.TenantID(h.tenantA)
	p, err := eng.authr.Authenticate(ctx, h.adminToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = eng.secretStore.Put(ctx, p, tenant, "env/record-test", secretUseLaunchValue, ""); err != nil {
		t.Fatal(err)
	}
	m := eng.sessionsMod
	// This stub tool uses no MCP server; the boot fixture starts no hook listener.
	m.SessionMCP = nil
	sessions.WithRunner(approvalProjectionRunner{})(m)
	m.UseExecutionEnvironmentRef("record-test")
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(_ context.Context, _ model.TenantID, _ sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		return sessions.LaunchDecision{Allowed: true}, nil
	}))(m)
	var profile struct {
		Ref string `json:"profile_ref"`
	}
	code, raw := h.req(http.MethodPost, "/v1/m/sessions/provider-profiles", h.adminToken, h.tenantA, map[string]any{"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir()})
	if code != http.StatusCreated {
		t.Fatalf("profile: %d %s", code, raw)
	}
	if err = json.Unmarshal(raw, &profile); err != nil {
		t.Fatal(err)
	}
	code, raw = h.req(http.MethodPost, "/v1/m/sessions/runs", h.adminToken, h.tenantA, map[string]any{"provider_profile_ref": profile.Ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native", "secret_env": []sessions.SecretEnvRef{{Env: "RECORD_TOKEN", Secret: "env/record-test"}}})
	return h, eng, p, tenant, code, raw
}

// launchWithAttachedSecret is attachSecretAtLaunch at an edition that attaches, and returns
// the run.
func launchWithAttachedSecret(t *testing.T, edition string) (*harness, *engine, auth.Principal, model.TenantID, string) {
	t.Helper()
	h, eng, p, tenant, code, raw := attachSecretAtLaunch(t, edition)
	if code != http.StatusCreated {
		t.Fatalf("launch: %d %s", code, raw)
	}
	var run struct {
		Ref string `json:"run_ref"`
	}
	if err := json.Unmarshal(raw, &run); err != nil {
		t.Fatal(err)
	}
	if run.Ref == "" {
		t.Fatal("launch has no session reference")
	}
	t.Cleanup(func() { h.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/stop", h.adminToken, h.tenantA, nil) })
	return h, eng, p, tenant, run.Ref
}

// recordEntries returns the entries of one record (a tenant's, or the auth partition's
// when tenant is the system tenant) whose action starts with prefix, and fails on any
// entry that holds the launch's value.
func recordEntries(t *testing.T, eng *engine, tenant model.TenantID, prefix string) []struct {
	e    model.AuditEvent
	meta string
} {
	t.Helper()
	var out []struct {
		e    model.AuditEvent
		meta string
	}
	walk := func(log store.AuditLog) error {
		return log.(store.CanonicalWalker).WalkCanonical(t.Context(), 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if strings.Contains(meta, secretUseLaunchValue) {
				t.Errorf("a record entry holds the value: %s", e.Action)
			}
			if strings.HasPrefix(e.Action, prefix) {
				out = append(out, struct {
					e    model.AuditEvent
					meta string
				}{e, meta})
			}
			return nil
		})
	}
	var err error
	if tenant == model.SystemTenantID {
		err = eng.store.AuthView(t.Context(), func(as store.AuthScope) error { return walk(as.Audit()) })
	} else {
		err = eng.store.View(t.Context(), tenant, func(sc store.Scope) error { return walk(sc.Audit()) })
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func auditVerifies(t *testing.T, eng *engine, tenant model.TenantID) {
	t.Helper()
	cmd := newAuditCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"verify", "--tenant", tenant.String(), "--data-dir", eng.dataDir, "--dsn", filepath.Join(eng.dataDir, "secrets.db")})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("audit verify: %v", err)
	}
}

// Community (EDITIONS.md X4: a secret an administrator attaches at launch is Engineer; the
// store and the personal vault are Community): the launch that attaches a stored secret is
// refused with 403 edition_required naming Engineer, as the route gate refuses the
// capability's writes, nothing opens the secret and nothing writes a secret.use entry (X5).
// The entry already stored stays readable and removable, the store's own write and a
// person's reveal of their own vault item keep their entries, no entry holds the value (X1),
// and the record verifies.
func TestCommunityRefusesASecretAttachedAtLaunchAndKeepsTheStoredEntry(t *testing.T) {
	// The package's tests run without the Community route gate (beforeTests,
	// edition_minimum_noenterprise_test.go); this one installs the gate this build ships.
	gate := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = gate })
	thisEdition.routeGate = editionPortsForBuild().routeGate
	h, eng, p, tenant, code, raw := attachSecretAtLaunch(t, "")
	var refusal struct {
		Error struct {
			Code       string `json:"code"`
			Edition    string `json:"edition"`
			Capability string `json:"capability"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &refusal); err != nil || code != http.StatusForbidden ||
		refusal.Error.Code != "edition_required" || refusal.Error.Edition != license.EditionEngineer ||
		refusal.Error.Capability != "session-secrets" {
		t.Fatalf("a launch that attaches a secret in Community = %d %s; want 403 edition_required naming Engineer, capability session-secrets", code, raw)
	}
	for _, rec := range []model.TenantID{tenant, model.SystemTenantID} {
		if got := recordEntries(t, eng, rec, "secret.use"); len(got) != 0 {
			t.Errorf("Community wrote %d secret.use entries in %s", len(got), rec)
		}
	}
	view, _, err := eng.secretStore.Get(t.Context(), tenant, "env/record-test")
	if err != nil {
		t.Fatalf("the stored entry is not readable after the refusal: %v", err)
	}
	if !view.LastUsedAt.IsZero() {
		t.Errorf("the refused launch opened the secret: last use %+v", view)
	}
	if len(recordEntries(t, eng, model.SystemTenantID, "secret.put")) == 0 {
		t.Error("the store's own write left the record")
	}
	var listed struct {
		Secrets []struct {
			Name string `json:"name"`
		} `json:"secrets"`
	}
	names := func() []string {
		t.Helper()
		if code := h.reqInto(http.MethodGet, "/v1/console/secrets?scope=tenant", h.adminToken, h.tenantA, nil, &listed); code != http.StatusOK {
			t.Fatalf("the organization's secrets: %d", code)
		}
		out := make([]string, 0, len(listed.Secrets))
		for _, s := range listed.Secrets {
			out = append(out, s.Name)
		}
		return out
	}
	if got := names(); !slices.Contains(got, "env/record-test") {
		t.Fatalf("the stored entry is not listed in Community: %v", got)
	}
	if code, raw := h.req(http.MethodDelete, "/v1/console/secrets?scope=tenant", h.adminToken, h.tenantA, map[string]any{"name": "env/record-test"}); code != http.StatusNoContent {
		t.Fatalf("removing the stored entry in Community = %d %s, want 204", code, raw)
	}
	if got := names(); slices.Contains(got, "env/record-test") {
		t.Fatalf("the removed entry is still listed: %v", got)
	}
	vaultName, ok := auth.PersonalVaultName(p, "record-test")
	if !ok {
		t.Fatal("the administrator owns no vault")
	}
	if _, err := eng.secretStore.Put(t.Context(), p, tenant, vaultName, "own-vault-fixture-value", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.secretStore.Reveal(t.Context(), p, tenant, vaultName); err != nil {
		t.Fatal(err)
	}
	if len(recordEntries(t, eng, model.SystemTenantID, "secret.reveal")) != 1 {
		t.Error("a reveal of one's own vault item is not in the record")
	}
	auditVerifies(t, eng, tenant)
}

// Olivares AI Engineer and Business (EDITIONS.md X5, journey 8 step 5):
// the same launch writes one secret.use entry in the organization's record naming the
// launching person, the session and the secret, never the value; the last use names the
// person and the session; the record verifies. The department is the Business build's to
// pass (core/auth TestAUseNamesItsDepartmentWhereOneIsGiven).
func TestSessionSecretUseIsRecordedInEngineerAndBusiness(t *testing.T) {
	for _, edition := range []string{license.EditionEngineer, license.EditionBusiness} {
		t.Run(edition, func(t *testing.T) {
			_, eng, p, tenant, runRef := launchWithAttachedSecret(t, edition)
			uses := recordEntries(t, eng, tenant, "secret.use")
			if len(uses) != 1 {
				t.Fatalf("the launch wrote %d secret.use entries, want one", len(uses))
			}
			if uses[0].e.Action != "secret.use" || uses[0].e.Actor != p.Actor() ||
				!strings.Contains(uses[0].meta, runRef) || !strings.Contains(uses[0].meta, "env/record-test") {
				t.Errorf("entry %s by %s does not name the launching person, the session and the secret", uses[0].meta, uses[0].e.Actor)
			}
			view, _, err := eng.secretStore.Get(t.Context(), tenant, "env/record-test")
			if err != nil {
				t.Fatal(err)
			}
			if view.LastUsedByPerson != p.UserID || view.LastUsedInSession != runRef {
				t.Errorf("last use = %+v", view)
			}
			auditVerifies(t, eng, tenant)
		})
	}
}
