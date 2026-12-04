// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"crypto/hmac"
	"fmt"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Changing the key the secret store seals under.
//
// Every stored secret (a deployment-wide secret, a session's env/ and credential/
// entries, an MCP credential, a connection credential, a git-host credential, a
// vault item, a provider key) is one row of secret_entries, sealed under one
// engine-held key. RekeySecretStore opens each row with the key in effect and seals
// it again under the next key, with the same scope bound, in ONE transaction that
// also writes the record's entry. So the store is never left with some entries
// under one key and some under the other: before the commit every entry opens with
// the current key, after it every entry opens with the next one, and the record
// holds the entry exactly when the entries were sealed again.
//
// The caller (olivares keys rotate-store) holds both keys and decides which one the
// engine reads next; this function never sees key material, only the two sealers.

// SecretStoreRekeyAction is the record's action for a rotation of the store's key.
const SecretStoreRekeyAction = "secret.store_key.rotate"

// rekeyPageSize is the page each read of the walk asks for, and rekeyMaxEntries a
// runaway bound far above any real store, not a working limit: a walk that passes
// it stops with store.ErrPageCapacity and the transaction changes nothing.
const (
	rekeyPageSize   = 1000
	rekeyMaxEntries = 10_000_000
)

// RekeyResult counts what one RekeySecretStore call found.
type RekeyResult struct {
	// Resealed is how many entries opened with the current key and were sealed
	// again under the next one.
	Resealed int
	// AlreadyNext is how many entries already opened with the next key and were
	// left as they are: a rotation that committed and is being finished.
	AlreadyNext int
}

// RekeyEntry names one stored secret by its scope and name. It never holds a value.
type RekeyEntry struct {
	Scope model.TenantID
	Name  string
}

// RekeyUnopenableError reports the entries neither key opens. The transaction that
// found them wrote nothing.
type RekeyUnopenableError struct {
	Entries []RekeyEntry
}

func (e *RekeyUnopenableError) Error() string {
	names := make([]string, 0, len(e.Entries))
	for _, entry := range e.Entries {
		names = append(names, fmt.Sprintf("%q in scope %s", entry.Name, entry.Scope))
	}
	return fmt.Sprintf("auth: %d stored secret(s) open with neither the store's key nor the next one, so nothing was changed: %s",
		len(e.Entries), strings.Join(names, ", "))
}

// RekeyState is what a read-only pass over the stored secrets found.
type RekeyState struct {
	// Current is how many entries open with the current key.
	Current int
	// Next is how many entries the current key does not open and the next key does.
	Next int
	// Unopenable names the entries neither key opens.
	Unopenable []RekeyEntry
}

// rekeySecretKeyCheck records next's check value in place of current's, in the
// transaction that seals the secrets again, so the store names the key it is sealed
// under at every commit. A recorded value that is neither key's refuses the
// rotation: current is not the key in effect. A next that names no check value
// leaves none, and the next start records it from a secret its key opens.
func rekeySecretKeyCheck(ctx context.Context, as store.AuthScope, current, next SecretSealer) error {
	row, found, err := loadSecretKeyCheck(ctx, as)
	if err != nil {
		return err
	}
	secrets := as.Secrets()
	cur, curOK := keyCheckOf(current)
	nxt, nxtOK := keyCheckOf(next)
	if !found {
		if !nxtOK {
			return nil
		}
		_, err = secrets.Create(ctx, secretKeyCheckRow(nxt))
		return err
	}
	switch {
	case nxtOK && hmac.Equal([]byte(row.ValueSealed), []byte(nxt)):
		return nil
	case curOK && !hmac.Equal([]byte(row.ValueSealed), []byte(cur)):
		return ErrSecretStoreKeyMismatch
	case !nxtOK:
		return secrets.Delete(ctx, row.ID)
	}
	row.ValueSealed = nxt
	_, err = secrets.Update(ctx, row)
	return err
}

