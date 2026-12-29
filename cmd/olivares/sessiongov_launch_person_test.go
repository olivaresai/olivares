// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A privileged launch is its person's, whether they started it signed in or with an API
// token of their own: the approval policy of that person governs it, and a policy that
// requires someone else keeps that person from approving it. The launch, its gate, the
// queue and the decisions are the real ones; only the runner starts no program.

type personLaunch struct {
	*harness
	tenant  model.TenantID
	person  string            // the launcher's user id
	session string            // the launcher, signed in
	start   map[string]string // how the launch is started: the credential it carries
	profile string
}

func newPersonLaunch(t *testing.T) personLaunch {
	t.Helper()
	h := newHarnessWithRecorder(t, nil, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	h.set.gov.UseApprovalCapacity(h.authr.ApprovalCapacity)
	m := h.set.sessions
	// What boot binds for a launch that waits: whose standing its save reads, and the
	// credential it is asked with, which is checked again once it is approved.
	m.UseStanding(h.authr)
	h.set.sessionDependencies.QueuedCredentialCapture = h.authr.BindQueuedCredential
	h.set.sessionDependencies.QueuedLaunchAuthorization = func(ctx context.Context, tenant model.TenantID, credential auth.QueuedCredential, runID string, workspace model.ID) (auth.Principal, error) {
		return authorizeQueuedSessionLaunch(ctx, h.authr, auth.NewAuthorizer(h.set.gov.RequestEvaluator(), auth.WithScopedGrants(h.set.gov.ScopedGrants())), tenant, credential, runID, workspace)
	}
	sessions.WithRunner(approvalProjectionRunner{})(m)
	m.UseExecutionEnvironmentRef("person-launch-test")
	sessions.WithLaunchGate(&sessionLaunchGate{bridge: localDefaultBridge(t, h, h.h), log: discardLog()})(m)

	l := personLaunch{harness: h, tenant: model.TenantID(h.tenantA)}
	l.person, l.session = h.createApprover(t, "launcher@person-launch.test")
	launcher, err := h.authr.Authenticate(t.Context(), l.session)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := h.authr.IssueToken(t.Context(), launcher, auth.TokenSpec{Name: "own", BoundTenant: l.tenant, Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	l.start = map[string]string{"signed in": l.session, "with their API token": token}

	var profile struct {
		Ref string `json:"profile_ref"`
	}
	if code := h.reqInto(http.MethodPost, "/v1/m/sessions/provider-profiles", h.adminToken, h.tenantA, map[string]any{
		"driver": "claude", "auth_source": "provider_account_home", "config_home": t.TempDir(), "user_home": t.TempDir(),
	}, &profile); code != http.StatusCreated {
		t.Fatalf("profile = %d", code)
	}
	shareProfile(t, h.st, l.tenant, profile.Ref)
	l.profile = profile.Ref
	return l
}

// launch starts a session that runs tools without asking, which waits for a human, and
// returns its approval.
func (l personLaunch) launch(t *testing.T, credential string) governance.Approval {
	t.Helper()
	var run struct {
		Ref         string `json:"run_ref"`
		State       string `json:"state"`
		ApprovalRef string `json:"approval_ref"`
	}
	code, raw := l.req(http.MethodPost, "/v1/m/sessions/runs", credential, l.tenantA, map[string]any{
		"transport": "stream-json", "permission_mode": "dontAsk", "isolation": "native", "provider_profile_ref": l.profile,
	})
	if err := json.Unmarshal(raw, &run); err != nil || code != http.StatusAccepted || run.State != "waiting_approval" || run.ApprovalRef == "" {
		t.Fatalf("privileged launch = %d %s (%v), want one that waits for approval", code, raw, err)
	}
	t.Cleanup(func() { l.req(http.MethodPost, "/v1/m/sessions/runs/"+run.Ref+"/stop", l.adminToken, l.tenantA, nil) })
	approval, err := l.set.gov.EngineApprovals().Read(t.Context(), l.tenant, run.ApprovalRef)
	if err != nil {
		t.Fatal(err)
	}
	return approval
}

// personApprovalPolicies selects one person's own approval policy, as the policy of their
// department or group is selected, and leaves everyone else the organization's.
type personApprovalPolicies struct {
	person string
	policy model.Policy
}

func (p personApprovalPolicies) ApprovalPolicies(_ context.Context, _ store.Scope, person string) ([]model.Policy, bool, error) {
	if person != p.person {
		return nil, false, nil
	}
	return []model.Policy{p.policy}, true, nil
}

func (personApprovalPolicies) DLPRules(context.Context, store.Scope, string) ([]model.Record, bool, error) {
	return nil, false, nil
}

func TestALaunchIsGovernedByItsPersonsApprovalPolicy(t *testing.T) {
	l := newPersonLaunch(t)
	if code, raw := l.req(http.MethodPost, "/v1/m/governance/policies", l.adminToken, l.tenantA, map[string]any{
		"name": "one for the organization", "kind": "approval", "enabled": true,
		"spec": map[string]any{"required_approvals": 1, "match": map[string]any{"action": sessionLaunchAction}},
	}); code != http.StatusCreated {
		t.Fatalf("the organization's policy = %d %s", code, raw)
	}
	two := model.Policy{BaseFields: model.BaseFields{ID: model.NewID()}, Name: "two for the department", Kind: "approval", Enabled: true,
		Spec: map[string]any{"required_approvals": 2, "match": map[string]any{"action": sessionLaunchAction}}}
	governance.WithPolicyResolver(personApprovalPolicies{person: l.person, policy: two})(l.set.gov)

	for how, credential := range l.start {
		t.Run(how, func(t *testing.T) {
			approval := l.launch(t, credential)
			if approval.RequiredApprovals != 2 || approval.PolicyRef != two.ID.String() {
				t.Errorf("the launch asks for %d approvals under policy %s, want the 2 of its person's policy %s",
					approval.RequiredApprovals, approval.PolicyRef, two.ID)
			}
			if code, raw := l.decide(t, l.adminToken, approval.ID, "approve"); code != http.StatusOK || !strings.Contains(string(raw), `"status":"pending"`) {
				t.Errorf("the first approval = %d %s, want the launch still waiting for the second", code, raw)
			}
		})
	}
}

func TestALauncherCannotApproveTheirLaunchWhereSomeoneElseMust(t *testing.T) {
	l := newPersonLaunch(t)
	// Stored as Olivares AI Business stores it; every edition holds the stored rule.
	if err := l.st.Mutate(t.Context(), l.tenant, func(sc store.Scope) error {
		_, err := sc.Policies().Create(t.Context(), model.Policy{Name: "someone else approves", Kind: "approval", Enabled: true, Spec: map[string]any{
			"required_approvals": 1, "require_other_than_launcher": true, "match": map[string]any{"action": sessionLaunchAction}}})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for how, credential := range l.start {
		t.Run(how, func(t *testing.T) {
			approval := l.launch(t, credential)
			if code, raw := l.decide(t, l.session, approval.ID, "approve"); code != http.StatusForbidden || !strings.Contains(string(raw), "the person who launched this session cannot approve") {
				t.Errorf("the launcher approving their own launch = %d %s, want 403", code, raw)
			}
			if code, raw := l.decide(t, l.adminToken, approval.ID, "approve"); code != http.StatusOK || !strings.Contains(string(raw), `"status":"approved"`) {
				t.Errorf("another administrator approving it = %d %s, want approved", code, raw)
			}
		})
	}
}

// Whatever credential carries a launch, its approval names the person behind it. One that no
// person is behind keeps the actor that names it.
func TestALaunchApprovalNamesThePersonBehindTheLaunch(t *testing.T) {
	person, credential, subject := model.NewID(), model.NewID(), model.NewID()
	for name, tc := range map[string]struct {
		launcher auth.Principal
		actor    string
		want     string
	}{
		"a signed-in person":                         {auth.Principal{Kind: auth.KindUser, UserID: person, CredID: credential}, "user:" + person.String(), "user:" + person.String()},
		"a person's API token":                       {auth.Principal{Kind: auth.KindToken, UserID: person, CredID: credential}, "token:" + credential.String(), "user:" + person.String()},
		"a session of a person":                      {auth.Principal{Kind: auth.KindToken, UserID: person, CredID: credential, SessionIdentity: "osn_parent"}, "token:" + credential.String(), "user:" + person.String()},
		"a token that acts for another person":       {auth.Principal{Kind: auth.KindToken, UserID: person, CredID: credential}.WithActAs(subject), "token:" + credential.String(), "user:" + subject.String()},
		"a session of a token that acts for another": {auth.Principal{Kind: auth.KindToken, UserID: person, CredID: credential, SessionIdentity: "osn_parent"}.WithActAs(subject), "token:" + credential.String(), "user:" + subject.String()},
		"an API token of nobody":                     {auth.Principal{Kind: auth.KindToken, CredID: credential}, "token:" + credential.String(), "token:" + credential.String()},
		"a launch without a principal":               {auth.Principal{}, "agent:nightly", "agent:nightly"},
	} {
		t.Run(name, func(t *testing.T) {
			bridge := &pinBridge{ref: "appr-1", status: nbPending}
			g := &sessionLaunchGate{bridge: bridge}
			intent := sessions.LaunchIntent{RunRef: "run-person", PermissionMode: "dontAsk", Actor: tc.actor, LauncherPrincipal: tc.launcher}
			if _, dec, ok := g.gateCriticalLaunch(t.Context(), model.TenantID("t"), intent, "that runs tools without asking"); ok || dec.DeniedStatus != http.StatusAccepted {
				t.Fatalf("launch = ok:%v %+v, want one that waits for approval", ok, dec)
			}
			if !slices.Equal(bridge.requesters, []string{tc.want}) {
				t.Errorf("the approval names %q, want %q", bridge.requesters, tc.want)
			}
			// The session's tool calls and secret requests name the same person as its launch.
			if !tc.launcher.UserID.IsZero() && managedMCPLauncher(tc.launcher) != tc.want {
				t.Errorf("a tool call of the session names %q, its launch %q", managedMCPLauncher(tc.launcher), tc.want)
			}
		})
	}
}
