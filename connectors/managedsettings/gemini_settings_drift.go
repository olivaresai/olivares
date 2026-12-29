// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package managedsettings

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/filedrift"
	"github.com/olivaresai/olivares/sdk/model"
)

var legacyGeminiCLIDriftSpec = filedrift.Spec{
	Origin:      "gemini_cli_managed_config",
	Tool:        "Gemini CLI",
	ExactTables: []string{"mcpServers"},
	SetArrays:   []string{"tools.core", "tools.allowed", "tools.exclude", "mcp.allowed", "mcp.excluded"},
}

// ValidateLegacyGeminiCLISettingsJSON checks a managed /etc/gemini-cli/settings.json
// document (retained for stored policy revisions and Antigravity/Gemini settings drift
// after retiring the standalone gemini-cli source connector).
func ValidateLegacyGeminiCLISettingsJSON(content []byte) []string {
	body := strings.TrimSpace(string(content))
	if body == "" {
		return []string{"document is empty"}
	}
	if !strings.HasPrefix(body, "{") {
		return []string{"settings.json must be a JSON object"}
	}
	var doc struct {
		Security *struct {
			DisableYoloMode *bool `json:"disableYoloMode"`
			ToolSandboxing  *bool `json:"toolSandboxing"`
			Auth            *struct {
				SelectedType string `json:"selectedType"`
				EnforcedType string `json:"enforcedType"`
			} `json:"auth"`
		} `json:"security"`
		Tools *struct {
			Core    []string `json:"core"`
			Allowed []string `json:"allowed"`
			Exclude []string `json:"exclude"`
		} `json:"tools"`
		MCP *struct {
			Allowed  []string `json:"allowed"`
			Excluded []string `json:"excluded"`
		} `json:"mcp"`
		MCPServers map[string]struct {
			Command string `json:"command"`
			URL     string `json:"url"`
			HTTPURL string `json:"httpUrl"`
		} `json:"mcpServers"`
		Telemetry *struct {
			Enabled    *bool  `json:"enabled"`
			Target     string `json:"target"`
			Outfile    string `json:"outfile"`
			LogPrompts *bool  `json:"logPrompts"`
		} `json:"telemetry"`
		General *struct {
			DefaultApprovalMode string `json:"defaultApprovalMode"`
		} `json:"general"`
		Privacy *struct {
			UsageStatisticsEnabled *bool `json:"usageStatisticsEnabled"`
		} `json:"privacy"`
		Context *struct {
			IncludeDirectories []string `json:"includeDirectories"`
		} `json:"context"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		return []string{"settings.json has a governed key of the wrong type: " + err.Error()}
	}
	var issues []string
	mode := ""
	if doc.General != nil {
		mode = doc.General.DefaultApprovalMode
	}
	switch mode {
	case "", "default", "auto_edit", "plan":
	default:
		issues = append(issues, "general.defaultApprovalMode must be default, auto_edit or plan")
	}
	if doc.Telemetry != nil && doc.Telemetry.Target != "" && doc.Telemetry.Target != "gcp" && doc.Telemetry.Target != "local" {
		issues = append(issues, "telemetry.target must be gcp or local")
	}
	return issues
}

// VerifyLegacyGeminiCLISettingsDriftJSON compares a published gemini-cli-settings
// managed JSON document with the file a host reports.
func VerifyLegacyGeminiCLISettingsDriftJSON(scope string, authored, observed []byte, at time.Time) ([]model.FindingReport, error) {
	if issues := ValidateLegacyGeminiCLISettingsJSON(authored); len(issues) > 0 {
		return nil, fmt.Errorf("Gemini CLI: authored document is invalid: %s", issues[0]) //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Gemini CLI
	}
	return filedrift.JSON(legacyGeminiCLIDriftSpec, scope, authored, observed, at)
}
