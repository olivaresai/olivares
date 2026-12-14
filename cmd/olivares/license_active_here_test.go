// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// A license is active on one server at a time, and nothing counts servers. While an instance
// lease of a valid license runs on this server, LicenseStatus says so
// (active_on_this_server) and the license card says «Active on this server». It carries no count
// of servers or instances in any case: no instances object, and no number of either.
func TestLicenseStatusSaysActiveOnThisServerOnlyWhileALeaseRuns(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	svc, _, _ := newTestLicenseService(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	asked := 0
	answer := func(runs bool) func(license.Verified, string) bool {
		return func(license.Verified, string) bool {
			asked++
			return runs
		}
	}
	statusOf := func(t *testing.T) (bool, map[string]json.RawMessage) {
		t.Helper()
		st, err := svc.LicenseStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]json.RawMessage
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		if _, ok := wire["instances"]; ok {
			t.Fatalf("the license status counts instances: %s", wire["instances"])
		}
		return st.ActiveOnThisServer, wire
	}

	// No license: the seam is not even asked.
	thisEdition.licenseActiveHere = answer(true)
	if got, wire := statusOf(t); got || wire["active_on_this_server"] != nil || asked != 0 {
		t.Fatalf("no license: active_on_this_server = %v, asked %d times; want absent and never asked", got, asked)
	}

	blob := signTestLicense(t, license.Claims{Licensee: "Active here fixture", IssuedAt: now, ExpiresAt: now.Add(25 * 24 * time.Hour)})
	if _, err := svc.InstallLicense(ctx, blob, false); err != nil {
		t.Fatal(err)
	}

	t.Run("no lease holder in this build: absent", func(t *testing.T) {
		thisEdition.licenseActiveHere = nil
		if got, wire := statusOf(t); got || wire["active_on_this_server"] != nil {
			t.Fatalf("active_on_this_server = %v; want absent", got)
		}
	})
	t.Run("a holder with no lease running here: absent", func(t *testing.T) {
		thisEdition.licenseActiveHere = answer(false)
		if got, wire := statusOf(t); got || wire["active_on_this_server"] != nil {
			t.Fatalf("active_on_this_server = %v; want absent", got)
		}
	})
	t.Run("a lease running here: active on this server, and nothing more", func(t *testing.T) {
		thisEdition.licenseActiveHere = answer(true)
		got, wire := statusOf(t)
		if !got || string(wire["active_on_this_server"]) != "true" {
			t.Fatalf("active_on_this_server = %v (wire %s); want true", got, wire["active_on_this_server"])
		}
	})
	t.Run("a lease that ended unrenewed: absent", func(t *testing.T) {
		thisEdition.licenseActiveHere = answer(true)
		thisEdition.licenseLeaseRenewal = func(license.Verified, string) (string, time.Time, string, time.Time) {
			return license.RenewalNotRenewed, now.Add(-time.Hour), "", time.Time{}
		}
		if got, wire := statusOf(t); got || wire["active_on_this_server"] != nil {
			t.Fatalf("active_on_this_server = %v; want absent once the lease ended", got)
		}
	})
}
