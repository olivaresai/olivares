// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The company's own certificate (B4 way B): an administrator uploads a chain and its private key,
// the engine checks them, and serves them from the same files as the server's own pair (tls.crt,
// tls.key), so the hot reload (CertificateLoader) serves them with no restart. The key is written
// like every TLS key, 0600 beside the certificate, and no route ever reads it back. The server's own
// pair is kept beside its name (.local) and comes back with one action; whatever else was served is
// set aside (.operator-<UTC>); the newest KeptSetAsideTLSPairs of those are kept.

// TLSPairProblem is what is wrong with an uploaded certificate and key.
type TLSPairProblem int

const (
	// TLSCertificateUnreadable: the chain holds no PEM certificate, or something that is not one.
	TLSCertificateUnreadable TLSPairProblem = iota + 1
	// TLSKeyUnreadable: the key is not a PEM private key, or a passphrase protects it.
	TLSKeyUnreadable
	// TLSKeyMismatch: no certificate in the chain belongs to the key.
	TLSKeyMismatch
	// TLSKeyTooWeak: RSA under 2048 bits, an elliptic curve under 256 bits, or a key type browsers
	// do not take for a server.
	TLSKeyTooWeak
	// TLSCertificateExpired: the certificate, or one in its chain, is expired or not yet valid.
	TLSCertificateExpired
	// TLSNameMismatch: the certificate does not name the server's address.
	TLSNameMismatch
	// TLSChainIncomplete: the chain does not reach an authority.
	TLSChainIncomplete
	// TLSCertificateInvalid: anything else that makes browsers refuse it (an authority's
	// certificate in the server's place, a certificate not issued for servers).
	TLSCertificateInvalid
	// TLSAddressRequired: the server has no declared address for the certificate to name.
	TLSAddressRequired
)

// TLSPairRefusal is why an uploaded pair was not installed; nothing was written. Message names
// the fix and never carries key material.
type TLSPairRefusal struct {
	Problem TLSPairProblem
	Message string
}

func (r *TLSPairRefusal) Error() string { return r.Message }

func refusePair(problem TLSPairProblem, format string, a ...any) error {
	return &TLSPairRefusal{Problem: problem, Message: fmt.Sprintf(format, a...)}
}

// ErrNoUploadedTLSPair: the server already serves the certificate of its own authority.
var ErrNoUploadedTLSPair = errors.New("secure: the server already serves a certificate from its own authority")

// ErrNoLocalTLSPair: the served pair is not the server's own (a company certificate is served), so
// there is no authority of the server's own to retire.
var ErrNoLocalTLSPair = errors.New("secure: the served certificate is not signed by the server's own authority")

// MaxUploadedPEM bounds each uploaded PEM document (a chain of a few certificates, or one key).
const MaxUploadedPEM = 64 << 10

// TLSExpiryWarning is how long before expiry the console warns about the served certificate.
const TLSExpiryWarning = 30 * 24 * time.Hour

// CertificateSummary is what a person needs to recognize a certificate: who it names, who issued
// it, how long it lasts and its fingerprint. Everything in it is public.
type CertificateSummary struct {
	Subject           string
	Issuer            string
	DNSNames          []string
	IPAddresses       []string
	NotBefore         time.Time
	NotAfter          time.Time
	FingerprintSHA256 string
	ChainLength       int

	leaf *x509.Certificate
}

// Covers reports whether the certificate is valid for host, a DNS name (wildcards included) or an
// IP address, the way a browser checks it.
func (c CertificateSummary) Covers(host string) bool {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	return c.leaf != nil && host != "" && c.leaf.VerifyHostname(host) == nil
}

func summarize(leaf *x509.Certificate, chainLength int) CertificateSummary {
	sum := sha256.Sum256(leaf.Raw)
	ips := make([]string, 0, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		ips = append(ips, ip.String())
	}
	return CertificateSummary{
		Subject: leaf.Subject.String(), Issuer: leaf.Issuer.String(),
		DNSNames: append([]string{}, leaf.DNSNames...), IPAddresses: ips,
		NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter,
		FingerprintSHA256: colonHex(sum[:]), ChainLength: chainLength, leaf: leaf,
	}
}

// Served describes the certificate this loader serves now; ok is false before one has loaded.
func (l *CertificateLoader) Served() (CertificateSummary, bool) {
	cert, err := l.GetCertificate(nil)
	if err != nil || cert == nil || cert.Leaf == nil {
		return CertificateSummary{}, false
	}
	return summarize(cert.Leaf, len(cert.Certificate)), true
}

