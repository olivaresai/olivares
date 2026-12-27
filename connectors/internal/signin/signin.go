// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package signin signs a document source in to its vendor and keeps the sign-in fresh. A
// source gives the credential it was set up with to one of the constructors and sends its
// requests through Do. The credential itself goes only to the vendor's token endpoint, and a
// private key goes nowhere: it signs.
package signin

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/connectors/internal/redact"
)

const (
	// renewBefore is how long before its end a token is replaced, so that it does not end
	// between two pages of a sync. A token that lasts less than twice this is replaced
	// halfway.
	renewBefore = 2 * time.Minute
	// assumedLifetime is for a vendor that does not say how long its token lasts, as
	// Salesforce does not. A token that ends sooner is refused and asked for again.
	assumedLifetime = 10 * time.Minute
	// maxAnswerBytes bounds what is read of a token answer or of a refusal.
	maxAnswerBytes = 64 << 10
	// maxReasonLen bounds the vendor's own words in a refusal.
	maxReasonLen = 300
)

// Token is a vendor's token and when it ends. A zero Expires is not known.
type Token struct {
	Value   string
	Expires time.Time
}

// Session is one source's sign-in to one vendor. It is safe for concurrent use.
type Session struct {
	vendor string
	scheme string
	// mint asks for a new token. It is nil for a credential that is sent as it was stored.
	mint func(context.Context) (Token, error)
	now  func() time.Time

	// turn is held by the one call that reads or replaces the token.
	turn    chan struct{}
	value   string
	renewAt time.Time
}

func newSession(vendor, scheme string) *Session {
	return &Session{vendor: vendor, scheme: scheme, now: time.Now, turn: make(chan struct{}, 1)}
}

// Stored is a sign-in with a credential the vendor takes as it was stored: an access token
// (scheme "Bearer") or an encoded user and password ("Basic"). An empty one signs in as
// nobody. A private key is refused here, before any request.
func Stored(vendor, scheme, credential string) (*Session, error) {
	if keyguard.IsPrivateKey(credential) {
		return nil, Errorf("%s takes an access token here, not a private key", vendor)
	}
	s := newSession(vendor, scheme)
	s.value = credential
	return s, nil
}

// Minted is a sign-in whose tokens mint gives.
func Minted(vendor string, mint func(context.Context) (Token, error)) *Session {
	s := newSession(vendor, "Bearer")
	s.mint = mint
	return s
}

// token returns the token to send. A token equal to refused is replaced first.
func (s *Session) token(ctx context.Context, refused string) (string, error) {
	if s.mint == nil {
		return s.value, nil
	}
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	now := s.now()
	if s.value != "" && s.value != refused && now.Before(s.renewAt) {
		return s.value, nil
	}
	s.value = ""
	t, err := s.mint(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(t.Value) == "" {
		return "", Errorf("%s answered the sign-in without a token", s.vendor)
	}
	if t.Expires.IsZero() {
		t.Expires = now.Add(assumedLifetime)
	}
	lifetime := t.Expires.Sub(now)
	s.value, s.renewAt = t.Value, t.Expires.Add(-min(renewBefore, lifetime/2))
	return s.value, nil
}

// Token returns the token that Do would send now, for a caller that has its own way to send.
func (s *Session) Token(ctx context.Context) (string, error) { return s.token(ctx, "") }

// Do signs req in and sends it with client. When the vendor refuses the token (401), Do asks
// for a new one and sends req once more. A sign-in or an access that stays refused (401 or
// 403) is a *contentsource.PublicError that says what the vendor answered; every other answer
// is the caller's.
func (s *Session) Do(client *http.Client, req *http.Request) (*http.Response, error) {
	token, err := s.token(req.Context(), "")
	if err != nil {
		return nil, err
	}
	resp, err := s.send(client, req, token)
	if err != nil {
		return nil, err
	}
	if s.mint != nil && resp.StatusCode == http.StatusUnauthorized && fromOrigin(resp, req) && replayable(req) {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxAnswerBytes))
		_ = resp.Body.Close()
		if token, err = s.token(req.Context(), token); err != nil {
			return nil, err
		}
		if resp, err = s.send(client, req, token); err != nil {
			return nil, err
		}
	}
	if (resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden) || !fromOrigin(resp, req) {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	what := "the access"
	if resp.StatusCode == http.StatusUnauthorized {
		what = "the token it had just given"
		if s.mint == nil {
			what = "the stored credential, which may have expired"
		}
	}
	signed := resp.Request // it has the Authorization header, whose user and password the answer may repeat
	if signed == nil {
		signed = req
	}
	return nil, refusal(s.vendor, what, resp, signed, token)
}

