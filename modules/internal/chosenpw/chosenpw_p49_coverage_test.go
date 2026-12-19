// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package chosenpw

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

func (p49TB) Fatalf(format string, args ...any) {
	panic(p49FatalSentinel{msg: fmt.Sprintf(format, args...)})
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

type p49UserRepo struct {
	store.MutableRepository[model.User]
	users     map[model.ID]model.User
	getErr    error
	updateErr error
	getCalls  int
	updCalls  int
}

func (r *p49UserRepo) Get(_ context.Context, id model.ID) (model.User, error) {
	r.getCalls++
	if r.getErr != nil {
		return model.User{}, r.getErr
	}
	u, ok := r.users[id]
	if !ok {
		return model.User{}, store.ErrNotFound
	}
	return u, nil
}

func (r *p49UserRepo) Update(_ context.Context, u model.User) (model.User, error) {
	r.updCalls++
	if r.updateErr != nil {
		return model.User{}, r.updateErr
	}
	r.users[u.ID] = u
	return u, nil
}

type p49AuthScope struct {
	store.AuthScope
	users *p49UserRepo
}

func (s *p49AuthScope) Users() store.MutableRepository[model.User] {
	return s.users
}

type p49Store struct {
	store.Store
	users       *p49UserRepo
	mutateErr   error
	mutateCalls int
}

func p49NewStore(users ...model.User) *p49Store {
	m := make(map[model.ID]model.User, len(users))
	for _, u := range users {
		m[u.ID] = u
	}
	return &p49Store{
		users: &p49UserRepo{users: m},
	}
}

func (s *p49Store) AuthMutate(_ context.Context, fn func(store.AuthScope) error) error {
	s.mutateCalls++
	if s.mutateErr != nil {
		return s.mutateErr
	}
	return fn(&p49AuthScope{users: s.users})
}

func TestAfterRequestClearsPasswordChangeRequiredP49(t *testing.T) {
	uid := model.NewID()
	st := p49NewStore(model.User{
		BaseFields:             model.BaseFields{ID: uid},
		Email:                  "alice@example.com",
		PasswordChangeRequired: true,
	})

	AfterRequest(t, st, http.MethodPost, "/v1/users", http.StatusCreated, map[string]any{
		"id": uid.String(),
	})

	if st.mutateCalls != 1 {
		t.Fatalf("expected 1 AuthMutate call, got %d", st.mutateCalls)
	}
	got := st.users.users[uid]
	if got.PasswordChangeRequired {
		t.Fatal("expected PasswordChangeRequired to be cleared to false")
	}
}

func TestAfterRequestIgnoresNonMatchingRequestsP49(t *testing.T) {
	uid := model.NewID()
	cases := []struct {
		name   string
		method string
		path   string
		code   int
		body   map[string]any
	}{
		{"get method", http.MethodGet, "/v1/users", http.StatusCreated, map[string]any{"id": uid.String()}},
		{"put method", http.MethodPut, "/v1/users", http.StatusCreated, map[string]any{"id": uid.String()}},
		{"other path", http.MethodPost, "/v1/users/123", http.StatusCreated, map[string]any{"id": uid.String()}},
		{"status ok", http.MethodPost, "/v1/users", http.StatusOK, map[string]any{"id": uid.String()}},
		{"status bad request", http.MethodPost, "/v1/users", http.StatusBadRequest, map[string]any{"id": uid.String()}},
		{"nil body", http.MethodPost, "/v1/users", http.StatusCreated, nil},
		{"empty id", http.MethodPost, "/v1/users", http.StatusCreated, map[string]any{"id": ""}},
		{"non-string id", http.MethodPost, "/v1/users", http.StatusCreated, map[string]any{"id": 42}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := p49NewStore(model.User{
				BaseFields:             model.BaseFields{ID: uid},
				PasswordChangeRequired: true,
			})
			AfterRequest(t, st, tc.method, tc.path, tc.code, tc.body)
			if st.mutateCalls != 0 {
				t.Fatalf("expected 0 AuthMutate calls, got %d", st.mutateCalls)
			}
			if !st.users.users[uid].PasswordChangeRequired {
				t.Fatal("expected PasswordChangeRequired to remain true")
			}
		})
	}
}

