// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package olivares

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestListPagesEdgeCases(t *testing.T) {
	t.Run("forwards query and tenant options on every page without mutating caller opts", func(t *testing.T) {
		var seenCursors, seenFilters, seenTenants []string
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenCursors = append(seenCursors, r.URL.Query().Get("cursor"))
			seenFilters = append(seenFilters, r.URL.Query().Get("status"))
			seenTenants = append(seenTenants, r.Header.Get("X-Olivares-Tenant"))
			switch r.URL.Query().Get("cursor") {
			case "":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items":    []any{map[string]any{"id": "1"}},
					"cursor":   "next-1",
					"has_more": true,
				})
			case "next-1":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items":    []any{map[string]any{"id": "2"}},
					"cursor":   "next-2",
					"has_more": true,
				})
			case "next-2":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items":    []any{map[string]any{"id": "3"}},
					"has_more": false,
				})
			default:
				t.Errorf("unexpected cursor %q", r.URL.Query().Get("cursor"))
			}
		}), WithTenant("default-tenant"))

		opts := []RequestOption{Query("status", "active"), Tenant("page-tenant")}
		var ids []string
		for item, err := range c.ListPages(context.Background(), "/v1/items", opts...) {
			if err != nil {
				t.Fatalf("ListPages() error = %v", err)
			}
			ids = append(ids, item["id"].(string))
		}
		if strings.Join(ids, ",") != "1,2,3" {
			t.Errorf("ids = %v, want [1 2 3]", ids)
		}
		if strings.Join(seenCursors, ",") != ",next-1,next-2" {
			t.Errorf("cursors = %v, want ['', 'next-1', 'next-2']", seenCursors)
		}
		if strings.Join(seenFilters, ",") != "active,active,active" {
			t.Errorf("status filters = %v, want active on every page", seenFilters)
		}
		if strings.Join(seenTenants, ",") != "page-tenant,page-tenant,page-tenant" {
			t.Errorf("tenants = %v, want page-tenant on every page", seenTenants)
		}
		if len(opts) != 2 {
			t.Errorf("caller opts slice length mutated to %d", len(opts))
		}
	})

	t.Run("empty collection yields zero items", func(t *testing.T) {
		var calls atomic.Int32
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":    []any{},
				"has_more": false,
			})
		}))
		count := 0
		for _, err := range c.ListPages(context.Background(), "/v1/items") {
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			count++
		}
		if count != 0 || calls.Load() != 1 {
			t.Errorf("count=%d calls=%d, want 0 items and 1 call", count, calls.Load())
		}
	})

	t.Run("has_more true with empty cursor terminates cleanly", func(t *testing.T) {
		var calls atomic.Int32
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":    []any{map[string]any{"id": "only"}},
				"cursor":   "",
				"has_more": true,
			})
		}))
		var ids []string
		for item, err := range c.ListPages(context.Background(), "/v1/items") {
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			ids = append(ids, item["id"].(string))
		}
		if len(ids) != 1 || ids[0] != "only" || calls.Load() != 1 {
			t.Errorf("ids=%v calls=%d, want [only] and 1 call", ids, calls.Load())
		}
	})

	t.Run("mid-stream error yields first page then surfaces APIError", func(t *testing.T) {
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("cursor") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items":    []any{map[string]any{"id": "p1"}},
					"cursor":   "c2",
					"has_more": true,
				})
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"scope revoked"}}`))
		}))
		var ids []string
		var gotErr error
		for item, err := range c.ListPages(context.Background(), "/v1/items") {
			if err != nil {
				gotErr = err
				break
			}
			ids = append(ids, item["id"].(string))
		}
		if len(ids) != 1 || ids[0] != "p1" {
			t.Errorf("ids = %v, want [p1]", ids)
		}
		var ae *APIError
		if !errors.As(gotErr, &ae) || ae.Status != http.StatusForbidden || ae.Code != "forbidden" {
			t.Fatalf("err = %v, want 403 forbidden *APIError", gotErr)
		}
	})

	t.Run("early break stops fetching subsequent pages", func(t *testing.T) {
		var calls atomic.Int32
		c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":    []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}},
				"cursor":   "c2",
				"has_more": true,
			})
		}))
		var first string
		for item, err := range c.ListPages(context.Background(), "/v1/items") {
			if err != nil {
				t.Fatal(err)
			}
			first = item["id"].(string)
			break
		}
		if first != "a" || calls.Load() != 1 {
			t.Errorf("first=%q calls=%d, want a and 1 call", first, calls.Load())
		}
	})
}

func TestDeprecationLinkParsing(t *testing.T) {
	cases := []struct {
		name  string
		links []string
		want  string
	}{
		{name: "nil slice", links: nil, want: ""},
		{name: "unrelated rel only", links: []string{`<https://docs.example/next>; rel="next"`}, want: ""},
		{name: "single deprecation link", links: []string{`<https://docs.example/migrate>; rel="deprecation"`}, want: "https://docs.example/migrate"},
		{name: "second header matches", links: []string{
			`<https://docs.example/sunset>; rel="sunset"`,
			`<https://docs.example/guide>; rel="deprecation"`,
		}, want: "https://docs.example/guide"},
		{name: "coalesced comma-separated", links: []string{
			`<https://docs.example/a>; rel="preload", <https://docs.example/b>; rel="deprecation"`,
		}, want: "https://docs.example/b"},
		{name: "missing angle brackets", links: []string{`https://docs.example/guide; rel="deprecation"`}, want: ""},
		{name: "reversed angle brackets", links: []string{`>https://docs.example/guide<; rel="deprecation"`}, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deprecationLink(tc.links); got != tc.want {
				t.Errorf("deprecationLink(%v) = %q, want %q", tc.links, got, tc.want)
			}
		})
	}
}

