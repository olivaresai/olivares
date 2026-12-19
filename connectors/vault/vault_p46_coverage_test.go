// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vault

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerP46 func(*http.Request) (*http.Response, error)

func (f doerP46) Do(r *http.Request) (*http.Response, error) { return f(r) }

type sinkP46 struct {
	obs     []model.Observation
	emitErr error
}

func (s *sinkP46) Emit(_ context.Context, o model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestAuditOpenDefaultsAndResolveEntitiesOffP46(t *testing.T) {
	src := NewAudit()
	err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path": "  /var/log/vault/audit.log  ",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.path != "/var/log/vault/audit.log" {
		t.Errorf("path = %q, want trimmed path", src.path)
	}
	if src.follow {
		t.Error("follow = true, want default false")
	}
	if src.resolveEntities {
		t.Error("resolveEntities = true, want default false")
	}
	if !src.secretMountsOnly {
		t.Error("secretMountsOnly = false, want default true")
	}
	if src.baseURL != defaultBaseURL {
		t.Errorf("baseURL = %q, want %q", src.baseURL, defaultBaseURL)
	}
	if src.timeout != defaultTimeout {
		t.Errorf("timeout = %v, want %v", src.timeout, defaultTimeout)
	}
	if src.client != nil {
		t.Error("client must stay nil when resolve_entities is false")
	}
}

func TestAuditBuildEdgeLegacyMountAndWriteOpsP46(t *testing.T) {
	src := NewAudit()
	ctx := context.Background()
	cache := map[string]string{}

	ops := []struct {
		op   string
		want model.AccessMode
	}{
		{"read", model.ModeRead},
		{"list", model.ModeRead},
		{"create", model.ModeWrite},
		{"update", model.ModeWrite},
		{"delete", model.ModeWrite},
		{"patch", model.ModeWrite},
	}

	for _, tc := range ops {
		var e auditEntry
		e.Type = "response"
		e.Time = "2026-08-15T14:30:00Z"
		e.Auth.EntityID = "ent-legacy"
		e.Request.Operation = tc.op
		e.Request.Path = "kv/data/payments/stripe"
		// Empty mount_class on a non-sys/, non-auth/ path must pass legacy secretMountsOnly filter.
		e.Request.MountClass = ""

		edge, ok := src.buildEdge(ctx, cache, e)
		if !ok {
			t.Fatalf("op=%q: expected edge to be built for legacy secret path", tc.op)
		}
		if edge.Mode != tc.want {
			t.Errorf("op=%q: Mode = %v, want %v", tc.op, edge.Mode, tc.want)
		}
		if edge.OriginKind != "identity" || edge.ResourceKind != "vault.path" || edge.Source != SignalVaultAudit {
			t.Errorf("op=%q: unexpected edge fields: %+v", tc.op, edge)
		}
		wantTS := time.Date(2026, 8, 15, 14, 30, 0, 0, time.UTC)
		if !edge.ObservedAt.Equal(wantTS) {
			t.Errorf("op=%q: ObservedAt = %v, want %v", tc.op, edge.ObservedAt, wantTS)
		}
	}
}

func TestAuditResolveEntityPathEscapingAndZeroTimeoutP46(t *testing.T) {
	t.Run("path escapes entity id and respects zero timeout", func(t *testing.T) {
		var seenEscapedPath string
		var hasDeadline bool
		doer := doerP46(func(r *http.Request) (*http.Response, error) {
			seenEscapedPath = r.URL.EscapedPath()
			_, hasDeadline = r.Context().Deadline()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"data":{"id":"a/b","name":"svc-escaped"}}`)),
			}, nil
		})
		src := NewAudit()
		src.token = "tok-1"
		src.timeout = 0
		src.client = httpx.New("https://vault.example", doer, httpx.Header(headerToken, "tok-1", "tok-1"), nil)

		cache := map[string]string{}
		name, ok := src.resolveEntity(context.Background(), cache, "a/b")
		if !ok || name != "svc-escaped" {
			t.Fatalf("resolveEntity = (%q, %v), want (svc-escaped, true)", name, ok)
		}
		if seenEscapedPath != "/v1/identity/entity/id/a%2Fb" {
			t.Errorf("EscapedPath = %q, want /v1/identity/entity/id/a%%2Fb", seenEscapedPath)
		}
		if hasDeadline {
			t.Error("expected no deadline when timeout == 0")
		}
	})

	t.Run("empty token with non-nil client skips network call", func(t *testing.T) {
		called := false
		doer := doerP46(func(r *http.Request) (*http.Response, error) {
			called = true
			return nil, errors.New("should not be called")
		})
		src := NewAudit()
		src.token = ""
		src.client = httpx.New("https://vault.example", doer, httpx.Header(headerToken, "", ""), nil)

		if name, ok := src.resolveEntity(context.Background(), map[string]string{}, "ent-1"); ok || name != "" {
			t.Fatalf("resolveEntity = (%q, %v), want (\"\", false)", name, ok)
		}
		if called {
			t.Error("network must not be called when token is empty")
		}
	})
}

func TestAuditGatherSkipsNonJSONAndPropagatesSinkErrorP46(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "vault-audit.log")
	content := strings.Join([]string{
		"not valid json at all",
		`{"type":"request","time":"2026-08-15T12:00:00Z","auth":{"entity_id":"e1"},"request":{"operation":"read","path":"secret/data/a","mount_class":"secret"}}`,
		`{"type":"response","time":"2026-08-15T12:00:01Z","auth":{"entity_id":"e1"},"request":{"operation":"read","path":"secret/data/a","mount_class":"secret"}}`,
		"{truncated json",
		`{"type":"response","time":"2026-08-15T12:00:02Z","auth":{"display_name":"root"},"request":{"operation":"update","path":"secret/data/b","mount_class":"secret"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp log: %v", err)
	}

	src := NewAudit()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":   logPath,
		"follow": "false",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &sinkP46{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("got %d observations, want 2: %+v", len(sink.obs), sink.obs)
	}
	e0 := sink.obs[0].(model.EdgeObservation)
	e1 := sink.obs[1].(model.EdgeObservation)
	if e0.OriginRef != "entity:e1" || e0.ResourceRef != "secret/data/a" || e0.Mode != model.ModeRead {
		t.Errorf("first edge = %+v", e0)
	}
	if e1.OriginRef != "token:root" || e1.ResourceRef != "secret/data/b" || e1.Mode != model.ModeWrite {
		t.Errorf("second edge = %+v", e1)
	}

	wantErr := errors.New("sink boom")
	if err := src.Gather(context.Background(), &sinkP46{emitErr: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}
}
