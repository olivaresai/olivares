// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// A run says whether the engine can read its conversation (reads_conversation), so the console
// asks the engine and does not keep a list of tool names. The answer is the engine's own reader
// registry (conversationReaders): the same table the activity, messages and title reads use.

// The field is on every run read, true and false alike, so a client can tell "this engine cannot
// read it" from "this engine is older and does not say".
func TestRunPublishesWhetherItsConversationIsRead(t *testing.T) {
	f := messagesFixture(t, titleTranscript)
	read := func() map[string]any {
		t.Helper()
		r := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef, f.admin, f.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("read the run = %d %s", r.code, r.raw)
		}
		return r.body
	}
	for driver, want := range map[string]bool{
		"claude": true, "codex": true, "antigravity": true,
		"opencode": false, "grok": false, "gemini-cli": false,
	} {
		setRunColumn(t, f, colRunProfileDriver, driver)
		got, present := read()["reads_conversation"].(bool)
		if !present || got != want {
			t.Errorf("driver %q: reads_conversation = %v (present %v), want %v", driver, got, present, want)
		}
	}

	// A legacy run names no profile and no driver: it is refused as having no proven home, so it
	// is not one whose conversation is read.
	seedRunRows(t, f.h.st, f.tenant, stateRunning, "run-legacy")
	legacy := f.h.do("GET", "/v1/m/sessions/runs/run-legacy", f.admin, f.hdr)
	if got, present := legacy.body["reads_conversation"].(bool); legacy.code != http.StatusOK || !present || got {
		t.Fatalf("a legacy run = %d %s, want reads_conversation false", legacy.code, legacy.raw)
	}

	// The run list carries it too: the console reads sessions from the list.
	list := f.h.do("GET", "/v1/m/sessions/runs", f.admin, f.hdr)
	if list.code != http.StatusOK {
		t.Fatalf("list the runs = %d %s", list.code, list.raw)
	}
	items, _ := list.body["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("the run list is empty: %s", list.raw)
	}
	for _, item := range items {
		row, _ := item.(map[string]any)
		if _, present := row["reads_conversation"].(bool); !present {
			t.Errorf("a listed run lacks reads_conversation: %v", row)
		}
	}
}

