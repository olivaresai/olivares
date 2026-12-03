// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const toolBody = `{"hookEventName":"pre_tool_use","sessionId":"s-1","toolName":"Bash"}`

func answeringServer(t *testing.T, status int, body string, seen *http.Header) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.Header.Clone()
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func runHook(t *testing.T, body string, cfg ClientConfig) ClientResult {
	t.Helper()
	return RunClient(context.Background(), strings.NewReader(body), cfg)
}

// ⛔ THE FOUR WAYS FOR THE CONTROL PLANE NOT TO ANSWER ARE A DENY. A downed plane has
// to BLOCK the agent, not become invisible — and on `pre_tool_use`, which is where the veto is
// honored, the difference is whether the act happens or not.
func TestDownedPlaneDeniesInAllFourWays(t *testing.T) {
	t.Parallel()

	noJSON := answeringServer(t, 200, "this is not a verdict", nil)
	fiveHundred := answeringServer(t, 500, `{"verdict":"allow"}`, nil)

	cases := map[string]struct {
		cfg    ClientConfig
		reason string
	}{
		"no endpoint": {
			reason: "no governance endpoint is configured (deny-closed)",
		},
		"unreachable": {
			cfg:    ClientConfig{Endpoint: "http://127.0.0.1:1/hook"},
			reason: "the governance plane is unreachable (deny-closed)",
		},
		"unusable status": {
			cfg:    ClientConfig{Endpoint: fiveHundred.URL},
			reason: "the governance plane returned an unusable status (deny-closed)",
		},
		"body that is not a verdict": {
			cfg:    ClientConfig{Endpoint: noJSON.URL},
			reason: "the governance-plane response is not a verdict (deny-closed)",
		},
	}
	for name, tc := range cases {
		res := runHook(t, toolBody, tc.cfg)
		if res.ExitCode != ExitDeny {
			t.Fatalf("%s: must exit %d (deny), exited %d", name, ExitDeny, res.ExitCode)
		}
		if !strings.Contains(string(res.Stdout), `"decision":"deny"`) {
			t.Fatalf("%s: the body has to carry the refusal: %s", name, res.Stdout)
		}
		if res.Stderr != tc.reason {
			t.Fatalf("%s: reason = %q, want %q", name, res.Stderr, tc.reason)
		}
	}
}

// ⛔ AN UNRECOGNIZED VERDICT IS A DENY, not a permit. It is the door that a broken control plane
// —or a future version of the envelope— would open without anyone noticing.
func TestUnrecognizedVerdictIsDeny(t *testing.T) {
	t.Parallel()

	for _, v := range []string{`"maybe"`, `""`, `"ALLOW"`, `null`} {
		s := answeringServer(t, 200, `{"verdict":`+v+`}`, nil)
		res := runHook(t, toolBody, ClientConfig{Endpoint: s.URL})
		if res.ExitCode != ExitDeny {
			t.Fatalf("verdict=%s had to deny, exited %d", v, res.ExitCode)
		}
		if res.Stderr != "unrecognized verdict from the governance plane (deny-closed)" {
			t.Fatalf("verdict=%s: unexpected reason: %q", v, res.Stderr)
		}
	}
	// Positive control: the GOOD verdict does allow, or the above would be passed by a client that
	// always denies.
	ok := answeringServer(t, 200, `{"verdict":"allow","event":"pre_tool_use"}`, nil)
	res := runHook(t, toolBody, ClientConfig{Endpoint: ok.URL})
	if res.ExitCode != ExitAllow || len(res.Stdout) != 0 {
		t.Fatalf("an allow is NON-INTERFERENCE: code %d, body %q", res.ExitCode, res.Stdout)
	}
}

// ⛔ A DENY THAT THE AGENT CANNOT HONOR IS NOT LOST. Toward the agent it exits 0 with an empty body
// —a 2 that it ignores prevents nothing and falsifies the record—, but the reason goes to stderr so that the
// operator sees that there WAS a refusal. Staying silent would turn «I could not prevent it» into «nothing happened».
func TestInexpressibleDenyGoesToStderrEvenIfItBlocksNothing(t *testing.T) {
	t.Parallel()

	s := answeringServer(t, 200, `{"verdict":"deny","reason":"policy X","event":"stop"}`, nil)
	res := runHook(t, `{"hookEventName":"stop","sessionId":"s"}`, ClientConfig{Endpoint: s.URL})

	if res.ExitCode != ExitAllow {
		t.Fatalf("a 2 that the agent does not honor prevents nothing: it exited %d", res.ExitCode)
	}
	if len(res.Stdout) != 0 {
		t.Fatalf("without a veto there is no body for the agent to read: %q", res.Stdout)
	}
	if !strings.Contains(res.Stderr, "policy X") {
		t.Fatalf("the reason has to reach the operator: %q", res.Stderr)
	}
	if !strings.Contains(res.Stderr, "nothing was blocked") {
		t.Fatalf("and it has to say it did NOT prevent anything, or it reads as a block: %q", res.Stderr)
	}
}

// ⛔ THE TRUNCATED BODY IS SAVED BY THE ENVIRONMENT, which is the second route Grok offers and the
// difference from Codex's sibling. Without it the refusal would be emitted without knowing which event
// it is for, and therefore in the strictest form.
func TestTruncatedBodyRecoversEventAndDeniesInItsForm(t *testing.T) {
	t.Parallel()

	env := func(k string) string {
		if k == EnvHookEvent {
			return EventPreToolUse
		}
		return ""
	}
	res := runHook(t, `{"hookEventName":"pre_tool_`, ClientConfig{Env: env})
	if res.ExitCode != ExitDeny {
		t.Fatalf("without an endpoint and with a known event it is denied with a veto: %d", res.ExitCode)
	}
	if !strings.Contains(string(res.Stdout), `"decision":"deny"`) {
		t.Fatalf("and in the form that pre_tool_use honors: %s", res.Stdout)
	}
	// Without the second route, the same body cannot know the event and CANNOT emit the veto.
	noEnv := runHook(t, `{"hookEventName":"pre_tool_`, ClientConfig{})
	if noEnv.ExitCode == ExitDeny && len(noEnv.Stdout) > 0 {
		t.Fatal("without the environment it should not be able to render the pre_tool_use form: the cell does not measure the environment")
	}
}

// Identity hints and the bearer travel in headers, and the token NEVER in stdout/stderr.
func TestTokenTravelsInHeaderAndNotInOutput(t *testing.T) {
	t.Parallel()

	var seen http.Header
	s := answeringServer(t, 200, `{"verdict":"allow","event":"pre_tool_use"}`, &seen)
	res := runHook(t, toolBody, ClientConfig{
		Endpoint: s.URL, Token: "t-secret", Tenant: "acme", Agent: "a1",
	})
	if seen.Get("Authorization") != "Bearer t-secret" {
		t.Fatalf("the bearer has to travel in the header: %q", seen.Get("Authorization"))
	}
	if seen.Get(hdrTenant) != "acme" || seen.Get(hdrAgent) != "a1" {
		t.Fatalf("the identity hints did not arrive: %v", seen)
	}
	if strings.Contains(string(res.Stdout)+res.Stderr, "t-secret") {
		t.Fatal("the token cannot appear in the process output")
	}
}
