// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/pgtest"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The store's key: its first check value is in the record, a standby that starts
// with the leader on an empty store compares with the leader's first value, and a
// store whose key is lost has one audited way out (auth.ResetSecretStoreKey).

// checkedSealer is rekeyTestSealer naming its key by a check value, as the engine's
// sealer does (auth.SecretKeyChecker).
type checkedSealer struct{ rekeyTestSealer }

func (s checkedSealer) KeyCheck() string { return "check-of-" + s.key }

func keyed(key string) checkedSealer { return checkedSealer{rekeyTestSealer{key: key}} }

// onKeyStores runs fn on a SQLite store held in a file, and on PostgreSQL where the
// lab configures one. open gives another handle on the same store, as another node
// of it opens it.
func onKeyStores(t *testing.T, fn func(t *testing.T, st store.Store, open func(t *testing.T) store.Store)) {
	t.Run("sqlite", func(t *testing.T) {
		dsn := filepath.Join(t.TempDir(), "olivares.db")
		open := func(t *testing.T) store.Store {
			t.Helper()
			st, err := sqlstore.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: dsn}, nil)
			if err != nil {
				t.Fatalf("open store: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			return st
		}
		fn(t, open(t), open)
	})
	t.Run("postgresql", func(t *testing.T) {
		if !pgtest.Available(t) {
			t.Skip("no PostgreSQL configured")
		}
		dsns := pgtest.Isolate(t, sqlstore.ProvisionPostgres, pgtest.SingleRole)
		open := func(t *testing.T) store.Store {
			t.Helper()
			st, err := sqlstore.Open(context.Background(), store.Config{Engine: store.EnginePostgres, DSN: dsns.App, MaxConns: 4}, nil)
			if err != nil {
				t.Fatalf("open postgres: %v", err)
			}
			t.Cleanup(func() { _ = st.Close() })
			return st
		}
		fn(t, open(t), open)
	})
}

// recordOf returns the record's entries of one action, each with its meta and the
// stored meta as written.
func recordOf(t *testing.T, st store.Store, action string) ([]model.AuditEvent, []string) {
	t.Helper()
	ctx := context.Background()
	var events []model.AuditEvent
	var raw []string
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the record does not give its stored meta")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action != action {
				return nil
			}
			if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
				return err
			}
			events, raw = append(events, ev), append(raw, meta)
			return nil
		})
	}); err != nil {
		t.Fatalf("read the record: %v", err)
	}
	return events, raw
}

// TestTheFirstCheckValueIsInTheRecord: the store's first check value is written with
// one entry in the record, at a start or in the transaction that seals the first
// secret, as a rotation's is. A later start or seal writes none. The entry holds
// neither the key nor its check value.
func TestTheFirstCheckValueIsInTheRecord(t *testing.T) {
	onKeyStores(t, func(t *testing.T, st store.Store, _ func(*testing.T) store.Store) {
		ctx := context.Background()
		sealer := keyed("first")
		if err := auth.ConfirmSecretStoreKey(ctx, st, sealer); err != nil {
			t.Fatalf("start: %v", err)
		}
		if err := auth.ConfirmSecretStoreKey(ctx, st, sealer); err != nil {
			t.Fatalf("second start: %v", err)
		}
		if _, err := auth.NewSecretStore(st, sealer).Put(ctx, adminActor(), auth.GlobalSecretScope, "ops/after-start", "value-after-start", ""); err != nil {
			t.Fatalf("seal: %v", err)
		}
		events, raw := recordOf(t, st, auth.SecretStoreKeyRecordAction)
		if len(events) != 1 {
			t.Fatalf("the record holds %d entries of the store's first check value, want one", len(events))
		}
		if got := events[0].Meta["recorded_at"]; got != "start" {
			t.Errorf("the entry says it was recorded at %v, want the start", got)
		}
		if events[0].ActorKind != model.ActorSystem {
			t.Errorf("the entry's actor kind = %q, want the engine's", events[0].ActorKind)
		}
		if strings.Contains(raw[0], sealer.KeyCheck()) || strings.Contains(raw[0], "first") {
			t.Errorf("the entry holds the check value or the key: %s", raw[0])
		}
	})
}

// TestTheFirstSealRecordsTheCheckValueInTheRecord: on a store that no start has
// recorded a check value for, the transaction that seals the first secret writes it
// and its entry.
func TestTheFirstSealRecordsTheCheckValueInTheRecord(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	svc := auth.NewSecretStore(st, keyed("seal"))
	for _, name := range []string{"ops/one", "ops/two"} {
		if _, err := svc.Put(ctx, adminActor(), auth.GlobalSecretScope, name, "value of "+name, ""); err != nil {
			t.Fatalf("seal %s: %v", name, err)
		}
	}
	events, _ := recordOf(t, st, auth.SecretStoreKeyRecordAction)
	if len(events) != 1 || events[0].Meta["recorded_at"] != "first_seal" {
		t.Fatalf("the record holds %+v, want one entry recorded at the first seal", events)
	}
}

