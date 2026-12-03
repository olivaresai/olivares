// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

type limitResumeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *limitResumeClock) Now() model.Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return model.NewTimestamp(c.at)
}

func TestUsageLimitResumeAtReset(t *testing.T) {
	for _, action := range []string{"resume", "stop", "next reset", "stop permission"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			clock := &limitResumeClock{at: time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)}
			runner := &fakeRunner{initSID: "limited-conversation"}
			m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithClock(clock))
			m.QueuedCredentialCapture = sealCredential
			originalCredential := launchCredential(model.NewID())
			credential := launchCredential(model.NewID())
			principal := auth.Principal{Kind: auth.KindUser, UserID: credential.UserID}
			m.QueuedLaunchAuthorization = func(context.Context, model.TenantID, auth.QueuedCredential, string, model.ID) (auth.Principal, error) {
				return principal, nil
			}
			m.UseExecutionEnvironmentRef(testEnvRef)
			m.UseToolLoginsRoot(t.TempDir())
			home, _, _ := ToolLoginHome(m.toolLoginsRoot, tenant, "claude")
			configHome, err := m.ownLoginConfigHome(tenant, "claude")
			if err != nil {
				t.Fatal(err)
			}
			profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", UserHome: home, ConfigHome: configHome, AuthSource: AuthSourceAccountHome})
			m.rt.ProfileAccess = fixtureToolAssignment{tenant: tenant, drivers: []string{"claude"}, profiles: []string{profile.Ref}, users: []model.ID{principal.UserID}}
			run, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{queuedCredential: originalCredential, ProviderProfileRef: profile.Ref, Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU})
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, "conversation", func() bool { d, _ := m.getRun(ctx, tenant, run.RunRef); return d.ClaudeSessionID != "" })
			if action != "stop permission" {
				if _, err = m.stopRun(ctx, tenant, run.RunRef, actorU, actorKindU); err != nil {
					t.Fatal(err)
				}
			}
			reset := clock.at.Add(time.Hour)
			raw, _ := json.Marshal(runLimit{Kind: limitKindUsage, ResetsAt: reset.Format(time.RFC3339), AccountRef: run.ProviderProfileRef})
			if _, err = m.transition(ctx, tenant, run.RunRef, transitionInput{event: eventLimitReached, keepReason: true, mutate: func(r model.Record) { r[colRunUsageLimit] = string(raw) }}); err != nil {
				t.Fatal(err)
			}
			if action == "stop permission" {
				if _, err = m.scheduleLimitResume(ctx, tenant, run.RunRef, principal, credential); err == nil {
					t.Fatal("scheduling stopped a live session without stop authority")
				}
				d, err := m.getRun(ctx, tenant, run.RunRef)
				if err != nil || d.State != stateRunning {
					t.Fatalf("refused schedule changed live run: %+v %v", d, err)
				}
				return
			}
			if _, err = m.scheduleLimitResume(ctx, tenant, run.RunRef, principal, credential); err != nil {
				t.Fatal(err)
			}
			stored, err := m.loadRun(ctx, tenant, run.RunRef)
			if err != nil {
				t.Fatal(err)
			}
			if stored.String(colRunLauncherUserID) != originalCredential.UserID.String() {
				t.Fatal("scheduling changed original-launch evidence")
			}
			before := launchCount(runner)
			m.sweepLimitResumes(ctx, []model.TenantID{tenant})
			if launchCount(runner) != before {
				t.Fatal("resumed before reset")
			}
			if action == "stop" {
				if _, err = m.stopRun(ctx, tenant, run.RunRef, actorU, actorKindU); err != nil {
					t.Fatal(err)
				}
			}
			if action == "next reset" {

				m.LimitResets = func(context.Context, model.TenantID, string) (time.Time, bool) { return reset.Add(time.Hour), true }
			}
			clock.mu.Lock()
			clock.at = reset.Add(4 * time.Second)
			clock.mu.Unlock()
			m.sweepLimitResumes(ctx, []model.TenantID{tenant})
			if launchCount(runner) != before {
				t.Fatal("resumed before the reset margin")
			}
			clock.mu.Lock()
			clock.at = reset.Add(10 * time.Second)
			clock.mu.Unlock()
			m.sweepLimitResumes(ctx, []model.TenantID{tenant})
			m.sweepLimitResumes(ctx, []model.TenantID{tenant})
			want := before
			if action == "resume" {
				want++
			}
			if got := launchCount(runner); got != want {
				t.Fatalf("launches=%d want=%d", got, want)
			}
			d, err := m.getRun(ctx, tenant, run.RunRef)
			if err != nil {
				t.Fatal(err)
			}
			if action == "resume" {
				if d.ProviderProfileRef != run.ProviderProfileRef || d.ClaudeSessionID != "limited-conversation" {
					t.Fatal("scheduled resume changed account or conversation")
				}
				proc := runner.lastProc()
				proc.mu.Lock()
				sent := append([][]byte(nil), proc.sent...)
				proc.mu.Unlock()
				if len(sent) != 1 || !bytes.Contains(sent[0], []byte(limitResumeMessage)) {
					t.Fatalf("scheduled messages=%q", sent)
				}
			}
			if action == "next reset" && d.ResumeAt != model.NewTimestamp(reset.Add(time.Hour+limitResumeMargin)).String() {
				t.Fatalf("next reset not scheduled: %+v", d)
			}
		})
	}
}
