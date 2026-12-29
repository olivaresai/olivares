// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/dr/opgate"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx"

	_ "modernc.org/sqlite" // database/sql driver "sqlite" (pure Go, no CGO)
)

// migrationUnlockTimeout bounds the release of the migration advisory lock. It
// is deliberately short and deliberately NOT derived from the caller's context:
// the release must still run when boot was canceled, but a release that hangs
// must not hold boot open. On expiry the session is retired rather than pooled,
// which releases the lock server-side anyway.
const migrationUnlockTimeout = 5 * time.Second

// systemRestoreTimeout bounds SQLite's compensating SYSTEM presentation after
// a failed callback. The same pinned *sql.Conn is retained across rollback and
// compensation, so no pool waiter can steal it; the timeout still prevents a
// damaged engine from hanging the caller forever.
const systemRestoreTimeout = 5 * time.Second

// sqlStore implements store.Store over database/sql for one backend.
type sqlStore struct {
	engine store.Engine
	db     *sql.DB
	// adminDB is a dedicated BYPASSRLS pool (Postgres + Config.AdminDSN) used ONLY
	// for genuinely cross-tenant System reads (ListOrgs / multi-tenant checkpoint
	// coverage). It equals db when no separate admin pool is configured (SQLite, or
	// Postgres without AdminDSN), in which case those reads run RLS-scoped on the
	// app pool. It is never handed to tenant-scoped code.
	adminDB *sql.DB
	dia     dialect.Dialect
	clock   model.Clock
	debug   bool
	reg     *registry
	// signEvent, when non-nil, signs every appended audit event after its chain
	// hash is computed (store.AuditEventSigner). Injected via Config.SignEvent.
	signEvent store.AuditEventSigner
	// directoryChanged is Config.DirectoryChanged.
	directoryChanged func([]model.TenantID)
	// spoolMaxBytes and spoolOnFull carry the audit spool's logical audit budget and
	// exhaustion policy into each tenant audit writer. A zero budget is inert.
	spoolMaxBytes int64
	spoolOnFull   store.AuditSpoolMode
	// blindMeta is the resolved metadata-commitment WRITE rule (store.Config
	// AuditMetaBlinding). Reads never consult it: every row carries its own
	// discriminator, which is what lets a fleet upgrade before it flips and lets
	// nodes disagree mid-flip without breaking the chain.
	blindMeta bool
	// directoryStatus is the immutable B2 boot witness. It never enables K3:
	// later composition and activation cuts must earn that separately.
	directoryStatus store.DirectoryStatus
	// directoryGuardRoles is the non-secret role/topology fact attested during
	// Open. Activation reopens only the transient owner credential and compares
	// the live identities against this fact; the Store never retains OwnerDSN.
	directoryGuardRoles guardRoles
	// directoryAdminRole is the exact non-secret AdminDSN identity attested by
	// this Open. RetireUser pins a fresh admin transaction and must compare it to
	// this fact; same-database identity alone cannot detect a changed DSN or a
	// multi-host/pooler endpoint that authenticated as another role.
	directoryAdminRole guardRoleFact
	// pgExecMode is the non-secret pgx execution-mode fact of the application
	// pool, consulted only by the bounded-reader eligibility gate.
	pgExecMode pgExecModeFact
	// The custodial effect readiness facts (P2 / W1), resolved once at Open and
	// immutable while the store serves. custodyRelationErr is the operator-facing
	// reason an invalid relation makes the capability unavailable; it never fails
	// a boot, because an unavailable managed Stop must not stop the product.
	custodyRelation          custodialRelation
	custodyRelationErr       error
	evidenceRefusedSupported bool
	// readiness is the composition census verdict over the closed registry
	// (readiness.go), computed once at Open and immutable while the store serves.
	readiness store.Readiness
	// elector decides whether this node is the active writer in an active-passive
	// HA cluster. Always non-nil: alwaysLeader for SQLite/single-node,
	// pgElector for Postgres. The write-gate consults elector.active(); the
	// composition root drives its lifecycle via Leader() (Run before serving,
	// Resign at shutdown). Until Run is called it reports active, so a store opened
	// directly (every test, the embedded mode) behaves as the historical single
	// writer.
	elector elector
	// evidenceClaimAfterMissTestHook is nil outside this package's tests. It
	// exposes the exact read-miss boundary needed to prove a real PostgreSQL
	// unique-conflict loser without relying on scheduler luck.
	evidenceClaimAfterMissTestHook func(context.Context, string) error
	// selectiveMutationTestHook is nil outside this package's tests. It reaches
	// the two transaction-failure boundaries whose backend outcomes cannot be
	// induced from a narrow public callback alone.
	selectiveMutationTestHook func(context.Context, *sql.Tx, selectiveMutationTestStage) error
	// custodyEpilogueTestHook is nil outside this package's tests. The mandatory
	// directory and lineage epilogues run AFTER a custodial effect has sealed its
	// scope, and their failure must roll the whole operation back with no commit
	// and no dispatch. Neither epilogue can be made to fail from any public
	// surface — that is the point of them — so this seam fails one of the two, at
	// the exact boundary where Mutate consumes its result, and nothing else.
	custodyEpilogueTestHook func(epilogue string) error
	// selectiveRelayTestHook is nil outside this package's tests. The selective
	// envelope's cancellation relay races the admission that stops it, and which
	// side won is invisible from any public API — this exposes that ordering, and
	// nothing else, so the race can be driven deterministically instead of hoped
	// for. It is deliberately not a configuration field and not a public switch.
	selectiveRelayTestHook func(selectiveRelayStage)
	// sqliteFile is the path of the SQLite database, empty for PostgreSQL and for a database
	// in memory; integrity is what the store knows about damage to that file (integrity.go).
	sqliteFile string
	integrity  integrityWatch
	// openCalls is who has the SQLite connection, kept only in tests that ask for it (nested_call.go).
	openCalls sync.Map
	// dispositionGates holds each tenant's disposition lock on this node, on both engines:
	// shared by destructions, exclusive to a change of the holds or retention they ask.
	dispositionGatesMu sync.Mutex
	dispositionGates   map[model.TenantID]*dispositionGate
	// dispositionDSN is the PostgreSQL DSN the disposition barriers open their own pool with
	// (dispositionPool); requestMaxConns is the application pool's bound (store.Config.MaxConns).
	dispositionDSN     string
	requestMaxConns    int
	dispositionPoolMu  sync.Mutex
	dispositionPoolDB  *sql.DB
	dispositionWaitsMu sync.Mutex
	dispositionWaits   chan struct{}
}

// Open constructs a Store: it opens the pool, registers core and module
// entities, runs migrations, runs the boot conformance self-test (refusing to
// open if any tenant table lacks its isolation guard), and only then returns a
// ready store. register may be nil when no modules contribute entities.
//
// Open is intentionally the only constructor and it lives in this internal
// package: a module never holds a Store, only a Scope, so it cannot reach the
// privileged System path or open an unscoped connection.
//
// guardPreServeTestHook runs immediately before the final control-plane verification, and is
// nil in every build that is not running this package's tests.
//
// IT IS THE SEAM OF A WINDOW, not a convenience. The property the final verification defends is
// drift committed after the migration lock is released and before the store is handed out, and
// that instant is not otherwise reachable from a test: drift planted earlier is refused by the
// verification INSIDE the rollout, so a regression built that way stays green with the final
// call deleted — which is exactly the class of vacuous test this campaign keeps finding.
var guardPreServeTestHook func()

func Open(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error) (store.Store, error) {
	return openPrepared(ctx, cfg, register, prepareThroughReadiness, nil, publicationInputs{})
}

// OpenWithRestoreWitness is Open plus the LOCAL evidence the composition root holds
// about whether this destination was ever enrolled in a restore control.
//
// The witness exists because that evidence is local — it lives beside the custody in
// the data directory — while this constructor only ever sees a DSN. Without it a
// destination whose control was installed and then dropped is indistinguishable from
// one that never carried a control, and those two authorize opposite actions.
//
// It is a closed value that can only TIGHTEN. Open is exactly this call with the
// zero witness, and there is deliberately no counterpart that suppresses the fence:
// the ratified contract forbids handing Open a flag that ignores a pending restore,
// and a private maintenance handle bound to a real owned lease is the only thing
// that ever reaches a fenced destination.
func OpenWithRestoreWitness(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error, witness RestoreEnrolmentWitness) (store.Store, error) {
	return openPrepared(ctx, cfg, register, prepareThroughReadiness, nil, publicationInputs{witness: witness})
}

// preparePurpose is how far openPrepared runs. It is a PRIVATE purpose, not a mode on
// store.Config: a public field would let any caller ask for a half-prepared store, and
// what this distinguishes is not a kind of store but a point at which the preparation
// stops and returns nothing at all.
type preparePurpose uint8

const (
	// prepareThroughReadiness is every existing caller: the full path through runtime
	// reconciliation, the self-tests, the pre-serve verifications and the elector.
	prepareThroughReadiness preparePurpose = iota
	// prepareSchemaOnly stops as soon as the migration advisory lock is released, with
	// the schema complete and every pool this call opened already closed. It NEVER
	// returns a Store, opens no admin pool, constructs no elector and reconciles no
	// runtime state — so its success cannot be mistaken for serving_ready.
	prepareSchemaOnly
)

// ApplyMigrations applies this binary's complete schema to a PostgreSQL database and
// stops, deliberately, before anything that would make the process able to serve.
//
// It exists because the upgrade preflight refuses a split-owner deployment whose
// application role would hold no privileges on the relations this boot still has to
// CREATE — and the honest remedy for an operator who provisions grants by hand is not a
// flag that suppresses the refusal, but a separate phase. The order it enables is
// migrate → GRANT → serve, and each step is observable: this call returns when the
// schema is applied, the grant is the operator's, and only `serve` opens the service.
//
// It is Postgres-only on purpose. SQLite has no owner/app split, so the phase this
// command separates does not exist there, and accepting the engine would hand back a
// success that meant something different.
//
// The AdminDSN is COPIED AND CLEARED rather than validated: this phase never performs a
// cross-tenant read, so an admin credential is not merely unused, it must not be opened.
// cfg is taken by value, so clearing it here cannot reach the caller's Config.
func ApplyMigrations(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error) error {
	if cfg.Engine != store.EnginePostgres {
		return fmt.Errorf(
			"sqlstore: ApplyMigrations requires postgres, got %q: the separate migrate/grant/serve phase exists for the PostgreSQL owner/app split, which %q does not have — open the store normally instead",
			cfg.Engine, cfg.Engine)
	}
	cfg.AdminDSN = ""
	_, err := openPrepared(ctx, cfg, register, prepareSchemaOnly, nil, publicationInputs{})
	return err
}

// Both serve and directory maintenance traverse this same preparation path.
// The private maintenance callback is reached before runtime capabilities or
// an elector are constructed and never returns a Store to its caller.
func openPrepared(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error, purpose preparePurpose, maintenance func(*sqlStore) error, in publicationInputs) (store.Store, error) {
	b := &storePreparation{cfg: cfg, register: register, purpose: purpose, maintenance: maintenance, in: in}
	return b.runBootPlan(ctx, b.bootPlan())
}

