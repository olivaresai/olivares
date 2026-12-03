// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudewif

// apiKey is one /v1/organizations/api_keys row (key inventory metadata, no secret).
type apiKey struct { //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/actuator.go
	ID             string `json:"id"`
	Name           string `json:"name"`
	WorkspaceID    string `json:"workspace_id"`
	Status         string `json:"status"` // active|inactive|archived
	PartialKeyHint string `json:"partial_key_hint"`
	CreatedAt      string `json:"created_at"`
}

// Anthropic Workload Identity Federation id prefixes (verified against the WIF
// reference: platform.claude.com/docs/en/manage-claude/wif-reference).
const (
	// federation issuer
	prefixIssuer = "fdis_" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/federation.go
	// federation rule
	prefixRule = "fdrl_" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/federation.go
	// service account
	prefixServiceAccount = "svac_" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/federation.go
	// workspace
	prefixWorkspace = "wrkspc_" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/federation.go
	// the org's default workspace (non-prefixed literal)
	workspaceDefault = "default" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/edges.go
)

// The two oauth scopes a federation rule can grant (verified WIF reference; finer
// grained scopes are not currently available). An empty scope defaults to
// scopeWorkspaceDeveloper.
const (
	// all non-administrative API endpoints in the workspace
	scopeWorkspaceDeveloper = "workspace:developer" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/claudewif_test.go
	// the MCP tunnels API
	scopeManageTunnels = "org:manage_tunnels" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/edges.go
)

// Name is the connector's globally unique identifier.
const Name = "olivares.claude-wif"

const defaultBaseURL = "https://api.anthropic.com" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/actuator.go

const defaultAnthropicVersion = "2023-06-01" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/actuator.go

const kindAPIKey = "api_key" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/actuator.go

// pathAPIKeys is shared by credential revocation and Business inventory.
const pathAPIKeys = "/v1/organizations/api_keys" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/actuator.go

// kindServiceAccount is shared by the credential actuator kind check.
const kindServiceAccount = "service_account" //nolint:unused // used by enterprise overlay source-overlay/connectors/claude-wif/actuator_test.go
