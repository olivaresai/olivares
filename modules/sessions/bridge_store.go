// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ThreadBridge is the domain representation of one bidirectional external-thread ↔ session binding.
// Bot tokens and webhook signing secrets are never stored in SQL; ProviderConfigName references
// an out-of-store operator config entry (OLIVARES_BRIDGE_CONFIG) or vault secret.
type ThreadBridge struct {
	ID                  model.ID `json:"id"`
	OwnerUserID         model.ID `json:"owner_user_id"`
	RunRef              string   `json:"run_ref"`
	Provider            string   `json:"provider"`
	ProviderConfigName  string   `json:"provider_config_name"`
	ExternalWorkspaceID string   `json:"external_workspace_id"`
	ExternalChannelID   string   `json:"external_channel_id"`
	ExternalThreadID    string   `json:"external_thread_id"`
	AllowCrossUser      bool     `json:"allow_cross_user"`
	State               string   `json:"state"`
	MaxInboundPerHour   int64    `json:"max_inbound_per_hour"`
	ExpiresAt           string   `json:"expires_at"`
	LastInboundEventID  string   `json:"last_inbound_event_id,omitempty"`
	Version             int64    `json:"version"`
	CreatedAt           string   `json:"created_at"`
	UpdatedAt           string   `json:"updated_at"`
}

// ThreadBridgeEvent is one minimal-data dedup and audit correlation record for a bridge.
// Raw message text is never persisted; only ContentSHA256 is stored.
type ThreadBridgeEvent struct {
	ID              model.ID `json:"id"`
	BridgeID        model.ID `json:"bridge_id"`
	Direction       string   `json:"direction"`
	ExternalEventID string   `json:"external_event_id"`
	ActorUserID     model.ID `json:"actor_user_id,omitempty"`
	ContentSHA256   string   `json:"content_sha256"`
	Outcome         string   `json:"outcome"`
	CreatedAt       string   `json:"created_at"`
}

// CreateThreadBridgeInput is the validated payload for POST /v1/m/sessions/bridges.
type CreateThreadBridgeInput struct {
	RunRef              string `json:"run_ref"`
	Provider            string `json:"provider"`
	ProviderConfigName  string `json:"provider_config_name"`
	ExternalWorkspaceID string `json:"external_workspace_id"`
	ExternalChannelID   string `json:"external_channel_id"`
	ExternalThreadID    string `json:"external_thread_id"`
	AllowCrossUser      bool   `json:"allow_cross_user,omitempty"`
	MaxInboundPerHour   int64  `json:"max_inbound_per_hour,omitempty"`
	TTLSeconds          int64  `json:"ttl_seconds,omitempty"`
	ExpiresAt           string `json:"expires_at,omitempty"`
}

// UpdateThreadBridgeInput is the partial-update payload for PATCH /v1/m/sessions/bridges/{id}.
type UpdateThreadBridgeInput struct {
	AllowCrossUser    *bool   `json:"allow_cross_user,omitempty"`
	MaxInboundPerHour *int64  `json:"max_inbound_per_hour,omitempty"`
	ExpiresAt         *string `json:"expires_at,omitempty"`
	State             *string `json:"state,omitempty"`
}

var (
	bridgeConfigNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

	errBridgeEngineerRequired = api.NewEditionRequired(license.EditionEngineer, "channels", "Bidirectional thread bridging")
	errBridgeBusinessCross    = api.NewEditionRequired(license.EditionBusiness, "ent:session-steering", "Shared cross-user thread bridges")
)

func validBridgeProvider(p string) bool {
	switch p {
	case BridgeProviderSlack, BridgeProviderTeams, BridgeProviderWebhook:
		return true
	default:
		return false
	}
}

func validBridgeState(s string) bool {
	switch s {
	case BridgeStateActive, BridgeStatePaused, BridgeStateClosed, BridgeStateOwnerRetired:
		return true
	default:
		return false
	}
}

