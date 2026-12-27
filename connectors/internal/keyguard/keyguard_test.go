// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package keyguard

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func rsaPEM(t *testing.T, bits int) (pkcs1, pkcs8 string, der []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	der, err = x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs1 = string(pem.EncodeToMemory(&pem.Block{Type: "RSA " + "PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	pkcs8 = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE " + "KEY", Bytes: der}))
	return pkcs1, pkcs8, der
}

func TestAPrivateKeyNeverLeaves(t *testing.T) {
	pkcs1, pkcs8, der := rsaPEM(t, 2048)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalECPrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{
		"PKCS#1 PEM":              pkcs1,
		"PKCS#8 PEM":              pkcs8,
		"PEM on one line":         strings.ReplaceAll(pkcs8, "\n", " "),
		"PEM with escaped breaks": strings.ReplaceAll(pkcs8, "\n", `\n`),
		"base64 of the PEM":       base64.StdEncoding.EncodeToString([]byte(pkcs8)),
		"base64 of the DER":       base64.StdEncoding.EncodeToString(der),
		"base64url of the DER":    base64.RawURLEncoding.EncodeToString(der),
		"base64 of an EC key":     base64.StdEncoding.EncodeToString(ecDER),
	}
	var reached int
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ }))
	defer srv.Close()
	client := &http.Client{Transport: Transport(nil)}
	places := map[string]func(*http.Request, string){
		"Bearer":  func(r *http.Request, key string) { r.Header.Set("Authorization", "Bearer "+key) },
		"Basic":   func(r *http.Request, key string) { r.SetBasicAuth("user", key) },
		"api-key": func(r *http.Request, key string) { r.Header.Set("api-key", key) },
		"query":   func(r *http.Request, key string) { r.URL.RawQuery = url.Values{"key": {key}}.Encode() },
		"path": func(r *http.Request, key string) {
			r.URL.Path, r.URL.RawPath = "/bot/"+key+"/send", "/bot/"+url.PathEscape(key)+"/send"
		},
	}
	for form, key := range keys {
		for place, put := range places {
			t.Run(form+" as "+place, func(t *testing.T) {
				req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				put(req, key)
				resp, err := client.Do(req)
				if err == nil {
					_ = resp.Body.Close()
				}
				if !errors.Is(err, ErrPrivateKey) {
					t.Errorf("error = %v, want ErrPrivateKey", err)
				}
			})
		}
	}
	if reached != 0 {
		t.Errorf("%d requests with a private key reached the server", reached)
	}
}

func TestOtherCredentialsAndDocumentsPass(t *testing.T) {
	_, pkcs8, _ := rsaPEM(t, 2048)
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
	}))
	defer srv.Close()
	for _, value := range []string{
		"Bearer " + strings.Repeat("eyJhbGciOiJSUzI1NiJ9", 20) + "." + strings.Repeat("a", 400) + ".sig",
		"Bearer " + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("opaque token ", 90))),
		"Basic " + base64.StdEncoding.EncodeToString([]byte("user:password")),
		"Bearer short",
	} {
		// A document a person asks a model about may hold a key; that is theirs to send.
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/a?b=c", strings.NewReader(pkcs8))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", value)
		resp, err := DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%.20s: %v", value, err)
		}
		_ = resp.Body.Close()
	}
	if len(bodies) != 4 || bodies[0] != pkcs8 {
		t.Errorf("the server got %d requests, want 4 with the body as sent", len(bodies))
	}
}

// A document may be about private keys: its name in a URL is not one.
func TestADocumentNamedAfterPrivateKeysPasses(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { paths = append(paths, r.URL.Path) }))
	defer srv.Close()
	const name = "docs/PRIVATE KEY POLICY.md"
	encoded := base64.RawURLEncoding.EncodeToString([]byte("a long folder name before the document/" + name))
	for _, target := range []string{
		"/bucket/" + (&url.URL{Path: name}).EscapedPath(),
		"/bucket/" + url.PathEscape("WHEN TO BEGIN PRIVATE KEY ROTATION.md"),
		"/items/" + encoded,
		"/bucket?" + url.Values{"prefix": {name}}.Encode(),
		"/items?" + url.Values{"id": {encoded}}.Encode(),
	} {
		resp, err := DefaultClient.Get(srv.URL + target)
		if err != nil {
			t.Errorf("%s: %v", target, err)
			continue
		}
		_ = resp.Body.Close()
	}
	if len(paths) != 5 || paths[0] != "/bucket/"+name {
		t.Errorf("the server was asked for %q, want five documents", paths)
	}
}

func TestParseRSA(t *testing.T) {
	pkcs1, pkcs8, der := rsaPEM(t, 2048)
	for form, key := range map[string]string{
		"PKCS#1":            pkcs1,
		"PKCS#8":            "\n" + pkcs8 + "\n",
		"escaped breaks":    strings.ReplaceAll(pkcs8, "\n", `\n`),
		"base64 of the PEM": base64.StdEncoding.EncodeToString([]byte(pkcs8)),
		"base64 of the DER": base64.StdEncoding.EncodeToString(der),
	} {
		if _, err := ParseRSA(key); err != nil {
			t.Errorf("%s: %v", form, err)
		}
	}

	short, _, _ := rsaPEM(t, 1024)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ key, want string }{
		"a passphrase":   {strings.ReplaceAll(pkcs8, "PRIVATE KEY", "ENCRYPTED "+"PRIVATE KEY"), "passphrase"},
		"a short key":    {short, "2048"},
		"an EC key":      {string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE " + "KEY", Bytes: ecDER})), "not an RSA key"},
		"half a key":     {pkcs8[:200], "not a complete PEM"},
		"something else": {"a-token", "not a PEM"},
	} {
		_, err := ParseRSA(tc.key)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "MII") {
			t.Errorf("%s: the error shows the key", name)
		}
	}
}
