// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// The gitpublish module's request bodies (CONTRACT-J10-S3 §3.10). Every body
// decodes strictly: a field outside these schemas, such as a secret
// reference, an endpoint, an installation id or a path, is refused.

type gitpublishRequestBodyKind uint8

const (
	gitpublishBodyless gitpublishRequestBodyKind = iota + 1
	gitpublishBodyful
)

type gitpublishRequestBodyDeclaration struct {
	kind   gitpublishRequestBodyKind
	schema map[string]any
}

func gitpublishRequestBody(method, pattern string) (map[string]any, bool) {
	decl, ok := gitpublishRequestBodyDeclarationFor(method, pattern)
	if !ok || decl.kind != gitpublishBodyful {
		return nil, false
	}
	return oas.Obj(
		"required", true,
		"description", "The handler decodes one strict JSON document, bounded at 1 MiB; an unknown field is field_not_accepted.",
		"content", oas.Obj("application/json", oas.Obj("schema", decl.schema)),
	), true
}

func gitpublishRequestBodyDeclarationFor(method, pattern string) (gitpublishRequestBodyDeclaration, bool) {
	body := func(s map[string]any) (gitpublishRequestBodyDeclaration, bool) {
		return gitpublishRequestBodyDeclaration{kind: gitpublishBodyful, schema: s}, true
	}
	switch method + " " + pattern {
	case http.MethodPost + " /targets":
		return body(gitpublishTargetSchema(true))
	case http.MethodPut + " /targets/{id}":
		return body(gitpublishTargetSchema(false))
	case http.MethodPost + " /targets/{id}/pushes":
		return body(gitpublishPushSchema())
	case http.MethodPost + " /targets/{id}/ships":
		return body(gitpublishShipSchema())
	case http.MethodPost + " /targets/{id}/pull-requests":
		return body(gitpublishPullRequestSchema())
	case http.MethodPost + " /targets/{id}/merges":
		return body(gitpublishMergeSchema())
	case http.MethodPost + " /targets/{id}/issue-comments":
		return body(gitpublishIssueCommentSchema())
	case http.MethodPost + " /intents/{id}/abandon":
		return body(oas.Obj("type", "object", "additionalProperties", false, "properties", oas.Obj("reason", oas.Obj("type", "string", "maxLength", 1024))))
	case http.MethodDelete + " /targets/{id}", http.MethodPost + " /intents/{id}/reconcile":
		return gitpublishRequestBodyDeclaration{kind: gitpublishBodyless}, true
	}
	return gitpublishRequestBodyDeclaration{}, false
}

const (
	gitpublishSHA    = "^[0-9a-f]{40}([0-9a-f]{24})?$"
	gitpublishOp     = "^[A-Za-z0-9._:-]{1,128}$"
	gitpublishBranch = "^[A-Za-z0-9._/-]+$"
)

func gitpublishString(pattern, description string) map[string]any {
	return oas.Obj("type", "string", "pattern", pattern, "description", description)
}

func gitpublishTargetSchema(create bool) map[string]any {
	props := oas.Obj(
		"credential_binding_id", oas.Obj("type", "string", "description", "An approved credential binding in the caller's permitted scope; never a secret reference."),
		"repository_binding_id", oas.Obj("type", "string", "description", "An approved server repository binding; never a path."),
		"push_prefix", gitpublishString(gitpublishBranch, "Branch prefix ending in '/'; pushes and pull-request heads must be under it."),
		"merge_bases", oas.Obj("type", "array", "maxItems", 16, "items", gitpublishString(gitpublishBranch, "An allowed target branch.")),
	)
	var required []any
	if create {
		props["workspace_id"] = oas.Obj("type", "string", "description", "The workspace the target belongs to.")
		required = oas.Enum("workspace_id", "credential_binding_id", "repository_binding_id", "push_prefix")
	} else {
		props["expected_version"] = oas.Obj("type", "integer", "description", "Optimistic concurrency: the version read.")
		required = oas.Enum("expected_version", "push_prefix")
	}
	return oas.Obj("type", "object", "additionalProperties", false, "properties", props, "required", required)
}

