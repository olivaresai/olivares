// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestMCPGatewayLocalServerDefaultsAndTestFence(t *testing.T) {
	svc := auth.NewMCPGatewayStore(testStore(t))
	tenant := model.TenantID(model.NewID())
	var in auth.MCPGatewayServerInput
	if err := json.Unmarshal([]byte(`{"name":"Filesystem","command":"npx","args":["-y","@modelcontextprotocol/server-filesystem","."]}`), &in); err != nil {
		t.Fatal(err)
	}
	out, err := svc.PutServer(t.Context(), adminActor(), tenant, 0, "", in)
	if err != nil {
		t.Fatalf("name and command should register a disabled server: %v", err)
	}
	row := out.Servers[0]
	if row.Transport != "stdio" || row.Enabled || row.Probe.State != "never_tested" {
		t.Fatalf("unexpected defaults: %+v", row)
	}
	in = row.MCPGatewayServerInput
	in.Enabled = true
	if _, err := svc.PutServer(t.Context(), adminActor(), tenant, out.Version, row.ID, in); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
		t.Fatalf("untested server enabled: %v", err)
	}
	out, err = svc.SaveProbe(t.Context(), adminActor(), tenant, out.Version, row.ID, auth.MCPGatewayProbe{State: "ok", Tools: []auth.MCPGatewayTool{{Name: "read_file", Fingerprint: strings.Repeat("a", 64)}}})
	if err != nil {
		t.Fatal(err)
	}
	in.AllowedTools = []auth.MCPGatewayToolPolicy{{Name: "read_file", RequiredScope: "tools:read"}}
	out, err = svc.PutServer(t.Context(), adminActor(), tenant, out.Version, row.ID, in)
	if err != nil || !out.Servers[0].Enabled {
		t.Fatalf("tested local server needs no OAuth trust configuration: %v", err)
	}
	var changed auth.MCPGatewayServerInput
	_ = json.Unmarshal([]byte(`{"name":"Filesystem","command":"uvx","args":["other"],"enabled":true}`), &changed)
	if _, err := svc.PutServer(t.Context(), adminActor(), tenant, out.Version, row.ID, changed); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
		t.Fatalf("changed executable inherited test: %v", err)
	}
	changed.Enabled = false
	out, err = svc.PutServer(t.Context(), adminActor(), tenant, out.Version, row.ID, changed)
	if err != nil || out.Servers[0].Probe.State != "never_tested" {
		t.Fatalf("command change did not reset probe: %v", err)
	}
}

