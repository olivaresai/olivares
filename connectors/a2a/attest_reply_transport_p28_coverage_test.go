// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package a2a

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	jwt "github.com/go-jose/go-jose/v4/jwt"
)

func p28GenECKey(t *testing.T, kid string) (*ecdsa.PrivateKey, jose.JSONWebKey) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	pub := jose.JSONWebKey{
		Key:       &priv.PublicKey,
		KeyID:     kid,
		Algorithm: string(jose.ES256),
		Use:       "sig",
	}
	return priv, pub
}

func p28SignJWT(t *testing.T, priv *ecdsa.PrivateKey, kid, typ string, claims any) string {
	t.Helper()
	opts := (&jose.SignerOptions{}).WithHeader(jose.HeaderKey("kid"), kid)
	if typ != "" {
		opts = opts.WithType(jose.ContentType(typ))
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: priv}, opts)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return raw
}

func TestAttestVerifierP28(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	attPriv, attPub := p28GenECKey(t, "attester-1")
	instPriv, instPub := p28GenECKey(t, "instance-1")
	otherPriv, _ := p28GenECKey(t, "other-1")

	instPubJSON, err := json.Marshal(instPub)
	if err != nil {
		t.Fatalf("marshal instance pub jwk: %v", err)
	}
	instPrivJWK := jose.JSONWebKey{Key: instPriv, KeyID: "instance-1", Algorithm: string(jose.ES256), Use: "sig"}
	instPrivJSON, err := json.Marshal(instPrivJWK)
	if err != nil {
		t.Fatalf("marshal instance priv jwk: %v", err)
	}

	makeAtt := func(sub string, exp *jwt.NumericDate, cnfRaw json.RawMessage, typ, kid string) string {
		var c attClaims
		c.Subject = sub
		c.Expiry = exp
		c.Cnf.JWK = cnfRaw
		return p28SignJWT(t, attPriv, kid, typ, c)
	}
	makePoP := func(signer *ecdsa.PrivateKey, aud, jti string, iat, exp *jwt.NumericDate, typ string) string {
		c := jwt.Claims{
			Audience: jwt.Audience{aud},
			ID:       jti,
			IssuedAt: iat,
			Expiry:   exp,
		}
		return p28SignJWT(t, signer, "instance-1", typ, c)
	}

	validExp := jwt.NewNumericDate(now.Add(5 * time.Minute))
	validIat := jwt.NewNumericDate(now.Add(-5 * time.Second))
	aud := "https://webhook.example/a2a"

	newVerifier := func() *attestVerifier {
		return &attestVerifier{
			anchor:   &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{attPub}},
			audience: aud,
			replay:   newReplayCache(10*time.Minute, func() time.Time { return now }),
		}
	}

	t.Run("valid pair and replay rejection", func(t *testing.T) {
		v := newVerifier()
		att := makeAtt("runtime-alpha", validExp, instPubJSON, attestationTyp, "attester-1")
		pop := makePoP(instPriv, aud, "jti-001", validIat, validExp, attestationPoPTyp)

		req := httptest.NewRequest(http.MethodPost, aud, nil)
		req.Header.Set(attestationHeader, att)
		req.Header.Set(attestationPoPHeader, pop)

		sub, err := v.verify(req, now)
		if err != nil {
			t.Fatalf("verify valid pair: %v", err)
		}
		if sub != "runtime-alpha" {
			t.Fatalf("subject = %q, want runtime-alpha", sub)
		}
		if _, err := v.verify(req, now); err == nil {
			t.Fatalf("expected replay rejection on second use of jti-001")
		}
	})

	cases := []struct {
		name    string
		build   func() *http.Request
		wantErr string
	}{
		{
			name: "missing attestation header",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationPoPHeader, "tok")
				return r
			},
			wantErr: "want exactly one",
		},
		{
			name: "duplicate attestation header",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Add(attestationHeader, "a")
				r.Header.Add(attestationHeader, "b")
				r.Header.Set(attestationPoPHeader, "p")
				return r
			},
			wantErr: "want exactly one",
		},
		{
			name: "wrong attestation typ",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", validExp, instPubJSON, "jwt", "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, aud, "j1", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "typ",
		},
		{
			name: "missing subject",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("   ", validExp, instPubJSON, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, aud, "j2", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "no sub",
		},
		{
			name: "missing exp",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", nil, instPubJSON, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, aud, "j3", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "no exp",
		},
		{
			name: "missing cnf jwk",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", validExp, nil, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, aud, "j4", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "cnf key",
		},
		{
			name: "private cnf jwk rejected",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", validExp, instPrivJSON, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, aud, "j5", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "not a valid public key",
		},
		{
			name: "pop signed by wrong key",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", validExp, instPubJSON, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(otherPriv, aud, "j6", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "pop signature",
		},
		{
			name: "pop wrong audience",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", validExp, instPubJSON, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, "https://wrong.example", "j7", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "pop claims",
		},
		{
			name: "pop missing iat",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", validExp, instPubJSON, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, aud, "j8", nil, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "no iat",
		},
		{
			name: "pop missing jti",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, aud, nil)
				r.Header.Set(attestationHeader, makeAtt("rt", validExp, instPubJSON, attestationTyp, "attester-1"))
				r.Header.Set(attestationPoPHeader, makePoP(instPriv, aud, "", validIat, validExp, attestationPoPTyp))
				return r
			},
			wantErr: "missing jti",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := newVerifier()
			if _, err := v.verify(tc.build(), now); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("verify err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestReplyProjectionsAndDigestP28(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("hello"))

	msgRaw := json.RawMessage(`{
		"role": "ROLE_AGENT",
		"messageId": "msg-1",
		"contextId": "ctx-1",
		"taskId": "task-1",
		"parts": [
			{"text": "Hello\r\nworld"},
			{"raw": "` + b64 + `"},
			{"url": "https://files.example/doc.txt?sig=secret#frag"},
			{"file": {"uri": "artifact:report-42"}},
			{"data": {"score": 100}}
		]
	}`)

	ev, err := projectMessageReplyEvent(msgRaw, "issuer-a")
	if err != nil {
		t.Fatalf("projectMessageReplyEvent: %v", err)
	}
	if ev.Kind != ReplyEventMessage || ev.MessageID != "msg-1" || ev.TaskID != "task-1" || ev.ContextID != "ctx-1" || ev.Sender != "issuer-a" {
		t.Fatalf("unexpected message event: %+v", ev)
	}
	if len(ev.Parts) != 5 {
		t.Fatalf("len(Parts) = %d, want 5", len(ev.Parts))
	}
	if ev.Parts[0].Kind != "text" || ev.Parts[0].Text != "Hello\nworld" {
		t.Fatalf("unexpected text part: %+v", ev.Parts[0])
	}
	if ev.Parts[1].Kind != "file" || !strings.HasPrefix(ev.Parts[1].Reference, "a2a-part:") {
		t.Fatalf("unexpected raw part: %+v", ev.Parts[1])
	}
	if ev.Parts[2].Kind != "file" || ev.Parts[2].Reference != "https://files.example/doc.txt" {
		t.Fatalf("unexpected url part (query/frag should be stripped): %+v", ev.Parts[2])
	}
	if ev.Parts[3].Kind != "file" || ev.Parts[3].Reference != "artifact:report-42" {
		t.Fatalf("unexpected legacy file part: %+v", ev.Parts[3])
	}
	if ev.Parts[4].Kind != "data" || !strings.HasPrefix(ev.Parts[4].Reference, "a2a-part:") {
		t.Fatalf("unexpected data part: %+v", ev.Parts[4])
	}
	if len(ev.Digest) != 64 {
		t.Fatalf("expected 64-hex sha256 digest, got %q", ev.Digest)
	}

	var parsed rpcResult
	if err := json.Unmarshal(msgRaw, &parsed); err != nil {
		t.Fatalf("unmarshal rpcResult: %v", err)
	}
	tr, err := messageReplyWithDigest(parsed, msgRaw)
	if err != nil {
		t.Fatalf("messageReplyWithDigest: %v", err)
	}
	if tr.ResultKind != "message" || !tr.Terminal || tr.State != TaskStateCompleted || tr.MessageDigest != ev.Digest {
		t.Fatalf("unexpected TaskResult: %+v", tr)
	}

	artRaw := json.RawMessage(`{
		"taskId": "task-2",
		"contextId": "ctx-2",
		"lastChunk": true,
		"artifact": {
			"artifactId": "art-9",
			"parts": [{"text": "done"}]
		}
	}`)
	artEv, err := projectArtifactReplyEvent(artRaw, "issuer-b")
	if err != nil {
		t.Fatalf("projectArtifactReplyEvent: %v", err)
	}
	if artEv.Kind != ReplyEventArtifact || artEv.ArtifactID != "art-9" || !artEv.LastChunk || len(artEv.Parts) != 1 {
		t.Fatalf("unexpected artifact event: %+v", artEv)
	}

	// Error cases
	if _, err := projectArtifactReplyEvent(json.RawMessage(`{"taskId":"","contextId":"c","artifact":{"artifactId":"a","parts":[{"text":"x"}]}}`), "s"); err == nil {
		t.Fatalf("expected invalid artifact identifier error")
	}
	if _, err := canonicalReplyDigest(nil); err == nil {
		t.Fatalf("expected malformed error for empty digest input")
	}
	if _, err := projectMessageResultParts(nil); err == nil {
		t.Fatalf("expected invalid part count error for empty parts")
	}
	if _, err := projectMessageResultParts([]json.RawMessage{json.RawMessage(`{"text":"a","raw":"` + b64 + `"}`)}); err == nil {
		t.Fatalf("expected ambiguous multi-kind part error")
	}
	if _, err := projectMessageResultParts([]json.RawMessage{json.RawMessage(`{"raw":"!!!not-base64!!!"}`)}); err == nil {
		t.Fatalf("expected invalid base64 error")
	}
	badRole := parsed
	badRole.Role = "ROLE_USER"
	if _, err := messageReply(badRole); !errors.Is(err, ErrAfterTransmit) {
		t.Fatalf("expected ErrAfterTransmit for non-agent role, got %v", err)
	}
}

