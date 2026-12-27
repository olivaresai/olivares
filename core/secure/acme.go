// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-acme/lego/v4/certcrypto"
	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/challenge"
	"github.com/go-acme/lego/v4/challenge/dns01"
	"github.com/go-acme/lego/v4/lego"
	legolog "github.com/go-acme/lego/v4/log"
	"github.com/go-acme/lego/v4/registration"

	"github.com/olivaresai/olivares/core/airgap"
)

// Lego can log upstream challenge errors before returning them to the caller.
// Install its process-wide logger before any provider or renewal starts.
func init() {
	legolog.Logger = log.New(io.Discard, "", 0)
}

// The server obtains and renews its own certificate for a real name by ACME DNS-01
// (the Community source): an authority such as Let's Encrypt checks a TXT record the
// company's DNS provider publishes, so the server needs no public port. The certificate goes
// through the same checks as an uploaded one (ValidateTLSPair) into the same served pair
// (InstallTLSPair), so the loader serves it at its next handshake and a revert goes back to the
// server's own authority. Nothing here stores the DNS provider's token: the caller builds the
// provider from the sealed secret store and hands it over.

// LetsEncryptDirectory is the ACME directory of Let's Encrypt's production authority.
const LetsEncryptDirectory = "https://acme-v02.api.letsencrypt.org/directory"

// ACMERenewBefore is how long before it expires an ACME certificate is renewed: the same 30 days
// as the server's own leaf (tls_local.go).
const ACMERenewBefore = 30 * 24 * time.Hour

// ACME obtains certificates from one ACME directory by DNS-01.
type ACME struct {
	// Directory is the ACME directory URL; empty is LetsEncryptDirectory.
	Directory string
	// Email is the account's contact address.
	Email string
	// AccountKeyPath is the account key (PEM, 0600), made on first use and kept, so renewals use
	// the same account.
	AccountKeyPath string
	// DNS publishes and removes the TXT record (a lego provider built from the sealed store).
	DNS challenge.Provider
	// HTTPClient reaches the directory; nil is lego's default.
	HTTPClient *http.Client
	// Roots are the authorities the issued chain must reach; nil is the system's roots.
	Roots *x509.CertPool
	// Nameservers are the recursive resolvers the propagation check asks; empty is the system's.
	Nameservers []string
	// SkipPropagationCheck trusts the provider's word that the record is published (a test
	// double whose record only the authority's resolver sees).
	SkipPropagationCheck bool
}

// acmeAccount is lego's view of the account.
type acmeAccount struct {
	email string
	reg   *registration.Resource
	key   crypto.PrivateKey
}

func (a *acmeAccount) GetEmail() string                        { return a.email }
func (a *acmeAccount) GetRegistration() *registration.Resource { return a.reg }
func (a *acmeAccount) GetPrivateKey() crypto.PrivateKey        { return a.key }

