// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package engine is the public seam through which a composition root (the
// engine boot, or a module's integration test) constructs a store.Store. The
// concrete dual-engine implementation lives in an internal package so a module
// can never fabricate a Store on its own — it receives a Scope/ModuleData — but
// the open-core model requires that module authors in /modules be able to wire a
// real store in their tests, and that a composition root outside /core be able
// to build one without reaching into an internal package. This package is that
// single supported constructor; it adds no behavior, only visibility.
package engine

import (
	"context"

	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ErrCoreSchemaVersionAhead, ErrCoreSchemaVersionUnrecognized and
// ErrModuleSchemaVersionAhead are Open's refusals of a store whose core or module schema
// this binary does not know (a newer release migrated it). The store is untouched; only a
// binary that knows that schema can open it.
var (
	ErrCoreSchemaVersionAhead        = sqlstore.ErrCoreSchemaVersionAhead
	ErrCoreSchemaVersionUnrecognized = sqlstore.ErrCoreSchemaVersionUnrecognized
	ErrModuleSchemaVersionAhead      = sqlstore.ErrModuleSchemaVersionAhead
)

// ErrGuardManifestNoEdge is Open's refusal of a store another edition wrote: its guard history
// or module census is one this binary declares no transition from. The store is untouched.
var ErrGuardManifestNoEdge = sqlstore.ErrGuardManifestNoEdge

// ErrGuardBootstrapReceiptsInvalid is Open's refusal of a store whose guard control-plane
// bootstrap receipts do not match any compiled history this binary authorizes.
var ErrGuardBootstrapReceiptsInvalid = sqlstore.ErrGuardBootstrapReceiptsInvalid

// IsGuardBootRefusal reports whether err wraps a permanent store-guard boot
// refusal that restarting the same binary cannot cure.
func IsGuardBootRefusal(err error) bool {
	return sqlstore.IsGuardBootRefusal(err)
}

// Open constructs a Store for cfg, fanning each module's schema out through
// register at construction time (the S02 §7 / schema seam: it runs once,
// before any Scope exists). A nil register builds the core schema only.
//
// It is a thin, behavior-free re-export of the internal implementation. The boot
// uses it (or the internal constructor directly); module integration tests use
// it to exercise their persistence against the real dual-engine store rather
// than a fake, which is what makes a module's discovery/idempotency/staleness
// coverage meaningful.
func Open(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error) (store.Store, error) {
	return sqlstore.Open(ctx, cfg, register)
}

// OpenAuditReader opens an existing ledger for offline read-only verification.
// It runs no migrations, runtime reconciliation or leader election.
func OpenAuditReader(ctx context.Context, cfg store.Config) (store.AuditReader, error) {
	return sqlstore.OpenAuditReader(ctx, cfg)
}

// OpenDRReader opens an existing SQLite snapshot for offline DR verification,
// including authoritative tenant enumeration, without publishing a Store.
func OpenDRReader(ctx context.Context, cfg store.Config) (store.DRReader, error) {
	return sqlstore.OpenDRReader(ctx, cfg)
}

// AuthReader reads the auth partition without serving or mutation authority.
type AuthReader interface {
	AuthView(context.Context, func(store.AuthScope) error) error
	Close() error
}

// OpenAuthReader opens an existing store without migrations or leader election.
func OpenAuthReader(ctx context.Context, cfg store.Config) (AuthReader, error) {
	reader, err := sqlstore.OpenAuthReader(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return reader, nil
}

// ExtensionReader inspects a module registry on an existing installation. Tenant
// reads use the offline pool and cannot write, migrate, or acquire leadership.
type ExtensionReader interface {
	AuthReader
	View(context.Context, model.TenantID, func(store.Scope) error) error
	ListOrgsVisible(context.Context) ([]model.Org, bool, error)
	// RolloutState reads a rollout control's durable state (store.RolloutStater).
	RolloutState(context.Context, string) (store.RolloutState, error)
}

func OpenExtensionReader(ctx context.Context, cfg store.Config, projections ...model.EntityDescriptor) (ExtensionReader, error) {
	reader, err := sqlstore.OpenExtensionReader(ctx, cfg, projections...)
	if err != nil {
		return nil, err
	}
	return reader, nil
}

// ApplyMigrations applies this binary's complete PostgreSQL schema and returns
// WITHOUT opening a service: no runtime reconciliation, no elector, no listeners, no
// Store. It is the explicit first phase of migrate → GRANT → serve, which is the
// supported answer for a split-owner deployment whose application-role grants are
// provisioned by hand rather than through future-object default privileges.
//
// Its success says the schema was applied and the connections were closed. It does NOT
// say the node is ready: the effective privileges of the application role on the
// relations this call has just created are the operator's next step, and the following
// Open is the first point that serves.
//
// Like Open, this adds no behavior of its own — it is the visibility seam for the
// internal implementation, so a composition root outside /core can reach the phase
// without reaching into an internal package.
func ApplyMigrations(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error) error {
	return sqlstore.ApplyMigrations(ctx, cfg, register)
}
