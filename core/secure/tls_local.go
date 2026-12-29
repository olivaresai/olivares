// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"
)

const selfSignedValidity = 825 * 24 * time.Hour

// certFilePerm is the mode of a certificate, which is public.
const certFilePerm = 0o644

// isDockerCustomBridge reports whether name is a Docker user-defined bridge (br-<12 hex digits>).
func isDockerCustomBridge(name string) bool {
	if len(name) != 15 || !strings.HasPrefix(name, "br-") {
		return false
	}
	for _, r := range name[3:] {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}

// isContainerOrVirtualInterface reports whether name is loopback or a container/hypervisor
// bridge interface whose addresses must not enter the local CA name constraints or TLS SANs.
func isContainerOrVirtualInterface(name string) bool {
	if name == "" || name == "lo" || isDockerCustomBridge(name) {
		return true
	}
	for _, prefix := range []string{"docker", "veth", "podman", "cni", "virbr", "flannel", "cali", "cilium", "lxc"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

type localNetInterface struct {
	name  string
	up    bool
	addrs []net.Addr
}

// LocalLANAddresses returns this host's usable non-loopback interface addresses,
// IPv4 before IPv6, sorted and deduplicated. Both the console panel and generated
// TLS certificates use this list. Down interfaces, container/virtual bridges,
// link-local and multicast addresses cannot supply a usable console URL.
// Enumeration failure is best effort.
func LocalLANAddresses() []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	items := make([]localNetInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		up := iface.Flags&net.FlagUp != 0
		var addrs []net.Addr
		if up {
			addrs, err = iface.Addrs()
			if err != nil {
				continue
			}
		}
		items = append(items, localNetInterface{name: iface.Name, up: up, addrs: addrs})
	}
	return localLANAddressesFromInterfaces(items)
}

func localLANAddressesFromInterfaces(ifaces []localNetInterface) []netip.Addr {
	seen := map[netip.Addr]bool{}
	var ips []netip.Addr
	for _, iface := range ifaces {
		if !iface.up || isContainerOrVirtualInterface(iface.name) {
			continue
		}
		for _, address := range iface.addrs {
			ipnet, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipnet.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap().WithZone("")
			if seen[ip] || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
				continue
			}
			seen[ip] = true
			ips = append(ips, ip)
		}
	}
	slices.SortFunc(ips, func(a, b netip.Addr) int { return a.Compare(b) })
	return ips
}

// Names are supplied at this OS seam so address changes can be tested without
// changing the test host's network configuration.
func ensureTLSCert(certPath, keyPath string, dns []string, ips []net.IP) (bool, string, error) {
	created, fingerprint, err := issueTLSCert(certPath, keyPath, certPath+".ca", keyPath+".ca", dns, ips)
	if err != nil {
		return created, fingerprint, err
	}
	return created, fingerprint, recordUncoveredNames(certPath, dns, ips)
}

// uncoveredPath holds the names this server serves that its kept authority does not permit: the
// leaf leaves them out (issueTLSCert), so a browser at one of them warns. A new DHCP address is the
// common case, and a restore onto a machine with other names another. The authority is never
// replaced on its own; these names are what makes an administrator's replacement available
// (POST /v1/server/ca/replace) and what the console names.
func uncoveredPath(certPath string) string { return certPath + ".ca.uncovered" }

// TLSFile is one of the TLS files a server keeps; Certificate is true for a file of certificates
// (published 0644), false for a private key or a record (0600).
type TLSFile struct {
	Path        string
	Certificate bool
}

// TLSCustodyFiles are the TLS files a server keeps beside certPath and keyPath between operations:
// the pair it serves, its own authority and that authority's key, its own pair kept while a company
// certificate is served, and the authority it replaced and when. They are what this server is to
// every browser that trusts it, so a disaster-recovery bundle carries them like the signing keys.
func TLSCustodyFiles(certPath, keyPath string) []TLSFile {
	localCert, localKey := localPairPaths(certPath, keyPath)
	caPath := certPath + ".ca"
	return []TLSFile{
		{certPath, true}, {keyPath, false}, {caPath, true}, {keyPath + ".ca", false},
		{localCert, true}, {localKey, false}, {caPath + ".prev", true}, {caRotationPath(certPath), false},
	}
}

// TLSWorkFiles are what the engine derives or stages beside those files: the names its authority
// leaves out (recomputed at each start), and the stages and journals of an operation an earlier
// start did not finish. A restore that puts a server's TLS files back removes the machine's own.
func TLSWorkFiles(certPath, keyPath string) []string {
	uploadCert, uploadKey := uploadStagePaths(certPath, keyPath)
	caPath, caKeyPath := certPath+".ca", keyPath+".ca"
	return []string{uncoveredPath(certPath), uploadCert, uploadKey, certPath + ".rotate", certPath + ".retire",
		certPath + ".new", caPath + ".new", caKeyPath + ".new", caRotationPath(certPath) + ".new"}
}

// recordUncoveredNames writes the names of dns and ips the authority at certPath.ca does not permit,
// or removes the record when it permits them all (an authority from before the limit permits any).
func recordUncoveredNames(certPath string, dns []string, ips []net.IP) error {
	var names []string
	if ca := localCACertificate(certPath + ".ca"); ca != nil && caLimited(ca) {
		for _, name := range dns {
			if !dnsPermitted(ca, name) {
				names = append(names, name)
			}
		}
		for _, ip := range ips {
			if !ipPermitted(ca, ip) {
				names = append(names, ip.String())
			}
		}
	}
	if len(names) == 0 {
		if err := os.Remove(uncoveredPath(certPath)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(names)
	if err != nil {
		return err
	}
	err = writeTLSCertificate(uncoveredPath(certPath), data)
	if errors.Is(err, fs.ErrNotExist) { // another server of this data directory, whose names are all permitted, removed it
		return nil
	}
	return err
}

// UncoveredNames are the names this server serves that its kept authority does not permit, as its
// last start recorded them; none when the authority permits them all.
func UncoveredNames(certPath string) []string {
	data, err := os.ReadFile(uncoveredPath(certPath))
	if err != nil {
		return nil
	}
	var names []string
	if json.Unmarshal(data, &names) != nil {
		return nil
	}
	return names
}

// ensureTLSCertSignedBy is ensureTLSCert for a pair signed by a CA that already exists at caPath
// and caKeyPath, the engine's. It never makes a CA: a second one would split the operator's trust,
// so a missing CA is refused before anything is written.
func ensureTLSCertSignedBy(certPath, keyPath, caPath, caKeyPath string, dns []string, ips []net.IP) (bool, string, error) {
	if !fileExists(caPath) || !fileExists(caKeyPath) {
		return false, "", fmt.Errorf("secure: the local TLS CA does not exist yet: %s and %s", caPath, caKeyPath)
	}
	return issueTLSCert(certPath, keyPath, caPath, caKeyPath, dns, ips)
}

// tlsStartTries is how many times a start looks at the TLS files when another server takes one away.
const tlsStartTries = 10

// issueTLSCert is issueTLSCertOnce for servers that share a data directory and start at the same
// moment. A file that is gone between two steps was moved into place or removed by another server,
// which has just finished the same work: the check starts again, on what that server left. The
// number of tries has a limit, so a file that stays missing is still an error.
func issueTLSCert(certPath, keyPath, caPath, caKeyPath string, dns []string, ips []net.IP) (created bool, fingerprint string, err error) {
	for range tlsStartTries {
		created, fingerprint, err = issueTLSCertOnce(certPath, keyPath, caPath, caKeyPath, dns, ips)
		if !errors.Is(err, fs.ErrNotExist) {
			break
		}
	}
	return created, fingerprint, err
}

// issueTLSCertOnce makes or renews the managed pair. The local CA carries NameConstraints that
// permit exactly the names it was made for (see localTLSConstraints); a new one is made only
// when there is none (a fresh install, or after an administrator retired it). A CA that exists
// is kept, whatever changed: every device trusts it, and a new authority would make every
// device trust the server again without anyone asking. One whose certificate Java does not read
// gets another certificate for the same key, which every device that trusts it goes on trusting
// (rewriteLocalTLSCA). The leaf carries every name that CA was made for, where every device that
// trusts it reaches the server, and of the names asked for those it permits (leafNamesUnder). A
// name it does not permit is left out, since a leaf naming it would not verify at all: a restore
// onto a machine with other names, an upgrade that asks for a new name, or a LAN address DHCP
// changed leaves those names out until an administrator renews the authority (RetireLocalCA,
// POST /v1/server/ca/replace), and never takes the leaf down to loopback. A CA from before the
// limit (no constraints) keeps issuing for any name.
func issueTLSCertOnce(certPath, keyPath, caPath, caKeyPath string, dns []string, ips []net.IP) (bool, string, error) {
	// A rotation or a retirement an earlier start did not finish is finished first.
	if err := recoverTLSJournal(certPath, caPath, caKeyPath); err != nil {
		return false, "", err
	}
	var existing *x509.Certificate
	var bundledCA *x509.Certificate
	found := fileExists(certPath)
	if found && fileExists(keyPath) {
		if _, err := readSecret(keyPath); err != nil {
			return false, "", err
		}
		pair, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return false, "", fmt.Errorf("secure: load server keypair: %w", err)
		}
		existing, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return false, "", err
		}
		if len(pair.Certificate) > 1 {
			bundledCA, _ = x509.ParseCertificate(pair.Certificate[1])
		}
	}
	// Only local-CA-signed leaves can be renewed without changing client trust.
	if existing != nil {
		managed := bundledCA != nil && bundledCA.IsCA &&
			bundledCA.Subject.CommonName == "Olivares AI local CA" && existing.CheckSignatureFrom(bundledCA) == nil
		if managed && !fileExists(caPath) {
			return false, "", fmt.Errorf("secure: local TLS CA certificate is missing: restore %s from the CA in %s", caPath, certPath)
		}
		if !managed && fileExists(caPath) {
			// Public material suffices to classify ownership. An unused local CA's
			// missing key or expiry must not block a valid operator replacement.
			if data, err := os.ReadFile(caPath); err == nil {
				if block, _ := pem.Decode(data); block != nil {
					if ca, err := x509.ParseCertificate(block.Bytes); err == nil {
						managed = existing.CheckSignatureFrom(ca) == nil
					}
				}
			}
		}
		if !managed {
			fp, err := certFingerprint(certPath)
			return false, fp, err
		}
	}
	ca, caKey, caPEM, err := ensureLocalTLSCA(caPath, caKeyPath, dns, ips)
	if err != nil {
		return false, "", err
	}
	// Only the engine writes its authority; the Appliance Console reads it, maybe read-only.
	if caPath == certPath+".ca" && excludesEmptyName(ca) {
		if ca, caPEM, err = rewriteLocalTLSCA(certPath, caPath, ca, caKey); err != nil {
			return false, "", err
		}
	}
	// A leaf this CA did not sign is never adopted, and never replaced by a new CA: restore the right
	// files. The exceptions are a leaf signed by the CA this engine itself replaced (kept beside the
	// new one as .prev), the Appliance Console's pair, and one that carries an earlier certificate of
	// this same authority (rewriteLocalTLSCA): both are re-issued from the current CA.
	signed := existing != nil && existing.CheckSignatureFrom(ca) == nil
	if existing != nil && (!signed || (bundledCA != nil && !bytes.Equal(bundledCA.Raw, ca.Raw))) {
		rewritten := signed && sameAuthority(bundledCA, ca)
		if !rewritten && !signedByReplacedCA(existing, caPath) {
			return false, "", fmt.Errorf("secure: local TLS CA does not match the server certificate: restore %s and %s", caPath, caKeyPath)
		}
		existing = nil
	}
	if !caPermits(ca, dns, ips) {
		dns, ips = permittedNames(ca, dns, ips)
	}
	if caLimited(ca) {
		dns, ips = leafNamesUnder(ca, dns, ips)
	}
	if existing != nil && sameTLSNames(existing, dns, ips) &&
		existing.NotAfter.After(time.Now().Add(30*24*time.Hour)) {
		fp, err := certFingerprint(certPath)
		return false, fp, err
	}
	key, err := localTLSKey(keyPath)
	if err != nil {
		return false, "", err
	}
	bundle, err := localLeafBundle(ca, caKey, key, caPEM, dns, ips)
	if err != nil {
		return false, "", err
	}
	if !found {
		made, err := createOnce(certPath, bundle, certFilePerm, -1, -1)
		if err != nil {
			return false, "", err
		}
		if !made { // another server of this data directory issued it in the meantime
			return issueTLSCertOnce(certPath, keyPath, caPath, caKeyPath, dns, ips)
		}
	} else if err := writeTLSCertificate(certPath, bundle); err != nil {
		return false, "", err
	}
	fp, err := certFingerprint(certPath)
	return true, fp, err
}

// localLeafBundle is the server's certificate for dns and ips, its key key, signed by ca, followed by
// ca itself (caPEM): the file a client may also use as its trust bundle.
func localLeafBundle(ca *x509.Certificate, caKey, key crypto.Signer, caPEM []byte, dns []string, ips []net.IP) ([]byte, error) {
	leaf, err := localTLSTemplate(pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "olivares"})
	if err != nil {
		return nil, err
	}
	leaf.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	leaf.DNSNames, leaf.IPAddresses = dns, ips
	if leaf.NotAfter.After(ca.NotAfter) {
		leaf.NotAfter = ca.NotAfter
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, key.Public(), caKey)
	if err != nil {
		return nil, fmt.Errorf("secure: create local TLS certificate: %w", err)
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), caPEM...), nil
}

