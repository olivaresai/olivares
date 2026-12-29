// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A scoped grant on a group can carry an administrator's authority and its delegation, and everybody in
// the group, or in a group nested under it, holds it. So does everybody in a group filed in a department
// that such a grant names, or in one below it. Who joins such a group is raised as by an owner's role, so
// what ends with that role ends here too (endLocalWaysIn, endGivenWaysIn).
//
// The grants live in the organization's own partition and the accounts in the server's, so no transaction
// reads both: each question below is asked right before the write that needs the answer. What can come
// in between is somebody nesting the group or filing it in a department, or making a grant under their own
// ceiling. A person whom the provider signs in is asked about again at each sign-in.

// SetAdminGrantProbe installs the answer to whether one of groups (ids of tenant's groups and departments)
// is the subject of an admin-capable scoped grant, which core/auth cannot read. Call it once, before
// serving. nil, as in a build that grants nothing to groups, asks nothing.
func (a *Authenticator) SetAdminGrantProbe(probe func(ctx context.Context, tenant model.TenantID, groups []string) (bool, error)) {
	a.adminGrant = probe
}

// raisedByGrant reports whether a group of user in tenant is the subject of an admin-capable scoped grant,
// or one that joining names and user is about to be in. It answers false, and asks nobody, when the
// account has nothing for endLocalWaysIn to end. Not to be called inside a transaction.
func (a *Authenticator) raisedByGrant(ctx context.Context, user model.ID, tenant model.TenantID, joining func(context.Context, store.AuthScope) ([]model.UserGroup, error)) (bool, error) {
	if a.adminGrant == nil || !isTenantScope(tenant) {
		return false, nil
	}
	var groups []string
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		groups = nil
		u, err := as.Users().Get(ctx, user)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil || !hasLocalWaysIn(u, tenant) {
			return err
		}
		if groups, err = subjectGroupsIn(ctx, as, user, tenant); err != nil || joining == nil {
			return err
		}
		more, err := joining(ctx, as)
		if err != nil {
			return err
		}
		for _, g := range more {
			chain, err := groupChain(ctx, as, g)
			if err != nil {
				return err
			}
			groups = append(groups, chain...)
		}
		return nil
	}); err != nil || len(groups) == 0 {
		return false, err
	}
	return a.adminGrant(ctx, tenant, groups)
}

// subjectGroupsIn is what a grant in tenant can name to reach user, a member of it: their groups, and what
// those are nested under or filed in.
func subjectGroupsIn(ctx context.Context, as store.AuthScope, user model.ID, tenant model.TenantID) ([]string, error) {
	_, subjects, _, err := loadGrants(ctx, as, user, false)
	return subjects[tenant], err
}

// groupChain is what a member of g is a subject of through it: g, every group it is nested under, and the
// departments that one of those is filed in, with the departments above them.
func groupChain(ctx context.Context, as store.AuthScope, g model.UserGroup) ([]string, error) {
	var chain map[model.TenantID][]string
	cache := map[model.ID]*model.UserGroup{g.ID: &g}
	if _, err := loadGroupClosure(ctx, as, cache, &g, map[model.ID]bool{}, &chain); err != nil {
		return nil, err
	}
	err := loadFiledDepartmentSubjects(ctx, as, cache, &chain)
	return chain[g.TargetTenantID], err
}

// groupJoin is what was asked before a person joins a group by hand (localGroupJoinAuthority).
type groupJoin struct {
	// ungranted holds the groups and departments that no admin-capable scoped grant named. It is nil when
	// one did, or nobody could say, and the actor passed the owner's ceiling.
	ungranted map[string]bool
	// granted says that the join confers an admin-capable scoped grant (or adminGrant could not say),
	// so a retained token cannot add its own person even when another group already gave them one.
	granted bool
	// raises says that the join gives the person such a grant, and that none of their groups had one.
	raises bool
}

// checkChain refuses the join (ErrRoleCeiling) of an actor below owner when g has come under a group, or into
// a department, that was not asked about. The caller writes the roster in the same transaction.
func (j *groupJoin) checkChain(ctx context.Context, as store.AuthScope, actor Principal, g model.UserGroup) error {
	if j.ungranted == nil {
		return nil
	}
	chain, err := groupChain(ctx, as, g)
	if err != nil {
		return err
	}
	for _, id := range chain {
		if !j.ungranted[id] {
			j.granted, j.raises = true, true
			return checkRoleCeiling(actor, g.TargetTenantID, RoleOwner)
		}
	}
	return nil
}

