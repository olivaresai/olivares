// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/connectors/slack"
	"github.com/olivaresai/olivares/connectors/teams"
	"github.com/olivaresai/olivares/connectors/webhook"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// BridgeInboundConfig holds the out-of-store operator cryptographic and identity-mapping
// configuration for one provider profile (loaded from OLIVARES_BRIDGE_CONFIG, never SQL).
type BridgeInboundConfig struct {
	Provider           string
	ProviderConfigName string
	SigningSecret      string
	ReplayWindow       time.Duration
	BotAppID           string
	TeamsVerifier      *teams.Verifier
	// UserMap maps "<external_workspace_id>:<external_user_id>" (or "<external_user_id>"
	// when workspace-unscoped) to an Olivares user ID in the bridge's tenant.
	UserMap map[string]model.ID
}

// BridgeInboundRequest carries the raw HTTP request material for one inbound thread event.
type BridgeInboundRequest struct {
	Tenant             model.TenantID
	BridgeID           model.ID
	Provider           string
	ProviderConfigName string
	Headers            http.Header
	RawBody            []byte
	Config             BridgeInboundConfig
	ReceivedAt         time.Time
}

// BridgeInboundResult reports the fail-closed outcome of ProcessBridgeInbound.
type BridgeInboundResult struct {
	StatusCode      int    `json:"status_code"`
	Outcome         string `json:"outcome"`
	ExternalEventID string `json:"external_event_id,omitempty"`
	Detail          string `json:"detail,omitempty"`
	Challenge       string `json:"challenge,omitempty"`
	TurnsInjected   int    `json:"turns_injected"`
}

type parsedBridgeMessage struct {
	ExternalEventID     string
	ExternalWorkspaceID string
	ExternalChannelID   string
	ExternalThreadID    string
	ExternalUserID      string
	Text                string
	IsBot               bool
	BotSubtype          string
	URLChallenge        string
}

