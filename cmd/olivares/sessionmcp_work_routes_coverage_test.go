// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestWorkCommandRoutesCoverage(t *testing.T) {
	tests := []struct {
		name            string
		command         string
		doc             map[string]any
		wantMethod      string
		wantPath        string
		wantRequiresVer bool
	}{
		{
			name:            "item.create static path",
			command:         "item.create",
			doc:             map[string]any{},
			wantMethod:      http.MethodPost,
			wantPath:        "/work-items",
			wantRequiresVer: false,
		},
		{
			name:            "item.update escapes work_item_id",
			command:         "item.update",
			doc:             map[string]any{"work_item_id": "wi/123"},
			wantMethod:      http.MethodPatch,
			wantPath:        "/work-items/wi%2F123",
			wantRequiresVer: true,
		},
		{
			name:            "item.ready transitions",
			command:         "item.ready",
			doc:             map[string]any{"work_item_id": " wi-1 "},
			wantMethod:      http.MethodPost,
			wantPath:        "/work-items/wi-1/transitions",
			wantRequiresVer: true,
		},
		{
			name:            "item.assign assignments",
			command:         "item.assign",
			doc:             map[string]any{"work_item_id": "wi-2"},
			wantMethod:      http.MethodPost,
			wantPath:        "/work-items/wi-2/assignments",
			wantRequiresVer: true,
		},
		{
			name:            "dependency.add",
			command:         "dependency.add",
			doc:             map[string]any{"work_item_id": "wi-3"},
			wantMethod:      http.MethodPost,
			wantPath:        "/work-items/wi-3/dependencies",
			wantRequiresVer: true,
		},
		{
			name:            "dependency.remove with target_id",
			command:         "dependency.remove",
			doc:             map[string]any{"work_item_id": "wi-3", "target_id": "dep/9"},
			wantMethod:      http.MethodDelete,
			wantPath:        "/work-items/wi-3/dependencies/dep%2F9",
			wantRequiresVer: true,
		},
		{
			name:            "acceptance.add",
			command:         "acceptance.add",
			doc:             map[string]any{"work_item_id": "wi-4"},
			wantMethod:      http.MethodPost,
			wantPath:        "/work-items/wi-4/acceptance",
			wantRequiresVer: true,
		},
		{
			name:            "acceptance.update",
			command:         "acceptance.update",
			doc:             map[string]any{"work_item_id": "wi-4", "criterion_id": "crit/1"},
			wantMethod:      http.MethodPatch,
			wantPath:        "/work-items/wi-4/acceptance/crit%2F1",
			wantRequiresVer: true,
		},
		{
			name:            "acceptance.evaluate",
			command:         "acceptance.evaluate",
			doc:             map[string]any{"work_item_id": "wi-4", "criterion_id": "crit-2"},
			wantMethod:      http.MethodPatch,
			wantPath:        "/work-items/wi-4/acceptance/crit-2",
			wantRequiresVer: true,
		},
		{
			name:            "decision.set static path",
			command:         "decision.set",
			doc:             map[string]any{},
			wantMethod:      http.MethodPost,
			wantPath:        "/decisions",
			wantRequiresVer: true,
		},
		{
			name:            "decision.supersede static path",
			command:         "decision.supersede",
			doc:             map[string]any{},
			wantMethod:      http.MethodPost,
			wantPath:        "/decisions",
			wantRequiresVer: true,
		},
		{
			name:            "decision.revoke",
			command:         "decision.revoke",
			doc:             map[string]any{"decision_id": "dec/7"},
			wantMethod:      http.MethodPost,
			wantPath:        "/decisions/dec%2F7/revoke",
			wantRequiresVer: true,
		},
		{
			name:            "lease.acquire",
			command:         "lease.acquire",
			doc:             map[string]any{"work_item_id": "wi-5"},
			wantMethod:      http.MethodPost,
			wantPath:        "/work-items/wi-5/lease/acquire",
			wantRequiresVer: true,
		},
		{
			name:            "lease.clock_rebase",
			command:         "lease.clock_rebase",
			doc:             map[string]any{"work_item_id": "wi-5"},
			wantMethod:      http.MethodPost,
			wantPath:        "/work-items/wi-5/lease/clock-rebase",
			wantRequiresVer: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			route, ok := workCommandRoutes[tc.command]
			if !ok {
				t.Fatalf("workCommandRoutes missing %q", tc.command)
			}
			if route.method != tc.wantMethod {
				t.Errorf("method = %q, want %q", route.method, tc.wantMethod)
			}
			if route.requiresVersion != tc.wantRequiresVer {
				t.Errorf("requiresVersion = %v, want %v", route.requiresVersion, tc.wantRequiresVer)
			}
			gotPath, err := route.path(tc.doc)
			if err != nil {
				t.Fatalf("path() error = %v", err)
			}
			if gotPath != tc.wantPath {
				t.Errorf("path() = %q, want %q", gotPath, tc.wantPath)
			}
		})
	}
}

