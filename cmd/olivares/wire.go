// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/envconfig"
	"github.com/olivaresai/olivares/core/model"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
	"github.com/olivaresai/olivares/modules/documents"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/liveingest"
	"github.com/olivaresai/olivares/modules/registry"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// This file configures the composition root's module adapters. The shared module
// spec supplies default construction and registration order. It wires the
// inter-module adapters that exist today; every other seam keeps its fail-closed
// default (each module warns once per unwired seam in Start()).
//
// Wired today (real adapters):
//   - governance ABAC -> the core authorizer (set.gov.Evaluator() in boot.go).
//   - sandbox.Scorer  -> evals.ScoreOutputs (the XII<->XVII integration, sandbox_enterprise.go).
//   - security checkpoint key -> the audit signer's public key.
//   - the FinOps pre-flight budget gate (FIN-08) -> finops.CheckBudget, wired into
//     the orchestration fire / voice open actuation seams AND the model-router resolve
//     (budgetgate.go). Wired wherever the build has FinOps (in-process, no operator
//     config) and asked while FinOps runs on this node: an enforcing budget at its cap
//     DENIES the spend, not just emits a finding. Opt-in (no enforcing budget => never
//     denies) and fail-closed on a ledger it cannot read.
//
// Wired on demand from env (CLA-17-A; fail-closed when unconfigured):
//   - evals.Judge -> the Claude Messages API (claudeJudgeAdapter); unwired => llm_judge
//     stays SKIPPED (offlineJudge), never a false pass.
//   - knowledge.Embedder -> a model-backed embeddings provider (claudeEmbedderAdapter,
//     egressing); unwired => the zero-egress LocalHashEmbedder. With
//     OLIVARES_EMBEDDINGS_REQUIRE the boot REFUSES to start unconfigured rather than
//     serve lexical vectors as semantic. See claude_inference.go.
//   - knowledge.VectorIndex -> a production ANN backend (connectors/vectorindex:
//     pgvector/Qdrant) wired when OLIVARES_VECTOR_BACKEND+DSN are set; unwired => the
//     in-process exact cosineIndex (the air-gap default). A configured-but-down backend
//     fails retrieval deny-closed (no silent fallback). See knowledgevector.go.
//   - the approval gates (deploy/orchestration/voice/security) -> the governance
//     engine, via the OUTBOUND ApprovalGate→HITL bridge (internal/approvalbridge). The
//     bridge proposes through the authenticated handler for operator-configured
//     tenants, or through the local service by default. It never decides: SoD /
//     duplicate-decider / threshold / expiry stay enforced by governance. Every edge
//     is deny-closed (a new pending approval reports DENY/"ask"). See loadApprovalBridgeConfig.
//   - the deploy executor (the licensed build only, deploy_wire_enterprise.go) and
//     the orchestration/voice dispatchers -> the real, governed actuation engine
//     (core/runtime/executor) and the A2A/voice connectors. The orchestration runtime
//     fire route REUSES the same executor engine the deploy module acts through
//     (shared, never re-implemented). Unwired (no OLIVARES_DEPLOY_EXECUTOR_CONFIG /
//     OLIVARES_ORCH_DISPATCH_CONFIG / OLIVARES_VOICE_DISPATCH_CONFIG) => each module
//     keeps its deny-closed default and an approved apply/fire/open is honestly
//     "declared, not actuated". See orchdispatch_load.go, voicedispatch_load.go.
//   - sandbox.Runner (XVII) & redteam.Sandbox (XVIII) -> the real, isolated,
//     egress-controlled execution runtime (core/runtime/sandboxrt): a hardened,
//     ephemeral, attested instance behind a deny-by-default egress proxy, with
//     pluggable gVisor/Firecracker backends selected by policy and gated by a
//     preflight (closes gap 943). Wired ONLY when an operator provisions it
//     (OLIVARES_SANDBOX_RUNTIME_CONFIG). Unwired => the sandbox keeps the
//     in-proc-mock runner (isolated by construction, synthetic-only), and the red
//     team delivers its probes from a confined process of the engine's own
//     (sandboxrt.NewConfined), or, on a host that cannot confine one, keeps the
//     offline sandbox (runs DEGRADED). A configured-but-host-incapable runtime
//     fails CLOSED per run (ErrNoIsolation), never a faked microVM. See
//     sandboxrt.go, sandboxrt_load.go, wire_redteam_enterprise.go.
//
// Always wired (in-process, no operator config):
//   - knowledge.RetrievalGuard -> the governanceRetrievalGuard: resolves what the
//     caller may read, a person by their account and an agent by the identity it is bound
//     to. Fail-closed to public on an unresolvable subject, to a denial on an error. Its
//     store handle is late-bound by boot() (knowledgeGuard.useData). See knowledgeguard.go.
//   - the claude-policy TRUTH LOOP: the distribution seam -> the signed-
//     artifact PolicyArtifactDistributor (the plane's policy signing key, minted/shared
//     like the catalog key; deny-closed — publish reports "distributed" only after the
//     signed record committed) and the OBSERVED-config seam -> the check-in-backed
//     PolicyObservedStore. Both store handles are late-bound by boot(). The agents
//     console's ThreadEventProvider is wired from the configured claude-managed-agents
//     sources (a dedicated request-time reader per tenant — the claude-api pattern);
//     none configured ⇒ the console keeps its honest empty. See claudetruth.go.
//   - evals.SessionSource & sandbox.HistorySource -> the module-II (sessions) live
//     read-model (sessionadapters.go). The monitor samples REAL sessions
//     (derived cc_state, live tokens/cost, core findings joined by the external-UUID
//     ref convention) within a short configurable window
//     (OLIVARES_EVALS_MONITOR_WINDOW, default 24h); replay/compare reconstruct the
//     ordered tool/mcp action sequence from sessions.timeline. Module II is bus-fed
//     and far richer than the core discovery stubs (whose State never leaves
//     "running" and whose finding join never matches a live external ref); the one
//     coverage trade: core sessions inventory materializes from RESOURCE-side CMA
//     edges have no sessions.live row, so the monitor no longer scores those
//     perpetual "running" stubs. Zero rows stays an honest empty sample / DEGRADED
//     replay, never fabricated.
//
// Wired on demand (operator config, no code change):
//   - knowledge.Source: the `documents` section of OLIVARES_SOURCES_CONFIG wires
//     contentsource connectors (gdrive/notion/s3content; confluence and sharepoint are Business) via
//     knowledge.WithSource. See sources.go (knowledgeContentOptions,
//     buildContentSource). No documents configured => the module has no pull sources.

