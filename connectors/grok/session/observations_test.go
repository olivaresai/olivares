// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func reqDe(event, tool string) Request {
	return Request{
		Event:             event,
		ExternalSessionID: "grok-uuid",
		Tool:              tool,
		ResourceRef:       tool,
		PermissionMode:    "bypassPermissions",
		At:                time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC),
	}
}

// ⛔ A CALL'S POSTURE IS NOT THE EVENT'S, and this is the cell that pins it. A
// deny-closed emitted because the decider did not answer occurs on an event WITH a veto and still is not
// enforcement: there was no policy behind it. Painting it «enforced» would be showing a control that does not
// exist.
func TestLaPosturaDeUnaLlamadaExigeLasDosCosas(t *testing.T) {
	t.Parallel()

	gobernada := Decision{Verdict: VerdictDeny, Enforced: true, SessionSID: "sid"}
	if got := PostureForCall(EventPreToolUse, gobernada); got != model.PostureEnforced {
		t.Fatalf("event with veto + governed decision = enforced, got %q", got)
	}
	// Same event, decision NOT governed.
	if got := PostureForCall(EventPreToolUse, Decision{Verdict: VerdictDeny, SessionSID: "sid"}); got != model.PostureObserved {
		t.Fatalf("without a governed decision there is no enforcement, got %q", got)
	}
	// And the whole FAMILY from the other side: no event without a veto can come out enforced, not
	// even with the governed decision. A cell with a single event is satisfied by a map that
	// returns enforced for everything but that one.
	for _, e := range KnownEvents() {
		if e == EventPreToolUse {
			continue
		}
		if got := PostureForCall(e, gobernada); got != model.PostureObserved {
			t.Fatalf("%q does not admit a veto and came out %q", e, got)
		}
	}
	// Positive control of the family: if `KnownEvents` came back empty the loop would pass on its own.
	if len(KnownEvents()) < 2 {
		t.Fatal("the family sweep examined nothing")
	}
}

// A lifecycle event is NOT a resource access: inventing an edge for it would inflate the count
// of the session's tool calls with things that are not.
func TestSoloLasLlamadasDeHerramientaProducenEdge(t *testing.T) {
	t.Parallel()

	dec := Decision{Verdict: VerdictAllow, Enforced: true, SessionSID: "sid"}
	if _, ok := EdgeFor(reqDe(EventSessionStart, ""), dec); ok {
		t.Fatal("un session_start no es un acceso a recurso")
	}
	e, ok := EdgeFor(reqDe(EventPreToolUse, "Bash"), dec)
	if !ok {
		t.Fatal("a tool call DOES produce an edge")
	}
	if e.OriginKind != originSession || e.OriginRef != "sid" {
		t.Fatalf("the edge has to pin the live fold: %+v", e)
	}
	if e.Labels[model.LabelEngine] != model.EngineGrok {
		t.Fatalf("the edge has to say which engine it comes from: %+v", e.Labels)
	}
	// ⛔ The mode is NOT guessed: Grok does not say whether a tool reads or writes, and deducing it from the
	//    name would turn a guess into audit data.
	if e.Mode != model.AccessMode("unknown") {
		t.Fatalf("the mode is declared unknown, not guessed: %q", e.Mode)
	}
}

// A DENIED call produces an edge all the same: recording the attempt is the point. An operator
// needs to see what a session TRIED to do, not just what it achieved.
func TestUnaLlamadaDenegadaTambienProduceEdge(t *testing.T) {
	t.Parallel()

	den := Decision{Verdict: VerdictDeny, Enforced: true, SessionSID: "sid"}
	e, ok := EdgeFor(reqDe(EventPreToolUse, "Bash"), den)
	if !ok {
		t.Fatal("a denied attempt has to be recorded")
	}
	if e.Labels[model.LabelPosture] != model.PostureEnforced {
		t.Fatalf("this deny DID prevent something and must say so: %+v", e.Labels)
	}
}

