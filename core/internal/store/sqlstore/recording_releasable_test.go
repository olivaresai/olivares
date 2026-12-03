// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A retention sweep lists the sealed recordings sealed before its cutoff whose frames the store
// still holds: never an open one, never one sealed after the cutoff, never another tenant's,
// and never one already released, so each recording is examined once. A second release of one
// recording is refused with the exported sentinel, which the sweep reads as a lost race.
func TestRecordingReleasableListsSealedUnreleasedBeforeTheCutoff(t *testing.T) {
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
			tenant := provisionTenant(t, st, "recording-releasable")
			other := provisionTenant(t, st, "other-recording-releasable")
			ctx := context.Background()
			now := time.Now().UTC()
			cutoff := model.NewTimestamp(now.AddDate(0, 0, -30))
			old := model.NewTimestamp(now.AddDate(0, 0, -40)).String()
			recent := model.NewTimestamp(now.AddDate(0, 0, -5)).String()

			seed := func(tenant model.TenantID, label string, sealedAt string) (model.ID, string) {
				t.Helper()
				sum := sha256.Sum256([]byte("chain tip " + label))
				tip := hex.EncodeToString(sum[:])
				var id model.ID
				err := st.Mutate(ctx, tenant, func(sc store.Scope) error {
					sessions, err := sc.Ext("recording.session")
					if err != nil {
						return err
					}
					status := "active"
					if sealedAt != "" {
						status = "sealed"
					}
					rec, err := sessions.Create(ctx, model.Record{
						"status": status, "tip_hash": tip, "subject": "user:" + label, "subject_user": label,
						"cred": "cred-" + label, "retention_class": "privileged-session-recording",
						"written": int64(1), "reserved": int64(1), "seal_seq": int64(0),
					})
					if err != nil {
						return err
					}
					id = model.ID(rec.String("id"))
					frames, err := sc.Ext("recording.frame")
					if err != nil {
						return err
					}
					if _, err := frames.Create(ctx, model.Record{"session_id": id.String(), "idx": int64(1), "hash": tip}); err != nil {
						return err
					}
					if sealedAt == "" {
						return nil
					}
					ev, err := sc.Audit().Append(ctx, model.AuditDraft{
						Actor: "system:recording", ActorKind: "system", Action: "recording.session.seal",
						TargetKind: "recording.session", TargetID: id, PayloadHash: sum[:],
					})
					if err != nil {
						return err
					}
					rec["seal_seq"], rec["sealed_at"] = ev.Seq, sealedAt
					_, err = sessions.Update(ctx, rec)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				return id, tip
			}
			list := func(tenant model.TenantID, after model.ID, limit int) []store.ReleasableRecording {
				t.Helper()
				var out []store.ReleasableRecording
				err := st.View(ctx, tenant, func(sc store.Scope) error {
					port, ok := sc.(store.RecordingReleaseCandidates)
					if !ok {
						return errors.New("store has no listing of releasable recordings")
					}
					var err error
					out, err = port.ReleasableRecordings(ctx, cutoff, after, limit)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			release := func(id model.ID, tip string) error {
				return st.Mutate(ctx, tenant, func(sc store.Scope) error {
					_, err := sc.(store.RecordingFrameReleaser).ReleaseRecordingFrames(ctx, store.RecordingRelease{
						Session: id, SealDigest: tip, Actor: "system:retention", ActorKind: model.ActorSystem,
						Reason: store.RecordingReleaseRetention,
					})
					return err
				})
			}

			oldA, tipA := seed(tenant, "a", old)
			oldB, _ := seed(tenant, "b", old)
			oldC, _ := seed(tenant, "c", old)
			seed(tenant, "open", "")
			seed(tenant, "recent", recent)
			seed(other, "elsewhere", old)
			want := []model.ID{oldA, oldB, oldC}
			slices.SortFunc(want, func(x, y model.ID) int { return compareIDs(x, y) })

			got := list(tenant, "", 10)
			if ids := releasableIDs(got); !slices.Equal(ids, want) {
				t.Fatalf("listed %v, want the three sealed before the cutoff %v", ids, want)
			}
			for _, r := range got {
				if r.Session == oldA && (r.SealDigest != tipA || r.SubjectUser != "a" || r.Cred != "cred-a" || r.SealedAt != old) {
					t.Fatalf("listed %+v, want its seal digest, sealed_at, subject user and credential", r)
				}
			}

			first := list(tenant, "", 2)
			rest := list(tenant, first[len(first)-1].Session, 2)
			if ids := append(releasableIDs(first), releasableIDs(rest)...); !slices.Equal(ids, want) {
				t.Fatalf("paged %v, want %v", ids, want)
			}

			if err := release(oldA, tipA); err != nil {
				t.Fatalf("release: %v", err)
			}
			if ids := releasableIDs(list(tenant, "", 10)); slices.Contains(ids, oldA) || len(ids) != 2 {
				t.Fatalf("after its release a recording is listed again: %v", ids)
			}
			if err := release(oldA, tipA); !errors.Is(err, store.ErrRecordingFramesAlreadyReleased) {
				t.Fatalf("a second release = %v, want store.ErrRecordingFramesAlreadyReleased", err)
			}

			// The release is read back: who, why, how many frames, when, under which seal; a held
			// recording and another tenant's read as not released.
			releaseOf := func(tenant model.TenantID, id model.ID) (store.RecordingReleaseRecord, bool) {
				t.Helper()
				var rec store.RecordingReleaseRecord
				var found bool
				err := st.View(ctx, tenant, func(sc store.Scope) error {
					port, ok := sc.(store.RecordingReleaseReader)
					if !ok {
						return errors.New("store has no reader of recording releases")
					}
					var err error
					rec, found, err = port.RecordingReleaseOf(ctx, id)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				return rec, found
			}
			got1, found := releaseOf(tenant, oldA)
			if !found || got1.SealDigest != tipA || got1.Frames != 1 || got1.Actor != "system:retention" ||
				got1.Reason != store.RecordingReleaseRetention || got1.ReleasedAt == "" {
				t.Fatalf("the release of a released recording = %+v, %v", got1, found)
			}
			if _, found := releaseOf(tenant, oldB); found {
				t.Fatal("a recording whose frames are held reads as released")
			}
			if _, found := releaseOf(other, oldA); found {
				t.Fatal("another tenant reads this tenant's release")
			}

			for _, limit := range []int{0, -1, store.MaxReleasableRecordings + 1} {
				err := st.View(ctx, tenant, func(sc store.Scope) error {
					_, err := sc.(store.RecordingReleaseCandidates).ReleasableRecordings(ctx, cutoff, "", limit)
					return err
				})
				if err == nil {
					t.Fatalf("a listing with limit %d was answered", limit)
				}
			}
		})
	}
}

func releasableIDs(rs []store.ReleasableRecording) []model.ID {
	out := make([]model.ID, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Session)
	}
	return out
}

func compareIDs(x, y model.ID) int {
	switch {
	case x.String() < y.String():
		return -1
	case x.String() > y.String():
		return 1
	}
	return 0
}
