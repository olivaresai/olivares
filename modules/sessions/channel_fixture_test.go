// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type communicationAuthorityResolverRecorder struct {
	resolved auth.Principal
	err      error
	calls    int
	refs     []auth.PrincipalRef
	tenants  []model.TenantID
	trace    *[]string
}

func (r *communicationAuthorityResolverRecorder) ResolvePrincipalScope(
	_ context.Context,
	ref auth.PrincipalRef,
	tenant model.TenantID,
) (auth.Principal, error) {
	r.calls++
	r.refs = append(r.refs, ref)
	r.tenants = append(r.tenants, tenant)
	if r.trace != nil {
		*r.trace = append(*r.trace, "resolve")
	}
	return r.resolved, r.err
}

type communicationAuthoritySourceRecorder struct {
	evidence auth.AuthorizationEvidence
	calls    int
	requests []auth.Request
	trace    *[]string
}

type communicationAuthorityScopedEvidenceAuthorizer struct {
	decision    auth.ScopedEvidenceDecision
	typedCalls  int
	legacyCalls int
}

func (a *communicationAuthorityScopedEvidenceAuthorizer) Scoped(
	context.Context,
	auth.Request,
) (auth.ScopedDecision, error) {
	a.legacyCalls++
	return auth.ScopedDecision{Effect: auth.EffectForbid},
		errors.New("legacy scoped authorization must not run")
}

func (a *communicationAuthorityScopedEvidenceAuthorizer) ScopedEvidence(
	context.Context,
	auth.Request,
) (auth.ScopedEvidenceDecision, error) {
	a.typedCalls++
	return a.decision, nil
}

func (s *communicationAuthoritySourceRecorder) AuthorizeEvidence(
	_ context.Context,
	request auth.Request,
) auth.AuthorizationEvidence {
	s.calls++
	s.requests = append(s.requests, request)
	if s.trace != nil {
		*s.trace = append(*s.trace, "authorize")
	}
	return s.evidence
}

