// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/connectors/teams"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// bridgeConfig is the operator's secret-bearing provisioning file named by
// OLIVARES_BRIDGE_CONFIG (mode 0600). Bot tokens and webhook signing secrets live
// strictly here (or in the sealed vault), never in SQLite/PostgreSQL or backups.
type bridgeConfig struct {
	Listen    string               `json:"listen"`
	Providers []bridgeProviderSpec `json:"providers"`
}

// bridgeProviderSpec provisions one external thread bridge provider profile.
type bridgeProviderSpec struct {
	Name          string            `json:"name"`
	Provider      string            `json:"provider"` // "slack" | "teams" | "webhook"
	Tenant        string            `json:"tenant"`
	SigningSecret string            `json:"signing_secret,omitempty"`
	BotToken      string            `json:"bot_token,omitempty"`
	TargetURL     string            `json:"target_url,omitempty"`
	ReplaySeconds int               `json:"replay_window_seconds,omitempty"`
	BotAppID      string            `json:"bot_app_id,omitempty"`
	MetadataURL   string            `json:"oidc_metadata_url,omitempty"`
	Issuers       []string          `json:"issuers,omitempty"`
	UserMap       map[string]string `json:"user_map,omitempty"`
}

// loadBridgeConfig reads the optional OLIVARES_BRIDGE_CONFIG provisioning file.
// A missing env var returns an empty config (the receiver is not mounted); a set
// path must be readable, valid JSON, and every provider profile must declare both
// a non-empty name and a non-empty tenant or startup fails closed.
func loadBridgeConfig(_ *slog.Logger) (bridgeConfig, error) {
	path := osGetenv("OLIVARES_BRIDGE_CONFIG")
	if path == "" {
		return bridgeConfig{}, nil
	}
	var cfg bridgeConfig
	if err := loadOperatorJSONConfig("OLIVARES_BRIDGE_CONFIG", path, &cfg); err != nil {
		return bridgeConfig{}, err
	}
	for i, p := range cfg.Providers {
		if strings.TrimSpace(p.Name) == "" {
			return bridgeConfig{}, fmt.Errorf("OLIVARES_BRIDGE_CONFIG: provider entry %d is missing required name", i)
		}
		if strings.TrimSpace(p.Tenant) == "" {
			return bridgeConfig{}, fmt.Errorf("OLIVARES_BRIDGE_CONFIG: provider %q is missing required tenant", strings.TrimSpace(p.Name))
		}
	}
	return cfg, nil
}

const maxBridgeReceiverBodyBytes = 64 * 1024

type compiledBridgeProvider struct {
	profileName string
	tenant      model.TenantID
	cfg         sessions.BridgeInboundConfig
}

