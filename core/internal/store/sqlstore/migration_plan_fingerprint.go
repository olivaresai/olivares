// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// migrationFingerprint is what a database is told by one migration: its version, name, phase,
// whether it runs outside a transaction, its statements and its down statements as the dialect
// renders them, and whether it carries a Before, Exec or After callback.
func migrationFingerprint(m migrate.Migration) string {
	h := sha256.New()
	fmt.Fprintf(h, "version=%d\nname=%q\nphase=%d\nnontransactional=%t\n", m.Version, m.Name, int(m.Phase), m.NonTransactional)
	for _, stmt := range m.Stmts {
		fmt.Fprintf(h, "stmt=%q\n", stmt)
	}
	for _, stmt := range m.DownStmts {
		fmt.Fprintf(h, "down=%q\n", stmt)
	}
	fmt.Fprintf(h, "callbacks before=%t exec=%t after=%t\n", m.Before != nil, m.Exec != nil, m.After != nil)
	return hex.EncodeToString(h.Sum(nil))
}

func hashParts(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		fmt.Fprintf(h, "%q\n", part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func reconcileDescriptorContractStmts(dia dialect.Dialect, descs []model.EntityDescriptor) []string {
	var out []string
	for _, d := range descs {
		out = append(out, dia.CreateTableStmts(d)...)
		for _, f := range d.Fields {
			if f.Nullable {
				out = append(out, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", d.Table, f.Name, dia.ColumnType(f.Kind, true)))
			}
		}
		out = append(out, reconcileIndexStmts(d)...)
	}
	return out
}

func hashLineageObjects(objects []lineageSQLObject, extra ...string) string {
	var parts []string
	for _, obj := range objects {
		parts = append(parts, obj.table, obj.name, obj.statement, obj.body, obj.config, obj.arguments, obj.result)
	}
	parts = append(parts, extra...)
	return hashParts(parts...)
}

func coreCallbackContracts(dia dialect.Dialect) (map[int]string, error) {
	contracts := make(map[int]string)

	// v6: guard control plane relations, guards and permitted predecessors.
	v6 := append([]string{}, dia.GuardControlPlaneStmts()...)
	v6 = append(v6, guardPermittedPredecessors()...)
	contracts[guardControlPlaneVersion] = hashParts(v6...)

	// v7: directory epoch relations rendered from directoryDescriptors.
	var v7 []string
	for _, d := range directoryDescriptors() {
		v7 = append(v7, dia.CreateTableStmts(d)...)
	}
	contracts[coreDirectoryMigrationVersion] = hashParts(v7...)

	// v8: lineage epoch relations, control relation and singleton seed.
	var v8 []string
	for _, d := range lineageDescriptors() {
		v8 = append(v8, dia.CreateTableStmts(d)...)
	}
	for _, obj := range lineageControlDDL(dia) {
		v8 = append(v8, obj.name, obj.statement)
	}
	v8 = append(v8, "INSERT INTO "+directoryWriterRelation(dia, lineageControlTable)+"(singleton) VALUES (1)")
	contracts[coreLineageMigrationVersion] = hashParts(v8...)

	// v9: access-evidence relations rendered from accessEvidenceDescriptors.
	var v9 []string
	for _, d := range accessEvidenceDescriptors() {
		v9 = append(v9, dia.CreateTableStmts(d)...)
	}
	contracts[coreAccessEvidenceMigrationVersion] = hashParts(v9...)

	// v10: user authority control replacement, guard upgrade and H relation.
	var v10 []string
	v10 = append(v10, legacyDirectoryWriterSourceTables...)
	v10 = append(v10, string(coverageProtocolLegacy))
	if dia.Name() == store.EngineSQLite {
		for _, spec := range sqliteDirectoryWriterGuardSpecsFor(legacyDirectoryWriterSourceTables, legacySQLiteDirectoryWriterGuardBody) {
			v10 = append(v10, spec.Table, spec.Name, spec.Definition)
		}
		for _, spec := range sqliteDirectoryWriterGuardSpecs() {
			v10 = append(v10, spec.Table, spec.Name, spec.Definition)
		}
	} else {
		v10 = append(v10, postgresUserAuthorityWriterGuardBody())
	}
	v10 = append(v10, (userAuthorityControlDialect{dia}).DirectoryWriterControlStmts()...)
	v10 = append(v10, dia.CreateTableStmts(userAuthorityDescriptor)...)
	contracts[coreUserAuthorityMigrationVersion] = hashParts(v10...)

	// v11: evidence settlement vocabulary transition (6-word to 7-word journal).
	var v11 []string
	v11 = append(v11, dia.CreateTableStmts(evidenceDescriptorWith(evidenceOpStateWords6, ""))...)
	v11 = append(v11, dia.CreateTableStmts(evidenceOpDescriptor)...)
	contracts[coreEvidenceRefusedMigrationVersion] = hashParts(v11...)

	// v13: login capability observation relation, birth revoke and split ACLs.
	var v13 []string
	v13 = append(v13, dia.LoginCapabilityControlStmts()...)
	v13 = append(v13, loginCapabilityUpdatableColumns...)
	if dia.Name() == store.EnginePostgres {
		v13 = append(v13, loginCapabilityBirthRevokeStmt)
		v13 = append(v13, loginCapabilitySplitACLStmts("app")...)
	}
	contracts[coreLoginCapabilityMigrationVersion] = hashParts(v13...)

	// v19: finops custody control relations and split ACLs.
	var v19 []string
	v19 = append(v19, dia.FinOpsCustodyControlStmts()...)
	if dia.Name() == store.EnginePostgres {
		v19 = append(v19, finOpsCustodySplitACLStmts("app")...)
	}
	contracts[coreFinOpsCustodyControlMigrationVersion] = hashParts(v19...)

	// v21: frozen descriptor adoption plus OS account unique reservations.
	v21 := reconcileDescriptorContractStmts(dia, coreDescriptorsV21())
	v21 = append(v21, osAccountReservationStmts()...)
	contracts[21] = hashParts(v21...)

	// v22: federation alias data convergence bound to SystemTenantID.
	v22 := append([]string{string(model.SystemTenantID)}, federationAliasDataStmts()...)
	contracts[22] = hashParts(v22...)

	// v23: audit meta_blind nullable column, blinding state table/seed and Postgres length guard.
	v23 := []string{
		fmt.Sprintf("ALTER TABLE %s ADD COLUMN meta_blind %s", dialect.AuditEventsTable, dia.ColumnType(model.KindBytes, true)),
		fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (id INTEGER PRIMARY KEY, default_blinded INTEGER NOT NULL, actuated INTEGER NOT NULL)", dialect.AuditBlindingStateTable),
		dia.Rebind(fmt.Sprintf("INSERT INTO %s (id, default_blinded, actuated) VALUES (1, ?, 0) ON CONFLICT (id) DO NOTHING", dialect.AuditBlindingStateTable)),
	}
	if dia.Name() == store.EnginePostgres {
		add, val := auditBlindGuardStmts()
		v23 = append(v23, add, val)
	}
	contracts[coreAuditSchemaMigrationVersion] = hashParts(v23...)

	// v24: append-only RFC 6962 audit Merkle tree relation.
	contracts[coreAuditTreeMigrationVersion] = hashParts(dia.AuditTreeStmts()...)

	// v25: workspace tree parent_id and path columns + indexes.
	contracts[coreWorkspaceTreeMigrationVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{workspaceTreeV25()})...)

	// v26: audit_tree guard ALWAYS transition on Postgres.
	var v26 []string
	if dia.Name() == store.EnginePostgres {
		fn := canonicalGuardDefinition().Function
		v26 = append(v26,
			"LOCK TABLE ONLY public.audit_tree IN ROW EXCLUSIVE MODE",
			fenceSharedFunctionStatement(fn.Schema, fn.Name),
			auditTreeEnableAlwaysTriggerSQL,
		)
	} else {
		v26 = append(v26, "sqlite:noop")
	}
	contracts[coreAuditTreeGuardMigrationVersion] = hashParts(v26...)

	// v27: user_groups optional workspace_id column + index.
	contracts[coreUserGroupWorkspaceVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{userGroupWorkspaceV27()})...)

	// v28: auth_sessions observed-use inventory columns.
	contracts[coreAuthSessionInventoryVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{authSessionInventoryV28()})...)

	// v29: api_tokens group_derived_role column and backfill.
	alter29, backfill29 := groupDerivedTokenRoleStmts()
	contracts[coreGroupDerivedTokenRoleVersion] = hashParts(string(model.SystemTenantID), alter29, backfill29)

	// v30: auth_sessions idp_session column.
	contracts[coreAuthSessionIDPSessionVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{authSessionIDPSessionV30()})...)

	// v31: users password_change_required column.
	contracts[coreUserPasswordChangeVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{userPasswordChangeV31()})...)

	// v32: webauthn_credentials rp_id column.
	contracts[coreWebAuthnRPIDVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{webauthnRPIDV32()})...)

	// v33: MCP server reach explicit upgrade mark.
	sampleIn := `{"` + mcpReachRosterKey + `":"{\"servers\":[{\"id\":\"s1\"},{\"id\":\"s2\",\"targets\":[\"w1\"]}]}"}`
	marked, changed, err := markMCPRosterReach(sampleIn)
	if err != nil || !changed {
		return nil, fmt.Errorf("sqlstore: v33 callback contract probe failed (changed=%t, err=%v)", changed, err)
	}
	contracts[coreMCPReachMigrationVersion] = hashParts(
		string(model.SystemTenantID),
		mcpReachRosterTable,
		mcpReachRosterName,
		mcpReachRosterKind,
		mcpReachRosterKey,
		dia.Rebind("SELECT id, tenant, config FROM "+mcpReachRosterTable+" WHERE name = ? AND kind = ?"),
		dia.Rebind("UPDATE "+mcpReachRosterTable+" SET config = ? WHERE id = ?"),
		marked,
	)

	// v34: secret_entries last_used_* columns.
	contracts[coreSecretLastUseVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{secretLastUseV34()})...)

	// v35: per-consumer secret_use_tallies relation.
	contracts[coreSecretUseTallyVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{secretUseTallyDescriptor})...)

	// v37: recording frame release relation, its frame guard function and, on a split PostgreSQL topology, the
	// application role's revoke; an existing relation must have exactly these columns.
	v37 := append([]string{}, dia.RecordingFrameReleaseStmts()...)
	v37 = append(v37, recordingFrameReleaseColumns...)
	if dia.Name() == store.EnginePostgres {
		v37 = append(v37, recordingFrameReleaseAppRevokeStmt("app"))
	}
	contracts[coreRecordingFrameReleaseVersion] = hashParts(v37...)

	// v38: per-point, per-day refusal_tallies relation.
	contracts[coreRefusalTallyVersion] = hashParts(reconcileDescriptorContractStmts(dia, []model.EntityDescriptor{refusalTallyDescriptor})...)

	// v39: users address_unconfirmed and sso_link_unconfirmed, api_tokens step_up_owed columns.
	contracts[coreSignInProvenanceVersion] = hashParts(reconcileDescriptorContractStmts(dia, signInProvenanceV39())...)

	return contracts, nil
}

