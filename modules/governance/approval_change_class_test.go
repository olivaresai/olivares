// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// storePolicy writes an approval policy straight to the store and returns its id:
// authoring one that raises a tier or a quorum, or matches by change class, is a
// Business act, but a stored one is honored by the engine whichever edition wrote it.
func storePolicy(t *testing.T, h *harness, tenant model.TenantID, name string, spec map[string]any) string {
	t.Helper()
	var id string
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		p, err := sc.Policies().Create(context.Background(), model.Policy{Name: name, Kind: "approval", Enabled: true, Spec: spec})
		id = p.ID.String()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatalf("stored policy %q has no id", name)
	}
	return id
}

func requestPublication(t *testing.T, service *governance.EngineApprovals, tenant model.TenantID, p auth.Principal, ref, launcher string, class governance.ChangeClassification) governance.Approval {
	t.Helper()
	out, err := service.Request(context.Background(), tenant, p, governance.ApprovalRequest{
		Action: "gitpublish.push", SubjectKind: "gitpublish.target", SubjectRef: ref, SessionRef: p.SessionIdentity,
		LaunchedBy: launcher, ChangeClass: class.Class, ChangePaths: class.Paths,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A policy that matches the class raises the quorum of a sensitive change and
// leaves a docs-only one at one person; the class and its paths ride the card
// and the ledger entry.
func TestApprovalPolicyByChangeClassRaisesTheQuorumOfASensitiveChange(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-quorum")
	_, second := h.roleUser(admin, tenant, "second@x.io", "admin")
	principal := cancellationSession(t, h, tenant, admin, "quorum")
	storePolicy(t, h, tenant, "sensitive publications need two", map[string]any{
		"required_approvals": 2, "match": map[string]any{"action": "gitpublish.push", "change_class": "sensitive"},
	})
	service := h.gov.EngineApprovals()

	sensitive := requestPublication(t, service, tenant, principal, "a", "", governance.ChangeClassification{
		Class: "sensitive", Paths: []string{".github/workflows/ci.yml"}})
	if sensitive.RequiredApprovals != 2 || sensitive.ChangeClass != "sensitive" || !reflect.DeepEqual(sensitive.ChangePaths, []string{".github/workflows/ci.yml"}) {
		t.Fatalf("sensitive request = required %d class %q paths %q, want 2 sensitive [.github/workflows/ci.yml]", sensitive.RequiredApprovals, sensitive.ChangeClass, sensitive.ChangePaths)
	}
	if r := h.decide(admin, tenant, sensitive.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "pending" {
		t.Fatalf("first of two approvals = %d %s, want pending", r.code, r.raw)
	}
	if r := h.decide(second, tenant, sensitive.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("second approval = %d %s, want approved", r.code, r.raw)
	}

	docs := requestPublication(t, service, tenant, principal, "b", "", governance.ChangeClassification{Class: "docs_only", Paths: []string{"README.md"}})
	if docs.RequiredApprovals != 1 || docs.PolicyRef != "" {
		t.Fatalf("docs_only request = required %d policy %q, want 1 and no policy", docs.RequiredApprovals, docs.PolicyRef)
	}
	if r := h.decide(admin, tenant, docs.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("one approval of a docs_only change = %d %s, want approved", r.code, r.raw)
	}
	// A request no one classified is governed as before.
	plain := requestPublication(t, service, tenant, principal, "c", "", governance.ChangeClassification{})
	if plain.RequiredApprovals != 1 || plain.ChangeClass != "" {
		t.Fatalf("unclassified request = required %d class %q, want 1 and none", plain.RequiredApprovals, plain.ChangeClass)
	}

	if r := h.do("GET", govPath+"/approvals/"+sensitive.ID, admin, nil, tenantHdr(tenant)); r.code != http.StatusOK || r.body["change_class"] != "sensitive" {
		t.Fatalf("approval read = %d %s, want the class on the card", r.code, r.raw)
	}
}

// A policy may require someone other than the launcher: the launcher's own
// decision is refused and another person's stands.
func TestApprovalPolicyCanExcludeTheLauncher(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-launcher")
	_, other := h.roleUser(admin, tenant, "other@x.io", "admin")
	principal := cancellationSession(t, h, tenant, admin, "launcher")
	launcher, err := h.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	storePolicy(t, h, tenant, "not the launcher", map[string]any{
		"require_other_than_launcher": true, "match": map[string]any{"action": "gitpublish.push", "change_class": "sensitive"},
	})
	service := h.gov.EngineApprovals()

	sensitive := requestPublication(t, service, tenant, principal, "a", launcher.Actor(), governance.ChangeClassification{
		Class: "sensitive", Paths: []string{"go.mod"}})
	if r := h.decide(admin, tenant, sensitive.ID, "approve"); r.code != http.StatusForbidden {
		t.Fatalf("the launcher deciding a sensitive change = %d %s, want 403", r.code, r.raw)
	}
	if r := h.decide(other, tenant, sensitive.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("another person deciding = %d %s, want approved", r.code, r.raw)
	}
	// The launcher may still reject their own session's change: rejecting is the
	// safe direction.
	again := requestPublication(t, service, tenant, principal, "r", launcher.Actor(), governance.ChangeClassification{Class: "sensitive", Paths: []string{"go.mod"}})
	if r := h.decide(admin, tenant, again.ID, "reject"); r.code != http.StatusOK || r.body["status"] != "rejected" {
		t.Fatalf("the launcher rejecting a sensitive change = %d %s, want rejected", r.code, r.raw)
	}
	// The same launcher still decides a change the policy does not name.
	docs := requestPublication(t, service, tenant, principal, "b", launcher.Actor(), governance.ChangeClassification{Class: "docs_only", Paths: []string{"README.md"}})
	if r := h.decide(admin, tenant, docs.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("the launcher deciding a docs_only change = %d %s, want approved", r.code, r.raw)
	}
}

// One decision names the policy that governs a publication, a person's or an agent's. It reads
// the changed paths only when a policy that governs the publication decides by them, and once.
func TestReviewPublicationDecidesByWhatTheChangeTouches(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-review")
	service := h.gov.EngineApprovals()
	const push, pull, merge = "gitpublish.push", "gitpublish.pull_request", "gitpublish.merge"
	const target, folder = "gitpublish.target", "gitpublish.folder"
	expect := func(what, action, subject string, paths []string, policy, class string, decided []string, reads int) {
		t.Helper()
		read := 0
		got, err := service.ReviewPublication(context.Background(), tenant, governance.Publication{Action: action, SubjectKind: subject,
			Changes: func(context.Context) ([]string, error) { read++; return paths, nil }})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got.Policy != policy || got.Change.Class != class || !reflect.DeepEqual(got.Change.Paths, decided) || read != reads {
			t.Fatalf("%s = policy %q class %q paths %q, read %d times; want policy %q class %q paths %q, read %d times",
				what, got.Policy, got.Change.Class, got.Change.Paths, read, policy, class, decided, reads)
		}
	}
	infra := []string{"infra/main.tf", "README.md"}
	expect("no policy", push, target, infra, "", "", nil, 0)
	quorum := storePolicy(t, h, tenant, "plain quorum", map[string]any{"required_approvals": 2, "match": map[string]any{"action": push}})
	expect("a policy that does not look at the change", push, target, infra, quorum, "", nil, 0)

	folders := storePolicy(t, h, tenant, "folders alone", map[string]any{
		"required_approvals": 2, "match": map[string]any{"action": pull, "subject_kind": folder, "change_class": "sensitive"}})
	expect("a class policy of another subject", pull, target, []string{"go.mod"}, "", "", nil, 0)
	expect("a class policy of this subject", pull, folder, []string{"go.mod"}, folders, "sensitive", []string{"go.mod"}, 1)
	exclusion := storePolicy(t, h, tenant, "exclusion alone", map[string]any{"require_other_than_launcher": true, "match": map[string]any{"action": merge}})
	expect("a policy that excludes the launcher", merge, target, []string{"main.go"}, exclusion, "code", []string{"main.go"}, 1)

	two := storePolicy(t, h, tenant, "infra is sensitive", map[string]any{
		"required_approvals": 2, "match": map[string]any{"action": push, "change_class": "sensitive"}, "sensitive_paths": []string{"infra/**"}})
	expect("a path the tenant names", push, target, infra, two, "sensitive", []string{"infra/main.tf"}, 1)
	// A tenant's globs are added to the defaults, never taken from them.
	expect("a path of the defaults", push, target, []string{"go.mod"}, two, "sensitive", []string{"go.mod"}, 1)
	expect("a change of another class", push, target, []string{"README.md"}, quorum, "docs_only", []string{"README.md"}, 1)
	expect("a change of no path", push, target, nil, quorum, "docs_only", []string{}, 1)
	// The tenant's globs belong to the action their policy governs.
	expect("a path the tenant names for another action", merge, target, infra, exclusion, "code", []string{"infra/main.tf"}, 1)
}

// A publication a policy decides by its paths has no answer while they cannot be read. The
// weaker policy that names no class is there to be chosen, and never is.
func TestReviewPublicationRefusesPathsItCannotRead(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-unread")
	service := h.gov.EngineApprovals()
	storePolicy(t, h, tenant, "one approval", map[string]any{"required_approvals": 1, "match": map[string]any{"action": "gitpublish.push"}})
	storePolicy(t, h, tenant, "sensitive two", map[string]any{"required_approvals": 2, "match": map[string]any{"action": "gitpublish.push", "change_class": "sensitive"}})
	refused := func(what string, want error, changes func(context.Context) ([]string, error)) {
		t.Helper()
		got, err := service.ReviewPublication(context.Background(), tenant, governance.Publication{
			Action: "gitpublish.push", SubjectKind: "gitpublish.target", Changes: changes})
		if err == nil || (want != nil && !errors.Is(err, want)) || !reflect.DeepEqual(got, governance.PublicationReview{}) {
			t.Fatalf("%s = %+v, %v; want no review and the error %v", what, got, err, want)
		}
	}
	unread := errors.New("the host did not answer")
	refused("paths that cannot be read", unread, func(context.Context) ([]string, error) { return []string{"README.md"}, unread })
	refused("paths nothing reads", nil, nil)
	storePolicy(t, h, tenant, "unreadable", map[string]any{"required_approvals": "invalid integer"})
	refused("a policy that cannot be read", nil, func(context.Context) ([]string, error) {
		t.Error("the paths were read for policies that cannot be")
		return nil, nil
	})
}

// The policies are those of the person the approval request is for: a session's publication is
// governed by its launcher's.
func TestReviewPublicationSelectsTheLaunchersPolicies(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-person")
	launcher, err := h.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	resolver := &launcherPolicy{user: launcher.UserID.String(), action: "gitpublish.push"}
	governance.WithPolicyResolver(resolver)(h.gov)
	principal := cancellationSession(t, h, tenant, admin, "person")
	service := h.gov.EngineApprovals()
	got, err := service.ReviewPublication(context.Background(), tenant, governance.Publication{
		Action: "gitpublish.push", SubjectKind: "gitpublish.target", SessionRef: principal.SessionIdentity, LaunchedBy: launcher.Actor()})
	if err != nil || got.Policy == "" {
		t.Fatalf("review of the launcher's session = %+v, %v; want the launcher's policy", got, err)
	}
	if asked := requestPublication(t, service, tenant, principal, "person", launcher.Actor(), governance.ChangeClassification{}); asked.PolicyRef == "" {
		t.Fatalf("the request that follows is governed by %q, want the launcher's policy too", asked.PolicyRef)
	}
	for _, user := range resolver.asked {
		if user != resolver.user {
			t.Fatalf("policies selected for %q, want the launcher %q", user, resolver.user)
		}
	}
}

// An automation has no person behind it, so every policy of the organization governs what it
// publishes, also when the change comes from a person's session: neither the review, nor the
// request, nor its decision looks at that person's policies alone.
func TestReviewPublicationOfAnAutomationAsksEveryPolicy(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-automation")
	_, other := h.roleUser(admin, tenant, "other@x.io", "admin")
	launcher, err := h.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	everyone := storePolicy(t, h, tenant, "two for a sensitive change", map[string]any{
		"required_approvals": 2, "match": map[string]any{"action": "gitpublish.push", "change_class": "sensitive"},
	})
	resolver := &launcherPolicy{user: launcher.UserID.String(), action: "gitpublish.push"}
	governance.WithPolicyResolver(resolver)(h.gov)
	service := h.gov.EngineApprovals()
	got, err := service.ReviewPublication(context.Background(), tenant, governance.Publication{
		Action: "gitpublish.push", SubjectKind: "gitpublish.target", LaunchedBy: launcher.Actor(),
		Changes: func(context.Context) ([]string, error) { return []string{"go.mod"}, nil }})
	if err != nil || got.Policy != everyone || got.Change.Class != "sensitive" {
		t.Fatalf("review of an automation's publication = %+v, %v; want the policy %q and a sensitive change", got, err, everyone)
	}
	asked := requestPublication(t, service, tenant, auth.Principal{}, "a", launcher.Actor(), got.Change)
	if asked.PolicyRef != everyone || asked.RequiredApprovals != 2 || asked.LaunchedBy != launcher.Actor() {
		t.Fatalf("the request that follows = policy %q, %d approvals, launched by %q; want %q, 2 and %q", asked.PolicyRef, asked.RequiredApprovals, asked.LaunchedBy, everyone, launcher.Actor())
	}
	if r := h.decide(other, tenant, asked.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "pending" {
		t.Fatalf("the first of two approvals = %d %s, want pending", r.code, r.raw)
	}
	for _, user := range resolver.asked {
		if user != "" {
			t.Fatalf("policies selected for %q, want nobody's alone (all: %q)", user, resolver.asked)
		}
	}
}

// A classified publication keeps who launched the session it comes from even when a person asks
// for it, so a policy that requires someone else holds there too. A request nothing classified
// names no session's launcher.
func TestAClassifiedRequestOfAPersonNamesTheLauncher(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-person-launcher")
	_, other := h.roleUser(admin, tenant, "other@x.io", "admin")
	launcher, err := h.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	storePolicy(t, h, tenant, "not the launcher", map[string]any{
		"require_other_than_launcher": true, "match": map[string]any{"action": "gitpublish.push", "change_class": "sensitive"},
	})
	service := h.gov.EngineApprovals()
	sensitive := requestPublication(t, service, tenant, auth.Principal{}, "a", launcher.Actor(), governance.ChangeClassification{Class: "sensitive", Paths: []string{"go.mod"}})
	if sensitive.SessionRef != "" || sensitive.LaunchedBy != launcher.Actor() {
		t.Fatalf("classified request = session %q launched by %q, want no session and %q", sensitive.SessionRef, sensitive.LaunchedBy, launcher.Actor())
	}
	if r := h.decide(admin, tenant, sensitive.ID, "approve"); r.code != http.StatusForbidden || !strings.Contains(r.raw, "launched this session") {
		t.Fatalf("the launcher approving their session's change = %d %s, want the 403 that names who launched the session", r.code, r.raw)
	}
	if r := h.decide(other, tenant, sensitive.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("another person approving = %d %s, want approved", r.code, r.raw)
	}
	if plain := requestPublication(t, service, tenant, auth.Principal{}, "b", launcher.Actor(), governance.ChangeClassification{}); plain.LaunchedBy != "" {
		t.Fatalf("an unclassified request that names no session was launched by %q, want nobody", plain.LaunchedBy)
	}
}

// A policy that names a class that does not exist, or a glob that cannot
// match a repository path, is malformed in either edition.
func TestApprovalPolicyByChangeClassIsValidated(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-authoring")
	for name, spec := range map[string]map[string]any{
		"unknown class":    {"match": map[string]any{"change_class": "everything"}},
		"absolute glob":    {"sensitive_paths": []string{"/etc/passwd"}},
		"parent glob":      {"sensitive_paths": []string{"../x"}},
		"unclosed bracket": {"sensitive_paths": []string{"[a"}},
		"empty glob":       {"sensitive_paths": []string{""}},
		"too many stars":   {"sensitive_paths": []string{"**/**/**/x"}},
	} {
		r := h.do("POST", govPath+"/policies", admin, map[string]any{"name": "p", "kind": "approval", "enabled": true, "spec": spec}, tenantHdr(tenant))
		if r.code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, r.code, r.raw)
		}
	}
}

// A policy that names the class governs a change of that class in place of one
// that names none, whatever order they were stored in; a change of any other
// class, and one no one classified, keeps the policy that names none. The
// exclusion of the launcher is the exception: it is the sum of the policies.
func TestApprovalPolicyThatNamesTheClassIsPreferredAndExclusionAdds(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "class-precedence")
	_, other := h.roleUser(admin, tenant, "other@x.io", "admin")
	principal := cancellationSession(t, h, tenant, admin, "precedence")
	launcher, err := h.authr.Authenticate(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	// The class policy is stored first and the generic one after it, then a
	// second class policy for another class.
	storePolicy(t, h, tenant, "sensitive two", map[string]any{"required_approvals": 2, "match": map[string]any{"action": "gitpublish.push", "change_class": "sensitive"}})
	storePolicy(t, h, tenant, "generic three and not the launcher", map[string]any{"required_approvals": 3, "require_other_than_launcher": true, "match": map[string]any{"action": "gitpublish.push"}})
	storePolicy(t, h, tenant, "docs one", map[string]any{"required_approvals": 1, "match": map[string]any{"action": "gitpublish.push", "change_class": "docs_only"}})
	service := h.gov.EngineApprovals()
	want := map[string]int64{"sensitive": 2, "docs_only": 1, "code": 3, "": 3}
	for class, required := range want {
		paths := []string{"x"}
		if class == "" {
			paths = nil
		}
		got := requestPublication(t, service, tenant, principal, "ref-"+class, launcher.Actor(), governance.ChangeClassification{Class: class, Paths: paths})
		if got.RequiredApprovals != required {
			t.Errorf("class %q needs %d approvals, want %d (policy %s)", class, got.RequiredApprovals, required, got.PolicyRef)
		}
	}
	// A docs_only change is governed by its own policy for the quorum and still
	// by the generic one for the launcher.
	docs := requestPublication(t, service, tenant, principal, "docs-launcher", launcher.Actor(), governance.ChangeClassification{Class: "docs_only", Paths: []string{"README.md"}})
	if r := h.decide(admin, tenant, docs.ID, "approve"); r.code != http.StatusForbidden {
		t.Fatalf("the launcher approving a docs_only change = %d %s, want 403 from the generic policy", r.code, r.raw)
	}
	if r := h.decide(other, tenant, docs.ID, "approve"); r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("another person approving = %d %s, want approved with the docs_only quorum of one", r.code, r.raw)
	}
}
