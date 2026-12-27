// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	schemaeventing "github.com/olivaresai/olivares/modules/schema/eventing"
)

// sealerkeys.go: what a start does with a sealer key that a power cut took.
//
// Through 1.0.5 the engine wrote its sealer keys without flushing them, so a power cut in the
// seconds after the first start could leave a key file empty or cut short, or take its name,
// while the store kept what was sealed under it. Before any sealer is built, a start weighs
// each such key (settleSealerKeys):
//
//   - nothing is sealed under it: nothing is lost, so a new key takes its place, on the disk
//     before it is used, and the log says so;
//   - something is sealed under it, or it cannot be told: a new key would hide that it can never
//     be opened again, so none is made. The feature stays off, the rest of the engine starts, and
//     the log, `olivares doctor` and the console say what is lost and the command that starts over.
//
// A key file that holds anything is never overwritten: it is set aside under another name, and
// one that holds a whole key is never set aside.
//
// Only a start of the engine knows the engine's environment, which can supply a key, for example
// from a drop-in of its unit. A command run by hand calls no key lost that a start did not, and
// leaves the store its record of the key it works with.

// sealerKeySpec is one of the engine's sealer keys.
type sealerKeySpec struct {
	// purpose names it in the console and in `olivares keys reset-sealer --key`.
	purpose   string
	file, env string
	// sealed is what the store keeps sealed under it, counted.
	sealed string
	// off is what does not work while it is lost.
	off string
	// count counts what is sealed under it, without opening anything.
	count func(context.Context, sealedReader) (int, error)
	// after is what IT does once a new key is in place.
	after string
}

var sealerKeySpecs = []sealerKeySpec{
	{
		purpose: "secret-store", file: secretStoreKeyFile, env: secretStoreKeyEnv,
		sealed: "stored secret(s)",
		off:    "stored secrets cannot be read or written, and store: references do not resolve",
		count: func(ctx context.Context, r sealedReader) (int, error) {
			n, _, err := auth.SecretStoreHoldings(ctx, r.auth)
			return n, err
		},
		after: "enter the removed secrets again under the same names",
	},
	{
		purpose: "totp", file: totpSeedKeyFile, env: totpSeedKeyEnv,
		sealed: "authenticator app enrollment(s)",
		off:    "nobody can enroll or sign in with an authenticator app code",
		count: func(ctx context.Context, r sealedReader) (int, error) {
			return auth.SealedTOTPFactors(ctx, r.auth)
		},
		after: "the people whose enrollment was removed sign in with their password and enroll their authenticator app again",
	},
	{
		purpose: "sso", file: federationSecretKeyFile, env: federationSecretKeyEnv,
		sealed: "single sign-on configuration(s) with a secret",
		off:    "single sign-on configurations cannot be saved, and those with a secret cannot sign anyone in",
		count: func(ctx context.Context, r sealedReader) (int, error) {
			return auth.SealedSSOSecrets(ctx, r.auth)
		},
		after: "enter the client secret or the service provider key of each single sign-on configuration again",
	},
	{
		purpose: "eventing", file: eventingSecretKeyFile, env: eventingSecretKeyEnv,
		sealed: "event subscription secret(s) and credential(s)",
		off:    "event subscriptions are off and push notifications are not sent",
		count:  sealedEventingSecrets,
		after:  "give each event subscription a new signing secret and its delivery credential again",
	},
}

// sealerKeySpecFor is the spec of purpose, or false.
func sealerKeySpecFor(purpose string) (sealerKeySpec, bool) {
	for _, s := range sealerKeySpecs {
		if s.purpose == purpose {
			return s, true
		}
	}
	return sealerKeySpec{}, false
}

// recoverCommand is the command that starts over with a new key once this one is lost.
func (s sealerKeySpec) recoverCommand(dataDir string) string {
	if s.purpose == "secret-store" {
		return "olivares keys reset-store --data-dir " + shellQuote(dataDir) + " --" + resetStoreConfirmFlag + " --actor <who> --reason <why>"
	}
	return "olivares keys reset-sealer --key " + shellQuote(s.purpose) + " --data-dir " + shellQuote(dataDir) + " --" + resetStoreConfirmFlag + " --actor <who> --reason <why>"
}

