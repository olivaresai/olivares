// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReadCloser struct{ err error }

func (e errReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (errReadCloser) Close() error               { return nil }

func generateTestCAPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "executor-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestTLSBearerClientCoverage(t *testing.T) {
	validCA := generateTestCAPEM(t)

	cases := []struct {
		name         string
		caPEM        []byte
		insecure     bool
		timeout      time.Duration
		wantErr      bool
		wantTimeout  time.Duration
		wantInsecure bool
		wantRootCAs  bool
	}{
		{
			name:         "defaults enforce TLS 1.2 and 30s timeout",
			timeout:      0,
			wantTimeout:  30 * time.Second,
			wantInsecure: false,
			wantRootCAs:  false,
		},
		{
			name:         "negative timeout falls back to 30s",
			timeout:      -5 * time.Second,
			wantTimeout:  30 * time.Second,
			wantInsecure: false,
			wantRootCAs:  false,
		},
		{
			name:         "valid CA bundle sets RootCAs",
			caPEM:        validCA,
			timeout:      5 * time.Second,
			wantTimeout:  5 * time.Second,
			wantInsecure: false,
			wantRootCAs:  true,
		},
		{
			name:    "invalid CA bundle fails closed",
			caPEM:   []byte("not a valid pem block"),
			wantErr: true,
		},
		{
			name:         "explicit insecure opt-in sets InsecureSkipVerify",
			caPEM:        []byte("ignored when insecure is true"),
			insecure:     true,
			timeout:      10 * time.Second,
			wantTimeout:  10 * time.Second,
			wantInsecure: true,
			wantRootCAs:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := tlsBearerClient(tc.caPEM, tc.insecure, tc.timeout)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.Timeout != tc.wantTimeout {
				t.Errorf("Timeout = %v, want %v", c.Timeout, tc.wantTimeout)
			}
			tr, ok := c.Transport.(*http.Transport)
			if !ok || tr.TLSClientConfig == nil {
				t.Fatalf("expected *http.Transport with TLSClientConfig")
			}
			if tr.TLSClientConfig.MinVersion != tls.VersionTLS12 {
				t.Errorf("MinVersion = %#x, want TLS 1.2 (%#x)", tr.TLSClientConfig.MinVersion, tls.VersionTLS12)
			}
			if tr.TLSClientConfig.InsecureSkipVerify != tc.wantInsecure {
				t.Errorf("InsecureSkipVerify = %v, want %v", tr.TLSClientConfig.InsecureSkipVerify, tc.wantInsecure)
			}
			if (tr.TLSClientConfig.RootCAs != nil) != tc.wantRootCAs {
				t.Errorf("RootCAs present = %v, want %v", tr.TLSClientConfig.RootCAs != nil, tc.wantRootCAs)
			}
		})
	}
}

