// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package recording

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func openRecordingTestStore(t *testing.T) (store.Store, model.TenantID, model.TenantID) {
	t.Helper()
	ctx := context.Background()
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, Register)
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var tenantA, tenantB model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		orgA, err := sys.EnsureSystemTenant(ctx)
		if err != nil {
			return err
		}
		tenantA = model.TenantID(orgA.ID)
		orgB, err := sys.CreateOrg(ctx, model.Org{Name: "Tenant B", Slug: "tenant-b", Status: model.StatusActive})
		if err != nil {
			return err
		}
		tenantB = model.TenantID(orgB.ID)
		return nil
	}); err != nil {
		t.Fatalf("provision tenants: %v", err)
	}
	return st, tenantA, tenantB
}

func cloneRecord(in model.Record) model.Record {
	out := make(model.Record, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func TestPreservesSessionMaterial(t *testing.T) {
	base := model.Record{
		ColSubject:     "user:u-1",
		ColSubjectKind: "user",
		ColSubjectUser: "u-1",
		ColCred:        "cred-1",
		ColStatus:      "active",
		ColReserved:    int64(1),
		ColWritten:     int64(1),
		ColSummary:     "",
		ColSummaryMeta: "",
	}
	summarized := cloneRecord(base)
	summarized[ColSummary] = "Initial summary text"
	summarized[ColSummaryMeta] = `{"derived":true}`

	tests := []struct {
		name   string
		old    model.Record
		mutate func(model.Record)
		want   bool
	}{
		{
			name: "advancing counters and sealing preserves material",
			old:  base,
			mutate: func(r model.Record) {
				r[ColReserved] = int64(5)
				r[ColWritten] = int64(5)
				r[ColStatus] = "sealed"
				r[ColOpenGuard] = nil
			},
			want: true,
		},
		{
			name: "adding first summary when previously empty preserves material",
			old:  base,
			mutate: func(r model.Record) {
				r[ColSummary] = "First generated summary"
				r[ColSummaryMeta] = `{"derived":true}`
			},
			want: true,
		},
		{
			name: "keeping existing summary unchanged while advancing anchor preserves material",
			old:  summarized,
			mutate: func(r model.Record) {
				r[ColAnchorSeq] = int64(42)
			},
			want: true,
		},
		{
			name: "mutating subject user violates preservation",
			old:  base,
			mutate: func(r model.Record) {
				r[ColSubjectUser] = "u-2"
			},
			want: false,
		},
		{
			name: "mutating subject kind violates preservation",
			old:  base,
			mutate: func(r model.Record) {
				r[ColSubjectKind] = "token"
			},
			want: false,
		},
		{
			name: "mutating subject actor violates preservation",
			old:  base,
			mutate: func(r model.Record) {
				r[ColSubject] = "user:u-2"
			},
			want: false,
		},
		{
			name: "mutating credential violates preservation",
			old:  base,
			mutate: func(r model.Record) {
				r[ColCred] = "cred-other"
			},
			want: false,
		},
		{
			name: "replacing existing summary violates preservation",
			old:  summarized,
			mutate: func(r model.Record) {
				r[ColSummary] = "Rewritten summary"
			},
			want: false,
		},
		{
			name: "clearing existing summary violates preservation",
			old:  summarized,
			mutate: func(r model.Record) {
				r[ColSummary] = ""
			},
			want: false,
		},
		{
			name: "replacing existing summary meta violates preservation",
			old:  summarized,
			mutate: func(r model.Record) {
				r[ColSummaryMeta] = `{"derived":false}`
			},
			want: false,
		},
		{
			name: "adding summary when only meta was already populated violates preservation",
			old: func() model.Record {
				r := cloneRecord(base)
				r[ColSummaryMeta] = `{"derived":true}`
				return r
			}(),
			mutate: func(r model.Record) {
				r[ColSummary] = "Injected summary"
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			next := cloneRecord(tc.old)
			tc.mutate(next)
			if got := preservesSessionMaterial(tc.old, next); got != tc.want {
				t.Fatalf("preservesSessionMaterial() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRegister_OpenGuardUniquenessAppendOnlyFramesAndConfig(t *testing.T) {
	ctx := context.Background()
	st, tenantA, tenantB := openRecordingTestStore(t)

	now := model.NewTimestamp(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)).String()
	hash := strings.Repeat("0", 64)
	userID := model.NewID()

	makeSession := func(cred string, openGuard any, status string) model.Record {
		return model.Record{
			ColSubject:     "user:" + userID.String(),
			ColSubjectKind: "user",
			ColSubjectUser: userID.String(),
			ColCred:        cred,
			ColStatus:      status,
			ColOpenedAt:    now,
			ColLastAt:      now,
			ColReserved:    int64(0),
			ColWritten:     int64(0),
			ColTipHash:     hash,
			ColOpenSeq:     int64(1),
			ColAnchorSeq:   int64(0),
			ColSealSeq:     int64(0),
			ColConsentMode: "notice",
			ColRetention:   "privileged-session-recording",
			ColOpenGuard:   openGuard,
		}
	}

	var activeSessID model.ID
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		sessions, err := sc.Ext(SessionKind)
		if err != nil {
			return err
		}
		r, err := sessions.Create(ctx, makeSession("cred-1", OpenGuard, "active"))
		if err != nil {
			return err
		}
		activeSessID = model.ID(r.String(model.ColID))

		// Multiple sealed sessions (NULL open_guard) for the same credential must succeed.
		if _, err := sessions.Create(ctx, makeSession("cred-1", nil, "sealed")); err != nil {
			return err
		}
		if _, err := sessions.Create(ctx, makeSession("cred-1", nil, "sealed")); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("create active and sealed sessions: %v", err)
	}

	// Second active session for the same credential in the same tenant must conflict.
	err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		sessions, err := sc.Ext(SessionKind)
		if err != nil {
			return err
		}
		_, err = sessions.Create(ctx, makeSession("cred-1", OpenGuard, "active"))
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate open session err = %v, want store.ErrConflict", err)
	}

	// Same credential active session in tenant B is isolated and succeeds.
	if err := st.Mutate(ctx, tenantB, func(sc store.Scope) error {
		sessions, err := sc.Ext(SessionKind)
		if err != nil {
			return err
		}
		_, err = sessions.Create(ctx, makeSession("cred-1", OpenGuard, "active"))
		return err
	}); err != nil {
		t.Fatalf("active session in tenant B should succeed: %v", err)
	}

	// Frames are AppendOnly and enforce unique (tenant_id, session_id, idx).
	var frameID model.ID
	makeFrame := func(idx int64) model.Record {
		return model.Record{
			ColFrSession:   activeSessID.String(),
			ColFrIdx:       idx,
			ColFrAt:        now,
			ColFrActor:     "user:" + userID.String(),
			ColFrActorKind: "user",
			ColFrActorUser: userID.String(),
			ColFrNamespace: "compliance",
			ColFrMethod:    "POST",
			ColFrPattern:   "/v1/m/compliance/holds",
			ColFrPerm:      "compliance:write",
			ColFrStatus:    int64(200),
			ColFrOutcome:   "allowed",
			ColFrBodyBytes: int64(0),
			ColFrDurMS:     int64(12),
			ColFrPrevHash:  hash,
			ColFrHash:      hash,
			ColFrAnchorSeq: int64(0),
		}
	}
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		frames, err := sc.Ext(FrameKind)
		if err != nil {
			return err
		}
		r, err := frames.Create(ctx, makeFrame(1))
		if err != nil {
			return err
		}
		frameID = model.ID(r.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("create frame 1: %v", err)
	}

	// Duplicate frame index conflicts.
	err = st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		frames, err := sc.Ext(FrameKind)
		if err != nil {
			return err
		}
		_, err = frames.Create(ctx, makeFrame(1))
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate frame idx err = %v, want store.ErrConflict", err)
	}

	// Deleting an append-only frame is refused.
	err = st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		frames, err := sc.Ext(FrameKind)
		if err != nil {
			return err
		}
		return frames.Delete(ctx, frameID)
	})
	if !errors.Is(err, store.ErrAppendOnly) {
		t.Fatalf("deleting append-only frame err = %v, want store.ErrAppendOnly", err)
	}

	// Config enforces one row per tenant for CfgKey.
	cfgRec := model.Record{
		ColCfgKey:       CfgKey,
		ColCfgNS:        `["compliance"]`,
		ColCfgConsent:   "notice",
		ColCfgIdleSecs:  int64(900),
		ColCfgRetention: int64(180),
		ColCfgAI:        false,
		ColCfgUpdatedBy: "user:" + userID.String(),
	}
	if err := st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		cfgs, err := sc.Ext(ConfigKind)
		if err != nil {
			return err
		}
		_, err = cfgs.Create(ctx, cfgRec)
		return err
	}); err != nil {
		t.Fatalf("create config: %v", err)
	}
	err = st.Mutate(ctx, tenantA, func(sc store.Scope) error {
		cfgs, err := sc.Ext(ConfigKind)
		if err != nil {
			return err
		}
		_, err = cfgs.Create(ctx, cfgRec)
		return err
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate config err = %v, want store.ErrConflict", err)
	}
}
