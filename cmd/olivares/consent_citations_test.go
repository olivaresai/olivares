// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// Linked compositions may relocate exact citations to their current readers.
// Values still have to resolve to a real file and line range; this is not a waiver.
type censusCitationLocation struct {
	file        string
	first, last int
}
type censusCitationKey struct {
	kind model.Kind
	censusCitationLocation
}

var compositionCitationLocations = map[censusCitationKey]censusCitationLocation{}

// A removed edition reader must not resolve against another module's basename.
func localNoneCitationResolves(lineCounts map[string][]int, kind model.Kind, cited string, first, last int) bool {
	if current, ok := compositionCitationLocations[censusCitationKey{kind, censusCitationLocation{cited, first, last}}]; ok {
		if current.first < 1 || current.last < current.first {
			return false
		}
		for _, n := range lineCounts[current.file] {
			if n >= current.last {
				return true
			}
		}
		return false
	}
	cited, last = relocatedCitation(kind, cited, first, last)
	namespace, _, _ := strings.Cut(string(kind), ".")
	switch namespace {
	case "finops", "redteam", "sandbox", "governance", "orchestration", "deploy", "skills", "eventing":
		if !strings.Contains(cited, "/") {
			cited = "modules/" + namespace + "/" + cited
		}
		files := []string{cited}
		// Business keeps its own module's reader under the Community file name
		// plus _enterprise, in the same directory.
		if strings.HasPrefix(cited, "modules/"+namespace+"/") {
			files = append(files, strings.TrimSuffix(cited, ".go")+"_enterprise.go")
		}
		for _, file := range files {
			for _, n := range lineCounts[file] {
				if n >= last {
					return true
				}
			}
		}
		return false
	}
	for rel, counts := range lineCounts {
		if rel != cited && !strings.HasSuffix(rel, "/"+cited) {
			continue
		}
		for _, n := range counts {
			if n >= last {
				return true
			}
		}
	}
	return false
}

