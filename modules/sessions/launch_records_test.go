// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A launch's save runs in the Scope of the person who starts it. For a person confined to a
// department that Scope holds none of the session's own records (its operated alias, its
// identity, the organization's workspace the identity names), so the K3 stamp check could not
// prove the run's communication workspace and every launch of such a person was refused
// (workspace_confined). The engine reads the records by id with its own authority before the
// save, and the save re-reads exactly those ids under its own lock: it proves the workspace,
// and it still refuses a link that changed between the two reads.
func TestTheLaunchSaveReReadsItsOwnSessionRecordsByID(t *testing.T) {
	t.Parallel()
	const runRef = "run-launch-records"

	for _, be := range backends(t) {
		be := be
		t.Run(be.name, func(t *testing.T) {
			// open is one launch of a person confined to the Finance department, whose session
			// identity names no workspace (the organization's default).
			open := func(t *testing.T) (m *Module, tenant model.TenantID, sid string, records launchRecords, org, finance model.ID) {
				m, tenant, _ = be.open(t)
				ctx := context.Background()
				if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
					def, err := sc.DefaultWorkspace(ctx)
					if err != nil {
						return err
					}
					org = def.ID
					ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Finance", Slug: "finance", Status: model.StatusActive})
					finance = ws.ID
					return err
				}); err != nil {
					t.Fatalf("workspaces: %v", err)
				}
				var err error
				if sid, err = m.ResolveSession(ctx, tenant, SessionBinding{Provider: ProviderOperated, ExternalID: runRef, At: baseTime}); err != nil {
					t.Fatalf("the run's session identity: %v", err)
				}
				if records, err = m.readLaunchRecords(ctx, tenant, runRef, sid); err != nil {
					t.Fatalf("the engine's read of the launch's records: %v", err)
				}
				if records.workspace != org || len(records.chain) != 1 || records.chain[0].sid != sid || records.alias.IsZero() {
					t.Fatalf("the launch's records = %+v, want the alias, one identity and the organization's workspace %s", records, org)
				}
				return m, tenant, sid, records, org, finance
			}
			marks := func(records launchRecords) store.ConfinedReads {
				ids := make([]model.ID, len(records.chain))
				for i, hop := range records.chain {
					ids[i] = hop.id
				}
				return store.ConfinedReads{Launch: store.LaunchRecords{
					Rows:      map[model.Kind][]model.ID{aliasKind: {records.alias}, identityKind: ids},
					Workspace: records.workspace,
				}}
			}
			// save runs the stamp's workspace proof in the person's confined Scope, with reads.
			save := func(t *testing.T, m *Module, tenant model.TenantID, finance model.ID, ctx context.Context, reads store.ConfinedReads, sid string) (model.ID, error) {
				t.Helper()
				var got model.ID
				err := m.Data.Mutate(ctx, tenant, func(raw store.Scope) error {
					confined, err := store.ConfineWorkspaceWith(ctx, raw, finance, "", reads)
					if err != nil {
						return err
					}
					got, err = communicationWorkspaceWithin(ctx, confined, runRef, sid)
					return err
				})
				return got, err
			}

			t.Run("unmarked, the confined save cannot prove it", func(t *testing.T) {
				m, tenant, sid, _, _, finance := open(t)
				if _, err := save(t, m, tenant, finance, context.Background(), store.ConfinedReads{}, sid); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
					t.Fatalf("the confined save without the launch's records = %v, want refused", err)
				}
			})

			t.Run("marked, the confined save proves it", func(t *testing.T) {
				m, tenant, sid, records, org, finance := open(t)
				ctx := context.WithValue(context.Background(), launchRecordsKey{}, records)
				got, err := save(t, m, tenant, finance, ctx, marks(records), sid)
				if err != nil || got != org {
					t.Fatalf("the confined save with the launch's records = %s %v, want %s", got, err, org)
				}
				// Another run's records are not this one's: the save finds nothing by key.
				other := context.WithValue(context.Background(), launchRecordsKey{}, launchRecords{runRef: "another-run", sid: sid})
				if _, err := save(t, m, tenant, finance, other, marks(records), sid); !errors.Is(err, store.ErrWorkspaceLineageRequired) {
					t.Errorf("the save with another run's records = %v, want refused", err)
				}
			})

			t.Run("a link changed after the engine's read is refused", func(t *testing.T) {
				for _, change := range []struct {
					name   string
					kind   model.Kind
					id     func(launchRecords) model.ID
					column string
					value  string
				}{
					{"the alias names another session", aliasKind, func(r launchRecords) model.ID { return r.alias }, colAliasSID, newSID()},
					{"the identity was merged into another", identityKind, func(r launchRecords) model.ID { return r.chain[0].id }, colMergedInto, newSID()},
					{"the identity moved to another workspace", identityKind, func(r launchRecords) model.ID { return r.chain[0].id }, colIDWorkspaceID, ""},
				} {
					t.Run(change.name, func(t *testing.T) {
						m, tenant, sid, records, _, finance := open(t)
						ctx := context.Background()
						value := change.value
						if change.column == colIDWorkspaceID {
							value = finance.String()
						}
						if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
							repo, err := sc.Ext(change.kind)
							if err != nil {
								return err
							}
							row, err := repo.Get(ctx, change.id(records))
							if err != nil {
								return err
							}
							row[change.column] = value
							_, err = repo.Update(ctx, row)
							return err
						}); err != nil {
							t.Fatalf("the change: %v", err)
						}
						marked := context.WithValue(ctx, launchRecordsKey{}, records)
						if got, err := save(t, m, tenant, finance, marked, marks(records), sid); err == nil {
							t.Fatalf("the save after %s = %s, want refused", change.name, got)
						}
					})
				}
			})
		})
	}
}
