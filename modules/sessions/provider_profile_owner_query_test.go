// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestFailoverPassesOverOwnAccountsInTheQuery (dev row 5, row 39): the failover of a
// session whose account is used up skips every person's own account in the read itself, so
// two hundred colleagues' own accounts ahead of a shared account with room do not hide it.
func TestFailoverPassesOverOwnAccountsInTheQuery(t *testing.T) {
	ctx := context.Background()
	p := newAccountPeople(t)
	m, tenant := p.m, p.tenant
	seed := func(sc store.Scope, ref, name, owner string) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		config := filepath.Join("/srv/accounts", ref, "config")
		rec := model.Record{colPPRef: ref, colPPDriver: acctHomeDriver, colPPEnvRef: testEnvRef, colPPConfigHome: config,
			colPPUserHome: filepath.Join("/srv/accounts", ref, "home"), colPPDisplayName: "", colPPState: ProfileActive,
			colPPHomeSlot: activeHomeSlot(testEnvRef, acctHomeDriver, config), colPPAccountName: name,
			colPPHomeMode: AccountHomeManaged, colPPHomeGeneration: int64(0), colPPIsolationLevel: AccountIsolationShared,
			colPPAuthSource: AuthSourceAccountHome}
		if owner != "" {
			rec[colPPOwnerRef], rec[colPPIsolationLevel] = owner, AccountIsolationDedicated
		}
		_, err = repo.Create(ctx, rec)
		return err
	}
	used := "ppf_" + model.NewID().String()
	room := "ppf_" + model.NewID().String()
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error { return seed(sc, used, "used-up", "") }); err != nil {
		t.Fatal(err)
	}
	luis := model.ID(p.h.doJSON("POST", accountsBase+"/mine", p.luis, map[string]any{"driver": acctHomeDriver}, p.hdr).body["owner_id"].(string))
	if err := auth.FencedWrite(ctx, auth.NewAuthenticator(p.h.st, nil), tenant, []model.ID{luis}, auth.FenceDirectory, func(fn func(store.Scope) error) error {
		return p.h.st.Mutate(ctx, tenant, fn)
	}, func(sc store.Scope, _ bool) error {
		for i := range 210 {
			if err := seed(sc, "ppf_"+model.NewID().String(), fmt.Sprintf("colleague-%03d", i), luis.String()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error { return seed(sc, room, "with-room", "") }); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	later := now.Add(time.Hour)
	m.rt.AccountUsage = func(_ context.Context, _ model.TenantID, _, ref string, _ bool) []AccountUsage {
		if ref == used {
			return []AccountUsage{{Window: "seven_day", Utilization: 100, ResetsAt: &later, ObservedAt: now}}
		}
		return []AccountUsage{{Window: "seven_day", Utilization: 10, ObservedAt: now}}
	}
	got, err := m.accountWithRoom(ctx, tenant, acctHomeDriver, testEnvRef, acctRow(t, m, tenant, used), now)
	if err != nil || got.String(colPPRef) != room {
		ref := ""
		if got != nil {
			ref = got.String(colPPRef)
		}
		t.Fatalf("failover = %s, %v; want the shared account with room (%s) past the colleagues' own accounts", ref, err, room)
	}
}

// TestBindingsListNeverAnswersAnEmptyPageWithMoreBehindIt (dev row 5, row 39): a page
// of source bindings whose rows are all on another person's own login is not answered empty
// with has_more: the listing reads on, as the other listings do, so a client that stops on
// an empty page never misses the bindings it may see.
func TestBindingsListNeverAnswersAnEmptyPageWithMoreBehindIt(t *testing.T) {
	ctx := context.Background()
	p := newAccountPeople(t, WithProviderSecretVault(newFakeVault()))
	now := model.NewTimestamp(time.Now()).String()
	bind := func(profile, name string) {
		t.Helper()
		if err := p.m.Data.Mutate(ctx, p.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(providerBindingKind)
			if err != nil {
				return err
			}
			_, err = repo.Create(ctx, model.Record{
				colPBRef: bindingRefPrefix + model.NewID().String(), colPBSourceID: model.NewID().String(), colPBSourceRev: int64(1),
				colPBSourceName: name, colPBEnvRef: testEnvRef, colPBSelector: name, colPBProfileID: profile,
				colPBDriver: acctHomeDriver, colPBState: BindingActive, colPBBoundAt: now,
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	// A binding on a profile Luis may see, between bindings on Ana's own login.
	bind(p.ref, "ana-1")
	bind(p.ref, "ana-2")
	// Luis's own account: a profile he may see whatever the assignments (a binding on a profile
	// nobody made names nothing anyone may use).
	own := p.h.doJSON("POST", accountsBase+"/mine", p.luis, map[string]any{"driver": acctHomeDriver}, p.hdr)
	visible, _ := own.body["account_ref"].(string)
	if own.code != http.StatusCreated || visible == "" {
		t.Fatalf("Luis's own account = %d %s", own.code, own.raw)
	}
	bind(visible, "luis")
	bind(p.ref, "ana-3")
	bind(p.ref, "ana-4")
	key := mustCreateRecord(t, p.m, p.tenant, anthropicInput("unassigned"))
	managed := mustCreateProfile(t, p.m, p.tenant, CreateProfileInput{Driver: acctHomeDriver,
		UserHome: t.TempDir(), ConfigHome: t.TempDir(), AuthSource: AuthSourceManagedInjection, ProviderRecordRef: key.Ref})
	bind(managed.Ref, "unassigned-key")
	bind("ppf_"+model.NewID().String(), "removed")
	for _, port := range []ProfileAccess{nil, &fakeProfileAccess{}} {
		p.m.rt.ProfileAccess = port
		seen, cursor := 0, ""
		for range 10 {
			path := "/v1/m/sessions/provider-source-bindings?limit=1"
			if cursor != "" {
				path += "&cursor=" + url.QueryEscape(cursor)
			}
			r := p.h.do("GET", path, p.luis, p.hdr)
			if r.code != http.StatusOK {
				t.Fatalf("Luis lists bindings = %d %s", r.code, r.raw)
			}
			items, _ := r.body["items"].([]any)
			more, _ := r.body["has_more"].(bool)
			if len(items) == 0 && more {
				t.Fatalf("a page of bindings came back empty with more behind it: %s", r.raw)
			}
			for _, item := range items {
				if row, _ := item.(map[string]any); row["profile_ref"] != visible {
					t.Fatalf("Luis was listed a binding outside his own login: %s", r.raw)
				}
				seen++
			}
			cursor, _ = r.body["cursor"].(string)
			if !more || cursor == "" {
				break
			}
		}
		if seen != 1 {
			t.Fatalf("Luis was listed %d bindings, want the one he may see", seen)
		}
	}
}
