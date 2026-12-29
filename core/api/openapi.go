// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
)

// The OpenAPI document is the published REST contract (DoD: "OpenAPI/proto
// publicados"). It is built programmatically (so it is always valid JSON) once
// per Server, lazily on the first GET /openapi.json using the deprecation table
// New indexed (per-Server, not a package-level once, so a test-swapped
// deprecation table is honored by the served endpoint too). This file describes the
// engine's own paths. The module operations published as stable
// (stable_module_operations.go) are reflected from the routes the modules register
// and added to this document by StableOpenAPIDocument; the rest of the module
// routes are in the beta document.

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	writeJSON(w, http.StatusOK, s.runningStableDocument())
}

// OpenAPIDocument returns the whole OpenAPI 3.1 document as a Go value: every operation the
// binary registers. GET /openapi.json serves PublishedOpenAPI of it. It is exported so the build can
// emit a committed spec snapshot for the web client's typed codegen WITHOUT a
// running server (`olivares openapi` → web/openapi/openapi.json), keeping the
// generated TypeScript reproducible and CI-checkable against this Go source.
func OpenAPIDocument() map[string]any { return buildOpenAPI() }

func buildOpenAPI() map[string]any {
	return buildOpenAPIWithDeprecations(indexDeprecations(routeDeprecations))
}

