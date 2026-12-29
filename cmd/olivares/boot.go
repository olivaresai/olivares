// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/agenttoolsapi"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/cmd/olivares/internal/githostdiff"
	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/ratelimit"
	"github.com/olivaresai/olivares/core/api/ratelimit/pgstore"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/driverfacts"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/metrics"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/modulespec"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
	"github.com/olivaresai/olivares/core/release"
	"github.com/olivaresai/olivares/core/residency"
	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/runtime/hostmetrics"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/sensitivity"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/suspension"
	"github.com/olivaresai/olivares/core/updatecheck"
	"github.com/olivaresai/olivares/core/webaddr"
	"github.com/olivaresai/olivares/modules/consoleviews"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/governance"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	sessionegress "github.com/olivaresai/olivares/modules/sessions/egress"
	"github.com/olivaresai/olivares/sdk"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// bindSessionNames gives the modules that show sessions what the sessions plane knows of
// them: how a session is told to a person (its title, folder and who started it), under its
// owner rule, and where what an earlier release stored under a session's other id belongs.
// Bound here so that no module imports another; with no sessions plane a session is its
// reference alone. Before the modules start: they adopt stored rows as they start.
func (set moduleSet) bindSessionNames() {
	if set.sessions == nil {
		return
	}
	for _, m := range set.all {
		if consumer, ok := m.(interface {
			UseSessionLabels(func(context.Context, api.ModuleContext, []model.ID) (map[model.ID]api.SessionLabel, error))
		}); ok {
			consumer.UseSessionLabels(set.sessions.SessionLabels)
		}
		if consumer, ok := m.(interface {
			UseStoredSessionEdges(func(context.Context, model.TenantID, sdkmodel.EdgeObservation) (sdkmodel.EdgeObservation, bool, error))
		}); ok {
			consumer.UseStoredSessionEdges(set.sessions.AttributeStoredSessionEdge)
		}
		if consumer, ok := m.(interface {
			UseCoreSessionOfSID(func(context.Context, model.TenantID, string) (model.ID, bool, error))
		}); ok {
			consumer.UseCoreSessionOfSID(set.sessions.CoreSessionOfSID)
		}
	}
}

// wireArtifactSightings hands the skills scan to the agent artifacts list (where a registered
// skill is seen). Agent artifacts are Engineer: a build
// that holds agentartifactsightings.go sets it; this one leaves it nil.
var wireArtifactSightings func(*sessions.Module) //nolint:unused // used by cmd/olivares/skills_wire_enterprise.go (//go:build enterprise)

// newGuardianPump builds the guardian sweep pump: the R27 add-on (AI Runtime Security) sets
// it in the licensed build that carries it; it is nil in every other build.
var newGuardianPump func(func(string) string, store.Store, *governance.Module, *slog.Logger) scheduledPump

const (
	// logBrokerRingSize bounds the in-memory engine-log history exposed to the console.
	logBrokerRingSize                  = 2000
	envLogLevel                        = "OLIVARES_LOG_LEVEL"
	envCommunicationContentKeyringFile = "OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE"
)

type sessionRuntimeCredentialRecoverer interface {
	CommunicationSessionCredentialsEnabled() bool
	RecoverRuntimeCredentials(context.Context, model.TenantID) error
}

type sessionOrgLister func(context.Context) ([]model.Org, error)

// pdpTenantLister is deliberately narrow so boot can prove its all-estate Cedar
// reload inventory before it starts serving. A failed authoritative enumeration is
// different from a per-tenant reload failure: in the former case there is no way to
// install an unavailable sentinel for every unknown tenant, so boot must stop.
type pdpTenantLister func(context.Context) ([]model.Org, error)

// preparePDPReloadTenants turns the authoritative org inventory into reload work.
// It is deliberately pure: Leader.Run owns closing the store when initial boot fails,
// while an OnPromote failure merely rejects one acquisition and must leave the follower
// alive for the elector to retry.
// orgVisibilityLister is the one method pdpVisibleTenantInventory needs, named
// separately so the tolerance below can be tested without standing up a store.
type orgVisibilityLister interface {
	ListOrgsVisible(ctx context.Context) ([]model.Org, bool, error)
}

// pdpVisibleTenantInventory reads the tenant inventory for the promotion's Cedar
// reactivation, TOLERATING an RLS-limited one and saying so out loud.
//
// ⛔ AND IT IS `ListOrgsVisible`, NOT `ListOrgs`, BY A WRITTEN DECISION: it is the only
// way store.go:328-338 allows a partial inventory to be tolerated.
//
// With `ListOrgs`, a Postgres deployment WITHOUT `--admin-dsn` never got to promote:
// the read returns ErrEnumerationNotAuthoritative and the error rose until it aborted
// the leader election. Measured on 2026-08-24 on a kind cluster with the operator
// (8 of 8 runs red):
//
//	Error: leader election / provision system tenant: leader-election: promotion
//	bootstrap failed (staying follower): pdp: cannot establish a complete tenant
//	inventory for authored Cedar reactivation: ... engine "postgres" holds no
//	BYPASSRLS admin pool ...
//
// And that CONTRADICTS what the deployment promises: `deploy/postgres/01-app-role.sql:69-72`
// says the role can be left out of a single-tenant deployment and that «the engine
// then LOGS that cross-tenant reads are RLS-limited». It logs; it does not refuse to start.
//
// Tolerating it is right here and is not a relaxation, for three reasons that were
// already in the tree:
//
//  1. The work is PER TENANT and best-effort: reloadPDPForPromotion already handles the
//     failure of ONE tenant with a Warn, not an abort (boot.go:113-120). A tenant this pool
//     does not see has exactly the same consequence as one whose reload failed.
//  2. A partial inventory opens NOTHING. The tenant that is not reactivated keeps its
//     policy seams CLOSED (that function's own Warn says so), so tolerating the inventory
//     fails closed, not open.
//  3. store.go:329-337 describes this case in these words: callers «legitimately
//     per-tenant and best-effort … where refusing to boot over it would be the worse
//     failure». This is that case.
//
// What is not tolerated still is not: a real read error rises, and a malformed business
// row still aborts in preparePDPReloadTenants.
func pdpVisibleTenantInventory(ctx context.Context, sys orgVisibilityLister, log *slog.Logger) ([]model.Org, error) {
	orgs, authoritative, err := sys.ListOrgsVisible(ctx)
	if err != nil {
		return nil, err
	}
	if !authoritative && log != nil {
		log.Warn("pdp: the tenant inventory for authored Cedar reactivation is RLS-limited, so this promotion reactivates only the tenants this pool can see; any tenant outside it keeps its policy seams CLOSED until a boot that can enumerate it",
			"tenants_visible", len(orgs),
			"remedy", "provision a NOSUPERUSER BYPASSRLS role (deploy/postgres/01-app-role.sql) and pass --admin-dsn")
	}
	return orgs, nil
}

func preparePDPReloadTenants(ctx context.Context, listOrgs pdpTenantLister) ([]model.TenantID, error) {
	orgs, err := listOrgs(ctx)
	if err != nil {
		return nil, fmt.Errorf("enumerate tenants for authored Cedar reactivation: %w", err)
	}
	tenants := make([]model.TenantID, 0, len(orgs))
	for _, org := range orgs {
		tenant, parseErr := model.ParseTenantID(org.ID.String())
		// A malformed business row makes this inventory incomplete. Skipping it
		// would leave that unknown tenant with no unavailable sentinel.
		if parseErr != nil || tenant.IsZero() {
			return nil, fmt.Errorf("authored Cedar reactivation inventory contains invalid tenant id %q", org.ID)
		}
		if org.TenantID != tenant {
			return nil, fmt.Errorf("authored Cedar reactivation inventory has org id %q with mismatched tenant id %q", org.ID, org.TenantID)
		}
		// The system tenant deliberately has no tenant-scoped Cedar runtime.
		if tenant.IsSystem() {
			continue
		}
		tenants = append(tenants, tenant)
	}
	return tenants, nil
}

// reloadPDPForPromotion establishes each known tenant's Cedar runtime before the
// elector makes this process visible as leader. Inventory is all-or-nothing: without a
// complete list, unknown tenants could retain an old or absent runtime, so the promotion
// must fail. A *known* tenant's ReloadActivePDP failure is different: C3 installs its
// unavailable sentinel, so we log and continue the promotion while that tenant's policy
// seams remain fail-closed. This helper never closes the store; callers use its error to
// distinguish an initial boot (which closes) from a retryable promotion failure.
func reloadPDPForPromotion(
	ctx context.Context,
	listOrgs pdpTenantLister,
	reload func(context.Context, model.TenantID) error,
	log *slog.Logger,
) error {
	tenants, err := preparePDPReloadTenants(ctx, listOrgs)
	if err != nil {
		return err
	}
	for _, tenant := range tenants {
		if err := reload(ctx, tenant); err != nil {
			if log != nil {
				log.Warn("pdp: could not re-activate stored Cedar policy during promotion; tenant runtime is unavailable and policy seams fail closed until a coherent reload",
					"tenant", tenant.String(), "error", err)
			}
		}
	}
	return nil
}

// recoverSessionRuntimeCredentialsForPromotion is the fail-closed promotion
// barrier shared by initial acquisition and every HA failover. K3 OFF returns
// before the authoritative cross-tenant ceremony, which keeps staged rollouts
// boot-compatible. Once enabled, enumeration and every local-tenant recovery
// must complete before the elector may publish leadership.
func recoverSessionRuntimeCredentialsForPromotion(
	ctx context.Context,
	listOrgs sessionOrgLister,
	residencyReg *residency.Registry,
	recoverer sessionRuntimeCredentialRecoverer,
) error {
	if recoverer == nil || !recoverer.CommunicationSessionCredentialsEnabled() {
		return nil
	}
	orgs, err := listOrgs(ctx)
	if err != nil {
		return fmt.Errorf("enumerate tenants for session runtime credential recovery: %w", err)
	}
	type tenantOrg struct {
		tenant model.TenantID
		org    model.Org
	}
	validated := make([]tenantOrg, 0, len(orgs))
	// Validate the complete authoritative inventory before the first recovery
	// side effect. Skipping a malformed business org would publish leadership
	// after only a partial ceremony; recovering earlier rows before discovering
	// it would make even the failed attempt externally partial.
	for _, org := range orgs {
		tenant, parseErr := model.ParseTenantID(org.ID.String())
		if parseErr != nil || tenant.IsZero() {
			return fmt.Errorf(
				"session runtime credential recovery inventory contains an invalid tenant id %q: %w",
				org.ID, errors.Join(parseErr, store.ErrEnumerationNotAuthoritative),
			)
		}
		if tenant.IsSystem() {
			continue
		}
		validated = append(validated, tenantOrg{tenant: tenant, org: org})
	}
	var recoveryErrs []error
	for _, item := range validated {
		if residencyReg != nil && !residencyReg.Serves(item.org.DataRegion) {
			continue
		}
		if err := recoverer.RecoverRuntimeCredentials(ctx, item.tenant); err != nil {
			recoveryErrs = append(recoveryErrs, fmt.Errorf(
				"tenant %s session runtime credential recovery: %w", item.tenant, err,
			))
		}
	}
	return errors.Join(recoveryErrs...)
}

func loadLogCaptureLevel(getenv func(string) string, log *slog.Logger) *slog.LevelVar {
	level := &slog.LevelVar{} // zero value is INFO, the documented default.
	raw := strings.TrimSpace(getenv(envLogLevel))
	switch strings.ToLower(raw) {
	case "", "info":
		level.Set(slog.LevelInfo)
	case "debug":
		level.Set(slog.LevelDebug)
	case "warn":
		level.Set(slog.LevelWarn)
	case "error":
		level.Set(slog.LevelError)
	default:
		if log != nil {
			log.Warn("invalid OLIVARES_LOG_LEVEL; using info", "value", raw)
		}
		level.Set(slog.LevelInfo)
	}
	return level
}

// bootConfig holds the engine boot parameters from flags/env.
type bootConfig struct {
	// Only the installed package serve path supplies this root-owned request file.
	upgradeSnapshotRequest string
	// LoginTrustedProxies is already resolved by the serve family. A nil value
	// resolves the environment for direct boot callers; a zero set trusts none.
	LoginTrustedProxies *auth.TrustedLoginProxies
	DataDir             string
	// dataDirReady attaches quickstart's log after validation and directory setup,
	// before store initialization can fail. Other boot callers leave it nil.
	dataDirReady func(string) error
	// Non-nil only for quickstart: provision PostgreSQL or reuse its saved DSNs.
	quickstartPostgres  *string
	storeEngineExplicit bool
	Engine              string
	DSN                 string
	// AdminDSN (Postgres only) is the dedicated BYPASSRLS role used for
	// cross-tenant System reads; empty means those reads are RLS-limited.
	AdminDSN string
	// OwnerDSN (Postgres only) is the owner-role URL used for DDL/migrations. Empty
	// falls back to DSN (single-role setup). When set to a SEPARATE role, that role
	// owns the schema and runs every migration, so the app role (DSN) can be a
	// non-owner holding only DML grants — the least-privilege split deploy/postgres/
	// 01-app-role.sql documents and `olivares db init` provisions.
	OwnerDSN string
	// DirectDSN (Postgres only) is the direct primary URL bypassing transaction
	// poolers (such as PgBouncer) for session-locked leader election, migrations
	// (when OwnerDSN is unset), DR coordination, and disposition barriers.
	// Required when PGPoolMode is "transaction"; empty falls back to DSN in the
	// default "session" mode.
	DirectDSN string
	// PGPoolMode (Postgres only) selects PostgreSQL pooling semantics: "session"
	// (default) or "transaction" (PgBouncer transaction pooling).
	PGPoolMode  string
	LicenseFile string
	TLSKey      string // the TLS private key serve reads (--tls-key); "" is <data>/tls.key (serverSecretFiles)
	Version     string
	Logger      *slog.Logger
	// DemoSeed loads a synthetic sample estate through the real bus (a demo source
	// registered before Start). Off by default; see demo.go.
	DemoSeed bool
	// AllowPrivilegedDBRole opts out of the Postgres RLS-bypass boot guard
	// (docs/SECURITY-HARDENING.md). Off by default: the store refuses to open against a
	// superuser/BYPASSRLS role. Only set on a single-tenant/throwaway deployment.
	AllowPrivilegedDBRole bool
	// Region is this instance's data-residency HOME region. When set, the
	// instance is region-scoped: it serves only tenants pinned to this region and
	// denies cross-region access fail-closed. Empty = single-region (no enforcement).
	Region string
	// KnownRegions is the set of region codes valid across the whole deployment
	// (the home region is added implicitly). A tenant pin must be one of these.
	KnownRegions []string
	// ServeMode is true only for the long-lived `serve`/`quickstart` path. Other
	// commands that reach boot() (audit, dr) get a short-lived engine and must NOT
	// start the background update-check goroutine (no surprise outbound calls, no
	// goroutine that outlives the command).. Nor may they run the
	// serve-owned work: Cedar reactivation, session runtime recovery and the
	// recovery of launches waiting for an approval.
	ServeMode bool
	// Command is the command line a refusal to write the data directory names, such
	// as "olivares audit checkpoint …" (dataowner.Begin); empty is "olivares …".
	Command string
	// pdpListOrgs is a test-only seam for the serve-time Cedar reactivation
	// inventory. Production leaves it nil and uses the authoritative System scope.
	pdpListOrgs func(context.Context, store.Store) ([]model.Org, error)
	// pdpPromotionRegistered observes the exact callback registered with the
	// leader elector. It is test-only: the boot focal invokes that callback again
	// to prove later promotions rerun Cedar reactivation and that an inventory
	// failure remains retryable without closing the follower store.
	pdpPromotionRegistered func(func(context.Context) error)
	// pdpReload is a test-only replacement for ReloadActivePDP. It lets the boot
	// focal prove the exact OnPromote callback reaches a G→G+1 reload before
	// visibility, without widening governance's production API.
	pdpReload func(context.Context, model.TenantID) error
	// workOutboxPumpPrepared is a test-only seam to wrap the nudge drain before
	// registration starts its goroutine. Production leaves it nil.
	workOutboxPumpPrepared func(*workOutboxPump)
	// ReadOnly marks a boot that must not MANUFACTURE the installation it was
	// asked to read. A read-only boot creates no data directory, mints no
	// signing or sealer key and creates no store file: if there is nothing at the
	// resolved data dir, it says so (NotFound) instead of building one.
	//
	// Before this, `olivares sources ls` — a listing whose entire output is "no
	// sources in the roster" — left three private keys and a 6 MB SQLite file in
	// ./olivares-data, in whatever directory it was run from, because the default
	// data dir is RELATIVE (defaultDataDir) and boot() creates what it does not
	// find. That is a listing command silently installing a product.
	ReadOnly bool
	// NoImplicitInstall refuses to CREATE an installation at a data-dir path
	// nobody named. It is set by the mutating CLI verbs, and never by
	// `serve`/`quickstart`/`setup`, whose whole job is to initialize one.
	NoImplicitInstall bool
	// NoIngest boots WITHOUT starting the runtime and WITHOUT the initial source
	// reconcile, for a command that only needs to read the roster.
	//
	// ReadOnly does not cover this and never claimed to: it stops the boot
	// MANUFACTURING an installation, and everything after that runs as usual —
	// including rt.Start and the reconcile, which PREPARE, OPEN and WIRE every
	// enabled connector in the roster. So `olivares sources ls` against a
	// twelve-source deployment dialed all twelve to print a table, and the
	// preview verbs, whose entire promise is "this changes nothing", inherited that.
	// Measured by the sol-max contrast: a `sources plan` run logged `rejected=1`
	// from a real apply attempt against a persisted source.
	//
	// It is deliberately NARROW. It does not make the boot read-only — the store
	// still opens and migrates, leadership still bootstraps, and absent sealer keys
	// are still created. Those are named in the session record as a defect
	// this unit did not close, because closing them is a different boot path and
	// not a flag.
	NoIngest bool
	// DRVerify marks an offline boot that leaves the end of every ledger where it was: a
	// disaster-recovery command (backup, restore, verify, drill) reads or verifies a store's
	// exact tip, and a key transition seals each ledger's last entry as the last one the
	// retired key signed. It skips what a boot writes to a ledger on its own: the record of a
	// secret it reads while it binds the modules, the import of the operator file's sources,
	// the record of a start with login enforcement off, the first check value of the secret
	// store's key, and the arming of the paid defaults.
	DRVerify bool
	// LostKeyConfirmed marks the boot of a command whose caller confirmed that a sealer key is lost
	// (--confirm-lost-key). As a start of the engine does, it puts a new key in the place of the one
	// the store records while nothing is sealed under it. No other command does (settleSealerKeys).
	LostKeyConfirmed bool
	// OSAccounts is the account and PAM adapter of the operating-system account
	// binding; nil uses the host's own accounts, as every serving engine does.
	OSAccounts auth.OSAccounts
	// ApplyModuleProfile builds the node's module profile (moduleprofile.go): a
	// module outside it is dormant. Only the serving engine sets it; every other
	// boot (CLI verbs, tests) runs every module, as before profiles existed.
	ApplyModuleProfile bool
	// TLSCertNotAfter reads the certificate currently served by the listener.
	// The serve command supplies the live reload-aware accessor; non-listener
	// commands leave it nil.
	TLSCertNotAfter func() (time.Time, bool)
	// PublicAddr is the operator-declared browser address of this console, already
	// parsed and canonicalized by the caller. The zero value means none was
	// declared. Commands that never serve a console leave it zero, and the WebAuthn
	// relying party then falls back exactly as it always has.
	PublicAddr webaddr.Address
	// PublicAddrSource is WHICH input supplied PublicAddr, so the boot log names
	// the flag when it was a flag. Naming the environment key unconditionally sent
	// an operator to the wrong file.
	PublicAddrSource publicAddrSource

	// Restart is the serving engine's self-restart (selfrestart.go); nil for a
	// CLI command, which then offers no restart to the edition.
	Restart *selfRestart
}

// keyLoadOptions translates the boot's read-only stance into the signing-key
// loaders' vocabulary, so the two cannot drift apart.
func (c bootConfig) keyLoadOptions() []keyLoadOption {
	if c.ReadOnly {
		return []keyLoadOption{withoutMinting()}
	}
	return nil
}

