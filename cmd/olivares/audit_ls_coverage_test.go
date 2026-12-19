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
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestAuditTimeCoverage(t *testing.T) {
	rfcInput := "2026-06-15T14:22:33.123456Z"
	rfcParsed, err := time.Parse(time.RFC3339Nano, rfcInput)
	if err != nil {
		t.Fatal(err)
	}
	goStringInput := "2026-06-15 14:22:33.123456 +0000 UTC"
	goStringParsed, err := time.Parse("2006-01-02 15:04:05.999999999 -0700 MST", goStringInput)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "RFC3339Nano timestamp formats in local time",
			in:   rfcInput,
			want: rfcParsed.Local().Format("2006-01-02 15:04:05"),
		},
		{
			name: "Go time.String layout formats in local time",
			in:   goStringInput,
			want: goStringParsed.Local().Format("2006-01-02 15:04:05"),
		},
		{
			name: "unparseable timestamp is returned verbatim",
			in:   "not-a-timestamp",
			want: "not-a-timestamp",
		},
		{
			name: "empty string is returned verbatim",
			in:   "",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := auditTime(tc.in); got != tc.want {
				t.Errorf("auditTime(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestAuditListCmdMetadataAndLimitValidation(t *testing.T) {
	cmd := auditListCmd()
	if cmd.Use != "ls" {
		t.Errorf("Use = %q, want ls", cmd.Use)
	}
	if !slices.Equal(cmd.Aliases, []string{"list", "recent"}) {
		t.Errorf("Aliases = %v, want [list recent]", cmd.Aliases)
	}
	for _, flagName := range []string{"limit", "system", "all"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Errorf("missing expected flag --%s", flagName)
		}
	}

	invalidLimits := []string{"0", "-5", "201"}
	for _, lim := range invalidLimits {
		t.Run("limit="+lim, func(t *testing.T) {
			c := auditListCmd()
			c.SetOut(&bytes.Buffer{})
			c.SetErr(&bytes.Buffer{})
			c.SetArgs([]string{"--limit", lim})
			err := c.Execute()
			if err == nil {
				t.Fatalf("expected usage error for --limit %s", lim)
			}
			if got := exitcode.From(err); got != exitcode.Usage {
				t.Errorf("exitcode.From(%v) = %d, want Usage (%d)", err, got, exitcode.Usage)
			}
		})
	}
}

func TestAuditRecentEventsCoverage(t *testing.T) {
	t.Run("tenant ledger paginates, trims to limit, reverses newest-first, and excludes audit.read", func(t *testing.T) {
		var seenPaths []string
		var seenQueries []url.Values
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenPaths = append(seenPaths, r.URL.Path)
			seenQueries = append(seenQueries, r.URL.Query())
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("limit") == "1" {
				_, _ = w.Write([]byte(`{"head_seq":100}`))
				return
			}
			switch r.URL.Query().Get("from") {
			case "85":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []auditRow{
						{Seq: 97, Action: "a.1", Actor: "u1", TargetKind: "session", TargetID: "s1"},
						{Seq: 98, Action: "a.2", Actor: "u2", TargetKind: "session", TargetID: "s2"},
					},
					"next_from": 99,
					"has_more":  true,
				})
			case "99":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []auditRow{
						{Seq: 99, Action: "a.3", Actor: "u3", TargetKind: "session", TargetID: "s3"},
						{Seq: 100, Action: "a.4", Actor: "u4", TargetKind: "session", TargetID: "s4"},
					},
					"next_from": 0,
					"has_more":  false,
				})
			default:
				t.Errorf("unexpected from=%q", r.URL.Query().Get("from"))
				http.Error(w, "unexpected from", http.StatusBadRequest)
			}
		}))
		defer srv.Close()

		cfg := &agentClientConfig{
			server:   srv.URL,
			token:    "audit-ls-token-12345",
			tenant:   "tenant-audit-1",
			timeout:  5 * time.Second,
			resolved: cliResolvedConfig{Server: srv.URL, Token: "audit-ls-token-12345", Tenant: "tenant-audit-1"},
		}
		rows, complete, err := auditRecentEvents(context.Background(), cfg, false, false, 3, nil)
		if err != nil {
			t.Fatalf("auditRecentEvents: %v", err)
		}
		if !complete {
			t.Error("complete = false, want true")
		}
		if len(rows) != 3 {
			t.Fatalf("len(rows) = %d, want 3", len(rows))
		}
		if rows[0].Seq != 100 || rows[1].Seq != 99 || rows[2].Seq != 98 {
			t.Errorf("rows order = [%d %d %d], want [100 99 98]", rows[0].Seq, rows[1].Seq, rows[2].Seq)
		}
		for _, p := range seenPaths {
			if p != "/v1/audit" {
				t.Errorf("path = %q, want /v1/audit", p)
			}
		}
		if len(seenQueries) < 2 || seenQueries[1].Get("exclude_action") != "audit.read" {
			t.Errorf("expected exclude_action=audit.read on page query, got %v", seenQueries)
		}
	})

	t.Run("system ledger with all=true and filters starts from seq 1 and omits exclude_action", func(t *testing.T) {
		var pageQuery url.Values
		var pagePath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("limit") == "1" {
				_, _ = w.Write([]byte(`{"head_seq":500}`))
				return
			}
			pagePath = r.URL.Path
			pageQuery = r.URL.Query()
			_, _ = w.Write([]byte(`{"items":[],"next_from":0,"has_more":false}`))
		}))
		defer srv.Close()

		cfg := &agentClientConfig{
			server:   srv.URL,
			token:    "audit-ls-token-12345",
			tenant:   "tenant-audit-1",
			timeout:  5 * time.Second,
			resolved: cliResolvedConfig{Server: srv.URL, Token: "audit-ls-token-12345", Tenant: "tenant-audit-1"},
		}
		rows, complete, err := auditRecentEvents(context.Background(), cfg, true, true, 10, url.Values{"actor": {"alice"}})
		if err != nil {
			t.Fatalf("auditRecentEvents: %v", err)
		}
		if !complete {
			t.Error("complete = false, want true")
		}
		if rows == nil || len(rows) != 0 {
			t.Errorf("rows = %#v, want non-nil empty slice", rows)
		}
		if pagePath != "/v1/audit/system" {
			t.Errorf("path = %q, want /v1/audit/system", pagePath)
		}
		if pageQuery.Get("from") != "1" {
			t.Errorf("from = %q, want 1 when filter is set", pageQuery.Get("from"))
		}
		if pageQuery.Get("actor") != "alice" {
			t.Errorf("actor = %q, want alice", pageQuery.Get("actor"))
		}
		if pageQuery.Get("exclude_action") != "" {
			t.Errorf("exclude_action = %q, want empty when all=true", pageQuery.Get("exclude_action"))
		}
	})

	t.Run("stops at auditFilterPages with complete=false when server keeps reporting has_more", func(t *testing.T) {
		pages := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("limit") == "1" {
				_, _ = w.Write([]byte(`{"head_seq":10}`))
				return
			}
			pages++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":     []auditRow{{Seq: int64(pages), Action: "evt"}},
				"next_from": pages + 1,
				"has_more":  true,
			})
		}))
		defer srv.Close()

		cfg := &agentClientConfig{
			server:   srv.URL,
			token:    "audit-ls-token-12345",
			tenant:   "tenant-audit-1",
			timeout:  5 * time.Second,
			resolved: cliResolvedConfig{Server: srv.URL, Token: "audit-ls-token-12345", Tenant: "tenant-audit-1"},
		}
		rows, complete, err := auditRecentEvents(context.Background(), cfg, false, false, 2, nil)
		if err != nil {
			t.Fatalf("auditRecentEvents: %v", err)
		}
		if complete {
			t.Error("complete = true, want false after hitting auditFilterPages cap")
		}
		if pages != auditFilterPages {
			t.Errorf("pages fetched = %d, want %d", pages, auditFilterPages)
		}
		if len(rows) != 2 || rows[0].Seq != int64(auditFilterPages) || rows[1].Seq != int64(auditFilterPages-1) {
			t.Errorf("rows = %+v, want newest two scanned rows", rows)
		}
	})

	t.Run("invalid JSON from head or page endpoint returns error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{broken`))
		}))
		defer srv.Close()

		cfg := &agentClientConfig{
			server:   srv.URL,
			token:    "audit-ls-token-12345",
			tenant:   "tenant-audit-1",
			timeout:  5 * time.Second,
			resolved: cliResolvedConfig{Server: srv.URL, Token: "audit-ls-token-12345", Tenant: "tenant-audit-1"},
		}
		if _, _, err := auditRecentEvents(context.Background(), cfg, false, false, 5, nil); err == nil {
			t.Fatal("expected JSON unmarshal error, got nil")
		}
	})
}

