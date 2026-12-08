// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A receipt of the largest tree an install accepts (an ACP Registry npm agent at its member
// limit, with deep node_modules paths) fits the receipt bound: the install that placed it can
// write its receipt and every later read can load it.
func TestTheReceiptBoundHoldsTheLargestTreeAnInstallAccepts(t *testing.T) {
	members := make([]ObservedMember, registryMaxMembers)
	deep := "lib/kimi/node_modules/@scope/" + strings.Repeat("nested-package/node_modules/", 5)
	for i := range members {
		members[i] = ObservedMember{Path: fmt.Sprintf("%s%05d/dist/chunk-%05d.mjs", deep, i, i), Kind: MemberKindRegular,
			SHA256: strings.Repeat("a", 64), Size: 123456789, Mode: 0o644}
	}
	rec := ReceiptV2{Schema: ReceiptSchemaV2, Driver: "kimi-code", Payload: ObservedPayloadInventory{Members: members}}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxReceiptBytes {
		t.Fatalf("a receipt of %d members is %d bytes, over the bound of %d", len(members), len(b), MaxReceiptBytes)
	}
}
