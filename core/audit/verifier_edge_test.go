// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package audit

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type edgeAuditLog struct {
	events []model.AuditEvent
}

func (l edgeAuditLog) Append(context.Context, model.AuditDraft) (model.AuditEvent, error) {
	return model.AuditEvent{}, nil
}

func (l edgeAuditLog) Verify(context.Context, int64) (store.VerifyReport, error) {
	return store.VerifyReport{}, nil
}

func (l edgeAuditLog) Head(context.Context) (store.HeadRef, bool, error) {
	return store.HeadRef{}, false, nil
}

func (l edgeAuditLog) Walk(_ context.Context, fromSeq int64, fn func(model.AuditEvent) error) error {
	for _, ev := range l.events {
		if ev.Seq < fromSeq {
			continue
		}
		if err := fn(ev); err != nil {
			return err
		}
	}
	return nil
}

func edgeGenEd25519(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	return pub, priv
}

func TestValidateFencedKeysTable(t *testing.T) {
	pub, _ := edgeGenEd25519(t)

	cases := []struct {
		name    string
		keys    []FencedKey
		wantErr string
	}{
		{
			name: "empty slice is allowed for optional archive verification",
			keys: nil,
		},
		{
			name: "single unbounded current key",
			keys: []FencedKey{{Key: pub}},
		},
		{
			name: "bounded key with explicit inclusive range",
			keys: []FencedKey{{Key: pub, FirstSeq: 3, LastSeq: 3}},
		},
		{
			name: "unbounded current key with explicit lower bound",
			keys: []FencedKey{{Key: pub, FirstSeq: 10, LastSeq: 0}},
		},
		{
			name:    "undersized public key rejected",
			keys:    []FencedKey{{Key: pub[:16]}},
			wantErr: "bad public key size",
		},
		{
			name:    "negative last_seq rejected",
			keys:    []FencedKey{{Key: pub, LastSeq: -1}},
			wantErr: "negative fence boundary",
		},
		{
			name:    "negative first_seq rejected",
			keys:    []FencedKey{{Key: pub, FirstSeq: -5, LastSeq: 10}},
			wantErr: "negative fence boundary",
		},
		{
			name:    "lower bound exceeding upper bound rejected",
			keys:    []FencedKey{{Key: pub, FirstSeq: 8, LastSeq: 7}},
			wantErr: "exceeds upper bound",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateFencedKeys(tc.keys)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validateFencedKeys() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validateFencedKeys() = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestEpochFenceMultiGenerationAndExplicitBounds(t *testing.T) {
	pub1, priv1 := edgeGenEd25519(t)
	pub2, priv2 := edgeGenEd25519(t)
	pub3, priv3 := edgeGenEd25519(t)

	// Partition: gen1 covers [1, 2], gen2 covers [3, 5], gen3 (current) covers [6, +inf).
	// Intentionally supply keys out of order to ensure partition math does not rely on slice order.
	keys := []FencedKey{
		{Key: pub2, LastSeq: 5},
		{Key: pub3},
		{Key: pub1, LastSeq: 2},
	}
	fence := newEpochFence(keys)
	msg := eventPreimage("tenant-a", 1, []byte{0xaa})

	sig1 := ed25519.Sign(priv1, msg)
	sig2 := ed25519.Sign(priv2, msg)
	sig3 := ed25519.Sign(priv3, msg)

	cases := []struct {
		name string
		seq  int64
		sig  []byte
		want bool
	}{
		{name: "gen1 accepts seq 1", seq: 1, sig: sig1, want: true},
		{name: "gen1 accepts seq 2 boundary", seq: 2, sig: sig1, want: true},
		{name: "gen1 rejected at seq 3", seq: 3, sig: sig1, want: false},
		{name: "gen1 rejected in current epoch seq 6", seq: 6, sig: sig1, want: false},
		{name: "gen2 rejected in gen1 epoch seq 2", seq: 2, sig: sig2, want: false},
		{name: "gen2 accepts seq 3", seq: 3, sig: sig2, want: true},
		{name: "gen2 accepts seq 5 boundary", seq: 5, sig: sig2, want: true},
		{name: "gen2 rejected in current epoch seq 6", seq: 6, sig: sig2, want: false},
		{name: "gen3 rejected in gen1 epoch seq 1", seq: 1, sig: sig3, want: false},
		{name: "gen3 rejected in gen2 epoch seq 5", seq: 5, sig: sig3, want: false},
		{name: "gen3 accepts seq 6", seq: 6, sig: sig3, want: true},
		{name: "gen3 accepts high seq", seq: 100000, sig: sig3, want: true},
		{name: "zero seq rejected by all epochs", seq: 0, sig: sig1, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fence.verify(tc.seq, msg, tc.sig); got != tc.want {
				t.Fatalf("fence.verify(seq=%d) = %v, want %v", tc.seq, got, tc.want)
			}
		})
	}

	t.Run("explicit FirstSeq pins exact inclusive window", func(t *testing.T) {
		pinned := newEpochFence([]FencedKey{
			{Key: pub1, FirstSeq: 4, LastSeq: 6},
			{Key: pub2, FirstSeq: 10, LastSeq: 0},
		})
		for _, tc := range []struct {
			seq  int64
			sig  []byte
			want bool
		}{
			{seq: 3, sig: sig1, want: false},
			{seq: 4, sig: sig1, want: true},
			{seq: 6, sig: sig1, want: true},
			{seq: 7, sig: sig1, want: false},
			{seq: 9, sig: sig2, want: false},
			{seq: 10, sig: sig2, want: true},
			{seq: 99, sig: sig2, want: true},
		} {
			if got := pinned.verify(tc.seq, msg, tc.sig); got != tc.want {
				t.Fatalf("explicit fence.verify(seq=%d) = %v, want %v", tc.seq, got, tc.want)
			}
		}
	})
}

func TestVerifyEventsFencedEdgeCases(t *testing.T) {
	ctx := context.Background()
	pub, priv := edgeGenEd25519(t)
	signer, err := NewSigner(priv)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	tenant := model.TenantID("11111111-1111-7111-8111-111111111111")
	makeSigned := func(seq int64, action string, hash []byte) model.AuditEvent {
		return model.AuditEvent{
			TenantID: tenant,
			Seq:      seq,
			Action:   action,
			Hash:     hash,
			Sig:      signer.SignEvent(tenant.String(), seq, hash),
		}
	}

	t.Run("rejects empty key set and invalid key", func(t *testing.T) {
		if _, err := VerifyEventsFenced(ctx, edgeAuditLog{}, 1, nil); err == nil {
			t.Fatal("expected error for empty FencedKey slice")
		}
		if _, err := VerifyEventsFenced(ctx, edgeAuditLog{}, 1, []FencedKey{{Key: pub[:4]}}); err == nil {
			t.Fatal("expected error for malformed FencedKey")
		}
		if _, err := VerifyEventsWithFrom(ctx, edgeAuditLog{}, 1, nil); err == nil {
			t.Fatal("expected error for empty VerifyEventsWithFrom pubs")
		}
	})

	cases := []struct {
		name         string
		fromSeq      int64
		events       []model.AuditEvent
		wantOK       bool
		wantEvents   int
		wantSigned   int
		wantFirstBad int64
		wantReason   string
	}{
		{
			name:    "non-positive fromSeq normalizes to 1",
			fromSeq: -5,
			events: []model.AuditEvent{
				makeSigned(1, "agent.create", []byte{0x01}),
				makeSigned(2, "agent.update", []byte{0x02}),
			},
			wantOK:     true,
			wantEvents: 2,
			wantSigned: 2,
		},
		{
			name:    "fromSeq skips earlier unsigned events",
			fromSeq: 3,
			events: []model.AuditEvent{
				{TenantID: tenant, Seq: 1, Action: "agent.create", Hash: []byte{0x01}},
				{TenantID: tenant, Seq: 2, Action: "agent.create", Hash: []byte{0x02}},
				makeSigned(3, "agent.create", []byte{0x03}),
			},
			wantOK:     true,
			wantEvents: 1,
			wantSigned: 1,
		},
		{
			name:    "skips checkpoint, recover, and key-rotation markers",
			fromSeq: 1,
			events: []model.AuditEvent{
				makeSigned(1, "agent.create", []byte{0x01}),
				{TenantID: tenant, Seq: 2, Action: ActionCheckpoint, Hash: []byte{0x02}},
				{TenantID: tenant, Seq: 3, Action: store.ActionAuditRecover, Hash: []byte{0x03}},
				{TenantID: tenant, Seq: 4, Action: store.ActionAuditKeyRotation, Hash: []byte{0x04}},
				makeSigned(5, "agent.delete", []byte{0x05}),
			},
			wantOK:     true,
			wantEvents: 2,
			wantSigned: 2,
		},
		{
			name:    "only reserved markers yields no-events failure",
			fromSeq: 1,
			events: []model.AuditEvent{
				{TenantID: tenant, Seq: 1, Action: ActionCheckpoint},
				{TenantID: tenant, Seq: 2, Action: store.ActionAuditRecover},
				{TenantID: tenant, Seq: 3, Action: store.ActionAuditKeyRotation},
			},
			wantOK:     false,
			wantEvents: 0,
			wantSigned: 0,
			wantReason: "no-events",
		},
		{
			name:    "records first bad seq and reason when multiple events fail",
			fromSeq: 1,
			events: []model.AuditEvent{
				makeSigned(1, "agent.create", []byte{0x01}),
				{TenantID: tenant, Seq: 2, Action: "agent.create", Hash: []byte{0x02}, Sig: nil},
				{TenantID: tenant, Seq: 3, Action: "agent.create", Hash: []byte{0x03}, Sig: []byte("bad")},
				makeSigned(4, "agent.create", []byte{0x04}),
			},
			wantOK:       false,
			wantEvents:   4,
			wantSigned:   2,
			wantFirstBad: 2,
			wantReason:   "event-sig-missing",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := VerifyEventsFenced(ctx, edgeAuditLog{events: tc.events}, tc.fromSeq, []FencedKey{{Key: pub}})
			if err != nil {
				t.Fatalf("VerifyEventsFenced: %v", err)
			}
			if rep.OK != tc.wantOK || rep.Events != tc.wantEvents || rep.Signed != tc.wantSigned ||
				rep.FirstBadSeq != tc.wantFirstBad || rep.Reason != tc.wantReason {
				t.Fatalf("report = %+v, want OK=%v Events=%d Signed=%d FirstBadSeq=%d Reason=%q",
					rep, tc.wantOK, tc.wantEvents, tc.wantSigned, tc.wantFirstBad, tc.wantReason)
			}
		})
	}
}

func TestPreimageDomainSeparationAndLengthFraming(t *testing.T) {
	hash := []byte{0x10, 0x20, 0x30, 0x40}
	evPre := eventPreimage("tenant-1", 7, hash)
	cpPre := checkpointPreimage("tenant-1", 7, hash)
	if bytes.Equal(evPre, cpPre) {
		t.Fatal("eventPreimage and checkpointPreimage collided for identical inputs")
	}

	// Length-prefix framing must prevent boundary ambiguity between adjacent fields.
	a := eventPreimage("ab", 1, []byte("c"))
	b := eventPreimage("a", 1, []byte("bc"))
	if bytes.Equal(a, b) {
		t.Fatal("eventPreimage failed length-prefix framing separation")
	}

	// Cross-domain signature confusion check.
	pub, priv := edgeGenEd25519(t)
	evSig := ed25519.Sign(priv, evPre)
	if ed25519.Verify(pub, cpPre, evSig) {
		t.Fatal("event signature verified under checkpoint domain")
	}

	// Recovery and key-rotation preimages must carry distinct domains and encode every field.
	digest := strings.Repeat("ab", 32)
	rec1 := recoverPreimage(RecoveryEvidence{
		Tenant: "t", BreakReason: "hash-mismatch", BreakAt: 5, ReanchorSeq: 2,
		OffBoxCheckpointSeq: 2, OffBoxKeyID: "k", QuarantinedFrom: 5, QuarantinedTo: 7,
		QuarantinedSHA256: digest, Approvers: []string{"a", "b"}, Reason: "r", RequestedBy: "u",
	})
	rec2 := recoverPreimage(RecoveryEvidence{
		Tenant: "t", BreakReason: "hash-mismatch", BreakAt: 5, ReanchorSeq: 2,
		OffBoxCheckpointSeq: 2, OffBoxKeyID: "k", QuarantinedFrom: 5, QuarantinedTo: 7,
		QuarantinedSHA256: digest, Approvers: []string{"a", "b"}, Reason: "r2", RequestedBy: "u",
	})
	if bytes.Equal(rec1, rec2) {
		t.Fatal("recoverPreimage ignored change in Reason field")
	}

	rot1 := keyRotationPreimage(KeyRotationEvidence{
		Tenant: "t", PriorFingerprint: digest, PriorLastSeq: 4,
		NewFingerprint: strings.Repeat("cd", 32), OffBoxKeyID: "k",
	})
	rot2 := keyRotationPreimage(KeyRotationEvidence{
		Tenant: "t", PriorFingerprint: digest, PriorLastSeq: 5,
		NewFingerprint: strings.Repeat("cd", 32), OffBoxKeyID: "k",
	})
	if bytes.Equal(rot1, rot2) {
		t.Fatal("keyRotationPreimage ignored change in PriorLastSeq")
	}
	if bytes.Equal(rec1, rot1) {
		t.Fatal("recoverPreimage and keyRotationPreimage collided")
	}
}

func TestCheckpointVerifierAllAlgorithmsAndRejections(t *testing.T) {
	edPub, edPriv := edgeGenEd25519(t)
	edDER, err := x509.MarshalPKIXPublicKey(edPub)
	if err != nil {
		t.Fatalf("marshal ed25519: %v", err)
	}
	p256Priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256: %v", err)
	}
	p256DER, err := x509.MarshalPKIXPublicKey(&p256Priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal P-256: %v", err)
	}
	p384Priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-384: %v", err)
	}
	p384DER, err := x509.MarshalPKIXPublicKey(&p384Priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal P-384: %v", err)
	}
	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA: %v", err)
	}
	rsaDER, err := x509.MarshalPKIXPublicKey(&rsaPriv.PublicKey)
	if err != nil {
		t.Fatalf("marshal RSA: %v", err)
	}

	preimage := checkpointPreimage("tenant-alg", 12, []byte{0xde, 0xad, 0xbe, 0xef})
	sha256Sum := sha256.Sum256(preimage)
	sha384Sum := sha512.Sum384(preimage)

	p256Sig, err := ecdsa.SignASN1(rand.Reader, p256Priv, sha256Sum[:])
	if err != nil {
		t.Fatalf("sign P-256: %v", err)
	}
	p384Sig, err := ecdsa.SignASN1(rand.Reader, p384Priv, sha384Sum[:])
	if err != nil {
		t.Fatalf("sign P-384: %v", err)
	}
	pkcs1Sig, err := rsa.SignPKCS1v15(rand.Reader, rsaPriv, crypto.SHA256, sha256Sum[:])
	if err != nil {
		t.Fatalf("sign RSA PKCS1v15: %v", err)
	}
	pssSig, err := rsa.SignPSS(rand.Reader, rsaPriv, crypto.SHA256, sha256Sum[:], nil)
	if err != nil {
		t.Fatalf("sign RSA PSS: %v", err)
	}

	validCases := []struct {
		name string
		alg  SigAlg
		der  []byte
		sig  []byte
	}{
		{name: "Ed25519 via PKIX", alg: AlgEd25519, der: edDER, sig: ed25519.Sign(edPriv, preimage)},
		{name: "ECDSA P-256 SHA-256", alg: AlgECDSAP256SHA256, der: p256DER, sig: p256Sig},
		{name: "ECDSA P-384 SHA-384", alg: AlgECDSAP384SHA384, der: p384DER, sig: p384Sig},
		{name: "RSA PKCS1v15 SHA-256", alg: AlgRSAPKCS1SHA256, der: rsaDER, sig: pkcs1Sig},
		{name: "RSA PSS SHA-256", alg: AlgRSAPSSSHA256, der: rsaDER, sig: pssSig},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			v := NewCheckpointVerifier()
			if !v.Empty() {
				t.Fatal("fresh verifier reported non-empty")
			}
			if err := v.AddPublicKey(tc.alg, tc.der); err != nil {
				t.Fatalf("AddPublicKey(%s): %v", tc.alg, err)
			}
			if v.Empty() {
				t.Fatal("verifier still empty after AddPublicKey")
			}
			if !v.verify(preimage, tc.sig) {
				t.Fatalf("verify failed for valid %s signature", tc.alg)
			}
			tampered := append([]byte(nil), preimage...)
			tampered[len(tampered)-1] ^= 0xff
			if v.verify(tampered, tc.sig) {
				t.Fatalf("verify accepted tampered preimage for %s", tc.alg)
			}
		})
	}

	t.Run("AddEd25519 and AddEd25519Raw key size guards", func(t *testing.T) {
		v := NewCheckpointVerifier().AddEd25519(edPub[:8])
		if !v.Empty() {
			t.Fatal("AddEd25519 should ignore undersized key")
		}
		if err := v.AddEd25519Raw(edPub[:8]); err == nil {
			t.Fatal("AddEd25519Raw should reject undersized key")
		}
		if err := v.AddEd25519Raw(edPub); err != nil {
			t.Fatalf("AddEd25519Raw(valid): %v", err)
		}
		if !v.verify(preimage, ed25519.Sign(edPriv, preimage)) {
			t.Fatal("AddEd25519Raw key did not verify valid signature")
		}
	})

	rejectCases := []struct {
		name string
		alg  SigAlg
		der  []byte
	}{
		{name: "malformed DER", alg: AlgECDSAP256SHA256, der: []byte("not-der")},
		{name: "unknown algorithm", alg: SigAlg("ed448"), der: edDER},
		{name: "Ed25519 alg with ECDSA key", alg: AlgEd25519, der: p256DER},
		{name: "P-256 alg with RSA key", alg: AlgECDSAP256SHA256, der: rsaDER},
		{name: "P-256 alg with P-384 key", alg: AlgECDSAP256SHA256, der: p384DER},
		{name: "P-384 alg with P-256 key", alg: AlgECDSAP384SHA384, der: p256DER},
		{name: "RSA PKCS1 alg with Ed25519 key", alg: AlgRSAPKCS1SHA256, der: edDER},
		{name: "RSA PSS alg with ECDSA key", alg: AlgRSAPSSSHA256, der: p256DER},
	}

	for _, tc := range rejectCases {
		t.Run("reject "+tc.name, func(t *testing.T) {
			if err := NewCheckpointVerifier().AddPublicKey(tc.alg, tc.der); err == nil {
				t.Fatalf("AddPublicKey(%s) succeeded, want error", tc.name)
			}
		})
	}

	if got := curveName(nil); got != "<nil>" {
		t.Fatalf("curveName(nil) = %q, want <nil>", got)
	}
}