func sameTLSNames(cert *x509.Certificate, dns []string, ips []net.IP) bool {
	if !slices.Equal(cert.DNSNames, dns) || len(cert.IPAddresses) != len(ips) {
		return false
	}
	for i, ip := range ips {
		if !ip.Equal(cert.IPAddresses[i]) {
			return false
		}
	}
	return true
}

func localTLSKey(path string) (crypto.Signer, error) {
	if !fileExists(path) {
		key, keyPEM, err := newTLSKey()
		if err != nil {
			return nil, err
		}
		made, err := createOnce(path, keyPEM, keyFilePerm, -1, -1)
		if err != nil {
			return nil, err
		}
		if made {
			return key, nil
		}
	}
	data, err := readSecret(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("secure: no private key in %s", path)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("secure: parse local TLS key: %w", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("secure: local TLS key is not a signer")
	}
	return signer, nil
}

func newTLSKey() (crypto.Signer, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// NewTLSKeyPEM returns a new key in the form the local TLS pair keeps its keys in, for a caller that
// must place the file itself.
func NewTLSKeyPEM() ([]byte, error) {
	_, keyPEM, err := newTLSKey()
	return keyPEM, err
}

func localTLSTemplate(subject pkix.Name) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	return &x509.Certificate{SerialNumber: serial, Subject: subject,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(selfSignedValidity), BasicConstraintsValid: true}, nil
}

func ensureLocalTLSCA(certPath, keyPath string, dns []string, ips []net.IP) (*x509.Certificate, crypto.Signer, []byte, error) {
	// Losing the CA key must refuse renewal rather than silently changing trust.
	if fileExists(certPath) && !fileExists(keyPath) {
		return nil, nil, nil, fmt.Errorf("secure: local TLS CA key is missing: restore %s", keyPath)
	}
	key, err := localTLSKey(keyPath)
	if err != nil {
		return nil, nil, nil, err
	}
	if fileExists(certPath) {
		pair, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("secure: load local TLS CA: %w", err)
		}
		ca, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, nil, nil, err
		}
		if !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 || !ca.NotAfter.After(time.Now()) {
			return nil, nil, nil, fmt.Errorf("secure: local TLS CA is invalid or expired: %s", certPath)
		}
		data, err := os.ReadFile(certPath)
		return ca, key, data, err
	}
	ca, data, err := localTLSCACert(key, dns, ips)
	if err != nil {
		return nil, nil, nil, err
	}
	made, err := createOnce(certPath, data, certFilePerm, -1, -1)
	if err != nil {
		return nil, nil, nil, err
	}
	if !made { // another server of this data directory signed one in the meantime, and there is only one
		return ensureLocalTLSCA(certPath, keyPath, dns, ips)
	}
	return ca, key, data, nil
}

