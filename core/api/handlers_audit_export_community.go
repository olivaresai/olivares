// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !enterprise

package api

import (
	"net/http"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/store"
)

func (s *Server) handleAuditExport(w http.ResponseWriter, r *http.Request, _ ModuleContext) {
	s.writeError(w, r, audit.ErrBusinessAudit)
}

// handleAuditVerify verifies the chain structurally AND verifies every signed
// checkpoint against the keys this installation signed them with
// (audit.Signer.CheckpointVerifier). It does NOT self-audit
// (verification is an observer; auditing it would grow the chain it inspects).
func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	tenant := mc.Tenant
	from := queryInt64(r, "from", 1)
	var structural store.VerifyReport
	var checks audit.CheckpointReport
	// The off-box key may have to come from its key service: read it before the store opens.
	keys, keyErr := s.signer.CheckpointVerifier(r.Context())
	err := s.st.View(r.Context(), tenant, func(sc store.Scope) error {
		rep, err := sc.Audit().Verify(r.Context(), from)
		if err != nil {
			return err
		}
		structural = rep
		if keyErr != nil {
			// A broken chain is said all the same. The verdict on an intact one rests on
			// its checkpoints, and nothing verified them.
			if rep.OK {
				return keyErr
			}
			checks.Reason = audit.ReasonCheckpointKeyUnavailable
			return nil
		}
		checks, err = audit.VerifyCheckpointsWith(r.Context(), sc.Audit(), keys)
		return err
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// No checkpoints is pending, not corruption. An empty chain still cannot
	// report success: no links were verified. Keep the strict checkpoint boolean
	// and the three-state status so clients can distinguish pending from failure.
	cpStatus := checks.Status()
	checkpointsTrustworthy := cpStatus != audit.CheckpointStatusFailed
	verified := structural.OK && structural.Checked > 0 && checkpointsTrustworthy
	checkpoints := map[string]any{
		"ok": checks.OK, "status": string(cpStatus), "count": checks.Checkpoints,
		"latest_attested_seq": checks.LatestAttestedSeq,
		"first_bad_seq":       checks.FirstBadSeq, "reason": checks.Reason,
	}
	// When the newest attested entry was signed; absent while nothing is attested.
	if checks.LatestAttestedSeq > 0 {
		checkpoints["latest_attested_at"] = checks.LatestAttestedAt.String()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": verified,
		"chain": map[string]any{
			"ok": structural.OK, "checked": structural.Checked,
			"break_at": structural.BreakAt, "reason": structural.Reason,
		},
		"checkpoints": checkpoints,
	})
}
