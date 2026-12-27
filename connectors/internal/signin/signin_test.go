// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package signin

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
)

const secret = "s3cr3t-" + "of-the-application"

// vendor is a token endpoint and an API that takes only the last token it gave.
type vendor struct {
	*httptest.Server
	asked    atomic.Int32
	calls    atomic.Int32
	lifetime string
	mu       sync.Mutex
	current  string
}

func newVendor(t *testing.T, lifetime string) *vendor {
	t.Helper()
	v := &vendor{lifetime: lifetime}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("grant_type") != "client_credentials" || r.FormValue("client_id") != "app" || r.FormValue("client_secret") != secret {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":"invalid_client","error_description":"secret %s is not valid\r\nTrace: 1"}`, r.FormValue("client_secret"))
			return
		}
		v.mu.Lock()
		v.current = fmt.Sprintf("token-%d", v.asked.Add(1))
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer"%s}`, v.current, v.lifetime)
		v.mu.Unlock()
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		v.calls.Add(1)
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.current == "" || r.Header.Get("Authorization") != "Bearer "+v.current {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"InvalidAuthenticationToken","message":"Access token is not valid"}}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		_, _ = w.Write(body)
	})
	v.Server = httptest.NewServer(mux)
	t.Cleanup(v.Close)
	return v
}

func (v *vendor) revoke() {
	v.mu.Lock()
	v.current = ""
	v.mu.Unlock()
}

func (v *vendor) session(t *testing.T, clientSecret string) *Session {
	t.Helper()
	s, err := ClientSecret("Vendor", v.URL+"/token", "app", clientSecret, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func call(ctx context.Context, s *Session, u, body string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	resp, err := s.Do(content.NewLiveHTTPClient(0), req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestATokenIsKeptAndRenewedBeforeItEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		lifetime    string
		still, over time.Duration
	}{
		"an hour":                 {`,"expires_in":3600`, 57 * time.Minute, 58 * time.Minute},
		"an hour, as text":        {`,"expires_in":"3600"`, 57 * time.Minute, 58 * time.Minute},
		"a minute":                {`,"expires_in":60`, 29 * time.Second, 31 * time.Second},
		"it is not said how long": {"", 7 * time.Minute, 8*time.Minute + time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVendor(t, tc.lifetime)
			s := v.session(t, secret)
			start := time.Now()
			for _, step := range []struct {
				after time.Duration
				asked int32
			}{{0, 1}, {tc.still, 1}, {tc.over + time.Second, 2}} {
				s.now = func() time.Time { return start.Add(step.after) }
				if _, err := call(context.Background(), s, v.URL+"/api", ""); err != nil {
					t.Fatalf("after %s: %v", step.after, err)
				}
				if got := v.asked.Load(); got != step.asked {
					t.Errorf("after %s: %d sign-ins, want %d", step.after, got, step.asked)
				}
			}
		})
	}
}

func TestARefusedTokenIsReplacedOnce(t *testing.T) {
	v := newVendor(t, `,"expires_in":3600`)
	s := v.session(t, secret)
	if _, err := call(context.Background(), s, v.URL+"/api", ""); err != nil {
		t.Fatal(err)
	}
	v.revoke()
	got, err := call(context.Background(), s, v.URL+"/api", "the statement")
	if err != nil || got != "the statement" {
		t.Fatalf("after the token was refused: %q, %v; want the whole request sent again", got, err)
	}
	if v.asked.Load() != 2 || v.calls.Load() != 3 {
		t.Errorf("%d sign-ins and %d calls, want 2 and 3", v.asked.Load(), v.calls.Load())
	}
}

func TestAnAccessThatStaysRefusedIsSaidOnce(t *testing.T) {
	var calls atomic.Int32
	for status, want := range map[int]struct {
		calls int32
		text  string
	}{
		http.StatusUnauthorized: {2, "Vendor refused the token it had just given (HTTP 401): 390144: JWT token is invalid."},
		http.StatusForbidden:    {1, "Vendor refused the access (HTTP 403): 390144: JWT token is invalid."},
	} {
		calls.Store(0)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"code":"390144","message":"JWT token is invalid."}`)
		}))
		s := Minted("Vendor", func(context.Context) (Token, error) { return Token{Value: "t0ken"}, nil })
		_, err := call(context.Background(), s, srv.URL, "")
		srv.Close()
		var public *contentsource.PublicError
		if !errors.As(err, &public) || public.Text != want.text {
			t.Errorf("HTTP %d: %v, want %q", status, err, want.text)
		}
		if calls.Load() != want.calls {
			t.Errorf("HTTP %d: %d calls, want %d", status, calls.Load(), want.calls)
		}
	}
}

// Google and Salesforce answer 403 after too many requests, as they do for one document that the
// account may not read.
func TestTooManyRequestsAreNotARefusal(t *testing.T) {
	for answer, want := range map[string]int{
		`{"error":{"code":403,"message":"User Rate Limit Exceeded","errors":[{"domain":"usageLimits","reason":"userRateLimitExceeded"}]}}`:       http.StatusTooManyRequests,
		`{"error":{"code":403,"message":"The user cannot read the file","errors":[{"domain":"global","reason":"insufficientFilePermissions"}]}}`: http.StatusForbidden,
		`[{"message":"TotalRequests Limit exceeded.","errorCode":"REQUEST_LIMIT_EXCEEDED"}]`:                                                     http.StatusTooManyRequests,
		`[{"message":"insufficient access rights","errorCode":"INSUFFICIENT_ACCESS"}]`:                                                           http.StatusForbidden,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, answer)
		}))
		s := Minted("Vendor", func(context.Context) (Token, error) { return Token{Value: "t0ken"}, nil })
		_, err := call(context.Background(), s, srv.URL, "")
		srv.Close()
		var public *contentsource.PublicError
		if !errors.As(err, &public) || public.Status != want || !strings.Contains(public.Text, "(HTTP 403)") {
			t.Errorf("%s: %+v, want the status %d", answer, err, want)
		}
	}
}

func TestARefusedSignInSaysWhyWithoutTheSecret(t *testing.T) {
	v := newVendor(t, "")
	_, err := call(context.Background(), v.session(t, "wr0ng-secret-value"), v.URL+"/api", "")
	var public *contentsource.PublicError
	if !errors.As(err, &public) {
		t.Fatalf("error = %v, want a PublicError", err)
	}
	if !strings.HasPrefix(public.Text, "Vendor refused the sign-in (HTTP 400): invalid_client: ") || strings.ContainsAny(public.Text, "\r\n") {
		t.Errorf("text = %q", public.Text)
	}
	if strings.Contains(err.Error(), "wr0ng") {
		t.Errorf("the secret is in the error: %v", err)
	}
	if v.calls.Load() != 0 {
		t.Error("the API was called without a token")
	}
}

func TestAnAnswerThatIsNotATokenIsNotShown(t *testing.T) {
	for _, answer := range []string{`<html>sign in here t0k3n</html>`, `{"token":"t0k3n"}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, answer) }))
		s, err := ClientSecret("Vendor", srv.URL, "app", secret, "")
		if err != nil {
			t.Fatal(err)
		}
		_, err = call(context.Background(), s, srv.URL, "")
		srv.Close()
		var public *contentsource.PublicError
		if !errors.As(err, &public) || strings.Contains(err.Error(), "t0k3n") {
			t.Errorf("%s: %v", answer, err)
		}
	}
}

