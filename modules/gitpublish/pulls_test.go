// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const pullsRoute = "/targets/{id}/pull-requests"

// readOnlyData fails the test on any write: listing a host's pull requests writes nothing.
type readOnlyData struct {
	api.ModuleData
	t *testing.T
}

func (d readOnlyData) Mutate(context.Context, model.TenantID, func(store.Scope) error) error {
	d.t.Error("the pull request list wrote to the store")
	return errors.New("read only")
}

func pullsHarness(t *testing.T) *harness {
	t.Helper()
	h := newScopeHarnessOn(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"})
	h.m.data = readOnlyData{ModuleData: h.m.data, t: t}
	h.host.mintSecret = "ghs_minted_secret_value"
	return h
}

func decodePulls(t *testing.T, body []byte) (items []map[string]any, more bool) {
	t.Helper()
	var out struct {
		Items   []map[string]any `json:"items"`
		HasMore *bool            `json:"has_more"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Items == nil || out.HasMore == nil {
		t.Fatalf("body %s: %v; want items and has_more", body, err)
	}
	return out.Items, *out.HasMore
}

// The view lists every open pull request of the target's repository as the host shows
// it, the ones the console never opened included, with its state and link. The read
// mints an observation capability, releases it, creates no server repository and
// writes nothing; the minted token is never in the answer.
func TestHostPullRequestsListTheRepositorysOpenPullRequests(t *testing.T) {
	for _, kind := range []string{"github", "gitlab", "forgejo", "gitea"} {
		t.Run(kind, func(t *testing.T) {
			h := pullsHarness(t)
			h.custody.hostKind = kind
			h.host.pulls = []gp.PullRequest{
				{Number: 12, Title: "Opened on the host", URL: "https://github.com/acme/widgets/pull/12", HeadRef: "feature/a", BaseRef: "main", UpdatedAt: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)},
				{Number: 11, Title: "Still a draft", Draft: true, URL: "https://github.com/acme/widgets/pull/11", HeadRef: "olivares/b", BaseRef: "main"},
			}
			h.host.pullsMore = true
			// Creating the target resolved (and so ensured) the server repository
			// once; only what the read itself does is measured.
			ensured := h.custody.repositoryBindings()
			rec := readTargetRoute(t, h, pullsRoute, h.user())
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d %s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), h.host.mintSecret) {
				t.Fatal("the answer carries the minted token")
			}
			items, more := decodePulls(t, rec.Body.Bytes())
			if !more || len(items) != 2 {
				t.Fatalf("items %v, has_more %t", items, more)
			}
			first, second := items[0], items[1]
			if first["number"] != float64(12) || first["title"] != "Opened on the host" || first["state"] != "open" ||
				first["url"] != "https://github.com/acme/widgets/pull/12" || first["head_ref"] != "feature/a" ||
				first["base_ref"] != "main" || first["updated_at"] != "2026-11-14T10:00:00Z" {
				t.Fatalf("first = %v", first)
			}
			if second["state"] != "draft" || second["number"] != float64(11) {
				t.Fatalf("second = %v", second)
			}
			if _, ok := second["updated_at"]; ok {
				t.Fatalf("an unknown time is absent, not zero: %v", second)
			}
			if got := h.host.mintEffects; len(got) != 1 || got[0] != gp.EffectObserve {
				t.Fatalf("minted %v; want one observation capability", got)
			}
			h.balanced()
			if n := h.custody.repositoryBindings() - ensured; n != 0 {
				t.Fatalf("the read resolved the server repository %d times; it must not create it", n)
			}
		})
	}
}

// Every host failure is a state the console names. None of them is an empty list.
func TestHostPullRequestsHostFailuresAreNamed(t *testing.T) {
	cases := []struct {
		name    string
		mintErr error
		listErr error
		status  int
		code    string
	}{
		{"unauthorized", nil, gp.ErrCredentialRefused, http.StatusBadGateway, "host_credential_refused"},
		{"mint refused", gp.ErrCredentialRefused, nil, http.StatusBadGateway, "host_credential_refused"},
		{"token scope", gp.ErrTokenScope, nil, http.StatusBadGateway, "host_credential_refused"},
		{"rate limited", nil, gp.ErrRateLimited, http.StatusServiceUnavailable, "host_rate_limited"},
		{"mint rate limited", gp.ErrRateLimited, nil, http.StatusServiceUnavailable, "host_rate_limited"},
		{"unreachable", nil, gp.ErrHostUnavailable, http.StatusBadGateway, "host_unavailable"},
		{"mint unreachable", gp.ErrHostUnavailable, nil, http.StatusBadGateway, "host_unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := pullsHarness(t)
			h.host.mintErr, h.host.pullsErr = tc.mintErr, tc.listErr
			h.host.pulls = []gp.PullRequest{{Number: 1, Title: "hidden by the failure"}}
			rec := readTargetRoute(t, h, pullsRoute, h.user())
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
				t.Fatalf("got %d %s; want %d %s", rec.Code, rec.Body.String(), tc.status, tc.code)
			}
			if strings.Contains(rec.Body.String(), "items") {
				t.Fatalf("a failure answered a list: %s", rec.Body.String())
			}
			h.balanced()
		})
	}
}

// A plain Git remote has no pull requests: the read refuses before it opens the host.
func TestHostPullRequestsOnPlainGitAreUnsupported(t *testing.T) {
	h := pullsHarness(t)
	h.custody.hostKind = "git"
	rec := readTargetRoute(t, h, pullsRoute, h.user())
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code":"unsupported_requirement"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if len(h.host.mintEffects) != 0 || h.host.pullsListed != 0 {
		t.Fatal("a plain Git target reached the host")
	}
}

// Only a caller the target's workspace admits reads its host. A denial is concealed as
// not found, a session's runtime credential is refused, and neither reaches the host.
func TestHostPullRequestsAreAuthorizedOnTheStoredTarget(t *testing.T) {
	h := pullsHarness(t)
	h.authz.deny[h.ws] = auth.ErrRouteDenied
	if rec := readTargetRoute(t, h, pullsRoute, h.user()); rec.Code != http.StatusNotFound {
		t.Fatalf("denied: %d %s", rec.Code, rec.Body.String())
	}
	delete(h.authz.deny, h.ws)
	h.authz.denyPermission = map[auth.Permission]error{permTargetRead: auth.ErrRouteDenied}
	if rec := readTargetRoute(t, h, pullsRoute, h.user()); rec.Code != http.StatusNotFound {
		t.Fatalf("no target read: %d %s", rec.Code, rec.Body.String())
	}
	h.authz.denyPermission = nil
	session := h.user()
	session.Principal.SessionRunRef = model.NewID().String()
	if rec := readTargetRoute(t, h, pullsRoute, session); rec.Code != http.StatusForbidden {
		t.Fatalf("session credential: %d %s", rec.Code, rec.Body.String())
	}
	if len(h.host.mintEffects) != 0 || h.host.pullsListed != 0 {
		t.Fatal("an unauthorized caller reached the host")
	}
	if h.authz.admits == 0 {
		t.Fatal("the read asked no admission")
	}
}

// A caller of another tenant names the target's id and reads nothing: on SQLite and,
// when OLIVARES_TEST_POSTGRES_DSN is set, on PostgreSQL with row-level security.
func TestHostPullRequestsStayInTheTargetsTenant(t *testing.T) {
	for _, e := range []struct {
		name string
		cfg  func(t *testing.T) store.Config
	}{
		{"sqlite", func(*testing.T) store.Config { return store.Config{Engine: store.EngineSQLite, DSN: ":memory:"} }},
		{"postgres", func(t *testing.T) store.Config {
			dsn := os.Getenv("OLIVARES_TEST_POSTGRES_DSN")
			if dsn == "" {
				t.Skip("PostgreSQL leg: set OLIVARES_TEST_POSTGRES_DSN (no server on this machine)")
			}
			return store.Config{Engine: store.EnginePostgres, DSN: dsn, MaxConns: 4}
		}},
	} {
		t.Run(e.name, func(t *testing.T) {
			h := newScopeHarnessOn(t, e.cfg(t))
			h.m.data = readOnlyData{ModuleData: h.m.data, t: t}
			h.host.pulls = []gp.PullRequest{{Number: 7, Title: "acme's own"}}
			foreign := h.user()
			foreign.Tenant = h.other
			rec := readTargetRoute(t, h, pullsRoute, foreign)
			if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "acme's own") {
				t.Fatalf("another tenant: %d %s", rec.Code, rec.Body.String())
			}
			if len(h.host.mintEffects) != 0 || h.host.pullsListed != 0 {
				t.Fatal("another tenant's caller reached the host")
			}
			if rec := readTargetRoute(t, h, pullsRoute, h.user()); rec.Code != http.StatusOK {
				t.Fatalf("own tenant: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// The list mounts on the ordinary read door with the target read permission, bound to
// the stored target, and declares its answer in the API document.
func TestHostPullRequestsRouteIsARead(t *testing.T) {
	var routes []mounted
	New(Options{}).APIRoutes(sealedRecorder{routes: &routes})
	for _, r := range routes {
		if r.method != http.MethodGet || r.pattern != pullsRoute {
			continue
		}
		if r.sealed || r.perm != permTargetRead || r.entity == nil || r.entity.Kind != kindTarget || !r.entity.ConcealDeniedAsNotFound {
			t.Fatalf("mounted as %+v", r)
		}
		doc, ok := (&Module{}).OperationDocumentation(http.MethodGet, pullsRoute)
		if !ok || doc.SuccessResponses["200"] == nil {
			t.Fatalf("the read's answer is not documented: %+v", doc)
		}
		return
	}
	t.Fatal("GET " + pullsRoute + " is not mounted")
}

// A mint that answered a wider token and could not revoke it leaves a live capability:
// the read reports it as a failed release, as publish and reconcile do, before it
// refuses. The report holds the target and a bounded code, never the token.
func TestHostPullRequestsReportAnUnrevokedWiderToken(t *testing.T) {
	h := pullsHarness(t)
	h.host.mintErr = errors.Join(gp.ErrTokenScope, gp.ErrHostUnavailable)
	var reports []string
	h.m.opts.OnReleaseFailure = func(target model.ID, code string) { reports = append(reports, target.String()+" "+code) }
	rec := readTargetRoute(t, h, pullsRoute, h.user())
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), `"code":"host_credential_refused"`) {
		t.Fatalf("got %d %s; want host_credential_refused", rec.Code, rec.Body.String())
	}
	if len(reports) != 1 || reports[0] != h.target.ID.String()+" unavailable" {
		t.Fatalf("release failures reported = %q; want one for the target", reports)
	}
	if h.host.pullsListed != 0 {
		t.Fatal("the read listed with a refused capability")
	}
}

// The capability only observes and expires by itself: when its release fails, the
// failure is reported once with a bounded code and the list still answers. Neither the
// report nor the answer carries the token, even when the host echoes it.
func TestHostPullRequestsAnswerWhenTheReleaseFails(t *testing.T) {
	h := pullsHarness(t)
	h.host.pulls = []gp.PullRequest{{Number: 3, Title: "Still listed", URL: "https://github.com/acme/widgets/pull/3", HeadRef: "h", BaseRef: "main"}}
	h.host.release = &gp.HostError{Status: http.StatusBadGateway, Code: "server_error", RequestID: h.host.mintSecret}
	var reports []string
	h.m.opts.OnReleaseFailure = func(target model.ID, code string) { reports = append(reports, target.String()+" "+code) }
	rec := readTargetRoute(t, h, pullsRoute, h.user())
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s; a failed release must not refuse the read", rec.Code, rec.Body.String())
	}
	if items, _ := decodePulls(t, rec.Body.Bytes()); len(items) != 1 || items[0]["number"] != float64(3) {
		t.Fatalf("items = %v", items)
	}
	if len(reports) != 1 || reports[0] != h.target.ID.String()+" server_error" {
		t.Fatalf("release failures reported = %q; want one, with the bounded code", reports)
	}
	if strings.Contains(reports[0], h.host.mintSecret) || strings.Contains(rec.Body.String(), h.host.mintSecret) {
		t.Fatal("the report or the answer carries the token")
	}
	h.balanced()
}

// Any reader of a target can ask for its host's pull requests, and each answer mints a
// capability and spends the installation's rate budget, which publishing shares (
// row 2 follow-up, security finding 6 on). An answer is kept a short while per
// target: within it a read is still admitted on its own, but reaches no host; a failure
// is never kept, and the target's next version or the end of the while reads again.
func TestHostPullRequestsAreKeptAShortWhilePerTarget(t *testing.T) {
	h := pullsHarness(t)
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	h.m.opts.Now = func() time.Time { return now }
	h.host.pulls = []gp.PullRequest{{Number: 12, Title: "Opened on the host"}}
	read := func() []map[string]any {
		t.Helper()
		rec := readTargetRoute(t, h, pullsRoute, h.user())
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d %s", rec.Code, rec.Body.String())
		}
		items, _ := decodePulls(t, rec.Body.Bytes())
		return items
	}
	read()
	if items := read(); len(items) != 1 || items[0]["number"] != float64(12) {
		t.Fatalf("the kept answer = %v", items)
	}
	if h.host.pullsListed != 1 || len(h.host.mintEffects) != 1 {
		t.Fatalf("two reads within the while listed %d times, minted %d; want once", h.host.pullsListed, len(h.host.mintEffects))
	}
	h.balanced()

	// Admission is never kept: a caller denied now reads nothing, kept answer or not.
	h.authz.deny[h.ws] = auth.ErrRouteDenied
	if rec := readTargetRoute(t, h, pullsRoute, h.user()); rec.Code != http.StatusNotFound {
		t.Fatalf("a denied caller read the kept answer: %d %s", rec.Code, rec.Body.String())
	}
	delete(h.authz.deny, h.ws)
	// Nor does another tenant's caller naming the target's id.
	foreign := h.user()
	foreign.Tenant = h.other
	if rec := readTargetRoute(t, h, pullsRoute, foreign); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "Opened on the host") {
		t.Fatalf("another tenant read the kept answer: %d %s", rec.Code, rec.Body.String())
	}

	// After the while the host is read again.
	now = now.Add(hostPullRequestsKept + time.Second)
	read()
	if h.host.pullsListed != 2 {
		t.Fatalf("after the while listed %d times; want 2", h.host.pullsListed)
	}

	// A failure is not kept: the next read asks the host again.
	now = now.Add(hostPullRequestsKept + time.Second)
	h.host.pullsErr = gp.ErrHostUnavailable
	if rec := readTargetRoute(t, h, pullsRoute, h.user()); rec.Code != http.StatusBadGateway {
		t.Fatalf("failure: %d %s", rec.Code, rec.Body.String())
	}
	h.host.pullsErr = nil
	read()
	if h.host.pullsListed != 4 {
		t.Fatalf("a failure was kept: listed %d times; want 4", h.host.pullsListed)
	}
	h.balanced()
}