func TestMCPGatewayLocalServerEnvironmentIsReferenceOnly(t *testing.T) {
	for name, payload := range map[string]string{
		"argv credential":    `{"name":"Local","command":"npx","args":["--token=private-value"]}`,
		"literal secret env": `{"name":"Local","command":"npx","env":{"API_KEY":"private-value"}}`,
		"global namespace":   `{"name":"Local","command":"npx","env_secret_refs":{"API_KEY":"store:provider/key"}}`,
		"overlapping env":    `{"name":"Local","command":"npx","env":{"MODE":"test"},"env_secret_refs":{"MODE":"store:mcp/key"}}`,
		"mixed transport":    `{"name":"Local","command":"npx","url":"https://example.test/mcp"}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := auth.NewMCPGatewayStore(testStore(t))
			var in auth.MCPGatewayServerInput
			_ = json.Unmarshal([]byte(payload), &in)
			_, err := svc.PutServer(t.Context(), adminActor(), model.TenantID(model.NewID()), 0, "", in)
			if !errors.Is(err, auth.ErrMCPGatewayInvalid) || strings.Contains(err.Error(), "private-value") {
				t.Fatalf("unsafe config accepted or echoed: %v", err)
			}
		})
	}
	svc := auth.NewMCPGatewayStore(testStore(t))
	tenant := model.TenantID(model.NewID())
	in := auth.MCPGatewayServerInput{Name: "Local", Command: "npx", Env: map[string]string{"MODE": "test"}, EnvSecretRefs: map[string]string{"API_KEY": "store:mcp/key"}}
	out, err := svc.PutServer(t.Context(), adminActor(), tenant, 0, "", in)
	if err != nil {
		t.Fatal(err)
	}
	out, err = svc.SaveProbe(t.Context(), adminActor(), tenant, out.Version, out.Servers[0].ID, auth.MCPGatewayProbe{State: "ok", Tools: []auth.MCPGatewayTool{{Name: "read", Fingerprint: strings.Repeat("b", 64), ReadOnly: true}, {Name: "write", Fingerprint: strings.Repeat("c", 64)}}})
	if err != nil {
		t.Fatal(err)
	}
	in.Enabled = true
	out, err = svc.PutServer(t.Context(), adminActor(), tenant, out.Version, out.Servers[0].ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Servers[0].AllowedTools) != 2 || !out.Servers[0].AllowedTools[0].Destructive || !out.Servers[0].AllowedTools[1].Destructive {
		t.Fatalf("incorrect default authority: %+v", out.Servers[0].AllowedTools)
	}
	if out.Servers[0].ProposedAllow == nil || len(*out.Servers[0].ProposedAllow) != 1 || (*out.Servers[0].ProposedAllow)[0] != "read" {
		t.Fatal("declared read-only tool was not proposed separately from Ask authority")
	}
	in.EnvSecretRefs["API_KEY"] = "store:mcp/replacement"
	if _, err := svc.PutServer(t.Context(), adminActor(), tenant, out.Version, out.Servers[0].ID, in); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
		t.Fatalf("changed secret reference inherited test: %v", err)
	}
	in.Enabled = false
	out, err = svc.PutServer(t.Context(), adminActor(), tenant, out.Version, out.Servers[0].ID, in)
	if err != nil || out.Servers[0].ProposedAllow == nil || len(*out.Servers[0].ProposedAllow) != 0 {
		t.Fatal("changed connection retained a stale read-only proposal")
	}
	out, err = svc.Get(t.Context(), tenant)
	if err != nil || out.Servers[0].ProposedAllow == nil || *out.Servers[0].ProposedAllow == nil || len(*out.Servers[0].ProposedAllow) != 0 {
		t.Fatal("GET did not carry an empty proposal after invalidating the catalog")
	}
}

// A command server's egress profile is stored exactly as the proxy admits it,
// belongs to command servers only, and moving it withdraws the last test.
func TestMCPGatewayLocalServerEgressHosts(t *testing.T) {
	for name, payload := range map[string]string{
		"url form":       `{"name":"Local","command":"npx","egress_hosts":["https://registry.npmjs.org"]}`,
		"path":           `{"name":"Local","command":"npx","egress_hosts":["registry.npmjs.org/x"]}`,
		"wildcard":       `{"name":"Local","command":"npx","egress_hosts":["*.npmjs.org"]}`,
		"upper case":     `{"name":"Local","command":"npx","egress_hosts":["Registry.npmjs.org"]}`,
		"default port":   `{"name":"Local","command":"npx","egress_hosts":["registry.npmjs.org:443"]}`,
		"credentials":    `{"name":"Local","command":"npx","egress_hosts":["user@registry.npmjs.org"]}`,
		"duplicate":      `{"name":"Local","command":"npx","egress_hosts":["pypi.org","pypi.org"]}`,
		"empty":          `{"name":"Local","command":"npx","egress_hosts":[""]}`,
		"trailing colon": `{"name":"Local","command":"npx","egress_hosts":["registry.npmjs.org:"]}`,
		"trailing dot":   `{"name":"Local","command":"npx","egress_hosts":["registry.npmjs.org."]}`,
		"port zero":      `{"name":"Local","command":"npx","egress_hosts":["registry.npmjs.org:0"]}`,
		"port range":     `{"name":"Local","command":"npx","egress_hosts":["registry.npmjs.org:99999"]}`,
		"localhost":      `{"name":"Local","command":"npx","egress_hosts":["localhost:8080"]}`,
		"local name":     `{"name":"Local","command":"npx","egress_hosts":["engine.localhost"]}`,
		"loopback":       `{"name":"Local","command":"npx","egress_hosts":["127.0.0.1:8080"]}`,
		"loopback v6":    `{"name":"Local","command":"npx","egress_hosts":["[::1]"]}`,
		"private":        `{"name":"Local","command":"npx","egress_hosts":["10.0.0.5"]}`,
		"metadata":       `{"name":"Local","command":"npx","egress_hosts":["169.254.169.254"]}`,
		"remote server":  `{"name":"Remote","url":"https://example.test/mcp","egress_hosts":["example.test"]}`,
		"too many hosts": `{"name":"Local","command":"npx","egress_hosts":["a.test","b.test","c.test","d.test","e.test","f.test","g.test","h.test","i.test","j.test","k.test","l.test","m.test","n.test","o.test","p.test","q.test"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := auth.NewMCPGatewayStore(testStore(t))
			var in auth.MCPGatewayServerInput
			if err := json.Unmarshal([]byte(payload), &in); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.PutServer(t.Context(), adminActor(), model.TenantID(model.NewID()), 0, "", in); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
				t.Fatalf("invalid egress hosts accepted: %v", err)
			}
		})
	}
	svc := auth.NewMCPGatewayStore(testStore(t))
	tenant := model.TenantID(model.NewID())
	in := auth.MCPGatewayServerInput{Name: "Filesystem", Command: "npx", EgressHosts: []string{"registry.npmjs.org", "mirror.test:8443"}}
	out, err := svc.PutServer(t.Context(), adminActor(), tenant, 0, "", in)
	if err != nil {
		t.Fatal(err)
	}
	row := out.Servers[0]
	if got, _ := svc.Get(t.Context(), tenant); len(got.Servers) != 1 || strings.Join(got.Servers[0].EgressHosts, ",") != "registry.npmjs.org,mirror.test:8443" {
		t.Fatalf("egress hosts not stored as sent: %+v", got.Servers)
	}
	out, err = svc.SaveProbe(t.Context(), adminActor(), tenant, out.Version, row.ID, auth.MCPGatewayProbe{State: "ok", Tools: []auth.MCPGatewayTool{{Name: "read_file", Fingerprint: strings.Repeat("a", 64)}}})
	if err != nil {
		t.Fatal(err)
	}
	in.EgressHosts = []string{"registry.npmjs.org"}
	out, err = svc.PutServer(t.Context(), adminActor(), tenant, out.Version, row.ID, in)
	if err != nil || out.Servers[0].Probe.State != "never_tested" {
		t.Fatalf("an egress change kept the test of another network: %v %+v", err, out.Servers)
	}
}

