// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api/ratelimit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestStatusRecorder_Coverage(t *testing.T) {
	inner := httptest.NewRecorder()
	rec := &statusRecorder{ResponseWriter: inner, status: http.StatusOK}

	if rec.Unwrap() != inner {
		t.Fatal("Unwrap() did not return underlying ResponseWriter")
	}
	rec.WriteHeader(http.StatusAccepted)
	if rec.status != http.StatusAccepted {
		t.Fatalf("rec.status = %d, want %d", rec.status, http.StatusAccepted)
	}
	if inner.Code != http.StatusAccepted {
		t.Fatalf("inner.Code = %d, want %d", inner.Code, http.StatusAccepted)
	}
}

func TestServerRecoverer_Coverage(t *testing.T) {
	srv := &Server{log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	t.Run("normal request passes through", func(t *testing.T) {
		h := srv.recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/agents", nil))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
		}
	})

	t.Run("handler panic turns into 500 JSON envelope", func(t *testing.T) {
		h := srv.recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic("boom")
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/agents", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Fatalf("Content-Type = %q", ct)
		}
		var payload struct {
			Error map[string]string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal panic response: %v", err)
		}
		if payload.Error["code"] != "internal" {
			t.Fatalf("code = %q, want internal", payload.Error["code"])
		}
	})

	t.Run("ErrAbortHandler is re-panicked", func(t *testing.T) {
		h := srv.recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic(http.ErrAbortHandler)
		}))
		defer func() {
			rec := recover()
			if rec != http.ErrAbortHandler {
				t.Fatalf("recovered %v, want http.ErrAbortHandler", rec)
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/stream", nil))
	})
}

func TestRequestIDAndSecureHeadersMW_Coverage(t *testing.T) {
	srv := &Server{}

	t.Run("requestIDMW preserves supplied header", func(t *testing.T) {
		var seen string
		h := srv.requestIDMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen = requestID(r.Context())
			w.WriteHeader(http.StatusOK)
		}))
		req := httptest.NewRequest(http.MethodGet, "/v1/ping", nil)
		req.Header.Set("X-Request-ID", "req-fixed-123")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if seen != "req-fixed-123" || rec.Header().Get("X-Request-ID") != "req-fixed-123" {
			t.Fatalf("seen=%q header=%q, want req-fixed-123", seen, rec.Header().Get("X-Request-ID"))
		}
	})

	t.Run("requestIDMW generates id when absent", func(t *testing.T) {
		var seen string
		h := srv.requestIDMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen = requestID(r.Context())
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/ping", nil))
		if seen == "" || rec.Header().Get("X-Request-ID") != seen {
			t.Fatalf("expected matching non-empty generated request id, got seen=%q header=%q", seen, rec.Header().Get("X-Request-ID"))
		}
	})

	t.Run("secureHeaders sets all security headers", func(t *testing.T) {
		h := srv.secureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/ping", nil))
		wantHeaders := map[string]string{
			"X-Content-Type-Options":    "nosniff",
			"X-Frame-Options":           "DENY",
			"Referrer-Policy":           "no-referrer",
			"Content-Security-Policy":   "default-src 'none'; frame-ancestors 'none'",
			"Strict-Transport-Security": "max-age=63072000; includeSubDomains",
		}
		for k, want := range wantHeaders {
			if got := rec.Header().Get(k); got != want {
				t.Errorf("header %s = %q, want %q", k, got, want)
			}
		}
	})
}

func TestAccessLogLevel_Coverage(t *testing.T) {
	cases := []struct {
		method string
		status int
		want   slog.Level
	}{
		{http.MethodGet, http.StatusOK, slog.LevelDebug},
		{http.MethodHead, http.StatusNoContent, slog.LevelDebug},
		{http.MethodOptions, http.StatusNotModified, slog.LevelDebug},
		{http.MethodGet, http.StatusBadRequest, slog.LevelInfo},
		{http.MethodGet, http.StatusNotFound, slog.LevelInfo},
		{http.MethodGet, http.StatusInternalServerError, slog.LevelInfo},
		{http.MethodPost, http.StatusOK, slog.LevelInfo},
		{http.MethodPut, http.StatusCreated, slog.LevelInfo},
		{http.MethodDelete, http.StatusNoContent, slog.LevelInfo},
	}

	for _, tc := range cases {
		if got := accessLogLevel(tc.method, tc.status); got != tc.want {
			t.Errorf("accessLogLevel(%q, %d) = %v, want %v", tc.method, tc.status, got, tc.want)
		}
	}
}

