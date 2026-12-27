// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/awssig"
	"github.com/olivaresai/olivares/connectors/internal/boundedhttp"
	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/netbind"
)

const (
	// maxSigV4BodyBytes bounds the request body buffered into memory to compute the
	// AWS SigV4 SHA-256 payload hash (matches maxProxyRequestBody / 16 MiB).
	maxSigV4BodyBytes int64 = 16 << 20

	defaultSigV4DialTimeout         = 30 * time.Second
	defaultSigV4TLSHandshakeTimeout = 10 * time.Second
)

// ErrSigV4BodyTooLarge is returned when a request body exceeds maxSigV4BodyBytes
// before AWS SigV4 signing.
var ErrSigV4BodyTooLarge = errors.New("claudeapi: sigv4 request body exceeds maximum size")

// newDefaultSigV4Client returns a hardened fallback HTTP client isolated from
// http.DefaultClient and http.DefaultTransport: bounded dial and TLS timeouts
// (NewSigV4Doer ends a stalled call), plus fail-closed redirect refusal so SigV4
// Authorization and session-token headers are never replayed to a redirect target.
func newDefaultSigV4Client() *http.Client {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = netbind.WrapOutboundTransport(&http.Transport{})
	}
	tr.DialContext = (&net.Dialer{
		Timeout:   defaultSigV4DialTimeout,
		KeepAlive: 30 * time.Second,
	}).DialContext
	tr.TLSHandshakeTimeout = defaultSigV4TLSHandshakeTimeout
	tr.IdleConnTimeout = 90 * time.Second
	tr.ExpectContinueTimeout = 1 * time.Second
	tr = netbind.WrapOutboundTransport(tr)

	return &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// sigV4Doer signs each outbound request with AWS Signature Version 4 before delegating
// to an inner transport. It is the forward transport for the Claude-Platform-on-AWS
// surface (service aws-external-anthropic), where the inference plane authenticates with
// SigV4 + IAM rather than an x-api-key (surfaces.go). It reads a bounded request body to
// compute the SigV4 payload hash and restores it so the inner client re-sends it intact;
// it strips any x-api-key header (that surface does not use one) so an empty key never
// rides along. Credentials live only in memory and are never logged (docs/SECURITY-HARDENING.md).
type sigV4Doer struct {
	inner   modelprovider.Doer
	creds   awssig.Creds
	service string
	region  string
	now     func() time.Time
}

// NewSigV4Doer returns a Doer that SigV4-signs every request for (service, region) with
// the given credentials, then delegates to inner (nil ⇒ hardened default HTTP client).
// An inner *http.Client without a Timeout ends a stalled call (boundedhttp).
// akid/secret are the AWS access key id / secret; token is the optional STS session token.
// It is the seam the composition root wires for a Claude-Platform-on-AWS proxy —
// the AGPL side passes plain strings so it need not import this connector's internal signer.
func NewSigV4Doer(inner modelprovider.Doer, akid, secret, token, service, region string, now func() time.Time) modelprovider.Doer {
	if now == nil {
		now = time.Now
	}
	if inner == nil {
		inner = newDefaultSigV4Client()
	}
	if c, ok := inner.(*http.Client); ok && c.Timeout <= 0 {
		limited := *c
		limited.Transport = boundedhttp.StallTransport(c.Transport)
		inner = &limited
	}
	return &sigV4Doer{
		inner:   inner,
		creds:   awssig.Creds{AKID: akid, Secret: secret, Token: token},
		service: service,
		region:  region,
		now:     now,
	}
}

func (d *sigV4Doer) Do(req *http.Request) (*http.Response, error) {
	if err := keyguard.Check(req); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	var body []byte
	if req.Body != nil {
		if req.ContentLength > maxSigV4BodyBytes {
			_ = req.Body.Close()
			return nil, fmt.Errorf("%w (%d bytes)", ErrSigV4BodyTooLarge, maxSigV4BodyBytes)
		}
		b, err := io.ReadAll(io.LimitReader(req.Body, maxSigV4BodyBytes+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > maxSigV4BodyBytes {
			return nil, fmt.Errorf("%w (%d bytes)", ErrSigV4BodyTooLarge, maxSigV4BodyBytes)
		}
		body = b
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.ContentLength = int64(len(body))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	}
	// This surface authenticates with SigV4, not an Anthropic key: drop any x-api-key so
	// an empty/foreign key header never travels with the signed request.
	req.Header.Del("x-api-key")
	awssig.Sign(req, body, d.service, d.region, d.creds, d.now())
	inner := d.inner
	if inner == nil {
		inner = newDefaultSigV4Client()
	}
	return inner.Do(req)
}
