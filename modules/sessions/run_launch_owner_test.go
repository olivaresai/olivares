// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A launch can start from another session's content: the files one of its turns found
// (from_checkpoint) or a conversation stored in a tool account (import_conversation_id).
// Both take that content into a new session the caller launches, as a handoff does, so both
// ask who launched the session it came from (the launcher term of the session owner rule,
// readsRun), and answer anyone else as they answer content that is not there.

// A fork used to accept the account named inside the claim of a session that records no
// launcher. The owner rule reads such a session as nobody's: its reads answer that person
// 404, and so must the fork.
func TestAForkAsksWhoLaunchedTheSessionNotWhoHoldsItsClaim(t *testing.T) {
	repo := gitRepoFixture(t)
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{initSID: "sess-fork-owner"}),
		WithCredentialSource(staticCred()), WithCheckpointRoot(t.TempDir()))
	if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	ctx := context.Background()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "fork-owner")
	hdr := tenantHdr(tenant)
	wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "repo"}, hdr)
	ws, _ := wr.body["workspace_ref"].(string)
	if wr.code != http.StatusCreated || ws == "" {
		t.Fatalf("workspace = %d %s", wr.code, wr.raw)
	}
	luis := h.userToken(admin, tenant, "luis@fork-owner.test", auth.RoleEditor)
	luisP, err := auth.NewAuthenticator(h.st, nil).Authenticate(ctx, luis)
	if err != nil || luisP.UserID.IsZero() {
		t.Fatalf("Luis = account %q, %v", luisP.UserID, err)
	}
	ana := model.NewID().String()
	profile := ensureRuntimeTestProfileRef(t, m, tenant)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", admin, luis).withProfiles(profile)
	launch := func(token string, extra map[string]any) resp {
		t.Helper()
		body := map[string]any{"provider_profile_ref": profile, "transport": "stream-json", "permission_mode": "default",
			"isolation": "native", "workspace_ref": ws}
		for k, v := range extra {
			body[k] = v
		}
		return h.doJSON("POST", "/v1/m/sessions/runs", token, body, hdr)
	}
	fork := func(token, run string) resp {
		t.Helper()
		return launch(token, map[string]any{"worktree": true, "from_checkpoint": map[string]any{"run": run, "turn": 1}})
	}

	// Sessions of this folder, seeded as they are stored: one that records no launcher and
	// whose claim names Luis's account (a session of before the launcher was recorded), and
	// Ana's.
	const claimed, anas = "run-claimed-by-luis", "run-ana"
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		for ref, extra := range map[string]model.Record{
			claimed: {colClaimHolder: "user:" + luisP.UserID.String()},
			anas:    {colClaimHolder: "user:" + ana, colRunLauncherUserID: ana},
		} {
			row := model.Record{colRunRef: ref, colTransport: "stream-json", colPermissionMode: "default",
				colIsolation: "native", colState: stateStopped, colLastEventSeq: int64(0), colWorkspaceRef: ws}
			for k, v := range extra {
				row[k] = v
			}
			if _, err := runs.Create(ctx, row); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// What a session that does not exist answers a fork.
	absent := fork(luis, "no-such-run")
	if absent.code != http.StatusNotFound {
		t.Fatalf("fork from a missing session = %d %s, want 404", absent.code, absent.raw)
	}
	// Luis's own session is his to fork: the answer is about its turns, not about the session.
	own := launch(luis, nil)
	ownRef, _ := own.body["run_ref"].(string)
	if own.code != http.StatusCreated || ownRef == "" {
		t.Fatalf("Luis's launch = %d %s", own.code, own.raw)
	}
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, ownRef, "user:cleanup", model.ActorUser) })
	if got := fork(luis, ownRef); answeredCode(got.body) != "checkpoint_not_found" {
		t.Errorf("Luis forks his own session at a turn it never had = %d %s, want code checkpoint_not_found", got.code, got.raw)
	}

	// The session that records no launcher is nobody's: Luis does not read it, and a fork
	// tells him nothing about it either, whatever its claim names.
	if got := h.do("GET", "/v1/m/sessions/runs/"+claimed, luis, hdr); got.code != http.StatusNotFound {
		t.Fatalf("Luis reads a session that records no launcher = %d %s, want 404", got.code, got.raw)
	}
	for _, ref := range []string{claimed, anas} {
		if got := fork(luis, ref); got.code != http.StatusNotFound || got.raw != absent.raw {
			t.Errorf("Luis forks %s = %d %s, want the missing session's 404 %s", ref, got.code, got.raw, absent.raw)
		}
	}
	// A fork takes the files into a session of the caller's own, so oversight does not
	// open it: an administrator who reads Ana's session still does not fork it.
	m.rt.SteerOthers = steerOthersLicensed
	if got := h.do("GET", "/v1/m/sessions/runs/"+anas, admin, hdr); got.code != http.StatusOK {
		t.Fatalf("an administrator under oversight reads Ana's session = %d %s, want 200", got.code, got.raw)
	}
	if got := fork(admin, anas); got.code != http.StatusNotFound || got.raw != absent.raw {
		t.Errorf("an administrator under oversight forks Ana's session = %d %s, want the missing session's 404 %s", got.code, got.raw, absent.raw)
	}
}

