// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewDKIMSignerValidationAndKeyFormats(t *testing.T) {
	rsaKey := genKey(t)
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey(rsa): %v", err)
	}
	pkcs8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER}))

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	ecPKCS8DER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey(ec): %v", err)
	}
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPKCS8DER}))

	badDERPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not-a-valid-der-key")}))

	tests := []struct {
		name     string
		domain   string
		selector string
		pemKey   string
		wantNil  bool
		wantErr  string
	}{
		{
			name:     "empty key disables signing",
			domain:   "acme.io",
			selector: "s1",
			pemKey:   "   \n\t  ",
			wantNil:  true,
		},
		{
			name:     "missing domain errors",
			domain:   "",
			selector: "s1",
			pemKey:   pkcs8PEM,
			wantErr:  "domain",
		},
		{
			name:     "missing selector errors",
			domain:   "acme.io",
			selector: "",
			pemKey:   pkcs8PEM,
			wantErr:  "selector",
		},
		{
			name:     "invalid PEM errors",
			domain:   "acme.io",
			selector: "s1",
			pemKey:   "not pem data",
			wantErr:  "not valid PEM",
		},
		{
			name:     "corrupt DER errors",
			domain:   "acme.io",
			selector: "s1",
			pemKey:   badDERPEM,
			wantErr:  "parse private key",
		},
		{
			name:     "non-RSA PKCS#8 key errors",
			domain:   "acme.io",
			selector: "s1",
			pemKey:   ecPEM,
			wantErr:  "not RSA",
		},
		{
			name:     "valid PKCS#8 RSA key succeeds",
			domain:   "acme.io",
			selector: "s2",
			pemKey:   pkcs8PEM,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			signer, err := newDKIMSigner(tc.domain, tc.selector, tc.pemKey)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("newDKIMSigner() err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("newDKIMSigner() unexpected error: %v", err)
			}
			if tc.wantNil {
				if signer != nil {
					t.Fatalf("newDKIMSigner() = %+v, want nil", signer)
				}
				return
			}
			if signer == nil || signer.domain != tc.domain || signer.selector != tc.selector {
				t.Fatalf("unexpected signer: %+v", signer)
			}
			sig, err := signer.sign([]header{{name: "From", value: "a@acme.io"}, {name: "Subject", value: "Hi"}}, []byte("hello\r\n"), time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatalf("sign(): %v", err)
			}
			if !strings.Contains(sig, "d=acme.io; s=s2;") || !strings.Contains(sig, "h=From:Subject;") {
				t.Errorf("unexpected DKIM-Signature value: %q", sig)
			}
		})
	}
}

func TestCanonicalizeHeaderRelaxed(t *testing.T) {
	tests := []struct {
		name  string
		hName string
		hVal  string
		want  string
	}{
		{
			name:  "lowercases name and trims surrounding whitespace",
			hName: "  Subject  ",
			hVal:  "  Hello   World  ",
			want:  "subject:Hello World",
		},
		{
			name:  "unfolds CRLF and collapses tabs and spaces",
			hName: "List-Unsubscribe",
			hVal:  " <https://a.example>,\r\n\t  <mailto:u@a.example> \r\n",
			want:  "list-unsubscribe:<https://a.example>, <mailto:u@a.example>",
		},
		{
			name:  "strips stray CR and LF",
			hName: "X-Test",
			hVal:  "a\nb\rc\t\td",
			want:  "x-test:abc d",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := canonicalizeHeaderRelaxed(tc.hName, tc.hVal); got != tc.want {
				t.Errorf("canonicalizeHeaderRelaxed(%q, %q) = %q, want %q", tc.hName, tc.hVal, got, tc.want)
			}
		})
	}
}

func TestCanonicalizeBodyRelaxed(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "empty body canonicalizes to single CRLF",
			body: "",
			want: "\r\n",
		},
		{
			name: "whitespace-only lines canonicalize to single CRLF",
			body: "   \t \r\n\r\n  \n",
			want: "\r\n",
		},
		{
			name: "collapses intra-line WSP, trims trailing WSP, strips trailing blank lines",
			body: "hello \t  world  \r\nsecond\t\tline \n\n\r\n",
			want: "hello world\r\nsecond line\r\n",
		},
		{
			name: "preserves internal empty line and normalizes lone CR",
			body: "line1\r\rline2  ",
			want: "line1\r\n\r\nline2\r\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(canonicalizeBodyRelaxed([]byte(tc.body))); got != tc.want {
				t.Errorf("canonicalizeBodyRelaxed(%q) = %q, want %q", tc.body, got, tc.want)
			}
		})
	}
}

func TestPresentSignedHeadersAndCollapseWSP(t *testing.T) {
	in := []header{
		{name: "X-Ignored", value: "nope"},
		{name: "subject", value: "Alert"},
		{name: "From", value: "alerts@acme.io"},
		{name: "List-Unsubscribe", value: "<https://acme.io/u>"},
	}
	present := presentSignedHeaders(in)
	gotNames := headerNames(present)
	wantNames := []string{"From", "subject", "List-Unsubscribe"}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Errorf("presentSignedHeaders names = %v, want %v", gotNames, wantNames)
	}

	if got := collapseWSP("a \t \t b\tc   d"); got != "a b c d" {
		t.Errorf("collapseWSP() = %q, want %q", got, "a b c d")
	}
}
