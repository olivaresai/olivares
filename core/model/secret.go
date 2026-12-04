// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

// ACME DNS credentials belong to the certificate worker. The original name
// still serves installations with legacy Cloudflare settings.
const (
	ACMETokenSecret  = "server/acme-dns-token"
	ACMESecretPrefix = "server/acme-dns/"
)

// SecretEntry is one row of the RUNTIME SECRET STORE: a named secret whose
// value is SEALED at rest (AES-256-GCM under an engine-held key, bound to the
// entry's scope as AAD) so the cleartext is never persisted, never logged and
// never returned by the API. An operator's connector / notify / identity / MCP
// config no longer carries a literal secret by value — it carries a reference
// (`store:<name>`) that the engine resolves to this sealed value at Open.
//
// Like every credential-bearing row (api_token, federation_config) it lives in
// the reserved system tenant (BaseFields.TenantID == SystemTenantID) and is
// reachable ONLY through the engine's auth partition (store.AuthScope) — a module
// holds no Store, so it can never read a secret value (the same isolation the auth
// catalog relies on). The Scope column is the deployment-wide-vs-per-tenant axis:
// Stores and resolves a single GLOBAL scope (Scope == SystemTenantID); the
// column is present from day one so per-tenant secrets are an additive row, never
// a schema change (the federation_config TargetTenantID precedent).
type SecretEntry struct {
	BaseFields
	// Scope is the tenant this secret governs. SystemTenantID is the global
	// (deployment-wide) secret — the only scope resolves. A real tenant id is
	// a per-tenant secret (additive, future).
	Scope TenantID
	// Name is the operator-facing handle a `store:<name>` reference resolves to.
	// Unique per scope; non-secret.
	Name string
	// ValueSealed is the sealed secret value (the engine's Sealer output, never the
	// cleartext, never a one-way hash — the engine must replay the real value to
	// the connector at Open).
	ValueSealed string
	// Hint is a non-secret server-keyed HMAC fingerprint prefix of the value, for
	// display and change-detection without revealing it.
	Hint string
	// Description is an optional non-secret note (what the secret is for).
	Description string
	// LastUse is the secret's last recorded use. It is written only together with
	// the record's entry of that use, in the same transaction, and never by Create
	// or Update (store.AuthScope.RecordSecretUse). Its zero value is a secret no
	// recorded use opened.
	LastUse SecretLastUse
}

// SecretLastUse is what the store keeps of a secret's last recorded use: when, the
// kind of use, the person and the session. It never holds the value or anything
// derived from it.
type SecretLastUse struct {
	// At is when the use was recorded; nil when none was.
	At *Timestamp
	// Kind is the kind of use (core/auth SecretUseKind), such as "session" or "engine".
	Kind string
	// Person is the account the use was for; zero for the engine's own use.
	Person ID
	// Session is the session the use was for; empty outside a session.
	Session string
	// Via names the consumer of a use outside a session (the MCP server, the repository,
	// the connector). It is not a column of the secret: it only keys the use's tally
	// (SecretUseTally), and is empty for a use in a session.
	Via string
}

// SecretUseTally is the running count of the uses of one secret by one consumer: a
// session, or, outside a session, a kind of use and the consumer it names. It is kept in
// place, one row per secret and consumer, so every use is counted and no use adds a line:
// the record of the secret (the signed one) holds the first use as its entry, and this row
// holds the first use, the last use and how many uses there have been, and survives a
// restart. It never holds a value or anything derived from one.
type SecretUseTally struct {
	BaseFields
	// Secret is the id of the secret entry the uses opened, and Scope its scope.
	Secret ID
	Scope  TenantID
	// Name is the secret's name when the use was first counted, for the view that lists it.
	Name string
	// Key is the consumer: the session's id, or "kind/via" outside a session.
	Key string
	// Person is the account the uses were for; zero for the engine's own use.
	Person ID
	// Session is the session the uses were for; empty outside a session.
	Session string
	// Kind is the kind of use (core/auth SecretUseKind).
	Kind string
	// Via names the consumer outside a session.
	Via string
	// FirstAt and LastAt are when the first and the latest use were recorded.
	FirstAt, LastAt Timestamp
	// Uses is how many uses were recorded: at least one.
	Uses int64
}
