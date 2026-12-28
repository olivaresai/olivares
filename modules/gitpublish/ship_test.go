// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// fakeWork is the sessions module's CommitRun: it commits the run's folder and
// names what to publish, or refuses as the folder does.
type fakeWork struct {
	head    gp.LocalHead
	err     error
	calls   int
	message string
	run     string
}

func (w *fakeWork) CommitRun(_ context.Context, _ auth.Principal, _ model.TenantID, _ model.ID, run, message string) (gp.LocalHead, error) {
	w.calls++
	w.run, w.message = run, message
	return w.head, w.err
}

// fakeGate is the approval policy's door: Authorize answers what the tenant's
// policy and its people have decided so far.
type fakeGate struct {
	state string // "" = no policy asks for review
	ref   string
	err   error
	asked []GateRequest
}

func (g *fakeGate) Authorize(_ context.Context, _ model.TenantID, r GateRequest) (GateDecision, error) {
	g.asked = append(g.asked, r)
	if g.err != nil {
		return GateDecision{}, g.err
	}
	if g.state == "" {
		return GateDecision{State: GateGranted}, nil
	}
	return GateDecision{Ref: g.ref, State: g.state}, nil
}

func shipHarness(t *testing.T) (*harness, *fakeWork, *fakeGate) {
	h, _ := sessionHarness(t)
	h.git.changed = []string{"internal/feature.go"}
	h.custody.webBase = "https://github.com" // the server origin, as the production resolver answers
	w := &fakeWork{head: gp.LocalHead{Branch: "olivares/run-1", Commit: shaSession, Tree: shaTree, Committed: true}}
	g := &fakeGate{}
	h.m.UseSessionWork(w)
	h.m.UseShipGate(g)
	return h, w, g
}

func (h *harness) ship(c Caller, op string) (ShipResult, error) {
	return h.m.Ship(context.Background(), c, ShipInput{Target: h.target.ID, OperationID: op, SessionRun: runOne, Message: "Add the feature", Title: "Add the feature", Body: "Why.", Base: "main"})
}

func TestShipCommitsPushesAndOpensThePullRequest(t *testing.T) {
	h, work, _ := shipHarness(t)
	res, err := h.ship(h.user(), "ship-1")
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ShipShipped || res.Branch != "olivares/run-1" || res.Commit != shaSession || !res.Committed {
		t.Fatalf("result = %+v", res)
	}
	if work.calls != 1 || work.run != runOne || work.message != "Add the feature" {
		t.Fatalf("commit step = %+v", work)
	}
	if got := h.host.ref("olivares/run-1"); got != shaSession {
		t.Fatalf("host ref = %q, want the session commit", got)
	}
	if res.Push == nil || res.Push.Intent.State != StateApplied || res.PullRequest == nil || res.PullRequest.Intent.State != StateApplied {
		t.Fatalf("receipts = %+v", res)
	}
	if h.host.creates != 1 || res.PullRequest.Intent.Observed.Number != 101 {
		t.Fatalf("pull request creates = %d, receipt %+v", h.host.creates, res.PullRequest.Intent.Observed)
	}
	if res.PullRequestURL != "https://github.com/acme/widgets/pull/101" {
		t.Fatalf("url = %q", res.PullRequestURL)
	}
	h.balanced()
}

func TestShipRetryReplaysInsteadOfPushingAgain(t *testing.T) {
	h, _, _ := shipHarness(t)
	first, err := h.ship(h.user(), "ship-1")
	if err != nil {
		t.Fatal(err)
	}
	again, err := h.ship(h.user(), "ship-1")
	if err != nil || again.State != ShipShipped || again.Push.Intent.ID != first.Push.Intent.ID || again.PullRequest.Intent.ID != first.PullRequest.Intent.ID {
		t.Fatalf("retry = %+v %v", again, err)
	}
	if h.git.count() != 1 || h.host.creates != 1 {
		t.Fatalf("retry pushed %d times and opened %d pull requests", h.git.count(), h.host.creates)
	}
}

