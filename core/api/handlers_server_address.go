// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/core/webaddr"
)

// ServerAddress is the address a browser reaches this server at, as Settings shows it.
// The saved address is the managed public URL (core/auth console exposure): one setting
// with /v1/console/exposure, which this route also applies by restarting the engine.
type ServerAddress struct {
	// PublicURL is the address this engine runs on now; empty when none is declared.
	PublicURL string `json:"public_url"`
	// SavedPublicURL is the address saved in the settings, applied at the next start.
	SavedPublicURL string `json:"saved_public_url"`
	// SetByDeployment: --public-url or OLIVARES_PUBLIC_URL sets the address, so a saved
	// one does not apply and the route refuses to save one.
	SetByDeployment bool `json:"set_by_deployment"`
	// AdminStepUp is the administrative step-up policy; saving an address needs totp or passkey.
	// "none" while the operator never saved one (see AdminStepUpDefault).
	AdminStepUp string `json:"admin_step_up"`
	// AdminStepUpDefault: no policy is saved. Every gate answers as "none" except the
	// administrative actions of release gate J2 (role change, member removal,
	// invitations, the step-up setting), which ask AdminStepUpDefaultAsks of the caller.
	AdminStepUpDefault bool `json:"admin_step_up_default,omitempty"`
	// AdminStepUpDefaultAsks is what those actions ask of the caller at this address
	// while no policy is saved: "passkey" for an administrator holding a passkey that
	// works here, "none" otherwise. Absent once a policy is saved.
	AdminStepUpDefaultAsks string `json:"admin_step_up_default_asks,omitempty"`
	// Restarting: the engine is restarting to serve the saved address.
	Restarting bool `json:"restarting"`
	// CAReplaceable: the server's own authority is one from before the limit to this server's
	// names, and an administrator may replace it (POST /v1/server/ca/replace).
	CAReplaceable bool `json:"ca_replaceable"`
	// CARotatedAt is when the engine replaced its own authority because the server's addresses
	// changed outside the names the old one was limited to (RFC 3339); every device has to trust
	// the server again. Absent when that has not happened to the authority served now.
	CARotatedAt string `json:"ca_rotated_at,omitempty"`
	// CAReplaced: saving this address made a new authority for the server, because the one it had
	// did not cover the address (PUT only). Every device trusts the server once again, from /trust.
	CAReplaced bool `json:"ca_replaced,omitempty"`
	// CAUncovered are the names this server serves that its own authority does not permit (a new
	// DHCP address, most often): the certificate leaves them out, so a browser there warns, until an
	// administrator replaces the authority. Absent when it permits them all.
	CAUncovered []string `json:"ca_uncovered,omitempty"`
	// Port is the port the console listens on now; 0 when this engine has no listener to report.
	Port int `json:"port"`
	// SavedPort is the port saved in the settings (0: the deployment's), applied at the next start.
	SavedPort int `json:"saved_port"`
	// DefaultPort is the deployment's port, served when no port is saved (8443 unless --listen names one).
	DefaultPort int `json:"default_port"`
	// PortSetByDeployment: --listen names the port, or the engine runs in a container, so a
	// saved one does not apply and the route refuses to save one.
	PortSetByDeployment bool `json:"port_set_by_deployment"`
	// PortError says why this start could not listen on the saved port and serves the
	// deployment's instead; absent when it serves the saved one.
	PortError string `json:"port_error,omitempty"`
	// PortPending marks an image request that its root helper will apply at restart.
	PortPending bool `json:"port_pending,omitempty"`
	// PortApplyOnRestart means Settings queues changes until the image restarts.
	PortApplyOnRestart bool `json:"port_apply_on_restart,omitempty"`
}

