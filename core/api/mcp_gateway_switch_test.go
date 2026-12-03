// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// consoleSwitchLeavesOut is what the console's on/off switch takes out of the row
// it read before it writes it back with `enabled` flipped
// (web/src/features/console/edition-mcp-manage.tsx, the `toggle` action). It also
// leaves out an empty `allowed_tools`. Who the server reaches is not the switch's to
// say, so it sends neither the reach nor the upgrade's mark.
var consoleSwitchLeavesOut = []string{"id", "probe", "proposed_allow", "reach", "reach_from_upgrade"}

// An administrator turns off, from the console, a server the upgrade to 1.0
// marked: the write is accepted, the server is off, and it still reaches every
// session with the upgrade's mark, because the switch said nothing about who the
// server reaches. The members a read adds for the reader (the tools the server
// proposes, the upgrade's mark) are refused when a write sends them back, both by
// the same rule.
func TestMCPGatewayConsoleSwitchKeepsTheReachTheUpgradeMarked(t *testing.T) {
	h := newHarnessOpts(t, func(o *api.Options) {
		o.MCPGateway = &gatewayServiceFixture{MCPGatewayStore: auth.NewMCPGatewayStore(o.Store)}
	})
	root := h.adminLogin()
	tenant := h.createOrg(root, "mcp-upgrade-mark")
	base := "/v1/console/mcp-gateway"
	created := h.do("POST", base+"/servers", root, map[string]any{"version": 0, "server": map[string]any{
		"name": "Files", "transport": "streamable_http", "url": "https://one.test/mcp", "trust": map[string]any{}, "enabled": false,
	}}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("add = %d %s", created.code, created.raw)
	}
	id := created.body["servers"].([]any)[0].(map[string]any)["id"].(string)

	// The stored server as core migration v33 leaves one that had no target: it
	// reaches every session and carries the mark. It is on, with a passed test.
	ctx := t.Context()
	list, found, err := auth.NewSourceStore(h.st).Get(ctx, tenant, "mcp-gateway")
	if err != nil || !found {
		t.Fatalf("the stored server list: found %v, %v", found, err)
	}
	var document map[string]any
	if err := json.Unmarshal([]byte(list.Config["gateway_json"]), &document); err != nil {
		t.Fatal(err)
	}
	server := document["servers"].([]any)[0].(map[string]any)
	server["reach"], server["reach_from_upgrade"], server["enabled"] = "everyone", true, true
	server["probe"] = map[string]any{"state": "ok", "tested_at": "2026-09-30T00:00:00Z", "tools": []any{}}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	list.Config = map[string]string{"gateway_json": string(raw)}
	if err := h.st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Sources().Update(ctx, list)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	read := h.do("GET", base, root, nil, tenantHdr(tenant))
	if read.code != http.StatusOK {
		t.Fatalf("read = %d %s", read.code, read.raw)
	}
	row := read.body["servers"].([]any)[0].(map[string]any)
	if row["id"] != id || row["enabled"] != true || row["reach"] != "everyone" || row["reach_from_upgrade"] != true {
		t.Fatalf("the read does not show the server as the upgrade left it: %s", read.raw)
	}

	// The switch: the row it read, without what it leaves out, with enabled flipped.
	body := maps.Clone(row)
	for _, member := range consoleSwitchLeavesOut {
		delete(body, member)
	}
	if tools, _ := body["allowed_tools"].([]any); len(tools) == 0 {
		delete(body, "allowed_tools")
	}
	body["enabled"] = false
	off := h.do("PUT", base+"/servers/"+id, root, map[string]any{"version": read.body["version"], "server": body}, tenantHdr(tenant))
	if off.code != http.StatusOK {
		t.Fatalf("the switch on a server the upgrade marked = %d %s", off.code, off.raw)
	}
	after := h.do("GET", base, root, nil, tenantHdr(tenant))
	if after.code != http.StatusOK {
		t.Fatalf("read after the switch = %d %s", after.code, after.raw)
	}
	now := after.body["servers"].([]any)[0].(map[string]any)
	if now["enabled"] != false {
		t.Errorf("the server is still on after the switch: %s", after.raw)
	}
	if now["reach"] != "everyone" || now["reach_from_upgrade"] != true {
		t.Errorf("the switch changed who the server reaches: reach %v, reach_from_upgrade %v, want everyone and true", now["reach"], now["reach_from_upgrade"])
	}

	// A member a read adds for the reader is not a member of a write.
	for _, member := range []string{"proposed_allow", "reach_from_upgrade"} {
		echoed := maps.Clone(body)
		echoed[member] = row[member]
		got := h.do("PUT", base+"/servers/"+id, root, map[string]any{"version": after.body["version"], "server": echoed}, tenantHdr(tenant))
		if got.code != http.StatusBadRequest || !strings.Contains(got.raw, member) {
			t.Errorf("a write that sends %s back = %d %s, want 400 naming the member", member, got.code, got.raw)
		}
	}
}
