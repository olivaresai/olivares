// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// sessionCommunicationCredentialSource is the private composition bridge from
// the sessions runtime to core/auth's communication-session issuer. Every field
// is server-derived after Claim admission; no HTTP payload can select a purpose
// or widen the issuer's four-permission ceiling.
type sessionCommunicationCredentialSource struct {
	authenticator *auth.Authenticator
}

func (s sessionCommunicationCredentialSource) Mint(
	ctx context.Context,
	req sessions.CommunicationSessionCredentialRequest,
) (sessions.CommunicationSessionCredential, error) {
	if s.authenticator == nil {
		return sessions.CommunicationSessionCredential{}, fmt.Errorf(
			"communication-session credential issuer is not wired",
		)
	}
	actor, err := auth.NewSystemOperator(
		"sessions-runtime",
		"mint a purpose-restricted communication credential for an admitted session process",
	)
	if err != nil {
		return sessions.CommunicationSessionCredential{}, err
	}
	issued, err := s.authenticator.IssueCommunicationSessionCredential(
		ctx, actor, communicationSessionCredentialSpec(req),
	)
	if err != nil {
		return sessions.CommunicationSessionCredential{}, err
	}
	return sessions.CommunicationSessionCredential{
		ID: issued.ID, Token: issued.Token, Tenant: issued.Tenant,
		WorkspaceID: issued.WorkspaceID, SessionRef: issued.SessionRef,
		RunRef: issued.RunRef, AgentRef: issued.AgentRef,
		ClaimFence: issued.ClaimFence, NotAfter: issued.ExpiresAt,
	}, nil
}

func (s sessionCommunicationCredentialSource) Renew(
	ctx context.Context,
	id model.ID,
	expected sessions.CommunicationSessionCredentialRequest,
) (time.Time, error) {
	if s.authenticator == nil {
		return time.Time{}, fmt.Errorf("communication-session credential issuer is not wired")
	}
	actor, err := auth.NewSystemOperator(
		"sessions-runtime",
		"renew an admitted communication credential after its live Claim heartbeat",
	)
	if err != nil {
		return time.Time{}, err
	}
	return s.authenticator.RenewCommunicationSessionCredential(
		ctx, actor, id, communicationSessionCredentialSpec(expected),
	)
}

func (s sessionCommunicationCredentialSource) Revoke(
	ctx context.Context,
	id model.ID,
	expected sessions.CommunicationSessionCredentialRequest,
) error {
	if s.authenticator == nil {
		return fmt.Errorf("communication-session credential issuer is not wired")
	}
	actor, err := auth.NewSystemOperator(
		"sessions-runtime",
		"revoke an admitted communication credential after its authority ended",
	)
	if err != nil {
		return err
	}
	return s.authenticator.RevokeCommunicationSessionCredential(
		ctx, actor, id, communicationSessionCredentialSpec(expected),
	)
}

func communicationSessionCredentialSpec(
	req sessions.CommunicationSessionCredentialRequest,
) auth.CommunicationSessionCredentialSpec {
	return auth.CommunicationSessionCredentialSpec{
		Tenant: req.Tenant, WorkspaceID: req.WorkspaceID,
		SessionRef: req.SessionRef, RunRef: req.RunRef,
		AgentRef: req.AgentRef, ClaimFence: req.ClaimFence,
	}
}

type protocolChannelLocalResourceReader interface {
	ResolveProtocolChannelLocalResource(
		context.Context,
		model.TenantID,
		sessions.ProtocolLocalResourceRequest,
	) (sessions.ProtocolLocalResourceProjection, error)
}

// protocolLocalResourceResolver is the read-only composition adapter for
// Protocol Composer previews. Agent selectors use the canonical Identity ID,
// models come from the governed core catalog, and Channels remain sessions-
// owned behind a narrow projection reader.
type protocolLocalResourceResolver struct {
	store    store.Store
	channels protocolChannelLocalResourceReader
}

