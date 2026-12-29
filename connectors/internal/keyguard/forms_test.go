// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package keyguard

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func marshalDER(t *testing.T, v any) []byte {
	t.Helper()
	der, err := asn1.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func marshalJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The structures below are written here, not taken from the code under test.

type testPrivateKeyInfo struct {
	Version   int
	Algorithm pkix.AlgorithmIdentifier
	Key       []byte
}

type testEncryptedKeyInfo struct {
	Algorithm pkix.AlgorithmIdentifier
	Data      []byte
}

type testContentInfo struct {
	Type    asn1.ObjectIdentifier
	Content []byte `asn1:"tag:0,explicit"`
}

type testPFX struct {
	Version  int
	AuthSafe testContentInfo
}

var (
	oidPBES2         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBES1         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 3}
	oidPBEWithSHA3DE = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 3}
	oidEd448         = asn1.ObjectIdentifier{1, 3, 101, 113}
	oidSHA256        = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidPKCS7Data     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidPKCS7Signed   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
)

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// jwks returns the private and the public JWK of a key of each type that has both.
func jwks(t *testing.T) (private, public map[string]map[string]any) {
	t.Helper()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecdhKey, err := ecKey.ECDH()
	if err != nil {
		t.Fatal(err)
	}
	point := ecdhKey.PublicKey().Bytes() // 4, x, y
	edPublic, edPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	public = map[string]map[string]any{
		"RSA": {"kty": "RSA", "n": b64url(rsaKey.N.Bytes()), "e": "AQAB", "kid": "one", "use": "sig", "alg": "RS256"},
		"EC":  {"kty": "EC", "crv": "P-256", "x": b64url(point[1:33]), "y": b64url(point[33:]), "kid": "two", "alg": "ES256"},
		"OKP": {"kty": "OKP", "crv": "Ed25519", "x": b64url(edPublic), "kid": "three", "use": "sig"},
	}
	private = map[string]map[string]any{}
	for kty, secret := range map[string]string{
		"RSA": b64url(rsaKey.D.Bytes()), "EC": b64url(ecdhKey.Bytes()), "OKP": b64url(edPrivate.Seed()),
	} {
		private[kty] = map[string]any{"d": secret}
		for name, value := range public[kty] {
			private[kty][name] = value
		}
	}
	// A key can be written with its primes and no exponent.
	private["RSA primes"] = map[string]any{"kty": "RSA", "n": public["RSA"]["n"], "e": "AQAB", "p": b64url(rsaKey.Primes[0].Bytes()), "q": b64url(rsaKey.Primes[1].Bytes())}
	private["oct"] = map[string]any{"kty": "oct", "k": b64url(randomBytes(t, 32)), "alg": "HS256"}
	return private, public
}

func TestIsPrivateKeyKnowsEveryForm(t *testing.T) {
	ed25519Key := func() []byte {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}()
	openssh := "openssh-key-v1\x00" + string(randomBytes(t, 200))
	putty := func(version string) string {
		return "PuTTY-User-Key-File-" + version + ": ssh-ed25519\r\nEncryption: none\r\nComment: a key\r\nPublic-Lines: 2\r\n" +
			base64.StdEncoding.EncodeToString(randomBytes(t, 51)) + "\r\nPrivate-Lines: 1\r\n" + base64.StdEncoding.EncodeToString(randomBytes(t, 32)) + "\r\n"
	}
	forms := map[string]string{
		"PuTTY 2":              putty("2"),
		"PuTTY 3":              putty("3"),
		"PuTTY on one line":    strings.ReplaceAll(putty("3"), "\r\n", " "),
		"OpenSSH body":         openssh,
		"Ed25519 in PKCS#8":    string(ed25519Key),
		"Ed448 in PKCS#8":      string(marshalDER(t, testPrivateKeyInfo{Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidEd448}, Key: randomBytes(t, 59)})),
		"PKCS#8 of version 2":  string(marshalDER(t, testPrivateKeyInfo{Version: 1, Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidEd448}, Key: randomBytes(t, 59)})),
		"encrypted, PBES2":     string(marshalDER(t, testEncryptedKeyInfo{Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidPBES2}, Data: randomBytes(t, 64)})),
		"encrypted, PBES1":     string(marshalDER(t, testEncryptedKeyInfo{Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidPBES1}, Data: randomBytes(t, 64)})),
		"encrypted, PKCS#12's": string(marshalDER(t, testEncryptedKeyInfo{Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidPBEWithSHA3DE}, Data: randomBytes(t, 64)})),
		"PKCS#12":              string(marshalDER(t, testPFX{Version: 3, AuthSafe: testContentInfo{Type: oidPKCS7Data, Content: randomBytes(t, 300)}})),
		"signed PKCS#12":       string(marshalDER(t, testPFX{Version: 3, AuthSafe: testContentInfo{Type: oidPKCS7Signed, Content: randomBytes(t, 300)}})),
	}
	private, public := jwks(t)
	for kty, key := range private {
		forms["JWK "+kty] = marshalJSON(t, key)
	}
	forms["a JWK set"] = marshalJSON(t, map[string]any{"keys": []any{public["RSA"], private["EC"]}})
	for form, key := range forms {
		wrapped := base64.StdEncoding.EncodeToString([]byte(key))
		wrapped = wrapped[:40] + "\n" + wrapped[40:]
		for how, value := range map[string]string{
			"as it is":     key,
			"base64":       base64.StdEncoding.EncodeToString([]byte(key)),
			"base64url":    b64url([]byte(key)),
			"base64 lines": wrapped,
		} {
			if !IsPrivateKey(value) {
				t.Errorf("%s, %s: IsPrivateKey = false, want true", form, how)
			}
			if !headerHasKey("Bearer "+value) || !headerHasKey("Basic "+base64.StdEncoding.EncodeToString([]byte("user:"+value))) {
				t.Errorf("%s, %s: a header with it is sent", form, how)
			}
		}
	}
}

