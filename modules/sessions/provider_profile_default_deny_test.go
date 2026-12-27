// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestOrganizationProfileDefaultDenyEveryDoor(t *testing.T) {
	for _, wired := range []bool{false, true} {
		name := "nil"
		if wired {
			name = "wired"
		}
		t.Run(name, func(t *testing.T) {
			f := newMoveFixture(t, WithProviderSecretVault(newFakeVault()))
			// An installed tool without a vendor login selects this organization key.
			// Pin a real, reusable profile so main reaches it successfully rather
			// than failing for an unrelated missing sign-in probe.
			f.m.ToolLogin = (&loginStub{installed: map[string]bool{"claude": true}, signedIn: map[string]bool{}}).status
			key := addRecord(t, f.m, f.tenant, ProviderKindAnthropic, "Organization key", "", "sk-ant-fixture-0123456789")
			if err := f.m.Data.Mutate(context.Background(), f.tenant, func(sc store.Scope) error {
				rec, err := findProfileRec(context.Background(), sc, f.a)
				if err != nil {
					return err
				}
				repo, err := sc.Ext(providerProfileKind)
				if err != nil {
					return err
				}
				rec[colPPAuthSource], rec[colPPProviderRecordRef] = AuthSourceManagedInjection, key.Ref
				_, err = repo.Update(context.Background(), rec)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if preview, err := f.m.PreviewProfile(context.Background(), f.tenant, "claude"); err != nil || preview.Profile.Ref != f.a {
				t.Fatalf("resolve fixture = %+v, %v; want organization profile %s", preview, err, f.a)
			}
			if wired {
				f.m.rt.ProfileAccess = &fakeProfileAccess{}
			} else {
				f.m.rt.ProfileAccess = nil
			}
			authenticate := func(token string) auth.Principal {
				p, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), token)
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			member := authenticate(f.h.userToken(f.admin, f.tenant, "member@p10.test", auth.RoleEditor))
			administrator := authenticate(f.admin)
			f.m.WorkAuthorizer = auth.NewAuthorizer(nil)
			mc := api.ModuleContext{Tenant: f.tenant, Principal: member}
			ctx := context.Background()
			t.Run("caller", func(t *testing.T) {
				if err := f.m.callerMayUse(ctx, f.tenant, member, f.a, "claude"); !errors.Is(err, ErrProfileNotAssigned) {
					t.Fatalf("member reaches unassigned organization profile: %v", err)
				}
			})
			t.Run("single-operator-managed-key", func(t *testing.T) {
				count := f.m.ActiveUserCount
				t.Cleanup(func() { f.m.ActiveUserCount = count })
				f.m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
				if err := f.m.callerMayUse(ctx, f.tenant, member, f.a, "claude"); !errors.Is(err, ErrProfileNotAssigned) {
					t.Fatalf("unassigned managed key on a one-person server = %v, want refusal", err)
				}
			})
			t.Run("named-tool", func(t *testing.T) {
				if err := f.m.requireNamedTool(ctx, mc, "claude"); !errors.Is(err, ErrProfileNotAssigned) {
					t.Fatalf("member reaches unassigned tool: %v", err)
				}
			})
			t.Run("list", func(t *testing.T) {
				got, err := visibleTo(ctx, f.m, mc, []string{f.a}, func(ref string) (string, string) { return ref, "claude" })
				if err != nil || len(got) != 0 {
					t.Fatalf("member sees organization profile: %v, %v", got, err)
				}
			})
			t.Run("resolve", func(t *testing.T) {
				got, err := f.m.decideLaunch(ctx, mc, "claude", launchResolve)
				if !errors.Is(err, ErrProfileNotAssigned) {
					t.Fatalf("organization resolve = %+v, %v; want refusal", got, err)
				}
			})
			t.Run("administrator", func(t *testing.T) {
				if err := f.m.callerMayUse(ctx, f.tenant, administrator, f.a, "claude"); err != nil {
					t.Fatalf("administrator refused: %v", err)
				}
			})
			// The same doors must continue to admit a person's own account and a
			// deliberately shared account, without admitting another person's login.
			for _, kind := range []string{"own", "other", "shared"} {
				t.Run(kind, func(t *testing.T) {
					owner := ""
					if kind == "own" {
						owner = member.UserID.String()
					}
					if kind == "other" {
						owner = model.NewID().String()
					}
					// The owner column names an account: written as the engine writes it, with
					// that account's authority pinned (auth.FencedWrite).
					var owners []model.ID
					if owner != "" {
						owners = append(owners, model.ID(owner))
					}
					mutate := func(write func(store.Scope) error) error { return f.m.Data.Mutate(ctx, f.tenant, write) }
					if err := auth.FencedWrite(ctx, f.m.Standing, f.tenant, owners, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
						rec, err := findProfileRec(ctx, sc, f.a)
						if err != nil {
							return err
						}
						repo, err := sc.Ext(providerProfileKind)
						if err != nil {
							return err
						}
						rec[colPPOwnerRef], rec[colPPSharedProvider] = owner, kind == "shared"
						if kind == "shared" {
							// Under the single per-key rule, a shared key-backed account requires
							// its bound organization key to be shared as well.
							rec[colPPAuthSource], rec[colPPProviderRecordRef] = AuthSourceManagedInjection, key.Ref
							if pr, perr := findProviderRecordRec(ctx, sc, key.Ref); perr == nil {
								prRepo, rerr := sc.Ext(providerRecordKind)
								if rerr != nil {
									return rerr
								}
								pr[colPRShared] = true
								if _, uerr := prRepo.Update(ctx, pr); uerr != nil {
									return uerr
								}
							}
						} else {
							// A personal account cannot bind to an organization key; clear the
							// organization key binding when converting the fixture row to own/other.
							rec[colPPAuthSource], rec[colPPProviderRecordRef] = AuthSourceAccountHome, ""
						}
						_, err = repo.Update(ctx, rec)
						return err
					}); err != nil {
						t.Fatal(err)
					}
					err := f.m.callerMayUse(ctx, f.tenant, member, f.a, "claude")
					if kind == "other" {
						if !errors.Is(err, ErrProfileNotAssigned) {
							t.Fatalf("another person's account admitted: %v", err)
						}
					} else if err != nil {
						t.Fatalf("%s account refused: %v", kind, err)
					}
					visible, listErr := visibleTo(ctx, f.m, mc, []string{f.a}, func(ref string) (string, string) { return ref, "claude" })
					if listErr != nil || (len(visible) == 1) != (kind != "other") {
						t.Fatalf("%s list = %v, %v", kind, visible, listErr)
					}
					if kind == "other" {
						if err := f.m.callerMayUse(ctx, f.tenant, administrator, f.a, "claude"); !errors.Is(err, ErrProfileNotAssigned) {
							t.Fatalf("administrator reaches another person's login: %v", err)
						}
					} else if err := f.m.requireNamedTool(ctx, mc, "claude"); err != nil {
						t.Fatalf("%s tool refused: %v", kind, err)
					}
				})
			}
		})
	}
}