// GroupGrantChain returns the grant subjects a member of groupID in tenant holds through
// it: groupID, every ancestor group, and every department one of those groups is filed in
// with the departments above it.
func (a *Authenticator) GroupGrantChain(ctx context.Context, as store.AuthScope, tenant model.TenantID, groupID model.ID) ([]string, error) {
	g, err := groupInTenant(ctx, as, tenant, groupID)
	if err != nil {
		return nil, err
	}
	return groupChain(ctx, as, g)
}

// departmentSubjects returns every grant subject a person confined to department in tenant
// holds through that placement: department and its ancestor departments, every group filed
// in any of those departments, every ancestor group of those groups, and any departments
// those ancestor groups are filed in (with their ancestors) — matching loadGrants exactly.
func departmentSubjects(ctx context.Context, as store.AuthScope, tenant model.TenantID, department model.ID) ([]string, error) {
	if department.IsZero() || !isTenantScope(tenant) {
		return nil, nil
	}
	roles := map[model.TenantID]string{tenant: RoleViewer}
	confined := map[model.TenantID]model.ID{tenant: department}
	cache := map[model.ID]*model.UserGroup{}
	seen := map[model.ID]bool{}
	var out map[model.TenantID][]string
	if err := loadDepartmentSubjects(ctx, as, roles, confined, cache, &out, func(grp *model.UserGroup) error {
		_, err := loadGroupClosure(ctx, as, cache, grp, seen, &out)
		return err
	}); err != nil {
		return nil, err
	}
	if err := loadFiledDepartmentSubjects(ctx, as, cache, &out); err != nil {
		return nil, err
	}
	return out[tenant], nil
}

// groupOwnChain returns the grant subjects that filing g into a department brings with g to
// people confined to that department or below it: g itself, every ancestor group of g, and
// any departments those ancestor groups are filed in (with their ancestors).
func groupOwnChain(ctx context.Context, as store.AuthScope, g model.UserGroup) ([]string, error) {
	g.WorkspaceID = ""
	return groupChain(ctx, as, g)
}

// GroupOwnChain is groupOwnChain for groupID in tenant.
func (a *Authenticator) GroupOwnChain(ctx context.Context, as store.AuthScope, tenant model.TenantID, groupID model.ID) ([]string, error) {
	g, err := groupInTenant(ctx, as, tenant, groupID)
	if err != nil {
		return nil, err
	}
	return groupOwnChain(ctx, as, g)
}

// DepartmentGrantChain returns every grant subject a member placed in departmentID in
// tenant holds through it: departmentID, every department above it, every group filed in
// any of those departments, and what those groups nest under or are filed in.
func (a *Authenticator) DepartmentGrantChain(ctx context.Context, as store.AuthScope, tenant model.TenantID, departmentID model.ID) ([]string, error) {
	return departmentSubjects(ctx, as, tenant, departmentID)
}

// GroupScopePeople returns every person in tenant reached by groupID (members of groupID
// and groups nested under it, plus people placed in departments those groups are filed in
// or below them). A missing or foreign group answers empty.
func (a *Authenticator) GroupScopePeople(ctx context.Context, as store.AuthScope, tenant model.TenantID, groupID model.ID) ([]model.ID, error) {
	return peopleOfGroupScope(ctx, as, tenant, groupID)
}

// PeoplePlacedInDepartment returns every person in tenant whose membership places them in
// departmentID or in a department below it.
func (a *Authenticator) PeoplePlacedInDepartment(ctx context.Context, as store.AuthScope, tenant model.TenantID, departmentID model.ID) ([]model.ID, error) {
	return peoplePlacedInDepartment(ctx, as, tenant, departmentID)
}

