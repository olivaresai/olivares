// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package testsupport

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type fakeCedarStore struct {
	store.Store
	scope *fakeCedarScope
}

func (s *fakeCedarStore) Mutate(_ context.Context, _ model.TenantID, fn func(store.Scope) error) error {
	return fn(s.scope)
}

type fakeCedarScope struct {
	store.Scope
	epoch      store.AuthorizationFactRef
	bumpedFrom []store.AuthorizationFactRef
	repos      map[model.Kind]*fakeExtRepo
}

func (s *fakeCedarScope) ReadAuthorizationEpoch(context.Context) (store.AuthorizationFactRef, error) {
	return s.epoch, nil
}

func (s *fakeCedarScope) BumpAuthorizationEpoch(_ context.Context, expected store.AuthorizationFactRef) (store.AuthorizationFactRef, error) {
	s.bumpedFrom = append(s.bumpedFrom, expected)
	s.epoch.Version++
	return s.epoch, nil
}

func (s *fakeCedarScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	r, ok := s.repos[kind]
	if !ok {
		return nil, fmt.Errorf("unknown ext kind %s", kind)
	}
	return r, nil
}

type fakeExtRepo struct {
	store.GenericRepo
	rows     []model.Record
	pageSize int
	creates  int
	updates  int
}

func (r *fakeExtRepo) List(_ context.Context, q model.Query) ([]model.Record, model.Page, error) {
	start := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil {
			return nil, model.Page{}, err
		}
		start = n
	}
	if start >= len(r.rows) {
		return nil, model.Page{}, nil
	}
	end := len(r.rows)
	if r.pageSize > 0 && start+r.pageSize < end {
		end = start + r.pageSize
	}
	page := model.Page{}
	if end < len(r.rows) {
		page.HasMore = true
		page.Cursor = strconv.Itoa(end)
	}
	out := make([]model.Record, 0, end-start)
	for _, row := range r.rows[start:end] {
		cp := make(model.Record, len(row))
		for k, v := range row {
			cp[k] = v
		}
		out = append(out, cp)
	}
	return out, page, nil
}

func (r *fakeExtRepo) Create(_ context.Context, rec model.Record) (model.Record, error) {
	r.creates++
	cp := make(model.Record, len(rec))
	for k, v := range rec {
		cp[k] = v
	}
	r.rows = append(r.rows, cp)
	return cp, nil
}

func (r *fakeExtRepo) Update(_ context.Context, rec model.Record) (model.Record, error) {
	r.updates++
	if len(r.rows) > 0 {
		cp := make(model.Record, len(rec))
		for k, v := range rec {
			cp[k] = v
		}
		r.rows[0] = cp
	}
	return rec, nil
}

type fakeReloader struct {
	reloaded []model.TenantID
}

func (r *fakeReloader) ReloadActivePDP(_ context.Context, tenant model.TenantID) error {
	r.reloaded = append(r.reloaded, tenant)
	return nil
}

func TestSeedCedarInitialSeedCreatesRevisionsAndFreshness(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	revRepo := &fakeExtRepo{}
	freshRepo := &fakeExtRepo{}
	sc := &fakeCedarScope{
		epoch: store.AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(tenant), Version: 1},
		repos: map[model.Kind]*fakeExtRepo{
			model.Kind("governance.policy_revision"):  revRepo,
			model.Kind("governance.policy_freshness"): freshRepo,
		},
	}
	st := &fakeCedarStore{scope: sc}
	mod := &fakeReloader{}

	SeedCedar(t, st, tenant, "permit(principal, action, resource);", mod)

	if len(sc.bumpedFrom) != 1 || sc.bumpedFrom[0].Version != 1 || sc.epoch.Version != 2 {
		t.Fatalf("unexpected epoch transition: bumpedFrom=%+v current=%+v", sc.bumpedFrom, sc.epoch)
	}
	if len(revRepo.rows) != 2 {
		t.Fatalf("policy_revision count = %d, want 2", len(revRepo.rows))
	}
	if revRepo.rows[0].String("surface") != "cedar" || revRepo.rows[0].Int("revision") != 1 || revRepo.rows[0].String("content") != "permit(principal, action, resource);" {
		t.Fatalf("unexpected cedar row: %+v", revRepo.rows[0])
	}
	if revRepo.rows[1].String("surface") != "cedar-activation" || revRepo.rows[1].Int("revision") != 1 || revRepo.rows[1].String("content") != "1" {
		t.Fatalf("unexpected cedar-activation row: %+v", revRepo.rows[1])
	}
	if freshRepo.creates != 1 || freshRepo.updates != 0 || len(freshRepo.rows) != 1 {
		t.Fatalf("freshness creates=%d updates=%d len=%d, want 1/0/1", freshRepo.creates, freshRepo.updates, len(freshRepo.rows))
	}
	if freshRepo.rows[0].String("refreshed_at") == "" {
		t.Fatal("freshness refreshed_at is empty")
	}
	if len(mod.reloaded) != 1 || mod.reloaded[0] != tenant {
		t.Fatalf("reloaded = %v, want [%s]", mod.reloaded, tenant)
	}
}

