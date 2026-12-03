//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// shareRoutes registers, in the Community build, every route the Business build serves for
// sharing a session with named guests and a folder by link (EDITIONS K4), so each one answers
// the edition refusal and none answers the router's 404. The build does not carry sharing:
// the shares a licensed build stored stay in the store, and the same server reads them again
// with a Business license.
func (m *Module) shareRoutes(reg api.RouteRegistrar) {
	reg.Handle("POST", "/runs/{ref}/shares", permRunWrite, sessionSharingRequired)
	reg.Handle("GET", "/runs/{ref}/shares", permRunWrite, sessionSharingRequired)
	reg.Handle("POST", "/runs/{ref}/shares/{share}/revoke", permRunWrite, sessionSharingRequired)
	reg.Handle("POST", "/runs/{ref}/shares/{share}/proposals/{proposal}/decision", permRunWrite, sessionSharingRequired)
	reg.Handle("GET", "/shares/{share}", permRunOutput, sessionSharingRequired)
	reg.Handle("POST", "/shares/{share}/proposals", permRunWrite, sessionSharingRequired)
	reg.Handle("POST", "/workspaces/{ref}/shares", permWsWrite, shareLinksRequired)
	reg.Handle("GET", "/workspaces/{ref}/shares", permWsRead, shareLinksRequired)
	reg.Handle("DELETE", "/workspaces/{ref}/shares/{id}", permWsWrite, shareLinksRequired)
	reg.Handle("GET", "/share-links/policy", permWsRead, shareLinksRequired)
	reg.Handle("PUT", "/share-links/policy", permWsAdmin, shareLinksRequired)
}

// sessionSharingRequired returns HTTP 403 with edition_required because sharing a session with named guests is part of Olivares AI Business; no run, share or proposal is read or changed.
func sessionSharingRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.SessionSharingEditionRequired("Session sharing")))
}

// shareLinksRequired returns HTTP 403 with edition_required because sharing a folder by link is part of Olivares AI Business; no folder, link or policy is read or changed.
func shareLinksRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.SessionSharingEditionRequired("Sharing a folder by link")))
}

// sessionsShareBody declares the request bodies of the sharing routes the Community build
// registers: the bodies the Business build reads (its session-guest and share-link handlers),
// so a client is written once for both builds.
func sessionsShareBody(method, pattern string) (sessionsClosureRequestBodyDeclaration, bool) {
	switch method + " " + pattern {
	case http.MethodPost + " /runs/{ref}/shares":
		return sessionsClosureBodyDeclaration(true, sessionsClosureClosedObject(oas.Obj(
			"guest_email", oas.Obj("type", "string", "minLength", 1,
				"description", "The address of the person in this organization the session is shared with."),
			"minutes", oas.Obj("type", "integer", "minimum", 0, "maximum", 60,
				"description", "How long the share lasts, 1 to 60 minutes; 0 or absent is 15."),
		), "guest_email")), true
	case http.MethodPost + " /runs/{ref}/shares/{share}/proposals/{proposal}/decision":
		return sessionsClosureBodyDeclaration(true, sessionsClosureClosedObject(oas.Obj(
			"approve", oas.Obj("type", "boolean",
				"description", "true sends the guest's message into the session; false rejects it and sends nothing."),
		), "approve")), true
	case http.MethodPost + " /shares/{share}/proposals":
		return sessionsClosureBodyDeclaration(true, sessionsClosureClosedObject(oas.Obj(
			"text", oas.Obj("type", "string", "minLength", 1,
				"description", "The message the guest proposes, for the session's owner to approve or reject."),
		), "text")), true
	case http.MethodPost + " /workspaces/{ref}/shares":
		return sessionsClosureBodyDeclaration(true, sessionsClosureClosedObject(oas.Obj(
			"path", oas.Obj("type", "string",
				"description", "The file or subfolder to share, below the folder; empty is the folder."),
			"access", oas.Obj("type", "string",
				"description", "read, the only access a link gives."),
			"expires_in_seconds", oas.Obj("type", "integer", "minimum", 0,
				"description", "The link's life; 0 is seven days, or the organization's maximum when that is shorter."),
			"password", oas.Obj("type", "string",
				"description", "Makes the link ask for it."),
			"max_downloads", oas.Obj("type", "integer", "minimum", 0,
				"description", "Caps the files the link serves; 0 is no cap."),
			"guests", oas.Obj("type", "array", "items", oas.Obj("type", "string"),
				"description", "The people the link is for, each of whom gets a code of their own: a label, never an account."),
		))), true
	case http.MethodPut + " /share-links/policy":
		return sessionsClosureBodyDeclaration(true, sessionsClosureClosedObject(oas.Obj(
			"enabled", oas.Obj("type", "boolean",
				"description", "Whether the organization's folders may be shared by link."),
			"max_days", oas.Obj("type", "integer", "minimum", 0, "maximum", 365,
				"description", "The longest life a link may have, in days; 0 is the default."),
		))), true
	case http.MethodPost + " /runs/{ref}/shares/{share}/revoke",
		http.MethodDelete + " /workspaces/{ref}/shares/{id}":
		// The path names the share: a body would be a second place to say it.
		return sessionsClosureRequestBodyDeclaration{kind: sessionsClosureBodyless}, true
	}
	return sessionsClosureRequestBodyDeclaration{}, false
}
