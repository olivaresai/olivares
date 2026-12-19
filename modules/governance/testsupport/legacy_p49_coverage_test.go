// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package testsupport

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type p49FatalSentinel struct {
	msg string
}

type p49TB struct {
	testing.TB
}

func (p49TB) Helper() {}

func (p49TB) Fatal(args ...any) {
	panic(p49FatalSentinel{msg: fmt.Sprint(args...)})
}

func p49CaptureFatal(fn func()) (msg string, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			if s, ok := r.(p49FatalSentinel); ok {
				msg = s.msg
				panicked = true
				return
			}
			panic(r)
		}
	}()
	fn()
	return "", false
}

type p49GenericRepo struct {
	store.GenericRepo
	rows      []model.Record
	pageSize  int
	listErr   error
	createErr error
	updateErr error
	created   []model.Record
	updated   []model.Record
	listCalls int
}

func (r *p49GenericRepo) List(_ context.Context, q model.Query) ([]model.Record, model.Page, error) {
	r.listCalls++
	if r.listErr != nil {
		return nil, model.Page{}, r.listErr
	}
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
	limit := len(r.rows) - start
	if r.pageSize > 0 && r.pageSize < limit {
		limit = r.pageSize
	}
	if q.Limit > 0 && q.Limit < limit {
		limit = q.Limit
	}
	end := start + limit
	out := make([]model.Record, 0, end-start)
	for _, row := range r.rows[start:end] {
		cp := make(model.Record, len(row))
		for k, v := range row {
			cp[k] = v
		}
		out = append(out, cp)
	}
	var page model.Page
	if end < len(r.rows) {
		page.HasMore = true
		page.Cursor = strconv.Itoa(end)
	}
	return out, page, nil
}

func (r *p49GenericRepo) Create(_ context.Context, rec model.Record) (model.Record, error) {
	if r.createErr != nil {
		return nil, r.createErr
	}
	cp := make(model.Record, len(rec))
	for k, v := range rec {
		cp[k] = v
	}
	r.rows = append(r.rows, cp)
	r.created = append(r.created, cp)
	return cp, nil
}

func (r *p49GenericRepo) Update(_ context.Context, rec model.Record) (model.Record, error) {
	if r.updateErr != nil {
		return nil, r.updateErr
	}
	cp := make(model.Record, len(rec))
	for k, v := range rec {
		cp[k] = v
	}
	if len(r.rows) > 0 {
		r.rows[0] = cp
	}
	r.updated = append(r.updated, cp)
	return cp, nil
}

type p49Scope struct {
	store.Scope
	tenant    model.TenantID
	epoch     store.AuthorizationFactRef
	readErr   error
	bumpErr   error
	extErr    error
	extRepos  map[model.Kind]*p49GenericRepo
	bumpCalls int
}

func (s *p49Scope) ReadAuthorizationEpoch(_ context.Context) (store.AuthorizationFactRef, error) {
	if s.readErr != nil {
		return store.AuthorizationFactRef{}, s.readErr
	}
	return s.epoch, nil
}

func (s *p49Scope) BumpAuthorizationEpoch(_ context.Context, expected store.AuthorizationFactRef) (store.AuthorizationFactRef, error) {
	s.bumpCalls++
	if s.bumpErr != nil {
		return store.AuthorizationFactRef{}, s.bumpErr
	}
	if expected.Version != s.epoch.Version {
		return store.AuthorizationFactRef{}, store.ErrAuthorizationEpochUnavailable
	}
	s.epoch.Version++
	return s.epoch, nil
}

func (s *p49Scope) Ext(kind model.Kind) (store.GenericRepo, error) {
	if s.extErr != nil {
		return nil, s.extErr
	}
	repo, ok := s.extRepos[kind]
	if !ok {
		return nil, store.ErrUnknownEntity
	}
	return repo, nil
}

type p49Store struct {
	store.Store
	scope *p49Scope
}

