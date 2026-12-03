// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/url"
	"os"
	"testing"
)

// pgMaintenanceForTest is the fixture superuser DSN without an sslmode (the local
// test cluster has no TLS), set in env so commands take it as a reference.
func pgMaintenanceForTest(t *testing.T, env string) string {
	t.Helper()
	maintenance := os.Getenv("OLIVARES_TEST_POSTGRES_SUPERUSER_DSN")
	if maintenance == "" {
		t.Skip("requires task-local PostgreSQL")
	}
	u, err := url.Parse(maintenance)
	if err != nil {
		t.Fatal("fixture DSN is not a URL")
	}
	q := u.Query()
	q.Del("sslmode")
	u.RawQuery = q.Encode()
	t.Setenv(env, u.String())
	return u.String()
}
