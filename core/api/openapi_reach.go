// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"

	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/license"
)

// The published contract of GET /v1/console/reach (reach.go): its schemas and one example
// answer for each state a console draws. The examples are values of the answer's own type,
// so an example cannot name a field the engine does not send.

func addReachContracts(paths, schemas map[string]any) {
	ref := func(name string) map[string]any { return oas.Obj("$ref", "#/components/schemas/"+name) }
	str := func(description string) map[string]any { return oas.Obj("type", "string", "description", description) }
	object := func(props map[string]any, required ...string) map[string]any {
		return oas.Obj("type", "object", "additionalProperties", false, "properties", props, "required", required)
	}
	rows := func(description string) map[string]any {
		return oas.Obj("type", "array", "items", ref("ReachRow"), "description", description+" Absent when the viewer may not read this list or this edition does not answer it; present and empty when the subject reaches none.")
	}
	schemas["ReachSubject"] = object(oas.Obj(
		"kind", oas.Obj("type", "string", "enum", oas.Enum(ReachSubjectUser, ReachSubjectGroup, ReachSubjectDepartment)),
		"ref", oas.Obj("type", "string", "format", "uuid", "description", "The id of the person, the group or the department."),
		"name", str("The person's display name, or the group's or the department's name."),
		"state", oas.Obj("type", "string", "enum", oas.Enum(ReachStateActive, ReachStateSuspended, ReachStateRemoved),
			"description", "A person only. A suspended or a removed person reaches nothing: every list that is present is empty."),
		"has_people", oas.Obj("type", "boolean", "description", "A group or a department only: false when nobody is in it."),
	), "kind", "ref")
	schemas["ReachThrough"] = object(oas.Obj(
		"kind", oas.Obj("type", "string", "enum", oas.Enum(ReachThroughDirect, ReachThroughGroup, ReachThroughDepartment, ReachThroughDepartmentSessions, ReachThroughRole, ReachThroughEveryone),
			"description", "direct: a grant, an assignment or a target that names the person. group: a group the person is in. department: the people of a department. department_sessions: the sessions started in a department's folders. role: the person's role in the organization. everyone: nobody was named, so every person or every session has it."),
		"in_effect", oas.Obj("type", "boolean", "description", "Whether this individual grant or assignment gives access now. False identifies stored provenance only."),
		"edition", oas.Obj("type", "string", "enum", oas.Enum("community", "engineer", "business"), "description", "The edition of this grant or assignment."),
		"grant_id", str("The stored grant, assignment or target that can be removed, when one decides."),
		"ref", str("The id of the group or the department."),
		"name", str("The name of the group or the department, or the role."),
	), "kind", "in_effect", "edition")
	schemas["ReachRow"] = object(oas.Obj(
		"id", str("The id of the folder, the provider, the secret, the MCP server, the connection or the vault."),
		"name", str("Its name; for a secret, its name in the organization's store without the env/ prefix. Never a value, a credential, a reference to one or an address."),
		"label", str("A secret row: what the secret is for, in words a person reads, when its registration gave one. Show it in place of the name."),
		"access", oas.Obj("type", "string", "enum", oas.Enum("read", "work", "edit"), "description", "What the subject may do: read or work on a folder, read or edit in a vault."),
		"tool", str("A provider row: the AI tool that runs on it."),
		"kind", oas.Obj("type", "string", "enum", oas.Enum("database", "ssh", "http", "tcp"), "description", "A connection row: its kind."),
		"in_effect", oas.Obj("type", "boolean", "description", "False for a row a higher edition stored and this edition does not apply."),
		"through", oas.Obj("type", "array", "minItems", 1, "items", ref("ReachThrough"), "description", "Every way the row comes to the subject, the most specific first."),
	), "id", "name", "in_effect", "through")
	schemas["ReachAnswer"] = object(oas.Obj(
		"subject", ref("ReachSubject"),
		ReachDepartments, rows("The departments a person is in, each through the group that puts them there, or the department they work within."),
		ReachFolders, rows("Folders, each with read or work."),
		ReachProviders, rows("Providers, each with its AI tool."),
		ReachSecrets, rows("Secrets that agents use and nobody reads."),
		ReachMCPServers, rows("MCP servers."),
		ReachConnections, rows("Connections (Olivares AI Business)."),
		ReachVaults, rows("Shared vaults, each with read or edit (Olivares AI Business)."),
		"closed", oas.Obj("type", "array", "description", "The lists a higher edition adds to this answer, each with the edition that answers it.",
			"items", object(oas.Obj(
				"list", oas.Obj("type", "string", "enum", oas.Enum(ReachFolders, ReachProviders, ReachSecrets, ReachMCPServers, ReachConnections, ReachVaults)),
				"edition", oas.Obj("type", "string", "enum", oas.Enum(license.EditionEngineer, license.EditionBusiness)),
			), "list", "edition")),
	), "subject", "closed")

	description := "What a person, a group or a department reaches, and the grant each thing comes through: folders, providers, secrets that agents use, MCP servers and, in Olivares AI Business, connections and shared vaults. Names only: no value, credential or address. An administrator of people (user:read) reads each subject, including themselves, only for the lists they administer. A subject that does not exist and one the caller may not read answer the same 404. A person's reach is part of Olivares AI Engineer and a group's or a department's of Olivares AI Business: below it the answer is 403 edition_required. Changes nothing."
	ok := oas.JSONRespSchema("The subject's reach", ref("ReachAnswer"))
	examples := oas.Obj()
	for _, example := range reachExamples() {
		// The document is plain JSON values throughout: the example goes in as one.
		var value any
		raw, _ := json.Marshal(example.answer)
		_ = json.Unmarshal(raw, &value)
		examples[example.name] = oas.Obj("summary", example.summary, "value", value)
	}
	ok["content"].(map[string]any)["application/json"].(map[string]any)["examples"] = examples
	responses := oas.Obj("200", ok)
	for code, text := range map[string]string{
		"400": "subject_kind or subject_ref is missing or malformed",
		"401": "Not signed in",
		"403": "edition_required: the running edition does not hold this subject's reach",
		"404": "No such subject, or one the caller may not read: the two answer alike",
		"501": "The read is not wired on this deployment",
	} {
		responses[code] = oas.JSONRespSchema(text, ref("Error"))
	}
	// Every route can answer 408 when the client abandons the request (RequestAbandonedResponse).
	responses["408"] = oas.JSONRespSchema(requestAbandonedDescription, ref("Error"))
	paths["/v1/console/reach"] = oas.Obj("get", oas.Obj(
		"operationId", "getReach", "x-stability", "stable", "summary", "What a person, a group or a department reaches", "description", description,
		"tags", []string{"console"}, "security", []any{oas.Obj("bearerAuth", []any{})}, "responses", responses,
		"parameters", []any{
			oas.Param("X-Olivares-Tenant", "header", "Target tenant id; required when the principal can act in more than one tenant.", false, oas.Obj("type", "string", "format", "uuid")),
			oas.Param("subject_kind", "query", "Who the question is about: a person (user), a group or a department.", true,
				oas.Obj("type", "string", "enum", oas.Enum(ReachSubjectUser, ReachSubjectGroup, ReachSubjectDepartment))),
			oas.Param("subject_ref", "query", "The subject's id. Never an email or a name, so the 404 does not tell who has an account.", true,
				oas.Obj("type", "string", "format", "uuid")),
		}))
}

