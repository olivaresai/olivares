// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api_test

import "github.com/olivaresai/olivares/core/api"

// The Community build serves what Olivares AI Community offers: the document `olivares
// openapi` prints for it.
const buildPublishesPaid = false

func publishedForBuild(doc map[string]any) map[string]any { return api.CommunityOpenAPI(doc) }

// withheldStablePaths are the paths of the stable document that carry only operations placed
// above Community, so the Community document has no entry for them (web/openapi/openapi.json
// has none). Named, not counted: a count cannot see one path swapped for another.
var withheldStablePaths = []string{
	"/v1/branding/assets/{slot}",
	"/v1/console/branding",
	"/v1/console/branding/assets/{slot}",
	"/v1/console/mcp-gateway/servers",
	"/v1/console/mcp-gateway/servers/{id}/test",
	"/v1/console/mcp-gateway/session-tools",
	"/v1/console/reach",
	"/v1/console/sso",
	"/v1/console/sso/claims",
	"/v1/console/sso/idps",
	"/v1/console/sso/idps/{alias}",
	"/v1/console/sso/idps/{alias}/test",
	"/v1/console/sso/tenants/{tenant}",
	"/v1/console/sso/tenants/{tenant}/idps",
	"/v1/console/sso/tenants/{tenant}/idps/{alias}",
	"/v1/console/sso/tenants/{tenant}/idps/{alias}/test",
	"/v1/console/sso/tenants/{tenant}/test",
	"/v1/console/sso/test",
	"/v1/console/styling",
	"/v1/members/sso-claims",
}

// keptStableOperations are the paths a withheld row spans that the Community document still
// describes (communityKept, core/api/openapi_community.go), each with exactly the operations it
// keeps: turning deployment-wide require-SSO off stays the way out of a build that once ran SSO.
// The path carries no other verb, so nothing else of SSO is published.
var keptStableOperations = map[string][]string{
	"/v1/console/sso/require-sso": {"delete"},
}
