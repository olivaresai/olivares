// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// errNoData is returned when a seam method is used before the engine (or a test)
// wired the data handle via UseData.
var errNoData = errors.New("governance: module has no data handle; call UseData first")

// RosterReport summarizes one reconciliation pass.
type RosterReport struct {
	Source              string `json:"source,omitempty"`
	Sources             int    `json:"sources"`
	ProvidersConfigured int    `json:"providers_configured"`
	Identities          int    `json:"identities"`
	Collections         int    `json:"collections"`
	Memberships         int    `json:"memberships"`
	// ProvidersFailed names the identity sources whose Snapshot did not answer this
	// call. It exists so that ONE failing source stops taking the whole tenant down
	// with it — see handleRosterSync — and so that surviving is not the same as
	// succeeding silently: a caller reading only `sources` would see a smaller number
	// and no reason for it.
	ProvidersFailed []RosterProviderFailure `json:"providers_failed,omitempty"`
	Note            string                  `json:"note,omitempty"`
}

// RosterProviderFailure is one identity source that a roster sync could not read: which one it
// is in the configuration, and why, in words this server wrote.
//
// The error itself stays in the log. A directory's error can carry a host, a DN or a fragment
// of a token, and this answer goes to whoever may ask for a sync.
type RosterProviderFailure struct {
	// Name and Kind are those of the source's entry in the configuration.
	Name string `json:"name,omitempty"`
	Kind string `json:"kind,omitempty"`
	// Provider is the Go type of the connector, e.g. "*conjur.Source".
	Provider string `json:"provider"`
	// Class is why it could not be read, one of a closed set: credential, forbidden,
	// not_found, limit_exceeded, http_status, dns, tls, timeout, connection_refused,
	// unreachable, invalid_answer, or other when only the log says it.
	Class string `json:"class"`
	// HTTPStatus is the status the source answered, when it answered one.
	HTTPStatus int `json:"http_status,omitempty"`
	// Reason says the class in words.
	Reason string `json:"reason"`
}

// identityByExternalID resolves a core Identity by external_id with the bridge's
// own ambiguity tolerance: it returns the first match (Limit 2 distinguishes 0/1
// from 2+), never silently picking one of several for ATTRIBUTION — but for an
// idempotent UPSERT, enriching the first match is correct. Under the single-writer
// SQLite deployment (MaxOpenConns(1)) there is no concurrent second creator, so no
// duplicate arises; there is no DB-level unique index on identity.external_id
// (single-writer model, see access-map/bridge.go), which is why this and the
// bridge must both key on external_id alone to converge.
func identityByExternalID(ctx context.Context, sc store.Scope, ref string) (model.Identity, bool, error) {
	list, _, err := sc.Identities().List(ctx, model.Query{Filters: []model.Filter{eq("external_id", ref)}, Limit: 2})
	if err != nil {
		return model.Identity{}, false, err
	}
	if len(list) == 0 {
		return model.Identity{}, false, nil
	}
	return list[0], true, nil
}

// containsInlineCredential rejects the obvious ways a credential could be smuggled
// into a value field (basic-auth userinfo in a URL, or a secret-like assignment).
// It is a guardrail, not a scanner — the real guarantee is the allow-list on
// identity metadata and the typed specs elsewhere. It never stores the matched value.
func containsInlineCredential(s string) bool {
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	if i := strings.Index(low, "://"); i >= 0 {
		rest := low[i+3:]
		if at := strings.IndexByte(rest, '@'); at >= 0 && strings.IndexByte(rest[:at], ':') >= 0 {
			return true
		}
	}
	for _, kw := range []string{"token=", "secret=", "password=", "passwd=", "api_key=", "apikey=", "access_key=", "client_secret="} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}