// standby is a node of the store that may not write, as a PostgreSQL standby: the
// store answers every write store.ErrNotLeader, and reads see what the leader wrote.
type standby struct{ store.Store }

func (standby) AuthMutate(context.Context, func(store.AuthScope) error) error {
	return store.ErrNotLeader
}

// TestAStandbyThatStartsWithTheLeaderComparesWithTheLeadersFirstValue: on an empty
// store, a standby that starts at the same instant as the leader records nothing.
// It waits for the leader's first check value and compares with it: the leader's
// key starts, another key is refused at the standby's start. With no leader to
// record one, it starts after its wait (its writes are refused).
func TestAStandbyThatStartsWithTheLeaderComparesWithTheLeadersFirstValue(t *testing.T) {
	auth.SetSecretKeyCheckWaitForTest(t, 10*time.Second, 20*time.Millisecond)
	onKeyStores(t, func(t *testing.T, leader store.Store, open func(*testing.T) store.Store) {
		ctx := context.Background()
		node := standby{open(t)}

		// Another key on the standby: the leader records its value while the standby waits.
		recorded := make(chan error, 1)
		go func() {
			time.Sleep(200 * time.Millisecond)
			recorded <- auth.ConfirmSecretStoreKey(ctx, leader, keyed("leader"))
		}()
		err := auth.ConfirmSecretStoreKey(ctx, node, keyed("standby"))
		if lerr := <-recorded; lerr != nil {
			t.Fatalf("the leader's start: %v", lerr)
		}
		if !errors.Is(err, auth.ErrSecretStoreKeyMismatch) {
			t.Fatalf("a standby with another key than the leader's started: %v", err)
		}

		// The leader's key on a second standby: it starts.
		if err := auth.ConfirmSecretStoreKey(ctx, standby{open(t)}, keyed("leader")); err != nil {
			t.Fatalf("a standby with the leader's key was refused: %v", err)
		}
	})
}

// TestAStandbyWithTheLeadersKeyWaitsForItsFirstValue: the standby's start returns once
// the leader has recorded its value, not before, and is not refused.
func TestAStandbyWithTheLeadersKeyWaitsForItsFirstValue(t *testing.T) {
	auth.SetSecretKeyCheckWaitForTest(t, 10*time.Second, 20*time.Millisecond)
	st := testStoreFile(t)
	ctx := context.Background()
	start := time.Now()
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = auth.ConfirmSecretStoreKey(ctx, st, keyed("same"))
	}()
	if err := auth.ConfirmSecretStoreKey(ctx, standby{st}, keyed("same")); err != nil {
		t.Fatalf("a standby with the leader's key was refused: %v", err)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Error("the standby started before the leader recorded the store's check value")
	}
	if recorded, err := auth.CheckSecretStoreKey(ctx, st, keyed("same")); err != nil || !recorded {
		t.Errorf("the leader's check value = (%v, %v)", recorded, err)
	}
}

// TestAStandbyWithNoLeaderStartsAfterItsWait: with no node to record a check value,
// the standby is not refused; it starts once its wait is over.
func TestAStandbyWithNoLeaderStartsAfterItsWait(t *testing.T) {
	auth.SetSecretKeyCheckWaitForTest(t, 150*time.Millisecond, 20*time.Millisecond)
	st := testStoreFile(t)
	if err := auth.ConfirmSecretStoreKey(context.Background(), standby{st}, keyed("alone")); err != nil {
		t.Fatalf("a standby with no leader was refused: %v", err)
	}
}