func TestVerifyCheckpointsWithEdgeCases(t *testing.T) {
	ctx := context.Background()
	pub, priv := edgeGenEd25519(t)
	v := NewCheckpointVerifier().AddEd25519(pub)
	tenant := model.TenantID("22222222-2222-7222-8222-222222222222")
	t1 := model.NewTimestamp(time.Unix(1700000100, 0).UTC())
	t2 := model.NewTimestamp(time.Unix(1700000200, 0).UTC())

	if _, err := VerifyCheckpointsWith(ctx, edgeAuditLog{}, nil); err == nil {
		t.Fatal("expected error for nil verifier")
	}
	if _, err := VerifyCheckpointsWith(ctx, edgeAuditLog{}, NewCheckpointVerifier()); err == nil {
		t.Fatal("expected error for empty verifier")
	}

	h1 := []byte{0x01, 0x02}
	h2 := []byte{0x03, 0x04}
	h3 := []byte{0x05, 0x06}
	wrongHash := []byte{0x99, 0x99}

	signCP := func(attestedSeq int64, hash []byte) []byte {
		return ed25519.Sign(priv, checkpointPreimage(tenant.String(), attestedSeq, hash))
	}

	cases := []struct {
		name         string
		events       []model.AuditEvent
		wantOK       bool
		wantCount    int
		wantFirstBad int64
		wantReason   string
		wantLatest   int64
	}{
		{
			name: "no checkpoints reports pending reason",
			events: []model.AuditEvent{
				{TenantID: tenant, Seq: 1, Action: "agent.create", Hash: h1},
			},
			wantOK:     false,
			wantCount:  0,
			wantReason: ReasonNoCheckpoints,
		},
		{
			name: "missing signature fails checkpoint-sig-invalid",
			events: []model.AuditEvent{
				{TenantID: tenant, Seq: 1, Action: "agent.create", Hash: h1},
				{TenantID: tenant, Seq: 2, Action: ActionCheckpoint, PrevHash: h1, Hash: h2, Sig: nil},
			},
			wantOK:       false,
			wantCount:    1,
			wantFirstBad: 2,
			wantReason:   "checkpoint-sig-invalid",
		},
		{
			name: "valid signature over mismatched prev_hash fails checkpoint-link-mismatch",
			events: []model.AuditEvent{
				{TenantID: tenant, Seq: 1, Action: "agent.create", Hash: h1},
				{TenantID: tenant, Seq: 2, Action: ActionCheckpoint, PrevHash: wrongHash, Hash: h2, Sig: signCP(1, wrongHash)},
			},
			wantOK:       false,
			wantCount:    1,
			wantFirstBad: 2,
			wantReason:   "checkpoint-link-mismatch",
		},
		{
			name: "missing predecessor event fails checkpoint-link-mismatch",
			events: []model.AuditEvent{
				{TenantID: tenant, Seq: 3, Action: ActionCheckpoint, PrevHash: h2, Hash: h3, Sig: signCP(2, h2)},
			},
			wantOK:       false,
			wantCount:    1,
			wantFirstBad: 3,
			wantReason:   "checkpoint-link-mismatch",
		},
		{
			name: "multiple checkpoints with one bad preserves first bad seq and tracks latest valid",
			events: []model.AuditEvent{
				{TenantID: tenant, Seq: 1, Action: "agent.create", Hash: h1},
				{TenantID: tenant, Seq: 2, Action: ActionCheckpoint, PrevHash: h1, Hash: h2, Sig: []byte("bad"), OccurredAt: t1},
				{TenantID: tenant, Seq: 3, Action: ActionCheckpoint, PrevHash: h2, Hash: h3, Sig: signCP(2, h2), OccurredAt: t2},
			},
			wantOK:       false,
			wantCount:    2,
			wantFirstBad: 2,
			wantReason:   "checkpoint-sig-invalid",
			wantLatest:   2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := VerifyCheckpointsWith(ctx, edgeAuditLog{events: tc.events}, v)
			if err != nil {
				t.Fatalf("VerifyCheckpointsWith: %v", err)
			}
			if rep.OK != tc.wantOK || rep.Checkpoints != tc.wantCount || rep.FirstBadSeq != tc.wantFirstBad ||
				rep.Reason != tc.wantReason || rep.LatestAttestedSeq != tc.wantLatest {
				t.Fatalf("report = %+v, want OK=%v Count=%d FirstBad=%d Reason=%q Latest=%d",
					rep, tc.wantOK, tc.wantCount, tc.wantFirstBad, tc.wantReason, tc.wantLatest)
			}
		})
	}
}

