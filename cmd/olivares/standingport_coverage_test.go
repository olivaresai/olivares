// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

type stubStandingOnlyReader struct {
	standing map[model.ID]auth.Standing
	err      error
}

func (s *stubStandingOnlyReader) Standing(_ context.Context, _ model.TenantID, _ []model.ID) (map[model.ID]auth.Standing, error) {
	return s.standing, s.err
}

type stubFullStandingReader struct {
	standing      map[model.ID]auth.Standing
	standingErr   error
	extIDsOut     []model.ID
	extIDsErr     error
	aliasesOut    []model.ID
	aliasesErr    error
	contentOut    auth.Correlation
	contentErr    error
	ownerKeysOut  auth.Correlation
	ownerKeysErr  error
	seenExtIDs    []string
	seenAliases   auth.Aliases
	seenDoc       auth.Document
	seenOwnerKeys []auth.QualifiedKey
}

func (s *stubFullStandingReader) Standing(_ context.Context, _ model.TenantID, _ []model.ID) (map[model.ID]auth.Standing, error) {
	return s.standing, s.standingErr
}

func (s *stubFullStandingReader) AccountsByExternalID(_ context.Context, externalIDs []string) ([]model.ID, error) {
	s.seenExtIDs = append([]string(nil), externalIDs...)
	return s.extIDsOut, s.extIDsErr
}

func (s *stubFullStandingReader) AccountsByAlias(_ context.Context, aliases auth.Aliases) ([]model.ID, error) {
	s.seenAliases = aliases
	return s.aliasesOut, s.aliasesErr
}

func (s *stubFullStandingReader) CorrelateContent(_ context.Context, _ model.TenantID, doc auth.Document, _ auth.CensusLimits) (auth.Correlation, error) {
	s.seenDoc = doc
	return s.contentOut, s.contentErr
}

func (s *stubFullStandingReader) CorrelateOwnerKeys(_ context.Context, _ model.TenantID, keys []auth.QualifiedKey) (auth.Correlation, error) {
	s.seenOwnerKeys = append([]auth.QualifiedKey(nil), keys...)
	return s.ownerKeysOut, s.ownerKeysErr
}

func TestStandingPortStandingCoverage(t *testing.T) {
	tenant := model.TenantID("tenant-1")
	users := []model.ID{"user-1", "user-2"}
	boom := errors.New("standing backend failed")
	wantMap := map[model.ID]auth.Standing{
		"user-1": {User: "user-1", Exists: true, Member: true, AuthorityVersion: 3},
	}

	cases := []struct {
		name         string
		port         *standingPort
		wantErr      error
		wantHookCall bool
		wantMap      map[model.ID]auth.Standing
	}{
		{
			name:    "nil port fails closed",
			port:    nil,
			wantErr: errNoStandingReader,
		},
		{
			name:    "port with nil reader fails closed",
			port:    &standingPort{},
			wantErr: errNoStandingReader,
		},
		{
			name: "reader error skips afterReadHook",
			port: &standingPort{
				reader: &stubStandingOnlyReader{err: boom},
			},
			wantErr:      boom,
			wantHookCall: false,
		},
		{
			name: "reader success invokes afterReadHook",
			port: &standingPort{
				reader: &stubStandingOnlyReader{standing: wantMap},
			},
			wantHookCall: true,
			wantMap:      wantMap,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hookCalled bool
			var hookTenant model.TenantID
			var hookUsers []model.ID
			if tc.port != nil {
				tc.port.afterReadHook = func(gotTenant model.TenantID, gotUsers []model.ID) {
					hookCalled = true
					hookTenant = gotTenant
					hookUsers = append([]model.ID(nil), gotUsers...)
				}
			}

			got, err := tc.port.Standing(context.Background(), tenant, users)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Standing() error = %v, want %v", err, tc.wantErr)
				}
				if hookCalled {
					t.Fatal("afterReadHook should not run on error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Standing() unexpected error = %v", err)
			}
			if !reflect.DeepEqual(got, tc.wantMap) {
				t.Fatalf("Standing() = %#v, want %#v", got, tc.wantMap)
			}
			if hookCalled != tc.wantHookCall {
				t.Fatalf("afterReadHook called = %v, want %v", hookCalled, tc.wantHookCall)
			}
			if hookTenant != tenant || !reflect.DeepEqual(hookUsers, users) {
				t.Fatalf("afterReadHook saw (%q, %v), want (%q, %v)", hookTenant, hookUsers, tenant, users)
			}
		})
	}
}