// ValidTLSPair is an uploaded chain and key that passed every check: the chain to serve, in order
// and without its root, and the key in the form the TLS files keep it (PKCS#8 PEM).
type ValidTLSPair struct {
	chain  [][]byte
	keyPEM []byte
	leaf   *x509.Certificate
}

// Summary describes the certificate the pair would serve.
func (p *ValidTLSPair) Summary() CertificateSummary { return summarize(p.leaf, len(p.chain)) }

// ValidateTLSPair checks an uploaded chain and private key (PEM) for a server reached at host: the
// key belongs to a certificate in the chain and is strong enough, that certificate is a server's,
// in its validity period at now and names host, and the chain reaches an authority (the system's
// roots, or a root included in the upload). The chain may be in any order. It writes nothing.
func ValidateTLSPair(chainPEM, keyPEM []byte, host string, now time.Time) (*ValidTLSPair, error) {
	return validateTLSPair(chainPEM, keyPEM, host, now, nil)
}

// validateTLSPair is ValidateTLSPair with the authorities to trust: nil is the system's roots
// (and a root included in the upload).
func validateTLSPair(chainPEM, keyPEM []byte, host string, now time.Time, trusted *x509.CertPool) (*ValidTLSPair, error) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if host == "" {
		return nil, refusePair(TLSAddressRequired, "Save the server address first (Settings › Server address): the certificate must name the address people type.")
	}
	if len(chainPEM) > MaxUploadedPEM || len(keyPEM) > MaxUploadedPEM {
		return nil, refusePair(TLSCertificateUnreadable, "The certificate and the key are at most %d KiB each.", MaxUploadedPEM>>10)
	}
	certs, err := parseUploadedChain(chainPEM)
	if err != nil {
		return nil, err
	}
	signer, err := parseUploadedKey(keyPEM)
	if err != nil {
		return nil, err
	}
	if err := checkKeyStrength(signer.Public()); err != nil {
		return nil, err
	}
	var leaf *x509.Certificate
	pub, _ := signer.Public().(interface{ Equal(crypto.PublicKey) bool })
	for _, c := range certs {
		if pub != nil && pub.Equal(c.PublicKey) {
			leaf = c
			break
		}
	}
	if leaf == nil {
		return nil, refusePair(TLSKeyMismatch, "The private key does not belong to any certificate in the chain: upload the key made with this certificate's request.")
	}
	if leaf.IsCA {
		return nil, refusePair(TLSCertificateInvalid, "The certificate that matches the key is an authority's: upload the server's own certificate, issued for its name.")
	}
	if now.Before(leaf.NotBefore) {
		return nil, refusePair(TLSCertificateExpired, "The certificate is valid from %s: upload it from that date, or check the server's clock.", leaf.NotBefore.UTC().Format(time.RFC3339))
	}
	if now.After(leaf.NotAfter) {
		return nil, refusePair(TLSCertificateExpired, "The certificate expired on %s: upload a renewed one.", leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	if err := leaf.VerifyHostname(host); err != nil {
		return nil, refusePair(TLSNameMismatch, "The certificate names %s, not %s, the server's address: ask for one that names it, or change the server address first.", certificateNames(leaf), host)
	}
	roots := trusted
	if roots == nil {
		var err error
		if roots, err = x509.SystemCertPool(); err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
	} else {
		roots = roots.Clone()
	}
	intermediates := x509.NewCertPool()
	for _, c := range certs {
		if c == leaf {
			continue
		}
		if selfSigned(c) {
			roots.AddCert(c)
		} else {
			intermediates.AddCert(c)
		}
	}
	chains, err := leaf.Verify(x509.VerifyOptions{
		DNSName: host, Intermediates: intermediates, Roots: roots, CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		var unknown x509.UnknownAuthorityError
		var invalid x509.CertificateInvalidError
		switch {
		case errors.As(err, &unknown):
			return nil, refusePair(TLSChainIncomplete, "The chain does not reach an authority: add the intermediate certificates after the server's certificate, and the company's root certificate when it is not a public one.")
		case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
			return nil, refusePair(TLSCertificateExpired, "A certificate in the chain is expired or not yet valid: %s.", invalid.Cert.Subject.String())
		case errors.As(err, &invalid) && invalid.Reason == x509.IncompatibleUsage:
			return nil, refusePair(TLSCertificateInvalid, "The certificate is not issued for TLS servers (its extended key usage): ask for a server certificate.")
		default:
			return nil, refusePair(TLSCertificateInvalid, "The chain does not verify: %v.", err)
		}
	}
	// The served chain is the verified path, leaf first, without a self-signed root: a client
	// that trusts the root has it already (RFC 8446 §4.4.2).
	path := chains[0]
	if len(path) > 1 && selfSigned(path[len(path)-1]) {
		path = path[:len(path)-1]
	}
	chain := make([][]byte, 0, len(path))
	for _, c := range path {
		chain = append(chain, c.Raw)
	}
	der, err := x509.MarshalPKCS8PrivateKey(signer)
	if err != nil {
		return nil, refusePair(TLSKeyUnreadable, "The private key cannot be stored: %v.", err)
	}
	return &ValidTLSPair{chain: chain, keyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), leaf: leaf}, nil
}

func parseUploadedChain(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			if strings.Contains(block.Type, "PRIVATE KEY") {
				return nil, refusePair(TLSCertificateUnreadable, "The certificate field holds a private key: put only certificates there, and the key in its own field.")
			}
			return nil, refusePair(TLSCertificateUnreadable, "The certificate field holds a %q block: put only certificates there.", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, refusePair(TLSCertificateUnreadable, "A certificate in the chain cannot be read: %v.", err)
		}
		certs = append(certs, c)
	}
	if len(certs) == 0 {
		return nil, refusePair(TLSCertificateUnreadable, "No PEM certificate found: the file begins with -----BEGIN CERTIFICATE-----. Convert a .pfx or .p12 file to PEM first (openssl pkcs12 -in company.pfx -nokeys -out chain.pem).")
	}
	return certs, nil
}