// sealedReader reads what is sealed: the auth partition, and the tenants' module tables.
type sealedReader struct {
	auth interface {
		AuthView(context.Context, func(store.AuthScope) error) error
	}
	view tenantView
	// tenants are the organizations to count in, those this node does not serve included.
	tenants func(context.Context) ([]model.TenantID, error)
}

// storeSealedReader is the sealedReader of a running engine's store.
func storeSealedReader(st store.Store) sealedReader {
	return sealedReader{auth: st, view: st, tenants: func(ctx context.Context) ([]model.TenantID, error) {
		orgs, authoritative, err := visibleOrgs(ctx, st)
		if err != nil {
			return nil, err
		}
		return tenantInventory(ctx, st, orgs, authoritative)
	}}
}

// sealedEventingSecrets counts the event subscriptions and sinks that hold a value sealed
// under the eventing key: the instance's own (the system tenant's, which `olivares eventing
// subscriptions create` authors) and every organization's. An organization this node may not
// read (suspended, or of another region) keeps its subscriptions for when it is back, so the
// count is then an error, never a smaller number.
func sealedEventingSecrets(ctx context.Context, r sealedReader) (int, error) {
	orgs, err := r.tenants(ctx)
	if err != nil {
		return 0, err
	}
	tenants := []model.TenantID{model.SystemTenantID}
	for _, t := range orgs {
		if !t.IsZero() && !t.IsSystem() {
			tenants = append(tenants, t)
		}
	}
	sealedCols := map[model.Kind][]string{
		schemaeventing.SubscriptionKind:     {schemaeventing.ColSubSecret, schemaeventing.ColSubAuthValSealed},
		schemaeventing.SubscriptionSinkKind: {schemaeventing.ColSinkCred},
	}
	n := 0
	for _, tenant := range tenants {
		err := r.view.View(ctx, tenant, func(sc store.Scope) error {
			for kind, cols := range sealedCols {
				repo, err := sc.Ext(kind)
				if err != nil {
					return err
				}
				err = store.WalkPages(ctx, repo.List, model.Query{Limit: 500}, 1<<20, func(rows []model.Record) error {
					for _, row := range rows {
						for _, c := range cols {
							if v, _ := row[c].(string); v != "" {
								n++
								break
							}
						}
					}
					return nil
				})
				if err != nil {
					return fmt.Errorf("%s: %w", kind, err)
				}
			}
			return nil
		})
		if errors.Is(err, store.ErrNotFound) {
			continue // a membership names an organization that was deleted, with its subscriptions
		}
		if err != nil {
			return 0, fmt.Errorf("the event subscriptions of organization %s: %w", tenant, err)
		}
	}
	return n, nil
}

// The state of a sealer key file.
const (
	keyFileWhole     = "whole"
	keyFileMissing   = "missing"
	keyFileEmpty     = "empty"
	keyFileNotWhole  = "not_whole"
	keyFileUnusable  = "unusable" // there, but refused for another reason (its mode, its type): IT's to correct
	lostKeyMarkerExt = dr.LostKeyMarkerExt
)

// sealerKeyFileState says what is at path: a whole key, nothing, an empty file, a file that
// holds no whole key, or a file refused for another reason.
func sealerKeyFileState(path string) string {
	_, err := readAEADKeyFile(path)
	switch {
	case err == nil:
		return keyFileWhole
	case errors.Is(err, fs.ErrNotExist):
		return keyFileMissing
	case errors.Is(err, errKeyFileNotWhole):
		if fi, serr := os.Stat(path); serr == nil && fi.Size() == 0 {
			return keyFileEmpty
		}
		return keyFileNotWhole
	default:
		return keyFileUnusable
	}
}

// freshSealerKeyFileState is sealerKeyFileState for a file that another server of this data
// directory can have made a moment ago: an NFS client may go on answering that such a file is
// not there until the directory is opened again.
func freshSealerKeyFileState(path string) string {
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Close()
	}
	return sealerKeyFileState(path)
}

// lostSealerKeys holds, by key file path, why this process builds no sealer over it: a start
// found the file without a whole key, or without the file, while the store keeps what was
// sealed under it, or only the service has the key (keyOfTheService). loadOrCreateAEADKey
// answers with it instead of reading or minting.
var lostSealerKeys sync.Map // absolute path → error

