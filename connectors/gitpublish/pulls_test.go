// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const listToken = "ghs_list_token_never_echoed"

func giteaForAt(t *testing.T, apiBase, host string, d Doer) *Gitea {
	t.Helper()
	g, err := NewGitea(GiteaConfig{
		APIBase:      apiBase,
		AllowedHosts: []string{host},
		Owner:        "acme",
		Repo:         "widgets",
		Token:        NewSecret("gitea-pat-bot"),
	}, d)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func giteaFor(t *testing.T, d Doer) *Gitea {
	t.Helper()
	return giteaForAt(t, "https://forgejo.acme.example:3000", "forgejo.acme.example", d)
}

func TestGitHubListsOpenPullRequests(t *testing.T) {
	_, key := testKey(t)
	d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/widgets/pulls" || r.Header.Get("Authorization") != "Bearer "+listToken {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if q := r.URL.Query(); q.Get("state") != "open" || q.Get("head") != "" || q.Get("base") != "" {
			t.Errorf("query = %s; want every open pull request of the repository", r.URL.RawQuery)
		}
		// The page URL the host sends is never served: the link is built from the binding.
		_, _ = io.WriteString(w, `[
			{"number":12,"title":"Opened on the host","state":"open","draft":false,"html_url":"https://evil.example/x","updated_at":"2026-11-14T10:00:00Z","head":{"ref":"feature/a"},"base":{"ref":"main"}},
			{"number":11,"title":"Still a draft","state":"open","draft":true,"updated_at":"2026-11-13T10:00:00Z","head":{"ref":"olivares/b"},"base":{"ref":"main"}}
		]`)
	})
	g := githubFor(t, d, key)
	list, more, err := ListOpenPullRequests(context.Background(), g, Token{secret: NewSecret(listToken)})
	if err != nil || more {
		t.Fatalf("list = %v, more %t", err, more)
	}
	want := []PullRequest{
		{Number: 12, Title: "Opened on the host", URL: "https://github.com/acme/widgets/pull/12", HeadRef: "feature/a", BaseRef: "main", UpdatedAt: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)},
		{Number: 11, Title: "Still a draft", Draft: true, URL: "https://github.com/acme/widgets/pull/11", HeadRef: "olivares/b", BaseRef: "main", UpdatedAt: time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)},
	}
	if fmt.Sprint(list) != fmt.Sprint(want) {
		t.Fatalf("list = %+v\nwant %+v", list, want)
	}
}

func TestGitHubPullRequestListStopsAtItsPageBound(t *testing.T) {
	_, key := testKey(t)
	var pages atomic.Int32
	d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		n := pages.Add(1)
		w.Header().Set("Link", fmt.Sprintf(`<https://api.github.com/repos/acme/widgets/pulls?state=open&page=%d>; rel="next"`, n+1))
		_, _ = fmt.Fprintf(w, `[{"number":%d,"title":"p","state":"open","head":{"ref":"h"},"base":{"ref":"main"}}]`, n)
	})
	list, more, err := ListOpenPullRequests(context.Background(), githubFor(t, d, key), Token{secret: NewSecret(listToken)})
	if err != nil || !more || len(list) != openListPages || pages.Load() != openListPages {
		t.Fatalf("list %d, more %t, pages read %d, err %v; want %d and more", len(list), more, pages.Load(), err, openListPages)
	}
}

func TestGitHubPullRequestListRefusesAnotherOrigin(t *testing.T) {
	_, key := testKey(t)
	d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<https://evil.example/repos/acme/widgets/pulls?page=2>; rel="next"`)
		_, _ = io.WriteString(w, `[]`)
	})
	if _, _, err := ListOpenPullRequests(context.Background(), githubFor(t, d, key), Token{secret: NewSecret(listToken)}); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("err = %v; want ErrHostUnavailable, never a partial list", err)
	}
}

