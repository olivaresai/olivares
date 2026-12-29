// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/internal/pepkit"
	"github.com/olivaresai/olivares/cmd/olivares/internal/tui"
	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/identitysource"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/eventbus/natsbus"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/attestation"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// The gate seams below are what the inference, hook and session PEPs read through the edition
// ports; internal/pepkit declares them for every build, and the enterprise overlay and the open
// wire files name them with these identifiers.
type (
	serverToolEgressGate = pepkit.ServerToolEgressGate //nolint:unused // used by cmd/olivares/inferenceproxyserver.go (//go:build enterprise)
	contentInspector     = pepkit.ContentInspector
	computerUseGate      = pepkit.ComputerUseGate //nolint:unused // used by cmd/olivares/inferenceproxyserver.go (//go:build enterprise)
)

// thisEdition is what this binary's edition adds. One build-tagged function fills it:
// editionPortsForBuild in wire_noenterprise.go for Community, and the Business overlay's
// twin for the commercial builds. Everything else reads these fields.
//
// It is assigned in init rather than in its declaration because the overlay's
// constructors reach code that reads thisEdition, which a package-level initializer may
// not do. No package-level initializer and no other init function reads it.
var thisEdition editionPorts

func init() { thisEdition = editionPortsForBuild() }

// editionPorts is every capability the Business overlay adds to the shared composition.
//
// Community is the zero value plus the behaviors it really has: its name, the unlimited
// seat policy, the static upstream credential, the refusal of a configured durable bus,
// the cockpit placeholder module and the circuit-breaker column declarations. A nil
// port means the capability is not in this edition; every caller keeps the answer it
// gave before (501 *_unavailable, 403, CLI exit code 9, an inert gate).
type editionPorts struct {
	// nil preserves the shared admission chain. A decorator must retain its inner gate.
	sessionLaunchGate func([]api.Module, sessions.LaunchGate) sessions.LaunchGate
	// nil refuses a new erasure case and the authoring of a retention schedule, naming Business.
	// Stored cases, schedules and holds keep their meaning: they complete, run and veto as before.
	recordsBusiness func() bool //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)

	// Reported by license status and the activation service.
	name string
	// The binary links commercial add-ons; Community help hides the add-on-only commands.
	addOnsLinked bool
	// false opens sign-in only to administrators on a deployment whose store records the login-enforcement component and carries a configured global/default demand.
	loginEnforcementLinked bool

	// nil adds no route: next is served unchanged.
	httpRoutes func(next http.Handler, eng *engine, log *slog.Logger) http.Handler
	// nil asks nothing. Otherwise the engine router asks it about every route an
	// authenticated caller reaches, the listener and the engine's own in-process callers
	// alike (api.Options.EditionRouteGate); its error answers in place of the route. The
	// Business build's license gate for its write routes sits here.
	routeGate func(method, pattern string) error
	// nil asks nothing and leaves routeGate in charge of the request chain. Otherwise
	// the engine router asks it about every matched route, read or write, before
	// dispatch (api.Options.RegisteredRouteGate); the build that sets it places each
	// route in its own table and refuses an unlisted one.
	registeredRouteGate func(method, pattern string) error
	// nil serves the AGPL console bundle; the public dist keeps its path.
	consoleFS func(base fs.FS) fs.FS

	// Identity.
	// nil: no managed-SCIM client pushes provisioning to an IdP; the inbound SCIM server is open-core. Boot constructs its module and binds the live identity owners.
	managedSCIM editionPort[any]
	// Every edition fills it; Community's policy reports UNLIMITED active accounts.
	// This is the license port: boot calls it once per engine with the engine's live holder
	// and CRL view, the ones the engine's scope holds (editionScope), unless the build fills
	// scopedSeatPolicy; the overlay binds claims, grants and coherent observations from this
	// same live holder. A policy that is an io.Closer is closed with the engine, before its
	// scope ends. Community consults neither it nor the CRL;
	// it does not gate reads, export, or deny-closed evaluation.
	seatPolicy func(*licenseHolder, crlViewFunc) auth.SeatPolicy
	// nil: boot binds the license through seatPolicy. Otherwise boot calls it instead, once
	// per engine, with the engine's own scope already holding the live holder and CRL view,
	// so a build binds per engine from that scope alone, and records the policy it returns in
	// the same scope (editionScope.seatPolicy), where what the build keeps for the engine is
	// reached. Community leaves it nil.
	scopedSeatPolicy func(*editionScope) auth.SeatPolicy
	// nil: every license opens its edition on any server. Otherwise it reports whether the valid
	// license lic opens its edition only on a server it is activated on and the data directory
	// dataDir holds no activation for it (the license card and `license status` say so).
	licenseNotActivated func(lic license.Verified, dataDir string) bool
	// nil: no license has a lease to renew. Otherwise it reports the renewal state of the instance
	// lease of the valid or grace license lic activated on the server whose data directory is
	// dataDir: license.RenewalFailing, license.RenewalRefused (the license service answered and
	// refused) or license.RenewalNotRenewed, when the lease ends (zero when none runs) and, for a
	// refusal, the license service's refusal code; or "" for no state. It is the three-value form of
	// licenseLeaseRenewal, which wins when a build fills both: it stays only while a commercial
	// overlay still fills this form, so the two repositories can land the fourth value in turn.
	licenseRenewal func(lic license.Verified, dataDir string) (state string, leaseUntil time.Time, reason string)
	// nil: the lease is reported through licenseRenewal, or not at all. Otherwise it reports what
	// licenseRenewal reports and, fourth, when a refusal ended coverage (when the refusal ended the
	// lease or a 409 lease ran out; zero otherwise).
	licenseLeaseRenewal func(lic license.Verified, dataDir string) (state string, leaseUntil time.Time, reason string, endedAt time.Time)
	// nil: no lease to end. Otherwise it ends the instance lease saved in the connect store cs after
	// the license service definitively refused (403, code refusal) a renewal `license connect refresh`
	// asked for at at, as the engine does when its own lease renewal is refused; the running engine
	// ends its lease when it next reads the record. It reports whether a lease was saved.
	endInstanceLease func(cs *connectStore, refusal string, at time.Time) (bool, error)
	// nil: no lease holder, so the license card never says a license is active here. Otherwise it
	// reports whether an instance lease of the valid license lic runs on the server whose data
	// directory is dataDir (the license card then says «Active on this server»). It counts nothing:
	// a license is active on one server at a time and nothing counts servers.
	licenseActiveHere func(lic license.Verified, dataDir string) bool
	// nil is what makes auth.FederationService enforce the single-IdP cap.
	federationMultiIDP editionPort[auth.MultiIDP]
	// nil makes CompleteSSO skip group reconciliation; the console reports groups_mapped_by=unavailable.
	groupMapper editionPort[auth.GroupMapper]
	// nil never enforces: a stored require_sso / CIDR posture is inert dead data.
	loginPolicy func(getenv func(string) string, fed *auth.FederationService, log *slog.Logger) auth.LoginPolicy
	// nil pushes no CAEP event; the receiver is separately wired by the Identity & Scale edition seam.
	caepTransmitter func(getenv func(string) string, log *slog.Logger) (caepTransmitter, error) //nolint:unused // used by cmd/olivares/caeptransmitgate.go (//go:build enterprise)
	// nil refuses a configured "conjur" source kind at startup, naming Business, like the Business
	// observation kinds (claude-compliance, kmip, oracle-audit, servicenow-cmdb): sources_business.go.
	inProcSource func(kind string) (sdk.SourceConnector, bool)
	// nil: a configured Business document kind (sharepoint, sap_odata, salesforce) refuses startup, naming Business.
	contentSource func(kind string) (contentsource.Source, bool)
	// nil makes "conjur" an unknown identity connector kind.
	rosterProvider func(kind string) (identitysource.GraphProvider, sdk.SourceConnector, bool) //nolint:unused // used by enterprise overlay cmd-overlay/olivares/consent_retirement_roster_test.go
	// nil ignores a Conjur credential in OLIVARES_NHI_ACTUATORS_CONFIG; rotation degrades to manual.
	nhiActuator func(nhiActuatorTenant, string, *slog.Logger) (governance.LifecycleActuatorBinding, bool) //nolint:unused // used by enterprise overlay cmd-overlay/olivares/edition_ports_enterprise.go
	// nil makes local groups (POST /v1/groups, DELETE /v1/groups/{id} and its
	// members), placing a department and filing a group in a workspace answer 501
	// departments_unavailable; the tree, groups and places already stored stay
	// readable. Nesting a group under another (PUT /v1/groups/{id}/parent) answers 501
	// the same way. A wired service serves local groups only if it implements
	// api.GroupAdministrator, gating each write on its own license.
	departmentService func(store.Store, *auth.Authenticator) api.DepartmentService
	// nil makes a group's and a department's reach answer 403 edition_required naming
	// Olivares AI Business, and leaves connections and shared vaults out of a person's
	// reach (GET /v1/console/reach, core/api reach.go); a person's reach is unchanged.
	reachBusiness func(store.Store, *auth.Authenticator, *auth.Authorizer) api.ReachBusiness
	// nil keeps the console's own look: the routes of its styling and of the organization's
	// branding (core/api console_appearance.go) answer 403 edition_required naming Olivares AI
	// Engineer and Olivares AI Business. Otherwise the edition keeps both in the deployment
	// settings.
	consoleAppearance func(settings EditionProductSettings, log *slog.Logger) api.ConsoleAppearance
	// nil adds no department verbs (`tree`, `set-parent`, `place`) to `olivares workspaces`.
	workspaceCommands func(bootstrapClient) []*cobra.Command
	// nil adds no `suspend` and `reactivate` verbs to `olivares members`.
	memberCommands func(bootstrapClient) []*cobra.Command

	// Inference, hooks and MCP gates.
	// nil leaves req.Tools not enforced, exactly as before the add-on (observe-only).
	serverToolEgressGate editionEnvPort[serverToolEgressGate] //nolint:unused // used by cmd/olivares/inferenceproxyserver.go (//go:build enterprise)
	// nil: the core's text DLP and the deny-closed unscanned posture still run, with no deep inspection.
	contentInspector editionEnvPort[contentInspector]
	// nil reduces tool_input to a sanitized resource ref for the decision, never inspected.
	hookContentInspector editionEnvPort[contentInspector]
	// nil lets computer-use tool declarations pass through ungoverned; the response-side audit still runs.
	// The commercial gate (enterprise/computeruse) is additive, so Community never references it.
	computerUseGate editionEnvPort[computerUseGate] //nolint:unused // used by cmd/olivares/inferenceproxyserver.go (//go:build enterprise)
	// nil makes the inference PEP's circuit-breaker gate a no-op; the kill-switch still works.
	circuitBreakerEngine func(getenv func(string) string, deps circuitBreakerDeps, log *slog.Logger) circuitBreakerEngine
	// Every edition fills it: the breaker rule table's column declarations.
	circuitBreakerDeclarations func() circuitBreakerRuleDecls
	// serverDataEntries are the names the edition keeps in the engine data directory beyond
	// Community's (filepath.Match patterns): a registered folder at or inside one holds the
	// server's data and is refused (sessions.WithServerDataEntries). The Business overlay
	// names every one it keeps; nil adds none.
	serverDataEntries []string
	// drEntryRules say how a backup treats each name of serverDataEntries: carried, with what it
	// holds, or left out, with why (drEntryRule). A store the census declares in one
	// (store.OutsidePresence.SQLiteEntry) is carried whatever the rule says; its rule says what
	// it holds. TestEveryNameOfTheDataDirectoryHasABackupRule fails on a name without one.
	drEntryRules map[string]drEntryRule
	// nil makes hooks attest and conform answer that the capability is not in this edition.
	hookHardening editionPort[hookHardeningEngine]
	// nil plants no decoy credentials and watches for none. An edition that has the add-on
	// returns a nil engine when the operator has not opted in: the same posture.
	sessionDecoys func(getenv func(string) string, deps sessionDecoyDeps, log *slog.Logger) sessionDecoyEngine
	// nil gives a session no managed credentials: a launch that names one answers 501
	// business_required (modules/sessions session_credentials.go).
	sessionCredentialBroker func(deps sessionCredentialDeps, log *slog.Logger) sessions.SessionCredentialBroker
	// nil: a session's publish proposal runs as its launcher through any target of its
	// workspace. Otherwise it names the forge identity one session run publishes as and the
	// lines its pull requests end with (an agent role's), or refuses with a *publicationRefusal.
	publicationIdentity func(ctx context.Context, eng *engine, tenant model.TenantID, run string) (publicationIdentity, error)
	// Business choices inside routes and commands Community also serves. Each gate is asked
	// at the moment of the call and answers whether the live license covers it; its error is
	// the add-on refusal (403 addon_requires_license, or the CLI's error). nil is Community,
	// which keeps its own answer: 501 business_required, or exit code 9 for ddil.
	// steerOthers: steering a session another person started (modules/sessions edition_steering.go).
	steerOthers func() error
	// usageOfOthers: usage totals over other people's runs (modules/sessions runtime_usage_read.go).
	// Engineer and Business.
	usageOfOthers func() error
	// costOfOthers: the cost in those totals. Business.
	costOfOthers func() error
	// spendLimitsForOthers: a spend limit for another person, a group or the organization
	// (appsgateway.go handleSpendLimitUpsert).
	spendLimitsForOthers func() error
	// siemSink: creating or changing a SIEM sink on an event subscription.
	siemSink func() error
	// businessApprovals: an approval policy beyond the Community line (modules/governance policy.go).
	businessApprovals func() error
	// grantEdition: the running edition POST /rbac/grants and an approval's chosen grant
	// window are authored at (modules/governance scopedgrant_create.go, approvals.go), and the
	// one a token exchange is placed at (core/api handlers_tokenexchange.go). nil is
	// Community, which authors neither and exchanges only a person's own token for this server.
	grantEdition func() string
	// nil preserves tenant-wide approval and DLP policies in Community. A resolver that is also
	// an api.Module is registered with the edition's modules.
	policyResolver func(sourcescopeResolverPort) store.PolicyResolver //nolint:unused // used by cmd/olivares/wire_sourcescope_enterprise.go (//go:build enterprise)
	// vaultsCouldRead: the shared vaults a person can read now, each with the shares that reach
	// them and its item names, asked right before a removal ends their reach and kept on the
	// leaver entry (leavertoreplace.go), which names the items to replace and gives the Business
	// list of what a person could read once they are gone (enterprise).
	// nil is an edition with no shared vaults: the list is then empty.
	vaultsCouldRead func(ctx context.Context, gov *governance.Module, tenant model.TenantID, user model.ID) ([]auth.VaultCouldRead, error)
	// memberRole: giving a person the member role (memberships, invitations, tokens and
	// group role mappings). nil refuses it with 501 role_unavailable; a member role
	// already stored keeps applying.
	memberRole func() error
	// profileAssignment: assigning provider profiles, AI tools and department instructions and
	// templates (modules/sourcescope profile_assignment.go).
	profileAssignment func() error //nolint:unused // used by cmd/olivares/wire_sourcescope_enterprise.go (//go:build enterprise)
	// modelsBusiness: Business edition gate for P13 model governance records (owned-model
	// AI BOM sealing, GPAI posture attestation, and data governance; modules/models
	// business_edition.go). Agent-artifact BOM sealing (R10) is Engineer and not gated.
	// Wired by cmd-overlay/olivares/edition_ports_enterprise.go in licensed builds.
	modelsBusiness func() error //nolint:unused // used by cmd/olivares/wire_models_enterprise.go (//go:build enterprise)
	// supplyChainEnricher: optional Business-tier enricher for GET /v1/m/observability/supply-chain
	// (sealed AI BOMs, GPAI posture, and MCP tool-pin integrity). Nil omits ai_supply_chain cleanly.
	supplyChainEnricher func(context.Context, model.TenantID) (*attestation.AISupplyChainSummary, error) //nolint:unused // used by cmd/olivares/wire_withheld_enterprise.go (//go:build enterprise)
	// providersGranted: whether the organization's providers are granted or do not exist
	// (modules/sessions Dependencies.ProvidersGranted), asked at each
	// decision: true under a license that covers Business, and under a license that is no
	// longer live (a lapse keeps them closed); false under a live Engineer license, whose
	// shared providers are open to everyone on the server, and with no license. nil is
	// Community, whose rule does not change.
	providersGranted func() bool
	// ddilImport: applying a DDIL bundle; dataDir is the command's --data-dir.
	ddilImport func(dataDir string) error //nolint:unused // used by cmd/olivares/cmd_ddil_edition_test.go (//go:build enterprise)
	// nil subscribes no feed, and the CLI answers honestly that the add-on is not in this edition.
	threatIntelSource editionEnvPort[threatIntelSource]
	// Every edition fills it; Community sends the operator-configured upstream credential to every target.
	upstreamCredentialProvider func(staticAuth string) UpstreamCredentialProvider
	// nil means only the core injection markers run over retrieved chunks.
	retrievalDeepScanner editionPort[knowledgeRetrievalScannerPort] //nolint:unused // used by cmd/olivares/wire_knowledge_enterprise.go (//go:build enterprise)
	// nil makes the PEP skip pin verification: tools/call proceeds exactly as before.
	toolPinVerifier editionEnvPort[mcpc.ToolPinVerifier]
	// nil binds no pin audit: there is no verifier.
	bindToolPinAudit func(mcpc.ToolPinVerifier, store.Store, *slog.Logger)
	// nil persists no pins (there is no verifier); the schema still registers in both editions.
	bindToolPinPersistence func(context.Context, mcpc.ToolPinVerifier, store.Store, *slog.Logger)
	// nil skips MCP App template inspection; the render gate, consent and deny-closed inventory keep working.
	mcpRenderInspector editionEnvPort[mcpc.RenderInspector]
	// nil skips elicitation and sampling mediation; surface.go still inventories the capability advertisement.
	mcpElicitationMediator editionEnvPort[mcpc.ElicitationMediator]
	// nil leaves session tool arguments and results untouched; otherwise it makes the
	// reversible-token flow of one session launch (mcpManagement.sessionDataFlow).
	mcpToolDataFlow editionEnvPort[func() mcpc.ToolDataFlow]

	// Compliance, records and reporting.
	// The compliance ports are typed by modules/compliance, which only the licensed build carries:
	// each field's type is declared by wire_compliance_enterprise.go and, as an empty stand-in, by
	// wire_compliance_noenterprise.go, so the fields keep their names in every build and the enterprise
	// overlay fills them as before (cmd-overlay/olivares/edition_ports_enterprise.go).
	// nil makes ingestion answer 501; Business OSCAL export includes all stored controls.
	oscalProfileResolver complianceProfileResolverPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil enforces no floor: the sweep cuts on the operator's own retention_days, and schedules are freely relaxed or deleted.
	retentionGovernor complianceRetentionGovernorPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil makes /dora/register and /dora/incidents answer 501; GET /dora belongs to Business Compliance Packs.
	regulatoryPackager complianceRegulatoryPackagerPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil keeps Business OSCAL export at its three base models; Community OSCAL is 501.
	poamBuilder compliancePOAMBuilderPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil makes the /aims/pack endpoints answer 501.
	aimsPackager complianceAIMSPackagerPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil makes the /depth/* endpoints answer 501.
	complianceDepthPackager complianceDepthPackagerPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil makes the /nis2/incidents classification endpoints answer 501.
	nis2IncidentPackager complianceNIS2IncidentPackagerPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil binds nothing: there is no coordinator to bind.
	bindCryptoShredPorts complianceCryptoShredBinder //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil registers no legal-hold reconciliation loop.
	longHorizonHold complianceLongHorizonHoldPort //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil: the Business erasure workflow still performs real per-subject crypto-shredding, legal-hold gating and ledger verification.
	cryptoShredCoordinator editionEnvPort[any] //nolint:unused // used by cmd/olivares/wire_compliance_enterprise.go (//go:build enterprise)
	// nil leaves external sink kinds unavailable in Business; Community refuses all configured archival.
	archiveSink func(kind string, cfg auditArchiveConfig, log *slog.Logger) (audit.ArchiveSink, bool) //nolint:unused // used by enterprise overlay cmd-overlay/olivares/activation_configuration_enterprise.go
	// nil adds no further archive subcommands; export/verify use their build-time seams.
	archiveCommands editionPort[[]*cobra.Command]
	// nil adds nothing to the retirement census beyond the Community composition.
	censusContributions editionPort[[]store.CompositionContribution]
	// nil registers no report schedule pump; the implementation belongs to Business.
	reportScheduleJob func(*bootState)
	// The reporting ports (scheduler, branding, custom templates, the enterprise report
	// source) are typed by modules/reporting, which only the licensed build carries:
	// reportingadapters.go declares them there, and a Community build holds none
	// (wire_reporting_noenterprise.go).
	reportingPorts //nolint:unused // used by cmd/olivares/reportingadapters.go (//go:build enterprise)
	// nil refuses a "teamsbot" output kind naming Business; the Apache Teams webhook destination is untouched.
	outputConnector func(kind string) (sdk.OutputConnector, bool)
	// nil: no output connector kind belongs to an add-on. Otherwise it names the add-on that
	// provides kind ("" for none) and the question that asks its live license; the notify
	// outbox holds a notification to such a destination while it refuses.
	outputConnectorLicence func(kind string) (addon string, licenseGate func() error)
	// nil: a stored approval policy bound to a change record approves nothing (deny closed);
	// Community cannot author one. destination answers the live connector behind a destination
	// the tenant may address.
	changeRecordReader func(destination func(model.TenantID, string) (sdk.OutputConnector, bool)) governance.ChangeRecordReader
	// nil: the passive PagerDuty/Opsgenie notify sinks behave exactly as before.
	incidentCloseLoop func(ctx context.Context, getenv func(string) string, log *slog.Logger) incidentCloseLoop

	// Platform: event bus, activation and the session cockpit.
	// Every edition fills it; Community is NOT silently inert: a set OLIVARES_DURABLE_BUS_CONFIG refuses the boot.
	durableBus func(getenv func(string) string, decoders map[event.Type]natsbus.PayloadDecoder, demote func(error) bool, log *slog.Logger, licenseFile, dataDir string) (injectGatedBus, error)
	// nil draws no extra row in the `olivares ui` main menu.
	uiScreens editionPort[[]tui.MenuItem]
	// nil adds no top-level command; the binary still READS an activation manifest but never links its writer.
	rootCommands editionPort[[]*cobra.Command]
	// nil makes the /v1/console/activation endpoints answer 501.
	activationService func(dataDir string, st store.Store, edition string, log *slog.Logger) api.ActivationService
	// nil: no add-on runs a module.
	activationModules func(addOn string) []string
	// nil: a new installation runs the standard selection and nothing else. Names catalog
	// modules this edition runs from the first boot, for the read-only ones whose page would
	// otherwise open on «Turn on» (the Inventory of an Engineer installation). It is told the
	// edition the loaded license entitles ("community" when there is none) and must name a
	// module only when that edition holds it: a module in the selection runs and fills for
	// everyone, whatever its routes refuse. It decides the selection a NEW installation saves,
	// and what the first license of an edition adds to an existing one (offerEditionModules):
	// once, so a module an administrator turns off afterwards stays off.
	freshInstallModules func(licensed string) []string
	// Optional selection defaults when an activation changes; never forced requirements.
	activationDefaults func(before, after *ActivationManifest) []string
	// Every edition fills it; Community mounts only the session-cockpit placeholder and links none of the engine.
	moduleRegistrars func(EditionConfig) []api.Module
	// nil opens no extra port.
	agentServers func(EditionAgentDeps) []editionAuxServer
	// nil adds no promotion recovery. Constructed once per serving boot before
	// OnPromote/Run; a non-nil result is boot-owned even when construction fails.
	promotionRecovery func(context.Context, EditionConfig, []api.Module, store.Store, *slog.Logger) (EditionPromotionRecovery, error)
	// nil: there are no private read resources to bind or close.
	bindModuleDependencies func(context.Context, EditionConfig, []api.Module, EditionDependencies, *slog.Logger) ([]io.Closer, error)
	// Names the environment variables that override a setting the edition keeps in the
	// deployment settings (edition_settings.go), each with the setting it overrides; doctor
	// reports the ones that are set. nil: this edition keeps no such settings.
	editionSettingEnvs func() map[string]string
	// nil: this edition carries single sign-on. Otherwise boot calls it once the
	// authenticator is wired: the Community build ends the sessions single sign-on minted
	// and names the accounts that sign in only through an identity provider.
	withoutSingleSignOn func(context.Context, *auth.Authenticator, *slog.Logger) error
}

// editionPort builds one capability. A nil port builds the zero value: the capability is absent.
type editionPort[T any] func() T

func (p editionPort[T]) get() (zero T) {
	if p == nil {
		return zero
	}
	return p()
}

// editionEnvPort builds one capability from the operator's environment. A nil port builds the
// zero value: the capability is absent.
type editionEnvPort[T any] func(getenv func(string) string, log *slog.Logger) T

func (p editionEnvPort[T]) get(getenv func(string) string, log *slog.Logger) (zero T) {
	if p == nil {
		return zero
	}
	return p(getenv, log)
}

// routes adds this edition's HTTP surface in front of next. Community adds none.
func (e *editionPorts) routes(next http.Handler, eng *engine, log *slog.Logger) http.Handler {
	if e.httpRoutes == nil {
		return next
	}
	return e.httpRoutes(next, eng, log)
}

// console is the console bundle this edition serves. Community serves base unchanged.
func (e *editionPorts) console(base fs.FS) fs.FS {
	if e.consoleFS == nil {
		return base
	}
	return e.consoleFS(base)
}