// ListenPortControl is what the server-address routes know of the console's listener:
// serve gives it once the listeners are bound (SetListenPort).
type ListenPortControl struct {
	// Port is the port served now, DefaultPort the deployment's.
	Port, DefaultPort int
	// SetByDeployment: --listen names the port, or the engine runs in a container; SetBy is
	// the sentence that says where to change it.
	SetByDeployment bool
	SetBy           string
	// StartError is why this start serves DefaultPort instead of the saved port, or "".
	StartError string
	// Probe binds the port on the console listener's host and releases it: nil means
	// the next start can listen there.
	Probe func(port int) error
	// Saved records a saved port (0: none) where the host reads it (the Server image labels and opens it
	// before the next start); nil records nothing.
	Saved func(port int) error
	// RefusedPort is the request StartError describes. A replacement can be pending.
	RefusedPort int
}

// SetListenPort gives the server-address routes the console listener (serve sets it).
func (s *Server) SetListenPort(c *ListenPortControl) { s.listenPort.Store(c) }

func (s *Server) serverAddressState(ctx context.Context) (ServerAddress, error) {
	saved, err := s.authr.ConsoleExposure(ctx)
	if err != nil {
		return ServerAddress{}, err
	}
	policy, err := s.authr.AdminStepUp(ctx)
	if err != nil {
		return ServerAddress{}, err
	}
	state := ServerAddress{SavedPublicURL: saved.PublicURL, AdminStepUp: policy, SavedPort: saved.ListenPort}
	if c := s.listenPort.Load(); c != nil {
		state.Port, state.DefaultPort, state.PortSetByDeployment, state.PortError = c.Port, c.DefaultPort, c.SetByDeployment, c.StartError
		state.PortApplyOnRestart = c.Saved != nil
		next := saved.ListenPort
		if next == 0 {
			next = c.DefaultPort
		}
		if c.Saved != nil && next != c.Port && (c.StartError == "" || next != c.RefusedPort) {
			state.PortPending = true
			state.PortError = ""
		}
	}
	if s.caScope != nil && s.replaceCA != nil {
		names, limited, ok := s.caScope()
		state.CAUncovered = s.caUncoveredNames()
		state.CAReplaceable = ok && (!limited || !s.caCoversDeclaredHost(names) || len(state.CAUncovered) > 0)
	}
	if s.serverAddress != nil {
		state.PublicURL, state.SetByDeployment = s.serverAddress()
	}
	if s.caRotation != nil {
		if at, ok := s.caRotation(); ok {
			state.CARotatedAt = at.UTC().Format(time.RFC3339)
		}
	}
	return state, nil
}

func (s *Server) handleServerAddressGet(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	state, err := s.serverAddressState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	report, err := s.stepUpReport(r, mc.Principal)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if report.byDefault {
		state.AdminStepUpDefault, state.AdminStepUpDefaultAsks = true, report.asks
	}
	writeJSON(w, http.StatusOK, state)
}

// handleServerAddressPut saves the address and restarts the engine, because the
// certificate's names and the passkey relying party are made at start.
func (s *Server) handleServerAddressPut(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.requireStepUp(w, r, mc.Principal) {
		return
	}
	var in struct {
		PublicURL *string `json:"public_url"`
	}
	if err := decodeJSON(w, r, &in); err != nil || in.PublicURL == nil {
		s.badRequest(w, r, "Expected public_url: an https:// address, or an empty string to remove the saved address.")
		return
	}
	if *in.PublicURL != "" {
		if addr, err := webaddr.Parse("public_url", *in.PublicURL); err != nil || addr.Scheme != "https" {
			s.badRequest(w, r, "The server address must be an https:// address with no path or credentials.")
			return
		}
	}
	if s.serverAddress != nil {
		if _, fixed := s.serverAddress(); fixed {
			writeAPIError(w, http.StatusConflict, "address_set_by_deployment", "--public-url or OLIVARES_PUBLIC_URL sets this server's address; change it there.")
			return
		}
	}
	if err := s.authr.SetConsolePublicURL(r.Context(), mc.Principal, *in.PublicURL, s.relyingPartyChange(r, *in.PublicURL)); err != nil {
		s.writeError(w, r, err)
		return
	}
	replaced, err := s.coverSavedAddress(r, mc, *in.PublicURL)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	state, err := s.serverAddressState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	state.CAReplaced = replaced
	// The saved address is durable; a node that cannot restart itself applies it at its next
	// start. An address the engine already runs on needs no restart.
	state.Restarting = state.SavedPublicURL != state.PublicURL &&
		s.requestRestart != nil && s.requestRestart("the server address changed") == nil
	writeJSON(w, http.StatusOK, state)
}

