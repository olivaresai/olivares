// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ActorRoles reads the role label of each user id in tenant (such as "superadmin",
// "owner", "admin", "editor", "viewer") for upgrade notices on owned folders.
type ActorRoles func(ctx context.Context, tenant model.TenantID, users []model.ID) (map[model.ID]string, error)

// UseActorRoles binds the role reader before the module serves. Without it,
// upgrade notices fall back to "administrator".
func (m *Module) UseActorRoles(roles ActorRoles) { m.actorRoles = roles }

const (
	opUpgradeApprovalReset  = "upgrade-approval-reset"
	unknownPreUpgradeSetter = "unknown"
	fallbackUpgradeRole     = "administrator"
)

// reconcileOwnedFolderApprovals runs once per owned folder at startup, before any
// waiting launch is resumed: on a folder whose Resource.Owner is a person (user:<id>),
// any setup command or approval (setup or project-config) that the owner did not set
// or approve stops counting, keeps the stored command text untouched, touches no file
// on disk, records an audit entry, and surfaces "not approved, set by <role> before
// the upgrade" to the owner so they can approve or clear it themselves.
//
// The pass is idempotent: once an owned folder's non-owner approvals have been cleared
// and its provenance recorded, subsequent starts leave the row and ledger untouched.
func (m *Module) reconcileOwnedFolderApprovals(ctx context.Context) {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil || !m.servesAsWriter() {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: could not list tenants to reconcile owned folder approvals; the next start tries again", "err", redactErr(err))
		return
	}
	for _, tenant := range tenants {
		if err := m.reconcileTenantOwnedFolderApprovals(ctx, tenant); err != nil {
			m.warnf("sessions: could not reconcile owned folder approvals for tenant; the next start tries again",
				"tenant", tenant.String(), "err", redactErr(err))
		}
	}
}

type ownedFolderUpgradeCandidate struct {
	id                    model.ID
	ref                   string
	owner                 string
	setupCommand          string
	setupApprovedBy       string
	setupSetBy            string
	setupNotice           string
	projectConfigBy       string
	needsAuditLookup      bool
	nonOwnerSetupApproval bool
	nonOwnerPCApproval    bool
}

func (m *Module) reconcileTenantOwnedFolderApprovals(ctx context.Context, tenant model.TenantID) error {
	var candidates []ownedFolderUpgradeCandidate
	needAuditWalk := false
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		cursor := ""
		for {
			recs, page, err := repo.List(ctx, model.Query{Limit: workspaceRegistryScanPage, Cursor: cursor})
			if err != nil {
				return err
			}
			for _, rec := range recs {
				id := model.ID(rec.String(model.ColID))
				res, rerr := sc.Resources().Get(ctx, id)
				if errors.Is(rerr, store.ErrNotFound) {
					continue
				}
				if rerr != nil {
					return rerr
				}
				if !strings.HasPrefix(res.Owner, personalOwnerPrefix) {
					continue
				}
				cmd := rec.String(colWsSetupCommand)
				setupActor := rec.String(colWsSetupActor)
				setupSetBy := rec.String(colWsSetupSetBy)
				setupNotice := rec.String(colWsSetupNotice)
				pcActor := rec.String(colWsProjectConfigActor)

				nonOwnerSetup := setupActor != "" && setupActor != res.Owner
				nonOwnerPC := pcActor != "" && pcActor != res.Owner
				needsLookup := cmd != "" && setupSetBy == "" && setupNotice == ""
				if !nonOwnerSetup && !nonOwnerPC && !needsLookup {
					continue
				}
				if needsLookup {
					needAuditWalk = true
				}
				candidates = append(candidates, ownedFolderUpgradeCandidate{
					id:                    id,
					ref:                   rec.String(colWsRef),
					owner:                 res.Owner,
					setupCommand:          cmd,
					setupApprovedBy:       setupActor,
					setupSetBy:            setupSetBy,
					setupNotice:           setupNotice,
					projectConfigBy:       pcActor,
					needsAuditLookup:      needsLookup,
					nonOwnerSetupApproval: nonOwnerSetup,
					nonOwnerPCApproval:    nonOwnerPC,
				})
			}
			if !page.HasMore || page.Cursor == "" || page.Cursor == cursor {
				break
			}
			cursor = page.Cursor
		}
		return nil
	})
	if err != nil || len(candidates) == 0 {
		return err
	}

	latestSetupSetter := map[model.ID]string{}
	if needAuditWalk {
		if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
				if ev.Action == "sessions.workspace.configure-setup" && ev.TargetKind == workspaceKind && !ev.TargetID.IsZero() {
					latestSetupSetter[ev.TargetID] = ev.Actor
				}
				return nil
			})
		}); err != nil {
			return err
		}
	}

	// Collect all non-owner user IDs we may need role labels for in one lookup.
	userIDs := collectCandidateActorUserIDs(candidates, latestSetupSetter)
	roles := map[model.ID]string{}
	if len(userIDs) > 0 && m.actorRoles != nil {
		if resolved, rerr := m.actorRoles(ctx, tenant, userIDs); rerr == nil {
			roles = resolved
		} else {
			m.warnf("sessions: could not read actor roles for owned folder upgrade notice; using fallback label", "tenant", tenant.String(), "err", redactErr(rerr))
		}
	}

	for _, c := range candidates {
		if err := m.applyOwnedFolderApprovalUpgrade(ctx, tenant, c, latestSetupSetter[c.id], roles); err != nil {
			return err
		}
	}
	return nil
}

