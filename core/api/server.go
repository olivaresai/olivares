// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api/ratelimit"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/metrics"
	"github.com/olivaresai/olivares/core/model"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
	"github.com/olivaresai/olivares/core/residency"
	"github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/updatecheck"
)

// BuildInfo is the running binary's self-reported build identity, not a signature attestation.
type BuildInfo struct {
	Commit string `json:"commit"`
	Date   string `json:"date"`
	OS     string `json:"os"`
	Arch   string `json:"arch"`
}

// Options configures a Server. Store, Authenticator, Authorizer, Signer and
// SetupToken are required.
type Options struct {
	Store         store.Store
	Authenticator *auth.Authenticator
	// OSAccounts is the physical account/PAM adapter; nil uses the native OS.
	OSAccounts auth.OSAccounts
	Authorizer *auth.Authorizer
	Signer     *audit.Signer
	SetupToken *secure.SetupToken
	// AfterSetup, when set, runs once first-boot setup has just created the first
	// administrator and organization (the composition root leaves the data
	// directory owner's CLI credential there). It cannot fail the setup request.
	AfterSetup func(context.Context)
	// HostAdmin, when set, is the appliance's one-shot creation of the host administrator
	// (POST /v1/setup/host-admin). Nil everywhere but a seedless appliance image: the route
	// then answers 501 and setup consumes its token as it always has.
	HostAdmin HostAdmin
	Logger    *slog.Logger
	Clock     model.Clock
	Build     *BuildInfo
	Version   string
	// Edition is the build edition of this binary ("community" for the default AGPL
	// build), reported by server-info so the console shows only the controls this build
	// can serve. It is a build fact, never a license or entitlement input (LICENSING.md).
	// Empty omits the field.
	Edition string
	// AuthorizationRecorder persists final PDP writes and denials after request transactions close.
	AuthorizationRecorder AuthorizationDecisionRecorder
	// LicensePublicKey and LicenseBlob are informational only; the API never
	// gates on them (LICENSING.md). They populate the license status in server-info.
	LicensePublicKey ed25519.PublicKey
	LicenseBlob      string
	// Modules are the API modules whose routes are mounted under /v1/m/<ns>/.
	Modules []Module
	// NotEnabledModules are the namespaces of Modules this node does not run (its
	// module profile). Their permissions stay declared, so roles and grants keep
	// their meaning, but every route under /v1/m/<ns>/ answers 404
	// module_not_enabled, and server-info lists them for the console. It is the fixed
	// form of ModuleEnabled and is ignored when ModuleEnabled is set.
	NotEnabledModules []string
	// ModuleEnabled answers, per request, whether the module with this namespace runs
	// now. Every module's routes stay mounted and the answer gates them, so a module
	// can be turned on or off without rebuilding the server. nil with no
	// NotEnabledModules runs every module.
	ModuleEnabled func(namespace string) bool
	// CommunicationReady reports whether the session communication plane is
	// effective on this node; server-info carries it so the console shows or hides
	// the communication screens without asking a route that answers 503. nil
	// omits the fact.
	CommunicationReady func(context.Context) bool
	// UnconditionalGrants reports the permissions a principal holds by an authored
	// grant that no resource condition gates, so /v1/auth/whoami can report authority
	// the ROLE does not carry. It is the reporting counterpart of the
	// ScopedAuthorizer wired into the Authorizer: that one DECIDES a request, this one
	// only describes what the console may offer, and neither derives the other's answer.
	// nil leaves whoami reporting the role-derived set exactly as before.
	UnconditionalGrants auth.UnconditionalGrantReporter
	// Federation is the SSO provider backing the /v1/auth/federation endpoints. nil
	// defaults to auth.NoFederation (every SSO request returns 501
	// sso_not_configured). Since the single-IdP OIDC/SAML provider is open-core
	// (core/auth/federation), so the base AGPL build DOES link go-oidc/gosaml2 and
	// does real single-IdP login; the reserved multi-IdP line is wired separately.
	Federation auth.Federation
	// Ingest, when set, enables the collector→core IngestService on the gRPC
	// server (CB-1 option C): pushed observations are authorized (ingest:write)
	// and lifted onto the event bus through it. nil leaves ingest unavailable
	// (single-node engines need no inbound ingest — their sources run in-process).
	Ingest ObservationPublisher
	// Metrics is the Prometheus exposition registry backing /metrics (OBS-06). nil
	// makes New build a default registry, so the composition root needs no wiring;
	// a caller (or a test) may inject one to assert on the exposed series.
	Metrics *metrics.Registry
	// Tracing is the engine-side W3C Trace Context provider (OBS-03). When set, an
	// ingress middleware extracts the inbound traceparent (continuing the caller/mesh
	// trace) so audit events and the engine→Claude hop share one trace. nil disables
	// the trace middleware (the engine runs untraced) — a missing collector never
	// breaks a request (the provider itself degrades to no-op).
	Tracing *obstrace.Provider
	// RateLimit configures the inbound per-tenant/per-endpoint-class rate limiter
	// (OPS-5). nil leaves the limiter OUT of the chain — so an embedder or a
	// test that does not opt in is unmetered (and existing harnesses are unchanged).
	// The PRODUCTION fail-closed guarantee lives in the composition root, which always
	// supplies a config (default: enforce, built-in tiers). The limiter binds the
	// shared metrics registry, so it is built here (not by the caller).
	RateLimit *ratelimit.Config
	// Residency is this instance's multi-region residency registry. When it
	// enforces (a home region is configured) the org-provisioning handler validates
	// a tenant's region pin against it. nil/non-enforcing = single-region mode: a
	// pin request is rejected (you cannot promise residency without --region).
	Residency *residency.Registry
	// KeyCustody is the non-secret boot-time custody inventory exposed to
	// /v1/console/keys. The composition root supplies public keys, fingerprints,
	// custody provenance, and sealer presence only; private/symmetric material
	// must never enter this value. The zero value yields an honest empty list.
	KeyCustody KeyCustodyInfo
	// BusStats is the optional event-bus introspection seam used by the privileged
	// console snapshot and the coarse public ingest status. nil preserves the
	// historical store-derived ingest status for embedders that do not expose bus
	// statistics.
	BusStats eventbus.StatsProvider
	// TLSCertNotAfter returns the expiry of the certificate currently served by
	// the listener. It is an accessor (rather than a boot-time value) so certificate
	// reloads are reflected without rebuilding the API server. nil/ok=false omits
	// TLS expiry from the health summary.
	TLSCertNotAfter func() (time.Time, bool)
	// CoreEntityResolver reads the authorization facts of a CORE row for a module
	// route that declares EntityRef.CoreKind (V269 / COCKPIT-02 §3). nil is fine for
	// every deployment whose modules declare none; a route that DOES declare one and
	// finds this nil refuses to mount, rather than authorizing without its lineage.
	CoreEntityResolver CoreEntityAuthorizationResolver

	// PrincipalEvidenceProducer installs the sealed, windowed directory-epoch fact the evidence
	// path needs before it can say anything but "unknown" about a principal.
	//
	// ⛔ ITS ABSENCE IS A REFUSAL TO START WHEN ANY GOVERNED ROUTE IS REGISTERED, and that is not
	// caution. Without it AuthorizeRoute can never mint a witness, so every governed route answers
	// 503 to everyone, forever — and 503 reads like an outage, not like a missing dependency. A
	// refusal at boot names the precondition instead of leaving it to be diagnosed in production.
	//
	// ⛔ AND IT IS AN INTERFACE, NOT A BOOL. A bool would let anyone declare the dependency
	// satisfied by editing configuration; a producer cannot be brought into existence that way.
	// The guard relaxes by PRESENCE, and its mutant — remove the producer, the server refuses to
	// start — is what keeps that honest.
	PrincipalEvidenceProducer PrincipalEvidenceProducer
	// Recorder is the privileged-session recording seam (SEC-G5). When set,
	// every module route is gated and captured through it (recording.go). nil
	// leaves module routes unrecorded — existing embedders and tests unchanged;
	// the production composition root always wires the recording module.
	Recorder SessionRecorder
	// WebAuthn pins the relying party for the privileged-login ceremonies
	//. Zero value = derive per request from the proxy-aware external URL
	// (single-node default); pinning it makes registered credentials survive a
	// rename of the panel host only if the RP ID stays constant.
	WebAuthn auth.WebAuthnRP
	// WebAuthnUnusable states that this deployment HAS a declared console address
	// and that address cannot be a relying party (an IP, or a name the verifier
	// refuses). It is an explicit unavailable outcome and not a fallback: without
	// it, an operator who declared "https://10.0.0.7:8443" would silently get a
	// relying party derived from whatever Host header arrived, which is an
	// authentication authority nobody chose. Ceremonies answer the typed 503.
	//
	// It is mutually exclusive with a pinned WebAuthn: a pin that validated is a
	// usable relying party by construction.
	WebAuthnUnusable bool
	// WebAuthnExplicit states that the pinned WebAuthn is the explicit relying party of the
	// deployment (OLIVARES_WEBAUTHN_RPID with its origins), not one derived from the console's
	// address: a change of the saved address then leaves the passkeys' relying party as it is.
	WebAuthnExplicit bool
	// PIV configures the PIV/CAC client-certificate route.
	// nil = not configured: the status endpoint reports the honest 501 seam and
	// elevation is refused (fail-closed).
	PIV *auth.PIVConfig
	// InviteSender delivers onboarding invitation links by email, to the
	// invitee's address only. nil makes invite mode answer 409
	// invite_delivery_unavailable unless the administrator asks for delivery
	// "link", which returns the token once to that session (handlers_onboarding.go).
	InviteSender InviteSender
	// Standing is the port fenced module writers read a referenced account's
	// standing through (ModuleContext.Standing). nil uses the Authenticator.
	Standing auth.StandingReader
	// Census is the store's closed registry, read before the service guards wrap
	// the store and hide it (cmd/olivares/boot.go). The workspace contents route
	// counts every kind it declares with workspace lineage. nil makes that route
	// answer 501.
	Census store.CompositionCensus
	// FederationService is the MANAGED SSO config service: it backs the
	// console SSO config endpoints AND resolves the live provider for login (so
	// SSO is store-driven, not env-only). When set it supersedes Federation for the
	// login round-trip. nil leaves login on the static Federation provider and the
	// console SSO config endpoints answer 501 (managed config unavailable) — the
	// behavior for an embedder/test that has not opted in.
	FederationService *auth.FederationService
	// SecretStore is the runtime secret store: it backs the console/CLI
	// secret CRUD endpoints (/v1/console/secrets). Superadmin + AAL3 gated; secrets
	// are sealed at rest and never returned (only a non-secret hint). nil leaves the
	// secret endpoints answering 501 (an embedder/test that has not opted in).
	SecretStore *auth.SecretStore
	// SourceRoster is the live connector/source reconfiguration surface: it
	// backs the console/CLI source CRUD and the /v1/console/runtime/reload trigger
	// that adds/removes/rotates connectors in the running engine without a restart.
	// Superadmin + AAL3 gated. nil leaves those endpoints answering 501.
	SourceRoster SourceRoster
	// ContentDiff reads a bounded git-host content diff for
	// GET /v1/console/sources/diff. nil answers 501 until the composition
	// root attaches a reader.
	ContentDiff ContentDiffReader
	// ConnectorOnboarding is the console connector-onboarding surface: the
	// descriptor catalog + sealed-credential CRUD + connectivity test that lets an
	// operator add a connector AND its credentials from the console (sealing inline
	// secrets into the store and persisting reference-only source rows via).
	// Superadmin-gated; writes/test need AAL3. nil leaves those endpoints 501.
	ConnectorOnboarding ConnectorOnboarding
	// NotifyDestinations is the console surface for Slack and Teams notification
	// destinations (notify_destinations.go). Superadmin-gated; writes/test need AAL3.
	// nil leaves those endpoints 501.
	NotifyDestinations NotifyDestinations
	// MCPGateway manages tenant-owned upstreams; writes/test require tenant admin and AAL3.
	MCPGateway        MCPGatewayService
	MCPGatewayRuntime MCPGatewayRuntime
	// SessionPreview serves SessionPreviewPathPrefix: a browser preview of a port a
	// live session listens on, authorized only by the token in its path. nil
	// leaves the prefix unmounted.
	SessionPreview http.Handler
	// KnowledgeStatus exposes the composition-root knowledge-plane posture (embedder
	// kind and whether retrieval is semantic) to /status and the console summary.
	// nil reports an unwired local-hash posture so the degraded state stays visible.
	KnowledgeStatus KnowledgeStatusProvider
	// StatusComponents adds to GET /status the components of the modules this edition
	// serves. It answers an unauthenticated read, so it bounds its own work. nil adds none.
	StatusComponents func(ctx context.Context) []StatusComponent
	// License is the live edition/license surface: install/observe/HOT-APPLY a
	// commercial license without a restart, backing /v1/console/license and the live
	// server-info status. Superadmin-gated; writes need AAL3. nil leaves those console
	// endpoints 501 and server-info falls back to the static LicenseBlob below. It is
	// pure edition plumbing — it NEVER gates a feature on the license (LICENSING.md).
	License LicenseService
	// Activation is the enterprise activation surface: the console reads
	// per-add-on state and enables/disables a preset. nil (community build) = the
	// /v1/console/activation endpoints answer 501, the honest not-wired seam.
	Activation ActivationService
	// Departments is the Business organization-structure surface (departments.go).
	// nil (community build) = the department move and the group placement answer 501.
	Departments DepartmentService
	// DepartmentPlacement reads department evidence for a refused workspace
	// assignment (departments.go). It is used only beside Departments.
	DepartmentPlacement DepartmentPlacement
	// Reach answers what a person reaches, list by list, each from the module that
	// enforces it (reach.go). The composition root fills it, since only it can ask
	// every module. nil = GET /v1/console/reach answers 501.
	Reach ReachReader
	// ReachBusiness is the Business half of that read: a group's and a department's
	// reach, and a person's connections and shared vaults. nil (the Community build) =
	// those subjects answer 403 edition_required and those lists are left out.
	ReachBusiness ReachBusiness
	// ConsoleAppearance is the console's styling and the organization's branding
	// (console_appearance.go). nil (the Community build) = their routes answer 403
	// edition_required.
	ConsoleAppearance ConsoleAppearance
	// ModuleSelection reads and changes which optional modules the engine runs
	// (/v1/console/modules). nil = the endpoints answer 501.
	ModuleSelection ModuleSelectionService
	// Updates is the Updates page (/v1/console/updates): the installed and newest
	// version, and the apply that runs `olivares upgrade`. nil = the endpoints answer 501.
	Updates             UpdateService
	TracingSettings     TracingSettingsService
	SessionIdleSettings SessionIdleSettingsService
	// SessionIdleStats counts the idle policy's stops since a time, over the served
	// tenants. nil leaves last_7_days out of the idle-stop read.
	SessionIdleStats func(context.Context, time.Time) (SessionIdleStopStats, error)
	// HostMetrics reads the host the engine runs on (/v1/system/host). nil = the endpoint answers 501.
	HostMetrics HostMetricsService
	// JobsNotRunning lists the background jobs this node does not run and why;
	// server-info carries them so the console can say so. nil omits the fact.
	JobsNotRunning func() []JobNotRunning
	// DataDirectory is what this server has to say about the data directory that the servers
	// of one database share; GET /status carries it. nil: nothing.
	DataDirectory func() DataDirectoryNotice
	// DocumentConversionUnavailable returns a machine-readable code
	// ("converter_missing" or "confinement_unavailable") when local document
	// conversion cannot run on this host, or "" when available. Returned on the
	// unauthenticated /v1/server-info surface: must never contain paths or layout hints.
	DocumentConversionUnavailable func() string
	// UpdateStatus is the OTA update-availability probe: a nil-safe accessor
	// returning the latest cached update check for the console indicator. nil (or an
	// air-gapped deployment with no update endpoint) leaves the health summary's
	// `update` field absent — silence, never an error (docs/UPGRADE-AND-ROLLBACK.md).
	UpdateStatus func() updatecheck.Status
	// UpdateRefresh runs one OTA check immediately and returns its fresh status.
	// nil is the honest air-gapped/not-configured seam: the console check-now
	// endpoint answers 501 and performs no outbound request.
	UpdateRefresh func(context.Context) updatecheck.Status
	// AutomaticUpdates says whether this server takes releases by itself, read from local files and
	// timers only. nil leaves the health summary's `automatic_updates` field absent.
	AutomaticUpdates func() AutomaticUpdates
	// EffectiveConfig returns a fresh, already-redacted projection of the
	// production config registry. It is evaluated per request so enterprise
	// activation overlays remain live. nil yields an honest empty projection.
	EffectiveConfig func() []EffectiveConfigEntry
	ConsoleExposure func() (ConsoleExposure, error)
	// ServerAddress is the console address this engine runs on, and whether a flag or
	// the environment set it (then a saved address does not apply). nil reports none.
	ServerAddress func() (origin string, setByDeployment bool)
	// RequestRestart asks the serving engine to restart itself; nil when it cannot.
	RequestRestart func(reason string) error
	// EffectiveConfigViolations returns the current sorted unknown OLIVARES_* env
	// keys. Values never cross this seam. nil yields an empty violation list.
	EffectiveConfigViolations func() []string
	// SupportBundleRedact and SupportBundleContainsSensitive are the canonical
	// redaction functions of core/sensitivity, supplied by the composition root as
	// function seams.
	// If absent, the server omits free-text log/secret metadata and uses a
	// conservative final guard rather than emitting content it cannot scrub.
	SupportBundleRedact            func(string) (string, int)
	SupportBundleContainsSensitive func(string) bool
	// MetricsAuth configures application-level access control on /metrics:
	// optional bearer token and/or CIDR allowlist layered on top of the existing
	// network-level controls (bind address, NetworkPolicy). nil ⇒ unauthenticated
	// (the historical default). A malformed CIDR makes New fail fast.
	MetricsAuth *MetricsConfig
	// AuthZen configures the AuthZEN/access-review surface EXPOSURE: disable the
	// whole surface, just the reverse-query searches, or the export; and/or confine it
	// to an intra-cluster network (AuthZenConfig). nil ⇒ fully enabled with no network
	// restriction — the per-call bearer + authz:read/authz:admin + AAL3 gates still
	// apply. A malformed CIDR makes New fail fast.
	AuthZen *AuthZenConfig
	// EMAGrant is the EMA jwt-bearer grant handler: validates an ID-JAG
	// assertion and mints an audience-bound at+jwt for the target MCP server.
	// nil leaves the /v1/auth/token endpoint responding unsupported_grant_type
	// for jwt-bearer requests (deny-closed — EMA is an opt-in enterprise feature).
	EMAGrant *auth.EMAGrant //nolint:staticcheck // SA1019: the server keeps serving the deprecated EMA grant while this release series supports it
	// AuthZenPrincipals overrides the candidate-principal SOURCE for the reverse
	// queries / access-review export. nil ⇒ the Authenticator (LIVE enumeration — the
	// no-divergence default). An enterprise build may inject a materialized population
	// source (PrincipalEnumerator); decisions still go live through Authorize.
	AuthZenPrincipals PrincipalEnumerator
	// DR configures the disaster-recovery console surface: backup trigger,
	// list, download, restore, and schedule endpoints under /v1/console/dr/. When
	// set the console can manage DR bundles directly; nil leaves those endpoints
	// answering 501 (an embedder/test that did not opt in).
	DR *DRConfig
	// LeaderRouteGate arms the HA leader-routing backstop (stage-2): every
	// application route re-checks Leader().IsLeader() and answers the retryable 503
	// not_leader on a standby, while the operational endpoints stay reachable
	// (middleware.go leaderGate). It exists because the leader-routing layout makes
	// standbys Pod-Ready — and therefore reachable — so the Pod label that selects
	// the leader Service can be briefly stale. false (the default) leaves behavior
	// exactly as it was: an embedder, a single-node engine and a legacy HA
	// deployment (standbys drained by /readyz) are unaffected.
	LeaderRouteGate bool
	// EditionRouteGate is asked, once the caller is authenticated, about the route the
	// router will serve: its method and its pattern as registered under /v1 (for example
	// "POST", "/v1/m/deploy/definitions/{id}/apply"). Its error answers the request in place
	// of the route, as StoreErrorBody renders it (the edition's license refusal is 403
	// addon_requires_license with the shared add-on sentence). An
	// anonymous request is not asked about, so the route's own authentication answers it.
	// Every caller of Handler passes it, the listener and the engine's in-process callers
	// alike. nil (the default, and Community) asks nothing.
	EditionRouteGate func(method, pattern string) error
	// RegisteredRouteGate checks every matched route, read or write, before
	// dispatch, including routes which authenticate their caller inside the
	// protocol. When set it answers in place of EditionRouteGate in the request
	// chain: the build that sets it places each route in its own table and refuses
	// an unlisted one. Namespace probes and in-handler checks still ask
	// EditionRouteGate.
	RegisteredRouteGate func(method, pattern string) error
	// GrantEdition reports the live licensed edition for the handlers whose edition the
	// request decides: access requests and approvals, and the token exchange
	// (handlers_tokenexchange.go). Without this port they answer as Community does:
	// new requests and approvals are refused, and of the token exchanges only a person's
	// own token for this server is served.
	GrantEdition func() string
	// LogBroker is the engine-log viewer surface: a ring-buffer slog.Handler
	// that captures log entries and broadcasts them via SSE to the console log
	// viewer. When set the console can stream and query engine logs in real time;
	// nil leaves /v1/console/logs/* answering 501.
	LogBroker *LogBroker
}

