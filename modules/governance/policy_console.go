// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"log/slog"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

// PolicyConsole is the B authoring backend the Claude Code policy console
// already calls at /v1/m/claude-policy/{surface}/{validate,dry-run,publish,versions}.
// It is a route-only console module (it owns no store entities — it reads/writes the
// governance module's append-only policy_revision table via the shared Scope) so it
// can mount the hyphenated REST namespace the web declared. It imports the Apache
// connectors (managedsettings, claude) — the legal arrow module→connector — to reuse
// the VERIFIED render/drift/validation logic; it never re-implements it.
//
// The console is Olivares AI Engineer: validate, dry-run, apply on this server and the revision
// history. Publishing to the organization's workstations, the signed pull, the attested check-in
// and the drift view are Business. This file is the console's
// shell, kept in every build so the composition root, the registry and the licensed overlay
// construct it alike; its routes and validators are claudepolicy.go's, which the Community
// export withholds.
//
// POSTURE (docs/SECURITY-HARDENING.md): authoring is EMISSION of policy, not autonomous enforcement.
// validate/dry-run are no-effect reads (read tier). publish is a privileged,
// CONFIRMED, AUDITED mutation (admin tier) that persists an immutable revision and
// hands distribution to the seam — it NEVER writes host files. Deny-closed: an
// invalid document, an inline credential, or any persist/audit error does NOT publish.
//
// Closed the truth loop behind both seams (the Business overlay): publish
// hands the rendered bytes to the PolicyArtifactDistributor (signed artifact in
// the plane + agent PULL with attestation — the decided v1 mechanism; deny-closed
// on any failure), agents check in their OBSERVED config, and drift is computed
// with the verified connector logic and recorded as REAL findings.
type PolicyConsole struct {
	// routelessPolicyConsole mounts no route; claudepolicy.go declares PolicyConsole's own
	// APIRoutes, which shadows it where the build carries that file (see routelessPolicyConsole).
	routelessPolicyConsole //nolint:unused // the routes where claudepolicy.go is withheld (the Community export)

	log         *slog.Logger
	data        api.ModuleData
	host        sdk.Host
	clock       model.Clock
	distributor ManagedDistributor
	observed    ObservedConfigProvider
	instruct    InstructionsSource

	// The apply route (claudepolicy_apply.go, Olivares AI Engineer) reads these two.
	inlineSecret func(document []byte) bool
	readFile     func(path string) ([]byte, error)
}

// Compile-time proof PolicyConsole satisfies the SDK + API seams.
var (
	_ sdk.Module       = (*PolicyConsole)(nil)
	_ api.Module       = (*PolicyConsole)(nil)
	_ api.DataConsumer = (*PolicyConsole)(nil)
)

// PolicyConsoleNamespace mounts the console at /v1/m/claude-policy/.
const PolicyConsoleNamespace = "claude-policy"

// ManagedDistributor is the distribution seam. publish hands the rendered policy
// to it; the MATERIAL per-host write is deploy/VII, NEVER this authoring path. nil ⇒
// distribution is honestly "declared, not actuated" (the revision is still published).
type ManagedDistributor interface {
	// Distribute enqueues a published revision for distribution behind the seam. It
	// returns an error only on a genuine enqueue failure (which does NOT roll back the
	// already-persisted revision; the response reports the distribution status).
	Distribute(ctx context.Context, tenant model.TenantID, surface, scope string, revision int64, rendered []byte) error
}

// ObservedConfig is one OBSERVED (live host) configuration for a surface: the
// raw document a scope (host id / org-distribution name) reports, as recorded by
// the attested check-in (the Business overlay).
type ObservedConfig struct {
	Scope      string
	Content    []byte
	ObservedAt string // store timestamp of the observation (informational)
}

// ObservedConfigProvider returns every OBSERVED host configuration for a surface
// (one entry per scope) so publish/dry-run can run the PERMITTED-policy-vs-
// OBSERVED-config drift check fleet-wide. nil provider or an empty slice ⇒ no
// observation is available (honest: drift is not computed, the response says so);
// an error ⇒ the source could not answer (reported as such) — NEVER a fabricated
// "no drift / compliant".
type ObservedConfigProvider interface {
	Observed(ctx context.Context, tenant model.TenantID, surface string) ([]ObservedConfig, error)
}

// InstructionsSource renders the instructions a department carries: the document of the
// managed-instructions@<department> surface. It is the composition root's, over the same
// source a session of the department is given, so a workstation file and a session cannot
// differ. "" means the department carries none; an error is a refusal, never an empty
// department.
type InstructionsSource interface {
	Instructions(ctx context.Context, tenant model.TenantID, department string) (string, error)
}

// PolicyConsoleOption configures a PolicyConsole.
type PolicyConsoleOption func(*PolicyConsole)

// WithInstructionsSource wires the source a per-department instructions document is rendered
// from. Without it such a surface authors only the document typed in the request.
func WithInstructionsSource(s InstructionsSource) PolicyConsoleOption {
	return func(c *PolicyConsole) { c.instruct = s }
}

