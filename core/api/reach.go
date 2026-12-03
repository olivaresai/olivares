// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// WHAT A PERSON OR A DEPARTMENT REACHES (journey 9).
//
// GET /v1/console/reach?subject_kind=user|group|department&subject_ref=<id> answers one
// question: what does this subject reach, and through which grant. The answer is lists of
// names, each row with what the subject may do with the thing and the grant, the group, the
// department or the role it comes through. It decides nothing itself: every row is the
// answer of the code that enforces that kind of thing, asked for the subject (ReachReader,
// which the composition root fills because only it can ask every module), so the read
// cannot say something enforcement does not do.
//
// What is never in it: a secret's value, a credential or a reference to one, a token, the
// address or the stored parameters of a connection, and what is a person's own (their
// personal folder, their own vault, their own sign-in to a tool).
//
// Who reads it is one function, reachView, asked by the route and applied to every list of
// the answer. Every subject's reach is read by an administrator of
// people (user:read), and each list only by a viewer who holds the permission of the page
// where that kind of thing is administered. A subject that does not exist, a person outside
// the viewer's scope, a department the viewer does not administer and a subject of another
// organization answer alike: the same 404, with nothing that tells them apart.
//
// Editions (EDITIONS.md): a person's reach opens at the edition of the route's row in
// placedRoutes; a group's and a department's, and the lists of connections and shared
// vaults, are the Business half (ReachBusiness). Below its edition the read answers the
// edition refusal and stores nothing.

// errReachUnavailable: no ReachReader is wired.
var errReachUnavailable = errors.New("api: reach read unavailable")

// The kinds of subject the read takes.
const (
	ReachSubjectUser       = "user"
	ReachSubjectGroup      = "group"
	ReachSubjectDepartment = "department"
)

// The lists of an answer.
const (
	// ReachDepartments: the departments a person is in, each through the group that puts them
	// there (a group filed in no department is its own row), or the department they work within.
	ReachDepartments = "departments"
	ReachFolders     = "folders"
	ReachProviders   = "providers"
	ReachSecrets     = "secrets"
	ReachMCPServers  = "mcp_servers"
	ReachConnections = "connections"
	ReachVaults      = "vaults"
)

// How a thing comes to the subject.
const (
	// ReachThroughDirect: a grant, an assignment or a target that names the person.
	ReachThroughDirect = "direct"
	// ReachThroughGroup: a group the person is in; Ref and Name are the group's.
	ReachThroughGroup = "group"
	// ReachThroughDepartment: the people of a department; Ref and Name are the department's.
	ReachThroughDepartment = "department"
	// ReachThroughDepartmentSessions: the sessions started in a department's folders.
	ReachThroughDepartmentSessions = "department_sessions"
	// ReachThroughRole: the person's role in the organization; Name is the role.
	ReachThroughRole = "role"
	// ReachThroughEveryone: nobody was named, so every person or every session has it.
	ReachThroughEveryone = "everyone"
)

// The states of a person.
const (
	ReachStateActive    = "active"
	ReachStateSuspended = "suspended"
	ReachStateRemoved   = "removed"
)

// The capability key and title of the Business half's edition refusal. The Engineer refusal
// of a person's reach is the placedRoutes row of /v1/console/reach (edition_routes.go), which
// scripts/check-edition-export.py reads and so holds as string literals.
const (
	reachBusinessCapability = "reach-read-departments"
	reachBusinessTitle      = "Seeing what a group or a department can reach"
)

// ReachSubject names who the question is about.
type ReachSubject struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// ReachSubjectInfo is the subject as the answer names it.
type ReachSubjectInfo struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Name string `json:"name,omitempty"`
	// State is set for a person: active, suspended or removed. A suspended or removed
	// person reaches nothing, so their lists are empty.
	State string `json:"state,omitempty"`
	// HasPeople is set for a group and a department: false when nobody is in it.
	HasPeople *bool `json:"has_people,omitempty"`
}

// ReachThrough is one way a row comes to the subject.
type ReachThrough struct {
	Kind string `json:"kind"`
	// InEffect says whether this particular way grants access now.
	InEffect bool `json:"in_effect"`
	// Edition is the edition of this way, independent of the running license.
	Edition string `json:"edition"`
	// GrantID is the stored grant, assignment or target that can be removed, when one decides.
	GrantID string `json:"grant_id,omitempty"`
	// Ref and Name are the group's, the department's or the role's.
	Ref  string `json:"ref,omitempty"`
	Name string `json:"name,omitempty"`
}

