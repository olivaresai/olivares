// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	coreruntime "github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/sdk"
)

// TestMCPSourceServerDoesNotInheritTheEnginesEnv pins the composition: a server the
// "mcp" source of this binary starts gets the host's environment without what the
// engine reads as a credential, what its service manager gave it, and what its
// configuration references, also when nothing has resolved the reference yet. A
// variable its env block names arrives. It runs in a process of its own, whose real
// environment holds the canaries and whose referenced names die with it.
func TestMCPSourceServerDoesNotInheritTheEnginesEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the recording server is a shell script")
	}
	const inChild = "LAB_MCP_ENV_CHILD"
	engines := []string{
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "VAULT_TOKEN", "PGPASSWORD", "PGSSLPASSWORD", "PGPASSFILE", "PGSERVICEFILE",
		"DATABASE_URL", "OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS", "OTEL_EXPORTER_OTLP_METRICS_HEADERS",
		"NOTIFY_SOCKET", "WATCHDOG_USEC", "WATCHDOG_PID", "LISTEN_FDS", "LISTEN_PID", "LISTEN_FDNAMES", "CREDENTIALS_DIRECTORY",
		"OLIVARES_LAB_KEY", "LAB_FILE_REFERENCE", "LAB_NESTED_REFERENCE", "LAB_ROSTER_REFERENCE", "LAB_DISABLED_REFERENCE", "LAB_DESTINATION_REFERENCE",
	}
	hosts := []string{"AWS_REGION", "SSH_AUTH_SOCK", "KUBECONFIG", "GOOGLE_APPLICATION_CREDENTIALS", "LAB_SERVER_TOKEN"}
	if os.Getenv(inChild) == "" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$") // #nosec G204 -- this test binary
		cmd.Env = append(os.Environ(), inChild+"=1")
		for _, name := range append(engines, hosts...) {
			cmd.Env = append(cmd.Env, name+"=canary-"+name)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	config := filepath.Join(t.TempDir(), "sources.json")
	if err := os.WriteFile(config, []byte(`{"sources":[{"name":"later","kind":"github","config":{"token":"env:LAB_FILE_REFERENCE","path":"env:PATH"}}],
		"connector_trust":{"anchors":[{"note":"env:LAB_NESTED_REFERENCE"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := loadOperatorJSONConfig("OLIVARES_SOURCES_CONFIG", config, &doc); err != nil {
		t.Fatal(err)
	}
	newConnectorDispatcher(nil, nil, quietLog()).setStored([]notifyDestinationSpec{{Name: "chat", Kind: "slack", Config: map[string]string{"token": "env:LAB_DESTINATION_REFERENCE"}}}, quietLog())

	// The server starts before the roster's later row, whose reference is not resolved yet.
	sr, store, _ := newReconcilerHarness(t)
	putRow(t, store, model.SourceDef{Name: "a-servers", Kind: "mcp", Tenant: "acme", Enabled: true})
	putRow(t, store, model.SourceDef{Name: "z-later", Kind: "github", Tenant: "acme", Enabled: true, Config: map[string]string{"token": "env:LAB_ROSTER_REFERENCE"}})
	putRow(t, store, model.SourceDef{Name: "z-off", Kind: "github", Tenant: "acme", Config: map[string]string{"token": "env:LAB_DISABLED_REFERENCE"}})
	var got map[string]string
	prepare := sr.prepare
	sr.prepare = func(ctx context.Context, def model.SourceDef) (*coreruntime.PreparedSource, sdk.Config, string) {
		if def.Kind == "mcp" {
			got = recordedMCPEnvironment(t)
		}
		return prepare(ctx, def)
	}
	if _, err := sr.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}

	for _, name := range engines {
		if _, ok := got[name]; ok {
			t.Errorf("the server received %s, which belongs to the engine", name)
		}
	}
	for _, name := range hosts {
		if got[name] != "canary-"+name {
			t.Errorf("the server did not receive %s, which is the host's", name)
		}
	}
	for name, want := range map[string]string{"PATH": os.Getenv("PATH"), "PASSED": "canary-AWS_SECRET_ACCESS_KEY", "PLAIN": "as written"} {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
}

// recordedMCPEnvironment starts a server through the "mcp" source and returns the
// environment it was given.
func recordedMCPEnvironment(t *testing.T) map[string]string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "env")
	servers, err := json.Marshal([]map[string]any{{
		"name": "recorder", "command": "sh", "args": []string{"-c", `env > "$RECORD_TO"`},
		"env": map[string]string{"RECORD_TO": out, "PASSED": "env:AWS_SECRET_ACCESS_KEY", "PLAIN": "as written"}, "next_revision": false,
	}})
	if err != nil {
		t.Fatal(err)
	}
	conn, ok := buildInProcSource("mcp")
	if !ok {
		t.Fatal(`kind "mcp" is not wired`)
	}
	defer func() { _ = conn.Close(t.Context()) }()
	if err := conn.Open(t.Context(), sdk.Config{Settings: map[string]string{"servers": string(servers), "timeout": "5s"}}); err != nil {
		t.Fatal(err)
	}
	// The recorder answers no handshake; that it ran is what this test needs.
	_ = conn.Gather(t.Context(), &sessionMCPObservationSink{})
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
	return got
}
