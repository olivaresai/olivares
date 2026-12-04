// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// Work items are Engineer's (EDITIONS K2) and this build does not carry their code (rule 5):
// below Engineer the route gate refuses their reads as well as their acts, and server-info lists
// those verbs on the work-item rows, so a client reads that nothing of them is served here. The
// build that carries work items does not refuse the reads under a lower or lapsed license.
func TestCommunityRefusesWorkItemReadsAndPublishesThem(t *testing.T) {
	for _, path := range []string{
		"/v1/m/sessions/work-items", "/v1/m/sessions/work-items/{id}", "/v1/m/sessions/work-items/{id}/lease",
		"/v1/m/sessions/leases", "/v1/m/sessions/decisions", "/v1/m/sessions/decisions/{id}", "/v1/m/sessions/work-stream",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			var refusal *api.EditionRequiredError
			err := api.EditionRouteRefusal(license.EditionCommunity, method, path)
			if !errors.As(err, &refusal) || refusal.Edition != license.EditionEngineer || refusal.Capability != "work-items" {
				t.Errorf("%s %s below Engineer = %v; want the refusal naming Engineer and work-items", method, path, err)
			}
		}
	}

	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	res := httptest.NewRecorder()
	eng.api.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/v1/server-info", nil))
	var info struct {
		Placement struct {
			Routes []struct {
				Prefix     string   `json:"prefix"`
				Methods    []string `json:"methods"`
				Capability string   `json:"capability"`
			} `json:"routes"`
		} `json:"placement"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &info); err != nil || res.Code != http.StatusOK {
		t.Fatalf("GET /v1/server-info = %d %v", res.Code, err)
	}
	rows := 0
	for _, row := range info.Placement.Routes {
		if row.Capability != "work-items" {
			continue
		}
		rows++
		for _, verb := range []string{http.MethodGet, http.MethodHead, http.MethodDelete, http.MethodPost} {
			if !slices.Contains(row.Methods, verb) {
				t.Errorf("server-info row %s lists %v; want %s refused below Engineer in this build", row.Prefix, row.Methods, verb)
			}
		}
	}
	if rows == 0 {
		t.Fatal("server-info publishes no work-item row")
	}
}
