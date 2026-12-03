// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// mcpServerWrite decodes a server write as the API does: from its JSON body, so a
// member the engine does not know yet is ignored, as an older engine ignores it.
func mcpServerWrite(t *testing.T, body string) auth.MCPGatewayServerInput {
	t.Helper()
	var in auth.MCPGatewayServerInput
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatal(err)
	}
	return in
}

// mcpStoredServers reads the servers as the API returns them, as JSON objects.
func mcpStoredServers(t *testing.T, svc *auth.MCPGatewayStore, tenant model.TenantID) (int64, []map[string]any) {
	t.Helper()
	snapshot, err := svc.Get(t.Context(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(snapshot.Servers)
	if err != nil {
		t.Fatal(err)
	}
	var servers []map[string]any
	if err := json.Unmarshal(raw, &servers); err != nil {
		t.Fatal(err)
	}
	return snapshot.Version, servers
}

// A server reaches every session or its targets, never both: the write that asks
// for both is refused, whether the targets come with it or are already stored, and
// the reach has one value.
func TestMCPReachEveryoneWithTargetsIsRefused(t *testing.T) {
	workspace := model.NewID().String()
	target := `{"target_kind":"workspace","target_id":"` + workspace + `"}`
	for name, body := range map[string]string{
		"reach beside targets": `{"name":"Files","command":"npx","reach":"everyone","targets":[` + target + `]}`,
		"an unknown reach":     `{"name":"Files","command":"npx","reach":"nobody"}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := auth.NewMCPGatewayStore(testStore(t))
			if _, err := svc.PutServer(t.Context(), adminActor(), model.TenantID(model.NewID()), 0, "", mcpServerWrite(t, body)); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
				t.Fatalf("the write was not refused: %v", err)
			}
		})
	}

	// The targets are stored and the write sends only the reach.
	svc := auth.NewMCPGatewayStore(testStore(t))
	tenant := model.TenantID(model.NewID())
	out, err := svc.PutServer(t.Context(), adminActor(), tenant, 0, "", mcpServerWrite(t, `{"name":"Files","command":"npx","targets":[`+target+`]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := out.Servers[0].ID
	if _, err := svc.PutServer(t.Context(), adminActor(), tenant, out.Version, id, mcpServerWrite(t, `{"name":"Files","command":"npx","reach":"everyone"}`)); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
		t.Fatalf("a reach laid over stored targets was not refused: %v", err)
	}
	// With the list sent empty the same reach is accepted, and the targets are gone.
	if _, err := svc.PutServer(t.Context(), adminActor(), tenant, out.Version, id, mcpServerWrite(t, `{"name":"Files","command":"npx","reach":"everyone","targets":[]}`)); err != nil {
		t.Fatalf("reach everyone with an empty targets list: %v", err)
	}
	if _, servers := mcpStoredServers(t, svc, tenant); servers[0]["reach"] != "everyone" || servers[0]["targets"] != nil {
		t.Fatalf("stored server = %v, want reach everyone and no targets", servers[0])
	}
}

// A write that says nothing about who a server reaches keeps what is stored. A
// write that names targets states the whole reach, so a client that knows no reach
// still narrows a server that reached every session. A new server reaches nobody.
func TestMCPReachIsKeptWhenAWriteOmitsIt(t *testing.T) {
	svc := auth.NewMCPGatewayStore(testStore(t))
	tenant := model.TenantID(model.NewID())
	workspace := model.NewID().String()

	out, err := svc.PutServer(t.Context(), adminActor(), tenant, 0, "", mcpServerWrite(t, `{"name":"Untargeted","command":"npx"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, servers := mcpStoredServers(t, svc, tenant); servers[0]["reach"] != nil || servers[0]["targets"] != nil {
		t.Fatalf("a new server states a reach nobody gave it: %v", servers[0])
	}
	out, err = svc.PutServer(t.Context(), adminActor(), tenant, out.Version, "", mcpServerWrite(t, `{"name":"Everyone","command":"npx","reach":"everyone"}`))
	if err != nil {
		t.Fatal(err)
	}
	id := out.Servers[1].ID
	reach := func(step string, wantReach any, wantTargets int) {
		t.Helper()
		version, servers := mcpStoredServers(t, svc, tenant)
		targets, _ := servers[1]["targets"].([]any)
		if servers[1]["reach"] != wantReach || len(targets) != wantTargets {
			t.Fatalf("%s: reach %v with %d targets, want reach %v with %d targets", step, servers[1]["reach"], len(targets), wantReach, wantTargets)
		}
		out.Version = version
	}
	reach("created with reach everyone", "everyone", 0)

	put := func(body string) {
		t.Helper()
		if _, err := svc.PutServer(t.Context(), adminActor(), tenant, out.Version, id, mcpServerWrite(t, body)); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	put(`{"name":"Everyone","command":"npx","args":["-y"]}`)
	reach("a write that omits reach and targets", "everyone", 0)
	put(`{"name":"Everyone","command":"npx","args":["-y"],"targets":[{"target_kind":"workspace","target_id":"` + workspace + `"}]}`)
	reach("a write that names a target", nil, 1)
	put(`{"name":"Everyone","command":"npx","args":["-y"]}`)
	reach("a later write that omits both", nil, 1)
	put(`{"name":"Everyone","command":"npx","args":["-y"],"targets":[]}`)
	reach("a write that clears the targets", nil, 0)
}

// A target can name a person or a group of people, by its stored identifier.
func TestMCPServerTargetNamesAPersonOrAGroup(t *testing.T) {
	svc := auth.NewMCPGatewayStore(testStore(t))
	tenant := model.TenantID(model.NewID())
	user, group := model.NewID().String(), model.NewID().String()
	body := `{"name":"Ledger","command":"npx","targets":[{"target_kind":"user","target_id":"` + user + `"},{"target_kind":"group","target_id":"` + group + `"}]}`
	if _, err := svc.PutServer(t.Context(), adminActor(), tenant, 0, "", mcpServerWrite(t, body)); err != nil {
		t.Fatalf("a person and a group as targets: %v", err)
	}
	_, servers := mcpStoredServers(t, svc, tenant)
	want := []any{map[string]any{"target_kind": "user", "target_id": user}, map[string]any{"target_kind": "group", "target_id": group}}
	if !reflect.DeepEqual(servers[0]["targets"], want) {
		t.Fatalf("stored targets = %v, want %v", servers[0]["targets"], want)
	}
	if _, err := svc.PutServer(t.Context(), adminActor(), model.TenantID(model.NewID()), 0, "", mcpServerWrite(t, `{"name":"Ledger","command":"npx","targets":[{"target_kind":"user","target_id":"ana"}]}`)); !errors.Is(err, auth.ErrMCPGatewayInvalid) {
		t.Fatalf("a person named by something that is not an identifier was accepted: %v", err)
	}
}

// Changing who a server reaches is in the record: who did it, which server, and
// from what to what.
func TestMCPReachChangeIsInTheRecord(t *testing.T) {
	st := testStore(t)
	svc := auth.NewMCPGatewayStore(st)
	tenant := model.TenantID(model.NewID())
	actor := adminActor()
	user := model.NewID().String()
	out, err := svc.PutServer(t.Context(), actor, tenant, 0, "", mcpServerWrite(t, `{"name":"Ledger","command":"npx"}`))
	if err != nil {
		t.Fatal(err)
	}
	id := out.Servers[0].ID
	for _, body := range []string{
		`{"name":"Ledger","command":"npx","reach":"everyone"}`,
		`{"name":"Ledger","command":"npx","targets":[{"target_kind":"user","target_id":"` + user + `"}]}`,
		`{"name":"Ledger","command":"npx","args":["-y"]}`,
	} {
		if out, err = svc.PutServer(t.Context(), actor, tenant, out.Version, id, mcpServerWrite(t, body)); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	type change struct {
		Server       string                   `json:"server_id"`
		Reach        *string                  `json:"reach"`
		ReachBefore  *string                  `json:"reach_before"`
		Targets      *[]auth.MCPGatewayTarget `json:"targets"`
		TargetBefore *[]auth.MCPGatewayTarget `json:"targets_before"`
	}
	var recorded []string
	if err := st.AuthView(t.Context(), func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the ledger lacks a canonical reader")
		}
		return walker.WalkCanonical(t.Context(), 1, func(event model.AuditEvent, canonical string, _ []byte) error {
			if !strings.HasPrefix(event.Action, "mcp_gateway.server.") {
				return nil
			}
			var meta change
			if err := json.Unmarshal([]byte(canonical), &meta); err != nil {
				return err
			}
			if event.Actor != actor.Actor() || meta.Server != id {
				t.Errorf("%s is recorded for %q on server %q, want %q on %q", event.Action, event.Actor, meta.Server, actor.Actor(), id)
			}
			entry := event.Action
			if meta.Reach != nil && meta.ReachBefore != nil {
				entry += " reach " + `"` + *meta.ReachBefore + `"->"` + *meta.Reach + `"`
			}
			if meta.Targets != nil {
				kinds := func(targets *[]auth.MCPGatewayTarget) string {
					out := []string{}
					if targets != nil { // a server that had none records null
						for _, target := range *targets {
							out = append(out, target.Kind)
						}
					}
					return "[" + strings.Join(out, ",") + "]"
				}
				entry += " targets " + kinds(meta.TargetBefore) + "->" + kinds(meta.Targets)
			}
			recorded = append(recorded, entry)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"mcp_gateway.server.create",
		`mcp_gateway.server.update reach ""->"everyone"`,
		`mcp_gateway.server.update reach "everyone"->"" targets []->[user]`,
		"mcp_gateway.server.update",
	}
	if !reflect.DeepEqual(recorded, want) {
		t.Fatalf("record = %q, want %q", recorded, want)
	}
}