// coverSavedAddress makes the new authority the confirmation of a saved address announces: when the
// server serves its own authority, limited to its names, and that authority does not cover the saved
// address's host, a new one limited to that host and the machine's names and LAN addresses replaces
// it (core/secure CoverHostWithNewLocalCA), and the restart serves it. It happens only here, at the
// administrator's save past the step-up, never at a start: an authority from before the limit (it
// signs any name), one that covers the host, and a company certificate stay as they are. The ledger
// holds the request before anything is touched, then the replacement, each with the actor and the
// authorities' fingerprints.
func (s *Server) coverSavedAddress(r *http.Request, mc ModuleContext, publicURL string) (bool, error) {
	if publicURL == "" || s.coverAddress == nil || s.caScope == nil {
		return false, nil
	}
	addr, err := webaddr.Parse("public_url", publicURL)
	if err != nil {
		return false, nil
	}
	host := strings.Trim(strings.TrimSuffix(strings.ToLower(addr.Host), "."), "[]")
	if names, limited, ok := s.caScope(); !ok || !limited || caCoversHost(names, host) {
		return false, nil
	}
	oldFingerprint := ""
	if s.localCA != nil {
		_, oldFingerprint, _ = s.localCA()
	}
	if err := s.auditServerCA(r, mc, "server.ca.replace.requested", map[string]any{"reason": "address_changed", "address": host, "old_ca_sha256": oldFingerprint}); err != nil {
		return false, err
	}
	replacement, replaced, err := s.coverAddress(host)
	if errors.Is(err, secure.ErrNoLocalTLSPair) || (err == nil && !replaced) {
		// A company certificate was put in place, or the authority covers the host after all.
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.auditServerCA(r, mc, "server.ca.replaced", map[string]any{"reason": "address_changed", "address": host,
		"old_ca_sha256": replacement.OldSHA256, "new_ca_sha256": replacement.NewSHA256}); err != nil {
		// The authority is replaced already: say so in the log; the restart serves it.
		s.log.Error("server.ca.replaced could not be recorded after the authority was replaced", "err", err)
	}
	return true, nil
}

// handleServerPortPut saves the port the console listens on and restarts the engine to
// listen there. A port the next start could not listen on is refused before anything is
// saved, so a bad port leaves the server serving where it serves now. Step-up applies as
// for the certificate: a configured administrative step-up (totp or passkey), satisfied by
// this session; a password-only administrator is refused before anything is read.
func (s *Server) handleServerPortPut(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	policy, err := s.authr.AdminStepUp(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if policy == auth.StepUpNone {
		writeAPIError(w, http.StatusConflict, "exposure_requires_step_up", "Set Settings › Sign-in › Extra check for administrative actions to an authenticator code or a passkey before changing the server's port.")
		return
	}
	if !s.requireStepUp(w, r, mc.Principal) {
		return
	}
	var in struct {
		Port *int `json:"port"`
	}
	if err := decodeJSON(w, r, &in); err != nil || in.Port == nil {
		s.badRequest(w, r, "Expected port: a number from 1 to 65535, or 0 to go back to the deployment's port.")
		return
	}
	port := *in.Port
	if port < 0 || port > 65535 {
		writeAPIError(w, http.StatusBadRequest, "port_out_of_range", fmt.Sprintf("Port %d is not a port: choose a number from 1 to 65535.", port))
		return
	}
	// The store and the image handoff must reflect the same request when two
	// administrators save concurrently.
	s.listenPortSaveMu.Lock()
	defer s.listenPortSaveMu.Unlock()
	c := s.listenPort.Load()
	if c == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "port_unavailable", "This engine has no console listener to move.")
		return
	}
	if c.SetByDeployment {
		msg := c.SetBy
		if msg == "" {
			msg = "--listen sets this server's port; change it there."
		}
		writeAPIError(w, http.StatusConflict, "port_set_by_deployment", msg)
		return
	}
	next := port
	if next == 0 {
		next = c.DefaultPort
	}
	if next != c.Port {
		if err := c.Probe(next); err != nil {
			code, msg := portRefusal(next, err)
			writeAPIError(w, http.StatusConflict, code, msg)
			return
		}
	}
	var previousRequest int
	var saveErr error
	if c.Saved != nil {
		previous, err := s.authr.ConsoleExposure(r.Context())
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		previousRequest = previous.ListenPort
		// The previous address remains reachable while a request is pending.
		saveErr = s.authr.SetPendingConsolePort(r.Context(), mc.Principal, port, c.Port)
	} else {
		saveErr = s.authr.SetConsoleListenPort(r.Context(), mc.Principal, port, c.Port, next)
	}
	if saveErr != nil {
		s.writeError(w, r, saveErr)
		return
	}
	if c.Saved != nil {
		if err := c.Saved(port); err != nil {
			// Renaming the handoff may have succeeded before its directory
			// sync failed. Restore both representations while writes are locked.
			recovery, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
			defer cancel()
			restoreStore := s.authr.SetPendingConsolePort(recovery, mc.Principal, previousRequest, c.Port)
			restoreFile := c.Saved(previousRequest)
			s.writeError(w, r, errors.Join(err, restoreStore, restoreFile))
			return
		}
		// A fresh request retries even the same port after its cause has
		// been fixed. Keep the last refusal until both writes succeed.
		if c.StartError != "" {
			pending := *c
			pending.StartError = ""
			pending.RefusedPort = 0
			s.listenPort.CompareAndSwap(c, &pending)
		}
	}
	state, err := s.serverAddressState(r.Context())
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	state.Restarting = c.Saved == nil && next != c.Port && s.requestRestart != nil && s.requestRestart("the console port changed") == nil
	writeJSON(w, http.StatusOK, state)
}

