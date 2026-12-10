// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"slices"
	"sort"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk"
)

type providerReachVia struct {
	ID, ScopeTree, ScopeRef string
}

type providerReachResolver interface {
	resolveProviderReach(ctx context.Context, tenant model.TenantID, person auth.Principal, profileRef, recordRef, driver string) ([]providerReachVia, bool, error)
}

// reachReader answers what a person reaches (core/api reach.go). The modules do
// not know each other, so this is where the answer is put together: each list is asked of
// the code that enforces it, for the person's own principal, and nothing here decides.
//
//   - folders: the launch's question about a folder (sessions.FoldersReachedBy), decided by
//     the server's authorizer, whose provenance names the grant.
//   - providers: the launch's question about a provider profile
//     (sessions.SharedProfilesUsableBy), with the assignment that decided it read from the
//     source-scoping resolver the launch asks.
//   - secrets: the launch's question about the secrets a grant gives
//     (governance.SessionSecretsReachedBy over SessionSecretsGrantedTo).
//   - MCP servers: the session side's own rule for which roster servers a session gets
//     (mcpManagement.assignedToSession): the servers that reach every session, and the ones
//     with a target that names the person or a group they are in (mcpTargetsNaming). A
//     server assigned to a folder, a department or a template reaches only the sessions
//     started there and is not a row of a person.
//
// Who reads which list is not decided here either: core/api reachView asks the permission
// each list declares.
type reachReader struct {
	authr  *auth.Authenticator
	authz  *auth.Authorizer
	st     store.Store
	gov    *governance.Module
	sess   *sessions.Module
	scopes providerReachResolver
	mcp    func() *mcpManagement
}

type secretReachReader interface {
	secrets(context.Context, model.TenantID, auth.Principal, reachNames, sessions.ReachDoor) ([]api.ReachRow, error)
}

var _ api.ReachReader = reachReader{}

// Lists declares each list with the permission of the page where its kind is administered:
// the grants on folders (governance), the provider profiles (sessions), the secrets that
// agents use (governance session-secrets) and the MCP roster (tenant:admin, as its routes).
// Secrets and the MCP roster are the organization's: their own routes refuse an
// administrator confined to one department.
func (r reachReader) Lists() []api.ReachList {
	var lists []api.ReachList
	// A list is answered only while the module that enforces it is part of this engine.
	// The departments a person is in: read by an administrator of people, as the roster is.
	// Local groups and departments are Business (EDITIONS.md I8, M6): below it the list is not
	// answered, and core/api names it closed.
	if departmentsAnswered() {
		lists = append(lists, api.ReachList{Name: api.ReachDepartments, Permission: "user:read"})
	}
	if r.sess != nil {
		lists = append(lists,
			api.ReachList{Name: api.ReachFolders, Permission: "governance:rbac:read"},
			api.ReachList{Name: api.ReachProviders, Permission: "sessions:profile:admin"})
	}
	if _, carried := any(r).(secretReachReader); r.gov != nil && carried {
		lists = append(lists, api.ReachList{Name: api.ReachSecrets, Permission: "governance:session-secret:admin", Organization: true})
	}
	return append(lists, api.ReachList{Name: api.ReachMCPServers, Permission: "tenant:admin", Organization: true})
}