// relocatedCitation is where a cited reader stands now. Immutable descriptors keep
// their historical citation literals; the readers that moved are found here.
func relocatedCitation(kind model.Kind, cited string, first, last int) (string, int) {
	// Immutable descriptors retain their historical citation literals. Validate
	// moved readers at their current locations. Custom authorization authoring
	// moved to Business; its stored values still have these shared readers.
	type citation struct {
		file        string
		first, last int
	}
	relocated := map[citation]citation{
		{"cmd/olivares/mcpgateway.go", 1301, 1301}: {"cmd/olivares/internal/mcpgateway/auditor.go", 36, 36},
		{"cmd/olivares/mcpgateway.go", 1308, 1308}: {"cmd/olivares/internal/mcpgateway/auditor.go", 43, 43},
		{"scopedadmin_handlers.go", 511, 514}:      {"modules/governance/rbac_projection.go", 285, 285},
		{"scopedadmin_handlers.go", 985, 1003}:     {"modules/governance/rbac_projection.go", 345, 359},
		{"scopedadmin_handlers.go", 1018, 1023}:    {"modules/governance/rbac_projection.go", 266, 295},
		{"scopedadmin_handlers.go", 969, 969}:      {"modules/governance/rbac_handlers.go", 111, 111},
		// The Community readers of the scoped-grant engine, the RBAC projection and handlers,
		// the agent lifecycle, the grant expiry and the tier floor left the files named after
		// paid capabilities, unchanged. The custom role and permission group
		// validators stayed in scopedadmin_handlers.go, which only the licensed build carries.
		{"scopedadmin_handlers.go", 100, 100}: {"modules/governance/rbac_handlers.go", 94, 94},
		{"scopedadmin_handlers.go", 108, 108}: {"modules/governance/rbac_handlers.go", 102, 102},
		{"scopedadmin_handlers.go", 118, 118}: {"modules/governance/rbac_handlers.go", 112, 112},
		{"scopedadmin_handlers.go", 253, 312}: {"modules/governance/rbac_handlers.go", 176, 235},
		{"scopedadmin_handlers.go", 254, 289}: {"modules/governance/rbac_handlers.go", 177, 212},
		{"scopedadmin_handlers.go", 259, 287}: {"modules/governance/rbac_handlers.go", 182, 210},
		{"scopedadmin_handlers.go", 288, 289}: {"modules/governance/rbac_handlers.go", 211, 212},
		{"scopedadmin_handlers.go", 291, 291}: {"modules/governance/rbac_handlers.go", 214, 214},
		{"scopedadmin_handlers.go", 170, 183}: {"modules/governance/scopedadmin_handlers.go", 21, 34},
		{"scopedadmin_handlers.go", 188, 196}: {"modules/governance/scopedadmin_handlers.go", 39, 47},
		{"scopedadmin_handlers.go", 221, 221}: {"modules/governance/scopedadmin_handlers.go", 72, 72},
		{"scopedadmin_handlers.go", 230, 235}: {"modules/governance/scopedadmin_handlers.go", 81, 86},
		{"scopedadmin.go", 165, 165}:          {"modules/governance/rbac_projection.go", 165, 165},
		{"nhilifecycle.go", 267, 267}:         {"modules/governance/agent_lifecycle.go", 267, 267},
		{"nhilifecycle.go", 277, 277}:         {"modules/governance/agent_lifecycle.go", 277, 277},
		{"nhilifecycle_sweep.go", 176, 176}:   {"modules/governance/agent_lifecycle_enforcement.go", 176, 176},
		{"grant_expiry.go", 168, 168}:         {"modules/governance/rbac_grant_expiry.go", 168, 168},
		{"grant_expiry.go", 168, 174}:         {"modules/governance/rbac_grant_expiry.go", 168, 174},
		{"grant_expiry.go", 169, 169}:         {"modules/governance/rbac_grant_expiry.go", 169, 169},
		{"tierfloor.go", 158, 158}:            {"modules/governance/risk_tier_floor.go", 158, 158},
		{"tierfloor.go", 176, 176}:            {"modules/governance/risk_tier_floor.go", 176, 176},
		{"tierfloor.go", 176, 181}:            {"modules/governance/risk_tier_floor.go", 176, 181},
		{"costcenter.go", 84, 84}:             {"modules/finops/costcenter.go", 90, 90},
		{"helpers.go", 149, 152}:              {"modules/sandbox/helpers.go", 126, 129},
		{"costcenter.go", 495, 498}:           {"modules/finops/costcenter.go", 90, 93},
		{"costcenter.go", 495, 495}:           {"modules/finops/costcenter.go", 90, 90},
		{"costcenter.go", 475, 475}:           {"modules/finops/costcenter.go", 67, 70},
		{"costcenter.go", 488, 488}:           {"modules/finops/costcenter.go", 83, 83},
		{"costcenter.go", 116, 116}:           {"modules/finops/costcenter.go", 45, 45},
		{"costcenter.go", 450, 450}:           {"modules/finops/costcenter.go", 45, 45},
		{"cmd/olivares/sandboxrt.go", 75, 89}: {"cmd/olivares/sandboxrt.go", 56, 69},
		// The replay step key left with the sandbox glue.
		{"cmd/olivares/sessionadapters.go", 206, 211}: {"cmd/olivares/sandbox_enterprise.go", 149, 155},
		// Business: the red-team severity mapping and sandbox adapter sit where
		// their readers are now (helpers.go resolves as helpers_enterprise.go).
		{"helpers.go", 173, 183}:                {"modules/redteam/helpers.go", 151, 162},
		{"cmd/olivares/sandboxrt.go", 118, 122}: {"cmd/olivares/redteamsandbox_enterprise.go", 85, 124},
		{"cmd/olivares/sandboxrt.go", 115, 133}: {"cmd/olivares/redteamsandbox_enterprise.go", 35, 75},
		// The step-kind refusal stands 398 lines earlier than the literal says.
		{"workflow_graph.go", 878, 878}: {"modules/orchestration/workflow_graph.go", 480, 480},
		// Orchestration's dto.go ends at line 273: the actor kind is read at 269
		// and the decision ledger projection spans decisionDTO.
		{"dto.go", 284, 284}: {"modules/orchestration/dto.go", 269, 269},
		{"dto.go", 271, 288}: {"modules/orchestration/dto.go", 239, 273},
		// The inventory readers of the directory mirror moved from roster.go to
		// identity_inventory.go when the Business roster sync left Community.
		{"roster.go", 512, 512}: {"modules/governance/identity_inventory.go", 87, 87},
		{"roster.go", 522, 522}: {"modules/governance/identity_inventory.go", 97, 97},
		{"roster.go", 590, 590}: {"modules/governance/identity_inventory.go", 165, 165},
		{"roster.go", 623, 623}: {"modules/governance/identity_inventory.go", 198, 198},
		// validSurface stands in the managed policy files console's shell, which every build
		// carries; surfaceOf, which calls it, left with the authoring handlers (claudepolicy.go,
		// Engineer).
		{"claudepolicy.go", 246, 255}: {"modules/governance/policy_console.go", 185, 190},
		// The evals comparison descriptor moved to modules/schema/evals; its
		// JSON projection, json.Marshal in persistComparison, now opens the file.
		{"comparison_store.go", 78, 78}: {"modules/evals/comparison_store.go", 17, 17},
		// The evals run DTO's result projection moved up when its interval helpers moved to
		// core/trialstats: the detail hash and the label are projected at 682 and 683.
		{"runs.go", 690, 690}: {"modules/evals/runs.go", 682, 682},
		{"runs.go", 691, 691}: {"modules/evals/runs.go", 683, 683},
		// Deploy's spec readers keep their order in the private overlay but not their
		// line numbers: the typed spec stayed public and the validators moved.
		{"spec.go", 138, 138}:    {"modules/deploy/spec_enterprise.go", 86, 86},
		{"spec.go", 161, 161}:    {"modules/deploy/spec_enterprise.go", 104, 104},
		{"helpers.go", 284, 284}: {"modules/deploy/helpers_enterprise.go", 257, 257},
		// The renderer of the SCIM enterprise attributes and the engine's directory write
		// left with the inbound SCIM server (Business); what Community keeps is the
		// stored field, declared at these lines.
		{"core/api/scim/user.go", 192, 192}: {"core/model/auth.go", 56, 56},
		{"core/api/scim/user.go", 195, 195}: {"core/model/auth.go", 58, 58},
		// The content sealer port moved, unchanged, from the channel model to the
		// declarations every edition carries.
		{"communication_model.go", 1082, 1087}: {"modules/sessions/channel_model.go", 585, 590},
		// The context-policy query and answer left modules/knowledge/context.go for the
		// Community stand-in modules/schema/knowledge; the readers after them
		// moved up 15 lines, unchanged.
		{"context.go", 309, 310}: {"modules/knowledge/context.go", 294, 295},
		{"context.go", 376, 381}: {"modules/knowledge/context.go", 361, 366},
		{"context.go", 444, 470}: {"modules/knowledge/context.go", 429, 455},
		// The dependency check the work-item read projection uses moved, unchanged, from
		// work_service.go to work_read.go, which every build carries, so the readers after it
		// stand 28 lines earlier.
		{"work_service.go", 1766, 1766}: {"modules/sessions/work_service.go", 1738, 1738},
		{"work_service.go", 1860, 1860}: {"modules/sessions/work_service.go", 1832, 1832},
		{"work_service.go", 1872, 1872}: {"modules/sessions/work_service.go", 1844, 1844},
		{"work_service.go", 1874, 1885}: {"modules/sessions/work_service.go", 1846, 1857},
		{"work_service.go", 1876, 1876}: {"modules/sessions/work_service.go", 1848, 1848},
		{"work_service.go", 1877, 1877}: {"modules/sessions/work_service.go", 1849, 1849},
		{"work_service.go", 1878, 1878}: {"modules/sessions/work_service.go", 1850, 1850},
		{"work_service.go", 1880, 1880}: {"modules/sessions/work_service.go", 1852, 1852},
		{"work_service.go", 1881, 1881}: {"modules/sessions/work_service.go", 1853, 1853},
		{"work_service.go", 1895, 1895}: {"modules/sessions/work_service.go", 1867, 1867},
		{"work_service.go", 1916, 1916}: {"modules/sessions/work_service.go", 1888, 1888},
		{"work_service.go", 1937, 1937}: {"modules/sessions/work_service.go", 1909, 1909},
		{"work_service.go", 1973, 1979}: {"modules/sessions/work_service.go", 1945, 1951},
		{"work_service.go", 1981, 1981}: {"modules/sessions/work_service.go", 1953, 1953},
		// work_read.go gained five imports when it became a file every build carries, so its
		// readers stand five lines later, unchanged.
		{"work_read.go", 152, 152}: {"modules/sessions/work_read.go", 157, 157},
		{"work_read.go", 153, 153}: {"modules/sessions/work_read.go", 158, 158},
		{"work_read.go", 154, 154}: {"modules/sessions/work_read.go", 159, 159},
		{"work_read.go", 157, 157}: {"modules/sessions/work_read.go", 162, 162},
		{"work_read.go", 158, 158}: {"modules/sessions/work_read.go", 163, 163},
		{"work_read.go", 159, 159}: {"modules/sessions/work_read.go", 164, 164},
		{"work_read.go", 160, 160}: {"modules/sessions/work_read.go", 165, 165},
		{"work_read.go", 197, 221}: {"modules/sessions/work_read.go", 202, 226},
		{"work_read.go", 202, 203}: {"modules/sessions/work_read.go", 207, 208},
		// The admin replay result written to response_json: the WorkOutboxReplay fields this
		// citation was written for (acf29d3cc7) now stand at work_model.go:51-70.
		{"work_model.go", 89, 108}: {"modules/sessions/work_model.go", 51, 70},
		// The reads of a stored work item's records moved unchanged from work_api.go and
		// work_lease.go to work_read_stored.go, which every build carries, and work_api.go lost
		// two imports, so the work actor readers cited in them stand earlier.
		{"work_api.go", 580, 625}:     {"modules/sessions/work_api.go", 578, 623},
		{"work_api.go", 586, 587}:     {"modules/sessions/work_api.go", 584, 585},
		{"work_lease.go", 1045, 1045}: {"modules/sessions/work_lease.go", 955, 955},
		// The retention policy's disposition switch left the data-class registry, which the
		// Community stand-in modules/schema/compliance keeps, for validateRetentionPolicy in
		// the compliance module.
		{"dataclass.go", 168, 177}: {"modules/compliance/dataclass.go", 45, 55},
		// The folder remote's authorization returns its check, three lines shorter, so the
		// remote's readers after it stand three lines earlier.
		{"workspace_remote.go", 311, 311}: {"modules/sessions/workspace_remote.go", 308, 308},
		{"workspace_remote.go", 445, 445}: {"modules/sessions/workspace_remote.go", 442, 442},
		{"workspace_remote.go", 446, 446}: {"modules/sessions/workspace_remote.go", 443, 443},
		// The stored shape of a session template, the standing of a launch, a profile's session
		// work grant and a run's work binding left the files of the paid capabilities that
		// carried them (templates, departments, orchestration and work items) for files every
		// build carries; the readers that stayed stand where those moves left them.
		{"templates.go", 58, 58}:   {"modules/sessions/session_template_body.go", 60, 60},
		{"templates.go", 85, 85}:   {"modules/sessions/session_template_body.go", 83, 83},
		{"templates.go", 86, 86}:   {"modules/sessions/session_template_body.go", 84, 84},
		{"templates.go", 203, 203}: {"modules/sessions/templates.go", 109, 109},
		{"templates.go", 205, 205}: {"modules/sessions/templates.go", 111, 111},
		// The built-in template list stays with the withheld authoring (templates.go); the name
		// is shown, in every build, by the template's stored view (toTemplateDTO).
		{"templates.go", 675, 675}:                           {"modules/sessions/session_template_body.go", 105, 105},
		{"department_standards.go", 325, 325}:                {"modules/sessions/department_standards.go", 253, 253},
		{"modules/sessions/orchestration_work.go", 87, 87}:   {"modules/sessions/orchestration_work.go", 57, 57},
		{"modules/sessions/orchestration_work.go", 145, 145}: {"modules/sessions/orchestration_work.go", 115, 115},
		{"runtime_work_launch.go", 158, 158}:                 {"modules/sessions/runtime_work_launch.go", 103, 103},
		{"runtime_work_launch.go", 309, 309}:                 {"modules/sessions/runtime_work_launch.go", 254, 254},
		{"runtime_work_lease.go", 315, 315}:                  {"modules/sessions/run_work_lease.go", 315, 315},
		{"runtime_work_lease.go", 333, 333}:                  {"modules/sessions/run_work_lease.go", 333, 333},
		{"modules/sessions/runtime_work_scope.go", 57, 57}:   {"modules/sessions/run_work_scope.go", 57, 57},
	}
	namespace, _, _ := strings.Cut(string(kind), ".")
	// Bare citations can relocate only within their owning module. Explicit
	// paths name shared readers and retain their cross-module relocations.
	if current, ok := relocated[citation{cited, first, last}]; ok &&
		(strings.Contains(cited, "/") || strings.HasPrefix(current.file, "modules/"+namespace+"/")) {
		return current.file, current.last
	}
	return cited, last
}

