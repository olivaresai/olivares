// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// signInsSection is the deployment settings section that holds, per identity provider (its
// config ID), the fingerprint of the settings a person last signed in through it with.
// Require-SSO is enforced through a provider only while that fingerprint is the one of its
// current settings (postureFromConfig): a provider nobody has signed in through, or whose
// settings changed since, would leave every account but the superadmin's without a way in.
const signInsSection = "sso_sign_ins"

// SignInTestedDigest is the fingerprint of what decides whether a person can sign in
// through cfg: everything it stores but the posture it backs (require-SSO, the network
// allow-list), its label, its on/off state and its row bookkeeping. A hash of public
// settings and sealed values, never a secret. Fixtures use it to stand for a sign-in.
func SignInTestedDigest(cfg model.FederationConfig) string {
	cfg.BaseFields = model.BaseFields{ID: cfg.ID}
	cfg.RequireSSO, cfg.NetworkAllowCIDRs, cfg.Status, cfg.DisplayName = false, nil, "", ""
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "" // never matches a record: the provider backs nothing
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// signInTested reports whether a sign-in went through cfg at its current settings.
func signInTested(cfg model.FederationConfig, signIns map[string]string) bool {
	recorded := signIns[cfg.ID.String()]
	return recorded != "" && cfg.Protocol != "" && recorded == SignInTestedDigest(cfg)
}

// errSignInsUnreadable marks a sign-ins section (or settings document) that does not
// decode. Readers treat it as no sign-in recorded (signInsOrUntested); a writer refuses.
var errSignInsUnreadable = errors.New("the tested sign-ins of the deployment settings are unreadable")

// signInsIn reads the section inside a transaction, with the rest of the document so a
// writer can put it back whole.
func signInsIn(ctx context.Context, as store.AuthScope) (map[string]string, []model.DeploymentSettings, map[string]json.RawMessage, error) {
	signIns := map[string]string{}
	// One row per deployment (the deployment_settings_singleton index): a page of one holds it.
	rows, _, err := as.DeploymentSettings().List(ctx, model.Query{Limit: 1})
	doc := map[string]json.RawMessage{}
	if err != nil || len(rows) == 0 {
		return signIns, rows, doc, err
	}
	if err := json.Unmarshal([]byte(rows[0].Doc), &doc); err != nil {
		return nil, rows, nil, fmt.Errorf("%w: %w", errSignInsUnreadable, err)
	}
	if doc == nil {
		return nil, rows, nil, fmt.Errorf("%w: deployment settings must be a JSON object", errSignInsUnreadable)
	}
	if data, ok := doc[signInsSection]; ok {
		if err := json.Unmarshal(data, &signIns); err != nil {
			return nil, rows, nil, fmt.Errorf("%w: %w", errSignInsUnreadable, err)
		}
		if signIns == nil {
			signIns = map[string]string{}
		}
	}
	return signIns, rows, doc, nil
}

// signInsOrUntested is signInsIn for a reader. An unreadable record must lock nobody out:
// it reads as no sign-in recorded, so require-SSO waits and password sign-in (the
// superadmin's included) stays open, and the fault is logged for the operator. A store
// error is returned as it is.
func signInsOrUntested(ctx context.Context, as store.AuthScope) (map[string]string, error) {
	signIns, _, _, err := signInsIn(ctx, as)
	if errors.Is(err, errSignInsUnreadable) {
		slog.Error("sso: tested sign-ins unreadable; every provider reads as untested and password sign-in stays open", "err", err)
		return map[string]string{}, nil
	}
	return signIns, err
}

func (s *FederationService) signIns(ctx context.Context) (map[string]string, error) {
	var signIns map[string]string
	err := s.st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		signIns, err = signInsOrUntested(ctx, as)
		return err
	})
	return signIns, err
}

// RecordSignIn marks the provider idp names as signed in through at the settings the
// sign-in used (idp.SignInDigest, taken when the provider was resolved). A provider whose
// settings changed since keeps its own record, a digest that is not the named provider's
// marks nothing, and so does the env-configured provider (no managed row, no digest).
// Entries of providers that no longer exist are dropped on the way.
func (s *FederationService) RecordSignIn(ctx context.Context, idp ResolvedIdP, user model.ID) error {
	if s == nil || idp.SignInDigest == "" {
		return nil
	}
	return s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := LockDeploymentSettings(ctx, as); err != nil {
			return err
		}
		configs, err := drainList(ctx, as.FederationConfigs().List, model.Query{})
		if err != nil {
			return err
		}
		var cfg model.FederationConfig
		live := map[string]bool{}
		for _, c := range configs {
			live[c.ID.String()] = true
			if c.TargetTenantID == idp.Scope && c.Alias == model.NormalizeFederationAlias(idp.Alias) {
				cfg = c
			}
		}
		if cfg.ID.IsZero() || cfg.Protocol == "" || SignInTestedDigest(cfg) != idp.SignInDigest {
			return nil
		}
		signIns, rows, doc, err := signInsIn(ctx, as)
		if err != nil {
			return err
		}
		if signIns[cfg.ID.String()] == idp.SignInDigest {
			return nil
		}
		for id := range signIns {
			if !live[id] {
				delete(signIns, id)
			}
		}
		signIns[cfg.ID.String()] = idp.SignInDigest
		if doc[signInsSection], err = json.Marshal(signIns); err != nil {
			return err
		}
		if len(rows) == 0 {
			doc["version"] = json.RawMessage(`"olivares.deployment.settings.v1"`)
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			_, err = as.DeploymentSettings().Create(ctx, model.DeploymentSettings{Doc: string(raw)})
		} else {
			row := rows[0]
			row.Doc = string(raw)
			_, err = as.DeploymentSettings().Update(ctx, row)
		}
		if err != nil {
			return err
		}
		_, err = as.Audit().Append(ctx, model.AuditDraft{
			Actor: "user:" + user.String(), ActorKind: model.ActorUser, Action: "federation.sign_in.tested",
			TargetKind: "core.federation_config", TargetID: cfg.ID,
		})
		return err
	})
}