// PersonReach answers the named lists. It asks about a person who is not the caller, so
// its questions are what-if questions and leave no authorization record: reading changes
// nothing.
func (r reachReader) PersonReach(ctx context.Context, tenant model.TenantID, person auth.Principal, lists []string) (map[string][]api.ReachRow, error) {
	ctx = auth.WithAuthorizationRecording(ctx, nil)
	var names reachNames
	var err, nameErr error
	if slices.Contains(lists, api.ReachDepartments) {
		names, err = r.names(ctx, tenant)
		if err != nil {
			return nil, err
		}
	} else if resolver, ok := any(r).(interface {
		reachGrantName(context.Context, model.TenantID, string, string) (api.ReachThrough, error)
	}); ok {
		// Only look up a name when a grant or assignment has already named the
		// subject. This path reads neither the roster nor department members.
		cache := make(map[[2]string]api.ReachThrough)
		names.lookup = func(kind, ref string) api.ReachThrough {
			key := [2]string{kind, ref}
			way, found := cache[key]
			if !found && nameErr == nil {
				way, nameErr = resolver.reachGrantName(ctx, tenant, kind, ref)
				cache[key] = way
			}
			return way
		}
	}
	door := func(ctx context.Context, question auth.Request) (bool, auth.DecisionExplanation) {
		question.Purpose = sdk.PurposeCurrentWhatIf
		decision, why := r.authz.AuthorizeExplanation(ctx, question)
		return decision.Allow, why
	}
	out := map[string][]api.ReachRow{}
	for _, list := range lists {
		var rows []api.ReachRow
		switch list {
		case api.ReachDepartments:
			rows = departmentsOf(tenant, person, names)
		case api.ReachFolders:
			rows, err = r.folders(ctx, tenant, person, names, door)
		case api.ReachProviders:
			rows, err = r.providers(ctx, tenant, person, names)
		case api.ReachSecrets:
			if reader, ok := any(r).(secretReachReader); ok {
				rows, err = reader.secrets(ctx, tenant, person, names, door)
			}
		case api.ReachMCPServers:
			rows, err = r.mcpServers(ctx, tenant, person, names)
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		if nameErr != nil {
			return nil, nameErr
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
		out[list] = append([]api.ReachRow{}, rows...)
	}
	return out, nil
}

// reachNames are the names a row's "through" carries: the organization's groups, and the
// department a group is filed in.
type reachNames struct {
	lookup      func(kind, ref string) api.ReachThrough
	groups      map[string]model.UserGroup
	departments map[string]model.Workspace // by id and by slug
	// memberOf are the groups each person is in, by user id.
	memberOf map[string][]model.UserGroup
}

func (r reachReader) names(ctx context.Context, tenant model.TenantID) (reachNames, error) {
	names := reachNames{groups: map[string]model.UserGroup{}, departments: map[string]model.Workspace{}, memberOf: map[string][]model.UserGroup{}}
	groups, err := r.authr.SCIMListGroups(ctx, tenant)
	if err != nil {
		return names, err
	}
	for _, g := range groups {
		names.groups[g.Group.ID.String()] = g.Group
		for _, u := range g.Members {
			names.memberOf[u.ID.String()] = append(names.memberOf[u.ID.String()], g.Group)
		}
	}
	err = r.st.View(ctx, tenant, func(sc store.Scope) error {
		return store.WalkPages(ctx, sc.Workspaces().List, model.Query{Limit: 200}, store.UnboundedRows, func(rows []model.Workspace) error {
			for _, w := range rows {
				names.departments[w.ID.String()], names.departments[w.Slug] = w, w
			}
			return nil
		})
	})
	return names, err
}

// departmentsOf are the departments a person is in: the one they work within, and each
// group they are in, read as the department it is filed in (one row per department, through
// every group that puts them there) or as itself when it is filed nowhere.
func departmentsOf(tenant model.TenantID, person auth.Principal, names reachNames) []api.ReachRow {
	var rows []api.ReachRow
	at := map[string]int{}
	add := func(id, name string, through api.ReachThrough) {
		if i, seen := at[id]; seen {
			rows[i].Through = append(rows[i].Through, through)
			return
		}
		at[id] = len(rows)
		rows = append(rows, api.ReachRow{ID: id, Name: name, InEffect: true, Through: []api.ReachThrough{through}})
	}
	if ws, confined := person.ConfinedWorkspaceIn(tenant); confined {
		if department, known := names.departments[ws.String()]; known {
			add(department.ID.String(), department.Name, api.ReachThrough{Kind: api.ReachThroughDirect})
		}
	}
	for _, g := range names.memberOf[person.UserID.String()] {
		through := api.ReachThrough{Kind: api.ReachThroughGroup, Ref: g.ID.String(), Name: g.DisplayName}
		if department, filed := names.departments[g.WorkspaceID.String()]; filed && !g.WorkspaceID.IsZero() {
			add(department.ID.String(), department.Name, through)
			continue
		}
		add(g.ID.String(), g.DisplayName, through)
	}
	return rows
}

// throughGroup names a group: the department it is filed in (owner decision 2 of the wave:
// a department is its workspace and the group filed in it, and a person reads one word),
// or the group itself when it is filed nowhere.
func (n reachNames) throughGroup(group, grant string) api.ReachThrough {
	if n.lookup != nil {
		way := n.lookup("group", group)
		if way.Kind == "" {
			way.Kind, way.Ref = api.ReachThroughGroup, group
		}
		way.GrantID = grant
		return way
	}
	g, isGroup := n.groups[group]
	if department, known := n.departments[group]; !isGroup && known {
		// A grant to a department by its own id reaches the evaluator as the department's
		// group (Group::<department id>).
		return api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: grant, Ref: department.ID.String(), Name: department.Name}
	}
	if department, filed := n.departments[g.WorkspaceID.String()]; filed && !g.WorkspaceID.IsZero() {
		return api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: grant, Ref: department.ID.String(), Name: department.Name}
	}
	return api.ReachThrough{Kind: api.ReachThroughGroup, GrantID: grant, Ref: group, Name: g.DisplayName}
}

