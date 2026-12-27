// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/olivaresai/olivares/sdk/model"
)

// observations.go turns a governed hook call into the facts the platform already
// knows how to fold. It is the dimension that makes a Grok session EXIST for the product: without
// it the PEP decides well and nobody sees anything, which for a governance plane is almost the same as
// not governing.
//
// It emits NO cost sample. A hook call costs nothing, and the live view's token and
// cost totals are real figures: synthesizing a sample so that a row is created
// would be fabricating data.
//
// The two gates that `modules/sessions` folds are the origin «session» EDGE (it advances the current
// tool, resource and mode) and the FINDING with `SubjectKind` «session» (the
// lifecycle and the refusals). They are the same ones Codex's sibling uses, and that is why a
// third is not invented.

// originSession is the value on which `modules/sessions` pins its live fold. Any
// other routes the edge to the inventory and the session never appears.
const originSession = "session"

// signalGrokHook names what produced these facts. `sdk/model` has no constant for an agent
// hook —the closest, `SignalPolicy`, means a DECLARED grant, which this is not—,
// so the value is declared here instead of borrowing `SignalOTEL`, which would be a lie in
// a field an auditor reads.
const signalGrokHook = model.SignalSource("grok_hook")

// resourceKindTool is the class asserted when the call carries a tool. It is deliberately
// GENERIC: Grok's payload gives the tool's NAME, not its nature, and classifying it
// as «shell» or «file» from the name would be guessing. An invented class is worse than a
// broad class, because the first leaks into a query and the second deceives nobody.
const resourceKindTool = "grok.tool"

// PostureForCall states the HONEST posture of a specific call.
//
// ⛔ It is NOT `Posture(event)`, and the difference is the one an auditor needs. `Posture` answers
//
//	about the EVENT —«does this event admit a veto the agent honors?»— and it is what the console
//	uses to promise coverage. This one answers about this CALL: in addition the
//	decision must have been GOVERNED. A deny-closed emitted because the decider did not answer occurs on an
//	event with a veto and still is not enforcement: there was no policy behind it.
//
//	Collapsing the two questions would paint «enforced» on sessions where the PEP never got to decide,
//	which is exactly the control that does not exist.
func PostureForCall(event string, dec Decision) string {
	if dec.Enforced && CanVeto(event) {
		return model.PostureEnforced
	}
	return model.PostureObserved
}

// EdgeFor builds the access edge of a tool call. It returns false for events
// that are NOT a resource access —`session_start`, `stop`, `notification`…—: inventing
// an edge for them would inflate the session's tool-call count with things that are not.
//
// A DENIED call produces an edge all the same. Recording the attempt is the point: an operator
// needs to see what a session TRIED to do, not just what it achieved.
func EdgeFor(req Request, dec Decision) (model.EdgeObservation, bool) {
	if dec.SessionSID == "" || req.Tool == "" {
		return model.EdgeObservation{}, false
	}
	return model.EdgeObservation{
		OriginKind:   originSession,
		OriginRef:    dec.SessionSID,
		ResourceKind: resourceKindTool,
		ResourceRef:  req.ResourceRef,
		// The mode is declared UNKNOWN and not guessed. Grok does not say whether a tool reads or
		// writes, and deducing it from the name would turn a guess into audit data.
		Mode:   model.AccessMode("unknown"),
		Source: signalGrokHook,
		// Attributed, not approximated: the session identifier came from Grok's own payload
		// for THIS call, not from a heuristic cross-match.
		Confidence: model.ConfidenceAttributed,
		ToolRef:    req.Tool,
		ObservedAt: req.At,
		Labels: map[string]string{
			model.LabelEngine:  model.EngineGrok,
			model.LabelPosture: PostureForCall(req.Event, dec),
		},
	}, true
}

// LifecycleFinding records a lifecycle moment as a session-scoped finding — the
// second gate the module folds. It is what makes the start→…→close cycle visible.
func LifecycleFinding(req Request, dec Decision) (model.FindingReport, bool) {
	if dec.SessionSID == "" {
		return model.FindingReport{}, false
	}
	var titulo string
	switch req.Event {
	case EventSessionStart:
		// The permission mode travels in the start title because it is where an operator
		// looks for it, and because `bypassPermissions` at start changes how ALL that
		// comes after in that session is read.
		titulo = fmt.Sprintf("grok session started (%s, permission mode: %s)",
			PostureForCall(req.Event, dec), oDesconocido(req.PermissionMode))
	case EventSessionEnd:
		titulo = "grok session ended"
	default:
		return model.FindingReport{}, false
	}
	return model.FindingReport{
		SubjectKind: "session",
		SubjectRef:  dec.SessionSID,
		Kind:        "session.lifecycle",
		Severity:    model.SeverityInfo,
		Title:       titulo,
		DetailHash:  detailHash(req.Event, model.EngineGrok, req.ExternalSessionID, req.PermissionMode),
		OccurredAt:  req.At,
	}, true
}

// DenyFinding records a governed refusal against the session. A refusal that only exists in
// the agent's transcript is not evidence; this is what puts it on the timeline.
func DenyFinding(req Request, dec Decision) (model.FindingReport, bool) {
	if dec.SessionSID == "" || dec.Verdict == VerdictAllow {
		return model.FindingReport{}, false
	}
	postura := PostureForCall(req.Event, dec)
	// An ENFORCED refusal prevented something: the session attempted an act the policy forbids and it was
	// stopped. An observed one is a weaker fact and is graded as such — grading both the same
	// would make it impossible to find the enforced ones.
	sev := model.SeverityMedium
	if postura == model.PostureEnforced {
		sev = model.SeverityHigh
	}
	return model.FindingReport{
		SubjectKind: "session",
		SubjectRef:  dec.SessionSID,
		Kind:        "session.policy.deny",
		Severity:    sev,
		Title: fmt.Sprintf("grok %s denied (%s): %s",
			req.Event, postura, oDesconocido(req.Tool)),
		DetailHash: detailHash(req.Event, req.Tool, req.ResourceRef, dec.Reason),
		OccurredAt: req.At,
		AgentRef:   dec.AgentRef,
	}, true
}

// detailHash is the minimal-data channel: the SDK contract carries a hash of the detail, never
// the detail. Fields go with their length in front so that ("ab","c") and ("a","bc") cannot
// collide.
func detailHash(partes ...string) string {
	h := sha256.New()
	for _, p := range partes {
		fmt.Fprintf(h, "%d:%s|", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func oDesconocido(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
