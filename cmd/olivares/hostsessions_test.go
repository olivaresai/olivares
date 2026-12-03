// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func journalCursor(seq int) string {
	return fmt.Sprintf("s=0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e;i=%x;b=9f8e7d6c5b4a39281706f5e4d3c2b1a0;m=1a2b3c;t=63f1a2b3c4d5e;x=5e4d3c2b1a09f8e7", seq)
}

func cockpitEvent(seq int, kind string) cockpitSessionEvent {
	return cockpitSessionEvent{Cursor: journalCursor(seq), Kind: kind, User: "admin", Source: "192.0.2.10", Time: "2026-11-14T09:25:45Z"}
}

// fakeCockpitHelper answers each read with the next page and records the position each read asked after.
type fakeCockpitHelper struct {
	pages []cockpitSessionPage
	asked []string
	err   error
}

func (f *fakeCockpitHelper) read(_ context.Context, after string) (cockpitSessionPage, error) {
	f.asked = append(f.asked, after)
	if f.err != nil {
		return cockpitSessionPage{}, f.err
	}
	if len(f.pages) == 0 {
		return cockpitSessionPage{Events: []cockpitSessionEvent{}}, nil
	}
	page := f.pages[0]
	f.pages = f.pages[1:]
	return page, nil
}

// cockpitRecords returns the system tenant's session records, in ledger order, as action and target.
func cockpitRecords(t *testing.T, st store.Store) []string {
	t.Helper()
	var out []string
	if err := st.View(t.Context(), model.SystemTenantID, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 1, func(e model.AuditEvent) error {
			if strings.HasPrefix(e.Action, cockpitSessionAction) {
				out = append(out, e.Action+" "+e.TargetID.String())
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCockpitSessionLedger_WritesExactlyOneRecordPerEventAndIgnoresReplaysByCursor(t *testing.T) {
	st := newHarness(t).st
	page := cockpitSessionPage{Events: []cockpitSessionEvent{cockpitEvent(1, "opened"), cockpitEvent(2, "closed")}, Cursor: journalCursor(5)}
	helper := &fakeCockpitHelper{pages: []cockpitSessionPage{page, page}}
	ledger := newCockpitSessionLedger(st, helper.read)
	for range 2 {
		if err := ledger.cycle(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"host.cockpit.session.opened " + journalCursor(1), "host.cockpit.session.closed " + journalCursor(2)}
	if got := cockpitRecords(t, st); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the ledger holds %q, want exactly %q", got, want)
	}
	// The first read starts at the journal's start; the next one after the last entry the helper read.
	if len(helper.asked) != 2 || helper.asked[0] != "" || helper.asked[1] != journalCursor(5) {
		t.Fatalf("the reads asked after %q", helper.asked)
	}
}

func TestCockpitSessionLedger_ARestartResumesAfterTheNewestRecordAndWritesNoReplay(t *testing.T) {
	st := newHarness(t).st
	first := &fakeCockpitHelper{pages: []cockpitSessionPage{{Events: []cockpitSessionEvent{cockpitEvent(1, "opened"), cockpitEvent(2, "closed")}, Cursor: journalCursor(9)}}}
	if err := newCockpitSessionLedger(st, first.read).cycle(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The restarted engine knows only its ledger: it asks after the newest recorded cursor, and an entry the journal
	// gives again is not written again.
	again := &fakeCockpitHelper{pages: []cockpitSessionPage{{Events: []cockpitSessionEvent{cockpitEvent(2, "closed"), cockpitEvent(10, "opened")}, Cursor: journalCursor(10)}}}
	if err := newCockpitSessionLedger(st, again.read).cycle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(again.asked) == 0 || again.asked[0] != journalCursor(2) {
		t.Fatalf("the restarted engine asked after %q, want the newest recorded cursor %q", again.asked, journalCursor(2))
	}
	if got := cockpitRecords(t, st); len(got) != 3 || got[2] != "host.cockpit.session.opened "+journalCursor(10) {
		t.Fatalf("the ledger holds %q, want the two first records and the new open once", got)
	}
}

func TestCockpitSessionLedger_AFloodIsCountedInOneDroppedRecord(t *testing.T) {
	st := newHarness(t).st
	var events []cockpitSessionEvent
	for i := 1; i <= 10; i++ {
		events = append(events, cockpitEvent(i, "opened"))
	}
	helper := &fakeCockpitHelper{pages: []cockpitSessionPage{
		{Events: events[:6], Cursor: journalCursor(6), More: true},
		{Events: events[6:], Cursor: journalCursor(12)},
	}}
	ledger := newCockpitSessionLedger(st, helper.read)
	ledger.perCycle = 3
	if err := ledger.cycle(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := cockpitRecords(t, st)
	want := []string{"host.cockpit.session.opened " + journalCursor(1), "host.cockpit.session.opened " + journalCursor(2),
		"host.cockpit.session.opened " + journalCursor(3), "host.cockpit.session.dropped " + journalCursor(12)}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the ledger holds %q, want %q", got, want)
	}
	// The second page is read after the first page's end, and the next cycle after the last entry the flood read.
	if len(helper.asked) != 2 || helper.asked[1] != journalCursor(6) || ledger.after != journalCursor(12) {
		t.Fatalf("asked after %q, next after %q", helper.asked, ledger.after)
	}
	// A restart resumes after the dropped record's cursor: the dropped events are not written later.
	restarted := &fakeCockpitHelper{}
	if err := newCockpitSessionLedger(st, restarted.read).cycle(t.Context()); err != nil || restarted.asked[0] != journalCursor(12) {
		t.Fatalf("the restart asked after %q (%v), want %q", restarted.asked, err, journalCursor(12))
	}
}

func TestCockpitSessionLedger_WritesNothingForAFailedReadOrAMalformedEvent(t *testing.T) {
	st := newHarness(t).st
	failing := &fakeCockpitHelper{err: errors.New("dial unix: no such file")}
	if err := newCockpitSessionLedger(st, failing.read).cycle(t.Context()); err == nil {
		t.Fatal("a failed read was not reported")
	}
	bad := cockpitEvent(1, "opened")
	bad.Kind = "acted"
	noUser := cockpitEvent(2, "opened")
	noUser.User = ""
	odd := &fakeCockpitHelper{pages: []cockpitSessionPage{{Events: []cockpitSessionEvent{bad, noUser}, Cursor: journalCursor(2)}}}
	if err := newCockpitSessionLedger(st, odd.read).cycle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := cockpitRecords(t, st); len(got) != 0 {
		t.Fatalf("the ledger holds %q, want nothing", got)
	}
}

func TestReadCockpitSessions_SendsOneReadDocumentAndTakesOnlyAnAnswer(t *testing.T) {
	dir, err := os.MkdirTemp("", "ck")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	answers := []string{
		`{"result":"answered","sessions":{"events":[{"cursor":"` + journalCursor(3) + `","kind":"opened","user":"admin","source":"192.0.2.10","time":"2026-11-14T09:25:45Z"}],"cursor":"` + journalCursor(4) + `","more":false}}`,
		`{"result":"refused","code":"not_admitted","detail":"this invoker is not admitted for this subcommand"}`,
	}
	documents := make(chan string, len(answers))
	go func() {
		for _, answer := range answers {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// The helper reads its whole input before it answers (helperschema.Decode).
			doc, _ := io.ReadAll(bufio.NewReader(conn))
			documents <- string(doc)
			_, _ = conn.Write([]byte(answer + "\n"))
			_ = conn.Close()
		}
	}()
	read := readCockpitSessions(socket)
	page, err := read(t.Context(), journalCursor(2))
	if err != nil || len(page.Events) != 1 || page.Events[0].User != "admin" || page.Cursor != journalCursor(4) {
		t.Fatalf("read = %+v, %v", page, err)
	}
	var doc map[string]string
	if err := json.Unmarshal([]byte(<-documents), &doc); err != nil || len(doc) != 2 || doc["op"] != "read" || doc["after"] != journalCursor(2) {
		t.Fatalf("the engine sent %v (%v), want {op: read, after: <cursor>}", doc, err)
	}
	if _, err := read(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "not_admitted") {
		t.Fatalf("a refusal was read as %v", err)
	}
	if second := <-documents; second != `{"op":"read"}` {
		t.Fatalf("a read from the journal's start sent %s", second)
	}
}

func TestStartCockpitSessionLedger_StartsNothingOffAServerImage(t *testing.T) {
	saved := readApplianceImage
	t.Cleanup(func() { readApplianceImage = saved })
	asked := ""
	readApplianceImage = func(path string) bool { asked = path; return false }
	startCockpitSessionLedger(t.Context(), newHarness(t).st, nil)
	if asked != "/etc/olivares-appliance/image" {
		t.Fatalf("the image marker read was %q", asked)
	}
}