// throughSubject names the subject of one deciding grant or assignment.
func (n reachNames) throughSubject(kind, ref, grant string) api.ReachThrough {
	switch kind {
	case "group", "user_group":
		return n.throughGroup(ref, grant)
	case "department":
		// A grant made to the department by its own id: the people in it and below it.
		if n.lookup != nil {
			way := n.lookup("workspace", ref)
			way.Kind, way.GrantID = api.ReachThroughDepartment, grant
			return way
		}
		department := n.departments[ref]
		return api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: grant, Ref: ref, Name: department.Name}
	case "role":
		return api.ReachThrough{Kind: api.ReachThroughRole, GrantID: grant, Name: ref}
	case "workspace":
		if n.lookup != nil {
			way := n.lookup(kind, ref)
			way.Kind, way.GrantID = api.ReachThroughDepartment, grant
			return way
		}
		if ref == "" {
			ref = model.DefaultWorkspaceSlug
		}
		department := n.departments[ref]
		return api.ReachThrough{Kind: api.ReachThroughDepartment, GrantID: grant, Ref: department.ID.String(), Name: department.Name}
	}
	// A grant that names the person, and any other shape (a free-form policy, an
	// assignment to an agent): it is what can be removed, and it names nobody else.
	return api.ReachThrough{Kind: api.ReachThroughDirect, GrantID: grant}
}

// orderedThrough puts the most specific way first and drops repeats.
func orderedThrough(through []api.ReachThrough) []api.ReachThrough {
	rank := map[string]int{api.ReachThroughDirect: 0, api.ReachThroughGroup: 1, api.ReachThroughDepartment: 2,
		api.ReachThroughDepartmentSessions: 3, api.ReachThroughRole: 4, api.ReachThroughEveryone: 5}
	sort.SliceStable(through, func(i, j int) bool { return rank[through[i].Kind] < rank[through[j].Kind] })
	return slices.Compact(through)
}

// roleOf is the way a thing comes to a person by their role alone.
func roleOf(person auth.Principal, tenant model.TenantID) api.ReachThrough {
	role, _ := person.RoleIn(tenant)
	if person.Superadmin {
		role = "superadmin"
	}
	return api.ReachThrough{Kind: api.ReachThroughRole, Name: role}
}

func (r reachReader) folders(ctx context.Context, tenant model.TenantID, person auth.Principal, names reachNames, door sessions.ReachDoor) ([]api.ReachRow, error) {
	reached, err := r.sess.FoldersReachedBy(ctx, tenant, person, door)
	if err != nil {
		return nil, err
	}
	rows := make([]api.ReachRow, 0, len(reached))
	for _, f := range reached {
		row := api.ReachRow{ID: f.Ref, Name: f.Name, Access: "read", InEffect: true}
		if f.Work {
			row.Access = "work"
		}
		for _, grant := range f.Because {
			// Only a stored grant can be removed by its ID. A policy identifier
			// from the evaluator is local to that compiled policy set.
			row.Through = append(row.Through, names.throughSubject(grant.Subject.Kind, grant.Subject.Ref, grant.GrantID))
		}
		if len(row.Through) == 0 {
			// No grant decided: the person's role in the organization reads the folder.
			row.Through = []api.ReachThrough{roleOf(person, tenant)}
		}
		row.Through = orderedThrough(row.Through)
		rows = append(rows, row)
	}
	return rows, nil
}

