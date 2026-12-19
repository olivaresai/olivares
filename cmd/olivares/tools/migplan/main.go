// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Command migplan emits deterministic SHA-256 fingerprints of every rendered SQL
// migration, declared callback contract, auxiliary migration runner and module
// schema-trigger transition across SQLite and PostgreSQL without opening a database.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/olivaresai/olivares/core/api/ratelimit/pgstore"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/registry"
	"github.com/olivaresai/olivares/sdk"
)

type enginePlans struct {
	Core    map[string]string `json:"core"`
	Modules map[string]string `json:"modules"`
}

type output struct {
	SQLite        enginePlans `json:"sqlite"`
	Postgres      enginePlans `json:"postgres"`
	MigNamespaces []string    `json:"mig_namespaces"`
}

func buildRegistrar() (func(store.ExtensionRegistry) error, error) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mods, err := registry.Build(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("migplan: build module registry: %w", err)
	}
	rt := runtime.New(runtime.Options{Logger: log})
	for _, m := range mods {
		sm, ok := m.(sdk.Module)
		if !ok {
			return nil, fmt.Errorf("migplan: module %q does not implement sdk.Module", m.APINamespace())
		}
		if err := rt.AddModule(sm, modulespec.DefaultConfig(m.APINamespace())); err != nil {
			return nil, fmt.Errorf("migplan: add module %q: %w", m.APINamespace(), err)
		}
	}
	return rt.RegisterSchema, nil
}

func collectFor(e store.Engine, register func(store.ExtensionRegistry) error) ([]string, enginePlans, error) {
	corePlan, err := engine.RenderedCoreMigrationPlan(e)
	if err != nil {
		return nil, enginePlans{}, err
	}
	ns, modPlan, err := engine.RenderedModuleMigrationPlans(e, register)
	if err != nil {
		return nil, enginePlans{}, err
	}
	if e == store.EnginePostgres {
		for k, v := range pgstore.RenderedMigrationPlan() {
			modPlan[k] = v
		}
	}
	return ns, enginePlans{Core: corePlan, Modules: modPlan}, nil
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func main() {
	writeBaselines := flag.String("write-baselines", "", "repository root in which to update the rendered migration snapshot JSON files")
	flag.Parse()
	os.Exit(run(*writeBaselines, os.Stdout, os.Stderr))
}

func run(writeBaselines string, stdout, stderr io.Writer) int {
	register, err := buildRegistrar()
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	nsSQLite, sqlitePlans, err := collectFor(store.EngineSQLite, register)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	_, postgresPlans, err := collectFor(store.EnginePostgres, register)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}

	if writeBaselines != "" {
		root := writeBaselines
		for eng, p := range map[string]enginePlans{"sqlite": sqlitePlans, "postgres": postgresPlans} {
			if err := writeJSON(filepath.Join(root, "core/internal/store/sqlstore/testdata/migration-statements."+eng+".json"), p.Core); err != nil {
				fmt.Fprintf(stderr, "write core %s baseline: %v\n", eng, err)
				return 1
			}
			if err := writeJSON(filepath.Join(root, "cmd/olivares/testdata/module-migration-plans."+eng+".json"), p.Modules); err != nil {
				fmt.Fprintf(stderr, "write module %s baseline: %v\n", eng, err)
				return 1
			}
		}
		return 0
	}

	out := output{
		SQLite:        sqlitePlans,
		Postgres:      postgresPlans,
		MigNamespaces: nsSQLite,
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	_, _ = stdout.Write(append(b, '\n'))
	return 0
}
