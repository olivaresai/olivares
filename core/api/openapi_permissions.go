// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import "github.com/olivaresai/olivares/core/auth"

// The stable core doc's x-required-permission annotations. The module
// doc has carried the extension since (openapi_modules.go stamps it from
// each RouteRegistrar mount); the core doc's builder never did, which made the
// whole stable surface metadata-less — and the console playground's deny-closed
// tenant-admin filter (no metadata ⇒ system-only) then hid it entirely. This
// map is the core counterpart: one entry per operation, each verified against
// the handler's actual authorization call — the annotation documents the check
// the handler performs, it never replaces it.
//
// Operations deliberately NOT annotated (they gate on no single permission, so
// any value here would be a lie; the playground's deny-closed filter hides them
// from tenant admins, which loses nothing of substance):
//   - logout / refreshToken / whoami — any authenticated principal
//     (handlers_auth.go); pure session plumbing.
//   - authCapabilities — the SELF capability projection (handlers_capabilities.go).
//     It gates on no permission BY DESIGN and not by omission: it has no subject
//     input at all, so there is nothing for a permission to protect against, and
//     requiring one would make the console unable to ask about the operator in
//     front of it unless that operator already held a privileged read. Each
//     question inside is decided by the FULL authorization of the operation it
//     names, which is a different check per question and could not be one value
//     here. The privileged, subject-resolving surface remains AuthZEN with its
//     authz:read.
//   - searchConsole — authorized per result kind inside the handler
//     (search.go), not at the route.
//   - getBrowserSession / migrateBrowserSession — the signed-in user's own
//     cookie session, from the same origin (browser_session.go); pure session
//     plumbing like refreshToken.
//   - exchangeToken — any authenticated caller (tokenExchangeRoute); the authority
//     to down-scope comes from the subject token, which can only yield a lesser
//     token (handlers_tokenexchange.go), so no permission of the caller decides it.
//
// The four token operations ARE annotated with the tenant-path permission
// (handlers_core.go: superadmin passes outright, everyone else needs
// token:read/token:write on the token's bound tenant) — that is the permission
// a non-superadmin caller must hold, which is exactly what the annotation is
// for.
var corePermissions = map[string]string{
	"getMCPGateway": "tenant:admin", "addMCPGatewayServer": "tenant:admin", "updateMCPGatewayServer": "tenant:admin", "removeMCPGatewayServer": "tenant:admin", "testMCPGatewayServer": "tenant:admin", "setMCPGatewaySessionTools": "tenant:admin",
	// What a subject reaches (reach.go: reachView asks user:read for anyone but the
	// person themselves, who reads their own without it).
	"getReach": "user:read",
	// Every installed component and its signed evidence (server.go: tenantRoute
	// observability:attestation:read).
	"listAttestationComponents": "observability:attestation:read",
	// The edition summary (edition_summary.go: systemRoute system:admin).
	"getEditionSummary": "system:admin",
	// AuthZEN search (server.go: authzenRoute azKindSearch, tenantRoute authz:read).
	"searchAuthzenSubjects":  string(auth.PermAuthzRead),
	"searchAuthzenResources": string(auth.PermAuthzRead),
	"getTOTPPolicy":          "system:admin",
	"setTOTPPolicy":          "system:admin",
	// How the console looks (console_appearance.go: systemRoute system:admin). Everyone reads
	// getBrandingAsset, which has no permission.
	"getConsoleStyling":          "system:admin",
	"setConsoleStyling":          "system:admin",
	"removeConsoleStyling":       "system:admin",
	"getConsoleBranding":         "system:admin",
	"setConsoleBranding":         "system:admin",
	"removeConsoleBranding":      "system:admin",
	"getConsoleBrandingAsset":    "system:admin",
	"setConsoleBrandingAsset":    "system:admin",
	"removeConsoleBrandingAsset": "system:admin",
	// Administrative step-up policy (handlers_stepup_policy.go: authzSystem system:admin).
	"getConsoleExposure":          "system:admin",
	"setConsoleExposure":          "system:admin",
	"getServerAddress":            "system:admin",
	"getHostAdminState":           "system:admin",
	"createHostAdmin":             "system:admin",
	"setServerAddress":            "system:admin",
	"setServerPort":               "system:admin",
	"replaceServerCA":             "system:admin",
	"getServerCertificate":        "system:admin",
	"uploadServerCertificate":     "system:admin",
	"revertServerCertificate":     "system:admin",
	"getServerACME":               "system:admin",
	"saveServerACME":              "system:admin",
	"removeServerACME":            "system:admin",
	"retireServerACMELegacyToken": "system:admin",
	"getStepUpPolicy":             "system:admin",
	"setStepUpPolicy":             "system:admin",
	"getUserTOTPStatus":           "membership:read",
	"resetUserTOTP":               string(auth.PermAuthenticatorWrite),
	// Deployment tracing choices (server.go: systemRoute("system:admin"); the PUT
	// additionally requires the configured step-up inside the handler).
	"getInvitationSettings":   "system:admin",
	"saveInvitationSettings":  "system:admin",
	"getSessionIdleSettings":  "system:admin",
	"saveSessionIdleSettings": "system:admin",
	"getTracingSettings":      "system:admin",
	"saveTracingSettings":     "system:admin",
	"getHostStatus":           "system:admin",
	// Agents + access graph (handlers_core.go).
	"listAgents":      "agent:read",
	"getAgent":        "agent:read",
	"createAgent":     "agent:write",
	"updateAgent":     "agent:write",
	"deleteAgent":     "agent:write",
	"listAccessEdges": "accessgraph:read",

	// Audit ledger (handlers_audit.go).
	"listAuditEvents":       "audit:read",
	"listRecentAuditEvents": "audit:read",
	"countAuditBlocks":      "audit:read",
	"verifyAuditChain":      "audit:read",
	"getSecurityPosture":    "audit:read",
	"exportAuditLedger":     "audit:read",
	"getAuditPubkey":        "audit:read",
	"listSystemAuditEvents": "system:admin",

	// Users + memberships (handlers_core.go, handlers_members.go).
	"listUsers":           "user:read",
	"listSuperadmins":     "user:read",
	"listMembers":         "user:read",
	"removeMember":        "user:write",
	"resetMemberPassword": "user:write",
	"memberToReplace":     "user:write",
	"getDefaultRole":      "membership:read",
	"setDefaultRole":      "membership:write",
	"createUser":          "user:write",
	"disableSuperadmin":   "user:write",
	"enableSuperadmin":    "user:write",
	"deleteUserSessions":  "user:write",
	"grantMembership":     "membership:write",

	// Business seams: groups of the operator's own and member suspension (handlers_groups.go, handlers_members.go).
	"createGroup":       "membership:write",
	"deleteGroup":       "membership:write",
	"addGroupMember":    "membership:write",
	"removeGroupMember": "membership:write",
	"suspendMember":     "user:write",
	"reactivateMember":  "user:write",

	// Tokens (handlers_core.go; tenant path, see the doc comment above).
	"listTokens":  "token:read",
	"issueToken":  "token:write",
	"revokeToken": "token:write",
	"rotateToken": "token:write",

	// Workspaces (handlers_scoping.go).
	"listWorkspaces":     "tenant:read",
	"getWorkspace":       "tenant:read",
	"createWorkspace":    "tenant:admin",
	"updateWorkspace":    "tenant:admin",
	"setWorkspaceParent": "tenant:admin",

	// Connector health (handlers_connector_health.go).
	"getConnectorHealth": "health:status:read",

	// Tenant provisioning (handlers_core.go).
	"getResidencyRegistry": "system:admin",
	"listOrgs":             "system:admin",
	"createOrg":            "system:admin",
	"setOrgRegion":         "system:admin",
	"setOrgStatus":         "system:admin",
	"dropOrg":              "system:admin",

	// Console admin surface — all superadmin (handlers_console_ops.go,
	// handlers_secrets.go, handlers_sources.go, handlers_connectors.go,
	// handlers_sso_config.go, handlers_license.go).
	"getSetupStatus":       "system:admin",
	"getHealthSummary":     "system:admin",
	"getKeyCustody":        "system:admin",
	"getBusSnapshot":       "system:admin",
	"getEffectiveConfig":   "system:admin",
	"createSupportBundle":  "system:admin",
	"refreshUpdateStatus":  "system:admin",
	"listSecrets":          "system:admin",
	"putSecret":            "system:admin",
	"deleteSecret":         "system:admin",
	"revealSecret":         "tenant:read",
	"getVaultCode":         "tenant:read",
	"generatePassword":     "tenant:read",
	"getLicenseStatus":     "system:admin",
	"installLicense":       "system:admin",
	"uninstallLicense":     "system:admin",
	"activateLicenseKey":   "system:admin",
	"listConnectorCatalog": "system:admin",
	"putConnector":         "system:admin",
	"deleteConnector":      "system:admin",
	"testConnector":        "system:admin",
	"listSources":          "system:admin",
	"putSource":            "system:admin",
	"deleteSource":         "system:admin",
	"getSSOConfig":         "system:admin",
	"putSSOConfig":         "system:admin",
	"deleteSSOConfig":      "system:admin",
	"releaseRequireSSO":    "system:admin",
	"testSSOConfig":        "system:admin",
	"listSSOClaims":        "system:admin",
	"listTenantSSOClaims":  "tenant:admin",

	// Notification destinations (handlers_notify_destinations.go).
	"listNotifyDestinations":  "system:admin",
	"putNotifyDestination":    "system:admin",
	"deleteNotifyDestination": "system:admin",
	"testNotifyDestination":   "system:admin",

	// Completed surfaces: each value is the gate the route registration in
	// server.go applies (tenantRoute/entityRoute/systemRoute/authzenRoute).
	"listAgentGroups":        "agent:read",
	"getAgentGroup":          "agent:read",
	"listAgentGroupMembers":  "agent:read",
	"createAgentGroup":       "agent:write",
	"updateAgentGroup":       "agent:write",
	"deleteAgentGroup":       "agent:write",
	"addAgentGroupMember":    "agent:write",
	"removeAgentGroupMember": "agent:write",
	"getEffectiveRights":     "authz:admin",
	"getWorkspaceSummary":    "tenant:read",
	"getWorkspaceContents":   "tenant:admin",
	"listInvites":            "membership:read",
	"listGroups":             "membership:read",
	"revokeInvite":           "membership:write",
	"resendInvite":           "membership:write",
	"onboardMember":          "membership:write",
	"setGroupRole":           "membership:write",
	"setGroupParent":         "membership:write",
	"setGroupWorkspace":      "membership:write",
	"getActivationStatus":    "system:admin",
	"previewActivation":      "system:admin",
	"applyActivation":        "system:admin",
	"triggerBackup":          "system:admin",
	"recordCLIBackup":        "system:admin",
	"listBackups":            "system:admin",
	"getBackup":              "system:admin",
	"deleteBackup":           "system:admin",
	"downloadBackup":         "system:admin",
	"listDRJobs":             "system:admin",
	"streamDRJob":            "system:admin",
	"listPendingRestores":    "system:admin",
	"uploadRestore":          "system:admin",
	"applyRestore":           "system:admin",
	"approveRestore":         "system:admin",
	"getDRSchedule":          "system:admin",
	"putDRSchedule":          "system:admin",
	"getLogBuffer":           "system:admin",
	"streamLogs":             "system:admin",
	"getModuleSelection":     "system:admin",
	"selectModules":          "system:admin",
	"getEngineUpdate":        "system:admin",
	"applyEngineUpdate":      "system:admin",
	"reloadRuntime":          "system:admin",
	"getSourceContentDiff":   "system:admin",
	"listSSOIdPs":            "system:admin",
	"getSSOIdP":              "system:admin",
	"putSSOIdP":              "system:admin",
	"deleteSSOIdP":           "system:admin",
	"testSSOIdP":             "system:admin",
	"getTenantSSOConfig":     "system:admin",
	"putTenantSSOConfig":     "system:admin",
	"deleteTenantSSOConfig":  "system:admin",
	"testTenantSSOConfig":    "system:admin",
	"listTenantSSOIdPs":      "system:admin",
	"getTenantSSOIdP":        "system:admin",
	"putTenantSSOIdP":        "system:admin",
	"deleteTenantSSOIdP":     "system:admin",
	"testTenantSSOIdP":       "system:admin",
}

// stampCorePermissions walks the built paths object and stamps
// x-required-permission on every operation with a corePermissions entry.
func stampCorePermissions(paths map[string]any) {
	for _, item := range paths {
		pathItem, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for _, maybeOp := range pathItem {
			o, ok := maybeOp.(map[string]any)
			if !ok {
				continue
			}
			id, _ := o["operationId"].(string)
			if perm, found := corePermissions[id]; found {
				o["x-required-permission"] = perm
			}
		}
	}
}