func coreAuxiliaryRunnerFingerprints(dia dialect.Dialect) map[string]string {
	out := make(map[string]string)

	out["runner/schema_migrations_rollout/1"] = migrationFingerprint(migrate.Migration{
		Version: 1, Name: "rollout_tables",
		Stmts: []string{rolloutStateDDL, rolloutTransitionDDL, rolloutClassificationDDL},
	})

	rolloutTables := []string{
		dialect.ControlRolloutTransitionTable,
		dialect.ControlRolloutClassificationTable,
	}
	if dia.Name() == store.EnginePostgres {
		rolloutTables = append(rolloutTables, dialect.ControlAppendOnlyScopeTable)
	}
	var rolloutGuardStmts []string
	for _, table := range rolloutTables {
		rolloutGuardStmts = append(rolloutGuardStmts, dia.AppendOnlyGuardStmts(table)...)
	}
	out["runner/schema_migrations_rollout_guards/1"] = migrationFingerprint(migrate.Migration{
		Version: 1, Name: "rollout_evidence_guards", Stmts: rolloutGuardStmts,
	})

	var dirParts []string
	if dia.Name() == store.EngineSQLite {
		for _, spec := range sqliteDirectoryWriterGuardSpecs() {
			dirParts = append(dirParts, spec.Table, spec.Name, spec.Definition)
		}
	} else {
		dirParts = append(dirParts, directoryWriterSourceTables...)
		dirParts = append(dirParts, postgresDirectoryWriterGuardBody)
	}
	out["runner/schema_migrations_directory_guards/1"] = hashParts(dirParts...)

	out["runner/schema_migrations_os_account_guards/1"] = migrationFingerprint(migrate.Migration{
		Version: 1, Name: "os_account_reservations", Stmts: osAccountReservationStmts(),
	})

	out["runner/schema_migrations_lineage_guards/1"] = hashLineageObjects(lineageGuardObjects(dia))
	out["runner/schema_migrations_lineage_guards/2"] = hashLineageObjects(lineageWorkspaceTreeGuardObjects(dia))
	var extraLineage3 []string
	if dia.Name() == store.EnginePostgres {
		extraLineage3 = append(extraLineage3, alterUserAuthorityLockPath)
	}
	out["runner/schema_migrations_lineage_guards/3"] = hashLineageObjects(lineageDefinerPathGuardObjects(dia), extraLineage3...)

	if dia.Name() == store.EnginePostgres {
		out["runner/schema_migrations_appendonly_scope/1"] = migrationFingerprint(migrate.Migration{
			Version: 1, Name: "appendonly_scope", Stmts: []string{appendOnlyScopeDDL},
		})
		out["runner/schema_migrations_leader/1"] = migrationFingerprint(migrate.Migration{
			Version: 1, Name: "leader_epoch", Stmts: []string{leaderEpochDDL()},
		})
		add, val := auditBlindGuardStmts()
		out["runner/schema_migrations_audit_blind_guards/1"] = hashParts(add, val)
	}

	return out
}

