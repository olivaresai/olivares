// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// auditBlockSuffixes end the action of every ledger record of a refused tool call. Each
// enforcement point writes its own, and a call stops at the first one that refuses it,
// so one call leaves one of them:
//   - `<driver>.approval.deny`: the native approval policy, for the drivers that ask
//     the engine (cmd/olivares/providerapprovalpolicy.go);
//   - `hook.tool.deny`: the Claude Code hook (modules/sessions/hookpep/claudehookpep.go);
//   - `mcp.tool.deny`: the MCP gateway (cmd/olivares/internal/mcpgateway/auditor.go);
//   - `codex.hook.deny` and `grok.hook.deny`: the hooks of those engines
//     (cmd/olivares/hookpepevidence.go, engineLedgerAction).
//
// What else a call can leave is not a refusal and is not counted: an `.ask` held for a
// person, and the `.allow` that a failed evidence write was downgraded from (the deny
// that replaces it is the one record counted).
var auditBlockSuffixes = []string{".approval.deny", ".tool.deny", ".hook.deny"}

const (
	// auditBlocksDefaultWindow is the count's span when ?since is not given.
	auditBlocksDefaultWindow = 24 * time.Hour
	// auditBlocksMaxWindow bounds how far back one count may look.
	auditBlocksMaxWindow = 31 * 24 * time.Hour
)

// auditBlocksResponse is how many tool calls were refused since a time.
type auditBlocksResponse struct {
	Count int64  `json:"count"`
	Since string `json:"since"`
}

// handleAuditBlocks counts the tenant's refused tool calls (the ledger events of
// auditBlockSuffixes, whichever enforcement point recorded them) since ?since, an RFC 3339 time within the last 31 days (default: the
// last 24 hours). It is the Overview's "blocks today" figure and, like the bell's read,
// it does not append an audit.read: a count asked for on every Overview open must not
// fill the ledger with its own looking. The store counts without decoding a row, from
// the first event after the time, so the cost follows the events since, not the ledger.
func (s *Server) handleAuditBlocks(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	now := time.Now()
	since := now.Add(-auditBlocksDefaultWindow)
	if raw := r.URL.Query().Get("since"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			s.badRequest(w, r, "since must be an RFC 3339 time")
			return
		}
		since = parsed
	}
	if since.Before(now.Add(-auditBlocksMaxWindow)) {
		s.badRequest(w, r, "since must be within the last 31 days")
		return
	}
	out := auditBlocksResponse{Since: since.UTC().Format(time.RFC3339)}
	err := s.st.View(r.Context(), mc.Tenant, func(sc store.Scope) error {
		counter, ok := sc.Audit().(store.FilteredCounter)
		if !ok {
			return store.ErrAuditFilterUnavailable
		}
		n, err := counter.CountFiltered(r.Context(), store.AuditFilter{ActionSuffixes: auditBlockSuffixes, Since: &since})
		out.Count = n
		return err
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