func gitpublishPushSchema() map[string]any {
	return oas.Obj("type", "object", "additionalProperties", false,
		"properties", oas.Obj(
			"operation_id", gitpublishString(gitpublishOp, "Client idempotency key."),
			"ref", gitpublishString("^refs/heads/[A-Za-z0-9._/-]+$", "A branch under push_prefix. A merge base, the host's default branch and any branch the host reports as protected are refused; tags are refused."),
			"expected_old", oas.Obj("type", "string", "description", "The lease: the ref's expected current value; empty requires the ref to be absent."),
			"commit", gitpublishString(gitpublishSHA, "The exact commit."),
			"tree", gitpublishString(gitpublishSHA, "The commit's tree, checked in the server repository."),
			"acknowledge_intent", oas.Obj("type", "string", "description", "Names an abandoned intent of the same scope this request knowingly proceeds past; requires target admin at AAL3."),
			"session_run", oas.Obj("type", "string", "format", "uuid", "description", "A session run in the target's workspace whose folder holds the commit; the engine fetches the commit from it into the server repository first. Never a path."),
		),
		"required", oas.Enum("operation_id", "ref", "commit", "tree"),
	)
}

func gitpublishPullRequestSchema() map[string]any {
	return oas.Obj("type", "object", "additionalProperties", false,
		"properties", oas.Obj(
			"operation_id", gitpublishString(gitpublishOp, "Client idempotency key."),
			"head_ref", gitpublishString(gitpublishBranch, "Source branch under push_prefix; the host binds branches, not SHAs."),
			"base", gitpublishString(gitpublishBranch, "An allowed merge base."),
			"commit", gitpublishString(gitpublishSHA, "The requested head commit, recorded beside the observed one."),
			"title", oas.Obj("type", "string", "maxLength", 256),
			"body", oas.Obj("type", "string", "maxLength", 65536),
			"draft", oas.Obj("type", "boolean"),
			"acknowledge_intent", oas.Obj("type", "string"),
		),
		"required", oas.Enum("operation_id", "head_ref", "base", "commit", "title"),
	)
}

func gitpublishShipSchema() map[string]any {
	return oas.Obj("type", "object", "additionalProperties", false,
		"properties", oas.Obj(
			"operation_id", gitpublishString(gitpublishOp, "Client idempotency key of the whole ship, at most 100 characters; its push and pull request replay under it."),
			"session_run", oas.Obj("type", "string", "format", "uuid", "description", "The session run in the target's workspace whose folder is shipped. Never a path."),
			"message", oas.Obj("type", "string", "maxLength", 8192, "description", "The commit message, as the caller's profile commits it; needed only when the folder has changes."),
			"title", oas.Obj("type", "string", "maxLength", 256, "description", "The pull request's title: one line."),
			"body", oas.Obj("type", "string", "maxLength", 65536),
			"base", gitpublishString(gitpublishBranch, "An allowed merge base; the target's first when absent."),
			"draft", oas.Obj("type", "boolean"),
		),
		"required", oas.Enum("operation_id", "session_run", "title"),
	)
}

func gitpublishMergeSchema() map[string]any {
	return oas.Obj("type", "object", "additionalProperties", false,
		"properties", oas.Obj(
			"operation_id", gitpublishString(gitpublishOp, "Client idempotency key."),
			"number", oas.Obj("type", "integer", "minimum", 1),
			"expected_head", gitpublishString(gitpublishSHA, "The reviewed source head; the host refuses the merge if the head differs."),
			"method", oas.Obj("type", "string", "enum", []any{"merge", "squash", "rebase"}, "description", "rebase is refused as unsupported_requirement on a GitLab target."),
			"expected_result_tree", oas.Obj("type", "string", "description", "Unsupported: refused with unsupported_requirement."),
			"expected_base", oas.Obj("type", "string", "description", "Unsupported: refused with unsupported_requirement."),
			"acknowledge_intent", oas.Obj("type", "string"),
		),
		"required", oas.Enum("operation_id", "number", "expected_head", "method"),
	)
}