// An approval is spent by the push it allowed: a retry of that ship replays the
// receipt and is not asked to be approved again, while a new ship of the same
// commit is.
func TestShipRetryOfAnApprovedShipNeedsNoSecondApproval(t *testing.T) {
	h, _, gate := shipHarness(t)
	gate.state, gate.ref = GateGranted, "appr-1"
	if _, err := h.ship(h.user(), "ship-1"); err != nil {
		t.Fatal(err)
	}
	gate.state = GateDenied // the approval is spent now
	again, err := h.ship(h.user(), "ship-1")
	if err != nil || again.State != ShipShipped || len(gate.asked) != 1 {
		t.Fatalf("retry = %+v %v, gate asked %d times", again, err, len(gate.asked))
	}
	if _, err := h.ship(h.user(), "ship-2"); codeOf(err) != "approval_denied" || len(gate.asked) != 2 {
		t.Fatalf("a new ship of the same commit: %v", err)
	}
}

func TestShipAgainAfterMoreWorkLeasesTheBranchTip(t *testing.T) {
	h, work, _ := shipHarness(t)
	if _, err := h.ship(h.user(), "ship-1"); err != nil {
		t.Fatal(err)
	}
	h.git.sessionTrees[shaOther] = shaTree
	work.head.Commit = shaOther
	// Like the host, the open pull request follows its branch.
	h.git.afterApply = func() {
		h.host.mu.Lock()
		defer h.host.mu.Unlock()
		for i := range h.host.changes {
			h.host.changes[i].HeadSHA = h.host.refs[h.host.changes[i].HeadRef]
		}
	}
	res, err := h.ship(h.user(), "ship-2")
	if err != nil || res.State != ShipShipped {
		t.Fatalf("second ship = %+v %v", res, err)
	}
	if got := h.host.ref("olivares/run-1"); got != shaOther {
		t.Fatalf("host ref = %q, want the new commit", got)
	}
	if h.git.lastReq.ExpectedOld != shaSession {
		t.Fatalf("lease = %q, want the branch's tip %s", h.git.lastReq.ExpectedOld, shaSession)
	}
	if h.host.creates != 1 || res.PullRequest.Intent.Observed.Number != 101 {
		t.Fatalf("the open pull request was not adopted: creates %d, %+v", h.host.creates, res.PullRequest.Intent.Observed)
	}
}

// A ship that cannot publish must not leave the session's folder changed when
// the refusal does not need the commit: those are answered before it.
func TestShipRefusalsNameTheMissingThing(t *testing.T) {
	for name, tc := range map[string]struct {
		setup      func(h *harness, w *fakeWork)
		code       string
		committed  bool
		wantStatus int
	}{
		"credential binding is not approved": {setup: func(h *harness, _ *fakeWork) { h.custody.approved["cb1"] = false }, code: "binding_not_approved", wantStatus: http.StatusUnprocessableEntity},
		"session is in another workspace": {setup: func(h *harness, _ *fakeWork) {
			h.m.UseSessions(&fakeSessions{workspace: model.NewID(), run: runOne, dir: "/x"})
		}, code: "session_source_refused", wantStatus: http.StatusUnprocessableEntity},
		"folder is on no branch":          {setup: func(_ *harness, w *fakeWork) { w.err = gp.ErrNoBranch }, code: "no_branch", committed: true, wantStatus: http.StatusConflict},
		"branch has no commit":            {setup: func(_ *harness, w *fakeWork) { w.err = gp.ErrNoCommit }, code: "no_commit", committed: true, wantStatus: http.StatusConflict},
		"folder refuses the commit":       {setup: func(_ *harness, w *fakeWork) { w.err = errors.Join(gp.ErrLocalInput, errors.New("read-only")) }, code: "commit_refused", committed: true, wantStatus: http.StatusUnprocessableEntity},
		"commit adds nothing to the base": {setup: func(h *harness, _ *fakeWork) { h.git.changed = nil }, code: "nothing_to_ship", committed: true, wantStatus: http.StatusConflict},
		"commit is not in the session": {setup: func(h *harness, w *fakeWork) { w.head.Commit = shaOther; h.git.sessionTrees = nil }, code: "content_mismatch", committed: true,
			wantStatus: http.StatusUnprocessableEntity},
	} {
		t.Run(name, func(t *testing.T) {
			h, work, _ := shipHarness(t)
			tc.setup(h, work)
			_, err := h.ship(h.user(), "ship-r")
			var e *Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Status != tc.wantStatus {
				t.Fatalf("err = %v, want %s (%d)", err, tc.code, tc.wantStatus)
			}
			if (work.calls == 1) != tc.committed {
				t.Fatalf("commit step ran %d times, want it to run = %v", work.calls, tc.committed)
			}
			if h.git.count() != 0 || h.host.creates != 0 {
				t.Fatalf("a refused ship pushed %d times and opened %d pull requests", h.git.count(), h.host.creates)
			}
			h.balanced()
		})
	}
}