func TestRecoveryEvidenceValidationDecodeAndVerification(t *testing.T) {
	validDigest := strings.Repeat("ab", 32)
	base := RecoveryEvidence{
		Tenant:              "33333333-3333-7333-8333-333333333333",
		BreakReason:         "hash-mismatch",
		BreakAt:             5,
		ReanchorSeq:         2,
		OffBoxCheckpointSeq: 2,
		OffBoxKeyID:         "arn:aws:kms:eu-west-1:0:key/ledger",
		QuarantinedFrom:     5,
		QuarantinedTo:       7,
		QuarantinedSHA256:   validDigest,
		Approvers:           []string{"user:alice", "user:bob"},
		Reason:              "incident recovery",
		RequestedBy:         "user:ops",
	}

	if err := validateRecoveryEvidence(base); err != nil {
		t.Fatalf("valid baseline rejected: %v", err)
	}

	invalidCases := []struct {
		name   string
		mutate func(*RecoveryEvidence)
	}{
		{name: "blank tenant", mutate: func(e *RecoveryEvidence) { e.Tenant = "   " }},
		{name: "blank break reason", mutate: func(e *RecoveryEvidence) { e.BreakReason = "" }},
		{name: "zero break_at", mutate: func(e *RecoveryEvidence) { e.BreakAt = 0 }},
		{name: "zero reanchor_seq", mutate: func(e *RecoveryEvidence) { e.ReanchorSeq = 0 }},
		{name: "reanchor_seq equals break_at", mutate: func(e *RecoveryEvidence) { e.ReanchorSeq = e.BreakAt; e.OffBoxCheckpointSeq = e.BreakAt }},
		{name: "offbox checkpoint mismatch", mutate: func(e *RecoveryEvidence) { e.OffBoxCheckpointSeq = 3 }},
		{name: "blank offbox key id", mutate: func(e *RecoveryEvidence) { e.OffBoxKeyID = " " }},
		{name: "quarantined_from mismatch", mutate: func(e *RecoveryEvidence) { e.QuarantinedFrom = 4 }},
		{name: "quarantined_to before from", mutate: func(e *RecoveryEvidence) { e.QuarantinedTo = 4 }},
		{name: "non-hex digest", mutate: func(e *RecoveryEvidence) { e.QuarantinedSHA256 = strings.Repeat("zz", 32) }},
		{name: "short hex digest", mutate: func(e *RecoveryEvidence) { e.QuarantinedSHA256 = "abcd" }},
		{name: "only one approver", mutate: func(e *RecoveryEvidence) { e.Approvers = []string{"user:alice"} }},
		{name: "duplicate and blank approvers", mutate: func(e *RecoveryEvidence) { e.Approvers = []string{"user:alice", " user:alice ", "   "} }},
	}

	for _, tc := range invalidCases {
		t.Run("validate "+tc.name, func(t *testing.T) {
			ev := base
			tc.mutate(&ev)
			if err := validateRecoveryEvidence(ev); err == nil {
				t.Fatalf("validateRecoveryEvidence(%s) = nil, want error", tc.name)
			}
		})
	}

	t.Run("decodeRecoveryEvidence rejects malformed and trailing JSON", func(t *testing.T) {
		raw, err := json.Marshal(base)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeRecoveryEvidence(raw); err != nil {
			t.Fatalf("decode valid JSON: %v", err)
		}
		if _, err := decodeRecoveryEvidence([]byte("{bad")); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
		if _, err := decodeRecoveryEvidence(append(append([]byte(nil), raw...), []byte(`{"extra":true}`)...)); err == nil {
			t.Fatal("expected error for trailing JSON object")
		}
	})

	t.Run("verifyRecoveryMarker and VerifyRecoveryMarkersWith edges", func(t *testing.T) {
		ctx := context.Background()
		pub, priv := edgeGenEd25519(t)
		v := NewCheckpointVerifier().AddEd25519(pub)

		if _, err := VerifyRecoveryMarkersWith(ctx, nil, v); err == nil {
			t.Fatal("expected error for nil audit log")
		}
		if _, err := VerifyRecoveryMarkersWith(ctx, edgeAuditLog{}, nil); err == nil {
			t.Fatal("expected error for nil verifier")
		}
		rep, err := VerifyRecoveryMarkersWith(ctx, edgeAuditLog{}, v)
		if err != nil || !rep.OK || rep.Markers != 0 {
			t.Fatalf("empty ledger recovery report = %+v err=%v, want OK=true Markers=0", rep, err)
		}

		raw, _ := json.Marshal(base)
		sig := ed25519.Sign(priv, recoverPreimage(base))

		// Valid position: seq == QuarantinedTo + 1 == 8.
		goodEvent := model.AuditEvent{
			TenantID: model.TenantID(base.Tenant),
			Seq:      8,
			Action:   store.ActionAuditRecover,
			Sig:      sig,
		}
		if _, reason := verifyRecoveryMarker(goodEvent, raw, v); reason != "" {
			t.Fatalf("verifyRecoveryMarker(valid) reason = %q, want empty", reason)
		}

		// Tenant mismatch must fail signature check.
		wrongTenant := goodEvent
		wrongTenant.TenantID = "44444444-4444-7444-8444-444444444444"
		if _, reason := verifyRecoveryMarker(wrongTenant, raw, v); reason != "recovery-sig-invalid" {
			t.Fatalf("wrong tenant reason = %q, want recovery-sig-invalid", reason)
		}

		// Displaced sequence must fail position check.
		wrongSeq := goodEvent
		wrongSeq.Seq = 9
		if _, reason := verifyRecoveryMarker(wrongSeq, raw, v); reason != "recovery-position-invalid" {
			t.Fatalf("wrong seq reason = %q, want recovery-position-invalid", reason)
		}

		// MaxInt64 QuarantinedTo must not wrap around to match seq 0.
		maxEv := base
		maxEv.QuarantinedTo = math.MaxInt64
		maxRaw, _ := json.Marshal(maxEv)
		maxEvent := model.AuditEvent{
			TenantID: model.TenantID(base.Tenant),
			Seq:      0,
			Action:   store.ActionAuditRecover,
			Sig:      ed25519.Sign(priv, recoverPreimage(maxEv)),
		}
		if _, reason := verifyRecoveryMarker(maxEvent, maxRaw, v); reason != "recovery-position-invalid" {
			t.Fatalf("MaxInt64 position check reason = %q, want recovery-position-invalid", reason)
		}
	})
}

