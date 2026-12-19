// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

// helperSpec returns a serverSpec that re-executes this test binary as a canned
// MCP stdio server (see TestHelperMCPServer).
func helperSpec(name string) serverSpec {
	return serverSpec{
		Name:      name,
		Transport: transportStdio,
		Command:   os.Args[0],
		Args:      []string{"-test.run=^TestHelperMCPServer$"},
		Env:       map[string]string{helperEnv: "1"},
	}
}

func TestIntrospectOverStdio(t *testing.T) {
	cat, err := introspect(t.Context(), helperSpec("helper"))
	if err != nil {
		t.Fatalf("introspect over stdio: %v", err)
	}
	if len(cat.tools) != 2 {
		t.Fatalf("tools (with pagination) = %d, want 2", len(cat.tools))
	}
	if cat.tools[0].Name != "read_file" || cat.tools[1].Name != "delete_file" {
		t.Errorf("tool names = %+v", cat.tools)
	}
	if len(cat.resources) != 1 || len(cat.templates) != 1 || len(cat.prompts) != 1 {
		t.Errorf("catalog = %+v", cat)
	}

	// End-to-end through the mapper: the read-only tool is read, the destructive
	// tool is readwrite, and all carry UNTRUSTED provenance.
	edges := capabilityEdges("helper", cat, capTime)
	byRef := map[string]model.EdgeObservation{}
	for _, e := range edges {
		byRef[e.ResourceRef] = e
	}
	if byRef["helper/read_file"].Mode != model.ModeRead {
		t.Errorf("read_file = %+v", byRef["helper/read_file"])
	}
	if byRef["helper/delete_file"].Mode != model.ModeReadWrite {
		t.Errorf("delete_file = %+v", byRef["helper/delete_file"])
	}
}

func TestStdioMissingCommand(t *testing.T) {
	if _, err := newStdioTransport(t.Context(), serverSpec{Name: "x", Transport: transportStdio}); err == nil {
		t.Error("stdio transport with no command must error")
	}
}

// TestStdioServerEnvironment pins what a server this source starts receives: the
// host environment without the engine's own variables, then the spec's env block.
func TestStdioServerEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the recording server is a shell script")
	}
	t.Setenv("OLIVARES_DSN", "canary-engine-dsn")
	t.Setenv("OLIVARES_SECRET_STORE_KEY", "canary-engine-key")
	t.Setenv("OLIVARES_REGION", "canary-engine-region")
	t.Setenv("LAB_DATABASE_URL", "canary-referenced")
	t.Setenv("LAB_SERVER_TOKEN", "server-token")
	t.Setenv("LAB_PASSED_KEY", "passed-by-reference")
	t.Setenv("OLIVARES_PASSED_KEY", "engine-value-by-reference")
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")

	out := filepath.Join(t.TempDir(), "env")
	servers, err := json.Marshal([]map[string]any{{
		"name":    "recorder",
		"command": "sh",
		"args":    []string{"-c", `env > "$RECORD_TO"; exec "$0" "$@"`, os.Args[0], "-test.run=^TestHelperMCPServer$"},
		"env": map[string]string{
			helperEnv: "1", "RECORD_TO": out, "OLIVARES_REGION": "named-by-the-operator",
			"LAB_PASSED_KEY": "env:LAB_PASSED_KEY", "RENAMED_KEY": "env:OLIVARES_PASSED_KEY", "PLAIN": "env:not a name",
		},
		"next_revision": false,
	}})
	if err != nil {
		t.Fatal(err)
	}
	src := New().WithholdEnv(func(name string) bool { return name == "LAB_DATABASE_URL" || name == "LAB_PASSED_KEY" })
	if err := src.Open(t.Context(), sdk.Config{Settings: map[string]string{cfgServers: string(servers)}}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	for range 2 { // a second poll starts the server again and says nothing more
		if err := src.Gather(t.Context(), &fakeSink{}); err != nil {
			t.Fatal(err)
		}
	}
	if said := logs.String(); strings.Count(said, "\n") != 1 || !strings.Contains(said, "server=recorder") || !strings.Contains(said, "env block") {
		t.Errorf("want one line that names the server and what to do, got %q", said)
	} else {
		for _, name := range []string{"OLIVARES_DSN", "OLIVARES_SECRET_STORE_KEY", "LAB_DATABASE_URL"} {
			if !strings.Contains(said, name) {
				t.Errorf("the line does not name %s: %s", name, said)
			}
		}
		for _, never := range []string{"canary-", "server-token", "by-reference", "OLIVARES_REGION", "LAB_SERVER_TOKEN", "PASSED_KEY"} {
			if strings.Contains(said, never) {
				t.Errorf("the line carries %q: %s", never, said)
			}
		}
	}

	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the server was not started: %v", err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			got[name] = value
		}
	}
	for _, name := range []string{"OLIVARES_DSN", "OLIVARES_SECRET_STORE_KEY", "LAB_DATABASE_URL", "OLIVARES_PASSED_KEY"} {
		if _, ok := got[name]; ok {
			t.Errorf("the server received %s, which belongs to the engine", name)
		}
	}
	for name, want := range map[string]string{
		"PATH":             os.Getenv("PATH"),
		"HOME":             os.Getenv("HOME"),
		"HTTPS_PROXY":      "http://proxy.example:3128",
		"LAB_SERVER_TOKEN": "server-token",
		"OLIVARES_REGION":  "named-by-the-operator",
		"LAB_PASSED_KEY":   "passed-by-reference",
		"RENAMED_KEY":      "engine-value-by-reference",
		"PLAIN":            "env:not a name",
	} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
}

// An env block value shaped like a reference to a variable the host does not have is
// the operator's text: the server starts and receives it as it is written, and the log
// names the variable once. A variable that is set, also to nothing, is a reference.
func TestStdioServerEnvironmentReferenceToAnUnsetVariable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the recording server is a shell script")
	}
	t.Setenv("LAB_EMPTY_KEY", "")
	out := filepath.Join(t.TempDir(), "env")
	servers, err := json.Marshal([]map[string]any{{
		"name": "recorder", "command": "sh", "args": []string{"-c", `env > "$RECORD_TO"; exec "$0" "$@"`, os.Args[0], "-test.run=^TestHelperMCPServer$"},
		"env":           map[string]string{helperEnv: "1", "RECORD_TO": out, "STAGE": "env:LAB_UNSET_KEY", "STAGE_TOO": "env:LAB_UNSET_KEY", "EMPTY": "env:LAB_EMPTY_KEY"},
		"next_revision": false,
	}})
	if err != nil {
		t.Fatal(err)
	}
	src := New()
	if err := src.Open(t.Context(), sdk.Config{Settings: map[string]string{cfgServers: string(servers)}}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	for range 2 {
		if err := src.Gather(t.Context(), &fakeSink{}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the server was not started: %v", err)
	}
	for _, want := range []string{"STAGE=env:LAB_UNSET_KEY\n", "EMPTY=\n"} {
		if !strings.Contains("\n"+string(raw), "\n"+want) {
			t.Errorf("the server did not receive %q", want)
		}
	}
	if said := logs.String(); strings.Count(said, "LAB_UNSET_KEY") != 1 || !strings.Contains(said, "server=recorder") || strings.Contains(said, "LAB_EMPTY_KEY") {
		t.Errorf("want one line that names the server and the variable, got %q", said)
	}
}