// buildLocalTLSCA makes a new CA, with a new key, limited to dns and ips, and writes nothing.
func buildLocalTLSCA(dns []string, ips []net.IP) (*x509.Certificate, crypto.Signer, []byte, []byte, error) {
	key, keyPEM, err := newTLSKey()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	ca, data, err := localTLSCACert(key, dns, ips)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return ca, key, data, keyPEM, nil
}

func localTLSCACert(key crypto.Signer, dns []string, ips []net.IP) (*x509.Certificate, []byte, error) {
	ca, err := localTLSTemplate(pkix.Name{Organization: []string{"Olivares AI"}, CommonName: "Olivares AI local CA"})
	if err != nil {
		return nil, nil, err
	}
	ca.IsCA, ca.MaxPathLenZero = true, true
	ca.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	ca.NotAfter = time.Now().AddDate(10, 0, 0)
	// People install this CA as a root (/trust), so what a leaked key could issue is limited to
	// what it is for: TLS servers, for the names below. No code signing, email or client
	// authentication, and no email address or URI name at all (permitNoOtherNames).
	ca.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	ca.PermittedDNSDomainsCritical = true
	ca.PermittedDNSDomains, ca.PermittedIPRanges = localTLSConstraints(dns, ips)
	permitNoOtherNames(ca)
	return signTLSCA(rand.Reader, ca, key)
}

