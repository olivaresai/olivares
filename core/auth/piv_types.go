// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"regexp"
)

// PIV route errors.
var (
	// ErrPIVNotConfigured means this deployment has no PIV client-CA configured;
	// the route reports the honest 501 seam.
	ErrPIVNotConfigured = errors.New("auth: piv/cac is not configured on this deployment")
	// ErrPIVVerification means the presented certificate failed verification
	// (absent, untrusted chain, revoked/unknown OCSP, or not bound to the
	// calling user). Deliberately coarse toward the client; the ledger records
	// the category.
	ErrPIVVerification = errors.New("auth: piv verification failed")
)

// PIVRoleRule maps a certificate subject to a panel role label. The first rule
// whose pattern matches the leaf's subject DN string wins. The label is
// surfaced on the status endpoint (cert-to-role mapping); it grants
// nothing by itself — authorization stays with RBAC/ABAC.
type PIVRoleRule struct {
	// Subject is a compiled pattern matched against the leaf subject DN
	// (pkix.Name.String() form, e.g. "CN=Jane Doe,OU=Agency,O=U.S. Government").
	Subject *regexp.Regexp
	// Role is the label reported for a matching certificate.
	Role string
}

// PIV revocation check mode constants.
const (
	// PIVRevocationModeOCSPThenCRL tries AIA OCSP first and falls back to CDP CRL
	// (and configured static CRLs). This is the default when RevocationMode is empty.
	PIVRevocationModeOCSPThenCRL = "ocsp_then_crl"
	// PIVRevocationModeOCSPOnly checks AIA OCSP only (plus any static CRLs).
	PIVRevocationModeOCSPOnly = "ocsp_only"
	// PIVRevocationModeCRLOnly checks static CRLs and CDP CRLs without contacting OCSP.
	PIVRevocationModeCRLOnly = "crl_only"
)

// PIV revocation method result constants.
const (
	PIVRevocationMethodOCSP      = "ocsp"
	PIVRevocationMethodCRL       = "crl"
	PIVRevocationMethodOCSPCRL   = "ocsp+crl"
	PIVRevocationMethodStaticCRL = "static_crl"
)

// PIV revocation status union values shared with the API and audit log.
const (
	PIVRevocationStatusGood    = "good"
	PIVRevocationStatusRevoked = "revoked"
	PIVRevocationStatusUnknown = "unknown"
)

// PIVRevocationConfig configures full-chain OCSP and CRL revocation checks
// across the leaf certificate and every intermediate CA in a verified chain.
type PIVRevocationConfig struct {
	// Mode selects the revocation strategy: "" / "ocsp_then_crl" (default),
	// "ocsp_only", or "crl_only".
	Mode string
	// StaticCRLs holds operator-supplied offline CRLs checked before network
	// fetches (and used exclusively in air-gapped estates).
	StaticCRLs []*x509.RevocationList
	// AllowPrivateEndpoints permits AIA OCSP and CDP CRL fetches to loopback,
	// link-local, or RFC 1918 private addresses. Default false (SSRF guard).
	AllowPrivateEndpoints bool
	// AllowUnknown permits elevation when revocation status is "unknown".
	// Never overrides "revoked" and must remain false when qualified certificates
	// are required.
	AllowUnknown bool
}

// PIVRevocationLinkResult records the revocation outcome for a single
// subject-issuer link in a verified X.509 certificate chain.
type PIVRevocationLinkResult struct {
	// Depth is the zero-based position of the subject certificate in the chain
	// (0 = leaf, 1..N-1 = intermediate CAs).
	Depth int
	// Status is "good", "revoked", or "unknown".
	Status string
	// Method is the mechanism that produced Status ("ocsp", "crl", "static_crl",
	// or empty when status is "unknown").
	Method string
	// Reason holds a coarse, non-sensitive diagnostic code when Status is not "good".
	Reason string
}

// PIVRevocationResult aggregates full-chain revocation verification across the
// leaf and every intermediate CA in a verified certificate chain.
type PIVRevocationResult struct {
	// Status is the worst-case chain outcome: "revoked" if any link is revoked,
	// "unknown" if any link is unknown, and "good" only if every link is good.
	Status string
	// Method summarizes the mechanisms used across the chain ("ocsp", "crl",
	// "ocsp+crl", or "static_crl").
	Method string
	// ChainDepth is the number of non-root certificates evaluated (leaf + intermediates).
	ChainDepth int
	// Links holds the per-link revocation outcomes ordered leaf-first.
	Links []PIVRevocationLinkResult
}

// ValidPIVRevocationMode reports whether mode is empty (default) or one of the
// recognized revocation mode constants.
func ValidPIVRevocationMode(mode string) bool {
	switch mode {
	case "", PIVRevocationModeOCSPThenCRL, PIVRevocationModeOCSPOnly, PIVRevocationModeCRLOnly:
		return true
	default:
		return false
	}
}

