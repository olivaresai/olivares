// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A PERSON THE DIRECTORY LISTS AGAIN.
//
// An external directory (LDAP) withdraws a person it no longer lists: the withdrawal runs the
// offboard, recorded as DirectoryWithdrawalActor of that directory. When the directory lists
// them again and verifies their sign-in, the sign-in re-admits them as SCIM re-provision does
// (readmitCustodian). Only the directory's own withdrawal is undone this way: a person an
// administrator, SCIM or an erasure removed is not re-admitted whatever the directory says.
// An erasure that anonymized the account (account_erasure.go) leaves no one here to
// recognize, so while the directory still lists that person their next sign-in makes a new
// account, with nothing of the erased one.

// directoryWithdrawalVia is the path a directory's withdrawal is recorded under, followed by
// the directory's connector reference.
const directoryWithdrawalVia = "ldap/"

// DirectoryWithdrawalActor is who a directory's own withdrawal of a person is recorded as: the
// engine, on behalf of the directory connectorRef names, since no person acted. The offboard
// writes it on the retirement record (CreatedBy), which is how a later sign-in through the same
// directory knows the removal was the directory's.
func DirectoryWithdrawalActor(connectorRef string) (Principal, error) {
	return NewSystemOperator(directoryWithdrawalVia+connectorRef, "the directory withdrew a person")
}

// withdrawnByDirectory reports whether rec, a retirement record, was last written by the
// withdrawal of the directory connectorRef names (DirectoryWithdrawalActor's actor string:
// local:<via>:<host>, whichever node wrote it). The rest after the connector is the host, which
// holds no ':', so a connector whose reference extends another's (a and a:b) is not matched.
func withdrawnByDirectory(rec model.TenantExclusion, connectorRef string) bool {
	host, ok := strings.CutPrefix(rec.CreatedBy, "local:"+directoryWithdrawalVia+connectorRef+":")
	return connectorRef != "" && rec.Kind == model.ExclusionOffboard && ok && host != "" && !strings.Contains(host, ":")
}

// directoryWithdrawal reports whether actor, an actor string, is a directory's withdrawal.
func directoryWithdrawal(actor string) bool {
	return strings.HasPrefix(actor, "local:"+directoryWithdrawalVia)
}

// readmitFromDirectory re-admits, in the sign-in preparation's own transaction, a person the
// directory withdrew and now lists again: the provider verified them and may admit people
// (AllowJIT: SCIM is not the authority); the account is one this tenant created (custody
// tenant) for this provider's subject, with an address the provider claims; it has no
// membership of the tenant now; and its retirement record was written by this directory's
// withdrawal. It is the readmission SCIM re-provision performs (readmitCustodian): a retired
// record is lifted, keeping its epoch as the account's floor so nothing granted before the
// removal authorizes the person again, and a removal whose retirement has not completed
// refuses with ErrRetirementPending. A refusal inside the preparation's transaction rolls it
// back; the preparation commits before the second factor, so a person whose second factor then
// fails stays re-admitted (a membership with the provider's default role, else the
// organization's joinRole, the record lifted, no session), as a first sign-in's provisioning
// does. She comes back with none of the local ways in she had (readmitWithPassword), and the
// account is returned as written. A person who is a member of another organization is not
// re-admitted, and any other account is left to admitToScope, unchanged.
func readmitFromDirectory(ctx context.Context, as store.AuthScope, ad ExternalLoginAdmission, user model.User, joinRole string) (model.User, joinedMembership, error) {
	scope := ad.slot.TenantID
	if !ad.slot.AllowJIT || !isTenantScope(scope) || user.CredentialCustody != model.CustodyTenant || user.CustodyTenantID != scope {
		return user, joinedMembership{}, nil
	}
	if dom := emailDomain(user.Email); dom == "" || !slices.Contains(ad.slot.ClaimedDomains, dom) {
		return user, joinedMembership{}, nil
	}
	if _, member, err := membershipOf(ctx, as, user.ID, scope); err != nil || member {
		return user, joinedMembership{}, err
	}
	rec, found, err := retirementRecord(ctx, as, user.ID, scope)
	if err != nil || !found || !withdrawnByDirectory(rec, ad.slot.ConnectorRef) {
		return user, joinedMembership{}, err
	}
	// A person who is a member of another organization signs in there with her own ways
	// in: she joins again only by consent (joinOrConsent), which a sign-in cannot give.
	if governed, err := tenantGoverned(ctx, as, user, scope); err != nil || !governed {
		return user, joinedMembership{}, err
	}
	actor, err := NewSystemOperator(directoryWithdrawalVia+ad.slot.ConnectorRef, "the directory lists a person it withdrew again")
	if err != nil {
		return model.User{}, joinedMembership{}, err
	}
	var m model.Membership
	if user, m, err = readmitWithPassword(ctx, as, actor, user, scope, ad.slot.provisionRole(joinRole), "", ""); err != nil {
		return model.User{}, joinedMembership{}, err
	}
	return user, joinedMembership{membership: m, action: "membership.readmit", actor: &actor}, nil
}
