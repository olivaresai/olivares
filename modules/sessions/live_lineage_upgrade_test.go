// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// beforeLiveLineageRegistry is the registration of a binary from before live rows
// carried their run's lineage: sessions.live without authz_workspace_id and without
// the backfill migration (sqlite 0100, postgres 0028).
type beforeLiveLineageRegistry struct{ store.ExtensionRegistry }

func (r beforeLiveLineageRegistry) Register(d model.EntityDescriptor) error {
	if d.Kind == liveKind {
		d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool { return f.Name == colRunAuthzWorkspaceID })
		d.WorkspaceLineage = model.WorkspaceLineageSpec{}
	}
	return r.ExtensionRegistry.Register(d)
}

func (r beforeLiveLineageRegistry) Migrations(namespace string, fsys fs.FS) error {
	filtered := fstest.MapFS{}
	if err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		version, verr := strconv.Atoi(strings.SplitN(path.Base(p), "_", 2)[0])
		if verr != nil {
			return verr
		}
		if (strings.HasPrefix(p, "sqlite/") && version >= 100) || (strings.HasPrefix(p, "postgres/") && version >= 28) {
			return nil
		}
		body, rerr := fs.ReadFile(fsys, p)
		if rerr != nil {
			return rerr
		}
		filtered[p] = &fstest.MapFile{Data: body}
		return nil
	}); err != nil {
		return err
	}
	return r.ExtensionRegistry.Migrations(namespace, filtered)
}

// An upgrade gives every existing managed live row its run's department: the
// engine adds the column and the backfill copies the lineage of the run the row names. A
// row whose run has no lineage and an observed row (no run) stay unset, hidden from a
// confined reader, and a second boot changes nothing.
func TestLiveRowsGainTheirRunsLineageOnUpgrade(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			_, oldStore := openProfileModule(t, be, func(reg store.ExtensionRegistry) error {
				return New().RegisterSchema(beforeLiveLineageRegistry{reg})
			})
			tenant := ensureTenant(t, oldStore, "live-lineage-"+be.name)
			var dept model.ID
			now := model.NewTimestamp(time.Now()).String()
			if err := oldStore.Mutate(ctx, tenant, func(sc store.Scope) error {
				ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Sales", Slug: "sales", Status: model.StatusActive})
				if err != nil {
					return err
				}
				dept = ws.ID
				runs, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				live, err := sc.Ext(liveKind)
				if err != nil {
					return err
				}
				for ref, workspace := range map[string]string{"run-dept": dept.String(), "run-none": ""} {
					run := model.Record{colRunRef: ref, colTransport: string(TransportStreamJSON), colPermissionMode: "default",
						colIsolation: string(IsolationNative), colState: stateRunning, colLastEventSeq: int64(0)}
					if workspace != "" {
						run[colRunAuthzWorkspaceID] = workspace
					}
					if _, err := runs.Create(ctx, run); err != nil {
						return err
					}
				}
				for ref, runRef := range map[string]string{"ses-dept": "run-dept", "ses-none": "run-none", "ses-observed": ""} {
					row := model.Record{colSessionRef: ref, colInputTokens: int64(0), colOutputTokens: int64(0),
						colCostMicroUSD: int64(0), colEventCount: int64(0), colToolCalls: int64(0),
						colFirstEventAt: now, colLastEventAt: now}
					if runRef != "" {
						sid := newSID()
						row[colObservationScope], row[colLiveCanonicalSID], row[colLiveRunRef] = scopeManagedPrefix+sid, sid, runRef
					}
					if _, err := live.Create(ctx, row); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := oldStore.Close(); err != nil {
				t.Fatal(err)
			}

			for boot := 1; boot <= 2; boot++ {
				_, st := openProfileModule(t, be, nil)
				got := map[string]string{}
				if err := st.View(ctx, tenant, func(sc store.Scope) error {
					live, err := sc.Ext(liveKind)
					if err != nil {
						return err
					}
					recs, _, err := live.List(ctx, model.Query{Limit: 10})
					for _, rec := range recs {
						got[rec.String(colSessionRef)] = rec.String(colRunAuthzWorkspaceID)
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
				want := map[string]string{"ses-dept": dept.String(), "ses-none": "", "ses-observed": ""}
				for ref, ws := range want {
					if got[ref] != ws {
						t.Fatalf("boot %d: live row %s lineage = %q, want %q (all: %v)", boot, ref, got[ref], ws, got)
					}
				}
				if err := st.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
