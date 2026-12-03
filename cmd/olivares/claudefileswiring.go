// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"log/slog"
)

// claudefileswiring.go reads the operator provisioning of the governed Claude Files
// plane. The composition-root adapter that binds the compliance module's FileStoreEraser
// seam to the Apache claude-api Files connector runs only with the compliance module, which
// the licensed build carries (claudefileswiring_enterprise.go): compliance owns the governed
// DECISION (hold gate, dual-control, receipt) and never imports the connector; that root
// holds the operator's workspace credential and does the identity-blind HTTP I/O. The
// configuration is read here in every edition, so a malformed file refuses the boot as before.

// claudeFilesConfig is the operator provisioning of the governed Files plane
// (OLIVARES_CLAUDE_FILES_CONFIG, an operator-secret JSON file — the loadClaudeEraserConfig
// pattern). workspace_key is the INFERENCE (workspace) API key the Files API uses (x-api-key)
// — NOT the Admin key. The Files API is available on the Direct, Claude-Platform-on-AWS and
// Microsoft Foundry surfaces (not Bedrock/Vertex); surface defaults to direct.
type claudeFilesConfig struct {
	WorkspaceKey     string `json:"workspace_key"`
	BaseURL          string `json:"base_url"`
	Surface          string `json:"surface"`
	Region           string `json:"region"`
	AnthropicVersion string `json:"anthropic_version"`
}

// loadClaudeFilesConfig reads the optional OLIVARES_CLAUDE_FILES_CONFIG JSON. A missing path
// yields an empty config (the plane stays not-wired, honest); a supplied path must be
// readable and contain valid JSON or startup fails closed.
func loadClaudeFilesConfig(_ *slog.Logger) (claudeFilesConfig, error) {
	path := osGetenv("OLIVARES_CLAUDE_FILES_CONFIG")
	if path == "" {
		return claudeFilesConfig{}, nil
	}
	var cfg claudeFilesConfig
	if err := loadOperatorJSONConfig("OLIVARES_CLAUDE_FILES_CONFIG", path, &cfg); err != nil {
		return claudeFilesConfig{}, err
	}
	return cfg, nil
}