func TestSeedCedarPaginatesRevisionsAndUpdatesUnadoptedFreshness(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	revRepo := &fakeExtRepo{
		pageSize: 1,
		rows: []model.Record{
			{"surface": "cedar", "revision": int64(3)},
			{"surface": "cedar-activation", "revision": int64(2)},
		},
	}
	freshRepo := &fakeExtRepo{
		rows: []model.Record{
			{"refreshed_at": "2025-01-01T00:00:00Z", "adopted_revision": ""},
		},
	}
	sc := &fakeCedarScope{
		epoch: store.AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(tenant), Version: 4},
		repos: map[model.Kind]*fakeExtRepo{
			model.Kind("governance.policy_revision"):  revRepo,
			model.Kind("governance.policy_freshness"): freshRepo,
		},
	}
	st := &fakeCedarStore{scope: sc}
	mod := &fakeReloader{}

	SeedCedar(t, st, tenant, "forbid(principal, action, resource);", mod)

	if revRepo.creates != 2 || len(revRepo.rows) != 4 {
		t.Fatalf("creates=%d total=%d, want 2/4", revRepo.creates, len(revRepo.rows))
	}
	if revRepo.rows[2].String("surface") != "cedar" || revRepo.rows[2].Int("revision") != 4 {
		t.Fatalf("unexpected new cedar row: %+v", revRepo.rows[2])
	}
	if revRepo.rows[3].String("surface") != "cedar-activation" || revRepo.rows[3].Int("revision") != 3 || revRepo.rows[3].String("content") != "4" {
		t.Fatalf("unexpected new cedar-activation row: %+v", revRepo.rows[3])
	}
	if freshRepo.creates != 0 || freshRepo.updates != 1 {
		t.Fatalf("freshness creates=%d updates=%d, want 0/1", freshRepo.creates, freshRepo.updates)
	}
	if freshRepo.rows[0].String("refreshed_at") == "2025-01-01T00:00:00Z" {
		t.Fatal("freshness refreshed_at was not updated")
	}
}

func TestSeedCedarPreservesAdoptedFreshnessRow(t *testing.T) {
	tenant := model.TenantID(model.NewID())
	revRepo := &fakeExtRepo{}
	freshRepo := &fakeExtRepo{
		rows: []model.Record{
			{"refreshed_at": "2025-01-01T00:00:00Z", "adopted_revision": "9"},
		},
	}
	sc := &fakeCedarScope{
		epoch: store.AuthorizationFactRef{Kind: model.AuthorizationEpochKind, ID: model.ID(tenant), Version: 1},
		repos: map[model.Kind]*fakeExtRepo{
			model.Kind("governance.policy_revision"):  revRepo,
			model.Kind("governance.policy_freshness"): freshRepo,
		},
	}
	st := &fakeCedarStore{scope: sc}
	mod := &fakeReloader{}

	SeedCedar(t, st, tenant, "permit(principal, action, resource);", mod)

	if freshRepo.creates != 0 || freshRepo.updates != 0 {
		t.Fatalf("adopted freshness row modified: creates=%d updates=%d", freshRepo.creates, freshRepo.updates)
	}
	if freshRepo.rows[0].String("refreshed_at") != "2025-01-01T00:00:00Z" {
		t.Fatalf("adopted freshness refreshed_at changed to %q", freshRepo.rows[0].String("refreshed_at"))
	}
}
