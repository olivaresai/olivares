// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitpublish

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

type doerFuncP45 func(*http.Request) (*http.Response, error)

func (f doerFuncP45) Do(req *http.Request) (*http.Response, error) { return f(req) }

func httpRespP45(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type bareHostP45 struct{ Host }

func TestGetItemAndListOpenPullRequestsUnsupportedHostP45(t *testing.T) {
	t.Parallel()

	var h bareHostP45
	if _, err := GetItem(context.Background(), h, Token{}, 1); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("GetItem unsupported: got %v, want ErrNotSupported", err)
	}
	if _, _, err := ListOpenPullRequests(context.Background(), h, Token{}); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("ListOpenPullRequests unsupported: got %v, want ErrNotSupported", err)
	}
}

func TestCutOnRuneAndDiffErrorP45(t *testing.T) {
	t.Parallel()

	if got := cutOnRune("hello", 10); got != "hello" {
		t.Fatalf("short string = %q, want hello", got)
	}
	// Multi-byte UTF-8 rune (U+00E9 is 2 bytes, "🚀" is 4 bytes) must never be split.
	s := "ab🚀cd"
	got := cutOnRune(s, 4) // byte 4 falls inside the 4-byte emoji (bytes 2..5)
	if !utf8.ValidString(got) || got != "ab" {
		t.Fatalf("cutOnRune(%q, 4) = %q, want ab", s, got)
	}

	sentinelUnknown := errors.New("unknown")
	sentinelForbidden := errors.New("forbidden")
	other := errors.New("rate limit")

	if err := diffError(sentinelUnknown, sentinelUnknown, sentinelForbidden); !errors.Is(err, ErrDiffUnknownRef) {
		t.Fatalf("diffError unknown = %v, want ErrDiffUnknownRef", err)
	}
	if err := diffError(sentinelForbidden, sentinelUnknown, sentinelForbidden); !errors.Is(err, ErrDiffForbidden) {
		t.Fatalf("diffError forbidden = %v, want ErrDiffForbidden", err)
	}
	if err := diffError(other, sentinelUnknown, sentinelForbidden); !errors.Is(err, other) {
		t.Fatalf("diffError passthrough = %v, want %v", err, other)
	}
}

func TestRateLimitedAndListFailureClassificationP45(t *testing.T) {
	t.Parallel()

	h429 := http.Header{"Retry-After": {"12"}}
	if he := rateLimited(http.StatusTooManyRequests, h429); he == nil || !errors.Is(he, ErrRateLimited) || he.Code != "rate_limited" {
		t.Fatalf("429 classification = %+v", he)
	}
	h403Rem := http.Header{}
	h403Rem.Set("X-RateLimit-Remaining", "0")
	if he := rateLimited(http.StatusForbidden, h403Rem); he == nil || !errors.Is(he, ErrRateLimited) {
		t.Fatalf("403 remaining=0 = %+v", he)
	}
	h403Plain := http.Header{}
	if he := rateLimited(http.StatusForbidden, h403Plain); he != nil {
		t.Fatalf("plain 403 should not be rate limited: %+v", he)
	}

	if err := listFailure(http.StatusUnauthorized, nil); !errors.Is(err, ErrCredentialRefused) {
		t.Fatalf("401 = %v, want ErrCredentialRefused", err)
	}
	if err := listFailure(http.StatusNotFound, nil); !errors.Is(err, ErrCredentialRefused) {
		t.Fatalf("404 = %v, want ErrCredentialRefused", err)
	}
	if err := listFailure(http.StatusBadGateway, nil); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("502 = %v, want ErrHostUnavailable", err)
	}
}

func TestGitHubGetItemValidationAndErrorPathsP45(t *testing.T) {
	t.Parallel()

	tok := NewToken(NewSecret("tok-p45"))

	// Invalid number short-circuits before HTTP call.
	ghZero := &GitHub{
		cfg: GitHubConfig{APIBase: "https://api.github.com", Owner: "acme", Repo: "app"},
		d: doerFuncP45(func(*http.Request) (*http.Response, error) {
			t.Fatal("should not call HTTP for number < 1")
			return nil, nil
		}),
	}
	if _, err := ghZero.GetItem(context.Background(), tok, 0); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("number=0: got %v, want ErrItemNotFound", err)
	}

	// Valid pull request response with matching HTML URL.
	ghOK := &GitHub{
		cfg: GitHubConfig{APIBase: "https://api.github.com", Owner: "acme", Repo: "app"},
		d: doerFuncP45(func(*http.Request) (*http.Response, error) {
			return httpRespP45(http.StatusOK,
				`{"number":42,"title":"Fix bug","body":"details","html_url":"https://github.com/acme/app/pull/42","pull_request":{"url":"x"}}`,
				nil), nil
		}),
	}
	item, err := ghOK.GetItem(context.Background(), tok, 42)
	if err != nil {
		t.Fatalf("GetItem valid: %v", err)
	}
	if item.Number != 42 || !item.PullRequest || item.Title != "Fix bug" || item.Body != "details" {
		t.Fatalf("unexpected item: %+v", item)
	}

	// Mismatched repository HTML URL is rejected as ErrHostUnavailable.
	ghBadURL := &GitHub{
		cfg: GitHubConfig{APIBase: "https://api.github.com", Owner: "acme", Repo: "app"},
		d: doerFuncP45(func(*http.Request) (*http.Response, error) {
			return httpRespP45(http.StatusOK,
				`{"number":42,"title":"Spoof","html_url":"https://github.com/other/repo/issues/42"}`,
				nil), nil
		}),
	}
	if _, err := ghBadURL.GetItem(context.Background(), tok, 42); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("mismatched URL: got %v, want ErrHostUnavailable", err)
	}
}

func TestGitLabListOpenPullRequestsPaginationAndValidationP45(t *testing.T) {
	t.Parallel()

	tok := NewToken(NewSecret("gl-tok-p45"))

	// Valid single page with Draft and WorkInProgress merge requests.
	gl := &GitLab{
		cfg: GitLabConfig{APIBase: "https://gitlab.com", ProjectPath: "acme/app"},
		d: doerFuncP45(func(*http.Request) (*http.Response, error) {
			return httpRespP45(http.StatusOK,
				`[{"iid":7,"title":"WIP feature","draft":false,"work_in_progress":true,"source_branch":"feat","target_branch":"main"}]`,
				nil), nil
		}),
	}
	prs, more, err := gl.ListOpenPullRequests(context.Background(), tok)
	if err != nil || more || len(prs) != 1 {
		t.Fatalf("ListOpenPullRequests = (%v, %v, %v)", prs, more, err)
	}
	if prs[0].Number != 7 || !prs[0].Draft || prs[0].URL != "https://gitlab.com/acme/app/-/merge_requests/7" {
		t.Fatalf("unexpected PR: %+v", prs[0])
	}

	// Non-numeric X-Next-Page header is rejected as ErrHostUnavailable.
	glBadNext := &GitLab{
		cfg: GitLabConfig{APIBase: "https://gitlab.com", ProjectPath: "acme/app"},
		d: doerFuncP45(func(*http.Request) (*http.Response, error) {
			return httpRespP45(http.StatusOK, `[]`, map[string]string{"X-Next-Page": "not-a-number"}), nil
		}),
	}
	if _, _, err := glBadNext.ListOpenPullRequests(context.Background(), tok); !errors.Is(err, ErrHostUnavailable) {
		t.Fatalf("bad X-Next-Page: got %v, want ErrHostUnavailable", err)
	}
}