// portRefusal is the sentence that says why the server cannot listen on port.
func portRefusal(port int, err error) (string, string) {
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return "port_in_use", fmt.Sprintf("Port %d is in use by another program or another listener of this server: choose another port, or stop what uses it. The server keeps serving on the port it has.", port)
	case errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM):
		return "port_not_permitted", fmt.Sprintf("This server may not listen on port %d: a port below 1024 needs the permission to bind it, which this install does not give the engine. The server keeps serving on the port it has.", port)
	default:
		return "port_unavailable", fmt.Sprintf("The server cannot listen on port %d (%v). The server keeps serving on the port it has.", port, err)
	}
}

// serverCAFile is the CA download: PEM with the .crt name, which Windows and macOS open
// with a double click and Linux, Firefox and the phones import.
const serverCAPath = "/server/ca.crt"

// serverCA serves the public certificate of the local CA that signed the certificate
// this engine serves, so a browser can trust this server once. It needs no sign-in: the
// first visit is the one that has no trust yet. The page that offers it shows the
// fingerprints to compare with the ones the system shows, because this download crosses
// an untrusted channel.
func (s *Server) serverCA(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	var cert []byte
	ok := false
	if s.localCA != nil {
		cert, _, ok = s.localCA()
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "no_local_ca", "This server does not serve a certificate from its own authority: there is nothing to install.")
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="olivares-ca.crt"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(cert)
}

// ErrCAReplaceUnavailable is what a CA replacer returns when the served pair is the operator's
// own (--tls-cert and --tls-key): there is no local CA to replace.
var ErrCAReplaceUnavailable = errors.New("api: the served certificate is not the engine's own")

// caReplaceRequest is what a caller may ask of POST /v1/server/ca/replace.
type caReplaceRequest struct {
	// NewAuthority asks for a new authority with a new key, and a new key of the server, also when
	// the one in use is limited to this server's names: an administrator thinks that a key was read.
	NewAuthority bool   `json:"new_authority"`
	Reason       string `json:"reason"`
}

