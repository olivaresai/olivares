// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestValidateFederationInputRejectsInvalidEIDASMinLoA(t *testing.T) {
	validSAML := func(minLoA string) FederationConfigInput {
		return FederationConfigInput{
			Protocol:        ProtocolSAML,
			SAMLEntityID:    "https://sp.olivares.test/saml/metadata",
			SAMLMetadataURL: "https://idp.olivares.test/saml/metadata",
			SAMLACSURL:      "https://sp.olivares.test/saml/acs",
			SAMLIDPSSOURL:   "https://idp.olivares.test/saml/sso",
			AssuranceMapping: &model.FederationAssuranceMapping{
				EIDASMinLoA: minLoA,
			},
		}
	}

	for _, okVal := range []string{"", model.EIDASLoASubstantial, model.EIDASLoAHigh} {
		if err := validateFederationInput(validSAML(okVal)); err != nil {
			t.Errorf("validateFederationInput(eidas_min_loa=%q) = %v, want nil", okVal, err)
		}
	}

	for _, badVal := range []string{
		model.EIDASLoALow,
		"substantial",
		"high",
		"http://eidas.europa.eu/NotNotified/LoA/substantial",
		"http://eidas.europa.eu/NotNotified/LoA/high",
		"https://eidas.europa.eu/LoA/high",
		"HTTP://eidas.europa.eu/LoA/high",
		"http://eidas.europa.eu/LoA/high ",
		" http://eidas.europa.eu/LoA/substantial",
	} {
		if err := validateFederationInput(validSAML(badVal)); !errors.Is(err, ErrBadFederationConfig) {
			t.Errorf("validateFederationInput(eidas_min_loa=%q) = %v, want ErrBadFederationConfig", badVal, err)
		}
	}

	oidcWithEIDAS := FederationConfigInput{
		Protocol:     ProtocolOIDC,
		OIDCIssuer:   "https://idp.olivares.test",
		OIDCClientID: "client-1",
		AssuranceMapping: &model.FederationAssuranceMapping{
			EIDASMinLoA: model.EIDASLoASubstantial,
		},
	}
	if err := validateFederationInput(oidcWithEIDAS); !errors.Is(err, ErrBadFederationConfig) {
		t.Errorf("validateFederationInput(OIDC with eidas_min_loa) = %v, want ErrBadFederationConfig", err)
	}
}
