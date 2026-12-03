// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"testing"

	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/store"
)

// The stored report-signing switch is Business's (EDITIONS.md A9) and only the licensed
// build reads it. Every build rewrites the whole settings document on each save, so a
// build that does not read it still carries it across activation and module changes
// unchanged: a binary swap back finds the switch as it was.
func TestEverySaveKeepsTheStoredReportSigningSwitch(t *testing.T) {
	ctx := context.Background()
	st, err := coreengine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error {
		_, err := sys.EnsureSystemTenant(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p := newProductSettings(st, t.TempDir())
	actor := operator(t)
	stored := json.RawMessage(`{"enabled":true,"key_id":"reporting-test","secret_ref":"reporting/signing/test"}`)
	if err := p.update(ctx, actor, "test.reporting.signing", map[string]any{}, func(doc *productSettingsDoc) { doc.ReportingSigning = stored }); err != nil {
		t.Fatal(err)
	}
	if err := p.SaveActivation(ctx, actor, activationWith(reportingActive), nil); err != nil {
		t.Fatal(err)
	}
	if err := p.writeModules(ctx, actor, "test.module.selection", []string{"olivares.reporting"}); err != nil {
		t.Fatal(err)
	}
	doc, _, err := newProductSettings(p.st, p.dataDir).load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(doc.ReportingSigning) != string(stored) {
		t.Fatalf("stored report signing after activation and module saves = %s, want %s", doc.ReportingSigning, stored)
	}
}
