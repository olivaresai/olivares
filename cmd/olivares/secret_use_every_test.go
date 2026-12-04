// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestEverySecretUseIsRecordedAndSurvivesRestart is the row of the Community source
// (CS-12): a delivery to a session, a connection query, an MCP gateway call and a git
// publication each leave an entry with the person, the session and the secret's name, every
// use is counted in place (the first use, the last use and the number of uses), and after a
// restart the last use and the counts are what they were. The parts that need a launch, a
// gateway or a database of their own are the tests that already prove them; the rest is
// proved here on one engine that is booted twice.
func TestEverySecretUseIsRecordedAndSurvivesRestart(t *testing.T) {
	t.Run("a delivery to a session", TestSessionSecretUseIsRecordedInEngineerAndBusiness)
	t.Run("an MCP gateway call and a git publication name person and session", TestMCPAndPublicationCredentialUsesNamePersonAndSession)
	t.Run("every kind of use is counted and survives a restart on SQLite", everyKindOfUseSurvivesARestart)
	t.Run("a restart on PostgreSQL", TestSecretUseSurvivesARestartOnPostgres)
}

type consumerUses struct {
	kind, session, via string
	uses               int64
	first, last        time.Time
}

// useCountsOf asks the engine's secret store for the counts of one secret, through
// reflection, so that this proof fails at run time, not at compile time, on a tree that does
// not count uses.
func useCountsOf(t *testing.T, eng *engine, tenant model.TenantID, name string) []consumerUses {
	t.Helper()
	m := reflect.ValueOf(eng.secretStore).MethodByName("UseCounts")
	if !m.IsValid() {
		t.Fatal("SecretStore.UseCounts is missing: the uses of a secret are not counted")
	}
	out := m.Call([]reflect.Value{reflect.ValueOf(context.Background()), reflect.ValueOf(tenant), reflect.ValueOf(name)})
	if !out[1].IsNil() {
		t.Fatalf("UseCounts: %v", out[1].Interface())
	}
	var got []consumerUses
	for i := 0; i < out[0].Len(); i++ {
		e := out[0].Index(i)
		got = append(got, consumerUses{kind: e.FieldByName("Kind").String(), session: e.FieldByName("Session").String(),
			via: e.FieldByName("Via").String(), uses: e.FieldByName("Uses").Int(),
			first: e.FieldByName("FirstAt").Interface().(model.Timestamp).Time(),
			last:  e.FieldByName("LastAt").Interface().(model.Timestamp).Time()})
	}
	return got
}

