//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk/event"
)

type stubWorkEventIngester struct {
	got []event.Event
}

func (s *stubWorkEventIngester) IngestDurable(_ context.Context, e event.Event) error {
	s.got = append(s.got, e)
	return nil
}

func TestWorkEventSinkCommunitySemantics(t *testing.T) {
	ctx := context.Background()
	tenant := model.NewTenantID()
	env := sessions.WorkEventEnvelope{
		EventID:    model.NewID(),
		Type:       "work.item.created",
		TenantID:   tenant,
		OccurredAt: "2026-12-01T00:00:00.000000000Z",
	}

	if err := (eventingWiring{}).newWorkEventSink().IngestDurable(ctx, env); err != nil {
		t.Fatalf("withheld noenterprise sink returned %v, want nil when eventing is not running", err)
	}
	if err := (workEventSink{}).IngestDurable(ctx, env); !errors.Is(err, errEventingDurableIntakeUnavailable) {
		t.Fatalf("unwired zero workEventSink = %v, want %v", err, errEventingDurableIntakeUnavailable)
	}

	stub := &stubWorkEventIngester{}
	if err := (workEventSink{eventing: stub}).IngestDurable(ctx, env); err != nil {
		t.Fatalf("stubbed sink returned %v", err)
	}
	if len(stub.got) != 1 || stub.got[0].Tenant != tenant.String() || stub.got[0].Type != "work.item.created" {
		t.Fatalf("captured events = %#v, want 1 forwarded work.item.created event", stub.got)
	}
}
