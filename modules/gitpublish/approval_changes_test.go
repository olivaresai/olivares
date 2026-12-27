// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const shaRelease = "7777777777777777777777777777777777777777"

// readingGate is the gate of a tenant whose policy decides by what a publication changes: it
// asks for the paths, as the product's does, and hands back the refusal of whoever reads them.
type readingGate struct {
	fakeGate
	h      *harness
	paths  []string    // what the last publication said it changes
	from   []string    // what git was asked for it
	opened []gp.Effect // the capabilities the question took
}

func (g *readingGate) Authorize(ctx context.Context, tenant model.TenantID, r GateRequest) (GateDecision, error) {
	asked, minted := len(g.h.git.changedAsked), len(g.h.host.mintEffects)
	paths, err := r.Changes(ctx)
	g.paths, g.from, g.opened = paths, slices.Clone(g.h.git.changedAsked[asked:]), slices.Clone(g.h.host.mintEffects[minted:])
	if err != nil {
		g.asked = append(g.asked, r)
		return GateDecision{}, fmt.Errorf("the policy's question: %w", err)
	}
	return g.fakeGate.Authorize(ctx, tenant, r)
}

// gitByBase is a server repository whose answer depends on the commit a change starts from.
type gitByBase struct {
	*fakeGit
	paths map[string][]string
}

func (g gitByBase) ChangedPaths(ctx context.Context, repo, from, to string, sinceMergeBase bool) ([]string, error) {
	if _, err := g.fakeGit.ChangedPaths(ctx, repo, from, to, sinceMergeBase); err != nil {
		return nil, err
	}
	return g.paths[from], nil
}

// readingHarness is shipHarness behind a readingGate, with a target that merges into main and
// into release.
func readingHarness(t *testing.T) (*harness, *readingGate) {
	t.Helper()
	h, _, _ := shipHarness(t)
	target, err := h.m.UpdateTarget(context.Background(), h.admin(), h.target.ID, TargetUpdate{ExpectedVersion: h.target.Version, PushPrefix: "olivares/", MergeBases: []string{"main", "release"}})
	if err != nil {
		t.Fatal(err)
	}
	h.target, h.host.refs["release"] = target, shaRelease
	h.m.UseGit(gitByBase{fakeGit: h.git, paths: map[string][]string{shaBase: {"b.go", "a.go"}, shaRelease: {"a.go", "release.go"}, shaOther: {"tip.go"}}})
	gate := &readingGate{h: h}
	h.m.UseShipGate(gate)
	return h, gate
}

func (h *harness) pullRequest(c Caller, op, head, base, commit string) error {
	_, err := h.m.OpenPullRequest(context.Background(), c, PullRequestInput{Target: h.target.ID, OperationID: op, HeadRef: head, Base: base, Commit: commit, Title: "t"})
	return err
}

func (h *harness) merge(c Caller, op string, number int, head string) error {
	return h.mergeBy(c, op, number, head, "merge")
}

func (h *harness) mergeBy(c Caller, op string, number int, head, method string) error {
	_, err := h.m.Merge(context.Background(), c, MergeInput{Target: h.target.ID, OperationID: op, Number: number, ExpectedHead: head, Method: method})
	return err
}

func (h *harness) comment(c Caller, op string) error {
	_, err := h.m.Comment(context.Background(), c, IssueCommentInput{Target: h.target.ID, OperationID: op, Number: 3, State: "completed"})
	return err
}

