// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cfaigateway

import (
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestUsageLogModelAndProviderRefP43(t *testing.T) {
	l := usageLog{
		Model:    "  gpt-4o-mini \t",
		Provider: "\n openai  ",
	}
	if got := l.modelRef(); got != "gpt-4o-mini" {
		t.Errorf("modelRef() = %q, want gpt-4o-mini", got)
	}
	if got := l.providerRef(); got != "openai" {
		t.Errorf("providerRef() = %q, want openai", got)
	}
	empty := usageLog{Model: "   ", Provider: ""}
	if empty.modelRef() != "" || empty.providerRef() != "" {
		t.Errorf("whitespace-only refs should normalize to empty")
	}
}

func TestUsageLogOccurredAtFallbackP43(t *testing.T) {
	t.Run("prefers CreatedAt over Timestamp", func(t *testing.T) {
		l := usageLog{
			CreatedAt: "2026-07-01T10:00:00Z",
			Timestamp: "2026-07-02T10:00:00Z",
		}
		got, ok := l.occurredAt()
		if !ok || !got.Equal(time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)) {
			t.Fatalf("occurredAt = (%v, %v)", got, ok)
		}
	})

	t.Run("falls back to Timestamp when CreatedAt invalid or empty", func(t *testing.T) {
		l := usageLog{
			CreatedAt: "not-a-timestamp",
			Timestamp: "1700000000000",
		}
		got, ok := l.occurredAt()
		if !ok || !got.Equal(time.UnixMilli(1700000000000).UTC()) {
			t.Fatalf("occurredAt ms fallback = (%v, %v)", got, ok)
		}

		lSec := usageLog{Timestamp: "1700000000"}
		gotSec, ok := lSec.occurredAt()
		if !ok || !gotSec.Equal(time.Unix(1700000000, 0).UTC()) {
			t.Fatalf("occurredAt sec fallback = (%v, %v)", gotSec, ok)
		}
	})

	t.Run("returns zero false when both absent or invalid", func(t *testing.T) {
		l := usageLog{CreatedAt: "", Timestamp: "invalid"}
		got, ok := l.occurredAt()
		if ok || !got.IsZero() {
			t.Fatalf("occurredAt invalid = (%v, %v), want (zero, false)", got, ok)
		}
	})
}

func TestExtractAttributionP43(t *testing.T) {
	t.Run("maps workspace user cost_center and custom keys", func(t *testing.T) {
		var s model.CostSample
		meta := map[string]string{
			"workspace":   "ws-prod",
			"user":        "alice@example.test",
			"cost_center": "cc-42",
			"env":         "production",
			"empty_val":   "",
		}
		extractAttribution(&s, meta, []string{"workspace", "user", "cost_center", "env", "empty_val", "missing"})
		if s.WorkspaceRef != "ws-prod" {
			t.Errorf("WorkspaceRef = %q, want ws-prod", s.WorkspaceRef)
		}
		if s.Actor != "alice@example.test" {
			t.Errorf("Actor = %q, want alice@example.test", s.Actor)
		}
		if len(s.Labels) != 2 || s.Labels["cost_center"] != "cc-42" || s.Labels["env"] != "production" {
			t.Errorf("Labels = %#v, want cost_center and env only", s.Labels)
		}
	})

	t.Run("leaves Labels nil when only workspace and user are extracted", func(t *testing.T) {
		var s model.CostSample
		extractAttribution(&s, map[string]string{"workspace": "ws-1", "user": "bob"}, []string{"workspace", "user"})
		if s.Labels != nil {
			t.Errorf("Labels = %#v, want nil", s.Labels)
		}
	})
}

func TestHealthFindingP43(t *testing.T) {
	at := time.Date(2026, 7, 3, 15, 45, 0, 0, time.UTC)
	cause := errors.New("gateway logs returned 503")
	f := healthFinding(originAccount, "acct-99", "AI Gateway logs list failed", cause, at)

	if f.Kind != "health" || f.Severity != model.SeverityMedium {
		t.Fatalf("kind/severity = (%q, %v)", f.Kind, f.Severity)
	}
	if f.SubjectKind != originAccount || f.SubjectRef != "acct-99" || f.Title != "AI Gateway logs list failed" {
		t.Fatalf("finding identity = %#v", f)
	}
	if !f.OccurredAt.Equal(at) {
		t.Fatalf("OccurredAt = %v, want %v", f.OccurredAt, at)
	}
	if wantHash := redact.Hash(cause.Error()); f.DetailHash != wantHash {
		t.Fatalf("DetailHash = %q, want %q", f.DetailHash, wantHash)
	}
}
