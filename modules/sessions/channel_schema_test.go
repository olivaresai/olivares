// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestProtocolBindingStorageDeclarationsAreComplete(t *testing.T) {
	t.Parallel()

	reg := &workSchemaCaptureRegistry{}
	if err := New().registerProtocolBindingSchema(reg); err != nil {
		t.Fatalf("register protocol binding schema: %v", err)
	}
	retained := map[model.Kind]bool{
		protocolBindingSpecKind: false,
		protocolBindingKind:     false,
	}
	for _, descriptor := range reg.descriptors {
		if _, ok := retained[descriptor.Kind]; !ok {
			continue
		}
		if descriptor.AppendOnly || !descriptor.RetainOnTenantDrop {
			t.Errorf("descriptor %s append_only=%t retain_on_tenant_drop=%t", descriptor.Kind, descriptor.AppendOnly, descriptor.RetainOnTenantDrop)
		}
		retained[descriptor.Kind] = true
	}
	for kind, found := range retained {
		if !found {
			t.Errorf("descriptor %s was not registered", kind)
		}
	}

	want := map[store.Engine]map[string]string{
		store.EnginePostgres: {
			"sessions_communication_binding_spec_guard":     protocolBindingSpecTable,
			"sessions_communication_binding_guard":          protocolBindingTable,
			"sessions_communication_binding_spec_no_delete": protocolBindingSpecTable,
			"sessions_communication_binding_no_delete":      protocolBindingTable,
		},
		store.EngineSQLite: {
			"sessions_communication_binding_spec_guard_ins": protocolBindingSpecTable,
			"sessions_communication_binding_spec_guard_upd": protocolBindingSpecTable,
			"sessions_communication_binding_guard_ins":      protocolBindingTable,
			"sessions_communication_binding_guard_upd":      protocolBindingTable,
			"sessions_communication_binding_spec_no_delete": protocolBindingSpecTable,
			"sessions_communication_binding_no_delete":      protocolBindingTable,
		},
	}
	for engineName, invariants := range protocolBindingSchemaInvariants() {
		seen := make(map[string]bool, len(invariants))
		for _, invariant := range invariants {
			if invariant.Table != want[engineName][invariant.Name] {
				t.Errorf("%s invariant %s targets %s, want %s", engineName, invariant.Name, invariant.Table, want[engineName][invariant.Name])
			}
			if len(invariant.DefinitionSHA256) != sha256.Size*2 {
				t.Errorf("%s invariant %s has invalid digest %q", engineName, invariant.Name, invariant.DefinitionSHA256)
			}
			seen[invariant.Name] = true
		}
		if len(seen) != len(want[engineName]) {
			t.Errorf("%s invariant set = %v, want %v", engineName, seen, want[engineName])
		}
	}
}

func TestProtocolBindingStorageCatalogDigests(t *testing.T) {
	t.Parallel()

	names := map[store.Engine][]string{
		store.EngineSQLite: {
			"sessions_communication_binding_spec_guard_ins",
			"sessions_communication_binding_spec_guard_upd",
			"sessions_communication_binding_guard_ins",
			"sessions_communication_binding_guard_upd",
			"sessions_communication_binding_spec_no_delete",
			"sessions_communication_binding_no_delete",
		},
		store.EnginePostgres: {
			"sessions_communication_binding_spec_guard",
			"sessions_communication_binding_guard",
			"sessions_communication_binding_spec_no_delete",
			"sessions_communication_binding_no_delete",
		},
	}

	t.Run("sqlite", func(t *testing.T) {
		dsn := filepath.Join(t.TempDir(), "protocol-binding-catalog.db")
		st, err := engine.Open(context.Background(), store.Config{
			Engine: store.EngineSQLite, DSN: dsn, Debug: true,
		}, protocolBindingCatalogSchema)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		raw, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close() //nolint:errcheck
		for _, name := range names[store.EngineSQLite] {
			var definition string
			if err := raw.QueryRow(
				"SELECT sql FROM sqlite_schema WHERE type='trigger' AND name=?", name,
			).Scan(&definition); err != nil {
				t.Fatal(err)
			}
			protocolBindingAssertCatalogDigest(t, store.EngineSQLite, name, definition)
		}
	})

	if !enginetest.PostgresAvailable(t) {
		t.Logf("%s unset: PostgreSQL ProtocolBinding catalog not exercised", enginetest.EnvSuperuserDSN)
		return
	}
	t.Run("postgres", func(t *testing.T) {
		pg := enginetest.IsolatedPostgres(t)
		st, err := engine.Open(context.Background(), store.Config{
			Engine: store.EnginePostgres, DSN: pg.App, Debug: true,
		}, protocolBindingCatalogSchema)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		raw, err := sql.Open("pgx", pg.App)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close() //nolint:errcheck
		for _, name := range names[store.EnginePostgres] {
			var triggerDefinition, functionDefinition string
			if err := raw.QueryRow(`
SELECT pg_catalog.pg_get_triggerdef(t.oid, false), pg_catalog.pg_get_functiondef(t.tgfoid)
FROM pg_catalog.pg_trigger t
WHERE t.tgname = $1 AND NOT t.tgisinternal`, name).Scan(
				&triggerDefinition, &functionDefinition,
			); err != nil {
				t.Fatal(err)
			}
			definition := fmt.Sprintf(
				"trigger:%d:%sfunction:%d:%s",
				len(triggerDefinition), triggerDefinition,
				len(functionDefinition), functionDefinition,
			)
			protocolBindingAssertCatalogDigest(t, store.EnginePostgres, name, definition)
		}
	})
}

// TestChannelGrantAdministrationIndexPinsTheProjectedShape pins the
// administrative projection index to the exact column order the projection
// binds, in the SAME shape the read catalog's measured index already has, with
// can_admin where that one has can_read. Pinning both sides — the declared index
// and the columns the statement binds — is what stops one from drifting into
// measuring an index the product no longer declares.
func TestChannelGrantAdministrationIndexPinsTheProjectedShape(t *testing.T) {
	t.Parallel()
	reg := communicationCaptureSchema(t)
	descriptor := communicationDescriptor(t, reg, channelGrantKind)
	want := []string{
		"tenant_id", "workspace_id", "subject_kind", "subject_ref", "state", "can_admin", "channel_id", "expires_at",
	}
	found := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_administration")
	if found.Unique || !reflect.DeepEqual(found.Columns, want) {
		t.Fatalf("administration index = %+v, want non-unique %v", found, want)
	}
	projected := []string{
		model.ColTenantID, colWorkWorkspaceID, colCommSubjectKind, colCommSubjectRef,
		colCommState, colCommCanAdmin, colCommChannelID, colCommExpiresAt,
	}
	if !reflect.DeepEqual(projected, want) {
		t.Fatalf("projection columns %v differ from the index %v", projected, want)
	}
	// The read catalog's own index is untouched and still leads with can_read:
	// the administrative surface adds an index, it does not widen or reorder the
	// one whose plan and examined-row cost are measured on both engines.
	catalog := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_catalog")
	catalogWant := []string{
		"tenant_id", "workspace_id", "subject_kind", "subject_ref", "state", "can_read", "channel_id", "expires_at",
	}
	if catalog.Unique || !reflect.DeepEqual(catalog.Columns, catalogWant) {
		t.Fatalf("read catalog index changed: %+v, want non-unique %v", catalog, catalogWant)
	}
}

// TestChannelGrantHistoryIndexesPinTheKeysetShapes pins the two indexes the
// administrative sheet's keyset page binds. The `all` selection filters by
// Channel only and orders by id, so the id column has to come BEFORE the state
// column — the pre-existing sessions_channel_grant_channel index leads with
// state and cannot serve that shape as a range scan.
func TestChannelGrantHistoryIndexesPinTheKeysetShapes(t *testing.T) {
	t.Parallel()
	reg := communicationCaptureSchema(t)
	descriptor := communicationDescriptor(t, reg, channelGrantKind)

	history := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_history")
	wantHistory := []string{"tenant_id", "channel_id", "id", "state"}
	if history.Unique || !reflect.DeepEqual(history.Columns, wantHistory) {
		t.Fatalf("history index = %+v, want non-unique %v", history, wantHistory)
	}
	bound := []string{model.ColTenantID, colCommChannelID, model.ColID, colCommState}
	if !reflect.DeepEqual(bound, wantHistory) {
		t.Fatalf("history page columns %v differ from the index %v", bound, wantHistory)
	}

	subject := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_subject_history")
	wantSubject := []string{
		"tenant_id", "channel_id", "subject_kind", "subject_ref", "id", "state",
	}
	if subject.Unique || !reflect.DeepEqual(subject.Columns, wantSubject) {
		t.Fatalf("subject history index = %+v, want non-unique %v", subject, wantSubject)
	}
	boundSubject := []string{
		model.ColTenantID, colCommChannelID, colCommSubjectKind, colCommSubjectRef,
		model.ColID, colCommState,
	}
	if !reflect.DeepEqual(boundSubject, wantSubject) {
		t.Fatalf("subject page columns %v differ from the index %v", boundSubject, wantSubject)
	}

	// The pre-existing per-Channel index keeps its own shape: nothing here
	// degrades or reorders a declaration another read already depends on.
	channel := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_channel")
	if channel.Unique || !reflect.DeepEqual(channel.Columns,
		[]string{"tenant_id", "channel_id", "state", "id"}) {
		t.Fatalf("existing per-Channel index changed: %+v", channel)
	}
}