// lostSealerKey is the refusal a sealer gets over a lost key.
func lostSealerKey(path string) error {
	if v, ok := lostSealerKeys.Load(absOrSame(path)); ok {
		return v.(error)
	}
	return nil
}

// sealerKeyFinding is what a start found for one sealer key and did about it.
type sealerKeyFinding struct {
	spec  sealerKeySpec
	path  string
	state string
	// shared says other nodes may use this store (PostgreSQL): one of them may hold the key.
	shared bool
	// sealed is how many values the store keeps under the key; -1 when it cannot be told, and
	// uncounted is then why.
	sealed    int
	uncounted error
	// othersKey says the store records the check value of a key that this process was not given,
	// though nothing is sealed under it yet. Another node of the store may hold it or, for a
	// command, the engine.
	othersKey bool
	// minted says a new key took the place of one that held nothing.
	minted bool
	// setAside is where the file that held no whole key went, when it held anything.
	setAside string
	// lost says what was sealed under the key cannot be opened: the feature is off.
	lost bool
	// unsaid says that a command found the key lost, which no start of the engine recorded: the
	// file is missing, or it holds no whole key and nothing is sealed under it (othersKey). The
	// engine may have the key from its own environment, so the command does not call it lost.
	unsaid bool
	// err is why a new key could not be put in place, when it could not.
	err error
}

// wayOut is what to do about a lost key: put it back from where it may still be, or start over.
// On a store other nodes may use, a node without the key is first of all a node that was not
// given it: starting over there would discard what the other nodes still open.
func (f sealerKeyFinding) wayOut(dataDir string) string {
	if f.unsaid {
		return "If the engine has this key, run this command with the engine's environment (" + f.spec.env + "). If it does not, start the engine: it says what is lost and how to recover"
	}
	from := "Put back " + f.spec.file + " from a backup taken with it (`olivares dr restore` or a copy of the file)"
	none := "no backup holds it"
	if f.shared {
		from = "If another node uses this store, give this one the same key (set " + f.spec.env + ", or copy its " + f.spec.file + "). Otherwise put back " +
			f.spec.file + " from a backup taken with it (`olivares dr restore` or a copy of the file)"
		none = "no node and no backup holds it"
	}
	return from + ", or, if " + none + ", start over with `" + f.spec.recoverCommand(dataDir) + "`"
}

// sentence is the finding in one sentence for the log, doctor and the console: what
// happened, what is lost, and the command that starts over.
func (f sealerKeyFinding) sentence(dataDir string) string {
	what := map[string]string{
		keyFileMissing:  "is missing",
		keyFileEmpty:    "is empty",
		keyFileNotWhole: "holds no whole key (cut short)",
	}[f.state]
	records := "this store records the key it works with"
	if f.shared {
		records = "this store, which other nodes may use, records the key it works with"
	}
	switch {
	case f.lost && f.unsaid:
		under := fmt.Sprintf("%d %s are sealed under it", f.sealed, f.spec.sealed)
		switch {
		case f.sealed < 0:
			under = fmt.Sprintf("what the store keeps sealed under it could not be counted (%v)", f.uncounted)
		case f.othersKey:
			under = records
		}
		return fmt.Sprintf("%s %s, and %s, but no start of the engine has recorded the key as lost: the engine may have it from its own environment", f.path, what, under)
	case f.lost && f.sealed < 0:
		return fmt.Sprintf("%s %s, and what the store keeps sealed under it could not be counted (%v), so no new key was made and %s. %s",
			f.path, what, f.uncounted, f.spec.off, f.wayOut(dataDir))
	case f.lost && f.othersKey:
		return fmt.Sprintf("%s %s, and %s, so no new key was made and %s. %s", f.path, what, records, f.spec.off, f.wayOut(dataDir))
	case f.lost:
		return fmt.Sprintf("%s %s, and %d %s sealed under it cannot be opened any more, so no new key was made and %s. %s: then %s",
			f.path, what, f.sealed, f.spec.sealed, f.spec.off, f.wayOut(dataDir), f.spec.after)
	case f.minted && f.setAside != "":
		return fmt.Sprintf("%s %s and nothing was sealed under it: a new key took its place, and the file was kept as %s", f.path, what, f.setAside)
	case f.minted:
		return fmt.Sprintf("%s %s and nothing was sealed under it: a new key took its place", f.path, what)
	case f.err != nil:
		return fmt.Sprintf("%s %s and nothing was sealed under it, but no new key could be put in its place (%v), so %s until the next start", f.path, what, f.err, f.spec.off)
	default:
		return fmt.Sprintf("%s %s and nothing was sealed under it: the next start that may write makes a new key", f.path, what)
	}
}

