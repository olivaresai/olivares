// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The session tools reach a person's own sessions and nothing else (session_agent_reach.go),
// start sessions within bounds and tell the starter what they did (session_delegation.go).
// The fixture is peerOwnerFixture: Luis's sending session, Luis's second session and Ana's
// session, all live in one folder, Luis and Ana both Editors.

// people is the fixture's two people as their launcher principals.
func (x *peerOwnerFixture) people(t *testing.T) (luis, ana auth.Principal) {
	t.Helper()
	authr := auth.NewAuthenticator(x.f.h.st, nil)
	luis, err := authr.Authenticate(t.Context(), x.luis)
	if err != nil {
		t.Fatal(err)
	}
	if ana, err = authr.Authenticate(t.Context(), x.ana); err != nil {
		t.Fatal(err)
	}
	return luis, ana
}

func agentStatus(err error) int {
	status, _ := AgentStatusCode(err)
	return status
}

// started records that the calling session started run, as its delegation of one does.
func (x *peerOwnerFixture) started(t *testing.T, run string) {
	t.Helper()
	grant := AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}
	if err := x.f.h.m.RecordAgentStart(t.Context(), x.f.tenant, x.session, grant, run, AgentRelationChild); err != nil {
		t.Fatal(err)
	}
}

// approvedRead reads a session the calling one did not start: refused, with the session to
// approve, until a person approves it.
func (x *peerOwnerFixture) approvedRead(t *testing.T, launcher auth.Principal, ref string) (AgentSession, error) {
	t.Helper()
	_, err := x.f.h.m.AgentSession(t.Context(), x.f.tenant, x.session, launcher, ref, false)
	var ask *AgentReachApproval
	if !errors.As(err, &ask) || agentStatus(err) != http.StatusForbidden {
		t.Fatalf("a read of %s nobody approved = %v; want 403 naming the session to approve", ref, err)
	}
	s, err := x.f.h.m.AgentSession(WithAgentReachApproved(t.Context(), ask), x.f.tenant, x.session, launcher, ref, false)
	if err == nil && s.RunRef != ask.Target.RunRef {
		t.Fatalf("a read of %s asked about %s and read %s", ref, ask.Target.RunRef, s.RunRef)
	}
	return s, err
}

