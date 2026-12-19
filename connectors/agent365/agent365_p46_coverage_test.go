// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package agent365

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerP46 func(*http.Request) (*http.Response, error)

func (f doerP46) Do(r *http.Request) (*http.Response, error) { return f(r) }

type sinkP46 struct {
	obs       []model.Observation
	failAfter int // if > 0, return emitErr on the failAfter-th call (1-indexed)
	calls     int
	emitErr   error
}

func (s *sinkP46) Emit(_ context.Context, o model.Observation) error {
	s.calls++
	if s.emitErr != nil && (s.failAfter == 0 || s.calls >= s.failAfter) {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func jsonRespP46(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestOpenConfigNormalizationAndDefaultsP46(t *testing.T) {
	s := New()
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"tenant_id":       "  tenant-1  ",
		"client_id":       "  client-1  ",
		"client_secret":   "raw-secret",
		"access_token":    "  tok-1  ",
		"base_url":        "  https://graph.example.test///  ",
		"oauth_token_url": "https://login.example.test/token",
		"max_pages":       "0",
		"expand_details":  "true",
		"timeout":         "12s",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.tenantID != "tenant-1" || s.clientID != "client-1" || s.clientSecret != "raw-secret" || s.accessToken != "tok-1" {
		t.Errorf("unexpected credentials normalization: tenant=%q client=%q secret=%q tok=%q", s.tenantID, s.clientID, s.clientSecret, s.accessToken)
	}
	if s.baseURL != "https://graph.example.test" {
		t.Errorf("baseURL = %q, want trailing slashes stripped", s.baseURL)
	}
	if s.oauthTokenURL != "https://login.example.test/token" {
		t.Errorf("oauthTokenURL = %q", s.oauthTokenURL)
	}
	if s.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d when <= 0", s.maxPages, defaultMaxPages)
	}
	if !s.expandDetails {
		t.Error("expandDetails = false, want true")
	}
	if s.timeout != 12*time.Second {
		t.Errorf("timeout = %v, want 12s", s.timeout)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestOfflineTransportAndClockDefaultsP46(t *testing.T) {
	cases := []struct {
		name         string
		accessToken  string
		tenantID     string
		clientID     string
		clientSecret string
		wantOffline  bool
	}{
		{"empty", "", "", "", "", true},
		{"missing secret", "", "t", "c", "", true},
		{"missing client", "", "t", "", "s", true},
		{"missing tenant", "", "", "c", "s", true},
		{"complete client credentials", "", "t", "c", "s", false},
		{"delegated token alone", "tok", "", "", "", false},
		{"delegated token overrides partial creds", "tok", "t", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.accessToken = tc.accessToken
			s.tenantID = tc.tenantID
			s.clientID = tc.clientID
			s.clientSecret = tc.clientSecret
			if got := s.offline(); got != tc.wantOffline {
				t.Errorf("offline() = %v, want %v", got, tc.wantOffline)
			}
		})
	}

	s := New()
	s.timeout = 7 * time.Second
	tr := s.transport()
	hc, ok := tr.(*http.Client)
	if !ok {
		t.Fatalf("default transport type = %T, want *http.Client", tr)
	}
	if hc.Timeout != 7*time.Second {
		t.Errorf("http.Client.Timeout = %v, want 7s", hc.Timeout)
	}
	if s.clock().IsZero() {
		t.Error("default clock returned zero time")
	}
}

func TestListPackagesPaginationCapAndErrorsP46(t *testing.T) {
	t.Run("follows nextLink and caps at maxPages", func(t *testing.T) {
		var seen []string
		doer := doerP46(func(r *http.Request) (*http.Response, error) {
			seen = append(seen, r.URL.String())
			switch len(seen) {
			case 1:
				return jsonRespP46(http.StatusOK, `{"value":[{"id":"p1"}],"@odata.nextLink":"https://graph.example.test/v1.0/copilot/admin/catalog/packages?$skip=1"}`), nil
			case 2:
				return jsonRespP46(http.StatusOK, `{"value":[{"id":"p2"}],"@odata.nextLink":"https://graph.example.test/v1.0/copilot/admin/catalog/packages?$skip=2"}`), nil
			default:
				return jsonRespP46(http.StatusOK, `{"value":[{"id":"p3"}]}`), nil
			}
		})
		s := New()
		s.baseURL = "https://graph.example.test"
		s.maxPages = 2
		client := httpx.New(s.baseURL, doer, httpx.Bearer("tok"), nil)

		pkgs, err := s.listPackages(context.Background(), client)
		if err != nil {
			t.Fatalf("listPackages: %v", err)
		}
		if len(pkgs) != 2 || pkgs[0].ID != "p1" || pkgs[1].ID != "p2" {
			t.Fatalf("pkgs = %+v, want [p1, p2] due to maxPages=2", pkgs)
		}
		if len(seen) != 2 {
			t.Errorf("requests = %d, want 2", len(seen))
		}
	})

	t.Run("canceled context stops immediately", func(t *testing.T) {
		called := false
		doer := doerP46(func(r *http.Request) (*http.Response, error) {
			called = true
			return jsonRespP46(http.StatusOK, `{"value":[]}`), nil
		})
		s := New()
		client := httpx.New("https://graph.example.test", doer, httpx.Bearer("tok"), nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, err := s.listPackages(ctx, client); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if called {
			t.Error("doer must not be called when context is already canceled")
		}
	})

	t.Run("HTTP error propagates", func(t *testing.T) {
		doer := doerP46(func(r *http.Request) (*http.Response, error) {
			return jsonRespP46(http.StatusForbidden, `{"error":"forbidden"}`), nil
		})
		s := New()
		client := httpx.New("https://graph.example.test", doer, httpx.Bearer("tok"), nil)
		if _, err := s.listPackages(context.Background(), client); err == nil {
			t.Fatal("expected HTTP 403 error from listPackages")
		}
	})
}

func TestTokenAndGraphClientErrorPathsP46(t *testing.T) {
	t.Run("invalid token URL fails request build", func(t *testing.T) {
		s := New()
		s.oauthTokenURL = "http://[::1]:badport"
		_, err := s.token(context.Background())
		if err == nil || !strings.Contains(err.Error(), "build token request") {
			t.Fatalf("err = %v, want build token request error", err)
		}
	})

	t.Run("transport error wraps token request failure", func(t *testing.T) {
		s := New()
		s.tenantID = "t1"
		s.clientID = "c1"
		s.clientSecret = "s1"
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		})
		_, err := s.token(context.Background())
		if err == nil || !strings.Contains(err.Error(), "token request") {
			t.Fatalf("err = %v, want token request error", err)
		}
	})

	t.Run("malformed JSON fails decode", func(t *testing.T) {
		s := New()
		s.tenantID = "t1"
		s.clientID = "c1"
		s.clientSecret = "s1"
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return jsonRespP46(http.StatusOK, `{not-json`), nil
		})
		_, err := s.token(context.Background())
		if err == nil || !strings.Contains(err.Error(), "decode token response") {
			t.Fatalf("err = %v, want decode token response error", err)
		}
	})

	t.Run("graphClient rejects empty minted access token", func(t *testing.T) {
		s := New()
		s.tenantID = "t1"
		s.clientID = "c1"
		s.clientSecret = "s1"
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return jsonRespP46(http.StatusOK, `{"access_token":""}`), nil
		})
		_, err := s.graphClient(context.Background())
		if err == nil || !strings.Contains(err.Error(), "empty access token") {
			t.Fatalf("err = %v, want empty access token error", err)
		}
	})
}