// weigh counts what is sealed under the key and says whether the key is lost: something is
// sealed under it, it cannot be told, or the store records a key that another may hold
// (othersMay), which is a node of a shared store or, for a command, the engine.
func (f *sealerKeyFinding) weigh(ctx context.Context, r sealedReader, othersMay bool) {
	f.sealed, f.uncounted = f.spec.count(ctx, r)
	if f.uncounted == nil && f.sealed == 0 && othersMay && f.spec.purpose == "secret-store" {
		// Removing the check value here would leave the one that holds the right key refused
		// at its next start.
		_, f.othersKey, f.uncounted = auth.SecretStoreHoldings(ctx, r.auth)
	}
	if f.uncounted != nil {
		f.sealed = -1
	}
	f.lost = f.sealed != 0 || f.othersKey
}

// serviceSettings are the OLIVARES_* values that the service of the installation at dataDir runs
// with, from the configuration file its install manifest names (config, or "" where there is none).
// A command run by hand does not have them. err is why a file that is there was not used.
func serviceSettings(dataDir string) (values map[string]string, config string, err error) {
	if config = installConfigFor(dataDir); config == "" {
		return nil, "", nil
	}
	if values, err = readServerEnvFile(config); errors.Is(err, fs.ErrNotExist) {
		return nil, config, nil // it says nothing about the service
	}
	return values, config, err
}

// keyOfTheService is why a command that boots without the environment of the service builds no
// sealer over a key, and makes no key file: the service has the key from there, or may have, and
// the file holds none or another one. The upgrade and the doctor of 1.0.5 left such a file. A
// command that only reads makes none either while nothing is sealed under the key.
type keyOfTheService string

func (e keyOfTheService) Error() string { return string(e) }

// missesKeyOfTheService says so for the key at path when the configuration of the service gives it
// one, as env, or could not be read.
func missesKeyOfTheService(dataDir, path, env string) error {
	settings, config, unread := serviceSettings(dataDir)
	key, err := readAEADKeyFile(path)
	defer clear(key)
	given := strings.TrimSpace(settings[env])
	switch {
	case given != "" && base64.StdEncoding.EncodeToString(key) != given:
		return keyOfTheService(fmt.Sprintf("%s gives the service this key (%s), and this command runs without it", config, env))
	case unread != nil && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, errKeyFileNotWhole)):
		return keyOfTheService(fmt.Sprintf("%s, which may give the service this key (%s), was not read: %v", config, env, unread))
	}
	return nil
}

// sealerUnavailable logs that this boot has no sealer, and what is off without it: an error, unless
// only the service has the key, which is no fault.
func (b *bootState) sealerUnavailable(off string, err error) {
	if errors.As(err, new(keyOfTheService)) {
		b.log.Info(off, "err", err)
		return
	}
	b.log.Error(off, "err", err)
}