// Each host failure is its own state: refused, rate-limited or unavailable. None is an
// empty list, and no error carries the token.
func TestPullRequestListHostErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header map[string]string
		want   error
	}{
		{"unauthorized", http.StatusUnauthorized, nil, ErrCredentialRefused},
		{"forbidden", http.StatusForbidden, nil, ErrCredentialRefused},
		{"repository hidden", http.StatusNotFound, nil, ErrCredentialRefused},
		{"primary rate limit", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, ErrRateLimited},
		{"secondary rate limit", http.StatusForbidden, map[string]string{"Retry-After": "60"}, ErrRateLimited},
		{"too many requests", http.StatusTooManyRequests, nil, ErrRateLimited},
		{"server error", http.StatusBadGateway, nil, ErrHostUnavailable},
		{"malformed", http.StatusOK, nil, ErrHostUnavailable},
	}
	_, key := testKey(t)
	for _, tc := range cases {
		for _, kind := range []string{"github", "gitlab", "gitea"} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
					for k, v := range tc.header {
						w.Header().Set(k, v)
					}
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, `{"message":"`+listToken+`"`)
				})
				var host Host = githubFor(t, d, key)
				switch kind {
				case "gitlab":
					host = gitlabFor(t, d)
				case "gitea":
					host = giteaFor(t, d)
				}
				list, _, err := ListOpenPullRequests(context.Background(), host, Token{secret: NewSecret(listToken)})
				if !errors.Is(err, tc.want) || list != nil {
					t.Fatalf("list %v, err %v; want %v", list, err, tc.want)
				}
				if strings.Contains(err.Error(), listToken) {
					t.Fatalf("the error carries the token: %v", err)
				}
			})
		}
	}
	d := newFake(t, func(http.ResponseWriter, *http.Request) {})
	d.srv.Close()
	if _, _, err := ListOpenPullRequests(context.Background(), githubFor(t, d, key), Token{secret: NewSecret(listToken)}); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("unreachable host: %v; want ErrHostUnavailable", err)
	}
}

func TestGitLabListsOpenMergeRequests(t *testing.T) {
	var pages atomic.Int32
	d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		pages.Add(1)
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/v4/projects/acme%2Ftools%2Fwidgets/merge_requests" || r.Header.Get("PRIVATE-TOKEN") != listToken {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		if q := r.URL.Query(); q.Get("state") != "opened" || q.Get("source_branch") != "" || q.Get("target_branch") != "" {
			t.Errorf("query = %s; want every opened merge request", r.URL.RawQuery)
		}
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("X-Next-Page", "2")
			_, _ = io.WriteString(w, `[{"iid":5,"title":"Opened on GitLab","state":"opened","draft":true,"web_url":"https://evil.example/x","updated_at":"2026-11-14T10:00:00Z","source_branch":"feature/a","target_branch":"main"}]`)
			return
		}
		_, _ = io.WriteString(w, `[{"iid":4,"title":"Second page","state":"opened","source_branch":"b","target_branch":"main"}]`)
	})
	list, more, err := ListOpenPullRequests(context.Background(), gitlabFor(t, d), Token{secret: NewSecret(listToken)})
	if err != nil || more || pages.Load() != 2 {
		t.Fatalf("list = %v, more %t, pages %d", err, more, pages.Load())
	}
	want := []PullRequest{
		{Number: 5, Title: "Opened on GitLab", Draft: true, URL: "https://gitlab.com/acme/tools/widgets/-/merge_requests/5", HeadRef: "feature/a", BaseRef: "main", UpdatedAt: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)},
		{Number: 4, Title: "Second page", URL: "https://gitlab.com/acme/tools/widgets/-/merge_requests/4", HeadRef: "b", BaseRef: "main"},
	}
	if fmt.Sprint(list) != fmt.Sprint(want) {
		t.Fatalf("list = %+v\nwant %+v", list, want)
	}
}

