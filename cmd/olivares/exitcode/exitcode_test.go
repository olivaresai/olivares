// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package exitcode_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestContractValuesStable(t *testing.T) {
	want := []struct {
		name string
		got  int
		want int
	}{
		{"OK", exitcode.OK, 0},
		{"Err", exitcode.Err, 1},
		{"Usage", exitcode.Usage, 2},
		{"Auth", exitcode.Auth, 3},
		{"NotFound", exitcode.NotFound, 4},
		{"Conflict", exitcode.Conflict, 5},
		{"Server", exitcode.Server, 6},
		{"Degraded", exitcode.Degraded, 7},
		{"Indeterminate", exitcode.Indeterminate, 8},
		{"Edition", exitcode.Edition, 9},
		{"SessionFailed", exitcode.SessionFailed, 10},
		{"ApprovalRequired", exitcode.ApprovalRequired, 11},
		{"RunTimeout", exitcode.RunTimeout, 12},
		{"CostCap", exitcode.CostCap, 13},
		{"SessionLimit", exitcode.SessionLimit, 14},
		{"Refused", exitcode.Refused, 15},
	}
	for _, tc := range want {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d (exit codes are stable API)", tc.name, tc.got, tc.want)
		}
	}
}

func TestNewFromHasAndUnwrap(t *testing.T) {
	sentinel := errors.New("underlying failure")

	if got := exitcode.From(nil); got != exitcode.Err {
		t.Fatalf("From(nil) = %d, want %d", got, exitcode.Err)
	}
	if exitcode.Has(nil) {
		t.Fatal("Has(nil) = true, want false")
	}
	if got := exitcode.From(sentinel); got != exitcode.Err {
		t.Fatalf("From(plain) = %d, want %d", got, exitcode.Err)
	}
	if exitcode.Has(sentinel) {
		t.Fatal("Has(plain) = true, want false")
	}

	codes := []int{
		exitcode.OK, exitcode.Err, exitcode.Usage, exitcode.Auth,
		exitcode.NotFound, exitcode.Conflict, exitcode.Server, exitcode.Degraded,
		exitcode.Indeterminate, exitcode.Edition, exitcode.SessionFailed,
		exitcode.ApprovalRequired, exitcode.RunTimeout, exitcode.CostCap,
		exitcode.SessionLimit, exitcode.Refused,
	}
	for _, code := range codes {
		wrapped := exitcode.New(code, sentinel)
		if got := exitcode.From(wrapped); got != code {
			t.Errorf("From(New(%d, err)) = %d, want %d", code, got, code)
		}
		if !exitcode.Has(wrapped) {
			t.Errorf("Has(New(%d, err)) = false, want true", code)
		}
		if wrapped.Error() != sentinel.Error() {
			t.Errorf("Error() = %q, want %q", wrapped.Error(), sentinel.Error())
		}
		if !errors.Is(wrapped, sentinel) {
			t.Errorf("errors.Is(New(%d, sentinel), sentinel) = false", code)
		}
		if exitcode.Silent(wrapped) {
			t.Errorf("Silent(New(%d, sentinel)) = true, want false", code)
		}
	}

	// Wrapped inside fmt.Errorf preserves code and unwrap chain.
	outer := fmt.Errorf("context: %w", exitcode.New(exitcode.Auth, sentinel))
	if got := exitcode.From(outer); got != exitcode.Auth {
		t.Fatalf("From(fmt.Errorf wrapped) = %d, want %d", got, exitcode.Auth)
	}
	if !exitcode.Has(outer) {
		t.Fatal("Has(fmt.Errorf wrapped) = false, want true")
	}
	if !errors.Is(outer, sentinel) {
		t.Fatal("errors.Is through outer wrapper failed")
	}

	// Outermost New wins when nested.
	nested := exitcode.New(exitcode.Server, exitcode.New(exitcode.Usage, sentinel))
	if got := exitcode.From(nested); got != exitcode.Server {
		t.Fatalf("From(nested) = %d, want outermost %d", got, exitcode.Server)
	}

	// errors.Join preserves attached code.
	joined := errors.Join(errors.New("plain"), exitcode.New(exitcode.Conflict, sentinel))
	if got := exitcode.From(joined); got != exitcode.Conflict {
		t.Fatalf("From(joined) = %d, want %d", got, exitcode.Conflict)
	}
}