func TestRedirectOriginNormalization(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "http default port stripped", raw: "HTTP://API.EXAMPLE:80/v1/x?a=1", want: "http://api.example"},
		{name: "https default port stripped", raw: "HTTPS://API.EXAMPLE:443/v1/x", want: "https://api.example"},
		{name: "leading zero default port stripped", raw: "http://api.example:0080/v1", want: "http://api.example"},
		{name: "non-default port kept", raw: "https://api.example:8443/v1", want: "https://api.example:8443"},
		{name: "credentials and fragment excluded", raw: "https://user:pass@api.example:8443/p#frag", want: "https://api.example:8443"},
		{name: "ipv6 canonicalized", raw: "http://[0:0:0:0:0:0:0:1]:80/path", want: "http://[::1]"},
		{name: "ipv6 custom port kept", raw: "https://[2001:db8::1]:9443/path", want: "https://[2001:db8::1]:9443"},
		{name: "ipv6 zone preserved", raw: "http://[fe80::1%25Eth0]:8080/path", want: "http://[fe80::1%Eth0]:8080"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.raw)
			if err != nil {
				t.Fatalf("url.Parse(%q) error = %v", tc.raw, err)
			}
			if got := redirectOrigin(u); got != tc.want {
				t.Errorf("redirectOrigin(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCmpOrAndPathEscape(t *testing.T) {
	cmpCases := []struct{ a, b, want string }{
		{"first", "second", "first"},
		{"", "second", "second"},
		{"first", "", "first"},
		{"", "", ""},
	}
	for _, tc := range cmpCases {
		if got := cmpOr(tc.a, tc.b); got != tc.want {
			t.Errorf("cmpOr(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}

	escapeCases := []struct{ in, want string }{
		{"simple-id_1.0", "simple-id_1.0"},
		{"a/b", "a%2Fb"},
		{"hello world", "hello%20world"},
		{"100%?&#", "100%25%3F&%23"},
	}
	for _, tc := range escapeCases {
		if got := pathEscape(tc.in); got != tc.want {
			t.Errorf("pathEscape(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