func TestUnixHTTPClientCoverage(t *testing.T) {
	dir, err := os.MkdirTemp("", "ex-sock-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	sockPath := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "unix-ok:"+r.URL.Path)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	defaultClient := unixHTTPClient(sockPath, 0)
	if defaultClient.Timeout != 30*time.Second {
		t.Errorf("default timeout = %v, want 30s", defaultClient.Timeout)
	}

	customClient := unixHTTPClient(sockPath, 5*time.Second)
	if customClient.Timeout != 5*time.Second {
		t.Errorf("custom timeout = %v, want 5s", customClient.Timeout)
	}

	code, body, err := doAPI(context.Background(), customClient, apiRequest{
		method:  http.MethodGet,
		baseURL: "http://docker",
		path:    "/ping",
	}, 1024)
	if err != nil || code != http.StatusOK || string(body) != "unix-ok:/ping" {
		t.Fatalf("doAPI unix = (%d, %q, %v), want (200, %q, nil)", code, body, err, "unix-ok:/ping")
	}
}

func TestDoAPICoverage(t *testing.T) {
	t.Run("sets headers and caps response body", func(t *testing.T) {
		var gotAuth, gotCT, gotAccept, gotCustom, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotCT = r.Header.Get("Content-Type")
			gotAccept = r.Header.Get("Accept")
			gotCustom = r.Header.Get("X-Nomad-Token")
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, "0123456789abcdef")
		}))
		defer srv.Close()

		code, body, err := doAPI(context.Background(), srv.Client(), apiRequest{
			method:      http.MethodPost,
			baseURL:     srv.URL,
			path:        "/v1/jobs",
			bearer:      "sample-bearer-val",
			body:        []byte(`{"hello":"world"}`),
			contentType: "application/json",
			accept:      "application/json",
			headers:     map[string]string{"X-Nomad-Token": "sample-nomad-val"},
		}, 10)
		if err != nil {
			t.Fatalf("doAPI err: %v", err)
		}
		if code != http.StatusCreated {
			t.Errorf("status = %d, want 201", code)
		}
		if string(body) != "0123456789" {
			t.Errorf("body = %q, want capped 10 bytes", body)
		}
		if gotAuth != "Bearer sample-bearer-val" || gotCT != "application/json" || gotAccept != "application/json" || gotCustom != "sample-nomad-val" || gotBody != `{"hello":"world"}` {
			t.Errorf("headers/body mismatch: auth=%q ct=%q accept=%q custom=%q body=%q", gotAuth, gotCT, gotAccept, gotCustom, gotBody)
		}
	})

	t.Run("malformed request does not leak URL or token", func(t *testing.T) {
		_, _, err := doAPI(context.Background(), http.DefaultClient, apiRequest{
			method:  "BAD METHOD",
			baseURL: "https://secret-host.internal",
			path:    "/api?k=leakme",
			bearer:  "leak-bearer-material",
		}, 0)
		if err == nil {
			t.Fatal("expected error for malformed method")
		}
		for _, leaked := range []string{"secret-host.internal", "leakme", "leak-bearer-material"} {
			if strings.Contains(err.Error(), leaked) {
				t.Errorf("error leaked %q: %v", leaked, err)
			}
		}
	})

	t.Run("transport error is scrubbed of host and token", func(t *testing.T) {
		client := &http.Client{
			Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, fmt.Errorf("Post https://10.99.88.77:6443/apis: dial tcp 10.99.88.77:6443: connection refused (tok=leak-tok)")
			}),
		}
		_, _, err := doAPI(context.Background(), client, apiRequest{
			method:  http.MethodPost,
			baseURL: "https://10.99.88.77:6443",
			path:    "/apis",
			bearer:  "leak-tok",
		}, 0)
		if err == nil || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("want scrubbed connection refused error, got %v", err)
		}
		for _, leaked := range []string{"10.99.88.77", "leak-tok", "/apis"} {
			if strings.Contains(err.Error(), leaked) {
				t.Errorf("transport error leaked %q: %v", leaked, err)
			}
		}
	})

	t.Run("response body read error returns scrubbed error", func(t *testing.T) {
		client := &http.Client{
			Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       errReadCloser{err: errors.New("unexpected EOF from 10.99.88.77")},
				}, nil
			}),
		}
		code, _, err := doAPI(context.Background(), client, apiRequest{
			method:  http.MethodGet,
			baseURL: "https://api.example.test",
			path:    "/v1",
		}, 0)
		if code != http.StatusOK || err == nil {
			t.Fatalf("got (%d, %v), want (200, non-nil err)", code, err)
		}
		if strings.Contains(err.Error(), "10.99.88.77") {
			t.Errorf("read error leaked host: %v", err)
		}
	})
}

