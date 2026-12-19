// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secret

import (
	"os"
	"slices"
)

// ChildBaseEnv is the minimal, non-sensitive host environment every program the engine
// starts may have: PATH, HOME and the locale, terminal and temporary-file basics. None
// of them is ever the engine's own (EngineEnv), whatever a reference names.
func ChildBaseEnv() []string {
	return []string{"PATH", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "TERM", "TMPDIR", "TZ", "USER", "SHELL"}
}

// EngineEnv reports whether a host variable, outside the OLIVARES_ family, belongs to
// the engine, so that no program it starts for someone else (a session, an MCP server)
// inherits it. It is the one list of them:
//
//   - what the engine itself reads as a credential: the AWS keys (ledger signer, key
//     custody, the AWS secret reader and connectors), the token the vault secret reader
//     falls back to, the PostgreSQL driver's passwords and the files it reads them from,
//     the OTLP exporters' headers, and DATABASE_URL, the name the documented `--dsn env:`
//     reference gives the database;
//   - what the service manager gives this process alone: its notification and watchdog
//     sockets, the sockets it passes and the directory of its credentials;
//   - every variable the engine's configuration names in an `env:` reference
//     (EnvReferenced).
//
// A variable the engine never reads stays the host's, credential or not: KUBECONFIG,
// SSH_AUTH_SOCK, GOOGLE_APPLICATION_CREDENTIALS and the AZURE_ names are there for the
// tools an administrator runs beside it, and so are the AWS region and profile.
func EngineEnv(name string) bool {
	switch name {
	case "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
		"VAULT_TOKEN", "PGPASSWORD", "PGSSLPASSWORD", "PGPASSFILE", "PGSERVICEFILE", "DATABASE_URL",
		"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS", "OTEL_EXPORTER_OTLP_METRICS_HEADERS",
		"NOTIFY_SOCKET", "WATCHDOG_USEC", "WATCHDOG_PID",
		"LISTEN_FDS", "LISTEN_PID", "LISTEN_FDNAMES", "CREDENTIALS_DIRECTORY":
		return true
	}
	return !slices.Contains(ChildBaseEnv(), name) && EnvReferenced(name)
}

// NoteReferences records the variable of every `env:` reference among values, which are
// settings of the engine's configuration, so EnvReferenced knows it before anything
// resolves it. As in EnvHandler, only a variable that is set is recorded.
func NoteReferences(values ...string) {
	for _, v := range values {
		if ref, ok := ParseReference(v); ok && ref.Scheme == SchemeEnv && os.Getenv(ref.Locator) != "" {
			referencedEnv.Store(ref.Locator, struct{}{})
		}
	}
}
