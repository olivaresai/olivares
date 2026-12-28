// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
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

// fakeForgejoAPI simulates a live Forgejo / Gitea v1 REST server over gp.Doer so
// modules/gitpublish exercises the real *gp.Gitea connector adapter end to end
// (push, single-approval ship, open PR listing including host-opened PRs, PR watch
// polling, merge, issue comments, custom HTTPS ports/subpaths, and redirect refusal).
type fakeForgejoAPI struct {
	mu             sync.Mutex
	webBase        string
	owner, repo    string
	token          string
	defaultBranch  string
	protected      map[string]bool
	refs           map[string]string
	trees          map[string]string
	nextPR         int
	prs            map[int]*forgejoSimPR
	nextComment    int
	comments       map[int][]map[string]any
	statuses       map[string]forgejoSimStatus
	reviews        map[int][]map[string]any
	redirectNext   bool
	statusOverride int
}

type forgejoSimPR struct {
	Number         int
	Title          string
	Body           string
	State          string
	Draft          bool
	Merged         bool
	Mergeable      bool
	MergeCommitSHA string
	HTMLURL        string
	HeadRef        string
	HeadSHA        string
	BaseRef        string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type forgejoSimStatus struct {
	State    string
	Statuses []map[string]any
}

func newFakeForgejoAPI(webBase, owner, repo, token string) *fakeForgejoAPI {
	return &fakeForgejoAPI{
		webBase:       strings.TrimRight(webBase, "/"),
		owner:         owner,
		repo:          repo,
		token:         token,
		defaultBranch: "main",
		protected:     map[string]bool{"main": true},
		refs:          map[string]string{"main": shaBase},
		trees:         map[string]string{shaBase: shaTree, shaCommit: shaTree, shaSession: shaTree, shaMerged: shaTree},
		prs:           map[int]*forgejoSimPR{},
		comments:      map[int][]map[string]any{},
		statuses:      map[string]forgejoSimStatus{},
		reviews:       map[int][]map[string]any{},
	}
}

func (f *fakeForgejoAPI) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.redirectNext {
		f.redirectNext = false
		hdr := make(http.Header)
		hdr.Set("Location", "https://evil.example/login")
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     hdr,
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	}
	if f.statusOverride != 0 {
		code := f.statusOverride
		return forgejoJSONResp(req, code, nil, map[string]any{"message": "injected status"}), nil
	}

	if got := req.Header.Get("Authorization"); got != "token "+f.token {
		return forgejoJSONResp(req, http.StatusUnauthorized, nil, map[string]any{"message": "unauthorized"}), nil
	}

	path := req.URL.Path
	if idx := strings.Index(path, "/api/v1/"); idx > 0 {
		path = path[idx:]
	}
	repoPrefix := "/api/v1/repos/" + f.owner + "/" + f.repo

	switch {
	case req.Method == http.MethodGet && path == "/api/v1/user":
		return forgejoJSONResp(req, http.StatusOK, nil, map[string]any{"id": 42, "login": "olivares-bot"}), nil

	case req.Method == http.MethodGet && path == repoPrefix:
		return forgejoJSONResp(req, http.StatusOK, nil, map[string]any{"default_branch": f.defaultBranch}), nil

	case req.Method == http.MethodGet && strings.HasPrefix(path, repoPrefix+"/branches/"):
		branch := strings.TrimPrefix(path, repoPrefix+"/branches/")
		sha, ok := f.refs[branch]
		if !ok {
			return forgejoJSONResp(req, http.StatusNotFound, nil, map[string]any{"message": "branch not found"}), nil
		}
		return forgejoJSONResp(req, http.StatusOK, nil, map[string]any{
			"name":      branch,
			"protected": f.protected[branch],
			"commit":    map[string]any{"id": sha},
		}), nil

	case req.Method == http.MethodGet && strings.HasPrefix(path, repoPrefix+"/git/commits/"):
		sha := strings.TrimPrefix(path, repoPrefix+"/git/commits/")
		tree, ok := f.trees[sha]
		if !ok {
			return forgejoJSONResp(req, http.StatusNotFound, nil, map[string]any{"message": "commit not found"}), nil
		}
		return forgejoJSONResp(req, http.StatusOK, nil, map[string]any{
			"sha":    sha,
			"commit": map[string]any{"tree": map[string]any{"sha": tree}},
		}), nil

	case req.Method == http.MethodGet && path == repoPrefix+"/pulls":
		var all []map[string]any
		for num := f.nextPR; num >= 1; num-- {
			pr, ok := f.prs[num]
			if !ok || pr.State != "open" {
				continue
			}
			if base := req.URL.Query().Get("base"); base != "" && pr.BaseRef != base {
				continue
			}
			all = append(all, f.encodePR(pr))
		}
		page, _ := strconv.Atoi(req.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		limit, _ := strconv.Atoi(req.URL.Query().Get("limit"))
		if limit < 1 {
			limit = 50
		}
		from := min((page-1)*limit, len(all))
		to := min(page*limit, len(all))
		pageSlice := all[from:to]
		if pageSlice == nil {
			pageSlice = []map[string]any{}
		}
		hdr := make(http.Header)
		hdr.Set("X-Total-Count", strconv.Itoa(len(all)))
		return forgejoJSONResp(req, http.StatusOK, hdr, pageSlice), nil

	case req.Method == http.MethodPost && path == repoPrefix+"/pulls":
		raw, _ := io.ReadAll(req.Body)
		var body struct {
			Head  string `json:"head"`
			Base  string `json:"base"`
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		_ = json.Unmarshal(raw, &body)
		headSHA, ok := f.refs[body.Head]
		if !ok {
			return forgejoJSONResp(req, http.StatusUnprocessableEntity, nil, map[string]any{"message": "head branch missing"}), nil
		}
		f.nextPR++
		upper := strings.ToUpper(strings.TrimSpace(body.Title))
		draft := strings.HasPrefix(upper, "WIP:") || strings.HasPrefix(upper, "[WIP]")
		now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
		pr := &forgejoSimPR{
			Number:    f.nextPR,
			Title:     body.Title,
			Body:      body.Body,
			State:     "open",
			Draft:     draft,
			Mergeable: true,
			HeadRef:   body.Head,
			HeadSHA:   headSHA,
			BaseRef:   body.Base,
			CreatedAt: now,
			UpdatedAt: now,
		}
		f.prs[pr.Number] = pr
		return forgejoJSONResp(req, http.StatusCreated, nil, f.encodePR(pr)), nil

	case strings.HasPrefix(path, repoPrefix+"/pulls/"):
		rest := strings.TrimPrefix(path, repoPrefix+"/pulls/")
		numStr, tail, hasTail := strings.Cut(rest, "/")
		num, err := strconv.Atoi(numStr)
		if err != nil {
			return forgejoJSONResp(req, http.StatusNotFound, nil, map[string]any{"message": "invalid index"}), nil
		}
		pr, ok := f.prs[num]
		if !ok {
			return forgejoJSONResp(req, http.StatusNotFound, nil, map[string]any{"message": "not found"}), nil
		}
		if !hasTail && req.Method == http.MethodGet {
			return forgejoJSONResp(req, http.StatusOK, nil, f.encodePR(pr)), nil
		}
		if tail == "reviews" && req.Method == http.MethodGet {
			revs := f.reviews[num]
			if revs == nil {
				revs = []map[string]any{}
			}
			return forgejoJSONResp(req, http.StatusOK, nil, revs), nil
		}
		if tail == "merge" && req.Method == http.MethodPost {
			raw, _ := io.ReadAll(req.Body)
			var body struct {
				Do           string `json:"Do"`
				HeadCommitID string `json:"head_commit_id"`
				DeleteBranch bool   `json:"delete_branch_after_merge"`
			}
			_ = json.Unmarshal(raw, &body)
			if body.HeadCommitID != pr.HeadSHA {
				return forgejoJSONResp(req, http.StatusConflict, nil, map[string]any{"message": "head mismatch"}), nil
			}
			if pr.Draft {
				return forgejoJSONResp(req, http.StatusMethodNotAllowed, nil, map[string]any{"message": "work in progress"}), nil
			}
			pr.State = "closed"
			pr.Merged = true
			pr.MergeCommitSHA = shaMerged
			f.refs[pr.BaseRef] = shaMerged
			return forgejoJSONResp(req, http.StatusOK, nil, map[string]any{}), nil
		}

	case strings.HasPrefix(path, repoPrefix+"/issues/"):
		rest := strings.TrimPrefix(path, repoPrefix+"/issues/")
		numStr, tail, ok := strings.Cut(rest, "/")
		num, err := strconv.Atoi(numStr)
		if !ok || err != nil || tail != "comments" {
			return forgejoJSONResp(req, http.StatusNotFound, nil, map[string]any{"message": "not found"}), nil
		}
		if req.Method == http.MethodGet {
			list := f.comments[num]
			if list == nil {
				list = []map[string]any{}
			}
			return forgejoJSONResp(req, http.StatusOK, nil, list), nil
		}
		if req.Method == http.MethodPost {
			raw, _ := io.ReadAll(req.Body)
			var body struct {
				Body string `json:"body"`
			}
			_ = json.Unmarshal(raw, &body)
			f.nextComment++
			cm := map[string]any{
				"id":         f.nextComment,
				"html_url":   f.webBase + "/" + f.owner + "/" + f.repo + "/pulls/" + strconv.Itoa(num) + "#issuecomment-" + strconv.Itoa(f.nextComment),
				"body":       body.Body,
				"created_at": "2026-12-25T12:05:00Z",
				"user":       map[string]any{"login": "olivares-bot"},
			}
			f.comments[num] = append(f.comments[num], cm)
			return forgejoJSONResp(req, http.StatusCreated, nil, cm), nil
		}

	case req.Method == http.MethodGet && strings.HasPrefix(path, repoPrefix+"/commits/") && strings.HasSuffix(path, "/status"):
		sha := strings.TrimSuffix(strings.TrimPrefix(path, repoPrefix+"/commits/"), "/status")
		st, ok := f.statuses[sha]
		if !ok {
			return forgejoJSONResp(req, http.StatusOK, nil, map[string]any{"state": "", "statuses": []any{}}), nil
		}
		return forgejoJSONResp(req, http.StatusOK, nil, map[string]any{"state": st.State, "statuses": st.Statuses}), nil
	}

	return forgejoJSONResp(req, http.StatusNotFound, nil, map[string]any{"message": "unhandled " + req.Method + " " + path}), nil
}

func (f *fakeForgejoAPI) encodePR(pr *forgejoSimPR) map[string]any {
	htmlURL := pr.HTMLURL
	if htmlURL == "" {
		htmlURL = f.webBase + "/" + f.owner + "/" + f.repo + "/pulls/" + strconv.Itoa(pr.Number)
	}
	return map[string]any{
		"number":           pr.Number,
		"title":            pr.Title,
		"html_url":         htmlURL,
		"state":            pr.State,
		"draft":            pr.Draft,
		"wip":              pr.Draft,
		"merged":           pr.Merged,
		"mergeable":        pr.Mergeable,
		"merge_commit_sha": pr.MergeCommitSHA,
		"created_at":       pr.CreatedAt.UTC().Format(time.RFC3339),
		"updated_at":       pr.UpdatedAt.UTC().Format(time.RFC3339),
		"head": map[string]any{
			"label": pr.HeadRef,
			"ref":   pr.HeadRef,
			"sha":   pr.HeadSHA,
			"repo":  map[string]any{"full_name": f.owner + "/" + f.repo},
		},
		"base": map[string]any{"label": pr.BaseRef, "ref": pr.BaseRef, "sha": f.refs[pr.BaseRef]},
	}
}

func forgejoJSONResp(req *http.Request, code int, extra http.Header, v any) *http.Response {
	raw, _ := json.Marshal(v)
	hdr := make(http.Header)
	for k, vals := range extra {
		hdr[k] = append([]string(nil), vals...)
	}
	hdr.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: code,
		Header:     hdr,
		Body:       io.NopCloser(strings.NewReader(string(raw))),
		Request:    req,
	}
}

type forgejoTestCustody struct {
	hostKind string
	webBase  string
	host     *gp.Gitea
	tenant   model.TenantID
	ws       model.ID
}

func (c *forgejoTestCustody) CredentialBinding(_ context.Context, tn model.TenantID, ws model.ID, id string) (CredentialBinding, error) {
	if tn != c.tenant || ws != c.ws || id != "cb-forge" {
		return CredentialBinding{}, ErrBindingNotApproved
	}
	return CredentialBinding{ID: id, Version: 1, Host: c.hostKind, AllowedOwners: []string{"acme"}}, nil
}

func (c *forgejoTestCustody) RepositoryBinding(ctx context.Context, tn model.TenantID, ws model.ID, id string) (RepositoryBinding, error) {
	return c.ReadRepositoryBinding(ctx, tn, ws, id)
}

func (c *forgejoTestCustody) ReadRepositoryBinding(_ context.Context, tn model.TenantID, ws model.ID, id string) (RepositoryBinding, error) {
	if tn != c.tenant || ws != c.ws || id != "rb-forge" {
		return RepositoryBinding{}, ErrBindingNotApproved
	}
	return RepositoryBinding{ID: id, Version: 1, RepoID: "forge/acme/widgets", Owner: "acme", Name: "widgets", LocalPath: "/srv/olivares/gitpublish/forge.git"}, nil
}

func (c *forgejoTestCustody) RepositoryWebBase(_ context.Context, tn model.TenantID, ws model.ID, id string) (string, error) {
	if tn != c.tenant || ws != c.ws || id != "rb-forge" {
		return "", ErrBindingNotApproved
	}
	return c.webBase, nil
}

func (c *forgejoTestCustody) RepositoryName(_ context.Context, tn model.TenantID, ws model.ID, id string) (string, error) {
	if tn != c.tenant || ws != c.ws || id != "rb-forge" {
		return "", ErrBindingNotApproved
	}
	return "acme/widgets", nil
}

func (c *forgejoTestCustody) OpenHost(context.Context, model.TenantID, CredentialBinding, RepositoryBinding) (gp.Host, error) {
	return c.host, nil
}

type forgejoTestGit struct {
	api       *fakeForgejoAPI
	changed   []string
	workflows bool
}

func (g *forgejoTestGit) CommitTree(_ context.Context, _, commit string) (string, error) {
	g.api.mu.Lock()
	defer g.api.mu.Unlock()
	if tree, ok := g.api.trees[commit]; ok {
		return tree, nil
	}
	return "", gp.ErrContent
}

func (g *forgejoTestGit) PathsChanged(_ context.Context, _, _, _ string, paths []string) (bool, error) {
	for _, changed := range g.changed {
		for _, ci := range paths {
			if strings.HasPrefix(changed, ci+"/") || changed == ci {
				return true, nil
			}
		}
	}
	return g.workflows, nil
}

func (g *forgejoTestGit) ChangedPaths(context.Context, string, string, string, bool) ([]string, error) {
	return g.changed, nil
}

func (g *forgejoTestGit) ReplayedPaths(context.Context, string, string, string) ([]string, error) {
	return g.changed, nil
}

func (g *forgejoTestGit) Push(_ context.Context, r gp.PushRequest) (gp.Result, error) {
	g.api.mu.Lock()
	defer g.api.mu.Unlock()
	branch := strings.TrimPrefix(r.Ref, "refs/heads/")
	cur, exists := g.api.refs[branch]
	if (r.ExpectedOld == "" && exists) || (r.ExpectedOld != "" && cur != r.ExpectedOld) {
		return gp.Result{Class: gp.Rejected, Reason: "stale_lease"}, nil
	}
	g.api.refs[branch] = r.Commit
	return gp.Result{Class: gp.Applied}, nil
}

func (g *forgejoTestGit) RemoteHeads(context.Context, gp.RemoteRef) ([]string, error) {
	g.api.mu.Lock()
	defer g.api.mu.Unlock()
	out := make([]string, 0, len(g.api.refs))
	for _, sha := range g.api.refs {
		out = append(out, sha)
	}
	return out, nil
}

func (g *forgejoTestGit) Fetch(context.Context, string, string, string) error {
	return nil
}

// TestForgejoAndGiteaEndToEndLifecycle verifies the full publication lifecycle for
// self-hosted Forgejo and Gitea targets across custom HTTPS ports (:3000) and subpaths
// (/git): single-approval Ship, complete open PR listing on *gp.Gitea (including PRs
// opened directly on the host), PR watching and outbound status/merge polling wakeups,
// merge with observed merge commit/tree, issue comments with /pulls/<n> links, workflow
// path refusal (.forgejo/workflows and .gitea/workflows), and redirect refusal.
func TestForgejoAndGiteaEndToEndLifecycle(t *testing.T) {
	for _, tc := range []struct {
		kind    string
		webBase string
		host    string
		ciFile  string
	}{
		{kind: "forgejo", webBase: "https://forgejo.acme.example:3000", host: "forgejo.acme.example", ciFile: ".forgejo/workflows/release.yml"},
		{kind: "gitea", webBase: "https://gitea.acme.example/git", host: "gitea.acme.example", ciFile: ".gitea/workflows/ci.yml"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx := context.Background()
			sim := newFakeForgejoAPI(tc.webBase, "acme", "widgets", "forge-pat-secret")
			adapter, err := gp.NewGitea(gp.GiteaConfig{
				APIBase:      tc.webBase,
				AllowedHosts: []string{tc.host},
				Owner:        "acme",
				Repo:         "widgets",
				Token:        gp.NewSecret("forge-pat-secret"),
			}, sim)
			if err != nil {
				t.Fatalf("NewGitea: %v", err)
			}

			ws := model.NewID()
			authz := &fakeAuthority{deny: map[model.ID]error{}}
			gitExec := &forgejoTestGit{api: sim, changed: []string{"internal/service.go"}}
			custody := &forgejoTestCustody{hostKind: tc.kind, webBase: tc.webBase, host: adapter}
			gate := &fakeGate{state: GatePending, ref: "appr-forge-1"}
			sessions := &fakeSessions{workspace: ws, run: runOne, dir: "/tmp/ws-forge", launcher: userA}
			work := &fakeWork{head: gp.LocalHead{Branch: "olivares/feat-forge", Commit: shaSession, Tree: shaTree, Committed: true, Paths: []string{"internal/service.go"}}}

			m := New(Options{
				ScanSecrets:     cleanPublicationScan,
				Custody:         custody,
				Git:             gitExec,
				Authority:       authz,
				Gate:            gate,
				Sessions:        sessions,
				Work:            work,
				DispatchTimeout: 2 * time.Second,
			})
			var wokenEvents [][]PRWatchEvent
			m.UsePRWatch(PRWatchHooks{
				WakeSession: func(_ context.Context, _ model.TenantID, _ model.ID, _ string, events []PRWatchEvent) error {
					wokenEvents = append(wokenEvents, events)
					return nil
				},
			})

			st, err := engine.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, m.RegisterSchema)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })

			var tenant model.TenantID
			if err := st.System(ctx, func(sys store.SystemScope) error {
				if _, e := sys.EnsureSystemTenant(ctx); e != nil {
					return e
				}
				org, e := sys.CreateOrg(ctx, model.Org{Name: "acme", Slug: "acme-" + tc.kind, Status: model.StatusActive})
				tenant = org.TenantID
				return e
			}); err != nil {
				t.Fatal(err)
			}
			m.UseData(api.NewModuleData(st))
			custody.tenant, custody.ws = tenant, ws

			admin := Caller{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: adminU, CredID: model.NewID(), AAL: 3}}
			user := Caller{Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: userA, CredID: credA, AAL: 1}}

			tg, err := m.CreateTarget(ctx, admin, TargetInput{
				Workspace:         ws,
				CredentialBinding: "cb-forge",
				RepositoryBinding: "rb-forge",
				PushPrefix:        "olivares/",
				MergeBases:        []string{"main"},
			})
			if err != nil {
				t.Fatalf("CreateTarget: %v", err)
			}

			// 1. Ship asks for ONE governed approval of the publication as a whole.
			shipIn := ShipInput{
				Target:      tg.ID,
				OperationID: "ship-forge-1",
				SessionRun:  runOne,
				Message:     "Implement Forgejo publication",
				Title:       "Implement Forgejo publication",
				Body:        "Governed publication.",
				Base:        "main",
			}
			waiting, err := m.Ship(ctx, user, shipIn)
			if err != nil || waiting.State != ShipAwaitingApproval || waiting.Approval != "appr-forge-1" {
				t.Fatalf("pending ship = %+v, err=%v", waiting, err)
			}
			if len(gate.asked) != 1 {
				t.Fatalf("gate asked %d times while pending, want 1", len(gate.asked))
			}

			// Once approved, Ship pushes AND opens the pull request without asking a second approval.
			gate.state = GateGranted
			shipped, err := m.Ship(ctx, user, shipIn)
			if err != nil || shipped.State != ShipShipped || shipped.PullRequest == nil {
				t.Fatalf("granted ship = %+v, err=%v", shipped, err)
			}
			if len(gate.asked) != 2 {
				t.Fatalf("gate asked %d times across pending+granted ship, want 2 (1 per Ship call, 0 extra for PR)", len(gate.asked))
			}
			wantPRURL := tc.webBase + "/acme/widgets/pulls/1"
			if shipped.PullRequestURL != wantPRURL {
				t.Fatalf("PullRequestURL = %q, want %q", shipped.PullRequestURL, wantPRURL)
			}

			// 2. HostPullRequests lists every open PR on *gp.Gitea, including a PR opened directly
			// on the host that Olivares never recorded, building URLs strictly from the binding.
			sim.mu.Lock()
			sim.nextPR = 2
			sim.prs[2] = &forgejoSimPR{
				Number:    2,
				Title:     "WIP: Opened directly on the forge",
				State:     "open",
				Draft:     true,
				Mergeable: true,
				HTMLURL:   "https://evil.example/acme/widgets/pulls/2",
				HeadRef:   "contrib/fix",
				HeadSHA:   shaCommit,
				BaseRef:   "main",
				CreatedAt: time.Date(2026, 12, 25, 12, 10, 0, 0, time.UTC),
				UpdatedAt: time.Date(2026, 12, 25, 12, 10, 0, 0, time.UTC),
			}
			sim.mu.Unlock()

			pulls, more, err := m.HostPullRequests(ctx, user, tg.ID)
			if err != nil {
				t.Fatalf("HostPullRequests: %v", err)
			}
			wantPR2URL := tc.webBase + "/acme/widgets/pulls/2"
			if more || len(pulls) != 2 || pulls[0].Number != 2 || !pulls[0].Draft || pulls[0].URL != wantPR2URL || pulls[1].Number != 1 || pulls[1].URL != wantPRURL {
				t.Fatalf("HostPullRequests = %+v (more=%v)", pulls, more)
			}

			// 3. WatchPullRequest matches the Forgejo/Gitea PR URL (including custom port :3000 and subpath /git),
			// and SweepWatchedPullRequests observes commit status failures over *gp.Gitea.
			watched, err := m.WatchPullRequest(ctx, user, ws, runOne, PRRefInput{URL: wantPRURL}, nil)
			if err != nil || !watched.Watching || watched.Number != 1 {
				t.Fatalf("WatchPullRequest(%q) = %+v, err=%v", wantPRURL, watched, err)
			}
			sim.mu.Lock()
			sim.statuses[shaSession] = forgejoSimStatus{
				State:    "failure",
				Statuses: []map[string]any{{"context": "ci/forge-actions", "status": "failure"}},
			}
			sim.mu.Unlock()
			if err := m.SweepWatchedPullRequests(ctx, tenant); err != nil {
				t.Fatalf("SweepWatchedPullRequests (status failure): %v", err)
			}
			if len(wokenEvents) != 1 || len(wokenEvents[0]) != 1 || wokenEvents[0][0].Kind != PRWatchEventCheckFailed {
				t.Fatalf("status sweep wokenEvents = %+v, want check_failed", wokenEvents)
			}

			// 4. Issue comment accepts the /pulls/1 URL on custom ports and subpaths, and its machine
			// comment does not wake the watched session on the next sweep.
			gate.state = ""
			commentRec, err := m.Comment(ctx, user, IssueCommentInput{
				Target:         tg.ID,
				OperationID:    "comment-forge-1",
				Number:         1,
				State:          "completed",
				PullRequestURL: wantPRURL,
			})
			if err != nil || commentRec.Answer != StateApplied {
				t.Fatalf("Comment(%q) = %+v, err=%v", wantPRURL, commentRec, err)
			}
			if err := m.SweepWatchedPullRequests(ctx, tenant); err != nil {
				t.Fatalf("SweepWatchedPullRequests (machine comment): %v", err)
			}
			if len(wokenEvents) != 1 {
				t.Fatalf("machine comment triggered wakeup: %+v", wokenEvents)
			}

			// 5. Workflow modification under .forgejo/workflows or .gitea/workflows is refused before push.
			gitExec.changed = []string{tc.ciFile}
			sim.mu.Lock()
			sim.trees[shaOther] = shaTree
			sim.mu.Unlock()
			if _, err := m.Push(ctx, user, PushInput{
				Target:      tg.ID,
				OperationID: "push-ci-refused",
				Ref:         "refs/heads/olivares/ci-attempt",
				Commit:      shaOther,
				Tree:        shaTree,
			}); codeOf(err) != "workflow_change_refused" {
				t.Fatalf("workflow change on %s = %v, want workflow_change_refused", tc.ciFile, err)
			}
			gitExec.changed = []string{"internal/service.go"}

			// 6. Redirect from the Forgejo/Gitea server is refused fail-closed.
			sim.mu.Lock()
			sim.redirectNext = true
			sim.mu.Unlock()
			if _, err := m.Merge(ctx, admin, MergeInput{
				Target:       tg.ID,
				OperationID:  "merge-redirect-refused",
				Number:       1,
				ExpectedHead: shaSession,
				Method:       "merge",
			}); codeOf(err) != "host_unavailable" {
				t.Fatalf("redirected host = %v, want host_unavailable", err)
			}

			// 7. Merge by a second person (admin at AAL3) applies and records observed merge commit & tree,
			// and the watch sweep delivers state_changed and closes the active watch.
			merged, err := m.Merge(ctx, admin, MergeInput{
				Target:       tg.ID,
				OperationID:  "merge-forge-1",
				Number:       1,
				ExpectedHead: shaSession,
				Method:       "merge",
			})
			if err != nil || merged.Answer != StateApplied || merged.Intent.Observed.MergeCommitSHA != shaMerged || merged.Intent.Observed.MergeTree != shaTree {
				t.Fatalf("Merge = %+v, err=%v", merged, err)
			}
			if err := m.SweepWatchedPullRequests(ctx, tenant); err != nil {
				t.Fatalf("SweepWatchedPullRequests (after merge): %v", err)
			}
			if len(wokenEvents) != 2 || wokenEvents[1][0].Kind != PRWatchEventStateChanged {
				t.Fatalf("merge sweep wokenEvents = %+v, want state_changed", wokenEvents)
			}
			active, err := m.HasActiveWatchForRun(ctx, tenant, ws, runOne)
			if err != nil || active {
				t.Fatalf("watch still active after merge: active=%v err=%v", active, err)
			}
		})
	}
}