// openPrepared retains the migration constructors and their lexical inputs here:
// the migration immutability gate fingerprints these bindings. Resource ownership
// belongs to the plan runner, which closes every unpublished handle on any exit.
func (b *storePreparation) openPrepared(ctx context.Context, cfg store.Config, register func(store.ExtensionRegistry) error, purpose preparePurpose, maintenance func(*sqlStore) error, in publicationInputs) error {
	admission := in.admission
	// DERIVED ONCE, HERE, and carried to both custody checks. The early refusal and the
	// final decision must agree about which caller this is, and the only way to
	// guarantee that is for them to read one value computed from the closed purpose and
	// the actual maintenance callback. See servingPublication.
	in.serving = servingPublication(purpose, maintenance)
	// The schema-only purpose returns BEFORE the maintenance callback is reachable, so
	// a caller passing both is asking for a callback that would silently never run.
	// Refusing here rather than ignoring it keeps the two purposes from quietly
	// overlapping.
	if purpose == prepareSchemaOnly && maintenance != nil {
		return fmt.Errorf("sqlstore: the schema-only preparation returns before any maintenance callback could run, so combining them is never what the caller means")
	}
	switch cfg.AuditSpoolOnFull {
	case "", store.AuditSpoolBlock, store.AuditSpoolDegrade:
	default:
		return fmt.Errorf("sqlstore: invalid audit spool on_full mode %q", cfg.AuditSpoolOnFull)
	}
	if err := cfg.ValidatePGPoolConfig(); err != nil {
		return fmt.Errorf("sqlstore: %w", err)
	}
	dia, ok := dialect.New(cfg.Engine)
	if !ok {
		return fmt.Errorf("sqlstore: unsupported engine %q", cfg.Engine)
	}
	clock := cfg.Clock
	if clock == nil {
		clock = model.SystemClock{}
	}

	// INTERIM fail-closed refusal: boot had TWO independent places that take a
	// pooled connection while another is already pinned, and with exactly one
	// pooled connection each becomes a silent boot HANG rather than an error.
	// Refusing MaxConns==1 up front (before any connection is even dialed) turns
	// the hang into a diagnosis.
	//
	// The FIRST half is closed: migration work now runs on the very connection
	// that holds the migration advisory lock (withMigrationLock), so it no longer
	// asks the pool for a second one.
	//
	// The SECOND half is still open, and this comment previously got it wrong by
	// promising that landing the first half would let this refusal be "replaced by
	// a functional MaxConns=1 regression". It cannot: recomputeAuditSpoolUsage
	// opens a transaction on db, holds a FOR UPDATE row lock on the counter, and
	// only THEN reads the cross-tenant sum from adminDB — which IS db whenever no
	// AdminDSN is configured. That is a second two-connection demand, outside the
	// migration lock entirely, reached whenever AuditSpoolMaxBytes > 0.
	//
	// So the refusal is NARROWED to exactly the combination that still self-blocks:
	// a one-connection pool, a spool budget that makes the recompute run at all, and
	// no separate admin pool to read the sum from. Outside that combination a
	// single-connection pool now boots, which is what makes the MaxConns=1 boot a
	// usable regression: it passes only if EVERY migration step really runs on the
	// lock-holding connection. A blanket refusal would have hidden that.
	//
	// PostgreSQL only — SQLite is a single-writer engine whose pool semantics differ,
	// and 0 means "unlimited", so only the literal 1 is considered.
	//
	// AND IT IS SCOPED TO prepareThroughReadiness, because the hang it prevents is
	// recomputeAuditSpoolUsage — which lives AFTER the migration lock, in the runtime
	// stretch the schema-only purpose returns before ever reaching. Refusing a
	// one-connection `migrate apply` for a deadlock it cannot arrive at would be a
	// refusal with no failure behind it.
	if purpose == prepareThroughReadiness && cfg.Engine == store.EnginePostgres && cfg.MaxConns == 1 &&
		cfg.AuditSpoolMaxBytes > 0 && strings.TrimSpace(cfg.AdminDSN) == "" {
		return fmt.Errorf(
			"sqlstore: refusing MaxConns=1 on postgres with an audit-spool budget and no AdminDSN: the spool recompute opens a transaction on the application pool, holds a FOR UPDATE row lock on the counter, and only then reads the cross-tenant sum — which without AdminDSN comes from that same pool, so a single-connection pool HANGS at boot instead of failing. Any of three fixes works: set MaxConns to at least 2 (or 0 for the default), configure AdminDSN so the sum is read on its own pool, or set AuditSpoolMaxBytes to 0 to disable the budget. Migration work is NOT the reason — it now runs on the connection that holds the migration advisory lock")
	}

	// THE LOCAL PUBLICATION FENCE FOR SQLITE, TAKEN HERE — BEFORE THE POOL.
	//
	// Position is the property, and the previous position was wrong. openSQLite forces
	// its first connection so a bad pragma fails at Open rather than at the first
	// query, and the driver CREATES the file it is pointed at, so by the time the old
	// fence ran the destination existed: an ordinary Open against a not-yet-created
	// target held exclusively by another process refused correctly and left a
	// 4096-byte SQLite file behind (F3-IR-9).
	//
	// So for SQLite the order is now: resolve the destination, take its fence, judge
	// its control, and only then let anything connect, ping, run a query pragma,
	// create a WAL or SHM sidecar or change a file mode. Everything above this line is
	// pure configuration validation.
	//
	// The resolved target is also what the driver is given. Fencing the canonical
	// path and opening the caller's alias of it was the other half of the same defect
	// (F3-IR-2), so both now come from one resolution.
	var sqliteTarget opgate.SQLiteTarget
	if cfg.Engine == store.EngineSQLite {
		resolved, rerr := resolveSQLiteTargetFor(cfg, admission)
		if rerr != nil {
			return rerr
		}
		sqliteTarget = resolved
		if admission == nil { // a boot's admission took it before it loaded or made a key
			release, serr := lockSQLiteSetup(ctx, sqliteTarget)
			if serr != nil {
				return serr
			}
			b.releaseSetup = release
		}
		localFence, localReq, lerr := acquireLocalPublicationFence(sqliteTarget, admission)
		if lerr != nil {
			return lerr
		}
		// A DIRECT Open of a completed SQLite target is bound by the record its own
		// lease just read. When a boot admission handed one down, in.req is already the
		// value that admission froze before the loaders ran and localReq is deliberately
		// empty, so this never replaces a frozen requirement with a later read.
		if !in.req.CustodyRequired() && localReq.CustodyRequired() {
			in.req = localReq
		}
		// Held to the RETURN, not released after the read: releasing here would let a
		// restore take the destination while this call went on to migrate it and hand
		// back a store, which is the exact interleaving the control exists to prevent.
		// It is NOT retained by the store that may be returned — these locks coordinate
		// construction, and a lock held by a serving process would advertise a
		// revocation protocol the product does not have.
		b.localFence = localFence
	}

	// THE CUSTODY COMPARISON, SPENT EARLY WHERE IT CAN BE — BEFORE ANYTHING CONNECTS.
	//
	// When a boot handed down a frozen requirement, both sides of the comparison are
	// already in hand: the expectation was taken when the admission read the control,
	// and the measurement was built from the keys that admission made the caller load.
	// Nothing below this line can change either, so waiting would only mean creating a
	// destination, running migrations and then refusing — and for SQLite, openDB
	// CREATES the file it is pointed at (F3-IR-9), so a late refusal leaves a database
	// behind for custody that was never authorized.
	//
	// It is NOT the final decision and it does not replace it. The last readiness
	// boundary re-verifies the control on the retained session and compares again,
	// because a control can be replaced while this preparation runs. This is the cheap
	// refusal taken first; that one is the linearization point.
	// It is scoped to the SERVING publication for the same reason the final leg is: a
	// schema-only migration and a directory-maintenance callback load no signing key and
	// return no Store, so there is no observation for them to supply and demanding one
	// refuses them forever. Their gate, their pre-mutation admission check and their
	// final successful-completion decision are untouched.
	if in.serving {
		if cerr := judgeObservedCustody(in.req, in.observed); cerr != nil {
			return cerr
		}
	}

	reg := newRegistry()
	for _, d := range currentCoreDescriptors() {
		if err := reg.registerCore(d); err != nil {
			return fmt.Errorf("sqlstore: core registry: %w", err)
		}
	}
	if err := reg.registerCoreUserAuthorityInvariants(); err != nil {
		return fmt.Errorf("sqlstore: User authority retention: %w", err)
	}
	// The auth partition's counted columns are read by the offboard itself; the
	// store declares that reader from the partition's own declarations.
	if err := reg.declareAuthPartitionReaders(); err != nil {
		return fmt.Errorf("sqlstore: auth partition readers: %w", err)
	}
	if register != nil {
		if err := register(reg); err != nil {
			return fmt.Errorf("sqlstore: module registration: %w", err)
		}
	}
	reg.closed = true
	if err := reg.validateDispositionPolicy(); err != nil {
		return err
	}
	// Checked at close rather than at declaration, so a module may declare a staged
	// control before it registers the table that witnesses it.
	if err := reg.validateRolloutControls(); err != nil {
		return fmt.Errorf("sqlstore: rollout controls: %w", err)
	}
	if err := reg.validateWorkspaceInitializers(); err != nil {
		return fmt.Errorf("sqlstore: workspace initializers: %w", err)
	}
	// Retention depends on declarations that modules may register after their
	// descriptors, so it is validated at the same closed-registry boundary.
	if err := reg.validateRetainedDescriptors(); err != nil {
		return fmt.Errorf("sqlstore: retained entities: %w", err)
	}
	// The custodial relation is resolved on the CLOSED registry so its verdict
	// cannot change while the store serves. An invalid relation is NOT a boot
	// failure: it makes one optional capability unavailable and leaves ordinary
	// startup and every existing operation untouched.
	custodyRelation, custodyRelationErr := resolveCustodialRelation(reg)
	// The composition census is likewise computed once on the closed registry.
	// An unready composition is not a boot failure either: it keeps serving, and
	// every absence proof it is asked for answers incomplete with the cause.
	readiness := computeCompositionReadiness(reg)
	// Load and bind every active-engine module migration before entering schema
	// work. In particular, a trigger transition that names a missing or duplicate
	// migration version must fail while boot has performed catalog reads only; it
	// must not be discovered after an earlier module has already committed DDL.
	moduleMigrationsForBoot, err := prepareModuleFileMigrations(dia, cfg.Engine, reg)
	if err != nil {
		return fmt.Errorf("sqlstore: prepare module file migrations: %w", err)
	}

	// The registry and the module plans depend on configuration only, so they are
	// built before anything connects: an existing SQLite store whose core or module
	// migration history is ahead of this binary is refused here, on a connection that
	// sets no journal mode, before the pool below switches it to WAL or narrows its
	// file modes. The same checks run again under the migration lock.
	if cfg.Engine == store.EngineSQLite {
		if err := preflightSQLiteSchemaVersions(ctx, sqliteTarget, dia, moduleMigrationsForBoot); err != nil {
			return err
		}
	}

	db, err := openDBWithTarget(cfg, sqliteTarget)
	if err != nil {
		return err
	}
	b.db = db
	if !sqliteTarget.Memory() {
		b.sqliteFile = sqliteTarget.CanonicalPath()
	}

	// RLS-bypass boot guard (docs/SECURITY-HARDENING.md): on Postgres, refuse to start when the
	// connecting role is a superuser or BYPASSRLS — such a role silently bypasses
	// FORCE row-level security, so the multi-tenant backstop would be inert and
	// only the application-layer tenant predicate would separate tenants. This
	// converts a silent cross-tenant-leak risk into a startup failure. SQLite
	// reports an RLS-safe posture (no roles). Operators on a deliberately
	// single-tenant/dev deployment opt out with AllowPrivilegedRole.
	// The posture is read UNCONDITIONALLY, not just when the RLS guard is armed:
	// besides the privilege attributes it carries the role's IDENTITY, and that is
	// what the append-only ACL must target (below). Reading it under
	// AllowPrivilegedRole too costs one catalog query and keeps the two concerns —
	// "may this role bypass RLS" and "which role is this" — from sharing a branch.
	posture, perr := dia.ConnRolePosture(ctx, db)
	appRoleKnown := perr == nil
	if perr != nil {
		// Reading it is now mandatory for the ACL, but it must not become a NEW way to
		// refuse a deployment that used to boot: pg_roles' PUBLIC grant is revocable,
		// and a catalog-hardened install running with the privileged-role opt-out never
		// touched it before. Under that flag, degrade; without it, the RLS guard needed
		// this read anyway, so refuse.
		if !cfg.AllowPrivilegedRole {
			return fmt.Errorf(
				"sqlstore: role posture check: %w — the RLS guard needs this role's attributes and the append-only ACL needs its identity, both read from pg_roles; grant SELECT on pg_roles or set AllowPrivilegedRole to proceed without either", perr)
		}
		// THE DEGRADE ASKS THE SEPARABLE HALF BEFORE GIVING UP, and this is where an
		// unreadable CATALOG used to become an unknown IDENTITY — which the code then
		// replaced with the conventional default name, aiming every revoke at a role
		// that may not exist and reporting success. Only the ATTRIBUTES need pg_roles;
		// current_user needs no grant at all. MEASURED on 15.18/16.14/17.10/18.4 with
		// `REVOKE SELECT ON pg_catalog.pg_roles FROM PUBLIC`: the posture query returns
		// 42501, current_user still answers.
		//
		// So the flag now buys exactly what its help text promises — an unverified RLS
		// backstop — and no longer silently buys an ACL aimed at a stranger.
		if id, iderr := dia.ConnRoleIdentity(ctx, db); iderr == nil {
			posture.Role = id
			appRoleKnown = true
			slog.Warn("could not read the connecting role's ATTRIBUTES (pg_roles is unreadable), so the RLS-bypass boot guard is UNVERIFIED for this connection and proceeds only because AllowPrivilegedRole is set. The role's IDENTITY was resolved separately, so the append-only ACL still targets the role this pool authenticates as",
				"role", id, "err", perr)
		} else {
			// Neither half answered. Refuse here, preserving both causes. In
			// particular ConnRoleIdentity rejects session_user != current_user,
			// which is an authority disguise rather than an unreadable catalog and
			// must never proceed under AllowPrivilegedRole.
			return fmt.Errorf(
				"sqlstore: connecting role posture: %v; identity fallback refused: %w",
				perr, iderr,
			)
		}
	}
	// AND session_replication_role, which the branch adds and main did not carry.
	//
	// 'replica' makes PostgreSQL skip every ORDINARY trigger, and every trigger-based guard
	// in this schema is ordinary: the append-only immutability triggers and the module
	// cutover triggers. The catalog still lists them, so a self-test that checks presence
	// sees nothing wrong while the guards quietly stop running. ('origin' and 'local' both
	// fire ordinary triggers, so both are accepted — see RolePosture.TriggersDisabled.) The
	// setting is NOT superuser-only: since PostgreSQL 15 it can be granted with GRANT SET ON
	// PARAMETER, and it can be pinned onto the role or the database (ALTER ROLE / ALTER
	// DATABASE ... SET), so an unprivileged application connection can inherit it or be
	// given the right to set it. There is no opt-out: unlike an inert RLS backstop on a
	// single-tenant deployment, this has no legitimate use for the application connection.
	//
	// Gated on perr == nil for the same reason main gates the RLS refusal: a posture that
	// could not be read is not a posture that says 'replica'.
	if perr == nil && posture.TriggersDisabled() {
		return fmt.Errorf(
			"sqlstore: refusing to start: the connecting %s role %q has session_replication_role=%q, which makes PostgreSQL SKIP every ordinary trigger — the append-only immutability guards and the module cutover guards would all be inert while still present in the catalog. Reset it (ALTER ROLE %s RESET session_replication_role, and check the database-level setting) so the connection runs in 'origin' mode",
			dia.Name(), posture.Role, posture.ReplicationRole, posture.Role)
	}

	if perr == nil && !cfg.AllowPrivilegedRole && posture.RLSUnsafe() {
		return fmt.Errorf(
			"sqlstore: refusing to start: the connecting %s role %q is %s and SILENTLY BYPASSES row-level security, so multi-tenant isolation is unenforced (docs/08 §4). Provision a NOSUPERUSER NOBYPASSRLS application role (see deploy/postgres/01-app-role.sql) and point the DSN at it; or set AllowPrivilegedRole / pass --allow-privileged-db-role to accept an inert RLS backstop on a single-tenant or throwaway deployment",
			dia.Name(), posture.Role, posture.Why())
	}

	// Aim the append-only ACL at the role this pool ACTUALLY authenticates as. It
	// used to be the compile-time constant dialect.DefaultAppRole, which made the
	// revoke a silent no-op on every deployment provisioned with `db init
	// --app-role <other>`: the statement is gated on the role existing, so a wrong
	// name changed nothing and raised nothing.
	//
	// posture.Role comes from the APPLICATION pool, which is the correct target in
	// both topologies. It is emphatically NOT the DDL session's current_user: in the
	// owner/app split the DDL runs as the owner, and revoking there would strip the
	// owner of DML on its own tables while leaving the runtime role untouched.
	//
	// THE BINDING IS NO LONGER GATED ON perr == nil, and that gate was the second half of
	// the same defect. When the posture read failed the binding was SKIPPED, which left dia
	// as dialect.New built it — aimed at DefaultAppRole — so the degrade path did not merely
	// fail to learn the role, it actively substituted a different one. Now the binding runs
	// on every Postgres boot and fails closed when the role is genuinely unknown, because
	// NewForAppRole refuses an empty role instead of defaulting it.
	if cfg.Engine == store.EnginePostgres {
		bound, ok := dialect.NewForAppRoleWithPoolMode(cfg.Engine, guardRoleFact{Role: posture.Role, Known: appRoleKnown}.bindable(), cfg.PoolMode)
		if !ok {
			// Fail closed. Falling through would silently leave the dialect bound to
			// the default role name — precisely the defect this binding removes, and
			// the silence is what made that defect survive so long.
			return fmt.Errorf(
				"sqlstore: cannot bind the append-only ACL to the connecting role on engine %q: this boot could not resolve which role the application pool authenticates as, and the revoke this dialect renders is gated on its target existing — so a guessed name would be a statement that succeeds and protects nobody. Grant SELECT on pg_roles, or fix whatever makes `SELECT current_user` fail on this connection", cfg.Engine)
		}
		dia = bound
		// The schema-transition hooks attached above captured the dialect as
		// dialect.New built it, aimed at DefaultAppRole. Reserving a transition's
		// function grants EXECUTE to that captured role, so a split posture whose
		// application role has another name was left with guards it could not run.
		// Attach the hooks again to the dialect bound to the connecting role; the
		// early plan above still refused a bad transition before any connection.
		moduleMigrationsForBoot, err = prepareModuleFileMigrations(dia, cfg.Engine, reg)
		if err != nil {
			return fmt.Errorf("sqlstore: prepare module file migrations: %w", err)
		}
	}

	// THE POSTGRESQL PUBLICATION FENCE, TAKEN HERE AND HELD UNTIL THIS CALL RETURNS.
	//
	// ⛔ SQLITE IS NO LONGER HERE. This block used to fence BOTH engines, on the claim
	// that everything above it was pool construction and catalog reads. That claim is
	// true of PostgreSQL and was FALSE of SQLite: openSQLite forces its first
	// connection, and the driver creates the file it is pointed at, so a refusal issued
	// at this line had already produced a database (F3-IR-9). SQLite's fence is taken
	// before openDB, above; what stays here is the ordering that really does hold for
	// PostgreSQL, where the fence needs a session of its own.
	//
	// Position is the property. Everything above this line is pool construction and
	// catalog reads whose refusals are SHARPER than a fence error — an unreachable
	// server, a superuser application role, a session that skips every trigger — so a
	// destination with one of those problems keeps being told about that problem.
	// Everything below can commit: classifyRolloutControls creates relations and a
	// durable row. So this is the last point at which a PostgreSQL destination under
	// restore can be refused with nothing created.
	//
	// It is ONE try. There is no polling, no sleep, no budget borrowed from migration
	// coordination and no waiting for a restore to finish: a boot that waited would
	// hold itself open for the length of an operation the durable control already
	// describes. A refusal here is a diagnosis, not a retry loop.
	//
	// It is held to the RETURN rather than released after the read, and that is the
	// difference between checking and fencing. Releasing here would let a restore take
	// the destination while this call went on to migrate it and hand back a store —
	// the exact interleaving the control exists to make impossible.
	//
	// It covers EVERY purpose, and so does SQLite's above: `migrate apply` writes
	// schema to the destination and directory maintenance writes its cutover, so a
	// fence that only guarded the serving path would leave both of them free to run
	// into a restore.
	//
	// F3-IR-3: the original coordination session is retained through the final
	// readiness decision. Linearization L is that successful server observation, not
	// Go's return. F3-IR-5 is CLOSED: the actual selected-signer custody is frozen at
	// acquisition and compared at that decision, for the serving publication only.
	pub := in.pub
	switch {
	case pub != nil:
		// THE BOOT ALREADY HOLDS IT, and re-taking it here is the defect (F3-IR-5).
		//
		// The boot's admission opened this coordination BEFORE the three signing-key
		// loaders ran, precisely so a completed or pending control on the server is
		// learned before a key can be created. Acquiring a second session here — even
		// a correct one — would mean the first was released across the loaders, which
		// is the window itself. So this preparation decides on the session that read
		// the control, and the admission that owns it retires it.
	case cfg.Engine == store.EnginePostgres:
		gateCfg := cfg
		if purpose == prepareSchemaOnly {
			gateCfg.AdminDSN = ""
		}
		adm, _, ferr := beginPostgresPublicationAdmission(ctx, gateCfg, in.witness, opgate.Keyset{})
		if ferr != nil {
			return ferr
		}
		// The fence is NOT retained by the store this call may return. These locks
		// coordinate construction; they are not a protocol for revoking stores that were
		// already published, and keeping the session alive inside a serving store would
		// advertise a guarantee the product does not have (the ratified contract states
		// that limit and puts client drain on the operator).
		b.ownedPublication = adm
		pub = adm
	}

	// THE SUPPORTED-MAJOR REFUSAL, here and not inside the migration lock.
	//
	// It used to live in the guard preflight, which runs AFTER classifyRolloutControls — and
	// that function creates two relations and a durable row. So a server genuinely outside the
	// supported range could be MUTATED and only then refused, which makes the phrase "refused
	// before any DDL" false. This is the last point at which nothing has been created yet.
	//
	// The major is KEPT rather than discarded: the pre-v1 admission judges an
	// operator-provisioned event fence with the same projection the pre-serve leg uses, and
	// that projection's reachability predicate is major-dependent. Reading it again inside the
	// migration lock would be a second answer to a question this boot has already answered.
	pgMajor := 0
	if cfg.Engine == store.EnginePostgres {
		major, merr := postgresServerMajor(ctx, db)
		if merr != nil {
			return merr
		}
		if !postgresMajorSupported(major) {
			return fmt.Errorf(
				"%w: the server is PostgreSQL %d and the supported range is %d..%d (the guard manifest's catalog projection has been executed against %d)",
				ErrGuardUnsupportedPostgresMajor, major,
				supportedPostgresMajorMin, supportedPostgresMajorMax, verifiedPostgresMajor)
		}
		pgMajor = major
	}
	// The two facts the reserved-family admission needs, resolved HERE from the application
	// pool and passed down. posture.Role is the role the runtime authenticates as, which is the
	// subject of the fence's rewritability question; asking it as the owner inside the lock
	// would answer about somebody else. See guardEventFenceFacts.
	guardEventFenceFactsForBoot := guardEventFenceFacts{AppRole: posture.Role, Major: pgMajor}

	// Owner pool for DDL/migrations (Postgres only, opt-in via OwnerDSN — the field
	// is otherwise inert). The application pool (db, from DSN) above serves runtime
	// traffic; when an owner DSN is configured a SEPARATE least-privilege role owns
	// the schema and runs every migration, so the app role can be a non-owner holding
	// only DML grants (the deploy/postgres/01-app-role.sql split). Empty OwnerDSN — or
	// one equal to DSN — ⇒ owner == app, the single-role path, unchanged. The owner
	// role is held to the SAME RLS-safe bar as the app role: FORCE row-level security
	// protects even the table owner, so a superuser/BYPASSRLS owner would defeat it.
	// It is a DDL-only pool: the runtime never touches it, so it is closed once Open
	// returns (success or failure).
	ownerDB := db
	b.ownerDB = ownerDB
	// guardRoles carries what this boot LEARNED about the two roles — not two strings.
	// OwnerConfigured false means the single-role topology BY CONFIGURATION, which is an
	// answer; the Known flags separate "read it" from "asked and got nothing", which the
	// old empty-string encoding could not.
	guardRolesForBoot := guardRoles{App: guardRoleFact{Role: posture.Role, Known: appRoleKnown}}
	if ownerDSN := strings.TrimSpace(cfg.OwnerDSN); cfg.Engine == store.EnginePostgres && ownerDSN != "" && ownerDSN != strings.TrimSpace(cfg.DSN) {
		ownerDB, err = openOwnerPool(ctx, dia, cfg, ownerDSN)
		if err != nil {
			return err
		}
		b.ownerDB = ownerDB
		// The owner's ROLE, not merely the fact that a DSN was configured.
		//
		// The guard control plane's hardened ACL posture depends on the two pools
		// authenticating as DIFFERENT roles, and an OwnerDSN can perfectly well point at the
		// same role with a different host or sslmode. Comparing the resolved roles is the only
		// reading that answers the question actually being asked; comparing the DSN strings
		// would call that deployment hardened when it is not.
		//
		// AN UNREAD OWNER ROLE IS RECORDED AS UNREAD, and it used to be recorded as the
		// empty string — which guardMetadataSplit read as "no separate owner", i.e. as the
		// exact opposite of the fact that an OwnerDSN was configured. The deployment then
		// ran unhardened while its log said single-role, and the three defenses the split
		// buys were off. Here the fact is kept as a fact; resolveGuardMetadataPosture is
		// what refuses on it.
		guardRolesForBoot.OwnerConfigured = true
		if op, operr := dia.ConnRolePosture(ctx, ownerDB); operr == nil {
			guardRolesForBoot.Owner = guardRoleFact{Role: op.Role, Known: true}
		} else if id, iderr := dia.ConnRoleIdentity(ctx, ownerDB); iderr == nil {
			// Same separation as the application pool above: the topology question is about
			// IDENTITY, and identity does not need pg_roles. A catalog-hardened install that
			// left the owner readable by name keeps its hardened posture instead of losing it
			// to an attribute query it never needed for this decision.
			guardRolesForBoot.Owner = guardRoleFact{Role: id, Known: true}
			slog.Warn("could not read the owner pool's ATTRIBUTES, but resolved its identity separately, so the guard control plane keeps the posture the configured roles imply",
				"owner_role", id, "err", operr)
		} else {
			slog.Warn("could not read the owner pool's role by either route, so the guard control plane's topology is UNDETERMINED; the boot will refuse rather than assume the single-role posture the operator did not configure",
				"posture_err", operr, "identity_err", iderr)
		}
	} else if directDSN := strings.TrimSpace(cfg.DirectDSN); cfg.Engine == store.EnginePostgres && directDSN != "" && directDSN != strings.TrimSpace(cfg.DSN) {
		// Single-role topology with a separate DirectDSN (required under
		// OLIVARES_PG_POOL_MODE=transaction): route schema migrations and the
		// session-level migration advisory lock exclusively through the direct
		// primary connection so they never traverse a transaction pooler.
		// OwnerConfigured stays false because the direct connection must
		// authenticate as the exact same single application role rather than a
		// distinct owner role; verify parity fail-closed here.
		ownerDB, err = openOwnerPool(ctx, dia, cfg, directDSN)
		if err != nil {
			return err
		}
		b.ownerDB = ownerDB
		if err := verifyDirectPoolMatchesAppRole(ctx, dia, ownerDB, guardRolesForBoot.App); err != nil {
			return err
		}
	}

	// A dedicated BYPASSRLS admin pool for cross-tenant System reads (Postgres
	// only). The app-pool guard above is unchanged — pointing --dsn at a privileged
	// role still fails closed. This pool is the explicit, named exception: it is
	// SUPPOSED to bypass RLS, but is held to least privilege (BYPASSRLS, not
	// superuser) and is never used for tenant-scoped work.
	//
	// THE PURPOSE GATE IS A SECOND LOCK ON THE SAME DOOR, and it is deliberate
	// duplication. ApplyMigrations already blanks AdminDSN on its own copy of cfg, so
	// this branch is unreachable for the schema-only purpose by that route alone.
	// Stating it here too means the "an admin credential is never opened by the migrate
	// phase" property survives a future caller that forgets to blank the field — the
	// property is enforced where the pool is actually opened, not only where the field
	// happens to be cleared.
	adminDB := db
	if purpose == prepareThroughReadiness && cfg.Engine == store.EnginePostgres && strings.TrimSpace(cfg.AdminDSN) != "" {
		adminDB, err = openAdminPool(ctx, dia, cfg)
		if err != nil {
			return err
		}
	}
	adminOpened := adminDB != db
	b.adminDB, b.adminOpened = adminDB, adminOpened
	adminRoleForBoot := guardRoleFact{}
	if adminOpened {
		adminPosture, postureErr := dia.ConnRolePosture(ctx, adminDB)
		if postureErr != nil {
			return fmt.Errorf(
				"sqlstore: resolve boot AdminDSN identity: %w", postureErr,
			)
		}
		adminRoleForBoot = guardRoleFact{Role: adminPosture.Role, Known: true}
	}

	// Apply all schema under a cluster-wide migration advisory lock (Postgres): with
	// replicaCount>1, every node runs Open and would otherwise race the DDL (a fresh
	// ADD COLUMN / module migration is not idempotent under concurrency the way a
	// CREATE TABLE IF NOT EXISTS is). The lock serializes migrations ACROSS nodes —
	// the second node finds them applied and no-ops. On SQLite it is a no-op (single
	// writer). It is a SEPARATE key from the leader-election lock, so migrating never
	// blocks leadership and vice-versa.
	// Every DDL step runs on the OWNER pool (ownerDB == db unless an owner DSN split
	// is configured), so the owner role owns the schema and the migration advisory
	// lock is held by the role doing the migrating.
	// The guard manifest is built ONCE, before the lock, from the registry that has just
	// closed. It is this binary's declaration of which objects it manages, so it depends on
	// nothing in the database — which is what lets the v6 bootstrap and the coordinator
	// compute the same rollout identity from it at two different points in boot. The one
	// database fact it reads is which census the stored receipts are bound to: a directory a
	// Business build wrote carries the three Business relations too (bootGuardCensus).
	// ONE graph, built from the census that has just closed, before the lock. Every
	// compiled edition and every authorized edge is derived here and nowhere else: a graph
	// rebuilt from a partly migrated database could name an edge the binary does not carry.
	guardCensus, guardManifestForBoot, guardGraphForBoot, err := bootGuardCensus(ctx, ownerDB, dia, reg.appendOnlyTables())
	if err != nil {
		return err
	}

	// The reconcile-session provider, taken from the OWNER pool rather than from the
	// migration connection.
	//
	// The distinction is the whole reason ReconcileSession exists: reconciliation is reached
	// after a COMMIT whose acknowledgement never arrived, which in practice means a COMMIT
	// whose connection has just died. Reading the receipt back through that same connection
	// asks the corpse whether it survived — both projections fail, both fold to unreadable,
	// and the one question worth asking can never be answered with yes.
	guardReconcileSession := func(ctx context.Context) (rowQuerier, func(), error) {
		c, cerr := ownerDB.Conn(ctx)
		if cerr != nil {
			return nil, func() {}, fmt.Errorf("sqlstore: open a session to reconcile a guard unit: %w", cerr)
		}
		return c, func() { _ = c.Close() }, nil
	}

	directoryWriterHardened := false
	evidenceRefusedSupported := false
	if err := pub.requireMutating(ctx); err != nil {
		return err
	}
	if err := withMigrationLock(ctx, ownerDB, dia, func(mdb dialect.Execer) error {
		// FIRST, before anything creates anything: an older binary must not mutate a
		// database whose core migration history is ahead of the schema it understands.
		// migrate.Apply cannot own this check because ensureTracking performs DDL first.
		if err := preflightCoreMigrationVersion(ctx, mdb, dia, coreSupportedMigrationVersion); err != nil {
			return err
		}
		// The same question for each module's own tracker: a newer release can migrate
		// a store through module migrations alone.
		if err := preflightModuleMigrationVersions(ctx, mdb, dia, moduleMigrationsForBoot); err != nil {
			return err
		}
		// Tracked custody is verified before any boot reconciler can repair it.
		trackerExists, cerr := coreTrackingRelationExists(ctx, mdb, dia)
		if cerr != nil {
			return cerr
		}
		finOpsCustodyTrackedAtEntry := false
		if trackerExists {
			finOpsCustodyTrackedAtEntry, cerr = coreVersionIsTracked(ctx, mdb, dia, coreFinOpsCustodyControlMigrationVersion)
			if cerr != nil {
				return cerr
			}
		}
		if finOpsCustodyTrackedAtEntry {
			if err := verifyFinOpsCustodyControlPerBoot(ctx, mdb, dia, guardRolesForBoot); err != nil {
				return err
			}
			if err := verifyFinOpsCustodyControlAppPool(ctx, db, dia, guardMetadataTopologyOf(guardRolesForBoot) == guardTopologySplit); err != nil {
				return err
			}
			warnFinOpsCustodySingleRole(dia, guardRolesForBoot)
		}
		// AND IMMEDIATELY AFTER IT, still on a catalog read: the one incompatibility this
		// boot can PROVE it will not survive. Core v10 creates the User authority lock and
		// then verifies, grants and calls it BY PUBLIC NAME, so a second routine already
		// wearing that name makes a postcondition of this boot unreachable — and the max0
		// census correctly does not see it, because a different signature is a different
		// object. Refused here, the estate is exactly as this boot found it; refused where
		// it used to be, the rollout relations and core v1..v9 had already committed.
		//
		// The order is deliberate and both halves are: AFTER the future-version preflight,
		// because a database ahead of this binary must be told that and not this; BEFORE
		// classifyRolloutControls, which is the first line below that can commit. See
		// freshbootstrapauthoritylock.go.
		if err := preflightPostgresUserAuthorityLockCompatibility(ctx, mdb, dia); err != nil {
			return err
		}
		// A tracked v7 must already have its complete directory contract before
		// any additive reconciler runs. Otherwise reconcileColumns could recreate
		// a dropped table/index and launder corruption as ordinary schema growth.
		// The verifier is repeated post-reconcile below; this first pass preserves
		// the attribution and never repairs a target object.
		directoryV7Tracked, derr := coreDirectoryMigrationIsTracked(ctx, mdb, dia)
		if derr != nil {
			return fmt.Errorf("sqlstore: read core directory tracking state: %w", derr)
		}
		if directoryV7Tracked {
			if err := verifyCoreDirectoryRelationsPerBoot(ctx, mdb, dia, coreDescriptors()); err != nil {
				return fmt.Errorf("sqlstore: preflight core directory relations: %w", err)
			}
			if err := verifyDirectoryWriterControlPerBoot(ctx, mdb, dia); err != nil {
				return err
			}
			_, herr := guardAdmissionVerifyCompletedV7History(ctx, mdb, dia, guardManifestForBoot)
			if herr != nil {
				return fmt.Errorf("sqlstore: preflight core v7 guard witness: %w", herr)
			}
		}
		if directoryV7Tracked {
			authorityV10Tracked, herr := coreVersionIsTracked(ctx, mdb, dia, coreUserAuthorityMigrationVersion)
			if herr != nil {
				return herr
			}
			if authorityV10Tracked {
				if err := verifyUserAuthorityPerBoot(ctx, mdb, dia); err != nil {
					return err
				}
			}
		}
		if err := preflightLineage(ctx, mdb, dia); err != nil {
			return err
		}
		// THE ACCESS-EVIDENCE START CLASS, read-only, and HERE rather than inside v9.
		//
		// By the time v9's transaction opens, this boot has already changed the database:
		// v6 may have bootstrapped the control plane and v7 may have crossed the directory
		// edge. A prestate read there cannot tell "this database arrived pre-v6" from
		// "this boot made it look that way". So the class is fixed before anything is
		// created, and v9 reclassifies transaction-locally and refuses if the two
		// disagree. It writes nothing and every refusal it produces precedes target DDL.
		if err := preflightVersionedBootSchema(ctx, mdb, dia, reg); err != nil {
			return err
		}
		if trackerExists {
			treeGuardTracked, terr := coreVersionIsTracked(ctx, mdb, dia, coreAuditTreeGuardMigrationVersion)
			if terr != nil {
				return terr
			}
			if treeGuardTracked {
				if err := verifyAuditTreeGuard(ctx, mdb, dia, false); err != nil {
					return err
				}
			}
		}
		accessEvidencePlan, aerr := classifyAccessEvidenceBoot(
			ctx, mdb, dia, guardGraphForBoot, coreDescriptors(), reg, moduleMigrationsForBoot,
			guardEventFenceFactsForBoot)
		if aerr != nil {
			return aerr
		}
		// THE UPGRADE PRIVILEGE PREFLIGHT (HC-R1), HERE: after the access-evidence start
		// class is fixed and BEFORE classifyRolloutControls, which is the first step in
		// this callback that creates a relation.
		//
		// The position is the whole guarantee. Everything above this line is a catalog
		// read; everything below it can commit. So a refusal produced here leaves the
		// schema-migration trackers, every relation and every receipt exactly as this
		// boot found them — which is the difference between an upgrade that stops and an
		// upgrade that half-happens and cannot be rolled back.
		//
		// It is a no-op on SQLite and on the single-role topology, and its probe is the
		// only part `migrate apply` skips. See upgradepreflight.go.
		if err := preflightPostgresUpgradePrivileges(ctx, mdb, dia, guardRolesForBoot, reg,
			moduleMigrationsForBoot, purpose, upgradePreflightConfigOf(cfg)); err != nil {
			return err
		}
		// SECOND, still before this boot creates the witness. A staged control is classified by
		// whether its witness table ALREADY existed, and applyModuleTables below is
		// what creates that table on a fresh database — so a classification that ran
		// after it would observe a table it had just created and call every fresh
		// install an upgrade. See classifyRolloutControls.
		if err := classifyRolloutControls(ctx, mdb, dia, reg.rolloutControls(),
			accessEvidencePlan.FreshBootstrap); err != nil {
			return err
		}
		// The C4 preflight comes THIRD, after classification and before any migration. Its
		// all-or-none question is about the three guard control-plane relations ONLY: the two
		// relations classifyRolloutControls just created are permitted predecessors, not
		// evidence of a half-finished guard bootstrap. It also refuses an unsupported
		// PostgreSQL major here, before any DDL, rather than after.
		if _, err := preflightGuardControlPlane(ctx, mdb, dia); err != nil {
			return err
		}
		// And the legacy trigger function is judged before v6 consumes it. On an existing
		// database olivares_block_mutation is already there; an exact one is reused and a
		// lookalike is refused, because replacing a function every installed guard already
		// points at would change objects this rollout has not even adopted yet.
		if dia.Name() == store.EnginePostgres {
			if err := verifyBootstrapFunction(ctx, mdb); err != nil {
				return err
			}
		}
		// CORE MIGRATIONS, IN TWO CALLS, AND THE SPLIT IS AMENDMENT R2-G1.
		//
		// Everything through v8 applies first, each in its own transaction. Only then is
		// the predecessor of the access-evidence edge converged — because core v7 leaves
		// its own edge's PostgreSQL rollout PENDING, and v8 does not close it, so v9 would
		// otherwise arrive at an edge whose immediate predecessor the guards correctly
		// refuse to cross from. Completing the v7 MIGRATION and completing the E2 ROLLOUT
		// it opened are different facts.
		//
		// The barrier is a no-op for fresh and direct plans, which cross no edge at all
		// and must create their relations in v9 before any guard of theirs can exist.
		coreMigrations := buildCoreMigrations(
			dia,
			coreDescriptors(),
			guardBootstrapExec(dia, guardManifestForBoot),
			guardEditionTwoMigrationExec(dia, guardManifestForBoot),
		)
		if err := migrate.ApplyBatch(ctx, mdb, dia, coreTrackingTable, coreMigrations); err != nil {
			return fmt.Errorf("sqlstore: core migrations: %w", err)
		}
		barrierHardened, berr := resolveGuardMetadataPosture(ctx, mdb, dia, guardRolesForBoot)
		if berr != nil {
			return berr
		}
		if err := convergeGuardEditionPredecessorForV9(ctx, mdb, dia, guardGraphForBoot,
			accessEvidencePlan, observerDSN(cfg), barrierHardened, guardReconcileSession); err != nil {
			return err
		}
		// Core v11's expected PostgreSQL deparses are calibrated here, on this
		// migration-lock connection, after the version preflight and before the plan
		// opens any migration transaction. Each probe owns and rolls back its own
		// transaction; the values are immutable from here on. SQLite needs none.
		evidenceStates, cerr := calibrateEvidenceStates(ctx, mdb, dia)
		if cerr != nil {
			return cerr
		}
		if err := migrate.ApplyBatch(ctx, mdb, dia, coreTrackingTable,
			historicalCoreMigrations(buildCoreMigrationPlan(
				dia,
				coreDescriptors(),
				guardBootstrapExec(dia, guardManifestForBoot),
				guardEditionTwoMigrationExec(dia, guardManifestForBoot),
				guardGraphForBoot,
				accessEvidencePlan,
				evidenceStates,
				guardRolesForBoot,
			))); err != nil {
			return fmt.Errorf("sqlstore: core migrations: %w", err)
		}
		if !finOpsCustodyTrackedAtEntry {
			tracked, err := coreVersionIsTracked(ctx, mdb, dia, coreFinOpsCustodyControlMigrationVersion)
			if err != nil {
				return err
			}
			if !tracked {
				return fmt.Errorf("sqlstore: custody v19 is not tracked after the compiled plan")
			}
			if err := verifyFinOpsCustodyControlAppPool(ctx, db, dia, barrierHardened); err != nil {
				return err
			}
			warnFinOpsCustodySingleRole(dia, guardRolesForBoot)
		}
		// V9 IS VERIFIED BEFORE THE GENERIC RECONCILER CAN SEE ITS RELATIONS.
		//
		// The order is the whole of it. reconcileColumns creates a core table its
		// descriptors declare and the database lacks, which is exactly the repair path
		// this migration must never have: once v9 is tracked, an absent or altered
		// access-evidence relation is damage to report, not schema growth to converge.
		if err := verifyAccessEvidenceRelationsExact(ctx, mdb, dia, coreDescriptors()); err != nil {
			return fmt.Errorf("sqlstore: verify core access-evidence relations: %w", err)
		}
		if err := verifyUserAuthorityPerBoot(ctx, mdb, dia); err != nil {
			return err
		}
		// v11 is recorded by now. Its journal must be the exact seven-word relation
		// before any reconciler can alter or recreate it: a tracked-stale journal is
		// refused, never repaired.
		if err := verifyEvidenceRefusedPerBoot(ctx, mdb, dia, evidenceStates); err != nil {
			return err
		}
		// The journal is now proven to be the exact seven-word relation on this
		// database, which is the schema half of the custodial effect's readiness.
		evidenceRefusedSupported = true
		// v13 is present by tracking membership, not by max version: its exact active
		// tracking identity, relation shape and privileges are re-verified on every boot.
		if err := verifyLoginCapabilityPerBoot(ctx, mdb, dia, guardRolesForBoot); err != nil {
			return err
		}
		// The historical reconcilers now commit with a version record. Keep them
		// after the exact, non-healing checks for already-tracked core relations.
		if err := migrate.ApplyBatch(ctx, mdb, dia, coreTrackingTable, []migrate.Migration{coreDescriptorSchemaMigration(dia)}); err != nil {
			return fmt.Errorf("sqlstore: core schema migration: %w", err)
		}
		if err := reconcileVersionedOSAccountReservations(ctx, mdb, dia); err != nil {
			return fmt.Errorf("sqlstore: OS account reservation guards: %w", err)
		}
		// v7 is version-tracked and therefore skipped on every later boot. Repeat
		// its exact, non-healing directory relation verification after additive
		// reconciliation so losing or replacing a tombstone immutability guard is
		// a refusal rather than an object the tracker hides forever.
		if err := verifyCoreDirectoryRelationsPerBoot(ctx, mdb, dia, coreDescriptors()); err != nil {
			return fmt.Errorf("sqlstore: verify core directory relations: %w", err)
		}
		// Source tables added after the frozen v2 migration may only have come into
		// existence in reconcileColumns immediately above. With all nine present,
		// install/verify their generation guards while the migration lock is still
		// held. Resolve the same real role topology the guard control plane uses;
		// single-role/SQLite remain explicitly capability postures.
		writerHardened, wherr := resolveGuardMetadataPosture(ctx, mdb, dia, guardRolesForBoot)
		if wherr != nil {
			return wherr
		}
		directoryWriterHardened = writerHardened
		if err := reconcileDirectoryWriterGuards(ctx, mdb, db, dia, writerHardened, guardRolesForBoot); err != nil {
			return err
		}
		if err := reconcileLineageGuardsForWorkspaceTree(ctx, mdb, dia, writerHardened, guardRolesForBoot); err != nil {
			return fmt.Errorf("sqlstore: lineage guards: %w", err)
		}
		if err := migrate.ApplyBatch(ctx, mdb, dia, coreTrackingTable, []migrate.Migration{
			coreFederationDataMigration(dia), coreAuditSchemaMigration(dia), coreAuditTreeMigration(dia),
			coreWorkspaceTreeMigration(dia), coreAuditTreeGuardMigration(dia), coreUserGroupWorkspaceMigration(dia),
			coreAuthSessionInventoryMigration(dia), coreGroupDerivedTokenRoleMigration(dia),
			coreAuthSessionIDPSessionMigration(dia), coreUserPasswordChangeMigration(dia),
			coreWebAuthnRPIDMigration(dia), coreMCPReachMigration(dia), coreSecretLastUseMigration(dia),
			coreSecretUseTallyMigration(dia), coreAuditActionTimeIndexMigration(dia), coreRecordingFrameReleaseMigration(dia, guardRolesForBoot),
			coreRefusalTallyMigration(dia), coreSignInProvenanceMigration(dia),
			coreAgentExternalIDIndexMigration(dia),
		}); err != nil {
			return fmt.Errorf("sqlstore: core reconciliation migrations: %w", err)
		}
		// The workspace lineage guard projects the v25 columns, so it moves to its
		// current edition only once they exist.
		if err := reconcileLineageWorkspaceTreeGuards(ctx, mdb, dia, writerHardened, guardRolesForBoot); err != nil {
			return fmt.Errorf("sqlstore: lineage workspace guards: %w", err)
		}
		// Every lineage definer function then moves to its edition 3: pg_temp last on its
		// search path and every type it names qualified.
		if err := reconcileLineageDefinerPath(ctx, mdb, dia, writerHardened, guardRolesForBoot); err != nil {
			return fmt.Errorf("sqlstore: lineage definer search path: %w", err)
		}
		if err := verifyAuditTreeGuard(ctx, mdb, dia, false); err != nil {
			return err
		}
		if err := reconcileVersionedAuditBlindGuards(ctx, mdb, dia); err != nil {
			return fmt.Errorf("sqlstore: audit blind guards: %w", err)
		}
		// The v11 verifier above already proves the exact evidence vocabulary.
		if err := applyModuleTables(ctx, mdb, dia, reg.moduleDescriptors()); err != nil {
			return fmt.Errorf("sqlstore: module tables: %w", err)
		}
		// Additively reconcile any column/index a MODULE descriptor gained since its
		// table's adoption. applyModuleTables adopts each descriptor as v1
		// ONCE — it never ALTERs an already-tracked table — and module descriptors
		// have no later-migration mechanism (unlike core's v21+, where every new
		// column ships with its own numbered migration), so without this per-boot
		// reconcile a nullable column appended to a module descriptor would exist on
		// a fresh DB but never on an in-place upgrade, bricking every read/write of
		// that table. Runs AFTER applyModuleTables (the tables exist) and BEFORE the
		// module file migrations (an authored migration may reference a reconciled
		// column, e.g. a unique index on it); a no-op on a fresh DB.
		if err := reconcileColumns(ctx, mdb, dia, reg.moduleDescriptors()); err != nil {
			return fmt.Errorf("sqlstore: reconcile module columns: %w", err)
		}
		// The SQLite recording frame delete trigger moves to the released-delete rule once
		// the module relation exists (PostgreSQL rebinds its guard in the guard edition
		// transition below, or creates it bound, on a fresh database).
		if err := reconcileSQLiteRecordingFrameGuard(ctx, mdb, dia); err != nil {
			return fmt.Errorf("sqlstore: recording frame guard: %w", err)
		}
		// SQLite keeps its tenant pin in a durable single-row table. Core data
		// reconciliation above deliberately binds its own partition and can leave
		// that pin selected. Authored module migrations are privileged boot work and
		// may backfill every tenant, so enter them with the cross-tenant scope clear.
		if err := clearMigrationTenantScope(ctx, mdb, dia); err != nil {
			return err
		}
		if err := applyModuleFileMigrations(ctx, mdb, dia, moduleMigrationsForBoot); err != nil {
			return fmt.Errorf("sqlstore: module file migrations: %w", err)
		}
		// THE CONTROL PLANE'S OWN ACL, BEFORE THE ROLLOUT READS OR OPENS ANYTHING.
		//
		// The order is a correctness requirement, not tidiness, and the version that had it the
		// other way round was wrong in a way no test noticed. On a split topology provisioned by
		// deploy/postgres/01-app-role.sql, ALTER DEFAULT PRIVILEGES grants the application role
		// INSERT on every FUTURE table the owner creates — so the three control-plane relations
		// were born insertable by it, and the ENTIRE rollout (open, attempts, receipts, fold,
		// close) ran before the revoke below took that away. Inside that window the application
		// pool could append a receipt, a gate event or an inventory activation beside the
		// engine's own, and every one of them would be inside the checkpoint the close attests.
		// A rollout that failed before reaching the revoke left the window open until the next
		// boot.
		//
		// The v6 DDL now revokes in its own transaction (see pgRevokeAllWritesUnlessOwner), which
		// covers databases created from this migration onward. This leg covers the rest: an
		// in-place upgrade whose relations predate that DDL, and ACL drift applied afterwards.
		// Both are re-asserted on every boot, because the DDL revoke runs once and never again.
		//
		// The posture is STRICTER than the append-only one — the application role is denied
		// INSERT too — because runtime traffic never writes this history.
		hardened, herr := resolveGuardMetadataPosture(ctx, mdb, dia, guardRolesForBoot)
		if herr != nil {
			return herr
		}
		if err := reconcileGuardMetadataACL(ctx, mdb, dia, hardened, guardRolesForBoot); err != nil {
			return err
		}
		// AND VERIFIED FROM THE APPLICATION POOL, here as well as before serving.
		//
		// The reconcile is a name-targeted REVOKE and cannot strip a privilege held through a
		// group role or through PUBLIC; only has_table_privilege asked AS the application role
		// sees those. Verifying once, at the end of Open, was too late for everything this
		// rollout is about to write — so the same check runs here, and the boot stops before a
		// single stream is read if the boundary is not in place.
		//
		// It runs on `db`, the application pool, while this callback holds the migration lock on
		// the owner pool. Those are different pools by construction in the split topology, and in
		// the single-role topology `hardened` is false and this returns immediately.
		if err := verifyGuardMetadataACL(ctx, db, dia, hardened); err != nil {
			return err
		}
		// THE APPEND-ONLY GUARD ROLLOUT. Here, and not earlier, because every relation it
		// targets has just been created or confirmed: a unit cannot lock a relation that does
		// not exist. And not later, because it must run inside this lock, on this connection,
		// which is the session that holds olivares.migrate.v1.
		//
		// It stays a SEPARATE leg from the append-only ACL reconcile below, on purpose: a row
		// trigger cannot observe TRUNCATE, so the receipt of a trigger unit does not and cannot
		// attest an ACL. Whatever this reports about guards says nothing about privileges.
		if _, err := runGuardAdmissionUnits(ctx, mdb, dia, guardCensus,
			observerDSN(cfg), hardened, guardReconcileSession); err != nil {
			return fmt.Errorf("sqlstore: append-only guard units: %w", err)
		}
		// Re-assert the append-only ACL for the effective application role, on every
		// boot, inside this same lock. The revoke is otherwise emitted only by
		// table-creation DDL, and every creation path above is one-shot — so on an
		// already-migrated database (i.e. every existing deployment) aiming the
		// revoke at the right role would otherwise change nothing at all. It runs on
		// the OWNER pool because only a table's owner may administer its ACL, and it
		// runs LAST so the tables it covers already exist.
		// AND THE GUARDS ON THE RELATIONS THAT RECORD ONE-WAY DECISIONS, which the
		// creation DDL cannot reach on a database that already exists. It runs BEFORE the
		// ACL reconcile below so the tables it guards are discovered by the same catalog
		// sweep and admitted to the scope inventory in this same boot, rather than a boot
		// later.
		if err := reconcileRolloutEvidenceGuards(ctx, mdb, dia); err != nil {
			return err
		}
		if err := reconcileAppendOnlyACL(ctx, mdb, dia, reg.appendOnlyTables()); err != nil {
			return err
		}
		if err := reconcileRecordingPurgePostgres(ctx, mdb, dia, guardRolesForBoot); err != nil {
			return err
		}
		// THE FENCING EPOCH RELATION, LAST, AND INSIDE THIS LOCK.
		//
		// It used to be born in pgLockBackend.ensure — i.e. after the elector is
		// constructed, which is AFTER the point the schema-only purpose returns. That
		// ordering quietly broke the ceremony this contract exists to support: an
		// operator who ran the migrate phase, granted on every relation that then
		// existed, and started the service would find the elector creating leader_epoch
		// afterwards, uncovered by the grant they had just applied — so `serve` still
		// needed future-object defaults, which is precisely what the manual route does
		// not have.
		//
		// Creating it HERE, as the owner, with the same shared statement the elector
		// runs, means the migrate phase leaves nothing for a later step to create. No
		// leadership is taken, no row is written and no epoch moves: this is the empty
		// table and nothing else.
		if dia.Name() == store.EnginePostgres {
			if err := ensureLeaderEpochRelation(ctx, mdb); err != nil {
				return fmt.Errorf("sqlstore: materialize the leader election fencing epoch: %w", err)
			}
		}
		if cfg.InitializeDirectoryWriter != nil && purpose != prepareSchemaOnly && maintenance == nil && accessEvidencePlan.FreshBootstrap != nil {
			if err := initializeFreshDirectoryWriter(ctx, mdb, dia, cfg, clock, guardRolesForBoot); err != nil {
				return fmt.Errorf("sqlstore: initialize fresh directory: %w", err)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	b.in, b.dia, b.clock = in, dia, clock
	b.posture, b.pub = posture, pub
	b.roles, b.adminRole = guardRolesForBoot, adminRoleForBoot
	b.reg, b.guardManifest = reg, guardManifestForBoot
	b.custodyRelation, b.custodyRelationErr = custodyRelation, custodyRelationErr
	b.readiness = readiness
	b.directoryHardened, b.evidenceRefusedSupported = directoryWriterHardened, evidenceRefusedSupported
	return nil
}

// recomputeAuditSpoolUsage replaces the mutable counter with the exact logical
// bytes represented by the values stored in audit_events. Text lengths are byte
// lengths on both engines; only the nullable payload_hash and sig columns need
// COALESCE, matching the dialect DDL.
//
// Pool split (Postgres): the cross-tenant SUM must run on the BYPASSRLS admin
// pool, but that role is deliberately read-only, so the counter UPDATE runs on
// the app pool — inside a transaction that FIRST locks the counter row. Every
// appender's budget guard takes the same row lock (lockSpoolUsage FOR UPDATE)
// before inserting, so while the baseline SUM runs no increment can commit:
// a rolling-restart recompute on a passive node can never overwrite an active
// node's in-flight increments with a stale snapshot. An appender that already
// passed its guard when we ask for the lock still holds the row lock, so we
// wait for it; once we hold the lock, uncommitted inserts are invisible to the
// SUM and their increments apply on top of the recomputed baseline — exact
// either way.
func recomputeAuditSpoolUsage(ctx context.Context, db, adminDB *sql.DB, dia dialect.Dialect) error {
	var byteExpr string
	switch dia.Name() {
	case store.EnginePostgres:
		byteExpr = `octet_length(id) + octet_length(tenant_id) + 8 + octet_length(occurred_at) +
octet_length(actor) + octet_length(actor_kind) + octet_length(action) +
octet_length(target_kind) + octet_length(target_id) + octet_length(meta) +
COALESCE(octet_length(meta_blind), 0) +
COALESCE(octet_length(payload_hash), 0) + octet_length(prev_hash) +
octet_length(hash) + COALESCE(octet_length(sig), 0)`
	case store.EngineSQLite:
		byteExpr = `length(CAST(id AS BLOB)) + length(CAST(tenant_id AS BLOB)) + 8 +
length(CAST(occurred_at AS BLOB)) + length(CAST(actor AS BLOB)) +
length(CAST(actor_kind AS BLOB)) + length(CAST(action AS BLOB)) +
length(CAST(target_kind AS BLOB)) + length(CAST(target_id AS BLOB)) +
length(CAST(meta AS BLOB)) + COALESCE(length(meta_blind), 0) +
COALESCE(length(payload_hash), 0) +
length(prev_hash) + length(hash) + COALESCE(length(sig), 0)`
	default:
		return fmt.Errorf("unsupported engine %q", dia.Name())
	}
	sumQuery := "SELECT COALESCE(SUM(" + byteExpr + "), 0) FROM " + auditTable

	if dia.Name() != store.EnginePostgres {
		// Single pool, single writer: one atomic statement.
		// #nosec G202 -- auditSpoolUsageTable and the summed byteExpr are internal dialect constants, no user input
		_, err := db.ExecContext(ctx, "UPDATE "+auditSpoolUsageTable+
			" SET bytes = ("+sumQuery+") WHERE id = 1")
		return err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if err := pinTxSearchPath(ctx, tx, dia); err != nil {
		return err
	}
	var locked int64
	if err := tx.QueryRowContext(ctx,
		"SELECT bytes FROM "+auditSpoolUsageTable+" WHERE id = 1 FOR UPDATE").Scan(&locked); err != nil {
		return err
	}
	var total int64
	if adminDB == db {
		// Same role, same pool: run the SUM inside the SAME transaction. Taking a
		// second pooled connection here was not only pointless — with MaxConns=1 it
		// deadlocked boot: the transaction held the pool's only connection while
		// this read waited forever for a free one. Inside the transaction the read
		// either succeeds or raises the FORCE-RLS error immediately, which Open
		// wraps with the configure-AdminDSN remediation.
		if err := tx.QueryRowContext(ctx, sumQuery).Scan(&total); err != nil {
			return err
		}
	} else if needsTxSearchPathPin(dia) {
		adminTx, err := adminDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer adminTx.Rollback() //nolint:errcheck // read-only transaction
		if err := pinTxSearchPath(ctx, adminTx, dia); err != nil {
			return err
		}
		if err := adminTx.QueryRowContext(ctx, sumQuery).Scan(&total); err != nil {
			return err
		}
	} else if err := adminDB.QueryRowContext(ctx, sumQuery).Scan(&total); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"UPDATE "+auditSpoolUsageTable+" SET bytes = $1 WHERE id = 1", total); err != nil {
		return err
	}
	return tx.Commit()
}

// AuditSpoolStatus implements store.AuditSpoolStatuser: the operator-visible
// state of the configured spool budget. UsedBytes is the exact incremental
// counter the writer's guard compares — no measurement, no hysteresis. The
// pending-drops aggregate is a genuinely cross-tenant read of the RLS-guarded
// audit_spool_gaps table, so on Postgres it runs on the admin pool; without a
// dedicated admin pool the read errors and the observability edge reports the
// status unavailable rather than a silent zero (its callers log and omit).
func (s *sqlStore) AuditSpoolStatus(ctx context.Context) (store.AuditSpoolStatus, bool, error) {
	if s.spoolMaxBytes <= 0 {
		return store.AuditSpoolStatus{}, false, nil
	}
	usageQuery := "SELECT bytes FROM " + engineQualifiedTable(s.dia, auditSpoolUsageTable) + " WHERE id = 1"
	var used int64
	if needsTxSearchPathPin(s.dia) {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool usage: %w", err)
		}
		defer tx.Rollback() //nolint:errcheck // read-only transaction
		if err := pinTxSearchPath(ctx, tx, s.dia); err != nil {
			return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool usage: %w", err)
		}
		if err := tx.QueryRowContext(ctx, usageQuery).Scan(&used); err != nil {
			return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool usage: %w", err)
		}
	} else if err := s.db.QueryRowContext(ctx, usageQuery).Scan(&used); err != nil {
		return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool usage: %w", err)
	}
	gapsQuery := "SELECT COUNT(*), COALESCE(SUM(dropped), 0) FROM " + engineQualifiedTable(s.dia, auditSpoolGapsTable)
	var pendingTenants int
	var pendingDrops int64
	if needsTxSearchPathPin(s.dia) {
		adminTx, err := s.adminDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool pending drops: %w", err)
		}
		defer adminTx.Rollback() //nolint:errcheck // read-only transaction
		if err := pinTxSearchPath(ctx, adminTx, s.dia); err != nil {
			return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool pending drops: %w", err)
		}
		if err := adminTx.QueryRowContext(ctx, gapsQuery).Scan(&pendingTenants, &pendingDrops); err != nil {
			return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool pending drops: %w", err)
		}
	} else if err := s.adminDB.QueryRowContext(ctx, gapsQuery).Scan(&pendingTenants, &pendingDrops); err != nil {
		return store.AuditSpoolStatus{}, true, fmt.Errorf("read audit spool pending drops: %w", err)
	}
	// Report the EFFECTIVE mode: the guard treats anything but an explicit
	// degrade as block, so an unset mode must surface as block.
	mode := s.spoolOnFull
	if mode != store.AuditSpoolDegrade {
		mode = store.AuditSpoolBlock
	}
	return store.AuditSpoolStatus{
		MaxBytes:           s.spoolMaxBytes,
		OnFull:             mode,
		UsedBytes:          used,
		Engaged:            used >= s.spoolMaxBytes,
		PendingDropTenants: pendingTenants,
		PendingDrops:       pendingDrops,
	}, true, nil
}

// Compile-time proof the store exposes the observability capability the
// console health summary and the residency decorator forward.
var _ store.AuditSpoolStatuser = (*sqlStore)(nil)

// newElector builds the leadership elector for the configured engine: a Postgres
// session-advisory-lock elector that opens its own dedicated lock pool, or the
// no-op always-leader for SQLite/single-node. log may be nil (defaults applied).
// resolveBlindingMode turns the configured metadata-commitment write rule into the
// boolean every audit writer uses.
//
//	"on"    → blind, and RECORD the actuation if it is not already recorded
//	"off"   → do not blind, and record nothing
//	empty   → follow what this ledger has already been actuated to
//
// The empty value follows a DURABLE record rather than re-deriving anything from
// the ledger's contents, and both halves of that matter.
//
// Re-deriving would make a deploy able to change the rule a live chain is being
// written under — the one thing this setting exists to prevent. A node that asked
// "does the ledger hold a blinded row?" and got a stale or differently-scoped
// answer would silently switch rules mid-chain; the recorded decision cannot
// drift, because it is written once and never restated (see
// reconcileAuditBlindingState for the seed).
//
// Asking the ledger is also not merely inelegant, it is not available: the
// question is cross-tenant and audit_events carries FORCE row-level security
// whose policy calls current_setting('app.tenant_id') without missing_ok, so from
// the application pool with no tenant bound it RAISES rather than answering. That
// is not hypothetical — it is the same failure, with the same SQLSTATE 42704, that
// once broke every Postgres boot through reconcileCoreData (see the comment
// there). An admin pool is not a way out either: adminDB EQUALS db whenever no
// separate AdminDSN is configured, which is the ordinary single-DSN deployment.
//
// Turning it on is irreversible for the rows it seals: a node still running a
// binary without blinding support reports a blinded row as a hash mismatch — a
// legitimate history denounced as forged. Recording the act is what makes that
// door visible after the fact instead of being inferred from the data.
//
// The decision is per process and needs no consensus: rows carry their own rule,
// so nodes that disagree during a rollout still produce one verifiable chain.
func resolveBlindingMode(ctx context.Context, db execQuerier, dia dialect.Dialect, mode store.AuditBlindingMode) (bool, error) {
	switch mode {
	case store.AuditBlindingOff:
		// Refuse rather than quietly weaken. Once a ledger has been actuated, "off"
		// asks it to go back to sealing metadata under a rule that a holder of one
		// exported line can confirm by guessing — reopening, for every new record,
		// the oracle the actuation closed. The resulting chain still verifies end to
		// end, so nothing downstream would look wrong; a config that drifted back to
		// "off" on one node would silently produce a stream of weaker records.
		//
		// Failing at BOOT is the right moment: it is loud, it is before any evidence
		// is written, and it does not touch the mid-rollout node running an older
		// binary, which never reads this setting at all.
		_, actuated, err := blindingState(ctx, db, dia)
		if err != nil {
			return false, err
		}
		if actuated {
			return false, fmt.Errorf("sqlstore: refusing to start: audit metadata blinding is set to %q, but this ledger has already been actuated onto the blinded rule. Sealing new events under the legacy rule again would make each new metadata commitment a deterministic function of that record's metadata alone, so a holder of one exported line could confirm a guessed value — the exact exposure the actuation closed, reopened for every record written from now on. Rows already sealed are unaffected and keep verifying. Remove the setting to follow the ledger, or set it to %q",
				store.AuditBlindingOff, store.AuditBlindingOn)
		}
		return false, nil
	case store.AuditBlindingOn:
		if err := recordBlindingActuation(ctx, db, dia); err != nil {
			return false, err
		}
		return true, nil
	case store.AuditBlindingAuto:
	default:
		return false, fmt.Errorf("sqlstore: unknown audit meta blinding mode %q (want %q, %q or empty)",
			mode, store.AuditBlindingOn, store.AuditBlindingOff)
	}
	defaultBlinded, _, err := blindingState(ctx, db, dia)
	if err != nil {
		return false, err
	}
	if defaultBlinded {
		// This ledger's rule IS the blinded one, so a process following the default is
		// about to write blinded rows — which is the act, and it is recorded now
		// rather than inferred later.
		if err := recordBlindingActuation(ctx, db, dia); err != nil {
			return false, err
		}
		return true, nil
	}
	slog.Warn("audit: metadata blinding is OFF for new events because this ledger has not been actuated onto the blinded rule: it already held events sealed under the previous one when the blind column was added. A node still running an older binary would report a blinded row as a hash mismatch, so upgrade every node first, then set OLIVARES_AUDIT_META_BLINDING=on — an act that is irreversible for the rows it seals. Reading always accepts both rules, and a chain that interleaves them verifies end to end.")
	return false, nil
}

// blindingState reads the ledger's two durable facts: which rule is this ledger's
// default, and whether any process has actually resolved to writing blinded rows.
// It reads global bookkeeping, never the RLS-guarded ledger.
func blindingState(ctx context.Context, db execQuerier, dia dialect.Dialect) (defaultBlinded, actuated bool, err error) {
	var d, a int64
	q := dia.Rebind("SELECT default_blinded, actuated FROM " + dialect.AuditBlindingStateTable + " WHERE id = 1")
	if err := db.QueryRowContext(ctx, q).Scan(&d, &a); err != nil {
		return false, false, fmt.Errorf("sqlstore: resolve audit meta blinding: %w", err)
	}
	return d != 0, a != 0, nil
}

// recordBlindingActuation marks this ledger as actuated onto the blinded rule.
// It is idempotent and one-way: it never returns a ledger to the legacy rule,
// because "off" is a statement about what this PROCESS writes next, while the
// record is a statement about what this LEDGER has already been told to do — and
// rows already sealed with a blind cannot be unsealed. An operator who sets "off"
// after actuating still writes legacy rows, and reading keeps working, but the
// ledger does not forget that the door was opened.
func recordBlindingActuation(ctx context.Context, db execQuerier, dia dialect.Dialect) error {
	// Both facts move together: actuating a ledger IS declaring that its rule is
	// the blinded one, which is what the default mode must follow from here on. If
	// only the actuation bit moved, a later boot on the default would read the old
	// rule and quietly go back to sealing unblinded records — the regression this
	// whole mechanism exists to make impossible.
	q := dia.Rebind("UPDATE " + dialect.AuditBlindingStateTable +
		" SET actuated = 1, default_blinded = 1 WHERE id = 1 AND actuated = 0")
	res, err := db.ExecContext(ctx, q)
	if err != nil {
		return fmt.Errorf("sqlstore: record audit meta blinding actuation: %w", err)
	}
	if n, aerr := res.RowsAffected(); aerr == nil && n > 0 {
		slog.Warn("audit: metadata blinding ACTUATED on this ledger. Every event sealed from now on commits its metadata under the blinded rule, and that is irreversible for those rows: a node still running a binary without blinding support will report them as a hash mismatch. Reading accepts both rules, and a chain that interleaves them verifies end to end.")
	}
	return nil
}

func newElector(cfg store.Config, log *slog.Logger) (elector, error) {
	if cfg.Engine == store.EnginePostgres {
		return newPGElector(cfg, log)
	}
	return newAlwaysLeader(), nil
}

// withMigrationLock runs fn while holding a cluster-wide session-level advisory
// lock on Postgres, so concurrent node boots serialize their schema changes. The
// lock is held on a dedicated checked-out connection, and fn RUNS ON THAT SAME
// CONNECTION (residual R1): the schema work is then serialized behind the lock it
// is protected by, instead of asking the pool for a second connection it may not
// have. That closes a boot HANG on a one-connection pool and — the reason it
// matters beyond the hang — it makes session-scoped settings meaningful, because
// lock_timeout set here governs the very statements it was set for.
//
// On SQLite there is nothing to serialize across, so fn runs on the pool directly.
func withMigrationLock(ctx context.Context, db *sql.DB, dia dialect.Dialect, fn func(dialect.Execer) error) error {
	if dia.Name() != store.EnginePostgres {
		return fn(db)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("sqlstore: migration lock conn: %w", err)
	}
	// This wrapper owns retirement. A restore operation borrows the pinned form
	// below and retires its session only after releasing its outer restore lock.
	defer func() { _ = forceDiscard(conn) }()
	return withPinnedMigrationLock(ctx, conn, fn)
}

// withPinnedMigrationLock never closes or replaces conn. Its owner must retire
// the physical session on every path, including failed/uncertain acquisition and
// reentrant locks left by work. Restore control work uses its exclusive holder
// here, so losing that holder also kills the transaction that could commit.
func withPinnedMigrationLock(ctx context.Context, conn *sql.Conn, fn func(dialect.Execer) error) (err error) {
	// acquireAttempted, not "locked": the flag governs only whether an explicit
	// unlock is worth attempting. It does NOT govern whether the session may be
	// pooled, because that question has the same answer on every path — no.
	//
	// In particular an acquisition that returned an ERROR may still hold the lock:
	// a canceled or timed-out pg_advisory_lock can be granted server-side before
	// the cancellation arrives, and the client then sees a failure for a lock it
	// actually owns. Returning that session to the pool hands the next user a lock
	// nobody believes exists.
	acquireAttempted := false
	defer func() {
		// The unlock is BOUNDED and its boolean result is CHECKED, and the session is
		// then ALWAYS retired rather than returned to the pool — on EVERY exit path,
		// including the acquisition error above.
		//
		// Bounded, because the release must still run when boot was canceled but a
		// release that hangs must not hold boot open. Checked, because
		// pg_advisory_unlock returns a BOOLEAN — false means "this session did not
		// hold that lock" — so discarding the result cannot tell a release from a
		// no-op.
		//
		// Always retired, because "one unlock returned true" does NOT prove the
		// session is clean: pg_advisory_lock is RE-ENTRANT per session, so if any
		// migration step took the same key again the count is 2, a single unlock
		// reports true, and the session would go back to the pool still holding it.
		// pgx's ResetSession does not clear advisory locks on reuse, so the next
		// user of that pooled session would inherit a stale lock count. After
		// arbitrary migration work the lock state is never KNOWN clean, and this
		// package's rule is that such a session is never pooled (see forceDiscard).
		// Retiring it is also the stronger remedy for the lock itself: ending the
		// session releases every session-level lock it held, server-side. The cost
		// is one re-dial, once per boot.
		if acquireAttempted {
			uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), migrationUnlockTimeout)
			defer cancel()
			var released bool
			if uerr := conn.QueryRowContext(uctx,
				"SELECT pg_catalog.pg_advisory_unlock(pg_catalog.hashtextextended('olivares.migrate.v1', 0))").
				Scan(&released); uerr != nil || !released {
				slog.Warn("the migration advisory lock could not be confirmed released; its session is being retired, which releases the lock server-side",
					"released", released, "err", uerr)
				err = errors.Join(err, fmt.Errorf("sqlstore: migration lock release unconfirmed (released=%t): %v", released, uerr))
			}
		}
	}()
	acquireAttempted = true
	budget := newCoordinationBudget()
	attempts, err := acquireCoordinationLock(ctx, conn, budget, logLockAttempt)
	if err != nil {
		return err
	}
	if attempts > 1 {
		slog.Info("migration coordination lock acquired after waiting for another node",
			"attempts", attempts)
	}
	return fn(conn)
}

