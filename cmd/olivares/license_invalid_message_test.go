// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// A license the keyring refuses keeps its chain and its text for the CLI, and answers the API
// with the sentinel and the remedy only: the keyring's error can name a file of the data
// directory.
func TestLicenseInvalidAnswersTheRemedyNotTheCause(t *testing.T) {
	cause := fmt.Errorf("read /var/lib/olivares/license-trust.json: %w", license.ErrKeyringInvalid)
	err := licenseInvalid(cause)
	if !errors.Is(err, api.ErrLicenseInvalid) || !errors.Is(err, license.ErrKeyringInvalid) {
		t.Fatalf("%v: the chain lost api.ErrLicenseInvalid or the keyring's refusal", err)
	}
	if !strings.Contains(err.Error(), "/var/lib/olivares/license-trust.json") {
		t.Errorf("Error() = %q, want the keyring's text kept for the CLI", err.Error())
	}
	var public interface{ ClientMessage() string }
	if !errors.As(err, &public) {
		t.Fatalf("%v carries no ClientMessage", err)
	}
	msg := public.ClientMessage()
	if strings.Contains(msg, "/var/lib/olivares") {
		t.Errorf("ClientMessage() = %q carries the data directory's path", msg)
	}
	if want := api.ErrLicenseInvalid.Error() + " — " + licenseTrustAction(cause); msg != want {
		t.Errorf("ClientMessage() = %q, want %q", msg, want)
	}
}
