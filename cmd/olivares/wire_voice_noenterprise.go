// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/eventbus/natsbus"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/sdk/event"
)

// Voice is part of Olivares AI Engineer (EDITIONS.md), and the Community export
// withholds it: the registry placeholder holds the voice namespace and its
// tables, and this build opens no voice session and mounts no call receiver.

// voiceConfigKeys are the voice module's own configuration keys.
var voiceConfigKeys = []string{"OLIVARES_VOICE_DISPATCH_CONFIG", envVoiceCallConfig}

// newVoiceModule builds nothing in a Community build. A set voice key is named at start
// rather than dropped in silence; it stays accepted, so the start is otherwise unchanged.
func newVoiceModule(_ *approvalBridge, _ budgetChecker, _ *moduleActivity, _ *governance.Module, log *slog.Logger) ([]api.Module, error) {
	for _, key := range voiceConfigKeys {
		if strings.TrimSpace(osGetenv(key)) != "" {
			log.Warn("voice is part of Olivares AI Engineer, so the key is ignored in this edition", "key", key, "edition", "community")
		}
	}
	return nil, nil
}

// voiceBusPayloadDecoders adds no decoder: no voice telemetry crosses this build's bus.
func voiceBusPayloadDecoders() map[event.Type]natsbus.PayloadDecoder { return nil }

// buildVoiceWebhookServer mounts no call receiver in a Community build.
func buildVoiceWebhookServer(*engine, bool, *slog.Logger) (*http.Server, error) { return nil, nil }