// A shared tool account keeps every conversation its sessions had in one home. A person who
// releases their session leaves its conversation there, and the run no longer holds its id,
// so the import list used to offer it, with its first message, to every colleague who may
// use the account, and an import started a session of theirs that carried all of it. A
// conversation a session of this server had belongs to that session's launcher.
func TestColleagueCannotImportAnotherPersonsConversation(t *testing.T) {
	const conversation, secret = "ana-conversation", "The codename is BLUE-HERON."
	fr := &fakeRunner{initSID: conversation}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()), WithProviderSecretVault(newFakeVault()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	acctHomeRoot(t, m)
	h := newHarness(t, m)
	ctx := context.Background()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "import-owner")
	hdr := tenantHdr(tenant)
	// The organization's shared key-backed account (EDITIONS P5): open to everyone who may run a session, with per-person homes.
	orgKey := h.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind": "anthropic", "display_name": "Shared Anthropic", "api_key": "sk-ant-import-0123456789", "organization": true,
	}, hdr)
	if orgKey.code != http.StatusCreated {
		t.Fatalf("org key: %d %s", orgKey.code, orgKey.raw)
	}
	keyRef := orgKey.body["provider_ref"].(string)
	if sh := h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, admin, map[string]any{"shared": true}, hdr); sh.code != http.StatusOK {
		t.Fatalf("share org key: %d %s", sh.code, sh.raw)
	}
	account := h.doJSON("POST", "/v1/m/sessions/provider-accounts", admin, map[string]any{
		"driver": "claude", "provider_record_ref": keyRef, "shared": true,
	}, hdr)
	if account.code != http.StatusCreated {
		t.Fatalf("account: %d %s", account.code, account.raw)
	}
	profile := account.body["account_ref"].(string)
	prof, err := m.GetProfile(ctx, tenant, profile)
	if err != nil || prof.OwnerRef != "" {
		t.Fatalf("account = owner %q, %v; the fixture needs a shared account nobody owns", prof.OwnerRef, err)
	}
	folder := t.TempDir()
	workspace := registerTestWorkspace(t, m, tenant, folder)
	ana := h.userToken(admin, tenant, "ana@import-owner.test", auth.RoleEditor)
	luis := h.userToken(admin, tenant, "luis@import-owner.test", auth.RoleEditor)
	launch := func(token, importID string) resp {
		t.Helper()
		body := map[string]any{"provider_profile_ref": profile, "workspace_ref": workspace, "transport": "stream-json", "isolation": "native"}
		if importID != "" {
			body["import_conversation_id"] = importID
		}
		return h.doJSON("POST", "/v1/m/sessions/runs", token, body, hdr)
	}
	candidates := func(token string) resp { return h.do("GET", "/v1/m/sessions/conversation-candidates", token, hdr) }

	// Ana works in a session on the shared account, then stops and releases it.
	started := launch(ana, "")
	ref, _ := started.body["run_ref"].(string)
	if started.code != http.StatusCreated || ref == "" {
		t.Fatalf("Ana's launch = %d %s", started.code, started.raw)
	}
	var anaConfigHome string
	for _, kv := range fr.lastSpec().Env {
		if kv.Name == "CLAUDE_CONFIG_DIR" {
			anaConfigHome = kv.Value
		}
	}
	waitFor(t, "session id capture", func() bool {
		d, _ := m.getRun(ctx, tenant, ref)
		return d.ClaudeSessionID == conversation
	})
	writeFile(t, filepath.Join(anaConfigHome, "projects", "-project", conversation+".jsonl"),
		`{"type":"user","sessionId":"`+conversation+`","cwd":"`+folder+`","message":{"role":"user","content":"`+secret+`"}}`+"\n")
	for _, step := range []string{"/stop", "/cleanup"} {
		if got := h.doJSON("POST", "/v1/m/sessions/runs/"+ref+step, ana, nil, hdr); got.code != http.StatusOK {
			t.Fatalf("Ana's %s = %d %s", step, got.code, got.raw)
		}
	}
	if d, err := m.getRun(ctx, tenant, ref); err != nil || d.ClaudeSessionID != "" {
		t.Fatalf("fixture: the released session still holds conversation %q, %v", d.ClaudeSessionID, err)
	}

	// What importing a conversation that is not in the account answers.
	absent := launch(luis, "no-such-conversation")
	if absent.code == http.StatusCreated || absent.code == http.StatusAccepted {
		t.Fatalf("import of a conversation that does not exist = %d %s", absent.code, absent.raw)
	}
	runs := countRows(t, m, tenant, runKind)

	// Luis may use the shared account. Ana's conversation is not offered to him, and
	// importing it by its id answers as a conversation that is not there. The same for the
	// administrator, in Community and under oversight: an import takes the conversation into
	// a session of the caller's own.
	refused := func(who, token string) {
		t.Helper()
		if got := candidates(token); got.code != http.StatusOK || strings.Contains(got.raw, conversation) || strings.Contains(got.raw, "BLUE-HERON") {
			t.Errorf("%s: import list = %d %s, want Ana's conversation left out", who, got.code, got.raw)
		}
		if got := launch(token, conversation); got.code != absent.code || got.raw != absent.raw {
			t.Errorf("%s: import of Ana's conversation = %d %s, want the answer of one that is not there: %d %s", who, got.code, got.raw, absent.code, absent.raw)
			if stray, _ := got.body["run_ref"].(string); stray != "" {
				// Leave the fixture as the rule would: stop and remove the session it started.
				for _, step := range []string{"/stop", "/cleanup"} {
					h.doJSON("POST", "/v1/m/sessions/runs/"+stray+step, token, nil, hdr)
				}
				h.do("DELETE", "/v1/m/sessions/runs/"+stray, token, hdr)
				runs = countRows(t, m, tenant, runKind)
			}
		}
		if n := countRows(t, m, tenant, runKind); n != runs {
			t.Errorf("%s: %d sessions after the refused import, want %d", who, n, runs)
		}
	}
	refused("a colleague", luis)
	refused("a Community administrator", admin)
	m.rt.SteerOthers = steerOthersLicensed
	refused("a colleague under oversight", luis)
	refused("an administrator under oversight", admin)
	m.rt.SteerOthers = nil

	// Ana still finds her conversation and continues it in a new session.
	if got := candidates(ana); got.code != http.StatusOK || !strings.Contains(got.raw, conversation) {
		t.Fatalf("Ana's import list = %d %s, want her conversation", got.code, got.raw)
	}
	imported := launch(ana, conversation)
	if imported.code != http.StatusCreated {
		t.Fatalf("Ana imports her own conversation = %d %s, want 201", imported.code, imported.raw)
	}
	newRef, _ := imported.body["run_ref"].(string)
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, newRef, "user:cleanup", model.ActorUser) })
	if got := h.do("GET", "/v1/m/sessions/runs/"+newRef+"/messages?text=1", ana, hdr); got.code != http.StatusOK || !strings.Contains(got.raw, "BLUE-HERON") {
		t.Errorf("Ana's imported session = %d %s, want her conversation", got.code, got.raw)
	}
	if got := h.do("GET", "/v1/m/sessions/runs/"+newRef+"/messages?text=1", luis, hdr); got.code != http.StatusNotFound {
		t.Errorf("Luis reads Ana's imported session = %d %s, want 404", got.code, got.raw)
	}
}