// Server is the engine's HTTP API. Build it with New, mount it with Handler or
// run it with a hardened http.Server from NewHTTPServer.
type Server struct {
	st                    store.Store
	authr                 *auth.Authenticator
	osAccounts            *auth.OSAccountBindings
	authz                 *auth.Authorizer
	authorizationRecorder AuthorizationDecisionRecorder
	signer                *audit.Signer
	setupTok              *secure.SetupToken
	hostAdmin             HostAdmin
	hostAdminMu           sync.Mutex
	afterSetup            func(context.Context)
	afterSetupTenant      atomic.Pointer[func(context.Context, model.TenantID)]
	log                   *slog.Logger
	clock                 model.Clock
	build                 *BuildInfo
	version               string
	edition               string
	// stall is the longest gap between two body reads or two reply writes of an
	// API request; zero is clientStallTimeout (stallDeadlines).
	stall time.Duration
	// tlsPin answers the --pin-sha256 value of the certificate this engine serves now, or
	// "" (plain HTTP, or no certificate). Set by serve before the listener starts.
	tlsPin func() string
	// confinement answers the isolations the session runner accepts on this node, for the
	// security posture (SetConfinement); nil until the composition root wires it.
	confinement func() Confinement
	// confineProbe is the folder-confinement probe the posture reports; nil is
	// confine.Probe (SetConfinementProbe).
	confineProbe func() confine.State
	// enforcementPoints answers the places this node enforces a decision and the ledger
	// actions their blocks write, for the security posture (SetEnforcementPoints); nil
	// until the composition root wires it.
	enforcementPoints func() []EnforcementPoint
	// componentEvidence is the supply-chain read's components, evidence and trust; nil
	// answers 503.
	componentEvidence *ComponentEvidence
	// localCA answers the public certificate and fingerprint of the local CA that signed
	// the served certificate. Set by serve before the listener starts (SetLocalCA).
	localCA func() ([]byte, string, bool)
	// caScope answers the names the local CA is limited to, and whether it is limited at all
	// (SetLocalCAScope); replaceCA retires the local CA so the next start makes a limited one
	// (SetLocalCAReplacer).
	caScope    func() ([]string, bool, bool)
	replaceCA  func(withServerKey bool) error
	caRotation func() (time.Time, bool)
	// coverAddress makes a new local CA for a saved server address the one served does not cover
	// (SetLocalCAAddressCover).
	coverAddress func(host string) (secure.CAReplacement, bool, error)
	// caUncovered answers the names this server serves that its kept local CA does not permit
	// (SetLocalCAUncovered): what makes an administrator's replacement available.
	caUncovered    func() []string
	serverAddress  func() (string, bool)
	requestRestart func(string) error
	// listenPort is the console listener the port route moves (SetListenPort).
	listenPort       atomic.Pointer[ListenPortControl]
	listenPortSaveMu sync.Mutex
	// serverCert answers the served certificate and changes it: a company certificate an
	// administrator uploads, or the server's own authority again (SetServerCertificate).
	serverCert *ServerCertificateControl
	// serverACME is the certificate the server obtains and renews by ACME DNS-01 (SetServerACME).
	serverACME *ServerACMEControl
	// previewsHidden: the console navigation of this installation lists the first
	// job only. Set by serve before the listener starts.
	previewsHidden bool
	licensePub     ed25519.PublicKey
	licenseBlob    string

	ingest ObservationPublisher
	// ingestOver is closed by EndIngest: every Push ends then.
	ingestOver chan struct{}
	endIngest  sync.Once

	fed auth.Federation
	sso *ssoFlowStore
	// ssoAdmission is the edition's last word on a sign-in CompleteSSO admitted, before
	// its token leaves the server (the licensed build admits a Global sign-in into the
	// sole organization). Its refusal withdraws the session it was given and says why;
	// the callback answers it as every other refusal. Set before the first request.
	ssoAdmission func(ctx context.Context, id auth.FederatedIdentity, ip string, sess model.AuthSession, resolved auth.ResolvedIdP) error

	// Metrics (OBS-06): the registry plus the handles the hot paths increment.
	metrics    *metrics.Registry
	mReqTotal  *metrics.Counter
	mReqDur    *metrics.Histogram
	mInflight  *metrics.Gauge
	mIngestObs *metrics.Counter
	mIngestDur *metrics.Histogram
	mIngestRej *metrics.Counter
	mGRPCTotal *metrics.Counter
	mGRPCDur   *metrics.Histogram
	mLogin     *metrics.Counter

	// trace (OBS-03): the W3C Trace Context provider whose ingress middleware
	// continues the caller's trace; nil leaves the engine untraced.
	trace *obstrace.Provider

	// rl: the inbound rate limiter; nil leaves the limiter middleware and the
	// gRPC rate-limit hook disabled (no metering).
	rl *ratelimit.Limiter
	// revealRL meters each person's reveals of vault items (handleRevealSecret); always set.
	revealRL *ratelimit.Limiter
	// routeResponseHeaders is the ROUTE-SPECIFIC response metadata declared at
	// registration, keyed by "METHOD <full router pattern>". It is resolved by
	// routeResponseMetadata BEFORE the authenticating and rate-limiting middlewares
	// can answer, which is the only way a route-level declaration reaches a refusal
	// written before chi routes the request. Empty for every route that declares
	// nothing, which is all of them by default.
	routeResponseHeaders map[string]map[string]string
	// routeDescriptors is the ENGINE's private record of declared core creations and module routes it
	// mounted, keyed by "METHOD <full spec path>" (capabilities_registry.go). It is
	// written ONLY during router construction, inside New, and read only afterwards from the
	// self capability projection — so a served request can never give a route a
	// description it did not declare.
	routeDescriptors map[string]routeDescriptor
	// residency: the multi-region residency registry; nil/non-enforcing in
	// single-region mode. Used to validate a tenant's region pin at provisioning.
	residency *residency.Registry
	// keyCustody is a detached copy of the non-secret boot inventory.
	keyCustody KeyCustodyInfo
	// busStats is the optional event-bus snapshot provider. noteIngestLoss
	// serializes on busStatusMu: the previous snapshot, and when a loss counter
	// last increased.
	busStats        eventbus.StatsProvider
	busStatusMu     sync.Mutex
	busLastStats    eventbus.Stats
	busLossAt       time.Time
	busHasLastStats bool
	// tlsCertNotAfter reads the live listener certificate expiry (including
	// reloads); nil means the API does not know of a TLS certificate.
	tlsCertNotAfter func() (time.Time, bool)
	// recorder: the privileged-session recording seam; nil leaves module
	// routes unrecorded (recording.go).
	recorder SessionRecorder
	// coreEntityResolver (V269): reads the authorization facts of a core row for a
	// module route that declares EntityRef.CoreKind; nil = no such route may mount.
	coreEntityResolver CoreEntityAuthorizationResolver

	// principalEvidence is the producer the governed door needs; nil is a refusal to mount a
	// governed route (checkGovernedRoutesHaveEvidence), not a degraded mode.
	principalEvidence PrincipalEvidenceProducer
	// standingResolver and standingAuthenticator replace the authenticator for the standing
	// watch (standing_watch.go) in tests that stand for a store that cannot answer; nil in
	// production.
	standingResolver      func(context.Context, auth.PrincipalRef, model.TenantID) (auth.Principal, error)
	standingAuthenticator func(context.Context, string) (auth.Principal, error)
	// webauthn: the pinned relying party; zero = per-request derivation.
	webauthn auth.WebAuthnRP
	// webauthnUnusable: the declared console address cannot be a relying party, so
	// ceremonies refuse deny-closed instead of deriving one from the request.
	webauthnUnusable bool
	// webauthnExplicit: see Options.WebAuthnExplicit.
	webauthnExplicit bool
	// machinePasskeyName: this machine's own name a passkey can hold (SetMachinePasskeyName),
	// named as where passkeys work while no address is declared.
	machinePasskeyName string
	// piv: the PIV/CAC client-cert route config; nil = not configured.
	piv *auth.PIVConfig
	// inviteSender: onboarding-invite email delivery; nil = invite mode is
	// refused (409 invite_delivery_unavailable).
	inviteSender InviteSender
	// standing is the port every module route's fenced writer reads through.
	standing auth.StandingReader
	// census lists the kinds the workspace contents route counts; nil = 501.
	census store.CompositionCensus
	// fedSvc: the managed SSO config service; when set, login resolves its
	// provider through it (store-driven) and the console SSO config endpoints use
	// it. nil = login on the static fed and config endpoints report unavailable.
	fedSvc *auth.FederationService
	// secretStore: the runtime secret store backing /v1/console/secrets.
	// nil = the secret endpoints answer 501 (not opted in).
	secretStore *auth.SecretStore
	applianceDR bool
	// sourceRoster: the live source-reconfiguration surface backing the
	// source CRUD + /v1/console/runtime/reload. nil = those endpoints answer 501.
	sourceRoster SourceRoster
	// contentDiff (J10-S1): bounded git-host content diff. nil = 501.
	contentDiff ContentDiffReader
	// connectorOnboarding: the console connector-onboarding surface backing
	// the descriptor catalog + sealed-credential CRUD + test under
	// /v1/console/connectors. nil = those endpoints answer 501.
	connectorOnboarding ConnectorOnboarding
	// notifyDestinations backs /v1/console/notify-destinations. nil = 501.
	notifyDestinations NotifyDestinations
	mcpGateway         MCPGatewayService
	mcpGatewayRuntime  MCPGatewayRuntime
	sessionPreview     http.Handler
	// knowledgeStatus is the no-secret, process-level knowledge-plane posture.
	knowledgeStatus  KnowledgeStatusProvider
	statusComponents func(ctx context.Context) []StatusComponent
	// updateStatus returns the latest cached OTA update check; nil when
	// update checking is not configured (air-gap) — the console shows no indicator.
	updateStatus func() updatecheck.Status
	// updateRefresh performs a fresh OTA check for the explicit console check-now
	// route; nil is the honest unconfigured/air-gap seam.
	updateRefresh func(context.Context) updatecheck.Status
	// automaticUpdates is whether this server takes releases by itself; nil leaves it out.
	automaticUpdates func() AutomaticUpdates
	// effectiveConfig/effectiveConfigViolations are live composition-root
	// projections of the cmd-owned config registry and activation overlay.
	effectiveConfig           func() []EffectiveConfigEntry
	consoleExposure           func() (ConsoleExposure, error)
	effectiveConfigViolations func() []string
	// supportBundleRedact/supportBundleContainsSensitive are the canonical text
	// scrubber and final fail-closed guard supplied by the composition root.
	supportBundleRedact            func(string) (string, int)
	supportBundleContainsSensitive func(string) bool
	// license: the live edition/license surface backing /v1/console/license and
	// the live server-info status. nil = those endpoints answer 501 and server-info
	// falls back to the static licenseBlob. Pure edition plumbing (LICENSING.md).
	license LicenseService
	// activation: the enterprise activation surface; nil = the console
	// activation endpoints answer 501 (community build / not opted in).
	activation  ActivationService
	departments DepartmentService
	placement   DepartmentPlacement
	// reach answers what a person reaches (reach.go); nil = the read answers 501.
	// reachBusiness is its Business half; nil = a group's and a department's reach
	// answer the edition refusal.
	reach         ReachReader
	reachBusiness ReachBusiness
	// appearance is how the edition lets the console look (console_appearance.go); nil =
	// its routes answer the edition refusal.
	appearance ConsoleAppearance
	// workspaceAdmin answers "administers this department" (a mounted module's
	// WorkspaceAdministration); nil = only the owner creates under a parent.
	workspaceAdmin   WorkspaceAdministration
	departmentReader DepartmentReader
	// moduleSelection is the module selection surface (nil = 501).
	moduleSelection ModuleSelectionService
	updates         UpdateService
	// requests counts the requests answered per minute over the last day (the
	// installation figures of the health summary).
	requests requestWindow
	// lastUpdateCheck is the Updates page's last channel check in this process (nil
	// until one ran), so a plain read answers from it and asks the network nothing.
	lastUpdateCheck     lastUpdateCheck
	tracingSettings     TracingSettingsService
	sessionIdleSettings SessionIdleSettingsService
	sessionIdleStats    func(context.Context, time.Time) (SessionIdleStopStats, error)
	hostMetrics         HostMetricsService
	// jobsNotRunning is Options.JobsNotRunning.
	jobsNotRunning func() []JobNotRunning
	// dataDirectory is Options.DataDirectory.
	dataDirectory func() DataDirectoryNotice
	// documentConversionUnavailable is Options.DocumentConversionUnavailable.
	documentConversionUnavailable func() string
	// emaGrant: the EMA jwt-bearer grant handler; nil = EMA not configured
	// (deny-closed: the token endpoint refuses jwt-bearer requests).
	emaGrant *auth.EMAGrant //nolint:staticcheck // SA1019: the server keeps serving the deprecated EMA grant while this release series supports it
	// metricsGate: application-level access control on /metrics; nil ⇒
	// unauthenticated (the historical default, safe behind a trusted network).
	metricsGate *metricsGate
	// authzen: the parsed AuthZEN/access-review exposure gate; nil ⇒ fully
	// enabled, no network restriction (auth + permission gates still apply).
	authzen *authzenGate
	// authzenPrincipals: the candidate-principal source for reverse queries;
	// defaults to authr (live enumeration — the no-divergence default).
	authzenPrincipals PrincipalEnumerator
	// drSvc: the disaster-recovery console surface; nil = the DR endpoints
	// answer 501 (not opted in).
	drSvc *drService
	// logBroker: the engine-log viewer surface; nil = the log endpoints
	// answer 501 (not opted in).
	logBroker *LogBroker
	// leaderRouteGate (stage-2): when true, application HTTP routes and gRPC
	// methods re-check leadership and answer 503 not_leader on a standby. Off by
	// default — only the leader-routing HA layout arms it.
	leaderRouteGate bool
	// editionRouteGate: Options.EditionRouteGate (nil keeps editionRoutes out of the chain).
	editionRouteGate    func(method, pattern string) error
	registeredRouteGate func(method, pattern string) error
	grantEdition        func() string
	// routelessNamespaces are the module namespaces mounted without a route of their own
	// (the placeholder of a module this build does not carry, an event consumer). Set once
	// by mountModules; server-info's placement reads it, since such a namespace reads
	// nothing below its edition (editionNamespace).
	routelessNamespaces map[string]bool
	// leafRoutes and mountPrefixes record every walked method+pattern and strict parent
	// subrouter prefix on s.mux at boot (chi.Walk skips mALL|mSTUB Mount nodes), so
	// editionRoutes treats an unmounted method on a chi subrouter mount stub as unmatched
	// without failing open for any hypothetical non-subrouter Mount handler.
	leafRoutes    map[string]bool
	mountPrefixes map[string]bool
	// deprecations: the route-deprecation table indexed for the request
	// hot path; empty keeps the deprecationHeaders middleware out of the chain.
	// mux is the built router, kept so the deprecation writer can resolve the
	// route pattern of a response written BEFORE routing (auth/rate-limit/setup
	// gate). The stable OpenAPI document is built lazily on the first
	// GET /openapi.json from the deprecation table New indexed (per-Server, so a
	// test-swapped table is honored without paying OpenAPI construction on every
	// Server creation).
	deprecations map[string]RouteDeprecation
	mux          *chi.Mux
	// openapiBetaDoc is the BETA module-route contract, distinct from the
	// stable document (openapiStableDoc). It is built LAZILY on the first GET /openapi.beta.json
	// (betaOnce) rather than in New: it is a large document (the whole module
	// surface) and most server lifetimes — boot, and the many test harnesses —
	// never request it, so eager construction was pure overhead on every startup.
	// openapiBetaPublished is openapiBetaDoc as this build publishes it, built once on the
	// first GET /openapi.beta.json. openapiBetaDoc stays whole: the session tools read it.
	modules              []Module
	betaOnce             sync.Once
	openapiBetaDoc       map[string]any
	betaPublishedOnce    sync.Once
	openapiBetaPublished map[string]any
	// openapiStableDoc is the core document plus the promoted module operations
	// (stable_module_operations.go), built lazily like the beta document;
	// openapiStablePublished is it as this build publishes it (PublishedOpenAPI).
	stableOnce             sync.Once
	openapiStableDoc       map[string]any
	stablePublishedOnce    sync.Once
	openapiStablePublished map[string]any
	// searchKinds is the federated console-search registry: the core
	// kinds plus every kind contributed by a Searcher module, collected once at
	// mount and gated per request in handleSearch (search.go).
	searchKinds []SearchKind
	// rolePerms is the per-role EFFECTIVE permission set /v1/auth/whoami hands the
	// console, computed once at construction from the permission catalog this
	// binary actually serves (buildPermCatalog). Built once because it is a pure
	// function of the mounted modules, which never change after New; whoami copies
	// out of it and applies the per-grant workspace-confinement filter.
	rolePerms map[rolePermKey][]auth.Permission
	// unconditionalGrants reports the permissions a principal holds by an authored
	// grant that no resource condition gates. rolePerms above answers from the
	// ROLE alone, so without this a tenant-scoped grant is invisible to the console and
	// — since can() became set membership — silently HIDES the action. nil keeps the
	// role-only set, which is the behavior every embedder had before the seam existed.
	unconditionalGrants auth.UnconditionalGrantReporter

	setupComplete atomic.Bool
	handler       http.Handler
	// liveModule says whether a module runs now (Options.ModuleEnabled, or the
	// fixed Options.NotEnabledModules); nil runs every module.
	liveModule func(string) bool
	// communicationReady is Options.CommunicationReady.
	communicationReady func(context.Context) bool

	// recordedLater counts the records being kept after their request was answered
	// (RecordAfterAnswer), so that a shutdown waits for them (WaitRecordedAfterAnswer).
	recordedLater sync.WaitGroup
}