// agentAudit lists the audit events of one action.
func agentAudit(t *testing.T, st store.Store, tenant model.TenantID, action string) []model.AuditEvent {
	t.Helper()
	var out []model.AuditEvent
	ctx := context.Background()
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if ev.Action == action {
				out = append(out, ev)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// agentAuditText is agentAudit's stored metadata: what an event that is read back leaves out.
func agentAuditText(t *testing.T, st store.Store, tenant model.TenantID, action string) []string {
	t.Helper()
	var out []string
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		return sc.Audit().(store.ActionWalker).WalkAction(t.Context(), action, func(_ model.AuditEvent, meta string) error {
			out = append(out, meta)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestASessionListsItsLaunchersOwnSessionsAndNoOneElses(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, ana := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	// Unasked, a session lists itself and what it started: here nothing.
	page, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{IncludeDelegated: true})
	if err != nil || len(page.Items) != 1 || page.Items[0].RunRef != x.f.run {
		t.Fatalf("the list nobody approved = %+v, %v; want the calling session alone", page.Items, err)
	}
	var ask *AgentReachApproval
	if _, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{All: true}); !errors.As(err, &ask) || ask.Target.RunRef != "" {
		t.Fatalf("the list of all of Luis's sessions nobody approved = %v; want it to wait for a person", err)
	}
	approved := WithAgentReachApproved(t.Context(), ask)
	page, err = m.AgentSessions(approved, tenant, x.session, luis, AgentSessionFilter{All: true, IncludeDelegated: true})
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, s := range page.Items {
		refs = append(refs, s.RunRef)
		if s.RunRef == x.f.run && !s.Self {
			t.Error("the calling session is not marked self")
		}
		if s.ConsolePath == "" || s.Tool == "" || s.Status == "" {
			t.Errorf("a listed session lacks what the tool promises: %+v", s)
		}
	}
	if !slices.Contains(refs, x.f.run) || !slices.Contains(refs, x.luisPeer) {
		t.Fatalf("Luis's own sessions are not listed: %v", refs)
	}
	if slices.Contains(refs, x.anaRun) {
		t.Fatalf("Ana's session is listed to Luis's session: %v", refs)
	}
	// Business oversight changes nothing for a session's own list: it is its launcher's.
	x.f.h.m.rt.SteerOthers = steerOthersLicensed
	page, err = m.AgentSessions(approved, tenant, x.session, luis, AgentSessionFilter{All: true, Query: x.anaRun})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("a search for Ana's run_ref under oversight = %+v, %v; want nothing", page.Items, err)
	}
	// One page at a time: a limit of one answers one session and a cursor to the rest.
	first, err := m.AgentSessions(approved, tenant, x.session, luis, AgentSessionFilter{All: true, Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := m.AgentSessions(approved, tenant, x.session, luis, AgentSessionFilter{All: true, Limit: 1, Cursor: first.Next})
	if err != nil || len(second.Items) != 1 || second.Items[0].RunRef == first.Items[0].RunRef {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	// The session runs for Luis: Ana's credential in its place reaches nothing.
	if _, err := m.AgentSessions(t.Context(), tenant, x.session, ana, AgentSessionFilter{}); agentStatus(err) != http.StatusForbidden {
		t.Fatalf("Luis's session run as Ana lists = %v, want 403", err)
	}
	// A credential of an older generation of the session reaches nothing either.
	stale := x.session
	stale.SessionFence++
	if _, err := m.AgentSessions(t.Context(), tenant, stale, luis, AgentSessionFilter{}); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("a stale generation lists = %v, want unauthenticated", err)
	}
	if _, err := m.AgentSessions(t.Context(), tenant, x.session, luis, AgentSessionFilter{Status: "sleeping"}); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("an unknown status = %v, want 400", err)
	}
}

// The console's Copy reference gives the tool's conversation id. A session pasting it to an
// agent tool reaches that session as by its run_ref, the newest run of the conversation, and
// another person's conversation answers as one that is not there.
func TestASessionReachesItsLaunchersSessionByTheCopiedReference(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	luisConversation, anaConversation := "996e898c-f331-455d-81da-f7c3c115c03e", "5b0c2a4e-77d1-4f0e-9d1c-0a8e5f1b2c3d"
	setRunColumns(t, m, tenant, x.luisPeer, model.Record{colClaudeSessionID: luisConversation})
	setRunColumns(t, m, tenant, x.anaRun, model.Record{colClaudeSessionID: anaConversation})
	s, err := x.approvedRead(t, luis, luisConversation)
	if err != nil || s.RunRef != x.luisPeer {
		t.Fatalf("Luis's session by its copied reference = %+v, %v", s, err)
	}
	if _, err := m.AgentSession(t.Context(), tenant, x.session, luis, strings.ToUpper(anaConversation), false); agentStatus(err) != http.StatusNotFound {
		t.Fatalf("Ana's session by its copied reference = %v, want the concealed 404", err)
	}
	if _, err := m.AgentSession(t.Context(), tenant, x.session, luis, anaConversation, false); agentStatus(err) != http.StatusNotFound {
		t.Fatalf("Ana's session by its copied reference = %v, want the concealed 404", err)
	}
	if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, anaConversation, "hello", AgentSendQueue, false); agentStatus(err) != http.StatusNotFound {
		t.Fatalf("a send to Ana's session by its copied reference = %v, want the concealed 404", err)
	}
}

// authorizeSpy records whom the work authorizer is asked for, and about which resource.
type authorizeSpy struct {
	WorkAuthorizer
	mu    sync.Mutex
	asked []string
}

func (s *authorizeSpy) Authorize(ctx context.Context, req auth.Request) auth.Decision {
	s.mu.Lock()
	s.asked = append(s.asked, req.Principal.UserID.String()+" "+req.Resource.ID)
	s.mu.Unlock()
	return s.WorkAuthorizer.Authorize(ctx, req)
}

func (s *authorizeSpy) askedFor(who auth.Principal, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.asked, who.UserID.String()+" "+id)
}

// startAs starts one more session in the sender's folder, recorded as who's and as the
// tool's conversation id (newSessionPeer reads the sender as the administrator, whose it
// no longer is here).
func (x *peerOwnerFixture) startAs(t *testing.T, who auth.Principal, conversation string) string {
	t.Helper()
	m, tenant := x.f.h.m, x.f.tenant
	sender, err := m.loadRun(t.Context(), tenant, x.f.run)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := auth.NewSystemOperator("test:peer-runtime", "start sessions of named people in the sender's folder")
	if err != nil {
		t.Fatal(err)
	}
	profile := x.f.h.doJSON("POST", "/v1/m/sessions/provider-profiles", x.f.admin, map[string]any{
		"driver": "claude", "config_home": t.TempDir(), "user_home": t.TempDir(),
	}, tenantHdr(tenant))
	if profile.code != http.StatusCreated {
		t.Fatalf("profile = %d %s", profile.code, profile.raw)
	}
	run, err := m.createRun(t.Context(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actor.Actor(), ActorKind: model.ActorSystem,
		WorkspaceRef: sender.String(colWorkspaceRef), ProviderProfileRef: profile.body["profile_ref"].(string),
	})
	if err != nil {
		t.Fatal(err)
	}
	setRunColumns(t, m, tenant, run.RunRef, model.Record{colRunLauncherUserID: who.UserID.String(), colClaudeSessionID: conversation})
	return run.RunRef
}

// A tool's conversation id is the tool's, and another person's run may record the same one.
// A copied reference is looked up among the launcher's own sessions only: another person's
// newer run with that id neither hides the launcher's session nor is asked about (no
// authorization is asked of another person's session, by any reference), the newest of
// the launcher's own runs of the conversation is the one named, and every tool's id shape
// is taken, OpenCode's ses_ ids too.
func TestACopiedReferenceIsLookedUpAmongTheLaunchersOwnSessions(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, ana := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	rowID := func(runRef string) string {
		t.Helper()
		rec, err := m.loadRun(t.Context(), tenant, runRef)
		if err != nil {
			t.Fatal(err)
		}
		return rec.String(model.ColID)
	}
	shared := "996e898c-f331-455d-81da-f7c3c115c03e"
	setRunColumns(t, m, tenant, x.luisPeer, model.Record{colClaudeSessionID: shared})
	anaNewer := x.startAs(t, ana, shared)
	if s, err := x.approvedRead(t, luis, shared); err != nil || s.RunRef != x.luisPeer {
		t.Fatalf("Luis's session by its copied reference, beside Ana's newer run of the same id = %+v, %v; want %s", s, err, x.luisPeer)
	}

	spy := &authorizeSpy{WorkAuthorizer: m.WorkAuthorizer}
	m.WorkAuthorizer = spy
	t.Cleanup(func() { m.WorkAuthorizer = spy.WorkAuthorizer })
	anaOnly := "5b0c2a4e-77d1-4f0e-9d1c-0a8e5f1b2c3d"
	setRunColumns(t, m, tenant, x.anaRun, model.Record{colClaudeSessionID: anaOnly})
	for _, ref := range []string{anaOnly, x.anaRun, x.anaSID} {
		if _, err := m.AgentSession(t.Context(), tenant, x.session, luis, ref, false); agentStatus(err) != http.StatusNotFound {
			t.Fatalf("Ana's session by %s = %v, want the concealed 404", ref, err)
		}
		if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, ref, "hello", AgentSendQueue, false); agentStatus(err) != http.StatusNotFound {
			t.Fatalf("a send to Ana's session by %s = %v, want the concealed 404", ref, err)
		}
	}
	for _, run := range []string{x.anaRun, anaNewer} {
		if spy.askedFor(luis, rowID(run)) {
			t.Fatalf("the authorizer was asked about Ana's run %s on Luis's behalf", run)
		}
	}

	luisNewer := x.startAs(t, luis, shared)
	if s, err := x.approvedRead(t, luis, shared); err != nil || s.RunRef != luisNewer {
		t.Fatalf("Luis's session by its copied reference = %+v, %v; want his newest run of it, %s", s, err, luisNewer)
	}
	openCode := x.startAs(t, luis, "ses_2c8f9a1b2c3d4e5f6a7b8c9d0e")
	if s, err := x.approvedRead(t, luis, "ses_2c8f9a1b2c3d4e5f6a7b8c9d0e"); err != nil || s.RunRef != openCode {
		t.Fatalf("Luis's OpenCode session by its copied reference = %+v, %v; want %s", s, err, openCode)
	}
	for ref, want := range map[string]bool{
		shared: true, "ses_2c8f9a1b2c3d4e5f6a7b8c9d0e": true, "thread-01HZX": true,
		"": false, "ses 2c8f": false, "ses_\t1": false, "osn_" + shared: false, "ses_\u00e9": false, strings.Repeat("a", 129): false,
	} {
		if got := conversationRef(ref); got != want {
			t.Fatalf("conversationRef(%q) = %v, want %v", ref, got, want)
		}
	}
}

