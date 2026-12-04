// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeForge is a Gitea/Forgejo server's /api/v1 for one repository, acme/widgets,
// as far as the adapter calls it. It keeps the pull requests it is asked to open.
// maxItems is the server's cap on a page (MAX_RESPONSE_ITEMS; 0 is none). The
// issue's comment list ignores page and limit, as Gitea's does, unless
// pageComments is set.
type fakeForge struct {
	t            *testing.T
	token        string
	maxItems     int
	pageComments bool
	mu           sync.Mutex
	pulls        []map[string]any
	notes        []map[string]any
	merges       []map[string]any
}

func (f *fakeForge) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "token "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"token is required"}`)
		return
	}
	const repo = "/api/v1/repos/acme/widgets"
	path := r.URL.EscapedPath()
	write := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	decode := func() map[string]any {
		var in map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &in)
		return in
	}
	switch {
	case r.Method == http.MethodGet && path == "/api/v1/user":
		write(http.StatusOK, map[string]any{"id": 7, "login": "publisher"})
	case r.Method == http.MethodGet && path == repo:
		write(http.StatusOK, map[string]any{"default_branch": "main"})
	case r.Method == http.MethodGet && path == repo+"/branches/main":
		write(http.StatusOK, map[string]any{"name": "main", "protected": true, "commit": map[string]any{"id": "b0"}})
	case r.Method == http.MethodGet && path == repo+"/branches/olivares/run-1":
		write(http.StatusOK, map[string]any{"name": "olivares/run-1", "protected": false, "commit": map[string]any{"id": "c1"}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, repo+"/branches/"):
		write(http.StatusNotFound, map[string]any{"message": "not found"})
	case r.Method == http.MethodGet && path == repo+"/git/commits/c1":
		write(http.StatusOK, map[string]any{"sha": "c1", "commit": map[string]any{"tree": map[string]any{"sha": "t1"}}})
	case r.Method == http.MethodPost && path == repo+"/pulls":
		in := decode()
		for _, p := range f.pulls {
			if p["state"] == "open" && p["head"].(map[string]any)["ref"] == in["head"] && p["base"].(map[string]any)["ref"] == in["base"] {
				write(http.StatusConflict, map[string]any{"message": "pull request already exists for these targets"})
				return
			}
		}
		p := map[string]any{"number": len(f.pulls) + 1, "state": "open", "title": in["title"], "body": in["body"],
			"head": map[string]any{"ref": in["head"], "sha": "c1", "repo": map[string]any{"full_name": "acme/widgets"}}, "base": map[string]any{"ref": in["base"]}, "created_at": "2026-11-16T12:00:00Z"}
		f.pulls = append(f.pulls, p)
		write(http.StatusCreated, p)
	case r.Method == http.MethodGet && path == repo+"/pulls":
		// The list pages by page and limit and does not filter by branch.
		page, limit, ok := f.paging(r)
		if r.URL.Query().Get("state") != "open" || !ok {
			write(http.StatusBadRequest, map[string]any{"message": "bad query"})
			return
		}
		var open []map[string]any
		for _, p := range f.pulls {
			if p["state"] == "open" {
				open = append(open, p)
			}
		}
		from, to := min((page-1)*limit, len(open)), min(page*limit, len(open))
		write(http.StatusOK, open[from:to])
	case r.Method == http.MethodGet && strings.HasPrefix(path, repo+"/pulls/"):
		n, _ := strconv.Atoi(strings.TrimPrefix(path, repo+"/pulls/"))
		if n < 1 || n > len(f.pulls) {
			write(http.StatusNotFound, map[string]any{"message": "not found"})
			return
		}
		write(http.StatusOK, f.pulls[n-1])
	case r.Method == http.MethodPost && strings.HasPrefix(path, repo+"/pulls/") && strings.HasSuffix(path, "/merge"):
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, repo+"/pulls/"), "/merge"))
		in := decode()
		f.merges = append(f.merges, in)
		p := f.pulls[n-1]
		if in["head_commit_id"] != p["head"].(map[string]any)["sha"] {
			write(http.StatusConflict, map[string]any{"message": "head out of date"})
			return
		}
		p["state"], p["merged"], p["merge_commit_sha"] = "closed", true, "m"+strconv.Itoa(n)
		w.WriteHeader(http.StatusOK) // the server answers a merge with no body
	case r.Method == http.MethodPost && strings.HasPrefix(path, repo+"/issues/") && strings.HasSuffix(path, "/comments"):
		in := decode()
		c := map[string]any{"id": len(f.notes) + 100, "body": in["body"], "html_url": "https://git.example.com/acme/widgets/pulls/1#issuecomment-" + strconv.Itoa(len(f.notes)+100), "created_at": "2026-11-16T12:01:00Z"}
		f.notes = append(f.notes, c)
		write(http.StatusCreated, c)
	case r.Method == http.MethodGet && strings.HasPrefix(path, repo+"/issues/") && strings.HasSuffix(path, "/comments"):
		page, limit, ok := f.paging(r)
		if !f.pageComments || !ok {
			write(http.StatusOK, f.notes)
			return
		}
		from, to := min((page-1)*limit, len(f.notes)), min(page*limit, len(f.notes))
		write(http.StatusOK, f.notes[from:to])
	default:
		f.t.Errorf("the adapter called the forge outside its API: %s %s", r.Method, r.URL.RequestURI())
		write(http.StatusNotFound, map[string]any{"message": "not found"})
	}
}

// paging reads page and limit as the server does: limit is capped at maxItems.
func (f *fakeForge) paging(r *http.Request) (page, limit int, ok bool) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	if f.maxItems > 0 {
		limit = min(limit, f.maxItems)
	}
	return page, limit, page >= 1 && limit >= 1
}

// forgeHost opens the kind's adapter for acme/widgets through the row, as custody does.
func forgeHost(t *testing.T, kind string, f *fakeForge) (Host, *routeDoer) {
	t.Helper()
	k, ok := LookupTargetKind(kind)
	if !ok {
		t.Fatalf("kind %q is not a target kind", kind)
	}
	row, err := k.Bind(map[string]string{"api_base": "https://git.example.com", "owner": "acme", PublicationRepositoriesKey: "acme/widgets", PublicationCredentialKey: "store:git-host/forge"})
	if err != nil {
		t.Fatal(err)
	}
	if row.Owner() != "acme" || row.WebBase() != "https://git.example.com" {
		t.Fatalf("%s row: owner %q web base %q", kind, row.Owner(), row.WebBase())
	}
	d := newFake(t, f.serve)
	host, err := row.Open("acme/widgets", NewSecret(f.token), HostDependencies{HTTP: d})
	if err != nil {
		t.Fatal(err)
	}
	return host, d
}

// Gitea and Forgejo pull requests: a pull request is opened, found, merged at its
// head and commented on through the server's own API, against a fake forge, for
// both kinds with one adapter.
func TestGiteaAndForgejoPullRequestsAgainstAFakeForge(t *testing.T) {
	for _, kind := range []string{"gitea", "forgejo"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			f := &fakeForge{t: t, token: "forge-token-" + kind}
			host, d := forgeHost(t, kind, f)
			caps := TargetCapabilitiesFor(kind)
			for _, e := range []Effect{EffectPush, EffectPullRequest, EffectMerge, EffectIssueComment} {
				if !caps.Supports(e, "merge") {
					t.Fatalf("%s does not offer %v", kind, e)
				}
			}
			tok, err := host.Mint(ctx, EffectPullRequest)
			if err != nil {
				t.Fatal(err)
			}
			if ref, err := host.Ref(ctx, tok, "olivares/run-1"); err != nil || ref.State != RefPresent || ref.SHA != "c1" {
				t.Fatalf("ref = %+v, %v", ref, err)
			}
			if ref, err := host.Ref(ctx, tok, "gone"); err != nil || ref.State != RefNotFoundOrHidden {
				t.Fatalf("missing ref = %+v, %v", ref, err)
			}
			if info, err := host.Branch(ctx, tok, "main"); err != nil || info != (BranchInfo{Default: "main", Exists: true, Protected: true}) {
				t.Fatalf("branch = %+v, %v", info, err)
			}
			if tree, err := host.CommitTree(ctx, tok, "c1"); err != nil || tree != "t1" {
				t.Fatalf("tree = %q, %v", tree, err)
			}
			if open, err := host.OpenChanges(ctx, tok, "olivares/run-1", "main"); err != nil || len(open) != 0 {
				t.Fatalf("open before = %+v, %v", open, err)
			}
			pr, res := host.CreateChange(ctx, tok, ChangeSpec{Head: "olivares/run-1", Base: "main", Title: "Run 1", Body: "From a session", Draft: true})
			if res.Class != Applied || pr.Number != 1 || !pr.Open || pr.HeadRef != "olivares/run-1" || pr.BaseRef != "main" || pr.HeadSHA != "c1" {
				t.Fatalf("create = %+v, %+v", pr, res)
			}
			if title := f.pulls[0]["title"]; title != "WIP: Run 1" {
				t.Fatalf("a draft is opened as %q, want the WIP prefix", title)
			}
			if _, res := host.CreateChange(ctx, tok, ChangeSpec{Head: "olivares/run-1", Base: "main", Title: "Again"}); res.Class != Rejected || res.Reason != "pull_request_exists" {
				t.Fatalf("a second pull request for the same branches = %+v", res)
			}
			// Another branch's pull request is on the list and is not this one's.
			f.pulls = append(f.pulls, map[string]any{"number": 2, "state": "open", "head": map[string]any{"ref": "other", "sha": "o1"}, "base": map[string]any{"ref": "main"}})
			if open, err := host.OpenChanges(ctx, tok, "olivares/run-1", "main"); err != nil || len(open) != 1 || open[0].Number != 1 {
				t.Fatalf("open = %+v, %v", open, err)
			}
			if got, err := host.GetChange(ctx, tok, 1); err != nil || got.Number != 1 || !got.Open {
				t.Fatalf("get = %+v, %v", got, err)
			}
			if _, res := host.MergeChange(ctx, tok, 1, "stale", "squash"); res.Class != Rejected || res.Reason != "head_mismatch" {
				t.Fatalf("a merge at another head = %+v", res)
			}
			out, res := host.MergeChange(ctx, tok, 1, "c1", "squash")
			if res.Class != Applied || !out.Merged || out.MergeCommitSHA != "m1" {
				t.Fatalf("merge = %+v, %+v", out, res)
			}
			if last := f.merges[len(f.merges)-1]; last["Do"] != "squash" || last["head_commit_id"] != "c1" {
				t.Fatalf("the merge sent %+v", last)
			}
			if _, res := host.MergeChange(ctx, tok, 1, "c1", "fast-forward"); res.Class != Rejected || res.Reason != "unsupported_method" {
				t.Fatalf("an unknown merge method = %+v", res)
			}
			comment, res := CreateComment(ctx, host, tok, CommentSpec{Number: 1, Body: "Olivares run result: completed"})
			if res.Class != Applied || comment.ID != "100" || comment.Body != "Olivares run result: completed" {
				t.Fatalf("comment = %+v, %+v", comment, res)
			}
			if list, err := ListComments(ctx, host, tok, 1); err != nil || len(list) != 1 || list[0].ID != "100" {
				t.Fatalf("comments = %+v, %v", list, err)
			}
			pushURL, scheme, header := host.PushTarget(tok)
			wantBasic := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(f.token+":x-oauth-basic"))
			if pushURL != "https://git.example.com/acme/widgets.git" || scheme != "https" || header.Reveal() != wantBasic {
				t.Fatalf("push target = %q %q (header %t)", pushURL, scheme, header.Reveal() == wantBasic)
			}
			// Every call went to the approved server, never elsewhere.
			for _, r := range d.requests() {
				if r.URL.Host != "git.example.com" || !strings.HasPrefix(r.URL.Path, "/api/v1/") {
					t.Fatalf("a call left the approved API: %s", r.URL)
				}
			}
		})
	}
}

// A LAN forge listens on its own port (Forgejo's default is 3000): the approved
// row's origin, port included, is where every API call, the push and the pull
// request links go.
func TestForgeOnItsOwnPortPublishes(t *testing.T) {
	for _, kind := range []string{"gitea", "forgejo"} {
		t.Run(kind, func(t *testing.T) {
			f := &fakeForge{t: t, token: "lan-" + kind}
			k, _ := LookupTargetKind(kind)
			row, err := k.Bind(map[string]string{"api_base": "https://git.lan.example:3000", "owner": "acme", PublicationRepositoriesKey: "acme/widgets", PublicationCredentialKey: "store:git-host/forge"})
			if err != nil {
				t.Fatal(err)
			}
			if row.WebBase() != "https://git.lan.example:3000" {
				t.Fatalf("web base = %q", row.WebBase())
			}
			d := newFake(t, f.serve)
			host, err := row.Open("acme/widgets", NewSecret(f.token), HostDependencies{HTTP: d})
			if err != nil {
				t.Fatalf("a forge on its own port is refused: %v", err)
			}
			tok, err := host.Mint(context.Background(), EffectPullRequest)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range d.requests() {
				if r.URL.Host != "git.lan.example:3000" {
					t.Fatalf("a call left the approved origin: %s", r.URL)
				}
			}
			if pushURL, _, _ := host.PushTarget(tok); pushURL != "https://git.lan.example:3000/acme/widgets.git" {
				t.Fatalf("push target = %q", pushURL)
			}
		})
	}
}

// The binding's limits: a token the server refuses is a refused credential, a
// repository the row does not list is not opened, and a row without its server
// opens nothing (there is no public default for these kinds).
func TestGiteaBindingRefusals(t *testing.T) {
	f := &fakeForge{t: t, token: "right"}
	k, _ := LookupTargetKind("forgejo")
	row, err := k.Bind(map[string]string{"api_base": "https://git.example.com", "owner": "acme", PublicationRepositoriesKey: "acme/widgets"})
	if err != nil {
		t.Fatal(err)
	}
	d := newFake(t, f.serve)
	host, err := row.Open("acme/widgets", NewSecret("wrong"), HostDependencies{HTTP: d})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.Mint(context.Background(), EffectPush); !errors.Is(err, ErrCredentialRefused) {
		t.Fatalf("a refused token: %v, want ErrCredentialRefused", err)
	}
	if _, err := row.Open("acme/other", NewSecret("right"), HostDependencies{HTTP: d}); !errors.Is(err, ErrTargetRepository) {
		t.Fatalf("an unlisted repository: %v, want ErrTargetRepository", err)
	}
	bare, err := k.Bind(map[string]string{"owner": "acme", PublicationRepositoriesKey: "acme/widgets"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bare.Repository("acme/widgets"); !errors.Is(err, ErrEndpoint) {
		t.Fatalf("a row without its server: %v, want ErrEndpoint", err)
	}
	for _, base := range []string{"http://git.example.com", "https://10.0.0.5", "https://git.example.com:0"} {
		r, _ := k.Bind(map[string]string{"api_base": base, "owner": "acme", PublicationRepositoriesKey: "acme/widgets"})
		if _, err := r.Repository("acme/widgets"); !errors.Is(err, ErrEndpoint) {
			t.Errorf("api_base %s: %v, want ErrEndpoint", base, err)
		}
	}
}

// A server whose page cap (MAX_RESPONSE_ITEMS) is below the page the adapter asks
// for answers short pages that are not the last: the pull request and the comments
// on page 2 are still found. A fork's pull request with a branch of the same name,
// at the same or another commit, is not the bound repository's.
func TestGiteaListsReadEveryPageAndOnlyTheRepositorysBranch(t *testing.T) {
	ctx := context.Background()
	pull := func(n int, ref, sha, repo string) map[string]any {
		return map[string]any{"number": n, "state": "open", "head": map[string]any{"ref": ref, "sha": sha, "repo": map[string]any{"full_name": repo}}, "base": map[string]any{"ref": "main"}}
	}
	for _, kind := range []string{"gitea", "forgejo"} {
		t.Run(kind, func(t *testing.T) {
			f := &fakeForge{t: t, token: "forge-token-" + kind, maxItems: 20, pageComments: true}
			for n := 1; n <= 25; n++ {
				f.pulls = append(f.pulls, pull(n, "other-"+strconv.Itoa(n), "o", "acme/widgets"))
			}
			f.pulls = append(f.pulls,
				pull(26, "olivares/run-1", "c1", "mallory/widgets"),
				pull(27, "olivares/run-1", "f1", "mallory/widgets"),
				map[string]any{"number": 28, "state": "open", "head": map[string]any{"ref": "olivares/run-1", "sha": "c1", "repo": nil}, "base": map[string]any{"ref": "main"}},
			)
			for n := 1; n <= 25; n++ {
				f.notes = append(f.notes, map[string]any{"id": 100 + n, "body": "note " + strconv.Itoa(n), "created_at": "2026-11-16T12:01:00Z"})
			}
			host, _ := forgeHost(t, kind, f)
			tok, err := host.Mint(ctx, EffectPullRequest)
			if err != nil {
				t.Fatal(err)
			}
			if open, err := host.OpenChanges(ctx, tok, "olivares/run-1", "main"); err != nil || len(open) != 0 {
				t.Fatalf("a fork's pull requests were taken for the repository's: %+v, %v", open, err)
			}
			f.pulls = append(f.pulls, pull(29, "olivares/run-1", "c1", "Acme/Widgets"))
			if open, err := host.OpenChanges(ctx, tok, "olivares/run-1", "main"); err != nil || len(open) != 1 || open[0].Number != 29 {
				t.Fatalf("the repository's pull request on page 2 = %+v, %v", open, err)
			}
			list, err := ListComments(ctx, host, tok, 29)
			if err != nil || len(list) != 25 || list[24].ID != "125" {
				t.Fatalf("comments over two capped pages = %d, %v", len(list), err)
			}
		})
	}
}