// moduleSet is the constructed Fase C module set plus the handles the composition
// root needs after construction. all is every module (each satisfies api.Module,
// sdk.Module and api.DataConsumer); gov's evaluator backs the core authorizer;
// approvalBridge is the OUTBOUND ApprovalGate adapter whose service and handler
// boot() late-binds.
type moduleSet struct {
	// Module VII's composition-root adapters (deploy_wire_enterprise.go): the executor
	// setup, the identity binder, the drift loop and the executor engine the
	// orchestration runtime fire route shares. A Community build holds none of them.
	deployWiring

	sessionDependencies *sessions.Dependencies

	// active says whether a module runs on this node now (nil ⇒ every module runs). It
	// follows the live profile, so a control a module owns can follow a change made
	// after boot.
	active func(module string) bool

	// groupsOf answers the groups a stored user is in now, as their sign-in would carry
	// them, and whether their account is still active in the tenant, for a gate that decides
	// on a person who is not the caller. Boot binds it (groupsOfPerson).
	groupsOf func(ctx context.Context, tenant model.TenantID, user model.ID) (groups []string, active bool, err error)

	// personOf names who launched or last resumed a running session, whom its spend is
	// recorded for. Boot binds it to the issuer of the sessions' credentials.
	personOf func(tenant model.TenantID, runRef string) (person auth.PersonRef, ok bool)

	// activity is the same answer for the gates built here, before the live profile
	// exists; boot binds it (bindActivity). Voice and models ask it whether FinOps runs.
	activity *moduleActivity

	// outsideStorePresence answers whether a declared module's own outside store exists in
	// this installation (auth.Authenticator.OutsideStorePresence, the answer the retirement
	// census reads). Boot binds it once the store is open, before the API is composed, so an
	// edition's erasure gate decides on the same proof; a set composed without a store, as
	// reflection's, leaves it nil, which proves nothing.
	outsideStorePresence func(ctx context.Context, module string) (bool, error)

	all                 []api.Module
	documents           *documents.Module
	bindCatalogDispatch func(http.Handler)
	gov                 *governance.Module
	// the identity console, held so boot() can late-bind the SSO posture source
	// once the federation service exists (it is built after the module set).
	identityConsole *governance.IdentityConsole
	approvalBridge  *approvalBridge
	// connectors constructed here (before the store) whose secret-bearing
	// config is resolved and opened by boot()'s deferredSecrets.openAll once the
	// store — and thus a `store:` reference — exists (the late-bind pattern).
	deferredSecrets *deferredSecretWiring
	// XIII (compliance, Business): set.compliance, which the retention sweep loop runs
	// per tenant and boot binds the crypto-shred ports and the long-horizon hold over
	// (wire_compliance_enterprise.go). A Community build holds none
	// (wire_compliance_noenterprise.go).
	complianceSet
	// What every edition does with the records the compliance module stores
	// (modules/schema/compliance): the stored legal holds the hold gates read, and the
	// erasure replay of a restore. boot binds its data handle in every build.
	complianceRecords *complianceschema.Records
	// liveingest (module XXIV) is the in-process publisher of runtime cost/forensic
	// (CLA-15/ANT2-15) and detective events. Kept here so the models routing-execute
	// executor can share it as its cost sink, the same instance the judge
	// adapter already emits through.
	live *liveingest.Module
	// the WIF-graph adapter the identity console reads, populated by wireRoster
	// from the configured claude-wif sources (operator-declared federation rules).
	wif *wifGraphAdapter
	// the in-process WIF credential broker (sessions + executor planes). Kept so
	// boot() can Close its lazily-dialed SPIRE Workload API connection on shutdown.
	wifBroker *wifCredentialBroker
	// the privileged-session recorder, handed to api.Options.Recorder by
	// boot() (the engine wraps every module route through it).
	recorder privilegedRecorder
	// circuitBreaker is the engine's runtime circuit breaker, which the session gates ask
	// (nil without one). boot() builds it after the store and binds it here.
	circuitBreaker circuitBreakerEngine
	// the RTBF account-anonymization adapter into the auth partition,
	// late-bound to the store handle by boot() (the knowledgeGuard pattern).
	accountEraser *accountEraserAdapter
	// the eventing platform, wired only in the licensed build (eventing_wire_enterprise.go).
	eventingWiring
	// Module IV (orchestration, Business): set.orchestration, which the cadence and
	// workflow pumps scan and boot binds the workflow credential binder into
	// (orchestration_wire_enterprise.go). A Community build holds none
	// (wire_orchestration_noenterprise.go).
	orchestrationWiring
	// The modules the Community export withholds that this composition configures
	// (wire_withheld_enterprise.go): the notify, inventory and SIEM-forward references
	// of the licensed build. A Community build holds none of them.
	withheldModules
	// binds the data handle into the fleet policy truth loop's store-backed
	// seams once the store opens (the knowledgeGuard pattern). nil in Community, which
	// has no fleet distribution (governance.FleetPolicyOptions).
	policyBind func(api.ModuleData)
	// module II (sessions) and FinOps, kept so boot() can late-bind the OPERATE
	// governance (the kill-switch StopGate, the budget/HITL/PEP LaunchGate, the I/O
	// Recorder, the active-termination sweep) once the store / bridge are live — module
	// II is constructed before those dependencies, so its governance gates late-bind.
	sessions *sessions.Module
	skillsWiring
	protocolBindingReconciler *protocolBindingReconcileMux
	finops                    finopsModule
	// The models module (Engineer). The licensed build holds it
	// (wire_models_enterprise.go); a Community build holds none and mounts modelsStandIn for
	// GET /keys (wire_models_noenterprise.go).
	modelsWiring
	// inferenceProxy is the inference proxy module (Olivares AI Engineer)
	// with what is built on its policy: the governed Chat path of models and Ask. Only
	// the licensed build carries it (wire_inferenceproxy_enterprise.go, built with the models
	// module); a Community wiring holds nothing, and boot hands the same value to the engine.
	inferenceProxy *inferenceProxyWiring
	// the FinOps→Anthropic-org upstream-cap backstop (nil unless opt-in + provisioned
	// via OLIVARES_CLAUDE_ADMIN_ACTUATOR_CONFIG). boot() subscribes it to the bus after the
	// approval bridge's handler is bound (its governed actuator gates through that bridge).
	finopsBackstop *finopsBackstop
	// The knowledge module (Engineer), held in the licensed build
	// by knowledgeWiring (wire_knowledge_enterprise.go); a Community build holds none
	// (wire_knowledge_noenterprise.go).
	knowledgeWiring
	knowledgeStatus *knowledgePlaneStatus
	// The source-scoping plane (Engineer). The licensed build holds
	// sourceScope, sourceScopeResolver and workspaceSecrets (wire_sourcescope_enterprise.go);
	// a Community build holds none and reads already-stored profile/seat bindings directly
	// (wire_sourcescope_noenterprise.go).
	sourcescopeWiring
	// the shared tool-pin verifier (nil in the community build). boot()
	// threads it to the MCP gateway PEP so the reporting tool-pin source and the
	// gateway enforce over the SAME store.
	pinVerifier mcpc.ToolPinVerifier
	// editionGates are this engine's edition gates that an administrator's settings can
	// change while it runs (edition_live.go). One set per engine, never per process.
	editionGates *editionLiveGates
	// the reporting module, held so boot() registers the schedule pump. Only
	// the licensed build carries it (reportingadapters.go); a Community set holds none.
	reportingSet
	// J10-S3: authorized Git-host publication, kept so boot() can bind its
	// authority, custody and closed git executor and schedule its sweep. It is
	// the SAME instance that is in `all`.
	gitpublish *gitpublish.Module
}

