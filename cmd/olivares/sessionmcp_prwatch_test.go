// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/sessions"
)

type testPRWatchHost struct {
	mu           sync.Mutex
	observations map[int]gp.PullRequestObservation
	minted       int
	released     int
}

func (h *testPRWatchHost) Mint(_ context.Context, _ gp.Effect) (gp.Token, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.minted++
	return gp.Token{}, nil
}

func (h *testPRWatchHost) Release(_ context.Context, _ gp.Token) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.released++
	return nil
}

func (h *testPRWatchHost) Ref(context.Context, gp.Token, string) (gp.RefObservation, error) {
	return gp.RefObservation{}, nil
}

func (h *testPRWatchHost) Branch(context.Context, gp.Token, string) (gp.BranchInfo, error) {
	return gp.BranchInfo{Default: "main", Exists: true}, nil
}

func (h *testPRWatchHost) CommitTree(context.Context, gp.Token, string) (string, error) {
	return "", nil
}

func (h *testPRWatchHost) OpenChanges(context.Context, gp.Token, string, string) ([]gp.Change, error) {
	return nil, nil
}

func (h *testPRWatchHost) GetChange(_ context.Context, _ gp.Token, number int) (gp.Change, error) {
	h.mu.Lock()
	obs, ok := h.observations[number]
	h.mu.Unlock()
	if !ok {
		return gp.Change{}, gp.ErrItemNotFound
	}
	return gp.Change{
		Number:  obs.Number,
		Open:    obs.State == "open",
		Merged:  obs.State == "merged",
		HeadRef: obs.HeadRef,
		HeadSHA: obs.HeadSHA,
		BaseRef: obs.BaseRef,
	}, nil
}

func (h *testPRWatchHost) CreateChange(context.Context, gp.Token, gp.ChangeSpec) (gp.Change, gp.Result) {
	return gp.Change{}, gp.Result{}
}

func (h *testPRWatchHost) MergeChange(context.Context, gp.Token, int, string, string) (gp.MergeOutcome, gp.Result) {
	return gp.MergeOutcome{}, gp.Result{}
}

func (h *testPRWatchHost) PushTarget(gp.Token) (string, string, gp.Secret) {
	return "https://github.com/acme/widgets.git", "https", gp.NewSecret("never-exposed-secret")
}

func (h *testPRWatchHost) ObservePullRequest(_ context.Context, _ gp.Token, number int) (gp.PullRequestObservation, error) {
	h.mu.Lock()
	obs, ok := h.observations[number]
	h.mu.Unlock()
	if !ok {
		return gp.PullRequestObservation{}, gp.ErrItemNotFound
	}
	return obs, nil
}

type testPRWatchCustody struct {
	host *testPRWatchHost
	root string
}

func (c *testPRWatchCustody) CredentialBinding(_ context.Context, _ model.TenantID, _ model.ID, id string) (gitpublish.CredentialBinding, error) {
	if id != "gh-acme" {
		return gitpublish.CredentialBinding{}, gitpublish.ErrBindingNotApproved
	}
	return gitpublish.CredentialBinding{ID: "gh-acme", Version: 1, Host: "github", AllowedOwners: []string{"acme"}}, nil
}

func (c *testPRWatchCustody) RepositoryBinding(_ context.Context, _ model.TenantID, _ model.ID, id string) (gitpublish.RepositoryBinding, error) {
	return c.ReadRepositoryBinding(context.Background(), "", "", id)
}

func (c *testPRWatchCustody) ReadRepositoryBinding(_ context.Context, _ model.TenantID, _ model.ID, id string) (gitpublish.RepositoryBinding, error) {
	if id != "gh-acme:acme/widgets" {
		return gitpublish.RepositoryBinding{}, gitpublish.ErrBindingNotApproved
	}
	return gitpublish.RepositoryBinding{
		ID: "gh-acme:acme/widgets", Version: 1, RepoID: "api.github.com/acme/widgets",
		Owner: "acme", Name: "widgets", LocalPath: c.root,
	}, nil
}

