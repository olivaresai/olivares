// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// rekeyTestSealer stands in for the engine sealer under one named key: what it
// seals opens only under the same key and the same scope. failAfter, when positive,
// makes every Seal after that many fail, which ends a rotation part-way.
type rekeyTestSealer struct {
	key       string
	failAfter int
	sealed    *int
}

func (s rekeyTestSealer) Seal(_ context.Context, scope model.TenantID, pt []byte) (string, error) {
	if s.sealed != nil {
		if s.failAfter > 0 && *s.sealed >= s.failAfter {
			return "", errors.New("rekeyTestSealer: the rotation was ended here")
		}
		*s.sealed++
	}
	return "k:" + s.key + ":" + scope.String() + ":" + string(pt), nil
}

func (s rekeyTestSealer) Open(_ context.Context, scope model.TenantID, sealed string) ([]byte, error) {
	pre := "k:" + s.key + ":" + scope.String() + ":"
	if !strings.HasPrefix(sealed, pre) {
		return nil, errors.New("rekeyTestSealer: wrong key or scope")
	}
	return []byte(strings.TrimPrefix(sealed, pre)), nil
}

// rekeyFixture stores n secrets in the deployment-wide scope and m in a tenant
// scope, all under the "old" key, and returns what each must still open to.
func rekeyFixture(t *testing.T, st store.Store, n, m int) map[auth.RekeyEntry]string {
	t.Helper()
	ctx := context.Background()
	svc := auth.NewSecretStore(st, rekeyTestSealer{key: "old"})
	tenant := provisionTenant(t, st, "rekey")
	want := map[auth.RekeyEntry]string{}
	put := func(scope model.TenantID, name string) {
		value := "value of " + name
		if _, err := svc.Put(ctx, adminActor(), scope, name, value, ""); err != nil {
			t.Fatalf("store %s: %v", name, err)
		}
		want[auth.RekeyEntry{Scope: scope, Name: name}] = value
	}
	for i := 0; i < n; i++ {
		put(auth.GlobalSecretScope, fmt.Sprintf("global/secret-%d", i))
	}
	for i := 0; i < m; i++ {
		put(tenant, fmt.Sprintf("env/SECRET_%d", i))
	}
	return want
}

// rekeyOpensAll fails unless every entry opens to its value under key and under no
// other key of the test.
func rekeyOpensAll(t *testing.T, st store.Store, key string, want map[auth.RekeyEntry]string) {
	t.Helper()
	ctx := context.Background()
	svc := auth.NewSecretStore(st, rekeyTestSealer{key: key})
	for entry, value := range want {
		got, err := svc.Resolve(ctx, entry.Scope, entry.Name)
		if err != nil || string(got) != value {
			t.Errorf("%s in scope %s under the %s key = (%q, %v), want %q", entry.Name, entry.Scope, key, got, err, value)
		}
	}
	for _, other := range []string{"old", "new", "unrelated"} {
		if other == key {
			continue
		}
		svc := auth.NewSecretStore(st, rekeyTestSealer{key: other})
		for entry := range want {
			if got, err := svc.Resolve(ctx, entry.Scope, entry.Name); err == nil {
				t.Errorf("%s opened under the %s key to %q after it was sealed under the %s key", entry.Name, other, got, key)
			}
		}
	}
}

// rekeyRecordEntries returns the record's entries of a rotation of the store's key,
// each with its meta. A walk of the record carries no meta (the stored canonical
// string is the authority), so the meta is read through the canonical walker.
func rekeyRecordEntries(t *testing.T, st store.Store) []model.AuditEvent {
	t.Helper()
	ctx := context.Background()
	var events []model.AuditEvent
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the record does not give its stored meta")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != auth.SecretStoreRekeyAction {
				return nil
			}
			if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
				return err
			}
			events = append(events, ev)
			return nil
		})
	}); err != nil {
		t.Fatalf("read the record: %v", err)
	}
	return events
}

// One call seals every entry of every scope again under the next key, and the
// record holds one entry with the actor and the count.
func TestRotationSealsEveryEntryAgainAndWritesOneRecordEntry(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	want := rekeyFixture(t, st, 3, 2)
	actor := adminActor()

	res, err := auth.RekeySecretStore(ctx, st, rekeyTestSealer{key: "old"}, rekeyTestSealer{key: "new"}, actor,
		map[string]any{"backup": "/srv/backups/before.drbundle"})
	if err != nil {
		t.Fatalf("RekeySecretStore: %v", err)
	}
	if res.Resealed != len(want) || res.AlreadyNext != 0 {
		t.Fatalf("result = %+v, want %d entries sealed again and none already done", res, len(want))
	}
	rekeyOpensAll(t, st, "new", want)

	entries := rekeyRecordEntries(t, st)
	if len(entries) != 1 {
		t.Fatalf("the record holds %d entries of the rotation, want exactly one", len(entries))
	}
	ev := entries[0]
	if ev.Actor != actor.Actor() {
		t.Errorf("the entry names %q, want the actor %q", ev.Actor, actor.Actor())
	}
	if got := fmt.Sprint(ev.Meta["entries_resealed"]); got != fmt.Sprint(len(want)) {
		t.Errorf("entries_resealed = %s, want %d", got, len(want))
	}
	if ev.Meta["backup"] != "/srv/backups/before.drbundle" {
		t.Errorf("the entry does not name the backup taken first: %v", ev.Meta)
	}
}