// TestChannelGrantAdministrationIndexesExistOnBothEngines proves the three
// indexes the administrative read model declares are actually CREATED by the
// product's own schema path on each engine, that their column order is the one
// the queries bind, and that the pre-existing catalog and per-Channel indexes
// survive untouched.
//
// It exercises whichever engines are configured and SAYS SO: an exit status of
// 0 with PostgreSQL unset proves SQLite only, which is why the skip is loud.
func TestChannelGrantAdministrationIndexesExistOnBothEngines(t *testing.T) {
	t.Parallel()
	backends := communicationSchemaBackends(t)
	engines := make([]string, 0, len(backends))
	for _, backend := range backends {
		engines = append(engines, backend.name)
	}
	t.Logf("K3_ADMIN_INDEX_ENGINES|%s", strings.Join(engines, ","))
	for _, backend := range backends {
		backend := backend
		t.Run(backend.name, func(t *testing.T) {
			if backend.engineName == store.EngineSQLite {
				backend.dsn = filepath.Join(t.TempDir(), "administration-indexes.db")
			}
			communicationOpenAndClose(t, backend.engineName, backend.dsn, New().RegisterSchema)
			definitions := communicationChannelGrantIndexDefinitions(t, backend)

			// Column order matters: the leading equality columns must precede the
			// keyset/projected column, or the statement stops being a range scan.
			want := map[string][]string{
				"sessions_channel_grant_administration": {
					"tenant_id", "workspace_id", "subject_kind", "subject_ref",
					"state", "can_admin", "channel_id", "expires_at",
				},
				"sessions_channel_grant_history": {"tenant_id", "channel_id", "id", "state"},
				"sessions_channel_grant_subject_history": {
					"tenant_id", "channel_id", "subject_kind", "subject_ref", "id", "state",
				},
				// Pre-existing, asserted so this increment cannot quietly reshape them.
				"sessions_channel_grant_catalog": {
					"tenant_id", "workspace_id", "subject_kind", "subject_ref",
					"state", "can_read", "channel_id", "expires_at",
				},
				"sessions_channel_grant_channel": {"tenant_id", "channel_id", "state", "id"},
			}
			for name, columns := range want {
				definition, created := definitions[name]
				if !created {
					t.Fatalf("%s: index %q was declared but the engine never created it (catalog: %v)",
						backend.name, name, definitions)
				}
				got := communicationIndexColumns(t, backend.name, name, definition)
				if !reflect.DeepEqual(got, columns) {
					t.Fatalf("%s: index %q binds %v, want %v (%s)",
						backend.name, name, got, columns, definition)
				}
			}
		})
	}
}

// TestChannelGrantCatalogIndexPinsTheMeasuredShape pins the ChannelGrant catalog
// index to the exact column order whose plan and examined-row cost are measured
// on both engines by the store's own fixture
// (core/internal/store/sqlstore, TestCatalogProjectionPlanAndWorkBothEngines over
// a mirrored `dpt_grant` relation). core cannot import this module, so the two
// sides pin the same literal: a change to either order fails one of the two
// tests instead of silently measuring an index the product no longer declares.
// The columns the projection binds are asserted against the same list, so the
// per-subject arm keeps every equality column ahead of the projected Channel ID.
func TestChannelGrantCatalogIndexPinsTheMeasuredShape(t *testing.T) {
	t.Parallel()
	reg := communicationCaptureSchema(t)
	descriptor := communicationDescriptor(t, reg, channelGrantKind)
	want := []string{
		"tenant_id", "workspace_id", "subject_kind", "subject_ref", "state", "can_read", "channel_id", "expires_at",
	}
	var found *model.IndexSpec
	for index := range descriptor.Indexes {
		if descriptor.Indexes[index].Name == "sessions_channel_grant_catalog" {
			found = &descriptor.Indexes[index]
		}
	}
	if found == nil {
		t.Fatalf("sessions_channel_grant_catalog is not declared on %s", channelGrantKind)
	}
	if found.Unique || !reflect.DeepEqual(found.Columns, want) {
		t.Fatalf("catalog index = %+v, want non-unique %v", *found, want)
	}
	// The projection's common equality columns, the alternative's equality
	// columns, the projected column and the expiry column are exactly the index
	// columns after the tenant and workspace lineage the store forces.
	projected := []string{
		model.ColTenantID, colWorkWorkspaceID, colCommSubjectKind, colCommSubjectRef,
		colCommState, colCommCanRead, colCommChannelID, colCommExpiresAt,
	}
	if !reflect.DeepEqual(projected, want) {
		t.Fatalf("projection columns %v differ from the index %v", projected, want)
	}
}

// TestChannelGrantSubjectGenerationIndexPinsTheMeasuredShape pins the ONE index
// this increment declares to the exact column order the writer's statement
// binds, and re-pins the four indexes that were already there. The two sides are
// written out separately on purpose: an index whose order drifts from the
// statement stops being the plan that was measured, and a single shared literal
// would hide that.
func TestChannelGrantSubjectGenerationIndexPinsTheMeasuredShape(t *testing.T) {
	t.Parallel()
	reg := communicationCaptureSchema(t)
	descriptor := communicationDescriptor(t, reg, channelGrantKind)

	want := []string{
		"tenant_id", "workspace_id", "channel_id", "subject_kind", "subject_ref",
		"generation", "id",
	}
	found := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_subject_generation")
	if found.Unique || !reflect.DeepEqual(found.Columns, want) {
		t.Fatalf("subject generation index = %+v, want non-unique %v", found, want)
	}
	// The statement's own columns: the tenant and the workspace lineage the
	// store forces, the Channel and the subject as equalities, then the ordered
	// generation with the id tiebreaker in the same direction.
	bound := []string{
		model.ColTenantID, colWorkWorkspaceID, colCommChannelID,
		colCommSubjectKind, colCommSubjectRef, colCommGeneration, model.ColID,
	}
	if !reflect.DeepEqual(bound, want) {
		t.Fatalf("writer statement columns %v differ from the index %v", bound, want)
	}

	wantState := []string{
		"tenant_id", "workspace_id", "channel_id", "subject_kind", "subject_ref",
		"state", "generation", "id",
	}
	state := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_subject_current")
	if state.Unique || !reflect.DeepEqual(state.Columns, wantState) {
		t.Fatalf("subject current index = %+v, want non-unique %v", state, wantState)
	}
	boundState := []string{
		model.ColTenantID, colWorkWorkspaceID, colCommChannelID,
		colCommSubjectKind, colCommSubjectRef, colCommState, colCommGeneration, model.ColID,
	}
	if !reflect.DeepEqual(boundState, wantState) {
		t.Fatalf("current-row statement columns %v differ from the index %v", boundState, wantState)
	}
	// The two writer indexes share their equality prefix and differ only in what
	// they order by. That is the whole design: one answers "which generation is
	// the subject's last?", the other "which generation is the subject's
	// current one, if any?".
	if !reflect.DeepEqual(want[:5], wantState[:5]) {
		t.Fatalf("the two writer indexes no longer share a prefix: %v / %v", want, wantState)
	}

	// Nothing that the read catalog, the administrative catalog or the sheet
	// measured is widened, reordered or dropped to serve the writer.
	for name, columns := range map[string][]string{
		"sessions_channel_grant_catalog": {
			"tenant_id", "workspace_id", "subject_kind", "subject_ref",
			"state", "can_read", "channel_id", "expires_at",
		},
		"sessions_channel_grant_administration": {
			"tenant_id", "workspace_id", "subject_kind", "subject_ref",
			"state", "can_admin", "channel_id", "expires_at",
		},
		"sessions_channel_grant_history": {"tenant_id", "channel_id", "id", "state"},
		"sessions_channel_grant_subject_history": {
			"tenant_id", "channel_id", "subject_kind", "subject_ref", "id", "state",
		},
		"sessions_channel_grant_subject": {
			"tenant_id", "workspace_id", "subject_kind", "subject_ref", "state", "id",
		},
		"sessions_channel_grant_channel": {"tenant_id", "channel_id", "state", "id"},
		"sessions_channel_grant_uniq": {
			"tenant_id", "channel_id", "subject_kind", "subject_ref", "generation",
		},
	} {
		index := channelAdministrationIndex(t, descriptor, name)
		if !reflect.DeepEqual(index.Columns, columns) {
			t.Fatalf("pre-existing index %q changed: %+v, want %v", name, index, columns)
		}
	}
	if uniq := channelAdministrationIndex(t, descriptor, "sessions_channel_grant_uniq"); !uniq.Unique {
		t.Fatalf("sessions_channel_grant_uniq stopped being unique: %+v", uniq)
	}
}

