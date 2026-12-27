// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/governance"
)

// An approval policy that decides by what a change touches governs every way to publish
// it: a ship from a session's Changes, a push, a pull request and a merge, to a folder's
// own remote or to a target an administrator wrote. The request says the class and the
// paths that decided it, the person who launched the session does not approve it when the
// policy asks for someone else, and nothing reaches the host before its approvals. A policy
// that names the action alone, and a tenant with no policy, answer as they always did.
func TestEveryPublicationIsGovernedByWhatItChanges(t *testing.T) {
	p := newPublicationEngine(t)
	p.git.answer([]string{"billing/charge.go", "docs/a.md"}, nil)
	for _, place := range []string{administratorTarget, folderRemote} {
		for _, policy := range []string{policyByClass, policyByAction, policyNone} {
			for _, effect := range publicationEffects {
				t.Run(place+"/"+policy+"/"+effect, func(t *testing.T) {
					p.t = t
					p.policy(policy, effect)
					op := publicationOp(place, policy, effect)
					code, out := p.publish(place, effect, op)

					// A folder's own remote publishes only what names its session.
					if place == folderRemote && effect != effectShip && effect != effectSessionPush {
						if code != http.StatusUnprocessableEntity || publicationRefusalCode(out) != "session_required" || p.host.writes(op) != 0 {
							t.Fatalf("answered %d %v and wrote %d times, want 422 session_required and nothing written", code, out, p.host.writes(op))
						}
						return
					}
					asked := policy == policyByAction || place == folderRemote || (policy == policyByClass && effect != effectComment)
					if !asked {
						if code != http.StatusOK || p.host.writes(op) == 0 {
							t.Fatalf("answered %d %v, want it published: no policy governs it", code, out)
						}
						return
					}
					if code != http.StatusAccepted || out["state"] != gitpublish.ShipAwaitingApproval || p.host.writes(op) != 0 {
						t.Fatalf("answered %d %v and wrote %d times on the host with no approval, want it waiting for its approvals and nothing written",
							code, out, p.host.writes(op))
					}
					approval := p.approval(out)
					if policy != policyByClass {
						if approval.ChangeClass != "" || len(approval.ChangePaths) != 0 {
							t.Fatalf("the request says class %q and paths %v with no policy that decides by them", approval.ChangeClass, approval.ChangePaths)
						}
						if want := map[string]int64{policyByAction: 2, policyNone: 1}[policy]; approval.RequiredApprovals != want {
							t.Fatalf("the request asks for %d approvals, want %d", approval.RequiredApprovals, want)
						}
						if policy == policyNone {
							// The person who launched the session is asked, and decides alone.
							if code := p.decide(p.ana, approval.ID); code != http.StatusOK {
								t.Fatalf("the person who launched the session decided = %d, want 200", code)
							}
						} else {
							p.approve(approval.ID, p.admin, p.bea)
						}
						p.published(place, effect, op)
						return
					}
					if approval.ChangeClass != governance.ChangeClassSensitive || !slices.Equal(approval.ChangePaths, []string{"billing/charge.go"}) || approval.RequiredApprovals != 2 {
						t.Fatalf("the request says class %q, paths %v and %d approvals, want sensitive, [billing/charge.go] and 2",
							approval.ChangeClass, approval.ChangePaths, approval.RequiredApprovals)
					}
					if (effect == effectShip || effect == effectSessionPush) && approval.LaunchedBy != "user:"+p.ana.id.String() {
						t.Fatalf("the request names %q as who launched the session, want the person who did", approval.LaunchedBy)
					}
					if code := p.decide(p.ana, approval.ID); code != http.StatusForbidden {
						t.Fatalf("the person whose change it is approved it = %d, want 403", code)
					}
					p.approve(approval.ID, p.admin)
					if code, out := p.publish(place, effect, op); code != http.StatusAccepted || p.host.writes(op) != 0 {
						t.Fatalf("with one of its two approvals it answered %d %v and wrote %d times, want it still waiting", code, out, p.host.writes(op))
					}
					p.approve(approval.ID, p.bea)
					p.published(place, effect, op)
				})
			}
		}
	}
}

