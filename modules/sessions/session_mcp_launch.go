// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
)

// SessionMCPLaunchSource reads the existing registry and configures the one MCP
// endpoint after credentials/env are injected and before the agent is spawned.
// It mints no credential. Cleanup belongs to that exact launch's lifetime.
type SessionMCPLaunchSource interface {
	ConfigureSessionMCP(context.Context, model.TenantID, string, string, *LaunchSpec) (func(), error)
}

// SessionToolsNotifier tells the session MCP client of live run runRef in tenant that the
// session's tool list changed (MCP notifications/tools/list_changed), so the client lists
// its tools again without a new session. It never blocks; the engine's session MCP
// endpoint implements it.
type SessionToolsNotifier interface {
	NotifyToolsChanged(tenant model.TenantID, runRef string)
}

// sessionMCPServerName is the name the one session MCP server goes by in a tool.
// A tool that qualifies MCP tool names with their server (Gemini CLI: mcp_<server>_<tool>)
// shows it in every call to one of ours.
const sessionMCPServerName = "olivares"

// sessionMCPOverACP names the drivers whose session MCP server travels in ACP
// session setup, as the one HTTP server openCodeSessionMCP builds.
func sessionMCPOverACP(driver string) bool {
	// Cursor CLI is not here: its ACP session/new has not been measured with an account
	// carrying the Olivares session MCP, so it receives none until it is.
	if driver == providerDriverOpenCode || driver == providerDriverGemini || driver == providerDriverGrok ||
		driver == providerDriverAntigravity {
		return true
	}
	// An ACP Registry agent on the generic driver whose row declares it measured HTTP MCP.
	f, ok := driverfacts.Lookup(driver)
	return ok && f.Registry != "" && f.Session && f.ACP.SessionMCP
}

// vibeSessionMCPEnv is the variable Mistral Vibe reads its MCP servers from: the mcp_servers
// field of its VIBE_* configuration layer, as JSON.
const vibeSessionMCPEnv = "VIBE_MCP_SERVERS"

// SessionMCPDriver says whether ConfigureSessionMCP connects the session MCP
// endpoint for driver at all. A caller that gates on a driver asks here, so there
// is one list of the tools that receive it.
func SessionMCPDriver(driver string) bool {
	return driver == providerDriverClaude || driver == providerDriverCodex || driver == "mistral-vibe" || sessionMCPOverACP(driver)
}

// ConfigureSessionMCP writes only public connection settings under run/runRef.
// Claude reads its generated JSON; Codex receives the equivalent mcp_servers
// config overrides without changing the account's config.toml; Mistral Vibe receives
// the server in VIBE_MCP_SERVERS. The generated
// TOML records those same overrides. OpenCode, Gemini CLI and Grok Build receive
// the connection through ACP session setup. Credentials are sourced from the
// launch environment.
// Formats: code.claude.com/docs/en/mcp,
// learn.chatgpt.com/docs/config-file/config-reference (bearer_token_env_var) and
// agentclientprotocol.com/protocol/session-setup (HTTP MCP servers).
func ConfigureSessionMCP(spec *LaunchSpec, driver, dataDir, runRef, endpoint, tokenEnv string) (func(), error) {
	noop := func() {}
	if spec == nil {
		return noop, errors.New("session MCP launch is unavailable")
	}
	if !filepath.IsAbs(dataDir) || runRef == "" || runRef == "." || runRef == ".." || filepath.Base(runRef) != runRef || strings.ContainsAny(runRef, "\\\r\n\x00") {
		return noop, errors.New("session MCP configuration path is invalid")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "/session/mcp" {
		return noop, errors.New("session MCP endpoint is invalid")
	}
	if tokenEnv != envHookPEPToken && tokenEnv != envWorkToken {
		return noop, errors.New("session MCP credential source is invalid")
	}
	found := false
	for _, item := range spec.Env {
		if item.Name == tokenEnv && item.Value != "" {
			found = true
		}
	}
	if !found {
		return noop, errors.New("session MCP credential is unavailable")
	}
	if spec.NetworkPolicy != nil {
		spec.NetworkPolicy.Controls = append(spec.NetworkPolicy.Controls, endpoint)
	} else {
		spec.EngineControls = append(spec.EngineControls, endpoint)
	}
	if sessionMCPOverACP(driver) {
		spec.SessionMCPURL, spec.SessionMCPTokenEnv = endpoint, tokenEnv
		return noop, nil
	}
	if driver == "mistral-vibe" {
		// Mistral Vibe 3.1.1 reads its MCP servers from its configuration, whose VIBE_*
		// environment layer is above the user's and the project's config.toml and parses
		// the list as JSON; its server of the same name there gives way to this one. The
		// token stays in its own variable, named by api_key_env.
		servers, _ := json.Marshal([]map[string]string{{"name": sessionMCPServerName, "transport": "streamable-http",
			"url": endpoint, "api_key_env": tokenEnv}})
		spec.Env = append(spec.Env, EnvVar{Name: vibeSessionMCPEnv, Value: string(servers)})
		return noop, nil
	}
	if driver != providerDriverClaude && driver != providerDriverCodex {
		return noop, nil
	}
	dir := filepath.Join(dataDir, "run", runRef)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return noop, errors.New("session MCP configuration could not be created")
	}
	var raw []byte
	suffix := "json"
	switch driver {
	case providerDriverClaude:
		raw, _ = json.Marshal(map[string]any{"mcpServers": map[string]any{"olivares": map[string]any{"type": "http", "url": endpoint, "headers": map[string]string{"Authorization": "Bearer ${" + tokenEnv + "}"}}}})
	default:
		suffix = "toml"
		raw = []byte("[mcp_servers.olivares]\nurl = " + strconv.Quote(endpoint) + "\nbearer_token_env_var = " + strconv.Quote(tokenEnv) + "\n")
	}
	file, err := os.CreateTemp(dir, "mcp-*."+suffix)
	if err != nil {
		return noop, errors.New("session MCP configuration could not be created")
	}
	path := file.Name()
	cleanup := func() { _ = os.Remove(path) }
	if _, err = file.Write(raw); err != nil {
		_ = file.Close()
		cleanup()
		return noop, errors.New("session MCP configuration could not be written")
	}
	if err = file.Close(); err != nil {
		cleanup()
		return noop, errors.New("session MCP configuration could not be written")
	}
	if spec.RunOn != "" && driver == providerDriverClaude {
		spec.LaunchFiles = append(spec.LaunchFiles, LaunchFile{Path: path, Data: raw, Mode: 0o600})
	}
	spec.AllowRead(path)
	switch driver {
	case providerDriverClaude:
		spec.Args = append(spec.Args, "--mcp-config", path, "--strict-mcp-config")
		// Claude Code 2.1.339+ defers MCP tools behind ToolSearch (DeferredToolPlaceholder)
		// by default, hiding mcp__olivares__* (including granted connections) from the
		// initial tool schema until the model calls ToolSearch. Disabling ToolSearch keeps
		// every Olivares MCP tool eagerly callable from Turn 1.
		setLaunchEnv(spec, cliruntime.ClaudeEnvEnableToolSearch, cliruntime.ClaudeDisableToolSearchValue)
	default:
		spec.Args = append([]string{"-c", "mcp_servers.olivares.url=" + strconv.Quote(endpoint), "-c", "mcp_servers.olivares.bearer_token_env_var=" + strconv.Quote(tokenEnv)}, spec.Args...)
	}
	return cleanup, nil
}
