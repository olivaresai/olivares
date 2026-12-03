//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// Channels are part of Olivares AI Engineer (EDITIONS K3). The consent
// checks' activated communication estate (communicationconsentretirementmessaging_test.go)
// runs in the licensed build; below it these stand in for it.

// messagingGraph is the licensed build's activated communication estate; no
// Community estate has one. It keeps the two members the shipped tests name.
type messagingGraph struct {
	sender  communicationHTTPTestUser
	control communicationHTTPTestUser //nolint:unused // used by cmd/olivares/capabilityprojection_http_test.go (//go:build enterprise)
}

// messagingSeeders and messagingSiblings are empty below Engineer: the rows they
// count are written only by the licensed build's channel services.
var (
	messagingSeeders  = map[string]retirementSeeder{}
	messagingSiblings = map[string]string{}
)

// withheldMessagingCases are the counted columns whose only writers are the
// licensed build's channel services. Their tables are declared in every build
// (modules/sessions/communication_schema.go, channel_schema.go); their retirement cases run in the licensed
// build. Every other counted column keeps its case here.
var withheldMessagingCases = map[string]bool{
	"sessions.message_delivery.recipient_ref":           true,
	"sessions.message_audience_recipient.recipient_ref": true,
	"sessions.decision_request.requester_ref":           true,
	"sessions.decision_request.owner_ref":               true,
	"sessions.handoff.from_ref":                         true,
	"sessions.handoff.to_ref":                           true,
}

// messagingCaseWithheld reports a counted column whose retirement case only the
// licensed build can seed.
func messagingCaseWithheld(key string) bool { return withheldMessagingCases[key] }

// bootMessagingEstate is never asked below Engineer: the activated communication estate is
// the licensed build's, and the tests that need it are in enterprise-tagged files. A shared
// test reaches it only for a messaging case, and messagingSeeders holds none here.
func bootMessagingEstate(t *testing.T, _ string) *consentEstate {
	t.Helper()
	t.Fatalf("the activated communication estate asked below Engineer")
	return nil
}

// messagingSubject is never asked below Engineer: no messaging case runs.
func (e *consentEstate) messagingSubject(label string) retirementSubject {
	e.t.Fatalf("messaging subject %q asked below Engineer", label)
	return retirementSubject{}
}

// messagingFenceSubject is never asked below Engineer: no messaging writer runs.
func (e *consentEstate) messagingFenceSubject(label string) fenceSubject {
	e.t.Fatalf("messaging fence subject %q asked below Engineer", label)
	return fenceSubject{}
}

// wantControlUntouched is never asked below Engineer: no estate holds controls.
func (e *consentEstate) wantControlUntouched(t *testing.T, key string, _ model.ID) {
	t.Helper()
	t.Fatalf("messaging control of %s asked below Engineer", key)
}
