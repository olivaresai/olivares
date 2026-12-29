// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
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
	person := callerAsks{secretEnv: yes, secretStepUp: stepUpMet.secretStepUp}
	token := callerAsks{secretEnv: yes, secretStepUp: func() error {
		return unattendedSecretStepUp(auth.Principal{Kind: auth.KindToken})
	}}
	for _, tc := range []struct {
		name    string
		p       CreateRunParams
		refused bool
	}{
		{"no names", CreateRunParams{asks: callerAsks{secretEnv: no}}, false},
		{"a member", CreateRunParams{EnvAllow: []string{envAllowName}, asks: callerAsks{secretEnv: no}}, true},
		{"a member, plain configuration", CreateRunParams{EnvAllow: []string{"BUILD_FLAVOR"}, asks: callerAsks{secretEnv: no}}, true},
		{"a tenant administrator", CreateRunParams{EnvAllow: []string{envAllowName}, asks: person}, false},
		{"an administrator's API token", CreateRunParams{EnvAllow: []string{"BUILD_FLAVOR", envAllowName}, asks: token}, true},
		{"an administrator's API token, plain configuration", CreateRunParams{EnvAllow: []string{"BUILD_FLAVOR"}, asks: token}, false},
		{"an administrator nobody asked the step-up", CreateRunParams{EnvAllow: []string{envAllowName}, asks: callerAsks{secretEnv: yes}}, true},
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

// A variable is a credential by the words of its name or by the shape of its value; the names of
// ordinary configuration stay an API token's to forward.
func TestHoldsCredential(t *testing.T) {
	t.Setenv("BUILD_ORIGIN", "https://ci:hunter22@git.example/r")
	t.Setenv("BUILD_FLAVOR", "release")
	for name, want := range map[string]bool{
		"NPM_TOKEN": true, "GITHUBTOKEN": true, "SLACK_CLIENT_SECRET": true, "MYSQL_PWD": true, "stripe_api_key": true,
		"DB_PASSWORD": true, "SENTRY_DSN": true, "BASIC_AUTH": true, "BUILD_ORIGIN": true,
		"WEBHOOK_BEARER": true, "GCP_CRED": true, "DEPLOY_PRIVATE_PEM": true, "RELEASE_SIGNING_SEED": true,
		"BUILD_FLAVOR": false, "MAX_TOKENS": false, "TOKENIZERS_PARALLELISM": false, "PWD": false, "OLDPWD": false,
		"LANG": false, "KEYBOARD_LAYOUT": false, "AUTHOR_NAME": false, "GOFLAGS": false, "GOPRIVATE": false,
	} {
		if got := holdsCredential(name); got != want {
			t.Errorf("holdsCredential(%s) = %t, want %t", name, got, want)
		}
	}
}

// Every way to give a session a secret is refused, with the code the console answers with the
// step-up, when the launch carries no question to ask.
func TestASecretNobodyWasAskedForIsRefused(t *testing.T) {
	t.Parallel()
	m := New()
	m.rt.CredentialBroker = newFakeCredentialBroker(t)
	for what, err := range map[string]error{
		"a stored secret":      callerAsks{}.refuseSecretsWithoutStepUp([]SecretEnvRef{{Env: "GITHUB_TOKEN", Secret: "env/github"}}),
		"a managed credential": m.refuseCredentialsFor(CreateRunParams{Credentials: []string{"db"}, MayUseSecretEnv: true}),
	} {
		var coded *codedRunErr
		if !errors.As(err, &coded) || coded.code != "step_up_required" || statusOf(err) != http.StatusForbidden {
			t.Errorf("%s = %v, want 403 step_up_required", what, err)
		}
	}
	if err := (callerAsks{}).refuseSecretsWithoutStepUp(nil); err != nil {
		t.Errorf("a session with no secret = %v, want no question", err)
	}
	asked := CreateRunParams{Credentials: []string{"db"}, MayUseSecretEnv: true, asks: stepUpMet}
	if err := m.refuseCredentialsFor(asked); err != nil {
		t.Errorf("a managed credential given with the step-up = %v, want it admitted", err)
	}
}

// What a running session was given is asked before it is stopped to be resumed: a secret and a
// managed credential each on its own. A row that cannot be read is refused while the session
// still runs, whoever asks.
func TestRefuseStoredSecrets(t *testing.T) {
	t.Parallel()
	asked := errors.New("asked")
	given := func(is bool) callerAsks {
		return callerAsks{attachesSecrets: func() bool { return is }, secretStepUp: func() error { return asked }}
	}
	const secret, granted, credential = `[{"env":"DEPLOY_KEY","secret":"env/deploy"}]`,
		`[{"env":"DEPLOY_KEY","secret":"env/deploy","grant":"g1"}]`, `["db"]`
	for _, tc := range []struct {
		name          string
		rec           model.Record
		administrator bool
		asks, fails   bool
	}{
		{"nothing", model.Record{}, true, false, false},
		{"a secret", model.Record{colRunSecretEnv: secret}, true, true, false},
		{"a secret kept for a grant", model.Record{colRunSecretEnv: granted}, true, false, false},
		{"a managed credential", model.Record{colRunCredentials: credential}, true, true, false},
		{"a managed credential, resumed by a member", model.Record{colRunCredentials: credential}, false, false, false},
		{"unreadable secrets beside a managed credential", model.Record{colRunSecretEnv: "{", colRunCredentials: credential}, true, false, true},
		{"unreadable credentials", model.Record{colRunCredentials: "{"}, false, false, true},
		// A resume forwards none of the server's variables, so it gives this session no secret.
		{"a forwarded variable of the server", model.Record{colRunEnvAllow: `["NPM_TOKEN"]`}, true, false, false},
	} {
		err := given(tc.administrator).refuseStoredSecrets(tc.rec)
		if got := errors.Is(err, asked); got != tc.asks || (err != nil && !got) != tc.fails {
			t.Errorf("%s = %v, want asked %t, refused as unreadable %t", tc.name, err, tc.asks, tc.fails)
		}
	}
}

// A refusal that comes after the source was stopped keeps the code its caller acts on.
func TestAfterStopKeepsTheCode(t *testing.T) {
	t.Parallel()
	err := afterStop(unattendedSecretStepUp(auth.Principal{Kind: auth.KindToken}))
	var coded *codedRunErr
	if !errors.As(err, &coded) || coded.code != "step_up_required" || statusOf(err) != http.StatusForbidden ||
		!strings.Contains(err.Error(), "the session was stopped and can be resumed") {
		t.Errorf("afterStop = %v, want 403 step_up_required that says the session was stopped", err)
	}
}