// dataSpy records what a call does in the store under a context that carries dataSpyCall:
// each transaction it opens and each list it reads, by kind and filtered columns. The
// module's own work on other contexts is not recorded.
type dataSpy struct {
	api.ModuleData
	mu  sync.Mutex
	log []string
}

type dataSpyCall struct{}

func (d *dataSpy) note(ctx context.Context, what string) {
	if ctx.Value(dataSpyCall{}) == nil {
		return
	}
	d.mu.Lock()
	d.log = append(d.log, what)
	d.mu.Unlock()
}

// record runs call under a recorded context and returns what it did in the store.
func (d *dataSpy) record(call func(ctx context.Context)) []string {
	d.mu.Lock()
	d.log = nil
	d.mu.Unlock()
	call(context.WithValue(context.Background(), dataSpyCall{}, true))
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.log)
}

func (d *dataSpy) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	d.note(ctx, "view")
	return d.ModuleData.View(ctx, tenant, func(sc store.Scope) error { return fn(spyScope{sc, d}) })
}

func (d *dataSpy) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	d.note(ctx, "mutate")
	return d.ModuleData.Mutate(ctx, tenant, fn)
}

type spyScope struct {
	store.Scope
	d *dataSpy
}

func (s spyScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	repo, err := s.Scope.Ext(kind)
	if err != nil {
		return repo, err
	}
	return spyRepo{repo, s.d}, nil
}

type spyRepo struct {
	store.GenericRepo
	d *dataSpy
}

func (r spyRepo) List(ctx context.Context, q model.Query) ([]model.Record, model.Page, error) {
	columns := make([]string, 0, len(q.Filters))
	for _, f := range q.Filters {
		columns = append(columns, f.Column)
	}
	r.d.note(ctx, "list "+string(r.Descriptor().Kind)+" by "+strings.Join(columns, ","))
	return r.GenericRepo.List(ctx, q)
}

func (r spyRepo) Get(ctx context.Context, id model.ID) (model.Record, error) {
	r.d.note(ctx, "get "+string(r.Descriptor().Kind))
	return r.GenericRepo.Get(ctx, id)
}

