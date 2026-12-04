// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// setOrgSettingKey writes one Org.Settings key read-modify-write (sibling keys
// ride along), simulating hand-edited/corrupt bookkeeping.
func setOrgSettingKey(t *testing.T, st store.Store, tenant model.TenantID, key string, value any) {
	t.Helper()
	if err := st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		org, err := sc.Org(context.Background())
		if err != nil {
			return err
		}
		settings := org.Settings
		if settings == nil {
			settings = map[string]any{}
		}
		settings[key] = value
		_, err = sc.SetOrgSettings(context.Background(), settings)
		return err
	}); err != nil {
		t.Fatalf("set org setting: %v", err)
	}
}