func (r reachReader) providers(ctx context.Context, tenant model.TenantID, person auth.Principal, names reachNames) ([]api.ReachRow, error) {
	profiles, err := r.sess.SharedProfilesUsableBy(ctx, tenant, person)
	if err != nil {
		return nil, err
	}
	// A provider key a profile already runs on is named by its profiles; a key with none yet
	// (an assignment made before any session) is named once per tool it can run.
	covered := make(map[string]bool, len(profiles))
	rows := make([]api.ReachRow, 0, len(profiles))
	addThrough := func(row *api.ReachRow, vias []providerReachVia, byRole bool) {
		for _, via := range vias {
			row.Through = append(row.Through, names.throughSubject(via.ScopeTree, via.ScopeRef, via.ID))
		}
		switch {
		case len(row.Through) > 0:
		case byRole:
			row.Through = []api.ReachThrough{roleOf(person, tenant)}
		default:
			row.Through = []api.ReachThrough{{Kind: api.ReachThroughEveryone}}
		}
		row.Through = orderedThrough(row.Through)
	}
	for _, profile := range profiles {
		if profile.ProviderRecordRef != "" {
			covered[profile.ProviderRecordRef] = true
		}
		name := profile.AccountName
		if name == "" {
			name = profile.DisplayName
		}
		if name == "" {
			name = profile.Ref
		}
		row := api.ReachRow{ID: profile.Ref, Name: name, Tool: profile.Driver, InEffect: true}
		// The three questions the launch asks of the assignments, in its order: the profile,
		// the provider key it runs on, then its tool. An assignment that matched is the way;
		// a role that opened a limited one is the role; with neither, nobody was named and
		// everyone has it.
		vias, byRole, err := r.scopes.resolveProviderReach(ctx, tenant, person, profile.Ref, profile.ProviderRecordRef, profile.Driver)
		if err != nil {
			return nil, err
		}
		addThrough(&row, vias, byRole)
		rows = append(rows, row)
	}
	records, err := r.sess.SharedProviderRecordsUsableBy(ctx, tenant, person)
	if err != nil {
		return nil, err
	}
	for _, rr := range records {
		if covered[rr.Record.Ref] {
			continue
		}
		name := rr.Record.DisplayName
		if name == "" {
			name = rr.Record.Kind
		}
		if name == "" {
			name = rr.Record.Ref
		}
		for _, driver := range rr.Drivers {
			row := api.ReachRow{ID: rr.Record.Ref + ":" + driver, Name: name, Tool: driver, InEffect: true}
			vias, byRole, err := r.scopes.resolveProviderReach(ctx, tenant, person, "", rr.Record.Ref, driver)
			if err != nil {
				return nil, err
			}
			addThrough(&row, vias, byRole)
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// mcpServers lists the servers the session side gives every session the person starts,
// by its own rule (assignedToSession): a server whose reach is everyone, and a server with a
// target that names the person or a group they are in now (mcpTargetsNaming, with who they
// are read as a session's launcher is, MCPGatewayStore.Launcher). A target of a folder, a
// workspace or a template reaches only the sessions started there and is not a row of a
// person.
func (r reachReader) mcpServers(ctx context.Context, tenant model.TenantID, person auth.Principal, names reachNames) ([]api.ReachRow, error) {
	mcp := r.mcp()
	// A roster the operator's file owns gives a session no managed server
	// (ConfigureSessionMCP): nobody reaches one.
	if mcp == nil || mcp.source != "store" {
		return nil, nil
	}
	snapshot, err := mcp.store.Get(ctx, tenant)
	if err != nil {
		return nil, err
	}
	var (
		who  *auth.MCPLauncher
		rows []api.ReachRow
	)
	for _, server := range snapshot.Servers {
		if !server.Enabled {
			continue
		}
		var through []api.ReachThrough
		switch {
		case server.Reach == auth.MCPReachEveryone:
			through = []api.ReachThrough{{Kind: api.ReachThroughEveryone}}
		case slices.ContainsFunc(server.Targets, mcpHonoredPersonTarget):
			if who == nil {
				current, err := mcp.store.Launcher(ctx, tenant, person.UserID)
				if err != nil {
					return nil, err
				}
				who = &current
			}
			for _, target := range mcpTargetsNaming(server, *who, person.UserID) {
				// The grant is the server's target list, edited on the server.
				through = append(through, names.throughSubject(target.Kind, target.ID, server.ID))
			}
		}
		if len(through) > 0 {
			rows = append(rows, api.ReachRow{ID: server.ID, Name: server.Name, InEffect: true, Through: orderedThrough(through)})
		}
	}
	return rows, nil
}

// departmentsAnswered reports whether the running edition covers Business, the edition of
// local groups and departments (EDITIONS.md I8).
func departmentsAnswered() bool {
	return thisEdition.grantEdition != nil && license.EditionCovers(thisEdition.grantEdition(), license.EditionBusiness)
}

// reachThroughPeople is a Business half of the reach read (api.ReachBusiness) that answers a
// group's and a department's reach from what their people reach, so it asks the same
// modules this reader asks, by the same rules: a launch's own questions, for each person's
// own principal. The composition root hands it the person's reader once, before the server
// is built (bindReachBusiness); nothing else reaches it, and a Business half that does not
// implement it is wired unchanged.
type reachThroughPeople interface {
	api.ReachBusiness
	askPeopleThrough(reachReader)
}

// bindReachBusiness gives business the person's reader when it asks for one, and returns it.
// nil stays nil.
func bindReachBusiness(business api.ReachBusiness, people reachReader) api.ReachBusiness {
	if through, ok := business.(reachThroughPeople); ok {
		through.askPeopleThrough(people)
	}
	return business
}
