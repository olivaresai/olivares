// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A launch refused because the host cannot give the session its confinement names that cause:
// the refusal's text is fixed and holds nothing of the launch, so the console shows it. Any
// other runner error stays hidden behind the fixed sentence, since it may carry the launch's
// bearers.
func TestALaunchRefusedForAHostLimitNamesItsCause(t *testing.T) {
	limit := &confine.HostLimitError{Msg: "this host's Landlock (ABI 2) cannot keep the session's read-only paths (its skills, a read-only folder) from truncation"}
	refusal := launchFailedErr("tool process launch", fmt.Errorf("confine: %w", limit))
	if refusal.status != http.StatusBadGateway || refusal.msg != "tool process launch refused: "+limit.Msg {
		t.Fatalf("a host-limit refusal = %d %q, want 502 naming the cause", refusal.status, refusal.msg)
	}
	hidden := launchFailedErr("tool process launch", errors.New("exec: token=secret-bearer-value"))
	if strings.Contains(hidden.msg, "secret-bearer-value") || !strings.Contains(hidden.msg, "launch failed") {
		t.Fatalf("a runner error = %q, want the fixed sentence", hidden.msg)
	}
}

// launchLines keeps the reason of each «session launch failed» line the module writes.
type launchLines struct {
	mu      sync.Mutex
	reasons []string
}

func (l *launchLines) Enabled(context.Context, slog.Level) bool { return true }
func (l *launchLines) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *launchLines) WithGroup(string) slog.Handler            { return l }
func (l *launchLines) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "session launch failed" {
		return nil
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "reason" {
			l.mu.Lock()
			l.reasons = append(l.reasons, a.Value.String())
			l.mu.Unlock()
		}
		return true
	})
	return nil
}

func (l *launchLines) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.reasons...)
}

// The journal line of that launch says the same: an operator reading the journal sees why the
// session did not start (the host's Landlock and what it lacks), not «launch failed». The line
// of a runner error keeps the fixed sentence.
func TestTheJournalLineOfALaunchRefusedForAHostLimitNamesItsCause(t *testing.T) {
	limit := &confine.HostLimitError{Msg: "this host's Landlock (ABI 2) cannot keep the session's read-only paths (its skills, a read-only folder) from truncation, which needs ABI 3 (Linux 6.2), and it gives a session no user and mount namespace to bind them read-only; olivares doctor names the step; the session was not started"}
	for name, c := range map[string]struct {
		lerr error
		want string
	}{
		"host limit":   {fmt.Errorf("confine: %w", limit), "tool process launch refused: " + limit.Msg},
		"runner error": {errors.New("fork/exec /srv/secret-token-path: exec format error"), "launch failed; the session was not started"},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, tenant, _ := newRuntimeHarness(t, WithRunner(&fakeRunner{launchErr: c.lerr}), WithCredentialSource(staticCred()))
			lines := new(launchLines)
			m.log = slog.New(lines)
			if _, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:operator", ActorKind: model.ActorUser}); err == nil {
				t.Fatal("a refused launch started a session")
			}
			deadline := time.Now().Add(5 * time.Second)
			for len(lines.take()) == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			got := lines.take()
			if len(got) != 1 || !strings.Contains(got[0], c.want) || strings.Contains(got[0], "secret-token") {
				t.Fatalf("journal lines = %q, want one saying %q", got, c.want)
			}
		})
	}
}