// dirExistsAt reports whether path names an existing directory.
func dirExistsAt(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// installationExistsAt reports whether dir holds an Olivares installation, which
// is a different question from whether the directory exists: an empty
// ./olivares-data/ is not an installation, and treating it as one let a mutating
// verb mint key material inside it.
//
// The evidence is the store or any signing key — the artifacts `quickstart`
// creates. A directory holding neither has nothing this engine put there.
func installationExistsAt(dir string) bool {
	return installationEvidenceAt(dir)
}

// engineInstallationAt is installationExistsAt without the two files a command run by root writes
// where no engine runs: the license `olivares license install` puts there, and the rollout id
// `olivares upgrade` keeps there. A directory holding only those is not an installation of its own
// (SRV-INSTALL-DATADIR).
func engineInstallationAt(dir string) bool {
	return installationEvidenceAt(dir, licenseFileName, "install-id")
}

// installationEvidenceAt reports whether dir holds any of the files this engine puts in a data
// directory, those named in except left out.
func installationEvidenceAt(dir string, except ...string) bool {
	if !dirExistsAt(dir) {
		return false
	}
	// The evidence set is every artifact THIS ENGINE puts in a data directory, not
	// just the SQLite ones. The narrower list missed a supported, real installation:
	// a Postgres deployment whose three signing keys are under external custody
	// (BYOK/CMEK, auditkey.go) has no olivares.db and no *-signing.key, yet holds
	// tls.key, the sealed secret stores and its license. Counting it as "nothing
	// here" made compatibility branch walk away from those keys and mint a
	// second installation elsewhere — silently unreadable sealed secrets and a new
	// certificate. Found by the sol-max contrast.
	for _, name := range []string{
		"olivares.db", "audit-signing.key", "catalog-signing.key", "policy-signing.key", memoryPortabilityKeyFile,
		"tls.key", "secret-store.key", "eventing-secret.key", "sso-secret.key",
		"setup.token", licenseFileName, "install-id",
	} {
		if !slices.Contains(except, name) && fileExistsAt(filepath.Join(dir, name)) {
			return true
		}
	}
	return false
}

// absOrSame renders path absolute for a message, falling back to the input when
// the working directory cannot be resolved — a diagnostic must never fail.
func absOrSame(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// requireDataDir reports an absent or non-directory data dir as NotFound. It is
// the read-only counterpart of secure.EnsureDir: same question, opposite answer
// when the directory is not there.
func requireDataDir(dir string) error {
	info, err := os.Stat(dir)
	switch {
	case err != nil:
		abs := dir
		if a, aerr := filepath.Abs(dir); aerr == nil {
			abs = a
		}
		if hostHasPackageInstall() {
			return exitcode.New(exitcode.NotFound, fmt.Errorf(
				"no data directory at %s: a read-only command never creates one — a packaged "+
					"Olivares service is installed on this host; point --data-dir (or "+
					"OLIVARES_DATA_DIR) at its data directory (for example %s) and run as the "+
					"service user or with sudo", abs, packagedDataDirHint()))
		}
		return exitcode.New(exitcode.NotFound, fmt.Errorf(
			"no data directory at %s: a read-only command never creates one — run "+
				"`olivares quickstart` to initialize it, or point --data-dir (or "+
				"OLIVARES_DATA_DIR) at an existing installation", abs))
	case !info.IsDir():
		return exitcode.New(exitcode.NotFound, fmt.Errorf("data directory %s is not a directory", dir))
	}
	return nil
}

// newConnectorScratchDir creates the private directory that holds first-party
// connector executables for the lifetime of one engine boot.
//
// TMPDIR is an explicit operator choice and wins when it is non-empty. Without
// that choice, extracted executables belong beside the installation under
// <data-dir>/tmp, rather than on the host's default /tmp mount (commonly noexec
// on hardened hosts). The system temporary directory is only the last resort
// when the data directory cannot provide writable scratch space.
func newConnectorScratchDir(dataDir string) (string, error) {
	if tmpDir := os.Getenv("TMPDIR"); tmpDir != "" {
		return makePrivateConnectorScratch(tmpDir, "olivares-connectors-")
	}

	dataTmp := filepath.Join(dataDir, "tmp")
	info, dataErr := os.Stat(dataDir)
	if dataErr == nil && !info.IsDir() {
		dataErr = fmt.Errorf("data directory %q is not a directory", dataDir)
	}
	if dataErr == nil {
		dataErr = os.MkdirAll(dataTmp, 0o700)
	}
	if dataErr == nil {
		// MkdirAll preserves the mode of an existing directory. Reassert the
		// private mode instead of depending on its history or the process umask.
		dataErr = os.Chmod(dataTmp, 0o700)
		if errors.Is(dataErr, fs.ErrPermission) {
			// It belongs to another account: a volume mounted there, such as a pod's own
			// folder over a data directory several servers share. Only the directory made
			// inside it holds anything, and that one is private.
			dataErr = nil
		}
	}
	if dataErr == nil {
		var dir string
		dir, dataErr = makePrivateConnectorScratch(dataTmp, "connectors-")
		if dataErr == nil {
			return dir, nil
		}
	}

	// Reaching here means an actual create/chmod/write attempt below data-dir
	// failed. Only then retain the historical os.MkdirTemp("", ...) fallback.
	dir, fallbackErr := makePrivateConnectorScratch("", "olivares-connectors-")
	if fallbackErr != nil {
		return "", fmt.Errorf(
			"connector scratch under data directory %q: %v; system temporary fallback: %w",
			dataTmp, dataErr, fallbackErr,
		)
	}
	return dir, nil
}

func makePrivateConnectorScratch(root, pattern string) (string, error) {
	dir, err := os.MkdirTemp(root, pattern)
	if err != nil {
		return "", err
	}
	// MkdirTemp currently creates 0700, but this is a security invariant, not an
	// implementation detail to inherit. firstparty.Extract may later widen it to
	// 0711 when a root engine must launch the binary under plugjail's other uid.
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// engine bundles the wired subsystems and tears them down in order on Close.
type engine struct {
	// automaticUpdates is what the health summary says about updates (nil unless the engine serves).
	automaticUpdates func() api.AutomaticUpdates
	// dataHandover gives what a command's boot wrote in the data directory to the
	// account that owns it, when the engine closes (nil for serve, or nothing to give).
	dataHandover     *dataowner.Handover
	sessionHooks     *sessionHookCredentials
	sessionMCP       *mcpManagement
	agentTools       *agenttoolsapi.Module
	gatewayConfig    *mcpgateway.Config
	gatewayMounted   agentGatewayMounts
	editionResources []io.Closer
	// editionModules and editionConfig are the boot's own, kept for the edition's agent
	// listeners, which serve builds after the TLS certificate exists (editionAgentDepsFrom).
	editionModules []api.Module
	editionConfig  EditionConfig
	store          store.Store
	rt             *runtime.Runtime
	signer         *audit.Signer
	authr          *auth.Authenticator
	authz          *auth.Authorizer
	setupTok       *secure.SetupToken
	api            *api.Server
	tracer         *obstrace.Provider
	dataDir        string
	log            *slog.Logger
	// ledgers is store without its refusal of an organization whose service is suspended, for
	// what must read every ledger this installation writes; residency still holds.
	ledgers store.Store
	// webAuthn is the relying party this boot RESOLVED, kept so the startup panel
	// can describe what will actually happen at a passkey prompt instead of
	// guessing from the address. The panel used to promise a localhost ceremony
	// whatever the plan was, including for a deployment whose every leg answers
	// 503 and for a pin whose origins exclude localhost.
	webAuthn          webAuthnPlan
	managedPublicAddr webaddr.Address
	exposureFacts     *api.ConsoleExposure
	// caFingerprint is the SHA-256 of the local CA that signed the served certificate,
	// for the setup panel; empty when another authority signed it.
	caFingerprint string
	// caFingerprintSHA1 is the same CA's SHA-1, which Windows shows when it opens the file.
	caFingerprintSHA1 string
	// secretStore is the runtime secret store, exposed so the `secrets` CLI
	// can do sealed CRUD over the same store (and sealer) the engine resolves
	// `store:<name>` references through.
	secretStore *auth.SecretStore
	// sourceStore is the durable source roster (store CRUD), exposed so the
	// `sources` CLI authors the same rows the live reconciler reconciles.
	sourceStore *auth.SourceStore
	// sourceReconciler is the live reconfiguration engine: the SIGHUP handler
	// and the console/CLI drive it to add/remove/rotate connectors without a
	// restart. It holds the runtime, so it lives on the engine (not reachable from
	// a module).
	sourceReconciler *sourceReconciler
	// licenseService is the live edition/license surface: the SIGHUP handler +
	// the runtime/reload endpoint reconcile it (hot-apply a file-installed license)
	// and the serve-time expiry monitor ticks it. It holds the live licenseHolder
	// the seat policy reads, so it rides the engine like sourceReconciler.
	licenseService *licenseService
	// notifyDispatcher is the XV output adapter, exposed so the SIGHUP
	// handler can hot-reconcile EXTERNAL output destinations (re-read the operator
	// config, atomically reload changed third-party output binaries) — it holds the
	// runtime loader, so it rides the engine like sourceReconciler. secretResolver is
	// the same resolver the reconcile needs to re-resolve a destination's config
	// references. Both nil only when notify was never wired.
	notifyDispatcher *connectorDispatcher
	secretResolver   *secret.Resolver
	// logBroker is the console log surface's ring/pub-sub handler, held here for
	// one reason: the redaction wiring is otherwise UNOBSERVABLE. The
	// canonical credential catalog is injected into the broker at construction,
	// and without a handle there is no way for a test to show that removing the
	// injection changes anything — a wiring nothing can see fail is a wiring
	// nothing protects.
	logBroker *api.LogBroker
	// demoTenant is the seeded demo tenant id when boot ran with DemoSeed; else zero.
	demoTenant model.TenantID
	// auditPriors is the per-event signing key's rotation history (prior public
	// keys from the CMEK envelope) — what `audit verify` pins alongside the
	// current key so a rotated chain verifies end-to-end (audit.VerifyEventsWith).
	auditPriors []ed25519.PublicKey
	// auditKeyMode is where the per-event signing key came from (custodyMode*).
	auditKeyMode string
	// connectorDir is the private scratch dir holding extracted first-party plugin
	// binaries (CB-1 transport B); removed on Close.
	connectorDir string
	// releaseChildTemp puts back the root of confined children's temporary directories
	// this engine's boot replaced (confine.UseChildTempRoot); Close calls it last.
	releaseChildTemp func()
	// vectorIndex is the optional ANN backend adapter (nil unless OLIVARES_VECTOR_BACKEND
	// is configured); its connection pool is closed on Close.
	vectorIndex knowledgeVectorIndexPort
	// the knowledge module, exposed so the MCP retrieval upstream can invoke its
	// programmatic Query/FetchDocument/ListKBs API in-process.
	knowledgeMod knowledgeModulePort
	// sessionsMod is module II, kept for the same reason as knowledgeMod: a surface built
	// AFTER boot needs it. Here it is the Codex hook PEP (SG-01), whose decider resolves a
	// Codex session id to the canonical sid through this module's identity plane — the one
	// step that cannot live in the Apache connector, because modules/sessions imports /core.
	sessionsMod *sessions.Module
	// sessionBearerFrom is how every session MCP mount asks whether a session credential
	// came from its own session (sessionBearerBinding); composeEngine always sets it.
	sessionBearerFrom func(*http.Request, model.TenantID, string) error
	// sessionStreams is the session MCP event streams of every mount, and the sessions
	// module's way to tell a live session its tool list changed.
	sessionStreams *sessionMCPStreams
	// erasureRecords applies the erasure tombstones again after a restore (cmd_dr.go), in
	// every edition (modules/schema/compliance).
	erasureRecords *complianceschema.Records
	// communicationPump is the registered local outbox pump (K1/K2 lanes plus the
	// gated K3 lane). Close stops its readiness witness before the runtime stops.
	communicationPump *workOutboxPump
	// jobsNotRunning lists the jobs this node composes but cannot run, for
	// server-info; estateEnumerable is whether the store can enumerate every
	// tenant (jobsnotrunning.go).
	jobsNotRunning   *jobsNotRunning
	estateEnumerable bool
	// dataDirectory compares this server's data directory with the one of the server that leads
	// (datadirectoryshared.go); nil on a store that elects nobody.
	dataDirectory *dataDirectoryWatch
	// communicationComposition retains the exact adapters bound into sessions.
	// It is not an alternate authority path; lifecycle diagnostics and defensive
	// composition tests use it to replace one port and restore that same instance.
	communicationComposition *communicationComposition
	// workSink is the durable Eventing intake the sessions outbox publishes
	// through, retained like sessionsMod so the composition's recovery tests can
	// reproduce the crash window between a capture and its settlement with the
	// real sink instead of a double.
	workSink workEventSink
	// moduleProfile is the module profile this start built its modules with
	// (moduleprofile.go); serve reconciles it with the deployment settings.
	moduleProfile moduleProfile
	// live makes this serving engine follow an activation without a restart; nil
	// when the engine runs every module (a CLI boot).
	live *liveActivation
	// moduleJobs names the module of each periodic job that runs only while its
	// module runs (scheduleModuleJobs).
	moduleJobs map[string]string
	// protocolBindingReconciler is the late-bound REST multiplexer. A2A is
	// installed during module composition; the MCP adapter is added only after
	// the configured durable store and real upstream have both been constructed.
	protocolBindingReconciler *protocolBindingReconcileMux
	// approvalBridge is the OUTBOUND ApprovalGate bridge, exposed here so the
	// Agent-protocols gateway (MCP tools/call HITL) and the Claude Code hooks
	// PEP can reuse the SAME governed approval path instead of opening a second one. nil
	// when no bridge is configured.
	approvalBridge  *approvalBridge
	engineApprovals *governance.EngineApprovals
	secretRequests  *sessionSecretRequests
	// gitpublish is the publication module, which the session publish proposal
	// tools call after a person approves; moduleOn says whether it runs now.
	gitpublish              *gitpublish.Module
	maxSessionSchedules     int
	sessionCallOverride     func(context.Context, auth.Principal) (context.Context, func(), error)
	sessionDeliveryOverride func(context.Context, auth.Principal, string, string, string) error
	sessionLaunchOverride   func(context.Context, auth.Principal, string) (string, error)
	// moduleOn says whether a module runs on this node now (nil ⇒ every module runs).
	moduleOn func(module string) bool
	// policyEval is the composed live PDP (governance native ABAC + external/authored
	// Cedar overlay), the SAME evaluator the Authorizer ANDs into every request. The
	// hooks PEP consults it as a deny-overlay for a tool-call. Restrict-only.
	policyEval auth.PolicyEvaluator
	// scopedGrants is the scoped grant/forbid engine (gov.ScopedGrants) — the SAME
	// engine the Authorizer and the source-scope resolver consult. F-03: the hooks PEP
	// consults its FORBID contribution so a central scoped forbid (e.g. forbid an mcp_server
	// for a principal) is applied at the hook too, keeping the authorization algebra
	// consistent across surfaces. Restrict-only at the hook (never widens a disposition).
	scopedGrants auth.ScopedAuthorizer
	// nhiEnforcer is the NHI-lifecycle enforcement query (the governance module):
	// the hooks PEP consults it, when a tenant opts in, to deny a tool-call by an agent
	// whose bound NHI is blocked (stale-escalated / offboarded — the offboarding cascade).
	nhiEnforcer nhiEnforcer
	// killSwitch is the estate kill-switch live-state consult (the governance
	// module): the hooks PEP and the MCP gateway deny every governed call while a
	// stop scopes it, fail-closed on a read error. The module-seam stop gates are
	// wired in buildModules; these two surfaces are built post-boot, so the handle
	// rides the engine like nhiEnforcer.
	killSwitch killSwitchGuard
	// circuitBreaker is the OPTIONAL enterprise runtime circuit breaker. nil in the default
	// AGPL build ⇒ every gate skips it, behavior UNCHANGED. It is held here because every
	// consumer needs the same instance: the inference proxy and the session gates consult
	// State(), and the finding rail drives OnFinding().
	circuitBreaker circuitBreakerEngine
	// sessionDecoys is the OPTIONAL Business decoy-credential engine (sessiondecoys.go).
	// nil ⇒ nothing is planted and the hook PEP and the inference proxy inspect exactly
	// as before. It is held here because the launch plants, and the hook PEP and the proxy
	// recognize, through the SAME instance: two would not know each other's decoys.
	sessionDecoys sessionDecoyEngine
	// editionGates are this engine's edition gates that an administrator's settings can
	// change while it runs (edition_live.go); gates() answers them for every consumer.
	editionGates *editionLiveGates
	// pinVerifier is the tool-pin verifier (nil in the community build),
	// constructed once in buildModules and shared: the MCP gateway PEP consults it
	// at tools/call and the enterprise reporting tool-pin source reads its drift
	// summary — the same store, so the report never disagrees with enforcement.
	pinVerifier mcpc.ToolPinVerifier
	// stopDeny is the throttled tamper-evident recorder for kill-switch denials at
	// the cmd-side surfaces (hooks PEP / MCP gateway) — the evidence pack's "PEP
	// decisions" leg (module seams record their own denials in their own ledgers).
	stopDeny *stopDenyRecorder
	// the inline inference PEP composes these post-boot (its own loopback socket,
	// opt-in via OLIVARES_INFERENCE_PROXY_CONFIG). finops backs the in-band budget
	// admission; residencyReg the data-residency check; inferenceProxy is the moduleSet's
	// inference proxy wiring (the module's per-tenant config + DLP policy, the
	// model-access gate, the Messages proxy attachment recorder and the call record), which
	// only the licensed build fills (wire_inferenceproxy_enterprise.go). nil-safe: the proxy
	// mounts nothing when unconfigured.
	finops         budgetChecker
	residencyReg   *residency.Registry
	inferenceProxy *inferenceProxyWiring
	// pivConfig is the PIV/CAC route config (nil = unconfigured). The serve
	// command arms the HTTP listener with it (optional client-cert request) so
	// the handlers can read the verified peer certificate.
	pivConfig *auth.PIVConfig
	// fedSvc is the managed SSO config service, held so the enterprise build's
	// routes (the httpRoutes edition port) use the SAME live federation service login uses.
	// nil only in embedders that skip it.
	fedSvc *auth.FederationService
	// bus is the event bus boot constructed and OWNS: the in-proc default
	// or the NATS-bridged hybrid. The runtime never closes an injected bus, so
	// Close here does, after the runtime has stopped every subscriber.
	bus eventbus.Bus
	// rlStore is the shared rate-limit bucket store (nil when the limiter
	// runs in-proc). A dedicated pool, closed here.
	rlStore *pgstore.Store
	// metrics is the shared Prometheus registry, constructed here so components
	// living OUTSIDE core/api (the bus collectors, the audit checkpointer) can
	// register scrape-time families on the same /metrics the API serves.
	metrics *metrics.Registry
	// wifBroker is the in-process WIF credential broker (sessions + executor
	// planes). Held only so Close releases its lazily-dialed SPIRE Workload API
	// connection on shutdown; nil-safe when WIF was never minted from.
	wifBroker *wifCredentialBroker
	// releaseBound and storeCloseBound replace Close's bounds of those steps when set (a test
	// injects short ones); zero keeps the shipped releaseBound and storeCloseBound.
	releaseBound, storeCloseBound time.Duration
	// haPublisher/haLoop are the stage-2 HA leader-label publisher and its
	// resync loop. nil outside the leader-routing layout. Close stops the loop, waits
	// for it, and best-effort demotes the label so the leader Service drops this pod
	// the moment it starts draining.
	haPublisher *haLeaderPublisher
	haLoop      *engineLoop
	// mcpTaskSweepDone closes when the MCP gateway's task kill-switch sweep has ended (it ends when
	// the gateway's server shuts down); nil when none runs. serve waits for it within the drain.
	mcpTaskSweepDone <-chan struct{}
	// haGate mirrors the HA leader-routing gate switch, so the serve command can
	// apply the same refusal to the AUXILIARY listeners it owns (they live outside
	// core/api's middleware chain).
	haGate bool
	// census is the opened store's composition census: its closed registry and
	// the readiness verdict computed at open (erasurecensus.go). nil when the
	// store does not expose one.
	census store.CompositionCensus
	// declared are the modules this composition declares to the census, each
	// with its retirement step (erasurecensus.go).
	declared []declaredModule
	// retirementPump drives pending retirements on the active writer
	// (retirementpump.go).
	retirementPump *retirementPump
	// retirementLoop is the pump's loop; nil when it was not started.
	retirementLoop *engineLoop
	// accessAdoptLoop adopts the folder access of tenants (boot_access_adoption.go); nil
	// when it was not started.
	accessAdoptLoop *engineLoop
	// accessAdoption is the pass accessAdoptLoop runs; nil when it was not started.
	accessAdoption *folderAccessAdoption
	// hostMetricsLoop is the host metrics sampler; nil when it was not started.
	hostMetricsLoop *engineLoop
	// legacyAdopt is the naming of legacy provider profiles; nil when none was started.
	legacyAdopt *engineLoop
	// threatIntelLoop publishes the threat-intel add-on's findings (threatintelgate.go); nil when
	// the edition has no add-on.
	threatIntelLoop *engineLoop
	// agentRiskLoop carries the agent-risk events to their receivers (caeptransmitgate.go); nil
	// when the edition tells nobody.
	agentRiskLoop *engineLoop
	// standing is the standing reader every fenced writer reads through
	// (standingport.go).
	standing *standingPort
}

// nhiEnforcer is the subset of the governance module the hooks PEP needs for the
// Risk-conditional deny: resolve an agent ref to its bound NHI and report
// whether that NHI is currently blocked, and why nothing may act as the agent any
// more. *governance.Module satisfies it.
type nhiEnforcer interface {
	NHIEnforcementForAgentRef(ctx context.Context, tenant model.TenantID, agentRef string) (blocked bool, reason string, err error)
	AgentStopped(ctx context.Context, tenant model.TenantID, agentRef string) (why string, err error)
}

// boot wires the engine — this is the COMPOSITION ROOT. It constructs the Fase C
// modules (wire.go), registers them with the runtime (so their schema fans out at
// store open, the S02 §7 handoff), opens the store via the PUBLIC core/engine seam
// (never the internal store — that is why the binary lives in its own module), hands
// each module its tenant-scoped data accessor, wires the governance ABAC evaluator
// into the authorizer, and builds the API server with every module's routes mounted.
// It does not start any listener.
// bootObserved, when set (tests only), is called with every boot this process starts: the test of
// a command that must not boot an engine to read or write one record sees it boot.
var bootObserved func(bootConfig)

func boot(ctx context.Context, cfg bootConfig) (*engine, error) {
	if bootObserved != nil {
		bootObserved(cfg)
	}
	if cfg.ServeMode {
		// The engine itself: it writes as the account it runs as, and every file it
		// makes is its own.
		return bootEngine(ctx, cfg)
	}
	// A command's boot, run by root against the engine's data directory, writes
	// there as root: the signing and sealer keys it mints when absent, the restore
	// locks, tmp/, .gitignore and the store's own files. What it creates is given to
	// the account that owns the data directory when the engine closes, and a run by
	// another account is refused before anything is written.
	handover, err := dataowner.Begin(cliBootDataDir(cfg), cliBootCommand(cfg))
	if err != nil {
		return nil, err
	}
	e, err := bootEngine(ctx, cfg)
	if err != nil {
		return nil, handover.Finish(bootHandoverNote, err)
	}
	e.dataHandover = handover
	return e, nil
}

// cliBootDataDir is the data directory a command's boot writes: the one it names,
// else the one boot resolves (configure), else "" (nothing to give: boot reports why).
func cliBootDataDir(cfg bootConfig) string {
	if cfg.DataDir != "" {
		return cfg.DataDir
	}
	if cfg.ReadOnly || cfg.NoImplicitInstall {
		dir, err := resolveExistingDataDir("")
		if err != nil {
			return ""
		}
		return dir
	}
	dir, err := defaultDataDir()
	if err != nil {
		return ""
	}
	return dir
}

func cliBootCommand(cfg bootConfig) string {
	if cfg.Command != "" {
		return cfg.Command
	}
	return "olivares …"
}

// bootHandoverNote says on stderr what a command's boot gave away: most callers drop
// Close's error, and a line on stderr is what keeps it seen.
func bootHandoverNote(line string) { fmt.Fprintln(os.Stderr, termrender.Visible(line)) }

// bootEngine is boot for one engine, the long-lived server's or a command's.
func bootEngine(ctx context.Context, cfg bootConfig) (*engine, error) {
	if cfg.ServeMode {
		// The way back to Community: with no license in force, the add-ons the license turned
		// on by itself are off before the start checks what the manifest activates.
		startLog := cfg.Logger
		if startLog == nil {
			startLog = slog.Default()
		}
		releaseLicensedDefaultsAtStart(cfg.DataDir, startLog)
		if err := refuseBusinessActivationInCommunity(cfg.DataDir); err != nil {
			return nil, err
		}
	}
	if err := refuseBusinessCustodyInCommunity(); err != nil {
		return nil, err
	}
	if err := checkCMEKInstall(cfg.DataDir); err != nil {
		return nil, err
	}
	if cfg.Engine == "" || cfg.Engine == "sqlite" {
		if err := checkCMEKSQLiteStoreRef(ctx, cfg.DSN); err != nil {
			return nil, err
		}
		// A console restore cut before it finished leaves its journal: put the
		// preserved state back before any key is loaded or the store opened.
		recoveryLog := cfg.Logger
		if recoveryLog == nil {
			recoveryLog = slog.Default()
		}
		if _, err := api.RecoverInterruptedConsoleRestore(cfg.DataDir, recoveryLog); err != nil {
			return nil, err
		}
	}
	b := &bootState{cfg: cfg, scope: new(editionScope)}
	defer b.unwind()

	if err := b.configure(ctx); err != nil {
		return nil, err
	}
	if !b.cfg.DRVerify {
		if err := dr.CheckRestoreInProgress(b.cfg.DataDir); err != nil {
			return nil, err
		}
	}
	if err := b.loadSigningCustody(ctx); err != nil {
		return nil, err
	}
	if err := b.buildRuntime(ctx); err != nil {
		return nil, err
	}
	if err := b.openStore(ctx); err != nil {
		return nil, err
	}
	if b.upgradeSnapshotPending != "" {
		// The store opened, so the request's migration ran. Without the record every later
		// start copies the migrated store again, and refuses when the disk cannot hold it.
		if err := recordUpgradeSnapshotConsumed(b.cfg.DataDir, b.upgradeSnapshotPending); err != nil {
			b.log.Warn("package upgrade: could not record the pre-migration snapshot request as done; the next start takes another snapshot",
				"path", upgradeSnapshotConsumedPath(b.cfg.DataDir), "error", err)
		}
	}
	if !b.cfg.DRVerify {
		if err := refuseRetiredAuditKey(ctx, b.sessionRuntimeRecoveryStore, b.signer, b.auditKey.mode, b.cfg.DataDir, b.log); err != nil {
			_ = b.st.Close()
			return nil, err
		}
	}
	// A sealer key a power cut took (sealerkeys.go), before any sealer is built, and after the
	// refusal above: replacing one can sign an entry.
	b.settleTOTPKeyRotation(ctx)
	b.settleErasureKeyRotation()
	b.settleSealerKeys(ctx)
	if err := b.publishLicense(); err != nil {
		return nil, err
	}
	if b.cfg.ServeMode {
		if err := editionIdentityStartup(ctx, b.sessionRuntimeRecoveryStore); err != nil {
			return nil, err
		}
	}
	if err := b.bindIdentityAndLeadership(ctx); err != nil {
		return nil, err
	}
	if err := b.bindServices(ctx); err != nil {
		return nil, err
	}
	if err := b.bindSources(ctx); err != nil {
		return nil, err
	}
	if err := b.buildAPI(ctx); err != nil {
		return nil, err
	}
	if err := b.bindJobs(ctx); err != nil {
		return nil, err
	}
	if err := b.bindSessionGovernance(ctx); err != nil {
		return nil, err
	}
	b.composeEngine()
	if err := b.startRuntime(ctx); err != nil {
		return nil, err
	}
	return b.finish(ctx)
}

// bootState carries values between the ordered startup phases. It is private to
// one boot; the returned engine retains ownership of the running components.
type bootState struct {
	automaticUpdates            func() api.AutomaticUpdates // what the health summary says about updates (nil unless it serves)
	cfg                         bootConfig
	loginProxies                *auth.TrustedLoginProxies
	log                         *slog.Logger
	logBroker                   *api.LogBroker
	webAuthn                    webAuthnPlan
	storeIsRemote               bool
	executionEnvRef             string
	quickstartFresh             *postgresInit
	eng                         store.Engine
	dsn                         string
	dsnRefs                     []string // the database references as configured, before file:/env: was resolved (serverSecretFiles)
	maxConns                    int
	pgPoolMode                  store.PGPoolMode
	residencyReg                *residency.Registry
	communicationBootState      //nolint:unused // used by cmd/olivares/communicationboot.go (//go:build enterprise)
	freshDirectoryInitialized   bool
	prepareFreshCommunication   func()
	preserveFreshModuleProfile  func() error
	restorePublication          *coreengine.BootPublication
	storeCfg                    store.Config
	upgradeSnapshotPending      string // digest of the snapshot request whose migration this boot runs
	custody                     coreengine.CustodyRequirement
	auditKey                    loadedSigningKey
	catalogKey                  loadedSigningKey
	policyKey                   loadedSigningKey
	memoryKey                   loadedSigningKey
	memoryKeyErr                error
	custodyObserved             coreengine.CustodyObservation
	signer                      *audit.Signer
	tracer                      *obstrace.Provider
	bootOK                      bool
	booted                      atomic.Bool // set by finish, for work a promotion starts that needs the whole engine
	legacyAdopt                 *engineLoop
	bus                         eventbus.Bus
	gatedBus                    injectGatedBus
	reg                         *metrics.Registry
	busStats                    eventbus.StatsProvider
	srcCfg                      sourcesConfig
	set                         moduleSet
	profile                     moduleProfile
	liveProfile                 *liveModuleProfile
	live                        *liveActivation
	moduleJobs                  map[string]string
	running                     moduleSet
	rt                          *runtime.Runtime
	declared                    []declaredModule
	storeSchema                 func(store.ExtensionRegistry) error
	storeQuiesce                func(context.Context) error
	erasedSpace                 store.ErasedSpaceReclaimer
	st                          store.Store
	census                      store.CompositionCensus
	sessionRuntimeRecoveryStore store.Store
	sessionRuntimeRecoveryData  api.ModuleData
	enumerable                  bool
	notRunning                  *jobsNotRunning
	data                        api.ModuleData
	authr                       *auth.Authenticator
	standing                    *standingPort
	retirement                  *retirementPump
	communicationComposition    *communicationComposition
	loginCap                    loginCapabilityBoot
	haCfg                       haLeaderConfig
	haPublisher                 *haLeaderPublisher
	policyEval                  auth.PolicyEvaluator
	authz                       *auth.Authorizer
	setupTok                    *secure.SetupToken
	eventingSealerPresent       bool
	federationSealerPresent     bool
	fedSvc                      *auth.FederationService
	secretStoreSealerPresent    bool
	totpSealerPresent           bool
	// sealerKeyFindings is what settleSealerKeys found for the sealer keys that a start
	// could not use as they were (sealerkeys.go).
	sealerKeyFindings []sealerKeyFinding
	// secretSealer is the secret store's sealer when one is in effect (secretStoreSealerPresent).
	secretSealer    auth.SecretSealer
	secretStore     *auth.SecretStore
	secretResolver  *secret.Resolver
	settings        *productSettings
	dataDirectory   *dataDirectoryWatch
	tracingSettings *tracingSettingsService
	hostMetrics     *hostmetrics.Monitor
	editionRecovery *ownedEditionRecovery
	// scope is this engine's own hold on its license, made before anything is built so every
	// edition seam of the engine receives it (editionConfig); licHolder is the engine's live
	// commercial license and seats the policy that bound it to the edition, both from
	// publishLicense, which fills scope with it before any phase decides from the license.
	scope                 *editionScope
	licHolder             *licenseHolder
	seats                 auth.SeatPolicy
	editionResources      []io.Closer
	sourceStore           *auth.SourceStore
	connectorDir          string
	releaseChildTemp      func()
	sourceReconcilerSvc   *sourceReconciler
	notifyDestinationsSvc api.NotifyDestinations // nil when the notify dispatcher is not built
	incidentCloseLoop     incidentCloseLoop      // the subscribed close-loop, nil when there is none
	threatIntelLoop       *engineLoop            // the threat-intel publisher, nil when there is none
	agentRisk             agentRiskEvents        // who is told of an agent's risk, its zero value when nobody is
	licSvc                *licenseService
	pivCfg                *auth.PIVConfig
	rlStore               *pgstore.Store
	agentTools            *agenttoolsapi.Module
	gatewayCfg            mcpgateway.Config
	gatewayManagement     *mcpManagement
	apiSrv                *api.Server
	circuitBreaker        circuitBreakerEngine
	sessionDecoys         sessionDecoyEngine
	// storedRecording is the API's recorder in a build without the recording module
	// (stored_controls.go); nil where the edition records.
	storedRecording   api.SessionRecorder
	archCfg           auditArchiveConfig
	arch              *auditArchiveLoop
	communicationPump *workOutboxPump
	stopDeny          *stopDenyRecorder
	sessionHooks      *sessionHookCredentials
	demoTenant        model.TenantID
	runtimeEngine     *engine
	cleanup           []func()

	// ledgerForwarding is set when the siemforward module's ledger-forward pump is scheduled:
	// this node publishes audit.recorded (bindEventPublishers).
	ledgerForwarding bool
}

// unwind runs the original boot defers in reverse registration order. Using
// defer here also preserves Go's cleanup semantics if a cleanup itself panics.
func (b *bootState) unwind() {
	if !b.bootOK && b.legacyAdopt != nil {
		b.legacyAdopt.cancel()
	}
	if !b.bootOK && b.threatIntelLoop != nil {
		b.threatIntelLoop.cancel()
	}
	if !b.bootOK && b.agentRisk.loop != nil {
		b.agentRisk.loop.cancel()
	}
	for _, close := range b.cleanup {
		defer close()
	}
}

func (b *bootState) configure(ctx context.Context) (err error) {
	if b.cfg.Engine == "" && !b.cfg.storeEngineExplicit {
		b.cfg.Engine = string(store.EngineSQLite)
	}
	if b.cfg.Engine != string(store.EngineSQLite) && b.cfg.Engine != string(store.EnginePostgres) {
		return exitcode.New(exitcode.Usage, fmt.Errorf("--engine %q must be sqlite or postgres", b.cfg.Engine))
	}
	b.loginProxies, err = (loginProxyOptions{resolved: b.cfg.LoginTrustedProxies}).resolve(osGetenv)
	if err != nil {
		return err
	}
	b.log = b.cfg.Logger
	if b.log == nil {
		b.log = slog.Default()
	}

	// The console log surface is redacted at the broker. The canonical
	// credential catalog is injected here rather than imported by core/api,
	// because core must not depend on /modules (scripts/check-boundary.sh) and the
	// catalog is single-owner in core/sensitivity — the same seam
	// shape SupportBundleRedact already uses below. RedactCredentials, not
	// RedactText: the log viewer keeps the network and contact identifiers that
	// ARE the operator's diagnosis, and the support bundle, which leaves the
	// machine, keeps the full PII catalog.
	b.logBroker = api.NewLogBroker(
		b.log.Handler(), logBrokerRingSize, loadLogCaptureLevel(osGetenv, b.log),
		api.WithLogRedactor(sensitivity.RedactCredentials),
	)
	b.log = slog.New(b.logBroker)

	// unknown OLIVARES_* keys are an operator-visible contract violation,
	// but boot remains backward-compatible. Report every key in one consolidated
	// warning; `config effective --strict` is the CI/pre-production hard gate.
	if unknown := unknownConfigEnvKeys(os.Environ()); len(unknown) > 0 {
		b.log.Warn("unrecognized OLIVARES_* env keys ignored", "keys", unknown)
	}

	// AN EXPLICIT AUTHENTICATION CONFIGURATION IS SETTLED BEFORE ANYTHING MUTABLE
	// HAPPENS. This runs before the data directory is created, before the store
	// opens and before a key is minted, because the remedy for a refusal here is
	// editing a file — not cleaning up a half-built installation first.
	//
	// It replaces a loader that built the relying party out of two environment
	// variables with no predicate applied to either, so a pinned IP or a
	// single-label name produced a deployment where every ceremony failed and
	// nothing named the cause. A half-set pair used to be dropped with a warning;
	// it is now a refusal, because silently deriving a different authentication
	// authority than the operator wrote is the behavior this closes.
	b.webAuthn, err = resolveWebAuthnRP(b.cfg.PublicAddr, b.cfg.PublicAddrSource, osGetenv)
	if err != nil {
		return err
	}
	b.webAuthn.log(b.log)

	dataDirWasImplicit := b.cfg.DataDir == "" && envconfig.Get("OLIVARES_DATA_DIR") == ""
	if b.cfg.DataDir == "" {
		var resolved string
		var err error
		if b.cfg.ReadOnly || b.cfg.NoImplicitInstall {
			resolved, err = resolveExistingDataDir("")
		} else {
			resolved, err = defaultDataDir()
		}
		if err != nil {
			return err
		}
		b.cfg.DataDir = resolved
	}
	// A relative data directory is made absolute once, here, for everything derived from it, and is
	// otherwise taken as written: a space in its name is part of the name (OLIVARES_DATA_DIR is honored
	// verbatim). People's homes and session folders stay where earlier versions made them, under the
	// name without a space at either end. One that cannot be resolved starts nothing: what protects it
	// from the sessions needs its absolute path.
	dataDir, err := filepath.Abs(b.cfg.DataDir)
	if err != nil {
		return fmt.Errorf("resolve the data directory %q, which is relative to the working directory: %w", b.cfg.DataDir, err)
	}
	b.cfg.DataDir = dataDir
	// The backend belongs to the installation, including a later `serve` or
	// read-only CLI invocation. Explicit DSNs still select their own store.
	if b.cfg.DSN == "" {
		db, err := quickstartPostgresConfig(ctx, b.cfg.DataDir, "")
		if err != nil {
			return err
		}
		if db.Engine == store.EnginePostgres {
			if b.cfg.storeEngineExplicit && b.cfg.Engine != string(store.EnginePostgres) {
				return errors.New("this data directory uses PostgreSQL; omit --engine or choose a separate --data-dir for SQLite")
			}
			b.cfg.Engine, b.cfg.DSN = string(db.Engine), db.DSN
			if b.cfg.OwnerDSN == "" {
				b.cfg.OwnerDSN = db.OwnerDSN
			}
			if b.cfg.AdminDSN == "" {
				b.cfg.AdminDSN = db.AdminDSN
			}
		}
	}
	// A command pointed at a REMOTE store carries its own DSN, and its data
	// directory holds nothing it needs. Requiring one there would refuse exactly
	// the documented Postgres invocation (`audit verify --engine postgres --dsn
	// env:DATABASE_URL`) for the sake of a directory it would never read — a
	// consequence the sol-max contrast pointed out.
	b.storeIsRemote = b.cfg.Engine == string(store.EnginePostgres) || strings.TrimSpace(b.cfg.DSN) != ""
	switch {
	case b.cfg.ReadOnly && !b.storeIsRemote:
		// Read, never install. An absent data dir is the answer, not a task.
		if err := requireDataDir(b.cfg.DataDir); err != nil {
			return err
		}
	case b.cfg.NoImplicitInstall && dataDirWasImplicit && !b.storeIsRemote && !installationExistsAt(b.cfg.DataDir):
		// A mutating CLI verb (`secrets put`, `sources set`, `audit checkpoint`, …)
		// asked to write into an installation that is not there, at a RELATIVE
		// default path nobody named. Creating it would mint three private signing
		// keys and a store in whatever directory the operator happened to be in,
		// and the operator would learn about it from a WARN line. Initializing an
		// installation is `quickstart`/`setup`'s job, and it says so; naming the
		// directory explicitly is the other way to state the intent.
		//
		// The question is "is there an installation here", NOT "does the directory
		// exist": an empty ./olivares-data/ let this through and the command minted
		// key material inside it. Found by the sol-max contrast.
		if hostHasPackageInstall() {
			return exitcode.New(exitcode.NotFound, fmt.Errorf(
				"no installation at %s, and this command will not create one implicitly: "+
					"a packaged Olivares service is installed on this host — pass --data-dir / "+
					"OLIVARES_DATA_DIR pointing at its data directory (for example %s) and run as "+
					"the service user or with sudo", absOrSame(b.cfg.DataDir), packagedDataDirHint()))
		}
		return exitcode.New(exitcode.NotFound, fmt.Errorf(
			"no installation at %s, and this command will not create one implicitly: "+
				"it would mint signing keys in the current directory — run `olivares quickstart` "+
				"(or `olivares setup`) to initialize, or pass --data-dir / OLIVARES_DATA_DIR to say "+
				"where the installation is", absOrSame(b.cfg.DataDir)))
	case b.cfg.ReadOnly:
		// Remote store: nothing local to require, and nothing to create either.
	default:
		// EnsureDataDir, not EnsureDir: the directory about to hold seven private keys
		// carries its own .gitignore, so an operator who points --data-dir inside their
		// own repository cannot commit the key material either (core/secure).
		if err := secure.EnsureDataDir(b.cfg.DataDir); err != nil {
			return err
		}
		// And when it CANNOT carry one — the data dir is a repository root, where a `*`
		// rule would hide the operator's whole project — say so. A protection that
		// quietly does not apply is the defect this whole change is about.
		if w := secure.DataDirVCSWarning(b.cfg.DataDir); w != "" {
			b.log.Warn("data directory: " + w)
		}
	}
	if b.cfg.dataDirReady != nil {
		if err := b.cfg.dataDirReady(b.cfg.DataDir); err != nil {
			return err
		}
	}
	// quickstartFresh is the PostgreSQL database quickstart provisioned in this start,
	// if any: it gets the tenant inventory once the store has migrated it (below).

	if b.cfg.quickstartPostgres != nil && *b.cfg.quickstartPostgres != "" {
		init, err := initPostgresConfig(ctx, b.cfg.DataDir, *b.cfg.quickstartPostgres, store.PgProvisionSpec{}, true)
		if err != nil {
			return err
		}
		db := init.config
		if init.fresh && db.Engine == store.EnginePostgres {
			b.quickstartFresh = &init
		}
		if db.Engine == store.EnginePostgres {
			b.cfg.Engine, b.cfg.DSN, b.cfg.OwnerDSN = string(db.Engine), db.DSN, db.OwnerDSN
			if b.cfg.AdminDSN == "" {
				b.cfg.AdminDSN = db.AdminDSN
			}
		}
	}
	// load the enterprise activation manifest into the osGetenv overlay
	// BEFORE buildModules reads any add-on's OLIVARES_*_CONFIG. A corrupt manifest
	// degrades to "nothing activated" (logged) in a Business build; a Community serve
	// has already refused it above (refuseUnreadableActivationManifestInCommunity).
	if err := initActivationManifest(b.cfg.DataDir); err != nil {
		b.log.Warn("enterprise-activation: could not read the activation manifest; no preset add-ons activated this boot", "err", err)
	}
	// start with a clean slate so a config removed since a prior boot (or a
	// previous boot in the same test process) does not leak a stale cleartext-secret
	// WARN; the loaders below re-record as they read.
	resetUnsealedSecretConfigs()

	pgPoolMode, directDSN, err := loadPGPoolConfig(b.cfg.PGPoolMode, b.cfg.DirectDSN, osGetenv, b.log)
	if err != nil {
		return err
	}
	b.pgPoolMode = pgPoolMode
	b.cfg.DirectDSN = directDSN

	// resolve any storeless secret reference (file:/env:) on the DSNs BEFORE
	// the store opens, so the database password can live in a 0600 file or an env
	// var instead of in cleartext in the systemd env file (`olivares setup` writes
	// file:/etc/olivares/secrets/db.dsn). The store-backed schemes are refused here
	// — the store is the database we are about to open.
	for _, r := range []struct {
		label string
		dst   *string
	}{
		{"--dsn", &b.cfg.DSN},
		{"--owner-dsn", &b.cfg.OwnerDSN},
		{"--admin-dsn", &b.cfg.AdminDSN},
		{"--direct-dsn", &b.cfg.DirectDSN},
	} {
		b.dsnRefs = append(b.dsnRefs, *r.dst)
		resolved, err := resolveDSNRef(ctx, r.label, *r.dst, osGetenv)
		if err != nil {
			return err
		}
		*r.dst = resolved
	}

	b.eng = store.EngineSQLite
	if b.cfg.Engine == string(store.EnginePostgres) {
		b.eng = store.EnginePostgres
	}
	if err := (store.Config{
		Engine:    b.eng,
		DSN:       b.cfg.DSN,
		DirectDSN: b.cfg.DirectDSN,
		PoolMode:  b.pgPoolMode,
	}).ValidatePGPoolConfig(); err != nil {
		return err
	}
	logPGPoolMode(b.eng, b.pgPoolMode, b.log)
	b.dsn = b.cfg.DSN
	if b.eng == store.EngineSQLite && b.dsn == "" {
		b.dsn = filepath.Join(b.cfg.DataDir, coreStoreFile)
		// The SQLite driver creates the file it is pointed at, so under ReadOnly
		// the absence has to be caught HERE — opening the store would otherwise
		// materialize an empty 6 MB database that the command then reports as
		// containing nothing. Only the path this function DERIVED is checked: an
		// operator-supplied --dsn is theirs to name.
		if b.cfg.ReadOnly && !fileExistsAt(b.dsn) {
			if hostHasPackageInstall() {
				return exitcode.New(exitcode.NotFound, fmt.Errorf(
					"no store at %s: this is not an initialized Olivares data directory, and a "+
						"read-only command never creates one — a packaged Olivares service is installed "+
						"on this host; point --data-dir (or OLIVARES_DATA_DIR) at its data directory "+
						"(for example %s) and run as the service user or with sudo", b.dsn, packagedDataDirHint()))
			}
			return exitcode.New(exitcode.NotFound, fmt.Errorf(
				"no store at %s: this is not an initialized Olivares data directory, and a "+
					"read-only command never creates one — run `olivares quickstart`, or point "+
					"--data-dir (or OLIVARES_DATA_DIR) at the installation", b.dsn))
		}
	}
	// Bound the Postgres application pool. It was unbounded (database/sql
	// default 0 = unlimited), which is a latent bug HA surfaces: with replicaCount>1,
	// each node ALSO opens a dedicated leader-lock connection and (optionally) an
	// admin pool, so several unbounded app pools can exhaust the server's
	// max_connections. Default to a conservative per-node cap (leaving headroom for
	// the lock + admin connections under the typical 100-connection server limit);
	// OLIVARES_DB_MAX_CONNS overrides. SQLite is single-connection by construction.
	b.maxConns = 0
	if b.eng == store.EnginePostgres {
		b.maxConns = postgresMaxConns(osGetenv, b.log)
	}

	// build the multi-region residency registry from --region/--known-regions.
	// A malformed region config fails the boot HERE — before the store opens — rather
	// than at request time. nil/non-enforcing in single-region mode (no --region).
	b.residencyReg, err = residency.NewRegistry(b.cfg.Region, b.cfg.KnownRegions)
	if err != nil {
		return err
	}

	return b.configureCommunication(ctx)
}

func (b *bootState) loadSigningCustody(ctx context.Context) (err error) {
	// THE LOCAL RESTORE GUARD, TAKEN HERE — BEFORE ANY KEY IS LOADED OR MINTED.
	//
	// Position is the guarantee, and the version that checked and released would have
	// been worth nothing. The three loaders below MINT on a data directory that has
	// none, so a boot that read the control, let go and then loaded keys could create
	// a fresh audit key inside the window a restore was replacing that very custody —
	// and the ledger the restore then verified would be signed by a key nobody chose.
	//
	// It is held from here THROUGH the store's own publication decision and released
	// immediately after it, because that is the span in which this process can create
	// custody or publish a store for the destination. One creation comes later, on purpose:
	// adoptLocalCommunicationCustody needs the open store to prove that no key is missing,
	// and it never replaces a file or completes a pair. The guard is deliberately NOT held for
	// the life of the engine: these locks coordinate construction, and a lock held by
	// a serving process would advertise a revocation protocol the product does not
	// have.
	//
	// The guard is SHARED: several ordinary boots of one installation are normal, and
	// what must not coexist with them is an operation that changes the destination.
	//
	// ⛔ AND IT IS NO LONGER ONLY LOCAL. The destination's OWN control is read inside
	// the admission too, on a session it retains through the store's decision. Reading
	// it after the loaders is F3-IR-5: a remote database can carry a completed or
	// pending control on a node with nothing on disk, so the three loaders below would
	// have minted custody for a restored estate before the fact was learned.
	//
	// THE WHOLE DESTINATION CONFIGURATION IS ASSEMBLED FIRST, and the admission binds
	// to it. Everything it needs is operator configuration parsed from the environment,
	// so there is nothing here that has to wait for a key: assembling it now means the
	// boot never holds a SECOND, independently mutable connection config that could
	// name a different destination than the one it fenced. The only field bound later
	// is SignEvent, from the audit signer built out of the key loaded below.
	auditSpoolMaxBytes, auditSpoolOnFull, err := loadAuditSpoolConfig(osGetenv, b.log)
	if err != nil {
		return fmt.Errorf("load audit spool operator config: %w", err)
	}
	auditMetaBlinding, err := loadAuditMetaBlinding(osGetenv, b.log)
	if err != nil {
		return fmt.Errorf("load audit metadata blinding operator config: %w", err)
	}
	b.freshDirectoryInitialized = false

	b.preserveFreshModuleProfile = func() error {
		if !b.cfg.ApplyModuleProfile {
			return nil
		}
		if _, found, readErr := loadNodeModuleDocument(b.cfg.DataDir); readErr == nil && !found {
			initial := moduleSelectionDoc{Selected: freshModuleSelectionAt(b.cfg.DataDir, b.cfg.LicenseFile, osGetenv), ImportPending: true}
			if b.cfg.DemoSeed {
				// The demo promises its access graph. Its rows belong to the
				// core, so the module-table census cannot select its reader.
				initial.Selected = append(initial.Selected, "accessmap")
			}
			if err := saveNodeModuleDocument(b.cfg.DataDir, initial, time.Now()); err != nil {
				return fmt.Errorf("preserve the fresh module selection before initialization: %w", err)
			}
		}
		return nil
	}
	storeCfg := store.Config{
		InitializeDirectoryWriter: func() error {
			b.freshDirectoryInitialized = true
			if err := b.preserveFreshModuleProfile(); err != nil {
				return err
			}
			if b.prepareFreshCommunication != nil {
				b.prepareFreshCommunication()
			}
			return nil
		},
		DirectoryChanged: func(tenants []model.TenantID) {
			if b.set.sessions != nil {
				b.set.sessions.DirectoryChanged(tenants)
			}
		},
		Engine:              b.eng,
		DSN:                 b.dsn,
		AdminDSN:            b.cfg.AdminDSN,
		OwnerDSN:            b.cfg.OwnerDSN,
		DirectDSN:           b.cfg.DirectDSN,
		PoolMode:            b.pgPoolMode,
		MaxConns:            b.maxConns,
		AllowPrivilegedRole: b.cfg.AllowPrivilegedDBRole,
		AuditSpoolMaxBytes:  auditSpoolMaxBytes,
		AuditSpoolOnFull:    auditSpoolOnFull,
		AuditMetaBlinding:   auditMetaBlinding,
	}
	b.storeCfg = storeCfg
	b.restorePublication, err = acquireBootPublication(ctx, storeCfg, b.cfg.DataDir)
	if err != nil {
		return err
	}
	// Deferred against every early failure between here and the explicit release
	// below; Close is idempotent, so both paths are safe.
	b.cleanup = append(b.cleanup, b.restorePublication.Close)

	// WHAT THE DESTINATION DEMANDS OF THE THREE LOADERS, asked BEFORE any of them runs.
	//
	// This is the point of the whole sublot. On a destination that carries a COMPLETED
	// restore control the custody was already chosen by that operation, so the loaders
	// must LOAD exactly it — no minting, no falling back from a configured source to a
	// local key, no CMEK plaintext written anywhere. On an unenrolled destination the
	// requirement is empty and the ordinary first boot mints its keys exactly as before.
	//
	// The admission has already refused every other verdict: pending, indeterminate,
	// quarantined, malformed, unreadable, and absent-with-a-bound-witness never reach
	// this line.
	b.custody = b.restorePublication.CustodyRequirement()
	keyOpts := b.cfg.keyLoadOptions()
	if b.custody.CustodyRequired() {
		keyOpts = append(keyOpts, withEnrolledCustody())
		b.log.Info("this destination carries a completed restore control, so its signing keys are LOADED under the custody that operation published and none is minted",
			"destination", b.custody.Destination(), "operation", b.custody.OperationID(), "keyset", b.custody.KeysetSHA256())
	}

	// Load the audit signing key UP FRONT (it only touches a file/env/KEK, not the
	// store) so a module can take its public key at construction time — the security
	// module verifies audit checkpoints against it. In HA the key is SHARED (a
	// mounted Secret / env) and loaded fail-closed so every replica signs with the
	// same key (the ledger does not fork at failover); under CMEK custody it
	// is unwrapped IN MEMORY through the customer's KMS KEK and never exists in
	// clear at rest; single-node/dev mints it on first boot.
	b.auditKey, err = loadAuditSigningKey(b.cfg.DataDir, b.log, keyOpts...)
	if err != nil {
		return err
	}
	if b.auditKey.created {
		b.log.Warn("generated a new audit signing key; back it up", "path", filepath.Join(b.cfg.DataDir, "audit-signing.key"))
	}
	// Load the catalog signing key UP FRONT too — an INDEPENDENT artifact-signing
	// key, NEVER the audit key — so module XIV ships SIGNING its approved registry
	// entries by default (the posture a governed internal marketplace needs; docs/SECURITY-HARDENING.md
	// §5). Same shared-or-local resolution as the audit key (shareable in HA so every
	// replica verifies pinned entries identically); a node without one keeps the
	// honest unpinned posture.
	b.catalogKey, err = loadCatalogSigningKey(b.cfg.DataDir, b.log, keyOpts...)
	if err != nil {
		return err
	}
	if b.catalogKey.created {
		b.log.Warn("generated a new catalog signing key; back it up", "path", filepath.Join(b.cfg.DataDir, "catalog-signing.key"))
	}
	// the policy-artifact signing key — INDEPENDENT of both the audit and
	// catalog keys — backing the claude-policy distribution truth loop: publish
	// signs the exact distributed bytes, pull agents verify against its pinned
	// fingerprint. The truth loop is Business (governance.FleetPolicyOptions), but
	// every edition keeps loading the key: its file, environment variables and
	// custody modes are published contracts. Same shared-or-local resolution as
	// the catalog key.
	b.policyKey, err = loadPolicySigningKey(b.cfg.DataDir, b.log, keyOpts...)
	if err != nil {
		return err
	}
	if b.policyKey.created {
		b.log.Warn("generated a new policy signing key; back it up and pin its fingerprint in the pull agents", "path", filepath.Join(b.cfg.DataDir, "policy-signing.key"))
	}
	memoryKeyOpts := append([]keyLoadOption(nil), keyOpts...)
	if b.auditKey.mode != custodyModeMinted {
		// Shared audit custody identifies a replicated installation. Provision the
		// dedicated portability file on every replica before enabling portability.
		memoryKeyOpts = append(memoryKeyOpts, withoutMinting())
	}
	b.memoryKey, b.memoryKeyErr = loadMemoryPortabilityKey(b.cfg.DataDir, memoryKeyOpts...)
	if b.memoryKeyErr != nil {
		b.log.Warn("memory portability unavailable; restore the installation's memory-portability.key with owner-only permissions (0600), then restart", "err", b.memoryKeyErr)
	} else if b.memoryKey.created {
		b.log.Info("generated a dedicated memory portability key; include it in installation backups", "path", filepath.Join(b.cfg.DataDir, memoryPortabilityKeyFile))
	}
	// THE ONE OBSERVATION, BUILT FROM THE KEY OBJECTS THEMSELVES.
	//
	// The three values passed here are the SAME loadedSigningKey objects the signers
	// below are constructed from — auditKey.priv becomes the audit signer, and
	// catalogKey.priv/policyKey.priv are handed to buildModules. The observation
	// derives each public half from the private key it will actually sign with and
	// fingerprints that, so there is no path by which a durable record could be read
	// back into a value called "observed": the measurement is of this process's keys or
	// it does not exist.
	b.custodyObserved, err = observeSelectedCustody(b.auditKey, b.catalogKey, b.policyKey)
	if err != nil {
		return fmt.Errorf("observe the selected signing custody: %w", err)
	}
	// Optional off-box (KMS/HSM) checkpoint signer (R5). With none
	// configured, the default on-box Ed25519 signer is used unchanged. Per-event
	// signing always stays on-box (the hot path is never routed off-box).
	signerOpts := []audit.Option{audit.WithPriorKeys(b.auditKey.priors...)}
	ck, ckErr := buildCheckpointKey(b.log)
	if ckErr != nil {
		return fmt.Errorf("ledger checkpoint signer: %w", ckErr)
	}
	if ck != nil {
		signerOpts = append(signerOpts, audit.WithCheckpointKey(ck))
	}
	b.signer, err = audit.NewSigner(b.auditKey.priv, signerOpts...)
	if err != nil {
		return err
	}
	// Custody governance: validate the DECLARED posture against the ACTUAL
	// wiring and fail closed on any mismatch — a buyer that mandated BYOK/CMEK/HYOK
	// must get a refused boot on a config regression, never a silent downgrade. Then
	// log the effective posture once, so every boot states its custody plainly.
	assertions, err := loadCustodyAssertions()
	if err != nil {
		return err
	}
	if err := assertions.verify(b.auditKey.mode, ck != nil); err != nil {
		return fmt.Errorf("key custody: %w", err)
	}
	checkpointPosture := "on-box ed25519"
	if ck != nil {
		checkpointPosture = "off-box " + string(ck.Algorithm()) + " " + ck.KeyID()
	}
	b.log.Info("key custody posture",
		"audit_key", b.auditKey.mode, "audit_kek", orDash(b.auditKey.kek),
		"audit_prior_generations", len(b.auditKey.priors),
		"catalog_key", b.catalogKey.mode, "checkpoints", checkpointPosture,
		"declared_key_custody", orDash(assertions.auditKey), "declared_ledger_custody", orDash(assertions.ledger))
	// A migration source left declared in the environment is inert HERE — the boot
	// path resolves custody through the Business signing-key adapter and never consults it,
	// so the runtime keeps exactly one custody root. It is still said out loud
	// rather than ignored: the operator's CLI ceremonies WILL open with it, and a
	// variable nobody remembers setting is how the next rewrap becomes a mystery.
	// Only its presence and kind are logged; nothing else in that namespace is read.
	if kind := strings.TrimSpace(envconfig.Get(envKeyWrapOld)); kind != "" {
		b.log.Warn("a KEK migration source is declared in the environment and this engine is IGNORING it — the boot path has one custody root by design; it changes which KEK `olivares keys` ceremonies OPEN with, so unset it once the migration window is closed",
			"env", envKeyWrapOld, "kind", kind)
	}

	return nil
}

func (b *bootState) buildRuntime(ctx context.Context) (err error) {
	// OBS-03: build the W3C Trace Context provider from env (opt-in; a no-op exporter
	// when no collector is configured). It NEVER blocks boot (OTLP connects lazily) and
	// a tracing fault never breaks a request. The instrumented HTTP client it returns
	// is the engine→Claude transport (traceparent injection + gen_ai span/metrics),
	// threaded into the inference seam via buildModules; the same provider's ingress
	// middleware is wired into the API server below.
	traceCfg := obstrace.FromEnv(b.cfg.Version)
	if b.cfg.NoIngest {
		// A boot that starts no runtime exports no telemetry. The Business build's exporter
		// dials the configured collector, and on Close it flushes there: a DR drill that
		// records its report, or a preview verb, would reach the network it promises not to.
		traceCfg.Enabled = false
	}
	b.tracer, err = obstrace.New(ctx, traceCfg)
	if err != nil {
		return fmt.Errorf("init tracing: %w", err)
	}
	// On any boot error AFTER this point the engine struct is never returned, so its
	// Close() (which shuts the tracer down) never runs. Shut the tracer down here on
	// the error paths to avoid leaking the OTLP exporter's background goroutines;
	// cleared on the success path below so Close() owns shutdown thereafter.
	b.bootOK = false
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK {
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = b.tracer.Shutdown(sctx)
			cancel()
		}
	})

	// boot constructs (and owns) the event bus instead of letting the
	// runtime default one, so the serve path can select the distributed NATS
	// bridge (OLIVARES_BUS_CONFIG) and attach the saturation SLIs. ErrNotLeader
	// from a standby's store-writing subscribers is EXPECTED steady state in HA,
	// so it logs at Debug, not Warn (it still counts in the handler-errors SLI).
	// The demotion applies on EVERY topology on purpose: an HA pair without the
	// NATS bridge has the same standby write-gate noise, and on a single node
	// (always-leader elector) ErrNotLeader simply never fires.
	demoteNotLeader := func(err error) bool { return errors.Is(err, store.ErrNotLeader) }
	busCfg, err := loadBusConfig(osGetenv, b.log)
	if err != nil {
		// Fail-boot-closed (the buildCheckpointKey family): a declared distributed
		// bus that cannot be honored must never silently degrade to in-proc — the
		// node would run partitioned from the cluster.
		return fmt.Errorf("event bus: %w", err)
	}
	// the durable backend and the Core-NATS bridge are mutually exclusive —
	// the durable config already carries the NATS connection, so a second
	// OLIVARES_BUS_CONFIG is ambiguous intent. Refuse up front (deny-closed), before
	// either backend is constructed (so no connection leaks on this error path).
	if busCfg != nil && strings.TrimSpace(osGetenv(envDurableBusConfig)) != "" {
		return fmt.Errorf("event bus: set only one of %s or %s", envDurableBusConfig, envBusConfig)
	}

	// gatedBus is the chosen bus when it supports HA leader gating (the NATS
	// bridge or the enterprise durable backend); nil for the single-node in-proc
	// default. boot installs the leader predicate on it once leadership is resolved.

	// the enterprise durable JetStream backend (build-tag gated). In the
	// community durableBus port returns (nil,nil) unconfigured and an ERROR when
	// OLIVARES_DURABLE_BUS_CONFIG is set (fail-boot-closed — durability is enterprise).
	// Identity & Scale returns the declared NATS backend only with a valid entitlement.
	durableBus, derr := thisEdition.durableBus(osGetenv, busPayloadDecoders(), demoteNotLeader, b.log, b.cfg.LicenseFile, b.cfg.DataDir)
	if derr != nil {
		return fmt.Errorf("event bus: %w", derr)
	}
	switch {
	case durableBus != nil:
		b.bus, b.gatedBus = durableBus, durableBus
	case busCfg != nil:
		return fmt.Errorf("event bus: the Core NATS bridge is unavailable in this edition; use Olivares AI Business Identity & Scale")
	default:
		b.bus = eventbus.NewInProc(eventbus.Options{Logger: b.log, DemoteError: demoteNotLeader})
	}
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK {
			_ = b.bus.Close()
		}
	})

	// The shared metrics registry: built here (not inside api.New) so the bus
	// collectors and the audit checkpointer (cmd_serve) register scrape-time
	// families on the same /metrics exposition the API serves.
	b.reg = metrics.New(b.cfg.Version, time.Now())
	registerBusMetrics(b.reg, b.bus)
	b.busStats, _ = b.bus.(eventbus.StatsProvider)

	// if the operator REQUIRED a semantic embedder (OLIVARES_EMBEDDINGS_REQUIRE)
	// but none is configured, refuse to boot rather than silently serve the lexical
	// local-hash fallback as if it were semantic (docs/SECURITY-HARDENING.md — never a silent gap).
	if err := checkEmbeddingsRequirement(osGetenv); err != nil {
		return fmt.Errorf("embeddings requirement: %w", err)
	}

	// Load the operator's connector-wiring config ONCE (sources + identity roster +
	// knowledge document sources). buildModules consumes its Documents section to wire
	// the knowledge module's pull sources; wireSources/wireRoster (below, after the
	// store) consume Sources/Identity. One read, one place the wiring decision is made
	// (12 §7.3 IDN-06).
	b.srcCfg, err = loadSourcesConfig(b.log)
	if err != nil {
		return fmt.Errorf("load sources operator config: %w", err)
	}
	if !b.cfg.NoIngest {
		if err := validateIdentitySourcesConfig(b.srcCfg); err != nil {
			return err
		}
		if err := validateBusinessSourcesConfig(b.srcCfg); err != nil {
			return err
		}
	}

	// Construct the module set through buildModules in wire.go. Register the
	// modules with the runtime before opening the store so rt.RegisterSchema
	// includes their schema at store construction.
	var memoryKnowledgeOpts []knowledgeOptionPort
	if b.memoryKeyErr == nil {
		memoryKnowledgeOpts = memoryPortabilityOptions(b.memoryKey.priv)
	}
	b.set, err = buildModules(&sessions.Dependencies{}, b.signer, b.catalogKey.priv, b.policyKey.priv, b.auditKey.priors, modelHTTPClient(b.tracer), b.tracer, b.srcCfg, b.editionConfig(), b.cfg.DataDir, b.log, memoryKnowledgeOpts...)
	if err != nil {
		return fmt.Errorf("load module operator config: %w", err)
	}
	// The files this engine reads a secret from outside its data directory (its
	// database, its TLS key, the key files its environment names) are protected as the
	// data directory is, before any module starts: no session child reaches them and no
	// folder may hold them.
	if b.set.sessions != nil {
		b.set.sessions.ProtectServerFiles(serverSecretFiles(osGetenv, b.dsnRefs, b.eng, b.dsn, b.cfg.TLSKey))
	}
	// The modules this node runs (moduleprofile.go), decided before the store opens
	// from this node's copy of the selection; serve reconciles it with the
	// deployment settings before listening. Every module is still built and
	// registered for its schema; one outside the profile is dormant. `running` is what
	// this start runs, for the modules wired once (bootBoundModules) and nothing else:
	// an administrator turns the others on and off while the engine runs, so their
	// wiring is bound at every start and asks liveProfile at each use
	// (TestOnlyBootBoundWiringReadsTheModulesOfTheStart).
	// the zero profile runs every module
	if b.cfg.ApplyModuleProfile {
		b.profile = bootModuleProfile(b.cfg.DataDir, b.storeIsRemote || fileExistsAt(b.dsn), b.log)
	}
	b.running = b.set.running(b.profile)
	b.liveProfile = newLiveModuleProfile(b.profile)
	b.set.bindActivity(b.liveProfile.Active)
	b.prepareCommunicationCustody(ctx)

	// Break-glass opens only with recording running, and follows the live profile
	// (governanceRecordingGateOf): a gate fixed here would stay closed after recording
	// is turned on live, which a restart would have opened.
	installRecordingGate(b.set.gov, governanceRecordingGateOf(b.set.recorder, b.liveProfile.Active))
	if err := b.bindCommunicationSealer(); err != nil {
		return err
	}
	var sourceAdmission runtime.SourceRegistrationAdmission
	if b.set.sessions != nil {
		sourceAdmission = b.set.sessions.AdmitSourceRegistration
	}
	b.rt = runtime.New(runtime.Options{Logger: b.log, Bus: b.bus, SourceRegistrationAdmission: sourceAdmission})
	b.set.bindSessionNames()
	for _, m := range b.set.all {
		if consumer, ok := m.(interface{ UseProducerStatus(func(string) bool) }); ok {
			consumer.UseProducerStatus(func(namespace string) bool {
				name := moduleCatalog[namespace].Name
				for _, status := range b.rt.Status() {
					if status.Type == sdk.TypeModule && status.Name == name {
						return status.Status == runtime.StatusRunning
					}
				}
				return false
			})
		}
		sm, ok := m.(sdk.Module)
		if !ok {
			return fmt.Errorf("module %q does not satisfy sdk.Module", m.APINamespace())
		}
		add := b.rt.AddModule
		if !b.profile.Active(m.APINamespace()) {
			add = b.rt.AddDormantModule
		}
		if err := add(sm, modulespec.DefaultConfig(m.APINamespace())); err != nil {
			return fmt.Errorf("register module %q: %w", m.APINamespace(), err)
		}
	}

	return nil
}

