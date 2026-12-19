// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"net/http"

	"github.com/olivaresai/olivares/connectors/shared/delivery"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
)

// modelHTTPClient is the client of the server's model requests: the tracing one, with the
// limit on a stalled call under it. With trace export on, the tracing one reads a whole
// answer before it returns, so a limit around it could not tell a long answer from a stalled one.
func modelHTTPClient(tracer *obstrace.Provider) *http.Client {
	return tracer.AnthropicHTTPClient(delivery.StallTransport(nil))
}
