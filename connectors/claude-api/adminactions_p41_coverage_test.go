// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"strings"
	"testing"
)

func TestAdminDecisionQuorumAndDualControlP41(t *testing.T) {
	// Only AdminApproved authorizes.
	for _, st := range []AdminActionStatus{"", AdminPending, AdminRejected, AdminExpired, AdminNoGate} {
		if (AdminActionDecision{Status: st}).Allowed() {
			t.Errorf("Status %q should not be Allowed", st)
		}
	}
	if !(AdminActionDecision{Status: AdminApproved}).Allowed() {
		t.Errorf("AdminApproved must be Allowed")
	}

	// distinctApprovers counts distinct non-empty ApproverPersons, never Approvers credentials.
	onePersonTwoCreds := AdminActionDecision{
		Status:          AdminApproved,
		Approvers:       []string{"cred-session-1", "cred-token-2"},
		ApproverPersons: []string{"alice", "  alice  ", "", "   "},
	}
	if got := onePersonTwoCreds.distinctApprovers(); got != 1 {
		t.Fatalf("distinctApprovers = %d, want 1", got)
	}
	if onePersonTwoCreds.HasDualControl() {
		t.Fatalf("single person must not satisfy HasDualControl")
	}

	twoPersons := AdminActionDecision{
		Status:          AdminApproved,
		ApproverPersons: []string{"alice", "bob", "alice"},
	}
	if got := twoPersons.distinctApprovers(); got != 2 {
		t.Fatalf("distinctApprovers = %d, want 2", got)
	}
	if !twoPersons.HasDualControl() {
		t.Fatalf("two distinct persons must satisfy HasDualControl")
	}

	// actionIsIrreversible & actionRequiresDualControl classifications.
	if !actionIsIrreversible(ActionArchiveWorkspace) {
		t.Errorf("ActionArchiveWorkspace must be irreversible")
	}
	if actionIsIrreversible(ActionGrantWorkspaceAdmin) || actionIsIrreversible(ActionDeactivateKey) {
		t.Errorf("recoverable actions must not be irreversible")
	}
	if !actionRequiresDualControl(ActionArchiveWorkspace) || !actionRequiresDualControl(ActionGrantWorkspaceAdmin) {
		t.Errorf("ArchiveWorkspace and GrantWorkspaceAdmin must require dual-control")
	}
	for _, single := range []AdminAction{
		ActionDeactivateKey, ActionArchiveKey, ActionDeprovisionMember,
		ActionRevokeInvite, ActionInviteMember, ActionUpdateMemberRole,
		ActionAddWorkspaceMember, ActionAddGroupMember, ActionRemoveGroupMember,
	} {
		if actionRequiresDualControl(single) {
			t.Errorf("%q should be single-HITL by action identity", single)
		}
	}

	// keyStatusFor mapping.
	if st, ok := keyStatusFor(ActionDeactivateKey); !ok || st != "inactive" {
		t.Errorf("ActionDeactivateKey -> (%q, %v), want (inactive, true)", st, ok)
	}
	if st, ok := keyStatusFor(ActionArchiveKey); !ok || st != "archived" {
		t.Errorf("ActionArchiveKey -> (%q, %v), want (archived, true)", st, ok)
	}
	if st, ok := keyStatusFor(ActionArchiveWorkspace); ok || st != "" {
		t.Errorf("non-key action -> (%q, %v), want ('', false)", st, ok)
	}
}

func TestAdminActionAllowlistAndDualControlGroupP41(t *testing.T) {
	// Nil allowlist denies everything.
	var nilAL *AdminActionAllowlist
	if nilAL.Allowed(ActionDeactivateKey, "key_1") {
		t.Fatalf("nil allowlist must deny")
	}

	rules := []AdminAllowRule{
		{Action: ActionDeactivateKey, Subjects: []string{" key_1 ", ""}},
		{Action: ActionRevokeInvite, Subjects: []string{"*"}},
	}
	al := NewAdminActionAllowlist(rules)
	// Mutating caller slice must not affect constructed allowlist.
	rules[0] = AdminAllowRule{Action: ActionArchiveWorkspace, Subjects: []string{"*"}}

	if !al.Allowed(ActionDeactivateKey, "key_1") {
		t.Errorf("exact trimmed subject should be allowed")
	}
	if al.Allowed(ActionDeactivateKey, "key_2") || al.Allowed(ActionDeactivateKey, "") {
		t.Errorf("unlisted or empty subject should be denied")
	}
	if !al.Allowed(ActionRevokeInvite, "inv_any") {
		t.Errorf("wildcard subject should allow")
	}
	if al.Allowed(ActionArchiveWorkspace, "ws_1") {
		t.Errorf("mutated caller slice must not leak into allowlist")
	}

	// Actuator.isDualControlGroup with empty vs configured DualControlGroupIDs.
	inert := NewActuator(ActuatorConfig{})
	if inert.isDualControlGroup("grp_1") {
		t.Errorf("unconfigured actuator must not mark any group dual-control")
	}
	esc := NewActuator(ActuatorConfig{DualControlGroupIDs: []string{"  grp_admin  ", ""}})
	if !esc.isDualControlGroup("grp_admin") || !esc.isDualControlGroup(" grp_admin ") {
		t.Errorf("configured dual-control group should match")
	}
	if esc.isDualControlGroup("grp_other") || esc.isDualControlGroup("") {
		t.Errorf("unlisted group should not be dual-control")
	}
}

