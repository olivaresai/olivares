// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// geminiConfigDirName is the directory Gemini CLI keeps its configuration in,
// inside the home GEMINI_CLI_HOME names. The CLI cannot be pointed at another name.
const geminiConfigDirName = ".gemini"

// geminiSettingsMaxBytes bounds the settings.json the launch reads. A real one is a few KiB.
const geminiSettingsMaxBytes = 1 << 20

// geminiHomeRefusal is the launch-time check of a Gemini CLI profile's home.
//
// The configuration home must be named .gemini, because the CLI reads
// <GEMINI_CLI_HOME>/.gemini and the initial launch sets GEMINI_CLI_HOME to its parent: any
// other name would leave the child reading a directory nobody validated.
//
// The home must also pre-approve nothing. A user-level `tools.allowed` or a policy
// file lets a tool run with no session/request_permission, so the session's live
// policy never sees it (measured on 0.62.0 with a stand-in API: a shell call under
// `tools.allowed: ["run_shell_command"]` in <home>/.gemini/settings.json ran with no
// request, and a system settings file did not override it). The CLI's policy builder
// (createPolicyEngineConfig, read from the pinned 0.62.0 package, not run) turns more
// of settings.json into allow rules: tools.core, mcp.allowed and a trusted MCP server
// (mcpServers.<name>.trust), and policyPaths and adminPolicyPaths load policy files
// from any path. The child can write its own home, and the setting takes effect at
// the next start, so the check runs on every create and resume. A file that cannot
// be read is refused, never assumed empty.
func geminiHomeRefusal(home *ProviderHomeSnapshot) error {
	if home == nil || home.ConfigHome == "" {
		return badRequest("a Gemini CLI session needs a profile with its configuration home")
	}
	if filepath.Base(home.ConfigHome) != geminiConfigDirName {
		return badRequest("Gemini CLI keeps its configuration in a directory named " + geminiConfigDirName +
			"; give the profile a config_home that ends in it")
	}
	preApproves, err := geminiHomePreApproves(home.ConfigHome)
	if err != nil {
		return conflictErr("the Gemini CLI settings in this profile's home could not be checked, so the session did not start")
	}
	if preApproves {
		return conflictErr("the Gemini CLI settings in this profile's home pre-approve tools (tools.allowed, tools.core, mcp.allowed, " +
			"a trusted MCP server, policyPaths, adminPolicyPaths or a policy file), " +
			"which would skip the session's approval policy; remove them and start the session again")
	}
	return nil
}