func TestUncheckableCredentialAndPasswordChangeAllows_Coverage(t *testing.T) {
	t.Run("uncheckableCredential wraps non-unavailable errors", func(t *testing.T) {
		base := errors.New("connection reset")
		wrapped := uncheckableCredential(base)
		if !errors.Is(wrapped, store.ErrStoreUnavailable) {
			t.Fatal("expected wrapped error to match store.ErrStoreUnavailable")
		}
		if !errors.Is(wrapped, base) {
			t.Fatal("expected wrapped error to preserve original cause")
		}
	})

	t.Run("uncheckableCredential preserves already-unavailable error", func(t *testing.T) {
		if got := uncheckableCredential(store.ErrStoreUnavailable); got != store.ErrStoreUnavailable {
			t.Fatalf("got %v, want store.ErrStoreUnavailable unchanged", got)
		}
	})

	allowCases := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, "/v1/account/password", true},
		{http.MethodPost, "/v1/auth/logout", true},
		{http.MethodGet, "/v1/auth/whoami", true},
		{http.MethodGet, "/v1/auth/browser-session", true},
		{http.MethodPost, "/v1/auth/browser-session", true},
		{http.MethodPost, "/v1/auth/refresh", true},
		{http.MethodGet, "/v1/account/password", false},
		{http.MethodDelete, "/v1/auth/logout", false},
		{http.MethodGet, "/v1/agents", false},
	}
	for _, tc := range allowCases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if got := passwordChangeAllows(req); got != tc.want {
			t.Errorf("passwordChangeAllows(%s %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestRequestCredential_Coverage(t *testing.T) {
	t.Run("cross-origin cookie session header is forbidden", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil)
		req.Header.Set("X-Olivares-Session", "cookie")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		_, _, err := new(Server).requestCredential(req)
		if !errors.Is(err, errForbidden) {
			t.Fatalf("err = %v, want errForbidden", err)
		}
	})

	t.Run("bearer token is trimmed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/agents", nil)
		req.Header.Set("Authorization", "Bearer   tok-abc-123  ")
		tok, fromCookie, err := new(Server).requestCredential(req)
		if err != nil || fromCookie || tok != "tok-abc-123" {
			t.Fatalf("got (%q, %v, %v), want (tok-abc-123, false, nil)", tok, fromCookie, err)
		}
	})

	t.Run("non-bearer authorization header fails unauthenticated", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/agents", nil)
		req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
		_, _, err := new(Server).requestCredential(req)
		if !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("err = %v, want auth.ErrUnauthenticated", err)
		}
	})

	t.Run("browser cookie is read on /v1/ API path", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/agents", nil)
		req.AddCookie(&http.Cookie{Name: browserSessionCookie, Value: "cookie-tok"})
		tok, fromCookie, err := new(Server).requestCredential(req)
		if err != nil || !fromCookie || tok != "cookie-tok" {
			t.Fatalf("got (%q, %v, %v), want (cookie-tok, true, nil)", tok, fromCookie, err)
		}
	})

	t.Run("browser cookie is ignored on public login path", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil)
		req.AddCookie(&http.Cookie{Name: browserSessionCookie, Value: "stale-cookie"})
		tok, fromCookie, err := new(Server).requestCredential(req)
		if err != nil || fromCookie || tok != "" {
			t.Fatalf("got (%q, %v, %v), want empty anonymous", tok, fromCookie, err)
		}
	})

	t.Run("no credential returns anonymous", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		tok, fromCookie, err := new(Server).requestCredential(req)
		if err != nil || fromCookie || tok != "" {
			t.Fatalf("got (%q, %v, %v), want empty anonymous", tok, fromCookie, err)
		}
	})
}

