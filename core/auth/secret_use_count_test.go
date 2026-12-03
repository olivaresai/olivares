// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A counted use as a proof reads it. The proof calls the store's counts through
// reflection, as resolveUse calls ResolveFor, so that it compiles and fails at run time
// on a tree whose SecretStore does not count uses yet.
type countedUse struct {
	Secret, Kind, Session, Via string
	Person                     model.ID
	Uses                       int64
	FirstAt, LastAt            time.Time
}

func countedUses(t *testing.T, s *auth.SecretStore, method string, args ...any) []countedUse {
	t.Helper()
	m := reflect.ValueOf(s).MethodByName(method)
	if !m.IsValid() {
		t.Fatalf("SecretStore.%s is missing: the uses of a secret are not counted", method)
	}
	in := []reflect.Value{reflect.ValueOf(context.Background())}
	for _, a := range args {
		in = append(in, reflect.ValueOf(a))
	}
	out := m.Call(in)
	if !out[1].IsNil() {
		t.Fatalf("%s: %v", method, out[1].Interface())
	}
	var counted []countedUse
	list := out[0]
	for i := 0; i < list.Len(); i++ {
		e := list.Index(i)
		counted = append(counted, countedUse{
			Secret: e.FieldByName("Secret").String(), Kind: e.FieldByName("Kind").String(),
			Session: e.FieldByName("Session").String(), Via: e.FieldByName("Via").String(),
			Person: e.FieldByName("Person").Interface().(model.ID), Uses: e.FieldByName("Uses").Int(),
			FirstAt: e.FieldByName("FirstAt").Interface().(model.Timestamp).Time(),
			LastAt:  e.FieldByName("LastAt").Interface().(model.Timestamp).Time(),
		})
	}
	sort.Slice(counted, func(i, j int) bool {
		return counted[i].Kind+"\x00"+counted[i].Session+"\x00"+counted[i].Via < counted[j].Kind+"\x00"+counted[j].Session+"\x00"+counted[j].Via
	})
	return counted
}

// Every use of a secret is counted, per consumer, and the count survives a restart; no use
// writes a line of its own: the signed record holds one entry per secret and consumer
// (the Community source, owner's ruling 2026-11-17: the first use, the last use and
// the number of uses, updated in place). A session, a git publication and an MCP server are
// three consumers of one secret.
func TestEveryUseOfASecretIsCountedPerConsumerAndSurvivesARestart(t *testing.T) {
	cfg := store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "count.db"), Debug: true}
	st, err := sqlstore.Open(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p := adminActor()
	s := recordingSecretStore(st, secretTestSealer{})
	const name = "env/record-test"
	if _, err = s.Put(t.Context(), p, auth.GlobalSecretScope, name, useCanary, ""); err != nil {
		t.Fatal(err)
	}
	use := func(s *auth.SecretStore, kind auth.SecretUseKind, session, via string, times int) {
		t.Helper()
		for i := 0; i < times; i++ {
			value, err := s.ResolveFor(t.Context(), auth.GlobalSecretScope, name, auth.SecretUse{Kind: kind, Person: p.UserID, Session: session, Via: via})
			if err != nil || string(value) != useCanary {
				t.Fatalf("use %s %s %s: %v", kind, session, via, err)
			}
		}
	}
	use(s, auth.SecretUseSession, "session-a", "", 3)
	use(s, auth.SecretUseSession, "session-b", "", 2)
	use(s, auth.SecretUsePublish, "", "git/acme/repo", 4)
	use(s, auth.SecretUseMCP, "", "mcp/docs", 1)

	want := []countedUse{
		{Secret: name, Kind: "mcp", Via: "mcp/docs", Person: p.UserID, Uses: 1},
		{Secret: name, Kind: "publish", Via: "git/acme/repo", Person: p.UserID, Uses: 4},
		{Secret: name, Kind: "session", Session: "session-a", Person: p.UserID, Uses: 3},
		{Secret: name, Kind: "session", Session: "session-b", Person: p.UserID, Uses: 2},
	}
	check := func(when string, got []countedUse, want []countedUse) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %d consumers counted, want %d: %+v", when, len(got), len(want), got)
		}
		for i := range want {
			g, w := got[i], want[i]
			if g.Secret != w.Secret || g.Kind != w.Kind || g.Session != w.Session || g.Via != w.Via || g.Person != w.Person || g.Uses != w.Uses {
				t.Errorf("%s: consumer %d is %+v, want %+v", when, i, g, w)
			}
			if g.FirstAt.IsZero() || g.LastAt.Before(g.FirstAt) {
				t.Errorf("%s: consumer %d has first %v and last %v", when, i, g.FirstAt, g.LastAt)
			}
		}
	}
	before := countedUses(t, s, "UseCounts", auth.GlobalSecretScope, name)
	check("before the restart", before, want)
	if entries := useEntries(t, st, "secret.use"); len(entries) != 4 {
		t.Errorf("ten uses by four consumers wrote %d entries, want one per consumer", len(entries))
	}
	// What the store counts names no value.
	assertNoUseValue(t, fmt.Sprintf("%+v", before))
	// The person's own view: the same four consumers.
	check("the person's uses", countedUses(t, s, "PersonUseCounts", auth.GlobalSecretScope, p.UserID), want)
	view, _, err := s.Get(t.Context(), auth.GlobalSecretScope, name)
	if err != nil || view.LastUsedAt.Time().IsZero() {
		t.Fatalf("the secret's last use is not kept: %v", err)
	}

	// A restart changes nothing counted, and a use after it is counted on, in place,
	// with no new entry and the first use where it was.
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = sqlstore.Open(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s = recordingSecretStore(st, secretTestSealer{})
	check("after the restart", countedUses(t, s, "UseCounts", auth.GlobalSecretScope, name), want)
	use(s, auth.SecretUseSession, "session-a", "", 1)
	want[2].Uses = 4
	after := countedUses(t, s, "UseCounts", auth.GlobalSecretScope, name)
	check("a use after the restart", after, want)
	if !after[2].FirstAt.Equal(before[2].FirstAt) || after[2].LastAt.Before(before[2].LastAt) {
		t.Errorf("a counted use moved the first use: %v -> %v, last %v -> %v", before[2].FirstAt, after[2].FirstAt, before[2].LastAt, after[2].LastAt)
	}
	if entries := useEntries(t, st, "secret.use"); len(entries) != 4 {
		t.Errorf("a restart and a repeat use left %d entries, want the four first uses", len(entries))
	}
}

// A person's reveal of their own vault item is an entry at every opening, and is counted
// like any other use.
func TestEveryRevealOfAVaultItemIsCounted(t *testing.T) {
	st := testStore(t)
	s := recordingSecretStore(st, secretTestSealer{})
	p := adminActor()
	scope := model.TenantID("own-vault-counts")
	name, ok := auth.PersonalVaultName(p, "count-test")
	if !ok {
		t.Fatal("the fixture person owns no vault")
	}
	if _, err := s.Put(t.Context(), p, scope, name, useCanary, ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := s.Reveal(t.Context(), p, scope, name); err != nil {
			t.Fatal(err)
		}
	}
	got := countedUses(t, s, "UseCounts", scope, name)
	if len(got) != 1 || got[0].Kind != "reveal" || got[0].Uses != 3 || got[0].Person != p.UserID {
		t.Fatalf("three reveals are counted as %+v, want one consumer with 3 uses by the person", got)
	}
	if n := len(useEntries(t, st, "secret.reveal")); n != 3 {
		t.Errorf("three reveals wrote %d entries, want one each", n)
	}
}
