// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// terminalNetwork is the network of a terminal the person opener opens from their session
// runRef in the folder ws: the network that session's agent has, never more. "Run in
// terminal" puts the agent's text in this shell, so the shell must not reach what the agent
// cannot.
//
//   - No session named: held to no host (egress.Policy.Open), the organization's network from a
//     namespace of its own with the socket filter, never this server's own loopback, addresses,
//     metadata services or unix sockets (AGENTS.md: "never the host's own loopback"), as a
//     session's agent has. Naming a session can only narrow it.
//   - A running session: the policy its agent was launched with (sessionNetworkPolicy, with the
//     registries, approved remotes and grants its launch added), as its companions get it
//     (companionSpec), and without the provider key or a granted secret, which only the agent's
//     proxy holds. A native session with no egress policy (none is launched so) gives the
//     folder's own, held to no host; a container session with no policy is refused (its network
//     is the container's). Refusals are not reported as the agent's: the person reads them in
//     the shell.
//   - A session that is not running: no network (Offline), as the session's own Git has
//     (run_git.go). Its agent reaches nothing now, and what it reached is known only from its launch.
//
// A session that is not there, was started in another folder, or was started by another
// person is refused as not found. A policy the shell cannot be put under is refused too: the
// terminal does not start (deny closed).
func (m *Module) terminalNetwork(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, runRef string, opener model.ID) (*egress.Policy, error) {
	if runRef == "" {
		return &egress.Policy{Open: true}, nil
	}
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return nil, err
	}
	// A run names the registered folder it was started in by that folder's ref
	// (colWorkspaceRef), an id this module mints once per folder. Its lineage
	// (colRunAuthzWorkspaceID) is a core workspace, another id space that folders share.
	// A session is its launcher's (readableRuns): a person opens a terminal only from their own.
	// A session's own folder (terminal_run.go) is that run's alone.
	inFolder := ws.ref != "" && rec.String(colWorkspaceRef) == ws.ref
	ownFolder := ws.ref == "" && ws.ownRun == runRef && rec.String(colWorkspaceRef) == ""
	if !(inFolder || ownFolder) || opener.IsZero() || rec.String(colRunLauncherUserID) != opener.String() { //nolint:staticcheck // QF1001: the positive disjunction names the two folders a terminal opens in
		return nil, notFoundErr()
	}
	live, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return &egress.Policy{Offline: true}, nil
	}
	p := withoutHeldKey(live.companion.NetworkPolicy)
	if p == nil {
		// A container session with no policy runs on the container's own network, which the
		// container runner decides on its own copy of the launch (containerRunner.Launch) and
		// the live session does not keep; a shell on the host cannot be put under it, so it
		// gets no terminal (deny closed). A native session with none (no launch leaves one so)
		// gives the shell the folder's own network, never the host's.
		if iso := live.companion.Isolation; iso != IsolationNative && iso != "" {
			return nil, &runErr{http.StatusBadGateway, "the terminal was not started because the session runs in a container whose network a shell on this server cannot be given"}
		}
		return &egress.Policy{Open: true}, nil
	}
	if p.OwnNetwork {
		// A container's own network relay; a shell on the host cannot be put under it.
		return nil, &runErr{http.StatusBadGateway, "the terminal was not started because the session's network boundary cannot be applied to it"}
	}
	c := *p
	c.ProviderKey, c.Secrets, c.OnRefusal, c.OnResponseHeaders, c.ContentInspector, c.ResponseInspector = nil, nil, nil, nil, nil, nil
	// A terminal is not the session: its proxy stamps no origin, so the session's bearer is
	// not accepted from it (run_origin.go).
	c.Origin = ""
	return &c, nil
}

// terminalNetworkName is what the ledger records of a terminal's network: "organization"
// for a shell held to no host (a terminal of the folder alone, or of a session held to none),
// "session" for one held to its session's hosts, "none" offline. "host" is kept for the
// entries of terminals that had this server's network, which no terminal has any more.
func terminalNetworkName(p *egress.Policy) string {
	switch {
	case p == nil:
		return "host"
	case p.Offline:
		return "none"
	case p.Open:
		return "organization"
	default:
		return "session"
	}
}

// terminalNetworkErr is the refusal of a terminal whose network boundary could not be set up. The boundary's
// own reason names no secret and says what to change at its end, so it is shown whole, as a session's is.
func terminalNetworkErr(err error) error {
	return &runErr{http.StatusBadGateway, "the terminal was not started because its network boundary could not be set up: " + err.Error()}
}