func (r protocolLocalResourceResolver) ResolveProtocolLocalResource(
	ctx context.Context,
	tenant model.TenantID,
	request sessions.ProtocolLocalResourceRequest,
) (sessions.ProtocolLocalResourceProjection, error) {
	if r.store == nil || tenant.IsZero() || tenant.IsSystem() ||
		request.WorkspaceID.IsZero() || request.ID.IsZero() {
		return sessions.ProtocolLocalResourceProjection{}, fmt.Errorf("protocol local resource resolver is unavailable")
	}
	switch request.Kind {
	case sessions.BindingLocalAgent:
		return r.resolveAgent(ctx, tenant, request)
	case sessions.BindingLocalModel:
		return r.resolveModel(ctx, tenant, request)
	case sessions.BindingLocalChannel:
		if r.channels == nil {
			return sessions.ProtocolLocalResourceProjection{}, fmt.Errorf("protocol channel resolver is unavailable")
		}
		return r.channels.ResolveProtocolChannelLocalResource(ctx, tenant, request)
	default:
		return sessions.ProtocolLocalResourceProjection{}, fmt.Errorf("unsupported protocol local resource kind")
	}
}

func (r protocolLocalResourceResolver) resolveAgent(
	ctx context.Context,
	tenant model.TenantID,
	request sessions.ProtocolLocalResourceRequest,
) (sessions.ProtocolLocalResourceProjection, error) {
	var result sessions.ProtocolLocalResourceProjection
	err := r.store.View(ctx, tenant, func(sc store.Scope) error {
		identity, err := sc.Identities().Get(ctx, request.ID)
		if err != nil {
			return err
		}
		agents, page, err := sc.Agents().List(ctx, model.Query{
			Filters: []model.Filter{{Column: "identity_id", Op: model.OpEq, Value: request.ID.String()}},
			Limit:   100,
		})
		if err != nil {
			return err
		}
		if page.HasMore {
			return fmt.Errorf("agent identity projection is truncated")
		}
		matching := make([]model.Agent, 0, 1)
		for _, agent := range agents {
			workspaceID := agent.WorkspaceID
			if workspaceID.IsZero() {
				workspace, err := sc.DefaultWorkspace(ctx)
				if err != nil {
					return err
				}
				workspaceID = workspace.ID
			}
			if workspaceID == request.WorkspaceID {
				matching = append(matching, agent)
			}
		}
		if len(matching) != 1 {
			return store.ErrNotFound
		}
		agent := matching[0]
		labels := agent.Labels
		if labels == nil {
			labels = map[string]any{}
		}
		metadata := agent.Metadata
		if metadata == nil {
			metadata = map[string]any{}
		}
		result = sessions.ProtocolLocalResourceProjection{
			WorkspaceID: request.WorkspaceID, Kind: request.Kind, ID: request.ID,
			Version: max(agent.Version, identity.Version),
			Fields: map[string]any{
				"agent.id": agent.ID.String(), "agent.workspace_id": request.WorkspaceID.String(),
				"agent.name": agent.Name, "agent.kind": agent.Kind,
				"agent.status": string(agent.Status), "agent.external_id": identity.ExternalID,
				"agent.identity_id": identity.ID.String(), "agent.labels": labels, "agent.metadata": metadata,
			},
		}
		return nil
	})
	return result, err
}

func (r protocolLocalResourceResolver) resolveModel(
	ctx context.Context,
	tenant model.TenantID,
	request sessions.ProtocolLocalResourceRequest,
) (sessions.ProtocolLocalResourceProjection, error) {
	var result sessions.ProtocolLocalResourceProjection
	err := r.store.View(ctx, tenant, func(sc store.Scope) error {
		entry, err := sc.Models().Get(ctx, request.ID)
		if err != nil {
			return err
		}
		metadata := entry.Metadata
		if metadata == nil {
			metadata = map[string]any{}
		}
		providerID := ""
		if !entry.ProviderID.IsZero() {
			providerID = entry.ProviderID.String()
		}
		result = sessions.ProtocolLocalResourceProjection{
			WorkspaceID: request.WorkspaceID, Kind: request.Kind, ID: entry.ID, Version: entry.Version,
			Fields: map[string]any{
				"model.id": entry.ID.String(), "model.name": entry.Name, "model.family": entry.Family,
				"model.status": string(entry.Status), "model.provider_id": providerID,
				"model.modality": entry.Modality, "model.context_window": entry.ContextWindow,
				"model.metadata": metadata,
			},
		}
		return nil
	})
	return result, err
}

