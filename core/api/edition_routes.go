// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/modulespec"
)

// ErrUnclassifiedRoute refuses a registered route until the build declares its edition.
var ErrUnclassifiedRoute = errors.New("the edition of this operation has not been specified")

// EditionRequiredError refuses a route whose capability is placed in a higher edition than the
// running one. Capability is the stable key a client translates (a module namespace or a row
// of placedRoutes); the message names the edition for a person.
type EditionRequiredError struct {
	Edition, Capability, title string
	// next is what a person can do in this edition instead, when there is something: one
	// sentence after the one that names the edition.
	next string
}

func (e *EditionRequiredError) Error() string {
	msg := license.PartOf(e.title, editionNames[e.Edition]) + "."
	if e.next != "" {
		msg += " " + e.next
	}
	return msg
}

// ClientMessage is Error: the sentence names the edition and the capability, which are the
// route's declarations.
func (e *EditionRequiredError) ClientMessage() string { return e.Error() }

var editionNames = map[string]string{
	license.EditionEngineer:   "Engineer",
	license.EditionBusiness:   "Business",
	license.EditionEnterprise: "Enterprise",
}

// placedRoutes places the routes that belong to no module (modules carry their own
// placement in modules.json), and single routes of a module modules.json does not place
// whole (a row here is asked first). Methods lists the verbs placed; the others, reading
// and removing what a person stored, stay open.
var placedRoutes = []struct {
	prefix, methods, edition, capability, title string
}{
	// One OIDC or SAML identity provider. The Community build does not carry single sign-on:
	// it refuses this row's reads and removals too, and the sign-in (ssoRefusal).
	{"/v1/console/sso", "PUT POST", license.EditionBusiness, "sso", "Single sign-on"},
	// The default role of a new person from the organization's identity: it applies
	// only to single sign-on, directories and SCIM, so choosing it is theirs. Reading it is open.
	{"/v1/members/default-role", "PUT", license.EditionBusiness, "sso", "The default role of single sign-on"},
	// What the last sign-in through each identity provider asserted (the claims debug view),
	// under row I4's key: Business licenses already issued carry `sso`. Both reads require Business.
	{"/v1/console/sso/claims", "GET HEAD", license.EditionBusiness, "sso", "The single sign-on claims view"},
	{"/v1/members/sso-claims", "GET HEAD", license.EditionBusiness, "sso", "The single sign-on claims view"},
	// Creating or changing a budget: a stored one keeps being enforced, read
	// and removed in every edition, and the FinOps module's other routes keep their own
	// refusals.
	{"/v1/m/finops/budgets", "POST PUT", license.EditionBusiness, "budgets", "Budget management"},
	// The FOCUS export lists every cost row with the person who spent it (x_Actor): spend
	// per person across the organization. Each person's own spend stays in their sessions.
	{"/v1/m/finops/spend/export", "GET HEAD", license.EditionBusiness, "spend-export", "Spend export"},
	// FinOps spend analysis across teams and projects (docs/editions.md): the views computed
	// from the ledger, every verb. The definitions and records a person stored (cost centers,
	// model rates, outcomes, issued statements) stay readable, exportable and removable in the
	// build that carries them under a lower or lapsed license; the Community build carries no
	// code that reads them and refuses the reads too (RefuseReadsBelow). Stored budgets, alerts,
	// cost ingest and admission stay open in every edition.
	{"/v1/m/finops/spend", "GET HEAD", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/forecast", "GET HEAD", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/recommendations", "GET HEAD", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/analytics", "GET HEAD", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/seats", "GET HEAD POST", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/outcomes", "POST", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/value", "GET HEAD", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/cost-centers", "POST PUT", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/model-rates", "POST PUT", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/comparison", "GET HEAD", license.EditionBusiness, "finops", "FinOps spend analysis"},
	{"/v1/m/finops/statements", "POST", license.EditionBusiness, "finops", "FinOps spend analysis"},
	// Agent groups structure an organization (docs/editions.md); the ones stored keep applying.
	{"/v1/agent-groups", "POST PUT PATCH", license.EditionBusiness, "agent-groups", "Agent group management"},
	// MCP servers the administrator manages for sessions; the tools' own MCP configuration is not here.
	{"/v1/console/mcp-gateway", "PUT POST", license.EditionEngineer, "mcp-gateway", "MCP server management"},
	// Custom Cedar and external OPA use the same authoring routes. Their computed
	// previews, new revisions and selection of a historical revision require Business.
	// The build carrying them still lets the owner read history and disable what is active.
	{"/v1/m/governance/pdp", "POST PUT PATCH", license.EditionBusiness, "ent:custom-rbac", "Custom policy authoring"},
	// The export computes a remote plan and can apply it; there is no stored plan to read below.
	{"/v1/m/governance/agentcore-export", "GET HEAD POST", license.EditionBusiness, "agentcore-export", "AgentCore policy export"},
	// Changing which authority a node inherits is a scoped grant shape. A lower license in
	// this build keeps stored filters readable and removable.
	{"/v1/m/governance/rbac/inheritance-filters", "POST", license.EditionBusiness, "scoped-grants", "Grant inheritance filtering"},
	// Granting a folder to people opens at Engineer; a grant to a department, and every other
	// grant shape, is Business and refused by the grant body itself (modules/governance
	// scopedgrant_create.go). Stored grants keep being enforced, read and revoked.
	{"/v1/m/governance/rbac/grants", "POST", license.EditionEngineer, "folder-grants", "Granting a folder to a person"},
	// The cockpit of many sessions, a person's own sessions in work at once. Each session stays
	// readable in the Sessions list in every
	// edition; this read of all of them at once, with their counts, is Engineer.
	{"/v1/m/sessions/cockpit", "GET HEAD", license.EditionEngineer, "session-cockpit", "The session cockpit"},
	// The usage page and a person's own limits: the totals of the runs
	// across sessions, by model, account, provider or tool. They are computed from the runs
	// and store nothing, so the read itself is placed and closes below Engineer. The tokens
	// and cost of each session stay shown in that session and in the Sessions list in every
	// edition (U1): they are fields of the run reads, which no row here places.
	{"/v1/m/sessions/usage", "GET HEAD", license.EditionEngineer, "usage", "Usage and limit management"},
	// The limits the server sets per person (U3): creating or updating a limit is gated at
	// Engineer; reading (GET/HEAD) and removing (DELETE) stored limits stay open below
	// Engineer via openRoutes so a lapsed license never strands stored limits. A limit for
	// another person is also Business (U5), refused by the handler through its seam.
	{"/v1/m/sessions/usage/limits", "PUT POST", license.EditionEngineer, "usage", "Usage and limit management"},
	// Registering and granting a secret that agents use opens at Engineer, to people; a grant
	// to a group or a department is Business and refused by the grant body itself
	// (modules/governance session_secrets.go). What is stored stays readable and removable,
	// and gives nothing below the edition that authors it.
	{"/v1/m/governance/session-secrets", "PUT", license.EditionEngineer, "session-secrets", "Granting a secret that agents use"},
	// What a person reaches, and through which grant (reach.go). This row is the edition of
	// a person's reach, and the one place it is decided. A group's and a department's are
	// the Business half, which the Business build registers (ReachBusiness). The read is
	// computed from other data, so below its edition it closes and stores nothing.
	{"/v1/console/reach", "GET HEAD", license.EditionEngineer, "reach-read", "Seeing what a person can reach"},
	// Binding an agent to an identity of the inventory opens at Engineer. The
	// inventory's reads and the unbind stay open in every edition; filling it from a directory
	// is Business and keeps the refusal its own route answers (the roster sync).
	{"/v1/m/governance/agents/{agentID}/identity", "POST", license.EditionEngineer, "identity-binding", "Binding an agent to an identity"},
	// The lifecycle of non-human identities: its reads are the capability, as
	// for FinOps spend analysis, so every verb of these routes is placed, except remediating a
	// stored identity (openRoutes).
	{"/v1/m/governance/nhi", "GET HEAD PUT POST", license.EditionBusiness, "nhi-lifecycle", "Non-human identity lifecycle"},
	// Registering a managed agent identity is the joiner of the same lifecycle (M5). Binding an
	// agent to a stored identity under this prefix is Engineer (identity-binding, placed
	// above); unbinding it is every edition's.
	{"/v1/m/governance/agents", "POST", license.EditionBusiness, "nhi-lifecycle", "Non-human identity lifecycle"},
	// The identity posture reads: the workload identity federation
	// graph, keys held in the customer's key service, data residency. The SSO status read of
	// the same module is not placed.
	{"/v1/m/identity/wif", "GET HEAD", license.EditionBusiness, "workload-identity", "Workload identity federation"},
	{"/v1/m/identity/external-keys", "GET HEAD", license.EditionBusiness, "external-keys", "Keys held in your key service"},
	{"/v1/m/identity/residency", "GET HEAD", license.EditionBusiness, "residency", "Data residency"},
	// Session templates: creating and changing them is Engineer. What was stored
	// stays readable and removable in the build that carries templates under a lower or lapsed
	// license; the Community build does not carry that code and refuses the reads too
	// (modules/sessions edition_templates_noenterprise.go).
	{"/v1/m/sessions/templates", "POST PUT PATCH", license.EditionEngineer, "session-templates", "Session template management"},
	// Work items, their decisions and leases: creating and changing them is
	// Engineer. What a person stored stays readable and removable in the build that carries
	// work items under a lower or lapsed license; the Community build does not carry that code
	// and refuses the reads too (RefuseReadsBelow).
	{"/v1/m/sessions/work-items", "POST PUT PATCH", license.EditionEngineer, "work-items", "Work item management"},
	{"/v1/m/sessions/leases", "POST PUT PATCH", license.EditionEngineer, "work-items", "Work item management"},
	{"/v1/m/sessions/decisions", "POST PUT PATCH", license.EditionEngineer, "work-items", "Work item management"},
	{"/v1/m/sessions/work-events", "POST PUT PATCH", license.EditionEngineer, "work-items", "Work item management"},
	// The work stream is a read of the same family: placed so it stays described as one.
	{"/v1/m/sessions/work-stream", "POST PUT PATCH", license.EditionEngineer, "work-items", "Work item management"},
	// Channels, the inbox, handoffs, decision requests and protocol bindings:
	// sending, answering and changing them is Engineer; what is stored stays readable.
	{"/v1/m/sessions/channels", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	{"/v1/m/sessions/inbox", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	{"/v1/m/sessions/messages", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	{"/v1/m/sessions/deliveries", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	{"/v1/m/sessions/handoffs", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	{"/v1/m/sessions/decision-requests", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	{"/v1/m/sessions/protocol-binding-specs", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	{"/v1/m/sessions/protocol-bindings", "POST PUT PATCH", license.EditionEngineer, "channels", "Messaging between agents and people"},
	// Recurring session schedules sit in Engineer alongside channels (K3): creating,
	// editing, resuming and running now require Engineer; reading, deleting and pausing
	// stored schedules stay open below Engineer (Rule 2.5).
	{"/v1/m/sessions/schedules", "POST PUT PATCH", license.EditionEngineer, "channels", "Recurring session scheduling"},
	// Bidirectional thread bridges sit in Engineer alongside channels (K3 + R18/R19):
	// creating, editing and resuming require Engineer; reading, deleting and pausing
	// stored bridges stay open below Engineer (Rule 2.5).
	{"/v1/m/sessions/bridges", "POST PUT PATCH", license.EditionEngineer, "channels", "Bidirectional thread bridging"},
	// Routine policies: authoring and changing one is Engineer; stored ones stay
	// readable and removable.
	{"/v1/m/governance/routine-policies", "POST PUT PATCH", license.EditionEngineer, "routine-policies", "Routine policy management"},
	// Network folders (NFS, SMB): registering or changing a network folder is Engineer;
	// stored folders stay readable and removable below Engineer per Rule 2.5.
	{"/v1/m/sessions/network-folders", "POST PUT PATCH", license.EditionEngineer, "network-folders", "Network folder mounting"},
}

// sharedProviderCreate places one exact route, not a prefix: creating a shared provider
// account. The routes below it (a person's own account, its sign-in) stay open, so it is
// not a row of placedRoutes.
var sharedProviderCreate = struct {
	method, pattern, edition, capability, title string
}{http.MethodPost, "/v1/m/sessions/provider-accounts", license.EditionEngineer, "shared_providers", "Shared providers"}

// storedRemovalPosts are exact operations supplied by the build that carries their store.
var storedRemovalPosts []string

// openRoutes are routes of a placed module or of a placedRoutes prefix that every edition
// serves, because they are placed in every edition. The gate asks them before either
// placement. The proof of origin of the running binary, is read under the namespace of
// the observability module, which is Engineer (V12); its code is modules/attestation, which
// every edition carries, mounted there by the observability module in the licensed build and
// by its stand-in in the Community build (cmd/olivares/observability_standin_noenterprise.go).
// Rotating, offboarding and finalizing the
// offboarding of a stored non-human identity stay open without a license in the licensed build
// (M7), under the Business lifecycle (M5); the Community build holds no such identity and its
// handlers answer 501. The masked references to provider keys are listed under the Engineer
// models module, and they stay in every edition (registering one stays Engineer).
// The list must stay served from a package the Community binary carries if the models module
// ever leaves it.
var openRoutes = []struct{ prefix, methods string }{
	// An authorized approver may close a stored access request after downgrade. The
	// handler checks the stored operation before letting an ordinary posture decision through.
	{"/v1/m/sourcescope/posture-requests/{id}/reject", "POST"},
	// A second person may complete a stored removal after downgrade. The handler keeps
	// the module's edition for every other approval.
	{"/v1/m/sourcescope/posture-requests/{id}/approve", "POST"},
	{"/v1/m/observability/attestation", "GET HEAD"},
	{"/v1/m/observability/supply-chain", "GET HEAD"},
	{"/v1/m/models/keys", "GET"},
	{"/v1/m/governance/nhi/{ref}/rotate", "POST"},
	{"/v1/m/governance/nhi/{ref}/offboard", "POST"}, // and its /finalize, by prefix
	// Rejecting a stored request for a catalog instance retires it and provisions nothing, so its
	// permission holder keeps it under a lower or lapsed license. The same
	// route approves and activates: the catalog asks the edition for those two before it reads
	// or writes the instance.
	{"/v1/m/catalog/instances/{id}/transition", "POST"},
	// Stored per-person spend limits remain readable and removable under a lapsed or lower
	// license (U3), while creating or updating them stays Engineer above and the computed
	// usage page (/v1/m/sessions/usage) stays closed below Engineer.
	{"/v1/m/sessions/usage/limits", "GET HEAD DELETE"},
}

// handlerPlacedWrites are writes of a placed module whose body decides whether they are
// the module's paid act or the retirement of what is stored: the gate
// lets them through and the handler refuses the paid branch with the module's own placement
// (ModuleContext.CheckRouteEdition) before anything is written. Unlike openRoutes they do
// not let a module be selected below its edition: they only reach what is already stored.
//   - Pausing or retiring a health check stops its sweep; creating, reactivating or
//     changing its cadence, grace or SLA is V11 (modules/health checks.go).
//   - Turning off a stored inline-enforcement policy returns it to detective mode;
//     creating one, enabling it or changing its threshold is R4 (modules/security
//     guardrail.go).
var handlerPlacedWrites = []struct{ prefix, methods string }{
	{"/v1/m/health/checks/{id}", "PUT"},
	{"/v1/m/security/enforcement", "PUT"},
	// Pausing a stored recurring session schedule stops recurring execution and stays
	// open below Engineer (Rule 2.5).
	{"/v1/m/sessions/schedules/{id}/pause", "POST"},
	// Pausing a stored external thread bridge halts inbound delivery and stays open
	// below Engineer (Rule 2.5).
	{"/v1/m/sessions/bridges/{id}/pause", "POST"},
}

// computedReads are reads of a placed module that keeps what a person stored readable below its
// edition (reads_below) but that compute a view from other data and store nothing: below the
// module's edition they close with the module's own refusal, as the access map
// and the usage page do. What the module stored stays readable and removable.
//   - The native skills a host already has (a scan of the tools' homes) and the skills this binary
//     embeds are views of the skill catalog (R8); its packs, the selection a target resolves to
//     and its assignments are what a person stored.
var computedReads = []struct{ prefix, methods string }{
	{"/v1/m/skills/detected", "GET HEAD"},
	{"/v1/m/skills/builtins", "GET HEAD"},
}

// isComputedRead reports whether (method, pattern) is covered by computedReads.
func isComputedRead(method, pattern string) bool {
	for _, r := range computedReads {
		if routeRowCovers(r.prefix, r.methods, method, pattern) {
			return true
		}
	}
	return false
}

// communityUndescribed are operations unavailable in the Community build. These include
// refusal stubs and stored reads that only the carrying build serves after a downgrade.
// The gate does not read this table. The Community API documents leave these routes out
// (CommunityPublishes), and the licensed build serves them as before.
//   - A stored non-human identity exists only in the licensed build, which keeps remediating
//     one open without a license.
//   - A catalog instance request exists only in the build that carries the catalog (R29),
//     which keeps rejecting one open without a license.
//   - Connections (X8), break-glass (R22), shared vaults (X7), tool version rings (FL4) and the
//     directory roster sync (which keeps its 501 business_required in Community) are Business
//     capabilities of the licensed build. The Community build answers each route
//     501 business_required, or 403 edition_required naming Business for the two routes that
//     grant a connection to a person or a group.
//   - Sharing a session with named guests and a folder by link (K4) is a Business capability
//     of the licensed build: the Community build answers each of its routes 403
//     edition_required naming Business (SessionSharingEditionRequired), and its documents
//     describe none of them.
//   - A work item's session attachments (K2) exist only in the licensed build: a Community
//     binary has no reader or writer of them.
//   - Single sign-on (I4) is not carried by the Community build: reading and removing a stored
//     configuration answer 403 edition_required naming Business there (ssoRefusal).
//   - Nor is how an administrator makes the console look (V16, V17): each of its routes answers
//     403 edition_required naming Engineer or Business there (console_appearance.go).
//   - The inbound SCIM 2.0 server (I7) and the CAEP receiver (I6) are Business protocol
//     surfaces outside /v1/m that no gate row places: the Community build mounts every route
//     behind the same admission and answers 501 naming Business (handlers_scim_noenterprise.go,
//     handlers_identity_noenterprise.go). No API document describes them in any build.
var communityUndescribed = []struct{ prefix, methods string }{
	{"/v1/m/governance/nhi/{ref}/rotate", "POST"},
	{"/v1/m/governance/nhi/{ref}/offboard", "POST"}, // and its /finalize, by prefix
	{"/v1/m/sessions/connections", "GET PUT DELETE POST"},
	{"/v1/m/governance/breakglass", "GET POST"},
	{"/v1/m/governance/vaults", "GET POST PUT DELETE"},
	{"/v1/m/sessions/tool-rings", "GET PUT POST"},
	{"/v1/m/governance/roster/sync", "POST"},
	// Session templates keep their stored data in the licensed build.
	{"/v1/m/sessions/templates", "GET HEAD DELETE"},
	// Work items and channels keep their stored data in the licensed build (K2 and K3).
	{"/v1/m/sessions/work-items", "GET HEAD DELETE"},
	{"/v1/m/sessions/leases", "GET HEAD DELETE"},
	{"/v1/m/sessions/decisions", "GET HEAD DELETE"},
	{"/v1/m/sessions/work-events", "GET HEAD DELETE"},
	{"/v1/m/sessions/work-stream", "GET HEAD DELETE"},
	{"/v1/m/sessions/channels", "GET HEAD DELETE"},
	{"/v1/m/sessions/inbox", "GET HEAD DELETE"},
	{"/v1/m/sessions/messages", "GET HEAD DELETE"},
	{"/v1/m/sessions/deliveries", "GET HEAD DELETE"},
	{"/v1/m/sessions/handoffs", "GET HEAD DELETE"},
	{"/v1/m/sessions/decision-requests", "GET HEAD DELETE"},
	{"/v1/m/sessions/protocol-binding-specs", "GET HEAD DELETE"},
	{"/v1/m/sessions/protocol-bindings", "GET HEAD DELETE"},
	{"/v1/m/sessions/schedules", "GET HEAD DELETE"},
	{"/v1/m/sessions/bridges", "GET HEAD DELETE"},
	{"/v1/m/governance/routine-policies", "GET HEAD DELETE"},
	// So do FinOps' cost centers, model rates, outcomes and issued statements (U4b, U5).
	{"/v1/m/finops/cost-centers", "GET HEAD DELETE"},
	{"/v1/m/finops/model-rates", "GET HEAD DELETE"},
	{"/v1/m/finops/outcomes", "GET HEAD"},
	{"/v1/m/finops/statements", "GET HEAD"},
	// Custom policies and inheritance filters keep their stored data in the licensed build.
	{"/v1/m/governance/pdp", "GET HEAD DELETE"},
	{"/v1/m/governance/rbac/inheritance-filters", "GET HEAD DELETE"},
	{"/v1/m/sourcescope/posture-requests/{id}/reject", "POST"},
	{"/v1/m/sourcescope/posture-requests/{id}/approve", "POST"},
	{"/v1/m/consoleviews/access-requests", "GET HEAD POST"},
	{"/v1/m/sessions/runs/{ref}/shares", "GET POST"}, // and its revoke and decision, by prefix
	{"/v1/m/sessions/shares", "GET POST"},
	{"/v1/m/sessions/workspaces/{ref}/shares", "GET POST DELETE"},
	{"/v1/m/sessions/share-links", "GET PUT"},
	{"/v1/m/catalog/instances/{id}/transition", "POST"},
	// Guardian rules (R27) are the licensed build's R27 add-on's: without it governance mounts
	// their routes with the refusal only (modules/governance guardian_refusal.go).
	{"/v1/m/governance/guardian", "GET POST PUT DELETE"},
	// A Community binary has no work-item session attachment reader or writer (K2).
	{"/v1/m/sessions/work-items/{id}/session-attachments", "GET HEAD DELETE"},
	{"/v1/console/sso", "GET HEAD DELETE"},
	// How the console looks (V16, V17) is the licensed build's to read, change and remove.
	{"/v1/console/styling", "GET PUT DELETE"},
	{"/v1/console/branding", "GET PUT DELETE"},
	{"/v1/branding/assets", "GET"},
	// The inbound SCIM server and the CAEP receiver (I7, I6).
	{"/v1/scim/v2", "GET HEAD POST PUT PATCH DELETE"},
	{"/v1/ssf/events", "POST"},
	// Stored per-person spend limits stay readable and removable in the licensed build on a
	// lapsed license; the Community build carries no spend-limit store.
	{"/v1/m/sessions/usage/limits", "GET HEAD DELETE"},
}

// openTeardownRoutes are the rows of openRoutes that only retire what a module stored. Below
// its edition they do not turn their module on by themselves: switching on an empty module is
// new work, and one that holds rows may already be turned on (HoldsData, reads_below).
var openTeardownRoutes = map[string]bool{
	"/v1/m/catalog/instances/{id}/transition": true,
}

// moduleHasOpenRoute reports whether a route of the module mounted at namespace is in
// openRoutes: a route every edition serves, so the module runs below its edition for it.
// A teardown row (openTeardownRoutes) does not count.
func moduleHasOpenRoute(namespace string) bool {
	base := "/v1/m/" + namespace
	for _, r := range openRoutes {
		if openTeardownRoutes[r.prefix] {
			continue
		}
		if r.prefix == base || strings.HasPrefix(r.prefix, base+"/") {
			return true
		}
	}
	return false
}

// isOpenRoute reports whether (method, pattern) is covered by openRoutes (a route every
// edition serves and whose module any edition may enable).
func isOpenRoute(method, pattern string) bool {
	for _, r := range openRoutes {
		if routeRowCovers(r.prefix, r.methods, method, pattern) {
			return true
		}
	}
	return false
}

// PlacedRoute is one capability key the route gate places outside modules.json, as the
// gate reads it: the route prefix (or the one route), the verbs refused below Edition.
type PlacedRoute struct {
	Prefix, Edition, Capability, Title string
	Methods                            []string
}

// EditionPlacedRoutes lists every route placement the gate applies besides the module rows:
// placedRoutes and the one exact route. The test that holds the code to the editions file
// (cmd/olivares/editions_file_test.go) reads it, so the table is never retyped there.
func EditionPlacedRoutes() []PlacedRoute {
	out := []PlacedRoute{{
		Prefix: sharedProviderCreate.pattern, Edition: sharedProviderCreate.edition,
		Capability: sharedProviderCreate.capability, Title: sharedProviderCreate.title,
		Methods: []string{sharedProviderCreate.method},
	}}
	for _, r := range placedRoutes {
		out = append(out, PlacedRoute{Prefix: r.prefix, Edition: r.edition, Capability: r.capability, Title: r.title, Methods: strings.Fields(r.methods)})
	}
	return out
}

// EditionOpenRoutePrefixes lists the prefixes of openRoutes, as the router registers them.
// The census of the console the Community export ships (cmd/olivares/consolepaidcallers_test.go)
// reads a call as a shape, every parameter written {}, and needs these to ask
// EditionRouteRefusal with the pattern itself, so the table is never retyped there.
func EditionOpenRoutePrefixes() []string {
	out := make([]string, 0, len(openRoutes))
	for _, r := range openRoutes {
		out = append(out, r.prefix)
	}
	return append(out, storedRemovalPosts...)
}

// NewEditionRequired is the refusal of a choice inside a route its edition opens, written by
// the handler that reads the choice (a folder grant to a department at Engineer).
func NewEditionRequired(edition, capability, title string) *EditionRequiredError {
	return &EditionRequiredError{Edition: edition, Capability: capability, title: title}
}

// WithNext is the refusal with what a person can do in the running edition instead, said
// after the sentence that names the edition. The code, the edition and the capability stay.
func (e *EditionRequiredError) WithNext(next string) *EditionRequiredError {
	out := *e
	out.next = next
	return &out
}

// EditionRefusalNaming is err with the edition refusal it carries naming capability and title
// instead: the answer to a choice a handler reads (assigning a tool, a template) when the gate it
// asks is shared by several choices, one license line for several features, so the gate's own
// words would name another feature. The edition, the next step and everything else err carries
// (a license state, the add-on) are kept. An err that carries no edition refusal is returned as
// it is: the add-on and license-state refusals keep their own words.
func EditionRefusalNaming(err error, capability, title string) error {
	ref := editionRefusal(err)
	if ref == nil {
		return err
	}
	named := &EditionRequiredError{Edition: ref.Edition, Capability: capability, title: title, next: ref.next}
	if err == error(ref) {
		return named
	}
	return namedEditionRefusal{err: err, refusal: named}
}

// namedEditionRefusal is an error that carries an edition refusal, with that refusal renamed
// (EditionRefusalNaming): errors.As finds the renamed one first, errors.Is the rest of err.
type namedEditionRefusal struct {
	err     error
	refusal *EditionRequiredError
}

func (n namedEditionRefusal) Error() string { return n.refusal.Error() }
func (n namedEditionRefusal) Unwrap() error { return n.err }
func (n namedEditionRefusal) As(target any) bool {
	if p, ok := target.(**EditionRequiredError); ok {
		*p = n.refusal
		return true
	}
	return false
}

// editionRefusal is the edition refusal err carries, or nil: what statusFor, writeError and
// the module family's StoreErrorBody answer 403 edition_required, as the route gate does.
func editionRefusal(err error) *EditionRequiredError {
	var refusal *EditionRequiredError
	if errors.As(err, &refusal) {
		return refusal
	}
	return nil
}

// EditionRefusalBody is the body of 403 edition_required: the route gate's and a handler's.
func EditionRefusalBody(e *EditionRequiredError) map[string]any {
	body := ErrorBody("edition_required", e.ClientMessage())
	body["error"].(map[string]string)["edition"] = e.Edition
	body["error"].(map[string]string)["capability"] = e.Capability
	return body
}

// EditionRequiredBody constructs the 403 edition_required envelope with an explicit
// edition and message (and optional capability), preserving a handler's exact sentence.
func EditionRequiredBody(edition, message string, capability ...string) map[string]any {
	body := ErrorBody("edition_required", message)
	e := body["error"].(map[string]string)
	if edition != "" {
		e["edition"] = edition
	}
	if len(capability) > 0 && capability[0] != "" {
		e["capability"] = capability[0]
	}
	return body
}

// licenseStateRefusalBody is the body of a refusal the license's state causes (license_not_activated,
// license_not_renewed or license_renewal_refused, with its sentence), naming what err refused as an
// edition refusal does: an edition refusal's edition and capability, or for an add-on gate's refusal
// Business (as addon_requires_license) and the add-on's key, `ent:` and the add-on.
func licenseStateRefusalBody(code, message string, err error) map[string]any {
	body := ErrorBody(code, message)
	e := body["error"].(map[string]string)
	if placed := editionRefusal(err); placed != nil {
		e["edition"], e["capability"] = placed.Edition, placed.Capability
	} else if addon, _, ok := license.AddonRefusal(err); ok {
		e["edition"] = errorEdition["addon_requires_license"]
		if addon != "" {
			e["capability"] = "ent:" + addon
		}
	}
	return body
}

// EditionRouteRefusal answers the route method pattern (as the router registered it under
// /v1) at the running edition: nil when the edition holds it, else an *EditionRequiredError.
// A module placed with reads_below keeps GET, HEAD and DELETE open, so what a person stored
// stays readable, exportable and removable below its edition.
func EditionRouteRefusal(edition, method, pattern string) error {
	minimum, capability, title := routeMinimumEdition(method, pattern)
	if license.EditionCovers(edition, minimum) {
		return nil
	}
	// The module refusal is reached before the handler's edition port. Name the
	// specific operation a caller needs when its module is also unavailable.
	if capability == "sourcescope" && sourceAccessRequestWrite(method, pattern) {
		return AccessRequestEditionRequired()
	}
	return &EditionRequiredError{Edition: minimum, Capability: capability, title: title}
}

// sourceAccessRequestWrite recognizes only the two registered writes, including
// a concrete ID when the Community build carries only the module namespace.
func sourceAccessRequestWrite(method, path string) bool {
	const collection = "/v1/m/sourcescope/access-requests"
	if method != http.MethodPost {
		return false
	}
	if path == collection {
		return true
	}
	rest, ok := strings.CutPrefix(path, collection+"/")
	id, action, _ := strings.Cut(rest, "/")
	return ok && id != "" && action == "approve"
}

// workstationPolicyWrite recognizes the two writes that reach an organization's workstations:
// publishing a policy file to them, and the check-in in which one reports what it applied. They
// are Business inside a module that is Engineer, the policy files of this server. As above, a
// build that carries only the module's namespace asks with a concrete surface.
func workstationPolicyWrite(method, path string) bool {
	rest, ok := strings.CutPrefix(path, "/v1/m/claude-policy/")
	surface, action, _ := strings.Cut(rest, "/")
	return ok && method == http.MethodPost && surface != "" && (action == "publish" || action == "checkin")
}

// SessionSharingCapability is the key of sharing a session with named guests and a folder by
// link (`ent:session-sharing`): the add-on key the Business build gates sharing
// with, so a client reads one key whichever build refuses it.
const SessionSharingCapability = "session-sharing"

// SessionSharingEditionRequired is the refusal of a sharing route where the build or the
// license is below Business. title names what was asked for: a session's sharing, or a link.
func SessionSharingEditionRequired(title string) *EditionRequiredError {
	return NewEditionRequired(license.EditionBusiness, SessionSharingCapability, title)
}

// AccessRequestEditionRequired names the edition needed to request or approve access.
func AccessRequestEditionRequired() *EditionRequiredError {
	return NewEditionRequired(license.EditionBusiness, "access-requests", "Access requests")
}

// RequireAccessRequests checks the live grant edition at the handler. It is also
// used when an approval selects an access request from the stored posture queue.
func (mc ModuleContext) RequireAccessRequests() error {
	if op := mc.operation; op != nil && op.server != nil && op.server.grantEdition != nil &&
		license.EditionCovers(op.server.grantEdition(), license.EditionBusiness) {
		return nil
	}
	return AccessRequestEditionRequired()
}

// CheckRouteEdition applies the server's current edition to the operation a stored record
// selects inside a shared endpoint. A caller without a configured gate has Community reach.
func (mc ModuleContext) CheckRouteEdition(method, pattern string) error {
	if op := mc.operation; op != nil && op.server != nil && op.server.editionRouteGate != nil {
		return op.server.editionRouteGate(method, pattern)
	}
	return EditionRouteRefusal(license.EditionCommunity, method, pattern)
}

// GatedRouteEdition answers, as the route gate would, a paid decision a shared route takes
// from its body (approving or activating where the same route also rejects). An engine whose
// server runs without an edition gate checks no edition here either, as it checks none on its
// routes (moduleAboveEdition does the same); a caller outside a served operation has Community
// reach.
func (mc ModuleContext) GatedRouteEdition(method, pattern string) error {
	if op := mc.operation; op != nil && op.server != nil {
		if op.server.editionRouteGate == nil {
			return nil
		}
		return op.server.editionRouteGate(method, pattern)
	}
	return EditionRouteRefusal(license.EditionCommunity, method, pattern)
}

// placedModules are the modules.json rows with a title: the route gate places them. A row
// without one keeps the refusal its module answers itself.
var placedModules = func() map[string]modulespec.Spec {
	placed := map[string]modulespec.Spec{}
	for _, spec := range modulespec.All() {
		if spec.Title != "" {
			placed[spec.Namespace] = spec
		}
	}
	return placed
}()

// disabledModuleTitles names the paid modules that omit a placedModules title because
// they carry their own refusal when enabled, so the disabled-module gate can still name
// what requires the higher edition instead of sending the caller to enable them.
var disabledModuleTitles = map[string]string{
	"agentroles":    "Agent roles",
	"aiterms":       "AI terms",
	"compliance":    "Compliance evidence",
	"deploy":        "Deployment management",
	"finops":        "FinOps spend analysis",
	"orchestration": "Orchestration",
	"posture":       "Posture export",
	"recording":     "Session recording",
	"redteam":       "Red team",
	"reporting":     "Reporting",
}

var moduleSpecsByNamespace = func() map[string]modulespec.Spec {
	byNS := make(map[string]modulespec.Spec)
	for _, spec := range modulespec.All() {
		byNS[spec.Namespace] = spec
	}
	return byNS
}()

// DisabledModuleEditionRefusal answers whether a disabled module ns belongs to an edition
// above runningEdition, including modules omitted from placedModules because they keep
// their own refusal when enabled.
func DisabledModuleEditionRefusal(runningEdition, ns string) error {
	spec, ok := moduleSpecsByNamespace[ns]
	if !ok || spec.Edition == "" || license.EditionCovers(runningEdition, spec.Edition) {
		return nil
	}
	title := spec.Title
	if title == "" {
		title = disabledModuleTitles[ns]
	}
	if title == "" {
		title = ns
	}
	return NewEditionRequired(spec.Edition, ns, title)
}

// editionPlacement is the engine's own table as a read: the minimum edition of each placed
// module (with reads_below) and the placed routes outside the modules (with their verbs).
// server-info publishes it, so the console keeps no hand copy of where a capability lives.
// It is built from the two tables the route gate reads, never retyped. reads_below says what
// this binary serves: a namespace mounted without a route of its own (the placeholder of a
// module this build does not carry) reads nothing below its edition, so it publishes false
// there, whatever the module spec places for the build that carries the module.
func (s *Server) editionPlacement() map[string]any {
	modules := []map[string]any{}
	for _, spec := range modulespec.All() {
		if spec.Title != "" {
			modules = append(modules, map[string]any{
				"namespace": spec.Namespace, "edition": spec.Edition,
				"reads_below": spec.ReadsBelow && !s.routelessNamespaces[spec.Namespace], "title": spec.Title,
			})
		}
	}
	return map[string]any{"modules": modules, "routes": placedRouteRows(), "open": openRouteRows()}
}

// placedRouteRows are the placed route rows of editionPlacement, as this build serves them: the
// verbs listed are refused below the edition (placedRouteMethods), and the computed reads of a
// module that reads below are refused below the module's edition, under its capability.
func placedRouteRows() []map[string]any {
	routes := []map[string]any{}
	for _, r := range placedRoutes {
		routes = append(routes, map[string]any{
			"prefix": r.prefix, "methods": strings.Fields(placedRouteMethods(r.capability, r.prefix, r.methods)), "edition": r.edition,
			"capability": r.capability, "title": r.title,
		})
	}
	for _, r := range computedReads {
		namespace, _, _ := strings.Cut(strings.TrimPrefix(r.prefix, "/v1/m/"), "/")
		if spec, placed := placedModules[namespace]; placed {
			routes = append(routes, map[string]any{
				"prefix": r.prefix, "methods": strings.Fields(r.methods), "edition": spec.Edition,
				"capability": spec.Namespace, "title": spec.Title,
			})
		}
	}
	return routes
}

// openRouteRows are the open route rows of editionPlacement, as served.
func openRouteRows() []map[string]any {
	open := []map[string]any{}
	for _, r := range openRoutes {
		open = append(open, map[string]any{"prefix": r.prefix, "methods": strings.Fields(r.methods)})
	}
	for _, path := range storedRemovalPosts {
		open = append(open, map[string]any{"prefix": path, "methods": []string{http.MethodPost}})
	}
	return open
}

// readsRefusedBelow are the capabilities of placedRoutes whose reads this build refuses below
// their edition as well (RefuseReadsBelow).
var readsRefusedBelow = map[string]bool{}

// RefuseReadsBelow is called by the composition root of a build that does not carry the code of
// the named capabilities of placedRoutes: below their edition it refuses their reads too (GET,
// HEAD, DELETE), and server-info lists those verbs on their rows. What was stored stays in the
// store. A build that carries the code does not call it, so there a lower or
// lapsed license keeps the reads open.
func RefuseReadsBelow(capabilities ...string) {
	for _, c := range capabilities {
		readsRefusedBelow[c] = true
	}
}

// routeReadsRefusedBelow are the placedRoutes prefixes whose reads this build refuses below
// their edition as well, where the row's capability also names routes that stay open (the
// single sign-on rows: /v1/console/sso, and the default role read of /v1/members/default-role).
var routeReadsRefusedBelow = map[string]bool{}

// placedRouteMethods are the verbs of a placed route row this build refuses below its edition.
func placedRouteMethods(capability, prefix, methods string) string {
	if readsRefusedBelow[capability] || routeReadsRefusedBelow[prefix] {
		for _, verb := range []string{http.MethodGet, http.MethodHead, http.MethodDelete} {
			if !slices.Contains(strings.Fields(methods), verb) {
				methods += " " + verb
			}
		}
	}
	return methods
}

// ssoRefusal is set by the composition root of a build that does not carry single sign-on
// (RefuseSingleSignOn). Every SSO route answers it: the configuration's reads and
// removals, its saves, and the sign-in itself. What was stored stays in the store and in a
// backup, read again with a license; nothing stored is read, removed or returned here. It is nil
// in the build that carries single sign-on.
var ssoRefusal *EditionRequiredError

// refuseSSO answers ssoRefusal when this build does not carry single sign-on.
func refuseSSO(w http.ResponseWriter) bool {
	if ssoRefusal == nil {
		return false
	}
	writeEditionRouteRefusal(w, ssoRefusal)
	return true
}

func routeMinimumEdition(method, pattern string) (edition, capability, title string) {
	// Only creation of a shared account is placed. Personal accounts and stored accounts stay available.
	if method == sharedProviderCreate.method && pattern == sharedProviderCreate.pattern {
		return sharedProviderCreate.edition, sharedProviderCreate.capability, sharedProviderCreate.title
	}

	if method == http.MethodPost && slices.Contains(storedRemovalPosts, pattern) {
		return license.EditionCommunity, "", ""
	}
	for _, r := range openRoutes {
		if routeRowCovers(r.prefix, r.methods, method, pattern) {
			return license.EditionCommunity, "", ""
		}
	}
	for _, r := range handlerPlacedWrites {
		if r.prefix == pattern && strings.Contains(" "+r.methods+" ", " "+method+" ") {
			return license.EditionCommunity, "", ""
		}
	}
	for _, r := range placedRoutes {
		if routeRowCovers(r.prefix, placedRouteMethods(r.capability, r.prefix, r.methods), method, pattern) {
			return r.edition, r.capability, r.title
		}
	}
	if workstationPolicyWrite(method, pattern) {
		return license.EditionBusiness, "ent:fleet-settings", "Workstation policy management"
	}
	if rest, ok := strings.CutPrefix(pattern, "/v1/m/"); ok {
		namespace, _, _ := strings.Cut(rest, "/")
		spec, placed := placedModules[namespace]
		if !placed || spec.ReadsBelow && (method == http.MethodGet || method == http.MethodHead || method == http.MethodDelete) &&
			!isComputedRead(method, pattern) {
			return license.EditionCommunity, "", ""
		}
		return spec.Edition, spec.Namespace, spec.Title
	}
	return license.EditionCommunity, "", ""
}

// routeRowCovers reports whether a prefix row with its verbs covers the route method pattern.
func routeRowCovers(prefix, methods, method, pattern string) bool {
	return (pattern == prefix || strings.HasPrefix(pattern, prefix+"/")) && strings.Contains(" "+methods+" ", " "+method+" ")
}
