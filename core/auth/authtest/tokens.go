// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package authtest

import (
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// Exchange returns an API token of the person who holds session, with scope («read» or
// «write»), as a script of theirs gets one for it.
func Exchange(t testing.TB, a *auth.Authenticator, session, scope string) string {
	t.Helper()
	person, err := a.Authenticate(t.Context(), session)
	if err != nil {
		t.Fatalf("authtest: read the session to exchange: %v", err)
	}
	issued, err := a.ExchangeToken(t.Context(), person, auth.ExchangeRequest{
		SubjectToken: session, SubjectTokenType: auth.TokenTypeAccessToken, Scope: []string{scope},
	})
	if err != nil {
		t.Fatalf("authtest: exchange a session: %v", err)
	}
	return issued.AccessToken
}