func TestCommunicationSchemaRegistersOneGuardWorkspaceInitializer(t *testing.T) {
	t.Parallel()

	registry := communicationCaptureSchema(t)
	if len(registry.initializers) != 1 {
		t.Fatalf("workspace initializers = %d, want exactly one", len(registry.initializers))
	}
	initializer := registry.initializers[0]
	if initializer.Key != communicationGuardWorkspaceInitializerKey || initializer.Initialize == nil {
		t.Fatalf("workspace initializer = %#v", initializer)
	}
}

func TestCommunicationGuardSourceIndexesAreExact(t *testing.T) {
	t.Parallel()

	registry := communicationCaptureSchema(t)
	for _, test := range []struct {
		kind    model.Kind
		name    string
		columns []string
		unique  bool
	}{
		{
			kind: channelKind, name: "sessions_channel_guard_route",
			columns: []string{model.ColTenantID, colWorkWorkspaceID, colCommRouteRevision, model.ColID},
		},
		{
			kind: channelKind, name: "sessions_channel_guard_time",
			columns: []string{model.ColTenantID, colWorkWorkspaceID, model.ColUpdatedAt, model.ColID},
		},
		{
			kind: messageDeliveryKind, name: "sessions_message_delivery_seq_uniq",
			columns: []string{model.ColTenantID, colWorkWorkspaceID, colCommDeliverySeq}, unique: true,
		},
		{
			kind: messageDeliveryKind, name: "sessions_message_delivery_guard_time",
			columns: []string{model.ColTenantID, colWorkWorkspaceID, model.ColUpdatedAt, model.ColID},
		},
	} {
		descriptor := communicationDescriptor(t, registry, test.kind)
		found := false
		for _, index := range descriptor.Indexes {
			if index.Name == test.name {
				found = true
				if index.Unique != test.unique || !reflect.DeepEqual(index.Columns, test.columns) {
					t.Errorf("%s = %+v, want unique=%t columns %v",
						test.name, index, test.unique, test.columns)
				}
			}
		}
		if !found {
			t.Errorf("%s descriptor lacks index %s", test.kind, test.name)
		}
	}
}

func TestCommunicationGuardSourceIndexesServeBoundedSQLiteProbes(t *testing.T) {
	t.Parallel()

	dsn := filepath.Join(t.TempDir(), "guard-source-query-plan.db")
	fixture := communicationOpenFixture(t, communicationSchemaBackend{
		name: "sqlite", engineName: store.EngineSQLite, dsn: dsn,
	})
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck

	for _, test := range []struct {
		table  string
		column string
		index  string
	}{
		{channelTable, colCommRouteRevision, "sessions_channel_guard_route"},
		{channelTable, model.ColUpdatedAt, "sessions_channel_guard_time"},
		{messageDeliveryTable, colCommDeliverySeq, "sessions_message_delivery_seq_uniq"},
		{messageDeliveryTable, model.ColUpdatedAt, "sessions_message_delivery_guard_time"},
	} {
		query := fmt.Sprintf(
			"EXPLAIN QUERY PLAN SELECT * FROM %s WHERE tenant_id = ? AND workspace_id = ? "+
				"ORDER BY %s DESC, id DESC LIMIT 2",
			test.table, test.column,
		)
		rows, err := raw.QueryContext(
			context.Background(), query, fixture.tenant.String(), fixture.workspace.String(),
		)
		if err != nil {
			t.Fatalf("explain %s/%s: %v", test.table, test.column, err)
		}
		var details []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				_ = rows.Close()
				t.Fatalf("scan explain %s/%s: %v", test.table, test.column, err)
			}
			details = append(details, detail)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(details, "\n")
		if !strings.Contains(plan, "USING INDEX "+test.index) ||
			strings.Contains(plan, "USE TEMP B-TREE") {
			t.Errorf("%s/%s query plan is not bounded by %s:\n%s",
				test.table, test.column, test.index, plan)
		}
	}
}

// TestIncomingHandoffTargetIndexPinsTheScannedShape is the index positive
// control: the recipient scan adds NO index and NO migration, so its exactness
// depends on the EXISTING sessions_work_handoff_target column order. Both
// candidate queries — the anchor's tie group and everything strictly after it —
// bind that order as a prefix: tenant and workspace lineage the store forces,
// then the recipient, then the state, then the deadline, then the id tiebreaker
// the store always appends. A change to either side fails here instead of
// silently degrading a personal listing into a table scan.
func TestIncomingHandoffTargetIndexPinsTheScannedShape(t *testing.T) {
	t.Parallel()

	reg := communicationCaptureSchema(t)
	descriptor := communicationDescriptor(t, reg, handoffKind)
	want := []string{
		"tenant_id", "workspace_id", "to_kind", "to_ref", "state", "ack_deadline", "id",
	}
	var found *model.IndexSpec
	for index := range descriptor.Indexes {
		if descriptor.Indexes[index].Name == "sessions_work_handoff_target" {
			found = &descriptor.Indexes[index]
		}
	}
	if found == nil {
		t.Fatalf("sessions_work_handoff_target is not declared on %s", handoffKind)
	}
	if found.Unique || !reflect.DeepEqual(found.Columns, want) {
		t.Fatalf("target index = %+v, want non-unique %v", *found, want)
	}
	// The columns the two candidate queries bind, in the order the index declares
	// them. The tenant and workspace terms are supplied by the confined scope, so
	// they are named here rather than repeated in every filter list.
	scanned := []string{
		model.ColTenantID, colWorkWorkspaceID, colCommToKind, colCommToRef,
		colCommState, colCommAckDeadline, model.ColID,
	}
	if !reflect.DeepEqual(scanned, want) {
		t.Fatalf("scanned columns %v differ from the index %v", scanned, want)
	}
	// The delivery lookup of the point read is the OTHER existing index, and it is
	// unique: one Delivery carries at most one Handoff, which is why an ambiguous
	// answer is an evidence failure rather than a choice.
	var delivery *model.IndexSpec
	for index := range descriptor.Indexes {
		if descriptor.Indexes[index].Name == "sessions_work_handoff_delivery_uniq" {
			delivery = &descriptor.Indexes[index]
		}
	}
	if delivery == nil || !delivery.Unique ||
		!reflect.DeepEqual(delivery.Columns, []string{model.ColTenantID, colCommDeliveryID}) {
		t.Fatalf("delivery uniqueness index = %+v", delivery)
	}
	// No index was added for this surface: the Handoff descriptor still declares
	// exactly the five it declared before, plus the workspace lineage index the
	// helper contributes.
	names := make([]string, 0, len(descriptor.Indexes))
	for _, index := range descriptor.Indexes {
		names = append(names, index.Name)
	}
	sort.Strings(names)
	wantNames := []string{
		"sessions_work_handoff_delivery_uniq", "sessions_work_handoff_due",
		"sessions_work_handoff_message_uniq", "sessions_work_handoff_target",
		"sessions_work_handoff_work", "sessions_work_handoff_workspace",
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("Handoff indexes = %v, want exactly %v", names, wantNames)
	}
}