// readCAReplaceRequest reads the body. The route had none and ignored what it was sent, so a body
// that does not ask for a new authority explicitly, or that cannot be read, asks for nothing more.
func readCAReplaceRequest(w http.ResponseWriter, r *http.Request) caReplaceRequest {
	var ask caReplaceRequest
	if r.Body == nil || DecodeRequestBody(w, r, &ask, RequestBodySpec{MaxBytes: 8 << 10, AllowUnknownFields: true}) != nil {
		return caReplaceRequest{}
	}
	ask.Reason = strings.TrimSpace(ask.Reason)
	return ask
}

// handleServerCAReplace retires the server's own authority when it is one from before the limit
// to this server's names, so the next start (this route asks for it) makes a limited one. Every
// device must trust the server again, so it never happens on its own: only an administrator past
// the step-up asks. It is audited. An authority that is limited already is replaced only for a body
// that asks for a new one (caReplaceRequest).
func (s *Server) handleServerCAReplace(w http.ResponseWriter, r *http.Request, mc ModuleContext) {
	if !s.requireStepUp(w, r, mc.Principal) {
		return
	}
	if s.caScope == nil || s.replaceCA == nil {
		writeAPIError(w, http.StatusNotFound, "no_local_ca", "This server does not serve a certificate from its own authority: there is nothing to replace.")
		return
	}
	ask := readCAReplaceRequest(w, r)
	if ask.NewAuthority && ask.Reason == "" {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "new_authority needs a reason: the audit record keeps it.")
		return
	}
	if names, limited, ok := s.caScope(); !ok {
		writeAPIError(w, http.StatusNotFound, "no_local_ca", "This server does not serve a certificate from its own authority: there is nothing to replace.")
		return
	} else if !ask.NewAuthority && limited && s.caCoversDeclaredHost(names) && len(s.caUncoveredNames()) == 0 {
		writeAPIError(w, http.StatusConflict, "ca_already_limited", "This server's authority is already limited to this server's name: there is nothing to replace.")
		return
	}
	// The files are never touched before a durable audit event says it was asked: the request is
	// committed first. The retirement is journaled (a start after an interruption finishes it) and a
	// second event says it was done, so a ledger that holds only the first says what is true: asked,
	// not known to be done.
	oldFingerprint := ""
	if s.localCA != nil {
		_, oldFingerprint, _ = s.localCA()
	}
	meta := map[string]any{"old_ca_sha256": oldFingerprint}
	if ask.NewAuthority {
		meta["new_server_key"], meta["reason"] = true, ask.Reason
	}
	if err := s.auditServerCA(r, mc, "server.ca.replace.requested", meta); err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.replaceCA(ask.NewAuthority); errors.Is(err, secure.ErrNoLocalTLSPair) {
		// A company certificate was put in place after the check above: nothing was retired.
		writeAPIError(w, http.StatusNotFound, "no_local_ca", "This server does not serve a certificate from its own authority: there is nothing to replace.")
		return
	} else if errors.Is(err, ErrCAReplaceUnavailable) {
		writeAPIError(w, http.StatusConflict, "ca_replace_unavailable", "--tls-cert and --tls-key name this server's certificate: there is no authority of its own to replace.")
		return
	} else if err != nil {
		s.writeError(w, r, err)
		return
	}
	if err := s.auditServerCA(r, mc, "server.ca.replaced", meta); err != nil {
		// The authority is retired already: say so in the log, and let the restart finish the work.
		s.log.Error("server.ca.replaced could not be recorded after the authority was retired", "err", err)
	}
	restarting := s.requestRestart != nil && s.requestRestart("the local certificate authority was replaced") == nil
	writeJSON(w, http.StatusOK, map[string]bool{"restarting": restarting})
}

