// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// These minimal descriptors use the production kinds, tables and seal columns
// from modules/recording/schema.go and modules/compliance/schema.go. No module
// dependency is introduced into core's in-package storage tests.
func registerRecordingReleaseHoldFixture(reg store.ExtensionRegistry) error {
	// The hold authority, as the compliance module registers it: one policy for the store,
	// with compliance.legal_hold as its authority kind and recordings as material it decides.
	if registry, ok := reg.(store.DispositionRegistry); ok {
		if err := registry.RegisterDispositionPolicy("compliance.legal_hold", recordingReleaseHolds{}); err != nil {
			return err
		}
	}
	text := func(name string) model.FieldSpec {
		return model.FieldSpec{Name: name, Kind: model.KindText,
			Principal: model.None("synthetic storage guard fixture value")}
	}
	for _, desc := range []model.EntityDescriptor{
		{Kind: "recording.session", Table: "recording_session", Preservation: model.PreservationMaterial, Fields: []model.FieldSpec{
			text("status"), text("tip_hash"), text("subject"), text("subject_user"),
			text("retention_class"),
			{Name: "cred", Kind: model.KindText, Nullable: true, Principal: model.None("synthetic credential")},
			{Name: "seal_seq", Kind: model.KindInt},
			{Name: "written", Kind: model.KindInt},
			{Name: "reserved", Kind: model.KindInt},
			{Name: "sealed_at", Kind: model.KindTimestamp, Nullable: true},
		}},
		{Kind: "recording.frame", Table: "recording_frame", AppendOnly: true, Fields: []model.FieldSpec{
			{Name: "session_id", Kind: model.KindUUID, Principal: model.None("synthetic recording id")},
			{Name: "idx", Kind: model.KindInt}, text("hash"),
		}},
		{Kind: "compliance.legal_hold", Table: "compliance_legal_hold", Preservation: model.PreservationAuthority, Fields: []model.FieldSpec{
			text("status"), text("scope_kind"), text("data_class"), text("subject_kind"), text("subject_ref"),
		}},
		{Kind: "rrw.evidence", Table: "rrw_evidence", AppendOnly: true, Fields: []model.FieldSpec{text("label")}},
	} {
		if err := reg.Register(desc); err != nil {
			return err
		}
	}
	return nil
}

// recordingReleaseHolds is a minimal hold authority for the fixture: an active hold on the
// recording's data class refuses its removal, as modules/compliance/holds.go does for
// recording.session (its own tests cover the full subject rules).
type recordingReleaseHolds struct{}

func (recordingReleaseHolds) ValidateMaterial(model.EntityDescriptor) error { return nil }
func (recordingReleaseHolds) ClassifiesMaterial(k model.Kind) bool          { return k == "recording.session" }
func (recordingReleaseHolds) CheckTenantDisposition(context.Context, store.Scope) error {
	return nil
}
func (recordingReleaseHolds) CheckDisposition(ctx context.Context, sc store.Scope, kind model.Kind, old, _ model.Record) error {
	holds, err := sc.Ext("compliance.legal_hold")
	if err != nil {
		return err
	}
	rows, _, err := holds.List(ctx, model.Query{Limit: 100})
	if err != nil {
		return err
	}
	for _, h := range rows {
		if h.String("status") == "active" && h.String("data_class") == old.String("retention_class") {
			return &store.HeldError{Tenant: sc.Tenant(), HoldID: model.ID(h.String(model.ColID)), Kind: kind, Target: model.ID(old.String(model.ColID))}
		}
	}
	return nil
}