// A policy that decides by what a publication changes is told what changes on the host: a push
// against the branch it will be merged into, or against the tip it replaces; a pull request and
// a merge against their own base, and a merge by rebase what each of its commits changes too; and
// a ship, approved once for both, what its push changes and what its pull request will. A comment
// changes no file, and nobody is asked about it.
func TestAGateReadsWhatAPublicationChanges(t *testing.T) {
	mergeOf := func(open bool, method string) func(h *harness) error {
		return func(h *harness) error {
			h.host.changes = []gp.Change{{Number: 7, Open: open, Merged: !open, HeadRef: "olivares/pr", HeadSHA: shaCommit, BaseRef: "release"}}
			return h.mergeBy(h.admin(), "op", 7, shaCommit, method)
		}
	}
	observes := []gp.Effect{gp.EffectObserve}
	for name, tc := range map[string]struct {
		publish     func(h *harness) error
		from, paths []string
		opened      []gp.Effect
	}{
		"a push": {publish: func(h *harness) error {
			_, err := h.push(h.user(), "op", "refs/heads/olivares/x", "")
			return err
		}, from: []string{shaBase + "..." + shaCommit}, paths: []string{"b.go", "a.go"}, opened: observes},
		"a push over another tip": {publish: func(h *harness) error {
			h.host.refs["olivares/x"] = shaOther
			_, err := h.push(h.user(), "op", "refs/heads/olivares/x", shaOther)
			return err
		}, from: []string{shaOther + ".." + shaCommit}, paths: []string{"tip.go"}, opened: observes},
		"a push of a session": {publish: func(h *harness) error {
			_, err := h.pushSession(h.user(), "op", runOne)
			return err
		}, from: []string{shaBase + "..." + shaSession}, paths: []string{"b.go", "a.go"}, opened: observes},
		"a pull request": {publish: func(h *harness) error {
			h.host.refs["olivares/x"] = shaCommit
			return h.pullRequest(h.user(), "op", "olivares/x", "release", shaCommit)
		}, from: []string{shaRelease + "..." + shaCommit}, paths: []string{"a.go", "release.go"}, opened: observes},
		"a merge":  {publish: mergeOf(true, "merge"), from: []string{shaRelease + "..." + shaCommit}, paths: []string{"a.go", "release.go"}, opened: observes},
		"a squash": {publish: mergeOf(true, "squash"), from: []string{shaRelease + "..." + shaCommit}, paths: []string{"a.go", "release.go"}, opened: observes},
		"a merge by rebase": {publish: mergeOf(true, "rebase"), from: []string{shaRelease + "..." + shaCommit, "each " + shaRelease + ".." + shaCommit},
			paths: []string{"a.go", "put-back.go", "release.go"}, opened: observes},
		"a merge the host did first": {publish: mergeOf(false, "merge"), opened: observes},
		"a ship": {publish: func(h *harness) error {
			_, err := h.m.Ship(context.Background(), h.user(), ShipInput{Target: h.target.ID, OperationID: "op", SessionRun: runOne, Message: "m", Title: "t", Base: "release"})
			return err
		}, from: []string{shaBase + "..." + shaSession, shaRelease + "..." + shaSession}, paths: []string{"a.go", "b.go", "release.go"}, opened: observes},
		"a comment": {publish: func(h *harness) error { return h.comment(h.user(), "op") }},
	} {
		t.Run(name, func(t *testing.T) {
			h, gate := readingHarness(t)
			h.git.each = []string{"release.go", "put-back.go"}
			if err := tc.publish(h); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(gate.from, tc.from) || !slices.Equal(gate.paths, tc.paths) {
				t.Fatalf("git was asked %q and the policy told %q, want %q and %q", gate.from, gate.paths, tc.from, tc.paths)
			}
			if len(gate.asked) != 1 || !slices.Equal(gate.opened, tc.opened) {
				t.Fatalf("the policy was asked %d times and the question opened the host for %v, want once and %v", len(gate.asked), gate.opened, tc.opened)
			}
			h.balanced()
		})
	}
}

// With no policy that decides by the change, a publication reads what it always did: a push what
// its remote has already, and any other nothing, before it is approved.
func TestAPublicationReadsNoPathsForAGateThatDoesNotAsk(t *testing.T) {
	for name, tc := range map[string]struct {
		publish func(h *harness) error
		mints   int
	}{
		"a push": {publish: func(h *harness) error {
			_, err := h.push(h.user(), "op", "refs/heads/olivares/x", "")
			return err
		}, mints: 1},
		"a pull request": {publish: func(h *harness) error { return h.pullRequest(h.user(), "op", "olivares/x", "main", shaCommit) }},
		"a merge":        {publish: func(h *harness) error { return h.merge(h.admin(), "op", 7, shaCommit) }},
		"a comment":      {publish: func(h *harness) error { return h.comment(h.user(), "op") }},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, gate := shipHarness(t)
			gate.state, gate.ref = GatePending, "appr-1"
			if err := tc.publish(h); err != nil || len(gate.asked) != 1 {
				t.Fatalf("published with %v and the policy asked %d times, want it waiting", err, len(gate.asked))
			}
			if len(h.git.changedAsked) != 0 || h.host.mints != tc.mints {
				t.Fatalf("git was asked %q and the host opened %d times, want nothing and %d", h.git.changedAsked, h.host.mints, tc.mints)
			}
			h.balanced()
		})
	}
}

