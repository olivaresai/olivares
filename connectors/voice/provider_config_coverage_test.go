// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package voice

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type coverageTransport struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (c coverageTransport) Do(req *http.Request) (*http.Response, error) {
	return c.fn(req)
}

func TestHTTPDo_Coverage(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		url        string
		headers    map[string]string
		body       []byte
		tr         Transport
		wantStatus int
		wantBody   string
		wantLen    int
		wantErrSub string
	}{
		{
			name:    "get_without_body_forwards_headers",
			method:  http.MethodGet,
			url:     "https://voice.example.test/v1/session",
			headers: map[string]string{"xi-api-key": "test-" + "placeholder", "Accept": "application/json"},
			tr: coverageTransport{fn: func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet {
					t.Errorf("method = %q, want GET", req.Method)
				}
				if req.Header.Get("xi-api-key") != "test-"+"placeholder" {
					t.Errorf("xi-api-key = %q", req.Header.Get("xi-api-key"))
				}
				if req.Body != nil {
					t.Errorf("expected nil request body")
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
				}, nil
			}},
			wantStatus: http.StatusOK,
			wantBody:   `{"ok":true}`,
		},
		{
			name:    "post_with_body_forwards_payload",
			method:  http.MethodPost,
			url:     "https://voice.example.test/v1/mint",
			headers: map[string]string{"Content-Type": "application/json"},
			body:    []byte(`{"model":"realtime"}`),
			tr: coverageTransport{fn: func(req *http.Request) (*http.Response, error) {
				got, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatalf("read body: %v", err)
				}
				if string(got) != `{"model":"realtime"}` {
					t.Errorf("body = %q", string(got))
				}
				return &http.Response{
					StatusCode: http.StatusCreated,
					Body:       io.NopCloser(strings.NewReader("created")),
				}, nil
			}},
			wantStatus: http.StatusCreated,
			wantBody:   "created",
		},
		{
			name:       "invalid_url_fails_build_request",
			method:     http.MethodGet,
			url:        "://bad-url",
			tr:         coverageTransport{fn: func(*http.Request) (*http.Response, error) { return nil, nil }},
			wantErrSub: "build request",
		},
		{
			name:   "transport_error_wrapped",
			method: http.MethodGet,
			url:    "https://voice.example.test/v1/fail",
			tr: coverageTransport{fn: func(*http.Request) (*http.Response, error) {
				return nil, errors.New("connection refused")
			}},
			wantErrSub: "do request",
		},
		{
			name:   "oversized_response_capped_at_maxBody",
			method: http.MethodGet,
			url:    "https://voice.example.test/v1/large",
			tr: coverageTransport{fn: func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("a"), maxBody+128))),
				}, nil
			}},
			wantStatus: http.StatusOK,
			wantLen:    maxBody,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, data, err := httpDo(context.Background(), tc.tr, tc.method, tc.url, tc.headers, tc.body)
			if tc.wantErrSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if status != tc.wantStatus {
				t.Errorf("status = %d, want %d", status, tc.wantStatus)
			}
			if tc.wantBody != "" && string(data) != tc.wantBody {
				t.Errorf("body = %q, want %q", string(data), tc.wantBody)
			}
			if tc.wantLen > 0 && len(data) != tc.wantLen {
				t.Errorf("len(body) = %d, want %d", len(data), tc.wantLen)
			}
		})
	}
}

