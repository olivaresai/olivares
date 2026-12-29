// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	coreAuditSchemaMigrationVersion    = 23
	coreAuditTreeMigrationVersion      = 24
	coreWorkspaceTreeMigrationVersion  = 25
	coreAuditTreeGuardMigrationVersion = 26
	coreUserGroupWorkspaceVersion      = 27
	coreAuthSessionInventoryVersion    = 28
	coreGroupDerivedTokenRoleVersion   = 29
	coreAuthSessionIDPSessionVersion   = 30
	coreUserPasswordChangeVersion      = 31
	coreWebAuthnRPIDVersion            = 32
	coreSecretLastUseVersion           = 34
	coreSecretUseTallyVersion          = 35
	coreAuditActionTimeIndexVersion    = 36
	coreRefusalTallyVersion            = 38
	coreSignInProvenanceVersion        = 39
	coreAgentExternalIDIndexVersion    = 40
)

// The deployed prefix keeps its guard-edition barrier. Versions appended here
// run after the per-boot checks that refuse damage to already-tracked relations.
func historicalCoreMigrations(plan []migrate.Migration) []migrate.Migration {
	for i, m := range plan {
		if m.Version > coreOSAccountMigrationVersion {
			return plan[:i]
		}
	}
	return plan
}

// These forward-only migrations adopt the schema previously maintained by
// unversioned boot reconciliation. Later changes require a new migration.
func coreDescriptorSchemaMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: 21, Name: "descriptor_schema", Exec: func(ctx context.Context, tx *sql.Tx) error {
		if err := reconcileColumnsTx(ctx, tx, dia, coreDescriptorsV21()); err != nil {
			return err
		}
		return reconcileOSAccountReservations(ctx, tx)
	}}
}

func coreFederationDataMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: 22, Name: "federation_alias_data", Exec: func(ctx context.Context, tx *sql.Tx) error {
		return reconcileCoreDataTx(ctx, tx, dia)
	}}
}

func coreAuditSchemaMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreAuditSchemaMigrationVersion, Name: "audit_blinding_schema", Exec: func(ctx context.Context, tx *sql.Tx) error {
		return reconcileAuditLedger(ctx, tx, dia)
	}}
}

// coreAuditTreeMigration adds the append-only table of RFC 6962 tree hashes beside
// the audit ledger. It creates no rows: a ledger sealed before v24 is completed by
// its tenant's next Append (auditLog.extendTree), under that tenant's own lock.
// It is a no-op where the table already exists, so a history rewound to an earlier
// version converges instead of failing on its own relation.
func coreAuditTreeMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreAuditTreeMigrationVersion, Name: "audit_merkle_tree", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, dialect.AuditTreeTable)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", dialect.AuditTreeTable, err)
		}
		if len(have) > 0 {
			// Already there (a history rewound to an earlier version): accept only the
			// shape this binary writes, so a stub cannot be recorded as v24.
			for _, col := range []string{"tenant_id", "idx", "leaf", "seq", "hash"} {
				if !have[col] {
					return fmt.Errorf("%q exists without column %q: refusing to record v%d over a different shape", dialect.AuditTreeTable, col, coreAuditTreeMigrationVersion)
				}
			}
			return nil
		}
		for i, stmt := range dia.AuditTreeStmts() {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("statement %d: %w", i+1, err)
			}
		}
		return nil
	}}
}

const auditTreeEnableAlwaysTriggerSQL = "ALTER TABLE ONLY public.audit_tree ENABLE ALWAYS TRIGGER audit_tree_immutable"