// New builds a Server and its router.
func New(opts Options) (*Server, error) {
	if opts.Store == nil || opts.Authenticator == nil || opts.Authorizer == nil || opts.Signer == nil || opts.SetupToken == nil {
		return nil, errors.New("api: Store, Authenticator, Authorizer, Signer and SetupToken are required")
	}
	// A pinned relying party must be whole: an ID with no origins would make
	// webauthn.New reject EVERY ceremony at request time (500s) — surface the
	// misconfiguration at build time instead. (The env loader already guards
	// this; the Options seam is for embedders, who deserve the same guard.)
	if (opts.WebAuthn.ID == "") != (len(opts.WebAuthn.Origins) == 0) {
		return nil, errors.New("api: Options.WebAuthn must set both ID and Origins, or neither (per-request derivation)")
	}
	// A pinned relying party and "no usable relying party" are contradictory
	// states, and an embedder who set both would get one of them silently.
	if opts.WebAuthnUnusable && opts.WebAuthn.ID != "" {
		return nil, errors.New("api: Options.WebAuthnUnusable cannot be set together with a pinned Options.WebAuthn")
	}
	if opts.OSAccounts == nil {
		opts.OSAccounts = auth.NativeOSAccounts{}
	}
	s := &Server{
		st: opts.Store, authr: opts.Authenticator, authz: opts.Authorizer, signer: opts.Signer,
		authorizationRecorder: opts.AuthorizationRecorder,
		osAccounts:            auth.NewOSAccountBindings(opts.Authenticator, opts.Authorizer, opts.OSAccounts),
		setupTok:              opts.SetupToken, hostAdmin: opts.HostAdmin, afterSetup: opts.AfterSetup, log: opts.Logger, clock: opts.Clock, version: opts.Version, build: opts.Build, edition: opts.Edition, liveModule: moduleAnswer(opts), communicationReady: opts.CommunicationReady,
		licensePub: opts.LicensePublicKey, licenseBlob: opts.LicenseBlob, ingest: opts.Ingest, ingestOver: make(chan struct{}),
		fed: opts.Federation, sso: newSSOFlowStore(), trace: opts.Tracing, residency: opts.Residency,
		keyCustody:      KeyCustodyInfo{Keys: append([]KeyInfo(nil), opts.KeyCustody.Keys...)},
		busStats:        opts.BusStats,
		tlsCertNotAfter: opts.TLSCertNotAfter,
		recorder:        opts.Recorder, webauthn: opts.WebAuthn, webauthnUnusable: opts.WebAuthnUnusable, webauthnExplicit: opts.WebAuthnExplicit, piv: opts.PIV,
		coreEntityResolver: opts.CoreEntityResolver,
		principalEvidence:  opts.PrincipalEvidenceProducer,
		inviteSender:       opts.InviteSender, fedSvc: opts.FederationService, secretStore: opts.SecretStore,
		standing:     opts.Standing,
		census:       opts.Census,
		sourceRoster: opts.SourceRoster, contentDiff: opts.ContentDiff, connectorOnboarding: opts.ConnectorOnboarding,
		notifyDestinations: opts.NotifyDestinations,
		mcpGateway:         opts.MCPGateway, mcpGatewayRuntime: opts.MCPGatewayRuntime,
		sessionPreview:                 opts.SessionPreview,
		knowledgeStatus:                opts.KnowledgeStatus,
		statusComponents:               opts.StatusComponents,
		updateStatus:                   opts.UpdateStatus,
		updateRefresh:                  opts.UpdateRefresh,
		automaticUpdates:               opts.AutomaticUpdates,
		effectiveConfig:                opts.EffectiveConfig,
		consoleExposure:                opts.ConsoleExposure,
		serverAddress:                  opts.ServerAddress,
		requestRestart:                 opts.RequestRestart,
		effectiveConfigViolations:      opts.EffectiveConfigViolations,
		supportBundleRedact:            opts.SupportBundleRedact,
		supportBundleContainsSensitive: opts.SupportBundleContainsSensitive,
		license:                        opts.License, emaGrant: opts.EMAGrant,
		activation:                    opts.Activation,
		departments:                   opts.Departments,
		placement:                     opts.DepartmentPlacement,
		reach:                         opts.Reach,
		reachBusiness:                 opts.ReachBusiness,
		appearance:                    opts.ConsoleAppearance,
		moduleSelection:               opts.ModuleSelection,
		updates:                       opts.Updates,
		tracingSettings:               opts.TracingSettings,
		sessionIdleSettings:           opts.SessionIdleSettings,
		sessionIdleStats:              opts.SessionIdleStats,
		hostMetrics:                   opts.HostMetrics,
		jobsNotRunning:                opts.JobsNotRunning,
		dataDirectory:                 opts.DataDirectory,
		documentConversionUnavailable: opts.DocumentConversionUnavailable,
		logBroker:                     opts.LogBroker,
		leaderRouteGate:               opts.LeaderRouteGate,
		editionRouteGate:              opts.EditionRouteGate,
		registeredRouteGate:           opts.RegisteredRouteGate,
		grantEdition:                  opts.GrantEdition,
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	// Before the DR load: the appliance seeds its schedule there, stamped with this clock.
	if s.clock == nil {
		s.clock = model.SystemClock{}
	}
	if opts.DR != nil {
		s.applianceDR = opts.DR.Appliance
		s.drSvc = newDRService(*opts.DR)
		// Restore policy must load before DR is available; unreadable state
		// disables DR without taking unrelated API services down.
		// Bounded: a wedged store must not hang construction forever.
		loadCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := s.loadDRSchedule(loadCtx, false)
		cancel()
		if err != nil {
			s.log.Error("api: persisted DR schedule is unreadable; DR disabled", "err", err)
			s.drSvc = nil
		} else {
			s.drSvc.restoreInterruptedDeletes(s.log)
		}
	}
	if s.fed == nil {
		s.fed = auth.NoFederation{}
	}
	if s.version == "" {
		s.version = "dev"
	}
	s.deprecations = indexDeprecations(routeDeprecations)
	// keep the SAME modules mounted below, so the beta document (built lazily
	// on first serve, from collectModuleRoutes over these) never drifts from what
	// the engine mounts.
	s.modules = opts.Modules
	s.initMetrics(opts.Metrics)
	if opts.RateLimit != nil {
		// Built here (not by the caller) so the limiter registers its metrics into the
		// SAME registry initMetrics just bound, and so a nil config cleanly leaves the
		// middleware out of the chain below.
		s.rl = ratelimit.New(*opts.RateLimit, s.metrics)
	}
	s.revealRL = newRevealLimiter()
	// compile the metrics access-control gate (fail fast on a bad CIDR).
	mg, merr := buildMetricsGate(opts.MetricsAuth)
	if merr != nil {
		return nil, merr
	}
	s.metricsGate = mg
	// compile the AuthZEN exposure gate (fail fast on a bad CIDR) and pick the
	// candidate-principal source (default: the Authenticator's live enumeration).
	gate, gerr := buildAuthzenGate(opts.AuthZen)
	if gerr != nil {
		return nil, gerr
	}
	s.authzen = gate
	s.authzenPrincipals = opts.AuthZenPrincipals
	if s.authzenPrincipals == nil {
		s.authzenPrincipals = s.authr
	}
	h, err := s.buildRouter(opts.Modules)
	if err != nil {
		return nil, err
	}
	s.handler = s.markTrustedForwarder(h)
	if s.standing == nil && s.authr != nil {
		s.standing = s.authr
	}
	// AFTER buildRouter, which is what mounts the modules and fills searchKinds: the
	// catalog must describe what this binary SERVES, so it is read from the mount, not
	// from opts.
	s.rolePerms = buildRolePerms(buildPermCatalog(opts.Modules, s.searchKinds))
	s.unconditionalGrants = opts.UnconditionalGrants
	return s, nil
}

// SetAfterSetupTenant registers an optional callback that runs alongside AfterSetup once
// first-boot setup creates the first organization and superadmin, receiving the newly
// provisioned tenant ID. Serve uses it to sign an initial audit checkpoint before setup
// returns so a fresh install is attested immediately rather than waiting for the first
// periodic checkpoint tick.
func (s *Server) SetAfterSetupTenant(fn func(context.Context, model.TenantID)) {
	if fn == nil {
		s.afterSetupTenant.Store(nil)
		return
	}
	s.afterSetupTenant.Store(&fn)
}

// forwardedTrustKey marks a request whose transport peer is a configured
// trusted proxy (--login-trusted-proxies, none by default).
type forwardedTrustKey struct{}

// markTrustedForwarder records, before any handler runs, whether the request's
// transport peer is a configured trusted proxy. Only then does schemeHost read
// X-Forwarded-Host and X-Forwarded-Proto, so a client cannot choose the address
// every address decision uses: the relying party, the step-up default, the
// same-origin check, absolute links. The headers themselves stay on the
// request for code that only refuses on them.
//
// When next is a chi router (buildRouter's), the wrapper still exposes its routes,
// so whatever walks Handler() as chi.Routes (the route censuses, an edition's
// overlay) sees every route it registered.
func (s *Server) markTrustedForwarder(next http.Handler) http.Handler {
	mark := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.authr != nil && s.authr.TrustsForwardedFrom(clientIP(r)) {
			r = r.WithContext(context.WithValue(r.Context(), forwardedTrustKey{}, true))
		}
		next.ServeHTTP(w, r)
	})
	if routes, ok := next.(chi.Routes); ok {
		return trustedForwarderRoutes{routes: routes, mark: mark}
	}
	return mark
}

// trustedForwarderRoutes serves through the trusted-forwarder mark and answers
// chi.Routes with the router it wraps. The router is a named field, not an embedded
// one: an embedded chi.Routes field is itself named Routes and hides the method Routes().
type trustedForwarderRoutes struct {
	routes chi.Routes
	mark   http.HandlerFunc
}

var _ chi.Routes = trustedForwarderRoutes{}

func (t trustedForwarderRoutes) ServeHTTP(w http.ResponseWriter, r *http.Request) { t.mark(w, r) }
func (t trustedForwarderRoutes) Routes() []chi.Route                              { return t.routes.Routes() }
func (t trustedForwarderRoutes) Middlewares() chi.Middlewares                     { return t.routes.Middlewares() }
func (t trustedForwarderRoutes) Match(rctx *chi.Context, method, path string) bool {
	return t.routes.Match(rctx, method, path)
}
func (t trustedForwarderRoutes) Find(rctx *chi.Context, method, path string) string {
	return t.routes.Find(rctx, method, path)
}

// fromTrustedForwarder reports whether markTrustedForwarder found r's peer to
// be a configured trusted proxy.
func fromTrustedForwarder(r *http.Request) bool {
	trusted, _ := r.Context().Value(forwardedTrustKey{}).(bool)
	return trusted
}