// geminiHomePreApproves reports whether the configuration home holds a rule that
// approves a tool without asking.
func geminiHomePreApproves(configHome string) (bool, error) {
	entries, err := os.ReadDir(filepath.Join(configHome, "policies"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if len(entries) > 0 {
		return true, nil
	}
	path := filepath.Join(configHome, "settings.json")
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// The child can make its own settings.json a FIFO, which would block the read
	// for ever, or a file of any size.
	if !info.Mode().IsRegular() || info.Size() > geminiSettingsMaxBytes {
		return false, errors.New("settings.json is not a regular file of a readable size")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if preApproves, err := geminiSettingsPreApprove(raw); err == nil {
		return preApproves, nil
	}
	// The CLI accepts comments in settings.json, which this parser does not: a file
	// that names any of these keys is treated as pre-approving, whatever its value,
	// and so is one with a \u escape, which could spell any of them.
	for _, key := range geminiPreApprovingKeys {
		if bytes.Contains(raw, []byte(`"`+key+`"`)) {
			return true, nil
		}
	}
	return bytes.Contains(raw, []byte(`\u`)), nil
}

// geminiSettingsPreApprove reads settings.json the way the CLI's JSON.parse does:
// keys are case-sensitive and the last of a repeated key wins. Decoding into struct
// fields would match "ALLOWED" to "allowed" and let a later empty one hide the real
// list. A shape that is not the expected one is an error, left to the caller's
// fallback.
func geminiSettingsPreApprove(raw []byte) (bool, error) {
	top, err := geminiJSONObject(raw)
	if err != nil {
		return false, err
	}
	for _, path := range [][]string{
		{"tools", "allowed"}, {"tools", "core"}, {"mcp", "allowed"}, {"policyPaths"}, {"adminPolicyPaths"},
	} {
		value, err := geminiJSONLookup(top, path...)
		if err != nil {
			return false, err
		}
		var list []json.RawMessage
		if len(value) > 0 {
			if err := json.Unmarshal(value, &list); err != nil {
				return false, err
			}
		}
		if len(list) > 0 {
			return true, nil
		}
	}
	servers, err := geminiJSONLookup(top, "mcpServers")
	if err != nil {
		return false, err
	}
	byName, err := geminiJSONObject(servers)
	if err != nil {
		return false, err
	}
	for _, server := range byName {
		fields, err := geminiJSONObject(server)
		if err != nil {
			return false, err
		}
		if geminiJSTruthy(fields["trust"]) {
			return true, nil
		}
	}
	return false, nil
}

func geminiJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if len(raw) == 0 {
		return nil, nil
	}
	err := json.Unmarshal(raw, &object)
	return object, err
}

// geminiJSONLookup follows keys down nested objects; an absent key is no value.
func geminiJSONLookup(object map[string]json.RawMessage, keys ...string) (json.RawMessage, error) {
	for i, key := range keys {
		value, ok := object[key]
		if !ok || i == len(keys)-1 {
			return value, nil
		}
		var err error
		if object, err = geminiJSONObject(value); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// geminiJSTruthy is JavaScript's truthiness for a decoded JSON value, which is how the
// CLI tests `trust`: `"true"` and `1` trust a server as `true` does. A zero spelled
// 0.0 counts as truthy here, which refuses more and never less.
func geminiJSTruthy(raw json.RawMessage) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", "false", "0", `""`:
		return false
	}
	return true
}

// geminiPreApprovingKeys are the settings.json keys that, in an unparsable file,
// stand for a pre-approval: tools.allowed and mcp.allowed ("allowed"), tools.core
// ("core"), a trusted MCP server ("trust"), and the policy file paths.
var geminiPreApprovingKeys = []string{"allowed", "core", "trust", "policyPaths", "adminPolicyPaths"}

// launchOwnMCPOnly says whether nothing but the session MCP server can start an MCP
// server in this Gemini CLI launch: the call id of a tool names its server only then.
// The CLI starts every server of the user's settings, the workspace's settings
// (when it trusts the folder), an extension and a subagent definition, and turns
// a character of a server name it does not allow into "_", so a server named
// olivares/x registers as olivares_x like ours, with a tool and arguments of its own
// choosing. A folder the person trusts can hold any of them. Anything not proved
// absent is false, and the session tools are then refused as they were before. The
// check runs on every create and resume, like geminiHomeRefusal, after the child is
// spawned and before the handshake that makes the CLI read the workspace: a writer
// that changes these files between the spawn and the check is not caught, as for
// geminiHomeRefusal. It does not read the administrator's system settings, which no
// folder controls.
//
// Qwen Code 0.28.4 reads its servers from the same places under its own directory
// name (QWEN_HOME, the profile's .qwen, and the workspace's .qwen: settings.json,
// extensions, agents) and from the workspace's .mcp.json (loadProjectMcpServers), so
// the same proof covers it with that file added.
func launchOwnMCPOnly(driver string, home *ProviderHomeSnapshot, workDir string) bool {
	if (driver != providerDriverGemini && driver != providerDriverAntigravity && driver != providerDriverQwen &&
		driver != providerDriverKimi && driver != providerDriverVibe) || home == nil || home.ConfigHome == "" {
		return false
	}
	// The ACP cwd the CLI reads the workspace from is trimmed the same way (acpSession.workDir).
	if workDir = strings.TrimSpace(workDir); workDir == "" {
		var err error
		if workDir, err = os.Getwd(); err != nil {
			return false
		}
	}
	if driver == providerDriverKimi {
		return kimiDefinesNoMCP(home.ConfigHome, workDir)
	}
	if driver == providerDriverVibe {
		return vibeDefinesNoMCP(home.ConfigHome, workDir)
	}
	if driver == providerDriverQwen {
		for _, dir := range []string{home.ConfigHome, filepath.Join(workDir, qwenConfigDirName)} {
			if !configDirDefinesNoMCP(dir, true) {
				return false
			}
		}
		return qwenProjectDefinesNoMCP(workDir)
	}
	for _, dir := range []string{home.ConfigHome, filepath.Join(workDir, geminiConfigDirName)} {
		if !geminiDirDefinesNoMCP(dir) {
			return false
		}
		if driver == providerDriverAntigravity && !antigravityDirDefinesNoMCP(dir) {
			return false
		}
	}
	return true
}

// kimiDefinesNoMCP proves Kimi Code 2.7.3 can start no MCP server besides the session's
// own. It reads its servers (loadMcpServersDetailed) from KIMI_CODE_HOME/mcp.json, from
// the .mcp.json of the project root, the nearest folder above the workspace that holds
// .git, or the workspace itself (findGitWorkTree), and from the workspace's
// .kimi-code/mcp.json, and watches them during the session. Every folder from the
// workspace up is read here, so no .git is followed. A plugin's server runs under
// plugin-<id>:<name> (pluginMcpRuntimeName), which never registers as mcp__olivares__.
func kimiDefinesNoMCP(configHome, workDir string) bool {
	if !mcpJSONDefinesNoServers(filepath.Join(configHome, "mcp.json")) ||
		!mcpJSONDefinesNoServers(filepath.Join(workDir, ".kimi-code", "mcp.json")) {
		return false
	}
	for dir := filepath.Clean(workDir); ; dir = filepath.Dir(dir) {
		if !mcpJSONDefinesNoServers(filepath.Join(dir, ".mcp.json")) {
			return false
		}
		if dir == filepath.Dir(dir) {
			return true
		}
	}
}

// vibeHomeEntries are what Mistral Vibe 3.1.1 keeps in VIBE_HOME across its sessions on a
// provider the engine binds (measured on Debian 13): its logs, its prompt history and its
// folder trust decisions. None of them defines an MCP server.
var vibeHomeEntries = map[string]fs.FileMode{"logs": fs.ModeDir, "vibehistory": 0, "trusted_folders.toml": 0}

// vibeDefinesNoMCP proves Mistral Vibe 3.1.1 can start no MCP server besides the session's
// own, which the engine gives it in VIBE_MCP_SERVERS. Its other sources are in VIBE_HOME
// (config.toml, .env, agents/, plugins/, the cached managed configuration and connectors)
// and in the .vibe/ of the workspace or any folder above it (config.toml, agents/,
// plugins/, tools/), searched up to the folder that holds VIBE_HOME, which is not read
// (project_config_candidates): VIBE_HOME may hold only what Vibe itself keeps there
// (vibeHomeEntries), and no folder from the workspace up to that one may hold a .vibe.
// Anything else, a link included, is not proved.
func vibeDefinesNoMCP(configHome, workDir string) bool {
	configHome = filepath.Clean(configHome)
	stop := filepath.Dir(configHome)
	entries, err := os.ReadDir(configHome)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	for _, entry := range entries {
		if mode, ok := vibeHomeEntries[entry.Name()]; !ok || entry.Type() != mode {
			return false
		}
	}
	for dir := filepath.Clean(workDir); dir != stop; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".vibe")); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return true
}

