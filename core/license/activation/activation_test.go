// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

func serve(t *testing.T, code int, ctype, body string, seen *map[string]any) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			_ = json.NewDecoder(r.Body).Decode(seen)
			(*seen)["_path"] = r.URL.Path
			(*seen)["_ctype"] = r.Header.Get("Content-Type")
		}
		if ctype != "" {
			w.Header().Set("Content-Type", ctype)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "1.0.1")
}

// answerRows is every answer a route can get, as the service gives it (its refresh, activate and
// deactivate handlers) and as something in front of it can: what the client makes of each.
var answerRows = []struct {
	name  string
	path  string
	code  int
	ctype string
	body  string
	want  error // nil with refused set: a *Refused; nil and !refused: success
	// refused is the code of a final refusal (refresh only).
	refused string
}{
	// /connect/v2/refresh: only the four final refusals end an activation.
	{"refresh: license_inactive", "/connect/v2/refresh", 403, "application/json", `{"error":"license_inactive","reason":"license_inactive","message":"subscription is no longer active"}`, nil, "license_inactive"},
	{"refresh: instance_deactivated", "/connect/v2/refresh", 403, "application/json", `{"error":"instance_deactivated","reason":"instance_deactivated","message":"server activation is no longer active"}`, nil, "instance_deactivated"},
	{"refresh: invalid_credential", "/connect/v2/refresh", 403, "application/json", `{"error":"invalid_credential","reason":"invalid_credential","message":"activation credential is invalid"}`, nil, "invalid_credential"},
	{"refresh: fingerprint_mismatch", "/connect/v2/refresh", 403, "application/json", `{"error":"fingerprint_mismatch","reason":"fingerprint_mismatch","message":"server fingerprint does not match"}`, nil, "fingerprint_mismatch"},
	{"refresh: final code without reason", "/connect/v2/refresh", 403, "application/json; charset=utf-8", `{"error":"license_inactive"}`, nil, "license_inactive"},
	{"refresh: unclassified 403 code", "/connect/v2/refresh", 403, "application/json", `{"error":"forbidden","message":"blocked by policy"}`, ErrUnexpectedAnswer, ""},
	{"refresh: 403 with reason only", "/connect/v2/refresh", 403, "application/json", `{"reason":"subscription_on_hold"}`, ErrUnexpectedAnswer, ""},
	{"refresh: 403 error and reason disagree", "/connect/v2/refresh", 403, "application/json", `{"error":"license_inactive","reason":"rate_limited"}`, ErrUnexpectedAnswer, ""},
	{"refresh: 403 invalid_key", "/connect/v2/refresh", 403, "application/json", `{"error":"invalid_key"}`, ErrUnexpectedAnswer, ""},
	{"refresh: 401 JSON", "/connect/v2/refresh", 401, "application/json", `{"error":"license_inactive"}`, ErrUnexpectedAnswer, ""},
	{"refresh: renewal_unpaid", "/connect/v2/refresh", 402, "application/json", `{"error":"renewal_unpaid","message":"the renewal payment did not go through"}`, ErrUnexpectedAnswer, ""},
	{"refresh: 429 rate limit", "/connect/v2/refresh", 429, "application/json", `{"error":"rate_limited"}`, ErrUnexpectedAnswer, ""},
	{"refresh: 404 not_found", "/connect/v2/refresh", 404, "application/json", `{"error":"not_found"}`, ErrUnexpectedAnswer, ""},
	{"refresh: 400 bad_request", "/connect/v2/refresh", 400, "application/json", `{"error":"bad_request","message":"valid instance_id is required"}`, ErrBadRequest, ""},
	{"refresh: a firewall's challenge page", "/connect/v2/refresh", 403, "text/html", `<html>Just a moment</html>`, ErrUnreachable, ""},
	{"refresh: 403 JSON without a code", "/connect/v2/refresh", 403, "application/json", `{"detail":"forbidden"}`, ErrUnreachable, ""},
	{"refresh: 403 JSON array", "/connect/v2/refresh", 403, "application/json", `["license_inactive"]`, ErrUnreachable, ""},
	{"refresh: 403 empty body", "/connect/v2/refresh", 403, "", ``, ErrUnreachable, ""},
	{"refresh: 503 upstream_unavailable", "/connect/v2/refresh", 503, "application/json", `{"error":"upstream_unavailable","message":"ledger unavailable"}`, ErrUnreachable, ""},
	{"refresh: an outage page", "/connect/v2/refresh", 502, "text/html", `<html>502</html>`, ErrUnreachable, ""},
	{"refresh: 500 with a final code", "/connect/v2/refresh", 500, "application/json", `{"error":"license_inactive"}`, ErrUnreachable, ""},
	{"refresh: 200 not JSON", "/connect/v2/refresh", 200, "text/html", `<html>ok</html>`, ErrUnreachable, ""},
	{"refresh: 200 without a license", "/connect/v2/refresh", 200, "application/json", `{"license":""}`, ErrUnreachable, ""},
	// /connect/v2/activate (activate and activate --transfer).
	{"activate: invalid_key", "/connect/v2/activate", 403, "application/json", `{"error":"invalid_key","message":"activation key is invalid"}`, ErrInvalidKey, ""},
	{"activate: activation_limit", "/connect/v2/activate", 409, "application/json", `{"error":"activation_limit","message":"use --transfer"}`, ErrActivationLimit, ""},
	{"activate: transfer_limit", "/connect/v2/activate", 429, "application/json", `{"error":"transfer_limit"}`, ErrTransferLimit, ""},
	{"activate: bad_request (malformed key)", "/connect/v2/activate", 400, "application/json", `{"error":"bad_request","message":"valid activation key is required"}`, ErrBadRequest, ""},
	{"activate: 429 rate limit", "/connect/v2/activate", 429, "application/json", `{"error":"rate_limited"}`, ErrUnexpectedAnswer, ""},
	{"activate: 409 another code", "/connect/v2/activate", 409, "application/json", `{"error":"conflict"}`, ErrUnexpectedAnswer, ""},
	{"activate: 403 another code", "/connect/v2/activate", 403, "application/json", `{"error":"license_inactive"}`, ErrUnexpectedAnswer, ""},
	{"activate: 403 page", "/connect/v2/activate", 403, "text/html", `<html>denied</html>`, ErrUnreachable, ""},
	{"activate: 503", "/connect/v2/activate", 503, "application/json", `{"error":"upstream_unavailable"}`, ErrUnreachable, ""},
	{"activate: 200 without the instance", "/connect/v2/activate", 200, "application/json", `{"license":"","instance_id":""}`, ErrUnreachable, ""},
	// /connect/v2/deactivate.
	{"deactivate: released", "/connect/v2/deactivate", 200, "application/json", `{"deactivated":true,"instance_id":"inst_0123456789abcdef01234567"}`, nil, ""},
	{"deactivate: invalid_key", "/connect/v2/deactivate", 403, "application/json", `{"error":"invalid_key","message":"instance not found for this activation key"}`, ErrInvalidKey, ""},
	{"deactivate: bad_request (malformed key)", "/connect/v2/deactivate", 400, "application/json", `{"error":"bad_request","message":"valid activation key is required"}`, ErrBadRequest, ""},
	{"deactivate: 409 activation_limit is not its answer", "/connect/v2/deactivate", 409, "application/json", `{"error":"activation_limit"}`, ErrUnexpectedAnswer, ""},
	{"deactivate: 429 rate limit", "/connect/v2/deactivate", 429, "application/json", `{"error":"rate_limited"}`, ErrUnexpectedAnswer, ""},
	{"deactivate: 403 page", "/connect/v2/deactivate", 403, "text/html", `<html>denied</html>`, ErrUnreachable, ""},
	{"deactivate: 503", "/connect/v2/deactivate", 503, "text/html", `<html>503</html>`, ErrUnreachable, ""},
}

