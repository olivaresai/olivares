// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"crypto/ed25519"
	"io"
	"log/slog"
	"strings"

	"github.com/olivaresai/olivares/connectors/contentsource"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	knowledgeschema "github.com/olivaresai/olivares/modules/schema/knowledge"
	"github.com/olivaresai/olivares/sdk"
)

type (
	knowledgeModulePort           = sessionContextPolicyResolver
	knowledgeOptionPort           = func(*struct{})
	knowledgeRetrievalScannerPort = any //nolint:unused // the type of editionPorts.retrievalDeepScanner, which cmd/olivares/wire_knowledge_enterprise.go fills (//go:build enterprise)
	knowledgeVectorIndexPort      = io.Closer
)

// knowledgeWiring holds no live knowledge module in a Community build: the Community
// export withholds modules/knowledge (EDITIONS R11-R13), while its registry placeholder
// registers its full schema (modules/schema/knowledge) and answers /v1/m/knowledge with
// 403 edition_required naming Engineer.
type knowledgeWiring struct {
	knowledge   knowledgeModulePort
	vectorIndex knowledgeVectorIndexPort
}

func memoryPortabilityOptions(ed25519.PrivateKey) []knowledgeOptionPort { return nil }

func newKnowledgeWiring(
	_ claudeInference,
	_ any,
	_ store.PolicyResolver,
	_ *complianceschema.Records,
	_ any,
	_ *slog.Logger,
	_ ...knowledgeOptionPort,
) (knowledgeWiring, []api.Module) {
	return knowledgeWiring{}, nil
}

func (knowledgeWiring) bindData(api.ModuleData, store.Store, *knowledgePlaneStatus, any) {
}

func (knowledgeWiring) bindWorkspaceSources(*auth.Authenticator, any, *auth.Authorizer, *auth.SecretStore, store.Store) {
}

func (knowledgeWiring) sourceRegistry() knowledgeSourceRegistry { return nil }

func buildGatewayRetrievalUpstream(knowledgeModulePort, store.Store, model.TenantID, func(context.Context, auth.Request) bool, []string, *slog.Logger) (mcpc.Upstream, error) {
	return nil, nil
}

// RetrievalToolPolicies returns the ToolPolicy entries for the retrieval tools
// when retrieval is declared on an MCP gateway resource server; in a build
// without modules/knowledge, the upstream stays nil (deny-closed).
func RetrievalToolPolicies(readScope string, writeScope ...string) []mcpc.ToolPolicy {
	readScope = strings.TrimSpace(readScope)
	if readScope == "" {
		readScope = "knowledge:retrieval:read"
	}
	ws := "knowledge:memory:write"
	if len(writeScope) > 0 && strings.TrimSpace(writeScope[0]) != "" {
		ws = strings.TrimSpace(writeScope[0])
	}
	return []mcpc.ToolPolicy{
		{Name: "search_kb", RequiredScope: readScope},
		{Name: "fetch_document", RequiredScope: readScope},
		{Name: "list_kbs", RequiredScope: readScope},
		{Name: "memory_search", RequiredScope: readScope},
		{Name: "memory_put", RequiredScope: ws},
	}
}

func contextPolicyOf(k knowledgeModulePort) sessionContextPolicyResolver {
	return k
}

func wrapSDKContentSource(sdk.ContentSource) contentsource.Source { return nil }

type composedKnowledge struct{}

func (composedKnowledge) Apply(context.Context, model.TenantID, knowledgeschema.ContextPolicyQuery) (knowledgeschema.EffectivePolicy, error) {
	return knowledgeschema.EffectivePolicy{}, nil
}

func (composedKnowledge) HasContextPolicies(context.Context, model.TenantID) (bool, error) {
	return false, nil
}

func announceKnowledgeWiring() knowledgeWiring {
	return knowledgeWiring{knowledge: composedKnowledge{}}
}
