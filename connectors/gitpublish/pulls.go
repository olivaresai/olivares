// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// openListPages bounds the pages of 100 a list of open pull requests reads, newest
// update first; past it the list says the host has more.
const openListPages = 3

// maxPullTitle bounds a listed title, so one long title cannot become an unbounded row.
const maxPullTitle = 512

// maxPullRef bounds a listed branch name the same way.
const maxPullRef = 255

// PullRequest is one open pull request (GitHub, Forgejo or Gitea) or merge request
// (GitLab) as the host lists it. URL is its page, built from the binding and never
// taken from the host's answer.
type PullRequest struct {
	Number           int
	Title            string
	Draft            bool
	URL              string
	HeadRef, BaseRef string
	UpdatedAt        time.Time
}

// PullRequestLister is the additive list of every open pull request of the bound
// repository. Host implementations that predate it remain valid Host values.
type PullRequestLister interface {
	ListOpenPullRequests(ctx context.Context, t Token) (list []PullRequest, more bool, err error)
}

// ListOpenPullRequests lists through a host that offers the list. A host without
// one answers ErrNotSupported. A failure is ErrCredentialRefused, ErrRateLimited or
// ErrHostUnavailable, never a partial or empty list.
func ListOpenPullRequests(ctx context.Context, host Host, t Token) ([]PullRequest, bool, error) {
	h, ok := host.(PullRequestLister)
	if !ok {
		return nil, false, ErrNotSupported
	}
	return h.ListOpenPullRequests(ctx, t)
}

// rateLimited answers ErrRateLimited when the host refused the call for the rate of
// requests: 429, or a 403 that says the limit ran out or when to retry. Otherwise nil.
// Both mints and the list read classify with it, so a limit is never a refused
// credential.
func rateLimited(status int, h http.Header) *HostError {
	limited := status == http.StatusTooManyRequests ||
		status == http.StatusForbidden && (h.Get("X-RateLimit-Remaining") == "0" || h.Get("Retry-After") != "")
	if !limited {
		return nil
	}
	he := hostError(status, h, ErrRateLimited)
	he.Code = "rate_limited"
	return &he
}

// listFailure classifies a list read the host did not answer with 200. A rate limit
// is its own error; a refusal of the credential, or a repository it cannot see, is
// ErrCredentialRefused; anything else, transport included, ErrHostUnavailable.
func listFailure(status int, h http.Header) error {
	if he := rateLimited(status, h); he != nil {
		return he
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		he := hostError(status, h, ErrCredentialRefused)
		return &he
	}
	he := hostError(status, h, ErrHostUnavailable)
	return &he
}

type ghOpenPull struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Draft     bool      `json:"draft"`
	UpdatedAt time.Time `json:"updated_at"`
	Head      struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// ListOpenPullRequests lists every open pull request of the repository, newest
// update first, up to openListPages pages.
func (g *GitHub) ListOpenPullRequests(ctx context.Context, t Token) ([]PullRequest, bool, error) {
	q := url.Values{"state": {"open"}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {"100"}}
	next := g.repoURL("/pulls?" + q.Encode())
	web := githubWebBase(g.cfg.APIBase) + "/" + url.PathEscape(g.cfg.Owner) + "/" + url.PathEscape(g.cfg.Repo) + "/pull/"
	var out []PullRequest
	for page := 0; next != ""; page++ {
		if page == openListPages {
			return out, true, nil
		}
		if !sameOrigin(g.cfg.APIBase, next) {
			return nil, false, ErrHostUnavailable
		}
		c, err := do(ctx, g.d, http.MethodGet, next, g.headers(t.secret.Reveal()), nil)
		if err != nil {
			he := hostError(c.status, c.header, ErrHostUnavailable)
			return nil, false, &he
		}
		if c.status != http.StatusOK {
			return nil, false, listFailure(c.status, c.header)
		}
		var pulls []ghOpenPull
		if json.Unmarshal(c.body, &pulls) != nil {
			return nil, false, ErrHostUnavailable
		}
		for _, p := range pulls {
			if p.Number < 1 {
				return nil, false, ErrHostUnavailable
			}
			n := strconv.Itoa(p.Number)
			out = append(out, PullRequest{Number: p.Number, Title: cutOnRune(p.Title, maxPullTitle), Draft: p.Draft, URL: web + n,
				HeadRef: cutOnRune(p.Head.Ref, maxPullRef), BaseRef: cutOnRune(p.Base.Ref, maxPullRef), UpdatedAt: p.UpdatedAt})
		}
		next = nextLink(c.header)
	}
	return out, false, nil
}

type glOpenMR struct {
	IID            int       `json:"iid"`
	Title          string    `json:"title"`
	Draft          bool      `json:"draft"`
	WorkInProgress bool      `json:"work_in_progress"`
	UpdatedAt      time.Time `json:"updated_at"`
	SourceBranch   string    `json:"source_branch"`
	TargetBranch   string    `json:"target_branch"`
}