// SecretStoreKeyState reads every stored secret once, in a read-only transaction,
// and counts which of the two keys opens it. It changes nothing. next may be nil
// when no rotation is under way: an entry current does not open is then unopenable.
// It is how a rotation finds an entry it could not seal again before it writes
// anything, and how an interrupted one tells whether the entries were sealed again.
func SecretStoreKeyState(ctx context.Context, st store.Store, current, next SecretSealer) (RekeyState, error) {
	if current == nil {
		return RekeyState{}, ErrNoSecretSealer
	}
	var state RekeyState
	err := st.AuthView(ctx, func(as store.AuthScope) error {
		state = RekeyState{}
		return store.WalkPages(ctx, as.Secrets().List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.SecretEntry) error {
				for _, row := range rows {
					if isSecretKeyCheck(row) {
						continue
					}
					value, err := current.Open(ctx, row.Scope, row.ValueSealed)
					clear(value)
					if err == nil {
						state.Current++
						continue
					}
					if next != nil {
						value, err = next.Open(ctx, row.Scope, row.ValueSealed)
						clear(value)
						if err == nil {
							state.Next++
							continue
						}
					}
					state.Unopenable = append(state.Unopenable, RekeyEntry{Scope: row.Scope, Name: row.Name})
				}
				return nil
			})
	})
	if err != nil {
		return RekeyState{}, err
	}
	return state, nil
}

// RekeySecretStore seals every stored secret again under next, in one transaction.
//
// Each entry is opened with current and sealed with next under its own scope. An
// entry that current does not open but next does was sealed again by an earlier,
// committed run and is left as it is. An entry neither opens ends the transaction
// with a RekeyUnopenableError that names every such entry: nothing is written.
//
// When at least one entry was sealed again, or the store holds none, the same
// transaction writes one entry in the record (SecretStoreRekeyAction) with the
// actor, the two counts and the caller's meta. A run that finds every entry already
// under next writes nothing at all: that rotation's entry is already in the record.
// meta is the caller's non-secret context (which backup was taken first); it must
// never carry key material.
func RekeySecretStore(ctx context.Context, st store.Store, current, next SecretSealer, actor Principal, meta map[string]any) (RekeyResult, error) {
	if current == nil || next == nil {
		return RekeyResult{}, ErrNoSecretSealer
	}
	var res RekeyResult
	err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		// The counts restart with the transaction: a store that retries the callback
		// must not report the entries of an attempt it rolled back.
		res = RekeyResult{}
		var unopenable []RekeyEntry
		secrets := as.Secrets()
		walk := store.WalkPages(ctx, secrets.List, model.Query{Limit: rekeyPageSize}, rekeyMaxEntries,
			func(rows []model.SecretEntry) error {
				for _, row := range rows {
					if isSecretKeyCheck(row) {
						continue
					}
					value, oerr := current.Open(ctx, row.Scope, row.ValueSealed)
					if oerr != nil {
						done, nerr := next.Open(ctx, row.Scope, row.ValueSealed)
						clear(done)
						if nerr != nil {
							unopenable = append(unopenable, RekeyEntry{Scope: row.Scope, Name: row.Name})
							continue
						}
						res.AlreadyNext++
						continue
					}
					sealed, serr := next.Seal(ctx, row.Scope, value)
					if serr == nil && isHexFingerprintHint(row.Hint) {
						if fp, ok := next.(SecretFingerprinter); ok {
							row.Hint = fp.Fingerprint(row.Scope, row.Name, value)
						}
					}
					clear(value)
					if serr != nil {
						return serr
					}
					row.ValueSealed = sealed
					if _, uerr := secrets.Update(ctx, row); uerr != nil {
						return uerr
					}
					res.Resealed++
				}
				return nil
			})
		if walk != nil {
			return walk
		}
		if len(unopenable) > 0 {
			return &RekeyUnopenableError{Entries: unopenable}
		}
		if res.Resealed == 0 && res.AlreadyNext > 0 {
			return nil
		}
		if err := rekeySecretKeyCheck(ctx, as, current, next); err != nil {
			return err
		}
		entry := map[string]any{}
		for k, v := range meta {
			entry[k] = v
		}
		entry["entries_resealed"] = res.Resealed
		entry["entries_already_resealed"] = res.AlreadyNext
		return metaAudit(ctx, as, actor, SecretStoreRekeyAction, secretEntryKind, "", entry)
	})
	if err != nil {
		return RekeyResult{}, err
	}
	return res, nil
}
