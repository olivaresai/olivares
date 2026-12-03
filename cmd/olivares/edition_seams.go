// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr/opgate"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Edition seams for the session cockpit (V269 / docs/contracts/COCKPIT-07-edition-cut.md §4).
//
// This file carries NO build tag on purpose: it holds the TYPES and the runner the
// three build variants share, so only the overlay's tagged files declare the
// constructors its edition ports point at (edition_ports.go). A type declared inside a
// tagged file would have to be written three times and could drift three ways.

// editionAuxServer is one AUXILIARY network listener an edition serves alongside the
// HTTP and gRPC servers.
//
// ⛔ WHY IT IS A LISTENER OF ITS OWN AND NOT A SERVICE ON THE SHARED gRPC SERVER, which
// is the cheaper-looking option: the cockpit's agent link is mTLS with the cockpit's OWN
// CA and a SAN→node verifier at accept time. The shared server's TLS policy belongs to
// the OPERATOR and has two settings, both unusable here — without a client CA the peer
// presents no certificate at all, and with one EVERY peer must present one, so a REST
// client would need a certificate for the cockpit's sake. Registering the agent service
// there would make "authenticated with mTLS" depend on somebody else's flag.
//
// The lifecycle IS shared: Serve runs until the serve context is done or it fails, and
// Shutdown is called on the same path as the HTTP server's.
type editionAuxServer interface {
	// Name identifies the listener in logs. It is not a route or an address.
	Name() string
	// Serve blocks until ctx is done or the listener fails.
	Serve(ctx context.Context) error
	// Shutdown drains it. It must be safe to call after a failed Serve.
	Shutdown(ctx context.Context) error
}

// serveEditionAuxServers starts each auxiliary listener on its own goroutine and reports
// a failure on errCh, exactly as serveHTTP does for the HTTP listeners.
//
// A build with no auxiliary listener passes an empty slice and this is a no-op — the
// same shape as an absent rootCommands port. In phase 0 that is EVERY build,
// including `addon_ids`: the agent listener is phase 1A work. The seam lands first so
// the wiring, the twins and the shutdown path are already in their final shape when the
// engine arrives.
func serveEditionAuxServers(ctx context.Context, servers []editionAuxServer, log *slog.Logger, errCh chan<- error) {
	for _, srv := range servers {
		if srv == nil {
			continue
		}
		s := srv
		log.Info("edition auxiliary listener starting", "name", s.Name())
		go func() {
			if err := s.Serve(ctx); err != nil && ctx.Err() == nil {
				// ctx.Err() != nil means we are shutting down, and a listener closing
				// then is the expected end of Serve, not a fault to report.
				errCh <- err
			}
		}()
	}
}

// editionAuxShutdownBound bounds the drain of the edition's auxiliary listeners at stop (serve
// passes it to shutdownEditionAuxServers). It is part of serve's stop, which a container
// runtime's or systemd's stop grace must hold (compose_stop_grace_test.go).
const editionAuxShutdownBound = 5 * time.Second

// editionResignBound bounds the leadership resignation closeEditionResources makes before it
// releases the edition's resources; part of the same stop.
const editionResignBound = 5 * time.Second

// shutdownEditionAuxServers drains every auxiliary listener. Errors are logged and not
// returned: shutdown runs after the process has already decided to stop, and a listener
// that will not drain must not mask the exit reason the caller is carrying.
func shutdownEditionAuxServers(ctx context.Context, servers []editionAuxServer, log *slog.Logger) {
	for _, srv := range servers {
		if srv == nil {
			continue
		}
		if err := srv.Shutdown(ctx); err != nil {
			log.Error("edition auxiliary listener did not drain cleanly", "name", srv.Name(), "err", err)
		}
	}
}