// newBridgeReceiverHandler builds the dedicated composition-root HTTP surface
// `/bridge/{provider}/{bridge_id}` (separate from `/hitl/<name>`). Every inbound
// event is verified fail-closed before parsing business fields and never logs raw
// signing secrets, bot tokens, or message bodies.
func newBridgeReceiverHandler(cfg bridgeConfig, mod *sessions.Module, log *slog.Logger) (http.Handler, error) {
	if mod == nil {
		return nil, fmt.Errorf("bridge receiver: sessions module is required")
	}
	byProfile := make(map[string]compiledBridgeProvider, len(cfg.Providers))
	singleByProvider := make(map[string]compiledBridgeProvider, len(cfg.Providers))
	providerCounts := make(map[string]int, len(cfg.Providers))
	for i, p := range cfg.Providers {
		prov := strings.ToLower(strings.TrimSpace(p.Provider))
		if prov != sessions.BridgeProviderSlack && prov != sessions.BridgeProviderTeams && prov != sessions.BridgeProviderWebhook {
			return nil, fmt.Errorf("bridge receiver: unsupported provider %q", p.Provider)
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return nil, fmt.Errorf("bridge receiver: provider entry %d is missing required name", i)
		}
		tenant := model.TenantID(strings.TrimSpace(p.Tenant))
		if tenant == "" {
			return nil, fmt.Errorf("bridge receiver: provider %q is missing required tenant", name)
		}
		key := prov + ":" + name
		if _, dup := byProfile[key]; dup {
			return nil, fmt.Errorf("bridge receiver: duplicate provider profile %q", key)
		}
		userMap := make(map[string]model.ID, len(p.UserMap))
		for k, v := range p.UserMap {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				userMap[strings.TrimSpace(k)] = model.ID(strings.TrimSpace(v))
			}
		}
		inboundCfg := sessions.BridgeInboundConfig{
			Provider:           prov,
			ProviderConfigName: name,
			SigningSecret:      p.SigningSecret,
			BotAppID:           strings.TrimSpace(p.BotAppID),
			UserMap:            userMap,
		}
		if p.ReplaySeconds > 0 {
			inboundCfg.ReplayWindow = time.Duration(p.ReplaySeconds) * time.Second
		}
		if prov == sessions.BridgeProviderTeams {
			verifier, err := teams.NewVerifier(teams.VerifierConfig{
				AppID:       p.BotAppID,
				MetadataURL: p.MetadataURL,
				Issuers:     p.Issuers,
			})
			if err != nil {
				return nil, fmt.Errorf("bridge receiver: teams verifier for %q: %w", name, err)
			}
			inboundCfg.TeamsVerifier = verifier
		}
		compiled := compiledBridgeProvider{
			profileName: name,
			tenant:      tenant,
			cfg:         inboundCfg,
		}
		byProfile[key] = compiled
		providerCounts[prov]++
		if providerCounts[prov] == 1 {
			singleByProvider[prov] = compiled
		} else {
			delete(singleByProvider, prov)
		}
	}

	r := chi.NewRouter()
	r.Post("/bridge/{provider}/{bridge_id}", func(w http.ResponseWriter, req *http.Request) {
		provider := strings.ToLower(strings.TrimSpace(chi.URLParam(req, "provider")))
		bridgeID := model.ID(strings.TrimSpace(chi.URLParam(req, "bridge_id")))
		profile := strings.TrimSpace(req.Header.Get("X-Olivares-Bridge-Profile"))

		var (
			compiled compiledBridgeProvider
			ok       bool
		)
		if profile != "" {
			compiled, ok = byProfile[provider+":"+profile]
			if !ok {
				writeBridgeReceiverJSON(w, http.StatusNotFound, map[string]any{"error": "bridge provider profile not configured"})
				return
			}
		} else {
			if providerCounts[provider] > 1 {
				writeBridgeReceiverJSON(w, http.StatusBadRequest, map[string]any{"error": "ambiguous bridge provider profile: X-Olivares-Bridge-Profile header is required"})
				return
			}
			compiled, ok = singleByProvider[provider]
			if !ok {
				writeBridgeReceiverJSON(w, http.StatusNotFound, map[string]any{"error": "bridge provider not configured"})
				return
			}
		}

		// Tenant is bound strictly to the authenticated operator config profile;
		// untrusted request headers (such as X-Olivares-Tenant) are never consulted.
		tenant := compiled.tenant
		if tenant == "" {
			writeBridgeReceiverJSON(w, http.StatusInternalServerError, map[string]any{"error": "bridge provider tenant is not configured"})
			return
		}

		req.Body = http.MaxBytesReader(w, req.Body, maxBridgeReceiverBodyBytes)
		rawBody, err := io.ReadAll(req.Body)
		if err != nil {
			writeBridgeReceiverJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "request body exceeds 64 KiB limit"})
			return
		}

		res, err := mod.ProcessBridgeInbound(req.Context(), sessions.BridgeInboundRequest{
			Tenant:             tenant,
			BridgeID:           bridgeID,
			Provider:           provider,
			ProviderConfigName: compiled.profileName,
			Headers:            req.Header.Clone(),
			RawBody:            rawBody,
			Config:             compiled.cfg,
		})
		if err != nil {
			var edErr *api.EditionRequiredError
			if okEd := asEditionRequiredError(err, &edErr); okEd {
				writeBridgeReceiverJSON(w, http.StatusForbidden, api.EditionRefusalBody(edErr))
				return
			}
			if log != nil {
				log.Warn("bridge receiver inbound error", "provider", provider, "bridge_id", bridgeID.String(), "outcome", res.Outcome)
			}
		}
		if res.Challenge != "" {
			writeBridgeReceiverJSON(w, http.StatusOK, map[string]any{"challenge": res.Challenge})
			return
		}
		status := res.StatusCode
		if status == 0 {
			status = http.StatusOK
		}
		writeBridgeReceiverJSON(w, status, res)
	})
	return r, nil
}

func asEditionRequiredError(err error, dst **api.EditionRequiredError) bool {
	if ed, ok := err.(*api.EditionRequiredError); ok {
		*dst = ed
		return true
	}
	return false
}

func writeBridgeReceiverJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
