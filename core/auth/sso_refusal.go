// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "strings"

// SSORefusal is a sign-in that the identity provider completed and this server refused.
// Reason is what the sign-in page tells the person (the console's ?sso=); Why is what the
// journal tells the administrator, and it never carries an address, a code or a token. To
// every other caller it is ErrUnauthenticated (errors.Is): an API answer is that sentinel's
// fixed 401 and text, so no account state reaches it; the error's own text adds Why.
type SSORefusal struct{ Reason, Why string }

// The reasons a completed sign-in is refused, as the sign-in page names them.
const (
	// SSORefusedNoEmail: the provider vouched for no email address this server can use.
	SSORefusedNoEmail = "no_email"
	// SSORefusedOutsideScope: the provider may not vouch for this address or account here:
	// its domain is not one the provider claims, or the account is not in the organization.
	SSORefusedOutsideScope = "outside_scope"
	// SSORefusedAccount: the account cannot sign in through the provider.
	SSORefusedAccount = "account_unavailable"
	// SSORefusedInsufficientAssurance: the identity provider returned an authentication
	// context below the configured Level of Assurance floor (for example, eIDAS LoA).
	SSORefusedInsufficientAssurance = "insufficient_assurance"
)

func (e *SSORefusal) Error() string {
	if e.Why == "" {
		return ErrUnauthenticated.Error()
	}
	return ErrUnauthenticated.Error() + ": " + e.Why
}

func (e *SSORefusal) Unwrap() error { return ErrUnauthenticated }

func ssoRefused(reason, why string) error { return &SSORefusal{Reason: reason, Why: why} }

// directorySyncIDPrefix starts the external id of every account that the directory sync of
// Olivares AI Business creates and of every group it fills. The sync knows both by it: such a
// group names no provisioner of its own (its origin is empty, as a SCIM group's is), so this
// prefix is what says whose it is. The match is exact, case included.
const directorySyncIDPrefix = "idpsync:"

// refuseDirectorySyncID refuses a first sign-in whose provider sends a subject that starts with
// directorySyncIDPrefix: the new account would keep it as its external id, and that id is not the
// provider's to give.
func refuseDirectorySyncID(subject string) error {
	if !strings.HasPrefix(subject, directorySyncIDPrefix) {
		return nil
	}
	return ssoRefused(SSORefusedAccount, "the identity provider sent a subject that starts with "+directorySyncIDPrefix+", which only the directory sync gives")
}
