// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package policytext

import "testing"

func TestRenderForbidGrantIDAndUnlessClauses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		rules []Rule
		want  string
	}{
		{
			name:  "empty_slice",
			rules: []Rule{},
			want:  "",
		},
		{
			name: "forbid_without_conditions",
			rules: []Rule{{
				Subject: SubjectUser("alice"),
				Actions: []string{"vault:secret:read"},
				Forbid:  true,
			}},
			want: "forbid(principal in User::\"alice\", action in [Action::\"vault:secret:read\"], resource);\n",
		},
		{
			name: "permit_with_grant_id_and_escaping",
			rules: []Rule{{
				Subject: SubjectGroup("eng"),
				Actions: []string{"sessions:run"},
				GrantID: `grant\"1`,
			}},
			want: "@olivares_grant_id(\"grant\\\\\\\"1\")\npermit(principal in Group::\"eng\", action in [Action::\"sessions:run\"], resource);\n",
		},
		{
			name: "permit_with_unless_only",
			rules: []Rule{{
				Subject: SubjectRole("operator"),
				Actions: []string{"audit:read"},
				Unless:  `unless { resource in Workspace::"restricted" }`,
			}},
			want: "permit(principal in Role::\"operator\", action in [Action::\"audit:read\"], resource) unless { resource in Workspace::\"restricted\" };\n",
		},
		{
			name: "forbid_with_grant_id_when_and_unless",
			rules: []Rule{{
				Subject: SubjectUser("bob"),
				Actions: []string{"a:one", "b:two"},
				When:    ScopeWhen("workspace", "ws-1"),
				Unless:  `unless { principal has admin }`,
				GrantID: "gr-42",
				Forbid:  true,
			}},
			want: "@olivares_grant_id(\"gr-42\")\nforbid(principal in User::\"bob\", action in [Action::\"a:one\", Action::\"b:two\"], resource) when { resource in Workspace::\"ws-1\" } unless { principal has admin };\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Render(tc.rules); got != tc.want {
				t.Fatalf("Render() =\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

func TestStrAndScopeWhenEdgeCases(t *testing.T) {
	t.Parallel()

	strCases := []struct {
		in   string
		want string
	}{
		{"plain", `"plain"`},
		{`\`, `"\\"`},
		{`"`, `"\""`},
		{`\\"`, `"\\\\\""`},
	}
	for _, tc := range strCases {
		if got := Str(tc.in); got != tc.want {
			t.Errorf("Str(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// ScopeWhen is case-sensitive and returns empty for unrecognized trees.
	for _, tree := range []string{"Workspace", "AgentGroup", "FOLDER", "org"} {
		if got := ScopeWhen(tree, "ref-1"); got != "" {
			t.Errorf("ScopeWhen(%q, ref-1) = %q, want empty", tree, got)
		}
	}
}
