// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A secret is of one of two kinds (COURSE.md journey 9): one that people read, kept in a
// vault, which no session is ever given, and one that agents use. What a session names
// under env/ is the second kind, so every answer and notice that speaks of what a session
// was given says "secrets that agents use", in the person's words, and never calls them a
// vault's.
func TestSessionSecretAnswersNameTheKindInThePersonsWords(t *testing.T) {
	refs := []SecretEnvRef{{Env: "DB_URL", Secret: "env/db"}}
	given := model.Record{colRunSecretEnv: `[{"env":"DB_URL","secret":"env/db"}]`}
	words := map[string]string{
		"the saved conversation":                     errHistorySecretBearing.Error(),
		"the activity":                               errActivitySecretBearing.Error(),
		"a move to another account":                  refuseGivenSecrets(given, "moved").Error(),
		"a launch by a person who may not give them": refuseSecretEnvFor(refs, false).Error(),
		"the replay held back on a resume":           string(replayWithheldNotice),
	}
	m, _, tenant, _ := newRuntimeHarness(t)
	stopModuleAtCleanup(t, m)
	m.rt.ProviderVault = nil
	if _, err := m.resolveSecretEnv(context.Background(), tenant, refs, auth.SecretUse{Kind: auth.SecretUseSession, Session: "run-1"}); err != nil {
		words["a launch on a node with no sealed store"] = err.Error()
	} else {
		t.Error("a launch that names a secret on a node with no sealed store was not refused")
	}
	for what, text := range words {
		if !strings.Contains(text, "that agents use") || strings.Contains(strings.ToLower(text), "vault") {
			t.Errorf("%s says %q, want the secrets that agents use and never a vault's", what, text)
		}
	}
}
