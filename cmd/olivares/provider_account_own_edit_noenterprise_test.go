// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"net/http"
	"testing"
)

// EDITIONS P1 and P2: in Olivares AI Community a person edits their own provider account
// (PATCH /v1/m/sessions/provider-accounts/{ref}). The edit answers 200 and is stored: the
// read and the list show it, and the account's reference, owner and home stay as they were
// made. It sits beside TestCommunityServesAPersonTheirOwnProviderAccount, which holds make,
// list, read and claim.
func TestCommunityLetsAPersonEditTheirOwnProviderAccount(t *testing.T) {
	s := bootStubSessionEngine(t, false)
	const base = "/v1/m/sessions/provider-accounts"

	made := s.do("POST", base+"/mine", map[string]any{"driver": "claude"}, http.StatusCreated)
	ref, _ := made["account_ref"].(string)
	owner, _ := made["owner_id"].(string)
	home, _ := made["home_relative"].(string)
	if ref == "" || owner == "" || home == "" {
		t.Fatalf("POST %s/mine = %v; want an owned account with its home", base, made)
	}

	const label = "My work login"
	edited := s.do("PATCH", base+"/"+ref, map[string]any{"display_name": label}, http.StatusOK)
	if edited["account_ref"] != ref || edited["display_name"] != label || edited["owner_id"] != owner || edited["home_relative"] != home {
		t.Fatalf("PATCH %s/%s = %v; want the same account, owned by %s, labeled %q", base, ref, edited, owner, label)
	}

	// The change is stored: a fresh read and the list both carry it.
	got := s.do("GET", base+"/"+ref, nil, http.StatusOK)
	if got["display_name"] != label || got["owner_id"] != owner || got["home_relative"] != home {
		t.Fatalf("GET %s/%s after the edit = %v; want the label %q stored", base, ref, got, label)
	}
	list := s.do("GET", base, nil, http.StatusOK)
	items, _ := list["items"].([]any)
	found := 0
	for _, item := range items {
		if row, _ := item.(map[string]any); row["account_ref"] == ref {
			found++
			if row["display_name"] != label {
				t.Errorf("the list shows %s labeled %v, want %q", ref, row["display_name"], label)
			}
		}
	}
	if found != 1 {
		t.Fatalf("GET %s lists %s %d times after the edit, want once: %v", base, ref, found, list)
	}
}
