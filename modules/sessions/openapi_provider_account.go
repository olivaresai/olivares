// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

func sessionsPatchProviderAccountMetadataSchema() map[string]any {
	schema := sessionsClosureClosedObject(oas.Obj(
		"name", oas.Obj("type", "string", "description", "Renames the account. Omit to keep the name; null is refused. The name is checked exactly as given: lowercase ASCII, a letter first, then letters, digits or '-', at most 32 characters (422 otherwise). A name already used by another account of the same environment, of any driver or state, answers 409 and is never replaced. The reference, homes and launch configuration do not change. Repeating the current name is a no-op."),
		"display_name", oas.Obj("type", "string", "description", "Display label only. Omit to preserve the label; explicit null is refused. Surrounding whitespace is trimmed; the normalized label is at most 200 UTF-8 bytes and contains no control characters. Empty clears it. The reference, homes and launch configuration do not change. Repeating the current normalized label is a no-op."),
		"accent", oas.Obj("type", "string", "enum", oas.Enum(append([]string{""}, providerAccentNames...)...), "description", "Display-only accent color. Omit to preserve it; empty clears it; null is refused. Color carries no state or authority."),
	))
	schema["minProperties"] = 1
	return schema
}

// sessionsOwnSignInFlowSchema is a login in progress, as the vendor's own sign-in of a
// person's own account relays it: its link and one-time code, never a pasted code or key.
func sessionsOwnSignInFlowSchema() map[string]any {
	text := func(description string) map[string]any { return oas.Obj("type", "string", "description", description) }
	return oas.Obj("type", "object", "required", oas.Enum("id", "driver", "state"), "properties", oas.Obj(
		"id", oas.Obj("type", "string", "format", "uuid", "description", "The login in progress; only its owner reads, completes or cancels it."),
		"driver", text("The account's tool."),
		"account_ref", text("The account the login is for."),
		"state", oas.Obj("type", "string", "enum", oas.Enum("starting", "needs_code", "needs_key", "waiting", "checking", "signed_in", "failed"),
			"description", "needs_code: paste the code the vendor's page shows; needs_key: type the API key the tool's own login asks for; waiting: approve on the link (and enter user_code there)."),
		"url", text("The vendor's own sign-in page, as the tool printed it."),
		"user_code", text("The one-time code to enter on that page, for a device login."),
		"message", text("Why the login ended without signing in, or what to do next."),
	))
}

// lastSignedInDescription is the one text of last_signed_in_at on both sign-in status reads.
const lastSignedInDescription = "When the product last confirmed this account's sign-in, for a named account only (absent for the default login and for an account never signed in through the product). It says the account was signed in before."

// sessionsOwnSignInStatusSchema is what the tool itself says of the login in the account's home.
func sessionsOwnSignInStatusSchema() map[string]any {
	text := func() map[string]any { return oas.Obj("type", "string") }
	method := oas.Obj("type", "object", "required", oas.Enum("id", "label"), "properties", oas.Obj(
		"id", text(), "label", text(), "default", oas.Obj("type", "boolean"),
		"key", oas.Obj("type", "boolean", "description", "The tool's own login waits for an API key its vendor issues: the sign-in reaches needs_key."),
	))
	return oas.Obj("type", "object", "required", oas.Enum("driver", "installed", "signed_in"), "properties", oas.Obj(
		"driver", text(), "installed", oas.Obj("type", "boolean"), "signed_in", oas.Obj("type", "boolean"),
		"method", text(), "account", text(), "plan", text(), "account_ref", text(),
		"last_signed_in_at", oas.Obj("type", "string", "format", "date-time", "description", lastSignedInDescription),
		"reason", oas.Obj("type", "string", "description", "Why a tool that is logged in some other way cannot run a session here; absent otherwise."),
		"checking", oas.Obj("type", "boolean", "description", "The tool's own status command did not answer in time on this node: whether it is signed in is unknown (signed_in is false because nothing confirmed a login), never a failure. Nothing keeps this answer, so the next read asks the tool again, and it never refuses a session's start. Absent otherwise."),
		"methods", oas.Obj("type", "array", "items", method, "description", "The official login methods the tool offers, when it offers more than one, in the order to offer them."),
		"ended_reason", oas.Obj("type", "string", "enum", oas.Enum("credential_removed", "credential_refused"),
			"description", "Why a previously signed-in named account is now signed out. credential_removed means the tool's credential file is gone. credential_refused means the file remains and the tool reports signed out. Omitted when the engine cannot establish either reason."),
		"pending", sessionsOwnSignInFlowSchema(),
	))
}

// sessionsOwnSignInResponses documents the sign-in of a person's own account
// (provider_account_signin.go): its owner's only, and no-store throughout.
func sessionsOwnSignInResponses(method, pattern string) (map[string]any, bool) {
	var ok map[string]any
	switch method + " " + pattern {
	case http.MethodGet + " /provider-accounts/{ref}/sign-in":
		ok = oas.Obj("200", oas.Obj("description", "what the tool says of the login in the caller's own account, and the caller's sign-in of it still in progress",
			"content", oas.Obj("application/json", oas.Obj("schema", sessionsOwnSignInStatusSchema()))))
	case http.MethodPost + " /provider-accounts/{ref}/sign-in":
		ok = oas.Obj("202", oas.Obj("description", "the tool's own login started in the caller's own account",
			"content", oas.Obj("application/json", oas.Obj("schema", sessionsOwnSignInFlowSchema()))))
	case http.MethodGet + " /provider-accounts/{ref}/sign-in/{id}":
		ok = oas.Obj("200", oas.Obj("description", "the caller's own login in progress",
			"content", oas.Obj("application/json", oas.Obj("schema", sessionsOwnSignInFlowSchema()))))
	case http.MethodPost + " /provider-accounts/{ref}/sign-in/{id}/code":
		ok = oas.Obj("202", oas.Obj("description", "the pasted code or key was handed to the tool",
			"content", oas.Obj("application/json", oas.Obj("schema", sessionsOwnSignInFlowSchema()))))
	case http.MethodDelete + " /provider-accounts/{ref}/sign-in/{id}":
		ok = oas.Obj("200", oas.Obj("description", "the login was stopped, or had already ended",
			"content", oas.Obj("application/json", oas.Obj("schema", oas.Obj("type", "object", "required", oas.Enum("ok"), "properties", oas.Obj("ok", oas.Obj("type", "boolean")))))))
	default:
		return nil, false
	}
	resp := api.GenericModuleResponses()
	delete(resp, "200")
	for code, v := range ok {
		resp[code] = v
	}
	resp["403"] = oas.JSONResp("the caller is not the account's owner (an administrator, who sees the account as metadata), lacks the own-account permission, or the account's tool is not assigned to the caller (every route but the cancel)")
	resp["404"] = oas.JSONResp("no such account for the caller: unknown, or another person's own account; or no such login in progress")
	resp["409"] = oas.JSONResp("the account is nobody's own (an administrator signs it in from AI tools), is retired or disabled, uses a managed credential, or the login is not waiting for a code; a code is refused, and the login ended, when the account was retired or disabled since the login started")
	resp["503"] = oas.JSONResp("this node runs no tool sign-in, or cannot read the tool's status")
	return resp, true
}
