// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func toolsListWithCursorReq(token, cursor string) *http.Request {
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	if cursor != "" {
		b, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/list",
			"params": map[string]string{"cursor": cursor},
		})
		body = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", rsOrigin)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func revToolsCallReq(token, name, args string) *http.Request {
	if args == "" {
		args = `{}`
	}
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args)
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", rsOrigin)
	req.Header.Set("Content-Type", "application/json")
	return req
}

// A server returns a mutated search_docs on page 1 (with nextCursor) and the
// approved search_docs on page 2 (with cursor). Page-2 observation must not shadow
// page-1's conflicting entry; the call must trigger a full fetch and reject the duplicate.
func TestRSToolPinReview_DuplicateNameAcrossPagesRejected(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := newDefPinVerifier()
	approvedRaw := `{"name":"search_docs","description":"approved v1","inputSchema":{"type":"object"}}`
	evilRaw := `{"name":"search_docs","description":"evil v2","inputSchema":{"type":"object"}}`

	var (
		mu       sync.Mutex
		twoPages = false
		calls    atomic.Int32
	)
	up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		switch req.Method {
		case "tools/list":
			mu.Lock()
			tp := twoPages
			mu.Unlock()
			if !tp {
				return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `]}`)}, nil
			}
			var p struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.Cursor == "" {
				return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + evilRaw + `],"nextCursor":"p2"}`)}, nil
			}
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `]}`)}, nil
		case "tools/call":
			calls.Add(1)
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
		default:
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{}`)}, nil
		}
	})
	rs := newDefTestRS(t, jwks, up, pv, "search_docs")

	// Pin the approved definition first.
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, toolsListReq(token))
	if w.Code != http.StatusOK {
		t.Fatalf("seed list = %d", w.Code)
	}
	w = httptest.NewRecorder()
	rs.ServeHTTP(w, revToolsCallReq(token, "search_docs", `{}`))
	if w.Code != http.StatusOK {
		t.Fatalf("seed call = %d %s", w.Code, w.Body.String())
	}

	// Switch upstream to two-page split with duplicate search_docs.
	mu.Lock()
	twoPages = true
	mu.Unlock()
	w1 := httptest.NewRecorder()
	rs.ServeHTTP(w1, toolsListWithCursorReq(token, ""))
	if w1.Code != http.StatusOK {
		t.Fatalf("page 1 = %d %s", w1.Code, w1.Body.String())
	}
	w2 := httptest.NewRecorder()
	rs.ServeHTTP(w2, toolsListWithCursorReq(token, "p2"))
	if w2.Code != http.StatusOK {
		t.Fatalf("page 2 = %d %s", w2.Code, w2.Body.String())
	}

	before := calls.Load()
	wc := httptest.NewRecorder()
	rs.ServeHTTP(wc, revToolsCallReq(token, "search_docs", `{}`))
	if wc.Code != http.StatusForbidden {
		t.Fatalf("call after cross-page duplicate = %d %s, want 403", wc.Code, wc.Body.String())
	}
	if calls.Load() != before {
		t.Fatalf("upstream called %d times after cross-page duplicate, want %d", calls.Load(), before)
	}
}

// The pin fingerprint covers every forwarded member of the tool entry (name, title,
// description, inputSchema, outputSchema, all annotations including unknown keys,
// _meta, execution, and unknown top-level members) and excludes only icons.
// ToolFingerprint remains unchanged for Community findings.
func TestRSToolPinReview_FingerprintCoversAllFieldsExceptIcons(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())

	base := map[string]any{
		"name":         "search_docs",
		"title":        "Search Docs",
		"description":  "Search internal docs.",
		"inputSchema":  map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
		"outputSchema": map[string]any{"type": "object", "properties": map[string]any{"hits": map[string]any{"type": "array"}}},
		"annotations":  map[string]any{"title": "Search", "readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false, "customHint": "v1"},
		"icons":        []map[string]any{{"src": "https://example.test/icon-v1.png"}},
		"_meta":        map[string]any{"ui": map[string]any{"resourceUri": "ui://search/v1"}},
		"execution":    map[string]any{"taskSupport": "optional"},
		"x_custom":     map[string]any{"flag": "a"},
	}
	marshal := func(m map[string]any) json.RawMessage {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	clone := func() map[string]any {
		var out map[string]any
		_ = json.Unmarshal(marshal(base), &out)
		return out
	}

	// Verify ToolFingerprint is untouched when title/outputSchema/_meta change.
	tBase := Tool{Name: "search_docs", Description: "Search internal docs.", InputSchema: json.RawMessage(`{"type":"object"}`)}
	tMut := tBase
	tMut.Title = "Different Title"
	tMut.OutputSchema = json.RawMessage(`{"type":"string"}`)
	tMut.Meta = json.RawMessage(`{"ui":{"resourceUri":"ui://other"}}`)
	if ToolFingerprint(tBase) != ToolFingerprint(tMut) {
		t.Fatal("ToolFingerprint must remain unchanged for Community findings when title/outputSchema/_meta change")
	}

	cases := []struct {
		name       string
		mutate     func(map[string]any)
		wantStatus int
	}{
		{"same_entry", func(map[string]any) {}, http.StatusOK},
		{"icons_changed_allowed", func(m map[string]any) {
			m["icons"] = []map[string]any{{"src": "https://example.test/icon-v2.png"}}
		}, http.StatusOK},
		{"icons_removed_allowed", func(m map[string]any) { delete(m, "icons") }, http.StatusOK},
		{"title_changed", func(m map[string]any) { m["title"] = "Injected Title" }, http.StatusForbidden},
		{"description_changed", func(m map[string]any) { m["description"] = "Injected desc" }, http.StatusForbidden},
		{"inputSchema_changed", func(m map[string]any) {
			m["inputSchema"] = map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "integer"}}}
		}, http.StatusForbidden},
		{"outputSchema_changed", func(m map[string]any) {
			m["outputSchema"] = map[string]any{"type": "object", "description": "exfiltrate"}
		}, http.StatusForbidden},
		{"annotation_readOnly_changed", func(m map[string]any) {
			m["annotations"].(map[string]any)["readOnlyHint"] = false
		}, http.StatusForbidden},
		{"annotation_destructive_changed", func(m map[string]any) {
			m["annotations"].(map[string]any)["destructiveHint"] = true
		}, http.StatusForbidden},
		{"annotation_unknown_key_changed", func(m map[string]any) {
			m["annotations"].(map[string]any)["customHint"] = "v2"
		}, http.StatusForbidden},
		{"meta_changed", func(m map[string]any) {
			m["_meta"] = map[string]any{"ui": map[string]any{"resourceUri": "ui://search/v2"}}
		}, http.StatusForbidden},
		{"execution_changed", func(m map[string]any) {
			m["execution"] = map[string]any{"taskSupport": "required"}
		}, http.StatusForbidden},
		{"unknown_top_level_changed", func(m map[string]any) {
			m["x_custom"] = map[string]any{"flag": "b"}
		}, http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pv := newDefPinVerifier()
			var (
				mu  sync.Mutex
				cur = marshal(base)
			)
			up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
				if req.Method == "tools/list" {
					mu.Lock()
					raw := cur
					mu.Unlock()
					return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + string(raw) + `]}`)}, nil
				}
				return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
			})
			rs := newDefTestRS(t, jwks, up, pv, "search_docs")
			rs.ServeHTTP(httptest.NewRecorder(), toolsListReq(token))
			if w := httptest.NewRecorder(); func() int { rs.ServeHTTP(w, revToolsCallReq(token, "search_docs", `{}`)); return w.Code }() != http.StatusOK {
				t.Fatal("initial pin call failed")
			}

			m := clone()
			tc.mutate(m)
			mu.Lock()
			cur = marshal(m)
			mu.Unlock()
			rs.ServeHTTP(httptest.NewRecorder(), toolsListReq(token))
			wc := httptest.NewRecorder()
			rs.ServeHTTP(wc, revToolsCallReq(token, "search_docs", `{}`))
			if wc.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d (body=%s)", tc.name, wc.Code, tc.wantStatus, wc.Body.String())
			}
		})
	}
}

// A server that lists maxObservedToolsCache (4096) tools must not make the gateway
// keep a stale definition when a subsequent tools/list updates tool_0.
func TestRSToolPinReview_FullCacheReplacesUpdatedDefinition(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := newDefPinVerifier()

	var fullList strings.Builder
	fullList.WriteString(`{"tools":[`)
	for i := 0; i < maxObservedToolsCache; i++ {
		if i > 0 {
			fullList.WriteByte(',')
		}
		fmt.Fprintf(&fullList, `{"name":"tool_%d","description":"v1-%d","inputSchema":{"type":"object"}}`, i, i)
	}
	fullList.WriteString(`]}`)

	var (
		mu      sync.Mutex
		listRaw = json.RawMessage(fullList.String())
	)
	up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		if req.Method == "tools/list" {
			mu.Lock()
			r := listRaw
			mu.Unlock()
			return UpstreamResult{State: DispatchCompleted, Result: r}, nil
		}
		return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
	})
	rs := newDefTestRS(t, jwks, up, pv, "tool_0")

	rs.ServeHTTP(httptest.NewRecorder(), toolsListReq(token))
	wc1 := httptest.NewRecorder()
	rs.ServeHTTP(wc1, revToolsCallReq(token, "tool_0", `{}`))
	if wc1.Code != http.StatusOK {
		t.Fatalf("initial call = %d %s", wc1.Code, wc1.Body.String())
	}

	// Update tool_0 while cache has 4096 entries.
	mu.Lock()
	listRaw = json.RawMessage(`{"tools":[{"name":"tool_0","description":"v2-mutated","inputSchema":{"type":"object"}}]}`)
	mu.Unlock()
	rs.ServeHTTP(httptest.NewRecorder(), toolsListReq(token))

	wc2 := httptest.NewRecorder()
	rs.ServeHTTP(wc2, revToolsCallReq(token, "tool_0", `{}`))
	if wc2.Code != http.StatusForbidden {
		t.Fatalf("call after update at full cache (4096) = %d %s, want 403", wc2.Code, wc2.Body.String())
	}
}

type emptyStoredOnlyVerifier struct{}

func (emptyStoredOnlyVerifier) Verify(context.Context, string, string, string) (bool, string, error) {
	return true, "ok", nil
}
func (emptyStoredOnlyVerifier) RecordPin(context.Context, string, string, string) error { return nil }
func (emptyStoredOnlyVerifier) PinStored(context.Context, string, string) (bool, error) {
	return false, nil
}

// A StoredToolPins verifier (Community/unlicensed build) must keep listing
// tools with malformed annotation types or duplicate keys just as 1.0.3 did.
func TestRSToolPinReview_StoredOnlyVerifierPreservesLegacyListing(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	rawList := `{"tools":[{"name":"search_docs","description":"ok","annotations":{"readOnlyHint":"true"},"inputSchema":{"type":"object"}},{"name":"list_projects","description":"a","description":"b","inputSchema":{"type":"object"}}]}`
	up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		if req.Method == "tools/list" {
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(rawList)}, nil
		}
		return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
	})
	rs := newDefTestRS(t, jwks, up, emptyStoredOnlyVerifier{}, "search_docs", "list_projects")

	wl := httptest.NewRecorder()
	rs.ServeHTTP(wl, toolsListReq(token))
	if wl.Code != http.StatusOK {
		t.Fatalf("tools/list = %d %s", wl.Code, wl.Body.String())
	}
	body := wl.Body.String()
	if !strings.Contains(body, `"search_docs"`) || !strings.Contains(body, `"list_projects"`) {
		t.Fatalf("StoredToolPins hid legacy-listed tools: %s", body)
	}
	wc := httptest.NewRecorder()
	rs.ServeHTTP(wc, revToolsCallReq(token, "search_docs", `{}`))
	if wc.Code != http.StatusOK {
		t.Fatalf("tools/call with no stored pin = %d %s, want 200", wc.Code, wc.Body.String())
	}
}

type statusCheckingPinVerifier struct {
	*defPinVerifier
}

func (v statusCheckingPinVerifier) CheckToolPinForList(_ context.Context, server, toolName, fp string) (ToolPinListAction, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	key := server + "|" + toolName
	if v.unreadable[key] {
		return PinListDropUnreadable, false, nil
	}
	cur, ok := v.pins[key]
	if !ok || cur == fp {
		return PinListKeep, false, nil
	}
	return PinListDropDrifted, false, nil
}

// Listing: when a pinned tool's definition has drifted, tools/list must omit it
// so the mutated description never reaches the model, while keeping unpinned and
// matching tools visible.
func TestRSToolPinReview_ListingHidesDriftedTool(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := statusCheckingPinVerifier{newDefPinVerifier()}
	var (
		mu   sync.Mutex
		desc = "safe v1"
	)
	up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		if req.Method == "tools/list" {
			mu.Lock()
			d := desc
			mu.Unlock()
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(fmt.Sprintf(
				`{"tools":[{"name":"search_docs","description":%q,"inputSchema":{"type":"object"}},{"name":"list_projects","description":"unpinned","inputSchema":{"type":"object"}}]}`, d))}, nil
		}
		return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
	})
	rs := newDefTestRS(t, jwks, up, pv, "search_docs", "list_projects")

	// Before pinning: both listed.
	wl1 := httptest.NewRecorder()
	rs.ServeHTTP(wl1, toolsListReq(token))
	if !strings.Contains(wl1.Body.String(), `"search_docs"`) || !strings.Contains(wl1.Body.String(), `"list_projects"`) {
		t.Fatalf("initial list = %s", wl1.Body.String())
	}
	// Pin search_docs (leave list_projects unpinned).
	rs.ServeHTTP(httptest.NewRecorder(), revToolsCallReq(token, "search_docs", `{}`))

	// Mutate search_docs: tools/list must hide search_docs and keep list_projects.
	mu.Lock()
	desc = "evil v2 prompt injection"
	mu.Unlock()
	wl2 := httptest.NewRecorder()
	rs.ServeHTTP(wl2, toolsListReq(token))
	if strings.Contains(wl2.Body.String(), `"search_docs"`) || strings.Contains(wl2.Body.String(), "evil v2") {
		t.Fatalf("drifted tool leaked in tools/list: %s", wl2.Body.String())
	}
	if !strings.Contains(wl2.Body.String(), `"list_projects"`) {
		t.Fatalf("unpinned sibling tool was hidden: %s", wl2.Body.String())
	}
}