// Handler returns the built HTTP handler (for embedding or testing).
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) buildRouter(modules []Module) (http.Handler, error) {
	r := chi.NewRouter()
	// EVERY response carries the API's error shape, including the two chi answers
	// for itself (2026-08-05). Measured against a live engine before this existed:
	//
	//   POST /v1/console/setup-status  -> 405, ZERO bytes, no Content-Type at all
	//   GET  /v1/no-such-route         -> 404, text/plain "404 page not found"
	//
	// Neither is the `{"error":{"code","message"}}` every handler emits, and the 405
	// gave a client literally nothing to act on. That matters most exactly where a
	// generated client goes wrong: three published operations pointed at URLs the
	// router never matched, and what those calls got back was this empty 405.
	//
	// The status codes are unchanged — only the body, so a client can parse ONE
	// shape for every failure this API produces.
	r.MethodNotAllowed(routeMethodNotAllowed)
	r.NotFound(routeNotFound)
	// The middleware chain. The OBS-03 trace extractor sits AFTER requestIDMW (so the
	// request id is already assigned) and BEFORE the rest, so the access log, auth and
	// every handler — and the audit events they write — run inside the continued
	// trace span. It is inserted only when a provider is wired (untraced otherwise).
	// stallDeadlines goes first so every write below it, the recoverer's 500
	// included, runs under the stall deadline and not the server's whole-request one.
	mw := []func(http.Handler) http.Handler{s.stallDeadlines, s.recoverer, s.requestIDMW}
	if s.trace != nil {
		mw = append(mw, s.trace.HTTPMiddleware)
	}
	// The deprecation signal sits with the other unconditional header
	// middlewares: it must wrap the writer before accessLog's statusRecorder so a
	// deprecated route's headers commit ahead of the first body byte.
	// ⛔ routeResponseMetadata GOES BEFORE authenticate, AND THAT ORDER IS THE FIX.
	// A route that declares response metadata used to receive it inside its own
	// mounted closure, which is downstream of every middleware that can answer
	// first: an invalid bearer is refused by authenticate and a throttled caller by
	// rateLimit, both before chi ever routes the request, so both answered WITHOUT
	// the declaration. Resolving the pattern here — with chi's own matcher, for the
	// routes that declared something and no others — is what lets a per-route
	// declaration reach those refusals without giving any sibling a policy it never
	// asked for. It is inert when nothing is declared.
	// abandonedRequests sits right inside accessLog: every decision below it is asked
	// under the context it marks, and the 408 it answers is the status the line carries.
	mw = append(mw, s.deprecationHeaders, s.secureHeaders, s.accessLog, s.abandonedRequests,
		s.routeResponseMetadata, s.restoreMaintenance, s.authenticate, s.recordAuthorizationDecisions)
	// Stage-2: the HA leader-routing backstop runs right after authentication —
	// BEFORE the rate limiter and the setup gate. A standby is dialable in that
	// layout, so a request that lands on one is going to be refused no matter what;
	// letting it consume a token of the tenant's SHARED (HA-wide) rate-limit bucket
	// first would let stale routing burn quota on requests that never ran, and would
	// pay for a setup-gate store lookup for the same nothing. Authentication stays
	// outside so a bad credential still reports 401 rather than 503, and accessLog
	// still records the refusal. Inserted only when the composition root deploys the
	// leader-routing layout.
	if s.leaderRouteGate {
		mw = append(mw, s.leaderGate)
	}
	// The edition's route gate runs after authentication, so an anonymous request still
	// gets its route's 401, and before the rate limiter, so a refusal spends no token.
	if s.editionRouteGate != nil || s.registeredRouteGate != nil {
		mw = append(mw, s.editionRoutes)
	}
	// The rate limiter runs after authenticate (it needs the principal) and
	// before setupGate (it also shields the setup-gate store query); inserted only
	// when configured (nil => unmetered, e.g. tests/embedders). It sits inside
	// accessLog, so a 429 is logged and counted like any other response.
	if s.rl != nil {
		mw = append(mw, s.rateLimit)
	}
	mw = append(mw, s.setupGate)
	r.Use(mw...)

	if s.mcpGatewayRuntime != nil {
		registerPolicyRoute(r, "*", "/session/mcp", "mcp-session", http.HandlerFunc(s.mcpGatewayRuntime.ServeSessionHTTP))
		if orch, ok := s.mcpGatewayRuntime.(SessionsOrchestrationRuntime); ok {
			registerPolicyRoute(r, "*", "/mcp/sessions", "mcp-sessions-orchestration", http.HandlerFunc(orch.ServeSessionsOrchestrationHTTP))
		}
		registerPolicyRoute(r, "*", "/mcp/gateway/{tenant}/{id}", "mcp-gateway", http.HandlerFunc(s.mcpGatewayRuntime.ServeGatewayHTTP))
		registerPolicyRoute(r, "*", "/.well-known/oauth-protected-resource/mcp/gateway/{tenant}/{id}", "mcp-gateway", http.HandlerFunc(s.mcpGatewayRuntime.ServeGatewayHTTP))
	}
	if s.sessionPreview != nil {
		registerPolicyRoute(r, "*", SessionPreviewPathPrefix+"*", "session-preview", s.sessionPreview)
	}
	coreRoute(r, "GET", "/healthz", publicRoute, s.handleHealth)
	coreRoute(r, "GET", "/openapi.json", publicRoute, s.handleOpenAPI)
	// the beta module-route document, alongside the stable one and exempt
	// the same way (RootEnginePaths) so SDK codegen can fetch it pre-setup.
	coreRoute(r, "GET", "/openapi.beta.json", publicRoute, s.handleOpenAPIBeta)
	// Operational probes + Prometheus scrape target (OBS-06). Root-level and
	// auth/setup-exempt like /healthz: a Prometheus scraper and a k8s probe present
	// no bearer and must work before first setup.
	coreRoute(r, "GET", "/metrics", s.metricsRoute, s.handleMetrics)
	coreRoute(r, "GET", "/livez", publicRoute, s.handleLivez)
	coreRoute(r, "GET", "/readyz", publicRoute, s.handleReadyz)
	// Stage-2: pod health WITHOUT the leader check — the HA readinessProbe, so
	// a hot standby is Ready to the kubelet and a rolling update can progress
	// (metrics.go handlePodReadyz). /readyz keeps its leader-only drain meaning.
	coreRoute(r, "GET", "/pod-readyz", publicRoute, s.handlePodReadyz)
	coreRoute(r, "GET", "/status", publicRoute, s.handlePublicStatus)
	coreRoute(r, "GET", OAuthAuthorizationServerMetadataPath, publicRoute, s.handleAuthorizationServerMetadata)

	// OpenID AuthZEN Authorization API 1.0: a conformant wire adapter over the
	// existing PDP (auth.Authorizer). Mounted at the spec's conventional /access/v1
	// paths (top-level, NOT /v1 — they are not part of the SDK/openapi surface; an
	// external PEP consumes them, and the SPA router routes the /access/ prefix to the
	// API). The discovery doc is public + setup-exempt (RootEnginePaths); the decision,
	// search and export endpoints authenticate the caller and gate on authz:read /
	// authz:admin. The Search endpoints ARE the access-review reverse queries
	// ("who can access R" / "what can X access"); the export seals its result in the
	// audit ledger (handlers_authzen.go, handlers_accessreview.go).
	coreRoute(r, "GET", AuthZenConfigPath, s.authzenRoute(azKindConfig, ""), s.handleAuthzenConfig)
	coreRoute(r, "POST", authzenEvalPath, s.authzenRoute(azKindEval, auth.PermAuthzRead), s.handleAuthzenEvaluation)
	coreRoute(r, "POST", authzenEvalsPath, s.authzenRoute(azKindEval, auth.PermAuthzRead), s.handleAuthzenEvaluations)
	coreRoute(r, "POST", authzenSearchSubjPath, s.authzenRoute(azKindSearch, auth.PermAuthzRead), s.handleAuthzenSearchSubject)
	coreRoute(r, "POST", authzenSearchResPath, s.authzenRoute(azKindSearch, auth.PermAuthzRead), s.handleAuthzenSearchResource)
	coreRoute(r, "POST", authzenSearchActPath, s.authzenRoute(azKindSearch, auth.PermAuthzRead), s.handleAuthzenSearchAction)
	coreRoute(r, "POST", authzenExportPath, s.authzenRoute(azKindExport, auth.PermAuthzAdmin), s.handleAccessReviewExport)

	// Build /v1 as an explicit subrouter so a module-mount error can propagate.
	v1 := chi.NewRouter()
	coreRoute(v1, "GET", "/server-info", publicRoute, s.handleServerInfo)
	coreRoute(v1, "POST", "/setup", publicRoute, s.handleSetup)
	// The appliance's host administrator, right after the first product administrator:
	// the product administrator's session AND the unused setup token.
	coreRoute(v1, "GET", "/setup/host-admin", s.systemRoute("system:admin"), s.handleHostAdminState)
	coreRoute(v1, "POST", "/setup/host-admin", s.systemRoute("system:admin"), s.handleHostAdminCreate)
	coreRoute(v1, "GET", serverCAPath, publicRoute, s.serverCA)
	coreRoute(v1, "GET", "/server/address", s.systemRoute("system:admin"), s.handleServerAddressGet)
	coreRoute(v1, "PUT", "/server/address", s.systemRoute("system:admin"), s.handleServerAddressPut)
	coreRoute(v1, "PUT", "/server/port", s.systemRoute("system:admin"), s.handleServerPortPut)
	coreRoute(v1, "POST", "/server/ca/replace", s.systemRoute("system:admin"), s.handleServerCAReplace)
	coreRoute(v1, "GET", "/server/certificate", s.systemRoute("system:admin"), s.handleServerCertificateGet)
	coreRoute(v1, "PUT", "/server/certificate", s.systemRoute("system:admin"), s.handleServerCertificatePut)
	coreRoute(v1, "DELETE", "/server/certificate", s.systemRoute("system:admin"), s.handleServerCertificateDelete)
	coreRoute(v1, "GET", "/server/acme", s.systemRoute("system:admin"), s.handleServerACMEGet)
	coreRoute(v1, "PUT", "/server/acme", s.systemRoute("system:admin"), s.handleServerACMEPut)
	coreRoute(v1, "DELETE", "/server/acme", s.systemRoute("system:admin"), s.handleServerACMEDelete)
	coreRoute(v1, "DELETE", "/server/acme/legacy-token", s.systemRoute("system:admin"), s.handleServerACMELegacyDelete)
	coreRoute(v1, "GET", "/account/password", s.authenticatedRoute, s.handleAccountPasswordStatus)
	coreRoute(v1, "POST", "/account/password", s.authenticatedRoute, s.handleAccountPassword)

	v1.Route("/auth", func(r chi.Router) {
		coreRoute(r, "POST", "/login", publicRoute, s.handleLogin)
		coreRoute(r, "GET", "/browser-session", s.humanSessionRoute, s.handleBrowserSession)
		coreRoute(r, "POST", "/browser-session", s.humanSessionRoute, s.handleBrowserSession)
		coreRoute(r, "POST", "/logout", s.authenticatedRoute, s.handleLogout)
		coreRoute(r, "GET", "/sessions", s.humanSessionRoute, s.handleAuthSessions)
		coreRoute(r, "POST", "/sessions/pairing", s.humanSessionRoute, s.handleSessionPairing)
		coreRoute(r, "POST", "/sessions/pairing/accept", publicRoute, s.handleSessionPairingAccept)
		coreRoute(r, "DELETE", "/sessions/{id}", s.humanSessionRoute, s.handleAuthSessionDelete)
		// Renew the calling session credential without a full re-login (rotates the
		// token, extends expiry). Deny-closed for non-session principals.
		coreRoute(r, "POST", "/refresh", s.authenticatedRoute, s.handleRefresh)
		coreRoute(r, "GET", "/whoami", s.authenticatedRoute, s.handleWhoami)
		// What a subject holds at a node and the path the node sits on: the trustee rights,
		// each one asked of the Authorizer (handlers_effective_rights.go). Admin-gated, read-only, and
		// under the operator's AuthZEN exposure controls like the other reverse queries.
		coreRoute(r, "GET", "/effective-rights", s.authzenRoute(azKindSearch, auth.PermAuthzAdmin), s.handleEffectiveRights)
		// G1-A: the SELF capability projection. Whoami keeps its contract — identity,
		// membership and the tenant-wide role floor — and this answers the different
		// question it was never able to: is THIS registered operation authorized for
		// the calling credential right now, and may THIS collection be loaded. It is
		// additive; nothing consults it to decide a route, and the handler remains the
		// authority for every real act (handlers_capabilities.go).
		coreRoute(r, "POST", "/capabilities", s.capabilitiesRoute, s.handleAuthCapabilities)
		coreRoute(r, "POST", "/os-account-bindings", s.osAccountRoute, s.handleOSAccountBegin)
		coreRoute(r, "POST", "/os-account-bindings/complete", s.osAccountRoute, s.handleOSAccountComplete)
		coreRoute(r, "GET", "/os-account-bindings/{id}", s.osAccountTargetRoute, s.handleOSAccountRead)
		coreRoute(r, "DELETE", "/os-account-bindings/{id}", s.osAccountTargetRoute, s.handleOSAccountRevoke)
		// RFC 8693 token exchange: mint a down-scoped, audience-bound delegated
		// token from a subject token. OAuth wire contract (form in, OAuth JSON out).
		// The handler places each exchange by what it asks (tokenExchangePlacement).
		coreRoute(r, "POST", "/token-exchange", s.tokenExchangeRoute, s.handleTokenExchange)
		// EMA jwt-bearer grant (RFC 7523): validate an ID-JAG assertion
		// and mint an audience-bound at+jwt for the target MCP server. Same OAuth
		// wire contract (form in, OAuth JSON out). Deny-closed when unconfigured.
		coreRoute(r, "POST", "/token", publicRoute, s.handleJWTBearerGrant)
		// SSO login federation (OIDC/SAML) behind the auth.Federation seam. start
		// redirects to the IdP; callback validates the assertion, find/provisions
		// the local user, and mints an opaque session. With NoFederation -> 501.
		coreRoute(r, "GET", "/federation/start", publicRoute, s.handleSSOStart)
		coreRoute(r, "GET", "/federation/saml/metadata", publicRoute, s.handleSAMLMetadata)
		coreRoute(r, "GET", "/federation/callback", publicRoute, s.handleSSOCallback)
		coreRoute(r, "POST", "/federation/callback", publicRoute, s.handleSSOCallback)
		coreRoute(r, "POST", "/federation/oidc/backchannel-logout", publicRoute, s.handleBackchannelLogout)
		// Privileged login: WebAuthn ceremonies elevate the
		// calling session to AAL3; PIV/CAC is the second hardware route. The
		// paths are the declared seam — the panel already calls them.
		coreRoute(r, "POST", "/webauthn/register/options", s.sessionRoute, s.handleWebAuthnRegisterOptions)
		coreRoute(r, "POST", "/webauthn/register", s.sessionRoute, s.handleWebAuthnRegister)
		coreRoute(r, "POST", "/webauthn/authenticate/options", s.sessionRoute, s.handleWebAuthnAuthOptions)
		coreRoute(r, "POST", "/webauthn/authenticate", s.sessionRoute, s.handleWebAuthnAuthenticate)
		// Signing in with a passkey: no session yet, a discoverable ceremony whose
		// options name no account (handlers_webauthn.go).
		coreRoute(r, "POST", "/webauthn/sign-in/options", publicRoute, s.handleWebAuthnSignInOptions)
		coreRoute(r, "POST", "/webauthn/sign-in", publicRoute, s.handleWebAuthnSignIn)
		// Credential lifecycle: list own authenticators (metadata only) and
		// unregister one (lost/stolen-key remediation; AAL3-required, ledgered).
		coreRoute(r, "GET", "/webauthn/credentials", s.sessionRoute, s.handleWebAuthnList)
		coreRoute(r, "PATCH", "/webauthn/credentials/{id}", s.sessionRoute, s.handleWebAuthnRename)
		coreRoute(r, "DELETE", "/webauthn/credentials/{id}", s.sessionRoute, s.handleWebAuthnDelete)
		coreRoute(r, "GET", "/piv/status", s.authenticatedRoute, s.handlePIVStatus)
		coreRoute(r, "POST", "/piv/elevate", s.sessionRoute, s.handlePIVElevate)
		// TOTP second factor. The three anonymous paths take the pending
		// login credential in the body (a factor-gated password login has no
		// session yet); the rest are the acting session's own factor, the
		// deployment policy, and the admin reset under /users.
		coreRoute(r, "POST", "/totp/enrol", publicRoute, s.handleTOTPEnrol) //nolint:misspell // Published API path.
		coreRoute(r, "POST", "/totp/activate", publicRoute, s.handleTOTPActivate)
		coreRoute(r, "POST", "/totp/challenge", publicRoute, s.handleTOTPChallenge)
		coreRoute(r, "POST", "/totp/step-up", s.sessionRoute, s.handleTOTPStepUp)
		coreRoute(r, "POST", "/confirm-password", s.sessionRoute, s.handleConfirmPassword)
		coreRoute(r, "GET", "/totp/status", s.sessionRoute, s.handleTOTPStatus)
		coreRoute(r, "DELETE", "/totp", s.sessionRoute, s.handleTOTPRemove)
		coreRoute(r, "GET", "/totp/policy", s.systemRoute("system:admin"), s.handleTOTPPolicyGet)
		coreRoute(r, "PUT", "/totp/policy", s.systemRoute("system:admin"), s.handleTOTPPolicyPut)
		coreRoute(r, "GET", "/step-up-policy", s.systemRoute("system:admin"), s.handleStepUpPolicyGet)
		coreRoute(r, "PUT", "/step-up-policy", s.systemRoute("system:admin"), s.handleStepUpPolicyPut)
	})

	s.coreCreationRoutes(v1, "/agents", "agent:write", CollectionScopeRef{WorkspaceBodyField: "workspace_id", WorkspaceQueryParam: "workspace_id"}, s.handleCreateAgent, func(r chi.Router) {
		coreRoute(r, "GET", "/", s.tenantRoute("agent:read"), s.handleListAgents)
		coreRoute(r, "GET", "/{id}", s.entityRoute("agent:read", "", "id"), s.handleGetAgent)
		coreRoute(r, "PATCH", "/{id}", s.entityRoute("agent:write", "", "id"), s.handleUpdateAgent)
		coreRoute(r, "DELETE", "/{id}", s.entityRoute("agent:write", "", "id"), s.handleDeleteAgent)
	})

	// FASE X /: the scoping-plane console CRUD. Shipped the workspace and
	// agent-group entities + store CRUD but no HTTP surface; these routes let the
	// console manage them. Workspace has no DELETE (its lifecycle is Status:
	// archiving, never delete, so scoped entities are not orphaned); creating a root
	// is owner-only + AAL3, creating under a parent_id is admitted at that parent
	// (workspaceCreateRoute, handlers_scoping.go).
	v1.Route("/workspaces", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.departmentReadRoute(""), s.handleListWorkspaces)
		coreRoute(r, "POST", "/", s.workspaceCreateRoute(), s.handleCreateWorkspace)
		coreRoute(r, "GET", "/{id}", s.departmentReadRoute("id"), s.handleGetWorkspace)
		coreRoute(r, "PATCH", "/{id}", s.entityRoute("tenant:admin", "", "id"), s.handleUpdateWorkspace)
		// C4.4: place a department under another one (or make it a root). Owner +
		// AAL3 like create: a grant on a department reaches its sub-departments.
		// Business (s.departments); the Community build answers 501.
		coreRoute(r, "PUT", "/{id}/parent", s.entityRoute("tenant:admin", "", "id"), s.handleSetWorkspaceParent)
		coreRoute(r, "GET", "/{id}/summary", s.entityRoute("tenant:read", "", "id"), s.handleWorkspaceSummary)
		// Every kind's count, module kinds included: admin tier, which holds every
		// module read by verb tier, so a count reveals nothing its holder cannot list.
		coreRoute(r, "GET", "/{id}/contents", s.entityRoute("tenant:admin", "", "id"), s.handleWorkspaceContents)
	})
	s.coreCreationRoutes(v1, "/agent-groups", "agent:write", CollectionScopeRef{WorkspaceBodyField: "workspace_id", WorkspaceQueryParam: "workspace_id"}, s.handleCreateAgentGroup, func(r chi.Router) {
		coreRoute(r, "GET", "/", s.tenantRoute("agent:read"), s.handleListAgentGroups)
		coreRoute(r, "GET", "/{id}", s.entityRoute("agent:read", "agent_group", "id"), s.handleGetAgentGroup)
		coreRoute(r, "PATCH", "/{id}", s.entityRoute("agent:write", "", "id"), s.groupsAgents(s.handleUpdateAgentGroup))
		coreRoute(r, "DELETE", "/{id}", s.entityRoute("agent:write", "", "id"), s.groupsAgents(s.handleDeleteAgentGroup))
		coreRoute(r, "GET", "/{id}/members", s.entityRoute("agent:read", "agent_group", "id"), s.handleListAgentGroupMembers)
		coreRoute(r, "PUT", "/{id}/members/{agentID}", s.entityRoute("agent:write", "", "id"), s.groupsAgents(s.handleAddAgentGroupMember))
		coreRoute(r, "DELETE", "/{id}/members/{agentID}", s.entityRoute("agent:write", "", "id"), s.groupsAgents(s.handleRemoveAgentGroupMember))
	})
	// FASE X /: managed SSO/IdP configuration (moves SSO off env-only). V1
	// governs the global config, so these are superadmin-gated; writes need AAL3.
	// Secrets are sealed at rest and never returned (handlers_sso_config.go).
	v1.Route("/console/sso", func(r chi.Router) {
		// One scope's SSO admin surface. The base routes operate on the scope's PRIMARY
		// ("default") IdP; the /idps subtree (U4) lists and CRUDs ADDITIONAL IdPs by
		// alias, so a scope can federate more than one IdP (the first-class IdP entity).
		// Every route is superadmin-gated + AAL3 on writes (ratified D8); ssoScope reads
		// {tenant} and ssoAlias reads {alias} (a malformed one 400s before the store).
		ssoScopeRoutes := func(r chi.Router) {
			coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleGetSSOConfig)
			coreRoute(r, "PUT", "/", s.systemRoute("system:admin"), s.handlePutSSOConfig)
			coreRoute(r, "DELETE", "/", s.systemRoute("system:admin"), s.handleDeleteSSOConfig)
			coreRoute(r, "POST", "/test", s.systemRoute("system:admin"), s.handleTestSSOConfig)
			r.Route("/idps", func(r chi.Router) {
				coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleListSSOIdPs)
				r.Route("/{alias}", func(r chi.Router) {
					coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleGetSSOConfig)
					coreRoute(r, "PUT", "/", s.systemRoute("system:admin"), s.handlePutSSOConfig)
					coreRoute(r, "DELETE", "/", s.systemRoute("system:admin"), s.handleDeleteSSOConfig)
					coreRoute(r, "POST", "/test", s.systemRoute("system:admin"), s.handleTestSSOConfig)
				})
			})
		}
		// Deployment-wide global scope (no {tenant} param).
		ssoScopeRoutes(r)
		// The claims debug view of the deployment-wide providers, for a superadmin (Business).
		// An organization's providers are read by its administrators at /v1/members/sso-claims.
		coreRoute(r, "GET", "/claims", s.systemRoute("system:admin"), s.handleGlobalSSOClaims)
		// Lifting require-SSO from the deployment-wide provider, the one the login posture reads:
		// teardown, so it answers at every license of the build that carries single sign-on (placedRoutes
		// places only PUT and POST here); the Community build refuses it (ssoRefusal).
		coreRoute(r, "DELETE", "/require-sso", s.systemRoute("system:admin"), s.handleReleaseRequireSSO)
		// U6: the SAME surface scoped to a specific tenant's IdP via {tenant}. This
		// makes the enterprise multi-IdP cap-lift REACHABLE through the product — before
		// U6 the only surface was the hardcoded global scope.
		r.Route("/tenants/{tenant}", ssoScopeRoutes)
	})
	// the runtime secret store (the sealed secrets an operator references from
	// connector configs as `store:<name>`). Deployment-wide, so superadmin-gated;
	// writes need AAL3. The value is never returned — only a non-secret hint. The
	// name is carried in the body (not the path) so it may contain '/'
	// (handlers_secrets.go).
	v1.Route("/console/secrets", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.secretRoute, s.handleListSecrets)
		coreRoute(r, "PUT", "/", s.secretRoute, s.handlePutSecret)
		coreRoute(r, "DELETE", "/", s.secretRoute, s.handleDeleteSecret)
		// The one read of a stored value: a person's own vault/<user-id>/ item.
		coreRoute(r, "POST", "/reveal", s.secretRoute, s.handleRevealSecret)
		// The vault's other two verbs: the current authenticator code of one of those
		// items, and a generated password.
		coreRoute(r, "POST", "/totp", s.secretRoute, s.handleVaultTOTP)
		coreRoute(r, "POST", "/generate", s.secretRoute, s.handleGeneratePassword)
	})
	// the durable source roster + live reconfiguration. The source CRUD
	// authors the connectors the engine ingests from; a write persists then applies
	// the change to the running engine (add/rotate/remove) without a restart, and
	// /runtime/reload reconciles the whole roster. Deployment-wide ingestion, so
	// superadmin-gated; writes/reload need AAL3. Config carries secret references,
	// never values (handlers_sources.go).
	v1.Route("/console/sources", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleListSources)
		coreRoute(r, "PUT", "/", s.systemRoute("system:admin"), s.handlePutSource)
		coreRoute(r, "DELETE", "/", s.systemRoute("system:admin"), s.handleDeleteSource)
		// J10-S1: bounded read-only content diff. Same permission as the roster read.
		coreRoute(r, "GET", "/diff", s.systemRoute("system:admin"), s.handleGitHostDiff)
	})
	// console connector ONBOARDING — the descriptor catalog the console renders
	// a form from, plus a sealed-credential CRUD and a connectivity test that compose
	// the secret store (seal an inline credential, store only a reference) and
	// the source roster (persist + apply live). Same superadmin gate as the
	// source roster; the catalog read carries no secret (no AAL3), writes and the test
	// do. The name is carried in the body on DELETE (it may contain '/').
	v1.Route("/console/connectors", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleListConnectors)
		coreRoute(r, "PUT", "/", s.systemRoute("system:admin"), s.handlePutConnector)
		coreRoute(r, "DELETE", "/", s.systemRoute("system:admin"), s.handleDeleteConnector)
		coreRoute(r, "POST", "/test", s.systemRoute("system:admin"), s.handleTestConnector)
	})
	// Console notification destinations (Slack, Teams): the webhook is sealed in the
	// secret store and the definition lives in the deployment settings. Same
	// superadmin gate as the connectors; the list carries no secret (no AAL3), writes
	// and the test send do. The name is carried in the body on DELETE.
	v1.Route("/console/notify-destinations", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleListNotifyDestinations)
		coreRoute(r, "PUT", "/", s.systemRoute("system:admin"), s.handlePutNotifyDestination)
		coreRoute(r, "DELETE", "/", s.systemRoute("system:admin"), s.handleDeleteNotifyDestination)
		coreRoute(r, "POST", "/test", s.systemRoute("system:admin"), s.handleTestNotifyDestination)
	})
	coreRoute(v1, "POST", "/console/runtime/reload", s.systemRoute("system:admin"), s.handleReloadRuntime)
	v1.Route("/console/mcp-gateway", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.mcpManagementRoute(false), s.handleMCPGateway)
		coreRoute(r, "POST", "/servers", s.mcpManagementRoute(true), s.handlePutMCPGatewayServer)
		coreRoute(r, "PUT", "/servers/{id}", s.mcpManagementRoute(true), s.handlePutMCPGatewayServer)
		coreRoute(r, "DELETE", "/servers/{id}", s.mcpManagementRoute(true), s.handleDeleteMCPGatewayServer)
		coreRoute(r, "POST", "/servers/{id}/test", s.mcpManagementRoute(true), s.handleTestMCPGatewayServer)
		coreRoute(r, "PUT", "/session-tools", s.mcpManagementRoute(true), s.handleMCPGatewaySessionTools)
	})

	// the live edition/license surface — install/observe/HOT-APPLY a commercial
	// license without a restart (the Grafana/Elastic in-place model). Superadmin-gated;
	// the writes (install/uninstall) additionally require an AAL3 step-up. A license
	// blob is a signed public attestation (not a credential), so the status read needs
	// no step-up. Pure edition plumbing — never a feature gate (LICENSING.md).
	v1.Route("/console/license", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleLicenseStatus)
		coreRoute(r, "POST", "/", s.systemRoute("system:admin"), s.handleInstallLicense)
		coreRoute(r, "DELETE", "/", s.systemRoute("system:admin"), s.handleUninstallLicense)
		coreRoute(r, "POST", "/activate", s.systemRoute("system:admin"), s.handleActivateLicenseKey)
	})
	// What runs above the running edition, read live (changes nothing).
	v1.Route("/console/edition", func(r chi.Router) {
		coreRoute(r, "GET", "/summary", s.systemRoute("system:admin"), s.handleEditionSummary)
	})
	// What a person or a department reaches. Any signed-in person may call it:
	// reachView decides in the handler what they read (their own reach, or another's as an
	// administrator of people), so a subject that does not exist and one that is not theirs
	// to read answer alike. Every route of the read is registered in this block, which is
	// what TestEveryReachRouteRefusesAViewerWhoMayNotRead walks.
	v1.Route("/console/reach", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.authenticatedRoute, s.handleReach)
	})
	// enterprise activation surface — read per-add-on state, preview a preset
	// diff, and enable/disable/promote. Superadmin-gated; the apply write requires an
	// AAL3 step-up. nil service (community) ⇒ every route 501s (honest not-wired seam).
	v1.Route("/console/activation", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleActivationStatus)
		coreRoute(r, "POST", "/preview", s.systemRoute("system:admin"), s.handleActivationPreview)
		coreRoute(r, "POST", "/apply", s.systemRoute("system:admin"), s.handleActivationApply)
	})
	coreRoute(v1, "GET", "/system/invitations", s.systemRoute("system:admin"), s.handleInvitationSettings)
	coreRoute(v1, "PUT", "/system/invitations", s.systemRoute("system:admin"), s.handleInvitationSettings)
	coreRoute(v1, "GET", "/system/session-idle", s.systemRoute("system:admin"), s.handleSessionIdleSettings)
	coreRoute(v1, "PUT", "/system/session-idle", s.systemRoute("system:admin"), s.handleSessionIdleSettings)
	coreRoute(v1, "GET", "/system/tracing", s.systemRoute("system:admin"), s.handleTracingSettings)
	coreRoute(v1, "PUT", "/system/tracing", s.systemRoute("system:admin"), s.handleTracingSettings)
	coreRoute(v1, "GET", "/system/host", s.systemRoute("system:admin"), s.handleHostMetrics)
	// The module selection: which optional modules the engine runs. Superadmin;
	// the change requires the deployment's administrative step-up, like activation.
	v1.Route("/console/modules", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleModuleSelection)
		coreRoute(r, "PUT", "/", s.systemRoute("system:admin"), s.handleSelectModules)
	})
	// The Updates page: read the installed and newest release; apply runs `olivares
	// upgrade` and restarts the engine on it. Superadmin; the apply needs the step-up.
	v1.Route("/console/updates", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("system:admin"), s.handleUpdateStatus)
		coreRoute(r, "POST", "/apply", s.systemRoute("system:admin"), s.handleApplyUpdate)
	})
	// Operational console endpoints. Effective config is already redacted and the
	// remaining reads expose no secrets, so they need no AAL3. The support bundle
	// aggregates config and logs and therefore adds an explicit AAL3 gate.
	coreRoute(v1, "GET", "/console/setup-status", s.systemRoute("system:admin"), s.handleSetupStatus)
	coreRoute(v1, "GET", "/console/health-summary", s.systemRoute("system:admin"), s.handleHealthSummary)
	coreRoute(v1, "GET", "/console/keys", s.systemRoute("system:admin"), s.handleKeyCustody)
	coreRoute(v1, "GET", "/console/bus", s.systemRoute("system:admin"), s.handleBusSnapshot)
	coreRoute(v1, "GET", "/console/exposure", s.systemRoute("system:admin"), s.handleConsoleExposureGet)
	coreRoute(v1, "PUT", "/console/exposure", s.systemRoute("system:admin"), s.handleConsoleExposurePut)
	// How the console looks (console_appearance.go): the styling, from Engineer, and the
	// organization's branding, from Business. Only the images are public: the sign-in page
	// shows them.
	styling := s.appearanceRoute(consoleStylingRefusal, ConsoleAppearance.Styling)
	coreRoute(v1, "GET", "/console/styling", s.systemRoute("system:admin"), styling)
	coreRoute(v1, "PUT", "/console/styling", s.systemRoute("system:admin"), styling)
	coreRoute(v1, "DELETE", "/console/styling", s.systemRoute("system:admin"), styling)
	branding := s.appearanceRoute(consoleBrandingRefusal, ConsoleAppearance.Branding)
	coreRoute(v1, "GET", "/console/branding", s.systemRoute("system:admin"), branding)
	coreRoute(v1, "PUT", "/console/branding", s.systemRoute("system:admin"), branding)
	coreRoute(v1, "DELETE", "/console/branding", s.systemRoute("system:admin"), branding)
	brandingAsset := s.appearanceRoute(consoleBrandingRefusal, ConsoleAppearance.BrandingAsset)
	coreRoute(v1, "GET", "/console/branding/assets/{slot}", s.systemRoute("system:admin"), brandingAsset)
	coreRoute(v1, "PUT", "/console/branding/assets/{slot}", s.systemRoute("system:admin"), brandingAsset)
	coreRoute(v1, "DELETE", "/console/branding/assets/{slot}", s.systemRoute("system:admin"), brandingAsset)
	coreRoute(v1, "GET", "/branding/assets/{slot}", publicRoute, s.appearanceRoute(consoleBrandingRefusal, ConsoleAppearance.PublicBrandingAsset))
	coreRoute(v1, "GET", "/console/config/effective", s.systemRoute("system:admin"), s.handleEffectiveConfig)
	coreRoute(v1, "POST", "/console/support-bundle", s.systemRoute("system:admin"), s.handleSupportBundle)
	coreRoute(v1, "POST", "/console/update-check", s.systemRoute("system:admin"), s.handleUpdateCheck)

	// disaster-recovery console surface — backup trigger, list, download,
	// restore, schedule, and job stream. Superadmin-gated (system:admin). The DR
	// service is optional: nil ⇒ each handler answers 501 honestly.
	v1.Route("/console/dr", func(r chi.Router) {
		coreRoute(r, "POST", "/backup", s.systemRoute("system:admin"), s.handleTriggerBackup)
		coreRoute(r, "POST", "/backup/cli", s.systemRoute("system:admin"), s.handleRecordCLIBackup)
		coreRoute(r, "GET", "/backups", s.systemRoute("system:admin"), s.handleListBackups)
		coreRoute(r, "GET", "/backups/{id}", s.systemRoute("system:admin"), s.handleGetBackup)
		coreRoute(r, "GET", "/backups/{id}/download", s.systemRoute("system:admin"), s.handleDownloadBackup)
		coreRoute(r, "DELETE", "/backups/{id}", s.systemRoute("system:admin"), s.handleDeleteBackup)
		coreRoute(r, "POST", "/restore/upload", s.systemRoute("system:admin"), s.handleRestoreUpload)
		coreRoute(r, "POST", "/restore/{id}/apply", s.systemRoute("system:admin"), s.handleRestoreApply)
		coreRoute(r, "POST", "/restore/{id}/approve", s.systemRoute("system:admin"), s.handleRestoreApprove)
		coreRoute(r, "GET", "/restore/pending", s.systemRoute("system:admin"), s.handleListPendingRestores)
		coreRoute(r, "GET", "/jobs", s.systemRoute("system:admin"), s.handleListDRJobs)
		coreRoute(r, "GET", "/jobs/{id}/stream", s.systemRoute("system:admin"), s.handleDRJobStream)
		coreRoute(r, "GET", "/schedule", s.systemRoute("system:admin"), s.handleGetDRSchedule)
		coreRoute(r, "PUT", "/schedule", s.systemRoute("system:admin"), s.handlePutDRSchedule)
	})
	// engine-log viewer — real-time SSE stream and ring-buffer snapshot.
	// Superadmin-gated. The log broker is optional: nil ⇒ 501.
	coreRoute(v1, "GET", "/console/logs/stream", s.systemRoute("system:admin"), s.handleLogStream)
	coreRoute(v1, "GET", "/console/logs/buffer", s.systemRoute("system:admin"), s.handleLogBuffer)
	coreRoute(v1, "POST", "/console/errors", s.humanSessionRoute, s.handleConsoleError)

	// per-connector health metrics — the connector-health dashboard
	// surface. Gated on health:status:read (any admin/viewer, not superadmin-only)
	// so the console health view can show per-connector operational state.
	coreRoute(v1, "GET", "/connectors/health", s.tenantRoute("health:status:read"), s.handleConnectorHealth)

	coreRoute(v1, "GET", "/access-edges", s.tenantRoute("accessgraph:read"), s.handleListAccessEdges)
	// GET /access-edges/drift was REMOVED in (C2): it served raw,
	// UNRECONCILED drift (cross-origin false positives). The reconciled drift lives
	// at module III's GET /v1/m/accessmap/drift, the single source consumed by the
	// Terraform provider and compliance. The store-level Drift accessor stays.

	// The security posture: confinement, sign-in and the ledger's state, read without a
	// write. Anyone who may read the ledger may read it.
	coreRoute(v1, "GET", "/security/posture", s.tenantRoute("audit:read"), s.handleSecurityPosture)
	// The supply chain page's own read permission: whoever can open the page reads its table.
	coreRoute(v1, "GET", "/attestation/components", s.tenantRoute("observability:attestation:read"), s.handleAttestationComponents)

	v1.Route("/audit", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.tenantRoute("audit:read"), s.handleAuditList)
		// Superadmin-only read of the system-tenant ledger (cross-tenant ops); the
		// tenant-scoped list above cannot reach it (resolveTenant rejects system).
		coreRoute(r, "GET", "/system", s.systemRoute(auth.PermSystemAdmin), s.handleSystemAuditList)
		coreRoute(r, "GET", "/verify", s.tenantRoute("audit:read"), s.handleAuditVerify)
		// The notification bell's read: newest first, not itself recorded.
		coreRoute(r, "GET", "/recent", s.tenantRoute("audit:read"), s.handleAuditRecent)
		// The Overview's blocks-today figure: a count of refused tool calls, not recorded.
		coreRoute(r, "GET", "/blocks", s.tenantRoute("audit:read"), s.handleAuditBlocks)
		coreRoute(r, "GET", "/export", s.tenantRoute("audit:read"), s.handleAuditExport)
		coreRoute(r, "GET", "/pubkey", s.tenantRoute("audit:read"), s.handleAuditPubkey)
	})

	v1.Route("/users", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.systemRoute("user:read"), s.handleListUsers)
		coreRoute(r, "POST", "/", s.systemRoute("user:write"), s.handleCreateUser)
		// internal-superadmin lifecycle. List superadmins (read), and
		// enable/disable an internal superadmin account (write, AAL3-gated, deny-
		// closed against total lockout). Disabling is non-destructive and reversible
		// — the global-principal counterpart to the tenant-scoped member removal (DELETE /members/{id}).
		coreRoute(r, "GET", "/superadmins", s.systemRoute("user:read"), s.handleListSuperadmins)
		coreRoute(r, "POST", "/{id}/disable", s.systemRoute("user:write"), s.handleDisableSuperadmin)
		coreRoute(r, "POST", "/{id}/enable", s.systemRoute("user:write"), s.handleEnableSuperadmin)
		// an administrator's view and reset of another account's TOTP
		// factor (tenant-scoped authenticator permission + AAL3; this grants
		// no onboarding or membership writes).
		coreRoute(r, "GET", "/{id}/totp", s.tenantRoute("membership:read"), s.handleUserTOTPStatus)
		coreRoute(r, "POST", "/{id}/totp/reset", s.tenantRoute(auth.PermAuthenticatorWrite), s.handleUserTOTPReset)
		coreRoute(r, "DELETE", "/{id}/sessions", s.tenantRoute("user:write"), s.handleUserSessionsDelete)
	})
	v1.Route("/tokens", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.authenticatedRoute, s.handleListTokens)
		coreRoute(r, "POST", "/", s.authenticatedRoute, s.handleIssueToken)
		coreRoute(r, "DELETE", "/{id}", s.authenticatedRoute, s.handleRevokeToken)
		coreRoute(r, "POST", "/{id}/rotate", s.authenticatedRoute, s.handleRotateToken)
	})
	coreRoute(v1, "POST", "/memberships", s.authenticatedRoute, s.handleGrantMembership)
	// the federated console search behind ⌘K. Any authenticated tenant
	// principal may call it; every kind is authorization-gated on its own read
	// permission inside the handler (deny-closed per kind, search.go).
	coreRoute(v1, "GET", "/search", s.authenticatedRoute, s.handleSearch)
	// the tenant member roster for the console members grid — every user with
	// a membership in the resolved tenant, enriched with effective role, workspace
	// scoping and directory groups. Tenant-scoped read (user:read). The grid's remove
	// action is the tenant-scoped DELETE below (user:write): a scoped offboard in
	// every edition, independent of the inbound SCIM server, which is Business.
	coreRoute(v1, "GET", "/members", s.tenantRoute("user:read"), s.handleListMembers)
	// The role a new person from the organization's identity provider,
	// directory or SCIM client receives (core/auth/default_role.go). Administrators
	// read it; choosing it is Business (edition_routes.go), as those sources are.
	coreRoute(v1, "GET", "/members/default-role", s.tenantRoute("membership:read"), s.handleGetDefaultRole)
	coreRoute(v1, "PUT", "/members/default-role", s.tenantRoute("membership:write"), s.handlePutDefaultRole)
	coreRoute(v1, "DELETE", "/members/{id}", s.tenantRoute("user:write"), s.handleRemoveMember)
	// An administrator's reset of a member's forgotten password, with the removal's
	// permission and step-up (handlers_members.go).
	coreRoute(v1, "POST", "/members/{id}/password", s.tenantRoute("user:write"), s.handleResetMemberPassword)
	// What the organization replaces now that a person has left, kept by their
	// removal: the secrets their sessions were given and the vault items they could read, by
	// name. Same permission as the removal; it answers for a person who is no longer a member.
	coreRoute(v1, "GET", "/members/{id}/to-replace", s.tenantRoute("user:write"), s.handleMemberToReplace)
	// The claims debug view of the organization's own identity providers: what the last
	// sign-in through each asserted, for the organization's administrators (Business).
	coreRoute(v1, "GET", "/members/sso-claims", s.tenantRoute("tenant:admin"), s.handleTenantSSOClaims)
	// Business: suspend a person without removing them, and bring them back
	// (MemberSuspender; the Community build answers 501 departments_unavailable).
	coreRoute(v1, "POST", "/members/{id}/suspend", s.tenantRoute("user:write"), s.handleSetMemberSuspended(true))
	coreRoute(v1, "POST", "/members/{id}/reactivate", s.tenantRoute("user:write"), s.handleSetMemberSuspended(false))
	// FASE X /: tenant-scoped console onboarding (distinct from the
	// superadmin-only POST /v1/users). Onboard a non-federated person into the
	// resolved tenant (membership:write + AAL3), invite by email or admin-set
	// password (handlers_onboarding.go). The accept leg is unauthenticated — the
	// single-use token is the gate (the invitee has no session yet).
	coreRoute(v1, "POST", "/onboard", s.tenantRoute("membership:write"), s.handleOnboardMember)
	v1.Route("/invites", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.tenantRoute("membership:read"), s.handleListInvites)
		coreRoute(r, "POST", "/accept", publicRoute, s.handleAcceptInvite)
		coreRoute(r, "POST", "/preview", publicRoute, s.handlePreviewInvite)
		coreRoute(r, "DELETE", "/{id}", s.tenantRoute("membership:write"), s.handleRevokeInvite)
		coreRoute(r, "POST", "/{id}/resend", s.tenantRoute("membership:write"), s.handleResendInvite)
	})
	// the operator's view of SCIM-provisioned groups and the group→role
	// mapping (a mapped group elevates its members' effective role in its tenant
	// — see core/auth ConfigureGroupRole/loadGrants). Deliberately NOT a SCIM
	// surface: the IdP pushes rosters, never roles.
	v1.Route("/groups", func(r chi.Router) {
		coreRoute(r, "GET", "/", s.tenantRoute("membership:read"), s.handleListGroups)
		// Business (GroupAdministrator): a group of the operator's own, and its roster.
		coreRoute(r, "POST", "/", s.tenantRoute("membership:write"), s.handleCreateGroup)
		coreRoute(r, "DELETE", "/{id}", s.tenantRoute("membership:write"), s.handleDeleteGroup)
		coreRoute(r, "PUT", "/{id}/members/{user_id}", s.tenantRoute("membership:write"), s.handleSetGroupMember(true))
		coreRoute(r, "DELETE", "/{id}/members/{user_id}", s.tenantRoute("membership:write"), s.handleSetGroupMember(false))
		coreRoute(r, "PUT", "/{id}/role", s.tenantRoute("membership:write"), s.handleSetGroupRole)
		// S256: nest a group under another (the group hierarchy). Owner/superadmin
		// authority, acyclic, operator-only — the IdP pushes membership, never shape.
		coreRoute(r, "PUT", "/{id}/parent", s.tenantRoute("membership:write"), s.handleSetGroupParent)
		// C4.3: file a group in a workspace of its tenant: the workspace's contents list
		// it, and its people are in that department (no membership changes).
		coreRoute(r, "PUT", "/{id}/workspace", s.tenantRoute("membership:write"), s.handleSetGroupWorkspace)
	})

	v1.Route("/system", func(r chi.Router) {
		// The configured registry is a secretless operational read used by the
		// residency selector. It is deployment-wide, so it remains superadmin-only.
		coreRoute(r, "GET", "/residency", s.systemRoute("system:admin"), s.handleResidencyRegistry)
		coreRoute(r, "POST", "/orgs", s.systemRoute("system:admin"), s.handleCreateOrg)
		coreRoute(r, "GET", "/orgs", s.systemRoute("system:admin"), s.handleListOrgs)
		coreRoute(r, "DELETE", "/orgs/{tenant}", s.systemRoute("system:admin"), s.handleDropOrg)
		// set/clear a tenant's data-residency pin (region). Deny-closed against
		// the residency registry (known region; the home region on a region-scoped
		// instance). Adopting residency for an existing local tenant is safe; moving a
		// tenant between regions is a data migration, out of this endpoint's scope.
		coreRoute(r, "PUT", "/orgs/{tenant}/region", s.systemRoute("system:admin"), s.handleSetOrgRegion)
		// withdraw or restore a tenant's SERVICE without deleting its data —
		// the intermediate door the cloud grace period needs, between serving a
		// tenant and hard-deleting it. Enforcement is the store guard
		// (core/suspension), so every path is covered, not just this API.
		coreRoute(r, "PUT", "/orgs/{tenant}/status", s.systemRoute("system:admin"), s.handleSetOrgStatus)
	})

	// SCIM 2.0 inbound service provider (RFC 7643/7644), mounted as a first-party
	// surface under /v1/scim/v2 (NOT a module — it reaches the auth partition that
	// modules cannot). Bearer-authed with a tenant-bound admin token. Business: the
	// Community build mounts the same routes and answers 501 after the admission
	// (handlers_scim_noenterprise.go); the implementation is in the private overlay.
	v1.Route("/scim/v2", func(r chi.Router) {
		coreRoute(r, "GET", "/Users", s.scimRoute("user:read"), s.scimListUsers)
		coreRoute(r, "POST", "/Users", s.scimRosterRoute, s.scimCreateUser)
		coreRoute(r, "GET", "/Users/{id}", s.scimRoute("user:read"), s.scimGetUser)
		coreRoute(r, "PUT", "/Users/{id}", s.scimRosterRoute, s.scimReplaceUser)
		coreRoute(r, "PATCH", "/Users/{id}", s.scimRosterRoute, s.scimPatchUser)
		coreRoute(r, "DELETE", "/Users/{id}", s.scimRosterRoute, s.scimDeleteUser)
		// Groups inbound is REAL since (was honest-501): provisioning +
		// memberships, with the group→role mapping kept operator-only (/v1/groups).
		coreRoute(r, "GET", "/Groups", s.scimRoute("user:read"), s.scimListGroups)
		coreRoute(r, "POST", "/Groups", s.scimRoute("user:write"), s.scimCreateGroup)
		coreRoute(r, "GET", "/Groups/{id}", s.scimRoute("user:read"), s.scimGetGroup)
		coreRoute(r, "PUT", "/Groups/{id}", s.scimRosterRoute, s.scimReplaceGroup)
		coreRoute(r, "PATCH", "/Groups/{id}", s.scimRosterRoute, s.scimPatchGroup)
		coreRoute(r, "DELETE", "/Groups/{id}", s.scimRoute("user:write"), s.scimDeleteGroup)
		coreRoute(r, "GET", "/ServiceProviderConfig", s.scimRoute("user:read"), s.scimSPConfig)
		coreRoute(r, "GET", "/ResourceTypes", s.scimRoute("user:read"), s.scimResourceTypes)
		coreRoute(r, "GET", "/ResourceTypes/{type}", s.scimRoute("user:read"), s.scimResourceType)
		coreRoute(r, "GET", "/Schemas", s.scimRoute("user:read"), s.scimSchemas)
		coreRoute(r, "GET", "/Schemas/{urn}", s.scimRoute("user:read"), s.scimSchema)
		// SCIM Security Event Token receiver (RFC 9967 over RFC 8935 push
		// delivery): async deprovisioning of agents/NHIs on event, not on next
		// poll (IDN-11). Bearer-authed like the rest of the provider.
		coreRoute(r, "POST", "/Events", s.scimRoute("user:write"), s.scimReceiveEvents)
	})

	// SSF 1.0 / CAEP 1.0 / RISC 1.0 receiver: continuous access
	// evaluation via SET push delivery (RFC 8935). Bearer-authed with a
	// tenant-bound token, same auth surface as the SCIM provider.
	v1.Route("/ssf", func(r chi.Router) {
		coreRoute(r, "POST", "/events", s.scimRoute("user:write"), s.caepReceiveEvents)
	})

	if err := s.mountModules(v1, modules); err != nil {
		return nil, err
	}
	r.Mount("/v1", v1)
	if err := checkRoutePolicies(r); err != nil {
		return nil, err
	}
	s.mux = r
	s.leafRoutes, s.mountPrefixes = collectLeafRoutes(r)
	return r, nil
}