// settleSealerKeys weighs, before any sealer is built, each sealer key whose file is missing
// or holds no whole key, and records what it found (b.sealerKeyFindings). A key the environment
// supplies is not a file and is not weighed, nor is one that only the service has. One that only
// the service may have is not reported (keyOfTheService). A boot that may not write only reports,
// and so does one that verifies a backup or a restore: a reset is an event, and the ledger of a
// store being verified must end where its bundle says. A read-only one makes no key file at all.
func (b *bootState) settleSealerKeys(ctx context.Context) {
	b.sealerKeyFindings = nil
	r := storeSealedReader(b.st)
	for _, spec := range sealerKeySpecs {
		path := filepath.Join(b.cfg.DataDir, spec.file)
		lostSealerKeys.Delete(absOrSame(path))
		if strings.TrimSpace(osGetenv(spec.env)) != "" {
			if b.cfg.ServeMode {
				b.forgetLoss(spec, path, "is not used: the engine has the key from "+spec.env)
			}
			continue
		}
		if spec.purpose == "secret-store" {
			// A half-done rotation is the rotation command's to finish (newSecretSealer).
			if pending, err := storeKeyRotationPending(b.cfg.DataDir); err != nil || pending {
				continue
			}
		}
		if !b.cfg.ServeMode {
			if err := missesKeyOfTheService(b.cfg.DataDir, path, spec.env); err != nil {
				lostSealerKeys.Store(absOrSame(path), err)
				continue
			}
		}
		f, ok := b.settleSealerKey(ctx, spec, path, r)
		if !ok {
			if b.cfg.ReadOnly && f.state == keyFileMissing {
				lostSealerKeys.Store(absOrSame(path), keyOfTheService(path+" is missing and nothing is sealed under it: a command that only reads makes no key"))
			}
			continue
		}
		line := f.sentence(b.cfg.DataDir)
		if f.unsaid {
			lostSealerKeys.Store(absOrSame(path), keyOfTheService(line+". "+f.wayOut(b.cfg.DataDir)))
			continue
		}
		b.sealerKeyFindings = append(b.sealerKeyFindings, f)
		switch {
		case f.lost:
			lostSealerKeys.Store(absOrSame(path), errors.New(line))
			b.log.Error("sealer keys: "+line, "key", spec.purpose, "sealed", f.sealed)
		case f.err != nil:
			b.log.Error("sealer keys: "+line, "key", spec.purpose)
		default:
			b.log.Warn("sealer keys: "+line, "key", spec.purpose)
		}
	}
}

// forgetLoss removes the record that the key at path is lost: the engine has the key again.
func (b *bootState) forgetLoss(spec sealerKeySpec, path, why string) {
	if b.cfg.ReadOnly || b.cfg.DRVerify {
		return
	}
	if err := os.Remove(path + lostKeyMarkerExt); err == nil {
		b.log.Info("sealer keys: "+path+" "+why+"; the record that it was lost is removed", "key", spec.purpose)
	}
}

// settleSealerKey weighs one key. It reports false when there is nothing to say: the key is
// whole, the file is refused for another reason (the sealer says why), or it is a first start
// (no file, nothing sealed).
func (b *bootState) settleSealerKey(ctx context.Context, spec sealerKeySpec, path string, r sealedReader) (sealerKeyFinding, bool) {
	marker := path + lostKeyMarkerExt
	readOnly := b.cfg.ReadOnly || b.cfg.DRVerify
	command := !b.cfg.ServeMode && !b.cfg.DRVerify && !b.cfg.LostKeyConfirmed
	f := sealerKeyFinding{spec: spec, path: path, state: sealerKeyFileState(path), shared: b.eng == store.EnginePostgres}
	if f.state != keyFileWhole && f.state != keyFileUnusable {
		if f.weigh(ctx, r, f.shared || command); f.lost {
			// A server that shares this data directory and starts at the same moment can have made the
			// key after the look above, and recorded it in the store before the count. It is there now.
			f.state = freshSealerKeyFileState(path)
		}
	}
	switch f.state {
	case keyFileWhole:
		b.forgetLoss(spec, path, "is whole again")
		return f, false
	case keyFileUnusable:
		return f, false
	}
	_, merr := os.Lstat(marker)
	markedLost := merr == nil
	f.unsaid = f.lost && (f.state == keyFileMissing || f.othersKey) && !markedLost && !b.cfg.ServeMode
	switch {
	case f.lost:
		if f.state == keyFileMissing && f.sealed != 0 && !markedLost && !f.unsaid && !readOnly {
			// Every later process refuses to mint over it too (loadOrCreateAEADKey), and no backup
			// deletes an earlier one (dr.SealerKeysNotCarried), whether the values under it were
			// counted or could not be. The start that counts none makes a new key and removes this.
			if err := secure.CreateSecretFile(marker, []byte(f.sentence(b.cfg.DataDir)+"\n")); err != nil && !errors.Is(err, fs.ErrExist) {
				b.log.Error("sealer keys: cannot record that "+path+" is lost; a later command may make a new key over it", "err", err)
			}
		}
		return f, true
	case f.state == keyFileMissing && !markedLost:
		// A first start, or a lost name with nothing under it: the sealer makes the key as
		// always, unless the store records the check value of the one that is gone. What a store
		// that other nodes may use records since the count is another node's.
		if spec.purpose != "secret-store" || readOnly || f.shared {
			return f, false
		}
		if _, recorded, err := auth.SecretStoreHoldings(ctx, b.st); err != nil || !recorded {
			return f, false
		}
	}
	if readOnly {
		return f, true
	}
	actor, err := auth.NewSystemOperator(viaBootSealerKeys, "a start found "+spec.file+" "+f.state+" with nothing sealed under it")
	if err != nil {
		f.err = err
		return f, true
	}
	f.setAside, f.err = replaceSealerKey(ctx, b.st, spec, path, actor)
	f.minted = f.err == nil
	return f, true
}