func validBridgeIdentifier(s string) bool {
	if s == "" || len(s) > bridgeMaxIdentifierBytes {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func bridgeEditionCovers(editionFn func() string, want string) bool {
	if editionFn == nil {
		return false
	}
	return license.EditionCovers(editionFn(), want)
}

func bridgeIsExpired(expiresAt string, now time.Time) bool {
	exp, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(expiresAt))
	if err != nil {
		return true
	}
	return !exp.After(now)
}

func bridgeFromRecord(r model.Record) ThreadBridge {
	return ThreadBridge{
		ID:                  model.ID(r.String(model.ColID)),
		OwnerUserID:         model.ID(r.String(colBridgeOwnerUserID)),
		RunRef:              r.String(colBridgeRunRef),
		Provider:            r.String(colBridgeProvider),
		ProviderConfigName:  r.String(colBridgeProviderConfigName),
		ExternalWorkspaceID: r.String(colBridgeExternalWorkspaceID),
		ExternalChannelID:   r.String(colBridgeExternalChannelID),
		ExternalThreadID:    r.String(colBridgeExternalThreadID),
		AllowCrossUser:      r.Bool(colBridgeAllowCrossUser),
		State:               r.String(colBridgeState),
		MaxInboundPerHour:   r.Int(colBridgeMaxInboundPerHour),
		ExpiresAt:           r.String(colBridgeExpiresAt),
		LastInboundEventID:  r.String(colBridgeLastInboundEventID),
		Version:             r.Int(model.ColVersion),
		CreatedAt:           r.String(model.ColCreatedAt),
		UpdatedAt:           r.String(model.ColUpdatedAt),
	}
}

func bridgeToRecord(b ThreadBridge) model.Record {
	rec := model.Record{
		colBridgeOwnerUserID:         b.OwnerUserID.String(),
		colBridgeRunRef:              b.RunRef,
		colBridgeProvider:            b.Provider,
		colBridgeProviderConfigName:  b.ProviderConfigName,
		colBridgeExternalWorkspaceID: b.ExternalWorkspaceID,
		colBridgeExternalChannelID:   b.ExternalChannelID,
		colBridgeExternalThreadID:    b.ExternalThreadID,
		colBridgeAllowCrossUser:      b.AllowCrossUser,
		colBridgeState:               b.State,
		colBridgeMaxInboundPerHour:   b.MaxInboundPerHour,
		colBridgeExpiresAt:           b.ExpiresAt,
		colBridgeLastInboundEventID:  b.LastInboundEventID,
	}
	if !b.ID.IsZero() {
		rec[model.ColID] = b.ID.String()
	}
	if b.Version > 0 {
		rec[model.ColVersion] = b.Version
	}
	return rec
}

func bridgeEventFromRecord(r model.Record) ThreadBridgeEvent {
	return ThreadBridgeEvent{
		ID:              model.ID(r.String(model.ColID)),
		BridgeID:        model.ID(r.String(colBridgeEventBridgeID)),
		Direction:       r.String(colBridgeEventDirection),
		ExternalEventID: r.String(colBridgeEventExternalEventID),
		ActorUserID:     model.ID(r.String(colBridgeEventActorUserID)),
		ContentSHA256:   r.String(colBridgeEventContentSHA256),
		Outcome:         r.String(colBridgeEventOutcome),
		CreatedAt:       r.String(model.ColCreatedAt),
	}
}

func bridgeEventToRecord(e ThreadBridgeEvent) model.Record {
	rec := model.Record{
		colBridgeEventBridgeID:        e.BridgeID.String(),
		colBridgeEventDirection:       e.Direction,
		colBridgeEventExternalEventID: e.ExternalEventID,
		colBridgeEventActorUserID:     e.ActorUserID.String(),
		colBridgeEventContentSHA256:   e.ContentSHA256,
		colBridgeEventOutcome:         e.Outcome,
	}
	if !e.ID.IsZero() {
		rec[model.ColID] = e.ID.String()
	}
	return rec
}

func appendBridgeAudit(ctx context.Context, sc store.Scope, actor, actorKind, action string, bridgeID model.ID, meta map[string]any) error {
	if actor == "" {
		actor = model.ActorSystem
	}
	if actorKind == "" {
		actorKind = model.ActorSystem
	}
	payloadBytes, err := json.Marshal(struct {
		Action   string         `json:"action"`
		BridgeID string         `json:"bridge_id"`
		Meta     map[string]any `json:"meta,omitempty"`
	}{
		Action:   action,
		BridgeID: bridgeID.String(),
		Meta:     meta,
	})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(payloadBytes)
	_, err = sc.Audit().Append(ctx, model.AuditDraft{
		Actor:       actor,
		ActorKind:   actorKind,
		Action:      action,
		TargetKind:  threadBridgeKind,
		TargetID:    bridgeID,
		PayloadHash: sum[:],
		Meta:        meta,
	})
	return err
}

func hashBridgeContent(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func validateBridgeExpiry(now time.Time, rawExpiresAt string, ttlSeconds int64) (string, error) {
	if rawExpiresAt != "" && ttlSeconds > 0 {
		return "", badRequest("specify either expires_at or ttl_seconds, not both")
	}
	var exp time.Time
	switch {
	case rawExpiresAt != "":
		parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rawExpiresAt))
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, strings.TrimSpace(rawExpiresAt))
			if err != nil {
				return "", badRequest("expires_at must be a valid RFC3339 timestamp")
			}
		}
		exp = parsed.UTC()
	case ttlSeconds > 0:
		exp = now.UTC().Add(time.Duration(ttlSeconds) * time.Second)
	default:
		exp = now.UTC().Add(bridgeDefaultTTL)
	}
	if !exp.After(now.UTC()) {
		return "", badRequest("expires_at must be in the future")
	}
	if exp.Sub(now.UTC()) > bridgeMaxTTL {
		return "", badRequest("bridge TTL cannot exceed 30 days")
	}
	return exp.Format(time.RFC3339Nano), nil
}