// What a service does take, or a public key, is never refused.
func TestOtherValuesAreNotPrivateKeys(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "client"}, NotAfter: time.Now().Add(time.Hour)}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := ecdsa.SignASN1(rand.Reader, key, randomBytes(t, 32))
	if err != nil {
		t.Fatal(err)
	}
	claims := marshalJSON(t, map[string]any{"iss": "https://issuer.example.com", "sub": "service", "k": b64url(randomBytes(t, 32))})
	private, public := jwks(t)
	jwt := func(header any) string {
		return b64url([]byte(marshalJSON(t, header))) + "." + b64url([]byte(claims)) + "." + b64url(randomBytes(t, 64))
	}
	b64 := base64.StdEncoding.EncodeToString
	values := map[string]string{
		"empty":                  "",
		"a JWT":                  jwt(map[string]any{"alg": "RS256", "typ": "JWT", "kid": "one"}),
		"a DPoP proof":           jwt(map[string]any{"alg": "ES256", "typ": "dpop+jwt", "jwk": public["EC"]}),
		"an opaque token":        b64url(randomBytes(t, 48)),
		"a long opaque token":    b64(randomBytes(t, 900)),
		"a 32-byte key":          b64(randomBytes(t, 32)),
		"a 64-byte key":          b64(randomBytes(t, 64)),
		"a hex key":              strings.Repeat("0123456789abcdef", 8),
		"an Anthropic key":       "sk-ant-" + "api03-" + b64url(randomBytes(t, 70)) + "-AA",
		"an OpenAI key":          "sk-" + "proj-" + b64url(randomBytes(t, 110)),
		"a GitHub token":         "ghp_" + strings.Repeat("a1B2c3", 6),
		"a GitHub fine token":    "github_pat_" + strings.Repeat("a1B2c3", 13),
		"a Slack token":          "xoxb-" + "123456789012-123456789012-" + strings.Repeat("a", 24),
		"a Google key":           "AIza" + strings.Repeat("a1B2c", 7),
		"a password":             "correct horse battery staple: 30 kty d p q",
		"a SigV4 header":         "AWS4-HMAC-SHA256 Credential=EXAMPLE/20261225/eu-west-1/bedrock/aws4_request, SignedHeaders=host, Signature=" + strings.Repeat("0a", 32),
		"a public OpenSSH key":   "ssh-ed25519 " + b64(append([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"), randomBytes(t, 32)...)) + " person@host",
		"a public key's DER":     b64(spki),
		"a public key's PKCS#1":  b64(x509.MarshalPKCS1PublicKey(&rsaKey.PublicKey)),
		"a public key's PEM":     string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki})),
		"a certificate's DER":    b64(certificate),
		"a certificate's PEM":    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate})),
		"a signature":            b64(signature),
		"a digest of a document": b64(marshalDER(t, testEncryptedKeyInfo{Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidSHA256}, Data: randomBytes(t, 32)})),
		"signed data":            b64(marshalDER(t, testContentInfo{Type: oidPKCS7Signed, Content: randomBytes(t, 300)})),
		"PKCS#7 of version 1":    b64(marshalDER(t, testPFX{Version: 1, AuthSafe: testContentInfo{Type: oidPKCS7Data, Content: randomBytes(t, 300)}})),
		"a PFX of another type":  b64(marshalDER(t, testPFX{Version: 3, AuthSafe: testContentInfo{Type: oidSHA256, Content: randomBytes(t, 300)}})),
		"a public JWK set":       marshalJSON(t, map[string]any{"keys": []any{public["RSA"], public["EC"], public["OKP"]}}),
		"a JSON payload":         `{"kty":"note","d":"` + b64url(randomBytes(t, 32)) + `","k":"` + b64url(randomBytes(t, 32)) + `"}`,
		"short JSON members":     `{"kty":"RSA","d":"1","p":"2","q":"3"}`,
		"a JWK inside JSON":      marshalJSON(t, map[string]any{"document": private["EC"]}),
		"JSON of another shape":  `{"kty":7,"d":[1,2],"keys":"none"}`,
		"half a JSON":            `{"kty":"RSA","d":"`,
		"a page about PuTTY":     "PuTTY-User-Key-File-format.md",
		"a page about OpenSSH":   "openssh-key-v1.md",
	}
	for kty, key := range public {
		values["public JWK "+kty] = marshalJSON(t, key)
		values["public JWK "+kty+" in base64"] = b64([]byte(marshalJSON(t, key)))
	}
	for name, value := range values {
		if IsPrivateKey(value) || headerHasKey("Bearer "+value) || headerHasKey("Basic "+b64([]byte("user:"+value))) {
			t.Errorf("%s is refused as a private key", name)
		}
	}
	for n := 1; n <= 2000; n++ {
		if token := randomBytes(t, n); IsPrivateKey(b64(token)) || IsPrivateKey(string(token)) {
			t.Fatalf("%d random bytes are refused as a private key: %x", n, token)
		}
	}
}

