// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
)

// ServerCertificate is the certificate the engine serves now, as Settings › Server address shows it.
// Everything in it is public: every TLS client receives the certificate. The private key is never
// part of it.
type ServerCertificate struct {
	// Source: own_authority (the server's own CA signed it), uploaded (an administrator's company
	// certificate, or a pair placed in the data directory), deployment (--tls-cert and --tls-key
	// name it), or none (the engine serves plain HTTP).
	Source            string   `json:"source"`
	Subject           string   `json:"subject,omitempty"`
	Issuer            string   `json:"issuer,omitempty"`
	DNSNames          []string `json:"dns_names"`
	IPAddresses       []string `json:"ip_addresses"`
	NotBefore         string   `json:"not_before,omitempty"`
	NotAfter          string   `json:"not_after,omitempty"`
	FingerprintSHA256 string   `json:"fingerprint_sha256,omitempty"`
	// ExpiresSoon: the certificate expires within 30 days, or has expired.
	ExpiresSoon bool `json:"expires_soon"`
	// Address is the host the certificate must name (the server address the engine runs on); empty
	// when none is declared. CoversAddress says whether the served certificate names it.
	Address       string `json:"address"`
	CoversAddress bool   `json:"covers_address"`
	// Uploadable: an administrator may upload a company certificate here (not when the deployment
	// names the pair, or the engine serves plain HTTP).
	Uploadable  bool   `json:"uploadable"`
	AdminStepUp string `json:"admin_step_up"`
}

// ServerCertificateControl is what serve gives the certificate routes: the served certificate,
// the address it must name, and the two actions on the TLS files. nil Install and Revert, or
// Deployment, refuse both.
type ServerCertificateControl struct {
	// Deployment: --tls-cert and --tls-key name the pair; it is theirs to change.
	Deployment bool
	// Served describes the certificate served now, and whether the server's own authority signed it.
	Served func() (summary secure.CertificateSummary, ownAuthority bool, ok bool)
	// Host is the address the certificate must name: the one the engine runs on.
	Host func() string
	// Install serves a checked pair, with no restart.
	Install func(*secure.ValidTLSPair) error
	// Revert serves the server's own authority again; secure.ErrNoUploadedTLSPair when it is served.
	Revert func() error
}

// TLSFilesCertificateControl is the control over the pair at certPath and keyPath that loader
// serves: an upload and a revert write those files, and the loader serves the result at its next
// handshake. host is the address the certificate must name; deployment says --tls-cert and
// --tls-key name the files, so nothing may change them. core/secure takes one lock per pair for an
// upload, a revert and a CA replacement, so changes to the same files never interleave.
func TLSFilesCertificateControl(loader *secure.CertificateLoader, certPath, keyPath string, host func() string, deployment bool) *ServerCertificateControl {
	return &ServerCertificateControl{
		Deployment: deployment,
		Served: func() (secure.CertificateSummary, bool, bool) {
			summary, ok := loader.Served()
			_, _, own := loader.LocalCA()
			return summary, own, ok
		},
		Host: host,
		Install: func(p *secure.ValidTLSPair) error {
			if err := secure.InstallTLSPair(certPath, keyPath, p, time.Now()); err != nil {
				return err
			}
			return loader.Load()
		},
		Revert: func() error {
			name := ""
			if host != nil {
				name = host()
			}
			if err := secure.RevertToLocalTLS(certPath, keyPath, name, time.Now()); err != nil {
				return err
			}
			return loader.Load()
		},
	}
}

// SetServerCertificate gives the certificate routes the engine's TLS files (serve sets it once TLS
// is ready, before the listener starts). nil leaves the routes with nothing to change.
func (s *Server) SetServerCertificate(c *ServerCertificateControl) { s.serverCert = c }

func (s *Server) serverCertificateState(ctx context.Context) (ServerCertificate, error) {
	policy, err := s.authr.AdminStepUp(ctx)
	if err != nil {
		return ServerCertificate{}, err
	}
	state := ServerCertificate{Source: "none", DNSNames: []string{}, IPAddresses: []string{}, AdminStepUp: policy}
	c := s.serverCert
	if c == nil || c.Served == nil {
		return state, nil
	}
	if c.Host != nil {
		state.Address = c.Host()
	}
	summary, own, ok := c.Served()
	if !ok {
		return state, nil
	}
	switch {
	case c.Deployment:
		state.Source = "deployment"
	case own:
		state.Source = "own_authority"
	default:
		state.Source = "uploaded"
	}
	state.Uploadable = !c.Deployment && c.Install != nil
	state.Subject, state.Issuer = summary.Subject, summary.Issuer
	state.DNSNames = append(state.DNSNames, summary.DNSNames...)
	state.IPAddresses = append(state.IPAddresses, summary.IPAddresses...)
	state.NotBefore = summary.NotBefore.UTC().Format(time.RFC3339)
	state.NotAfter = summary.NotAfter.UTC().Format(time.RFC3339)
	state.FingerprintSHA256 = summary.FingerprintSHA256
	state.ExpiresSoon = time.Until(summary.NotAfter) < secure.TLSExpiryWarning
	state.CoversAddress = summary.Covers(state.Address)
	return state, nil
}