// declareDriver makes the fixture's run one launched under a profile of the given tool: the
// run's snapshot and the profile it names both say the driver, and the homes are the ones the
// profile registered. A read of the conversation proves the snapshot against the profile
// (provenSourceHome), so a run whose driver alone is changed is refused as an unproven home
// before the reader registry is asked.
func declareDriver(t *testing.T, f *moveFixture, driver string) {
	t.Helper()
	setRunColumn(t, f, colRunProfileDriver, driver)
	ctx := context.Background()
	if err := f.m.Data.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rec, err := findProfileRec(ctx, sc, f.a)
		if err != nil {
			return err
		}
		rec[colPPDriver] = driver
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// A driver the engine learns to read is one row of the registry. Nothing else has to change for
// the run to say so and for the engine to answer the surfaces that depend on it: a driver that is
// not in the registry is refused and says it cannot be read, the same driver once added is read.
func TestADriverAddedToTheReaderRegistryIsPublishedAndRead(t *testing.T) {
	f := messagesFixture(t, titleTranscript)
	declareDriver(t, f, "acme")
	runPath := "/v1/m/sessions/runs/" + f.runRef
	reads := func() bool {
		t.Helper()
		r := f.h.do("GET", runPath, f.admin, f.hdr)
		got, present := r.body["reads_conversation"].(bool)
		if r.code != http.StatusOK || !present {
			t.Fatalf("read the run = %d %s", r.code, r.raw)
		}
		return got
	}

	if reads() {
		t.Fatal("a driver the registry does not hold is published as read")
	}
	if r := f.h.doJSON("POST", runPath+"/title", f.admin, map[string]any{}, f.hdr); r.code != http.StatusUnprocessableEntity {
		t.Fatalf("title for a driver that is not read = %d %s, want 422", r.code, r.raw)
	}
	if _, r := f.messages(t, ""); r.code != http.StatusUnprocessableEntity {
		t.Fatalf("messages for a driver that is not read = %d %s, want 422", r.code, r.raw)
	}

	conversationReaders["acme"] = conversationReader{open: (*Module).openClaudeTranscript}
	t.Cleanup(func() { delete(conversationReaders, "acme") })

	if !reads() {
		t.Fatal("a driver added to the registry is not published as read")
	}
	if r := f.h.doJSON("POST", runPath+"/title", f.admin, map[string]any{}, f.hdr); r.code != http.StatusOK || r.body["title"] == nil {
		t.Fatalf("title for a driver that is read = %d %s, want 200 with a title", r.code, r.raw)
	}
	if got, r := f.messages(t, ""); r.code != http.StatusOK || len(got.Items) == 0 {
		t.Fatalf("messages for a driver that is read = %d %s", r.code, r.raw)
	}
	// Reading the subagents' transcripts is a separate ability the row did not claim.
	if r := f.h.doJSON("GET", runPath+"/activity/agents/a1", f.admin, nil, f.hdr); r.code != http.StatusUnprocessableEntity {
		t.Fatalf("a subagent transcript of a driver that does not read them = %d %s, want 422", r.code, r.raw)
	}
}

// A run also says whether the engine reads the transcripts of the subagents its tool spawns
// (reads_agent_transcripts), from the same registry (conversationReader.agentTranscripts), so the
// console opens a subagent row only where the engine would answer it. It is sent true or false on
// every run, as reads_conversation is, and a tool that is not read at all cannot have it.
func TestRunPublishesWhetherItsSubagentTranscriptsAreRead(t *testing.T) {
	f := messagesFixture(t, titleTranscript)
	read := func(path string) map[string]any {
		t.Helper()
		r := f.h.do("GET", path, f.admin, f.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("read %s = %d %s", path, r.code, r.raw)
		}
		return r.body
	}
	for driver, want := range map[string]bool{
		"claude": true, "codex": false, "opencode": false, "grok": false,
	} {
		setRunColumn(t, f, colRunProfileDriver, driver)
		got, present := read("/v1/m/sessions/runs/" + f.runRef)["reads_agent_transcripts"].(bool)
		if !present || got != want {
			t.Errorf("driver %q: reads_agent_transcripts = %v (present %v), want %v", driver, got, present, want)
		}
	}
	seedRunRows(t, f.h.st, f.tenant, stateRunning, "run-legacy")
	if got, present := read("/v1/m/sessions/runs/run-legacy")["reads_agent_transcripts"].(bool); !present || got {
		t.Errorf("a legacy run: reads_agent_transcripts = %v (present %v), want false", got, present)
	}
}

// A driver added to the registry says what it reads: a reader that keeps subagent transcripts is
// published as such and its subagent read is answered, one that does not is published false and
// that read is refused, whatever the driver is called.
func TestADriverAddedToTheReaderRegistryPublishesItsSubagentAbility(t *testing.T) {
	f := messagesFixture(t, titleTranscript)
	runPath := "/v1/m/sessions/runs/" + f.runRef
	setRunColumn(t, f, colRunProfileDriver, "acme")
	agents := func() bool {
		t.Helper()
		r := f.h.do("GET", runPath, f.admin, f.hdr)
		got, present := r.body["reads_agent_transcripts"].(bool)
		if r.code != http.StatusOK || !present {
			t.Fatalf("read the run = %d %s", r.code, r.raw)
		}
		return got
	}
	t.Cleanup(func() { delete(conversationReaders, "acme") })

	conversationReaders["acme"] = conversationReader{open: (*Module).openClaudeTranscript}
	if agents() {
		t.Fatal("a reader that keeps no subagent transcripts is published as reading them")
	}
	conversationReaders["acme"] = conversationReader{open: (*Module).openClaudeTranscript, agentTranscripts: true}
	if !agents() {
		t.Fatal("a reader that keeps subagent transcripts is not published as reading them")
	}
	delete(conversationReaders, "acme")
	if agents() {
		t.Fatal("a driver the registry does not hold is published as reading subagent transcripts")
	}
}