// NormalizedPIVRevocationMode returns the effective revocation mode, mapping an
// empty string to PIVRevocationModeOCSPThenCRL, or an error for unknown modes.
func NormalizedPIVRevocationMode(mode string) (string, error) {
	if mode == "" {
		return PIVRevocationModeOCSPThenCRL, nil
	}
	if !ValidPIVRevocationMode(mode) {
		return "", fmt.Errorf("auth: invalid piv revocation mode %q", mode)
	}
	return mode, nil
}

// PIVConfig configures the PIV/CAC route. Built by the composition root from
// OLIVARES_PIV_CONFIG; nil disables the route (fail-closed).
type PIVConfig struct {
	// Roots is the trust anchor pool the client chain must verify against (the
	// agency/issuing CA, NOT the web PKI).
	Roots *x509.CertPool
	// RoleMap is the ordered cert-to-role mapping (first match wins).
	RoleMap []PIVRoleRule
	// AllowOCSPUnknown lets a deployment WITHOUT a reachable OCSP responder
	// elevate on an otherwise-valid chain ("unknown" revocation state). Default
	// false: unknown is treated as unverified and refused.
	AllowOCSPUnknown bool
	// HTTPClient performs the OCSP fetch; nil uses a 5-second-timeout client.
	HTTPClient *http.Client
	// Authorize is the private composition root's live entitlement check.
	// A missing policy refuses new elevation; diagnostic reads remain available.
	Authorize func(operation string) error
	// RequireQualifiedCert requires ETSI EN 319 412-5 id-etsi-qcs-QcCompliance
	// (0.4.0.1862.1.1) in the leaf certificate's id-pe-qcStatements extension.
	RequireQualifiedCert bool
	// RequireQSCD requires ETSI EN 319 412-5 id-etsi-qcs-QcSSCD (0.4.0.1862.1.4)
	// in the leaf certificate's id-pe-qcStatements extension.
	RequireQSCD bool
	// AllowedQCTypes restricts the certificate's id-etsi-qcs-QcType values to a
	// subset of {"esign", "eseal", "web"}; empty permits any type when qualified.
	AllowedQCTypes []string
	// RevocationMode selects the full-chain revocation strategy: "" /
	// "ocsp_then_crl" (default), "ocsp_only", or "crl_only".
	RevocationMode string
	// StaticCRLs holds optional operator-loaded offline CRLs verified against the
	// issuing CA before network revocation lookups.
	StaticCRLs []*x509.RevocationList
	// AllowPrivateRevocationEndpoints permits AIA OCSP and CDP CRL fetches to
	// private/loopback/link-local addresses. Default false (SSRF guard).
	AllowPrivateRevocationEndpoints bool
}

// RevocationConfig returns the effective full-chain revocation configuration
// derived from PIVConfig.
func (c *PIVConfig) RevocationConfig() PIVRevocationConfig {
	if c == nil {
		return PIVRevocationConfig{Mode: PIVRevocationModeOCSPThenCRL}
	}
	mode := c.RevocationMode
	if mode == "" {
		mode = PIVRevocationModeOCSPThenCRL
	}
	return PIVRevocationConfig{
		Mode:                  mode,
		StaticCRLs:            c.StaticCRLs,
		AllowPrivateEndpoints: c.AllowPrivateRevocationEndpoints,
		AllowUnknown:          c.AllowOCSPUnknown,
	}
}

// PIVStatus is the verifier's view of the presented client certificate — the
// exact shape the panel renders (subject / cert-to-role / OCSP).
type PIVStatus struct {
	Presented  bool   `json:"presented"`
	Subject    string `json:"subject,omitempty"`
	Issuer     string `json:"issuer,omitempty"`
	MappedRole string `json:"mapped_role,omitempty"`
	// OCSP is "good", "revoked" or "unknown" (closed union shared with the panel).
	OCSP     string `json:"ocsp,omitempty"`
	NotAfter string `json:"not_after,omitempty"`
	// Qualified is true when the leaf carries ETSI QcCompliance (0.4.0.1862.1.1).
	Qualified bool `json:"qualified,omitempty"`
	// QSCD is true when the leaf carries ETSI QcSSCD (0.4.0.1862.1.4).
	QSCD bool `json:"qscd,omitempty"`
	// QCTypes lists recognized ETSI QcType labels ("esign", "eseal", "web").
	QCTypes []string `json:"qc_types,omitempty"`
	// RevocationMethod records the mechanism used ("ocsp", "crl", "ocsp+crl", "static_crl").
	RevocationMethod string `json:"revocation_method,omitempty"`
	// RevocationChainDepth is the number of non-root certificates verified (leaf + intermediates).
	RevocationChainDepth int `json:"revocation_chain_depth,omitempty"`
	// chainOK is verifier-internal: the chain verified against Roots.
	chainOK bool //nolint:unused // used by enterprise overlay core-overlay/auth/authentication_ceremony_enterprise_test.go
	// chain is the verified chain (leaf first) for the OCSP issuer lookup.
	chain []*x509.Certificate //nolint:unused // used by enterprise overlay core-overlay/auth/piv_enterprise.go
}

// String renders a compact operational summary (no key material).
func (s PIVStatus) String() string {
	return fmt.Sprintf("piv{presented:%t ocsp:%s role:%q}", s.Presented, s.OCSP, s.MappedRole)
}
