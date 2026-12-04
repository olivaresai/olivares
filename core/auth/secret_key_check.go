// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"crypto/hmac"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Which key the secret store is sealed under.
//
// The store records a check value of its key: a keyed MAC of a fixed label under
// the key (the composition root's sealer computes it; it is the probe a backup's
// manifest records for the same key). It is one row of secret_entries, so every node
// of the store reads the same one, and it is written in the transaction that seals
// the first secret, and again in the one that seals them all under a new key
// (RekeySecretStore). The row's name is one no secret can have (ValidateSecretName
// refuses the ':'), so no reference, listing or person reaches it.
//
// A node whose key does not give the recorded value does not start (the caller
// refuses it), and no write seals a value under such a key.

// secretKeyCheckName names the check value's row in the global scope.
const secretKeyCheckName = "olivares:secret-store-key-check"

// SecretStoreKeyRecordAction is the record's action for the store's first check value:
// from then on the store names the key it is sealed under, and a node with another key
// does not start. A rotation records the next key's (SecretStoreRekeyAction) and a reset
// clears it (SecretStoreKeyResetAction), each in its own entry.
const SecretStoreKeyRecordAction = "secret.store_key.record"

// secretKeyCheckActor is who records the first check value: the engine, at its start or in
// the transaction that seals the first secret, whoever's secret that is.
const secretKeyCheckActor = "system:secret-store"

// ErrSecretStoreKeyMismatch means the key a node was given is not the key the store
// is sealed under. It carries no key material.
var ErrSecretStoreKeyMismatch = errors.New("secret store key does not match the key in effect for this store")

// SecretKeyChecker is a SecretSealer that names its key by a check value: a keyed
// MAC of a fixed label under the key, never the key and nothing that tests a key
// more cheaply than that MAC. The engine's sealer is one. A sealer that is not (a
// test double) is not compared, and leaves no check value.
type SecretKeyChecker interface {
	KeyCheck() string
}

func keyCheckOf(s SecretSealer) (string, bool) {
	c, ok := s.(SecretKeyChecker)
	if !ok {
		return "", false
	}
	v := c.KeyCheck()
	return v, v != ""
}

func isSecretKeyCheck(row model.SecretEntry) bool {
	return row.Scope == GlobalSecretScope && row.Name == secretKeyCheckName
}

// loadSecretKeyCheck returns the store's check value row, when it has one.
func loadSecretKeyCheck(ctx context.Context, as store.AuthScope) (model.SecretEntry, bool, error) {
	rows, _, err := as.Secrets().List(ctx, model.Query{Filters: []model.Filter{
		{Column: "scope", Op: model.OpEq, Value: GlobalSecretScope.String()},
		{Column: "name", Op: model.OpEq, Value: secretKeyCheckName},
	}, Limit: 1})
	if err != nil || len(rows) == 0 {
		return model.SecretEntry{}, false, err
	}
	return rows[0], true, nil
}

// keepSecretKeyCheck is called inside the transaction that seals a value under
// sealer, and at a start that may write: with no check value yet it records sealer's
// (when says which of the two, recordSecretKeyCheck), and when the store records
// another it refuses with ErrSecretStoreKeyMismatch, so nothing is sealed.
func keepSecretKeyCheck(ctx context.Context, as store.AuthScope, sealer SecretSealer, when string) error {
	check, ok := keyCheckOf(sealer)
	if !ok {
		return nil
	}
	row, found, err := loadSecretKeyCheck(ctx, as)
	if err != nil {
		return err
	}
	if found {
		if !hmac.Equal([]byte(row.ValueSealed), []byte(check)) {
			return ErrSecretStoreKeyMismatch
		}
		return nil
	}
	return recordSecretKeyCheck(ctx, as, check, when)
}

// recordSecretKeyCheck writes the store's first check value and its entry in the record,
// in the caller's transaction: the record holds the entry exactly when the store holds the
// value. when says what wrote it ("start", or "first_seal" for the transaction that seals
// the first secret). The entry carries no key material and not the check value.
func recordSecretKeyCheck(ctx context.Context, as store.AuthScope, check, when string) error {
	if _, err := as.Secrets().Create(ctx, secretKeyCheckRow(check)); err != nil {
		return err
	}
	_, err := as.Audit().Append(ctx, model.AuditDraft{
		Actor: secretKeyCheckActor, ActorKind: model.ActorSystem,
		Action: SecretStoreKeyRecordAction, TargetKind: secretEntryKind,
		Meta: map[string]any{"recorded_at": when},
	})
	return err
}