func peoplePlacedInDepartment(ctx context.Context, as store.AuthScope, tenant model.TenantID, department model.ID) ([]model.ID, error) {
	if department.IsZero() || !isTenantScope(tenant) {
		return nil, nil
	}
	reader, ok := as.(store.AuthPeopleScope)
	if !ok {
		return nil, errDepartmentTreeUnavailable
	}
	departments, err := reader.ReadDepartmentsUnder(ctx, tenant, []model.ID{department})
	if err != nil || len(departments) == 0 {
		return nil, err
	}
	people, err := reader.ReadPeopleIn(ctx, tenant, nil, departments, BuiltinRoles)
	if err != nil {
		return nil, err
	}
	slices.Sort(people)
	return slices.Compact(people), nil
}

// SubjectGrantGroups returns the grant subjects user currently holds in tenant.
func (a *Authenticator) SubjectGrantGroups(ctx context.Context, as store.AuthScope, user model.ID, tenant model.TenantID) ([]string, error) {
	if !isTenantScope(tenant) {
		return nil, nil
	}
	return subjectGroupsIn(ctx, as, user, tenant)
}

// IsBelowOwnerIn reports whether user's current effective role in tenant is administrator
// or lower (not owner or superadmin). Callers check it right before writing a group
// membership row that would raise the person to owner.
func (a *Authenticator) IsBelowOwnerIn(ctx context.Context, as store.AuthScope, user model.ID, tenant model.TenantID) (bool, error) {
	u, err := as.Users().Get(ctx, user)
	if err != nil {
		return false, err
	}
	if u.IsSuperadmin {
		return false, nil
	}
	grants, _, _, err := loadGrants(ctx, as, user, false)
	if err != nil {
		return false, err
	}
	return RoleCovers(RoleAdmin, grants[tenant]), nil
}

// EndLocalWaysInForGroup ends the earlier local ways into user's account when a directory
// sync addition raises them above an administrator by an admin-capable scoped grant
// (granted) or by a group mapped to owner. The caller holds user's authority lock
// (prepareUserAuthorityWrite) and calls ForgetPasskeys after the transaction commits.
func (a *Authenticator) EndLocalWaysInForGroup(ctx context.Context, as store.AuthScope, user model.ID, tenant model.TenantID, granted bool) error {
	return endLocalWaysIn(ctx, as, user, tenant, granted, false)
}

// ForgetPasskeys evicts cached passkey state for user after a committed authority write
// that retired their local ways in.
func (a *Authenticator) ForgetPasskeys(user model.ID) {
	a.forgetPasskeys(user)
}

// departmentJoinAuthority answers whether placing user into workspaceID (a department of
// tenant) confers an admin-capable scoped grant through workspaceID or one of the
// departments above it. When a.adminGrant is nil it asks nothing. Not to be called inside
// a transaction.
func (a *Authenticator) departmentJoinAuthority(ctx context.Context, actor Principal, tenant model.TenantID, user, workspaceID model.ID) (groupJoin, error) {
	if a.adminGrant == nil || workspaceID.IsZero() || !isTenantScope(tenant) {
		return groupJoin{}, nil
	}
	var (
		chain, now []string
		noMove     bool
	)
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		chain, err = departmentSubjects(ctx, as, tenant, workspaceID)
		if err != nil {
			return err
		}
		if len(chain) == 0 || user.IsZero() {
			return nil
		}
		if m, member, err := membershipOf(ctx, as, user, tenant); err != nil {
			return err
		} else if member && m.WorkspaceID == workspaceID {
			noMove = true
			return nil
		}
		now, err = subjectGroupsIn(ctx, as, user, tenant)
		return err
	}); err != nil {
		return groupJoin{}, err
	}
	if len(chain) == 0 {
		return groupJoin{}, nil
	}
	held, err := a.adminGrant(ctx, tenant, chain)
	if err != nil {
		return groupJoin{}, err
	}
	if !held {
		ungranted := make(map[string]bool, len(chain))
		for _, id := range chain {
			ungranted[id] = true
		}
		return groupJoin{ungranted: ungranted}, nil
	}
	if noMove {
		// Keeping an existing member in the same department is not a department move;
		// leaving ungranted empty (non-nil) still fails closed inside the transaction
		// if the member moved out concurrently before AuthMutate.
		return groupJoin{ungranted: map[string]bool{}}, nil
	}
	if err := checkRoleCeiling(actor, tenant, RoleOwner); err != nil {
		return groupJoin{}, err
	}
	had := false
	if len(now) > 0 {
		if had, err = a.adminGrant(ctx, tenant, now); err != nil {
			return groupJoin{}, err
		}
	}
	return groupJoin{granted: true, raises: !had}, nil
}