func (b *bootState) openStore(ctx context.Context) (err error) {
	// THE ADMISSION OPENS THE STORE, rather than the boot calling a constructor that
	// would have to take the destination all over again.
	//
	// That is the difference this correction makes. The admission already holds this
	// installation's local anchors and already read its LOCAL evidence — which the
	// store constructor cannot see, since it gets only a DSN, and without which a
	// PostgreSQL destination whose control was installed and then dropped is
	// indistinguishable from one that never carried a control. Opening THROUGH it
	// hands the store a child of that live ownership; the previous form left the store
	// to acquire a second, unrelated lease and be granted it by process membership.
	//
	// The destination is bound: this configuration must name the engine and DSN the
	// admission fenced, or the Open is refused rather than re-pointed.
	// THE LAST LOOK AT THE SOURCES, before the store is published.
	//
	// A completed control names a custody generation; the sources that generation
	// lives in are outside this machine's lease. A mounted Secret can be replaced and
	// a KEK grant revoked while this boot prepares, so the selection is measured once
	// more through the same strict load-only path and any difference refuses. It
	// detects; it does not immobilize an external KMS, and it never substitutes a key.
	if b.custody.CustodyRequired() {
		if rerr := recheckSelectedCustody(b.cfg.DataDir, b.cfg.keyLoadOptions(), b.custodyObserved); rerr != nil {
			return rerr
		}
	}
	// The modules this composition and its edition declare to the census, with
	// their retirement steps; their readers are declared with the schema, below.
	contributions := censusContributions()
	b.declared = declaredModules(b.set, contributions)
	// The register func the store opens with. The console restore opens its scratch
	// store with the same one (consoleDRConfig): the guard edition derives from the
	// registered tables, so a scratch registry that held only the core tables would
	// compute an edition the snapshot was never written under.
	declared := b.declared
	b.storeSchema = func(reg store.ExtensionRegistry) error {
		if err := b.rt.RegisterSchema(reg); err != nil {
			return err
		}
		// the tool-pin table is engine schema (tenant data), registered in
		// every edition so schemas stay deterministic; only the enterprise
		// overlay binds a verifier that writes to it.
		if err := registerToolPinSchema(reg); err != nil {
			return err
		}
		// the circuit-breaker tables are engine schema too, registered in every
		// edition for the same reason as the tool-pin table above — lint:schema-parity
		// compares community against enterprise, and an enterprise-only table fails it.
		if err := registerCircuitBreakerSchema(reg); err != nil {
			return err
		}
		// The retirement readers are declared before the registry closes, so the
		// census verdict computed at open covers them. b.declared is replaced after
		// the open (withAuthPartition), so this closure keeps the set the open saw.
		return declareCompositionReaders(reg, declared, contributions)
	}
	// Each confined child (pg_dump during pre-migration snapshots, a session, a tool's sign-in, a probe) gets its
	// private TMPDIR under one root inside the data directory, never the host's /tmp: the Server image labels
	// <data>/tool-tmp as olivares_tmp_t (readable by olivares_pgbackup_t and confined tools) and keeps the engine's
	// own scratch in /tmp (olivares_engine_tmp_t) apart from them. Set before snapshotPackageUpgradeWithSchema so
	// PostgreSQL pre-migration pg_dump writes its pg_service.conf under <data>/tool-tmp. Close, or a boot that
	// fails, puts back the root it replaced, so no child the process starts later makes its directory in a data
	// directory that may be going.
	releaseChildTemp := confine.UseChildTempRoot(filepath.Join(absOrSame(b.cfg.DataDir), "tool-tmp"))
	// A session's proxy keeps its sockets in the engine's runtime directory (/run/olivares under its unit); an engine
	// without one (the container image) keeps them in the data directory, never in /tmp: a session is shown its own
	// TMPDIR at /tmp, and its network helper must still find its proxy (egress.UseRuntimeRoot).
	releaseProxyRoot := sessionegress.UseRuntimeRoot(filepath.Join(absOrSame(b.cfg.DataDir), "tmp", "egress"))
	b.releaseChildTemp = func() { releaseProxyRoot(); releaseChildTemp() }
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK {
			b.releaseChildTemp()
		}
	})
	// Pre-migration snapshot runs here under boot's publication admission, strictly
	// before Open touches or migrates the store, once b.storeSchema is ready so
	// conditional reinstall requests (upgrade-snapshot.if-needed.*) can verify
	// read-only whether this binary actually has any migration to run.
	if b.cfg.ServeMode && !b.cfg.ReadOnly && b.cfg.upgradeSnapshotRequest != "" {
		if b.upgradeSnapshotPending, err = snapshotPackageUpgradeWithSchema(ctx, b.cfg.upgradeSnapshotRequest, b.cfg.DataDir, b.storeCfg, b.storeSchema); err != nil {
			return fmt.Errorf("package upgrade: pre-migration snapshot failed; no migrations applied: %w", err)
		}
	}
	// THE ADMISSION OPENS THE STORE with the audit signer bound to it and the
	// measurement of the custody this boot actually loaded.
	//
	// Only SignEvent is supplied here: the destination configuration was frozen when
	// the admission was taken, so there is no second Config for this call to name a
	// different destination with. Signing every audit event at write time is what makes
	// the ledger tamper-evident per event rather than only at the periodic checkpoints
	// (it closes the between-checkpoints tail-rewrite window); the same key signs the
	// checkpoints, and `audit verify --pubkey` checks them off-box (docs/SECURITY-HARDENING.md).
	b.st, err = b.restorePublication.Open(ctx, b.signer.SignEvent, b.custodyObserved, b.storeSchema)
	// THE ADMISSION IS RELEASED HERE, and not earlier or later.
	//
	// Not earlier, because everything above — key loading, minting, and the store's own
	// fenced publication decision — is what it protects. Not later, because the engine
	// this function returns keeps running, and a construction lock held by a serving
	// process would claim an exclusion over already-published stores that the ratified
	// contract explicitly does not promise. Client drain stays the operator's
	// prerequisite.
	if err == nil {
		b.rebindLocalCommunicationSealer()
	}
	b.restorePublication.Close()
	if err != nil {
		return classifyStoreOpenError(err)
	}
	// Retain the concrete pool drain before the residency/suspension wrappers.
	if q, ok := b.st.(interface{ QuiesceForSQLiteRestore(context.Context) error }); ok {
		b.storeQuiesce = q.QuiesceForSQLiteRestore
	}
	// The same for what clears the store's own files of an erased person's data: it acts on the
	// whole store, under no tenant.
	b.erasedSpace, _ = b.st.(store.ErasedSpaceReclaimer)
	if b.cfg.ApplyModuleProfile {
		// SYSTEM identifies an existing installation unless this Open created it.
		if !b.freshDirectoryInitialized {
			b.profile.existingInstallation, err = moduleInstallationExists(ctx, b.st)
			if err != nil {
				_ = b.st.Close()
				return fmt.Errorf("read the module installation state: %w", err)
			}
		} else {
			b.profile.existingInstallation = false
		}
		if !b.profile.existingInstallation {
			if err := b.preserveFreshModuleProfile(); err != nil {
				_ = b.st.Close()
				return err
			}
		}
	}

	// The composition census is read from the store as opened, before the
	// service guards below wrap it and hide its optional capabilities; so is the
	// auth partition's reader, which the store declared itself.
	b.census, _ = b.st.(store.CompositionCensus)
	if b.census != nil {
		if readiness := b.census.CompositionReadiness(); !readiness.Ready() {
			b.log.Warn("retirement: composition census is unready; account retirement is blocked", "cause", readiness.Cause())
		}
	}
	// A database quickstart provisioned in this start gets the tenant inventory now that
	// the engine has migrated it (the routine reads the core tables), before anything
	// lists tenants: retention, legal hold and audit checkpoints then cover every
	// tenant without the admin role. A refusal (managed PostgreSQL without a
	// superuser) is a warning; those jobs stay off and say so.
	if b.quickstartFresh != nil {
		if err := installTenantInventory(ctx, b.quickstartFresh.maintenance, b.quickstartFresh.spec); err != nil {
			b.log.Warn(tenantInventoryNotInstalled(err))
		}
	}
	b.declared = withAuthPartition(b.st, b.declared)
	// in a region-scoped deployment wrap the store with the deny-closed
	// residency guard, so every tenant-scoped unit of work for a tenant pinned to
	// another region is refused (store.ErrResidencyViolation) rather than silently
	// served an empty set. In single-region mode Guard returns st untouched (zero
	// overhead). System/Auth (including the leadership bootstrap below) pass through;
	// everything downstream (module data, authenticator, API) uses the wrapped store.
	if b.residencyReg.Enforces() {
		b.st = residency.Guard(b.st, b.residencyReg, b.log)
		b.log.Info("residency: region-scoped instance active — serving only this region's tenants, cross-region denied",
			"home_region", b.residencyReg.Home().String(), "known_regions", b.residencyReg.Known())
	}
	// Promotion recovery is custody, not service: it must be able to withdraw
	// credentials from a suspended local tenant, but it must retain this residency
	// guard and therefore cannot touch a tenant pinned to another region.
	b.sessionRuntimeRecoveryStore = b.st
	b.sessionRuntimeRecoveryData = api.NewModuleData(b.sessionRuntimeRecoveryStore)
	// wrap with the deny-closed service-withdrawal guard, so a tenant whose
	// org is suspended is not served by ANY path — REST, gRPC, or the in-process
	// background pumps, which all re-enter through View/Mutate. It is wrapped
	// OUTSIDE the residency guard on purpose: the innermost decorator's check runs
	// FIRST, so a cross-region request keeps reporting the precise residency
	// violation instead of being masked by "this instance has no org for you".
	// Always armed (any deployment can suspend a tenant); System/Auth pass through
	// so the operator can always restore, and a suspended tenant's users can still
	// authenticate and be told why they are refused.
	b.st = suspension.Guard(b.st, b.log)
	// Whether this store can enumerate every tenant: a job that must cover every
	// tenant and cannot is listed in server-info (jobsnotrunning.go).
	b.enumerable = estateEnumerable(ctx, b.st, b.log)
	b.notRunning = &jobsNotRunning{log: b.log}

	return nil
}