func TestCommunicationSchemaInventoryIsExactlyTwenty(t *testing.T) {
	t.Parallel()

	reg := communicationCaptureSchema(t)
	want := communicationEntityByKind()
	got := make(map[model.Kind]model.EntityDescriptor, len(want))
	legacySeen := make(map[model.Kind]struct{}, len(communicationLegacyDescriptorKinds))
	protocolSeen := make(map[model.Kind]struct{}, len(protocolBindingDescriptorKinds))
	profileSeen := make(map[model.Kind]struct{}, len(providerProfileDescriptorKinds))
	personalSeen := make(map[model.Kind]struct{}, len(personalStateDescriptorKinds))
	attachmentSeen := make(map[model.Kind]struct{}, len(workAttachmentDescriptorKinds))
	restrictionSeen := make(map[model.Kind]struct{}, len(storedRestrictionDescriptorKinds))
	netfolderSeen := make(map[model.Kind]struct{}, len(netfolderDescriptorKinds))
	tables := make(map[string]model.Kind, len(want))
	for _, descriptor := range reg.descriptors {
		entity, isCommunication := want[descriptor.Kind]
		if !isCommunication {
			if table, profile := providerProfileDescriptorKinds[descriptor.Kind]; profile {
				if _, duplicate := profileSeen[descriptor.Kind]; duplicate {
					t.Fatalf("B1 provider profile kind %s registered more than once", descriptor.Kind)
				}
				if descriptor.Table != table {
					t.Fatalf("B1 provider profile kind %s table = %q, want %q", descriptor.Kind, descriptor.Table, table)
				}
				if defects := descriptor.PrincipalDefects(); len(defects) != 0 {
					t.Errorf("B1 provider kind %s has incomplete principal declarations: %v", descriptor.Kind, defects)
				}
				profileSeen[descriptor.Kind] = struct{}{}
				continue
			}
			if table, protocol := protocolBindingDescriptorKinds[descriptor.Kind]; protocol {
				if _, duplicate := protocolSeen[descriptor.Kind]; duplicate {
					t.Fatalf("K5 protocol binding kind %s registered more than once", descriptor.Kind)
				}
				if descriptor.Table != table {
					t.Fatalf("K5 protocol binding kind %s table = %q, want %q", descriptor.Kind, descriptor.Table, table)
				}
				protocolSeen[descriptor.Kind] = struct{}{}
				continue
			}
			if table, personal := personalStateDescriptorKinds[descriptor.Kind]; personal {
				if descriptor.Table != table {
					t.Fatalf("personal state kind %s table = %q, want %q", descriptor.Kind, descriptor.Table, table)
				}
				if defects := descriptor.PrincipalDefects(); len(defects) != 0 {
					t.Errorf("personal state kind %s has incomplete principal declarations: %v", descriptor.Kind, defects)
				}
				personalSeen[descriptor.Kind] = struct{}{}
				continue
			}
			if table, attachment := workAttachmentDescriptorKinds[descriptor.Kind]; attachment {
				if descriptor.Table != table {
					t.Fatalf("work attachment kind %s table = %q, want %q", descriptor.Kind, descriptor.Table, table)
				}
				attachmentSeen[descriptor.Kind] = struct{}{}
				continue
			}
			if table, restriction := storedRestrictionDescriptorKinds[descriptor.Kind]; restriction {
				if descriptor.Table != table {
					t.Fatalf("stored restriction kind %s table = %q, want %q", descriptor.Kind, descriptor.Table, table)
				}
				if defects := descriptor.PrincipalDefects(); len(defects) != 0 {
					t.Errorf("stored restriction kind %s has incomplete principal declarations: %v", descriptor.Kind, defects)
				}
				restrictionSeen[descriptor.Kind] = struct{}{}
				continue
			}
			if table, nf := netfolderDescriptorKinds[descriptor.Kind]; nf {
				if descriptor.Table != table {
					t.Fatalf("network folder kind %s table = %q, want %q", descriptor.Kind, descriptor.Table, table)
				}
				if defects := descriptor.PrincipalDefects(); len(defects) != 0 {
					t.Errorf("network folder kind %s has incomplete principal declarations: %v", descriptor.Kind, defects)
				}
				netfolderSeen[descriptor.Kind] = struct{}{}
				continue
			}
			if _, legacy := communicationLegacyDescriptorKinds[descriptor.Kind]; !legacy {
				t.Fatalf("unexpected sessions descriptor outside the K1/K2 + exact-20 K3 + K5 + B1 + personal state + work attachment + stored restriction manifests: %s", descriptor.Kind)
			}
			if _, duplicate := legacySeen[descriptor.Kind]; duplicate {
				t.Fatalf("legacy sessions kind %s registered more than once", descriptor.Kind)
			}
			legacySeen[descriptor.Kind] = struct{}{}
			continue
		}
		if _, duplicate := got[descriptor.Kind]; duplicate {
			t.Fatalf("communication kind %s registered more than once", descriptor.Kind)
		}
		if previous, duplicate := tables[descriptor.Table]; duplicate {
			t.Fatalf("communication table %s is shared by %s and %s", descriptor.Table, previous, descriptor.Kind)
		}
		got[descriptor.Kind] = descriptor
		tables[descriptor.Table] = descriptor.Kind
		if descriptor.Table != entity.table {
			t.Errorf("%s table = %q, want %q", descriptor.Kind, descriptor.Table, entity.table)
		}
		if descriptor.AppendOnly != entity.appendOnly {
			t.Errorf("%s AppendOnly = %v, want %v", descriptor.Kind, descriptor.AppendOnly, entity.appendOnly)
		}
		if descriptor.SoftDelete {
			t.Errorf("%s unexpectedly uses soft delete", descriptor.Kind)
		}
		if !entity.appendOnly && !descriptor.RetainOnTenantDrop {
			t.Errorf("mutable communication descriptor %s is not retained on tenant drop", descriptor.Kind)
		}
		if descriptor.WorkspaceLineage != hiddenWorkspaceLineage {
			t.Errorf("%s workspace lineage = %+v, want %+v", descriptor.Kind, descriptor.WorkspaceLineage, hiddenWorkspaceLineage)
		}
		workspace, ok := communicationDescriptorFields(descriptor)[colWorkWorkspaceID]
		if !ok || workspace.Kind != model.KindUUID || workspace.Nullable {
			t.Errorf("%s workspace_id = %+v, want required UUID", descriptor.Kind, workspace)
		}
	}
	if len(got) != 20 {
		missing := make([]string, 0, len(want)-len(got))
		for kind := range want {
			if _, ok := got[kind]; !ok {
				missing = append(missing, string(kind))
			}
		}
		sort.Strings(missing)
		t.Fatalf("registered communication descriptors = %d, want exactly 20; missing %v", len(got), missing)
	}
	if len(legacySeen) != len(communicationLegacyDescriptorKinds) ||
		len(protocolSeen) != len(protocolBindingDescriptorKinds) ||
		len(profileSeen) != len(providerProfileDescriptorKinds) ||
		len(personalSeen) != len(personalStateDescriptorKinds) ||
		len(attachmentSeen) != len(workAttachmentDescriptorKinds) ||
		len(restrictionSeen) != len(storedRestrictionDescriptorKinds) ||
		len(netfolderSeen) != len(netfolderDescriptorKinds) ||
		len(reg.descriptors) != len(communicationLegacyDescriptorKinds)+len(communicationSchemaEntities)+len(protocolBindingDescriptorKinds)+len(providerProfileDescriptorKinds)+len(personalStateDescriptorKinds)+len(workAttachmentDescriptorKinds)+len(storedRestrictionDescriptorKinds)+len(netfolderDescriptorKinds) {
		t.Fatalf("registered sessions descriptors = %d (%d legacy + %d K3 + %d K5 + %d B1 + %d personal state + %d work attachment + %d stored restriction + %d network folder), want exactly %d + 20 + 6 + %d + %d + %d + %d + %d",
			len(reg.descriptors), len(legacySeen), len(got), len(protocolSeen), len(profileSeen), len(personalSeen), len(attachmentSeen), len(restrictionSeen), len(netfolderSeen), len(communicationLegacyDescriptorKinds), len(providerProfileDescriptorKinds), len(personalStateDescriptorKinds), len(workAttachmentDescriptorKinds), len(storedRestrictionDescriptorKinds), len(netfolderDescriptorKinds))
	}

	if got[handoffKind].Table != "sessions_work_handoff" {
		t.Errorf("Handoff table = %q, want existing sessions_work_handoff identity", got[handoffKind].Table)
	}
	communicationRequireFields(t, got[messageKind], colCommLastEventSeq)
	communicationRequireFields(t, got[messageAudienceRecipientKind], colCommCausalArcHash)
	for _, kind := range []model.Kind{messageAudienceKind, messageAudienceRecipientKind} {
		fields := communicationDescriptorFields(got[kind])
		channelACL, ok := fields[colCommChannelACLRevision]
		if !ok || channelACL.Kind != model.KindInt || channelACL.Nullable {
			t.Errorf("%s channel_acl_revision = %+v, want required int", kind, channelACL)
		}
		if _, stale := fields[colCommACLRevision]; stale {
			t.Errorf("%s retained ambiguous acl_revision instead of channel_acl_revision", kind)
		}
	}
	communicationRequireFields(t, got[channelGrantKind], colCommCanRead, colCommCanWrite, colCommCanAdmin)
	communicationRequireFields(t, got[deliveryDispatchKind],
		colCommRootDispatchID, colCommPredecessorID, colCommDispatchGeneration,
		colCommRerouteRung, colCommPolicyGeneration, colCommEndpointID,
		colCommEndpointGeneration, colCommRouteRuleID, colCommRouteRuleGeneration,
		colCommResolutionDeadlineAt, colCommResolutionCode, colCommReconciledAttemptID,
		colCommReconciledEndpointID, colCommReconciledEndpointGeneration,
		colCommReconciliationVerdict, colCommReconciliationCode,
		colCommReconciliationEvidenceRef, colCommReconciliationObservedAt,
		colCommProviderAcceptanceHash,
	)

}