// checkDepartmentChain refuses placing a member in workspaceID (ErrRoleCeiling) by an
// actor below owner when workspaceID moved under a department that was not asked about.
func (j *groupJoin) checkDepartmentChain(ctx context.Context, as store.AuthScope, actor Principal, tenant model.TenantID, workspaceID model.ID) error {
	if j.ungranted == nil || workspaceID.IsZero() {
		return nil
	}
	chain, err := departmentSubjects(ctx, as, tenant, workspaceID)
	if err != nil {
		return err
	}
	for _, id := range chain {
		if !j.ungranted[id] {
			j.granted, j.raises = true, true
			return checkRoleCeiling(actor, tenant, RoleOwner)
		}
	}
	return nil
}

// EndWaysInForUsers ends earlier local ways into every account in users that is not
// already in above and is not an owner or superadmin in tenant.
func (a *Authenticator) EndWaysInForUsers(ctx context.Context, tenant model.TenantID, users []model.ID, above map[model.ID]bool) error {
	if len(users) == 0 {
		return nil
	}
	return a.endWaysInOf(ctx, tenant, func(store.AuthScope) ([]model.ID, error) {
		dedup := slices.Clone(users)
		slices.Sort(dedup)
		return slices.Compact(dedup), nil
	}, func(user model.ID, _ []string) bool { return above[user] })
}