func TestGiteaListsOpenPullRequests(t *testing.T) {
	for _, tc := range []struct {
		name     string
		apiBase  string
		host     string
		pathRoot string
	}{
		{"custom port", "https://forgejo.acme.example:3000", "forgejo.acme.example", ""},
		{"subpath", "https://gitea.acme.example/git", "gitea.acme.example", "/git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pages atomic.Int32
			d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
				pages.Add(1)
				wantPath := tc.pathRoot + "/api/v1/repos/acme/widgets/pulls"
				if r.Method != http.MethodGet || r.URL.Path != wantPath || r.Header.Get("Authorization") != "token "+listToken {
					t.Errorf("request = %s %s (want %s)", r.Method, r.URL.Path, wantPath)
					http.NotFound(w, r)
					return
				}
				q := r.URL.Query()
				if q.Get("state") != "open" || q.Get("sort") != "recentupdate" || q.Get("limit") != "50" {
					t.Errorf("query = %s; want state=open&sort=recentupdate&limit=50", r.URL.RawQuery)
				}
				switch q.Get("page") {
				case "1":
					_, _ = io.WriteString(w, `[
						{"number":12,"title":"Opened on Forgejo","state":"open","draft":false,"html_url":"https://evil.example/x","updated_at":"2026-11-14T10:00:00Z","head":{"ref":"feature/a"},"base":{"ref":"main"}},
						{"number":11,"title":"WIP: Title prefix draft","state":"open","draft":false,"updated_at":"2026-11-13T10:00:00Z","head":{"ref":"olivares/b"},"base":{"ref":"main"}}
					]`)
				case "2":
					_, _ = io.WriteString(w, `[
						{"number":10,"title":"Flagged draft","state":"open","draft":true,"html_url":"https://evil.example/y","head":{"ref":"olivares/c"},"base":{"ref":"main"}},
						{"number":9,"title":"[WIP] Bracket draft","state":"open","wip":true,"head":{"ref":"olivares/d"},"base":{"ref":"main"}}
					]`)
				default:
					_, _ = io.WriteString(w, `[]`)
				}
			})
			g := giteaForAt(t, tc.apiBase, tc.host, d)
			list, more, err := ListOpenPullRequests(context.Background(), g, Token{secret: NewSecret(listToken)})
			if err != nil || more || pages.Load() != 3 {
				t.Fatalf("list = %v, more %t, pages %d", err, more, pages.Load())
			}
			want := []PullRequest{
				{Number: 12, Title: "Opened on Forgejo", URL: tc.apiBase + "/acme/widgets/pulls/12", HeadRef: "feature/a", BaseRef: "main", UpdatedAt: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)},
				{Number: 11, Title: "WIP: Title prefix draft", Draft: true, URL: tc.apiBase + "/acme/widgets/pulls/11", HeadRef: "olivares/b", BaseRef: "main", UpdatedAt: time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)},
				{Number: 10, Title: "Flagged draft", Draft: true, URL: tc.apiBase + "/acme/widgets/pulls/10", HeadRef: "olivares/c", BaseRef: "main"},
				{Number: 9, Title: "[WIP] Bracket draft", Draft: true, URL: tc.apiBase + "/acme/widgets/pulls/9", HeadRef: "olivares/d", BaseRef: "main"},
			}
			if fmt.Sprint(list) != fmt.Sprint(want) {
				t.Fatalf("list = %+v\nwant %+v", list, want)
			}
		})
	}
}

func TestGiteaPullRequestListStopsAtItsPageBound(t *testing.T) {
	var pages atomic.Int32
	d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		n := pages.Add(1)
		w.Header().Set("X-HasMore", "true")
		_, _ = fmt.Fprintf(w, `[{"number":%d,"title":"p","state":"open","head":{"ref":"h"},"base":{"ref":"main"}}]`, n)
	})
	list, more, err := ListOpenPullRequests(context.Background(), giteaFor(t, d), Token{secret: NewSecret(listToken)})
	if err != nil || !more || len(list) != openListPages || pages.Load() != openListPages {
		t.Fatalf("list %d, more %t, pages read %d, err %v; want %d and more", len(list), more, pages.Load(), err, openListPages)
	}
}

// A plain Git remote has no pull requests: the read says so instead of answering none.
func TestPlainGitHasNoPullRequestList(t *testing.T) {
	var host Host = (*PlainGit)(nil)
	if _, _, err := ListOpenPullRequests(context.Background(), host, Token{}); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("err = %v; want ErrNotSupported", err)
	}
}