// net/http writes the Basic header of a URL's user after the callers that ask Check have asked.
func TestCheckLooksAtTheUserOfTheURL(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(marshalDER(t, testPrivateKeyInfo{Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidEd448}, Key: randomBytes(t, 59)}))
	for name, tc := range map[string]struct {
		user *url.Userinfo
		want error
	}{
		"nobody":                {nil, nil},
		"a password":            {url.UserPassword("user", "a password"), nil},
		"a user":                {url.User("token"), nil},
		"a key as password":     {url.UserPassword("user", key), ErrPrivateKey},
		"a key as the user":     {url.User(key), ErrPrivateKey},
		"a PEM as the password": {url.UserPassword("user", "-----BEGIN PRIVATE "+"KEY-----"), ErrPrivateKey},
	} {
		target := url.URL{Scheme: "https", Host: "upstream.example.com", Path: "/mcp", User: tc.user}
		// Written and read again, as it is stored.
		req, err := http.NewRequest(http.MethodPost, target.String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := Check(req); !errors.Is(err, tc.want) {
			t.Errorf("%s: Check = %v, want %v", name, err, tc.want)
		}
	}
}

// An OAuth client sends its secret in the form, or as a form writes it in the Basic header.
func TestCheckLooksAtTheClientSecretOfAForm(t *testing.T) {
	_, pkcs8, der := rsaPEM(t, 2048)
	for name, tc := range map[string]struct {
		field, value string
		want         error
	}{
		"a secret":             {"client_secret", "a~client.secret", nil},
		"a PEM":                {"client_secret", pkcs8, ErrPrivateKey},
		"base64":               {"client_secret", base64.StdEncoding.EncodeToString(der), ErrPrivateKey},
		"a message with a key": {"Body", pkcs8, nil},
	} {
		text := url.Values{"grant_type": {"client_credentials"}, tc.field: {tc.value}}.Encode()
		req, err := http.NewRequest(http.MethodPost, "https://login.example.com/token", strings.NewReader(text))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
		if err := Check(req); !errors.Is(err, tc.want) {
			t.Errorf("%s in the form: Check = %v, want %v", name, err, tc.want)
		}
		if left, err := io.ReadAll(req.Body); err != nil || string(left) != text {
			t.Errorf("%s: %d bytes are left to send and %v, want the %d of the form", name, len(left), err, len(text))
		}
		if tc.field != "client_secret" {
			continue
		}
		req.Header.Del("Content-Type")
		req.SetBasicAuth("client", url.QueryEscape(tc.value))
		if err := Check(req); !errors.Is(err, tc.want) {
			t.Errorf("%s in the Basic header: Check = %v, want %v", name, err, tc.want)
		}
	}
}

// The refusal is one for a caller that asks whether the credential was refused, as well as text
// for a person.
func TestTheRefusalSaysTheCredentialWasRefused(t *testing.T) {
	var refused interface{ CredentialRefused() bool }
	wrapped := &url.Error{Op: "Get", URL: "https://directory.example.com", Err: ErrPrivateKey}
	if !errors.As(wrapped, &refused) || !refused.CredentialRefused() {
		t.Error("the refusal does not say that the credential was refused")
	}
	var public *contentsource.PublicError
	if !errors.As(wrapped, &public) || !strings.HasPrefix(public.Text, "a private key is never sent") {
		t.Errorf("the refusal has no text for a person: %v", public)
	}
}