// EndWaysInRaisedByPolicy ends the earlier local ways into the account of every member of tenant
// that raised answers for: a policy that is about to be in force, or just was, lets them
// administer. raised is told the principals their requests can carry, first the person signed in
// and then an API token of each role they can give one. It leaves an owner's account and a
// superadmin's, as a grant does.
func (a *Authenticator) EndWaysInRaisedByPolicy(ctx context.Context, tenant model.TenantID, raised func(person []Principal) bool) error {
	if !isTenantScope(tenant) {
		return nil
	}
	var users []model.ID
	if err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		users = nil
		members, err := drainList(ctx, as.Memberships().List, byEq("target_tenant_id", tenant.String(), 0))
		if err != nil {
			return err
		}
		for _, m := range members {
			u, err := as.Users().Get(ctx, m.UserID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if !hasLocalWaysIn(u, tenant) {
				continue
			}
			roles, subjects, confined, err := loadGrants(ctx, as, u.ID, u.IsSuperadmin)
			if err != nil {
				return err
			}
			if !RoleCovers(RoleAdmin, roles[tenant]) {
				continue
			}
			if raised(requestPrincipals(u.ID, tenant, roles, subjects, confined)) {
				users = append(users, u.ID)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return a.EndWaysInForUsers(ctx, tenant, users, nil)
}

// endWaysInOf ends the earlier local ways into every account that people names, in one
// transaction. It leaves an owner's and a superadmin's, and those of who was raised before:
// raised is told the account and what a grant can name to reach it.
func (a *Authenticator) endWaysInOf(ctx context.Context, tenant model.TenantID, people func(store.AuthScope) ([]model.ID, error), raised func(user model.ID, subjects []string) bool) error {
	if !isTenantScope(tenant) {
		return nil
	}
	var ended []model.ID
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		ended = nil
		if err := prepareUserAuthorityWrite(ctx, as); err != nil {
			return err
		}
		users, err := people(as)
		if err != nil {
			return err
		}
		for _, uid := range users {
			if uid.IsZero() {
				continue
			}
			u, err := as.Users().Get(ctx, uid)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if !hasLocalWaysIn(u, tenant) {
				continue
			}
			roles, subjects, _, err := loadGrants(ctx, as, uid, u.IsSuperadmin)
			if err != nil {
				return err
			}
			if !RoleCovers(RoleAdmin, roles[tenant]) || raised(uid, subjects[tenant]) {
				continue
			}
			ended = append(ended, uid)
		}
		if len(ended) == 0 {
			return nil
		}
		if err := prepareUserAuthorityWrite(ctx, as, ended...); err != nil {
			return err
		}
		for _, uid := range ended {
			if err := endLocalWaysIn(ctx, as, uid, tenant, true, false); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, uid := range ended {
		a.forgetPasskeys(uid)
	}
	return nil
}

// EndWaysInForGrantSubjects ends earlier local ways into existing accounts reached by a
// newly committed admin-capable scoped grant targeting subjectKind ("group" or
// "department") and subjectRef. Accounts already holding a subject in priorAdminSubjects
// keep what an owner gave them since.
func (a *Authenticator) EndWaysInForGrantSubjects(ctx context.Context, tenant model.TenantID, subjectKind, subjectRef string, priorAdminSubjects map[string]bool) error {
	if subjectKind != "group" && subjectKind != "department" {
		return nil
	}
	id, err := model.ParseID(subjectRef)
	if err != nil || id.IsZero() {
		return nil
	}
	return a.endWaysInOf(ctx, tenant, func(as store.AuthScope) ([]model.ID, error) {
		if subjectKind == "group" {
			return peopleOfGroupScope(ctx, as, tenant, id)
		}
		return peopleInDepartmentScope(ctx, as, tenant, id)
	}, func(_ model.ID, subjects []string) bool {
		return slices.ContainsFunc(subjects, func(s string) bool { return priorAdminSubjects[s] })
	})
}

// peopleOfGroupScope returns every person in tenant reached by groupID (members of groupID
// and groups nested under it, and people placed in departments those groups are filed in
// or below them). A missing or foreign group answers empty.
func peopleOfGroupScope(ctx context.Context, as store.AuthScope, tenant model.TenantID, groupID model.ID) ([]model.ID, error) {
	people, err := PeopleOfGroup(ctx, as, tenant, groupID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return people, err
}

// peopleInDepartmentScope returns every person in tenant reached by department (the exact
// inverse of loadGrants): people placed in department or below it, members of groups filed
// in department or below it (and groups nested under them), and people placed in any
// department where one of those descendant groups is filed (or below it).
func peopleInDepartmentScope(ctx context.Context, as store.AuthScope, tenant model.TenantID, department model.ID) ([]model.ID, error) {
	reader, ok := as.(store.AuthPeopleScope)
	if !ok {
		return nil, errDepartmentTreeUnavailable
	}
	departments, err := reader.ReadDepartmentsUnder(ctx, tenant, []model.ID{department})
	if err != nil || len(departments) == 0 {
		return nil, err
	}
	inDept := make(map[model.ID]bool, len(departments))
	for _, d := range departments {
		inDept[d] = true
	}
	all, err := drainList(ctx, as.Groups().List, byEq("target_tenant_id", tenant.String(), 0))
	if err != nil {
		return nil, err
	}
	children := make(map[model.ID][]model.UserGroup, len(all))
	var queue []model.UserGroup
	seen := map[model.ID]bool{}
	for _, g := range all {
		if !g.ParentGroupID.IsZero() {
			children[g.ParentGroupID] = append(children[g.ParentGroupID], g)
		}
		if !g.WorkspaceID.IsZero() && inDept[g.WorkspaceID] && !seen[g.ID] {
			seen[g.ID] = true
			queue = append(queue, g)
		}
	}
	var (
		groups      []model.ID
		extraPlaces []model.ID
	)
	seenPlace := map[model.ID]bool{}
	for ; len(queue) > 0; queue = queue[1:] {
		cur := queue[0]
		groups = append(groups, cur.ID)
		if !cur.WorkspaceID.IsZero() && !inDept[cur.WorkspaceID] && !seenPlace[cur.WorkspaceID] {
			seenPlace[cur.WorkspaceID] = true
			extraPlaces = append(extraPlaces, cur.WorkspaceID)
		}
		for _, child := range children[cur.ID] {
			if !seen[child.ID] {
				seen[child.ID] = true
				queue = append(queue, child)
			}
		}
	}
	if len(extraPlaces) > 0 {
		moreDepts, err := reader.ReadDepartmentsUnder(ctx, tenant, extraPlaces)
		if err != nil {
			return nil, err
		}
		for _, d := range moreDepts {
			if !inDept[d] {
				inDept[d] = true
				departments = append(departments, d)
			}
		}
	}
	people, err := reader.ReadPeopleIn(ctx, tenant, groups, departments, BuiltinRoles)
	if err != nil {
		return nil, err
	}
	slices.Sort(people)
	return slices.Compact(people), nil
}
