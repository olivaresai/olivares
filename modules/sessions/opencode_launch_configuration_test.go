// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// A BOUND SESSION STARTS ON ITS PROVIDER ONCE OPENCODE HAS APPLIED THE LAUNCH'S CONFIGURATION.
//
// OpenCode started slowly (several sessions of a person at once, as after an upgrade) answers
// session/new from its built-in catalog: the bound provider is not offered and providers the
// configuration excludes are. The session used to stop at once with «OpenCode does not offer
// the model …». It now asks for the model again until OpenCode offers the bound provider's
// models alone, and only then sets it; a configuration that never takes effect still refuses,
// and the refusal says which check.

// openCodeModelOptions is a model selector offering values, with current selected.
func openCodeModelOptions(current string, values ...string) []map[string]any {
	opts := make([]map[string]any, 0, len(values))
	for _, v := range values {
		opts = append(opts, map[string]any{"value": v})
	}
	return []map[string]any{{"id": "model", "type": "select", "category": "model", "currentValue": current, "options": opts}}
}

func shortConfigurationWait(t *testing.T, wait time.Duration) {
	t.Helper()
	oldWait, oldPoll := openCodeConfigurationWait, openCodeConfigurationPoll
	openCodeConfigurationWait, openCodeConfigurationPoll = wait, 10*time.Millisecond
	t.Cleanup(func() { openCodeConfigurationWait, openCodeConfigurationPoll = oldWait, oldPoll })
}

func boundLocalPeer(t *testing.T) *openCodePeer {
	return newOpenCodePeer(t, func(cfg *DriverSessionConfig) {
		cfg.Model = "lab-double-1"
		cfg.BoundProvider = BoundProvider{Kind: ProviderKindOpenAICompatible, Endpoint: "http://10.0.2.15:18090/v1"}
	})
}

func TestOpenCodeBoundSessionWaitsForTheLaunchConfiguration(t *testing.T) {
	shortConfigurationWait(t, 5*time.Second)
	const want = "olivares_local/lab-double-1"
	peer := boundLocalPeer(t)
	done := make(chan error, 1)
	go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
	id, _, _ := peer.nextRequest()
	peer.reply(id, openCodeInitializeResult())
	id, _, _ = peer.nextRequest()
	// The built-in catalog: the bound provider absent, an excluded one offered.
	peer.reply(id, map[string]any{"sessionId": "ses_slow", "configOptions": openCodeModelOptions("openai/gpt-5.2", "openai/gpt-5.2", "openai/gpt-5.4")})

	// Not yet configured: OpenCode does not know the bound provider's model.
	id, method, params := peer.nextRequest()
	if method != openCodeMethodSetConfigOption || params["value"] != want {
		t.Fatalf("the session did not ask for its model again: %s %v", method, params)
	}
	peer.replyError(id, -32602, "Invalid params: model not found: "+want)
	// Still the catalog's answer: not taken as the configuration.
	id, _, _ = peer.nextRequest()
	peer.reply(id, map[string]any{"configOptions": openCodeModelOptions("openai/gpt-5.2", "openai/gpt-5.2", want)})
	// In effect: the bound provider's models alone.
	id, _, _ = peer.nextRequest()
	peer.reply(id, map[string]any{"configOptions": openCodeModelOptions(want, "olivares_local/lab-stub-1", want)})
	// Then the model is set as on any launch.
	id, method, params = peer.nextRequest()
	if method != openCodeMethodSetConfigOption || params["value"] != want {
		t.Fatalf("model selection = %s %v", method, params)
	}
	peer.reply(id, map[string]any{"configOptions": openCodeModelOptions(want, "olivares_local/lab-stub-1", want)})
	if err := <-done; err != nil {
		t.Fatalf("the bound session did not start once its configuration was in effect: %v", err)
	}
}

