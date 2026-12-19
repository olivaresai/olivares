// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package exitcode

import (
	"errors"
	"fmt"
	"testing"
)

func TestExitCodeConstantsContractP38(t *testing.T) {
	cases := []struct {
		name string
		got  int
		want int
	}{
		{"OK", OK, 0},
		{"Err", Err, 1},
		{"Usage", Usage, 2},
		{"Auth", Auth, 3},
		{"NotFound", NotFound, 4},
		{"Conflict", Conflict, 5},
		{"Server", Server, 6},
		{"Degraded", Degraded, 7},
		{"Indeterminate", Indeterminate, 8},
		{"Edition", Edition, 9},
		{"SessionFailed", SessionFailed, 10},
		{"ApprovalRequired", ApprovalRequired, 11},
		{"RunTimeout", RunTimeout, 12},
		{"CostCap", CostCap, 13},
		{"SessionLimit", SessionLimit, 14},
		{"Refused", Refused, 15},
	}

	seen := make(map[int]string, len(cases))
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
		if prev, dup := seen[tc.got]; dup {
			t.Errorf("duplicate code %d shared by %s and %s", tc.got, prev, tc.name)
		}
		seen[tc.got] = tc.name
	}
}

func TestNewFromAndUnwrapP38(t *testing.T) {
	base := errors.New("entity missing")
	err := New(NotFound, base)

	if got := From(err); got != NotFound {
		t.Fatalf("From(New(NotFound, base)) = %d, want %d", got, NotFound)
	}
	if err.Error() != base.Error() {
		t.Fatalf("Error() = %q, want %q", err.Error(), base.Error())
	}
	if !errors.Is(err, base) {
		t.Fatalf("errors.Is(err, base) = false, want true")
	}
	if !Has(err) {
		t.Fatalf("Has(err) = false, want true")
	}
	if Silent(err) {
		t.Fatalf("Silent(err) = true, want false")
	}

	wrapped := fmt.Errorf("request failed: %w", New(Conflict, base))
	if got := From(wrapped); got != Conflict {
		t.Fatalf("From(wrapped) = %d, want %d", got, Conflict)
	}
	if !Has(wrapped) {
		t.Fatalf("Has(wrapped) = false, want true")
	}
	if !errors.Is(wrapped, base) {
		t.Fatalf("errors.Is(wrapped, base) = false, want true")
	}

	if got := From(nil); got != Err {
		t.Fatalf("From(nil) = %d, want %d", got, Err)
	}
	if got := From(errors.New("unclassified")); got != Err {
		t.Fatalf("From(unclassified) = %d, want %d", got, Err)
	}
	if Has(nil) || Has(errors.New("unclassified")) {
		t.Fatalf("Has must be false for nil and unclassified errors")
	}
}

func TestSilentCodedErrorP38(t *testing.T) {
	quiet := New(Degraded, nil)
	if quiet.Error() != "" {
		t.Fatalf("quiet.Error() = %q, want empty", quiet.Error())
	}
	if got := From(quiet); got != Degraded {
		t.Fatalf("From(quiet) = %d, want %d", got, Degraded)
	}
	if !Has(quiet) {
		t.Fatalf("Has(quiet) = false, want true")
	}
	if !Silent(quiet) {
		t.Fatalf("Silent(quiet) = false, want true")
	}
	if errors.Unwrap(quiet) != nil {
		t.Fatalf("errors.Unwrap(quiet) != nil")
	}

	wrappedQuiet := fmt.Errorf("context: %w", New(Indeterminate, nil))
	if !Silent(wrappedQuiet) {
		t.Fatalf("Silent(wrappedQuiet) = false, want true")
	}
	if got := From(wrappedQuiet); got != Indeterminate {
		t.Fatalf("From(wrappedQuiet) = %d, want %d", got, Indeterminate)
	}

	if Silent(nil) {
		t.Fatalf("Silent(nil) = true, want false")
	}
	if Silent(errors.New("plain")) {
		t.Fatalf("Silent(plain) = true, want false")
	}
}

func TestOrPreservesExistingClassificationP38(t *testing.T) {
	if got := Or(Server, nil); got != nil {
		t.Fatalf("Or(Server, nil) = %v, want nil", got)
	}

	plain := errors.New("connection refused")
	classified := Or(Server, plain)
	if got := From(classified); got != Server {
		t.Fatalf("From(Or(Server, plain)) = %d, want %d", got, Server)
	}
	if !errors.Is(classified, plain) {
		t.Fatalf("Or lost underlying error")
	}

	alreadyUsage := New(Usage, errors.New("bad flag"))
	kept := Or(Server, alreadyUsage)
	if got := From(kept); got != Usage {
		t.Fatalf("Or overwrote Usage with %d", got)
	}

	// Explicitly classified as Err (1) must NOT be overwritten by fallback.
	alreadyErr := New(Err, errors.New("role refused"))
	keptErr := Or(Server, alreadyErr)
	if got := From(keptErr); got != Err {
		t.Fatalf("Or overwrote explicit Err with %d", got)
	}
}

func TestNestedCodedOuterWinsP38(t *testing.T) {
	root := errors.New("root cause")
	inner := New(Usage, root)
	outer := New(Auth, inner)

	if got := From(outer); got != Auth {
		t.Fatalf("From(outer) = %d, want %d", got, Auth)
	}
	if !errors.Is(outer, root) {
		t.Fatalf("errors.Is(outer, root) = false, want true")
	}
	if Silent(outer) {
		t.Fatalf("Silent(outer) = true, want false")
	}
}