func (s *Server) handleServerCertificateGet(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	state, err := s.serverCertificateState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

// certificateChangeAllowed is the gate both changes share: a configured administrative step-up
// (totp or passkey), satisfied by this session, and a pair the engine may change.
func (s *Server) certificateChangeAllowed(w http.ResponseWriter, r *http.Request, mc ModuleContext) bool {
	policy, err := s.authr.AdminStepUp(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return false
	}
	if policy == auth.StepUpNone {
		writeAPIError(w, http.StatusConflict, "exposure_requires_step_up", "Set Settings › Sign-in › Extra check for administrative actions to an authenticator code or a passkey before changing the server's certificate.")
		return false
	}
	if !s.requireStepUp(w, r, mc.Principal) {
		return false
	}
	if c := s.serverCert; c == nil || c.Deployment || c.Install == nil || c.Revert == nil {
		writeAPIError(w, http.StatusConflict, "certificate_set_by_deployment", "--tls-cert and --tls-key (or --insecure) set this server's certificate: change it there.")
		return false
	}
	return true
}

// handleServerCertificatePut checks an uploaded company certificate chain and its private key and
// serves them with no restart. An upload that fails a check changes nothing and is answered with
// what to fix. The key is written where the server keeps its TLS key and no route reads it back.
// Audited: the request before any file changes, the result after.
func (s *Server) handleServerCertificatePut(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.certificateChangeAllowed(w, r, mc) {
		return
	}
	var in struct {
		CertificatePEM string `json:"certificate_pem"`
		PrivateKeyPEM  string `json:"private_key_pem"`
	}
	if err := DecodeRequestBody(w, r, &in, RequestBodySpec{MaxBytes: 3 * secure.MaxUploadedPEM}); err != nil {
		s.badRequest(w, r, "Expected certificate_pem (the server's certificate, then the intermediate certificates) and private_key_pem, both PEM.")
		return
	}
	host := ""
	if s.serverCert.Host != nil {
		host = s.serverCert.Host()
	}
	pair, err := secure.ValidateTLSPair([]byte(in.CertificatePEM), []byte(in.PrivateKeyPEM), host, time.Now())
	if err != nil {
		s.writeCertificateRefusal(w, r, err)
		return
	}
	summary := pair.Summary()
	meta := map[string]any{"fingerprint_sha256": summary.FingerprintSHA256, "subject": summary.Subject,
		"issuer": summary.Issuer, "not_after": summary.NotAfter.UTC().Format(time.RFC3339)}
	if err := s.auditServerCertificate(r, mc, "server.certificate.upload.requested", meta); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.serverCert.Install(pair); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.auditServerCertificate(r, mc, "server.certificate.uploaded", meta); err != nil {
		s.log.Error("server.certificate.uploaded could not be recorded after the certificate was installed", "err", err)
	}
	s.handleServerCertificateGet(w, r, mc)
}

// handleServerCertificateDelete serves the server's own authority again: the uploaded pair is set
// aside on the server (the newest three set-aside pairs are kept), the own pair comes back with its
// key. One action, audited.
func (s *Server) handleServerCertificateDelete(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.certificateChangeAllowed(w, r, mc) {
		return
	}
	if _, own, ok := s.serverCert.Served(); ok && own {
		writeAPIError(w, http.StatusConflict, "no_uploaded_certificate", "This server already serves the certificate of its own authority.")
		return
	}
	if err := s.auditServerCertificate(r, mc, "server.certificate.revert.requested", nil); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.serverCert.Revert(); errors.Is(err, secure.ErrNoUploadedTLSPair) {
		writeAPIError(w, http.StatusConflict, "no_uploaded_certificate", "This server already serves the certificate of its own authority.")
		return
	} else if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.auditServerCertificate(r, mc, "server.certificate.reverted", nil); err != nil {
		s.log.Error("server.certificate.reverted could not be recorded after the own certificate was restored", "err", err)
	}
	s.handleServerCertificateGet(w, r, mc)
}

// writeCertificateRefusal answers a failed check with its code and the sentence that names the fix.
func (s *Server) writeCertificateRefusal(w http.ResponseWriter, r *http.Request, err error) {
	var refusal *secure.TLSPairRefusal
	if !errors.As(err, &refusal) {
		s.writeError(w, r, err)
		return
	}
	switch refusal.Problem {
	case secure.TLSCertificateUnreadable:
		writeAPIError(w, http.StatusBadRequest, "certificate_unreadable", refusal.Message)
	case secure.TLSKeyUnreadable:
		writeAPIError(w, http.StatusBadRequest, "private_key_unreadable", refusal.Message)
	case secure.TLSKeyMismatch:
		writeAPIError(w, http.StatusBadRequest, "certificate_key_mismatch", refusal.Message)
	case secure.TLSKeyTooWeak:
		writeAPIError(w, http.StatusBadRequest, "certificate_key_too_weak", refusal.Message)
	case secure.TLSCertificateExpired:
		writeAPIError(w, http.StatusBadRequest, "certificate_expired", refusal.Message)
	case secure.TLSNameMismatch:
		writeAPIError(w, http.StatusBadRequest, "certificate_name_mismatch", refusal.Message)
	case secure.TLSChainIncomplete:
		writeAPIError(w, http.StatusBadRequest, "certificate_chain_incomplete", refusal.Message)
	case secure.TLSAddressRequired:
		writeAPIError(w, http.StatusConflict, "certificate_address_required", refusal.Message)
	default:
		writeAPIError(w, http.StatusBadRequest, "certificate_invalid", refusal.Message)
	}
}

// auditServerCertificate appends one event about the served certificate in its own transaction.
// meta carries public facts of the certificate only, never key material.
func (s *Server) auditServerCertificate(r *http.Request, mc ModuleContext, action string, meta map[string]any) error {
	return s.st.Mutate(r.Context(), model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(r.Context(), model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: action, TargetKind: model.Kind("core.server_certificate"), Meta: meta,
		})
		if err != nil {
			return err
		}
		if event.Seq == 0 {
			return store.ErrAuditSpoolFull
		}
		return nil
	})
}