func TestCommunicationSchemaRegistersNamespaceOnce(t *testing.T) {
	t.Parallel()

	reg := communicationCaptureSchema(t)
	if len(reg.migrations) != 1 || reg.migrations[0].namespace != Namespace {
		t.Fatalf("sessions migration registrations = %+v, want exactly one for %q", reg.migrations, Namespace)
	}
	if len(reg.invariants) != 1 || reg.invariants[0].namespace != Namespace {
		t.Fatalf("sessions invariant registrations = %+v, want exactly one for %q", reg.invariants, Namespace)
	}

	wantMigrations := map[string][]string{
		"postgres": {
			"0012_communication_validate_function.sql",
			"0013_communication_validate_triggers.sql",
			"0014_communication_no_delete_function.sql",
			"0015_communication_no_delete_triggers.sql",
			"0016_communication_event_validate_function.sql",
			"0017_communication_event_validate_trigger.sql",
			"0018_communication_command_cursor_projection.sql",
			"0019_protocol_binding_validate_functions.sql",
			"0020_protocol_binding_triggers.sql",
			// B1: the live plane's (scope, external id) uniqueness and the managed
			// canonical-sid partial unique (provider-session-identity-lot.md §4).
			"0021_live_scope_ref_uniq.sql",
			"0022_contract_live_ref_uniq.sql",
			"0023_live_canonical_sid_uniq.sql",
			// OT-V: the Handoff guard moves to its own reserved validator identity
			// so the accepted-state lease-effect rule can change without touching
			// the shared function the other communication triggers are pinned to.
			"0024_work_handoff_vacant_transfer.sql",
			// The ChannelRoute and DecisionRequest guards move to a reserved
			// copy of the shared validator whose two 256-character token bounds
			// are within PostgreSQL's regular-expression repetition limit.
			"0025_communication_token_bounds.sql",
			"0026_provider_account_name_uniq.sql",
			"0027_workspace_resources.sql",
			"0028_live_run_lineage_backfill.sql",
			// A removed work item or run takes its session attachments with it.
			"0029_work_session_attachment_cleanup.sql",
			// T10 network folders: unique host mount point per tenant.
			"0030_network_folders.sql",
			"0031_session_schedules.sql",
			"0032_thread_bridges.sql",
		},
		"sqlite": communicationSQLiteMigrationNames(),
	}
	for engineName, wantNames := range wantMigrations {
		gotNames := communicationMigrationNames(t, reg.migrations[0].fs, engineName)
		gotNames = migrationNamesAfter(gotNames, map[string]int{"postgres": 11, "sqlite": 32}[engineName])
		if !reflect.DeepEqual(gotNames, wantNames) {
			t.Errorf("%s Slice F migrations = %v, want %v", engineName, gotNames, wantNames)
		}
	}

	for _, engineName := range store.SupportedEngines() {
		triggers := reg.invariants[0].byEngine[engineName]
		if len(triggers) == 0 {
			t.Fatalf("%s invariant declaration is empty", engineName)
		}
		seen := make(map[string]bool, len(triggers))
		for _, trigger := range triggers {
			key := trigger.Table + "\x00" + trigger.Name
			if seen[key] {
				t.Errorf("%s invariant (%s,%s) is registered twice", engineName, trigger.Table, trigger.Name)
			}
			seen[key] = true
			workSchemaRequireDigest(t, string(engineName)+" "+trigger.Name, trigger.DefinitionSHA256)
			if trigger.Table != communicationCommandTable {
				continue
			}
			if engineName == store.EnginePostgres {
				if trigger.Name != "sessions_communication_command_guard" ||
					trigger.DefinitionSHA256 !=
						"fdef4326ded0968658859b969e82fd7fbfed5f5ae3501d8c9c7d7eea22f8d567" ||
					len(trigger.Transitions) != 1 ||
					trigger.Transitions[0].MigrationVersion != 18 ||
					trigger.Transitions[0].PreviousDefinitionSHA256 !=
						"93b8463fa70601b2c68318f3572c75e8341aae8753fa681d63cb4722f3bd396a" ||
					trigger.Transitions[0].PostgresFunctionIdentity == nil ||
					trigger.Transitions[0].PostgresFunctionIdentity.PreviousName !=
						"olivares_sessions_communication_validate" ||
					trigger.Transitions[0].PostgresFunctionIdentity.NextName !=
						"olivares_sessions_communication_command_validate_v18" {
					t.Errorf("PostgreSQL CommunicationCommand v18 transition = %+v", trigger)
				}
				continue
			}
			if trigger.Name != "sessions_communication_command_guard_ins" ||
				trigger.DefinitionSHA256 != "7946feb2f27f444cdc85601690df5ce9e19248dd114db9490f1bb7cee4f583f2" ||
				len(trigger.Transitions) != 2 ||
				trigger.Transitions[0].MigrationVersion != 85 ||
				trigger.Transitions[0].PreviousDefinitionSHA256 !=
					"f67652ec1ac04d9a0cc42178a450a5416059578ee13a46854235cca57f67a085" ||
				trigger.Transitions[0].PostgresFunctionIdentity != nil ||
				trigger.Transitions[1].MigrationVersion != 86 ||
				trigger.Transitions[1].PreviousDefinitionSHA256 !=
					"ba6bdd1a2e669b4b54287edf4b1c2423a4b740af317e70c0f9f7c85e26088f40" ||
				trigger.Transitions[1].PostgresFunctionIdentity != nil {
				t.Errorf("SQLite CommunicationCommand v85/v86 transition chain = %+v", trigger)
			}
		}
		workEventName := "sessions_work_event_guard"
		if engineName == store.EngineSQLite {
			workEventName += "_ins"
		}
		if !seen[workEventTable+"\x00"+workEventName] {
			t.Errorf("%s does not declare the dual WorkEvent insert guard", engineName)
		}
		for _, entity := range communicationSchemaEntities {
			guardName := entity.table + "_guard"
			if engineName == store.EngineSQLite {
				guardName += "_ins"
			}
			if !seen[entity.table+"\x00"+guardName] {
				t.Errorf("%s does not declare the guard for %s", engineName, entity.table)
			}
			noDeleteKey := entity.table + "\x00" + entity.table + "_no_delete"
			if entity.appendOnly {
				if seen[noDeleteKey] {
					t.Errorf("%s append-only table %s unexpectedly declares mutable no-delete", engineName, entity.table)
				}
			} else if !seen[noDeleteKey] {
				t.Errorf("%s does not declare no-delete for mutable %s", engineName, entity.table)
			}
			if engineName == store.EngineSQLite {
				updateKey := entity.table + "\x00" + entity.table + "_guard_upd"
				if entity.appendOnly && seen[updateKey] {
					t.Errorf("SQLite append-only table %s unexpectedly declares an update guard", entity.table)
				}
				if !entity.appendOnly && !seen[updateKey] {
					t.Errorf("SQLite does not declare the update guard for mutable %s", entity.table)
				}
			}
		}
	}
}

func TestCommunicationK3ReadinessIsTwoPhase(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "readiness.db")
	m := New()
	st, err := engine.Open(ctx, store.Config{
		Engine: store.EngineSQLite, DSN: dsn, Debug: true,
	}, m.RegisterSchema)
	if err != nil {
		t.Fatalf("open schema-complete store: %v", err)
	}
	defer st.Close() //nolint:errcheck

	statuser, ok := st.(store.DirectoryStatuser)
	if !ok {
		t.Fatal("store does not expose the K3 directory readiness witness")
	}
	status, supported, err := statuser.DirectoryStatus(ctx)
	if err != nil || !supported {
		t.Fatalf("directory status = supported %v, err %v", supported, err)
	}
	if status.Enabled { //nolint:staticcheck // SA1019: pins the deprecated field's published false until removal
		t.Fatal("Slice F schema alone enabled K3 before composition readiness")
	}
	if m.CommunicationSessionCredentialsEnabled() {
		t.Fatal("new module starts with communication credentials enabled")
	}
	m.CommunicationSessionCreds = communicationSchemaCredentialSource{}
	if m.CommunicationSessionCredentialsEnabled() {
		t.Fatal("late-binding only the issuer enabled K3")
	}
}

func TestCommunicationSchemaParity(t *testing.T) {
	t.Parallel()

	reg := communicationCaptureSchema(t)

	t.Run("sqlite", func(t *testing.T) {
		freshDSN := filepath.Join(t.TempDir(), "fresh.db")
		upgradeDSN := filepath.Join(t.TempDir(), "upgrade.db")
		communicationOpenAndClose(t, store.EngineSQLite, freshDSN, New().RegisterSchema)
		communicationOpenAndClose(t, store.EngineSQLite, upgradeDSN, communicationK2Registration(t, reg))
		communicationAssertMigrationTip(t, store.EngineSQLite, upgradeDSN, 32)
		communicationOpenAndClose(t, store.EngineSQLite, upgradeDSN, New().RegisterSchema)

		fresh := communicationSQLiteCatalog(t, freshDSN)
		upgraded := communicationSQLiteCatalog(t, upgradeDSN)
		if !reflect.DeepEqual(fresh, upgraded) {
			t.Fatalf("SQLite fresh/upgrade communication catalogs differ:\nfresh:\n%s\nupgrade:\n%s",
				strings.Join(fresh, "\n"), strings.Join(upgraded, "\n"))
		}
		communicationAssertMigrationTip(t, store.EngineSQLite, upgradeDSN, 92)
	})

	if !enginetest.PostgresAvailable(t) {
		t.Run("postgres", func(t *testing.T) {
			t.Skipf("%s unset: PostgreSQL fresh/upgrade parity NOT exercised", enginetest.EnvSuperuserDSN)
		})
		return
	}
	t.Run("postgres", func(t *testing.T) {
		freshPG := enginetest.IsolatedPostgres(t)
		upgradePG := enginetest.IsolatedPostgres(t)
		communicationOpenAndClose(t, store.EnginePostgres, freshPG.App, New().RegisterSchema)
		communicationOpenAndClose(t, store.EnginePostgres, upgradePG.App, communicationK2Registration(t, reg))
		communicationAssertMigrationTip(t, store.EnginePostgres, upgradePG.App, 11)
		communicationOpenAndClose(t, store.EnginePostgres, upgradePG.App, New().RegisterSchema)

		fresh := communicationPostgresCatalog(t, freshPG.App)
		upgraded := communicationPostgresCatalog(t, upgradePG.App)
		if !reflect.DeepEqual(fresh, upgraded) {
			t.Fatalf("PostgreSQL fresh/upgrade communication catalogs differ:\nfresh:\n%s\nupgrade:\n%s",
				strings.Join(fresh, "\n"), strings.Join(upgraded, "\n"))
		}
		communicationAssertMigrationTip(t, store.EnginePostgres, upgradePG.App, 20)
	})
}