// protocolBindingReconcileMux keeps the sessions REST surface protocol-neutral.
// Routes may be installed after module construction because the MCP gateway is
// composed later than the sessions module; reads and late registration are
// synchronized.
type protocolBindingReconcileMux struct {
	mu     sync.RWMutex
	routes map[sessions.BindingProtocol]sessions.ProtocolBindingRemoteReconciler
}

func newProtocolBindingReconcileMux() *protocolBindingReconcileMux {
	return &protocolBindingReconcileMux{
		routes: make(map[sessions.BindingProtocol]sessions.ProtocolBindingRemoteReconciler),
	}
}

func (m *protocolBindingReconcileMux) Use(
	protocol sessions.BindingProtocol,
	reconciler sessions.ProtocolBindingRemoteReconciler,
) error {
	if m == nil || reconciler == nil ||
		(protocol != sessions.BindingProtocolA2A && protocol != sessions.BindingProtocolMCP) {
		return fmt.Errorf("protocol binding reconcile: invalid adapter registration")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if current := m.routes[protocol]; current != nil {
		return fmt.Errorf("protocol binding reconcile: adapter for %q is already registered", protocol)
	}
	m.routes[protocol] = reconciler
	return nil
}

func (m *protocolBindingReconcileMux) route(
	protocol sessions.BindingProtocol,
) (sessions.ProtocolBindingRemoteReconciler, error) {
	if m == nil {
		return nil, fmt.Errorf("protocol binding reconcile: multiplexer is unavailable")
	}
	m.mu.RLock()
	reconciler := m.routes[protocol]
	m.mu.RUnlock()
	if reconciler == nil {
		return nil, fmt.Errorf("protocol binding reconcile: %q: %w", protocol, sessions.ErrProtocolBindingNoGateway)
	}
	return reconciler, nil
}

func (m *protocolBindingReconcileMux) TestProtocolBinding(
	ctx context.Context,
	tenant model.TenantID,
	request sessions.ProtocolBindingReconcileRequest,
) (sessions.ProtocolBindingReconcileResult, error) {
	reconciler, err := m.route(request.Binding.Protocol)
	if err != nil {
		return sessions.ProtocolBindingReconcileResult{}, err
	}
	return reconciler.TestProtocolBinding(ctx, tenant, request)
}

func (m *protocolBindingReconcileMux) ReconcileProtocolBinding(
	ctx context.Context,
	tenant model.TenantID,
	request sessions.ProtocolBindingReconcileRequest,
) (sessions.ProtocolBindingReconcileResult, error) {
	reconciler, err := m.route(request.Binding.Protocol)
	if err != nil {
		return sessions.ProtocolBindingReconcileResult{}, err
	}
	return reconciler.ReconcileProtocolBinding(ctx, tenant, request)
}

// envCommunicationActivation is the REQUESTED K3 configuration. It is
// deliberately separate from effective readiness: "on" asks boot to bind the
// pump witness and enable the dual runtime credential posture before the first
// leadership election, so promotion recovery runs; whether a credential can
// actually be minted is decided per launch from the effective readiness
// conjunction, never from this flag alone.
const envCommunicationActivation = "OLIVARES_COMMUNICATION_ACTIVATION"

const (
	envCommunicationCursorKeyringFile = "OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE"
	communicationCursorKeyringFormat  = "olivares.communication-cursor-keyring.v1"
	communicationCursorKeyringMaxKeys = 32
)

const (
	localCommunicationContentKeyFile = "communication-content-keyring.json"
	localCommunicationCursorKeyFile  = "communication-cursor-keyring.json"
)

func wipeCommunicationContentBytes(value []byte) {
	for index := range value {
		value[index] = 0
	}
}

func orDefaultStr(v, d string) string { //nolint:unused // used by cmd/olivares/voicedispatch_load.go (//go:build enterprise)
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}
