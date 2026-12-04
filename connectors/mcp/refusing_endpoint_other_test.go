// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// refusingEndpoint is the base URL of a loopback server that was started and closed. Without
// the Unix socket calls the port is not held, so another listener may take it meanwhile; the
// Unix build holds it (refusing_endpoint_unix_test.go).
func refusingEndpoint(t *testing.T) string {
	t.Helper()
	stopped := httptest.NewServer(http.NotFoundHandler())
	stopped.Close()
	return stopped.URL
}
