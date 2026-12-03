// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Expire data left by an earlier Business installation, including after a downgrade.
const (
	SSOClaimsRetention = 24 * time.Hour
	ssoClaimsSection   = "sso_claims"
)

// WithClock replaces the clock the claims record and view read (tests); nil keeps time.Now.
func (s *FederationService) WithClock(now func() time.Time) *FederationService {
	s.clock = now
	return s
}

func (s *FederationService) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// PruneSSOClaims removes from storage the claims past SSOClaimsRetention and those of
// providers that no longer exist, with no sign-in and no view: the engine's periodic job
// calls it (cmd/olivares ssoclaimsprune.go), so an idle server does not keep a sign-in's
// identity in the settings document, nor in its backups, past the retention. It writes only
// when it drops something, records no view, and reports how many entries it dropped.
func (s *FederationService) PruneSSOClaims(ctx context.Context) (int, error) {
	if s == nil {
		return 0, nil
	}
	now := s.now()
	due := false
	if err := s.st.AuthView(ctx, func(as store.AuthScope) error {
		configs, err := drainList(ctx, as.FederationConfigs().List, model.Query{})
		if err != nil {
			return err
		}
		claims, _, _, err := ssoClaimsIn(ctx, as)
		if err != nil {
			return err
		}
		due, err = pruneSSOClaims(claims, configs, now)
		return err
	}); err != nil || !due {
		return 0, err
	}
	dropped := 0
	err := s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if err := LockDeploymentSettings(ctx, as); err != nil {
			return err
		}
		configs, err := drainList(ctx, as.FederationConfigs().List, model.Query{})
		if err != nil {
			return err
		}
		claims, rows, doc, err := ssoClaimsIn(ctx, as)
		if err != nil {
			return err
		}
		before := len(claims)
		changed, err := pruneSSOClaims(claims, configs, now)
		if err != nil || !changed {
			return err
		}
		dropped = before - len(claims)
		return updateSSOClaims(ctx, as, rows[0], doc, claims)
	})
	if err != nil {
		return 0, err
	}
	return dropped, nil
}

// pruneSSOClaims drops the claims past retention and those of providers that no longer
// exist, and reports whether it dropped any.
func pruneSSOClaims(claims map[string]json.RawMessage, configs []model.FederationConfig, now time.Time) (bool, error) {
	live := map[string]bool{}
	for _, c := range configs {
		if c.Protocol != "" {
			live[c.ID.String()] = true
		}
	}
	pruned := false
	for id, raw := range claims {
		var c struct {
			At time.Time `json:"at"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return false, err
		}
		if !live[id] || now.Sub(c.At) > SSOClaimsRetention {
			delete(claims, id)
			pruned = true
		}
	}
	return pruned, nil
}

// ssoClaimsIn reads the section inside a transaction, with the rest of the document so a
// writer can put it back whole.
func ssoClaimsIn(ctx context.Context, as store.AuthScope) (map[string]json.RawMessage, []model.DeploymentSettings, map[string]json.RawMessage, error) {
	claims := map[string]json.RawMessage{}
	doc := map[string]json.RawMessage{}
	// One row per deployment (the deployment_settings_singleton index): a page of one holds it.
	rows, _, err := as.DeploymentSettings().List(ctx, model.Query{Limit: 1})
	if err != nil || len(rows) == 0 {
		return claims, rows, doc, err
	}
	if err := json.Unmarshal([]byte(rows[0].Doc), &doc); err != nil {
		return nil, rows, nil, err
	}
	if doc == nil {
		return nil, rows, nil, errors.New("deployment settings must be a JSON object")
	}
	if data, ok := doc[ssoClaimsSection]; ok {
		if err := json.Unmarshal(data, &claims); err != nil {
			return nil, rows, nil, err
		}
		if claims == nil {
			claims = map[string]json.RawMessage{}
		}
	}
	return claims, rows, doc, nil
}

// Pruning only updates an existing document. Unexpired entries retain all of their fields.
func updateSSOClaims(ctx context.Context, as store.AuthScope, row model.DeploymentSettings, doc map[string]json.RawMessage, claims map[string]json.RawMessage) error {
	var err error
	if len(claims) == 0 {
		delete(doc, ssoClaimsSection)
	} else if doc[ssoClaimsSection], err = json.Marshal(claims); err != nil {
		return err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	row.Doc = string(raw)
	_, err = as.DeploymentSettings().Update(ctx, row)
	return err
}
