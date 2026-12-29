// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import "github.com/olivaresai/olivares/core/auth"

// ApprovalPerson is the person an approval asked with p names, as «user:<id>», the only form
// governance selects a person's approval policy by and tells them from an approver with: the
// person a delegated token acts for, else the account the credential belongs to. A launch, a
// session's tool call and a hook call ask it here, so that one token names one person on all
// of them. Empty when no person is behind p.
func ApprovalPerson(p auth.Principal) string {
	person := p.UserID
	if actsFor, delegated := p.ActAs(); delegated {
		person = actsFor
	}
	if person.IsZero() {
		return ""
	}
	return "user:" + person.String()
}
