// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// Each session schedule route publishes the status and the body its handler writes, so the
// console and the clients take the schedule from the contract.
func TestScheduleRoutesPublishWhatTheirHandlersWrite(t *testing.T) {
	schedule := []reflect.Type{reflect.TypeFor[Schedule]()}
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodGet, Pattern: "/schedules", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[listResponse[Schedule]]()}}},
		{Method: http.MethodPost, Pattern: "/schedules", Bodies: map[string][]reflect.Type{"201": schedule}},
		{Method: http.MethodGet, Pattern: "/schedules/{id}", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[scheduleDetailResponse]()}}},
		{Method: http.MethodPatch, Pattern: "/schedules/{id}", Bodies: map[string][]reflect.Type{"200": schedule}},
		{Method: http.MethodDelete, Pattern: "/schedules/{id}", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[scheduleDeletedResponse]()}}},
		{Method: http.MethodPost, Pattern: "/schedules/{id}/pause", Bodies: map[string][]reflect.Type{"200": schedule}},
		{Method: http.MethodPost, Pattern: "/schedules/{id}/resume", Bodies: map[string][]reflect.Type{"200": schedule, "202": schedule}},
		{Method: http.MethodPost, Pattern: "/schedules/{id}/run-now", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[ScheduleRun]()}}},
		{Method: http.MethodGet, Pattern: "/schedules/{id}/runs", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[listResponse[ScheduleRun]]()}}},
		{Method: http.MethodPost, Pattern: "/templates/{id}/instantiate-schedule", Bodies: map[string][]reflect.Type{"201": schedule}},
	})
}

// A request body the contract closes names every field its handler reads: the four limits of a
// schedule were read and not published.
func TestScheduleRequestsPublishEveryFieldTheirHandlersRead(t *testing.T) {
	for _, c := range []struct {
		method, pattern string
		body            reflect.Type
	}{
		{http.MethodPost, "/schedules", reflect.TypeFor[CreateScheduleInput]()},
		{http.MethodPatch, "/schedules/{id}", reflect.TypeFor[UpdateScheduleInput]()},
		{http.MethodPost, "/templates/{id}/instantiate-schedule", reflect.TypeFor[InstantiateScheduleInput]()},
	} {
		declaration, ok := sessionsClosureRequestBodyDeclarationFor(c.method, c.pattern)
		if !ok || declaration.schema == nil {
			t.Errorf("%s %s publishes no request body", c.method, c.pattern)
			continue
		}
		if missing := oastest.UnpublishedKeys(t, declaration.schema, c.body); len(missing) > 0 {
			slices.Sort(missing)
			t.Errorf("%s %s reads %v and does not publish them", c.method, c.pattern, missing)
		}
	}
}