// classifyStoreOpenError maps permanent store boot refusals (schema-ahead,
// unrecognized schema version, and non-restartable store-guard refusals) to
// exitcode.Refused (15) so systemd does not restart-loop the service.
func classifyStoreOpenError(err error) error {
	err = fmt.Errorf("open store: %w", err)
	if errors.Is(err, coreengine.ErrCoreSchemaVersionAhead) || errors.Is(err, coreengine.ErrModuleSchemaVersionAhead) {
		// A newer release migrated this store: starting this binary again cannot open it,
		// and nothing was written to it.
		return exitcode.New(exitcode.Refused, fmt.Errorf("%w; this data was written by a newer version of Olivares AI "+
			"than this binary and is unchanged: install that version again, or restore the backup taken before the upgrade "+
			"(docs/UPGRADE-AND-ROLLBACK.md, section 5)", err))
	}
	if coreengine.IsGuardBootRefusal(err) && errors.Is(err, coreengine.ErrGuardManifestNoEdge) {
		err = fmt.Errorf("%w; another edition or version of Olivares AI wrote this store, or its guard records were changed: open it with the version that wrote it, or restore the last good backup", err)
	}
	if errors.Is(err, coreengine.ErrCoreSchemaVersionUnrecognized) || coreengine.IsGuardBootRefusal(err) {
		return exitcode.New(exitcode.Refused, err)
	}
	return err
}

// publishLicense resolves the commercial license and publishes it to the edition, before any
// phase that decides from it: the module binding reads the edition it boots with (the session
// cockpit's node listeners follow it), so it must find the engine's license already published.
// Registered first, the release of the edition resources on a failed boot covers what it
// publishes and everything bound after it. The successful engine inherits the same list.
func (b *bootState) publishLicense() error {
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK {
			_ = closeEditionResources(b.editionResources, b.st.Leader(), b.log)
			_ = b.scope.Close()
		}
	})
	// In-place edition: resolve the commercial license by precedence (explicit
	// --license > OLIVARES_LICENSE_PATH > OLIVARES_LICENSE > the data-dir default
	// file) and hold it in a LIVE, swappable holder so `license install` / the console
	// / a reload hot-apply a renewal with ZERO downtime, and an expiry degrades back
	// to the community edition — the only restart left is the binary swap
	// open→enterprise (the Grafana model). It never costs a user account: self-hosted
	// accounts are unlimited in every tier (B10). A configured-but-unreadable source fails
	// loudly (explicit operator intent); the absent data-dir default is just "none".
	licSrc, lerr := resolveLicense(b.cfg.LicenseFile, b.cfg.DataDir, osGetenv)
	if lerr != nil {
		_ = b.st.Close()
		if errors.Is(lerr, fs.ErrPermission) {
			return exitcode.New(exitcode.Refused, fmt.Errorf("resolve license: %w", lerr))
		}
		return fmt.Errorf("resolve license: %w", lerr)
	}
	// The holder verifies with the data directory's license trust keyring (the embedded key plus
	// <data-dir>/license-trust.json), the same keyring install, upgrade and reload use.
	b.licHolder = newDataDirLicenseHolder(b.cfg.DataDir, licSrc, time.Now, b.log)
	// Boot posture: WARN if the engine starts already expired/invalid (honest
	// degradation — the enterprise add-ons are off, but the engine never crashes,
	// never loses data and never caps user accounts).
	switch d := b.licHolder.display(); d.status {
	case "grace":
		b.log.Warn("license: the installed commercial license is past expiry but inside its grace window at boot — enterprise entitlements are maintained for now; renew before the grace ends (data and user accounts intact)", "licensee", d.licensee, "source", d.source.Kind)
	case "expired":
		b.log.Warn("license: the installed commercial license is EXPIRED at boot — running the community edition until renewed (data intact)", "licensee", d.licensee, "source", d.source.Kind)
	case "invalid":
		// The reason, not a guess at it: this line used to name the KEY unconditionally, and a
		// signed container this build cannot read verifies against the key perfectly well.
		b.log.Warn("license: the installed license could not be read — running the community edition",
			"reason", errText(d.reason), "source", d.source.Kind)
	case "valid", "perpetual":
		b.log.Info("license: commercial license loaded", "status", d.status, "licensee", d.licensee, "source", d.source.Kind)
	}

	// Seat seam (retained, display-only since B10). Self-hosted user accounts are
	// UNLIMITED in every tier: the community policy reports unlimited, no policy can
	// refuse an account (core/auth.enforceSeatCapTx is an unconditional no-op), and
	// no license state — valid, expired or absent — changes that. The wiring stays so
	// the enterprise overlay keeps its injection point and the console keeps its
	// (usage-only) figure. Set once here, before the server is built — race-free.
	// The overlay binds all license consumers here, from the same live holder. A
	// policy that owns process-scoped state ends it with this engine: it is closed
	// with the other edition resources, on Close or on a failed boot, so a command
	// that boots one engine after another in a process (dr drill) never has two
	// live at once. It goes first so it closes last: the other resources shut down
	// while the engine's license state is still published. The engine's scope, which
	// holds the license for the edition, ends after all of them (engine.Close). A build
	// that binds per engine takes the scope (scopedSeatPolicy); any other the holder.
	crl := crlViewFromDataDir(b.cfg.DataDir)
	b.scope.publish(b.licHolder, crl)
	if thisEdition.scopedSeatPolicy != nil {
		b.seats = thisEdition.scopedSeatPolicy(b.scope)
	} else {
		b.seats = thisEdition.seatPolicy(b.licHolder, crl)
	}
	b.scope.bind(b.seats)
	if c, ok := b.seats.(io.Closer); ok {
		b.editionResources = append([]io.Closer{c}, b.editionResources...)
	}
	return nil
}

// editionConfig is the configuration boot hands this engine's edition seams, with the
// engine's scope.
func (b *bootState) editionConfig() EditionConfig {
	config := editionConfigFrom(b.cfg, b.eng, b.dsn)
	config.Scope = b.scope
	return config
}

func (b *bootState) bindIdentityAndLeadership(ctx context.Context) (err error) {
	// Resolve this node's persistent identity once, before any promotion can
	// name its legacy provider profiles. Sources reuse it when they are bound
	// later. An unavailable identity keeps profiled launches deny-closed.
	b.executionEnvRef, err = resolveExecutionEnvironmentRef(b.cfg.DataDir, !b.cfg.ReadOnly || !b.storeIsRemote, osGetenv, b.log, true)
	if err != nil {
		_ = b.st.Close()
		return err
	}
	if b.set.sessions != nil {
		b.set.sessions.UseExecutionEnvironmentRef(b.executionEnvRef)
		b.set.sessions.GitAttribution = func(ctx context.Context, tenant model.TenantID, templateID string) (string, error) {
			var mode string
			err := b.st.View(ctx, tenant, func(sc store.Scope) error {
				var err error
				mode, err = sessions.ReadGitAttribution(ctx, sc, templateID)
				return err
			})
			return mode, err
		}
	}

	// Bind module data and the two private runtime credential issuers before the
	// first leadership acquisition. OnPromote must recover every durable runtime
	// handle before IsLeader becomes visible; wiring these after Leader.Run would
	// leave the initial leader with a post-promotion revocation window.
	b.data = api.NewModuleData(b.st)
	finData := finopsData{ModuleData: b.data, st: b.st}
	for _, m := range b.set.all {
		if dc, ok := m.(api.DataConsumer); ok {
			if b.set.finops != nil && m == b.set.finops {
				dc.UseData(finData)
				continue
			}
			dc.UseData(b.data)
		}
	}
	// The stored compliance records (the legal holds the hold gates read, the erasure
	// replay of a restore) read through the same handle, in every build; the licensed
	// build's compliance module reads the autonomy an agent's stored orchestration
	// schedules declare through it as well (compliance_autonomy.go).
	b.set.complianceRecords.UseData(b.data)
	b.set.complianceSet.useData(b.data) //nolint:staticcheck // QF1008: names the compliance set it binds, as complianceRecords and knowledgeGuard beside it
	b.set.complianceRecords.UseErasedSpace(b.erasedSpace)
	b.set.complianceSet.useErasedSpace(b.erasedSpace) //nolint:staticcheck // QF1008: as useData above
	// Bind the inventory's durable sweep scope alongside UseData, and
	// well before rt.Start — the module reads it only inside a sweep, and Start is
	// what begins the ticker that calls one.
	//
	// It is given the COMPOSED store (residency- and suspension-wrapped, above),
	// so the adapter's own enumeration and every tenant turn it leads to pass
	// through the same guards as the rest of the engine. Without this binding the
	// sweep refuses explicitly and says so; it does NOT fall back to the tenants
	// this process happened to observe, and it does not make Start fail — failing
	// Start would unsubscribe C1 ingestion too (core/runtime/lifecycle.go:124-126),
	// which would turn "freshness cannot advance" into "nothing is discovered".
	b.set.bindInventorySweep(b.st, b.residencyReg)
	b.authr = auth.NewAuthenticator(b.st, nil)
	b.set.bindAuthenticator(b.authr)
	bindReportPeople(b)
	b.authr.SetTrustedLoginProxies(*b.loginProxies)
	// the TOTP seed sealer. A key failure leaves the factor unwired:
	// enrolment refuses (503 totp_unavailable) and a stored factor's challenges
	// fail closed — loud, never a boot abort, and never a cleartext seed.
	b.totpSealerPresent = false
	if sealer, serr := newTOTPSeedSealer(b.cfg.DataDir, osGetenv); serr != nil {
		b.sealerUnavailable("totp: seed sealer unavailable; TOTP enrolment and verification are disabled until fixed", serr)
	} else {
		b.totpSealerPresent = true
		b.authr.WithTOTPSeedSealer(sealer)
		if !b.cfg.ReadOnly {
			if rerr := b.authr.ReconcileTOTPSeedHints(ctx); rerr != nil {
				b.log.Error("totp: failed to reconcile legacy seed display hints", "err", rerr)
			}
		}
	}
	// The guards above hide the store's census, so the authenticator is handed
	// the one read at open for the retirement's absence proof.
	if b.census != nil {
		b.authr.UseCompositionCensus(b.census)
		// An outside store the edition declares by presence is looked for where it lives.
		b.authr.UseOutsidePresence(outsidePresenceProbe(b.cfg.DataDir, store.Engine(b.cfg.Engine), b.census))
		// The composition asks the same answer, through the set its API is composed from.
		b.set.outsideStorePresence = b.authr.OutsideStorePresence
	}
	// One standing port for every fenced writer: routes read it from their
	// module context, and modules that write outside a request receive it here,
	// before Start.
	b.standing = &standingPort{reader: b.authr}
	for _, m := range b.set.all {
		if sc, ok := m.(auth.StandingConsumer); ok {
			sc.UseStanding(b.standing)
		}
	}
	// The retirement pump: an offboard in this process wakes it, and it is
	// started below, once boot cannot fail, on the active writer only.
	b.retirement = newRetirementPump(b.authr, b.declared, b.reg, b.log)
	b.authr.SetRetirementWaker(b.retirement.wake)
	if b.set.sessions != nil {
		b.set.sessionDependencies.RecoveryData = b.sessionRuntimeRecoveryData
		recoveryAuthr := auth.NewAuthenticator(b.sessionRuntimeRecoveryStore, nil)
		b.set.sessionDependencies.RecoveryWorkSessionCreds, b.set.sessionDependencies.RecoveryCommunicationSessionCreds = sessionWorkCredentialSource{authenticator: recoveryAuthr}, sessionCommunicationCredentialSource{authenticator: recoveryAuthr}
		b.set.sessionDependencies.OrchestrationScopes = sessionOrchestrationWorkScope{st: b.st, module: b.set.sessions}
		b.set.sessionDependencies.WorkSessionCreds = sessionWorkCredentialSource{authenticator: b.authr, module: b.set.sessions}
		b.set.sessionDependencies.CommunicationSessionCreds = sessionCommunicationCredentialSource{authenticator: b.authr}
		b.adoptLocalCommunicationCustody(ctx)
		if err := b.composeCommunication(ctx); err != nil {
			return err
		}
		b.warnCommunicationNotRequested()
	}
	// Only serve owns session runtimes. An offline command booted against the
	// same SQLite file holds no runtime handle, so recovering there would mark
	// every session the running engine still drives as stopped and revoke its
	// credentials while the process keeps running (always-leader SQLite promotes
	// every process that opens the file).
	listSessionOrgs := func(ctx context.Context) ([]model.Org, error) {
		var orgs []model.Org
		err := b.st.System(ctx, func(sys store.SystemScope) error {
			var err error
			orgs, err = sys.ListOrgs(ctx)
			return err
		})
		return orgs, err
	}
	recoverSessionRuntimeCredentials := func(ctx context.Context) error {
		if !b.cfg.ServeMode {
			return nil
		}
		return recoverSessionRuntimeCredentialsForPromotion(ctx, listSessionOrgs, b.residencyReg, b.set.sessions)
	}
	// Build the Cedar reactivation barrier before registering OnPromote. The callback
	// runs before IsLeader becomes visible, including each later HA promotion; doing
	// this only after the first Run would let a promoted standby enforce its stale
	// in-memory G while durable authority has already reached G+1 elsewhere.
	pdpListOrgs := b.cfg.pdpListOrgs
	if pdpListOrgs == nil {
		pdpListOrgs = func(ctx context.Context, st store.Store) ([]model.Org, error) {
			var orgs []model.Org
			err := st.System(ctx, func(sys store.SystemScope) error {
				var listErr error
				orgs, listErr = pdpVisibleTenantInventory(ctx, sys, b.log)
				return listErr
			})
			return orgs, err
		}
	}
	pdpReload := b.cfg.pdpReload
	if pdpReload == nil {
		pdpReload = b.set.gov.ReloadActivePDP
	}
	reactivatePDPForPromotion := func(ctx context.Context) error {
		if !b.cfg.ServeMode {
			return nil
		}
		return reloadPDPForPromotion(ctx, func(ctx context.Context) ([]model.Org, error) {
			return pdpListOrgs(ctx, b.st)
		}, pdpReload, b.log)
	}

	// K1 durable work ports are composed only after the store exists and its
	// residency and suspension wrappers are installed. Sessions receives narrow adapters,
	// never another module's concrete implementation.
	if b.set.sessions != nil {
		b.set.sessionDependencies.WorkIdentity = workIdentityResolver{
			st: b.st, sessions: b.set.sessions, agentLifecycle: b.set.gov,
		}
		b.set.sessionDependencies.ProtocolLocalResourceResolver = protocolLocalResourceResolver{
			store: b.st, channels: protocolChannelReader(b.set.sessions),
		}
		b.set.sessionDependencies.WorkContent = workContentGuard{}
		b.set.sessionDependencies.WorkEventSink = b.running.newWorkEventSink()
	}
	// Login-enforcement capability (R5). Classified from the host selection and this
	// artifact's compiled capability before the election, so promotion and the later
	// policy assertion share one decision. An absent artifact reconciles against the
	// stored observation and the configured demand in a single read-only snapshot.
	b.loginCap = newLoginCapabilityBoot(osGetenv, b.cfg.Version)
	if err := b.loginCap.observeFollower(ctx, b.st); err != nil {
		_ = b.st.Close()
		return fmt.Errorf("login enforcement: capability snapshot: %w", err)
	}
	if b.loginCap.signInAdministratorsOnly() {
		b.log.Warn(loginPostureAdministratorsOnlyWarning)
	}

	// Active-passive HA leadership. EnsureSystemTenant is the write-side
	// bootstrap only the ACTIVE writer performs, so register it as the elector's
	// OnPromote and let Run drive it: on the leader Run fires it synchronously before
	// returning; a standby skips it (the shared Postgres already holds the provisioned
	// system tenant) and follows, ready to run it the instant it is promoted. On
	// SQLite/single-node the always-leader elector fires it once — identical to the
	// unconditional call this replaces. Run also ARMS the write-gate, so from here a
	// standby's writes (and its background loops') fail closed with ErrNotLeader.
	//
	// Stage-2 (HA leader-ROUTING layout): when the operator deploys the
	// Patroni-style split it mounts a pod identity + a narrowly-scoped
	// ServiceAccount and sets OLIVARES_HA_LEADER_LABEL, so this node publishes its
	// role as a pod label the leader Service selects on. The label is DISCOVERY
	// only; the advisory lock below stays the sole write authority. Parsed BEFORE
	// the election so a misconfigured HA pod fails loudly at boot instead of
	// serving unroutable.
	haCfg, haErr := loadHALeaderConfig(osGetenv)
	b.haCfg = haCfg
	if haErr != nil {
		_ = b.st.Close()
		return fmt.Errorf("ha leader-routing config: %w", haErr)
	}
	// Only the serving boot is refused: `audit` and `dr` boot the same engine, and a
	// serve-only switch left in a pod's environment must not block them.
	if b.cfg.ServeMode {
		if err := haLeaderRoutingEdition(b.haCfg); err != nil {
			_ = b.st.Close()
			return err
		}
	}

	if b.haCfg.PublishLabel {
		b.haPublisher, haErr = newHALeaderPublisher(b.haCfg, b.log)
		if haErr != nil {
			_ = b.st.Close()
			return fmt.Errorf("ha leader-label publisher: %w", haErr)
		}
		// Publish STANDBY before the election. A pod object outlives its container:
		// after a crash-restart this pod may still carry the `leader` label of its
		// previous incarnation, and the leader Service would route writes to a node
		// that no longer holds the lock (they would fail closed, but the outage would
		// be silent). Refusing to boot when this cannot be published is deliberate:
		// an HA pod that cannot manage its own label is not safe to route to.
		if err := b.haPublisher.publishRole(ctx, haRoleStandby); err != nil {
			_ = b.st.Close()
			return fmt.Errorf("ha: could not publish the initial standby role label (a stale leader label from a previous incarnation would misroute traffic): %w", err)
		}
	}
	// The edition resources' release on a failed boot is registered by publishLicense, which
	// owns the first of them.
	if b.cfg.ServeMode && thisEdition.promotionRecovery != nil {
		recovery, err := thisEdition.promotionRecovery(ctx,
			b.editionConfig(), b.set.all, b.st, b.log)
		if recovery != nil {
			b.editionRecovery = &ownedEditionRecovery{recovery: recovery}
			b.editionResources = append(b.editionResources, b.editionRecovery)
		}
		if err != nil {
			_ = b.st.Close()
			return fmt.Errorf("construct edition promotion recovery: %w", err)
		}
	}
	// The naming of legacy provider profiles outlives a promotion, so it runs on a
	// context the engine owns: Close cancels it, as does a boot that fails.
	b.legacyAdopt = newEngineLoop("the naming of legacy provider profiles")
	adoptCtx := b.legacyAdopt.ctx
	promote := func(ctx context.Context) error {
		if err := b.st.System(ctx, func(sys store.SystemScope) error {
			if _, e := sys.EnsureSystemTenant(ctx); e != nil {
				return e
			}
			// FASE X /: back-fill the default workspace for tenants provisioned
			// before in the same write-side bootstrap only the active writer
			// runs. New tenants get theirs in CreateOrg; this is idempotent, so a
			// standby that is later promoted re-runs it harmlessly.
			return sys.EnsureDefaultWorkspaces(ctx)
		}); err != nil {
			return err
		}
		// The capability record belongs to its own AuthMutate, after the system
		// bootstrap has committed: it takes the store's capability lock first, which
		// must precede every directory, user-authority and audit lock. A refusal here
		// refuses the promotion; it never closes the store, because a later promotion
		// of a running follower must leave the node serving as a follower. An offline boot
		// that leaves the ledgers as they are signs nobody in, so it records no start with
		// login enforcement off.
		if !b.cfg.DRVerify || b.loginCap.state != auth.LoginComponentDisabledByOperator {
			if err := b.loginCap.recordAtPromotion(ctx, b.st); err != nil {
				return err
			}
		}
		// A build without single sign-on keeps no session its identity provider can no
		// longer end, including sessions minted by a Business leader while this node was a
		// standby before a rolling downgrade (editionPorts.withoutSingleSignOn). Running
		// here guarantees revocation finishes before IsLeader becomes visible.
		if thisEdition.withoutSingleSignOn != nil && b.cfg.ServeMode && !b.cfg.ReadOnly {
			if err := thisEdition.withoutSingleSignOn(ctx, b.authr, b.log); err != nil {
				return fmt.Errorf("single sign-on sessions: %w", err)
			}
		}
		b.proveCommunicationStore(ctx)
		if err := recoverSessionRuntimeCredentials(ctx); err != nil {
			return err
		}
		if b.cfg.ServeMode && !b.cfg.ReadOnly && b.set.sessions != nil {
			// Off the promotion path: it waits for leadership to be visible, which
			// only happens after this hook returns, and at the first promotion for the
			// boot to end: the folders of the homes this server made are bound after it,
			// and without them a profile's own home reads as the server's data.
			writer := func() bool { return b.booted.Load() && b.st.Leader().IsLeader() }
			b.legacyAdopt.track(startLegacyProfileAdoption(adoptCtx, listSessionOrgs, b.residencyReg, b.set.sessions, writer, b.log))
		}
		if err := reactivatePDPForPromotion(ctx); err != nil {
			return fmt.Errorf("pdp: cannot establish a complete tenant inventory for authored Cedar reactivation: %w", err)
		}
		if b.cfg.ServeMode && b.set.sessions != nil {
			// Initial election precedes module composition and Start, which owns
			// the first recovery. Later promotions re-arm waits created while this
			// node was a standby, using the same best-effort inventory and workers.
			for _, status := range b.rt.Status() {
				if status.Type == sdk.TypeModule && status.Name == sessions.Name && status.Status == runtime.StatusRunning {
					b.set.sessions.RecoverWaitingLaunchesForAllTenants(ctx)
					break
				}
			}
		}
		// Stage-2: the leader label is NOT published from here. This callback
		// runs while the elector is still `promoting` — leadership is not yet
		// established (the fencing epoch has not been bumped and IsLeader is still
		// false), so advertising the label here could route client traffic to a pod
		// whose promotion later fails. The resync loop publishes it the moment
		// IsLeader() flips, which is the same predicate the request gates use.
		if b.editionRecovery != nil {
			if err := b.editionRecovery.Recover(ctx); err != nil {
				return fmt.Errorf("edition promotion recovery: %w", err)
			}
		}
		return nil
	}
	if b.cfg.pdpPromotionRegistered != nil {
		b.cfg.pdpPromotionRegistered(promote)
	}
	b.st.Leader().OnPromote(promote)
	if err := b.st.Leader().Run(ctx); err != nil {
		_ = b.st.Close()
		return fmt.Errorf("leader election / provision system tenant: %w", err)
	}
	// The resync loop that converges the label onto live leadership is started at the
	// very END of boot (just before the engine is returned), so no failure path
	// between here and there leaks a goroutine that keeps patching the pod of an
	// engine that never came up.
	// E2: compatibility TOFU is allowed only after the enterprise tool-pin
	// store durably appends its HIGH auto-pin event. The community build binds
	// nothing; the enterprise overlay attaches this store-backed recorder before
	// any MCP resource server can accept traffic.
	if thisEdition.bindToolPinAudit != nil {
		thisEdition.bindToolPinAudit(b.set.pinVerifier, b.st, b.log)
	}
	// rebuild pins/drifts from the tenant-scoped table and write through
	// from here on — a restart no longer clears pins, so compatibility TOFU can
	// no longer re-legitimate a rug-pull across restarts. Community binds
	// nothing (nil verifier).
	if thisEdition.bindToolPinPersistence != nil {
		thisEdition.bindToolPinPersistence(ctx, b.set.pinVerifier, b.st, b.log)
	}
	// arm the bridge's inject gate now that leadership exists. Remote
	// events reach local subscribers ONLY on the active node — one predicate at
	// the bus boundary instead of a standby-side-effect patch in every module
	// (duplicate notifications, derived findings, ErrNotLeader per event). The
	// gate is advisory (the elector's 2s tick, not a fence); the eventing
	// capture dedupe absorbs the failover-overlap double inject. Subscribers do
	// not exist until rt.Start below, so the unarmed window cannot deliver.
	//
	// The events that the enterprise durable bus keeps in JetStream are not gated
	// here. Its consumer starts in finish, once the subscribers exist.
	if b.gatedBus != nil {
		b.gatedBus.SetInjectGate(b.st.Leader().Active)
	}
	// liveingest's observed-ref derivation is leader-gated for the same
	// reason — a stateless republisher has no store write to fence it, and the
	// leader already sees every node's edges over the bridge (exactly-once
	// derivation cluster-wide). Single-node (always-leader elector) unchanged.
	b.set.live.UseLeadership(b.st.Leader().Active)

	// Honest posture (R2): without a dedicated BYPASSRLS admin pool, authoritative
	// cross-tenant ceremonies on a properly secured Postgres app role fail with
	// ErrEnumerationNotAuthoritative. Explicit best-effort visible reads may still
	// be partial; neither outcome is silently treated as a complete org list.
	// SQLite needs no admin pool (no roles).
	if b.eng == store.EnginePostgres && b.cfg.AdminDSN == "" {
		b.log.Warn("no --admin-dsn configured: authoritative cross-tenant ceremonies fail closed with ErrEnumerationNotAuthoritative; explicitly best-effort visible reads may be partial; provision a NOSUPERUSER BYPASSRLS admin role (deploy/postgres/01-app-role.sql) and set --admin-dsn for full coverage")
	}

	return nil
}