func TestPullRequestTitleIsBounded(t *testing.T) {
	_, key := testKey(t)
	long := strings.Repeat("ü", maxPullTitle)
	d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"number":1,"title":"`+long+`","state":"open","head":{"ref":"h"},"base":{"ref":"main"}}]`)
	})
	list, _, err := ListOpenPullRequests(context.Background(), githubFor(t, d, key), Token{secret: NewSecret(listToken)})
	if err != nil || len(list) != 1 || len(list[0].Title) > maxPullTitle || !strings.HasSuffix(list[0].Title, "ü") {
		t.Fatalf("title = %d bytes, %v; want at most %d, cut on a character", len(list[0].Title), err, maxPullTitle)
	}
}

// A host that refuses the mint for the rate of requests says so: the capability is
// rate-limited, not refused. GitLab's mint reads the bot user with the same token, so
// it is the first call to meet the limit; GitHub's token exchange has its own
// secondary limit. A plain 403 stays a refused credential.
func TestRateLimitedMintIsRateLimited(t *testing.T) {
	cases := []struct {
		name   string
		kind   string
		status int
		header map[string]string
		want   error
	}{
		{"github too many requests", "github", http.StatusTooManyRequests, nil, ErrRateLimited},
		{"github secondary rate limit", "github", http.StatusForbidden, map[string]string{"Retry-After": "60"}, ErrRateLimited},
		{"github primary rate limit", "github", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, ErrRateLimited},
		{"github forbidden", "github", http.StatusForbidden, nil, ErrCredentialRefused},
		{"gitlab too many requests", "gitlab", http.StatusTooManyRequests, nil, ErrRateLimited},
		{"gitlab unauthorized", "gitlab", http.StatusUnauthorized, nil, ErrCredentialRefused},
		{"gitea too many requests", "gitea", http.StatusTooManyRequests, nil, ErrRateLimited},
		{"gitea secondary rate limit", "gitea", http.StatusForbidden, map[string]string{"Retry-After": "60"}, ErrRateLimited},
		{"gitea unauthorized", "gitea", http.StatusUnauthorized, nil, ErrCredentialRefused},
	}
	_, key := testKey(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `{"message":"glpat-bot gitea-pat-bot"}`)
			})
			var host Host = githubFor(t, d, key)
			switch tc.kind {
			case "gitlab":
				host = gitlabFor(t, d)
			case "gitea":
				host = giteaFor(t, d)
			}
			_, err := host.Mint(context.Background(), EffectObserve)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v; want %v", err, tc.want)
			}
			if tc.want == ErrRateLimited && errors.Is(err, ErrCredentialRefused) {
				t.Fatalf("a rate-limited mint is also a refused credential: %v", err)
			}
			if strings.Contains(err.Error(), "glpat-bot") || strings.Contains(err.Error(), "gitea-pat-bot") {
				t.Fatalf("the error carries the host body: %v", err)
			}
		})
	}
}

// Branch names are bounded like titles, on a character, so one long ref cannot become
// an unbounded row on either host.
func TestPullRequestRefsAreBounded(t *testing.T) {
	const bound = 255
	long := strings.Repeat("ü", bound)
	_, key := testKey(t)
	for _, kind := range []string{"github", "gitlab", "gitea"} {
		t.Run(kind, func(t *testing.T) {
			d := newFake(t, func(w http.ResponseWriter, r *http.Request) {
				if kind == "gitlab" {
					_, _ = io.WriteString(w, `[{"iid":1,"title":"t","state":"opened","source_branch":"`+long+`","target_branch":"`+long+`"}]`)
					return
				}
				_, _ = io.WriteString(w, `[{"number":1,"title":"t","state":"open","head":{"ref":"`+long+`"},"base":{"ref":"`+long+`"}}]`)
			})
			var host Host = githubFor(t, d, key)
			switch kind {
			case "gitlab":
				host = gitlabFor(t, d)
			case "gitea":
				host = giteaFor(t, d)
			}
			list, _, err := ListOpenPullRequests(context.Background(), host, Token{secret: NewSecret(listToken)})
			if err != nil || len(list) != 1 {
				t.Fatalf("list %v, %v", list, err)
			}
			for name, ref := range map[string]string{"head": list[0].HeadRef, "base": list[0].BaseRef} {
				if len(ref) > bound || !strings.HasSuffix(ref, "ü") {
					t.Fatalf("%s ref = %d bytes; want at most %d, cut on a character", name, len(ref), bound)
				}
			}
		})
	}
}
