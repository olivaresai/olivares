// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// The first run offers the conversations a person already had, from where their tools
// keep them: a managed account, and this server's own tool login where that login runs
// the node's only person's sessions (serverLoginUsable). The import is the one the
// palette's «Import Claude Code» makes, for Claude Code and Codex alike.

// candidateItems decodes the conversation candidates of one list.
func candidateItems(t *testing.T, r resp) []map[string]any {
	t.Helper()
	if r.code != http.StatusOK {
		t.Fatalf("candidates: %d %s", r.code, r.raw)
	}
	raw, _ := r.body["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		out = append(out, item.(map[string]any))
	}
	return out
}

func TestImportFromTheServersOwnClaudeLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	engineHome, err := filepath.EvalSymlinks(os.Getenv("HOME"))
	if err != nil {
		t.Fatal(err)
	}
	userClaude := filepath.Join(engineHome, ".claude")
	fr := &fakeRunner{initSID: "server-conversation"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(t.TempDir())
	m.UseToolLoginsRoot(t.TempDir())
	signedIn := func(context.Context, model.TenantID, string) (bool, bool, error) { return true, true, nil }
	m.ToolLogin = signedIn
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	open := true
	m.ServerLoginOpen = func(context.Context, model.TenantID) bool { return open }
	m.ServerToolLogin = func(_ context.Context, _ model.TenantID, driver string) (string, string) {
		if driver == providerDriverClaude && open {
			return userClaude, ""
		}
		return "", ""
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "server-login-import")
	hdr := tenantHdr(tenant)
	folder := t.TempDir()
	writeFile(t, filepath.Join(userClaude, "projects", "-project", "server-conversation.jsonl"),
		`{"type":"user","sessionId":"server-conversation","cwd":"`+folder+`","message":{"role":"user","content":"Prune the vines\nthen water"}}`+"\n")

	// Listed before any session or profile exists, and listing made none.
	items := candidateItems(t, h.do("GET", "/v1/m/sessions/conversation-candidates", admin, hdr))
	if len(items) != 1 || items[0]["conversation_id"] != "server-conversation" || items[0]["folder"] != folder ||
		items[0]["title"] != "Prune the vines" || items[0]["provider_profile_ref"] != "" {
		t.Fatalf("candidates = %v, want the server login's conversation with no profile named yet", items)
	}
	if profiles, _, err := m.ListProfiles(context.Background(), tenant, "", model.Query{Limit: 10}); err != nil || len(profiles) != 0 {
		t.Fatalf("listing made profiles: %v %v", profiles, err)
	}

	workspace := registerTestWorkspace(t, m, tenant, folder)
	imported := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{
		"import_conversation_id": "server-conversation", "workspace_ref": workspace,
		"transport": "stream-json", "isolation": "native",
	}, hdr)
	if imported.code != http.StatusCreated {
		t.Fatalf("import: %d %s", imported.code, imported.raw)
	}
	spec := fr.lastSpec()
	if i := slices.Index(spec.Args, "--resume"); i < 0 || spec.Args[i+1] != "server-conversation" {
		t.Fatalf("import did not resume: %v", spec.Args)
	}
	ref, _ := imported.body["provider_profile_ref"].(string)
	prof, err := m.GetProfile(context.Background(), tenant, ref)
	if err != nil || prof.ConfigHome != userClaude {
		t.Fatalf("the import runs on %q (%v), want the server's own login %q", prof.ConfigHome, err, userClaude)
	}

	// Imported once: the list no longer offers it.
	if items := candidateItems(t, h.do("GET", "/v1/m/sessions/conversation-candidates", admin, hdr)); len(items) != 0 {
		t.Fatalf("an imported conversation is offered again: %v", items)
	}

	// Where the server login does not run this person's sessions, it is no source.
	open = false
	writeFile(t, filepath.Join(userClaude, "projects", "-project", "other-conversation.jsonl"),
		`{"type":"user","sessionId":"other-conversation","cwd":"`+folder+`","message":{"role":"user","content":"Not yours"}}`+"\n")
	if items := candidateItems(t, h.do("GET", "/v1/m/sessions/conversation-candidates", admin, hdr)); len(items) != 0 {
		t.Fatalf("a closed server login is listed: %v", items)
	}
	err = m.validateConversationImport(context.Background(), tenant, CreateRunParams{
		ProviderProfileRef: ref, ImportConversationID: "other-conversation", WorkspaceRef: workspace,
	})
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusBadRequest {
		t.Fatalf("import from a closed server login = %v, want a refusal", err)
	}
}

func TestImportManagedCodexConversation(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	acctHomeRoot(t, m)
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "codex-import")
	hdr := tenantHdr(tenant)
	account := h.doJSON("POST", "/v1/m/sessions/provider-accounts", admin, map[string]any{"driver": "codex"}, hdr)
	if account.code != http.StatusCreated {
		t.Fatalf("account: %d %s", account.code, account.raw)
	}
	profile := account.body["account_ref"].(string)
	prof, err := m.GetProfile(context.Background(), tenant, profile)
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	const id = "0199aa00-1111-7000-8000-00000000c0de"
	writeFile(t, filepath.Join(prof.ConfigHome, "sessions", "2026", "11", "10", "rollout-2026-11-10T10-00-00-"+id+".jsonl"),
		`{"timestamp":"2026-11-10T10:00:00Z","type":"session_meta","payload":{"id":"`+id+`","cwd":"`+folder+`"}}`+"\n"+
			`{"timestamp":"2026-11-10T10:00:01Z","type":"event_msg","payload":{"type":"user_message","message":"Plant the walnut\nby the wall"}}`+"\n")
	// A subagent's rollout is somebody else's thread: never offered.
	const child = "0199aa00-1111-7000-8000-0000000c41d0"
	writeFile(t, filepath.Join(prof.ConfigHome, "sessions", "2026", "11", "10", "rollout-2026-11-10T10-05-00-"+child+".jsonl"),
		`{"timestamp":"2026-11-10T10:05:00Z","type":"session_meta","payload":{"id":"`+child+`","cwd":"`+folder+`","source":{"subagent":"review"}}}`+"\n")

	items := candidateItems(t, h.do("GET", "/v1/m/sessions/conversation-candidates", admin, hdr))
	if len(items) != 1 || items[0]["conversation_id"] != id || items[0]["folder"] != folder ||
		items[0]["title"] != "Plant the walnut" || items[0]["provider_profile_ref"] != profile {
		t.Fatalf("candidates = %v, want the Codex conversation", items)
	}
	workspace := registerTestWorkspace(t, m, tenant, folder)
	if err := m.validateConversationImport(context.Background(), tenant, CreateRunParams{
		ProviderProfileRef: profile, ImportConversationID: id, WorkspaceRef: workspace,
	}); err != nil {
		t.Fatalf("a Codex conversation in its managed account is refused: %v", err)
	}
	err = m.validateConversationImport(context.Background(), tenant, CreateRunParams{
		ProviderProfileRef: profile, ImportConversationID: "0199aa00-1111-7000-8000-000000000bad", WorkspaceRef: workspace,
	})
	var coded *codedRunErr
	if !errors.As(err, &coded) || coded.code != conversationCodeNotFound {
		t.Fatalf("a missing Codex conversation = %v, want not found", err)
	}
	if strings.Contains(err.Error(), prof.ConfigHome) {
		t.Fatalf("the refusal names the account home: %v", err)
	}
}