// secretKeyCheckRow is a new check value row: the value in value_sealed, which a
// sealer never opens (it has no sealed form's prefix), and no hint.
func secretKeyCheckRow(check string) model.SecretEntry {
	return model.SecretEntry{
		Scope: GlobalSecretScope, Name: secretKeyCheckName, ValueSealed: check,
		Description: "check value of the store's key (a keyed MAC, not the key)",
	}
}

// errStopWalk ends a walk that has found what it looked for.
var errStopWalk = errors.New("auth: walk stopped")

// CheckSecretStoreKey reports whether sealer's key is the key the store is sealed
// under, and changes nothing. With a check value recorded, the key must give it;
// without one (a store made before it existed), the key must open a stored secret,
// or the store must hold none. A mismatch is ErrSecretStoreKeyMismatch. recorded
// says whether the store records a check value.
func CheckSecretStoreKey(ctx context.Context, st authViewer, sealer SecretSealer) (recorded bool, err error) {
	if sealer == nil {
		return false, ErrNoSecretSealer
	}
	check, named := keyCheckOf(sealer)
	var row model.SecretEntry
	entries, opens := false, false
	err = st.AuthView(ctx, func(as store.AuthScope) error {
		var lerr error
		row, recorded, lerr = loadSecretKeyCheck(ctx, as)
		if lerr != nil || recorded {
			return lerr
		}
		entries, opens = false, false
		walk := store.WalkPages(ctx, as.Secrets().List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.SecretEntry) error {
				for _, r := range rows {
					entries = true
					value, oerr := sealer.Open(ctx, r.Scope, r.ValueSealed)
					clear(value)
					if oerr == nil {
						opens = true
						return errStopWalk
					}
				}
				return nil
			})
		if errors.Is(walk, errStopWalk) {
			return nil
		}
		return walk
	})
	switch {
	case err != nil:
		return false, err
	case recorded && named && !hmac.Equal([]byte(row.ValueSealed), []byte(check)):
		return true, ErrSecretStoreKeyMismatch
	case !recorded && entries && !opens:
		return false, ErrSecretStoreKeyMismatch
	}
	return recorded, nil
}

// How long a node that may not write waits at its start for the active node to record
// the store's first check value, and how often it looks. Variables so a test can make
// the wait short; nothing else sets them.
var (
	secretKeyCheckWait = 60 * time.Second
	secretKeyCheckPoll = time.Second
)

// ConfirmSecretStoreKey is CheckSecretStoreKey at a start that may write: when the
// key is right and the store records no check value yet, it records sealer's. A
// node that may not write (a PostgreSQL standby) records nothing: on a store that
// records none yet, it waits for the active node's first one (it records it at its
// own start) and compares with it, so a standby started at the same instant as the
// leader on an empty store is refused for another key at its start, as it would be
// later. While nothing is recorded within secretKeyCheckWait (no active node), it is
// not refused: its writes are, and the first value recorded then decides.
func ConfirmSecretStoreKey(ctx context.Context, st authStorage, sealer SecretSealer) error {
	recorded, err := CheckSecretStoreKey(ctx, st, sealer)
	if err != nil || recorded {
		return err
	}
	if _, ok := keyCheckOf(sealer); !ok {
		return nil
	}
	err = st.AuthMutate(ctx, func(as store.AuthScope) error { return keepSecretKeyCheck(ctx, as, sealer, "start") })
	switch {
	case errors.Is(err, store.ErrNotLeader), errors.Is(err, store.ErrReadOnly):
		return awaitSecretKeyCheck(ctx, st, sealer)
	case errors.Is(err, store.ErrConflict):
		// Another node recorded one at the same moment: compare with it.
		_, err = CheckSecretStoreKey(ctx, st, sealer)
	}
	return err
}

// awaitSecretKeyCheck re-reads the store until it records a check value, then
// compares sealer's with it (ErrSecretStoreKeyMismatch on another key). It gives up
// without an error after secretKeyCheckWait, or when ctx ends.
func awaitSecretKeyCheck(ctx context.Context, st authViewer, sealer SecretSealer) error {
	deadline := time.NewTimer(secretKeyCheckWait)
	defer deadline.Stop()
	tick := time.NewTicker(secretKeyCheckPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			return nil
		case <-tick.C:
		}
		recorded, err := CheckSecretStoreKey(ctx, st, sealer)
		if err != nil || recorded {
			return err
		}
	}
}
