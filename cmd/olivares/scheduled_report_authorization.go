// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "net/http"

// reportScheduleAuthorization is the license question the report schedule pump asks before it
// runs any stored schedule: the one a person scheduling a report meets, the route gate this
// build binds asked about POST /v1/m/reporting/schedules. The gate reads the live license at
// every call, so a lapse stops new scheduled reports at the next tick while the stored ones
// stay readable. No gate (an engine that checks no edition) runs them.
func reportScheduleAuthorization() error {
	if gate := thisEdition.routeGate; gate != nil {
		return gate(http.MethodPost, "/v1/m/reporting/schedules")
	}
	return nil
}