func TestMCPGatewayLocalServerBlocksRunnerAndToolchainEnv(t *testing.T) {
	svc := auth.NewMCPGatewayStore(testStore(t))
	blocked := []string{
		"HOME", "TMPDIR", "TMP", "TEMP", "PATH", "RUSTUP_HOME", "RUSTUP_TOOLCHAIN",
		"SSH_AUTH_SOCK", "PGSERVICEFILE", "PGPASSFILE",
		"LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT",
		"DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH",
		"CARGO_HOME", "GOPATH", "GOBIN", "GOROOT", "GOENV", "GOFLAGS", "GOCACHE", "GOMODCACHE",
		"NVM_DIR", "PYENV_ROOT",
		"PYTHONPATH", "PYTHONSTARTUP", "PYTHONHOME", "PYTHONUSERBASE",
		"NODE_PATH", "NODE_OPTIONS", "NODE_REPL_EXTERNAL_MODULE",
		"NPM_CONFIG_REGISTRY", "npm_config_registry", "pnpm_config_registry", "yarn_registry",
		"PERL5LIB", "PERL5OPT", "PERLLIB", "PERL_MM_OPT",
		"RUBYLIB", "RUBYOPT", "GEM_HOME", "GEM_PATH",
		"JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS",
		"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR",
		"ENV", "BASH_ENV", "ZDOTDIR", "CDPATH", "IFS", "PROMPT_COMMAND", "SHELLOPTS", "BASHOPTS",
		"GLIBC_TUNABLES", "GCONV_PATH", "LOCPATH", "NLSPATH", "HOSTALIASES",
		"MALLOC_TRACE", "GETCONF_DIR", "RESOLV_HOST_CONF",
		"CURL_HOME", "NETRC",
		"DENO_DIR", "DENO_FUTURE",
		"MAVEN_OPTS", "MAVEN_HOME", "GRADLE_OPTS", "GRADLE_USER_HOME", "ANT_OPTS", "SBT_OPTS",
		"CC", "CXX", "LDFLAGS", "CFLAGS",
		"LUA_PATH", "LUA_CPATH", "LUA_PATH_5_4", "LUA_INIT",
		"GIT_SSH_COMMAND", "GIT_SSH", "GIT_EXEC_PATH", "GIT_CONFIG", "GIT_CONFIG_GLOBAL", "GIT_ASKPASS", "GIT_EXTERNAL_DIFF",
		"OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES", "SSLKEYLOGFILE",
		"HTTP_PROXY", "https_proxy", "OLIVARES_DATA_DIR",
	}
	for _, name := range blocked {
		t.Run("env_"+name, func(t *testing.T) {
			in := auth.MCPGatewayServerInput{Name: "Blocked " + name, Command: "npx", Env: map[string]string{name: "/tmp/other"}}
			if _, err := svc.PutServer(t.Context(), adminActor(), model.TenantID(model.NewID()), 0, "", in); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
				t.Fatalf("env %s was accepted: %v", name, err)
			}
		})
		t.Run("env_secret_ref_"+name, func(t *testing.T) {
			in := auth.MCPGatewayServerInput{Name: "BlockedRef " + name, Command: "npx", EnvSecretRefs: map[string]string{name: "store:mcp/val"}}
			if _, err := svc.PutServer(t.Context(), adminActor(), model.TenantID(model.NewID()), 0, "", in); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
				t.Fatalf("env_secret_refs %s was accepted: %v", name, err)
			}
		})
	}
	okIn := auth.MCPGatewayServerInput{
		Name:    "Allowed public and secret env",
		Command: "npx",
		Env: map[string]string{
			"MODE":            "test",
			"LOG_LEVEL":       "info",
			"AWS_CONFIG_FILE": "/srv/aws/config",
			"KUBECONFIG":      "/srv/kube/config",
			"DOCKER_CONFIG":   "/srv/docker",
		},
		EnvSecretRefs: map[string]string{"API_KEY": "store:mcp/api-key", "FOO_TOKEN": "store:mcp/foo-token"},
	}
	if _, err := svc.PutServer(t.Context(), adminActor(), model.TenantID(model.NewID()), 0, "", okIn); err != nil {
		t.Fatalf("legitimate public/secret env rejected: %v", err)
	}
}