// v24's guard is outside the historical registry census. Adding it to that
// census would rewrite every predecessor manifest, so v26 owns its O -> A edge.
// It never recreates a missing guard or replaces a noncanonical definition.
func coreAuditTreeGuardMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreAuditTreeGuardMigrationVersion, Name: "audit_tree_guard_always", Exec: func(ctx context.Context, tx *sql.Tx) error {
		if dia.Name() != store.EnginePostgres {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY public.audit_tree IN ROW EXCLUSIVE MODE"); err != nil {
			return fmt.Errorf("sqlstore: lock audit tree guard: %w", err)
		}
		fn := canonicalGuardDefinition().Function
		if _, err := tx.ExecContext(ctx, fenceSharedFunctionStatement(fn.Schema, fn.Name)); err != nil {
			return fmt.Errorf("sqlstore: fence audit tree guard function: %w", err)
		}
		if err := verifyAuditTreeGuard(ctx, tx, dia, true); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, auditTreeEnableAlwaysTriggerSQL); err != nil {
			return fmt.Errorf("sqlstore: enable audit tree guard ALWAYS: %w", err)
		}
		return verifyAuditTreeGuard(ctx, tx, dia, false)
	}}
}

func verifyAuditTreeGuard(ctx context.Context, q rowQuerier, dia dialect.Dialect, allowLegacyOrigin bool) error {
	if dia.Name() != store.EnginePostgres {
		return nil
	}
	key := guardKey{Schema: dialect.EngineSchema, Relation: dialect.AuditTreeTable, Trigger: dialect.AuditTreeTable + guardTriggerSuffix}
	row, err := projectGuardCatalogRow(ctx, q, key)
	if err != nil {
		return fmt.Errorf("sqlstore: read audit tree guard: %w", err)
	}
	if ok, diff := row.matchesCanonical(guardSpec{Key: key, Definition: canonicalGuardDefinition()}); !ok {
		return fmt.Errorf("sqlstore: audit tree guard is not canonical: %s", strings.Join(diff, "; "))
	}
	if row.EnableState != guardStateAlways && (!allowLegacyOrigin || row.EnableState != guardStateOrigin) {
		return fmt.Errorf("sqlstore: audit tree guard state is %q, want ALWAYS", row.EnableState)
	}
	return nil
}

// coreWorkspaceTreeMigration adds the workspace parent and materialized path:
// two nullable columns and their indexes. It rewrites no row; a workspace written
// before v25 is a root whose path is set when it first gains a child or moves
// (workspace_tree.go). It is a no-op where the columns already exist, and it
// refuses a missing workspace relation rather than create a stub of it.
func coreWorkspaceTreeMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreWorkspaceTreeMigrationVersion, Name: "workspace_tree", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, workspaceDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", workspaceDescriptor.Table, err)
		}
		if !have["slug"] {
			return fmt.Errorf("%q is absent or lacks its slug: refusing to record v%d", workspaceDescriptor.Table, coreWorkspaceTreeMigrationVersion)
		}
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{workspaceTreeV25()})
	}}
}

// workspaceTreeColumns are the workspace columns v25 owns. v2 and v21 render the
// relation without them, so their historical statements do not change.
var workspaceTreeColumns = []string{"parent_id", "path"}

func beforeWorkspaceTree(d model.EntityDescriptor) model.EntityDescriptor {
	if d.Kind != workspaceDescriptor.Kind {
		return d
	}
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool {
		return slices.Contains(workspaceTreeColumns, f.Name)
	})
	return d
}

// workspaceTreeV25 is v25's frozen input: the workspace relation with only the
// columns v25 owns. A later workspace column needs a later migration.
func workspaceTreeV25() model.EntityDescriptor {
	d := workspaceDescriptor
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool {
		return !slices.Contains(workspaceTreeColumns, f.Name)
	})
	d.Indexes = nil
	return d
}

// coreUserGroupWorkspaceMigration adds the optional workspace place of a user
// group: one nullable column and its index. It rewrites no row; every group
// written before v27 stays tenant-wide. It is a no-op where the column already
// exists, and it refuses a missing user_groups relation rather than create a
// stub of it.
func coreUserGroupWorkspaceMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreUserGroupWorkspaceVersion, Name: "user_group_workspace", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, userGroupDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", userGroupDescriptor.Table, err)
		}
		if !have["display_name"] {
			return fmt.Errorf("%q is absent or lacks its display_name: refusing to record v%d", userGroupDescriptor.Table, coreUserGroupWorkspaceVersion)
		}
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{userGroupWorkspaceV27()})
	}}
}