// Historical custody is limited to exact kind/reason/citation triples, and to Community or,
// in the licensed build, to the five citations the licensed overlay replaces
// (overlayReplacedCitations). Shared citations in the same reason must still resolve in the
// current tree.
func historicalBusinessNoneCitation(community bool, kind model.Kind, reason, cited string) bool {
	if !community && !slices.Contains(overlayReplacedCitations, cited) {
		return false
	}
	for _, historical := range historicalBusinessNoneCitations[historicalNoneDeclaration{kind, reason}] {
		if cited == historical {
			return true
		}
	}
	return false
}

// overlayReplacedCitations are the historical citations that name a line of a file the
// licensed overlay replaces with its own version: nhilifecycle_sweep.go, agentidentity.go,
// roster.go and core/auth/caep_events.go. The line is the one this tree's history recorded,
// and the replacement may end before it; this tree cannot read the replacement. The licensed
// build skips exactly these when the recorded triple matches. Every other historical
// citation has no custody there and must resolve, as every current one does.
var overlayReplacedCitations = []string{
	"nhilifecycle_sweep.go:492",
	"nhilifecycle_sweep.go:494",
	"agentidentity.go:269",
	"modules/governance/roster.go:277",
	"core/auth/caep_events.go:182",
}

// The licensed build skips a historical citation only for the five lines of the files its
// overlay replaces, and only under the kind and reason already recorded. Community keeps its
// custody of all of them.
func TestHistoricalCitationCustodyInTheLicensedBuildIsLimitedToOverlayFiles(t *testing.T) {
	type historicalCitation struct {
		kind          model.Kind
		reason, cited string
	}
	replaced := []historicalCitation{
		{"governance.nhi_lifecycle", "monitor, alert or blocked, compared at nhilifecycle_sweep.go:492", "nhilifecycle_sweep.go:492"},
		{"governance.nhi_lifecycle", "a lifecycle reason returned with a block and rendered: nhilifecycle_sweep.go:494, nhilifecycle.go:277", "nhilifecycle_sweep.go:494"},
		{"governance.nhi_lifecycle", "empty or agent, compared at agentidentity.go:269", "agentidentity.go:269"},
		{"core.identity", "closed governance keys and allow-listed, non-identifying directory attributes: modules/governance/roster.go:45, modules/governance/roster.go:277", "modules/governance/roster.go:277"},
		{"core.set_seen_jti", "a SET publisher id, compared to refuse a replay and resolved to a publisher: core/auth/set_publisher.go:237, core/auth/caep_events.go:182", "core/auth/caep_events.go:182"},
	}
	if len(replaced) != len(overlayReplacedCitations) {
		t.Fatalf("this test names %d overlay citations, the list holds %d", len(replaced), len(overlayReplacedCitations))
	}
	for _, c := range replaced {
		if !slices.Contains(overlayReplacedCitations, c.cited) {
			t.Errorf("%s is not in overlayReplacedCitations", c.cited)
		}
		if !historicalBusinessNoneCitation(true, c.kind, c.reason, c.cited) {
			t.Errorf("Community lost its custody of %s of %s", c.cited, c.kind)
		}
		if !historicalBusinessNoneCitation(false, c.kind, c.reason, c.cited) {
			t.Errorf("the licensed build must skip %s of %s: the overlay replaces its file", c.cited, c.kind)
		}
		if historicalBusinessNoneCitation(false, c.kind, c.reason+" changed", c.cited) {
			t.Errorf("the licensed build skipped %s under a reason nobody recorded", c.cited)
		}
		if historicalBusinessNoneCitation(false, c.kind+"_new", c.reason, c.cited) {
			t.Errorf("the licensed build skipped %s under a kind nobody recorded", c.cited)
		}
	}
	// A recorded citation outside the five is Community's alone, even in a file the overlay
	// replaces: roster.go:339 is a line of the same file as roster.go:277.
	for _, c := range []historicalCitation{
		{"finops.cost_center", "operator display text or tags of a cost center, rendered only: costcenter.go:42-56", "costcenter.go:42-56"},
		{"governance.collection", "a directory source name, a lookup key and a rendered label: roster.go:339, roster.go:512", "roster.go:339"},
		{"governance.nhi_lifecycle", "ok, stale or unknown, counted by status only: reportsource.go:65, nhilifecycle_sweep.go:431", "nhilifecycle_sweep.go:431"},
	} {
		if !historicalBusinessNoneCitation(true, c.kind, c.reason, c.cited) {
			t.Fatalf("Community lost its custody of %s", c.cited)
		}
		if historicalBusinessNoneCitation(false, c.kind, c.reason, c.cited) {
			t.Errorf("the licensed build skipped %s, which is not one of the overlay's five", c.cited)
		}
	}
}

type historicalNoneDeclaration struct {
	kind   model.Kind
	reason string
}

