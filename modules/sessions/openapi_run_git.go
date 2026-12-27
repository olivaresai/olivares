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

func sessionsGitDocumentation(method, pattern string) (api.ModuleOperationDocumentation, bool) {
	const base = "/runs/{ref}/git"
	doc := api.ModuleOperationDocumentation{}
	status := method == http.MethodGet && pattern == base
	action := strings.TrimPrefix(pattern, base+"/")
	if !status && (method != http.MethodPost || (action != "stage" && action != "unstage" && action != "commit" && action != "branch" && action != "init" && action != "merge" && action != "resolve" && action != "continue" && action != "abort" && action != "resolve-with-agent")) {
		return doc, false
	}
	responses := api.GenericModuleResponses()
	responses["409"] = oas.JSONResp("Git refused the operation, the workspace changed, or the work lease is stale")
	responses["422"] = oas.JSONResp("unsupported isolation or Git output limit exceeded")
	responses["423"] = oas.JSONResp("a legal hold covers the folder or the host lacks confinement required for a held folder (legal_hold)")
	responses["502"] = oas.JSONResp("session OS boundary could not be established; no unconfined fallback")
	responses["503"] = oas.JSONResp("session confinement, Git, legal-hold check (legal_hold_unavailable), policy or store is unavailable")
	hunkID := oas.Obj("type", "string", "pattern", "^[0-9a-f]{64}$", "description", "Names one hunk of the file as the status read listed it; it names nothing once the file or the index changes.")
	if status {
		hunk := oas.Obj("type", "object", "required", []string{"id", "header", "lines"}, "properties", oas.Obj(
			"id", hunkID,
			"header", oas.Obj("type", "string", "description", "The hunk's @@ line, as Git wrote it."),
			"lines", oas.Obj("type", "array", "items", oas.Obj("type", "string"), "description", "The hunk's lines, each starting with a space, + or -, as Git wrote them.")))
		hunkList := oas.Obj("type", "array", "maxItems", 200, "items", hunk)
		sideText := oas.Obj("type", oas.Enum("string", "null"))
		file := oas.Obj("type", "object", "required", []string{"path", "index", "worktree"}, "properties", oas.Obj("path", oas.Obj("type", "string"), "index", oas.Obj("type", "string"), "worktree", oas.Obj("type", "string"),
			"added", oas.Obj("type", "integer", "minimum", 0, "description", "Lines the work-tree file gained against HEAD; all its lines when it has no committed side. Absent for a binary file."),
			"removed", oas.Obj("type", "integer", "minimum", 0, "description", "Lines the work-tree file lost against HEAD; 0 when it has no committed side. Absent for a binary file."),
			"size", oas.Obj("type", "integer", "format", "int64", "minimum", 0, "description", "The work-tree file's size in bytes; absent for a deleted file."),
			"modified_at", oas.Obj("type", "string", "format", "date-time", "description", "When the work-tree file was last written; absent for a deleted file.")))
		schema := oas.Obj("type", "object", "required", []string{"branch", "branches", "files", "truncated", "writable"}, "properties", oas.Obj(
			"repository", oas.Obj("type", "boolean", "description", "False when the session folder is not a Git repository; the status read still succeeds."),
			"branch", oas.Obj("type", "string", "description", "Current local branch; empty for detached HEAD."),
			"branches", oas.Obj("type", "array", "maxItems", 200, "items", oas.Obj("type", "string")),
			"files", oas.Obj("type", "array", "maxItems", 200, "items", file),
			"truncated", oas.Obj("type", "boolean"), "writable", oas.Obj("type", "boolean"),
			"head", oas.Obj("type", "object", "required", []string{"commit", "tree"}, "description", "The commit and tree HEAD holds, which a publication of this folder names; absent while the branch has no commit.",
				"properties", oas.Obj("commit", oas.Obj("type", "string"), "tree", oas.Obj("type", "string"))),
			"hunks", oas.Obj("type", "object", "required", []string{"path", "staged", "unstaged", "truncated"}, "description", "With path: the file's staged hunks (HEAD to index) and unstaged hunks (index to work tree). A new, deleted, binary or untracked file has none; it is staged whole.",
				"properties", oas.Obj("path", oas.Obj("type", "string"), "staged", hunkList, "unstaged", hunkList,
					"truncated", oas.Obj("type", "boolean", "description", "True when a side held more than 200 hunks; the first 200 are listed."))),
			"ship", oas.Obj("type", "object", "required", []string{"commit", "left_out", "truncated"}, "description", "With ship=1: what a ship of this session would commit now (this session's changes, and only them) and the folder's other changes it would leave in the work tree, uncommitted, with why.",
				"properties", oas.Obj(
					"commit", oas.Obj("type", "array", "items", oas.Obj("type", "string"), "description", "The paths a ship commits: changes this session's turns made, and nothing else."),
					"left_out", oas.Obj("type", "array", "items", oas.Obj("type", "object", "required", []string{"path", "reason"}, "properties", oas.Obj(
						"path", oas.Obj("type", "string"),
						"reason", oas.Obj("type", "string", "enum", oas.Enum("outside_session", "other_session", "other_person", "unknown"), "description", "outside_session: changed while none of this session's turns ran, staged outside the session, or written by the shipper outside the session; other_session: changed while another session worked in an overlapping folder or written by another person through the product; other_person: another person was working in the folder (terminal, SFTP, or Git action) during the turn; unknown: no complete record of the turn or remote-control session start."),
						"session_run", oas.Obj("type", "string", "description", "The other session, only when it is the reader's own."),
						"session_name", oas.Obj("type", "string", "description", "That session's name, only when it is the reader's own.")))),
					"truncated", oas.Obj("type", "boolean", "description", "True when the folder holds more changes than the 200 its status lists."),
					"push", oas.Obj("type", "object", "required", []string{"ahead", "other_commits"}, "description", "Commits already on the branch ahead of its upstream or base that will be pushed with this ship.",
						"properties", oas.Obj(
							"ahead", oas.Obj("type", "integer", "minimum", 0, "description", "Total commits already on the branch ahead of its upstream or base."),
							"other_commits", oas.Obj("type", "integer", "minimum", 0, "description", "How many of those commits were not made by this session's ships."),
							"truncated", oas.Obj("type", "boolean", "description", "True when more than 20 commits are ahead."),
							"commits", oas.Obj("type", "array", "items", oas.Obj("type", "object", "required", []string{"sha", "subject", "by_this_session"}, "properties", oas.Obj(
								"sha", oas.Obj("type", "string"),
								"subject", oas.Obj("type", "string"),
								"by_this_session", oas.Obj("type", "boolean"),
								"yours", oas.Obj("type", "boolean", "description", "True when the commit was authored by the reader."),
								"author", oas.Obj("type", "string", "description", "Author name, included only when yours is true; another person is never named."))))))),
			),
			"operation", oas.Obj("type", "object", "required", []string{"kind"}, "description", "The merge, rebase or cherry-pick paused in the folder, read from Git's state files; absent when none is.",
				"properties", oas.Obj("kind", oas.Obj("type", "string", "enum", oas.Enum("merge", "rebase", "cherry-pick")))),
			"conflict", oas.Obj("type", "object", "required", []string{"path", "text", "base", "ours", "theirs", "working"}, "description", "With path, for a file in conflict (no hunks then): the text each side holds, null where that side has no such file.",
				"properties", oas.Obj("path", oas.Obj("type", "string"),
					"text", oas.Obj("type", "boolean", "description", "False when a side is binary, larger than 256 KiB or not a regular file; no text is given and the file is resolved by choosing a side."),
					"base", sideText, "ours", sideText, "theirs", sideText, "working", sideText))))
		responses["200"] = oas.JSONRespSchema("Confined local Git status and folder write policy", schema)
		doc.TrailingParameters = []map[string]any{oas.Param("path", "query", "A file of the folder whose hunks the answer also lists. Reading them changes nothing.", false, oas.Obj("type", "string", "minLength", 1, "maxLength", 4096)),
			oas.Param("ship", "query", "1: the answer also says what a ship would commit (this session's changes), what it would leave out and why, and what commits already on the branch would be pushed. Reading it changes nothing in the folder.", false, oas.Obj("type", "string", "enum", oas.Enum("1"))),
			oas.Param("base", "query", "Optional merge base branch name for ship=1 push preview when the current branch has no upstream.", false, oas.Obj("type", "string", "minLength", 1, "maxLength", 512))}
	} else {
		responses["200"] = oas.JSONRespSchema("Local Git operation completed", oas.Obj("type", "object", "required", []string{"ok"}, "properties", oas.Obj("ok", oas.Obj("type", "boolean"))))
		props := oas.Obj("paths", oas.Obj("type", "array", "minItems", 1, "maxItems", 200, "items", oas.Obj("type", "string", "maxLength", 4096)), "message", oas.Obj("type", "string", "maxLength", 8192, "description", "Nonblank commit message, at most 8192 UTF-8 bytes. Both Git identities come from the authenticated user profile."), "name", oas.Obj("type", "string", "maxLength", 512), "create", oas.Obj("type", "boolean"), "work_lease_fence", oas.Obj("type", "integer", "format", "int64", "minimum", 1))
		var required any = []string{"paths"}
		var oneOf []any
		if action == "stage" || action == "unstage" {
			props["hunk"] = oas.Obj("type", "object", "additionalProperties", false, "required", []string{"path", "id"}, "description", "One hunk the status read listed (GET with path), in place of paths. Git's own diff of that file is applied to the index; the work tree is not changed.",
				"properties", oas.Obj("path", oas.Obj("type", "string", "minLength", 1, "maxLength", 4096), "id", hunkID))
			required, oneOf = nil, []any{oas.Obj("required", []string{"paths"}), oas.Obj("required", []string{"hunk"})}
		}
		if action == "commit" {
			required = []string{"message"}
		}
		if action == "branch" {
			required = []string{"name"}
		}
		schema := oas.Obj("type", "object", "additionalProperties", false, "properties", props)
		if required != nil {
			schema["required"] = required
		}
		if oneOf != nil {
			schema["oneOf"] = oneOf
		}
		if action == "resolve" {
			schema = oas.Obj("type", "object", "additionalProperties", false, "required", []string{"path"},
				"oneOf", []any{oas.Obj("required", []string{"side"}), oas.Obj("required", []string{"content"})},
				"description", "Resolve one file in conflict: take one side whole (a side without the file deletes it), or write the resolved text. The work tree and the index change together.",
				"properties", oas.Obj("path", oas.Obj("type", "string", "minLength", 1, "maxLength", 4096),
					"side", oas.Obj("type", "string", "enum", oas.Enum("ours", "theirs")),
					"content", oas.Obj("type", "string", "maxLength", 1048576, "description", "The resolved text, UTF-8 without NUL."),
					"work_lease_fence", props["work_lease_fence"]))
		}
		if action == "resolve-with-agent" {
			// The engine writes the turn from Git's state; the caller sends no text.
			schema = oas.Obj("type", "object", "additionalProperties", false, "properties", oas.Obj("work_lease_fence", props["work_lease_fence"]))
			delete(responses, "200")
			responses["202"] = oas.JSONRespSchema("The session's tool received the turn", oas.Obj("type", "object", "required", []string{"ok"}, "properties", oas.Obj("ok", oas.Obj("type", "boolean"))))
		}
		if action == "continue" || action == "abort" {
			// Continue commits as the person; abort puts the branch back. Neither takes a field but the fence.
			schema = oas.Obj("type", "object", "additionalProperties", false, "properties", oas.Obj("work_lease_fence", props["work_lease_fence"]))
		}
		if action == "init" {
			// Init takes no field but the optional fence: the folder becomes a repository on branch main.
			schema = oas.Obj("type", "object", "additionalProperties", false, "properties", oas.Obj("work_lease_fence", props["work_lease_fence"]))
		}
		if action == "merge" {
			schema = oas.Obj("type", "object", "additionalProperties", false, "properties", oas.Obj(), "description", "Fast-forward the workspace branch to the stopped session's owned worktree branch. Both folders must be clean and the target must be on a branch. A diverged target is refused; no worktree is removed.")
		}
		doc.BodyKind = api.ModuleOperationJSONBody
		doc.RequestBody = oas.Obj("required", true, "content", oas.Obj("application/json", oas.Obj("schema", schema)))
	}
	doc.Responses = responses
	return doc, true
}
