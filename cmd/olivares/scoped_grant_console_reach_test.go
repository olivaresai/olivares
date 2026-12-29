// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// THE BOUND ON WHAT A SCOPE-TREE GRANT CAN HIDE FROM THE CONSOLE.
//
// /v1/auth/whoami reports the permissions a ROLE confers; a scoped grant is not an input
// (core/api/whoami_perms.go keys the precomputed sets by {role, confined}). So authority
// held by grant is invisible to the console, and since can() HIDES rather than
// over-offers — there is no 403 to notice it by.
//
// How big that blind spot is depends entirely on the grant's SCOPE, and the difference is
// not a detail — it is the whole design:
//
//   - scope tree `tenant` projects `permit(...)` with NO `when` clause
//     (governance/scopedadmin.go cedarScopeWhen), so it matches EVERY request. It is FLAT,
//     and a flat permission set is the right type to carry it.
//   - scope tree `workspace`/`agent_group`/`folder` projects `when { resource in … }`,
//     which can only match a request carrying a resource the engine can place in the tree.
//     A COLLECTION route hands it none: grants.go resolve() short-circuits on
//     `Resource.ID == "" && Resource.WorkspaceID.IsZero()` and no `in` can hold.
//     modules/governance/grants_console_visibility_test.go proves both halves on the wire.
//
// This test bounds the SECOND half, which is the one a flat set cannot express and
// therefore the one that must stay small to be safely declared rather than fixed. It
// measures the module surface by RUNNING APIRoutes against a recorder — the EntityRef is
// an argument to HandleEntity, so nothing short of running the registration observes it.
//
// If it fails, the bound moved: a module mounted a new entity route, which widens the set
// of actions the console can hide from a workspace-scoped operator. That is a real change
// and it needs a decision, not a re-baselined constant.

// entityReachRecorder records which routes opt into entity-scoped authorization, and with
// what declared lineage. A collection route is recorded too, so the ratio is measured
// rather than assumed.
type entityReachRecorder struct {
	ns         string
	collection *int
	entity     *[]entityReachRoute
	// collectionPerms records the permission of every collection route.
	collectionPerms map[auth.Permission]bool
}

type entityReachRoute struct {
	ns, method, pattern string
	perm                auth.Permission
	workspaceColumn     string
}

func (r entityReachRecorder) Handle(_, _ string, perm auth.Permission, _ api.ModuleHandler) {
	*r.collection++
	r.collectionPerms[perm] = true
}

func (r entityReachRecorder) HandleEntity(method, pattern string, perm auth.Permission, ref api.EntityRef, _ api.ModuleHandler) {
	*r.entity = append(*r.entity, entityReachRoute{
		ns: r.ns, method: method, pattern: pattern, perm: perm, workspaceColumn: ref.WorkspaceColumn,
	})
}

func (r entityReachRecorder) HandleSealed(method, pattern string, perm auth.Permission, _ api.SealedRoute, h api.ModuleHandler) {
	r.Handle(method, pattern, perm, h)
}

func (r entityReachRecorder) HandleSealedEntity(method, pattern string, perm auth.Permission, _ api.SealedRoute, ref api.EntityRef, h api.ModuleHandler) {
	r.HandleEntity(method, pattern, perm, ref, h)
}