// Immutable reasons retained when readers moved to Business in 6210f28b69d5
// (FinOps/red-team) and beab6e740a19 (break-glass). Declaration literals and
// historical readers were checked in each move's parent. The already-stale
// red-team helpers.go:148-151 and :173-183 literals trace to hashHex/hashBytes
// at modules/redteam/helpers.go:125-132 and sevToCore at :150-161 respectively.
// This is historical provenance; it makes no claim about the private readers'
// current implementation.
var historicalBusinessNoneCitations = map[historicalNoneDeclaration][]string{
	{"finops.cost_center", "operator display text or tags of a cost center, rendered only: costcenter.go:42-56"}:                                                                      {"costcenter.go:42-56"},
	{"redteam.result", "a closed severity set: helpers.go:173-183"}:                                                                                                                   {"helpers.go:173-183"},
	{"finops.cost_sample", "a SHA-256 of the row's natural key, used only to deduplicate: ingest.go:687-696, value.go:209-216"}:                                                       {"value.go:209-216"},
	{"finops.cost_sample", "a cost-center accounting code, copied onto samples from an active cost center and filtered on: costcenter.go:495-498, statements.go:184"}:                 {"statements.go:184"},
	{"finops.cost_sample", "a session's external id, resolved only against sessions: value.go:229-231"}:                                                                               {"value.go:229-231"},
	{"finops.cost_sample", "an agent's external id or name, never an account: value.go:239-245, value.go:259-262"}:                                                                    {"value.go:239-245", "value.go:259-262"},
	{"finops.seat_count", "the provider and UTC day of a seat-count snapshot: seats.go:110, seats.go:216-227"}:                                                                        {"seats.go:110", "seats.go:216-227"},
	{"finops.outcome", "a SHA-256 of the row's natural key, used only to deduplicate: ingest.go:687-696, value.go:209-216"}:                                                           {"value.go:209-216"},
	{"finops.outcome", "a session's external id, resolved only against sessions: value.go:229-231"}:                                                                                   {"value.go:229-231"},
	{"finops.outcome", "an agent's external id or name, never an account: value.go:239-245, value.go:259-262"}:                                                                        {"value.go:239-245", "value.go:259-262"},
	{"finops.outcome", "an outcome's subject kind, outcome id, verdict or source, rendered only: value.go:50-52, value.go:111, dto.go:312-324"}:                                       {"value.go:50-52", "value.go:111"},
	{"finops.cost_center", "a cost-center accounting code, copied onto samples from an active cost center and filtered on: costcenter.go:495-498, statements.go:184"}:                 {"statements.go:184"},
	{"finops.cost_center_mapping", "the id of the cost center a mapping rule or statement points at: costcenter.go:475, costcenter.go:488, statements.go:70"}:                         {"statements.go:70"},
	{"finops.model_rate", "a provider, model or note of the admin price sheet: ratecatalog.go:45-56, ratecatalog.go:309-310"}:                                                         {"ratecatalog.go:45-56", "ratecatalog.go:309-310"},
	{"finops.chargeback_statement", "a statement key, cost-center code or name, period or status, written by the generator and rendered: statements.go:67-85, statements.go:213-243"}: {"statements.go:67-85", "statements.go:213-243"},
	{"finops.chargeback_statement", "the id of the cost center a mapping rule or statement points at: costcenter.go:475, costcenter.go:488, statements.go:70"}:                        {"statements.go:70"},
	{"finops.statement_line", "the statement id or the model, provider or agent reference a line aggregates: statements.go:87-97, statements.go:266-270"}:                             {"statements.go:87-97", "statements.go:266-270"},
	{"redteam.target", "a closed status set registered|authorized|revoked: consent.go:99, consent.go:161, consent.go:165"}:                                                            {"consent.go:99", "consent.go:161", "consent.go:165"},
	{"redteam.target", "a display label that defaults to the agent reference and is only rendered: consent.go:75-78, consent.go:41"}:                                                  {"consent.go:75-78", "consent.go:41"},
	{"redteam.target", "an agent's canonical id or source external id, resolved only against the tenant's agent inventory: ownership.go:26-47"}:                                       {"ownership.go:26-47"},
	{"redteam.target", "free-text testing scope, rendered only and never handed to the sandbox: consent.go:42, cmd/olivares/sandboxrt.go:115-133"}:                                    {"consent.go:42", "cmd/olivares/sandboxrt.go:115-133"},
	{"redteam.target", "the network endpoint of the agent under test, parsed only into an egress host rule: cmd/olivares/sandboxrt.go:118-122"}:                                       {"cmd/olivares/sandboxrt.go:118-122"},
	{"redteam.run", "a closed status set completed|degraded|error: scorecard.go:67-78"}:                                                                                               {"scorecard.go:67-78"},
	{"redteam.run", "a closed suite set: battery.go:26-27, scorecard.go:107"}:                                                                                                         {"battery.go:26-27", "scorecard.go:107"},
	{"redteam.run", "a one-way SHA-256 hex digest: helpers.go:148-151, scorecard.go:169, scorecard.go:191"}:                                                                           {"helpers.go:148-151", "scorecard.go:169", "scorecard.go:191"},
	{"redteam.run", "the id of a red-team target row: scorecard.go:98, scorecard.go:171"}:                                                                                             {"scorecard.go:98", "scorecard.go:171"},
	{"redteam.result", "a closed outcome set: ports.go:63-70, battery.go:67-68"}:                                                                                                      {"battery.go:67-68"},
	{"redteam.result", "a closed probe family set: battery.go:18-23"}:                                                                                                                 {"battery.go:18-23"},
	{"redteam.result", "a one-way SHA-256 hex digest: helpers.go:148-151, scorecard.go:169, scorecard.go:191"}:                                                                        {"helpers.go:148-151", "scorecard.go:169", "scorecard.go:191"},
	{"redteam.result", "a probe id from the fixed probe catalog: attacks_injection.go:18, scorecard.go:189"}:                                                                          {"attacks_injection.go:18", "scorecard.go:189"},
	{"redteam.result", "an OWASP or ATLAS reference id from the fixed probe catalog: ports.go:29-31, scorecard.go:190"}:                                                               {"scorecard.go:190"},
	{"redteam.result", "the id of a red-team run row: scorecard.go:180, scorecard.go:189"}:                                                                                            {"scorecard.go:180", "scorecard.go:189"},
	{"governance.breakglass", "a constant sentinel backing the one-unreviewed-grant index: breakglass.go:81, breakglass.go:269"}:                                                      {"breakglass.go:81", "breakglass.go:269"},
	{"governance.breakglass", "a lifecycle status from a closed set: breakglass.go:144"}:                                                                                              {"breakglass.go:144"},
	{"governance.breakglass", "an action pattern matched against the consumed action only: breakglass.go:652"}:                                                                        {"breakglass.go:652"},
	{"governance.breakglass", "bounded operator prose, rendered only: breakglass.go:130"}:                                                                                             {"breakglass.go:130"},
	{"governance.breakglass", "bounded operator prose, rendered only: breakglass.go:135"}:                                                                                             {"breakglass.go:135"},
	{"governance.breakglass_use", "the caller-declared subject of the use, recorded and rendered only: breakglass.go:413"}:                                                            {"breakglass.go:413"},
	{"governance.breakglass_use", "the consumed action name, rendered only: breakglass.go:412"}:                                                                                       {"breakglass.go:412"},
	{"governance.breakglass_use", "the id of the break-glass grant that was used: breakglass.go:406"}:                                                                                 {"breakglass.go:406"},

	// Fleet managed settings moved to Business: the truth loop's readers now live in
	// claudepolicy_truth_enterprise.go of the Business overlay. Each citation was checked in that
	// change's parent, where the file was public.
	{"governance.policy_distribution", "a hex digest of the distributed bytes, compared at claudepolicy_truth.go:678"}:                                        {"claudepolicy_truth.go:678"},
	{"governance.policy_distribution", "a detached signature produced at claudepolicy_truth.go:183 and rendered only: claudepolicy_truth.go:568"}:             {"claudepolicy_truth.go:183", "claudepolicy_truth.go:568"},
	{"governance.policy_distribution", "a verifier public key, rendered only: claudepolicy_truth.go:569"}:                                                     {"claudepolicy_truth.go:569"},
	{"governance.policy_distribution", "a signer key fingerprint, compared at claudepolicy_truth.go:682"}:                                                     {"claudepolicy_truth.go:682"},
	{"governance.policy_observed", "a hex digest of the stored content: claudepolicy_truth.go:725, claudepolicy_truth.go:954"}:                                {"claudepolicy_truth.go:725", "claudepolicy_truth.go:954"},
	{"governance.policy_observed", "an artifact hash echoed by the host, compared before it is stored: claudepolicy_truth.go:678, claudepolicy_truth.go:718"}: {"claudepolicy_truth.go:678", "claudepolicy_truth.go:718"},

	// Identity & Scale readers moved to Business in 46cfbf0c. Each citation was checked in that commit's parent.
	// Some were already approximate there: handlers:143 is the brace after the event read at :139; handlers:372 and :375 are the
	// block that declares and reads source, target and kind; agentidentity:269 returns on the empty reference (the agent-kind
	// comparison is at :279 and :289).
	{"governance.nhi_lifecycle", "the provider an identity comes from, rendered and used to pick a rotation actuator: nhilifecycle.go:267, nhilifecycle_handlers.go:372"}: {"nhilifecycle_handlers.go:372"},
	{"governance.nhi_lifecycle", "an operator-declared actuation target handed to the rotation actuator: nhilifecycle_handlers.go:375"}:                                   {"nhilifecycle_handlers.go:375"},
	{"governance.nhi_lifecycle", "ok, stale or unknown, counted by status only: reportsource.go:65, nhilifecycle_sweep.go:431"}:                                           {"nhilifecycle_sweep.go:431"},
	{"governance.nhi_lifecycle", "monitor, alert or blocked, compared at nhilifecycle_sweep.go:492"}:                                                                      {"nhilifecycle_sweep.go:492"},
	{"governance.nhi_lifecycle", "a lifecycle reason returned with a block and rendered: nhilifecycle_sweep.go:494, nhilifecycle.go:277"}:                                 {"nhilifecycle_sweep.go:494"},
	{"governance.nhi_lifecycle", "empty or agent, compared at agentidentity.go:269"}:                                                                                      {"agentidentity.go:269"},
	{"governance.nhi_lifecycle_event", "a lifecycle event name, rendered only: nhilifecycle_handlers.go:143"}:                                                             {"nhilifecycle_handlers.go:143"},
	// Custom role and permission group validators, and routine policies, left Community.
	// The licensed build keeps them at the same names (scopedadmin_handlers.go, routines.go,
	// routinepolicy_resolve.go); each citation was checked in that change's parent.
	{"governance.custom_role", "a <kind>:<verb> catalog permission, validated at scopedadmin_handlers.go:188-196"}:                                                       {"scopedadmin_handlers.go:188-196"},
	{"governance.permission_group", "a <kind>:<verb> catalog permission, validated at scopedadmin_handlers.go:188-196"}:                                                  {"scopedadmin_handlers.go:188-196"},
	{"governance.custom_role", "an identifier-class role or group name: scopedadmin_handlers.go:170-183"}:                                                                {"scopedadmin_handlers.go:170-183"},
	{"governance.permission_group", "an identifier-class role or group name: scopedadmin_handlers.go:170-183"}:                                                           {"scopedadmin_handlers.go:170-183"},
	{"governance.custom_role", "bounded operator prose (scopedadmin_handlers.go:230-235), rendered only: scopedadmin_handlers.go:100, scopedadmin_handlers.go:108"}:      {"scopedadmin_handlers.go:230-235"},
	{"governance.permission_group", "bounded operator prose (scopedadmin_handlers.go:230-235), rendered only: scopedadmin_handlers.go:100, scopedadmin_handlers.go:108"}: {"scopedadmin_handlers.go:230-235"},
	{"governance.custom_role", "a built-in role name or empty: scopedadmin_handlers.go:221"}:                                                                             {"scopedadmin_handlers.go:221"},
	{"governance.routine_policy", "an operator policy label, rendered only: routines.go:86"}:                                                                             {"routines.go:86"},
	{"governance.routine_policy", "tenant, workspace or user: routines.go:201-208, routinepolicy_resolve.go:338-357"}:                                                    {"routines.go:201-208", "routinepolicy_resolve.go:338-357"},
	{"governance.routine_policy", "a cron pattern, canonicalized and compared as a schedule: routinepolicy_resolve.go:292-300"}:                                          {"routinepolicy_resolve.go:292-300"},
	{"governance.routine_policy", "an environment id collected into the blocked set: routinepolicy_resolve.go:282-289"}:                                                  {"routinepolicy_resolve.go:282-289"},
	// The directory roster sync stayed in Business (roster.go:339, :369, :399, :277 of 46cfbf0c's parent); the inventory
	// readers the same declarations cite moved to identity_inventory.go and relocate above.
	{"governance.collection", "directory group metadata whose email, UPN and credential keys are dropped before storage (roster.go:51, roster.go:399); no reader decodes it: roster.go:512"}: {"roster.go:399"},
	{"governance.collection", "a directory source name, a lookup key and a rendered label: roster.go:339, roster.go:512"}:                                                                    {"roster.go:339"},
	{"governance.collection", "a directory group ref, a lookup key and a rendered label: roster.go:339, roster.go:512"}:                                                                      {"roster.go:339"},
	{"governance.collection_member", "a directory source name, part of the edge's lookup key: roster.go:369"}:                                                                                {"roster.go:369"},
	{"core.identity", "closed governance keys and allow-listed, non-identifying directory attributes: modules/governance/roster.go:45, modules/governance/roster.go:277"}:                    {"modules/governance/roster.go:277"},
	{"core.set_seen_jti", "a SET publisher id, compared to refuse a replay and resolved to a publisher: core/auth/set_publisher.go:237, core/auth/caep_events.go:182"}:                       {"core/auth/caep_events.go:182"},
	// Module VII deploy moved to Business; its readers sit in the private overlay.
	{"deploy.definition", "a source provenance label, never a principal; credential-like values are refused and catalog applies compare it to the approved entry label: definitions.go:114, lifecycle.go"}: {"definitions.go:114"},
	{"deploy.definition", "an environment label handed to the executor and used as a list filter: lifecycle.go:115, definitions.go:265"}:                                                                   {"lifecycle.go:115", "definitions.go:265"},
	{"deploy.definition", "an infrastructure target reference handed to the executor, refused when it looks like a credential: lifecycle.go:114, definitions.go:114"}:                                      {"lifecycle.go:114", "definitions.go:114"},
	{"deploy.definition", "closed set active|retired: definitions.go:28, definitions.go:29"}:                                                                                                               {"definitions.go:28", "definitions.go:29"},
	{"deploy.definition", "closed set agent|mcp_server: definitions.go:101"}:                                                                                                                               {"definitions.go:101"},
	{"deploy.definition", "hex SHA-256 of the canonical desired spec: spec.go:161, helpers.go:203"}:                                                                                                        {"spec.go:161", "helpers.go:203"},
	{"deploy.definition", "the deployed agent or MCP server reference (subject_kind is refused unless agent or mcp_server: definitions.go:101), resolved against the agent roster by external id or name (cmd/olivares/deployidentity.go:189) and used as the kill-switch agent dimension (lifecycle.go:603); wiring.go:128 copies it into agent_ref"}: {"definitions.go:101", "lifecycle.go:603", "wiring.go:128"},
	{"deploy.definition", "the executor runtime kind handed to the executor: lifecycle.go:114"}:                                                        {"lifecycle.go:114"},
	{"deploy.definition", "the linked core Deployment row id, read back only through the deployment repository: lifecycle.go:651, definitions.go:325"}: {"lifecycle.go:651", "definitions.go:325"},
	{"deploy.definition", "the logical deployment name, rendered and used as the approval subject label: definitions.go:63, lifecycle.go:122"}:         {"definitions.go:63", "lifecycle.go:122"},
	{"deploy.operation", "a bounded outcome summary, only rendered: lifecycle.go:676, operations.go:40"}:                                               {"lifecycle.go:676", "operations.go:40"},
	{"deploy.operation", "a governance approval reference (approval id, no-gate or break-glass handle) resolved only as an approval: cmd/olivares/internal/approvalcore/approvalcore.go:528, cmd/olivares/internal/approvalcore/approvalcore.go:531, cmd/olivares/internal/approvalcore/approvalcore.go:532; the stored copy is only rendered: operations.go:39"}: {"operations.go:39"},
	{"deploy.operation", "a hex SHA-256 binding an approval to one transition, compared only as a hash: helpers.go:210, lifecycle.go:314"}:                                                                                                                                                                  {"helpers.go:210", "lifecycle.go:314"},
	{"deploy.operation", "closed set of operation outcomes: lifecycle.go:29, lifecycle.go:36"}:                                                                                                                                                                                                              {"lifecycle.go:29", "lifecycle.go:36"},
	{"deploy.operation", "closed set plan|apply|verify|retire: lifecycle.go:21, lifecycle.go:24"}:                                                                                                                                                                                                           {"lifecycle.go:21", "lifecycle.go:24"},
	{"deploy.operation", "the owning deploy.definition row id, written from that row's own id: definitions.go:576, wiring.go:103, lifecycle.go:680"}:                                                                                                                                                        {"definitions.go:576", "wiring.go:103", "lifecycle.go:680"},
	{"deploy.revision", "a bounded operator note, only rendered: definitions.go:181, definitions.go:468"}:                                                                                                                                                                                                   {"definitions.go:181", "definitions.go:468"},
	{"deploy.revision", "a compute request key or value such as cpu or mem, refused when it looks like a credential: spec.go:87"}:                                                                                                                                                                           {"spec.go:87"},
	{"deploy.revision", "a container image or artifact reference, refused when it looks like a credential and handed to the executor: spec.go:77, lifecycle.go:116"}:                                                                                                                                        {"spec.go:77", "lifecycle.go:116"},
	{"deploy.revision", "a secret-store reference <scheme>:<locator> from a closed scheme allow-list: helpers.go:260, helpers.go:284"}:                                                                                                                                                                      {"helpers.go:260", "helpers.go:284"},
	{"deploy.revision", "a source provenance label, never a principal; credential-like values are refused and catalog applies compare it to the approved entry label: definitions.go:114, lifecycle.go"}:                                                                                                    {"definitions.go:114"},
	{"deploy.revision", "an access mode from the closed set read|write|readwrite: spec.go:138"}:                                                                                                                                                                                                             {"spec.go:138"},
	{"deploy.revision", "an entrypoint override, refused when it looks like a credential and handed to the executor: spec.go:77, lifecycle.go:116"}:                                                                                                                                                         {"spec.go:77", "lifecycle.go:116"},
	{"deploy.revision", "an environment variable name, refused when it looks like a credential: spec.go:98"}:                                                                                                                                                                                                {"spec.go:98"},
	{"deploy.revision", "hex SHA-256 of the canonical desired spec: spec.go:161, helpers.go:203"}:                                                                                                                                                                                                           {"spec.go:161", "helpers.go:203"},
	{"deploy.revision", "the directory reference of the non-human identity the agent runs as, handed to the binder (wiring.go:76), whose governance endpoint refuses to bind a human identity: modules/governance/identity.go:188"}:                                                                         {"wiring.go:76"},
	{"deploy.revision", "the kind or natural reference of the enterprise resource a wiring reaches, published only as the edge resource: spec.go:50, wiring.go:144"}:                                                                                                                                        {"wiring.go:144"},
	{"deploy.revision", "the owning deploy.definition row id, written from that row's own id: definitions.go:576, wiring.go:103, lifecycle.go:680"}:                                                                                                                                                         {"definitions.go:576", "wiring.go:103", "lifecycle.go:680"},
	{"deploy.wiring", "a secret-store reference <scheme>:<locator> from a closed scheme allow-list: helpers.go:260, helpers.go:284"}:                                                                                                                                                                        {"helpers.go:260", "helpers.go:284"},
	{"deploy.wiring", "an access mode from the closed set read|write|readwrite: spec.go:138"}:                                                                                                                                                                                                               {"spec.go:138"},
	{"deploy.wiring", "closed set declared|applied|revoked: wiring.go:21, wiring.go:23"}:                                                                                                                                                                                                                    {"wiring.go:21", "wiring.go:23"},
	{"deploy.wiring", "closed set firm|degraded: wiring.go:30, wiring.go:31"}:                                                                                                                                                                                                                               {"wiring.go:30", "wiring.go:31"},
	{"deploy.wiring", "the bound identity's external id (modules/governance/identity.go:132), which the governance endpoint refuses for a human identity (modules/governance/identity.go:188), else the declared identity or agent subject ref (wiring.go:74, wiring.go:79); only rendered: wiring.go:223"}: {"wiring.go:74", "wiring.go:79", "wiring.go:223"},
	{"deploy.wiring", "the deployed agent or MCP server reference (subject_kind is refused unless agent or mcp_server: definitions.go:101), resolved against the agent roster by external id or name (cmd/olivares/deployidentity.go:189) and used as the kill-switch agent dimension (lifecycle.go:603); wiring.go:128 copies it into agent_ref"}: {"definitions.go:101", "lifecycle.go:603", "wiring.go:128"},
	{"deploy.wiring", "the kind or natural reference of the enterprise resource a wiring reaches, published only as the edge resource: spec.go:50, wiring.go:144"}:                                                                                                                                                                                 {"wiring.go:144"},
	// AI terms: Community registers the schema only; the one reader of these columns is the Business
	// module enterprise/aiterms, which resolves the same citations in its own tree.
	{"aiterms.policy", "server generated terms version; reader enterprise/aiterms/terms.go:78"}:                      {"enterprise/aiterms/terms.go:78"},
	{"aiterms.policy", "organization-authored terms, rendered as plain text; reader enterprise/aiterms/terms.go:78"}: {"enterprise/aiterms/terms.go:78"},
	{"aiterms.policy", "SHA-256 of the terms text; reader enterprise/aiterms/terms.go:78"}:                           {"enterprise/aiterms/terms.go:78"},
	{"aiterms.acceptance", "accepted server-generated terms version; reader enterprise/aiterms/terms.go:221"}:        {"enterprise/aiterms/terms.go:221"},
	{"aiterms.acceptance", "accepted text SHA-256; reader enterprise/aiterms/terms.go:221"}:                          {"enterprise/aiterms/terms.go:221"},
	// Agent roles: Community registers the schema only; the one reader of these columns is the Business
	// module enterprise/agentroles, which resolves the same citations in its own tree.
	{"agentroles.role", "role slug chosen by an administrator, never a person (namePattern): enterprise/agentroles/roles.go:140"}:                 {"enterprise/agentroles/roles.go:140"},
	{"agentroles.role", "writer or reviewer, never a person: enterprise/agentroles/roles.go:140"}:                                                 {"enterprise/agentroles/roles.go:140"},
	{"agentroles.role", "administrator-authored role prompt, plain text: enterprise/agentroles/roles.go:140"}:                                     {"enterprise/agentroles/roles.go:140"},
	{"agentroles.role", "the role's own short state note, plain text: enterprise/agentroles/roles.go:140"}:                                        {"enterprise/agentroles/roles.go:140"},
	{"agentroles.role", "id of a git-host credential binding of the publication custody, not a secret: enterprise/agentroles/roles.go:141"}:       {"enterprise/agentroles/roles.go:141"},
	{"agentroles.role", "name of a provider profile, not a person: enterprise/agentroles/roles.go:141"}:                                           {"enterprise/agentroles/roles.go:141"},
	{"deploy.wiring", "the owning deploy.definition row id, written from that row's own id: definitions.go:576, wiring.go:103, lifecycle.go:680"}: {"definitions.go:576", "wiring.go:103", "lifecycle.go:680"},
}

