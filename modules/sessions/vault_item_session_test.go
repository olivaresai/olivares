// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A secret is of one of two kinds: one that people read, kept in a vault, or one that
// their agents use and nobody reads. This file holds the first half as
// a rule of the sessions module: no path that starts or continues a session opens a vault
// item, whoever owns it and whoever asks. The sealed store refuses the same names on its
// own (core/auth, TestSecretStoreResolveRefusesPersonalVaultItems); here the store is a
// double that would hand over any value it holds, so what is tested is that the module
// never asks.

const vaultItemCanary = "vlt_LEAKCANARY_vault_item_0123456789"

// vaultItemsOpened is every vault item the watched store (a sealed store that opens
// whatever it holds, with a record of each name it was asked for) was asked to open.
func vaultItemsOpened(v *watchedVault) []string {
	var items []string
	for _, name := range v.openedNames() {
		if strings.HasPrefix(strings.TrimSpace(name), auth.PersonalVaultPrefix) {
			items = append(items, name)
		}
	}
	return items
}

// vaultItem is one vault item a launch could name, with who it belongs to in words.
type vaultItem struct{ whose, name string }

// seedVaultItems stores the three kinds of vault item a launcher could name, each holding
// the canary: one of their own, one of another person's, and one of a shared vault (a
// folder whose URI marks it as a vault). It also stores env/github, a secret that agents
// use, so a walk can start a session the ordinary way first.
func seedVaultItems(t *testing.T, st store.Store, tenant model.TenantID, vault *fakeVault, launcher string) []vaultItem {
	t.Helper()
	var shared model.ID
	if err := st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		folder, err := sc.Resources().Create(context.Background(), model.Resource{
			Name: "accounting", Kind: "folder", URI: auth.SharedVaultURIPrefix + "accounting",
		})
		shared = folder.ID
		return err
	}); err != nil {
		t.Fatalf("seed the shared vault: %v", err)
	}
	items := []vaultItem{
		{"the launcher's own vault item", auth.PersonalVaultPrefix + launcher + "/bank"},
		{"another person's vault item", auth.PersonalVaultPrefix + model.NewID().String() + "/bank"},
		{"an item of a shared vault", auth.PersonalVaultPrefix + shared.String() + "/payroll"},
	}
	vault.mu.Lock()
	defer vault.mu.Unlock()
	for _, item := range items {
		vault.values[tenant.String()+"|"+item.name] = vaultItemCanary
	}
	vault.values[tenant.String()+"|env/github"] = secretCanary
	return items
}

// vaultItemRef binds a vault item to a variable, as a launch would bind a session secret.
func vaultItemRef(name string) []SecretEnvRef {
	return []SecretEnvRef{{Env: "BANK_PASSWORD", Secret: name}}
}

// notASessionSecret is the one sentence a path answers a vault item with: it names what
// was asked for and the names a session may be given.
const notASessionSecret = "is not a session secret (names begin with env/)"

// checkVaultItemRefusal fails unless err is the 400 that says the name is not a session
// secret, without the item's value.
func checkVaultItemRefusal(t *testing.T, path string, item vaultItem, err error) {
	t.Helper()
	if statusOf(err) != http.StatusBadRequest || !strings.Contains(err.Error(), notASessionSecret) {
		t.Errorf("%s naming %s (%s) = %v, want 400 saying it %s", path, item.whose, item.name, err, notASessionSecret)
	}
	if err != nil && strings.Contains(err.Error(), vaultItemCanary) {
		t.Errorf("%s naming %s: the refusal carries the value", path, item.whose)
	}
}

// vaultItemModule is a sessions module over the watching store, with the launch file
// directory a profile's package registries need.
func vaultItemModule(t *testing.T) (m *Module, st store.Store, tenant model.TenantID, fr *fakeRunner, watch *watchedVault, options []Option) {
	t.Helper()
	watch = &watchedVault{fakeVault: newFakeVault()}
	fr = &fakeRunner{}
	options = []Option{
		WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()),
		WithProviderSecretVault(watch), WithClaudeHookPEP(t.TempDir(), "/bin/true"),
	}
	m, st, tenant, _ = newRuntimeHarness(t, options...)
	stopModuleAtCleanup(t, m)
	return m, st, tenant, fr, watch, options
}