func TestRecordingReleaseWholeSealedOnly(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			cfg := store.Config{Engine: engine, DSN: ":memory:", Debug: true}
			if engine == store.EnginePostgres {
				dsns := isolatedPGSplit(t)
				cfg.DSN, cfg.OwnerDSN, cfg.AdminDSN = dsns.App, dsns.Owner, dsns.Admin
			}
			st, err := Open(context.Background(), cfg, registerRecordingReleaseHoldFixture)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			tenant := provisionTenant(t, st, "recording-release")
			other := provisionTenant(t, st, "other-recording-release")
			ctx := context.Background()
			digest := sha256.Sum256([]byte("sealed recording chain tip"))
			digestHex := hex.EncodeToString(digest[:])
			seed := func(sealed bool) model.ID {
				t.Helper()
				var id model.ID
				err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					sessions, err := sc.Ext("recording.session")
					if err != nil {
						return err
					}
					status := "active"
					if sealed {
						status = "sealed"
					}
					rec, err := sessions.Create(ctx, model.Record{
						"status":          status,
						"tip_hash":        digestHex,
						"subject":         "user:fixture",
						"subject_user":    "fixture",
						"retention_class": "privileged-session-recording",
						"written":         int64(2),
						"reserved":        int64(2),
						"seal_seq":        int64(0),
					})
					if err != nil {
						return err
					}
					id = model.ID(rec.String("id"))
					frames, err := sc.Ext("recording.frame")
					if err != nil {
						return err
					}
					for i := int64(1); i <= 2; i++ {
						if _, err := frames.Create(ctx, model.Record{"session_id": id.String(), "idx": i, "hash": digestHex}); err != nil {
							return err
						}
					}
					if !sealed {
						return nil
					}
					ev, err := sc.Audit().Append(ctx, model.AuditDraft{
						Actor: "system:recording", ActorKind: "system", Action: "recording.session.seal",
						TargetKind: "recording.session", TargetID: id, PayloadHash: digest[:],
					})
					if err != nil {
						return err
					}
					rec["seal_seq"], rec["sealed_at"] = ev.Seq, ts().String()
					_, err = sessions.Update(ctx, rec)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			release := func(tenant model.TenantID, id model.ID, expected string) error {
				return st.Mutate(ctx, tenant, func(sc store.Scope) error {
					port, ok := sc.(store.RecordingFrameReleaser)
					if !ok {
						return errors.New("store has no whole-sealed-recording release capability")
					}
					_, err := port.ReleaseRecordingFrames(ctx, store.RecordingRelease{
						Session: id, SealDigest: expected, Actor: "system:retention", ActorKind: model.ActorSystem,
						Reason: store.RecordingReleaseRetention,
					})
					return err
				})
			}
			count := func(id model.ID) int64 {
				t.Helper()
				var n int64
				err := st.View(ctx, tenant, func(sc store.Scope) error {
					raw := sc.(*tenantScope)
					return raw.tx.QueryRowContext(ctx, raw.s.dia.Rebind("SELECT count(*) FROM recording_frame WHERE tenant_id = ? AND session_id = ?"), tenant.String(), id.String()).Scan(&n)
				})
				if err != nil {
					t.Fatal(err)
				}
				return n
			}
			t.Run("sealed release removes all frames and adds the digest to the intact ledger", func(t *testing.T) {
				id := seed(true)
				if err := release(tenant, id, digestHex); err != nil {
					t.Fatalf("whole sealed recording release: %v", err)
				}
				if n := count(id); n != 0 {
					t.Fatalf("frames left: %d", n)
				}
				if err := st.View(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext("recording.session")
					if err != nil {
						return err
					}
					if _, err := repo.Get(ctx, id); err != nil {
						return fmt.Errorf("seal metadata lost: %w", err)
					}
					var seals, purges int
					if err := sc.Audit().Walk(ctx, 1, func(ev model.AuditEvent) error {
						if ev.TargetID != id {
							return nil
						}
						if ev.Action == "recording.session.seal" {
							seals++
						}
						if ev.Action == "recording.session.purge" {
							purges++
							if !bytes.Equal(ev.PayloadHash, digest[:]) {
								return errors.New("purge ledger entry lost seal digest")
							}
						}
						return nil
					}); err != nil {
						return err
					}
					if seals != 1 || purges != 1 {
						return fmt.Errorf("seal/purge ledger entries = %d/%d, want 1/1", seals, purges)
					}
					report, err := sc.Audit().Verify(ctx, 1)
					if err == nil && !report.OK {
						return errors.New("purge damaged audit chain")
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
			})
			for _, negative := range []string{"unsealed", "wrong digest", "other tenant", "no release row", "legal hold"} {
				t.Run(negative, func(t *testing.T) {
					id := seed(negative != "unsealed")
					var err error
					switch negative {
					case "wrong digest":
						err = release(tenant, id, hex.EncodeToString(make([]byte, 32)))
					case "other tenant":
						err = release(other, id, digestHex)
					case "no release row":
						err = st.Mutate(ctx, tenant, func(sc store.Scope) error {
							raw := sc.(*tenantScope)
							_, err := raw.tx.ExecContext(ctx, raw.s.dia.Rebind("DELETE FROM recording_frame WHERE tenant_id = ? AND session_id = ?"), tenant.String(), id.String())
							return err
						})
					case "legal hold":
						if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
							repo, err := sc.Ext("compliance.legal_hold")
							if err != nil {
								return err
							}
							_, err = repo.Create(ctx, model.Record{"status": "active", "scope_kind": "data_class", "data_class": "privileged-session-recording", "subject_kind": "", "subject_ref": ""})
							return err
						}); err != nil {
							t.Fatal(err)
						}
						err = release(tenant, id, digestHex)
					default:
						err = release(tenant, id, digestHex)
					}
					if err == nil {
						t.Fatal("unsafe recording deletion succeeded")
					}
					if n := count(id); n != 2 {
						t.Fatalf("refusal removed frames: %d remain", n)
					}
				})
			}
			if engine == store.EnginePostgres {
				var canDelete bool
				if err := st.(*sqlStore).db.QueryRowContext(ctx, "SELECT has_table_privilege('public.recording_frame','DELETE')").Scan(&canDelete); err != nil {
					t.Fatal(err)
				}
				if canDelete {
					t.Error("application role acquired DELETE on recording_frame")
				}
			}
			t.Run("other append-only tables stay refused", func(t *testing.T) {
				var id model.ID
				if err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					repo, err := sc.Ext("rrw.evidence")
					if err != nil {
						return err
					}
					rec, err := repo.Create(ctx, model.Record{"label": "retained"})
					if err == nil {
						id = model.ID(rec.String("id"))
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
				err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					raw := sc.(*tenantScope)
					_, err := raw.tx.ExecContext(ctx, raw.s.dia.Rebind("DELETE FROM rrw_evidence WHERE tenant_id = ? AND id = ?"), tenant.String(), id.String())
					return err
				})
				if err == nil {
					t.Fatal("recording release opened another append-only table")
				}
			})
		})
	}
}
