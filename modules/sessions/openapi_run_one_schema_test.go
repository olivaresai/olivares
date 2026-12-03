// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"maps"
	"net/http"
	"testing"
)

// Every answer that carries a run publishes the same run: the detail, the list, the start, the
// controls that answer with the session (interrupt, stop, cleanup, move, resume, its name, title,
// archive and peers), and the cockpit's runs in work (which add their attention
// and the states a run in work can be in). A console types the run once, from the contract, and a
// field the engine renames on one route reaches it on every route.
func TestEveryAnswerWithARunPublishesTheSameRun(t *testing.T) {
	canonical := func(t *testing.T, schema map[string]any) string {
		t.Helper()
		raw, err := json.Marshal(schema)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	runOf := func(t *testing.T, method, pattern, status string, items bool) map[string]any {
		t.Helper()
		responses, ok := sessionsResponses(method, pattern)
		if !ok {
			t.Fatalf("%s %s publishes no responses", method, pattern)
		}
		response, ok := responses[status]
		if !ok {
			t.Fatalf("%s %s publishes no %s answer", method, pattern, status)
		}
		body := sessionsJSONBodyOf(t, response)
		if items {
			return sessionsItemsOf(body)
		}
		return body
	}
	detail := runOf(t, http.MethodGet, "/runs/{ref}", "200", false)
	if _, ok := detail["properties"].(map[string]any)["last_turn"]; !ok {
		t.Fatal("the run publishes no last_turn")
	}
	want := canonical(t, detail)
	for _, answer := range []struct {
		method, pattern, status string
		items                   bool
	}{
		{http.MethodGet, "/runs", "200", true},
		{http.MethodPost, "/runs", "201", false},
		{http.MethodPost, "/runs", "202", false},
		{http.MethodPost, "/runs/{ref}/cleanup", "200", false},
		{http.MethodPost, "/runs/{ref}/move", "200", false},
		{http.MethodPost, "/runs/{ref}/resume", "200", false},
		{http.MethodPost, "/runs/{ref}/tasks/{task}/stop", "200", false},
		{http.MethodPut, "/runs/{ref}/peers", "200", false},
		{http.MethodPost, "/runs/{ref}/interrupt", "200", false},
		{http.MethodPost, "/runs/{ref}/stop", "200", false},
		{http.MethodPut, "/runs/{ref}/name", "200", false},
		{http.MethodPost, "/runs/{ref}/title", "200", false},
		{http.MethodPost, "/runs/{ref}/archive", "200", false},
		{http.MethodDelete, "/runs/{ref}/archive", "200", false},
	} {
		if got := canonical(t, runOf(t, answer.method, answer.pattern, answer.status, answer.items)); got != want {
			t.Errorf("%s %s %s publishes another run than GET /runs/{ref}:\n got %s\nwant %s", answer.method, answer.pattern, answer.status, got, want)
		}
	}

	// The cockpit's run in work is the run with its attention and the states of a run in work.
	inWork := maps.Clone(runOf(t, http.MethodGet, "/cockpit", "200", true))
	properties := maps.Clone(inWork["properties"].(map[string]any))
	if _, ok := properties["attention"]; !ok {
		t.Fatal("the cockpit's run publishes no attention")
	}
	delete(properties, "attention")
	properties["state"] = detail["properties"].(map[string]any)["state"]
	inWork["properties"] = properties
	inWork["required"] = detail["required"]
	inWork["description"] = detail["description"]
	if _, ok := detail["description"]; !ok {
		delete(inWork, "description")
	}
	if got := canonical(t, inWork); got != want {
		t.Errorf("GET /cockpit publishes another run than GET /runs/{ref} beyond its attention and states:\n got %s\nwant %s", got, want)
	}
}