// WithManagedDistributor wires the distribution seam.
func WithManagedDistributor(d ManagedDistributor) PolicyConsoleOption {
	return func(c *PolicyConsole) { c.distributor = d }
}

// WithObservedConfig wires the OBSERVED-config provider for publish-time drift.
func WithObservedConfig(o ObservedConfigProvider) PolicyConsoleOption {
	return func(c *PolicyConsole) { c.observed = o }
}

// WithInlineSecretCheck wires the check for a credential written out in a document. apply keeps the
// document as an immutable revision and hands it over for a world-readable file, so without the
// check it refuses every document.
func WithInlineSecretCheck(check func(document []byte) bool) PolicyConsoleOption {
	return func(c *PolicyConsole) { c.inlineSecret = check }
}

// WithPolicyFileReader replaces how the console reads this server's own policy files, which it
// only ever reads (tests use files that are not the host's).
func WithPolicyFileReader(read func(path string) ([]byte, error)) PolicyConsoleOption {
	return func(c *PolicyConsole) { c.readFile = read }
}

// WithPolicyConsoleClock overrides the clock (tests inject a deterministic clock).
func WithPolicyConsoleClock(clk model.Clock) PolicyConsoleOption {
	return func(c *PolicyConsole) { c.clock = clk }
}

// NewPolicyConsole constructs the managed-* authoring console.
func NewPolicyConsole(opts ...PolicyConsoleOption) *PolicyConsole {
	c := &PolicyConsole{clock: model.SystemClock{}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Descriptor / lifecycle (sdk.Module).
func (c *PolicyConsole) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name: "olivares.claude-policy", Version: "0.1.0", APIVersion: sdk.APIVersion,
		Type: sdk.TypeModule, Title: "Managed-policy authoring",
		Description: "Versioned validate/dry-run/publish authoring for the managed-* surfaces: the four Claude Code files (managed-settings, hooks, managed-mcp, sandbox) and the managed files of Codex, Grok Build, OpenCode and Gemini CLI, over the same API the console calls.",
	}
}

func (c *PolicyConsole) UseData(d api.ModuleData) { c.data = d }
func (c *PolicyConsole) Init(_ context.Context, host sdk.Host) error {
	c.log = host.Logger()
	// kept for the post-commit finding.reported emission of drift findings
	// (the bus half; persistence is direct — security only bridges ≥High).
	c.host = host
	return nil
}
func (c *PolicyConsole) Start(context.Context) error {
	if c.data == nil && c.log != nil {
		c.log.Warn("claude-policy: started without a data handle; authoring will not persist")
	}
	return nil
}
func (c *PolicyConsole) Stop(context.Context) error { return nil }

// APINamespace mounts under /v1/m/claude-policy/.
func (c *PolicyConsole) APINamespace() string { return PolicyConsoleNamespace }

// Permissions: read gates view/dry-run/validate/versions plus the agent-facing
// artifact pull and the distribution truth view; write gates the distribution
// agent's attested check-in (an editor-tier machine token, never publish rights);
// admin gates publish. The permission namespace is "governance" (the RBAC verbs
// the console mirrors); the engine grants module permissions by VERB tier
// regardless of the route namespace.
func (c *PolicyConsole) Permissions() []auth.Permission {
	return []auth.Permission{permClaudePolicyRead, permClaudePolicyWrite, permClaudePolicyAdmin}
}

// routelessPolicyConsole is the console's routes in a build without claudepolicy.go: none. The
// Community export withholds that file (Olivares AI Engineer), so there the console
// mounts no route, and the route gate answers every call under /v1/m/claude-policy with the edition
// refusal naming Engineer (core/api editionNamespace), as it does for a withheld module's
// placeholder. Where the build carries the file, PolicyConsole's own APIRoutes shadows this one.
type routelessPolicyConsole struct{} //nolint:unused // the routes where claudepolicy.go is withheld (the Community export)

// APIRoutes mounts nothing.
func (routelessPolicyConsole) APIRoutes(api.RouteRegistrar) {} //nolint:unused // the routes where claudepolicy.go is withheld (the Community export)

// validSurface reports whether s is a managed-* authoring surface of the
// revision store's registry: a base surface, or a per-department one.
func validSurface(s string) bool {
	e, _, ok := surfaces.resolve(s)
	return ok && e.family == surfaceFamilyManaged
}

// ManagedSurface reports whether name is a managed-* surface of the claude-policy console: a
// base surface, or a per-department one such as managed-instructions@<department>. The CLI asks
// it so a typo costs a usage error and no request, with the engine's own rule.
func ManagedSurface(name string) bool { return validSurface(name) }

// managedSurfaceBase selects the native file format, retaining the full surface as its audience.
func managedSurfaceBase(surface string) string {
	if e, _, ok := surfaces.resolve(surface); ok {
		return e.name
	}
	return surface
}
