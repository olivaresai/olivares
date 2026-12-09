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
	"testing"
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

// Only the service's own JSON answer stops paid work: a proxy's or a firewall's page, an outage, a timeout never do.
func TestOnlyAnExplicitJSONNoIsARefusal(t *testing.T) {
	req := RefreshRequest{Key: "K-1234567", InstanceID: "lki_1", Fingerprint: "fp"}
	cases := []struct {
		name       string
		code       int
		ctype      string
		body       string
		refused    bool
		unreachble bool
	}{
		{"the service says no", 403, "application/json", `{"reason":"subscription_on_hold"}`, true, false},
		{"a firewall's challenge page", 403, "text/html", `<html>Just a moment</html>`, false, true},
		{"403 JSON from something else", 403, "application/json", `{"detail":"forbidden"}`, false, true},
		{"an outage", 503, "text/html", `<html>503</html>`, false, true},
		{"a 500 with JSON", 500, "application/json", `{"error":"internal"}`, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := serve(t, c.code, c.ctype, c.body, nil).Refresh(context.Background(), req)
			var r *Refused
			if errors.As(err, &r) != c.refused || errors.Is(err, ErrUnreachable) != c.unreachble {
				t.Fatalf("err = %v (refused %v, unreachable %v)", err, errors.As(err, &r), errors.Is(err, ErrUnreachable))
			}
		})
	}
	_, err := NewClient("http://127.0.0.1:1", "1.0.1").Refresh(context.Background(), req)
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("connection refused = %v, want unreachable", err)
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
	for _, c := range []struct {
		code int
		body string
		want error
	}{
		{403, `{"error":"invalid_key"}`, ErrInvalidKey},
		{409, `{"error":"activation_limit","message":"use --transfer"}`, ErrActivationLimit},
		{429, `{"error":"transfer_limit"}`, ErrTransferLimit},
		{429, `{"error":"rate_limited"}`, ErrUnreachable},
		{200, `{"license":"","instance_id":""}`, ErrUnreachable},
	} {
		_, err := serve(t, c.code, "application/json", c.body, nil).Activate(context.Background(), ActivateRequest{Key: "K-1234567"})
		if !errors.Is(err, c.want) {
			t.Fatalf("%d %s = %v, want %v", c.code, c.body, err, c.want)
		}
	}
}

func TestBaseURL(t *testing.T) {
	get := func(v string) func(string) string { return func(string) string { return v } }
	for in, want := range map[string]string{"": DefaultBaseURL, "https://licenses-sandbox.olivares.ai/": "https://licenses-sandbox.olivares.ai", "http://127.0.0.1:9000": "http://127.0.0.1:9000"} {
		if got, err := BaseURL(get(in)); err != nil || got != want {
			t.Fatalf("BaseURL(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"http://licenses.example.com", "https://u:p@x.example", "ftp://x", "https://x.example/?t=1"} {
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