const (
	handoffRefTestSHA1   = "0123456789abcdef0123456789abcdef01234567"
	handoffRefTestSHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

type communicationReadinessStub struct {
	storeReady  bool
	sealerReady bool
	pumpReady   bool
	storeErr    error
	sealerErr   error
	pumpErr     error
	sealerCalls int
	cryptoCalls int
	trace       *[]string
	sealerCtx   context.Context
	useCtxErr   bool
}

func (s *communicationReadinessStub) CommunicationStoreReady(context.Context) (bool, error) {
	s.recordReadinessCall("store")
	return s.storeReady, s.storeErr
}

func (s *communicationReadinessStub) CommunicationContentSealerReady(
	ctx context.Context,
) (bool, error) {
	s.recordReadinessCall("sealer")
	s.sealerCalls++
	s.sealerCtx = ctx
	if s.useCtxErr && ctx.Err() != nil {
		return false, ctx.Err()
	}
	return s.sealerReady, s.sealerErr
}

func (s *communicationReadinessStub) CommunicationPumpReady(context.Context) (bool, error) {
	s.recordReadinessCall("pump")
	return s.pumpReady, s.pumpErr
}

func (s *communicationReadinessStub) recordReadinessCall(name string) {
	if s.trace != nil {
		*s.trace = append(*s.trace, name)
	}
}

func (s *communicationReadinessStub) Seal(context.Context, ContentAAD, []byte) ([]byte, string, error) {
	s.cryptoCalls++
	return nil, "seal-v1", nil
}

func (s *communicationReadinessStub) Open(context.Context, ContentAAD, []byte, string) ([]byte, error) {
	s.cryptoCalls++
	return nil, nil
}

func (s *communicationReadinessStub) Digest(context.Context, ContentAAD, []byte) ([]byte, string, error) {
	s.cryptoCalls++
	return nil, "digest-v1", nil
}

func (s *communicationReadinessStub) VerifyDigest(
	context.Context, ContentAAD, []byte, []byte, string,
) (bool, error) {
	s.cryptoCalls++
	return true, nil
}

func (*communicationReadinessStub) ResolveAudience(
	context.Context, DirectoryScopeRef, []AudienceSelector,
) (DirectorySnapshot, error) {
	return DirectorySnapshot{}, nil
}

func (*communicationReadinessStub) ResolveRecipient(
	context.Context, DirectoryScopeRef, RecipientRef,
) (RecipientSnapshot, error) {
	return RecipientSnapshot{}, nil
}

func (*communicationReadinessStub) ResolvePrincipal(
	context.Context, DirectoryScopeRef, CommunicationPrincipal,
) (PrincipalResolution, error) {
	return PrincipalResolution{}, nil
}

func (*communicationReadinessStub) AttestPublicationAudience(
	context.Context, PublicationAudienceRequest,
) (DirectorySnapshot, PublicationAudienceAttestation, error) {
	return DirectorySnapshot{}, PublicationAudienceAttestation{}, nil
}

func (*communicationReadinessStub) ResolveChannelGrantSubjects(
	context.Context, DirectoryScopeRef, CommunicationPrincipal,
) (ChannelGrantSubjectClosure, error) {
	return ChannelGrantSubjectClosure{}, nil
}

func (*communicationReadinessStub) AuthorizeEntityRead(
	context.Context, CommunicationPrincipal, EntityRef,
) (ReadWitness, error) {
	return ReadWitness{}, nil
}

func (*communicationReadinessStub) AuthorizeEntityOperation(
	context.Context, CommunicationPrincipal, EntityRef, CommunicationOperation,
) (ReadWitness, error) {
	return ReadWitness{}, nil
}

func (*communicationReadinessStub) Mint(
	context.Context, CommunicationSessionCredentialRequest,
) (CommunicationSessionCredential, error) {
	return CommunicationSessionCredential{}, nil
}

func (*communicationReadinessStub) Renew(
	context.Context, model.ID, CommunicationSessionCredentialRequest,
) (time.Time, error) {
	return time.Time{}, nil
}

func (*communicationReadinessStub) Revoke(
	context.Context, model.ID, CommunicationSessionCredentialRequest,
) error {
	return nil
}

func wireCommunicationReadiness(m *Module, stub *communicationReadinessStub, includePump bool) {
	m.CommunicationSessionCreds = stub
	func() { m.CommunicationSealer = stub; m.normalize() }()
	m.CommunicationDirectoryResolver = stub
	m.CommunicationAudienceAttestor = stub
	m.CommunicationGrantClosure = stub
	m.CommunicationReadAuthorizer = stub
	m.CommunicationOperationAuthorizer = stub
	m.CommunicationStoreReadiness = stub
	// PermissionsReady is the direct binder since 2026-08-26; without this every
	// readiness test using this helper would fail for the wrong reason.
	m.useCommunicationRequestAuthoritySources(
		&communicationAuthorityResolverRecorder{},
		&communicationAuthoritySourceRecorder{},
	)
	if includePump {
		m.CommunicationPumpReadiness = stub
	}
}

type communicationCapturedMigration struct {
	namespace string
	fs        fs.FS
}

type communicationCapturedInvariants struct {
	namespace string
	byEngine  map[store.Engine][]store.SchemaTrigger
}

type communicationSchemaCaptureRegistry struct {
	descriptors  []model.EntityDescriptor
	migrations   []communicationCapturedMigration
	invariants   []communicationCapturedInvariants
	rollouts     []store.RolloutControl
	initializers []store.WorkspaceInitializer
}

func (r *communicationSchemaCaptureRegistry) Register(d model.EntityDescriptor) error {
	r.descriptors = append(r.descriptors, d)
	return nil
}

func (r *communicationSchemaCaptureRegistry) Migrations(namespace string, migrations fs.FS) error {
	r.migrations = append(r.migrations, communicationCapturedMigration{namespace, migrations})
	return nil
}

func (r *communicationSchemaCaptureRegistry) SchemaInvariants(
	namespace string,
	byEngine map[store.Engine][]store.SchemaTrigger,
) error {
	copyByEngine := make(map[store.Engine][]store.SchemaTrigger, len(byEngine))
	for engineName, triggers := range byEngine {
		copyByEngine[engineName] = append([]store.SchemaTrigger(nil), triggers...)
	}
	r.invariants = append(r.invariants, communicationCapturedInvariants{namespace, copyByEngine})
	return nil
}

func (r *communicationSchemaCaptureRegistry) RolloutControl(control store.RolloutControl) error {
	r.rollouts = append(r.rollouts, control)
	return nil
}

func (r *communicationSchemaCaptureRegistry) WorkspaceInitializer(
	initializer store.WorkspaceInitializer,
) error {
	r.initializers = append(r.initializers, initializer)
	return nil
}

func communicationCaptureSchema(t *testing.T) *communicationSchemaCaptureRegistry {
	t.Helper()
	reg := &communicationSchemaCaptureRegistry{}
	if err := New().RegisterSchema(reg); err != nil {
		t.Fatalf("capture sessions schema: %v", err)
	}
	return reg
}

// communicationInvariantsThrough rewinds the LIVE declared invariant set to the
// state a build whose migrations stop at `tips` would have declared. A
// transition above the tip has no migration file to bind to, and the trigger's
// declared digest is the destination of the last transition that survives — so
// dropping one must also rewind the digest to that transition's prestate.
//
// It is derived rather than listed on purpose: every trigger transition added
// afterwards used to require editing two hand-written digests here, and a lot
// that forgot got "transition vNN must bind to exactly one migration file" from
// a test about something else entirely.
func communicationInvariantsThrough(
	live map[store.Engine][]store.SchemaTrigger,
	tips map[store.Engine]int,
) map[store.Engine][]store.SchemaTrigger {
	invariants := communicationCloneSchemaInvariants(live)
	for engineName, triggers := range invariants {
		tip, bounded := tips[engineName]
		if !bounded {
			continue
		}
		for i, trigger := range triggers {
			kept := trigger.Transitions[:0:0]
			for _, transition := range trigger.Transitions {
				if transition.MigrationVersion > tip {
					if len(kept) == len(trigger.Transitions) {
						break
					}
					trigger.DefinitionSHA256 = transition.PreviousDefinitionSHA256
					break
				}
				kept = append(kept, transition)
			}
			trigger.Transitions = kept
			invariants[engineName][i] = trigger
		}
	}
	return invariants
}

func communicationCloneSchemaInvariants(
	source map[store.Engine][]store.SchemaTrigger,
) map[store.Engine][]store.SchemaTrigger {
	cloned := make(map[store.Engine][]store.SchemaTrigger, len(source))
	for engineName, triggers := range source {
		cloned[engineName] = make([]store.SchemaTrigger, len(triggers))
		for i, trigger := range triggers {
			trigger.Transitions = make([]store.SchemaTriggerTransition, len(trigger.Transitions))
			for j, transition := range triggers[i].Transitions {
				trigger.Transitions[j] = transition
				if transition.PostgresFunctionIdentity != nil {
					identity := *transition.PostgresFunctionIdentity
					trigger.Transitions[j].PostgresFunctionIdentity = &identity
				}
			}
			cloned[engineName][i] = trigger
		}
	}
	return cloned
}

// bindStoreStanding binds the store's own authenticator as m's standing port,
// the port the composition binds at boot, so the module's fenced writers read
// the standing of the accounts they name. With no port they refuse any write
// naming an account.
func bindStoreStanding(m *Module, st store.Store) {
	m.UseStanding(auth.NewAuthenticator(st, nil))
}

func communicationSchemaNow() time.Time {
	return time.Date(2026, time.August, 15, 12, 0, 0, 0, time.UTC)
}

type communicationSchemaBackend struct {
	name       string
	engineName store.Engine
	dsn        string
	// ownerDSN, when set, opens the store in the split-owner topology
	// (store.Config.OwnerDSN): the owner role runs DDL and the application
	// role holds DML only. Empty for every existing backend, which keeps the
	// single-role PostgreSQL leg and the SQLite leg exactly as they were.
	ownerDSN string
	// registerSchema, when set, opens the estate through a registration OTHER
	// than the live one — the historical tips communicationMigrationThrough and
	// communicationInvariantsThrough build. It is what lets a control write a row
	// that was valid under the PREVIOUS schema and then meet the upgrade. Nil for
	// every existing backend, which keeps them on New().RegisterSchema.
	registerSchema func(store.ExtensionRegistry) error
}

func communicationSchemaBackends(t *testing.T) []communicationSchemaBackend {
	t.Helper()
	result := []communicationSchemaBackend{{
		name: "sqlite", engineName: store.EngineSQLite,
		dsn: filepath.Join(t.TempDir(), "communication.db"),
	}}
	if enginetest.PostgresAvailable(t) {
		pg := enginetest.IsolatedPostgres(t)
		result = append(result, communicationSchemaBackend{
			name: "postgres", engineName: store.EnginePostgres, dsn: pg.App,
		})
	} else {
		t.Logf("%s unset: PostgreSQL communication backend NOT exercised", enginetest.EnvSuperuserDSN)
	}
	return result
}

type communicationSchemaFixture struct {
	m         *Module
	st        store.Store
	tenant    model.TenantID
	workspace model.ID
}

func communicationOpenFixture(t *testing.T, backend communicationSchemaBackend) communicationSchemaFixture {
	return communicationOpenFixtureWithClock(t, backend, &testClock{now: communicationSchemaNow()})
}

func communicationOpenFixtureWithClock(
	t *testing.T,
	backend communicationSchemaBackend,
	clock model.Clock,
) communicationSchemaFixture {
	t.Helper()
	ctx := context.Background()
	m := New()
	cfg := store.Config{
		Engine: backend.engineName, DSN: backend.dsn, OwnerDSN: backend.ownerDSN,
		Debug: true, Clock: clock,
	}
	var (
		st  store.Store
		err error
	)
	if backend.registerSchema == nil {
		st, err = openSessionsTemplateStore(ctx, t, cfg, m.RegisterSchema)
	} else {
		st, err = engine.Open(ctx, cfg, backend.registerSchema)
	}
	if err != nil {
		t.Fatalf("open %s: %v", backend.name, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(ctx); err != nil {
			return err
		}
		org, err := sys.CreateOrg(ctx, model.Org{
			Name: "Communication schema", Slug: "communication-schema", Status: model.StatusActive,
		})
		if err == nil {
			tenant = org.TenantID
		}
		return err
	}); err != nil {
		t.Fatalf("create %s tenant: %v", backend.name, err)
	}
	m.UseData(api.NewModuleData(st))
	bindStoreStanding(m, st)
	bindCommunicationGuardFixture(m, st)
	var workspace model.ID
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		value, err := sc.DefaultWorkspace(ctx)
		if err == nil {
			workspace = value.ID
		}
		return err
	}); err != nil {
		t.Fatalf("default workspace: %v", err)
	}
	return communicationSchemaFixture{m: m, st: st, tenant: tenant, workspace: workspace}
}

