// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"encoding/json"

	"github.com/olivaresai/olivares/sdk/model"
)

// render.go is the OUTBOUND half of the Grok Build hook wire, and it is this connector's
// security contract — not a formatting detail.
//
// ⛔ THE DIFFERENCE IN MECHANISM FROM CODEX, WHICH IS THIS FILE'S DESIGN DECISION.
//
// In Codex the verdict travels in the SHAPE of stdout, and a wrong shape **is ignored
// silently**: the agent continues and there is no warning. That is why the sibling package carries a
// closed table of mechanism per event.
//
// In Grok the documented lever is the **EXIT CODE**, and it is cited by code:
// «Exit code 0: allows the tool call» · «Exit code 2: denies/blocks the tool call» ·
// «Other codes (timeouts, crashes, malformed output): fail-open», with the phrase that defines it,
// *«the failure is recorded in the session but the tool call proceeds»*.
//
// ⇒ A code cannot be silently misread the way a shape can. But the price is
//   worse on the other side: **any failure of ours is a PERMIT**. A panic, an OOM, a
//   timeout, corrupt stdout — all land in «other» and the agent goes on. In Codex a
//   PEP that goes down emits no deny and the agent also goes on, but here it is WRITTEN as
//   product behavior, so it is not an accident we can treat as remote.
//
// Hence the two rules of this file:
//
//  1. **Only 0 and 2 are emitted.** Never another code, in any branch, not even for «internal
//     error»: an internal error that exits with 1 is a permit granted by accident.
//  2. **A deny that cannot be expressed is NOT emitted: it is declared.** `Render` returns
//     `expressed=false` and the caller has to record it. An inexpressible deny emitted as
//     if it were enforcement is exactly the promise this product cannot afford.

// Verdict is what the policy decided.
type Verdict int

const (
	// VerdictAllow — no interferir.
	VerdictAllow Verdict = iota
	// VerdictDeny — impedir el acto.
	VerdictDeny
)

// Documented exit codes. There are no more: see rule 1 above.
const (
	ExitAllow = 0
	ExitDeny  = 2
)

// mech is what an event can really do in this agent.
type mech int

const (
	// mechToolVeto — the event can prevent the tool call. The documentation
	// describes codes 0/2 in terms of «the tool call», so the only event for
	// which the veto is DOCUMENTED is the one that precedes that call.
	mechToolVeto mech = iota
	// mechNone — the event has no documented veto. Observation.
	//
	// ⚠ It is NOT the same as «does nothing»: it is that **it is not documented that it does anything**, and
	//    treating «not documented» as «works» is how a control that does not
	//    control gets published. If one day x.ai documents a veto for more events, it is cited and the
	//    entry is moved; until then this table says what is known.
	mechNone
)

// mechFor maps event → mechanism. The default branch is the one that holds the file up: an
// event this connector does not know does NOT receive the most permissive mechanism.
func mechFor(event string) mech {
	if event == EventPreToolUse {
		return mechToolVeto
	}
	return mechNone
}

// denyBody is the form quoted literally from the documentation:
//
//	{ "decision": "deny", "reason": "Unsafe command detected" }
type denyBody struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

// Render translates a verdict onto the wire.
//
// It returns the body for stdout, the exit code, and `expressed`: whether the verdict that was
// requested could actually be expressed on this event. A `VerdictDeny` on an event without a documented veto
// returns `expressed=false` **and exits 0**, because emitting a 2 that the agent does not
// honor prevents nothing and also leaves in the record the illusion that it did.
func Render(event string, v Verdict, reason string) (stdout []byte, code int, expressed bool) {
	if v == VerdictAllow {
		// An allow is NON-INTERFERENCE: empty body and 0. `{"decision":"allow"}` is not emitted
		// because the documentation does not declare it and asserting a permit that has not been granted is
		// the same class of lie as a deny that does not deny.
		return nil, ExitAllow, true
	}
	if mechFor(event) != mechToolVeto {
		return nil, ExitAllow, false
	}
	body, err := json.Marshal(denyBody{Decision: "deny", Reason: reason})
	if err != nil {
		// ⛔ A serialization failure CANNOT become a strange code: that would be
		//    fail-open. It is denied anyway, with an empty body. The code is what rules.
		return nil, ExitDeny, true
	}
	return body, ExitDeny, true
}

// CanVeto says whether the event admits a deny that the agent honors. It exists so that the caller
// can decide BEFORE evaluating the policy, and so that the console can say for which
// events it can promise enforcement and for which only observation.
func CanVeto(event string) bool { return mechFor(event) == mechToolVeto }

// Posture translates an event into the posture that this engine can honestly claim about it,
// in the session plane's vocabulary (`sdk/model`).
//
// ⛔ IT IS NOT A COSMETIC LABEL. `PostureEnforced` asserts that the PEP «was in a position to
//
//	reject this call and its decision was binding». In Grok that is only true of
//	`PreToolUse`: it is the only event for which the documentation describes the veto, in terms
//	of «the tool call». For the rest, the hook sees and cannot prevent.
//
//	And there is a second reason this cannot be generalized upward: in Grok
//	**any code other than 0 and 2 is fail-open**, so a PEP that goes down grants. That
//	does NOT lower `PreToolUse`'s posture —when the PEP answers, its 2 is binding— but it does
//	explain why the rest cannot be promised: there is no code that prevents anything there.
//
//	A session that mixes the two folds to `observed`, which is the rule that `sdk/model` already
//	documents. With this map, a Grok session with a single governed tool and any
//	other event comes out `observed`, which is the truth.
func Posture(event string) string {
	if CanVeto(event) {
		return model.PostureEnforced
	}
	return model.PostureObserved
}