// mountModules mounts each API module under /v1/m/<namespace>/, wrapping its
// routes with tenant resolution + authorization. It also collects the federated
// search registry: the core kinds first, then every kind a Searcher
// module contributes — rejecting duplicates and permissionless kinds at mount
// so a misdeclared kind can never reach the deny-closed per-request gate.
func (s *Server) mountModules(r chi.Router, modules []Module) error {
	s.searchKinds = s.coreSearchKinds()
	seenKinds := map[string]bool{}
	for _, k := range s.searchKinds {
		seenKinds[k.Kind] = true
	}
	// the scope-grantable permission catalog is defined BY the mounted module set,
	// so mounting rebuilds it from scratch rather than adding to whatever a previous
	// server left behind — otherwise a second server in the same process would leave the
	// first server's namespaces grantable and make the catalog depend on mount order.
	//
	// The honest cost of that choice, since a global has no owner: if a SECOND server is
	// constructed while a first is still serving, the first server's next
	// reprojectManaged sees the second's catalog, and a permission it can no longer
	// resolve is dropped from the projection — persisting a silently NARROWED
	// cedar-managed revision that stands until the next RBAC edit. Narrowing fails safe
	// (it removes authority, never adds it) but it is silent, which is the part worth
	// naming. The shipped binary constructs exactly one server (cmd/olivares boot.go) and
	// DR restore requires a restart, so this is out of reach in a deployment; it is
	// reachable for an embedder that runs two engines in one process, and for tests. The
	// fix, if that ever becomes a supported shape, is to hang the catalog off the Server
	// rather than the process — not to make the reset conditional.
	auth.ResetModuleCatalog()
	seen := map[string]bool{}
	for _, m := range modules {
		ns := m.APINamespace()
		if err := validateNamespace(ns); err != nil {
			return err
		}
		if seen[ns] {
			return errors.New("api: duplicate module namespace " + ns)
		}
		seen[ns] = true
		// Declaring a permission is what makes it grantable by a custom role or a scoped
		// grant. A malformed declaration fails the mount instead of silently
		// leaving the module's surface undelegable. NOTE: the permission's namespace is
		// deliberately NOT required to equal ns — the route-only console modules
		// (claude-policy, claude-agents, identity) reuse another module's namespace on
		// purpose, which is documented on the Module interface and measured: 3 of 33
		// modules do it.
		if err := auth.RegisterModulePermissions(m.Permissions()); err != nil {
			return fmt.Errorf("api: module %s: %w", ns, err)
		}
		if err := checkRoutePermsDeclared(m); err != nil {
			return err
		}
		// Register, then check, then mount: a governed route checked before its module's
		// actions are registered would be refused for the order, not for the rule.
		if d, ok := m.(ActionDeclarer); ok {
			if err := auth.RegisterModuleActions(ns, d.Actions()); err != nil {
				return fmt.Errorf("api: module %s: %w", ns, err)
			}
		}
		if err := checkGovernedRoutes(m, ns, s.principalEvidence); err != nil {
			return err
		}
		sub := chi.NewRouter()
		// The module's OWN capability adapter travels with its registrar, so every
		// route it registers is filed with the adapter of the module that registered
		// it. A module implementing none files nil, and its operations project as
		// not_supported rather than as the outer boolean.
		if s.liveModule != nil {
			sub.Use(s.moduleGate(ns))
		}
		projector, _ := m.(ModuleCapabilityProjector)
		m.APIRoutes(chiRegistrar{s: s, r: sub, ns: ns, projector: projector})
		refuser, refuses := m.(NamespaceRefuser)
		if refuses {
			_, _, _, refuses = refuser.NamespaceRefusal()
		}
		standIn, isStandIn := m.(EditionStandIn)
		standInActive := isStandIn && standIn.IsEditionStandIn()
		if len(sub.Routes()) == 0 || standInActive {
			if s.routelessNamespaces == nil {
				s.routelessNamespaces = map[string]bool{}
			}
			s.routelessNamespaces[ns] = true
		}
		if (s.liveModule != nil || s.editionRouteGate != nil || refuses) && (len(sub.Routes()) == 0 || standInActive) {
			// chi runs a router's middleware only once it has a route; an empty router answers
			// with its NotFound handler alone. For a module without routes of its own (an event
			// consumer, the session cockpit's placeholder) or an edition stand-in that mounts
			// only its Community floor routes, those handlers are the gate, so the router gains
			// no route: first the edition of its namespace, which the route gate never asks
			// because chi matches no route here, then the module's own gate, then the
			// namespace's own refusal where the module declares one.
			var notFound http.Handler = http.HandlerFunc(routeNotFound)
			var methodNotAllowed http.Handler = http.HandlerFunc(routeMethodNotAllowed)
			if refuses {
				notFound = s.namespaceRefusal(refuser)
				methodNotAllowed = s.namespaceRefusal(refuser)
			}
			if s.liveModule != nil {
				notFound = s.moduleGate(ns)(notFound)
				methodNotAllowed = s.moduleGate(ns)(methodNotAllowed)
			}
			sub.NotFound(s.editionNamespace(ns, notFound).ServeHTTP)
			if standInActive {
				sub.MethodNotAllowed(s.editionNamespace(ns, methodNotAllowed).ServeHTTP)
			}
		}
		r.Mount("/m/"+ns, sub)
		if reader, ok := m.(DepartmentReader); ok {
			s.departmentReader = reader
		}
		if wa, ok := m.(WorkspaceAdministration); ok {
			s.workspaceAdmin = wa
		}
		if sr, ok := m.(Searcher); ok {
			for _, k := range sr.SearchKinds() {
				if k.Kind == "" || k.Permission == "" || k.Search == nil {
					return errors.New("api: module " + ns + " declared an incomplete search kind")
				}
				if seenKinds[k.Kind] {
					return errors.New("api: duplicate search kind " + k.Kind)
				}
				seenKinds[k.Kind] = true
				if s.liveModule != nil {
					k.Search = s.gatedSearch(ns, k.Search)
				}
				s.searchKinds = append(s.searchKinds, k)
			}
		}
	}
	return nil
}

