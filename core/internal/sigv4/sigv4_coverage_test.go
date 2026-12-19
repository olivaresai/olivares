// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sigv4

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSignDeterministicAndHeaderContracts(t *testing.T) {
	baseTime := time.Date(2026, 7, 15, 14, 22, 33, 0, time.FixedZone("UTC+2", 2*3600))
	body := []byte(`{"KeyId":"alias/olivares-audit"}`)

	cases := []struct {
		name             string
		method           string
		rawURL           string
		explicitHost     string
		contentType      string
		target           string
		creds            Credentials
		wantSignedHeader string
		wantTokenHeader  string
		wantCanonURI     string
		wantCanonHost    string
	}{
		{
			name:             "without session token and empty path",
			method:           http.MethodPost,
			rawURL:           "https://kms.us-east-1.amazonaws.com",
			contentType:      "application/x-amz-json-1.1",
			target:           "TrentService.Sign",
			creds:            Credentials{AccessKeyID: "AKIA" + "EXAMPLE123456", SecretAccessKey: "example-secret-key"},
			wantSignedHeader: "content-type;host;x-amz-date;x-amz-target",
			wantTokenHeader:  "",
			wantCanonURI:     "/",
			wantCanonHost:    "kms.us-east-1.amazonaws.com",
		},
		{
			name:         "with session token and explicit req.Host",
			method:       http.MethodPost,
			rawURL:       "https://127.0.0.1:4566/v1/sign",
			explicitHost: "kms.eu-west-1.amazonaws.com",
			contentType:  "  application/x-amz-json-1.1  ",
			target:       "TrentService.GenerateDataKey",
			creds: Credentials{
				AccessKeyID:     "ASIA" + "EXAMPLE123456",
				SecretAccessKey: "example-temp-secret",
				SessionToken:    "example-" + "session-token-value",
			},
			wantSignedHeader: "content-type;host;x-amz-date;x-amz-security-token;x-amz-target",
			wantTokenHeader:  "example-" + "session-token-value",
			wantCanonURI:     "/v1/sign",
			wantCanonHost:    "kms.eu-west-1.amazonaws.com",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, tc.rawURL, bytes.NewReader(body))
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			if tc.explicitHost != "" {
				req.Host = tc.explicitHost
			}
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("X-Amz-Target", tc.target)

			origURL := req.URL.String()
			Sign(req, body, "kms", "us-east-1", tc.creds, baseTime)

			if req.URL.String() != origURL {
				t.Fatalf("URL mutated: got %q, want %q", req.URL.String(), origURL)
			}
			if got := req.Header.Get("X-Amz-Date"); got != "20260715T122233Z" {
				t.Fatalf("X-Amz-Date = %q, want %q", got, "20260715T122233Z")
			}
			if got := req.Header.Get("X-Amz-Security-Token"); got != tc.wantTokenHeader {
				t.Fatalf("X-Amz-Security-Token = %q, want %q", got, tc.wantTokenHeader)
			}

			// Independently derive expected SigV4 Authorization header.
			wantSig := referenceSignature(
				tc.method,
				tc.wantCanonURI,
				req.URL.RawQuery,
				tc.wantCanonHost,
				strings.Join(strings.Fields(tc.contentType), " "),
				tc.target,
				"20260715T122233Z",
				"20260715",
				"us-east-1",
				"kms",
				tc.creds,
				body,
			)
			wantAuth := "AWS4-HMAC-SHA256 Credential=" + tc.creds.AccessKeyID + "/20260715/us-east-1/kms/aws4_request" +
				", SignedHeaders=" + tc.wantSignedHeader +
				", Signature=" + wantSig

			if got := req.Header.Get("Authorization"); got != wantAuth {
				t.Fatalf("Authorization =\n%s\nwant:\n%s", got, wantAuth)
			}
		})
	}
}