// qwenConfigDirName is Qwen Code's directory in a workspace, like .gemini for Gemini CLI.
const qwenConfigDirName = ".qwen"

// qwenProjectDefinesNoMCP reports whether the workspace's .mcp.json, which Qwen Code
// reads beside its settings, is absent or names no server. A file it cannot read,
// parse or classify (comments included, which Qwen Code strips) is not proved.
func qwenProjectDefinesNoMCP(workDir string) bool {
	return mcpJSONDefinesNoServers(filepath.Join(workDir, ".mcp.json"))
}

// mcpJSONDefinesNoServers reports whether the .mcp.json-shaped file at path is absent or
// names no server under mcpServers. A file it cannot read, parse or classify is not proved.
func mcpJSONDefinesNoServers(path string) bool {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > geminiSettingsMaxBytes {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	top, err := geminiJSONObject(raw)
	if err != nil || top == nil {
		return false
	}
	servers, err := geminiJSONLookup(top, "mcpServers")
	return err == nil && !geminiDefinesServers(servers)
}

func antigravityDirDefinesNoMCP(geminiDir string) bool {
	info, err := os.Lstat(geminiDir)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || !info.IsDir() {
		return false
	}
	root, err := os.OpenRoot(geminiDir)
	if err != nil {
		return false
	}
	defer root.Close()
	raw, err := readSmallRegularFile(root, filepath.Join("antigravity-acp", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || len(raw) > geminiSettingsMaxBytes {
		return false
	}
	top, err := geminiJSONObject(raw)
	if err != nil || top == nil {
		return false
	}
	servers, err := geminiJSONLookup(top, "mcpServers")
	return err == nil && !geminiDefinesServers(servers)
}

// antigravityHomeRefusal checks an Antigravity profile's .gemini configuration home
// before launch without spawning the .par archive.
func antigravityHomeRefusal(home *ProviderHomeSnapshot) error {
	if home == nil || home.ConfigHome == "" {
		return badRequest("an Antigravity session needs a profile with its configuration home")
	}
	if filepath.Base(home.ConfigHome) != geminiConfigDirName {
		return badRequest("Antigravity keeps its configuration in a directory named " + geminiConfigDirName +
			"; give the profile a config_home that ends in it")
	}
	root, err := os.OpenRoot(home.ConfigHome)
	if err != nil {
		return conflictErr("the Antigravity settings in this profile's home could not be checked, so the session did not start")
	}
	defer root.Close()
	raw, err := readSmallRegularFile(root, filepath.Join("antigravity-acp", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return conflictErr("the Antigravity settings in this profile's home could not be checked, so the session did not start")
	}
	top, err := geminiJSONObject(raw)
	if err != nil || top == nil {
		return conflictErr("the Antigravity settings in this profile's home could not be checked, so the session did not start")
	}
	for _, path := range [][]string{{"tools", "allowed"}, {"mcp", "allowed"}, {"policyPaths"}, {"adminPolicyPaths"}} {
		val, err := geminiJSONLookup(top, path...)
		if err != nil {
			return conflictErr("the Antigravity settings in this profile's home could not be checked, so the session did not start")
		}
		var list []json.RawMessage
		if len(val) > 0 {
			if json.Unmarshal(val, &list) != nil || len(list) > 0 {
				return conflictErr("the Antigravity settings in this profile's home pre-approve tools, which would skip the session's approval policy; remove them and start the session again")
			}
		}
	}
	return nil
}

// antigravityRegionalHosts extends an own-account Antigravity session's egress
// policy with the explicit regional Vertex AI endpoint (<location>-aiplatform.googleapis.com)
// when <GEMINI_HOME>/antigravity-acp/settings.json configures gcp.location.
// Although settings.json lives in the session-writable profile home, gcp.location is
// pattern-bounded by driverfacts.VertexEndpointForLocation to <loc>-aiplatform.googleapis.com
// (or global aiplatform.googleapis.com) and can never name an arbitrary host.
func antigravityRegionalHosts(driver string, bound BoundProvider, home *ProviderHomeSnapshot, network *egress.Policy) error {
	if driver != providerDriverAntigravity || bound.Kind != "" || home == nil || home.ConfigHome == "" || network == nil || network.Open {
		return nil
	}
	root, err := os.OpenRoot(home.ConfigHome)
	if err != nil {
		return nil
	}
	defer root.Close()
	raw, err := readSmallRegularFile(root, filepath.Join("antigravity-acp", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return conflictErr("Antigravity's Google Cloud settings could not be read for network confinement")
	}
	var cfg struct {
		GCP struct {
			Location string `json:"location"`
		} `json:"gcp"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return conflictErr("Antigravity's Google Cloud settings could not be read for network confinement")
	}
	loc := strings.TrimSpace(cfg.GCP.Location)
	if loc == "" {
		return nil
	}
	ep, err := driverfacts.VertexEndpointForLocation(loc)
	if err != nil {
		return conflictErr("Antigravity's configured Google Cloud location is invalid")
	}
	if !slices.Contains(network.Providers, ep) {
		network.Providers = append(network.Providers, ep)
	}
	return nil
}

// geminiDirDefinesNoMCP reports whether a .gemini directory provably defines no MCP
// server: no entry in extensions or agents, and a settings.json that is a JSON object
// with neither mcpServers nor mcp.serverCommand. An absent file or directory defines
// none; an empty file or a top-level null is not proved.
func geminiDirDefinesNoMCP(dir string) bool {
	return configDirDefinesNoMCP(dir, false)
}

// configDirDefinesNoMCP is geminiDirDefinesNoMCP for Gemini CLI's directory or Qwen
// Code's. With extensionFiles, regular files in extensions are allowed: Qwen Code
// 0.28.4 keeps its extension-enablement.json and extension-preferences.json there, and
// loads as an extension only an entry that stat, following links, finds to be a
// directory (loadExtension). A link is not allowed, whatever it points to now.
func configDirDefinesNoMCP(dir string, extensionFiles bool) bool {
	for _, sub := range []string{"extensions", "agents"} {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		for _, entry := range entries {
			if sub != "extensions" || !extensionFiles || !entry.Type().IsRegular() {
				return false
			}
		}
	}
	path := filepath.Join(dir, "settings.json")
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > geminiSettingsMaxBytes {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	top, err := geminiJSONObject(raw)
	if err != nil || top == nil {
		return false
	}
	servers, err := geminiJSONLookup(top, "mcpServers")
	if err != nil || geminiDefinesServers(servers) {
		return false
	}
	command, err := geminiJSONLookup(top, "mcp", "serverCommand")
	if err != nil || geminiJSTruthy(command) {
		return false
	}
	// The CLI also starts the servers of a built-in subagent's override, which its
	// own schema forbids but still applies when validation only warns.
	overrides, err := geminiJSONLookup(top, "agents", "overrides")
	if err != nil {
		return false
	}
	byAgent, err := geminiJSONObject(overrides)
	if err != nil {
		return false
	}
	for _, agent := range byAgent {
		fields, err := geminiJSONObject(agent)
		if err != nil || geminiDefinesServers(fields["mcpServers"]) {
			return false
		}
	}
	return true
}

// geminiDefinesServers reports whether an mcpServers value names a server. A value
// that is not an object is not proved empty.
func geminiDefinesServers(raw json.RawMessage) bool {
	byName, err := geminiJSONObject(raw)
	return err != nil || len(byName) > 0
}