func (m *Module) createBridge(ctx context.Context, tenant model.TenantID, ownerID model.ID, isAdmin bool, actor, actorKind string, in CreateThreadBridgeInput) (ThreadBridge, error) {
	if m.Data == nil {
		return ThreadBridge{}, &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	if !bridgeEditionCovers(m.BridgeEdition, license.EditionEngineer) {
		return ThreadBridge{}, errBridgeEngineerRequired
	}
	if ownerID.IsZero() {
		return ThreadBridge{}, badRequest("a human owner user id is required to create a thread bridge")
	}
	if in.AllowCrossUser && !bridgeEditionCovers(m.BridgeEdition, license.EditionBusiness) {
		return ThreadBridge{}, errBridgeBusinessCross
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if !validBridgeProvider(provider) {
		return ThreadBridge{}, badRequest("provider must be one of slack, teams or webhook")
	}
	runRef := strings.TrimSpace(in.RunRef)
	if !validBridgeIdentifier(runRef) {
		return ThreadBridge{}, badRequest("run_ref is required")
	}
	cfgName := strings.TrimSpace(in.ProviderConfigName)
	if !bridgeConfigNamePattern.MatchString(cfgName) {
		return ThreadBridge{}, badRequest("provider_config_name must be a safe operator config profile name (never a raw token or secret)")
	}
	extWS := strings.TrimSpace(in.ExternalWorkspaceID)
	extCh := strings.TrimSpace(in.ExternalChannelID)
	extThread := strings.TrimSpace(in.ExternalThreadID)
	if !validBridgeIdentifier(extWS) || !validBridgeIdentifier(extCh) || !validBridgeIdentifier(extThread) {
		return ThreadBridge{}, badRequest("external_workspace_id, external_channel_id and external_thread_id are required")
	}
	maxPerHour := in.MaxInboundPerHour
	if maxPerHour == 0 {
		maxPerHour = bridgeDefaultMaxInboundPerHour
	}
	if maxPerHour < 1 || maxPerHour > bridgeHardMaxInboundPerHour {
		return ThreadBridge{}, badRequest("max_inbound_per_hour must be between 1 and 120")
	}
	now := m.now().UTC()
	expiresAt, err := validateBridgeExpiry(now, in.ExpiresAt, in.TTLSeconds)
	if err != nil {
		return ThreadBridge{}, err
	}
	bridge := ThreadBridge{
		OwnerUserID:         ownerID,
		RunRef:              runRef,
		Provider:            provider,
		ProviderConfigName:  cfgName,
		ExternalWorkspaceID: extWS,
		ExternalChannelID:   extCh,
		ExternalThreadID:    extThread,
		AllowCrossUser:      in.AllowCrossUser,
		State:               BridgeStateActive,
		MaxInboundPerHour:   maxPerHour,
		ExpiresAt:           expiresAt,
	}
	var created ThreadBridge
	writeBridge := func(sc store.Scope) error {
		runRepo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		runRec, err := findRunRec(ctx, runRepo, runRef)
		if err != nil {
			return err
		}
		if !isAdmin {
			launcher := strings.TrimSpace(runRec.String(colRunLauncherUserID))
			if launcher == "" || launcher != ownerID.String() {
				return &runErr{http.StatusForbidden, "only the session run owner or a bridge administrator can bind a thread bridge to this run"}
			}
		}
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, bridgeToRecord(bridge))
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				return conflictErr("a thread bridge already exists for this external thread")
			}
			return err
		}
		created = bridgeFromRecord(rec)
		return appendBridgeAudit(ctx, sc, actor, actorKind, auditBridgeCreate, created.ID, map[string]any{
			"provider":             created.Provider,
			"provider_config_name": created.ProviderConfigName,
			"run_ref":              created.RunRef,
			"allow_cross_user":     created.AllowCrossUser,
			"max_inbound_per_hour": created.MaxInboundPerHour,
			"expires_at":           created.ExpiresAt,
		})
	}
	if reader := m.standingFor(ctx); reader != nil {
		err = auth.FencedWrite(ctx, reader, tenant, []model.ID{ownerID}, auth.FenceDirectory,
			func(write func(store.Scope) error) error { return m.Data.Mutate(ctx, tenant, write) },
			func(sc store.Scope, _ bool) error { return writeBridge(sc) },
		)
	} else {
		err = m.Data.Mutate(ctx, tenant, writeBridge)
	}
	if err != nil {
		return ThreadBridge{}, err
	}
	return created, nil
}

