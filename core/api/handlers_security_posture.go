// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/core/store"
)

// Confinement is what the session runner wired on this node can confine a session in,
// as the composition root reads it from the sessions module.
type Confinement struct {
	// Isolations are the isolations the runner accepts: native, and container where a
	// container runtime was found. None while no runner is wired.
	Isolations []string
	// FolderRequired: every native child must be confined to its folder, so a node
	// without Landlock refuses native launches rather than run them unconfined.
	FolderRequired bool
	// CeilingsState and CeilingsReason are what the engine found about a native session's
	// memory and task ceilings on this node, when it started or at its last launch
	// (sessions.SessionCeilings): unknown, applied, missing (with the reason), shared (the
	// engine runs in a container, whose limits its sessions share; with the reason) or off.
	CeilingsState  string
	CeilingsReason string
	// MountsState, MountsReason and MountsRemedy are the engine's check, when it started, of the
	// read-only mounts that keep a native session from changing what it may not write
	// (sessions.SessionMounts): given, refused or unanswered; empty where it has not checked. The
	// remedy names the setting of this deployment that allows them.
	MountsState  string
	MountsReason string
	MountsRemedy string
	// ProcessViewState, ProcessViewReason and ProcessViewRemedy are the engine's last check of the
	// view of only its own processes a native session gets (sessions.ProcessView): given or
	// refused; empty where it has not checked. Where it is refused, a server of two or more people
	// starts no session.
	ProcessViewState  string
	ProcessViewReason string
	ProcessViewRemedy string
}

// SetConfinement wires what the session runner can confine a session in on this node.
// Unset, the posture says it does not know.
func (s *Server) SetConfinement(read func() Confinement) { s.confinement = read }

// SetConfinementProbe replaces the engine's folder-confinement probe (confine.Probe), for a
// test that measures a node with or without Landlock.
func (s *Server) SetConfinementProbe(probe func() confine.State) { s.confineProbe = probe }

type postureFolder struct {
	Mode   string `json:"mode"`
	ABI    int    `json:"abi"`
	Reason string `json:"reason"`
}

type postureCeilings struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// postureHostCheck is what this host answered when the engine asked it for something a session
// needs, and the setting that allows it where the host refused.
type postureHostCheck struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
	Remedy string `json:"remedy"`
}

type postureConfinement struct {
	Default         string           `json:"default"`
	Available       []string         `json:"available"`
	Folder          postureFolder    `json:"folder"`
	LaunchesRefused bool             `json:"launches_refused"`
	Ceilings        postureCeilings  `json:"ceilings"`
	Mounts          postureHostCheck `json:"mounts"`
	ProcessView     postureHostCheck `json:"process_view"`
}

type postureSignIn struct {
	SSOConfigured      bool   `json:"sso_configured"`
	SSORequired        bool   `json:"sso_required"`
	SSORequiredSaved   bool   `json:"sso_required_saved"`
	AdminStepUp        string `json:"admin_step_up"`
	AdminStepUpDefault bool   `json:"admin_step_up_default"`
	AdminStepUpAsks    string `json:"admin_step_up_asks"`
}

type postureAudit struct {
	OK                bool   `json:"ok"`
	ChainOK           bool   `json:"chain_ok"`
	Checked           int64  `json:"checked"`
	CheckpointStatus  string `json:"checkpoint_status"`
	Checkpoints       int    `json:"checkpoints"`
	LatestAttestedSeq int64  `json:"latest_attested_seq"`
}

type securityPosture struct {
	Confinement *postureConfinement `json:"confinement"`
	SignIn      postureSignIn       `json:"sign_in"`
	// Audit is null when the ledger's checkpoints could not be verified.
	Audit *postureAudit `json:"audit"`
	// Enforcement is null until the composition root wires the enforcement points.
	Enforcement *postureEnforcement `json:"enforcement"`
}

// postureKeyTimeout bounds how long the posture waits for the key service that holds the
// checkpoint key: the rest of the page does not need it.
const postureKeyTimeout = 10 * time.Second