// The host's branches can hold commits the session's folder never had: another person's push
// to the base, or another server's work on the same branch. The refusal names the branch and
// the way out, and nothing is pushed over it.
func TestShipNamesTheBranchTheFolderIsBehind(t *testing.T) {
	for name, tc := range map[string]struct {
		setup          func(h *harness)
		reason, branch string
	}{
		"the base moved on": {func(h *harness) {
			h.git.changedErr = gp.ErrContent
			delete(h.git.treeFor, shaBase)
		}, "base_not_in_folder", "Branch main "},
		"the branch holds other work": {func(h *harness) {
			h.git.changed, h.git.pathsErr = []string{"a.md"}, gp.ErrContent
			h.host.refs["olivares/run-1"] = strings.Repeat("9", 40)
		}, "branch_not_in_folder", "Branch olivares/run-1 "},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, _ := shipHarness(t)
			tc.setup(h)
			_, err := h.ship(h.user(), "ship-behind")
			var e *Error
			if !errors.As(err, &e) || e.Code != "content_mismatch" || e.Status != http.StatusUnprocessableEntity || e.Reason != tc.reason {
				t.Fatalf("err = %+v, want content_mismatch with reason %s", err, tc.reason)
			}
			out := httptest.NewRecorder()
			writeErr(out, err)
			if body := out.Body.String(); !strings.Contains(body, tc.branch) || !strings.Contains(body, "then ship again") {
				t.Fatalf("the answer does not say the branch and the way out: %s", body)
			}
			if h.git.count() != 0 || h.host.creates != 0 {
				t.Fatalf("a refused ship pushed %d times and opened %d pull requests", h.git.count(), h.host.creates)
			}
			h.balanced()
		})
	}
}

// The code alone says neither what does not match nor what to do, so every content_mismatch
// says both, and its remedy with it. The code and the status are one for all of them.
func TestEveryContentMismatchSaysWhatDoesNotMatchAndHowToGoOn(t *testing.T) {
	merge := func(h *harness) error {
		h.git.pathsErr = gp.ErrContent
		h.host.changes = []gp.Change{{Number: 7, Open: true, HeadRef: "olivares/pr", HeadSHA: shaCommit, BaseRef: "main"}}
		return h.merge(h.admin(), "op", 7, shaCommit)
	}
	for name, tc := range map[string]struct {
		publish      func(h *harness) error
		what, wayOut string
	}{
		"the target names no merge base": {func(h *harness) error {
			target, err := h.m.UpdateTarget(context.Background(), h.admin(), h.target.ID, TargetUpdate{ExpectedVersion: h.target.Version, PushPrefix: "olivares/"})
			if err != nil {
				return err
			}
			h.target = target
			_, err = h.push(h.user(), "op", "refs/heads/olivares/x", "")
			return err
		}, "names no merge base", "Ask an administrator to add the branch"},
		"the server never had the commit": {func(h *harness) error {
			delete(h.git.treeFor, shaCommit)
			_, err := h.push(h.user(), "op", "refs/heads/olivares/x", "")
			return err
		}, "Commit 222222222222 could not be read from the repository this server publishes from", "Push it from the session whose folder has it"},
		"the tree is another commit's": {func(h *harness) error {
			_, err := h.m.Push(context.Background(), h.user(), PushInput{Target: h.target.ID, OperationID: "op", Ref: "refs/heads/olivares/x", Commit: shaCommit, Tree: shaOther})
			return err
		}, "is not the tree of commit 222222222222", "Publish again with the commit's own tree (git rev-parse 222222222222^{tree})"},
		"the session's folder lacks the commit": {func(h *harness) error {
			h.git.sessionTrees = nil
			_, err := h.pushSession(h.user(), "op", runOne)
			return err
		}, "Commit 666666666666 could not be read from the session's folder", "publish from the session that made it"},
		"the pull request's branch is at another commit": {func(h *harness) error {
			h.host.refs["olivares/pr"] = shaOther
			return h.pullRequest(h.user(), "op", "olivares/pr", "main", shaCommit)
		}, "does not show branch olivares/pr at commit 222222222222", "Push that commit to the branch"},
		"the server lacks the base of a merge": {func(h *harness) error {
			delete(h.git.treeFor, shaBase)
			return merge(h)
		}, "does not have the latest commit of the pull request or of the branch it goes into", "fetch and merge that branch and ship again"},
		"the server lacks the head of a merge": {func(h *harness) error {
			delete(h.git.treeFor, shaCommit)
			return merge(h)
		}, "does not have the latest commit of the pull request or of the branch it goes into", "fetch and merge that branch and ship again"},
		"git cannot compare two commits it has": {func(h *harness) error {
			h.git.pathsErr = gp.ErrContent
			_, err := h.push(h.user(), "op", "refs/heads/olivares/x", "")
			return err
		}, "could not be compared with those on the Git host", "publish the change in smaller parts"},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := sessionHarness(t)
			out := httptest.NewRecorder()
			writeErr(out, tc.publish(h))
			var body struct {
				Error struct{ Code, Message, Remedy string }
			}
			if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if out.Code != http.StatusUnprocessableEntity || body.Error.Code != "content_mismatch" {
				t.Fatalf("answered %d %s, want 422 content_mismatch", out.Code, out.Body)
			}
			if !strings.Contains(body.Error.Message, tc.what) || !strings.Contains(body.Error.Message, tc.wayOut) || body.Error.Remedy == "" {
				t.Fatalf("the answer does not say %q, %q and a remedy: %s", tc.what, tc.wayOut, out.Body)
			}
			if h.git.count() != 0 || h.host.creates != 0 || h.host.merges != 0 {
				t.Fatalf("a refused publication pushed %d times, opened %d pull requests and merged %d", h.git.count(), h.host.creates, h.host.merges)
			}
			h.balanced()
		})
	}
}

