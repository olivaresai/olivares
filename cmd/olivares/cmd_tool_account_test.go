// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestToolAccountSelectionReachesLoginAndStatus(t *testing.T) {
	for _, verb := range []string{"login", "status"} {
		t.Run(verb, func(t *testing.T) {
			var starts, statusReads, pages int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reply := func(code int, v any) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(code)
					_ = json.NewEncoder(w).Encode(v)
				}
				switch r.URL.Path {
				case providerAccountsPath:
					pages++
					if r.URL.Query().Get("cursor") == "" {
						reply(200, map[string]any{"items": []any{}, "has_more": true, "cursor": "next"})
						return
					}
					reply(200, map[string]any{"items": []map[string]any{{"account_ref": "ppf_second", "name": "claude-b", "driver": "claude", "state": "active"}}, "has_more": false})
				case agentToolsPath + "/sign-in":
					if r.Method == "GET" {
						statusReads++
						if r.URL.Query().Get("account_ref") != "ppf_second" || r.URL.Query().Get("tenant_id") != "tenant-a" {
							t.Errorf("status selected another home: %s", r.URL.RawQuery)
						}
						reply(200, map[string]any{"driver": "claude", "installed": true, "signed_in": false})
						return
					}
					starts++
					var in map[string]any
					_ = json.NewDecoder(r.Body).Decode(&in)
					if in["account_ref"] != "ppf_second" || in["tenant_id"] != "tenant-a" || in["driver"] != "claude" {
						t.Errorf("login selected another home: %v", in)
					}
					reply(202, map[string]any{"id": "login-b", "state": "signed_in", "url": "https://claude.com/fixture"})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					reply(404, map[string]any{})
				}
			}))
			defer server.Close()
			args := []string{"tool", verb}
			if verb == "login" {
				args = append(args, "claude")
			}
			args = append(args, "--account", "claude-b")
			args = append(args, sessionCreds(server.URL)...)
			out, errout, err := execSessionCLI(t, strings.NewReader(""), args...)
			if err != nil {
				t.Fatalf("%s: %v %s", verb, err, errout)
			}
			if statusReads != 1 || pages != 2 || (verb == "login" && starts != 1) || (verb == "status" && starts != 0) {
				t.Fatalf("wrong requests: pages=%d status=%d starts=%d", pages, statusReads, starts)
			}
			if verb == "status" && (!strings.Contains(out, "claude-b") || !strings.Contains(out, "not signed in")) {
				t.Fatalf("status = %q", out)
			}
		})
	}
}

func TestToolAccountSelectionRefusesAmbiguousNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != providerAccountsPath {
			t.Errorf("ambiguous name reached %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"account_ref": "ppf_a", "name": "claude-b", "driver": "claude"}, {"account_ref": "ppf_b", "name": "claude-b", "driver": "claude"}}})
	}))
	defer server.Close()
	_, _, err := execSessionCLI(t, nil, append([]string{"tool", "login", "claude", "--account", "claude-b"}, sessionCreds(server.URL)...)...)
	if exitcode.From(err) != exitcode.Conflict {
		t.Fatalf("ambiguous account = %v, want conflict", err)
	}
}

func TestToolAccountSelectionNeverFallsBackToDefault(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile map[string]any
	}{
		{"missing reference", map[string]any{"driver": "claude"}},
		{"another reference", map[string]any{"profile_ref": "ppf_another", "driver": "claude"}},
		{"missing driver", map[string]any{"profile_ref": "ppf_selected"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/m/sessions/provider-profiles/ppf_selected" {
					t.Errorf("invalid account reached login: %s", r.URL.String())
				}
				_ = json.NewEncoder(w).Encode(tc.profile)
			}))
			defer server.Close()
			_, _, err := execSessionCLI(t, nil, append([]string{"tool", "status", "--account", "ppf_selected"}, sessionCreds(server.URL)...)...)
			if exitcode.From(err) != exitcode.Server {
				t.Fatalf("invalid account = %v, want server refusal", err)
			}
		})
	}
}

func TestToolAccountStatusOffersAValidInstallCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == providerAccountsPath {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"account_ref": "ppf_a", "name": "claude-b", "driver": "claude"}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"driver": "claude", "installed": false, "signed_in": false})
	}))
	defer server.Close()
	out, _, err := execSessionCLI(t, nil, append([]string{"tool", "status", "--account", "claude-b"}, sessionCreds(server.URL)...)...)
	if err != nil || !strings.Contains(out, "olivares tool install claude") || strings.Contains(out, "install claude --account") {
		t.Fatalf("invalid install guidance: %q (%v)", out, err)
	}
}

// The tools `tool login` accepts are the ones whose facts declare a sign-in. Its
// usage line and its refusal are built from them, so a tool that gains a sign-in
// needs no edit here; the sentences themselves still name the ten of today (Muse Code,
// Kimi Code and GitHub Copilot sign in with a device code, core/driverfacts LoginHosts).
func TestToolLoginNamesTheToolsThatCanSignIn(t *testing.T) {
	if want := "login <claude|codex|grok|opencode|gemini|cursor|antigravity|muse-code|kimi-code|github-copilot>"; newToolLoginCmd().Use != want {
		t.Errorf("Use = %q, want %q", newToolLoginCmd().Use, want)
	}
	_, _, err := execSessionCLI(t, nil, "tool", "login", "ollama", "--server", "http://127.0.0.1:1", "--token", "t", "--tenant", "tenant-a")
	if exitcode.From(err) != exitcode.Usage || err == nil || !strings.Contains(err.Error(), "Use claude, codex, grok, opencode, gemini, cursor, antigravity, muse-code, kimi-code or github-copilot.") {
		t.Errorf("login of a tool without sign-in = %v, want a usage refusal that lists the tools that can", err)
	}
}

