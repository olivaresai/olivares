// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// The seam has one job: an enterprise gate raises a refusal, and every open-core mapper
// recognizes it however deep it was wrapped. If errors.Is stops working here, three
// surfaces silently go back to answering 500.
func TestAddonRefusalSurvivesWrapping(t *testing.T) {
	err := license.AddonRequired("compliance-packs", "compliance.depth.export")

	if !errors.Is(err, license.ErrAddonRequiresLicense) {
		t.Fatal("a refusal must match the sentinel the mappers switch on")
	}
	wrapped := fmt.Errorf("module: %w", fmt.Errorf("handler: %w", err))
	if !errors.Is(wrapped, license.ErrAddonRequiresLicense) {
		t.Fatal("a doubly-wrapped refusal must still match — handlers wrap freely")
	}

	addon, op, ok := license.AddonRefusal(wrapped)
	if !ok || addon != "compliance-packs" || op != "compliance.depth.export" {
		t.Fatalf("AddonRefusal(wrapped) = (%q,%q,%v), want the add-on and operation back", addon, op, ok)
	}
	if !strings.Contains(err.Error(), "compliance-packs") || !strings.Contains(err.Error(), "compliance.depth.export") {
		t.Fatalf("the message must name both the add-on and the operation, got %q", err.Error())
	}
}

// A refusal with no subject still matches, so a gate that cannot name the operation
// degrades to a stable 403 rather than falling through to 500.
func TestBareAddonRefusalStillMatches(t *testing.T) {
	addon, op, ok := license.AddonRefusal(license.ErrAddonRequiresLicense)
	if !ok || addon != "" || op != "" {
		t.Fatalf("AddonRefusal(sentinel) = (%q,%q,%v), want ok with no subject", addon, op, ok)
	}
	if _, _, ok := license.AddonRefusal(errors.New("something else")); ok {
		t.Fatal("an unrelated error must NOT be reported as an entitlement refusal")
	}
	if _, _, ok := license.AddonRefusal(nil); ok {
		t.Fatal("nil must not be reported as an entitlement refusal")
	}
}

// The renewal warning carries the hours left, rounded up, from the first failed renewal; once the
// lease ended it is the refusal's own sentence. A refusal by the license service is its own state:
// it names the reason, never tells the operator to connect a server that is connected, and gives
// the hours left only while a lease still runs.
func TestRenewalWarningSaysTheHoursLeft(t *testing.T) {
	for _, c := range []struct {
		state  string
		left   time.Duration
		reason string
		want   string
	}{
		{license.RenewalFailing, 60*time.Hour + time.Minute, "", "license renewal failed: 61 hours left; connect this server to renew"},
		{license.RenewalFailing, 30 * time.Minute, "", "license renewal failed: 1 hour left; connect this server to renew"},
		{license.RenewalNotRenewed, 0, "", "license not renewed: connect this server to renew"},
		{license.RenewalRefused, 0, "binding_denied", "license renewal refused by the license service: this server is no longer the one this license is activated on"},
		{license.RenewalRefused, -time.Hour, "authority_denied", "license renewal refused by the license service: the license no longer covers this server"},
		{license.RenewalRefused, 60*time.Hour + time.Minute, "operation_conflict", "license renewal refused by the license service: another server holds the lease of this license; 61 hours left"},
		{license.RenewalRefused, 0, "proof_invalid", "license renewal refused by the license service: the license service did not accept this server's proof of identity"},
		{license.RenewalRefused, 0, "unknown", "license renewal refused by the license service"},
		{"", time.Hour, "", ""},
	} {
		got := license.RenewalWarning(c.state, c.left, c.reason)
		if got != c.want {
			t.Errorf("RenewalWarning(%q, %v, %q) = %q, want %q", c.state, c.left, c.reason, got, c.want)
		}
		if c.state == license.RenewalRefused && strings.Contains(got, "connect this server") {
			t.Errorf("RenewalWarning(%q, %v, %q) = %q; a refusal by the service must not tell the operator to connect the server", c.state, c.left, c.reason, got)
		}
	}
	if license.NotRenewedSentence != "license not renewed: connect this server to renew" {
		t.Fatalf("NotRenewedSentence = %q", license.NotRenewedSentence)
	}
	if strings.Contains(license.RenewalRefusedSentence, "connect this server") {
		t.Fatalf("RenewalRefusedSentence = %q", license.RenewalRefusedSentence)
	}
}

// A refusal names the edition that includes its add-on: the one its gate gave, Business when
// the gate gave none. Either way it is still the add-on refusal the mappers match.
func TestAnAddonRefusalNamesTheEditionThatIncludesIt(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{license.AddonRequired("compliance-packs", "compliance.depth.export"), license.EditionBusiness},
		{license.AddonRequiredIn(license.EditionBusiness, "compliance-packs", "compliance.depth.export"), license.EditionBusiness},
		{license.AddonRequiredIn(license.EditionEnterprise, "x", "y"), license.EditionEnterprise},
		{license.AddonRequiredIn(license.EditionEngineer, "x", "y"), license.EditionEngineer},
		{license.AddonRequiredIn("", "x", "y"), license.EditionBusiness},
	} {
		wrapped := fmt.Errorf("handler: %w", c.err)
		var refusal *license.AddonRequiredError
		if !errors.As(wrapped, &refusal) || refusal.RequiredEdition() != c.want {
			t.Fatalf("RequiredEdition(%v) = %v, want %q", c.err, refusal, c.want)
		}
		if !errors.Is(wrapped, license.ErrAddonRequiresLicense) {
			t.Fatalf("%v does not match ErrAddonRequiresLicense", c.err)
		}
		if addon, op, ok := license.AddonRefusal(wrapped); !ok || addon != refusal.Addon || op != refusal.Operation {
			t.Fatalf("AddonRefusal(%v) = (%q,%q,%v)", c.err, addon, op, ok)
		}
	}
	// The edition is not in the error's text: the text of AddonRequired stays what it was.
	if got, want := license.AddonRequiredIn(license.EditionEnterprise, "x", "y").Error(), license.AddonRequired("x", "y").Error(); got != want {
		t.Fatalf("AddonRequiredIn text = %q, want AddonRequired's %q", got, want)
	}
}