// storeSecretEnv writes the names a run row keeps, the way a row written outside the API
// or by an older engine would hold them.
func storeSecretEnv(t *testing.T, m *Module, tenant model.TenantID, runRef string, refs []SecretEnvRef) {
	t.Helper()
	if err := mutateRunForWorkTest(m, tenant, runRef, func(rec model.Record) {
		rec[colRunSecretEnv] = encodeSecretEnv(refs)
	}); err != nil {
		t.Fatalf("store the names of run %s: %v", runRef, err)
	}
}

// TestVaultItemNeverReachesASession walks every path that starts or continues a session
// and can name a secret, with each kind of vault item, and asserts the refusal, that no
// child was started and that the store was never asked to open the item.
func TestVaultItemNeverReachesASession(t *testing.T) {
	launcher := auth.PersonRefFromActor(actorU).User

	// What a request names: a new session, a template, a managed credential and a profile's
	// registry token.
	t.Run("named by a request", func(t *testing.T) {
		ctx := context.Background()
		m, st, tenant, fr, watch, _ := vaultItemModule(t)
		items := seedVaultItems(t, st, tenant, watch.fakeVault, launcher)
		// The same request with a secret that agents use starts a session, so the refusals
		// below are the name's.
		if _, err := createProfiledTestRun(t, m, ctx, tenant, secretEnvParams(githubSecretEnv, true)); err != nil {
			t.Fatalf("a session with a secret that agents use: %v", err)
		}
		started := launchCount(fr)
		profile := ensureRuntimeTestProfileRef(t, m, tenant)
		for _, item := range items {
			_, err := createProfiledTestRun(t, m, ctx, tenant, secretEnvParams(vaultItemRef(item.name), true))
			checkVaultItemRefusal(t, "a new session", item, err)

			// A template is the licensed build's: a build without templates refuses
			// any launch under one before it reads a secret.
			if templatesHeld {
				fromTemplate := secretEnvParams(nil, true)
				fromTemplate.TemplateID = seedTemplate(t, m, tenant, "names "+item.whose, tplBody{Settings: &tplSettings{SecretEnv: vaultItemRef(item.name)}})
				_, err = createProfiledTestRun(t, m, ctx, tenant, fromTemplate)
				checkVaultItemRefusal(t, "a session from a template", item, err)
			}

			// A managed credential is named by its own short name, never by a path.
			credential := secretEnvParams(nil, true)
			credential.Credentials = []string{item.name}
			if _, err := createProfiledTestRun(t, m, ctx, tenant, credential); statusOf(err) != http.StatusBadRequest || strings.Contains(err.Error(), vaultItemCanary) {
				t.Errorf("a managed credential naming %s = %v, want 400 without the value", item.whose, err)
			}

			registries := []SessionRegistry{{Kind: "npm", URL: acmeRegistry.URL, Scope: acmeRegistry.Scope, Secret: item.name}}
			_, err = m.PatchProfile(ctx, tenant, profile, ProfilePatch{SessionRegistries: &registries, MayUseSecretEnv: true})
			checkVaultItemRefusal(t, "a profile's registry token", item, err)
		}
		if got := launchCount(fr); got != started {
			t.Errorf("the refused requests started %d sessions, want none", got-started)
		}
		if opened := vaultItemsOpened(watch); len(opened) != 0 {
			t.Errorf("the refused requests opened %v, want no vault item opened", opened)
		}
	})

	// A fork («edit from here»): a new worktree at a turn of the launcher's own session. The
	// same fork with no secret starts a child, so the name is the only thing that refuses it.
	t.Run("named by a fork", func(t *testing.T) {
		checkpointEveryTurn(t) // the fork starts at the first turn's checkpoint
		repo := gitRepoFixture(t)
		fr := &fakeRunner{initSID: "vault-item-fork-source"}
		watch := &watchedVault{fakeVault: newFakeVault()}
		m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()),
			WithCheckpointRoot(t.TempDir()), WithProviderSecretVault(watch))
		if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
			t.Fatal(err)
		}
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "vault-item-fork")
		person, err := auth.NewAuthenticator(h.st, nil).Authenticate(t.Context(), admin)
		if err != nil {
			t.Fatal(err)
		}
		items := seedVaultItems(t, h.st, tenant, watch.fakeVault, person.UserID.String())
		wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "repo"}, tenantHdr(tenant))
		ws, _ := wr.body["workspace_ref"].(string)
		if wr.code != http.StatusCreated || ws == "" {
			t.Fatalf("workspace = %d %s", wr.code, wr.raw)
		}
		profile := ensureRuntimeTestProfileRef(t, m, tenant)
		create := func(extra map[string]any) resp {
			t.Helper()
			body := map[string]any{"provider_profile_ref": profile, "transport": "stream-json", "permission_mode": "default",
				"isolation": "native", "workspace_ref": ws, "worktree": true}
			for k, v := range extra {
				body[k] = v
			}
			return h.doJSON("POST", "/v1/m/sessions/runs", admin, body, tenantHdr(tenant))
		}
		// The source session, with one turn that changed a file: the turn a fork starts at.
		src := create(map[string]any{"name": "source"})
		ref, _ := src.body["run_ref"].(string)
		folder, _ := src.body["workspace_path"].(string)
		if src.code != http.StatusCreated || ref == "" || folder == "" {
			t.Fatalf("the source session = %d %s", src.code, src.raw)
		}
		proc, base := fr.lastProc(), "/v1/m/sessions/runs/"+ref
		if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("the first message = %d %s", r.code, r.raw)
		}
		waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == 1 })
		if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("made by the first message\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
		waitFor(t, "the turn ended", func() bool {
			q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
			return q.code == http.StatusOK && q.body["hold"] == nil
		})
		at := map[string]any{"run": ref, "turn": 1}

		started := launchCount(fr)
		fr.initSID = "vault-item-fork"
		if plain := create(map[string]any{"name": "fork", "from_checkpoint": at}); plain.code != http.StatusCreated || launchCount(fr) != started+1 {
			t.Fatalf("the fork with no secret = %d %s, want a session started in a new worktree", plain.code, plain.raw)
		}
		started++
		for i, item := range items {
			forked := create(map[string]any{"name": fmt.Sprintf("fork %d", i), "from_checkpoint": at, "secret_env": vaultItemRef(item.name)})
			if forked.code != http.StatusBadRequest || !strings.Contains(forked.raw, notASessionSecret) || strings.Contains(forked.raw, vaultItemCanary) {
				t.Errorf("a fork naming %s (%s) = %d %s, want 400 saying it %s", item.whose, item.name, forked.code, forked.raw, notASessionSecret)
			}
		}
		if got := launchCount(fr); got != started {
			t.Errorf("the refused forks started %d sessions, want none", got-started)
		}
		if opened := vaultItemsOpened(watch); len(opened) != 0 {
			t.Errorf("the refused forks opened %v, want no vault item opened", opened)
		}
	})

	// What a stopped session's row names when a person resumes it.
	t.Run("named by a stopped session's row", func(t *testing.T) {
		ctx := context.Background()
		m, st, tenant, fr, watch, _ := vaultItemModule(t)
		for _, item := range seedVaultItems(t, st, tenant, watch.fakeVault, launcher) {
			run, err := createProfiledTestRun(t, m, ctx, tenant, secretEnvParams(githubSecretEnv, true))
			if err != nil {
				t.Fatalf("a session with a secret that agents use: %v", err)
			}
			if _, err := m.stopRun(ctx, tenant, run.RunRef, actorU, actorKindU); err != nil {
				t.Fatal(err)
			}
			storeSecretEnv(t, m, tenant, run.RunRef, vaultItemRef(item.name))
			started := launchCount(fr)
			_, err = m.resumeRunAs(ctx, tenant, run.RunRef, actorU, actorKindU, "", true)
			checkVaultItemRefusal(t, "a resume", item, err)
			if got := launchCount(fr); got != started {
				t.Errorf("a refused resume naming %s started a session", item.whose)
			}
		}
		if opened := vaultItemsOpened(watch); len(opened) != 0 {
			t.Errorf("the refused resumes opened %v, want no vault item opened", opened)
		}
	})

	// What a provider profile's row names as a registry's token when a session starts
	// under it.
	t.Run("named by a profile's stored registry", func(t *testing.T) {
		ctx := context.Background()
		m, st, tenant, fr, watch, _ := vaultItemModule(t)
		items := seedVaultItems(t, st, tenant, watch.fakeVault, launcher)
		watch.fakeVault.mu.Lock()
		watch.values[tenant.String()+"|"+acmeRegistry.Secret] = registryCanary
		watch.fakeVault.mu.Unlock()
		profile := declareRegistries(t, m, tenant, []SessionRegistry{acmeRegistry}, nil)
		// A session started while the registry named a session secret, then stopped: its
		// resume reads the profile's row again.
		earlier, err := createProfiledTestRun(t, m, ctx, tenant, secretEnvParams(nil, false))
		if err != nil {
			t.Fatalf("a session under a profile with a registry: %v", err)
		}
		if _, err := m.stopRun(ctx, tenant, earlier.RunRef, actorU, actorKindU); err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			stored, _ := json.Marshal([]SessionRegistry{{Kind: "npm", URL: acmeRegistry.URL, Scope: acmeRegistry.Scope, Secret: item.name}})
			if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
				rec, err := findProfileRec(ctx, sc, profile)
				if err != nil {
					return err
				}
				repo, err := sc.Ext(providerProfileKind)
				if err != nil {
					return err
				}
				rec[colPPSessionRegistries] = string(stored)
				_, err = repo.Update(ctx, rec)
				return err
			}); err != nil {
				t.Fatalf("store the registry of profile %s: %v", profile, err)
			}
			started := launchCount(fr)
			_, err := createProfiledTestRun(t, m, ctx, tenant, secretEnvParams(nil, false))
			if code := statusOf(err); code < 400 || code >= 500 || strings.Contains(err.Error(), vaultItemCanary) {
				t.Errorf("a session under a profile whose registry names %s (%s) = %v, want a refusal without the value", item.whose, item.name, err)
			}
			_, err = m.resumeRunAs(ctx, tenant, earlier.RunRef, actorU, actorKindU, "", true)
			if code := statusOf(err); code < 400 || code >= 500 || strings.Contains(err.Error(), vaultItemCanary) {
				t.Errorf("a resume under a profile whose registry now names %s = %v, want a refusal without the value", item.whose, err)
			}
			if got := launchCount(fr); got != started {
				t.Errorf("a session under a profile whose registry names %s was started", item.whose)
			}
		}
		if opened := vaultItemsOpened(watch); len(opened) != 0 {
			t.Errorf("sessions under the profile opened %v, want no vault item opened", opened)
		}
	})

	// The turn the engine continues by itself after a restart.
	t.Run("named by a row the engine resumes after a restart", func(t *testing.T) {
		ctx := context.Background()
		m, st, tenant, fr, watch, options := vaultItemModule(t)
		m.QueuedCredentialCapture = sealCredential
		person := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
		items := seedVaultItems(t, st, tenant, watch.fakeVault, person.UserID.String())
		runs := map[string]vaultItem{}
		for i, item := range items {
			sid := fmt.Sprintf("vault-item-conversation-%d", i)
			fr.mu.Lock()
			fr.initSID = sid
			fr.mu.Unlock()
			p := secretEnvParams(githubSecretEnv, true)
			p.queuedCredential = launchCredential(person.UserID)
			run, err := createRestartableTestRun(t, m, ctx, tenant, p)
			if err != nil {
				t.Fatalf("a session with a secret that agents use: %v", err)
			}
			waitFor(t, "conversation id", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID == sid })
			runs[run.RunRef] = item
		}
		if err := m.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		for ref, item := range runs {
			if d, err := m.getRun(ctx, tenant, ref); err != nil || d.State != stateStopped || d.Reason != engineStoppedReason {
				t.Fatalf("run %s after the engine stopped: state %q reason %q (%v)", ref, d.State, d.Reason, err)
			}
			storeSecretEnv(t, m, tenant, ref, vaultItemRef(item.name))
		}
		started := launchCount(fr)

		restarted := restartModule(t, m, st, tenant, options...)
		if err := restarted.Start(ctx); err != nil {
			t.Fatalf("restart = %v", err)
		}
		restarted.rt.approvalWG.Wait() // the engine's own pass is over
		for ref, item := range runs {
			if d, err := restarted.getRun(ctx, tenant, ref); err != nil || d.State != stateStopped {
				t.Errorf("the run whose row names %s: state %q (%v), want it left stopped", item.whose, d.State, err)
			}
			// The same resume, asked directly, says why.
			_, err := restarted.resumeRun(withEngineResume(ctx, person), tenant, ref, person.Actor(), model.ActorUser, "")
			checkVaultItemRefusal(t, "the engine's resume after a restart", item, err)
		}
		if got := launchCount(fr); got != started {
			t.Errorf("the restart started %d sessions, want none", got-started)
		}
		if opened := vaultItemsOpened(watch); len(opened) != 0 {
			t.Errorf("the restart opened %v, want no vault item opened", opened)
		}
	})

	// The REST route, and a launch that waits in the queue for an approval: refused when it
	// is asked, and refused again when the approval arrives for a row that names a vault item.
	t.Run("named over REST and by a queued launch", func(t *testing.T) {
		gate := &controlledLaunchApproval{}
		fr := &fakeRunner{initSID: "queued-vault-item"}
		watch := &watchedVault{fakeVault: newFakeVault()}
		m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()), WithLaunchGate(gate), WithProviderSecretVault(watch))
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "queued-vault-item")
		if r := h.doJSON("POST", "/v1/users", admin, map[string]any{"email": "vault-item@fh.invalid", "password": "synthetic-password1", "tenant": tenant.String(), "role": auth.RoleAdmin}, nil); r.code != http.StatusCreated {
			t.Fatalf("tenant admin = %d %s", r.code, r.raw)
		}
		login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "vault-item@fh.invalid", "password": "synthetic-password1"}, nil)
		token, _ := login.body["token"].(string)
		issuer := auth.NewAuthenticator(h.st, nil)
		person, err := issuer.Authenticate(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		m.QueuedCredentialCapture = issuer.BindQueuedCredential
		m.QueuedLaunchAuthorization = func(ctx context.Context, _ model.TenantID, credential auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
			return issuer.RevalidateQueuedCredential(ctx, credential)
		}
		items := seedVaultItems(t, h.st, tenant, watch.fakeVault, person.UserID.String())
		profile := ensureRuntimeTestProfileRef(t, h.m, tenant)
		launch := func(name string, refs []SecretEnvRef) resp {
			return h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{"provider_profile_ref": profile, "name": name, "secret_env": refs}, tenantHdr(tenant))
		}

		queued := map[string]vaultItem{}
		for i, item := range items {
			asked := launch(fmt.Sprintf("names a vault item %d", i), vaultItemRef(item.name))
			if asked.code != http.StatusBadRequest || !strings.Contains(asked.raw, notASessionSecret) || strings.Contains(asked.raw, vaultItemCanary) {
				t.Errorf("POST /v1/m/sessions/runs naming %s = %d %s, want 400 saying it %s", item.whose, asked.code, asked.raw, notASessionSecret)
			}
			waiting := launch(fmt.Sprintf("waits for an approval %d", i), githubSecretEnv)
			ref, _ := waiting.body["run_ref"].(string)
			if waiting.code != http.StatusAccepted || ref == "" {
				t.Fatalf("a queued launch = %d %s, want 202", waiting.code, waiting.raw)
			}
			storeSecretEnv(t, m, tenant, ref, vaultItemRef(item.name))
			queued[ref] = item
		}
		gate.approved.Store(true)
		for ref, item := range queued {
			var reason string
			waitFor(t, "the refused launch to settle", func() bool {
				r := h.do("GET", "/v1/m/sessions/runs/"+ref, token, tenantHdr(tenant))
				reason, _ = r.body["reason"].(string)
				return r.body["state"] == stateDeclined
			})
			if !strings.Contains(reason, notASessionSecret) || strings.Contains(reason, vaultItemCanary) {
				t.Errorf("the approved launch whose row names %s was declined with %q, want the sentence that it %s", item.whose, reason, notASessionSecret)
			}
		}
		if got := launchCount(fr); got != 0 {
			t.Errorf("the queue started %d sessions, want none", got)
		}
		if opened := vaultItemsOpened(watch); len(opened) != 0 {
			t.Errorf("the queue opened %v, want no vault item opened", opened)
		}
	})

	// What a grant on the launcher names (a person's or a department's grant of a secret
	// that agents use): the grants port answers names, and the product's grants hold env/
	// names only (modules/governance). Whatever the port answers, a vault item is refused
	// at a launch and at a resume, in a session the server would add a granted secret for,
	// before a binding is kept or anything is opened.
	t.Run("named by a grant", func(t *testing.T) {
		ctx := context.Background()
		h := newDoorHarness(t, ":memory:")
		items := seedVaultItems(t, h.st, h.tenant, h.vault, h.ivan.UserID.String())
		// A session Ivan started under his grant of env/facturas, then stopped: its resume
		// asks his grants again.
		h.fr.initSID = "vault-item-grant"
		earlier, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
		if err != nil {
			t.Fatalf("a launch under a grant of a secret that agents use: %v", err)
		}
		waitFor(t, "conversation id", func() bool { d, _ := h.m.getRun(ctx, h.tenant, earlier.RunRef); return d.ClaudeSessionID != "" })
		if _, err := h.m.stopRun(ctx, h.tenant, earlier.RunRef, h.ivan.Actor(), h.ivan.ActorKind()); err != nil {
			t.Fatal(err)
		}
		started := launchCount(h.fr)
		for _, item := range items {
			h.grants.set(h.ivan, facturas, GrantedSecret{ID: model.NewID().String(), Secret: item.name, Env: "BANK_PASSWORD", Host: facturas.Host})
			_, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
			checkVaultItemRefusal(t, "a launch of the person it is granted to", item, err)
			_, err = h.m.resumeRunAsCaller(ctx, h.tenant, earlier.RunRef, h.ivan.Actor(), h.ivan.ActorKind(), "", h.asksOf(h.ivan, false))
			checkVaultItemRefusal(t, "a resume by the person it is granted to", item, err)
		}
		if got := launchCount(h.fr); got != started {
			t.Errorf("the refused grants started %d sessions, want none", got-started)
		}
		if opened := vaultItemsOpened(h.watched); len(opened) != 0 {
			t.Errorf("the refused grants opened %v, want no vault item opened", opened)
		}
	})
}

