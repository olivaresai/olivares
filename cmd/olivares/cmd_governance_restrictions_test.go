// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

const restrictionInForce = `{"restriction":"folders","edition":"engineer","edition_in_force":false,"in_force":true,"lifted":false,
"opens":[{"kind":"folder","ref":"res-accounting","name":"accounting","people":[{"user_id":"u-nora","email":"nora@example.com","access":"work"}]}]}`

// TestRestrictionsShowSaysWhatIsInForceAndTheTwoWaysOut: the administrator reads the stored
// restriction, what a lift would open and to whom, and both ways out.
func TestRestrictionsShowSaysWhatIsInForceAndTheTwoWaysOut(t *testing.T) {
	spy := newObserveSpy(t, http.StatusOK, restrictionInForce)
	out, _, err := execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "show", "folders", "-o", "text")...)
	if err != nil {
		t.Fatalf("restrictions show: %v", err)
	}
	if got := spy.last(t); got.method != http.MethodGet || got.path != "/v1/m/sessions/restrictions/folders" {
		t.Fatalf("show reached %s %s", got.method, got.path)
	}
	for _, want := range []string{"Olivares AI Engineer", "install its license, or lift it", "accounting (res-accounting)", "nora@example.com"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show does not say %q:\n%s", want, out)
		}
	}
}

// TestRestrictionsLiftShowsWhatOpensAndRunsOnlyWithYes: without --yes the lift prints what it
// opens and to whom and changes nothing; with it, the POST carries the confirmation.
func TestRestrictionsLiftShowsWhatOpensAndRunsOnlyWithYes(t *testing.T) {
	spy := newObserveSpy(t, http.StatusOK, restrictionInForce)
	_, errOut, err := execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "lift", "folders")...)
	if exitcode.From(err) != exitcode.Usage {
		t.Fatalf("lift without --yes = %v; want the usage exit", err)
	}
	if spy.count() != 1 || spy.last(t).method != http.MethodGet {
		t.Fatalf("lift without --yes sent %d requests, the last %s; want the preview read alone", spy.count(), spy.last(t).method)
	}
	if !strings.Contains(errOut, "nora@example.com") || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("lift without --yes did not say what opens and how to confirm:\n%s\n%v", errOut, err)
	}

	if _, _, err := execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "lift", "folders", "--yes")...); err != nil {
		t.Fatalf("lift --yes: %v", err)
	}
	got := spy.last(t)
	if got.method != http.MethodPost || got.path != "/v1/m/sessions/restrictions/folders/lift" {
		t.Fatalf("lift reached %s %s", got.method, got.path)
	}
	if strings.TrimSpace(strings.ReplaceAll(got.body, " ", "")) != `{"confirm":true}` {
		t.Fatalf("lift body = %s; want the confirmation", got.body)
	}
}

// TestRestrictionsLiftRefusesAnUnknownRestrictionBeforeTheRequest: a typo reaches no route.
func TestRestrictionsLiftRefusesAnUnknownRestrictionBeforeTheRequest(t *testing.T) {
	spy := newObserveSpy(t, http.StatusOK, restrictionInForce)
	_, _, err := execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "lift", "budgets", "--yes")...)
	if exitcode.From(err) != exitcode.Usage {
		t.Fatalf("lift budgets = %v; want the usage exit", err)
	}
	if spy.count() != 0 {
		t.Fatalf("an unknown restriction sent %d requests", spy.count())
	}
}

const restrictionsListed = `{"restrictions":[` + restrictionInForce + `,
{"restriction":"tool-pins","edition":"business","edition_in_force":false,"in_force":true,"lifted":false,"opens":[],"scope":"organization",
"stored":[{"kind":"tool_pin","ref":"github/create_issue","name":"fp-1"}],
"refusal":"This tool's definition no longer matches the definition this organization pinned, and this build cannot review or re-pin it. Install Olivares AI Business, or an administrator lifts the stored tool pins (olivares governance restrictions lift tool-pins --yes)."}]}`

// TestRestrictionsShowListsEveryRestrictionInOneRead: without a name, show reads the list the
// administrator lifts, folders, providers and stored controls; a stored control says what is
// stored and the refusal it answers, and JSON stays an array of views.
func TestRestrictionsShowListsEveryRestrictionInOneRead(t *testing.T) {
	spy := newObserveSpy(t, http.StatusOK, restrictionsListed)
	out, _, err := execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "show", "-o", "text")...)
	if err != nil {
		t.Fatalf("restrictions show: %v", err)
	}
	if spy.count() != 1 || spy.last(t).path != "/v1/m/sessions/restrictions" {
		t.Fatalf("show sent %d requests, the last to %s; want one read of the list", spy.count(), spy.last(t).path)
	}
	for _, want := range []string{"accounting (res-accounting)", "tool-pins: in force (organization)", "cannot review or re-pin it", "tool_pin github/create_issue (fp-1)", "lift tool-pins"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show does not say %q:\n%s", want, out)
		}
	}
	js, _, err := execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "show", "-o", "json")...)
	if err != nil {
		t.Fatalf("restrictions show -o json: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(js), "[") || !strings.Contains(js, `"tool-pins"`) {
		t.Fatalf("show -o json is not the array of views:\n%s", js)
	}
}

// TestRestrictionsLiftAlwaysPrintsThePreviewFirst: a confirmed lift prints what it opens, read
// right before, and then posts the confirmation; a stored control is lifted by its name.
func TestRestrictionsLiftAlwaysPrintsThePreviewFirst(t *testing.T) {
	const pins = `{"restriction":"tool-pins","edition":"business","edition_in_force":false,"in_force":true,"lifted":false,"opens":[],"scope":"organization","stored":[{"kind":"tool_pin","ref":"github/create_issue"}],"refusal":"refused"}`
	spy := newObserveSpy(t, http.StatusOK, pins)
	_, errOut, err := execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "lift", "tool-pins", "--yes")...)
	if err != nil {
		t.Fatalf("lift tool-pins --yes: %v", err)
	}
	if spy.count() != 2 {
		t.Fatalf("lift --yes sent %d requests; want the preview read, then the lift", spy.count())
	}
	if got := spy.last(t); got.method != http.MethodPost || got.path != "/v1/m/sessions/restrictions/tool-pins/lift" {
		t.Fatalf("lift reached %s %s", got.method, got.path)
	}
	if !strings.Contains(errOut, "tool_pin github/create_issue") {
		t.Fatalf("a confirmed lift did not print what is stored first:\n%s", errOut)
	}
	// Without --yes a stored control's lift says what it ends, not that the edition restores it:
	// the login posture's lift clears what is stored.
	_, _, err = execRoot(t, observeArgs(spy.srv.URL, "governance", "restrictions", "lift", "tool-pins")...)
	if exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "ends the refusal") || strings.Contains(err.Error(), "edition restores") {
		t.Fatalf("lift tool-pins without --yes = %v; want the usage exit saying the lift ends the refusal", err)
	}
}
