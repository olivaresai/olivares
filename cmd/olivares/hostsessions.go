// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// On a Server image the ledger records each Cockpit session opened and closed on the host (who, from where, when),
// so a Business audit shows who was on the host; the acts done in a session stay in the journal, auditd and Cockpit
// and are not mirrored (owner decision 1). The engine's account cannot read the system journal, so the image's
// root helper olivares-cockpit-sessions reads it (appliance/layer/hostsessions) and answers the engine on its socket,
// which admits the engine's account in olivares.service alone. The engine asks for the events after the last journal
// cursor it recorded: the ledger itself is the position, so a restart resumes after the newest recorded event and a
// replayed entry is recognized by its cursor.
const (
	cockpitSessionsSocket = "/run/olivares-helpers/cockpit-sessions.sock"
	// cockpitSessionAction prefixes the three actions: .opened, .closed and .dropped.
	cockpitSessionAction = "host.cockpit.session."
	cockpitSessionKind   = model.Kind("host.cockpit_session")
	// cockpitSessionInterval is how often the engine asks.
	cockpitSessionInterval = 30 * time.Second
	// cockpitSessionsPerCycle bounds the session records one cycle writes; beyond it a flood is counted in one
	// .dropped record, not written event by event.
	cockpitSessionsPerCycle = 60
	// cockpitPagesPerCycle bounds the helper reads of one cycle.
	cockpitPagesPerCycle = 16
	// maxCockpitAnswer bounds the helper's answer (hostsessions.MaxEvents events).
	maxCockpitAnswer = 512 << 10
	// maxCockpitField bounds a user, a source and a cursor.
	maxCockpitField = 256
)

// cockpitSessionEvent and cockpitSessionPage are hostsessions.Event and hostsessions.Page, the helper's answer.
type cockpitSessionEvent struct {
	Cursor string `json:"cursor"`
	Kind   string `json:"kind"`
	User   string `json:"user"`
	Source string `json:"source,omitempty"`
	Time   string `json:"time"`
}

type cockpitSessionPage struct {
	Events []cockpitSessionEvent `json:"events"`
	Cursor string                `json:"cursor,omitempty"`
	More   bool                  `json:"more"`
}

