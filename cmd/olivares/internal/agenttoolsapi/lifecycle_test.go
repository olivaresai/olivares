// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

func TestLifecycleRoutesKeepHostAuthorityAndDenyReadOnly(t *testing.T) {
	m, err := New(context.Background(), toolinstall.NewEngine(toolinstall.NewCatalog(), toolinstall.EngineOptions{}), filepath.Join(t.TempDir(), "tools"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	reg := &registrar{}
	m.APIRoutes(reg)
	for _, target := range []string{"DELETE /releases", "GET /pins", "PUT /pins"} {
		var handler api.ModuleHandler
		for _, rt := range reg.routes {
			if rt.method+" "+rt.pattern == target {
				handler = rt.handler
			}
		}
		if handler == nil {
			t.Fatalf("missing lifecycle route %s", target)
		}
		method := strings.Split(target, " ")[0]
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(method, "/", strings.NewReader(`{}`)), api.ModuleContext{})
		if w.Code != 403 {
			t.Fatalf("unprivileged %s = %d", target, w.Code)
		}
		if method != "GET" {
			w = httptest.NewRecorder()
			ctx := auth.WithStepUpSource(context.Background(), func(context.Context) (string, error) { return auth.StepUpNone, nil })
			handler(w, httptest.NewRequest(method, "/", strings.NewReader(`{}`)).WithContext(ctx), api.ModuleContext{Principal: auth.Principal{Kind: auth.KindUser, Superadmin: true, AAL: auth.AAL1}})
			if w.Code != 409 || !strings.Contains(w.Body.String(), "read_only") {
				t.Fatalf("read-only %s = %d %s", target, w.Code, w.Body.String())
			}
		}
	}
}

// refusedWrites is an organization's data whose writes fail with err.
type refusedWrites struct {
	api.ModuleData
	err error
}

func (d refusedWrites) Mutate(context.Context, model.TenantID, func(store.Scope) error) error {
	return d.err
}

// A version selection that is not saved keeps its status and its code whatever the reason. The
// answer has the words of a refusal and never the text of a database error: the log has that.
func TestAVersionSelectionThatFailsSaysWhyInTheLogOnly(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	m, err := New(t.Context(), toolinstall.NewEngine(toolinstall.NewCatalog(), toolinstall.EngineOptions{}), filepath.Join(t.TempDir(), "tools"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	runtime := sessions.New()
	m.SetSessions(runtime)
	for _, c := range []struct {
		name, body, says string
		err              error
		logs             string
	}{
		{"a refusal of the request", `"driver":"codex"`, "or the whole organization", nil, ""},
		{"a workspace nobody registered", `"driver":"codex","organization":true`, "registered in this organization", fmt.Errorf("sessions: %w", store.ErrNotFound), ""},
		{"a database error", `"driver":"codex","organization":true`, "The server's log has the reason", errors.New("UPDATE org SET settings: disk I/O error"), "disk I/O error"},
	} {
		t.Run(c.name, func(t *testing.T) {
			logged.Reset()
			runtime.Data = refusedWrites{err: c.err}
			body := fmt.Sprintf(`{"tenant_id":%q,%s,"version":""}`, model.NewTenantID(), c.body)
			w := httptest.NewRecorder()
			m.pin(w, httptest.NewRequest(http.MethodPut, "/pins", strings.NewReader(body)), api.ModuleContext{})
			if got := w.Body.String(); w.Code != http.StatusUnprocessableEntity || !strings.Contains(got, `"tool_pin_failed"`) || !strings.Contains(got, c.says) || strings.Contains(got, "UPDATE org") {
				t.Errorf("answer = %d %s, want 422 tool_pin_failed that says %q and nothing of the database", w.Code, got, c.says)
			}
			if got := logged.String(); (c.logs == "") != (got == "") || !strings.Contains(got, c.logs) {
				t.Errorf("logged %q, want %q", got, c.logs)
			}
		})
	}
}
