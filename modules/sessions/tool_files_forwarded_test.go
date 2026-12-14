// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"slices"
	"testing"
)

// A forwarded value too short to be masked without rewriting ordinary text is left as it is, as
// an attached secret that short is refused at launch: the mask never rewrites a common word.
func TestAForwardedValueTooShortToMaskIsNotMasked(t *testing.T) {
	t.Setenv("SESSION_VALUE_TEST_REGION", "eu-west")
	names, values := forwardedValues(LaunchSpec{EnvAllow: []string{"SESSION_VALUE_TEST_REGION"}})
	if len(names) != 0 || len(values) != 0 {
		t.Fatalf("forwarded %v %d values; want none to mask", names, len(values))
	}
	t.Setenv("SESSION_VALUE_TEST_REGION", forwardedCanary)
	spec := LaunchSpec{EnvAllow: []string{"SESSION_VALUE_TEST_REGION", "PATH", "OLIVARES_PUBLIC_URL"}}
	if names, values := forwardedValues(spec); !slices.Equal(names, []string{"SESSION_VALUE_TEST_REGION"}) || !slices.Equal(values, []string{forwardedCanary}) {
		t.Fatalf("forwarded %v; want the one variable a session alone is handed", names)
	}
	spec.Env = []EnvVar{{Name: "SESSION_VALUE_TEST_REGION", Value: "set-by-the-launch-itself"}}
	if names, _ := forwardedValues(spec); len(names) != 0 {
		t.Fatalf("forwarded %v; a variable the launch sets itself is not the server's", names)
	}
}