// buildModules constructs all Fase C modules and wires the inter-module adapters that
// exist today. signer provides the audit public key the security module verifies
// checkpoints against; catalogSigner is the catalog's INDEPENDENT Ed25519 artifact-
// signing key (loaded fail-closed at boot), injected into module XIV so approved
// entries ship SIGNED by default (nil = the honest unsigned/unpinned posture);
// inferenceDoer is the trace-instrumented HTTP transport for the engine→Claude hop
// (OBS-03; nil = untraced default); log backs the connector-dispatcher provisioning
// warnings.
// dataDir is the engine's RESOLVED data directory. It is a parameter rather than
// a re-derivation because two commands over one installation must not disagree
// about where it is: `doctor` and `quickstart` did (measured 2026-09-18), and the
// same defect reached the sessions plane — the host-tool observer resolved the
// managed-tools root from the environment default while the engine ran on a
// directory named by --data-dir, so an official CLI installed into the engine's
// own tools root was never registered as a driver.
func buildModules(sessionDependencies *sessions.Dependencies, signer *audit.Signer, catalogSigner, policySigner ed25519.PrivateKey, auditPriors []ed25519.PublicKey, inferenceDoer modelprovider.Doer, tracer *obstrace.Provider, srcCfg sourcesConfig, edition EditionConfig, dataDir string, log *slog.Logger, knowledgeOptions ...knowledgeOptionPort) (moduleSet, error) {
	sandboxCfg, err := loadSandboxRuntimeConfig(log)
	if err != nil {
		return moduleSet{}, err
	}
	approvalCfg, err := loadApprovalBridgeConfig(log)
	if err != nil {
		return moduleSet{}, err
	}
	nhiCfg, err := loadNHIActuatorsConfig(log)
	if err != nil {
		return moduleSet{}, err
	}
	if !edition.NoIngest {
		if err := validateNHIActuatorsConfig(nhiCfg); err != nil {
			return moduleSet{}, err
		}
	}
	eraserCfg, err := loadClaudeEraserConfig(log)
	if err != nil {
		return moduleSet{}, err
	}
	filesCfg, err := loadClaudeFilesConfig(log)
	if err != nil {
		return moduleSet{}, err
	}
	deployCfg, err := loadDeployWiringConfig(log)
	if err != nil {
		return moduleSet{}, err
	}
	adminActuatorCfg, err := loadClaudeAdminActuatorConfig(log)
	if err != nil {
		return moduleSet{}, err
	}
	notifyDestinations, err := loadNotifyDestinations(log)
	if err != nil {
		return moduleSet{}, err
	}

	govOpts, err := loadGovernanceOptions(osGetenv, log)
	if err != nil {
		return moduleSet{}, err
	}
	gov := governance.New(append(govOpts,
		governance.WithBusinessApprovals(thisEdition.businessApprovals),
		governance.WithWorkspaceDriftGuard(newWorkspaceDriftGuard()),
		governance.WithScopedStops(thisEdition.steerOthers),
		governance.WithGrantEdition(thisEdition.grantEdition), governance.WithMemberRole(thisEdition.memberRole))...)
	// The source-scoping plane (Engineer). The licensed build
	// constructs sourcescope.Module, its resolver and its connector sealer
	// (wire_sourcescope_enterprise.go); a Community build constructs none and lets the
	// registry placeholder hold its namespace, schema and retirement step.
	ssWired, policyResolver, ssModules := newSourcescopeWiring(gov)
	// A build that selects no policy by department keeps the approval policies and DLP rulesets
	// an organization assigned under one (stored_controls.go storedDepartmentPolicies).
	if policyResolver == nil {
		policyResolver = storedDepartmentPolicies{}
		governance.WithPolicyResolver(policyResolver)(gov)
	}
	// CLA-17-A: resolve the Claude inference seams (Judge / model-backed Embedder)
	// from env. Both stay fail-closed (offline judge / zero-egress local embedder) when
	// no credential is configured — never a false pass, never a silent egress.
	ci := loadClaudeInference(osGetenv, inferenceDoer, log)
	// the WIF-graph adapter — the identity console reads it AND the in-process WIF
	// credential broker resolves per-tenant federation rules from it. Created HERE (before the
	// sessions runtime and the deploy executor the broker feeds) though it is POPULATED later
	// by wireRoster as it Opens the claude-wif sources; the broker resolves lazily at mint
	// time (a launch/actuation), long after boot, so the timing is fine.
	wifAdapter := newWifGraphAdapter(log)
	// the in-process WIF credential broker mints short-lived sk-ant-oat tokens for BOTH
	// the sessions plane (governed Claude Code launches) and the executor plane (deploy/sandbox
	// actuation), replacing the static token-in-file. Constructed unconditionally (no I/O until
	// the first mint dials SPIRE); the per-plane adapters gate use (opt-in, deny-closed). It
	// reuses the trace-instrumented inference transport so the OAuth exchange is traced too.
	wifBroker := newWIFCredentialBroker(osGetenv, wifAdapter, inferenceDoer, log)
	// module II (sessions) is constructed FIRST so its live read-model can back
	// the evals monitor sampling and the sandbox replay timeline through the
	// composition-root adapters (sessionadapters.go). Construction order carries no
	// data dependency: every module receives the same store handle later via the
	// generic UseData loop in boot().
	// (FASE V): module II also OPERATES governed Claude Code sessions. The
	// native streaming runner is always wired; the inference credential source is
	// wired only when configured (else stream-json launches are deny-closed). The
	// governance gates are late-bound.
	// P2/W3: the managed Stop admission timeout is operator configuration the boot
	// validates. An unusable value fails startup here, not at the first managed Stop.
	managedStopAdmission, err := managedStopAdmissionTimeout(osGetenv)
	if err != nil {
		return moduleSet{}, err
	}
	sessionOptions := buildSessionRuntimeOptions(osGetenv, wifBroker, dataDir, log)
	if sessionDependencies != nil && filepath.IsAbs(dataDir) {
		// The engine's start (boot): launches the engine an update outlived could not finish are
		// asked again (sessions.WithUpdateWindow).
		sessionOptions = append(sessionOptions, sessions.WithUpdateWindow(engineUpdateWindow(dataDir, time.Now(), log)))
	}
	sessionOptions = append(sessionOptions,
		sessions.WithManagedStopAdmissionTimeout(managedStopAdmission),
		//: the run's invoke_agent span and the bearer link the inference
		// proxy and the hook PEP parent their spans on.
		sessions.WithTraceProvider(tracer))
	var sm *sessions.Module
	if sessionDependencies == nil {
		// Module-only compositions keep the existing observe-only defaults.
		// The full engine supplies its checked record explicitly.
		sm = sessions.New(sessionOptions...)
		sessionDependencies = sm.Dependencies
	} else {
		sm = sessions.NewWithDependencies(sessionDependencies, sessionOptions...)
	}
	// A sandbox run's spec files carry the job's key: the backends' instance roots are
	// protected as the data directory is, wherever the operator put them (instanceRoots).
	sm.ProtectServerFiles(sandboxCfg.instanceRoots(dataDir))
	// A folder that holds the server's own data is never granted: every folder grant asks
	// the sessions module, which answers the 409 every use of that folder gets.
	gov.UseFolderGrantCheck(sm.FolderGrantRefusal)
	// What a session asks about its tool calls is read and decided by the person who launched
	// it, and by an approver only outside a person's own folder: the sessions module knows
	// which folder a session works in.
	gov.UseSessionFolders(approvalSessionFolders(sm))
	// the place a session with NO registered workspace works in, bound
	// through the door that reports a refusal. A refused root does not stop the
	// engine — it deny-closes exactly those launches, and the ERROR line names the
	// remedy — so the error is reported here and not returned.
	_ = useSessionWorkspaceRoot(sm, dataDir, log)
	// Each person's own folder, "My files", lives in the data directory so the backup
	// and the pre-upgrade snapshot cover it. No data directory, no personal folders.
	if dataDir != "" && filepath.IsAbs(dataDir) {
		if err := sm.UsePersonalFilesRoot(filepath.Join(filepath.Clean(dataDir), personalFilesDirName)); err != nil && log != nil {
			log.Error("session runtime: personal folders are off on this node", "remedy", err.Error())
		}
	}
	// K4.A1: where a session launched with the opt-in new worktree works. A refusal
	// refuses that option only.
	_ = useSessionWorktrees(sm, dataDir, osGetenv, log)
	logSessionLaunchInspection(sm, log)
	// XII (evaluation, Engineer): the licensed build wires the Claude judge, the monitor's
	// live session sampler (II→XII) and the regression gate's budget pre-flight,
	// whose FinOps is late-bound below (evals_wire_enterprise.go). A Community build
	// configures nothing: the registry placeholder answers the namespace
	// (wire_evals_noenterprise.go).
	evalsWired, evalsModules := newEvalsWiring(ci, sm, log)

	// the configured document sources are resolved+opened post-store (their
	// credential references can only resolve once the store exists), then registered
	// on the knowledge module (when linked) by deferredSecretWiring.openAll.
	pendingContent := knowledgeContentSources(srcCfg, log)
	// the isolation runtime the operator configured (core/runtime/sandboxrt,
	// OLIVARES_SANDBOX_RUNTIME_CONFIG), behind BOTH the sandbox.Runner (XVII) and the
	// redteam.Sandbox (XVIII) seams. nil without that configuration: the sandbox then keeps
	// its in-proc-mock runner, and the red team delivers its probes with the runner the
	// engine carries itself. When wired, gVisor/Firecracker are selected by policy and gated
	// by a preflight; a host without the primitive fails CLOSED, never a faked microVM.
	sbrt := newSandboxRuntime(sandboxCfg, dataDir, log)

	// The sandbox (XVII) is configured by the licensed build only (sandbox_enterprise.go,
	// through newWithheldModules); the red team (XVIII) takes the same engine, and only the
	// licensed build constructs it (wire_redteam_enterprise.go).
	redteamModules := newRedteamModules(sbrt, log)

	// Configured tenants propose through the authenticated handler; otherwise the
	// bridge uses governance's local service. Boot binds both before requests start.
	// Module gates deny every tenant an explicit configuration does not list.
	bridge := newApprovalBridge(approvalCfg, log)
	if bridge != nil {
		sessionDependencies.ApprovalGate = providerApprovalAdapter{bridge: bridge, approvalWait: sm.BeginApprovalWait}
		sessions.WithDriverTimeouts(0, sessions.ApprovalWait)(sm)
	}
	if bridge != nil {
		// NHI lifecycle rotation/offboarding inherit the SAME governed approval
		// path (CRITICAL two-person floor + break-glass), via the module's gate seam.
		gov.UseLifecycleGate(bridge.LifecycleGate())
	}
	// the write-capable NHI lifecycle actuators (Vault/Anthropic), opt-in per
	// tenant. Absent ⇒ the module degrades honestly (manual rotation + coverage finding).
	gov.UseLifecycleActuators(buildNHIActuatorBindings(nhiCfg, log))

	// what every edition does with the records the compliance module stores
	// (modules/schema/compliance; storedrecords.go). The ACCOUNT eraser is always
	// constructed (its store handle is late-bound by boot(), the knowledgeGuard pattern) —
	// engine users live in the auth partition only this root can reach — and so are the
	// erasure tombstones in the data dir: a restore applies every tombstoned erasure again
	// through both, whichever build serves it. knowledge and sessions get the hold-gate
	// over the stored holds (CheckHold), so an active legal hold vetoes KB/memory
	// destruction and a registered folder's edit (423; gate error ⇒ 503, fail closed) in
	// every edition — the composition root is the only place that can speak both types.
	accEraser := &accountEraserAdapter{log: log}
	tombstones := &erasureTombstoneLog{dir: dataDir}
	records := complianceschema.NewRecords(nil, nil, accEraser, tombstones)
	sessions.WithHoldGate(sessionsHoldGate{m: records})(sm)
	sessions.WithNetfolderStatus(readNetfolderStatus)(sm)
	// XIII: the compliance module (Olivares AI Business: retention, legal holds, erasure,
	// the frameworks and their evidence). The licensed build constructs it with its
	// edition's ports (wire_compliance_enterprise.go); a Community build constructs none,
	// and the registry placeholder holds its namespace and its tables.
	complianceWired, complianceModules := newComplianceModules(bridge, records, accEraser, tombstones, eraserCfg, filesCfg, log)
	// Once a hold is placed, the terminals, agent sessions and writable SFTP sessions that could
	// still change the folders it covers are ended, and files there that have another hard link
	// are detached from it.
	complianceWired.onHoldLifecycle(sm.EnforceAndDetachLegalHold, sm.PendingNotDetachedFiles)

	// module VII (deployment, Business). The licensed build wires the REAL deploy
	// executor, the firm IdentityBinder, the drift loop, the approval bridge and the
	// kill-switch stop gate from the operator config (OLIVARES_DEPLOY_EXECUTOR_CONFIG),
	// all deny-closed when absent (deploy_wire_enterprise.go). Operator secrets live in the
	// config file, never the store. The binder/drift handlers are late-bound by boot()
	// after api.New. A Community build configures nothing: the registry placeholder
	// answers the namespace (wire_deploy_noenterprise.go).
	deployWired, deployModules := newDeployWiring(deployCfg, wifBroker, bridge, gov, log)

	// (FIN-08): the FinOps budget admission of the actuation seams (orchestration
	// fire, voice open) and the model-router (resolve), and its upstream-cap backstop. FinOps
	// is Olivares AI Business's: the licensed build constructs both
	// (wire_finops_enterprise.go); a Community build has neither, so no seam has a budget
	// gate, and the registry placeholder answers the namespace.
	//
	// Whether FinOps runs now, for FinOps itself and the gates built here before the live
	// profile exists (boot binds it): its pooled budgets are in force only while it runs,
	// and models, voice and evals ask it only then. A person's own limit (U3, Engineer) is
	// held by the launch gate and the inference proxy whether it runs or not.
	activity := &moduleActivity{}
	finWired := newFinopsWiring(adminActuatorCfg, bridge, activity, log)
	fin := finWired.checker()
	// late-bind the evals regression-gate budget adapter (evals is built first).
	evalsWired.bindEvalsBudget(fin, activity)

	// the estate kill-switch stop gates, into EVERY actuation seam
	// (orchestration fire, voice open, deploy apply/retire in newDeployWiring; models
	// execute below once modelsOpts exists). Like the budget gates they are ALWAYS wired
	// (governance is in-process, no operator config) — but with the INVERSE
	// error posture: the module ports fail CLOSED on a gate error, because a
	// stop is positive enforcement and an unreadable stop state must never mean
	// "go" (killswitchgate.go).

	// liveingest (module XXIV): the in-process producer for detective bus events the
	// out-of-process Claude connector cannot Host.Publish (guardrail.observed,
	// the voice probe). Deny-closed: the observed-text half is OFF unless the
	// operator opts in (OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS=1); it then publishes
	// already-redacted tool_args references for the security detector chain — never raw
	// content, never widening the connector's capture (docs/SECURITY-HARDENING.md). It is ALSO the
	// publisher of the RUNTIME cost/forensic of governed Claude calls (CLA-15/
	// ANT2-15): the judge adapter (below) and the models routing-execute path hand it
	// the cost lines + forensic findings their MessageResponse carries. Its Host exists
	// only at Init and the publish methods are nil-safe, so binding its (stable) pointer
	// now is in time.
	live := liveingest.New(liveingest.WithObservedRefInspection(osGetenv("OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS") == "1"))
	ci.bindRuntimeCostSink(live)
	// a governed A2A scheduled-fire is also a COMMUNICATION fact — make it visible
	// in module IV's graph (an a2a edge) + the SOC feed (an a2a_delegation finding) via
	// the same in-process producer. Late-bound (live's Host exists only at Init) and
	// fail-open; a no-op when no dispatcher is provisioned.

	// The models module (Engineer): the licensed build constructs models.Module
	// with its stop/scope/budget/executor/chat/rate-limit/platforms ports, and the inference
	// proxy wiring that builds its governed Chat seam (wire_models_enterprise.go); a Community
	// build mounts modelsStandIn for GET /keys and lets the server refuse every other route
	// under /v1/m/models naming Engineer, and has no inference proxy (wire_models_noenterprise.go).
	editionGates := &editionLiveGates{}
	mdlWired, ipx, modelsModules, err := newModelsWiring(gov, ssWired, fin, activity, editionGates, inferenceDoer, live, log)
	if err != nil {
		return moduleSet{}, err
	}

	// the policy/identity AUTHORING consoles the web already calls.
	// Closed the truth loop — the seams that were honest nils are now real:
	//   - claudePolicy (B): managed-* validate, dry-run, apply and versions at
	//     /v1/m/claude-policy. The fleet half is Business: publish, the signed-artifact
	//     distribution seam (the decided v1 mechanism: signed artifact in the plane +
	//     agent PULL with attestation; deny-closed — "distributed" only after the signed
	//     record committed) and the OBSERVED-config provider over the attested check-ins,
	//     so publish computes PERMITTED-vs-OBSERVED drift fleet-wide and records it as REAL
	//     findings. governance.FleetPolicyOptions builds them (none in Community, whose
	//     fleet routes answer 501); their data handles are late-bound by boot() (the
	//     knowledgeGuard pattern). A nil policy signing key (e.g. the e2e harness)
	//     keeps the honest seam-pending posture, exactly as before.
	//   - agents (D): managed-agent tool-confirmation at /v1/m/claude-agents, bound to
	//     the approval machine and audited with a redacted fingerprint. Thread
	//     events are served LIVE through a dedicated reader per tenant (the
	//     claude-api request-time pattern), built from the operator's configured
	//     claude-managed-agents sources; no source ⇒ the honest empty stands.
	//   - identity (E): the read-only WIF graph at /v1/m/identity/wif, reconciled against
	//     the live WIF Admin API (org:admin OAuth) when configured, else the declared
	//     federation rules, via wifAdapter (populated by wireRoster).
	// wifAdapter is created earlier (it feeds both the identity console and the WIF
	// credential broker); here it backs the read-only WIF graph console.
	policyOpts, policyBind := governance.FleetPolicyOptions(policySigner)
	// A department's instructions file (managed-instructions@<department>) is rendered from the
	// text a session of that department is given, so the two read one source.
	policyOpts = append(policyOpts, governance.WithInstructionsSource(departmentInstructions{sessions: sm}),
		governance.WithInlineSecretCheck(configHasInlineSecret))
	claudePolicyConsole := governance.NewPolicyConsole(policyOpts...)
	// the thread-event provider is always wired (non-nil); its per-tenant
	// readers are POPULATED post-store by deferredSecretWiring.openAll, because a
	// reader's config may reference a secret that resolves only once the store
	// exists. Until then (and for a tenant with no usable CMA source) it serves the
	// honest empty.
	claudeThreads := newClaudeThreadEventProvider(srcCfg, log)
	agentsOpts := []governance.AgentsConsoleOption{governance.WithThreadEventProvider(claudeThreads)}
	agentsConsole := governance.NewAgentsConsole(agentsOpts...)
	// the identity console's POSTURE tab (External Keys/CMEK + workspace
	// residency, ANT2-04/06) reads the same read-only Claude Admin credential the
	// rate-limit inventory above uses. The routes are mounted UNCONDITIONALLY — with
	// no credential the provider is nil and they answer available=false with a reason,
	// which is an answer; a 404 is a defect, and that 404 is what came from.
	identityOpts := []governance.IdentityConsoleOption{governance.WithWifGraphProvider(wifAdapter)}
	if pp := newIdentityPostureProvider(osGetenv, log); pp != nil {
		identityOpts = append(identityOpts, governance.WithIdentityPostureProvider(pp))
	}
	identityConsole := governance.NewIdentityConsole(identityOpts...)

	// privileged-session recording. The recorder is BOTH the api.Options.
	// Recorder (the engine's module-route capture wrapper, wired in boot.go) and
	// governance's RecordingGate (break-glass refuses to activate without an
	// actively recorded session — deny-closed). Only the licensed build carries it
	// (recording.go); a Community build has none, so break-glass keeps the
	// deny-closed gate and its namespace answers through the registry placeholder.
	recorder, recordingModules := recordingModuleFor(ci, sm, live, log)
	gov.UseRecordingGate(recorder)

	// IX: the security module (Olivares AI Engineer) and its audit checkpoint verification;
	// a Community build has none, and its namespace answers through the registry placeholder.
	securityModules := newSecurityModules(signer, auditPriors, bridge)
	ipx.useGuardrails(securityModules) // the enforced classes block on the inference proxy
	// XV: the notify module routes findings to output connectors through the
	// connector-dispatcher adapter (notifydispatch.go). Destinations are provisioned by
	// the operator (OLIVARES_NOTIFY_CONFIG, secrets out of the store); with none
	// configured the transport is wired but empty and the module warns once.
	// the dispatcher is constructed with its provisioned destinations but
	// OPENED post-store by deferredSecretWiring.openAll, so a destination's secret
	// references (a Slack webhook URL, a PagerDuty routing key) resolve against the
	// secret store/backends first.
	// the dispatcher shares the SINGLE external-connector trust root
	// (srcCfg.ConnectorTrust) with external source/content plugins — an external
	// output destination is admitted against the same anchors, never a second path.
	notifyDispatcher := newConnectorDispatcher(notifyDestinations, srcCfg.ConnectorTrust, log)

	// XIX: eventing platform (typed event subscriptions over the bus), omitted in Community builds.
	eventingWired, eventingModules, err := newEventingWiring(osGetenv, gov, log)
	if err != nil {
		return moduleSet{}, err
	}

	knowledgeWired, knowledgeModules := newKnowledgeWiring(ci, ssWired.resolver(), policyResolver, records, mdlWired.knowledgeModelAccess(), log, knowledgeOptions...)
	// XVI: voice is Engineer's. The licensed build builds it from the
	// operator's voice configuration with the approval, budget and stop gates
	// (voicewire.go); a Community build carries none, and the registry placeholder holds
	// its namespace and tables.
	voiceModules, err := newVoiceModule(bridge, fin, activity, gov, log)
	if err != nil {
		return moduleSet{}, err
	}
	if err := wireAgentCoreExportPlatform(osGetenv, bridge, gov, mdlWired.module(), ssWired.module(), log); err != nil {
		return moduleSet{}, err
	}

	// the tool-pin verifier is constructed ONCE here (nil in the
	// community build) and shared by BOTH the MCP gateway PEP (rug-pull detection
	// at tools/call) and the enterprise reporting tool-pin source, so the report
	// reflects the SAME pins the gateway enforces — not a second, always-empty
	// store. boot() threads it to the gateway via the engine.
	pinVerifier := thisEdition.toolPinVerifier.get(osGetenv, log)

	// Reports are Business. The licensed build configures the module
	// with its edition's ports (reportingadapters.go); a Community build carries none, and
	// the registry placeholder holds its namespace and tables.
	reports, reportingModules := newReportingModule(complianceWired, gov, pinVerifier, log)

	// Only the private edition hook binds execution and remote protocols.
	protocolBindingReconciler := newProtocolBindingReconcileMux()
	sessionDependencies.ProtocolBindingReconciler = protocolBindingReconciler
	// IV: the licensed build constructs orchestration; a Community build answers its
	// namespace with the registry placeholder.
	orchWired, orchModules := newOrchestrationWiring()
	// J10-S3: constructed outside the slice so boot() binds its ports and its
	// sweep on this instance. A capability release that fails before any intent
	// exists is logged by target and bounded code; the token never reaches it.
	gpub := gitpublish.New(gitpublish.Options{OnReleaseFailure: func(target model.ID, code string) {
		log.Warn("gitpublish: a host capability could not be released", "target", target.String(), "code", code)
	}, OnLookupFailure: func(target model.ID, cause string) {
		log.Warn("gitpublish: a host lookup failed and the request was refused", "target", target.String(), "cause", cause)
	}})
	// Kept so boot() can late-bind target authority once the authorizer exists.
	skillsWired, skillsModules := newSkillsWiring(dataDir, sm, tracer)
	// Only instances with configured adapters belong here. The shared spec
	// supplies the remaining defaults and the complete registration order.
	bindCatalogDispatch, catalogModules := newCatalogWiring(catalogSigner, gov, ssWired.module())
	managedSCIM, err := managedSCIMModules()
	if err != nil {
		return moduleSet{}, err
	}
	editionModules := append([]api.Module{}, thisEdition.moduleRegistrars(edition)...)
	if m, ok := policyResolver.(api.Module); ok {
		editionModules = append(editionModules, m) // the same instance governance and knowledge ask
	}
	editionModules = append(editionModules, managedSCIM...)
	ocrMod := documents.NewOCR(srcCfg.DocumentOCR)
	documentsMod := documents.New(ocrMod.Config)
	sm.UseDocumentConverter(documentsMod.Markdown, documentsMod.ImageOCR)
	// The licensed build configures the modules the Community export withholds; a
	// Community build answers their namespaces with registry placeholders.
	withheld, withheldConfigured := newWithheldModules(notifyDispatcher, pinVerifier, eventingWired, evalsWired, sm, sbrt, dataDir)
	all, err := registry.Build(append([]api.Module{documentsMod, ocrMod,
		gpub, gov,
		claudePolicyConsole, agentsConsole, identityConsole, live,
		sm,
	}, slices.Concat(knowledgeModules, ssModules, eventingModules, skillsModules, modelsModules, catalogModules, withheldConfigured, finWired.modules(), complianceModules, deployModules, evalsModules, ipx.modules(), orchModules, recordingModules, redteamModules, reportingModules, securityModules, voiceModules)...), editionModules)
	if err != nil {
		return moduleSet{}, fmt.Errorf("compose modules: %w", err)
	}

	// hand the recorder the namespaces actually mounted so a tenant's
	// recorded-namespace config is validated against reality (a typo would
	// silently un-record a surface).
	if recorder != nil {
		known := make([]string, 0, len(all))
		for _, m := range all {
			known = append(known, m.APINamespace())
		}
		recorder.UseKnownNamespaces(known)
	}
	return moduleSet{deployWiring: deployWired, activity: activity, all: all, documents: documentsMod, bindCatalogDispatch: bindCatalogDispatch, gov: gov, approvalBridge: bridge, complianceSet: complianceWired, complianceRecords: records, knowledgeWiring: knowledgeWired, live: live, wif: wifAdapter, wifBroker: wifBroker, recorder: recorder, accountEraser: accEraser, eventingWiring: eventingWired, withheldModules: withheld, orchestrationWiring: orchWired, policyBind: policyBind, sessions: sm, sessionDependencies: sessionDependencies, skillsWiring: skillsWired, protocolBindingReconciler: protocolBindingReconciler, finops: finWired.module, finopsBackstop: finWired.backstop, modelsWiring: mdlWired, inferenceProxy: ipx, editionGates: editionGates,
		knowledgeStatus:   ci.knowledgeStatus,
		sourcescopeWiring: ssWired,
		pinVerifier:       gatewayPinVerifier(pinVerifier),
		identityConsole:   identityConsole,
		reportingSet:      reports,
		gitpublish:        gpub,
		deferredSecrets:   &deferredSecretWiring{content: pendingContent, knowledge: knowledgeWired.sourceRegistry(), notify: notifyDispatcher, claude: claudeThreads}}, nil
}

