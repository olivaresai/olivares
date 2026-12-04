// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Oversight of another person's session is recorded (EDITIONS.md O1, Business). The run routes'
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
)

// reachedByOversight reports whether caller reaches rec only by oversight: another person
// launched it. A run no person launched is nobody's, and the caller's own run is theirs.
func reachedByOversight(rec model.Record, caller auth.Principal) bool {
	launcher := rec.String(colRunLauncherUserID)
	return launcher != "" && launcher != caller.UserID.String()
}

// readsContent is the content rule of a session: its words and output are the person's who
// started it (COURSE: «person A cannot read or use B's … session, transcript …»; EDITIONS S6,
// «the administrator's included»). Business oversight reaches another person's session for who
// used what, when, with which tools, folders and connections and at what cost (journey 8),
// never for its title cut from the first message, its last message, its transcript or its
// output. EDITIONS O1's «see» is withdrawn under COURSE's refusal row, pending an
// amendment of EDITIONS.md; the acts of oversight (stop, input) are unchanged.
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

// recordRunListOversight writes one entry for a list page that shows an overseer runs other
// people launched, with how many; a page of the caller's own runs writes none.
func recordRunListOversight(ctx context.Context, mc api.ModuleContext, shown []model.Record) error {
	return recordRunListOversightAt(ctx, mc, shown, "GET /runs")
}

func recordRunListOversightAt(ctx context.Context, mc api.ModuleContext, shown []model.Record, route string) error {
	others := 0
	for _, rec := range shown {
		if reachedByOversight(rec, mc.Principal) {
			others++
		}
	}
	if others == 0 {
		return nil
	}
	return mc.Data.Mutate(ctx, func(sc store.Scope) error {
		_, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(), Action: auditRunOversightList,
			TargetKind: runKind, Meta: map[string]any{"route": route, "others": others},
		})
		return err
	})
}