func TestCommunicationSQLiteCursorReceiptMigrationRetainsV67Predicates(t *testing.T) {
	t.Parallel()

	legacy, err := fs.ReadFile(sessionsMigrationsFS,
		"migrations/sqlite/0067_communication_command_guard_ins.sql")
	if err != nil {
		t.Fatal(err)
	}
	current, err := fs.ReadFile(sessionsMigrationsFS,
		"migrations/sqlite/0085_communication_command_cursor_projection.sql")
	if err != nil {
		t.Fatal(err)
	}
	normalized := string(current)
	normalized = strings.Replace(normalized,
		"DROP TRIGGER IF EXISTS sessions_communication_command_guard_ins;\n"+
			"CREATE TRIGGER sessions_communication_command_guard_ins",
		"CREATE TRIGGER IF NOT EXISTS sessions_communication_command_guard_ins", 1)
	normalized = strings.Replace(normalized,
		"WHERE key NOT IN ('ids','version','state','counts','digests','inbox_cursor'))",
		"WHERE key NOT IN ('ids','version','state','counts','digests'))", 1)
	startMarker := "\n\t\tOR (json_type(NEW.response_projection_json,'$.inbox_cursor') IS NOT NULL"
	endMarker := "\n\t\tOR ((SELECT count(*) FROM json_each(NEW.response_projection_json,'$.ids'))"
	start := strings.Index(normalized, startMarker)
	end := strings.Index(normalized, endMarker)
	if start < 0 || end <= start {
		t.Fatalf("cannot isolate the additive v85 cursor projection block: start=%d end=%d", start, end)
	}
	normalized = normalized[:start] + normalized[end:]
	if normalized != string(legacy) {
		t.Fatal("SQLite v85 changed a pre-existing v67 CommunicationCommand predicate")
	}
}

func TestCommunicationSQLiteCursorReceiptCanonicalKeysMigrationRetainsV85Predicates(t *testing.T) {
	t.Parallel()

	legacy, err := fs.ReadFile(sessionsMigrationsFS,
		"migrations/sqlite/0085_communication_command_cursor_projection.sql")
	if err != nil {
		t.Fatal(err)
	}
	current, err := fs.ReadFile(sessionsMigrationsFS,
		"migrations/sqlite/0086_communication_command_cursor_projection_canonical_keys.sql")
	if err != nil {
		t.Fatal(err)
	}
	canonicalBlock := "\t\t\t(NEW.response_projection_json COLLATE BINARY) IS NOT (CASE\n" +
		"\t\t\t\tWHEN json_type(NEW.response_projection_json,\n" +
		"\t\t\t\t\t'$.inbox_cursor.barrier_delivery_id') IS NULL THEN\n" +
		"\t\t\t\t\t'{\"inbox_cursor\":{\"last_seen_seq\":' || json_extract(\n" +
		"\t\t\t\t\t\tNEW.response_projection_json,'$.inbox_cursor.last_seen_seq') ||\n" +
		"\t\t\t\t\t\t'},\"version\":' || json_extract(\n" +
		"\t\t\t\t\t\tNEW.response_projection_json,'$.version') || '}'\n" +
		"\t\t\t\tELSE\n" +
		"\t\t\t\t\t'{\"inbox_cursor\":{\"barrier_delivery_id\":\"' || json_extract(\n" +
		"\t\t\t\t\t\tNEW.response_projection_json,'$.inbox_cursor.barrier_delivery_id') ||\n" +
		"\t\t\t\t\t\t'\",\"barrier_reason\":\"' || json_extract(\n" +
		"\t\t\t\t\t\tNEW.response_projection_json,'$.inbox_cursor.barrier_reason') ||\n" +
		"\t\t\t\t\t\t'\",\"last_seen_seq\":' || json_extract(\n" +
		"\t\t\t\t\t\tNEW.response_projection_json,'$.inbox_cursor.last_seen_seq') ||\n" +
		"\t\t\t\t\t\t'},\"version\":' || json_extract(\n" +
		"\t\t\t\t\t\tNEW.response_projection_json,'$.version') || '}'\n" +
		"\t\t\t\tEND) COLLATE BINARY\n" +
		"\t\t\tOR "
	normalized := strings.Replace(string(current), canonicalBlock, "\t\t\t", 1)
	if normalized == string(current) {
		t.Fatal("cannot isolate the additive v86 canonical cursor projection predicate")
	}
	if normalized != string(legacy) {
		t.Fatal("SQLite v86 changed a pre-existing v85 CommunicationCommand predicate")
	}
}

func TestCommunicationSQLiteCursorReceiptCanonicalKeysMigrationFreshAndUpgrade(t *testing.T) {
	t.Parallel()

	reg := communicationCaptureSchema(t)
	freshDSN := filepath.Join(t.TempDir(), "cursor-receipt-fresh.db")
	upgradeDSN := filepath.Join(t.TempDir(), "cursor-receipt-v85.db")

	communicationOpenAndClose(t, store.EngineSQLite, freshDSN, New().RegisterSchema)
	communicationAssertMigrationTip(t, store.EngineSQLite, freshDSN, 92)

	communicationOpenAndClose(t, store.EngineSQLite, upgradeDSN,
		communicationPreCanonicalCursorReceiptRegistration(t, reg))
	communicationAssertMigrationTip(t, store.EngineSQLite, upgradeDSN, 85)
	if got := communicationSQLiteTriggerDigest(t, upgradeDSN,
		"sessions_communication_command_guard_ins"); got !=
		"ba6bdd1a2e669b4b54287edf4b1c2423a4b740af317e70c0f9f7c85e26088f40" {
		t.Fatalf("SQLite v85 CommunicationCommand digest = %s, want exact transition prestate", got)
	}
	wrongDestination := communicationCloneSchemaInvariants(reg.invariants[0].byEngine)
	for i, trigger := range wrongDestination[store.EngineSQLite] {
		if trigger.Name == "sessions_communication_command_guard_ins" {
			trigger.DefinitionSHA256 = strings.Repeat("0", sha256.Size*2)
			wrongDestination[store.EngineSQLite][i] = trigger
		}
	}
	failed, err := engine.Open(context.Background(), store.Config{
		Engine: store.EngineSQLite, DSN: upgradeDSN, Debug: true,
	}, communicationCapturedRegistration(reg, reg.migrations[0].fs, wrongDestination))
	if failed != nil {
		_ = failed.Close()
	}
	if !errors.Is(err, store.ErrSchemaTriggerTampered) {
		t.Fatalf("SQLite v86 wrong destination digest = %v, want ErrSchemaTriggerTampered", err)
	}
	communicationAssertMigrationTip(t, store.EngineSQLite, upgradeDSN, 85)
	if got := communicationSQLiteTriggerDigest(t, upgradeDSN,
		"sessions_communication_command_guard_ins"); got !=
		"ba6bdd1a2e669b4b54287edf4b1c2423a4b740af317e70c0f9f7c85e26088f40" {
		t.Fatalf("failed SQLite v86 left trigger digest %s, want rolled-back v85 prestate", got)
	}
	raw, err := sql.Open("sqlite", upgradeDSN)
	if err != nil {
		t.Fatal(err)
	}
	var v86Receipts int
	if err := raw.QueryRowContext(context.Background(),
		"SELECT count(*) FROM schema_migrations_mod_sessions WHERE version=86",
	).Scan(&v86Receipts); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if v86Receipts != 0 {
		t.Fatalf("failed SQLite v86 migration receipts = %d, want atomic rollback", v86Receipts)
	}

	communicationOpenAndClose(t, store.EngineSQLite, upgradeDSN, New().RegisterSchema)
	communicationAssertMigrationTip(t, store.EngineSQLite, upgradeDSN, 92)
	if got := communicationSQLiteTriggerDigest(t, upgradeDSN,
		"sessions_communication_command_guard_ins"); got !=
		"7946feb2f27f444cdc85601690df5ce9e19248dd114db9490f1bb7cee4f583f2" {
		t.Fatalf("SQLite v86 CommunicationCommand digest = %s, want measured destination", got)
	}

	fresh := communicationSQLiteCatalog(t, freshDSN)
	upgraded := communicationSQLiteCatalog(t, upgradeDSN)
	if !reflect.DeepEqual(fresh, upgraded) {
		t.Fatalf("SQLite canonical cursor receipt fresh/v85-upgrade catalogs differ:\nfresh:\n%s\nupgrade:\n%s",
			strings.Join(fresh, "\n"), strings.Join(upgraded, "\n"))
	}
}