func TestDelegationHelpersAndMethodsP28(t *testing.T) {
	errCodes := map[int]string{
		-32001: "TaskNotFoundError",
		-32002: "TaskNotCancelableError",
		-32003: "PushNotificationNotSupportedError",
		-32004: "UnsupportedOperationError",
		-32005: "ContentTypeNotSupportedError",
		-32006: "InvalidAgentResponseError",
		-32007: "ExtendedAgentCardNotConfiguredError",
		-32008: "ExtensionSupportRequiredError",
		-32009: "VersionNotSupportedError",
		-32600: "",
	}
	for code, want := range errCodes {
		if got := a2aErrorName(code); got != want {
			t.Errorf("a2aErrorName(%d) = %q, want %q", code, got, want)
		}
	}

	if !taskStateInterrupt(TaskStateInputReq) || !taskStateInterrupt(TaskStateAuthRequired) || taskStateInterrupt(TaskStateCompleted) {
		t.Fatalf("unexpected taskStateInterrupt results")
	}
	for _, st := range []TaskState{TaskStateCompleted, TaskStateFailed, TaskStateCanceled, TaskStateRejected} {
		if !taskStateTerminal(st) {
			t.Errorf("expected %q to be terminal", st)
		}
	}
	if taskStateTerminal(TaskStateWorking) {
		t.Errorf("expected working not to be terminal")
	}

	idCases := []struct {
		in   string
		want bool
	}{
		{"ok-id_1", true},
		{"", false},
		{" leading", false},
		{"has\nnewline", false},
		{"ctrl\x07bell", false},
		{strings.Repeat("a", 513), false},
	}
	for _, tc := range idCases {
		if got := validReplyIdentifier(tc.in); got != tc.want {
			t.Errorf("validReplyIdentifier(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	if got, ok := sanitizeMessageResultText("hi\x01there\r\nok"); !ok || got != "hithere\nok" {
		t.Fatalf("sanitizeMessageResultText = (%q, %v)", got, ok)
	}
	if _, ok := sanitizeMessageResultText("   "); ok {
		t.Fatalf("expected whitespace-only text to be rejected")
	}

	if ref, ok := sanitizeMessageResultReference("http://plain.example/x", "abc"); !ok || ref != "a2a-part:abc" {
		t.Fatalf("expected non-https URL to collapse to digest ref, got (%q, %v)", ref, ok)
	}
	if ref, ok := sanitizeMessageResultReference("urn:example:1", "abc"); !ok || ref != "urn:example:1" {
		t.Fatalf("expected urn ref preserved, got (%q, %v)", ref, ok)
	}
	if _, ok := sanitizeMessageResultReference("bad\nref", "abc"); ok {
		t.Fatalf("expected newline in reference to fail")
	}

	if err := requireHTTPS("https://agent.example/jwks.json"); err != nil {
		t.Errorf("requireHTTPS https: %v", err)
	}
	if err := requireHTTPS("http://127.0.0.1:8080/jwks.json"); err != nil {
		t.Errorf("requireHTTPS loopback: %v", err)
	}
	if err := requireHTTPS("http://agent.example/jwks.json"); err == nil {
		t.Errorf("expected requireHTTPS error for plain remote http")
	}

	if pushReservedIP(net.ParseIP("127.0.0.1")) {
		t.Errorf("expected loopback not reserved")
	}
	if !pushReservedIP(net.ParseIP("10.0.0.1")) || !pushReservedIP(net.ParseIP("169.254.169.254")) {
		t.Errorf("expected private/link-local IPs to be reserved")
	}
	if pushReservedIP(net.ParseIP("93.184.216.34")) {
		t.Errorf("expected public IP not reserved")
	}

	if !timeOfDate(nil).IsZero() {
		t.Errorf("expected zero time for nil NumericDate")
	}
	if lookupAnchorKey(nil, "k1") != nil {
		t.Errorf("expected nil key for nil set")
	}

	cur := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	rc := newReplayCache(5*time.Minute, func() time.Time { return cur })
	if !rc.admit("id-1", cur.Add(1*time.Minute)) {
		t.Fatalf("expected first admit true")
	}
	if rc.admit("id-1", cur.Add(1*time.Minute)) {
		t.Fatalf("expected replay false")
	}
	cur = cur.Add(2 * time.Minute)
	if !rc.admit("id-1", cur.Add(1*time.Minute)) {
		t.Fatalf("expected re-admit after tighter exp eviction")
	}
}

func TestTransportFetchCardAndJKUP28(t *testing.T) {
	var gotAccept, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/agent-card.json":
			gotAccept = r.Header.Get("Accept")
			gotAuth = r.Header.Get("X-Custom-Auth")
			w.Header().Set("Content-Type", "application/a2a+json")
			_, _ = w.Write([]byte(`{"name":"demo-agent"}`))
		case "/jwks.json":
			_, _ = w.Write([]byte(`{"keys":[]}`))
		case "/bad-jwks":
			_, _ = w.Write([]byte(`not-json`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := &Source{
		cfg:        config{wellKnownPath: "/.well-known/agent-card.json"},
		httpClient: srv.Client(),
		jkuHTTP:    srv.Client(),
	}

	body, err := s.fetchCardHTTP(context.Background(), agentSpec{
		Name:    "demo",
		URL:     srv.URL,
		Headers: map[string]string{"X-Custom-Auth": "token-val"},
	})
	if err != nil {
		t.Fatalf("fetchCardHTTP: %v", err)
	}
	if !strings.Contains(string(body), "demo-agent") {
		t.Fatalf("unexpected card body: %s", string(body))
	}
	if gotAccept != acceptCardMedia || gotAuth != "token-val" {
		t.Fatalf("headers Accept=%q X-Custom-Auth=%q", gotAccept, gotAuth)
	}

	if _, err := s.fetchCardHTTP(context.Background(), agentSpec{Name: "empty"}); err == nil {
		t.Fatalf("expected error for empty URL")
	}
	if _, err := s.fetchCardHTTP(context.Background(), agentSpec{Name: "missing", URL: srv.URL + "/missing/card.json"}); err == nil {
		t.Fatalf("expected error for 404 card")
	}

	if _, err := s.fetchJKU(context.Background(), "http://remote.example/jwks.json"); err == nil {
		t.Fatalf("expected requireHTTPS error for remote http jku")
	}
	set, err := s.fetchJKU(context.Background(), srv.URL+"/jwks.json")
	if err != nil || set == nil {
		t.Fatalf("fetchJKU loopback: set=%v err=%v", set, err)
	}
	if _, err := s.fetchJKU(context.Background(), srv.URL+"/bad-jwks"); err == nil {
		t.Fatalf("expected parse error for invalid jku json")
	}
	if _, err := s.fetchJKU(context.Background(), srv.URL+"/missing"); err == nil {
		t.Fatalf("expected http status error for 404 jku")
	}
}