func (b *bootState) bindServices(ctx context.Context) (err error) {
	// Module data was bound before leader election so session credential recovery
	// participates in the promotion barrier. The remaining late-bound consumers
	// below reuse that same accessor before the runtime starts.
	// late-bind the same tenant-scoped data handle into the knowledge retrieval
	// guard, which was constructed in buildModules before the store existed (the
	// approval-bridge late-binding pattern). It resolves agent→identity→groups/
	// clearance/region from the governed identity plane on each retrieval.
	b.set.bindData(b.data, b.st, b.set.knowledgeStatus, b.set.resolver())
	// late-bind the raw store into the account eraser — it needs the AUTH
	// partition (Store.AuthMutate), which no tenant-scoped data handle can reach —
	// and the engine's authenticator, whose offboard wakes the retirement pump.
	if b.set.accountEraser != nil {
		b.set.accountEraser.use(b.st, b.authr)
	}
	// A restore left the marker: the erasures its backup predates run again
	// before anything serves the restored estate (cmd_dr.go replayErasures).
	if !b.cfg.NoIngest && !b.cfg.ReadOnly {
		if err := replayErasures(ctx, b.set.complianceRecords, b.cfg.DataDir, func(line string) { b.log.Info(line) }); err != nil {
			return err
		}
	}
	// late-bind the same data handle into the Business policy truth-loop seams,
	// both constructed in buildModules before the store existed. Until bound, the
	// distributor is deny-closed (publish reports enqueue-failed, never
	// "distributed") and the observed provider reports "could not be read".
	if b.set.policyBind != nil {
		b.set.policyBind(b.data)
	}

	// C: serving processes establish every tenant's active Cedar PDP inside
	// OnPromote, before leadership becomes visible. That barrier is deliberately not
	// repeated here after Run: doing so would reload twice at initial boot and would
	// still miss later HA promotions. Inventory and each tenant reload run in separate
	// transactions inside reloadPDPForPromotion, preserving SQLite's single-connection
	// deadlock avoidance.

	// The governance module's ABAC evaluator restricts the built-in RBAC further
	// (AND, never widens; nil-safe). It shares its data handle via UseData above. The
	// SAME composed evaluator is captured for the hooks PEP, which consults it as a
	// deny-overlay for a tool-call (one source of policy truth, never a second copy).
	b.policyEval = b.set.gov.Evaluator()
	// the MAIN request authorizer additionally consults the per-tenant SCOPED-GRANT
	// engine (Cedar) BESIDE the deny-overlay, so authorization is no longer flat RBAC ∩
	// deny: a permit GRANTS within the scope tree, a forbid still RESTRICTS, default-
	// deny stands. RequestEvaluator() is the deny-overlay WITHOUT the authored policy (the
	// scoped seam evaluates that policy once — grants and forbids together). A tenant with
	// no authored grants makes the scoped engine abstain before any store read.
	b.authz = auth.NewAuthorizer(b.set.gov.RequestEvaluator(), auth.WithScopedGrants(b.set.gov.ScopedGrants()))
	// How many people could approve something is a count of those who hold its permission.
	approvers := auth.Approvers{Authenticator: b.authr, Authorizer: b.authz, Permission: governance.PermissionApprove}
	b.set.gov.UseApprovalCapacity(approvers.Count)
	b.set.gov.UseOtherApprovers(approvers.Besides)
	b.set.gov.UseAdminGrantCreated(b.authr.EndWaysInForGrantSubjects)
	b.set.gov.UseAdminPolicyPublished(b.authr.EndWaysInRaisedByPolicy)
	b.set.inferenceProxy.bindApprovers(approvers)
	b.set.bindApprovers(approvers, b.set.gov)
	// A person confined to a department sees the organization's folders a live grant names
	// to them or to their department, and no other (core/store workspace_confined_reads.go).
	api.UseConfinedFolderGrants(governance.ConfinedFolderGrants)
	if b.set.sessions != nil {
		// A folder a stored grant names is reached below an administrator only through a
		// grant, in every license state of the server (stored restrictions remain in force).
		b.set.sessions.UseFolderGuard(b.set.gov)
		// A folder listing names the person who owns each personal folder, and lists another
		// person's «My files» to an administrator of folders only once that person left. A
		// commit (Ship, the Git pane) takes the person's name and email from the same accounts.
		b.set.sessions.UseOwnerNames(folderOwnerNames(b.st))
		b.set.sessions.UsePeopleWhoLeft(b.authr.PeopleWhoLeft)
		b.set.sessions.UseActorRoles(folderActorRoles(b.st))
		b.set.sessionDependencies.WorkspaceSnapshotAuthority = workspaceSnapshotAuthority{data: b.st, principals: b.authr, authz: b.authz, scopes: b.set.snapshotScope(), sessions: b.set.sessions}.Check
	}
	if err := b.bindSkills(); err != nil {
		return err
	}
	b.setupTok = secure.NewSetupToken(filepath.Join(b.cfg.DataDir, "setup.token"))

	if b.set.sessions != nil {
		b.set.sessionDependencies.CommunicationAuthority = sessions.NewCommunicationRequestAuthority(b.authr, b.authz)
		b.set.sessionDependencies.WorkAuthorizer = b.authz
		b.set.sessionDependencies.LauncherStanding = b.authr
		// A running session keeps its folder only while its person does: a grant or a policy
		// that changed asks the live sessions at once, and so does a role, a membership, a
		// group or a department (storeCfg.DirectoryChanged).
		b.set.gov.UseFolderRightsChanged(func(ctx context.Context, tenant model.TenantID) {
			b.set.sessions.StopForLostFolders(ctx, tenant)
		})
		wireSessionSecretGrants(b.set.gov, b.set.sessions, b.set.sessionDependencies, b.authr, b.authz, func() *auth.SecretStore { return b.secretStore })
		wireLeaverToReplace(b.authr, b.set.sessions, b.set.gov)
		b.set.sessionDependencies.QueuedCredentialCapture = b.authr.BindQueuedCredential
		b.set.sessionDependencies.QueuedLaunchAuthorization = func(ctx context.Context, tenant model.TenantID, credential auth.QueuedCredential, runID string, workspace model.ID) (auth.Principal, error) {
			return authorizeQueuedSessionLaunch(ctx, b.authr, b.authz, tenant, credential, runID, workspace)
		}
		// P2/W3: the managed Stop's composition ports. The resolver reconstructs a
		// caller's evidence from its credential reference, the authorizer is the same
		// composed request authorizer that gates live routes, and the elector is the
		// store's own durable leader fence. No private route calls StopManagedRun yet
		// (W4); binding the ports makes the module's own admission answerable.
		b.set.sessionDependencies.ManagedStopAuthority = sessions.NewManagedStopAuthority(b.authr, b.authz, b.st.Leader())
		// K3: recurring session schedules run only on the active cluster leader under
		// Engineer or higher, re-verifying the owner's live standing and reconstructing
		// their principal at base assurance (AAL1, never escalating to AAL3 or admin).
		b.set.sessionDependencies.ScheduleLeader = b.st.Leader()
		b.set.sessionDependencies.ScheduleEdition = scheduleLiveEdition
		b.set.sessionDependencies.ScheduleRules = sessionScheduleRules(b)
		b.set.sessionDependencies.BridgeEdition = scheduleLiveEdition
		if host, herr := os.Hostname(); herr == nil && strings.TrimSpace(host) != "" {
			b.set.sessionDependencies.ScheduleNodeID = strings.TrimSpace(host)
		}
		b.set.sessionDependencies.ScheduleOwnerResolver = func(ctx context.Context, tenant model.TenantID, ownerUserID model.ID) (auth.Principal, bool, error) {
			standings, serr := b.standing.Standing(ctx, tenant, []model.ID{ownerUserID})
			if serr != nil {
				return auth.Principal{}, false, serr
			}
			st, ok := standings[ownerUserID]
			if !ok || !st.Exists || !st.Member || st.Refusal() != nil || st.Retirement == model.RetirementRetired {
				return auth.Principal{}, false, nil
			}
			people, perr := b.authr.TenantPeople(ctx, tenant, auth.AAL1)
			if perr != nil {
				return auth.Principal{}, false, perr
			}
			for _, person := range people {
				if person.Principal.UserID == ownerUserID {
					return person.Principal, true, nil
				}
			}
			return auth.Principal{}, false, nil
		}
	}
	// CM-10: a workflow run binds to the exact credential that starts it, and its
	// reauthorization binds the successor, through the serving Authenticator. The
	// binding is resolved at each communication effect by the pair bound above;
	// orchestration only keeps the opaque handle.
	if b.set.orchestration != nil {
		b.set.orchestration.UseWorkflowCredentialBinder(b.authr)
	}
	// J10-S3: each publication effect rebuilds its caller from the exact
	// credential through the serving Authenticator and is authorized by the
	// same composed Authorizer that gates live routes. Unbound is deny-closed.
	if b.set.gitpublish != nil {
		b.set.gitpublish.UseAuthority(b.authr, b.authz)
	}
	// Unit G: late-bind the deployment's DURABLE disposition for the egress
	// destination control. Without it an absent policy permits on every deployment,
	// including a brand-new one that has nothing to grandfather — which is allow-all
	// with no expiry in the module whose thesis is governing egress. The engine
	// classified this deployment once, before it created eventing's tables; this is
	// where the module gets to read the answer.
	//
	// A store that does not expose the capability is a BOOT FAILURE and not a warning.
	// The alternative is the failure this campaign has already shipped: a control that
	// is present in the code, absent from the binary's behavior, and indistinguishable
	// from a working one until somebody audits it.
	if err := b.bindEventing(ctx); err != nil {
		return err
	}

	// the managed SSO config service. It backs the console SSO endpoints
	// and resolves the live federation provider from a store-backed, SEALED config —
	// so SSO is configurable from the console, not env-only. Since the
	// single-IdP provider BUILDER is OPEN-CORE (newFederationBuilder is non-nil in
	// BOTH builds), so the base AGPL build does real single-IdP login; the
	// env-configured provider is the FALLBACK used only when no managed config row
	// exists. The reserved MULTI-IdP capability (the federationMultiIDP port) is nil in the
	// base build — that nil is what enforces the single-IdP cap (a second active IdP
	// returns multi_idp_requires_enterprise) and limits Resolve to the global config.
	// A sealer failure leaves the service without a sealer: config WRITES fail closed
	// (never cleartext), reads/login still work — loud, never a boot abort, never a
	// cleartext downgrade.
	var fedSealer auth.FederationSealer
	b.federationSealerPresent = false
	if sealer, serr := newFederationSealer(b.cfg.DataDir, osGetenv); serr != nil {
		b.sealerUnavailable("federation: SSO secret sealer unavailable; SSO config writes are disabled until fixed", serr)
	} else {
		fedSealer = sealer
		b.federationSealerPresent = true
	}
	b.fedSvc = auth.NewFederationService(b.st, fedSealer, newFederationBuilder(), newFederation(osGetenv, b.log), thisEdition.federationMultiIDP.get())
	// U8: converge the derived home-realm domain index (federation_domain_claims) from the
	// authoritative ClaimedDomains on every config, so an UPGRADED deployment's existing domains
	// route via the indexed path and any legacy cross-config duplicate is quarantined (deny-closed
	// to the global IdP) instead of mis-routing. Idempotent + collision-safe; loud on failure but
	// never a boot abort — a lagging index only degrades home-realm routing to the global fallback.
	// late-bind the SSO posture the identity console reports at
	// /v1/m/identity/sso. It happens HERE because the federation service needs the
	// store and the config sealer, so it does not exist when buildModules runs.
	if b.set.identityConsole != nil {
		b.set.identityConsole.UseSsoPosture(fedSsoPosture{svc: b.fedSvc})
	}
	if err := b.fedSvc.ReconcileDomainClaims(ctx); errors.Is(err, store.ErrNotLeader) {
		// A standby never writes: the active writer converges the index at its own boot,
		// and a `dr backup` run beside a serving node is always a standby.
		b.log.Info("federation: home-realm domain index not reconciled; this node is a standby and the active writer owns it")
	} else if err != nil {
		b.log.Error("federation: home-realm domain index reconcile failed; home-realm routing degraded to the global IdP until fixed", "err", err)
	}
	if !b.cfg.ReadOnly && b.federationSealerPresent {
		if rerr := b.fedSvc.ReconcileSecretHints(ctx); rerr != nil {
			b.log.Error("federation: failed to reconcile legacy SSO secret display hints", "err", rerr)
		}
	}

	// the runtime secret store + reference resolver. The sealer seals stored
	// secret values at rest under an engine-held key (distinct custody from SSO and
	// eventing). A sealer failure leaves the store read-only (writes fail closed and
	// `store:` references cannot resolve) — loud, never a boot abort, never a
	// cleartext downgrade. The resolver turns a `<scheme>:<locator>` config reference
	// into a live value at Open across every secret-bearing config path (sources,
	// roster, knowledge, notify, claude-agents); env/file/store are built in, the
	// external backends (vault + cloud secret managers) come from the secretref
	// readers for whichever the environment configures.
	//
	// The key must be the one the store is sealed under (its recorded check value,
	// or, on a store made before that existed, a key that opens a stored secret).
	// Another key never gets a sealer: `serve` does not start, and any other command
	// runs with the store closed, so nothing is sealed under it.
	var secretSealer auth.SecretSealer
	b.secretStoreSealerPresent = false
	sealer, serr := newSecretSealer(b.cfg.DataDir, osGetenv)
	if serr == nil {
		// The first check value comes with an entry: an offline boot that leaves the ledgers as
		// they are only compares, and the next start records it.
		record := !b.cfg.ReadOnly && !b.cfg.DRVerify
		serr = confirmSecretStoreKey(ctx, b.st, sealer, record, b.cfg.DataDir, osGetenv)
		if serr != nil && b.cfg.ServeMode && errors.Is(serr, auth.ErrSecretStoreKeyMismatch) {
			return serr
		}
	}
	if serr != nil {
		b.sealerUnavailable("secret-store: sealer unavailable; secret writes and store: references are disabled until fixed", serr)
	} else {
		secretSealer = sealer
		b.secretSealer = sealer
		b.secretStoreSealerPresent = true
	}
	b.secretStore = auth.NewSecretStore(b.st, secretSealer)
	if lost := lostSealerKey(filepath.Join(b.cfg.DataDir, secretStoreKeyFile)); lost != nil && secretSealer == nil {
		// Every refusal for want of the sealer says why: the key is lost, or only the service has it.
		b.secretStore.UseLostKey(lost)
	}
	if !b.cfg.ReadOnly && b.secretStoreSealerPresent {
		if rerr := b.secretStore.ReconcileSecretHints(ctx); rerr != nil {
			b.log.Error("secret-store: failed to reconcile legacy secret display hints", "err", rerr)
		}
	}
	// Only the offline boot of a DR command or of a key transition leaves its secret reads
	// unrecorded: it needs the end of the ledger where it was, and a record would move it
	// (DRVerify). Every other boot, the read-only ones (the CLI's reports, listings and status
	// commands, the upgrade's folder precheck) included, records each secret it reads, as an
	// auditor expects.
	if !b.cfg.DRVerify {
		b.secretStore.RecordUsesWhen(secretUsesRecorded)
	}
	b.set.bindDeployStore(b.secretStore, b.st)
	b.set.bindSecrets(b)
	b.set.bindWorkspaceSources(b.authr, b.set.resolver(), b.authz, b.secretStore, b.st)
	b.secretResolver = newSecretResolver(b.secretStore, osGetenv, b.log)
	if err := bindManagedSCIMModules(b.set.all, b.st, b.authr, b.secretStore, b.authz); err != nil {
		return err
	}

	// One deployment settings writer for the edition, the activation routes and the
	// module selection. It reads which modules hold data, so an add-on that is
	// disabled keeps those of its modules selected (productSettings.write).
	b.settings = newProductSettings(b.st, b.cfg.DataDir)
	b.dataDirectory = newDataDirectoryWatch(b.settings, b.st.Leader(), b.set.sessions, b.log)
	// A saved address applies on restart; bootstrap flags and environment retain
	// their published override precedence, including an explicit empty flag.
	if b.cfg.PublicAddrSource == publicAddrUnset {
		exposure, err := b.authr.ConsoleExposure(ctx)
		if err != nil {
			return fmt.Errorf("read console exposure: %w", err)
		}
		if exposure.PublicURL != "" {
			b.cfg.PublicAddr, err = webaddr.Parse("public_url", exposure.PublicURL)
			if err != nil {
				return err
			}
			b.cfg.PublicAddrSource = publicAddrStored
			b.webAuthn, err = resolveWebAuthnRP(b.cfg.PublicAddr, b.cfg.PublicAddrSource, osGetenv)
			if err != nil {
				return err
			}
		}
	}
	if b.set.sessions != nil {
		b.set.sessions.SetIdleAutoStopPolicy(b.settings.sessionIdleWindow)
	}
	b.settings.used = func(ctx context.Context) ([]string, error) { return usedModules(ctx, b.st, b.census) }
	b.tracingSettings = newTracingSettingsService(b.settings, b.tracer, b.cfg.Version)
	b.hostMetrics = newHostMetrics(b.cfg.DataDir, b.log)
	b.hostMetrics.WriteWhen(b.st.Leader().Active)
	// The stored tracing choice is the serving engine's: a boot that starts no runtime keeps
	// export off (buildRuntime).
	if !b.cfg.NoIngest {
		if err := b.tracingSettings.applyStored(ctx); err != nil {
			// An unreadable optional tracing choice must not stop the core or enable export.
			disabled := obstrace.FromEnv(b.cfg.Version)
			disabled.Enabled = false
			off, _ := obstrace.New(ctx, disabled)
			swapCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = b.tracer.Replace(swapCtx, off)
			cancel()
			b.log.Warn("tracing settings could not be applied; export is disabled")
		}
		// Said here and not where the exporter is built: only now are the stored choice and the
		// license known.
		switch {
		case b.tracer.Enabled():
			b.log.Info("observability: W3C Trace Context + OTLP export enabled (OBS-03)")
		case b.tracer.Withheld():
			b.log.Warn("observability: a trace collector is configured and nothing is sent to it: sending traces and metrics to an external collector is part of Olivares AI Business")
		}
	}

	// Live edition ports are bound only after the real Store, sessions data and
	// request authorizer and secret resolver exist, before api.New mounts routes.
	if thisEdition.bindModuleDependencies != nil {
		var resources []io.Closer
		resources, err = thisEdition.bindModuleDependencies(ctx, b.editionConfig(), b.set.all,
			EditionDependencies{
				modules:           &b.set,
				PromotionRecovery: b.editionRecovery.state(),
				Store:             b.st, Sessions: b.set.sessions, RuntimeLaunches: b.set.sessions,
				Rows: api.NewReadRowAuthorizationPort(b.authz, b.authr), Mutations: b.authz,
				Principals: b.authr, Governance: b.set.gov, Secrets: b.secretResolver,
				Authenticator: b.authr, FederationService: b.fedSvc, SecretStore: b.secretStore,
				RequestRestart: restartRequester(b.cfg.Restart), ProductSettings: b.settings,
				RegisterJobNotRunning: b.notRunning.register,
			}, b.log)
		b.editionResources = append(b.editionResources, resources...)
		if err != nil {
			_ = b.st.Close()
			return fmt.Errorf("bind edition module dependencies: %w", err)
		}
	}
	return nil
}

func (b *bootState) bindSources(ctx context.Context) (err error) {
	// the durable source roster (the store-backed successor to the file's
	// `sources[]`) and the live reconciler that wires it into the running runtime
	// without a restart. The connector scratch dir is created here (rather than just
	// before Start) so the reconciler can extract a first-party plugin binary on a
	// LIVE add too; it is removed on Close (or if the boot aborts). ConnectorTrust
	// for external (third-party) plugins stays operator-file config (a restart-time
	// trust decision), read once and handed to the reconciler.
	b.sourceStore = auth.NewSourceStore(b.st)
	connectorDir, derr := newConnectorScratchDir(b.cfg.DataDir)
	b.connectorDir = connectorDir
	if derr != nil {
		_ = b.st.Close()
		return fmt.Errorf("connector scratch dir: %w", derr)
	}
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK {
			_ = os.RemoveAll(b.connectorDir)
		}
	})
	b.sourceReconcilerSvc = newSourceReconciler(b.rt, b.sourceStore, b.secretResolver, b.secretStore, b.connectorDir, b.srcCfg.ConnectorTrust, b.log)
	if srTarget := b.set.sourceRegistry(); srTarget != nil {
		b.sourceReconcilerSvc.useKnowledge(srTarget, newSandboxedRichDocExtractor(b.log))
	}
	if nd := notifyDispatcherOf(b.set); nd != nil {
		b.notifyDestinationsSvc = newNotifyDestinationService(b.settings, b.secretStore, b.secretResolver, nd, b.log)
	}
	// Sources share the identity already bound before the first promotion;
	// binding them must not re-resolve it or rewrite the live sessions module.
	if b.executionEnvRef != "" {
		b.sourceReconcilerSvc.useEnvironmentRef(b.executionEnvRef)
	}
	if b.set.sessions != nil {
		// Where this node keeps the provider account homes it creates. The module
		// holds no data directory and may import nothing from here, so the root is
		// resolved once and handed over; a deployment that keeps the homes outside
		// the data directory supplies its own root to the same seam. Unresolvable
		// leaves the seam empty, and creating an account home stays deny-closed.
		// Every confined child this process starts, a session's or not (an MCP server's
		// probe), sees no person's home but its own in any root of people's homes the
		// engine keeps: the accounts root's persons folder, made as the root is bound, and
		// every named HOME's (persons_cover.go).
		sessions.UsePersonsRoots(b.set.sessions.PersonsRoots())
		b.cleanup = append(b.cleanup, func() {
			if !b.bootOK {
				sessions.ClearPersonsRoots(b.set.sessions.PersonsRoots())
			}
		})
		if accountsRoot, arErr := accounthome.Root(b.cfg.DataDir, ""); arErr == nil {
			b.set.sessions.UseAccountsRoot(accountsRoot)
		} else {
			b.log.Warn("sessions: no accounts root on this node; creating a provider account home is deny-closed",
				"error", arErr.Error())
		}
		// A profile that signs in with the tool's own login gets a HOME the product
		// creates under the data directory, never the engine user's own home, and the
		// login itself lives in the tenant's own home there too (first-hour check).
		if b.cfg.DataDir != "" {
			if dataDir, absErr := filepath.Abs(b.cfg.DataDir); absErr == nil {
				// Each homes folder is a root of people's homes, named as it is bound and made
				// before anything starts: every confined child sees no home in it but the one it
				// was given (homes_folders.go).
				b.set.sessions.UseProfileHomesRoot(filepath.Join(dataDir, sessions.ProfileHomesDirName))
				b.set.sessions.UseToolLoginsRoot(filepath.Join(dataDir, toolLoginsDir))
				b.set.sessions.MakeHomesFolders()
			}
		}
		b.set.sessionDependencies.ProviderSources = &providerSourceResolver{
			store: b.sourceStore, sr: b.sourceReconcilerSvc, authz: b.authz, env: b.executionEnvRef,
		}
		// The provider-record plane. The VAULT is wired only when the engine has
		// a sealer — with none, registering a provider is refused with the wiring
		// named, which is the honest answer: the engine never stores a credential it
		// cannot protect. The PROBE is always available; it is an outbound model-list
		// call and it sends no completion.
		if b.secretStoreSealerPresent {
			b.set.sessionDependencies.ProviderVault = providerSecretVault{store: b.secretStore}
			b.set.sessionDependencies.MaskSealer = b.secretSealer
		} else {
			b.log.Warn("sessions: provider registration is disabled; no secret sealer is available",
				"effect", "the console and the CLI refuse to register a provider and say so",
				"unchanged", "launching with the host credential variables")
		}
		b.set.sessionDependencies.ProviderProbe = newProviderProbe()
		// The credential of a governed connection (Business) is a connection/<name> entry of
		// the deployment's secret store, read through one closed door. With no sealer the door
		// stays unwired, and Business refuses to save a connection credential, naming the wiring.
		if b.secretStoreSealerPresent {
			b.set.sessionDependencies.ConnectionSecrets = connectionSecretReader(b.secretStore)
			// A person's own uses of the secrets the store opened for them (GET
			// /usage/secrets): the counts the store keeps beside the signed record.
			b.set.sessionDependencies.SecretUsesOf = b.secretStore.PersonUseCounts
		}
	}
	// J10-S3: the publication module's custody and closed git executor. Its
	// approved bindings come from the operator's source roster, and each
	// credential only from the sealed secret store under git-host/
	// (gitpublishcustody.go). Without a sealer or a git executable, both stay
	// unbound and every publication effect answers unavailable.
	if b.set.gitpublish != nil {
		if custody, executor, gerr := newGitPublication(b.cfg.DataDir, b.sourceStore, b.secretStore, b.secretStoreSealerPresent); gerr != nil {
			b.log.Warn("gitpublish: Git-host publication is unavailable until fixed; every push, pull request and merge is refused, and so is a session's GitHub read credential (git_read)", "err", gerr)
		} else {
			b.set.gitpublish.UseCustody(custody)
			b.set.gitpublish.UseGit(executor)
			b.set.gitpublish.UseSecretScanner(publicationSecretScanner(executor))
			// The same custody mints a session's GitHub read credential (git_read).
			if dir, derr := filepath.Abs(b.cfg.DataDir); derr != nil {
				b.log.Warn("sessions: a session's GitHub read credential (git_read) is unavailable; such launches are refused", "err", derr)
			} else if b.set.sessions != nil {
				b.set.sessionDependencies.GitRead, b.set.sessionDependencies.GitReadDataDir = custody, dir
			}
			// The same custody names the push remotes a confined session of a
			// workspace may reach: its approved targets' hosts, never their credential.
			if b.set.sessions != nil {
				b.set.sessionDependencies.ApprovedRemotes = gitpublishSessionRemotes{targets: b.set.gitpublish, custody: custody}
				// A registered folder's own remote: its registrar sets it on the
				// folder, its bindings resolve from the folder's record, and its target
				// follows it, so Changes publishes there with no target to write.
				custody.folders = b.set.sessions
				b.set.sessionDependencies.FolderRemoteHook = folderRemoteTargets(b.set.gitpublish, b.st)
			}
		}
		// A push that names a session run fetches its commit from the folder the
		// sessions module recorded for that run. Without sessions, such a push is
		// refused; a push that names no run is unchanged.
		if b.set.sessions != nil {
			b.set.gitpublish.UseSessions(b.set.sessions)
		}
	}

	return nil
}

// departmentService builds the Business department surface, or nil when this edition
// has none: then local groups, the department move, the group placement and the
// nesting answer 501. The edition's service administers local groups itself
// (api.GroupAdministrator) so that its license gate is the one every group write
// passes; the engine adds no writer of its own.
func (b *bootState) departmentService() api.DepartmentService {
	if thisEdition.departmentService == nil {
		return nil
	}
	return thisEdition.departmentService(b.st, b.authr)
}

// departmentPlacement is the department service's placement reader: nil when no
// department service is installed, so this installation reads no department evidence.
func (b *bootState) departmentPlacement(departments api.DepartmentService) api.DepartmentPlacement {
	if departments == nil {
		return nil
	}
	return departmentPlacement(b.st)
}

// reachReader answers what a person reaches, asking each module that enforces a kind of
// thing (reach.go). The MCP roster's session side is bound to the engine after the API is
// built, so it is read when a question arrives.
func (b *bootState) reachReader() api.ReachReader {
	reader := b.personReach()
	if reader.sess != nil {
		if view, ok := any(reader).(interface{ bindMemberFolders(*sessions.Module) }); ok {
			view.bindMemberFolders(reader.sess)
		}
	}
	return reader
}

func (b *bootState) personReach() reachReader {
	return reachReader{authr: b.authr, authz: b.authz, st: b.st, gov: b.set.gov, sess: b.set.sessions,
		scopes: b.set.reachScope(b.data), mcp: func() *mcpManagement { return b.gatewayManagement }}
}

// reachBusiness is the Business half of the reach read, or nil in a build that has none. It
// returns the interface's nil, so the server's nil check holds.
func (b *bootState) reachBusiness() api.ReachBusiness {
	if thisEdition.reachBusiness == nil {
		return nil
	}
	return bindReachBusiness(thisEdition.reachBusiness(b.st, b.authr, b.authz), b.personReach())
}

// consoleAppearance is what the edition lets an administrator change of how the console looks,
// or the interface's nil in a build that has none.
func (b *bootState) consoleAppearance() api.ConsoleAppearance {
	if thisEdition.consoleAppearance == nil {
		return nil
	}
	return thisEdition.consoleAppearance(b.settings, b.log)
}

