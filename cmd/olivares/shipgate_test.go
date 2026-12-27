// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/gitpublish"
	"github.com/olivaresai/olivares/modules/governance"
)

type fakeShipPolicy struct {
	ref    string
	change governance.ChangeClassification
	err    error
	asked  *governance.Publication
}

func (p fakeShipPolicy) ReviewPublication(_ context.Context, _ model.TenantID, pub governance.Publication) (governance.PublicationReview, error) {
	if p.asked != nil {
		*p.asked = pub
	}
	return governance.PublicationReview{Policy: p.ref, Change: p.change}, p.err
}

type fakeShipBridge struct {
	status, ref string
	err         error
	granted     bool
	replay      bool
	consumeErr  error
	gated       int
	consumed    []string
	requestedBy string
	plan        string
	reason      string
	change      approvalcore.Change
}

func (b *fakeShipBridge) GateUnspentForChange(_ context.Context, _ model.TenantID, _, _, _, plan, reason, requestedBy string, change approvalcore.Change) (string, string, string, error) {
	b.gated++
	b.plan, b.reason, b.requestedBy, b.change = plan, reason, requestedBy, change
	return b.ref, b.status, "", b.err
}

func (b *fakeShipBridge) ConsumeApproval(_ context.Context, _ model.TenantID, ref, consumer, _ string) (bool, bool, error) {
	b.consumed = append(b.consumed, ref+"|"+consumer)
	return b.granted, b.replay, b.consumeErr
}

func TestShipGateAsksTheTenantsPolicyBeforeAnyPerson(t *testing.T) {
	req := gitpublish.GateRequest{Action: "gitpublish.push", SubjectKind: "gitpublish.target", SubjectRef: "t1", PlanHash: "p", RequestedBy: "user:u1", ConsumerID: "op-1"}
	policy := fakeShipPolicy{ref: "pol"}
	for name, tc := range map[string]struct {
		policy      fakeShipPolicy
		bridge      fakeShipBridge
		want        string
		wantErr     bool
		gated       int
		wantConsume []string
	}{
		"no policy asks for review: granted, nobody is asked": {want: gitpublish.GateGranted},
		"a policy asks and nobody decided yet":                {policy: policy, bridge: fakeShipBridge{status: nbPending, ref: "a1"}, want: gitpublish.GatePending, gated: 1},
		"a second person approved: the grant is spent once": {policy: policy, bridge: fakeShipBridge{status: nbApproved, ref: "a1", granted: true},
			want: gitpublish.GateGranted, gated: 1, wantConsume: []string{"a1|op-1"}},
		"the grant was spent by another ship": {policy: policy, bridge: fakeShipBridge{status: nbApproved, ref: "a1", replay: true},
			want: gitpublish.GateDenied, gated: 1, wantConsume: []string{"a1|op-1"}},
		"the grant cannot be spent":             {policy: policy, bridge: fakeShipBridge{status: nbApproved, ref: "a1", consumeErr: errors.New("down")}, wantErr: true, gated: 1, wantConsume: []string{"a1|op-1"}},
		"the person declined":                   {policy: policy, bridge: fakeShipBridge{status: nbRejected, ref: "a1"}, want: gitpublish.GateDenied, gated: 1},
		"the approval expired":                  {policy: policy, bridge: fakeShipBridge{status: nbExpired, ref: "a1"}, want: gitpublish.GateDenied, gated: 1},
		"no gate is wired":                      {policy: policy, bridge: fakeShipBridge{status: nbNoGate, ref: "no-gate:p"}, want: gitpublish.GateDenied, gated: 1},
		"an emergency grant is not an approval": {policy: policy, bridge: fakeShipBridge{status: nbBreakGlass, ref: "breakglass:g"}, want: gitpublish.GateDenied, gated: 1},
		"the policy cannot be read":             {policy: fakeShipPolicy{err: errors.New("unreadable")}, wantErr: true},
		"the bridge cannot be reached":          {policy: policy, bridge: fakeShipBridge{err: errors.New("down")}, wantErr: true, gated: 1},
	} {
		t.Run(name, func(t *testing.T) {
			g := shipGate{policy: tc.policy, bridge: &tc.bridge}
			got, err := g.Authorize(context.Background(), model.TenantID("t"), req)
			if (err != nil) != tc.wantErr || got.State != tc.want {
				t.Fatalf("Authorize = %+v, %v; want state %q, error %v", got, err, tc.want, tc.wantErr)
			}
			if tc.bridge.gated != tc.gated || len(tc.bridge.consumed) != len(tc.wantConsume) || (len(tc.wantConsume) == 1 && tc.bridge.consumed[0] != tc.wantConsume[0]) {
				t.Fatalf("bridge gated %d, consumed %v; want %d, %v", tc.bridge.gated, tc.bridge.consumed, tc.gated, tc.wantConsume)
			}
			if tc.gated == 1 && (tc.bridge.requestedBy != "user:u1" || tc.bridge.plan != "p" || !reflect.DeepEqual(tc.bridge.change, approvalcore.Change{})) {
				t.Fatalf("approval asked by %q of plan %q for %+v; want the person, the publication's plan, no session and no class", tc.bridge.requestedBy, tc.bridge.plan, tc.bridge.change)
			}
		})
	}
}