func TestStandingPortResolversAndCorrelatorCoverage(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("tenant-1")
	boom := errors.New("upstream error")

	t.Run("AccountsByExternalID", func(t *testing.T) {
		fullOK := &stubFullStandingReader{extIDsOut: []model.ID{"u-ext"}}
		fullErr := &stubFullStandingReader{extIDsErr: boom}

		cases := []struct {
			name       string
			port       *standingPort
			wantIDs    []model.ID
			wantErrSub string
		}{
			{name: "nil port", port: nil, wantErrSub: "no reader resolves external ids"},
			{name: "nil reader", port: &standingPort{}, wantErrSub: "no reader resolves external ids"},
			{name: "standing-only reader", port: &standingPort{reader: &stubStandingOnlyReader{}}, wantErrSub: "no reader resolves external ids"},
			{name: "delegates success", port: &standingPort{reader: fullOK}, wantIDs: []model.ID{"u-ext"}},
			{name: "propagates error", port: &standingPort{reader: fullErr}, wantErrSub: boom.Error()},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := tc.port.AccountsByExternalID(ctx, []string{"ext-1"})
				if tc.wantErrSub != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
						t.Fatalf("AccountsByExternalID() err = %v, want substring %q", err, tc.wantErrSub)
					}
					return
				}
				if err != nil {
					t.Fatalf("AccountsByExternalID() unexpected err = %v", err)
				}
				if !reflect.DeepEqual(got, tc.wantIDs) {
					t.Fatalf("AccountsByExternalID() = %v, want %v", got, tc.wantIDs)
				}
			})
		}
		if !reflect.DeepEqual(fullOK.seenExtIDs, []string{"ext-1"}) {
			t.Fatalf("delegated externalIDs = %v, want [ext-1]", fullOK.seenExtIDs)
		}
	})

	t.Run("AccountsByAlias", func(t *testing.T) {
		in := auth.Aliases{IDs: []model.ID{"u-1"}, Emails: []string{"alice@example.com"}}
		fullOK := &stubFullStandingReader{aliasesOut: []model.ID{"u-alias"}}
		fullErr := &stubFullStandingReader{aliasesErr: boom}

		cases := []struct {
			name       string
			port       *standingPort
			wantIDs    []model.ID
			wantErrSub string
		}{
			{name: "nil port", port: nil, wantErrSub: "no reader resolves aliases"},
			{name: "nil reader", port: &standingPort{}, wantErrSub: "no reader resolves aliases"},
			{name: "standing-only reader", port: &standingPort{reader: &stubStandingOnlyReader{}}, wantErrSub: "no reader resolves aliases"},
			{name: "delegates success", port: &standingPort{reader: fullOK}, wantIDs: []model.ID{"u-alias"}},
			{name: "propagates error", port: &standingPort{reader: fullErr}, wantErrSub: boom.Error()},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := tc.port.AccountsByAlias(ctx, in)
				if tc.wantErrSub != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
						t.Fatalf("AccountsByAlias() err = %v, want substring %q", err, tc.wantErrSub)
					}
					return
				}
				if err != nil {
					t.Fatalf("AccountsByAlias() unexpected err = %v", err)
				}
				if !reflect.DeepEqual(got, tc.wantIDs) {
					t.Fatalf("AccountsByAlias() = %v, want %v", got, tc.wantIDs)
				}
			})
		}
		if !reflect.DeepEqual(fullOK.seenAliases, in) {
			t.Fatalf("delegated aliases = %#v, want %#v", fullOK.seenAliases, in)
		}
	})

	t.Run("CorrelateContent", func(t *testing.T) {
		doc := auth.Document{Raw: "hello", Decoded: []string{"hello"}}
		lim := auth.TenantCensusLimits()
		wantCorr := auth.Correlation{Accounts: []model.ID{"u-corr"}}
		fullOK := &stubFullStandingReader{contentOut: wantCorr}
		fullErr := &stubFullStandingReader{contentErr: boom}

		cases := []struct {
			name       string
			port       *standingPort
			wantCorr   auth.Correlation
			wantErrSub string
		}{
			{name: "nil port", port: nil, wantErrSub: "no reader correlates"},
			{name: "nil reader", port: &standingPort{}, wantErrSub: "no reader correlates"},
			{name: "standing-only reader", port: &standingPort{reader: &stubStandingOnlyReader{}}, wantErrSub: "no reader correlates"},
			{name: "delegates success", port: &standingPort{reader: fullOK}, wantCorr: wantCorr},
			{name: "propagates error", port: &standingPort{reader: fullErr}, wantErrSub: boom.Error()},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := tc.port.CorrelateContent(ctx, tenant, doc, lim)
				if tc.wantErrSub != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
						t.Fatalf("CorrelateContent() err = %v, want substring %q", err, tc.wantErrSub)
					}
					return
				}
				if err != nil {
					t.Fatalf("CorrelateContent() unexpected err = %v", err)
				}
				if !reflect.DeepEqual(got, tc.wantCorr) {
					t.Fatalf("CorrelateContent() = %#v, want %#v", got, tc.wantCorr)
				}
			})
		}
		if !reflect.DeepEqual(fullOK.seenDoc, doc) {
			t.Fatalf("delegated doc = %#v, want %#v", fullOK.seenDoc, doc)
		}
	})

	t.Run("CorrelateOwnerKeys", func(t *testing.T) {
		keys := []auth.QualifiedKey{"oidc|sub-1"}
		wantCorr := auth.Correlation{Accounts: []model.ID{"u-owner"}}
		fullOK := &stubFullStandingReader{ownerKeysOut: wantCorr}
		fullErr := &stubFullStandingReader{ownerKeysErr: boom}

		cases := []struct {
			name       string
			port       *standingPort
			wantCorr   auth.Correlation
			wantErrSub string
		}{
			{name: "nil port", port: nil, wantErrSub: "no reader correlates"},
			{name: "nil reader", port: &standingPort{}, wantErrSub: "no reader correlates"},
			{name: "standing-only reader", port: &standingPort{reader: &stubStandingOnlyReader{}}, wantErrSub: "no reader correlates"},
			{name: "delegates success", port: &standingPort{reader: fullOK}, wantCorr: wantCorr},
			{name: "propagates error", port: &standingPort{reader: fullErr}, wantErrSub: boom.Error()},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := tc.port.CorrelateOwnerKeys(ctx, tenant, keys)
				if tc.wantErrSub != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
						t.Fatalf("CorrelateOwnerKeys() err = %v, want substring %q", err, tc.wantErrSub)
					}
					return
				}
				if err != nil {
					t.Fatalf("CorrelateOwnerKeys() unexpected err = %v", err)
				}
				if !reflect.DeepEqual(got, tc.wantCorr) {
					t.Fatalf("CorrelateOwnerKeys() = %#v, want %#v", got, tc.wantCorr)
				}
			})
		}
		if !reflect.DeepEqual(fullOK.seenOwnerKeys, keys) {
			t.Fatalf("delegated keys = %v, want %v", fullOK.seenOwnerKeys, keys)
		}
	})
}