// External-PDP configuration errors (CP1). Each is FIXED: it names the operator
// setting and the error CLASS and never carries the supplied path, policy source,
// URL, bearer token or engine string, nor the wrapped constructor/OS error — a
// composition-root error travels to an operator console, a log and a support bundle.
// The caller reports the returned error, so the loader does not log a second copy.
// recordingModuleFor builds the privileged-session recorder of this build (newRecordingModule); the boot
// test hands the engine a recorder of its own here.
var recordingModuleFor = newRecordingModule

var (
	errPDPCedarFileUnreadable = errors.New("OLIVARES_PDP_CEDAR_FILE cannot be read: check the configured path and the engine user's read permission; refusing to build the module set instead of silently dropping the configured external PDP")
	errPDPCedarPolicyInvalid  = errors.New("OLIVARES_PDP_CEDAR_FILE is not a valid Cedar policy: fix the policy source; refusing to build the module set instead of silently dropping the configured external PDP")
	errPDPOPASettingsInvalid  = errors.New("OLIVARES_PDP_OPA_URL and OLIVARES_PDP_OPA_PATH must both be non-empty after normalization (the decision path has no default): refusing to build the module set instead of silently dropping the configured external PDP")
	errPDPOPANotInBuild       = errors.New("OLIVARES_PDP_ENGINE selects Open Policy Agent, an Olivares AI Business capability this build does not carry: run the Olivares AI Business edition, or set the engine to cedar or none: " + pricingURL)
	errPDPEngineUnsupported   = errors.New("OLIVARES_PDP_ENGINE is not a supported external policy engine (want cedar, opa, none, or unset): refusing to build the module set instead of silently dropping the configured external PDP")
)

