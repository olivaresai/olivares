// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"maps"
	"testing"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func f2aPhysicalProof(t *testing.T, cfg store.Config) (directoryWriterControlState, userAuthorityCoverage, map[model.TenantID]int64) {
	t.Helper()
	ctx := context.Background()
	db, err := openDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dia, _ := dialect.New(cfg.Engine)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	state, err := readDirectoryWriterControlState(ctx, tx, dia)
	if err != nil {
		t.Fatal(err)
	}
	if err := dia.BindTenant(ctx, tx, model.SystemTenantID); err != nil {
		t.Fatal(err)
	}
	h, err := readUserAuthorityCoverage(ctx, tx, dia)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture's tenant list is discoverable through membership targets under
	// SYSTEM; G itself is still read on each exact tenant binding.
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT target_tenant_id FROM "+directoryWriterRelation(dia, membershipDescriptor.Table))
	if err != nil {
		t.Fatal(err)
	}
	var tenants []model.TenantID
	for rows.Next() {
		var id model.TenantID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		tenants = append(tenants, id)
	}
	if err := closeCoreDirectoryRows(rows); err != nil {
		t.Fatal(err)
	}
	g := map[model.TenantID]int64{}
	for _, tenant := range tenants {
		if err := dia.BindTenant(ctx, tx, tenant); err != nil {
			t.Fatal(err)
		}
		epoch, found, err := readDirectoryEpochRow(ctx, tx, dia, tenant)
		if err != nil || !found {
			t.Fatalf("fixture G: %v", err)
		}
		g[tenant] = epoch.Version
	}
	return state, h, g
}

func TestUserAuthorityAcknowledgementClassifierPinsProtocolAndCoverage(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			s, cfg, _, tenants := f2aFreshTarget(t, engine)
			authority, err := openDirectoryActivationAuthority(ctx, s, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if authority.closeOwner {
				defer authority.ownerDB.Close()
			}
			observed, err := runDirectoryActivation(ctx, s, authority, 1, false)
			if err != nil {
				t.Fatal(err)
			}
			attempt := observed
			attempt.prestate = directoryWriterControlState{Mode: directoryWriterStaged, ExpectedGeneration: 1, CoverageProtocol: coverageProtocolLegacy}
			if !directoryActivationTargetMatches(attempt, observed) {
				t.Fatal("real locked target proof did not reconcile")
			}
			for _, part := range []string{"protocol", "H", "G"} {
				changed := observed
				switch part {
				case "protocol":
					changed.state.CoverageProtocol = coverageProtocolLegacy
				case "H":
					changed.users.Missing = []model.ID{model.NewID()}
				case "G":
					changed.inventory.Epochs = maps.Clone(observed.inventory.Epochs)
					changed.inventory.Epochs[tenants[0]]++
				}
				if directoryActivationTargetMatches(attempt, changed) {
					t.Fatalf("tuple-only classifier ignored %s", part)
				}
			}
		})
	}
}