func gitpublishIssueCommentSchema() map[string]any {
	return oas.Obj("type", "object", "additionalProperties", false,
		"properties", oas.Obj(
			"operation_id", gitpublishString(gitpublishOp, "Client idempotency key."),
			"number", oas.Obj("type", "integer", "minimum", 1, "description", "The issue number on the approved repository."),
			"state", oas.Obj("type", "string", "enum", []any{"completed", "failed", "stopped"}, "description", "The run result to publish."),
			"pull_request_url", oas.Obj("type", "string", "format", "uri", "maxLength", 2048, "description", "An optional HTTPS pull-request URL on the approved repository."),
			"cost_micro_usd", oas.Obj("type", "integer", "minimum", 0, "maximum", maxCommentCostMicroUSD, "description", "Optional run cost in micro-USD, as the caller reports it; absent means unknown."),
			"acknowledge_intent", oas.Obj("type", "string"),
		),
		"required", oas.Enum("operation_id", "number", "state"),
	)
}

// OperationDocumentation publishes the request body each mutation's handler decodes.
// A route this module has not classified stays unclassified.
func (*Module) OperationDocumentation(method, pattern string) (api.ModuleOperationDocumentation, bool) {
	if method == http.MethodGet && (pattern == "/intents" || pattern == "/intents/{id}") {
		return gitpublishIntentReads(pattern), true
	}
	if method == http.MethodGet && pattern == "/targets/{id}/pull-requests" {
		return gitpublishHostPullRequestsRead(), true
	}
	if method == http.MethodGet && pattern == "/bindings" {
		return gitpublishBindingsRead(), true
	}
	var doc api.ModuleOperationDocumentation
	responses, described := gitpublishResponses(method, pattern)
	if described {
		doc.Responses = responses
	}
	decl, ok := gitpublishRequestBodyDeclarationFor(method, pattern)
	if !ok {
		return doc, described
	}
	switch decl.kind {
	case gitpublishBodyful:
		doc.BodyKind = api.ModuleOperationJSONBody
		doc.RequestBody, _ = gitpublishRequestBody(method, pattern)
	case gitpublishBodyless:
		doc.BodyKind = api.ModuleOperationBodyless
	}
	return doc, true
}

// gitpublishResponses is the responses object of the target, observation, publication,
// reconcile, abandon and ship routes: each body derived from the Go type its handler writes
// (oas.SchemaFor), with the statuses the handler answers. A new target answers 201 and a
// removed one 204 with no body, never the generic 200. A publication, a reconcile and an
// abandon answer through WriteReceipt: 200 with the intent, 202 with a ship held for approval
// or an intent whose outcome on the host is not confirmed. A ship answers 200 when shipped
// and 202 otherwise.
func gitpublishResponses(method, pattern string) (map[string]any, bool) {
	target := oas.SchemaFor[targetDTO]()
	responses := api.GenericModuleResponses()
	switch {
	case method == http.MethodGet && pattern == "/targets":
		responses["200"] = oas.JSONRespSchema("The publication targets the caller can read", gitpublishPage[targetDTO](target))
	case method == http.MethodPost && pattern == "/targets":
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema("The publication target made", target)
	case (method == http.MethodGet || method == http.MethodPut) && pattern == "/targets/{id}":
		responses["200"] = oas.JSONRespSchema("The publication target", target)
	case method == http.MethodDelete && pattern == "/targets/{id}":
		delete(responses, "200")
		responses["204"] = oas.Obj("description", "The target was removed; no body.")
	case method == http.MethodGet && pattern == "/intents/{id}/observations":
		responses["200"] = oas.JSONRespSchema("Each host read, dispatcher outcome and refusal of the intent", gitpublishPage[observationDTO](oas.SchemaFor[observationDTO]()))
	case method == http.MethodPost && pattern == "/targets/{id}/ships":
		ship := oas.SchemaFor[shipDTO]()
		responses["200"] = oas.JSONRespSchema("Shipped: committed, pushed and the pull request opened", ship)
		responses["202"] = oas.JSONRespSchema("Held for a person's approval, or a step not settled yet", ship)
	case method == http.MethodPost && (gitpublishPublishes(method, pattern) || pattern == "/intents/{id}/reconcile" || pattern == "/intents/{id}/abandon"):
		responses["200"] = oas.JSONRespSchema("The intent, settled", gitpublishIntentSchema())
		responses["202"] = oas.JSONRespSchema("Held by the tenant's approval policy (a ship whose state is awaiting_approval, with its approval_id), as a ship is, so nothing reached the host; or, for a dispatched publication, an intent whose outcome on the host is not confirmed.",
			oas.Obj("anyOf", []any{oas.SchemaFor[shipDTO](), gitpublishIntentSchema()}))
		responses["409"] = oas.JSONRespSchema("The host rejected the publication: the intent, with its state rejected and its reason. Or another conflict (operation_conflict, target_changed, unresolved_intent, head_mismatch, stale_lease, not_mergeable, intent_settled, version_conflict): the error envelope, with intent_id naming the intent in the way, when there is one.",
			oas.Obj("anyOf", []any{gitpublishIntentSchema(), oas.Obj("$ref", "#/components/schemas/Error")}))
	default:
		return nil, false
	}
	return responses, true
}

