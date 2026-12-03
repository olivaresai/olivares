// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api

// PublishedOpenAPI is the document this build publishes: what `olivares openapi` prints and
// what a running server serves at GET /openapi.json and GET /openapi.beta.json. The Community
// build publishes what Olivares AI Community offers, the routes it registers minus the ones
// placed in a higher edition (CommunityOpenAPI). The committed web/openapi documents, the web
// client and the SDKs are generated from that output.
func PublishedOpenAPI(doc map[string]any) map[string]any { return CommunityOpenAPI(doc) }
