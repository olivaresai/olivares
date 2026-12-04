// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// A publication opens its credential for the person who publishes: the custody is told
// the kind and the person, and the record names them (cmd/olivares gitpublishcustody.go).
func TestAPublicationNamesThePersonItsCredentialIsOpenedFor(t *testing.T) {
	h := newHarness(t)
	if _, err := h.push(h.user(), "op-use", "refs/heads/olivares/use", ""); err != nil {
		t.Fatal(err)
	}
	h.custody.mu.Lock()
	defer h.custody.mu.Unlock()
	if len(h.custody.opened) == 0 {
		t.Fatal("the publication opened no host")
	}
	if got := h.custody.opened[0]; got.Kind != auth.SecretUsePublish || got.Person != userA {
		t.Fatalf("the credential was opened for %+v, want the publishing person", got)
	}
}