// readCockpitSessions asks the helper on socket for the events after the cursor after ("" for the journal's start).
func readCockpitSessions(socket string) func(context.Context, string) (cockpitSessionPage, error) {
	return func(ctx context.Context, after string) (cockpitSessionPage, error) {
		ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, "unix", socket)
		if err != nil {
			return cockpitSessionPage{}, err
		}
		defer conn.Close()
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(deadline)
		}
		request, _ := json.Marshal(struct {
			Op    string `json:"op"`
			After string `json:"after,omitempty"`
		}{Op: "read", After: after})
		if _, err := conn.Write(request); err != nil {
			return cockpitSessionPage{}, err
		}
		// The helper reads its document to the end of its input.
		if unix, ok := conn.(*net.UnixConn); ok {
			if err := unix.CloseWrite(); err != nil {
				return cockpitSessionPage{}, err
			}
		}
		data, err := io.ReadAll(io.LimitReader(conn, maxCockpitAnswer+1))
		if err != nil {
			return cockpitSessionPage{}, err
		}
		if len(data) > maxCockpitAnswer {
			return cockpitSessionPage{}, errors.New("the Cockpit sessions helper answered more than the engine reads")
		}
		var answer struct {
			Result   string              `json:"result"`
			Code     string              `json:"code"`
			Sessions *cockpitSessionPage `json:"sessions"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(data), &answer); err != nil {
			return cockpitSessionPage{}, errors.New("the Cockpit sessions helper's answer is not a document")
		}
		if answer.Result != "answered" || answer.Sessions == nil {
			return cockpitSessionPage{}, fmt.Errorf("the Cockpit sessions helper answered %q %q", answer.Result, answer.Code)
		}
		return *answer.Sessions, nil
	}
}

// cockpitSessionLedger writes the helper's events into the system tenant's ledger.
type cockpitSessionLedger struct {
	st   store.Store
	read func(context.Context, string) (cockpitSessionPage, error)
	// perCycle is cockpitSessionsPerCycle; tests lower it.
	perCycle int
	// after is the journal position the next read starts after; seeded once from the ledger.
	after  string
	seeded bool
	// recorded holds the cursors this process wrote, and the seeded one, so a replayed entry is not written twice.
	recorded map[string]bool
}

func newCockpitSessionLedger(st store.Store, read func(context.Context, string) (cockpitSessionPage, error)) *cockpitSessionLedger {
	return &cockpitSessionLedger{st: st, read: read, perCycle: cockpitSessionsPerCycle, recorded: map[string]bool{}}
}

// seed resumes after the newest session record of the ledger, whose target is its journal cursor.
func (l *cockpitSessionLedger) seed(ctx context.Context) error {
	last := ""
	err := l.st.View(ctx, model.SystemTenantID, func(sc store.Scope) error {
		log := sc.Audit()
		if desc, ok := log.(store.FilteredReverseWalker); ok {
			head, nonEmpty, err := log.Head(ctx)
			if err != nil || !nonEmpty {
				return err
			}
			stop := errors.New("found")
			err = desc.WalkFilteredDesc(ctx, head.Seq, store.AuditFilter{ActionPrefix: cockpitSessionAction}, func(e model.AuditEvent) error {
				last = e.TargetID.String()
				return stop
			})
			if errors.Is(err, stop) {
				return nil
			}
			return err
		}
		return log.Walk(ctx, 1, func(e model.AuditEvent) error {
			if strings.HasPrefix(e.Action, cockpitSessionAction) {
				last = e.TargetID.String()
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	l.after, l.seeded = last, true
	if last != "" {
		l.recorded[last] = true
	}
	return nil
}

// cycle reads what the journal holds after the last position, writes one record per new event up to perCycle, and
// one .dropped record counting the rest. It stops at the first failure, keeping the position of the last record it
// wrote, so the next cycle reads the rest again.
func (l *cockpitSessionLedger) cycle(ctx context.Context) error {
	if !l.seeded {
		if err := l.seed(ctx); err != nil {
			return fmt.Errorf("find the last recorded Cockpit session: %w", err)
		}
	}
	written, dropped, scanned := 0, 0, ""
	var readErr error
	for range cockpitPagesPerCycle {
		position := l.after
		if dropped > 0 {
			position = scanned
		}
		page, err := l.read(ctx, position)
		if err != nil {
			readErr = err
			break
		}
		for _, event := range page.Events {
			if !validCockpitEvent(event) || l.recorded[event.Cursor] {
				continue
			}
			if written >= l.perCycle {
				dropped++
				continue
			}
			if err := l.append(ctx, cockpitSessionAction+event.Kind, event.Cursor, map[string]any{
				"user": event.User, "source": event.Source, "time": event.Time, "cursor": event.Cursor,
			}); err != nil {
				return err
			}
			written++
			l.remember(event.Cursor)
			l.after = event.Cursor
		}
		if validCockpitCursor(page.Cursor) {
			if dropped == 0 {
				l.after = page.Cursor
			} else {
				scanned = page.Cursor
			}
		}
		if !page.More {
			break
		}
	}
	if dropped > 0 && scanned != "" {
		if err := l.append(ctx, cockpitSessionAction+"dropped", scanned, map[string]any{
			"count": dropped, "limit": l.perCycle, "cursor": scanned,
		}); err != nil {
			return err
		}
		l.remember(scanned)
		l.after = scanned
	}
	return readErr
}

func (l *cockpitSessionLedger) append(ctx context.Context, action, cursor string, meta map[string]any) error {
	return l.st.Mutate(ctx, model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: action, TargetKind: cockpitSessionKind, TargetID: model.ID(cursor), Meta: meta,
		})
		if err != nil {
			return err
		}
		if event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		return nil
	})
}

// remember keeps the cursors written, bounded: past the bound only the newest one is kept, which is the one a
// replay starts after.
func (l *cockpitSessionLedger) remember(cursor string) {
	if len(l.recorded) >= 4096 {
		clear(l.recorded)
	}
	l.recorded[cursor] = true
}

func validCockpitEvent(e cockpitSessionEvent) bool {
	return validCockpitCursor(e.Cursor) && (e.Kind == "opened" || e.Kind == "closed") &&
		e.User != "" && len(e.User) <= maxCockpitField && len(e.Source) <= maxCockpitField && len(e.Time) <= maxCockpitField
}

func validCockpitCursor(c string) bool { return c != "" && len(c) <= maxCockpitField }

// startCockpitSessionLedger runs the ledger's cycle every cockpitSessionInterval until ctx ends, on a Server image
// only: elsewhere there is no helper to ask, nothing starts and the channel is nil. The channel closes when the loop
// has returned; the ledger writes the store, so serve waits for it before the store closes (waitServeLoops).
func startCockpitSessionLedger(ctx context.Context, st store.Store, log *slog.Logger) <-chan struct{} {
	if st == nil || !readApplianceImage("/etc/olivares-appliance/image") {
		return nil
	}
	ledger := newCockpitSessionLedger(st, readCockpitSessions(cockpitSessionsSocket))
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(cockpitSessionInterval)
		defer ticker.Stop()
		failing := false
		for {
			if err := ledger.cycle(ctx); err != nil && ctx.Err() == nil {
				// One warning when the reads start failing, one line when they recover.
				if !failing {
					log.Warn("audit: Cockpit sessions are not being recorded; the next tries follow every 30s", "err", err,
						"socket_present", socketPresent(cockpitSessionsSocket))
				}
				failing = true
			} else if failing {
				log.Info("audit: Cockpit sessions are recorded again")
				failing = false
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

func socketPresent(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
