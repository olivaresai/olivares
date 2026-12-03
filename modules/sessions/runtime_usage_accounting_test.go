// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestClaudeResumedAfterEngineRestartDoesNotDoubleCountUsage(t *testing.T) {
	ctx := context.Background()
	sink := &recordingCostSink{}
	runner := &fakeRunner{initSID: "claude-restart-usage"}
	wsRoot := t.TempDir()
	options := []Option{
		WithSessionWorkspaceRoot(wsRoot),
		WithRunner(runner),
		WithCredentialSource(staticCred()),
		WithSessionCostSink(sink),
	}

	m, st, tenant, _ := newRuntimeHarness(t, options...)
	m.QueuedCredentialCapture = sealCredential
	run, err := createRestartableTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport:        TransportStreamJSON,
		Isolation:        IsolationNative,
		Actor:            actorU,
		ActorKind:        actorKindU,
		queuedCredential: launchCredential(model.NewID()),
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	waitFor(t, "conversation id", func() bool {
		d, _ := m.getRun(ctx, tenant, run.RunRef)
		return d.ClaudeSessionID == "claude-restart-usage"
	})

	// Six completed responses before restart: 6,000 input (including cache-read to
	// guard against per-field reset confusion), 1,200 output, $0.036 (36,000 micro-USD).
	claudeResult := func(uncachedIn, cacheRead, out int64, costUSD float64) []byte {
		return []byte(fmt.Sprintf(
			`{"type":"result","subtype":"success","is_error":false,"total_cost_usd":%.6f,"session_id":"claude-restart-usage",`+
				`"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":0},`+
				`"modelUsage":{"claude-sonnet-4-5":{"inputTokens":%d,"outputTokens":%d,"cacheReadInputTokens":%d,"cacheCreationInputTokens":0,"costUSD":%.6f}}}`,
			costUSD, uncachedIn, out, cacheRead, uncachedIn, out, cacheRead, costUSD,
		))
	}
	runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: claudeResult(2000, 0, 400, 0.012)}
	waitFor(t, "turn 1 usage", func() bool {
		d, _ := m.getRun(ctx, tenant, run.RunRef)
		return d.CostMicroUSD != nil && *d.CostMicroUSD == 12_000
	})
	runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: claudeResult(3000, 3000, 1200, 0.036)}
	waitFor(t, "pre-restart usage (6,000 in, 1,200 out, $0.036)", func() bool {
		d, _ := m.getRun(ctx, tenant, run.RunRef)
		return d.CostMicroUSD != nil && *d.CostMicroUSD == 36_000 && d.InputTokens != nil && *d.InputTokens == 6000
	})

	// Open a new turn, emit response #7 in flight (1,000 in / 200 out), and cut the
	// turn with an engine restart before any result frame arrives.
	if err := m.sendTextInput(ctx, tenant, run.RunRef, "run slow command"); err != nil {
		t.Fatalf("sendTextInput before restart: %v", err)
	}
	runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(
		`{"type":"assistant","message":{"id":"msg_7","model":"claude-sonnet-4-5","usage":{"input_tokens":1000,"output_tokens":200}}}`)}
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop before restart: %v", err)
	}

	restarted := restartModule(t, m, st, tenant, options...)
	if err := restarted.Start(ctx); err != nil {
		t.Fatalf("restarted.Start: %v", err)
	}
	t.Cleanup(func() { _ = restarted.Stop(context.Background()) })

	waitFor(t, "resumed run running and continuation sent", func() bool {
		d, err := restarted.getRun(ctx, tenant, run.RunRef)
		return err == nil && d.ProcessState == stateRunning && runner.lastProc().sentCount() >= 1
	})

	// Resumed Claude Code restates the full conversation cumulative usage from its
	// transcript (responses 1..7 + continuation response #8 = 8,000 in, 1,600 out, $0.048).
	// Notice uncached input is 4,000 and cacheRead is 4,000 (total 8,000).
	runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: claudeResult(4000, 4000, 1600, 0.048)}
	waitFor(t, "post-restart continuation turn credited", func() bool {
		d, _ := restarted.getRun(ctx, tenant, run.RunRef)
		return d.OutputTokens != nil && *d.OutputTokens >= 1600
	})

	got, err := restarted.getRun(ctx, tenant, run.RunRef)
	if err != nil {
		t.Fatalf("getRun after restart: %v", err)
	}
	if got.InputTokens == nil || *got.InputTokens != 8000 ||
		got.OutputTokens == nil || *got.OutputTokens != 1600 ||
		got.CostMicroUSD == nil || *got.CostMicroUSD != 48_000 {
		t.Fatalf("after restart: got in=%s out=%s cost=%s, want 8000 / 1600 / 48000 (never 14000 / 2800 / 84000)",
			int64Text(got.InputTokens), int64Text(got.OutputTokens), int64Text(got.CostMicroUSD))
	}

	var ledgerIn, ledgerOut, ledgerCost int64
	for _, s := range sink.all() {
		ledgerIn += s.InputTokens
		ledgerOut += s.OutputTokens
		ledgerCost += s.CostMicroUSD
	}
	if ledgerIn != 8000 || ledgerOut != 1600 || ledgerCost != 48_000 {
		t.Fatalf("spend ledger sum across restart = (%d in, %d out, %d micro-USD), want (8000, 1600, 48000)",
			ledgerIn, ledgerOut, ledgerCost)
	}
}

