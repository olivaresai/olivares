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

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestNewGitCmdStructure(t *testing.T) {
	cmd := newGitCmd()
	if cmd.Use != "git" {
		t.Fatalf("Use = %q, want git", cmd.Use)
	}
	sub, _, err := cmd.Find([]string{"trust"})
	if err != nil || sub == nil || sub.Name() != "trust" {
		t.Fatalf("expected trust subcommand, got sub=%v err=%v", sub, err)
	}
}

func TestGitTrustFolderOfTable(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/m/sessions/workspaces" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]string{
				{"workspace_ref": "ws-root", "root_path": "/srv"},
				{"workspace_ref": "ws-deep", "root_path": "/srv/projects/app"},
				{"workspace_ref": "ws-other", "root_path": "/var/work"},
			},
		})
	}))
	defer srv.Close()

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &agentClientConfig{
		server:   srv.URL,
		token:    "test-tok",
		tenant:   "tenant-a",
		insecure: true,
	}
	if err := cfg.resolve(); err != nil {
		t.Fatalf("cfg.resolve(): %v", err)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())

	cases := []struct {
		name     string
		path     string
		wantRef  string
		wantCode int
	}{
		{
			name:     "relative path rejected with usage",
			path:     "projects/app",
			wantCode: exitcode.Usage,
		},
		{
			name:    "exact match on deepest folder",
			path:    "/srv/projects/app",
			wantRef: "ws-deep",
		},
		{
			name:    "nested path picks deepest folder",
			path:    "/srv/projects/app/sub/repo",
			wantRef: "ws-deep",
		},
		{
			name:    "shallow match falls back to parent folder",
			path:    "/srv/other/repo",
			wantRef: "ws-root",
		},
		{
			name:     "unmatched path returns not found",
			path:     "/opt/unregistered/repo",
			wantCode: exitcode.NotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := gitTrustFolderOf(cmd, cfg, tc.path)
			if tc.wantCode != 0 {
				if err == nil {
					t.Fatalf("expected error with code %d, got nil (ref=%q)", tc.wantCode, ref)
				}
				if got := exitcode.From(err); got != tc.wantCode {
					t.Fatalf("exitcode = %d, want %d (err=%v)", got, tc.wantCode, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if ref != tc.wantRef {
				t.Fatalf("ref = %q, want %q", ref, tc.wantRef)
			}
		})
	}
}

func TestPrintGitTrustTable(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		done        string
		wantErr     bool
		wantParts   []string
		forbidParts []string
	}{
		{
			name:        "done message formats repository",
			raw:         `{"repository":"/srv/app","digest":"sha256:abc","reasons":["core.fsmonitor"]}`,
			done:        "Accepted %s.\n",
			wantParts:   []string{"Accepted /srv/app."},
			forbidParts: []string{"Digest:"},
		},
		{
			name:      "empty done prints reasons and digest",
			raw:       `{"repository":"/srv/app","digest":"sha256:abc","reasons":["hook pre-commit","core.sshCommand"]}`,
			done:      "",
			wantParts: []string{"/srv/app", "  hook pre-commit", "  core.sshCommand", "Digest: sha256:abc"},
		},
		{
			name:    "invalid json returns error",
			raw:     `{bad-json`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&buf)
			err := printGitTrust(cmd, []byte(tc.raw), tc.done)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			out := buf.String()
			for _, part := range tc.wantParts {
				if !strings.Contains(out, part) {
					t.Errorf("output = %q, want substring %q", out, part)
				}
			}
			for _, part := range tc.forbidParts {
				if strings.Contains(out, part) {
					t.Errorf("output = %q, must not contain %q", out, part)
				}
			}
		})
	}
}

func TestGitTrustCmdTable(t *testing.T) {
	cases := []struct {
		name        string
		args        []string
		getResp     cliGitTrust
		postResp    cliGitTrust
		deleteResp  cliGitTrust
		wantCode    int
		wantOutPart string
	}{
		{
			name:     "folder and session mutually exclusive",
			args:     []string{"/srv/app", "--folder", "ws-1", "--session", "run-1"},
			wantCode: exitcode.Usage,
		},
		{
			name:        "undo deletes acceptance",
			args:        []string{"/srv/app", "--folder", "ws-1", "--undo"},
			deleteResp:  cliGitTrust{Repository: "/srv/app"},
			wantOutPart: "Your acceptance of /srv/app has ended.",
		},
		{
			name:        "clean repository needs nothing to accept",
			args:        []string{"/srv/app", "--folder", "ws-1"},
			getResp:     cliGitTrust{Repository: "/srv/app"},
			wantOutPart: "/srv/app runs untouched: there is nothing to accept.",
		},
		{
			name:     "blocked repository returns conflict",
			args:     []string{"/srv/app", "--folder", "ws-1"},
			getResp:  cliGitTrust{Repository: "/srv/app", Digest: "d1", Reasons: []string{"include.path"}, Blocked: true},
			wantCode: exitcode.Conflict,
		},
		{
			name:        "already accepted repository reports accepted",
			args:        []string{"/srv/app", "--folder", "ws-1"},
			getResp:     cliGitTrust{Repository: "/srv/app", Digest: "d1", Reasons: []string{"hook pre-commit"}, Accepted: true},
			wantOutPart: "You accepted /srv/app as it is now.",
		},
		{
			name:        "yes flag accepts session repository via POST",
			args:        []string{"/srv/app", "--session", "run-1", "--yes"},
			getResp:     cliGitTrust{Repository: "/srv/app", Digest: "digest-123", Reasons: []string{"hook pre-commit"}},
			postResp:    cliGitTrust{Repository: "/srv/app", Digest: "digest-123", Accepted: true},
			wantOutPart: "Accepted /srv/app as it is now",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method {
				case http.MethodDelete:
					_ = json.NewEncoder(w).Encode(tc.deleteResp)
				case http.MethodGet:
					_ = json.NewEncoder(w).Encode(tc.getResp)
				case http.MethodPost:
					var body map[string]string
					_ = json.NewDecoder(r.Body).Decode(&body)
					if body["digest"] != tc.getResp.Digest {
						t.Errorf("POST digest = %q, want %q", body["digest"], tc.getResp.Digest)
					}
					_ = json.NewEncoder(w).Encode(tc.postResp)
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			defer srv.Close()

			fullArgs := append([]string{"git", "trust"}, tc.args...)
			fullArgs = append(fullArgs, "--server", srv.URL, "--token", "test-tok", "--tenant", "tenant-a", "--insecure")

			out, _, err := execRoot(t, fullArgs...)
			if tc.wantCode != 0 {
				if err == nil {
					t.Fatalf("expected error with exit code %d, got nil", tc.wantCode)
				}
				if got := exitcode.From(err); got != tc.wantCode {
					t.Fatalf("exitcode = %d, want %d (err=%v)", got, tc.wantCode, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if !strings.Contains(out, tc.wantOutPart) {
				t.Fatalf("stdout = %q, want substring %q", out, tc.wantOutPart)
			}
		})
	}
}
