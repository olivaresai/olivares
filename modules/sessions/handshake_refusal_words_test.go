// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// R5 (round 4): the texts of the person a launch carries that its tool can repeat in a refused
// start reach the log line masked, through the real launch and the real test peers: the
// session's title, which an OpenCode peer repeats in its answer to session/new, and on a
// resume the person's messages of the stored conversation, which a Codex peer repeats in its
// answer to thread/resume. Before, only the message the launch had sent was masked, and a
// launch sends none before its handshake: both reached the line whole.
// plainProcRunner launches the real test-binary JSON-RPC peer without a Linux network
// namespace or confinement wrapper, so this test runs on PostgreSQL inside containers that
// block unprivileged user namespaces while still exercising the real OpenCode and Codex peers.
type plainProcRunner struct{ Runner }

func (r plainProcRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	spec.NetworkPolicy = nil
	spec.Confinement = nil
	spec.ConfinementRequired = false
	return r.Runner.Launch(ctx, spec)
}

func TestARefusedStartsLineHoldsNoneOfThePersonsTexts(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Run("the title, at session/new", func(t *testing.T) {
			m, _, tenant, prof := openCodeHarness(t, AuthSourceAccountHome, WithRunner(plainProcRunner{NewProcRunner()}))
			const title = "Quarterly revenue reconciliation for the Lisbon office"
			setOpenCodeFixture(t, prof, openCodeFixture{NewSessionError: "session/new failed: cannot index session '" + title + "': database is locked"})
			var buf lockedBuffer
			m.log = slog.New(slog.NewTextHandler(&buf, nil))
			_, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
				Transport: TransportStreamJSON, Isolation: IsolationNative, Name: title,
				Actor: "user:u1", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref, EnvAllow: []string{"FIXTURE_MARKER"},
			})
			if err == nil {
				t.Fatal("the peer refused session/new, and the launch reported success")
			}
			wantMaskedLine(t, buf.String(), "revenue reconciliation for the Lisbon", "database is locked")
		})
		t.Run("the stored conversation, at thread/resume", func(t *testing.T) {
			m, _, tenant, prof := codexHarness(t, AuthSourceAccountHome, WithRunner(plainProcRunner{NewProcRunner()}))
			const thread = "thread-words"
			setCodexFixture(t, prof, codexFixture{ThreadID: thread, Account: "apikey"})
			ctx := context.Background()
			dto, err := codexLaunch(t, m, tenant, prof)
			if err != nil {
				t.Fatalf("createRun: %v", err)
			}
			if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", model.ActorUser); err != nil {
				t.Fatalf("stopRun: %v", err)
			}
			const said = "Move the payroll export of the Porto team to the new bucket tonight"
			writeFile(t, filepath.Join(prof.ConfigHome, "sessions", "2026", "12", "11", "rollout-2026-12-11T09-00-00-"+thread+".jsonl"),
				`{"timestamp":"2026-12-11T09:00:00Z","type":"session_meta","payload":{"id":"`+thread+`","source":"cli"}}`+"\n"+
					`{"timestamp":"2026-12-11T09:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"`+said+`"}]}}`+"\n")
			setCodexFixture(t, prof, codexFixture{Account: "apikey", FailResume: true,
				FailResumeMessage: "failed to resume thread: rollout item 1 could not be replayed: user message \"" + said + "\" exceeds the context window"})
			var buf lockedBuffer
			m.log = slog.New(slog.NewTextHandler(&buf, nil))
			if _, err := m.resumeRun(ctx, tenant, dto.RunRef, "user:u1", model.ActorUser, ""); err == nil {
				t.Fatal("the peer refused thread/resume, and the resume reported success")
			}
			wantMaskedLine(t, buf.String(), "payroll export of the Porto team", "exceeds the context window")
		})
	})
}

// wantMaskedLine is that the refused start's line in log holds the tool's own words kept and
// none of absent, masked.
func wantMaskedLine(t *testing.T, log, absent, kept string) {
	t.Helper()
	var line string
	for _, l := range strings.Split(log, "\n") {
		if strings.Contains(l, "the tool refused the session's start") {
			line = l
		}
	}
	switch {
	case line == "":
		t.Fatalf("no refused start's line in the log:\n%s", log)
	case strings.Contains(line, absent):
		t.Errorf("the refused start's line holds the person's words %q: %s", absent, line)
	case !strings.Contains(line, sentMessageMark) || !strings.Contains(line, kept):
		t.Errorf("the line lost the tool's own words %q or the mark: %s", kept, line)
	}
}
