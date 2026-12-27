// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	shaBase   = "1111111111111111111111111111111111111111"
	shaCommit = "2222222222222222222222222222222222222222"
	shaTree   = "3333333333333333333333333333333333333333"
	shaOther  = "4444444444444444444444444444444444444444"
	shaMerged = "5555555555555555555555555555555555555555"
)

// fakeHost is a controllable Git host. Writes can be held; every call is
// counted so tests can assert that nothing was dispatched twice.
type fakeHost struct {
	mu             sync.Mutex
	defaultBranch  string
	protected      map[string]bool
	refs           map[string]string
	changes        []gp.Change
	comments       []gp.Comment
	commentBodies  []string
	mints          int
	releases       int
	creates        int
	merges         int
	commentCreates int
	mintErr        error
	mintEffects    []gp.Effect
	onMint         func(h *fakeHost)
	refErr         map[string]error
	hidden         map[string]bool
	lookupErr      error
	createRes      *gp.Result
	mergeRes       *gp.Result
	mergeOutcome   *gp.MergeOutcome
	commentRes     *gp.Result
	onComment      func(h *fakeHost)
	onCreate       func(h *fakeHost)
	onMerge        func(h *fakeHost)
	release        error
	commitTreeErr  error
	commitTrees    int
	mintSecret     string // returned by Mint when set (the ssh key, say)
	sshTarget      bool   // PushTarget answers the ssh transport
	branchErr      error
	reviewRule     gp.ReviewRule
	reviewErr      error
	pulls          []gp.PullRequest
	pullsMore      bool
	pullsErr       error
	pullsListed    int
}

// ListOpenPullRequests lists the repository's open pull requests, as the host shows them.
func (h *fakeHost) ListOpenPullRequests(context.Context, gp.Token) ([]gp.PullRequest, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pullsListed++
	if h.pullsErr != nil {
		return nil, false, h.pullsErr
	}
	return append([]gp.PullRequest(nil), h.pulls...), h.pullsMore, nil
}

func (h *fakeHost) ReviewRule(context.Context, gp.Token, string) (gp.ReviewRule, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reviewRule, h.reviewErr
}

func newFakeHost() *fakeHost {
	return &fakeHost{defaultBranch: "main", protected: map[string]bool{}, refs: map[string]string{"main": shaBase}, refErr: map[string]error{}, hidden: map[string]bool{}}
}

func (h *fakeHost) Mint(_ context.Context, effect gp.Effect) (gp.Token, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.mintEffects = append(h.mintEffects, effect)
	if h.mintErr != nil {
		err := h.mintErr
		if h.onMint != nil {
			h.onMint(h)
		}
		return gp.Token{}, err
	}
	h.mints++
	return gp.NewToken(gp.NewSecret(h.mintSecret)), nil
}

func (h *fakeHost) Release(context.Context, gp.Token) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.releases++
	return h.release
}

func (h *fakeHost) Ref(_ context.Context, _ gp.Token, b string) (gp.RefObservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.refErr[b]; err != nil {
		return gp.RefObservation{}, err
	}
	if h.hidden[b] {
		return gp.RefObservation{State: gp.RefNotFoundOrHidden}, nil
	}
	if s, ok := h.refs[b]; ok {
		return gp.RefObservation{State: gp.RefPresent, SHA: s}, nil
	}
	return gp.RefObservation{State: gp.RefNotFoundOrHidden}, nil
}

func (h *fakeHost) Branch(_ context.Context, _ gp.Token, b string) (gp.BranchInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.branchErr != nil {
		return gp.BranchInfo{}, h.branchErr
	}
	_, exists := h.refs[b]
	return gp.BranchInfo{Default: h.defaultBranch, Exists: exists, Protected: h.protected[b]}, nil
}

func (h *fakeHost) ref(b string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.refs[b]
}

func (h *fakeHost) CommitTree(context.Context, gp.Token, string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commitTrees++
	if h.commitTreeErr != nil {
		return "", h.commitTreeErr
	}
	return shaTree, nil
}

