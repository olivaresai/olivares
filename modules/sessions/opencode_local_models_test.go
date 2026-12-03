// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// THE MODELS OPENCODE IS OFFERED ARE THE ONES THE LOCAL ENDPOINT LISTS NOW. The model
// picker reads the endpoint live; a launch that offered OpenCode only what the provider's
// last test stored refused every model pulled since («OpenCode does not offer the model
// …»). The stored list is kept for the case the endpoint does not list in time.

const (
	testedModel = "lab-stub-1"
	pulledModel = "lab-double-1"
	longModel   = "claude-sonnet-4-5"
)

// openCodeLocalModelsLaunch tests a local record of kind when its endpoint lists only
// testedModel, lets after change what the endpoint answers, and launches OpenCode on it with
// chosen, as a person does. It returns the provider OpenCode is configured with and the launch's error.
func openCodeLocalModelsLaunch(t *testing.T, kind, chosen string, after func(*fakeProbe)) (provider map[string]any, cfg map[string]any, err error) {
	t.Helper()
	probe := &fakeProbe{result: ProviderProbeResult{Models: []string{testedModel}}}
	m, _, tenant, _ := newRuntimeHarness(t, WithProviderDriver(NewOpenCodeDriver()), WithProviderSecretVault(newFakeVault()), WithProviderProbe(probe))
	m.UseExecutionEnvironmentRef(testEnvRef)
	in := CreateProviderRecordInput{Kind: kind, DisplayName: "local", BaseURL: liveLocalServer(t)}
	providerID := openCodeLocalServer.id
	if kind == ProviderKindOpenAICompatible {
		in.APIKey = testProviderKey
	} else {
		// Ollama's record names the server; its OpenAI-compatible path is derived.
		in.BaseURL, providerID = strings.TrimSuffix(in.BaseURL, "/v1"), openCodeOllama.id
	}
	rec := mustCreateRecord(t, m, tenant, in)
	if _, err := m.TestProviderRecord(context.Background(), tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}
	after(probe)
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverOpenCode, ConfigHome: t.TempDir(), UserHome: t.TempDir(),
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	p := CreateRunParams{ProviderProfileRef: profile.Ref, Model: chosen, Actor: "user:" + model.NewID().String(), ActorKind: model.ActorUser}
	if err := m.resolveLaunchProfileInto(context.Background(), tenant, &p); err != nil {
		t.Fatal(err)
	}
	cred, env, err := m.mintLaunchAuthority(context.Background(), tenant, "", p)
	if err != nil {
		return nil, nil, err
	}
	cfg = openCodeInline(t, envMap(m.childSpec(p, childDecision{cred: cred, providerEnv: env}).Env))
	providers, _ := cfg["provider"].(map[string]any)
	provider, _ = providers[providerID].(map[string]any)
	return provider, cfg, nil
}