// An entry neither key opens stops the rotation: the error names the entry by scope
// and name, no entry is sealed again and the record gains nothing.
func TestRotationWithAnEntryNeitherKeyOpensChangesNothing(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	want := rekeyFixture(t, st, 3, 1)
	// One more entry, sealed under a key this rotation does not hold.
	stray := auth.NewSecretStore(st, rekeyTestSealer{key: "unrelated"})
	if _, err := stray.Put(ctx, adminActor(), auth.GlobalSecretScope, "global/stray", "sealed elsewhere", ""); err != nil {
		t.Fatalf("store the stray entry: %v", err)
	}

	_, err := auth.RekeySecretStore(ctx, st, rekeyTestSealer{key: "old"}, rekeyTestSealer{key: "new"}, adminActor(), nil)
	var unopenable *auth.RekeyUnopenableError
	if !errors.As(err, &unopenable) {
		t.Fatalf("RekeySecretStore = %v, want a RekeyUnopenableError", err)
	}
	if len(unopenable.Entries) != 1 || unopenable.Entries[0] != (auth.RekeyEntry{Scope: auth.GlobalSecretScope, Name: "global/stray"}) {
		t.Fatalf("the error names %+v, want the one stray entry", unopenable.Entries)
	}
	if msg := err.Error(); !strings.Contains(msg, "global/stray") || strings.Contains(msg, "sealed elsewhere") {
		t.Fatalf("the sentence must name the entry and never its value: %s", msg)
	}
	rekeyOpensAll(t, st, "old", want)
	if entries := rekeyRecordEntries(t, st); len(entries) != 0 {
		t.Fatalf("a rotation that changed nothing left %d entries in the record", len(entries))
	}
}

// A rotation that ends after some entries were written and before the commit
// leaves every entry under the current key, and nothing in the record.
func TestRotationEndedPartWayLeavesEveryEntryUnderTheCurrentKey(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	want := rekeyFixture(t, st, 4, 2)
	sealed := 0

	_, err := auth.RekeySecretStore(ctx, st, rekeyTestSealer{key: "old"},
		rekeyTestSealer{key: "new", failAfter: 3, sealed: &sealed}, adminActor(), nil)
	if err == nil {
		t.Fatal("a rotation whose sealer failed part-way reported success")
	}
	if sealed != 3 {
		t.Fatalf("the fixture ended the rotation after %d entries, want 3", sealed)
	}
	rekeyOpensAll(t, st, "old", want)
	if entries := rekeyRecordEntries(t, st); len(entries) != 0 {
		t.Fatalf("a rotation that was rolled back left %d entries in the record", len(entries))
	}
}

// Running a committed rotation again finds every entry under the next key, writes
// nothing and adds no second entry to the record.
func TestRotationRunAgainAfterItCommittedWritesNothing(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	want := rekeyFixture(t, st, 2, 2)
	keys := func() (auth.SecretSealer, auth.SecretSealer) {
		return rekeyTestSealer{key: "old"}, rekeyTestSealer{key: "new"}
	}

	current, next := keys()
	if _, err := auth.RekeySecretStore(ctx, st, current, next, adminActor(), nil); err != nil {
		t.Fatalf("first run: %v", err)
	}
	current, next = keys()
	res, err := auth.RekeySecretStore(ctx, st, current, next, adminActor(), nil)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if res.Resealed != 0 || res.AlreadyNext != len(want) {
		t.Fatalf("second run = %+v, want nothing sealed again and %d already done", res, len(want))
	}
	rekeyOpensAll(t, st, "new", want)
	if entries := rekeyRecordEntries(t, st); len(entries) != 1 {
		t.Fatalf("the record holds %d entries of the rotation after the second run, want one", len(entries))
	}
}

// Without both sealers nothing is opened or written.
func TestRotationWithoutBothSealersIsRefused(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	want := rekeyFixture(t, st, 1, 0)
	if _, err := auth.RekeySecretStore(ctx, st, rekeyTestSealer{key: "old"}, nil, adminActor(), nil); !errors.Is(err, auth.ErrNoSecretSealer) {
		t.Fatalf("RekeySecretStore without the next sealer = %v, want ErrNoSecretSealer", err)
	}
	rekeyOpensAll(t, st, "old", want)
}

// The read-only pass counts which key opens each entry, names one neither opens,
// and changes nothing.
func TestRotationStateReadCountsEachKeyAndChangesNothing(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	want := rekeyFixture(t, st, 2, 1)
	old, next := rekeyTestSealer{key: "old"}, rekeyTestSealer{key: "new"}

	state, err := auth.SecretStoreKeyState(ctx, st, old, next)
	if err != nil || state.Current != len(want) || state.Next != 0 || len(state.Unopenable) != 0 {
		t.Fatalf("before a rotation the state = (%+v, %v), want %d entries under the current key", state, err, len(want))
	}
	if _, err := auth.RekeySecretStore(ctx, st, old, next, adminActor(), nil); err != nil {
		t.Fatalf("RekeySecretStore: %v", err)
	}
	state, err = auth.SecretStoreKeyState(ctx, st, old, next)
	if err != nil || state.Current != 0 || state.Next != len(want) || len(state.Unopenable) != 0 {
		t.Fatalf("after a rotation the state = (%+v, %v), want %d entries under the next key", state, err, len(want))
	}
	// With no next key, what the current key does not open is named.
	state, err = auth.SecretStoreKeyState(ctx, st, old, nil)
	if err != nil || state.Current != 0 || len(state.Unopenable) != len(want) {
		t.Fatalf("without a next key the state = (%+v, %v), want every entry named", state, err)
	}
	rekeyOpensAll(t, st, "new", want)
	if entries := rekeyRecordEntries(t, st); len(entries) != 1 {
		t.Fatalf("reading the state changed the record: %d entries of the rotation, want one", len(entries))
	}
}