func (h *fakeHost) OpenChanges(_ context.Context, _ gp.Token, head, base string) ([]gp.Change, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lookupErr != nil {
		return nil, h.lookupErr
	}
	// Like a host whose filter is looser than asked, this returns closed
	// changes too: the module must never adopt or be blocked by one.
	var out []gp.Change
	for _, c := range h.changes {
		if c.HeadRef == head && c.BaseRef == base {
			out = append(out, c)
		}
	}
	return out, nil
}

func (h *fakeHost) GetChange(_ context.Context, _ gp.Token, n int) (gp.Change, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.changes {
		if c.Number == n {
			return c, nil
		}
	}
	return gp.Change{}, gp.ErrHostUnavailable
}

func (h *fakeHost) CreateChange(_ context.Context, _ gp.Token, s gp.ChangeSpec) (gp.Change, gp.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.creates++
	if h.onCreate != nil {
		h.onCreate(h)
	}
	if h.createRes != nil {
		return gp.Change{}, *h.createRes
	}
	c := gp.Change{Number: 100 + h.creates, Open: true, HeadRef: s.Head, HeadSHA: h.refs[s.Head], BaseRef: s.Base, CreatedAt: time.Now()}
	h.changes = append(h.changes, c)
	return c, gp.Result{Class: gp.Applied}
}

func (h *fakeHost) CreateComment(_ context.Context, _ gp.Token, s gp.CommentSpec) (gp.Comment, gp.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commentCreates++
	h.commentBodies = append(h.commentBodies, s.Body)
	if h.commentRes != nil {
		return gp.Comment{}, *h.commentRes
	}
	c := gp.Comment{ID: strconv.Itoa(900 + h.commentCreates), URL: "https://git.example/comment/" + strconv.Itoa(900+h.commentCreates), Body: s.Body, CreatedAt: time.Now()}
	h.comments = append(h.comments, c)
	if h.onComment != nil {
		h.onComment(h)
	}
	return c, gp.Result{Class: gp.Applied}
}

func (h *fakeHost) ListComments(_ context.Context, _ gp.Token, _ int) ([]gp.Comment, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lookupErr != nil {
		return nil, h.lookupErr
	}
	return append([]gp.Comment(nil), h.comments...), nil
}

func (h *fakeHost) MergeChange(_ context.Context, _ gp.Token, n int, sha, _ string) (gp.MergeOutcome, gp.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.merges++
	if h.onMerge != nil {
		h.onMerge(h)
	}
	if h.mergeRes != nil {
		return gp.MergeOutcome{}, *h.mergeRes
	}
	for i, c := range h.changes {
		if c.Number == n {
			if c.HeadSHA != sha {
				return gp.MergeOutcome{}, gp.Result{Class: gp.Rejected, Reason: "head_mismatch", Host: gp.HostError{Status: 409, Code: "conflict"}}
			}
			if h.mergeOutcome != nil {
				outcome := *h.mergeOutcome
				h.changes[i].Open, h.changes[i].Merged, h.changes[i].MergeCommitSHA = false, outcome.Merged, outcome.MergeCommitSHA
				h.refs[c.BaseRef] = outcome.MergeCommitSHA
				return outcome, gp.Result{Class: gp.Applied}
			}
			h.changes[i].Open, h.changes[i].Merged, h.changes[i].MergeCommitSHA = false, true, shaMerged
			h.refs[c.BaseRef] = shaMerged
			return gp.MergeOutcome{Merged: true, MergeCommitSHA: shaMerged}, gp.Result{Class: gp.Applied}
		}
	}
	return gp.MergeOutcome{}, gp.Result{Class: gp.Rejected, Reason: "not_found"}
}

func (h *fakeHost) PushTarget(gp.Token) (string, string, gp.Secret) {
	if h.sshTarget {
		return "ssh://git@git.example/srv/git/widgets.git", "ssh", gp.Secret{}
	}
	return "https://git.example/acme/widgets.git", "https", gp.Secret{}
}

