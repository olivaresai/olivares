// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// damagedReason is what SQLite says of a file that fails its own integrity check.
const damagedReason = "database disk image is malformed (11)"

// damagedStore is the server's store until damaged is set. From then on every read and write
// of an organization's data fails as it does on a damaged file. Sign-in has tables of its
// own and still works, so a request reaches its route.
type damagedStore struct {
	store.Store
	damaged atomic.Bool
}

func (s *damagedStore) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if s.damaged.Load() {
		return errors.New(damagedReason)
	}
	return s.Store.View(ctx, tenant, fn)
}

func (s *damagedStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	if s.damaged.Load() {
		return errors.New(damagedReason)
	}
	return s.Store.Mutate(ctx, tenant, fn)
}

func (s *damagedStore) Export(ctx context.Context, tenant model.TenantID, fn func(store.ExportScope) error) error {
	if s.damaged.Load() {
		return errors.New(damagedReason)
	}
	return s.Store.Export(ctx, tenant, fn)
}

// faultLines keeps the ERROR lines of a server by the request id each one names.
type faultLines struct {
	mu   sync.Mutex
	byID map[string][]string
}

func (l *faultLines) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelError
}
func (l *faultLines) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *faultLines) WithGroup(string) slog.Handler      { return l }
func (l *faultLines) Handle(_ context.Context, r slog.Record) error {
	id, line := "", r.Message
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "request_id" {
			id = a.Value.String()
		} else {
			line += " " + a.String()
		}
		return true
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.byID[id] = append(l.byID[id], line)
	return nil
}

func (l *faultLines) of(id string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byID[id]
}

// readADamagedDatabase sends an administrator's read of every GET route of every module to a
// server whose database is damaged, and returns the routes that answered 500. Each one must
// have said why, on one ERROR line with the id of its answer, and no answer may carry the
// reason. A route added later is read without being named here.
func readADamagedDatabase(t *testing.T) map[string]bool {
	t.Helper()
	logs := &faultLines{byID: map[string][]string{}}
	db := new(damagedStore)
	h := newHarnessConfigured(t, nil, nil, func(o *api.Options) { db.Store, o.Store = o.Store, db }, slog.New(logs))
	routes, ok := h.h.(chi.Routes)
	if !ok {
		t.Fatal("the server's handler does not expose its registered routes")
	}
	var patterns []string
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodGet && strings.HasPrefix(route, "/v1/m/") {
			patterns = append(patterns, route)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk the routes: %v", err)
	}
	sort.Strings(patterns)

	read := func(path, id string) (code int, body string) {
		// A stream runs until its caller leaves.
		ctx, leave := context.WithTimeout(context.Background(), 2*time.Second)
		defer leave()
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		req.RemoteAddr = "10.0.0.1:4321"
		req.Header.Set("Authorization", "Bearer "+h.adminToken)
		req.Header.Set("X-Olivares-Tenant", h.tenantA)
		req.Header.Set("X-Request-ID", id)
		rec := httptest.NewRecorder()
		defer func() {
			if p := recover(); p != nil && p != http.ErrAbortHandler {
				panic(p)
			}
			code, body = rec.Code, rec.Body.String()
		}()
		h.h.ServeHTTP(rec, req)
		return
	}

	db.damaged.Store(true)
	failed := map[string]bool{}
	for n, pattern := range patterns {
		id := "damaged-" + strconv.Itoa(n)
		code, body := read(strings.ReplaceAll(routeParam.ReplaceAllString(pattern, model.NewID().String()), "*", "x"), id)
		if strings.Contains(body, damagedReason) {
			t.Errorf("GET %s = %d, and the answer carries the reason: %s", pattern, code, body)
		}
		if code != http.StatusInternalServerError {
			continue
		}
		failed[pattern] = true
		if lines := logs.of(id); len(lines) != 1 || !strings.Contains(lines[0], damagedReason) {
			t.Errorf("GET %s = 500, and %d ERROR lines have its id, want one that says why: %q", pattern, len(lines), lines)
		}
	}
	t.Logf("%d module reads of a damaged database, %d answered 500", len(patterns), len(failed))
	return failed
}