func parseUploadedKey(data []byte) (crypto.Signer, error) {
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, refusePair(TLSKeyUnreadable, "No PEM private key found: the file begins with -----BEGIN PRIVATE KEY----- (or RSA or EC PRIVATE KEY).")
		}
		if block.Type == "EC PARAMETERS" {
			continue
		}
		if block.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(block.Headers["Proc-Type"], "ENCRYPTED") {
			return nil, refusePair(TLSKeyUnreadable, "A passphrase protects the private key: upload it without one (openssl pkey -in key.pem -out plain-key.pem).")
		}
		var key any
		var err error
		switch block.Type {
		case "PRIVATE KEY":
			key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		case "RSA PRIVATE KEY":
			key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			key, err = x509.ParseECPrivateKey(block.Bytes)
		case "CERTIFICATE":
			return nil, refusePair(TLSKeyUnreadable, "The key field holds a certificate: put the private key there, and the certificates in their own field.")
		default:
			return nil, refusePair(TLSKeyUnreadable, "The key field holds a %q block, not a private key.", block.Type)
		}
		if err != nil {
			return nil, refusePair(TLSKeyUnreadable, "The private key cannot be read: %v.", err)
		}
		signer, ok := key.(crypto.Signer)
		if !ok {
			return nil, refusePair(TLSKeyUnreadable, "The private key cannot sign.")
		}
		return signer, nil
	}
}

func checkKeyStrength(pub crypto.PublicKey) error {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			return refusePair(TLSKeyTooWeak, "The key is RSA %d bits: use RSA 2048 bits or more, or ECDSA P-256.", k.N.BitLen())
		}
	case *ecdsa.PublicKey:
		if k.Curve.Params().BitSize < 256 {
			return refusePair(TLSKeyTooWeak, "The key is ECDSA %s: use P-256 or P-384.", k.Curve.Params().Name)
		}
	case ed25519.PublicKey:
		return refusePair(TLSKeyTooWeak, "Browsers do not take an Ed25519 key for a server: use RSA 2048 bits or more, or ECDSA P-256.")
	default:
		return refusePair(TLSKeyTooWeak, "The key type is not one browsers take for a server: use RSA 2048 bits or more, or ECDSA P-256.")
	}
	return nil
}

func selfSigned(c *x509.Certificate) bool {
	return bytes.Equal(c.RawIssuer, c.RawSubject) && c.CheckSignatureFrom(c) == nil
}

func certificateNames(c *x509.Certificate) string {
	names := append([]string{}, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		names = append(names, ip.String())
	}
	if len(names) == 0 {
		return "no name"
	}
	return strings.Join(names, ", ")
}

// signedByLocalCA reports whether the leaf in the PEM file certPath was signed by the local CA
// certificate at caPath: the server's own pair.
func signedByLocalCA(certPath, caPath string) bool {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return false
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	ca := localCACertificate(caPath)
	return ca != nil && leaf.CheckSignatureFrom(ca) == nil
}

