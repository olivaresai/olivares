// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

func sessionsQuickCommandNameSchema() map[string]any {
	return oas.Obj("type", "string", "minLength", 1, "maxLength", maxRunNameRunes,
		"description", "The label of the command, trimmed; at most 200 characters, no control or invisible characters, and unlike every other name in the same library, letter case aside.")
}

func sessionsQuickCommandPromptSchema() map[string]any {
	return oas.Obj("type", "string", "minLength", 1,
		"description", "The text the command puts in a message, kept as it is given; at most 16384 bytes of UTF-8.")
}

func sessionsCreateQuickCommandSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"name", sessionsQuickCommandNameSchema(),
		"prompt", sessionsQuickCommandPromptSchema(),
	), "name", "prompt")
}

func sessionsUpdateQuickCommandSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"name", sessionsQuickCommandNameSchema(),
		"prompt", sessionsQuickCommandPromptSchema(),
		"version", oas.Obj("type", "integer", "format", "int64",
			"description", "The version the change is made on. When it is no longer the current one, the change is refused with 409; left out, the change is made on whatever is there."),
	))
}

// sessionsQuickCommandResponses publishes the answers of both libraries of saved commands.
func sessionsQuickCommandResponses(method, pattern string) (map[string]any, bool) {
	collection := pattern == "/quick-commands" || pattern == "/workspaces/{ref}/quick-commands"
	if !collection && !strings.HasSuffix(pattern, "/quick-commands/{id}") {
		return nil, false
	}
	responses := api.GenericModuleResponses()
	switch {
	case collection && method == http.MethodGet:
		responses["200"] = oas.JSONRespSchema("The saved commands, by name", sessionsItemsSchema(oas.SchemaFor[quickCommandListDTO](), oas.SchemaFor[quickCommandDTO]()))
	case collection && method == http.MethodPost:
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema("The command as it was saved", oas.SchemaFor[quickCommandDTO]())
		responses["409"] = oas.JSONResp("a command here already has the name, or 200 are saved here already")
	case !collection && method == http.MethodPatch:
		responses["200"] = oas.JSONRespSchema("The command as it is now", oas.SchemaFor[quickCommandDTO]())
		responses["409"] = oas.JSONResp("a command here already has the name, or the command was changed since the version given")
	case !collection && method == http.MethodDelete:
		delete(responses, "200")
		responses["204"] = oas.Obj("description", "the command is deleted")
	default:
		return nil, false
	}
	return responses, true
}
