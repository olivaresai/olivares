// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// sealedRowModule mounts one governed route on a stored row, through the row's door or, when
// collection is set, through the collection's.
type sealedRowModule struct {
	*bodyEntityTestModule
	collection bool
}

func (sealedRowModule) Actions() []auth.CedarAction { return []auth.CedarAction{"bodyentity:act"} }

func (m sealedRowModule) APIRoutes(reg api.RouteRegistrar) {
	seal, err := api.SealRoute(api.RouteMetadata{RouteMetadata: auth.RouteMetadata{CedarAction: "bodyentity:act"}})
	if err != nil {
		panic(err)
	}
	if m.collection {
		reg.(interface {
			HandleSealed(string, string, auth.Permission, api.SealedRoute, api.ModuleHandler)
		}).HandleSealed("POST", "/sealed/{id}", bodyEntityPermission, seal, m.handle)
		return
	}
	reg.(interface {
		HandleSealedEntity(string, string, auth.Permission, api.SealedRoute, api.EntityRef, api.ModuleHandler)
	}).HandleSealedEntity("POST", "/sealed/{id}", bodyEntityPermission, seal, api.EntityRef{
		Kind: bodyEntityKind, IDParam: "id", WorkspaceColumn: bodyEntityWorkspace,
		ConcealDeniedAsNotFound: true, DeniedReadPermission: bodyEntityReadPermission, DeniedRoleDisclosed: true,
	}, m.handle)
}

// The governed door on a stored row decides about that row and its workspace: the handler gets
// both, a row that is not there never reaches it, and a role without the permission is refused
// alike for a row and for none.
func TestTheSealedEntityDoorDecidesOnTheStoredRow(t *testing.T) {
	module := &bodyEntityTestModule{}
	f := newBodyEntityFixtureOf(t, module, sealedRowModule{bodyEntityTestModule: module}, &bodyEntityScopedGate{}, auth.NewAuthorizer(nil))
	if r := f.do("POST", "/v1/users", f.owner, map[string]any{
		"email": "editor@bodyentity.test", "password": "editorpass1", "tenant": f.tenant.String(), "role": auth.RoleEditor,
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("create editor = %d %s", r.code, r.raw)
	}
	editor := f.login("editor@bodyentity.test", "editorpass1")
	absent := model.NewID()
	for _, tc := range []struct {
		name, token string
		id          model.ID
		want        int
	}{
		{"an editor on a row", editor, f.idB, http.StatusOK},
		{"an editor on no row", editor, absent, http.StatusNotFound},
		{"a viewer on a row", f.viewer, f.idB, http.StatusForbidden},
		{"a viewer on no row", f.viewer, absent, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(module.snapshot())
			r := f.rawRequest(http.MethodPost, "/v1/m/bodyentity/sealed/"+tc.id.String(), tc.token, `{"a":1}`)
			if r.code != tc.want {
				t.Fatalf("= %d %s, want %d", r.code, r.raw, tc.want)
			}
			ran := len(module.snapshot()) - before
			if tc.want != http.StatusOK {
				if ran != 0 {
					t.Fatal("a refused request reached the handler")
				}
				return
			}
			if ran != 1 || r.body["resource_id"] != f.idB.String() || r.body["resource_workspace"] != f.wsB.String() || r.body["body"] != `{"a":1}` {
				t.Fatalf("the handler ran %d times and got %s, want the stored row and its workspace", ran, r.raw)
			}
		})
	}
}

// The published document is the same whichever of the two governed doors a route goes through:
// what a route is decided on changes neither its request nor its response.
func TestTheSealedEntityDoorLeavesTheDocumentAsItWas(t *testing.T) {
	document := func(collection bool) string {
		t.Helper()
		module := sealedRowModule{bodyEntityTestModule: &bodyEntityTestModule{}, collection: collection}
		raw, err := json.Marshal(api.ModuleOpenAPIDocument([]api.Module{module}))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if row, collection := document(false), document(true); row != collection {
		t.Errorf("the document changed with the door:\n row: %s\n collection: %s", row, collection)
	}
}