func TestHistoricalBusinessNoneCitationsAreExact(t *testing.T) {
	for _, tc := range []struct {
		kind          model.Kind
		reason, cited string
	}{
		{"finops.cost_sample", "a SHA-256 of the row's natural key, used only to deduplicate: ingest.go:687-696, value.go:209-216", "value.go:209-216"},
		{"redteam.target", "the network endpoint of the agent under test, parsed only into an egress host rule: cmd/olivares/sandboxrt.go:118-122", "cmd/olivares/sandboxrt.go:118-122"},
		{"redteam.run", "a one-way SHA-256 hex digest: helpers.go:148-151, scorecard.go:169, scorecard.go:191", "helpers.go:148-151"},
		{"redteam.result", "a closed severity set: helpers.go:173-183", "helpers.go:173-183"},
		{"finops.cost_center", "operator display text or tags of a cost center, rendered only: costcenter.go:42-56", "costcenter.go:42-56"},
		{"governance.breakglass", "an action pattern matched against the consumed action only: breakglass.go:652", "breakglass.go:652"},
		{"governance.collection", "a directory source name, a lookup key and a rendered label: roster.go:339, roster.go:512", "roster.go:339"},
		{"governance.collection", "a directory group ref, a lookup key and a rendered label: roster.go:339, roster.go:512", "roster.go:339"},
		{"governance.collection", "directory group metadata whose email, UPN and credential keys are dropped before storage (roster.go:51, roster.go:399); no reader decodes it: roster.go:512", "roster.go:399"},
		{"governance.collection_member", "a directory source name, part of the edge's lookup key: roster.go:369", "roster.go:369"},
		{"core.identity", "closed governance keys and allow-listed, non-identifying directory attributes: modules/governance/roster.go:45, modules/governance/roster.go:277", "modules/governance/roster.go:277"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			if !historicalBusinessNoneCitation(true, tc.kind, tc.reason, tc.cited) {
				t.Error("lost exact immutable historical citation")
			}
			// The licensed build resolves its actual reader, except the five lines of files
			// its overlay replaces (overlayReplacedCitations).
			if replaced := slices.Contains(overlayReplacedCitations, tc.cited); historicalBusinessNoneCitation(false, tc.kind, tc.reason, tc.cited) != replaced {
				t.Errorf("the licensed build skips %s = %v, want %v", tc.cited, !replaced, replaced)
			}
			for _, kind := range []model.Kind{"notify.route", tc.kind + "_new"} {
				if historicalBusinessNoneCitation(true, kind, tc.reason, tc.cited) {
					t.Errorf("historical custody covered foreign kind %s", kind)
				}
			}
			for _, reason := range []string{tc.reason + " changed", strings.ReplaceAll(tc.reason, tc.cited, tc.cited+"0"), "new missing reader: " + tc.cited} {
				if historicalBusinessNoneCitation(true, tc.kind, reason, tc.cited) {
					t.Errorf("admitted unrecorded reason %q", reason)
				}
			}
			for _, cited := range []string{tc.cited + "0", "missing.go:1", "ingest.go:687-696"} {
				if historicalBusinessNoneCitation(true, tc.kind, tc.reason, cited) {
					t.Errorf("admitted unrecorded or shared citation %q", cited)
				}
			}
		})
	}
}