func offeredModels(provider map[string]any) []string {
	listed, _ := provider["models"].(map[string]any)
	out := make([]string, 0, len(listed))
	for name := range listed {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func TestOpenCodeRunsEveryModelTheLocalEndpointListsNow(t *testing.T) {
	for _, kind := range []string{ProviderKindOpenAICompatible, ProviderKindOllama} {
		for _, chosen := range []string{pulledModel, longModel} {
			t.Run(kind+"/"+chosen, func(t *testing.T) {
				provider, cfg, err := openCodeLocalModelsLaunch(t, kind, chosen, func(p *fakeProbe) {
					p.mu.Lock()
					p.result = ProviderProbeResult{Models: []string{testedModel, pulledModel, longModel}}
					p.mu.Unlock()
				})
				if err != nil {
					t.Fatalf("launch on %s = %v", chosen, err)
				}
				want := []string{longModel, pulledModel, testedModel}
				if got := offeredModels(provider); !slices.Equal(got, want) {
					t.Fatalf("OpenCode is offered %v, want what the endpoint lists now %v (the picker offers them all)", got, want)
				}
				if model, _ := cfg["model"].(string); !strings.HasSuffix(model, "/"+chosen) {
					t.Fatalf("model = %v, want the chosen %s", cfg["model"], chosen)
				}
			})
		}
	}
}

// A model the endpoint no longer lists is not offered: the list is the endpoint's, not the
// union with what was stored.
func TestOpenCodeIsNotOfferedAModelTheLocalEndpointDropped(t *testing.T) {
	for _, kind := range []string{ProviderKindOpenAICompatible, ProviderKindOllama} {
		t.Run(kind, func(t *testing.T) {
			provider, _, err := openCodeLocalModelsLaunch(t, kind, "", func(p *fakeProbe) {
				p.mu.Lock()
				p.result = ProviderProbeResult{Models: []string{pulledModel}}
				p.mu.Unlock()
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := offeredModels(provider); !slices.Equal(got, []string{pulledModel}) {
				t.Fatalf("OpenCode is offered %v, want only %s", got, pulledModel)
			}
		})
	}
}

// When the endpoint answers the launch's look with no list (slow, or any failure that is not
// a refused key and not a stopped server), the launch keeps what the last test stored.
func TestOpenCodeKeepsTheTestedModelsWhenTheEndpointDoesNotList(t *testing.T) {
	for _, kind := range []string{ProviderKindOpenAICompatible, ProviderKindOllama} {
		t.Run(kind, func(t *testing.T) {
			provider, _, err := openCodeLocalModelsLaunch(t, kind, "", func(p *fakeProbe) {
				p.mu.Lock()
				p.result, p.err = ProviderProbeResult{}, context.DeadlineExceeded
				p.mu.Unlock()
			})
			if err != nil {
				t.Fatalf("launch when the endpoint does not list = %v, want the tested list", err)
			}
			if got := offeredModels(provider); !slices.Equal(got, []string{testedModel}) {
				t.Fatalf("OpenCode is offered %v, want the tested %s", got, testedModel)
			}
		})
	}
}

// An endpoint that answers with no model at all is refused, as one that was tested with none:
// OpenCode would otherwise answer on its own hosted default.
func TestOpenCodeRefusesALocalEndpointThatListsNoModelNow(t *testing.T) {
	for _, kind := range []string{ProviderKindOpenAICompatible, ProviderKindOllama} {
		t.Run(kind, func(t *testing.T) {
			_, _, err := openCodeLocalModelsLaunch(t, kind, "", func(p *fakeProbe) {
				p.mu.Lock()
				p.result = ProviderProbeResult{}
				p.mu.Unlock()
			})
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, "lists no model") {
				t.Fatalf("launch = %v, want 409 saying the endpoint lists no model", err)
			}
		})
	}
}

// THE REFUSAL NAMES THE MODEL THE PERSON CHOSE. It read «OpenCode does not offer the model
// "…"»: the name went through the mask for a tool's own words, which hides any 32-character
// run of key alphabet, and "olivares_local/claude-sonnet-4-5" is one.
func TestAModelRefusalNamesTheModel(t *testing.T) {
	chosen := "olivares_local/" + longModel
	peer := newOpenCodePeer(t, func(cfg *DriverSessionConfig) { cfg.Model = chosen })
	done := make(chan error, 1)
	go func() {
		_, err := peer.session.Handshake(context.Background())
		done <- err
	}()
	id, _, _ := peer.nextRequest()
	peer.reply(id, openCodeInitializeResult())
	id, _, _ = peer.nextRequest()
	offered := "olivares_local/" + testedModel + "-instruct-q4-k-m"
	options := []map[string]any{{"id": "model", "type": "select", "category": "model", "currentValue": offered,
		"options": []map[string]any{{"value": offered}}}}
	peer.reply(id, map[string]any{"sessionId": "ses_x", "configOptions": options})
	err := <-done
	want := `OpenCode does not offer the model "` + chosen + `"; it offers: ` + offered + ` (the session did not start rather than use a default)`
	if statusOf(err) != http.StatusUnprocessableEntity || err.Error() != want {
		t.Fatalf("refusal = %v, want 422 %q", err, want)
	}
}

// A name stays masked where it says it is a credential, and is bounded by length.
func TestARefusalNameIsMaskedOnlyWhereItIsACredential(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"olivares_local/claude-sonnet-4-5", "olivares_local/claude-sonnet-4-5"},
		{"hf.co/unsloth/Qwen3-30B-A3B-Instruct-2507-GGUF:Q4_K_M", "hf.co/unsloth/Qwen3-30B-A3B-Instruct-2507-GGUF:Q4_K_M"},
		{"sk-ant-api03-abcdefghijkl", "…"},
		{"Bearer abc.def", "…"},
		{"AbCdEf0123456789AbCdEf0123456789XyZ", "…"},
		{"a\n  b", "a b"},
	} {
		if got := clipName(tc.in); got != tc.want {
			t.Errorf("clipName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	long := strings.Repeat("model-", 40)
	if got := clipName(long); len(got) != nameMax+len("…") || !strings.HasSuffix(got, "…") {
		t.Errorf("clipName of %d bytes = %q, want %d bytes and an ellipsis", len(long), got, nameMax)
	}
}