func clearMigrationTenantScope(ctx context.Context, db dialect.Execer, dia dialect.Dialect) error {
	if dia.Name() != store.EngineSQLite {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlstore: begin migration scope reset: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if err := dia.ClearTenant(ctx, tx); err != nil {
		return fmt.Errorf("sqlstore: clear migration tenant scope: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlstore: commit migration scope reset: %w", err)
	}
	return nil
}

// resolveSQLiteTargetFor produces the ONE destination this preparation opens and
// fences.
//
// When a boot handed down an admission, the destination is the one that admission
// already froze — it is NOT resolved a second time. Resolving again and using the
// new answer is a path-resolved-twice escape: between the two resolutions a symlink
// can be repointed, and the fence would then be on the first answer and the driver
// on the second. What IS checked is that the caller has not changed the DSN, and a
// changed DSN is refused rather than admitted (see LocalAdmission.Open).
func resolveSQLiteTargetFor(cfg store.Config, admission *LocalAdmission) (opgate.SQLiteTarget, error) {
	if admission != nil {
		return admission.target, nil
	}
	target, err := opgate.ResolveSQLiteTarget(cfg.DSN)
	if err != nil {
		// A destination this build cannot prove is UNKNOWN coordination, never an
		// unfenced open. The old code returned "" from a string-stripper here and
		// carried on with no anchor at all.
		return opgate.SQLiteTarget{}, fmt.Errorf("%w: %v", ErrRestoreCoordinationUnknown, err)
	}
	return target, nil
}

// openDB opens the backend pool for a caller that holds no fenced target of its own
// — the PostgreSQL probes, the migration-status reader and the maintenance readers.
// It resolves any SQLite DSN through the SAME authority, so no second grammar
// survives anywhere in this package, and it fences nothing: none of these callers
// publishes a store.
func openDB(cfg store.Config) (*sql.DB, error) {
	var target opgate.SQLiteTarget
	if cfg.Engine == store.EngineSQLite {
		resolved, err := opgate.ResolveSQLiteTarget(cfg.DSN)
		if err != nil {
			return nil, err
		}
		target = resolved
	}
	return openDBWithTarget(cfg, target)
}

// openDBWithTarget opens the backend pool with engine-appropriate settings.
//
// SQLite is given the RESOLVED target rather than cfg.DSN: the destination that was
// fenced above and the destination the driver opens have to be the same one, and the
// only way to guarantee that is to derive both from a single resolution.
func openDBWithTarget(cfg store.Config, target opgate.SQLiteTarget) (*sql.DB, error) {
	switch cfg.Engine {
	case store.EngineSQLite:
		return openSQLiteTarget(target)
	case store.EnginePostgres:
		return openPostgres(cfg)
	default:
		return nil, fmt.Errorf("sqlstore: unsupported engine %q", cfg.Engine)
	}
}

// openSQLite opens a pure-Go SQLite pool. It is pinned to a single connection:
// SQLite is single-writer, and the per-connection scope pin and the gap-free
// audit sequence both rely on serialized access.
// sqlitePragmas are passed as DSN parameters rather than executed after opening the
// pool. The driver applies them inside its own per-connection setup, so EVERY
// physical connection is configured — including a replacement dialed after
// database/sql discards one it considers broken. A post-open Exec configures only
// whichever connection happened to serve that single call, and a replacement would
// silently come up with SQLite's defaults (foreign_keys OFF, busy_timeout 0,
// journal_mode DELETE).
//
// recursive_triggers is a security guard, not a tuning knob. SQLite's REPLACE
// conflict resolution DELETES the conflicting row, and those deletes fire BEFORE
// DELETE triggers only when recursive_triggers is enabled. Every append-only table in
// this schema is enforced by exactly such a trigger, so with it off an INSERT OR
// REPLACE quietly overwrites an append-only row — a promoted evidence-policy fact,
// an audit event — and the immutability guard never runs. It bounds application
// writes; a caller with raw file access can always open its own connection, which is
// why immutability also relies on the guards themselves.
//
// secure_delete makes SQLite write zeros over what a statement deletes or replaces, instead of
// leaving it readable in the file's free space. It does not reach the copies SQLite leaves when it
// moves a row between pages, nor what a connection without it deleted earlier: an erasure also
// writes the file again (ReclaimErasedSpace).
var sqlitePragmas = []string{
	"busy_timeout(5000)",
	"foreign_keys(1)",
	"journal_mode(WAL)",
	"recursive_triggers(1)",
	"secure_delete(1)",
	opgate.SQLiteTempStoreMemory,
}

// openSQLite resolves a DSN through the one authority and opens it.
//
// Production paths do NOT come through here: they resolve once, fence what they
// resolved, and call openSQLiteTarget with that frozen target. This entry point
// exists for callers that hold only a DSN and publish nothing, and it resolves
// rather than strips so that no second grammar can appear behind it.
func openSQLite(dsn string) (*sql.DB, error) {
	target, err := opgate.ResolveSQLiteTarget(dsn)
	if err != nil {
		return nil, err
	}
	return openSQLiteTarget(target)
}

func openSQLiteTarget(target opgate.SQLiteTarget) (*sql.DB, error) {
	dsn := target.DriverDSN()
	if dsn == "" {
		// Only a zero target reaches this, and only from a caller that skipped the
		// resolver. ResolveSQLiteTarget maps the empty DSN to the in-memory database
		// explicitly, so this is a floor and not the place the default is decided.
		dsn = ":memory:"
	}
	if err := checkSQLiteFiles(target.CanonicalPath(), true); err != nil {
		return nil, err
	}
	dsn = opgate.SQLiteDSNWithPragmas(dsn, sqlitePragmas...)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	// Force the first connection now so a bad pragma fails here, at Open, instead of
	// at the first query.
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite pragmas %v: %w", sqlitePragmas, err)
	}
	if err := restrictSQLiteFiles(target.CanonicalPath()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// preflightSQLiteSchemaVersions runs the core and module version preflights on an
// existing SQLite store before the pool opens it. The pool's DSN switches the store to
// WAL (a persistent change) and the pool narrows its file modes, so a store a newer
// release migrated must be refused before either. The connection here sets no journal
// mode and only reads; a missing file is a fresh store and is not created here.
//
// The connection is built from the frozen canonical path alone and opened with
// mode=ro, so none of the caller's DSN options (a journal_mode, user_version or
// application_id pragma, a read-write mode) is replayed: reading is enforced by the
// open mode, not by the preflight's good behavior.
func preflightSQLiteSchemaVersions(
	ctx context.Context,
	target opgate.SQLiteTarget,
	dia dialect.Dialect,
	plans []moduleFileMigrationPlan,
) error {
	path := target.CanonicalPath()
	if target.Memory() || path == "" {
		return nil
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("sqlstore: schema version preflight: %w", err)
	}
	if err := checkSQLiteFiles(path, false); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", sqliteReadOnlyPreflightDSN(path))
	if err != nil {
		return fmt.Errorf("sqlstore: schema version preflight: %w", err)
	}
	defer db.Close() //nolint:errcheck // read-only use; nothing to flush
	db.SetMaxOpenConns(1)
	if err := preflightCoreMigrationVersion(ctx, db, dia, coreSupportedMigrationVersion); err != nil {
		return err
	}
	return preflightModuleMigrationVersions(ctx, db, dia, plans)
}

// sqliteReadOnlyPreflightDSN names path as a read-only SQLite URI. The path is
// escaped as a URI path so a '?', '#' or '%' in it stays part of the file name.
func sqliteReadOnlyPreflightDSN(path string) string {
	u := url.URL{Scheme: "file", Path: path}
	return u.String() + "?mode=ro&_pragma=" + url.QueryEscape("busy_timeout(5000)")
}

// sqliteFilePerm is the mode the store's own files are held at. Until the
// engine stated no mode at all: the database landed at whatever the SQLite
// driver's 0666 became under the process umask — 0644 on a default umask, so
// world-readable. The containing data directory is 0700 (secure.EnsureDir), which
// is what actually keeps other users out, but a governance store's own bytes
// should not depend on an inherited umask to be unreadable. WAL and SHM are
// included: they carry committed page images, so a lax mode there is the same
// exposure by another name.
const sqliteFilePerm = 0o600

// checkSQLiteFiles looks at the database and its WAL/SHM sidecars before SQLite opens them.
// Files another account owns, or that their owner may not read and write, are none the engine
// leaves: they are refused, with the command that repairs them. Any wider mode is one an
// installation may have (a umask, a restore, a volume shared with a group): with tighten it is
// narrowed to sqliteFilePerm, says so in the log, and the store opens.
func checkSQLiteFiles(path string, tighten bool) error {
	if path == "" {
		return nil
	}
	var narrowed []string
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		perm, refused := info.Mode().Perm(), ""
		switch {
		case secure.ForeignOwner(info):
			refused = "it belongs to another account"
		case perm&0o600 != 0o600 && os.Geteuid() != 0:
			refused = fmt.Sprintf("its owner may not read and write it (%#o)", perm)
		case perm&0o077 != 0 && tighten:
			if err := os.Chmod(p, sqliteFilePerm); err != nil {
				return fmt.Errorf("sqlstore: restrict %s to %#o: %w", p, sqliteFilePerm, err)
			}
			narrowed = append(narrowed, fmt.Sprintf("%s (%#o)", p, perm))
		}
		if refused != "" {
			return fmt.Errorf("sqlstore: refusing to open %s: %s; repair it with: %s", p, refused, secure.RepairCommand(p, sqliteFilePerm))
		}
	}
	if len(narrowed) > 0 {
		slog.Warn("sqlstore: the database was open to other accounts of this server; it is now the engine's alone",
			"files", strings.Join(narrowed, ", "), "now", fmt.Sprintf("%#o", sqliteFilePerm))
	}
	return nil
}

// restrictSQLiteFiles narrows the database and its WAL/SHM sidecars to
// sqliteFilePerm. It is a no-op for an in-memory database, which has no files.
// Files that do not exist are skipped rather than created.
//
// ⛔ IT TAKES THE CANONICAL PATH, NOT A DSN, and the DSN version it replaces was the
// third copy of a grammar this package had no business owning. Its
// `strings.Contains(dsn, "mode=memory")` classified a real on-disk database as
// in-memory whenever those characters appeared anywhere in the string, and its
// `TrimPrefix("file:")` plus cut-at-`?` produced an undecoded path — so on
// `file:/var/lib/olivares/real%20db.sqlite` it would have chmodded a file literally
// named `real%20db.sqlite` and left the actual database at its inherited mode. The
// caller now passes the same frozen identity the fence used.
func restrictSQLiteFiles(path string) error {
	if path == "" {
		return nil
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.Chmod(p, sqliteFilePerm); err != nil {
			return fmt.Errorf("sqlstore: restrict %s to %#o: %w", p, sqliteFilePerm, err)
		}
	}
	return nil
}

// openPostgres opens the Postgres APPLICATION pool via the pgx stdlib driver. The
// DSN is the non-owner, non-superuser, NOBYPASSRLS application role; the dedicated
// cross-tenant admin pool is opened separately from AdminDSN (openAdminPool).
func openPostgres(cfg store.Config) (*sql.DB, error) {
	return openPGPinnedToEngineSchemaForPoolMode(cfg.DSN, cfg.MaxConns, cfg.PoolMode)
}

// openPGPinnedToEngineSchema opens a Postgres pool whose every physical connection
// starts with search_path pinned to the engine's schema, and returns a function that
// releases the driver registration when the pool is closed.
//
// This is a correctness requirement, not tidiness. The engine writes and reads its
// tables with UNQUALIFIED names, while every guard it installs and every check it
// runs addresses dialect.EngineSchema explicitly. Left to the connection's inherited
// search_path those are not the same relation: a schema earlier in the path can
// SHADOW an engine table, and then the boot verifies a locked-down public.audit_events
// while the runtime happily writes — and truncates — an unguarded shadow of it. That
// was measured, end to end, before this pin existed.
//
// The pin is applied PER PHYSICAL CONNECTION with set_config, not shipped in the
// startup packet. pgx copies ConnConfig.RuntimeParams verbatim into the StartupMessage
// (pgconn/pgconn.go:402), and a startup packet is exactly where a connection pooler
// gets to have an opinion: PgBouncer accepts only the handful of parameters it can
// track and rejects anything else with `FATAL: unsupported startup parameter`, in
// session mode as well as transaction mode. Since the engine needs session pooling at
// most, a pooled deployment that booted fine before would stop dialing at all — and
// the obvious operator workaround, ignore_startup_parameters, makes the pooler DROP the
// parameter, which would leave the pin silently absent. This codebase already paid for
// that lesson once through the DSN (leader_pg.go, the FATAL 42704 note).
//
// set_config costs nothing by comparison: it applies to every connection the pool ever
// opens, including ones created long after boot; it overrides role- and database-level
// defaults just as a startup parameter would; and because it RETURNS the value it
// installed, the same round trip proves the pin took. That check is fail-closed on
// purpose — an unverifiable pin is worse than none, since every guard and every boot
// check addresses dialect.EngineSchema literally and would go on reporting a
// locked-down schema while the runtime wrote somewhere else.
//
// One property the startup form DOES have and this one does not, stated so nobody has
// to rediscover it: a session value is what RESET restores AWAY from, while a startup
// value is the reset target. Measured — after a reset, the session form yields
// `"$user", public` and the startup form `public`. It is not a live gap today: pgx
// v5.10.0's default ResetSession does not touch GUCs, this repository issues no
// `RESET search_path` or `DISCARD ALL`, and every new physical connection runs this
// hook before it is used. Anything that adds a reset hook, or moves to transaction
// pooling, must re-pin.
func openPGPinnedToEngineSchema(dsn string, maxConns int) (*sql.DB, error) {
	return openPGPinnedToEngineSchemaForPoolMode(dsn, maxConns, store.PGPoolModeSession)
}

// openPGPinnedToEngineSchemaForPoolMode opens a Postgres pool pinned to
// dialect.EngineSchema and applies transaction-pooling execution-mode defaults
// when poolMode is store.PGPoolModeTransaction.
func openPGPinnedToEngineSchemaForPoolMode(dsn string, maxConns int, poolMode store.PGPoolMode) (*sql.DB, error) {
	connCfg, err := pgEngineConnConfigForPoolMode(dsn, poolMode)
	if err != nil {
		return nil, err
	}
	// stdlib.OpenDB rather than RegisterConnConfig + sql.Open: the register form
	// stashes the config — password included — in a process-global map that must be
	// released by name, and a pool that outlives its registration entry (or forgets
	// to unregister) leaks both memory and credentials. This form owns nothing global.
	// Pinned at the ValidateConnect stage as well as AfterConnect in session mode:
	// a DSN carrying target_session_attrs makes pgx run `select pg_is_in_recovery()`
	// UNQUALIFIED before AfterConnect ever fires, and the owner and admin pools
	// authenticate as roles more privileged than the application role that could
	// define a shadow of it.
	//
	// In transaction pooling mode, NEVER send session-level set_config(..., false)
	// in ValidateConnect or AfterConnect: server connections are multiplexed across
	// clients, so any ValidateConnect hook runs inside a transaction with SET LOCAL
	// search_path, and runtime transactions re-pin search_path transaction-locally
	// (is_local=true).
	var db *sql.DB
	if poolMode.IsTransaction() {
		db = stdlib.OpenDB(*pinBeforeValidateForTransactionMode(connCfg, dialect.EngineSchema))
	} else {
		db = stdlib.OpenDB(*pinBeforeValidate(connCfg, dialect.EngineSchema), stdlib.OptionAfterConnect(pinSearchPath))
	}
	if maxConns > 0 {
		db.SetMaxOpenConns(maxConns)
	}
	return db, nil
}

// pgEngineConnConfig parses a DSN into the connection config every engine pool uses.
//
// It deliberately adds NOTHING to RuntimeParams. Those are startup-packet parameters,
// and a connection pooler is entitled to reject any it does not track — so a parameter
// added here would take out every pooled deployment at the dial, before a single one of
// this package's actionable errors could be produced. Session state the engine needs
// goes in pinSearchPath, which runs as an ordinary query on each new connection.
func pgEngineConnConfig(dsn string) (*pgx.ConnConfig, error) {
	connCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlstore: parse postgres dsn: %w", err)
	}
	return connCfg, nil
}