func (c *testPRWatchCustody) RepositoryWebBase(_ context.Context, _ model.TenantID, _ model.ID, id string) (string, error) {
	if id != "gh-acme:acme/widgets" {
		return "", gitpublish.ErrBindingNotApproved
	}
	return "https://github.com", nil
}

func (c *testPRWatchCustody) RepositoryName(_ context.Context, _ model.TenantID, _ model.ID, id string) (string, error) {
	if id != "gh-acme:acme/widgets" {
		return "", gitpublish.ErrBindingNotApproved
	}
	return "acme/widgets", nil
}

func (c *testPRWatchCustody) OpenHost(context.Context, model.TenantID, gitpublish.CredentialBinding, gitpublish.RepositoryBinding) (gp.Host, error) {
	return c.host, nil
}

type testPRWatchFolders struct {
	mu     sync.Mutex
	owners map[string]model.ID
}

func (f *testPRWatchFolders) ReadRunWorkspacePath(_ context.Context, _ model.TenantID, _ model.ID, run string) (string, error) {
	f.mu.Lock()
	_, ok := f.owners[run]
	f.mu.Unlock()
	if !ok {
		return "", store.ErrNotFound
	}
	return "/tmp/fixture", nil
}

func (f *testPRWatchFolders) ReachesRun(_ context.Context, _ model.TenantID, _ model.ID, run string, person model.ID, _ func(context.Context) (bool, error)) (model.ID, error) {
	f.mu.Lock()
	owner, ok := f.owners[run]
	f.mu.Unlock()
	if !ok || owner != person {
		return "", store.ErrNotFound
	}
	return owner, nil
}