type protocolBindingCatalogRegistry struct {
	store.ExtensionRegistry
}

func (r protocolBindingCatalogRegistry) Register(descriptor model.EntityDescriptor) error {
	if descriptor.Kind == protocolBindingSpecKind || descriptor.Kind == protocolBindingKind {
		descriptor.RetainOnTenantDrop = false
	}
	return r.ExtensionRegistry.Register(descriptor)
}

func protocolBindingCatalogSchema(reg store.ExtensionRegistry) error {
	return New().RegisterSchema(protocolBindingCatalogRegistry{ExtensionRegistry: reg})
}

func protocolBindingDeclaredDigest(engineName store.Engine, triggerName string) string {
	for _, invariant := range protocolBindingSchemaInvariants()[engineName] {
		if invariant.Name == triggerName {
			return invariant.DefinitionSHA256
		}
	}
	return ""
}

func protocolBindingAssertCatalogDigest(
	t *testing.T,
	engineName store.Engine,
	triggerName, definition string,
) {
	t.Helper()
	sum := sha256.Sum256([]byte(definition))
	got := hex.EncodeToString(sum[:])
	t.Logf("%s %s %s", engineName, triggerName, got)
	if want := protocolBindingDeclaredDigest(engineName, triggerName); want != "" && got != want {
		t.Errorf("%s %s catalog digest = %s, declared %s", engineName, triggerName, got, want)
	}
}

func channelAdministrationIndex(
	t *testing.T,
	descriptor model.EntityDescriptor,
	name string,
) model.IndexSpec {
	t.Helper()
	for index := range descriptor.Indexes {
		if descriptor.Indexes[index].Name == name {
			return descriptor.Indexes[index]
		}
	}
	t.Fatalf("%s is not declared on %s", name, descriptor.Kind)
	return model.IndexSpec{}
}

// communicationChannelGrantIndexDefinitions reads the ChannelGrant indexes the
// REAL database created, from the engine's own catalog. It is not a re-reading
// of the descriptor: a declared index that the reconciler never issued would
// pass a descriptor assertion and fail here.
func communicationChannelGrantIndexDefinitions(
	t *testing.T,
	backend communicationSchemaBackend,
) map[string]string {
	t.Helper()
	driver, query := "sqlite", `
SELECT name, COALESCE(sql, '')
FROM sqlite_schema
WHERE type = 'index' AND tbl_name = 'sessions_channel_grant'`
	if backend.engineName == store.EnginePostgres {
		driver, query = "pgx", `
SELECT indexname, indexdef
FROM pg_indexes
WHERE schemaname = current_schema() AND tablename = 'sessions_channel_grant'`
	}
	raw, err := sql.Open(driver, backend.dsn)
	if err != nil {
		t.Fatalf("open %s catalog: %v", backend.name, err)
	}
	defer raw.Close() //nolint:errcheck
	rows, err := raw.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatalf("read %s index catalog: %v", backend.name, err)
	}
	defer rows.Close() //nolint:errcheck
	out := map[string]string{}
	for rows.Next() {
		var name, definition string
		if err := rows.Scan(&name, &definition); err != nil {
			t.Fatalf("scan %s index catalog: %v", backend.name, err)
		}
		out[name] = definition
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %s index catalog: %v", backend.name, err)
	}
	return out
}

// communicationIndexColumns extracts the ordered column list from an engine's
// own CREATE INDEX text. Both engines render exactly one parenthesised column
// group, and comparing the parsed list — rather than searching for substrings —
// is what stops "id" from matching inside "tenant_id".
func communicationIndexColumns(t *testing.T, engine, name, definition string) []string {
	t.Helper()
	open := strings.Index(definition, "(")
	closeAt := strings.LastIndex(definition, ")")
	if open < 0 || closeAt <= open {
		t.Fatalf("%s: index %q has no column group: %s", engine, name, definition)
	}
	parts := strings.Split(definition[open+1:closeAt], ",")
	columns := make([]string, 0, len(parts))
	for _, part := range parts {
		column := strings.TrimSpace(part)
		if column == "" {
			t.Fatalf("%s: index %q has an empty column: %s", engine, name, definition)
		}
		columns = append(columns, column)
	}
	return columns
}

var communicationTestNow = time.Date(2026, 8, 14, 18, 0, 0, 0, time.UTC)

type communicationSealerPortOnly struct {
	cryptoCalls int
}

func (s *communicationSealerPortOnly) Seal(
	context.Context, ContentAAD, []byte,
) ([]byte, string, error) {
	s.cryptoCalls++
	return nil, "seal-v1", nil
}

func (s *communicationSealerPortOnly) Open(
	context.Context, ContentAAD, []byte, string,
) ([]byte, error) {
	s.cryptoCalls++
	return nil, nil
}

func (s *communicationSealerPortOnly) Digest(
	context.Context, ContentAAD, []byte,
) ([]byte, string, error) {
	s.cryptoCalls++
	return nil, "digest-v1", nil
}

func (s *communicationSealerPortOnly) VerifyDigest(
	context.Context, ContentAAD, []byte, []byte, string,
) (bool, error) {
	s.cryptoCalls++
	return true, nil
}

func allCommunicationReadinessComponents() CommunicationReadinessComponents {
	return CommunicationReadinessComponents{
		StoreReady:       true,
		IssuerReady:      true,
		SealerReady:      true,
		ResolverReady:    true,
		PermissionsReady: true,
		PumpReady:        true,
	}
}

func setCommunicationReadinessComponent(
	components *CommunicationReadinessComponents,
	dependency CommunicationReadinessDependency,
	ready bool,
) {
	switch dependency {
	case CommunicationReadinessStore:
		components.StoreReady = ready
	case CommunicationReadinessIssuer:
		components.IssuerReady = ready
	case CommunicationReadinessSealer:
		components.SealerReady = ready
	case CommunicationReadinessResolver:
		components.ResolverReady = ready
	case CommunicationReadinessPermissions:
		components.PermissionsReady = ready
	case CommunicationReadinessPump:
		components.PumpReady = ready
	}
}

type communicationSchemaEntity struct {
	kind       model.Kind
	table      string
	appendOnly bool
}

var communicationSchemaEntities = []communicationSchemaEntity{
	{channelKind, channelTable, false},
	{channelGrantKind, channelGrantTable, false},
	{channelSubscriptionKind, channelSubscriptionTable, false},
	{channelLabelDefinitionKind, channelLabelDefinitionTable, false},
	{channelRouteKind, channelRouteTable, false},
	{communicationEndpointKind, communicationEndpointTable, false},
	{messageKind, messageTable, false},
	{messageAudienceKind, messageAudienceTable, true},
	{messageAudienceRecipientKind, messageAudienceRecipientTable, true},
	{messageDeliveryKind, messageDeliveryTable, false},
	{inboxCursorKind, inboxCursorTable, false},
	{inboxCursorBarrierKind, inboxCursorBarrierTable, false},
	{messageAckKind, messageAckTable, true},
	{communicationGuardKind, communicationGuardTable, false},
	{decisionRequestKind, decisionRequestTable, false},
	{decisionResponseKind, decisionResponseTable, true},
	{handoffKind, handoffTable, false},
	{deliveryDispatchKind, deliveryDispatchTable, false},
	{deliveryAttemptKind, deliveryAttemptTable, false},
	{communicationCommandKind, communicationCommandTable, true},
}

