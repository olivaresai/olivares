// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// An agent session is minted as KindUser with its launcher's UserID, so the owner
// check must refuse it on its own: reaching the vault must not depend on the
// workspace-confinement check in secretScope staying in place.
func TestOwnsVaultItemRefusesAnAgentSession(t *testing.T) {
	id := model.NewID()
	name := auth.PersonalVaultPrefix + id.String() + "/item"
	person := auth.Principal{Kind: auth.KindUser, UserID: id}
	if !ownsVaultItem(person, name) {
		t.Fatal("the signed-in owner must own their own vault item")
	}
	for label, p := range map[string]auth.Principal{
		"agent":   {Kind: auth.KindUser, UserID: id, AgentIdentity: "agent-1"},
		"session": {Kind: auth.KindUser, UserID: id, SessionIdentity: "session-1"},
	} {
		if ownsVaultItem(p, name) {
			t.Errorf("a principal carrying an %s identity owned the launcher's vault item", label)
		}
	}
}

func TestSecretPutEditionRefusalTrimsPersonalVaultPrefix(t *testing.T) {
	ownerID := model.NewID()
	otherID := model.NewID()
	tenant := model.NewTenantID()
	person := auth.Principal{Kind: auth.KindUser, UserID: ownerID}
	s := &Server{grantEdition: func() string { return license.EditionEngineer }}

	// Leading or trailing whitespace around a non-owned vault name must still hit the
	// Business shared-vaults edition gate instead of bypassing it.
	for _, rawName := range []string{
		" " + auth.PersonalVaultPrefix + "shared-folder/item",
		"\t" + auth.PersonalVaultPrefix + otherID.String() + "/note ",
		auth.PersonalVaultPrefix + "shared-folder/item",
	} {
		err := s.secretPutEditionRefusal(person, tenant, rawName)
		var edErr *EditionRequiredError
		if !errors.As(err, &edErr) || edErr.Edition != license.EditionBusiness || edErr.Capability != "shared-vaults" {
			t.Fatalf("secretPutEditionRefusal(%q) = %v, want Business shared-vaults EditionRequiredError", rawName, err)
		}
	}

	// Owner's own personal vault item remains Community even when trimmed.
	if err := s.secretPutEditionRefusal(person, tenant, auth.PersonalVaultPrefix+ownerID.String()+"/note"); err != nil {
		t.Fatalf("secretPutEditionRefusal(own vault) = %v, want nil", err)
	}
}