func TestSignSensitivityToInputs(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	creds := Credentials{AccessKeyID: "AKIA" + "EXAMPLE123456", SecretAccessKey: "example-secret-key"}

	signOnce := func(body []byte, region, service string, t0 time.Time, c Credentials) string {
		req, err := http.NewRequest(http.MethodPost, "https://kms.us-east-1.amazonaws.com/", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.1")
		req.Header.Set("X-Amz-Target", "TrentService.Sign")
		Sign(req, body, service, region, c, t0)
		return req.Header.Get("Authorization")
	}

	base := signOnce([]byte(`{"a":1}`), "us-east-1", "kms", now, creds)
	if again := signOnce([]byte(`{"a":1}`), "us-east-1", "kms", now, creds); again != base {
		t.Fatalf("Sign is not deterministic: %q != %q", again, base)
	}
	if diffBody := signOnce([]byte(`{"a":2}`), "us-east-1", "kms", now, creds); diffBody == base {
		t.Fatal("different body produced identical signature")
	}
	if diffRegion := signOnce([]byte(`{"a":1}`), "eu-west-1", "kms", now, creds); diffRegion == base {
		t.Fatal("different region produced identical signature")
	}
	if diffService := signOnce([]byte(`{"a":1}`), "us-east-1", "sts", now, creds); diffService == base {
		t.Fatal("different service produced identical signature")
	}
	if diffTime := signOnce([]byte(`{"a":1}`), "us-east-1", "kms", now.Add(time.Second), creds); diffTime == base {
		t.Fatal("different timestamp produced identical signature")
	}
	altCreds := creds
	altCreds.SecretAccessKey = "different-secret-key"
	if diffKey := signOnce([]byte(`{"a":1}`), "us-east-1", "kms", now, altCreds); diffKey == base {
		t.Fatal("different secret key produced identical signature")
	}
}

func TestCanonicalURIAndSigningKeyVector(t *testing.T) {
	if got := canonicalURI(""); got != "/" {
		t.Fatalf("canonicalURI(\"\") = %q, want \"/\"", got)
	}
	if got := canonicalURI("/foo/bar"); got != "/foo/bar" {
		t.Fatalf("canonicalURI(\"/foo/bar\") = %q, want \"/foo/bar\"", got)
	}

	// Verify signingKey matches the standard 4-step AWS4 HMAC chain.
	got := signingKey("wJalrXUt"+"nFEMI/K7MDENG+"+"bPxRfiCYEXAMPLEKEY", "20120215", "us-east-1", "iam")
	want := "f4780e2d9f65fa895f9c67b32ce1baf0b0d8a43505a000a1a9e090d414db404d"
	if hex.EncodeToString(got) != want {
		t.Fatalf("signingKey = %s, want %s", hex.EncodeToString(got), want)
	}
}

func referenceSignature(
	method, uri, rawQuery, host, contentType, target, amzDate, shortDate, region, service string,
	creds Credentials,
	body []byte,
) string {
	var canonHeaders strings.Builder
	canonHeaders.WriteString("content-type:" + contentType + "\n")
	canonHeaders.WriteString("host:" + host + "\n")
	canonHeaders.WriteString("x-amz-date:" + amzDate + "\n")
	signed := "content-type;host;x-amz-date;x-amz-target"
	if creds.SessionToken != "" {
		canonHeaders.WriteString("x-amz-security-token:" + creds.SessionToken + "\n")
		signed = "content-type;host;x-amz-date;x-amz-security-token;x-amz-target"
	}
	canonHeaders.WriteString("x-amz-target:" + target + "\n")

	bodySum := sha256.Sum256(body)
	canonReq := strings.Join([]string{
		method,
		uri,
		rawQuery,
		canonHeaders.String(),
		signed,
		hex.EncodeToString(bodySum[:]),
	}, "\n")
	canonSum := sha256.Sum256([]byte(canonReq))
	scope := shortDate + "/" + region + "/" + service + "/aws4_request"
	sts := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(canonSum[:]),
	}, "\n")

	mac := func(k, m []byte) []byte {
		h := hmac.New(sha256.New, k)
		h.Write(m)
		return h.Sum(nil)
	}
	kDate := mac([]byte("AWS4"+creds.SecretAccessKey), []byte(shortDate))
	kRegion := mac(kDate, []byte(region))
	kService := mac(kRegion, []byte(service))
	kSigning := mac(kService, []byte("aws4_request"))
	return hex.EncodeToString(mac(kSigning, []byte(sts)))
}
