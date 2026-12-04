// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// A first boot on a loaded host spends tens of seconds between two log lines. The
// plan has to say which step it is in while it is in it, so a person watching the
// log (and an operator reading it afterwards) can tell where the time goes.
func TestBootPlanLogsEachStepWhileItRuns(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	b := &storePreparation{}
	plan := []storeOpenStep{
		{"first", true, func(context.Context) error {
			if !strings.Contains(buf.String(), `"step":"first"`) {
				t.Errorf("no line named the step before it ran:\n%s", buf.String())
			}
			return nil
		}},
		{"second", false, func(context.Context) error { return nil }},
	}
	if _, err := b.runBootPlan(context.Background(), plan); err != nil {
		t.Fatal(err)
	}

	finished := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["msg"] == "store: boot step finished" {
			if _, ok := rec["elapsed"]; !ok {
				t.Errorf("finished line without its elapsed time: %s", line)
			}
			finished[rec["step"].(string)] = true
		}
	}
	if !finished["first"] || !finished["second"] {
		t.Fatalf("finished lines = %v, want both steps\n%s", finished, buf.String())
	}
}
