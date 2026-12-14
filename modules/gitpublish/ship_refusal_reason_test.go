// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
)

// A ship whose commit the folder refuses answers commit_refused (422, as before) with
// the one cause the folder gave: its word in reason, beside the envelope as intent_id is,
// and its words in message.
func TestAShipRefusalSaysItsOneCause(t *testing.T) {
	for _, reason := range []string{gp.CommitRefusedReadOnly, gp.CommitRefusedStillWorking, gp.CommitRefusedNoIdentity, gp.CommitRefusedGit} {
		h, work, _ := shipHarness(t)
		work.err = &gp.CommitRefusal{Reason: reason, Err: fmt.Errorf("%w: the words for %s", gp.ErrLocalInput, reason)}
		ship := handlerFor(t, h.m, http.MethodPost, "/targets/{id}/ships")
		body := map[string]any{"operation_id": "op-" + reason, "session_run": runOne, "message": "m", "title": "t", "base": "main"}
		rec := call(ship, h.user(), http.MethodPost, h.target.ID.String(), body)
		var answer struct {
			Error  struct{ Code, Message string }
			Reason string
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusUnprocessableEntity || answer.Error.Code != "commit_refused" ||
			answer.Reason != reason || answer.Error.Message != "the words for "+reason {
			t.Errorf("%s: %d %s", reason, rec.Code, rec.Body.String())
		}
	}
}