// pdpEngineSelector is the trimmed OLIVARES_PDP_ENGINE, or "" when it is unset, blank or
// a case-insensitive "none": the native ABAC engine alone, valid in every edition.
func pdpEngineSelector(getenv func(string) string) string {
	engine := strings.TrimSpace(getenv("OLIVARES_PDP_ENGINE"))
	if strings.EqualFold(engine, "none") {
		return ""
	}
	return engine
}

// businessProtectionKeys are the operator inputs of the Business protections whose seams a
// Community binary does not link (edition_ports.go). Set, each one would be dropped in
// silence: nothing reads it. switchKey marks the two the Business readers parse with
// strconv.ParseBool, where only true turns the protection on.
var businessProtectionKeys = []struct {
	env       string
	switchKey bool
}{
	{"OLIVARES_APPROVAL_ESCALATION_CONFIG", false},
	{"OLIVARES_SERVERTOOL_EGRESS_CONFIG", false},
	{"OLIVARES_CONTENT_FIREWALL_CONFIG", false},
	{"OLIVARES_HOOK_FIREWALL_CONFIG", false},
	{"OLIVARES_THREATINTEL_CONFIG", false},
	{"OLIVARES_INCIDENTLOOP_CONFIG", false},
	{"OLIVARES_RETENTION_GOVERNOR_CONFIG", false},
	{"OLIVARES_AUDIT_LEGALHOLD_RECONCILE", true},
	{"OLIVARES_RTBF_DEPTH_CONFIG", false},
	{"OLIVARES_COMPUTER_USE_CONFIG", false},
	{"OLIVARES_TOOL_PIN_CONFIG", false},
	{"OLIVARES_RENDER_INSPECTOR_CONFIG", false},
	{"OLIVARES_ELICITATION_MEDIATOR_CONFIG", false},
	{"OLIVARES_CAEP_TRANSMITTER_CONFIG", false},
	{"OLIVARES_CIRCUIT_BREAKER_CONFIG", true},
	{"OLIVARES_NIS2INCIDENT_CONFIG", false},
	{"OLIVARES_REPORTING_CONFIG", false},
	{"OLIVARES_PII_TOKENS_CONFIG", false},
	{"OLIVARES_CREDENTIAL_MINTER_CONFIG", false},
	{"OLIVARES_ONBOARDING_CONFIG", false},
	{"OLIVARES_PQC_POSTURE_CONFIG", false},
	{"OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN", false},
	{"OLIVARES_SESSIONS_AGENT_LINK_LISTEN", false},
	{"OLIVARES_SIEM_FORWARD_INTERVAL", false},
	{"OLIVARES_ORCH_CADENCE_INTERVAL", false},
	{"OLIVARES_ORCH_WORKFLOW_INTERVAL", false},
	{"OLIVARES_ORCH_WORKFLOW_MAX", false},
	{"OLIVARES_ORCH_WORKFLOW_STEPS_MAX", false},
}