func (b *bootState) buildAPI(ctx context.Context) (err error) {
	// The license was resolved and published to the edition before the modules were bound
	// (publishLicense); the authenticator is built since and reports the same seat policy.
	licPub := license.DefaultPublicKey()
	licHolder := b.licHolder
	b.authr.WithSeatPolicy(b.seats)

	// Login enforcement: require-SSO + network/IP allow-list over the login
	// surface. The default (AGPL) build wires nil (no loginPolicy port → no enforcement,
	// login byte-identical to today); the enterprise build injects the closed engine
	// (enterprise/ssoenforce), which reads the stored posture via fedSvc.Posture and
	// decides — the open binary never links the enforcement code. Set once here,
	// before the server is built — race-free, like WithSeatPolicy.
	var loginPolicy auth.LoginPolicy
	if thisEdition.loginPolicy != nil {
		loginPolicy = thisEdition.loginPolicy(osGetenv, b.fedSvc, b.log)
	}
	b.authr.WithLoginPolicy(loginPolicy)
	// The declared state and the policy actually wired must agree before any surface is
	// exposed: Wired without a policy, or a non-Wired state with one, is a node whose
	// own record contradicts what it serves.
	if err := b.loginCap.installAndAssert(b.authr, b.fedSvc); err != nil {
		_ = b.st.Close()
		return fmt.Errorf("login enforcement: %w", err)
	}
	// A build without single sign-on ends SSO sessions on promotion (above), before leadership
	// becomes visible. A standby that did not promote at boot never writes here: it logs any
	// accounts that sign in only through an identity provider (read-only) and will end live
	// SSO sessions if it is later promoted.
	if thisEdition.withoutSingleSignOn != nil && b.cfg.ServeMode && !b.cfg.ReadOnly && !b.st.Leader().IsLeader() {
		b.log.Info("single sign-on sessions not ended here; this node is a standby and will end them upon promotion")
		if err := warnPasswordlessAccounts(ctx, b.authr, b.log); err != nil {
			_ = b.st.Close()
			return fmt.Errorf("single sign-on sessions: %w", err)
		}
	}

	// Login-time group mapping: the default (AGPL) build wires nil
	// (no groupMapper port → asserted IdP groups are extracted but never mapped to
	// grants); the enterprise build injects the reserved GroupMapper
	// (enterprise/federation), which resolves the groups an IdP asserts at login to
	// the tenant's directory groups so the existing MappedRole/group-subject grants
	// fire. The open binary never links the mapping code. Set once here, before the
	// server is built — race-free, like WithSeatPolicy/WithLoginPolicy.
	b.authr.WithGroupMapper(thisEdition.groupMapper.get())

	// Agent-OBO lifecycle check: the governance module's
	// CheckAgentForExchange method validates that a named agent exists with
	// kind=agent, is not blocked/offboarded/orphaned, and the exchange subject IS
	// the agent's registered human sponsor; its AgentStanding is asked at every use
	// of a credential that acts as an agent. Without this wiring, any token-exchange
	// request with requested_actor and any token issued to an agent is rejected
	// (deny-closed). Set once here, before the server is built — race-free, like the
	// seat/login policies.
	b.authr.SetAgentLifecycleChecker(b.set.gov)
	if thisEdition.memberRole != nil {
		b.authr.SetMemberRoleGate(thisEdition.memberRole)
	}

	// The systems an administrator chose are told of an agent's risk: the circuit breaker
	// (bindJobs) and the sessions module (composeEngine) are given what tells them. A
	// configuration the environment names and that cannot be read refuses the start. Community
	// tells nobody.
	if b.agentRisk, err = startAgentRiskEvents(osGetenv, b.set.editionGates, b.log); err != nil {
		return err
	}

	// The engine-side edition/license service backs the console/CLI install/status +
	// the live server-info status. Pure edition plumbing — it never gates a feature
	// (LICENSING.md); it persists/observes/hot-applies the artifact and enforces the
	// downgrade-acknowledge guard against the LIVE active estate.
	b.licSvc = newLicenseService(licHolder, b.authr, b.cfg.DataDir, b.cfg.LicenseFile, osGetenv, thisEdition.name, b.log)
	b.licSvc.restart = restartRequester(b.cfg.Restart)

	// the enterprise activation service backs the console /v1/console/activation
	// surface (per-add-on state + enable/disable/promote). It is enterprise-only — the
	// community build has no activationService port, so the routes 501. It
	// reads/writes the SAME governed activation manifest the CLI does and audits changes
	// through the live store (SystemTenantID scope).
	// An offline DR or read-only verification boot (NoIngest/ReadOnly without ServeMode)
	// must not wire the activation service: on paid builds it arms licensed defaults and
	// seals a system ledger entry before dr.RestoreVerify checks the restored tip.
	var activation api.ActivationService
	if thisEdition.activationService != nil && !b.cfg.DRVerify && (b.cfg.ServeMode || (!b.cfg.NoIngest && !b.cfg.ReadOnly)) {
		activation = thisEdition.activationService(b.cfg.DataDir, b.st, thisEdition.name, b.log)
	}
	var liveApply, liveApplyNow func(context.Context) error
	var liveRuns func(string) bool
	if b.cfg.ApplyModuleProfile {
		b.live = &liveActivation{settings: b.settings, profile: b.liveProfile, rt: b.rt, log: b.log}
		liveApply, liveApplyNow, liveRuns = b.live.Apply, b.live.ApplyNow, b.live.Runs
	}
	actSvc := recordingActivation(activation, b.settings, restartRequester(b.cfg.Restart), liveApply, b.log)
	moduleUnavailable := func(name string) (string, string) {
		if name == "documents" && b.set.documents != nil {
			return b.set.documents.UnavailableCode(), b.set.documents.UnavailableReason()
		}
		return "", ""
	}
	// The console's module selection; a license applied later follows it (followLicense).
	moduleSelection := moduleSelectionService{settings: b.settings, running: b.profile, live: b.liveProfile,
		apply: liveApply, applyNow: liveApplyNow, restart: restartRequester(b.cfg.Restart), log: b.log, used: b.settings.used,
		engineRows: func(ctx context.Context, used []string) ([]string, error) {
			return modulesWithEngineRowsOnly(ctx, b.st, b.census, used)
		},
		sessions: b.set.sessions.RunningSessions, engineRuns: liveRuns, moduleUnavailable: moduleUnavailable}
	b.licSvc.afterApply = followLicense(moduleSelection, b.log)

	// Privileged login: the PIV/CAC route config is loaded once and shared
	// between the API (verification) and the serve command (the HTTP listener
	// must request the optional client certificate — engine.pivConfig).
	if b.cfg.ServeMode {
		b.pivCfg, err = loadPIVConfig(osGetenv, b.log)
		if err != nil {
			return fmt.Errorf("load PIV operator config: %w", err)
		}
	}

	// OPS-5 inbound rate limiting, always non-nil (secure-by-default), with
	// the shared-store selection on top: in HA the buckets must be GLOBAL
	// (per-node shards multiply every quota by the replica count — the limit
	// PR #33 documented). OLIVARES_RATELIMIT_STORE=postgres opts in (the Helm
	// chart sets it when replicaCount > 1); single-node stays in-proc and pays
	// no per-request round trip. Store outages degrade to per-node enforcement
	// behind a circuit breaker — bounded, counted, alertable, never unlimited.
	rlCfg, err := loadRateLimitConfig(osGetenv, b.log)
	if err != nil {
		return fmt.Errorf("load rate limit operator config: %w", err)
	}
	rlCfg.LogWarn = func(msg string, err error) { b.log.Warn(msg, "err", err) }

	if useShared, serr := resolveRateLimitStore(osGetenv, b.eng); serr != nil {
		return fmt.Errorf("rate limit store: %w", serr)
	} else if useShared {
		ps, perr := pgstore.Open(ctx, b.dsn, pgstore.Options{
			IdleTTL:  ratelimit.IdleTTLFor(rlCfg.Tiers),
			Registry: b.reg,
			Logger:   b.log,
			// Owner/app split: the bucket-table + take-function DDL needs
			// CREATE on the schema, which the app role deliberately lacks.
			// Under transaction pooling without a separate OwnerDSN, route
			// the DDL session-level advisory lock through DirectDSN instead
			// of the transaction pooler.
			DDLDSN: (store.Config{
				DSN:       b.dsn,
				OwnerDSN:  b.cfg.OwnerDSN,
				DirectDSN: b.cfg.DirectDSN,
			}).MigrationDSN(),
			PoolMode: b.pgPoolMode,
		})
		if perr != nil {
			return fmt.Errorf("rate limit store: %w", perr)
		}
		b.rlStore = ps
		rlCfg.Store = ps
		b.log.Info("rate limit: shared Postgres bucket store active (global quotas across nodes)")
	}
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK && b.rlStore != nil {
			_ = b.rlStore.Close()
		}
	})

	// Air-gap zero-egress fence: when enabled, install the fail-closed transport
	// dial guard and hard-disable background online update and tool-release checks.
	airgapMode := airgap.EnabledFrom(envconfig.Get)
	if airgapMode {
		airgap.SetActive(true)
		allowCIDRs, cidrErr := airgap.AllowCIDRsFrom(envconfig.Get)
		if cidrErr != nil {
			return fmt.Errorf("air-gap allowlist configuration: %w", cidrErr)
		}
		airgap.GuardDefaultTransport(airgap.DialGuardConfig{
			Subsystem:  "engine",
			AllowCIDRs: allowCIDRs,
			OnBlocked: func(ev airgap.BlockedEvent) {
				b.log.Warn("airgap.egress.blocked",
					"subsystem", ev.Subsystem,
					"network", ev.Network,
					"address", ev.Address,
					"ip", ev.IP,
					"reason", ev.Reason,
				)
			},
		})
		b.log.Info("air-gap zero-egress fence active", "allow_cidrs", len(allowCIDRs))
	}

	// OTA update indicator: OPT-IN. With OLIVARES_UPDATE_ENDPOINT set AND a
	// release key embedded, run a cached background check the console reads via the
	// health summary. Unset (air-gapped) ⇒ nil ⇒ the console shows no indicator, no
	// error, and NO outbound calls — silence is the honest air-gap default.
	var (
		updateStatusFn  func() updatecheck.Status
		updateRefreshFn func(context.Context) updatecheck.Status
	)
	if ep := strings.TrimSpace(envconfig.Get("OLIVARES_UPDATE_ENDPOINT")); b.cfg.ServeMode && ep != "" && !airgapMode {
		ch := strings.TrimSpace(envconfig.Get("OLIVARES_UPDATE_CHANNEL"))
		if ch == "" {
			ch = release.ChannelStable
		}
		if pk := release.EmbeddedKeyForChannel(ch); pk != nil {
			checker := updatecheck.NewChecker(updatecheck.Config{
				Endpoint: ep, Channel: ch, CurrentVersion: b.cfg.Version,
				InstallID: resolveInstallID(b.cfg.DataDir), PubKey: pk,
			}, 6*time.Hour)
			go checker.Run(ctx)
			updateStatusFn = checker.Latest
			updateRefreshFn = checker.Refresh
			b.log.Info("update check enabled (console indicator)", "endpoint", ep, "channel", ch)
		} else {
			b.log.Warn("OLIVARES_UPDATE_ENDPOINT set but this build embeds no release key for channel; update checking disabled", "channel", ch)
		}
	}

	if b.cfg.ServeMode {
		b.automaticUpdates = engineAutomaticUpdates()
	}

	memoryKeyInfo := b.memoryKey.custodyInfo("memory-portability")
	memoryKeyInfo.Present = b.memoryKeyErr == nil
	keyCustody := api.KeyCustodyInfo{Keys: []api.KeyInfo{
		b.auditKey.custodyInfo("audit"),
		b.catalogKey.custodyInfo("catalog"),
		b.policyKey.custodyInfo("policy"),
		memoryKeyInfo,
		{
			Purpose:     "license",
			Algorithm:   "ed25519",
			Origin:      license.KeyOrigin(),
			Fingerprint: license.KeyFingerprint(),
		},
		b.sealerCustodyInfo("eventing", osGetenv(eventingSecretKeyEnv), b.eventingSealerPresent),
		b.sealerCustodyInfo("sso", osGetenv(federationSecretKeyEnv), b.federationSealerPresent),
		b.sealerCustodyInfo("secret-store", osGetenv(secretStoreKeyEnv), b.secretStoreSealerPresent),
		b.sealerCustodyInfo("totp", osGetenv(totpSeedKeyEnv), b.totpSealerPresent),
	}}

	b.agentTools, err = agenttoolsapi.New(ctx, toolInstallEngine(ctx), filepath.Join(absOrSame(b.cfg.DataDir), "tools"), b.cfg.ReadOnly)
	if err != nil {
		return fmt.Errorf("agent tools API: %w", err)
	}
	b.bindCatalogToolInstaller()
	b.agentTools.SetSessions(b.set.sessions)
	// The tools' logins, status reads, probes, install probes and Ollama run confined like a session child.
	b.agentTools.SetTrackedChildCommand(confinedToolCommand(b.cfg.DataDir))
	if state := confine.Probe(); state.Mode != confine.ModeLandlock {
		b.log.Warn("agent tools: this node cannot confine the tools' logins, status reads, model catalogs and probes: on a server of two or more people they are refused, and with one person they run UNCONFINED with the engine user's rights, except an unsigned install (none-origin-only, origin-tarball), whose runs are refused; enable Landlock and run olivares doctor", "reason", state.Reason)
	}
	// Sign-in runs the same executable a session launch runs (sessionruntime.go).
	toolObserver := newHostToolObserverForDataDir(b.cfg.DataDir, osGetenv)
	b.agentTools.SetProgramResolver(func(driver string) string {
		facts, _ := driverfacts.Lookup(driver)
		if bin := strings.TrimSpace(osGetenv(facts.RuntimeBinEnv)); facts.RuntimeBinEnv != "" && bin != "" {
			return bin
		}
		return installedSessionProgram(toolObserver, driver, exec.LookPath)
	})
	// "Update to x": with OLIVARES_TOOL_RELEASE_CHECK on, a served, writable engine checks
	// each installed tool's release channel in the background and caches the newest
	// release; the inventory read only reports it. Off (the default), nothing goes out.
	if startToolReleaseCheck(b.agentTools, envconfig.Get, b.cfg.ServeMode, b.cfg.ReadOnly) {
		b.log.Info("tool release check enabled: each installed AI tool's release channel is asked every 6 hours", "setting", envToolReleaseCheck)
	}
	// A tool already signed in for the engine's user serves the node's only person.
	serverLoginOpen := func(ctx context.Context, tenant model.TenantID) bool {
		only, err := isOnlyPersonsTenant(ctx, b.st, tenant)
		if err != nil {
			b.log.Warn("tool login: could not tell whether this node has one person; the server's own login stays closed", "tenant", tenant.String(), "err", err)
		}
		return only
	}
	b.agentTools.SetServerLoginOpen(serverLoginOpen)
	// first-hour check: the login a person makes through the product lives in a home it
	// creates per tenant under the data directory (<data>/tool-logins/<tenant>/<driver>),
	// never in the engine user's own home; a tenant this node does not serve has none.
	if dataDir, absErr := filepath.Abs(b.cfg.DataDir); b.cfg.DataDir != "" && absErr == nil {
		loginsRoot := filepath.Join(dataDir, toolLoginsDir)
		b.agentTools.SetLoginHome(func(ctx context.Context, tenant model.TenantID, driver, accountRef string) (string, string, error) {
			served, err := servesTenant(ctx, b.st, tenant)
			if err != nil {
				return "", "", err
			}
			if !served {
				return "", "", errors.New("that organization is not served by this node")
			}
			if accountRef != "" {
				if b.set.sessions == nil {
					return "", "", errors.New("provider accounts are not available on this node")
				}
				home, configDir, err := b.set.sessions.ProviderLoginHome(ctx, tenant, driver, accountRef)
				return home, configDir, err
			}
			if (driver == "opencode" || driver == "cursor") && b.set.sessions != nil {
				return b.set.sessions.DefaultToolLoginHome(ctx, tenant, driver)
			}
			home, configDir, ok := sessions.ToolLoginHome(loginsRoot, tenant, driver)
			if !ok {
				return "", "", errors.New("this tool has no login home on this node")
			}
			return home, configDir, nil
		})
	}
	if b.set.sessions != nil {
		// A person's own login is signed in by its owner, never on the operator's routes.
		b.agentTools.SetPersonOwned(b.set.sessions.ProfilePersonOwned)
		b.agentTools.SetSignInPlacement(func(ctx context.Context, tenant model.TenantID, ref string) (bool, error) {
			profile, err := b.set.sessions.GetProfile(ctx, tenant, ref)
			if errors.Is(err, sessions.ErrProfileNotFound) {
				// The login-home lookup conceals absent and privately owned accounts alike.
				return false, nil
			}
			return profile.OwnerRef == "" && (profile.SharedProvider || profile.HomeMode == sessions.AccountHomeManaged), err
		}, thisEdition.grantEdition)
		// The rule that picks a new session's profile reads the same sign-in
		// status the AI tools page shows (POST provider-profiles/resolve).
		b.set.sessionDependencies.ToolLogin = b.agentTools.LoginStatus
		b.set.sessionDependencies.ProfileLogin = b.agentTools.LoginStatusForProfile
		b.set.sessionDependencies.AccountLogin = agenttoolsapi.AccountLogin
		b.set.sessionDependencies.ServerToolLogin = b.agentTools.ServerLoginHome
		b.set.sessionDependencies.ServerLoginOpen = serverLoginOpen
		// The owner signs in their own account on its account routes, never on the operator's.
		b.set.sessionDependencies.AccountSignIn = b.agentTools
	}
	b.set.bindAvailability(b)
	// The same confirmation, for a named account, keeps when its sign-in completed: the
	// account reads carry it as last_login_at, and the console says «Expired» when the tool
	// later reports the account signed out. A refused record (the account was retired or
	// removed meanwhile) loses nothing: the next sign-in records it.
	if b.set.sessions != nil {
		// The sign-in status read of a named account says when that confirmation was: the
		// console reads «Expired» from it, in every edition that serves the status read.
		b.agentTools.SetSignedInAt(b.set.sessions.AccountSignedInAt)
		b.agentTools.OnAccountSignedIn(func(tenant model.TenantID, accountRef string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := b.set.sessions.RecordAccountSignIn(ctx, tenant, accountRef, time.Now().UTC()); err != nil && !errors.Is(err, sessions.ErrAccountNotFound) && !errors.Is(err, sessions.ErrProfileRetired) {
				slog.Warn("recording a confirmed account sign-in failed", "account", accountRef, "error", err)
			}
		})
	}
	// HU-R17: the installed Ollama, run by the engine on request, with its models under
	// the data directory and its endpoint registered as a provider once it answers.
	ollamaDir := filepath.Join(absOrSame(b.cfg.DataDir), "ollama")
	auditSystem := func(ctx context.Context, draft model.AuditDraft) error {
		return b.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
			_, err := sc.Audit().Append(ctx, draft)
			return err
		})
	}
	b.agentTools.UseOllama(agenttoolsapi.OllamaConfig{
		ModelsDir: filepath.Join(ollamaDir, "models"),
		HomeDir:   filepath.Join(ollamaDir, "home"),
		Register:  registerLocalOllama(b.set.sessions, b.st),
		StateFile: filepath.Join(ollamaDir, "started.json"),
		Audit:     auditSystem,
		// the regression: the person may ask for Ollama's image instead of the installed
		// program; the runtime and image are discovered when they do, and the host GPU
		// is given to the container when it has one. Getenv is the effective reader so
		// an activation manifest that switches containers off, or pins an image, is
		// honored here as it is for every other setting.
		Getenv:    osGetenv,
		Container: &agenttoolsapi.OllamaContainer{GPU: agenttoolsapi.DetectOllamaGPU()},
	})
	// the regression: the llama.cpp or vLLM the operator installed, run by the engine on request,
	// registered in Providers with a key of its own.
	b.agentTools.UseModelServers(agenttoolsapi.ModelServerConfig{
		Dir:      filepath.Join(absOrSame(b.cfg.DataDir), "model-servers"),
		Register: registerLocalModelServer(b.set.sessions, b.st),
		Audit:    auditSystem,
	})
	// The local models a person started come back with the engine, and where servers lead in turn on
	// the one that leads (bindJobs).
	if !b.leadsInTurn() {
		b.agentTools.RestartLocalModels()
	}
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK {
			b.agentTools.Close()
		}
	})
	b.set.all = b.set.apiModules(b.agentTools)
	b.gatewayCfg, err = loadAgentGatewayConfig(b.log)
	if err != nil {
		return err
	}
	b.gatewayManagement, err = newMCPManagement(b.st, b.secretStore, b.gatewayCfg, osGetenv("OLIVARES_AGENT_GATEWAY_CONFIG") != "")
	if err != nil {
		return err
	}
	b.gatewayManagement.newToolDataFlow = thisEdition.mcpToolDataFlow.get(osGetenv, b.log)
	departments := b.departmentService()
	b.apiSrv, err = api.New(api.Options{
		Store: b.st, Authenticator: b.authr, Authorizer: b.authz, Signer: b.signer, Standing: b.standing,
		// The guards hide the store's registry; the workspace contents route reads it.
		Census: b.census, AuthorizationRecorder: b.set.gov,
		// Invitations are mailed only through the deployment's own destination,
		// with links to the console address the operator declared.
		InviteSender: newInviteSender(osGetenv, notifyDispatcherOf(b.set), b.cfg.PublicAddr, b.log),
		// ⛔ THE EVIDENCE PRODUCER IS THE AUTHENTICATOR, AND WITHOUT THIS LINE A GOVERNED ROUTE
		// STOPS THE SERVER FROM STARTING. checkGovernedRoutes refuses to mount a module that
		// registers governed routes without a producer, so while this was missing, the day a real
		// module registered a governed route the server would not come up. None does today: that
		// is why the gap was invisible, and why it is closed BEFORE the cockpit mounts its own.
		//
		// It is `authr` and NOT `recoveryAuthr`: the recovery one is built on another session
		// runtime and is not the one that resolves the scope of a normal request's principal.
		PrincipalEvidenceProducer: b.authr,
		ModuleEnabled:             b.liveProfile.Active,
		CommunicationReady:        b.communicationReadyProbe(),
		SetupToken:                b.setupTok, Logger: b.log, LogBroker: b.logBroker, Version: b.cfg.Version,
		// A seedless appliance image's host administrator, right after the first product
		// administrator; nil on every other install.
		HostAdmin: applianceHostAdminSeam(),
		// First-boot setup just created the organization: leave the data directory
		// owner's CLI credential now, not at the next restart.
		AfterSetup: func(ctx context.Context) {
			if err := ensureLocalOperatorToken(ctx, b.authr, b.st, b.cfg.DataDir); err != nil {
				b.log.Warn("the local operator's CLI credential was not left; the CLI signs in with `olivares login`", "err", err)
			}
		},
		// The build edition for server-info: the console shows only what this build serves.
		Edition: thisEdition.name,
		Build:   runningBuildInfo(),
		// the boot-owned registry, shared with the bus collectors and the
		// audit checkpointer so /metrics is one exposition.
		Metrics:          b.reg,
		LicensePublicKey: licPub,
		KeyCustody:       keyCustody,
		BusStats:         b.busStats,
		TLSCertNotAfter:  b.cfg.TLSCertNotAfter,
		// The jobs this node composes but cannot run (server-info jobs_not_running).
		JobsNotRunning: b.notRunning.list,
		DataDirectory:  b.dataDirectory.notice,
		DocumentConversionUnavailable: func() string {
			if b.set.documents == nil {
				return ""
			}
			return b.set.documents.UnavailableCode()
		},
		// the LIVE edition/license service supersedes the static boot blob — it
		// backs /v1/console/license and the live server-info status (hot-applied
		// install/renewal/expiry reflects without a restart). Pure edition plumbing.
		License: b.licSvc,
		// enterprise activation surface (nil in the community build ⇒ 501).
		Activation: actSvc,
		// Departments and group places (nil in the community build ⇒ 501), and the
		// placement reader that goes only with an installed department service.
		Departments:         departments,
		DepartmentPlacement: b.departmentPlacement(departments),
		Reach:               b.reachReader(),
		ReachBusiness:       b.reachBusiness(),
		ConsoleAppearance:   b.consoleAppearance(),
		Modules:             b.set.all,
		TracingSettings:     b.tracingSettings,
		HostMetrics:         b.hostMetrics,
		SessionIdleSettings: b.settings,
		SessionIdleStats:    idleStopStats(b.st, b.set.sessions),
		// Which optional modules the engine runs (/v1/console/modules).
		ModuleSelection: moduleSelection,
		// The Updates page: `olivares upgrade` run from the console (/v1/console/updates).
		Updates: newUpdateService(b.settings, thisEdition.name, b.cfg.Version, b.cfg.DataDir,
			func() string { return commercialEdition(b.licSvc.LicenseDisplay()) },
			restartRequester(b.cfg.Restart), b.set.sessions.RunningSessions, b.log),
		// whoami reports authority a tenant-scoped grant confers, not just what the
		// ROLE confers. Same module that DECIDES the request through the ScopedAuthorizer
		// above, in its reporting capacity — one source, two capabilities, so the set the
		// console is handed cannot drift from the engine that produces the 403.
		UnconditionalGrants: b.set.gov.UnconditionalGrants(),
		// SSO federation: the managed config service backs the console SSO
		// endpoints AND resolves the live provider (store-driven, with the
		// env-configured provider as the no-config fallback). The default build has
		// no provider builder, so login answers 501 until rebuilt -tags enterprise.
		FederationService: b.fedSvc,
		// the runtime secret store backs the console/CLI secret CRUD endpoints
		// (/v1/console/secrets). Superadmin + AAL3 gated; secrets are sealed at rest
		// and only a non-secret hint is ever returned.
		SecretStore: b.secretStore,
		MCPGateway:  b.gatewayManagement, MCPGatewayRuntime: b.gatewayManagement,
		// A browser preview of a port a live session listens on (an internal design note (not shipped)).
		SessionPreview: sessionPreviewHandler(b.set.sessions),
		// the live source-reconfiguration surface backs the console/CLI source
		// CRUD and POST /v1/console/runtime/reload — add/remove/rotate connectors in
		// the running engine without a restart. Superadmin + AAL3 gated.
		SourceRoster: b.sourceReconcilerSvc,
		ContentDiff:  githostdiff.New(b.sourceReconcilerSvc, b.secretResolver), // J10-S1: reads the roster's running GitHub/GitLab sources.
		// the console connector-onboarding surface (same reconciler) backs the
		// descriptor catalog + sealed-credential CRUD + test under
		// /v1/console/connectors — it seals an inline credential into the secret store
		// and persists a reference-only source it applies live.
		ConnectorOnboarding: b.sourceReconcilerSvc,
		// The console's Slack and Teams destinations (notifydestinations.go): the
		// webhook is sealed in the secret store, the definition lives in the deployment
		// settings and the dispatcher opens it without a restart.
		NotifyDestinations: b.notifyDestinationsSvc,
		KnowledgeStatus:    b.set.knowledgeStatus,
		StatusComponents: newStatusComponents(b.set.all, b.set.activity, thisEdition.grantEdition, func(ctx context.Context) ([]model.TenantID, error) {
			return servedWorkTenants(ctx, b.st)
		}, b.log).list,
		// OTA update-availability indicator (nil unless OLIVARES_UPDATE_ENDPOINT set).
		UpdateStatus:  updateStatusFn,
		UpdateRefresh: updateRefreshFn,
		// Whether this server takes releases by itself (automatic_updates.go).
		AutomaticUpdates: b.automaticUpdates,
		// Wave 2: live effective-config projection and the shared support-bundle
		// safety policy. Both config callbacks are evaluated per request so
		// activation overlay changes and unknown env keys stay current.
		ServerAddress: func() (string, bool) {
			return b.cfg.PublicAddr.Origin, b.cfg.PublicAddrSource == publicAddrFlag || b.cfg.PublicAddrSource == publicAddrEnv
		},
		RequestRestart: restartRequester(b.cfg.Restart),
		ConsoleExposure: func() (api.ConsoleExposure, error) {
			if b.runtimeEngine == nil || b.runtimeEngine.exposureFacts == nil {
				return api.ConsoleExposure{}, fmt.Errorf("console listeners are not serving")
			}
			return *b.runtimeEngine.exposureFacts, nil
		},
		EffectiveConfig: func() []api.EffectiveConfigEntry {
			// The declared console address is reported from the resolution THIS
			// process performed at startup, not re-read from the environment: an
			// explicit empty flag clears a variable that is still set, and a flag
			// overrides one, so the environment is not what this engine is running
			// on. Every other row keeps its live activation behavior.
			return effectiveConfigEntriesFor(os.Environ(), osGetenv, resolvedPublicAddr{
				addr: b.cfg.PublicAddr, source: b.cfg.PublicAddrSource, known: true,
			})
		},
		EffectiveConfigViolations: func() []string {
			return unknownConfigEnvKeys(os.Environ())
		},
		SupportBundleRedact:            sensitivity.RedactText,
		SupportBundleContainsSensitive: sensitivity.ContainsSecretOrPII,
		// Stage-2: in the HA leader-routing layout every healthy replica is
		// Pod-Ready (and therefore dialable), so application routes re-check
		// leadership and answer the retryable 503 not_leader on a standby. Off
		// unless the deployment opts in — a legacy HA layout is unchanged.
		LeaderRouteGate: b.haCfg.Gate,
		// The edition's route gate (the Business license check of its write routes) runs
		// inside the router, so every caller of the engine handler meets it.
		EditionRouteGate:    thisEdition.routeGate,
		RegisteredRouteGate: thisEdition.registeredRouteGate,
		GrantEdition:        thisEdition.grantEdition,
		OSAccounts:          b.cfg.OSAccounts,
		// enable console DR; dr_handler resolves an empty BackupDir to
		// <DataDir>/backups. The passphrase file — the CLI DR commands' own
		// $OLIVARES_DR_PASSPHRASE_FILE — is what lets the backup schedule run
		// unattended; without it the schedule runner refuses loudly instead of
		// writing a bundle it could not seal.
		DR: consoleDRConfig(b.cfg, b.eng, b.storeSchema, b.storeQuiesce, b.bus, b.backupStoreValues),
		// Enable the collector→core ingest endpoint on the gRPC server (CB-1 option
		// C): pushed observations are authorized (ingest:write) and lifted onto the
		// bus through the runtime. Remote use requires --grpc-client-ca (mTLS).
		Ingest: b.rt,
		// OBS-03: the ingress trace-context extractor (continues the caller/mesh trace;
		// no-op when no collector — never breaks a request).
		Tracing: b.tracer,
		// OPS-5: inbound per-tenant/per-endpoint-class rate limiting. Always
		// non-nil (secure-by-default: production is rate-limited even unconfigured);
		// OLIVARES_RATELIMIT_CONFIG overlays tiers/quotas/mode/per-tenant assignment;
		// OLIVARES_RATELIMIT_STORE selects the shared Postgres buckets (above).
		RateLimit: rlCfg,
		// the residency registry, so org provisioning validates a tenant's
		// region pin against the configured regions (deny-closed).
		Residency: b.residencyReg,
		// privileged-session recording — every module route is gated and
		// captured through the recording module (deny-closed on recorded surfaces).
		// A build without the recording module keeps an organization's required recording
		// as a refusal (stored_controls.go storedRecordingGate).
		Recorder: b.apiRecorder(),
		// V269 / COCKPIT-02 §3: the typed, sealed reader a module route uses when it
		// declares EntityRef.CoreKind. It never leaves the composition root as anything
		// wider than five facts.
		CoreEntityResolver: coreEntityResolver{st: b.st, people: b.standing},
		// Privileged login: pinned WebAuthn relying party
		// (zero value = per-request derivation) and the PIV/CAC client-cert
		// route (nil = honest 501 seam, no elevation).
		WebAuthn:         b.webAuthn.RP,
		WebAuthnUnusable: b.webAuthn.Unusable,
		WebAuthnExplicit: b.webAuthn.Explicit,
		PIV:              b.pivCfg,
		// /metrics access-control (env-configurable):
		// OLIVARES_METRICS_TOKEN = static bearer token for scrape auth;
		// OLIVARES_METRICS_ALLOWED_CIDRS = comma-separated CIDRs. Unset ⇒
		// unauthenticated (network-level controls only).
		MetricsAuth: loadMetricsConfig(osGetenv),
		// AuthZEN/access-review surface EXPOSURE controls (env-configurable):
		// OLIVARES_AUTHZEN_DISABLED / _SEARCH_DISABLED / _EXPORT_DISABLED toggle the
		// whole surface, the reverse-query searches, or the sealed export; and
		// OLIVARES_AUTHZEN_ALLOWED_CIDRS confines it to an intra-cluster network. Unset ⇒
		// fully enabled (the per-call bearer + authz:read/authz:admin + AAL3 gates apply).
		AuthZen: loadAuthZenConfig(osGetenv),
	})
	if err != nil {
		_ = b.st.Close()
		return err
	}
	if b.set.sessions != nil {
		b.set.sessions.UseFolderBackups(b.apiSrv)
	}

	return nil
}

// leadsInTurn reports whether this server will lead in turn with the others of its database
// (sessions.Module.TakesTurns, before that module has started).
func (b *bootState) leadsInTurn() bool {
	_, elects := b.st.Leader().(store.LeadershipWatcher)
	return elects && b.cfg.ServeMode && b.set.sessions != nil
}

