//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// COURSE.md Editions and rulings 14, 19 and 31: granting a folder to
// people is Engineer and to departments Business, so the Community build authors neither:
// both answer the edition refusal naming Engineer, the edition that opens folder grants,
// before the folder check the composition root wires is asked.
func TestCommunityRefusesFolderGrants(t *testing.T) {
	h, _, grant := folderGrantFixture(t, "")
	h.gov.UseFolderGrantCheck(func(context.Context, model.TenantID, string) (string, error) {
		t.Error("the Community build asked the folder check of a grant it does not author")
		return "", nil
	})
	wantEditionRefusal(t, "a person reads a folder", grant(nil), license.EditionEngineer, "Engineer", "folder-grants")
	wantEditionRefusal(t, "a department works in a folder", grant(map[string]any{"subject_kind": "group", "subject_ref": model.NewID().String(), "role": auth.RoleEditor}), license.EditionEngineer, "Engineer", "folder-grants")
}