var (
	bridgeInjectionPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)ignore\s+(all\s+)?(previous|prior|above)\s+instructions`),
		regexp.MustCompile(`(?i)disregard\s+(all\s+)?(previous|prior|system)\s+(instructions|prompts?)`),
		regexp.MustCompile(`(?i)exfiltrate\s+`),
		regexp.MustCompile(`(?i)reveal\s+(your\s+)?(system\s+prompt|secrets?|credentials?|tokens?)`),
		regexp.MustCompile(`(?i)curl\s+[^\n]*\|\s*(sh|bash|zsh)`),
		regexp.MustCompile(`(?i)wget\s+[^\n]*\|\s*(sh|bash|zsh)`),
		regexp.MustCompile(`[\x{202A}-\x{202E}\x{2066}-\x{2069}]`), // bidi override smuggling
	}

	bridgeApprovalAttemptPattern = regexp.MustCompile(`(?i)(?:(?:^|[^\w])/approve\b|\b(?:approve|confirm\s+approval|lgtm\s+approve|allow\s+approval|grant\s+approval)\b)`)
)

// ProcessBridgeInbound executes the 7-step fail-closed inbound thread bridge pipeline:
//  1. Body size cap (64 KiB)
//  2. Cryptographic signature / JWT verification BEFORE parsing business fields
//  3. Edition gate, bridge state/expiry check, bot/echo suppression & replay dedup
//  4. External identity → verified Olivares Principal mapping + cross-user policy
//  5. Kill-switch (StopGate) & per-bridge hourly inbound rate limit
//  6. Console-only destructive approval refusal + deterministic/enterprise injection scan
//  7. Untrusted envelope framing, turn injection, event ledger & audit append
func (m *Module) ProcessBridgeInbound(ctx context.Context, req BridgeInboundRequest) (BridgeInboundResult, error) {
	now := req.ReceivedAt.UTC()
	if now.IsZero() {
		now = m.now().UTC()
	}

	// Step 1: Body size cap.
	if len(req.RawBody) == 0 || len(req.RawBody) > bridgeMaxInboundBodyBytes {
		return BridgeInboundResult{
			StatusCode: http.StatusRequestEntityTooLarge,
			Outcome:    "rejected_body_size",
			Detail:     "inbound payload exceeds 64 KiB limit or is empty",
		}, nil
	}

	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if !validBridgeProvider(provider) {
		return BridgeInboundResult{
			StatusCode: http.StatusBadRequest,
			Outcome:    "rejected_provider",
			Detail:     "unsupported bridge provider",
		}, nil
	}

	// Live edition check (Rule 2.5: inbound delivery refused below Engineer).
	if !bridgeEditionCovers(m.BridgeEdition, license.EditionEngineer) {
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "edition_required",
			Detail:     errBridgeEngineerRequired.Error(),
		}, errBridgeEngineerRequired
	}

	// Step 2: Cryptographic signature / JWT verification BEFORE parsing business fields.
	if err := verifyBridgeInboundAuth(ctx, provider, req.Headers, req.RawBody, req.Config, now); err != nil {
		m.auditBridgeFailure(ctx, req.Tenant, req.BridgeID, auditBridgeAuthFailed, map[string]any{
			"provider": provider,
			"reason":   "signature_or_token_invalid",
		})
		return BridgeInboundResult{
			StatusCode: http.StatusUnauthorized,
			Outcome:    "auth_failed",
			Detail:     "inbound signature or token verification failed",
		}, nil
	}

	// Parse provider-specific payload after cryptographic verification succeeds.
	msg, err := parseBridgeInboundPayload(provider, req.RawBody, req.Config.BotAppID)
	if err != nil {
		return BridgeInboundResult{
			StatusCode: http.StatusBadRequest,
			Outcome:    "invalid_payload",
			Detail:     "malformed inbound bridge payload",
		}, nil
	}
	if provider == BridgeProviderSlack && msg.URLChallenge != "" {
		return BridgeInboundResult{
			StatusCode: http.StatusOK,
			Outcome:    "url_verification",
			Challenge:  msg.URLChallenge,
		}, nil
	}

	// Load bridge and check state / provider / thread binding / expiry.
	bridge, err := m.getBridge(ctx, req.Tenant, req.BridgeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return BridgeInboundResult{
				StatusCode: http.StatusNotFound,
				Outcome:    "bridge_not_found",
				Detail:     "thread bridge not found",
			}, nil
		}
		return BridgeInboundResult{StatusCode: http.StatusInternalServerError}, err
	}
	if bridge.Provider != provider {
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "provider_mismatch",
			Detail:     "bridge provider does not match endpoint",
		}, nil
	}
	reqProfile := strings.TrimSpace(req.ProviderConfigName)
	if reqProfile == "" {
		reqProfile = strings.TrimSpace(req.Config.ProviderConfigName)
	}
	if reqProfile == "" || reqProfile != bridge.ProviderConfigName {
		m.auditBridgeFailure(ctx, req.Tenant, bridge.ID, auditBridgeAuthFailed, map[string]any{
			"provider": provider,
			"reason":   "provider_config_mismatch",
		})
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "provider_config_mismatch",
			Detail:     "authenticated provider profile does not match bound thread bridge",
		}, nil
	}
	if bridge.State != BridgeStateActive {
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "bridge_inactive",
			Detail:     "thread bridge is not active (" + bridge.State + ")",
		}, nil
	}
	if bridgeIsExpired(bridge.ExpiresAt, now) {
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "bridge_expired",
			Detail:     "thread bridge has expired",
		}, nil
	}
	if strings.TrimSpace(msg.ExternalWorkspaceID) == "" || msg.ExternalWorkspaceID != bridge.ExternalWorkspaceID {
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "workspace_mismatch",
			Detail:     "external workspace does not match bound thread bridge",
		}, nil
	}
	if strings.TrimSpace(msg.ExternalChannelID) == "" || msg.ExternalChannelID != bridge.ExternalChannelID {
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "channel_mismatch",
			Detail:     "external channel does not match bound thread bridge",
		}, nil
	}
	if strings.TrimSpace(msg.ExternalThreadID) == "" || msg.ExternalThreadID != bridge.ExternalThreadID {
		return BridgeInboundResult{
			StatusCode: http.StatusForbidden,
			Outcome:    "thread_mismatch",
			Detail:     "external thread does not match bound thread bridge",
		}, nil
	}

	// Step 3a: Bot / self-echo suppression.
	if msg.IsBot || msg.BotSubtype != "" {
		return BridgeInboundResult{
			StatusCode:      http.StatusOK,
			Outcome:         "dropped_bot",
			ExternalEventID: msg.ExternalEventID,
			Detail:          "bot or self-echo message ignored",
		}, nil
	}
	if strings.TrimSpace(msg.ExternalEventID) == "" {
		return BridgeInboundResult{
			StatusCode: http.StatusBadRequest,
			Outcome:    "missing_event_id",
			Detail:     "external_event_id is required for replay protection",
		}, nil
	}
	if len(msg.Text) > bridgeMaxInboundTextBytes {
		msg.Text = msg.Text[:bridgeMaxInboundTextBytes]
	}
	contentHash := hashBridgeContent(msg.Text)

	// Step 3b: Replay dedup check (atomic UNIQUE constraint check).
	isReplay, err := m.isBridgeEventReplay(ctx, req.Tenant, bridge.ID, BridgeDirectionInbound, msg.ExternalEventID)
	if err != nil {
		return BridgeInboundResult{StatusCode: http.StatusInternalServerError}, err
	}
	if isReplay {
		return BridgeInboundResult{
			StatusCode:      http.StatusOK,
			Outcome:         BridgeOutcomeDroppedReplay,
			ExternalEventID: msg.ExternalEventID,
			Detail:          "duplicate external_event_id suppressed",
		}, nil
	}

	// Step 4: External identity → verified Olivares Principal mapping.
	mappedUserID, ok := lookupMappedBridgeUser(req.Config.UserMap, bridge.ExternalWorkspaceID, msg.ExternalUserID)
	if !ok || mappedUserID.IsZero() {
		_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, "", contentHash, BridgeOutcomeDroppedUnmapped, auditBridgeInboundDenied, "unmapped_external_user")
		return BridgeInboundResult{
			StatusCode:      http.StatusForbidden,
			Outcome:         BridgeOutcomeDroppedUnmapped,
			ExternalEventID: msg.ExternalEventID,
			Detail:          "external user is not mapped to an Olivares account",
		}, nil
	}

	// Verify live standing of both the bridge owner and the acting user (fail-closed).
	ownerActive, err := m.resolveBridgePrincipal(ctx, req.Tenant, bridge.OwnerUserID)
	if err != nil || !ownerActive.active {
		_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, mappedUserID, contentHash, BridgeOutcomeDroppedUnmapped, auditBridgeInboundDenied, "owner_inactive_or_retired")
		return BridgeInboundResult{
			StatusCode:      http.StatusForbidden,
			Outcome:         BridgeOutcomeDroppedUnmapped,
			ExternalEventID: msg.ExternalEventID,
			Detail:          "bridge owner account is inactive or retired",
		}, nil
	}

	actorResolved, err := m.resolveBridgePrincipal(ctx, req.Tenant, mappedUserID)
	if err != nil || !actorResolved.active {
		_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, mappedUserID, contentHash, BridgeOutcomeDroppedUnmapped, auditBridgeInboundDenied, "actor_inactive_or_retired")
		return BridgeInboundResult{
			StatusCode:      http.StatusForbidden,
			Outcome:         BridgeOutcomeDroppedUnmapped,
			ExternalEventID: msg.ExternalEventID,
			Detail:          "mapped user account is inactive or retired",
		}, nil
	}
	actor := actorResolved.principal

	// Cross-user policy (UT-10): Engineer restricts replies to bridge.OwnerUserID;
	// Business with O1 (BridgeSteeringGate) + allow_cross_user=true admits authorized mapped user B.
	if actor.UserID != bridge.OwnerUserID {
		allowed := false
		if bridge.AllowCrossUser && bridgeEditionCovers(m.BridgeEdition, license.EditionBusiness) && m.BridgeSteeringGate != nil {
			gateOK, gerr := m.BridgeSteeringGate.AllowBridgeCrossUser(ctx, req.Tenant, bridge, actor)
			if gerr == nil && gateOK {
				allowed = true
			}
		}
		if !allowed {
			_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, actor.UserID, contentHash, BridgeOutcomeDroppedCrossUser, auditBridgeInboundCrossUser, "cross_user_denied")
			return BridgeInboundResult{
				StatusCode:      http.StatusForbidden,
				Outcome:         BridgeOutcomeDroppedCrossUser,
				ExternalEventID: msg.ExternalEventID,
				Detail:          "cross-user thread replies require Olivares AI Business with session steering enabled",
			}, nil
		}
	}

	// Step 5a: Kill-switch check (StopGate, fail-closed on error).
	if m.StopGate != nil {
		dec, serr := m.StopGate.Check(ctx, req.Tenant, StopDims{
			RunRef:   bridge.RunRef,
			OwnerRef: bridge.OwnerUserID.String(),
		})
		if serr != nil || dec.Stopped {
			_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, actor.UserID, contentHash, BridgeOutcomeDroppedKillswitch, auditBridgeInboundDenied, "killswitch_active")
			return BridgeInboundResult{
				StatusCode:      http.StatusForbidden,
				Outcome:         BridgeOutcomeDroppedKillswitch,
				ExternalEventID: msg.ExternalEventID,
				Detail:          "emergency stop is active for this session",
			}, nil
		}
	}

	// Step 5b: Per-bridge hourly inbound rate limit.
	recentCount, err := m.countRecentInboundBridgeEvents(ctx, req.Tenant, bridge.ID, now.Add(-time.Hour))
	if err != nil {
		return BridgeInboundResult{StatusCode: http.StatusInternalServerError}, err
	}
	if recentCount >= bridge.MaxInboundPerHour {
		_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, actor.UserID, contentHash, BridgeOutcomeDroppedRateLimit, auditBridgeInboundDenied, "hourly_rate_limit_exceeded")
		return BridgeInboundResult{
			StatusCode:      http.StatusTooManyRequests,
			Outcome:         BridgeOutcomeDroppedRateLimit,
			ExternalEventID: msg.ExternalEventID,
			Detail:          "bridge hourly inbound rate limit exceeded",
		}, nil
	}

	// Step 6a: Console-only destructive approval fence (UT-12).
	// Destructive approvals on bridged sessions cannot be approved via inbound thread text.
	if isBridgeApprovalAttempt(msg.Text) {
		_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, actor.UserID, contentHash, BridgeOutcomeDroppedConsoleOnly, auditBridgeInboundConsoleOnly, "approval_via_thread_refused")
		return BridgeInboundResult{
			StatusCode:      http.StatusForbidden,
			Outcome:         BridgeOutcomeDroppedConsoleOnly,
			ExternalEventID: msg.ExternalEventID,
			Detail:          "destructive approvals on bridged sessions are console-only and cannot be approved via thread replies",
		}, nil
	}

	// Step 6b: Prompt-injection scan (built-in deterministic + optional Business contentfirewall hook).
	if blocked, rule := scanBridgeInboundInjection(msg.Text); blocked {
		_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, actor.UserID, contentHash, BridgeOutcomeDroppedInjection, auditBridgeInboundDenied, "injection:"+rule)
		return BridgeInboundResult{
			StatusCode:      http.StatusForbidden,
			Outcome:         BridgeOutcomeDroppedInjection,
			ExternalEventID: msg.ExternalEventID,
			Detail:          "inbound message blocked by prompt-injection filter",
		}, nil
	}
	if m.BridgeContentInspector != nil {
		verdict, ierr := m.BridgeContentInspector.InspectBridgeInbound(ctx, req.Tenant, bridge, actor, msg.Text)
		if ierr != nil || verdict.Blocked {
			reason := "contentfirewall_blocked"
			if ierr != nil {
				reason = "contentfirewall_error_fail_closed"
			} else if verdict.RuleID != "" {
				reason = "contentfirewall:" + verdict.RuleID
			}
			_ = m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, actor.UserID, contentHash, BridgeOutcomeDroppedInjection, auditBridgeInboundDenied, reason)
			return BridgeInboundResult{
				StatusCode:      http.StatusForbidden,
				Outcome:         BridgeOutcomeDroppedInjection,
				ExternalEventID: msg.ExternalEventID,
				Detail:          "inbound message blocked by content firewall",
			}, nil
		}
	}

	// Step 7: Untrusted envelope framing, atomic event ledger record & turn injection.
	if m.BridgeTurnInjector == nil {
		return BridgeInboundResult{
			StatusCode:      http.StatusServiceUnavailable,
			Outcome:         "injector_unavailable",
			ExternalEventID: msg.ExternalEventID,
			Detail:          "thread bridge turn delivery is not configured on this node",
		}, nil
	}
	framed := formatUntrustedBridgeEnvelope(bridge.Provider, actor.UserID.String(), msg.Text)
	if err := m.recordBridgeEventAndAudit(ctx, req.Tenant, bridge, BridgeDirectionInbound, msg.ExternalEventID, actor.UserID, contentHash, BridgeOutcomeDelivered, auditBridgeInboundDelivered, "delivered"); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return BridgeInboundResult{
				StatusCode:      http.StatusOK,
				Outcome:         BridgeOutcomeDroppedReplay,
				ExternalEventID: msg.ExternalEventID,
				Detail:          "duplicate external_event_id suppressed",
			}, nil
		}
		return BridgeInboundResult{StatusCode: http.StatusInternalServerError}, err
	}

	if err := m.BridgeTurnInjector.InjectBridgeTurn(ctx, req.Tenant, bridge, actor, framed); err != nil {
		return BridgeInboundResult{
			StatusCode:      http.StatusBadGateway,
			Outcome:         "inject_error",
			ExternalEventID: msg.ExternalEventID,
			Detail:          "failed to deliver turn to bound session",
		}, err
	}

	return BridgeInboundResult{
		StatusCode:      http.StatusOK,
		Outcome:         BridgeOutcomeDelivered,
		ExternalEventID: msg.ExternalEventID,
		TurnsInjected:   1,
	}, nil
}

func verifyBridgeInboundAuth(ctx context.Context, provider string, headers http.Header, rawBody []byte, cfg BridgeInboundConfig, now time.Time) error {
	window := cfg.ReplayWindow
	if window <= 0 {
		window = slack.DefaultReplayWindow
	}
	switch provider {
	case BridgeProviderSlack:
		ts := headers.Get(slack.HeaderTimestamp)
		sig := headers.Get(slack.HeaderSignature)
		if !slack.VerifyRequest(cfg.SigningSecret, ts, sig, rawBody, now, window) {
			return errors.New("slack signature or timestamp verification failed")
		}
		return nil
	case BridgeProviderTeams:
		if cfg.TeamsVerifier == nil {
			return errors.New("teams JWT verifier is not configured")
		}
		authz := headers.Get("Authorization")
		if _, err := cfg.TeamsVerifier.Verify(ctx, authz, rawBody, now); err != nil {
			return err
		}
		return nil
	case BridgeProviderWebhook:
		sig := headers.Get("X-Olivares-Signature")
		ts := headers.Get("X-Olivares-Timestamp")
		if ts == "" {
			ts = webhook.SignatureTimestamp(sig)
		}
		if !webhook.VerifyWithin(cfg.SigningSecret, ts, sig, rawBody, now, window) {
			return errors.New("webhook HMAC signature or timestamp verification failed")
		}
		return nil
	default:
		return fmt.Errorf("unsupported provider %q", provider)
	}
}

func parseBridgeInboundPayload(provider string, rawBody []byte, botAppID string) (parsedBridgeMessage, error) {
	switch provider {
	case BridgeProviderSlack:
		var env struct {
			Type      string `json:"type"`
			Challenge string `json:"challenge"`
			TeamID    string `json:"team_id"`
			EventID   string `json:"event_id"`
			Event     struct {
				Type     string `json:"type"`
				Subtype  string `json:"subtype"`
				BotID    string `json:"bot_id"`
				User     string `json:"user"`
				Channel  string `json:"channel"`
				ThreadTS string `json:"thread_ts"`
				TS       string `json:"ts"`
				Text     string `json:"text"`
			} `json:"event"`
		}
		if err := json.Unmarshal(rawBody, &env); err != nil {
			return parsedBridgeMessage{}, err
		}
		if env.Type == "url_verification" && env.Challenge != "" {
			return parsedBridgeMessage{URLChallenge: env.Challenge}, nil
		}
		threadID := env.Event.ThreadTS
		if threadID == "" {
			threadID = env.Event.TS
		}
		eventID := env.EventID
		if eventID == "" {
			eventID = env.Event.TS
		}
		return parsedBridgeMessage{
			ExternalEventID:     eventID,
			ExternalWorkspaceID: env.TeamID,
			ExternalChannelID:   env.Event.Channel,
			ExternalThreadID:    threadID,
			ExternalUserID:      env.Event.User,
			Text:                env.Event.Text,
			IsBot:               env.Event.BotID != "" || env.Event.Subtype == "bot_message",
			BotSubtype:          env.Event.Subtype,
		}, nil
	case BridgeProviderTeams:
		var act struct {
			Type       string `json:"type"`
			ID         string `json:"id"`
			ServiceURL string `json:"serviceUrl"`
			ReplyToID  string `json:"replyToId"`
			Text       string `json:"text"`
			From       struct {
				ID          string `json:"id"`
				AadObjectID string `json:"aadObjectId"`
				Role        string `json:"role"`
			} `json:"from"`
			Conversation struct {
				ID       string `json:"id"`
				TenantID string `json:"tenantId"`
			} `json:"conversation"`
			ChannelData struct {
				Tenant struct {
					ID string `json:"id"`
				} `json:"tenant"`
			} `json:"channelData"`
		}
		if err := json.Unmarshal(rawBody, &act); err != nil {
			return parsedBridgeMessage{}, err
		}
		wsID := act.Conversation.TenantID
		if wsID == "" {
			wsID = act.ChannelData.Tenant.ID
		}
		userID := act.From.AadObjectID
		if userID == "" {
			userID = act.From.ID
		}
		threadID := act.ReplyToID
		if threadID == "" {
			threadID = act.Conversation.ID
		}
		isBot := strings.EqualFold(act.From.Role, "bot") || (botAppID != "" && act.From.ID == botAppID)
		return parsedBridgeMessage{
			ExternalEventID:     act.ID,
			ExternalWorkspaceID: wsID,
			ExternalChannelID:   act.Conversation.ID,
			ExternalThreadID:    threadID,
			ExternalUserID:      userID,
			Text:                act.Text,
			IsBot:               isBot,
		}, nil
	case BridgeProviderWebhook:
		var ev struct {
			EventID     string `json:"event_id"`
			WorkspaceID string `json:"workspace_id"`
			ChannelID   string `json:"channel_id"`
			ThreadID    string `json:"thread_id"`
			UserID      string `json:"user_id"`
			Text        string `json:"text"`
			IsBot       bool   `json:"is_bot"`
			Subtype     string `json:"subtype"`
		}
		if err := json.Unmarshal(rawBody, &ev); err != nil {
			return parsedBridgeMessage{}, err
		}
		return parsedBridgeMessage{
			ExternalEventID:     ev.EventID,
			ExternalWorkspaceID: ev.WorkspaceID,
			ExternalChannelID:   ev.ChannelID,
			ExternalThreadID:    ev.ThreadID,
			ExternalUserID:      ev.UserID,
			Text:                ev.Text,
			IsBot:               ev.IsBot || ev.Subtype == "bot_message",
			BotSubtype:          ev.Subtype,
		}, nil
	default:
		return parsedBridgeMessage{}, fmt.Errorf("unsupported provider %q", provider)
	}
}

func lookupMappedBridgeUser(userMap map[string]model.ID, externalWorkspaceID, externalUserID string) (model.ID, bool) {
	if len(userMap) == 0 || strings.TrimSpace(externalUserID) == "" {
		return "", false
	}
	hasScopedEntries := false
	for k := range userMap {
		if strings.ContainsRune(k, ':') {
			hasScopedEntries = true
			break
		}
	}
	if externalWorkspaceID != "" {
		if id, ok := userMap[externalWorkspaceID+":"+externalUserID]; ok && !id.IsZero() {
			return id, true
		}
		if hasScopedEntries {
			return "", false
		}
	} else if hasScopedEntries {
		return "", false
	}
	if id, ok := userMap[externalUserID]; ok && !id.IsZero() {
		return id, true
	}
	return "", false
}

type resolvedBridgePrincipal struct {
	principal auth.Principal
	active    bool
}

func (m *Module) resolveBridgePrincipal(ctx context.Context, tenant model.TenantID, userID model.ID) (resolvedBridgePrincipal, error) {
	resolver := m.BridgeOwnerResolver
	if resolver == nil {
		resolver = m.ScheduleOwnerResolver
	}
	if resolver == nil {
		return resolvedBridgePrincipal{}, errors.New("bridge owner resolver is not configured")
	}
	p, ok, err := resolver(ctx, tenant, userID)
	if err != nil || !ok {
		return resolvedBridgePrincipal{}, err
	}
	return resolvedBridgePrincipal{principal: p, active: true}, nil
}

func stripInvisibleBridgeChars(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

func isBridgeApprovalAttempt(text string) bool {
	return bridgeApprovalAttemptPattern.MatchString(stripInvisibleBridgeChars(text))
}

func scanBridgeInboundInjection(text string) (bool, string) {
	for i, re := range bridgeInjectionPatterns {
		if re.MatchString(text) {
			return true, fmt.Sprintf("builtin_rule_%02d", i+1)
		}
	}
	if cleaned := stripInvisibleBridgeChars(text); cleaned != text {
		for i, re := range bridgeInjectionPatterns {
			if re.MatchString(cleaned) {
				return true, fmt.Sprintf("builtin_rule_%02d", i+1)
			}
		}
	}
	return false, ""
}

func formatUntrustedBridgeEnvelope(provider, actorRef, text string) string {
	return fmt.Sprintf("[EXTERNAL_THREAD_MESSAGE provider=%s actor=%s untrusted=true]\n%s\n[/EXTERNAL_THREAD_MESSAGE]",
		provider, actorRef, text)
}

func (m *Module) isBridgeEventReplay(ctx context.Context, tenant model.TenantID, bridgeID model.ID, direction, externalEventID string) (bool, error) {
	if m.Data == nil {
		return false, nil
	}
	var seen bool
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeEventKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{
			Filters: []model.Filter{
				eq(colBridgeEventBridgeID, bridgeID.String()),
				eq(colBridgeEventDirection, direction),
				eq(colBridgeEventExternalEventID, externalEventID),
			},
			Limit: 1,
		})
		if err != nil {
			return err
		}
		seen = len(recs) > 0
		return nil
	})
	return seen, err
}

func (m *Module) countRecentInboundBridgeEvents(ctx context.Context, tenant model.TenantID, bridgeID model.ID, since time.Time) (int64, error) {
	if m.Data == nil {
		return 0, nil
	}
	var count int64
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeEventKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{
			Filters: []model.Filter{
				eq(colBridgeEventBridgeID, bridgeID.String()),
				eq(colBridgeEventDirection, BridgeDirectionInbound),
				eq(colBridgeEventOutcome, BridgeOutcomeDelivered),
				{Column: model.ColCreatedAt, Op: model.OpGte, Value: model.NewTimestamp(since.UTC()).String()},
			},
			Sort:  []model.Sort{{Column: model.ColCreatedAt, Desc: true}},
			Limit: bridgeHardMaxInboundPerHour + 1,
		})
		if err != nil {
			return err
		}
		for _, rec := range recs {
			if rec.String(colBridgeEventOutcome) != BridgeOutcomeDelivered {
				continue
			}
			ts, perr := time.Parse(time.RFC3339Nano, rec.String(model.ColCreatedAt))
			if perr != nil {
				ts, perr = time.Parse(time.RFC3339, rec.String(model.ColCreatedAt))
			}
			if perr != nil || !ts.Before(since) {
				count++
			}
		}
		return nil
	})
	return count, err
}

func (m *Module) recordBridgeEventAndAudit(
	ctx context.Context,
	tenant model.TenantID,
	bridge ThreadBridge,
	direction, externalEventID string,
	actorUserID model.ID,
	contentSHA256, outcome, auditAction, detail string,
) error {
	if m.Data == nil {
		return nil
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		eventRepo, err := sc.Ext(threadBridgeEventKind)
		if err != nil {
			return err
		}
		ev := ThreadBridgeEvent{
			BridgeID:        bridge.ID,
			Direction:       direction,
			ExternalEventID: externalEventID,
			ActorUserID:     actorUserID,
			ContentSHA256:   contentSHA256,
			Outcome:         outcome,
		}
		if _, err := eventRepo.Create(ctx, bridgeEventToRecord(ev)); err != nil {
			return err
		}
		if direction == BridgeDirectionInbound && outcome == BridgeOutcomeDelivered {
			if bridgeRepo, berr := sc.Ext(threadBridgeKind); berr == nil {
				if rec, gerr := bridgeRepo.Get(ctx, bridge.ID); gerr == nil {
					cur := bridgeFromRecord(rec)
					cur.LastInboundEventID = externalEventID
					_, _ = bridgeRepo.Update(ctx, bridgeToRecord(cur))
				}
			}
		}
		meta := map[string]any{
			"provider":          bridge.Provider,
			"run_ref":           bridge.RunRef,
			"direction":         direction,
			"external_event_id": externalEventID,
			"content_sha256":    contentSHA256,
			"outcome":           outcome,
			"detail":            detail,
		}
		if !actorUserID.IsZero() {
			meta["actor_user_id"] = actorUserID.String()
		}
		actor := model.ActorSystem
		if !actorUserID.IsZero() {
			actor = "user:" + actorUserID.String()
		}
		return appendBridgeAudit(ctx, sc, actor, model.ActorSystem, auditAction, bridge.ID, meta)
	})
}

func (m *Module) auditBridgeFailure(ctx context.Context, tenant model.TenantID, bridgeID model.ID, action string, meta map[string]any) {
	if m.Data == nil || bridgeID.IsZero() {
		return
	}
	_ = m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		return appendBridgeAudit(ctx, sc, model.ActorSystem, model.ActorSystem, action, bridgeID, meta)
	})
}