func (m *Module) getBridge(ctx context.Context, tenant model.TenantID, id model.ID) (ThreadBridge, error) {
	if m.Data == nil {
		return ThreadBridge{}, &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	var out ThreadBridge
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		out = bridgeFromRecord(rec)
		return nil
	})
	return out, err
}

func (m *Module) listBridges(ctx context.Context, tenant model.TenantID, ownerID model.ID, allOwners bool, q model.Query) ([]ThreadBridge, model.Page, error) {
	if m.Data == nil {
		return nil, model.Page{}, &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	if !allOwners {
		q.Filters = append(q.Filters, eq(colBridgeOwnerUserID, ownerID.String()))
	}
	var (
		items []ThreadBridge
		page  model.Page
	)
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		recs, p, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		items = make([]ThreadBridge, 0, len(recs))
		for _, rec := range recs {
			items = append(items, bridgeFromRecord(rec))
		}
		page = p
		return nil
	})
	return items, page, err
}

func (m *Module) updateBridge(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string, patch UpdateThreadBridgeInput) (ThreadBridge, error) {
	if m.Data == nil {
		return ThreadBridge{}, &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	if !bridgeEditionCovers(m.BridgeEdition, license.EditionEngineer) {
		return ThreadBridge{}, errBridgeEngineerRequired
	}
	if patch.AllowCrossUser != nil && *patch.AllowCrossUser && !bridgeEditionCovers(m.BridgeEdition, license.EditionBusiness) {
		return ThreadBridge{}, errBridgeBusinessCross
	}
	activating := patch.State != nil && strings.TrimSpace(*patch.State) == BridgeStateActive
	if activating {
		existing, err := m.getBridge(ctx, tenant, id)
		if err != nil {
			return ThreadBridge{}, err
		}
		res, rerr := m.resolveBridgePrincipal(ctx, tenant, existing.OwnerUserID)
		if rerr != nil {
			return ThreadBridge{}, &runErr{http.StatusServiceUnavailable, "bridge owner standing cannot be verified on this node"}
		}
		if !res.active {
			return ThreadBridge{}, conflictErr("thread bridge cannot be activated because its owner account is inactive or retired")
		}
	}
	now := m.now().UTC()
	var updated ThreadBridge
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		b := bridgeFromRecord(rec)
		if b.State == BridgeStateOwnerRetired {
			return conflictErr("thread bridge cannot be modified because its owner account was retired")
		}
		prevState := b.State
		prevExpired := bridgeIsExpired(b.ExpiresAt, now)
		if patch.AllowCrossUser != nil {
			b.AllowCrossUser = *patch.AllowCrossUser
		}
		if patch.MaxInboundPerHour != nil {
			v := *patch.MaxInboundPerHour
			if v < 1 || v > bridgeHardMaxInboundPerHour {
				return badRequest("max_inbound_per_hour must be between 1 and 120")
			}
			b.MaxInboundPerHour = v
		}
		if patch.ExpiresAt != nil {
			exp, err := validateBridgeExpiry(now, *patch.ExpiresAt, 0)
			if err != nil {
				return err
			}
			b.ExpiresAt = exp
		}
		if patch.State != nil {
			st := strings.TrimSpace(*patch.State)
			if !validBridgeState(st) || st == BridgeStateOwnerRetired {
				return badRequest("state must be one of active, paused or closed")
			}
			if st == BridgeStateActive {
				if prevState == BridgeStateClosed {
					return conflictErr("closed thread bridge cannot be activated")
				}
				if prevExpired || bridgeIsExpired(b.ExpiresAt, now) {
					return conflictErr("expired thread bridge cannot be activated")
				}
			}
			b.State = st
		}
		saved, err := repo.Update(ctx, bridgeToRecord(b))
		if err != nil {
			return err
		}
		updated = bridgeFromRecord(saved)
		return appendBridgeAudit(ctx, sc, actor, actorKind, auditBridgeUpdate, updated.ID, map[string]any{
			"allow_cross_user":     updated.AllowCrossUser,
			"max_inbound_per_hour": updated.MaxInboundPerHour,
			"state":                updated.State,
			"expires_at":           updated.ExpiresAt,
		})
	})
	return updated, err
}

