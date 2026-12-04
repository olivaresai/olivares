// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/consoleviews"
)

const accessRequests = "/v1/m/consoleviews/access-requests"

func requireAccessRequestEdition(t *testing.T, r resp) {
	t.Helper()
	detail, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusForbidden || detail["code"] != "edition_required" || detail["edition"] != "business" || detail["capability"] != "access-requests" {
		t.Fatalf("want the Business access-request refusal, got %d %s", r.code, r.raw)
	}
}

func TestLowerEditionsRefuseTabRequestsWithoutWriting(t *testing.T) {
	// "" is a license still resolving: nothing is requested until it is known.
	for name, edition := range map[string]string{"community": "community", "engineer": "engineer", "pending": ""} {
		t.Run(name, func(t *testing.T) {
			h := newHarnessForEdition(t, func() string { return edition })
			root := h.rootLogin()
			ten := h.createOrg(root, "acme")
			viewer := h.roleToken(root, ten, "viewer@acme.io", "viewer")
			requireAccessRequestEdition(t, h.do("POST", accessRequests, viewer, map[string]any{"feature_id": "security"}, ten))
			ctx := t.Context()
			if err := h.st.View(ctx, ten, func(sc store.Scope) error {
				repo, err := sc.Ext(consoleviews.SavedViewKind)
				if err != nil {
					return err
				}
				recs, _, err := repo.List(ctx, model.Query{Limit: 1, Filters: []model.Filter{{Column: "feature_id", Op: model.OpEq, Value: "access-request"}}})
				if len(recs) != 0 {
					t.Errorf("refused request persisted %d rows", len(recs))
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// seedLegacyTabRequest writes the row as earlier installations stored it, independently of the current recorder.
func seedLegacyTabRequest(t *testing.T, h *harness, ten model.TenantID, actor string) string {
	t.Helper()
	ctx := t.Context()
	var id string
	if err := h.st.Mutate(ctx, ten, func(sc store.Scope) error {
		repo, err := sc.Ext(consoleviews.SavedViewKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, model.Record{"feature_id": "access-request", "name": "audit", "owner": actor, "params": `{"tab":"audit"}`, "shared": false})
		if err == nil {
			id = rec.String(model.ColID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}
