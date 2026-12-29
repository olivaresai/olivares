// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestProviderMineCLIAddListRotateTestRemoveAndRefusals(t *testing.T) {
	const (
		testTenant = "01950000-0000-7000-8000-000000000099"
		testBearer = "member-bearer-token"
		rawSecret1 = "sk-ant-cli-personal-secret-1122"
		rawSecret2 = "sk-ant-cli-personal-secret-7788"
	)

	var lastMethod, lastPath string
	var lastBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod, lastPath = r.Method, r.URL.Path
		lastBody = nil
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == ownVendorKeysPath+"/vendors":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"ref": "anthropic", "title": "Anthropic", "kind": "anthropic"},
					{"ref": "deepseek-anthropic", "title": "DeepSeek (Claude Code)", "kind": "anthropic", "preset": "deepseek-anthropic"},
				},
				"custom_endpoints_allowed": false,
				"policy":                   map[string]any{"allowed": true},
			})
		case r.Method == http.MethodPost && r.URL.Path == ownVendorKeysPath:
			if base, _ := lastBody["base_url"].(string); base != "" {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"code":    "custom_endpoint_forbidden",
						"message": "custom or local model endpoints require sessions:provider:write; ask an organization administrator to assign a custom role with sessions:provider:write or the editor role",
					},
				})
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"provider_ref": "prv_mine_01",
				"kind":         "anthropic",
				"display_name": "My Anthropic",
				"key_hint":     "…1122",
				"state":        "active",
				"own":          true,
			})
		case r.Method == http.MethodGet && r.URL.Path == ownVendorKeysPath:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"provider_ref": "prv_mine_01", "kind": "anthropic", "display_name": "My Anthropic", "key_hint": "…1122", "state": "active", "own": true},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == ownVendorKeysPath+"/prv_mine_01":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"provider_ref": "prv_mine_01",
				"kind":         "anthropic",
				"display_name": "My Anthropic",
				"key_hint":     "…7788",
				"state":        "active",
				"own":          true,
			})
		case r.Method == http.MethodPost && r.URL.Path == ownVendorKeysPath+"/prv_mine_01/test":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"provider_ref": "prv_mine_01",
				"kind":         "anthropic",
				"probe_state":  "ok",
				"own":          true,
			})
		case r.Method == http.MethodDelete && r.URL.Path == ownVendorKeysPath+"/prv_mine_01":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"provider_ref": "prv_mine_01",
				"kind":         "anthropic",
				"state":        "revoked",
				"own":          true,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	runMine := func(stdin string, args ...string) (string, error) {
		cmd := newProviderMineCmd()
		var out, errBuf bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errBuf)
		if stdin != "" {
			cmd.SetIn(strings.NewReader(stdin))
		}
		fullArgs := append(args, "--server", srv.URL, "--token", testBearer, "--tenant", testTenant)
		cmd.SetArgs(fullArgs)
		err := cmd.Execute()
		return out.String(), err
	}

	// 1. List known vendors.
	out, err := runMine("", "vendors")
	if err != nil || !strings.Contains(out, "anthropic") || !strings.Contains(out, "deepseek-anthropic") {
		t.Fatalf("mine vendors = %q, err=%v", out, err)
	}

	// 2. Add known-vendor key via stdin; secret never printed in output, no doubled ellipsis.
	out, err = runMine(rawSecret1+"\n", "add", "--kind", "anthropic", "--name", "My Anthropic", "--no-test")
	if err != nil || !strings.Contains(out, "prv_mine_01") || !strings.Contains(out, "…1122") || strings.Contains(out, "……") || strings.Contains(out, rawSecret1) {
		t.Fatalf("mine add = %q, err=%v", out, err)
	}
	if lastMethod != http.MethodPost || lastBody["api_key"] != rawSecret1 {
		t.Fatalf("unexpected add request: %s %s %+v", lastMethod, lastPath, lastBody)
	}

	// 3. Custom base_url refusal surfaces 403 Auth exit code naming sessions:provider:write.
	_, err = runMine(rawSecret1+"\n", "add", "--kind", "anthropic", "--base-url", "https://custom.example/v1", "--no-test")
	if err == nil || exitcode.From(err) != exitcode.Auth || !strings.Contains(err.Error(), "sessions:provider:write") {
		t.Fatalf("mine add custom base-url = %v (code=%d), want Auth naming sessions:provider:write", err, exitcode.From(err))
	}

	// 4. List own personal keys.
	out, err = runMine("", "ls")
	if err != nil || !strings.Contains(out, "prv_mine_01") || !strings.Contains(out, "…1122") || strings.Contains(out, "……") {
		t.Fatalf("mine ls = %q, err=%v", out, err)
	}

	// 5. Rotate/replace personal key via stdin.
	out, err = runMine(rawSecret2+"\n", "rotate", "prv_mine_01")
	if err != nil || !strings.Contains(out, "…7788") || strings.Contains(out, "……") || strings.Contains(out, rawSecret2) {
		t.Fatalf("mine rotate = %q, err=%v", out, err)
	}

	// 6. Test personal key connection probe.
	out, err = runMine("", "test", "prv_mine_01")
	if err != nil || !strings.Contains(out, "prv_mine_01: ok") {
		t.Fatalf("mine test = %q, err=%v", out, err)
	}

	// 7. Remove requires --yes confirmation, then revokes cleanly.
	if _, err := runMine("", "rm", "prv_mine_01"); exitcode.From(err) != exitcode.Usage {
		t.Fatalf("mine rm without --yes = %v, want Usage", err)
	}
	out, err = runMine("", "rm", "prv_mine_01", "--yes")
	if err != nil || !strings.Contains(out, "Removed personal key prv_mine_01") {
		t.Fatalf("mine rm --yes = %q, err=%v", out, err)
	}
}
