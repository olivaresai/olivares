// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// A key the license service does not know is looked up in the portal of that service, the one
// OLIVARES_LICENSE_SERVICE chose; activate and deactivate both say so.
func TestUnknownKeyNamesThePortalOfTheServiceUsed(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"invalid_key","message":"This license key is not valid."}`))
	}))
	defer srv.Close()
	t.Setenv(activation.EnvBaseURL, srv.URL)
	origKind := activateInstallKind
	t.Cleanup(func() { activateInstallKind = origKind })
	activateInstallKind = func() string { return installBinary }
	portal := srv.URL + "/portal/licenses"
	key := strings.Join([]string{"OAI", "UNK11", "UNK22", "UNK33", "UNK44", "UNK55"}, "-")

	cmd := &cobra.Command{Use: "activate"}
	cmd.SetContext(context.Background())
	cmd.SetIn(strings.NewReader(key + "\n"))
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	err := runActivateCmd(cmd, []string{"-"}, false, t.TempDir(), "")
	if err == nil || !strings.Contains(err.Error(), portal) || strings.Contains(err.Error(), "licenses.olivares.ai") {
		t.Errorf("activate with an unknown key = %v, want the refusal to name %s", err, portal)
	}

	dir := t.TempDir()
	if err := activation.WriteRefreshState(dir, &activation.RefreshState{InstanceID: "inst_1", RefreshToken: "ort_x", Edition: license.EditionBusiness, State: activation.StateActive}); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd = &cobra.Command{Use: "deactivate"}
	cmd.SetContext(context.Background())
	cmd.SetIn(strings.NewReader(key + "\n"))
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	if err := runDeactivateCmd(cmd, []string{"-"}, dir, ""); err == nil || !strings.Contains(err.Error(), portal) || strings.Contains(err.Error(), "licenses.olivares.ai") {
		t.Errorf("deactivate with a key the service does not know = %v (stderr %q), want a refusal naming %s", err, stderr.String(), portal)
	}
}

func TestActivationLimitShowsActiveServerAndPortal(t *testing.T) {
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	origKind := activateInstallKind
	t.Cleanup(func() { activateInstallKind = origKind })
	activateInstallKind = func() string { return installBinary }
	key := strings.Join([]string{"OAI", "LIM11", "LIM22", "LIM33", "LIM44", "LIM55"}, "-")

	runCase := func(t *testing.T, payload map[string]any) (string, string) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write(raw)
		}))
		defer srv.Close()
		t.Setenv(activation.EnvBaseURL, srv.URL)
		cmd := &cobra.Command{Use: "activate"}
		cmd.SetContext(context.Background())
		cmd.SetIn(strings.NewReader(key + "\n"))
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		err = runActivateCmd(cmd, []string{"-"}, false, t.TempDir(), "")
		if err == nil {
			t.Fatal("expected activation_limit error, got nil")
		}
		return err.Error(), srv.URL + "/portal/licenses"
	}

	t.Run("names active server, bound/last seen, and portal", func(t *testing.T) {
		msg, portal := runCase(t, map[string]any{
			"error":                   "activation_limit",
			"message":                 "this license is already active on another server",
			"active_server":           "app-prod-01",
			"active_server_bound_at":  "2026-12-10T08:00:00Z",
			"active_server_last_seen": "2026-12-17T06:30:00Z",
		})
		for _, want := range []string{"(activation_limit)", "app-prod-01", "2026-12-10T08:00:00Z", "2026-12-17T06:30:00Z", "release", portal} {
			if !strings.Contains(msg, want) {
				t.Errorf("error = %q, want substring %q", msg, want)
			}
		}
		if strings.Contains(msg, "licenses.olivares.ai") {
			t.Errorf("error = %q, must use configured service portal %s", msg, portal)
		}
	})

	t.Run("strips control characters and bounds untrusted length", func(t *testing.T) {
		msg, portal := runCase(t, map[string]any{
			"error":                   "activation_limit",
			"message":                 "this license is already active on another server",
			"active_server":           "bad\x1b[31m\n\r\t\x00\u202e" + strings.Repeat("a", 250),
			"active_server_bound_at":  "2026-12-10\x07T08:00:00Z",
			"active_server_last_seen": nil,
		})
		for _, r := range msg {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Fatalf("error leaked control/format rune %U in %q", r, msg)
			}
		}
		if !strings.Contains(msg, "…") {
			t.Errorf("error = %q, want truncation marker for oversized name", msg)
		}
		if strings.Contains(msg, strings.Repeat("a", 200)) {
			t.Errorf("error = %q, oversized name was not bounded", msg)
		}
		if !strings.Contains(msg, portal) {
			t.Errorf("error = %q, want portal %s", msg, portal)
		}
	})

	t.Run("falls back to another server when metadata is omitted", func(t *testing.T) {
		msg, portal := runCase(t, map[string]any{
			"error":   "activation_limit",
			"message": "this license is already active on another server",
		})
		if !strings.Contains(msg, "already active on another server") || !strings.Contains(msg, portal) {
			t.Errorf("error = %q, want fallback message with portal %s", msg, portal)
		}
	})
}