func everyKindOfUseSurvivesARestart(t *testing.T) {
	// The record of use is Olivares AI Engineer and Business (EDITIONS.md X5).
	previous := thisEdition.grantEdition
	thisEdition.grantEdition = func() string { return license.EditionEngineer }
	t.Cleanup(func() { thisEdition.grantEdition = previous })
	ctx := context.Background()
	dir := t.TempDir()
	dsn := filepath.Join(dir, "every-use.db")
	cfg := bootConfig{DataDir: dir, Engine: "sqlite", DSN: dsn, Version: "secret-use-every", Logger: discardLogger(), NoIngest: true}
	eng, err := boot(ctx, cfg)
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		org, cerr := sys.CreateOrg(ctx, model.Org{Name: "every-use", Slug: "every-use", Status: model.StatusActive})
		tenant = org.TenantID
		return cerr
	}); err != nil {
		t.Fatal(err)
	}
	admin := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), CredID: model.NewID(), Superadmin: true}
	const name, value = "env/every-use", "every-use-fixture-Qm47xz"
	if _, err := eng.secretStore.Put(ctx, admin, tenant, name, value, ""); err != nil {
		t.Fatal(err)
	}
	person := model.NewID()
	for _, u := range []struct {
		use   auth.SecretUse
		times int
	}{
		{auth.SecretUse{Kind: auth.SecretUseSession, Person: person, Session: "run-every-1"}, 3},
		{auth.SecretUse{Kind: auth.SecretUseConnection, Person: person, Session: "run-every-2", Via: "connection/billing"}, 2},
		{auth.SecretUse{Kind: auth.SecretUseMCP, Person: person, Session: "run-every-3", Via: "Tickets"}, 4},
		{auth.SecretUse{Kind: auth.SecretUsePublish, Person: person, Session: "run-every-4", Via: "acme/widgets"}, 2},
	} {
		for i := 0; i < u.times; i++ {
			if got, err := eng.secretStore.ResolveFor(ctx, tenant, name, u.use); err != nil || string(got) != value {
				t.Fatalf("use %s: %v", u.use.Kind, err)
			}
		}
	}
	entries := func() map[string]int {
		t.Helper()
		seen := map[string]int{}
		if err := eng.store.View(ctx, tenant, func(sc store.Scope) error {
			return sc.Audit().(store.CanonicalWalker).WalkCanonical(ctx, 1, func(e model.AuditEvent, meta string, _ []byte) error {
				if strings.Contains(meta, value) {
					t.Error("the record holds the value")
				}
				if e.Action == "secret.use" && strings.Contains(meta, name) {
					if e.Actor != "user:"+person.String() {
						t.Errorf("entry %s by %s: not the person", meta, e.Actor)
					}
					seen[meta[strings.Index(meta, "run-every-"):][:len("run-every-1")]]++
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return seen
	}
	wantEntries := map[string]int{"run-every-1": 1, "run-every-2": 1, "run-every-3": 1, "run-every-4": 1}
	if got := entries(); !reflect.DeepEqual(got, wantEntries) {
		t.Fatalf("eleven uses by four sessions wrote entries %v, want one per session %v", got, wantEntries)
	}
	want := map[string]int64{"session/run-every-1": 3, "connection/run-every-2": 2, "mcp/run-every-3": 4, "publish/run-every-4": 2}
	check := func(when string) []consumerUses {
		t.Helper()
		got := useCountsOf(t, eng, tenant, name)
		if len(got) != len(want) {
			t.Fatalf("%s: %d consumers counted, want %d: %+v", when, len(got), len(want), got)
		}
		for _, c := range got {
			if n, ok := want[c.kind+"/"+c.session]; !ok || n != c.uses || c.first.IsZero() || c.last.Before(c.first) {
				t.Errorf("%s: %+v, want %v uses", when, c, want)
			}
		}
		return got
	}
	before := check("before the restart")
	viewBefore, _, err := eng.secretStore.Get(ctx, tenant, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	eng, err = boot(ctx, cfg)
	if err != nil {
		t.Fatalf("boot again: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if after := check("after the restart"); !reflect.DeepEqual(before, after) {
		t.Errorf("the counts changed with a restart: %+v -> %+v", before, after)
	}
	viewAfter, _, err := eng.secretStore.Get(ctx, tenant, name)
	if err != nil {
		t.Fatal(err)
	}
	if viewAfter.LastUsedAt.IsZero() || !viewAfter.LastUsedAt.Time().Equal(viewBefore.LastUsedAt.Time()) ||
		viewAfter.LastUsedByPerson != viewBefore.LastUsedByPerson || viewAfter.LastUsedInSession != viewBefore.LastUsedInSession {
		t.Errorf("last use after a restart = %+v, before %+v", viewAfter, viewBefore)
	}
	// A use after the restart is counted on and writes no second entry.
	if _, err := eng.secretStore.ResolveFor(ctx, tenant, name, auth.SecretUse{Kind: auth.SecretUseSession, Person: person, Session: "run-every-1"}); err != nil {
		t.Fatal(err)
	}
	want["session/run-every-1"] = 4
	check("a use after the restart")
	if got := entries(); !reflect.DeepEqual(got, wantEntries) {
		t.Errorf("a restart and a repeat use left entries %v, want %v", got, wantEntries)
	}
	cmd := newAuditCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"verify", "--tenant", tenant.String(), "--data-dir", dir, "--dsn", dsn})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("audit verify: %v", err)
	}
}