// ReachRow is one thing the subject reaches. It carries names only.
type ReachRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Label is what a secret is for, in words a person reads, when its registration gave
	// one. A client shows it in place of the name.
	Label string `json:"label,omitempty"`
	// Access is what the subject may do: read or work on a folder, read or edit in a vault.
	Access string `json:"access,omitempty"`
	// Tool is the AI tool of a provider row.
	Tool string `json:"tool,omitempty"`
	// Kind is the kind of a connection in words a client translates: database, ssh, api, port.
	Kind string `json:"kind,omitempty"`
	// InEffect is false for a row a higher edition stored and this edition does not apply.
	InEffect bool `json:"in_effect"`
	// Through lists every way the row comes to the subject, the most specific first.
	Through []ReachThrough `json:"through"`
}

// ReachClosed names a list this edition does not answer, with the edition that does.
type ReachClosed struct {
	List    string `json:"list"`
	Edition string `json:"edition"`
}

// ReachAnswer is the answer. A list the viewer may not read, or that this edition does not
// answer, is absent; a list that is present and empty means the subject reaches none.
type ReachAnswer struct {
	Subject     ReachSubjectInfo `json:"subject"`
	Departments []ReachRow       `json:"departments,omitzero"`
	Folders     []ReachRow       `json:"folders,omitzero"`
	Providers   []ReachRow       `json:"providers,omitzero"`
	Secrets     []ReachRow       `json:"secrets,omitzero"`
	MCPServers  []ReachRow       `json:"mcp_servers,omitzero"`
	Connections []ReachRow       `json:"connections,omitzero"`
	Vaults      []ReachRow       `json:"vaults,omitzero"`
	// Closed lists what a higher edition adds to this answer.
	Closed []ReachClosed `json:"closed"`
}

// list returns the named list of the answer.
func (a *ReachAnswer) list(name string) *[]ReachRow {
	switch name {
	case ReachDepartments:
		return &a.Departments
	case ReachFolders:
		return &a.Folders
	case ReachProviders:
		return &a.Providers
	case ReachSecrets:
		return &a.Secrets
	case ReachMCPServers:
		return &a.MCPServers
	case ReachConnections:
		return &a.Connections
	case ReachVaults:
		return &a.Vaults
	}
	return nil
}

// ReachList is one list a reader answers, with what a viewer who is not the subject must
// hold to read it: the permission of the page where that kind of thing is administered.
type ReachList struct {
	Name       string
	Permission auth.Permission
	// Organization marks a list that is the organization's own inventory: an administrator
	// confined to one department does not read it.
	Organization bool
	// Deployment marks a list whose page only the system administrator opens (a server
	// administrator not confined to a department): nobody else reads it of someone else.
	Deployment bool
}

// ReachReader answers a person's reach. The composition root implements it: each list is
// the answer of the module that enforces it, asked for the person's own principal.
type ReachReader interface {
	// Lists are the lists this reader answers.
	Lists() []ReachList
	// PersonReach answers the named lists for person, each as a non-nil slice.
	PersonReach(ctx context.Context, tenant model.TenantID, person auth.Principal, lists []string) (map[string][]ReachRow, error)
}

// ReachBusiness is the Business half of the read: a group's and a department's reach, and
// the lists Business holds for a person. nil, or a license that does not cover it, answers
// the edition refusal for a group and a department and leaves those lists out.
type ReachBusiness interface {
	ReachReader
	// Licensed reports whether the live license covers the Business half now.
	Licensed() bool
	// Within reports whether subject lies in the department an administrator is confined
	// to: the department itself, one below it, a group filed in it or a person of it.
	Within(ctx context.Context, tenant model.TenantID, department model.ID, subject ReachSubject) (bool, error)
	// SubjectReach answers the named lists for a group or a department. found is false
	// for a subject the organization does not have.
	SubjectReach(ctx context.Context, tenant model.TenantID, subject ReachSubject, lists []string) (answer ReachAnswer, found bool, err error)
}

// reachView is what one viewer may read of one subject's reach: the lists, by name. The
// zero value reads nothing.
type reachView struct{ lists []string }

func (v reachView) reads(list string) bool { return slices.Contains(v.lists, list) }

// keep drops from the answer every list the view does not read, whoever filled it.
func (v reachView) keep(a *ReachAnswer) {
	for _, name := range []string{ReachDepartments, ReachFolders, ReachProviders, ReachSecrets, ReachMCPServers, ReachConnections, ReachVaults} {
		if !v.reads(name) {
			*a.list(name) = nil
		} else {
			completeReachThrough(name, *a.list(name))
		}
	}
}

// Readers of a uniformly active or inactive row (including the Business reader)
// can leave the edition unset. Mixed rows declare the state of each grant at its source.
func completeReachThrough(list string, rows []ReachRow) {
	for _, row := range rows {
		for i := range row.Through {
			way := &row.Through[i]
			if way.Edition == "" {
				way.Edition = reachThroughEdition(list, *way)
				way.InEffect = row.InEffect
			}
		}
	}
}

