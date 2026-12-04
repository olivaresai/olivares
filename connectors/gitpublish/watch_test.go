// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

type watchRouteDoer func(*http.Request) (*http.Response, error)

func (f watchRouteDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

func jsonHTTP(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestGitHubObservePullRequestReadsChecksReviewsCommentsAndConflicts(t *testing.T) {
	ctx := context.Background()
	sha := strings.Repeat("a", 40)
	doer := watchRouteDoer(func(r *http.Request) (*http.Response, error) {
		switch r.URL.EscapedPath() {
		case "/repos/acme/widgets":
			return jsonHTTP(http.StatusOK, `{"name":"widgets","permissions":{"push":true}}`), nil
		case "/repos/acme/widgets/pulls/42":
			return jsonHTTP(http.StatusOK, `{
				"number":42,"title":"Add governed PR watch","state":"open","draft":false,
				"merged":false,"mergeable":false,"mergeable_state":"dirty",
				"head":{"ref":"agent/w2b","sha":"`+sha+`"},
				"base":{"ref":"main"}
			}`), nil
		case "/repos/acme/widgets/commits/" + sha + "/check-runs":
			return jsonHTTP(http.StatusOK, `{"check_runs":[
				{"name":"build","status":"completed","conclusion":"success"},
				{"name":"unit-tests","status":"completed","conclusion":"failure"}
			]}`), nil
		case "/repos/acme/widgets/commits/" + sha + "/status":
			return jsonHTTP(http.StatusOK, `{"statuses":[
				{"context":"ci/lint","state":"failure"}
			]}`), nil
		case "/repos/acme/widgets/pulls/42/reviews":
			return jsonHTTP(http.StatusOK, `[
				{"id":101,"state":"CHANGES_REQUESTED","body":"Please fix race\nin worker","submitted_at":"2026-12-01T14:00:00Z","user":{"login":"reviewer1"}},
				{"id":102,"state":"PENDING","body":"draft","user":{"login":"reviewer2"}}
			]`), nil
		case "/repos/acme/widgets/issues/42/comments":
			return jsonHTTP(http.StatusOK, `[
				{"id":201,"body":"<!-- olivares-gitpublish:deadbeef -->\nmachine receipt","created_at":"2026-12-01T14:01:00Z","user":{"login":"bot"}},
				{"id":202,"body":"Looks close!","created_at":"2026-12-01T14:02:00Z","user":{"login":"alice"}}
			]`), nil
		case "/repos/acme/widgets/pulls/42/comments":
			return jsonHTTP(http.StatusOK, `[
				{"id":301,"body":"Inline nit here","created_at":"2026-12-01T14:03:00Z","user":{"login":"bob"}}
			]`), nil
		default:
			return jsonHTTP(http.StatusNotFound, `{}`), nil
		}
	})

	gh, err := NewGitHub(GitHubConfig{
		APIBase:      "https://api.github.com",
		AllowedHosts: []string{"api.github.com"},
		Token:        NewSecret("ghp_secret_never_echoed"),
		Owner:        "acme",
		Repo:         "widgets",
		Now:          time.Now,
	}, doer)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := gh.Mint(ctx, EffectPullRequestObserve)
	if err != nil {
		t.Fatal(err)
	}
	obs, err := ObservePullRequest(ctx, gh, tok, 42)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Number != 42 || obs.State != "open" || obs.HeadSHA != sha || !obs.Conflict || !obs.MergeableKnown {
		t.Fatalf("unexpected PR observation: %+v", obs)
	}
	if obs.ChecksState != ChecksFailed || !reflect.DeepEqual(obs.FailedChecks, []string{"ci/lint", "unit-tests"}) {
		t.Fatalf("checks = %q %v, want failed [ci/lint unit-tests]", obs.ChecksState, obs.FailedChecks)
	}
	if len(obs.Reviews) != 1 || obs.Reviews[0].ID != "101" || obs.Reviews[0].State != "CHANGES_REQUESTED" || obs.Reviews[0].BodyExcerpt != "Please fix race in worker" {
		t.Fatalf("reviews = %+v", obs.Reviews)
	}
	if len(obs.Comments) != 2 || obs.Comments[0].ID != "ic:202" || obs.Comments[1].ID != "rc:301" {
		t.Fatalf("comments = %+v (machine comment must be skipped)", obs.Comments)
	}
}

func TestGitLabObservePullRequestReadsPipelineAndNotes(t *testing.T) {
	ctx := context.Background()
	sha := strings.Repeat("b", 40)
	doer := watchRouteDoer(func(r *http.Request) (*http.Response, error) {
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/acme%2Ftools/merge_requests/7":
			return jsonHTTP(http.StatusOK, `{
				"iid":7,"title":"Fix scheduler","state":"opened","draft":false,
				"source_branch":"feat/sched","target_branch":"main","sha":"`+sha+`",
				"has_conflicts":false,"head_pipeline":{"status":"success"}
			}`), nil
		case "/api/v4/projects/acme%2Ftools/repository/commits/" + sha + "/statuses":
			return jsonHTTP(http.StatusOK, `[]`), nil
		case "/api/v4/projects/acme%2Ftools/merge_requests/7/notes":
			return jsonHTTP(http.StatusOK, `[
				{"id":10,"body":"merged branch","system":true,"author":{"username":"system"}},
				{"id":11,"body":"LGTM from GitLab","system":false,"created_at":"2026-12-01T15:00:00Z","author":{"username":"carol"}}
			]`), nil
		default:
			return jsonHTTP(http.StatusNotFound, `{}`), nil
		}
	})
	gl, err := NewGitLab(GitLabConfig{
		APIBase:      "https://gitlab.com",
		AllowedHosts: []string{"gitlab.com"},
		Token:        NewSecret("glpat-secret"),
		ProjectPath:  "acme/tools",
	}, doer)
	if err != nil {
		t.Fatal(err)
	}
	obs, err := ObservePullRequest(ctx, gl, Token{secret: NewSecret("glpat-secret")}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if obs.ChecksState != ChecksPassed || obs.Conflict || obs.URL != "https://gitlab.com/acme/tools/-/merge_requests/7" {
		t.Fatalf("gitlab observation = %+v", obs)
	}
	if len(obs.Comments) != 1 || obs.Comments[0].Author != "carol" {
		t.Fatalf("gitlab notes = %+v", obs.Comments)
	}
}
