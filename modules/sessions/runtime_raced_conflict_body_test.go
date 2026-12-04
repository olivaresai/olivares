// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestARacedLaunchAnswers409WithTheRowInTheBody covers the VISIBLE half of the decision: what
// the client actually receives.
//
// The `racedFinalizeDTO` witness proves that the error carries the row; this one proves that it
// **goes out on the wire** as 409 + the row. They are two different things and the second is the
// one the operator sees: a well-built error that the HTTP layer renders as `errorBody` would
// have dropped the row without any test in the module noticing.
//
// ⛔ IT IS THE SAME LESSON AS AN EARLIER FIX: there the field traveled in the error and
// `writeWorkError` dropped it, and that witness did not see it because it exercised the path its
// author had in mind. Here the whole path is exercised, down to the body.
func TestARacedLaunchAnswers409WithTheRowInTheBody(t *testing.T) {
	t.Parallel()

	row := runDTO{RunRef: "run_abc123", State: stateStopped, Reason: "exit"}
	rec := httptest.NewRecorder()
	writeRunErr(rec, stayingRequest(), &racedRunErr{dto: row})

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d: a 201 for a run that was not created forces every "+
			"client to inspect the body to find out, and one that does not will take it as good",
			rec.Code, http.StatusConflict)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("the 409 body is not readable JSON: %v — %s", err, rec.Body.String())
	}
	if got := body["run_ref"]; got != "run_abc123" {
		t.Fatalf("the 409 arrived with run_ref=%v: a BARE 409 drops the data the caller "+
			"needs and forces a second round trip, which is exactly what the design avoids", got)
	}
	if got := body["state"]; got != string(stateStopped) {
		t.Fatalf("the 409 arrived with state=%v, want %q: the body has to be the REAL state "+
			"of the row, not an error message", got, stateStopped)
	}
	if _, isError := body["error"]; isError {
		t.Fatal("the body came out as `errorBody`: the row was dropped in the HTTP layer " +
			"and the 409 again forces a second round trip")
	}
}

// TestAnOrdinaryRunErrorStillRendersAsAnErrorBody is the INVERSE CONTROL.
//
// Without it, "the 409 carries the row" and "EVERY error carries a row" look the same. An
// ordinary runErr (404, 502) must keep coming out as `errorBody`: there is no row to give and
// fabricating one would be worse than the message.
func TestAnOrdinaryRunErrorStillRendersAsAnErrorBody(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	writeRunErr(rec, stayingRequest(), notFoundErr())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unreadable body: %v", err)
	}
	if _, has := body["error"]; !has {
		t.Fatalf("a 404 came out without `error`: %s — the 409 with a row is the EXCEPTION, "+
			"not the new rule", rec.Body.String())
	}
}

// TestTheRacedErrorSurvivesBeingJoined covers the case the failure path actually produces.
//
// When teardown also fails, `racedFinalizeDTO` returns `errors.Join(raced, teardownErr)`.
// If the renderer looked at the concrete type instead of using `errors.As`, that case would lose
// the row exactly when the most context is needed.
func TestTheRacedErrorSurvivesBeingJoined(t *testing.T) {
	t.Parallel()
	row := runDTO{RunRef: "run_join", State: stateStopped}
	err := errors.Join(&racedRunErr{dto: row}, errors.New("teardown also failed"))
	rec := httptest.NewRecorder()
	writeRunErr(rec, stayingRequest(), err)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d with the JOINED error, want 409: the renderer has to use "+
			"errors.As and not the concrete type", rec.Code)
	}
}