// refuseBusinessActivationInCommunity checks the current node file both at boot
// and after reconciliation, before any listener starts. Its refusal names every Business
// capability that is on, where each comes from (the environment, an operator's add-on in
// the activation manifest, or an add-on the license turned on by itself) and the exact
// command that turns each off.
func refuseBusinessActivationInCommunity(dataDir string) error {
	if thisEdition.name != "community" {
		return nil
	}
	getenv, manifestErr := environmentWithActivationManifest(dataDir)
	if err := refuseUnreadableActivationManifestInCommunity(manifestErr); err != nil {
		return err
	}
	var manifest *ActivationManifest
	dir := activationManifestDir(dataDir)
	if dir != "" {
		manifest, _ = LoadActivationManifest(dir)
	}
	return businessActivationRefusal(getenv, envconfig.Get, manifest, dir)
}

// businessActivationRefusal is the Community serving boot's refusal of the Business capabilities
// getenv turns on, or nil. processEnv is the process environment alone, so a key set there is
// told apart from one the manifest m (in dataDir) supplies.
func businessActivationRefusal(getenv, processEnv func(string) string, m *ActivationManifest, dataDir string) error {
	var fromEnv, envKeys, operatorKeys, licenseKeys, operatorAddons, licenseAddons []string
	var pdpOn bool
	on := func(key string, switchKey bool) bool {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return false
		}
		if v, _ := strconv.ParseBool(raw); switchKey && !v {
			return false
		}
		return true
	}
	place := func(key string) {
		if strings.TrimSpace(processEnv(key)) != "" || m == nil {
			fromEnv = append(fromEnv, key)
			return
		}
		for _, e := range m.Entries {
			if e.Env != key || !e.overlaid() {
				continue
			}
			addon := e.Addon
			if addon == "" {
				addon = key
			}
			if e.fromLicense() {
				licenseKeys = append(licenseKeys, key)
				if !slices.Contains(licenseAddons, addon) {
					licenseAddons = append(licenseAddons, addon)
				}
			} else {
				operatorKeys = append(operatorKeys, key)
				if !slices.Contains(operatorAddons, addon) {
					operatorAddons = append(operatorAddons, addon)
				}
			}
			return
		}
		fromEnv = append(fromEnv, key)
	}
	if pdpEngineSelector(getenv) != "" {
		pdpOn = true
		place("OLIVARES_PDP_ENGINE")
	}
	for _, k := range businessProtectionKeys {
		if on(k.env, k.switchKey) {
			place(k.env)
		}
	}
	if len(fromEnv)+len(operatorKeys)+len(licenseKeys) == 0 {
		return nil
	}
	envKeys = fromEnv
	all := slices.Concat(envKeys, operatorKeys, licenseKeys)
	var b strings.Builder
	if len(all) == 1 {
		fmt.Fprintf(&b, "%s configures an Olivares AI Business capability, which this Community binary does not enforce, so it does not start. ", all[0])
	} else {
		fmt.Fprintf(&b, "%s configure Olivares AI Business capabilities, which this Community binary does not enforce, so it does not start. ", strings.Join(all, ", "))
	}
	if pdpOn {
		b.WriteString("OLIVARES_PDP_ENGINE selects an external policy engine (a Cedar file or Open Policy Agent); setting it to none uses the native engine alone. ")
	}
	if len(licenseAddons) > 0 {
		fmt.Fprintf(&b, "The Olivares AI Business license on this server turned on %s by itself: finish the switch to Olivares AI Business (`sudo olivares activate`), "+
			"or release the license (`sudo olivares deactivate`, or `sudo olivares license uninstall` for a license installed from a file), "+
			"which turns them off. ", strings.Join(licenseAddons, ", "))
	}
	if len(operatorAddons) > 0 {
		fmt.Fprintf(&b, "An operator turned on %s in the activation manifest %s and the deployment settings record it is copied from: run the Olivares AI Business edition, or turn them off with %s (this binary runs it, with no license, while the engine is stopped). ",
			strings.Join(operatorAddons, ", "), ActivationManifestPath(dataDir), enterpriseDisableCommand(operatorAddons, dataDir))
	}
	if len(envKeys) > 0 {
		where := "the environment"
		if packageEnvFileExists() {
			where = "the environment and " + packageEnvFilePath
		}
		fmt.Fprintf(&b, "%s %s set in %s: run the Olivares AI Business edition, or remove %s from %s. ",
			strings.Join(envKeys, ", "), map[bool]string{true: "is", false: "are"}[len(envKeys) == 1], where,
			map[bool]string{true: "it", false: "them"}[len(envKeys) == 1], where)
	}
	b.WriteString(pricingURL)
	return exitcode.New(exitcode.Edition, errors.New(b.String()))
}