func TestOrPreservesExistingClassification(t *testing.T) {
	if got := exitcode.Or(exitcode.Server, nil); got != nil {
		t.Fatalf("Or(Server, nil) = %v, want nil", got)
	}

	plain := errors.New("connection refused")
	classified := exitcode.Or(exitcode.Server, plain)
	if got := exitcode.From(classified); got != exitcode.Server {
		t.Fatalf("From(Or(Server, plain)) = %d, want %d", got, exitcode.Server)
	}
	if !errors.Is(classified, plain) {
		t.Fatal("Or lost underlying error")
	}

	// Already classified as Usage must not be overwritten by fallback Server.
	usageErr := exitcode.New(exitcode.Usage, errors.New("bad flag"))
	kept := exitcode.Or(exitcode.Server, usageErr)
	if got := exitcode.From(kept); got != exitcode.Usage {
		t.Fatalf("From(Or(Server, Usage)) = %d, want %d", got, exitcode.Usage)
	}

	// Explicitly classified as generic Err (1) must still not be overwritten.
	explicitErr := exitcode.New(exitcode.Err, errors.New("explicit generic"))
	keptErr := exitcode.Or(exitcode.Server, explicitErr)
	if got := exitcode.From(keptErr); got != exitcode.Err {
		t.Fatalf("From(Or(Server, explicit Err)) = %d, want %d", got, exitcode.Err)
	}

	// Wrapped classified error must also be preserved.
	wrappedAuth := fmt.Errorf("request: %w", exitcode.New(exitcode.Auth, errors.New("401")))
	keptAuth := exitcode.Or(exitcode.Server, wrappedAuth)
	if got := exitcode.From(keptAuth); got != exitcode.Auth {
		t.Fatalf("From(Or(Server, wrapped Auth)) = %d, want %d", got, exitcode.Auth)
	}

	// Silent coded error is preserved untouched.
	silent := exitcode.New(exitcode.Degraded, nil)
	keptSilent := exitcode.Or(exitcode.Server, silent)
	if got := exitcode.From(keptSilent); got != exitcode.Degraded || !exitcode.Silent(keptSilent) {
		t.Fatalf("Or broke silent error: code=%d silent=%v", exitcode.From(keptSilent), exitcode.Silent(keptSilent))
	}
}

func TestSilent(t *testing.T) {
	if exitcode.Silent(nil) {
		t.Fatal("Silent(nil) = true, want false")
	}
	if exitcode.Silent(errors.New("plain")) {
		t.Fatal("Silent(plain) = true, want false")
	}
	if exitcode.Silent(exitcode.New(exitcode.Degraded, errors.New(""))) {
		t.Fatal("Silent(non-nil empty error) = true, want false")
	}

	s := exitcode.New(exitcode.Degraded, nil)
	if !exitcode.Silent(s) {
		t.Fatal("Silent(New(Degraded, nil)) = false, want true")
	}
	if s.Error() != "" {
		t.Fatalf("silent Error() = %q, want empty", s.Error())
	}
	if errors.Unwrap(s) != nil {
		t.Fatalf("silent Unwrap() = %v, want nil", errors.Unwrap(s))
	}
	if got := exitcode.From(s); got != exitcode.Degraded {
		t.Fatalf("From(silent) = %d, want %d", got, exitcode.Degraded)
	}
	if !exitcode.Has(s) {
		t.Fatal("Has(silent) = false, want true")
	}

	wrappedSilent := fmt.Errorf("outer: %w", s)
	if !exitcode.Silent(wrappedSilent) {
		t.Fatal("Silent(wrapped silent) = false, want true")
	}
}
