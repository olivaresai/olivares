// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package voice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type p27VoiceTransport func(*http.Request) (*http.Response, error)

func (f p27VoiceTransport) Do(req *http.Request) (*http.Response, error) { return f(req) }

func p27VoiceResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestDeepgramProvider_P27Coverage(t *testing.T) {
	// Default BaseURL and Name.
	pDef := NewDeepgram(DeepgramConfig{APIKey: "dg-master"})
	if pDef.Name() != "deepgram" || pDef.baseURL != deepgramDefaultBase {
		t.Fatalf("NewDeepgram default = %q %q", pDef.Name(), pDef.baseURL)
	}

	// buildSettings + deepgramFluxModel + fluxTurnParams.
	pol := SessionPolicy{
		Voice:        "aura-2-thalia-en",
		Language:     "en",
		Instructions: "be concise",
		Tools: []Tool{{
			Name:        "lookup",
			Description: "read-only lookup",
			Parameters:  json.RawMessage(`{"type":"object"}`),
		}},
		TurnDetection: TurnDetection{
			Type:              "flux",
			EOTThreshold:      0.8,
			EagerEOTThreshold: 0.5,
			EOTTimeoutMS:      1500,
		},
		Think: &ThinkConfig{
			Model:       "claude-sonnet-4-6",
			EndpointURL: "https://api.anthropic.com/v1/messages",
			Headers:     map[string]string{"x-api-key": "sk-" + "ant-server-only"},
		},
	}
	settings := pDef.buildSettings(pol)
	if settings.Type != "Settings" || settings.Agent.Listen.Provider.Model != "flux-general-en" || settings.Agent.Think.Provider.Type != "anthropic" || len(settings.Agent.Think.Functions) != 1 {
		t.Fatalf("buildSettings = %+v", settings)
	}
	if deepgramFluxModel(TurnDetection{Type: "server_vad"}) != "" {
		t.Fatal("deepgramFluxModel non-flux should be empty")
	}
	if params := pDef.fluxTurnParams(pol.TurnDetection); params == nil || params["eot_timeout_ms"] != 1500 {
		t.Fatalf("fluxTurnParams(flux) = %+v", params)
	}
	if params := pDef.fluxTurnParams(TurnDetection{Type: "server_vad"}); params != nil {
		t.Fatalf("fluxTurnParams(non-flux) = %+v, want nil", params)
	}

	// MintSession validation errors.
	ctx := context.Background()
	if _, err := pDef.MintSession(ctx, SessionPolicy{}, "princ-1"); err == nil {
		t.Fatal("expected error when policy.Think is nil")
	}
	badThink := pol
	badThink.Think = &ThinkConfig{ProviderType: "other", Model: "m"}
	if _, err := pDef.MintSession(ctx, badThink, "princ-1"); err == nil {
		t.Fatal("expected error when think provider != anthropic")
	}

	// MintSession success (including omitted expires_in floor), HTTP error, decode error, empty token, transport error.
	var mode string
	p := NewDeepgram(DeepgramConfig{
		APIKey:  "dg-master",
		BaseURL: "https://dg.example/",
		Transport: p27VoiceTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Token dg-master" {
				t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
			}
			switch mode {
			case "ok":
				return p27VoiceResp(http.StatusOK, `{"access_token":"dg-ephem","expires_in":0}`), nil
			case "http500":
				return p27VoiceResp(http.StatusInternalServerError, `err`), nil
			case "badjson":
				return p27VoiceResp(http.StatusOK, `{bad`), nil
			case "empty":
				return p27VoiceResp(http.StatusOK, `{"access_token":""}`), nil
			default:
				return nil, errors.New("net fail")
			}
		}),
	})
	mode = "ok"
	sess, err := p.MintSession(ctx, pol, "princ-1")
	if err != nil {
		t.Fatalf("MintSession(ok): %v", err)
	}
	if sess.EphemeralCredential != "dg-ephem" || !sess.ServerMediated || sess.ConnectCoords != deepgramAgentWS || sess.SessionID != "princ-1" {
		t.Fatalf("MintSession(ok) = %+v", sess)
	}
	for _, m := range []string{"http500", "badjson", "empty", "neterr"} {
		mode = m
		if _, err := p.MintSession(ctx, pol, "princ-1"); err == nil {
			t.Errorf("MintSession(%s) expected error", m)
		}
	}

	// Resume, Terminate, StreamEvents.
	if _, err := p.Resume(ctx, "tok"); err == nil {
		t.Error("Deepgram Resume should return unsupported error")
	}
	if err := p.Terminate(ctx, "s1", "done"); err != nil {
		t.Errorf("Deepgram Terminate: %v", err)
	}
	ch, err := p.StreamEvents(ctx, "s1")
	if err != nil {
		t.Fatalf("Deepgram StreamEvents: %v", err)
	}
	if _, open := <-ch; open {
		t.Fatal("Deepgram StreamEvents channel should be closed")
	}

	// normalize all frame types + unknown + invalid JSON.
	cases := []struct {
		raw  string
		ok   bool
		kind EventKind
		det  string
	}{
		{`{"type":"Welcome"}`, true, EventSessionStarted, "Welcome"},
		{`{"type":"SettingsApplied"}`, true, EventSessionStarted, "SettingsApplied"},
		{`{"type":"UserStartedSpeaking"}`, true, EventUserStartedSpeaking, "UserStartedSpeaking"},
		{`{"type":"AgentStartedSpeaking"}`, true, EventAgentSpeaking, "AgentStartedSpeaking"},
		{`{"type":"AgentAudioDone"}`, true, EventAgentDone, "AgentAudioDone"},
		{`{"type":"FunctionCallRequest"}`, true, EventToolCall, "FunctionCallRequest"},
		{`{"type":"ConversationText","role":"user","content":"secret transcript"}`, true, EventTranscriptDelta, "user"},
		{`{"type":"Error"}`, true, EventError, "Error"},
		{`{"type":"KeepAlive"}`, false, "", ""},
		{`{bad`, false, "", ""},
	}
	for _, tc := range cases {
		ev, ok := p.normalize([]byte(tc.raw))
		if ok != tc.ok || ev.Kind != tc.kind || ev.Detail != tc.det {
			t.Errorf("Deepgram normalize(%s) = (%+v, %v), want (%v, %q, %v)", tc.raw, ev, ok, tc.kind, tc.det, tc.ok)
		}
	}
}