func reachThroughEdition(list string, way ReachThrough) string {
	switch list {
	case ReachFolders:
		if way.Kind == ReachThroughRole && way.GrantID == "" && way.Name != "member" {
			return license.EditionCommunity // T7: the role can use shared folders
		}
		if way.Kind == ReachThroughDirect {
			return license.EditionEngineer // T8
		}
	case ReachProviders:
		if way.Kind == ReachThroughEveryone {
			return license.EditionEngineer // P5; assignments are P12
		}
	case ReachSecrets:
		if way.Kind == ReachThroughDirect {
			return license.EditionEngineer // X4; group and department grants are X6
		}
	case ReachMCPServers:
		return license.EditionEngineer // R14
	}
	return license.EditionBusiness // T9, I8–I10, P12, X6–X8
}

// reachLists are the lists the wired readers answer, the Business ones only while the
// license covers them.
func (s *Server) reachLists() []ReachList {
	var out []ReachList
	if s.reach != nil {
		out = append(out, s.reach.Lists()...)
	}
	if s.reachBusinessLicensed() {
		out = append(out, s.reachBusiness.Lists()...)
	}
	return out
}

func (s *Server) reachBusinessLicensed() bool {
	return s.reachBusiness != nil && s.reachBusiness.Licensed()
}

// reachView is the one decision of who reads what about a subject's reach. Every route of
// the read asks it before anything about the subject is looked up, and every list of an
// answer passes through its result (reachView.keep), so a list added later is refused
// until it is named here.
//
//   - A session or an agent reads nothing: the read is for people.
//   - Every subject's reach is read by an administrator of people of that organization
//     (user:read). An administrator confined to one department reads only what lies within
//     it, which the Business half answers; without it, nothing.
//   - Of that reach, each list is read only with the permission of the page where its kind
//     is administered, and an organization-wide list never by a confined administrator.
func (s *Server) reachView(ctx context.Context, viewer auth.Principal, tenant model.TenantID, subject ReachSubject) (reachView, error) {
	none := reachView{}
	if viewer.UserID.IsZero() || viewer.AgentIdentity != "" || viewer.SessionIdentity != "" {
		return none, nil
	}
	if !viewer.Superadmin && !viewer.IsMember(tenant) {
		return none, nil
	}
	// These are questions about what to show, not decisions about the request: they leave
	// no authorization record (a person refused here is answered 404, not 403).
	probe := auth.WithAuthorizationRecording(ctx, nil)
	holds := func(permission auth.Permission) bool {
		return s.Admits(probe, auth.Request{Principal: viewer, Tenant: tenant, Permission: permission, Resource: auth.ResourceFor(permission)})
	}
	if !holds("user:read") {
		return none, nil
	}
	department, confined := viewer.ConfinedWorkspaceIn(tenant)
	if confined {
		if !s.reachBusinessLicensed() {
			return none, nil
		}
		within, err := s.reachBusiness.Within(ctx, tenant, department, subject)
		if err != nil || !within {
			return none, err
		}
	}
	view := reachView{}
	for _, list := range s.reachLists() {
		if confined && list.Organization {
			continue
		}
		if list.Deployment && (confined || !viewer.Superadmin) {
			continue
		}
		if holds(list.Permission) {
			view.lists = append(view.lists, list.Name)
		}
	}
	return view, nil
}

// parseReachSubject reads the question. The string is the 400 message: it speaks of the
// shape only, so it tells nothing about who exists.
func parseReachSubject(r *http.Request) (ReachSubject, string) {
	q := r.URL.Query()
	subject := ReachSubject{Kind: strings.TrimSpace(q.Get("subject_kind")), Ref: strings.TrimSpace(q.Get("subject_ref"))}
	if !slices.Contains([]string{ReachSubjectUser, ReachSubjectGroup, ReachSubjectDepartment}, subject.Kind) {
		return subject, "subject_kind must be user, group or department"
	}
	// An id, never an email or a name: a guessable key would make the 404 tell who exists.
	if id, err := model.ParseID(subject.Ref); err != nil || id.IsZero() || id.String() != subject.Ref {
		return subject, "subject_ref must be the id of the person, the group or the department"
	}
	return subject, ""
}

