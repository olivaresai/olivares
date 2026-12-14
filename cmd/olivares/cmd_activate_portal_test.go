// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
