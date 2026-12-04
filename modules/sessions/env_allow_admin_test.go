// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// env_allow hands a session the engine's own value of each
// name it lists (sanitizedEnv). An operator's token kept in the engine's environment file for
// an engine feature (a GITHUB_TOKEN, an NPM_TOKEN) is then the session's, and printenv shows it
// to the agent. Giving it is the tenant administrator's decision, as a vault secret is: a launch
// or a resume that names one asks tenant administration, once, and a member who is not one is
// refused with 403 before anything starts.

// envAllowName is an ordinary variable of the engine's environment a launch may forward.
const envAllowName = "SEC04_PROJECT_TOKEN"

func TestCreateEnvAllowAsksTenantAdministration(t *testing.T) {
	t.Setenv(envAllowName, "operator-token-0123456789")
	for name, tc := range map[string]struct {
		allow          bool
		status, starts int
	}{
		"a tenant administrator": {true, http.StatusCreated, 1},
		"a member":               {false, http.StatusForbidden, 0},
	} {
		t.Run(name, func(t *testing.T) {
			m, tenant, fr, az := callerQuestionsHarness(t, map[auth.Permission]bool{permTenantAdmin: tc.allow})
			w := postRun(t, m, tenant, map[string]any{"permission_mode": "default", "env_allow": []string{envAllowName}})
			requireStatus(t, w, tc.status)
			if got := az.count(permTenantAdmin); got != 1 {
				t.Fatalf("tenant administration asked %d times, want once", got)
			}
			if got := az.count(permRunAdmin); got != 0 {
				t.Fatalf("run administration asked %d times for a non-full launch", got)
			}
			if launchCount(fr) != tc.starts {
				t.Fatalf("launches = %d, want %d", launchCount(fr), tc.starts)
			}
			if !tc.allow {
				if body := w.Body.String(); !strings.Contains(body, "env_allow") || !strings.Contains(body, "tenant administration") || strings.Contains(body, "operator-token") {
					t.Fatalf("the refusal %q does not name env_allow and tenant administration, or carries the value", body)
				}
				return
			}
			if spec := fr.lastSpec(); !slices.Contains(spec.EnvAllow, envAllowName) {
				t.Fatalf("an administrator's launch lost its env_allow: %v", spec.EnvAllow)
			}
		})
	}
}

// A launch that names no env_allow never asks: a default launch writes no question.
func TestCreateWithoutEnvAllowAsksNoTenantAdministration(t *testing.T) {
	t.Parallel()
	m, tenant, fr, az := callerQuestionsHarness(t, nil)
	requireStatus(t, postRun(t, m, tenant, map[string]any{"permission_mode": "default", "env_allow": []string{}}), http.StatusCreated)
	if n := az.count(permTenantAdmin); n != 0 {
		t.Fatalf("a launch with an empty env_allow asked tenant administration %d times", n)
	}
	if launchCount(fr) != 1 {
		t.Fatalf("launches = %d, want 1", launchCount(fr))
	}
}

// A resume of a stopped session forwards no env_allow: only a queued launch restores the
// names its row stores, when its approval arrives, and then asks its restored launcher
// (resumeRunInternal). So a resume asks no tenant administration and gives the child none of
// the engine's variables, whoever resumes.
func TestResumeForwardsNoEnvAllowAndAsksNothing(t *testing.T) {
	t.Setenv(envAllowName, "operator-token-0123456789")
	m, tenant, fr, az := callerQuestionsHarness(t, nil)
	// Launched in this process, with no caller to ask: the in-process caller authorizes its own
	// launch (LaunchRunWithCompletion), as before.
	forwarding := stoppedRun(t, m, tenant, CreateRunParams{PermissionMode: "default", EnvAllow: []string{envAllowName}})
	if launched := fr.lastSpec(); !slices.Contains(launched.EnvAllow, envAllowName) {
		t.Fatalf("the launch lost its env_allow: %v", launched.EnvAllow)
	}
	fr.initSID = "sess-questions"
	requireStatus(t, postResume(t, m, tenant, forwarding), http.StatusOK)
	if got := az.count(permTenantAdmin); got != 0 {
		t.Fatalf("resuming a session asked tenant administration %d times, want none", got)
	}
	if resumed := fr.lastSpec(); len(resumed.EnvAllow) != 0 {
		t.Fatalf("a resume forwarded the engine's variables %v", resumed.EnvAllow)
	}
}

// refuseEnvAllowFor is the one rule: names, a caller the engine asks, and the answer.
func TestRefuseEnvAllowFor(t *testing.T) {
	t.Parallel()
	yes, no := func() bool { return true }, func() bool { return false }
	for _, tc := range []struct {
		name    string
		p       CreateRunParams
		refused bool
	}{
		{"no names", CreateRunParams{asks: callerAsks{secretEnv: no}}, false},
		{"a member", CreateRunParams{EnvAllow: []string{envAllowName}, asks: callerAsks{secretEnv: no}}, true},
		{"a tenant administrator", CreateRunParams{EnvAllow: []string{envAllowName}, asks: callerAsks{secretEnv: yes}}, false},
		{"an in-process launch, no caller to ask", CreateRunParams{EnvAllow: []string{envAllowName}}, false},
	} {
		p := tc.p
		p.askCallerQuestions()
		err := refuseEnvAllowFor(&p)
		if refused := statusOf(err) == http.StatusForbidden; refused != tc.refused || (err != nil) != tc.refused {
			t.Errorf("%s: %v, want refused %t (403)", tc.name, err, tc.refused)
		}
	}
}