// moduleScopeTreeReach is the set of MODULE permissions a workspace/agent-group/folder
// grant can authorize: those on a route that resolves the entity's stored workspace. A
// route whose EntityRef declares no WorkspaceColumn carries no lineage, so no tree grant
// matches it either (core/api EntityRef.WorkspaceColumn).
// The five sessions:work/decision entries entered on 2026-08-10 with K1. K2 adds the
// three sessions:lease entries on 2026-08-12. They are recorded WITH the decision
// this test demands rather than bumped merely to make it green.
//
// THE DECISION. The console does not surface them at all today — the work cockpit does not
// exist, and it deliberately does not: building it against a store that had not landed would
// have produced a screen with no authority. So nothing is being hidden from anybody right now,
// and the honest entry is "in the bound, not yet consoled".
//
// K2 DECISION FOR LEASES. WorkLease has the same stored workspace lineage as its WorkItem,
// so read, holder writes and governed admin recovery remain grantable inside that workspace;
// moving them to tenant scope would make a confined operator unable to recover its own work.
// The engine adds no console UI for them: the console must surface these three permissions
// with their scope-tree limitation when the cockpit is built. Until then they are explicitly
// "in the bound, not yet consoled", like the five K1 permissions.
//
// K5 DECISION FOR PROTOCOL BINDINGS. Binding specs and binding instances both retain exact
// workspace lineage, so reads, governed writes and administrative state transitions remain
// grantable inside that workspace. The K5 Composer is permission-gated, but a workspace-scoped
// operator still will NOT see these permissions in the flat whoami set because that set cannot
// express "only in this workspace". The console therefore hides the surface rather than probing
// it with a request that would reveal the grant only through a 403.
//
// K3 MESSAGING DECISION. Existing channels, messages, deliveries and handoffs resolve their
// stored workspace before the outer PEP decides. Their seven entity permissions therefore remain
// grantable to an operator confined to that workspace; moving them to tenant scope would erase
// that confinement. Channel creation remains a collection command and is deliberately absent.
// This lot publishes REST/SDK operations only, so the console limitation remains explicit rather
// than being disguised as tenant-wide authority or as a client call that does not exist.
//
// DECISION RESPONSE AND SKILL ASSIGNMENT. POST /decision-requests/{id}/responses
// resolves the stored request's workspace before the outer PEP decides, so answering a
// decision stays grantable to an operator confined to that workspace. The console does not
// call it, so this entry is "in the bound, not yet consoled", like the K1 entries. Skill
// assignment PUT and DELETE /assignments/{id} resolve the stored assignment's workspace_id,
// so skills:assignment:write is grantable inside that workspace too. This test's unwired
// skills module records POST /assignments as a collection command. In production,
// boot.go binds AssignmentAuthority, so POST resolves the body target through an entity
// reference (modules/skills/catalog.go). The skill pack sheet gates its assign button on
// the flat whoami set (web/src/features/skills/pack-sheet.tsx), so a workspace-only grant
// hides that button with no 403 to reveal it. That limitation is declared here rather than
// widened to tenant scope, which would erase the workspace confinement.
//
// K1 moved the entity/collection ratio 5/659 -> 18/677; K2 moved it to 25/685; K5 moves it to
// 30/694. K3 messaging moves it to 41/708. The premise the bound rests on — entity routes remain
// the rare case — is still asserted by the test rather than trusted from this dated measurement.
// Git publication keeps target reads inside their stored workspace. The console
// entry still consumes a flat permission set: a workspace-only grant may hide it.
// Preserve confinement rather than widening that read to tenant-wide authority.
// GIT PUBLICATION DECISION. A push, a ship, a pull request, a merge, an issue comment, and the
// change and removal of a target are decided on the stored target (reconcile and abandon on the
// stored intent) and its workspace, as the handler's own admission always asked them, so a grant
// confined to a workspace publishes from that workspace's targets. The same console limit as the
// read above holds: a workspace-only grant may hide the action there, and the API and the CLI
// serve it. A person placed in a department holds their role in the flat set, so the console
// shows them the action.
// RUN OPERATIONS DECISION. The point routes resolve the run's stored workspace,
// so read, write and admin are intended additions to workspace-scoped grant reach.
// A caller who can read the run but lacks an action's authority receives 403, allowing
// the console to show that action as denied. Missing or unreadable runs remain concealed
// as 404. Reading a run never grants authority to act on it, and the flat whoami set still
// cannot express the workspace boundary of a grant.
// CLEANUP AND DELETE (fix(sessions): let owners remove their stopped sessions). POST
// /runs/{ref}/cleanup and DELETE /runs/{ref} are registered under sessions:run:write, so the
// route no longer names sessions:run:admin and the permission leaves this list: no route
// authorizes by it any more. It is still asked inside the handler (loadRunForRemoval), with the
// run's resource, to admit removing a session another person launched, so a grant confined
// to the workspace still admits it; what changed is that the route-level reach is run:write.
// Stop and output retain the stored-run lineage. Workspace-specific authority
// stays out of the console's flat tenant permission set; tenant-scope grants are
// reported through the existing unconditional-grant projection.
// ACCESS REQUEST APPROVAL DECISION. POST /access-requests/{id}/approve is authorized by
// sourcescope:posture:admin on the department the stored request names (accessRequestEntity,
// modules/sourcescope/api.go), so a grant scoped to that department approves its requests; the
// handler still grants only within it. GET /posture-requests and POST /posture-requests/{id}/reject
// accept ?workspace_id= through CollectionScopeRef (with tenant fallback for tenant-wide callers)
// so department-scoped grants list and reject their own department's access requests and
// postureRequestDTO.can_decide surfaces per-row review controls in the console without widening
// flat whoami sets or confinement.
// TERMINAL OF A SESSION'S OWN FOLDER DECISION. The terminal of a session that works in a folder
// of its own (/runs/{ref}/terminals and its stream, input, size and close; terminal_run.go) is
// authorized by sessions:terminal:write on the run entity, which resolves the run's stored
// workspace, so a grant confined to that workspace opens it, as it opens the terminals of that
// workspace's registered folders. The handlers keep each terminal its opener's own. The console
// offers the terminal where the flat whoami set holds sessions:terminal:write
// (web/src/features/sessions/terminal-drawer.tsx, TERMINAL_PERMISSION), so a workspace-only grant
// hides it with no 403 to reveal it: the limit the run operations above already have, kept
// rather than widening the terminal to tenant-wide authority.
// PER BUILD. This is the bound of the licensed build. A Community build reaches less of it,
// and withheldScopeTreeReach (one file per build) names what and why.
var moduleScopeTreeReach = []string{
	"gitpublish:issue_comment:write",
	"gitpublish:merge:admin",
	"gitpublish:pull_request:write",
	"gitpublish:push:write",
	"gitpublish:target:admin",
	"gitpublish:target:read",
	"sessions:channel:admin",
	"sessions:channel:read",
	"sessions:decision-request:write",
	"sessions:decision:admin",
	"sessions:decision:read",
	"sessions:delivery:read",
	"sessions:delivery:write",
	"sessions:handoff-response:write",
	// sessions:git:write: the member role split repository writes (stage, commit, branch,
	// merge, init, rewind) out of sessions:run:write onto the same run entity routes, so the
	// reach is unchanged; the console already shows those actions only where the run is writable.
	"sessions:git:write",
	"sessions:lease:admin",
	"sessions:lease:read",
	"sessions:lease:write",
	"sessions:message-send:write",
	"sessions:message:read",
	"sessions:output:read",
	"sessions:protocol-binding:admin",
	"sessions:protocol-binding:read",
	"sessions:protocol-binding:write",
	"sessions:run:read",
	"sessions:run:write",
	"sessions:stop:write",
	// sessions:terminal:write: the terminal of a session's own folder, under its run (the
	// decision above).
	"sessions:terminal:write",
	"sessions:work:admin",
	"sessions:work:read",
	"sessions:work:write",
	"skills:assignment:write",
	"sourcescope:assignment:read",
	"sourcescope:assignment:write",
	"sourcescope:posture:admin",
	"sourcescope:workspace_connector:read",
	"sourcescope:workspace_connector:write",
}

