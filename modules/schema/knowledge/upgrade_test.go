// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package knowledge

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// unnamedDocuments registers the document as it was before it named its source.
type unnamedDocuments struct{ store.ExtensionRegistry }

func (r unnamedDocuments) Register(d model.EntityDescriptor) error {
	if d.Kind == DocumentKind {
		d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool {
			return f.Name == colSourceName || f.Name == colSourceModified
		})
		d.Indexes = []model.IndexSpec{{
			Name: "knowledge_document_uniq", Columns: []string{model.ColTenantID, colKBRef, colSourceKind, colSourceDocID}, Unique: true,
		}}
	}
	return r.ExtensionRegistry.Register(d)
}

func (unnamedDocuments) Migrations(string, fs.FS) error { return nil }

func runDocumentSourceUpgrade(t *testing.T, cfg store.Config) {
	ctx := context.Background()
	open := func(register func(store.ExtensionRegistry) error) store.Store {
		t.Helper()
		st, err := engine.Open(ctx, cfg, register)
		if err != nil {
			t.Fatalf("engine.Open: %v", err)
		}
		return st
	}
	var tenant model.TenantID
	kbID := model.NewID().String()
	create := func(st store.Store, fields model.Record) error {
		return st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(DocumentKind)
			if err != nil {
				return err
			}
			rec := model.Record{
				colKBRef: kbID, colSourceKind: "git", colSourceDocID: "README.md",
				colTitle: "Readme", colContentType: "text/markdown", colClassif: "internal",
				colResidency: "eu", colContentHash: "abc123", colRedactCount: int64(0),
				colDocChunkCnt: int64(1), colStatus: "ready",
			}
			for k, v := range fields {
				rec[k] = v
			}
			_, err = repo.Create(ctx, rec)
			return err
		})
	}

	old := open(func(r store.ExtensionRegistry) error { return Register(unnamedDocuments{r}) })
	if err := old.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{Name: "Acme", Slug: "knowledge-upgrade", Status: model.StatusActive})
		tenant = model.TenantID(org.ID)
		return err
	}); err != nil {
		t.Fatalf("provision tenant: %v", err)
	}
	if err := create(old, nil); err != nil {
		t.Fatalf("a document before the upgrade: %v", err)
	}
	if err := create(old, nil); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("the same document twice before the upgrade = %v, want ErrConflict", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 { // the second start finds the migration done
		st := open(Register)
		if err := st.View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(DocumentKind)
			if err != nil {
				return err
			}
			recs, _, err := repo.List(ctx, model.Query{Limit: 10})
			if err != nil {
				return err
			}
			for _, rec := range recs {
				if name, ok := rec[colSourceName]; rec.String(colTitle) == "Readme" && ok && name != nil {
					t.Errorf("the stored document names the source %v, want none", name)
				}
			}
			if !slices.ContainsFunc(recs, func(r model.Record) bool { return r.String(colTitle) == "Readme" }) {
				t.Errorf("the stored document is gone: %v", recs)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}

	st := open(Register)
	defer func() { _ = st.Close() }()
	for _, source := range []string{"first", "second"} {
		named := model.Record{colSourceName: source, colTitle: source}
		if err := create(st, named); err != nil {
			t.Errorf("the same id from the source %q: %v", source, err)
		}
		if err := create(st, named); !errors.Is(err, store.ErrConflict) {
			t.Errorf("the same document of %q twice = %v, want ErrConflict", source, err)
		}
	}
}

// A store that already has documents keeps them, and then takes the same document id from
// two sources of one kind.
func TestDocumentSourceUpgradeSQLite(t *testing.T) {
	runDocumentSourceUpgrade(t, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "upgrade.db")})
}

func TestDocumentSourceUpgradePostgres(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skipf("%s unset: the PostgreSQL upgrade was not run", enginetest.EnvSuperuserDSN)
	}
	runDocumentSourceUpgrade(t, store.Config{Engine: store.EnginePostgres, DSN: enginetest.IsolatedPostgres(t).App, MaxConns: 4})
}
