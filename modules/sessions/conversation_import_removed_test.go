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
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person's work is kept: the conversation of a session they removed is still theirs to
// import, and still nobody else's. What says whose it is must therefore outlive the session's
// row: the record that binds the conversation to its session (the account-scoped alias)
// carries who launched it. A conversation in a shared account that nothing says the owner of
// (a record written before it carried one whose session is gone, or no record at all) is
// imported by nobody.

// sharedAccountFixture is the organization's shared Claude Code account (on an organization
// key, nobody's own; a subscription seat is one person's) with a registered folder and three
// people: the administrator, Ana and Luis, both Editors. Each person's session on it runs in
// their own home for it, built by the server.
type sharedAccountFixture struct {
	m                *Module
	h                *harness
	tenant           model.TenantID
	hdr              map[string]string
	admin, ana, luis string
	profile          string
	account          ProviderProfile
	folder           string
	workspace        string
}

func newSharedAccountFixture(t *testing.T, org, conversation string) *sharedAccountFixture {
	t.Helper()
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{initSID: conversation}), WithCredentialSource(staticCred()),
		WithProviderSecretVault(newFakeVault()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	acctHomeRoot(t, m)
	h := newHarness(t, m)
	f := &sharedAccountFixture{m: m, h: h, admin: h.adminLogin()}
	f.tenant = h.createOrg(f.admin, org)
	f.hdr = tenantHdr(f.tenant)
	orgKey := h.doJSON("POST", "/v1/m/sessions/providers", f.admin, map[string]any{
		"kind": "anthropic", "display_name": "Shared Anthropic", "api_key": "sk-ant-import-0123456789", "organization": true,
	}, f.hdr)
	if orgKey.code != http.StatusCreated {
		t.Fatalf("organization key: %d %s", orgKey.code, orgKey.raw)
	}
	keyRef := orgKey.body["provider_ref"].(string)
	if shared := h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, f.admin, map[string]any{"shared": true}, f.hdr); shared.code != http.StatusOK {
		t.Fatalf("share the organization key: %d %s", shared.code, shared.raw)
	}
	account := h.doJSON("POST", "/v1/m/sessions/provider-accounts", f.admin, map[string]any{
		"driver": "claude", "provider_record_ref": keyRef, "shared": true,
	}, f.hdr)
	if account.code != http.StatusCreated {
		t.Fatalf("account: %d %s", account.code, account.raw)
	}
	f.profile = account.body["account_ref"].(string)
	prof, err := m.GetProfile(context.Background(), f.tenant, f.profile)
	if err != nil || prof.OwnerRef != "" {
		t.Fatalf("account = owner %q, %v; the fixture needs a shared account nobody owns", prof.OwnerRef, err)
	}
	f.account = prof
	f.folder = t.TempDir()
	f.workspace = registerTestWorkspace(t, m, f.tenant, f.folder)
	f.ana = h.userToken(f.admin, f.tenant, "ana@"+org+".test", auth.RoleEditor)
	f.luis = h.userToken(f.admin, f.tenant, "luis@"+org+".test", auth.RoleEditor)
	// Whatever a test starts is stopped at its end.
	t.Cleanup(func() {
		ctx := context.Background()
		var refs []string
		_ = m.Data.View(ctx, f.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			recs, _, err := repo.List(ctx, model.Query{Limit: 100})
			for _, rec := range recs {
				refs = append(refs, rec.String(colRunRef))
			}
			return err
		})
		for _, ref := range refs {
			_, _ = m.stopRun(ctx, f.tenant, ref, "user:cleanup", model.ActorUser)
		}
	})
	return f
}

func (f *sharedAccountFixture) launch(token, importID string) resp {
	body := map[string]any{"provider_profile_ref": f.profile, "workspace_ref": f.workspace, "transport": "stream-json", "isolation": "native"}
	if importID != "" {
		body["import_conversation_id"] = importID
	}
	return f.h.doJSON("POST", "/v1/m/sessions/runs", token, body, f.hdr)
}

func (f *sharedAccountFixture) candidates(token string) resp {
	return f.h.do("GET", "/v1/m/sessions/conversation-candidates", token, f.hdr)
}

// homeOf is the configuration home of token's person on the shared account: the one their
// sessions on it run in, as a launch makes it.
func (f *sharedAccountFixture) homeOf(t *testing.T, token string) string {
	t.Helper()
	principal, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(context.Background(), token)
	if err != nil {
		t.Fatalf("who the token is: %v", err)
	}
	config, _, err := f.m.ownerHomes(f.tenant, f.account, homeOwner{user: principal.UserID.String()}, true)
	if err != nil {
		t.Fatalf("their own home on the shared account: %v", err)
	}
	return config
}