func TestGatherCombinedFindingsAndErrorPropagationP46(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)

	t.Run("single package triggers both blocked and external broad findings", func(t *testing.T) {
		s := New()
		s.accessToken = "tok"
		s.baseURL = "https://graph.example.test"
		s.now = func() time.Time { return now }
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return jsonRespP46(http.StatusOK, `{"value":[{"id":"pkg-both","isBlocked":true,"deployedTo":"ALL","type":"EXTERNAL"}]}`), nil
		})
		sink := &sinkP46{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		if len(sink.obs) != 2 {
			t.Fatalf("got %d findings, want 2: %+v", len(sink.obs), sink.obs)
		}
		f0 := sink.obs[0].(model.FindingReport)
		f1 := sink.obs[1].(model.FindingReport)
		if f0.Kind != findingBlockedDeployed || f1.Kind != findingExternalBroadDeployment {
			t.Errorf("kinds = (%q, %q), want (%q, %q)", f0.Kind, f1.Kind, findingBlockedDeployed, findingExternalBroadDeployment)
		}
		if !f0.OccurredAt.Equal(now) || !f1.OccurredAt.Equal(now) {
			t.Errorf("OccurredAt mismatch: %v, %v", f0.OccurredAt, f1.OccurredAt)
		}
	})

	t.Run("sink error on second finding propagates", func(t *testing.T) {
		s := New()
		s.accessToken = "tok"
		s.baseURL = "https://graph.example.test"
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return jsonRespP46(http.StatusOK, `{"value":[{"id":"pkg-both","isBlocked":true,"deployedTo":"all","type":"shared"}]}`), nil
		})
		wantErr := errors.New("second emit failed")
		sink := &sinkP46{failAfter: 2, emitErr: wantErr}
		if err := s.Gather(context.Background(), sink); !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
	})

	t.Run("token mint error propagates from Gather", func(t *testing.T) {
		s := New()
		s.tenantID = "t1"
		s.clientID = "c1"
		s.clientSecret = "s1"
		s.doer = doerP46(func(r *http.Request) (*http.Response, error) {
			return jsonRespP46(http.StatusInternalServerError, `{"error":"server_error"}`), nil
		})
		if err := s.Gather(context.Background(), &sinkP46{}); err == nil {
			t.Fatal("expected Gather to fail when token minting fails")
		}
	})
}