// gitpublishPage is a list of Row as this module writes it, {"items": [...]}, each row following
// row. The page is derived from rows of Row, so the overlay keeps the required list Row always
// writes: a listed row requires what the same type requires read alone.
func gitpublishPage[Row any](row map[string]any) map[string]any {
	return oas.Overlay(oas.SchemaFor[publicationRows[Row]](), oas.Obj("properties", oas.Obj("items", oas.Obj("type", "array", "items", row))))
}

// gitpublishIntentReads publishes what the intent reads answer: a target's intents, and one.
func gitpublishIntentReads(pattern string) api.ModuleOperationDocumentation {
	intent := gitpublishIntentSchema()
	doc := api.ModuleOperationDocumentation{BodyKind: api.ModuleOperationBodyless}
	if pattern == "/intents/{id}" {
		// 429: the rate limiter answers it on every route; a custom success set must keep it.
		doc.SuccessResponses = map[string]any{"200": oas.JSONRespSchema("The intent.", intent), "429": oas.JSONResp("rate limited")}
		return doc
	}
	doc.Parameters = []map[string]any{{"name": "target_id", "in": "query", "required": true, "description": "The publication target whose intents are listed.", "schema": map[string]any{"type": "string"}}}
	doc.SuccessResponses = map[string]any{"200": oas.JSONRespSchema("The target's intents.", gitpublishPage[intentDTO](intent)),
		"429": oas.JSONResp("rate limited")}
	return doc
}

// gitpublishIntentSchema is an intent as intentDTO writes it, with what each field means.
func gitpublishIntentSchema() map[string]any {
	str := func(d string) map[string]any { return oas.Obj("type", "string", "description", d) }
	obj := func(d string) map[string]any { return oas.Obj("type", "object", "description", d) }
	return oas.Overlay(oas.SchemaFor[intentDTO](), oas.Obj("properties", oas.Obj(
		"id", str("The intent."),
		"target_id", str("The publication target."),
		"target_version", oas.Obj("type", "integer", "description", "The target's version the intent was admitted under."),
		"effect", str("push, pull_request, merge or issue_comment."),
		"operation_id", str("The client's idempotency key."),
		"attempt", oas.Obj("type", "integer", "description", "The dispatch attempt."),
		"state", str("Where the intent is: dispatching, applied, adopted, rejected, not_dispatched, uncertain or abandoned."),
		"answer", str("The host's answer, when there is one."),
		"reason", str("Why the intent is where it is."),
		"receipt", str("What the engine recorded of the host's answer."),
		"requested", obj("What was asked: ref, expected_old, commit, tree, head_ref, base, number, method, title or state, by effect."),
		"observed", obj("What the host was seen to hold: sha, head_sha, number, merged, merge_commit_sha, comment_url; url names a pull request's page."),
		"content_match", oas.Obj("type", "boolean", "description", "Whether the host's content matched the request."),
		"acknowledged", obj("Whether the host acknowledged the request, its status and request id."),
		"authorized_by", str("Who authorized the publication."),
		"dispatch_deadline", str("When an undecided dispatch is settled, RFC 3339."),
		"release_failure", str("Why the target's lease could not be released."),
		"proposal", oas.Obj("type", "object", "description", "The approved session request the intent carries out.", "properties", oas.Obj(
			"session_run", str("The session run that proposed it."),
			"approval_id", str("The approval it spent."))),
		"session_run", str("The session the publication came from, on every intent that has one."),
	)))
}