// Another person's run_ref is looked up beside the launcher's own conversation ids, never
// instead of them. A session of Luis's whose tool recorded Ana's
// run_ref as its conversation id is the session that reference names for Luis, read and sent
// to; and Ana's run_ref costs Luis's session the same store work as a run_ref no run has,
// so no answer tells the two apart.
func TestAnotherPersonsRunRefNeitherHidesNorTellsApartTheLaunchersSession(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant

	// Installed after the fixture's sessions started; only calls under dataSpyCall are recorded.
	spy := &dataSpy{ModuleData: m.Data}
	m.Data = spy
	t.Cleanup(func() { m.Data = spy.ModuleData })
	missing := string(model.NewID())
	work := func(ref string) map[string][]string {
		out := map[string][]string{}
		out["session"] = spy.record(func(ctx context.Context) {
			if _, err := m.AgentSession(ctx, tenant, x.session, luis, ref, false); agentStatus(err) != http.StatusNotFound {
				t.Fatalf("Luis reading %s = %v, want the concealed 404", ref, err)
			}
		})
		out["send"] = spy.record(func(ctx context.Context) {
			if _, err := m.AgentDeliver(ctx, tenant, x.session, luis, ref, "hello", AgentSendQueue, false); agentStatus(err) != http.StatusNotFound {
				t.Fatalf("Luis sending to %s = %v, want the concealed 404", ref, err)
			}
		})
		return out
	}
	foreign, none := work(x.anaRun), work(missing)
	for _, call := range []string{"session", "send"} {
		if !slices.Equal(foreign[call], none[call]) {
			t.Fatalf("%s: store work for Ana's run_ref %q differs from a missing run_ref's %q", call, foreign[call], none[call])
		}
		conversation := "list " + string(runKind) + " by " + colRunLauncherUserID + "," + colClaudeSessionID
		if !slices.Contains(none[call], conversation) {
			t.Fatalf("%s: the launcher's own conversation ids were not looked up: %q", call, none[call])
		}
	}

	setRunColumns(t, m, tenant, x.luisPeer, model.Record{colClaudeSessionID: x.anaRun})
	if s, err := x.approvedRead(t, luis, x.anaRun); err != nil || s.RunRef != x.luisPeer {
		t.Fatalf("Luis's session whose conversation id is Ana's run_ref = %+v, %v; want %s", s, err, x.luisPeer)
	}
	if d, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.anaRun, "hello", AgentSendQueue, false); err != nil || d.RunRef != x.luisPeer {
		t.Fatalf("a send by Ana's run_ref that is Luis's conversation id = %+v, %v; want it in %s", d, err, x.luisPeer)
	}
}

// launcherConversationIndex is the index a copied reference is looked up through.
const launcherConversationIndex = "sessions_run_launcher_conversation_idx"

// beforeLauncherConversationIndex registers the schema as 1.0.0 declared it: the run table
// without launcherConversationIndex.
type beforeLauncherConversationIndex struct{ store.ExtensionRegistry }

func (r beforeLauncherConversationIndex) Register(d model.EntityDescriptor) error {
	if d.Kind == runKind {
		d.Indexes = slices.DeleteFunc(slices.Clone(d.Indexes), func(ix model.IndexSpec) bool { return ix.Name == launcherConversationIndex })
	}
	return r.ExtensionRegistry.Register(d)
}

func runIndexes(t *testing.T, be profileBackend) map[string]bool {
	t.Helper()
	return acctCatalog(t, be,
		"SELECT name FROM sqlite_schema WHERE type='index' AND tbl_name='sessions_run'",
		"SELECT indexname FROM pg_indexes WHERE tablename='sessions_run'")
}

// A store from before the index (1.0.0) gains it at its next boot on both engines, its runs
// as they were and found by launcher and conversation id.
func TestAStoreFromBeforeTheConversationIndexGainsItAtBoot(t *testing.T) {
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			ctx := context.Background()
			old := New()
			m, st := openProfileModule(t, be, func(reg store.ExtensionRegistry) error {
				return old.RegisterSchema(beforeLauncherConversationIndex{reg})
			})
			if runIndexes(t, be)[launcherConversationIndex] {
				t.Fatalf("the 1.0.0 schema has %s", launcherConversationIndex)
			}
			tenant := ensureTenant(t, st, "run-conversation-index-upgrade")
			ref, launcher, conversation := string(model.NewID()), string(model.NewID()), "996e898c-f331-455d-81da-f7c3c115c03e"
			if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				_, err = repo.Create(ctx, model.Record{colRunRef: ref, colTransport: string(TransportStreamJSON), colPermissionMode: "default",
					colIsolation: string(IsolationNative), colState: stateStopped, colLastEventSeq: int64(0),
					colRunLauncherUserID: launcher, colClaudeSessionID: conversation})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}

			m, st = openProfileModule(t, be, nil)
			defer st.Close() //nolint:errcheck
			if !runIndexes(t, be)[launcherConversationIndex] {
				t.Fatalf("the upgraded store has no %s: %v", launcherConversationIndex, runIndexes(t, be))
			}
			if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colRunLauncherUserID, launcher), eq(colClaudeSessionID, conversation)}, Limit: 2})
				if err == nil && (len(recs) != 1 || recs[0].String(colRunRef) != ref) {
					t.Errorf("the launcher's runs of the conversation on the upgraded store = %v, want only %s", recs, ref)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The launcher's runs of a conversation are read through launcherConversationIndex in the
// order the lookup asks (newest first), on both engines: the index ends with the run's id, so
// the store's query (genericRepo.List: the tenant, the two columns, id descending) reads only
// those runs and sorts nothing, however many other runs the tenant holds. Without the id,
// SQLite, which keeps no statistics here, read the tenant's runs through (tenant_id, id).
func TestTheLaunchersConversationIsReadThroughItsIndexNewestFirst(t *testing.T) {
	want := strings.Join([]string{model.ColTenantID, colRunLauncherUserID, colClaudeSessionID, model.ColID}, ", ")
	for _, be := range profileBackends(t) {
		t.Run(be.name, func(t *testing.T) {
			_, st := openProfileModule(t, be, nil)
			defer st.Close() //nolint:errcheck
			db := be.rawOpen(t)
			defer db.Close() //nolint:errcheck
			var columns string
			if be.engine == store.EnginePostgres {
				var def string
				if err := db.QueryRow("SELECT indexdef FROM pg_indexes WHERE indexname = $1", launcherConversationIndex).Scan(&def); err != nil {
					t.Fatal(err)
				}
				columns = strings.TrimSuffix(def[strings.LastIndex(def, "(")+1:], ")")
			} else {
				var names []string
				rows, err := db.Query("SELECT name FROM pragma_index_info('" + launcherConversationIndex + "') ORDER BY seqno")
				if err != nil {
					t.Fatal(err)
				}
				for rows.Next() {
					var n string
					if err := rows.Scan(&n); err != nil {
						t.Fatal(err)
					}
					names = append(names, n)
				}
				if err := errors.Join(rows.Err(), rows.Close()); err != nil {
					t.Fatal(err)
				}
				columns = strings.Join(names, ", ")
			}
			if columns != want {
				t.Fatalf("%s columns = %q, want %q", launcherConversationIndex, columns, want)
			}
			if be.engine != store.EngineSQLite {
				return
			}
			rows, err := db.Query("EXPLAIN QUERY PLAN SELECT id, "+colRunRef+", "+colState+" FROM "+runTable+
				" WHERE tenant_id = ? AND "+colRunLauncherUserID+" = ? AND "+colClaudeSessionID+" = ? ORDER BY id DESC LIMIT 2", "t", "l", "c")
			if err != nil {
				t.Fatal(err)
			}
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				t.Fatal(err)
			}
			if len(plan) != 1 || !strings.Contains(plan[0], " INDEX "+launcherConversationIndex+" ") {
				t.Fatalf("SQLite reads the launcher's runs of a conversation by %q, want %s alone, with no sort", plan, launcherConversationIndex)
			}
		})
	}
}

