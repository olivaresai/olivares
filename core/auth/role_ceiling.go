// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "github.com/olivaresai/olivares/core/model"

// The cases of a role refusal the code tells apart (RoleCeilingRefusal.Case). Each is
// the stable key of its remedy on the API's envelope (error.remedy_key).
const (
	// RoleCeilingGrant: the role given is above the caller's own (ErrRoleCeiling itself).
	RoleCeilingGrant = "role_ceiling"
	// RoleCeilingPersonAbove: the person acted on holds a role above the caller's own,
	// whatever the act asks for (a lower role, a removal, a password, their sign-ins).
	RoleCeilingPersonAbove = "role_ceiling_person_above"
)

// RoleCeilingRefusal is ErrRoleCeiling for a person whose role is above the caller's:
// errors.Is(err, ErrRoleCeiling) holds, so the API answers it as role_ceiling (403) like
// every role refusal, and its text says what was refused instead of a promotion.
type RoleCeilingRefusal struct {
	// Case is RoleCeilingPersonAbove.
	Case    string
	message string
}

func (r *RoleCeilingRefusal) Error() string { return r.message }

// Is makes the refusal ErrRoleCeiling for every caller that asks.
func (r *RoleCeilingRefusal) Is(target error) bool { return target == ErrRoleCeiling }

// RemedyCase is the key of the refusal's remedy (core/api errorRemedyCase).
func (r *RoleCeilingRefusal) RemedyCase() string { return r.Case }

// Acts on a person whose role is above the caller's, as their refusal names them.
const (
	actChangeRole    = "change the role of"
	actRemove        = "remove"
	actResetPassword = "reset the password of"
	actEndSignIns    = "end the sign-ins of"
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

// lastOwnerRoleChange is ErrLastOwner for a role change: the organization's last active
// owner keeps the owner role, said as such and not as a removal.
type lastOwnerRoleChange struct{}

func (lastOwnerRoleChange) Error() string {
	return "auth: the organization's last active owner cannot be given another role"
}

func (lastOwnerRoleChange) Is(target error) bool { return target == ErrLastOwner }
