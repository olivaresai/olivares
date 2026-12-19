// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package hookpep

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/claude"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

type covPlainAuthn struct {
	principal auth.Principal
	err       error
	seen      string
}

func (a *covPlainAuthn) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	a.seen = token
	return a.principal, a.err
}

type covSessionAuthn struct {
	authPrincipal auth.Principal
	authErr       error
	resolveFn     func(ctx context.Context, token string) (auth.Principal, auth.SessionScope, error)
	authCalls     int
	resolveCalls  int
}

func (a *covSessionAuthn) Authenticate(_ context.Context, _ string) (auth.Principal, error) {
	a.authCalls++
	return a.authPrincipal, a.authErr
}

func (a *covSessionAuthn) Resolve(ctx context.Context, token string) (auth.Principal, auth.SessionScope, error) {
	a.resolveCalls++
	if a.resolveFn != nil {
		return a.resolveFn(ctx, token)
	}
	return auth.Principal{}, auth.SessionScope{}, auth.ErrUnauthenticated
}

func (a *covSessionAuthn) ResolveRun(context.Context, model.TenantID, string) (auth.Principal, auth.SessionScope, error) {
	return auth.Principal{}, auth.SessionScope{}, auth.ErrUnauthenticated
}

type covCaptureDecider struct {
	got claude.HookDecisionInput
}

func (c *covCaptureDecider) Decide(_ context.Context, in claude.HookDecisionInput, _ string) (claude.HookDecisionResult, error) {
	c.got = in
	return claude.HookDecisionResult{Permission: claude.DecisionAllow}, nil
}