// replaceSealerKey puts a new key at path in place of one that holds no whole key, or of
// none: a file that holds anything is set aside under a new name, an empty one removed, and
// the new key is on the disk, flushed, before this returns. For the secret store, the check
// value of the lost key is removed first, in an audited reset, so the store records the new
// one, recorded as actor's. It returns where the old file went, if anywhere.
//
// Two processes that start at once over one unusable key do this one after the other, and the
// second finds the first one's key and keeps it: each seals with the key that is on the disk.
func replaceSealerKey(ctx context.Context, st store.Store, spec sealerKeySpec, path string, actor auth.Principal) (setAside string, err error) {
	defer secure.LockDir(filepath.Dir(path))()
	if sealerKeyFileState(path) == keyFileWhole {
		return "", sealerKeyReplaced(path)
	}
	key := make([]byte, 32)
	defer clear(key)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	if spec.purpose == "secret-store" {
		if _, recorded, err := auth.SecretStoreHoldings(ctx, st); err != nil {
			return "", err
		} else if recorded {
			sealer, err := secretSealerFromKey(key)
			if err != nil {
				return "", err
			}
			if _, err := auth.ResetSecretStoreKey(ctx, st, sealer, actor, map[string]any{"key_from": "file"}); err != nil && !errors.Is(err, auth.ErrSecretStoreKeyNotLost) {
				return "", err
			}
		}
	}
	if setAside, err = setAsideKeyFile(path); err != nil {
		return "", err
	}
	if err := createAEADKeyFile(path, key); err != nil && (!errors.Is(err, fs.ErrExist) || sealerKeyFileState(path) != keyFileWhole) {
		return setAside, err
	}
	return setAside, sealerKeyReplaced(path)
}

// sealerKeyReplaced drops what said the key at path was lost, now that a whole one is there.
func sealerKeyReplaced(path string) error {
	if err := os.Remove(path + lostKeyMarkerExt); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	lostSealerKeys.Delete(absOrSame(path))
	return secure.SyncDir(filepath.Dir(path))
}

// setAsideKeyFile clears the name path for a new key without losing a byte: a file that
// holds anything is renamed to path.unusable-<UTC time>, an empty one is removed, nothing
// is done when there is no file. A file that holds a whole key is refused: something may be
// sealed under it. It returns the new name of a file it renamed.
func setAsideKeyFile(path string) (string, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if sealerKeyFileState(path) == keyFileWhole {
		return "", fmt.Errorf("%s holds a whole key, so it is not set aside", path)
	}
	if fi.Mode().IsRegular() && fi.Size() == 0 {
		if err := os.Remove(path); err != nil {
			return "", err
		}
		return "", secure.SyncDir(filepath.Dir(path))
	}
	aside := path + ".unusable-" + time.Now().UTC().Format("20060102T150405Z")
	if _, err := os.Lstat(aside); err == nil {
		return "", fmt.Errorf("cannot set %s aside: %s exists", path, aside)
	}
	if err := os.Rename(path, aside); err != nil {
		return "", err
	}
	return aside, secure.SyncDir(filepath.Dir(path))
}

// sealerKeyProblem is the console's account of a lost sealer key (api.KeyInfo): how many
// values are sealed under it (-1: not counted) and the command that starts over.
func (b *bootState) sealerKeyProblem(purpose string) (lost bool, sealed int, startOver string) {
	for _, f := range b.sealerKeyFindings {
		if f.spec.purpose == purpose && f.lost {
			return true, f.sealed, f.spec.recoverCommand(b.cfg.DataDir)
		}
	}
	return false, 0, ""
}