func TestShipNeedsAPersonWithPublishAuthority(t *testing.T) {
	h, work, _ := shipHarness(t)
	runtime := h.caller(auth.KindUser, userA, credA, 1)
	runtime.Principal.SessionIdentity = "sess-1"
	if _, err := h.ship(runtime, "ship-s"); codeOf(err) != "runtime_credential_refused" {
		t.Fatalf("session credential: %v", err)
	}
	h.authz.deny[h.ws] = auth.ErrRouteDenied
	if _, err := h.ship(h.user(), "ship-d"); codeOf(err) != "not_found" {
		t.Fatalf("denied caller: %v", err)
	}
	delete(h.authz.deny, h.ws)
	// A caller who may push but not open a pull request is refused before the commit.
	h.authz.denyPermission = map[auth.Permission]error{permPullRequest: auth.ErrRouteDenied}
	if _, err := h.ship(h.user(), "ship-p"); codeOf(err) != "not_found" {
		t.Fatalf("no pull request authority: %v", err)
	}
	if work.calls != 0 {
		t.Fatalf("a refused caller changed the session folder (%d commits)", work.calls)
	}
}

func TestShipWaitsForTheSecondPersonWhenAPolicyAsksForReview(t *testing.T) {
	h, work, gate := shipHarness(t)
	gate.state, gate.ref = GatePending, "appr-1"
	res, err := h.ship(h.user(), "ship-a")
	if err != nil || res.State != ShipAwaitingApproval || res.Approval != "appr-1" || res.Push != nil || res.PullRequest != nil {
		t.Fatalf("pending = %+v %v", res, err)
	}
	if h.git.count() != 0 || h.host.creates != 0 {
		t.Fatal("something was published before the second person decided")
	}
	if len(gate.asked) != 1 {
		t.Fatalf("gate asked %d times", len(gate.asked))
	}
	ask := gate.asked[0]
	if ask.Action != "gitpublish.push" || ask.SubjectKind != "gitpublish.target" || ask.SubjectRef != h.target.ID.String() || ask.ConsumerID != "ship-a" || ask.RequestedBy == "" || ask.PlanHash == "" {
		t.Fatalf("gate request = %+v", ask)
	}
	// The plan hash binds the exact push: another commit is another approval.
	work.head.Commit = shaOther
	h.git.sessionTrees[shaOther] = shaTree
	if _, err := h.ship(h.user(), "ship-b"); err != nil {
		t.Fatal(err)
	}
	if gate.asked[1].PlanHash == ask.PlanHash {
		t.Fatal("two different commits share one approval plan")
	}
	// The second person approves the first plan: the same ship now publishes.
	work.head.Commit = shaSession
	gate.state = GateGranted
	res, err = h.ship(h.user(), "ship-a")
	if err != nil || res.State != ShipShipped || h.git.count() != 1 {
		t.Fatalf("approved = %+v %v, pushes %d", res, err, h.git.count())
	}
	if gate.asked[2].PlanHash != ask.PlanHash {
		t.Fatal("the approval was asked for another plan than the one reviewed")
	}
}

