// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vault

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type vaultCoverageDoer struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (d vaultCoverageDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

func TestVaultCoverageOperationMode(t *testing.T) {
	cases := []struct {
		op   string
		mode model.AccessMode
		ok   bool
	}{
		{"read", model.ModeRead, true},
		{"list", model.ModeRead, true},
		{"create", model.ModeWrite, true},
		{"update", model.ModeWrite, true},
		{"delete", model.ModeWrite, true},
		{"patch", model.ModeWrite, true},
		{"sudo", model.ModeUnknown, false},
		{"", model.ModeUnknown, false},
	}
	for _, tc := range cases {
		got, ok := operationMode(tc.op)
		if got != tc.mode || ok != tc.ok {
			t.Errorf("operationMode(%q) = (%v, %v), want (%v, %v)", tc.op, got, ok, tc.mode, tc.ok)
		}
	}
}

func TestVaultCoverageBuildEdgeFilters(t *testing.T) {
	baseEntry := func() auditEntry {
		var e auditEntry
		e.Type = "response"
		e.Time = "2026-06-15T12:00:00Z"
		e.Auth.EntityID = "ent-1"
		e.Request.Operation = "read"
		e.Request.Path = "secret/data/app"
		e.Request.MountClass = "secret"
		return e
	}

	src := NewAudit()
	ctx := context.Background()
	cache := map[string]string{}

	if edge, ok := src.buildEdge(ctx, cache, baseEntry()); !ok {
		t.Fatal("expected valid secret-mount response to build edge")
	} else if edge.OriginRef != "entity:ent-1" || edge.ResourceRef != "secret/data/app" ||
		edge.Mode != model.ModeRead || edge.Source != SignalVaultAudit ||
		edge.Confidence != model.ConfidenceApproximate {
		t.Fatalf("unexpected edge: %+v", edge)
	}

	// Non-response type skipped.
	reqEntry := baseEntry()
	reqEntry.Type = "request"
	if _, ok := src.buildEdge(ctx, cache, reqEntry); ok {
		t.Fatal("expected request entry to be skipped")
	}

	// Response with error skipped.
	errEntry := baseEntry()
	errEntry.Error = "permission denied"
	if _, ok := src.buildEdge(ctx, cache, errEntry); ok {
		t.Fatal("expected errored response to be skipped")
	}

	// Empty path skipped.
	emptyPath := baseEntry()
	emptyPath.Request.Path = ""
	if _, ok := src.buildEdge(ctx, cache, emptyPath); ok {
		t.Fatal("expected empty path to be skipped")
	}

	// Non-secret mount_class skipped when secretMountsOnly=true.
	authMount := baseEntry()
	authMount.Request.MountClass = "auth"
	if _, ok := src.buildEdge(ctx, cache, authMount); ok {
		t.Fatal("expected non-secret mount_class to be skipped")
	}

	// Empty mount_class falls back to skipping sys/ and auth/ prefixes.
	for _, prefix := range []string{"sys/health", "auth/token/lookup"} {
		legacy := baseEntry()
		legacy.Request.MountClass = ""
		legacy.Request.Path = prefix
		if _, ok := src.buildEdge(ctx, cache, legacy); ok {
			t.Fatalf("expected legacy path %q to be skipped when secretMountsOnly=true", prefix)
		}
	}

	// With secretMountsOnly=false, sys/ and auth/ are allowed.
	srcAll := NewAudit()
	srcAll.secretMountsOnly = false
	if _, ok := srcAll.buildEdge(ctx, cache, authMount); !ok {
		t.Fatal("expected auth mount to be emitted when secretMountsOnly=false")
	}

	// Unknown operation skipped.
	badOp := baseEntry()
	badOp.Request.Operation = "unknown"
	if _, ok := src.buildEdge(ctx, cache, badOp); ok {
		t.Fatal("expected unknown operation to be skipped")
	}

	// Invalid timestamp skipped.
	badTime := baseEntry()
	badTime.Time = "not-a-timestamp"
	if _, ok := src.buildEdge(ctx, cache, badTime); ok {
		t.Fatal("expected invalid timestamp to be skipped")
	}

	// Unattributable entry (no entity_id, no display_name) skipped.
	anon := baseEntry()
	anon.Auth.EntityID = ""
	anon.Auth.DisplayName = ""
	if _, ok := src.buildEdge(ctx, cache, anon); ok {
		t.Fatal("expected unattributable entry to be skipped")
	}
}

func TestVaultCoverageOriginBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("display_name fallback", func(t *testing.T) {
		src := NewAudit()
		var e auditEntry
		e.Auth.DisplayName = "root-token"
		ref, conf, ok := src.origin(ctx, map[string]string{}, e)
		if !ok || ref != "token:root-token" || conf != model.ConfidenceApproximate {
			t.Fatalf("got (%q, %v, %v), want (token:root-token, approximate, true)", ref, conf, ok)
		}
	})

	t.Run("entity resolved from cache", func(t *testing.T) {
		src := NewAudit()
		src.resolveEntities = true
		var e auditEntry
		e.Auth.EntityID = "uuid-1"
		ref, conf, ok := src.origin(ctx, map[string]string{"uuid-1": "svc-billing"}, e)
		if !ok || ref != "entity:svc-billing" || conf != model.ConfidenceAttributed {
			t.Fatalf("got (%q, %v, %v), want (entity:svc-billing, attributed, true)", ref, conf, ok)
		}
	})

	t.Run("entity negative-cached falls back to approximate", func(t *testing.T) {
		src := NewAudit()
		src.resolveEntities = true
		var e auditEntry
		e.Auth.EntityID = "uuid-gone"
		ref, conf, ok := src.origin(ctx, map[string]string{"uuid-gone": ""}, e)
		if !ok || ref != "entity:uuid-gone" || conf != model.ConfidenceApproximate {
			t.Fatalf("got (%q, %v, %v), want (entity:uuid-gone, approximate, true)", ref, conf, ok)
		}
	})
}