// gitpublishHostPullRequestsRead publishes what the list of a target's open pull
// requests answers, and the refusals that name a host failure instead of a list.
// gitpublishBindingsRead documents GET /bindings: the approved bindings of one
// workspace, for the administrator who makes its targets.
func gitpublishBindingsRead() api.ModuleOperationDocumentation {
	binding := oas.Overlay(oas.SchemaFor[bindingDTO](), oas.Obj("properties", oas.Obj(
		"repositories", oas.Obj("type", "array", "items", oas.SchemaFor[repositoryBindingDTO]()),
	)))
	responses := api.GenericModuleResponses()
	responses["200"] = oas.JSONRespSchema("The credential bindings approved for the workspace, by name, each with the repository bindings a target may pair with it",
		gitpublishPage[bindingDTO](binding))
	responses["400"] = oas.JSONResp("invalid_request: workspace_id is missing")
	responses["503"] = oas.JSONResp("unavailable: no Git-host custody on this server, or the roster could not be read")
	return api.ModuleOperationDocumentation{
		BodyKind:  api.ModuleOperationBodyless,
		Responses: responses,
		Parameters: []map[string]any{oas.Obj("name", "workspace_id", "in", "query", "required", true,
			"description", "The workspace the target is for; a binding narrowed to other workspaces is not listed.",
			"schema", oas.Obj("type", "string"))},
	}
}

func gitpublishHostPullRequestsRead() api.ModuleOperationDocumentation {
	str := func(d string) map[string]any { return oas.Obj("type", "string", "description", d) }
	pull := oas.Obj("type", "object", "required", oas.Enum("number", "title", "state", "head_ref", "base_ref"), "properties", oas.Obj(
		"number", oas.Obj("type", "integer", "description", "The pull request's number (a merge request's iid on GitLab)."),
		"title", str("Its title, at most 512 bytes."),
		"state", oas.Obj("type", "string", "enum", []any{"open", "draft"}, "description", "open, or draft when the host marks it a draft."),
		"url", oas.Obj("type", "string", "format", "uri", "description", "Its page on the host, built from the approved binding."),
		"head_ref", str("The branch it merges from, at most 255 bytes."),
		"base_ref", str("The branch it merges into, at most 255 bytes."),
		"updated_at", oas.Obj("type", "string", "format", "date-time", "description", "When the host last updated it, when the host says."),
	))
	return api.ModuleOperationDocumentation{
		BodyKind: api.ModuleOperationBodyless,
		SuccessResponses: map[string]any{
			"200": oas.JSONRespSchema("The target repository's open pull requests, newest update first.",
				oas.Obj("type", "object", "required", oas.Enum("items", "has_more"), "properties", oas.Obj(
					"items", oas.Obj("type", "array", "items", pull),
					"has_more", oas.Obj("type", "boolean", "description", "The host has more open pull requests than were read."),
				))),
			"422": oas.JSONResp("unsupported_requirement (the target's host opens no pull requests), binding_not_approved or repository_outside_binding"),
			// 429: the rate limiter answers it on every route; a custom success set must keep it.
			"429": oas.JSONResp("rate limited"),
			"502": oas.JSONResp("host_credential_refused or host_unavailable: the host refused the target's credential, or could not be read"),
			"503": oas.JSONResp("host_rate_limited, or required evidence or store unavailable"),
		},
	}
}

// gitpublishPublishes reports the routes that send commits or content to a host: each
// one asks the tenant's approval policy and may answer 202 while it is held.
func gitpublishPublishes(method, pattern string) bool {
	switch method + " " + pattern {
	case http.MethodPost + " /targets/{id}/pushes", http.MethodPost + " /targets/{id}/ships",
		http.MethodPost + " /targets/{id}/pull-requests", http.MethodPost + " /targets/{id}/merges",
		http.MethodPost + " /targets/{id}/issue-comments":
		return true
	}
	return false
}