func TestElevenLabsBuildSignedURL_Coverage(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		agentID string
		want    string
	}{
		{
			name:    "default_base_url",
			agentID: "agent_123",
			want:    elevenDefaultBase + elevenSignedPath + "?agent_id=agent_123",
		},
		{
			name:    "custom_base_trailing_slash_trimmed",
			baseURL: "https://custom.elevenlabs.test///",
			agentID: "agent/with space",
			want:    "https://custom.elevenlabs.test" + elevenSignedPath + "?agent_id=agent%2Fwith+space",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := NewElevenLabs(ElevenLabsConfig{
				BaseURL: tc.baseURL,
				AgentID: tc.agentID,
			})
			if got := p.buildSignedURL(); got != tc.want {
				t.Fatalf("buildSignedURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestElevenLabsNormalize_Coverage(t *testing.T) {
	p := NewElevenLabs(ElevenLabsConfig{AgentID: "agent_1"})

	tests := []struct {
		name       string
		raw        string
		wantOK     bool
		wantKind   EventKind
		wantDetail string
	}{
		{
			name:       "session_started",
			raw:        `{"type":"conversation_initiation_metadata"}`,
			wantOK:     true,
			wantKind:   EventSessionStarted,
			wantDetail: "conversation_initiation_metadata",
		},
		{
			name:       "interruption_barge_in",
			raw:        `{"type":"interruption"}`,
			wantOK:     true,
			wantKind:   EventUserStartedSpeaking,
			wantDetail: "interruption",
		},
		{
			name:       "vad_score_at_threshold",
			raw:        `{"type":"vad_score","vad_score_event":{"vad_score":0.9}}`,
			wantOK:     true,
			wantKind:   EventUserStartedSpeaking,
			wantDetail: "vad_score",
		},
		{
			name:   "vad_score_below_threshold",
			raw:    `{"type":"vad_score","vad_score_event":{"vad_score":0.89}}`,
			wantOK: false,
		},
		{
			name:   "vad_score_missing_payload",
			raw:    `{"type":"vad_score"}`,
			wantOK: false,
		},
		{
			name:       "agent_response",
			raw:        `{"type":"agent_response"}`,
			wantOK:     true,
			wantKind:   EventAgentSpeaking,
			wantDetail: "agent_response",
		},
		{
			name:       "audio_frame",
			raw:        `{"type":"audio"}`,
			wantOK:     true,
			wantKind:   EventAgentSpeaking,
			wantDetail: "audio",
		},
		{
			name:       "tentative_agent_response",
			raw:        `{"type":"internal_tentative_agent_response"}`,
			wantOK:     true,
			wantKind:   EventAgentSpeaking,
			wantDetail: "internal_tentative_agent_response",
		},
		{
			name:       "agent_response_correction",
			raw:        `{"type":"agent_response_correction"}`,
			wantOK:     true,
			wantKind:   EventAgentSpeaking,
			wantDetail: "agent_response_correction",
		},
		{
			name:       "user_transcript_label_only",
			raw:        `{"type":"user_transcript"}`,
			wantOK:     true,
			wantKind:   EventTranscriptDelta,
			wantDetail: "user_transcript",
		},
		{
			name:       "client_tool_call",
			raw:        `{"type":"client_tool_call"}`,
			wantOK:     true,
			wantKind:   EventToolCall,
			wantDetail: "client_tool_call",
		},
		{
			name:   "unknown_event_ignored",
			raw:    `{"type":"ping"}`,
			wantOK: false,
		},
		{
			name:   "invalid_json_ignored",
			raw:    `{not-json`,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := p.normalize([]byte(tc.raw))
			if ok != tc.wantOK {
				t.Fatalf("normalize() ok = %v, want %v", ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if got.Kind != tc.wantKind || got.Detail != tc.wantDetail {
				t.Fatalf("normalize() = %+v, want kind=%q detail=%q", got, tc.wantKind, tc.wantDetail)
			}
		})
	}
}

func TestElevenLabsLifecycle_Coverage(t *testing.T) {
	p := NewElevenLabs(ElevenLabsConfig{AgentID: "agent_1"})
	if p.Name() != "elevenlabs" {
		t.Fatalf("Name() = %q, want elevenlabs", p.Name())
	}
	if _, err := p.Resume(context.Background(), "tok"); err == nil {
		t.Fatalf("expected Resume to return unsupported error")
	}
	if err := p.Terminate(context.Background(), "agent_1", "done"); err != nil {
		t.Fatalf("Terminate() unexpected error: %v", err)
	}
	ch, err := p.StreamEvents(context.Background(), "agent_1")
	if err != nil {
		t.Fatalf("StreamEvents() unexpected error: %v", err)
	}
	if _, open := <-ch; open {
		t.Fatalf("expected StreamEvents channel to be closed")
	}
}
