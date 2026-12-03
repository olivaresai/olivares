// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// memberToReplaceDTO is what the organization replaces now that a person has left:
// names only, never a value.
type memberToReplaceDTO struct {
	// SessionSecrets are the secrets the person's sessions were given.
	SessionSecrets []string `json:"session_secrets"`
	// VaultItems are the items of the shared vaults the person could read; empty where the
	// edition has no shared vaults.
	VaultItems []string `json:"vault_items"`
	// Unread says why the lists could not be read before the removal; absent when they were.
	Unread string `json:"unread,omitempty"`
	// RemovedAt is when the removal, or the suspension, that kept the lists was recorded.
	RemovedAt string `json:"removed_at"`
}

// handleMemberToReplace answers GET /v1/members/{id}/to-replace: what the newest removal of the
// person from the resolved tenant, or in Business their newest suspension, kept of what to
// replace (core/auth to_replace.go). It reads the tenant's own entry of that act, so it answers
// for a person who is no longer a member; a person with no such entry is 404. The permission is the one the removal checks (user:write), a caller
// confined to a workspace is refused as the removal refuses it, and the read is one entry in the
// record. It answers in every edition: what an edition does not hold
// is an empty list.
func (s *Server) handleMemberToReplace(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	// A removal is a tenant-wide act, and so is what it kept (core/auth RemoveMember).
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		s.writeError(w, r, auth.ErrWorkspaceConfined)
		return
	}
	id, err := model.ParseID(chi.URLParam(r, "id"))
	if err != nil || id.IsZero() {
		s.writeError(w, r, store.ErrNotFound)
		return
	}
	ctx := r.Context()
	var (
		kept  KeptToReplace
		found bool
	)
	err = s.st.View(ctx, mc.Tenant, func(sc store.Scope) (err error) {
		kept, found, err = NewestToReplace(ctx, sc, id)
		return err
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !found {
		s.writeError(w, r, store.ErrNotFound)
		return
	}
	if err := s.st.Mutate(ctx, mc.Tenant, func(sc store.Scope) error {
		return appendAuditWithMeta(ctx, sc, mc.Principal, "member.to_replace.read", "core.user", id, nil)
	}); err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, memberToReplaceDTO{
		SessionSecrets: kept.SessionSecrets, VaultItems: kept.VaultItems, Unread: kept.Unread, RemovedAt: kept.At.String(),
	})
}

// KeptToReplace is what the newest removal or suspension of a person kept of what to replace:
// the lists, why they could not be read ("" when they were) and when the act was recorded.
type KeptToReplace struct {
	auth.ToReplace
	Unread string
	At     model.Timestamp
}

// NewestToReplace reads, in sc's tenant, what the newest removal of user, or in Business their
// newest suspension, kept of what to replace (core/auth to_replace.go). It reads the tenant's own
// entry of that act, so it answers for a person who is no longer a member. found is false when no
// such entry of the person keeps it. A walk yields no metadata: each entry, newest first, is read
// again as a verified anchor, whose stored metadata is checked against the chain.
func NewestToReplace(ctx context.Context, sc store.Scope, user model.ID) (kept KeptToReplace, found bool, err error) {
	walker, walks := sc.Audit().(store.FilteredReverseWalker)
	anchors, reads := sc.Audit().(store.VerifiedAuditAnchorReader)
	if !walks || !reads {
		return KeptToReplace{}, false, store.ErrAuditFilterUnavailable
	}
	head, err := auditHeadSeq(ctx, sc)
	if err != nil || head < 1 {
		return KeptToReplace{}, false, err
	}
	filter := store.AuditFilter{TargetKind: "core.user", TargetID: user.String()}
	err = walker.WalkFilteredDesc(ctx, head, filter, func(ev model.AuditEvent) error {
		if !auth.KeepsToReplace(ev.Action) {
			return nil
		}
		_, canonical, ok, err := anchors.ReadVerifiedAuditAnchor(ctx, ev.Seq)
		if err != nil || !ok {
			return errors.Join(err, store.ErrAuditFilterUnavailable)
		}
		var meta map[string]any
		if err := json.Unmarshal([]byte(canonical), &meta); err != nil {
			return err
		}
		list, unread, has := auth.ToReplaceOf(meta)
		if !has {
			return nil
		}
		kept, found = KeptToReplace{ToReplace: list, Unread: unread, At: ev.OccurredAt}, true
		return errStopWalk
	})
	if errors.Is(err, errStopWalk) {
		err = nil
	}
	return kept, found, err
}