// A policy that decides by what the publication touches is asked with the publication's own
// reader. The approval it opens names the class, the paths and the launcher, and is bound to
// them: one given for another class or for other paths is another approval.
func TestShipGateBindsTheApprovalToWhatTheChangeTouches(t *testing.T) {
	req := gitpublish.GateRequest{Action: "gitpublish.merge", SubjectKind: "gitpublish.target", SubjectRef: "t1", PlanHash: "p", Reason: "Merge pull request 7.",
		RequestedBy: "user:bea", LaunchedBy: "user:ana", SessionRef: "run-7", ConsumerID: "op-1",
		Changes: func(context.Context) ([]string, error) { return []string{"read"}, nil }}
	ask := func(change governance.ChangeClassification) *fakeShipBridge {
		t.Helper()
		var asked governance.Publication
		bridge := &fakeShipBridge{status: nbPending, ref: "a1"}
		d, err := shipGate{policy: fakeShipPolicy{ref: "pol", change: change, asked: &asked}, bridge: bridge}.Authorize(context.Background(), model.TenantID("t"), req)
		if err != nil || d.State != gitpublish.GatePending || d.Ref != "a1" {
			t.Fatalf("Authorize for %+v = %+v, %v; want it to wait", change, d, err)
		}
		if asked.Action != req.Action || asked.SubjectKind != req.SubjectKind || asked.SessionRef != "run-7" || asked.LaunchedBy != "user:ana" || asked.Changes == nil {
			t.Fatalf("the policies were asked about %+v, want the publication, its session, its launcher and its reader", asked)
		}
		if paths, err := asked.Changes(context.Background()); err != nil || !reflect.DeepEqual(paths, []string{"read"}) {
			t.Fatalf("the reader handed over answers %q, %v; want the publication's own", paths, err)
		}
		if want := (approvalcore.Change{SessionRef: "run-7", LaunchedBy: "user:ana", Class: change.Class, Paths: change.Paths}); bridge.requestedBy != "user:bea" || !reflect.DeepEqual(bridge.change, want) {
			t.Fatalf("approval asked by %q for %+v, want by user:bea for %+v", bridge.requestedBy, bridge.change, want)
		}
		return bridge
	}
	billing := governance.ChangeClassification{Class: "sensitive", Paths: []string{"billing/a.go", "billing/b.go"}}
	first := ask(billing)
	if first.plan == "p" || first.plan == "" || first.reason != req.Reason {
		t.Fatalf("a classified approval is bound to %q and says %q; want its own plan and the publication's words", first.plan, first.reason)
	}
	if again := ask(billing); again.plan != first.plan {
		t.Fatal("the same change asked again is bound to another plan: its approval would never be found")
	}
	seen := map[string]string{"p": "the publication with no class", first.plan: "the first change"}
	for name, change := range map[string]governance.ChangeClassification{
		"another class":                 {Class: "code", Paths: billing.Paths},
		"other paths":                   {Class: "sensitive", Paths: []string{"billing/a.go", "billing/c.go"}},
		"one path fewer":                {Class: "sensitive", Paths: billing.Paths[:1]},
		"a class nothing gave a path":   {Class: "sensitive"},
		"the same paths and three more": {Class: "sensitive", Paths: billing.Paths, More: 3},
	} {
		got := ask(change)
		if other := seen[got.plan]; other != "" {
			t.Errorf("%s has the plan of %s", name, other)
		}
		seen[got.plan] = name
		if change.More > 0 && !strings.Contains(got.reason, "lists 2 of the 5 paths") {
			t.Errorf("the request says %q, want how many paths it leaves out", got.reason)
		}
	}
}

// The class alone asks nobody: a change no policy governs is published as before. A change that
// cannot be read is never one of those, whoever would have to approve it.
func TestShipGateAsksNobodyForAChangeNoPolicyGoverns(t *testing.T) {
	req := gitpublish.GateRequest{Action: "gitpublish.push", SubjectKind: "gitpublish.target", SubjectRef: "t1", PlanHash: "p", ConsumerID: "op-1"}
	bridge := &fakeShipBridge{status: nbPending, ref: "a1"}
	docs := governance.ChangeClassification{Class: "docs_only", Paths: []string{"README.md"}}
	d, err := shipGate{policy: fakeShipPolicy{change: docs}, bridge: bridge}.Authorize(context.Background(), model.TenantID("t"), req)
	if err != nil || d.State != gitpublish.GateGranted || bridge.gated != 0 {
		t.Fatalf("a docs-only change with a policy on sensitive ones = %+v, %v, asked %d; want it granted and nobody asked", d, err, bridge.gated)
	}
	unread := &gitpublish.Error{Code: "content_mismatch"}
	for _, required := range []bool{false, true} {
		req.RequireApproval = required
		d, err := shipGate{policy: fakeShipPolicy{err: unread}, bridge: bridge}.Authorize(context.Background(), model.TenantID("t"), req)
		var refused *gitpublish.Error
		if !errors.As(err, &refused) || refused != unread || d != (gitpublish.GateDecision{}) || bridge.gated != 0 {
			t.Fatalf("a change that cannot be read = %+v, %v, asked %d; want the reader's refusal and nobody asked", d, err, bridge.gated)
		}
	}
}