var communicationLegacyDescriptorKinds = map[model.Kind]struct{}{
	liveKind: {}, timelineKind: {}, templateKind: {}, runKind: {}, runEventKind: {},
	identityKind: {}, aliasKind: {}, claimKind: {}, workspaceKind: {},
	workItemKind: {}, workDependencyKind: {}, workAcceptanceKind: {}, workDecisionKind: {},
	workDecisionHeadKind: {}, workLeaseKind: {}, workCommandKind: {}, workEventKind: {},
	workOutboxKind: {}, workGuardKind: {},
}

var protocolBindingDescriptorKinds = map[model.Kind]string{
	protocolBindingSpecKind:        protocolBindingSpecTable,
	protocolBindingKind:            protocolBindingTable,
	protocolInterruptKind:          protocolInterruptTable,
	protocolReplayGuardKind:        protocolReplayGuardTable,
	protocolSubscriptionCursorKind: protocolSubscriptionCursorTable,
	protocolSubscriptionEventKind:  protocolSubscriptionEventTable,
}

// providerProfileDescriptorKinds is the B1 provider-instance manifest: profiles,
// source bindings, scoped aliases, provider records and the account-home journal.
// These descriptors are absent from the K1/K2 legacy fixture and are separate
// from the exact twenty K3 and six K5 descriptors. The first three use the LIVE
// indexes from migrations 0093-0095 (SQLite)/0021-0023 (PostgreSQL); provider records
// and account-home operations declare their unique indexes on their descriptors.
// New kinds must be listed explicitly; an unknown kind still fails the inventory.
var providerProfileDescriptorKinds = map[model.Kind]string{
	providerProfileKind:      providerProfileTable,
	providerBindingKind:      providerBindingTable,
	providerAliasKind:        providerAliasTable,
	providerRecordKind:       providerRecordTable,
	accountHomeOperationKind: accountHomeOperationTable,
}

// personalStateDescriptorKinds is the manifest of the state a person makes: their own
// pins and snooze and done marks on operated sessions, the messages they
// queue for a session's tool, and the share links
// they make of a folder (written by Business only), and the run shares an owner makes with a
// guest and the guest's proposals on them (collaboration storage, collaboration_schema.go), and
// the browsers they registered to be told in by Web Push.
// The prompts they save for themselves and for a folder are quick_commands.go's.
// Like B1 and K5 it is absent from the pre-K3 schema the upgrade tests reopen from, and a new
// kind must be listed here.
var personalStateDescriptorKinds = map[model.Kind]string{
	limitResumeSettingsKind: "sessions_limit_resume_settings",
	runPinKind:              runPinTable,
	runMarkKind:             runMarkTable,
	pushSubscriptionKind:    pushSubscriptionTable,
	shareKind:               shareTable,
	"sessions.share":        "sessions_share",
	"sessions.proposal":     "sessions_proposal",
	runQueueKind:            runQueueTable,
	runTurnKind:             "sessions_run_turn",
	runDelegationKind:       runDelegationTable,
	folderActivityKind:      "sessions_folder_activity",
	runShipCommitKind:       "sessions_run_ship_commits",
	scheduleKind:            scheduleTable,
	scheduleRunKind:         scheduleRunTable,
	threadBridgeKind:        threadBridgeTable,
	threadBridgeEventKind:   threadBridgeEventTable,
	quickCommandKind:        quickCommandTable,
	workspaceCommandKind:    workspaceCommandTable,
}

// workAttachmentDescriptorKinds is the manifest of the sessions attached to a work item,
// each attachment a row of its own (work_attachments.go). Like B1, K5 and a person's state
// it is absent from the pre-K3 schema the upgrade tests reopen from, and a new kind must be
// listed here.
var workAttachmentDescriptorKinds = map[model.Kind]string{
	workAttachmentKind: "sessions_work_session_attachment",
}

// storedRestrictionDescriptorKinds is the manifest of what keeps a restriction stored under
// Olivares AI Business holding below it: the fact that the organization's providers are given
// by assignment (provider_assignment_fact.go) and the record of an administrator's lift of a
// stored control (stored_controls.go). Like B1, K5, a person's state and work attachments it is
// absent from the pre-K3 schema the upgrade tests reopen from, and a new kind must be listed here.
var storedRestrictionDescriptorKinds = map[model.Kind]string{
	providerAssignmentKind: providerAssignmentTable,
	storedControlLiftKind:  storedControlLiftTable,
}

// netfolderDescriptorKinds is the manifest of registered network folders (T10).
// Kept in every build so stored folders remain readable and removable below Engineer.
var netfolderDescriptorKinds = map[model.Kind]string{
	netfolderKind: netfolderTable,
}

func communicationEntityByKind() map[model.Kind]communicationSchemaEntity {
	entities := make(map[model.Kind]communicationSchemaEntity, len(communicationSchemaEntities))
	for _, entity := range communicationSchemaEntities {
		entities[entity.kind] = entity
	}
	return entities
}

func communicationTables() map[string]bool {
	tables := make(map[string]bool, len(communicationSchemaEntities))
	for _, entity := range communicationSchemaEntities {
		tables[entity.table] = true
	}
	return tables
}

func communicationDescriptorFields(descriptor model.EntityDescriptor) map[string]model.FieldSpec {
	fields := make(map[string]model.FieldSpec, len(descriptor.Fields))
	for _, field := range descriptor.Fields {
		fields[field.Name] = field
	}
	return fields
}

func communicationRequireFields(
	t *testing.T,
	descriptor model.EntityDescriptor,
	names ...string,
) {
	t.Helper()
	fields := communicationDescriptorFields(descriptor)
	for _, name := range names {
		if _, ok := fields[name]; !ok {
			t.Errorf("%s is missing required field %q", descriptor.Kind, name)
		}
	}
}