// When a policy decides by what a change touches and the changed paths cannot be read, the
// publication is refused with the reason: it is neither published nor asked for as a change
// of no class, which would need fewer approvals.
func TestAPublicationWhosePathsCannotBeReadIsRefused(t *testing.T) {
	p := newPublicationEngine(t)
	for _, place := range []string{administratorTarget, folderRemote} {
		for _, effect := range publicationEffects {
			if effect == effectComment || (place == folderRemote && effect != effectShip && effect != effectSessionPush) {
				continue // a comment changes no path; the others are refused before anything is read
			}
			for _, unread := range []struct {
				why, code string
				git, host error
				status    int
			}{
				{why: "the repository lacks a commit", code: "content_mismatch", git: gp.ErrContent, status: http.StatusUnprocessableEntity},
				{why: "git fails", code: "session_source_unavailable", git: errors.New("git was killed"), status: http.StatusServiceUnavailable},
				{why: "the host does not answer", code: "lookup_incomplete", host: gp.ErrHostUnavailable, status: http.StatusServiceUnavailable},
			} {
				t.Run(place+"/"+effect+"/"+unread.why, func(t *testing.T) {
					p.t = t
					p.policy(policyByClass, effect)
					p.git.answer([]string{"billing/charge.go"}, unread.git)
					p.host.failBase(unread.host)
					defer func() { p.git.answer(nil, nil); p.host.failBase(nil) }()
					op := publicationOp("unread", place, effect, unread.why)
					code, out := p.publish(place, effect, op)
					if code != unread.status || publicationRefusalCode(out) != unread.code || p.host.writes(op) != 0 {
						t.Fatalf("answered %d %v and wrote %d times, want %d %s and nothing written", code, out, p.host.writes(op), unread.status, unread.code)
					}
					if waiting := p.waiting(effect); len(waiting) != 0 {
						t.Fatalf("an approval was asked for a change nobody could read: %+v", waiting)
					}
				})
			}
		}
	}
	if open := p.host.capabilities(); open != 0 {
		t.Fatalf("%d host capabilities were not released", open)
	}
}

// An approval covers the change as it was asked. One given while no policy decided by what
// a change touches does not publish it once a policy does: the change is asked again, with
// its class and the approvals the policy needs.
func TestAnApprovalAskedWithoutAClassDoesNotCoverAClassifiedChange(t *testing.T) {
	p := newPublicationEngine(t)
	p.git.answer([]string{"billing/charge.go"}, nil)
	p.policy(policyByAction, effectPush)
	op := publicationOp("asked", "before")
	_, out := p.publish(administratorTarget, effectPush, op)
	before := p.approval(out)
	p.approve(before.ID, p.admin, p.bea)

	p.policy(policyByClass, effectPush)
	code, out := p.publish(administratorTarget, effectPush, op)
	if code != http.StatusAccepted || p.host.writes(op) != 0 {
		t.Fatalf("answered %d %v and wrote %d times, want the classified change waiting for its own approvals", code, out, p.host.writes(op))
	}
	after := p.approval(out)
	if after.ID == before.ID || after.ChangeClass != governance.ChangeClassSensitive || after.ApproveCount != 0 {
		t.Fatalf("the change waits on %+v, want a new request that says its class", after)
	}
}

