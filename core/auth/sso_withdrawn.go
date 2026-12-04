// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// EndSingleSignOnSessions ends every live session single sign-on minted (its methods name
// "sso"), and every device session paired from one of them, which carries no methods of its
// own. A build that does not carry single sign-on calls it when it starts: nothing there can
// verify an identity provider's sign-out, so a session that provider minted is not kept alive
// where the provider can no longer end it. Password sessions, and every other session, stay.
// One audit record per person names how many of their sessions ended. It returns that count.
func (a *Authenticator) EndSingleSignOnSessions(ctx context.Context) (int, error) {
	ended := 0
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		sessions, err := drainList(ctx, as.Sessions().List, model.Query{})
		if err != nil {
			return err
		}
		minted := map[model.ID]bool{}
		for _, s := range sessions {
			if !s.Revoked && slices.Contains(s.AMR, "sso") {
				minted[s.ID] = true
			}
		}
		// A device paired from a session single sign-on minted ends with it, and so does one
		// paired from that device.
		for grew := true; grew; {
			grew = false
			for _, s := range sessions {
				if !s.Revoked && !minted[s.ID] && !s.PairingSourceID.IsZero() && minted[s.PairingSourceID] {
					minted[s.ID] = true
					grew = true
				}
			}
		}
		// Every person whose session ends is declared before the first write, in one set, as
		// the user-authority writer requires.
		var people []model.ID
		seen := map[model.ID]bool{}
		for _, s := range sessions {
			if minted[s.ID] && !seen[s.UserID] {
				seen[s.UserID] = true
				people = append(people, s.UserID)
			}
		}
		if len(people) == 0 {
			return nil
		}
		if err := prepareUserAuthorityWrite(ctx, as, people...); err != nil {
			return err
		}
		perPerson := map[model.ID]int{}
		for _, s := range sessions {
			if !minted[s.ID] {
				continue
			}
			s.Revoked = true
			if _, err := as.Sessions().Update(ctx, s); err != nil {
				return err
			}
			perPerson[s.UserID]++
		}
		for user, n := range perPerson {
			if _, err := as.Audit().Append(ctx, model.AuditDraft{
				Actor: model.ActorSystem, ActorKind: model.ActorSystem,
				Action: "sso.sessions.ended_without_sso", TargetKind: "core.user", TargetID: user,
				Meta: map[string]any{"sessions": n},
			}); err != nil {
				return err
			}
			ended += n
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return ended, nil
}

// PasswordlessAccounts lists the active accounts that have no password: they sign in only
// through an identity provider (single sign-on, a directory). A build that carries none of
// those names them, so no account is locked out in silence; a host-local administrator gives
// one a password with `olivares admin password`.
func (a *Authenticator) PasswordlessAccounts(ctx context.Context) ([]model.User, error) {
	var out []model.User
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		users, err := drainList(ctx, as.Users().List, model.Query{})
		if err != nil {
			return err
		}
		for _, u := range users {
			if u.PasswordHash == "" && u.Status == model.StatusActive {
				out = append(out, u)
			}
		}
		return nil
	})
	return out, err
}
