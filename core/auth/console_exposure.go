// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/webaddr"
)

// ErrExposureNeedsStepUp applies to managed exposure, never initial startup.
var ErrExposureNeedsStepUp = errors.New("Set Sign-in settings → Administrative step-up to totp or passkey before enabling public exposure or removing its protection.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written

// ErrAddressStrandsPasskeys refuses a change of the console's address that moves the passkey
// relying party while the administrative step-up requires a passkey and no active system
// administrator holds a passkey proven at the new name: a passkey works only for the name it
// was made for (WebAuthn rpId), so after the change nobody could meet the step-up.
var ErrAddressStrandsPasskeys = errors.New("Administrative step-up requires a passkey, and no system administrator has a passkey for the new address: passkeys work only for the name they were made for, so after this change nobody could meet the step-up. Set Sign-in settings → Administrative step-up to totp first, or keep the current address.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written

// RelyingPartyChange is the passkey relying-party id before and after a change of the
// console's address ("" where the address cannot be one). The zero value moves nothing.
type RelyingPartyChange struct{ From, To string }

// ConsoleExposureSettings is part of the existing deployment settings document.
// Enabled records exposure that may still be in effect: "public-url" once a saved
// address was cleared or replaced (other nodes apply the old origin until they
// restart), and the kinds the removed appliance helpers recorded on hosts that ran
// them. Nothing clears an entry, so administrative step-up stays required.
type ConsoleExposureSettings struct {
	PublicURL string          `json:"public_url,omitempty"`
	Enabled   map[string]bool `json:"enabled,omitempty"`
	// ListenPort is the port the console listens on, saved in Settings › Server address
	// or with `olivares port set`; 0 serves the deployment's (--listen, 8443 by default).
	// It applies at the next start, and only where the deployment does not pass --listen.
	ListenPort int `json:"listen_port,omitempty"`
	// FollowPort records the direct address's current port while an image
	// request is pending. A proxy or subsequently edited URL follows nothing.
	FollowPort int `json:"follow_listen_port,omitempty"`
}

func exposureDocument(ctx context.Context, as store.AuthScope) (ConsoleExposureSettings, []model.DeploymentSettings, map[string]json.RawMessage, error) {
	var exposure ConsoleExposureSettings
	// One row per deployment (the deployment_settings_singleton index): a page of one holds it.
	rows, _, err := as.DeploymentSettings().List(ctx, model.Query{Limit: 1})
	doc := map[string]json.RawMessage{}
	if err != nil {
		return exposure, rows, doc, err
	}
	if len(rows) > 0 {
		if err = json.Unmarshal([]byte(rows[0].Doc), &doc); err != nil {
			return exposure, rows, doc, err
		}
		if doc == nil {
			return exposure, rows, doc, errors.New("Deployment settings must be a JSON object.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		if data, ok := doc["console_exposure"]; ok {
			err = json.Unmarshal(data, &exposure)
		}
	}
	return exposure, rows, doc, err
}

func (x ConsoleExposureSettings) ManagedPublic() bool {
	if x.PublicURL != "" {
		return true
	}
	for _, enabled := range x.Enabled {
		if enabled {
			return true
		}
	}
	return false
}

func (a *Authenticator) ConsoleExposure(ctx context.Context) (ConsoleExposureSettings, error) {
	var exposure ConsoleExposureSettings
	err := a.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		exposure, _, _, err = exposureDocument(ctx, as)
		return err
	})
	return exposure, err
}

// SetConsolePublicURL saves the console's public address. rp is the relying party the
// address moves the passkeys from and to; a move that would leave nobody able to meet a
// passkey step-up is refused (ErrAddressStrandsPasskeys).
func (a *Authenticator) SetConsolePublicURL(ctx context.Context, actor Principal, raw string, rp RelyingPartyChange) error {
	if raw != "" {
		addr, err := webaddr.Parse("public_url", raw)
		if err != nil {
			return err
		}
		if addr.Scheme != "https" {
			return errors.New("Public console exposure requires an HTTPS address.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		raw = addr.Origin
	}
	return a.changeExposure(ctx, actor, raw != "", rp, func(x *ConsoleExposureSettings) {
		// Other nodes can still apply the old origin until their next restart. A
		// saved removal alone is no proof that all managed exposure has stopped.
		if x.PublicURL != "" {
			if x.Enabled == nil {
				x.Enabled = map[string]bool{}
			}
			x.Enabled["public-url"] = true
		}
		x.FollowPort = 0
		x.PublicURL = raw
	})
}

// SetConsoleListenPort saves the port the console listens on (0: the deployment's). The
// engine serves on servedPort now; a saved address on that port moves with it, so the
// address people type, the certificate's names and the passkey origins name the new one.
// An address on another port (a reverse proxy in front) stays as it is.
func (a *Authenticator) SetConsoleListenPort(ctx context.Context, actor Principal, port, servedPort, nextPort int) error {
	if port < 0 || port > 65535 {
		return errors.New("The port must be a number from 1 to 65535.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	// A port is not part of the relying-party id: passkeys keep working after a port change.
	return a.changeExposure(ctx, actor, false, RelyingPartyChange{}, func(x *ConsoleExposureSettings) { x.MoveListenPort(port, servedPort, nextPort) })
}

// SetPendingConsolePort records an authenticated request without moving the
// address used by links and passkeys until the image confirms the listener.
func (a *Authenticator) SetPendingConsolePort(ctx context.Context, actor Principal, port, servedPort int) error {
	if port < 0 || port > 65535 {
		return errors.New("The port must be a number from 1 to 65535.") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	// A port is not part of the relying-party id: passkeys keep working after a port change.
	return a.changeExposure(ctx, actor, false, RelyingPartyChange{}, func(x *ConsoleExposureSettings) { x.RequestListenPort(port, servedPort) })
}

// RequestListenPort keeps a direct origin on the working port until the image confirms the requested bind.
func (x *ConsoleExposureSettings) RequestListenPort(port, servedPort int) {
	x.ListenPort = port
	x.FollowPort = 0
	if addr, err := webaddr.Parse("public_url", x.PublicURL); err == nil && addr.PortNumber() == servedPort {
		x.FollowPort = servedPort
	}
}

// ConfirmImageConsolePort finishes the already authorized change after the
// image's listener is bound. An interrupted boot can repeat it on the next start.
func (a *Authenticator) ConfirmImageConsolePort(ctx context.Context, requested, inForce, defaultPort int) (bool, error) {
	approved := requested
	if approved == 0 {
		approved = defaultPort
	}
	if inForce < 1 || inForce > 65535 || approved != inForce {
		return false, nil
	}
	changed := false
	err := a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := LockDeploymentSettings(ctx, as); err != nil {
			return err
		}
		x, rows, doc, err := exposureDocument(ctx, as)
		if err != nil || x.ListenPort != requested || x.FollowPort == 0 {
			return err
		}
		before := x.PublicURL
		x.MoveListenPort(requested, x.FollowPort, inForce)
		changed = before != x.PublicURL
		doc["console_exposure"], err = json.Marshal(x)
		if err != nil {
			return err
		}
		return writeDeploymentDocument(ctx, as, rows, doc)
	})
	return changed && err == nil, err
}

// MoveListenPort saves port (0: the deployment's) for a console that serves servedPort
// now and will serve nextPort, and moves a saved address on servedPort with it. The host
// recovery (`olivares admin address --port`) makes the same change.
func (x *ConsoleExposureSettings) MoveListenPort(port, servedPort, nextPort int) {
	x.FollowPort = 0
	x.ListenPort = port
	if x.PublicURL == "" {
		return
	}
	addr, err := webaddr.Parse("public_url", x.PublicURL)
	if err == nil && addr.PortNumber() == servedPort {
		x.PublicURL = addr.WithPort(nextPort).Origin
	}
}

func (a *Authenticator) changeExposure(ctx context.Context, actor Principal, enabling bool, rp RelyingPartyChange, change func(*ConsoleExposureSettings)) error {
	if actor.Kind != KindUser || actor.CredID.IsZero() || actor.UserID.IsZero() {
		return ErrUnauthenticated
	}
	return a.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := LockDeploymentSettings(ctx, as); err != nil {
			return err
		}
		// The policy singleton is its first row in id order, the one every writer updates.
		policies, _, err := as.AuthPolicy().List(ctx, model.Query{Limit: 1})
		if err != nil {
			return err
		}
		policy := StepUpNone
		if len(policies) > 0 && policies[0].AdminStepUp != "" {
			policy = policies[0].AdminStepUp
			if !ValidStepUpPolicy(policy) {
				return ErrStepUpPolicyInvalid
			}
		}
		if enabling && policy == StepUpNone {
			return ErrExposureNeedsStepUp
		}
		policyCtx := WithStepUpSource(ctx, func(context.Context) (string, error) { return policy, nil })
		if !StepUpSatisfied(policyCtx, actor) {
			return stepUpOrUnavailable(policyCtx, actor, StepUpRequiredFor(policy))
		}
		if policy == StepUpPasskey && rp.From != rp.To {
			if err := keepsPasskeyStepUp(ctx, as, rp.To); err != nil {
				return err
			}
		}
		exposure, rows, doc, err := exposureDocument(ctx, as)
		if err != nil {
			return err
		}
		change(&exposure)
		doc["console_exposure"], err = json.Marshal(exposure)
		if err != nil {
			return err
		}
		if err := writeDeploymentDocument(ctx, as, rows, doc); err != nil {
			return err
		}
		_, err = as.Audit().Append(ctx, model.AuditDraft{Actor: actor.Actor(), ActorKind: actor.ActorKind(), Action: "console.exposure", TargetKind: "core.deployment_settings", Meta: map[string]any{"managed_public": exposure.ManagedPublic(), "listen_port": exposure.ListenPort}})
		return err
	})
}

// keepsPasskeyStepUp answers ErrAddressStrandsPasskeys unless an active system administrator,
// who alone may change the address back or the policy, holds a passkey proven at rpID.
func keepsPasskeyStepUp(ctx context.Context, as store.AuthScope, rpID string) error {
	if rpID == "" {
		return ErrAddressStrandsPasskeys
	}
	creds, err := drainList(ctx, as.WebAuthnCredentials().List, byEq("rp_id", rpID, 0))
	if err != nil {
		return err
	}
	for _, c := range creds {
		u, err := as.Users().Get(ctx, c.UserID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if u.IsSuperadmin && u.Status == model.StatusActive {
			return nil
		}
	}
	return ErrAddressStrandsPasskeys
}

// writeDeploymentDocument saves the deployment settings document: the first write creates the row
// with its version; later writes update it. The caller holds LockDeploymentSettings.
func writeDeploymentDocument(ctx context.Context, as store.AuthScope, rows []model.DeploymentSettings, doc map[string]json.RawMessage) error {
	if len(rows) == 0 {
		doc["version"] = json.RawMessage(`"olivares.deployment.settings.v1"`)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		_, err = as.DeploymentSettings().Create(ctx, model.DeploymentSettings{Doc: string(raw)})
		return err
	}
	row := rows[0]
	row.Doc = string(raw)
	_, err = as.DeploymentSettings().Update(ctx, row)
	return err
}

// LockDeploymentSettings serializes all writers of the singleton document with
// the policy decision that protects managed exposure, including on PostgreSQL.
func LockDeploymentSettings(ctx context.Context, as store.AuthScope) error {
	return lockAuthTransaction(ctx, as, "auth.deployment-settings")
}