func TestScrubTransportErrCoverage(t *testing.T) {
	if err := scrubTransportErr(nil); err != nil {
		t.Fatalf("scrubTransportErr(nil) = %v, want nil", err)
	}

	cases := []struct {
		name string
		in   error
		want string
	}{
		{name: "deadline exceeded", in: fmt.Errorf("wrap https://h.internal: %w", context.DeadlineExceeded), want: "timeout"},
		{name: "canceled", in: fmt.Errorf("wrap https://h.internal: %w", context.Canceled), want: "canceled"},
		{name: "connection refused", in: errors.New("dial tcp 10.0.0.1:443: connection refused"), want: "connection refused"},
		{name: "no such host", in: errors.New("lookup secret.internal: no such host"), want: "host unresolved"},
		{name: "tls keyword", in: errors.New("remote error: tls: bad certificate from host.internal"), want: "TLS handshake failed"},
		{name: "certificate keyword", in: errors.New("certificate has expired for host.internal"), want: "TLS handshake failed"},
		{name: "x509 keyword", in: errors.New("x509: unknown authority for host.internal"), want: "TLS handshake failed"},
		{name: "generic fallback", in: errors.New("read tcp 10.0.0.1:443: connection reset by peer"), want: "transport error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scrubTransportErr(tc.in)
			if got == nil || got.Error() != tc.want {
				t.Errorf("scrubTransportErr(%v) = %v, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestOk2xxCoverage(t *testing.T) {
	cases := []struct {
		code int
		want bool
	}{
		{199, false},
		{200, true},
		{204, true},
		{299, true},
		{300, false},
		{401, false},
		{500, false},
	}
	for _, tc := range cases {
		if got := ok2xx(tc.code); got != tc.want {
			t.Errorf("ok2xx(%d) = %v, want %v", tc.code, got, tc.want)
		}
	}
}

func TestBlastRadiusPolicyAndDiffCoverage(t *testing.T) {
	twoDeletes := NewDiff(nil, nil, []ChangeItem{
		{Action: "delete", Kind: "k", Ref: "a", Destructive: true},
		{Action: "delete", Kind: "k", Ref: "b", Destructive: true},
	}, false, "", "2 deletes")
	mixedDestructive := NewDiff(
		[]ChangeItem{{Action: "create", Kind: "k", Ref: "c", Destructive: true}},
		[]ChangeItem{{Action: "update", Kind: "k", Ref: "u", Destructive: true}, {Action: "update", Kind: "k", Ref: "u2"}},
		[]ChangeItem{{Action: "delete", Kind: "k", Ref: "d"}},
		false, "", "mixed",
	)

	if got := destructiveCount(mixedDestructive); got != 3 {
		t.Fatalf("destructiveCount(mixed) = %d, want 3", got)
	}
	if BlastRadius(99).String() != "unknown" {
		t.Errorf("BlastRadius(99).String() = %q, want unknown", BlastRadius(99).String())
	}

	cases := []struct {
		name        string
		policy      BlastRadiusPolicy
		diff        Diff
		intent      Intent
		wantAllowed bool
		wantSubstr  string
	}{
		{
			name:        "destroy disabled blocks teardown",
			policy:      BlastRadiusPolicy{AllowDestroy: false},
			diff:        twoDeletes,
			intent:      IntentDestroy,
			wantAllowed: false,
			wantSubstr:  "AllowDestroy=false",
		},
		{
			name:        "destroy at exact cap allowed",
			policy:      BlastRadiusPolicy{AllowDestroy: true, MaxDestroyItems: 2},
			diff:        twoDeletes,
			intent:      IntentDestroy,
			wantAllowed: true,
			wantSubstr:  "approved teardown",
		},
		{
			name:        "destroy exceeding cap blocked",
			policy:      BlastRadiusPolicy{AllowDestroy: true, MaxDestroyItems: 1},
			diff:        twoDeletes,
			intent:      IntentDestroy,
			wantAllowed: false,
			wantSubstr:  "exceeds the blast-radius cap",
		},
		{
			name:        "rollback permitted even when destroy disabled and diff destructive",
			policy:      BlastRadiusPolicy{AllowDestroy: false, MaxApplyDestructive: 0},
			diff:        mixedDestructive,
			intent:      IntentRollback,
			wantAllowed: true,
			wantSubstr:  "rollback",
		},
		{
			name:        "apply counts destructive creates updates and deletes",
			policy:      BlastRadiusPolicy{MaxApplyDestructive: 2},
			diff:        mixedDestructive,
			intent:      IntentApply,
			wantAllowed: false,
			wantSubstr:  "3 destructive",
		},
		{
			name:        "apply at exact destructive threshold allowed",
			policy:      BlastRadiusPolicy{MaxApplyDestructive: 3},
			diff:        mixedDestructive,
			intent:      IntentApply,
			wantAllowed: true,
			wantSubstr:  "within blast-radius",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.policy.Decide(tc.diff, tc.intent)
			if d.Allowed != tc.wantAllowed {
				t.Errorf("Allowed = %v, want %v (reason=%q)", d.Allowed, tc.wantAllowed, d.Reason)
			}
			if !strings.Contains(d.Reason, tc.wantSubstr) {
				t.Errorf("Reason = %q, want substring %q", d.Reason, tc.wantSubstr)
			}
		})
	}
}

func TestCredentialAndModeCoverage(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	expCases := []struct {
		name     string
		notAfter time.Time
		want     bool
	}{
		{name: "zero NotAfter fails closed as expired", notAfter: time.Time{}, want: true},
		{name: "exact boundary now == NotAfter is expired", notAfter: now, want: true},
		{name: "past NotAfter is expired", notAfter: now.Add(-time.Second), want: true},
		{name: "future NotAfter is valid", notAfter: now.Add(time.Second), want: false},
	}
	for _, tc := range expCases {
		t.Run(tc.name, func(t *testing.T) {
			c := Credential{NotAfter: tc.notAfter}
			if got := c.Expired(now); got != tc.want {
				t.Errorf("Expired = %v, want %v", got, tc.want)
			}
		})
	}

	if (Credential{}).Bearer() {
		t.Error("empty token must not report Bearer() == true")
	}
	if !(Credential{Token: "tok"}).Bearer() {
		t.Error("non-empty token must report Bearer() == true")
	}

	if ModeRead.String() != "read" || ModeWrite.String() != "write" || Mode(99).String() != "read" {
		t.Errorf("Mode.String mismatch: read=%q write=%q other=%q", ModeRead.String(), ModeWrite.String(), Mode(99).String())
	}
}
