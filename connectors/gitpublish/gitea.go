// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// GiteaConfig is one approved access-token binding for one repository on a
// Gitea or Forgejo server. Forgejo keeps Gitea's /api/v1 for every call here.
type GiteaConfig struct {
	APIBase      string
	AllowedHosts []string
	Owner, Repo  string
	Token        Secret
}

// Gitea is the write adapter for one repository on a Gitea or Forgejo server.
// It mints nothing: the approved credential is an access token, checked at each
// Mint to answer for a user of the server.
type Gitea struct {
	cfg GiteaConfig
	d   Doer
}

var (
	_ Host              = (*Gitea)(nil)
	_ CommentHost       = (*Gitea)(nil)
	_ PullRequestLister = (*Gitea)(nil)
)

// NewGitea validates the binding and returns the adapter.
func NewGitea(cfg GiteaConfig, d Doer) (*Gitea, error) {
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	if err := ValidateEndpoint(cfg.APIBase, cfg.AllowedHosts); err != nil {
		return nil, err
	}
	if cfg.Owner == "" || cfg.Repo == "" || cfg.Token.IsZero() || d == nil || strings.Contains(cfg.Owner+cfg.Repo, "..") {
		return nil, errors.New("gitpublish: incomplete Gitea binding")
	}
	return &Gitea{cfg: cfg, d: d}, nil
}

func (g *Gitea) headers(t Token) map[string]string {
	return map[string]string{"Authorization": "token " + t.secret.Reveal(), "Accept": "application/json"}
}

func (g *Gitea) repoURL(suffix string) string {
	return g.cfg.APIBase + "/api/v1/repos/" + url.PathEscape(g.cfg.Owner) + "/" + url.PathEscape(g.cfg.Repo) + suffix
}

// Mint checks that the token answers for a user and returns it.
func (g *Gitea) Mint(ctx context.Context, _ Effect) (Token, error) {
	tok := Token{secret: g.cfg.Token}
	c, err := do(ctx, g.d, http.MethodGet, g.cfg.APIBase+"/api/v1/user", g.headers(tok), nil)
	if err != nil {
		he := hostError(0, nil, ErrHostUnavailable)
		return Token{}, &he
	}
	if c.status != http.StatusOK {
		if he := rateLimited(c.status, c.header); he != nil {
			return Token{}, he
		}
		kind := ErrHostUnavailable
		if c.status >= 400 && c.status < 500 {
			kind = ErrCredentialRefused
		}
		he := hostError(c.status, c.header, kind)
		return Token{}, &he
	}
	var u struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal(c.body, &u) != nil || u.ID == 0 {
		he := HostError{Status: c.status, Code: "no_user", RequestID: requestID(c.header), kind: ErrCredentialRefused}
		return Token{}, &he
	}
	return tok, nil
}

// Release is a no-op: the access token is the operator's approved credential.
func (g *Gitea) Release(context.Context, Token) error { return nil }

type giteaBranch struct {
	Commit struct {
		ID string `json:"id"`
	} `json:"commit"`
	Protected bool `json:"protected"`
}

// branch reads one branch; found is false on 404.
func (g *Gitea) branch(ctx context.Context, t Token, name string) (b giteaBranch, found bool, err error) {
	c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/branches/"+escapeRef(name)), g.headers(t), nil)
	switch {
	case err != nil:
		he := hostError(0, nil, ErrHostUnavailable)
		return b, false, &he
	case c.status == http.StatusNotFound:
		return b, false, nil
	case c.status != http.StatusOK:
		he := hostError(c.status, c.header, ErrHostUnavailable)
		return b, false, &he
	}
	if json.Unmarshal(c.body, &b) != nil || b.Commit.ID == "" {
		return b, false, ErrHostUnavailable
	}
	return b, true, nil
}

// Ref reads a branch head.
func (g *Gitea) Ref(ctx context.Context, t Token, branch string) (RefObservation, error) {
	b, found, err := g.branch(ctx, t, branch)
	if err != nil {
		return RefObservation{}, err
	}
	if !found {
		return RefObservation{State: RefNotFoundOrHidden}, nil
	}
	return RefObservation{State: RefPresent, SHA: b.Commit.ID}, nil
}

// Branch reads the repository's default branch and the branch's protection.
func (g *Gitea) Branch(ctx context.Context, t Token, branch string) (BranchInfo, error) {
	c, err := do(ctx, g.d, http.MethodGet, g.repoURL(""), g.headers(t), nil)
	if err != nil || c.status != http.StatusOK {
		he := hostError(c.status, c.header, ErrHostUnavailable)
		return BranchInfo{}, &he
	}
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	if json.Unmarshal(c.body, &r) != nil || r.DefaultBranch == "" {
		return BranchInfo{}, ErrHostUnavailable
	}
	b, found, err := g.branch(ctx, t, branch)
	if err != nil {
		return BranchInfo{}, err
	}
	return BranchInfo{Default: r.DefaultBranch, Exists: found, Protected: found && b.Protected}, nil
}

