// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

func TestPutConfigRejectsProtocolSwitchWithCarriedOverEIDASMinLoA(t *testing.T) {
	svc := auth.NewFederationService(testStore(t), fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, nil)
	ctx, actor := context.Background(), fedTestActor()

	samlIn := auth.FederationConfigInput{
		Protocol:        auth.ProtocolSAML,
		Enabled:         true,
		SAMLEntityID:    "https://sp.olivares.test/saml/metadata",
		SAMLMetadataURL: "https://idp.olivares.test/saml/metadata",
		SAMLACSURL:      "https://sp.olivares.test/v1/auth/federation/callback",
		SAMLIDPSSOURL:   "https://idp.olivares.test/saml/sso",
		AssuranceMapping: &model.FederationAssuranceMapping{
			EIDASMinLoA: model.EIDASLoASubstantial,
		},
	}
	if _, err := svc.PutConfig(ctx, actor, auth.GlobalFederationScope, samlIn); err != nil {
		t.Fatalf("initial SAML PutConfig failed: %v", err)
	}

	// Switching SAML -> OIDC while omitting assurance_mapping would carry over the
	// stored eidas_min_loa and must fail closed with ErrBadFederationConfig.
	oidcOmitted := oidcInput("https://idp.olivares.test", true)
	if _, err := svc.PutConfig(ctx, actor, auth.GlobalFederationScope, oidcOmitted); !errors.Is(err, auth.ErrBadFederationConfig) {
		t.Fatalf("SAML->OIDC PutConfig with omitted assurance_mapping = %v, want ErrBadFederationConfig", err)
	}

	// Explicitly clearing assurance_mapping.eidas_min_loa allows the switch.
	oidcCleared := oidcInput("https://idp.olivares.test", true)
	oidcCleared.AssuranceMapping = &model.FederationAssuranceMapping{}
	if _, err := svc.PutConfig(ctx, actor, auth.GlobalFederationScope, oidcCleared); err != nil {
		t.Fatalf("SAML->OIDC PutConfig with cleared eidas_min_loa failed: %v", err)
	}
}
