// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/secure"
)

// ServerACME is what Settings › Server address › Certificate shows of the certificate the server
// obtains and renews by itself (ACME DNS-01). The DNS provider's token is never in it: only whether
// one is stored.
type ServerACME struct {
	// Enabled: settings are saved, so the server obtains a certificate for its address and renews
	// it 30 days before it expires.
	Enabled   bool   `json:"enabled"`
	Directory string `json:"directory"`
	Email     string `json:"email,omitempty"`
	Provider  string `json:"provider,omitempty"`
	// TokenStored: the DNS provider's token is in the sealed secret store.
	TokenStored bool `json:"token_stored"`
	// Providers are the DNS providers the server can publish the record through.
	Providers      []string              `json:"providers"`
	ProviderFields []secure.ACMEProvider `json:"provider_fields"`
	// UnavailableProviders are the providers of the pinned ACME client the server does not offer,
	// each with its reason and the client's source lines that show it.
	UnavailableProviders []secure.ACMEUnavailableProvider `json:"unavailable_providers"`
	// The last attempt to obtain or renew, its error (empty when it succeeded) and the last
	// certificate issued, RFC 3339.
	LastAttemptAt string `json:"last_attempt_at,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	LastIssuedAt  string `json:"last_issued_at,omitempty"`
	// Address is the host the certificate names: the server address the engine runs on.
	Address     string `json:"address"`
	AdminStepUp string `json:"admin_step_up"`
	// LegacyToken is the deployment-wide DNS token that nodes without credentials of their own
	// still read. Removing one node's settings keeps it; ACMELegacyRetireCommand retires it.
	LegacyToken *ACMELegacyToken `json:"legacy_token,omitempty"`
}

// ACMELegacyToken names the deployment-wide DNS token, when it was stored and the nodes known
// to read it. It never holds the value.
type ACMELegacyToken struct {
	Name     string `json:"name"`
	StoredAt string `json:"stored_at"`
	// Nodes are the certificate directories that read the token and have not saved credentials
	// of their own since. A node that stayed offline may be missing.
	Nodes []ACMELegacyNode `json:"nodes"`
	// RetireCommand is the command that retires the token for every node.
	RetireCommand string `json:"retire_command"`
}

// ACMELegacyNode is one certificate directory known to read the deployment-wide DNS token.
type ACMELegacyNode struct {
	Directory string `json:"directory"`
	Address   string `json:"address"`
	Since     string `json:"since"`
}

// ACMELegacyRetireCommand retires the deployment-wide DNS token after listing its nodes.
const ACMELegacyRetireCommand = "olivares certificate acme retire-legacy-token"

// ServerACMEControl is what serve gives the ACME routes. Save keeps the token in the sealed store
// and the settings beside the TLS files, then asks for a certificate at once, in the background:
// the served pair changes only when the authority issued and the checks passed. Disable forgets
// both; the certificate served now keeps being served until it is replaced or reverted.
type ServerACMEControl struct {
	Status     func(ctx context.Context) (ServerACME, error)
	Save       func(ctx context.Context, actor auth.Principal, s secure.ACMESettings, token string) error
	SaveFields func(ctx context.Context, actor auth.Principal, s secure.ACMESettings, fields map[string]string) error
	Disable    func(ctx context.Context, actor auth.Principal) error
	// RetireLegacy erases the deployment-wide DNS token and the store's list of nodes that read
	// it, and returns what it erased (ErrACMELegacyTokenAbsent when none is stored).
	RetireLegacy func(ctx context.Context, actor auth.Principal) (ACMELegacyToken, error)
}

// ErrACMETokenRequired refuses settings saved with no token while none is stored.
var ErrACMETokenRequired = errors.New("api: the DNS provider's token is required")

// ErrACMELegacyTokenAbsent answers a retirement when no deployment-wide DNS token is stored.
var ErrACMELegacyTokenAbsent = errors.New("api: no deployment-wide DNS token is stored")

// SetServerACME gives the ACME routes the engine's control (serve sets it with the certificate's).
// nil answers them 409 certificate_set_by_deployment, as the certificate routes.
func (s *Server) SetServerACME(c *ServerACMEControl) { s.serverACME = c }

func (s *Server) serverACMEState(ctx context.Context) (ServerACME, error) {
	policy, err := s.authr.AdminStepUp(ctx)
	if err != nil {
		return ServerACME{}, err
	}
	state := ServerACME{Directory: secure.LetsEncryptDirectory, Providers: secure.ACMEProviders()}
	if c := s.serverACME; c != nil && c.Status != nil {
		if state, err = c.Status(ctx); err != nil {
			return ServerACME{}, err
		}
		if state.Directory == "" {
			state.Directory = secure.LetsEncryptDirectory
		}
		state.Providers = secure.ACMEProviders()
	}
	if s.serverCert != nil && s.serverCert.Host != nil {
		state.Address = s.serverCert.Host()
	}
	state.ProviderFields = secure.ACMEProviderCatalog()
	state.UnavailableProviders = secure.ACMEUnavailableProviders()
	state.AdminStepUp = policy
	return state, nil
}

// handleServerACMEGet answers what is saved for ACME and how the last attempt went.
func (s *Server) handleServerACMEGet(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	state, err := s.serverACMEState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

// acmeChangeAllowed is certificateChangeAllowed, and a control to change.
func (s *Server) acmeChangeAllowed(w http.ResponseWriter, r *http.Request, mc ModuleContext) bool {
	if !s.certificateChangeAllowed(w, r, mc) {
		return false
	}
	if c := s.serverACME; c == nil || c.Save == nil || c.Disable == nil || c.Status == nil {
		writeAPIError(w, http.StatusConflict, "certificate_set_by_deployment", "--tls-cert and --tls-key (or --insecure) set this server's certificate: change it there.")
		return false
	}
	return true
}

// handleServerACMEPut saves the ACME settings and the DNS provider's token, and asks for a
// certificate at once (202): the result is in GET's last_attempt_at, last_error and
// last_issued_at, and the served certificate changes only once one is issued and checked. The
// token goes to the sealed secret store and is never answered, logged or audited. An empty token
// keeps the one stored. Audited.
func (s *Server) handleServerACMEPut(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.acmeChangeAllowed(w, r, mc) {
		return
	}
	var in struct {
		Directory string            `json:"directory"`
		Email     string            `json:"email"`
		Provider  string            `json:"provider"`
		Token     string            `json:"token"`
		Fields    map[string]string `json:"fields"`
	}
	// A credential file is at most 16 KiB before base64 and JSON encoding.
	if err := DecodeRequestBody(w, r, &in, RequestBodySpec{MaxBytes: 64 << 10}); err != nil {
		s.badRequest(w, r, "Expected email, provider, and optionally directory and a map of DNS provider fields.")
		return
	}
	settings := secure.ACMESettings{Directory: strings.TrimSpace(in.Directory), Email: strings.TrimSpace(in.Email), Provider: strings.TrimSpace(in.Provider)}
	if problem := settings.Problem(); problem != "" {
		s.badRequest(w, r, problem)
		return
	}
	if in.Fields != nil && in.Token != "" || in.Token != "" && settings.Provider != "cloudflare" {
		s.badRequest(w, r, "token is only accepted for Cloudflare and cannot be combined with fields")
		return
	}
	if in.Fields != nil {
		if problem := secure.ACMEFieldProblem(settings.Provider, in.Fields); problem != "" {
			s.badRequest(w, r, problem)
			return
		}
	}
	host := ""
	if s.serverCert.Host != nil {
		host = s.serverCert.Host()
	}
	if host == "" {
		writeAPIError(w, http.StatusConflict, "certificate_address_required", "Save the server address in Settings › Server address first: the certificate must name the address people type.")
		return
	}
	meta := map[string]any{"provider": settings.Provider, "email": settings.Email, "directory": settings.Directory, "address": host, "token_changed": in.Token != "" || in.Fields != nil}
	if err := s.auditServerCertificate(r, mc, "server.acme.save.requested", meta); err != nil {
		s.writeError(w, r, err)
		return
	}
	var saveErr error
	if in.Fields != nil || settings.Provider != "cloudflare" {
		if s.serverACME.SaveFields == nil {
			s.badRequest(w, r, "this installation cannot save DNS provider fields")
			return
		}
		saveErr = s.serverACME.SaveFields(r.Context(), mc.Principal, settings, in.Fields)
	} else {
		saveErr = s.serverACME.Save(r.Context(), mc.Principal, settings, in.Token)
	}
	if err := saveErr; err != nil {
		if errors.Is(err, ErrACMETokenRequired) && settings.Provider != "cloudflare" {
			s.badRequest(w, r, secure.ACMEFieldProblem(settings.Provider, nil))
			return
		}
		if errors.Is(err, ErrACMETokenRequired) {
			s.badRequest(w, r, "CF_DNS_API_TOKEN or CF_API_EMAIL and CF_API_KEY are required when no credential is stored")
			return
		}
		s.writeError(w, r, err)
		return
	}
	if err := s.auditServerCertificate(r, mc, "server.acme.saved", meta); err != nil {
		s.log.Error("server.acme.saved could not be recorded after the settings were saved", "err", err)
	}
	state, err := s.serverACMEState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, state)
}

// handleServerACMEDelete stops obtaining and renewing: the settings and the token are forgotten.
// The certificate served now stays served (DELETE /v1/server/certificate serves the server's own
// authority again). Audited.
func (s *Server) handleServerACMEDelete(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.acmeChangeAllowed(w, r, mc) {
		return
	}
	if err := s.serverACME.Disable(r.Context(), mc.Principal); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.auditServerCertificate(r, mc, "server.acme.removed", nil); err != nil {
		s.log.Error("server.acme.removed could not be recorded after the settings were removed", "err", err)
	}
	s.handleServerACMEGet(w, r, mc)
}

// handleServerACMELegacyDelete retires the deployment-wide DNS token for every node. The nodes
// the store knows to read it are audited before the token is erased, and answered after: they
// cannot obtain a certificate until each saves credentials of its own. Audited.
func (s *Server) handleServerACMELegacyDelete(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.acmeChangeAllowed(w, r, mc) {
		return
	}
	if s.serverACME.RetireLegacy == nil {
		writeAPIError(w, http.StatusNotFound, "acme_legacy_token_absent", "No deployment-wide DNS token is stored.")
		return
	}
	state, err := s.serverACMEState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if state.LegacyToken == nil {
		writeAPIError(w, http.StatusNotFound, "acme_legacy_token_absent", "No deployment-wide DNS token is stored.")
		return
	}
	if err := s.auditServerCertificate(r, mc, "server.acme.legacy_token.retire.requested", acmeLegacyAuditMeta(*state.LegacyToken)); err != nil {
		s.writeError(w, r, err)
		return
	}
	retired, err := s.serverACME.RetireLegacy(r.Context(), mc.Principal)
	if errors.Is(err, ErrACMELegacyTokenAbsent) {
		writeAPIError(w, http.StatusNotFound, "acme_legacy_token_absent", "No deployment-wide DNS token is stored.")
		return
	}
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.auditServerCertificate(r, mc, "server.acme.legacy_token.retired", acmeLegacyAuditMeta(retired)); err != nil {
		s.log.Error("server.acme.legacy_token.retired could not be recorded after the token was erased", "err", err)
	}
	writeJSON(w, http.StatusOK, retired)
}

func acmeLegacyAuditMeta(t ACMELegacyToken) map[string]any {
	nodes := make([]string, 0, len(t.Nodes))
	for _, n := range t.Nodes {
		nodes = append(nodes, n.Directory+" "+n.Address)
	}
	return map[string]any{"secret": t.Name, "stored_at": t.StoredAt, "nodes": nodes}
}