func TestTheSecretDoesNotFollowARedirect(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	s, err := ClientSecret("Vendor", srv.URL, "app", secret, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(context.Background(), s, srv.URL, ""); err == nil || elsewhere.Load() != 0 {
		t.Errorf("error = %v, %d requests to the other host", err, elsewhere.Load())
	}
}

// A download redirected to a storage host is refused there without the token: that is not
// the vendor's answer about the sign-in.
func TestARefusalOfAnotherHostIsTheCallers(t *testing.T) {
	var got string
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer storage.Close()
	srv := httptest.NewServer(http.RedirectHandler(storage.URL, http.StatusFound))
	defer srv.Close()
	s := Minted("Vendor", func(context.Context) (Token, error) { return Token{Value: "t0ken"}, nil })
	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := s.Do(content.NewDownloadHTTPClient(0), req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusForbidden || got != "" {
		t.Errorf("HTTP %d with Authorization %q at the storage host", resp.StatusCode, got)
	}
}

func TestManyCallsShareOneSignIn(t *testing.T) {
	v := newVendor(t, `,"expires_in":3600`)
	s := v.session(t, secret)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := call(context.Background(), s, v.URL+"/api", ""); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := v.asked.Load(); got != 1 {
		t.Errorf("%d sign-ins, want 1", got)
	}
}

func TestACallThatIsCancelledDoesNotWaitForTheSignIn(t *testing.T) {
	asking, release := make(chan struct{}), make(chan struct{})
	s := Minted("Vendor", func(context.Context) (Token, error) {
		close(asking)
		<-release
		return Token{Value: "t0ken"}, nil
	})
	first := make(chan error, 1)
	go func() { _, err := s.token(context.Background(), ""); first <- err }()
	<-asking
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.token(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Error(err)
	}
}

func TestAStoredTokenIsSentAsItIs(t *testing.T) {
	var got []string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
		w.WriteHeader(status)
	}))
	defer srv.Close()
	s, err := Stored("Vendor", "Bearer", "stored-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(context.Background(), s, srv.URL, ""); err != nil {
		t.Fatal(err)
	}
	status = http.StatusUnauthorized
	_, err = call(context.Background(), s, srv.URL, "")
	if err == nil || !strings.Contains(err.Error(), "the stored credential, which may have expired (HTTP 401)") {
		t.Errorf("error = %v", err)
	}
	if len(got) != 2 || got[0] != "Bearer stored-token" {
		t.Errorf("sent %q, want the token twice and no second try", got)
	}
}

func TestAPrivateKeyIsNoTokenAndNoSecret(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, credential := range []string{
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE " + "KEY", Bytes: der})),
		base64.StdEncoding.EncodeToString(der),
	} {
		if _, err := Stored("Vendor", "Bearer", credential); err == nil {
			t.Error("Stored took a private key")
		}
		if _, err := ClientSecret("Vendor", "https://vendor.example/token", "app", credential, ""); err == nil {
			t.Error("ClientSecret took a private key")
		}
	}
}

func TestIsJWT(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := SignJWT(key, map[string]string{"sub": "x"})
	if err != nil {
		t.Fatal(err)
	}
	for credential, want := range map[string]bool{signed: true, "a.b.c": false, "sEcret-$with.two.dots": false, "": false} {
		if IsJWT(credential) != want {
			t.Errorf("IsJWT(%.12q) = %v", credential, !want)
		}
	}
}