func TestASessionReadsAndMessagesItsLaunchersSessionsOnlyAndIsAudited(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	luis, _ := x.people(t)
	m, tenant := x.f.h.m, x.f.tenant
	for _, ref := range []string{x.luisPeer, x.luisSID} {
		s, err := x.approvedRead(t, luis, ref)
		if err != nil || s.RunRef != x.luisPeer {
			t.Fatalf("Luis's session reads his second session by %s = %+v, %v", ref, s, err)
		}
	}
	// Ana's session answers as one that is not there, by run_ref and by sid, with or
	// without oversight, for a read and for a send.
	for _, steer := range []func() error{nil, steerOthersLicensed} {
		x.f.h.m.rt.SteerOthers = steer
		for _, ref := range []string{x.anaRun, x.anaSID, "osn_" + model.NewID().String(), model.NewID().String()} {
			if _, err := m.AgentSession(t.Context(), tenant, x.session, luis, ref, false); agentStatus(err) != http.StatusNotFound {
				t.Errorf("a read of %s = %v, want the concealed 404", ref, err)
			}
			if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, ref, "hello", AgentSendQueue, false); agentStatus(err) != http.StatusNotFound {
				t.Errorf("a send to %s = %v, want the concealed 404", ref, err)
			}
		}
	}
	x.f.h.m.rt.SteerOthers = nil
	if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.f.run, "hello", AgentSendQueue, false); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("a session messaging itself = %v, want 400", err)
	}
	if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.luisPeer, "hello", AgentSendInbox, false); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("inbox through the direct send = %v, want 400", err)
	}
	if _, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.luisPeer, "   ", AgentSendQueue, false); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("an empty message = %v, want 400", err)
	}
	delivery, err := m.AgentDeliver(t.Context(), tenant, x.session, luis, x.luisPeer, "please review the diff", AgentSendQueue, false)
	if err != nil || delivery.RunRef != x.luisPeer || delivery.Mode != AgentSendQueue {
		t.Fatalf("a send to Luis's second session = %+v, %v", delivery, err)
	}
	events := agentAudit(t, x.f.h.st, tenant, "sessions.run.agent_send")
	if len(events) != 1 {
		t.Fatalf("send audit events = %d, want 1", len(events))
	}
	// The ledger blinds metadata (its commitment holds the launcher and the target run_ref);
	// the actor and the target row are in the clear.
	target, err := m.loadRun(t.Context(), tenant, x.luisPeer)
	if err != nil {
		t.Fatal(err)
	}
	ev := events[0]
	if ev.Actor != "session:"+x.f.sid || ev.ActorKind != model.ActorAgent || ev.TargetID.String() != target.String(model.ColID) ||
		(!ev.MetaBlinded && (ev.Meta["target_run_ref"] != x.luisPeer || ev.Meta["launcher_user_id"] != luis.UserID.String())) {
		t.Fatalf("the send is not sealed as the session's act on its target: %+v", ev)
	}
}

