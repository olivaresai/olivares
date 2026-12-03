// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The Community build links no SSO provider: with the environment unset or set to
// either protocol, newFederation is NoFederation (every SSO route answers 403
// edition_required), a set protocol keeps a cause naming Business, and no managed config
// can build a provider.
func TestCommunityBuildWiresNoFederation(t *testing.T) {
	for _, protocol := range []string{"", auth.ProtocolSAML, auth.ProtocolOIDC} {
		t.Run(protocol, func(t *testing.T) {
			env := map[string]string{
				"OLIVARES_SSO_PROTOCOL": protocol, "OLIVARES_OIDC_ISSUER": "https://idp.example",
				"OLIVARES_OIDC_CLIENT_ID": "olivares", "OLIVARES_OIDC_CLIENT_SECRET": "s",
			}
			fed := newFederation(func(k string) string { return env[k] }, slog.New(slog.DiscardHandler))
			absent, ok := fed.(auth.NoFederation)
			if !ok || absent.ConfiguredProtocol != protocol {
				t.Fatalf("newFederation = %#v, want NoFederation for protocol %q", fed, protocol)
			}
			if (protocol == "") != (absent.Cause == nil) || (absent.Cause != nil && !errors.Is(absent.Cause, errSSORequiresBusiness)) {
				t.Fatalf("cause = %v, want one naming Business only for a set protocol", absent.Cause)
			}
		})
	}
	if newFederationBuilder() != nil {
		t.Fatal("the Community build wired an SSO provider builder")
	}
}

// refusedAuthWrites refuses every auth write with err before it runs; reads pass through.
type refusedAuthWrites struct {
	store.Store
	err error
}

func (s refusedAuthWrites) AuthMutate(context.Context, func(store.AuthScope) error) error {
	return s.err
}

// A Community node ends SSO sessions inside promotion before leadership becomes visible, so
// write failures (including losing leadership) always refuse promotion rather than silently
// exposing live SSO sessions. A standby starts without writing and revokes Business-minted
// SSO sessions and their paired devices upon promotion.
func TestCommunityStandbyLeavesSingleSignOnSessionsToTheWriter(t *testing.T) {
	t.Run("write failures refuse promotion", func(t *testing.T) {
		quiet := slog.New(slog.DiscardHandler)
		for _, wantErr := range []error{store.ErrNotLeader, errors.New("the disk is full")} {
			failing := auth.NewAuthenticator(refusedAuthWrites{Store: loginCapStore(t), err: wantErr}, nil)
			if err := endSingleSignOnAtStart(t.Context(), failing, quiet); !errors.Is(err, wantErr) {
				t.Fatalf("endSingleSignOnAtStart with %v = %v, want %v", wantErr, err, wantErr)
			}
		}
	})

	t.Run("standby promotion revokes live SSO sessions", func(t *testing.T) {
		pg := enginetest.IsolatedPostgresSplitOwner(t)
		previous := thisEdition
		t.Cleanup(func() { thisEdition = previous })

		// Start a leader without Community SSO revocation (simulating a Business leader
		// during a rolling downgrade).
		thisEdition.withoutSingleSignOn = nil
		active := startWaitingPromotionNode(t, pg)
		if !active.store.Leader().IsLeader() {
			t.Fatal("first node did not become leader")
		}
		ctx := t.Context()
		admin, err := active.authr.BootstrapSuperadmin(ctx, "owner@example.invalid", "owner-fixture-1234")
		if err != nil {
			t.Fatal(err)
		}
		passwordToken, _, err := active.authr.Login(ctx, "owner@example.invalid", "owner-fixture-1234", "fixture")
		if err != nil {
			t.Fatal(err)
		}

		var minted, paired, ownerSSO model.AuthSession
		if err := active.store.AuthMutate(ctx, func(as store.AuthScope) error {
			ssoOnly, err := as.Users().Create(ctx, model.User{
				Email: "sso-only@example.invalid", DisplayName: "SSO only",
				Status: model.StatusActive, SsoSubject: "https://idp.move.example\x1fsso-only",
			})
			if err != nil {
				return err
			}
			newSess := func(user model.ID, amr []string, source model.ID) (model.AuthSession, error) {
				cred, err := auth.NewCredential(auth.PrefixSession)
				if err != nil {
					return model.AuthSession{}, err
				}
				return as.Sessions().Create(ctx, model.AuthSession{
					UserID: user, Selector: cred.Selector, SecretHash: cred.SecretHash,
					ExpiresAt: model.NewTimestamp(time.Now().Add(time.Hour)), AAL: 1, AMR: amr, PairingSourceID: source,
				})
			}
			if minted, err = newSess(ssoOnly.ID, []string{"sso"}, ""); err != nil {
				return err
			}
			paired, err = newSess(ssoOnly.ID, nil, minted.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := active.store.AuthMutate(ctx, func(as store.AuthScope) error {
			cred, err := auth.NewCredential(auth.PrefixSession)
			if err != nil {
				return err
			}
			ownerSSO, err = as.Sessions().Create(ctx, model.AuthSession{
				UserID: admin.ID, Selector: cred.Selector, SecretHash: cred.SecretHash,
				ExpiresAt: model.NewTimestamp(time.Now().Add(time.Hour)), AAL: 1, AMR: []string{"sso", "mfa"},
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}

		// Start a Community standby on the same PostgreSQL database: it must boot cleanly
		// without writing while the Business leader still holds the lock.
		thisEdition.withoutSingleSignOn = endSingleSignOnAtStart
		standby := startWaitingPromotionNode(t, pg)
		if standby.store.Leader().IsLeader() {
			t.Fatal("standby unexpectedly became leader while active held the lock")
		}

		// Resign the Business leader so the Community standby promotes.
		if err := active.store.Leader().Resign(ctx); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(testHangBound)
		for !standby.store.Leader().IsLeader() {
			if time.Now().After(deadline) {
				t.Fatal("Community standby did not promote after active leader resigned")
			}
			time.Sleep(25 * time.Millisecond)
		}

		// The instant leadership becomes visible, all SSO sessions and paired devices must
		// already be revoked, while the owner's password session remains valid.
		if err := standby.store.AuthView(ctx, func(as store.AuthScope) error {
			for name, want := range map[string]model.AuthSession{
				"SSO session":       minted,
				"paired device":     paired,
				"owner SSO session": ownerSSO,
			} {
				got, err := as.Sessions().Get(ctx, want.ID)
				if err != nil {
					return err
				}
				if !got.Revoked {
					t.Errorf("%s is still live after Community standby promotion", name)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := standby.authr.Authenticate(ctx, passwordToken); err != nil {
			t.Errorf("owner's password session ended on Community standby promotion: %v", err)
		}
	})
}
