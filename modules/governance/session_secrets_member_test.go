// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A secret that agents use is granted only to a person, a group or a department of its
// organization (dev). A grant that names a person with no membership here, an id that
// names no account, a group or a department of another organization, or an id that names
// no group, answers what the groups route answers a person who is not a member: 404
// not_found, as one that does not exist. Nothing is stored. A person and a group of the
// organization are granted as before.
func TestSecretGrantRefusesASubjectOutsideTheOrganization(t *testing.T) {
	f := newSecretFixture(t, license.EditionBusiness)
	id := f.register("facturas", "FACTURAS_TOKEN")
	other := f.h.createOrg(f.root, "secret-member-other")
	anaID, _ := f.h.roleUser(f.root, other, "ana@secret-member-other.test", auth.RoleViewer)
	// A department is a directory group (filed in a folder node in Business): the grant names
	// the group either way.
	otherGroup := authtest.Group(t, f.h.st, other, "Contabilidad", "", model.ID(anaID)).Group.ID
	ownGroup := authtest.Group(t, f.h.st, f.tenant, "Contabilidad", "", model.ID(f.ivan)).Group.ID

	// The refusal the groups route writes for a person who is not a member: store.ErrNotFound.
	_, refusal, _ := api.StoreErrorBody(store.ErrNotFound)
	raw, _ := json.Marshal(refusal)
	var want map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ who, kind, ref string }{
		{"a person of another organization", "user", anaID},
		{"an id that names no account", "user", model.NewID().String()},
		{"a group or a department of another organization", "group", otherGroup.String()},
		{"an id that names no group", "group", model.NewID().String()},
	} {
		r := f.grant(id, c.kind, c.ref)
		if r.code != http.StatusNotFound || fmt.Sprint(r.body["error"]) != fmt.Sprint(want["error"]) {
			t.Errorf("a grant to %s = %d %s, want 404 %v, the groups route's refusal of a person who is not a member", c.who, r.code, r.raw, want["error"])
		}
	}
	read := f.do("GET", secretsPath+"/"+id, f.admin, nil)
	if read.code != http.StatusOK || read.body["grants"] != nil {
		t.Fatalf("after the refused grants the secret reads %d %s, want it with no grant stored", read.code, read.raw)
	}

	// A person and a group of the organization are granted as before.
	if r := f.grant(id, "user", f.ivan); r.code != http.StatusOK {
		t.Fatalf("a grant to a person of the organization = %d %s, want 200", r.code, r.raw)
	}
	if r := f.grant(id, "group", ownGroup.String()); r.code != http.StatusOK {
		t.Fatalf("a grant to a group of the organization = %d %s, want 200", r.code, r.raw)
	}
	if got := f.grantedTo(f.ivanToken); len(got) != 1 {
		t.Errorf("the person of the organization is handed %+v, want the secret", got)
	}
}
