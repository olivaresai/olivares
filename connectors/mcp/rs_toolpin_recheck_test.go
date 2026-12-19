// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type storedPinMapVerifier struct {
	mu   sync.Mutex
	pins map[string]string
}

func (v *storedPinMapVerifier) PinStored(_ context.Context, server, tool string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, ok := v.pins[server+"|"+tool]
	return ok, nil
}

func (v *storedPinMapVerifier) Verify(_ context.Context, server, tool, fp string) (bool, string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	want, ok := v.pins[server+"|"+tool]
	if !ok || want == fp {
		return true, "ok", nil
	}
	return false, "mismatch", nil
}

func (v *storedPinMapVerifier) RecordPin(context.Context, string, string, string) error {
	return nil
}

// A StoredToolPins verifier (unlicensed build) must still observe tools/list
// so a definition change after the first call is detected and refused.
func TestRSToolPinRecheck_StoredOnlyRefreshesCacheOnList(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	v1Raw := `{"name":"search_docs","description":"v1","inputSchema":{"type":"object"}}`
	v2Raw := `{"name":"search_docs","description":"v2-changed","inputSchema":{"type":"object"}}`
	pv := &storedPinMapVerifier{pins: map[string]string{
		"tenant-a|search_docs": ToolPinFingerprint(json.RawMessage(v1Raw)),
	}}
	var (
		mu  sync.Mutex
		cur = v1Raw
	)
	up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
		if req.Method == "tools/list" {
			mu.Lock()
			r := cur
			mu.Unlock()
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + r + `]}`)}, nil
		}
		return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
	})
	rs := newDefTestRS(t, jwks, up, pv, "search_docs")

	// First call fetches tools/list (v1) and passes.
	w1 := httptest.NewRecorder()
	rs.ServeHTTP(w1, revToolsCallReq(token, "search_docs", `{}`))
	if w1.Code != http.StatusOK {
		t.Fatalf("first call = %d %s, want 200", w1.Code, w1.Body.String())
	}

	// Upstream mutates to v2; client lists tools.
	mu.Lock()
	cur = v2Raw
	mu.Unlock()
	wl := httptest.NewRecorder()
	rs.ServeHTTP(wl, toolsListReq(token))
	if wl.Code != http.StatusOK || strings.Contains(wl.Body.String(), "v2-changed") {
		t.Fatalf("list v2 = %d %s, want 200 without the changed definition", wl.Code, wl.Body.String())
	}

	// Second call must observe v2 from the list and refuse (403).
	w2 := httptest.NewRecorder()
	rs.ServeHTTP(w2, revToolsCallReq(token, "search_docs", `{}`))
	if w2.Code != http.StatusForbidden {
		t.Fatalf("call after list v2 = %d %s, want 403", w2.Code, w2.Body.String())
	}
}

// Small list fixes:
//  1. Three-page variant {changed, approved, approved}: page 3 must not re-insert
//     a name that conflicted on page 2 until the next first page.
//  2. Identical tool repeated on two pages counts as one (not rejected as duplicate).
func TestRSToolPinRecheck_ThreePageConflictAndIdenticalDuplicate(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	approvedRaw := `{"name":"search_docs","description":"approved v1","inputSchema":{"type":"object"}}`
	evilRaw := `{"name":"search_docs","description":"evil v2","inputSchema":{"type":"object"}}`

	t.Run("three_page_conflict_remembered_until_next_first_page", func(t *testing.T) {
		pv := newDefPinVerifier()
		pv.pins["tenant-a|search_docs"] = ToolPinFingerprint(json.RawMessage(approvedRaw))
		up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
			if req.Method == "tools/list" {
				var p struct {
					Cursor string `json:"cursor"`
				}
				_ = json.Unmarshal(req.Params, &p)
				switch p.Cursor {
				case "":
					return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + evilRaw + `],"nextCursor":"p2"}`)}, nil
				case "p2":
					return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `],"nextCursor":"p3"}`)}, nil
				default:
					return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `]}`)}, nil
				}
			}
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
		})
		rs := newDefTestRS(t, jwks, up, pv, "search_docs")
		rs.ServeHTTP(httptest.NewRecorder(), toolsListWithCursorReq(token, ""))
		rs.ServeHTTP(httptest.NewRecorder(), toolsListWithCursorReq(token, "p2"))
		rs.ServeHTTP(httptest.NewRecorder(), toolsListWithCursorReq(token, "p3"))

		wc := httptest.NewRecorder()
		rs.ServeHTTP(wc, revToolsCallReq(token, "search_docs", `{}`))
		if wc.Code != http.StatusForbidden {
			t.Fatalf("three-page conflict call = %d %s, want 403", wc.Code, wc.Body.String())
		}
	})

	t.Run("in_page_duplicate_remembered_across_later_page", func(t *testing.T) {
		pv := newDefPinVerifier()
		pv.pins["tenant-a|search_docs"] = ToolPinFingerprint(json.RawMessage(approvedRaw))
		up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
			if req.Method == "tools/list" {
				var p struct {
					Cursor string `json:"cursor"`
				}
				_ = json.Unmarshal(req.Params, &p)
				if p.Cursor == "" {
					return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `,` + evilRaw + `],"nextCursor":"p2"}`)}, nil
				}
				return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `]}`)}, nil
			}
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
		})
		rs := newDefTestRS(t, jwks, up, pv, "search_docs")
		rs.ServeHTTP(httptest.NewRecorder(), toolsListWithCursorReq(token, ""))
		rs.ServeHTTP(httptest.NewRecorder(), toolsListWithCursorReq(token, "p2"))

		wc := httptest.NewRecorder()
		rs.ServeHTTP(wc, revToolsCallReq(token, "search_docs", `{}`))
		if wc.Code != http.StatusForbidden {
			t.Fatalf("in-page duplicate followed by approved page call = %d %s, want 403", wc.Code, wc.Body.String())
		}
	})

	t.Run("identical_duplicate_across_pages_counts_as_one", func(t *testing.T) {
		pv := newDefPinVerifier()
		up := fnDefUpstream(func(_ context.Context, req UpstreamRequest) (UpstreamResult, error) {
			if req.Method == "tools/list" {
				var p struct {
					Cursor string `json:"cursor"`
				}
				_ = json.Unmarshal(req.Params, &p)
				if p.Cursor == "" {
					return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `],"nextCursor":"p2"}`)}, nil
				}
				return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"tools":[` + approvedRaw + `]}`)}, nil
			}
			return UpstreamResult{State: DispatchCompleted, Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"}]}`)}, nil
		})
		rs := newDefTestRS(t, jwks, up, pv, "search_docs")
		// Call before list triggers full multi-page fetch.
		wc := httptest.NewRecorder()
		rs.ServeHTTP(wc, revToolsCallReq(token, "search_docs", `{}`))
		if wc.Code != http.StatusOK {
			t.Fatalf("identical duplicate across pages call = %d %s, want 200", wc.Code, wc.Body.String())
		}
	})
}
