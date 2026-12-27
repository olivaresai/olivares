// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api/oas"
)

// sessionsQueryParameters publishes the query parameters the routes read that no other part
// of sessionsParameters describes. One is required when the route refuses without it.
func sessionsQueryParameters(method, pattern string) []map[string]any {
	text := func(name, description string, required bool) map[string]any {
		return oas.Param(name, "query", description, required, oas.Obj("type", "string"))
	}
	path := func(description string) map[string]any {
		return oas.Param("path", "query", description, true, oas.Obj("type", "string", "minLength", 1))
	}
	number := func(name, description string, least int) map[string]any {
		return oas.Param(name, "query", description, false, oas.Obj("type", "integer", "minimum", least))
	}
	flag := func(name, description string) map[string]any {
		return oas.Param(name, "query", description, false, oas.Obj("type", "boolean"))
	}
	page := []map[string]any{
		oas.Param("limit", "query", "Page size; default and maximum follow the store's list contract.", false, oas.Obj("type", "integer", "minimum", 1, "maximum", 1000)),
		text("cursor", "Opaque cursor returned by the previous page.", false),
	}
	const inFolder = ", relative to the folder's root."
	switch method + " " + pattern {
	case http.MethodGet + " /workspaces/{ref}/git-trust", http.MethodDelete + " /workspaces/{ref}/git-trust",
		http.MethodGet + " /runs/{ref}/git-trust", http.MethodDelete + " /runs/{ref}/git-trust":
		return []map[string]any{text("path", "The repository: a directory inside the folder, relative to it or from the server's root. Omit for the folder itself.", false)}
	case http.MethodGet + " /workspaces/{ref}/files":
		return append([]map[string]any{text("path", "The directory to list"+inFolder+" Omit for the root itself.", false)}, page...)
	case http.MethodGet + " /workspaces/{ref}/files/stat":
		return []map[string]any{text("path", "The file or directory"+inFolder+" Omit for the root itself.", false)}
	case http.MethodGet + " /workspaces/{ref}/files/raw":
		return []map[string]any{
			path("The file to read" + inFolder),
			oas.Param("rev", "query", "HEAD answers the content the repository's HEAD holds for the file. Omit for the file as it is now.", false, oas.Obj("type", "string", "enum", oas.Enum(headRev))),
		}
	case http.MethodGet + " /workspaces/{ref}/files/archive":
		return []map[string]any{oas.Param("path", "query", "A file or directory to put in the zip"+inFolder+" Repeat it for each one.", true,
			oas.Obj("type", "array", "minItems", 1, "items", oas.Obj("type", "string", "minLength", 1)))}
	case http.MethodPost + " /workspaces/{ref}/files/dir":
		return []map[string]any{path("The directory to make" + inFolder)}
	case http.MethodDelete + " /workspaces/{ref}/files":
		return []map[string]any{
			path("The file or directory to delete" + inFolder),
			oas.Param("recursive", "query", "true deletes a directory with everything in it; without it a directory that is not empty is refused.", false, oas.Obj("type", "boolean")),
		}
	case http.MethodGet + " /runs/{ref}/diff/file":
		return []map[string]any{path("The file, relative to the repository's top folder.")}
	case http.MethodGet + " /runs/{ref}/changes/file":
		return []map[string]any{
			path("The file, relative to the session's folder."),
			oas.Param("rev", "query", "HEAD answers the text the repository's HEAD holds for the file. Omit for the file as it is now; not accepted with turn.", false, oas.Obj("type", "string", "enum", oas.Enum(headRev))),
			number("turn", "Read the file as this turn of the session kept it; side is required with it.", 1),
			oas.Param("side", "query", "With turn: the file at the turn's start, at its end, or as it is now.", false, oas.Obj("type", "string", "enum", oas.Enum("start", "end", "current"))),
		}
	case http.MethodGet + " /runs/{ref}/activity/calls/{call}":
		return []map[string]any{
			text("agent", "The subagent that made the call. Omit for the session's own.", false),
			number("offset", "The byte of the result the page starts at.", 0),
			oas.Param("limit", "query", "The most bytes of the result the page holds; a larger value is treated as the maximum.", false,
				oas.Obj("type", "integer", "minimum", 1, "maximum", activityCallPageMax, "default", activityCallPageDefault)),
		}
	case http.MethodGet + " /runs/{ref}/activity/agents/{agent}/lines":
		return []map[string]any{
			number("after", "The record to start from.", 0),
			oas.Param("limit", "query", "The most lines the page holds; a larger value is treated as the maximum.", false,
				oas.Obj("type", "integer", "minimum", 1, "maximum", activityAgentLinesMax, "default", activityAgentLinesDefault)),
		}
	case http.MethodGet + " /runs/{ref}/events":
		return page[:1]
	case http.MethodGet + " /runs/{ref}/attach":
		return []map[string]any{
			number("from", "Resume from this output sequence number.", 0),
			number("tail", "Start with at most this many of the newest buffered frames; ignored with from or before.", 0),
			number("before", "Read the buffered frames before this sequence number.", 0),
			oas.Param("history", "query", "1 sends the conversation before the buffered output first, for a tool that keeps one.", false, oas.Obj("type", "string", "enum", oas.Enum("1"))),
		}
	case http.MethodGet + " /workspaces/{ref}/terminals/{tid}/stream", http.MethodGet + " /runs/{ref}/terminals/{tid}/stream":
		return []map[string]any{number("from", "Resume from this output offset.", 0)}
	case http.MethodPost + " /runs/{ref}/queue/{id}/steer":
		return []map[string]any{oas.Param("interrupt", "query", "When 1 or true on a tool without native mid-turn steer, cleanly interrupt the active turn first and immediately send the queued message.", false, oas.Obj("type", "string", "enum", oas.Enum("1", "true")))}
	case http.MethodGet + " /stream":
		return []map[string]any{
			text("ref", "Only the rows of this external session id that name no provider profile.", false),
			text("live_ref", "Only this row of GET /live; 404 when the caller reads no such row.", false),
			text("run_ref", "Only the rows of this session of GET /runs; 404 when the caller reads no such session. The stream ends when the session does.", false),
		}
	case http.MethodGet + " /source-items":
		return []map[string]any{
			text("url", "The https address of the GitHub issue or pull request.", true),
			text("workspace_ref", "The registered folder whose approved repository binding reads it.", true),
		}
	case http.MethodDelete + " /network-folders/{name}":
		return []map[string]any{
			flag("force", "true removes the folder although sessions run in it; without it the answer is 409."),
			flag("keep_workspace", "true keeps the folder registered; without it its registration is removed too."),
			flag("host_handled", "true says the host no longer mounts the folder, so the server does not unmount it."),
		}
	case http.MethodPost + " /providers/{ref}/test":
		return []map[string]any{flag("deep", "true also sends the provider's default model a few small requests to see what it can do. Only a self-hosted openai_compatible provider without a vendor preset takes it.")}
	case http.MethodGet + " /provider-profiles":
		return append([]map[string]any{text("state", "Only the profiles in this state; absent lists every state.", false)}, page...)
	case http.MethodGet + " /provider-source-bindings":
		return append([]map[string]any{text("profile_ref", "Only the bindings of this profile.", false)}, page...)
	case http.MethodGet + " /provider-accounts":
		return append([]map[string]any{
			text("environment", "Only the accounts of this execution environment.", false),
			text("driver", "Only the accounts of this tool.", false),
			text("state", "Only the accounts in this state; absent lists every state.", false),
		}, page...)
	case http.MethodGet + " /provider-accounts/mine":
		return page
	case http.MethodGet + " /templates":
		return append([]map[string]any{
			flag("builtin", "true lists the built-in templates only and false the others only; absent lists both."),
			flag("include_archived", "true keeps the archived templates of the returned page; without it they are left out."),
			flag("missions", "true keeps only the templates of the returned page that carry a mission."),
		}, page...)
	case http.MethodGet + " /schedules", http.MethodGet + " /bridges":
		return append([]map[string]any{oas.Param("owner", "query", "all lists everybody's, which needs the right to administer them. Omit for the caller's own.", false, oas.Obj("type", "string", "enum", oas.Enum("all")))}, page...)
	case http.MethodGet + " /schedules/{id}", http.MethodGet + " /schedules/{id}/runs":
		// Newest first: the store takes no cursor beside a sort.
		return []map[string]any{oas.Param("limit", "query", "The most of its runs the answer carries, newest first.", false, oas.Obj("type", "integer", "minimum", 1, "maximum", 100, "default", 20))}
	case http.MethodGet + " /bridges/{id}":
		return page[:1]
	case http.MethodGet + " /bridges/{id}/events":
		return page
	}
	return nil
}
