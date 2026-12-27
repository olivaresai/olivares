// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

// The cases of a role refusal the code tells apart (RoleCeilingRefusal.Case). Each is
// the stable key of its remedy on the API's envelope (error.remedy_key).
const (
	// RoleCeilingGrant: the role given is above the caller's own (ErrRoleCeiling itself).
	RoleCeilingGrant = "role_ceiling"
	// RoleCeilingPersonAbove: the person acted on holds a role above the caller's own,
	// whatever the act asks for (another role or workspace, a removal, a password, their
	// sign-ins).
	RoleCeilingPersonAbove = "role_ceiling_person_above"
	// RoleCeilingGroupAbove: the group acted on gives its people a role above the caller's
	// own, and the act takes that role from them (one person out, a lower role or none for the
	// group, its removal).
	RoleCeilingGroupAbove = "role_ceiling_group_above"
	// RoleCeilingDirectory: the organization's directory gives the person their role, so a
	// way in to their account takes an owner (checkDirectoryPerson).
	RoleCeilingDirectory = "role_ceiling_directory"
)

// RoleCeilingRefusal is ErrRoleCeiling for an act on a person, or on a group, that the
// caller's role does not reach: errors.Is(err, ErrRoleCeiling) holds, so the API answers it
// as role_ceiling (403) like every role refusal, and its text says what was refused instead
// of a promotion.
type RoleCeilingRefusal struct {
	// Case is RoleCeilingPersonAbove, RoleCeilingGroupAbove, or RoleCeilingDirectory.
	Case    string
	message string
}

func (r *RoleCeilingRefusal) Error() string { return r.message }

// Is makes the refusal ErrRoleCeiling for every caller that asks.
func (r *RoleCeilingRefusal) Is(target error) bool { return target == ErrRoleCeiling }

// RemedyCase is the key of the refusal's remedy (core/api errorRemedyCase).
func (r *RoleCeilingRefusal) RemedyCase() string { return r.Case }

// Acts on a person or a group that need a role, as their refusal names them.
const (
	actChangeRole    = "change the role of"
	actConfine       = "change the workspace of"
	actRemove        = "remove"
	actResetPassword = "reset the password of"
	actEndSignIns    = "end the sign-ins of"
	actNewLink       = "get a new invitation link for"
	actGiveWayIn     = "choose a password or get an invitation link for"
	// actTakeOut names a group, as actChangeRole and actRemove do there (checkGroupCeiling).
	actTakeOut = "take a person out of"
)

// checkPersonCeiling refuses act on a person whose role in tenant (their stored role, or
// owner for a superadmin account) is above the actor's: the same rule as checkRoleCeiling,
// answered as what it is.
func checkPersonCeiling(actor Principal, tenant model.TenantID, personRole, act string) error {
	if checkRoleCeiling(actor, tenant, personRole) == nil {
		return nil
	}
	return &RoleCeilingRefusal{
		Case:    RoleCeilingPersonAbove,
		message: "auth: cannot " + act + " a person whose role is above your own",
	}
}

// checkGroupCeiling refuses act on a group that gives its people a role above the actor's.
// That role is theirs as one given to them directly is (loadGrants), so taking it away asks
// what checkPersonCeiling asks: nobody lowers a person above themselves, whichever way the
// person came by the role. The role is judged in the group's STORED tenant. A group that
// gives no role takes none away.
func checkGroupCeiling(actor Principal, g model.UserGroup, act string) error {
	if g.MappedRole == "" || checkRoleCeiling(actor, g.TargetTenantID, g.MappedRole) == nil {
		return nil
	}
	return &RoleCeilingRefusal{
		Case:    RoleCeilingGroupAbove,
		message: "auth: cannot " + act + " a group that gives a role above your own",
	}
}

// checkDirectoryPerson refuses act, which gives actor a way in to u's account in tenant (a
// password they chose, a link on their screen), when the directory sync keeps that account
// and actor is no owner of the organization. The person's role now is no measure here: the
// directory can raise it at its next pass, up to the highest role a group gives, and the way
// in stays.
func checkDirectoryPerson(actor Principal, tenant model.TenantID, u model.User, act string) error {
	if !strings.HasPrefix(u.ExternalID, directorySyncIDPrefix) || actor.OrganizationOwnerIn(tenant) {
		return nil
	}
	return &RoleCeilingRefusal{
		Case:    RoleCeilingDirectory,
		message: "auth: cannot " + act + " a person whose role the organization's directory gives",
	}
}

// lastOwnerRoleChange is ErrLastOwner for a role change: the organization's last active
// owner keeps the owner role, said as such and not as a removal.
type lastOwnerRoleChange struct{}

func (lastOwnerRoleChange) Error() string {
	return "auth: the organization's last active owner cannot be given another role"
}

func (lastOwnerRoleChange) Is(target error) bool { return target == ErrLastOwner }