// tlsFileLocks holds one lock per TLS pair (keyed by its certificate path). Every change an
// administrator asks for while the engine serves (InstallTLSPair, RevertToLocalTLS, RetireLocalCA)
// takes it, so two changes to the same files never interleave.
var tlsFileLocks sync.Map

func lockTLSFiles(certPath string) (unlock func()) {
	key := filepath.Clean(certPath)
	if abs, err := filepath.Abs(key); err == nil {
		key = abs
	}
	v, _ := tlsFileLocks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// The server's own pair while a company certificate is served, and the stage of a pair being put
// in place. A pair is staged whole (key, then certificate: the staged certificate says the stage is
// complete) and then renamed into place, key first, so a start that stopped anywhere finishes it
// (recoverTLSUpload) or, when the stage was never completed, discards it.
func localPairPaths(certPath, keyPath string) (string, string) {
	return certPath + ".local", keyPath + ".local"
}

func uploadStagePaths(certPath, keyPath string) (string, string) {
	return certPath + ".upload", keyPath + ".upload"
}

// InstallTLSPair serves p from certPath and keyPath. The server's own pair is kept beside them
// (.local) to come back to; a pair from anyone else is set aside with the time (.operator-<UTC>).
// A CertificateLoader on these files serves the new pair at its next handshake.
func InstallTLSPair(certPath, keyPath string, p *ValidTLSPair, now time.Time) error {
	defer lockTLSFiles(certPath)()
	if err := recoverTLSUpload(certPath, keyPath); err != nil {
		return err
	}
	if fileExists(certPath) && fileExists(keyPath) {
		if signedByLocalCA(certPath, certPath+".ca") {
			localCert, localKey := localPairPaths(certPath, keyPath)
			if err := copyTLSPair(certPath, keyPath, localCert, localKey); err != nil {
				return err
			}
		} else if err := setTLSPairAside(certPath, keyPath, now); err != nil {
			return err
		}
	}
	var bundle []byte
	for _, der := range p.chain {
		bundle = append(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	return commitTLSUpload(certPath, keyPath, p.keyPEM, bundle)
}

// RevertToLocalTLS serves the server's own authority again: the uploaded pair is set aside
// (.operator-<UTC>), the kept own pair comes back, and its leaf is renewed for host as a start would
// (EnsureTLSCertForHost); with no kept pair a new leaf is issued from the local CA, or a new CA when
// there is none. ErrNoUploadedTLSPair when the own pair is served already.
func RevertToLocalTLS(certPath, keyPath, host string, now time.Time) error {
	defer lockTLSFiles(certPath)()
	if err := recoverTLSUpload(certPath, keyPath); err != nil {
		return err
	}
	if signedByLocalCA(certPath, certPath+".ca") {
		return ErrNoUploadedTLSPair
	}
	if fileExists(certPath) || fileExists(keyPath) {
		if err := setTLSPairAside(certPath, keyPath, now); err != nil {
			return err
		}
	}
	localCert, localKey := localPairPaths(certPath, keyPath)
	if fileExists(localCert) && fileExists(localKey) && signedByLocalCA(localCert, certPath+".ca") {
		key, err := readSecret(localKey)
		if err != nil {
			return err
		}
		cert, err := os.ReadFile(localCert)
		if err != nil {
			return err
		}
		if err := commitTLSUpload(certPath, keyPath, key, cert); err != nil {
			return err
		}
		_ = os.Remove(localCert)
		_ = os.Remove(localKey)
	} else {
		// The uploaded key is not kept as the server's own: a new leaf gets a new key. The key goes
		// first: a start after a stop between the two removes finds a certificate with no key and
		// issues a new key, where a key left alone would be certified as the server's own
		// (localTLSKey reads the key file that is there).
		for i, path := range []string{keyPath, certPath} {
			if i == 1 {
				if err := publishFault("revert-remove"); err != nil {
					return err
				}
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("secure: remove %s: %w", path, err)
			}
		}
	}
	_, _, err := EnsureTLSCertForHost(certPath, keyPath, host, false)
	return err
}

func commitTLSUpload(certPath, keyPath string, keyPEM, bundle []byte) error {
	stageCert, stageKey := uploadStagePaths(certPath, keyPath)
	if err := writeSecret(stageKey, keyPEM); err != nil {
		return err
	}
	if err := publishFault("upload-stage-key"); err != nil {
		return err
	}
	if err := writeTLSCertificate(stageCert, bundle); err != nil {
		_ = os.Remove(stageKey)
		return err
	}
	if err := publishFault("upload-stage-cert"); err != nil {
		return err
	}
	return finishTLSUpload(certPath, keyPath)
}

func finishTLSUpload(certPath, keyPath string) error {
	stageCert, stageKey := uploadStagePaths(certPath, keyPath)
	if fileExists(stageKey) {
		if err := os.Rename(stageKey, keyPath); err != nil {
			return fmt.Errorf("secure: put the TLS key in place: %w", err)
		}
	}
	if err := publishFault("upload-rename-key"); err != nil {
		return err
	}
	if err := os.Rename(stageCert, certPath); err != nil {
		return fmt.Errorf("secure: put the TLS certificate in place: %w", err)
	}
	return syncDirsOf(keyPath, certPath)
}

// recoverTLSUpload finishes a staged pair an earlier call or start did not put in place, or
// discards a stage that was never completed (a key with no certificate staged beside it).
func recoverTLSUpload(certPath, keyPath string) error {
	stageCert, stageKey := uploadStagePaths(certPath, keyPath)
	if fileExists(stageCert) {
		return finishTLSUpload(certPath, keyPath)
	}
	if fileExists(stageKey) {
		if err := os.Remove(stageKey); err != nil {
			return fmt.Errorf("secure: discard an incomplete TLS stage: %w", err)
		}
	}
	return nil
}

// setTLSPairAside copies the pair at certPath and keyPath beside them as .operator-<UTC>, the key
// kept 0600, then keeps only the newest KeptSetAsideTLSPairs set-aside pairs (pruneSetAsideTLSPairs).
// It leaves the originals: a later step replaces or removes them.
func setTLSPairAside(certPath, keyPath string, now time.Time) error {
	stamp := now.UTC().Format("20060102T150405Z")
	suffix := ".operator-" + stamp
	for i := 2; fileExists(certPath+suffix) || fileExists(keyPath+suffix); i++ {
		suffix = fmt.Sprintf(".operator-%s-%d", stamp, i)
	}
	if err := copyTLSPair(certPath, keyPath, certPath+suffix, keyPath+suffix); err != nil {
		return err
	}
	return pruneSetAsideTLSPairs(certPath, keyPath)
}

// KeptSetAsideTLSPairs is how many pairs set aside (.operator-<UTC>) are kept beside the TLS files:
// the newest ones. Older private keys of retired certificates are removed.
const KeptSetAsideTLSPairs = 3

var setAsideSuffix = regexp.MustCompile(`^\.operator-(\d{8}T\d{6}Z)(?:-(\d+))?$`)

// pruneSetAsideTLSPairs keeps the newest KeptSetAsideTLSPairs pairs set aside and removes the older
// ones, each key before its certificate, so a stop never leaves a key whose certificate is gone.
func pruneSetAsideTLSPairs(certPath, keyPath string) error {
	type aside struct {
		suffix, stamp string
		n             int
	}
	names, err := filepath.Glob(keyPath + ".operator-*")
	if err != nil {
		return err
	}
	more, err := filepath.Glob(certPath + ".operator-*")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var pairs []aside
	for _, name := range append(names, more...) {
		suffix := strings.TrimPrefix(strings.TrimPrefix(name, keyPath), certPath)
		m := setAsideSuffix.FindStringSubmatch(suffix)
		if m == nil || seen[suffix] {
			continue
		}
		seen[suffix] = true
		n, _ := strconv.Atoi(m[2])
		pairs = append(pairs, aside{suffix: suffix, stamp: m[1], n: n})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].stamp != pairs[j].stamp {
			return pairs[i].stamp > pairs[j].stamp
		}
		return pairs[i].n > pairs[j].n
	})
	for _, old := range pairs[min(len(pairs), KeptSetAsideTLSPairs):] {
		for _, path := range []string{keyPath + old.suffix, certPath + old.suffix} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("secure: remove a retired TLS pair: %w", err)
			}
		}
	}
	return nil
}

func copyTLSPair(certPath, keyPath, toCert, toKey string) error {
	if fileExists(keyPath) {
		key, err := readSecret(keyPath)
		if err != nil {
			return err
		}
		if err := writeSecret(toKey, key); err != nil {
			return err
		}
	}
	if fileExists(certPath) {
		cert, err := os.ReadFile(certPath)
		if err != nil {
			return err
		}
		if err := writeTLSCertificate(toCert, cert); err != nil {
			return err
		}
	}
	return nil
}