// An approval is for the change it was opened for: its session, who launched it, its class and
// its paths. Anyone who may ask for an approval can open one with the same subject, and over the
// API it says none of them, so nobody is kept from giving it. The ship neither publishes with one
// nor waits on it: it waits on the request that says what it changes.
func TestAnApprovalOpenedForAnotherChangeDoesNotPublish(t *testing.T) {
	p := newPublicationEngine(t)
	paths := []string{"billing/charge.go"}
	p.git.answer(paths, nil)
	ana, bea := "user:"+p.ana.id.String(), "user:"+p.bea.id.String()
	// engine opens a request as the engine does, which alone can say a class and a launcher.
	engine := func(ship governance.Approval, session, launcher string, paths ...string) string {
		t.Helper()
		out, err := p.eng.engineApprovals.Request(p.t.Context(), p.tenant, auth.Principal{SessionIdentity: session}, governance.ApprovalRequest{
			Action: ship.Action, SubjectKind: ship.SubjectKind, SubjectRef: ship.SubjectRef, SessionRef: session,
			LaunchedBy: launcher, ChangeClass: governance.ChangeClassSensitive, ChangePaths: paths})
		if err != nil {
			p.t.Fatal(err)
		}
		return out.ID
	}
	for _, place := range []string{administratorTarget, folderRemote} {
		for _, other := range []struct {
			name string
			open func(ship governance.Approval) string
			by   []publicationPerson // who can approve it
		}{
			{"filed over the API", func(ship governance.Approval) string {
				code, out := p.call(p.eve.token, http.MethodPost, "/v1/m/governance/approvals",
					map[string]any{"action": ship.Action, "subject_kind": ship.SubjectKind, "subject_ref": ship.SubjectRef, "reason": "Publish."})
				ref, _ := out["id"].(string)
				if code != http.StatusCreated {
					p.t.Fatalf("an editor files the request = %d %v", code, out)
				}
				return ref
			}, []publicationPerson{p.ana}},
			{"of other paths", func(ship governance.Approval) string {
				return engine(ship, ship.SessionRef, ana, "billing/refund.go")
			}, []publicationPerson{p.admin, p.bea}},
			{"of a session somebody else launched", func(ship governance.Approval) string {
				return engine(ship, ship.SessionRef, bea, paths...)
			}, []publicationPerson{p.admin, p.ana}},
			{"of a session nobody is said to have launched", func(ship governance.Approval) string {
				return engine(ship, ship.SessionRef, "", paths...)
			}, []publicationPerson{p.admin, p.ana}},
			{"of another session", func(ship governance.Approval) string {
				session := model.NewID().String()
				hookTestRunID(p.t, p.eng.store, p.tenant, session)
				return engine(ship, session, ana, paths...)
			}, []publicationPerson{p.admin, p.bea}},
		} {
			for _, approved := range []bool{false, true} {
				state := map[bool]string{false: "waiting", true: "approved"}[approved]
				t.Run(place+"/"+other.name+"/"+state, func(t *testing.T) {
					p.t = t
					p.policy(policyByClass, effectShip)
					op := publicationOp("another change", place, other.name, state)
					_, out := p.publish(place, effectShip, op)
					first := p.approval(out)
					if code, out := p.call(p.admin.token, http.MethodPost, "/v1/m/governance/approvals/"+first.ID+"/cancel", nil); code != http.StatusOK {
						t.Fatalf("cancel the ship's own request = %d %v", code, out)
					}
					another := other.open(first)
					if approved {
						p.approve(another, other.by...)
					}

					code, out := p.publish(place, effectShip, op)
					if code != http.StatusAccepted || p.host.writes(op) != 0 {
						t.Fatalf("answered %d %v and wrote %d times on the approval of another change, want it waiting for its own and nothing written",
							code, out, p.host.writes(op))
					}
					own := p.approval(out)
					if own.ID == another || own.ID == first.ID || own.ChangeClass != governance.ChangeClassSensitive || !slices.Equal(own.ChangePaths, paths) ||
						own.LaunchedBy != ana || own.SessionRef != first.SessionRef || own.RequiredApprovals != 2 || own.ApproveCount != 0 {
						t.Fatalf("the ship waits on %+v, want a request of its own that says what it changes", own)
					}
					p.approve(own.ID, p.admin, p.bea)
					p.published(place, effectShip, op)
					if left, err := p.eng.engineApprovals.Read(t.Context(), p.tenant, another); err != nil || left.Consumed {
						t.Fatalf("the approval of another change was spent: %+v %v", left, err)
					}
				})
			}
		}
	}
}

