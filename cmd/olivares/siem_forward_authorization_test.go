// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"testing"
)

// The SIEM ledger forwarder asks the license question a person authoring a SIEM sink meets
// (the edition port siemSink, the same gate the eventing module binds), read at every pass,
// so a lapse stops the push at the next tick. No port (an edition without SIEM push) lets
// the forwarder decide nothing: it forwards.
func TestTheSIEMForwarderAsksTheSIEMSinkGate(t *testing.T) {
	saved := thisEdition.siemSink
	t.Cleanup(func() { thisEdition.siemSink = saved })

	lapsed := errors.New("license not renewed")
	calls := 0
	thisEdition.siemSink = func() error { calls++; return lapsed }
	if err := siemForwardAuthorization(); !errors.Is(err, lapsed) || calls != 1 {
		t.Fatalf("siemForwardAuthorization with a refusing gate = %v after %d calls; want the gate's refusal, asked once", err, calls)
	}
	thisEdition.siemSink = func() error { return nil }
	if err := siemForwardAuthorization(); err != nil {
		t.Fatalf("siemForwardAuthorization with an open gate = %v; want nil", err)
	}
	thisEdition.siemSink = nil
	if err := siemForwardAuthorization(); err != nil {
		t.Fatalf("siemForwardAuthorization with no gate = %v; want nil", err)
	}
}
