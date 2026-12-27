// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// keyService signs checkpoints and rotation boundaries off the server.
type keyService struct{ priv *ecdsa.PrivateKey }

func (k keyService) SignCheckpoint(_ context.Context, preimage []byte) ([]byte, error) {
	digest := sha256.Sum256(preimage)
	return ecdsa.SignASN1(rand.Reader, k.priv, digest[:])
}
func (k keyService) PublicKey(context.Context) ([]byte, error) {
	return x509.MarshalPKIXPublicKey(&k.priv.PublicKey)
}
func (keyService) Algorithm() audit.SigAlg { return audit.AlgECDSAP256SHA256 }
func (keyService) KeyID() string           { return "ledger-key" }

// onBoxService signs with an on-box key what only the key service should.
type onBoxService struct {
	keyService
	priv ed25519.PrivateKey
}

func (k onBoxService) SignCheckpoint(_ context.Context, preimage []byte) ([]byte, error) {
	return ed25519.Sign(k.priv, preimage), nil
}

// rotatedLedger is the store of an installation whose audit key was rotated from old to key.
type rotatedLedger struct {
	kms      keyService
	old, key ed25519.PrivateKey
	path     string
	tenant   model.TenantID
}

func newRotatedLedger(t *testing.T) *rotatedLedger {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, old := genKey(t)
	_, key := genKey(t)
	e := newEstateWithKey(t, old)
	l := &rotatedLedger{kms: keyService{priv}, old: old, key: key, path: e.dbPath, tenant: e.newTenant(t)}
	e.appendN(t, l.tenant, 3)
	e.checkpointAll(t)
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	return l
}

func pubOf(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

// inUse is the signer of the installation after the rotation, with its history.
func (l *rotatedLedger) inUse(t *testing.T) *audit.Signer {
	return newSigner(t, l.key, audit.WithPriorKeys(pubOf(l.old)), audit.WithCheckpointKey(l.kms))
}

func newSigner(t *testing.T, key ed25519.PrivateKey, opts ...audit.Option) *audit.Signer {
	t.Helper()
	s, err := audit.NewSigner(key, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// as opens the store at path with signer, runs fn over it and closes it.
func as(t *testing.T, path string, signer *audit.Signer, fn func(*estate)) {
	t.Helper()
	st, err := sqlstore.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: path, SignEvent: signer.SignEvent}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	fn(&estate{st: st, signer: signer, dbPath: path})
}

// boundary records in every ledger the end of the old key, as `olivares audit key-transition`
// does, signed by signer's checkpoint key.
func (l *rotatedLedger) boundary(t *testing.T, e *estate, signer *audit.Signer) {
	t.Helper()
	for _, tenant := range []model.TenantID{l.tenant, model.SystemTenantID} {
		if err := e.st.Custody(context.Background(), tenant, func(sc store.CustodyScope) error {
			head, _, err := sc.Audit().Head(context.Background())
			if err != nil {
				return err
			}
			if head.Seq == 0 {
				return nil
			}
			_, _, err = audit.RecordKeyRotation(context.Background(), sc.Audit(), signer, audit.KeyRotationEvidence{
				Tenant: tenant.String(), PriorFingerprint: audit.KeyFingerprint(pubOf(l.old)), PriorLastSeq: head.Seq,
				NewFingerprint: audit.KeyFingerprint(pubOf(l.key)), OffBoxKeyID: signer.CheckpointKey().KeyID(),
			})
			return err
		}); err != nil {
			t.Fatalf("record the boundary: %v", err)
		}
	}
}

// backup builds the manifest of the ledger as signer's server does.
func (l *rotatedLedger) backup(t *testing.T, signer *audit.Signer) (m *dr.Manifest) {
	t.Helper()
	as(t, l.path, signer, func(e *estate) {
		var err error
		if m, err = dr.BuildManifest(context.Background(), e.st, e.pub(), e.cpVerifier(t), dr.BuildOptions{
			EngineKind: "sqlite", TipMatch: dr.TipExact, Now: time.Now(), PriorKeys: signer.PriorKeys(),
		}); err != nil {
			t.Fatal(err)
		}
	})
	return m
}

// restore verifies a copy of the ledger against m as a server with signer does.
func (l *rotatedLedger) restore(t *testing.T, m *dr.Manifest, signer *audit.Signer) (rep *dr.RestoreReport) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "olivares.db")
	if err := dr.SnapshotSQLite(context.Background(), l.path, path); err != nil {
		t.Fatal(err)
	}
	as(t, path, signer, func(e *estate) {
		var err error
		if rep, err = dr.RestoreVerify(context.Background(), e.st, m, e.pub(), e.cpVerifier(t), signer.PriorKeys()...); err != nil {
			t.Fatal(err)
		}
	})
	return rep
}