// transcript stores a conversation in the own home on the account of each person tokens name,
// as the tool leaves it. Stored where every one of them may import from, only its record says
// whose it is.
func (f *sharedAccountFixture) transcript(t *testing.T, conversation, firstMessage string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		writeFile(t, filepath.Join(f.homeOf(t, token), "projects", "-project", conversation+".jsonl"),
			`{"type":"user","sessionId":"`+conversation+`","cwd":"`+f.folder+`","message":{"role":"user","content":"`+firstMessage+`"}}`+"\n")
	}
}

// absent is what importing a conversation that is not in the account answers.
func (f *sharedAccountFixture) absent(t *testing.T) resp {
	t.Helper()
	got := f.launch(f.luis, "no-such-conversation")
	if got.code == http.StatusCreated || got.code == http.StatusAccepted {
		t.Fatalf("import of a conversation that does not exist = %d %s", got.code, got.raw)
	}
	return got
}

// refused asserts that the conversation is not offered to token's person and that importing
// it answers as one that is not there.
func (f *sharedAccountFixture) refused(t *testing.T, who, token, conversation string, absent resp) {
	t.Helper()
	if got := f.candidates(token); got.code != http.StatusOK || strings.Contains(got.raw, conversation) {
		t.Errorf("%s: import list = %d %s, want %s left out", who, got.code, got.raw, conversation)
	}
	if got := f.launch(token, conversation); got.code != absent.code || got.raw != absent.raw {
		t.Errorf("%s: import of %s = %d %s, want the answer of one that is not there: %d %s", who, conversation, got.code, got.raw, absent.code, absent.raw)
		if stray, _ := got.body["run_ref"].(string); stray != "" {
			// Leave the fixture as the rule would: stop and remove the session it started.
			for _, step := range []string{"/stop", "/cleanup"} {
				f.h.doJSON("POST", "/v1/m/sessions/runs/"+stray+step, token, nil, f.hdr)
			}
			f.h.do("DELETE", "/v1/m/sessions/runs/"+stray, token, f.hdr)
		}
	}
}

// refusedAsUnowned asserts that a conversation nothing says the owner of is not offered to
// token's person, and that importing it is refused with the reason and the next step: the
// person asking may be its owner, and needs to know what is missing and how to get it.
func (f *sharedAccountFixture) refusedAsUnowned(t *testing.T, who, token, conversation string) {
	t.Helper()
	if got := f.candidates(token); got.code != http.StatusOK || strings.Contains(got.raw, conversation) {
		t.Errorf("%s: import list = %d %s, want %s left out", who, got.code, got.raw, conversation)
	}
	runs := countRows(t, f.m, f.tenant, runKind)
	got := f.launch(token, conversation)
	problem, _ := got.body["error"].(map[string]any)
	remedy, _ := problem["remedy"].(string)
	if got.code != http.StatusForbidden || problem["code"] != "conversation_owner_unknown" ||
		!strings.Contains(remedy, "administrator") || !strings.Contains(remedy, "own account") {
		t.Errorf("%s: import of %s = %d %s, want 403 conversation_owner_unknown with the next step", who, conversation, got.code, got.raw)
	}
	if stray, _ := got.body["run_ref"].(string); stray != "" {
		for _, step := range []string{"/stop", "/cleanup"} {
			f.h.doJSON("POST", "/v1/m/sessions/runs/"+stray+step, token, nil, f.hdr)
		}
		f.h.do("DELETE", "/v1/m/sessions/runs/"+stray, token, f.hdr)
	} else if n := countRows(t, f.m, f.tenant, runKind); n != runs {
		t.Errorf("%s: %d sessions after the refused import, want %d", who, n, runs)
	}
}