func TestKeyRotationEvidenceValidationVerificationAndSegmentKeys(t *testing.T) {
	pub1, _ := edgeGenEd25519(t)
	pub2, _ := edgeGenEd25519(t)
	fp1 := KeyFingerprint(pub1)
	fp2 := KeyFingerprint(pub2)

	base := KeyRotationEvidence{
		Tenant:           "55555555-5555-7555-8555-555555555555",
		PriorFingerprint: fp1,
		PriorLastSeq:     4,
		NewFingerprint:   fp2,
		OffBoxKeyID:      "arn:aws:kms:eu-west-1:0:key/ledger",
	}
	if err := validateKeyRotationEvidence(base); err != nil {
		t.Fatalf("valid baseline rejected: %v", err)
	}

	invalidCases := []struct {
		name   string
		mutate func(*KeyRotationEvidence)
	}{
		{name: "blank tenant", mutate: func(e *KeyRotationEvidence) { e.Tenant = "" }},
		{name: "zero prior_last_seq", mutate: func(e *KeyRotationEvidence) { e.PriorLastSeq = 0 }},
		{name: "blank offbox key id", mutate: func(e *KeyRotationEvidence) { e.OffBoxKeyID = "  " }},
		{name: "identical prior and new fingerprints", mutate: func(e *KeyRotationEvidence) { e.NewFingerprint = e.PriorFingerprint }},
		{name: "short prior fingerprint", mutate: func(e *KeyRotationEvidence) { e.PriorFingerprint = "deadbeef" }},
		{name: "non-hex new fingerprint", mutate: func(e *KeyRotationEvidence) { e.NewFingerprint = strings.Repeat("zz", 32) }},
	}

	for _, tc := range invalidCases {
		t.Run("validate "+tc.name, func(t *testing.T) {
			ev := base
			tc.mutate(&ev)
			if err := validateKeyRotationEvidence(ev); err == nil {
				t.Fatalf("validateKeyRotationEvidence(%s) = nil, want error", tc.name)
			}
		})
	}

	t.Run("decodeKeyRotationEvidence rejects malformed and trailing JSON", func(t *testing.T) {
		raw, err := json.Marshal(base)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeKeyRotationEvidence(raw); err != nil {
			t.Fatalf("decode valid JSON: %v", err)
		}
		if _, err := decodeKeyRotationEvidence([]byte("not-json")); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
		if _, err := decodeKeyRotationEvidence(append(append([]byte(nil), raw...), []byte("{}")...)); err == nil {
			t.Fatal("expected error for trailing JSON")
		}
	})

	t.Run("VerifyKeyRotationMarkersWith detects conflicting fences and position errors", func(t *testing.T) {
		ctx := context.Background()
		offPub, offPriv := edgeGenEd25519(t)
		v := NewCheckpointVerifier().AddEd25519(offPub)

		if _, err := VerifyKeyRotationMarkersWith(ctx, nil, v); err == nil {
			t.Fatal("expected error for nil log")
		}
		if _, err := VerifyKeyRotationMarkersWith(ctx, edgeAuditLog{}, NewCheckpointVerifier()); err == nil {
			t.Fatal("expected error for empty verifier")
		}
		emptyRep, err := VerifyKeyRotationMarkersWith(ctx, edgeAuditLog{}, v)
		if err != nil || !emptyRep.OK || emptyRep.Markers != 0 {
			t.Fatalf("empty ledger key-rotation report = %+v err=%v", emptyRep, err)
		}

		// Two valid markers naming the same retired fingerprint with different boundaries
		// must fail with ReasonConflictingFence.
		ev1 := base
		ev1.PriorLastSeq = 4
		ev2 := base
		ev2.PriorLastSeq = 8

		log := edgeAuditLog{events: []model.AuditEvent{
			{
				TenantID: model.TenantID(base.Tenant),
				Seq:      5,
				Action:   store.ActionAuditKeyRotation,
				Meta:     keyRotationMeta(ev1),
				Sig:      ed25519.Sign(offPriv, keyRotationPreimage(ev1)),
			},
			{
				TenantID: model.TenantID(base.Tenant),
				Seq:      9,
				Action:   store.ActionAuditKeyRotation,
				Meta:     keyRotationMeta(ev2),
				Sig:      ed25519.Sign(offPriv, keyRotationPreimage(ev2)),
			},
		}}
		rep, err := VerifyKeyRotationMarkersWith(ctx, log, v)
		if err != nil {
			t.Fatalf("VerifyKeyRotationMarkersWith: %v", err)
		}
		if rep.OK || rep.Markers != 2 || rep.Valid != 2 || rep.FirstBadSeq != 9 || rep.Reason != ReasonConflictingFence {
			t.Fatalf("conflicting fence report = %+v, want Reason=%q FirstBadSeq=9", rep, ReasonConflictingFence)
		}

		// Displaced position check including MaxInt64 boundary.
		maxEv := base
		maxEv.PriorLastSeq = math.MaxInt64
		maxRaw, _ := json.Marshal(maxEv)
		_, reason := verifyKeyRotationMarker(model.AuditEvent{
			TenantID: model.TenantID(base.Tenant),
			Seq:      0,
			Action:   store.ActionAuditKeyRotation,
			Sig:      ed25519.Sign(offPriv, keyRotationPreimage(maxEv)),
		}, maxRaw, v)
		if reason != "keyrotation-position-invalid" {
			t.Fatalf("MaxInt64 key rotation position reason = %q, want keyrotation-position-invalid", reason)
		}
	})

	t.Run("SegmentKey and SegmentManifestKey zero-pad to 12 digits", func(t *testing.T) {
		gotKey := SegmentKey("tenant-1", 1, 10000)
		wantKey := "tenant-1/seg-000000000001-000000010000.jsonl"
		if gotKey != wantKey {
			t.Fatalf("SegmentKey = %q, want %q", gotKey, wantKey)
		}
		gotManifest := SegmentManifestKey("tenant-1", 1, 10000)
		if gotManifest != wantKey+".manifest.json" {
			t.Fatalf("SegmentManifestKey = %q, want %q", gotManifest, wantKey+".manifest.json")
		}
	})
}