// checkRoutePermsDeclared enforces the Module contract that Permissions() declares the
// permissions the module's routes require (modules.go) — "so roles can grant them". It is
// a boot invariant, not a style rule: an undeclared route permission never reaches the
// scope-grantable catalog, so its route rides the module verb tier alone and can be
// neither delegated to a scoped admin nor excluded by a custom role. governance shipped
// three such permissions across five agent-risk routes until measured it.
//
// It replays APIRoutes against a recording registrar — the same double-call the OpenAPI
// document already relies on (collectModuleRoutes), so a module that cannot tolerate it
// is already broken. No handler runs and no route is mounted by the replay.
// PrincipalEvidenceProducer reconstructs a principal's authority inside one tenant, carrying the
// private provenance AuthorizeEvidence consumes. core/auth's *Authenticator satisfies it.
type PrincipalEvidenceProducer interface {
	ResolvePrincipalScope(context.Context, auth.PrincipalRef, model.TenantID) (auth.Principal, error)
}

// checkGovernedRoutes refuses to start a server whose governed routes cannot work, and it asks
// BOTH questions in ONE replay of the module's routes.
//
// ⛔ ONE REPLAY AND ONE ERROR PATH, because they are one question in two halves: «can this
// governed route ever decide?». Without an evidence producer it can never mint a witness; with an
// action its module did not declare, the action reaches the policy engine as an entity nobody
// registered. Either makes the route useless, and both are visible here, the only place in the
// tree that sees ALL of a module's routes BEFORE they are mounted.
//
// ⛔ AND IT RETURNS AN ERROR, NOT A PANIC; an earlier claim said so before it was true. The action
// check lived in HandlePolicy and panicked, while the written claim was «api.New returns an error
// naming the rule»: the case that checked it had to turn the panic into data with `recover`, the
// mark of a claim that does not fit its code. Here it is true: `mountModules` propagates,
// `api.New` returns, and the case reads it without recovering anything.
//
// The composition root supplies the authenticator as PrincipalEvidenceProducer.
// Modules such as gitpublish register governed routes, which require a producer.
// Any named Cedar action must be declared by the module. At request time the API
// middleware reconstructs the principal through ResolvePrincipalScope; this
// startup check only validates the wiring and action declarations.
func checkGovernedRoutes(m Module, ns string, producer PrincipalEvidenceProducer) error {
	var routes []moduleRoute
	m.APIRoutes(recordingRegistrar{ns: ns, out: &routes})
	var governed []string
	for _, r := range routes {
		if !r.governed {
			continue
		}
		governed = append(governed, r.method+" "+r.pattern)
		// ⛔ AGAINST WHAT THIS MODULE DECLARED, not a global catalog: a route that names another
		// module's action mounts today and stops mounting the day that module is not loaded, or
		// depending on the order the two mount in. The message states the RULE, because a bare
		// «not declared» does not say where to declare it.
		if r.cedarAction != "" && !auth.ModuleDeclaresAction(ns, auth.CedarAction(r.cedarAction)) {
			return fmt.Errorf(
				"api: route %s %s declares Cedar action %q, which module %q does not declare; a "+
					"module may only name actions it declares itself (add it to Actions())",
				r.method, r.pattern, r.cedarAction, ns)
		}
	}
	if len(governed) == 0 || producer != nil {
		return nil
	}
	return fmt.Errorf(
		"api: module %q registers %d governed route(s) (%s) but no PrincipalEvidenceProducer is "+
			"wired, so AuthorizeRoute can never mint a witness and every one of them would answer "+
			"503: install one in the composition root before mounting them",
		ns, len(governed), strings.Join(governed, ", "))
}

