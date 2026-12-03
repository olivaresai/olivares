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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestSessionRequestSecretSealsSecretRefAndNeverLeaksValue(t *testing.T) {
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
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
		"token": setupToken, "email": "secrets@olivares.ai", "password": "fixture-password-2026!", "organization": "Secret Prompts",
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
		"email": "secrets@olivares.ai", "password": "fixture-password-2026!",
	})
	adminToken, _ := login["token"].(string)
	if code != http.StatusOK || adminToken == "" {
		t.Fatalf("login = %d %s", code, raw)
	}
	admin, err := eng.authr.Authenticate(ctx, adminToken)
	if err != nil {
		t.Fatal(err)
	}
	var workspace model.Workspace
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) (err error) {
		workspace, err = sc.DefaultWorkspace(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	issuer := auth.NewSessionCredentials(eng.authr, func(context.Context, auth.SessionScope) error { return nil })
	run, sid := model.NewID().String(), "osn_"+model.NewID().String()
	bearer, err := issuer.Mint(ctx, admin, auth.SessionScope{
		TenantID: tenant, WorkspaceID: workspace.ID, FolderRef: "fixture", SessionRef: sid, RunRef: run, Fence: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	if eng.secretRequests == nil {
		t.Fatal("boot did not wire engine.secretRequests")
	}
	eng.secretRequests.launcher = issuer.LauncherForRun
	eng.secretRequests.beginCall = func(ctx context.Context, _ auth.Principal) (context.Context, func(), error) {
		return ctx, func() {}, nil
	}
	waitedIDs := make(chan string, 4)
	eng.secretRequests.beginWait = func(_ context.Context, _ auth.Principal, ref string, _ time.Time) (func(), error) {
		waitedIDs <- ref
		return func() {}, nil
	}
	eng.secretRequests.fileDir = t.TempDir()

	h := &sessionMCPHandler{
		authr:             issuer,
		issuedSessionOnly: true,
		admits:            eng.admits(),
		secretRequester:   eng.sessionSecretRequester(),
	}

	callRPC := func(method string, params any) (map[string]any, string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "sreq", "method": method, "params": params})
		req := httptest.NewRequest(http.MethodPost, "/session/mcp", strings.NewReader(string(payload))).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return resp, rec.Body.String()
	}

	// 1. tools/list exposes olivares_request_secret.
	listResp, listRaw := callRPC("tools/list", map[string]any{})
	resultObj, _ := listResp["result"].(map[string]any)
	tools, _ := resultObj["tools"].([]any)
	foundTool := false
	for _, item := range tools {
		tm, _ := item.(map[string]any)
		if tm["name"] == requestSecretTool {
			foundTool = true
			break
		}
	}
	if !foundTool {
		t.Fatalf("tools/list missing %s: %s", requestSecretTool, listRaw)
	}

	// 2. Rejects non-https URLs immediately.
	badURLResp, _ := callRPC("tools/call", map[string]any{
		"name": requestSecretTool,
		"arguments": map[string]any{
			"label":  "Bad link",
			"reason": "Testing URL guard",
			"url":    "javascript:alert(1)",
		},
	})
	if badURLResp["error"] == nil {
		t.Fatalf("expected error for non-https url, got %v", badURLResp)
	}

	// 3. Full secret_ref roundtrip: secret is sealed in SecretStore and NEVER leaked.
	const canarySecret = "ghp_SyntheticCanaryTokenValue_20261201"
	type rpcOut struct {
		resp map[string]any
		raw  string
	}
	done := make(chan rpcOut, 1)
	go func() {
		r, rawText := callRPC("tools/call", map[string]any{
			"name": requestSecretTool,
			"arguments": map[string]any{
				"label":       "GitHub fine-grained token",
				"reason":      "Needed to inspect private staging workflow logs",
				"placeholder": "github_pat_...",
				"url":         "https://github.com/settings/tokens",
				"delivery":    "secret_ref",
			},
		})
		done <- rpcOut{r, rawText}
	}()

	var approvalID string
	select {
	case approvalID = <-waitedIDs:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for secret request approval to open")
	}

	// Operator inspects approval card metadata.
	code, appDTO, appRaw := console(adminToken, tenantID, "GET", "/v1/m/governance/approvals/"+approvalID, nil)
	if code != http.StatusOK {
		t.Fatalf("get approval = %d %s", code, appRaw)
	}
	reviewObj, _ := appDTO["review"].(map[string]any)
	promptObj, _ := reviewObj["secret_prompt"].(map[string]any)
	if promptObj["label"] != "GitHub fine-grained token" || promptObj["url"] != "https://github.com/settings/tokens" || promptObj["delivery"] != "secret_ref" {
		t.Fatalf("unexpected secret_prompt metadata: %s", appRaw)
	}

	// Approving without secret_value refuses with 400.
	if code, _, raw := console(adminToken, tenantID, "POST", "/v1/m/governance/approvals/"+approvalID+"/decisions", map[string]any{
		"decision": "approve",
	}); code != http.StatusBadRequest {
		t.Fatalf("approve without secret_value = %d %s, want 400", code, raw)
	}

	// Multi-line secret_value refuses with 400.
	if code, _, raw := console(adminToken, tenantID, "POST", "/v1/m/governance/approvals/"+approvalID+"/decisions", map[string]any{
		"decision":     "approve",
		"secret_value": "line1\nline2",
	}); code != http.StatusBadRequest {
		t.Fatalf("multi-line secret_value = %d %s, want 400", code, raw)
	}

	// Operator submits the secret inline.
	code, _, decRaw := console(adminToken, tenantID, "POST", "/v1/m/governance/approvals/"+approvalID+"/decisions", map[string]any{
		"decision":     "approve",
		"secret_value": canarySecret,
	})
	if code != http.StatusOK {
		t.Fatalf("submit secret decision = %d %s", code, decRaw)
	}
	if strings.Contains(decRaw, canarySecret) {
		t.Fatalf("decision response leaked raw secret!")
	}

	out := <-done
	if strings.Contains(out.raw, canarySecret) {
		t.Fatalf("MCP response leaked raw secret: %s", out.raw)
	}
	resMap, _ := out.resp["result"].(map[string]any)
	content, _ := resMap["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("empty MCP tool result: %s", out.raw)
	}
	firstContent, _ := content[0].(map[string]any)
	textPayload, _ := firstContent["text"].(string)
	var envelope map[string]any
	if err := json.Unmarshal([]byte(textPayload), &envelope); err != nil {
		t.Fatalf("decode MCP text payload %q: %v", textPayload, err)
	}
	toolPayload, _ := envelope["body"].(map[string]any)
	wantRef := "store:sreq/" + approvalID
	if toolPayload["status"] != "provided" || toolPayload["delivery"] != "secret_ref" || toolPayload["secret_ref"] != wantRef || toolPayload["one_use"] != true {
		t.Fatalf("unexpected secret_ref tool result: %v", envelope)
	}

	// Verify the secret is sealed in SecretStore, resolves once to exact bytes, and is
	// deleted immediately upon first consumption (one_use: true).
	resolved, err := eng.secretStore.Resolve(ctx, tenant, "sreq/"+approvalID)
	if err != nil {
		t.Fatalf("Resolve sealed secret: %v", err)
	}
	if string(resolved) != canarySecret {
		t.Fatalf("resolved secret mismatch")
	}
	if _, err := eng.secretStore.Resolve(ctx, tenant, "sreq/"+approvalID); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Fatalf("second Resolve of one-use secret = %v, want ErrSecretNotFound", err)
	}

	// Verify ZERO leaks in approval record, decisions list, and audit log.
	_, _, appAfterRaw := console(adminToken, tenantID, "GET", "/v1/m/governance/approvals/"+approvalID, nil)
	_, _, decsAfterRaw := console(adminToken, tenantID, "GET", "/v1/m/governance/approvals/"+approvalID+"/decisions", nil)
	if strings.Contains(appAfterRaw, canarySecret) || strings.Contains(decsAfterRaw, canarySecret) {
		t.Fatalf("approval or decisions endpoint leaked raw secret!")
	}
	if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			blob, _ := json.Marshal(ev)
			if strings.Contains(string(blob), canarySecret) {
				t.Fatalf("audit event leaked raw secret: %s", ev.Action)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}

	// 4. File delivery with a short 6-digit PIN: creates 0400 file, never leaks in MCP result.
	const canaryPIN = "482910"
	doneFile := make(chan rpcOut, 1)
	go func() {
		r, rawText := callRPC("tools/call", map[string]any{
			"name": requestSecretTool,
			"arguments": map[string]any{
				"label":    "ADB pairing PIN",
				"reason":   "Pair device over local network",
				"delivery": "file",
			},
		})
		doneFile <- rpcOut{r, rawText}
	}()
	var fileApprovalID string
	select {
	case fileApprovalID = <-waitedIDs:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for file secret request approval")
	}
	if code, _, raw := console(adminToken, tenantID, "POST", "/v1/m/governance/approvals/"+fileApprovalID+"/decisions", map[string]any{
		"decision":     "approve",
		"secret_value": canaryPIN,
	}); code != http.StatusOK {
		t.Fatalf("submit file secret = %d %s", code, raw)
	}
	fileOut := <-doneFile
	if strings.Contains(fileOut.raw, canaryPIN) {
		t.Fatalf("file delivery MCP response leaked PIN")
	}
	fileRes, _ := fileOut.resp["result"].(map[string]any)
	fileContent, _ := fileRes["content"].([]any)
	fileFirst, _ := fileContent[0].(map[string]any)
	var fileEnvelope map[string]any
	if err := json.Unmarshal([]byte(fileFirst["text"].(string)), &fileEnvelope); err != nil {
		t.Fatal(err)
	}
	filePayload, _ := fileEnvelope["body"].(map[string]any)
	filePath, _ := filePayload["file_path"].(string)
	if filePayload["delivery"] != "file" || filePayload["mode"] != "0400" || filePath == "" {
		t.Fatalf("unexpected file delivery payload: %v", fileEnvelope)
	}
	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("stat secret file %q: %v", filePath, err)
	}
	if perm := info.Mode().Perm(); perm != 0o400 {
		t.Fatalf("secret file mode = %#o, want 0400", perm)
	}
	gotBytes, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read secret file: %v", err)
	}
	if string(gotBytes) != canaryPIN {
		t.Fatalf("secret file contents mismatch")
	}
	wipeSecretFile(filePath)
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatalf("wipeSecretFile did not remove %q", filePath)
	}

	// 5. Declining a secret request returns secret_request_declined cleanly.
	doneDecline := make(chan rpcOut, 1)
	go func() {
		r, rawText := callRPC("tools/call", map[string]any{
			"name": requestSecretTool,
			"arguments": map[string]any{
				"label":  "Optional deploy token",
				"reason": "Testing decline flow",
			},
		})
		doneDecline <- rpcOut{r, rawText}
	}()
	var declineID string
	select {
	case declineID = <-waitedIDs:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for decline secret request approval")
	}
	if code, _, raw := console(adminToken, tenantID, "POST", "/v1/m/governance/approvals/"+declineID+"/decisions", map[string]any{
		"decision": "reject",
		"note":     "Not needed right now",
	}); code != http.StatusOK {
		t.Fatalf("reject secret request = %d %s", code, raw)
	}
	declineOut := <-doneDecline
	if !strings.Contains(declineOut.raw, "secret_request_declined") {
		t.Fatalf("declined secret request = %s, want secret_request_declined", declineOut.raw)
	}

	// 6. Confined session file staging + session-exit cleanup (EDITIONS.md X1):
	// When fileDir is empty and the live session has a private TMPDIR inside its mount
	// namespace, delivery="file" stages inside <runTmp>/olivares-sreq/ with 0400 perms,
	// and CleanupRun wipes both the file and unconsumed SecretStore/vault entries.
	runTmp := t.TempDir()
	eng.secretRequests.fileDir = ""
	eng.secretRequests.runTempDir = func(tn model.TenantID, rr string) string {
		if tn == tenant && rr == run {
			return runTmp
		}
		return ""
	}
	const confinedPIN = "739104"
	doneConfined := make(chan rpcOut, 1)
	go func() {
		r, rawText := callRPC("tools/call", map[string]any{
			"name": requestSecretTool,
			"arguments": map[string]any{
				"label":    "Confined pairing code",
				"reason":   "Pair confined session tool",
				"delivery": "file",
			},
		})
		doneConfined <- rpcOut{r, rawText}
	}()
	var confinedID string
	select {
	case confinedID = <-waitedIDs:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for confined file secret request")
	}
	if code, _, raw := console(adminToken, tenantID, "POST", "/v1/m/governance/approvals/"+confinedID+"/decisions", map[string]any{
		"decision":     "approve",
		"secret_value": confinedPIN,
	}); code != http.StatusOK {
		t.Fatalf("approve confined file secret = %d %s", code, raw)
	}
	confinedOut := <-doneConfined
	var confinedEnv map[string]any
	confinedRes, _ := confinedOut.resp["result"].(map[string]any)
	confinedContent, _ := confinedRes["content"].([]any)
	if err := json.Unmarshal([]byte(confinedContent[0].(map[string]any)["text"].(string)), &confinedEnv); err != nil {
		t.Fatal(err)
	}
	confinedBody, _ := confinedEnv["body"].(map[string]any)
	confinedPath, _ := confinedBody["file_path"].(string)
	wantPrefix := filepath.Join(runTmp, "olivares-sreq") + string(filepath.Separator)
	if !strings.HasPrefix(confinedPath, wantPrefix) {
		t.Fatalf("confined file_path = %q, want under %q", confinedPath, wantPrefix)
	}
	if got, err := os.ReadFile(confinedPath); err != nil || string(got) != confinedPIN {
		t.Fatalf("read confined secret file: err=%v mismatch=%v", err, string(got) != confinedPIN)
	}

	// Also seal an unconsumed long secret_ref for the same run.
	const unconsumedSecret = "sk_unconsumed_ephemeral_token_20261201"
	doneUnconsumed := make(chan rpcOut, 1)
	go func() {
		r, rawText := callRPC("tools/call", map[string]any{
			"name": requestSecretTool,
			"arguments": map[string]any{
				"label":    "Unconsumed token",
				"reason":   "Verify session-exit deletion",
				"delivery": "secret_ref",
			},
		})
		doneUnconsumed <- rpcOut{r, rawText}
	}()
	var unconsumedID string
	select {
	case unconsumedID = <-waitedIDs:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for unconsumed secret request")
	}
	if code, _, raw := console(adminToken, tenantID, "POST", "/v1/m/governance/approvals/"+unconsumedID+"/decisions", map[string]any{
		"decision":     "approve",
		"secret_value": unconsumedSecret,
	}); code != http.StatusOK {
		t.Fatalf("approve unconsumed secret = %d %s", code, raw)
	}
	<-doneUnconsumed

	// Session ends -> CleanupRun wipes the staged file AND removes both remaining SecretStore entries.
	eng.secretRequests.CleanupRun(ctx, tenant, run)
	if _, err := os.Stat(confinedPath); !os.IsNotExist(err) {
		t.Fatalf("CleanupRun did not remove confined secret file %q (err=%v)", confinedPath, err)
	}
	if _, err := eng.secretStore.Resolve(ctx, tenant, "sreq/"+unconsumedID); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Fatalf("CleanupRun did not delete sreq/%s: err=%v", unconsumedID, err)
	}
	vaultName := auth.PersonalVaultPrefix + admin.UserID.String() + "/sreq_" + confinedID
	if _, err := eng.secretStore.Reveal(ctx, admin, tenant, vaultName); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Fatalf("CleanupRun did not delete %s: err=%v", vaultName, err)
	}

	// 7. Symlink escape defense: if a child replaces <runTmp>/olivares-sreq with a symlink
	// outside runTmp, staging refuses it rather than following the symlink.
	outside := t.TempDir()
	symlinkTmp := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(symlinkTmp, "olivares-sreq")); err != nil {
		t.Fatal(err)
	}
	eng.secretRequests.runTempDir = func(model.TenantID, string) string { return symlinkTmp }
	if _, _, _, err := eng.secretRequests.writeEphemeralSecretFileForRun(tenant, run, "escape-test", "secret-12345678"); err == nil {
		t.Fatal("expected symlink escape in runTempDir/olivares-sreq to be refused")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("symlink escape wrote outside directory: %v", entries)
	}
}