func TestOwnSessionsIsTheDefaultPeerRuleAndNeverReachesAnotherPerson(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	companion, err := m.RuntimeCompanion(t.Context(), tenant, x.session)
	if err != nil {
		t.Fatal(err)
	}
	allowed := func(sid string) bool {
		t.Helper()
		ok, err := m.sessionPeerAllowed(t.Context(), tenant, x.session, companion, sid)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !allowed(x.luisSID) {
		t.Fatal("a session whose peers were never chosen does not reach its launcher's own session")
	}
	if allowed(x.anaSID) {
		t.Fatal("the default rule reaches another person's session")
	}
	// An empty list is a choice of none: it closes the default.
	if got := x.choose(x.luis, map[string]any{"peers": []string{}}); got.code != http.StatusOK {
		t.Fatalf("choose none = %d %s", got.code, got.raw)
	}
	if allowed(x.luisSID) {
		t.Fatal("a session whose launcher chose no peers still reaches his session")
	}
	if got := x.choose(x.luis, map[string]any{"peers_rule": "own-sessions"}); got.code != http.StatusOK {
		t.Fatalf("choose own-sessions = %d %s", got.code, got.raw)
	}
	if !allowed(x.luisSID) || allowed(x.anaSID) {
		t.Fatal("the own-sessions rule does not reach exactly the launcher's own sessions")
	}
	x.f.h.m.rt.SteerOthers = steerOthersLicensed
	if allowed(x.anaSID) {
		t.Fatal("oversight widened the own-sessions rule to another person's session")
	}
	if got := x.choose(x.luis, map[string]any{"peers_rule": "everyone"}); got.code != http.StatusBadRequest {
		t.Fatalf("an unknown rule = %d %s, want 400", got.code, got.raw)
	}
}

// A start carries the calling session's permission template with its mode, so the started
// session runs under the same terms (sessionmcp_autonomy.go startBody sends both).
func TestAnAgentStartCarriesTheCallingSessionsTemplate(t *testing.T) {
	f, session, _ := newSessionPeersFixture(t, false)
	admin, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	// The calling session runs under edits and commands, as a person's default launch does.
	setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colTemplateID: EditsAndCommandsRef, colPermissionMode: permModeDontAsk})
	grant, err := f.h.m.AdmitAgentStart(t.Context(), f.tenant, session, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer grant.Release()
	if grant.TemplateID != EditsAndCommandsRef || grant.PermissionMode != permModeDontAsk {
		t.Fatalf("grant template %q mode %q, want the calling session's %q with %q", grant.TemplateID, grant.PermissionMode, EditsAndCommandsRef, permModeDontAsk)
	}
}

// editTemplateRow changes a stored template as an edit through the catalog does, and returns
// its new revision.
func editTemplateRow(t *testing.T, m *Module, tenant model.TenantID, id string, edit func(model.Record)) int64 {
	t.Helper()
	ctx := context.Background()
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(id))
		if err != nil {
			return err
		}
		edit(rec)
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return templateRevision(t, m, tenant, id)
}

func templateRevision(t *testing.T, m *Module, tenant model.TenantID, id string) int64 {
	t.Helper()
	tpl, err := m.loadTemplate(launchConfig(context.Background()), tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	return tpl.Version
}

// admitStart admits one agent start of the fixture's sending session and releases it.
func admitStart(t *testing.T, f *orchestrationFixture, session auth.Principal) AgentStartGrant {
	t.Helper()
	admin, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := f.h.m.AdmitAgentStart(t.Context(), f.tenant, session, admin)
	if err != nil {
		t.Fatal(err)
	}
	grant.Release()
	return grant
}

// The engine's own edits-and-commands rules run commands without asking (dontAsk): a session
// that runs narrower does not pass them on to a start in its own mode, which would run wider
// than itself; the start is refused rather than started bare.
func TestAnAgentStartRefusesEditsAndCommandsToANarrowerSession(t *testing.T) {
	f, session, _ := newSessionPeersFixture(t, false)
	for _, mode := range []string{"plan", "default", "acceptEdits"} {
		setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colTemplateID: EditsAndCommandsRef, colTemplateVersion: nil, colPermissionMode: mode})
		grant := admitStart(t, f, session)
		if grant.TemplateID != "" || agentStatus(grant.TemplateHeld) != http.StatusForbidden {
			t.Fatalf("a session in mode %q under edits and commands carries %q, held %v; want nothing carried and 403", mode, grant.TemplateID, grant.TemplateHeld)
		}
		if mode == "plan" && strings.Contains(grant.TemplateHeld.Error(), "narrower permission_mode") {
			t.Fatalf("a read-only session is told to name a narrower mode, and none is: %v", grant.TemplateHeld)
		}
	}
	for _, mode := range []string{permModeDontAsk, "auto", permModeBypass} {
		setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colPermissionMode: mode})
		if grant := admitStart(t, f, session); grant.TemplateID != EditsAndCommandsRef || grant.TemplateVersion != 0 || grant.TemplateHeld != nil {
			t.Fatalf("a %s session under edits and commands carries %q at %d, held %v", mode, grant.TemplateID, grant.TemplateVersion, grant.TemplateHeld)
		}
	}
}