// ⛔ THIS BLOCK LIVES HERE AND NOT IN `wire_noenterprise.go`, AND THE DIFFERENCE IS THAT IT COMPILES. I
// wrote it there and that file carries `//go:build !enterprise`: the type that BOTH editions
// need was invisible to the one that actually consumes it, and the assembly failed with
// `undefined: EditionConfig` in the overlay's twin. This file carries no tag —it is where the seams
// live— and it is the only place from which a seam can be the same for both.
// EditionConfig is what the composition root hands the edition seams. It exists because a seam
// that needs the deployment's configuration cannot invent it.
//
// ⛔ AND IT EXISTS BECAUSE OF A MEASURED ABSENCE, not for symmetry: the cockpit's private store has a
// migration runner, two pinned migrations and 33 tables, and NOBODY opens it — `Migrate` has a single
// occurrence in the commercial tree, its own definition. The cause was not carelessness: **no
// `edition*` seam received configuration**, so the overlay could not know where the
// data directory lives, and a customer who installs is left without a database.
//
// ⛔ AND THE OVERLAY CANNOT RE-DERIVE IT, which is the comfortable way out and is a defect. The directory
// comes from `--data-dir` with its chain of defaults (`$OLIVARES_DATA_DIR`, an existing `./olivares-data`,
// `$XDG_DATA_HOME/olivares`, `~/.local/share/olivares`) and the BASE resolves it. A
// second producer of that decision would put the cockpit's database **somewhere other than the engine's data**
// as soon as the operator passed the flag — green on its own SELECT and in the wrong
// directory. It is passed, not recomputed.
//
// It is a struct and not a `string` so that the next field does not move this signature again in
// two trees at once.
type EditionConfig struct {
	// DataDir is the resolved data directory: the value the flag chain produced, never a
	// re-derivation of it.
	DataDir string
	// NoIngest keeps offline recovery from activating directory lifecycle.
	NoIngest bool
	// CoreDSN is the DSN the SQLite core store was opened with: the resolved --dsn, or the
	// default file in DataDir when none was given. Empty on PostgreSQL, whose URL carries
	// credentials and names no file a private store could sit beside.
	CoreDSN string
	// PostgresDSN and PostgresOwnerDSN are the resolved URLs the PostgreSQL core store was
	// opened with: the application role, and the owner role that runs DDL (the application
	// role when no --owner-dsn was given). PostgresAdminDSN is --admin-dsn, the cross-tenant
	// read role backups run as, or empty. An edition keeps its private tables in that same
	// database, under the same roles and row-level security, so every engine node sharing the
	// database shares them too. Empty on SQLite. They carry the database passwords: never log,
	// persist or print them.
	PostgresDSN, PostgresOwnerDSN, PostgresAdminDSN string
	// Scope is the engine's own hold on its license (editionScope): what the edition builds
	// for this engine decides from it, never from another engine's. It is filled before any
	// phase decides from the license; nil, for a composition that boots no engine, reads as
	// no license.
	Scope *editionScope
}

// coreStoreFile is the SQLite core file the data directory holds when --dsn names none.
const coreStoreFile = "olivares.db"

// CoreStoreInDataDir reports whether the core SQLite file physically is the data directory's own
// (DataDir/olivares.db), the pairing an edition's private store relies on when it proves a
// subject absent. A core file named elsewhere by --dsn may be shared with another data directory,
// a data-directory olivares.db that is a symlink to such a file is no different, an in-memory core
// has no file, and a DSN the resolver refuses names no provable one: all false.
func (c EditionConfig) CoreStoreInDataDir() bool {
	if c.DataDir == "" || c.CoreDSN == "" {
		return false
	}
	core, err := opgate.ResolveSQLiteTarget(c.CoreDSN)
	if err != nil || core.Memory() {
		return false
	}
	dir, err := filepath.Abs(c.DataDir)
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	return err == nil && core.CanonicalPath() == filepath.Join(dir, coreStoreFile)
}

