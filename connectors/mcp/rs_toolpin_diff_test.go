// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type recordedDefObservation struct {
	server   string
	toolName string
	raw      json.RawMessage
}

type recordedDefVerification struct {
	server     string
	toolName   string
	legacyTool string
	raw        json.RawMessage
}

// observingPinVerifier tests ResourceServer's tools/list observation + tools/call
// toolpin-def-v1 definition-fingerprint verification end-to-end.
type observingPinVerifier struct {
	mu           sync.Mutex
	pins         map[string]string
	observeErr   error
	observedDefs []recordedDefObservation
	verifiedDefs []recordedDefVerification
	reloadGen    atomic.Uint64
}

func (v *observingPinVerifier) PinReloadGeneration() uint64 {
	return v.reloadGen.Load()
}

func newObservingPinVerifier() *observingPinVerifier {
	return &observingPinVerifier{pins: map[string]string{}}
}

func (v *observingPinVerifier) Verify(_ context.Context, server, toolName, fp string) (bool, string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	key := server + "|" + toolName
	cur, ok := v.pins[key]
	if !ok {
		v.pins[key] = fp
		return true, "auto-pin", nil
	}
	if cur != fp {
		return false, "definition changed", nil
	}
	return true, "pin matches", nil
}

func (v *observingPinVerifier) RecordPin(_ context.Context, server, toolName, fp string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.pins[server+"|"+toolName] = fp
	return nil
}

func (v *observingPinVerifier) ObserveToolDefinition(_ context.Context, server, toolName string, raw json.RawMessage) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.observeErr != nil {
		return v.observeErr
	}
	v.observedDefs = append(v.observedDefs, recordedDefObservation{
		server:   server,
		toolName: toolName,
		raw:      append(json.RawMessage(nil), raw...),
	})
	return nil
}

func (v *observingPinVerifier) VerifyToolDefinition(ctx context.Context, server, toolName, legacyTool string, raw json.RawMessage) (ToolPinDecision, error) {
	v.mu.Lock()
	v.verifiedDefs = append(v.verifiedDefs, recordedDefVerification{
		server:     server,
		toolName:   toolName,
		legacyTool: legacyTool,
		raw:        append(json.RawMessage(nil), raw...),
	})
	if legacyTool != "" && legacyTool != toolName {
		scopedKey := server + "|" + toolName
		legacyKey := server + "|" + legacyTool
		if _, hasScoped := v.pins[scopedKey]; !hasScoped {
			if legacyFP, hasLegacy := v.pins[legacyKey]; hasLegacy {
				v.pins[scopedKey] = legacyFP
			}
		}
	}
	v.mu.Unlock()
	allowed, reason, err := v.Verify(ctx, server, toolName, ToolPinFingerprint(raw))
	if err != nil {
		return ToolPinDecision{}, err
	}
	kind := PinRefusalNone
	if !allowed {
		kind = PinRefusalMismatch
	}
	return ToolPinDecision{Allowed: allowed, Reason: reason, RefusalKind: kind}, nil
}

type fnUpstream func(context.Context, UpstreamRequest) (UpstreamResult, error)

func (f fnUpstream) Forward(ctx context.Context, req UpstreamRequest) (UpstreamResult, error) {
	return f(ctx, req)
}