// handleReach serves GET /v1/console/reach.
func (s *Server) handleReach(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	// An answer that depends on who asks is not for a cache.
	for name, value := range NoStoreResponseHeaders() {
		w.Header().Set(name, value)
	}
	tenant, err := s.resolveTenant(r, mc.Principal)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	subject, bad := parseReachSubject(r)
	if bad != "" {
		// Only an administrator of people receives query validation details.
		if !s.Admits(r.Context(), auth.Request{Principal: mc.Principal, Tenant: tenant, Permission: "user:read", Resource: auth.ResourceFor("user:read")}) {
			s.writeError(w, r, errForbidden)
			return
		}
		s.badRequest(w, r, bad)
		return
	}
	if s.reach == nil {
		s.writeError(w, r, errReachUnavailable)
		return
	}
	// The edition of a group's and a department's reach, answered before anything about
	// the subject is read, so the refusal is the same for one that exists and one that
	// does not.
	if subject.Kind != ReachSubjectUser && !s.reachBusinessLicensed() {
		writeJSON(w, http.StatusForbidden, EditionRefusalBody(NewEditionRequired(license.EditionBusiness, reachBusinessCapability, reachBusinessTitle)))
		return
	}
	view, err := s.reachView(r.Context(), mc.Principal, tenant, subject)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if len(view.lists) == 0 {
		s.writeError(w, r, store.ErrNotFound)
		return
	}
	answer, found, err := s.readReach(r.Context(), tenant, subject, view)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !found {
		s.writeError(w, r, store.ErrNotFound)
		return
	}
	view.keep(&answer)
	answer.Closed = []ReachClosed{}
	if !s.reachBusinessLicensed() {
		answer.Closed = []ReachClosed{{List: ReachConnections, Edition: license.EditionBusiness}, {List: ReachVaults, Edition: license.EditionBusiness}}
	}
	// The departments a person is in are Business too (EDITIONS.md I8): below Business, where no
	// reader answers them, the answer names them closed.
	if !s.reachBusinessLicensed() && !slices.ContainsFunc(s.reachLists(), func(l ReachList) bool { return l.Name == ReachDepartments }) {
		answer.Closed = append(answer.Closed, ReachClosed{List: ReachDepartments, Edition: license.EditionBusiness})
	}
	writeJSON(w, http.StatusOK, answer)
}

// readReach reads the lists the view names. found is false for a subject the organization
// does not have.
func (s *Server) readReach(ctx context.Context, tenant model.TenantID, subject ReachSubject, view reachView) (ReachAnswer, bool, error) {
	if subject.Kind != ReachSubjectUser {
		answer, found, err := s.reachBusiness.SubjectReach(ctx, tenant, subject, view.lists)
		answer.Subject.Kind, answer.Subject.Ref = subject.Kind, subject.Ref
		return answer, found, err
	}
	info, person, found, err := s.reachPerson(ctx, tenant, model.ID(subject.Ref))
	if err != nil || !found {
		return ReachAnswer{}, false, err
	}
	answer := ReachAnswer{Subject: info}
	readers := []ReachReader{s.reach}
	if s.reachBusinessLicensed() {
		readers = append(readers, s.reachBusiness)
	}
	for _, reader := range readers {
		var names []string
		for _, list := range reader.Lists() {
			if view.reads(list.Name) {
				names = append(names, list.Name)
			}
		}
		rows := map[string][]ReachRow{}
		// A suspended or a removed person reaches nothing: the authorizer refuses them
		// before any grant is read, so no module is asked.
		if info.State == ReachStateActive && len(names) > 0 {
			if rows, err = reader.PersonReach(ctx, tenant, person, names); err != nil {
				return ReachAnswer{}, false, err
			}
		}
		for _, name := range names {
			if list := answer.list(name); list != nil {
				*list = append([]ReachRow{}, rows[name]...)
			}
		}
	}
	return answer, true, nil
}

// reachPerson resolves a person of the organization and builds the principal their own
// sign-in would carry (auth.PrincipalForUser: the stored role and groups, never anything
// the caller says), at the assurance a launch needs. found is false for an id the
// organization does not know: no account, an account of another organization, or one that
// was never a member here.
func (s *Server) reachPerson(ctx context.Context, tenant model.TenantID, id model.ID) (ReachSubjectInfo, auth.Principal, bool, error) {
	info := ReachSubjectInfo{Kind: ReachSubjectUser, Ref: id.String(), State: ReachStateActive}
	person, active, err := s.authr.PrincipalForUser(ctx, id.String(), auth.AAL1)
	if err != nil {
		return info, auth.Principal{}, false, err
	}
	if active {
		info.Name = person.DisplayName
	}
	// A member in good standing reaches what their grants give, whatever an earlier
	// removal left in the record.
	member := active && (person.Superadmin || person.IsMember(tenant))
	if member && !person.ExcludedFrom(tenant) {
		return info, person, true, nil
	}
	standing, err := s.standing.Standing(ctx, tenant, []model.ID{id})
	if err != nil {
		return info, auth.Principal{}, false, err
	}
	// A person removed from this organization: the record of the removal is this
	// organization's own, so its administrators may know of it.
	if st := standing[id]; st.Exists && st.Retirement != "" && st.Retirement != model.RetirementLifted {
		info.State = ReachStateRemoved
		return info, auth.Principal{}, true, nil
	}
	if !member {
		return info, auth.Principal{}, false, nil
	}
	// Excluded with no removal on record: the organization suspended them.
	info.State = ReachStateSuspended
	return info, person, true, nil
}