func buildOpenAPIWithDeprecations(deps map[string]RouteDeprecation) map[string]any {
	obj := func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	arr := func(items ...any) []any { return items }
	ref := func(name string) map[string]any {
		return obj("$ref", "#/components/schemas/"+name)
	}
	jsonContent := func(schema map[string]any) map[string]any {
		return obj("application/json", obj("schema", schema))
	}
	jsonResp := func(desc string, schema map[string]any) map[string]any {
		return obj("description", desc, "content", jsonContent(schema))
	}
	listOf := func(itemRef map[string]any) map[string]any {
		return obj(
			"type", "object",
			"properties", obj(
				"items", obj("type", "array", "items", itemRef),
				"cursor", obj("type", "string"),
				"has_more", obj("type", "boolean"),
			),
			"required", arr("items", "has_more"),
		)
	}
	// auditListOf is listOf plus head_seq, and it is a separate helper on purpose:
	// the chain tip belongs to the evidence ledger, not to every collection the API
	// pages. It is REQUIRED because the two states a client must distinguish —
	// "empty ledger" and "the head is event 1" — are 0 and 1, and an absent field
	// collapses them into the same undefined.
	auditListOf := func(itemRef map[string]any) map[string]any {
		schema := listOf(itemRef)
		schema["properties"].(map[string]any)["head_seq"] = obj("type", "integer",
			"description", "The highest sequence number this tenant's ledger has RECORDED, and 0 when it has "+
				"never recorded one. `from` pages FORWARDS (events come back in ascending sequence order), so "+
				"this is the only field that addresses the END of the chain: request "+
				"`from=max(1, head_seq-N+1)&limit=N` and reverse the page to show the newest activity. Read "+
				"the two bounds of that promise exactly, because a caller who assumes more will be wrong on a "+
				"real ledger. (1) The window is N SEQUENCE POSITIONS, not N rows: a chain that declares a gap "+
				"(an in-chain `audit.gap` marker) skips positions, so the page can come back SHORTER than N "+
				"with older events still present below it. (2) head_seq is measured before this request's own "+
				"self-audit event joins the chain, and it is never behind the highest sequence in `items` — "+
				"but it does not identify the exact snapshot the page was read from, because a concurrent "+
				"append can land between the two reads. It is the RECORDED tip, which on a ledger emptied "+
				"under a live head is deliberately not the last addressable row.")
		schema["required"] = arr("items", "has_more", "head_seq")
		return schema
	}
	body := func(schemaRef map[string]any) map[string]any {
		return obj("required", true, "content", jsonContent(schemaRef))
	}

	bearer := []any{obj("bearerAuth", []any{}), obj("browserSession", []any{})}
	noAuth := []any{obj()}

	tenantParam := obj("name", "X-Olivares-Tenant", "in", "header", "required", false,
		"description", "Target tenant id; required when the principal can act in more than one tenant.",
		"schema", obj("type", "string", "format", "uuid"))
	idParam := obj("name", "id", "in", "path", "required", true,
		"description", "Resource identifier (UUIDv7).",
		"schema", obj("type", "string", "format", "uuid"))
	groupUserParam := obj("name", "user_id", "in", "path", "required", true,
		"description", "The person's user id (UUIDv7).",
		"schema", obj("type", "string", "format", "uuid"))
	agentIDParam := obj("name", "agentID", "in", "path", "required", true,
		"description", "Agent identifier (UUIDv7).",
		"schema", obj("type", "string", "format", "uuid"))
	// The SSO scope and IdP-alias path parameters are names, not UUIDs: a scope
	// is the deployment-wide default or one tenant's key, and an alias is the
	// scope-unique IdP handle ("default" is the scope's primary).
	ssoTenantParam := obj("name", "tenant", "in", "path", "required", true,
		"description", "Tenant whose IdP surface this is (the tenant's key).",
		"schema", obj("type", "string"))
	aliasParam := obj("name", "alias", "in", "path", "required", true,
		"description", "IdP alias within the scope; \"default\" addresses the scope's primary IdP.",
		"schema", obj("type", "string", "minLength", 1))
	// DR ids are bundle filenames and job ids, not UUIDs; both are opaque to a
	// client and must not be declared with a format the engine does not enforce.
	drIDParam := func(name, desc string) map[string]any {
		return obj("name", name, "in", "path", "required", true, "description", desc,
			"schema", obj("type", "string", "minLength", 1))
	}
	// The engine-log filter both log routes share (parseLogFilter): the exact
	// level set is authoritative when it carries a value; the legacy threshold
	// applies only without it; an empty levels value clears the level filter.
	logLevelParams := []any{
		obj("name", "module", "in", "query", "required", false,
			"description", "Only entries from this module.",
			"schema", obj("type", "string")),
		obj("name", "levels", "in", "query", "required", false,
			"description", "Exact level set, comma-separated (debug, info, warn, error); authoritative whenever non-empty. An empty value clears the level filter; an unknown level is a 400, never a silent widening.",
			"schema", obj("type", "string")),
		obj("name", "level", "in", "query", "required", false,
			"description", "Legacy minimum-level threshold, used only when levels is empty or absent.",
			"schema", obj("type", "string")),
	}
	tenantPathParam := obj("name", "tenant_id", "in", "path", "required", true,
		"description", "Tenant identifier (UUIDv7).",
		"schema", obj("type", "string", "format", "uuid"))
	limitParam := obj("name", "limit", "in", "query", "required", false,
		"description", "Maximum number of items to return.",
		"schema", obj("type", "integer", "minimum", 1, "maximum", 1000, "default", stableListDefaultLimit))
	cursorParam := obj("name", "cursor", "in", "query", "required", false,
		"description", "Pagination cursor from a previous response.",
		"schema", obj("type", "string"))
	// The evidence ledger's keyset cursor. It is a shared variable because BOTH audit
	// list operations are one handler (auditListInto): a parameter declared on only one
	// of them is exactly how the system route came to publish that it accepts no query.
	auditFromParam := obj("name", "from", "in", "query", "required", false,
		"description", "Start from this sequence number. The page runs FORWARDS from it, in ascending sequence order; pair it with head_seq to address the newest events. With `order=desc` the page runs BACKWARDS from it (default: the head), and `next_from` is the next page's `from`.",
		"schema", obj("type", "integer", "default", 1))
	// The scan direction of the same handler, so both audit list operations declare it.
	auditOrderParam := obj("name", "order", "in", "query", "required", false,
		"description", "`asc` (the default) reads oldest first; `desc` reads newest first with the same filters and the filtered envelope: `next_from` is one below the last returned event while `has_more`, and `scan_complete` is true once the scan reached the first event. Any other value is a 400. A store without the backward scan answers 501 `audit_filter_unavailable`.",
		"schema", obj("type", "string", "enum", arr("asc", "desc"), "default", "asc"))
	// Repeatable, and declared as such: one occurrence per action family to leave out.
	// It filters the VIEW only — the ledger still records every event, including the
	// read this request performs, so an unfiltered page still returns them all.
	auditExcludeActionParam := obj("name", "exclude_action", "in", "query", "required", false,
		"description", "Omit events whose action starts with this prefix. Repeatable: give it once per action family to leave out. It uses the SAME prefix rule as `action`, and it filters only what is RETURNED — the ledger still records every event, and a request without this parameter still returns them all. Its use is a caller that must not be shown its own footprint: the console's notification bell passes `exclude_action=audit.read` so that reading the ledger does not itself become the newest activity in it.",
		"schema", obj("type", "array", "items", obj("type", "string")))
	// tool and folder are not columns of an entry: they are facts of the session an
	// entry is about, resolved by the store. Tenant ledger only: the system
	// ledger records no sessions.
	auditToolParam := obj("name", "tool", "in", "query", "required", false,
		"description", "Only entries about sessions run with this AI tool (its provider driver, for example `codex` or `claude`): an entry on such a session, and the approval that session names now. It is matched exactly, given once, and read from each session's current record, so these entries are not matched: those of a session that was deleted, those that name their session only in their metadata (reads of its attach, activity, messages and preview, and denial-budget notices), and those of an approval the session no longer names. It pages by `from` and `next_from` like every other filter. The system ledger refuses it (400). A deployment without the sessions module answers 501 `audit_filter_unavailable`.",
		"schema", obj("type", "string"))
	auditFolderParam := obj("name", "folder", "in", "query", "required", false,
		"description", "Only entries about sessions that work in this folder (the exact working-directory path, not a prefix: a trailing slash is another path), and the approval each session names now, with the same limits as `tool`. Combine it with `tool` to narrow both. It is given once. The system ledger refuses it (400). A deployment without the sessions module answers 501 `audit_filter_unavailable`.",
		"schema", obj("type", "string"))

	// The filters both audit list operations and the export read (parseAuditFilters): each is
	// given once; an empty value clears it, never matches the empty string.
	auditFilterParams := arr(
		obj("name", "since", "in", "query", "required", false,
			"description", "Only events at or after this instant (RFC 3339); any other value is a 400.",
			"schema", obj("type", "string", "format", "date-time")),
		obj("name", "until", "in", "query", "required", false,
			"description", "Only events at or before this instant (RFC 3339); any other value is a 400.",
			"schema", obj("type", "string", "format", "date-time")),
		obj("name", "actor", "in", "query", "required", false,
			"description", "Only events of this actor, matched exactly.",
			"schema", obj("type", "string")),
		obj("name", "action", "in", "query", "required", false,
			"description", "Only events whose action starts with this prefix.",
			"schema", obj("type", "string")),
		obj("name", "target_kind", "in", "query", "required", false,
			"description", "Only events about a target of this kind, matched exactly.",
			"schema", obj("type", "string")),
		obj("name", "target_id", "in", "query", "required", false,
			"description", "Only events about this target id, matched exactly.",
			"schema", obj("type", "string")),
		obj("name", "q", "in", "query", "required", false,
			"description", "Only events whose action, actor, target kind or target id contains this text, case ignored.",
			"schema", obj("type", "string")),
		obj("name", "exclude_internal", "in", "query", "required", false,
			"description", "`true` leaves out the engine's supporting records: actions ending in `.record` (authorization and policy evidence), `.read` (reads) or `.stream.open`, and `sessions.run.attach`. The server skips them in its own scan, so pages and `next_from` count only the entries returned; an open console writes many of these records, and without this filter a page of them can hold no entry a person made. `false` or an empty value is no filter; any other value is a 400. They stay in the ledger and in every request without this filter.",
			"schema", obj("type", "boolean")),
	)
	auditListParams := func(params ...any) []any { return append(params, auditFilterParams...) }

	errResponses := func() map[string]any {
		return obj(
			"400", jsonResp("Bad request", ref("Error")),
			"401", jsonResp("Unauthenticated", ref("Error")),
			"403", jsonResp("Forbidden", ref("Error")),
			"404", jsonResp("Not found", ref("Error")),
			// 408 request_abandoned is the transport's answer, not a route's: a request
			// whose caller went away while the engine was deciding who it is or what it
			// may do, or during the handler's read (abandoned.go, statusForRequest). The
			// module documents carry the same sentence (RequestAbandonedResponse).
			"408", jsonResp(requestAbandonedDescription, ref("Error")),
			"409", jsonResp("Conflict / setup required", ref("Error")),
			"429", jsonResp("Rate limited", ref("Error")),
		)
	}

	op := func(id, summary string, tags []string, secured bool, successResp map[string]any, reqBody map[string]any, params ...any) map[string]any {
		resps := errResponses()
		resps["200"] = successResp
		o := obj(
			"operationId", id,
			"summary", summary,
			"tags", tags,
			"responses", resps,
		)
		if secured {
			o["security"] = bearer
		} else {
			o["security"] = noAuth
		}
		if reqBody != nil {
			o["requestBody"] = reqBody
		}
		if len(params) > 0 {
			o["parameters"] = params
		}
		return o
	}

	op201 := func(id, summary string, tags []string, secured bool, successResp map[string]any, reqBody map[string]any, params ...any) map[string]any {
		o := op(id, summary, tags, secured, jsonResp("OK", obj("type", "object")), reqBody, params...)
		resps := o["responses"].(map[string]any)
		delete(resps, "200")
		resps["201"] = successResp
		return o
	}
	// op202 publishes the asynchronous-accept answer (a job or an intent was
	// recorded; the work itself is followed elsewhere): the DR handlers and the
	// invite resend answer 202, and a contract that says 200 would promise a
	// completed result the handler never sends.
	op202 := func(id, summary string, tags []string, secured bool, successResp map[string]any, reqBody map[string]any, params ...any) map[string]any {
		o := op(id, summary, tags, secured, successResp, reqBody, params...)
		resps := o["responses"].(map[string]any)
		delete(resps, "200")
		resps["202"] = successResp
		return o
	}

	// consentRequired adds the answer a grant gives for an existing account that is
	// not a member of the tenant: 202 and nothing written, whoever asks.
	consentRequired := func(o map[string]any) map[string]any {
		o["responses"].(map[string]any)["202"] = jsonResp(
			"Consent required: the account exists and is not a member of the tenant; nothing was written",
			obj("type", "object", "properties", obj(
				"status", obj("type", "string", "enum", arr("consent_required")),
			), "required", arr("status")))
		return o
	}

	op204 := func(id, summary string, tags []string, secured bool, params ...any) map[string]any {
		o := op(id, summary, tags, secured, jsonResp("OK", obj("type", "object")), nil, params...)
		resps := o["responses"].(map[string]any)
		delete(resps, "200")
		resps["204"] = obj("description", "No content")
		return o
	}

	// stillPublished keeps a success status an earlier document published and the handler never
	// sends: a client generated from that document keeps the answer it was built with, and the
	// status the handler does send is published beside it.
	stillPublished := func(o map[string]any, status, sent string, content map[string]any) map[string]any {
		o["responses"].(map[string]any)[status] = oas.StillPublished(sent, content)
		return o
	}

	rawOp := func(id, summary string, tags []string, secured bool, desc string, contentTypes ...string) map[string]any {
		o := op(id, summary, tags, secured, jsonResp("OK", obj("type", "object")), nil)
		content := map[string]any{}
		for _, ct := range contentTypes {
			content[ct] = obj("schema", obj("type", "string"))
		}
		o["responses"].(map[string]any)["200"] = obj("description", desc, "content", content)
		return o
	}

	// capabilityOperation stamps the two contract facts the generic op() helper cannot
	// express for the self capability projection.
	//
	// The 503 is NOT decoration: the endpoint decides common unavailability BEFORE it
	// resolves any target, precisely so the SHAPE of a failure cannot depend on which
	// rows exist. A published contract that omitted it would describe an endpoint whose
	// only failures are per-question, and a client would have no reason to expect the
	// one answer that is not.
	//
	// The SDK family marks this operation for the schema-driven typed DTO emitters, so
	// the four clients carry the finite state/kind/code/budget contract instead of an
	// untyped JSON blob.
	capabilityOperation := func(o map[string]any, unavailable map[string]any) map[string]any {
		o["responses"].(map[string]any)["503"] = unavailable
		o["x-olivares-sdk-family"] = "auth-capabilities-v1"
		return o
	}

	tagHealth := []string{"health"}
	tagAuth := []string{"auth"}
	tagAgents := []string{"agents"}
	tagAudit := []string{"audit"}
	tagUsers := []string{"users"}
	tagTokens := []string{"tokens"}
	tagWorkspaces := []string{"workspaces"}
	tagSystem := []string{"system"}
	tagConsole := []string{"console"}
	tagConnectors := []string{"connectors"}
	tagDirectory := []string{"directory"}

	passwordChange := op204("changeOwnPassword", "Change your password and revoke your other sign-ins; requires the current password and a human session", tagAuth, true)
	passwordChange["requestBody"] = body(obj("type", "object", "additionalProperties", false,
		"required", arr("current_password", "new_password"),
		"properties", obj("current_password", obj("type", "string", "writeOnly", true),
			"new_password", obj("type", "string", "minLength", auth.MinPasswordLen, "writeOnly", true))))

	memberPasswordReset := op204("resetMemberPassword",
		"Set a temporary password for a member of the resolved tenant who forgot theirs: the person chooses their own at the next sign-in, every session of the account ends, and the reset is recorded as user.set_password without the password (409 sso_account for a person on single sign-on, account_has_own_credentials for an account this organization does not hold, cannot_reset_own_password for the caller's own; 403 when the member outranks the caller or the caller is confined to a workspace; 404 when the id is not a member; a person's session with the administrative step-up, never an API token)",
		tagSystem, true, idParam, tenantParam)
	memberPasswordReset["requestBody"] = body(obj("type", "object", "additionalProperties", false,
		"required", arr("password"),
		"properties", obj("password", obj("type", "string", "minLength", auth.MinPasswordLen, "writeOnly", true,
			"description", "The temporary password; the person replaces it at the next sign-in."))))

	paths := obj(
		// ── Health ──────────────────────────────────────────────────────
		"/healthz", obj("get", op("healthz", "Liveness probe", tagHealth, false,
			jsonResp("OK", obj("type", "object", "properties", obj("status", obj("type", "string")))), nil)),
		"/livez", obj("get", op("livez", "Liveness probe (process is up)", tagHealth, false,
			jsonResp("OK", obj("type", "object", "properties", obj("status", obj("type", "string")))), nil)),
		"/readyz", obj("get", op("readyz", "Readiness probe (store reachable AND this node is the active writer AND, before first setup, that setup read can run); 503 on standby, store down, unknown setup state, blocked first boot, or a failed setup probe. The store field says damaged, with HTTP 200, when the last check of the server's own database file found damage", tagHealth, false,
			jsonResp("OK", obj("type", "object", "properties", obj("status", obj("type", "string"), "store", obj("type", "string")))), nil)),
		"/pod-readyz", obj("get", op("podReadyz", "Pod-health probe (store reachable), with NO leadership check — the HA readiness probe, so a hot standby is healthy; 503 only when the store is down. It names a damaged database file as readyz does", tagHealth, false,
			jsonResp("OK", obj("type", "object", "properties", obj("status", obj("type", "string"), "store", obj("type", "string")))), nil)),
		"/metrics", obj("get", rawOp("getMetrics", "Prometheus exposition (text format 0.0.4) of engine metrics",
			tagHealth, false, "Prometheus text exposition", "text/plain")),
		"/openapi.json", obj("get", op("getOpenAPI", "This OpenAPI document", tagHealth, false,
			jsonResp("OK", obj("type", "object")), nil)),
		"/openapi.beta.json", obj("get", op("getOpenAPIBeta", "The BETA module-route OpenAPI document (/v1/m/<ns>/…), reflected from the routes the modules register", tagHealth, false,
			jsonResp("OK", obj("type", "object")), nil)),
		"/status", obj("get", op("getPublicStatus", "Public status page summary (unauthenticated)", tagHealth, false,
			jsonResp("OK", ref("PublicStatus")), nil)),

		// ── Server info ────────────────────────────────────────────────
		"/v1/server-info", obj("get", op("getServerInfo", "Server version, engine, setup state and license status", tagHealth, false,
			jsonResp("OK", ref("ServerInfo")), nil)),

		// ── Auth ───────────────────────────────────────────────────────
		"/v1/setup", obj("post", op201("setupFirstAdmin", "Create the first organization and the superadmin that owns it, with the one-time setup token", tagAuth, false,
			jsonResp("Created", ref("SetupResult")),
			body(ref("SetupInput")))),
		"/v1/setup/host-admin", obj(
			"get", op("getHostAdminState", "Whether the first run offers the appliance's host administrator step", tagAuth, true,
				jsonResp("OK", ref("HostAdminState")), nil),
			"post", op201("createHostAdmin", "Create the product administrator's host account in wheel, once, with the unused setup token (seedless appliance only)", tagAuth, true,
				jsonResp("Created", ref("HostAdminResult")),
				body(ref("HostAdminInput")))),
		"/v1/auth/login", obj("post", op("login", "Exchange email/password for a session token", tagAuth, false,
			jsonResp("OK", ref("LoginResponse")),
			body(ref("LoginInput")))),
		"/v1/auth/browser-session", obj(
			"get", op("getBrowserSession", "Restore cookie session metadata", tagAuth, true, jsonResp("OK", ref("BrowserSessionResponse")), nil),
			"post", op("migrateBrowserSession", "Rotate a legacy bearer into a cookie without extending expiry", tagAuth, true, jsonResp("OK", ref("BrowserSessionResponse")), nil)),
		"/v1/auth/logout", obj("post", op204("logout", "Revoke the calling session", tagAuth, true)),
		"/v1/auth/sessions", obj("get", op("listAuthSessions",
			"List the calling person's live sign-ins with creation and last-use metadata, client kind and the current session marked",
			tagAuth, true, jsonResp("OK", listOf(ref("AuthSession"))), nil)),
		"/v1/auth/sessions/pairing", obj("post", op("createSessionPairing", "Create a ten-minute one-time link for a named device", tagAuth, true, jsonResp("OK", ref("SessionPairing")), body(ref("SessionPairingInput")))),
		"/v1/auth/sessions/pairing/accept", obj("post", op("acceptSessionPairing", "Consume a one-time link and sign in this device", tagAuth, false, jsonResp("OK", ref("SessionResponse")), body(ref("SessionPairingAcceptInput")))),
		"/v1/auth/sessions/{id}", obj("delete", op204("deleteAuthSession",
			"End one of the calling person's other sessions; cross-user ids are concealed and the current session is refused",
			tagAuth, true, idParam)),
		"/v1/account/password", obj(
			"get", op("getOwnPasswordStatus", "Read the signed-in person's local password status and the recorded time it was set", tagAuth, true,
				jsonResp("Own password status", oas.SchemaFor[auth.PasswordStatus]()), nil),
			"post", passwordChange),
		"/v1/auth/token-exchange", obj("post", tokenExchangeOperation(obj, arr, bearer, tagAuth)),
		"/v1/auth/refresh", obj("post", op("refreshToken", "Renew the calling session token (rotates the credential, extends expiry)", tagAuth, true,
			jsonResp("OK", ref("SessionResponse")), nil)),
		"/v1/auth/whoami", obj("get", op("whoami", "The calling principal and its tenant grants", tagAuth, true,
			jsonResp("OK", ref("WhoamiResponse")), nil)),
		"/v1/auth/capabilities", obj("post", capabilityOperation(op("authCapabilities",
			"Project the CALLING credential's authority over registered operations", tagAuth, true,
			jsonResp("OK", ref("CapabilityResults")),
			body(ref("CapabilityQuestions")), tenantParam),
			jsonResp("Common authorization evidence is unavailable; no target was resolved", ref("Error")))),
		// OpenID AuthZEN 1.0 search (Search APIs, section 8), which the console's access review reads:
		// who may do an action on a resource, and what a subject may do it on. The evaluation
		// endpoints stay the external PEP's protocol (openapi_route_classification.go).
		"/access/v1/search/subject", obj("post", op("searchAuthzenSubjects",
			"Who may perform the action on the resource: the tenant's users and tokens the authorizer allows, one page of candidates scanned per request (AuthZEN 1.0 subject search). Needs authz:read; answers 404 while the operator has the AuthZEN search surface disabled and 403 outside its permitted network",
			tagAuth, true,
			jsonResp("OK", ref("AuthZENSearchResponse")), body(ref("AuthZENSearchRequest")), tenantParam)),
		"/access/v1/search/resource", obj("post", op("searchAuthzenResources",
			"What the subject may perform the action on: the tenant's resources, agents or sessions of resource.type the authorizer allows, one store page of candidates scanned per request (AuthZEN 1.0 resource search). Needs authz:read; answers 404 while the operator has the AuthZEN search surface disabled and 403 outside its permitted network",
			tagAuth, true,
			jsonResp("OK", ref("AuthZENSearchResponse")), body(ref("AuthZENSearchRequest")), tenantParam)),
		"/v1/auth/effective-rights", obj("get", op("getEffectiveRights",
			"One trustee's effective rights over one node: the subject, the node, the assurance the answer holds, the lineage path and each right's state. Needs authz:admin; answers 404 while the operator has the AuthZEN search surface disabled and 403 outside its permitted network",
			tagAuth, true,
			jsonResp("OK", ref("EffectiveRights")), nil, tenantParam,
			obj("name", "subject_type", "in", "query", "required", true,
				"description", "The subject to project: a user or an API token (never an email — an id, so the 404 is not an account oracle).",
				"schema", obj("type", "string", "enum", arr("user", "token"))),
			obj("name", "subject_id", "in", "query", "required", true,
				"description", "The subject's identifier (UUIDv7).",
				"schema", obj("type", "string", "format", "uuid")),
			obj("name", "kind", "in", "query", "required", true,
				"description", "The node's kind.",
				"schema", obj("type", "string", "enum", arr("agent", "session", "resource"))),
			obj("name", "id", "in", "query", "required", true,
				"description", "The node's identifier (UUIDv7).",
				"schema", obj("type", "string", "format", "uuid")))),
		"/v1/auth/webauthn/register/options", obj("post", op("webauthnRegisterOptions",
			"Issue WebAuthn creation options (challenge) to register a new authenticator for the calling session's user",
			tagAuth, true,
			jsonResp("OK", ref("WebAuthnCeremonyOptions")), nil)),
		"/v1/auth/webauthn/register", obj("post", op("webauthnRegister",
			"Verify the browser's attestation and persist the credential (403 on any ceremony failure, 409 on an already-registered credential id)",
			tagAuth, true,
			jsonResp("OK", obj("type", "object", "properties", obj("ok", obj("type", "boolean")), "required", arr("ok"))),
			body(ref("WebAuthnCredentialInput")))),
		"/v1/auth/webauthn/authenticate/options", obj("post", op("webauthnAuthenticateOptions",
			"Issue WebAuthn assertion options (challenge) for a step-up of the calling session",
			tagAuth, true,
			jsonResp("OK", ref("WebAuthnCeremonyOptions")), nil)),
		"/v1/auth/webauthn/authenticate", obj("post", op("webauthnAuthenticate",
			"Verify the browser's assertion and elevate the calling session to AAL3",
			tagAuth, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"ok", obj("type", "boolean"),
				"aal", obj("type", "integer", "description", "The session's authenticator assurance level after the step-up."),
			), "required", arr("ok", "aal"))),
			body(ref("WebAuthnCredentialInput")))),
		"/v1/auth/webauthn/sign-in/options", obj("post", op("webauthnSignInOptions",
			"Issue WebAuthn assertion options (challenge) to sign in with a passkey: no session, no allow-list, user verification required",
			tagAuth, false,
			jsonResp("OK", ref("WebAuthnCeremonyOptions")), nil)),
		"/v1/auth/webauthn/sign-in", obj("post", op("webauthnSignIn",
			"Sign in with a passkey: verify the browser's assertion and open a session at the passkey's assurance (401 on any refused assertion, like a wrong password)",
			tagAuth, false,
			jsonResp("OK", ref("SessionResponse")),
			body(ref("WebAuthnCredentialInput")))),
		"/v1/auth/webauthn/credentials", obj("get", op("listWebAuthnCredentials",
			"The calling user's registered authenticators — id, label and registration time only, never key material",
			tagAuth, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"items", obj("type", "array", "items", ref("WebAuthnCredential")),
			), "required", arr("items"))), nil)),
		"/v1/auth/webauthn/credentials/{id}", obj(
			"patch", op("renameWebAuthnCredential",
				"Update the display name of one of the calling user's authenticators (owner-only, no step-up: a metadata change)",
				tagAuth, true,
				jsonResp("OK", obj("type", "object", "properties", obj("ok", obj("type", "boolean")), "required", arr("ok"))),
				body(obj("type", "object", "additionalProperties", false,
					"required", arr("name"),
					"properties", obj("name", obj("type", "string", "minLength", 1)))), idParam),
			"delete", op204("deleteWebAuthnCredential",
				"Unregister one of the calling user's authenticators (lost/stolen-key remediation; step-up required)",
				tagAuth, true, idParam)),
		"/v1/auth/piv/status", obj("get", op("getPIVStatus",
			"The calling session's presented PIV smart-card certificate status (501 when no PIV verifier roots are configured)",
			tagAuth, true,
			jsonResp("OK", ref("PIVStatus")), nil)),
		"/v1/auth/piv/elevate", obj("post", op("elevatePIV",
			"Verify the presented PIV certificate (chain, OCSP, user binding) and elevate the calling session to AAL3 (method piv)",
			tagAuth, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"ok", obj("type", "boolean"),
				"aal", obj("type", "integer", "description", "The session's authenticator assurance level after the elevation."),
			), "required", arr("ok", "aal"))), nil)),

		// ── Agents ─────────────────────────────────────────────────────
		"/v1/agents", obj(
			"get", op("listAgents", "List agents in the resolved tenant", tagAgents, true,
				jsonResp("OK", listOf(ref("Agent"))),
				nil, tenantParam, limitParam, cursorParam,
				obj("name", "workspace_id", "in", "query", "required", false,
					"description", "Filter agents by workspace. A workspace-confined caller remains limited to its assigned workspace.",
					"schema", obj("type", "string", "format", "uuid"))),
			"post", op201("createAgent", "Create an agent", tagAgents, true,
				jsonResp("Created", ref("Agent")),
				body(ref("AgentInput")), tenantParam)),
		"/v1/agents/{id}", obj(
			"get", op("getAgent", "Get an agent by ID", tagAgents, true,
				jsonResp("OK", ref("Agent")),
				nil, idParam, tenantParam),
			"patch", op("updateAgent", "Update an agent", tagAgents, true,
				jsonResp("OK", ref("Agent")),
				body(ref("AgentInput")), idParam, tenantParam),
			"delete", op204("deleteAgent", "Delete an agent", tagAgents, true, idParam, tenantParam)),

		// ── Agent groups (S256: groups as an authorization subject) ───
		"/v1/agent-groups", obj(
			"get", op("listAgentGroups", "List agent groups in the resolved tenant", tagDirectory, true,
				jsonResp("OK", listOf(ref("AgentGroup"))),
				nil, tenantParam, limitParam, cursorParam,
				obj("name", "workspace_id", "in", "query", "required", false,
					"description", "Filter groups by workspace. A workspace-confined caller remains limited to its assigned workspace.",
					"schema", obj("type", "string", "format", "uuid"))),
			"post", op201("createAgentGroup", "Create an agent group (name, slug and optional workspace scope)", tagDirectory, true,
				jsonResp("Created", ref("AgentGroup")),
				body(ref("AgentGroupInput")), tenantParam)),
		"/v1/agent-groups/{id}", obj(
			"get", op("getAgentGroup", "Get an agent group by ID", tagDirectory, true,
				jsonResp("OK", ref("AgentGroup")),
				nil, idParam, tenantParam),
			"patch", op("updateAgentGroup", "Update an agent group; only fields present in the request are touched", tagDirectory, true,
				jsonResp("OK", ref("AgentGroup")),
				body(ref("AgentGroupPatch")), idParam, tenantParam),
			"delete", op204("deleteAgentGroup", "Delete a group and its roster (the membership rows), never the member agents themselves", tagDirectory, true, idParam, tenantParam)),
		"/v1/agent-groups/{id}/members", obj("get", op("listAgentGroupMembers", "List the agents that are members of one group", tagDirectory, true,
			jsonResp("OK", listOf(ref("AgentGroupMember"))),
			nil, idParam, tenantParam, limitParam, cursorParam)),
		"/v1/agent-groups/{id}/members/{agentID}", obj(
			"put", func() map[string]any {
				// The handler answers 200 for an already-member (idempotent) and
				// 201 for a fresh add; the contract says both, not one average.
				o := op("addAgentGroupMember", "Add an agent to a group. Idempotent: 200 with the existing row when already a member, 201 for a fresh add",
					tagDirectory, true,
					jsonResp("OK", ref("AgentGroupMember")),
					nil, idParam, agentIDParam, tenantParam)
				o["responses"].(map[string]any)["201"] = jsonResp("Created", ref("AgentGroupMember"))
				return o
			}(),
			"delete", op204("removeAgentGroupMember", "Remove an agent from a group (404 when the agent is not a member)", tagDirectory, true, idParam, agentIDParam, tenantParam)),

		// ── Access edges ───────────────────────────────────────────────
		"/v1/access-edges", obj("get", op("listAccessEdges", "List access edges (R/RW map); self-audited", tagAgents, true,
			jsonResp("OK", listOf(ref("AccessEdge"))),
			nil, tenantParam, limitParam, cursorParam)),

		// ── Audit ──────────────────────────────────────────────────────
		"/v1/audit", obj("get", op("listAuditEvents", "Read the tenant evidence ledger", tagAudit, true,
			jsonResp("OK", auditListOf(ref("AuditEvent"))),
			nil, auditListParams(tenantParam, auditFromParam, limitParam, auditExcludeActionParam, auditToolParam, auditFolderParam, auditOrderParam)...)),
		// The system route runs the SAME handler, so it has always accepted ?from and ?limit
		// and the console has always sent them (web/src/features/audit/audit-view.tsx).
		// Declaring them is a correction, not a widening: publishing no parameters made the
		// generated client type this operation's query as `never`, so the contract called
		// impossible a request the engine answers — and head_seq, whose whole use is to be
		// paired with ?from, turned that contradiction into a load-bearing one.
		"/v1/audit/system", obj("get", op("listSystemAuditEvents", "Read the system-tenant evidence ledger (cross-tenant ops; superadmin only)", tagAudit, true,
			jsonResp("OK", auditListOf(ref("AuditEvent"))), nil, auditListParams(auditFromParam, limitParam, auditExcludeActionParam, auditOrderParam)...)),
		// The declared shape mirrors handleAuditVerify 1:1. It previously advertised
		// five fields (valid/events_checked/checkpoints_checked/first_seq/last_seq)
		// that the handler has never returned — a published contract describing a
		// response nobody sends.
		"/v1/audit/verify", obj("get", op("verifyAuditChain", "Verify the chain and its signed checkpoints", tagAudit, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"ok", obj("type", "boolean",
					"description", "The overall verdict: the structural chain verified over at least one link, and the checkpoints are not in a failed state. A ledger with nothing attested yet is still ok."),
				"chain", obj("type", "object", "properties", obj(
					"ok", obj("type", "boolean"),
					"checked", obj("type", "integer", "description", "Links walked."),
					"break_at", obj("type", "integer", "description", "Sequence of the first broken link, 0 when intact."),
					"reason", obj("type", "string"),
				)),
				"checkpoints", obj("type", "object", "properties", obj(
					"ok", obj("type", "boolean",
						"description", "Strict: true only once at least one checkpoint exists AND every signature and link verified. It is false BOTH for an unattested ledger and for a tampered one — read `status` to tell them apart."),
					"status", obj("type", "string", "enum", arr("ok", "failed", "pending"),
						"description", "The three answers (core/audit CheckpointStatus): verified, verified BAD, or `pending` — nothing attested yet, which is NOT a failure and must not be rendered as one."),
					"count", obj("type", "integer", "description", "Signed checkpoints found."),
					"latest_attested_seq", obj("type", "integer", "description", "Highest sequence a valid checkpoint attests."),
					"latest_attested_at", obj("type", "string", "format", "date-time", "description", "When the checkpoint attesting latest_attested_seq was signed; absent while nothing is attested."),
					"first_bad_seq", obj("type", "integer", "description", "Sequence of the first checkpoint that failed verification, 0 when none."),
					"reason", obj("type", "string", "description", "\"no-checkpoints\" for the empty case, \"checkpoint-key-unavailable\" when the chain is broken and the public half of the off-box key could not be read, else the first failure."),
				)),
			))), nil, tenantParam)),
		"/v1/security/posture", obj("get", op("getSecurityPosture", "The security posture as this build enforces it: confinement, sign-in, the ledger's state and the enforcement points with their blocks (not itself recorded)", tagAudit, true,
			jsonResp("OK", oas.Overlay(oas.SchemaFor[securityPosture](), obj("type", "object", "properties", obj(
				"confinement", obj(
					"description", "What a session can be confined in on this node; null when the engine was not told (no session runner wired).",
					"anyOf", arr(obj("type", "object", "properties", obj(
						"default", obj("type", "string", "description", "The isolation a session gets when it asks for none."),
						"available", obj("type", "array", "items", obj("type", "string", "enum", arr("native", "container", "sandbox"))),
						"folder", obj("type", "object", "description", "The engine's folder-confinement probe: Landlock on this host, or none with the reason.",
							"properties", obj(
								"mode", obj("type", "string", "enum", arr("landlock", "none")),
								"abi", obj("type", "integer", "description", "The Landlock ABI; 0 when none."),
								"reason", obj("type", "string", "description", "Why there is no Landlock here, or what limits it; empty otherwise."),
							)),
						"launches_refused", obj("type", "boolean", "description", "A native session must be confined to its folder and this host has no Landlock, so its launch is refused."),
						"ceilings", obj("type", "object", "description", "The memory and task ceilings of a native session, as the engine found them on this node when it started or at its last launch.",
							"properties", obj(
								"state", obj("type", "string", "enum", arr("unknown", "applied", "missing", "shared", "off"), "description", "unknown: the engine has not checked yet; applied: each session runs in a systemd scope of its own that carries them; missing: sessions run without them on this host; shared: the engine runs in a container, and its sessions share the container's limits; off: no ceiling is configured."),
								"reason", obj("type", "string", "description", "Why they are missing or shared; empty otherwise."),
							)),
						"mounts", obj("type", "object", "description", "The read-only mounts that keep a native session from changing what it may not write, as the engine found them when it started.",
							"properties", obj(
								"state", obj("type", "string", "enum", arr("unknown", "given", "refused", "unanswered"), "description", "unknown: the engine has not checked; given: every session has them; refused: this host refuses them; with one person sessions start with Landlock alone keeping them from what they may not write, and with two or more they are not started; unanswered: the engine could not try them, and a session starts once a launch can."),
								"reason", obj("type", "string", "description", "What the engine met; empty when given or unknown."),
								"remedy", obj("type", "string", "description", "The setting of this deployment that allows them; empty when given or unknown."),
							)),
						"process_view", obj("type", "object", "description", "The view of only its own processes a native session gets, as the engine last found it on this node. Where this host refuses it, a server of two or more people starts no session, terminal or SFTP session.",
							"properties", obj(
								"state", obj("type", "string", "enum", arr("unknown", "given", "refused"), "description", "unknown: the engine has not checked; given: from two people on, each session sees only its own processes; refused: this host refuses it."),
								"reason", obj("type", "string", "description", "What the engine met; empty when given or unknown."),
								"remedy", obj("type", "string", "description", "The setting of this deployment that allows it; empty when given or unknown."),
							)),
					)), obj("type", "null"))),
				"sign_in", obj("type", "object", "properties", obj(
					"sso_configured", obj("type", "boolean"),
					"sso_required", obj("type", "boolean", "description", "Password sign-in is refused for people the identity provider serves, as this build enforces it: a login policy is wired and an active identity provider backs it. Never true on a build that enforces no login policy."),
					"sso_required_saved", obj("type", "boolean", "description", "The operator saved require-SSO, whether or not this build enforces it."),
					"admin_step_up", obj("type", "string", "enum", arr("none", "totp", "passkey"), "description", "The saved policy; none while none is saved."),
					"admin_step_up_default", obj("type", "boolean", "description", "No step-up policy was saved."),
					"admin_step_up_asks", obj("type", "string", "enum", arr("none", "totp", "passkey"), "description", "What an administrative change asks of the caller now: the saved policy, or what the unsaved default asks (a passkey for an administrator holding one usable here)."),
				)),
				"audit", obj("type", arr("object", "null"),
					"description", "The ledger's state; null when its chain is intact and its checkpoints could not be verified, because the public half of the off-box key that signs them could not be read from its key service.",
					"properties", obj(
						"ok", obj("type", "boolean", "description", "The ledger verdict of GET /v1/audit/verify."),
						"chain_ok", obj("type", "boolean"),
						"checked", obj("type", "integer", "description", "Links walked."),
						"checkpoint_status", obj("type", "string", "enum", arr("ok", "failed", "pending")),
						"checkpoints", obj("type", "integer"),
						"latest_attested_seq", obj("type", "integer"),
					)),
				"enforcement", obj(
					"description", "The places this node enforces a decision and the blocks they wrote to the ledger; null when the engine was not told its enforcement points.",
					"anyOf", arr(obj("type", "object", "properties", obj(
						"points", obj("type", "array", "items", obj("type", "object", "properties", obj(
							"id", obj("type", "string", "enum", arr("claude_code_hook", "codex_hook", "grok_hook", "inference_proxy", "mcp_gate", "a2a_gate")),
							"state", obj("type", "string", "enum", arr("on", "off", "not_in_edition")),
							"edition", obj("type", "string", "description", "The edition that holds the point, when the running one does not."),
							"blocks_today", obj("type", "integer", "description", "Refusals measured for this point since midnight UTC in the selected organization: from the ledger for a point that records each refusal, from its tally of the day for one that keeps a tally (the inference proxy, the A2A gate). Omitted when this edition does not hold the point or its count could not be read."),
							"blocks_today_without_organization", obj("type", "integer", "description", "A tallying point's refusals of today of calls that named no organization. Told only to a deployment administrator; not in blocks_today."),
						), "required", arr("id", "state"))),
						"points_on", obj("type", "integer"),
						"blocks_today", obj("description", "The sum over the counted points; null when the ledger view cannot be filtered. Partial while uncounted_points is not empty.", "anyOf", arr(obj("type", "integer"), obj("type", "null"))),
						"blocks_today_without_organization", obj("type", "integer", "description", "The tallying points' refusals of today of calls that named no organization. Told only to a deployment administrator; not in blocks_today."),
						"uncounted_points", obj("type", "array", "items", obj("type", "string"), "description", "The points that are on and write no refusal the posture can count: blocks_today leaves their blocks out."),
						"since", obj("type", "string", "format", "date-time", "description", "The start of today in UTC."),
						"recent_blocks", obj("type", arr("array", "null"), "description", "The ten newest blocks of the counted points, newest first.", "items", obj("type", "object", "properties", obj(
							"point", obj("type", "string"),
							"action", obj("type", "string"),
							"actor", obj("type", "string"),
							"target_kind", obj("type", "string"),
							"target_id", obj("type", "string"),
							"tool", obj("type", "string", "description", "What was refused, as the record names it; empty when it names none."),
							"occurred_at", obj("type", "string", "format", "date-time"),
							"seq", obj("type", "integer"),
						))),
					), "required", arr("points", "points_on", "blocks_today", "uncounted_points", "since", "recent_blocks")), obj("type", "null"))),
			), "required", arr("confinement", "sign_in", "audit", "enforcement")))), nil, tenantParam)),
		"/v1/attestation/components", obj("get", op("listAttestationComponents", "Every component this installation runs (the engine, its embedded first-party connectors, the tools a session runs and the organization's MCP servers) with the verdict on its installed signed evidence: signature, provenance, SBOM and vulnerability scan. A component without evidence is not read; nothing unverified carries a count (not itself recorded)", tagAudit, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"trust", obj("type", "object", "description", "The installation's identity: its signed release receipt and independently provisioned pin, checked with the OTA key this build embeds.",
					"properties", obj(
						"established", obj("type", "boolean"),
						"status", obj("type", "string", "enum", arr("not_verifiable", "mismatch"), "description", "Why the trust was not established; absent when it was."),
						"reason", obj("type", "string", "description", "With status: trust_unavailable, invalid_record, unsupported, signature_mismatch or identity_mismatch."),
						"release", evidenceReleaseSchema(),
					), "required", arr("established", "release")),
				"components", obj("type", "array", "items", obj("type", "object", "properties", obj(
					"id", obj("type", "string", "description", "The evidence ID of a shipped component, the driver key of a tool, or the registry id of an MCP server."),
					"kind", obj("type", "string", "enum", arr("engine", "connector", "tool", "mcp_server")),
					"name", obj("type", "string"),
					"version", obj("type", "string", "description", "The version the installation knows; absent when it knows none."),
					"status", obj("type", "string", "enum", arr("verified_rehearsal", "verified_production", "not_read", "not_verifiable", "mismatch")),
					"reason", obj("type", "string", "enum", arr("ok", "unreadable", "trust_unavailable", "invalid_record", "incomplete_evidence", "unsupported", "signature_mismatch", "identity_mismatch", "subject_mismatch", "document_mismatch")),
					"observations", obj("type", arr("object", "null"), "description", "What the verified record says, each checked against the executable; null for every status but verified.",
						"properties", obj(
							"component_version", obj("type", "string"),
							"origin", obj("type", "string"),
							"release", evidenceReleaseSchema(),
							"subject_sha256", obj("type", "string"),
							"builder", obj("type", "string"),
							"invocation", obj("type", "string"),
							"sbom_format", obj("type", "string"),
							"sbom_packages", obj("type", "integer"),
							"scanner", obj("type", "string"),
							"scanner_version", obj("type", "string"),
							"scanned_at", obj("type", "string", "format", "date-time"),
							"database", obj("type", "string"),
							"database_revision", obj("type", "string"),
							"severity", obj("type", "object", "properties", obj(
								"critical", obj("type", "integer"), "high", obj("type", "integer"), "medium", obj("type", "integer"),
								"low", obj("type", "integer"), "unknown", obj("type", "integer"),
							), "required", arr("critical", "high", "medium", "low", "unknown")),
						), "required", arr("component_version", "origin", "release", "subject_sha256", "builder", "invocation", "sbom_format", "sbom_packages", "scanner", "scanner_version", "scanned_at", "database", "database_revision", "severity")),
				), "required", arr("id", "kind", "name", "status", "reason", "observations"))),
				"read_at", obj("type", "string", "format", "date-time"),
			), "required", arr("trust", "components", "read_at"))), nil, tenantParam)),
		"/v1/audit/recent", obj("get", op("listRecentAuditEvents", "The newest ledger events, newest first, without audit reads (not itself recorded)", tagAudit, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"items", obj("type", "array", "items", ref("AuditEvent")),
				"head_seq", obj("type", "integer", "description", "The ledger head the events were read at; 0 when the ledger is empty."),
			), "required", arr("items", "head_seq"))),
			nil, tenantParam,
			obj("name", "limit", "in", "query", "required", false,
				"description", "How many events, 1 to 50 (default 10).",
				"schema", obj("type", "integer", "minimum", 1, "maximum", 50, "default", 10)),
			obj("name", "exclude_internal", "in", "query", "required", false,
				"description", "`true` also leaves out the engine's supporting records (actions ending in `.record`, `.read` or `.stream.open`, and `sessions.run.attach`), looking as far back as it takes to find `limit` other events. `false` or an empty value is no filter; any other value is a 400.",
				"schema", obj("type", "boolean")))),
		"/v1/audit/blocks", obj("get", op("countAuditBlocks", "How many tool calls were refused since a time (not itself recorded)", tagAudit, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"count", obj("type", "integer", "description", "The tool calls refused since the time, by any enforcement point: ledger events whose action ends in .approval.deny (native approvals), .tool.deny (the Claude hook and the MCP gateway) or .hook.deny (the Codex and Grok hooks). A held-for-a-person ask is not a refusal."),
				"since", obj("type", "string", "format", "date-time", "description", "The time the count starts from, in UTC."),
			), "required", arr("count", "since"))),
			nil, tenantParam,
			obj("name", "since", "in", "query", "required", false,
				"description", "An RFC 3339 time within the last 31 days (default: 24 hours ago).",
				"schema", obj("type", "string", "format", "date-time")))),
		"/v1/audit/export", obj("get", func() map[string]any {
			o := rawOp("exportAuditLedger", "Export the ledger ("+audit.PullFormatList()+")", tagAudit, true,
				"Exported ledger stream (format-dependent text or NDJSON)",
				"text/plain", "application/x-ndjson", "text/csv")
			o["parameters"] = auditListParams(tenantParam,
				obj("name", "format", "in", "query", "required", false,
					"description", "Export format.",
					"schema", obj("type", "string", "enum", auditFormatEnum(), "default", "cef")),
				obj("name", "from", "in", "query", "required", false,
					"description", "The first sequence number to export; absent or empty is the start of the ledger. Any value that is not an integer is a 400.",
					"schema", obj("type", "integer", "default", 1)),
				obj("name", "to", "in", "query", "required", false,
					"description", "The last sequence number to export; absent is the head. Not an integer, or below from, is a 400.",
					"schema", obj("type", "integer")),
				auditToolParam, auditFolderParam)
			return o
		}()),
		"/v1/audit/pubkey", obj("get", op("getAuditPubkey", "The Ed25519 checkpoint verification key (PEM)", tagAudit, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"algorithm", obj("type", "string"),
				"public_key", obj("type", "string"),
			))), nil, tenantParam)),

		// ── Users ──────────────────────────────────────────────────────
		"/v1/users", obj(
			"get", op("listUsers", "List users (superadmin)", tagUsers, true,
				jsonResp("OK", listOf(ref("User"))),
				nil, limitParam, cursorParam),
			"post", op201("createUser", "Create a user (superadmin)", tagUsers, true,
				jsonResp("Created", ref("CreatedUser")),
				body(ref("CreateUserInput")))),
		"/v1/users/superadmins", obj(
			"get", op("listSuperadmins", "List superadmin accounts and their active/inactive status (superadmin)", tagUsers, true,
				jsonResp("OK", listOf(ref("User"))), nil)),
		"/v1/users/{id}/disable", obj(
			"post", stillPublished(op("disableSuperadmin", "Disable a superadmin account — non-destructive, reversible (superadmin, AAL3 step-up)", tagUsers, true,
				jsonResp("OK: the account as it is now", ref("User")), nil, idParam), "204", "200 with the account", nil)),
		"/v1/users/{id}/enable", obj(
			"post", stillPublished(op("enableSuperadmin", "Enable a previously disabled superadmin account (superadmin, AAL3 step-up)", tagUsers, true,
				jsonResp("OK: the account as it is now", ref("User")), nil, idParam), "204", "200 with the account", nil)),
		"/v1/users/{id}/sessions", obj(
			"delete", op204("deleteUserSessions", "End every live session of a member in the selected organization (user:write and step-up required; audited)", tagUsers, true, idParam, tenantParam)),

		// ── Tokens ─────────────────────────────────────────────────────
		"/v1/tokens", obj(
			"get", op("listTokens", "List API tokens visible to the caller", tagTokens, true,
				jsonResp("OK", listOf(ref("Token"))), nil,
				obj("name", "limit", "in", "query", "required", false,
					"description", "Maximum number of items to return.",
					"schema", obj("type", "integer", "minimum", 1, "maximum", 1000, "default", 100)),
				cursorParam,
				obj("name", "include_revoked", "in", "query", "required", false,
					"description", "Include revoked tokens when true. Revoked tokens are excluded by default.",
					"schema", obj("type", "boolean", "default", false))),
			"post", op201("issueToken", "Issue an API token", tagTokens, true,
				jsonResp("Created", obj("type", "object", "properties", obj(
					"token", obj("type", "string", "description", "The opaque API key (olvk_…). Shown only once."),
					"id", obj("type", "string", "format", "uuid"),
					"name", obj("type", "string"),
				), "required", arr("token", "id", "name"))),
				body(ref("IssueTokenInput")))),
		"/v1/tokens/{id}", obj(
			"delete", op204("revokeToken", "Revoke an API token", tagTokens, true, idParam)),
		// SUBPATH, not the parent (corrected 2026-08-05). This operation was declared
		// under "/v1/tokens/{id}", where the router registers only DELETE, so every
		// generated client POSTed to a URL chi never routes and got a bare 405.
		"/v1/tokens/{id}/rotate", obj(
			"post", func() map[string]any {
				rotated := obj("type", "object", "properties", obj(
					"token", obj("type", "string", "description", "The new opaque API key (olvk_…). Shown only once."),
					"id", obj("type", "string", "format", "uuid", "description", "The new token's id."),
					"name", obj("type", "string"),
					"revoked_id", obj("type", "string", "format", "uuid", "description", "The token it replaces, revoked now."),
				), "required", arr("token", "id", "name", "revoked_id"))
				return stillPublished(op201("rotateToken", "Rotate an API token (issue new secret, revoke old)", tagTokens, true,
					jsonResp("Created", rotated), nil, idParam), "200", "201 with the new token", jsonContent(rotated))
			}()),

		// ── Memberships ────────────────────────────────────────────────
		"/v1/memberships", obj("post", consentRequired(op201("grantMembership", "Grant a user a role in a tenant", tagSystem, true,
			jsonResp("Created", ref("Membership")),
			body(ref("GrantMembershipInput"))))),
		"/v1/members", obj("get", op("listMembers", "List the resolved tenant's member roster (role, workspace scoping, groups)", tagSystem, true,
			jsonResp("OK", listOf(ref("RosterMember"))),
			nil, tenantParam, limitParam, cursorParam,
			obj("name", "include_second_factors", "in", "query", "required", false,
				"description", "Include accepted second-factor enrollment and enable cursor pagination (default 50, maximum 1000). Without this option the legacy complete roster is returned.", "schema", obj("type", "boolean", "default", false)))),
		"/v1/members/default-role", func() map[string]any {
			dto := obj("type", "object", "required", []string{"role", "choices"}, "properties", obj(
				"role", obj("type", "string", "enum", []string{"viewer", "member", "editor", "admin"}, "description", "The role a new person from the organization's identity provider, directory or SCIM client receives."),
				"choices", obj("type", "array", "items", obj("type", "string"), "description", "The roles this server lets the organization make its default, least first; never owner."),
			))
			return obj(
				"get", op("getDefaultRole",
					"The role a new person from the organization's identity provider, directory or SCIM client receives in the resolved tenant (member where this server gives the member role, viewer where it does not, until an administrator chooses another), and the roles it may be; an explicit role, as an invitation's, is never replaced by it",
					tagSystem, true, jsonResp("OK", dto), nil, tenantParam),
				"put", op("setDefaultRole",
					"Choose the resolved tenant's default role among the existing roles up to admin, recorded on the tenant's ledger (400 for a role that may not be a default or that this server does not offer; 403 for a role above the caller's own; a signed-in person also needs the administrative step-up); the Olivares AI Business edition (403 edition_required in Community)",
					tagSystem, true, jsonResp("OK", dto),
					body(obj("type", "object", "required", []string{"role"}, "properties", obj(
						"role", obj("type", "string", "description", "viewer, member (where the server offers it), editor or admin."),
					))), tenantParam))
		}(),
		"/v1/members/{id}", obj("delete", op204("removeMember",
			"Remove a member from the resolved tenant: a scoped offboard that leaves the account and its other organizations alone (404 when the id is not a member; 409 when the caller removes itself or the last active owner; 403 when the member outranks the caller or the caller is confined to a workspace; a signed-in person also needs the administrative step-up; the answer has the header X-Olivares-Still-Superadmin: true when the person still administers the server)",
			tagSystem, true, idParam, tenantParam)),
		"/v1/members/{id}/password", obj("post", memberPasswordReset),
		"/v1/members/{id}/to-replace", obj("get", op("memberToReplace",
			"What to replace now that a person has left the resolved tenant, as their newest removal (or, in Olivares AI Business, suspension) kept it: the secrets their sessions were given and the shared vault items they could read, by name and never a value (an empty list where the edition holds none); 404 when no removal or suspension of the person kept it; 403 when the caller is confined to a workspace",
			tagSystem, true,
			jsonResp("OK", obj("type", "object", "required", []string{"session_secrets", "vault_items", "removed_at"}, "properties", obj(
				"session_secrets", obj("type", "array", "items", obj("type", "string"), "description", "The secrets the person's sessions were given, by name."),
				"vault_items", obj("type", "array", "items", obj("type", "string"), "description", "The shared vault items the person could read, by name; empty where the edition has no shared vaults."),
				"unread", obj("type", "string", "description", "Why the lists could not be read before the removal; absent when they were."),
				"removed_at", obj("type", "string", "format", "date-time", "description", "When the removal, or the suspension, that kept the lists was recorded."),
			))),
			nil, idParam, tenantParam)),
		"/v1/members/sso-claims", obj("get", op("listTenantSSOClaims",
			"What the last sign-in through each of the resolved organization's identity providers asserted, refused or not, kept a day at most and replaced by the next sign-in; never a token, an IdP session or a secret. For the organization's administrators; each read is written to its ledger. Olivares AI Business edition: a Community build answers 403 edition_required",
			tagSystem, true, jsonResp("OK", ref("SSOClaimsList")), nil, tenantParam)),
		"/v1/members/{id}/suspend", obj("post", op204("suspendMember",
			"Suspend a member of the resolved tenant: their sessions and tokens stop at once, while the membership, role and group places stay; reversible with reactivate; a signed-in person also needs the administrative step-up; the Olivares AI Business edition (501 departments_unavailable in Community)",
			tagSystem, true, idParam, tenantParam)),
		"/v1/members/{id}/reactivate", obj("post", op204("reactivateMember",
			"Reactivate a suspended member of the resolved tenant: access returns as it was; a signed-in person also needs the administrative step-up; the Olivares AI Business edition (501 departments_unavailable in Community)",
			tagSystem, true, idParam, tenantParam)),

		// ── Directory: provisioned groups, invitations, onboarding ────
		"/v1/groups", obj("get", op("listGroups",
			"List the tenant's provisioned groups with their mapped roles and member counts — the operator's view of what the IdP pushed and what each group confers",
			tagDirectory, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"groups", obj("type", "array", "items", ref("DirectoryGroup")),
			), "required", arr("groups"))), nil, tenantParam),
			"post", op201("createGroup",
				"Create a group of the operator's own (provisioned_by \"operator\"), for people a directory does not know, or with origin identity_provider a group the organization's identity provider fills (provisioned_by \"sign-in\", matched at sign-in by external_id of at most 256 characters, its roster the provider's: filled and emptied at each sign-in); the Olivares AI Business edition (501 departments_unavailable in Community; 409 when the name or the external id is in use)",
				tagDirectory, true,
				jsonResp("Created", obj("type", "object", "properties", obj(
					"id", obj("type", "string", "format", "uuid"),
					"display_name", obj("type", "string"),
					"provisioned_by", obj("type", "string"),
					"external_id", obj("type", "string"),
				), "required", arr("id", "display_name", "provisioned_by"))),
				body(obj("type", "object", "additionalProperties", false,
					"required", arr("display_name"),
					"properties", obj(
						"display_name", obj("type", "string", "minLength", 1),
						"origin", obj("type", "string", "enum", arr("identity_provider")),
						"external_id", obj("type", "string"),
					))),
				tenantParam)),
		"/v1/groups/{id}", obj("delete", op204("deleteGroup",
			"Remove a group of the operator's own with its roster; its members keep their accounts and roles; a directory group is refused (403 group_origin_read_only); the Olivares AI Business edition (501 departments_unavailable in Community)",
			tagDirectory, true, idParam, tenantParam)),
		"/v1/groups/{id}/members/{user_id}", obj(
			"put", op204("addGroupMember",
				"Add a person of the tenant to a group of the operator's own; idempotent; the Olivares AI Business edition (501 departments_unavailable in Community)",
				tagDirectory, true, idParam, groupUserParam, tenantParam),
			"delete", op204("removeGroupMember",
				"Take a person out of a group of the operator's own; idempotent; the Olivares AI Business edition (501 departments_unavailable in Community)",
				tagDirectory, true, idParam, groupUserParam, tenantParam)),
		"/v1/groups/{id}/role", obj("put", op("setGroupRole",
			"Set (or clear, with an empty role) the role a group's members are elevated to in the group's tenant; ceiling-checked against the caller's authority",
			tagDirectory, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"id", obj("type", "string", "format", "uuid"),
				"display_name", obj("type", "string"),
				"mapped_role", obj("type", "string"),
			), "required", arr("id", "display_name", "mapped_role"))),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("role"),
				"properties", obj("role", obj("type", "string",
					"description", "The role the group's members are elevated to; an empty string clears the mapping.")))),
			idParam, tenantParam)),
		"/v1/groups/{id}/parent", obj("put", op("setGroupParent",
			"Nest (or, with an empty parent_id, un-nest) a group under another group of the same tenant; a member of the child is then also a member of the parent for authorization (409 on a cycle)",
			tagDirectory, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"id", obj("type", "string", "format", "uuid"),
				"display_name", obj("type", "string"),
				"parent_group_id", obj("type", "string", "description", "The parent group's id; empty when the group is top-level."),
			), "required", arr("id", "display_name", "parent_group_id"))),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("parent_id"),
				"properties", obj("parent_id", obj("type", "string", "format", "uuid",
					"description", "The parent group; an empty string un-nests the group.")))),
			idParam, tenantParam)),
		"/v1/groups/{id}/workspace", obj("put", op("setGroupWorkspace",
			"Place a user group in a workspace of the same tenant, or clear its place with an empty workspace_id; membership and authorization are unchanged",
			tagDirectory, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"id", obj("type", "string", "format", "uuid"),
				"display_name", obj("type", "string"),
				"workspace_id", obj("type", "string", "description", "The workspace's id; empty when the group is unplaced."),
			), "required", arr("id", "display_name", "workspace_id"))),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("workspace_id"),
				"properties", obj("workspace_id", obj("type", "string",
					"description", "The workspace of the same tenant; an empty string clears the place.")))),
			idParam, tenantParam)),
		"/v1/invites", obj("get", op("listInvites",
			"List the tenant's pending (unaccepted, unexpired) invitations, without any token material",
			tagDirectory, true,
			jsonResp("OK", listOf(ref("Invite"))), nil, tenantParam)),
		"/v1/invites/preview", obj("post", op("previewInvite",
			"Show a pending invitation before it is accepted: the invitee's address, role, organization and inviter (the token is the gate; no authentication; never spends the token)",
			tagAuth, false,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"email", obj("type", "string", "format", "email"),
				"role", obj("type", "string"),
				"organization", obj("type", "string"),
				"invited_by", obj("type", "string", "description", "The inviting administrator's display name; empty when unknown."),
			), "required", arr("email", "role", "organization", "invited_by"))),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("token"),
				"properties", obj("token", obj("type", "string", "writeOnly", true)))))),
		"/v1/invites/accept", obj("post", op("acceptInvite",
			"Redeem an invitation token: set the password, activate the account and mint a session (the single-use token is the gate; no authentication)",
			tagAuth, false,
			jsonResp("OK", ref("SessionResponse")),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("token", "password"),
				"properties", obj(
					"token", obj("type", "string", "writeOnly", true),
					"password", obj("type", "string", "format", "password", "minLength", 12, "writeOnly", true)))))),
		"/v1/invites/{id}", obj("delete", op204("revokeInvite", "Delete a pending invitation", tagDirectory, true, idParam, tenantParam)),
		"/v1/invites/{id}/resend", obj("post", op202("resendInvite",
			"Rotate a pending invitation's secret, voiding the old link, and mail the new link to the invitee or, with delivery=link, return its token once (409 invite_delivery_unavailable without a mailer and without delivery=link)",
			tagDirectory, true,
			jsonResp("Accepted", ref("InviteHandle")),
			nil, idParam, tenantParam, obj("name", "delivery", "in", "query", "required", false,
				"description", "link: return the new token in the response, for a link shown on the screen, instead of mailing it.",
				"schema", obj("type", "string", "enum", arr("link"))))),
		"/v1/onboard", obj("post", consentRequired(op201("onboardMember",
			"Create-or-reuse an account and grant its tenant membership (membership:write, AAL3 step-up; mode invite emails a single-use token, or returns it once with delivery link)",
			tagDirectory, true,
			jsonResp("Created", ref("OnboardResult")),
			body(ref("OnboardInput")), tenantParam))),

		// ── Federated console search ────────────────────────────
		"/v1/search", obj("get", op("searchConsole",
			"Federated console search: fan out to every searchable kind, deny-closed per kind on its own read permission",
			tagSystem, true,
			jsonResp("OK", ref("SearchResponse")),
			nil, tenantParam,
			obj("name", "q", "in", "query", "required", true, "schema", obj("type", "string", "maxLength", 100)))),

		// ── Workspaces ─────────────────────────────────────────────────
		"/v1/workspaces", obj(
			"get", op("listWorkspaces", "List workspaces in the resolved tenant", tagWorkspaces, true,
				jsonResp("OK", listOf(ref("Workspace"))),
				nil, tenantParam, limitParam, cursorParam),
			"post", op201("createWorkspace", "Create a workspace (tenant admin, AAL3 step-up)", tagWorkspaces, true,
				jsonResp("Created", ref("Workspace")),
				body(ref("CreateWorkspaceInput")), tenantParam)),
		"/v1/workspaces/{id}", obj(
			"get", op("getWorkspace", "Get a workspace by ID", tagWorkspaces, true,
				jsonResp("OK", ref("Workspace")),
				nil, idParam, tenantParam),
			"patch", op("updateWorkspace", "Update a workspace", tagWorkspaces, true,
				jsonResp("OK", ref("Workspace")),
				body(ref("UpdateWorkspaceInput")), idParam, tenantParam)),
		"/v1/workspaces/{id}/parent", obj("put", op("setWorkspaceParent",
			"Place a workspace (a department) under another workspace of the same tenant, or make it a root with an empty parent_id; the subtree moves with it (owner, AAL3 step-up)",
			tagWorkspaces, true,
			jsonResp("OK", ref("Workspace")),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("parent_id"),
				"properties", obj("parent_id", obj("type", "string",
					"description", "The parent workspace of the same tenant; an empty string makes the workspace a root.")))),
			idParam, tenantParam)),
		"/v1/workspaces/{id}/summary", obj("get", op("getWorkspaceSummary",
			"A workspace with counts of its scoped entities; a *_capped count is a FLOOR (at least N), never a total",
			tagWorkspaces, true,
			jsonResp("OK", ref("WorkspaceSummary")),
			nil, idParam, tenantParam)),
		"/v1/workspaces/{id}/contents", obj("get", op("getWorkspaceContents",
			"Every kind that declares workspace lineage, counted in the workspace and sorted by kind; a capped count is a floor (501 when the census is not wired)",
			tagWorkspaces, true,
			jsonResp("OK", ref("WorkspaceContents")),
			nil, idParam, tenantParam)),

		// ── System (orgs) ──────────────────────────────────────────────
		"/v1/system/invitations", obj(
			"get", op("getInvitationSettings", "Read the invitations policy: how many days an invitation stays valid (superadmin)", tagSystem, true, jsonResp("OK", ref("InvitationSettings")), nil),
			"put", op("saveInvitationSettings", "Save the invitations policy (superadmin, configured step-up)", tagSystem, true, jsonResp("OK", ref("InvitationSettings")), body(ref("InvitationSettings")))),
		"/v1/system/session-idle", obj(
			"get", op("getSessionIdleSettings", "Read instance session idle-stop settings (superadmin)", tagSystem, true, jsonResp("OK", ref("SessionIdleSettings")), nil),
			"put", op("saveSessionIdleSettings", "Save instance session idle-stop settings (superadmin, configured step-up)", tagSystem, true, jsonResp("OK", ref("SessionIdleSettings")), body(ref("SessionIdleSettings")))),
		"/v1/system/tracing", obj(
			"get", op("getTracingSettings", "Read saved and effective tracing settings (superadmin)", tagSystem, true,
				jsonResp("OK", ref("TracingStatus")), nil),
			"put", op("saveTracingSettings", "Save and apply tracing settings (superadmin, configured step-up)", tagSystem, true,
				jsonResp("OK", ref("TracingStatus")), body(ref("TracingSettings")))),
		"/v1/system/host", obj(
			"get", op("getHostStatus", "Read the host's CPU, memory, load, filesystems and session-folder disk use (superadmin)", tagSystem, true,
				jsonResp("OK", ref("HostStatus")), nil)),
		"/v1/system/residency", obj(
			"get", op("getResidencyRegistry", "Get the configured data-residency registry (superadmin)", tagSystem, true,
				jsonResp("OK", ref("ResidencyRegistry")), nil)),
		"/v1/system/orgs", obj(
			"get", op("listOrgs", "List tenant orgs (superadmin)", tagSystem, true,
				jsonResp("OK", listOf(ref("Org"))), nil),
			"post", op201("createOrg", "Provision a tenant (superadmin)", tagSystem, true,
				jsonResp("Created", ref("Org")),
				body(ref("CreateOrgInput")))),
		"/v1/system/orgs/{tenant_id}", obj(
			"delete", op204("dropOrg", "Hard-delete a tenant org after the cloud grace period (superadmin; a signed-in person also needs the administrative step-up)", tagSystem, true, tenantPathParam)),
		"/v1/system/orgs/{tenant_id}/region", obj(
			"put", op("setOrgRegion", "Set or clear a tenant residency pin (superadmin, AAL3 step-up)", tagSystem, true,
				jsonResp("OK", ref("Org")),
				body(ref("SetOrgRegionInput")), tenantPathParam)),
		"/v1/system/orgs/{tenant_id}/status", obj(
			"put", op("setOrgStatus", "Withdraw or restore a tenant's service without deleting its data (superadmin)", tagSystem, true,
				jsonResp("OK", ref("Org")),
				body(ref("SetOrgStatusInput")), tenantPathParam)),

		// ── Connectors ─────────────────────────────────────────────────
		"/v1/connectors/health", obj("get", op("getConnectorHealth", "Per-connector health metrics and fleet summary", tagConnectors, true,
			jsonResp("OK", ref("ConnectorHealthResponse")),
			nil, tenantParam)),

		// ── Console admin ──────────────────────────────────────────────
		"/v1/console/setup-status", obj("get", op("getSetupStatus", "First-run setup wizard progress", tagConsole, true,
			jsonResp("OK", ref("SetupStatus")), nil)),
		"/v1/console/health-summary", obj("get", op("getHealthSummary", "Operational health summary for the console dashboard", tagConsole, true,
			jsonResp("OK", ref("HealthSummary")), nil)),
		"/v1/console/keys", obj("get", op("getKeyCustody", "Non-secret signing-key and sealer custody inventory", tagConsole, true,
			jsonResp("OK", ref("KeyCustody")), nil)),
		"/v1/console/bus", obj("get", op("getBusSnapshot", "Event-bus subscriber, saturation, loss, and optional bridge snapshot", tagConsole, true,
			jsonResp("OK", ref("BusSnapshot")), nil)),
		"/v1/console/exposure", obj(
			"get", op("getConsoleExposure", "Console exposure from local node facts; external reachability is not verified", tagConsole, true, jsonResp("OK", ref("ConsoleExposure")), nil),
			"put", op("setConsoleExposure", "Set the managed public HTTPS console origin; requires configured administrative step-up and a restart", tagConsole, true, jsonResp("OK", ref("ConsoleExposureUpdate")), body(ref("ConsoleExposureInput")))),
		"/v1/server/address", obj(
			"get", op("getServerAddress", "The address a browser reaches this server at: the one it runs on, the saved one, and whether the deployment sets it", tagConsole, true, jsonResp("OK", ref("ServerAddress")), nil),
			"put", op("setServerAddress", "Save the server's https address and restart the engine to serve it; when the server's own authority does not cover the address, a new one is made for it (ca_replaced, audited) and every device trusts the server once again; requires a configured administrative step-up", tagConsole, true, jsonResp("OK", ref("ServerAddress")), body(ref("ConsoleExposureInput")))),
		"/v1/server/port", obj(
			"put", op("setServerPort", "Save the port the console listens on (0: the deployment's) and restart the engine to listen there; a port the server cannot listen on is refused and nothing changes; requires the administrative step-up", tagConsole, true, jsonResp("OK", ref("ServerAddress")), body(ref("ServerPortInput")))),
		"/v1/server/ca/replace", obj("post", op("replaceServerCA", "Replace the server's own authority, at an administrator's request only: one from before the limit to this server's names, one that does not cover the declared address, or one that does not permit a name the server serves (a new DHCP address). The authority is never replaced on its own; every device trusts the new one again from /trust. With new_authority the authority is replaced also when it is limited already, with a new key of the server. Requires a configured administrative step-up", tagConsole, true, jsonResp("OK", ref("ServerCAReplaced")),
			obj("required", false, "content", jsonContent(ref("ServerCAReplace"))))),
		"/v1/server/certificate", obj(
			"get", op("getServerCertificate", "The certificate the server serves: who it names, who issued it, its expiry and fingerprint, and whether a company certificate may be uploaded", tagConsole, true, jsonResp("OK", ref("ServerCertificate")), nil),
			"put", op("uploadServerCertificate", "Upload the company's certificate chain and private key (PEM) and serve them with no restart; requires a configured administrative step-up", tagConsole, true, jsonResp("OK", ref("ServerCertificate")), body(ref("ServerCertificateUpload"))),
			"delete", op("revertServerCertificate", "Serve the certificate of the server's own authority again; requires a configured administrative step-up", tagConsole, true, jsonResp("OK", ref("ServerCertificate")), nil)),
		"/v1/server/acme", obj(
			"get", op("getServerACME", "What is saved for the certificate the server obtains and renews by ACME DNS-01, and how the last attempt went; including provider field names and whether credentials are stored", tagConsole, true, jsonResp("OK", ref("ServerACME")), nil),
			"put", op202("saveServerACME", "Save the ACME settings and seal the selected provider's credentials, then request a certificate in the background. Requires administrative step-up.", tagConsole, true, jsonResp("Accepted: the settings are saved and a certificate is being obtained", ref("ServerACME")), body(ref("ServerACMEInput"))),
			"delete", op("removeServerACME", "Stop obtaining and renewing by ACME and forget the settings and this node's credentials. The current certificate stays in use. A deployment-wide DNS token other nodes may still read is kept and named in legacy_token. Requires administrative step-up.", tagConsole, true, jsonResp("OK", ref("ServerACME")), nil)),
		"/v1/server/acme/legacy-token", obj(
			"delete", op("retireServerACMELegacyToken", "Retire the deployment-wide DNS token for every node: the nodes known to read it are audited first and answered; they cannot obtain a certificate until each saves credentials of its own; 404 acme_legacy_token_absent when none is stored. Requires administrative step-up.", tagConsole, true, jsonResp("OK", ref("ACMELegacyToken")), nil)),
		"/v1/server/ca.crt", obj("get", rawOp("getServerCACRT", "Public certificate of the server's own authority, PEM; 404 no_local_ca when another authority signed the served certificate", tagHealth, false,
			"The CA certificate", "application/x-x509-ca-cert")),
		"/v1/console/config/effective", obj("get", op("getEffectiveConfig", "Live effective configuration with secret-bearing values redacted", tagConsole, true,
			jsonResp("OK", ref("EffectiveConfigResponse")), nil)),
		"/v1/console/support-bundle", obj("post", rawOp("createSupportBundle", "Build and download a redacted support bundle (AAL3 step-up)", tagConsole, true,
			"Redacted tar.gz support bundle", "application/octet-stream")),
		"/v1/console/update-check", obj("post", op("refreshUpdateStatus", "Check the configured signed update channel now", tagConsole, true,
			jsonResp("OK", ref("UpdateStatus")), nil)),
		"/v1/console/secrets", obj(
			"get", op("listSecrets", "List sealed secrets (names and hints, never values)", tagConsole, true,
				jsonResp("OK", ref("SecretsList")), nil),
			"put", op("putSecret", "Create or update a sealed secret", tagConsole, true,
				jsonResp("OK", obj("type", "object", "properties", obj("name", obj("type", "string"), "action", obj("type", "string")))),
				body(ref("SecretInput"))),
			"delete", op204("deleteSecret", "Delete a sealed secret", tagConsole, true)),
		"/v1/console/secrets/reveal", obj("post", op("revealSecret", "Reveal one vault item the caller owns or, in Olivares AI Business, may read in a shared vault (step-up, audited, rate limited)", tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj("name", obj("type", "string"), "value", obj("type", "string"),
				"kind", obj("type", "string", "enum", arr(SecretKindPeopleRead),
					"description", "The kind of secret read back: people_read, an item of a personal or shared vault. A secret that agents use is never revealed.")))),
			body(ref("SecretInput")))),
		"/v1/console/secrets/totp", obj("post", op("getVaultCode", "Current authenticator code of a vault item the caller owns or, in Olivares AI Business, may read in a shared vault (step-up, audited, rate limited; never the seed)", tagConsole, true,
			jsonResp("OK", ref("VaultCode")),
			body(ref("SecretInput")))),
		"/v1/console/secrets/generate", obj("post", op("generatePassword", "Generate a random password for the signed-in member; nothing is stored", tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj("password", obj("type", "string", "format", "password")))),
			body(ref("PasswordOptions")))),
		"/v1/console/license", obj(
			"get", op("getLicenseStatus", "Current license status and entitlements", tagConsole, true,
				jsonResp("OK", ref("LicenseStatus")), nil),
			"post", op("installLicense", "Install a commercial license", tagConsole, true,
				jsonResp("OK", ref("LicenseStatus")),
				body(obj("type", "object", "properties", obj(
					"license", obj("type", "string", "description", "Base64-encoded license blob"),
					"acknowledge", obj("type", "boolean"),
				)))),
			"delete", stillPublished(op("uninstallLicense", "Remove the installed license (revert to community)", tagConsole, true,
				jsonResp("OK: the license status after the removal", ref("LicenseStatus")), nil,
				obj("name", "acknowledge", "in", "query", "required", false,
					"description", "Accepted for the clients that send it; this engine refuses no removal for its absence.",
					"schema", obj("type", "boolean", "default", false))), "204", "200 with the license status", nil)),
		"/v1/console/license/activate", obj(
			"post", op("activateLicenseKey", "Activate a paid edition with a license key and optionally switch the server in place", tagConsole, true,
				jsonResp("OK", ref("LicenseKeyActivationResult")),
				body(obj("type", "object", "required", arr("key"), "properties", obj(
					"key", obj("type", "string", "format", "password", "description", "The OAI-... activation key from the purchase email or customer portal"),
					"transfer", obj("type", "boolean", "description", "Move the license here from another server (at most 3 times in 30 days)"),
				))))),
		"/v1/console/edition/summary", obj("get", op("getEditionSummary", "Which modules placed in a higher edition than the running one are running, by the edition each needs; changes nothing", tagConsole, true,
			jsonResp("OK", ref("EditionSummary")), nil)),
		"/v1/console/connectors", obj(
			"get", op("listConnectorCatalog", "List available connector types with their configuration fields", tagConsole, true,
				jsonResp("OK", obj("type", "object", "properties", obj(
					"connectors", obj("type", "array", "items", ref("ConnectorInfo")),
				), "required", arr("connectors"))), nil),
			"put", op("putConnector", "Onboard or update a connector instance", tagConsole, true,
				jsonResp("OK", ref("ConnectorApplyResult")),
				body(ref("ConnectorOnboardInput"))),
			"delete", op("deleteConnector", "Remove a connector instance", tagConsole, true,
				jsonResp("OK", ref("ConnectorApplyResult")),
				body(ref("ConnectorOnboardInput")))),
		// SUBPATH, not the parent (corrected 2026-08-05): chi registers POST on
		// /console/connectors/test, so declaring it on the parent sent every generated
		// client to a URL the router never matches.
		"/v1/console/connectors/test", obj(
			"post", op("testConnector", "Test the settings of a connector", tagConsole, true,
				jsonResp("OK", obj("type", "object", "properties", obj(
					"success", obj("type", "boolean"),
					"message", obj("type", "string"),
					"ok", obj("type", "boolean"),
					"preview", obj("type", "array", "description", "For a document source: its first ten documents with the ACL each would be stored with. Nothing is stored.",
						"items", obj("type", "object", "required", arr("id", "acl"), "properties", obj(
							"id", obj("type", "string"),
							"title", obj("type", "string"),
							"acl", obj("type", "array", "items", obj("type", "string")),
							"note", obj("type", "string", "enum", arr("skipped", "unreadable")),
						))),
				))),
				body(ref("ConnectorOnboardInput")))),
		"/v1/console/notify-destinations", obj(
			"get", op("listNotifyDestinations", "List notification destinations and the kinds that can be added, with their settings", tagConsole, true,
				jsonResp("OK", ref("NotifyDestinationList")), nil),
			"put", op("putNotifyDestination", "Create or update a Slack, Teams, signed webhook, email or Twilio notification destination; it applies without restart", tagConsole, true,
				jsonResp("OK", ref("NotifyDestination")),
				body(ref("NotifyDestinationInput"))),
			"delete", op("deleteNotifyDestination", "Remove an added notification destination and its sealed settings; delivery to it stops at once", tagConsole, true,
				jsonResp("OK", obj("type", "object", "properties", obj("ok", obj("type", "boolean")))),
				body(obj("type", "object", "properties", obj("name", obj("type", "string")), "required", arr("name"))))),
		// SUBPATH, not the parent: chi registers POST on /console/notify-destinations/test.
		"/v1/console/notify-destinations/test", obj(
			"post", op("testNotifyDestination", "Send a test message through a candidate or stored notification destination without saving it", tagConsole, true,
				jsonResp("OK", obj("type", "object", "properties", obj("ok", obj("type", "boolean")))),
				body(ref("NotifyDestinationInput")))),
		"/v1/console/sources", obj(
			"get", op("listSources", "List configured source connectors and their status", tagConsole, true,
				jsonResp("OK", obj("type", "object", "properties", obj(
					"sources", obj("type", "array", "items", ref("SourceRosterEntry")),
				), "required", arr("sources"))), nil),
			"put", op("putSource", "Create or update a source connector", tagConsole, true,
				jsonResp("OK", ref("SourceApplyResult")),
				body(ref("SourceRosterInput"))),
			"delete", op("deleteSource", "Remove a source connector", tagConsole, true,
				jsonResp("OK", ref("SourceApplyResult")),
				body(ref("SourceRosterInput")))),
		"/v1/console/sso", obj(
			"get", op("getSSOConfig", "Current SSO/IdP configuration", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")), nil),
			"put", op("putSSOConfig", "Create or update SSO/IdP configuration", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")),
				body(ref("SSOConfigInput"))),
			"delete", op204("deleteSSOConfig", "Remove SSO/IdP configuration", tagConsole, true)),
		"/v1/console/sso/claims", obj("get", op("listSSOClaims",
			"What the last sign-in through each deployment-wide identity provider asserted, refused or not, kept a day at most and replaced by the next sign-in; never a token, an IdP session or a secret. Superadmin only; each read is written to the ledger. Olivares AI Business edition: a Community build answers 403 edition_required",
			tagConsole, true, jsonResp("OK", ref("SSOClaimsList")), nil)),
		"/v1/console/sso/require-sso", obj(
			"delete", op204("releaseRequireSSO", "Turn require-SSO off on the deployment-wide provider, keeping the rest of it", tagConsole, true)),
		// SUBPATH, not the parent (corrected 2026-08-05): chi registers POST on
		// /console/sso/test.
		"/v1/console/sso/test", obj(
			"post", op("testSSOConfig", "Test SSO/IdP connectivity", tagConsole, true,
				jsonResp("OK", obj("type", "object", "properties", obj(
					"success", obj("type", "boolean"),
					"message", obj("type", "string"),
				))),
				body(ref("SSOConfigInput")))),
		// The multi-IdP subtree (U4) over the SAME global scope the base
		// /console/sso routes govern: additional IdPs by alias, default first.
		"/v1/console/sso/idps", obj("get", op("listSSOIdPs",
			"List every IdP configured under the deployment-wide global scope, default first; no secrets, only hints",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"idps", obj("type", "array", "items", ref("SSOConfig")),
			), "required", arr("idps"))), nil)),
		"/v1/console/sso/idps/{alias}", obj(
			"get", op("getSSOIdP", "Get one additional IdP's configuration by alias", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")), nil, aliasParam),
			"put", op("putSSOIdP", "Create or update one additional IdP by alias (AAL3 step-up)", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")),
				body(ref("SSOConfigInput")), aliasParam),
			"delete", op204("deleteSSOIdP", "Remove one additional IdP by alias (AAL3 step-up)", tagConsole, true, aliasParam)),
		"/v1/console/sso/idps/{alias}/test", obj("post", op("testSSOIdP",
			"Validate a candidate additional-IdP config (OIDC discovery / SAML metadata fetch) without persisting it; 501 when no SSO provider service is wired",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj("ok", obj("type", "boolean")), "required", arr("ok"))),
			body(ref("SSOConfigInput")), aliasParam)),
		// The SAME SSO admin surface scoped to one tenant's IdPs (U6): the
		// base routes operate the scope's primary ("default") IdP; the /idps
		// subtree below it is the per-tenant multi-IdP surface.
		"/v1/console/sso/tenants/{tenant}", obj(
			"get", op("getTenantSSOConfig", "Get the tenant's primary SSO/IdP configuration", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")), nil, ssoTenantParam),
			"put", op("putTenantSSOConfig", "Create or update the tenant's primary SSO/IdP configuration (AAL3 step-up)", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")),
				body(ref("SSOConfigInput")), ssoTenantParam),
			"delete", op204("deleteTenantSSOConfig", "Remove the tenant's primary SSO/IdP configuration (AAL3 step-up)", tagConsole, true, ssoTenantParam)),
		"/v1/console/sso/tenants/{tenant}/test", obj("post", op("testTenantSSOConfig",
			"Test the tenant's primary SSO/IdP connectivity (AAL3 step-up)",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj("ok", obj("type", "boolean")), "required", arr("ok"))),
			body(ref("SSOConfigInput")), ssoTenantParam)),
		"/v1/console/sso/tenants/{tenant}/idps", obj("get", op("listTenantSSOIdPs",
			"List every IdP configured under the tenant's scope, default first; no secrets, only hints",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"idps", obj("type", "array", "items", ref("SSOConfig")),
			), "required", arr("idps"))), nil, ssoTenantParam)),
		"/v1/console/sso/tenants/{tenant}/idps/{alias}", obj(
			"get", op("getTenantSSOIdP", "Get one of the tenant's additional IdPs by alias", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")), nil, ssoTenantParam, aliasParam),
			"put", op("putTenantSSOIdP", "Create or update one of the tenant's additional IdPs by alias (AAL3 step-up)", tagConsole, true,
				jsonResp("OK", ref("SSOConfig")),
				body(ref("SSOConfigInput")), ssoTenantParam, aliasParam),
			"delete", op204("deleteTenantSSOIdP", "Remove one of the tenant's additional IdPs by alias (AAL3 step-up)", tagConsole, true, ssoTenantParam, aliasParam)),
		"/v1/console/sso/tenants/{tenant}/idps/{alias}/test", obj("post", op("testTenantSSOIdP",
			"Validate a candidate tenant-scoped IdP config without persisting it; 501 when no SSO provider service is wired",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj("ok", obj("type", "boolean")), "required", arr("ok"))),
			body(ref("SSOConfigInput")), ssoTenantParam, aliasParam)),
		// Live reconfiguration of the source roster: reconcile the whole
		// roster and re-resolve the license without a restart.
		"/v1/console/runtime/reload", obj("post", op("reloadRuntime",
			"Reconcile the durable source roster against the running engine and re-resolve the license (AAL3 step-up); the report names what applied and what needs a restart",
			tagConsole, true,
			jsonResp("OK", ref("SourceReloadReport")), nil)),
		"/v1/console/sources/diff", obj("get", op("getSourceContentDiff",
			"A bounded content diff between two refs of one repository owned by a configured source (501 when no git-host diff reader is wired; 422 when the diff exceeds the read cap)",
			tagConsole, true,
			jsonResp("OK", ref("GitHostDiff")), nil,
			obj("name", "source", "in", "query", "required", true,
				"description", "The configured source's name.", "schema", obj("type", "string", "minLength", 1)),
			obj("name", "host", "in", "query", "required", true,
				"description", "The git host.", "schema", obj("type", "string", "enum", arr("github", "gitlab"))),
			obj("name", "repository", "in", "query", "required", true,
				"description", "The repository (owner/name).", "schema", obj("type", "string", "minLength", 1)),
			obj("name", "base", "in", "query", "required", true,
				"description", "The base ref.", "schema", obj("type", "string", "minLength", 1)),
			obj("name", "head", "in", "query", "required", true,
				"description", "The head ref.", "schema", obj("type", "string", "minLength", 1)))),
		// ── Disaster recovery console: backup, restore, schedule ──
		"/v1/console/dr/backup", obj("post", op202("triggerBackup",
			"Start an encrypted disaster-recovery backup and return its job id (501 without the DR service)",
			tagConsole, true,
			jsonResp("Accepted: the backup job started; follow it at /v1/console/dr/jobs/{job_id}/stream", obj("type", "object", "properties", obj(
				"job_id", obj("type", "string"),
			), "required", arr("job_id"))),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("passphrase"),
				"properties", obj(
					"passphrase", obj("type", "string", "writeOnly", true,
						"description", "Passphrase encrypting the backup keys; must meet the documented floor."),
					"notes", obj("type", "string")))))),
		"/v1/console/dr/backup/cli", obj("post", op201("recordCLIBackup",
			"Record a backup that olivares dr backup took beside the serving engine, as its one ledger entry: the caller, the bundle's file name and how many stored secret values it read to mask them (501 without the DR service)",
			tagConsole, true,
			jsonResp("Created: the backup's ledger entry was written", obj("type", "object", "properties", obj(
				"seq", obj("type", "integer", "format", "int64", "description", "The entry's sequence in the system ledger."),
			), "required", arr("seq"))),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("bundle", "secret_values_read"),
				"properties", obj(
					"bundle", obj("type", "string", "minLength", 1, "maxLength", 255,
						"description", "The bundle's file name, without a directory."),
					"secret_values_short", obj("type", "integer", "minimum", 0,
						"description", "How many values the backup could not mask, shorter than 8 characters; the bundle may carry them as they are."),
					"data_trees_left_out", obj("type", "array", "maxItems", 32,
						"items", obj("type", "string", "minLength", 1, "maxLength", 64, "pattern", "^[A-Za-z0-9._-]+$"),
						"description", "Each data tree the backup left out, by name: no store key was in effect to open the stored values it would mask them of."),
					"secret_values_read", obj("type", "integer", "minimum", 0,
						"description", "How many stored secret values the backup read to mask them; a count, never a name or a value.")))))),
		"/v1/console/dr/backups", obj("get", op("listBackups",
			"List the backup directory's .drbundle files, newest first, with each bundle's manifest summary",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"items", obj("type", "array", "items", ref("DRBackup")),
			), "required", arr("items"))), nil)),
		"/v1/console/dr/backups/{id}", obj(
			"get", op("getBackup", "One backup's manifest and size by bundle id", tagConsole, true,
				jsonResp("OK", ref("DRBackupDetail")),
				nil, drIDParam("id", "The backup's bundle id (its filename).")),
			"delete", func() map[string]any {
				o := op204("deleteBackup", "Delete one backup bundle by id", tagConsole, true,
					drIDParam("id", "The backup's bundle id (its filename)."))
				o["responses"].(map[string]any)["202"] = jsonResp(
					"Held by the dual-control gate: a distinct administrator account must delete the same backup (request_id)",
					ref("DRRestoreApply"))
				return o
			}()),
		"/v1/console/dr/backups/{id}/download", obj("get", func() map[string]any {
			o := rawOp("downloadBackup",
				"Download one backup bundle's verbatim bytes (.drbundle)",
				tagConsole, true, "The encrypted DR bundle", "application/octet-stream")
			o["parameters"] = arr(drIDParam("id", "The backup's bundle id (its filename)."))
			return o
		}()),
		"/v1/console/dr/restore/upload", obj("post", func() map[string]any {
			o := op("uploadRestore",
				"Upload a raw .drbundle file for restore pre-flight (the body is the file's verbatim bytes, at most 10 GiB); the manifest is inspected and returned with the upload id",
				tagConsole, true,
				jsonResp("OK", ref("DRRestoreUpload")), nil)
			o["requestBody"] = obj("required", true, "content",
				obj("application/octet-stream", obj("schema", obj("type", "string", "format", "binary"))))
			return o
		}()),
		"/v1/console/dr/restore/{id}/apply", obj("post", op202("applyRestore",
			"Apply an uploaded bundle: with the dual-control gate armed this records an intent for a second administrator to approve (request_id); otherwise it starts the restore job (job_id). PostgreSQL always requires a second account and a separate empty target",
			tagConsole, true,
			jsonResp("Accepted", ref("DRRestoreApply")),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("passphrase"),
				"properties", obj("passphrase", obj("type", "string", "writeOnly", true,
					"description", "Passphrase decrypting the backup keys (the single-actor path)."),
					"postgres", ref("DRPostgresRestoreTarget")))),
			drIDParam("id", "The id returned by the upload."))),
		"/v1/console/dr/restore/{id}/approve", obj("post", op202("approveRestore",
			"Approve a dual-control restore as a DISTINCT administrator account (403 when the requester self-approves)",
			tagConsole, true,
			jsonResp("Accepted", ref("DRRestoreApply")),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("request_id", "passphrase"),
				"properties", obj(
					"request_id", obj("type", "string"),
					"passphrase", obj("type", "string", "writeOnly", true)))),
			drIDParam("id", "The id returned by the upload."))),
		"/v1/console/dr/restore/pending", obj("get", op("listPendingRestores",
			"Restore requests awaiting a second approver, newest first, so a distinct admin can find and approve one",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"items", obj("type", "array", "items", ref("DRPendingRestore")),
			), "required", arr("items"))), nil)),
		"/v1/console/dr/jobs", obj("get", op("listDRJobs",
			"The DR job list (backup and restore) with phase and progress",
			tagConsole, true,
			jsonResp("OK", obj("type", "object", "properties", obj(
				"items", obj("type", "array", "items", ref("DRJob")),
			), "required", arr("items"))), nil)),
		"/v1/console/dr/jobs/{id}/stream", obj("get", rawOp("streamDRJob",
			"Server-Sent Events stream of one DR job's progress: event: job frames with the DRJob payload, heartbeats as comments, until the job completes or fails",
			tagConsole, true, "SSE stream of DR job progress", "text/event-stream"),
			drIDParam("id", "The job id.")),
		"/v1/console/dr/schedule", obj(
			"get", op("getDRSchedule", "The scheduled-backup configuration and its last run's outcome", tagConsole, true,
				jsonResp("OK", ref("DRSchedule")), nil),
			"put", func() map[string]any {
				o := op("putDRSchedule",
					"Save the schedule (enabled, cron, retention); the dual-control restore gate's armed state is preserved, and server-owned bookkeeping fields are ignored",
					tagConsole, true,
					jsonResp("OK", ref("DRSchedule")),
					body(ref("DRScheduleInput")))
				o["responses"].(map[string]any)["403"] = jsonResp(
					"Forbidden, or step_up_required: the change needs the administrative step-up (retention turned on or shortened, local_target registered or changed, the offsite target registered, changed or removed, an offsite GFS count shortened), which an API token never meets",
					ref("Error"))
				return o
			}()),
		// ── Enterprise activation surface (501 on a community build) ──
		"/v1/console/activation", obj("get", op("getActivationStatus",
			"The edition's activation view: current edition and preset, each add-on's state and each preset's add-on keys",
			tagConsole, true,
			jsonResp("OK", ref("ActivationStatus")), nil)),
		"/v1/console/activation/preview", obj("post", op("previewActivation",
			"Preview a preset change as a per-add-on diff (activate, stage, unchanged or console) without applying it",
			tagConsole, true,
			jsonResp("OK", ref("ActivationPlan")),
			body(obj("type", "object", "additionalProperties", false,
				"properties", obj(
					"preset", obj("type", "string", "description", "A preset to preview; name this or family."),
					"family", obj("type", "string", "description", "One family to preview; name this or preset.")))))),
		"/v1/console/activation/apply", obj("post", op("applyActivation",
			"Enable or disable a preset or family, promote an add-on, or configure and test add-on settings under the deployment step-up policy",
			tagConsole, true,
			jsonResp("OK", ref("ActivationStatus")),
			body(obj("type", "object", "additionalProperties", false,
				"required", arr("action"),
				"properties", obj(
					"action", obj("type", "string", "enum", arr("enable", "disable", "promote", "configure")),
					"preset", obj("type", "string", "description", "For enable/disable: a preset; name this or family."),
					"family", obj("type", "string", "description", "For enable/disable: one family on its own; name this or preset."),
					"addon", obj("type", "string", "description", "Required for promote or configure."),
					"configuration", obj("type", "object", "additionalProperties", true, "description", "Edition configuration for configure. Never returned in activation status or audit metadata."),
					"validate_only", obj("type", "boolean", "description", "For configure only: validate without applying settings or restarting."),
					"expected_version", obj("type", "string", "description", "For configure: the configuration_version read from this add-on. A changed publication is refused with conflict.")))))),
		// ── Module selection: which optional modules the engine runs ───
		"/v1/console/modules", obj(
			"get", op("getModuleSelection",
				"The module catalog and, for each module, whether it is selected, running, always-on, holds data, and who keeps it on",
				tagConsole, true,
				jsonResp("OK", ref("ModuleSelection")), nil),
			"put", op("selectModules",
				"Set which optional modules the engine runs; the running engine follows the change without stopping a session (AAL3 step-up)",
				tagConsole, true,
				jsonResp("OK", ref("ModuleSelection")),
				body(obj("type", "object", "additionalProperties", false,
					"required", arr("selected"),
					"properties", obj("selected", obj("type", "array", "items", obj("type", "string"),
						"description", "The modules to run, by name.")))))),
		// ── Updates: the installed and newest release, and the apply ───
		"/v1/console/updates", obj(
			"get", op("getEngineUpdate",
				"The running version, the newest signed release in the instance's channel with its notes, and whether it is newer",
				tagConsole, true,
				jsonResp("OK", ref("EngineUpdate")), nil,
				obj("name", "check", "in", "query", "required", false,
					"description", "`true` checks the release channel now and keeps the answer. Without it the read asks the network nothing: it answers the running version and the last check this engine made (checked_at), if any.",
					"schema", obj("type", "string", "enum", arr("true"))))),
		"/v1/console/updates/apply", obj(
			"post", op("applyEngineUpdate",
				"Install the newest release as the olivares upgrade command does and restart the engine on it (AAL3 step-up)",
				tagConsole, true,
				jsonResp("OK", ref("EngineUpdate")), nil)),
		// ── Console render-error reports (engine log only with telemetry on) ──
		"/v1/console/errors", obj("post", func() map[string]any {
			o := op("reportConsoleError",
				"Report a console render error from a person's browser session; the engine logs it, shortened to its limits, only when telemetry is enabled",
				tagConsole, true, jsonResp("OK", obj("type", "object")), body(ref("ConsoleErrorReport")))
			responses := o["responses"].(map[string]any)
			delete(responses, "200")
			responses["204"] = obj("description", "No content")
			return o
		}()),
		// ── Engine log viewer: SSE stream + ring-buffer snapshot ──
		"/v1/console/logs/stream", obj("get", func() map[string]any {
			o := rawOp("streamLogs",
				"Server-Sent Events stream of the engine log: event: log frames with one entry's payload, heartbeats as comments; filtered by the same parameters as the buffer",
				tagConsole, true, "SSE stream of engine log entries", "text/event-stream")
			o["parameters"] = arr(logLevelParams...)
			return o
		}()),
		"/v1/console/logs/buffer", obj("get", func() map[string]any {
			o := op("getLogBuffer",
				"The engine log's ring-buffer snapshot, newest last, with the match total and whether older matches were left out",
				tagConsole, true,
				jsonResp("OK", ref("LogBuffer")), nil)
			ps := append([]any{}, logLevelParams...)
			ps = append(ps, obj("name", "limit", "in", "query", "required", false,
				"description", "How many entries to return (default 1000, at most 10000: a larger value is clamped, a missing or non-positive one uses the default).",
				"schema", obj("type", "integer", "default", 1000)))
			o["parameters"] = arr(ps...)
			return o
		}()),
	)

	for _, method := range []string{"get", "put"} {
		operation := paths["/v1/system/tracing"].(map[string]any)[method].(map[string]any)
		operation["responses"].(map[string]any)["503"] = jsonResp("Tracing settings or collector configuration unavailable", ref("Error"))
		operation = paths["/v1/system/session-idle"].(map[string]any)[method].(map[string]any)
		operation["responses"].(map[string]any)["503"] = jsonResp("Session idle settings unavailable", ref("Error"))
	}
	// What a sign-in and a new account ask first, which the server may be unable to read
	// (rights_data_unavailable, policy_unavailable).
	for _, path := range []string{"/v1/auth/login", "/v1/auth/webauthn/authenticate", "/v1/auth/webauthn/sign-in", "/v1/users"} {
		paths[path].(map[string]any)["post"].(map[string]any)["responses"].(map[string]any)["503"] = jsonResp("The server could not read what it must check first, and nothing was changed; try again after Retry-After", ref("Error"))
	}
	paths["/v1/system/host"].(map[string]any)["get"].(map[string]any)["responses"].(map[string]any)["501"] = jsonResp("Host metrics are not available on this platform", ref("Error"))
	applyStabilityWithDeps(paths, StabilityStable, deps)

	schemas := obj(
		"InvitationSettings", obj("type", "object", "required", []string{"ttl_days"}, "properties", obj(
			"ttl_days", obj("type", "integer", "minimum", 1, "maximum", 30, "default", 7, "description", "Days an onboarding invitation stays valid, 1 to 30; seven until a window is saved. It applies to invitations sent or resent after it is saved.")),
		),
		"SessionIdleSettings", obj("type", "object", "required", []string{"idle_stop_minutes"}, "properties", obj(
			"idle_stop_minutes", obj("type", "integer", "minimum", 0, "maximum", 10080, "default", 0, "description", "0 disables auto-stop; enabled values are 6..10080 minutes after the five-minute idle projection. Finished sessions are stopped only with no open view, approval, child, peer or newer message."),
			"last_7_days", obj("type", "object", "readOnly", true,
				"description", "Read only, when the engine counts them: what the idle policy did in the last seven days.",
				"required", []string{"sessions_stopped", "sessions_resumed"}, "properties", obj(
					"sessions_stopped", obj("type", "integer", "minimum", 0, "description", "Sessions the idle policy stopped to free memory."),
					"sessions_resumed", obj("type", "integer", "minimum", 0, "description", "Of those, the sessions resumed after their stop."))))),
		"TracingSettings", obj("type", "object", "properties", obj(
			"enabled", obj("type", "boolean"),
			"endpoint", obj("type", "string", "maxLength", 4096, "description", "Collector host or HTTP(S) URL without credentials, query or fragment."),
			"protocol", obj("type", "string", "enum", arr("grpc", "http/protobuf")),
			"insecure", obj("type", "boolean"),
			"sample_ratio", obj("type", "number", "minimum", 0, "maximum", 1),
			"service_name", obj("type", "string", "minLength", 1, "maxLength", 256),
			"genai_compat", obj("type", "boolean"),
		), "required", arr("enabled", "endpoint", "protocol", "insecure", "sample_ratio", "service_name", "genai_compat")),
		"TracingStatus", obj("type", "object", "properties", obj(
			"settings", ref("TracingSettings"), "effective", ref("TracingSettings"),
			"overrides", obj("type", "array", "items", obj("type", "string"), "description", "Names of environment overrides; never their credential values."),
		), "required", arr("settings", "effective", "overrides")),
		"HostStatus", hostStatusSchema(obj, arr),
		"ConsoleErrorReport", obj("type", "object", "additionalProperties", false,
			"required", arr("error_id", "error"), "properties", obj(
				"error_id", obj("type", "string", "minLength", 8, "maxLength", 64, "pattern", "^[A-Za-z0-9-]+$"),
				"error", obj("type", "string", "minLength", 1, "description", "Logged up to its first 16 KiB."),
				"component_stack", obj("type", arr("string", "null"), "description", "Logged up to its first 64 KiB."),
				"route_path", obj("type", arr("string", "null"), "description", "Logged up to its first 2 KiB."))),
		// ── Error envelope ──────────────────────────────────────────
		"Error", apiErrorSchema(),

		// ── Agent ───────────────────────────────────────────────────
		"Agent", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"tenant_id", obj("type", "string", "format", "uuid"),
			"workspace_id", obj("type", "string", "format", "uuid"),
			"name", obj("type", "string"),
			"kind", obj("type", "string"),
			"external_id", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive", "archived")),
			"identity_id", obj("type", "string", "format", "uuid"),
			"labels", obj("type", "object", "additionalProperties", true),
			"metadata", obj("type", "object", "additionalProperties", true),
			"created_at", obj("type", "string", "format", "date-time"),
			"updated_at", obj("type", "string", "format", "date-time"),
			"version", obj("type", "integer", "format", "int64"),
		), "required", arr("id", "tenant_id", "name", "kind", "status", "created_at", "updated_at", "version")),

		"AgentInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"kind", obj("type", "string"),
			"external_id", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive", "archived")),
			"identity_id", obj("type", "string", "format", "uuid"),
			"workspace_id", obj("type", "string", "format", "uuid"),
			"labels", obj("type", "object", "additionalProperties", true),
			"metadata", obj("type", "object", "additionalProperties", true),
		), "required", arr("name", "kind")),

		// ── Member roster (console members grid) ──────────────
		"RosterMember", obj("type", "object", "properties", obj(
			"user_id", obj("type", "string", "format", "uuid"),
			"email", obj("type", "string"),
			"display_name", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive", "error", "suspended"),
				"description", "The account's own status, or suspended while the tenant has suspended the member (Olivares AI Business): sessions and tokens stop and the membership, role and groups stay."),
			"external_id", obj("type", "string"),
			"sso_only", obj("type", "boolean"),
			"password_resettable", obj("type", "boolean", "description", "True when an administrator of this organization may reset the member's password (POST /v1/members/{id}/password): the organization holds the account's credentials and the person does not sign in through single sign-on. For a person whose role the organization's directory gives, only an owner may."),
			"second_factor_enrolled", obj("type", "boolean", "description", "True when a confirmed TOTP factor or registered passkey is enrolled; contains no credential material."),
			"role", obj("type", "string", "enum", arr("viewer", "member", "editor", "admin", "owner")),
			"workspace_ids", obj("type", "array", "items", obj("type", "string", "format", "uuid")),
			"groups", obj("type", "array", "items", obj("type", "string")),
			"active_sessions", obj("type", "integer", "description", "The member's live sign-in sessions that can act in this tenant; zero when they have none."),
			"last_active_at", obj("type", "string", "format", "date-time", "description", "The last time a session that can act in this tenant was used, to within a minute. Absent when the member has never signed in."),
		), "required", arr("user_id", "email", "status", "sso_only", "password_resettable", "role", "active_sessions")),

		// ── Federated console search ─────────────────────────
		"SearchResult", obj("type", "object", "properties", obj(
			"kind", obj("type", "string", "description", "Result kind tag (e.g. workspace, user, connector, governance.policy, eventing.subscription, notify.route, orchestration.schedule)"),
			"id", obj("type", "string"),
			"name", obj("type", "string"),
			"detail", obj("type", "string", "description", "Short non-sensitive annotation (status/kind); never config or spec content"),
		), "required", arr("kind", "id", "name")),
		// `degraded` is NOT a nicety beside `truncated`, and publishing them as one field
		// would have been the bug in the schema instead of in the handler: truncated means
		// "there are more of these than fit", degraded means "a source failed and this list
		// is missing whatever it held". A client that cannot tell them apart cannot decide
		// whether to narrow the query or to escalate.
		"SearchResponse", obj("type", "object", "properties", obj(
			"results", obj("type", "array", "items", ref("SearchResult")),
			"truncated", obj("type", "boolean"),
			"degraded", obj("type", "boolean"),
			"degraded_kinds", obj("type", "array", "items", obj("type", "string")),
		), "required", arr("results", "truncated", "degraded", "degraded_kinds")),

		// ── Access edge ─────────────────────────────────────────────
		"AccessEdge", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"origin_kind", obj("type", "string"),
			"origin_id", obj("type", "string", "format", "uuid"),
			"resource_id", obj("type", "string", "format", "uuid"),
			"mode", obj("type", "string", "enum", arr("read", "readwrite")),
			"signal_source", obj("type", "string"),
			"confidence", obj("type", "string"),
			"permitted", obj("type", "boolean"),
			"observed", obj("type", "boolean"),
			"occurrence_count", obj("type", "integer", "format", "int64"),
			"first_seen", obj("type", "string", "format", "date-time"),
			"last_seen", obj("type", "string", "format", "date-time"),
		)),

		// ── Audit event ─────────────────────────────────────────────
		"AuditEvent", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"seq", obj("type", "integer", "format", "int64"),
			"occurred_at", obj("type", "string", "format", "date-time"),
			"actor", obj("type", "string"),
			"actor_kind", obj("type", "string"),
			"action", obj("type", "string"),
			"target_kind", obj("type", "string"),
			"target_id", obj("type", "string"),
			"prev_hash", obj("type", "string", "description", "Hex-encoded SHA-256 of the previous event"),
			"hash", obj("type", "string", "description", "Hex-encoded SHA-256 of this event"),
			"sig", obj("type", "string", "description", "Base64-encoded Ed25519 signature"),
			"decision", obj("type", "string", "description", "What the event's stored metadata records as decided; absent where it records none."),
			"rule", obj("type", "string", "description", "The rule the event's stored metadata names (its rule name, else its rule id); absent where it names none."),
			"metadata", obj("type", "object", "additionalProperties", obj("type", "string"),
				"description", "The stored metadata the list shows, by allow-list: the role of a membership grant, role change, update or re-admission. Absent for every other event."),
		), "required", arr("id", "seq", "occurred_at", "actor", "actor_kind", "action", "prev_hash", "hash")),

		// ── User ────────────────────────────────────────────────────
		"User", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"email", obj("type", "string", "format", "email"),
			"display_name", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive")),
			"is_superadmin", obj("type", "boolean"),
			"created_at", obj("type", "string", "format", "date-time"),
			"password_change_required", obj("type", "boolean",
				"description", "Present and true while the account holds a password someone else typed; its sessions answer 403 password_change_required until the person changes it."),
		), "required", arr("id", "email", "status", "is_superadmin", "created_at")),

		"CreatedUser", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"email", obj("type", "string", "format", "email"),
			"display_name", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive")),
			"is_superadmin", obj("type", "boolean"),
			"created_at", obj("type", "string", "format", "date-time"),
			"membership", obj("type", "object",
				"description", "The first membership, granted in the create transaction when tenant was given",
				"properties", obj(
					"id", obj("type", "string", "format", "uuid"),
					"user_id", obj("type", "string", "format", "uuid"),
					"tenant", obj("type", "string"),
					"role", obj("type", "string"),
					"workspace_id", obj("type", "string"),
				)),
		), "required", arr("id", "email", "status", "is_superadmin", "created_at")),

		"CreateUserInput", obj("type", "object", "properties", obj(
			"email", obj("type", "string", "format", "email"),
			"display_name", obj("type", "string"),
			"password", obj("type", "string", "format", "password", "minLength", 12),
			"superadmin", obj("type", "boolean", "default", false),
			"tenant", obj("type", "string", "description", "Optional tenant granted role in the create transaction"),
			"role", obj("type", "string", "description", "The role granted in tenant"),
			"workspace_id", obj("type", "string", "description", "Optional workspace the membership is confined to"),
		), "required", arr("email", "password")),

		// ── Token ───────────────────────────────────────────────────
		"Token", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"name", obj("type", "string"),
			"user_id", obj("type", "string", "format", "uuid"),
			"bound_tenant_id", obj("type", "string"),
			"role", obj("type", "string"),
			"is_superadmin", obj("type", "boolean"),
			"expires_at", obj("type", "string", "format", "date-time"),
			"revoked", obj("type", "boolean"),
			"last_used_at", obj("type", "string", "format", "date-time"),
			"created_at", obj("type", "string", "format", "date-time"),
		), "required", arr("id", "name", "revoked", "created_at")),

		"IssueTokenInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"tenant", obj("type", "string"),
			"role", obj("type", "string"),
			"superadmin", obj("type", "boolean", "default", false),
		), "required", arr("name")),

		// ── Workspace ───────────────────────────────────────────────
		"Workspace", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"tenant_id", obj("type", "string", "format", "uuid"),
			"name", obj("type", "string"),
			"slug", obj("type", "string", "pattern", "^[a-z0-9][a-z0-9-]{0,62}$"),
			"status", obj("type", "string", "enum", arr("active", "inactive")),
			"is_default", obj("type", "boolean"),
			"parent_id", obj("type", "string", "format", "uuid",
				"description", "The parent workspace in the organization tree; absent on a root and for a workspace-confined caller."),
			"settings", obj("type", "object", "additionalProperties", true),
			"created_at", obj("type", "string", "format", "date-time"),
			"updated_at", obj("type", "string", "format", "date-time"),
			"version", obj("type", "integer", "format", "int64"),
		), "required", arr("id", "tenant_id", "name", "slug", "status", "is_default", "created_at", "updated_at", "version")),

		"CreateWorkspaceInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"slug", obj("type", "string", "pattern", "^[a-z0-9][a-z0-9-]{0,62}$"),
			"settings", obj("type", "object", "additionalProperties", true),
			"parent_id", obj("type", "string",
				"description", "The parent department of the same tenant; absent or empty creates a root."),
		), "required", arr("name", "slug")),

		"UpdateWorkspaceInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive")),
			"settings", obj("type", "object", "additionalProperties", true),
		)),

		// ── Org ──────────────────────────────────────────────────────
		"Org", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"tenant_id", obj("type", "string", "format", "uuid"),
			"name", obj("type", "string"),
			"slug", obj("type", "string"),
			"status", obj("type", "string"),
			"data_region", obj("type", "string"),
			"created_at", obj("type", "string", "format", "date-time"),
		), "required", arr("id", "tenant_id", "name", "slug", "status", "created_at")),

		"CreateOrgInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"slug", obj("type", "string"),
			"data_region", obj("type", "string", "description", "Optional residency region pin"),
		), "required", arr("name", "slug")),

		"SetOrgRegionInput", obj("type", "object", "properties", obj(
			"data_region", obj("type", "string", "description", "Residency region pin; empty clears the pin"),
		), "required", arr("data_region")),

		"SetOrgStatusInput", obj("type", "object", "properties", obj(
			"status", obj("type", "string", "enum", arr("active", "suspended"),
				"description", "suspended withdraws service WITHOUT deleting anything: mutations and interactive service are refused with 423 tenant_suspended. Three things deliberately continue. (1) Authentication and the operator's /v1/system routes, so the tenant can be explained and restored. (2) EXPORT of the tenant's own data — /v1/audit/export and the module portability routes — because withdrawing service must not hold a customer's data hostage; an export taken while service is withdrawn is recorded on the tenant's own audit chain. (3) Custodial work: the chain keeps being checkpointed and stays verifiable and backup-certifiable. active restores service losslessly. Deleting a tenant is the separate, destructive DELETE /v1/system/orgs/{tenant_id}."),
		), "required", arr("status")),

		"ResidencyRegistry", obj("type", "object", "properties", obj(
			"home_region", obj("type", "string"),
			"regions", obj("type", "array", "items", obj("type", "string")),
			"enforces", obj("type", "boolean"),
		), "required", arr("home_region", "regions", "enforces")),

		// ── Membership ──────────────────────────────────────────────
		"GrantMembershipInput", obj("type", "object", "properties", obj(
			"user_id", obj("type", "string", "format", "uuid"),
			"tenant", obj("type", "string"),
			"role", obj("type", "string"),
			"workspace_id", obj("type", "string", "format", "uuid", "description", "optional: confine the membership to one workspace of the tenant; empty is tenant-wide"),
		), "required", arr("user_id", "tenant", "role")),

		// ── Auth inputs/responses ───────────────────────────────────
		"LoginInput", obj("type", "object", "properties", obj(
			"email", obj("type", "string", "format", "email"),
			"password", obj("type", "string", "format", "password"),
		), "required", arr("email", "password")),

		"SetupInput", obj("type", "object", "properties", obj(
			"backup_key_saved", obj("type", "boolean", "description", "Required true on an appliance: the operator confirms saving the recovery key separately from the server and its backups."),
			"token", obj("type", "string", "description", "One-time setup token from server startup"),
			"email", obj("type", "string", "format", "email"),
			"password", obj("type", "string", "format", "password", "minLength", 12),
			"organization", obj("type", "string", "description", "Optional name for the first organization; defaults to \"Default Organization\""),
			"display_name", obj("type", "string", "maxLength", 128, "description", "Optional name of the first administrator, shown where they invite or act; defaults to \"Administrator\""),
		), "required", arr("token", "email", "password")),

		// SetupResult is the User shape (unchanged, flat) plus the organization
		// first-boot setup created and granted the new superadmin ownership of. The
		// console selects that tenant and sends it as X-Olivares-Tenant, so the id
		// must come back from setup itself rather than be guessed from a listing.
		"SetupResult", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"email", obj("type", "string", "format", "email"),
			"display_name", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive")),
			"is_superadmin", obj("type", "boolean"),
			"created_at", obj("type", "string", "format", "date-time"),
			"organization", ref("Org"),
		), "required", arr("id", "email", "status", "is_superadmin", "created_at", "organization")),

		// The appliance's host administrator: the account Cockpit (9090) and SSH sign in with.
		"HostAdminState", obj("type", "object", "properties", obj(
			"state", obj("type", "string", "enum", arr("open", "admin_exists", "closed", "unavailable")),
		), "required", arr("state")),
		"HostAdminInput", obj("type", "object", "properties", obj(
			"token", obj("type", "string", "description", "The unused one-time setup token shown on the machine's console"),
			"account", obj("type", "string", "pattern", "^[a-z_][a-z0-9_-]{0,31}$", "description", "The host account name; not a system account's"),
			"password", obj("type", "string", "format", "password", "minLength", 12, "maxLength", 256),
		), "required", arr("token", "account", "password")),
		"HostAdminResult", obj("type", "object", "properties", obj(
			"account", obj("type", "string"),
		), "required", arr("account")),

		"SessionResponse", obj("oneOf", arr(ref("LoginResponse"), ref("BrowserSessionResponse"))),
		"SessionPairingInput", obj("type", "object", "properties", obj("name", obj("type", "string", "minLength", 1, "maxLength", 80)), "required", arr("name")),
		"SessionPairingAcceptInput", obj("type", "object", "properties", obj("token", obj("type", "string")), "required", arr("token")),
		"SessionPairing", obj("type", "object", "properties", obj("token", obj("type", "string"), "expires_at", obj("type", "string", "format", "date-time")), "required", arr("token", "expires_at")),
		"AuthSession", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"created_at", obj("type", "string", "format", "date-time"),
			"last_used_at", obj("type", arr("string", "null"), "format", "date-time",
				"description", "The latest observed authentication, to within a minute; null only for a legacy row not yet observed."),
			"kind", obj("type", "string", "enum", arr("browser", "token", "unknown", "pairing"),
				"description", "Display-only transport of the latest observed use, or pairing for a pending link. Unknown is possible for a legacy row."),
			"name", obj("type", "string", "description", "Owner-chosen paired device label; empty for ordinary sign-ins."),
			"created_ip", obj("type", "string", "description", "Client address when the sign-in was issued; absent for a legacy row."),
			"current", obj("type", "boolean"),
			"expires_at", obj("type", "string", "format", "date-time"),
		), "required", arr("id", "created_at", "last_used_at", "kind", "name", "current", "expires_at")),
		"BrowserSessionResponse", obj("type", "object", "properties", obj(
			"csrf_token", obj("type", "string"),
			"session_id", obj("type", "string", "format", "uuid"),
			"expires_at", obj("type", "string", "format", "date-time"),
		), "required", arr("csrf_token", "session_id", "expires_at")),
		"LoginResponse", obj("type", "object", "properties", obj(
			"token", obj("type", "string", "description", "Opaque session token (olvs_…)"),
			"session_id", obj("type", "string", "format", "uuid"),
			"expires_at", obj("type", "string", "format", "date-time"),
		), "required", arr("token", "session_id", "expires_at")),

		"CapabilityQuestions", obj("type", "object", "properties", obj(
			"schema_version", obj("type", "integer", "enum", arr(CapabilitySchemaVersion),
				"description", "Contract version. Only 2 is accepted; version 1 and every other value are rejected with 400 before any question lookup."),
			"questions", obj("type", "array", "minItems", 1, "maxItems", 32,
				"items", ref("CapabilityQuestion"),
				"description", "Up to 32 independent questions. The limit protects one request; it does not cap "+
					"the inventory of operations and does not prevent a later batch. Results stay independent per "+
					"id — the batch never ANDs or ORs them, and its 200 never turns an unknown into a denial."),
		), "additionalProperties", false, "required", arr("schema_version", "questions")),

		"CapabilityQuestion", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "description", "Correlates this question with its result."),
			"kind", obj("type", "string", "enum", arr("surface", "operation"),
				"description", "`surface` asks whether this registered COLLECTION may be loaded at all in the "+
					"named workspace. It asserts nothing about rows: an authorized empty list is reachable, and "+
					"a not_reachable collection never denies an `operation` on another route. `operation` asks "+
					"whether this exact operation on this exact resource is authorized right now."),
			"operation", obj("type", "string",
				"description", "`METHOD <registered pattern>`, e.g. `GET /v1/m/sessions/channels/administration`. "+
					"It names a route as it is MOUNTED; it is never a resolved URL, and no HTTP call is made for it."),
			"workspace_id", obj("type", "string", "format", "uuid",
				"description", "For a collection: the workspace selector the route declares, corroborated by the "+
					"server against the stored workspace row. For an entity: an assertion COMPARED with the row's "+
					"stored workspace — a mismatch is answered with that route's own concealment and is never "+
					"silently corrected."),
			"selectors", ref("CapabilitySelectors"),
		), "additionalProperties", false, "required", arr("id", "kind", "operation")),

		"CapabilitySelectors", obj("type", "object", "properties", obj(
			"path", obj("type", "object", "additionalProperties", obj("type", "string"),
				"description", "The declared path locator of an entity route (its `{id}`)."),
			"body", obj("type", "object", "additionalProperties", obj("type", "string"),
				"description", "The ONE declared top-level body field an entity route uses to locate its row. It "+
					"is an identification input, not a write payload: no other field of a command is admitted or "+
					"consulted, and nothing is executed."),
		// The two maps stay OPEN because the wire contract says a selector map is a map;
		// what closes them is the per-operation validation, which admits only the keys
		// the REGISTERED route declares. The wrapper object is closed here so a third
		// selector family cannot arrive unnoticed.
		), "additionalProperties", false),

		"CapabilityResults", obj("type", "object", "properties", obj(
			"schema_version", obj("type", "integer", "enum", arr(CapabilitySchemaVersion)),
			"results", obj("type", "array", "items", ref("CapabilityResult")),
		), "additionalProperties", false, "required", arr("schema_version", "results")),

		"CapabilityResult", obj("type", "object", "properties", obj(
			"id", obj("type", "string"),
			"kind", obj("type", "string", "enum", arr("surface", "operation")),
			"state", obj("type", "string",
				"enum", arr("allowed", "denied", "unknown", "undisclosed", "reachable", "not_reachable"),
				"description", "Operations answer `allowed`, `denied` or `unknown`. A registered concealing operation "+
					"instead publishes `undisclosed` for every nonpositive authority outcome: it asserts neither "+
					"denial, absence nor outage. Target-free input/support/step-up rejections remain `unknown`. "+
					"Surfaces answer `reachable`, `not_reachable` or `unknown` and confer no row authority. "+
					"Only a fresh positive with its finite budget may enable an action; no other state is a permit."),
			"code", obj("type", "string",
				"enum", arr("authorized", "admitted", "not_permitted", "not_disclosed",
					"not_supported", "inputs_required", "engine_unready", "evidence_unavailable",
					"step_up_required", "stale"),
				"description", "`not_permitted` is an established non-concealing denial. `not_disclosed` accompanies "+
					"`undisclosed` and carries no negative explanation. `not_supported`, `inputs_required` and "+
					"`step_up_required` may accompany `unknown` only as target-free request gates on a concealing "+
					"operation. Later authority failures, including unusable evidence, are not disclosed there. "+
					"For other projections `engine_unready` and `evidence_unavailable` accompany `unknown`. "+
					"`stale` is the CLIENT's own verdict after expiry or context change; the server never sends it."),
			"observed_at", obj("type", "string", "format", "date-time",
				"description", "For undisclosed, the common batch dispatch marker, not an authority fact. Other results retain their own observation instant."),
			"refresh_after_ms", obj("type", "integer",
				"description", "How long this POSITIVE may be shown, in milliseconds: the minimum of 30000 and "+
					"what REMAINS of the evidence window of every predicate that founds it. It is present ONLY on "+
					"`allowed`/`reachable`, and its ABSENCE on one is itself an instruction — treat that result as "+
					"unknown rather than believing it. Discount the whole request with a MONOTONIC clock, "+
					"including retries of the same question; a late response does not start a fresh window on "+
					"arrival. It is an observation budget, NOT a lease: it grants nothing, and it does not promise "+
					"that a revocation elsewhere will reach you within it. The handler re-authorizes every real "+
					"act and accepts nothing from this response."),
		), "additionalProperties", false, "required", arr("id", "kind", "state", "code", "observed_at")),

		"WhoamiResponse", obj("type", "object", "properties", obj(
			"kind", obj("type", "string", "enum", arr("user", "token")),
			"user_id", obj("type", "string", "format", "uuid"),
			"actor", obj("type", "string"),
			"display_name", obj("type", "string"),
			"email", obj("type", "string", "description", "Signed-in user email; omitted for token principals."),
			"superadmin", obj("type", "boolean"),
			"only_tenant", obj("type", "string",
				"description", "The installation's only organization, for a superadmin that belongs to none: the one a client works in when nobody named another. Absent when the installation has several organizations or their list cannot be read."),
			"password_change_required", obj("type", "boolean",
				"description", "Present and true while the account holds a password someone else typed: every other request answers 403 password_change_required until POST /v1/account/password succeeds."),
			"grants", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"tenant", obj("type", "string"),
				"role", obj("type", "string"),
				"permissions", obj("type", "array", "items", obj("type", "string"),
					"description", "The principal's EFFECTIVE permission set in this tenant, sorted. "+
						"The console answers \"may I?\" by membership of this set. It is the tenant-wide "+
						"RBAC floor over the permissions this binary serves, minus the workspace-confinement "+
						"forbids that hold regardless of target; authored scoped grants/forbids and the "+
						"ABAC deny-overlay are decided per resource and are NOT reflected."),
				// No internal session reference in this string: it is PUBLISHED API
				// documentation, and lint:export scrubs comments but not string values.
				"confined_workspace", obj("type", "string",
					"description", "Present only when this membership is confined to a workspace: "+
						"the principal may act only within it, enforced server-side on every request."),
				"confined_workspace_name", obj("type", "string",
					"description", "The name of the workspace this membership is confined to, read in the "+
						"principal's own tenant. Absent when the membership is not confined or the name cannot be read."),
				"tenant_name", obj("type", "string",
					"description", "The display name of this tenant's organization, read from the principal's "+
						"own tenant (no cross-tenant read). Absent when it cannot be read."),
			), "required", arr("tenant", "role", "permissions"))),
			"session_ttl_seconds", obj("type", "integer", "description", "Session lifetime in seconds at sign-in or refresh (sessions only; fixed by the engine)."),
			"aal", obj("type", "integer", "description", "Authentication assurance level (sessions only)"),
			"amr", obj("type", "array", "items", obj("type", "string"), "description", "Authentication method references (sessions only)"),
			"authentication_configuration", obj("type", "object",
				"description", "Deployment authentication configuration observed for this response. This is not certificate validation or authorization.",
				"properties", obj("piv_configured", obj("type", "boolean",
					"description", "Whether this deployment has configured PIV verifier roots. Does not indicate certificate presence, OCSP status, or assurance level.")),
				"required", arr("piv_configured")),
		), "required", arr("kind", "user_id", "actor", "superadmin")),

		// ── Server info ─────────────────────────────────────────────
		"ServerInfo", obj("type", "object", "properties", obj(
			"sso_providers", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"label", obj("type", "string"), "start_url", obj("type", "string"),
			), "required", arr("label", "start_url"))),
			"build", obj("type", "object", "description", "Running binary's self-reported identity; not a signature attestation. Absent when the embedder supplies none.", "properties", obj(
				"commit", obj("type", "string"), "date", obj("type", "string"), "os", obj("type", "string"), "arch", obj("type", "string")), "required", arr("commit", "date", "os", "arch")),
			"version", obj("type", "string"),
			"engine", obj("type", "string"),
			"setup_required", obj("type", "boolean"),
			"passkey_sign_in", obj("type", "boolean",
				"description", "A person can sign in with a passkey at the address this request came to (POST /v1/auth/webauthn/sign-in). False where that address cannot be a passkey relying party, such as an IP address, and, when the deployment declares its address, where the request's host is not that address's name."),
			"passkey_origin", obj("type", "string",
				"description", "The origin where passkeys work: the deployment's declared address (its console address, or an explicit relying party), else, while the relying party is taken from each request, this machine's own name (its fully qualified name, or its mDNS name <host>.local) at the request's port, when the certificate the server serves names it. The console names it to a person on another of this server's addresses, /setup included. Absent when there is none to name."),
			"backup_key_required", obj("type", "boolean", "description", "Appliance setup requires confirmation that the recovery key was saved separately."),
			"backup_key_path", obj("type", "string", "description", "The appliance's configured recovery-secret file, including an explicit passphrase-file override; absent when DR is unavailable."),
			"edition", obj("type", "string"),
			"roles", obj("type", "array", "items", obj("type", "string", "enum", arr("viewer", "member", "editor", "admin", "owner")),
				"description", "The built-in roles this server gives a person, in rank order. The member role is listed only where the edition gives it; elsewhere assigning it answers 501 role_unavailable."),
			"licensed_edition", obj("type", "string", "enum", arr("community", "engineer", "business", "enterprise"),
				"description", "The edition the live license entitles; community without one. Absent for a product this build does not know. The build edition stays in edition."),
			"placement", obj("type", "object", "description", "Where each placed capability lives: the engine's own table, read by the route gate. A client keeps no copy.",
				"properties", obj(
					"modules", obj("type", "array", "description", "Modules placed above Community, in registration order. Below its edition a module answers 403 edition_required, except GET, HEAD and DELETE when reads_below is true.",
						"items", obj("type", "object", "properties", obj(
							"namespace", obj("type", "string"),
							"edition", obj("type", "string", "enum", arr("engineer", "business", "enterprise"), "description", "The lowest edition that holds the module."),
							"reads_below", obj("type", "boolean", "description", "Stored data stays readable, exportable and removable below the edition."),
							"title", obj("type", "string", "description", "The capability's name in English, as the refusal sentence uses it."),
						), "required", arr("namespace", "edition", "reads_below", "title"))),
					"routes", obj("type", "array", "description", "Routes outside the modules that are placed above Community. The verbs listed are refused below the edition; the others stay open.",
						"items", obj("type", "object", "properties", obj(
							"prefix", obj("type", "string", "description", "The route and every route below it."),
							"methods", obj("type", "array", "items", obj("type", "string")),
							"edition", obj("type", "string", "enum", arr("engineer", "business", "enterprise")),
							"capability", obj("type", "string", "description", "The stable key edition_required carries."),
							"title", obj("type", "string"),
						), "required", arr("prefix", "methods", "edition", "capability", "title"))),
					"open", obj("type", "array", "description", "Routes of a placed module that every edition serves: the verbs listed stay open below the module's edition.",
						"items", obj("type", "object", "properties", obj(
							"prefix", obj("type", "string", "description", "The route and every route below it."),
							"methods", obj("type", "array", "items", obj("type", "string")),
						), "required", arr("prefix", "methods"))),
				), "required", arr("modules", "routes")),
			"tls_pin_sha256", obj("type", "string",
				"description", "The --pin-sha256 value of the certificate this engine serves (base64 SHA-256 of its SubjectPublicKeyInfo). Absent when the engine serves plain HTTP."),
			"ca_fingerprint_sha256", obj("type", "string",
				"description", "SHA-256 fingerprint (colon hex) of the server's own authority that signed the served certificate, to compare with the one the system shows before trusting it. Absent when another authority signed it."),
			"ca_limited_to", obj("type", "array", "items", obj("type", "string"),
				"description", "The names the server's own authority can vouch for, besides localhost and loopback. Absent for an authority from before the limit, which can vouch for any name."),
			"ca_fingerprint_sha1", obj("type", "string",
				"description", "SHA-1 fingerprint (colon hex) of the same authority, for systems that show only SHA-1 (Windows). Absent when another authority signed the served certificate."),
			"modules_not_enabled", obj("type", "array", "items", obj("type", "string")),
			"communication_ready", obj("type", "boolean"),
			"previews_hidden", obj("type", "boolean",
				"description", "A new installation's console navigation lists the first job only; every other page keeps its address. Absent on an installation that existed before."),
			"invite_delivery_unavailable", obj("type", "boolean",
				"description", "The engine cannot mail invitations (OLIVARES_INVITE_MAIL_DESTINATION with a declared console address): onboarding in invite mode answers 409 invite_delivery_unavailable. Absent when invitations are mailed."),
			"document_conversion_unavailable", obj("type", "boolean",
				"description", "Local document conversion is unavailable on this host: attaching a non-image document answers 422 until olivares-documents is installed or Landlock confinement is available. Absent when document conversion is available."),
			"document_conversion_unavailable_code", obj("type", "string", "enum", arr("converter_missing", "confinement_unavailable"),
				"description", "Machine-readable reason why document conversion is unavailable (converter_missing or confinement_unavailable). Carries no host path or installation layout. Absent when available."),
			"license", obj("type", "object", "properties", obj(
				"status", obj("type", "string"),
				"licensee", obj("type", "string"),
				"plan", obj("type", "string"),
				"support_tier", obj("type", "string"),
				"support_profile", obj("type", "string"),
				"expires_at", obj("type", "string", "format", "date-time"),
				"paid_through", obj("type", "string", "format", "date-time"),
				"lease_until", obj("type", "string", "format", "date-time"),
				"grace_until", obj("type", "string", "format", "date-time"),
				"renewed_by", obj("type", "string", "enum", arr("service", "file"),
					"description", "How the next paid term reaches this server: service (renewed by this server with the license service, nothing to do) or file (the next term is a new license file to install before expires_at). Absent when there is nothing to say. Display only."),
			)),
			"protocol_currency", obj("type", "object", "properties", obj(
				"mcp_revision", obj("type", "string"),
				"mcp_revision_status", obj("type", "string"),
				"a2a_version", obj("type", "string"),
				"a2a_security_scheme_enforced", obj("type", "boolean"),
				"agents_md_enforce_available", obj("type", "boolean"),
				"aaif_standards", obj("type", "array", "items", obj("type", "string")),
			)),
			"database_damaged", obj("type", "boolean",
				"description", "The last check of the server's own database file found damage: stop the server, keep a copy of the file and restore the last good backup. Absent otherwise."),
			"jobs_not_running", obj("type", "array",
				"description", "Background jobs this node does not run, and why. Absent when every job runs.",
				"items", obj("type", "object", "properties", obj(
					"job", obj("type", "string", "enum", arr("retention", "legal_hold_archive", "audit_checkpoints", "audit_archive", "directory_synchronization")),
					"reason", obj("type", "string", "enum", arr("no_tenant_inventory", "addon_requires_license", "directory_unavailable")),
				), "required", arr("job", "reason"))),
		), "required", arr("version", "engine", "setup_required")),

		"DatabaseState", obj("type", "object",
			"description", "What the last check of the server's own database file found. The server reads the whole file when it starts and once a day. Absent when it keeps no such file (PostgreSQL).",
			"properties", obj(
				"state", obj("type", "string", "enum", arr(databaseIntact, databaseDamaged, databaseUnchecked),
					"description", "unchecked: the file was not read to its end since the server started, so nothing is known about it."),
				"checked_at", obj("type", "string", "format", "date-time", "description", "When the last check ended; absent while unchecked."),
				"damage", obj("type", "string", "description", "What the check reported. Only on GET /v1/console/health-summary."),
			), "required", arr("state")),

		// ── Public status ───────────────────────────────────────────
		"PublicStatus", obj("type", "object", "properties", obj(
			"status", obj("type", "string", "enum", arr("operational", "not_configured", "degraded", "outage"),
				"description", "Whether this server works. A component with open_incidents is something the server watches, and is not part of it."),
			"version", obj("type", "string"),
			"embedder_kind", obj("type", "string", "enum", arr("semantic", "local-hash")),
			"retrieval_semantic", obj("type", "boolean"),
			"knowledge_status_reason", obj("type", "string"),
			"guard_profile", obj("type", "string", "enum", arr("acl_aware", "public_only")),
			"guard_warning", obj("type", "string"),
			"guard_downgrade_count", obj("type", "integer"),
			"components", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"name", obj("type", "string"),
				"status", obj("type", "string"),
				"embedder_kind", obj("type", "string", "enum", arr("semantic", "local-hash")),
				"retrieval_semantic", obj("type", "boolean"),
				"reason", obj("type", "string"),
				"guard_profile", obj("type", "string", "enum", arr("acl_aware", "public_only")),
				"guard_warning", obj("type", "string"),
				"guard_downgrade_count", obj("type", "integer"),
				"open_incidents", obj("type", "integer", "minimum", 0,
					"description", "The open incidents of what the server watches: the component counts them and names nothing. Absent on the server's own components."),
				"database", ref("DatabaseState"),
			))),
			"updated_at", obj("type", "string", "format", "date-time"),
		)),

		// ── Connector health ────────────────────────────────────────
		"ConnectorHealthResponse", obj("type", "object", "properties", obj(
			"items", obj("type", "array", "items", ref("ConnectorHealth")),
			"summary", ref("ConnectorSummary"),
			"timestamp", obj("type", "string", "format", "date-time"),
		), "required", arr("items", "summary", "timestamp")),

		"ConnectorHealth", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"kind", obj("type", "string"),
			"title", obj("type", "string"),
			"tenant", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("running", "failed", "stopped", "disabled")),
			"source_mode", obj("type", "string", "enum", arr("export", "live")),
			"enabled", obj("type", "boolean"),
			"poll_seconds", obj("type", "integer"),
			"last_polled_at", obj("type", "string", "format", "date-time"),
			"error_count_24h", obj("type", "integer"),
			"avg_latency_ms", obj("type", "integer", "format", "int64"),
			"trend", obj("type", "string"),
			"health_state", obj("type", "string"),
		), "required", arr("name", "kind", "status", "enabled")),

		"ConnectorSummary", obj("type", "object", "properties", obj(
			"total", obj("type", "integer"),
			"running", obj("type", "integer"),
			"failed", obj("type", "integer"),
			"stopped", obj("type", "integer"),
			"disabled", obj("type", "integer"),
		)),

		// ── Console: secrets ────────────────────────────────────────
		"SecretsList", obj("type", "object", "properties", obj(
			"secrets", obj("type", "array", "items", obj("type", "object", "required", arr("name", "kind"), "properties", obj(
				"name", obj("type", "string"),
				"hint", obj("type", "string"),
				"description", obj("type", "string"),
				"created_at", obj("type", "string", "format", "date-time"),
				"updated_at", obj("type", "string", "format", "date-time"),
				"last_used_at", obj("type", "string", "format", "date-time",
					"description", "When the value was last used. Where uses are recorded (Olivares AI Engineer and Olivares AI Business) it is the last recorded use (its first use in a session, the engine's first use of it since it started, or a person reading it back) and is kept across restarts; elsewhere it is the last opening since the engine started. Absent when unknown."),
				"used_by", obj("type", "string", "enum", arr("engine", "person"),
					"description", "What last opened the value: the engine resolving a store: reference, or a person reading it back."),
				"last_used_by_person", obj("type", "string",
					"description", "The id of the person the last recorded use was for; absent for the engine's own use."),
				"last_used_in_session", obj("type", "string",
					"description", "The session the last recorded use was for; absent outside a session."),
				"kind", obj("type", "string", "enum", arr(SecretKindPeopleRead, SecretKindAgentsUse),
					"description", "Which of the two kinds of secret this is: people_read for an item of a personal or shared vault, which its owner or a person granted the vault reads back and no session is given; agents_use for every other secret, which the engine opens for a session, a connector or a provider and nobody reads back."),
			))),
			"sealer_available", obj("type", "boolean"),
			"sealer_remedy", obj("type", "string",
				"description", "Why the sealer is off and what to do, when the server knows: its key is lost. Absent otherwise."),
			"sealer_remedy_key", obj("type", "string",
				"description", "The stable key of sealer_remedy, as an error's remedy_key: secret_store_key_lost."),
		), "required", arr("secrets", "sealer_available")),

		"SecretInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"value", obj("type", "string", "format", "password"),
			"description", obj("type", "string"),
		), "required", arr("name", "value")),

		// The vault's authenticator code: the code and its window, never the seed.
		"VaultCode", obj("type", "object", "properties", obj(
			"code", obj("type", "string", "format", "password"),
			"seconds_left", obj("type", "integer"),
			"period", obj("type", "integer"),
			"digits", obj("type", "integer"),
		), "required", arr("code", "seconds_left", "period", "digits")),

		// A generated password: any option left out keeps its default.
		"PasswordOptions", obj("type", "object", "properties", obj(
			"length", obj("type", "integer", "minimum", 8, "maximum", 128, "default", 20),
			"lower", obj("type", "boolean", "default", true),
			"upper", obj("type", "boolean", "default", true),
			"digits", obj("type", "boolean", "default", true),
			"symbols", obj("type", "boolean", "default", true),
		)),

		// ── Console: setup/health ───────────────────────────────────
		"SetupStatus", obj("type", "object", "properties", obj(
			"completed", obj("type", "boolean"),
			"steps", obj("type", "array", "items", obj("type", "object", "required", arr("id", "completed"), "properties", obj(
				"id", obj("type", "string"),
				"completed", obj("type", "boolean"),
				"applicable", obj("type", "boolean", "description",
					"Present and false ONLY for a step this build or deployment cannot complete. `completed` above is computed over the APPLICABLE steps, so one unwireable step does not report a finished install as unfinished."),
				"reason", obj("type", "string", "description",
					"Why the step is incomplete or not applicable. An incomplete step without a reason is a to-do item with no instructions."),
			))),
		), "required", arr("completed", "steps")),

		"HealthSummary", obj("type", "object", "properties", obj(
			"healthy", obj("type", "boolean"),
			"ready", obj("type", "boolean"),
			"store_engine", obj("type", "string"),
			"database", ref("DatabaseState"),
			"connectors_available", obj("type", "integer", "description",
				"Connector KINDS this build can wire (the catalog). A capability of the binary, not a live fleet: non-zero on a clean install with nothing configured."),
			"connectors_configured", obj("type", "integer", "description",
				"Connector INSTANCES in the durable source roster, enabled or not."),
			"connectors_running", obj("type", "integer", "description",
				"Roster entries whose live status is running (same criterion as the running field of GET /v1/connectors/health)."),
			"connectors_error", obj("type", "integer", "description",
				"ENABLED roster entries that are not carrying data: status failed OR not_wired, plus any status this build does not recognize. Same classification as the failed field of GET /v1/connectors/health and the connectors component of GET /status, so the three cannot disagree."),
			"connectors_measured", obj("type", "boolean", "description",
				"Present and false ONLY when the source roster could not be read. The four connector counters above are then meaningless and must not be shown as measurements: absent means they were measured."),
			"users", obj("type", "integer", "description",
				"Accounts in this deployment. A COUNT unless users_capped is present, in which case it is a lower bound."),
			"users_capped", obj("type", "boolean", "description",
				"Present and true ONLY when the account census hit its paging budget, making `users` a lower bound rather than a count."),
			"sso_configured", obj("type", "boolean"),
			"version", obj("type", "string"),
			"embedder_kind", obj("type", "string", "enum", arr("semantic", "local-hash")),
			"retrieval_semantic", obj("type", "boolean"),
			"knowledge_status_reason", obj("type", "string"),
			"guard_profile", obj("type", "string", "enum", arr("acl_aware", "public_only")),
			"guard_warning", obj("type", "string"),
			"guard_downgrade_count", obj("type", "integer"),
			"guard_public_only_kbs", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"tenant_id", obj("type", "string"),
				"tenant_slug", obj("type", "string"),
				"kb_name", obj("type", "string"),
				"profile", obj("type", "string", "enum", arr("public_only")),
				"reason", obj("type", "string"),
				"updated_by", obj("type", "string"),
			), "required", arr("kb_name", "profile"))),
			"update", ref("UpdateStatus"),
			"automatic_updates", ref("AutomaticUpdates"),
			"installation", obj("type", "object", "description", "The installation's own figures, measured by this process: requests per minute, the share answered without a server error over the measured window, and the events waiting for their handlers.",
				"properties", obj(
					"requests_per_minute", obj("type", "number", "description", "Requests answered per minute, averaged over the last five complete minutes (fewer while the process has run less)."),
					"availability", obj("type", "number", "minimum", 0, "maximum", 1, "description", "Share of the window's requests answered without a server error (5xx), 0 to 1; absent when the window holds none."),
					"window_minutes", obj("type", "integer", "minimum", 0, "description", "How much of the 24-hour window this process has measured, in minutes."),
					"queued_events", obj("type", "integer", "minimum", 0, "description", "Events waiting for their handlers now; absent where the engine has no bus to read."),
				),
				"required", arr("requests_per_minute", "window_minutes")),
			"audit_spool", obj("type", "object", "description", "The audit spool's budget; absent when no budget is declared.",
				"properties", obj(
					"max_bytes", obj("type", "integer", "format", "int64"),
					"used_bytes", obj("type", "integer", "format", "int64"),
					"mode", obj("type", "string", "enum", arr("block", "degrade"),
						"description", "What happens when the budget is met: block refuses governed writes, degrade drops them with declared-gap markers. An unset mode reports block."),
					"engaged", obj("type", "boolean", "description", "The budget is met now: governed writes are being refused (block) or dropped (degrade)."),
					"pending_drop_tenants", obj("type", "integer"),
					"pending_drops", obj("type", "integer", "format", "int64"),
				),
				"required", arr("max_bytes", "used_bytes", "mode", "engaged")),
			"tls_not_after", obj("type", "string", "format", "date-time"),
			"tls_days_left", obj("type", "integer", "format", "int64"),
		), "required", arr("healthy", "ready", "store_engine", "connectors_available", "connectors_configured",
			"connectors_running", "connectors_error", "users", "sso_configured", "version", "retrieval_semantic", "installation")),

		"AutomaticUpdates", obj("type", "object", "description",
			"Whether this server takes Olivares AI releases by itself, read from local files and timers only; the same answer as `olivares doctor`. It never changes healthy or ready.",
			"properties", obj(
				"answer", obj("type", "string", "enum", arr(AutomaticUpdatesYes, AutomaticUpdatesNo, AutomaticUpdatesUnknown), "description",
					"yes: every condition was read and holds; no: something leaves the releases out, which is a valid choice; unknown: a condition could not be read."),
				"reason", obj("type", "string", "description", "What decided the answer, in one or two sentences."),
				"tool", obj("type", "string", "description", "With yes: what installs the releases."),
				"next_run", obj("type", "string", "format", "date-time", "description",
					"With yes: when the tool runs next; the service restarts when it installs a release. Absent when the host does not say."),
				"command", obj("type", "string", "description", "What an administrator runs to change a no or an unknown on this system. The server never runs it."),
			), "required", arr("answer", "reason")),

		"UpdateStatus", obj("type", "object", "properties", obj(
			"enabled", obj("type", "boolean"),
			"available", obj("type", "boolean"),
			"up_to_date", obj("type", "boolean"),
			"channel", obj("type", "string"),
			"current_version", obj("type", "string"),
			"latest_version", obj("type", "string"),
			"security", obj("type", "boolean"),
			"advisories", obj("type", "array", "items", obj("type", "string")),
			"checked_at", obj("type", "string", "format", "date-time"),
			"error", obj("type", "string"),
		), "required", arr("enabled", "available", "up_to_date", "channel", "current_version")),

		"ConsoleExposure", obj("type", "object", "properties", obj(
			"listen", obj("type", "string"), "grpc_listen", obj("type", "string"), "public_url", obj("type", "string"), "saved_public_url", obj("type", "string"), "tls", obj("type", "boolean"), "admin_step_up", obj("type", "string"), "external_reachability", obj("type", "string"), "addresses", obj("type", "array", "items", obj("type", "string")), "managed_public", obj("type", "boolean"))),
		"ConsoleExposureInput", obj("type", "object", "required", []string{"public_url"}, "properties", obj("public_url", obj("type", "string"))),
		"ServerAddress", oas.Overlay(oas.SchemaFor[ServerAddress](), obj("type", "object", "properties", obj(
			"public_url", obj("type", "string", "description", "The address this engine runs on now; empty when none is declared."),
			"saved_public_url", obj("type", "string", "description", "The address saved in the settings, applied at the next start."),
			"set_by_deployment", obj("type", "boolean", "description", "--public-url or OLIVARES_PUBLIC_URL sets the address; a saved one does not apply and saving answers 409 address_set_by_deployment."),
			"admin_step_up", obj("type", "string", "description", "The administrative step-up policy, none while the operator never saved one; saving an address needs a saved totp or passkey (409 exposure_requires_step_up)."),
			"admin_step_up_default", obj("type", "boolean", "description", "Present and true while no policy is saved: every gate answers as none except the administrative actions of release gate J2 (role change, member removal, invitations, the step-up setting), which ask admin_step_up_default_asks of the caller."),
			"admin_step_up_default_asks", obj("type", "string", "enum", arr("none", "passkey"), "description", "Present while no policy is saved: what those administrative actions ask of the caller at this address, passkey for an administrator holding a passkey proven here, none otherwise."),
			"restarting", obj("type", "boolean", "description", "The engine is restarting to serve the saved address."),
			"ca_replaceable", obj("type", "boolean", "description", "The server's own authority does not cover what the server serves (from before the limit to this server's names, not covering the declared address, or not permitting a name in ca_uncovered); POST /v1/server/ca/replace replaces it, at an administrator's request only."),
			"ca_replaced", obj("type", "boolean", "description", "PUT only: saving this address made a new authority for the server, because the one it had did not cover the address. The restart serves it, and every device trusts the server once again from /trust. Absent otherwise."),
			"ca_uncovered", obj("type", "array", "items", obj("type", "string"), "description", "The names and addresses this server serves that its own authority does not permit, so its certificate leaves them out (a new DHCP address, most often). Absent when it permits them all."),
			"ca_rotated_at", obj("type", "string", "format", "date-time", "description", "When the engine replaced its own authority because the server's addresses changed outside the names the old one was limited to; every device has to trust the server again. Absent when that has not happened to the authority served now."),
			"port", obj("type", "integer", "description", "The port the console listens on now."),
			"saved_port", obj("type", "integer", "description", "The port saved in the settings, 0 for the deployment's; applied at the next start."),
			"default_port", obj("type", "integer", "description", "The deployment's port, served when no port is saved: 8443 unless --listen names one."),
			"port_set_by_deployment", obj("type", "boolean", "description", "--listen sets the port, or the engine runs in a container and the port people reach is the one it publishes; a saved one does not apply and saving answers 409 port_set_by_deployment."),
			"port_error", obj("type", "string", "description", "Why this start could not listen on the saved port and serves default_port instead; absent when it serves the saved one."),
			"port_pending", obj("type", "boolean", "description", "Present and true on the Server image while a saved port waits for the next start, when the image labels and opens it before the engine listens there; absent once the console listens on it."),
			"port_apply_on_restart", obj("type", "boolean", "description", "Present and true on the Server image: a saved port is applied at the next start, never while the engine runs.")))),
		"ServerPortInput", obj("type", "object", "required", []string{"port"}, "properties", obj("port", obj("type", "integer", "minimum", 0, "maximum", 65535, "description", "The port to listen on, or 0 for the deployment's."))),
		"ServerCertificate", obj("type", "object", "required", []string{"source", "dns_names", "ip_addresses", "expires_soon", "address", "covers_address", "uploadable", "admin_step_up"}, "properties", obj(
			"source", obj("type", "string", "enum", []string{"own_authority", "uploaded", "deployment", "none"}, "description", "own_authority: the server's own authority signed it; uploaded: an administrator's company certificate; deployment: --tls-cert and --tls-key name it; none: the engine serves plain HTTP."),
			"subject", obj("type", "string"),
			"issuer", obj("type", "string"),
			"dns_names", obj("type", "array", "items", obj("type", "string")),
			"ip_addresses", obj("type", "array", "items", obj("type", "string")),
			"not_before", obj("type", "string", "format", "date-time"),
			"not_after", obj("type", "string", "format", "date-time"),
			"fingerprint_sha256", obj("type", "string", "description", "SHA-256 of the served certificate, colon hex."),
			"expires_soon", obj("type", "boolean", "description", "The certificate expires within 30 days, or has expired."),
			"address", obj("type", "string", "description", "The host the certificate must name: the server address the engine runs on; empty when none is declared."),
			"covers_address", obj("type", "boolean", "description", "The served certificate names the server's address."),
			"uploadable", obj("type", "boolean", "description", "A company certificate may be uploaded (not when --tls-cert and --tls-key name the pair)."),
			"admin_step_up", obj("type", "string", "description", "The administrative step-up policy; changing the certificate needs totp or passkey (409 exposure_requires_step_up)."))),
		"ServerCertificateUpload", obj("type", "object", "required", []string{"certificate_pem", "private_key_pem"}, "properties", obj(
			"certificate_pem", obj("type", "string", "description", "The server's certificate, then the intermediate certificates (and the company's root when it is not a public one), PEM."),
			"private_key_pem", obj("type", "string", "format", "password", "writeOnly", true, "description", "The certificate's private key, PEM, with no passphrase (PKCS#8, PKCS#1 or SEC 1). Never returned."))),
		"ServerACME", obj("type", "object", "required", []string{"enabled", "directory", "token_stored", "providers", "provider_fields", "unavailable_providers", "address", "admin_step_up"}, "properties", obj(
			"enabled", obj("type", "boolean", "description", "Settings are saved: the server obtains a certificate for its address and renews it 30 days before it expires."),
			"directory", obj("type", "string", "description", "The ACME directory; Let's Encrypt's when none was saved."),
			"email", obj("type", "string", "description", "The ACME account's contact address."),
			"provider", obj("type", "string", "description", "The DNS provider that publishes the challenge's TXT record."),
			"token_stored", obj("type", "boolean", "description", "Whether this provider has credentials in the sealed store. Values are never returned."),
			"providers", obj("type", "array", "items", obj("type", "string"), "description", "The DNS providers this server can publish the record through."),
			"provider_fields", obj("type", "array", "items", obj("type", "object", "required", []string{"name", "fields"}, "properties", obj(
				"name", obj("type", "string"),
				"fields", obj("type", "array", "items", obj("type", "object", "required", []string{"name", "secret"}, "properties", obj(
					"name", obj("type", "string"), "secret", obj("type", "boolean"), "optional", obj("type", "boolean"), "file", obj("type", "boolean", "description", "Supply the file contents.")))),
				"alternatives", obj("type", "array", "items", obj("type", "array", "items", obj("type", "string")))))),
			"unavailable_providers", obj("type", "array", "description", "The DNS providers of the pinned ACME client the server does not offer, with why.", "items", obj("type", "object", "required", []string{"name", "reason", "detail", "sources"}, "properties", obj(
				"name", obj("type", "string"),
				"reason", obj("type", "string", "enum", arr("shut_down_upstream", "replaced_upstream", "runs_external_program", "waits_on_standard_input", "keeps_registrations_outside"), "description", "Why the server does not offer it."),
				"detail", obj("type", "string", "description", "The reason in English."),
				"sources", obj("type", "array", "items", obj("type", "string"), "description", "The ACME client's source lines that show the reason, as module@version/path:line.")))),
			"last_attempt_at", obj("type", "string", "format", "date-time"),
			"last_error", obj("type", "string", "description", "Why the last attempt did not issue; empty when it did."),
			"last_issued_at", obj("type", "string", "format", "date-time"),
			"address", obj("type", "string", "description", "The host the certificate names: the server address the engine runs on."),
			"admin_step_up", obj("type", "string", "description", "The administrative step-up policy; a change needs totp or passkey (409 exposure_requires_step_up)."),
			"legacy_token", ref("ACMELegacyToken"))),
		"ACMELegacyToken", obj("type", "object", "required", []string{"name", "stored_at", "nodes", "retire_command"}, "description", "The deployment-wide DNS token that nodes without credentials of their own still read. Never its value.", "properties", obj(
			"name", obj("type", "string", "description", "The sealed record's name."),
			"stored_at", obj("type", "string", "format", "date-time", "description", "When the token was last stored."),
			"nodes", obj("type", "array", "description", "The certificate directories known to read the token that have not saved credentials of their own since.", "items", obj("type", "object", "required", []string{"directory", "address", "since"}, "properties", obj(
				"directory", obj("type", "string", "description", "The certificate directory's identifier."),
				"address", obj("type", "string", "description", "The server address that node obtains its certificate for."),
				"since", obj("type", "string", "format", "date-time", "description", "When the store first saw that node read the token.")))),
			"retire_command", obj("type", "string", "description", "The command that lists these nodes and retires the token."))),
		"ServerACMEInput", obj("type", "object", "required", []string{"email", "provider"}, "properties", obj(
			"fields", obj("type", "object", "additionalProperties", obj("type", "string"), "writeOnly", true, "description", "Complete set of DNS provider fields. Omit to retain credentials for the same provider. Values never appear in responses."),
			"directory", obj("type", "string", "description", "The https URL of the ACME directory; empty is Let's Encrypt's."),
			"email", obj("type", "string", "description", "The ACME account's contact address."),
			"provider", obj("type", "string", "description", "One of the providers GET lists."),
			"token", obj("type", "string", "format", "password", "writeOnly", true, "description", "Cloudflare DNS API token accepted for compatibility. Omit to keep the existing same-provider credentials. Never returned."))),
		"ServerCAReplace", obj("type", "object", "properties", obj(
			"new_authority", obj("type", "boolean", "description", "Make a new authority with a new key, and a new key of the server, also when the authority in use is limited to this server's names. Every device must trust the server again, and a pin on the server's key stops matching. Without it an authority that is limited already answers 409 ca_already_limited."),
			"reason", obj("type", "string", "description", "Why; required with new_authority. The audit record keeps it."))),
		"ServerCAReplaced", obj("type", "object", "properties", obj(
			"restarting", obj("type", "boolean", "description", "The engine is restarting to make a new authority limited to this server's name."))),
		"ConsoleExposureUpdate", obj("type", "object", "properties", obj("public_url", obj("type", "string"), "restart_required", obj("type", "boolean"))),
		"EffectiveConfigResponse", obj("type", "object", "properties", obj(
			"entries", obj("type", "array", "items", ref("EffectiveConfigEntry")),
			"strict_violations", obj("type", "array", "items", obj("type", "string")),
		), "required", arr("entries", "strict_violations")),

		"EffectiveConfigEntry", obj("type", "object", "properties", obj(
			"key", obj("type", "string"),
			"value", obj("type", "string"),
			"redacted", obj("type", "boolean"),
			"source", obj("type", "string", "enum", arr("env", "activation")),
		), "required", arr("key", "value", "redacted", "source")),

		// ── Console: key custody / event bus ─────────────────────────
		"KeyCustody", obj("type", "object", "properties", obj(
			"keys", obj("type", "array", "items", ref("KeyInfo")),
		), "required", arr("keys")),

		"KeyInfo", obj("type", "object", "properties", obj(
			"purpose", obj("type", "string", "enum", arr("audit", "catalog", "policy", "license", "eventing", "sso", "secret-store", "totp", "memory-portability")),
			"algorithm", obj("type", "string"),
			"custody_mode", obj("type", "string", "enum", arr("minted", "byok-env", "byok-file", "cmek")),
			"kek", obj("type", "string", "description", "Non-secret KEK provider and key identifier"),
			"created", obj("type", "string", "description", "RFC3339 creation timestamp; empty when unknown"),
			"public_key", obj("type", "string", "description", "Base64-encoded public verification key"),
			"fingerprint", obj("type", "string", "description", "Full SHA-256 hex for runtime signing keys; embedded license-key display fingerprint for license"),
			"prior_count", obj("type", "integer", "minimum", 0),
			"origin", obj("type", "string", "description", "Embedded license-key origin"),
			"source", obj("type", "string", "enum", arr("env", "file")),
			"present", obj("type", "boolean"),
			"lost", obj("type", "boolean", "description", "Sealer only: the start found its key file empty, cut short or missing while the store keeps values sealed under it, so the sealer is off"),
			"lost_sealed", obj("type", "integer", "minimum", -1, "description", "Sealer only, with lost: how many stored values were sealed under the lost key and cannot be opened; -1 when they could not be counted"),
			"recover", obj("type", "string", "description", "Sealer only, with lost: the command, run on the server with the engine stopped, that starts over with a new key"),
		), "required", arr("purpose")),

		"BusSnapshot", obj("type", "object", "properties", obj(
			"subscribers", obj("type", "array", "items", ref("BusSubscriber")),
			"publish_blocked", obj("type", "integer", "format", "int64", "minimum", 0),
			"dropped", obj("type", "integer", "format", "int64", "minimum", 0),
			"dropped_telemetry", obj("type", "integer", "format", "int64", "minimum", 0),
			"dropped_notify", obj("type", "integer", "format", "int64", "minimum", 0),
			"handler_errors", obj("type", "integer", "format", "int64", "minimum", 0),
			"enqueued", obj("type", "integer", "format", "int64", "minimum", 0),
			"handled", obj("type", "integer", "format", "int64", "minimum", 0),
			"bridge", ref("BusBridge"),
		), "required", arr("subscribers", "publish_blocked", "dropped", "dropped_telemetry", "dropped_notify", "handler_errors", "enqueued", "handled")),

		"BusSubscriber", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"class", obj("type", "string", "enum", arr("enforcement", "state", "telemetry", "notify", "unknown")),
			"depth", obj("type", "integer"),
			"capacity", obj("type", "integer"),
		), "required", arr("name", "class", "depth", "capacity")),

		"BusBridge", obj("type", "object", "properties", obj(
			"connected", obj("type", "boolean"),
			"pending_msgs", obj("type", "integer"),
			"pending_bytes", obj("type", "integer"),
			"dropped", obj("type", "integer", "format", "int64"),
			"publish_errors", obj("type", "integer", "format", "int64", "minimum", 0),
			"decode_errors", obj("type", "integer", "format", "int64", "minimum", 0),
			"gate_skipped", obj("type", "integer", "format", "int64", "minimum", 0),
			"invalid_subject", obj("type", "integer", "format", "int64", "minimum", 0),
		), "required", arr("connected", "pending_msgs", "pending_bytes", "dropped", "publish_errors", "decode_errors", "gate_skipped", "invalid_subject")),

		"EditionSummary", obj("type", "object", "required", arr("edition", "needs"), "properties", obj(
			"edition", obj("type", "string", "enum", arr("community", "engineer", "business", "enterprise")),
			"needs", obj("type", "array", "items", obj("type", "object", "required", arr("edition", "capabilities"), "properties", obj(
				"edition", obj("type", "string", "enum", arr("engineer", "business", "enterprise")),
				"capabilities", obj("type", "array", "items", obj("type", "object", "required", arr("capability", "title"), "properties", obj(
					"capability", obj("type", "string"),
					"title", obj("type", "string"),
				))),
			))),
		)),

		// ── Console: license ────────────────────────────────────────
		"LicenseKeyActivation", obj("type", "object", "description", "This server's activation with a license key. Display only.", "required", arr("edition", "state"), "properties", obj(
			"edition", obj("type", "string", "enum", arr("engineer", "business", "enterprise")),
			"state", obj("type", "string", "enum", arr("active", "unfinished", "stopped"), "description", "active: paid work runs; unfinished: switch pending; stopped: refused by license service, stored data remains readable."),
			"reason", obj("type", "string", "description", "The license service's reason when state is stopped; license_not_in_effect when state is unfinished and the license is expired, removed or replaced, so activating again needs the key."),
			"next_refresh", obj("type", "string", "format", "date-time"),
			"last_refresh", obj("type", "string", "format", "date-time"),
			"refresh_failing", obj("type", "boolean", "description", "True when the last renewal could not reach the license service; local lease keeps running."),
			"command", obj("type", "string", "description", "The one next step while state is unfinished, to run on the server: the same command `olivares license status` prints under edition_switch.command (on a package install, `sudo olivares activate`, which finishes the switch from the stored activation). Absent in the other states."),
		)),
		"EditionSwitchStatus", obj("type", "object", "description", "Live progress of an in-flight or recently completed package or OTA edition switch.", "required", arr("phase"), "properties", obj(
			"phase", obj("type", "string", "enum", arr("idle", "checking", "configuring_channel", "installing", "restarting", "done", "failed")),
			"edition", obj("type", "string"),
			"updated_at", obj("type", "string", "format", "date-time"),
			"message", obj("type", "string"),
			"error_code", obj("type", "string"),
		)),
		"EntitledChannelStatus", obj("type", "object", "description", "An Olivares AI Server entitled package channel that cannot be read or renewed: the package manager skips it, so no Olivares AI update arrives from it while the operating system's updates go on. Display only.", "required", arr("state", "command"), "properties", obj(
			"state", obj("type", "string", "enum", arr("not_renewed", "unreadable"), "description", "not_renewed: the licensing service gave no new download credential. unreadable: the package manager could not read the channel with the credential it holds."),
			"action", obj("type", "string", "enum", arr("retry", "bind", "way_back", "inspect"), "description", "Remediation class derived from the channel state: retry, bind, way_back, or inspect."),
			"since", obj("type", "string", "format", "date-time", "description", "When the channel was first found in this state. Absent when its recorded state could not be read."),
			"checked_at", obj("type", "string", "format", "date-time", "description", "The last check that found it so."),
			"reason", obj("type", "string", "description", "What the licensing service or the package manager answered, on one line, without a credential."),
			"command", obj("type", "string", "description", "The one command to run on the server."),
			"then", obj("type", "string", "description", "What the command does, or what happens without it."),
		)),
		"LicenseKeyActivationResult", obj("type", "object", "required", arr("result", "message", "finished"), "properties", obj(
			"result", obj("type", "string", "enum", arr("activated", "invalid_key", "in_use", "transfer_limit", "unreachable")),
			"message", obj("type", "string", "description", "Human-readable result summary."),
			"edition", obj("type", "string", "enum", arr("engineer", "business", "enterprise")),
			"finished", obj("type", "boolean", "description", "True when this build already runs the activated edition."),
			"switching", obj("type", "boolean", "description", "True when a 1-click edition switch has started in the background."),
			"edition_switch_available", obj("type", "boolean", "description", "True when 1-click edition switching is available on this server."),
			"command", obj("type", "string", "description", "Fallback command when 1-click switch is unavailable."),
			"error_code", obj("type", "string", "description", "Structured error code such as ota_volume_noexec."),
			"license", ref("LicenseStatus"),
		)),
		"LicenseStatus", obj("type", "object", "description", "The licence answer carries no count of people. Deprecated: seat_limit, seat_limited, active_users and active_users_capped were counts of people; they are no longer sent, and an absent seat_limited reads as no limit. max_users is not part of the answer.", "properties", obj( //nolint:misspell // published description recorded by the userspace compatibility classification
			"edition", obj("type", "string",
				"description", "The build edition, set by how the binary was built and independent of the license: what a license change without a restart cannot change."),
			"hot_apply", obj("type", "boolean", "description", "This engine applies a license change without a restart."),
			"status", obj("type", "string", "description", "The license lifecycle; none without a license."),
			"source", obj("type", "string", "description", "Where the license was read from; none without a license."),
			"source_path", obj("type", "string", "description", "The file the license was read from, when it came from a file."),
			"managed_externally", obj("type", "boolean",
				"description", "A boot override (--license, OLIVARES_LICENSE or OLIVARES_LICENSE_PATH) outranks the data-dir file, so installing and removing a license here is refused: it is managed where the override is."),
			"features", obj("type", "array", "items", obj("type", "string"), "description", "The capabilities the license attests."),
			"issued_at", obj("type", "string", "format", "date-time"),
			"renewal_diagnostic", obj("type", "string", "description", "Credential renewal failure and recovery action; absent without a failure. Contains no credential or transport details and grants no rights."),
			"valid", obj("type", "boolean", "description", "Not sent by this engine; status says whether the license is valid."),
			"license_fingerprint", obj("type", "string", "pattern", "^[0-9a-f]{64}$", "description", "SHA256 of the verified signed licence source after Go strings.TrimSpace removes leading and trailing whitespace. Interior bytes are unchanged; no payload decoding or reserialization. Omitted for absent or unverified material. Not an issuer-key fingerprint."), //nolint:misspell // published description recorded by the userspace compatibility classification
			"licensee", obj("type", "string"),
			"plan", obj("type", "string"),
			"support_tier", obj("type", "string"),
			"support_profile", obj("type", "string", "description", "Signed v3 product profile; separate from the legacy support relationship. Display only."),
			"licensed_edition", obj("type", "string", "enum", arr("community", "engineer", "business", "enterprise"),
				"description", "The edition the live license entitles; community without one. Absent for a product this build does not know. The build edition stays in edition."),
			"license_edition", obj("type", "string", "enum", arr("engineer", "business", "enterprise"),
				"description", "The edition the installed license names, whatever its status: business for an Olivares AI Business license that expired, while licensed_edition, what it entitles now, is community. Absent without a license that verifies and for a product this build does not know."),
			"addons", obj("type", "array",
				"items", obj("type", "string", "enum", arr("regulated", "ai-runtime-security", "compliance-packs", "identity-scale")),
				"description", "The business capability families the license holds as add-on grants that still run, in the canon's order. Present only while the license status is valid, and a grant counts only until its own end: absent for an expired license, for a family whose line ended, for a base line alone and for a flat license (its feature tags are informational, never a grant). A Community build stays Community whatever it says: the families run in the Olivares AI Business build. Display only."),
			"paid_through", obj("type", "string", "format", "date-time"),
			"lease_until", obj("type", "string", "format", "date-time"),
			"grace_until", obj("type", "string", "format", "date-time", "description", "Issuer-attested post-term boundary; absent means no additional grace."),
			"activation", obj("type", "string", "enum", arr("not_activated"),
				"description", "not_activated when the license is valid but opens its edition only on the server it is activated on, and this server holds no activation for it; activation_command is then the command that activates it. Absent otherwise."),
			"activation_command", obj("type", "string",
				"description", "The command that activates the license on this server. Present only with activation."),
			"renewal", obj("type", "string", "enum", arr("failing", "refused", "not_renewed"),
				"description", "State of the instance lease of a license activated on this server, Olivares AI Business and Olivares AI Engineer builds only. failing: a renewal failed and the lease is still running. refused: the license service answered and refused the renewal. not_renewed: the lease ended without a renewal, and the edition is refused with license_not_renewed. Absent when renewals succeed, and always absent in Community."),
			"renewal_warning", obj("type", "string",
				"description", "The sentence to show for renewal, with the hours left while it is failing. Present with renewal."),
			"instance_lease_until", obj("type", "string", "format", "date-time",
				"description", "When the instance lease ends (failing, and refused while it runs) or ended (not_renewed). Present with renewal when a lease end is known."),
			"renewed_by", obj("type", "string", "enum", arr("service", "file"),
				"description", "How the next paid term of a valid license reaches this server. service: this server renews the license itself with the license service, so a renewal needs no new file, reinstall or restart. file: nothing on this server renews it, so the installed license ends at expires_at and the next term is a new license file to install before then. Absent when there is nothing to say (no valid term, or a license that opens its edition only once activated here and is not). Display only."),
			"renewal_note", obj("type", "string",
				"description", "The sentence olivares license status prints for renewed_by. Present with renewed_by."),
			"active_on_this_server", obj("type", "boolean",
				"description", "true while an instance lease of the valid license runs on this server, Olivares AI Business and Olivares AI Engineer builds only. A license is active on one server at a time; nothing in this answer counts servers or instances. Absent offline, in Community, and once the lease ended. Display only."),
			"expires_at", obj("type", "string", "format", "date-time"),
			"holder", obj("type", "string", "description", "Not sent by this engine; licensee names whom the license was issued to."),
			"key_activation", ref("LicenseKeyActivation"),
			"edition_switch_status", ref("EditionSwitchStatus"),
			"edition_switch_available", obj("type", "boolean", "description", "True when 1-click edition switching is active on this server."),
			"entitled_channel", ref("EntitledChannelStatus"),
		), "required", arr("edition", "hot_apply", "status", "source", "managed_externally")),

		// ── Console: connectors ─────────────────────────────────────
		"ConnectorInfo", obj("type", "object", "properties", obj(
			"kind", obj("type", "string"),
			"title", obj("type", "string"),
			"description", obj("type", "string"),
			"transport", obj("type", "string"),
			"fields_known", obj("type", "boolean"),
			"class", obj("type", "string", "enum", arr("document"), "description", "document for a knowledge document source; absent for an observation source."),
			"hosting", obj("type", "string", "enum", arr("self_hosted", "vendor_hosted", "unknown"),
				"description", "Where the observed system runs, DERIVED from the connector's own declared endpoint defaults: self_hosted (its default endpoint is on the loopback host — the operator runs it), vendor_hosted (a routable vendor URL), or unknown (it declares no endpoint, or it is an out-of-process plugin the host cannot introspect). unknown is a real third answer and is never a synonym for vendor_hosted."),
			"fields", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"key", obj("type", "string"),
				"type", obj("type", "string", "enum", arr("string", "int", "bool", "duration")),
				"required", obj("type", "boolean"),
				"secret", obj("type", "boolean"),
				"default", obj("type", "string"),
				"description", obj("type", "string"),
			), "required", arr("key", "type", "required", "secret"))),
		), "required", arr("kind", "transport", "fields_known", "hosting")),

		"ConnectorOnboardInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"kind", obj("type", "string"),
			"tenant", obj("type", "string"),
			"poll_seconds", obj("type", "integer"),
			"enabled", obj("type", "boolean"),
			"config", obj("type", "object", "additionalProperties", obj("type", "string")),
			"secrets", obj("type", "object", "additionalProperties", obj("type", "string")),
		), "required", arr("name", "kind", "tenant")),

		"ConnectorApplyResult", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"action", obj("type", "string", "enum", arr("added", "rotated", "removed", "disabled", "unchanged")),
			"persisted", obj("type", "boolean"),
			"applied", obj("type", "boolean"),
			"note", obj("type", "string"),
		), "required", arr("name", "action", "persisted", "applied")),

		// ── Console: notification destinations ──────────────────────
		"NotifyDestinationInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"kind", obj("type", "string", "enum", arr("slack", "teams", "webhook", "email", "twilio"),
				"description", "Required to save. On a test, blank means the stored destination's kind."),
			"webhook_url", obj("type", "string", "format", "password",
				"description", "The Slack or Teams incoming-webhook URL (the webhook_url setting). Sealed on save and never returned. Blank keeps the stored value."),
			"settings", obj("type", "object", "additionalProperties", obj("type", "string"),
				"description", "The kind's settings, as listed in kinds[].fields. Values are typed, never secret references. A secret setting is sealed on save and never returned; left blank it keeps the stored value, and when the destination's address (url, smtp_host) changes every stored secret must be given again. Any other setting left out is cleared."),
			"tenants", obj("type", "array", "items", obj("type", "string"),
				"description", "The tenants that may address the destination, as the operator file's tenants list: a list, those tenants; an empty list, none. Left out on a new destination it is every tenant's; left out on an update it keeps the stored scope. A malformed tenant id is refused. Ignored by a test send."),
			"all_tenants", obj("type", "boolean",
				"description", "true makes the destination every tenant's, the explicit way to widen a scoped one. Refused beside tenants."),
		), "required", arr("name")),

		"NotifyDestination", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"kind", obj("type", "string"),
			"source", obj("type", "string", "enum", arr("console", "file")),
			"live", obj("type", "boolean"),
			"webhook_host", obj("type", "string", "description", "The non-secret host the destination sends to: the webhook host or the SMTP server."),
			"tenants", obj("type", "array", "items", obj("type", "string"),
				"description", "The tenants that may address the destination. Absent, every tenant; an empty list, none."),
		), "required", arr("name", "kind", "source", "live")),

		"NotifyDestinationList", obj("type", "object", "properties", obj(
			"destinations", obj("type", "array", "items", ref("NotifyDestination")),
			"kinds", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"kind", obj("type", "string"),
				"title", obj("type", "string"),
				"fields", obj("type", "array", "description", "The settings of this kind.", "items", obj("type", "object", "properties", obj(
					"key", obj("type", "string"),
					"secret", obj("type", "boolean", "description", "Sealed on save and never returned."),
					"required", obj("type", "boolean"),
					"description", obj("type", "string"),
				), "required", arr("key", "secret", "required"))),
			), "required", arr("kind", "title", "fields"))),
			"sealer_available", obj("type", "boolean"),
		), "required", arr("destinations", "kinds", "sealer_available")),

		// ── Console: sources ────────────────────────────────────────
		"SourceRosterInput", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"kind", obj("type", "string"),
			"tenant", obj("type", "string"),
			"poll_seconds", obj("type", "integer"),
			"enabled", obj("type", "boolean"),
			"config", obj("type", "object", "additionalProperties", obj("type", "string")),
		), "required", arr("name", "tenant")),

		"SourceRosterEntry", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"kind", obj("type", "string"),
			"tenant", obj("type", "string"),
			"poll_seconds", obj("type", "integer"),
			"enabled", obj("type", "boolean"),
			"config", obj("type", "object", "additionalProperties", obj("type", "string")),
			"plugin", obj("type", "object", "description", "The out-of-process connector this source runs, with the digest and signed bundle it is verified against; absent for a connector built in.",
				"properties", obj(
					"path", obj("type", "string"),
					"sha256", obj("type", "string"),
					"bundle", obj("type", "string"),
					"predicate_types", obj("type", "array", "items", obj("type", "string")),
				), "required", arr("path", "sha256", "bundle")),
			"status", obj("type", "string"),
			"source_mode", obj("type", "string", "enum", arr("export", "live")),
			"id", obj("type", "string", "description", "The row's persistent id: it survives a rename and differs after a delete and a new create; what a source-to-profile binding names. Absent from an engine that predates it."),
			"applied_revision", obj("type", "integer", "format", "int64",
				"description", "The revision of this row this node's reconciler applied, the source_revision a binding on this node names; absent while the node has not applied it."),
			// The connector serving this source, reported BESIDE its name. Two
			// sources of one kind share it and differ in name; it is absent until
			// the source is wired (a plugin self-describes only once launched), and
			// it is read-only — observed from the running connector, never authored.
			"component", obj("type", "string", "readOnly", true),
		), "required", arr("name", "tenant", "enabled", "status", "source_mode")),

		"SourceApplyResult", obj("type", "object", "properties", obj(
			"name", obj("type", "string"),
			"action", obj("type", "string", "enum", arr("added", "rotated", "removed", "disabled", "unchanged")),
			"persisted", obj("type", "boolean"),
			"applied", obj("type", "boolean"),
			"note", obj("type", "string"),
		), "required", arr("name", "action", "persisted", "applied")),

		// ── Console: SSO ────────────────────────────────────────────
		// BOTH OF THESE WERE FICTION (corrected 2026-08-06), on two STABLE paths.
		//
		// The response schema published ten properties — enabled, issuer, client_id, tenant,
		// auto_provision, enforce, enforce_mfa, default_role — against a handler that returns
		// twenty-nine entirely different ones (ssoConfigDTO, handlers_sso_config.go:28-87).
		// The input schema was worse: it declared issuer, client_id and tenant REQUIRED while
		// the decoder rejects unknown fields and wants oidc_issuer / oidc_client_id /
		// oidc_client_secret. Only `protocol` and `enabled` survived by name, so a payload
		// built from the published contract answers 400 "invalid JSON body" — measured.
		//
		// A customer generating an SDK from our stable contract could therefore neither READ
		// nor WRITE the SSO configuration: the published SSO surface described an API that
		// does not exist. Replacing it is not a breaking change — no conforming client can be
		// working today, because none can get past the decoder.
		//
		// TestPublishedSSOSchemasMatchTheGoShapes derives both property sets from the structs
		// by reflection, so the two sides cannot drift apart again by editing one of them.
		// Formats and enums stay hand-written and are NOT pinned by that test: they are
		// editorial, and the failure this closes is a name no decoder accepts.
		"SSOConfig", obj("type", "object", "properties", obj(
			"assurance_mapping", ref("FederationAssuranceMappingView"),
			"display_name", obj("type", "string", "maxLength", 80),
			"configured", obj("type", "boolean"),
			"provider_available", obj("type", "boolean"),
			"protocol", obj("type", "string", "enum", arr("oidc", "saml")),
			"status", obj("type", "string"),
			"redirect_uri", obj("type", "string", "format", "uri"),
			"backchannel_logout_uri", obj("type", "string", "format", "uri"),
			"target_tenant", obj("type", "string"),
			"alias", obj("type", "string"),
			"oidc_issuer", obj("type", "string", "format", "uri"),
			"oidc_client_id", obj("type", "string"),
			// The secret is never returned: the read side carries a HINT, and naming it
			// `_hint` in the contract is part of the guarantee, not a detail.
			"oidc_client_secret_hint", obj("type", "string"),
			"saml_metadata_url", obj("type", "string", "format", "uri"),
			"saml_entity_id", obj("type", "string"),
			"saml_acs_url", obj("type", "string", "format", "uri"),
			"saml_idp_sso_url", obj("type", "string", "format", "uri"),
			"saml_email_attr", obj("type", "string"),
			"saml_sp_cert_pem", obj("type", "string"),
			"saml_sp_key_hint", obj("type", "string"),
			"saml_sp_sign_cert_pem", obj("type", "string"),
			"saml_sp_sign_key_hint", obj("type", "string"),
			"require_sso", obj("type", "boolean"),
			"network_allowlist", obj("type", "array", "items", obj("type", "string")),
			"enforced_by", obj("type", "string"),
			"oidc_groups_claim", obj("type", "string"),
			"saml_groups_attr", obj("type", "string"),
			"scim_authoritative", obj("type", "boolean"),
			"groups_mapped_by", obj("type", "string"),
			"claimed_domains", obj("type", "array", "items", obj("type", "string")),
			"routed_by", obj("type", "string"),
			"sign_in_tested", obj("type", "boolean", "description", "Whether somebody has signed in through this provider at its current settings; until then it backs no require-SSO."),
			"updated_at", obj("type", "string", "format", "date-time"),
		), "required", arr("configured", "provider_available", "redirect_uri", "require_sso", "network_allowlist", "enforced_by",
			"scim_authoritative", "groups_mapped_by", "claimed_domains", "routed_by", "sign_in_tested")),

		"SSOClaimsList", obj("type", "object", "properties", obj(
			"claims", obj("type", "array", "items", ref("SSOClaimsEntry")),
		), "required", arr("claims")),
		"SSOClaimsEntry", obj("type", "object", "properties", obj(
			"alias", obj("type", "string"),
			"display_name", obj("type", "string"),
			"claims", ref("SSOClaims"),
			"mapping", obj("type", "array", "items", ref("SSOClaimsGroup"),
				"description", "For an organization's provider: what each asserted group gives through the group mapper sign-in uses. Absent for a deployment-wide provider."),
		), "required", arr("alias", "claims")),
		"SSOClaimsGroup", obj("type", "object", "properties", obj(
			"group", obj("type", "string", "description", "The group as the provider asserted it."),
			"group_ids", obj("type", "array", "items", obj("type", "string"), "description", "Every organization group it matches."),
			"mapped_role", obj("type", "string", "description", "The highest role those groups map to; absent when none maps one."),
		), "required", arr("group", "group_ids")),
		"SSOClaims", obj("type", "object", "properties", obj(
			"at", obj("type", "string", "format", "date-time"),
			"outcome", obj("type", "string", "enum", arr("signed_in", "refused")),
			"refusal", obj("type", "string", "description", "The API code the person was answered with, when the sign-in was refused."),
			"protocol", obj("type", "string"),
			"issuer", obj("type", "string"),
			"subject", obj("type", "string"),
			"email", obj("type", "string"),
			"email_verified", obj("type", "boolean"),
			"display_name", obj("type", "string"),
			"groups", obj("type", "array", "items", obj("type", "string")),
			"groups_read", obj("type", "boolean"),
			"groups_indeterminate", obj("type", "boolean"),
			"groups_truncated", obj("type", "boolean", "description", "More groups were asserted than the 200 kept."),
			"aal", obj("type", "integer"),
		), "required", arr("at", "outcome", "email_verified", "groups_read", "aal")),

		"SSOConfigInput", obj("type", "object", "properties", obj(
			"assurance_mapping", ref("FederationAssuranceMapping"),
			"display_name", obj("type", "string", "maxLength", 80),
			"protocol", obj("type", "string", "enum", arr("oidc", "saml")),
			"enabled", obj("type", "boolean"),
			"oidc_issuer", obj("type", "string", "format", "uri"),
			"oidc_client_id", obj("type", "string"),
			// A BLANK secret keeps the sealed value already stored, which is why it is not
			// required: making it required would force re-entering the secret to edit a
			// group claim.
			"oidc_client_secret", obj("type", "string", "format", "password"),
			"saml_metadata_url", obj("type", "string", "format", "uri"),
			"saml_entity_id", obj("type", "string"),
			"saml_acs_url", obj("type", "string", "format", "uri"),
			"saml_idp_sso_url", obj("type", "string", "format", "uri"),
			"saml_email_attr", obj("type", "string"),
			"saml_sp_cert_pem", obj("type", "string"),
			"saml_sp_key_pem", obj("type", "string", "format", "password"),
			"saml_sp_sign_cert_pem", obj("type", "string"),
			"saml_sp_sign_key_pem", obj("type", "string", "format", "password"),
			"require_sso", obj("type", "boolean"),
			"network_allowlist", obj("type", "array", "items", obj("type", "string")),
			"oidc_groups_claim", obj("type", "string"),
			"saml_groups_attr", obj("type", "string"),
			"scim_authoritative", obj("type", "boolean"),
			"claimed_domains", obj("type", "array", "items", obj("type", "string")),
			// `protocol` alone: everything else is validated per protocol by the handler, and
			// a document that demands more than the server does is the same class of lie as
			// one that demands different names.
		), "required", arr("protocol")),

		// ── Effective rights ──────────────────────────────────
		"EffectiveRights", obj("type", "object", "properties", obj(
			"subject", ref("EffectiveRightsRef"),
			"node", ref("EffectiveRightsRef"),
			"assurance", obj("type", "integer", "description", "The authenticator assurance level the subject was evaluated at."),
			"membership_as_of", obj("type", "string", "format", "date-time", "description", "How old the directory data of the subject is: when the directory last answered for the subject where a directory module holds it, otherwise the oldest update timestamp of the directory group and membership rows used for this subject; absent without directory data."),
			"path", obj("type", "array", "items", ref("EffectiveRightsStep"),
				"description", "The node's container lineage, outermost first."),
			"rights", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"name", obj("type", "string"),
				"state", obj("type", "string", "description", "The right's decision state as the engine reports it."),
				"because", obj("type", "array", "items", ref("EffectiveRightsGrant"), "description", "The determining grants, when the right is held by policy."),
				"removed_by", obj("type", "array", "items", ref("EffectiveRightsRemoval"), "description", "The inheritance filter or forbid that removed the right."),
			), "required", arr("name", "state"))),
		), "required", arr("subject", "node", "assurance", "path", "rights")),
		"EffectiveRightsRef", obj("type", "object", "properties", obj(
			"kind", obj("type", "string"),
			"id", obj("type", "string"),
		), "required", arr("kind", "id")),
		"EffectiveRightsStep", obj("type", "object", "properties", obj(
			"kind", obj("type", "string"),
			"ref", obj("type", "string"),
			"workspace", obj("type", "string", "description", "Set only on an agent group that lives in a different workspace than the node."),
		), "required", arr("kind", "ref")),
		"EffectiveRightsGrant", obj("type", "object", "properties", obj(
			"grant_id", obj("type", "string", "description", "The stored scoped-grant row, when this grant came from one."),
			"policy_id", obj("type", "string", "description", "The determining Cedar policy, for a free-form grant without a scoped-grant row."),
			"node", ref("EffectiveRightsStep"),
			"subject", ref("EffectiveRightsSubject"),
		), "required", arr("node", "subject")),
		"EffectiveRightsSubject", obj("type", "object", "properties", obj(
			"kind", obj("type", "string"),
			"ref", obj("type", "string"),
			"chain", obj("type", "array", "items", ref("EffectiveRightsStep"), "description", "The user followed by the direct and ancestor directory groups that reached the matched group."),
		), "required", arr("kind", "ref")),
		"EffectiveRightsRemoval", obj("type", "object", "properties", obj(
			"kind", obj("type", "string", "description", "irf for an inherited-rights filter, or forbid for an authored forbid."),
			"id", obj("type", "string", "description", "The filter row or forbid policy that removed the right."),
			"node", ref("EffectiveRightsStep"),
		), "required", arr("kind")),

		// ── WebAuthn credentials (panel) ────────────────────────
		"WebAuthnCeremonyOptions", obj("type", "object", "properties", obj(
			"publicKey", obj("type", "object",
				"description", "The WebAuthn ceremony's PublicKeyCredential options (creation or assertion), serialized as the browser API expects."),
		), "required", arr("publicKey")),
		"WebAuthnCredentialInput", obj("type", "object", "properties", obj(
			"credential", obj("type", "object", "description", "The browser's encoded ceremony response."),
			"name", obj("type", "string", "description", "Optional user-supplied display name for the credential."),
		), "required", arr("credential")),
		"WebAuthnCredential", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"name", obj("type", "string"),
			"created_at", obj("type", "string", "format", "date-time"),
			"backup_eligible", obj("type", "boolean", "description", "Present when the credential's flags declare it; never any key material."),
		), "required", arr("id", "name", "created_at")),

		// ── PIV smart-card status ───────────────────────────────────
		"PIVStatus", obj("type", "object", "properties", obj(
			"presented", obj("type", "boolean"),
			"subject", obj("type", "string", "description", "The certificate's subject DN."),
			"issuer", obj("type", "string", "description", "The certificate's issuer DN."),
			"mapped_role", obj("type", "string", "description", "The role the certificate maps to."),
			"ocsp", obj("type", "string", "enum", arr("good", "revoked", "unknown")),
			"not_after", obj("type", "string", "format", "date-time"),
		), "required", arr("presented")),

		// ── Agent groups (S256) ─────────────────────────────────────
		"AgentGroup", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"tenant_id", obj("type", "string", "format", "uuid"),
			"workspace_id", obj("type", "string", "format", "uuid", "description", "The group's workspace scope; absent when tenant-wide."),
			"name", obj("type", "string"),
			"slug", obj("type", "string", "description", "The stable scope handle ([a-z0-9][a-z0-9-]*, max 63)."),
			"description", obj("type", "string"),
			"status", obj("type", "string", "enum", arr("active", "inactive")),
			"metadata", obj("type", "object", "additionalProperties", true),
			"created_at", obj("type", "string", "format", "date-time"),
			"updated_at", obj("type", "string", "format", "date-time"),
			"version", obj("type", "integer", "format", "int64"),
		), "required", arr("id", "tenant_id", "name", "slug", "status", "created_at", "updated_at", "version")),
		"AgentGroupInput", obj("type", "object", "additionalProperties", false,
			"properties", obj(
				"workspace_id", obj("type", "string", "format", "uuid"),
				"name", obj("type", "string", "minLength", 1),
				"slug", obj("type", "string", "pattern", "^[a-z0-9][a-z0-9-]*$", "maxLength", 63),
				"description", obj("type", "string"),
				"status", obj("type", "string", "enum", arr("active", "inactive")),
				"metadata", obj("type", "object", "additionalProperties", true),
			), "required", arr("name", "slug")),
		"AgentGroupPatch", obj("type", "object", "description",
			"Partial update: every field is a pointer, so an omitted field is left untouched (slug is immutable). "+
				"A set workspace_id re-scopes the group; an explicit empty string clears the scope back to tenant-wide.",
			"properties", obj(
				"name", obj("type", "string"),
				"description", obj("type", "string"),
				"status", obj("type", "string", "enum", arr("active", "inactive")),
				"metadata", obj("type", "object", "additionalProperties", true),
				"workspace_id", obj("type", "string"),
			)),
		"AgentGroupMember", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid", "description", "The membership row's id."),
			"group_id", obj("type", "string", "format", "uuid"),
			"agent_id", obj("type", "string", "format", "uuid"),
		), "required", arr("id", "group_id", "agent_id")),

		// ── Directory groups (IdP-provisioned) ──────────────────────
		"DirectoryGroup", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"display_name", obj("type", "string"),
			"external_id", obj("type", "string", "description", "The group's id in the provisioning IdP."),
			"provisioned_by", obj("type", "string"),
			"mapped_role", obj("type", "string", "description", "The role the group's members are elevated to; empty when unmapped."),
			"parent_group_id", obj("type", "string", "description", "The parent group's id; empty when the group is top-level."),
			"workspace_id", obj("type", "string", "description", "The workspace where the group is placed; empty when unplaced or concealed from a workspace-confined caller."),
			"members", obj("type", "integer", "description", "The group's member count."),
			"member_ids", obj("type", "array", "items", obj("type", "string", "format", "uuid"),
				"description", "The ids of the group's members; empty for a workspace-confined caller."),
		), "required", arr("id", "display_name", "mapped_role", "parent_group_id", "workspace_id", "members")),

		// ── Invitations and onboarding ──────────────────────────────
		"Invite", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"email", obj("type", "string", "format", "email"),
			"tenant", obj("type", "string"),
			"role", obj("type", "string"),
			"expires_at", obj("type", "string", "format", "date-time"),
			"created_at", obj("type", "string", "format", "date-time"),
		), "required", arr("id", "email", "tenant", "role", "expires_at", "created_at")),
		"OnboardInput", obj("type", "object", "additionalProperties", false,
			"properties", obj(
				"email", obj("type", "string", "format", "email"),
				"display_name", obj("type", "string"),
				"role", obj("type", "string"),
				"mode", obj("type", "string", "enum", arr("password", "invite"),
					"description", "password: the admin sets the initial password. invite: email a single-use token. Empty defaults to password."),
				"password", obj("type", "string", "format", "password", "writeOnly", true),
				"delivery", obj("type", "string", "enum", arr("link"),
					"description", "With mode invite: link returns the invitation's token once in the response, for a link shown on the screen, instead of mailing it. Empty mails it."),
			), "required", arr("email")),
		"OnboardResult", obj("type", "object", "properties", obj(
			"user", ref("User"),
			"created", obj("type", "boolean", "description", "false when an existing account was reused."),
			"membership", ref("Membership"),
			// Present only for mode=invite.
			"invite", ref("InviteHandle"),
		), "required", arr("user", "created", "membership")),

		// A membership as a grant answers it (POST /v1/memberships, POST /v1/onboard).
		"Membership", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"user_id", obj("type", "string", "format", "uuid"),
			"tenant", obj("type", "string"),
			"role", obj("type", "string"),
			"workspace_id", obj("type", "string", "format", "uuid",
				"description", "The workspace the membership is confined to; absent for a tenant-wide one."),
		), "required", arr("id", "user_id", "tenant", "role")),

		// An invitation as its creator sees it once (POST /v1/onboard with mode=invite,
		// POST /v1/invites/{id}/resend): its id, its end and how its token left.
		"InviteHandle", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "format", "uuid"),
			"expires_at", obj("type", "string", "format", "date-time"),
			"delivery", obj("type", "string", "enum", arr("sent", "failed", "link"),
				"description", "sent or failed: whether the invitation email left the engine. link: the token is in this response, once."),
			"token", obj("type", "string", "description", "The invitation's single-use token, present only with delivery link. Shown once; never listed, logged or audited."),
		), "required", arr("id", "expires_at", "delivery")),

		// ── Workspace summary and contents ──────────────────────────
		"WorkspaceSummary", obj("type", "object", "properties", obj(
			"workspace_id", obj("type", "string", "format", "uuid"),
			"name", obj("type", "string"),
			"slug", obj("type", "string"),
			"is_default", obj("type", "boolean"),
			"agent_count", obj("type", "integer"),
			"session_count", obj("type", "integer"),
			"resource_count", obj("type", "integer"),
			"group_count", obj("type", "integer"),
			"agent_count_capped", obj("type", "boolean", "description", "The matching count is a FLOOR (at least N), never a total."),
			"session_count_capped", obj("type", "boolean"),
			"resource_count_capped", obj("type", "boolean"),
			"group_count_capped", obj("type", "boolean"),
		), "required", arr("workspace_id", "name", "slug", "is_default",
			"agent_count", "session_count", "resource_count", "group_count",
			"agent_count_capped", "session_count_capped", "resource_count_capped", "group_count_capped")),
		"WorkspaceContents", obj("type", "object", "properties", obj(
			"workspace_id", obj("type", "string", "format", "uuid"),
			"kinds", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"kind", obj("type", "string"),
				"count", obj("type", "integer"),
				"capped", obj("type", "boolean", "description", "Count is a floor (\"at least Count\"), never a total."),
			), "required", arr("kind", "count", "capped"))),
		), "required", arr("workspace_id", "kinds")),

		// ── Source roster live reload and git-host content diff ─────
		"SourceReloadReport", obj("type", "object", "properties", obj(
			"added", obj("type", "array", "items", obj("type", "string")),
			"removed", obj("type", "array", "items", obj("type", "string")),
			"rotated", obj("type", "array", "items", obj("type", "string")),
			"unchanged", obj("type", "integer"),
			"rejected", obj("type", "array", "items", obj("type", "object",
				"description", "One source the reconciler could not apply, with the reason.",
				"properties", obj("name", obj("type", "string"), "reason", obj("type", "string")),
				"required", arr("name", "reason"))),
			"requires_restart", obj("type", "array", "items", obj("type", "string"),
				"description", "Configuration domains this live reload does NOT cover; changes to them need a restart."),
		), "required", arr("unchanged")),
		"GitHostDiff", obj("type", "object", "properties", obj(
			"head_commit", obj("type", "string"),
			"head_tree", obj("type", "string"),
			"truncated", obj("type", "boolean", "description", "The diff exceeded the read cap and was cut."),
			"files", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"path", obj("type", "string"),
				"previous_path", obj("type", "string", "description", "Set on a rename."),
				"status", obj("type", "string"),
				"binary", obj("type", "boolean"),
				"truncated", obj("type", "boolean"),
				"hunks", obj("type", "array", "items", obj("type", "string")),
			), "required", arr("path", "status", "binary", "truncated", "hunks"))),
		), "required", arr("head_commit", "truncated", "files")),

		// ── Disaster recovery ────────────────────────────────
		"DRBackup", obj("type", "object", "properties", obj(
			"id", obj("type", "string", "description", "The bundle's filename."),
			"filename", obj("type", "string"),
			"size_bytes", obj("type", "integer", "format", "int64"),
			"created_at", obj("type", "string", "format", "date-time"),
			"engine", obj("type", "string", "enum", arr("sqlite", "postgres")),
			"engine_version", obj("type", "string"),
			"tenant_count", obj("type", "integer"),
			"notes", obj("type", "string"),
			"duration_ms", obj("type", "integer", "format", "int64", "description", "How long the backup took to prepare, in milliseconds. Absent for a bundle taken before the manifest recorded it."),
			"delete_requested_by", obj("type", "string", "description", "The administrator whose delete of this backup the dual-control gate holds for a distinct account. Absent when no delete is pending."),
		), "required", arr("id", "filename", "size_bytes", "created_at", "engine", "tenant_count")),
		"DRBackupDetail", obj("type", "object", "properties", obj(
			"id", obj("type", "string"),
			"filename", obj("type", "string"),
			"size_bytes", obj("type", "integer", "format", "int64"),
			"manifest", ref("DRManifest"),
		), "required", arr("id", "filename", "size_bytes", "manifest")),
		"DRManifest", obj("type", "object", "properties", obj(
			"format", obj("type", "string", "description", "The manifest format; a reader rejects an unknown format."),
			"created_at", obj("type", "string", "format", "date-time", "description", "The instant the backup was taken; RPO at a disaster is time-of-disaster minus this."),
			"engine", obj("type", "string", "enum", arr("sqlite", "postgres")),
			"engine_version", obj("type", "string", "description", "The engine binary version that produced the bundle."),
		), "required", arr("format", "created_at", "engine")),
		"DRPostgresRestoreTarget", obj("type", "object", "additionalProperties", false,
			"description", "A separate empty db init target. Every connection is a file: or env: reference resolved on the server. PostgreSQL console restore always requires two distinct administrator accounts.",
			"required", arr("dsn_ref", "admin_dsn_ref", "scratch_dsn_ref"),
			"properties", obj(
				"dsn_ref", obj("type", "string", "pattern", "^(file:|env:).+"),
				"owner_dsn_ref", obj("type", "string", "pattern", "^(file:|env:).+", "description", "Optional for a single-role target."),
				"admin_dsn_ref", obj("type", "string", "pattern", "^(file:|env:).+"),
				"scratch_dsn_ref", obj("type", "string", "pattern", "^(file:|env:).+", "description", "Maintenance connection allowed to create and drop scratch databases and roles."))),
		"DRRestoreUpload", obj("type", "object", "properties", obj(
			"upload_id", obj("type", "string"),
			"manifest", ref("DRManifest"),
			"filename", obj("type", "string"),
		), "required", arr("upload_id", "manifest", "filename")),
		"DRRestoreApply", obj("type", "object", "description",
			"The apply outcome: a job id (single-actor path) OR an awaiting-approval request id (dual-control path).",
			"properties", obj(
				"job_id", obj("type", "string"),
				"awaiting_approval", obj("type", "boolean", "description", "True when the dual-control gate armed and the restore records an intent instead of running."),
				"request_id", obj("type", "string", "description", "The pending request a distinct administrator approves."),
				"initiator", obj("type", "string"),
			)),
		"DRPendingRestore", obj("type", "object", "properties", obj(
			"postgres", ref("DRPostgresRestoreTarget"),
			"request_id", obj("type", "string"),
			"upload_id", obj("type", "string"),
			"initiator", obj("type", "string"),
			"initiator_user", obj("type", "string"),
			"created_at", obj("type", "string", "format", "date-time"),
		), "required", arr("request_id", "upload_id", "initiator", "created_at")),
		"DRJob", obj("type", "object", "properties", obj(
			"id", obj("type", "string"),
			"kind", obj("type", "string", "enum", arr("backup", "restore")),
			"status", obj("type", "string", "enum", arr("pending", "running", "completed", "failed"), "description", "pending, running, completed, or failed. When undeclared data-directory content is found, status is failed with failure_reason=\"unknown_content\" and unknown_content listing the omitted paths; the bundle is still written and kept at bundle_id."),
			"phase", obj("type", "string"),
			"progress", obj("type", "integer", "minimum", 0, "maximum", 100),
			"bundle_id", obj("type", "string"),
			"failure_reason", obj("type", "string", "enum", arr("unknown_content"), "description", "Machine-readable reason for a failed backup or restore test. unknown_content: the bundle was written and kept without the undeclared data-directory paths listed in unknown_content."),
			"unknown_content", obj("type", "array", "items", obj("type", "string"), "description", "Paths of the data directory that no version of the server declares and that the bundle does not carry (present when failure_reason is unknown_content)."),
			"notes", obj("type", "string"),
			"error", obj("type", "string"),
			"started_at", obj("type", "string", "format", "date-time"),
			"done_at", obj("type", "string", "format", "date-time"),
		), "required", arr("id", "kind", "status", "phase", "progress", "started_at")),
		"DRSchedule", obj("type", "object", "properties", obj(
			"local_target", obj("type", "string", "description", "Managed local backup disk mountpoint; absent uses the original backup directory."),
			"verify_cron", obj("type", "string", "description", "Independent scratch-restore verification cadence in UTC; empty disables verification."),
			"rpo_hours", obj("type", "integer", "minimum", 1, "maximum", 8760),
			"rto_minutes", obj("type", "integer", "minimum", 1, "maximum", 10080, "description", "The restore time the operator commits to; the scheduled restore test is measured against it. Absent sets no target."),
			"offsite", ref("DROffsite"),
			"last_verify", obj("type", "string", "format", "date-time"),
			"last_verify_status", obj("type", "string", "enum", arr("running", "completed", "failed"), "description", "Outcome of the last scheduled restore test. When the bundle carries undeclared content, last_verify_status is failed with last_verify_failure_reason=\"unknown_content\" and last_verify_unknown_content listing the omitted paths."),
			"last_verify_failure_reason", obj("type", "string", "enum", arr("unknown_content", "interrupted"), "description", "Machine-readable reason when last_verify_status is failed (unknown_content: ledger restored, but the bundle omitted undeclared data-directory paths; interrupted: the server stopped or ended before the test finished, and the test runs again once)."),
			"last_verify_unknown_content", obj("type", "array", "items", obj("type", "string"), "description", "Paths of the data directory omitted from the last verified bundle because no version of the server declares them."),
			"last_verify_error", obj("type", "string"),
			"last_verify_rto_ms", obj("type", "integer", "minimum", 0, "description", "How long the last completed scheduled restore test took, from extracting the bundle to the ledger re-verified."),
			"last_verify_bundle", obj("type", "string", "description", "The copy the last scheduled restore test checked: the newest scheduled backup when the test began."),
			"last_backup", obj("type", "string", "format", "date-time", "description", "Start of the last successfully written scheduled backup, including when its later offsite copy failed."),
			"backup_age_seconds", obj("type", "integer", "minimum", 0),
			"rpo_exceeded", obj("type", "boolean"),
			"rto_exceeded", obj("type", "boolean", "description", "The last completed restore test took longer than rto_minutes. Absent without a target or a completed test."),
			"target_free_bytes", obj("type", "integer", "minimum", 0, "description", "Linux target filesystem space available to the service; absent when unavailable."),
			"enabled", obj("type", "boolean"),
			"cron", obj("type", "string"),
			"retain_days", obj("type", "integer", "minimum", 0),
			"last_run", obj("type", "string", "format", "date-time"),
			"next_run", obj("type", "string", "format", "date-time"),
			"last_run_status", obj("type", "string", "enum", arr("running", "completed", "failed"),
				"description", "The most recent scheduled run's outcome, so a failing schedule is not a silent gap. When undeclared data-directory content is found, last_run_status is failed with last_run_failure_reason=\"unknown_content\" and last_run_unknown_content listing the omitted paths while keeping the written bundle."),
			"last_run_error", obj("type", "string"),
			"last_run_failure_reason", obj("type", "string", "enum", arr("unknown_content", "interrupted"), "description", "Machine-readable reason when last_run_status is failed (unknown_content: bundle written and kept without the undeclared paths in last_run_unknown_content; interrupted: the server stopped or ended before the backup finished, and the backup runs again once)."),
			"last_run_unknown_content", obj("type", "array", "items", obj("type", "string"), "description", "Paths of the data directory omitted from the last scheduled backup bundle because no version of the server declares them."),
			"offsite_lock", obj("type", "string", "enum", arr("compliance", "governance", "no_default", "none", "unknown"),
				"description", "The offsite bucket's S3 Object Lock as the last scheduled copy read it. Only compliance (a default COMPLIANCE retention) keeps the engine's copies from a stolen server credential; absent until a copy ran against this bucket."),
			"require_dual_control_restore", obj("type", "boolean",
				"description", "The effective console restore gate. When armed, a distinct administrator account must approve; CLI restore uses a declared-operator record instead, so estates requiring approval for every restore must also control host access."),
			"dual_control_disarm_effective_at", obj("type", "string", "format", "date-time"),
			"dual_control_disarm_requested_by", obj("type", "string"),
		), "required", arr("enabled", "cron", "retain_days", "require_dual_control_restore")),
		"DRScheduleInput", obj("type", "object", "additionalProperties", false,
			"description", "The schedule's operator-owned fields. The armed state of the dual-control gate is preserved; server-owned bookkeeping (disarm instant, run history) is ignored on write.",
			"properties", obj(
				"local_target", obj("type", "string", "description", "Managed writable ext4 backup mountpoint under /mnt/olivares-backups/<filesystem-uuid>; omitted preserves it, empty restores the default directory."),
				"verify_cron", obj("type", "string", "description", "UTC cron for scratch verification; omitted preserves it, empty disables it."),
				"rpo_hours", obj("type", "integer", "minimum", 1, "maximum", 8760),
				"rto_minutes", obj("type", "integer", "minimum", 0, "maximum", 10080, "description", "The restore time the operator commits to; 0 clears the target, omitted preserves it."),
				"offsite", ref("DROffsite"),
				"enabled", obj("type", "boolean"),
				"cron", obj("type", "string", "description", "The runner's cron grammar; validated on write."),
				"retain_days", obj("type", "integer", "minimum", 0),
				"require_dual_control_restore", obj("type", "boolean",
					"description", "Arm (true) or request the disarm of (false) the dual-control restore gate. Disarm takes effect at the engine's persisted instant, never immediately."),
			), "required", arr("enabled", "cron", "retain_days")),
		"DROffsite", obj("type", "object", "additionalProperties", false, "properties", obj(
			"endpoint", obj("type", "string", "description", "HTTPS S3-compatible endpoint without userinfo; empty uses AWS S3."),
			"bucket", obj("type", "string", "description", "An empty bucket disables the offsite copy."),
			"region", obj("type", "string"),
			"prefix", obj("type", "string"),
			"credential_ref", obj("type", "string", "description", "store:<name> of a global sealed secret containing JSON access_key_id, secret_access_key and optional session_token. Values never appear in schedule state."),
			"gfs", ref("DRGFS"),
		), "required", arr("bucket", "credential_ref", "gfs")),
		"DRGFS", obj("type", "object", "additionalProperties", false, "properties", obj(
			"daily", obj("type", "integer", "minimum", 0, "maximum", 3650),
			"weekly", obj("type", "integer", "minimum", 0, "maximum", 3650),
			"monthly", obj("type", "integer", "minimum", 0, "maximum", 3650),
			"yearly", obj("type", "integer", "minimum", 0, "maximum", 3650),
			"keep_last", obj("type", "integer", "minimum", 0, "maximum", 3650),
		), "required", arr("daily", "weekly", "monthly", "yearly", "keep_last")),

		// ── Enterprise activation ────────────────────────────
		"ActivationStatus", obj("type", "object", "properties", obj(
			"edition", obj("type", "string"),
			"preset", obj("type", "string"),
			"restart_required", obj("type", "boolean", "description", "A change already applied still needs an engine restart to take effect; false when the running engine follows it."),
			"addons", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"key", obj("type", "string"),
				"title", obj("type", "string"),
				"modules", obj("type", "array", "items", obj("type", "string"), "description", "Modules serving this add-on's capabilities; not exclusive licensing."),
				"summary", obj("type", "string"),
				"env", obj("type", "string"),
				"preset", obj("type", "string"),
				"family", obj("type", "string", "description", "The key of the family that sells the add-on."),
				"state", obj("type", "string", "enum", arr("active", "pending", "available", "console")),
				"reason", obj("type", "string"),
				"needs_secret", obj("type", "boolean"),
				"in_build", obj("type", "boolean", "description", "The edition's catalog has the add-on. Absent means not known; false is an observed absence."),
				"license_covered", obj("type", "boolean", "description", "The verified license covers it. Absent means not known; false is an observed absence."),
				"configuration_template", obj("type", "object", "additionalProperties", true, "description", "Safe catalog defaults for the configuration form; never installed values."),
				"configuration_url", obj("type", "string", "description", "The existing console page that owns these settings."),
				"configuration_version", obj("type", "string", "description", "Opaque publication version to send as expected_version when configuring this add-on."),
			), "required", arr("key", "title", "summary", "env", "preset", "state"))),
			"presets", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"name", obj("type", "string"),
				"addons", obj("type", "array", "items", obj("type", "string")),
			), "required", arr("name", "addons"))),
			"families", obj("type", "array", "description", "The groups the edition sells add-ons in; each is turned on or off as a whole.", "items", obj("type", "object", "properties", obj(
				"key", obj("type", "string"),
				"title", obj("type", "string"),
				"modules", obj("type", "array", "items", obj("type", "string"), "description", "Stable union of modules serving this family's capabilities; not exclusive licensing."),
				"addons", obj("type", "array", "items", obj("type", "string")),
				"active", obj("type", "array", "description", "The add-ons of the family that are on now.", "items", obj("type", "string")),
			), "required", arr("key", "title", "addons", "active"))),
			"restarting", obj("type", "boolean"),
		), "required", arr("edition", "restart_required", "addons", "presets")),
		"ActivationPlan", obj("type", "object", "properties", obj(
			"preset", obj("type", "string"),
			"changes", obj("type", "boolean"),
			"entries", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"addon", obj("type", "string"),
				"action", obj("type", "string", "enum", arr("activate", "stage", "unchanged", "console")),
				"state", obj("type", "string"),
				"reason", obj("type", "string"),
			), "required", arr("addon", "action"))),
		), "required", arr("preset", "changes", "entries")),

		// ── Module selection ────────────────────────────────────────
		"ModuleSelection", obj("type", "object", "properties", obj(
			"modules", obj("type", "array", "items", obj("type", "object", "properties", obj(
				"name", obj("type", "string"),
				"selected", obj("type", "boolean", "description", "The administrator chose it."),
				"running", obj("type", "boolean", "description", "It runs on this node now (selected, required, or always on)."),
				"always_on", obj("type", "boolean", "description", "The engine cannot run without it; it cannot be deselected."),
				"requires", obj("type", "array", "items", obj("type", "string")),
				"required_by", obj("type", "array", "items", obj("type", "string"),
					"description", "The running modules that keep it on although it is not selected."),
				"holds_data", obj("type", "boolean",
					"description", "Its tables hold rows in this installation. A module that is not running keeps that data, but nothing acts on it."),
				"activated_by", obj("type", "array", "items", obj("type", "string"),
					"description", "The active edition add-ons that run it although it may not be selected."),
				"applies_live", obj("type", "boolean",
					"description", "Turning it on or off takes effect in the running engine at once, with no restart. False when the running engine cannot follow the change: it turns on or off a module whose wiring the engine builds at start (this one or one it requires), or it turns the inference proxy off while sessions route their model calls through it. The change is then saved and applies at the next start."),
				"unavailable_code", obj("type", "string", "enum", arr("converter_missing", "confinement_unavailable"),
					"description", "Machine-readable reason why this module cannot run on this host (converter_missing or confinement_unavailable). When present, running is false."),
				"unavailable_reason", obj("type", "string",
					"description", "Operator explanation of why this module cannot run on this host (for example, the packaged document converter is not installed). When present, running is false."),
			), "required", arr("name", "selected", "running", "applies_live"))),
			"restarting", obj("type", "boolean", "description", "The engine is restarting itself to apply the change."),
			"restart_required", obj("type", "boolean", "description", "The change is saved and part of it applies the next time the engine starts: a module it turns on or off is built at start, and the engine did not restart because a session runs or because it cannot restart itself. That module waits, with those that need it; the rest of the change runs now. No session was stopped."),
			"running_sessions", obj("type", "integer",
				"description", "Sessions this engine runs now. A module change that needs a restart is not applied while any run; it applies at the next start."),
		), "required", arr("modules", "running_sessions")),

		// ── Updates ─────────────────────────────────────────────────
		"EngineUpdate", obj("type", "object", "properties", obj(
			"edition", obj("type", "string", "enum", arr("community", "enterprise")),
			"version", obj("type", "string", "description", "The version this engine runs now; after an apply it stays the old one until the engine has restarted."),
			"channel", obj("type", "string"),
			"manifest_verified", obj("type", "boolean", "description", "The existing upgrade check verified the available release manifest's signature. Omitted when not reported; never attests the running binary or downloaded artifact."),
			"available", obj("type", "string", "description", "The newest release in the channel, when the check reached it."),
			"update_available", obj("type", "boolean", "description", "The newest release is newer than the running version."),
			"released_at", obj("type", "string", "format", "date-time"),
			"notes", obj("type", "string"),
			"security", obj("type", "boolean", "description", "The release fixes a published advisory."),
			"advisories", obj("type", "array", "items", obj("type", "string")),
			"check_error", obj("type", "string", "description", "Why the channel could not be checked, in the words `olivares upgrade` uses."),
			"restart_required", obj("type", "boolean", "description", "A newer binary than the running one is already installed; the engine runs the old version until it restarts."),
			"restarting", obj("type", "boolean", "description", "The engine is restarting itself on the new version."),
			"running_sessions", obj("type", "integer",
				"description", "Sessions this engine runs now. The restart that applies an update stops every one of them; each can be resumed."),
			"edition_switch", obj("type", "object", "additionalProperties", false,
				"description", "Present on a Community build that holds a live Olivares AI Engineer, Olivares AI Business or Olivares AI Enterprise license: the one next step to the licensed build for the way this engine was installed. The newest release above is then the licensed build.",
				"required", arr("to", "install", "then", "console_action"),
				"properties", obj(
					"to", obj("type", "string", "enum", arr("engineer", "business", "enterprise"), "description", "The edition the license entitles; all are one licensed build."),
					"install", obj("type", "string", "enum", arr("binary", "container", "package", "appliance", "wsl", "kubernetes", "unknown"), "description", "How this engine was installed; unknown when this process could not ask the package manager who owns its binary."),
					"command", obj("type", "string", "description", "The exact command for this installation; empty where the manifest does it."),
					"then", obj("type", "string", "description", "What follows the command."),
					"console_action", obj("type", "boolean", "description", "The apply operation takes the step itself, so the console offers a button."),
					"route", obj("type", "string", "enum", arr("activate"), "description", "activate on a server activated with a key: command is then `olivares activate`, which finishes the switch from the activation the server stores, with no key, connection or download token. Absent otherwise."))),
			"checked_at", obj("type", "string", "format", "date-time", "description", "When the channel facts were checked; absent when this engine has not checked since it started."),
			"warnings", obj("type", "array", "items", obj("type", "string"), "description", "What the pre-upgrade check of the last check found (a registered folder the update will refuse, a license CRL it could not record), in the upgrade command's words; absent when it found nothing or no check ran."),
		), "required", arr("edition", "version", "update_available", "running_sessions")),

		// ── Engine log buffer ───────────────────────────────────────
		"LogBuffer", obj("type", "object", "properties", obj(
			"items", obj("type", "array", "items", obj("type", "object",
				"description", "One engine log entry, newest last.")),
			"total", obj("type", "integer", "description", "Entries in the ring that matched the filter — the size of the set, not of this page."),
			"returned", obj("type", "integer", "description", "Entries this response carries."),
			"truncated", obj("type", "boolean", "description", "Older matches were left out."),
			"capture_level", obj("type", "string", "description", "The level the engine currently captures at."),
		), "required", arr("items", "total", "returned", "truncated", "capture_level")),
	)

	addMCPGatewayContracts(paths, schemas)
	addReachContracts(paths, schemas)
	addAppearanceContracts(paths, schemas)
	schemas["FederationAssuranceMapping"] = obj("type", "object", "properties", obj(
		"amr", obj("type", arr("array", "null"), "items", obj("type", "string")),
		"acr", obj("type", arr("array", "null"), "items", obj("type", "string")),
		"saml_contexts", obj("type", arr("array", "null"), "items", obj("type", "string")),
		"eidas_min_loa", obj("type", "string", "enum", arr("", "http://eidas.europa.eu/LoA/substantial", "http://eidas.europa.eu/LoA/high"),
			"description", "Optional SAML 2.0 eIDAS Level of Assurance floor (substantial or high). When set, AuthnRequests include RequestedAuthnContext (Comparison=minimum) and assertions below the floor fail closed with insufficient_assurance."),
	), "description", "Exact upstream MFA values. Omitted/null amr accepts mfa or a signed combination of knowledge (pwd/pin) and possession (otp/hwk/swk); a single method never counts by default. Explicit amr lists replace these defaults with operator-owned exact matches. Omitted/null saml_contexts defaults to https://refeds.org/profile/mfa. ACR has no implicit values. Empty lists trust none. An empty object restores defaults; omission preserves the stored mapping.")
	// The AuthZEN 1.0 search request and answer as the handlers decode and write them
	// (handlers_authzen.go): an empty page.next_token means no more results.
	schemas["AuthZENSearchRequest"] = oas.Overlay(oas.SchemaFor[azSearchRequest](), obj(
		"type", "object", "description", "An AuthZEN 1.0 search: the subject, action and resource it is about, the context (assurance, a number, defaults to 3) and the page.",
		"properties", obj(
			"page", obj("type", "object", "properties", obj(
				"token", obj("type", "string", "description", "The next_token of the previous page; absent for the first."),
				"limit", obj("type", "integer", "minimum", 1, "maximum", authzenMaxLimit,
					"description", "Candidates scanned for this page (default 100); a page returns those allowed, so it may hold fewer or none."),
			)))))
	schemas["AuthZENSearchResponse"] = oas.Overlay(oas.SchemaFor[azSearchResponse](), obj(
		"type", "object", "description", "The subjects or resources allowed among the candidates of this page.",
		"properties", obj(
			"page", obj("type", "object", "properties", obj(
				"next_token", obj("type", "string", "description", "The token of the next page; empty when the candidates are exhausted."),
				"count", obj("type", "integer", "description", "Results in this page."),
			)))))
	// The mapping as a configuration read writes it: the three lists always, each null where the
	// protocol's default rule applies. The input above may leave any of them out.
	schemas["FederationAssuranceMappingView"] = obj("type", "object", "properties", obj(
		"amr", obj("type", arr("array", "null"), "items", obj("type", "string")),
		"acr", obj("type", arr("array", "null"), "items", obj("type", "string")),
		"saml_contexts", obj("type", arr("array", "null"), "items", obj("type", "string")),
		"eidas_min_loa", obj("type", "string", "enum", arr("", "http://eidas.europa.eu/LoA/substantial", "http://eidas.europa.eu/LoA/high"),
			"description", "Configured SAML 2.0 eIDAS Level of Assurance floor, omitted when disabled."),
	), "required", arr("amr", "acr", "saml_contexts"),
		"description", "The provider's exact upstream MFA values as stored. A null list uses the protocol's default rule (amr: mfa or a signed combination of knowledge and possession; saml_contexts: https://refeds.org/profile/mfa; acr: none); an empty list trusts no value.")
	addTOTPContract(paths, schemas)
	addOSAccountContract(paths, schemas)
	stampCorePermissions(paths)
	applyOperationDescriptions(paths)

	return obj(
		"openapi", "3.1.0",
		"info", obj(
			"title", "Olivares AI API",
			"version", "v1",
			"description", "REST contract for the Olivares AI server. Authentication is an opaque bearer token (session olvs_… or API key olvk_…). Tenant is resolved from a bound token or the X-Olivares-Tenant header.",
			"license", obj("name", "AGPL-3.0-only"),
			"x-stability-policy", stabilityPolicyURL),
		"servers", arr(obj("url", "/", "description", "this engine")),
		"security", bearer,
		"tags", arr(
			obj("name", "health", "description", "Probes, metrics and server status"),
			obj("name", "auth", "description", "Authentication, sessions, and setup"),
			obj("name", "agents", "description", "Agent lifecycle and access edges"),
			obj("name", "audit", "description", "Tamper-evident evidence ledger"),
			obj("name", "users", "description", "User management (superadmin)"),
			obj("name", "tokens", "description", "API token lifecycle"),
			obj("name", "workspaces", "description", "Workspace scoping"),
			obj("name", "system", "description", "Tenant provisioning and memberships"),
			obj("name", "connectors", "description", "Connector health monitoring"),
			obj("name", "console", "description", "Console admin operations (secrets, sources, connectors, SSO, license)"),
			obj("name", "directory", "description", "Directory: agent groups, provisioned groups, invitations, onboarding"),
		),
		"components", obj(
			"securitySchemes", obj("bearerAuth", obj(
				"type", "http", "scheme", "bearer",
				"description", "Opaque session (olvs_) or API (olvk_) token."),
				"browserSession", obj("type", "apiKey", "in", "cookie", "name", browserSessionCookie,
					"description", "HttpOnly browser session. Mutations require the per-session X-CSRF-Token header.")),
			"schemas", schemas,
		),
		"paths", paths,
	)
}