// caCoversDeclaredHost reports whether the names a limited local authority permits (names, from
// caScope) cover the host this server declares (its console address). The authority is never
// replaced on its own (core/secure issueTLSCert): one made before that name was declared keeps
// serving the names it permits, and an administrator renews it once (POST /v1/server/ca/replace),
// after which each device trusts the server again from /trust. With no declared address there is
// nothing to cover: a LAN address never makes the authority replaceable.
func (s *Server) caCoversDeclaredHost(names []string) bool {
	if s.serverAddress == nil {
		return true
	}
	public, _ := s.serverAddress()
	if public == "" {
		return true
	}
	addr, err := webaddr.Parse("public_url", public)
	if err != nil {
		return true
	}
	return caCoversHost(names, strings.Trim(strings.TrimSuffix(strings.ToLower(addr.Host), "."), "[]"))
}

// caCoversHost reports whether the names a limited local authority permits (names, from caScope)
// cover host.
func caCoversHost(names []string, host string) bool {
	// localhost and loopback are permitted by every limited authority (and left out of names).
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	// An address is matched as an address: the authority permits each one exactly (/32 or /128),
	// and caScope gives it in its canonical form, so another spelling of the same IPv6 address is
	// covered and a DNS name never covers an address by the tail of its text.
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() {
			return true
		}
		for _, name := range names {
			if permitted := net.ParseIP(strings.Trim(name, "[]")); permitted != nil && permitted.Equal(ip) {
				return true
			}
		}
		return false
	}
	for _, name := range names {
		name = strings.Trim(strings.TrimSuffix(strings.ToLower(name), "."), "[]")
		if net.ParseIP(name) != nil {
			continue
		}
		if host == name || strings.HasSuffix(host, "."+name) {
			return true
		}
	}
	return false
}

// caUncoveredNames are the names this server serves that its kept authority does not permit.
func (s *Server) caUncoveredNames() []string {
	if s.caUncovered == nil {
		return nil
	}
	return s.caUncovered()
}

// SetLocalCAUncovered gives the server-address read and the replacement the names this server
// serves that its kept local authority does not permit (core/secure UncoveredNames).
func (s *Server) SetLocalCAUncovered(uncovered func() []string) { s.caUncovered = uncovered }

// auditServerCA appends one event about the server's authority in its own transaction.
func (s *Server) auditServerCA(r *http.Request, mc ModuleContext, action string, meta map[string]any) error {
	return s.st.Mutate(r.Context(), model.SystemTenantID, func(sc store.Scope) error {
		event, err := sc.Audit().Append(r.Context(), model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: action, TargetKind: model.Kind("core.server_ca"), Meta: meta,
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

// SetLocalCAScope gives server-info and the replace route what the local CA is limited to
// (serve sets it with SetLocalCA). SetLocalCAReplacer gives the route the action that retires
// it; ErrCAReplaceUnavailable means the pair is the operator's.
func (s *Server) SetLocalCAScope(scope func() (names []string, limited bool, ok bool)) {
	s.caScope = scope
}

// SetLocalCARotation gives the server-address read the time the engine replaced its own
// authority after an address change (serve sets it with SetLocalCA).
func (s *Server) SetLocalCARotation(rotation func() (time.Time, bool)) { s.caRotation = rotation }

// SetLocalCAReplacer sets the action behind POST /v1/server/ca/replace. withServerKey asks for a
// new key of the server too.
func (s *Server) SetLocalCAReplacer(replace func(withServerKey bool) error) { s.replaceCA = replace }

// SetLocalCAAddressCover sets the action that makes a new authority for a saved server address the
// server's own authority does not cover (core/secure CoverHostWithNewLocalCA): replaced is false when
// nothing needed replacing, and secure.ErrNoLocalTLSPair when the pair served is not the server's own.
func (s *Server) SetLocalCAAddressCover(cover func(host string) (r secure.CAReplacement, replaced bool, err error)) {
	s.coverAddress = cover
}

// SetLocalCA gives the CA download and server-info the local CA that signed the
// certificate the engine serves (serve sets it once TLS is ready, before the listener
// starts). nil, or ok false, leaves both without one.
func (s *Server) SetLocalCA(ca func() (pemBytes []byte, fingerprint string, ok bool)) { s.localCA = ca }
