// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// COURSE: «person A cannot read or use B's … session, transcript …», tried from the portal and
// the API; journey 8 gives the Business administrator «who used what: sessions, tools, folders,
// connections and cost». An owner under Business oversight lists a Developer's session, live
// and once it has exited, and reads what it is, and none of its words: not the title cut from
// its first message, not its last message, not its transcript, not its output, and a search
// finds none of them. The Developer reads all of it.
func TestAnOwnerUnderOversightSeesWhoUsedWhatAndNoneOfADevelopersWords(t *testing.T) {
	f := lastMessageFixture(t, messagesTranscript, nil)
	const lastWords = "PostgreSQL needs a separate down migration."
	const transcriptWords = "Here is the plan."
	f.liveRowOfRun(t, f.admin, f.hdr)
	developer := f.h.userToken(f.admin, f.tenant, "developer@acme.test", auth.RoleEditor)
	owner := f.h.userToken(f.admin, f.tenant, "owner@acme.test", auth.RoleOwner)
	launchedBy(t, f.h, f.tenant, developer, f.runRef)
	f.m.rt.SteerOthers = steerOthersLicensed

	titled := f.h.doJSON("POST", "/v1/m/sessions/runs/"+f.runRef+"/title", developer, map[string]any{}, f.hdr)
	title, _ := titled.body["title"].(string)
	if titled.code != http.StatusOK || title == "" {
		t.Fatalf("the Developer's title = %d %s", titled.code, titled.raw)
	}
	words := []string{title, lastWords, transcriptWords, "Plan the migration"}
	noWords := func(t *testing.T, what, raw string) {
		t.Helper()
		for _, w := range words {
			if strings.Contains(raw, w) {
				t.Fatalf("%s carries the Developer's words %q: %s", what, w, raw)
			}
		}
	}

	check := func(t *testing.T, state string) {
		list := f.h.do("GET", "/v1/m/sessions/runs", owner, f.hdr)
		if list.code != http.StatusOK || !strings.Contains(list.raw, f.runRef) {
			t.Fatalf("%s: the owner's list = %d %s, want the session listed", state, list.code, list.raw)
		}
		noWords(t, state+": the owner's list", list.raw)
		one := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef, owner, f.hdr)
		if one.code != http.StatusOK || one.body["run_ref"] != f.runRef {
			t.Fatalf("%s: the owner's read of the session = %d %s, want its metadata", state, one.code, one.raw)
		}
		noWords(t, state+": the owner's read of the session", one.raw)
		// The conversation surfaces it would refuse are not offered to the owner either: the
		// run says it is not read, in the list and in the read of it (showContent).
		if one.body["reads_conversation"] != false || one.body["reads_agent_transcripts"] != false {
			t.Fatalf("%s: the owner's read offers the Developer's conversation: %s", state, one.raw)
		}
		items, _ := list.body["items"].([]any)
		for _, item := range items {
			if row, _ := item.(map[string]any); row["run_ref"] == f.runRef && row["reads_conversation"] != false {
				t.Fatalf("%s: the owner's list offers the Developer's conversation: %v", state, row)
			}
		}
		for _, path := range []string{"/messages?text=1&role=all", "/messages", "/events", "/activity", "/queue", "/checkpoints", "/outputs", "/changes"} {
			r := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef+path, owner, f.hdr)
			if r.code != http.StatusNotFound {
				t.Fatalf("%s: the owner's GET %s = %d %s, want 404", state, path, r.code, r.raw)
			}
			noWords(t, state+": the owner's GET "+path, r.raw)
		}
		for _, q := range []string{"plan", "postgresql"} {
			r := f.h.do("GET", "/v1/search?q="+q, owner, f.hdr)
			if strings.Contains(r.raw, f.runRef) {
				t.Fatalf("%s: the owner's search for %q found the Developer's session by its words: %s", state, q, r.raw)
			}
		}
		mine := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef, developer, f.hdr)
		if mine.code != http.StatusOK || mine.body["title"] != title || mine.body["reads_conversation"] != true {
			t.Fatalf("%s: the Developer's own read = %d %s, want the title", state, mine.code, mine.raw)
		}
		said := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef+"/messages?text=1&role=all", developer, f.hdr)
		if said.code != http.StatusOK || !strings.Contains(said.raw, transcriptWords) {
			t.Fatalf("%s: the Developer's own transcript = %d %s", state, said.code, said.raw)
		}
	}

	live := f.h.do("GET", "/v1/m/sessions/live", owner, f.hdr)
	if live.code != http.StatusOK || !strings.Contains(live.raw, f.runRef) {
		t.Fatalf("the owner's live list = %d %s, want the live session listed", live.code, live.raw)
	}
	noWords(t, "the owner's live list", live.raw)
	if !strings.Contains(live.raw, `"last_message_withheld":true`) {
		t.Fatalf("the owner's live list does not say the last message is withheld: %s", live.raw)
	}
	check(t, "live")

	if r := f.h.do("POST", "/v1/m/sessions/runs/"+f.runRef+"/stop", developer, f.hdr); r.code >= 300 {
		t.Fatalf("the Developer's stop = %d %s", r.code, r.raw)
	}
	waitFor(t, "the session to exit", func() bool {
		d, _ := f.m.getRun(context.Background(), f.tenant, f.runRef)
		return d.State != stateRunning
	})
	check(t, "exited")
}