// permitNoOtherNames limits ca to no email address and no URI: the one it permits of each is
// «invalid», a name reserved for nobody (RFC 2606). Excluding the empty name says the same, and
// is what versions up to 1.0.5 wrote, but Java does not read a certificate that holds one, so a
// program on Java, such as Keycloak, could not call the server although it trusts this CA.
func permitNoOtherNames(ca *x509.Certificate) {
	ca.ExcludedEmailAddresses, ca.ExcludedURIDomains = nil, nil
	ca.PermittedEmailAddresses, ca.PermittedURIDomains = []string{"invalid"}, []string{"invalid"}
}

// excludesEmptyName reports whether ca is an authority that Java does not read (permitNoOtherNames).
func excludesEmptyName(ca *x509.Certificate) bool {
	return slices.Contains(ca.ExcludedEmailAddresses, "") || slices.Contains(ca.ExcludedURIDomains, "")
}

// rewriteLocalTLSCA writes the certificate of the server's own authority again, readable by Java,
// and returns it. It is the same authority: its key, its name, the names it is limited to and its
// dates are those of old, so a device that trusts old keeps trusting the server with nothing to
// do, and the record of an earlier rotation follows it.
//
// Several servers of one data directory can do it at the same moment, and no lock holds between
// them on every filesystem (NFS locks no directory). So the new certificate depends on old alone,
// its serial number and its signature too: every server writes the same bytes, each file is
// replaced whole, and nothing is staged under a name that they share. The record goes first. It
// names the new certificate, so a start that stops between the two files is finished by the next
// one, which makes that same certificate.
func rewriteLocalTLSCA(certPath, caPath string, old *x509.Certificate, key crypto.Signer) (*x509.Certificate, []byte, error) {
	again := *old
	sum := sha256.Sum256(old.Raw)
	again.SerialNumber = new(big.Int).SetBytes(sum[:16]) // two certificates of one issuer never share a number
	permitNoOtherNames(&again)
	ca, data, err := signTLSCA(nil, &again, key)
	if err != nil {
		return nil, nil, err
	}
	if err := publishFault("rewrite-record"); err != nil {
		return nil, nil, err
	}
	if r, ok := ReadCARotation(certPath); ok {
		if err := writeCARotation(caRotationPath(certPath), r, ca); err != nil {
			return nil, nil, err
		}
	}
	if err := publishFault("rewrite-ca"); err != nil {
		return nil, nil, err
	}
	if err := writeTLSCertificate(caPath, data); err != nil {
		return nil, nil, err
	}
	return ca, data, publishFault("rewritten")
}