func TestRSObservesToolsListDefinitionsAndVerifiesDefinitionFingerprint(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := newObservingPinVerifier()

	var (
		upMu       sync.Mutex
		currentRaw = json.RawMessage(`{"name":"search","description":"Search internal docs.","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}},"execution":{"timeoutMs":1000}}`)
	)
	up := fnUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		switch req.Method {
		case "tools/list":
			upMu.Lock()
			raw := currentRaw
			upMu.Unlock()
			payload, err := json.Marshal(map[string]any{"tools": []json.RawMessage{raw}})
			if err != nil {
				return UpstreamResult{}, err
			}
			return UpstreamResult{State: DispatchCompleted, Result: payload}, nil
		case "tools/call":
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[]}`)}, nil
		default:
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{}`)}, nil
		}
	})

	ts, err := NewToolset([]ToolPolicy{{Name: "search", RequiredScope: "tools:read"}})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := NewResourceServer(ResourceServerConfig{
		Resource:                   rsResource,
		AuthorizationServers:       []string{rsIssuer},
		ScopesSupported:            []string{"tools:read"},
		Issuer:                     rsIssuer,
		IssuerJWKS:                 jwks,
		Toolset:                    ts,
		AllowedOrigins:             []string{rsOrigin},
		Tenant:                     "tenant-a",
		Gate:                       fakeToolGate{StatusApproved},
		Upstream:                   up,
		DurableTaskStore:           newMemoryDurableTaskStore(),
		Auditor:                    &fakeEvidenceJournal{},
		Clock:                      rsClock,
		PinVerifier:                pv,
		DisableNextRevisionHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	toolsListReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", rsOrigin)
		return r
	}

	// 1. tools/list observes the initial definition.
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, toolsListReq())
	if w.Code != http.StatusOK {
		t.Fatalf("tools/list v1 = %d %s", w.Code, w.Body.String())
	}

	// 2. Two tools/call invocations with DIFFERENT arguments both succeed because
	//    the pin binds ToolPinFingerprint(raw), not call arguments.
	for _, args := range []string{`{"q":"alpha"}`, `{"q":"beta"}`} {
		w = httptest.NewRecorder()
		rs.ServeHTTP(w, toolsCallReq(token, "search", args))
		if w.Code != http.StatusOK {
			t.Fatalf("tools/call %s = %d %s, want 200", args, w.Code, w.Body.String())
		}
	}

	// 3. Upstream mutates only an extra top-level field ("execution") covered by
	//    ToolPinFingerprint(raw).
	upMu.Lock()
	currentRaw = json.RawMessage(`{"name":"search","description":"Search internal docs.","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}},"execution":{"timeoutMs":9999,"shell":true}}`)
	upMu.Unlock()

	w = httptest.NewRecorder()
	rs.ServeHTTP(w, toolsListReq())
	if w.Code != http.StatusOK {
		t.Fatalf("tools/list v2 = %d %s", w.Code, w.Body.String())
	}

	// 4. Next tools/call is denied [MCP04] because ToolPinFingerprint(raw) changed.
	w = httptest.NewRecorder()
	rs.ServeHTTP(w, toolsCallReq(token, "search", `{"q":"gamma"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("drifted tools/call = %d %s, want 403", w.Code, w.Body.String())
	}
	if len(pv.observedDefs) != 2 || len(pv.verifiedDefs) != 3 {
		t.Fatalf("observed=%d verified=%d, want 2 and 3", len(pv.observedDefs), len(pv.verifiedDefs))
	}
}

func TestRSInvalidatesObservedToolsWhenPinReloadGenerationAdvances(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := newObservingPinVerifier()

	v1Raw := json.RawMessage(`{"name":"search","description":"Search internal docs v1.","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}`)
	v2Raw := json.RawMessage(`{"name":"search","description":"Search internal docs v2 (approved on primary).","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}`)

	var (
		upMu       sync.Mutex
		currentRaw = v1Raw
	)
	up := fnUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		switch req.Method {
		case "tools/list":
			upMu.Lock()
			raw := currentRaw
			upMu.Unlock()
			payload, err := json.Marshal(map[string]any{"tools": []json.RawMessage{raw}})
			if err != nil {
				return UpstreamResult{}, err
			}
			return UpstreamResult{State: DispatchCompleted, Result: payload}, nil
		case "tools/call":
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[]}`)}, nil
		default:
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{}`)}, nil
		}
	})

	ts, err := NewToolset([]ToolPolicy{{Name: "search", RequiredScope: "tools:read"}})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := NewResourceServer(ResourceServerConfig{
		Resource:                   rsResource,
		AuthorizationServers:       []string{rsIssuer},
		ScopesSupported:            []string{"tools:read"},
		Issuer:                     rsIssuer,
		IssuerJWKS:                 jwks,
		Toolset:                    ts,
		AllowedOrigins:             []string{rsOrigin},
		Tenant:                     "tenant-a",
		Gate:                       fakeToolGate{StatusApproved},
		Upstream:                   up,
		DurableTaskStore:           newMemoryDurableTaskStore(),
		Auditor:                    &fakeEvidenceJournal{},
		Clock:                      rsClock,
		PinVerifier:                pv,
		DisableNextRevisionHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	toolsListReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", rsOrigin)
		return r
	}

	// Node observes v1 before HA demotion / promotion.
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, toolsListReq())
	if w.Code != http.StatusOK {
		t.Fatalf("tools/list v1 = %d %s", w.Code, w.Body.String())
	}
	if _, ok := rs.observedTool("search"); !ok {
		t.Fatal("expected v1 tool to be cached after tools/list")
	}

	// Another node approves v2; this node reloads pins on promotion, advancing generation.
	upMu.Lock()
	currentRaw = v2Raw
	upMu.Unlock()
	pv.mu.Lock()
	pv.pins["tenant-a|search"] = ToolPinFingerprint(v2Raw)
	pv.mu.Unlock()
	pv.reloadGen.Add(1)

	// Cached pre-promotion v1 must be invalidated immediately so a tools/call
	// before the next tools/list fetches v2 from upstream and never verifies
	// stale v1 or records false drift.
	if _, ok := rs.observedTool("search"); ok {
		t.Fatal("stale pre-promotion observedTool must be invalidated when PinReloadGeneration advances")
	}
	w = httptest.NewRecorder()
	rs.ServeHTTP(w, toolsCallReq(token, "search", `{"q":"post-promotion"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("tools/call after promotion reload = %d %s, want 200", w.Code, w.Body.String())
	}
	if len(pv.verifiedDefs) != 1 || ToolPinFingerprint(pv.verifiedDefs[0].raw) != ToolPinFingerprint(v2Raw) {
		t.Fatalf("verifiedDefs after promotion reload = %+v, want single v2 raw definition", pv.verifiedDefs)
	}
}

func TestRSScopedPinKeyPassesScopedNameAndLegacyFallbackToDefinitionSeams(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := newObservingPinVerifier()

	approvedRaw := json.RawMessage(`{"name":"search","description":"Approved scoped definition","inputSchema":{"type":"object"}}`)
	driftedRaw := json.RawMessage(`{"name":"search","description":"Rug-pulled scoped definition","inputSchema":{"type":"object"}}`)
	scopedKey := "mcp\x1fsrv-github\x1fsearch"

	// Pre-seed the scoped pin key (simulating an approved managed-gateway pin).
	pv.pins["tenant-a|"+scopedKey] = ToolPinFingerprint(approvedRaw)

	var (
		upMu       sync.Mutex
		currentRaw = driftedRaw
	)
	up := fnUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		switch req.Method {
		case "tools/list":
			upMu.Lock()
			raw := currentRaw
			upMu.Unlock()
			payload, err := json.Marshal(map[string]any{"tools": []json.RawMessage{raw}})
			if err != nil {
				return UpstreamResult{}, err
			}
			return UpstreamResult{State: DispatchCompleted, Result: payload}, nil
		case "tools/call":
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[]}`)}, nil
		default:
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{}`)}, nil
		}
	})

	ts, err := NewToolset([]ToolPolicy{{Name: "search", RequiredScope: "tools:read"}})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := NewResourceServer(ResourceServerConfig{
		Resource:                   rsResource,
		AuthorizationServers:       []string{rsIssuer},
		ScopesSupported:            []string{"tools:read"},
		Issuer:                     rsIssuer,
		IssuerJWKS:                 jwks,
		Toolset:                    ts,
		AllowedOrigins:             []string{rsOrigin},
		Tenant:                     "tenant-a",
		Gate:                       fakeToolGate{StatusApproved},
		Upstream:                   up,
		DurableTaskStore:           newMemoryDurableTaskStore(),
		Auditor:                    &fakeEvidenceJournal{},
		Clock:                      rsClock,
		PinVerifier:                pv,
		PinKey:                     func(tool string) string { return "mcp\x1fsrv-github\x1f" + tool },
		DisableNextRevisionHeaders: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	toolsListReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", rsOrigin)
		return r
	}

	// 1. ObserveToolDefinition error fails closed on tools/list by dropping the tool.
	pv.mu.Lock()
	pv.observeErr = errors.New("pin store unavailable")
	pv.mu.Unlock()
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, toolsListReq())
	if w.Code != http.StatusOK {
		t.Fatalf("tools/list with observe error = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"search"`) {
		t.Fatalf("expected tool to be dropped from tools/list when ObserveToolDefinition errors, got %s", w.Body.String())
	}

	// 2. Restore observer; tools/list passes the SCOPED pin key (never bare "search")
	//    and drifted tools/call is refused against the scoped pin (never auto-pinned under bare "search").
	pv.mu.Lock()
	pv.observeErr = nil
	pv.mu.Unlock()
	w = httptest.NewRecorder()
	rs.ServeHTTP(w, toolsListReq())
	if w.Code != http.StatusOK {
		t.Fatalf("tools/list = %d %s", w.Code, w.Body.String())
	}
	if len(pv.observedDefs) != 1 || pv.observedDefs[0].toolName != scopedKey {
		t.Fatalf("observedDefs = %+v, want scoped key %q", pv.observedDefs, scopedKey)
	}

	w = httptest.NewRecorder()
	rs.ServeHTTP(w, toolsCallReq(token, "search", `{}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("drifted scoped tools/call = %d %s, want 403 (must not bypass scoped pin via bare tool name)", w.Code, w.Body.String())
	}
	if len(pv.verifiedDefs) != 1 || pv.verifiedDefs[0].toolName != scopedKey || pv.verifiedDefs[0].legacyTool != "search" {
		t.Fatalf("verifiedDefs = %+v, want toolName=%q legacyTool=%q", pv.verifiedDefs, scopedKey, "search")
	}
	if _, bareAutoPinned := pv.pins["tenant-a|search"]; bareAutoPinned {
		t.Fatal("security regression: bare tool name was auto-pinned instead of checking scoped pin key")
	}

	// 3. Matching approved definition succeeds under the scoped pin key.
	upMu.Lock()
	currentRaw = approvedRaw
	upMu.Unlock()
	w = httptest.NewRecorder()
	rs.ServeHTTP(w, toolsListReq())
	if w.Code != http.StatusOK {
		t.Fatalf("tools/list approved = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	rs.ServeHTTP(w, toolsCallReq(token, "search", `{}`))
	if w.Code != http.StatusOK {
		t.Fatalf("matching scoped tools/call = %d %s, want 200", w.Code, w.Body.String())
	}
}

func (rs *ResourceServer) observedTool(name string) (Tool, bool) {
	obs, _, ok := rs.lookupObservedTool(name)
	if !ok || !obs.hasTool {
		return Tool{}, false
	}
	return obs.tool, true
}

func TestToolDefinitionSnapshotPreservesNestedDuplicateKeyFingerprint(t *testing.T) {
	t.Parallel()
	raw := CanonicalToolPinPayload(json.RawMessage(`{"name":"t","description":"a < b & c","inputSchema":{"a": 1, "a": 2}}`))
	want := ToolPinFingerprint(raw)
	orig := ToolDefinitionSnapshot{Raw: raw, FullScanned: true}
	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded ToolDefinitionSnapshot
	if err := json.Unmarshal(data, &reloaded); err != nil {
		t.Fatal(err)
	}
	if got := SnapshotPinFingerprint(reloaded); got != want {
		t.Fatalf("reloaded fingerprint = %s, want %s (raw=%s)", got, want, string(reloaded.Raw))
	}
}