func TestScopeTreeGrantReachOverModulesIsBounded(t *testing.T) {
	set := liveModules(t)
	var (
		entity          []entityReachRoute
		collection      int
		collectionPerms = map[auth.Permission]bool{}
	)
	// mounted are the namespaces this build mounts any route of. A module the build does not
	// carry mounts none: its namespace answers with the edition refusal.
	mounted := map[string]bool{}
	for _, m := range set.all {
		before := collection + len(entity)
		m.APIRoutes(entityReachRecorder{ns: m.APINamespace(), collection: &collection, entity: &entity, collectionPerms: collectionPerms})
		if collection+len(entity) > before {
			mounted[m.APINamespace()] = true
		}
	}
	if collection == 0 && len(entity) == 0 {
		t.Fatal("the recorder observed no module routes at all; every assertion below is vacuous")
	}
	// The ratio IS the finding: a scope-tree grant is inert on every collection route, and
	// collection routes are almost all of them.
	t.Logf("module routes: %d entity (HandleEntity) of %d total", len(entity), len(entity)+collection)
	if collection < len(entity) {
		t.Errorf("only %d collection routes against %d entity routes: the premise of this bound "+
			"(that entity routes are the rare case) no longer holds", collection, len(entity))
	}

	got := map[string]bool{}
	for _, rt := range entity {
		if rt.workspaceColumn == "" {
			// No lineage: authorized exactly as a collection route would be, so it adds no
			// reach. Recorded rather than silently skipped — a route that LOOKS entity-scoped
			// but declares no workspace is exactly the thing a reader would miscount.
			t.Logf("entity route with NO workspace column (no added reach): %s %s /v1/m/%s%s",
				rt.perm, rt.method, rt.ns, rt.pattern)
			continue
		}
		got[string(rt.perm)] = true
	}
	var have []string
	for p := range got {
		have = append(have, p)
	}
	sort.Strings(have)

	// The bound is pinned per build: withheldScopeTreeReach is the part of it this build
	// does not mount as entity routes, with the reason written beside it.
	withheld := map[string]bool{}
	for _, p := range withheldScopeTreeReach {
		withheld[p] = true
	}
	var want []string
	for _, p := range moduleScopeTreeReach {
		if !withheld[p] {
			want = append(want, p)
		}
	}
	sort.Strings(want)
	if len(want)+len(withheld) != len(moduleScopeTreeReach) {
		t.Errorf("withheldScopeTreeReach names %d permissions, but only %d of them are in moduleScopeTreeReach: "+
			"a withheld entry must be part of the bound it is withheld from", len(withheld), len(moduleScopeTreeReach)-len(want))
	}
	// A withheld permission still names the refusal routes that stand in for its entity
	// routes, and only collection routes: no entity route of this build carries it, so a
	// scope-tree grant cannot reach it here, with or without a workspace column.
	for _, rt := range entity {
		if withheld[string(rt.perm)] {
			t.Errorf("%s rides the entity route %s /v1/m/%s%s, but this build pins it as withheld from the bound",
				rt.perm, rt.method, rt.ns, rt.pattern)
		}
	}
	for p := range withheld {
		// A permission of a module this build does not carry at all is withheld with the
		// whole namespace; no route of the build names it, and none needs to.
		if ns, _, _ := strings.Cut(p, ":"); !mounted[ns] {
			continue
		}
		if !collectionPerms[auth.Permission(p)] {
			t.Errorf("%s is pinned as withheld, but no route of this build names it: the refusal routes "+
				"that stand in for its entity routes are gone, so the pin no longer describes this build", p)
		}
	}
	if len(have) == 0 {
		t.Fatal("no module permission is reachable by a scope-tree grant; if that is genuinely " +
			"true the bound changed shape, and this test must be rewritten rather than emptied")
	}
	if !equalStrings(have, want) {
		t.Errorf("the module surface a WORKSPACE-scoped grant can authorize has changed.\n"+
			"  have: %v\n  want: %v\n"+
			"Each addition is an action the console can hide from a workspace-scoped operator "+
			"with no 403 to reveal it. Decide what the console does about it, then update "+
			"this list WITH that decision written down.", have, want)
	}

	// Every one of them must actually be grantable, or the reach is theoretical: a
	// permission a grant cannot carry cannot hide anything.
	registerLiveModulePermissions(t, set)
	for _, p := range have {
		if !auth.IsGrantablePermission(auth.Permission(p)) {
			t.Errorf("%q rides an entity route but is not grantable, so no grant can confer it: "+
				"the reach list is claiming more than the catalog allows", p)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// registerLiveModulePermissions seeds the scope-grantable catalog exactly as the
// composition root does at mount (core/api/server.go mountModules).
func registerLiveModulePermissions(t *testing.T, set moduleSet) {
	t.Helper()
	auth.ResetModuleCatalog()
	t.Cleanup(auth.ResetModuleCatalog)
	for _, m := range set.all {
		if err := auth.RegisterModulePermissions(m.Permissions()); err != nil {
			t.Fatalf("register %q: %v", m.APINamespace(), err)
		}
	}
}