// signTLSCA signs ca with its own key. Without random the signature is the one RFC 6979 derives
// from the key and the certificate, so the same certificate is signed the same way each time.
func signTLSCA(random io.Reader, ca *x509.Certificate, key crypto.Signer) (*x509.Certificate, []byte, error) {
	der, err := x509.CreateCertificate(random, ca, ca, key.Public(), key)
	if err != nil {
		return nil, nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	return parsed, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// localTLSConstraints are the NameConstraints of a new local CA: the DNS names and the IP
// addresses it is made for, each address as a subtree of exactly that address (/32 or /128),
// and always localhost and loopback. Never a LAN range and never a whole zone but the names
// themselves (a DNS constraint also covers the subdomains of its name).
func localTLSConstraints(dns []string, ips []net.IP) ([]string, []*net.IPNet) {
	domains := []string{"localhost"}
	for _, name := range dns {
		if name = strings.ToLower(name); name != "" && !slices.Contains(domains, name) {
			domains = append(domains, name)
		}
	}
	ranges := []*net.IPNet{hostNet(net.IPv4(127, 0, 0, 1)), hostNet(net.IPv6loopback)}
	for _, ip := range ips {
		n := hostNet(ip)
		if n != nil && !slices.ContainsFunc(ranges, func(r *net.IPNet) bool { return r.String() == n.String() }) {
			ranges = append(ranges, n)
		}
	}
	return domains, ranges
}

func hostNet(ip net.IP) *net.IPNet {
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: net.CIDRMask(32, 32)}
	}
	if len(ip) == net.IPv6len {
		return &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)}
	}
	return nil
}

// caLimited reports whether the CA carries NameConstraints: one made by this version.
func caLimited(ca *x509.Certificate) bool {
	return len(ca.PermittedDNSDomains) > 0 || len(ca.PermittedIPRanges) > 0
}

func dnsPermitted(ca *x509.Certificate, name string) bool {
	name = strings.ToLower(name)
	return slices.ContainsFunc(ca.PermittedDNSDomains, func(d string) bool { return name == d || strings.HasSuffix(name, "."+d) })
}

func ipPermitted(ca *x509.Certificate, ip net.IP) bool {
	return slices.ContainsFunc(ca.PermittedIPRanges, func(r *net.IPNet) bool { return r.Contains(ip) })
}

// caPermits reports whether a leaf for dns and ips is valid under ca's NameConstraints. A CA
// with none (made before the limit) permits every name.
func caPermits(ca *x509.Certificate, dns []string, ips []net.IP) bool {
	if !caLimited(ca) {
		return true
	}
	for _, name := range dns {
		if !dnsPermitted(ca, name) {
			return false
		}
	}
	for _, ip := range ips {
		if !ipPermitted(ca, ip) {
			return false
		}
	}
	return true
}

// leafNamesUnder are the names a leaf from the limited CA carries: every name the CA was made for
// (namesOfCA), in the order it was made with, then each of dns and ips, names it permits, that is
// not one of them (a subdomain of one of its names). The leaf so follows the authority, not the
// machine it runs on or the order its names are read in: the server is reached at its names after
// a restore onto another machine or a change of address, and a start under the same authority
// issues nothing.
func leafNamesUnder(ca *x509.Certificate, dns []string, ips []net.IP) ([]string, []net.IP) {
	leafDNS, leafIPs := namesOfCA(ca)
	for _, name := range dns {
		if !slices.ContainsFunc(leafDNS, func(d string) bool { return strings.EqualFold(d, name) }) {
			leafDNS = append(leafDNS, name)
		}
	}
	for _, ip := range ips {
		if !slices.ContainsFunc(leafIPs, ip.Equal) {
			leafIPs = append(leafIPs, ip)
		}
	}
	return leafDNS, leafIPs
}

// permittedNames keeps the names a limited CA permits.
func permittedNames(ca *x509.Certificate, dns []string, ips []net.IP) ([]string, []net.IP) {
	var d []string
	var i []net.IP
	for _, name := range dns {
		if dnsPermitted(ca, name) {
			d = append(d, name)
		}
	}
	for _, ip := range ips {
		if ipPermitted(ca, ip) {
			i = append(i, ip)
		}
	}
	return d, i
}

// CAScopeOfFile reads the local CA certificate at path and returns the names it is limited to
// (without localhost and loopback, which every limited CA permits) and whether it is limited at
// all. ok is false when the file holds no CA certificate. A CA from before the limit reports
// limited false: it is not limited to this server's names.
func CAScopeOfFile(path string) (names []string, limited bool, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, false
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, false, false
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !ca.IsCA {
		return nil, false, false
	}
	if !caLimited(ca) {
		return nil, false, true
	}
	names = []string{}
	for _, d := range ca.PermittedDNSDomains {
		if d != "localhost" {
			names = append(names, d)
		}
	}
	for _, r := range ca.PermittedIPRanges {
		if !r.IP.IsLoopback() {
			names = append(names, r.IP.String())
		}
	}
	return names, true, true
}

// The new CA, its key and the leaf it signs are three files, so a rotation is published as one
// recoverable step: all three are staged whole beside their names (.new), a marker says the stage is
// complete, and the renames are rolled forward; an earlier start that stopped anywhere is finished by
// recoverTLSJournal at the next start, and a stage that was never completed is discarded. Before the
// marker the old files are untouched. The CA being replaced stays beside the new one as .prev (its
// certificate only), so a pair it signed for another server, the Appliance Console's, is recognized
// as ours to re-issue and an unrelated installation's is still refused.

// tlsPublishFault lets a test stop a rotation or a retirement at a named boundary.
var tlsPublishFault func(step string) error