func TestOpenCodeBoundSessionRefusesAConfigurationThatNeverTakesEffect(t *testing.T) {
	shortConfigurationWait(t, 200*time.Millisecond)
	peer := boundLocalPeer(t)
	done := make(chan error, 1)
	go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
	id, _, _ := peer.nextRequest()
	peer.reply(id, openCodeInitializeResult())
	id, _, _ = peer.nextRequest()
	catalog := openCodeModelOptions("openai/gpt-5.2", "openai/gpt-5.2", "openai/gpt-5.4")
	peer.reply(id, map[string]any{"sessionId": "ses_never", "configOptions": catalog})
	for {
		select {
		case err := <-done:
			if statusOf(err) != http.StatusBadGateway || !strings.Contains(err.Error(), `OpenCode did not apply this launch's configuration`) ||
				!strings.Contains(err.Error(), `other providers than "olivares_local" (openai/gpt-5.2, openai/gpt-5.4)`) {
				t.Fatalf("refusal = %v, want 502 naming the configuration check and what OpenCode offers", err)
			}
			return
		case frame := <-peer.frames:
			if frame["method"] != openCodeMethodSetConfigOption {
				t.Fatalf("while waiting the session sent %v", frame["method"])
			}
			id, _ := frame["id"].(float64)
			peer.reply(int64(id), map[string]any{"configOptions": catalog})
		}
	}
}

// A launch on the tool's own sign-in confines nothing that can be read here: what OpenCode
// offers is decided on at once, as before.
func TestOpenCodeOwnSignInIsNotWaitedFor(t *testing.T) {
	shortConfigurationWait(t, 5*time.Second)
	peer := newOpenCodePeer(t, func(cfg *DriverSessionConfig) { cfg.Model = "anthropic/claude-sonnet-4" })
	done := make(chan error, 1)
	go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
	id, _, _ := peer.nextRequest()
	peer.reply(id, openCodeInitializeResult())
	id, _, _ = peer.nextRequest()
	peer.reply(id, map[string]any{"sessionId": "ses_own", "configOptions": openCodeGroupedConfigOptions("opencode/big-pickle", "")})
	id, method, params := peer.nextRequest()
	if method != openCodeMethodSetConfigOption || params["value"] != "anthropic/claude-sonnet-4" {
		t.Fatalf("model selection = %s %v", method, params)
	}
	peer.reply(id, map[string]any{"configOptions": openCodeGroupedConfigOptions("anthropic/claude-sonnet-4", "")})
	// The grouped options carry an effort selector for this model; no effort was asked for.
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// While OpenCode refuses the model, what it offers is read again: once it offers the bound
// provider's models alone and the model is not among them, the configuration is in effect and
// the provider does not have the model, and the refusal says that (422, what it offers), not
// that the configuration never took effect.
func TestOpenCodeBoundSessionNamesAModelTheProviderDoesNotHave(t *testing.T) {
	shortConfigurationWait(t, 5*time.Second)
	const want = "olivares_local/lab-double-1"
	peer := boundLocalPeer(t)
	done := make(chan error, 1)
	go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
	id, _, _ := peer.nextRequest()
	peer.reply(id, openCodeInitializeResult())
	id, _, _ = peer.nextRequest()
	peer.reply(id, map[string]any{"sessionId": "ses_gone", "configOptions": openCodeModelOptions("openai/gpt-5.2", "openai/gpt-5.2", "openai/gpt-5.4")})
	configured := openCodeModelOptions("olivares_local/lab-stub-1", "olivares_local/lab-stub-1")
	for {
		select {
		case err := <-done:
			if statusOf(err) != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), `OpenCode does not offer the model "`+want+`"`) ||
				!strings.Contains(err.Error(), "olivares_local/lab-stub-1") {
				t.Fatalf("refusal = %v, want 422 naming the model the provider does not have and what it offers", err)
			}
			return
		case frame := <-peer.frames:
			id, _ := frame["id"].(float64)
			params, _ := frame["params"].(map[string]any)
			if params["value"] == want {
				peer.replyError(int64(id), -32602, "Invalid params: model not found: "+want)
				continue
			}
			// The refresh: the model OpenCode has selected, asked again; the configuration is in effect now.
			peer.reply(int64(id), map[string]any{"configOptions": configured})
		}
	}
}