// environmentWithActivationManifest is osGetenv as it will read after boot loads the
// activation manifest (initActivationManifest), but available before: the process
// environment first, then the active entries of the manifest in dataDir, read-only. A
// Business add-on turned on with `olivares enterprise enable` lives only in that
// manifest, so the downgrade check cannot wait for the overlay. A missing manifest is
// "nothing activated", as in boot; a manifest that exists and cannot be read is returned
// as the error, naming the file and its cause, with nothing overlaid, so the caller decides.
// An empty dataDir resolves as checkCMEKInstall does.
func environmentWithActivationManifest(dataDir string) (func(string) string, error) {
	overlay := map[string]string{}
	var loadErr error
	if dir := activationManifestDir(dataDir); dir != "" {
		manifest, err := LoadActivationManifest(dir)
		if err != nil {
			loadErr = err
			// A read error is an *fs.PathError and already names the file; a parse error does not.
			if !errors.As(err, new(*fs.PathError)) {
				loadErr = fmt.Errorf("activation manifest %s: %w", ActivationManifestPath(dir), err)
			}
		} else {
			overlay = manifest.activeOverlay()
		}
	}
	reader := envconfig.Reader{Fallback: func(key string) string { return overlay[key] }}
	return reader.Get, loadErr
}

// activationManifestDir is the data directory whose activation manifest boot reads: dataDir,
// or the default one when it is empty ("" when neither resolves).
func activationManifestDir(dataDir string) string {
	if dataDir != "" {
		return dataDir
	}
	if resolved, err := defaultDataDir(); err == nil {
		return resolved
	}
	return ""
}

