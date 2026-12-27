// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const drKeysPassphrase = "correct horse battery staple"

// drKeyService signs checkpoints with a key it holds, and can be away: it then neither signs
// nor gives the public half.
type drKeyService struct {
	priv *ecdsa.PrivateKey
	away atomic.Bool
}

func newDRKeyService(t *testing.T) *drKeyService {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &drKeyService{priv: priv}
}

var errDRKeyServiceAway = errors.New("the key service did not answer")

func (k *drKeyService) SignCheckpoint(_ context.Context, preimage []byte) ([]byte, error) {
	if k.away.Load() {
		return nil, errDRKeyServiceAway
	}
	digest := sha256.Sum256(preimage)
	return ecdsa.SignASN1(rand.Reader, k.priv, digest[:])
}

func (k *drKeyService) PublicKey(context.Context) ([]byte, error) {
	if k.away.Load() {
		return nil, errDRKeyServiceAway
	}
	return x509.MarshalPKIXPublicKey(&k.priv.PublicKey)
}

func (k *drKeyService) Algorithm() audit.SigAlg { return audit.AlgECDSAP256SHA256 }
func (k *drKeyService) KeyID() string           { return "ledger-key" }

func newDRAuditKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv
}

// newDRKeysServer is a server on SQLite with the ledger of one organization, signed with key
// and opts. Its data directory holds key, unless the operator holds it.
func newDRKeysServer(t *testing.T, key ed25519.PrivateKey, operatorHolds bool, opts ...audit.Option) *Server {
	t.Helper()
	ctx, dir := context.Background(), t.TempDir()
	signer, err := audit.NewSigner(key, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if !operatorHolds {
		if err := os.WriteFile(filepath.Join(dir, dr.LedgerKeyFile), []byte(base64.StdEncoding.EncodeToString(key)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db"), SignEvent: signer.SignEvent}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{Actor: "u", ActorKind: "user", Action: "agent.create", TargetKind: "core.agent"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	quiesce := st.(interface{ QuiesceForSQLiteRestore(context.Context) error }).QuiesceForSQLiteRestore
	return &Server{
		st: st, signer: signer, log: slog.New(slog.NewTextHandler(io.Discard, nil)), version: "1.10.1",
		drSvc: newDRService(DRConfig{DataDir: dir, EngineKind: "sqlite", BackupDir: filepath.Join(dir, "backups"), QuiesceStore: quiesce}),
	}
}

// drKeysBackup takes a console backup, which must complete, and returns its job and manifest.
func drKeysBackup(t *testing.T, s *Server) (drJob, *dr.Manifest) {
	t.Helper()
	id := s.drSvc.jobs.create(drJobBackup, "before the upgrade").ID
	s.runBackup(context.Background(), id, drKeysPassphrase, "before the upgrade", "test")
	job, _ := s.drSvc.jobs.get(id)
	if job.Status != drJobCompleted {
		t.Fatalf("the backup did not complete: %s", job.Error)
	}
	m := s.inspectBundle(job.BundlePath, true)
	if m == nil {
		t.Fatalf("no manifest in %s", job.BundlePath)
	}
	return job, m
}

func drKeysRestoreTest(s *Server, bundle string) error {
	_, err := s.verifyScheduledBundle(context.Background(), bundle, drKeysPassphrase)
	return err
}

func drKeysRestore(s *Server, bundle string) drJob {
	id := s.drSvc.jobs.create(drJobRestore, "test").ID
	s.runRestore(context.Background(), id, bundle, drKeysPassphrase, "test")
	job, _ := s.drSvc.jobs.get(id)
	return job
}

// drKeysRefused asserts that the restore was refused for want before it touched the server.
func drKeysRefused(t *testing.T, s *Server, job drJob, want ...string) {
	t.Helper()
	if job.Status != drJobFailed {
		t.Fatalf("the restore ended as %s, want it refused", job.Status)
	}
	for _, w := range want {
		if !strings.Contains(job.Error, w) {
			t.Errorf("the refusal does not say %q: %s", w, job.Error)
		}
	}
	if s.drSvc.restartRequired.Load() {
		t.Error("the refused restore stopped the server")
	}
}

// A server whose checkpoints a key service signs (OLIVARES_LEDGER_SIGNER) restores the
// backups its own console and schedule take, and so does another server given the same key.
func TestABackupWithKeyServiceCheckpointsRestoresInTheConsole(t *testing.T) {
	kms := newDRKeyService(t)
	source := newDRKeysServer(t, newDRAuditKey(t), false, audit.WithCheckpointKey(kms))
	job, m := drKeysBackup(t, source)
	for _, tip := range m.Tenants {
		if !tip.VerifiedAtBackup || tip.Checkpoints == 0 {
			t.Errorf("the backup records the ledger of %s as %+v, want it verified with its checkpoints", tip.Tenant, tip)
		}
	}
	if job.Notes != "before the upgrade" {
		t.Errorf("the notes of a verified backup = %q, want the operator's", job.Notes)
	}
	if err := drKeysRestoreTest(source, job.BundlePath); err != nil {
		t.Errorf("the scheduled restore test: %v", err)
	}
	if got := drKeysRestore(source, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore on the same server: %s", got.Error)
	}
	other := newDRKeysServer(t, newDRAuditKey(t), false, audit.WithCheckpointKey(kms))
	if got := drKeysRestore(other, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore on another server with the same key service: %s", got.Error)
	}
}

// A server with no key service, or with another key, cannot verify those checkpoints: it
// refuses, and the one that has none says which setting it lacks.
func TestAConsoleRestoreRefusesCheckpointsOfAKeyItDoesNotHave(t *testing.T) {
	source := newDRKeysServer(t, newDRAuditKey(t), false, audit.WithCheckpointKey(newDRKeyService(t)))
	job, _ := drKeysBackup(t, source)
	without := newDRKeysServer(t, newDRAuditKey(t), false)
	drKeysRefused(t, without, drKeysRestore(without, job.BundlePath), "checkpoint-sig-invalid", "OLIVARES_LEDGER_SIGNER")
	stranger := newDRKeysServer(t, newDRAuditKey(t), false, audit.WithCheckpointKey(newDRKeyService(t)))
	drKeysRefused(t, stranger, drKeysRestore(stranger, job.BundlePath), "checkpoint-sig-invalid")
}

// A key service that does not answer is not a verdict on the ledger: the restore and the
// scheduled restore test say so, and work once it answers.
func TestAKeyServiceThatIsAwayIsNotACorruptLedger(t *testing.T) {
	kms := newDRKeyService(t)
	s := newDRKeysServer(t, newDRAuditKey(t), false, audit.WithCheckpointKey(kms))
	job, _ := drKeysBackup(t, s)
	kms.away.Store(true)
	if err := drKeysRestoreTest(s, job.BundlePath); !errors.Is(err, audit.ErrCheckpointKeyUnavailable) || strings.Contains(err.Error(), "continuity") {
		t.Errorf("the scheduled restore test = %v, want the key service named as the cause", err)
	}
	refused := drKeysRestore(s, job.BundlePath)
	drKeysRefused(t, s, refused, audit.ErrCheckpointKeyUnavailable.Error(), errDRKeyServiceAway.Error())
	if strings.Contains(refused.Error, "NOT ledger-continuity-safe") {
		t.Errorf("the refusal accuses the ledger: %s", refused.Error)
	}
	kms.away.Store(false)
	if got := drKeysRestore(s, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore once the key service answers: %s", got.Error)
	}
}

// A backup is taken while the key service is away. It says which ledgers nobody verified,
// and a restore verifies them when the service is back.
func TestABackupIsTakenWhileTheKeyServiceIsAway(t *testing.T) {
	kms := newDRKeyService(t)
	s := newDRKeysServer(t, newDRAuditKey(t), false, audit.WithCheckpointKey(kms))
	if err := s.signer.CheckpointAll(context.Background(), s.st); err != nil {
		t.Fatal(err)
	}
	kms.away.Store(true)
	job, m := drKeysBackup(t, s)
	reason := "checkpoints:" + audit.ReasonCheckpointKeyUnavailable
	for _, tip := range m.Tenants {
		if tip.VerifiedAtBackup || tip.VerifyReason != reason {
			t.Errorf("the backup records the ledger of %s as %+v, want it unverified for %q", tip.Tenant, tip, reason)
		}
		if !strings.Contains(job.Notes, tip.Tenant+" ("+reason+")") {
			t.Errorf("the notes do not name %s: %s", tip.Tenant, job.Notes)
		}
	}
	if !strings.HasPrefix(job.Notes, "before the upgrade. Warning: ") {
		t.Errorf("the notes lost the operator's: %s", job.Notes)
	}
	kms.away.Store(false)
	if got := drKeysRestore(s, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore once the key service answers: %s", got.Error)
	}
}

// A backup whose checkpoints are all signed on the server needs no key service to restore.
func TestCheckpointsSignedOnTheServerRestoreWithTheKeyServiceAway(t *testing.T) {
	key, kms := newDRAuditKey(t), newDRKeyService(t)
	job, _ := drKeysBackup(t, newDRKeysServer(t, key, false))
	kms.away.Store(true)
	s := newDRKeysServer(t, key, false, audit.WithCheckpointKey(kms))
	if err := drKeysRestoreTest(s, job.BundlePath); err != nil {
		t.Errorf("the restore test: %v", err)
	}
	if got := drKeysRestore(s, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore: %s", got.Error)
	}
}

// The bundle of a server whose audit key the operator holds does not carry it. The server
// that has that key tests and restores the bundle; another one refuses it.
func TestABackupUnderTheOperatorsAuditKeyRestoresInTheConsole(t *testing.T) {
	s := newDRKeysServer(t, newDRAuditKey(t), true)
	job, m := drKeysBackup(t, s)
	if ref, carried, ok := m.AuditSigningKey(); !ok || carried || ref.PubSHA256 != dr.PubFingerprint(s.signer.PublicKey()) {
		t.Fatalf("the manifest names the audit key as %+v carried=%v, want the operator's", ref, carried)
	}
	if err := drKeysRestoreTest(s, job.BundlePath); err != nil {
		t.Errorf("the scheduled restore test: %v", err)
	}
	other := newDRKeysServer(t, newDRAuditKey(t), true)
	drKeysRefused(t, other, drKeysRestore(other, job.BundlePath), "an audit key the operator holds", dr.PubFingerprint(s.signer.PublicKey()))
	if got := drKeysRestore(s, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore: %s", got.Error)
	}
}

// drKeysRotated is s with its ledger and its data directory after a restart with another audit
// key, which the operator holds, and opts.
func drKeysRotated(t *testing.T, s *Server, key ed25519.PrivateKey, opts ...audit.Option) *Server {
	t.Helper()
	if err := s.st.Close(); err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(key, opts...)
	if err != nil {
		t.Fatal(err)
	}
	dir := s.drSvc.cfg.DataDir
	st, err := sqlstore.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db"), SignEvent: signer.SignEvent}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Server{
		st: st, signer: signer, log: s.log, version: s.version,
		drSvc: newDRService(DRConfig{DataDir: dir, EngineKind: "sqlite", BackupDir: filepath.Join(dir, "backups"),
			QuiesceStore: st.(interface{ QuiesceForSQLiteRestore(context.Context) error }).QuiesceForSQLiteRestore}),
	}
}

// A server whose audit key was rotated restores in the console what it backed up before the
// rotation and after it.
func TestABackupOfARotatedAuditKeyRestoresInTheConsole(t *testing.T) {
	old, key := newDRAuditKey(t), newDRAuditKey(t)
	source := newDRKeysServer(t, old, true)
	before, _ := drKeysBackup(t, source)
	rotated := func() *Server {
		return newDRKeysServer(t, key, true, audit.WithPriorKeys(old.Public().(ed25519.PublicKey)))
	}
	s := rotated()
	if err := drKeysRestoreTest(s, before.BundlePath); err != nil {
		t.Errorf("the restore test of a backup from before the rotation: %v", err)
	}
	if got := drKeysRestore(s, before.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore of a backup from before the rotation: %s", got.Error)
	}

	// The ledger the old key began goes on under the new one.
	after := drKeysRotated(t, source, key, audit.WithPriorKeys(old.Public().(ed25519.PublicKey)))
	job, m := drKeysBackup(t, after)
	for _, tip := range m.Tenants {
		if !tip.VerifiedAtBackup {
			t.Errorf("the backup did not verify %s: %s", tip.Tenant, tip.VerifyReason)
		}
	}
	if err := drKeysRestoreTest(after, job.BundlePath); err != nil {
		t.Errorf("the restore test after the rotation: %v", err)
	}
	if got := drKeysRestore(after, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore after the rotation: %s", got.Error)
	}
}

// The boundary of a rotation is signed by the key service, so nobody can say which key may have
// signed what while the service is away, even where it signed no checkpoint yet.
func TestAKeyServiceThatIsAwayLeavesARotationUnjudged(t *testing.T) {
	ctx, old, key, kms := context.Background(), newDRAuditKey(t), newDRAuditKey(t), newDRKeyService(t)
	source := newDRKeysServer(t, old, true)
	_, m := drKeysBackup(t, source)
	retired := old.Public().(ed25519.PublicKey)
	s := drKeysRotated(t, source, key, audit.WithPriorKeys(retired), audit.WithCheckpointKey(kms))
	for _, tip := range m.Tenants {
		tenant, err := model.ParseTenantID(tip.Tenant)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.st.Custody(ctx, tenant, func(sc store.CustodyScope) error {
			head, _, err := sc.Audit().Head(ctx)
			if err != nil {
				return err
			}
			_, _, err = audit.RecordKeyRotation(ctx, sc.Audit(), s.signer, audit.KeyRotationEvidence{
				Tenant: tip.Tenant, PriorFingerprint: audit.KeyFingerprint(retired), PriorLastSeq: head.Seq,
				NewFingerprint: audit.KeyFingerprint(s.signer.PublicKey()),
			})
			return err
		}); err != nil {
			t.Fatalf("record the boundary of %s: %v", tip.Tenant, err)
		}
	}
	kms.away.Store(true)
	job, m := drKeysBackup(t, s)
	for _, tip := range m.Tenants {
		if tip.VerifiedAtBackup || tip.VerifyReason != "checkpoints:"+audit.ReasonCheckpointKeyUnavailable {
			t.Errorf("the backup records the ledger of %s as %+v, want it unverified for want of the key service", tip.Tenant, tip)
		}
	}
	if err := drKeysRestoreTest(s, job.BundlePath); !errors.Is(err, audit.ErrCheckpointKeyUnavailable) {
		t.Errorf("the scheduled restore test = %v, want the key service named as the cause", err)
	}
	kms.away.Store(false)
	if got := drKeysRestore(s, job.BundlePath); got.Status != drJobCompleted {
		t.Errorf("the restore once the key service answers: %s", got.Error)
	}
}

// A restore the audit key of this server does not allow is refused before anything changes.
func TestAConsoleRestoreAsksWhetherTheAuditKeyAllowsIt(t *testing.T) {
	s := newDRKeysServer(t, newDRAuditKey(t), false)
	job, m := drKeysBackup(t, s)
	want, _, _ := m.AuditSigningKey()
	s.drSvc.cfg.CheckAuditKey = func(m *dr.Manifest) error {
		if got, _, _ := m.AuditSigningKey(); got != want {
			t.Errorf("asked about %+v, want the key of the bundle %+v", got, want)
		}
		return errors.New("another audit key takes its place")
	}
	drKeysRefused(t, s, drKeysRestore(s, job.BundlePath), "another audit key takes its place")
}