// userGroupWorkspaceColumns are the user_groups columns v27 owns. v2 and v21
// render the relation without them, so their historical statements do not change.
var userGroupWorkspaceColumns = []string{"workspace_id"}

func beforeUserGroupWorkspace(d model.EntityDescriptor) model.EntityDescriptor {
	if d.Kind != userGroupDescriptor.Kind {
		return d
	}
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool {
		return slices.Contains(userGroupWorkspaceColumns, f.Name)
	})
	return d
}

// userGroupWorkspaceV27 is v27's frozen input: the user_groups relation with
// only the columns v27 owns. A later user_groups column needs a later migration.
func userGroupWorkspaceV27() model.EntityDescriptor {
	d := userGroupDescriptor
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool {
		return !slices.Contains(userGroupWorkspaceColumns, f.Name)
	})
	d.Indexes = nil
	return d
}

// coreAuthSessionInventoryMigration adds observed-use metadata without
// inventing any history. Existing rows keep NULL kind and last-used values.
func coreAuthSessionInventoryMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreAuthSessionInventoryVersion, Name: "auth_session_inventory", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, authSessionDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", authSessionDescriptor.Table, err)
		}
		if !have["selector"] {
			return fmt.Errorf("%q is absent or lacks its selector: refusing to record v%d", authSessionDescriptor.Table, coreAuthSessionInventoryVersion)
		}
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{authSessionInventoryV28()})
	}}
}

// authSessionInventoryV28 is the migration's frozen input: only the columns v28
// owns. Any later auth-session field needs another numbered migration.
func authSessionInventoryV28() model.EntityDescriptor {
	d := authSessionDescriptorV28
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool {
		return f.Name != "last_used_at" && f.Name != "client_kind" && f.Name != "device_name" && f.Name != "pairing_source_id"
	})
	d.Indexes = nil
	return d
}

func authSessionIDPSessionV30() model.EntityDescriptor {
	d := authSessionDescriptorV30
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool { return f.Name != "idp_session" })
	d.Indexes = nil
	return d
}

// coreAuthSessionIDPSessionMigration adds the identity provider session a
// back-channel logout names. Existing rows keep NULL: they came from no named
// IdP session, so only a subject-wide logout reaches them.
func coreAuthSessionIDPSessionMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreAuthSessionIDPSessionVersion, Name: "auth_session_idp_session", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, authSessionDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", authSessionDescriptor.Table, err)
		}
		if !have["selector"] {
			return fmt.Errorf("%q is absent or lacks its selector: refusing to record v%d", authSessionDescriptor.Table, coreAuthSessionIDPSessionVersion)
		}
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{authSessionIDPSessionV30()})
	}}
}

func userPasswordChangeV31() model.EntityDescriptor {
	d := userDescriptorV31
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool { return f.Name != "password_change_required" })
	d.Indexes = nil
	return d
}

// coreUserPasswordChangeMigration adds the mark an administrator-typed password
// leaves on its account. Existing rows keep NULL, read as false: no account
// signed in before it is asked to change a password it already holds.
func coreUserPasswordChangeMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreUserPasswordChangeVersion, Name: "user_password_change_required", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, userDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", userDescriptor.Table, err)
		}
		if !have["password_hash"] {
			return fmt.Errorf("%q is absent or lacks its password hash: refusing to record v%d", userDescriptor.Table, coreUserPasswordChangeVersion)
		}
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{userPasswordChangeV31()})
	}}
}

