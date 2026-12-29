// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/modules/governance"
)

// sessionAsk is one call of a session tool that a person approves before it takes effect.
type sessionAsk struct {
	tool  string // the session tool the session called
	why   string // what the call does, in one sentence
	facts string // what it does it to, one fact a line
	// covers names the calls an approval for the rest of the session covers; why says them to
	// the person. Empty offers an approval of this call only.
	covers string
	// recheck repeats the authority of the call once the person answered. Nil: the caller
	// repeats it itself.
	recheck func(context.Context) error
}

// sessionAskMaxFacts is the text an approval keeps (governance, ApprovalReview.Text), in bytes.
const sessionAskMaxFacts = 64 << 10

// askPerson holds one call of a session's tools until the person the session runs for answers
// it, in the session, as they answer its other tool calls: nil lets the call go on. A session
// acts with its person's rights, so what it reads could turn it on work of theirs that is not
// its own; that is the person's to allow, each time or for the rest of the session.
func (e *engine) askPerson(ctx context.Context, session auth.Principal, ask sessionAsk) error {
	if e == nil || e.engineApprovals == nil || e.sessionsMod == nil {
		return &agentRefusal{status: http.StatusServiceUnavailable, message: "a person has to approve that, and this server cannot ask for it"}
	}
	// The person reads the whole of it, or it is not asked.
	if len(ask.facts) > sessionAskMaxFacts {
		return &agentRefusal{status: http.StatusUnprocessableEntity, message: "a person has to approve that, and it is too long for them to read in one request (64 KiB): make it shorter, or split it"}
	}
	if redact.Clean(ask.facts) != ask.facts {
		return &agentRefusal{status: http.StatusUnprocessableEntity, message: "a person has to approve that, and part of it would be masked as a secret in the request: remove it, then call again"}
	}
	consumer, allowance := newSingleUseConsumerID(), ""
	if ask.covers != "" {
		allowance = hexSHA(ask.covers)
	}
	waitCtx, cancel := context.WithTimeout(ctx, managedMCPApprovalWait)
	defer cancel()
	a, err := holdEffect(waitCtx, e.engineApprovals, heldEffect{
		Tenant: session.SessionScope(), Principal: session,
		Request: governance.ApprovalRequest{
			SessionRef: session.SessionIdentity, Action: "mcp.tool.call", SubjectKind: "tool",
			LaunchedBy: managedMCPLauncher(session),
			SubjectRef: approvalcore.EncodeSubjectRef(session.SessionRunRef, hexSHA(ask.tool+"\x00"+ask.facts)+":"+consumer),
			Reason:     ask.why, Review: &governance.ApprovalReview{Tool: ask.tool, Text: ask.facts},
			SessionScopeAllowed: allowance != "", SessionAllowanceKey: allowance,
			ExpiresInSeconds: int64(managedMCPApprovalWait / time.Second),
		},
		Consumer: consumer, PolicyVersion: "session-tool-v1", Wait: e.sessionsMod.BeginApprovalWait, Recheck: ask.recheck, Log: e.log,
	})
	switch {
	case err == nil && a.Outcome == effectAllowed:
		return nil
	case a.Failed == stepWait && errors.Is(err, context.DeadlineExceeded):
		return &agentRefusal{status: http.StatusConflict, message: "nobody approved it in time (" + a.Ref + "): ask your person to answer the request in this session, then call again"}
	case err == nil && a.Outcome == effectRefused:
		return &agentRefusal{status: http.StatusForbidden, message: "a person did not approve it (" + a.Status + ", " + a.Ref + ")"}
	case errors.Is(err, context.Canceled):
		// The session stopped, or its tool left the call.
		return auth.ErrUnauthenticated
	case a.Failed == stepRecheck, errors.Is(err, auth.ErrUnauthenticated):
		return err
	}
	if e.log != nil {
		e.log.Error("session tool: the approval could not be completed", "tool", ask.tool, "approval_ref", a.Ref, "session_run", session.SessionRunRef, "err", err)
	}
	return &agentRefusal{status: http.StatusServiceUnavailable, message: "a person has to approve that, and the approval could not be completed; try again shortly"}
}