func (m *Module) pauseBridge(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string) (ThreadBridge, error) {
	if m.Data == nil {
		return ThreadBridge{}, &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	var updated ThreadBridge
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		b := bridgeFromRecord(rec)
		if b.State == BridgeStateOwnerRetired {
			return conflictErr("thread bridge owner was retired")
		}
		if b.State == BridgeStateClosed {
			return conflictErr("closed thread bridge cannot be paused")
		}
		b.State = BridgeStatePaused
		saved, err := repo.Update(ctx, bridgeToRecord(b))
		if err != nil {
			return err
		}
		updated = bridgeFromRecord(saved)
		return appendBridgeAudit(ctx, sc, actor, actorKind, auditBridgePause, updated.ID, map[string]any{
			"run_ref": updated.RunRef,
		})
	})
	return updated, err
}

func (m *Module) resumeBridge(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string) (ThreadBridge, error) {
	if m.Data == nil {
		return ThreadBridge{}, &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	if !bridgeEditionCovers(m.BridgeEdition, license.EditionEngineer) {
		return ThreadBridge{}, errBridgeEngineerRequired
	}
	now := m.now().UTC()
	var updated ThreadBridge
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		b := bridgeFromRecord(rec)
		if b.State == BridgeStateOwnerRetired {
			return conflictErr("thread bridge cannot be resumed because its owner account was retired")
		}
		if b.State == BridgeStateClosed {
			return conflictErr("closed thread bridge cannot be resumed")
		}
		if bridgeIsExpired(b.ExpiresAt, now) {
			return conflictErr("thread bridge has expired and cannot be resumed")
		}
		b.State = BridgeStateActive
		saved, err := repo.Update(ctx, bridgeToRecord(b))
		if err != nil {
			return err
		}
		updated = bridgeFromRecord(saved)
		return appendBridgeAudit(ctx, sc, actor, actorKind, auditBridgeResume, updated.ID, map[string]any{
			"run_ref": updated.RunRef,
		})
	})
	return updated, err
}

func (m *Module) deleteBridge(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string) error {
	if m.Data == nil {
		return &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		b := bridgeFromRecord(rec)
		if err := repo.Delete(ctx, id); err != nil {
			return err
		}
		return appendBridgeAudit(ctx, sc, actor, actorKind, auditBridgeDelete, id, map[string]any{
			"provider": b.Provider,
			"run_ref":  b.RunRef,
		})
	})
}

func (m *Module) listBridgeEvents(ctx context.Context, tenant model.TenantID, bridgeID model.ID, q model.Query) ([]ThreadBridgeEvent, model.Page, error) {
	if m.Data == nil {
		return nil, model.Page{}, &runErr{http.StatusServiceUnavailable, "thread bridges are not available on this node"}
	}
	q.Filters = append(q.Filters, eq(colBridgeEventBridgeID, bridgeID.String()))
	var (
		items []ThreadBridgeEvent
		page  model.Page
	)
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeEventKind)
		if err != nil {
			return err
		}
		recs, p, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		items = make([]ThreadBridgeEvent, 0, len(recs))
		for _, rec := range recs {
			items = append(items, bridgeEventFromRecord(rec))
		}
		page = p
		return nil
	})
	return items, page, err
}

