// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// sessionsRunFactsResponses publishes the run list and the run detail with the six
// facts typed (session_facts.go). The run resource stays open (every field published
// before the facts is still sent), so the schema names what a console reads and adds
// nothing it must not.
func sessionsRunFactsResponses(method, pattern string) (map[string]any, bool) {
	if method != http.MethodGet || (pattern != "/runs" && pattern != "/runs/{ref}") {
		return nil, false
	}
	run := sessionsRunWithFactsSchema()
	responses := api.GenericModuleResponses()
	if pattern == "/runs/{ref}" {
		responses["200"] = oas.JSONRespSchema("the run, with the six facts a console shows about a session", run)
		return responses, true
	}
	responses["200"] = oas.JSONRespSchema("a page of runs, each with the six facts a console shows about a session", oas.Obj(
		"type", "object", "additionalProperties", true,
		"required", oas.Enum("items", "has_more"),
		"properties", oas.Obj(
			"items", oas.Obj("type", "array", "items", run),
			"has_more", oas.Obj("type", "boolean"),
			"cursor", oas.Obj("type", "string", "description", "Present in cursor mode when more rows follow."),
		),
	))
	return responses, true
}

// sessionsRunWithFactsSchema is the run resource as its handlers write it (runDTO), with the
// six facts and their vocabularies published by hand over the derived fields. It stays open,
// as the run resource always was.
func sessionsRunWithFactsSchema() map[string]any {
	facts := sessionsRunFactsSchema()
	run := sessionsWithProperties(oas.SchemaFor[runDTO](), facts["properties"].(map[string]any))
	run["additionalProperties"] = true
	sessionsRunVocabularies(run["properties"].(map[string]any))
	required, _ := run["required"].([]string)
	for _, name := range []string{"run_ref", "state"} {
		if !slices.Contains(required, name) {
			required = append(required, name)
		}
	}
	slices.Sort(required)
	run["required"] = required
	return run
}

// sessionsRunVocabularies publishes over the reflected run what its Go types cannot say: the closed values the
// engine writes and the field a list always carries, so a console types the run from the contract.
func sessionsRunVocabularies(properties map[string]any) {
	properties["work_scope"] = sessionsRunWorkScopeSchema()
	// run_turn.go: the last turn of a run the engine ended, on the list as on the detail (runTurnDTO).
	properties["last_turn"] = oas.Obj(
		"type", "object", "additionalProperties", false,
		"required", oas.Enum("ordinal", "command_id", "state", "source", "started_at"),
		"properties", oas.Obj(
			"ordinal", oas.Obj("type", "integer", "format", "int64"),
			"command_id", sessionsClosureNullable(oas.Obj("type", "string")),
			"state", oas.Obj("type", "string", "enum", oas.Enum("open", "completed", "interrupted", "failed", "cut")),
			"source", oas.Obj("type", "string"),
			"started_at", sessionsTimestampSchema(),
			"ended_at", sessionsTimestampSchema(),
		),
	)
	setEnum := func(schema map[string]any, values ...string) { schema["enum"] = oas.Enum(values...) }
	objectProperty := func(name string) map[string]any { return properties[name].(map[string]any) }
	// runtime_limit.go limitFrame.kind: a spent plan, or the provider's 429.
	setEnum(objectProperty("limit")["properties"].(map[string]any)["kind"].(map[string]any), limitKindUsage, limitKindRate)
	// run_work_lease_state.go: the read-time posture of a run bound to work.
	setEnum(objectProperty("work_lease_state"), "active", "ended", "unknown")
	// runtime_denial_budget.go: the one reason a person must answer today.
	setEnum(objectProperty("needs_person")["properties"].(map[string]any)["code"].(map[string]any), needsPersonRepeatedDenials)
	// start_admission.go: what a start that waits for its turn waits for.
	setEnum(objectProperty("start_queue")["properties"].(map[string]any)["waiting_for"].(map[string]any), "server", "tool_home")
	// session_peers.go: the rules a run's peers can be set by.
	setEnum(objectProperty("peers_rule"), sameTemplatePeerRule, ownSessionsPeerRule)
	// session_delegation.go: how the session that started a run relates to it.
	setEnum(objectProperty("delegation_relation"), AgentRelationChild, AgentRelationSibling)
	// session_secret_grants.go grantedSecretEnv: the list holds only the bindings kept for a grant.
	grants := objectProperty("secret_grants")["items"].(map[string]any)
	var required []string
	switch names := grants["required"].(type) {
	case []string:
		required = slices.Clone(names)
	case []any:
		for _, name := range names {
			required = append(required, name.(string))
		}
	}
	if !slices.Contains(required, "grant") {
		required = append(required, "grant")
	}
	slices.Sort(required)
	grants["required"] = required
}