// RenderedMigrationPlan returns deterministic SHA-256 fingerprints for every registered
// core migration, its rendered SQL, its declared callback contract and every auxiliary
// migration runner in sqlstore for engine. Any callback-bearing migration without an
// explicit contract entry fails closed with an error.
func RenderedMigrationPlan(engine store.Engine) (map[string]string, error) {
	dia, ok := dialect.New(engine)
	if !ok {
		return nil, fmt.Errorf("sqlstore: %s dialect unavailable", engine)
	}
	plan := buildCoreMigrationPlan(dia, coreDescriptors(), nil, nil, guardEditionGraph{}, accessEvidenceBootPlan{}, evidenceStateCalibration{})
	out := make(map[string]string, len(plan)*2+12)
	for _, m := range plan {
		key := fmt.Sprintf("core/%d", m.Version)
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("sqlstore: %s: version %d appears twice in the plan", engine, m.Version)
		}
		out[key] = migrationFingerprint(m)
	}

	h := sha256.New()
	for _, d := range coreDescriptorsV21() {
		for _, stmt := range dia.CreateTableStmts(d) {
			fmt.Fprintf(h, "stmt=%q\n", stmt)
		}
	}
	out["core/21:input"] = hex.EncodeToString(h.Sum(nil))

	contracts, err := coreCallbackContracts(dia)
	if err != nil {
		return nil, err
	}
	seenCallbacks := make(map[int]bool, len(contracts))
	for _, m := range plan {
		hasCallback := m.Version == guardControlPlaneVersion || m.Before != nil || m.Exec != nil || m.After != nil
		contract, declared := contracts[m.Version]
		if hasCallback && (!declared || contract == "") {
			return nil, fmt.Errorf("sqlstore: undeclared callback contract for core/%d (%s)", m.Version, m.Name)
		}
		if !hasCallback && declared {
			return nil, fmt.Errorf("sqlstore: callback contract declared for non-callback migration core/%d", m.Version)
		}
		if hasCallback {
			seenCallbacks[m.Version] = true
			out[fmt.Sprintf("core/%d:contract", m.Version)] = contract
		}
	}
	for v := range contracts {
		if !seenCallbacks[v] {
			return nil, fmt.Errorf("sqlstore: orphan callback contract for unregistered core/%d", v)
		}
	}

	for key, digest := range coreAuxiliaryRunnerFingerprints(dia) {
		out[key] = digest
	}
	return out, nil
}