// When the policy decides by the changed paths and they cannot be read, the publication is
// refused with that reason: it neither goes on nor waits as a change that touches nothing.
func TestAPublicationIsRefusedWhenNobodyCanReadWhatItChanges(t *testing.T) {
	push := func(h *harness) error {
		_, err := h.push(h.user(), "op", "refs/heads/olivares/x", "")
		return err
	}
	pull := func(h *harness) error { return h.pullRequest(h.user(), "op", "olivares/x", "main", shaCommit) }
	mergeBy := func(method string, change gp.Change) func(h *harness) error {
		return func(h *harness) error {
			change.Number, change.HeadRef = 7, "olivares/pr"
			h.host.changes = []gp.Change{change}
			return h.mergeBy(h.admin(), "op", 7, shaCommit, method)
		}
	}
	merge := func(change gp.Change) func(h *harness) error { return mergeBy("merge", change) }
	for name, tc := range map[string]struct {
		unread  func(h *harness)
		publish func(h *harness) error
		code    string
		status  int
	}{
		"the repository lacks a commit": {unread: func(h *harness) { h.git.changedErr = gp.ErrContent }, publish: push, code: "content_mismatch", status: http.StatusUnprocessableEntity},
		"git fails":                     {unread: func(h *harness) { h.git.changedErr = errors.New("killed") }, publish: push, code: "session_source_unavailable", status: http.StatusServiceUnavailable},
		"git cannot say what each commit of a rebase changes": {unread: func(h *harness) { h.git.eachErr = gp.ErrContent },
			publish: mergeBy("rebase", gp.Change{Open: true, HeadSHA: shaCommit, BaseRef: "main"}), code: "content_mismatch", status: http.StatusUnprocessableEntity},
		"the host does not show the base": {unread: func(h *harness) { h.host.refErr["main"] = gp.ErrHostUnavailable }, publish: pull,
			code: "lookup_incomplete", status: http.StatusServiceUnavailable},
		"the host opens for nobody": {unread: func(h *harness) { h.host.mintErr = gp.ErrHostUnavailable }, publish: pull, code: "host_unavailable", status: http.StatusBadGateway},
		"a ship's pull request has a base nobody shows": {unread: func(h *harness) { h.host.refErr["release"] = gp.ErrHostUnavailable }, publish: func(h *harness) error {
			_, err := h.m.Ship(context.Background(), h.user(), ShipInput{Target: h.target.ID, OperationID: "op", SessionRun: runOne, Message: "m", Title: "t", Base: "release"})
			return err
		}, code: "lookup_incomplete", status: http.StatusServiceUnavailable},
		"a merge of a pull request the host does not show": {publish: func(h *harness) error { return h.merge(h.admin(), "op", 7, shaCommit) }, code: "lookup_incomplete", status: http.StatusServiceUnavailable},
		"a merge of a closed pull request":                 {publish: merge(gp.Change{HeadSHA: shaCommit, BaseRef: "main"}), code: "not_mergeable", status: http.StatusConflict},
		"a merge into another base":                        {publish: merge(gp.Change{Open: true, HeadSHA: shaCommit, BaseRef: "dev"}), code: "base_not_allowed", status: http.StatusUnprocessableEntity},
		"a merge of another head":                          {publish: merge(gp.Change{Open: true, HeadSHA: shaOther, BaseRef: "main"}), code: "head_mismatch", status: http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			h, gate := readingHarness(t)
			if tc.unread != nil {
				tc.unread(h)
			}
			err := tc.publish(h)
			var refused *Error
			if !errors.As(err, &refused) || refused.Code != tc.code || refused.Status != tc.status {
				t.Fatalf("answered %v, want %s (%d)", err, tc.code, tc.status)
			}
			if len(gate.asked) != 1 || h.git.count() != 0 || h.host.creates != 0 || h.host.merges != 0 {
				t.Fatalf("the policy was asked %d times and the host written: pushes %d, pull requests %d, merges %d", len(gate.asked), h.git.count(), h.host.creates, h.host.merges)
			}
			h.balanced()
		})
	}
}

