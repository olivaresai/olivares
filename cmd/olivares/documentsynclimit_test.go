// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// stuckOnceRegistry never finishes its first sync.
type stuckOnceRegistry struct {
	stubKnowledgeSourceRegistry
	started []time.Time
}

func (r *stuckOnceRegistry) SyncSource(ctx context.Context, _ model.TenantID, _ auth.Principal, _ model.ID, _ string) (knowledgeSourceSyncResult, error) {
	r.started = append(r.started, time.Now())
	if len(r.started) == 1 {
		<-ctx.Done()
		return knowledgeSourceSyncResult{}, ctx.Err()
	}
	return knowledgeSourceSyncResult{}, nil
}

// A scheduled sync that never ended kept every later one from starting.
func TestScheduledDocumentSyncEndsAndTheNextStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		var logged strings.Builder
		km := &stuckOnceRegistry{stubKnowledgeSourceRegistry: stubKnowledgeSourceRegistry{}}
		def := model.SourceDef{Name: "wiki", Kind: "notion", Tenant: "acme", PollSeconds: 900, Config: map[string]string{"kb": "kb1"}}
		sr := &sourceReconciler{
			knowledge: km, schedules: ctx, log: slog.New(slog.NewTextHandler(&logged, nil)),
			applied: map[string]appliedSource{"wiki": {document: true, fingerprint: fingerprintDef(def)}},
			openDocument: func(context.Context, model.SourceDef) (contentsource.Source, string) {
				src, _ := buildContentSource("notion", nil)
				return src, ""
			},
		}
		begin := time.Now()
		end := sr.scheduleDocumentSync(def)
		time.Sleep(documentSyncLimit + 16*time.Minute)
		end()
		sr.scheduled.Wait()

		if len(km.started) != 2 || km.started[1].Sub(begin) != documentSyncLimit+15*time.Minute {
			t.Fatalf("syncs started at %v, want the second 15 minutes after the first was ended", km.started)
		}
		if !strings.Contains(logged.String(), "stopped at its time limit") {
			t.Errorf("the log does not say the sync was ended:\n%s", logged.String())
		}
	})
}
