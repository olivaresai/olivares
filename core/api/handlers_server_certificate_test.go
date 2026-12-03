// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/secure"
)

// Settings › Server address › Certificate over REST: an administrator past the step-up uploads the
// company's certificate and it is served; anyone else is refused, an invalid upload changes nothing,
// and the private key never comes back.

const certHost = "ai.corp.example"

type corpPKI struct {
	root, inter *x509.Certificate
	interKey    crypto.Signer
}

func corpKey(t *testing.T) crypto.Signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func corpIssue(t *testing.T, tmpl, parent *x509.Certificate, pub crypto.PublicKey, signer crypto.Signer) *x509.Certificate {
	t.Helper()
	tmpl.SerialNumber, _ = rand.Int(rand.Reader, big.NewInt(1<<62))
	if parent == nil {
		parent = tmpl
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c
}

func newCorpPKI(t *testing.T) corpPKI {
	t.Helper()
	now := time.Now()
	rootKey, interKey := corpKey(t), corpKey(t)
	ca := func(cn string) *x509.Certificate {
		return &x509.Certificate{Subject: pkix.Name{CommonName: cn}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * 365 * time.Hour),
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	}
	root := corpIssue(t, ca("Corp Root CA"), nil, rootKey.Public(), rootKey)
	return corpPKI{root: root, inter: corpIssue(t, ca("Corp Issuing CA"), root, interKey.Public(), rootKey), interKey: interKey}
}

// upload is a chain (leaf, intermediate, root) for names and the PEM key of its leaf.
func (p corpPKI) upload(t *testing.T, names ...string) (chain, key string) {
	t.Helper()
	k := corpKey(t)
	leaf := corpIssue(t, &x509.Certificate{Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}, p.inter, k.Public(), p.interKey)
	for _, c := range []*x509.Certificate{leaf, p.inter, p.root} {
		chain += string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	return chain, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// certHarness serves the engine's own pair from a temporary directory, as serve does.
func certHarness(t *testing.T, host string, deployment bool) (*harness, string, string) {
	t.Helper()
	return certHarnessOpts(t, host, deployment, nil)
}

func certHarnessOpts(t *testing.T, host string, deployment bool, configure func(*api.Options)) (*harness, string, string) {
	t.Helper()
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, _, err := secure.EnsureTLSCertForHost(cert, key, host, false); err != nil {
		t.Fatal(err)
	}
	loader, err := secure.NewCertificateLoader(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarnessOpts(t, configure)
	h.srv.SetServerCertificate(api.TLSFilesCertificateControl(loader, cert, key, func() string { return host }, deployment))
	return h, cert, key
}

func readBoth(t *testing.T, cert, key string) []byte {
	t.Helper()
	a, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	return append(a, b...)
}

func TestServerCertificateChangesNeedAnAdministratorPastTheStepUp(t *testing.T) {
	h, cert, key := certHarness(t, certHost, false)
	before := readBoth(t, cert, key)
	root := h.adminLogin()
	chain, pk := newCorpPKI(t).upload(t, certHost)
	body := map[string]any{"certificate_pem": chain, "private_key_pem": pk}

	// No step-up configured: changing the certificate is refused until one is.
	if r := h.do("PUT", "/v1/server/certificate", root, body, nil); r.code != http.StatusConflict || errorCodeOf(r) != "exposure_requires_step_up" {
		t.Errorf("PUT with no step-up policy = %d %s, want 409 exposure_requires_step_up", r.code, r.raw)
	}
	tenant := h.createOrg(root, "corp")
	owner := h.mkMember(root, "owner@corp.invalid", "owner-password", auth.RoleOwner, tenant)
	h.requireStepUp(auth.StepUpTOTP)
	// The administrator's own session before the second factor.
	for _, method := range []string{"PUT", "DELETE"} {
		if r := h.do(method, "/v1/server/certificate", root, body, nil); r.code != http.StatusForbidden || errorCodeOf(r) != "step_up_required" {
			t.Errorf("%s at AAL1 = %d %s, want 403 step_up_required", method, r.code, r.raw)
		}
	}
	// An organization's owner, even past the step-up, is not the server's administrator.
	h.elevate(owner)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if r := h.do(method, "/v1/server/certificate", owner, body, tenantHdr(tenant)); r.code != http.StatusForbidden {
			t.Errorf("%s by an organization owner = %d %s, want 403", method, r.code, r.raw)
		}
	}
	if !bytes.Equal(readBoth(t, cert, key), before) {
		t.Fatal("a refused caller changed the served pair")
	}
}

func TestAnInvalidCertificateUploadSaysWhatToFixAndChangesNothing(t *testing.T) {
	h, cert, key := certHarness(t, certHost, false)
	before := readBoth(t, cert, key)
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	p := newCorpPKI(t)
	chain, pk := p.upload(t, certHost)
	_, otherKey := p.upload(t, certHost)
	otherName, otherNameKey := p.upload(t, "other.corp.example")
	for _, tc := range []struct {
		name, chain, key, code string
		status                 int
	}{
		{"key of another certificate", chain, otherKey, "certificate_key_mismatch", http.StatusBadRequest},
		{"another name", otherName, otherNameKey, "certificate_name_mismatch", http.StatusBadRequest},
		{"no intermediate", strings.SplitAfter(chain, "-----END CERTIFICATE-----\n")[0], pk, "certificate_chain_incomplete", http.StatusBadRequest},
		{"key in the certificate field", pk, pk, "certificate_unreadable", http.StatusBadRequest},
		{"no key", chain, "", "private_key_unreadable", http.StatusBadRequest},
	} {
		r := h.do("PUT", "/v1/server/certificate", root, map[string]any{"certificate_pem": tc.chain, "private_key_pem": tc.key}, nil)
		if r.code != tc.status || errorCodeOf(r) != tc.code {
			t.Errorf("%s = %d %s, want %d %s", tc.name, r.code, r.raw, tc.status, tc.code)
		}
		if body := strings.Split(tc.key, "\n"); len(body) > 1 && body[1] != "" && strings.Contains(r.raw, body[1]) {
			t.Errorf("%s: the refusal carries key material: %s", tc.name, r.raw)
		}
	}
	if !bytes.Equal(readBoth(t, cert, key), before) {
		t.Fatal("a refused upload changed the served pair")
	}
	if r := h.do("GET", "/v1/server/certificate", root, nil, nil); r.body["source"] != "own_authority" {
		t.Errorf("after the refusals GET = %s, want own_authority", r.raw)
	}
	if r := h.do("GET", "/v1/audit/system?limit=200", root, nil, nil); strings.Contains(r.raw, "server.certificate.upload") {
		t.Errorf("a refused upload was audited as asked: %s", r.raw)
	}

	// With no server address there is nothing for a certificate to name.
	h2, _, _ := certHarness(t, "", false)
	root2 := h2.adminLogin()
	h2.requireStepUp(auth.StepUpTOTP)
	h2.elevate(root2)
	if r := h2.do("PUT", "/v1/server/certificate", root2, map[string]any{"certificate_pem": chain, "private_key_pem": pk}, nil); r.code != http.StatusConflict || errorCodeOf(r) != "certificate_address_required" {
		t.Errorf("upload with no server address = %d %s, want 409 certificate_address_required", r.code, r.raw)
	}
}

func TestAnUploadedCertificateIsServedShownAndAudited(t *testing.T) {
	h, _, key := certHarness(t, certHost, false)
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	if r := h.do("GET", "/v1/server/certificate", root, nil, nil); r.code != http.StatusOK || r.body["source"] != "own_authority" ||
		r.body["uploadable"] != true || r.body["covers_address"] != true || r.body["address"] != certHost {
		t.Fatalf("GET before = %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/server/certificate", root, nil, nil); r.code != http.StatusConflict || errorCodeOf(r) != "no_uploaded_certificate" {
		t.Errorf("DELETE with the own authority served = %d %s, want 409 no_uploaded_certificate", r.code, r.raw)
	}
	chain, pk := newCorpPKI(t).upload(t, certHost)
	r := h.do("PUT", "/v1/server/certificate", root, map[string]any{"certificate_pem": chain, "private_key_pem": pk}, nil)
	if r.code != http.StatusOK || r.body["source"] != "uploaded" || !strings.Contains(r.body["issuer"].(string), "Corp Issuing CA") ||
		r.body["fingerprint_sha256"] == "" || r.body["expires_soon"] != false || r.body["covers_address"] != true {
		t.Fatalf("PUT = %d %s, want the company certificate served", r.code, r.raw)
	}
	stored, _ := os.ReadFile(key)
	for _, path := range []string{"/v1/server/certificate", "/v1/server/address", "/v1/server-info"} {
		got := h.do("GET", path, root, nil, nil)
		if strings.Contains(got.raw, "PRIVATE KEY") || (len(stored) > 80 && strings.Contains(got.raw, string(stored[30:80]))) {
			t.Errorf("GET %s carries the private key", path)
		}
	}
	if got := h.do("GET", "/v1/server/certificate", root, nil, nil); got.body["fingerprint_sha256"] != r.body["fingerprint_sha256"] {
		t.Errorf("GET after the upload = %s, want the uploaded certificate", got.raw)
	}
	back := h.do("DELETE", "/v1/server/certificate", root, nil, nil)
	if back.code != http.StatusOK || back.body["source"] != "own_authority" {
		t.Fatalf("DELETE = %d %s, want the own authority served again", back.code, back.raw)
	}
	audit := h.do("GET", "/v1/audit/system?limit=200", root, nil, nil)
	for _, action := range []string{"server.certificate.upload.requested", "server.certificate.uploaded", "server.certificate.revert.requested", "server.certificate.reverted"} {
		if !strings.Contains(audit.raw, action) {
			t.Errorf("the system ledger has no %s: %s", action, audit.raw)
		}
	}
}

func TestADeploymentPairCannotBeReplacedFromTheConsole(t *testing.T) {
	h, _, _ := certHarness(t, certHost, true)
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	chain, pk := newCorpPKI(t).upload(t, certHost)
	if r := h.do("GET", "/v1/server/certificate", root, nil, nil); r.body["source"] != "deployment" || r.body["uploadable"] != false {
		t.Errorf("GET = %s, want source deployment and not uploadable", r.raw)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if r := h.do(method, "/v1/server/certificate", root, map[string]any{"certificate_pem": chain, "private_key_pem": pk}, nil); r.code != http.StatusConflict || errorCodeOf(r) != "certificate_set_by_deployment" {
			t.Errorf("%s = %d %s, want 409 certificate_set_by_deployment", method, r.code, r.raw)
		}
	}
}

// The company's private key goes in and never comes out: no answer to an upload, accepted or
// refused, no read after it, no line of the engine's log at debug level and no audit record
// carries a line of it.
func TestTheUploadedPrivateKeyIsNeverAnsweredLoggedOrAudited(t *testing.T) {
	var logs syncBuffer
	h, _, _ := certHarnessOpts(t, certHost, false, func(o *api.Options) {
		o.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	p := newCorpPKI(t)
	chain, pk := p.upload(t, certHost)
	_, otherKey := p.upload(t, certHost)
	keys := []string{pk, otherKey}
	var answers []string
	for _, body := range []map[string]any{
		{"certificate_pem": chain, "private_key_pem": otherKey},                                                 // mismatch
		{"certificate_pem": strings.SplitAfter(chain, "-----END CERTIFICATE-----\n")[0], "private_key_pem": pk}, // chain incomplete
		{"certificate_pem": pk, "private_key_pem": pk},                                                          // key in the chain field
		{"certificate_pem": chain, "private_key_pem": chain + pk},                                               // certificates in the key field
		{"certificate_pem": chain, "private_key_pem": strings.Replace(pk, "\n", "\n!", 2)},                      // unreadable key
		{"certificate_pem": chain, "private_key_pem": pk},                                                       // accepted
	} {
		answers = append(answers, h.do("PUT", "/v1/server/certificate", root, body, nil).raw)
	}
	if !strings.Contains(answers[len(answers)-1], `"source":"uploaded"`) {
		t.Fatalf("the valid upload was not accepted: %s", answers[len(answers)-1])
	}
	for _, path := range []string{"/v1/server/certificate", "/v1/server/address", "/v1/server-info", "/v1/audit/system?limit=200"} {
		answers = append(answers, h.do("GET", path, root, nil, nil).raw)
	}
	for _, key := range keys {
		for _, line := range strings.Split(key, "\n") {
			if line == "" || strings.HasPrefix(line, "-----") {
				continue
			}
			for i, answer := range answers {
				if strings.Contains(answer, line) {
					t.Errorf("answer %d carries a line of the private key: %s", i, answer)
				}
			}
			if strings.Contains(logs.String(), line) {
				t.Errorf("the engine's log carries a line of the private key")
			}
		}
	}
	if strings.Contains(logs.String(), "PRIVATE KEY") {
		t.Errorf("the engine's log names a PEM private key block")
	}
}

// syncBuffer is a log sink the engine's goroutines write to while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
