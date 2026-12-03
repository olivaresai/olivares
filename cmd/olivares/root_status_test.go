// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestBareOlivaresWithNothingInstalledSaysToStart(t *testing.T) {
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "config.yaml"))
	t.Setenv("OLIVARES_DATA_DIR", t.TempDir())
	t.Setenv("OLIVARES_SERVER_URL", "")
	out, _, err := execRoot(t, []string{}...) // empty, not nil: nil makes cobra read os.Args
	if err != nil {
		t.Fatalf("olivares: %v", err)
	}
	for _, want := range []string{"none found on this machine", "olivares quickstart", "Start here:", "  session", "All commands: olivares --help"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "Setup & Configuration:") {
		t.Fatalf("bare olivares printed the full help:\n%s", out)
	}
}

func TestBareOlivaresSignedInNamesTheNextStep(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/livez":
			w.WriteHeader(http.StatusOK)
		case "/v1/auth/whoami":
			_ = json.NewEncoder(w).Encode(map[string]any{"kind": "user", "display_name": "Ana", "actor": "user:1"})
		case agentToolsPath + "/inventory":
			_ = json.NewEncoder(w).Encode(map[string]any{"drivers": []string{"claude"}, "inventory": map[string]any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	config := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(cliConfigOverrideEnv, config)
	if err := writeCLIConfig(config, cliConfig{CurrentContext: "lab", Contexts: []cliContext{{
		Name: "lab", Server: srv.URL, Token: "t", Tenant: "x",
	}}}); err != nil {
		t.Fatal(err)
	}
	out, _, err := execRoot(t, []string{}...) // empty, not nil: nil makes cobra read os.Args
	if err != nil {
		t.Fatalf("olivares: %v", err)
	}
	for _, want := range []string{srv.URL + " (running)", "Ana (context lab)", "olivares tool install claude"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
}

// A probe that fails says why, and names the command that fixes that case: an engine
// the CLI cannot trust (the CA lives in a container's data volume, not on this host)
// is not an engine that is down.
func TestRootStatusNamesWhyTheEngineDoesNotAnswer(t *testing.T) {
	stop := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer hang.Close()
	defer close(stop)
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer tls.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer up.Close()
	down := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	downURL := down.URL
	down.Close()

	for _, tc := range []struct {
		name, server, reason, next string
		reachable                  bool
	}{
		{"certificate not trusted", tls.URL, "certificate not trusted", "docker exec -it olivares olivares ui", false},
		{"engine stopped", downURL, "connection refused", "olivares doctor", false},
		{"no answer in time", hang.URL, "no answer in 2 s", "olivares doctor", false},
		{"running", up.URL, "", "olivares login", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := filepath.Join(t.TempDir(), "config.yaml")
			t.Setenv(cliConfigOverrideEnv, config)
			t.Setenv("OLIVARES_DATA_DIR", t.TempDir())
			t.Setenv("OLIVARES_SERVER_URL", "")
			if err := writeCLIConfig(config, cliConfig{CurrentContext: "lab", Contexts: []cliContext{{
				Name: "lab", Server: tc.server,
			}}}); err != nil {
				t.Fatal(err)
			}
			report := rootStatus(context.Background())
			if report.Reachable != tc.reachable || report.Reason != tc.reason || report.Next != tc.next {
				t.Fatalf("rootStatus = reachable %v, reason %q, next %q; want %v, %q, %q",
					report.Reachable, report.Reason, report.Next, tc.reachable, tc.reason, tc.next)
			}
			if footer := mainMenuFrame(report).Footer; tc.reason != "" && !strings.Contains(footer, "("+tc.reason+")") {
				t.Fatalf("menu footer = %q, want the reason", footer)
			}
			out, _, err := execRoot(t, []string{}...)
			if err != nil {
				t.Fatalf("olivares: %v", err)
			}
			want := tc.server + " (running)"
			if tc.reason != "" {
				want = tc.server + " (" + tc.reason + ")"
			}
			if !strings.Contains(out, want) || strings.Contains(out, "not answering") {
				t.Fatalf("olivares =\n%s\nwant %q and no \"not answering\"", out, want)
			}
		})
	}

	// `olivares status` and every other command say the same fix for the same cause.
	t.Setenv("OLIVARES_DATA_DIR", t.TempDir())
	_, err := cliDo(&http.Client{}, mustGet(t, tls.URL+"/status"))
	if err == nil || !strings.Contains(err.Error(), dockerEngineNext) {
		t.Fatalf("a command that cannot trust a loopback engine says %v, want %q", err, dockerEngineNext)
	}
}

func mustGet(t *testing.T, target string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestAuditLsShowsRecentEventsNewestFirstWithoutReads(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		if r.URL.Query().Get("limit") == "1" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "head_seq": 30})
			return
		}
		items := []map[string]any{}
		for seq := 25; seq <= 29; seq++ {
			items = append(items, map[string]any{"seq": seq, "occurred_at": "2026-10-01T10:00:00Z", "actor": "user:1",
				"action": map[bool]string{true: "sessions.run.created", false: "auth.login"}[seq%2 == 1]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "head_seq": 30})
	}))
	defer srv.Close()
	out, errb, err := execSessionCLI(t, nil, append([]string{"audit", "ls", "--limit", "3"}, sessionCreds(srv.URL)...)...)
	if err != nil {
		t.Fatalf("audit ls: %v\n%s", err, errb)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 || !strings.Contains(lines[1], "sessions.run.created") || !strings.Contains(lines[2], "auth.login") {
		t.Fatalf("audit ls =\n%s", out)
	}
	if len(queries) != 2 || !strings.Contains(queries[1], "exclude_action=audit.read") || !strings.Contains(queries[1], "from=15") {
		t.Fatalf("queries = %v, want a window before head 30 without audit.read", queries)
	}
}

// TestRootNextFollowsTheFirstInstalledTool: bare `olivares` names the same next step
// as doctor. On 2026-10-01, with Codex signed in and no Claude Code, it said "install
// Claude Code" while doctor said to start a Codex session.
func TestRootNextFollowsTheFirstInstalledTool(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name string
		rows []toolRow
		want string
	}{
		{"nothing installed", []toolRow{{Driver: "claude"}, {Driver: "codex"}}, "olivares tool install claude"},
		{"claude signed out", []toolRow{{Driver: "claude", Installed: true, SignedIn: &no}}, "olivares tool login claude"},
		{"claude signed in", []toolRow{{Driver: "claude", Installed: true, SignedIn: &yes}}, "olivares session start <folder>"},
		{"only codex, signed in", []toolRow{{Driver: "claude"}, {Driver: "codex", Installed: true, SignedIn: &yes}},
			"olivares session start <folder> --tool codex"},
		{"only codex, signed out", []toolRow{{Driver: "codex", Installed: true, SignedIn: &no}}, "olivares tool login codex"},
		{"claude first", []toolRow{{Driver: "codex", Installed: true, SignedIn: &yes}, {Driver: "claude", Installed: true, SignedIn: &no}},
			"olivares tool login claude"},
		{"Gemini is signed in", []toolRow{{Driver: "gemini-cli", Installed: true, SignedIn: &yes}}, "olivares session start <folder> --tool gemini-cli"},
		{"grok has no sign-in here", []toolRow{{Driver: "grok", Installed: true}}, "olivares session start <folder> --tool grok"},
	} {
		if got := rootNextFromTools(tc.rows); got != tc.want {
			t.Errorf("%s: next = %q, want %q", tc.name, got, tc.want)
		}
	}
}