func TestCommunicationPostgresCursorReceiptMigrationFreshAndUpgrade(t *testing.T) {
	t.Parallel()

	if !enginetest.PostgresAvailable(t) {
		t.Skipf("%s unset: PostgreSQL cursor-receipt migration NOT exercised",
			enginetest.EnvSuperuserDSN)
	}
	reg := communicationCaptureSchema(t)
	freshPG := enginetest.IsolatedPostgres(t)
	upgradePG := enginetest.IsolatedPostgres(t)

	communicationOpenAndClose(t, store.EnginePostgres, freshPG.App, New().RegisterSchema)
	communicationAssertMigrationTip(t, store.EnginePostgres, freshPG.App, 20)
	communicationAssertPostgresCommandFunctionPosture(t, freshPG.App)

	communicationOpenAndClose(t, store.EnginePostgres, upgradePG.App,
		communicationPreCursorReceiptRegistration(t, reg))
	communicationAssertMigrationTip(t, store.EnginePostgres, upgradePG.App, 17)
	if got := communicationPostgresTriggerDigest(t, upgradePG.App,
		communicationCommandTable, "sessions_communication_command_guard"); got !=
		"93b8463fa70601b2c68318f3572c75e8341aae8753fa681d63cb4722f3bd396a" {
		t.Fatalf("PostgreSQL v17 CommunicationCommand digest = %s, want exact transition prestate", got)
	}
	if got := communicationPostgresFunctionCallerCount(t, upgradePG.App,
		"olivares_sessions_communication_validate"); got != 20 {
		t.Fatalf("PostgreSQL v17 shared validator callers = %d, want 20", got)
	}
	if communicationPostgresFunctionExists(t, upgradePG.App,
		"olivares_sessions_communication_command_validate_v18") {
		t.Fatal("PostgreSQL v17 unexpectedly contains the reserved v18 function identity")
	}

	wrongDestination := communicationCloneSchemaInvariants(reg.invariants[0].byEngine)
	for i, trigger := range wrongDestination[store.EnginePostgres] {
		if trigger.Name == "sessions_communication_command_guard" {
			trigger.DefinitionSHA256 = strings.Repeat("0", sha256.Size*2)
			wrongDestination[store.EnginePostgres][i] = trigger
		}
	}
	failed, err := engine.Open(context.Background(), store.Config{
		Engine: store.EnginePostgres, DSN: upgradePG.App, Debug: true,
	}, communicationCapturedRegistration(reg, reg.migrations[0].fs, wrongDestination))
	if failed != nil {
		_ = failed.Close()
	}
	if !errors.Is(err, store.ErrSchemaTriggerTampered) {
		t.Fatalf("PostgreSQL v18 wrong destination digest = %v, want ErrSchemaTriggerTampered", err)
	}
	communicationAssertMigrationTip(t, store.EnginePostgres, upgradePG.App, 17)
	if got := communicationPostgresTriggerDigest(t, upgradePG.App,
		communicationCommandTable, "sessions_communication_command_guard"); got !=
		"93b8463fa70601b2c68318f3572c75e8341aae8753fa681d63cb4722f3bd396a" {
		t.Fatalf("failed PostgreSQL v18 left trigger digest %s, want rolled-back v17 prestate", got)
	}
	if got := communicationPostgresFunctionCallerCount(t, upgradePG.App,
		"olivares_sessions_communication_command_validate_v18"); got != 0 {
		t.Fatalf("failed PostgreSQL v18 left %d callers of rolled-back next function", got)
	}
	if communicationPostgresFunctionExists(t, upgradePG.App,
		"olivares_sessions_communication_command_validate_v18") {
		t.Fatal("failed PostgreSQL v18 left the reserved next function behind")
	}
	if got := communicationPostgresFunctionCallerCount(t, upgradePG.App,
		"olivares_sessions_communication_validate"); got != 20 {
		t.Fatalf("failed PostgreSQL v18 changed old shared-validator callers to %d, want 20", got)
	}

	communicationOpenAndClose(t, store.EnginePostgres, upgradePG.App, New().RegisterSchema)
	communicationAssertMigrationTip(t, store.EnginePostgres, upgradePG.App, 20)
	if got := communicationPostgresTriggerDigest(t, upgradePG.App,
		communicationCommandTable, "sessions_communication_command_guard"); got !=
		"fdef4326ded0968658859b969e82fd7fbfed5f5ae3501d8c9c7d7eea22f8d567" {
		t.Fatalf("PostgreSQL v18 CommunicationCommand digest = %s, want measured destination", got)
	}
	communicationAssertPostgresCommandFunctionPosture(t, upgradePG.App)

	fresh := communicationPostgresCatalog(t, freshPG.App)
	upgraded := communicationPostgresCatalog(t, upgradePG.App)
	if !reflect.DeepEqual(fresh, upgraded) {
		t.Fatalf("PostgreSQL cursor receipt fresh/v17-upgrade catalogs differ:\nfresh:\n%s\nupgrade:\n%s",
			strings.Join(fresh, "\n"), strings.Join(upgraded, "\n"))
	}
}

func TestCommunicationPostgresCursorReceiptMigrationSplitOwner(t *testing.T) {
	t.Parallel()

	if !enginetest.PostgresAvailable(t) {
		t.Skipf("%s unset: split-owner PostgreSQL cursor-receipt migration NOT exercised",
			enginetest.EnvSuperuserDSN)
	}
	pg := enginetest.IsolatedPostgresSplitOwner(t)
	st, err := engine.Open(context.Background(), store.Config{
		Engine: store.EnginePostgres, DSN: pg.App, OwnerDSN: pg.Owner, Debug: true,
	}, New().RegisterSchema)
	if err != nil {
		t.Fatalf("open split-owner PostgreSQL cursor-receipt schema: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close split-owner PostgreSQL cursor-receipt schema: %v", err)
	}
	communicationAssertMigrationTip(t, store.EnginePostgres, pg.App, 20)
	communicationAssertPostgresCommandFunctionPosture(t, pg.App)

	raw, err := sql.Open("pgx", pg.App)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	var appOwnsFunction bool
	if err := raw.QueryRowContext(context.Background(), `
SELECT pg_catalog.pg_get_userbyid(p.proowner) = current_user
FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = current_schema()
	AND p.proname = 'olivares_sessions_communication_command_validate_v18'
	AND p.pronargs = 0`).Scan(&appOwnsFunction); err != nil {
		t.Fatalf("read split-owner v18 command-validator owner: %v", err)
	}
	if appOwnsFunction {
		t.Fatal("split-owner v18 command validator is owned by the application role")
	}
}

func TestCommunicationSQLiteCursorReceiptCanonicalComparisonIsByteExact(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	raw, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cursor-collation.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	if _, err := raw.ExecContext(ctx, `CREATE TABLE sessions_communication_command (
id TEXT, tenant_id TEXT, created_at TEXT, updated_at TEXT, version INTEGER,
workspace_id TEXT, command_id TEXT, actor_fingerprint BLOB, command_scope TEXT,
idempotency_key_hash BLOB, request_digest BLOB, seal_key_version TEXT,
digest_key_version TEXT, plan_hash BLOB, result_kind TEXT, result_id TEXT,
http_status INTEGER, response_projection_json TEXT COLLATE RTRIM,
response_digest BLOB, event_id TEXT, audit_seq INTEGER, audit_hash BLOB,
completed_at TEXT
);
CREATE TABLE sessions_work_event (event_id TEXT, tenant_id TEXT, workspace_id TEXT);`); err != nil {
		t.Fatalf("create SQLite canonical-collation fixture: %v", err)
	}
	migration, err := fs.ReadFile(sessionsMigrationsFS,
		"migrations/sqlite/0086_communication_command_cursor_projection_canonical_keys.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, string(migration)); err != nil {
		t.Fatalf("apply SQLite v86 canonical-collation fixture: %v", err)
	}
	canonical := `{"inbox_cursor":{"last_seen_seq":0},"version":1}`
	mutant := canonical + " "
	var collationEqual, bytesEqual bool
	if err := raw.QueryRowContext(ctx, `SELECT
(? COLLATE RTRIM) = (? COLLATE RTRIM), CAST(? AS BLOB) = CAST(? AS BLOB)`,
		canonical, mutant, canonical, mutant).Scan(&collationEqual, &bytesEqual); err != nil {
		t.Fatalf("probe SQLite RTRIM comparison: %v", err)
	}
	if !collationEqual || bytesEqual {
		t.Fatalf("SQLite RTRIM probe = collation_equal:%v bytes_equal:%v, want true/false",
			collationEqual, bytesEqual)
	}
	if err := communicationInsertCursorCanonicalityProbe(ctx, raw, store.EngineSQLite,
		"sqlite-canonical-control", canonical); err != nil {
		t.Fatalf("SQLite canonical control rejected: %v", err)
	}
	if err := communicationInsertCursorCanonicalityProbe(ctx, raw, store.EngineSQLite,
		"sqlite-rtrim-mutant", mutant); err == nil ||
		!strings.Contains(err.Error(), "invalid CommunicationCommand receipt") {
		t.Fatalf("SQLite RTRIM verification mutant = %v, want closed receipt rejection", err)
	}
	communicationAssertCanonicalityProbeRows(t, raw, 1)
}