func (b *bootState) bindJobs(ctx context.Context) (err error) {
	if b.set.bindCatalogDispatch != nil {
		b.set.bindCatalogDispatch(b.apiSrv.Handler())
	}
	b.set.inferenceProxy.bindAsk(b)
	// Provider permissions use the local service with their session principal.
	// Operator-configured bridge calls use the authenticated handler instead.
	if b.set.approvalBridge != nil {
		b.set.approvalBridge.UseLocalProposer(b.set.gov.EngineApprovals())
		b.set.approvalBridge.UseHandler(b.apiSrv.Handler())
		// The approval reads say until when the gate reuses an approved grant.
		b.set.gov.UseGrantReuseWindow(b.set.approvalBridge.ReuseWindow)
		// A ship (commit, push and pull request of a worktree session in one action)
		// commits through the sessions module, and every publication asks the
		// tenant's approval policy before it reaches the host. Without the policy's
		// door, every publication answers authority_unavailable.
		if b.set.gitpublish != nil && b.set.sessions != nil {
			b.set.gitpublish.UseSessionWork(b.set.sessions)
			b.set.gitpublish.UseShipGate(shipGate{policy: b.set.gov.EngineApprovals(), bridge: b.set.approvalBridge})
			b.set.gitpublish.UsePRWatch(b.prWatchHooks())
		}
		if b.set.sessions != nil {
			// A folder may not overlap another organization's folder: the sessions module
			// compares it with every registered folder of the tenants this node serves.
			b.set.sessionDependencies.RegisteredFolderTenants = func(c context.Context) ([]model.TenantID, error) {
				return servedWorkTenants(c, b.st)
			}
		}
		if b.set.sessions != nil && b.cfg.ServeMode {
			// The tenants every install can enumerate, this node's region and
			// service guards applied (servedWorkTenants): the default PostgreSQL
			// install has no BYPASSRLS admin pool for ListOrgs. Only serve owns
			// the launches waiting for an approval: an offline command would
			// start an approved one inside the CLI and end the others.
			b.set.sessionDependencies.ApprovalRecoveryTenants = func(c context.Context) ([]model.TenantID, error) {
				return servedWorkTenants(c, b.st)
			}
			if b.leadsInTurn() {
				b.set.sessionDependencies.TurnBegins = b.agentTools.RestartLocalModels
				b.set.sessionDependencies.TurnEnds = b.agentTools.StopLocalModels
			}
			// A restore's marker: the sessions it brought back start stopped, and the marker
			// goes once they are (sessions.stopRestoredRuns).
			if dataDir := b.cfg.DataDir; dataDir != "" {
				marker := filepath.Join(dataDir, dr.RestoredSessionsMarker)
				b.set.sessionDependencies.RestoredFromBackup = func() bool {
					_, err := os.Lstat(marker)
					return err == nil
				}
				b.set.sessionDependencies.RestoredRunsStopped = func() {
					b.dataDirectory.restoredRunsStopped(context.WithoutCancel(ctx), marker, b.log)
				}
				// A restore into another data directory: the homes the store names move with it
				// at this start (sessions.relocateRestoredHomes, restoredHomesMarker).
				b.set.sessionDependencies.RestoredHomes = func() ([]sessions.RestoredTree, func(), error) {
					return restoredHomes(dataDir)
				}
			}
		}
		if b.set.gov != nil {
			b.set.gov.UseApprovalAuthority(b.authr, b.authz)
		}
	}

	// Approval policies bound to a change record read the record through the tenant's
	// notification destination, which holds the read-only credential by reference.
	if nd := notifyDispatcherOf(b.set); nd != nil && b.set.gov != nil && thisEdition.changeRecordReader != nil {
		b.set.gov.UseChangeRecordReader(thisEdition.changeRecordReader(nd.connector))
	}

	// subscribe the FinOps→upstream-cap backstop to the bus, AFTER the approval
	// bridge's handler is bound (its governed actuator gates through that bridge). nil
	// (opt-in OFF / unprovisioned) is a no-op. A subscribe error leaves the backstop
	// inactive — never a boot failure — and the finops_budget_cap finding still stands.
	if b.set.finopsBackstop != nil {
		if err := b.set.finopsBackstop.subscribe(b.bus); err != nil {
			b.log.Warn("finops-backstop: bus subscription failed; upstream-cap backstop inactive", "err", err)
		}
	}
	// The limits the server sets per person (Olivares AI Engineer) are held
	// against the spend the bus reports, on a node where FinOps does not run as well: while
	// the module's own subscription does not deliver, its ledger takes the cost samples here,
	// wherever the edition holds those limits. A ledger that cannot take them would read no
	// spend and admit everyone, so a failed subscription fails the boot.
	if err := subscribePersonSpendLedger(b.bus, b.set.finops); err != nil {
		return err
	}

	// subscribe the enterprise ITSM/ChatOps governance close-loop (build-tag
	// gated; nil and a no-op in the default AGPL build) to finding.reported, so
	// governance lifecycle findings carry their state onto the correlated PagerDuty/
	// Opsgenie incident. Opt-in + fail-inert; a subscribe failure leaves it inactive,
	// never a boot failure.
	// Circuit-breaker. Constructed once and held on the engine
	// because every consumer needs the SAME instance: the finding rail drives OnFinding
	// below, and the inference proxy and the session gates (bindSessionGovernance) consult
	// State(). nil in the community build, so they stay inert and behavior is unchanged.
	if thisEdition.circuitBreakerEngine != nil {
		deps := circuitBreakerDeps{
			Data: b.data, Gov: b.set.gov,
			Tenants: func(ctx context.Context) ([]model.TenantID, error) { return servedWorkTenants(ctx, b.st) },
			OnTrip:  b.agentRisk.breakerTripped,
		}
		if b.set.sessions != nil {
			deps.SessionAgent = b.set.sessions.SessionAgent
		}
		b.circuitBreaker = thisEdition.circuitBreakerEngine(osGetenv, deps, b.log)
	}
	subscribeCircuitBreaker(b.circuitBreaker, b.bus, b.log)

	// Late-bind the governed Chat execution adapter of the inference proxy wiring, here
	// because this is the first point at which every dependency it must not run without
	// exists (wire_inferenceproxy_enterprise.go); a Community wiring has none.
	b.set.inferenceProxy.bindChat(b)
	b.incidentCloseLoop = subscribeIncidentCloseLoop(ctx, osGetenv, b.bus, b.log)

	// subscribe the enterprise AI threat-intel feed engine (build-tag gated;
	// nil and a no-op in the default AGPL build). It turns curated signed-feed
	// content into ADDITIVE findings (agentic signatures over guardrail.observed,
	// MCP reputation over finding.reported, model-lifecycle over cost.sampled). Opt-in
	// + fail-inert; it never alters the open engine's decisions.
	b.threatIntelLoop = subscribeThreatIntel(ctx, osGetenv, b.bus, b.set.editionGates, b.log)

	// late-bind the engine handler into the deploy IdentityBinder (the firm
	// per-agent NHI binding via in-process) and the drift loop, and register the
	// drift loop on the runtime's OWN periodic scheduler (before Start, like the roster
	// sync). Both were constructed in buildModules by the licensed build; nil when
	// unconfigured (the module keeps its degraded-attribution / no-loop defaults), and
	// absent in a Community build. A drift call before binding fails closed (nil
	// handler => the next tick runs).
	b.set.bindDeployHandler(b.apiSrv.Handler())

	// The continuous ledger archival (contract §8.5) and its operator config are
	// built BEFORE the job table: a config error fails the boot (unchanged), and
	// the sink is wired to the crypto-shred coordinator below. The table only
	// registers what was built.
	// Offline reads and data exports do not construct or run archive sinks.
	if !b.cfg.NoIngest && !b.cfg.ReadOnly {
		b.archCfg = loadAuditArchiveConfig(osGetenv, b.log)
		b.arch, err = newAuditArchiveLoop(b.archCfg, b.st, b.signer, b.auditKey.priors, b.log)
		if err != nil {
			return fmt.Errorf("load audit archive operator config: %w", err)
		}
	}
	// communicationPump is the registered local outbox pump (the communication outbox
	// plus the git publication authority, used by the engine assembly below).

	// C2 item 1: one job table owned per module. Boot schedules every entry; a
	// job of a module runs only while the live profile runs that module. Every
	// closure performs the same constructor nil-check, coverage registration and
	// warn the inline block did.
	b.moduleJobs = scheduleModuleJobs(b.rt, b.liveProfile, []moduleJob{
		// C2 item 2: the drift loop of the deploy module.
		{"deploy", "deploy-drift", func() {
			b.set.registerDeployDrift(b.apiSrv.Handler(), b.rt, b.log)
		}},
		// Scheduled whatever the boot profile: compliance can be turned on later, and
		// the tick asks the live profile.
		{"", "retention-sweep", func() {
			// the retention sweep (contract §6). Retention schedules are Business: a
			// Community engine runs no sweep and warns once about the schedules it stores
			// (wire_compliance_noenterprise.go); the licensed build registers the sweep loop
			// (wire_compliance_enterprise.go).
			b.scheduleRetentionSweep(ctx)
		}},
		// Damage in the server's own database file is found by reading it whole, which this job
		// does in the background; the health surfaces repeat its result (integritycheck.go).
		{"", integrityJobName, func() {
			if job := newIntegrityJob(b.st, b.log); job != nil {
				if err := job.register(b.rt); err != nil {
					b.log.Warn("database-integrity: could not register the check on the scheduler; damage in the database file shows only in the next backup", "err", err)
				}
			}
		}},
		// The claims debug view's 24 hours bound what is stored, not only what is shown: the
		// prune removes a sign-in's expired claims with no sign-in and no view (ssoclaimsprune.go).
		{"", ssoClaimsPruneJobName, func() {
			if prune := newSSOClaimsPruneLoop(b.fedSvc, b.st, b.log); prune != nil {
				if err := prune.register(b.rt); err != nil {
					b.log.Warn("sso-claims-prune: could not register the prune on the scheduler; expired sign-in claims leave storage only at the next sign-in or claims view", "err", err)
				}
			}
		}},
		// Scheduled whatever the boot profile and run whether FinOps runs or not: the limits
		// per person take holds on a node where it does not (admissionInForce), and a hold is
		// settled whatever changed since it was taken.
		{"", "finops-admission-recover", func() {
			// The FinOps admission recovery: every minute it retires stale claims and
			// releases their holds; every five it sweeps lapsed holds (admissionreconcile.go).
			if recon := newAdmissionReconciler(b.st, b.set.finops, b.log); recon != nil {
				if err := recon.register(b.rt); err != nil {
					b.log.Warn("finops-admission: could not register the recovery jobs on the scheduler; a stale claim is retired only when its key is retried, and a lapsed hold only expires by its TTL", "err", err)
				}
			}
		}},
		// Scheduled whatever the boot profile, like the retention sweep: the edition's
		// pump asks the live profile on each tick.
		{"", "reporting-schedule", func() {
			bindReportScheduleMail(b)
			if thisEdition.reportScheduleJob != nil {
				thisEdition.reportScheduleJob(b)
			}
		}},
		{"", "dr-backup-schedule", func() {
			// the console backup schedule pump — evaluates the PERSISTED DR
			// schedule each tick and runs a due backup through the exact runBackup path.
			if pump := newDRSchedulePump(osGetenv, b.st, b.apiSrv, b.log); pump != nil {
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("dr-schedule: could not register the backup schedule pump on the scheduler; scheduled backups disabled", "err", err)
				}
			}
		}},
		{"", "audit-archive", func() {
			if b.arch != nil {
				b.notRunning.coverageJob(b.enumerable, api.JobAuditArchive, b.log)
				if err := b.arch.register(b.rt); err != nil {
					b.log.Warn("audit-archive: could not register the archival loop on the scheduler; continuous ledger archival disabled", "err", err)
				}
				// the long-horizon legal-hold orchestrator reconciles object-lock
				// legal holds on the SAME archive sink; only the licensed build carries it
				// (wire_compliance_enterprise.go).
				b.registerLongHorizonHold()
			}
		}},
		{"", "access-expiry", func() {
			pump := b.set.bindAccessExpiryPump(b)
			if err := pump.register(b.rt); err != nil {
				b.log.Warn("access-expiry: could not register the pump on the scheduler; bindings still expire on every resolution, but scoped grants leave the Cedar projection only when the sweep is run", "err", err)
			}
		}},
		{"", approvalSweepJobName, func() {
			if pump := newApprovalSweepPump(osGetenv, b.st, b.set.gov, b.log); pump != nil {
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("approval-escalation-sweep: could not register the pump on the scheduler; pending approvals will expire and escalate only when POST /v1/m/governance/approvals/sweep is called", "err", err)
				}
			}
		}},
		{"eventing", "eventing-dispatch", func() {
			// the eventing dispatch pump (retry cadence, crash recovery,
			// retention pruning), leader-gated per tick. nil = disabled (warned loudly).
			if pump := newEventingPump(osGetenv, b.st, b.set.eventing, b.log); pump != nil {
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("eventing-dispatch: could not register the pump on the scheduler; webhook retries and pruning disabled", "err", err)
				}
			}
		}},
		{"sessions", "sessions-work-outbox", func() {
			// K1/K2: recover committed WorkOutbox rows and expired WorkLease owners
			// after a process restart.
			if pump := newWorkOutboxPump(osGetenv, b.st, b.set.sessions, b.log); pump != nil {
				b.useCommunicationPump(pump)
				if b.cfg.workOutboxPumpPrepared != nil {
					b.cfg.workOutboxPumpPrepared(pump)
				}
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("sessions-work-outbox: could not register the pump; durable work events remain pending (K3 lane stays OFF)", "err", err)
				}
				b.communicationPump = pump
			}
		}},
		{"sessions", "run-lineage-repair", func() {
			// P2/W3: the bounded run-lineage repair, leader-gated per tick and per
			// page. nil only when the sessions module is not composed.
			if loop := newRunLineageRepairLoop(b.st, b.set.sessions, b.log); loop != nil {
				if err := loop.register(b.rt); err != nil {
					b.log.Warn("run-lineage-repair: could not register the repair loop on the scheduler; runs without authorization lineage stay hidden from confined readers", "err", err)
				}
			}
		}},
		{"sessions", sessionSchedulesJobName, func() { registerSessionSchedulesPump(b) }},
		{"orchestration", "orchestration-cadence", func() {
			// the orchestration cadence pump — the cadence-miss anti-evasion
			// scan per business tenant. nil = the operator disabled it (warned).
			if pump := newOrchCadencePump(osGetenv, b.st, b.set.orchestration, b.log); pump != nil {
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("orchestration-cadence: could not register the pump on the scheduler; unattended cadence-miss detection disabled", "err", err)
				}
			}
		}},
		{"orchestration", "orchestration-workflow", func() {
			// the workflow-run pump — advances running DAG workflows per
			// business tenant. nil = the operator disabled it (warned).
			if pump := newOrchWorkflowPump(osGetenv, b.st, b.set.orchestration, b.log); pump != nil {
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("orchestration-workflow: could not register the pump on the scheduler; wait/approval-gate workflow steps will not advance in the background", "err", err)
				}
			}
		}},
		{"notify", "notify-dispatch", func() {
			// the durable notification-outbox pump. With routing enqueue-only,
			// this pump is what actually delivers, so a disable warns.
			if pump := b.set.notifyOutboxPump(osGetenv, b.st, b.log); pump != nil {
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("notify-dispatch: could not register the pump on the scheduler; notifications will NOT be delivered", "err", err)
				}
			}
		}},
		{"gitpublish", "gitpublish-sweep", func() {
			// J10-S3: the publication sweep settles stale dispatches and re-observes
			// uncertain intents; it never dispatches. 0 disables it (warned).
			if b.set.gitpublish != nil {
				if interval, ok := gitpublishSweepInterval(osGetenv(gitpublishSweepIntervalEnv), b.log); ok {
					if err := b.rt.SchedulePeriodic(gitpublishSweepJobName, interval, false, b.set.gitpublish.SweepPump(b.st.Leader(), gitpublishSweepTenants(b.st, b.log))); err != nil {
						b.log.Warn("gitpublish-sweep: could not register the sweep on the scheduler; stale publications are not settled", "err", err)
					}
				}
			}
		}},
		{"siemforward", "siem-ledger-forward", func() {
			// the SIEM ledger-forward pump — walks each tenant's audit ledger
			// from a cursor and forwards to SIEM towers over the eventing engine.
			if pump := b.set.ledgerForwardPump(osGetenv, b.st, b.log); pump != nil {
				if err := pump.register(b.rt); err != nil {
					b.log.Warn("siem-ledger-forward: could not register the pump on the scheduler; the audit ledger will not reach SIEM towers", "err", err)
				} else {
					b.ledgerForwarding = true
				}
			}
		}},
	})
	// The event types a module publishes are delivered only where it runs: the engine refuses
	// a subscription to one whose publisher does not run on this node.
	b.bindEventPublishers()

	// review P2 (round 2): the work-outbox pump's nudge goroutine and the global
	// sessions callback went live inside register() above. On any boot failure
	// after this point (the hook-config refusal below is the reachable one) the
	// bootOK unwind must stop the pump — cancel + join the goroutine and
	// withdraw the callback — or a failed boot leaks both, pointing at a dead
	// store. On success the engine's Close() owns stop.
	b.cleanup = append(b.cleanup, func() {
		if !b.bootOK && b.communicationPump != nil {
			b.communicationPump.stop()
		}
	})

	return nil
}

func (b *bootState) bindSessionGovernance(ctx context.Context) (err error) {
	// bind the enterprise RTBF crypto-shred coordinator's evidence ports —
	// the legal-hold checker over the compliance module and the SAME WORM archive
	// sink the ledger archival writes to (nil when archival is off; the coordinator
	// then blocks WORM-coordinated shreds, deny-closed). A no-op in the Community
	// build (wire_compliance_noenterprise.go) and when the coordinator is not configured.
	var archSink audit.ArchiveSink
	if b.arch != nil {
		archSink = b.arch.sink
	}
	b.bindComplianceCryptoShred(archSink)

	// late-bind the OPERATE governance onto module II (sessions) before Start —
	// the kill-switch StopGate + active-termination sweep, the budget/HITL/PEP
	// LaunchGate, and the I/O Recorder. Module II was constructed first (its live
	// read-model backs the evals monitor), so its governance gates late-bind here, now
	// that the store, the approval bridge and FinOps are all live. stopDeny is the
	// shared throttled deny recorder (the engine reuses the same instance below).
	b.stopDeny = newStopDenyRecorder(b.st, b.log)
	b.sessionHooks = newSessionHookCredentials(b.authr, b.st, b.set.sessions, b.set.gov)
	// Bind ordinary turn costs to the same current session principal as hooks
	// and provider approvals. The owning port publishes the cost event itself.
	b.set.sessionDependencies.CostSink = &sessionCostSink{credentials: b.sessionHooks.SessionCredentials, sessions: b.set.sessions}
	b.set.sessionDependencies.SessionFacts = sessionFactsSource{st: b.st, approvals: b.set.gov.EngineApprovals(), finops: b.set.finops}
	// Decoy credentials (Business, opt-in): one engine plants at launch and recognizes at
	// the hook PEP and the proxy. A Community build, or an edition with no opt-in, has none.
	if thisEdition.sessionDecoys != nil {
		if decoys := thisEdition.sessionDecoys(osGetenv, newSessionDecoyDeps(b.sessionHooks.SessionCredentials, b.set.sessions), b.log); decoys != nil {
			b.sessionDecoys = decoys
			b.set.sessionDependencies.SessionDecoys = decoys
		}
	}
	// Stored controls this build may not enforce (rule 5): registered for their lift and
	// their refusals, before the API serves.
	b.registerStoredControls(ctx)
	// Managed credentials for sessions (Business): the broker holds an SSH key, a database
	// login or an API account in the engine and gives a session a helper to use it, never
	// the secret. A Community build wires none and a launch naming one answers 501.
	if thisEdition.sessionCredentialBroker != nil {
		// A Business engine that cannot place the helpers' directory stops here: leaving the
		// broker nil would answer a launch "requires Olivares AI Business", the wrong reason.
		dir, absErr := filepath.Abs(b.cfg.DataDir)
		if absErr != nil {
			return fmt.Errorf("sessions: the data directory for managed credentials: %w", absErr)
		}
		b.set.sessionDependencies.CredentialBroker = thisEdition.sessionCredentialBroker(
			newSessionCredentialDeps(dir, b.set.sessionDependencies.ProviderVault), b.log)
	}
	// Steering a session another person started (input, resume, peers) is Business; a
	// Community build answers 501 business_required (docs/editions.md).
	b.set.sessionDependencies.SteerOthers = thisEdition.steerOthers
	// Selecting runs by work item reads what the work items stored: it answers as their reads
	// do, refused in a build that does not carry them and open in the one that does under a
	// lower or lapsed license.
	if gate := thisEdition.routeGate; gate != nil {
		b.set.sessionDependencies.WorkItems = func() error {
			return gate(http.MethodGet, "/v1/m/sessions/work-items")
		}
	}
	// A secret an administrator attaches at launch is Engineer: asked at each
	// launch that attaches one, as the route gate answers the capability's writes.
	b.set.sessionDependencies.SecretAttach = secretAttachEdition
	// An organization key, nobody's own and shared or assigned by the administrators, is
	// Engineer (assigned in Business, P11/P12): below it every key is its adder's
	// own (P1), and adding or sharing one answers 403 edition_required naming Engineer.
	b.set.sessionDependencies.OrganizationKeys = organizationKeysEdition
	b.set.sessionDependencies.LimitResumeEdition = limitResumeEditionCheck
	b.set.sessionDependencies.PreparedAccounts = preparedAccountsEdition
	// A model call on a provider record's key, for a routing policy run or an Ask Olivares turn,
	// is Engineer: the key opens only while the edition holds it.
	b.set.sessionDependencies.ProviderInference = providerInferenceEdition
	// Usage of other people is Engineer's (J8 step 2) and its cost Business's (O2); below
	// them each person totals their own runs.
	b.set.sessionDependencies.UsageOfOthers = thisEdition.usageOfOthers
	b.set.sessionDependencies.CostOfOthers = thisEdition.costOfOthers
	// The limits the server sets per person are the apps gateway's spend
	// limits, on the engine's API too; one for another person is Business (U5).
	b.set.sessionDependencies.PersonLimits = spendLimitsOf(b.set.finops)
	b.set.sessionDependencies.SpendLimitsForOthers = thisEdition.spendLimitsForOthers
	// Who may use which provider profile and AI tool: the source-scoping bindings, asked at
	// every launch and read of a profile, after the account ownership policy.
	b.set.sessionDependencies.ProfileAccess = b.set.profileAccess(b.data)
	// At the upgrade, a subscription seat assigned to several people stays with one person
	// or nobody: the assignments that shared it are the source-scoping bindings.
	b.set.sessionDependencies.SeatAssignments = retireSeatSharing
	// Who may use an organization's provider is stored per key. These two only word a refusal and
	// carry an earlier release's rule over at the upgrade (modules/sessions adoptPerKeySharing).
	b.set.sessionDependencies.ProvidersGranted = providersRuleOn
	b.set.sessionDependencies.ProvidersEdition = providersEditionLive
	// A lift of a stored restriction says whom it opens to (modules/sessions restriction_lift.go),
	// at the highest assurance, as an access review asks.
	b.set.sessionDependencies.TenantPeople = func(ctx context.Context, tenant model.TenantID) ([]auth.Person, error) {
		return b.authr.TenantPeople(ctx, tenant, auth.AAL3)
	}
	b.set.sessionDependencies.AssignedProviderRecords = b.set.assignedProviderRecords(b.data)
	b.set.sessionDependencies.ActiveUserCount = b.authr.ActiveUserCount
	// The same count decides, for every confined child this process starts (a session, its
	// setup command, a terminal, SFTP, a tool read, an MCP server), whether it gets a private
	// view of processes: with more than one person, one that the host cannot give is refused.
	sessions.UseServerPeople(b.authr.ActiveUserCount)
	// Whether a confined child gets read-only mounts for what it may not write is asked before any
	// such child is started, on the data directory, which none of them may write.
	switch mounts := sessions.CheckSessionMounts(b.cfg.DataDir); mounts.State {
	case sessions.SessionMountsRefused:
		b.log.Warn("session runtime: this host refuses the read-only mounts of a session, so with one person sessions start with Landlock alone keeping them from what they may not write, and with two or more people they are refused",
			"refused", mounts.Cause, "remedy", mounts.Remedy)
	case sessions.SessionMountsUnanswered:
		b.log.Warn("session runtime: the engine could not try the read-only mounts of a session; no session starts until a launch can, and each launch tries again",
			"cause", mounts.Cause, "remedy", mounts.Remedy)
	}
	// Whether that view can be given depends on what confines this process: its unit, its
	// container's profile, the appliance's policy. So the engine checks it here, in its own
	// context, and records the answer where a refusal and `olivares doctor` read it. A command that
	// only opens the store runs outside that context and leaves the engine's record as it is.
	recordIn := ""
	if b.cfg.ServeMode {
		recordIn = b.cfg.DataDir
	}
	if check := sessions.CheckProcessView(recordIn); check.Available {
		b.log.Info("session runtime: a confined child gets a private view of processes here", "deployment", check.Deployment)
		if check.Exposure != "" {
			b.log.Warn("session runtime: "+check.Exposure, "deployment", check.Deployment)
		}
	} else {
		b.log.Warn("session runtime: a confined child cannot get a private view of processes; with two or more people every session, terminal, SFTP session, Git command and MCP server is refused",
			"deployment", check.Deployment, "refused", check.Refusal, "remedy", check.Remedy)
	}
	// Whether a native session gets its memory and task ceilings depends on the host and on
	// how the engine runs: asked here, once, by the serving engine, and recorded for the
	// console and doctor. A command that only opens the store asks nothing.
	if b.set.sessions != nil && b.cfg.ServeMode {
		switch c := b.set.sessions.CheckCeilings(b.cfg.DataDir); c.State {
		case sessions.CeilingsApplied:
			b.log.Info("session runtime: each session runs in a systemd scope of its own, under its memory and task ceilings")
		case sessions.CeilingsMissing, sessions.CeilingsShared:
			b.log.Warn("session runtime: sessions run WITHOUT their own memory and task ceilings on this host", "reason", c.Reason, "remedy", c.Remedy)
		case sessions.CeilingsOff:
			b.log.Warn("session runtime: no memory or task ceiling is configured for sessions")
		}
	}
	// Whether the start check can ask SELinux, before each native session and terminal, whether
	// its tool or shell may reach its home: asked here, once, by the serving engine, and recorded
	// for doctor. A check that cannot look logs why and what makes it look, and launches go on.
	if b.set.sessions != nil && b.cfg.ServeMode {
		if c := sessions.CheckToolHomeLookout(b.cfg.DataDir); c.State == sessions.ToolHomeCheckAsks {
			b.log.Info("session runtime: before each session and terminal the engine asks SELinux whether its tool or shell may reach its home")
		}
	}
	// A session's read-only paths (its skills, a read-only folder or session) must keep their
	// files from truncation: Landlock ABI 3 does it, a read-only bind in the session's own mount
	// namespace does it on an earlier ABI. Where neither can, the engine says so when it starts.
	if err := confine.TruncateProtectionUnavailable(); err != nil {
		b.log.Warn("session runtime: a session with read-only paths, which every session with skills has, is not started on this host",
			"reason", err.Error(), "remedy", "use a kernel with Landlock ABI 3 or later (Linux 6.2), or allow unprivileged user and mount namespaces for the engine; olivares doctor names the step")
	}
	// Who may run which model: the model grants, asked at every launch and resume.
	b.set.bindSessionModelAccess(b)
	// What a department carries, assigned by the same bindings: the instructions its Claude launches
	// are given and the template a launch that names none starts from. With none stored, a launch
	// is what it always was.
	b.set.bindDepartmentStandards(b)
	b.set.bindProfilePreparation(b)
	// The organization's source bindings on a session's model, provider and MCP servers: at
	// launch, at resume, at each request to its provider and at the MCP doors, and the
	// preview of a session asks the same.
	b.set.bindSourceUse(b)
	// A turn its tool metered and did not price (Codex) is priced at list price.
	b.set.sessionDependencies.ListPricer = sessionListPrice
	// A usage limit whose tool named no reset time takes it from the login's windows.
	b.set.sessionDependencies.LimitResets = b.agentTools.LimitResetsAt
	// An account shows the 5-hour and weekly usage its own tool reports.
	b.set.sessionDependencies.AccountUsage = b.agentTools.AccountUsage
	b.set.sessionDependencies.AccountPlan = b.agentTools.AccountPlan
	b.set.sessionDependencies.RecordQuotaHeaders = func(driver, configDir string, headers http.Header, now time.Time) {
		b.agentTools.RecordQuotaHeaders(driver, configDir, headers, nil, now)
	}
	b.set.sessionDependencies.ProviderApprovalPrincipal = b.sessionHooks.ResolveRun
	providerPolicy := sessionProviderPolicy{credentials: b.sessionHooks.SessionCredentials, eval: b.policyEval, scoped: b.set.gov.ScopedGrants(), authz: b.authz, approvals: b.set.gov.EngineApprovals(), store: b.st, redactSecrets: b.set.sessions.RedactSessionSecretsWithSpans, suspended: suspendedBy(b.circuitBreaker)}
	b.set.sessionDependencies.ProviderApprovalPolicy = providerPolicy.Decide
	b.set.sessionDependencies.ApprovalGate = providerApprovalAdapter{bridge: b.set.approvalBridge, approvalWait: b.set.sessions.BeginApprovalWait, reviewFacts: providerPolicy.reviewFacts, reviewReason: providerPolicy.reviewReason}
	// Web Push to a person's closed browser. Without a usable key the routes answer
	// 503 and the console keeps its in-page notices; nothing else changes.
	if sender, perr := newPushSender(b.cfg.DataDir, osGetenv); perr != nil {
		b.log.Error("web push: application server key unavailable; Web Push is disabled until fixed", "err", perr)
	} else {
		b.set.sessionDependencies.PushSender = sender
	}
	b.set.sessionDependencies.NotificationAllowed = func(ctx context.Context, tenant model.TenantID, owner, kind string) (bool, error) {
		allowed := false
		err := b.st.View(ctx, tenant, func(sc store.Scope) error {
			var err error
			allowed, err = consoleviews.SessionNotificationAllowed(ctx, sc, owner, kind, time.Now())
			return err
		})
		return allowed, err
	}
	// Session mail (session_mail.go) rides the deployment's own mail destination, the
	// invitations' one; without it the route answers 503 and nothing is mailed.
	// The mail is in the language the person chose in the console, read in the session's tenant.
	mailLanguage := func(ctx context.Context, tenant model.TenantID, owner string) (string, error) {
		lang := ""
		err := b.st.View(ctx, tenant, func(sc store.Scope) error {
			var err error
			lang, err = consoleviews.SessionMailLanguage(ctx, sc, owner)
			return err
		})
		return lang, err
	}
	b.set.sessionDependencies.Mailer = newSessionMailer(osGetenv, notifyDispatcherOf(b.set), b.cfg.PublicAddr, accountAddress(b.st), mailLanguage)
	b.set.sessionDependencies.EmailAllowed = func(ctx context.Context, tenant model.TenantID, owner, kind string) (bool, error) {
		allowed := false
		err := b.st.View(ctx, tenant, func(sc store.Scope) error {
			var err error
			allowed, err = consoleviews.SessionEmailAllowed(ctx, sc, owner, kind, time.Now())
			return err
		})
		return allowed, err
	}
	wireApprovalEscalation(b.set.gov, b.set.sessions)
	_, hookErr := loadHookPEPConfig(b.log)
	if hookErr != nil {
		return hookErr
	}
	// The full set, not the running view: a budget or context control for a module that
	// is off at boot still governs launches once the module is turned on.
	governed := b.set
	governed.active = b.liveProfile.Active
	governed.circuitBreaker = b.circuitBreaker
	governed.groupsOf = groupsOfPerson(b.authr)
	governed.personOf = b.sessionHooks.PersonOfRun
	wireSessionGovernance(governed, b.st, b.stopDeny, b.bus, osGetenv, b.log, b.sessionHooks.provisioner())

	// the guardian sweep pump — executes guardian containments whose HITL
	// approval landed (the human's click takes effect within one tick). Same
	// posture as the eventing pump: runtime scheduler, leader-gated per tick.
	if newGuardianPump != nil {
		if pump := newGuardianPump(osGetenv, b.st, b.set.gov, b.log); pump != nil {
			if err := pump.register(b.rt); err != nil {
				b.log.Warn("guardian-sweep: could not register the pump on the scheduler; approved containments will not auto-execute", "err", err)
			}
		}
	}

	// Optionally provision a synthetic demo estate (org + agents + a seed source)
	// BEFORE Start, so its agent-origin edges attribute and its observations flow
	// through the real bus. Demo-only; never touches a real estate's data.

	if b.cfg.DemoSeed {
		t, derr := seedDemoEstate(ctx, b.st, b.rt, time.Now())
		if derr != nil {
			_ = b.st.Close()
			return fmt.Errorf("seed demo estate: %w", derr)
		}
		b.demoTenant = t
	}

	// CB-1 — wire the real ingestion as a PRODUCTION caller. Identity roster providers
	// are resolved from OLIVARES_SOURCES_CONFIG BEFORE rt.Start (unchanged: the roster
	// is read-once boot config, requires-restart to change). The OBSERVATION SOURCES,
	// since and the first-party DOCUMENT SOURCES live in the DURABLE ROSTER (the
	// sealed store), not the file: the file's `sources[]` and `documents[]` are each
	// imported once as a bootstrap seed (below), then the table is authoritative and
	// the live reconciler — run just after Start — wires them. An unconfigured/
	// un-embedded source or an empty roster warns honestly.
	if b.set.deferredSecrets != nil {
		b.set.deferredSecrets.rt = b.rt
		b.set.deferredSecrets.connectorDir = b.connectorDir
	}
	loadStoredNotifyDestinations(ctx, b.settings, notifyDispatcherOf(b.set), b.log)
	// Each import is an entry of the system ledger: the next start makes it.
	if !b.cfg.DRVerify {
		seedSourceRosterIfEmpty(ctx, b.sourceStore, b.srcCfg, b.log)
		seedDocumentRosterIfEmpty(ctx, b.sourceStore, b.srcCfg, b.log)
	}
	b.set.deferredSecrets.dropRosterDocuments(ctx, b.sourceStore, b.log)
	b.set.deferredSecrets.openAll(ctx, b.secretResolver, b.log)
	// The console's destinations are open: a close-loop that drives them checks its targets now.
	bindIncidentCloseLoopDestinations(b.incidentCloseLoop, notifyDispatcherOf(b.set))
	wireRoster(ctx, b.rt, b.set.gov, b.set.wif, b.srcCfg, b.secretResolver, b.log)

	return nil
}

func (b *bootState) startRuntime(ctx context.Context) (err error) {
	// Start the runtime: it opens outputs, Inits+subscribes+Starts modules, then fires
	// the periodic scheduler (roster sync). Observation SOURCES are wired by the
	// reconciler immediately AFTER Start (below) — outputs and modules have already
	// subscribed, so the ordering invariant "no early event is missed" holds, and the
	// live-wiring path is identical to a later reload. A module/source that fails to
	// open is marked failed and skipped (it shows in rt.Status()), never aborting.
	// a roster READER stops here. Starting the runtime would open outputs and
	// modules, and the reconcile below would prepare, open and wire every enabled
	// connector — network calls and subprocesses on behalf of a command that was
	// asked to print or preview. The engine object is still usable for what those
	// commands need (the store, the source store, the reconciler's prepare path);
	// it simply is not running.
	if b.cfg.NoIngest {
		b.log.Debug("boot: roster-read boot — the runtime was not started and no source was wired")
	} else {
		if err := b.rt.Start(ctx); err != nil {
			_ = b.st.Close()
			return fmt.Errorf("start runtime: %w", err)
		}

		// the initial source reconcile — wire every enabled roster row into the
		// running engine. Identical to a later live reload, so boot and reload converge
		// (the ReloadActivePDP precedent). Deny-closed per source; a per-source failure
		// is logged, never aborts the boot.
		if report, rerr := b.sourceReconcilerSvc.reconcile(ctx); rerr != nil {
			b.log.Warn("ingest: initial source reconcile failed; the engine starts with no live sources until a reload succeeds", "err", rerr)
		} else {
			b.log.Info("ingest: sources wired from the durable roster",
				"added", len(report.Added), "rejected", len(report.Rejected))
			for _, rej := range report.Rejected {
				b.log.Warn("ingest: source not wired (deny-closed)", "name", rej.Name, "reason", rej.Reason)
			}
		}
	}

	// a SEALED operator config that could not be opened (revoked KEK, KMS
	// outage, custody typo) is a custody failure, not a missing config — the
	// loaders degraded honestly above, but the boot must fail closed rather than
	// run those subsystems silently unconfigured (docs/SECURITY-HARDENING.md: never a silent gap).
	if scErr := sealedConfigFailure(); scErr != nil {
		return fmt.Errorf("key custody: %w (a sealed config that cannot be opened fails the boot; unseal or fix the KEK to proceed)", scErr)
	}

	// advisory — surface any operator config that carried CLEARTEXT secrets
	// unsealed (one WARN per file; never fatal). See warnUnsealedSecretConfigs.
	warnUnsealedSecretConfigs(b.log)

	// a successful Postgres Open above proves every registered tenant table
	// has ENABLE + FORCE RLS + tenant policy (the store conformance self-test). With
	// the privileged-role opt-out disabled, it also proves the app role cannot bypass
	// RLS. Replica count and load-balancer state are external and cannot be attested
	// by this process, so this consolidated boot-report hook checks only the locally
	// observable posture. A single node is expected unless HA was requested.
	warnUnsupportedProductionPosture(b.log, b.eng, b.eng == store.EnginePostgres && !b.cfg.AllowPrivilegedDBRole, b.haCfg.Gate)

	return nil
}