func TestAuditListCmdEndToEndJSONAndText(t *testing.T) {
	t.Setenv("OLIVARES_CLI_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("limit") == "1" {
			_, _ = w.Write([]byte(`{"head_seq":2}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []auditRow{
				{Seq: 1, OccurredAt: "2026-06-15T10:00:00Z", Actor: "alice", Action: "policy.update", TargetKind: "policy", TargetID: "p-1"},
				{Seq: 2, OccurredAt: "2026-06-15T10:01:00Z", Actor: "bob", Action: "system.boot", TargetKind: "engine"},
			},
			"next_from": 0,
			"has_more":  false,
		})
	}))
	defer srv.Close()

	var jsonOut bytes.Buffer
	root := &cobra.Command{Use: "olivares"}
	root.PersistentFlags().VarP(&outputFlagValue{}, "output", "o", "")
	root.AddCommand(auditListCmd())
	root.SetOut(&jsonOut)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{
		"ls",
		"--server", srv.URL,
		"--token", "audit-ls-token-12345",
		"--tenant", "tenant-audit-1",
		"-o", "json",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("audit ls -o json: %v", err)
	}
	var got []auditRow
	if err := json.Unmarshal(jsonOut.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal json output: %v", err)
	}
	if len(got) != 2 || got[0].Seq != 2 || got[1].Seq != 1 {
		t.Fatalf("got rows = %+v, want seq [2, 1]", got)
	}

	var textOut bytes.Buffer
	textCmd := auditListCmd()
	textCmd.SetOut(&textOut)
	textCmd.SetErr(&bytes.Buffer{})
	textCmd.SetArgs([]string{
		"--server", srv.URL,
		"--token", "audit-ls-token-12345",
		"--tenant", "tenant-audit-1",
	})
	if err := textCmd.Execute(); err != nil {
		t.Fatalf("audit ls text: %v", err)
	}
	if !strings.Contains(textOut.String(), "policy.update") || !strings.Contains(textOut.String(), "policy p-1") {
		t.Errorf("text output missing expected rows: %q", textOut.String())
	}
}