func publishFault(step string) error {
	if tlsPublishFault != nil {
		return tlsPublishFault(step)
	}
	return nil
}

// tlsRotation is a new authority published in place of the old one, with the leaf it signs
// (CARotation records it). Nothing replaces an authority on its own (issueTLSCert): an administrator
// saving a server address the authority does not cover does (CoverHostWithNewLocalCA), and a start
// still finishes one an earlier version left staged (recoverTLSJournal). Its record stays shown for
// as long as that authority is served. recorded: the engine has audited it already, as the
// administrator's request (server.ca.replaced), so a start does not audit it again.
type tlsRotation struct {
	caKeyPEM, caPEM []byte
	recorded        bool
}

func commitTLSRotation(certPath, caPath, caKeyPath string, r *tlsRotation, bundle []byte) error {
	if old, err := os.ReadFile(caPath); err == nil {
		if err := writeTLSCertificate(caPath+".prev", old); err != nil {
			return err
		}
	}
	if err := writeSecret(caKeyPath+".new", r.caKeyPEM); err != nil {
		return err
	}
	if err := publishFault("stage-ca-key"); err != nil {
		return err
	}
	if err := writeTLSCertificate(caPath+".new", r.caPEM); err != nil {
		return err
	}
	if err := publishFault("stage-ca"); err != nil {
		return err
	}
	if err := writeTLSCertificate(certPath+".new", bundle); err != nil {
		return err
	}
	if err := publishFault("stage-leaf"); err != nil {
		return err
	}
	if err := stageCARotation(certPath, r.caPEM, r.recorded); err != nil {
		return err
	}
	if err := publishFault("stage-record"); err != nil {
		return err
	}
	if err := writeSecret(certPath+".rotate", []byte("rotate\n")); err != nil {
		return err
	}
	if err := publishFault("marker"); err != nil {
		return err
	}
	return finishTLSRotation(certPath, caPath, caKeyPath)
}