// signInProvenanceV39 is v39's frozen input: the users and api_tokens relations with
// only the columns v39 owns.
func signInProvenanceV39() []model.EntityDescriptor {
	users, tokens := userDescriptorV39, apiTokenDescriptorV39
	users.Fields = slices.DeleteFunc(slices.Clone(users.Fields), func(f model.FieldSpec) bool {
		return f.Name != "address_unconfirmed" && f.Name != "sso_link_unconfirmed"
	})
	tokens.Fields = slices.DeleteFunc(slices.Clone(tokens.Fields), func(f model.FieldSpec) bool { return f.Name != "step_up_owed" })
	users.Indexes, tokens.Indexes = nil, nil
	return []model.EntityDescriptor{users, tokens}
}

// coreSignInProvenanceMigration adds where a way in came from: on a user, that an
// administrator changed the address and that the identity provider link rests on such
// an address; on an API token, that its person still owed the step-up when they
// obtained it. Existing rows keep NULL, read as false: every address, link and token
// from before it works as it did.
func coreSignInProvenanceMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreSignInProvenanceVersion, Name: "sign_in_provenance", Exec: func(ctx context.Context, tx *sql.Tx) error {
		for table, column := range map[string]string{userDescriptor.Table: "password_hash", apiTokenDescriptor.Table: "secret_hash"} {
			have, err := dia.TableColumns(ctx, tx, table)
			if err != nil {
				return fmt.Errorf("introspect %q: %w", table, err)
			}
			if !have[column] {
				return fmt.Errorf("%q is absent or lacks its %s: refusing to record v%d", table, column, coreSignInProvenanceVersion)
			}
		}
		return reconcileColumnsTx(ctx, tx, dia, signInProvenanceV39())
	}}
}

func webauthnRPIDV32() model.EntityDescriptor {
	d := webauthnCredentialDescriptorV32
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool { return f.Name != "rp_id" })
	d.Indexes = nil
	return d
}

// coreWebAuthnRPIDMigration adds the relying-party id at which a passkey last
// completed a ceremony. Existing rows keep NULL: a passkey from before it is not
// known to work at any address until it completes a ceremony again, so the
// unsaved step-up default never asks for one (core/auth AdminChangeStepUp).
func coreWebAuthnRPIDMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreWebAuthnRPIDVersion, Name: "webauthn_credential_rp_id", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, webauthnCredentialDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", webauthnCredentialDescriptor.Table, err)
		}
		if !have["credential_id"] {
			return fmt.Errorf("%q is absent or lacks its credential id: refusing to record v%d", webauthnCredentialDescriptor.Table, coreWebAuthnRPIDVersion)
		}
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{webauthnRPIDV32()})
	}}
}

func secretLastUseV34() model.EntityDescriptor {
	d := secretEntryDescriptorV34
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f model.FieldSpec) bool { return !strings.HasPrefix(f.Name, "last_used_") })
	d.Indexes = nil
	return d
}

// coreSecretLastUseMigration adds a secret's last recorded use: when, the kind of
// use, the person and the session. Existing rows keep NULL: a use from before it was
// kept only in the engine's memory and is not known.
func coreSecretLastUseMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreSecretLastUseVersion, Name: "secret_entry_last_use", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, secretEntryDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", secretEntryDescriptor.Table, err)
		}
		if !have["value_sealed"] {
			return fmt.Errorf("%q is absent or lacks its sealed value: refusing to record v%d", secretEntryDescriptor.Table, coreSecretLastUseVersion)
		}
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{secretLastUseV34()})
	}}
}

// coreSecretUseTallyMigration creates the per-consumer secret use tally whole: the
// table, its indexes and its tenant isolation guard, rendered by the same statements a
// fresh database runs, in this migration's one transaction with its tracking row. A
// database that already holds the relation keeps it and its rows; reconcileColumnsTx then
// adds only an absent nullable column or index. v21 adopted the boot reconcile once, so a
// relation added to the catalog after it reaches an existing database only through a
// version of its own, never through v21's input.
func coreSecretUseTallyMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreSecretUseTallyVersion, Name: "secret_use_tally", Exec: func(ctx context.Context, tx *sql.Tx) error {
		return reconcileColumnsTx(ctx, tx, dia, []model.EntityDescriptor{secretUseTallyDescriptor})
	}}
}