func TestShipRefusedByTheReviewerOrTheGate(t *testing.T) {
	h, _, gate := shipHarness(t)
	gate.state, gate.ref = GateDenied, "appr-1"
	if _, err := h.ship(h.user(), "ship-x"); codeOf(err) != "approval_denied" {
		t.Fatalf("declined: %v", err)
	}
	gate.state, gate.err = "", errors.New("approval service down")
	if _, err := h.ship(h.user(), "ship-y"); codeOf(err) != "approval_unavailable" {
		t.Fatalf("gate unreadable: %v", err)
	}
	if h.git.count() != 0 || h.host.creates != 0 {
		t.Fatal("a refused approval published")
	}
}

func TestShipStopsAfterAPushThatDidNotApply(t *testing.T) {
	h, _, _ := shipHarness(t)
	// The host holds the branch but hides it from the observation, so the ship
	// leases "absent" and git refuses the push as stale.
	h.host.refs["olivares/run-1"] = shaOther
	h.host.hidden["olivares/run-1"] = true
	res, err := h.ship(h.user(), "ship-z")
	if err != nil || res.State != ShipIncomplete || res.Push == nil || res.Push.Intent.State != StateRejected || res.PullRequest != nil {
		t.Fatalf("result = %+v %v", res, err)
	}
	if h.host.creates != 0 {
		t.Fatal("a pull request was opened for a push that did not apply")
	}
}