func callRoute(c *Client, path string) error {
	ctx := context.Background()
	switch path {
	case "/connect/v2/refresh":
		_, err := c.Refresh(ctx, RefreshRequest{RefreshToken: "ort_" + strings.Repeat("a", 64), InstanceID: "inst_1", Fingerprint: "fp"})
		return err
	case "/connect/v2/activate":
		_, err := c.Activate(ctx, ActivateRequest{Key: "K-1234567", Fingerprint: "fp", Transfer: true})
		return err
	default:
		return c.Deactivate(ctx, DeactivateRequest{Key: "K-1234567", InstanceID: "inst_1"})
	}
}

// Only the service's final refusal of a renewal is a refusal: a proxy's or a firewall's page or JSON,
// a rate limit, an unknown code, an outage, a timeout never are; each route's own answers are told apart.
func TestEveryAnswerOfEveryRoute(t *testing.T) {
	for _, row := range answerRows {
		t.Run(row.name, func(t *testing.T) {
			err := callRoute(serve(t, row.code, row.ctype, row.body, nil), row.path)
			var refused *Refused
			gotRefused := errors.As(err, &refused)
			switch {
			case row.refused != "":
				if !gotRefused || refused.Reason != row.refused {
					t.Fatalf("err = %v, want the final refusal %s", err, row.refused)
				}
			case row.want == nil:
				if err != nil {
					t.Fatalf("err = %v, want success", err)
				}
			default:
				if gotRefused || !errors.Is(err, row.want) {
					t.Fatalf("err = %v (refused %v), want %v", err, gotRefused, row.want)
				}
			}
		})
	}
	for _, path := range []string{"/connect/v2/refresh", "/connect/v2/activate", "/connect/v2/deactivate"} {
		if err := callRoute(NewClient("http://127.0.0.1:1", "1.0.1"), path); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("%s with the connection refused = %v, want unreachable", path, err)
		}
	}
}