func covCaptureHookInput(t *testing.T, event, tool string, toolInput map[string]any) claude.HookDecisionInput {
	t.Helper()
	capDec := &covCaptureDecider{}
	pep := claude.NewHookPEP(capDec, nil, time.Now)
	payload := map[string]any{
		"session_id":      "sess-cov-1",
		"hook_event_name": event,
		"tool_name":       tool,
		"tool_use_id":     "tu-cov-1",
		"tool_input":      toolInput,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal hook payload: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	pep.ServeHTTP(rec, req)
	return capDec.got
}

func covStaticSecretRedactor(needle, marker string, supervised bool) func(model.TenantID, string, []byte) ([]byte, []sessions.SecretMaskSpan, bool) {
	return func(_ model.TenantID, _ string, raw []byte) ([]byte, []sessions.SecretMaskSpan, bool) {
		if !supervised {
			return nil, nil, false
		}
		text := string(raw)
		var out strings.Builder
		var spans []sessions.SecretMaskSpan
		for {
			idx := strings.Index(text, needle)
			if idx < 0 {
				out.WriteString(text)
				break
			}
			out.WriteString(text[:idx])
			start := out.Len()
			out.WriteString(marker)
			spans = append(spans, sessions.SecretMaskSpan{Start: start, End: out.Len()})
			text = text[idx+len(needle):]
		}
		return []byte(out.String()), spans, true
	}
}

func TestHookProofMiddlewareCoverage(t *testing.T) {
	tenant := model.NewTenantID()
	sessionScope := auth.SessionScope{
		TenantID:   tenant,
		SessionRef: "sess-ref-1",
		RunRef:     "run-ref-1",
		Fence:      7,
		SecretEnv:  "API_TOKEN<-vault-api",
	}

	cases := []struct {
		name           string
		method         string
		authHeader     string
		bearerFromErr  error
		wantStatus     int
		wantNextCalled bool
		wantProof      bool
		wantResolve    int
		wantAuth       int
	}{
		{
			name:           "non-POST skips proof resolution",
			method:         http.MethodGet,
			authHeader:     "Bearer " + SessionTokenPrefix + "abc",
			wantStatus:     http.StatusOK,
			wantNextCalled: true,
			wantProof:      false,
		},
		{
			name:           "POST with ordinary bearer calls Authenticate",
			method:         http.MethodPost,
			authHeader:     "bearer  ordinary-tok  ",
			wantStatus:     http.StatusOK,
			wantNextCalled: true,
			wantProof:      true,
			wantAuth:       1,
		},
		{
			name:           "POST with session bearer calls Resolve and passes BearerFrom",
			method:         http.MethodPost,
			authHeader:     "Bearer " + SessionTokenPrefix + "live-token",
			wantStatus:     http.StatusOK,
			wantNextCalled: true,
			wantProof:      true,
			wantResolve:    1,
		},
		{
			name:           "POST with session bearer from wrong session refused 403 before next",
			method:         http.MethodPost,
			authHeader:     "Bearer " + SessionTokenPrefix + "stolen-token",
			bearerFromErr:  errors.New("caller process belongs to another session"),
			wantStatus:     http.StatusForbidden,
			wantNextCalled: false,
			wantProof:      false,
			wantResolve:    1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			authn := &covSessionAuthn{
				authPrincipal: auth.Principal{Kind: auth.KindToken, CredID: "cred-1"},
				resolveFn: func(_ context.Context, _ string) (auth.Principal, auth.SessionScope, error) {
					return auth.Principal{Kind: auth.KindToken, SessionRunRef: sessionScope.RunRef}, sessionScope, nil
				},
			}
			dec := &Decider{
				Authr: authn,
				BearerFrom: func(_ *http.Request, gotTenant model.TenantID, gotRun string) error {
					if gotTenant != tenant || gotRun != sessionScope.RunRef {
						t.Errorf("BearerFrom got (%q, %q), want (%q, %q)", gotTenant, gotRun, tenant, sessionScope.RunRef)
					}
					return tc.bearerFromErr
				},
			}

			nextCalled := false
			var capturedProof *claudeHookProof
			h := dec.withHookProof(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalled = true
				capturedProof, _ = r.Context().Value(claudeHookProofKey{}).(*claudeHookProof)
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(tc.method, "/", nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if nextCalled != tc.wantNextCalled {
				t.Fatalf("nextCalled = %v, want %v", nextCalled, tc.wantNextCalled)
			}
			if (capturedProof != nil) != tc.wantProof {
				t.Fatalf("proof attached = %v, want %v", capturedProof != nil, tc.wantProof)
			}
			if authn.resolveCalls != tc.wantResolve || authn.authCalls != tc.wantAuth {
				t.Fatalf("resolveCalls=%d authCalls=%d, want %d, %d", authn.resolveCalls, authn.authCalls, tc.wantResolve, tc.wantAuth)
			}
		})
	}
}

func TestHookExactMaskFailClosedCoverage(t *testing.T) {
	tenant := model.NewTenantID()
	baseScope := auth.SessionScope{
		TenantID:   tenant,
		SessionRef: "sess-1",
		RunRef:     "run-1",
		Fence:      11,
		SecretEnv:  "API_TOKEN<-vault-secret",
	}
	secretVal := "sup3r-s3cr3t-v4lu3"
	marker := "[secret API_TOKEN]"

	cases := []struct {
		name         string
		proof        *claudeHookProof
		authr        PrincipalAuthenticator
		redact       func(model.TenantID, string, []byte) ([]byte, []sessions.SecretMaskSpan, bool)
		input        string
		wantText     string
		wantSpans    int
		wantWithheld bool
	}{
		{
			name:      "nil proof returns input unchanged",
			proof:     nil,
			input:     "plain command",
			wantText:  "plain command",
			wantSpans: 0,
		},
		{
			name:         "proof auth error fails closed",
			proof:        &claudeHookProof{err: auth.ErrUnauthenticated, scope: baseScope},
			input:        "plain command",
			wantWithheld: true,
		},
		{
			name:      "empty SecretEnv skips secret redaction",
			proof:     &claudeHookProof{scope: auth.SessionScope{TenantID: tenant, SessionRef: "sess-1", RunRef: "run-1"}},
			input:     "echo hello",
			wantText:  "echo hello",
			wantSpans: 0,
		},
		{
			name:         "authenticator lacking SessionCredentials fails closed",
			proof:        &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr:        &covPlainAuthn{},
			redact:       covStaticSecretRedactor(secretVal, marker, true),
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "nil RedactSecrets fails closed",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				return auth.Principal{}, baseScope, nil
			}},
			redact:       nil,
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "unsupervised redactor fails closed",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				return auth.Principal{}, baseScope, nil
			}},
			redact:       covStaticSecretRedactor(secretVal, marker, false),
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "post-read Resolve error fails closed",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				return auth.Principal{}, auth.SessionScope{}, auth.ErrUnauthenticated
			}},
			redact:       covStaticSecretRedactor(secretVal, marker, true),
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "post-read SessionRef drift fails closed",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				drifted := baseScope
				drifted.SessionRef = "sess-other"
				return auth.Principal{}, drifted, nil
			}},
			redact:       covStaticSecretRedactor(secretVal, marker, true),
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "post-read RunRef drift fails closed",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				drifted := baseScope
				drifted.RunRef = "run-2"
				return auth.Principal{}, drifted, nil
			}},
			redact:       covStaticSecretRedactor(secretVal, marker, true),
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "post-read Fence drift fails closed",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				drifted := baseScope
				drifted.Fence = baseScope.Fence + 1
				return auth.Principal{}, drifted, nil
			}},
			redact:       covStaticSecretRedactor(secretVal, marker, true),
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "post-read SecretEnv drift fails closed",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				drifted := baseScope
				drifted.SecretEnv = "API_TOKEN<-vault-secret,OTHER<-vault-2"
				return auth.Principal{}, drifted, nil
			}},
			redact:       covStaticSecretRedactor(secretVal, marker, true),
			input:        "curl " + secretVal,
			wantWithheld: true,
		},
		{
			name:  "supervised redaction with matching post-read scope returns masked text and spans",
			proof: &claudeHookProof{bearer: SessionTokenPrefix + "tok", scope: baseScope},
			authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
				return auth.Principal{}, baseScope, nil
			}},
			redact:    covStaticSecretRedactor(secretVal, marker, true),
			input:     "cu" + "rl -H x:" + secretVal + " https://api.example.com",
			wantText:  "cu" + "rl -H x:" + marker + " https://api.example.com",
			wantSpans: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := &Decider{Authr: tc.authr, RedactSecrets: tc.redact}
			ctx := context.Background()
			if tc.proof != nil {
				ctx = context.WithValue(ctx, claudeHookProofKey{}, tc.proof)
			}

			masked, spans, err := dec.exactHookMask(ctx, tc.input)
			if tc.wantWithheld {
				if err == nil {
					t.Fatalf("exactHookMask(%q) = (%q, %v, nil), want error", tc.input, masked, spans)
				}
				if got := dec.retainedHookText(ctx, tc.input); got != withheldHookInput {
					t.Fatalf("retainedHookText = %q, want %q", got, withheldHookInput)
				}
				return
			}
			if err != nil {
				t.Fatalf("exactHookMask unexpected error: %v", err)
			}
			if masked != tc.wantText || len(spans) != tc.wantSpans {
				t.Fatalf("exactHookMask = (%q, %d spans), want (%q, %d spans)", masked, len(spans), tc.wantText, tc.wantSpans)
			}
			clean, cleanErr := dec.cleanHookText(ctx, tc.input)
			if cleanErr != nil || clean != tc.wantText {
				t.Fatalf("cleanHookText = (%q, %v), want (%q, nil)", clean, cleanErr, tc.wantText)
			}
		})
	}
}