// fakeGit applies pushes to the fake host with lease semantics. A held push
// blocks until released; if the dispatcher gives up first, the held write
// still lands when released, as a real host may complete a request late.
type fakeGit struct {
	host         *fakeHost
	mu           sync.Mutex
	pushes       int
	hold         chan struct{}
	workflows    bool
	checkedPaths []string
	treeFor      map[string]string
	localErr     error
	pushRes      *gp.Result
	lastReq      gp.PushRequest
	afterApply   func()
	// sessionTrees is what a session folder holds: a fetch adds it to treeFor.
	sessionTrees map[string]string
	fetches      []string
	fetchErr     error
	fetchBlocks  bool // the fetch runs until the deadline, then git is killed
	// changed is the answer to ChangedPaths; changedAsked records each
	// "from..to" it was asked.
	changed      []string
	changedErr   error
	pathsErr     error
	changedAsked []string
	// each is the answer to ReplayedPaths, asked as "each from..to".
	each    []string
	eachErr error
	// headsAsked records each remote whose branches and tags were asked.
	headsAsked []gp.RemoteRef
	headsErr   error
}

// RemoteHeads answers the fake host's branches.
func (g *fakeGit) RemoteHeads(_ context.Context, r gp.RemoteRef) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.headsAsked = append(g.headsAsked, r)
	if g.headsErr != nil {
		return nil, g.headsErr
	}
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	heads := []string{}
	for _, sha := range g.host.refs {
		heads = append(heads, sha)
	}
	slices.Sort(heads)
	return heads, nil
}

func (g *fakeGit) Fetch(ctx context.Context, repo, source, commit string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fetches = append(g.fetches, repo+"|"+source+"|"+commit)
	if g.fetchBlocks {
		<-ctx.Done()
		return gp.ErrContent
	}
	if g.fetchErr != nil {
		return g.fetchErr
	}
	if t, ok := g.sessionTrees[commit]; ok {
		g.treeFor[commit] = t
		return nil
	}
	return gp.ErrContent
}

func (g *fakeGit) CommitTree(_ context.Context, _ string, c string) (string, error) {
	if t, ok := g.treeFor[c]; ok {
		return t, nil
	}
	return "", gp.ErrContent
}

func (g *fakeGit) PathsChanged(_ context.Context, _, _, _ string, paths []string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.checkedPaths = append(g.checkedPaths, paths...)
	return g.workflows, g.pathsErr
}

func (g *fakeGit) ChangedPaths(_ context.Context, _, from, to string, sinceMergeBase bool) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	dots := ".."
	if sinceMergeBase {
		dots = "..."
	}
	g.changedAsked = append(g.changedAsked, from+dots+to)
	if g.changedErr != nil {
		return nil, g.changedErr
	}
	return g.changed, nil
}

func (g *fakeGit) ReplayedPaths(_ context.Context, _, from, to string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.changedAsked = append(g.changedAsked, "each "+from+".."+to)
	return g.each, g.eachErr
}

func (g *fakeGit) apply(r gp.PushRequest) gp.Result {
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	b := r.Ref[len("refs/heads/"):]
	cur, ok := g.host.refs[b]
	if (r.ExpectedOld == "" && ok) || (r.ExpectedOld != "" && cur != r.ExpectedOld) {
		return gp.Result{Class: gp.Rejected, Reason: "stale_lease"}
	}
	g.host.refs[b] = r.Commit
	return gp.Result{Class: gp.Applied}
}

func (g *fakeGit) Push(ctx context.Context, r gp.PushRequest) (gp.Result, error) {
	g.mu.Lock()
	if g.localErr != nil {
		g.mu.Unlock()
		return gp.Result{}, g.localErr
	}
	g.pushes++
	g.lastReq = r
	if g.pushRes != nil {
		res := *g.pushRes
		g.mu.Unlock()
		return res, nil
	}
	hold := g.hold
	g.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			go func() { <-hold; g.apply(r) }()
			return gp.Result{Class: gp.Ambiguous, Reason: "transport"}, nil
		}
	}
	res := g.apply(r)
	if g.afterApply != nil {
		g.afterApply()
	}
	return res, nil
}

func (g *fakeGit) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pushes
}

