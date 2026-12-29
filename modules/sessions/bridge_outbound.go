// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/shared/delivery"
	"github.com/olivaresai/olivares/connectors/webhook"
	"github.com/olivaresai/olivares/core/egress"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
)

// BridgeOutboundConfig holds the out-of-store outbound endpoint and sealed credentials
// for one provider profile. BotToken and SigningSecret are held in memory only, zeroed
// after use, and never written to SQL, logs, audit metadata, or HTTP error messages.
type BridgeOutboundConfig struct {
	TargetURL     string
	BotToken      []byte
	SigningSecret []byte
}

// BridgeOutboundMessage is one minimal-data assistant turn summary or console approval
// notice projected back to the bound Slack, Teams, or Webhook thread.
type BridgeOutboundMessage struct {
	Tenant          model.TenantID
	Bridge          ThreadBridge
	ExternalEventID string
	SummaryText     string
	ConsoleURL      string
	ApprovalID      string
	ConsoleOnly     bool
	Config          BridgeOutboundConfig
}

var bridgeTokenScrubPatterns = []*regexp.Regexp{
	regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{16,}`),
	regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._~+/=-]{12,}`),
}

// ScrubBridgeOutboundText redacts secrets and credential patterns and truncates text
// to the 4 KiB outbound bridge ceiling, appending a console deep-link when provided.
func ScrubBridgeOutboundText(raw, consoleURL string, botToken, signingSecret []byte) string {
	clean := secret.RedactValue(raw)
	for _, re := range bridgeTokenScrubPatterns {
		clean = re.ReplaceAllString(clean, secret.Redacted)
	}
	if len(botToken) > 0 {
		clean = strings.ReplaceAll(clean, string(botToken), secret.Redacted)
	}
	if len(signingSecret) > 0 {
		clean = strings.ReplaceAll(clean, string(signingSecret), secret.Redacted)
	}
	if len(clean) > bridgeMaxOutboundTextBytes {
		clean = clean[:bridgeMaxOutboundTextBytes] + "…"
	}
	if u := strings.TrimSpace(consoleURL); u != "" {
		if clean != "" {
			clean += "\n"
		}
		clean += "Console: " + u
	}
	return clean
}

