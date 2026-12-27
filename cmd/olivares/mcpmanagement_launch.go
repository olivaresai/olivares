// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Enabling a tested server is sufficient for session use. The separate legacy
// native-tools flag does not add a second enable step to a managed server.
func sessionMCPAvailable(snapshot auth.MCPGatewaySnapshot) bool {
	if snapshot.SessionTools {
		return true
	}
	for _, row := range snapshot.Servers {
		if row.Enabled {
			return true
		}
	}
	return false
}

func (m *mcpManagement) ConfigureSessionMCP(ctx context.Context, tenant model.TenantID, runRef, driver string, spec *sessions.LaunchSpec) (func(), error) {
	noop := func() {}
	if m.source != "store" || !sessions.SessionMCPDriver(driver) {
		return noop, nil
	}
	snapshot, err := m.store.Get(ctx, tenant)
	if err != nil {
		return noop, auth.ErrMCPGatewayUnavailable
	}
	if !sessionMCPAvailable(snapshot) {
		return noop, nil
	}
	if m.eng == nil || m.sessionAuthenticator == nil || spec == nil {
		return noop, auth.ErrMCPGatewayUnavailable
	}
	// PEP already supplies the session edge address and its one bearer. Reusing
	// the loopback listener avoids making tool clients trust the public API's
	// self-signed certificate; no extra socket or credential is provisioned.
	var endpoint string
	for _, item := range spec.Env {
		if item.Name == envHookPEPURL {
			endpoint = item.Value
		}
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return noop, auth.ErrMCPGatewayUnavailable
	}
	u.Path, u.RawPath = "/session/mcp", ""
	cleanup, err := sessions.ConfigureSessionMCP(spec, driver, m.eng.dataDir, runRef, u.String(), envHookPEPToken)
	if err != nil {
		return cleanup, err
	}
	spec.SessionMCPTransport = map[string]string{}
	for _, server := range snapshot.Servers {
		spec.SessionMCPTransport[server.Name] = sessionMCPTransport(server)
	}
	names, undecided := reachableServerNames(snapshot.Servers, m.visibleToSession(ctx, tenant, auth.Principal{SessionRunRef: runRef}))
	if m.eng.log != nil {
		for _, id := range undecided {
			m.eng.log.Warn("mcp: session reach assignment unavailable", "server_id", id, "run_ref", runRef)
		}
	}
	spec.SessionMCPReach = append(spec.SessionMCPReach, names...)
	return cleanup, nil
}

// reachableServerNames names the enabled servers the session may use. A server
// whose assignment cannot be read is left out and returned by id: a reach edge is
// never guessed.
func reachableServerNames(servers []auth.MCPGatewayServer, assigned func(auth.MCPGatewayServer) (bool, error)) (names, undecided []string) {
	for _, server := range servers {
		if !server.Enabled {
			continue
		}
		switch ok, err := assigned(server); {
		case err != nil:
			undecided = append(undecided, server.ID)
		case ok:
			names = append(names, server.Name)
		}
	}
	return names, undecided
}

// sessionMCPTransport is a server's transport in the words the catalog uses: "stdio", or
// "http" for every transport that is not a local program.
func sessionMCPTransport(server auth.MCPGatewayServer) string {
	if server.Transport == "stdio" {
		return "stdio"
	}
	return "http"
}

// SessionMCPTool reads back a tool name of the session endpoint (managedToolAlias): the
// configured server it belongs to, by the id the name carries, and the server's own name
// for the tool. A long name is shortened with a digest, so it is matched against the
// server's probed tools; one that is no longer among them keeps what the alias says.
func (m *mcpManagement) SessionMCPTool(ctx context.Context, tenant model.TenantID, runRef, alias string) (sessions.SessionMCPTool, bool, error) {
	snapshot, err := m.store.Get(ctx, tenant)
	if err != nil {
		return sessions.SessionMCPTool{}, false, auth.ErrMCPGatewayUnavailable
	}
	for _, row := range snapshot.Servers {
		name, ours := strings.CutPrefix(alias, managedToolAlias(row.ID, ""))
		if !ours {
			continue
		}
		for _, tool := range row.Probe.Tools {
			if alias == managedToolAlias(row.ID, tool.Name) {
				name = tool.Name
			}
		}
		out := sessions.SessionMCPTool{Server: row.Name, Transport: sessionMCPTransport(row), Name: name}
		if row.Enabled {
			out.Assigned, err = m.visibleToSession(ctx, tenant, auth.Principal{SessionRunRef: runRef})(row)
			if err != nil {
				return sessions.SessionMCPTool{}, false, err
			}
		}
		return out, true, nil
	}
	return sessions.SessionMCPTool{}, false, nil
}
