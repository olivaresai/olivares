// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

func TestToolDriverTable(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{raw: "gemini", want: "gemini-cli"},
		{raw: "  GEMINI  ", want: "gemini-cli"},
		{raw: "Codex", want: "codex"},
		{raw: " claude ", want: "claude"},
		{raw: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			if got := toolDriver(tc.raw); got != tc.want {
				t.Fatalf("toolDriver(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestNewToolUpdateCmdMetadata(t *testing.T) {
	cmd := newToolUpdateCmd()
	if !strings.HasPrefix(cmd.Use, "update <") {
		t.Fatalf("Use = %q, want prefix 'update <'", cmd.Use)
	}
	if cmd.Short == "" || cmd.Long == "" || cmd.Example == "" {
		t.Fatalf("expected non-empty Short/Long/Example on update command")
	}
}

func TestToolRemoveCmdTable(t *testing.T) {
	cases := []struct {
		name        string
		extraArgs   []string
		status      int
		respBody    string
		wantErr     bool
		wantOutPart string
		wantDriver  string
	}{
		{
			name:        "removes gemini alias in text mode",
			status:      http.StatusOK,
			respBody:    `{"removed":true}`,
			wantOutPart: "0.1.0",
			wantDriver:  "gemini-cli",
		},
		{
			name:        "removes codex in json mode",
			extraArgs:   []string{"-o", "json"},
			status:      http.StatusOK,
			respBody:    `{"removed":true,"version":"0.1.0"}`,
			wantOutPart: `"removed": true`,
			wantDriver:  "codex",
		},
		{
			name:       "server error returns error",
			status:     http.StatusConflict,
			respBody:   `{"error":"in_use","message":"version is in use"}`,
			wantErr:    true,
			wantDriver: "codex",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod, gotPath string
			var gotBody map[string]any
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				_ = json.NewDecoder(r.Body).Decode(&gotBody)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			defer srv.Close()

			toolArg := "codex"
			if tc.wantDriver == "gemini-cli" {
				toolArg = "gemini"
			}
			args := append([]string{
				"tool", "rm", toolArg, "--version", "0.1.0",
				"--server", srv.URL, "--token", "test-tok", "--tenant", "tenant-a", "--insecure",
			}, tc.extraArgs...)

			out, _, err := execRoot(t, args...)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if gotMethod != http.MethodDelete || gotPath != agentToolsPath+"/releases" {
				t.Fatalf("request = %s %s, want DELETE %s/releases", gotMethod, gotPath, agentToolsPath)
			}
			if gotBody["driver"] != tc.wantDriver || gotBody["version"] != "0.1.0" {
				t.Fatalf("body = %#v, want driver=%q version=0.1.0", gotBody, tc.wantDriver)
			}
			if !tc.wantErr && !strings.Contains(out, tc.wantOutPart) {
				t.Fatalf("stdout = %q, want substring %q", out, tc.wantOutPart)
			}
		})
	}
}

func TestToolPinCmdTable(t *testing.T) {
	cases := []struct {
		name        string
		flags       []string
		status      int
		wantErrPart string
		wantOutPart string
		wantKey     string
		wantVal     any
		wantVersion string
	}{
		{
			name:        "requires a target",
			flags:       []string{"--version", "0.1.0"},
			wantErrPart: "choose --workspace, --agent or --organization",
		},
		{
			name:        "rejects the organization beside a workspace",
			flags:       []string{"--organization", "--workspace", "default", "--version", "0.1.0"},
			wantErrPart: "choose --organization alone",
		},
		{
			name:        "rejects the organization beside an agent",
			flags:       []string{"--organization", "--agent", "ag-1", "--clear"},
			wantErrPart: "choose --organization alone",
		},
		{
			name:        "requires version or clear",
			flags:       []string{"--workspace", "default"},
			wantErrPart: "choose --version or --clear",
		},
		{
			name:        "rejects both version and clear",
			flags:       []string{"--workspace", "default", "--version", "0.1.0", "--clear"},
			wantErrPart: "choose --version or --clear",
		},
		{
			name:        "pins workspace version",
			flags:       []string{"--workspace", "ws-1", "--version", "0.1.0"},
			status:      http.StatusOK,
			wantOutPart: "Session tool version saved.",
			wantKey:     "workspace_ref",
			wantVal:     "ws-1",
			wantVersion: "0.1.0",
		},
		{
			name:        "clears agent pin in json mode",
			flags:       []string{"--agent", "ag-1", "--clear", "-o", "json"},
			status:      http.StatusOK,
			wantOutPart: `"ok": true`,
			wantKey:     "agent_ref",
			wantVal:     "ag-1",
			wantVersion: "",
		},
		{
			name:        "selects a version for the organization",
			flags:       []string{"--organization", "--version", "0.1.0"},
			status:      http.StatusOK,
			wantOutPart: "Session tool version saved.",
			wantKey:     "organization",
			wantVal:     true,
			wantVersion: "0.1.0",
		},
		{
			name:        "server rejection surfaces error",
			flags:       []string{"--workspace", "ws-1", "--version", "9.9.9"},
			status:      http.StatusNotFound,
			wantErrPart: "not",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotBody map[string]any
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPut || r.URL.Path != agentToolsPath+"/pins" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				_ = json.NewDecoder(r.Body).Decode(&gotBody)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				if tc.status == http.StatusOK {
					_, _ = w.Write([]byte(`{"ok":true}`))
				} else {
					_, _ = w.Write([]byte(`{"error":"not_found","message":"version not installed"}`))
				}
			}))
			defer srv.Close()

			args := append([]string{
				"tool", "pin", "codex",
				"--server", srv.URL, "--token", "test-tok", "--tenant", "tenant-a", "--insecure",
			}, tc.flags...)

			out, _, err := execRoot(t, args...)
			if tc.wantErrPart != "" {
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.wantErrPart) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErrPart)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if !strings.Contains(out, tc.wantOutPart) {
				t.Fatalf("stdout = %q, want substring %q", out, tc.wantOutPart)
			}
			if gotBody[tc.wantKey] != tc.wantVal || gotBody["version"] != tc.wantVersion {
				t.Fatalf("body = %#v, want %s=%v version=%q", gotBody, tc.wantKey, tc.wantVal, tc.wantVersion)
			}
		})
	}
}

