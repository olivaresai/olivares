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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Helpers the tests of every edition share, moved unchanged from the tests of commands
// the Community export withholds (eventing, MCP, the inference proxy, the model stack).

// runLeafCLI executes the real root command — the only place `-o/--output` is
// registered — and keeps stdout and stderr in SEPARATE buffers.
//
// Separate buffers are load-bearing, not tidiness. The `--format`/`--json`
// deprecation warnings and confirmDestructive's prompt both go to stderr, so a
// harness that merges the two (runCLI in cmd_sources_plan_test.go does, on
// purpose, for its own subject) cannot make a byte-exact claim about stdout at
// all: it would be asserting stdout PLUS whatever stderr happened to interleave.
func runLeafCLI(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := newRootCmd()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	root.SetContext(context.Background())
	prepareCompositionTestBoot(t)
	_, err := root.ExecuteC()
	return out.String(), errOut.String(), err
}

// leafJSONKeys decodes one leaf's JSON pane and returns its sorted top-level
// key set.
//
// It decodes into map[string]any rather than into the command's own struct, and
// that is the point. Unmarshalling into the struct would IGNORE a renamed key
// and silently zero it, so the mutant that matters most — a key the operator's
// script reads by name, gone — would survive with the test still green. The key
// set is also what makes the assertion impossible to satisfy from the text
// pane: prose is not a JSON object.
func leafJSONKeys(t *testing.T, stdout string) (map[string]any, []string) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("the -o json pane did not emit ONE parseable JSON object (%v); stdout was:\n%s", err, stdout)
	}
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return doc, keys
}

// wantKeys fails naming the difference, so a mutant reports WHICH key moved.
func wantKeys(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") == strings.Join(want, ",") {
		return
	}
	t.Fatalf("%s -o json top-level keys = [%s], want [%s] — a script reads these BY NAME, so a rename is a break",
		what, strings.Join(got, ","), strings.Join(want, ","))
}

// wantString / wantBool / wantNumber pin the VALUE TYPE as well as the value.
// A key kept with its type changed (a count emitted as "0" instead of 0) breaks
// every consumer while leaving the key set intact, so the key-set check alone
// would let that mutant live.
func wantString(t *testing.T, what, key string, doc map[string]any, want string) {
	t.Helper()
	got, ok := doc[key].(string)
	if !ok {
		t.Fatalf("%s -o json %q = %#v, want the STRING %q — a retyped field breaks a consumer while the key set still matches",
			what, key, doc[key], want)
	}
	if got != want {
		t.Fatalf("%s -o json %q = %q, want %q", what, key, got, want)
	}
}

func wantBool(t *testing.T, what, key string, doc map[string]any, want bool) {
	t.Helper()
	got, ok := doc[key].(bool)
	if !ok {
		t.Fatalf("%s -o json %q = %#v, want the BOOLEAN %t", what, key, doc[key], want)
	}
	if got != want {
		t.Fatalf("%s -o json %q = %t, want %t", what, key, got, want)
	}
}

func wantNumber(t *testing.T, what, key string, doc map[string]any, want float64) {
	t.Helper()
	got, ok := doc[key].(float64)
	if !ok {
		t.Fatalf("%s -o json %q = %#v, want the NUMBER %v — encoded as a string it breaks every consumer that does arithmetic on it",
			what, key, doc[key], want)
	}
	if got != want {
		t.Fatalf("%s -o json %q = %v, want %v", what, key, got, want)
	}
}

// mcpSecretEngine boots a real engine behind HTTP and returns the CLI's
// --server/--token/--tenant for its first organization's admin.
func mcpSecretEngine(t *testing.T) (*engine, []string) {
	t.Helper()
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	srv := httptest.NewServer(eng.api.Handler())
	t.Cleanup(srv.Close)
	setup, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, created, _ := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/setup", "", "",
		map[string]any{"token": setup, "email": "mcp-secret@olivares.ai", "password": "fixture-password-2026!", "organization": "MCP secret test"})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d", code)
	}
	code, login, _ := doDemoViewJSON(t, eng.api.Handler(), "POST", "/v1/auth/login", "", "",
		map[string]any{"email": "mcp-secret@olivares.ai", "password": "fixture-password-2026!"})
	token, _ := login["token"].(string)
	organization, _ := created["organization"].(map[string]any)
	tenant, _ := organization["tenant_id"].(string)
	if code != http.StatusOK || token == "" || tenant == "" {
		t.Fatalf("login = %d, token set %v, tenant %q", code, token != "", tenant)
	}
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	return eng, []string{"--server", srv.URL, "--token-file", tokenFile, "--tenant", tenant}
}

func writeInferenceProxyRawConfig(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "inferenceproxy.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("OLIVARES_INFERENCE_PROXY_CONFIG", path)
}

// withheldInThisBuild says whether args names a command this build withholds: the Community
// export does not carry its file, and the command only refuses (edition_withheld_cmds.go). A
// table shared by every edition skips such a row in that build and runs it everywhere else.
func withheldInThisBuild(args []string) bool {
	for n := len(args); n > 0; n-- {
		path := strings.Join(args[:n], " ")
		if _, listed := withheldCommands[path]; listed {
			return withheldCommandBuilders[path] == nil
		}
	}
	return false
}

// testWorkItemID is a work item id the tests of several families send.
const testWorkItemID = "01989d7d-32ac-7bb0-878d-3254f349a102"

// connect returns the connection flags every case in this file shares.
func connect(server string) []string {
	return []string{"--server", server, "--token", "secret-token", "--tenant", "tenant-a"}
}

func withConnect(server string, args ...string) []string {
	return append(append([]string(nil), args...), connect(server)...)
}

// prepareModelstackCLITest isolates the client configuration so a real
// ~/.config/olivares on the machine running the suite cannot supply a server, a
// token or a tenant. Without this the negative cases below are worthless: a test
// asserting "refused without a credential" passes for the wrong reason on a
// laptop that has one.
func prepareModelstackCLITest(t *testing.T) {
	t.Helper()
	t.Setenv(cliConfigOverrideEnv, filepath.Join(t.TempDir(), "missing-config.yaml"))
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Setenv("OLIVARES_TOKEN", "")
	t.Setenv("OLIVARES_TENANT", "")
}

// withholdsCommands says whether this build withholds any command (the Community export).
func withholdsCommands() bool {
	for path := range withheldCommands {
		if withheldCommandBuilders[path] == nil {
			return true
		}
	}
	return false
}
