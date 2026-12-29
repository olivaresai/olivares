// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/skillset"
)

type managedSessionServer struct {
	version  int64
	context  context.Context
	cancel   context.CancelFunc
	stdio    *managedStdio
	upstream mcpc.Upstream
	server   *mcpc.SessionToolServer
	probe    auth.MCPGatewayProbe
}

func (s *managedSessionServer) close() {
	s.cancel()
	if s.stdio != nil {
		s.stdio.Close()
	}
}

// A caller reaches this callback only after private-purpose authentication and
// orchestration grant checking in sessionMCPHandler. It cannot choose a tenant,
// folder, runner, scope grant or the identity written to the effect journal.
func (m *mcpManagement) serveManagedSession(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, request sessionMCPRequest) {
	id := r.URL.Query().Get("server")
	parsed, err := model.ParseID(id)
	if err != nil || parsed.IsZero() || parsed.String() != id || m.eng.sessionsMod == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	companion, err := m.eng.sessionsMod.RuntimeCompanion(r.Context(), tenant, p)
	if err != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	m.mu.RLock()
	snapshot, err := m.store.Get(r.Context(), tenant)
	if err != nil {
		m.mu.RUnlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !snapshot.SessionTools {
		m.mu.RUnlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var row *auth.MCPGatewayServer
	for i := range snapshot.Servers {
		if snapshot.Servers[i].ID == id && snapshot.Servers[i].Enabled {
			row = &snapshot.Servers[i]
			break
		}
	}
	assigned := false
	if row != nil {
		assigned, err = m.assignedToSession(r.Context(), tenant, p)(*row)
	}
	if err != nil {
		m.mu.RUnlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	// A server that does not reach this session is absent for it, like an unknown
	// one; a call to it is also written in the record.
	if !assigned {
		m.mu.RUnlock()
		if row != nil && request.Method == "tools/call" {
			m.recordOutOfReach(r.Context(), tenant, p, *row)
		}
		w.WriteHeader(http.StatusNotFound)
		return
	}
	entry, err := m.cachedSessionServer(r.Context(), tenant, p, companion, snapshot.Version, *row)
	m.mu.RUnlock()
	if err != nil {
		sessionRPCError(w, request.ID, -32001, "Server could not start; test it and check its command, environment or URL")
		return
	}
	stop := context.AfterFunc(entry.context, cancel)
	defer stop()
	switch request.Method {
	case "initialize":
		sessionRPCResult(w, request.ID, map[string]any{"protocolVersion": negotiateSessionMCPRevision(request.Params), "serverInfo": map[string]any{"name": row.Name, "version": "26.10"}, "capabilities": map[string]any{"tools": map[string]any{}}, "instructions": "Tools use this exact session's policy, approval and audit. Local commands run on the engine node with the session runner and folder. Each tool reports its process confinement and network in olivares.ai/confinement; a server with egress hosts reaches only those hosts."})
	case "ping":
		sessionRPCResult(w, request.ID, map[string]any{})
	case "tools/list":
		tools, err := listManagedTools(ctx, entry.upstream)
		if err != nil || !managedCatalogueMatches(entry.probe, tools) {
			sessionRPCError(w, request.ID, -32001, "Tool catalog changed or is unavailable; test the server again")
			return
		}
		allowed := map[string]bool{}
		for _, policy := range row.AllowedTools {
			if policy.RequiredScope == "" || policy.RequiredScope == "tools:call" {
				allowed[policy.Name] = true
			}
		}
		changed := entry.changedTools(ctx, p, companion, allowed)
		filtered := []mcpc.Tool{}
		for _, tool := range tools {
			if allowed[tool.Name] && !changed[tool.Name] {
				if entry.stdio != nil {
					tool = withManagedConfinement(tool, entry.stdio.confinement())
				}
				filtered = append(filtered, tool)
			}
		}
		sessionRPCListTools(w, request.ID, filtered)
	case "tools/call":
		callCtx, endCall, err := m.eng.sessionsMod.BeginSessionCall(ctx, p)
		if err != nil {
			sessionRPCError(w, request.ID, -31001, "The session turn has ended")
			return
		}
		defer endCall()
		entry.server.CallTool(w, r.WithContext(callCtx), mcpc.SessionToolIdentity{Subject: p.SessionIdentity, ClientID: companion.LaunchID.String(), Scopes: []string{"tools:call"}}, request.ID, request.Params)
	default:
		sessionRPCError(w, request.ID, -32601, "Method not supported by session tools")
	}
}

// assignedToSession reports whether a roster server reaches this session, the one
// rule the launch, the list and both call doors ask. A server whose reach says
// everyone reaches it. Otherwise one of its targets must name the session: a node
// of its run's skills assignment tree (workspace, folder, template, agent groups,
// agent, session), the person who started it or a group that person is in now, of a
// kind the running edition honors (mcpTargetOffered). A
// server with neither a reach nor a target reaches no session. The tree and the
// launcher are read once, on first need; who the launcher is now is read for
// each session request, never kept from the launch.
//
// A server the reach gives the session is then decided by the organization's source bindings
// on MCP servers (Olivares AI Engineer), by its name and by its id, for the session's person,
// department, folder and agent: a forbid, or an allow that does not reach the session, keeps
// it from the launch, the list and both call doors alike.
func (m *mcpManagement) assignedToSession(ctx context.Context, tenant model.TenantID, p auth.Principal) func(auth.MCPGatewayServer) (bool, error) {
	return m.sessionMCPAllowance(ctx, tenant, p, true)
}

// visibleToSession is assignedToSession for launch/list discovery: it enforces the same
// reach and source bindings without recording spurious sessions.source.refused audit events
// for servers the session did not attempt to invoke.
func (m *mcpManagement) visibleToSession(ctx context.Context, tenant model.TenantID, p auth.Principal) func(auth.MCPGatewayServer) (bool, error) {
	return m.sessionMCPAllowance(ctx, tenant, p, false)
}

func (m *mcpManagement) sessionMCPAllowance(ctx context.Context, tenant model.TenantID, p auth.Principal, auditRefusal bool) func(auth.MCPGatewayServer) (bool, error) {
	reaches := m.reachesSession(ctx, tenant, p)
	return func(row auth.MCPGatewayServer) (bool, error) {
		reached, err := reaches(row)
		if err != nil || !reached || m.eng == nil || m.eng.sessionsMod == nil {
			return reached, err
		}
		if p.SessionRunRef == "" {
			return false, auth.ErrMCPGatewayUnavailable
		}
		check := m.eng.sessionsMod.MayRunSeeSource
		if auditRefusal {
			check = m.eng.sessionsMod.MayRunUseSource
		}
		for _, ref := range []string{row.Name, row.ID} {
			allowed, err := check(ctx, tenant, p.SessionRunRef, sessions.SourceKindMCP, ref)
			if err != nil || !allowed {
				return false, err
			}
		}
		return true, nil
	}
}

// reachesSession is the reach half of assignedToSession: the server's reach and targets.
func (m *mcpManagement) reachesSession(ctx context.Context, tenant model.TenantID, p auth.Principal) func(auth.MCPGatewayServer) (bool, error) {
	var (
		tree     map[auth.MCPGatewayTarget]bool
		launcher model.ID
		who      *auth.MCPLauncher
	)
	return func(row auth.MCPGatewayServer) (bool, error) {
		if row.Reach == auth.MCPReachEveryone {
			return true, nil
		}
		if len(row.Targets) == 0 {
			return false, nil
		}
		if tree == nil {
			if m.eng == nil || m.eng.sessionsMod == nil || m.eng.store == nil || p.SessionRunRef == "" {
				return false, auth.ErrMCPGatewayUnavailable
			}
			var (
				stored  []skillset.StoredTarget
				started auth.PersonRef
			)
			err := m.eng.store.View(ctx, tenant, func(sc store.Scope) error {
				var err error
				if stored, err = m.eng.sessionsMod.RunAssignmentTargets(ctx, sc, p.SessionRunRef); err != nil {
					return err
				}
				started, err = m.eng.sessionsMod.RunLauncher(ctx, sc, p.SessionRunRef)
				return err
			})
			if err != nil {
				return false, err
			}
			// An account id that does not parse names nobody.
			if id, err := model.ParseID(started.User); err == nil && id.String() == started.User {
				launcher = id
			}
			tree = map[auth.MCPGatewayTarget]bool{}
			for _, target := range stored {
				tree[auth.MCPGatewayTarget{Kind: target.Kind, ID: target.ID}] = true
			}
		}
		for _, target := range row.Targets {
			// A node of the run's tree a higher edition stored matches nothing below it.
			if tree[target] && mcpTargetOffered(target.Kind) {
				return true, nil
			}
		}
		if !slices.ContainsFunc(row.Targets, mcpHonoredPersonTarget) {
			return false, nil
		}
		if who == nil {
			current, err := m.store.Launcher(ctx, tenant, launcher)
			if err != nil {
				return false, err
			}
			who = &current
		}
		return len(mcpTargetsNaming(row, *who, launcher)) > 0, nil
	}
}

// mcpHonoredPersonTarget reports whether target names people (a person or a group) and the
// running edition honors it. A target a higher edition stored stays listed and removable,
// and matches nothing below it.
func mcpHonoredPersonTarget(target auth.MCPGatewayTarget) bool {
	return mcpPersonTarget(target.Kind) && mcpTargetOffered(target.Kind)
}

// mcpTargetsNaming is the person half of assignedToSession: the targets of row that name
// user, as who says they are now (their account, or a group they are in), and that this
// edition honors. The reach read asks the same for a person (reachReader.mcpServers).
func mcpTargetsNaming(row auth.MCPGatewayServer, who auth.MCPLauncher, user model.ID) []auth.MCPGatewayTarget {
	var out []auth.MCPGatewayTarget
	for _, target := range row.Targets {
		if mcpHonoredPersonTarget(target) && who.Matches(user, target) {
			out = append(out, target)
		}
	}
	return out
}

func (m *mcpManagement) cachedSessionServer(ctx context.Context, tenant model.TenantID, p auth.Principal, companion sessions.RuntimeCompanion, version int64, row auth.MCPGatewayServer) (_ *managedSessionServer, resultErr error) {
	defer func() {
		if row.Transport == "stdio" && resultErr != nil && companion.Context.Err() == nil {
			m.warnStdioFailure(row.ID, resultErr)
		}
	}()
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	key := tenant.String() + "/" + p.SessionRunRef + "/" + companion.LaunchID.String() + "/" + row.ID
	if entry, ok := m.sessionCache[key]; ok && entry.version == version && entry.context.Err() == nil && (entry.stdio == nil || entry.stdio.context.Err() == nil) {
		return entry, nil
	}
	if old := m.sessionCache[key]; old != nil {
		old.close()
		delete(m.sessionCache, key)
	}
	if len(m.sessionCache) >= 128 {
		return nil, auth.ErrMCPGatewayUnavailable
	}
	lifetime, cancel := context.WithCancel(companion.Context)
	entry := &managedSessionServer{version: version, context: lifetime, cancel: cancel, probe: row.Probe}
	failed := true
	defer func() {
		if failed {
			entry.close()
		}
	}()
	setup, stopSetup := context.WithTimeout(ctx, 10*time.Second)
	stopLifetime := context.AfterFunc(lifetime, stopSetup)
	defer stopSetup()
	defer stopLifetime()
	if row.Transport == "stdio" {
		env, patterns, err := m.localEnvironment(setup, tenant, row, mcpSecretUse(row, p))
		if err != nil {
			return nil, err
		}
		spec := companion.LaunchSpec
		spec.Program, spec.Args = row.Command, row.Args
		spec.Env = env
		localServerLaunch(&spec, row.EgressHosts...)
		// The command and the files its arguments name are looked up at the start, by the
		// session's runner, once it has judged the session's folder and holds it: no name in
		// the folder is followed before that, and a folder that is refused starts nothing.
		spec.ResolveInFolder = func(held *sessions.LaunchSpec) error {
			if err := m.resolveLocalServerFor(setup, tenant, held, false); err != nil {
				return err
			}
			return checkPinnedProgram(held.Program, row.Pin)
		}
		client, err := launchManagedStdio(lifetime, companion.Runner, spec, patterns)
		if err != nil {
			return nil, err
		}
		entry.stdio, entry.upstream = client, client
		if err := client.Initialize(setup); err != nil {
			return nil, err
		}
	} else {
		client, err := newManagedMCPClient(row.MCPGatewayServerInput, 60*time.Second)
		if err != nil {
			return nil, err
		}
		up := &mcpgateway.UpstreamForwarder{
			URL: row.URL, Client: client,
			CredProv:        tenantMCPCredentialProvider{store: m.secrets, tenant: tenant, ref: row.CredentialRef, target: row.URL, use: mcpSecretUse(row, p)},
			SessionIdentity: &mcpc.SessionToolIdentity{Subject: p.SessionIdentity, ClientID: companion.LaunchID.String(), Scopes: []string{"tools:call"}},
		}
		mcpgateway.EnableManagedForwarding(up)
		if _, err := up.Forward(setup, mcpc.UpstreamRequest{Method: "initialize", Params: []byte(`{"protocolVersion":"` + mcpc.LegacyRevision + `","capabilities":{},"clientInfo":{"name":"olivares-session","version":"1"}}`)}); err != nil {
			return nil, err
		}
		if _, err := up.Forward(setup, mcpc.UpstreamRequest{Method: "notifications/initialized", Params: []byte(`{}`)}); err != nil {
			return nil, err
		}
		entry.upstream = up
	}
	tools, err := listManagedTools(setup, entry.upstream)
	if err != nil {
		return nil, err
	}
	if !managedCatalogueMatches(row.Probe, tools) {
		return nil, errManagedMCPInvalidResponse
	}
	policies := []mcpc.ToolPolicy{}
	for _, policy := range row.AllowedTools {
		policies = append(policies, mcpc.ToolPolicy{Name: policy.Name, RequiredScope: policy.RequiredScope, Destructive: policy.Destructive})
	}
	toolset, err := mcpc.NewToolset(policies)
	if err != nil {
		return nil, err
	}
	inner := entry.upstream
	guarded := managedSessionUpstream{inner: inner, probe: row.Probe, check: func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if lifetime.Err() != nil {
			return auth.ErrMCPGatewayUnavailable
		}
		currentPrincipal := p
		if m.eng.sessionHooks != nil && m.eng.sessionHooks.SessionCredentials != nil {
			resolved, scope, err := m.eng.sessionHooks.ResolveRun(ctx, tenant, p.SessionRunRef)
			if err != nil || scope.SessionRef != p.SessionIdentity || resolved.SessionFence != p.SessionFence || resolved.SessionWorkspaceID != p.SessionWorkspaceID {
				return auth.ErrUnauthenticated
			}
			currentPrincipal = resolved
		}
		if _, err := m.eng.sessionsMod.RuntimeCompanion(ctx, tenant, currentPrincipal); err != nil {
			return err
		}
		current, err := m.store.Get(ctx, tenant)
		if err != nil || current.Version != version {
			return auth.ErrMCPGatewayUnavailable
		}
		// Who the launcher is can change while a call waits for its approval, and
		// that moves no version: the reach is asked again for the server as stored,
		// and a call it no longer covers is refused and written in the record.
		reached, err := m.assignedToSession(ctx, tenant, p)(row)
		if err != nil {
			return auth.ErrMCPGatewayUnavailable
		}
		if !reached {
			m.recordOutOfReach(ctx, tenant, p, row)
			return auth.ErrMCPGatewayUnavailable
		}
		return nil
	}}
	var gate mcpc.ApprovalGate
	if m.eng.engineApprovals != nil && m.eng.sessionHooks != nil && m.eng.sessionHooks.SessionCredentials != nil {
		gate = managedSessionApprovalGate{m: m, tenant: tenant, principal: p, serverID: row.ID, serverName: row.Name, check: guarded.check}
	}
	// Every verifier an edition binds holds a session's tools to their approved pins; one that
	// could not would leave them unchecked, so the server does not start.
	var pins mcpc.KeptToolPins
	if m.eng.pinVerifier != nil {
		var ok bool
		if pins, ok = m.eng.pinVerifier.(mcpc.KeptToolPins); !ok {
			return nil, errors.New("mcp: the tool pins of this build cannot be checked for a session")
		}
	}
	input, _ := json.Marshal(row.MCPGatewayServerInput)
	digest := sha256.Sum256(input)
	server, err := mcpc.NewSessionToolServer(mcpc.SessionToolServerConfig{Tenant: tenant.String(), ServerID: row.ID, Descriptor: "managed-session:" + hex.EncodeToString(digest[:]), Toolset: toolset, Upstream: guarded, Gate: gate, Auditor: mcpgateway.GateAuditor{Log: m.eng.log, Store: m.eng.store, Tenant: tenant},
		DataFlow: m.sessionDataFlow(companion.Context, tenant.String()+"/"+p.SessionRunRef+"/"+companion.LaunchID.String()),
		Pins:     pins})
	if err != nil {
		return nil, err
	}
	entry.server = server
	if m.sessionCache == nil {
		m.sessionCache = map[string]*managedSessionServer{}
	}
	m.sessionCache[key] = entry
	context.AfterFunc(lifetime, func() {
		entry.close()
		m.cacheMu.Lock()
		defer m.cacheMu.Unlock()
		if m.sessionCache[key] == entry {
			delete(m.sessionCache, key)
		}
	})
	failed = false
	return entry, nil
}

// changedTools returns those of the allowed tools that a session's list leaves out: their
// definition is not the one the organization's pin approves.
func (s *managedSessionServer) changedTools(ctx context.Context, p auth.Principal, companion sessions.RuntimeCompanion, allowed map[string]bool) map[string]bool {
	return s.server.ChangedTools(ctx, mcpc.SessionToolIdentity{Subject: p.SessionIdentity, ClientID: companion.LaunchID.String(), Scopes: []string{"tools:call"}}, slices.Sorted(maps.Keys(allowed)))
}

// sessionDataFlow is the one reversible-token flow of an exact session launch,
// shared by every managed server the launch calls, so a token issued by one
// server's result can be restored into another's call. It lives in memory only
// and is dropped when the launch ends; a resumed launch starts with none. The
// caller holds cacheMu.
func (m *mcpManagement) sessionDataFlow(lifetime context.Context, launch string) mcpc.ToolDataFlow {
	if m.newToolDataFlow == nil {
		return nil
	}
	if flow, ok := m.sessionFlows[launch]; ok {
		return flow
	}
	flow := m.newToolDataFlow()
	if m.sessionFlows == nil {
		m.sessionFlows = map[string]mcpc.ToolDataFlow{}
	}
	m.sessionFlows[launch] = flow
	context.AfterFunc(lifetime, func() {
		m.cacheMu.Lock()
		defer m.cacheMu.Unlock()
		delete(m.sessionFlows, launch)
	})
	return flow
}

type managedSessionUpstream struct {
	inner mcpc.Upstream
	probe auth.MCPGatewayProbe
	check func(context.Context) error
}

func (u managedSessionUpstream) Forward(ctx context.Context, req mcpc.UpstreamRequest) (mcpc.UpstreamResult, error) {
	if err := u.check(ctx); err != nil {
		return mcpc.UpstreamResult{State: mcpc.DispatchBlocked}, auth.ErrMCPGatewayUnavailable
	}
	tools, err := listManagedTools(ctx, u.inner)
	if err != nil || !managedCatalogueMatches(u.probe, tools) {
		return mcpc.UpstreamResult{State: mcpc.DispatchBlocked}, errManagedMCPInvalidResponse
	}
	if err := u.check(ctx); err != nil {
		return mcpc.UpstreamResult{State: mcpc.DispatchBlocked}, auth.ErrMCPGatewayUnavailable
	}
	return u.inner.Forward(ctx, req)
}

func managedCatalogueMatches(probe auth.MCPGatewayProbe, tools []mcpc.Tool) bool {
	if probe.State != "ok" || len(probe.Tools) != len(tools) {
		return false
	}
	observed := managedMCPProbeTools(tools)
	allowed := map[string]string{}
	for _, tool := range probe.Tools {
		allowed[tool.Name] = tool.Fingerprint
	}
	for _, tool := range observed {
		if allowed[tool.Name] != tool.Fingerprint {
			return false
		}
	}
	return true
}

func (m *mcpManagement) invalidateSessions(tenant model.TenantID) {
	for key, entry := range m.sessionCache {
		if strings.HasPrefix(key, tenant.String()+"/") {
			entry.close()
			delete(m.sessionCache, key)
		}
	}
}
