// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The record that binds a conversation to its session carries who launched it in two
// columns of its own (launcher_user_id, launcher_claim). This runs their whole life on each
// engine the suite has, PostgreSQL with its application role included: written when the
// conversation is bound, copied from the run before the run's row is removed when a row
// from before did not carry them, and read by the import, which answers the launcher and
// refuses a colleague after the session is gone.
func TestTheConversationRecordCarriesItsLauncherOnEachEngine(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	for _, be := range readinessEngines(t) {
		t.Run(be.name, func(t *testing.T) {
			const conversation = "ana-engine-conversation"
			ctx := context.Background()
			m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{initSID: conversation}), WithCredentialSource(staticCred()))
			m.UseExecutionEnvironmentRef(testEnvRef)
			m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
			acctHomeRoot(t, m)
			f := newReadinessFixture(t, be, m)
			hdr := tenantHdr(f.tenant)
			account := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts", f.admin, map[string]any{"driver": acctHomeDriver}, hdr)
			if account.code != http.StatusCreated {
				t.Fatalf("account: %d %s", account.code, account.raw)
			}
			profile := account.body["account_ref"].(string)
			prof, err := m.GetProfile(ctx, f.tenant, profile)
			if err != nil {
				t.Fatal(err)
			}
			folder := t.TempDir()
			workspace := registerTestWorkspace(t, m, f.tenant, folder)
			ana := f.h.userToken(f.admin, f.tenant, "ana@engines.test", auth.RoleEditor)
			luis := f.h.userToken(f.admin, f.tenant, "luis@engines.test", auth.RoleEditor)
			m.rt.ProfileAccess = toolForPeople(t, f.h, f.tenant, acctHomeDriver, f.admin, ana, luis).withProfiles(profile)
			anaP, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(ctx, ana)
			if err != nil || anaP.UserID.IsZero() {
				t.Fatalf("Ana = account %q, %v", anaP.UserID, err)
			}
			launch := func(token, importID string) resp {
				t.Helper()
				body := map[string]any{"provider_profile_ref": profile, "workspace_ref": workspace, "transport": "stream-json", "isolation": "native"}
				if importID != "" {
					body["import_conversation_id"] = importID
				}
				return f.h.doJSON("POST", "/v1/m/sessions/runs", token, body, hdr)
			}
			launcherOnRecord := func() (ScopedAlias, bool) {
				t.Helper()
				alias, found, err := m.LookupScopedAlias(ctx, f.tenant, profile, providerDriverClaude, conversation)
				if err != nil {
					t.Fatal(err)
				}
				return alias, found
			}

			started := launch(ana, "")
			ref, _ := started.body["run_ref"].(string)
			if started.code != http.StatusCreated || ref == "" {
				t.Fatalf("Ana's launch = %d %s", started.code, started.raw)
			}
			waitFor(t, "the conversation is bound to Ana's session", func() bool {
				_, found := launcherOnRecord()
				return found
			})
			// Written with the record.
			if alias, _ := launcherOnRecord(); alias.LauncherUserID != anaP.UserID.String() || alias.RunRef != ref {
				t.Fatalf("the record = launcher %q, claim %q, run %q; want Ana's account %s and her run", alias.LauncherUserID, alias.LauncherClaim, alias.RunRef, anaP.UserID)
			}
			writeFile(t, filepath.Join(prof.ConfigHome, "projects", "-project", conversation+".jsonl"),
				`{"type":"user","sessionId":"`+conversation+`","cwd":"`+folder+`","message":{"role":"user","content":"The codename is BLUE-HERON."}}`+"\n")

			// A record from before it carried its launcher: both columns unset, as stored then.
			if err := m.Data.Mutate(ctx, f.tenant, func(sc store.Scope) error {
				rec, ok, err := findScopedAlias(ctx, sc, profile, providerDriverClaude, conversation)
				if err != nil || !ok {
					return err
				}
				repo, err := sc.Ext(providerAliasKind)
				if err != nil {
					return err
				}
				rec[colPALauncherUserID], rec[colPALauncherClaim] = nil, nil
				_, err = repo.Update(ctx, rec)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if alias, found := launcherOnRecord(); !found || alias.LauncherUserID != "" || alias.LauncherClaim != "" {
				t.Fatalf("fixture: the record still names launcher %q, claim %q", alias.LauncherUserID, alias.LauncherClaim)
			}

			// Ana stops, releases and removes her session: the record takes her account first.
			for _, step := range []string{"/stop", "/cleanup"} {
				if got := f.h.doJSON("POST", "/v1/m/sessions/runs/"+ref+step, ana, nil, hdr); got.code != http.StatusOK {
					t.Fatalf("Ana's %s = %d %s", step, got.code, got.raw)
				}
			}
			if got := f.h.do("DELETE", "/v1/m/sessions/runs/"+ref, ana, hdr); got.code != http.StatusOK {
				t.Fatalf("Ana removes her session = %d %s", got.code, got.raw)
			}
			if alias, found := launcherOnRecord(); !found || alias.LauncherUserID != anaP.UserID.String() {
				t.Fatalf("after the removal the record = launcher %q, claim %q; want Ana's account %s", alias.LauncherUserID, alias.LauncherClaim, anaP.UserID)
			}

			// The import reads it: a colleague gets the not-found of a conversation that is not
			// there, and Ana still imports her own.
			missing := launch(luis, "no-such-conversation")
			problem, _ := missing.body["error"].(map[string]any)
			if missing.code != http.StatusNotFound || problem["code"] != "conversation_not_found" {
				t.Errorf("import of a conversation that is not in the account = %d %s, want 404 conversation_not_found", missing.code, missing.raw)
			}
			if got := launch(luis, conversation); got.code != missing.code || got.raw != missing.raw {
				t.Errorf("Luis imports Ana's conversation = %d %s, want %d %s", got.code, got.raw, missing.code, missing.raw)
			}
			imported := launch(ana, conversation)
			newRef, _ := imported.body["run_ref"].(string)
			if imported.code != http.StatusCreated || newRef == "" {
				t.Fatalf("Ana imports her own conversation = %d %s, want 201", imported.code, imported.raw)
			}
			t.Cleanup(func() { _, _ = m.stopRun(context.Background(), f.tenant, newRef, "user:cleanup", model.ActorUser) })
		})
	}
}
