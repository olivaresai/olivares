// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// siemForwardAuthorization is the license question the SIEM ledger forwarder asks at every
// pass: the one a person authoring a SIEM sink meets, the edition port siemSink, which the
// eventing module binds as its sink gate. The port reads the live license, so a lapse stops
// the push at the next tick and the cursor waits for the renewal. No port forwards.
func siemForwardAuthorization() error {
	if gate := thisEdition.siemSink; gate != nil {
		return gate()
	}
	return nil
}
