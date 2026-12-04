// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package cliruntime_test

import (
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
	"github.com/olivaresai/olivares/modules/sessions/cliruntime/cliruntimetest"
)

func TestConformance_FakeClaude(t *testing.T) {
	cliruntimetest.RunConformance(t, cliruntime.NewFake(cliruntime.KindClaude))
}

func TestConformance_FakeCodex(t *testing.T) {
	cliruntimetest.RunConformance(t, cliruntime.NewFake(cliruntime.KindCodex))
}

func TestConformance_FakeGrok(t *testing.T) {
	cliruntimetest.RunConformance(t, cliruntime.NewFake(cliruntime.KindGrok))
}

func TestFakeResumeRefusesEmptyConversation(t *testing.T) {
	d := cliruntime.NewFake(cliruntime.KindClaude)
	if _, err := d.Resume(t.Context(), cliruntime.ResumeRequest{}); err == nil {
		t.Fatal("empty conversation must refuse")
	}
}
