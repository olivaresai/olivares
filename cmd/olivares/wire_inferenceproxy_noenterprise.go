// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"log/slog"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// The inference proxy, its egress rules and its device grants are part of Olivares AI
// Engineer, and the Community export withholds them with what is built
// on the proxy's policy and its PEP: the governed Chat path of the models module and Ask.
// The registry placeholder holds the inferenceproxy namespace and its tables, so what was
// stored stays in the store and in a backup; this build opens no
// proxy listener. The licensed build constructs them (wire_inferenceproxy_enterprise.go).

// inferenceProxyWiring holds nothing in a Community build.
type inferenceProxyWiring struct{}

func (*inferenceProxyWiring) modules() []api.Module { return nil }

func (*inferenceProxyWiring) useGuardrails([]api.Module) {}

func (*inferenceProxyWiring) reportListening(func() bool, func(string) bool) {}

func (*inferenceProxyWiring) bindApprovers(auth.Approvers) {}

func (*inferenceProxyWiring) bindAsk(*bootState) {}

func (*inferenceProxyWiring) bindChat(*bootState) {}

func (*inferenceProxyWiring) recordNoProxy() {}

func (*inferenceProxyWiring) withdrawProxy() {}

// buildClaudeMessagesProxyServer mounts no inference proxy in a Community build: serve
// asks for it only when the running edition includes the proxy, and this build's never
// does (inferenceproxy_edition.go names a configured proxy in the log instead).
func buildClaudeMessagesProxyServer(*engine, *slog.Logger, string) (*http.Server, error) {
	return nil, nil
}
