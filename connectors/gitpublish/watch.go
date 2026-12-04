// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxWatchReviews     = 100
	maxWatchCheckRuns   = 100
	maxWatchExcerptLen  = 512
	maxWatchAuthorLen   = 128
	maxWatchCheckName   = 128
	machineCommentToken = "<!-- olivares-gitpublish:"
)

// ChecksState summarizes CI checks and commit statuses on a pull request's head commit.
const (
	ChecksUnknown = "unknown"
	ChecksPending = "pending"
	ChecksPassed  = "passed"
	ChecksFailed  = "failed"
)

// PullRequestReview is one bounded review observation on a pull request.
type PullRequestReview struct {
	ID          string    `json:"id"`
	Author      string    `json:"author,omitempty"`
	State       string    `json:"state"`
	BodyExcerpt string    `json:"body_excerpt,omitempty"`
	SubmittedAt time.Time `json:"submitted_at"`
}

// PullRequestComment is one bounded comment observation on a pull request.
type PullRequestComment struct {
	ID          string    `json:"id"`
	Author      string    `json:"author,omitempty"`
	BodyExcerpt string    `json:"body_excerpt,omitempty"`
	URL         string    `json:"url,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// PullRequestObservation is the bounded state of one pull request on the forge,
// read through an ephemeral read-only capability without exposing credentials.
type PullRequestObservation struct {
	Number         int
	Title          string
	URL            string
	State          string // "open", "closed", "merged"
	Draft          bool
	HeadRef        string
	HeadSHA        string
	BaseRef        string
	Conflict       bool
	MergeableKnown bool
	ChecksState    string
	FailedChecks   []string
	Reviews        []PullRequestReview
	Comments       []PullRequestComment
}

// PullRequestWatchHost is the additive forge observation surface for watched pull requests.
// Host implementations that predate it fall back to GetChange and ListComments.
type PullRequestWatchHost interface {
	ObservePullRequest(ctx context.Context, t Token, number int) (PullRequestObservation, error)
}

// ObservePullRequest reads the pull request's current state, checks, reviews, comments
// and merge-conflict posture. Hosts without PullRequestWatchHost fall back to GetChange
// and ListComments so test doubles and minimal adapters still work cleanly.
func ObservePullRequest(ctx context.Context, host Host, t Token, number int) (PullRequestObservation, error) {
	if number < 1 {
		return PullRequestObservation{}, ErrItemNotFound
	}
	if wh, ok := host.(PullRequestWatchHost); ok {
		return wh.ObservePullRequest(ctx, t, number)
	}
	ch, err := host.GetChange(ctx, t, number)
	if err != nil {
		return PullRequestObservation{}, err
	}
	state := "closed"
	switch {
	case ch.Merged:
		state = "merged"
	case ch.Open:
		state = "open"
	}
	obs := PullRequestObservation{
		Number:      ch.Number,
		State:       state,
		HeadRef:     cutOnRune(ch.HeadRef, maxPullRef),
		HeadSHA:     ch.HeadSHA,
		BaseRef:     cutOnRune(ch.BaseRef, maxPullRef),
		ChecksState: ChecksUnknown,
	}
	if comments, cerr := ListComments(ctx, host, t, number); cerr == nil {
		for _, c := range comments {
			if strings.Contains(c.Body, machineCommentToken) {
				continue
			}
			obs.Comments = append(obs.Comments, PullRequestComment{
				ID:          cutOnRune(c.ID, 64),
				BodyExcerpt: sanitizeExcerpt(c.Body),
				URL:         c.URL,
				CreatedAt:   c.CreatedAt,
			})
		}
	}
	return obs, nil
}

func sanitizeExcerpt(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ")
	return cutOnRune(s, maxWatchExcerptLen)
}

func classifyChecks(total, pending, failed int, failedNames []string) (string, []string) {
	slices.Sort(failedNames)
	failedNames = slices.Compact(failedNames)
	switch {
	case failed > 0:
		return ChecksFailed, failedNames
	case pending > 0:
		return ChecksPending, nil
	case total > 0:
		return ChecksPassed, nil
	default:
		return ChecksUnknown, nil
	}
}

// --- GitHub --------------------------------------------------------------------

type ghWatchPull struct {
	Number         int    `json:"number"`
	Title          string `json:"title"`
	State          string `json:"state"`
	Draft          bool   `json:"draft"`
	Merged         bool   `json:"merged"`
	Mergeable      *bool  `json:"mergeable"`
	MergeableState string `json:"mergeable_state"`
	Head           struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// ObservePullRequest implements PullRequestWatchHost for GitHub and GitHub Enterprise Server.
func (g *GitHub) ObservePullRequest(ctx context.Context, t Token, number int) (PullRequestObservation, error) {
	bearer := t.secret.Reveal()
	c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/pulls/"+strconv.Itoa(number)), g.headers(bearer), nil)
	if err != nil {
		he := hostError(0, nil, ErrHostUnavailable)
		return PullRequestObservation{}, &he
	}
	if c.status == http.StatusNotFound {
		he := hostError(c.status, c.header, ErrItemNotFound)
		return PullRequestObservation{}, &he
	}
	if c.status != http.StatusOK {
		return PullRequestObservation{}, listFailure(c.status, c.header)
	}
	var p ghWatchPull
	if json.Unmarshal(c.body, &p) != nil || p.Number != number {
		return PullRequestObservation{}, ErrHostUnavailable
	}
	state := "closed"
	switch {
	case p.Merged:
		state = "merged"
	case p.State == "open":
		state = "open"
	}
	web := githubWebBase(g.cfg.APIBase) + "/" + url.PathEscape(g.cfg.Owner) + "/" + url.PathEscape(g.cfg.Repo) + "/pull/" + strconv.Itoa(number)
	obs := PullRequestObservation{
		Number:      p.Number,
		Title:       cutOnRune(p.Title, maxPullTitle),
		URL:         web,
		State:       state,
		Draft:       p.Draft,
		HeadRef:     cutOnRune(p.Head.Ref, maxPullRef),
		HeadSHA:     p.Head.SHA,
		BaseRef:     cutOnRune(p.Base.Ref, maxPullRef),
		ChecksState: ChecksUnknown,
	}
	if p.Mergeable != nil {
		obs.MergeableKnown = true
		obs.Conflict = !*p.Mergeable || strings.EqualFold(p.MergeableState, "dirty")
	} else if strings.EqualFold(p.MergeableState, "dirty") {
		obs.MergeableKnown = true
		obs.Conflict = true
	}

	if obs.HeadSHA != "" && state == "open" {
		obs.ChecksState, obs.FailedChecks = g.observeChecks(ctx, bearer, obs.HeadSHA)
	}
	obs.Reviews = g.observeReviews(ctx, bearer, number)
	obs.Comments = g.observeComments(ctx, bearer, number)
	return obs, nil
}

func (g *GitHub) observeChecks(ctx context.Context, bearer, sha string) (string, []string) {
	var total, pending, failed int
	var failedNames []string

	// 1. GitHub Actions / Check Runs (graceful if installation lacks checks:read).
	if c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/commits/"+url.PathEscape(sha)+"/check-runs?per_page="+strconv.Itoa(maxWatchCheckRuns)), g.headers(bearer), nil); err == nil && c.status == http.StatusOK {
		var body struct {
			CheckRuns []struct {
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		if json.Unmarshal(c.body, &body) == nil {
			for _, cr := range body.CheckRuns {
				total++
				if cr.Status != "completed" {
					pending++
					continue
				}
				switch cr.Conclusion {
				case "success", "neutral", "skipped":
				default:
					failed++
					if name := cutOnRune(strings.TrimSpace(cr.Name), maxWatchCheckName); name != "" {
						failedNames = append(failedNames, name)
					}
				}
			}
		}
	}

	// 2. Combined Commit Statuses (legacy & external CI runners).
	if c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/commits/"+url.PathEscape(sha)+"/status?per_page="+strconv.Itoa(maxWatchCheckRuns)), g.headers(bearer), nil); err == nil && c.status == http.StatusOK {
		var body struct {
			Statuses []struct {
				Context string `json:"context"`
				State   string `json:"state"`
			} `json:"statuses"`
		}
		if json.Unmarshal(c.body, &body) == nil {
			for _, st := range body.Statuses {
				total++
				switch st.State {
				case "success":
				case "pending":
					pending++
				default:
					failed++
					if name := cutOnRune(strings.TrimSpace(st.Context), maxWatchCheckName); name != "" {
						failedNames = append(failedNames, name)
					}
				}
			}
		}
	}
	return classifyChecks(total, pending, failed, failedNames)
}

func (g *GitHub) observeReviews(ctx context.Context, bearer string, number int) []PullRequestReview {
	c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/pulls/"+strconv.Itoa(number)+"/reviews?per_page="+strconv.Itoa(maxWatchReviews)), g.headers(bearer), nil)
	if err != nil || c.status != http.StatusOK {
		return nil
	}
	var rows []struct {
		ID          int64     `json:"id"`
		State       string    `json:"state"`
		Body        string    `json:"body"`
		SubmittedAt time.Time `json:"submitted_at"`
		User        struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if json.Unmarshal(c.body, &rows) != nil {
		return nil
	}
	var out []PullRequestReview
	for _, r := range rows {
		if r.ID == 0 || strings.EqualFold(r.State, "PENDING") {
			continue
		}
		out = append(out, PullRequestReview{
			ID:          strconv.FormatInt(r.ID, 10),
			Author:      cutOnRune(strings.TrimSpace(r.User.Login), maxWatchAuthorLen),
			State:       strings.ToUpper(strings.TrimSpace(r.State)),
			BodyExcerpt: sanitizeExcerpt(r.Body),
			SubmittedAt: r.SubmittedAt,
		})
	}
	return out
}

func (g *GitHub) observeComments(ctx context.Context, bearer string, number int) []PullRequestComment {
	var out []PullRequestComment
	for _, endpoint := range []struct {
		path   string
		prefix string
	}{
		{"/issues/" + strconv.Itoa(number) + "/comments?per_page=100", "ic:"},
		{"/pulls/" + strconv.Itoa(number) + "/comments?per_page=100", "rc:"},
	} {
		c, err := do(ctx, g.d, http.MethodGet, g.repoURL(endpoint.path), g.headers(bearer), nil)
		if err != nil || c.status != http.StatusOK {
			continue
		}
		var rows []struct {
			ID        int64     `json:"id"`
			Body      string    `json:"body"`
			HTMLURL   string    `json:"html_url"`
			CreatedAt time.Time `json:"created_at"`
			User      struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if json.Unmarshal(c.body, &rows) != nil {
			continue
		}
		for _, row := range rows {
			if row.ID == 0 || strings.Contains(row.Body, machineCommentToken) {
				continue
			}
			out = append(out, PullRequestComment{
				ID:          endpoint.prefix + strconv.FormatInt(row.ID, 10),
				Author:      cutOnRune(strings.TrimSpace(row.User.Login), maxWatchAuthorLen),
				BodyExcerpt: sanitizeExcerpt(row.Body),
				CreatedAt:   row.CreatedAt,
			})
		}
	}
	return out
}

// --- GitLab --------------------------------------------------------------------

type glWatchMR struct {
	IID                 int    `json:"iid"`
	Title               string `json:"title"`
	State               string `json:"state"`
	Draft               bool   `json:"draft"`
	WorkInProgress      bool   `json:"work_in_progress"`
	SourceBranch        string `json:"source_branch"`
	TargetBranch        string `json:"target_branch"`
	SHA                 string `json:"sha"`
	HasConflicts        *bool  `json:"has_conflicts"`
	DetailedMergeStatus string `json:"detailed_merge_status"`
	HeadPipeline        *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
}

// ObservePullRequest implements PullRequestWatchHost for GitLab.
func (g *GitLab) ObservePullRequest(ctx context.Context, t Token, number int) (PullRequestObservation, error) {
	c, err := do(ctx, g.d, http.MethodGet, g.projectURL("/merge_requests/"+strconv.Itoa(number)), g.headers(t), nil)
	if err != nil {
		he := hostError(0, nil, ErrHostUnavailable)
		return PullRequestObservation{}, &he
	}
	if c.status == http.StatusNotFound {
		he := hostError(c.status, c.header, ErrItemNotFound)
		return PullRequestObservation{}, &he
	}
	if c.status != http.StatusOK {
		return PullRequestObservation{}, listFailure(c.status, c.header)
	}
	var m glWatchMR
	if json.Unmarshal(c.body, &m) != nil || m.IID != number {
		return PullRequestObservation{}, ErrHostUnavailable
	}
	state := "closed"
	switch m.State {
	case "merged":
		state = "merged"
	case "opened":
		state = "open"
	}
	obs := PullRequestObservation{
		Number:      m.IID,
		Title:       cutOnRune(m.Title, maxPullTitle),
		URL:         g.cfg.APIBase + "/" + g.cfg.ProjectPath + "/-/merge_requests/" + strconv.Itoa(number),
		State:       state,
		Draft:       m.Draft || m.WorkInProgress,
		HeadRef:     cutOnRune(m.SourceBranch, maxPullRef),
		HeadSHA:     m.SHA,
		BaseRef:     cutOnRune(m.TargetBranch, maxPullRef),
		ChecksState: ChecksUnknown,
	}
	if m.HasConflicts != nil {
		obs.MergeableKnown = true
		obs.Conflict = *m.HasConflicts
	}
	if strings.EqualFold(m.DetailedMergeStatus, "conflict") {
		obs.MergeableKnown = true
		obs.Conflict = true
	}

	if state == "open" {
		obs.ChecksState, obs.FailedChecks = g.observeGitLabChecks(ctx, t, obs.HeadSHA, m.HeadPipeline)
	}
	obs.Comments = g.observeGitLabNotes(ctx, t, number)
	return obs, nil
}

func (g *GitLab) observeGitLabChecks(ctx context.Context, t Token, sha string, headPipeline *struct {
	Status string `json:"status"`
}) (string, []string) {
	var total, pending, failed int
	var failedNames []string
	if sha != "" {
		if c, err := do(ctx, g.d, http.MethodGet, g.projectURL("/repository/commits/"+url.PathEscape(sha)+"/statuses?per_page=100"), g.headers(t), nil); err == nil && c.status == http.StatusOK {
			var statuses []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			}
			if json.Unmarshal(c.body, &statuses) == nil {
				for _, st := range statuses {
					total++
					switch st.Status {
					case "success", "skipped":
					case "pending", "running", "created", "waiting_for_resource", "preparing", "scheduled":
						pending++
					default:
						failed++
						if name := cutOnRune(strings.TrimSpace(st.Name), maxWatchCheckName); name != "" {
							failedNames = append(failedNames, name)
						}
					}
				}
			}
		}
	}
	if total == 0 && headPipeline != nil && headPipeline.Status != "" {
		total = 1
		switch headPipeline.Status {
		case "success", "skipped":
		case "pending", "running", "created", "waiting_for_resource", "preparing", "scheduled":
			pending = 1
		default:
			failed = 1
			failedNames = append(failedNames, "pipeline")
		}
	}
	return classifyChecks(total, pending, failed, failedNames)
}

func (g *GitLab) observeGitLabNotes(ctx context.Context, t Token, number int) []PullRequestComment {
	c, err := do(ctx, g.d, http.MethodGet, g.projectURL("/merge_requests/"+strconv.Itoa(number)+"/notes?per_page=100"), g.headers(t), nil)
	if err != nil || c.status != http.StatusOK {
		return nil
	}
	var notes []struct {
		ID        int64     `json:"id"`
		Body      string    `json:"body"`
		System    bool      `json:"system"`
		CreatedAt time.Time `json:"created_at"`
		Author    struct {
			Username string `json:"username"`
		} `json:"author"`
	}
	if json.Unmarshal(c.body, &notes) != nil {
		return nil
	}
	var out []PullRequestComment
	for _, n := range notes {
		if n.ID == 0 || n.System || strings.Contains(n.Body, machineCommentToken) {
			continue
		}
		out = append(out, PullRequestComment{
			ID:          strconv.FormatInt(n.ID, 10),
			Author:      cutOnRune(strings.TrimSpace(n.Author.Username), maxWatchAuthorLen),
			BodyExcerpt: sanitizeExcerpt(n.Body),
			CreatedAt:   n.CreatedAt,
		})
	}
	return out
}

// --- Gitea / Forgejo -----------------------------------------------------------

type giteaWatchPull struct {
	Number    int    `json:"number"`
	HTMLURL   string `json:"html_url"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Merged    bool   `json:"merged"`
	Mergeable *bool  `json:"mergeable"`
	Head      struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// ObservePullRequest implements PullRequestWatchHost for Gitea and Forgejo.
func (g *Gitea) ObservePullRequest(ctx context.Context, t Token, number int) (PullRequestObservation, error) {
	c, err := do(ctx, g.d, http.MethodGet, g.repoURL("/pulls/"+strconv.Itoa(number)), g.headers(t), nil)
	if err != nil {
		he := hostError(0, nil, ErrHostUnavailable)
		return PullRequestObservation{}, &he
	}
	if c.status == http.StatusNotFound {
		he := hostError(c.status, c.header, ErrItemNotFound)
		return PullRequestObservation{}, &he
	}
	if c.status != http.StatusOK {
		return PullRequestObservation{}, listFailure(c.status, c.header)
	}
	var p giteaWatchPull
	if json.Unmarshal(c.body, &p) != nil || p.Number != number {
		return PullRequestObservation{}, ErrHostUnavailable
	}
	state := "closed"
	switch {
	case p.Merged:
		state = "merged"
	case p.State == "open":
		state = "open"
	}
	prURL := p.HTMLURL
	if prURL == "" {
		prURL = g.cfg.APIBase + "/" + url.PathEscape(g.cfg.Owner) + "/" + url.PathEscape(g.cfg.Repo) + "/pulls/" + strconv.Itoa(number)
	}
	obs := PullRequestObservation{
		Number:      p.Number,
		Title:       cutOnRune(p.Title, maxPullTitle),
		URL:         prURL,
		State:       state,
		Draft:       strings.HasPrefix(strings.ToUpper(strings.TrimSpace(p.Title)), "WIP:"),
		HeadRef:     cutOnRune(p.Head.Ref, maxPullRef),
		HeadSHA:     p.Head.SHA,
		BaseRef:     cutOnRune(p.Base.Ref, maxPullRef),
		ChecksState: ChecksUnknown,
	}
	if p.Mergeable != nil {
		obs.MergeableKnown = true
		obs.Conflict = !*p.Mergeable
	}
	if obs.HeadSHA != "" && state == "open" {
		if sc, serr := do(ctx, g.d, http.MethodGet, g.repoURL("/commits/"+url.PathEscape(obs.HeadSHA)+"/status"), g.headers(t), nil); serr == nil && sc.status == http.StatusOK {
			var combined struct {
				Statuses []struct {
					Context string `json:"context"`
					Status  string `json:"status"`
				} `json:"statuses"`
			}
			if json.Unmarshal(sc.body, &combined) == nil {
				var total, pending, failed int
				var failedNames []string
				for _, st := range combined.Statuses {
					total++
					switch st.Status {
					case "success":
					case "pending":
						pending++
					default:
						failed++
						if name := cutOnRune(strings.TrimSpace(st.Context), maxWatchCheckName); name != "" {
							failedNames = append(failedNames, name)
						}
					}
				}
				obs.ChecksState, obs.FailedChecks = classifyChecks(total, pending, failed, failedNames)
			}
		}
	}
	if comments, cerr := g.ListComments(ctx, t, number); cerr == nil {
		for _, cm := range comments {
			if strings.Contains(cm.Body, machineCommentToken) {
				continue
			}
			obs.Comments = append(obs.Comments, PullRequestComment{
				ID:          cm.ID,
				BodyExcerpt: sanitizeExcerpt(cm.Body),
				CreatedAt:   cm.CreatedAt,
			})
		}
	}
	return obs, nil
}
