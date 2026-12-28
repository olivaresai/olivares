// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
)

// verifyBundleScratch proves an uploaded DR bundle restores to a ledger-continuity-
// safe state in a THROWAWAY directory, WITHOUT touching the live store. It is the gate
// the console restore blocks on before it overwrites production: the snapshot is
// copied into a scratch SQLite db, the signer is the one the bundle's ledger was signed
// with (bundleSigner), and dr.RestoreVerify re-checks every tenant chain + per-event
// signatures + checkpoints + tip continuity + key fingerprint. A non-OK report means the
// bundle is NOT safe to promote — the caller must refuse and leave the live data dir intact.
// When only the checkpoints failed and the key service did not give the key they may be
// signed with, the error is audit.ErrCheckpointKeyUnavailable: nobody judged the ledger.
//
// server is this server's signer, which holds the keys no bundle carries. nil has none.
// tmpDir is a bundle already ExtractBundle'd (snapshot at tmpDir/<m.Store.File>, each
// sealed key at tmpDir/<KeyRef.File>); cipher is the operator's opened KEK; register
// is the register func the live store opens with (DRConfig.RegisterSchema), so the
// scratch registry, and with it the guard edition, is the one the snapshot was written under.
func verifyBundleScratch(ctx context.Context, tmpDir string, m *dr.Manifest, cipher *dr.KeyCipher, server *audit.Signer, register func(store.ExtensionRegistry) error) (*dr.RestoreReport, error) {
	if m.EngineKind != "sqlite" {
		// SQLite promotion uses this directory verifier. PostgreSQL console restore
		// uses the composition root's scratch database verifier.
		return nil, fmt.Errorf("scratch verify supports the sqlite engine only, bundle is %q", m.EngineKind)
	}
	signer, err := bundleSigner(tmpDir, m, cipher, server)
	if err != nil {
		return nil, err
	}

	st, err := openScratchSnapshot(ctx, filepath.Join(tmpDir, filepath.FromSlash(m.Store.File)), tmpDir, signer, register)
	if err != nil {
		return nil, fmt.Errorf("open scratch store: %w", err)
	}
	defer func() { _ = st.Close() }()

	cpv, unread, err := checkpointKeys(ctx, signer)
	if err != nil {
		return nil, err
	}
	rep, err := dr.RestoreVerify(ctx, st, m, signer.PublicKey(), cpv, signer.PriorKeys()...)
	if err == nil && unread != nil && rep.KeyServiceMissing {
		return nil, fmt.Errorf("%w; run this again when the key service answers", unread)
	}
	return rep, err
}

// checkpointKeys returns the keys that verify the checkpoints signer's installation signed.
// When the key service does not give the public half of its key, they are the on-box ones and
// unread says why: what they refuse was then not judged.
func checkpointKeys(ctx context.Context, signer *audit.Signer) (keys *audit.CheckpointVerifier, unread, err error) {
	keys, err = signer.CheckpointVerifier(ctx)
	if errors.Is(err, audit.ErrCheckpointKeyUnavailable) {
		return signer.OnBoxCheckpointVerifier(), err, nil
	}
	return keys, nil, err
}

// bundleSigner is the signer of the bundle's ledger: the audit key it carries, or this
// server's when the operator holds that key (OLIVARES_AUDIT_SIGNING_KEY_FILE and its other
// forms) and the bundle only names it, be it the key in use or one a rotation retired. The key
// service that signs checkpoints is part of the server's configuration and in no bundle, so it
// is this server's either way.
func bundleSigner(tmpDir string, m *dr.Manifest, cipher *dr.KeyCipher, server *audit.Signer) (*audit.Signer, error) {
	ref, carried, ok := m.AuditSigningKey()
	if !ok {
		return nil, fmt.Errorf("bundle manifest records no audit-role signing key")
	}
	if !carried {
		if server == nil || !slices.ContainsFunc(append([]ed25519.PublicKey{server.PublicKey()}, server.PriorKeys()...),
			func(k ed25519.PublicKey) bool { return dr.PubFingerprint(k) == ref.PubSHA256 }) {
			return nil, fmt.Errorf("the ledger of this backup is signed with an audit key the operator holds (sha256 %s): the bundle does not carry it, and it is not the key of this server", ref.PubSHA256)
		}
		return server, nil
	}
	priv, err := decryptAuditKey(tmpDir, ref, cipher)
	if err != nil {
		return nil, err
	}
	var opts []audit.Option
	if server != nil {
		if server.PublicKey().Equal(priv.Public()) {
			return server, nil
		}
		opts = append(opts, audit.WithCheckpointKey(server.CheckpointKey()))
	}
	signer, err := audit.NewSigner(priv, opts...)
	if err != nil {
		return nil, fmt.Errorf("build signer from restored key: %w", err)
	}
	return signer, nil
}

// openScratchSnapshot opens a disposable copy with the same schema census as
// the live engine. The original snapshot bytes remain the authenticated payload.
//
// The copy gets a folder of its own below dir. Opening a store takes a lock on the folder that
// holds it, and dir is a scratch folder whose lock this process already holds (dr.Scratch): in dir
// itself the open would wait for this process and then fail.
func openScratchSnapshot(ctx context.Context, snapshot, dir string, signer *audit.Signer, register func(store.ExtensionRegistry) error) (store.Store, error) {
	own, err := os.MkdirTemp(dir, "open-")
	if err != nil {
		return nil, fmt.Errorf("stage scratch snapshot: %w", err)
	}
	scratch := filepath.Join(own, "olivares.db")
	if err := dr.CopyFile(snapshot, scratch); err != nil {
		return nil, fmt.Errorf("stage scratch snapshot: %w", err)
	}
	return sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: scratch, SignEvent: signer.SignEvent}, register)
}

// decryptAuditKey decrypts the bundle's audit-role signing key and parses the
// Ed25519 private key (the data-dir format is base64 of the 64-byte private key).
func decryptAuditKey(tmpDir string, ref dr.KeyRef, cipher *dr.KeyCipher) (ed25519.PrivateKey, error) {
	sealed, err := os.ReadFile(filepath.Join(tmpDir, filepath.FromSlash(ref.File)))
	if err != nil {
		return nil, fmt.Errorf("read sealed audit key: %w", err)
	}
	plain, err := cipher.Open(sealed)
	if err != nil {
		return nil, fmt.Errorf("decrypt audit key (wrong passphrase?): %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(plain)))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("restored audit key is not a base64 Ed25519 private key")
	}
	return ed25519.PrivateKey(raw), nil
}
