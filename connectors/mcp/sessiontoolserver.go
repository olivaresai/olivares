// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// SessionToolPinKey returns the deterministic tool-pin key for a managed
// session server's tool so session pins never collide with gateway pins for a
// different upstream or with another managed server offering the same name.
func SessionToolPinKey(serverID, name string) string {
	prefix := "mcp_" + strings.ReplaceAll(serverID, "-", "") + "_"
	if len(name) <= 91 {
		return prefix + name
	}
	hash := sha256.Sum256([]byte(name))
	return prefix + name[:74] + "_" + hex.EncodeToString(hash[:8])
}

// SessionToolIdentity is authority already authenticated and fenced by the
// hosting session runtime. This seam does not accept a bearer or OAuth bypass.
type SessionToolIdentity struct {
	Subject, ClientID string
	Scopes            []string
}

type SessionToolServerConfig struct {
	Tenant, ServerID, Descriptor string
	Toolset                      *Toolset
	Upstream                     Upstream
	Gate                         ApprovalGate
	Auditor                      GateAuditor
	// DataFlow is the reversible-token seam (dataflow.go); nil leaves arguments and
	// results untouched.
	DataFlow ToolDataFlow
	// Pins holds the tools of the server to the pins the organization approved for them,
	// under SessionToolPinKey; nil checks none.
	Pins KeptToolPins
}

// SessionToolServer applies the SAME tool policy, approval, approved tool pins and
// durable effect journal as the external OAuth resource server to an internal exact session.
// It is deliberately not an http.Handler; authentication belongs to its host.
type SessionToolServer struct{ server *ResourceServer }

func NewSessionToolServer(cfg SessionToolServerConfig) (*SessionToolServer, error) {
	if cfg.Tenant == "" || cfg.ServerID == "" || cfg.Descriptor == "" || cfg.Upstream == nil || cfg.Auditor == nil {
		return nil, errors.New("mcp: session tool server requires tenant, backend and evidence")
	}
	instance, err := newInstanceID()
	if err != nil {
		return nil, err
	}
	apps, err := newAppSet(nil)
	if err != nil {
		return nil, err
	}
	rs := &ResourceServer{
		resource: "urn:olivares:session-mcp:" + cfg.ServerID, tenant: cfg.Tenant,
		upstreamDescriptor: cfg.Descriptor, toolset: cfg.Toolset, upstream: cfg.Upstream,
		gate: cfg.Gate, auditor: cfg.Auditor, now: time.Now, taskLedger: newTaskLedger(0, time.Now),
		revisionMode: revisionModeLegacy, upstreamRevision: LegacyRevision, instanceID: instance,
		apps: apps, consent: denyConsentStore{},
		dataFlow: cfg.DataFlow, flowServer: cfg.ServerID,
		keptPins: cfg.Pins, pinKey: func(tool string) string { return SessionToolPinKey(cfg.ServerID, tool) },
	}
	if rs.gate == nil {
		rs.gate = denyApprovalGate{}
	}
	return &SessionToolServer{server: rs}, nil
}

func (s *SessionToolServer) CallTool(w http.ResponseWriter, r *http.Request, identity SessionToolIdentity, id, params json.RawMessage) {
	if identity.Subject == "" || identity.ClientID == "" {
		s.server.writeRPCError(w, http.StatusForbidden, id, rpcAccessDenied, "exact session required")
		return
	}
	s.server.handleToolsCall(r.Context(), w, r, rsRequest{JSONRPC: "2.0", ID: id, Method: "tools/call", Params: params}, s.token(identity))
}

func (s *SessionToolServer) token(identity SessionToolIdentity) validatedToken {
	token := validatedToken{Subject: identity.Subject, ClientID: identity.ClientID, Scopes: map[string]struct{}{}, Roles: map[string]struct{}{}, Issuer: "session-runtime", Audience: []string{s.server.resource}, TokenType: "opaque", Binding: "bearer"}
	for _, scope := range identity.Scopes {
		token.Scopes[scope] = struct{}{}
	}
	return token
}

// ChangedTools returns the names whose listed definition is not the one their approved pin
// names, or whose definition or pin cannot be read: a session's list leaves them out, as the
// gateway's does.
func (s *SessionToolServer) ChangedTools(ctx context.Context, identity SessionToolIdentity, names []string) map[string]bool {
	rs, changed := s.server, map[string]bool{}
	if rs.keptPins == nil {
		return changed
	}
	var fetched bool
	var fetchErr error
	tok := s.token(identity)
	for _, name := range names {
		tool, fp := rs.pinToolName(name), ""
		held, err := rs.keptPins.HoldsPin(ctx, rs.tenant, tool)
		if err == nil && !held {
			rs.clearListDropAudit(name)
			continue
		}
		action := PinListDropLoadError
		if err == nil {
			if !fetched {
				fetched, fetchErr = true, rs.fetchToolsListForPin(ctx, gatedCall{tok: tok, tool: name})
			}
			if obs, _, observed := rs.lookupObservedTool(name); fetchErr != nil || !observed {
				action = PinListDropNoDefinition // the server did not say what the tool is now
			} else {
				fp = obs.pinFP
				dec, err := rs.keptPins.VerifyKeptPin(ctx, rs.tenant, tool, fp)
				switch {
				case err != nil:
				case dec.Allowed:
					rs.clearListDropAudit(name)
					continue
				case dec.RefusalKind == PinRefusalUnreadable:
					action = PinListDropUnreadable
				default:
					action = PinListDropDrifted
				}
			}
		}
		changed[name] = true
		if rs.shouldAuditListDrop(name, string(action)+":"+fp) {
			rs.auditTraced(ctx, tok, "tools/list", "", false, listDropAuditMessage(action, name, fp), "", "MCP04", "")
		}
	}
	return changed
}