// coreAuditActionTimeIndexMigration adds the (tenant_id, action, occurred_at, seq)
// index on audit_events so action-scoped time-range reads seek directly without
// walking the tenant's ledger from sequence 0.
func coreAuditActionTimeIndexMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreAuditActionTimeIndexVersion, Name: "audit_action_occurred_index", Stmts: []string{
		"CREATE INDEX IF NOT EXISTS " + dialect.AuditEventsTable + "_action_occurred_idx ON " + dialect.AuditEventsTable + "(tenant_id, action, occurred_at, seq)",
	}}
}

// coreAgentExternalIDIndexMigration adds the non-unique (tenant_id, external_id)
// index on agents so external_id uniqueness checks and fail-closed fan-out lookups
// seek directly without scanning the tenant's agent rows or breaking upgrades that
// carry pre-1.0.6 duplicate external_id rows.
func coreAgentExternalIDIndexMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreAgentExternalIDIndexVersion, Name: "agents_external_id_index", Stmts: []string{
		"CREATE INDEX IF NOT EXISTS " + agentDescriptor.Table + "_external_id_idx ON " + agentDescriptor.Table + "(tenant_id, external_id)",
	}}
}

func groupDerivedTokenRoleStmts() (string, string) {
	alter := "ALTER TABLE api_tokens ADD COLUMN group_derived_role BOOLEAN NOT NULL DEFAULT FALSE"
	backfill := `UPDATE api_tokens SET group_derived_role = TRUE
			WHERE (purpose IS NULL OR purpose = '') AND is_superadmin = FALSE
			AND EXISTS (
				SELECT 1 FROM memberships m
				JOIN user_group_members gm ON gm.user_id = api_tokens.user_id
				JOIN user_groups g ON g.id = gm.group_id AND g.target_tenant_id = api_tokens.bound_tenant_id
				WHERE m.user_id = api_tokens.user_id AND m.target_tenant_id = api_tokens.bound_tenant_id
				AND CASE m.role WHEN 'viewer' THEN 1 WHEN 'editor' THEN 2 WHEN 'admin' THEN 3 WHEN 'owner' THEN 4 ELSE 0 END
					< CASE api_tokens.role WHEN 'viewer' THEN 1 WHEN 'editor' THEN 2 WHEN 'admin' THEN 3 WHEN 'owner' THEN 4 ELSE 0 END
				AND CASE g.mapped_role WHEN 'viewer' THEN 1 WHEN 'editor' THEN 2 WHEN 'admin' THEN 3 WHEN 'owner' THEN 4 ELSE 0 END
					>= CASE api_tokens.role WHEN 'viewer' THEN 1 WHEN 'editor' THEN 2 WHEN 'admin' THEN 3 WHEN 'owner' THEN 4 ELSE 0 END
			)`
	return alter, backfill
}

// v29 adds issue-time token-role provenance and backfills only legacy rows
// whose current roster proves a group elevation; every other row stays direct.
func coreGroupDerivedTokenRoleMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreGroupDerivedTokenRoleVersion, Name: "api_token_group_derived_role", Exec: func(ctx context.Context, tx *sql.Tx) error {
		have, err := dia.TableColumns(ctx, tx, apiTokenDescriptor.Table)
		if err != nil {
			return fmt.Errorf("introspect %q: %w", apiTokenDescriptor.Table, err)
		}
		if !have["role"] {
			return fmt.Errorf("%q is absent or lacks its role: refusing to record v%d", apiTokenDescriptor.Table, coreGroupDerivedTokenRoleVersion)
		}
		alter, backfill := groupDerivedTokenRoleStmts()
		if !have["group_derived_role"] {
			if _, err := tx.ExecContext(ctx, alter); err != nil {
				return fmt.Errorf("add %q.group_derived_role: %w", apiTokenDescriptor.Table, err)
			}
		}
		// Backfill only rows whose current roster proves a group elevation: the
		// token outranks its owner's direct role and a current group in the same
		// tenant maps at least the token's role. Every other legacy row stays direct.
		if err := dia.BindTenant(ctx, tx, model.SystemTenantID); err != nil {
			return fmt.Errorf("bind auth partition: %w", err)
		}
		if _, err := tx.ExecContext(ctx, backfill); err != nil {
			return fmt.Errorf("backfill %q.group_derived_role: %w", apiTokenDescriptor.Table, err)
		}
		return nil
	}}
}

