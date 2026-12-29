// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Oversight of another person's session is recorded (Business). The run routes'
// owner rule lets an administrator reach a session another person started only under Business
// oversight (Dependencies.SteerOthers); each read, each act and each list page that reaches one
// writes one entry of the record with the overseer as actor, the run and its launcher, before it is
// served, and is refused when the entry cannot be written. The entry names the run, never its
// content. The Business session cockpit records its own doors the same way
// (session-cockpit.session.oversight_read, _act, _list).
const (
	auditRunOversightRead = "sessions.run.oversight_read"
	auditRunOversightAct  = "sessions.run.oversight_act"
	auditRunOversightList = "sessions.run.oversight_list"

	// oversightListPollWindow deduplicates passive Organization-view refresh polls
	// (?audit=poll) per tenant, overseer, route, and SHA-256 hash of the sorted visible
	// non-owned run references returned so background polling does not flood the ledger
	// while explicit view opens (?audit=open) and any page revealing a different set of
	// other people's runs always record.
	oversightListPollWindow = 5 * time.Minute
)

// oversightListAuditCacheKey keys the bounded passive-poll deduplication cache stored in
// runtimeState.activityAudits.
type oversightListAuditCacheKey struct{}

// reachedByOversight reports whether caller reaches rec only by oversight: another person
// launched it. A run no person launched is nobody's, and the caller's own run is theirs.
func reachedByOversight(rec model.Record, caller auth.Principal) bool {
	launcher := rec.String(colRunLauncherUserID)
	return launcher != "" && launcher != caller.UserID.String()
}

// readsContent is the content rule of a session: its words and output are the person's who
// started it: one person cannot read or use another's session or transcript, an
// administrator included. Business oversight reaches another person's session for who
// used what, when, with which tools, folders and connections and at what cost (journey 8),
// never for its title cut from the first message, its last message, its transcript or its
// output. Oversight does not see a session's content; its acts (stop, input) are unchanged.
func readsContent(rec model.Record, caller auth.Principal) bool {
	return !reachedByOversight(rec, caller)
}

// recordRunOversight writes one entry of the record for an overseer's read or act on rec.
func recordRunOversight(ctx context.Context, mc api.ModuleContext, action, route string, rec model.Record) error {
	return mc.Data.Mutate(ctx, func(sc store.Scope) error {
		return appendRunOversight(ctx, sc, mc, action, route, rec)
	})
}

func appendRunOversight(ctx context.Context, sc store.Scope, mc api.ModuleContext, action, route string, rec model.Record) error {
	_, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(), Action: action,
		TargetKind: runKind, TargetID: model.ID(rec.String(model.ColID)),
		Meta: map[string]any{"run_ref": rec.String(colRunRef), "launcher": rec.String(colRunLauncherUserID), "route": route},
	})
	return err
}

func recordRunListOversightAt(ctx context.Context, mc api.ModuleContext, shown []model.Record, route string) error { //nolint:unused // called by the work items of the licensed build
	others := len(overseenRunRefs(shown, mc.Principal))
	if others == 0 {
		return nil
	}
	return appendRunListOversight(ctx, mc, route, others, "")
}

func overseenRunRefs(shown []model.Record, caller auth.Principal) []string {
	var refs []string
	for _, rec := range shown {
		if reachedByOversight(rec, caller) {
			refs = append(refs, rec.String(colRunRef))
		}
	}
	return refs
}

func overseenRunRefsHash(refs []string) string {
	sorted := slices.Clone(refs)
	slices.Sort(sorted)
	h := sha256.New()
	for _, ref := range sorted {
		h.Write([]byte(ref))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func appendRunListOversight(ctx context.Context, mc api.ModuleContext, route string, others int, auditMode string) error {
	meta := map[string]any{"route": route, "others": others}
	if auditMode != "" {
		meta["audit_mode"] = auditMode
	}
	return mc.Data.Mutate(ctx, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(), Action: auditRunOversightList,
			TargetKind: runKind, Meta: meta,
		})
		return err
	})
}

func (m *Module) oversightListPollCache() *activityAuditCache {
	if v, ok := m.rt.activityAudits.Load(oversightListAuditCacheKey{}); ok {
		return v.(*activityAuditCache)
	}
	c := newActivityAuditCache(activityAuditMaxEntries, oversightListPollWindow)
	actual, _ := m.rt.activityAudits.LoadOrStore(oversightListAuditCacheKey{}, c)
	return actual.(*activityAuditCache)
}

// recordRunListOversightMode records an oversight list read while deduplicating passive
// Organization-view refresh polls (?audit=poll) within oversightListPollWindow only when
// the exact set of visible non-owned run references returned has not changed. Explicit view
// opens (?audit=open), legacy unparameterized reads, paging to different runs, and narrowed
// queries naming a different run always append immediately; every real oversight read
// remains fail-closed if the audit write fails.
func (m *Module) recordRunListOversightMode(ctx context.Context, mc api.ModuleContext, shown []model.Record, route, auditMode string) error {
	refs := overseenRunRefs(shown, mc.Principal)
	if len(refs) == 0 {
		return nil
	}
	cache := m.oversightListPollCache()
	now := m.now()
	dedupKey := string(mc.Tenant) + "\x00" + mc.Principal.Actor() + "\x00" + route + "\x00" + overseenRunRefsHash(refs)
	if auditMode == "poll" && cache.withinWindow(dedupKey, now) {
		return nil
	}
	if err := appendRunListOversight(ctx, mc, route, len(refs), auditMode); err != nil {
		return err
	}
	cache.record(dedupKey, now)
	return nil
}
