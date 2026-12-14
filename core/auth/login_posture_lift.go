// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The stored login posture below a build that enforces it.
//
// A deployment that recorded an enforcing build and stored a posture (single sign-on
// required, or a network allow-list) keeps it as a refusal in a build that does not carry
// login enforcement: sign-in is open only to administrators (guardNewLoginSession). An
// administrator lifts it on purpose (LiftLoginPosture): the posture is cleared from the
// deployment-wide provider, the audit log keeps what it was and who lifted it, and sign-in
// opens to everyone again. Where the posture is enforced nothing here applies.

// StoredLoginPosture is the deployment's stored login posture and whether this build refuses
// sign-in because of it.
type StoredLoginPosture struct {
	// RequireSSO: password sign-in is refused where the posture is enforced.
	RequireSSO bool
	// NetworkAllowCIDRs: sign-in is accepted only from these networks where it is enforced.
	NetworkAllowCIDRs []string
	// Enforced: this build enforces login posture (the component is wired).
	Enforced bool
	// Refused: this build cannot enforce it, the deployment recorded a build that did, and
	// sign-in is open only to administrators until it is lifted.
	Refused bool
}

// Configured reports whether anything is stored.
func (p StoredLoginPosture) Configured() bool {
	return LoginPostureConfigured(p.RequireSSO, p.NetworkAllowCIDRs)
}

// errLoginPostureEnforced refuses a lift while this build enforces the posture.
var errLoginPostureEnforced error = loginPostureEnforcedError{}

type loginPostureEnforcedError struct{}

func (loginPostureEnforcedError) Error() string {
	return "auth: this build enforces the login posture: change it in the single sign-on settings"
}

// EditionInForce marks the refusal for the stored-restrictions routes.
func (loginPostureEnforcedError) EditionInForce() bool { return true }

// StoredLoginPosture reads the deployment-wide posture, the capability observation and the
// declared component state in one read.
func (a *Authenticator) StoredLoginPosture(ctx context.Context) (StoredLoginPosture, error) {
	var out StoredLoginPosture
	state := a.LoginComponentState()
	out.Enforced = state == LoginComponentWired
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		rows, err := drainList(ctx, as.FederationConfigs().List, byEq("target_tenant_id", GlobalFederationScope.String(), 0))
		if err != nil {
			return err
		}
		cfg, ok := configByAlias(rows, model.DefaultFederationAlias)
		if !ok {
			return nil
		}
		out.RequireSSO = cfg.RequireSSO
		out.NetworkAllowCIDRs = slices.Clone(cfg.NetworkAllowCIDRs)
		if !state.refusesRecordedDemand() || !out.Configured() {
			return nil
		}
		port := as.LoginCapability()
		if port == nil {
			return errLoginCapabilityPortMissing
		}
		obs, err := port.Read(ctx)
		if err != nil {
			return err
		}
		out.Refused = obs.Present
		return nil
	})
	return out, err
}

// LiftLoginPosture clears the stored posture (require-SSO and the network allow-list) from
// the deployment-wide provider in a build that does not enforce it, and records it in the
// audit log under actor with what was stored. It answers errLoginPostureEnforced where the
// posture is enforced, and false when nothing was stored. Lifting only reduces demand, like
// ReleaseRequireSSO: a build that enforces the posture applies what is stored again only
// after an administrator sets it there.
func (s *FederationService) LiftLoginPosture(ctx context.Context, actor Principal) (bool, error) {
	if s.LoginComponentState() == LoginComponentWired {
		return false, errLoginPostureEnforced
	}
	cfg, found, err := s.loadConfigByAlias(ctx, GlobalFederationScope, model.DefaultFederationAlias)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if !found || !LoginPostureConfigured(cfg.RequireSSO, cfg.NetworkAllowCIDRs) {
		return false, nil
	}
	err = s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := s.guardConfigWrite(ctx, as, nil); err != nil {
			return err
		}
		next := cfg
		next.RequireSSO = false
		next.NetworkAllowCIDRs = nil
		saved, err := as.FederationConfigs().Update(ctx, next)
		if err != nil {
			return err
		}
		return metaAudit(ctx, as, actor, "auth.login_policy.lifted", "core.federation_config", saved.ID, map[string]any{
			"require_sso":         cfg.RequireSSO,
			"network_allow_cidrs": slices.Clone(cfg.NetworkAllowCIDRs),
			"component_state":     s.LoginComponentState().String(),
		})
	})
	if err != nil {
		return false, err
	}
	s.invalidateAll()
	return true, nil
}