func reconcileVersionedDirectoryGuards(ctx context.Context, tx *sql.Tx, dia dialect.Dialect, state directoryWriterControlState) error {
	return migrate.ReconcileTx(ctx, tx, dia, "schema_migrations_directory_guards", []migrate.Migration{{
		Version: 1, Name: "directory_writer_guards", Exec: func(ctx context.Context, tx *sql.Tx) error {
			switch dia.Name() {
			case store.EngineSQLite:
				return reconcileSQLiteDirectoryWriterGuards(ctx, tx, dia, state)
			case store.EnginePostgres:
				return reconcilePostgresDirectoryWriterGuards(ctx, tx, state)
			default:
				return fmt.Errorf("sqlstore: directory writer reconcile: unsupported engine %q", dia.Name())
			}
		},
	}})
}

// Adoption remains frozen in v21. Reassert reservations on every boot so a
// missing index cannot admit another account with an already-reserved identity.
func reconcileVersionedOSAccountReservations(ctx context.Context, db dialect.Execer, dia dialect.Dialect) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // commit below owns success
	if err := migrate.ReconcileTx(ctx, tx, dia, "schema_migrations_os_account_guards", []migrate.Migration{{
		Version: 1, Name: "os_account_reservations", Stmts: osAccountReservationStmts(),
	}}); err != nil {
		return err
	}
	return tx.Commit()
}

// Keep v23's adoption immutable while restoring the published per-boot repair
// of PostgreSQL's audit blind length constraint. SQLite cannot add this CHECK
// to an existing ledger without rebuilding it, so its posture stays unchanged.
func reconcileVersionedAuditBlindGuards(ctx context.Context, db dialect.Execer, dia dialect.Dialect) error {
	if dia.Name() != store.EnginePostgres {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // commit below owns success
	if err := migrate.ReconcileTx(ctx, tx, dia, "schema_migrations_audit_blind_guards", []migrate.Migration{{
		Version: 1, Name: "audit_blind_length", Exec: func(ctx context.Context, tx *sql.Tx) error {
			return reconcileAuditBlindGuards(ctx, tx, dia)
		},
	}}); err != nil {
		return err
	}
	return tx.Commit()
}

// Freeze the adoption input independently of the current catalog. New tables
// and columns need a later migration; v21 must render the same deployed schema.
func coreDescriptorsV21() []model.EntityDescriptor {
	ds := []model.EntityDescriptor{
		orgDescriptor, agentDescriptor, sessionDescriptor, providerDescriptor,
		modelDescriptor, mcpServerDescriptor, skillDescriptor, toolDescriptor,
		resourceDescriptor, identityDescriptor, policyDescriptor, costDescriptor,
		evalDescriptor, findingDescriptor, healthDescriptor, deploymentDescriptor,
		accessEdgeDescriptor, evidenceOpDescriptor,
	}
	ds = append(ds, accessEvidenceDescriptors()...)
	ds = append(ds, directoryDescriptors()...)
	ds = append(ds, authorizationEpochDescriptor)
	ds = append(ds, lineageDescriptors()...)
	ds = append(ds, userAuthorityDescriptor)
	for _, d := range scopingDescriptors() {
		ds = append(ds, beforeWorkspaceTree(d))
	}
	for _, d := range authDescriptors() {
		// v35 owns the secret use tally and v38 the refusal tally: v21 renders the
		// relations it adopted.
		if secretUseTallyRelation(d.Kind) || refusalTallyRelation(d.Kind) {
			continue
		}
		ds = append(ds, beforeUserGroupWorkspace(d))
	}
	return ds
}
