// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package policytext_test

import (
	"sync"
	"testing"

	"github.com/olivaresai/olivares/modules/governance/policytext"
)

func TestRenderForbidAndPermitRulesP40(t *testing.T) {
	t.Parallel()

	rules := []policytext.Rule{
		{
			Subject: policytext.SubjectUser("u-1"),
			Actions: []string{"sessions:read", "sessions:write"},
			Forbid:  false,
		},
		{
			Subject: policytext.SubjectRole("restricted"),
			Actions: []string{"sessions:delete"},
			Forbid:  true,
		},
	}
	const want = "permit(principal in User::\"u-1\", action in [Action::\"sessions:read\", Action::\"sessions:write\"], resource);\n" +
		"forbid(principal in Role::\"restricted\", action in [Action::\"sessions:delete\"], resource);\n"
	if got := policytext.Render(rules); got != want {
		t.Fatalf("Render =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderGrantIDAnnotationAndEscapingP40(t *testing.T) {
	t.Parallel()

	rules := []policytext.Rule{
		{
			Subject: policytext.SubjectGroup("eng"),
			Actions: []string{"models:invoke"},
			GrantID: `grant-"1"\a`,
			Forbid:  false,
		},
		{
			Subject: policytext.SubjectUser("u-2"),
			Actions: []string{"models:admin"},
			GrantID: "deny-grant-2",
			Forbid:  true,
		},
	}
	const want = "@olivares_grant_id(\"grant-\\\"1\\\"\\\\a\")\n" +
		"permit(principal in Group::\"eng\", action in [Action::\"models:invoke\"], resource);\n" +
		"@olivares_grant_id(\"deny-grant-2\")\n" +
		"forbid(principal in User::\"u-2\", action in [Action::\"models:admin\"], resource);\n"
	if got := policytext.Render(rules); got != want {
		t.Fatalf("Render with GrantID =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderWhenAndUnlessClauseCombinationsP40(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		when   string
		unless string
		want   string
	}{
		{
			name: "neither",
			want: "permit(principal in User::\"u\", action in [Action::\"a\"], resource);\n",
		},
		{
			name: "when only",
			when: `when { resource in Workspace::"ws-1" }`,
			want: "permit(principal in User::\"u\", action in [Action::\"a\"], resource) when { resource in Workspace::\"ws-1\" };\n",
		},
		{
			name:   "unless only",
			unless: `unless { context.suspended == true }`,
			want:   "permit(principal in User::\"u\", action in [Action::\"a\"], resource) unless { context.suspended == true };\n",
		},
		{
			name:   "when then unless",
			when:   `when { resource in Workspace::"ws-1" }`,
			unless: `unless { context.suspended == true }`,
			want:   "permit(principal in User::\"u\", action in [Action::\"a\"], resource) when { resource in Workspace::\"ws-1\" } unless { context.suspended == true };\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := policytext.Render([]policytext.Rule{{
				Subject: policytext.SubjectUser("u"),
				Actions: []string{"a"},
				When:    tc.when,
				Unless:  tc.unless,
			}})
			if got != tc.want {
				t.Fatalf("Render = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSubjectAndScopeWhenEmptyAndSpecialCharsP40(t *testing.T) {
	t.Parallel()

	if got := policytext.SubjectUser(""); got != `User::""` {
		t.Fatalf("SubjectUser(\"\") = %q, want %q", got, `User::""`)
	}
	if got := policytext.SubjectRole(""); got != `Role::""` {
		t.Fatalf("SubjectRole(\"\") = %q, want %q", got, `Role::""`)
	}
	if got := policytext.SubjectGroup(""); got != `Group::""` {
		t.Fatalf("SubjectGroup(\"\") = %q, want %q", got, `Group::""`)
	}

	// ScopeWhen is case-sensitive and returns empty for unrecognized trees.
	for _, tree := range []string{"Workspace", "FOLDER", "agent-group", "org", "tenant", ""} {
		if got := policytext.ScopeWhen(tree, "ref-1"); got != "" {
			t.Errorf("ScopeWhen(%q, %q) = %q, want empty", tree, "ref-1", got)
		}
	}

	if got := policytext.ScopeWhen("workspace", ""); got != `when { resource in Workspace::"" }` {
		t.Fatalf("ScopeWhen(workspace, empty) = %q", got)
	}
	if got := policytext.ScopeWhen("agent_group", `g\"1`); got != `when { resource in AgentGroup::"g\\\"1" }` {
		t.Fatalf("ScopeWhen(agent_group, escaped) = %q", got)
	}
	if got := policytext.ScopeWhen("folder", `f/a"b`); got != `when { resource in Resource::"f/a\"b" }` {
		t.Fatalf("ScopeWhen(folder, escaped) = %q", got)
	}
}

func TestRenderMixedPolicyBatchDeterministicP40(t *testing.T) {
	t.Parallel()

	rules := []policytext.Rule{
		{
			GrantID: "g-1",
			Subject: policytext.SubjectUser("alice"),
			Actions: []string{"docs:read"},
			When:    policytext.ScopeWhen("folder", "f-9"),
		},
		{
			GrantID: "g-2",
			Subject: policytext.SubjectGroup("contractors"),
			Actions: nil,
			Unless:  `unless { principal.verified == true }`,
			Forbid:  true,
		},
	}
	want := policytext.Render(rules)
	if want == "" {
		t.Fatal("Render returned empty text for non-empty rules")
	}

	var wg sync.WaitGroup
	mismatch := make(chan string, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := policytext.Render(rules); got != want {
				mismatch <- got
			}
		}()
	}
	wg.Wait()
	close(mismatch)

	for got := range mismatch {
		t.Fatalf("concurrent Render mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