// editionConfigFrom is the mapping the composition root applies, split out so it can be tested.
//
// ⛔ IT IS THE ONLY THING IN THIS CHAIN THAT CAN BE WRONG SILENTLY. That the seam receives an
// `EditionConfig` is guaranteed by the compiler; that it receives THE RIGHT FIELD is guaranteed by nobody —
// passing another directory here would compile the same and put the cockpit's database where it does not belong. That is why
// the test's witness is about this function and not about the signature.
func editionConfigFrom(cfg bootConfig, eng store.Engine, coreDSN string) EditionConfig {
	out := EditionConfig{DataDir: cfg.DataDir, NoIngest: cfg.NoIngest}
	switch eng {
	case store.EngineSQLite:
		out.CoreDSN = coreDSN
	case store.EnginePostgres:
		out.PostgresDSN, out.PostgresOwnerDSN, out.PostgresAdminDSN = coreDSN, cfg.OwnerDSN, cfg.AdminDSN
		if out.PostgresOwnerDSN == "" {
			out.PostgresOwnerDSN = coreDSN
		}
	}
	return out
}

// EditionMutationAuthorizer exposes the existing request authorizer's mutation
// evidence producer. Callers need a live deadline, an authenticated principal and
// the exact request; the returned evidence still requires AuthorityFor and the
// complete authority bundle barrier on the mutation's own transaction.
type EditionMutationAuthorizer interface {
	AuthorizeRouteMutation(context.Context, auth.Request) (auth.RouteMutationAuthorization, error)
}

// EditionPrincipalResolver reconstructs current authority for the exact credential
// and tenant through the engine authenticator. Consumers need a finite deadline;
// a missing resolver or a failed reconstruction is unavailable evidence.
type EditionPrincipalResolver interface {
	ResolvePrincipalScope(context.Context, auth.PrincipalRef, model.TenantID) (auth.Principal, error)
}

// EditionGovernancePosture supplies live observations and an in-scope stop fence. Consumers
// must refuse on an absent port or read error; neither means the estate is clear.
type EditionGovernancePosture interface {
	KillSwitchState(context.Context, model.TenantID) (governance.StopState, error)
	LockKillSwitchState(context.Context, store.Scope) (governance.KillSwitchSnapshot, error)
}

// EditionRuntimeLaunchObserverRegistration exposes optional custody of original
// native launch completions. Registration supplies no runtime authority.
type EditionRuntimeLaunchObserverRegistration interface {
	UseRuntimeLaunchObserver(sessions.RuntimeLaunchObserver) (func(), error)
}

// EditionAgentDeps is what serve hands the agentServers port: what only serve holds, so an
// edition cannot derive it. Certificate is the one the HTTPS listener serves and reloads, nil
// on an --insecure serve; an edition then serves no agent listener, it does not make up one.
// Config, Modules and Store are the boot's own (the elector is Store.Leader()). Getenv reads
// the deployment's listen addresses, OLIVARES_SESSIONS_AGENT_LINK_LISTEN and
// OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN, which Community refuses by name.
type EditionAgentDeps struct {
	Config      EditionConfig
	Modules     []api.Module
	Store       store.Store
	Certificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	Getenv      func(string) string
	Log         *slog.Logger
}

// EditionPromotionRecovery owns one boot's edition recovery state. Recover runs
// inside the elector's bootstrap on every acquisition, before the incoming
// fencing epoch exists. It must be idempotent and return failures to the elector;
// it must not register another OnPromote callback. Close releases its resources.
type EditionPromotionRecovery interface {
	Recover(context.Context) error
	io.Closer
}

// ownedEditionRecovery joins recovery and resource release even if the elector's
// bounded resignation finishes before a canceled callback has unwound.
type ownedEditionRecovery struct {
	recovery EditionPromotionRecovery
	mu       sync.Mutex
	stopped  bool
	closed   bool
}

func (r *ownedEditionRecovery) state() EditionPromotionRecovery {
	if r == nil {
		return nil
	}
	return r.recovery
}

func (r *ownedEditionRecovery) Recover(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.closed {
		return fmt.Errorf("edition promotion recovery is closed")
	}
	return r.recovery.Recover(ctx)
}

func (r *ownedEditionRecovery) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
}

func (r *ownedEditionRecovery) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	return r.recovery.Close()
}