func wantVerified(t *testing.T, m *dr.Manifest) {
	t.Helper()
	for _, tip := range m.Tenants {
		if !tip.VerifiedAtBackup {
			t.Errorf("the backup did not verify %s: %s", tip.Tenant, tip.VerifyReason)
		}
	}
}

// A backup of a server whose audit key was rotated verifies, names the retired key, and
// restores: on a server that has the history of the key, and on one given the key alone,
// where the boundary that the key service signed proves the retired key.
func TestABackupAfterARotationOfTheAuditKeyRestores(t *testing.T) {
	l := newRotatedLedger(t)
	as(t, l.path, l.inUse(t), func(e *estate) {
		l.boundary(t, e, e.signer)
		e.appendN(t, l.tenant, 2)
		e.checkpointAll(t)
	})
	m := l.backup(t, l.inUse(t))
	wantVerified(t, m)
	if len(m.PriorAuditKeys) != 1 || m.PriorAuditKeys[0].PubSHA256 != dr.PubFingerprint(pubOf(l.old)) {
		t.Fatalf("the manifest names the retired keys as %+v", m.PriorAuditKeys)
	}
	for name, signer := range map[string]*audit.Signer{
		"with the history":    l.inUse(t),
		"with the key in use": newSigner(t, l.key, audit.WithCheckpointKey(l.kms)),
	} {
		if rep := l.restore(t, m, signer); !rep.OK {
			t.Errorf("a restore %s: %v", name, rep.Problems)
		}
	}
	// The key service alone would prove the retired key, so that is what the report asks for.
	rep := l.restore(t, m, newSigner(t, l.key))
	if rep.OK || !rep.KeyServiceMissing || !anyContains(rep.Problems, "OLIVARES_LEDGER_SIGNER") {
		t.Errorf("a restore with neither the history nor the key service = %+v, want it refused for want of the key service", rep.Problems)
	}
}

// Without a boundary in the ledger the history of the key is what verifies it. The manifest
// alone does not: whoever has the passphrase of a bundle could write a key into it. Nor does a
// boundary signed on the server: a stolen key signs one.
func TestARetiredKeyThatOnlyTheBundleNamesIsNotTrusted(t *testing.T) {
	for name, planted := range map[string]bool{"no boundary": false, "a boundary signed on the server": true} {
		t.Run(name, func(t *testing.T) {
			l := newRotatedLedger(t)
			as(t, l.path, l.inUse(t), func(e *estate) {
				if planted {
					l.boundary(t, e, newSigner(t, l.key, audit.WithCheckpointKey(onBoxService{l.kms, l.key})))
				}
				e.appendN(t, l.tenant, 2)
				e.checkpointAll(t)
			})
			m := l.backup(t, l.inUse(t))
			wantVerified(t, m)
			if rep := l.restore(t, m, l.inUse(t)); !rep.OK {
				t.Errorf("a restore with the history: %v", rep.Problems)
			}
			rep := l.restore(t, m, newSigner(t, l.key, audit.WithCheckpointKey(l.kms)))
			if rep.OK || !anyContains(rep.Problems, dr.PubFingerprint(pubOf(l.old))) {
				t.Errorf("a restore without it = OK %v %v, want it refused naming the retired key", rep.OK, rep.Problems)
			}
		})
	}
}

// A retired key verifies nothing it signed after its boundary, neither when the backup is
// taken nor when it is restored.
func TestARetiredAuditKeyDoesNotVerifyWhatFollowsItsBoundary(t *testing.T) {
	l := newRotatedLedger(t)
	as(t, l.path, l.inUse(t), func(e *estate) { l.boundary(t, e, e.signer) })
	as(t, l.path, newSigner(t, l.old), func(e *estate) { e.appendN(t, l.tenant, 1) })
	m := l.backup(t, l.inUse(t))
	for _, tip := range m.Tenants {
		if tip.Tenant == l.tenant.String() && (tip.VerifiedAtBackup || tip.VerifyReason != "events:event-sig-invalid") {
			t.Errorf("the backup certified an event the retired key signed: %+v", tip)
		}
	}
	for name, signer := range map[string]*audit.Signer{
		"with the history":    l.inUse(t),
		"with the key in use": newSigner(t, l.key, audit.WithCheckpointKey(l.kms)),
	} {
		if rep := l.restore(t, m, signer); rep.OK {
			t.Errorf("a restore %s accepted an event the retired key signed", name)
		}
	}
}

