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

func TestOpenRejectsInvalidPathAndMalformedDSN(t *testing.T) {
	t.Parallel()

	badPaths := []string{
		"",
		"Public",
		"1schema",
		"a-b",
		"a.b",
		"a b",
		`a"b`,
		"a;drop",
		strings.Repeat("a", 64),
	}
	for _, path := range badPaths {
		t.Run("bad_path_"+path, func(t *testing.T) {
			db, err := Open("postgres://svc:pw@192.0.2.1:5432/db?sslmode=disable", path, 1)
			if err == nil {
				_ = db.Close()
				t.Fatalf("Open(path=%q) succeeded, want error", path)
			}
			if !strings.Contains(err.Error(), "not a plain identifier") {
				t.Fatalf("Open(path=%q) error = %q, want plain-identifier refusal", path, err.Error())
			}
		})
	}

	if db, err := Open("://not-a-valid-dsn", "public", 1); err == nil {
		_ = db.Close()
		t.Fatal("Open accepted malformed DSN")
	} else if !strings.Contains(err.Error(), "parse postgres dsn") {
		t.Fatalf("Open(malformed DSN) error = %q, want parse error", err.Error())
	}
}

func TestOpenLazyPoolAndMaxConns(t *testing.T) {
	t.Parallel()

	validPaths := []string{"public", "olivares_engine", "_internal", "s1_2", strings.Repeat("a", 63)}
	for _, path := range validPaths {
		t.Run("valid_path_"+path, func(t *testing.T) {
			db, err := Open("postgres://svc:pw@192.0.2.1:5432/db?sslmode=disable", path, 7)
			if err != nil {
				t.Fatalf("Open(path=%q): %v", path, err)
			}
			defer db.Close() //nolint:errcheck
			if got := db.Stats().MaxOpenConnections; got != 7 {
				t.Errorf("MaxOpenConnections = %d, want 7", got)
			}
		})
	}

	db, err := Open("postgres://svc:pw@192.0.2.1:5432/db?sslmode=disable", "public", 0)
	if err != nil {
		t.Fatalf("Open(maxConns=0): %v", err)
	}
	defer db.Close() //nolint:errcheck
	if got := db.Stats().MaxOpenConnections; got != 0 {
		t.Errorf("MaxOpenConnections = %d, want 0 (unlimited default)", got)
	}
}

func TestOpenConfigValidationAndImmutability(t *testing.T) {
	t.Parallel()

	if db, err := OpenConfig(nil, "public", 1); err == nil {
		_ = db.Close()
		t.Fatal("OpenConfig(nil) succeeded, want error")
	} else if !strings.Contains(err.Error(), "nil connection config") {
		t.Fatalf("OpenConfig(nil) error = %q, want nil-config error", err.Error())
	}

	cfg, err := pgx.ParseConfig("postgres://svc:pw@192.0.2.1:5432/db?sslmode=disable")
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}

	if db, err := OpenConfig(cfg, "Bad-Path", 2); err == nil {
		_ = db.Close()
		t.Fatal("OpenConfig accepted invalid path")
	} else if !strings.Contains(err.Error(), "not a plain identifier") {
		t.Fatalf("OpenConfig(invalid path) error = %q, want plain-identifier refusal", err.Error())
	}

	priorCalled := false
	cfg.ValidateConnect = func(context.Context, *pgconn.PgConn) error {
		priorCalled = true
		return nil
	}
	origRuntimeLen := len(cfg.RuntimeParams)

	db, err := OpenConfig(cfg, "olivares_engine", 4)
	if err != nil {
		t.Fatalf("OpenConfig: %v", err)
	}
	defer db.Close() //nolint:errcheck

	if got := db.Stats().MaxOpenConnections; got != 4 {
		t.Errorf("MaxOpenConnections = %d, want 4", got)
	}
	if len(cfg.RuntimeParams) != origRuntimeLen {
		t.Errorf("OpenConfig mutated caller RuntimeParams: len=%d, want %d", len(cfg.RuntimeParams), origRuntimeLen)
	}
	if _, ok := cfg.RuntimeParams["search_path"]; ok {
		t.Error("OpenConfig added search_path to caller RuntimeParams")
	}
	if priorCalled {
		t.Error("OpenConfig eagerly invoked ValidateConnect without dialing")
	}
}

func TestPinBeforeValidateCopiesAndGuardsBeforePrior(t *testing.T) {
	t.Parallel()

	cfg, err := pgx.ParseConfig("postgres://svc:pw@192.0.2.1:5432/db?sslmode=disable")
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	priorCalled := false
	cfg.ValidateConnect = func(context.Context, *pgconn.PgConn) error {
		priorCalled = true
		return nil
	}

	wrapped := pinBeforeValidate(cfg, "INVALID-PATH")
	if wrapped == cfg {
		t.Fatal("pinBeforeValidate returned the caller's config pointer instead of a copy")
	}
	if wrapped.ValidateConnect == nil {
		t.Fatal("pinBeforeValidate left ValidateConnect nil")
	}
	if _, ok := wrapped.RuntimeParams["search_path"]; ok {
		t.Error("pinBeforeValidate added search_path to RuntimeParams")
	}

	// pinOnPgConn checks safeIdent before touching the PgConn pointer, so calling
	// the wrapped validator with an invalid path must fail closed before delegating
	// to the prior validator.
	err = wrapped.ValidateConnect(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "not a plain identifier") {
		t.Fatalf("wrapped ValidateConnect error = %v, want plain-identifier refusal", err)
	}
	if priorCalled {
		t.Fatal("prior ValidateConnect ran even though pinOnPgConn failed")
	}
}

func TestPinOnPgConnRejectsNonIdentifier(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"", "UPPER", "has space", "a;b"} {
		err := pinOnPgConn(context.Background(), nil, bad)
		if err == nil || !strings.Contains(err.Error(), "not a plain identifier") {
			t.Errorf("pinOnPgConn(%q) = %v, want plain-identifier refusal", bad, err)
		}
	}
}