// removedSessionOf is Ana's session on the shared account, with its conversation stored,
// stopped, released and removed.
func (f *sharedAccountFixture) removedSessionOf(t *testing.T, conversation, firstMessage string) {
	t.Helper()
	started := f.launch(f.ana, "")
	ref, _ := started.body["run_ref"].(string)
	if started.code != http.StatusCreated || ref == "" {
		t.Fatalf("Ana's launch = %d %s", started.code, started.raw)
	}
	waitFor(t, "session id capture", func() bool {
		d, _ := f.m.getRun(context.Background(), f.tenant, ref)
		return d.ClaudeSessionID == conversation
	})
	f.transcript(t, conversation, firstMessage, f.ana)
	for _, step := range []string{"/stop", "/cleanup"} {
		if got := f.h.doJSON("POST", "/v1/m/sessions/runs/"+ref+step, f.ana, nil, f.hdr); got.code != http.StatusOK {
			t.Fatalf("Ana's %s = %d %s", step, got.code, got.raw)
		}
	}
	if got := f.h.do("DELETE", "/v1/m/sessions/runs/"+ref, f.ana, f.hdr); got.code != http.StatusOK {
		t.Fatalf("Ana removes her session = %d %s", got.code, got.raw)
	}
	if got := f.h.do("GET", "/v1/m/sessions/runs/"+ref, f.ana, f.hdr); got.code != http.StatusNotFound {
		t.Fatalf("the removed session = %d %s, want 404", got.code, got.raw)
	}
}

func TestTheLauncherImportsTheirConversationAfterTheSessionIsRemoved(t *testing.T) {
	const conversation = "ana-removed-conversation"
	f := newSharedAccountFixture(t, "import-kept", conversation)
	f.removedSessionOf(t, conversation, "The codename is BLUE-HERON.")
	if got := f.candidates(f.ana); got.code != http.StatusOK || !strings.Contains(got.raw, conversation) {
		t.Fatalf("Ana's import list after removing her session = %d %s, want her conversation", got.code, got.raw)
	}
	imported := f.launch(f.ana, conversation)
	ref, _ := imported.body["run_ref"].(string)
	if imported.code != http.StatusCreated || ref == "" {
		t.Fatalf("Ana imports the conversation of her removed session = %d %s, want 201", imported.code, imported.raw)
	}
	if got := f.h.do("GET", "/v1/m/sessions/runs/"+ref+"/messages?text=1", f.ana, f.hdr); got.code != http.StatusOK || !strings.Contains(got.raw, "BLUE-HERON") {
		t.Errorf("Ana's imported session = %d %s, want her conversation", got.code, got.raw)
	}
}

func TestColleagueCannotImportTheConversationOfARemovedSession(t *testing.T) {
	const conversation = "ana-removed-conversation"
	f := newSharedAccountFixture(t, "import-removed", conversation)
	f.removedSessionOf(t, conversation, "The codename is BLUE-HERON.")
	absent := f.absent(t)
	f.refused(t, "a colleague", f.luis, conversation, absent)
	f.refused(t, "a Community administrator", f.admin, conversation, absent)
	f.m.rt.SteerOthers = steerOthersLicensed
	f.refused(t, "an administrator under oversight", f.admin, conversation, absent)
	f.m.rt.SteerOthers = nil
	// It is still Ana's.
	if got := f.launch(f.ana, conversation); got.code != http.StatusCreated {
		t.Errorf("Ana imports the conversation of her removed session = %d %s, want 201", got.code, got.raw)
	}
}

