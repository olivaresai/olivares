// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/residency"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// accessAdoptionInterval is how often the active writer looks for a tenant whose folder
// access is not adopted yet: one an edition opened by a license since the last pass, or a
// tenant made since. A pass over tenants that are all adopted reads the tenant list only.
const accessAdoptionInterval = 15 * time.Second

// folderAccessAdoption adopts each tenant's folder access once, where the edition
// authors folder grants (modules/governance access_adoption.go): the editors
// and viewers keep, as grants, the folders they reached, and from then on a folder is
// reached below an administrator only through a grant (step 5). Community adopts nothing.
type folderAccessAdoption struct {
	gov       *governance.Module
	sessions  *sessions.Module
	authr     *auth.Authenticator
	authz     *auth.Authorizer
	listOrgs  sessionOrgLister
	residency *residency.Registry
	log       *slog.Logger
	// adopted are the tenants seen adopted: a marker is never removed, so they are not
	// asked again.
	adopted map[model.TenantID]bool
	// since is when default-deny began on this server, once read: it never changes.
	since model.Timestamp
}

// folderAccessAdoption is nil for a composition without folders or grants.
func (b *bootState) folderAccessAdoption() *folderAccessAdoption {
	if b.set.gov == nil || b.set.sessions == nil || b.authr == nil || b.authz == nil {
		return nil
	}
	return &folderAccessAdoption{
		gov: b.set.gov, sessions: b.set.sessions, authr: b.authr, authz: b.authz,
		listOrgs: func(ctx context.Context) ([]model.Org, error) {
			var orgs []model.Org
			err := b.st.System(ctx, func(sys store.SystemScope) (err error) {
				orgs, err = sys.ListOrgs(ctx)
				return err
			})
			return orgs, err
		},
		residency: b.residencyReg, log: b.log, adopted: map[model.TenantID]bool{},
	}
}

// pass adopts every tenant this region serves that is not adopted yet. A tenant whose
// adoption fails is left as it was, its folders reached as before, and is tried again at
// the next pass.
func (a *folderAccessAdoption) pass(ctx context.Context) {
	if !a.gov.AdoptsFolderAccess() {
		return
	}
	if a.since.IsZero() {
		since, err := a.gov.FolderAccessSince(ctx)
		if err != nil {
			a.log.Warn("access adoption: could not read when default-deny began; folders are reached as before until a later pass", "err", err)
			return
		}
		a.since = since
	}
	orgs, err := a.listOrgs(ctx)
	if err != nil {
		a.log.Warn("access adoption: could not list the tenants; folders are reached as before until a later pass", "err", err)
		return
	}
	for _, org := range orgs {
		tenant, parseErr := model.ParseTenantID(org.ID.String())
		if parseErr != nil || tenant.IsZero() || tenant.IsSystem() || a.adopted[tenant] {
			continue
		}
		if a.residency != nil && !a.residency.Serves(org.DataRegion) {
			continue
		}
		people := func(ctx context.Context) ([]auth.Principal, error) {
			// At the highest assurance, as an access review asks: a reach kept must not be
			// under-reported because of how the person signed in last.
			return a.authr.TenantPrincipals(ctx, tenant, auth.AAL3)
		}
		authorize := func(q auth.Request) auth.Decision { return a.authz.Authorize(ctx, q) }
		written, adopted, err := a.sessions.AdoptFolderAccess(ctx, tenant, a.gov, a.since, people, authorize)
		if err != nil {
			a.log.Warn("access adoption: a tenant's folder access could not be adopted; its folders are reached as before until a later pass",
				"tenant", tenant.String(), "err", err)
			continue
		}
		if adopted {
			a.adopted[tenant] = true
		}
		if written > 0 {
			a.log.Info("access adoption: the folders people reached are now granted to them; a folder is reached below an administrator only through a grant",
				"tenant", tenant.String(), "grants", written)
		}
	}
}

// run passes every accessAdoptionInterval while this process is the active writer, until
// ctx ends.
func (a *folderAccessAdoption) run(ctx context.Context, active func() bool) {
	ticker := time.NewTicker(accessAdoptionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if active() {
			a.pass(ctx)
		}
	}
}