func TestWorkDependencyRemovePathAliasesCoverage(t *testing.T) {
	tests := []struct {
		name     string
		doc      map[string]any
		wantPath string
		wantErr  string
	}{
		{
			name:     "target_id takes precedence",
			doc:      map[string]any{"work_item_id": "wi-1", "target_id": "t-1", "dependency_id": "d-1", "dep_id": "p-1"},
			wantPath: "/work-items/wi-1/dependencies/t-1",
		},
		{
			name:     "falls back to dependency_id",
			doc:      map[string]any{"work_item_id": "wi-1", "target_id": "   ", "dependency_id": " d-2 "},
			wantPath: "/work-items/wi-1/dependencies/d-2",
		},
		{
			name:     "falls back to dep_id",
			doc:      map[string]any{"work_item_id": "wi-1", "dep_id": "p-3"},
			wantPath: "/work-items/wi-1/dependencies/p-3",
		},
		{
			name:    "missing work_item_id",
			doc:     map[string]any{"target_id": "t-1"},
			wantErr: "work_item_id is required",
		},
		{
			name:    "missing all dependency aliases",
			doc:     map[string]any{"work_item_id": "wi-1"},
			wantErr: "target_id or dependency_id or dep_id is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := workDependencyRemovePath(tc.doc)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (path=%q)", tc.wantErr, got)
				}
				if exitcode.From(err) != exitcode.Usage {
					t.Errorf("exitcode.From(err) = %d, want %d", exitcode.From(err), exitcode.Usage)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("err = %q, want substring %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantPath {
				t.Errorf("got %q, want %q", got, tc.wantPath)
			}
		})
	}
}

func TestWorkRouteValidationErrorsCoverage(t *testing.T) {
	tests := []struct {
		name    string
		fn      func(map[string]any) (string, error)
		doc     map[string]any
		wantErr string
	}{
		{
			name:    "item route missing work_item_id",
			fn:      workItemRoute(http.MethodPost, "/transitions").path,
			doc:     map[string]any{},
			wantErr: "work_item_id is required",
		},
		{
			name:    "item route non-string work_item_id",
			fn:      workItemRoute(http.MethodPost, "/transitions").path,
			doc:     map[string]any{"work_item_id": 42},
			wantErr: "work_item_id is required",
		},
		{
			name:    "acceptance evaluate missing work_item_id",
			fn:      workAcceptanceEvaluatePath,
			doc:     map[string]any{"criterion_id": "c-1"},
			wantErr: "work_item_id is required",
		},
		{
			name:    "acceptance evaluate missing criterion_id",
			fn:      workAcceptanceEvaluatePath,
			doc:     map[string]any{"work_item_id": "wi-1", "criterion_id": "  "},
			wantErr: "criterion_id is required",
		},
		{
			name:    "decision revoke missing decision_id",
			fn:      workDecisionRevokePath,
			doc:     map[string]any{},
			wantErr: "decision_id is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.fn(tc.doc)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if exitcode.From(err) != exitcode.Usage {
				t.Errorf("exitcode.From(err) = %d, want %d", exitcode.From(err), exitcode.Usage)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("err = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestDecodeWorkJSONCoverage(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantErr     bool
		wantErrText string
		check       func(t *testing.T, dst map[string]any)
	}{
		{
			name: "valid single JSON object preserves json.Number",
			body: `{"version": 7, "title": "ship"}`,
			check: func(t *testing.T, dst map[string]any) {
				num, ok := dst["version"].(json.Number)
				if !ok || num.String() != "7" {
					t.Fatalf("version = %#v (%T), want json.Number(7)", dst["version"], dst["version"])
				}
				if dst["title"] != "ship" {
					t.Fatalf("title = %#v, want %q", dst["title"], "ship")
				}
			},
		},
		{
			name: "trailing whitespace is accepted",
			body: "{\"ok\":true}\n  \t ",
			check: func(t *testing.T, dst map[string]any) {
				if dst["ok"] != true {
					t.Fatalf("ok = %#v, want true", dst["ok"])
				}
			},
		},
		{
			name:        "multiple JSON values rejected",
			body:        `{"a":1}{"b":2}`,
			wantErr:     true,
			wantErrText: "multiple JSON values",
		},
		{
			name:    "trailing malformed token rejected",
			body:    `{"a":1} trailing`,
			wantErr: true,
		},
		{
			name:    "empty body rejected",
			body:    "",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var dst map[string]any
			err := decodeWorkJSON([]byte(tc.body), &dst)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got nil", tc.body)
				}
				if tc.wantErrText != "" && !strings.Contains(err.Error(), tc.wantErrText) {
					t.Errorf("err = %q, want substring %q", err.Error(), tc.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, dst)
			}
		})
	}
}
