// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func buildEditionCommandPath(segments ...string) *cobra.Command {
	root := &cobra.Command{Use: "olivares"}
	cur := root
	for _, seg := range segments {
		next := &cobra.Command{Use: seg}
		cur.AddCommand(next)
		cur = next
	}
	return cur
}

func TestEditionRefusalAndFeatureNamesCoverage(t *testing.T) {
	t.Run("notInEdition wraps errNotInEdition with Edition exit code", func(t *testing.T) {
		err := notInEdition()
		if !errors.Is(err, errNotInEdition) {
			t.Fatalf("errors.Is(notInEdition(), errNotInEdition) = false; got %v", err)
		}
		if got := exitcode.From(err); got != exitcode.Edition {
			t.Fatalf("exitcode.From(notInEdition()) = %d, want %d", got, exitcode.Edition)
		}
	})

	t.Run("paidRefusal formats feature sentence with pricing URL and Edition exit code", func(t *testing.T) {
		cases := []struct {
			name    string
			feature string
			want    string
		}{
			{
				name:    "named feature",
				feature: "FinOps",
				want:    "FinOps is part of Olivares AI Business: " + pricingURL,
			},
			{
				name:    "generic capability",
				feature: "This capability",
				want:    "This capability is part of Olivares AI Business: " + pricingURL,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := paidRefusal(tc.feature)
				if got := exitcode.From(err); got != exitcode.Edition {
					t.Fatalf("exitcode.From = %d, want %d", got, exitcode.Edition)
				}
				if got := err.Error(); got != tc.want {
					t.Fatalf("err.Error() = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("paidFeatureName resolves exact, ancestor, and fallback paths", func(t *testing.T) {
		cases := []struct {
			name     string
			segments []string
			want     string
		}{
			{
				name:     "exact paid command",
				segments: []string{"finops"},
				want:     "FinOps",
			},
			{
				name:     "nested child inherits paid command",
				segments: []string{"mcp", "pins", "ls"},
				want:     "MCP tool pinning",
			},
			{
				name:     "multi-word paid command",
				segments: []string{"audit", "tree", "verify"},
				want:     "Audit verification",
			},
			{
				name:     "editionNames entry",
				segments: []string{"governance", "breakglass", "open"},
				want:     "Break-glass",
			},
			{
				name:     "compliance child falls back to compliance editionName",
				segments: []string{"compliance", "packs"},
				want:     "Compliance Packs",
			},
			{
				name:     "compliance holds overrides parent compliance",
				segments: []string{"compliance", "holds", "create"},
				want:     "Legal holds",
			},
			{
				name:     "unmatched command returns fallback",
				segments: []string{"status"},
				want:     "This capability",
			},
			{
				name:     "nil command returns fallback",
				segments: nil,
				want:     "This capability",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var cmd *cobra.Command
				if tc.segments != nil {
					cmd = buildEditionCommandPath(tc.segments...)
				}
				if got := paidFeatureName(cmd); got != tc.want {
					t.Fatalf("paidFeatureName(%v) = %q, want %q", tc.segments, got, tc.want)
				}
			})
		}
	})

	t.Run("businessSentence rewrites errNotInEdition and preserves other errors", func(t *testing.T) {
		cmd := buildEditionCommandPath("recording", "ls")
		otherErr := errors.New("network timeout")

		cases := []struct {
			name     string
			in       error
			wantNil  bool
			wantCode int
			wantSub  string
		}{
			{
				name:    "nil error stays nil",
				in:      nil,
				wantNil: true,
			},
			{
				name:     "errNotInEdition rewritten to edition refusal",
				in:       notInEdition(),
				wantCode: exitcode.Edition,
				wantSub:  "Session recording is part of Olivares AI Business: " + pricingURL,
			},
			{
				name:     "other error returned unchanged",
				in:       otherErr,
				wantCode: exitcode.Err,
				wantSub:  "network timeout",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := businessSentence(cmd, tc.in)
				if tc.wantNil {
					if got != nil {
						t.Fatalf("expected nil, got %v", got)
					}
					return
				}
				if got == nil {
					t.Fatal("expected non-nil error")
				}
				if code := exitcode.From(got); code != tc.wantCode {
					t.Fatalf("exitcode.From = %d, want %d", code, tc.wantCode)
				}
				if !strings.Contains(got.Error(), tc.wantSub) {
					t.Fatalf("error %q does not contain %q", got.Error(), tc.wantSub)
				}
			})
		}
	})

	t.Run("installEditionAnswers wraps PersistentPreRunE and RunE and hides paid commands in community", func(t *testing.T) {
		orig := thisEdition
		t.Cleanup(func() { thisEdition = orig })
		thisEdition = editionPorts{name: "community", addOnsLinked: false}

		root := &cobra.Command{Use: "olivares"}
		paid := &cobra.Command{
			Use: "finops",
			PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
				return notInEdition()
			},
		}
		openGroup := &cobra.Command{Use: "governance"}
		breakglass := &cobra.Command{
			Use: "breakglass",
			RunE: func(cmd *cobra.Command, args []string) error {
				return notInEdition()
			},
		}
		openGroup.AddCommand(breakglass)
		root.AddCommand(paid, openGroup)

		installEditionAnswers(root)

		if !paid.Hidden {
			t.Error("expected paid command finops to be hidden in community build")
		}
		if openGroup.Hidden {
			t.Error("expected open group governance to remain visible")
		}

		preErr := paid.PersistentPreRunE(paid, nil)
		if got := exitcode.From(preErr); got != exitcode.Edition {
			t.Fatalf("PersistentPreRunE exit code = %d, want %d", got, exitcode.Edition)
		}
		if !strings.Contains(preErr.Error(), "FinOps is part of Olivares AI Business:") {
			t.Fatalf("unexpected PersistentPreRunE error: %v", preErr)
		}

		runErr := breakglass.RunE(breakglass, nil)
		if got := exitcode.From(runErr); got != exitcode.Edition {
			t.Fatalf("RunE exit code = %d, want %d", got, exitcode.Edition)
		}
		if !strings.Contains(runErr.Error(), "Break-glass is part of Olivares AI Business:") {
			t.Fatalf("unexpected RunE error: %v", runErr)
		}
	})
}
