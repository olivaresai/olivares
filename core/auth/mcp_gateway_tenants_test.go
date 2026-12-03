// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An organization's MCP servers are its own (tenant isolation).
// Another organization's list holds none of them, an administrator of that other organization
// who names one of them by its identifier changes nothing and removes nothing (the same
// refusal an identifier that does not exist gets), and the refused attempts leave the first
// organization's list, its version and its reach exactly as they were.
func TestMCPServersOfOneOrganizationAreInNoOtherOrganization(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	svc := auth.NewMCPGatewayStore(st)
	acme, globex := provisionTenant(t, st, "acme"), provisionTenant(t, st, "globex")
	person := model.NewID().String()
	for _, body := range []string{
		`{"name":"Everyone","command":"npx","reach":"everyone"}`,
		`{"name":"Targeted","command":"npx","targets":[{"target_kind":"user","target_id":"` + person + `"}]}`,
	} {
		version, _ := mcpStoredServers(t, svc, acme)
		if _, err := svc.PutServer(ctx, adminActor(), acme, version, "", mcpServerWrite(t, body)); err != nil {
			t.Fatalf("add a server to Acme: %v", err)
		}
	}
	acmeVersion, acmeServers := mcpStoredServers(t, svc, acme)
	if len(acmeServers) != 2 {
		t.Fatalf("Acme's list holds %d servers, want the 2 it was given", len(acmeServers))
	}

	// Globex's list holds none of them.
	globexVersion, globexServers := mcpStoredServers(t, svc, globex)
	if len(globexServers) != 0 {
		t.Fatalf("Globex's list holds %d servers of Acme's, want none: %v", len(globexServers), globexServers)
	}

	// Globex's administrator names each of Acme's servers: an unknown server, for a change
	// and for a removal.
	for _, server := range acmeServers {
		id, _ := server["id"].(string)
		taken := mcpServerWrite(t, `{"name":"Taken over","command":"npx","reach":"everyone"}`)
		if _, err := svc.PutServer(ctx, adminActor(), globex, globexVersion, id, taken); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Globex's administrator changes Acme's server %s = %v, want not found", id, err)
		}
		if _, err := svc.DeleteServer(ctx, adminActor(), globex, globexVersion, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Globex's administrator removes Acme's server %s = %v, want not found", id, err)
		}
	}

	// Nothing moved: not Acme's list, its version or its reach, and not Globex's list.
	if version, servers := mcpStoredServers(t, svc, acme); version != acmeVersion || !reflect.DeepEqual(servers, acmeServers) {
		t.Errorf("Acme's list changed after Globex's attempts:\nbefore v%d %v\nafter  v%d %v", acmeVersion, acmeServers, version, servers)
	}
	if version, servers := mcpStoredServers(t, svc, globex); version != globexVersion || len(servers) != 0 {
		t.Errorf("Globex's list after its refused attempts = v%d %v, want v%d and empty", version, servers, globexVersion)
	}
}