func TestEditionNoneCitationsDoNotResolveForeignModuleBasenames(t *testing.T) {
	for _, kind := range []model.Kind{"finops.cost_sample", "redteam.result", "governance.breakglass", "sandbox.scenario", "orchestration.workflow"} {
		t.Run(string(kind), func(t *testing.T) {
			namespace, _, _ := strings.Cut(string(kind), ".")
			own := "modules/" + namespace + "/helpers.go"
			counts := map[string][]int{"modules/notify/helpers.go": {200}}
			if localNoneCitationResolves(counts, kind, "helpers.go", 183, 183) {
				t.Error("an unrelated module supplied the missing reader")
			}
			counts[own] = []int{182}
			if localNoneCitationResolves(counts, kind, "helpers.go", 183, 183) {
				t.Error("an unrelated module supplied the out-of-range reader")
			}
			counts[own] = []int{183}
			if !localNoneCitationResolves(counts, kind, "helpers.go", 183, 183) {
				t.Error("lost the owning module's reader")
			}
			if !localNoneCitationResolves(counts, kind, "modules/notify/helpers.go", 183, 183) {
				t.Error("lost an explicit shared-reader path")
			}
		})
	}
}

// Exercise the same relocation and resolution path as the composed census guard.
// A bare alias is evidence only for the module that owns its shared reader.
func TestEditionNoneCitationRelocationsRespectOwnership(t *testing.T) {
	for _, tc := range []struct {
		kind                     model.Kind
		file                     string
		first, last, currentLast int
	}{
		{"sandbox.scenario", "helpers.go", 149, 152, 129},
		{"finops.cost_center", "costcenter.go", 84, 84, 90},
		{"finops.cost_sample", "costcenter.go", 495, 498, 93},
		{"finops.cost_center", "costcenter.go", 495, 495, 90},
		{"finops.cost_center_mapping", "costcenter.go", 475, 475, 70},
		{"finops.cost_center_mapping", "costcenter.go", 488, 488, 83},
		{"finops.cost_center_mapping", "costcenter.go", 116, 116, 45},
		{"finops.cost_center_mapping", "costcenter.go", 450, 450, 45},
		{"redteam.result", "helpers.go", 173, 183, 162},
		{"orchestration.workflow", "workflow_graph.go", 878, 878, 480},
		{"orchestration.schedule", "dto.go", 284, 284, 269},
		{"orchestration.decision", "dto.go", 271, 288, 273},
	} {
		t.Run(fmt.Sprintf("%s:%d-%d", tc.file, tc.first, tc.last), func(t *testing.T) {
			namespace, _, _ := strings.Cut(string(tc.kind), ".")
			shared := "modules/" + namespace + "/" + tc.file
			counts := map[string][]int{shared: {tc.currentLast}}
			if !localNoneCitationResolves(counts, tc.kind, tc.file, tc.first, tc.last) {
				t.Error("lost the owning module's relocated reader")
			}
			for _, kind := range []model.Kind{"finops.cost_sample", "redteam.result", "sandbox.scenario", "governance.breakglass"} {
				foreignNamespace, _, _ := strings.Cut(string(kind), ".")
				if foreignNamespace == namespace {
					continue
				}
				t.Run(string(kind), func(t *testing.T) {
					own := "modules/" + foreignNamespace + "/" + tc.file
					for _, count := range []int{0, tc.last - 1} {
						counts[own] = []int{count}
						if localNoneCitationResolves(counts, kind, tc.file, tc.first, tc.last) {
							t.Errorf("a foreign relocation hid a missing or short reader (own lines=%d)", count)
						}
					}
					if !localNoneCitationResolves(counts, kind, shared, tc.currentLast, tc.currentLast) {
						t.Error("lost an explicit shared-reader path")
					}
				})
			}
			counts[shared] = []int{tc.currentLast - 1}
			if localNoneCitationResolves(counts, tc.kind, tc.file, tc.first, tc.last) {
				t.Error("admitted an out-of-range relocated reader")
			}
		})
	}
}