// The function that opens a value for a session asks the rule itself. Any caller, one that
// exists or one written tomorrow, that passes it a name outside the session secrets is
// refused in one sentence, and nothing is opened: not the vault item, not an MCP or managed
// credential, not a provider's key, and not a session secret named beside it either, since
// every name is checked before the first value is opened.
func TestOnlyASessionSecretIsOpenedForASession(t *testing.T) {
	ctx := context.Background()
	use := auth.SecretUse{Kind: auth.SecretUseSession, Session: "run-1"}
	m, st, tenant, _, watch, _ := vaultItemModule(t)
	names := []string{
		"mcp/github", "credential/prod-db", "connection/accounting-db", "git-host/github.com",
		"sessions/provider/" + model.NewID().String(), "env/", "vault/token", " env/github",
	}
	for _, item := range seedVaultItems(t, st, tenant, watch.fakeVault, auth.PersonRefFromActor(actorU).User) {
		names = append(names, item.name)
	}
	watch.fakeVault.mu.Lock()
	for _, name := range names {
		watch.values[tenant.String()+"|"+name] = vaultItemCanary
	}
	watch.fakeVault.mu.Unlock()

	for _, name := range names {
		for what, refs := range map[string][]SecretEnvRef{
			"alone":                   {{Env: "VALUE", Secret: name}},
			"after a session secret":  {{Env: "GITHUB_TOKEN", Secret: "env/github"}, {Env: "VALUE", Secret: name}},
			"before a session secret": {{Env: "VALUE", Secret: name}, {Env: "GITHUB_TOKEN", Secret: "env/github"}},
		} {
			values, err := m.resolveSecretEnv(ctx, tenant, refs, use)
			if statusOf(err) != http.StatusBadRequest || !strings.Contains(err.Error(), notASessionSecret) || len(values) != 0 {
				t.Errorf("%q %s = %d value(s), %v, want 400 saying it %s", name, what, len(values), err, notASessionSecret)
			}
			if err != nil && (strings.Contains(err.Error(), vaultItemCanary) || strings.Contains(err.Error(), secretCanary)) {
				t.Errorf("%q %s: the refusal carries a value", name, what)
			}
		}
	}
	if opened := watch.openedNames(); len(opened) != 0 {
		t.Errorf("the refused names opened %v, want nothing opened", opened)
	}
	// A session secret is still opened.
	values, err := m.resolveSecretEnv(ctx, tenant, githubSecretEnv, use)
	if err != nil || len(values) != 1 || values[0].Value != secretCanary {
		t.Fatalf("a session secret = %d value(s), %v, want its value", len(values), err)
	}
}