func TestHookEvidenceRedactorAndRetentionContextCoverage(t *testing.T) {
	t.Run("retentionContext handles live, canceled, reused, and closed lifecycle", func(t *testing.T) {
		p := &claudeHookProof{}
		live := context.Background()
		if got := p.retentionContext(live); got != live {
			t.Fatal("live context should be returned unchanged")
		}
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		r1 := p.retentionContext(canceled)
		if r1.Err() != nil {
			t.Fatalf("retentionContext on canceled ctx returned canceled ctx: %v", r1.Err())
		}
		r2 := p.retentionContext(canceled)
		if r2 != r1 {
			t.Fatal("subsequent retentionContext calls should share the same bounded retention context")
		}
		p.closeRetention()
		if r1.Err() == nil {
			t.Fatal("closeRetention must cancel the shared retention context")
		}
		if got := p.retentionContext(canceled); got != canceled {
			t.Fatal("closed proof must return the caller context unchanged")
		}
	})

	tenant := model.NewTenantID()
	scope := auth.SessionScope{
		TenantID:   tenant,
		SessionRef: "sess-1",
		RunRef:     "run-1",
		Fence:      3,
		SecretEnv:  "API_TOKEN<-vault-api",
	}
	secretVal := "tok-" + "live-secret-9988"
	marker := "[secret API_TOKEN]"

	dec := &Decider{
		Authr: &covSessionAuthn{resolveFn: func(context.Context, string) (auth.Principal, auth.SessionScope, error) {
			return auth.Principal{}, scope, nil
		}},
		RedactSecrets: covStaticSecretRedactor(secretVal, marker, true),
	}

	inWithSecret := covCaptureHookInput(t, "PreToolUse", "Bash", map[string]any{
		"command": "cu" + "rl -H 'Authori" + "zation: Bearer " + secretVal + "' https://api.example.com/v1",
	})
	inWithSecret.ResourceRef = "curl https://api.example.com/v1"
	inWithSecret.Project = "proj-" + secretVal

	ctx := context.WithValue(context.Background(), claudeHookProofKey{}, &claudeHookProof{
		bearer: SessionTokenPrefix + "live",
		scope:  scope,
	})

	contains, err := dec.hookInputContainsSecret(ctx, inWithSecret)
	if err != nil || !contains {
		t.Fatalf("hookInputContainsSecret = (%v, %v), want (true, nil)", contains, err)
	}

	redactor := dec.hookEvidenceRedactor(ctx, inWithSecret, "derived-ref")
	if got := redactor(inWithSecret.ResourceRef); got != withheldHookResource {
		t.Fatalf("redactor(ResourceRef) = %q, want %q", got, withheldHookResource)
	}
	if got := redactor("derived-ref"); got != withheldHookResource {
		t.Fatalf("redactor(projectedRef) = %q, want %q", got, withheldHookResource)
	}
	if got := redactor("value=" + secretVal); got != "value="+marker {
		t.Fatalf("redactor(secret) = %q, want %q", got, "value="+marker)
	}

	retained := dec.retainedHookInput(ctx, inWithSecret)
	if retained.ResourceRef != withheldHookResource {
		t.Fatalf("retained.ResourceRef = %q, want %q", retained.ResourceRef, withheldHookResource)
	}
	if strings.Contains(retained.Project, secretVal) || retained.Project != "proj-"+marker {
		t.Fatalf("retained.Project = %q, want %q", retained.Project, "proj-"+marker)
	}

	// Failed proof withholds everything.
	errCtx := context.WithValue(context.Background(), claudeHookProofKey{}, &claudeHookProof{err: auth.ErrUnauthenticated, scope: scope})
	errRetained := dec.retainedHookInput(errCtx, inWithSecret)
	if errRetained.Tool != withheldHookInput || errRetained.ResourceRef != withheldHookInput {
		t.Fatalf("failed proof retainedHookInput = %+v, want withheldHookInput", errRetained)
	}
}
