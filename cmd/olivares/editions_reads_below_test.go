// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"slices"
	"testing"
)

// A placed route that reads keeps a key's stored data from being read below its edition,
// unless it is one of the routes named as reading nothing a person stored: the two claims
// views of the last sign-ins. A future GET under the same key that reads what was stored
// (a provider's configuration, an export) cannot pass as one of them.
func TestOnlyTheNamedClaimsViewsReadNothingStored(t *testing.T) {
	for _, c := range []struct {
		prefix  string
		methods []string
		read    bool
	}{
		{"/v1/console/sso/claims", []string{"GET", "HEAD"}, false},
		{"/v1/members/sso-claims", []string{"GET", "HEAD"}, false},
		{"/v1/console/sso/config", []string{"GET", "HEAD"}, true},
		{"/v1/m/finops/spend/export", []string{"GET", "HEAD"}, true},
		{"/v1/console/sso/claims", []string{"GET", "DELETE"}, true},
		{"/v1/agent-groups", []string{"DELETE"}, true},
		{"/v1/console/sso", []string{"PUT", "POST"}, false},
	} {
		if got := placesAStoredRead(c.prefix, c.methods); got != c.read {
			t.Errorf("%s %v places a read of stored data = %v, want %v", c.prefix, c.methods, got, c.read)
		}
	}
}

// readsNothingStored names, one by one, the placed GET routes that read nothing a person
// stored: the claims views of the last sign-ins, which hold only what the identity provider
// asserted, for a day. Any other placed GET or HEAD counts as a read of stored data, so a
// future one under the same key (a provider's configuration, an export) is not passed silently.
var readsNothingStored = []string{"/v1/console/sso/claims", "/v1/members/sso-claims"}

func isReadVerb(m string) bool { return m == "GET" || m == "HEAD" || m == "DELETE" }

// placesAStoredRead reports whether a placed route takes from below its edition the reading
// or removing of something a person stored.
func placesAStoredRead(prefix string, methods []string) bool {
	if !slices.ContainsFunc(methods, isReadVerb) {
		return false
	}
	viewOnly := !slices.ContainsFunc(methods, func(m string) bool { return m != "GET" && m != "HEAD" })
	return !viewOnly || !slices.Contains(readsNothingStored, prefix)
}
