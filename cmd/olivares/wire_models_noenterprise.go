// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/modules/liveingest"
	schemamodels "github.com/olivaresai/olivares/modules/schema/models"
	"github.com/olivaresai/olivares/sdk"
)

type modelsModulePort = any

// modelsWiring holds no live models module in a Community build: the modelsStandIn
// registers the module's schema and retirement step, serves GET /keys (EDITIONS.md P7
// governed provider-key references in every edition), and lets the server refuse every
// other route under /v1/m/models with 403 edition_required naming Engineer.
type modelsWiring struct{}

func newModelsWiring(
	_ *governance.Module,
	_ sourcescopeWiring,
	_ budgetChecker,
	_ *moduleActivity,
	_ *editionLiveGates,
	_ modelprovider.Doer,
	_ *liveingest.Module,
	log *slog.Logger,
) (modelsWiring, *inferenceProxyWiring, []api.Module, error) {
	// The governed Chat path's activation key is read here too, and a value that would wire it
	// is named at start rather than dropped in silence; a profiled execute stays refused as with
	// the key unset.
	if strings.TrimSpace(osGetenv(envModelGatewayChatMode)) == modelGatewayChatDevelopmentPrecheck && log != nil {
		log.Warn("models: the governed Chat execution path is part of Olivares AI Engineer, so the key is ignored in this edition",
			"key", envModelGatewayChatMode, "edition", "community", "pricing", pricingURL)
	}
	return modelsWiring{}, &inferenceProxyWiring{}, []api.Module{newModelsStandIn()}, nil
}

// The governed Chat path's activation key and the value that would wire it, as the licensed
// build reads them (modelsgatewayprofiles.go, which a build without the models module does not
// carry).
const (
	envModelGatewayChatMode             = "OLIVARES_MODEL_GATEWAY_CHAT_MODE"
	modelGatewayChatDevelopmentPrecheck = "development_precheck"
)

func (w modelsWiring) forProfile(moduleProfile) modelsWiring    { return w }
func (modelsWiring) module() modelsModulePort                   { return nil }
func (modelsWiring) knowledgeModelAccess() knowledgeModelAccess { return nil }
func (modelsWiring) bindAvailability(*bootState)                {}
func (modelsWiring) bindSessionModelAccess(*bootState)          {}

// modelsStandIn holds the models namespace in a Community build. The module is
// Engineer's (an internal design note (not shipped) P7) and the Community export withholds it, while
// reading masked provider-key governance references (GET /v1/m/models/keys) stays in
// every edition. The stand-in registers the module's full table schema and account
// retirement step (modules/schema/models), serves GET /keys under models:keys:read,
// and leaves every other route and verb to core/api's editionNamespace gate (403
// edition_required naming Engineer).
type modelsStandIn struct {
	spec modulespec.Spec
	mu   sync.RWMutex
	data api.ModuleData
}

var (
	_ api.Module         = (*modelsStandIn)(nil)
	_ api.EditionStandIn = (*modelsStandIn)(nil)
	_ api.DataConsumer   = (*modelsStandIn)(nil)
	_ sdk.Module         = (*modelsStandIn)(nil)
)

const standInModelsKeysRead auth.Permission = "models:keys:read"