func testStoreFile(t *testing.T) store.Store {
	t.Helper()
	st, err := sqlstore.Open(context.Background(), store.Config{
		Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "olivares.db"),
	}, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// TestResetRemovesWhatTheLostKeySealedAndSaysSo: a store sealed under a key that is
// lost refuses the key in effect. The reset removes, in one transaction, every
// stored secret that key does not open and the check value, keeps what it opens,
// and writes one entry in the record with the actor and what it removed, by name
// and kind, never a value. Then the key in effect is the store's at the next start.
func TestResetRemovesWhatTheLostKeySealedAndSaysSo(t *testing.T) {
	onKeyStores(t, func(t *testing.T, st store.Store, _ func(*testing.T) store.Store) {
		ctx := context.Background()
		lost, kept := keyed("lost"), keyed("in-effect")
		if err := auth.ConfirmSecretStoreKey(ctx, st, lost); err != nil {
			t.Fatalf("start under the lost key: %v", err)
		}
		tenant := provisionTenant(t, st, "reset")
		svc := auth.NewSecretStore(st, lost)
		values := map[string]string{}
		scopes := map[string]model.TenantID{}
		for _, s := range []struct {
			scope model.TenantID
			name  string
		}{
			{auth.GlobalSecretScope, "ops/deploy-token"},
			{tenant, "env/DATABASE_PASSWORD"},
			{tenant, "env/API_TOKEN"},
			{tenant, "credential/github"},
		} {
			value := "value-of-" + strings.ReplaceAll(s.name, "/", "-")
			if _, err := svc.Put(ctx, adminActor(), s.scope, s.name, value, ""); err != nil {
				t.Fatalf("seal %s: %v", s.name, err)
			}
			values[s.name], scopes[s.name] = value, s.scope
		}
		// One row the key in effect opens: it stays.
		sealed, err := kept.Seal(ctx, tenant, []byte("value-that-opens"))
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.Secrets().Create(ctx, model.SecretEntry{Scope: tenant, Name: "env/STILL_OPENS", ValueSealed: sealed})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := auth.ConfirmSecretStoreKey(ctx, st, kept); !errors.Is(err, auth.ErrSecretStoreKeyMismatch) {
			t.Fatalf("the key in effect is refused before the reset: %v", err)
		}

		// The store's own key is not lost: nothing to reset, nothing written, and the row
		// that key does not open is not removed either.
		if _, err := auth.ResetSecretStoreKey(ctx, st, lost, adminActor(), nil); !errors.Is(err, auth.ErrSecretStoreKeyNotLost) {
			t.Fatalf("a reset with the store's own key = %v, want ErrSecretStoreKeyNotLost", err)
		}
		if got, err := auth.NewSecretStore(st, kept).Resolve(ctx, tenant, "env/STILL_OPENS"); err != nil || string(got) != "value-that-opens" {
			t.Fatalf("a refused reset removed a secret: (%q, %v)", got, err)
		}
		if events, _ := recordOf(t, st, auth.SecretStoreKeyResetAction); len(events) != 0 {
			t.Fatalf("a refused reset wrote %d entries", len(events))
		}

		res, err := auth.ResetSecretStoreKey(ctx, st, kept, adminActor(), map[string]any{"key_from": "file"})
		if err != nil {
			t.Fatalf("reset: %v", err)
		}
		if len(res.Removed) != 4 || res.Kept != 1 || !res.CheckValueCleared {
			t.Fatalf("reset = %+v, want 4 removed, 1 kept and the check value cleared", res)
		}
		if got := res.RemovedByKind(); got["env"] != 2 || got["credential"] != 1 || got["ops"] != 1 {
			t.Errorf("removed by kind = %v", got)
		}
		for name := range values {
			if _, err := auth.NewSecretStore(st, kept).Resolve(ctx, scopes[name], name); err == nil {
				t.Errorf("%s is still stored after the reset", name)
			}
		}
		if got, err := auth.NewSecretStore(st, kept).Resolve(ctx, tenant, "env/STILL_OPENS"); err != nil || string(got) != "value-that-opens" {
			t.Errorf("the secret the key in effect opens = (%q, %v), want it kept", got, err)
		}

		events, raw := recordOf(t, st, auth.SecretStoreKeyResetAction)
		if len(events) != 1 {
			t.Fatalf("the record holds %d entries of the reset, want one", len(events))
		}
		meta := events[0].Meta
		if meta["entries_removed"] != float64(4) || meta["entries_kept"] != float64(1) || meta["check_value_cleared"] != true || meta["key_from"] != "file" {
			t.Errorf("the reset's entry = %v", meta)
		}
		for name, value := range values {
			if strings.Contains(raw[0], value) {
				t.Errorf("the reset's entry holds the value of %s", name)
			}
		}
		if strings.Contains(raw[0], lost.KeyCheck()) || strings.Contains(raw[0], kept.KeyCheck()) {
			t.Errorf("the reset's entry holds a check value: %s", raw[0])
		}

		// The next start records the key in effect; the lost key is the one refused now.
		if err := auth.ConfirmSecretStoreKey(ctx, st, kept); err != nil {
			t.Fatalf("the start after the reset: %v", err)
		}
		if err := auth.ConfirmSecretStoreKey(ctx, st, lost); !errors.Is(err, auth.ErrSecretStoreKeyMismatch) {
			t.Errorf("the lost key is not refused after the reset: %v", err)
		}
		if _, err := auth.ResetSecretStoreKey(ctx, st, kept, adminActor(), nil); !errors.Is(err, auth.ErrSecretStoreKeyNotLost) {
			t.Errorf("a second reset = %v, want ErrSecretStoreKeyNotLost", err)
		}
	})
}
