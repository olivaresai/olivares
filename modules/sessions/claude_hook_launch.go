// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/managedsettings"
)

// ClaudeHookPEPClientTimeout bounds the whole helper: input, host path resolution,
// the human wait (ApprovalWait) and the recheck after it. The outer command timeout
// adds startup headroom: Claude Code discards a hook that reaches its per-hook timeout
// and lets PreToolUse proceed (https://code.claude.com/docs/en/hooks), so each bound
// must outlast the one inside it.
const ClaudeHookPEPClientTimeout = ApprovalWait + 30*time.Second
const ClaudeHookPEPCommandTimeout = ClaudeHookPEPClientTimeout + time.Minute

// ConfigureClaudeHookPEP adds the engine's tool hooks to one Claude launch. Call
// after the launch gate has supplied Env, for both create and resume. A native caller
// must expose dataDir/run/runRef read-only to the agent; a container takes the document inline.
// Account homes are untouched; credentials remain exclusively in Env. olivaresBinary must be an absolute path.
func ConfigureClaudeHookPEP(spec *LaunchSpec, dataDir, runRef, olivaresBinary string) error {
	if spec == nil || !filepath.IsAbs(dataDir) || !filepath.IsAbs(olivaresBinary) || runRef == "" || runRef == "." || runRef == ".." || strings.ContainsAny(runRef, "/\\\x00") {
		return errors.New("invalid Claude hook launch path")
	}
	var endpoint, token string
	for _, v := range spec.Env {
		switch v.Name {
		case envHookPEPURL:
			endpoint = v.Value
		case envHookPEPToken:
			token = v.Value
		}
	}
	if endpoint == "" || token == "" {
		return errors.New("Claude hook launch credential is unavailable") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Claude
	}
	if err := CheckClaudeHookHostPolicy(); err != nil {
		return err
	}
	// The child reads its managed settings from the system directory, the one the check above
	// read (claudeManagedSettingsDir). CLAUDE_CODE_MANAGED_SETTINGS_PATH is never handed to it:
	// a Claude Code that honored the variable would read a directory the check never saw
	// (Root 2026-10-03 00:5xZ).
	for i := 0; i < len(spec.Env); i++ {
		if spec.Env[i].Name == "CLAUDE_CODE_MANAGED_SETTINGS_PATH" {
			spec.Env = append(spec.Env[:i], spec.Env[i+1:]...)
			i--
		}
	}
	// User/account settings remain writable and can set the child environment.
	// Pin the public endpoint here so those settings cannot redirect the hook;
	// the secret stays in the launch environment and is verified by this endpoint.
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	command := quote(olivaresBinary) + " claude-hook --server " + quote(endpoint) + " --timeout " + ClaudeHookPEPClientTimeout.String()
	hooks := map[string]any{}
	for _, event := range []string{"PreToolUse", "PostToolUse", "PostToolUseFailure"} {
		// Even stalled stdin must yield the denial schema this invocation honors. Claude Code lets a tool call
		// proceed when a hook fails for any reason but exit 2, so a hook that cannot run (a container whose image
		// cannot run the program, a host whose policy refuses it, a missing program) must exit 2: the tool call is
		// blocked, never run ungoverned (deny closed, the regression).
		eventCommand := managedsettings.DenyClosed(command + " --hook-event " + quote(event))
		hooks[event] = []any{map[string]any{"matcher": "*", "hooks": []any{map[string]any{"type": "command", "command": eventCommand, "timeout": int(ClaudeHookPEPCommandTimeout / time.Second)}}}}
	}
	settings := map[string]any{"disableAllHooks": false, "hooks": hooks}
	// A launch may already carry inline flag settings (a record-bound launch's quiet
	// switches, claudeBoundSettings). Claude Code takes one --settings, so they join this
	// file rather than being replaced by it.
	for i := 0; i+1 < len(spec.Args); i++ {
		if spec.Args[i] != claudeSettingsFlag {
			continue
		}
		inline := map[string]any{}
		if err := json.Unmarshal([]byte(spec.Args[i+1]), &inline); err != nil {
			return errors.New("the launch's own Claude settings could not be read")
		}
		for key, value := range inline {
			settings[key] = value
		}
		spec.Args = append(spec.Args[:i], spec.Args[i+2:]...)
		break
	}
	body, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if spec.Isolation == IsolationContainer {
		// Claude accepts one settings document inline. A container needs no host settings path
		// to mount or vet; the hook credential stays in the environment, not this document.
		spec.Args = append(spec.Args, claudeSettingsFlag, string(body), "--setting-sources", "")
		return nil
	}
	dir := filepath.Join(dataDir, "run", runRef)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".pep-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(body)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	path := filepath.Join(dir, "pep-settings.json")
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	if spec.RunOn != "" {
		spec.LaunchFiles = append(spec.LaunchFiles, LaunchFile{Path: path, Data: slices.Clone(body), Mode: 0o600})
		spec.HelperPath = olivaresBinary
	}
	// Matching native hooks run in parallel. A user/project hook could return
	// updatedInput after PEP approval, so mutable setting sources cannot join
	// this governed launch. An empty value keeps managed and explicit settings.
	// https://code.claude.com/docs/en/cli-reference
	spec.Args = append(spec.Args, claudeSettingsFlag, path, "--setting-sources", "")
	return nil
}