func TestVaultCoverageResolveEntityCachingAndFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("nil client or empty token does not call network", func(t *testing.T) {
		src := NewAudit()
		if name, ok := src.resolveEntity(ctx, map[string]string{}, "uuid-1"); ok || name != "" {
			t.Fatalf("expected empty fallback without client, got (%q, %v)", name, ok)
		}
	})

	t.Run("nameless entity falls back to id and caches", func(t *testing.T) {
		calls := 0
		doer := vaultCoverageDoer{fn: func(req *http.Request) (*http.Response, error) {
			calls++
			if got := req.Header.Get(headerNamespace); got != "team-a" {
				t.Errorf("X-Vault-Namespace = %q, want team-a", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"data":{"id":"uuid-nameless","name":""}}`)),
				Header:     make(http.Header),
			}, nil
		}}
		src := NewAudit()
		src.token = "tok-1"
		src.timeout = 2 * time.Second
		src.client = httpx.New("https://vault.example", doer, httpx.Header(headerToken, "tok-1", "tok-1"), map[string]string{headerNamespace: "team-a"})

		cache := map[string]string{}
		name, ok := src.resolveEntity(ctx, cache, "uuid-nameless")
		if !ok || name != "uuid-nameless" {
			t.Fatalf("got (%q, %v), want (uuid-nameless, true)", name, ok)
		}
		// Second call hits cache.
		name2, ok2 := src.resolveEntity(ctx, cache, "uuid-nameless")
		if !ok2 || name2 != "uuid-nameless" || calls != 1 {
			t.Fatalf("expected cached hit with 1 call, got (%q, %v, calls=%d)", name2, ok2, calls)
		}
	})

	t.Run("403 and 404 are negative-cached while 500 is not", func(t *testing.T) {
		statuses := map[string]int{
			"/v1/identity/entity/id/id-403": http.StatusForbidden,
			"/v1/identity/entity/id/id-404": http.StatusNotFound,
			"/v1/identity/entity/id/id-500": http.StatusInternalServerError,
		}
		counts := map[string]int{}
		doer := vaultCoverageDoer{fn: func(req *http.Request) (*http.Response, error) {
			counts[req.URL.Path]++
			return &http.Response{
				StatusCode: statuses[req.URL.Path],
				Body:       io.NopCloser(strings.NewReader(`{"errors":["err"]}`)),
				Header:     make(http.Header),
			}, nil
		}}
		src := NewAudit()
		src.token = "tok-1"
		src.client = httpx.New("https://vault.example", doer, httpx.Header(headerToken, "tok-1", "tok-1"), nil)
		cache := map[string]string{}

		for _, id := range []string{"id-403", "id-404", "id-500"} {
			if _, ok := src.resolveEntity(ctx, cache, id); ok {
				t.Fatalf("expected %s resolution to fail", id)
			}
			if _, ok := src.resolveEntity(ctx, cache, id); ok {
				t.Fatalf("expected second %s resolution to fail", id)
			}
		}
		if counts["/v1/identity/entity/id/id-403"] != 1 {
			t.Fatalf("403 should be negative-cached (1 call), got %d", counts["/v1/identity/entity/id/id-403"])
		}
		if counts["/v1/identity/entity/id/id-404"] != 1 {
			t.Fatalf("404 should be negative-cached (1 call), got %d", counts["/v1/identity/entity/id/id-404"])
		}
		if counts["/v1/identity/entity/id/id-500"] != 2 {
			t.Fatalf("500 should NOT be negative-cached (2 calls), got %d", counts["/v1/identity/entity/id/id-500"])
		}
	})
}

func TestVaultCoverageAuditSourceLifecycle(t *testing.T) {
	src := NewAudit()
	if err := src.Gather(context.Background(), &captureSink{}); err == nil {
		t.Fatal("expected Gather before Open to fail")
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path": "   ",
	}}); err == nil {
		t.Fatal("expected Open with whitespace-only path to fail")
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":             "/tmp/vault-audit.log",
		"resolve_entities": "true",
		"base_url":         "https://vault.example:8200",
		"token":            "tok-1",
		"namespace":        "ns-1",
		"timeout":          "5s",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.client == nil || src.namespace != "ns-1" || src.timeout != 5*time.Second {
		t.Fatalf("unexpected opened AuditSource state: client=%v namespace=%q timeout=%v", src.client != nil, src.namespace, src.timeout)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