// `tool login --method <id>` sends the method id with the start. An id the
// engine does not know is refused with its list and exits with the usage code.
func TestToolLoginMethodReachesTheEngine(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"driver": "opencode", "installed": true, "signed_in": false})
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "POST":
			sent = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&sent)
			if sent["method"] != "chatgpt-headless" {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":{"code":"bad_request","message":"OpenCode has no sign-in method \"browser\". Use one of: chatgpt-headless."}}`))
				return
			}
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "login-m", "state": "signed_in"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()

	_, errb, err := execSessionCLI(t, nil, append([]string{"tool", "login", "opencode", "--method", "chatgpt-headless"}, sessionCreds(server.URL)...)...)
	if err != nil || sent["method"] != "chatgpt-headless" || sent["driver"] != "opencode" {
		t.Fatalf("login with a method: %v %s sent=%v", err, errb, sent)
	}

	sent = nil
	_, _, err = execSessionCLI(t, nil, append([]string{"tool", "login", "opencode", "--method", "browser"}, sessionCreds(server.URL)...)...)
	if exitcode.From(err) != exitcode.Usage || err == nil || !strings.Contains(err.Error(), "chatgpt-headless") {
		t.Fatalf("unknown method = %v (exit %d), want a usage refusal that lists the valid ids", err, exitcode.From(err))
	}

	// Without --method the body carries none: the call is what it always was.
	sent = nil
	_, _, _ = execSessionCLI(t, nil, append([]string{"tool", "login", "opencode"}, sessionCreds(server.URL)...)...)
	if _, has := sent["method"]; has {
		t.Fatalf("a login without --method sent a method: %v", sent)
	}
}

// : without --method the CLI starts the first method the engine lists, which
// for OpenCode is its own provider; a status without methods sends none.
func TestToolLoginStartsTheFirstListedMethod(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"driver": "opencode", "installed": true, "signed_in": false, "methods": []map[string]any{
				{"id": "opencode", "label": "OpenCode Zen and free models (API key)", "key": true},
				{"id": "chatgpt-headless", "label": "ChatGPT Pro/Plus (headless)", "default": true},
			}})
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "POST":
			sent = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&sent)
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "login-f", "state": "signed_in"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	if _, errb, err := execSessionCLI(t, nil, append([]string{"tool", "login", "opencode"}, sessionCreds(server.URL)...)...); err != nil || sent["method"] != "opencode" {
		t.Fatalf("login without --method: %v %s sent=%v, want the first listed method", err, errb, sent)
	}
	if _, errb, err := execSessionCLI(t, nil, append([]string{"tool", "login", "opencode", "--method", "chatgpt-headless"}, sessionCreds(server.URL)...)...); err != nil || sent["method"] != "chatgpt-headless" {
		t.Fatalf("login with --method: %v %s sent=%v", err, errb, sent)
	}
}

// At a terminal the key is read with echo off, and echo is back on once it was
// read; the key is sent to the engine as typed and never printed.
func TestToolLoginReadsTheKeyWithEchoOffAtATerminal(t *testing.T) {
	const key = "fixture-terminal-key-0123456789"
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"driver": "opencode", "installed": true, "signed_in": false})
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "POST":
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "login-k", "state": "needs_key", "url": "https://opencode.ai/auth"})
		case r.URL.Path == agentToolsPath+"/sign-in/login-k/code" && r.Method == "POST":
			sent = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&sent)
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "login-k", "state": "signed_in"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	prevTTY, prevHide := interactiveStdin, hideTerminalEcho
	t.Cleanup(func() { interactiveStdin, hideTerminalEcho = prevTTY, prevHide })
	var hidden, restored int
	interactiveStdin = func(io.Reader) bool { return true }
	hideTerminalEcho = func(io.Reader) (func(), error) {
		hidden++
		return func() { restored++ }, nil
	}
	out, errb, err := execSessionCLI(t, strings.NewReader(key+"\n"), append([]string{"tool", "login", "opencode"}, sessionCreds(server.URL)...)...)
	if err != nil || sent["code"] != key {
		t.Fatalf("key login: %v %s sent=%v", err, errb, sent)
	}
	if hidden != 1 || restored != 1 {
		t.Fatalf("echo hidden %d and restored %d times, want once each", hidden, restored)
	}
	if !strings.Contains(out, "https://opencode.ai/auth") || !strings.Contains(out, "OpenCode is signed in.") || strings.Contains(out+errb, key) {
		t.Fatalf("output = %q %q", out, errb)
	}
}

// When the engine's status cannot be read, the login still starts, without a
// method, and the CLI says that the tool's default login runs.
func TestToolLoginSaysWhenItCannotChooseTheMethod(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "GET":
			w.WriteHeader(503)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "unavailable", "message": "The tool's status could not be read."})
		case r.URL.Path == agentToolsPath+"/sign-in" && r.Method == "POST":
			sent = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&sent)
			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "login-d", "state": "signed_in"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	_, errb, err := execSessionCLI(t, nil, append([]string{"tool", "login", "opencode"}, sessionCreds(server.URL)...)...)
	if err != nil || sent == nil || sent["method"] != nil {
		t.Fatalf("login: %v %s sent=%v, want a start without a method", err, errb, sent)
	}
	if !strings.Contains(errb, "default login") || !strings.Contains(errb, "--method") {
		t.Fatalf("stderr = %q, want it to say the default login runs and how to choose one", errb)
	}
}

// A non-superadmin (developer/editor) signs in their own account through the
// sessions own-account routes (/v1/m/sessions/provider-accounts/mine and
// /v1/m/sessions/provider-accounts/{ref}/sign-in) both with and without
// --account, while a viewer without sessions:own-account:write is refused 403.
func TestToolLoginOwnAccountRoutesForDeveloperAndViewer(t *testing.T) {
	t.Run("developer without --account creates/reuses own account and signs in", func(t *testing.T) {
		var mineCalls, statusCalls, startCalls, codeCalls int
		var startBody map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.URL.Path == agentToolsPath+"/sign-in":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"system:admin required"}}`))
			case r.URL.Path == providerAccountsPath+"/mine" && r.Method == "POST":
				mineCalls++
				var in map[string]any
				_ = json.NewDecoder(r.Body).Decode(&in)
				if in["driver"] != "claude" {
					t.Errorf("mine driver = %v, want claude", in["driver"])
				}
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"account_ref": "ppf_dev_own",
					"name":        "claude-dev",
					"driver":      "claude",
					"owner_id":    "usr_dev",
				})
			case r.URL.Path == providerAccountsPath+"/ppf_dev_own/sign-in" && r.Method == "GET":
				statusCalls++
				_ = json.NewEncoder(w).Encode(map[string]any{"driver": "claude", "installed": true, "signed_in": false})
			case r.URL.Path == providerAccountsPath+"/ppf_dev_own/sign-in" && r.Method == "POST":
				startCalls++
				startBody = map[string]any{}
				_ = json.NewDecoder(r.Body).Decode(&startBody)
				// OwnSignInStart strictly rejects driver, tenant_id and account_ref.
				for _, forbidden := range []string{"driver", "tenant_id", "account_ref"} {
					if _, has := startBody[forbidden]; has {
						t.Errorf("own sign-in start sent disallowed field %q: %v", forbidden, startBody)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
				}
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":    "flow-dev-1",
					"state": "needs_code",
					"url":   "https://claude.ai/oauth/authorize?state=dev",
				})
			case r.URL.Path == providerAccountsPath+"/ppf_dev_own/sign-in/flow-dev-1/code" && r.Method == "POST":
				codeCalls++
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "flow-dev-1", "state": "signed_in"})
			default:
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		out, errb, err := execSessionCLI(t, strings.NewReader("dev-code-123\n"),
			append([]string{"tool", "login", "claude"}, sessionCreds(server.URL)...)...)
		if err != nil {
			t.Fatalf("developer login failed: %v %s", err, errb)
		}
		if mineCalls != 1 || statusCalls != 1 || startCalls != 1 || codeCalls != 1 {
			t.Fatalf("calls mine=%d status=%d start=%d code=%d, want 1 each", mineCalls, statusCalls, startCalls, codeCalls)
		}
		if !strings.Contains(out, "https://claude.ai/oauth/authorize?state=dev") || !strings.Contains(out, "Claude Code is signed in.") {
			t.Fatalf("unexpected output: %q", out)
		}
	})

	t.Run("developer with --account own profile uses own-account route for login and status", func(t *testing.T) {
		for _, verb := range []string{"login", "status"} {
			t.Run(verb, func(t *testing.T) {
				var ownStatus, ownStart int
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch {
					case r.URL.Path == providerAccountsPath && r.Method == "GET":
						_ = json.NewEncoder(w).Encode(map[string]any{
							"items": []map[string]any{{
								"account_ref": "ppf_dev_own",
								"name":        "luka-claude",
								"driver":      "claude",
								"owner_id":    "usr_luka",
							}},
						})
					case r.URL.Path == providerAccountsPath+"/ppf_dev_own/sign-in" && r.Method == "GET":
						ownStatus++
						_ = json.NewEncoder(w).Encode(map[string]any{"driver": "claude", "installed": true, "signed_in": false})
					case r.URL.Path == providerAccountsPath+"/ppf_dev_own/sign-in" && r.Method == "POST":
						ownStart++
						w.WriteHeader(http.StatusAccepted)
						_ = json.NewEncoder(w).Encode(map[string]any{"id": "flow-dev-2", "state": "signed_in"})
					default:
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
						w.WriteHeader(http.StatusForbidden)
					}
				}))
				defer server.Close()

				args := []string{"tool", verb}
				if verb == "login" {
					args = append(args, "claude")
				}
				args = append(args, "--account", "luka-claude")
				args = append(args, sessionCreds(server.URL)...)
				out, errb, err := execSessionCLI(t, strings.NewReader(""), args...)
				if err != nil {
					t.Fatalf("%s --account own failed: %v %s", verb, err, errb)
				}
				if ownStatus != 1 || (verb == "login" && ownStart != 1) || (verb == "status" && ownStart != 0) {
					t.Fatalf("%s ownStatus=%d ownStart=%d", verb, ownStatus, ownStart)
				}
				if verb == "status" && !strings.Contains(out, "luka-claude") {
					t.Fatalf("status output = %q", out)
				}
			})
		}
	})

	t.Run("viewer is refused 403 on own-account sign-in", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"missing permission sessions:own-account:write"}}`))
		}))
		defer server.Close()

		_, _, err := execSessionCLI(t, nil, append([]string{"tool", "login", "claude"}, sessionCreds(server.URL)...)...)
		if exitcode.From(err) != exitcode.Auth {
			t.Fatalf("viewer login = %v (exit %d), want exitcode.Auth", err, exitcode.From(err))
		}
	})
}