// CommitTree reads a commit's tree id.
func (g *Gitea) CommitTree(ctx context.Context, t Token, sha string) (string, error) {
	c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/git/commits/"+url.PathEscape(sha)), g.headers(t), nil)
	if err != nil || c.status != http.StatusOK {
		he := hostError(c.status, c.header, ErrHostUnavailable)
		return "", &he
	}
	var out struct {
		Commit struct {
			Tree struct {
				SHA string `json:"sha"`
			} `json:"tree"`
		} `json:"commit"`
	}
	if json.Unmarshal(c.body, &out) != nil || out.Commit.Tree.SHA == "" {
		return "", ErrHostUnavailable
	}
	return out.Commit.Tree.SHA, nil
}

type giteaPull struct {
	Number         int       `json:"number"`
	State          string    `json:"state"`
	Merged         bool      `json:"merged"`
	MergeCommitSHA string    `json:"merge_commit_sha"`
	CreatedAt      time.Time `json:"created_at"`
	Head           struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func (p giteaPull) change() Change {
	return Change{Number: p.Number, Open: p.State == "open", Merged: p.Merged, HeadRef: p.Head.Ref, HeadSHA: p.Head.SHA, BaseRef: p.Base.Ref, MergeCommitSHA: p.MergeCommitSHA, CreatedAt: p.CreatedAt}
}

// giteaPageSize is the page the list calls ask for. A server caps it at its own
// maximum (MAX_RESPONSE_ITEMS, 50 by default), so a shorter page is not the last:
// only an empty page ends a list.
const giteaPageSize = 50

// fromRepository is whether the pull request's head branch is in the bound
// repository: a fork's pull request can carry a branch of the same name.
func (g *Gitea) fromRepository(p giteaPull) bool {
	return p.Head.Repo != nil && strings.EqualFold(p.Head.Repo.FullName, g.cfg.Owner+"/"+g.cfg.Repo)
}

// OpenChanges lists open pull requests for head into base, all pages. The list
// does not filter by branch, so every open one is read and matched here, on the
// head's repository as well as both branches.
func (g *Gitea) OpenChanges(ctx context.Context, t Token, head, base string) ([]Change, error) {
	var out []Change
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, ErrLookupIncomplete
		}
		q := url.Values{"state": {"open"}, "page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(giteaPageSize)}}
		c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/pulls?"+q.Encode()), g.headers(t), nil)
		if err != nil || c.status != http.StatusOK {
			he := hostError(c.status, c.header, ErrLookupIncomplete)
			return nil, &he
		}
		var pulls []giteaPull
		if json.Unmarshal(c.body, &pulls) != nil {
			return nil, ErrLookupIncomplete
		}
		for _, p := range pulls {
			if p.Head.Ref == head && p.Base.Ref == base && g.fromRepository(p) {
				out = append(out, p.change())
			}
		}
		if len(pulls) == 0 {
			return out, nil
		}
	}
}

// GetChange reads one pull request.
func (g *Gitea) GetChange(ctx context.Context, t Token, number int) (Change, error) {
	c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/pulls/"+strconv.Itoa(number)), g.headers(t), nil)
	if err != nil || c.status != http.StatusOK {
		he := hostError(c.status, c.header, ErrHostUnavailable)
		return Change{}, &he
	}
	var p giteaPull
	if json.Unmarshal(c.body, &p) != nil || p.Number == 0 {
		return Change{}, ErrHostUnavailable
	}
	return p.change(), nil
}

// CreateChange opens a pull request. The host binds branches, not SHAs; a draft
// carries the "WIP:" title prefix both servers read as work in progress.
func (g *Gitea) CreateChange(ctx context.Context, t Token, spec ChangeSpec) (Change, Result) {
	title := spec.Title
	if spec.Draft {
		title = "WIP: " + title
	}
	body := map[string]any{"head": spec.Head, "base": spec.Base, "title": title, "body": spec.Body}
	c, err := do(ctx, g.d, http.MethodPost, g.repoURL("/pulls"), g.headers(t), body)
	if err != nil {
		return Change{}, Result{Class: Ambiguous, Reason: "transport", Host: hostError(c.status, c.header, nil)}
	}
	res := classifyWrite(c.status, c.header, http.StatusCreated, map[int]string{
		http.StatusConflict: "pull_request_exists", http.StatusUnprocessableEntity: "validation_failed", http.StatusBadRequest: "validation_failed",
	})
	if res.Class != Applied {
		return Change{}, res
	}
	var p giteaPull
	if json.Unmarshal(c.body, &p) != nil || p.Number == 0 {
		return Change{}, Result{Class: Ambiguous, Reason: "malformed_response", Host: res.Host}
	}
	return p.change(), res
}