func (s *p49Store) Mutate(_ context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	s.scope.tenant = tenant
	return fn(s.scope)
}

type p49Reloader struct {
	reloaded []model.TenantID
	err      error
}

func (r *p49Reloader) ReloadActivePDP(_ context.Context, tenant model.TenantID) error {
	r.reloaded = append(r.reloaded, tenant)
	return r.err
}

func p49NewHarness(tenant model.TenantID) (*p49Store, *p49GenericRepo, *p49GenericRepo, *p49Reloader) {
	revRepo := &p49GenericRepo{}
	freshRepo := &p49GenericRepo{}
	sc := &p49Scope{
		tenant: tenant,
		epoch: store.AuthorizationFactRef{
			Kind:    model.AuthorizationEpochKind,
			ID:      model.ID(tenant),
			Version: 1,
		},
		extRepos: map[model.Kind]*p49GenericRepo{
			model.Kind("governance.policy_revision"):  revRepo,
			model.Kind("governance.policy_freshness"): freshRepo,
		},
	}
	return &p49Store{scope: sc}, revRepo, freshRepo, &p49Reloader{}
}

func TestSeedCedarInitialSeedCreatesRevisionsAndFreshnessP49(t *testing.T) {
	tenant := model.NewTenantID()
	st, revRepo, freshRepo, rel := p49NewHarness(tenant)
	source := `permit(principal, action, resource);`

	SeedCedar(t, st, tenant, source, rel)

	if st.scope.bumpCalls != 1 || st.scope.epoch.Version != 2 {
		t.Fatalf("expected epoch bumped once to version 2, got calls=%d version=%d", st.scope.bumpCalls, st.scope.epoch.Version)
	}
	if len(revRepo.created) != 2 {
		t.Fatalf("expected 2 policy revisions created, got %d", len(revRepo.created))
	}
	if revRepo.created[0].String("surface") != "cedar" || revRepo.created[0].Int("revision") != 1 || revRepo.created[0].String("content") != source {
		t.Fatalf("unexpected cedar revision: %#v", revRepo.created[0])
	}
	if revRepo.created[1].String("surface") != "cedar-activation" || revRepo.created[1].Int("revision") != 1 || revRepo.created[1].String("content") != "1" {
		t.Fatalf("unexpected cedar-activation revision: %#v", revRepo.created[1])
	}
	if len(freshRepo.created) != 1 || freshRepo.created[0].String("refreshed_at") == "" {
		t.Fatalf("expected 1 freshness row with refreshed_at, got %#v", freshRepo.created)
	}
	if len(rel.reloaded) != 1 || rel.reloaded[0] != tenant {
		t.Fatalf("expected ReloadActivePDP called once for %s, got %#v", tenant, rel.reloaded)
	}
}

func TestSeedCedarPaginatesExistingRevisionsAndIncrementsP49(t *testing.T) {
	tenant := model.NewTenantID()
	st, revRepo, _, rel := p49NewHarness(tenant)
	revRepo.pageSize = 2
	revRepo.rows = []model.Record{
		{"surface": "cedar", "revision": int64(1)},
		{"surface": "cedar-activation", "revision": int64(1)},
		{"surface": "cedar", "revision": int64(3)},
		{"surface": "cedar-activation", "revision": int64(2)},
	}

	SeedCedar(t, st, tenant, `forbid(principal, action, resource);`, rel)

	if revRepo.listCalls != 2 {
		t.Fatalf("expected 2 paginated List calls, got %d", revRepo.listCalls)
	}
	if len(revRepo.created) != 2 {
		t.Fatalf("expected 2 new revisions, got %d", len(revRepo.created))
	}
	if revRepo.created[0].Int("revision") != 4 {
		t.Fatalf("expected next cedar revision 4, got %d", revRepo.created[0].Int("revision"))
	}
	if revRepo.created[1].Int("revision") != 3 || revRepo.created[1].String("content") != "4" {
		t.Fatalf("expected cedar-activation rev 3 pointing to 4, got %#v", revRepo.created[1])
	}
}

