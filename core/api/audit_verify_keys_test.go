// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// cloudKey signs checkpoints from a key service, which can be away.
type cloudKey struct {
	priv *ecdsa.PrivateKey
	away atomic.Bool
}

func (k *cloudKey) SignCheckpoint(_ context.Context, preimage []byte) ([]byte, error) {
	digest := sha256.Sum256(preimage)
	return ecdsa.SignASN1(rand.Reader, k.priv, digest[:])
}

func (k *cloudKey) PublicKey(context.Context) ([]byte, error) {
	if k.away.Load() {
		return nil, errors.New("dial kms.internal.example: connection refused")
	}
	return x509.MarshalPKIXPublicKey(&k.priv.PublicKey)
}

func (k *cloudKey) Algorithm() audit.SigAlg { return audit.AlgECDSAP256SHA256 }
func (k *cloudKey) KeyID() string           { return "arn:aws:kms:eu-west-1:000000000000:key/ledger" }

// cloudKeyLedger is an engine whose checkpoints a key service signs, with the ledger of one
// organization and its first checkpoint.
type cloudKeyLedger struct {
	*harness
	key    *cloudKey
	admin  string
	tenant model.TenantID
	path   string // the store's file
	rpc    apiv1.ControlPlaneClient
}

func newCloudKeyLedger(t *testing.T) *cloudKeyLedger {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, onBox, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &cloudKeyLedger{key: &cloudKey{priv: priv}, path: filepath.Join(t.TempDir(), "store.db")}
	signer, err := audit.NewSigner(onBox, audit.WithCheckpointKey(l.key))
	if err != nil {
		t.Fatal(err)
	}
	open := func(t *testing.T) store.Store {
		t.Helper()
		tpl, err := harnessStoreTemplate()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(l.path, tpl, 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := sqlstore.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: l.path, Debug: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	l.harness = newHarnessOptsFromStoreSource(t, harnessStoreSource{open: open}, func(o *api.Options) { o.Signer = signer })
	l.admin = l.adminLogin()
	l.tenant = l.createOrg(l.admin, "acme")
	if _, ok, err := signer.Checkpoint(context.Background(), l.st, l.tenant); err != nil || !ok {
		t.Fatalf("checkpoint = (%v, %v)", ok, err)
	}
	l.rpc, _, _ = grpcEngine(t, l.harness)
	return l
}

func (l *cloudKeyLedger) rest() resp {
	return l.do("GET", "/v1/audit/verify", l.admin, nil, tenantHdr(l.tenant))
}

func (l *cloudKeyLedger) grpc() (*apiv1.VerifyAuditResponse, error) {
	ctx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+l.admin)
	return l.rpc.VerifyAudit(ctx, &apiv1.VerifyAuditRequest{Tenant: l.tenant.String()})
}

func (l *cloudKeyLedger) posture() map[string]any {
	return posture(l.t, l.harness, l.admin, tenantHdr(l.tenant))
}

// verdict wants the same answer over REST, over gRPC and in the security posture.
func (l *cloudKeyLedger) verdict(ok bool, checkpoints audit.CheckpointStatus) {
	l.t.Helper()
	rest := l.rest()
	if cps := checkpointsOf(l.t, rest); rest.body["ok"] != ok || cps["status"] != string(checkpoints) {
		l.t.Errorf("REST = %s, want ok %v and the checkpoints %s", rest.raw, ok, checkpoints)
	}
	if rpc, err := l.grpc(); err != nil || rpc.GetOk() != ok || rpc.GetCheckpointStatus() != string(checkpoints) {
		l.t.Errorf("gRPC = (%v, %v), want ok %v and the checkpoints %s", rpc, err, ok, checkpoints)
	}
	if ledger, _ := l.posture()["audit"].(map[string]any); ledger["ok"] != ok || ledger["checkpoint_status"] != string(checkpoints) {
		l.t.Errorf("the security posture says %v, want ok %v and the checkpoints %s", ledger, ok, checkpoints)
	}
}

// TestALedgerSignedFromAKeyServiceIsNotCorrupt: a ledger whose checkpoints a key service signs
// verifies on every surface, and a checkpoint signed by anybody else still fails. They read the
// checkpoints with the on-box key alone, so every one called the ledger corrupt from its first
// checkpoint, while `olivares audit verify` called it sound.
func TestALedgerSignedFromAKeyServiceIsNotCorrupt(t *testing.T) {
	l := newCloudKeyLedger(t)
	l.verdict(true, audit.CheckpointStatusOK)
	if got := checkpointsOf(t, l.rest())["count"]; got != float64(1) {
		t.Errorf("checkpoints verified = %v, want 1", got)
	}
	forgeCheckpoint(t, l.harness, l.tenant)
	l.verdict(false, audit.CheckpointStatusFailed)
}

// TestAKeyServiceThatIsAwayIsNoVerdict: while the public half of the key cannot be read,
// nobody knows whether the checkpoints verify. REST and gRPC say that and what to check,
// without the cause's text; the posture leaves the ledger out and shows the rest. The verdict
// is back with the service.
func TestAKeyServiceThatIsAwayIsNoVerdict(t *testing.T) {
	l := newCloudKeyLedger(t)
	l.key.away.Store(true)

	rest := l.rest()
	if rest.code != http.StatusServiceUnavailable || !strings.Contains(rest.raw, `"checkpoint_key_unavailable"`) {
		t.Errorf("REST = %d %s, want 503 checkpoint_key_unavailable", rest.code, rest.raw)
	}
	_, err := l.grpc()
	if status.Code(err) != codes.Unavailable {
		t.Errorf("gRPC = %v, want Unavailable", err)
	}
	for surface, said := range map[string]string{"REST": rest.raw, "gRPC": status.Convert(err).Message()} {
		if !strings.Contains(said, "OLIVARES_LEDGER_SIGNER") || strings.Contains(said, "kms.internal.example") {
			t.Errorf("%s says %q, want what to check and not the address that refused", surface, said)
		}
	}
	body := l.posture()
	if ledger, present := body["audit"]; !present || ledger != nil {
		t.Errorf("the posture's ledger = %v (present %v), want null", ledger, present)
	}
	if signIn, _ := body["sign_in"].(map[string]any); signIn == nil {
		t.Errorf("the posture lost its other sections: %v", body)
	}

	l.key.away.Store(false)
	l.verdict(true, audit.CheckpointStatusOK)
}

// TestABrokenChainIsSaidWhileTheKeyServiceIsAway: an outage of the key service hides no
// tampering, and no checkpoint is called bad that nobody verified.
func TestABrokenChainIsSaidWhileTheKeyServiceIsAway(t *testing.T) {
	l := newCloudKeyLedger(t)
	raw, err := sql.Open("sqlite", l.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	for _, statement := range []string{
		"DROP TRIGGER audit_events_no_update",
		"UPDATE audit_events SET action = 'tampered' WHERE seq = 1 AND tenant_id = '" + l.tenant.String() + "'",
	} {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	l.key.away.Store(true)

	l.verdict(false, audit.CheckpointStatusFailed)
	rest := l.rest()
	if chain, _ := rest.body["chain"].(map[string]any); chain["ok"] != false || chain["break_at"] != float64(1) {
		t.Errorf("chain = %v, want it broken at entry 1", chain)
	}
	if cps := checkpointsOf(t, rest); cps["reason"] != "checkpoint-key-unavailable" || cps["first_bad_seq"] != float64(0) {
		t.Errorf("checkpoints = %v, want none verified and none called bad", cps)
	}
}