// pgEngineConnConfigForPoolMode parses dsn and, in transaction pool mode,
// defaults DefaultQueryExecMode to pgx.QueryExecModeDescribeExec unless the
// operator explicitly configured default_query_exec_mode in the DSN. Using
// unnamed statements avoids prepared-statement collisions across PgBouncer
// server-connection reassignments.
func pgEngineConnConfigForPoolMode(dsn string, poolMode store.PGPoolMode) (*pgx.ConnConfig, error) {
	connCfg, err := pgEngineConnConfig(dsn)
	if err != nil {
		return nil, err
	}
	if poolMode.IsTransaction() && !store.PGDSNHasQueryExecMode(dsn) {
		connCfg.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	}
	return connCfg, nil
}

// needsTxSearchPathPin reports whether dia requires transaction-local
// search_path re-pinning (PostgreSQL transaction pool mode).
func needsTxSearchPathPin(dia dialect.Dialect) bool {
	pinner, ok := dia.(dialect.TxSearchPathPinner)
	return ok && pinner.NeedsTxSearchPathPin()
}

// engineQualifiedTable returns table qualified with dialect.EngineSchema on
// PostgreSQL and unqualified on SQLite.
func engineQualifiedTable(dia dialect.Dialect, table string) string {
	if dia.Name() == store.EnginePostgres {
		return dialect.EngineSchema + "." + table
	}
	return table
}