func (s *Session) send(client *http.Client, req *http.Request, token string) (*http.Response, error) {
	out := req.Clone(req.Context())
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		out.Body = body
	}
	if token != "" {
		out.Header.Set("Authorization", s.scheme+" "+token)
	}
	return client.Do(out)
}

func replayable(req *http.Request) bool {
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

// fromOrigin reports whether the vendor itself answered, and not a host it redirected to,
// which is not sent the token.
func fromOrigin(resp *http.Response, req *http.Request) bool {
	return resp.Request == nil || content.OriginEqual(resp.Request.URL, req.URL)
}

// Exchange is a vendor's OAuth 2.0 token endpoint and the form that asks it for a token.
type Exchange struct {
	Vendor string
	URL    string
	// Client sends the request for a token; nil is the client of the live sources.
	Client *http.Client
	// Form gives the fields of the request. It runs for every token: an assertion is signed
	// anew each time.
	Form func(now time.Time) (url.Values, error)
}

type tokenAnswer struct {
	AccessToken string      `json:"access_token"`
	ExpiresIn   json.Number `json:"expires_in"`
}

// Session returns the sign-in that asks x for its tokens. The credentials go to x.URL alone:
// a redirect to another host is refused.
func (x Exchange) Session() *Session {
	client := x.Client
	if client == nil {
		client = content.NewLiveHTTPClient(0)
	}
	return Minted(x.Vendor, func(ctx context.Context) (Token, error) { return x.ask(ctx, client) })
}

func (x Exchange) ask(ctx context.Context, client *http.Client) (Token, error) {
	asked := time.Now()
	form, err := x.Form(asked)
	if err != nil {
		return Token{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, x.URL, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, fmt.Errorf("signin: build the token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("signin: ask %s for a token: %w", x.Vendor, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Token{}, refusal(x.Vendor, "the sign-in", resp, req, form.Get("client_secret"), form.Get("assertion"))
	}
	var answer tokenAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswerBytes)).Decode(&answer); err != nil {
		// The answer may hold the token: say only that it was not one.
		return Token{}, Errorf("%s answered the sign-in with something that is not a token: check the sign-in address", x.Vendor)
	}
	token := Token{Value: strings.TrimSpace(answer.AccessToken)}
	if seconds, err := answer.ExpiresIn.Int64(); err == nil && seconds > 0 {
		token.Expires = asked.Add(time.Duration(min(seconds, 24*60*60)) * time.Second)
	}
	return token, nil
}

// refusal says what the vendor answered, without the credentials it was sent.
func refusal(vendor, what string, resp *http.Response, req *http.Request, credentials ...string) error {
	verb := "refused"
	if resp.StatusCode >= 500 {
		verb = "could not answer"
	}
	text := fmt.Sprintf("%s %s %s (HTTP %d)", vendor, verb, what, resp.StatusCode)
	answer := redact.ReadHTTPError(resp.Body, maxAnswerBytes, req, credentials...)
	if words := vendorWords(answer); words != "" {
		text += ": " + words
	}
	status := resp.StatusCode
	if status == http.StatusForbidden && overLimit(answer) {
		status = http.StatusTooManyRequests
	}
	return &contentsource.PublicError{Text: text, Status: status}
}

// overLimit reports an answer of 403 that Google or Salesforce gives after too many requests.
// Google's also says so of an API that is not turned on: no request gets another answer then.
func overLimit(answer string) bool {
	return strings.Contains(answer, `"usageLimits"`) || strings.Contains(answer, `"REQUEST_LIMIT_EXCEEDED"`)
}

// vendorWords takes the vendor's words out of its JSON answer: OAuth's error and
// error_description, or the code and message its API uses. A page of HTML has none.
func vendorWords(answer string) string {
	var decoded any
	if json.Unmarshal([]byte(answer), &decoded) != nil {
		return ""
	}
	if list, ok := decoded.([]any); ok && len(list) > 0 { // Salesforce answers a list
		decoded = list[0]
	}
	fields, ok := decoded.(map[string]any)
	if !ok {
		return ""
	}
	if inner, ok := fields["error"].(map[string]any); ok { // Microsoft Graph and OData
		fields = inner
	}
	var parts []string
	for _, key := range []string{"error", "errorCode", "code", "error_description", "message"} {
		value := fields[key]
		if wrapped, ok := value.(map[string]any); ok { // OData v2: {"message":{"value":"..."}}
			value = wrapped["value"]
		}
		if text, ok := value.(string); ok {
			if text = printable(text); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return content.Truncate(strings.Join(parts, ": "), maxReasonLen)
}

func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// ClientSecret is a sign-in with an application's id and secret (OAuth 2.0 client
// credentials), both sent in the form. scope is left out when empty.
func ClientSecret(vendor, tokenURL, clientID, secret, scope string) (*Session, error) {
	x, err := clientSecret(vendor, tokenURL, clientID, secret, scope)
	if err != nil {
		return nil, err
	}
	return x.Session(), nil
}

func clientSecret(vendor, tokenURL, clientID, secret, scope string) (*Exchange, error) {
	if clientID == "" || secret == "" {
		return nil, Errorf("%s needs both client_id and the client secret in credential_ref", vendor)
	}
	if keyguard.IsPrivateKey(secret) {
		return nil, Errorf("%s takes the application's client secret here, not a private key", vendor)
	}
	return &Exchange{Vendor: vendor, URL: tokenURL, Form: func(time.Time) (url.Values, error) {
		form := url.Values{"grant_type": {"client_credentials"}, "client_id": {clientID}, "client_secret": {secret}}
		if scope != "" {
			form.Set("scope", scope)
		}
		return form, nil
	}}, nil
}

// ParseKey reads the RSA private key a source signs in with. Its error is a
// *contentsource.PublicError.
func ParseKey(vendor, credential string) (*rsa.PrivateKey, error) {
	key, err := keyguard.ParseRSA(credential)
	if err != nil {
		return nil, Errorf("%s sign-in: %s", vendor, err)
	}
	return key, nil
}

// SignJWT returns the claims as a JWT signed with key (RS256).
func SignJWT(key *rsa.PrivateKey, claims any) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", errors.New("signin: encode the JWT claims")
	}
	signed := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", errors.New("signin: sign the JWT")
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// IsJWT reports whether credential has the form of a signed JWT, as an access token of SAP's
// and Microsoft's sign-in has.
func IsJWT(credential string) bool {
	parts := strings.Split(credential, ".")
	if len(parts) != 3 {
		return false
	}
	header, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[0], "="))
	if err != nil {
		return false
	}
	var fields struct {
		Alg string `json:"alg"`
	}
	return json.Unmarshal(header, &fields) == nil && fields.Alg != ""
}

// Errorf is a *contentsource.PublicError. Its text names a setting, never the value of one
// that holds a credential.
func Errorf(format string, args ...any) error {
	return &contentsource.PublicError{Text: fmt.Sprintf(format, args...)}
}
