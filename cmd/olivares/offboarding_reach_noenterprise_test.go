// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// CS-13, on the engine as boot wires it, with a stub tool whose sessions stay open:
// what a person reaches through a grant ends when they leave, and what came through a
// department ends when they leave the department. COURSE.md journey 2: «When a person leaves
// or changes department, one act of the administrator or of the directory ends their sessions
// and everything they reached through it; their work is kept.»

// reachFixture is the organization of these tests: an administrator, a secret that agents use
// registered at its address, a folder registered as a workspace, and the people the tests add.

// TestRemovedPersonLosesEveryGrant (J2 step 4, J9 Engineer step 7): an administrator
// removes Ivan, who was granted a folder, a secret that agents use and an MCP server, and who has
// a session open under all three. One act: his token is refused at once, the server no longer
// reaches his open session, the session stops with the sentence that says why, and after the
// retirement pass no stored grant names him, so re-admitting him gives him nothing back. His
// session is kept, stopped, for the administrator. Ana, granted the same, keeps all of it.
// The person's own vendor account and its login home are TestRemovingAPersonRetiresTheirHome's;
// their terminals are TestRemovingAPersonEndsTheirTerminalsAtOnce's (modules/sessions).

// TestWhatToReplaceKeepsTheVaultsAPersonCouldRead (enterprise): in an edition with shared
// vaults the removal keeps each vault the person could read, with the shares that reached them
// and its item names, as the edition answered it while they were a member (dev's port here stands
// for the Business build's). The tenant's record gives the list back after they are gone, and the
// administrator's what-to-replace names the same items, "<vault> / <item>". No value is in it.
func TestWhatToReplaceKeepsTheVaultsAPersonCouldRead(t *testing.T) {
	secretGrantEdition(t, license.EditionEngineer)
	d := newDepartmentEngine(t)
	entitled(t)
	admin := secretAdministrator(t, d.s.eng, func() string { return d.login(mcpReachAdmin) })
	d.registeredSecret(admin)
	ws := d.s.do("POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": t.TempDir(), "name": "facturas"}, http.StatusCreated)
	if res, _ := ws["resource_id"].(string); res == "" {
		t.Fatalf("the registered folder names no resource: %v", ws)
	}
	if ref, _ := ws["workspace_ref"].(string); ref == "" {
		t.Fatalf("the registered folder names no workspace: %v", ws)
	}
	ivanID, _ := d.personWithRole("ivan", auth.RoleEditor)
	vaults := []auth.VaultCouldRead{
		{ID: model.NewID().String(), Name: "Suppliers", Items: []string{"bank"}, Through: []auth.VaultReadThrough{
			{Kind: "department", Name: "Accounting", SubjectRef: model.NewID().String(), Role: auth.RoleViewer, Workspace: model.NewID().String()},
		}},
		{ID: model.NewID().String(), Name: "Payroll", Items: []string{"portal"}, Through: []auth.VaultReadThrough{{Kind: "direct", Role: auth.RoleEditor}}},
	}
	asked := 0
	thisEdition.vaultsCouldRead = func(_ context.Context, _ *governance.Module, tenant model.TenantID, user model.ID) ([]auth.VaultCouldRead, error) {
		if tenant != d.tenant || user != ivanID {
			return nil, nil
		}
		asked++
		return vaults, nil
	}

	if code, _, raw := d.as(admin, "DELETE", "/v1/members/"+ivanID.String(), nil); code != http.StatusNoContent {
		t.Fatalf("the administrator removes Ivan = %d %s, want 204", code, raw)
	}
	if asked != 1 {
		t.Fatalf("the vaults Ivan could read were asked %d times, want once, before his removal", asked)
	}
	var (
		kept  api.KeptToReplace
		found bool
	)
	if err := d.s.eng.store.View(context.Background(), d.tenant, func(sc store.Scope) (err error) {
		kept, found, err = api.NewestToReplace(context.Background(), sc, ivanID)
		return err
	}); err != nil || !found {
		t.Fatalf("the newest removal of Ivan kept found=%v err=%v, want his list", found, err)
	}
	if !reflect.DeepEqual(kept.Vaults, vaults) {
		t.Errorf("the record keeps the vaults %+v, want %+v", kept.Vaults, vaults)
	}

	code, body, raw := d.as(admin, "GET", "/v1/members/"+ivanID.String()+"/to-replace", nil)
	if code != http.StatusOK {
		t.Fatalf("the administrator reads what to replace after Ivan left = %d %s, want 200", code, raw)
	}
	var items []string
	list, _ := body["vault_items"].([]any)
	for _, v := range list {
		items = append(items, v.(string))
	}
	if want := []string{"Payroll / portal", "Suppliers / bank"}; !slices.Equal(items, want) {
		t.Errorf("the vault items Ivan could read, on the record = %v, want %v", items, want)
	}
	if strings.Contains(raw, "workspace") || strings.Contains(raw, listedSecretValue) {
		t.Errorf("what to replace answers more than the names: %s", raw)
	}
}