func TestCommunicationPostgresCursorReceiptCanonicalComparisonIsByteExact(t *testing.T) {
	t.Parallel()

	if !enginetest.PostgresAvailable(t) {
		t.Skipf("%s unset: PostgreSQL canonical-collation comparison NOT exercised",
			enginetest.EnvSuperuserDSN)
	}
	ctx := context.Background()
	pg := enginetest.IsolatedPostgres(t)
	raw, err := sql.Open("pgx", pg.App)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	if _, err := raw.ExecContext(ctx, `CREATE COLLATION public.sessions_cursor_ignore_punct (
provider = icu, locale = 'und-u-ka-shifted-ks-level3', deterministic = false
);
CREATE TABLE public.sessions_communication_command (
id pg_catalog.text, tenant_id pg_catalog.text, created_at pg_catalog.text,
updated_at pg_catalog.text, version pg_catalog.int8, workspace_id pg_catalog.text,
command_id pg_catalog.text, actor_fingerprint pg_catalog.bytea,
command_scope pg_catalog.text, idempotency_key_hash pg_catalog.bytea,
request_digest pg_catalog.bytea, seal_key_version pg_catalog.text,
digest_key_version pg_catalog.text, plan_hash pg_catalog.bytea,
result_kind pg_catalog.text, result_id pg_catalog.text, http_status pg_catalog.int8,
response_projection_json pg_catalog.text COLLATE public.sessions_cursor_ignore_punct,
response_digest pg_catalog.bytea, event_id pg_catalog.text, audit_seq pg_catalog.int8,
audit_hash pg_catalog.bytea, completed_at pg_catalog.text
);
CREATE TABLE public.sessions_work_event (
event_id pg_catalog.text, tenant_id pg_catalog.text, workspace_id pg_catalog.text
);
CREATE FUNCTION public.olivares_sessions_communication_validate() RETURNS trigger
LANGUAGE plpgsql AS $legacy$ BEGIN RETURN NEW; END $legacy$;
CREATE TRIGGER sessions_communication_command_guard BEFORE INSERT OR UPDATE
ON public.sessions_communication_command FOR EACH ROW
EXECUTE FUNCTION public.olivares_sessions_communication_validate();`); err != nil {
		t.Fatalf("create PostgreSQL canonical-collation fixture: %v", err)
	}
	migration, err := fs.ReadFile(sessionsMigrationsFS,
		"migrations/postgres/0018_communication_command_cursor_projection.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, string(migration)); err != nil {
		t.Fatalf("apply PostgreSQL v18 canonical-collation fixture: %v", err)
	}
	canonical := `{"inbox_cursor":{"last_seen_seq":0},"version":1}`
	mutant := `{"inbox_cursor": {"last_seen_seq":0},"version":1}`
	var collationEqual, bytesEqual bool
	if err := raw.QueryRowContext(ctx, `SELECT
($1::pg_catalog.text COLLATE public.sessions_cursor_ignore_punct) =
	($2::pg_catalog.text COLLATE public.sessions_cursor_ignore_punct),
pg_catalog.convert_to($1::pg_catalog.text, 'UTF8') =
	pg_catalog.convert_to($2::pg_catalog.text, 'UTF8')`,
		canonical, mutant).Scan(&collationEqual, &bytesEqual); err != nil {
		t.Fatalf("probe PostgreSQL nondeterministic collation comparison: %v", err)
	}
	if !collationEqual || bytesEqual {
		t.Fatalf("PostgreSQL collation probe = collation_equal:%v bytes_equal:%v, want true/false",
			collationEqual, bytesEqual)
	}
	if err := communicationInsertCursorCanonicalityProbe(ctx, raw, store.EnginePostgres,
		"postgres-canonical-control", canonical); err != nil {
		t.Fatalf("PostgreSQL canonical control rejected: %v", err)
	}
	if err := communicationInsertCursorCanonicalityProbe(ctx, raw, store.EnginePostgres,
		"postgres-collation-mutant", mutant); err == nil ||
		!strings.Contains(err.Error(), "invalid CommunicationCommand receipt") {
		t.Fatalf("PostgreSQL collation verification mutant = %v, want closed receipt rejection", err)
	}
	communicationAssertCanonicalityProbeRows(t, raw, 1)
}

func TestCommunicationSchemaInvariantCatalogDigests(t *testing.T) {
	t.Parallel()

	reg := communicationCaptureSchema(t)
	declared := communicationInvariantSubset(reg.invariants[0].byEngine)
	if got := len(declared[store.EnginePostgres]); got != 36 {
		t.Fatalf("PostgreSQL F invariants = %d, want 20 guards + 15 no-delete + 1 dual event", got)
	}
	if got := len(declared[store.EngineSQLite]); got != 51 {
		t.Fatalf("SQLite F invariants = %d, want 35 guards + 15 no-delete + 1 dual event", got)
	}

	t.Run("sqlite", func(t *testing.T) {
		dsn := filepath.Join(t.TempDir(), "invariant-digests.db")
		communicationOpenAndClose(t, store.EngineSQLite, dsn, New().RegisterSchema)
		communicationAssertLiveInvariantDigests(t, store.EngineSQLite, dsn, declared[store.EngineSQLite])

		raw, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		const trigger = "sessions_channel_guard_ins"
		if _, err := raw.ExecContext(context.Background(), "DROP TRIGGER "+trigger); err != nil {
			_ = raw.Close()
			t.Fatalf("drop %s: %v", trigger, err)
		}
		if _, err := raw.ExecContext(context.Background(), `CREATE TRIGGER sessions_channel_guard_ins
BEFORE INSERT ON sessions_channel BEGIN SELECT 1; END`); err != nil {
			_ = raw.Close()
			t.Fatalf("install same-name no-op trigger: %v", err)
		}
		if err := raw.Close(); err != nil {
			t.Fatal(err)
		}
		st, err := engine.Open(context.Background(), store.Config{
			Engine: store.EngineSQLite, DSN: dsn, Debug: true,
		}, New().RegisterSchema)
		if st != nil {
			_ = st.Close()
		}
		if !errors.Is(err, store.ErrSchemaTriggerTampered) {
			t.Fatalf("open with same-name no-op communication trigger = %v, want ErrSchemaTriggerTampered", err)
		}
	})

	if !enginetest.PostgresAvailable(t) {
		t.Run("postgres", func(t *testing.T) {
			t.Skipf("%s unset: PostgreSQL communication digest catalog NOT exercised", enginetest.EnvSuperuserDSN)
		})
		return
	}
	t.Run("postgres", func(t *testing.T) {
		pg := enginetest.IsolatedPostgres(t)
		communicationOpenAndClose(t, store.EnginePostgres, pg.App, New().RegisterSchema)
		communicationAssertLiveInvariantDigests(t, store.EnginePostgres, pg.App, declared[store.EnginePostgres])
	})
}

func TestChannelProtectionCannotDowngrade(t *testing.T) {
	t.Parallel()

	scope := communicationStateTestScope()
	before := Channel{
		MutableCommunicationEntity: communicationStateTestMutable(scope, communicationTestNow),
		Slug:                       "restricted", Name: "Restricted", Kind: ChannelPrivate, State: ChannelActive,
		Sensitivity: ChannelRestricted, ContentProtection: ContentProtectionApplicationSealed,
		ProtectionGeneration: 3, DefaultAckPolicy: AckPolicyNone, DefaultWake: WakeNone,
		MaxFanout: 10, MaxAutomationDepth: 1, ACLRevision: 1, RouteRevision: 1, SubscriptionRevision: 1,
	}
	after := before
	after.Version++
	after.UpdatedAt = communicationTestNow.Add(time.Second)
	after.ContentProtection = ContentProtectionStorage
	if err := ValidateChannelUpdate(before, after); err == nil {
		t.Fatal("application-sealed Channel downgraded to storage protection")
	}
	after = before
	after.Version++
	after.UpdatedAt = communicationTestNow.Add(time.Second)
	after.Name = "Restricted v2"
	if err := ValidateChannelUpdate(before, after); err != nil {
		t.Fatalf("non-protection update rejected: %v", err)
	}
}
