// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// sessionsRunCheckpointsResponses is the answer of each route of the turn checkpoints
// (run_checkpoints.go). The bodies are closed: the handlers write these keys and nothing
// else.
func sessionsRunCheckpointsResponses(method, pattern string) (map[string]any, bool) {
	resp := api.GenericModuleResponses()
	switch method + " " + pattern {
	case http.MethodGet + " /runs/{ref}/checkpoints":
		resp["200"] = oas.JSONRespSchema("The session's turns, oldest first, each with the files it changed", sessionsRunCheckpointsSchema())
	case http.MethodPost + " /runs/{ref}/checkpoints/{seq}/rewind":
		resp["200"] = oas.JSONRespSchema("The files that were put back or removed", sessionsRunRewindSchema())
		resp["409"] = oas.JSONResp("The session is working on a turn (interrupt it or wait for it to end), a checkpoint of the session is still being taken (checkpoint_delayed), or the turn has no checkpoint (checkpoint_failed)")
		resp["422"] = oas.JSONResp("Too many files differ to rewind here")
		resp["423"] = oas.JSONResp("a legal hold covers the folder or session (legal_hold)")
		resp["503"] = oas.JSONResp("legal-hold check unavailable; nothing was changed (legal_hold_unavailable)")
	default:
		return nil, false
	}
	return resp, true
}

func sessionsCheckpointFileSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"path", oas.Obj("type", "string", "description", "The file's path, relative to the session's folder."),
		"status", oas.Obj("type", "string", "enum", oas.Enum("added", "modified", "deleted"), "description", "What the turn did to the file."),
		"added", oas.Obj("type", "integer", "minimum", 0, "description", "Lines added between the two trees; absent for a binary file."),
		"removed", oas.Obj("type", "integer", "minimum", 0, "description", "Lines removed between the two trees; absent for a binary file."),
		"blob", oas.Obj("type", "string", "description", "The file's git blob id in the later tree; absent for a deleted file."),
	), "path", "status")
}

func sessionsRunCheckpointsSchema() map[string]any {
	turn := sessionsClosureClosedObject(oas.Obj(
		"seq", oas.Obj("type", "integer", "minimum", 1, "description", "The turn's number in this session, from 1."),
		"prompt", oas.Obj("type", "string", "description", "The message that started the turn."),
		"input_id", oas.Obj("type", "string", "description", "The accepted input that started the turn; that message in the session's output carries the same input_id. Absent for a turn kept before inputs were named."),
		"clipped", oas.Obj("type", "boolean", "description", "True when prompt is only the start of a longer message."),
		"at", oas.Obj("type", "string", "format", "date-time", "description", "When the turn started."),
		"open", oas.Obj("type", "boolean", "description", "True for the newest turn until the next one starts: its files are the folder's changes so far."),
		"files", oas.Obj("type", "array", "items", sessionsCheckpointFileSchema(), "description", "The files the turn changed."),
		"truncated", oas.Obj("type", "boolean", "description", "True when the turn changed more files than are listed."),
		"files_unreadable", oas.Obj("type", "boolean", "description", "True when the files of this turn could not be read, or are not taken yet (a delayed or failed checkpoint, or the turn after it delayed): files is then empty, which does not mean the turn changed nothing. Absent otherwise."),
		"checkpoint", oas.Obj("type", "string", "enum", oas.Enum("complete", "delayed", "failed"), "description", "complete: the folder as the message found it is kept. delayed: its snapshot goes on after the message, and a rewind to it is refused until it is complete. failed: none was kept (checkpoint_reason says why); its changes are counted in the turn before it."),
		"checkpoint_reason", oas.Obj("type", "string", "description", "Why a failed turn has no checkpoint. Absent otherwise."),
	), "seq", "prompt", "clipped", "at", "open", "files", "truncated", "checkpoint")
	return sessionsClosureClosedObject(oas.Obj(
		"available", oas.Obj("type", "boolean", "description", "False when this session's folder cannot be checkpointed; reason says why."),
		"reason", oas.Obj("type", "string", "description", "Why the folder cannot be checkpointed. Absent when it can."),
		"turns", oas.Obj("type", "array", "items", turn, "description", "The session's turns, oldest first."),
		"files", oas.Obj("type", "array", "items", sessionsCheckpointFileSchema(), "description", "What the session's folder differs by now from the start of the first turn: the whole session's changes. Empty when there are no turns or the folder cannot be checkpointed."),
		"truncated", oas.Obj("type", "boolean", "description", "True when the session changed more files than are listed."),
	), "available", "turns", "files", "truncated")
}

func sessionsRunRewindSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"seq", oas.Obj("type", "integer", "description", "The turn the folder was rewound to."),
		"to", oas.Obj("type", "string", "enum", oas.Enum("start", "end"), "description", "Whether the folder was put back as before the turn or as when it ended."),
		"files", oas.Obj("type", "array", "description", "Every file that was put back or removed.", "items", sessionsClosureClosedObject(oas.Obj(
			"path", oas.Obj("type", "string", "description", "The file's path, relative to the session's folder."),
			"action", oas.Obj("type", "string", "enum", oas.Enum("restored", "removed"), "description", "restored: the file is back as it was. removed: it did not exist then."),
		), "path", "action")),
	), "seq", "to", "files")
}

// sessionsRunCheckpointsBody is the request body of a checkpoint route that has one.
func sessionsRunCheckpointsBody(method, pattern string) (sessionsClosureRequestBodyDeclaration, bool) {
	switch method + " " + pattern {
	case http.MethodPost + " /runs/{ref}/checkpoints/{seq}/rewind":
		return sessionsClosureBodyDeclaration(true, sessionsClosureClosedObject(oas.Obj(
			"to", oas.Obj("type", "string", "enum", oas.Enum("start", "end"),
				"description", "start puts the folder back as it was before the turn; end as it was when the turn ended, which undoes a rewind made after it."),
		), "to")), true
	}
	return sessionsClosureRequestBodyDeclaration{}, false
}