// A provider whose id OpenCode also has built in (an OpenAI key: "openai"). Its configured
// models are the built-in provider's own, so the sign is that the other providers of the
// built-in catalog are gone: the session waits while they are offered and starts once the
// bound provider's models alone are. A first answer that already offers that provider alone
// is taken as the configuration in effect (awaitLaunchConfiguration says why that holds).
func TestOpenCodeBoundSessionOnAProviderOpenCodeHasBuiltIn(t *testing.T) {
	shortConfigurationWait(t, 5*time.Second)
	const want = "openai/gpt-5.2"
	start := func(first []map[string]any) (*openCodePeer, chan error) {
		peer := newOpenCodePeer(t, func(cfg *DriverSessionConfig) {
			cfg.Model = "gpt-5.2"
			cfg.BoundProvider = BoundProvider{Kind: ProviderKindOpenAI, Endpoint: providerVendorEndpoints[ProviderKindOpenAI]}
		})
		done := make(chan error, 1)
		go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
		id, _, _ := peer.nextRequest()
		peer.reply(id, openCodeInitializeResult())
		id, _, _ = peer.nextRequest()
		peer.reply(id, map[string]any{"sessionId": "ses_openai", "configOptions": first})
		return peer, done
	}
	configured := openCodeModelOptions(want, want, "openai/gpt-5.4")

	// The built-in catalog: OpenAI's models beside other providers'. Waited for.
	peer, done := start(openCodeModelOptions("anthropic/claude-sonnet-4", "anthropic/claude-sonnet-4", want, "openai/gpt-5.4"))
	id, method, params := peer.nextRequest()
	if method != openCodeMethodSetConfigOption || params["value"] != want {
		t.Fatalf("while other providers are offered the session did not ask again: %s %v", method, params)
	}
	peer.reply(id, map[string]any{"configOptions": configured})
	id, method, params = peer.nextRequest()
	if method != openCodeMethodSetConfigOption || params["value"] != want {
		t.Fatalf("model selection = %s %v", method, params)
	}
	peer.reply(id, map[string]any{"configOptions": configured})
	if err := <-done; err != nil {
		t.Fatalf("the session did not start once OpenAI's models alone were offered: %v", err)
	}

	// OpenAI's models alone at once: the model is selected without a wait.
	peer, done = start(configured)
	id, method, params = peer.nextRequest()
	if method != openCodeMethodSetConfigOption || params["value"] != want {
		t.Fatalf("model selection = %s %v", method, params)
	}
	peer.reply(id, map[string]any{"configOptions": configured})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// The wait ends within its bound, its last request included: an OpenCode that stops answering
// while the session waits does not hold the start for a further call timeout.
func TestOpenCodeConfigurationWaitEndsWithinItsBound(t *testing.T) {
	const wait = 300 * time.Millisecond
	shortConfigurationWait(t, wait)
	peer := newOpenCodePeer(t, func(cfg *DriverSessionConfig) {
		cfg.Model = "lab-double-1"
		cfg.CallTimeout = 10 * time.Second
		cfg.BoundProvider = BoundProvider{Kind: ProviderKindOpenAICompatible, Endpoint: "http://10.0.2.15:18090/v1"}
	})
	done := make(chan error, 1)
	go func() { _, err := peer.session.Handshake(t.Context()); done <- err }()
	id, _, _ := peer.nextRequest()
	peer.reply(id, openCodeInitializeResult())
	id, _, _ = peer.nextRequest()
	began := time.Now()
	peer.reply(id, map[string]any{"sessionId": "ses_mute", "configOptions": openCodeModelOptions("openai/gpt-5.2", "openai/gpt-5.2")})
	// OpenCode answers nothing more.
	select {
	case err := <-done:
		if elapsed := time.Since(began); elapsed > wait+time.Second {
			t.Fatalf("the wait ended after %v, want within %v", elapsed, wait)
		}
		if statusOf(err) != http.StatusBadGateway || !strings.Contains(err.Error(), "did not apply this launch's configuration") {
			t.Fatalf("refusal = %v, want the configuration check", err)
		}
	case <-time.After(wait + 5*time.Second):
		t.Fatalf("the wait did not end within %v", wait+5*time.Second)
	}
}