// MergeChange merges a pull request with sha as the required head. The merge
// answers with no body, so the merge commit is read back from the pull request.
func (g *Gitea) MergeChange(ctx context.Context, t Token, number int, sha, method string) (MergeOutcome, Result) {
	if method != "merge" && method != "squash" && method != "rebase" {
		return MergeOutcome{}, Result{Class: Rejected, Reason: "unsupported_method"}
	}
	body := map[string]any{"Do": method, "head_commit_id": sha}
	c, err := do(ctx, g.d, http.MethodPost, g.repoURL("/pulls/"+strconv.Itoa(number)+"/merge"), g.headers(t), body)
	if err != nil {
		return MergeOutcome{}, Result{Class: Ambiguous, Reason: "transport", Host: hostError(c.status, c.header, nil)}
	}
	res := classifyWrite(c.status, c.header, http.StatusOK, map[int]string{
		http.StatusConflict: "head_mismatch", http.StatusMethodNotAllowed: "not_mergeable", http.StatusUnprocessableEntity: "validation_failed",
	})
	if res.Class != Applied {
		return MergeOutcome{}, res
	}
	p, err := g.GetChange(ctx, t, number)
	if err != nil || !p.Merged || p.MergeCommitSHA == "" {
		return MergeOutcome{}, Result{Class: Ambiguous, Reason: "malformed_response", Host: res.Host}
	}
	return MergeOutcome{Merged: true, MergeCommitSHA: p.MergeCommitSHA}, res
}

type giteaComment struct {
	ID        int64     `json:"id"`
	HTMLURL   string    `json:"html_url"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

func (c giteaComment) comment() Comment {
	return Comment{ID: strconv.FormatInt(c.ID, 10), URL: c.HTMLURL, Body: c.Body, CreatedAt: c.CreatedAt}
}

// CreateComment adds one comment to an issue or pull request.
func (g *Gitea) CreateComment(ctx context.Context, t Token, spec CommentSpec) (Comment, Result) {
	c, err := do(ctx, g.d, http.MethodPost, g.repoURL("/issues/"+strconv.Itoa(spec.Number)+"/comments"), g.headers(t), map[string]string{"body": spec.Body})
	if err != nil {
		return Comment{}, Result{Class: Ambiguous, Reason: "transport", Host: hostError(c.status, c.header, nil)}
	}
	res := classifyWrite(c.status, c.header, http.StatusCreated, map[int]string{http.StatusUnprocessableEntity: "validation_failed", http.StatusBadRequest: "validation_failed"})
	if res.Class != Applied {
		return Comment{}, res
	}
	var out giteaComment
	if json.Unmarshal(c.body, &out) != nil || out.ID == 0 {
		return Comment{}, Result{Class: Ambiguous, Reason: "malformed_response", Host: res.Host}
	}
	return out.comment(), res
}

// ListComments lists every comment on an issue, up to the shared page bound. The
// issue's comment list may ignore page and limit and answer the whole list every
// time, or page it at the server's cap; either way the list ends at the first page
// that brings no comment not already read.
func (g *Gitea) ListComments(ctx context.Context, t Token, number int) ([]Comment, error) {
	var out []Comment
	seen := map[int64]bool{}
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, ErrLookupIncomplete
		}
		q := url.Values{"page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(giteaPageSize)}}
		c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/issues/"+strconv.Itoa(number)+"/comments?"+q.Encode()), g.headers(t), nil)
		if err != nil || c.status != http.StatusOK {
			he := hostError(c.status, c.header, ErrLookupIncomplete)
			return nil, &he
		}
		var comments []giteaComment
		if json.Unmarshal(c.body, &comments) != nil {
			return nil, ErrLookupIncomplete
		}
		fresh := 0
		for _, comment := range comments {
			if comment.ID == 0 {
				return nil, ErrLookupIncomplete
			}
			if !seen[comment.ID] {
				seen[comment.ID] = true
				out = append(out, comment.comment())
				fresh++
			}
		}
		if fresh == 0 {
			return out, nil
		}
	}
}

// PushTarget returns the git URL of the repository on the binding's server. Both
// servers take an access token as the user name of git's basic authorization.
func (g *Gitea) PushTarget(t Token) (string, string, Secret) {
	basic := base64.StdEncoding.EncodeToString([]byte(t.secret.Reveal() + ":x-oauth-basic"))
	return g.cfg.APIBase + "/" + g.cfg.Owner + "/" + g.cfg.Repo + ".git", "https", NewSecret("Authorization: Basic " + basic)
}
