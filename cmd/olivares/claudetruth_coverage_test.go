// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestClaudeThreadEventProviderPopulateCoverage(t *testing.T) {
	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()

	cases := []struct {
		name          string
		sources       []sourceSpec
		wantWired     map[model.TenantID]bool
		wantLogSubstr string
	}{
		{
			name:      "empty_sources_leaves_no_readers",
			sources:   nil,
			wantWired: map[model.TenantID]bool{tenantA: false},
		},
		{
			name: "skips_other_kinds_plugins_bad_tenants_and_webhook_only",
			sources: []sourceSpec{
				{
					Name:   "wrong-kind",
					Kind:   "claude",
					Tenant: tenantA.String(),
					Config: map[string]string{"api_key": "test-fixture-key"},
				},
				{
					Name:   "plugin-source",
					Kind:   "claude-managed-agents",
					Tenant: tenantA.String(),
					Plugin: &externalPluginSpec{},
					Config: map[string]string{"api_key": "test-fixture-key"},
				},
				{
					Name:   "missing-tenant",
					Kind:   "claude-managed-agents",
					Tenant: "",
					Config: map[string]string{"api_key": "test-fixture-key"},
				},
				{
					Name:   "webhook-only",
					Kind:   "claude-managed-agents",
					Tenant: tenantA.String(),
					Config: map[string]string{"webhook_secret": "whsec_testfixture"},
				},
			},
			wantWired:     map[model.TenantID]bool{tenantA: false},
			wantLogSubstr: "not usable as a thread-event reader",
		},
		{
			name: "populates_valid_source_and_ignores_duplicate_for_same_tenant",
			sources: []sourceSpec{
				{
					Name:   "primary-cma",
					Kind:   "claude-managed-agents",
					Tenant: tenantA.String(),
					Config: map[string]string{"api_key": "test-fixture-key-1"},
				},
				{
					Name:   "duplicate-cma",
					Kind:   "claude-managed-agents",
					Tenant: tenantA.String(),
					Config: map[string]string{"api_key": "test-fixture-key-2"},
				},
			},
			wantWired: map[model.TenantID]bool{
				tenantA: true,
				tenantB: false,
			},
			wantLogSubstr: "multiple claude-managed-agents sources for one tenant",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
			p := newClaudeThreadEventProvider(sourcesConfig{Sources: tc.sources}, logger)
			if p == nil {
				t.Fatal("newClaudeThreadEventProvider returned nil")
			}

			// Before populate, every tenant answers honest empty.
			if evs, ok, err := p.ThreadEvents(context.Background(), tenantA, "sess-1"); err != nil || ok || evs != nil {
				t.Fatalf("pre-populate ThreadEvents() = (%v, %v, %v), want (nil, false, nil)", evs, ok, err)
			}

			p.populate(context.Background(), nil, logger)

			for tid, want := range tc.wantWired {
				_, got := p.readers[tid]
				if got != want {
					t.Errorf("tenant %s wired = %v, want %v", tid, got, want)
				}
			}
			if tc.wantLogSubstr != "" && !strings.Contains(logs.String(), tc.wantLogSubstr) {
				t.Errorf("logs %q missing substring %q", logs.String(), tc.wantLogSubstr)
			}
		})
	}
}

func TestClaudeThreadEventProviderThreadEventsCoverage(t *testing.T) {
	wiredTenant := model.NewTenantID()
	unwiredTenant := model.NewTenantID()
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	p := newClaudeThreadEventProvider(sourcesConfig{
		Sources: []sourceSpec{
			{
				Name:   "wired-cma",
				Kind:   "claude-managed-agents",
				Tenant: wiredTenant.String(),
				Config: map[string]string{"api_key": "test-fixture-key"},
			},
		},
	}, logger)
	p.populate(context.Background(), nil, logger)

	cases := []struct {
		name      string
		tenant    model.TenantID
		sessionID string
		wantOK    bool
		wantErr   bool
	}{
		{
			name:      "unwired_tenant_returns_honest_empty",
			tenant:    unwiredTenant,
			sessionID: "sess-1",
			wantOK:    false,
			wantErr:   false,
		},
		{
			name:      "wired_tenant_propagates_reader_error_with_ok_true",
			tenant:    wiredTenant,
			sessionID: "",
			wantOK:    true,
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evs, ok, err := p.ThreadEvents(context.Background(), tc.tenant, tc.sessionID)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tc.wantErr)
			}
			if evs != nil {
				t.Fatalf("evs = %v, want nil", evs)
			}
		})
	}
}