type standInKeyRefDTO struct {
	ID           string `json:"id,omitempty"`
	RefKind      string `json:"ref_kind"`
	ProviderRef  string `json:"provider_ref"`
	ExtID        string `json:"ext_id"`
	Name         string `json:"name"`
	WorkspaceRef string `json:"workspace_ref,omitempty"`
	Status       string `json:"status"`
	Hint         string `json:"hint,omitempty"`
	OwnerRef     string `json:"owner_ref,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
}

func newModelsStandIn() *modelsStandIn {
	s := &modelsStandIn{}
	for _, spec := range modulespec.All() {
		if spec.Namespace == "models" {
			s.spec = spec
		}
	}
	return s
}

func (*modelsStandIn) APINamespace() string   { return "models" }
func (*modelsStandIn) IsEditionStandIn() bool { return true }
func (*modelsStandIn) Permissions() []auth.Permission {
	return []auth.Permission{standInModelsKeysRead}
}

func (s *modelsStandIn) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/keys", standInModelsKeysRead, s.handleListKeys)
}

func (s *modelsStandIn) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name: s.spec.Name, Version: "0.1.0", APIVersion: sdk.APIVersion, Type: sdk.TypeModule,
		Title: s.spec.Title,
		Description: "Masked provider-key governance references, which every edition holds. " +
			api.NewEditionRequired(s.spec.Edition, s.spec.Namespace, s.spec.Title).Error(),
	}
}

func (*modelsStandIn) Init(context.Context, sdk.Host) error { return nil }
func (*modelsStandIn) Start(context.Context) error          { return nil }
func (*modelsStandIn) Stop(context.Context) error           { return nil }
func (*modelsStandIn) RegisterSchema(reg store.ExtensionRegistry) error {
	return schemamodels.Register(reg)
}

func (s *modelsStandIn) UseData(d api.ModuleData) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = d
}

func (s *modelsStandIn) currentData() api.ModuleData {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data
}

func (s *modelsStandIn) RetirementStep() auth.RetirementStep {
	return schemamodels.RetirementStep(s.currentData)
}

func (*modelsStandIn) RetirementCovers() []string { return schemamodels.RetirementCovers() }

// OperationDocumentation publishes the response schema for GET /keys so the Community
// OpenAPI document matches the licensed models module byte for byte on that route.
func (*modelsStandIn) OperationDocumentation(method, pattern string) (api.ModuleOperationDocumentation, bool) {
	if method != http.MethodGet || pattern != "/keys" {
		return api.ModuleOperationDocumentation{}, false
	}
	schema := oas.Overlay(oas.SchemaFor[api.ListResponse[standInKeyRefDTO]](), oas.Obj("properties", oas.Obj(
		"items", oas.Obj("type", "array", "items", oas.SchemaFor[standInKeyRefDTO]()))))
	responses := api.GenericModuleResponses()
	responses["200"] = oas.JSONRespSchema("A page of the key and workspace references", schema)
	return api.ModuleOperationDocumentation{Responses: responses}, true
}

// handleListKeys lists key/workspace governance references, optionally filtered
// by ref_kind, provider_ref or status.
func (s *modelsStandIn) handleListKeys(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	q := model.Query{}
	if c := r.URL.Query().Get("cursor"); c != "" {
		q.Cursor = c
	}
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			q.Limit = n
		}
	}
	if v := r.URL.Query().Get("ref_kind"); v != "" {
		q.Filters = append(q.Filters, model.Filter{Column: schemamodels.ColRefKind, Op: model.OpEq, Value: v})
	}
	if v := r.URL.Query().Get("provider_ref"); v != "" {
		q.Filters = append(q.Filters, model.Filter{Column: schemamodels.ColProviderRef, Op: model.OpEq, Value: v})
	}
	if v := r.URL.Query().Get("status"); v != "" {
		q.Filters = append(q.Filters, model.Filter{Column: schemamodels.ColKeyStatus, Op: model.OpEq, Value: v})
	}
	out := api.ListResponse[standInKeyRefDTO]{Items: []standInKeyRefDTO{}}
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(schemamodels.KeyRefKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), q)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			out.Items = append(out.Items, standInKeyRefDTO{
				ID:           rec.String(model.ColID),
				RefKind:      rec.String(schemamodels.ColRefKind),
				ProviderRef:  rec.String(schemamodels.ColProviderRef),
				ExtID:        rec.String(schemamodels.ColExtID),
				Name:         rec.String(schemamodels.ColKeyName),
				WorkspaceRef: rec.String(schemamodels.ColWorkspaceRef),
				Status:       rec.String(schemamodels.ColKeyStatus),
				Hint:         rec.String(schemamodels.ColHint),
				OwnerRef:     rec.String(schemamodels.ColOwnerRef),
				CreatedAt:    rec.String(schemamodels.ColCreatedAt),
			})
		}
		out.Cursor, out.HasMore = page.Cursor, page.HasMore
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			api.WriteJSON(w, http.StatusConflict, api.ModuleErrorBody("version conflict"))
			return
		}
		status, body, _ := api.StoreErrorBody(err)
		api.WriteJSON(w, status, body)
		return
	}
	api.WriteJSON(w, http.StatusOK, out)
}