func TestShipRouteTakesNoPathOrSecret(t *testing.T) {
	h, _, _ := shipHarness(t)
	ship := handlerFor(t, h.m, http.MethodPost, "/targets/{id}/ships")
	body := map[string]any{"operation_id": "op-route", "session_run": runOne, "message": "m", "title": "t", "base": "main"}
	rec := call(ship, h.user(), http.MethodPost, h.target.ID.String(), body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"shipped"`) || !strings.Contains(rec.Body.String(), `/pull/101`) {
		t.Fatalf("ship: %d %s", rec.Code, rec.Body.String())
	}
	for _, field := range []string{"path", "commit", "credential_binding_id", "ref"} {
		body["operation_id"], body[field] = "op-"+field, "x"
		if rec := call(ship, h.user(), http.MethodPost, h.target.ID.String(), body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "field_not_accepted") {
			t.Fatalf("%s: %d %s", field, rec.Code, rec.Body.String())
		}
	}
}

// An approval lets out the credentials it names and no other. What a push sends can grow without
// its commit changing: the remote's branch that had the earlier commits is gone.
func TestAnApprovalIsForTheCredentialsItNames(t *testing.T) {
	h, _, gate := shipHarness(t)
	var found []FoundSecret
	h.m.opts.ScanSecrets = func(_ context.Context, _, commit string, _ []string) ([]FoundSecret, error) {
		return append(slices.Clone(found), FoundSecret{Path: "notes.txt", Commit: commit}), nil
	}
	gate.state, gate.ref = GatePending, "appr-1"
	ask := func() GateRequest {
		t.Helper()
		if res, err := h.ship(h.user(), "ship-1"); err != nil || res.State != ShipAwaitingApproval {
			t.Fatalf("ship = %+v %v", res, err)
		}
		return gate.asked[len(gate.asked)-1]
	}
	one := ask()
	if again := ask(); again.PlanHash != one.PlanHash {
		t.Error("the same ship asks for another approval")
	}
	// A large file is found once for each piece it is read in, and named once.
	found = []FoundSecret{{Path: "config/app.env", Commit: shaOther}, {Path: "deploy/db.yaml", Commit: shaOther}, {Path: "deploy/db.yaml", Commit: shaOther}}
	three := ask()
	if three.PlanHash == one.PlanHash {
		t.Error("the approval of one credential covers two more")
	}
	if want := "3 places (config/app.env of commit " + shaOther[:12] + ", deploy/db.yaml of commit " + shaOther[:12] + ", notes.txt)"; !strings.Contains(three.Reason, want) {
		t.Errorf("reason = %q, want %q", three.Reason, want)
	}
	// An approval request holds 4096 characters: a list that is too long says how many more there are.
	found = nil
	for i := range 300 {
		found = append(found, FoundSecret{Path: fmt.Sprintf("config/service-%03d.env", i), Commit: shaOther})
	}
	if reason := ask().Reason; len(reason) > 4096 || !strings.Contains(reason, "301 places (") || !strings.Contains(reason, " more)") || !strings.Contains(reason, "git rebase -i "+shaOther[:12]) {
		t.Errorf("reason of %d characters: %q", len(reason), reason)
	}
}

// A ship whose commit gives a credential waits for a person even with no policy. On a server
// with one person nobody can answer, so the answer and the request name the file and the way to
// ship without an approval.
func TestShipWithACredentialNamesTheFileAndTheWayOut(t *testing.T) {
	h, _, gate := shipHarness(t)
	earlier := ""
	h.m.opts.ScanSecrets = func(_ context.Context, _, commit string, _ []string) ([]FoundSecret, error) {
		return []FoundSecret{{Path: "config/app.env", Commit: cmp.Or(earlier, commit)}}, nil
	}
	gate.state, gate.ref = GatePending, "appr-1"
	res, err := h.ship(h.user(), "ship-1")
	if err != nil || res.State != ShipAwaitingApproval || res.Secret != (FoundSecret{Path: "config/app.env"}) {
		t.Fatalf("ship = %+v %v, want it waiting because of config/app.env", res, err)
	}
	if len(gate.asked) != 1 || !gate.asked[0].RequireApproval || !strings.Contains(gate.asked[0].Reason, "secret.credential in config/app.env") ||
		!strings.Contains(gate.asked[0].Reason, "git commit --amend") {
		t.Fatalf("approval request = %+v", gate.asked)
	}
	rec := call(handlerFor(t, h.m, http.MethodPost, "/targets/{id}/ships"), h.user(), http.MethodPost, h.target.ID.String(),
		map[string]any{"operation_id": "ship-2", "session_run": runOne, "message": "Add the feature", "title": "Add the feature"})
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"secret_path":"config/app.env"`) || strings.Contains(rec.Body.String(), "secret_commit") {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
	}
	// An earlier commit that the push would send as well is named, and rewritten: amending
	// the last one would not take the credential out.
	earlier = shaOther
	rec = call(handlerFor(t, h.m, http.MethodPost, "/targets/{id}/ships"), h.user(), http.MethodPost, h.target.ID.String(),
		map[string]any{"operation_id": "ship-4", "session_run": runOne, "message": "Add the feature", "title": "Add the feature"})
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"secret_commit":"`+shaOther+`"`) {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body.String())
	}
	if reason := gate.asked[len(gate.asked)-1].Reason; !strings.Contains(reason, "config/app.env of commit "+shaOther[:12]) ||
		!strings.Contains(reason, "git rebase -i "+shaOther[:12]+"~1") || strings.Contains(reason, "--amend") {
		t.Fatalf("approval request = %q", reason)
	}
	// A ship that waits for the policy alone names no file.
	h.m.opts.ScanSecrets = cleanPublicationScan
	if res, err := h.ship(h.user(), "ship-3"); err != nil || res.State != ShipAwaitingApproval || res.Secret != (FoundSecret{}) {
		t.Fatalf("ship without a credential = %+v %v", res, err)
	}
	if h.git.count() != 0 {
		t.Fatal("a held ship was pushed")
	}
	// With the credential taken out, and no policy, the same ship goes out and nobody is asked.
	gate.state, gate.ref = "", ""
	if res, err := h.ship(h.user(), "ship-1"); err != nil || res.State != ShipShipped || gate.asked[len(gate.asked)-1].RequireApproval {
		t.Fatalf("ship again = %+v %v, want it shipped without a person", res, err)
	}
}

// The approval of a ship names the credential, and it is one decision for both halves: the push
// and the pull request that follows it.
func TestApprovedShipWithACredentialOpensItsPullRequest(t *testing.T) {
	h, _, gate := shipHarness(t)
	h.m.opts.ScanSecrets = func(_ context.Context, _, commit string, _ []string) ([]FoundSecret, error) {
		return []FoundSecret{{Path: "config/app.env", Commit: commit}}, nil
	}
	gate.state, gate.ref = GateGranted, approvalOne
	res, err := h.ship(h.user(), "ship-1")
	if err != nil || res.State != ShipShipped || res.PullRequest == nil || res.PullRequestError != "" {
		t.Fatalf("approved ship = %+v %v, want it pushed with its pull request", res, err)
	}
	if len(gate.asked) != 1 || !strings.Contains(gate.asked[0].Reason, "config/app.env") {
		t.Fatalf("approval requests = %+v, want one that names the file", gate.asked)
	}
}

// A ship scans what the remote does not have, by the remote's own answer, and asks for it once.
func TestShipScansWhatTheRemoteDoesNotHave(t *testing.T) {
	h, _, _ := shipHarness(t)
	h.host.refs["release"] = shaOther
	var scanned [][]string
	h.m.opts.ScanSecrets = func(_ context.Context, _, commit string, published []string) ([]FoundSecret, error) {
		if commit != shaSession {
			t.Errorf("scanned %s, want the session's commit", commit)
		}
		scanned = append(scanned, published)
		return nil, nil
	}
	if res, err := h.ship(h.user(), "ship-1"); err != nil || res.State != ShipShipped {
		t.Fatalf("ship = %+v %v", res, err)
	}
	want := []string{shaBase, shaOther}
	slices.Sort(want)
	if len(scanned) != 2 || !slices.Equal(scanned[0], want) || scanned[1] != nil {
		t.Fatalf("scanned beside %q, want every branch of the remote for the push and the commit alone for the pull request", scanned)
	}
	if len(h.git.headsAsked) != 1 {
		t.Fatalf("the remote was asked %d times for what it has, want once", len(h.git.headsAsked))
	}
	// What the remote has is not known: nothing is taken for published, and nothing is sent.
	h.git.headsErr = gp.ErrHostUnavailable
	pushes := h.git.count()
	if _, err := h.ship(h.user(), "ship-2"); codeOf(err) != "lookup_incomplete" || h.git.count() != pushes {
		t.Fatalf("err = %v, pushes %d, want lookup_incomplete and none", err, h.git.count()-pushes)
	}
	h.balanced()
}

// The Session screen finds the pull request of a shipped session again from the
// target's intents: the landed one carries its page on the host; a push or a
// repository whose address is unknown carries none.
func TestShippedPullRequestKeepsItsPageOnTheIntents(t *testing.T) {
	h, _, _ := shipHarness(t)
	if _, err := h.ship(h.user(), "ship-1"); err != nil {
		t.Fatal(err)
	}
	list := handlerFor(t, h.m, http.MethodGet, "/intents")
	rec := callQuery(list, h.user(), "target_id="+h.target.ID.String())
	body := rec.Body.String()
	if rec.Code != http.StatusOK || strings.Count(body, `"url":"https://github.com/acme/widgets/pull/101"`) != 1 {
		t.Fatalf("intents: %d %s", rec.Code, body)
	}
	h.custody.webBaseErr = errors.New("unknown")
	if rec := callQuery(list, h.user(), "target_id="+h.target.ID.String()); strings.Contains(rec.Body.String(), `"url"`) {
		t.Fatalf("a page was named without a known address: %s", rec.Body.String())
	}
}

func callQuery(h api.ModuleHandler, c Caller, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/x?"+query, nil)
	rec := httptest.NewRecorder()
	h(rec, req, api.ModuleContext{Principal: c.Principal, Tenant: c.Tenant})
	return rec
}

// Every publication names the session it came from, not only one a person
// approved: a ship with no approval policy records its session on its push and on its pull
// request.
func TestEveryIntentNamesTheSessionItCameFrom(t *testing.T) {
	h, _, _ := shipHarness(t)
	if _, err := h.ship(h.user(), "ship-1"); err != nil {
		t.Fatal(err)
	}
	rec := callQuery(handlerFor(t, h.m, http.MethodGet, "/intents"), h.user(), "target_id="+h.target.ID.String())
	var list struct {
		Items []struct {
			Effect     string `json:"effect"`
			SessionRun string `json:"session_run"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list.Items) != 2 {
		t.Fatalf("intents = %d %s, want the push and the pull request", rec.Code, rec.Body.String())
	}
	for _, in := range list.Items {
		if in.SessionRun != runOne {
			t.Errorf("the %s intent names session %q, want %q", in.Effect, in.SessionRun, runOne)
		}
	}
}