func TestOpenCodeTurnUsageCountsToolCallStepsAndSurvivesCutResume(t *testing.T) {
	ctx := context.Background()
	sink := &recordingCostSink{}
	m, _, tenant, prof := openCodeHarness(t, AuthSourceAccountHome, WithSessionCostSink(sink))

	// Turn 1: 1 tool-call step (10/10) + 1 final text step (10/10) = 20 in / 20 out.
	// Turn 2: 1 final text step without tools (10/10) = 10 in / 10 out -> session total 30 / 30.
	// OpenCode's ACP PromptResponse.usage carries only the final step (10/10) of each turn.
	setOpenCodeFixture(t, prof, openCodeFixture{
		SessionID: "ses-multistep-30",
		DBTurnSteps: [][]openCodeFixtureStep{
			{
				{ID: "msg_t1_tool", ModelID: "big-pickle", Finish: "tool-calls", Input: 10, Output: 10},
				{ID: "msg_t1_stop", ModelID: "big-pickle", Finish: "stop", Input: 10, Output: 10},
			},
			{
				{ID: "msg_t2_stop", ModelID: "big-pickle", Finish: "stop", Input: 10, Output: 10},
			},
		},
	})

	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:u1", ActorKind: model.ActorUser,
		ProviderProfileRef: prof.Ref, Model: "opencode/big-pickle",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}

	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "WRITE marta-report.txt: hello"); err != nil {
		t.Fatalf("turn 1 input: %v", err)
	}
	waitFor(t, "turn 1 usage recorded", func() bool {
		d, _ := m.getRun(ctx, tenant, dto.RunRef)
		return d.OutputTokens != nil && *d.OutputTokens > 0
	})
	afterTurn1, _ := m.getRun(ctx, tenant, dto.RunRef)
	if afterTurn1.InputTokens == nil || *afterTurn1.InputTokens != 20 ||
		afterTurn1.OutputTokens == nil || *afterTurn1.OutputTokens != 20 {
		t.Fatalf("after tool-call turn 1: got in=%s out=%s, want 20 / 20 (tool-call step included)",
			int64Text(afterTurn1.InputTokens), int64Text(afterTurn1.OutputTokens))
	}

	// Verify the published ACP turn result frame in the live output ring also carries
	// the full multi-step turn usage (20 in / 20 out) so the conversation footer matches.
	m.rt.mu.Lock()
	lr := m.rt.live[liveKey(tenant, dto.RunRef)]
	m.rt.mu.Unlock()
	if lr == nil {
		t.Fatal("expected live run")
	}
	frames := lr.ring.readFrom(0).frames
	foundTurn1Frame := false
	for _, f := range frames {
		if !strings.Contains(string(f.Data), `"stopReason"`) {
			continue
		}
		var env struct {
			Result struct {
				StopReason string `json:"stopReason"`
				Usage      struct {
					InputTokens  int64 `json:"inputTokens"`
					OutputTokens int64 `json:"outputTokens"`
				} `json:"usage"`
			} `json:"result"`
		}
		if json.Unmarshal(f.Data, &env) == nil && env.Result.StopReason == "end_turn" {
			foundTurn1Frame = true
			if env.Result.Usage.InputTokens != 20 || env.Result.Usage.OutputTokens != 20 {
				t.Fatalf("published ACP result frame usage = %+v, want 20 in / 20 out", env.Result.Usage)
			}
		}
	}
	if !foundTurn1Frame {
		t.Fatal("did not find published ACP PromptResponse frame in ring")
	}

	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "hello, second turn without tools"); err != nil {
		t.Fatalf("turn 2 input: %v", err)
	}
	waitFor(t, "turn 2 usage recorded", func() bool {
		return len(sink.all()) >= 2
	})
	afterTurn2, _ := m.getRun(ctx, tenant, dto.RunRef)
	if afterTurn2.InputTokens == nil || *afterTurn2.InputTokens != 30 ||
		afterTurn2.OutputTokens == nil || *afterTurn2.OutputTokens != 30 {
		t.Fatalf("after turn 2: got in=%s out=%s, want 30 / 30",
			int64Text(afterTurn2.InputTokens), int64Text(afterTurn2.OutputTokens))
	}
	if afterTurn2.CostMicroUSD != nil {
		t.Fatalf("cost_micro_usd = %d, want unknown when custom provider reports no USD cost", *afterTurn2.CostMicroUSD)
	}

	// Stop the session, simulate a cut step (10/10) already persisted in opencode.db
	// before an engine restart without crediting sessions_run (40/40 in DB vs 30/30
	// credited), and then resume for a 2-step turn (20/20): total must reach 60 / 60
	// without double-counting the prior 30 / 30 or dropping the cut step.
	if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", model.ActorUser); err != nil {
		t.Fatalf("stopRun: %v", err)
	}
	dbPath := filepath.Join(prof.UserHome, ".local", "share", "opencode", "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open opencode.db: %v", err)
	}
	cutPayload := `{"role":"assistant","modelID":"big-pickle","finish":"tool-calls","tokens":{"total":20,"input":10,"output":10,"reasoning":0,"cache":{"read":0,"write":0}}}`
	if _, err := db.Exec(`INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES ('msg_cut_before_crash', 'ses-multistep-30', 999999999999, 999999999999, ?)`, cutPayload); err != nil {
		_ = db.Close()
		t.Fatalf("insert cut step: %v", err)
	}
	_ = db.Close()

	setOpenCodeFixture(t, prof, openCodeFixture{
		SessionID:       "ses-multistep-30",
		ResumeSessionID: "ses-multistep-30",
		DBTurnSteps: [][]openCodeFixtureStep{
			{
				{ID: "msg_resumed_tool", ModelID: "big-pickle", Finish: "tool-calls", Input: 10, Output: 10},
				{ID: "msg_resumed_stop", ModelID: "big-pickle", Finish: "stop", Input: 10, Output: 10},
			},
		},
	})
	if _, err := m.resumeRun(ctx, tenant, dto.RunRef, "user:u1", model.ActorUser, ""); err != nil {
		t.Fatalf("resumeRun: %v", err)
	}
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, dto.RunRef, "user:u1", model.ActorUser) })
	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "continue after cut"); err != nil {
		t.Fatalf("resumed turn input: %v", err)
	}
	waitFor(t, "resumed turn usage recorded", func() bool {
		return len(sink.all()) >= 3
	})
	afterResume, _ := m.getRun(ctx, tenant, dto.RunRef)
	if afterResume.InputTokens == nil || *afterResume.InputTokens != 60 ||
		afterResume.OutputTokens == nil || *afterResume.OutputTokens != 60 {
		t.Fatalf("after resume: got in=%s out=%s, want 60 / 60",
			int64Text(afterResume.InputTokens), int64Text(afterResume.OutputTokens))
	}
}