// RenderedModuleMigrationPlans returns the sorted list of module namespaces that
// registered migration filesystems and deterministic SHA-256 fingerprints for all
// module file migrations and schema-trigger transitions on engine.
func RenderedModuleMigrationPlans(
	engine store.Engine,
	register func(store.ExtensionRegistry) error,
) ([]string, map[string]string, error) {
	dia, ok := dialect.New(engine)
	if !ok {
		return nil, nil, fmt.Errorf("sqlstore: %s dialect unavailable", engine)
	}
	reg := newRegistry()
	for _, d := range coreDescriptors() {
		if err := reg.registerCore(d); err != nil {
			return nil, nil, err
		}
	}
	if err := reg.declareAuthPartitionReaders(); err != nil {
		return nil, nil, err
	}
	if err := reg.registerCoreUserAuthorityInvariants(); err != nil {
		return nil, nil, err
	}
	if register != nil {
		if err := register(reg); err != nil {
			return nil, nil, err
		}
	}
	if err := reg.validateRolloutControls(); err != nil {
		return nil, nil, err
	}
	if err := reg.validateWorkspaceInitializers(); err != nil {
		return nil, nil, err
	}
	if err := reg.validateRetainedDescriptors(); err != nil {
		return nil, nil, err
	}
	reg.closed = true

	plans, err := prepareModuleFileMigrations(dia, engine, reg)
	if err != nil {
		return nil, nil, err
	}
	migNamespaces := make([]string, 0, len(reg.modMig))
	for _, mm := range reg.modMig {
		migNamespaces = append(migNamespaces, mm.namespace)
	}
	sort.Strings(migNamespaces)

	out := make(map[string]string)
	for _, plan := range plans {
		for _, m := range plan.migrations {
			key := fmt.Sprintf("module/%s/%d", plan.namespace, m.Version)
			if _, dup := out[key]; dup {
				return nil, nil, fmt.Errorf("sqlstore: duplicate module migration %s on %s", key, engine)
			}
			out[key] = migrationFingerprint(m)
		}
	}
	for ns, inv := range reg.invariants {
		if ns == coreSchemaInvariantNamespace {
			continue
		}
		for _, trigger := range inv.byEngine[engine] {
			for i, tr := range trigger.Transitions {
				next := trigger.DefinitionSHA256
				if i+1 < len(trigger.Transitions) {
					next = trigger.Transitions[i+1].PreviousDefinitionSHA256
				}
				var prevFn, nextFn string
				if tr.PostgresFunctionIdentity != nil {
					prevFn = tr.PostgresFunctionIdentity.PreviousName
					nextFn = tr.PostgresFunctionIdentity.NextName
				}
				key := fmt.Sprintf("module/%s/%d:transition:%s.%s", ns, tr.MigrationVersion, trigger.Table, trigger.Name)
				out[key] = hashParts(
					fmt.Sprintf("version=%d", tr.MigrationVersion),
					trigger.Table,
					trigger.Name,
					tr.PreviousDefinitionSHA256,
					next,
					prevFn,
					nextFn,
				)
			}
		}
	}
	return migNamespaces, out, nil
}