func TestGeminiProvider_P27Coverage(t *testing.T) {
	pDef := NewGemini(GeminiConfig{APIKey: "gem-master"})
	if pDef.Name() != "gemini" || pDef.baseURL != geminiDefaultBase {
		t.Fatalf("NewGemini default = %q %q", pDef.Name(), pDef.baseURL)
	}

	// buildSettings: default model + tools + speech config + system instruction.
	pol := SessionPolicy{
		Voice:        "Aoede",
		Language:     "en-US",
		Instructions: "assist",
		Tools:        []Tool{{Name: "ping", Description: "ping tool"}},
	}
	gs := pDef.buildSettings(pol)
	if gs.LiveConnectConstraints == nil || gs.LiveConnectConstraints.Model != geminiDefaultModel || gs.LiveConnectConstraints.Config.SessionResumption == nil {
		t.Fatalf("Gemini buildSettings = %+v", gs)
	}
	if gs.LiveConnectConstraints.Config.SpeechConfig == nil || gs.LiveConnectConstraints.Config.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName != "Aoede" {
		t.Fatalf("Gemini speechConfig = %+v", gs.LiveConnectConstraints.Config.SpeechConfig)
	}

	// geminiTokenResponse.token precedence.
	if tok := (geminiTokenResponse{Name: "auth_tokens/n1", Token: "explicit"}).token(); tok != "explicit" {
		t.Errorf("token() explicit = %q", tok)
	}
	if tok := (geminiTokenResponse{Name: "auth_tokens/n1"}).token(); tok != "auth_tokens/n1" {
		t.Errorf("token() name fallback = %q", tok)
	}

	// MintSession success + error paths.
	var mode string
	p := NewGemini(GeminiConfig{
		APIKey:  "gem-master",
		BaseURL: "https://gem.example/",
		Transport: p27VoiceTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get(geminiAPIKeyHeader) != "gem-master" {
				t.Errorf("missing gemini api key header")
			}
			switch mode {
			case "ok":
				return p27VoiceResp(http.StatusOK, `{"name":"auth_`+`tokens/abc"}`), nil
			case "http403":
				return p27VoiceResp(http.StatusForbidden, `denied`), nil
			case "badjson":
				return p27VoiceResp(http.StatusOK, `{bad`), nil
			case "empty":
				return p27VoiceResp(http.StatusOK, `{}`), nil
			default:
				return nil, errors.New("dial fail")
			}
		}),
	})
	ctx := context.Background()
	mode = "ok"
	sess, err := p.MintSession(ctx, pol, "princ-g")
	if err != nil {
		t.Fatalf("Gemini MintSession(ok): %v", err)
	}
	if sess.Model != geminiDefaultModel || sess.EphemeralCredential != "auth_"+"tokens/abc" || !strings.Contains(sess.ConnectCoords, "access_token=auth_tokens/abc") {
		t.Fatalf("Gemini MintSession = %+v", sess)
	}
	for _, m := range []string{"http403", "badjson", "empty", "neterr"} {
		mode = m
		if _, err := p.MintSession(ctx, pol, "princ-g"); err == nil {
			t.Errorf("Gemini MintSession(%s) expected error", m)
		}
	}

	// Resume valid & empty, Terminate, StreamEvents.
	if _, err := p.Resume(ctx, ""); err == nil {
		t.Error("Gemini Resume(empty) expected error")
	}
	resumed, err := p.Resume(ctx, "handle-1")
	if err != nil || resumed.SessionID != "handle-1" || resumed.ConnectCoords != geminiBidiBase {
		t.Fatalf("Gemini Resume(valid) = %+v, %v", resumed, err)
	}
	if err := p.Terminate(ctx, "s1", "done"); err != nil {
		t.Errorf("Gemini Terminate: %v", err)
	}
	ch, err := p.StreamEvents(ctx, "s1")
	if err != nil {
		t.Fatalf("Gemini StreamEvents: %v", err)
	}
	if _, open := <-ch; open {
		t.Fatal("Gemini StreamEvents channel should be closed")
	}

	// normalize all cases.
	for _, tc := range []struct {
		raw  string
		ok   bool
		kind EventKind
	}{
		{`{"setupComplete":{}}`, true, EventSessionStarted},
		{`{"toolCall":{"functionCalls":[]}}`, true, EventToolCall},
		{`{"serverContent":{"interrupted":true}}`, true, EventUserStartedSpeaking},
		{`{"serverContent":{"turnComplete":true}}`, true, EventAgentDone},
		{`{"serverContent":{}}`, false, ""},
		{`{bad`, false, ""},
	} {
		ev, ok := p.normalize([]byte(tc.raw))
		if ok != tc.ok || ev.Kind != tc.kind {
			t.Errorf("Gemini normalize(%s) = (%+v, %v), want (%v, %v)", tc.raw, ev, ok, tc.kind, tc.ok)
		}
	}
}