func TestAgentStartsAreBoundedInDepthAndLiveChildren(t *testing.T) {
	// The administrator's sessions: the fixture records the administrator as the launcher of
	// the sender and of every peer it starts.
	f, session, _ := newSessionPeersFixture(t, false)
	admin, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	m, tenant := f.h.m, f.tenant
	grant, err := m.AdmitAgentStart(t.Context(), tenant, session, admin)
	if err != nil || grant.Depth != 1 || grant.ParentRunRef != f.run || grant.Root != f.run || grant.Release == nil {
		t.Fatalf("a person's own session admits a start = %+v, %v", grant, err)
	}
	grant.Release()
	// Children up to the bound, each a live session of the same launcher.
	for i := 0; i < MaxDelegatedChildren; i++ {
		_, child := newSessionPeer(t, f, "", "")
		if err := m.RecordAgentStart(t.Context(), tenant, session, AgentStartGrant{ParentRunRef: f.run, ParentSID: f.sid, Root: f.run, Depth: 1}, child, AgentRelationChild); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.AdmitAgentStart(t.Context(), tenant, session, admin); agentStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("a start beyond %d live children = %v, want 429", MaxDelegatedChildren, err)
	}
	if got := agentAudit(t, f.h.st, tenant, "sessions.run.agent_start"); len(got) != MaxDelegatedChildren || got[0].Actor != "session:"+f.sid {
		t.Fatalf("agent starts sealed = %d (%+v), want %d by the session", len(got), got, MaxDelegatedChildren)
	}
	depth, live, err := m.AgentStartLimits(t.Context(), tenant, session, admin)
	if err != nil || depth != 1 || live != MaxDelegatedChildren {
		t.Fatalf("start limits = depth %d, live %d, %v", depth, live, err)
	}

	y := newPeerOwnerFixture(t, false)
	luis, _ := y.people(t)
	// The sender itself was started by agents MaxDelegationDepth levels down.
	if err := y.f.h.m.RecordAgentStart(t.Context(), y.f.tenant, y.session, AgentStartGrant{ParentRunRef: y.luisPeer, Root: y.luisPeer, Depth: MaxDelegationDepth}, y.f.run, AgentRelationChild); err != nil {
		t.Fatal(err)
	}
	if _, err := y.f.h.m.AdmitAgentStart(t.Context(), y.f.tenant, y.session, luis); agentStatus(err) != http.StatusConflict {
		t.Fatalf("a start below depth %d = %v, want 409", MaxDelegationDepth, err)
	}
	if err := y.f.h.m.RecordAgentStart(t.Context(), y.f.tenant, y.session, AgentStartGrant{}, y.luisPeer, "cousin"); agentStatus(err) != http.StatusBadRequest {
		t.Fatalf("an unknown relation = %v, want 400", err)
	}
}

func TestADelegatedSessionWakesItsParentOnceAndAWaiterInstead(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}, x.luisPeer, AgentRelationChild); err != nil {
		t.Fatal(err)
	}
	// A waiter on the child takes its event; nothing is queued to the parent then.
	events, stop := WatchAgentSession(tenant, x.luisPeer)
	m.agentReport(t.Context(), tenant, x.luisPeer, agentEventTurn, "")
	select {
	case ev := <-events:
		if ev.ChildRunRef != x.luisPeer || ev.ParentRunRef != x.f.run || ev.SID != x.luisSID || ev.Event != agentEventTurn || ev.At == "" {
			t.Fatalf("the waiter's event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter heard nothing")
	}
	stop()
	if rows := parentQueue(t, m, tenant, x.f.run); len(rows) != 0 {
		t.Fatalf("an event a waiter took was also queued to the parent: %d rows", len(rows))
	}
	// The parent waits for a person, so its queue holds what it is sent.
	live, ok := m.rt.getLive(tenant, x.f.run)
	if !ok {
		t.Fatal("the parent has no live handle")
	}
	live.mu.Lock()
	live.pendingApprovals = append(live.pendingApprovals, &runApprovalWait{ref: "fixture", expiresAt: time.Now().Add(time.Hour)})
	live.mu.Unlock()
	m.agentReport(t.Context(), tenant, x.luisPeer, agentEventCompleted, "")
	m.agentReport(t.Context(), tenant, x.luisPeer, agentEventCompleted, "")
	rows := parentQueue(t, m, tenant, x.f.run)
	if len(rows) != 1 {
		t.Fatalf("the parent was told %d times, want once", len(rows))
	}
	text := rows[0].String(colRunQueueText)
	if rows[0].String(colRunQueueBy) != "session:"+x.luisSID || !strings.Contains(text, "<olivares_session_event>") ||
		!strings.Contains(text, `"child_run_ref":"`+x.luisPeer+`"`) || !strings.Contains(text, `"event":"`+agentEventCompleted+`"`) {
		t.Fatalf("the parent's notice = by %q: %s", rows[0].String(colRunQueueBy), text)
	}
	if got := agentAudit(t, x.f.h.st, tenant, "sessions.run.agent_notice"); len(got) != 1 || got[0].Actor != "session:"+x.luisSID {
		t.Fatalf("notice audit = %+v", got)
	}
	// The run shows its lineage to its reader, as the console reads it.
	child := x.f.h.do("GET", "/v1/m/sessions/runs/"+x.luisPeer, x.luis, tenantHdr(tenant))
	if child.code != http.StatusOK || child.body["parent_run_ref"] != x.f.run || child.body["delegation_depth"] != float64(1) || child.body["delegation_relation"] != AgentRelationChild {
		t.Fatalf("the child's run = %d %s; want its parent, relation and depth", child.code, child.raw)
	}
	parent := x.f.h.do("GET", "/v1/m/sessions/runs/"+x.f.run, x.luis, tenantHdr(tenant))
	if parent.code != http.StatusOK || parent.body["parent_run_ref"] != nil {
		t.Fatalf("a person's own session shows a parent: %d %s", parent.code, parent.raw)
	}
	// A sibling does not report back.
	y := newPeerOwnerFixture(t, false)
	if err := y.f.h.m.RecordAgentStart(t.Context(), y.f.tenant, y.session, AgentStartGrant{ParentRunRef: y.f.run, ParentSID: y.f.sid, Root: y.f.run, Depth: 1}, y.luisPeer, AgentRelationSibling); err != nil {
		t.Fatal(err)
	}
	y.f.h.m.agentReport(t.Context(), y.f.tenant, y.luisPeer, agentEventCompleted, "")
	if rows := parentQueue(t, y.f.h.m, y.f.tenant, y.f.run); len(rows) != 0 {
		t.Fatalf("a sibling reported back: %d rows", len(rows))
	}
}