// refuseUnreadableActivationManifestInCommunity refuses a Community serve over a manifest that
// exists but cannot be read or parsed: loadErr is environmentWithActivationManifest's error,
// which already names the manifest and carries the cause. Community cannot tell which
// Business capabilities the manifest activates, so serving would drop them in silence. A
// missing manifest is nothing activated, as in boot, and is not refused. A Business build
// ignores loadErr, as boot does.
func refuseUnreadableActivationManifestInCommunity(loadErr error) error {
	if loadErr == nil || thisEdition.name != "community" {
		return nil
	}
	return exitcode.New(exitcode.Edition, fmt.Errorf("%w: Community cannot tell which Olivares AI Business capabilities this manifest activates, so it refuses to serve: repair the file, or remove it once you know it activates nothing you need", loadErr))
}

// refuseBusinessProtectionsInCommunity makes a configured Business protection refuse the
// serving boot of a Community binary, as refuseExternalPDPInCommunity does for the policy
// engine, instead of ignoring the key: the operator would believe the protection is in
// force. The message names the key, never its value. A blank key, or a switch that is not
// true, protects nothing in either edition and is not refused. Business builds are unchanged.
// It reads getenv alone; the serving boot uses businessActivationRefusal, which also says
// where each key comes from.
func refuseBusinessProtectionsInCommunity(getenv func(string) string) error {
	if thisEdition.name != "community" {
		return nil
	}
	for _, k := range businessProtectionKeys {
		raw := strings.TrimSpace(getenv(k.env))
		if raw == "" {
			continue
		}
		if on, _ := strconv.ParseBool(raw); k.switchKey && !on {
			continue
		}
		return exitcode.New(exitcode.Edition, fmt.Errorf("%s configures an Olivares AI Business capability, which this Community binary does not enforce: "+
			"run the Olivares AI Business edition, or remove %s from the environment: %s", k.env, k.env, pricingURL))
	}
	return nil
}

// loadGovernanceOptions assembles every governance.Option from the environment: the
// optional external PDP (Cedar/OPA deny-overlay), the operator's fallback groups for
// unanswered approvals (Business) AND the offline-staleness bound,
// which are independent — the staleness bound governs the ALWAYS-present
// scoped-grant engine, not the external PDP, so it must not be gated behind
// OLIVARES_PDP_ENGINE. The PDP is validated FIRST, so a deployment that gets both
// wrong is told about the policy engine first — a fixed precedence, not an accident of
// evaluation order.
func loadGovernanceOptions(getenv func(string) string, log *slog.Logger) ([]governance.Option, error) {
	opts, err := loadGovernancePDP(getenv, log)
	if err != nil {
		return nil, err
	}
	if raw := strings.TrimSpace(getenv("OLIVARES_POLICY_MAX_STALENESS")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("OLIVARES_POLICY_MAX_STALENESS=%q must be a positive Go duration; refusing to start instead of silently disabling offline-staleness enforcement", raw)
		}
		opts = append(opts, governance.WithOfflinePolicyStaleness(d))
		log.Info("governance: offline-staleness enforcement enabled — positive scoped grants expire deny-closed past the bound (forbid/deny stay enforced)", "policy_max_staleness", d.String())
	}
	routes, err := approvalEscalationOptions(getenv, log)
	if err != nil {
		return nil, err
	}
	return append(opts, routes...), nil
}

// loadGovernancePDP builds the IDN-09 external policy engine from the environment.
// OLIVARES_PDP_ENGINE selects cedar|opa; unset, blank or a case-insensitive "none"
// leaves the native ABAC engine alone. Cedar reads its policy from
// OLIVARES_PDP_CEDAR_FILE (unset, or a readable empty file, is the valid empty overlay
// — the evaluator's implicit base permit restricts nothing); OPA reads
// OLIVARES_PDP_OPA_URL / _OPA_PATH / _OPA_TOKEN, where the decision path has no
// default and the token is optional.
//
// CP1: an EXPLICIT engine whose configuration is invalid is a construction ERROR.
// Until R38 it was logged and converted to nil options, and a nil option disappears
// into composition: the native ABAC engine and RBAC still governed, but the authority
// the operator had configured was gone with no error left for any caller to
// propagate. The error now stops buildModules, so EVERY command that constructs the
// module set fails — serve/boot, `openapi --beta`, `migrate manifest`, `migrate
// apply`, support-bundle schema collection and directory-writer activation. The
// operator corrects the setting or selects "none" explicitly; see
// docs/design/configured-pdp-startup.md. Valid none/empty-Cedar/Cedar/OPA
// configurations keep their prior construction and evaluation behavior, and
// construction still issues no OPA request and no reachability probe.
func loadGovernancePDP(getenv func(string) string, log *slog.Logger) ([]governance.Option, error) {
	engine := pdpEngineSelector(getenv)
	if engine == "" {
		return nil, nil
	}
	// Normalized once: cfg.Engine is what the factory switches on, and past the switch
	// below it can only be a SUPPORTED selector — so it is also the only engine value
	// safe to log, never the operator's raw string.
	cfg := governance.PDPConfig{Engine: governance.PDPEngine(strings.ToLower(engine)), Logger: log}
	// invalid is the error class for THIS engine's construction failure, chosen before
	// the constructor runs so the mapping never depends on parsing its message.
	var invalid error
	switch cfg.Engine {
	case governance.PDPCedar:
		invalid = errPDPCedarPolicyInvalid
		if file := strings.TrimSpace(getenv("OLIVARES_PDP_CEDAR_FILE")); file != "" {
			b, err := os.ReadFile(file) //nolint:gosec // operator-provided policy path
			if err != nil {
				return nil, errPDPCedarFileUnreadable
			}
			cfg.CedarPolicy = string(b)
		}
	case governance.PDPOPA:
		if !governance.OPAAdapterInBuild() {
			// The Open Policy Agent adapter (Olivares AI Business) is not in this
			// build: the Community export withholds it. A Community build refuses to serve with an
			// external engine before this (refuseExternalPDPInCommunity), and its offline commands
			// enforce no policy, so they run with the native engine alone and say so: a restore
			// never waits on this setting. Any other edition is refused, never left native-only.
			if thisEdition.name == "community" {
				log.Warn("governance: OLIVARES_PDP_ENGINE selects Open Policy Agent, which this build does not carry (Olivares AI Business); this offline command enforces no policy and runs with the native engine alone", "pricing", pricingURL)
				return nil, nil
			}
			return nil, errPDPOPANotInBuild
		}
		invalid = errPDPOPASettingsInvalid
		cfg.OPABaseURL = getenv("OLIVARES_PDP_OPA_URL")
		cfg.OPADecisionPath = getenv("OLIVARES_PDP_OPA_PATH")
		cfg.OPAToken = getenv("OLIVARES_PDP_OPA_TOKEN")
	default:
		// Rejected here rather than by the factory: the class is then unambiguous and
		// the returned error cannot echo the selector the operator supplied.
		return nil, errPDPEngineUnsupported
	}
	// The constructors' own errors quote the policy source, path or URL they were
	// given, so they are the INPUT to the classification above and never the value
	// returned. A nil evaluator with a nil error cannot happen for a supported engine,
	// but it is treated as invalid configuration too: the one thing an explicit engine
	// must never produce is a silent native-only module set.
	pdp, err := governance.NewExternalPDP(cfg)
	if err != nil || pdp == nil {
		return nil, invalid
	}
	log.Info("pdp: external policy engine enabled", "engine", string(cfg.Engine))
	return []governance.Option{governance.WithExternalPDP(pdp)}, nil
}
