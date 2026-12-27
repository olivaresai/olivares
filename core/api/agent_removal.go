// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import "github.com/olivaresai/olivares/core/store"

// agentRemovalRefusal refuses the deletion of an agent that has an identity to a caller who may
// edit the agent but not unbind it (mayBindAgent): the binding goes with the agent, and a block
// on the identity reaches the agent only through it. Status and code are 403 forbidden.
type agentRemovalRefusal struct{}

func (agentRemovalRefusal) Error() string {
	return `An administrator deletes an agent that has an identity: it needs the "governance:identity:admin" permission for the whole organization, not for one department (built-in roles: admin and above). You can still edit the agent.`
}

func (e agentRemovalRefusal) ClientMessage() string { return e.Error() }

func (agentRemovalRefusal) Unwrap() error { return errForbidden }

var errAgentRemoval error = agentRemovalRefusal{}

// agentBoundMeanwhile refuses the deletion of an agent that was bound to an identity after
// the caller's right to delete it was asked. Status and code are 409 conflict.
type agentBoundMeanwhile struct{}

func (agentBoundMeanwhile) Error() string {
	return "The agent got an identity while it was being deleted: read it again and repeat the deletion."
}

func (e agentBoundMeanwhile) ClientMessage() string { return e.Error() }

func (agentBoundMeanwhile) Unwrap() error { return store.ErrConflict }