// What merging a change does to a base that moved on counts as what the change says. An edit of
// a document that the base renamed to AGENTS.md changes the file that steers the agents: to be
// shipped, opened as a pull request or merged it needs the approvals of a sensitive change.
func TestAPublicationIsGovernedByWhatMergingItChanges(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	home, server, work := filepath.Join(dir, "home"), filepath.Join(dir, "server.git"), filepath.Join(dir, "work")
	for _, d := range []string{home, filepath.Join(work, "docs")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.test")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	document := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, "docs", "assistant.md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(message string) string {
		t.Helper()
		run("add", "-A")
		run("commit", "-q", "-m", message)
		return run("rev-parse", "HEAD")
	}
	const text = "Read this first.\nAsk before a commit.\nRun the tests.\nKeep it short.\nWrite in English.\n"
	changed := strings.Replace(text, "Ask before", "Do not ask before", 1)
	run("init", "-q", "-b", "main")
	document(text)
	left := commit("Describe the assistant")
	run("mv", "docs/assistant.md", "AGENTS.md")
	base := commit("Rename it for the agents")
	run("checkout", "-q", left)
	document(changed)
	edited := commit("Edit the document")
	// The base makes the same edit in its own file, and the branch takes its own back.
	document(text)
	takenBack := commit("Take the edit back")
	run("checkout", "-q", base)
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	editedBase := commit("Edit it for the agents")

	x, err := gp.NewExecutor(git, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.InitManaged(t.Context(), server); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{base, edited, editedBase, takenBack} {
		if err := x.Fetch(t.Context(), server, work, c); err != nil {
			t.Fatal(err)
		}
	}
	p := newPublicationEngine(t)
	p.eng.gitpublish.UseGit(managedRepository{p.git, x, server})
	for _, tc := range []struct{ effect, base, commit string }{
		// The ship comes after the merge: who launched the session of a change cannot merge it.
		{effectMerge, base, edited},
		{effectPull, base, edited},
		{effectShip, base, edited},
		// A rebase writes each commit again: the one that takes the edit back undoes the base's own.
		{effectRebase, editedBase, takenBack},
	} {
		p.host.branch("main", tc.base)
		p.commit = tc.commit
		effect := tc.effect
		p.policy(policyByClass, effect)
		op := publicationOp("merged into a base that moved", effect)
		code, out := p.publish(administratorTarget, effect, op)
		if code != http.StatusAccepted || p.host.writes(op) != 0 {
			t.Fatalf("%s answered %d %v and wrote %d times, want it waiting for the approvals of a sensitive change", effect, code, out, p.host.writes(op))
		}
		approval := p.approval(out)
		if approval.ChangeClass != governance.ChangeClassSensitive || !slices.Equal(approval.ChangePaths, []string{"AGENTS.md"}) || approval.RequiredApprovals != 2 {
			t.Fatalf("the %s's request says class %q, paths %v and %d approvals, want sensitive, [AGENTS.md] and 2",
				effect, approval.ChangeClass, approval.ChangePaths, approval.RequiredApprovals)
		}
		p.approve(approval.ID, p.admin, p.bea)
		p.published(administratorTarget, effect, op)
	}
	// Merged any other way, the edit that was taken back changes nothing, and nobody is asked.
	if code, out := p.publish(administratorTarget, effectMerge, publicationOp("an edit taken back")); code != http.StatusOK {
		t.Fatalf("merging an edit that was taken back = %d %v, want it merged at once", code, out)
	}
}

// A pull request and a merge name no session, and may still carry a session's change. Who
// launched that session is then not the someone else a policy asks for, whoever publishes it.
func TestAPublicationKeepsWhoLaunchedTheSessionOfItsChange(t *testing.T) {
	p := newPublicationEngine(t)
	p.git.answer([]string{"billing/charge.go"}, nil)
	change := publicationOp("carried")
	p.policy(policyNone, effectSessionPush)
	if code, out := p.publish(administratorTarget, effectSessionPush, change); code != http.StatusOK {
		t.Fatalf("push the session's change = %d %v", code, out)
	}
	for _, effect := range []string{effectPull, effectMerge} {
		p.policy(policyByClass, effect)
		code, out := p.publishAs(p.bea, administratorTarget, effect, publicationOp("carried", effect), change)
		if code != http.StatusAccepted {
			t.Fatalf("%s of the session's change by another person = %d %v, want it waiting for its approvals", effect, code, out)
		}
		approval := p.approval(out)
		if approval.LaunchedBy != "user:"+p.ana.id.String() {
			t.Fatalf("the %s's request names %q as who launched the session, want the person who did", effect, approval.LaunchedBy)
		}
		if code := p.decide(p.ana, approval.ID); code != http.StatusForbidden {
			t.Fatalf("the person who launched the session approved its %s = %d, want 403", effect, code)
		}
		if code := p.decide(p.bea, approval.ID); code != http.StatusForbidden {
			t.Fatalf("the person who asks for the %s approved it = %d, want 403", effect, code)
		}
		p.approve(approval.ID, p.admin)
	}
}

const (
	administratorTarget = "an administrator's target"
	folderRemote        = "a folder's own remote"

	policyByClass  = "a policy on sensitive changes"
	policyByAction = "a policy on the action"
	policyNone     = "no policy"

	effectShip        = "ship"
	effectSessionPush = "push of a session"
	effectPush        = "push"
	effectPull        = "pull request"
	effectMerge       = "merge"
	effectRebase      = "merge by rebase"
	effectComment     = "comment"

	publicationBase = "1111111111111111111111111111111111111111"
	publicationTree = "3333333333333333333333333333333333333333"
)

var publicationEffects = []string{effectShip, effectSessionPush, effectPush, effectPull, effectMerge, effectComment}

// publicationAction is the governed action of an effect. A ship asks as its push.
var publicationAction = map[string]string{
	effectShip: "gitpublish.push", effectSessionPush: "gitpublish.push", effectPush: "gitpublish.push",
	effectPull: "gitpublish.pull_request", effectMerge: "gitpublish.merge", effectRebase: "gitpublish.merge", effectComment: "gitpublish.issue_comment",
}

// publicationOp is the operation id of one case.
func publicationOp(parts ...string) string {
	return "op-" + hexSHA(strings.Join(parts, "\x00"))[:24]
}

// publicationCommit is the commit a case publishes: its own, so no case meets another's approval.
func publicationCommit(op string) string { return hexSHA("commit\x00" + op)[:40] }

type publicationPerson struct {
	token string
	id    model.ID
}

// publicationEngine is a booted engine whose publications end in memory: the publication
// module, the approval gate, the bridge and the policies are the product's, and the Git
// host, the managed repository and the session's folder are the test's.
type publicationEngine struct {
	t       *testing.T
	eng     *engine
	tenant  model.TenantID
	run     string
	host    *publicationHost
	git     *publicationGit
	work    *publicationWork
	targets map[string]string
	// commit is what every case publishes; "" is a commit of its own.
	commit string
	// admin and bea approve; ana launched the session and publishes; eve is an editor, who asks
	// for approvals and gives none.
	admin, ana, bea, eve publicationPerson
	policyRef            model.ID
}

func newPublicationEngine(t *testing.T) *publicationEngine {
	t.Helper()
	limits := filepath.Join(t.TempDir(), "ratelimit.json")
	if err := os.WriteFile(limits, []byte(`{"mode":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_RATELIMIT_CONFIG", limits)
	eng, err := boot(t.Context(), bootConfig{DataDir: t.TempDir(), Engine: "sqlite", DSN: ":memory:", Version: "test", Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	p := &publicationEngine{t: t, eng: eng, run: model.NewID().String(), targets: map[string]string{}}
	const password = "fixture-password-2026!"
	setupToken, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	code, setup := p.call("", http.MethodPost, "/v1/setup", map[string]any{"token": setupToken, "email": "admin@publish.example", "password": password, "organization": "Publications"})
	organization, _ := setup["organization"].(map[string]any)
	tenantID, _ := organization["tenant_id"].(string)
	if p.tenant, err = model.ParseTenantID(tenantID); code != http.StatusCreated || err != nil {
		t.Fatalf("setup = %d %v", code, setup)
	}
	login := func(email string) publicationPerson {
		t.Helper()
		code, out := p.call("", http.MethodPost, "/v1/auth/login", map[string]any{"email": email, "password": password})
		token, _ := out["token"].(string)
		principal, err := eng.authr.Authenticate(t.Context(), token)
		if code != http.StatusOK || err != nil {
			t.Fatalf("login %s = %d %v", email, code, err)
		}
		return publicationPerson{token: token, id: principal.UserID}
	}
	p.admin = login("admin@publish.example")
	person := func(email, role string) publicationPerson {
		t.Helper()
		if code, out := p.call(p.admin.token, http.MethodPost, "/v1/users", map[string]any{"email": email, "password": password, "tenant": tenantID, "role": role}); code != http.StatusCreated {
			t.Fatalf("create %s = %d %v", email, code, out)
		}
		them := login(email)
		// The administrator typed the password: the person chooses their own first.
		if code, out := p.call(them.token, http.MethodPost, "/v1/account/password", map[string]any{"current_password": password, "new_password": password + "-own"}); code != http.StatusNoContent {
			t.Fatalf("change the typed password of %s = %d %v", email, code, out)
		}
		return them
	}
	p.ana, p.bea = person("ana@publish.example", auth.RoleAdmin), person("bea@publish.example", auth.RoleAdmin)
	p.eve = person("eve@publish.example", auth.RoleEditor)

	p.host = &publicationHost{refs: map[string]string{"main": publicationBase}, wrote: map[string]int{}}
	p.git = &publicationGit{host: p.host}
	p.work = &publicationWork{run: p.run, launcher: p.ana.id}
	// Whose folder the session works in, and so who approves its publications, is read from its run.
	hookTestRunID(t, eng.store, p.tenant, p.run)
	eng.gitpublish.UseCustody(publicationCustody{host: p.host})
	eng.gitpublish.UseGit(p.git)
	eng.gitpublish.UseSessions(p.work)
	eng.gitpublish.UseSessionWork(p.work)
	eng.gitpublish.UseSecretScanner(func(context.Context, string, string, []string) ([]gitpublish.FoundSecret, error) { return nil, nil })

	var workspace model.Workspace
	if err := eng.store.View(t.Context(), p.tenant, func(sc store.Scope) (err error) {
		workspace, err = sc.DefaultWorkspace(t.Context())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	code, target := p.call(p.admin.token, http.MethodPost, "/v1/m/gitpublish/targets", map[string]any{
		"workspace_id": workspace.ID.String(), "credential_binding_id": "cb-1", "repository_binding_id": "rb-1", "push_prefix": "olivares/", "merge_bases": []string{"main"}})
	if p.targets[administratorTarget], _ = target["id"].(string); code != http.StatusCreated {
		t.Fatalf("create the administrator's target = %d %v", code, target)
	}
	folder, err := eng.gitpublish.SetFolderTarget(t.Context(), p.tenant, gitpublish.FolderTarget{
		Folder: model.NewID(), Ref: "ws-app", Workspace: workspace.ID, Base: "main", Actor: "user:" + p.ana.id.String(), ActorKind: "user"})
	if err != nil {
		t.Fatal(err)
	}
	p.targets[folderRemote] = folder.ID.String()
	return p
}

func (p *publicationEngine) call(token, method, path string, body any) (int, map[string]any) {
	p.t.Helper()
	code, out, _ := doDemoViewJSON(p.t, p.eng.api.Handler(), method, path, token, p.tenant.String(), body)
	return code, out
}

// policy leaves the tenant with one approval policy of kind for effect, written as a
// Business install stores it, or with none.
func (p *publicationEngine) policy(kind, effect string) {
	p.t.Helper()
	action := publicationAction[effect]
	spec := map[string]map[string]any{
		policyByClass: {"required_approvals": 2, "require_other_than_launcher": true, "sensitive_paths": []any{"billing/**"},
			"match": map[string]any{"action": action, "change_class": "sensitive"}},
		policyByAction: {"required_approvals": 2, "match": map[string]any{"action": action}},
	}[kind]
	if err := p.eng.store.Mutate(p.t.Context(), p.tenant, func(sc store.Scope) error {
		if !p.policyRef.IsZero() {
			if err := sc.Policies().Delete(p.t.Context(), p.policyRef); err != nil {
				return err
			}
			p.policyRef = ""
		}
		if spec == nil {
			return nil
		}
		created, err := sc.Policies().Create(p.t.Context(), model.Policy{Name: kind + ": " + action, Kind: "approval", Enabled: true, Spec: spec})
		p.policyRef = created.ID
		return err
	}); err != nil {
		p.t.Fatal(err)
	}
}

// publish makes one publication, of a change of its own, as ana. The same op asks again.
func (p *publicationEngine) publish(place, effect, op string) (int, map[string]any) {
	p.t.Helper()
	return p.publishAs(p.ana, place, effect, op, op)
}

// publishAs makes the publication op of change as who, through its API route.
func (p *publicationEngine) publishAs(who publicationPerson, place, effect, op, change string) (int, map[string]any) {
	p.t.Helper()
	branch, commit := "olivares/"+change, cmp.Or(p.commit, publicationCommit(change))
	path := "/v1/m/gitpublish/targets/" + p.targets[place]
	switch effect {
	case effectShip:
		p.work.head = gp.LocalHead{Branch: branch, Commit: commit, Tree: publicationTree, Committed: true}
		return p.call(who.token, http.MethodPost, path+"/ships", map[string]any{"operation_id": op, "session_run": p.run, "message": "Change", "title": "Change", "base": "main"})
	case effectSessionPush, effectPush:
		body := map[string]any{"operation_id": op, "ref": "refs/heads/" + branch, "commit": commit, "tree": publicationTree}
		if effect == effectSessionPush {
			body["session_run"] = p.run
		}
		return p.call(who.token, http.MethodPost, path+"/pushes", body)
	case effectPull:
		p.host.branch(branch, commit)
		return p.call(who.token, http.MethodPost, path+"/pull-requests", map[string]any{"operation_id": op, "head_ref": branch, "base": "main", "commit": commit, "title": "Change"})
	case effectMerge, effectRebase:
		method := map[string]string{effectMerge: "merge", effectRebase: "rebase"}[effect]
		return p.call(who.token, http.MethodPost, path+"/merges", map[string]any{"operation_id": op, "number": p.host.pull(branch, commit), "expected_head": commit, "method": method})
	default:
		return p.call(who.token, http.MethodPost, path+"/issue-comments", map[string]any{"operation_id": op, "number": p.host.issue(op), "state": "completed"})
	}
}

// published asks for the publication again, now approved, and wants it on the host.
func (p *publicationEngine) published(place, effect, op string) {
	p.t.Helper()
	if code, out := p.publish(place, effect, op); code != http.StatusOK || p.host.writes(op) == 0 {
		p.t.Fatalf("approved, it answered %d %v and wrote %d times, want it published", code, out, p.host.writes(op))
	}
}

func (p *publicationEngine) approval(answer map[string]any) governance.Approval {
	p.t.Helper()
	ref, _ := answer["approval_id"].(string)
	out, err := p.eng.engineApprovals.Read(p.t.Context(), p.tenant, ref)
	if err != nil {
		p.t.Fatalf("read approval %q: %v", ref, err)
	}
	return out
}

func (p *publicationEngine) decide(who publicationPerson, ref string) int {
	p.t.Helper()
	code, _ := p.call(who.token, http.MethodPost, "/v1/m/governance/approvals/"+ref+"/decisions", map[string]any{"decision": "approve"})
	return code
}

func (p *publicationEngine) approve(ref string, people ...publicationPerson) {
	p.t.Helper()
	for i, who := range people {
		if code := p.decide(who, ref); code != http.StatusOK {
			p.t.Fatalf("approval %d of %s = %d, want 200", i+1, ref, code)
		}
	}
}

// waiting is the pending approvals of the effect's action.
func (p *publicationEngine) waiting(effect string) []governance.Approval {
	p.t.Helper()
	items, _, err := p.eng.engineApprovals.List(p.t.Context(), p.tenant, publicationAction[effect], nbPending, "")
	if err != nil {
		p.t.Fatal(err)
	}
	return items
}

func publicationRefusalCode(out map[string]any) string {
	detail, _ := out["error"].(map[string]any)
	code, _ := detail["code"].(string)
	return code
}

// publicationHost is a Git host with one repository, in memory. It counts the writes of
// each case by the branch, the pull request or the issue they were made on.
type publicationHost struct {
	mu      sync.Mutex
	refs    map[string]string
	pulls   []gp.Change
	issues  []string
	wrote   map[string]int
	open    int   // capabilities not released yet
	baseErr error // the answer for the base branch
}

func (h *publicationHost) Mint(context.Context, gp.Effect) (gp.Token, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open++
	return gp.NewToken(gp.NewSecret("memory")), nil
}

func (h *publicationHost) Release(context.Context, gp.Token) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open--
	return nil
}

func (h *publicationHost) Ref(_ context.Context, _ gp.Token, branch string) (gp.RefObservation, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if branch == "main" && h.baseErr != nil {
		return gp.RefObservation{}, h.baseErr
	}
	if sha, ok := h.refs[branch]; ok {
		return gp.RefObservation{State: gp.RefPresent, SHA: sha}, nil
	}
	return gp.RefObservation{State: gp.RefNotFoundOrHidden}, nil
}

func (h *publicationHost) Branch(_ context.Context, _ gp.Token, branch string) (gp.BranchInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, exists := h.refs[branch]
	return gp.BranchInfo{Default: "main", Exists: exists}, nil
}

func (h *publicationHost) CommitTree(context.Context, gp.Token, string) (string, error) {
	return publicationTree, nil
}

func (h *publicationHost) OpenChanges(_ context.Context, _ gp.Token, head, base string) ([]gp.Change, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []gp.Change
	for _, c := range h.pulls {
		if c.Open && c.HeadRef == head && c.BaseRef == base {
			out = append(out, c)
		}
	}
	return out, nil
}

func (h *publicationHost) GetChange(_ context.Context, _ gp.Token, number int) (gp.Change, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if number < 1 || number > len(h.pulls) {
		return gp.Change{}, gp.ErrLookupIncomplete
	}
	return h.pulls[number-1], nil
}

func (h *publicationHost) CreateChange(_ context.Context, _ gp.Token, s gp.ChangeSpec) (gp.Change, gp.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.wrote[s.Head]++
	c := gp.Change{Number: len(h.pulls) + 1, Open: true, HeadRef: s.Head, HeadSHA: h.refs[s.Head], BaseRef: s.Base}
	h.pulls = append(h.pulls, c)
	return c, gp.Result{Class: gp.Applied}
}

func (h *publicationHost) MergeChange(_ context.Context, _ gp.Token, number int, sha, _ string) (gp.MergeOutcome, gp.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := &h.pulls[number-1]
	if c.HeadSHA != sha {
		return gp.MergeOutcome{}, gp.Result{Class: gp.Rejected, Reason: "head_mismatch"}
	}
	h.wrote[c.HeadRef]++
	c.Open, c.Merged, c.MergeCommitSHA = false, true, hexSHA("merge\x00" + sha)[:40]
	return gp.MergeOutcome{Merged: true, MergeCommitSHA: c.MergeCommitSHA}, gp.Result{Class: gp.Applied}
}

func (h *publicationHost) CreateComment(_ context.Context, _ gp.Token, s gp.CommentSpec) (gp.Comment, gp.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.wrote["olivares/"+h.issues[s.Number-1]]++
	return gp.Comment{ID: strconv.Itoa(s.Number), Body: s.Body}, gp.Result{Class: gp.Applied}
}

func (h *publicationHost) ListComments(context.Context, gp.Token, int) ([]gp.Comment, error) {
	return nil, nil
}

func (h *publicationHost) PushTarget(gp.Token) (string, string, gp.Secret) {
	return "https://git.example.test/acme/widgets.git", "https", gp.NewSecret("")
}

// writes is how many times the case op wrote on the host.
func (h *publicationHost) writes(op string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.wrote["olivares/"+op]
}

func (h *publicationHost) capabilities() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open
}

func (h *publicationHost) failBase(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.baseErr = err
}

func (h *publicationHost) branch(name, commit string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refs[name] = commit
}

// pull is the number of the open pull request of head, opened the first time it is asked.
func (h *publicationHost) pull(head, commit string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.pulls {
		if c.HeadRef == head {
			return c.Number
		}
	}
	h.refs[head] = commit
	h.pulls = append(h.pulls, gp.Change{Number: len(h.pulls) + 1, Open: true, HeadRef: head, HeadSHA: commit, BaseRef: "main"})
	return len(h.pulls)
}

// issue is the number of the case's issue.
func (h *publicationHost) issue(op string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i := slices.Index(h.issues, op); i >= 0 {
		return i + 1
	}
	h.issues = append(h.issues, op)
	return len(h.issues)
}

type publicationCustody struct{ host *publicationHost }

func (c publicationCustody) CredentialBinding(_ context.Context, _ model.TenantID, _ model.ID, id string) (gitpublish.CredentialBinding, error) {
	return gitpublish.CredentialBinding{ID: id, Version: 1, Host: "github", AllowedOwners: []string{"acme"}}, nil
}

func (c publicationCustody) RepositoryBinding(_ context.Context, _ model.TenantID, _ model.ID, id string) (gitpublish.RepositoryBinding, error) {
	return gitpublish.RepositoryBinding{ID: id, Version: 1, RepoID: "R_1", Owner: "acme", Name: "widgets", LocalPath: "/srv/olivares/gitpublish/r1.git"}, nil
}

func (c publicationCustody) OpenHost(context.Context, model.TenantID, gitpublish.CredentialBinding, gitpublish.RepositoryBinding) (gp.Host, error) {
	return c.host, nil
}

// publicationGit is the managed repository: it holds every commit asked for and answers
// the paths a change touches as the case says.
type publicationGit struct {
	host    *publicationHost
	mu      sync.Mutex
	changed []string
	err     error
}

func (g *publicationGit) answer(changed []string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.changed, g.err = changed, err
}

func (g *publicationGit) CommitTree(context.Context, string, string) (string, error) {
	return publicationTree, nil
}

func (g *publicationGit) PathsChanged(context.Context, string, string, string, []string) (bool, error) {
	return false, nil
}

func (g *publicationGit) ChangedPaths(context.Context, string, string, string, bool) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.changed, g.err
}

func (g *publicationGit) ReplayedPaths(ctx context.Context, repo, from, to string) ([]string, error) {
	return g.ChangedPaths(ctx, repo, from, to, true)
}

func (g *publicationGit) Fetch(context.Context, string, string, string) error { return nil }

func (g *publicationGit) RemoteHeads(context.Context, gp.RemoteRef) ([]string, error) {
	return []string{publicationBase}, nil
}

func (g *publicationGit) Push(_ context.Context, r gp.PushRequest) (gp.Result, error) {
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	branch := strings.TrimPrefix(r.Ref, "refs/heads/")
	g.host.refs[branch] = r.Commit
	g.host.wrote[branch]++
	return gp.Result{Class: gp.Applied}, nil
}

// managedRepository is publicationGit with a repository on disk: the product's own Git reads
// there what a commit changes.
type managedRepository struct {
	*publicationGit
	x    *gp.Executor
	path string
}

func (g managedRepository) ChangedPaths(ctx context.Context, _, from, to string, sinceMergeBase bool) ([]string, error) {
	return g.x.ChangedPaths(ctx, g.path, from, to, sinceMergeBase)
}

func (g managedRepository) ReplayedPaths(ctx context.Context, _, from, to string) ([]string, error) {
	return g.x.ReplayedPaths(ctx, g.path, from, to)
}

// publicationWork is one session run and its folder: launcher started it, and head is what
// a ship commits.
type publicationWork struct {
	run      string
	launcher model.ID
	head     gp.LocalHead
}

func (w *publicationWork) CommitRun(context.Context, auth.Principal, model.TenantID, model.ID, string, string) (gp.LocalHead, error) {
	return w.head, nil
}

func (w *publicationWork) ReadRunWorkspacePath(_ context.Context, _ model.TenantID, _ model.ID, run string) (string, error) {
	if run != w.run {
		return "", store.ErrNotFound
	}
	return "/srv/olivares/session", nil
}

func (w *publicationWork) ReachesRun(_ context.Context, _ model.TenantID, _ model.ID, run string, person model.ID, _ func(context.Context) (bool, error)) (model.ID, error) {
	if run != w.run || person != w.launcher {
		return "", store.ErrNotFound
	}
	return w.launcher, nil
}
