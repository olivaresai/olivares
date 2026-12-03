// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A restore is this server moved, and its data directory may come back at another path: on a
// new machine, or beside the old one. The restore puts each subtree of the data directory back
// under the same name, so every home the product made there (a profile's own, a person's own
// home on a shared profile, a seat in its owner's custody) is there again, and it brings the
// store back as the backup holds it, so the rows still name the old path: a provider profile's
// homes, and each run's snapshot of the homes it ran in (setProfileSnapshot), which a resume, a
// move and a handoff prove against its profile (provenRunHomes). Left so, every session the
// backup carried answers 409 on the restored server, and a profile's own home reads as a home
// an administrator named.
//
// The restore names the subtrees it put elsewhere (Dependencies.RestoredHomes), and the first
// serving start, before any run is stopped, resumed or moved, rewrites those paths from where
// each subtree lay on the server that took the backup to where it lies in the data directory
// this server serves (relocateRestoredHomes). It changes only the rows of this node's execution
// environment, and a path only when it lies under a moved subtree, by that subtree's prefix,
// the same way in every row of the tenant: a run's stored home is its profile's, or its
// launcher's own, after the move exactly when it was before, so a home that names another
// person's or another profile's directory still names that one, and a path outside the moved
// subtrees is left as it is. Both are still refused as unproven homes.

// RestoredTree is a subtree of the data directory that a restore put at another path: what lay
// under From on the server that took the backup lies under To on this one.
type RestoredTree struct {
	From string
	To   string
}

// auditRestoredHomesRelocated is the audit action of a start that moved a tenant's homes after a
// restore.
const auditRestoredHomesRelocated = "sessions.provider_profile.homes_relocated"

// relocateRestoredHomes runs at start, before the restored runs are stopped and before any run is
// resumed: when a restore put data subtrees at another path (Dependencies.RestoredHomes), the
// homes this node's profiles and runs name under them move to the same place in this data
// directory, and the restore's record goes once every tenant's moved. A failure is logged and the
// record kept, so the next start tries again; until then those sessions stay refused.
func (m *Module) relocateRestoredHomes(ctx context.Context) {
	if m.rt.RestoredHomes == nil || m.Data == nil || m.rt.ApprovalRecoveryTenants == nil || !m.servesAsWriter() {
		return
	}
	trees, done, err := m.rt.RestoredHomes()
	if err != nil {
		m.warnf("sessions: the subtrees a restore moved cannot be read; the sessions it brought back are refused until the next start moves their homes", "err", redactErr(err))
		return
	}
	if done == nil {
		return // nothing was restored elsewhere
	}
	env, err := m.localEnvironment()
	if err != nil {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: cannot list the tenants whose homes a restore moved; the next start tries again", "err", redactErr(err))
		return
	}
	profiles, runs, err := m.relocateHomes(ctx, tenants, env, trees)
	if err != nil {
		m.warnf("sessions: the homes a restore moved could not be moved in the store; the next start tries again", "err", redactErr(err))
		return
	}
	if profiles+runs > 0 && m.log != nil {
		m.log.Info("sessions: the homes a restore moved now name this data directory", "profiles", profiles, "runs", runs)
	}
	done()
}

// relocateHomes rewrites, in every tenant of tenants, the homes of the provider profiles of
// environment env and the homes stored on its runs that lie under the From of one of trees, to the
// same place under its To (canonical: links in it are resolved), in one transaction per tenant
// with one audit record naming what moved. It returns how many profiles and runs it changed.
func (m *Module) relocateHomes(ctx context.Context, tenants []model.TenantID, env string, trees []RestoredTree) (profiles, runs int, err error) {
	var moves []RestoredTree
	for _, t := range trees {
		from, to := filepath.Clean(t.From), filepath.Clean(t.To)
		if !filepath.IsAbs(from) || !filepath.IsAbs(to) {
			return 0, 0, fmt.Errorf("a restored subtree is named by a relative path (%q to %q)", t.From, t.To)
		}
		canonical, err := plannedAccountRoot(to)
		if err != nil {
			return 0, 0, fmt.Errorf("the restored subtree %s cannot be resolved: %w", to, err)
		}
		if canonical != from {
			moves = append(moves, RestoredTree{From: from, To: canonical})
		}
	}
	if len(moves) == 0 {
		return 0, 0, nil
	}
	for _, tenant := range tenants {
		var p, r int
		err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			var err error
			if p, err = relocateProfileHomes(ctx, sc, env, moves); err != nil {
				return err
			}
			if r, err = relocateRunHomes(ctx, sc, env, moves); err != nil {
				return err
			}
			if p+r == 0 {
				return nil
			}
			moved := make([]map[string]string, 0, len(moves))
			for _, mv := range moves {
				moved = append(moved, map[string]string{"from": mv.From, "to": mv.To})
			}
			event, err := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: model.ActorSystem, ActorKind: model.ActorSystem,
				Action: auditRestoredHomesRelocated, TargetKind: providerProfileKind,
				Meta: map[string]any{"profiles": p, "runs": r, "moved": moved},
			})
			if err == nil && event.Seq == 0 {
				return errors.New("the move of the restored homes was not recorded")
			}
			return err
		})
		if err != nil {
			return profiles, runs, fmt.Errorf("the homes of tenant %s could not be moved: %w", tenant, err)
		}
		profiles, runs = profiles+p, runs+r
	}
	return profiles, runs, nil
}

