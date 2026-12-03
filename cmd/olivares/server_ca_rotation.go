// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"log/slog"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// recordCARotation appends one audit event when the start replaced the local authority by itself
// (the server's addresses changed outside the names the old one was limited to) and marks the
// record, so a later start does not audit it again. An administrator's replacement is audited by
// its own route and leaves no such record.
func recordCARotation(ctx context.Context, st store.Store, log *slog.Logger, certPath string) error {
	rotation, ok := secure.ReadCARotation(certPath)
	if !ok || rotation.Recorded {
		return nil
	}
	// The event is keyed by the hash of the authority it is about, so a start that died between the
	// append and the mark does not audit it a second time.
	target := model.ID(rotation.CASHA256)
	audited := false
	if err := st.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 1, func(e model.AuditEvent) error {
			if e.Action == "server.ca.rotated" && e.TargetID == target {
				audited = true
			}
			return nil
		})
	}); err != nil {
		return err
	}
	if !audited {
		err := st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
			event, err := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: model.ActorSystem, ActorKind: model.ActorSystem,
				Action: "server.ca.rotated", TargetKind: model.Kind("core.server_ca"), TargetID: target,
				Meta: map[string]any{"reason": "address_changed", "names": rotation.Names, "at": rotation.At},
			})
			if err != nil {
				return err
			}
			if event.Seq == 0 {
				return store.ErrAuditSpoolFull
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	log.Warn("the local certificate authority was replaced because the server's addresses changed: every device has to trust the server again", "names", rotation.Names)
	return secure.MarkCARotationRecorded(certPath)
}