// A publication says who launched the session its change comes from, so that a policy can ask for
// someone else: the session it names or, when it names none, the latest one that published its
// commit or, for a merge, that opened its pull request. Whoever publishes stays who asks.
func TestAPublicationNamesWhoLaunchedTheSessionOfItsChange(t *testing.T) {
	h, _, gate := shipHarness(t)
	sessions := h.m.opts.Sessions.(*fakeSessions)
	sessions.launcher, sessions.oversees = userA, true
	actor := func(user model.ID) string { return auth.Principal{Kind: auth.KindUser, UserID: user}.Actor() }
	admin, other := h.admin(), h.caller(auth.KindUser, model.NewID(), model.NewID(), auth.AAL3)
	expect := func(what string, err error, by Caller, launchedBy string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if ask := gate.asked[len(gate.asked)-1]; ask.LaunchedBy != launchedBy || ask.RequestedBy != by.Principal.Actor() {
			t.Fatalf("%s is asked by %q for a change launched by %q, want by %q and %q", what, ask.RequestedBy, ask.LaunchedBy, by.Principal.Actor(), launchedBy)
		}
	}
	pushTo := func(c Caller, op, branch, commit, run string) error {
		_, err := h.m.Push(context.Background(), c, PushInput{Target: h.target.ID, OperationID: op, Ref: "refs/heads/olivares/" + branch, Commit: commit, Tree: shaTree, SessionRun: run})
		return err
	}

	// An administrator ships another person's session: its pull request is number 101.
	_, err := h.ship(admin, "ship")
	expect("a ship of another person's session", err, admin, actor(userA))

	gate.state, gate.ref = GatePending, "appr-1"
	expect("a merge of the session's commit", h.merge(other, "op-merge", 101, shaSession), other, actor(userA))
	expect("a merge of its pull request at a later commit", h.merge(other, "op-later", 101, shaCommit), other, actor(userA))
	expect("a pull request of the session's commit", h.pullRequest(other, "op-pull", "olivares/run-1", "main", shaSession), other, actor(userA))
	expect("a push of the session's commit from the server", pushTo(other, "op-again", "again", shaSession, ""), other, actor(userA))
	expect("a push of a change of no session", pushTo(other, "op-plain", "plain", shaCommit, ""), other, "")
	expect("a merge of a pull request of no session", h.merge(other, "op-foreign", 7, shaCommit), other, "")
	expect("a comment", h.comment(other, "op-comment"), other, "")

	// Another session publishes the same commit later: the change is now the later one's too.
	later := model.NewID()
	sessions.run, sessions.launcher = runOther, later
	gate.state = ""
	expect("a push of a later session", pushTo(admin, "op-second", "second", shaSession, runOther), admin, actor(later))
	gate.state = GatePending
	expect("a pull request of the commit both published", h.pullRequest(other, "op-both", "olivares/second", "main", shaSession), other, actor(later))

	// The publication's own record says who it was, whatever became of the session since: a person
	// does not become someone else by deleting theirs.
	sessions.err = store.ErrNotFound
	expect("a pull request of a session that is gone", h.pullRequest(other, "op-gone", "olivares/second", "main", shaSession), other, actor(later))
	expect("a merge of the shipped pull request once its session is gone", h.merge(other, "op-gone-merge", 101, shaCommit), other, actor(userA))

	// A record of an earlier release names no launcher: who published it stands for them.
	ctx := context.Background()
	if err := h.m.data.Mutate(ctx, h.tenant, func(sc store.Scope) error {
		recs, err := listAll(ctx, sc, kindIntent)
		for _, rec := range recs {
			in := intentFrom(rec)
			in.SessionLauncher = ""
			if _, err := update(ctx, sc, in); err != nil {
				return err
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect("a pull request of a change whose record names no launcher", h.pullRequest(other, "op-earlier", "olivares/second", "main", shaSession), other, admin.Principal.Actor())
}

// A folder's own remote asks as the session: the person who launched it is who the request is
// for and who a policy that wants someone else leaves out, whoever publishes.
func TestAFolderPublicationNamesItsLauncherAndNotWhoPublishes(t *testing.T) {
	h, _, gate := shipHarness(t)
	sessions := h.m.opts.Sessions.(*fakeSessions)
	sessions.launcher, sessions.oversees = userA, true
	folder := model.NewID()
	h.custody.approved[FolderBinding(folder)] = true
	target, err := h.m.SetFolderTarget(context.Background(), h.tenant, FolderTarget{Folder: folder, Ref: "ws-folder", Workspace: h.ws, Base: "main", Actor: "user:" + userA.String(), ActorKind: "user"})
	if err != nil {
		t.Fatal(err)
	}
	gate.state, gate.ref = GatePending, "appr-1"
	if _, err := h.m.Ship(context.Background(), h.admin(), ShipInput{Target: target.ID, OperationID: "op", SessionRun: runOne, Message: "m", Title: "t", Base: "main"}); err != nil {
		t.Fatal(err)
	}
	launcher := auth.Principal{Kind: auth.KindUser, UserID: userA}.Actor()
	if ask := gate.asked[0]; ask.RequestedBy != launcher || ask.LaunchedBy != launcher || ask.SessionRef != runOne || ask.Changes == nil {
		t.Fatalf("an administrator's ship of another person's session asks %+v, want it asked for its launcher, with its changes to read", ask)
	}
}