type reachExample struct {
	name, summary string
	answer        ReachAnswer
}

// reachExamples is one answer for each state of the tab "Reaches" as it was drawn (frames
// R01 to R08 of the screens of the reach tab). R06, the Community view, has no answer: there
// the read is 403 edition_required and the console shows the edition line.
func reachExamples() []reachExample {
	const (
		evan        = "0195c0de-0000-7000-8000-00000000e001"
		lucas       = "0195c0de-0000-7000-8000-00000000e002"
		engineering = "0195c0de-0000-7000-8000-00000000d001"
		accounting  = "0195c0de-0000-7000-8000-00000000d002"
		sales       = "0195c0de-0000-7000-8000-00000000d003"
	)
	id := func(n string) string { return "0195c0de-0000-7000-8000-0000000000" + n }
	direct := func(grant string) []ReachThrough {
		return []ReachThrough{{Kind: ReachThroughDirect, GrantID: id(grant)}}
	}
	people := func(grant, department, name string) []ReachThrough {
		return []ReachThrough{{Kind: ReachThroughDepartment, GrantID: id(grant), Ref: department, Name: name}}
	}
	sessions := func(grant, department, name string) []ReachThrough {
		return []ReachThrough{{Kind: ReachThroughDepartmentSessions, GrantID: id(grant), Ref: department, Name: name}}
	}
	everyone := []ReachThrough{{Kind: ReachThroughEveryone}}
	row := func(n, name string, through []ReachThrough) ReachRow {
		return ReachRow{ID: id(n), Name: name, InEffect: true, Through: append([]ReachThrough(nil), through...)}
	}
	folder := func(n, name, access string, through []ReachThrough) ReachRow {
		r := row(n, name, through)
		r.Access = access
		return r
	}
	provider := func(n, name, tool string, through []ReachThrough) ReachRow {
		r := row(n, name, through)
		r.Tool = tool
		return r
	}
	secret := func(n, name, label string, through []ReachThrough) ReachRow {
		r := row(n, name, through)
		r.Label = label
		return r
	}
	connection := func(n, name, kind string, through []ReachThrough) ReachRow {
		r := row(n, name, through)
		r.Kind = kind
		return r
	}
	yes, no := true, false
	person := func(ref, name, state string) ReachSubjectInfo {
		return ReachSubjectInfo{Kind: ReachSubjectUser, Ref: ref, Name: name, State: state}
	}
	business := []ReachClosed{}
	engineer := []ReachClosed{{List: ReachConnections, Edition: license.EditionBusiness}, {List: ReachVaults, Edition: license.EditionBusiness}}
	member := []ReachThrough{{Kind: ReachThroughRole, GrantID: id("a4"), Name: "member"}}

	r01 := ReachAnswer{
		Subject: person(evan, "Evan Parker", ReachStateActive),
		Folders: []ReachRow{
			folder("f1", "Platform", "work", people("a1", engineering, "Engineering")),
			folder("f2", "Deploy scripts", "work", direct("a2")),
			folder("f3", "Invoices 2026", "read", direct("a3")),
			folder("f4", "Document templates", "read", member),
		},
		Providers: []ReachRow{
			provider("b1", "Anthropic", "claude", people("a5", engineering, "Engineering")),
			provider("b2", "OpenAI", "codex", direct("a6")),
		},
		Secrets: []ReachRow{
			secret("51", "package-registry", "Package registry", people("a7", engineering, "Engineering")),
			secret("52", "invoices", "Invoices service", direct("a8")),
		},
		MCPServers: []ReachRow{
			row("c1", "Issue tracker", direct("c1")),
			row("c2", "Code search", people("c2", engineering, "Engineering")),
			row("c3", "Docs search", everyone),
		},
		Connections: []ReachRow{
			connection("d1", "Build machine", "ssh", people("a9", engineering, "Engineering")),
			connection("d2", "Accounting database", "database", sessions("b0", accounting, "Accounting")),
		},
		Vaults: []ReachRow{folder("e1", "Engineering", "read", people("b3", engineering, "Engineering"))},
		Closed: business,
	}
	r05 := ReachAnswer{
		Subject: person(evan, "Evan Parker", ReachStateActive),
		Folders: []ReachRow{
			folder("f1", "Platform", "work", direct("a1")),
			folder("f2", "Deploy scripts", "work", direct("a2")),
			folder("f4", "Document templates", "read", member),
		},
		Providers: []ReachRow{
			provider("b1", "Anthropic", "claude", everyone),
			provider("b2", "OpenAI", "codex", direct("a6")),
		},
		Secrets: []ReachRow{
			secret("51", "package-registry", "Package registry", append(direct("a7"), ReachThrough{Kind: ReachThroughDepartment, Ref: accounting, Name: "Accounting", GrantID: id("bb"), Edition: license.EditionBusiness, InEffect: false})),
			secret("52", "invoices", "Invoices service", direct("a8")),
			{ID: id("53"), Name: "payroll", Label: "Payroll service", InEffect: false, Through: []ReachThrough{{Kind: ReachThroughGroup, GrantID: id("b4"), Ref: accounting, Name: "Accounting"}}},
		},
		MCPServers: []ReachRow{row("c1", "Issue tracker", direct("c1")), row("c3", "Docs search", everyone)},
		Closed:     engineer,
	}
	examples := []reachExample{
		{"R01-person", "A person, Olivares AI Business: every list", r01},
		{"R02-department", "A department, Olivares AI Business: each row says whether it reaches the department's people or the sessions started in its folders", ReachAnswer{
			Subject: ReachSubjectInfo{Kind: ReachSubjectDepartment, Ref: accounting, Name: "Accounting", HasPeople: &yes},
			Folders: []ReachRow{
				folder("f3", "Invoices 2026", "work", people("b5", accounting, "Accounting")),
				folder("f5", "Quarterly close", "work", people("b6", accounting, "Accounting")),
				folder("f4", "Document templates", "read", member),
			},
			Providers: []ReachRow{provider("b1", "Anthropic", "claude", people("b7", accounting, "Accounting"))},
			Secrets: []ReachRow{
				secret("52", "invoices", "Invoices service", people("b8", accounting, "Accounting")),
				secret("53", "payroll", "Payroll service", people("b4", accounting, "Accounting")),
			},
			MCPServers: []ReachRow{row("c4", "Ledger tools", sessions("c4", accounting, "Accounting")), row("c3", "Docs search", everyone)},
			Connections: []ReachRow{
				connection("d2", "Accounting database", "database", sessions("b0", accounting, "Accounting")),
				connection("d3", "Payroll database", "database", sessions("b9", accounting, "Accounting")),
			},
			Vaults: []ReachRow{folder("e2", "Accounting", "read", people("ba", accounting, "Accounting"))},
			Closed: business,
		}},
		{"R03-person-nothing", "A person who reaches nothing yet: every list is present and empty", ReachAnswer{
			Subject: person(lucas, "Lucas Reed", ReachStateActive),
			Folders: []ReachRow{}, Providers: []ReachRow{}, Secrets: []ReachRow{}, MCPServers: []ReachRow{}, Connections: []ReachRow{}, Vaults: []ReachRow{},
			Closed: business,
		}},
		{"R04-person-removed", "A person who was removed: they reach nothing. What to replace is another read and is not in this answer", ReachAnswer{
			Subject: person(evan, "Evan Parker", ReachStateRemoved),
			Folders: []ReachRow{}, Providers: []ReachRow{}, Secrets: []ReachRow{}, MCPServers: []ReachRow{}, Connections: []ReachRow{}, Vaults: []ReachRow{},
			Closed: business,
		}},
		{"R05-person-engineer", "A person, Olivares AI Engineer: four lists, a row a higher edition stored that is not in effect, and the two lists Olivares AI Business adds named in closed", r05},
		{"R07-grant-menu", "The same answer as R01: the menu Grant something needs the subject's name, and offers a connection only while connections is not in closed", r01},
		{"R08-department-empty", "A department nobody is in yet", ReachAnswer{
			Subject: ReachSubjectInfo{Kind: ReachSubjectDepartment, Ref: sales, Name: "Sales", HasPeople: &no},
			Folders: []ReachRow{}, Providers: []ReachRow{}, Secrets: []ReachRow{}, MCPServers: []ReachRow{}, Connections: []ReachRow{}, Vaults: []ReachRow{},
			Closed: business,
		}},
	}
	for _, example := range examples {
		for _, list := range []string{ReachFolders, ReachProviders, ReachSecrets, ReachMCPServers, ReachConnections, ReachVaults} {
			completeReachThrough(list, *example.answer.list(list))
		}
	}
	return examples
}