func TestSeedCedarFreshnessUpdateVsPreserveAdoptedP49(t *testing.T) {
	t.Run("updates empty adopted_revision", func(t *testing.T) {
		tenant := model.NewTenantID()
		st, _, freshRepo, rel := p49NewHarness(tenant)
		freshRepo.rows = []model.Record{
			{"refreshed_at": "2026-01-01T00:00:00Z", "adopted_revision": ""},
		}

		SeedCedar(t, st, tenant, `permit(principal, action, resource);`, rel)

		if len(freshRepo.created) != 0 {
			t.Fatalf("expected 0 freshness creates, got %d", len(freshRepo.created))
		}
		if len(freshRepo.updated) != 1 {
			t.Fatalf("expected 1 freshness update, got %d", len(freshRepo.updated))
		}
		if freshRepo.updated[0].String("refreshed_at") == "2026-01-01T00:00:00Z" {
			t.Fatal("expected refreshed_at timestamp to be refreshed")
		}
	})

	t.Run("preserves non-empty adopted_revision", func(t *testing.T) {
		tenant := model.NewTenantID()
		st, _, freshRepo, rel := p49NewHarness(tenant)
		freshRepo.rows = []model.Record{
			{"refreshed_at": "2026-01-01T00:00:00Z", "adopted_revision": "7"},
		}

		SeedCedar(t, st, tenant, `permit(principal, action, resource);`, rel)

		if len(freshRepo.created) != 0 || len(freshRepo.updated) != 0 {
			t.Fatalf("expected adopted freshness row to remain untouched, created=%d updated=%d", len(freshRepo.created), len(freshRepo.updated))
		}
	})
}

func TestSeedCedarNonReloaderModuleFailsTBP49(t *testing.T) {
	tenant := model.NewTenantID()
	st, _, _, _ := p49NewHarness(tenant)
	tb := p49TB{TB: t}

	msg, panicked := p49CaptureFatal(func() {
		SeedCedar(tb, st, tenant, `permit(principal, action, resource);`, struct{}{})
	})
	if !panicked || !strings.Contains(msg, "stored-policy fixture requires the real PDP reloader") {
		t.Fatalf("expected reloader assertion fatal, got panicked=%v msg=%q", panicked, msg)
	}
}

func TestSeedCedarPropagatesEpochAndReloadErrorsP49(t *testing.T) {
	tb := p49TB{TB: t}
	cases := []struct {
		name    string
		setup   func(*p49Store, *p49Reloader)
		wantSub string
	}{
		{
			name:    "read epoch error",
			setup:   func(st *p49Store, _ *p49Reloader) { st.scope.readErr = errors.New("read epoch failed") },
			wantSub: "read epoch failed",
		},
		{
			name:    "bump epoch error",
			setup:   func(st *p49Store, _ *p49Reloader) { st.scope.bumpErr = errors.New("bump epoch failed") },
			wantSub: "bump epoch failed",
		},
		{
			name:    "ext repo error",
			setup:   func(st *p49Store, _ *p49Reloader) { st.scope.extErr = errors.New("ext unavailable") },
			wantSub: "ext unavailable",
		},
		{
			name:    "reload error",
			setup:   func(_ *p49Store, rel *p49Reloader) { rel.err = errors.New("reload pdp failed") },
			wantSub: "reload pdp failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tenant := model.NewTenantID()
			st, _, _, rel := p49NewHarness(tenant)
			tc.setup(st, rel)

			msg, panicked := p49CaptureFatal(func() {
				SeedCedar(tb, st, tenant, `permit(principal, action, resource);`, rel)
			})
			if !panicked || !strings.Contains(msg, tc.wantSub) {
				t.Fatalf("expected fatal containing %q, got panicked=%v msg=%q", tc.wantSub, panicked, msg)
			}
		})
	}
}