// An answer the client does not know says what came, with the text cleaned for a terminal.
func TestAnUnexpectedAnswerSaysWhatCame(t *testing.T) {
	err := callRoute(serve(t, 403, "application/json", `{"error":"rate_limited","message":"slow\u001b[31m down"}`, nil), "/connect/v2/refresh")
	if !errors.Is(err, ErrUnexpectedAnswer) || err.Error() != "the license service answered 403 rate_limited: slow[31m down" {
		t.Fatalf("err = %q", err)
	}
	err = callRoute(serve(t, 400, "application/json", `{"error":"bad_request","message":"valid activation key is required"}`, nil), "/connect/v2/deactivate")
	if err.Error() != "the license service answered 400 bad_request: valid activation key is required" {
		t.Fatalf("err = %q", err)
	}
}

func TestActivateAnswersAndTheRequestOnTheWire(t *testing.T) {
	var seen map[string]any
	ok := `{"license":"a.b","instance_id":"lki_1","edition":"engineer","refresh_after":"2026-12-07T00:00:00Z","package_credential":{"username":"license","password":"p4ss"}}`
	a, err := serve(t, 200, "application/json", ok, &seen).Activate(context.Background(),
		ActivateRequest{Key: "K-1234567", Fingerprint: "fp", Hostname: "h", Version: "1.0.1", Transfer: true})
	if err != nil || a.InstanceID != "lki_1" || a.PackageCredential.Password != "p4ss" {
		t.Fatalf("activate = %+v, %v", a, err)
	}
	if seen["_path"] != "/connect/v2/activate" || seen["_ctype"] != "application/json" || seen["key"] != "K-1234567" ||
		seen["fingerprint"] != "fp" || seen["hostname"] != "h" || seen["version"] != "1.0.1" || seen["transfer"] != true {
		t.Fatalf("request = %v", seen)
	}
}