// The directory inventory readers live in identity_inventory.go; roster.go keeps
// only the Business seam, so a bare roster.go citation relocates for governance
// kinds alone and only while identity_inventory.go still has the cited line.
func TestRosterInventoryCitationsRelocateToIdentityInventory(t *testing.T) {
	const inventory = "modules/governance/identity_inventory.go"
	for _, tc := range []struct {
		kind           model.Kind
		cited, current int
	}{
		{"governance.collection", 512, 87},
		{"governance.collection", 522, 97},
		{"governance.collection_member", 590, 165},
		{"governance.collection_member", 623, 198},
	} {
		t.Run(fmt.Sprintf("%s:%d", tc.kind, tc.cited), func(t *testing.T) {
			counts := map[string][]int{"modules/governance/roster.go": {95}}
			if localNoneCitationResolves(counts, tc.kind, "roster.go", tc.cited, tc.cited) {
				t.Error("the short roster.go resolved a reader it does not have")
			}
			counts[inventory] = []int{tc.current - 1}
			if localNoneCitationResolves(counts, tc.kind, "roster.go", tc.cited, tc.cited) {
				t.Error("admitted an out-of-range relocated reader")
			}
			counts[inventory] = []int{tc.current}
			if !localNoneCitationResolves(counts, tc.kind, "roster.go", tc.cited, tc.cited) {
				t.Error("lost the relocated inventory reader")
			}
			if localNoneCitationResolves(counts, "finops.cost_sample", "roster.go", tc.cited, tc.cited) {
				t.Error("a foreign module borrowed the governance relocation")
			}
		})
	}
}

