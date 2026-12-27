// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !enterprise

package api

import (
	"context"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/store"
)

func (g *grpcService) VerifyAudit(ctx context.Context, req *apiv1.VerifyAuditRequest) (*apiv1.VerifyAuditResponse, error) {
	_, tenant, err := g.s.grpcAuthorize(ctx, "audit:read", req.GetTenant())
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	from := req.GetFrom()
	if from < 1 {
		from = 1
	}
	// The off-box key may have to come from its key service: read it before the store opens.
	keys, keyErr := g.s.signer.CheckpointVerifier(ctx)
	out := &apiv1.VerifyAuditResponse{}
	err = g.s.st.View(ctx, tenant, func(sc store.Scope) error {
		rep, err := sc.Audit().Verify(ctx, from)
		if err != nil {
			return err
		}
		var cr audit.CheckpointReport
		if keyErr == nil {
			if cr, err = audit.VerifyCheckpointsWith(ctx, sc.Audit(), keys); err != nil {
				return err
			}
		} else if rep.OK {
			// Match REST: only a broken chain is said without its checkpoints.
			return keyErr
		}
		out.ChainOk, out.Checked = rep.OK, rep.Checked
		out.CheckpointsOk, out.CheckpointCount = cr.OK, int32(cr.Checkpoints)
		out.LatestAttestedSeq = cr.LatestAttestedSeq
		// Match REST: no checkpoints is pending; failed signatures are not.
		cpStatus := cr.Status()
		out.CheckpointStatus = string(cpStatus)
		out.Ok = rep.OK && rep.Checked > 0 && cpStatus != audit.CheckpointStatusFailed
		return nil
	})
	if err != nil {
		return nil, grpcErrorFor(ctx, err)
	}
	return out, nil
}
