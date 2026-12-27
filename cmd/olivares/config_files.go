// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"

	"github.com/olivaresai/olivares/core/secure"
)

// operatorFile is a setting that names a file, and the loader the start reads that file with.
type operatorFile struct {
	setting string
	load    func(*slog.Logger) error
}

// operatorFiles are the files `config validate` reads. An error of any of these loaders stops the start, so a file
// that passes here is a file the server starts with. The licensed build adds its own (config_files_enterprise.go).
var operatorFiles = []operatorFile{
	{claudeAdminActuatorConfigEnv, fileLoader(loadClaudeAdminActuatorConfig)},
	{"OLIVARES_AGENT_GATEWAY_CONFIG", fileLoader(loadAgentGatewayConfig)},
	{"OLIVARES_APPROVAL_BRIDGE_CONFIG", fileLoader(loadApprovalBridgeConfig)},
	{"OLIVARES_BRIDGE_CONFIG", fileLoader(loadBridgeConfig)},
	{envBusConfig, envFileLoader(loadBusConfig)},
	{"OLIVARES_CLAUDE_ERASER_CONFIG", fileLoader(loadClaudeEraserConfig)},
	{"OLIVARES_CLAUDE_FILES_CONFIG", fileLoader(loadClaudeFilesConfig)},
	{"OLIVARES_CODEX_HOOK_PEP_CONFIG", func(*slog.Logger) error { _, err := loadCodexHookPEPConfig(); return err }},
	{"OLIVARES_GROK_HOOK_PEP_CONFIG", func(*slog.Logger) error { _, err := loadGrokHookPEPConfig(); return err }},
	{"OLIVARES_HITL_CONFIG", fileLoader(loadHITLConfig)},
	{"OLIVARES_HOOK_PEP_CONFIG", fileLoader(loadHookPEPConfig)},
	{"OLIVARES_NHI_ACTUATORS_CONFIG", func(log *slog.Logger) error {
		cfg, err := loadNHIActuatorsConfig(log)
		if err != nil {
			return err
		}
		return validateNHIActuatorsConfig(cfg)
	}},
	{"OLIVARES_NOTIFY_CONFIG", fileLoader(loadNotifyDestinations)},
	{"OLIVARES_PIV_CONFIG", envFileLoader(loadPIVConfig)},
	{"OLIVARES_RATELIMIT_CONFIG", envFileLoader(loadRateLimitConfig)},
	{"OLIVARES_SANDBOX_RUNTIME_CONFIG", fileLoader(loadSandboxRuntimeConfig)},
	{"OLIVARES_SOURCES_CONFIG", func(log *slog.Logger) error {
		cfg, err := loadSourcesConfig(log)
		if err != nil {
			return err
		}
		return validateIdentitySourcesConfig(cfg)
	}},
}

func fileLoader[T any](load func(*slog.Logger) (T, error)) func(*slog.Logger) error {
	return func(log *slog.Logger) error {
		_, err := load(log)
		return err
	}
}

func envFileLoader[T any](load func(func(string) string, *slog.Logger) (T, error)) func(*slog.Logger) error {
	return func(log *slog.Logger) error {
		_, err := load(osGetenv, log)
		return err
	}
}

// uncheckedFile is a file the start reads and `config validate` could not look into.
type uncheckedFile struct {
	Setting string `json:"setting"`
	Reason  string `json:"reason"`
}

// checkOperatorFiles reads every file the environment names, as the start does. The error names each file the start
// would refuse. A file that is not on this host, that this account cannot read, or that is sealed (only the server
// opens it, with the organization's key service) is no verdict on the file: it is returned as unchecked.
func checkOperatorFiles() ([]uncheckedFile, error) {
	var (
		unchecked []uncheckedFile
		refused   []error
		quiet     = slog.New(slog.DiscardHandler)
	)
	for _, file := range operatorFiles {
		path := strings.TrimSpace(osGetenv(file.setting))
		if path == "" {
			continue
		}
		if isSealedFile(path) {
			unchecked = append(unchecked, uncheckedFile{file.setting, path + " is sealed; the server opens it when it starts"})
			continue
		}
		err := file.load(quiet)
		if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) &&
			(errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)) {
			unchecked = append(unchecked, uncheckedFile{file.setting, pathErr.Error()})
			continue
		}
		if err != nil && !strings.Contains(err.Error(), path) {
			err = fmt.Errorf("%s is set to %q: %w", file.setting, path, err)
		}
		refused = append(refused, err)
	}
	return unchecked, errors.Join(refused...)
}

// isSealedFile looks only into a regular file: what a pipe gives can be read once, and the loader reads it.
func isSealedFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(path) //nolint:gosec // the operator's own configuration path
	return err == nil && secure.IsSealedEnvelope(data)
}