func communicationSQLiteMigrationNames() []string {
	entity := []string{
		"0033_channel_guard_ins.sql", "0034_channel_guard_upd.sql",
		"0035_channel_grant_guard_ins.sql", "0036_channel_grant_guard_upd.sql",
		"0037_channel_subscription_guard_ins.sql", "0038_channel_subscription_guard_upd.sql",
		"0039_channel_label_definition_guard_ins.sql", "0040_channel_label_definition_guard_upd.sql",
		"0041_channel_route_guard_ins.sql", "0042_channel_route_guard_upd.sql",
		"0043_communication_endpoint_guard_ins.sql", "0044_communication_endpoint_guard_upd.sql",
		"0045_message_guard_ins.sql", "0046_message_guard_upd.sql",
		"0047_message_audience_guard_ins.sql",
		"0048_message_audience_recipient_guard_ins.sql",
		"0049_message_delivery_guard_ins.sql", "0050_message_delivery_guard_upd.sql",
		"0051_inbox_cursor_guard_ins.sql", "0052_inbox_cursor_guard_upd.sql",
		"0053_inbox_cursor_barrier_guard_ins.sql", "0054_inbox_cursor_barrier_guard_upd.sql",
		"0055_message_ack_guard_ins.sql",
		"0056_communication_guard_guard_ins.sql", "0057_communication_guard_guard_upd.sql",
		"0058_decision_request_guard_ins.sql", "0059_decision_request_guard_upd.sql",
		"0060_decision_response_guard_ins.sql",
		"0061_work_handoff_guard_ins.sql", "0062_work_handoff_guard_upd.sql",
		"0063_delivery_dispatch_guard_ins.sql", "0064_delivery_dispatch_guard_upd.sql",
		"0065_delivery_attempt_guard_ins.sql", "0066_delivery_attempt_guard_upd.sql",
		"0067_communication_command_guard_ins.sql",
	}
	mutable := []string{
		"channel", "channel_grant", "channel_subscription", "channel_label_definition",
		"channel_route", "communication_endpoint", "message", "message_delivery",
		"inbox_cursor", "inbox_cursor_barrier", "communication_guard", "decision_request",
		"work_handoff", "delivery_dispatch", "delivery_attempt",
	}
	for i, name := range mutable {
		entity = append(entity, fmt.Sprintf("%04d_%s_no_delete.sql", 68+i, name))
	}
	return append(entity,
		"0083_drop_work_event_guard_ins.sql",
		"0084_work_event_message_guard_ins.sql",
		"0085_communication_command_cursor_projection.sql",
		"0086_communication_command_cursor_projection_canonical_keys.sql",
		"0087_protocol_binding_spec_guard_ins.sql",
		"0088_protocol_binding_spec_guard_upd.sql",
		"0089_protocol_binding_guard_ins.sql",
		"0090_protocol_binding_guard_upd.sql",
		"0091_protocol_binding_spec_no_delete.sql",
		"0092_protocol_binding_no_delete.sql",
		// B1 (see providerProfileDescriptorKinds).
		"0093_live_scope_ref_uniq.sql",
		"0094_contract_live_ref_uniq.sql",
		"0095_live_canonical_sid_uniq.sql",
		// OT-V: the two halves of the accepted-state lease-effect rule.
		"0096_work_handoff_vacant_transfer_ins.sql",
		"0097_work_handoff_vacant_transfer_upd.sql",
		"0098_provider_account_name_uniq.sql",
		"0099_workspace_resources.sql",
		"0100_live_run_lineage_backfill.sql",
		// A removed work item or run takes its session attachments with it.
		"0101_work_session_attachment_cleanup.sql",
		// T10 network folders: unique host mount point per tenant.
		"0102_network_folders.sql",
		"0103_session_schedules.sql",
		"0104_thread_bridges.sql",
	)
}