// sessionsRunWorkScopeSchema is the run's work scope as readRunWorkScope admits it (run_work_scope.go): a
// worker with its workspace only, or an orchestrator with the grant's capabilities and its grant_id. The Go type
// holds plain strings; the vocabulary is the one the profile's work grant accepts.
func sessionsRunWorkScopeSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"role", oas.Obj("type", "string", "enum", oas.Enum("worker", "orchestrator")),
		"workspace_id", oas.Obj("type", "string", "format", "uuid"),
		"capabilities", oas.Obj("type", "array", "uniqueItems", true, "items", oas.Obj("type", "string",
			"enum", oas.Enum(sessionsWorkCapabilities...))),
		"grant_id", oas.Obj("type", "string", "format", "uuid"),
	), "role", "workspace_id")
}

// sessionsRunFactsSchema is the six facts a console shows about a session, by hand: their
// closed objects, enums and descriptions say more than the Go types do.
func sessionsRunFactsSchema() map[string]any {
	str := func(description string) map[string]any { return oas.Obj("type", "string", "description", description) }
	reason := str("Why a value is null or missing; present only then.")
	closed := func(properties map[string]any, required ...string) map[string]any {
		schema := oas.Obj("type", "object", "additionalProperties", false, "properties", properties)
		if len(required) > 0 {
			schema["required"] = oas.Enum(required...)
		}
		return schema
	}
	nullable := sessionsClosureNullable
	return oas.Obj(
		"type", "object", "additionalProperties", true,
		"required", oas.Enum("run_ref", "state"),
		"properties", oas.Obj(
			"run_ref", str("The operated session's stable reference."),
			"state", str("The run's derived lifecycle state."),
			"acts_for", closed(oas.Obj(
				"kind", oas.Obj("type", "string", "enum", oas.Enum("user", "automation", "unknown"), "description", "A person launched it, a work item or agent dispatched it, or the session predates the launcher record."),
				"user_id", str("The account that launched the session."),
				"name", str("The account's display name."),
				"reason", reason,
			), "kind"),
			"runs_as", closed(oas.Obj(
				"tool", str("The session driver key, e.g. claude."),
				"tool_name", str("The tool's display name, e.g. Claude Code."),
				"profile_ref", str("The provider profile the session runs under."),
				"account", str("The provider account name of that profile."),
				"label", str("Tool and account, ready to show: Claude Code · team-a."),
				"reason", str("Why no account is shown: the session runs without a provider profile, or its profile could not be read or no longer exists."),
			), "tool", "label"),
			"reaches", closed(oas.Obj(
				"folders", oas.Obj("type", "array", "description", "The session folder and the read-only folders of its workspace.", "items", closed(oas.Obj(
					"path", str("A folder on the engine host."),
					"access", oas.Obj("type", "string", "enum", oas.Enum("write", "read", "unknown"), "description", "unknown when the folder's workspace could not be read or no longer exists."),
				), "path", "access")),
				"hosts", oas.Obj("type", "array", "description", "Hosts the session may connect to besides the engine: the bound provider's endpoint, then the profile's declared hosts.", "items", oas.Obj("type", "string")),
				"granted", oas.Obj("type", "array", "description", "Destinations, host:port, a person approved for this run after its proxy refused them; they apply from the run's next launch. Absent when there is none.", "items", oas.Obj("type", "string")),
				"network", oas.Obj("type", "string", "enum", oas.Enum("server", "limited"), "description", "The network its tool's launch has: server, this server's network (no boundary holds it to a list of hosts); limited, its provider or its vendor's hosts and what the launch adds. Absent when the profile, its record or the node the session runs on leaves it unknown here."),
				"reason", reason,
			), "folders", "hosts"),
			"cost", closed(oas.Obj(
				"micro_usd", nullable(oas.Obj("type", "integer", "format", "int64", "description", "Cost so far in micro-USD, from the tokens the tool reported at list price. Null, never 0, when the tool reported nothing to price.")),
				"reason", reason,
				"limit_micro_usd", oas.Obj("type", "integer", "format", "int64", "description", "The limit, in micro-USD, of the most restrictive budget scoped to this session or to its agent identity; present only when one applies."),
				"limit_period", oas.Obj("type", "string", "enum", oas.Enum("daily", "weekly", "monthly", "total"), "description", "The period that budget counts over."),
			), "micro_usd"),
			"approvals", closed(oas.Obj(
				"approved", nullable(oas.Obj("type", "integer", "format", "int64", "description", "Actions of this session a person approved; null when no approval source could be read.")),
				"waiting", oas.Obj("type", "integer", "format", "int64", "description", "Actions of this session waiting for a person now."),
				"reason", reason,
			), "approved", "waiting"),
			"proof", closed(oas.Obj(
				"ledger_entries", nullable(oas.Obj("type", "integer", "format", "int64", "description", "Audit ledger entries that record this session: they target it, name its run or session in their metadata, or its session identity wrote them.")),
				"chain_verified", nullable(oas.Obj("type", "boolean", "description", "Whether the tenant's audit hash chain verifies up to its newest entry; null when the ledger could not be read or holds no entry. Each entry is checked when the engine first reads it; olivares audit verify re-walks the whole chain.")),
				"reason", reason,
			), "ledger_entries", "chain_verified"),
		),
	)
}
