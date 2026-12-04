// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// noAdminRole is a database that refuses to list every tenant (PostgreSQL without the tenant
// inventory or the administration role, a documented setup) but still lists the visible ones.
type noAdminRole struct{ store.Store }

func (s noAdminRole) System(ctx context.Context, fn func(store.SystemScope) error) error {
	return s.Store.System(ctx, func(sys store.SystemScope) error { return fn(refusingListOrgs{sys}) })
}

type refusingListOrgs struct{ store.SystemScope }

func (refusingListOrgs) ListOrgs(context.Context) ([]model.Org, error) {
	return nil, store.ErrEnumerationNotAuthoritative
}

// A Community boot warns about a stored enabled purge schedule it does not apply on the documented
// PostgreSQL setup too, not only where every tenant can be listed.
func TestCommunityWarnsAboutStoredPurgeSchedulesWithoutTheAdminRole(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.st.Mutate(ctx, model.TenantID(h.tenantA), func(sc store.Scope) error {
		repo, err := sc.Ext("compliance.retention_policy")
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{"data_class": "agent.memory", "retention_days": int64(30), "disposition": "purge", "enabled": true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	log, buf := captureLog()
	warnStoredPurgeSchedules(ctx, noAdminRole{h.st}, h.set.complianceRecords, log)
	if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "schedules=1") {
		t.Fatalf("boot log = %q; want one warning naming the stored schedule", buf.String())
	}
}