// HasActiveBridgeForRun reports whether runRef currently has at least one non-expired
// active thread bridge in tenant.
func (m *Module) HasActiveBridgeForRun(ctx context.Context, tenant model.TenantID, runRef string) (bool, error) {
	if m == nil || m.Dependencies == nil || m.Data == nil || tenant == "" || strings.TrimSpace(runRef) == "" {
		return false, nil
	}
	now := m.now().UTC()
	var active bool
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{
			Filters: []model.Filter{
				eq(colBridgeRunRef, strings.TrimSpace(runRef)),
				eq(colBridgeState, BridgeStateActive),
			},
			Limit: 16,
		})
		if err != nil {
			return err
		}
		for _, rec := range recs {
			b := bridgeFromRecord(rec)
			if bridgeIsExpired(b.ExpiresAt, now) {
				continue
			}
			active = true
			return nil
		}
		return nil
	})
	return active, err
}

// DecorateBridgeApproval enforces the console-only destructive-action fence (SPEC §2.3 C.7, UT-12):
// any approval opened by a session with an active thread bridge is marked BridgeAttached = true,
// and destructive/high-risk requests (execute/delete/push/secret/skill/memory apply) are forced
// ConsoleOnly = true so they cannot be rubber-stamped via inbound thread text.
func (m *Module) DecorateBridgeApproval(ctx context.Context, tenant model.TenantID, req *ProviderApprovalRequest) error {
	if req == nil || strings.TrimSpace(req.RunRef) == "" {
		return nil
	}
	attached, err := m.HasActiveBridgeForRun(ctx, tenant, req.RunRef)
	if err != nil {
		return err
	}
	if !attached {
		return nil
	}
	req.BridgeAttached = true
	if isDestructiveBridgeApproval(*req) {
		req.ConsoleOnly = true
	}
	return nil
}

func isDestructiveBridgeApproval(req ProviderApprovalRequest) bool {
	kind := strings.ToLower(strings.TrimSpace(req.ToolKind))
	switch kind {
	case "delete", "execute", "shell", "command", "destructive", "critical", "high", "secret", "publish", "push":
		return true
	}
	cmd := strings.ToLower(req.CommandLine + " " + req.EffectiveCommandLine)
	for _, pat := range []string{
		"rm ", "rm\t", "git push", "git reset --hard", "drop table", "delete from",
		"chmod ", "chown ", "curl ", "wget ", "kubectl delete", "terraform destroy",
	} {
		if strings.Contains(cmd, pat) {
			return true
		}
	}
	st := strings.ToLower(strings.TrimSpace(req.SessionTool))
	if strings.Contains(st, "secret") || strings.Contains(st, "skill") || strings.Contains(st, "memory") || strings.Contains(st, "publish") {
		return true
	}
	return false
}

// retireUserBridges atomically transitions every non-retired thread bridge owned by user
// to owner_retired inside the account-retirement transaction (retirement.go, UT-14).
func retireUserBridges(ctx context.Context, sc store.Scope, user model.ID) error {
	repo, err := sc.Ext(threadBridgeKind)
	if err != nil {
		return err
	}
	decl, err := declaredColumn(repo, colBridgeOwnerUserID)
	if err != nil {
		return err
	}
	rows, _, err := auth.RowsNaming(ctx, repo, decl, colBridgeOwnerUserID, user,
		model.Filter{Column: colBridgeOwnerUserID, Op: model.OpEq, Value: user.String()})
	if err != nil || len(rows) == 0 {
		return err
	}
	for _, rec := range rows {
		b := bridgeFromRecord(rec)
		if b.State == BridgeStateOwnerRetired {
			continue
		}
		b.State = BridgeStateOwnerRetired
		if _, err := repo.Update(ctx, bridgeToRecord(b)); err != nil {
			return err
		}
		if err := appendBridgeAudit(ctx, sc, model.ActorSystem, model.ActorSystem, auditBridgeOwnerRetired, b.ID, map[string]any{
			"owner_user_id": b.OwnerUserID.String(),
			"provider":      b.Provider,
			"run_ref":       b.RunRef,
			"reason":        "account_retirement",
		}); err != nil {
			return err
		}
	}
	return nil
}
