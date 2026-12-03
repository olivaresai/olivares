// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"encoding/json"
	"testing"
)

// ⛔ THE MOST IMPORTANT CELL OF THE PACKAGE, and it is a sweep and not a case.
//
// Grok's documentation says that **any code other than 0 or 2 is FAIL-OPEN**: the
// call proceeds. So a `return 1` in any branch of `Render` —including an «internal
// error»— is a PERMIT granted by accident, and it would not show up in any test that only
// looks at the happy path.
//
// The CARTESIAN product of all known events (plus unknown ones) by
// all verdicts is swept, and the code is required to be in {0,2}. A single case cannot
// promise that; this sweep can.
func TestNoCombinationEmitsACodeThatOpensTheDoor(t *testing.T) {
	t.Parallel()

	events := append(KnownEvents(), "", "NonexistentEvent", "pretooluse", "PreToolUse ")
	reasons := []string{"", "because", string(make([]byte, 1024))}
	for _, e := range events {
		for _, v := range []Verdict{VerdictAllow, VerdictDeny} {
			for _, r := range reasons {
				_, code, _ := Render(e, v, r)
				// ⛔ LITERALS 0 AND 2, NOT `ExitAllow`/`ExitDeny`, and this was written by a mutation
				//    that SURVIVED. The first version compared against the constants: changing
				//    `ExitDeny = 2` to `= 1` —which turns ALL denies into fail-open— left
				//    the eight cells green, because the oracle moved with the subject.
				//
				//    An oracle drawn from the same source as the subject cannot fail over what it
				//    claims to watch. The codes belong to the PROVIDER, are cited in render.go, and
				//    that is why they go here as numbers and not as symbols of this package.
				if code != 0 && code != 2 {
					t.Fatalf("event %q verdict %v: code %d — anything other than 0 or 2 is fail-open", e, v, code)
				}
			}
		}
	}
}

// The deny that CAN be expressed: PreToolUse, with the quoted form and code 2.
func TestDenyOnPreToolUseComesOutInTheDocumentedForm(t *testing.T) {
	t.Parallel()

	out, code, expressed := Render(EventPreToolUse, VerdictDeny, "Unsafe command detected")
	if !expressed {
		t.Fatal("PreToolUse is the only event with a documented veto and it came out as inexpressible")
	}
	if code != 2 {
		t.Fatalf("a deny on PreToolUse has to exit 2 (the code Grok documents as deny), exited %d", code)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("the deny body is not JSON: %v (%q)", err, out)
	}
	if got["decision"] != "deny" {
		t.Fatalf("the documentation quotes decision:\"deny\" and %v came out", got["decision"])
	}
	if got["reason"] != "Unsafe command detected" {
		t.Fatalf("the reason did not travel: %v", got["reason"])
	}
}

// ⛔ THE OTHER DIRECTION, and without it the one above is satisfied by a Render that always emits 2.
//
// A deny on an event without a documented veto is NOT emitted as if it had one: it comes out
// `expressed=false` and code 0. Emitting a 2 that the agent ignores prevents nothing and also leaves
// in the record the illusion that it did — which is worse than not having tried.
func TestInexpressibleDenyIsDeclaredInsteadOfFaked(t *testing.T) {
	t.Parallel()

	for _, e := range KnownEvents() {
		if e == EventPreToolUse {
			continue
		}
		out, code, expressed := Render(e, VerdictDeny, "does not matter")
		if expressed {
			t.Fatalf("%s: it has no documented veto and was declared expressible", e)
		}
		if code != 0 {
			t.Fatalf("%s: an inexpressible deny cannot exit with %d — it would be fake enforcement", e, code)
		}
		if len(out) != 0 {
			t.Fatalf("%s: an inexpressible deny cannot write a body: %q", e, out)
		}
	}
	if CanVeto("NonexistentEvent") {
		t.Fatal("an unknown event cannot be declared with a veto")
	}
	if !CanVeto(EventPreToolUse) {
		t.Fatal("PreToolUse does have a documented veto")
	}
}

// An allow is NON-INTERFERENCE: empty body and 0. A permit that the
// documentation does not declare is not asserted.
func TestAllowDoesNotAssertAPermissionThatIsNotGranted(t *testing.T) {
	t.Parallel()

	for _, e := range append(KnownEvents(), "NonexistentEvent") {
		out, code, expressed := Render(e, VerdictAllow, "irrelevant")
		if !expressed {
			t.Fatalf("%s: an allow can always be expressed (it is not interfering)", e)
		}
		if code != 0 {
			t.Fatalf("%s: allow exited with %d", e, code)
		}
		if len(out) != 0 {
			t.Fatalf("%s: an allow must not write anything, it wrote %q", e, out)
		}
	}
}

// ⛔ AND THE CONSTANTS ARE PINNED AGAINST THE QUOTED LITERAL, which is the other half of the fix of
//
//	above. With the literals put in the assertions, mutating `ExitDeny` stops breaking them —
//	but it would still break the PRODUCT, because `Render` does return the constant. This cell
//	is the one that ties the symbol to what x.ai's documentation says, with a line that names
//	what broke if it goes red.
func TestConstantsAreTheCodesGrokDocuments(t *testing.T) {
	t.Parallel()

	if ExitAllow != 0 {
		t.Fatalf("ExitAllow is %d; x.ai documents «Exit code 0: allows the tool call»", ExitAllow)
	}
	if ExitDeny != 2 {
		t.Fatalf("ExitDeny is %d; x.ai documents «Exit code 2: denies/blocks the tool call», and any other code is FAIL-OPEN", ExitDeny)
	}
}

// ⛔ POSTURE IS A CLAIM, NOT A LABEL, and this cell exists because the comfortable default
// value (`enforced`) would be a lie in thirteen of the fourteen events.
//
// `PostureEnforced` says the PEP was in a position to reject and its decision was binding.
// In Grok that is only so for `PreToolUse`. A map that returned `enforced` too often would paint in the
// console sessions as governed that are not — and the operator would have no way to tell them apart.
//
// THE MUTATION: return `enforced` always, or invert the condition. Both directions are measured.
func TestPostureIsEnforcedOnlyWhereTheVetoIsDocumented(t *testing.T) {
	t.Parallel()

	if got := Posture(EventPreToolUse); got != "enforced" {
		t.Fatalf("PreToolUse has a documented veto: posture = %q, want \"enforced\"", got)
	}
	for _, e := range KnownEvents() {
		if e == EventPreToolUse {
			continue
		}
		if got := Posture(e); got != "observed" {
			t.Fatalf("%s has no documented veto and its posture came out %q — the console would paint it as governed", e, got)
		}
	}
	// An unknown event also cannot claim enforcement.
	if got := Posture("NonexistentEvent"); got != "observed" {
		t.Fatalf("an unknown event came out %q", got)
	}
	// And the literals are the session plane's, not own strings: if `sdk/model` renames them,
	// this goes red instead of silently emitting a parallel vocabulary.
	if Posture(EventPreToolUse) == Posture(EventStop) {
		t.Fatal("the two postures collapsed to the same value — the map tells nothing apart")
	}
}