// Obtain asks the authority for a certificate that names host and returns it checked as an
// upload is checked. It writes nothing but the account key.
func (a *ACME) Obtain(ctx context.Context, host string, now time.Time) (*ValidTLSPair, error) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if host == "" {
		return nil, refusePair(TLSAddressRequired, "Save the server address first (Settings › Server address): the certificate must name the address people type.")
	}
	if a.DNS == nil {
		return nil, errors.New("secure: ACME needs a DNS provider")
	}
	key, err := a.accountKey()
	if err != nil {
		return nil, err
	}
	account := &acmeAccount{email: a.Email, key: key}
	cfg := lego.NewConfig(account)
	cfg.CADirURL = a.Directory
	if cfg.CADirURL == "" {
		cfg.CADirURL = LetsEncryptDirectory
	}
	if a.HTTPClient != nil {
		cfg.HTTPClient = a.HTTPClient
	} else if own, ok := cfg.HTTPClient.Transport.(*http.Transport); ok {
		airgap.GuardTransport(own) // lego's client has a transport and a dialer of its own
	}
	cfg.Certificate.KeyType = certcrypto.EC256
	client, err := lego.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("secure: ACME directory %s: %w", cfg.CADirURL, err)
	}
	opts := []dns01.ChallengeOption{}
	if len(a.Nameservers) > 0 {
		opts = append(opts, dns01.AddRecursiveNameservers(a.Nameservers))
	}
	if a.SkipPropagationCheck {
		opts = append(opts, dns01.WrapPreCheck(func(string, string, string, dns01.PreCheckFunc) (bool, error) { return true, nil }))
	}
	if err := client.Challenge.SetDNS01Provider(a.DNS, opts...); err != nil {
		return nil, err
	}
	if account.reg, err = client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true}); err != nil {
		return nil, fmt.Errorf("secure: ACME account: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res, err := client.Certificate.Obtain(certificate.ObtainRequest{Domains: []string{host}, Bundle: true})
	if err != nil {
		return nil, fmt.Errorf("secure: ACME certificate for %s: %w", host, err)
	}
	// The authority issued after now: check at the later of the two, so a certificate valid
	// from the moment it was issued is not refused as not yet valid.
	if issued := time.Now(); issued.After(now) {
		now = issued
	}
	return validateTLSPair(res.Certificate, res.PrivateKey, host, now, a.Roots)
}

// IssueInto obtains a certificate for host and serves it from certPath and keyPath, whatever is
// served there now (saving the ACME settings asks for it). A failure leaves the served pair as it
// was: the files change only after the authority issued and the checks passed.
func (a *ACME) IssueInto(ctx context.Context, certPath, keyPath, host string, now time.Time) error {
	pair, err := a.Obtain(ctx, host, now)
	if err != nil {
		return err
	}
	return InstallTLSPair(certPath, keyPath, pair, now)
}

// ACMERenewDue reports whether the served leaf is within ACMERenewBefore of its end.
func ACMERenewDue(leaf *x509.Certificate, now time.Time) bool {
	return leaf == nil || leaf.NotAfter.Sub(now) <= ACMERenewBefore
}

// ACMERenewOverdue reports whether the certificate at certPath has been due (ACMERenewDue) for longer
// than grace. A file that is not there, or holds no certificate, has been.
func ACMERenewOverdue(certPath string, grace time.Duration, now time.Time) bool {
	leaf, err := readLeaf(certPath)
	return err != nil || ACMERenewDue(leaf, now.Add(-grace))
}

// RenewInto serves a new certificate for host from certPath and keyPath when the one there is due
// (ACMERenewDue) and returns whether it did. Any failure leaves the served pair as it was: the
// files change only after the authority issued and the checks passed.
func (a *ACME) RenewInto(ctx context.Context, certPath, keyPath, host string, now time.Time) (bool, error) {
	if leaf, err := readLeaf(certPath); err == nil && !ACMERenewDue(leaf, now) {
		return false, nil
	}
	if err := a.IssueInto(ctx, certPath, keyPath, host, now); err != nil {
		return false, err
	}
	return true, nil
}

// accountKey reads the account key, or makes and keeps one (0600, atomic) on first use.
func (a *ACME) accountKey() (crypto.PrivateKey, error) {
	if a.AccountKeyPath == "" {
		return nil, errors.New("secure: ACME needs a path for its account key")
	}
	if raw, err := readSecret(a.AccountKeyPath); err == nil {
		block, _ := pem.Decode(raw)
		if block == nil {
			return nil, fmt.Errorf("secure: %s is not a PEM key", a.AccountKeyPath)
		}
		return x509.ParsePKCS8PrivateKey(block.Bytes)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := writeSecret(a.AccountKeyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil {
		return nil, err
	}
	return key, nil
}

// readLeaf is the first certificate of the PEM file at path.
func readLeaf(path string) (*x509.Certificate, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("secure: %s holds no certificate", path)
	}
	return x509.ParseCertificate(block.Bytes)
}