// pinTxSearchPath re-pins search_path transaction-locally on tx when the
// dialect runs in PostgreSQL transaction pool mode. It is a no-op otherwise.
func pinTxSearchPath(ctx context.Context, tx *sql.Tx, dia dialect.Dialect) error {
	if pinner, ok := dia.(dialect.TxSearchPathPinner); ok {
		return pinner.PinTxSearchPath(ctx, tx)
	}
	return nil
}

// withPinnedReadOnlyQuerier executes fn inside a read-only transaction with
// transaction-local search_path pinning when PostgreSQL transaction pooling is
// active, and against db directly otherwise.
func withPinnedReadOnlyQuerier(ctx context.Context, db *sql.DB, dia dialect.Dialect, fn func(dialect.Querier) error) error {
	if !needsTxSearchPathPin(dia) {
		return fn(db)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // read-only verification never commits
	if err := pinTxSearchPath(ctx, tx, dia); err != nil {
		return err
	}
	return fn(tx)
}

// pinSearchPath sets search_path to the engine's schema on a freshly established
// connection and refuses the connection unless the server confirms the value it
// installed. The name is bound as a parameter, never interpolated.
//
// set_config is called SCHEMA-QUALIFIED, and that qualification is load-bearing rather
// than stylistic. This hook is the one statement that runs while the search_path is
// still whatever the connection inherited, so it is the only place in the engine where
// an unqualified name can be resolved by an attacker-controlled schema. A search_path
// that names a writable schema ahead of pg_catalog — legal, and settable per role —
// lets a same-signature `other.set_config(text, text, boolean)` return the expected
// value while changing nothing: the hook would report success and every later query
// would still resolve shadows. Measured: `actual_search_path="other, pg_catalog,
// public" current_schema="other"` with the pin reporting no error.
//
// Everything after this point is safe unqualified: once search_path is set to the
// engine schema alone, pg_catalog is implicitly searched first again, so the shadowing
// window closes with this statement.
//
// The read-back is defense in depth against something between this process and the
// server rewriting the statement; a conforming PostgreSQL always returns what it
// stored, so that branch is NOT exercised by the suite and is not claimed to be.
func pinSearchPath(ctx context.Context, conn *pgx.Conn) error {
	var got string
	if err := conn.QueryRow(ctx, "SELECT pg_catalog.set_config('search_path', $1, false)", dialect.EngineSchema).Scan(&got); err != nil {
		return fmt.Errorf("sqlstore: pin search_path to %q: %w", dialect.EngineSchema, err)
	}
	if got != dialect.EngineSchema {
		return fmt.Errorf("%w: search_path reads back as %q after pinning it to %q; something between this process and the server is rewriting it, so the engine's unqualified SQL and its schema-pinned guards would address different relations",
			store.ErrEngineSchemaUnusable, got, dialect.EngineSchema)
	}
	return nil
}

// verifyDirectPoolMatchesAppRole verifies that a DirectDSN opened in
// single-role mode (!OwnerConfigured) authenticates as the exact same role as
// the application pool. If the application role is unknown, the direct pool's
// role cannot be read, or the two roles differ, startup fails closed without
// echoing any DSN credentials.
func verifyDirectPoolMatchesAppRole(
	ctx context.Context,
	dia dialect.Dialect,
	directDB dialect.Querier,
	appRole guardRoleFact,
) error {
	if !appRole.Known || appRole.Role == "" {
		return fmt.Errorf("sqlstore: single-role direct pool requires a known application role identity to verify parity; configure --owner-dsn for a distinct migration owner role or ensure the application role identity is readable")
	}
	var directRole string
	if dp, perr := dia.ConnRolePosture(ctx, directDB); perr == nil && dp.Role != "" {
		directRole = dp.Role
	} else if id, iderr := dia.ConnRoleIdentity(ctx, directDB); iderr == nil && id != "" {
		directRole = id
	} else {
		return fmt.Errorf("sqlstore: could not verify direct pool role identity for single-role topology: posture_err=%v identity_err=%v", perr, iderr)
	}
	if directRole != appRole.Role {
		return fmt.Errorf("sqlstore: direct pool authenticates as role %q, which differs from application role %q in single-role mode; configure --owner-dsn for a distinct migration owner role or align OLIVARES_PG_DIRECT_DSN with the application role", directRole, appRole.Role)
	}
	return nil
}

// openAdminPool opens the dedicated cross-tenant admin pool from cfg.AdminDSN
// (Postgres only) and validates its privilege. Unlike the application pool, this
// pool is SUPPOSED to bypass row-level security — that is the whole point: a
// genuinely cross-tenant System read (the org list) must see every tenant's rows,
// which FORCE RLS would otherwise filter to the cleared tenant GUC. So the boot
// guard is INVERTED here: the role MUST be able to bypass RLS (superuser or
// BYPASSRLS), and is held to least privilege (BYPASSRLS, NOT superuser) so it can
// read across tenants but not, say, alter the schema. A superuser is refused
// unless the operator opts into privileged roles. There is no fallback to
// OwnerDSN/DSN: under FORCE RLS those roles do not bypass, so they would silently
// return an empty list — exactly the failure this pool exists to remove.
func openAdminPool(ctx context.Context, dia dialect.Dialect, cfg store.Config) (*sql.DB, error) {
	// Pinned to the engine schema: this pool runs unqualified cross-tenant reads, so
	// an inherited search_path would let it read a shadow of the table the rest of
	// the engine guards.
	adb, err := openPGPinnedToEngineSchemaForPoolMode(cfg.AdminDSN, cfg.MaxConns, cfg.PoolMode)
	if err != nil {
		return nil, fmt.Errorf("sqlstore: open admin pool: %w", err)
	}
	posture, perr := dia.ConnRolePosture(ctx, adb)
	if perr != nil {
		_ = adb.Close()
		return nil, fmt.Errorf("sqlstore: admin pool role posture: %w", perr)
	}
	if !posture.RLSUnsafe() {
		_ = adb.Close()
		return nil, fmt.Errorf("sqlstore: --admin-dsn role %q is %s and cannot perform cross-tenant reads under FORCE row-level security; grant it BYPASSRLS (see deploy/postgres/01-app-role.sql)", posture.Role, posture.Why())
	}
	if posture.Superuser && !cfg.AllowPrivilegedRole {
		_ = adb.Close()
		return nil, fmt.Errorf("sqlstore: --admin-dsn role %q is a SUPERUSER (more privilege than the cross-tenant admin pool needs); provision a NOSUPERUSER BYPASSRLS role (deploy/postgres/01-app-role.sql) or set --allow-privileged-db-role to accept it", posture.Role)
	}
	return adb, nil
}

func (s *sqlStore) Engine() store.Engine { return s.engine }

func (s *sqlStore) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// OutsideSchemaPresent implements store.OutsideSchemaProber. pg_namespace lists every
// schema of the database, unlike information_schema, which hides the schemas this role
// holds no privilege on: an unprivileged store must not read another owner's schema as absent.
func (s *sqlStore) OutsideSchemaPresent(ctx context.Context, schema string) (bool, error) {
	if s.engine != store.EnginePostgres {
		return false, fmt.Errorf("sqlstore: a schema's presence is asked of a PostgreSQL store, not %s", s.engine)
	}
	var present bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname = $1)`, schema).Scan(&present)
	if err != nil {
		return false, fmt.Errorf("sqlstore: read whether schema %q exists: %w", schema, err)
	}
	return present, nil
}

var _ store.OutsideSchemaProber = (*sqlStore)(nil)

// KindRowsPresent implements store.KindRowsProber. On PostgreSQL, row security would hide
// another tenant's rows and read as absence, so it refuses there.
func (s *sqlStore) KindRowsPresent(ctx context.Context, kinds []model.Kind) (bool, error) {
	if s.engine != store.EngineSQLite {
		return false, fmt.Errorf("sqlstore: the rows of every tenant are asked of a SQLite store, not %s", s.engine)
	}
	for _, kind := range kinds {
		d, ok := s.reg.lookup(kind)
		if !ok {
			return false, fmt.Errorf("%w: %s", store.ErrUnknownEntity, kind)
		}
		var present bool
		// #nosec G202 -- the table is a registered descriptor's
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+engineQualifiedTable(s.dia, d.Table)+")").Scan(&present); err != nil {
			return false, fmt.Errorf("sqlstore: read whether %s has rows: %w", kind, err)
		}
		if present {
			return true, nil
		}
	}
	return false, nil
}

var _ store.KindRowsProber = (*sqlStore)(nil)

// Leader returns this node's leadership elector. Never nil.
func (s *sqlStore) Leader() store.LeaderElector { return s.elector }

func (s *sqlStore) Close() error {
	// Never released: a closed store reads its file no more.
	s.holdIntegrityCheck()
	// Resign leadership first (idempotent: the composition root already does this for
	// a fast handoff at graceful shutdown). This also closes the elector's dedicated
	// lock pool — releasing the advisory lock so a standby takes over immediately.
	var resignErr error
	if s.elector != nil {
		resignCtx, cancelResign := context.WithTimeout(context.Background(), store.ResignOnCloseBound)
		err := s.elector.Resign(resignCtx)
		cancelResign()
		if err != nil {
			// Round-5 audit P1: a confirmed termination failure surfaced by
			// Resign must not die here — the operator closing the store is
			// exactly who needs to know the advisory lock may outlive the
			// process.
			resignErr = fmt.Errorf("sqlstore: close: %w", err)
		}
	}
	if s.adminDB != nil && s.adminDB != s.db {
		_ = s.adminDB.Close()
	}
	s.dispositionPoolMu.Lock()
	if s.dispositionPoolDB != nil {
		_ = s.dispositionPoolDB.Close()
		s.dispositionPoolDB = nil
	}
	s.dispositionPoolMu.Unlock()
	return errors.Join(resignErr, s.db.Close())
}

// View runs fn in one tenant-pinned, repeatable-read, read-only snapshot. A
// multi-row reconstruction must never combine rows from commits on opposite
// sides of the callback; PostgreSQL's default READ COMMITTED would otherwise
// assign a new snapshot to each statement. SQLite already provides a stable
// transaction snapshot under its default transaction (whose tenant-binding
// implementation writes the ordinary scope table under its single-writer
// transaction, so it must not be declared database-read-only). The transaction is always rolled back, so a
// View never persists; writes through the scope are also rejected early with
// ErrReadOnly.
func viewTxOptions(engine store.Engine) *sql.TxOptions {
	if engine != store.EnginePostgres {
		return nil
	}
	return &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
}

func (s *sqlStore) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return s.view(ctx, tenant, fn, true)
}

func (s *sqlStore) view(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error, bindSQLite bool) (err error) {
	// A statement of a view whose caller left can meet the transaction database/sql
	// already rolled back: see Mutate.
	defer func() { err = withEndedTxContext(ctx, err) }()
	defer func() { s.noteDamage(err) }()
	if tenant.IsZero() {
		return store.ErrNoTenant
	}
	defer s.enterCall()()
	// A read with a budget (store.WithReadBudget) waits for its connection under the
	// caller's context and is bounded from the moment it has it: a budget that ran out
	// ends the read with context.DeadlineExceeded, as a deadline on ctx would have.
	var tx *sql.Tx
	if budget, ok := store.ReadBudget(ctx); ok {
		conn, cerr := s.db.Conn(ctx)
		if cerr != nil {
			return viewBeginErr(ctx, cerr)
		}
		defer conn.Close() //nolint:errcheck // returns the connection to the pool
		budgeted, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		defer func() {
			if err != nil && budgeted.Err() != nil && ctx.Err() == nil {
				err = errors.Join(err, budgeted.Err())
			}
		}()
		tx, err = conn.BeginTx(budgeted, viewTxOptions(s.engine))
	} else {
		tx, err = s.db.BeginTx(ctx, viewTxOptions(s.engine))
	}
	if err != nil {
		return viewBeginErr(ctx, err)
	}
	defer tx.Rollback() //nolint:errcheck // View intentionally never commits
	// Offline SQLite reads use tenant predicates without writing the scope table.
	if bindSQLite || s.engine == store.EnginePostgres {
		if err := s.dia.BindTenant(ctx, tx, tenant); err != nil {
			return viewBeginErr(ctx, err)
		}
	}
	scope := &tenantScope{s: s, tx: tx, tenant: tenant, readOnly: true}
	err = fn(scope)
	scope.finish()
	if fault := scope.custodyFault(); fault != nil {
		return errors.Join(err, fault)
	}
	if scope.bindingPoison != nil {
		return errors.Join(err, scope.bindingPoison)
	}
	// A statement of the view that met a busy writer could not answer either.
	return wrapSQLiteBusyErr(err)
}

// Mutate runs fn in a tenant-pinned read-write transaction, committing on
// success and rolling back on any error. Every SQL error return — BeginTx,
// BindTenant, the callback's pass-through, Commit — goes through
// wrapUnavailableErr (round-3 item 2), and BeginTx and the directory bind
// go through wrapBeginErr, which adds the pool-reset shapes: a
// connection-level failure is wrapped in store.ErrStoreUnavailable
// (cause-preserving multi-%w), everything else passes through untouched.
// Wrapping only; the transactional shape is unchanged.
//
// The COMMIT itself goes through mutateCommitOutcomeErr, which adds
// store.ErrCommitOutcomeUnknown IN FRONT of that same chain when the outcome was
// never learned. It is additive: both of its arms still apply
// wrapUnavailableErr, so every errors.Is a caller already performs answers
// exactly as before (commitoutcome.go).
func (s *sqlStore) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) (err error) {
	// When ctx ends, database/sql rolls the transaction back in its own goroutine, and
	// a statement that checked ctx just before (a bind, the restore of the tenant
	// presentation, any of the callback's) answers sql.ErrTxDone, which names no
	// cancellation. Every error of the unit therefore carries ctx's error too when
	// that is what happened, so a boundary can tell a caller who left from a fault
	// (auth.CanceledByCaller). Nothing is skipped or discarded: the unit still fails
	// and rolls back, and an ErrTxDone under a live ctx stays a bare fault.
	defer func() { err = withEndedTxContext(ctx, err) }()
	defer func() { s.noteDamage(err) }()
	if tenant.IsZero() {
		return store.ErrNoTenant
	}
	// HA write-gate: a standby never writes. This is defense in depth behind
	// the /readyz load-balancer drain — an in-process background loop (the
	// checkpointer, a periodic sync) on a standby fails closed here rather than
	// forking the signed audit chain. Inert on a single-node store (the elector is
	// always active until Run arms it). AuthMutate routes through here too.
	if !s.elector.active() {
		return store.ErrNotLeader
	}
	// An attempt that finds the tenant's disposition lock held rolled back, committed nothing
	// and says in which mode it wants it (lockDisposition): the next one waits for it first.
	for held := dispositionNone; ; {
		want, err := s.mutateHolding(ctx, tenant, fn, held)
		if want == dispositionNone {
			return err
		}
		if want <= held {
			// Finding it held again is a fault, never a silent success with nothing committed.
			return wrapUnavailableErr(errDispositionRetryAgain)
		}
		held = want
	}
}

// mutateHolding runs one attempt of a Mutate holding tenant's disposition lock in mode. It
// waits for it in the tenant's line on this node, holding no connection, and on PostgreSQL then
// as the attempt's first statement, before any other lock: only another node can still hold
// it. Such waits hold a connection each, so they are bounded below the application pool
// (dispositionWaitSlot).
func (s *sqlStore) mutateHolding(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error, mode dispositionMode) (want dispositionMode, err error) {
	if mode == dispositionNone {
		return s.mutateOnce(ctx, tenant, fn, mode)
	}
	var queued func()
	if hook := store.DispositionWaitTestHook(); hook != nil {
		queued = func() { hook(tenant) }
	}
	release, err := s.enterDisposition(ctx, tenant, mode, queued)
	if err != nil {
		return dispositionNone, wrapUnavailableErr(err)
	}
	defer release()
	if s.dia.Name() == store.EnginePostgres {
		free, err := s.dispositionWaitSlot(ctx)
		if err != nil {
			return dispositionNone, wrapUnavailableErr(err)
		}
		defer free()
	}
	return s.mutateOnce(ctx, tenant, fn, mode)
}

func (s *sqlStore) mutateOnce(
	ctx context.Context,
	tenant model.TenantID,
	fn func(store.Scope) error,
	held dispositionMode,
) (want dispositionMode, err error) {
	var scope *tenantScope
	defer func() {
		if scope != nil && scope.dispositionRelease != nil {
			scope.dispositionRelease()
		}
	}()
	leave := s.enterCall()
	defer leave()
	tx, err := s.db.BeginTx(ctx, directoryWriterTxOptions(s.dia))
	if err != nil {
		return dispositionNone, wrapBeginErr(err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful commit
	if held != dispositionNone && s.dia.Name() == store.EnginePostgres {
		// The transaction is READ COMMITTED: what it reads after this sees every commit made
		// under the lock before.
		if _, err := tx.ExecContext(ctx, pgDispositionLock("pg_advisory_xact_lock", held), dispositionLockKey(tenant)); err != nil {
			return dispositionNone, wrapBeginErr(err)
		}
	}
	if held == dispositionNone && runsUnderDispositionBarrier(ctx, tenant) {
		held = dispositionAct // the barrier it runs under holds it
	}
	if err := bindDirectoryTenant(ctx, tx, s.dia, tenant); err != nil {
		return dispositionNone, wrapBeginErr(err)
	}
	lineage := newLineageWriteTracker(tx, s.dia, false)
	if err := lineage.start(ctx, tenant); err != nil {
		return dispositionNone, wrapUnavailableErr(err)
	}
	scope = &tenantScope{
		s:               s,
		tx:              tx,
		tenant:          tenant,
		lineageWriter:   lineage,
		dispositionHeld: held,
		dispositionTry:  true,
	}
	scope.directoryWriter = newDirectoryWriteTracker(tx, s.dia, tenant)
	callbackErr := fn(scope)
	scope.finish()
	if scope.dispositionWant != dispositionNone {
		// The deferred rollback gives the connection back before the wait, avoiding any
		// lock-order cycle with barriers.
		return scope.dispositionWant, nil
	}
	if held, ok := store.HeldDisposition(callbackErr); ok && held.Tenant == tenant && scope.dispositionFault == nil {
		scope.dispositionFault = callbackErr
	}
	if scope.dispositionFault != nil {
		if held, ok := store.HeldDisposition(scope.dispositionFault); ok {
			// Release the transaction (and SQLite's writer) before recording the
			// refusal. Its audit must survive rollback of the business changes.
			if rollbackErr := tx.Rollback(); rollbackErr != nil {
				return dispositionNone, rollbackErr
			}
			leave()
			if auditErr := s.auditDispositionRefusal(ctx, tenant, held); auditErr != nil {
				return dispositionNone, auditErr
			}
		}
		return dispositionNone, scope.dispositionFault
	}
	// The custodial poison is checked BEFORE the callback's own error is
	// returned, and before the two epilogues run. A callback that swallowed a
	// bind, touch, claim or settle failure and returned nil therefore cannot
	// commit, and the refusal names the custodial cause rather than the
	// epilogue that also refuses behind it.
	if fault := scope.custodyFault(); fault != nil {
		return dispositionNone, wrapUnavailableErr(errors.Join(callbackErr, fault))
	}
	if callbackErr != nil {
		return dispositionNone, wrapUnavailableErr(callbackErr)
	}
	if scope.bindingPoison != nil {
		return dispositionNone, wrapUnavailableErr(fmt.Errorf("tenant binding restoration failed: %w", scope.bindingPoison))
	}
	if scope.directoryWriter.poisoned != nil {
		return dispositionNone, wrapUnavailableErr(fmt.Errorf(
			"tenant transaction poisoned by discarded directory writer error: %w",
			scope.directoryWriter.poisoned,
		))
	}
	if poisoned := scope.loginCapabilityPoison(); poisoned != nil {
		return dispositionNone, wrapUnavailableErr(fmt.Errorf(
			"tenant transaction poisoned by discarded login capability error: %w",
			poisoned,
		))
	}
	if err := scope.finishEpilogue(ctx, epilogueDirectory, scope.directoryWriter.finish); err != nil {
		return dispositionNone, wrapUnavailableErr(err)
	}
	if err := scope.finishEpilogue(ctx, epilogueLineage, scope.lineageWriter.finish); err != nil {
		return dispositionNone, wrapUnavailableErr(err)
	}
	// P0 — the LAST point at which this unit's outcome is still knowable.
	//
	// A caller who has already gone away cannot be told anything, but that is not
	// the reason this check exists. The reason is that COMMIT is the one statement
	// whose failure does not say whether it failed, so the only cancellation that
	// can be reported as a definite rollback is one that lands BEFORE the bytes
	// are issued. Here nothing was sent and the deferred Rollback settles the
	// transaction, so the answer is known: not applied.
	//
	// It is a read, not a policy. No grace is taken, no context is detached and no
	// deadline is widened; database/sql would refuse at Commit's own pre-check
	// anyway, and the difference is that THAT refusal cannot be told apart from a
	// cancellation delivered while the reply was being read.
	if err := ctx.Err(); err != nil {
		return dispositionNone, wrapUnavailableErr(err)
	}
	if mutateBeforeCommitTestHook != nil {
		mutateBeforeCommitTestHook(tx)
	}
	err = mutateCommitOutcomeErr(withEndedTxContext(ctx, tx.Commit()))
	leave()
	if s.directoryChanged != nil {
		if changed := scope.directoryWriter.changed(); len(changed) > 0 {
			s.directoryChanged(changed)
		}
	}
	return dispositionNone, err
}

// Custody runs fn in a tenant-pinned read-write transaction that exposes ONLY the
// tenant's evidence ledger (store.CustodyScope). Transactionally it is Mutate —
// same tenant bind, same HA write-gate (a standby must never append a checkpoint),
// same commit/rollback and the same ErrStoreUnavailable wrapping. What differs is
// the type handed to fn, and that is the point: the narrowing is structural, not a
// rule a future caller has to remember.
func (s *sqlStore) Custody(ctx context.Context, tenant model.TenantID, fn func(store.CustodyScope) error) error {
	return s.Mutate(ctx, tenant, func(sc store.Scope) error {
		return fn(&custodyScope{sc: sc})
	})
}

// custodyScope narrows a tenant-pinned Scope to the evidence ledger. It holds the
// Scope rather than embedding it, so the other 30-odd repositories are not
// reachable through it even by type assertion back to store.Scope.
type custodyScope struct{ sc store.Scope }

func (c *custodyScope) Tenant() model.TenantID { return c.sc.Tenant() }

func (c *custodyScope) Org(ctx context.Context) (model.Org, error) { return c.sc.Org(ctx) }

func (c *custodyScope) Audit() store.AuditLog { return c.sc.Audit() }

// Export runs fn over the tenant's own exportable data. Transactionally it is
// Mutate — same tenant bind, same HA write-gate, same wrapping — because the
// suspension guard appends the export's audit event in this very transaction, so
// the record of the copy and the copy itself commit or roll back together.
func (s *sqlStore) Export(ctx context.Context, tenant model.TenantID, fn func(store.ExportScope) error) error {
	return s.Mutate(ctx, tenant, func(sc store.Scope) error {
		return fn(&exportScope{sc: sc})
	})
}

// exportScope narrows a tenant-pinned Scope to the portability surface. It holds
// the Scope rather than embedding it, so the rest of the product is not reachable
// through it even by asserting back to store.Scope.
type exportScope struct{ sc store.Scope }

func (e *exportScope) Tenant() model.TenantID { return e.sc.Tenant() }

func (e *exportScope) Org(ctx context.Context) (model.Org, error) { return e.sc.Org(ctx) }

func (e *exportScope) Audit() store.AuditLog { return e.sc.Audit() }

func (e *exportScope) Ext(kind model.Kind) (store.GenericRepo, error) { return e.sc.Ext(kind) }

// System runs fn in a privileged cross-tenant transaction. The tenant pin is
// cleared so the System path is the deliberate, audited exception to isolation.
func (s *sqlStore) System(ctx context.Context, fn func(store.SystemScope) error) (retErr error) {
	var refused *store.HeldError
	defer func() {
		if refused != nil {
			if auditErr := s.auditDispositionRefusal(ctx, refused.Tenant, refused); auditErr != nil {
				retErr = auditErr
			}
		}
	}()
	// A statement of a system transaction whose caller left can meet the transaction
	// database/sql already rolled back: see Mutate. Declared first, so it runs after the
	// rollback and the baseline restore below have joined their errors in.
	defer func() { retErr = withEndedTxContext(ctx, retErr) }()
	defer func() { s.noteDamage(retErr) }()
	defer s.enterCall()()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return viewBeginErr(ctx, err)
	}
	defer conn.Close() //nolint:errcheck // operation error is authoritative
	tx, err := conn.BeginTx(ctx, directoryWriterTxOptions(s.dia))
	if err != nil {
		return viewBeginErr(ctx, err)
	}
	needsRestore := false
	committed := false
	defer func() {
		if committed {
			return
		}
		rollbackErr := tx.Rollback()
		if errors.Is(rollbackErr, sql.ErrTxDone) {
			rollbackErr = nil
		}
		var restoreErr error
		if needsRestore {
			// SQLite's scope pin is durable across transactions. A tenant Mutate
			// may be the immediately preceding commit, so rollback alone can
			// restore a real-tenant pin. Publish SYSTEM after rolling the callback
			// transaction back while retaining the same pinned pool connection.
			restoreCtx, cancel := context.WithTimeout(
				context.WithoutCancel(ctx), systemRestoreTimeout,
			)
			restoreErr = restoreDirectorySystemBaseline(restoreCtx, conn, s.dia)
			cancel()
		}
		retErr = errors.Join(retErr, rollbackErr, restoreErr)
	}()
	// SQLite must reserve its sole writer before the baseline SELECT establishes
	// a WAL snapshot; otherwise a concurrent backfill commit makes the later
	// scope-pin DELETE an unretryable read-to-write upgrade (BUSY_SNAPSHOT).
	if err := reserveSQLiteDirectoryWriter(ctx, tx, s.dia); err != nil {
		return err
	}
	if err := verifyDirectoryWriterPresentationBaseline(ctx, tx, s.dia); err != nil {
		return err
	}
	canonicalSystemBaseline := false
	if s.dia.Name() == store.EngineSQLite {
		var rows, systemRows int
		// #nosec G202 -- closed scope-pin relation; SYSTEM is a bound value.
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*), COALESCE(SUM(CASE WHEN typeof(tenant_id) = 'text' AND tenant_id = ? THEN 1 ELSE 0 END), 0) FROM "+
				directoryWriterRelation(s.dia, dialect.ScopeTenantTable),
			model.SystemTenantID.String(),
		).Scan(&rows, &systemRows); err != nil {
			return fmt.Errorf("read original SQLite SYSTEM baseline: %w", err)
		}
		canonicalSystemBaseline = rows == 1 && systemRows == 1
	}
	needsRestore = true
	if err := clearDirectoryTenant(ctx, tx, s.dia); err != nil {
		return err
	}
	scope := &systemScope{s: s, tx: tx, lineageWriter: newLineageWriteTracker(tx, s.dia, true)}
	callbackErr := fn(scope)
	refused, _ = store.HeldDisposition(scope.poisoned)
	if callbackErr != nil {
		return callbackErr
	}
	if scope.poisoned != nil {
		return fmt.Errorf("system transaction poisoned by discarded lifecycle error: %w",
			scope.poisoned)
	}
	if canonicalSystemBaseline && !scope.lineageWriter.started {
		// Only presentation changed. Rollback restores the exact original SYSTEM
		// singleton without committing bookkeeping; every mutator enrolls first.
		rollbackErr := tx.Rollback()
		cancelErr := ctx.Err()
		if cancelErr != nil && errors.Is(rollbackErr, sql.ErrTxDone) {
			// database/sql may have already rolled back the canceled transaction.
			rollbackErr = nil
		}
		if rollbackErr == nil {
			needsRestore = false
		}
		return errors.Join(cancelErr, rollbackErr)
	}
	// System callbacks may bind any number of real tenants. The transaction
	// envelope, not each operation, owns the final restoration: persist the
	// reserved SYSTEM pin and clear the generation presentation before commit.
	// A callback error rolls the transaction back to the same pre-call baseline.
	if err := restoreSystemDirectoryBaseline(ctx, tx, s.dia); err != nil {
		return err
	}
	if err := scope.lineageWriter.finish(ctx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

func (s *sqlStore) auditDispositionRefusal(ctx context.Context, tenant model.TenantID, held *store.HeldError) error {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var event model.AuditEvent
	err := s.Custody(auditCtx, tenant, func(sc store.CustodyScope) error {
		var err error
		event, err = sc.Audit().Append(auditCtx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: "disposition.refused",
			TargetKind: held.Kind, TargetID: held.Target,
		})
		return err
	})
	return store.RequireAuditReceipt(event, err)
}