// handleSecurityPosture reads the three places this installation enforces, as this build
// enforces them: how a session is confined, how a person signs in, and whether the
// evidence ledger holds. It names the enforcement points too, with today's blocks and the
// newest ones, from the refusals those points wrote to the ledger. It is an observer: it writes nothing, records nothing in the
// ledger it inspects, and starts no session or runtime. The ledger verdict is the one
// GET /v1/audit/verify gives.
func (s *Server) handleSecurityPosture(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	out := securityPosture{}
	if s.confinement != nil {
		c := s.confinement()
		probe := s.confineProbe
		if probe == nil {
			probe = confine.Probe
		}
		state := probe()
		// A child that must be confined to its folder is refused where Landlock is not.
		refused := c.FolderRequired && state.Mode != confine.ModeLandlock
		out.Confinement = &postureConfinement{
			Default:         "native",
			Available:       c.Isolations,
			Folder:          postureFolder{Mode: string(state.Mode), ABI: state.ABI, Reason: state.Reason},
			LaunchesRefused: refused,
			Ceilings:        postureCeilings{State: c.CeilingsState, Reason: c.CeilingsReason},
			Mounts:          postureHostCheck{State: c.MountsState, Reason: c.MountsReason, Remedy: c.MountsRemedy},
			ProcessView:     postureHostCheck{State: c.ProcessViewState, Reason: c.ProcessViewReason, Remedy: c.ProcessViewRemedy},
		}
		if out.Confinement.Mounts.State == "" {
			out.Confinement.Mounts.State = "unknown"
		}
		if out.Confinement.ProcessView.State == "" {
			out.Confinement.ProcessView.State = "unknown"
		}
		if out.Confinement.Ceilings.State == "" {
			out.Confinement.Ceilings.State = "unknown"
		}
		if out.Confinement.Available == nil {
			out.Confinement.Available = []string{}
		}
	}

	// The step-up an administrative change asks of the caller now: the saved policy, or
	// what the unsaved default asks (a passkey for an administrator holding one usable here).
	step, err := s.stepUpReport(r, mc.Principal)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	out.SignIn.AdminStepUp, out.SignIn.AdminStepUpDefault = step.policy, step.byDefault
	out.SignIn.AdminStepUpAsks = step.policy
	if step.byDefault {
		out.SignIn.AdminStepUpAsks = step.asks
	}
	// Require-SSO is reported as required only where this build enforces it: a login policy
	// is wired and an active identity provider backs it (anti-lockout). The open build
	// never enforces it; a saved intent is reported apart.
	if s.fedSvc != nil {
		configured, err := s.fedSvc.Configured(r.Context(), auth.GlobalFederationScope)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		p, err := s.fedSvc.Posture(r.Context())
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		out.SignIn.SSOConfigured = configured
		out.SignIn.SSORequiredSaved = p.RequireSSO
		out.SignIn.SSORequired = p.RequireSSO && p.HasActiveIdP && s.authr.EnforcesLogin()
	}

	var structural store.VerifyReport
	var checks audit.CheckpointReport
	// The tallying points' refusals of today are read before the organization's view opens:
	// they live in the auth partition, and one transaction must not wait on another.
	tallies, err := s.refusalTalliesToday(r.Context(), mc)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	// So is the off-box checkpoint key, which may have to come from its key service.
	keyCtx, cancel := context.WithTimeout(r.Context(), postureKeyTimeout)
	keys, keyErr := s.signer.CheckpointVerifier(keyCtx)
	cancel()
	err = s.st.View(r.Context(), mc.Tenant, func(sc store.Scope) error {
		rep, err := sc.Audit().Verify(r.Context(), 1)
		if err != nil {
			return err
		}
		structural = rep
		if keyErr == nil {
			if checks, err = audit.VerifyCheckpointsWith(r.Context(), sc.Audit(), keys); err != nil {
				return err
			}
		}
		enf, err := s.readEnforcement(r.Context(), sc, tallies)
		if err != nil {
			return err
		}
		out.Enforcement = enf
		return nil
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if keyErr != nil && structural.OK {
		// Not a failure of the ledger: nobody could verify its checkpoints. A broken chain
		// is said all the same.
		s.log.Warn("api: the posture leaves the ledger out", "err", keyErr, "request_id", requestID(r.Context()))
		writeJSON(w, http.StatusOK, out)
		return
	}
	cpStatus := checks.Status()
	out.Audit = &postureAudit{
		OK:                structural.OK && structural.Checked > 0 && cpStatus != audit.CheckpointStatusFailed,
		ChainOK:           structural.OK,
		Checked:           structural.Checked,
		CheckpointStatus:  string(cpStatus),
		Checkpoints:       checks.Checkpoints,
		LatestAttestedSeq: checks.LatestAttestedSeq,
	}
	writeJSON(w, http.StatusOK, out)
}