// relocatedHome is p moved by the first of moves whose From holds it, and whether it moved.
func relocatedHome(p string, moves []RestoredTree) (string, bool) {
	if p == "" || !filepath.IsAbs(p) {
		return p, false
	}
	for _, mv := range moves {
		if !within(mv.From, p) {
			continue
		}
		rel, err := filepath.Rel(mv.From, p)
		if err != nil {
			continue
		}
		return filepath.Join(mv.To, rel), true
	}
	return p, false
}

// relocateProfileHomes moves the homes of every provider profile of environment env in sc's
// tenant (any state), and the uniqueness key of a live one's configuration home with them.
func relocateProfileHomes(ctx context.Context, sc store.Scope, env string, moves []RestoredTree) (int, error) {
	repo, err := sc.Ext(providerProfileKind)
	if errors.Is(err, store.ErrUnknownEntity) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	q := model.Query{Filters: []model.Filter{eq(colPPEnvRef, env)}, Limit: accountNamePageSize}
	err = forEachPage(ctx, repo, q, func(rec model.Record) error {
		configHome, configMoved := relocatedHome(rec.String(colPPConfigHome), moves)
		userHome, userMoved := relocatedHome(rec.String(colPPUserHome), moves)
		if !configMoved && !userMoved {
			return nil
		}
		rec[colPPConfigHome], rec[colPPUserHome] = configHome, userHome
		if configMoved && strings.HasPrefix(rec.String(colPPHomeSlot), homeSlotVersion+homeSlotSep) {
			rec[colPPHomeSlot] = activeHomeSlot(rec.String(colPPEnvRef), rec.String(colPPDriver), configHome)
		}
		if _, err := repo.Update(ctx, rec); err != nil {
			return err
		}
		n++
		return nil
	})
	return n, err
}

// relocateRunHomes moves the homes stored on every run of environment env in sc's tenant.
func relocateRunHomes(ctx context.Context, sc store.Scope, env string, moves []RestoredTree) (int, error) {
	repo, err := sc.Ext(runKind)
	if errors.Is(err, store.ErrUnknownEntity) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	q := model.Query{Filters: []model.Filter{eq(colRunProfileEnvRef, env), {Column: colRunProfileConfigHome, Op: model.OpNotNull}},
		Limit: accountNamePageSize}
	err = forEachPage(ctx, repo, q, func(rec model.Record) error {
		configHome, configMoved := relocatedHome(rec.String(colRunProfileConfigHome), moves)
		userHome, userMoved := relocatedHome(rec.String(colRunProfileUserHome), moves)
		if !configMoved && !userMoved {
			return nil
		}
		rec[colRunProfileConfigHome], rec[colRunProfileUserHome] = configHome, userHome
		if _, err := repo.Update(ctx, rec); err != nil {
			return err
		}
		n++
		return nil
	})
	return n, err
}

// forEachPage calls fn with each row q lists, page by page (by id, so a row fn updates keeps its
// place); a page is read whole before fn sees its rows.
func forEachPage(ctx context.Context, repo store.GenericRepo, q model.Query, fn func(model.Record) error) error {
	for {
		rows, page, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := fn(row); err != nil {
				return err
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return nil
		}
		q.Cursor = page.Cursor
	}
}