func TestAfterRawDecodesAndClearsFlagP49(t *testing.T) {
	uid := model.NewID()
	st := p49NewStore(model.User{
		BaseFields:             model.BaseFields{ID: uid},
		PasswordChangeRequired: true,
	})

	// Non-matching route must return early even when raw body is not valid JSON.
	AfterRaw(t, st, http.MethodGet, "/v1/users", http.StatusOK, []byte("{not-json"))
	if st.mutateCalls != 0 {
		t.Fatalf("expected 0 AuthMutate calls on ignored route, got %d", st.mutateCalls)
	}

	raw := []byte(`{"id":"` + uid.String() + `","email":"bob@example.com"}`)
	AfterRaw(t, st, http.MethodPost, "/v1/users", http.StatusCreated, raw)
	if st.mutateCalls != 1 {
		t.Fatalf("expected 1 AuthMutate call, got %d", st.mutateCalls)
	}
	if st.users.users[uid].PasswordChangeRequired {
		t.Fatal("expected PasswordChangeRequired to be false after AfterRaw")
	}
}

func TestAfterRequestStoreErrorsFailTBP49(t *testing.T) {
	uid := model.NewID()
	tb := p49TB{TB: t}

	t.Run("get error", func(t *testing.T) {
		st := p49NewStore()
		st.users.getErr = errors.New("boom get")
		msg, panicked := p49CaptureFatal(func() {
			AfterRequest(tb, st, http.MethodPost, "/v1/users", http.StatusCreated, map[string]any{"id": uid.String()})
		})
		if !panicked || !strings.Contains(msg, "boom get") {
			t.Fatalf("expected fatal containing get error, got panicked=%v msg=%q", panicked, msg)
		}
	})

	t.Run("update error", func(t *testing.T) {
		st := p49NewStore(model.User{BaseFields: model.BaseFields{ID: uid}, PasswordChangeRequired: true})
		st.users.updateErr = errors.New("boom update")
		msg, panicked := p49CaptureFatal(func() {
			AfterRequest(tb, st, http.MethodPost, "/v1/users", http.StatusCreated, map[string]any{"id": uid.String()})
		})
		if !panicked || !strings.Contains(msg, "boom update") {
			t.Fatalf("expected fatal containing update error, got panicked=%v msg=%q", panicked, msg)
		}
	})

	t.Run("auth mutate error", func(t *testing.T) {
		st := p49NewStore()
		st.mutateErr = errors.New("boom tx")
		msg, panicked := p49CaptureFatal(func() {
			AfterRequest(tb, st, http.MethodPost, "/v1/users", http.StatusCreated, map[string]any{"id": uid.String()})
		})
		if !panicked || !strings.Contains(msg, "boom tx") {
			t.Fatalf("expected fatal containing tx error, got panicked=%v msg=%q", panicked, msg)
		}
	})
}

func TestAfterRawMalformedJSONFailsTBP49(t *testing.T) {
	st := p49NewStore()
	tb := p49TB{TB: t}

	msg, panicked := p49CaptureFatal(func() {
		AfterRaw(tb, st, http.MethodPost, "/v1/users", http.StatusCreated, []byte("{malformed"))
	})
	if !panicked || !strings.Contains(msg, "decode the created account") {
		t.Fatalf("expected decode fatal on malformed JSON, got panicked=%v msg=%q", panicked, msg)
	}
	if st.mutateCalls != 0 {
		t.Fatalf("expected 0 AuthMutate calls when JSON decode fails, got %d", st.mutateCalls)
	}
}
