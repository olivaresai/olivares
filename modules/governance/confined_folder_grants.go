// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A PERSON CONFINED TO A DEPARTMENT AND THE ORGANIZATION'S FOLDERS.
//
// A person works ONLY within their department. The organization's folders (those of
// its default workspace) are the one place outside it they reach, and only exactly as far as
// a live grant names the folder, or a folder above it, to them or to one of their group
// subjects: their own groups, and the groups filed in their department or in a department
// above it (core/auth loadDepartmentSubjects). A read grant lets them list, stat and read the
// folder; a work grant also lets them write its files and start a session in it. Nothing is
// widened: a folder of another department is never reached, an ungranted folder of the
// organization neither, and every other resource outside the department stays forbidden.

// ConfinedFolderGrants is the reader the confined Scope asks (store.ConfinedReads, entry 1):
// the folders a live grant names to who. It reads raw, the transaction it is handed, and
// nothing else, so one reader serves every engine of a process (api.UseConfinedFolderGrants).
func ConfinedFolderGrants(ctx context.Context, raw store.Scope, who store.GrantSubjects) ([]model.ID, error) {
	grants, err := folderGrantsNaming(ctx, raw, who, nil)
	if err != nil {
		return nil, err
	}
	out := make([]model.ID, 0, len(grants))
	for _, g := range grants {
		if id, err := model.ParseID(g.Scope.Ref); err == nil {
			out = append(out, id)
		}
	}
	return out, nil
}

// folderGrantsNaming returns the live folder grants whose subject is who: a grant to the
// person, or to one of their group subjects. With nodes it keeps the grants on those folders;
// without, every folder grant naming who. A grant past its end date is not live, even before
// the expiry sweep removes it.
func folderGrantsNaming(ctx context.Context, sc store.Scope, who store.GrantSubjects, nodes []string) ([]scopedGrant, error) {
	repo, err := sc.Ext(scopedGrantKind)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if clock, ok := sc.(store.TransactionClock); ok {
		at, err := clock.TransactionNow(ctx)
		if err != nil {
			return nil, err
		}
		now = at.Time()
	}
	base := []model.Filter{{Column: colSGScopeTree, Op: model.OpEq, Value: scopeFolder}}
	if nodes != nil {
		if len(nodes) == 0 {
			return nil, nil
		}
		base = append(base, model.Filter{Column: colSGScopeRef, Op: model.OpIn, Value: nodes})
	}
	var subjects [][]model.Filter
	if !who.User.IsZero() {
		subjects = append(subjects, []model.Filter{
			{Column: colSGSubjectKind, Op: model.OpEq, Value: subjectUser},
			{Column: colSGSubjectRef, Op: model.OpEq, Value: who.User.String()},
		})
	}
	if len(who.Groups) > 0 {
		// A department the person is in is among their group subjects by its own id.
		for _, kind := range []string{subjectGroup, subjectDepartment} {
			subjects = append(subjects, []model.Filter{
				{Column: colSGSubjectKind, Op: model.OpEq, Value: kind},
				{Column: colSGSubjectRef, Op: model.OpIn, Value: who.Groups},
			})
		}
	}
	var out []scopedGrant
	for _, subject := range subjects {
		q := model.Query{Limit: 500, Filters: append(append([]model.Filter{}, base...), subject...)}
		if err := store.WalkPages(ctx, repo.List, q, 100000, func(rows []model.Record) error {
			for _, r := range rows {
				if g := recToScopedGrant(r); grantCurrent(g, now) {
					out = append(out, g)
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}