// A record written before records carried their owner, whose session was removed since,
// says of nobody that the conversation is theirs: it is refused closed, for everyone.
func TestAConversationWhoseRecordNamesNoOwnerIsImportedByNobody(t *testing.T) {
	const conversation = "old-record-conversation"
	f := newSharedAccountFixture(t, "import-old-record", conversation)
	f.transcript(t, conversation, "An older conversation of someone's.", f.ana, f.luis, f.admin)
	ctx := context.Background()
	if err := f.m.Data.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerAliasKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colPAProfileID: f.profile, colPAProvider: providerDriverClaude, colPAExternalID: conversation,
			colPASID: "osn_" + model.NewID().String(), colPARunRef: model.NewID().String(),
			colPALaunchID: model.NewID().String(), colPAClaimFence: int64(1),
			colPABoundAt: model.NewTimestamp(time.Now()).String(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for who, token := range map[string]string{"Ana": f.ana, "Luis": f.luis, "the administrator": f.admin} {
		f.refusedAsUnowned(t, who, token, conversation)
	}
}

// A conversation no session of this server is recorded with, in a shared account that
// several people use, is somebody's work and nothing says whose: it is imported by nobody.
// On a server of one person it is that person's (TestImportManagedClaudeConversation).
func TestAConversationNoSessionRecordedIsNotImportedFromAnAccountSeveralPeopleShare(t *testing.T) {
	const conversation = "unrecorded-conversation"
	f := newSharedAccountFixture(t, "import-unrecorded", conversation)
	f.transcript(t, conversation, "A conversation nothing recorded.", f.ana, f.luis, f.admin)
	for who, token := range map[string]string{"Ana": f.ana, "Luis": f.luis, "the administrator": f.admin} {
		f.refusedAsUnowned(t, who, token, conversation)
	}
}

// A person's own account holds only their conversations, so one no session is recorded with
// is theirs to import as before, on a server of several people too; it is still not a
// colleague's. On a server of one person the shared account's unrecorded conversation is
// that person's (TestImportManagedClaudeConversation).
func TestAnUnrecordedConversationOnAPersonsOwnAccountIsStillImported(t *testing.T) {
	const conversation = "own-account-conversation"
	f := newSharedAccountFixture(t, "import-own-account", conversation)
	own := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", f.ana, map[string]any{"driver": acctHomeDriver}, f.hdr)
	ref, _ := own.body["account_ref"].(string)
	if own.code != http.StatusCreated || ref == "" {
		t.Fatalf("Ana's own account = %d %s", own.code, own.raw)
	}
	prof, err := f.m.GetProfile(context.Background(), f.tenant, ref)
	if err != nil || prof.OwnerRef == "" {
		t.Fatalf("Ana's own account = owner %q, %v; want hers", prof.OwnerRef, err)
	}
	writeFile(t, filepath.Join(prof.ConfigHome, "projects", "-project", conversation+".jsonl"),
		`{"type":"user","sessionId":"`+conversation+`","cwd":"`+f.folder+`","message":{"role":"user","content":"The codename is BLUE-HERON."}}`+"\n")
	importOn := func(token string) resp {
		return f.h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{"provider_profile_ref": ref, "workspace_ref": f.workspace,
			"transport": "stream-json", "isolation": "native", "import_conversation_id": conversation}, f.hdr)
	}
	// Not Luis's: her account is not his to list from or to launch on.
	if got := f.candidates(f.luis); got.code != http.StatusOK || strings.Contains(got.raw, conversation) {
		t.Errorf("Luis's import list = %d %s, want Ana's own account left out", got.code, got.raw)
	}
	if got := importOn(f.luis); got.code == http.StatusCreated || got.code == http.StatusAccepted {
		t.Errorf("Luis imports from Ana's own account = %d %s, want a refusal", got.code, got.raw)
	}
	if got := f.candidates(f.ana); got.code != http.StatusOK || !strings.Contains(got.raw, conversation) {
		t.Fatalf("Ana's import list = %d %s, want the conversation in her own account", got.code, got.raw)
	}
	if got := importOn(f.ana); got.code != http.StatusCreated {
		t.Fatalf("Ana imports the conversation in her own account = %d %s, want 201", got.code, got.raw)
	}
}

// A conversation that is not in the account, and another person's recorded conversation,
// answer the same not-found: the route's 404 with its code, the same body, after the same
// work, so one cannot be told from the other. A refusal is never a server error.
func TestAMissingAndAnotherPersonsConversationAnswerTheSameNotFound(t *testing.T) {
	const conversation = "ana-kept-conversation"
	f := newSharedAccountFixture(t, "import-not-found", conversation)
	f.removedSessionOf(t, conversation, "The codename is BLUE-HERON.")
	missing := f.launch(f.luis, "no-such-conversation")
	problem, _ := missing.body["error"].(map[string]any)
	if missing.code != http.StatusNotFound || problem["code"] != "conversation_not_found" {
		t.Errorf("import of a conversation that is not in the account = %d %s, want 404 conversation_not_found", missing.code, missing.raw)
	}
	for who, token := range map[string]string{"Luis": f.luis, "the administrator": f.admin} {
		got := f.launch(token, conversation)
		if got.code != missing.code || got.raw != missing.raw {
			t.Errorf("%s imports Ana's conversation = %d %s, want what a conversation that is not there answers: %d %s", who, got.code, got.raw, missing.code, missing.raw)
		}
	}
	// Ana gets the same answer for one that is not there, and still imports her own.
	if got := f.launch(f.ana, "no-such-conversation"); got.code != missing.code || got.raw != missing.raw {
		t.Errorf("Ana imports a conversation that is not in the account = %d %s, want %d %s", got.code, got.raw, missing.code, missing.raw)
	}
	if got := f.launch(f.ana, conversation); got.code != http.StatusCreated {
		t.Errorf("Ana imports her own conversation = %d %s, want 201", got.code, got.raw)
	}
}
