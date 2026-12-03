// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

func runSchemaAt(schema map[string]any, path ...string) map[string]any {
	for _, key := range path {
		if key == "[]" {
			schema, _ = schema["items"].(map[string]any)
			continue
		}
		properties, _ := schema["properties"].(map[string]any)
		schema, _ = properties[key].(map[string]any)
	}
	return schema
}

func runEnumOf(schema map[string]any) []string {
	var out []string
	values, _ := schema["enum"].([]any)
	for _, v := range values {
		out = append(out, v.(string))
	}
	slices.Sort(out)
	return out
}

// The run publishes the closed vocabularies its handlers write, so the console's run is the
// generated one: a work scope's role and capabilities, the work lease's state, why a run needs
// its person, the peers rule, the kind of limit it met and the state of its last turn.
func TestTheRunPublishesTheVocabulariesItsHandlersWrite(t *testing.T) {
	var capabilities []string
	for c := range orchestrationCapabilities {
		capabilities = append(capabilities, c)
	}
	slices.Sort(capabilities)
	doc, _ := (&Module{}).OperationDocumentation(http.MethodGet, "/runs/{ref}")
	run := oastest.Body(doc, "200")
	for _, c := range []struct {
		path []string
		want []string
	}{
		{[]string{"work_scope", "role"}, []string{"orchestrator", "worker"}},
		{[]string{"work_scope", "capabilities", "[]"}, capabilities},
		{[]string{"work_lease_state"}, []string{"active", "ended", "unknown"}},
		{[]string{"needs_person", "code"}, []string{needsPersonRepeatedDenials}},
		{[]string{"peers_rule"}, []string{ownSessionsPeerRule, sameTemplatePeerRule}},
		{[]string{"delegation_relation"}, []string{AgentRelationChild, AgentRelationSibling}},
		{[]string{"limit", "kind"}, []string{limitKindRate, limitKindUsage}},
		{[]string{"last_turn", "state"}, []string{"completed", "cut", "failed", "interrupted", "open"}},
	} {
		if got := runEnumOf(runSchemaAt(run, c.path...)); !slices.Equal(got, c.want) {
			t.Errorf("the run publishes %v as %v, want %v", c.path, got, c.want)
		}
	}
}

// A cockpit item is the run as GET /runs/{ref} publishes it, every field and vocabulary of it,
// with its attention: what the run needs from its person now.
func TestTheCockpitItemIsTheRunWithItsAttention(t *testing.T) {
	runDoc, _ := (&Module{}).OperationDocumentation(http.MethodGet, "/runs/{ref}")
	run := oastest.Body(runDoc, "200")
	cockpitDoc, _ := (&Module{}).OperationDocumentation(http.MethodGet, "/cockpit")
	item := runSchemaAt(oastest.Body(cockpitDoc, "200"), "items", "[]")
	properties, _ := item["properties"].(map[string]any)
	for name := range run["properties"].(map[string]any) {
		if name == "last_turn" { // the detail's alone
			continue
		}
		if _, ok := properties[name]; !ok {
			t.Errorf("a cockpit item does not publish the run's %q", name)
		}
	}
	if got := runEnumOf(runSchemaAt(item, "last_turn", "state")); !slices.Equal(got, []string{"completed", "cut", "failed", "interrupted", "open"}) {
		t.Errorf("a cockpit item publishes last_turn.state as %v, want the run's vocabulary", got)
	}
	if got := runEnumOf(runSchemaAt(item, "work_scope", "role")); !slices.Equal(got, []string{"orchestrator", "worker"}) {
		t.Errorf("a cockpit item publishes work_scope.role as %v, want the run's vocabulary", got)
	}
	if got := runEnumOf(runSchemaAt(item, "attention")); !slices.Equal(got, []string{attentionIdle, attentionNeedsYou, attentionWorking}) {
		t.Errorf("a cockpit item publishes attention as %v", got)
	}
	required, _ := item["required"].([]string)
	if !slices.Contains(required, "attention") {
		t.Errorf("a cockpit item does not require attention: %v", required)
	}
}

// The run the list, the detail and the cockpit publish carries the values the engine writes, not the
// plain strings of its Go types: a console that types a run from the contract sees each closed set.
func TestThePublishedRunCarriesTheValuesTheEngineWrites(t *testing.T) {
	enum := func(t *testing.T, schema map[string]any, want ...string) {
		t.Helper()
		got, _ := schema["enum"].([]any)
		var names []string
		for _, v := range got {
			names = append(names, v.(string))
		}
		if !slices.Equal(names, want) {
			t.Fatalf("enum = %v, want %v", got, want)
		}
	}
	required := func(t *testing.T, schema map[string]any, name string) {
		t.Helper()
		var list []string
		switch names := schema["required"].(type) {
		case []string:
			list = names
		case []any:
			for _, v := range names {
				list = append(list, v.(string))
			}
		}
		if !slices.Contains(list, name) {
			t.Fatalf("required = %v, want %q in it", list, name)
		}
	}
	for _, read := range []struct {
		pattern string
		run     func(map[string]any) map[string]any
	}{
		{"/runs/{ref}", func(body map[string]any) map[string]any { return body }},
		{"/runs", func(body map[string]any) map[string]any { return sessionsItemsOf(body) }},
		{"/cockpit", func(body map[string]any) map[string]any { return sessionsItemsOf(body) }},
	} {
		t.Run(read.pattern, func(t *testing.T) {
			responses, ok := sessionsRunFactsResponses(http.MethodGet, read.pattern)
			if !ok {
				responses, ok = sessionsRunsInWorkResponses(http.MethodGet, read.pattern)
			}
			if !ok {
				t.Fatalf("GET %s publishes no responses", read.pattern)
			}
			run := read.run(sessionsJSONBodyOf(t, responses["200"]))
			properties := run["properties"].(map[string]any)
			object := func(name string) map[string]any { return properties[name].(map[string]any) }
			enum(t, object("limit")["properties"].(map[string]any)["kind"].(map[string]any), limitKindUsage, limitKindRate)
			enum(t, object("work_lease_state"), "active", "ended", "unknown")
			enum(t, object("needs_person")["properties"].(map[string]any)["code"].(map[string]any), needsPersonRepeatedDenials)
			enum(t, object("peers_rule"), sameTemplatePeerRule, ownSessionsPeerRule)
			required(t, object("secret_grants")["items"].(map[string]any), "grant")
			scope := object("work_scope")
			enum(t, scope["properties"].(map[string]any)["role"].(map[string]any), "worker", "orchestrator")
			enum(t, scope["properties"].(map[string]any)["capabilities"].(map[string]any)["items"].(map[string]any),
				"work.read", "work.create", "work.assign", "work.review", "decision.read", "decision.write")
			required(t, scope, "role")
		})
	}
}

func sessionsJSONBodyOf(t *testing.T, response any) map[string]any {
	t.Helper()
	content := response.(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)
	return content["schema"].(map[string]any)
}

func sessionsItemsOf(body map[string]any) map[string]any {
	return body["properties"].(map[string]any)["items"].(map[string]any)["items"].(map[string]any)
}