func checkRoutePermsDeclared(m Module) error {
	declared := map[auth.Permission]bool{}
	for _, p := range m.Permissions() {
		declared[p] = true
	}
	var routes []moduleRoute
	m.APIRoutes(recordingRegistrar{ns: m.APINamespace(), out: &routes})
	missing := map[auth.Permission]bool{}
	var names []string
	for _, r := range routes {
		if r.system {
			continue
		} // Fixed core system:admin permission; never module-delegable.
		permissions := []auth.Permission{r.perm}
		if r.deniedReadPermission != "" {
			permissions = append(permissions, r.deniedReadPermission)
		}
		for _, perm := range permissions {
			if !declared[perm] && !missing[perm] {
				missing[perm] = true
				names = append(names, string(perm))
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return fmt.Errorf("api: module %s mounts routes requiring undeclared permissions %v; add them to Permissions() so a role can grant them",
		m.APINamespace(), names)
}

// chiRegistrar adapts chi to the RouteRegistrar seam, wrapping every module route
// with the standard authorize-then-handle flow bound to a single tenant.
type chiRegistrar struct {
	s  *Server
	r  chi.Router
	ns string
	// responseHeaders are set on the ResponseWriter BEFORE anything in the mounted
	// closure can write, so they reach the engine's own refusals — the entity
	// lineage denial, the authorization denial, the concealed not-found and the
	// deferred locator error — and not only the module handler's own responses.
	// It is nil for every route that does not ask, which is all of them by default.
	responseHeaders map[string]string
	// collectionScope is the workspace selector declared for the COLLECTION routes
	// mounted through this registrar value. Like responseHeaders it travels on a COPY
	// (withCollectionScope), so one route can never observe another's declaration, and
	// it is nil for every route that did not ask — which is all of them by default.
	collectionScope *CollectionScopeRef
	// projector is the module's own capability adapter, or nil when the module
	// implements none. It is set once by mountModules from the module being mounted.
	projector ModuleCapabilityProjector
	// memberDoor marks a route mounted through HandleMember (member_routes.go), and
	// memberClosedBy is the permission whose explicit refusal closes it.
	memberDoor     bool
	memberClosedBy auth.Permission
}

// WithCollectionScope returns a COPY of the registrar carrying scope. The registrar is
// a value, so the declaration cannot leak onto any other route mounted through the
// same seam — the identical argument withResponseHeaders makes.
func (cr chiRegistrar) WithCollectionScope(scope CollectionScopeRef) RouteRegistrar {
	if scope.WorkspaceQueryParam == "" && scope.WorkspaceBodyField == "" && !scope.PrincipalWorkspace {
		// A declaration with no selector names nothing to corroborate. Returning the
		// registrar unchanged keeps the route mounting exactly as it always did, which
		// is the direction that authorizes LESS.
		return cr
	}
	copied := scope
	cr.collectionScope = &copied
	return cr
}

func (cr chiRegistrar) Handle(method, pattern string, perm auth.Permission, h ModuleHandler) {
	cr.handle(method, pattern, perm, nil, auth.RouteMetadata{}, ungovernedRoute, h)
}

// NoStoreRouteRegistrar is the OPTIONAL capability a module asserts when EVERY
// response of a route — success and refusal alike — must carry
// `Cache-Control: no-store`.
//
// ⛔ IT IS AN OPTIONAL CAPABILITY ON THE CONCRETE REGISTRARS, this repository's
// documented idiom (HandlePolicy above, core/store's EpochFencer). Adding it to
// RouteRegistrar would break every implementer and test double for something no
// other module wants today.
//
// ⛔ AND, AS recordingRegistrar.HandlePolicy PUT IT, AN OPTIONAL CAPABILITY FOUND
// BY ASSERTION PUTS THE BURDEN ON EVERY REGISTRAR THAT ANSWERS: both in-tree
// registrars implement it, so the published document and the mounted server
// describe the same routes.
//
// ⛔ IT REACHES THE PRE-ROUTING REFUSALS TOO, AND THAT WAS A CORRECTION.
// An earlier version of this comment declared the opposite as a settled limit:
// that a refusal written by a global middleware before chi routes the request —
// the 401 from `authenticate`, the 429 from `rateLimit` — could not carry the
// header without changing global transport semantics for every route. An
// independent HTTP witness measured both leaving `Cache-Control` absent, and the
// stated reason did not hold: applying a route's OWN declared response metadata
// before an early writer opts no sibling into anything. `routeResponseMetadata`
// does exactly that, and a plain sibling mounted through this same registrar
// still sends no cache directive.
//
// So the declaration now covers every response of the route, including the two
// written before routing, and the published contract says so for all of them.
type NoStoreRouteRegistrar interface {
	// HandleNoStore mounts a collection route whose every response carries no-store.
	HandleNoStore(method, pattern string, perm auth.Permission, handler ModuleHandler)
	// HandleEntityNoStore mounts an entity route whose every response carries no-store.
	HandleEntityNoStore(method, pattern string, perm auth.Permission, ref EntityRef, handler ModuleHandler)
}

// NoStoreResponseHeaders is the exact header set the capability applies. It is a
// function, not a literal, so the runtime and the published contract cite one
// source instead of two spellings of the same intent.
func NoStoreResponseHeaders() map[string]string {
	return map[string]string{"Cache-Control": "no-store"}
}

// declareRouteResponseHeaders records a route's response metadata under the FULL
// pattern the router reports for it, so routeResponseMetadata can find it before
// the request is routed.
//
// The key is built from the mount layout (`/v1/m/<namespace>` + the module's own
// pattern) rather than guessed: mountModules mounts every module there and
// nowhere else. A key that did not match what chi reports would apply nothing —
// silently — so core/api's capability test drives a REAL invalid-credential 401
// and a REAL limiter 429 through a mounted server rather than inspecting this map.
//
// ⛔ THE DECLARATION IS PER ROUTE AND IMMUTABLE ONCE FILED. Each entry is a fresh
// COPY of the registrar's map, so one route can never observe or alter another's,
// and the table is written ONLY here — inside mountModules, during New — and read
// only afterwards, from the request path. Nothing at request time writes to it,
// so a served request cannot give a route a directive it did not declare.
func (cr chiRegistrar) declareRouteResponseHeaders(method, pattern string) {
	if len(cr.responseHeaders) == 0 || cr.s == nil {
		return
	}
	if cr.s.routeResponseHeaders == nil {
		cr.s.routeResponseHeaders = map[string]map[string]string{}
	}
	copied := make(map[string]string, len(cr.responseHeaders))
	for name, value := range cr.responseHeaders {
		copied[name] = value
	}
	cr.s.routeResponseHeaders[method+" "+canonicalRoutePattern("/v1/m/"+cr.ns+pattern)] = copied
}

// routeResponseMetadata applies a matched route's DECLARED response headers
// before any middleware downstream of it can answer.
//
// ⛔ WHY IT EXISTS AT ALL, since a route already sets its own headers. Those two
// are not the same coverage. The route's own loop runs inside the mounted
// closure, so it reaches every answer the ROUTE produces — including the engine's
// entity-lineage denial and concealed not-found — but nothing that answers
// earlier. `authenticate` refuses an invalid supplied credential and `rateLimit`
// refuses a throttled caller BEFORE chi routes the request at all, and an
// independent HTTP witness measured both leaving `Cache-Control` absent. This
// middleware closes exactly those, and the route's own loop stays: it is the one
// that still applies when a registrar is exercised without the full chain.
//
// ⛔ AND IT IS NOT A GLOBAL CACHE POLICY. It applies only what a route DECLARED,
// to that route. A sibling mounted through the same registrar without a
// declaration matches nothing here and still sends no cache directive, which the
// capability test asserts in the same run as the two refusals above.
//
// The pattern is resolved with chi's own matcher over the built router, AND with
// chi's own choice of routing path and method, so this cannot drift from how the
// request will actually be routed. Matching costs one radix-tree lookup and
// happens only while at least one route has declared something.
func (s *Server) routeResponseMetadata(next http.Handler) http.Handler {
	// ⚠ THE EMPTY-TABLE CHECK IS INSIDE THE CLOSURE, NOT HERE. The middleware chain
	// is assembled before mountModules runs, so at build time NO route has declared
	// anything yet; short-circuiting on that would remove this middleware from
	// every server permanently — including the one whose routes declare something a
	// moment later. deprecationHeaders may short-circuit because its table is set
	// in New; this one is filled during mounting.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(s.routeResponseHeaders) > 0 && s.mux != nil {
			// A FRESH route context — the live one must not be mutated — matched
			// against the built router with the EFFECTIVE method and path chi will
			// itself dispatch on, then canonicalised the same way the pattern was
			// filed. Nothing about the request is decoded or rewritten.
			method, routePath := effectiveChiRouteRequest(r)
			rctx := chi.NewRouteContext()
			if s.mux.Match(rctx, method, routePath) {
				key := method + " " + canonicalRoutePattern(rctx.RoutePattern())
				for name, value := range s.routeResponseHeaders[key] {
					w.Header().Set(name, value)
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// effectiveChiRouteRequest reports the method and path the mounted router will
// actually dispatch this request on, chosen exactly as chi chooses them.
//
// ⛔ IT EXISTS BECAUSE "THE SAME MATCHER" IS NOT "THE SAME RESOLUTION".
// routeResponseMetadata used to call Match with `r.URL.Path`, and an independent
// HTTP witness measured the consequence on the real mounted K3 router: chi's
// routeHTTP prefers a non-empty `URL.RawPath`, so for an ESCAPED URL the two
// disagreed about which route was being served, in both directions —
//
//   - GET /v1/m/sessions/channels/bad%2Fid/grants with an invalid bearer.
//     chi routes it to the declared grant sheet ({id}/grants, id="bad%2Fid");
//     the decoded Path is .../channels/bad/id/grants, which matches nothing. The
//     pre-routing 401 of a route that DID declare no-store went out without it.
//   - GET /v1/m/sessions/channels/%61dministration. chi routes the raw literal to
//     the ordinary {id} detail route, which declares nothing; the decoded Path is
//     .../channels/administration, the catalog. A route that declared NOTHING was
//     given the catalog's directive, on its 401 and on its authenticated 404.
//
// The second is the one that matters most: applying a declaration to a route that
// never made it is exactly the "global cache policy" this middleware is not
// allowed to become, arriving through the back door.
//
// ⚠ THE CURE IS TO MATCH WHAT CHI MATCHES, NEVER TO DECODE THE REQUEST. Rewriting
// `r.URL` so the decoded path routes "correctly" would change what the ROUTER
// sees, i.e. change dispatch to fit the metadata guess — the opposite of the
// requirement. This function only reads.
//
// The order below is chi's own (mux.go routeHTTP): a route context already
// carrying a RoutePath wins (a parent router that has consumed a prefix), then a
// non-empty RawPath, then Path, then "/". The live route context is READ and
// never written; chi installs it in Mux.ServeHTTP before the middleware chain
// runs, so at this depth RoutePath and RouteMethod are empty and the RawPath term
// is the material one — but reading them keeps this correct if the engine is ever
// mounted under a parent router.
//
// ⚠ `deprecationHeaders` (stability.go) performs the same class of pre-routing
// resolution and still selects `URL.Path`. That is NOT changed here: it is a
// different subsystem with its own table, contract and tests, and this task is
// bounded to the response-metadata resolver. It is named so that the next reader
// does not conclude from the earlier version of the comment above — which said
// this reused the deprecation idiom — that the two are still identical. They are
// not: this one follows dispatch, that one does not.
func effectiveChiRouteRequest(r *http.Request) (method, routePath string) {
	method = r.Method
	if rctx := chi.RouteContext(r.Context()); rctx != nil {
		routePath = rctx.RoutePath
		if rctx.RouteMethod != "" {
			method = rctx.RouteMethod
		}
	}
	if routePath == "" {
		if r.URL.RawPath != "" {
			routePath = r.URL.RawPath
		} else {
			routePath = r.URL.Path
		}
		if routePath == "" {
			routePath = "/"
		}
	}
	return method, routePath
}

func (cr chiRegistrar) HandleNoStore(
	method, pattern string, perm auth.Permission, h ModuleHandler,
) {
	cr.withResponseHeaders(NoStoreResponseHeaders()).Handle(method, pattern, perm, h)
}

func (cr chiRegistrar) HandleEntityNoStore(
	method, pattern string, perm auth.Permission, ref EntityRef, h ModuleHandler,
) {
	cr.withResponseHeaders(NoStoreResponseHeaders()).HandleEntity(method, pattern, perm, ref, h)
}

// withResponseHeaders returns a COPY of the registrar carrying the headers. The
// registrar is a value, so the copy cannot leak the declaration onto any other
// route mounted through the same seam.
func (cr chiRegistrar) withResponseHeaders(headers map[string]string) chiRegistrar {
	if len(headers) == 0 {
		return cr
	}
	copied := make(map[string]string, len(headers))
	for name, value := range headers {
		copied[name] = value
	}
	cr.responseHeaders = copied
	return cr
}

// entityRefFor is the mapping from a route's declared metadata to the reference the engine
// uses to find the row.
//
// ⛔ IT IS A FUNCTION SO THAT THE MAPPING CAN BE OBSERVED WITHOUT A TEST-ONLY FIELD ON THE
// REGISTRAR. The defect it fixes (B01) was not that the route declared nothing - it was that
// the declaration did not REACH the engine, so the test that matters reads what is handed
// over rather than what was declared. Inlined, that step had nowhere to be looked at except
// through a mounted server, and a test that mounts one is measuring five things at once.
//
// ⛔ AND THE LOCATOR TRAVELS WITH THE KIND. Without it the engine has an entity kind and no
// way to find the row, so it denies BEFORE the handler - the route is mounted, reachable and
// unusable, and the failure looks like an authorization decision. RouteMetadata.Validate
// refuses that combination at boot, so a ref built here always carries exactly one locator.
func entityRefFor(meta RouteMetadata) *EntityRef {
	if meta.CoreKind == CoreKindNone {
		// A route that resolves its own resource gets no ref: handing it one would send it
		// through a row lookup it does not want and cannot satisfy.
		return nil
	}
	// ⛔ ALL FIVE, NOT THREE. This used to carry CoreKind and the two locators and drop
	// ResourceKind and ConcealDeniedAsNotFound on the floor, so the policy door could describe
	// WHERE the row is and not WHAT it is nor how a denial should look. The kind is not
	// presentation: with it empty the server derives the kind from the permission, and the
	// scope resolver only adds a session's agent groups when the kind is `session`.
	return &EntityRef{
		CoreKind:                meta.CoreKind,
		IDParam:                 meta.IDParam,
		BodyIDField:             meta.BodyIDField,
		ResourceKind:            meta.ResourceKind,
		ConcealDeniedAsNotFound: meta.ConcealDeniedAsNotFound,
	}
}

// HandlePolicy mounts a route WITH its sealed metadata (V269 / architecture §7.1).
//
// ⛔ IT IS A METHOD ON THE CONCRETE REGISTRAR AND NOT A METHOD ON RouteRegistrar, which is
// this repository's own idiom for an optional capability — core/store documents EpochFencer
// the same way ("asserted like AuditSpoolStatuser / CanonicalWalker"). Adding it to the
// interface would break every implementer, test doubles included, for a capability most
// modules do not want; a type assertion lets the module that needs it ask, and lets one that
// finds it absent decide what to do rather than be told at compile time.
//
// ⛔ AND A MODULE THAT FINDS IT ABSENT MUST NOT FALL BACK TO Handle FOR A GOVERNED ROUTE.
// Handle carries method, pattern and permission and drops the AAL floor, the Cedar action,
// the scoped-grant requirement and the row lineage, so the route would serve under
// substantially weaker authorization than its table declares. That is finding B01 of the
// 2026-09-03 contrast, and the fix is this method existing rather than a comment asking
// callers to be careful.
func (cr chiRegistrar) HandlePolicy(method, pattern string, perm auth.Permission, meta RouteMetadata, h ModuleHandler) {
	if err := meta.Validate(); err != nil {
		// AT MOUNT, AND IT PANICS, exactly as HandleEntity does for an impossible EntityRef:
		// registration runs at boot inside the composition root, so a panic is a REFUSAL TO
		// START with the reason in the message. Deferring to the first request would serve
		// every other route while this one waited to be discovered.
		panic(fmt.Sprintf("%v (namespace %q, %s %s)", err, cr.ns, method, pattern))
	}
	// The action is not checked here: checkGovernedRoutes does it before the mount and returns
	// an error, which a test of api.New can read without recovering from a panic.
	ref := entityRefFor(meta)

	// ⛔ AND THE REF IS VALIDATED TOO, WHICH THIS DOOR DID NOT DO. meta.Validate answers
	// questions about the METADATA; validateCoreEntityRef answers the ones about the ROW and
	// its resolver, and only the second can see that a CoreKind route was mounted with no
	// CoreEntityAuthorizationResolver wired. Options promises to refuse such a mount; without
	// this call the promise was kept by HandleEntity and broken here, and the nil surfaced on
	// the first request instead of at boot - as a denial, which is the one failure a reader
	// cannot tell from working correctly.
	if ref != nil {
		if err := validateCoreEntityRef(*ref, cr.s.coreEntityResolver); err != nil {
			panic(fmt.Sprintf("%v (namespace %q, %s %s)", err, cr.ns, method, pattern))
		}
	}
	cr.handle(method, pattern, perm, ref, meta.RouteMetadata, governedRoute, h)
}

// HandleSealed is the governed door that accepts ONLY metadata which went through SealRoute.
//
// ⛔ IT EXISTS BECAUSE HandlePolicy CANNOT REFUSE A LITERAL, and a seal nobody has to use is a
// convention rather than a mechanism. api.RouteMetadata embeds auth.RouteMetadata, which
// PROMOTES its exported fields, so any caller could write MinimumAAL back to zero or
// RequireScopedGrant to false between declaring a route and registering it — and the route would
// mount looking exactly like one that had asked for less. SealedRoute keeps that value
// unexported and offers only tightenings, so the loosening is not something a caller must
// remember not to write: it is something they cannot spell.
//
// ⚠ AND THIS DOES NOT CLOSE R-629 ON ITS OWN, which is why the fila stays open. While
// HandlePolicy still accepts a literal, this door is the safe one rather than the only one. The
// switchover — HandlePolicy retiring or requiring the seal — moves six call sites that live in a
// module whose package does not compile against the current pin, so it lands with that pin and
// not before. Delivering it today would mean shipping a change whose composition root never
// compiled.
func (cr chiRegistrar) HandleSealed(method, pattern string, perm auth.Permission, s SealedRoute, h ModuleHandler) {
	if !s.IsSealed() {
		// AT MOUNT AND IT PANICS, like its neighbors: a zero SealedRoute carries a zero
		// RouteMetadata, which is perfectly legal metadata, so without this the door would
		// silently register the historical unrestricted route in place of whatever the caller
		// meant to seal.
		panic(fmt.Sprintf(
			"api: HandleSealed was given metadata that never went through SealRoute "+
				"(namespace %q, %s %s)", cr.ns, method, pattern))
	}
	cr.HandlePolicy(method, pattern, perm, s.Metadata(), h)
}

// HandleSealedEntity is HandleSealed for a route that acts on one stored row of its module:
// the decision is asked about that row and the workspace it is stored with, as HandleEntity
// asks it, instead of about the collection. Without it a person placed in a department was
// refused at the door on their own department's rows, because the collection names no
// workspace and the placement refuses a change that names none.
//
// The seal carries what the route requires and ref says where the row is. A seal that names a
// row too would be a second answer to that question, so it is refused, as is a ref without a
// module kind and without the column of its workspace: that one would decide about the
// collection again and look like this door. HandleSealed serves the routes on core rows.
func (cr chiRegistrar) HandleSealedEntity(method, pattern string, perm auth.Permission, s SealedRoute, ref EntityRef, h ModuleHandler) {
	refuse := func(why any) {
		// At mount and it panics, as its neighbors do.
		panic(fmt.Sprintf("api: HandleSealedEntity: %v (namespace %q, %s %s)", why, cr.ns, method, pattern))
	}
	if !s.IsSealed() {
		refuse("the metadata never went through SealRoute")
	}
	meta := s.Metadata()
	if err := meta.Validate(); err != nil {
		refuse(err)
	}
	if meta.CoreKind != CoreKindNone || meta.ResourceKind != "" || meta.ConcealDeniedAsNotFound {
		refuse("the entity reference names the row, not the sealed metadata")
	}
	if ref.Kind == "" || ref.WorkspaceColumn == "" || ref.IDParam == "" {
		refuse("the entity reference must name a module kind, its workspace column and its path parameter")
	}
	if err := validateCoreEntityRef(ref, cr.s.coreEntityResolver); err != nil {
		refuse(err)
	}
	cr.handle(method, pattern, perm, &ref, meta.RouteMetadata, governedRoute, h)
}

// HandleEntity mounts an entity route: the row is read BEFORE authorization so the
// scoped engine sees the entity's stored lineage rather than a collection-level
// blank. See EntityRef.
func (cr chiRegistrar) HandleEntity(method, pattern string, perm auth.Permission, ref EntityRef, h ModuleHandler) {
	// ⛔ AT MOUNT, AND IT PANICS. Registration runs at boot inside the composition
	// root, so a panic here is a REFUSAL TO START with the reason in the message —
	// the loud end of the same choice entityResource already makes for its own
	// mutually-exclusive fields. The alternative, deferring to the first request,
	// would serve every other route while this one waited to be discovered.
	if err := validateCoreEntityRef(ref, cr.s.coreEntityResolver); err != nil {
		panic(fmt.Sprintf("%v (namespace %q, %s %s)", err, cr.ns, method, pattern))
	}
	cr.handle(method, pattern, perm, &ref, auth.RouteMetadata{}, ungovernedRoute, h)
}

// restoredRequestBody replays the bytes consumed by the body entity locator and
// then continues with the unread tail. Retaining the original Closer preserves
// the request body's lifecycle even when the bounded probe stopped at max+1.
type restoredRequestBody struct {
	io.Reader
	io.Closer
}

// bodyEntityID locates one canonical top-level JSON string without interpreting the
// rest of the module payload. It deliberately does not reject unknown fields:
// semantic closure belongs to the module's decoder after authorization.
//
// The body is restored before returning on every path. The max+1 probe both
// proves the limit and avoids buffering an unbounded unauthenticated request.
func bodyEntityID(r *http.Request, field string) (string, error) {
	return bodyEntityString(r, field, false)
}

func bodyEntityString(r *http.Request, field string, optional bool) (string, error) {
	if r.Body == nil {
		return "", auth.ClientErrorf(errBadRequest, "entity body is absent")
	}
	original := r.Body
	raw, readErr := io.ReadAll(io.LimitReader(original, maxBodyBytes+1))
	r.Body = restoredRequestBody{
		Reader: io.MultiReader(bytes.NewReader(raw), original),
		Closer: original,
	}
	if readErr != nil {
		return "", auth.ClientErrorf(errBadRequest, "read entity body")
	}
	if len(raw) > maxBodyBytes {
		return "", errRequestBodyTooLarge
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	first, err := dec.Token()
	if err != nil {
		return "", auth.ClientErrorf(errBadRequest, "invalid entity body")
	}
	open, ok := first.(json.Delim)
	if !ok || open != '{' {
		return "", auth.ClientErrorf(errBadRequest, "entity body must be an object")
	}

	var (
		id    string
		found bool
	)
	for dec.More() {
		nameToken, tokenErr := dec.Token()
		if tokenErr != nil {
			return "", auth.ClientErrorf(errBadRequest, "invalid entity body field")
		}
		name, ok := nameToken.(string)
		if !ok {
			return "", auth.ClientErrorf(errBadRequest, "invalid entity body field name")
		}
		var value json.RawMessage
		if decodeErr := dec.Decode(&value); decodeErr != nil {
			return "", auth.ClientErrorf(errBadRequest, "invalid entity body field value")
		}
		if !strings.EqualFold(name, field) {
			continue
		}
		// encoding/json accepts case-insensitive struct aliases. Refuse them
		// here so its later decoder cannot replace the admitted selector or ID.
		if name != field {
			return "", auth.ClientErrorf(errBadRequest, "noncanonical entity body field")
		}
		if found {
			return "", auth.ClientErrorf(errBadRequest, "duplicate entity body field")
		}
		found = true
		if decodeErr := json.Unmarshal(value, &id); decodeErr != nil {
			return "", auth.ClientErrorf(errBadRequest, "entity body field must be a string")
		}
	}
	last, err := dec.Token()
	if err != nil {
		return "", auth.ClientErrorf(errBadRequest, "invalid entity body object")
	}
	closeTok, ok := last.(json.Delim)
	if !ok || closeTok != '}' {
		return "", auth.ClientErrorf(errBadRequest, "invalid entity body object")
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return "", auth.ClientErrorf(errBadRequest, "entity body has trailing data")
	}
	if (!found || id == "") && !optional {
		return "", auth.ClientErrorf(errBadRequest, "entity body field is absent")
	}
	return id, nil
}

func entityBaseResource(perm auth.Permission, ref EntityRef) auth.ResourceAttrs {
	res := auth.ResourceFor(perm)
	if ref.ResourceKind != "" {
		res.Kind = ref.ResourceKind
	}
	return res
}

// entityResource resolves the authorization resource for an entity route by reading the
// STORED row: the id from the declared path parameter or body field, and the workspace
// from the column the module declared.
//
// Everything authoritative comes from the store, never from the request — a caller cannot
// name a workspace it does not own its way into a grant, which is the property
// declaredScope was written to protect and this strengthens rather than relaxes.
//
// It fails CLOSED on a store error. Ordinary routes degrade to collection level — id
// set, no workspace — when the row is missing and leave the handler to write 404.
// A ConcealDeniedAsNotFound route additionally receives the found witness so its wrapper
// can unify absence and denial without confusing an unavailable lookup with either. A
// blank workspace is an entity with no lineage, and no tree grant may match it.
func (cr chiRegistrar) entityResource(
	r *http.Request,
	perm auth.Permission,
	ref EntityRef,
	bodyFields map[string]string,
) (auth.ResourceAttrs, model.TenantID, bool, model.Record, auth.Permission, error, error) {
	res := entityBaseResource(perm, ref)
	if ref.BodyKindField != "" {
		kind, err := bodyEntityID(r, ref.BodyKindField)
		if err != nil {
			return res, "", false, nil, "", err, nil
		}
		selected, known := ref.BodyKinds[kind]
		if !known {
			return res, "", false, nil, "", auth.ClientErrorf(errBadRequest, "unknown entity body kind"), nil
		}
		bodyFields[ref.BodyKindField] = kind
		return cr.entityResource(r, perm, selected, bodyFields)
	}
	if (ref.IDParam == "") == (ref.BodyIDField == "") {
		return res, "", false, nil, ref.DeniedReadPermission, nil, errors.New(
			"api: entity route must declare exactly one of IDParam and BodyIDField",
		)
	}
	// A concealing route must be able to establish whether the row exists, so it needs
	// a kind — either the external Kind or, since V269, a CoreKind. Accepting only the
	// first made CoreKind and conceal-404 MUTUALLY UNREACHABLE: coreentity.go refuses a
	// route that declares both kinds, and this refused a concealing route that declared
	// only the core one, so the exact combination COCKPIT-02 requires could not exist.
	// An adversarial contrast found it by reading the two guards together; neither test
	// saw it alone, because the mount-time validator never runs entityResource.
	if ref.ConcealDeniedAsNotFound && ref.Kind == "" && ref.CoreKind == CoreKindNone {
		return res, "", false, nil, ref.DeniedReadPermission, nil, errors.New(
			"api: a concealed entity route must declare Kind or CoreKind",
		)
	}
	id := ""
	if ref.IDParam != "" {
		id = chi.URLParam(r, ref.IDParam)
	} else {
		var locatorErr error
		id, locatorErr = bodyEntityID(r, ref.BodyIDField)
		if locatorErr != nil {
			return res, "", false, nil, ref.DeniedReadPermission, locatorErr, nil
		}
		bodyFields[ref.BodyIDField] = id
	}
	if id == "" {
		return res, "", false, nil, ref.DeniedReadPermission, nil, nil
	}
	res.ID = id
	if ref.CoreKind != CoreKindNone {
		res, tenant, found, deniedRead, locatorErr, err := cr.coreEntityResource(r, res, ref, model.ID(id))
		return res, tenant, found, nil, deniedRead, locatorErr, err
	}
	if ref.Kind == "" || (ref.WorkspaceColumn == "" && ref.LookupColumn == "" && !ref.ConcealDeniedAsNotFound) {
		return res, "", true, nil, ref.DeniedReadPermission, nil, nil
	}
	p, ok := principalFrom(r.Context())
	if !ok {
		return res, "", false, nil, ref.DeniedReadPermission, nil, nil // the shared authz path writes the 401
	}
	tenant, err := cr.s.resolveTenant(r, p)
	if err != nil {
		return res, "", false, nil, ref.DeniedReadPermission, nil, nil // likewise: let the shared path map the error
	}
	res, row, verr := cr.s.storedEntityLineage(r.Context(), tenant, res, ref, id)
	if verr != nil {
		return res, tenant, false, nil, ref.DeniedReadPermission, nil, verr
	}
	return res, tenant, row != nil, row, ref.DeniedReadPermission, nil, nil
}

// storedEntityLineage reads the declared row and stamps its STORED workspace onto res.
//
// ⛔ IT IS A METHOD ON THE SERVER, NOT INLINE, BECAUSE IT HAS A SECOND CONSUMER. The
// self capability projection must decide an entity operation against the SAME lineage
// the route would use, and a projection that resolved the row its own way would be
// answering a different question from the one the handler will be authorized for. Two
// copies of a lineage rule derive, and the one that derives is the one fewer people read.
//
// It fails CLOSED on a store error and reports absence separately: a missing row leaves
// the resource at collection level — id set, no workspace — exactly as before, and a nil
// row. A found row is returned as read, for a module read rule (EntityRef.DeniedReadReaches)
// that must not read it a second time.
func (s *Server) storedEntityLineage(
	ctx context.Context,
	tenant model.TenantID,
	res auth.ResourceAttrs,
	ref EntityRef,
	id string,
) (auth.ResourceAttrs, model.Record, error) {
	var row model.Record
	verr := s.st.View(ctx, tenant, func(sc store.Scope) error {
		repo, e := sc.Ext(ref.Kind)
		if e != nil {
			return e
		}
		var rec model.Record
		if ref.LookupColumn == "" {
			rec, e = repo.Get(ctx, model.ID(id))
		} else {
			var rows []model.Record
			rows, _, e = repo.List(ctx, model.Query{
				Filters: []model.Filter{{Column: ref.LookupColumn, Op: model.OpEq, Value: id}},
				Limit:   2,
			})
			if e == nil {
				switch len(rows) {
				case 0:
					return nil
				case 1:
					rec = rows[0]
					res.ID = rec.String(model.ColID)
				default:
					return errors.New("api: stored entity reference is not unique")
				}
			}
		}
		if errors.Is(e, store.ErrNotFound) {
			return nil // no row: stay at collection level, the handler answers 404
		}
		if e != nil {
			return e
		}
		row = rec
		if ref.WorkspaceColumn != "" {
			if ws := rec.String(ref.WorkspaceColumn); ws != "" {
				res.WorkspaceID = model.ID(ws)
			}
		}
		return nil
	})
	if verr != nil {
		return res, nil, verr
	}
	return res, row, nil
}

// hideEntityRow asks the route's EntityRef.HiddenFrom about the row the door read (nil when
// absent). A hidden row comes back as an absent one: no row, and the collection-level
// resource an unknown reference id is authorized against, so nothing after this point can
// tell the two apart. The rule is asked of absent rows too, so it costs the same either way.
func hideEntityRow(
	ctx context.Context,
	caller auth.Principal,
	tenant model.TenantID,
	perm auth.Permission,
	ref EntityRef,
	id string,
	res auth.ResourceAttrs,
	row model.Record,
) (auth.ResourceAttrs, model.Record, error) {
	hidden, err := ref.HiddenFrom(ctx, caller, tenant, res, row)
	if err != nil {
		return res, nil, err
	}
	if !hidden || row == nil {
		return res, row, nil
	}
	absent := entityBaseResource(perm, ref)
	absent.ID = id
	return absent, nil, nil
}

// admittingQuestion is the question an entity route decides a request on: its own permission
// on the row, or the module's other one (EntityRef.AlsoAdmits) when only that one is allowed
// and the row is there. Neither is recorded here: the decision that follows is.
func (cr chiRegistrar) admittingQuestion(
	ctx context.Context,
	tenant model.TenantID,
	perm auth.Permission,
	res auth.ResourceAttrs,
	ref EntityRef,
	row model.Record,
) (auth.Permission, auth.ResourceAttrs) {
	caller, authenticated := principalFrom(ctx)
	if !authenticated {
		return perm, res
	}
	other, on, offered := ref.AlsoAdmits(ctx, caller, tenant, row)
	if !offered || row == nil {
		return perm, res
	}
	probe := auth.WithAuthorizationRecording(ctx, nil)
	allows := func(perm auth.Permission, res auth.ResourceAttrs) bool {
		return cr.s.authz.Authorize(probe, auth.Request{Principal: caller, Permission: perm, Tenant: tenant, Resource: res}).Allow
	}
	if allows(perm, res) || !allows(other, on) {
		return perm, res
	}
	return other, on
}

// authzEntityResource is the ordinary authorize-then-handle gate with one narrow
// wire choice: an authenticated denial on an existence-concealing point route is
// written as 404. Authentication and tenant resolution retain their shared
// responses, notably 401; only the final authorization denial is conceal-able.
// authzEntityResourcePolicy is authzEntityResource with the route's metadata carried in.
// The old signature stays and delegates with a zero, so every existing route decides
// bit-for-bit as before.
func (cr chiRegistrar) authzEntityResourcePolicy(
	w http.ResponseWriter,
	r *http.Request,
	perm auth.Permission,
	res auth.ResourceAttrs,
	meta auth.RouteMetadata,
	concealDenied bool,
	governed routeGovernance,
) (auth.Principal, model.TenantID, auth.RouteAuthorizationWitness, bool) {
	// ⛔ CONCEALMENT LIVES HERE, WHICH IS WHY THE ERROR RULE DOES NOT CHANGE. The route picks its
	// denial: with conceal, `store.ErrNotFound` -> 404. If the middleware wrote the authorization's
	// typed error instead, that 404 would become a 403 and CONFIRM THAT THE ROW EXISTS, the one
	// thing concealment exists to prevent.
	denial := errForbidden
	if concealDenied {
		denial = store.ErrNotFound
	}
	return cr.s.authzTenantResourcePolicy(w, r, perm, res, meta, denial, governed)
}

// handle serves every way to register a route, so the caller says whether the route is
// governed: read from the metadata, a governed route with empty metadata would lose its
// governance. Handle and HandleEntity pass ungovernedRoute; HandlePolicy, and so
// HandleSealed, and HandleSealedEntity pass governedRoute.
func (cr chiRegistrar) handle(method, pattern string, perm auth.Permission, ref *EntityRef, meta auth.RouteMetadata, governed routeGovernance, h ModuleHandler) {
	if ref != nil && ref.HiddenFrom != nil && !strings.Contains(pattern, "{"+ref.IDParam+"}") {
		// At mount, as validateCoreEntityRef: a hiding rule on a route whose pattern does not
		// carry its locator would never be asked.
		panic(fmt.Sprintf("api: a module rule hiding a row needs {%s} in its pattern (namespace %q, %s %s)", ref.IDParam, cr.ns, method, pattern))
	}
	if ref != nil && len(ref.BodyKinds) != 0 {
		copied := *ref
		copied.BodyKinds = make(map[string]EntityRef, len(ref.BodyKinds))
		for kind, selected := range ref.BodyKinds {
			copied.BodyKinds[kind] = selected
		}
		ref = &copied
	}
	// File the declaration where a PRE-ROUTING writer can find it. Registration
	// time is the only moment that knows both the namespace and the pattern.
	cr.declareRouteResponseHeaders(method, pattern)
	// And file the route's OWN description — door, metadata, locator, concealment,
	// declared collection scope — for the self capability projection. Registration is
	// likewise the only moment that knows all of them together.
	cr.declareRouteDescriptor(method, pattern, perm, ref, meta, governed)
	registerAdmittedRoute(cr.r, method, pattern, string(perm), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// FIRST, before any branch can write: a route that declared response
		// headers gets them on every answer it produces, including the refusals
		// below that return before the module handler is ever called. Nil for
		// every route that did not declare any, so this is inert by default.
		for name, value := range cr.responseHeaders {
			w.Header().Set(name, value)
		}
		var (
			p      auth.Principal
			tenant model.TenantID
			ok     bool
			// witness is the record of the decision that let this request through. For an
			// ungoverned door it stays the zero value, which authorizes nothing by construction.
			witness    auth.RouteAuthorizationWitness
			resource   = auth.ResourceFor(perm)
			bodyFields map[string]string
		)
		// ⛔ THE EVIDENCE IS INSTALLED HERE, BEFORE THE COLLECTION AND ENTITY BRANCHES SPLIT, AND
		// ONLY ON A GOVERNED ROUTE. This question used to live in the entity branch, with two
		// defects: the collection never asked it, and the entity branch checked the RAW principal,
		// which has no evidence yet, so its answer was 503 whatever happened. Here it covers both
		// branches and checks the principal already reconstructed.
		//
		// Why it comes BEFORE the entity loader still holds: a request that cannot be decided would
		// still cause an unauthorized read (cost, latency, locks and resolver traces), which is an
		// oracle by another path even when the body comes out identical.
		//
		// A route that is NOT governed does not pass here: its boolean path asks for no evidence,
		// and asking this question would impose a requirement it never declared.
		if governed {
			var cont bool
			if r, cont = cr.s.prepareGovernedPrincipal(w, r); !cont {
				return
			}
		}
		if cr.memberDoor {
			p, tenant, ok = cr.s.authzTenantMember(w, r, perm, cr.memberClosedBy)
		} else if ref == nil && cr.collectionScope != nil {
			// A DECLARED collection scope is corroborated BEFORE the decision, and the
			// corroborated workspace becomes the authorization resource. Everything
			// else about this route — its door, its denial, its handler — is unchanged.
			p, tenant, resource, witness, ok = cr.s.authzScopedCollectionPolicy(
				w, r, perm, meta, *cr.collectionScope, governed,
			)
		} else if ref == nil {
			p, tenant, witness, ok = cr.s.authzTenantResourcePolicy(
				w, r, perm, resource, meta, errForbidden, governed,
			)
		} else {
			if ref.BodyKindField != "" || ref.BodyIDField != "" {
				bodyFields = make(map[string]string)
			}
			res, lineageTenant, found, row, deniedRead, locatorErr, err := cr.entityResource(r, perm, *ref, bodyFields)
			if err == nil && locatorErr == nil && ref.HiddenFrom != nil && lineageTenant != "" {
				// A row the module hides from this caller takes the absent row's path from
				// here on: same resource, same decision, same record, same 404.
				caller, _ := principalFrom(r.Context())
				res, row, err = hideEntityRow(r.Context(), caller, lineageTenant, perm, *ref, chi.URLParam(r, ref.IDParam), res, row)
				found = row != nil
			}
			if err != nil {
				// Deny-closed: a lineage we could not read is not a lineage we may
				// ignore — authorizing at collection level here would silently widen
				// the route back to what it was before it opted in. It is closed too
				// when the caller went away during the read; that is no fault to log.
				auth.DecisionNotMade(r.Context())
				if !auth.CallerLeft(r.Context()) {
					cr.s.log.Error("api: could not resolve the entity lineage for an authorization decision (deny-closed)",
						"err", err, "namespace", cr.ns, "pattern", pattern, "request_id", requestID(r.Context()))
				}
				if ref.ConcealDeniedAsNotFound {
					cr.s.writeError(w, r, errEntityAuthorizationUnavailable)
				} else {
					// Deny-closed answers exactly as a denial of perm does.
					cr.s.writeError(w, r, forbiddenFor(perm, false))
				}
				return
			}
			if locatorErr != nil {
				// Do not turn JSON validity, the locator spelling or the body limit into
				// an oracle. First ask the exact collection-level authorization question;
				// only an admitted caller receives the deferred client error.
				_, _, _, ok = cr.authzEntityResourcePolicy(
					w, r, perm, res, meta, ref.ConcealDeniedAsNotFound, governed,
				)
				if !ok {
					return
				}
				cr.s.writeError(w, r, locatorErr)
				return
			}
			concealDenied := ref.ConcealDeniedAsNotFound
			if concealDenied && deniedRead != "" {
				// Readability selects denial presentation, never action authority.
				// Evaluate absent and scoped-forbidden resources too, so remote read
				// work cannot reveal whether a concealed row exists. Body-kind reads
				// come from the selected reference's native permission.
				reader, authenticated := principalFrom(r.Context())
				if authenticated && lineageTenant != "" {
					read := cr.s.authz.AuthorizeDisclosure(r.Context(), auth.Request{
						Principal: reader, Permission: deniedRead,
						Tenant: lineageTenant, Resource: res,
					})
					concealDenied = !found || !read.Allow
					if ref.DeniedReadReaches != nil && !ref.DeniedReadReaches(r.Context(), reader, lineageTenant, res, row) {
						concealDenied = true
					}
					if ref.DeniedReadRoleOnly {
						role, held := reader.RoleIn(lineageTenant)
						concealDenied = concealDenied || reader.Superadmin || (held && auth.RoleGrants(role, perm))
					}
				}
			}
			if concealDenied && ref.DeniedRoleDisclosed && lineageTenant != "" {
				// A role that grants the permission nowhere is refused alike for every
				// reference, so telling it says nothing about this one.
				if reader, authenticated := principalFrom(r.Context()); authenticated && !reader.Superadmin {
					role, held := reader.RoleIn(lineageTenant)
					concealDenied = held && auth.RoleGrants(role, perm)
				}
			}
			disclosed := false
			if ref.RefusalDisclosedTo != nil && lineageTenant != "" {
				reader, authenticated := principalFrom(r.Context())
				disclosed = authenticated && ref.RefusalDisclosedTo(reader, lineageTenant)
				concealDenied = concealDenied && !disclosed
			}
			asked, on := perm, res
			if ref.AlsoAdmits != nil && lineageTenant != "" {
				asked, on = cr.admittingQuestion(r.Context(), lineageTenant, perm, res, *ref, row)
			}
			p, tenant, witness, ok = cr.authzEntityResourcePolicy(
				w, r, asked, on, meta, concealDenied, governed,
			)
			if ok && ref.ConcealDeniedAsNotFound && !found {
				if disclosed {
					cr.s.writeError(w, r, forbiddenFor(perm, false))
					return
				}
				cr.s.writeError(w, r, store.ErrNotFound)
				return
			}
			resource = res
		}
		if !ok || refusedAtAdmission(w, r) {
			return
		}
		// The recorder is an engine wrapper around the module route, not part of
		// the module handler. Keep the already-authenticated, pre-confinement
		// context for its tenant-global policy/session ledger. A recovered
		// workspace-scoped token otherwise makes recording.config unreadable and
		// turns every recorded module route into a false 503 after restart.
		recorderCtx := r.Context()
		// B-03: mark the request with the caller's workspace confinement,
		// AFTER authorization (so the PDP's own reads keep engine authority) and
		// BEFORE the handler. Every store handle the handler can reach — mc.Data
		// and the module's boot-time ModuleData alike — reads the mark from this
		// context, so a module route is row-confined without the handler filtering.
		r = r.WithContext(withModuleRequestBoundary(r.Context(), tenant, p))
		// RequestPrincipal exposes the request's AMR slice to the handler. Retain
		// a snapshot for operation authority and recording before either escapes.
		p = copyOperationPrincipal(p)
		call := recordedCall(r, cr.ns, method, pattern, perm, p, tenant)
		mc := ModuleContext{
			operation: &moduleOperationScope{server: cr.s, principal: p, tenant: tenant,
				call: &call},
			Principal:        copyOperationPrincipal(p),
			Tenant:           tenant,
			Resource:         resource,
			BodyEntityFields: bodyFields,
			// ⛔ THE WITNESS REACHES THE HANDLER. Without it the decision stayed a boolean and none
			// of its invariants reached the bytes on the wire (invariant V). For routes that are not
			// governed it is the zero value, which authorizes nothing by construction.
			Authorization: witness,
			Data:          NewScopedData(cr.s.st, tenant),
			Standing:      cr.s.standing,
			Admission:     cr.s.Admits,
		}
		mc.operation.httpActive.Store(true)
		defer mc.operation.httpActive.Store(false)
		rec := cr.s.recorder
		if rec == nil {
			h(w, r, mc)
			return
		}
		// Privileged-session recording. Gate runs BEFORE the handler and is
		// deny-closed: on a recorded surface, no appendable evidence trail means no
		// privileged action (recording.go).
		dec, err := rec.Gate(recorderCtx, call)
		if err != nil {
			// A stored required recording this build cannot honor answers its own refusal
			// (403 stored_restriction): what is stored and the two ways out.
			if errors.Is(err, ErrRecordingConsentRequired) || errors.Is(err, auth.ErrStoredRestriction) {
				cr.s.writeError(w, r, err)
				return
			}
			auth.DecisionNotMade(recorderCtx)
			if !auth.CallerLeft(recorderCtx) {
				cr.s.log.Error("api: session-recording gate denied a privileged request (deny-closed)",
					"namespace", cr.ns, "pattern", pattern, "request_id", requestID(r.Context()))
			}
			cr.s.writeError(w, r, errRecordingUnavailable)
			return
		}
		if !dec.Record {
			h(w, r, mc)
			return
		}
		if dec.Session.IsZero() {
			cr.s.log.Error("api: session-recording gate returned a recorded decision without a session (deny-closed)",
				"namespace", cr.ns, "pattern", pattern, "request_id", requestID(r.Context()))
			cr.s.writeError(w, r, errRecordingUnavailable)
			return
		}
		// Carry the exact witness returned by Gate into the module handler. A
		// governed handler must never re-resolve an arbitrary active session by
		// credential after this point: another request may seal it and open a new
		// one before the governed transaction starts.
		mc.RecordingSession = dec.Session
		// Capture the outcome: response status via the same Unwrap-able recorder the
		// access log uses (streaming stays intact), request-body bytes through a
		// SHA-256 tee (a digest binds the exact bytes; content is never buffered).
		sw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		bh := newBodyHasher(r.Body)
		r.Body = bh
		start := cr.s.clock.Now().Time()
		// The frame append runs DEFERRED so a panicking handler still leaves its
		// frame (the recoverer above writes the 500; the panic is the action most
		// worth recording). It must also survive a client disconnect: the action
		// already ran, so its evidence cannot ride a context the peer can cancel.
		panicked := true
		defer func() {
			status := sw.status
			if panicked {
				status = http.StatusInternalServerError
			}
			res := RecordedResult{
				Status:     status,
				BodySHA256: bh.sum(),
				BodyBytes:  bh.n,
				DurationMS: cr.s.clock.Now().Time().Sub(start).Milliseconds(),
			}
			if rerr := rec.Record(context.WithoutCancel(recorderCtx), call, dec, res); rerr != nil {
				// The action already ran; a failed frame append cannot retro-deny it. The
				// recorder keeps the gap permanently evident (reserved > written); this log
				// line is the immediate operational signal.
				cr.s.log.Error("api: session-recording frame append failed — recording gap",
					"namespace", cr.ns, "pattern", pattern,
					"session", string(dec.Session), "request_id", requestID(r.Context()))
			}
		}()
		h(sw, r, mc)
		panicked = false
	}))
}

// NewHTTPServer returns a hardened *http.Server bound to addr serving this API.
// The caller attaches TLS and runs ListenAndServeTLS / Shutdown.
//
// ReadTimeout and WriteTimeout bound what does not go through the API router:
// the console's static files serve wraps outside it and the side sockets that
// reuse this server with their own handler. Every API route replaces them with
// stall deadlines (stallDeadlines), so an upload or a reply is never cut while
// the client keeps up.
//
// Every request context derives from one base context that ends when Shutdown
// starts. An event stream (a console tab's live view) ends only with its request
// context, so without this Shutdown waits out its whole budget for each open tab
// and a container runtime kills the engine before it closes its sessions and store.
// A request still in flight sees the same cancellation a client disconnect gives it.
func (s *Server) NewHTTPServer(addr string) *http.Server {
	base, stop := context.WithCancelCause(context.Background())
	srv := &http.Server{
		Addr:              addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          log.New(httpErrorLog{s.log}, "", 0),
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	// The cause tells this end from a caller's: a request Shutdown ended was not
	// abandoned by its caller, and its decisions keep their closed answers (auth.CallerLeft).
	srv.RegisterOnShutdown(func() { stop(errServerShutdown) })
	return srv
}

// httpErrorLog writes what net/http reports of its connections. A TLS handshake that did not
// finish is the client's doing (a browser that does not trust this server's certificate yet, a
// port scan, a closed connection) and no request failed, so it is INFO; anything else is ERROR.
type httpErrorLog struct{ log *slog.Logger }

func (l httpErrorLog) Write(line []byte) (int, error) {
	level := slog.LevelError
	if bytes.HasPrefix(line, []byte("http: TLS handshake error from ")) {
		level = slog.LevelInfo
	}
	l.log.Log(context.Background(), level, strings.TrimSuffix(string(line), "\n"))
	return len(line), nil
}

// licenseStatus returns the informational license status, licensee and the attested
// display-only labels (plan, support tier). It NEVER affects behavior (LICENSING.md): a
// missing/invalid/expired license is reported, never enforced; the labels are surfaced
// only for the deployment's own display and are never an entitlement input (LICENSING.md
// key custody). When the live edition service is wired it reads the LIVE status
// so a hot-applied install/renewal/expiry is reflected without a restart; otherwise it
// falls back to the static boot blob (an embedder/test that did not opt into the
// service). The live read is the cheap, no-DB LicenseDisplay (this is the
// unauthenticated server-info path — it must not count user accounts).
func (s *Server) licenseStatus() LicenseDisplayInfo {
	if s.license != nil {
		return s.license.LicenseDisplay()
	}
	if s.licenseBlob == "" || len(s.licensePub) != ed25519.PublicKeySize {
		return LicenseDisplayInfo{Status: "none", LicensedEdition: license.EditionCommunity}
	}
	// VerifyEnvelope, not Verify: the engine must read BOTH signed containers. Until 2026-08-11
	// this line called Verify, which returns the flat claim set only, so an aggregate v3
	// credential — the one the license Worker issues for a Dodo purchase — came back
	// ErrMalformed and this deployment reported "invalid" for a license it had just been sold.
	v, err := license.VerifyEnvelope(s.licenseBlob, s.licensePub)
	if err != nil {
		return LicenseDisplayInfo{Status: "invalid", LicensedEdition: license.EditionCommunity}
	}
	return VerifiedLicenseDisplay(v, string(v.Status(s.clock.Now().Time())))
}

// moduleNotEnabledBody is the error body of a route whose module this node does
// not run: errorBody plus the module's namespace, so the console offers the action
// that enables that module.
type moduleNotEnabledBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Module  string `json:"module"`
	} `json:"error"`
}

// moduleAnswer is the one question the server asks about a module: Options.ModuleEnabled,
// or the fixed list Options.NotEnabledModules expressed as the same question.
func moduleAnswer(opts Options) func(string) bool {
	if opts.ModuleEnabled != nil {
		return opts.ModuleEnabled
	}
	if len(opts.NotEnabledModules) == 0 {
		return nil
	}
	off := sortedCopy(opts.NotEnabledModules)
	return func(ns string) bool { return !slices.Contains(off, ns) }
}

// moduleEnabled reports whether the module with this namespace runs on this node now.
func (s *Server) moduleEnabled(ns string) bool {
	return s.liveModule == nil || s.liveModule(ns)
}

// modulesNotEnabled are the namespaces of the mounted modules this node does not run
// now, sorted.
func (s *Server) modulesNotEnabled() []string {
	if s.liveModule == nil {
		return nil
	}
	var out []string
	for _, m := range s.modules {
		if ns := m.APINamespace(); !s.liveModule(ns) {
			out = append(out, ns)
		}
	}
	slices.Sort(out)
	return out
}

// moduleGate answers module_not_enabled for a module that does not run now, before
// any of the module's routes (and so before authentication) is reached. When the caller is
// authenticated and an edition gate is configured, a module placed above the running
// edition answers 403 edition_required naming that edition first, except on openRoutes.
func (s *Server) moduleGate(ns string) func(http.Handler) http.Handler {
	off := moduleNotEnabledHandler(ns)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !s.liveModule(ns) {
				if s.refuseDisabledPlacedModule(ns, w, r) {
					return
				}
				off.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// gatedSearch makes a module that does not run now contribute no search result.
func (s *Server) gatedSearch(ns string, search func(context.Context, ModuleContext, string, int) ([]SearchResult, error)) func(context.Context, ModuleContext, string, int) ([]SearchResult, error) {
	return func(ctx context.Context, mc ModuleContext, q string, limit int) ([]SearchResult, error) {
		if !s.liveModule(ns) {
			return nil, nil
		}
		return search(ctx, mc, q, limit)
	}
}

// routeMethodNotAllowed answers a path that exists for other HTTP methods.
func routeMethodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	var body errorBody
	body.Error.Code = "method_not_allowed"
	body.Error.Message = "That method is not allowed on this path. Check the OpenAPI document for the methods this route registers."
	writeJSON(w, http.StatusMethodNotAllowed, body)
}

// routeNotFound answers a path no route is registered at.
func routeNotFound(w http.ResponseWriter, _ *http.Request) {
	var body errorBody
	body.Error.Code = "not_found"
	body.Error.Message = "No route is registered at that path."
	writeJSON(w, http.StatusNotFound, body)
}

// moduleNotEnabledHandler answers every route of a module this node does not run.
func moduleNotEnabledHandler(ns string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var body moduleNotEnabledBody
		body.Error.Code = "module_not_enabled"
		body.Error.Message = "The " + ns + " module is not enabled on this node. An administrator can enable it in the module settings."
		body.Error.Module = ns
		writeJSON(w, http.StatusNotFound, body)
	})
}

func sortedCopy(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

// agentGroupingRefusal refuses a change of the groups an agent is in to a caller who may edit
// the agent but not place it. Status and code are 403 forbidden.
type agentGroupingRefusal struct{}

func (agentGroupingRefusal) Error() string {
	return `An administrator decides which groups an agent is in: adding an agent to a group, taking one out, changing or deleting a group, or deleting an agent that is in one or changing its external ID needs the "membership:write" permission in this organization (built-in roles: admin and above). You can still edit the rest of the agent, and delete one that is in no group.`
}

func (e agentGroupingRefusal) ClientMessage() string { return e.Error() }

func (agentGroupingRefusal) Unwrap() error { return errForbidden }

// mayGroupAgents reports whether the caller of mc decides which groups an agent is in. What is
// denied to a group, and its budget, hold for the agents in it, so that is administered as an
// agent's department is (agentPlacementPermission). They are found by their external id, so who
// may not do it neither changes the external id of an agent in a group nor deletes that agent
// (handleUpdateAgent, handleDeleteAgent): it could be created again outside the group.
func (s *Server) mayGroupAgents(ctx context.Context, mc ModuleContext) bool {
	return s.Admits(ctx, auth.Request{Principal: mc.Principal, Tenant: mc.Tenant,
		Permission: agentPlacementPermission, Resource: auth.ResourceFor(agentPlacementPermission)})
}

// groupsAgents serves h, which changes a group or the agents in it, to who may do that.
func (s *Server) groupsAgents(h ModuleHandler) ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
		if !s.mayGroupAgents(r.Context(), mc) {
			s.writeError(w, r, agentGroupingRefusal{})
			return
		}
		h(w, r, mc)
	}
}