// The signature of a boundary is outside the hash chain, so a database writer can spoil it
// unseen by the chain. That must not give the retired key the rest of the ledger back.
func TestADamagedBoundaryGivesTheRetiredKeyNothing(t *testing.T) {
	l := newRotatedLedger(t)
	as(t, l.path, l.inUse(t), func(e *estate) { l.boundary(t, e, e.signer) })
	as(t, l.path, newSigner(t, l.old), func(e *estate) { e.appendN(t, l.tenant, 1) })
	rawExec(t, l.path, "DROP TRIGGER audit_events_no_update",
		"UPDATE audit_events SET sig = randomblob(64) WHERE action = '"+store.ActionAuditKeyRotation+"'")
	m := l.backup(t, l.inUse(t))
	for _, tip := range m.Tenants {
		if tip.Tenant == l.tenant.String() && (tip.VerifiedAtBackup || tip.VerifyReason != "events:"+audit.ReasonKeyRotationSig) {
			t.Errorf("the backup certified a ledger with a damaged boundary: %+v", tip)
		}
	}
	if rep := l.restore(t, m, l.inUse(t)); rep.OK || rep.KeyServiceMissing {
		t.Errorf("a restore of it = OK %v %v, want it refused", rep.OK, rep.Problems)
	}
}

// An audit key that was rotated before the server had a key service has no boundary, or has one
// recorded late, after the boundary of the next rotation. That one ends it either way: it verifies
// what it signed, and nothing after.
func TestAnAuditKeyRetiredBeforeTheKeyServiceVerifiesWhatItSigned(t *testing.T) {
	for name, late := range map[string]bool{"no boundary of its own": false, "a boundary recorded late": true} {
		t.Run(name, func(t *testing.T) {
			l := newRotatedLedger(t)
			first, second := l.old, l.key
			as(t, l.path, newSigner(t, second, audit.WithPriorKeys(pubOf(first))), func(e *estate) {
				e.appendN(t, l.tenant, 2)
				e.checkpointAll(t)
			})
			_, third := genKey(t)
			l.old, l.key = second, third
			inUse := newSigner(t, third, audit.WithPriorKeys(pubOf(first), pubOf(second)), audit.WithCheckpointKey(l.kms))
			as(t, l.path, inUse, func(e *estate) {
				l.boundary(t, e, e.signer)
				e.appendN(t, l.tenant, 2)
				if late {
					l.old = first
					l.boundary(t, e, e.signer)
				}
				e.checkpointAll(t)
			})
			m := l.backup(t, inUse)
			wantVerified(t, m)
			if rep := l.restore(t, m, inUse); !rep.OK {
				t.Errorf("a restore with the history: %v", rep.Problems)
			}
			// To a server without the history a boundary proves the key it retired, and no other.
			rep := l.restore(t, m, newSigner(t, third, audit.WithCheckpointKey(l.kms)))
			if late && !rep.OK {
				t.Errorf("a restore without the history: %v", rep.Problems)
			}
			if !late && (rep.OK || !anyContains(rep.Problems, dr.PubFingerprint(pubOf(first)))) {
				t.Errorf("a restore without the history = OK %v %v, want it refused naming the retired keys", rep.OK, rep.Problems)
			}

			as(t, l.path, newSigner(t, first), func(e *estate) { e.appendN(t, l.tenant, 1) })
			if rep := l.restore(t, l.backup(t, inUse), inUse); rep.OK {
				t.Error("a restore accepted an event that the first key signed after both rotations")
			}
		})
	}
}

// A backup from before the rotation restores on the server after it: its history has the key
// that signed the backup. A server that does not know that key refuses it.
func TestABackupFromBeforeARotationOfTheAuditKeyRestores(t *testing.T) {
	l := newRotatedLedger(t)
	m := l.backup(t, newSigner(t, l.old))
	wantVerified(t, m)
	if rep := l.restore(t, m, l.inUse(t)); !rep.OK || !strings.Contains(rep.Key.Note, "retired") {
		t.Errorf("a restore after the rotation = %+v (key %+v), want it verified with the retired key", rep.Problems, rep.Key)
	}
	_, stranger := genKey(t)
	if rep := l.restore(t, m, newSigner(t, stranger)); rep.OK || rep.Key.Match {
		t.Error("a server that does not know the key accepted the backup")
	}
}
