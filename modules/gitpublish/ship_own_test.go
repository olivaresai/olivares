// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
)

// A ship commits this session's changes only. Its answer names what it committed and,
// apart, what it left uncommitted in the folder and why; another person's session is
// never named, one's own is.
func TestShipAnswerNamesWhatItCommittedAndWhatItLeftOut(t *testing.T) {
	h, work, _ := shipHarness(t)
	work.head.Paths = []string{"a.txt"}
	work.head.LeftOut = []gp.LeftChange{
		{Path: "b.txt", Reason: gp.LeftOtherSession},
		{Path: "c.txt", Reason: gp.LeftOtherSession, SessionRun: "run-mine", SessionName: "Docs pass", Yours: true},
		{Path: "notes.md", Reason: gp.LeftOutsideSession},
	}
	ship := handlerFor(t, h.m, http.MethodPost, "/targets/{id}/ships")
	body := map[string]any{"operation_id": "op-own", "session_run": runOne, "message": "m", "title": "t", "base": "main"}
	rec := call(ship, h.user(), http.MethodPost, h.target.ID.String(), body)
	var answer struct {
		State          string   `json:"state"`
		Committed      bool     `json:"committed"`
		CommittedPaths []string `json:"committed_paths"`
		LeftOut        []struct {
			Path        string  `json:"path"`
			Reason      string  `json:"reason"`
			SessionRun  *string `json:"session_run"`
			SessionName *string `json:"session_name"`
		} `json:"left_out"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || answer.State != "shipped" || !answer.Committed || !slices.Equal(answer.CommittedPaths, []string{"a.txt"}) || len(answer.LeftOut) != 3 {
		t.Fatalf("ship: %d %s", rec.Code, rec.Body.String())
	}
	for _, l := range answer.LeftOut {
		named := l.SessionName != nil || l.SessionRun != nil
		if named != (l.Path == "c.txt") {
			t.Fatalf("%s: a session is named only when it is the shipper's own: %s", l.Path, rec.Body.String())
		}
	}
	if *answer.LeftOut[1].SessionName != "Docs pass" || answer.LeftOut[0].Reason != gp.LeftOtherSession || answer.LeftOut[2].Reason != gp.LeftOutsideSession {
		t.Fatalf("left out = %s", rec.Body.String())
	}
}

// When nothing the session changed is left to commit and the folder holds other changes,
// the ship commits nothing and says why, with no Git error; the branch is not pushed.
func TestShipWithNothingOfThisSessionsSaysSo(t *testing.T) {
	h, work, _ := shipHarness(t)
	h.git.changed = nil
	work.head.Committed = false
	work.head.Paths = []string{}
	work.head.LeftOut = []gp.LeftChange{{Path: "b.txt", Reason: gp.LeftOtherSession}}
	work.head.Truncated = true
	ship := handlerFor(t, h.m, http.MethodPost, "/targets/{id}/ships")
	body := map[string]any{"operation_id": "op-none", "session_run": runOne, "message": "m", "title": "t", "base": "main"}
	rec := call(ship, h.user(), http.MethodPost, h.target.ID.String(), body)
	var answer struct {
		Error   struct{ Code, Message string }
		Reason  string
		LeftOut []struct {
			Path   string `json:"path"`
			Reason string `json:"reason"`
		} `json:"left_out"`
		LeftOutTruncated bool `json:"left_out_truncated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusConflict || answer.Error.Code != "nothing_to_ship" || answer.Reason != "nothing_of_this_session" {
		t.Fatalf("ship: %d %s", rec.Code, rec.Body.String())
	}
	if len(answer.LeftOut) != 1 || answer.LeftOut[0].Path != "b.txt" || answer.LeftOut[0].Reason != gp.LeftOtherSession || !answer.LeftOutTruncated {
		t.Fatalf("409 left_out = %+v (truncated=%v), want b.txt and truncated=true", answer.LeftOut, answer.LeftOutTruncated)
	}
	if h.git.count() != 0 || h.host.creates != 0 {
		t.Fatalf("pushed %d times, opened %d pull requests", h.git.count(), h.host.creates)
	}
	// A clean folder whose commit adds nothing keeps its own answer, with no reason.
	work.head.LeftOut = nil
	work.head.Truncated = false
	body["operation_id"] = "op-clean"
	rec = call(ship, h.user(), http.MethodPost, h.target.ID.String(), body)
	answer.Reason = ""
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusConflict || answer.Error.Code != "nothing_to_ship" || answer.Reason != "" {
		t.Fatalf("clean ship: %d %s", rec.Code, rec.Body.String())
	}
}
