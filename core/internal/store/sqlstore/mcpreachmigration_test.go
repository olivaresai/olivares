// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"encoding/json"
	"strings"
	"testing"
)

// The rewrite marks exactly the servers that had no target, keeps every other
// member as it was written, and changes nothing a second time.
func TestMarkMCPRosterReachMarksOnlyUntargetedServers(t *testing.T) {
	column := func(list string) string {
		raw, err := json.Marshal(map[string]string{mcpReachRosterKey: list})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	list := `{"session_tools":false,"servers":[` +
		`{"name":"a <b> & c","command":"npx","id":"1","probe":{"state":"ok","tools":[{"name":"t","fingerprint":"f"}]}},` +
		`{"name":"targeted","id":"2","targets":[{"target_kind":"workspace","target_id":"w"}]},` +
		`{"name":"empty list","id":"3","targets":[]},` +
		`{"name":"null list","id":"4","targets":null},` +
		`{"name":"already said","id":"5","reach":"everyone"}]}`
	marked, changed, err := markMCPRosterReach(column(list))
	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	var stored map[string]string
	var doc struct {
		SessionTools *bool                        `json:"session_tools"`
		Servers      []map[string]json.RawMessage `json:"servers"`
	}
	if err := json.Unmarshal([]byte(marked), &stored); err != nil || len(stored) != 1 {
		t.Fatalf("stored column = %s (%v)", marked, err)
	}
	if err := json.Unmarshal([]byte(stored[mcpReachRosterKey]), &doc); err != nil || doc.SessionTools == nil || *doc.SessionTools || len(doc.Servers) != 5 {
		t.Fatalf("stored list = %s (%v)", stored[mcpReachRosterKey], err)
	}
	for i, want := range []struct{ reach, mark string }{{`"everyone"`, "true"}, {"", ""}, {`"everyone"`, "true"}, {`"everyone"`, "true"}, {`"everyone"`, ""}} {
		if got := doc.Servers[i]; string(got["reach"]) != want.reach || string(got["reach_from_upgrade"]) != want.mark {
			t.Errorf("server %d: reach %s, mark %s, want reach %s, mark %s", i+1, got["reach"], got["reach_from_upgrade"], want.reach, want.mark)
		}
	}
	if !strings.Contains(stored[mcpReachRosterKey], `"name":"a <b> & c"`) || !strings.Contains(stored[mcpReachRosterKey], `"probe":{"state":"ok","tools":[{"name":"t","fingerprint":"f"}]}`) {
		t.Errorf("a kept member was rewritten: %s", stored[mcpReachRosterKey])
	}
	if again, changed, err := markMCPRosterReach(marked); err != nil || changed || again != marked {
		t.Errorf("a second rewrite changed the list: changed = %v, err = %v", changed, err)
	}
	if same, changed, err := markMCPRosterReach(column(`{"session_tools":true,"servers":[]}`)); err != nil || changed || same != column(`{"session_tools":true,"servers":[]}`) {
		t.Errorf("a list with no server was rewritten: changed = %v, err = %v", changed, err)
	}
}

// A list whose shape cannot be read is an error, never an empty list.
func TestMarkMCPRosterReachRefusesAListItCannotRead(t *testing.T) {
	for name, config := range map[string]string{
		"not JSON":               `{`,
		"no list":                `{"other":"{}"}`,
		"a list that is text":    `{"gateway_json":"servers"}`,
		"a list that is null":    `{"gateway_json":"null"}`,
		"servers not a list":     `{"gateway_json":"{\"servers\":\"all\"}"}`,
		"a server not an object": `{"gateway_json":"{\"servers\":[null]}"}`,
		"targets not a list":     `{"gateway_json":"{\"servers\":[{\"targets\":\"all\"}]}"}`,
	} {
		if _, changed, err := markMCPRosterReach(config); err == nil || changed {
			t.Errorf("%s: changed = %v, err = %v, want an error", name, changed, err)
		}
	}
}