func TestOpenAIProvider_P27Coverage(t *testing.T) {
	pDef := NewOpenAI(OpenAIConfig{APIKey: "sk-" + "master"})
	if pDef.Name() != "openai" || pDef.baseURL != openaiDefaultBase {
		t.Fatalf("NewOpenAI default = %q %q", pDef.Name(), pDef.baseURL)
	}

	pol := SessionPolicy{
		Voice:         "alloy",
		Instructions:  "be helpful",
		Tools:         []Tool{{Name: "search", Description: "search docs"}},
		TurnDetection: TurnDetection{Type: "server_vad", SilenceMS: 500},
		MaxDuration:   15 * time.Minute,
	}
	oset := pDef.buildSettings(pol)
	if oset.Session.Model != openaiDefaultModel || oset.Session.Audio == nil || oset.Session.Audio.Output.Voice != "alloy" || oset.Session.TurnDetection == nil || len(oset.Session.Tools) != 1 {
		t.Fatalf("OpenAI buildSettings = %+v", oset)
	}

	// deadline: respects policy.MaxDuration and falls back to openaiCreationTTL when <= 0.
	before := time.Now().UTC()
	dlCustom := pDef.deadline(SessionPolicy{MaxDuration: 2 * time.Hour})
	if dlCustom.Sub(before) < time.Hour {
		t.Fatalf("deadline(2h) too short: %v", dlCustom.Sub(before))
	}
	dlFloor := pDef.deadline(SessionPolicy{})
	if dlFloor.Sub(before) < 500*time.Second {
		t.Fatalf("deadline(default) too short: %v", dlFloor.Sub(before))
	}

	// MintSession success + error paths.
	var mode string
	p := NewOpenAI(OpenAIConfig{
		APIKey:  "sk-" + "master",
		BaseURL: "https://oai.example/",
		Transport: p27VoiceTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get(openaiSafetyHeader) != "princ-oai" {
				t.Errorf("missing safety header")
			}
			switch mode {
			case "ok":
				return p27VoiceResp(http.StatusOK, `{"value":"ek-secret","expires_at":1700000000,"session":{"id":"sess_1"}}`), nil
			case "http401":
				return p27VoiceResp(http.StatusUnauthorized, `unauth`), nil
			case "badjson":
				return p27VoiceResp(http.StatusOK, `{bad`), nil
			case "empty":
				return p27VoiceResp(http.StatusOK, `{"value":""}`), nil
			default:
				return nil, errors.New("io fail")
			}
		}),
	})
	ctx := context.Background()
	mode = "ok"
	sess, err := p.MintSession(ctx, pol, "princ-oai")
	if err != nil {
		t.Fatalf("OpenAI MintSession(ok): %v", err)
	}
	if sess.Transport != "webrtc" || sess.SessionID != "sess_1" || sess.EphemeralCredential != "ek-secret" || sess.ConnectCoords != "https://oai.example/v1/realtime/calls" {
		t.Fatalf("OpenAI MintSession = %+v", sess)
	}
	for _, m := range []string{"http401", "badjson", "empty", "neterr"} {
		mode = m
		if _, err := p.MintSession(ctx, pol, "princ-oai"); err == nil {
			t.Errorf("OpenAI MintSession(%s) expected error", m)
		}
	}

	// Resume, Terminate, StreamEvents.
	if _, err := p.Resume(ctx, "tok"); err == nil {
		t.Error("OpenAI Resume expected unsupported error")
	}
	if err := p.Terminate(ctx, "s1", "done"); err != nil {
		t.Errorf("OpenAI Terminate: %v", err)
	}
	ch, err := p.StreamEvents(ctx, "s1")
	if err != nil {
		t.Fatalf("OpenAI StreamEvents: %v", err)
	}
	if _, open := <-ch; open {
		t.Fatal("OpenAI StreamEvents channel should be closed")
	}

	// normalize all cases.
	for _, tc := range []struct {
		raw  string
		ok   bool
		kind EventKind
	}{
		{`{"type":"session.created"}`, true, EventSessionStarted},
		{`{"type":"input_audio_buffer.speech_started"}`, true, EventUserStartedSpeaking},
		{`{"type":"response.audio.delta"}`, true, EventAgentSpeaking},
		{`{"type":"output_audio.delta"}`, true, EventAgentSpeaking},
		{`{"type":"response.output_audio.delta"}`, true, EventAgentSpeaking},
		{`{"type":"response.done"}`, true, EventAgentDone},
		{`{"type":"response.function_call_arguments.done"}`, true, EventToolCall},
		{`{"type":"error"}`, true, EventError},
		{`{"type":"ping"}`, false, ""},
		{`{bad`, false, ""},
	} {
		ev, ok := p.normalize([]byte(tc.raw))
		if ok != tc.ok || ev.Kind != tc.kind {
			t.Errorf("OpenAI normalize(%s) = (%+v, %v), want (%v, %v)", tc.raw, ev, ok, tc.kind, tc.ok)
		}
	}
}
