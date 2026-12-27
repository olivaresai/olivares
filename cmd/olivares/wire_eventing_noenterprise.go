//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk/event"
)

// A Community build does not carry module XIX, eventing: the
// Community export withholds modules/eventing and its composition-root glue. Its
// registry placeholder registers the eventing tables, rollout controls, migrations
// and retirement step in modules/schema/eventing, and answers requests under
// /v1/m/eventing with 403 edition_required naming Engineer. The licensed build
// constructs and wires the module (eventing_wire_enterprise.go).

var errEventingDurableIntakeUnavailable = errors.New("eventing: durable intake is not wired")

// noEventing stands in for the eventing module a Community build does not carry.
type noEventing struct{}

// eventingWiring holds no module in a Community build.
type eventingWiring struct {
	eventing *noEventing
}

func newEventingWiring(func(string) string, killSwitchGuard, *slog.Logger) (eventingWiring, []api.Module, error) {
	return eventingWiring{}, nil, nil
}

func (w eventingWiring) forProfile(moduleProfile) eventingWiring { return w }

func (w eventingWiring) newWorkEventSink() workEventSink {
	return workEventSink{notRunning: true}
}

// bindEventPublishers has no engine to tell in a Community build.
func (*bootState) bindEventPublishers() {}

func (b *bootState) bindEventing(context.Context) error {
	b.eventingSealerPresent = false
	if _, serr := newEventingSealer(b.cfg.DataDir, osGetenv); serr != nil {
		b.sealerUnavailable("eventing: secret sealer unavailable; subscriptions are disabled until fixed", serr)
	} else {
		b.eventingSealerPresent = true
	}
	return nil
}

func (eventingWiring) bindHarness(string, store.Store, *auth.Authorizer, *sessions.Module, *governance.Module) error {
	return nil
}

// workEventIngester lets dev-only stand-in tests pass a direct *eventing.Module
// into workEventSink without importing modules/eventing in shipped Community code.
type workEventIngester interface {
	IngestDurable(ctx context.Context, e event.Event) error
}

// workEventSink is the sessions module's durable work-event intake (sessions.WorkEventSink).
type workEventSink struct {
	eventing   workEventIngester
	notRunning bool
}

func (s workEventSink) IngestDurable(ctx context.Context, e sessions.WorkEventEnvelope) error {
	if s.notRunning {
		return nil
	}
	if s.eventing == nil {
		return errEventingDurableIntakeUnavailable
	}
	at, err := model.ParseTimestamp(e.OccurredAt)
	if err != nil {
		return err
	}
	return s.eventing.IngestDurable(ctx, event.Event{
		ID: e.EventID.String(), Type: event.Type(e.Type), Tenant: e.TenantID.String(),
		Source: "olivares.sessions", Time: at.Time(), Payload: e.Payload,
	})
}

func newEventingPump(func(string) string, store.Store, *noEventing, *slog.Logger) scheduledPump {
	return nil
}