// ListOpenPullRequests lists every opened merge request of the project, newest
// update first, up to openListPages pages.
func (g *GitLab) ListOpenPullRequests(ctx context.Context, t Token) ([]PullRequest, bool, error) {
	web := g.cfg.APIBase + "/" + g.cfg.ProjectPath + "/-/merge_requests/"
	var out []PullRequest
	page := "1"
	for n := 0; page != ""; n++ {
		if n == openListPages {
			return out, true, nil
		}
		q := url.Values{"state": {"opened"}, "order_by": {"updated_at"}, "sort": {"desc"}, "per_page": {"100"}, "page": {page}}
		c, err := do(ctx, g.d, http.MethodGet, g.projectURL("/merge_requests?"+q.Encode()), g.headers(t), nil)
		if err != nil {
			he := hostError(c.status, c.header, ErrHostUnavailable)
			return nil, false, &he
		}
		if c.status != http.StatusOK {
			return nil, false, listFailure(c.status, c.header)
		}
		var mrs []glOpenMR
		if json.Unmarshal(c.body, &mrs) != nil {
			return nil, false, ErrHostUnavailable
		}
		for _, m := range mrs {
			if m.IID < 1 {
				return nil, false, ErrHostUnavailable
			}
			out = append(out, PullRequest{Number: m.IID, Title: cutOnRune(m.Title, maxPullTitle), Draft: m.Draft || m.WorkInProgress,
				URL: web + strconv.Itoa(m.IID), HeadRef: cutOnRune(m.SourceBranch, maxPullRef), BaseRef: cutOnRune(m.TargetBranch, maxPullRef),
				UpdatedAt: m.UpdatedAt})
		}
		page = c.header.Get("X-Next-Page")
		if _, err := strconv.Atoi(page); page != "" && err != nil {
			return nil, false, ErrHostUnavailable
		}
	}
	return out, false, nil
}

type giteaOpenPull struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Draft     bool      `json:"draft"`
	WIP       bool      `json:"wip"`
	UpdatedAt time.Time `json:"updated_at"`
	Head      struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func giteaPullDraft(draft, wip bool, title string) bool {
	if draft || wip {
		return true
	}
	upper := strings.ToUpper(strings.TrimSpace(title))
	return strings.HasPrefix(upper, "WIP:") || strings.HasPrefix(upper, "[WIP]")
}

func giteaHasMore(h http.Header, got int) (known, more bool) {
	if hm := strings.TrimSpace(h.Get("X-HasMore")); hm != "" {
		if b, err := strconv.ParseBool(hm); err == nil {
			return true, b
		}
	}
	if tc := strings.TrimSpace(h.Get("X-Total-Count")); tc != "" {
		if total, err := strconv.Atoi(tc); err == nil && total >= 0 {
			return true, got < total
		}
	}
	if strings.TrimSpace(h.Get("Link")) != "" {
		return true, nextLink(h) != ""
	}
	return false, false
}

// ListOpenPullRequests lists every open pull request of the repository on a Gitea
// or Forgejo server, newest update first, up to openListPages pages.
func (g *Gitea) ListOpenPullRequests(ctx context.Context, t Token) ([]PullRequest, bool, error) {
	web := strings.TrimRight(g.cfg.APIBase, "/") + "/" + url.PathEscape(g.cfg.Owner) + "/" + url.PathEscape(g.cfg.Repo) + "/pulls/"
	var out []PullRequest
	seen := map[int]bool{}
	for page := 1; page <= openListPages; page++ {
		q := url.Values{
			"state": {"open"},
			"sort":  {"recentupdate"},
			"limit": {strconv.Itoa(giteaPageSize)},
			"page":  {strconv.Itoa(page)},
		}
		c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/pulls?"+q.Encode()), g.headers(t), nil)
		if err != nil {
			he := hostError(c.status, c.header, ErrHostUnavailable)
			return nil, false, &he
		}
		if c.status != http.StatusOK {
			return nil, false, listFailure(c.status, c.header)
		}
		var pulls []giteaOpenPull
		if json.Unmarshal(c.body, &pulls) != nil {
			return nil, false, ErrHostUnavailable
		}
		fresh := 0
		for _, p := range pulls {
			if p.Number < 1 {
				return nil, false, ErrHostUnavailable
			}
			if seen[p.Number] {
				continue
			}
			seen[p.Number] = true
			fresh++
			out = append(out, PullRequest{
				Number:    p.Number,
				Title:     cutOnRune(p.Title, maxPullTitle),
				Draft:     giteaPullDraft(p.Draft, p.WIP, p.Title),
				URL:       web + strconv.Itoa(p.Number),
				HeadRef:   cutOnRune(p.Head.Ref, maxPullRef),
				BaseRef:   cutOnRune(p.Base.Ref, maxPullRef),
				UpdatedAt: p.UpdatedAt,
			})
		}
		if fresh == 0 {
			return out, false, nil
		}
		if known, more := giteaHasMore(c.header, len(out)); known {
			if !more {
				return out, false, nil
			}
			if page == openListPages {
				return out, true, nil
			}
			continue
		}
		if page == openListPages {
			return out, true, nil
		}
	}
	return out, false, nil
}