func TestBaseURL(t *testing.T) {
	get := func(v string) func(string) string { return func(string) string { return v } }
	for in, want := range map[string]string{"": DefaultBaseURL, "https://licenses-sandbox.test/": "https://licenses-sandbox.test", "http://127.0.0.1:9000": "http://127.0.0.1:9000", "http://[::1]:9000": "http://[::1]:9000"} {
		if got, err := BaseURL(get(in)); err != nil || got != want {
			t.Fatalf("BaseURL(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"http://licenses.example.com", "http://localhost:9000", "http://127.0.0.1.nip.io:9000", "http://10.0.0.5:9000", "https://u:p@x.example", "ftp://x", "https://x.example/?t=1"} {
		if _, err := BaseURL(get(bad)); err == nil {
			t.Fatalf("BaseURL(%q) accepted", bad)
		}
	}
}

func TestFingerprintHidesTheMachineID(t *testing.T) {
	id := []byte("0123456789abcdef")
	fp := FingerprintOf(id)
	if len(fp) != 64 || strings.Contains(fp, "30313233") || fp != FingerprintOf(id) {
		t.Fatalf("fingerprint = %s", fp)
	}
}

func TestFallbackHTTPClientIsBoundedAndRefusesRedirects(t *testing.T) {
	if defaultActivationHTTPClient == http.DefaultClient {
		t.Fatal("fallback activation client must not be http.DefaultClient")
	}
	if defaultActivationHTTPClient.Timeout != 30*time.Second {
		t.Fatalf("fallback activation client timeout = %v, want 30s", defaultActivationHTTPClient.Timeout)
	}
	if defaultActivationHTTPClient.Transport == nil || defaultActivationHTTPClient.Transport == http.DefaultTransport {
		t.Fatal("fallback activation client must use a dedicated hardened transport")
	}
	if tr, ok := defaultActivationHTTPClient.Transport.(*http.Transport); !ok || tr.ResponseHeaderTimeout != 0 {
		t.Fatalf("activation transport = %+v, want no wait shorter than the client's 30 s", defaultActivationHTTPClient.Transport)
	}

	var redirected atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	// Exercise the nil HTTP fallback path explicitly.
	c := &Client{BaseURL: redirector.URL}
	err := c.Deactivate(context.Background(), DeactivateRequest{Key: "K-1234567", InstanceID: "inst_1"})
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("redirect err = %v, want ErrUnreachable", err)
	}
	if redirected.Load() {
		t.Fatal("activation client followed a redirect instead of failing closed")
	}
}

func TestActivationLimitParsesAndSanitizesActiveServer(t *testing.T) {
	t.Run("normal fields", func(t *testing.T) {
		body := `{"error":"activation_limit","message":"already active","active_server":"prod-1.internal","active_server_bound_at":"2026-12-10T08:00:00Z","active_server_last_seen":"2026-12-17T06:00:00Z"}`
		err := callRoute(serve(t, 409, "application/json", body, nil), "/connect/v2/activate")
		var se *ServiceError
		if !errors.As(err, &se) || !errors.Is(err, ErrActivationLimit) || se.ActiveServer == nil {
			t.Fatalf("err = %v, want ServiceError(ErrActivationLimit) with ActiveServer", err)
		}
		if se.ActiveServer.Name != "prod-1.internal" || se.ActiveServer.BoundAt != "2026-12-10T08:00:00Z" || se.ActiveServer.LastSeen != "2026-12-17T06:00:00Z" {
			t.Fatalf("ActiveServer = %+v", se.ActiveServer)
		}
	})

	t.Run("control characters and length bounded", func(t *testing.T) {
		longName := "srv-\u001b[31m\n\r\t\u0000\u007f\u0085\u202e" + strings.Repeat("x", 200)
		longTime := "2026-12-10\n\u202e" + strings.Repeat("9", 100)
		raw, _ := json.Marshal(map[string]any{
			"error":                   "activation_limit",
			"message":                 "already active",
			"active_server":           longName,
			"active_server_bound_at":  longTime,
			"active_server_last_seen": nil,
		})
		err := callRoute(serve(t, 409, "application/json", string(raw), nil), "/connect/v2/activate")
		var se *ServiceError
		if !errors.As(err, &se) || se.ActiveServer == nil {
			t.Fatalf("err = %v, want ServiceError with ActiveServer", err)
		}
		for _, r := range se.ActiveServer.Name + se.ActiveServer.BoundAt {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Fatalf("control/format rune %U leaked in %+v", r, se.ActiveServer)
			}
		}
		if !strings.HasSuffix(se.ActiveServer.Name, "…") || utf8.RuneCountInString(se.ActiveServer.Name) != 129 {
			t.Fatalf("Name = %q (runes=%d), want 128 runes + ellipsis", se.ActiveServer.Name, utf8.RuneCountInString(se.ActiveServer.Name))
		}
		if !strings.HasSuffix(se.ActiveServer.BoundAt, "…") || utf8.RuneCountInString(se.ActiveServer.BoundAt) != 65 {
			t.Fatalf("BoundAt = %q (runes=%d), want 64 runes + ellipsis", se.ActiveServer.BoundAt, utf8.RuneCountInString(se.ActiveServer.BoundAt))
		}
		if se.ActiveServer.LastSeen != "" {
			t.Fatalf("LastSeen = %q, want empty", se.ActiveServer.LastSeen)
		}
	})

	t.Run("absent metadata keeps ActiveServer nil", func(t *testing.T) {
		body := `{"error":"activation_limit","message":"concurrent conflict"}`
		err := callRoute(serve(t, 409, "application/json", body, nil), "/connect/v2/activate")
		var se *ServiceError
		if !errors.As(err, &se) || se.ActiveServer != nil {
			t.Fatalf("err = %v (se=%+v), want nil ActiveServer", err, se)
		}
	})
}
