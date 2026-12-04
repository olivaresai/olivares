// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// grantSubjectsOf names the principal of req for their grants in its tenant.
func grantSubjectsOf(req auth.Request) store.GrantSubjects {
	return store.GrantSubjects{User: req.Principal.UserID, Groups: req.Principal.GroupsIn(req.Tenant)}
}

// confinedFolderGrant is the one exception to for three kinds of the organization's
// resources (its default workspace). An action of a person confined to a department on a
// folder of the organization, a read of a secret that agents use (its anchor), or an action on a
// shared vault (its folder) is decided by the scoped policy, and its permit stands only when it
// rests on a live grant that names the folder, or a folder above it, the secret's anchor or the
// vault, to the person or to one of their group subjects (their groups, and the departments
// they are in: core/auth). It answers that decision, or nil when the confinement must forbid: a
// resource that is none of them, any other action on a secret, no grant naming it, or a permit
// that rests on something else (a role, a tenant-wide grant).
//
// A secret granted to a department, and a vault shared with it, reach the people placed in it
// as they reach the members of a group filed in it (COURSE J9): what the administrators
// assigned to their department, and nothing else. A vault's grant is its share (viewer reads,
// editor writes, owner administers), so every action on it is the share's to decide.
//
// The grant rows are tenant policy, read with the engine's authority, as admission reads them
// (FolderGuarded), never through the person's confined Scope.
func (e *scopedEngine) confinedFolderGrant(ctx context.Context, req auth.Request, explanation *auth.DecisionExplanation) (*auth.ScopedDecision, error) {
	if req.Resource.Kind != "resource" || req.Resource.ID == "" {
		return nil, nil
	}
	folder := model.ID(req.Resource.ID)
	var grants []scopedGrant
	read := api.DetachRequestContext(ctx)
	if err := e.resolver.data.View(read, req.Tenant, func(sc store.Scope) error {
		res, err := sc.Resources().Get(read, folder)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		// A folder of the folder registry, a secret's anchor and only to be read, or a shared
		// vault; never another folder-kind Resource.
		if err != nil {
			return err
		}
		secret := auth.IsSessionSecretAnchor(res.Kind, res.URI)
		vault := res.Kind == "folder" && strings.HasPrefix(res.URI, auth.SharedVaultURIPrefix)
		if secret && req.Permission.Verb() != auth.VerbRead {
			return nil
		}
		if !secret && !vault && (res.Kind != "folder" || !strings.HasPrefix(res.URI, model.FolderRegistryURIPrefix)) {
			return nil
		}
		if !res.WorkspaceID.IsZero() {
			def, err := sc.DefaultWorkspace(read)
			if err != nil {
				return err
			}
			if res.WorkspaceID != def.ID {
				return nil // a folder of another department: never reached from this one
			}
		}
		nodes := []string{folder.String()}
		if secret || vault {
			// A secret is granted at its anchor alone, and a vault is shared at its folder alone:
			// no folder above either grants it.
			grants, err = folderGrantsNaming(read, sc, grantSubjectsOf(req), nodes)
			return err
		}
		anc, found, err := store.Ancestors(read, sc, "resource", folder, store.AncestryOptions{})
		if err != nil {
			return err
		}
		if found {
			for _, id := range anc.Folders {
				nodes = append(nodes, id.String())
			}
		}
		grants, err = folderGrantsNaming(read, sc, grantSubjectsOf(req), nodes)
		return err
	}); err != nil {
		return nil, err
	}
	if len(grants) == 0 {
		return nil, nil
	}
	var why auth.DecisionExplanation
	decision, err := e.scopedPolicy(ctx, req, &why)
	if err != nil || decision.Effect != auth.EffectGrant {
		return nil, err
	}
	named := make(map[string]bool, len(grants))
	for _, g := range grants {
		named[g.ID.String()] = true
	}
	for _, because := range why.Because {
		if named[because.GrantID] {
			if explanation != nil {
				*explanation = why
			}
			return &decision, nil
		}
	}
	return nil, nil
}