// Without a canonical session NOTHING is emitted through any of the three gates: a row with an empty
// reference is dropped by the live view and would look like a delivered fact.
func TestSinSesionCanonicaNoSeEmiteNada(t *testing.T) {
	t.Parallel()

	dec := Decision{Verdict: VerdictDeny, Enforced: true}
	if _, ok := EdgeFor(reqDe(EventPreToolUse, "Bash"), dec); ok {
		t.Fatal("edge without a session")
	}
	if _, ok := LifecycleFinding(reqDe(EventSessionStart, ""), dec); ok {
		t.Fatal("lifecycle without a session")
	}
	if _, ok := DenyFinding(reqDe(EventPreToolUse, "Bash"), dec); ok {
		t.Fatal("deny without a session")
	}
}

// The start carries the PERMISSION MODE in the title, because it is where an operator looks for it and
// because `bypassPermissions` changes how everything that comes after in that session is read.
func TestElArranqueLlevaElModoDePermisos(t *testing.T) {
	t.Parallel()

	dec := Decision{Verdict: VerdictAllow, Enforced: true, SessionSID: "sid"}
	f, ok := LifecycleFinding(reqDe(EventSessionStart, ""), dec)
	if !ok {
		t.Fatal("el arranque produce hallazgo de ciclo de vida")
	}
	if !strings.Contains(f.Title, "bypassPermissions") {
		t.Fatalf("the permission mode has to be visible in the title: %q", f.Title)
	}
	if f.SubjectKind != "session" || f.SubjectRef != "sid" {
		t.Fatalf("the finding has to hang from the session: %+v", f)
	}
	// An event that is not a lifecycle one does not invent one.
	if _, ok := LifecycleFinding(reqDe(EventPreToolUse, "Bash"), dec); ok {
		t.Fatal("pre_tool_use is not a lifecycle moment")
	}
}

// ⛔ AN ENFORCED REFUSAL AND AN OBSERVED ONE CANNOT BE GRADED THE SAME: if they were, finding
// the ones that really stopped something would be impossible in a list of thousands.
func TestLaGravedadDistingueImpuestaDeObservada(t *testing.T) {
	t.Parallel()

	impuesta, _ := DenyFinding(reqDe(EventPreToolUse, "Bash"),
		Decision{Verdict: VerdictDeny, Enforced: true, SessionSID: "sid"})
	observada, _ := DenyFinding(reqDe(EventStop, "Bash"),
		Decision{Verdict: VerdictDeny, Enforced: true, SessionSID: "sid"})

	if impuesta.Severity != model.SeverityHigh {
		t.Fatalf("a refusal that prevented something is high, got %q", impuesta.Severity)
	}
	if observada.Severity != model.SeverityMedium {
		t.Fatalf("a refusal that could not prevent anything is not high, got %q", observada.Severity)
	}
	// And an allow is not a refusal.
	if _, ok := DenyFinding(reqDe(EventPreToolUse, "Bash"),
		Decision{Verdict: VerdictAllow, Enforced: true, SessionSID: "sid"}); ok {
		t.Fatal("an allow cannot produce a refusal finding")
	}
}

// ⛔ THE HASH CARRIES LENGTHS FOR THIS REASON, and without this cell nobody would know why. Without the prefix,
// ("ab","c") and ("a","bc") concatenate the same and two DIFFERENT facts would collapse into one — which in a
// minimal-data channel means losing a piece of evidence without anything pointing it out.
func TestElHashNoColisionaAlMoverUnLimite(t *testing.T) {
	t.Parallel()

	if detailHash("ab", "c") == detailHash("a", "bc") {
		t.Fatal("two different details produce the same hash: the length prefix is missing")
	}
	// Positive control: the same detail DOES give the same hash, or the check above would be
	// passed by any function that returned a different value each time.
	if first, second := detailHash("ab", "c"), detailHash("ab", "c"); first != second {
		t.Fatal("the hash is not stable")
	}
	// And empty does not collide with absence.
	if detailHash("") == detailHash() {
		t.Fatal("an empty string is not the absence of a field")
	}
}