func TestAdminValidationHelpersP41(t *testing.T) {
	if got := normalizeInviteEmail("  Alice@Example.COM \t"); got != "alice@example.com" {
		t.Errorf("normalizeInviteEmail = %q", got)
	}
	if reason := validateInviteEmail(""); reason == "" {
		t.Errorf("empty email should be rejected")
	}
	if reason := validateInviteEmail(strings.Repeat("a", maxInviteEmailLen) + "@b.com"); reason == "" {
		t.Errorf("overlong email should be rejected")
	}
	if reason := validateInviteEmail("no-at-sign"); reason == "" {
		t.Errorf("email without @ should be rejected")
	}
	if reason := validateInviteEmail("alice@example.com"); reason != "" {
		t.Errorf("valid email rejected: %q", reason)
	}

	// Org member roles.
	for _, okRole := range []string{"user", "developer", "billing", "claude_code_user", "managed"} {
		if r := validateOrgMemberRole(okRole); r != "" {
			t.Errorf("validateOrgMemberRole(%q) = %q, want empty", okRole, r)
		}
	}
	for _, adminRole := range []string{"admin", "owner", "membership_admin", "primary_owner"} {
		if r := validateOrgMemberRole(adminRole); !strings.Contains(r, "Console-only") {
			t.Errorf("validateOrgMemberRole(%q) = %q, want Console-only refusal", adminRole, r)
		}
	}
	if r := validateOrgMemberRole(""); r == "" {
		t.Errorf("empty org role should be rejected")
	}
	if r := validateOrgMemberRole("super_custom"); r == "" {
		t.Errorf("unknown org role should be rejected")
	}

	// Workspace member roles & subjects.
	for _, okRole := range []string{"workspace_user", "workspace_developer", "workspace_restricted_developer"} {
		if r := validateAddWorkspaceMemberRole(okRole); r != "" {
			t.Errorf("validateAddWorkspaceMemberRole(%q) = %q, want empty", okRole, r)
		}
	}
	if r := validateAddWorkspaceMemberRole("workspace_admin"); !strings.Contains(r, string(ActionGrantWorkspaceAdmin)) {
		t.Errorf("workspace_admin refusal = %q", r)
	}
	if r := validateAddWorkspaceMemberRole("workspace_billing"); r == "" {
		t.Errorf("workspace_billing should be rejected")
	}
	if r := validateAddWorkspaceMemberRole(""); r == "" {
		t.Errorf("empty workspace role should be rejected")
	}
	if r := validateAddWorkspaceMemberRole("unknown"); r == "" {
		t.Errorf("unknown workspace role should be rejected")
	}

	if r := validateWorkspaceMemberSubject("", "u1"); r == "" {
		t.Errorf("empty workspaceID should be rejected")
	}
	if r := validateWorkspaceMemberSubject("ws1", ""); r == "" {
		t.Errorf("empty userID should be rejected")
	}
	if r := validateWorkspaceMemberSubject("ws1", "u1"); r != "" {
		t.Errorf("valid workspace subject rejected: %q", r)
	}
	if got := workspaceMemberSubjectRef("ws1", "u1"); got != "ws1:u1" {
		t.Errorf("workspaceMemberSubjectRef = %q", got)
	}

	// Group member subject & pathEscape.
	if r := validateGroupMemberSubject("", "u1"); r == "" {
		t.Errorf("empty groupID should be rejected")
	}
	if r := validateGroupMemberSubject("g1", ""); r == "" {
		t.Errorf("empty userID should be rejected")
	}
	if r := validateGroupMemberSubject("g1", "u1"); r != "" {
		t.Errorf("valid group subject rejected: %q", r)
	}
	if got := groupMemberSubjectRef("g1", "u1"); got != "g1:u1" {
		t.Errorf("groupMemberSubjectRef = %q", got)
	}
	if got := pathEscape("id/with space"); got != "id%2Fwith%20space" {
		t.Errorf("pathEscape = %q", got)
	}
}

func TestAdminPlanHashAndDenyErrorP41(t *testing.T) {
	h1 := AdminPlanHash(ActionDeactivateKey, "api_key", "key_1", "params")
	h2 := AdminPlanHash(ActionDeactivateKey, "  api_key  ", " key_1 ", " params ")
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("AdminPlanHash trim/length mismatch: %q vs %q", h1, h2)
	}

	// Length-prefixing prevents boundary-shift collisions.
	ha := AdminPlanHash(ActionDeactivateKey, "ab", "c", "p")
	hb := AdminPlanHash(ActionDeactivateKey, "a", "bc", "p")
	if ha == hb {
		t.Fatalf("AdminPlanHash collided across field boundary: %q", ha)
	}

	eNoPlan := (&AdminDenyError{Reason: "denied"}).Error()
	if eNoPlan != "claude-admin: action denied: denied" {
		t.Errorf("AdminDenyError without plan = %q", eNoPlan)
	}
	eWithPlan := (&AdminDenyError{Reason: "denied", PlanHash: "abc123"}).Error()
	if eWithPlan != "claude-admin: action denied (denied) plan=abc123" {
		t.Errorf("AdminDenyError with plan = %q", eWithPlan)
	}
}
