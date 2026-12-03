// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// agentPlacementPermission is what moving an agent to another department asks beyond
// agent:write: the permission that places people in a department (it files a group of them
// in one), held by administrators and owners. A run no person started can follow where its
// agent is placed, so that placement is administered as a person's is.
const agentPlacementPermission = auth.Permission("membership:write")

// agentPlacementRefusal refuses a change of an agent's department to a caller who may edit
// the agent but not place it. Status and code are 403 forbidden.
type agentPlacementRefusal struct{}

func (agentPlacementRefusal) Error() string {
	return `An administrator places an agent in a department: changing an agent's department needs the "membership:write" permission in this organization (built-in roles: admin and above). You can still edit the agent in its department.`
}

func (e agentPlacementRefusal) ClientMessage() string { return e.Error() }

func (agentPlacementRefusal) Unwrap() error { return errForbidden }

var errAgentPlacement error = agentPlacementRefusal{}

// agentMovedMeanwhile refuses a write whose agent was moved to another department after
// the caller's right to move it was asked. Status and code are 409 conflict.
type agentMovedMeanwhile struct{}

func (agentMovedMeanwhile) Error() string {
	return "The agent was moved to another department while this change was made: read it again and repeat the change."
}

func (e agentMovedMeanwhile) ClientMessage() string { return e.Error() }

func (agentMovedMeanwhile) Unwrap() error { return store.ErrConflict }