func TestGuardRegisteredRoutesAndEditionRefusals_Coverage(t *testing.T) {
	t.Run("GuardRegisteredRoutes panics on nil args", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic when routes is nil")
			}
		}()
		GuardRegisteredRoutes(nil, func(string, string) error { return nil }, http.NotFoundHandler())
	})

	t.Run("GuardRegisteredRoutes blocks refused route and passes allowed/unmatched routes", func(t *testing.T) {
		r := chi.NewRouter()
		r.Get("/v1/open", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
		r.Post("/v1/blocked", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

		guarded := GuardRegisteredRoutes(r, func(method, pattern string) error {
			if method == http.MethodPost && pattern == "/v1/blocked" {
				return ErrUnclassifiedRoute
			}
			return nil
		}, r)

		recOpen := httptest.NewRecorder()
		guarded.ServeHTTP(recOpen, httptest.NewRequest(http.MethodGet, "/v1/open", nil))
		if recOpen.Code != http.StatusOK {
			t.Fatalf("open status = %d, want 200", recOpen.Code)
		}

		recBlocked := httptest.NewRecorder()
		guarded.ServeHTTP(recBlocked, httptest.NewRequest(http.MethodPost, "/v1/blocked", nil))
		if recBlocked.Code != http.StatusForbidden {
			t.Fatalf("blocked status = %d, want 403", recBlocked.Code)
		}
		var payload struct {
			Error map[string]string `json:"error"`
		}
		if err := json.Unmarshal(recBlocked.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal blocked body: %v", err)
		}
		if payload.Error["code"] != "unclassified_route" {
			t.Fatalf("blocked code = %q, want unclassified_route", payload.Error["code"])
		}
	})

	t.Run("WriteEditionRefusal handles nil, non-edition, edition, and license states", func(t *testing.T) {
		cases := []struct {
			name     string
			err      error
			wantOK   bool
			wantCode string
		}{
			{name: "nil error", err: nil, wantOK: false},
			{name: "unrelated error", err: errors.New("boom"), wantOK: false},
			{name: "edition required", err: NewEditionRequired(license.EditionBusiness, "sso", "Single sign-on"), wantOK: true, wantCode: "edition_required"},
			{name: "license not activated", err: license.ErrNotActivated, wantOK: true, wantCode: "license_not_activated"},
			{name: "license not renewed", err: license.ErrNotRenewed, wantOK: true, wantCode: "license_not_renewed"},
			{name: "license renewal refused", err: license.ErrRenewalRefused, wantOK: true, wantCode: "license_renewal_refused"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				got := WriteEditionRefusal(rec, tc.err)
				if got != tc.wantOK {
					t.Fatalf("WriteEditionRefusal() = %v, want %v", got, tc.wantOK)
				}
				if !tc.wantOK {
					return
				}
				if rec.Code != http.StatusForbidden {
					t.Fatalf("status = %d, want 403", rec.Code)
				}
				var payload struct {
					Error map[string]string `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if payload.Error["code"] != tc.wantCode {
					t.Fatalf("code = %q, want %q", payload.Error["code"], tc.wantCode)
				}
			})
		}
	})
}

func TestHostWithinRPIDAndLogPath_Coverage(t *testing.T) {
	rpCases := []struct {
		name string
		host string
		rpID string
		want bool
	}{
		{name: "exact host match", host: "app.example.com", rpID: "app.example.com", want: true},
		{name: "subdomain match", host: "console.example.com:8443", rpID: "example.com", want: true},
		{name: "case and trailing dot insensitive", host: "Sub.Example.COM", rpID: "EXAMPLE.COM.", want: true},
		{name: "suffix without dot boundary rejected", host: "notexample.com", rpID: "example.com", want: false},
		{name: "unrelated host rejected", host: "other.org", rpID: "example.com", want: false},
	}

	for _, tc := range rpCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://"+tc.host+"/v1/auth/webauthn", nil)
			req.TLS = &tls.ConnectionState{}
			if got := hostWithinRPID(req, tc.rpID); got != tc.want {
				t.Fatalf("hostWithinRPID(%q, %q) = %v, want %v", tc.host, tc.rpID, got, tc.want)
			}
		})
	}

	if got := logPath(SessionPreviewPathPrefix + "secret-token/index.html"); got != SessionPreviewPathPrefix+"…" {
		t.Fatalf("logPath(preview) = %q, want %q", got, SessionPreviewPathPrefix+"…")
	}
	if got := logPath("/v1/agents"); got != "/v1/agents" {
		t.Fatalf("logPath(/v1/agents) = %q, want /v1/agents", got)
	}
}

func TestResolveTenantChoice_Coverage(t *testing.T) {
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()
	credID := model.NewID()

	boundToken := auth.ScopedPrincipal(credID, "bound-tok", t1, auth.RoleEditor)
	singleUser := auth.ScopedPrincipal(credID, "user", t1, auth.RoleAdmin)
	singleUser.Kind = auth.KindUser
	superadmin := auth.Principal{Kind: auth.KindUser, CredID: credID, Superadmin: true}

	cases := []struct {
		name    string
		p       auth.Principal
		raw     string
		want    model.TenantID
		wantErr error
	}{
		{name: "malformed header rejected", p: superadmin, raw: "not-a-uuid", wantErr: errBadRequest},
		{name: "system tenant header rejected", p: superadmin, raw: model.SystemTenantID.String(), wantErr: errBadRequest},
		{name: "bound token defaults to bound tenant", p: boundToken, raw: "", want: t1},
		{name: "bound token accepts matching header", p: boundToken, raw: " " + t1.String() + " ", want: t1},
		{name: "bound token rejects mismatched header", p: boundToken, raw: t2.String(), wantErr: errForbidden},
		{name: "single-membership user defaults to sole tenant", p: singleUser, raw: "", want: t1},
		{name: "single-membership user accepts explicit header", p: singleUser, raw: t2.String(), want: t2},
		{name: "superadmin without header requires tenant", p: superadmin, raw: "", wantErr: errTenantRequired},
		{name: "superadmin with valid header resolves tenant", p: superadmin, raw: t2.String(), want: t2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveTenantChoice(tc.p, tc.raw)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("tenant = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRateLimitHelpersAndIdentity_Coverage(t *testing.T) {
	methodCases := []struct {
		method string
		want   ratelimit.EndpointClass
	}{
		{http.MethodGet, ratelimit.ClassRead},
		{http.MethodHead, ratelimit.ClassRead},
		{http.MethodOptions, ratelimit.ClassRead},
		{http.MethodPost, ratelimit.ClassWrite},
		{http.MethodPut, ratelimit.ClassWrite},
		{http.MethodPatch, ratelimit.ClassWrite},
		{http.MethodDelete, ratelimit.ClassWrite},
	}
	for _, tc := range methodCases {
		if got := rlClass(tc.method); got != tc.want {
			t.Errorf("rlClass(%q) = %v, want %v", tc.method, got, tc.want)
		}
	}

	permCases := []struct {
		perm auth.Permission
		want ratelimit.EndpointClass
	}{
		{auth.Permission("agent:read"), ratelimit.ClassRead},
		{auth.Permission("agent:write"), ratelimit.ClassWrite},
		{auth.Permission("authz:admin"), ratelimit.ClassRead},
		{auth.Permission("membership:write"), ratelimit.ClassWrite},
	}
	for _, tc := range permCases {
		if got := rlClassForPerm(tc.perm); got != tc.want {
			t.Errorf("rlClassForPerm(%q) = %v, want %v", tc.perm, got, tc.want)
		}
	}

	rec := httptest.NewRecorder()
	setRateLimitHeaders(rec, ratelimit.Decision{Limit: 100, Remaining: 42, Reset: 7})
	if rec.Header().Get("RateLimit-Limit") != "100" ||
		rec.Header().Get("RateLimit-Remaining") != "42" ||
		rec.Header().Get("RateLimit-Reset") != "7" {
		t.Fatalf("unexpected RateLimit headers: %#v", rec.Header())
	}

	srv := &Server{rl: ratelimit.New(ratelimit.DefaultConfig(), nil)}
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()
	credID := model.NewID()
	userID := model.NewID()

	su := auth.Principal{Kind: auth.KindUser, CredID: credID, Superadmin: true}
	if m := srv.rlIdentityFor(su, t1); m.key != "su:"+credID.String() || m.tier != ratelimit.TierSystem || m.ceiling != "" {
		t.Fatalf("superadmin meter = %+v", m)
	}

	tokMember := auth.ScopedPrincipal(credID, "tok", t1, auth.RoleViewer)
	if m := srv.rlIdentity(tokMember, httptest.NewRequest(http.MethodGet, "/v1/agents", nil)); m.key != "pn:"+t1.String()+":cr:"+credID.String() || m.ceiling != "tn:"+t1.String() {
		t.Fatalf("token member meter = %+v", m)
	}

	userMember := auth.ScopedPrincipal(credID, "usr", t1, auth.RoleViewer)
	userMember.Kind = auth.KindUser
	userMember.UserID = userID
	if m := srv.rlIdentityFor(userMember, t1); m.key != "pn:"+t1.String()+":us:"+userID.String() || m.ceiling != "tn:"+t1.String() {
		t.Fatalf("user member meter = %+v", m)
	}

	// Non-member tenant falls back to per-credential bucket without tenant ceiling.
	if m := srv.rlIdentityFor(userMember, t2); m.key != "cr:"+credID.String() || m.tier != srv.rl.DefaultTier() || m.ceiling != "" {
		t.Fatalf("non-member meter = %+v", m)
	}
}