func TestOpenCodeUsageDBCopyIsBoundedUsesEngineScratchAndNeverUnderCountsACP(t *testing.T) {
	ctx := context.Background()
	sink := &recordingCostSink{}
	engineDataDir := t.TempDir()
	m, _, tenant, prof := openCodeHarness(t, AuthSourceAccountHome,
		WithCredentialDataDir(engineDataDir),
		WithSessionCostSink(sink),
	)

	setOpenCodeFixture(t, prof, openCodeFixture{
		SessionID:   "ses-bounded-usage",
		PromptUsage: map[string]int64{"inputTokens": 10, "outputTokens": 10, "totalTokens": 20},
		DBTurnSteps: [][]openCodeFixtureStep{
			{
				{ID: "msg_b1_tool", ModelID: "big-pickle", Finish: "tool-calls", Input: 10, Output: 10},
				{ID: "msg_b1_stop", ModelID: "big-pickle", Finish: "stop", Input: 10, Output: 10},
			},
			{
				// Turn 2 simulates opencode.db lagging behind ACP PromptResponse.usage (3/2 vs 10/10).
				{ID: "msg_b2_lag", ModelID: "big-pickle", Finish: "stop", Input: 3, Output: 2},
			},
		},
	})

	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:u1", ActorKind: model.ActorUser,
		ProviderProfileRef: prof.Ref, Model: "opencode/big-pickle",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	t.Cleanup(func() { _, _ = m.stopRun(context.Background(), tenant, dto.RunRef, "user:u1", model.ActorUser) })

	// Make process TMPDIR non-writable so any os.MkdirTemp("", ...) into TMPDIR fails;
	// private OpenCode DB copies must live under <engineDataDir>/tmp instead.
	unwritableTmp := filepath.Join(t.TempDir(), "unwritable-tmpdir")
	if err := os.MkdirAll(unwritableTmp, 0o555); err != nil {
		t.Fatalf("mkdir unwritableTmp: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(unwritableTmp, 0o700) })
	t.Setenv("TMPDIR", unwritableTmp)

	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "turn 1 with tool call"); err != nil {
		t.Fatalf("turn 1 input: %v", err)
	}
	waitFor(t, "turn 1 usage recorded", func() bool {
		return len(sink.all()) >= 1
	})
	afterTurn1, _ := m.getRun(ctx, tenant, dto.RunRef)
	if afterTurn1.InputTokens == nil || *afterTurn1.InputTokens != 20 ||
		afterTurn1.OutputTokens == nil || *afterTurn1.OutputTokens != 20 {
		t.Fatalf("after turn 1 with unwritable TMPDIR: got in=%s out=%s, want 20 / 20",
			int64Text(afterTurn1.InputTokens), int64Text(afterTurn1.OutputTokens))
	}
	scratchEntries, err := os.ReadDir(filepath.Join(engineDataDir, "tmp"))
	if err != nil {
		t.Fatalf("expected <engineDataDir>/tmp to be created for private DB copy: %v", err)
	}
	if len(scratchEntries) != 0 {
		t.Fatalf("expected <engineDataDir>/tmp to clean up per-turn DB copy, found %d entries", len(scratchEntries))
	}

	// Turn 2: opencode.db reports only 3 in / 2 out delta while ACP PromptResponse.usage
	// reports 10 in / 10 out; combining by max per field must credit 10 / 10 (total 30 / 30).
	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "turn 2 lagging db"); err != nil {
		t.Fatalf("turn 2 input: %v", err)
	}
	waitFor(t, "turn 2 usage recorded", func() bool {
		return len(sink.all()) >= 2
	})
	afterTurn2, _ := m.getRun(ctx, tenant, dto.RunRef)
	if afterTurn2.InputTokens == nil || *afterTurn2.InputTokens != 30 ||
		afterTurn2.OutputTokens == nil || *afterTurn2.OutputTokens != 30 {
		t.Fatalf("after lagging-DB turn 2: got in=%s out=%s, want 30 / 30 (never under-count ACP usage)",
			int64Text(afterTurn2.InputTokens), int64Text(afterTurn2.OutputTokens))
	}

	// Turn 3: insert a huge uncredited row into opencode.db AND inflate opencode.db-wal
	// past the engine's size ceiling (64 MiB sparse). Stat must reject the oversized file
	// before copying and fall back cleanly to ACP's 10 in / 10 out (total 40 / 40).
	dbDir := filepath.Join(prof.UserHome, ".local", "share", "opencode")
	dbPath := filepath.Join(dbDir, "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open opencode.db: %v", err)
	}
	hugeRow := `{"role":"assistant","modelID":"big-pickle","finish":"stop","tokens":{"total":1998,"input":999,"output":999,"reasoning":0,"cache":{"read":0,"write":0}}}`
	if _, err := db.Exec(`INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES ('msg_oversized', 'ses-bounded-usage', 999999999999, 999999999999, ?)`, hugeRow); err != nil {
		_ = db.Close()
		t.Fatalf("insert oversized row: %v", err)
	}
	_ = db.Close()
	walFile, err := os.OpenFile(dbPath+"-wal", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("create oversized wal: %v", err)
	}
	if err := walFile.Truncate(64 << 20); err != nil {
		_ = walFile.Close()
		t.Fatalf("truncate oversized wal: %v", err)
	}
	_ = walFile.Close()

	if err := m.sendTextInput(ctx, tenant, dto.RunRef, "turn 3 with oversized wal"); err != nil {
		t.Fatalf("turn 3 input: %v", err)
	}
	waitFor(t, "turn 3 usage recorded", func() bool {
		return len(sink.all()) >= 3
	})
	afterTurn3, _ := m.getRun(ctx, tenant, dto.RunRef)
	if afterTurn3.InputTokens == nil || *afterTurn3.InputTokens != 40 ||
		afterTurn3.OutputTokens == nil || *afterTurn3.OutputTokens != 40 {
		t.Fatalf("after oversized-DB turn 3: got in=%s out=%s, want 40 / 40 (skip copy above size limit and fall back to ACP)",
			int64Text(afterTurn3.InputTokens), int64Text(afterTurn3.OutputTokens))
	}
}