// fakeCustody approves one credential binding and one repository binding.
type fakeCustody struct {
	mu         sync.Mutex
	host       *fakeHost
	opened     []auth.SecretUse // the use each OpenHost was told, for the record
	cbVer      int64
	rbVer      int64
	owners     []string
	hostKind   string
	repoID     string
	webBase    string
	webBaseErr error
	repoName   string
	rbCalls    int
	tenant     model.TenantID
	workspace  model.ID
	approved   map[string]bool
}

// inScope approves bindings only in the harness tenant and workspace; an
// empty scope (not configured) approves everywhere.
func (c *fakeCustody) inScope(tn model.TenantID, ws model.ID) bool {
	return c.tenant == "" || (tn == c.tenant && ws == c.workspace)
}

func (c *fakeCustody) CredentialBinding(_ context.Context, tn model.TenantID, ws model.ID, id string) (CredentialBinding, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.approved[id] || !c.inScope(tn, ws) {
		return CredentialBinding{}, ErrBindingNotApproved
	}
	kind := c.hostKind
	if kind == "" {
		kind = "github"
	}
	return CredentialBinding{ID: id, Version: c.cbVer, Host: kind, AllowedOwners: c.owners}, nil
}

func (c *fakeCustody) RepositoryBinding(_ context.Context, tn model.TenantID, ws model.ID, id string) (RepositoryBinding, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rbCalls++
	if !c.approved[id] || !c.inScope(tn, ws) {
		return RepositoryBinding{}, ErrBindingNotApproved
	}
	repoID := c.repoID
	if repoID == "" {
		repoID = "R_1"
	}
	return RepositoryBinding{ID: id, Version: c.rbVer, RepoID: repoID, Owner: "acme", Name: "widgets", LocalPath: "/srv/olivares/gitpublish/r1.git"}, nil
}

// ReadRepositoryBinding resolves the approved repository without creating the
// server repository; it does not count as a resolution of one.
func (c *fakeCustody) ReadRepositoryBinding(_ context.Context, tn model.TenantID, ws model.ID, id string) (RepositoryBinding, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.approved[id] || !c.inScope(tn, ws) {
		return RepositoryBinding{}, ErrBindingNotApproved
	}
	repoID := c.repoID
	if repoID == "" {
		repoID = "R_1"
	}
	return RepositoryBinding{ID: id, Version: c.rbVer, RepoID: repoID, Owner: "acme", Name: "widgets", LocalPath: "/srv/olivares/gitpublish/r1.git"}, nil
}

// repositoryBindings counts the resolutions of a server repository.
func (c *fakeCustody) repositoryBindings() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rbCalls
}

func (c *fakeCustody) RepositoryName(_ context.Context, tn model.TenantID, ws model.ID, id string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.approved[id] || !c.inScope(tn, ws) {
		return "", ErrBindingNotApproved
	}
	return c.repoName, nil
}

func (c *fakeCustody) RepositoryWebBase(_ context.Context, tn model.TenantID, ws model.ID, id string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.approved[id] || !c.inScope(tn, ws) {
		return "", ErrBindingNotApproved
	}
	if c.webBaseErr != nil {
		return "", c.webBaseErr
	}
	if c.webBase != "" {
		return c.webBase, nil
	}
	return "https://github.com", nil
}

func (c *fakeCustody) OpenHost(ctx context.Context, _ model.TenantID, _ CredentialBinding, _ RepositoryBinding) (gp.Host, error) {
	c.mu.Lock()
	c.opened = append(c.opened, auth.SecretUseFrom(ctx, ""))
	c.mu.Unlock()
	return c.host, nil
}

// fakeAuthority admits by principal; tests inject denials and an A4 hook.
type fakeAuthority struct {
	mu     sync.Mutex
	admits int
	locks  int
	deny   map[model.ID]error // by workspace
	// denyPermission refuses a question for one permission.
	denyPermission map[auth.Permission]error
	recheck        func() error
}

type fakeAdmission struct {
	a   *fakeAuthority
	sub Subject
}