// auditFormatEnum renders the pull export's formats for the OpenAPI parameter enum
// from the engine's own registry, so the published contract, the handler's accepted
// values and the generated clients cannot disagree.
func auditFormatEnum() []any {
	known := audit.PullFormats()
	out := make([]any, len(known))
	for i, f := range known {
		out[i] = string(f)
	}
	return out
}

// apiErrorSchema is shared by stable and beta REST documents. Keep the stable
// schema byte-for-byte equivalent; protocol-specific errors keep their schemas.
func apiErrorSchema() map[string]any {
	return oas.Obj("type", "object", "properties", oas.Obj(
		"error", oas.Obj("type", "object", "properties", oas.Obj(
			"code", oas.Obj("type", "string"),
			"message", oas.Obj("type", "string"),
			"module", oas.Obj("type", "string", "description", "With code module_not_enabled: the namespace of the module this node does not run."),
			"remedy", oas.Obj("type", "string", "description", "When a person can act on the failure: the one next step, fixed text chosen by the code."),
			"remedy_key", oas.Obj("type", "string", "description", "With remedy: its stable key, which a client translates; a client that does not know the key shows remedy."),
			"edition", oas.Obj("type", "string", "enum", []any{"engineer", "business", "enterprise"}, "description", "On an edition refusal (edition_required, business_required, addon_requires_license and the other codes that send a person to an edition): the lowest edition that holds the capability; with addon_requires_license, the edition that includes the add-on."),
			"capability", oas.Obj("type", "string", "description", "With code edition_required: the stable key of the capability, which a client translates. With code addon_requires_license: the add-on the refused operation needs, omitted when the refusal names none."),
			"domain", oas.Obj("type", "string", "description", "With code domain_claimed: the email domain that another identity provider or directory already claims."),
			"held_by_kind", oas.Obj("type", "string", "enum", []any{"directory", "identity_provider", "other_scope"}, "description", "With code domain_claimed: what holds the domain: a directory or an identity provider of the same scope, or one of another scope, which is never named."),
			"held_by", oas.Obj("type", "string", "description", "With code domain_claimed and a holder of the same scope: the holder's display name."),
		), "required", []any{"code", "message"}),
	), "required", []any{"error"})
}

// evidenceReleaseSchema is the six coordinates of a release, as installed evidence and the
// installation's trust name them; null where no release was authenticated.
func evidenceReleaseSchema() map[string]any {
	return oas.Obj("type", []any{"object", "null"}, "properties", oas.Obj(
		"edition", oas.Obj("type", "string"), "version", oas.Obj("type", "string"),
		"source_commit", oas.Obj("type", "string"), "core_commit", oas.Obj("type", "string"),
		"platform", oas.Obj("type", "string"), "channel", oas.Obj("type", "string", "enum", []any{"rehearsal", "production"}),
	), "required", []any{"edition", "version", "source_commit", "core_commit", "platform", "channel"})
}