func finishTLSRotation(certPath, caPath, caKeyPath string) error {
	for _, f := range []struct{ step, path string }{{"rename-ca-key", caKeyPath}, {"rename-ca", caPath}, {"rename-leaf", certPath}, {"rename-record", caRotationPath(certPath)}} {
		if !fileExists(f.path + ".new") {
			continue
		}
		if err := publishFault(f.step); err != nil {
			return err
		}
		if err := os.Rename(f.path+".new", f.path); err != nil {
			return fmt.Errorf("secure: publish %s: %w", f.path, err)
		}
	}
	// The renames reach the disk before the marker that would finish them goes.
	if err := syncDirsOf(certPath, caKeyPath); err != nil {
		return err
	}
	if err := publishFault("remove-marker"); err != nil {
		return err
	}
	if err := os.Remove(certPath + ".rotate"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// recoverTLSJournal finishes what an earlier start began, or discards what it never completed.
// Version 1.0.6 also wrote an authority again for Java through this journal (rewriteLocalTLSCA).
func recoverTLSJournal(certPath, caPath, caKeyPath string) error {
	switch {
	case fileExists(certPath + ".retire"):
		return finishTLSRetirement(certPath, caPath, caKeyPath)
	case fileExists(certPath + ".rotate"):
		return finishTLSRotation(certPath, caPath, caKeyPath)
	}
	for _, staged := range []string{certPath + ".new", caPath + ".new", caKeyPath + ".new", caRotationPath(certPath) + ".new"} {
		// Only a staging file that is there: the caller may read the CA's directory read-only (Cockpit's
		// certificate unit), where unlink answers EROFS even for a missing file.
		if _, err := os.Lstat(staged); os.IsNotExist(err) {
			continue
		}
		if err := removeStaged(staged); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// removeStaged removes a staging file an earlier start left (a test stands in a read-only file system).
var removeStaged = os.Remove

// sameAuthority reports whether a and b are certificates of one authority: one name and one key.
func sameAuthority(a, b *x509.Certificate) bool {
	return a != nil && b != nil && bytes.Equal(a.RawSubject, b.RawSubject) &&
		bytes.Equal(a.RawSubjectPublicKeyInfo, b.RawSubjectPublicKeyInfo)
}

// LocalCARewritten reports whether the authority beside certPath has another certificate than
// before, a CA certificate in PEM (LocalCAOfFile), for the same name and key: what a start does
// to one that Java does not read. Its fingerprint changes and what trusts it does not notice.
func LocalCARewritten(before []byte, certPath string) bool {
	block, _ := pem.Decode(before)
	if block == nil {
		return false
	}
	old, err := x509.ParseCertificate(block.Bytes)
	now := localCACertificate(certPath + ".ca")
	return err == nil && sameAuthority(now, old) && !bytes.Equal(now.Raw, old.Raw)
}

// LocalCAToRewrite reports whether the server's next start writes the certificate of its own authority again
// (rewriteLocalTLSCA): the one beside certPath is one that Java does not read, and it signed the certificate that the
// server serves. With a company certificate the server leaves its unused authority as it is.
func LocalCAToRewrite(certPath string) bool {
	ca := localCACertificate(certPath + ".ca")
	return ca != nil && excludesEmptyName(ca) && signedByLocalCA(certPath, certPath+".ca")
}

// signedByReplacedCA reports whether leaf was signed by the CA this engine replaced (.prev).
func signedByReplacedCA(leaf *x509.Certificate, caPath string) bool {
	data, err := os.ReadFile(caPath + ".prev")
	if err != nil {
		return false
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return false
	}
	prev, err := x509.ParseCertificate(block.Bytes)
	return err == nil && leaf.CheckSignatureFrom(prev) == nil
}

// CAReplacement is what replacing the server's own authority changed: the SHA-256 fingerprints of
// the old and the new authority, in the colon form LocalCA gives. Never key material.
type CAReplacement struct{ OldSHA256, NewSHA256 string }

// CoverHostWithNewLocalCA makes the new authority an administrator's saved server address needs
// when the server's own authority does not cover it (Settings › Server address, past the step-up;
// the confirmation says so). The new authority is limited to exactly the names the server is
// reached by (localTLSNames(host): the saved host and this machine's names and LAN addresses), with
// a new key; the leaf it signs names the same and keeps its key, so a pin on it survives. Both are
// published with the rotation's journal (commitTLSRotation), so a start after an interruption
// finishes it, and the record the console shows is written in the same step, marked as audited:
// the caller audits the request. Nothing is replaced (replaced false) when the authority is one
// from before the limit (it signs any name) or already permits host; ErrNoLocalTLSPair when the
// pair served is not the server's own (a company certificate). A start never calls it.
func CoverHostWithNewLocalCA(certPath, keyPath, host string) (r CAReplacement, replaced bool, err error) {
	defer lockTLSFiles(certPath)()
	caPath, caKeyPath := certPath+".ca", keyPath+".ca"
	if err := recoverTLSJournal(certPath, caPath, caKeyPath); err != nil {
		return CAReplacement{}, false, err
	}
	if !fileExists(certPath) || !signedByLocalCA(certPath, caPath) {
		return CAReplacement{}, false, ErrNoLocalTLSPair
	}
	old := localCACertificate(caPath)
	host = strings.Trim(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), "."), "[]")
	if ip := net.ParseIP(host); !caLimited(old) || host == "" || (ip != nil && ipPermitted(old, ip)) || (ip == nil && dnsPermitted(old, host)) {
		return CAReplacement{}, false, nil
	}
	dns, ips := localTLSNames(host)
	ca, caKey, caPEM, caKeyPEM, err := buildLocalTLSCA(dns, ips)
	if err != nil {
		return CAReplacement{}, false, err
	}
	key, err := localTLSKey(keyPath)
	if err != nil {
		return CAReplacement{}, false, err
	}
	bundle, err := localLeafBundle(ca, caKey, key, caPEM, dns, ips)
	if err != nil {
		return CAReplacement{}, false, err
	}
	if err := commitTLSRotation(certPath, caPath, caKeyPath, &tlsRotation{caKeyPEM: caKeyPEM, caPEM: caPEM, recorded: true}, bundle); err != nil {
		return CAReplacement{}, false, err
	}
	if err := recordUncoveredNames(certPath, dns, ips); err != nil {
		return CAReplacement{}, false, err
	}
	oldSum, newSum := sha256.Sum256(old.Raw), sha256.Sum256(ca.Raw)
	return CAReplacement{OldSHA256: colonHex(oldSum[:]), NewSHA256: colonHex(newSum[:])}, true, nil
}

// RetireLocalCA removes the managed local CA and the leaf signed by it, keeping the leaf key
// so a pin on it survives, and the CA certificate beside where it was as .prev. The next start makes a
// new limited CA for the server's names, and every device must trust the server again. It is what
// replacing an older unlimited CA does. The removal is journaled: a start after an interruption
// finishes it.
func RetireLocalCA(certPath, keyPath string) error {
	return retireLocalCA(certPath, keyPath, retireAuthority)
}

// RetireLocalCAAndServerKey is RetireLocalCA for an administrator who no longer trusts the keys of
// this data directory: the server's own key goes too, so the next start makes a new one with the
// new authority, and a pin on the old key does not survive.
func RetireLocalCAAndServerKey(certPath, keyPath string) error {
	return retireLocalCA(certPath, keyPath, retireAuthorityAndServerKey)
}

// What the marker of a retirement says is retired. A version that knows only the first keeps the
// server's key.
const (
	retireAuthority             = "retire\n"
	retireAuthorityAndServerKey = "retire with the server key\n"
)

func retireLocalCA(certPath, keyPath, what string) error {
	defer lockTLSFiles(certPath)()
	caPath, caKeyPath := certPath+".ca", keyPath+".ca"
	// Under the same lock as an upload: a company certificate served now is not the server's own
	// leaf to remove, and its authority is not the one to retire.
	if fileExists(certPath) && !signedByLocalCA(certPath, caPath) {
		return ErrNoLocalTLSPair
	}
	if old, err := os.ReadFile(caPath); err == nil {
		if err := writeTLSCertificate(caPath+".prev", old); err != nil {
			return err
		}
	}
	if err := writeSecret(certPath+".retire", []byte(what)); err != nil {
		return err
	}
	if err := publishFault("retire-marker"); err != nil {
		return err
	}
	return finishTLSRetirement(certPath, caPath, caKeyPath)
}

func finishTLSRetirement(certPath, caPath, caKeyPath string) error {
	what, err := os.ReadFile(certPath + ".retire")
	if os.IsNotExist(err) { // another server of this data directory finished it, and may have made the new pair
		return nil
	}
	if err != nil {
		return err
	}
	retired := []struct{ step, path string }{{"retire-leaf", certPath}, {"retire-ca", caPath}, {"retire-ca-key", caKeyPath}}
	if string(what) == retireAuthorityAndServerKey { // written only beside the server's own pair, whose authority's key is keyPath.ca
		retired = append(retired, struct{ step, path string }{"retire-server-key", strings.TrimSuffix(caKeyPath, ".ca")})
	}
	for _, f := range retired {
		if err := publishFault(f.step); err != nil {
			return err
		}
		if err := os.Remove(f.path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("secure: retire the local CA: %w", err)
		}
	}
	// The removals reach the disk before the marker that would finish them goes.
	if err := syncDirsOf(certPath, caKeyPath); err != nil {
		return err
	}
	if err := publishFault("retire-remove-marker"); err != nil {
		return err
	}
	if err := os.Remove(certPath + ".retire"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Publish certificates atomically, just like their private keys. Keeping the
// leaf key avoids a mismatched pair during renewal and preserves SPKI pins.
func writeTLSCertificate(path string, data []byte) error {
	return replaceFile(path, data, certFilePerm, -1, -1)
}

// localCACertificate reads the CA certificate at path, or nil.
func localCACertificate(path string) *x509.Certificate {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !ca.IsCA {
		return nil
	}
	return ca
}

// namesOfCA are the names a limited CA permits: its DNS names and the addresses of its exact
// (/32 or /128) subtrees, in the order localTLSConstraints wrote them.
func namesOfCA(ca *x509.Certificate) ([]string, []net.IP) {
	dns := slices.Clone(ca.PermittedDNSDomains)
	var ips []net.IP
	for _, r := range ca.PermittedIPRanges {
		if ones, bits := r.Mask.Size(); ones == bits {
			ips = append(ips, r.IP)
		}
	}
	return dns, ips
}

// CARotation is the record of an authority that replaced the old one because the server's address
// changed outside the names the old one was limited to: an administrator saved that address
// (CoverHostWithNewLocalCA), or an earlier version did it on its own. Every device has to trust the
// server again. The engine audits it once (MarkCARotationRecorded, or Recorded already when the
// administrator's request was audited) and the console shows it for as long as that authority is
// the one served.
type CARotation struct {
	At time.Time `json:"at"`
	// Names are what the new authority is limited to (without localhost and loopback).
	Names []string `json:"names"`
	// CASHA256 ties the record to the authority it made, so a later replacement ends the notice.
	CASHA256 string `json:"ca_sha256"`
	Recorded bool   `json:"recorded"`
}

func caRotationPath(certPath string) string { return certPath + ".ca.rotated" }

// stageCARotation writes the record of the authority in caPEM beside its final name; the rotation's
// marker is written after it and finishTLSRotation renames it, so a start that finishes an
// interrupted rotation leaves the record too.
func stageCARotation(certPath string, caPEM []byte, recorded bool) error {
	block, _ := pem.Decode(caPEM)
	if block == nil {
		return fmt.Errorf("secure: no CA certificate to record")
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	names, _ := namesOfLimitedCA(ca)
	return writeCARotation(caRotationPath(certPath)+".new", CARotation{At: time.Now().UTC(), Names: names, Recorded: recorded}, ca)
}

// writeCARotation writes r at path as the record of the authority whose certificate is ca.
func writeCARotation(path string, r CARotation, ca *x509.Certificate) error {
	sum := sha256.Sum256(ca.Raw)
	r.CASHA256 = hex.EncodeToString(sum[:])
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeSecret(path, data)
}

// namesOfLimitedCA are a limited CA's names without localhost and loopback.
func namesOfLimitedCA(ca *x509.Certificate) ([]string, bool) {
	if !caLimited(ca) {
		return nil, false
	}
	names := []string{}
	for _, d := range ca.PermittedDNSDomains {
		if d != "localhost" {
			names = append(names, d)
		}
	}
	for _, r := range ca.PermittedIPRanges {
		if !r.IP.IsLoopback() {
			names = append(names, r.IP.String())
		}
	}
	return names, true
}

// ReadCARotation returns the record of the replacement of the authority served now.
func ReadCARotation(certPath string) (CARotation, bool) {
	data, err := os.ReadFile(caRotationPath(certPath))
	if err != nil {
		return CARotation{}, false
	}
	var r CARotation
	if json.Unmarshal(data, &r) != nil {
		return CARotation{}, false
	}
	ca := localCACertificate(certPath + ".ca")
	if ca == nil {
		return CARotation{}, false
	}
	sum := sha256.Sum256(ca.Raw)
	if hex.EncodeToString(sum[:]) != r.CASHA256 {
		return CARotation{}, false
	}
	return r, true
}

// MarkCARotationRecorded says the engine has audited the rotation, so a restart does not audit it again.
func MarkCARotationRecorded(certPath string) error {
	r, ok := ReadCARotation(certPath)
	if !ok || r.Recorded {
		return nil
	}
	r.Recorded = true
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeSecret(caRotationPath(certPath), data)
}