func collectCandidateActorUserIDs(candidates []ownedFolderUpgradeCandidate, latestSetter map[model.ID]string) []model.ID {
	seen := map[model.ID]bool{}
	var ids []model.ID
	addActor := func(actor, owner string) {
		if actor == "" || actor == owner || !strings.HasPrefix(actor, personalOwnerPrefix) {
			return
		}
		id, err := model.ParseID(strings.TrimPrefix(actor, personalOwnerPrefix))
		if err != nil || id.IsZero() || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for _, c := range candidates {
		addActor(c.setupApprovedBy, c.owner)
		addActor(c.projectConfigBy, c.owner)
		addActor(latestSetter[c.id], c.owner)
	}
	return ids
}

func upgradeRoleLabel(actor string, roles map[model.ID]string) string {
	if strings.HasPrefix(actor, personalOwnerPrefix) {
		if id, err := model.ParseID(strings.TrimPrefix(actor, personalOwnerPrefix)); err == nil {
			if role := strings.TrimSpace(roles[id]); role != "" {
				return role
			}
		}
	}
	return fallbackUpgradeRole
}

func upgradeNoticeMessage(role string) string {
	return fmt.Sprintf("not approved, set by %s before the upgrade", role)
}

func (m *Module) applyOwnedFolderApprovalUpgrade(ctx context.Context, tenant model.TenantID, c ownedFolderUpgradeCandidate, auditSetter string, roles map[model.ID]string) error {
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := lockWorkspaceRec(ctx, repo, c.ref)
		if err != nil {
			var missing *runErr
			if errors.As(err, &missing) && missing.status == http.StatusNotFound {
				return nil
			}
			return err
		}
		id := model.ID(rec.String(model.ColID))
		res, err := sc.Resources().Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		owner := res.Owner
		if !strings.HasPrefix(owner, personalOwnerPrefix) {
			return nil
		}

		cmd := rec.String(colWsSetupCommand)
		setupActor := rec.String(colWsSetupActor)
		setupSetBy := rec.String(colWsSetupSetBy)
		setupNotice := rec.String(colWsSetupNotice)
		pcActor := rec.String(colWsProjectConfigActor)

		nonOwnerSetup := setupActor != "" && setupActor != owner
		nonOwnerPC := pcActor != "" && pcActor != owner

		var setupCulprit string
		if cmd != "" && setupSetBy == "" && setupNotice == "" {
			switch {
			case auditSetter != "" && auditSetter != owner:
				setupCulprit = auditSetter
			case auditSetter == owner:
				// Owner set the command themselves; only a non-owner approval needs clearing.
			case setupActor == owner:
				// Owner approved the command before setup_set_by existed.
			case nonOwnerSetup:
				setupCulprit = setupActor
			default:
				setupCulprit = unknownPreUpgradeSetter
			}
		}
		if nonOwnerSetup && setupCulprit == "" {
			setupCulprit = setupActor
		}

		changed := false
		needAudit := false
		meta := map[string]any{"owner": owner}

		if nonOwnerSetup || setupCulprit != "" {
			if nonOwnerSetup {
				rec[colWsSetupHash] = nil
				rec[colWsSetupActor] = nil
				rec[colWsSetupAt] = nil
				meta["setup_approval_revoked"] = true
				meta["previous_setup_approved_by"] = setupActor
			}
			role := upgradeRoleLabel(setupCulprit, roles)
			if cmd != "" {
				rec[colWsSetupNotice] = upgradeNoticeMessage(role)
				rec[colWsSetupSetBy] = setupCulprit
				meta["setup_notice_role"] = role
				if setupCulprit != "" {
					meta["previous_setup_actor"] = setupCulprit
				}
			}
			changed = true
			needAudit = true
		} else if cmd != "" && setupSetBy == "" {
			// Owner's own pre-upgrade command stays intact and approved; stamp owner provenance
			// so future restarts skip the audit walk.
			rec[colWsSetupSetBy] = owner
			changed = true
		}

		if nonOwnerPC {
			role := upgradeRoleLabel(pcActor, roles)
			rec[colWsProjectConfigHash] = nil
			rec[colWsProjectConfigActor] = nil
			rec[colWsProjectConfigAt] = nil
			rec[colWsProjectConfigNotice] = upgradeNoticeMessage(role)
			meta["project_config_approval_revoked"] = true
			meta["previous_project_config_approved_by"] = pcActor
			meta["project_config_notice_role"] = role
			changed = true
			needAudit = true
		}

		if !changed {
			return nil
		}
		if _, err := repo.Update(ctx, rec); err != nil {
			return err
		}
		if !needAudit {
			return nil
		}
		return appendWorkspaceAudit(ctx, sc, wsMutationInput{
			workspaceID:  id,
			workspaceRef: c.ref,
			op:           opUpgradeApprovalReset,
			path:         rec.String(colWsRootPath),
			contentHash:  sha256Hex([]byte(cmd)),
			meta:         meta,
		})
	})
}