func (a *fakeAuthority) Admit(_ context.Context, p auth.Principal, _ model.TenantID, q Question) (Admission, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.admits++
	if err := a.deny[q.Workspace]; err != nil {
		return nil, err
	}
	if err := a.denyPermission[q.Permission]; err != nil {
		return nil, err
	}
	if q.MinimumAAL > p.AAL {
		return nil, auth.ErrStepUpRequired
	}
	return fakeAdmission{a: a, sub: SubjectOf(p)}, nil
}

func (f fakeAdmission) Subject() Subject { return f.sub }
func (f fakeAdmission) Lock(context.Context, store.Scope, time.Time) error {
	f.a.mu.Lock()
	defer f.a.mu.Unlock()
	f.a.locks++
	return nil
}
func (f fakeAdmission) Recheck(context.Context, View, time.Time) error {
	if f.a.recheck != nil {
		return f.a.recheck()
	}
	return nil
}

type harness struct {
	t       *testing.T
	m       *Module
	host    *fakeHost
	git     *fakeGit
	custody *fakeCustody
	authz   *fakeAuthority
	tenant  model.TenantID
	other   model.TenantID
	ws      model.ID
	target  Target
	st      store.Store // set by newScopeHarnessOn, for a test that reopens it
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	h := &harness{t: t, host: newFakeHost(), authz: &fakeAuthority{deny: map[model.ID]error{}}}
	h.git = &fakeGit{host: h.host, treeFor: map[string]string{shaCommit: shaTree, shaBase: shaTree, shaOther: shaTree}}
	h.custody = &fakeCustody{host: h.host, cbVer: 1, rbVer: 1, owners: []string{"acme"}, approved: map[string]bool{"cb1": true, "rb1": true, "rb2": true}}
	h.m = New(Options{ScanSecrets: cleanPublicationScan, Custody: h.custody, Git: h.git, Authority: h.authz, Gate: &fakeGate{}, DispatchTimeout: 2 * time.Second})
	st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, h.m.RegisterSchema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error {
		if _, e := sys.EnsureSystemTenant(ctx); e != nil {
			return e
		}
		a, e := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme", Status: model.StatusActive})
		if e != nil {
			return e
		}
		b, e := sys.CreateOrg(ctx, model.Org{Name: "beta", Slug: "beta", Status: model.StatusActive})
		if e != nil {
			return e
		}
		h.tenant, h.other = a.TenantID, b.TenantID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.m.UseData(api.NewModuleData(st))
	h.ws = model.NewID()
	h.custody.tenant, h.custody.workspace = h.tenant, h.ws
	tg, err := h.m.CreateTarget(ctx, h.admin(), TargetInput{Workspace: h.ws, CredentialBinding: "cb1", RepositoryBinding: "rb1", PushPrefix: "olivares/", MergeBases: []string{"main"}})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	h.target = tg
	return h
}

func (h *harness) caller(kind auth.PrincipalKind, user, cred model.ID, aal int) Caller {
	return Caller{Tenant: h.tenant, Principal: auth.Principal{Kind: kind, UserID: user, CredID: cred, AAL: aal}}
}

var (
	userA  = model.NewID()
	credA  = model.NewID()
	adminU = model.NewID()
)

func (h *harness) user() Caller  { return h.caller(auth.KindUser, userA, credA, 1) }
func (h *harness) admin() Caller { return h.caller(auth.KindUser, adminU, model.NewID(), 3) }

func (h *harness) push(c Caller, op, ref, old string) (Receipt, error) {
	return h.m.Push(context.Background(), c, PushInput{Target: h.target.ID, OperationID: op, Ref: ref, ExpectedOld: old, Commit: shaCommit, Tree: shaTree})
}

func codeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return "untyped:" + err.Error()
}

func (h *harness) balanced() {
	h.t.Helper()
	h.host.mu.Lock()
	defer h.host.mu.Unlock()
	if h.host.mints != h.host.releases {
		h.t.Fatalf("tokens minted %d, released %d", h.host.mints, h.host.releases)
	}
}

func cleanPublicationScan(context.Context, string, string, []string) ([]FoundSecret, error) {
	return nil, nil
}
