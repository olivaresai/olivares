// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package paperclip

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk"
)

func floatPtrCoverage(v float64) *float64 { return &v }

func TestPaperclipRefsAndCleanAndTokenCoverage(t *testing.T) {
	if got := companyRef("comp-1"); got != "paperclip/company/comp-1" {
		t.Fatalf("companyRef = %q", got)
	}
	if got := agentRef("ag-1"); got != "paperclip/agent/ag-1" {
		t.Fatalf("agentRef = %q", got)
	}

	if got := clean("  hello\n\tworld  "); got != "hello world" {
		t.Fatalf("clean whitespace = %q", got)
	}
	long := strings.Repeat("a", maxTextLen+25)
	if got := clean(long); len([]rune(got)) != maxTextLen {
		t.Fatalf("clean truncation len = %d, want %d", len([]rune(got)), maxTextLen)
	}

	for _, tc := range []struct {
		in, want string
	}{
		{"  Succeeded ", "succeeded"},
		{"claude_local-1", "claude_local-1"},
		{"", "unknown"},
		{"bad value!", "unknown"},
		{strings.Repeat("x", 33), "unknown"},
	} {
		if got := token(tc.in); got != tc.want {
			t.Errorf("token(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPaperclipAmountAndShapeErrCoverage(t *testing.T) {
	err := shapeErr("bad %s", "field")
	if !errors.Is(err, errShape) || !strings.Contains(err.Error(), "bad field") {
		t.Fatalf("shapeErr = %v", err)
	}

	if _, err := amount(nil, 100, "costCents"); !errors.Is(err, errShape) {
		t.Fatalf("nil amount err = %v, want errShape", err)
	}
	if _, err := amount(floatPtrCoverage(-1), 100, "costCents"); !errors.Is(err, errShape) {
		t.Fatalf("negative amount err = %v, want errShape", err)
	}
	if _, err := amount(floatPtrCoverage(101), 100, "costCents"); !errors.Is(err, errShape) {
		t.Fatalf("overflow amount err = %v, want errShape", err)
	}
	if got, err := amount(floatPtrCoverage(42.5), 100, "costCents"); err != nil || got != 42.5 {
		t.Fatalf("valid amount = (%v, %v), want (42.5, nil)", got, err)
	}
}

func TestPaperclipToleratedStatusCoverage(t *testing.T) {
	if !tolerated(&httpx.StatusError{Status: http.StatusForbidden}) {
		t.Error("403 must be tolerated")
	}
	if !tolerated(&httpx.StatusError{Status: http.StatusNotFound}) {
		t.Error("404 must be tolerated")
	}
	if tolerated(&httpx.StatusError{Status: http.StatusInternalServerError}) {
		t.Error("500 must not be tolerated")
	}
	if tolerated(errors.New("transport boom")) {
		t.Error("non-StatusError must not be tolerated")
	}
}

func TestPaperclipSourceLifecycleAndWindowCoverage(t *testing.T) {
	s := New()
	if !s.offline() {
		t.Fatal("new source should be offline")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}
	fixed := time.Date(2026, 6, 15, 14, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Fatalf("injected clock = %v, want %v", s.clock(), fixed)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":      "https://paperclip.example.test///",
		"lookback_days": "2",
		"timeout":       "-5s",
	}}); err != nil {
		t.Fatalf("Open = %v", err)
	}
	if s.offline() || s.baseURL != "https://paperclip.example.test" {
		t.Fatalf("unexpected baseURL=%q offline=%v", s.baseURL, s.offline())
	}
	if s.timeout != defaultTimeout {
		t.Fatalf("non-positive timeout = %v, want default %v", s.timeout, defaultTimeout)
	}
	if s.client() == nil {
		t.Fatal("client() returned nil")
	}

	days := s.window(fixed)
	if len(days) != 2 {
		t.Fatalf("window len = %d, want 2", len(days))
	}
	want0 := time.Date(2026, 6, 13, 0, 0, 0, 0, time.UTC)
	want1 := time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC)
	if !days[0].Equal(want0) || !days[1].Equal(want1) {
		t.Fatalf("window = %v, want [%v %v]", days, want0, want1)
	}
}

func TestPaperclipMergeCostsCoverage(t *testing.T) {
	rows := []costRow{
		{
			AgentID: "ag-b", Provider: "anthropic", Model: "claude-sonnet",
			CostCents: floatPtrCoverage(10), InputTokens: floatPtrCoverage(100), OutputTokens: floatPtrCoverage(50),
		},
		{
			AgentID: "ag-a", Provider: "openai", Model: "gpt-4o",
			CostCents: floatPtrCoverage(0), InputTokens: floatPtrCoverage(0), OutputTokens: floatPtrCoverage(0),
		},
		{
			AgentID: "ag-b", Provider: "anthropic", Model: "claude-sonnet",
			CostCents: floatPtrCoverage(5), InputTokens: floatPtrCoverage(200), OutputTokens: floatPtrCoverage(25),
		},
		{
			AgentID: "ag-a", Provider: "anthropic", Model: "claude-haiku",
			CostCents: floatPtrCoverage(2), InputTokens: floatPtrCoverage(10), OutputTokens: floatPtrCoverage(5),
		},
	}
	merged, err := mergeCosts(rows)
	if err != nil {
		t.Fatalf("mergeCosts = %v", err)
	}
	if len(merged) != 2 {
		t.Fatalf("merged len = %d, want 2 (all-zero dropped)", len(merged))
	}
	if merged[0].agent != "ag-a" || merged[1].agent != "ag-b" {
		t.Fatalf("unexpected sort order: %+v", merged)
	}
	if merged[1].cents != 15 || merged[1].input != 300 || merged[1].output != 75 {
		t.Fatalf("summed row = %+v, want cents=15 in=300 out=75", merged[1])
	}

	badCases := []costRow{
		{AgentID: "../bad", Provider: "p", Model: "m", CostCents: floatPtrCoverage(1), InputTokens: floatPtrCoverage(1), OutputTokens: floatPtrCoverage(1)},
		{AgentID: "ag-1", Provider: "", Model: "m", CostCents: floatPtrCoverage(1), InputTokens: floatPtrCoverage(1), OutputTokens: floatPtrCoverage(1)},
		{AgentID: "ag-1", Provider: "p", Model: "", CostCents: floatPtrCoverage(1), InputTokens: floatPtrCoverage(1), OutputTokens: floatPtrCoverage(1)},
		{AgentID: "ag-1", Provider: "p", Model: "m", CostCents: nil, InputTokens: floatPtrCoverage(1), OutputTokens: floatPtrCoverage(1)},
		{AgentID: "ag-1", Provider: "p", Model: "m", CostCents: floatPtrCoverage(1), InputTokens: floatPtrCoverage(-1), OutputTokens: floatPtrCoverage(1)},
		{AgentID: "ag-1", Provider: "p", Model: "m", CostCents: floatPtrCoverage(1), InputTokens: floatPtrCoverage(1), OutputTokens: floatPtrCoverage(maxTokens + 1)},
	}
	for i, bad := range badCases {
		if _, err := mergeCosts([]costRow{bad}); !errors.Is(err, errShape) {
			t.Errorf("bad case %d: err = %v, want errShape", i, err)
		}
	}
}