func TestSessionMCPPRWatchEndToEndLinkStackWatchWakeS7AndUnwatch(t *testing.T) {
	if OwnSessionPRWatchMinEdition != license.EditionCommunity {
		t.Fatalf("OwnSessionPRWatchMinEdition = %q, want %q", OwnSessionPRWatchMinEdition, license.EditionCommunity)
	}
	dataDir := t.TempDir()
	if err := saveNodeModuleSelection(dataDir, append(standardModuleSelection(), "gitpublish"), time.Now()); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(t.Context(), bootConfig{DataDir: dataDir, Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.sessionCallOverride = func(ctx context.Context, _ auth.Principal) (context.Context, func(), error) {
		return ctx, func() {}, nil
	}

	var deliveredMu sync.Mutex
	var delivered []struct {
		run  string
		text string
	}
	eng.sessionDeliveryOverride = func(_ context.Context, _ auth.Principal, runRef, text, _ string) error {
		deliveredMu.Lock()
		delivered = append(delivered, struct {
			run  string
			text string
		}{run: runRef, text: text})
		deliveredMu.Unlock()
		return nil
	}

	ctx := t.Context()
	console := func(token, tenant, method, path string, body any) (int, map[string]any) {
		t.Helper()
		code, out, _ := doDemoViewJSON(t, eng.api.Handler(), method, path, token, tenant, body)
		return code, out
	}
	setupToken, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, setup := console("", "", "POST", "/v1/setup", map[string]any{
		"token": setupToken, "email": "owner@olivares.ai", "password": "fixture-password-2026!", "organization": "PR Watch Org",
	})
	org, _ := setup["organization"].(map[string]any)
	tenantID, _ := org["tenant_id"].(string)
	tenant, err := model.ParseTenantID(tenantID)
	if code != http.StatusCreated || err != nil {
		t.Fatalf("setup = %d %v", code, setup)
	}
	code, login := console("", "", "POST", "/v1/auth/login", map[string]any{
		"email": "owner@olivares.ai", "password": "fixture-password-2026!",
	})
	ownerToken, _ := login["token"].(string)
	if code != http.StatusOK || ownerToken == "" {
		t.Fatalf("login = %d", code)
	}
	ownerPrincipal, err := eng.authr.Authenticate(ctx, ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.authr.ElevateSession(ctx, ownerPrincipal, "webauthn", auth.AAL3); err != nil {
		t.Fatalf("ElevateSession: %v", err)
	}
	ownerPrincipal, err = eng.authr.Authenticate(ctx, ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	peerUser, err := eng.authr.CreateUser(ctx, ownerPrincipal, auth.NewUser{
		Email: "peer@olivares.ai", DisplayName: "Peer", Password: "peer-password-2026!", Tenant: tenant, Role: auth.RoleEditor,
	})
	if err != nil {
		t.Fatal(err)
	}
	code, peerLogin := console("", "", "POST", "/v1/auth/login", map[string]any{
		"email": "peer@olivares.ai", "password": "peer-password-2026!",
	})
	peerToken, _ := peerLogin["token"].(string)
	if code != http.StatusOK || peerToken == "" {
		t.Fatalf("peer login = %d %v", code, peerUser.ID)
	}
	peerPrincipal, err := eng.authr.Authenticate(ctx, peerToken)
	if err != nil {
		t.Fatal(err)
	}

	var ws model.Workspace
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) (err error) {
		ws, err = sc.DefaultWorkspace(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	sha1 := strings.Repeat("1", 40)
	sha2 := strings.Repeat("2", 40)
	forge := &testPRWatchHost{
		observations: map[int]gp.PullRequestObservation{
			10: {
				Number: 10, Title: "Layer 1 base", URL: "https://github.com/acme/widgets/pull/10",
				State: "open", HeadRef: "agent/layer1", BaseRef: "main", HeadSHA: sha1,
				ChecksState: gp.ChecksPending, MergeableKnown: true, Conflict: false,
			},
			11: {
				Number: 11, Title: "Layer 2 top", URL: "https://github.com/acme/widgets/pull/11",
				State: "open", HeadRef: "agent/layer2", BaseRef: "agent/layer1", HeadSHA: sha1,
				ChecksState: gp.ChecksPending, MergeableKnown: true, Conflict: false,
			},
		},
	}
	ownerRun := model.NewID().String()
	peerRun := model.NewID().String()
	folders := &testPRWatchFolders{
		owners: map[string]model.ID{
			ownerRun: ownerPrincipal.UserID,
			peerRun:  peerPrincipal.UserID,
		},
	}
	eng.gitpublish.UseCustody(&testPRWatchCustody{host: forge, root: t.TempDir()})
	eng.gitpublish.UseSessions(folders)
	var emergencyStop bool
	eng.gitpublish.UsePRWatch(gitpublish.PRWatchHooks{
		IsEmergencyStopped: func(ctx context.Context, tn model.TenantID, sr string) (bool, error) {
			if emergencyStop {
				return true, nil
			}
			return eng.isSessionEmergencyStopped(ctx, tn, sr)
		},
		RunExists: func(ctx context.Context, tn model.TenantID, w model.ID, sr string) (bool, error) {
			_, rerr := folders.ReadRunWorkspacePath(ctx, tn, w, sr)
			if errors.Is(rerr, store.ErrNotFound) {
				return false, nil
			}
			return rerr == nil, rerr
		},
		WakeSession: eng.wakeSessionWithPREvents,
	})

	if _, err := eng.gitpublish.CreateTarget(ctx, gitpublish.Caller{Principal: ownerPrincipal, Tenant: tenant}, gitpublish.TargetInput{
		Workspace:         ws.ID,
		CredentialBinding: "gh-acme",
		RepositoryBinding: "gh-acme:acme/widgets",
		PushPrefix:        "agent/",
		MergeBases:        []string{"main"},
	}); err != nil {
		t.Fatalf("CreateTarget: %v", err)
	}

	issuer := auth.NewSessionCredentials(eng.authr, func(context.Context, auth.SessionScope) error { return nil })
	ownerBearer, err := issuer.Mint(ctx, ownerPrincipal, auth.SessionScope{
		TenantID: tenant, WorkspaceID: ws.ID, FolderRef: "fixture",
		SessionRef: "osn_" + model.NewID().String(), RunRef: ownerRun, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	peerBearer, err := issuer.Mint(ctx, peerPrincipal, auth.SessionScope{
		TenantID: tenant, WorkspaceID: ws.ID, FolderRef: "fixture",
		SessionRef: "osn_" + model.NewID().String(), RunRef: peerRun, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	h := &sessionMCPHandler{authr: issuer, issuedSessionOnly: true, admits: eng.admits(), configurer: eng}

	rpcCall := func(bearer, method string, params any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		r := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", method, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", method, err)
		}
		return out
	}

	// 1. tools/list exposes all 5 PR watch tools with valid non-null schemas.
	listed := rpcCall(ownerBearer, "tools/list", nil)
	resMap, _ := listed["result"].(map[string]any)
	rawTools, _ := resMap["tools"].([]any)
	var toolNames []string
	for _, rt := range rawTools {
		tm, _ := rt.(map[string]any)
		name, _ := tm["name"].(string)
		toolNames = append(toolNames, name)
	}
	for _, want := range []string{prLinkTool, prUnlinkTool, prListTool, prWatchTool, prUnwatchTool} {
		if !slices.Contains(toolNames, want) {
			t.Fatalf("tools/list missing %s in %v", want, toolNames)
		}
	}

	callTool := func(bearer, name string, args any) (int, map[string]any) {
		t.Helper()
		out := rpcCall(bearer, "tools/call", map[string]any{"name": name, "arguments": args})
		res, _ := out["result"].(map[string]any)
		sc, _ := res["structuredContent"].(map[string]any)
		st, _ := sc["http_status"].(float64)
		body, _ := sc["body"].(map[string]any)
		return int(st), body
	}

	// 2. Link stacked PRs (#11 top first, #10 bottom second, plus an unapproved URL) and check stack order.
	status, linkBody := callTool(ownerBearer, prLinkTool, map[string]any{
		"urls": []string{
			"https://github.com/acme/widgets/pull/11",
			"https://github.com/acme/widgets/pull/10",
			"https://github.com/unapproved/repo/pull/1",
		},
	})
	if status != http.StatusOK {
		t.Fatalf("olivares_pr_link = %d %v", status, linkBody)
	}
	invalidURLs, _ := linkBody["invalid_urls"].([]any)
	if len(invalidURLs) != 1 {
		t.Fatalf("invalid_urls = %v, want 1", invalidURLs)
	}

	status, listBody := callTool(ownerBearer, prListTool, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("olivares_pr_list = %d %v", status, listBody)
	}
	items, _ := listBody["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("listed items = %d, want 2", len(items))
	}
	firstItem, _ := items[0].(map[string]any)
	secondItem, _ := items[1].(map[string]any)
	if int(firstItem["number"].(float64)) != 10 || int(secondItem["number"].(float64)) != 11 {
		t.Fatalf("stack order = [%v, %v], want [10, 11] bottom-to-top", firstItem["number"], secondItem["number"])
	}

	// Peer session sees zero of owner's linked PRs (sameLauncher isolation).
	status, peerList := callTool(peerBearer, prListTool, map[string]any{})
	if status != http.StatusOK || len(peerList["items"].([]any)) != 0 {
		t.Fatalf("peer list leaked owner PRs: %d %v", status, peerList)
	}

	// 3. Watch PR #10 and verify transition wakeups, push persistence, S7 pause, and zero secret leakage.
	status, watchBody := callTool(ownerBearer, prWatchTool, map[string]any{
		"url": "https://github.com/acme/widgets/pull/10",
	})
	if status != http.StatusOK || watchBody["watching"] != true {
		t.Fatalf("olivares_pr_watch = %d %v", status, watchBody)
	}

	// Transition A: CI check fails + merge conflict + review comment, while S7 emergency stop is active -> paused!
	forge.mu.Lock()
	obs10 := forge.observations[10]
	obs10.ChecksState = gp.ChecksFailed
	obs10.FailedChecks = []string{"ci/unit"}
	obs10.Conflict = true
	obs10.Reviews = []gp.PullRequestReview{{ID: "rev-1", Author: "alice", State: "CHANGES_REQUESTED", BodyExcerpt: "Fix unit test"}}
	forge.observations[10] = obs10
	forge.mu.Unlock()

	emergencyStop = true
	if err := eng.gitpublish.SweepWatchedPullRequests(ctx, tenant); err != nil {
		t.Fatalf("sweep during S7: %v", err)
	}
	deliveredMu.Lock()
	if len(delivered) != 0 {
		t.Fatalf("S7 emergency stop failed to pause PR watch wakeups: %+v", delivered)
	}
	deliveredMu.Unlock()

	// Lift S7 -> sweep delivers wakeups once, deduplicating on subsequent sweep!
	emergencyStop = false
	if err := eng.gitpublish.SweepWatchedPullRequests(ctx, tenant); err != nil {
		t.Fatalf("sweep after S7 lift: %v", err)
	}
	deliveredMu.Lock()
	if len(delivered) != 1 || delivered[0].run != ownerRun {
		t.Fatalf("delivered = %+v, want 1 wakeup to %s", delivered, ownerRun)
	}
	firstMsg := delivered[0].text
	deliveredMu.Unlock()

	for _, wantSub := range []string{"<pr_watch_event>", `"check_failed"`, `"merge_conflict"`, `"new_review_or_comment"`} {
		if !strings.Contains(firstMsg, wantSub) {
			t.Fatalf("wakeup missing %s:\n%s", wantSub, firstMsg)
		}
	}
	if strings.Contains(firstMsg, "never-exposed-secret") {
		t.Fatal("wakeup leaked host credential")
	}

	// Duplicate sweep with unchanged state sends nothing.
	if err := eng.gitpublish.SweepWatchedPullRequests(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	deliveredMu.Lock()
	if len(delivered) != 1 {
		t.Fatalf("duplicate sweep re-delivered wakeup: %d", len(delivered))
	}
	deliveredMu.Unlock()

	// Transition B: new commit pushed (sha2) and required checks pass -> watch persists across push and wakes session!
	forge.mu.Lock()
	obs10 = forge.observations[10]
	obs10.HeadSHA = sha2
	obs10.Conflict = false
	obs10.ChecksState = gp.ChecksPassed
	obs10.FailedChecks = nil
	forge.observations[10] = obs10
	forge.mu.Unlock()

	if err := eng.gitpublish.SweepWatchedPullRequests(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	deliveredMu.Lock()
	if len(delivered) != 2 || !strings.Contains(delivered[1].text, `"checks_passed"`) || !strings.Contains(delivered[1].text, sha2) {
		t.Fatalf("post-push wakeup = %+v", delivered)
	}
	deliveredMu.Unlock()

	// 4. Unwatch stops wakeups while keeping link; unlink removes link.
	status, unwatchBody := callTool(ownerBearer, prUnwatchTool, map[string]any{
		"url": "https://github.com/acme/widgets/pull/10",
	})
	if status != http.StatusOK || unwatchBody["was_watching"] != true {
		t.Fatalf("olivares_pr_unwatch = %d %v", status, unwatchBody)
	}
	status, unlinkBody := callTool(ownerBearer, prUnlinkTool, map[string]any{
		"states": []string{"open"},
	})
	if status != http.StatusOK || int(unlinkBody["removed"].(float64)) != 2 {
		t.Fatalf("olivares_pr_unlink = %d %v", status, unlinkBody)
	}

	forge.mu.Lock()
	minted, released := forge.minted, forge.released
	forge.mu.Unlock()
	if minted == 0 || minted != released {
		t.Fatalf("token mint/release imbalance: minted=%d released=%d", minted, released)
	}
}

// TestSessionMCPPRWatchRealAPIEndToEndWakeAndRestartWithoutOverrides exercises PR watch
// wakeup and resume of a stopped session through the real api.Server ServeSessionWake
// path (NO sessionDeliveryOverride) AFTER clearing the in-memory credential cache to prove
// persistent cursor_json credential re-validation survives engine restarts (P0-1 + P1-2).
func TestSessionMCPPRWatchRealAPIEndToEndWakeAndRestartWithoutOverrides(t *testing.T) {
	dataDir := t.TempDir()
	if err := saveNodeModuleSelection(dataDir, append(standardModuleSelection(), "gitpublish"), time.Now()); err != nil {
		t.Fatal(err)
	}
	eng, err := boot(t.Context(), bootConfig{DataDir: dataDir, Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	eng.sessionsMod.SessionMCP = nil
	sessions.WithRunner(approvalProjectionRunner{})(eng.sessionsMod)
	eng.sessionsMod.UseExecutionEnvironmentRef("prwatch-e2e-test")

	var mu sync.Mutex
	mintedBearers := map[string]string{}
	sessions.WithLaunchGate(approvalProjectionLaunchGate(func(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (sessions.LaunchDecision, error) {
		tok, merr := eng.sessionHooks.mint(ctx, tenant, intent)
		if merr == nil {
			mu.Lock()
			mintedBearers[intent.RunRef] = tok
			mu.Unlock()
		}
		return sessions.LaunchDecision{Allowed: merr == nil}, merr
	}))(eng.sessionsMod)

	ctx := t.Context()
	console := func(token, tenant, method, path string, body any) (int, map[string]any, string) {
		t.Helper()
		code, out, raw := doDemoViewJSON(t, eng.api.Handler(), method, path, token, tenant, body)
		return code, out, string(raw)
	}
	setupToken, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, setup, raw := console("", "", "POST", "/v1/setup", map[string]any{
		"token": setupToken, "email": "real-prwatch@olivares.ai", "password": "fixture-password-2026!", "organization": "Real PR Watch Org",
	})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	org, _ := setup["organization"].(map[string]any)
	tenantID, _ := org["tenant_id"].(string)
	tenant, err := model.ParseTenantID(tenantID)
	if err != nil {
		t.Fatal(err)
	}
	code, login, raw := console("", "", "POST", "/v1/auth/login", map[string]any{
		"email": "real-prwatch@olivares.ai", "password": "fixture-password-2026!",
	})
	ownerToken, _ := login["token"].(string)
	if code != http.StatusOK || ownerToken == "" {
		t.Fatalf("login = %d %s", code, raw)
	}
	ownerPrincipal, err := eng.authr.Authenticate(ctx, ownerToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.authr.ElevateSession(ctx, ownerPrincipal, "webauthn", auth.AAL3); err != nil {
		t.Fatalf("ElevateSession: %v", err)
	}
	ownerPrincipal, err = eng.authr.Authenticate(ctx, ownerToken)
	if err != nil {
		t.Fatal(err)
	}

	var ws model.Workspace
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) (err error) {
		ws, err = sc.DefaultWorkspace(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	code, prof, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/provider-profiles", map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
	})
	if code != http.StatusCreated {
		t.Fatalf("profile = %d %s", code, raw)
	}
	profileRef, _ := prof["profile_ref"].(string)
	shareProfile(t, eng.store, tenant, profileRef)

	folderPath := t.TempDir()
	code, folder, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/workspaces", map[string]any{
		"name": "PR Watch Repo", "root_path": folderPath,
	})
	if code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", code, raw)
	}
	folderRef, _ := folder["workspace_ref"].(string)

	code, runBody, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		"provider_profile_ref": profileRef, "workspace_ref": folderRef,
	})
	if code != http.StatusCreated {
		t.Fatalf("create run = %d %s", code, raw)
	}
	ownerRun, _ := runBody["run_ref"].(string)
	t.Cleanup(func() { console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+ownerRun+"/stop", nil) })

	mu.Lock()
	ownerBearer := mintedBearers[ownerRun]
	mu.Unlock()
	if ownerBearer == "" {
		t.Fatalf("no bearer minted for %s", ownerRun)
	}

	sha1 := strings.Repeat("a", 40)
	forge := &testPRWatchHost{
		observations: map[int]gp.PullRequestObservation{
			42: {
				Number: 42, URL: "https://github.com/acme/widgets/pull/42", Title: "Fix wake path",
				State: "open", HeadRef: "feat/wake", BaseRef: "main", HeadSHA: sha1,
				ChecksState: gp.ChecksPending, MergeableKnown: true, Conflict: false,
			},
		},
	}
	eng.gitpublish.UseCustody(&testPRWatchCustody{host: forge, root: folderPath})
	eng.gitpublish.UseSessions(eng.sessionsMod)
	eng.gitpublish.UsePRWatch(gitpublish.PRWatchHooks{
		IsEmergencyStopped: eng.isSessionEmergencyStopped,
		RunExists: func(ctx context.Context, tn model.TenantID, w model.ID, sr string) (bool, error) {
			_, rerr := eng.sessionsMod.ReadRunWorkspacePath(ctx, tn, w, sr)
			if errors.Is(rerr, store.ErrNotFound) {
				return false, nil
			}
			return rerr == nil, rerr
		},
		WakeSession: eng.wakeSessionWithPREvents,
	})
	if _, err := eng.gitpublish.CreateTarget(ctx, gitpublish.Caller{Principal: ownerPrincipal, Tenant: tenant}, gitpublish.TargetInput{
		Workspace:         ws.ID,
		CredentialBinding: "gh-acme",
		RepositoryBinding: "gh-acme:acme/widgets",
		PushPrefix:        "agent/",
		MergeBases:        []string{"main"},
	}); err != nil {
		t.Fatalf("CreateTarget: %v", err)
	}

	h := &sessionMCPHandler{authr: eng.sessionHooks, issuedSessionOnly: true, admits: eng.admits(), configurer: eng}
	payload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name":      prWatchTool,
			"arguments": map[string]any{"url": "https://github.com/acme/widgets/pull/42"},
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(payload)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ownerBearer)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("olivares_pr_watch HTTP %d: %s", rec.Code, rec.Body.String())
	}

	// Stop the session AND wipe the in-memory prWatchRunCredentials cache (simulating an engine restart).
	if code, _, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+ownerRun+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop ownerRun = %d %s", code, raw)
	}
	forgetPRWatchCredential(tenant, ownerRun)

	// Trigger a PR check failure transition -> sweep MUST reload persisted WakeCredential from
	// cursor_json, enqueue the wakeup via ServeSessionWake (NOT 401!), and resume ownerRun!
	forge.mu.Lock()
	obs42 := forge.observations[42]
	obs42.ChecksState = gp.ChecksFailed
	obs42.FailedChecks = []string{"ci/backend"}
	forge.observations[42] = obs42
	forge.mu.Unlock()

	if err := eng.gitpublish.SweepWatchedPullRequests(ctx, tenant); err != nil {
		t.Fatalf("SweepWatchedPullRequests (no override, post-restart): %v", err)
	}

	code, runAfter, raw := console(ownerToken, tenantID, "GET", "/v1/m/sessions/runs/"+ownerRun, nil)
	if code != http.StatusOK || runAfter["state"] == "stopped" {
		t.Fatalf("ownerRun after real PR watch wake = %d %s, want resumed running/idle state", code, raw)
	}

	// S-1: the browser session the watch was bound to signs out. The bound credential no
	// longer revalidates, from the in-memory cache or from cursor_json, and the wake fails
	// closed: the launcher, who still exists, is never looked up by user in its place.
	if code, _, raw := console(ownerToken, tenantID, "POST", "/v1/m/sessions/runs/"+ownerRun+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop ownerRun before sign-out = %d %s", code, raw)
	}
	if _, ok := loadPRWatchCredential(tenant, ownerRun); !ok {
		t.Fatal("the wake left no bound credential in the cache")
	}
	if code, _, raw := console(ownerToken, tenantID, "POST", "/v1/auth/logout", nil); code != http.StatusNoContent {
		t.Fatalf("logout = %d %s", code, raw)
	}
	if p, err := eng.resolveRunLauncherForWake(ctx, tenant, ws.ID, ownerRun); !errors.Is(err, auth.ErrUnauthenticated) || p.Kind != "" {
		t.Fatalf("wake with a revoked cached credential = %+v, %v; want ErrUnauthenticated", p, err)
	}
	forgetPRWatchCredential(tenant, ownerRun)
	// The wake's transition kept the bound credential in cursor_json.
	if _, ok, err := eng.gitpublish.LoadWatchWakeCredential(ctx, tenant, ws.ID, ownerRun); err != nil || !ok {
		t.Fatalf("stored wake credential after a wake = %v, %v; want it kept", ok, err)
	}
	if p, err := eng.resolveRunLauncherForWake(ctx, tenant, ws.ID, ownerRun); !errors.Is(err, auth.ErrUnauthenticated) || p.Kind != "" {
		t.Fatalf("wake with a revoked stored credential = %+v, %v; want ErrUnauthenticated", p, err)
	}
}
