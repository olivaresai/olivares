// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package pgpin

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func p41MustParseConfig(t *testing.T, dsn string) *pgx.ConnConfig {
	t.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("pgx.ParseConfig(%q): %v", dsn, err)
	}
	return cfg
}

func TestOpenRejectsInvalidPathAndBadDSNP41(t *testing.T) {
	t.Parallel()
	const validDSN = "postgres://svc:pw@192.0.2.1:5432/appdb?sslmode=disable"

	tooLong := strings.Repeat("a", 64)
	for _, bad := range []string{"", "0lead", "MixedCase", "has-dash", "a.b", "a b", "public;drop", tooLong} {
		db, err := Open(validDSN, bad, 2)
		if err == nil {
			_ = db.Close()
			t.Errorf("Open with invalid path %q succeeded, want error", bad)
			continue
		}
		if !strings.Contains(err.Error(), "not a plain identifier") {
			t.Errorf("Open(%q) error = %v, want plain identifier refusal", bad, err)
		}
	}

	if db, err := Open("://not-a-valid-dsn", "public", 1); err == nil {
		_ = db.Close()
		t.Fatal("Open with malformed DSN succeeded, want error")
	} else if !strings.Contains(err.Error(), "parse postgres dsn") {
		t.Errorf("Open(malformed DSN) error = %v, want parse postgres dsn", err)
	}
}

func TestOpenConfigNilAndInvalidPathGuardsP41(t *testing.T) {
	t.Parallel()
	if db, err := OpenConfig(nil, "public", 1); err == nil {
		_ = db.Close()
		t.Fatal("OpenConfig(nil, ...) succeeded, want error")
	} else if !strings.Contains(err.Error(), "nil connection config") {
		t.Errorf("OpenConfig(nil) error = %v, want nil connection config", err)
	}

	cfg := p41MustParseConfig(t, "postgres://svc:pw@192.0.2.1:5432/appdb?sslmode=disable")
	for _, bad := range []string{"", "UPPER", "schema,other", `quoted"id`} {
		if db, err := OpenConfig(cfg, bad, 1); err == nil {
			_ = db.Close()
			t.Errorf("OpenConfig with invalid path %q succeeded, want error", bad)
		}
	}
}

func TestOpenConfigMaxConnsPoolBoundsP41(t *testing.T) {
	t.Parallel()
	cfg := p41MustParseConfig(t, "postgres://svc:pw@192.0.2.1:5432/appdb?sslmode=disable")

	maxLenIdent := "_" + strings.Repeat("a", 62)
	dbBounded, err := OpenConfig(cfg, maxLenIdent, 7)
	if err != nil {
		t.Fatalf("OpenConfig(maxConns=7, 63-char ident): %v", err)
	}
	defer dbBounded.Close() //nolint:errcheck
	if got := dbBounded.Stats().MaxOpenConnections; got != 7 {
		t.Errorf("MaxOpenConnections = %d, want 7", got)
	}

	dbDefault, err := OpenConfig(cfg, "engine_schema", 0)
	if err != nil {
		t.Fatalf("OpenConfig(maxConns=0): %v", err)
	}
	defer dbDefault.Close() //nolint:errcheck
	if got := dbDefault.Stats().MaxOpenConnections; got != 0 {
		t.Errorf("MaxOpenConnections(0) = %d, want 0", got)
	}

	dbNeg, err := OpenConfig(cfg, "engine_schema", -3)
	if err != nil {
		t.Fatalf("OpenConfig(maxConns=-3): %v", err)
	}
	defer dbNeg.Close() //nolint:errcheck
	if got := dbNeg.Stats().MaxOpenConnections; got != 0 {
		t.Errorf("MaxOpenConnections(-3) = %d, want 0", got)
	}
}

func TestPinBeforeValidateCopiesConfigAndPreservesRuntimeParamsP41(t *testing.T) {
	t.Parallel()
	orig := p41MustParseConfig(t, "postgres://svc:pw@192.0.2.1:5432/appdb?sslmode=disable")
	orig.ValidateConnect = func(_ context.Context, _ *pgconn.PgConn) error { return nil }

	pinned := pinBeforeValidate(orig, "olivares_engine")
	if pinned == orig {
		t.Fatal("pinBeforeValidate returned the original ConnConfig pointer instead of a copy")
	}
	if pinned.ValidateConnect == nil {
		t.Fatal("pinned ValidateConnect is nil")
	}
	if _, hasSearchPath := pinned.RuntimeParams["search_path"]; hasSearchPath {
		t.Error("pinBeforeValidate must not add search_path to RuntimeParams")
	}
	if _, hasSearchPath := orig.RuntimeParams["search_path"]; hasSearchPath {
		t.Error("pinBeforeValidate mutated original RuntimeParams")
	}
}

func TestPinOnPgConnRejectsInvalidIdentifierBeforeExecP41(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "Public", "a;b", "1abc", strings.Repeat("x", 64)} {
		err := pinOnPgConn(context.Background(), nil, bad)
		if err == nil {
			t.Errorf("pinOnPgConn(%q) = nil, want error", bad)
			continue
		}
		if !strings.Contains(err.Error(), "not a plain identifier") {
			t.Errorf("pinOnPgConn(%q) error = %v, want plain identifier refusal", bad, err)
		}
	}
}