func communicationMigrationNames(t *testing.T, migrations fs.FS, engineName string) []string {
	t.Helper()
	entries, err := fs.ReadDir(migrations, engineName)
	if err != nil {
		t.Fatalf("read %s migrations: %v", engineName, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

func migrationNamesAfter(names []string, tip int) []string {
	var after []string
	for _, name := range names {
		version, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err == nil && version > tip {
			after = append(after, name)
		}
	}
	return after
}

type communicationSchemaCredentialSource struct{}

func (communicationSchemaCredentialSource) Mint(
	context.Context,
	CommunicationSessionCredentialRequest,
) (CommunicationSessionCredential, error) {
	return CommunicationSessionCredential{}, errors.New("not called")
}

func (communicationSchemaCredentialSource) Renew(
	context.Context,
	model.ID,
	CommunicationSessionCredentialRequest,
) (time.Time, error) {
	return time.Time{}, errors.New("not called")
}

func (communicationSchemaCredentialSource) Revoke(
	context.Context,
	model.ID,
	CommunicationSessionCredentialRequest,
) error {
	return errors.New("not called")
}

func communicationDescriptor(
	t *testing.T,
	reg *communicationSchemaCaptureRegistry,
	kind model.Kind,
) model.EntityDescriptor {
	t.Helper()
	for _, descriptor := range reg.descriptors {
		if descriptor.Kind == kind {
			return descriptor
		}
	}
	t.Fatalf("descriptor %s not registered", kind)
	return model.EntityDescriptor{}
}

func communicationOpenAndClose(
	t *testing.T,
	engineName store.Engine,
	dsn string,
	register func(store.ExtensionRegistry) error,
) {
	t.Helper()
	st, err := engine.Open(context.Background(), store.Config{
		Engine: engineName, DSN: dsn, Debug: true,
	}, register)
	if err != nil {
		t.Fatalf("open %s: %v", engineName, err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close %s: %v", engineName, err)
	}
}

func communicationK2Registration(
	t *testing.T,
	live *communicationSchemaCaptureRegistry,
) func(store.ExtensionRegistry) error {
	t.Helper()
	if len(live.migrations) != 1 || len(live.invariants) != 1 {
		t.Fatalf("live sessions registration = %d migrations/%d invariants, want 1/1",
			len(live.migrations), len(live.invariants))
	}
	commKinds := communicationEntityByKind()
	legacyDescriptors := make([]model.EntityDescriptor, 0, len(live.descriptors)-20)
	for _, descriptor := range live.descriptors {
		if _, communication := commKinds[descriptor.Kind]; communication {
			continue
		}
		if _, protocol := protocolBindingDescriptorKinds[descriptor.Kind]; protocol {
			continue
		}
		if _, profile := providerProfileDescriptorKinds[descriptor.Kind]; profile {
			continue // B1, like K5: not part of the pre-K3 schema this reopens from
		}
		if _, personal := personalStateDescriptorKinds[descriptor.Kind]; personal {
			continue // a person's pins and marks: not part of the pre-K3 schema either
		}
		if _, attachment := workAttachmentDescriptorKinds[descriptor.Kind]; attachment {
			continue // a work item's session attachments: not part of the pre-K3 schema either
		}
		if _, restriction := storedRestrictionDescriptorKinds[descriptor.Kind]; restriction {
			continue // what keeps a stored restriction holding: not part of the pre-K3 schema either
		}
		if _, nf := netfolderDescriptorKinds[descriptor.Kind]; nf {
			continue // T10 network folders: not part of the pre-K3 schema either
		}
		if _, legacy := communicationLegacyDescriptorKinds[descriptor.Kind]; !legacy {
			t.Fatalf("unexpected descriptor %s cannot be classified as K2, K3, K5, B1, personal state, work attachment or stored restriction", descriptor.Kind)
		}
		legacyDescriptors = append(legacyDescriptors, descriptor)
	}
	if len(legacyDescriptors) != len(communicationLegacyDescriptorKinds) {
		t.Fatalf("legacy descriptor count = %d, want %d", len(legacyDescriptors), len(communicationLegacyDescriptorKinds))
	}
	legacyMigrations := communicationMigrationPrefix(t, live.migrations[0].fs)
	legacyInvariants := communicationK2Invariants(t, live.invariants[0].byEngine)
	rollouts := append([]store.RolloutControl(nil), live.rollouts...)

	return func(reg store.ExtensionRegistry) error {
		for _, descriptor := range legacyDescriptors {
			if err := reg.Register(descriptor); err != nil {
				return err
			}
		}
		for _, rollout := range rollouts {
			if err := reg.RolloutControl(rollout); err != nil {
				return err
			}
		}
		if err := reg.Migrations(Namespace, legacyMigrations); err != nil {
			return err
		}
		return reg.SchemaInvariants(Namespace, legacyInvariants)
	}
}

func communicationMigrationPrefix(t *testing.T, source fs.FS) fstest.MapFS {
	return communicationMigrationThrough(t, source, map[string]int{"postgres": 11, "sqlite": 32})
}

func communicationMigrationThrough(
	t *testing.T,
	source fs.FS,
	tips map[string]int,
) fstest.MapFS {
	t.Helper()
	result := fstest.MapFS{}
	for engineName, tip := range tips {
		entries, err := fs.ReadDir(source, engineName)
		if err != nil {
			t.Fatalf("read %s K2 migration source: %v", engineName, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
				continue
			}
			version, err := strconv.Atoi(strings.SplitN(entry.Name(), "_", 2)[0])
			if err != nil {
				t.Fatalf("parse migration %s: %v", entry.Name(), err)
			}
			if version > tip {
				continue
			}
			name := path.Join(engineName, entry.Name())
			body, err := fs.ReadFile(source, name)
			if err != nil {
				t.Fatalf("read migration %s: %v", name, err)
			}
			result[name] = &fstest.MapFile{Data: body, Mode: 0o444}
		}
	}
	return result
}

func communicationPreCursorReceiptRegistration(
	t *testing.T,
	live *communicationSchemaCaptureRegistry,
) func(store.ExtensionRegistry) error {
	t.Helper()
	if len(live.migrations) != 1 || len(live.invariants) != 1 {
		t.Fatalf("live sessions registration = %d migrations/%d invariants, want 1/1",
			len(live.migrations), len(live.invariants))
	}
	migrations := communicationMigrationThrough(t, live.migrations[0].fs, map[string]int{
		"postgres": 17,
		"sqlite":   84,
	})
	invariants := communicationInvariantsThrough(live.invariants[0].byEngine, map[store.Engine]int{
		store.EnginePostgres: 17,
		store.EngineSQLite:   84,
	})
	return communicationPreK5CapturedRegistration(live, migrations, invariants)
}

func communicationPreCanonicalCursorReceiptRegistration(
	t *testing.T,
	live *communicationSchemaCaptureRegistry,
) func(store.ExtensionRegistry) error {
	t.Helper()
	if len(live.migrations) != 1 || len(live.invariants) != 1 {
		t.Fatalf("live sessions registration = %d migrations/%d invariants, want 1/1",
			len(live.migrations), len(live.invariants))
	}
	migrations := communicationMigrationThrough(t, live.migrations[0].fs, map[string]int{
		"postgres": 18,
		"sqlite":   85,
	})
	invariants := communicationInvariantsThrough(live.invariants[0].byEngine, map[store.Engine]int{
		store.EnginePostgres: 18,
		store.EngineSQLite:   85,
	})
	return communicationPreK5CapturedRegistration(live, migrations, invariants)
}

func communicationPreK5CapturedRegistration(
	live *communicationSchemaCaptureRegistry,
	migrations fs.FS,
	invariants map[store.Engine][]store.SchemaTrigger,
) func(store.ExtensionRegistry) error {
	historical := *live
	historical.descriptors = make([]model.EntityDescriptor, 0, len(live.descriptors))
	protocolTables := make(map[string]bool, len(protocolBindingDescriptorKinds))
	for _, table := range protocolBindingDescriptorKinds {
		protocolTables[table] = true
	}
	for _, descriptor := range live.descriptors {
		if _, protocol := protocolBindingDescriptorKinds[descriptor.Kind]; protocol {
			continue
		}
		historical.descriptors = append(historical.descriptors, descriptor)
	}

	historicalInvariants := make(map[store.Engine][]store.SchemaTrigger, len(invariants))
	for engineName, triggers := range invariants {
		for _, trigger := range triggers {
			if protocolTables[trigger.Table] {
				continue
			}
			historicalInvariants[engineName] = append(historicalInvariants[engineName], trigger)
		}
	}
	return communicationCapturedRegistration(&historical, migrations, historicalInvariants)
}

func communicationCapturedRegistration(
	live *communicationSchemaCaptureRegistry,
	migrations fs.FS,
	invariants map[store.Engine][]store.SchemaTrigger,
) func(store.ExtensionRegistry) error {
	descriptors := append([]model.EntityDescriptor(nil), live.descriptors...)
	rollouts := append([]store.RolloutControl(nil), live.rollouts...)
	initializers := append([]store.WorkspaceInitializer(nil), live.initializers...)
	return func(reg store.ExtensionRegistry) error {
		for _, descriptor := range descriptors {
			if err := reg.Register(descriptor); err != nil {
				return err
			}
		}
		for _, rollout := range rollouts {
			if err := reg.RolloutControl(rollout); err != nil {
				return err
			}
		}
		for _, initializer := range initializers {
			if err := reg.WorkspaceInitializer(initializer); err != nil {
				return err
			}
		}
		if err := reg.Migrations(Namespace, migrations); err != nil {
			return err
		}
		return reg.SchemaInvariants(Namespace, invariants)
	}
}

func communicationK2Invariants(
	t *testing.T,
	live map[store.Engine][]store.SchemaTrigger,
) map[store.Engine][]store.SchemaTrigger {
	t.Helper()
	legacyEventDigests := map[store.Engine]map[string]string{
		store.EnginePostgres: {
			"sessions_work_event_guard": "cc3befb97b7a35a92abc3d6c5ded62b865bf44e1d1e803ef2a1d0df065e91127",
		},
		store.EngineSQLite: {
			"sessions_work_event_guard_ins": "1cfb4914780db893087113a12b0669e50f169cd806be3c3b2539532ea6ae8701",
			"sessions_work_event_guard_upd": "f1d0623bab66af6b5f85dd12afa5340e6454e9537b3de48bdc36dbf262e97333",
		},
	}
	tables := communicationTables()
	for _, table := range protocolBindingDescriptorKinds {
		tables[table] = true
	}
	result := make(map[store.Engine][]store.SchemaTrigger, len(live))
	for _, engineName := range store.SupportedEngines() {
		for _, invariant := range live[engineName] {
			if tables[invariant.Table] {
				continue
			}
			if invariant.Table == workEventTable {
				digest, ok := legacyEventDigests[engineName][invariant.Name]
				if !ok {
					continue
				}
				invariant.DefinitionSHA256 = digest
			}
			result[engineName] = append(result[engineName], invariant)
		}
		for name, digest := range legacyEventDigests[engineName] {
			found := false
			for _, invariant := range result[engineName] {
				found = found || (invariant.Table == workEventTable && invariant.Name == name)
			}
			if !found {
				result[engineName] = append(result[engineName], store.SchemaTrigger{
					Name: name, Table: workEventTable, DefinitionSHA256: digest,
				})
			}
		}
	}
	return result
}

func communicationAssertMigrationTip(t *testing.T, engineName store.Engine, dsn string, want int) {
	t.Helper()
	driver := "sqlite"
	placeholder := "?"
	if engineName == store.EnginePostgres {
		driver, placeholder = "pgx", "$1"
	}
	raw, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	var got int
	if err := raw.QueryRowContext(context.Background(),
		"SELECT COALESCE(MAX(version), 0) FROM schema_migrations_mod_sessions WHERE version <= "+placeholder,
		want,
	).Scan(&got); err != nil {
		t.Fatalf("read %s sessions migration tip: %v", engineName, err)
	}
	if got != want {
		t.Fatalf("%s sessions migration tip = %d, want %d", engineName, got, want)
	}
}

func communicationSQLiteCatalog(t *testing.T, dsn string) []string {
	t.Helper()
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	tables := communicationTables()
	tables[workEventTable] = true
	rows, err := raw.QueryContext(context.Background(), `
SELECT type, name, tbl_name, COALESCE(sql, '')
FROM sqlite_schema
ORDER BY type, tbl_name, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck
	var catalog []string
	for rows.Next() {
		var objectType, name, table, definition string
		if err := rows.Scan(&objectType, &name, &table, &definition); err != nil {
			t.Fatal(err)
		}
		if !tables[table] || (table == workEventTable && !strings.Contains(name, "work_event_guard")) {
			continue
		}
		catalog = append(catalog, strings.Join([]string{objectType, table, name, definition}, "\x00"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return append(catalog, communicationMigrationLedger(t, raw)...)
}

func communicationPostgresCatalog(t *testing.T, dsn string) []string {
	t.Helper()
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	tables := communicationTables()
	tableNames := make([]string, 0, len(tables))
	for table := range tables {
		tableNames = append(tableNames, table)
	}
	sort.Strings(tableNames)
	quoted := make([]string, len(tableNames))
	for i, table := range tableNames {
		quoted[i] = "'" + table + "'"
	}
	in := strings.Join(quoted, ",")
	queries := []string{
		`SELECT 'column', table_name, column_name,
data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name IN (` + in + `)`,
		`SELECT 'index', tablename, indexname, indexdef
FROM pg_indexes
WHERE schemaname = current_schema() AND tablename IN (` + in + `)`,
		`SELECT 'policy', tablename, policyname,
COALESCE(qual, '') || ':' || COALESCE(with_check, '')
FROM pg_policies
WHERE schemaname = current_schema() AND tablename IN (` + in + `)`,
		`SELECT 'trigger', c.relname, t.tgname,
t.tgenabled::text || ':' || pg_catalog.pg_get_triggerdef(t.oid, false) || ':' ||
pg_catalog.pg_get_functiondef(t.tgfoid)
FROM pg_catalog.pg_trigger t
JOIN pg_catalog.pg_class c ON c.oid = t.tgrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND NOT t.tgisinternal
AND (c.relname IN (` + in + `) OR
     (c.relname = 'sessions_work_event' AND t.tgname = 'sessions_work_event_guard'))`,
	}
	var catalog []string
	for _, query := range queries {
		rows, err := raw.QueryContext(context.Background(), query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var objectType, table, name, definition string
			if err := rows.Scan(&objectType, &table, &name, &definition); err != nil {
				_ = rows.Close()
				t.Fatal(err)
			}
			catalog = append(catalog, strings.Join([]string{objectType, table, name, definition}, "\x00"))
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(catalog)
	return append(catalog, communicationMigrationLedger(t, raw)...)
}

func communicationMigrationLedger(t *testing.T, raw *sql.DB) []string {
	t.Helper()
	rows, err := raw.QueryContext(context.Background(), `
SELECT version, name, phase, COALESCE(reverted_at, '')
FROM schema_migrations_mod_sessions
ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck
	var ledger []string
	for rows.Next() {
		var version int
		var name, phase, reverted string
		if err := rows.Scan(&version, &name, &phase, &reverted); err != nil {
			t.Fatal(err)
		}
		ledger = append(ledger, fmt.Sprintf("migration\x00%04d\x00%s\x00%s\x00%s", version, name, phase, reverted))
	}
	return ledger
}

func communicationSQLiteTriggerDigest(t *testing.T, dsn, name string) string {
	t.Helper()
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	var definition string
	if err := raw.QueryRowContext(context.Background(),
		"SELECT sql FROM sqlite_schema WHERE type='trigger' AND name=?",
		name,
	).Scan(&definition); err != nil {
		t.Fatalf("read SQLite trigger %s: %v", name, err)
	}
	digest := sha256.Sum256([]byte(definition))
	return hex.EncodeToString(digest[:])
}

func communicationPostgresTriggerDigest(t *testing.T, dsn, table, name string) string {
	t.Helper()
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	var triggerDefinition, functionDefinition string
	if err := raw.QueryRowContext(context.Background(), `
SELECT pg_catalog.pg_get_triggerdef(t.oid, false), pg_catalog.pg_get_functiondef(t.tgfoid)
FROM pg_catalog.pg_trigger t
JOIN pg_catalog.pg_class c ON c.oid = t.tgrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND c.relname = $1 AND t.tgname = $2
	AND NOT t.tgisinternal`, table, name).Scan(&triggerDefinition, &functionDefinition); err != nil {
		t.Fatalf("read PostgreSQL trigger %s on %s: %v", name, table, err)
	}
	definition := fmt.Sprintf("trigger:%d:%sfunction:%d:%s",
		len(triggerDefinition), triggerDefinition, len(functionDefinition), functionDefinition)
	digest := sha256.Sum256([]byte(definition))
	return hex.EncodeToString(digest[:])
}

func communicationPostgresFunctionCallerCount(t *testing.T, dsn, functionName string) int {
	t.Helper()
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	var count int
	if err := raw.QueryRowContext(context.Background(), `
SELECT count(*)
FROM pg_catalog.pg_trigger t
JOIN pg_catalog.pg_proc p ON p.oid = t.tgfoid
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = current_schema() AND p.proname = $1 AND p.pronargs = 0
	AND NOT t.tgisinternal`, functionName).Scan(&count); err != nil {
		t.Fatalf("count PostgreSQL callers of %s: %v", functionName, err)
	}
	return count
}

func communicationPostgresFunctionExists(t *testing.T, dsn, functionName string) bool {
	t.Helper()
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	var exists bool
	if err := raw.QueryRowContext(context.Background(), `
SELECT EXISTS (
	SELECT 1 FROM pg_catalog.pg_proc p
	JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
	WHERE n.nspname = current_schema() AND p.proname = $1 AND p.pronargs = 0
)`, functionName).Scan(&exists); err != nil {
		t.Fatalf("probe PostgreSQL function %s: %v", functionName, err)
	}
	return exists
}

func communicationAssertPostgresCommandFunctionPosture(t *testing.T, dsn string) {
	t.Helper()
	// EIGHTEEN since OT-V, and it was nineteen for a reason that expired: 0018
	// moved the CommunicationCommand guard off the shared validator and 0024
	// moved the Handoff guard, so eighteen triggers keep it at the current tip.
	// All three call sites of this helper are estates AT that tip.
	//
	// It said nineteen and went red on PostgreSQL the moment 0024 landed, and
	// nothing caught it: these two tests SKIP without a server, and the lot that
	// added 0024 swept ./modules/sessions/ with the PostgreSQL environment unset.
	// Its own report had already MEASURED eighteen. A count in a test is the same
	// kind of claim as a count in a comment — it ages, and only a run says so.
	//
	// SIXTEEN since 0025, which moves the ChannelRoute and DecisionRequest guards
	// to the v25 copy of the shared validator: exactly those two call it.
	if got := communicationPostgresFunctionCallerCount(t, dsn,
		"olivares_sessions_communication_validate"); got != 16 {
		t.Fatalf("old shared communication validator callers = %d, want 16 unchanged callers", got)
	}
	if got := communicationPostgresFunctionCallerCount(t, dsn,
		"olivares_sessions_communication_validate_v25"); got != 2 {
		t.Fatalf("v25 communication validator callers = %d, want ChannelRoute and DecisionRequest", got)
	}
	if got := communicationPostgresFunctionCallerCount(t, dsn,
		"olivares_sessions_communication_command_validate_v18"); got != 1 {
		t.Fatalf("v18 command validator callers = %d, want only CommunicationCommand", got)
	}
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	var canExecute, appDirectExecute, publicCanExecute bool
	if err := raw.QueryRowContext(context.Background(), `
SELECT pg_catalog.has_function_privilege(current_user, p.oid, 'EXECUTE'),
	EXISTS (
		SELECT 1 FROM pg_catalog.aclexplode(p.proacl) acl
		WHERE acl.grantee = (SELECT r.oid FROM pg_catalog.pg_roles r
			WHERE r.rolname = current_user)
			AND acl.privilege_type = 'EXECUTE' AND NOT acl.is_grantable),
	EXISTS (
		SELECT 1 FROM pg_catalog.aclexplode(p.proacl) acl
		WHERE acl.grantee = 0 AND acl.privilege_type = 'EXECUTE')
FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = current_schema()
	AND p.proname = 'olivares_sessions_communication_command_validate_v18'
	AND p.pronargs = 0`).Scan(&canExecute, &appDirectExecute, &publicCanExecute); err != nil {
		t.Fatalf("read v18 command-validator ACL: %v", err)
	}
	if !canExecute || !appDirectExecute || publicCanExecute {
		t.Fatalf("v18 command-validator ACL = can_execute:%v app_direct:%v public:%v, want true/true/false",
			canExecute, appDirectExecute, publicCanExecute)
	}
}

func communicationInsertCursorCanonicalityProbe(
	ctx context.Context,
	raw *sql.DB,
	engineName store.Engine,
	label string,
	projection string,
) error {
	placeholders := make([]string, 23)
	for i := range placeholders {
		placeholders[i] = "?"
		if engineName == store.EnginePostgres {
			placeholders[i] = fmt.Sprintf("$%d", i+1)
		}
	}
	insert := `INSERT INTO sessions_communication_command
(id, tenant_id, created_at, updated_at, version, workspace_id, command_id,
 actor_fingerprint, command_scope, idempotency_key_hash, request_digest,
 seal_key_version, digest_key_version, plan_hash, result_kind, result_id,
 http_status, response_projection_json, response_digest, event_id, audit_seq,
 audit_hash, completed_at)
VALUES (` + strings.Join(placeholders, ", ") + `)` // #nosec G202 -- closed engine-specific placeholders
	now := model.NewTimestamp(communicationSchemaNow()).String()
	_, err := raw.ExecContext(ctx, insert,
		model.NewID().String(), model.NewID().String(), now, now, int64(1),
		model.NewID().String(), model.NewID().String(), workSchemaHash(label+"-actor"),
		"PUT:/v1/communication/inbox-cursor", workSchemaHash(label+"-idempotency"),
		workSchemaHash(label+"-request"), nil, nil, workSchemaHash(label+"-plan"),
		string(inboxCursorKind), model.NewID().String(), int64(200), projection,
		workSchemaHash(label+"-response"), nil, int64(0), nil, now,
	)
	return err
}

func communicationAssertCanonicalityProbeRows(t *testing.T, raw *sql.DB, want int) {
	t.Helper()
	var got int
	if err := raw.QueryRowContext(context.Background(),
		"SELECT count(*) FROM sessions_communication_command").Scan(&got); err != nil {
		t.Fatalf("count canonical-collation fixture rows: %v", err)
	}
	if got != want {
		t.Fatalf("canonical-collation fixture rows = %d, want %d", got, want)
	}
}

func communicationInvariantSubset(
	all map[store.Engine][]store.SchemaTrigger,
) map[store.Engine][]store.SchemaTrigger {
	tables := communicationTables()
	result := make(map[store.Engine][]store.SchemaTrigger, len(all))
	for engineName, invariants := range all {
		for _, invariant := range invariants {
			dualEvent := invariant.Table == workEventTable &&
				(invariant.Name == "sessions_work_event_guard" ||
					invariant.Name == "sessions_work_event_guard_ins")
			if tables[invariant.Table] || dualEvent {
				result[engineName] = append(result[engineName], invariant)
			}
		}
	}
	return result
}

func communicationAssertLiveInvariantDigests(
	t *testing.T,
	engineName store.Engine,
	dsn string,
	invariants []store.SchemaTrigger,
) {
	t.Helper()
	driver := "sqlite"
	if engineName == store.EnginePostgres {
		driver = "pgx"
	}
	raw, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close() //nolint:errcheck
	for _, invariant := range invariants {
		var definition string
		if engineName == store.EngineSQLite {
			if err := raw.QueryRowContext(context.Background(),
				"SELECT sql FROM sqlite_schema WHERE type='trigger' AND tbl_name=? AND name=?",
				invariant.Table, invariant.Name,
			).Scan(&definition); err != nil {
				t.Fatalf("read SQLite invariant (%s,%s): %v", invariant.Table, invariant.Name, err)
			}
		} else {
			var triggerDefinition, functionDefinition string
			if err := raw.QueryRowContext(context.Background(), `
SELECT pg_catalog.pg_get_triggerdef(t.oid, false), pg_catalog.pg_get_functiondef(t.tgfoid)
FROM pg_catalog.pg_trigger t
JOIN pg_catalog.pg_class c ON c.oid = t.tgrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND c.relname = $1 AND t.tgname = $2 AND NOT t.tgisinternal`,
				invariant.Table, invariant.Name,
			).Scan(&triggerDefinition, &functionDefinition); err != nil {
				t.Fatalf("read PostgreSQL invariant (%s,%s): %v", invariant.Table, invariant.Name, err)
			}
			definition = fmt.Sprintf("trigger:%d:%sfunction:%d:%s",
				len(triggerDefinition), triggerDefinition, len(functionDefinition), functionDefinition)
		}
		digest := sha256.Sum256([]byte(definition))
		got := hex.EncodeToString(digest[:])
		if got != invariant.DefinitionSHA256 {
			t.Errorf("%s invariant (%s,%s) live digest = %s, declared %s",
				engineName, invariant.Table, invariant.Name, got, invariant.DefinitionSHA256)
		}
	}
}

func communicationStateTestScope() DirectoryScopeRef {
	return DirectoryScopeRef{TenantID: model.TenantID(model.NewID()), WorkspaceID: model.NewID()}
}

func communicationStateTestMutable(scope DirectoryScopeRef, at time.Time) MutableCommunicationEntity {
	return MutableCommunicationEntity{CommunicationEntity: CommunicationEntity{
		ID: model.NewID(), TenantID: scope.TenantID, WorkspaceID: scope.WorkspaceID,
		Version: 1, CreatedAt: at,
	}, UpdatedAt: at}
}