func TestDoctorToolVersionOverridesTable(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		wantCount int
		wantName  string
	}{
		{
			name:      "no overrides set",
			env:       map[string]string{},
			wantCount: 0,
		},
		{
			name:      "whitespace value ignored",
			env:       map[string]string{driverfacts.ClaudeRuntimeBinEnv: "   "},
			wantCount: 0,
		},
		{
			name:      "single override reported as warning",
			env:       map[string]string{driverfacts.ClaudeRuntimeBinEnv: "/usr/local/bin/claude"},
			wantCount: 1,
			wantName:  "tool-version-override-claude",
		},
		{
			name: "multiple overrides reported",
			env: map[string]string{
				driverfacts.ClaudeRuntimeBinEnv: "/opt/claude",
				driverfacts.CodexRuntimeBinEnv:  "/opt/codex",
			},
			wantCount: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checks := doctorToolVersionOverrides(func(k string) string { return tc.env[k] })
			if len(checks) != tc.wantCount {
				t.Fatalf("len(checks) = %d, want %d (%+v)", len(checks), tc.wantCount, checks)
			}
			for _, c := range checks {
				if c.Status != "warn" {
					t.Errorf("check %q status = %q, want warn", c.Name, c.Status)
				}
				if c.Detail == "" || c.Remediation == "" {
					t.Errorf("check %q missing detail or remediation: %+v", c.Name, c)
				}
			}
			if tc.wantName != "" && checks[0].Name != tc.wantName {
				t.Errorf("checks[0].Name = %q, want %q", checks[0].Name, tc.wantName)
			}
		})
	}
}

func TestToolCompatibilityAndDoctorEmptyRoot(t *testing.T) {
	dir := t.TempDir()
	notOnPath := func(string) (string, error) { return "", errNotFound{} }
	state, note, ver := toolCompatibility(context.Background(), dir, "codex", notOnPath)
	if state != "" || note != "" || ver != "" {
		t.Fatalf("toolCompatibility on empty dir = (%q, %q, %q), want all empty", state, note, ver)
	}
	checks := doctorToolCompatibility(context.Background(), dir, func(string) string { return "" }, notOnPath)
	if len(checks) != 0 {
		t.Fatalf("doctorToolCompatibility on empty dataDir = %+v, want empty", checks)
	}
}