func parentQueue(t *testing.T, m *Module, tenant model.TenantID, runRef string) []model.Record {
	t.Helper()
	var rows []model.Record
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) (err error) {
		rows, err = queueRows(context.Background(), sc, runRef)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestACancelStopsTheAgentTreeOfTheRootsOwnLauncherOnly(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	for _, child := range []string{x.luisPeer, x.anaRun} {
		if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}, child, AgentRelationChild); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := m.AgentTree(t.Context(), tenant, x.f.run)
	if err != nil || len(tree) != 2 {
		t.Fatalf("tree = %v, %v", tree, err)
	}
	stopped, err := m.CancelAgentTree(t.Context(), tenant, x.f.run, model.ActorSystem, model.ActorSystem)
	if err != nil || len(stopped) != 1 || stopped[0] != x.luisPeer {
		t.Fatalf("cascade stopped %v, %v; want Luis's session only", stopped, err)
	}
	if rec, err := m.loadRun(t.Context(), tenant, x.anaRun); err != nil || !activityRunState(rec.String(colState)) {
		t.Fatalf("Ana's session was stopped by Luis's tree: %v %v", rec.String(colState), err)
	}
}

func TestAgentNoticeTextCarriesTheEventAsJSON(t *testing.T) {
	text, err := agentNoticeText(AgentEvent{Event: agentEventFailed, ChildRunRef: "r1", Status: stateFailed, Summary: "boom", At: "2026-12-01T00:00:00Z"})
	if err != nil || !strings.Contains(text, "failed") || !strings.Contains(text, `"summary":"boom"`) || !strings.HasSuffix(text, "</olivares_session_event>") {
		t.Fatalf("notice = %q, %v", text, err)
	}
	if got := clipUTF8(strings.Repeat("€", 3), 5); got != "€…" {
		t.Fatalf("clip = %q", got)
	}
	if !(AgentEvent{Event: agentEventCancelled}).Terminal() || (AgentEvent{Event: agentEventTurn}).Terminal() {
		t.Fatal("terminal events")
	}
}

func TestADeletedSessionTakesItsLineageWithIt(t *testing.T) {
	fr := &fakeRunner{initSID: "sess-lineage-delete"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := context.Background()
	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, PermissionMode: "default", Isolation: IsolationNative,
		WorkspaceRef: registerTestWorkspace(t, m, tenant, t.TempDir()), Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runDelegationKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			colDelegationRun: dto.RunRef, colDelegationParent: model.NewID().String(), colDelegationParentSID: "osn_" + model.NewID().String(),
			colDelegationRoot: model.NewID().String(), colDelegationDepth: int64(1), colDelegationRelation: AgentRelationChild,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.cleanupRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
		t.Fatal(err)
	}
	if err := m.deleteRun(ctx, tenant, dto.RunRef, "test", model.ActorSystem); err != nil {
		t.Fatal(err)
	}
	var found bool
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) (err error) {
		_, found, err = lineageFor(ctx, sc, dto.RunRef)
		return err
	}); err != nil || found {
		t.Fatalf("the deleted session's lineage remains: %v %v", found, err)
	}
}

func TestADelegatedSessionDeduplicatesRepeatedTurnNotifications(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	m, tenant := x.f.h.m, x.f.tenant
	if err := m.RecordAgentStart(t.Context(), tenant, x.session, AgentStartGrant{ParentRunRef: x.f.run, ParentSID: x.f.sid, Root: x.f.run, Depth: 1}, x.luisPeer, AgentRelationChild); err != nil {
		t.Fatal(err)
	}
	live, ok := m.rt.getLive(tenant, x.f.run)
	if !ok {
		t.Fatal("the parent has no live handle")
	}
	live.mu.Lock()
	live.pendingApprovals = append(live.pendingApprovals, &runApprovalWait{ref: "fixture", expiresAt: time.Now().Add(time.Hour)})
	live.mu.Unlock()

	// Reporting the same turn twice (even at different timestamps) notifies the parent once.
	m.agentReportWithTurn(t.Context(), tenant, x.luisPeer, agentEventTurn, "", "turn-1")
	m.agentReportWithTurn(t.Context(), tenant, x.luisPeer, agentEventTurn, "", "turn-1")
	if rows := parentQueue(t, m, tenant, x.f.run); len(rows) != 1 {
		t.Fatalf("duplicate turn-1 notifications queued %d rows, want 1", len(rows))
	}
	// A distinct turn notifies the parent again.
	m.agentReportWithTurn(t.Context(), tenant, x.luisPeer, agentEventTurn, "", "turn-2")
	if rows := parentQueue(t, m, tenant, x.f.run); len(rows) != 2 {
		t.Fatalf("after distinct turn-2 queued %d rows, want 2", len(rows))
	}
}