// EditionDependencies contains existing engine capabilities, never a private engine
// or a second configuration source. Boot binds these after store/auth composition.
type EditionDependencies struct {
	// The existing shared producers used by private module wiring.
	modules *moduleSet
	// PromotionRecovery is the same instance built before the first election.
	// Nil means this edition supplied no recovery state. The later binder borrows
	// it; boot owns its Close, including on a failed construction or binding.
	PromotionRecovery EditionPromotionRecovery

	// RegisterJobNotRunning registers a job's bounded in-memory status reader
	// with server-info. Empty reason means running; values follow the public API.
	// Nil means the status collector is unavailable, not scheduling authority.
	RegisterJobNotRunning func(job string, reason func() string) error
	Store                 store.Store
	Sessions              sessions.SessionIdentityReader
	// RuntimeLaunches registers bounded in-memory completion custody. Absence
	// means the edition cannot retain new launches through this optional seam.
	RuntimeLaunches EditionRuntimeLaunchObserverRegistration
	Rows            api.RowAuthorizationPort
	// Mutations is required by mutation consumers; absence must refuse, never use Rows.
	Mutations EditionMutationAuthorizer
	// These are the live engine producers; nil does not supply a fallback.
	Principals EditionPrincipalResolver
	Governance EditionGovernancePosture
	// Optional identity composition uses these same boot producers. Nil never
	// authorizes constructing a second authenticator or a permissive provider.
	Authenticator     *auth.Authenticator
	FederationService *auth.FederationService
	SecretStore       *auth.SecretStore
	// Secrets is the same configured resolver boot gives to its other consumers.
	// Absence is unavailable; callers must not construct a permissive replacement.
	Secrets *secret.Resolver
	// RequestRestart asks the serving engine to drain and start again with the
	// same binary and arguments (selfrestart.go); it returns at once. Nil when the
	// engine is not serving (a CLI command).
	RequestRestart func(reason string) error
	// ProductSettings is the deployment settings record (productsettings.go). An
	// activation saved here applies to every node at its next start.
	ProductSettings EditionProductSettings
}

// EditionProductSettings is the activation half of the deployment settings.
type EditionProductSettings interface {
	// Activation is the deployment's activation (the record, or this node's file
	// before the first record exists).
	Activation(ctx context.Context) (*ActivationManifest, error)
	// SaveActivation records it for the whole deployment, audited as actor, and
	// writes this node's copy; owned (when non-nil) must cover every requested
	// module. Call RequestRestart afterwards to build the modules from it.
	SaveActivation(ctx context.Context, actor auth.Principal, m *ActivationManifest, owned []string) error
	// EditionSettings, SaveEditionSetting and DeleteEditionSetting keep the edition's own
	// add-on settings, one JSON document per add-on key, in the same record (edition_settings.go).
	EditionSettings(ctx context.Context) (map[string]json.RawMessage, error)
	SaveEditionSetting(ctx context.Context, actor auth.Principal, key string, value json.RawMessage, meta map[string]any) error
	DeleteEditionSetting(ctx context.Context, actor auth.Principal, key string, meta map[string]any) error
	CompareAndSwapEditionSetting(ctx context.Context, actor auth.Principal, key string, expected, value json.RawMessage, meta map[string]any) error
}

func closeEditionResources(resources []io.Closer, leader store.LeaderElector, log *slog.Logger) error {
	var resignErr error
	// Promotion recovery can run on the elector's maintenance goroutine. Drain
	// that producer before releasing state borrowed by recovery or module wiring.
	if len(resources) != 0 && leader != nil {
		ctx, cancel := context.WithTimeout(context.Background(), editionResignBound)
		resignErr = leader.Resign(ctx)
		if resignErr != nil {
			log.Error("edition resource shutdown: leader resignation failed", "err", resignErr)
		}
		cancel()
	}
	// Later bindings may lend additional state to recovery. Join it before
	// closing any resource, including those constructed after the recovery owner.
	for _, resource := range resources {
		if recovery, ok := resource.(*ownedEditionRecovery); ok {
			recovery.stop()
		}
	}
	for i := len(resources) - 1; i >= 0; i-- {
		if err := resources[i].Close(); err != nil {
			log.Error("edition resource close failed", "err", err)
		}
	}
	return resignErr
}
