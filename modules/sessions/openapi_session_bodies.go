// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// sessionsSessionBodyResponses is the responses object of the session and folder operations
// whose handlers sit in Community files: each body derived from the Go type its handler
// writes (oas.SchemaFor), with the statuses the handler answers. A create answers 201, and a
// launch or a handoff that waits for a person's approval 202, with a Location naming the
// approval.
//
// DELETE /runs/{ref} is described with its legal hold in sessionsResponses, and DELETE
// /push/subscriptions/{id} in sessionsPushResponses.
func sessionsSessionBodyResponses(method, pattern string) (map[string]any, bool) {
	responses := api.GenericModuleResponses()
	ok := func(description string, schema map[string]any) {
		responses["200"] = oas.JSONRespSchema(description, schema)
	}
	created := func(description string, schema map[string]any) {
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema(description, schema)
	}
	waiting := func(description string, schema map[string]any) {
		responses["202"] = oas.JSONRespSchema(description, schema)
	}
	// Reading or starting a tool waits for the server that leads and for the tool's home.
	notNow := func() {
		responses["503"] = oas.JSONResp("This server does not lead or has just taken over, a session's start keeps the tool's home busy, or a store is unavailable; try again in a few seconds, or after Retry-After when the answer has it")
	}
	run := sessionsRunWithFactsSchema()
	live := oas.SchemaFor[liveDTO]()
	timeline := sessionsListSchema(oas.SchemaFor[timelineDTO]())
	binding := oas.SchemaFor[providerBindingDTO]()
	handoff := oas.SchemaFor[handoffResultDTO]()
	switched := sessionsSwitchResponseSchema()
	deleted := oas.SchemaFor[deletedDTO]()
	switch method + " " + pattern {
	case http.MethodPost + " /runs":
		created("The session, started", run)
		waiting("The session, waiting for a person's approval (state waiting_approval; Location names the approval)", run)
	case http.MethodPost + " /runs/{ref}/cleanup":
		ok("The session after the cleanup", run)
	case http.MethodPost + " /runs/{ref}/move":
		ok("The session after the move", run)
	case http.MethodPost + " /runs/{ref}/resume":
		ok("The session after the change: resumed, its access changed, or its resume at the usage reset scheduled or canceled", run)
	case http.MethodPost + " /runs/{ref}/tasks/{task}/stop":
		ok("The session after its task was stopped", run)
	case http.MethodPut + " /runs/{ref}/peers":
		ok("The session with its peer choice stored", run)
	case http.MethodGet + " /runs/{ref}/handoff":
		ok("What a handoff of the session would carry", oas.SchemaFor[handoffPreviewDTO]())
		notNow()
	case http.MethodPost + " /runs/{ref}/handoff":
		created("The session the work was handed to", handoff)
		waiting("The handoff, waiting for a person's approval (Location names the approval)", handoff)
		notNow()
	case http.MethodPost + " /runs/{ref}/switch":
		ok("The switch preview (dry_run) or completed switch result", switched)
		waiting("The switch, waiting for human launch approval (Location names the approval)", switched)
		notNow()
	case http.MethodGet + " /runs/{ref}/activity":
		ok("What the session's agents did", oas.SchemaFor[activityDTO]())
	case http.MethodGet + " /runs/{ref}/activity/agents/{agent}":
		ok("One agent's transcript in the session", oas.SchemaFor[activityAgentDTO]())
	case http.MethodGet + " /runs/{ref}/activity/agents/{agent}/lines":
		ok("A page of one subagent's records as conversation lines", oas.SchemaFor[activityAgentLinesDTO]())
	case http.MethodGet + " /runs/{ref}/activity/calls/{call}":
		ok("One call of the session whole, its result a page at a time", oas.SchemaFor[activityCallDTO]())
	case http.MethodGet + " /runs/{ref}/messages":
		ok("A page of the session's messages", sessionsMessagesSchema())
		notNow()
	case http.MethodGet + " /runs/{ref}/events":
		ok("A page of the session's events", sessionsListSchema(oas.SchemaFor[runEventDTO]()))
	case http.MethodGet + " /runs/{ref}/changes":
		ok("The files the session changed in its folder", oas.SchemaFor[runChangesDTO]())
	case http.MethodGet + " /runs/{ref}/changes/file":
		ok("One file of the session's folder: as it is now, as git HEAD holds it (rev=HEAD), or at a turn snapshot", oas.SchemaFor[runChangedFileDTO]())
	case http.MethodGet + " /runs/{ref}/outputs":
		ok("The files the session made or changed in its folder since it started, newest first", oas.SchemaFor[runOutputsDTO]())
	case http.MethodGet + " /runs/{ref}/diff":
		ok("The session branch against its base", oas.SchemaFor[runWorktreeDiffDTO]())
	case http.MethodGet + " /runs/{ref}/diff/file":
		ok("One file at the base and at the branch tip", oas.SchemaFor[runWorktreeDiffFileDTO]())
	case http.MethodGet + " /live":
		ok("A page of the live sessions", sessionsListSchema(live))
	case http.MethodGet + " /live/{ref}", http.MethodGet + " /live/by-id/{live_ref}":
		ok("The live session", live)
	case http.MethodGet + " /live/{ref}/timeline", http.MethodGet + " /live/by-id/{live_ref}/timeline":
		ok("A page of the live session's timeline", timeline)
	case http.MethodPost + " /forwarded-variables/mask":
		ok("How many places the mask masked in how many files, the files a dry run would touch, and what it could not mask", oas.SchemaFor[ForwardedMaskReport]())
	case http.MethodPost + " /tool-file-masks/give-up":
		ok("What giving up the mask of the run's tool files did, or with dry_run would do", oas.SchemaFor[GiveUpReport]())
	case http.MethodGet + " /source-items":
		ok("The issue or pull request a start names, as its page shows it", oas.SchemaFor[sourceItemDTO]())
	case http.MethodGet + " /tools":
		ok("Every tool this build knows", oas.SchemaFor[toolsDTO]())
	case http.MethodGet + " /provider-source-bindings":
		ok("A page of the provider source bindings", sessionsListSchema(binding))
	case http.MethodPost + " /provider-source-bindings":
		created("The provider source binding", binding)
	case http.MethodGet + " /provider-source-bindings/{ref}":
		ok("The provider source binding", binding)
	case http.MethodPost + " /provider-source-bindings/{ref}/revoke":
		ok("The provider source binding, revoked", binding)
	case http.MethodPost + " /workspaces":
		created("The registered folder", sessionsWorkspaceSchema())
	case http.MethodPatch + " /workspaces/{ref}":
		ok("The registered folder after the change", sessionsWorkspaceSchema())
	case http.MethodDelete + " /workspaces/{ref}":
		ok("The folder's registration is removed; its files are not touched", deleted)
	case http.MethodGet + " /workspaces/{ref}/files":
		ok("A page of the folder's entries", oas.SchemaFor[fileListResponse]())
	case http.MethodGet + " /workspaces/{ref}/files/stat":
		ok("The file or folder", oas.SchemaFor[fileEntry]())
	case http.MethodGet + " /workspaces/{ref}/files/raw":
		ok("The file's content, as the folder or git HEAD holds it", oas.SchemaFor[fileReadResponse]())
	case http.MethodPut + " /workspaces/{ref}/files/raw":
		ok("The file as written", oas.SchemaFor[writeResponse]())
	case http.MethodPost + " /workspaces/{ref}/files/dir":
		created("The folder, made", oas.SchemaFor[fileEntry]())
	case http.MethodPost + " /workspaces/{ref}/files/move":
		ok("The file or folder is at its new path", oas.SchemaFor[movedDTO]())
	case http.MethodDelete + " /workspaces/{ref}/files":
		ok("The file or folder is removed", deleted)
	case http.MethodGet + " /workspaces/{ref}/terminals", http.MethodGet + " /runs/{ref}/terminals":
		// JSONArray supplies its own marshaler, so publish the terminal row explicitly.
		terminals := sessionsWithProperties(oas.SchemaFor[terminalListDTO](), oas.Obj(
			"items", oas.Obj("type", "array", "items", oas.SchemaFor[terminalRowDTO]()),
		))
		ok("The caller's terminals in the folder", terminals)
	case http.MethodPost + " /workspaces/{ref}/terminals", http.MethodPost + " /runs/{ref}/terminals":
		created("The terminal, started", oas.SchemaFor[terminalStartedDTO]())
		responses["423"] = oas.JSONResp("a legal hold covers the folder and this host or remote node cannot keep it read-only (legal_hold)")
		responses["503"] = oas.JSONResp("legal-hold check unavailable; nothing was opened in this folder (legal_hold_unavailable)")
	case http.MethodDelete + " /workspaces/{ref}/terminals/{tid}", http.MethodDelete + " /runs/{ref}/terminals/{tid}":
		ok("The terminal is closed", oas.SchemaFor[terminalClosedDTO]())
	case http.MethodPost + " /workspaces/{ref}/terminals/{tid}/input", http.MethodPost + " /runs/{ref}/terminals/{tid}/input":
		ok("The input is typed; already_applied when a numbered input sent again was typed once and is not typed again", oas.SchemaFor[terminalInputDTO]())
	case http.MethodGet + " /workspaces/{ref}/sftp":
		ok("Where to connect over SFTP", oas.SchemaFor[sftpStatusDTO]())
	case http.MethodPost + " /workspaces/{ref}/sftp":
		created("An SFTP credential for the folder (Cache-Control: no-store)", oas.SchemaFor[sftpCredentialDTO]())
		responses["423"] = oas.JSONResp("a legal hold covers the folder or person (legal_hold)")
		responses["503"] = oas.JSONResp("legal-hold check unavailable; nothing was opened in this folder (legal_hold_unavailable)")
	default:
		return nil, false
	}
	return responses, true
}

// sessionsMessagesSchema is messagesDTO with its items as a list of messageDTO rows:
// api.JSONArray writes its own JSON, so the derived schema says nothing of the rows.
func sessionsMessagesSchema() map[string]any {
	return sessionsWithProperties(oas.SchemaFor[messagesDTO](), oas.Obj(
		"items", oas.Obj("type", "array", "items", oas.SchemaFor[messageDTO]()),
	))
}

// sessionsSwitchResponseSchema is switchRunResponse with its mode enum and embedded run
// published through the canonical run schema (sessionsRunWithFactsSchema).
func sessionsSwitchResponseSchema() map[string]any {
	return sessionsWithProperties(oas.SchemaFor[switchRunResponse](), oas.Obj(
		"mode_applied", oas.Obj("type", "string", "enum", oas.Enum(switchModeLiveHot, switchModeInPlaceRelaunch, switchModeHandoffCreated)),
		"run", sessionsRunWithFactsSchema(),
	))
}
