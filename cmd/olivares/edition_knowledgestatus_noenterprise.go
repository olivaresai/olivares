// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

const (
	reasonEmbeddingsConfigured = "embeddings_provider_configured"
	reasonEmbeddingsMissing    = "embeddings_provider_missing"
	reasonEmbeddingsIncomplete = "embeddings_config_incomplete"
	reasonKnowledgeUnwired     = "knowledge_status_provider_unwired"

	communityGuardProfileACLAware = "acl_aware"
)

// knowledgeModelAccess is kept here so Community builds share the function signature
// with modelsWiring without linking modules/knowledge.
type knowledgeModelAccess func(ctx context.Context, tenant model.TenantID, principal auth.Principal, providerRef, modelRef string) (allowed bool, reason string, err error) //nolint:unused

func knowledgePostureFor(reason string) api.CapabilityPosture {
	switch reason {
	case reasonEmbeddingsConfigured:
		return api.PostureReady
	case reasonEmbeddingsMissing:
		return api.PostureNotConfigured
	default:
		return api.PostureImpaired
	}
}

type knowledgePlaneStatus struct {
	mu  sync.RWMutex
	cur api.KnowledgeStatus
	log *slog.Logger
}

func newKnowledgePlaneStatus(initial api.KnowledgeStatus, log *slog.Logger) *knowledgePlaneStatus {
	if initial.EmbedderKind == "" {
		initial = localHashKnowledgeStatus(reasonEmbeddingsMissing)
	}
	return &knowledgePlaneStatus{cur: initial, log: log}
}

func localHashKnowledgeStatus(reason string) api.KnowledgeStatus {
	return api.KnowledgeStatus{EmbedderKind: "local-hash", RetrievalSemantic: false, Reason: reason, Posture: knowledgePostureFor(reason), GuardProfile: communityGuardProfileACLAware}
}

func semanticKnowledgeStatus(reason string) api.KnowledgeStatus {
	return api.KnowledgeStatus{EmbedderKind: "semantic", RetrievalSemantic: true, Reason: reason, Posture: api.PostureReady, GuardProfile: communityGuardProfileACLAware}
}

func (s *knowledgePlaneStatus) KnowledgeStatus(context.Context) api.KnowledgeStatus {
	if s == nil {
		return localHashKnowledgeStatus(reasonKnowledgeUnwired)
	}
	s.mu.RLock()
	cur := s.cur
	s.mu.RUnlock()
	cur.GuardProfile = communityGuardProfileACLAware
	cur.GuardWarning = ""
	cur.GuardDowngradeCount = 0
	cur.GuardPublicOnlyKBs = nil
	return cur
}

func (s *knowledgePlaneStatus) set(next api.KnowledgeStatus) {
	if s == nil {
		return
	}
	if next.EmbedderKind == "" {
		next.EmbedderKind = "local-hash"
	}
	if next.GuardProfile == "" {
		next.GuardProfile = communityGuardProfileACLAware
	}
	s.mu.Lock()
	s.cur = next
	s.mu.Unlock()
}