func (b *bootState) finish(ctx context.Context) (*engine, error) {
	b.bootOK = true // success: the engine's Close() now owns tracer/bus shutdown
	// Stage-2: start the HA label resync loop now that boot cannot fail. It
	// converges the pod label onto live leadership every tick: it republishes after a
	// transient apiserver failure, restores a label edited out of band, and — since
	// the store's elector seam has no demotion callback (and giving a plain Postgres
	// elector Kubernetes-shaped callbacks would couple the cross-platform leadership
	// contract to the orchestrator) — demotes the label when this node loses the
	// lock. Its context is owned by the engine and canceled by Close.
	var haLoop *engineLoop
	if b.haPublisher != nil {
		haLoop = newEngineLoop("the HA leader-label publisher")
		haLoop.Go(func(ctx context.Context) { b.haPublisher.run(ctx, b.st.Leader().IsLeader) })
	}
	// The retirement pump runs for the life of the engine, a pass at a time and
	// only while this node is the active writer; a new leader resumes from the
	// records. A boot that does not start the runtime does not start it either.
	var retirementLoop *engineLoop
	if !b.cfg.NoIngest {
		retirementLoop = newEngineLoop("the retirement pump")
		retirementLoop.Go(func(ctx context.Context) { b.retirement.run(ctx, b.st.Leader().Active) })
	}
	// Where the edition authors folder grants, each tenant's folder access is adopted
	// once ( step 4) before a folder is reached only through a grant (step 5). The
	// active writer's first pass runs here, before the listener opens; later passes find
	// an edition a license opened and a tenant made since.
	var accessAdoptLoop *engineLoop
	if adoption := b.folderAccessAdoption(); adoption != nil && b.cfg.ServeMode && !b.cfg.ReadOnly && !b.cfg.NoIngest {
		if b.st.Leader().Active() {
			adoption.pass(ctx)
		}
		accessAdoptLoop = newEngineLoop("the adoption of folder access")
		accessAdoptLoop.Go(func(ctx context.Context) { adoption.run(ctx, b.st.Leader().Active) })
		b.runtimeEngine.accessAdoption = adoption
	}

	// The host metrics sampler runs for the life of the engine, except in a
	// read-only boot (a listing command), which must leave nothing behind.
	if !b.cfg.ReadOnly && b.hostMetrics != nil {
		b.runtimeEngine.hostMetricsLoop = newEngineLoop("the host metrics sampler")
		b.runtimeEngine.hostMetricsLoop.Go(b.hostMetrics.Run)
	}

	// The durable events, last: every subscriber exists now, and one that is delivered to nobody
	// counts as handled and is gone. A boot that starts no runtime, or that must change nothing,
	// leaves them for the server.
	if consumer, ok := b.bus.(eventConsumer); ok && !b.cfg.NoIngest && !b.cfg.ReadOnly {
		consumer.StartConsuming(b.st.Leader().Active)
	}

	b.runtimeEngine.haLoop = haLoop
	b.runtimeEngine.retirementLoop = retirementLoop
	b.runtimeEngine.accessAdoptLoop = accessAdoptLoop
	b.runtimeEngine.legacyAdopt = b.legacyAdopt
	b.runtimeEngine.threatIntelLoop = b.threatIntelLoop
	b.runtimeEngine.agentRiskLoop = b.agentRisk.loop
	b.booted.Store(true)
	return b.runtimeEngine, nil
}

func warnUnsupportedProductionPosture(log *slog.Logger, eng store.Engine, effectiveRLSAttested, haRequested bool) {
	if eng == store.EnginePostgres && effectiveRLSAttested {
		return
	}

	if eng == store.EngineSQLite {
		if haRequested {
			log.Warn("HA requested with SQLite single-node; active-passive HA requires Postgres with RLS FORCE",
				"topology", "T1", "store", eng, "rls_force", false)
		} else {
			log.Info("running on SQLite single-node", "topology", "T1", "store", eng, "rls_force", false)
		}
		return
	}

	log.Warn("Postgres privileged-role opt-out enabled — effective RLS FORCE is not attested",
		"store", eng, "effective_rls_attested", effectiveRLSAttested)
}

// seedSourceRosterIfEmpty performs the ONE-TIME bootstrap import of the operator's
// file `sources[]` into the durable roster. It runs only when the roster is
// empty, so an existing deployment's file config migrates into the store on the
// first boot after upgrade, and thereafter the table is the source of truth (the
// file's sources are ignored — a stable, honest migration). It never fails the
// boot: a seed error is logged and the engine proceeds (the roster simply stays
// as it was). Documents are seeded by seedDocumentRosterIfEmpty; Identity and
// ConnectorTrust are NOT seeded — they remain file-config (requires-restart to change).
func seedSourceRosterIfEmpty(ctx context.Context, store *auth.SourceStore, cfg sourcesConfig, log *slog.Logger) {
	existing, err := store.List(ctx, auth.GlobalSourceScope)
	if err != nil {
		log.Warn("ingest: could not read the durable source roster; skipping the bootstrap seed", "err", err)
		return
	}
	// Document rows have their own seed: only observation rows make this one done.
	observation := 0
	for _, d := range existing {
		if !isDocumentRow(d) {
			observation++
		}
	}
	if observation > 0 {
		if len(cfg.Sources) > 0 {
			log.Info("ingest: durable source roster is authoritative; the file's sources[] is ignored (edit via the console/CLI or POST /v1/console/runtime/reload)",
				"roster_rows", observation, "file_sources", len(cfg.Sources))
		}
		return
	}
	if len(cfg.Sources) == 0 {
		return
	}
	// A system actor for the import audit (no human triggered it). It is now
	// ATTRIBUTABLE: the ledger records the path and the host, and classifies the
	// event as system rather than as a human operator (B-12). The previous
	// literal recorded the subject "user:" — the same string the CLI's own
	// privileged writes produced.
	actor, aerr := auth.NewSystemOperator("boot/seed", "seeding the source roster from the boot config")
	if aerr != nil {
		log.Error("boot: cannot attribute the roster seed; refusing to seed unattributed", "err", aerr)
		return
	}
	defs := make([]model.SourceDef, 0, len(cfg.Sources))
	for _, s := range cfg.Sources {
		defs = append(defs, sourceDefFromSpec(s))
	}
	// Atomic: either every file source migrates into the roster, or none does and the
	// roster stays empty so the NEXT boot retries the whole seed — never a silent,
	// partially-migrated roster (docs/SECURITY-HARDENING.md: never a silent gap). A malformed entry
	// fails loudly and names itself; fix the file and reboot.
	seeded, err := store.SeedAll(ctx, actor, defs)
	if err != nil {
		log.Error("ingest: could not seed the durable source roster from the operator file; NO sources were imported and the roster stays empty (it will retry next boot). Fix the offending entry in OLIVARES_SOURCES_CONFIG.",
			"err", err)
		return
	}
	if seeded > 0 {
		log.Info("ingest: seeded the durable source roster from the operator file (one-time bootstrap; the table is now authoritative)", "seeded", seeded)
	}
}

// Close stops the runtime and closes the store (called after the HTTP/gRPC
// servers have drained). It also removes the extracted plugin binaries.
// runtimeStopBound bounds how long Close waits for the engine's loops and the runtime (its sources
// and every module) to stop before it closes what they use. Close waits for that stop: a store closed under
// a module still writing reports a clean close the module contradicts (a reopen right after it
// met SQLITE_BUSY in the race sweep). The runtime stops waiting for a component that ignores its
// context (its hang guard); this is the whole. What serve has to fit in a container runtime's or
// systemd's stop grace is TestEngineStopFitsTheShippedGrace's sum (compose_stop_grace_test.go).
const runtimeStopBound = 30 * time.Second

// agentToolsCloseBound bounds the agent tools' close at the start of Close: their model servers
// and install jobs. Past it the agent tools send SIGKILL to the process groups they still track
// (agenttoolsapi CloseWithin) and Close names them and goes on. Part of serve's stop, counted in
// TestEngineStopFitsTheShippedGrace.
const agentToolsCloseBound = 5 * time.Second

// loopsShare is the part of the stop bound Close waits for the engine's own loops: half of what
// is left of it, as the runtime gives its sources half of its own (core/runtime sourcesShare).
// The runtime then starts with the other half.
func loopsShare(stopCtx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := stopCtx.Deadline()
	if !ok {
		return context.WithCancel(stopCtx)
	}
	return context.WithDeadline(stopCtx, time.Now().Add(time.Until(deadline)/2))
}

// releaseBound bounds the releases Close makes once the runtime and the edition's resources are
// done, side by side: the OTLP exporters' flush (on its own context, so a runtime stop that used
// its whole bound does not leave the tracer none), the event bus (an in-process bus waits for
// every subscriber's handler, and one that ignores the bus context would wait forever), the
// extracted plugin directory, the vector index's connection pool, the shared rate-limit store and
// the WIF broker's Workload API connection. They are independent of one another. A release still
// running at the bound is named in Close's error and left behind. Counted in
// TestEngineStopFitsTheShippedGrace.
const releaseBound = 5 * time.Second

// storeCloseBound bounds the store's close, the last step of Close: its leadership resignation
// (store.ResignOnCloseBound, bounded inside the store) and then the database's close, which waits
// for its queries in flight, with storeQueriesShare of its own. A store still closing at the bound
// is named in Close's error and left behind. Counted in TestEngineStopFitsTheShippedGrace.
const storeCloseBound = store.ResignOnCloseBound + storeQueriesShare

// storeQueriesShare is the time the store's queries in flight get after its resignation.
const storeQueriesShare = 2 * time.Second

// editionCloseBound bounds the release of the edition's resources: their leadership
// resignation (editionResignBound, bounded inside closeEditionResources) and then their
// release, with editionReleaseShare of its own, so a resignation that is slow but succeeds
// does not leave the release named as an overrun and still running while the store closes.
// Counted in TestEngineStopFitsTheShippedGrace.
const editionCloseBound = editionResignBound + editionReleaseShare

// editionReleaseShare is the time the edition's resources get to close after the resignation.
const editionReleaseShare = 2 * time.Second

// Close stops the engine: it stops and waits for every loop it started that uses the store (the
// HA publisher, the retirement pump, the host metrics sampler, the naming of legacy profiles, the
// scheduled document syncs, the communication outbox pump) and for the runtime, all within
// runtimeStopBound, then releases the edition's resources (editionCloseBound), the tracer, the
// bus and the other pools (releaseBound) and the store (storeCloseBound). Every step has its
// bound: one still running past it is named in the error and left behind, and Close goes on, so
// it never hangs. When something did not stop in time, or a module's Stop failed, Close still
// closes the store, so no new work is admitted, and returns that error, which names it: it never
// reports a clean close with a reader or writer of the store alive.
func (e *engine) Close() error {
	// The agent tools end their model servers and install jobs. Past agentToolsCloseBound they
	// SIGKILL the model servers' process groups still running, so none outlives the engine, and
	// Close names them and goes on. An install job abandoned then may still write its outcome to
	// the audit log (a 5 s write of its own) as the store closes: that write is a transaction, so
	// it fails and the entry is lost, with nothing corrupted, and this error has named the tools.
	var agentToolsErr error
	if e.agentTools != nil {
		toolsCtx, toolsCancel := context.WithTimeout(context.Background(), agentToolsCloseBound)
		if err := e.agentTools.CloseWithin(toolsCtx); err != nil {
			agentToolsErr = fmt.Errorf("engine: %w", err)
		}
		toolsCancel()
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), runtimeStopBound)
	defer cancel()
	// Every loop the engine started beside its runtime reads or writes the store: Close stops each
	// and waits for it before the store closes. The loops take at most half of what is left of
	// the bound (loopsCtx, loopsShare) and the runtime always starts with the rest: one loop that
	// ignores its cancellation would otherwise use all of stopCtx, and the runtime would start on
	// an ended context and abandon every module's Stop before it ran. A wait past the loops' share
	// is reported like a module that did not stop.
	loopsCtx, cancelLoops := loopsShare(stopCtx)
	defer cancelLoops()
	// The durable events stop first, beside the loops and within their share: the runtime's Stop
	// takes the modules off the bus, and what waits for them there is dropped.
	eventsStopped := e.stopDurableEvents(loopsCtx)
	// Stage-2: stop the HA label resync loop and hand the leader role back
	// before the store (and with it the election lock) closes, so the leader Service
	// drops this pod immediately rather than after the endpoint controller notices.
	// The demotion comes right after its loop, before the other waits can use the deadline.
	notStopped := []error{agentToolsErr, e.haLoop.stop(loopsCtx)}
	if e.haPublisher != nil {
		e.haPublisher.haShutdownLabel(loopsCtx) // inside the loops' share: no time of its own
	}
	notStopped = append(notStopped, e.retirementLoop.stop(loopsCtx), e.accessAdoptLoop.stop(loopsCtx),
		e.hostMetricsLoop.stop(loopsCtx), e.legacyAdopt.stop(loopsCtx), e.threatIntelLoop.stop(loopsCtx),
		e.agentRiskLoop.stop(loopsCtx))
	if e.sourceReconciler != nil {
		notStopped = append(notStopped, e.sourceReconciler.stopDocumentSchedules(loopsCtx))
	}
	// K3: withdraw pump readiness before the scheduler stops, so a readiness
	// sample racing shutdown never reports a pump that will not tick again. stop
	// joins the pump's drain; the wait for it is bounded like the others.
	if e.communicationPump != nil {
		pumpStopped := make(chan struct{})
		go func() {
			e.communicationPump.stop()
			close(pumpStopped)
		}()
		notStopped = append(notStopped, waitStopped(loopsCtx, "the communication outbox pump", pumpStopped))
	}
	<-eventsStopped
	notStopped = append(notStopped, e.rt.Stop(stopCtx))
	runtimeErr := errors.Join(notStopped...)
	// The edition's resources resign leadership and are released within editionCloseBound: the
	// resignation's own bound and a share of the release's own after it.
	editionErr := closeWithin(editionCloseBound, closeStep{"the edition's resources", func() error {
		return closeEditionResources(e.editionResources, e.store.Leader(), slog.Default())
	}})
	// Then the engine's license, which the edition decided from, reads as none.
	_ = e.editionConfig.Scope.Close()
	releaseErr := closeWithin(boundOr(e.releaseBound, releaseBound), e.releaseSteps()...)
	// The store last: the steps above may still use it until they return.
	storeErr := closeWithin(boundOr(e.storeCloseBound, storeCloseBound), closeStep{"the store", e.store.Close})
	// After the store: what a command's boot wrote, the store's own files included, goes
	// to the account that owns the data directory. A failure is said on stderr as well,
	// because most callers drop this error.
	handover := e.dataHandover
	e.dataHandover = nil
	handoverErr := handover.Finish(bootHandoverNote, nil)
	if handoverErr != nil {
		fmt.Fprintln(os.Stderr, termrender.Visible(handoverErr.Error()))
	}
	// Last: a child the process starts from now on makes its temporary directory outside this
	// data directory, which its owner may remove next.
	if e.releaseChildTemp != nil {
		e.releaseChildTemp()
	}
	if e.sessionsMod != nil {
		sessions.ClearPersonsRoots(e.sessionsMod.PersonsRoots())
	}
	return errors.Join(runtimeErr, editionErr, releaseErr, storeErr, handoverErr)
}

// stopDurableEvents ends the delivery of the durable events, if the bus has any, and lets the
// modules finish those they have, until ctx ends. The channel closes when that is over. What they
// do not finish is not lost and is no failed stop, so it is said in the log and not in Close's
// error: the stream delivers it again.
func (e *engine) stopDurableEvents(ctx context.Context) <-chan struct{} {
	over := make(chan struct{})
	consumer, ok := e.bus.(eventConsumer)
	if !ok {
		close(over)
		return over
	}
	go func() {
		defer close(over)
		if err := consumer.StopConsuming(ctx); err != nil {
			slog.Default().Warn("event bus: the server stops with durable events that it did not finish; they are delivered again at the next start, or to the server that leads next", "err", err)
		}
	}()
	return over
}

// releaseSteps are the releases Close makes side by side within releaseBound. Their own errors
// are not reported, as before they were bounded; only a release still running at the bound is.
func (e *engine) releaseSteps() []closeStep {
	var steps []closeStep
	// The boot-owned bus closes AFTER the runtime stopped every subscriber (the runtime never
	// closes an injected bus). On the NATS bridge this also flushes the node's last publishes.
	if e.bus != nil {
		bus := e.bus
		steps = append(steps, closeStep{"the event bus", func() error { _ = bus.Close(); return nil }})
	}
	// Flush and stop the OTLP exporters (no-op when tracing is disabled).
	if e.tracer != nil {
		// The flush's own context ends a little before the step's bound, so a flush that uses all
		// of it returns before the bound and is not named as an overrun.
		tracer, bound := e.tracer, boundOr(e.releaseBound, releaseBound)*9/10
		steps = append(steps, closeStep{"the tracer's flush", func() error {
			ctx, cancel := context.WithTimeout(context.Background(), bound)
			defer cancel()
			_ = tracer.Shutdown(ctx)
			return nil
		}})
	}
	if e.connectorDir != "" {
		dir := e.connectorDir
		steps = append(steps, closeStep{"the extracted plugin directory", func() error { _ = os.RemoveAll(dir); return nil }})
	}
	// The ANN backend's connection pool; its DSN/pool is independent of the core store,
	// so closing the store does not release it.
	if e.vectorIndex != nil {
		index := e.vectorIndex
		steps = append(steps, closeStep{"the vector index's pool", func() error { _ = index.Close(); return nil }})
	}
	// The shared rate-limit bucket pool is likewise independent.
	if e.rlStore != nil {
		rl := e.rlStore
		steps = append(steps, closeStep{"the rate-limit store", func() error { _ = rl.Close(); return nil }})
	}
	// release the WIF broker's lazily-dialed SPIRE Workload API connection (nil-safe; a
	// no-op when the broker never minted a credential).
	if e.wifBroker != nil {
		broker := e.wifBroker
		steps = append(steps, closeStep{"the WIF broker", func() error { _ = broker.Close(); return nil }})
	}
	return steps
}

// legacyDataDirName is the RELATIVE directory the engine defaulted to before.
// It survives only as a compatibility lookup: an operator who already has a real
// installation there keeps using it (see defaultDataDir).
const legacyDataDirName = "olivares-data"

// defaultDataDir resolves the data directory when nobody named one.
//
// THE DEFECT THIS CLOSES. This function used to return the RELATIVE literal
// "olivares-data". Every command that reaches boot() without --data-dir therefore
// resolved it against the process's working directory, and `olivares serve` — the
// first command anyone runs, and the one command guards deliberately do NOT
// restrain, because initializing IS its job — minted four private keys at 0600 and a
// multi-megabyte store right there. Run it once inside a clone (which is where
// somebody trying the product out is standing) and `git status` listed the lot:
// private key material one `git add -A` from being published, in a repository that
// may well be public. `.gitignore` in THIS repository would have covered this
// repository and nobody else's.
//
// The fix is not to demand configuration. Booting with none, in about a second, is
// something this product is good at and measured as a virtue — it stays. What
// changes is WHERE "no configuration" points: a per-user directory, which is what
// the XDG base-directory spec exists to name, instead of wherever the shell was.
//
// Precedence, and each step is a deliberate answer:
//
//  1. OLIVARES_DATA_DIR — an explicit statement, honored verbatim, as before.
//  2. A REAL installation at ./olivares-data — an operator who ran an older build
//     has their keys and store there. Silently starting a second, empty installation
//     elsewhere would look exactly like data loss, so the legacy path wins while it
//     holds an installation. The question is installationExistsAt's, not "does the
//     directory exist": an EMPTY ./olivares-data is not an installation and must not
//     drag the default back into the working directory.
//  3. $XDG_DATA_HOME/olivares, else $HOME/.local/share/olivares.
//  4. Nothing usable — refuse, and say which flag to pass. The one answer that is
//     never correct here is falling back to the working directory: that is the
//     defect. A container or a systemd unit with no HOME is exactly the deployment
//     that must be told to name its data directory, and every image and unit we ship
//     already passes one.
func defaultDataDir() (string, error) {
	if d := envconfig.Get("OLIVARES_DATA_DIR"); d != "" {
		return d, nil
	}
	if installationExistsAt(legacyDataDirName) {
		return absOrSame(legacyDataDirName), nil
	}
	return homeDataDir()
}

// accountDataDir is defaultDataDir without the working-directory branch: the data
// directory this account owns wherever it runs, never one a cloned repository or an
// unpacked archive put under the current directory.
func accountDataDir() (string, error) {
	if d := envconfig.Get("OLIVARES_DATA_DIR"); d != "" {
		return d, nil
	}
	return homeDataDir()
}

// homeDataDir is the absolute XDG or $HOME default of the data directory.
func homeDataDir() (string, error) {
	if root := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); root != "" && filepath.IsAbs(root) {
		return filepath.Join(root, "olivares"), nil
	}
	// The home directory must be ABSOLUTE, and that is checked rather than assumed:
	// os.UserHomeDir returns $HOME verbatim without validating it, so HOME="." (or a
	// path with surrounding whitespace) would have produced ".local/share/olivares"
	// — a relative default, which is the entire defect this function exists to
	// remove. Caught by the sol-max contrast; the tests only used absolute or empty.
	if home, err := os.UserHomeDir(); err == nil {
		if home = strings.TrimSpace(home); filepath.IsAbs(home) {
			return filepath.Join(home, ".local", "share", "olivares"), nil
		}
	}
	return "", exitcode.New(exitcode.Usage, errors.New(
		"cannot choose a data directory: no OLIVARES_DATA_DIR, no existing installation, and no "+
			"home directory to fall back on. Say where the data lives with --data-dir (or "+
			"OLIVARES_DATA_DIR): it holds private signing keys and the store, so it is never "+
			"placed in the current working directory by default"))
}

// defaultPostgresMaxConns is the conservative per-node application-pool cap when
// OLIVARES_DB_MAX_CONNS is unset. It leaves headroom under a default 100-connection
// Postgres for two HA nodes plus their lock/admin connections.
const defaultPostgresMaxConns = 20

// postgresMaxConns resolves the Postgres application-pool cap from
// OLIVARES_DB_MAX_CONNS, falling back to defaultPostgresMaxConns. A non-positive
// or unparseable value logs a warning and uses the default rather than silently
// running unbounded.
func postgresMaxConns(getenv func(string) string, log *slog.Logger) int {
	raw := strings.TrimSpace(getenv("OLIVARES_DB_MAX_CONNS"))
	if raw == "" {
		return defaultPostgresMaxConns
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		log.Warn("OLIVARES_DB_MAX_CONNS is not a positive integer; using the default", "value", raw, "default", defaultPostgresMaxConns)
		return defaultPostgresMaxConns
	}
	return n
}

// toolLoginsDir is where the tools' own logins live under the data directory, one
// home per tenant and tool (sessions.ToolLoginHome, first-hour check).
const toolLoginsDir = sessions.ToolLoginsDirName

// wireSessionConfinement reports the isolation choices of this installation's session runner.
func wireSessionConfinement(srv *api.Server, runner *sessions.Module) {
	if srv == nil || runner == nil {
		return
	}
	srv.SetConfinement(func() api.Confinement {
		ceilings := runner.Ceilings()
		mounts, _ := sessions.SessionMounts()
		c := api.Confinement{Isolations: runner.AvailableIsolations(), FolderRequired: runner.ConfinementRequired(),
			CeilingsState: ceilings.State, CeilingsReason: ceilings.Reason,
			MountsState: mounts.State, MountsReason: mounts.Cause, MountsRemedy: mounts.Remedy}
		if view, checked := sessions.ProcessView(); checked {
			c.ProcessViewState = "given"
			if !view.Available {
				c.ProcessViewState, c.ProcessViewReason, c.ProcessViewRemedy = "refused", view.Refusal, view.Remedy
			}
		}
		return c
	})
}

// composeEngine resolves the engine/session cycle before runtime startup. A
// waiting launch recovered by sessions.Start sees the same MCP adapter and
// engine instance that serves subsequent API requests.
func (b *bootState) composeEngine() {
	wireSessionConfinement(b.apiSrv, b.set.sessions)
	wireComponentEvidence(b.apiSrv, b.cfg.DataDir, b.connectorDir, osGetenv)
	b.runtimeEngine = &engine{
		automaticUpdates: b.automaticUpdates,
		store:            b.st, ledgers: b.sessionRuntimeRecoveryStore, rt: b.rt, signer: b.signer, authr: b.authr, authz: b.authz,
		editionResources: b.editionResources,
		editionModules:   b.set.all, editionConfig: b.editionConfig(),
		agentTools: b.agentTools, setupTok: b.setupTok, api: b.apiSrv, tracer: b.tracer, dataDir: b.cfg.DataDir, log: b.log,
		webAuthn:          b.webAuthn,
		managedPublicAddr: b.cfg.PublicAddr,
		logBroker:         b.logBroker,
		demoTenant:        b.demoTenant, connectorDir: b.connectorDir, releaseChildTemp: b.releaseChildTemp, vectorIndex: b.set.vectorIndex, knowledgeMod: b.set.knowledge, sessionsMod: b.set.sessions, erasureRecords: b.set.complianceRecords, communicationPump: b.communicationPump,
		communicationComposition:  b.communicationComposition,
		workSink:                  b.running.newWorkEventSink(),
		moduleProfile:             b.profile,
		live:                      b.live,
		moduleJobs:                b.moduleJobs,
		protocolBindingReconciler: b.set.protocolBindingReconciler,
		sessionHooks:              b.sessionHooks,
		engineApprovals:           b.set.gov.EngineApprovals(),
		gitpublish:                b.set.gitpublish,
		moduleOn:                  b.liveProfile.Active,
		approvalBridge:            b.set.approvalBridge, policyEval: b.policyEval, scopedGrants: b.set.gov.ScopedGrants(), nhiEnforcer: b.set.gov,
		killSwitch: b.set.gov, stopDeny: b.stopDeny, pinVerifier: b.set.pinVerifier,
		circuitBreaker: b.circuitBreaker,
		sessionDecoys:  b.sessionDecoys,
		editionGates:   b.set.editionGates,
		finops:         b.set.finops, inferenceProxy: b.set.inferenceProxy, residencyReg: b.residencyReg,
		auditPriors: b.auditKey.priors, auditKeyMode: b.auditKey.mode, pivConfig: b.pivCfg, fedSvc: b.fedSvc, secretStore: b.secretStore,
		sourceStore: b.sourceStore, sourceReconciler: b.sourceReconcilerSvc, licenseService: b.licSvc,
		notifyDispatcher: b.set.deferredSecrets.notify, secretResolver: b.secretResolver,
		bus: b.bus, metrics: b.reg, rlStore: b.rlStore, wifBroker: b.set.wifBroker,
		haPublisher: b.haPublisher, haGate: b.haCfg.Gate,
		census: b.census, declared: b.declared, retirementPump: b.retirement,
		standing: b.standing,
		// server-info's jobs_not_running (jobsnotrunning.go).
		jobsNotRunning: b.notRunning, estateEnumerable: b.enumerable,
		dataDirectory: b.dataDirectory,
	}
	b.gatewayManagement.eng = b.runtimeEngine
	b.gatewayManagement.UseSessionCredentials(b.runtimeEngine.sessionHooks.SessionCredentials)
	b.runtimeEngine.sessionMCP = b.gatewayManagement
	b.runtimeEngine.sessionBearerFrom = sessionBearerBinding(b.set.sessions)
	b.runtimeEngine.sessionStreams = newSessionMCPStreams()
	b.runtimeEngine.secretRequests = newSessionSecretRequests(b.runtimeEngine)
	if b.set.gov != nil && b.runtimeEngine.secretRequests != nil {
		b.set.gov.UseSecretRequestCapture(b.runtimeEngine.secretRequests.Capture)
	}
	if b.runtimeEngine.secretRequests != nil {
		b.set.sessionDependencies.OnRunEnded = b.runtimeEngine.secretRequests.CleanupRun
	}
	b.set.sessionDependencies.OnSessionRevoked = b.agentRisk.sessionRevoked
	b.set.sessionDependencies.SessionToolsChanged = b.runtimeEngine.sessionStreams
	b.set.sessionDependencies.SessionMCP = b.gatewayManagement
	b.runtimeEngine.gatewayConfig = &b.gatewayCfg
	if onBootEngine != nil {
		onBootEngine(b.runtimeEngine)
	}
}

var onBootEngine func(*engine)

// sessionPreviewHandler is the sessions module's preview server, or nil when the
// module is not running, which leaves the preview prefix unmounted.
func sessionPreviewHandler(m *sessions.Module) http.Handler {
	if m == nil {
		return nil
	}
	return http.HandlerFunc(m.ServePreviewHTTP)
}

// scheduledPump is a leader-gated pump boot registers on the runtime scheduler.
type scheduledPump interface{ register(*runtime.Runtime) error }

// backupStoreValues is every value the engine's sealed store holds, and every value a session's
// run keeps sealed (sessions.KeptRunValues: the very value it was handed, whatever became of the
// server's environment or the store since), opened for a backup to mask out of the copies it
// carries of the tools' homes. The backup records itself once, with the store's count
// (dr.backup.created); the openings are not recorded one by one.
func (b *bootState) backupStoreValues(ctx context.Context) ([][]byte, int, error) {
	var values [][]byte
	read := 0
	if b.secretStore != nil {
		var err error
		read, err = b.secretStore.OpenEveryForMasking(ctx, func(v []byte) {
			values = append(values, bytes.Clone(v))
		})
		if err != nil {
			return values, read, err
		}
	}
	kept, err := sessions.KeptRunValues(ctx, b.cfg.DataDir, b.secretSealer)
	return append(values, kept...), read, err
}

// warnPasswordlessAccounts logs every active account that has no password (signing in only
// through an identity provider), with the host-local step that gives it one, so no account
// is locked out in silence on a Community node. Read-only: safe on both leaders and standbys.
func warnPasswordlessAccounts(ctx context.Context, authr *auth.Authenticator, log *slog.Logger) error {
	accounts, err := authr.PasswordlessAccounts(ctx)
	if err != nil {
		return err
	}
	for _, u := range accounts {
		log.Warn("this account signs in only through an identity provider, which Olivares AI Community does not carry; give it a password on this host",
			"user_id", u.ID.String(), "step", passwordRecoveryStep)
	}
	return nil
}

// scheduleLiveEdition returns the live license edition for K3 recurring session schedules,
// defaulting closed to Community when no licensed edition port is bound.
func scheduleLiveEdition() string {
	if thisEdition.grantEdition != nil {
		return thisEdition.grantEdition()
	}
	return license.EditionCommunity
}
