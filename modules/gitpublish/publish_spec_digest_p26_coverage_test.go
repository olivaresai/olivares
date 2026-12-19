// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/model"
)

func TestPushInputValidateAndPushSpecP26(t *testing.T) {
	sha1 := strings.Repeat("a", 40)
	sha2 := strings.Repeat("b", 40)
	sha256Hex := strings.Repeat("c", 64)
	runID := model.NewID().String()
	targetID := model.NewID()

	valid := PushInput{
		Target:      targetID,
		OperationID: "op-push-1",
		Ref:         "refs/heads/feature/p26",
		ExpectedOld: sha1,
		Commit:      sha2,
		Tree:        sha256Hex,
		SessionRun:  runID,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid PushInput.Validate() = %v, want nil", err)
	}

	s := pushSpec(valid)
	if s.effect != effectPush || s.branch != "feature/p26" || s.scope != "push:refs/heads/feature/p26" || s.session != runID {
		t.Errorf("pushSpec() = %+v, unexpected fields", s)
	}

	badRef := valid
	badRef.Ref = "refs/tags/v1"
	var gpErr *Error
	if err := badRef.Validate(); !errors.As(err, &gpErr) || gpErr.Code != "ref_not_allowed" || gpErr.Status != http.StatusUnprocessableEntity {
		t.Errorf("badRef.Validate() = %v, want ref_not_allowed 422", err)
	}

	badCommit := valid
	badCommit.Commit = "not-a-sha"
	if err := badCommit.Validate(); !errors.Is(err, errInvalid) {
		t.Errorf("badCommit.Validate() = %v, want errInvalid", err)
	}

	badRun := valid
	badRun.SessionRun = "not-a-valid-id"
	if err := badRun.Validate(); !errors.Is(err, errInvalid) {
		t.Errorf("badRun.Validate() = %v, want errInvalid", err)
	}
}

func TestPullRequestInputValidateAndSpecP26(t *testing.T) {
	sha := strings.Repeat("d", 40)
	targetID := model.NewID()

	valid := PullRequestInput{
		Target:      targetID,
		OperationID: "op-pr-1",
		HeadRef:     "feature/p26",
		Base:        "main",
		Commit:      sha,
		Title:       "Add P26 tests",
		Body:        "Covers pullRequestSpec and Validate.",
		Draft:       true,
		SessionRun:  "run-1",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid PullRequestInput.Validate() = %v, want nil", err)
	}

	s := pullRequestSpec(valid)
	if s.effect != effectPullRequest || s.scope != "pull_request:feature/p26:main" || !s.draft || s.from != "run-1" {
		t.Errorf("pullRequestSpec() = %+v, unexpected fields", s)
	}

	badHead := valid
	badHead.HeadRef = "bad:branch"
	var gpErr *Error
	if err := badHead.Validate(); !errors.As(err, &gpErr) || gpErr.Code != "ref_not_allowed" {
		t.Errorf("badHead.Validate() = %v, want ref_not_allowed", err)
	}

	emptyTitle := valid
	emptyTitle.Title = ""
	if err := emptyTitle.Validate(); !errors.Is(err, errInvalid) {
		t.Errorf("emptyTitle.Validate() = %v, want errInvalid", err)
	}

	longTitle := valid
	longTitle.Title = strings.Repeat("x", 257)
	if err := longTitle.Validate(); !errors.Is(err, errInvalid) {
		t.Errorf("longTitle.Validate() = %v, want errInvalid", err)
	}
}

func TestDigestOfP26(t *testing.T) {
	tenant := model.TenantID("tn_p26")
	target := model.NewID()
	sub := Subject{ActorKind: "user", Actor: "user:alice"}
	s1 := pushSpec(PushInput{
		Target:      target,
		OperationID: "op-1",
		Ref:         "refs/heads/feat",
		Commit:      strings.Repeat("1", 40),
		Tree:        strings.Repeat("2", 40),
	})

	d1 := digestOf(tenant, s1, sub)
	d2 := digestOf(tenant, s1, sub)
	if len(d1) != 64 || d1 != d2 {
		t.Fatalf("digestOf not deterministic 64-hex: d1=%q d2=%q", d1, d2)
	}

	s2 := s1
	s2.draft = true
	if digestOf(tenant, s2, sub) == d1 {
		t.Error("digestOf did not change when draft changed")
	}

	otherTenant := model.TenantID("tn_other")
	if digestOf(otherTenant, s1, sub) == d1 {
		t.Error("digestOf did not change when tenant changed")
	}

	cost := int64(500)
	commentSpec := spec{
		effect: effectIssueComment,
		target: target,
		op:     "op-c1",
		req:    Requested{CommentState: "open", PullRequestURL: "https://example.test/pr/1", CostMicroUSD: &cost},
	}
	dc1 := digestOf(tenant, commentSpec, sub)
	cost2 := int64(900)
	commentSpec.req.CostMicroUSD = &cost2
	if digestOf(tenant, commentSpec, sub) == dc1 {
		t.Error("digestOf did not change when issue comment cost changed")
	}
}

func TestSameSubjectP26(t *testing.T) {
	uid1 := model.NewID()
	uid2 := model.NewID()

	inWithUser := Intent{SubjectUser: uid1.String(), SubjectActor: "tok:a"}
	if !sameSubject(inWithUser, Subject{UserID: uid1, Actor: "tok:b"}) {
		t.Error("sameSubject(matching user, different actor) = false, want true")
	}
	if sameSubject(inWithUser, Subject{UserID: uid2, Actor: "tok:a"}) {
		t.Error("sameSubject(different user, same actor) = true, want false")
	}

	// Fallback to exact actor when either side has no user.
	if !sameSubject(inWithUser, Subject{Actor: "tok:a"}) {
		t.Error("sameSubject(userless subject, matching actor) = false, want true")
	}
	if sameSubject(inWithUser, Subject{Actor: "tok:other"}) {
		t.Error("sameSubject(userless subject, different actor) = true, want false")
	}
}

func TestProposalValidAndOpenOnlyP26(t *testing.T) {
	if !(Proposal{}).valid() {
		t.Error("zero Proposal.valid() = false, want true")
	}
	good := Proposal{
		SessionRun: model.NewID().String(),
		Workspace:  model.NewID(),
		Approval:   "appr_123",
	}
	if !good.valid() {
		t.Error("good Proposal.valid() = false, want true")
	}
	badApproval := good
	badApproval.Approval = "bad approval!"
	if badApproval.valid() {
		t.Error("badApproval Proposal.valid() = true, want false")
	}

	changes := []gp.Change{
		{Number: 1, Open: false},
		{Number: 2, Open: true},
		{Number: 3, Open: true},
	}
	open := openOnly(changes)
	if len(open) != 2 || open[0].Number != 2 || open[1].Number != 3 {
		t.Errorf("openOnly() = %+v, want numbers [2, 3]", open)
	}
}