// DeliverBridgeOutbound posts a redacted, bounded outbound reply to the bound thread
// strictly through core/egress.GuardedClient (dial-time SSRF guard refusing 169.254.169.254,
// 127.0.0.1, private ranges and 302 redirects). Bot tokens and signing secrets are copied
// into ephemeral buffers and zeroed on defer, and never appear in SQL, logs, or audit.
func (m *Module) DeliverBridgeOutbound(ctx context.Context, msg BridgeOutboundMessage) error {
	if !bridgeEditionCovers(m.BridgeEdition, license.EditionEngineer) {
		return errBridgeEngineerRequired
	}
	if msg.Bridge.State != BridgeStateActive {
		return fmt.Errorf("bridge outbound: thread bridge is not active (%s)", msg.Bridge.State)
	}
	if bridgeIsExpired(msg.Bridge.ExpiresAt, m.now().UTC()) {
		return errors.New("bridge outbound: thread bridge has expired")
	}
	targetURL := strings.TrimSpace(msg.Config.TargetURL)
	if targetURL == "" {
		return errors.New("bridge outbound: target URL is required")
	}
	if strings.TrimSpace(msg.ExternalEventID) == "" {
		return errors.New("bridge outbound: external_event_id is required")
	}

	// Copy secrets into local ephemeral buffers and wipe them on return.
	var botTokenBuf []byte
	if len(msg.Config.BotToken) > 0 {
		botTokenBuf = append([]byte(nil), msg.Config.BotToken...)
		defer clear(botTokenBuf)
	}
	var signingBuf []byte
	if len(msg.Config.SigningSecret) > 0 {
		signingBuf = append([]byte(nil), msg.Config.SigningSecret...)
		defer clear(signingBuf)
	}

	text := ScrubBridgeOutboundText(msg.SummaryText, msg.ConsoleURL, botTokenBuf, signingBuf)
	if msg.ConsoleOnly && msg.ApprovalID != "" {
		text += "\nApproval " + msg.ApprovalID + " requires Olivares Web Console or CLI confirmation (thread replies cannot approve)."
	}
	contentHash := hashBridgeContent(text)

	bodyBytes, err := encodeBridgeOutboundPayload(msg.Bridge, msg.ExternalEventID, text)
	if err != nil {
		return err
	}

	client := m.BridgeOutboundClient
	if client == nil {
		client = delivery.GuardClient(egress.GuardedClient(false, 10*time.Second))
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return errors.New("bridge outbound: invalid request URL")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if len(botTokenBuf) > 0 && (msg.Bridge.Provider == BridgeProviderSlack || msg.Bridge.Provider == BridgeProviderTeams) {
		httpReq.Header.Set("Authorization", "Bearer "+string(botTokenBuf))
	}
	if len(signingBuf) > 0 && msg.Bridge.Provider == BridgeProviderWebhook {
		ts := strconv.FormatInt(m.now().UTC().Unix(), 10)
		sig := webhook.Sign(string(signingBuf), ts, bodyBytes)
		httpReq.Header.Set("X-Olivares-Timestamp", ts)
		httpReq.Header.Set("X-Olivares-Signature", "t="+ts+",v1="+sig)
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		_ = m.recordBridgeEventAndAudit(ctx, msg.Tenant, msg.Bridge, BridgeDirectionOutbound, msg.ExternalEventID, "", contentHash, BridgeOutcomeOutboundError, auditBridgeOutboundError, "egress_refused_or_transport_error")
		return fmt.Errorf("bridge outbound delivery refused: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	// GuardedClient returns http.ErrUseLastResponse on 3xx redirects; treat 3xx as refusal.
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = m.recordBridgeEventAndAudit(ctx, msg.Tenant, msg.Bridge, BridgeDirectionOutbound, msg.ExternalEventID, "", contentHash, BridgeOutcomeOutboundError, auditBridgeOutboundError, "redirect_refused")
		return fmt.Errorf("bridge outbound delivery refused redirect status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = m.recordBridgeEventAndAudit(ctx, msg.Tenant, msg.Bridge, BridgeDirectionOutbound, msg.ExternalEventID, "", contentHash, BridgeOutcomeOutboundError, auditBridgeOutboundError, fmt.Sprintf("http_status_%d", resp.StatusCode))
		return fmt.Errorf("bridge outbound delivery failed with status %d", resp.StatusCode)
	}

	return m.recordBridgeEventAndAudit(ctx, msg.Tenant, msg.Bridge, BridgeDirectionOutbound, msg.ExternalEventID, "", contentHash, BridgeOutcomeDelivered, auditBridgeOutboundDelivered, "delivered")
}

func encodeBridgeOutboundPayload(bridge ThreadBridge, eventID, text string) ([]byte, error) {
	switch bridge.Provider {
	case BridgeProviderSlack:
		return json.Marshal(map[string]any{
			"channel":   bridge.ExternalChannelID,
			"thread_ts": bridge.ExternalThreadID,
			"text":      text,
			"metadata": map[string]any{
				"event_type": "olivares_bridge_reply",
				"event_payload": map[string]any{
					"bridge_id": bridge.ID.String(),
					"event_id":  eventID,
				},
			},
		})
	case BridgeProviderTeams:
		return json.Marshal(map[string]any{
			"type":      "message",
			"replyToId": bridge.ExternalThreadID,
			"text":      text,
		})
	default:
		return json.Marshal(map[string]any{
			"bridge_id":    bridge.ID.String(),
			"event_id":     eventID,
			"run_ref":      bridge.RunRef,
			"workspace_id": bridge.ExternalWorkspaceID,
			"channel_id":   bridge.ExternalChannelID,
			"thread_id":    bridge.ExternalThreadID,
			"text":         text,
		})
	}
}