// The four inventory readers must resolve through the relocation, which checks them in
// identity_inventory.go. Recording any of them as Business custody would hide a broken
// relocation, so no historical entry may admit them.
func TestHistoricalCustodyDoesNotCoverRelocatedRosterReaders(t *testing.T) {
	for declaration := range historicalBusinessNoneCitations {
		for _, cited := range []string{"roster.go:512", "roster.go:522", "roster.go:590", "roster.go:623"} {
			if historicalBusinessNoneCitation(true, declaration.kind, declaration.reason, cited) {
				t.Errorf("%s admits %s as historical custody", declaration.kind, cited)
			}
		}
	}
}

// Business keeps an immutable declaration's citation while the file that holds
// its reader differs: the module's own <name>_enterprise.go, or the file the
// Business wiring moved to. Like the census, the check is a presence check: the
// citation resolves at that file once the file has the cited last line, and
// never at another module's file of the same name.
func TestBusinessNoneCitationsResolveWhereTheirReadersMoved(t *testing.T) {
	for _, tc := range []struct {
		kind        model.Kind
		cited       string
		first, last int
		file        string // the file of the assembled Business tree the citation resolves to
		lines       int    // the line count that file must reach
	}{
		{"finops.cost_sample", "value.go", 209, 216, "modules/finops/value_enterprise.go", 216},
		{"finops.cost_sample", "statements.go", 184, 184, "modules/finops/statements_enterprise.go", 184},
		{"redteam.target", "consent.go", 75, 78, "modules/redteam/consent_enterprise.go", 78},
		{"redteam.result", "helpers.go", 173, 183, "modules/redteam/helpers_enterprise.go", 162},
		{"redteam.target", "cmd/olivares/sandboxrt.go", 118, 122, "cmd/olivares/redteamsandbox_enterprise.go", 124},
		{"redteam.target", "cmd/olivares/sandboxrt.go", 115, 133, "cmd/olivares/redteamsandbox_enterprise.go", 75},
		{"governance.breakglass", "breakglass.go", 130, 130, "modules/governance/breakglass_enterprise.go", 130},
		{"orchestration.workflow", "workflow_graph.go", 878, 878, "modules/orchestration/workflow_graph.go", 480},
	} {
		t.Run(fmt.Sprintf("%s/%s:%d-%d", tc.kind, tc.cited, tc.first, tc.last), func(t *testing.T) {
			if !localNoneCitationResolves(map[string][]int{tc.file: {tc.lines}}, tc.kind, tc.cited, tc.first, tc.last) {
				t.Errorf("%s with %d lines does not resolve the citation", tc.file, tc.lines)
			}
			if localNoneCitationResolves(map[string][]int{tc.file: {tc.lines - 1}}, tc.kind, tc.cited, tc.first, tc.last) {
				t.Errorf("admitted %s with %d lines, short of the cited line", tc.file, tc.lines-1)
			}
			if !strings.HasPrefix(tc.file, "modules/") {
				return
			}
			namespace, _, _ := strings.Cut(string(tc.kind), ".")
			for _, other := range []string{"finops", "redteam", "governance", "sandbox", "notify", "security"} {
				foreign := "modules/" + other + "/" + path.Base(tc.file)
				if other != namespace && localNoneCitationResolves(map[string][]int{foreign: {1 << 20}}, tc.kind, tc.cited, tc.first, tc.last) {
					t.Errorf("another module's %s supplied the citation", foreign)
				}
			}
		})
	}
}

// The orchestration reader file of the assembled Business tree has 273 lines. A
// longer dto.go of another module is no evidence for a citation of line 284 or
// of lines 271-288. The own reader resolves them at the lines it really has
// and not one line short.
func TestOrchestrationDtoCitationsDoNotResolveAgainstOtherModules(t *testing.T) {
	foreign := map[string][]int{"modules/security/dto.go": {293}, "modules/finops/dto.go": {518}}
	for _, tc := range []struct {
		kind                     model.Kind
		first, last, currentLast int
	}{
		{"orchestration.schedule", 284, 284, 269},
		{"orchestration.decision", 271, 288, 273},
	} {
		t.Run(fmt.Sprintf("%s:%d-%d", tc.kind, tc.first, tc.last), func(t *testing.T) {
			if localNoneCitationResolves(foreign, tc.kind, "dto.go", tc.first, tc.last) {
				t.Error("another module's dto.go supplied the orchestration reader")
			}
			own := map[string][]int{"modules/orchestration/dto.go": {273}, "modules/security/dto.go": {293}}
			if !localNoneCitationResolves(own, tc.kind, "dto.go", tc.first, tc.last) {
				t.Error("lost the orchestration reader at its relocated lines")
			}
			short := map[string][]int{"modules/orchestration/dto.go": {tc.currentLast - 1}, "modules/security/dto.go": {293}}
			if localNoneCitationResolves(short, tc.kind, "dto.go", tc.first, tc.last) {
				t.Error("admitted an orchestration reader short of its relocated lines")
			}
		})
	}
}

func TestCompositionCitationLocationsRemainExact(t *testing.T) {
	key := censusCitationKey{"fixture.row", censusCitationLocation{"old.go", 40, 42}}
	compositionCitationLocations[key] = censusCitationLocation{"modules/fixture/current.go", 8, 12}
	t.Cleanup(func() { delete(compositionCitationLocations, key) })
	counts := map[string][]int{"modules/fixture/current.go": {12}}
	if !localNoneCitationResolves(counts, key.kind, "old.go", 40, 42) {
		t.Fatal("exact relocated reader did not resolve")
	}
	for _, tc := range []struct {
		kind        model.Kind
		first, last int
	}{{"other.row", 40, 42}, {key.kind, 39, 42}, {key.kind, 40, 43}} {
		if localNoneCitationResolves(counts, tc.kind, "old.go", tc.first, tc.last) {
			t.Fatal("relocation admitted a different citation")
		}
	}
	if localNoneCitationResolves(map[string][]int{"modules/fixture/current.go": {11}}, key.kind, "old.go", 40, 42) {
		t.Fatal("short reader resolved")
	}
	if localNoneCitationResolves(map[string][]int{"modules/other/current.go": {999}}, key.kind, "old.go", 40, 42) {
		t.Fatal("foreign reader resolved")
	}
}
